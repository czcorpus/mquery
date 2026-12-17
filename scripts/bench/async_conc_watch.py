#!/usr/bin/env python3
"""
Watch an asynchronous concordance calculation in real time, talking directly
to MQuery (i.e. without KonText).

The script sends the same requests as KonText does when a user submits a query:

  1. [start]  async /concordance asking for the last row of the first page;
              MQuery should answer within ~asyncMaxWaitMs, even with zero size
  2. [status] periodic /conc-calc-status
  3. [page]   async /concordance with the first page, once there are some lines
  4. [sync]   (only with --sync-probe) a /concordance request without `async`, sent
              right after the first answer. MQuery holds such a request until the whole
              calculation finishes. KonText does this when rendering the result
              page (get_stored_size), so this shows how long the page is blocked.

Each event is printed immediately along with the time elapsed from the start.
No third party packages are needed.

Usage:
    python3 async_conc_watch.py --url http://192.168.1.10:8082 syn_r25 '[]' --fresh
    python3 async_conc_watch.py --url http://192.168.1.10:8082 syn_r25 '[]' --fresh --sync-probe
"""

import argparse
import glob
import json
import os
import random
import sys
import threading
import time
import urllib.error
import urllib.request

CACHE_HEADER = 'MQuery-Conc-Cache'


class Log:

    def __init__(self):
        self.t0 = time.monotonic()
        self._lock = threading.Lock()

    def elapsed(self):
        return time.monotonic() - self.t0

    def __call__(self, kind, msg):
        with self._lock:
            print(f'{self.elapsed():8.2f}s  {kind:<8} {msg}', flush=True)


class Client:

    def __init__(self, url, corpus, ttl, timeout):
        self._url = url.rstrip('/')
        self._corpus = corpus
        self._ttl = ttl
        self._timeout = timeout
        # a possible system HTTP proxy would distort the measured times
        self._opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))

    def post(self, path, body):
        """
        Returns (HTTP status, decoded body, duration in seconds).
        HTTP status 0 means that the request itself failed.
        """
        req = urllib.request.Request(
            f'{self._url}{path}/{self._corpus}', data=json.dumps(body).encode('utf-8'),
            headers={'Content-Type': 'application/json', CACHE_HEADER: self._ttl}, method='POST')
        t = time.monotonic()
        try:
            try:
                with self._opener.open(req, timeout=self._timeout) as resp:
                    status, raw = resp.status, resp.read()
            except urllib.error.HTTPError as ex:
                status, raw = ex.code, ex.read()
        except Exception as ex:  # refused/dropped connection, timeout, incomplete response
            return 0, {'error': f'{type(ex).__name__}: {ex}'}, time.monotonic() - t
        dur = time.monotonic() - t
        try:
            data = json.loads(raw)
        except ValueError:
            data = None
        if not isinstance(data, dict):
            data = {'error': f'unexpected response: {raw[:200]!r}'}
        return status, data, dur


def num(v):
    return f'{v:,}'.replace(',', ' ')


def describe(status, data, dur):
    if data.get('error'):
        return f'ERROR after {dur:.2f}s, HTTP {status}: {data["error"]}'
    return (f'answered in {dur:.2f}s: concSize={num(data.get("concSize", 0))}, '
            f'finished={data.get("finished", "(not set)")}, lines={len(data.get("lines") or [])}')


def newest_files(cache_dir, since):
    """
    Cache files (incl. partial and temporary ones) modified since the start
    """
    ans = []
    for path in glob.glob(os.path.join(glob.escape(cache_dir), '**', '*.conc*'), recursive=True):
        try:
            st = os.stat(path)
        except OSError:
            continue  # (files are being replaced)
        # note: finished files have their mtime in the future (= expiration)
        if st.st_mtime >= since and st.st_ctime >= since:
            ans.append((os.path.basename(path), st.st_size))
    return sorted(ans)


def watch_files(cache_dir, log, stop):
    since = time.time() - 1
    prev = {}
    while not stop.wait(0.5):
        curr = dict(newest_files(cache_dir, since))
        for name, size in curr.items():
            if prev.get(name) != size:
                log('file', f'{name}: {num(size)} B (~{num(size // 16)} lines)')
        for name in prev.keys() - curr.keys():
            log('file', f'{name}: removed')
        prev = curr


def main():
    parser = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument('corpus')
    parser.add_argument('query', help='a CQL query')
    parser.add_argument('--url', required=True, help='MQuery URL')
    parser.add_argument('--default-attr', default='word')
    parser.add_argument('--page-size', type=int, default=40)
    parser.add_argument('--poll', type=float, default=1.0, help='status polling interval in seconds')
    parser.add_argument('--ttl', default='60m', help=f'a value of the {CACHE_HEADER} header')
    parser.add_argument('--timeout', type=float, default=1860, help='HTTP client timeout in seconds')
    parser.add_argument(
        '--fresh', action='store_true',
        help='avoid an already cached result (adds random whitespace to the query so the cache key differs)')
    parser.add_argument('--sync-probe', action='store_true', help='send also the request KonText is blocked by')
    parser.add_argument('--cache-dir', help='watch also sizes of cache files (must be run on the MQuery host)')
    args = parser.parse_args()

    query = args.query
    if args.fresh:
        query += ''.join(random.choice(' \t') for _ in range(24))
    base = {'ops': [{'op': 'query', 'q': query, 'defaultAttr': args.default_attr}]}
    conc_args = dict(base, format='kwiclines', attrs=args.default_attr)
    client = Client(args.url, args.corpus, args.ttl, args.timeout)
    log = Log()
    stop = threading.Event()
    summary = {}

    if args.cache_dir:
        threading.Thread(target=watch_files, args=(args.cache_dir, log, stop), daemon=True).start()

    # 1. start the calculation
    start_args = dict(conc_args, rowsOffset=args.page_size - 1, maxRows=1)
    start_args['async'] = 1
    log('start', f'async request sent, corpus={args.corpus}, query={args.query}')
    status, data, dur = client.post('/concordance', start_args)
    log('start', describe(status, data, dur))
    if status == 400 and data.get('opIndex') is None:
        log('start', 'retrying with the first row (fewer lines than one page?)')
        start_args['rowsOffset'] = 0
        status, data, dur = client.post('/concordance', start_args)
        log('start', describe(status, data, dur))
    if data.get('error'):
        return 1
    summary['first answer'] = log.elapsed()
    finished = data.get('finished', True)
    size = data.get('concSize', 0)
    if finished:
        log('start', 'already finished (a small or cached result, or async mode not applied by the server)')

    # 2. a request without `async`
    probe = None
    if args.sync_probe:
        def run_probe():
            log('sync', 'request without async sent')
            log('sync', describe(*client.post('/concordance', dict(conc_args, maxRows=1))))
            summary['sync request answered'] = log.elapsed()
        probe = threading.Thread(target=run_probe, daemon=True)
        probe.start()

    # 3. poll the status, fetch the first page as soon as possible
    page_lines = 0
    last_print = log.elapsed()
    failed = False
    while True:
        if size > 0 and 'first non-zero size' not in summary:
            summary['first non-zero size'] = log.elapsed()
        if size > 0 and page_lines < min(size, args.page_size):
            page_args = dict(conc_args, rowsOffset=0, maxRows=min(size, args.page_size))
            if not finished:
                page_args['async'] = 1
            status, data, dur = client.post('/concordance', page_args)
            log('page', describe(status, data, dur))
            page_lines = len(data.get('lines') or [])
            if page_lines and 'first lines available' not in summary:
                summary['first lines available'] = log.elapsed()
        if finished:
            break
        time.sleep(args.poll)
        status, data, dur = client.post('/conc-calc-status', base)
        if status == 404:
            log('status', 'HTTP 404 - MQuery does not know the calculation (anymore)')
            failed = True
            break
        if data.get('error'):
            log('status', describe(status, data, dur))
            failed = True
            break
        new_size, finished = data.get('concSize', 0), data.get('finished', True)
        # print changes, slow answers and a sign of life each 10 seconds
        if new_size != size or finished or dur > 1 or log.elapsed() - last_print >= 10:
            log('status', f'concSize={num(new_size)}, finished={finished}'
                + (f' (slow answer: {dur:.2f}s)' if dur > 1 else ''))
            last_print = log.elapsed()
        size = new_size
    if not failed:
        summary['calculation finished'] = log.elapsed()

    if probe:
        probe.join()
    stop.set()
    print('\nSummary (time from the start):')
    for k, v in sorted(summary.items(), key=lambda x: x[1]):
        print(f'  {v:8.2f}s  {k}')
    return 1 if failed else 0


if __name__ == '__main__':
    try:
        sys.exit(main())
    except KeyboardInterrupt:
        print('\ninterrupted (the calculation continues on the server)')
        sys.exit(130)
