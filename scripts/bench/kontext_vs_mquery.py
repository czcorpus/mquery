#!/usr/bin/env python3
"""
Latency benchmark: MQuery vs KonText (concordance, freqs, collocations).

Both systems run on the same Manatee data. Measured series:

  mquery            MQuery without concordance cache (an instance with
                    `corpora.concCache` disabled)
  mquery-cached     MQuery with the concordance already cached
                    (an instance with the cache enabled; the concordance is
                    stored during the warm-up via the MQuery-Conc-Cache header)
  kontext-cold      KonText with all caches cleared (concordance + results)
  kontext-concwarm  KonText with the concordance cached but freqs/colls result
                    caches cleared (comparable with mquery-cached; not measured
                    for `conc` where it equals kontext-warm)
  kontext-warm      KonText with everything cached (repeated request)

KonText caches are cleared via kontext_cache_clearer.py (needs the `scope` support).

Usage:
    KONTEXT_PASSWORD=... python3 kontext_vs_mquery.py \\
        --mquery http://127.0.0.1:8084 --mquery-cached http://127.0.0.1:8083 [--runs 5]

All requests are sequential (latency, not throughput).
"""

import argparse
import csv
import os
import statistics
import sys
import time
from dataclasses import dataclass, field
from typing import Callable, Dict, List, Optional

import requests

CORPUS = 'syn2020'
PAGE_SIZE = 40
FREQ_ITEMS = 50
COLL_ITEMS = 50
HTTP_TIMEOUT = 900
CACHE_HEADER = 'MQuery-Conc-Cache'
CACHE_TTL = '1h'

# (label, CQL, run derived ops (freqs/colls)?)
QUERIES = [
    ('small', '[lemma="hrad"]', True),
    ('medium', '[lemma="dům"]', True),
    ('medium2', '[tag="A.*"][lemma="dům"]', True),
    ('large', '[lemma="a"]', True),
    ('large2', '[tag="N.*"]', True),
    ('huge', '[]', False),
]

SERIES = ['mquery', 'mquery-cached', 'kontext-cold', 'kontext-concwarm', 'kontext-warm']


@dataclass
class Measurement:
    total: float
    size: Optional[int] = None    # conc size / num. of items
    check: str = ''               # a short fingerprint of the result (e.g. top item)
    breakdown: Dict[str, float] = field(default_factory=dict)
    cache: str = ''               # MQuery concordance cache status


class MQueryClient:

    def __init__(self, url: str, cache_ttl: Optional[str] = None):
        self.url = url.rstrip('/')
        self.s = requests.Session()
        if cache_ttl:
            self.s.headers[CACHE_HEADER] = cache_ttl

    def _get(self, path: str, **params):
        r = self.s.get(f'{self.url}{path}/{CORPUS}', params=params, timeout=HTTP_TIMEOUT)
        r.raise_for_status()
        return r.json(), r.headers.get(CACHE_HEADER, '')

    def conc(self, q: str) -> Measurement:
        t0 = time.perf_counter()
        d, cs = self._get('/concordance', q=q, maxRows=PAGE_SIZE, noShuffle=1)
        t = time.perf_counter() - t0
        assert len(d['lines']) > 0, d
        return Measurement(t, d['concSize'], f'lines={len(d["lines"])}', cache=cs)

    def freqs_word(self, q: str) -> Measurement:
        t0 = time.perf_counter()
        d, cs = self._get('/freqs', q=q, attr='word', matchCase=1, maxItems=FREQ_ITEMS, flimit=1)
        t = time.perf_counter() - t0
        top = d['freqs'][0]
        return Measurement(t, len(d['freqs']), f'{top["word"]}:{top["freq"]}', cache=cs)

    def freqs_tt(self, q: str) -> Measurement:
        t0 = time.perf_counter()
        d, cs = self._get('/text-types', q=q, attr='doc.txtype', maxItems=FREQ_ITEMS, flimit=1)
        t = time.perf_counter() - t0
        top = max(d['freqs'], key=lambda x: x['freq'])
        return Measurement(t, len(d['freqs']), f'{top["word"]}:{top["freq"]}', cache=cs)

    def colls(self, q: str) -> Measurement:
        t0 = time.perf_counter()
        d, cs = self._get(
            '/collocations', q=q, srchAttr='lemma', srchLeft=3, srchRight=3,
            measure='logDice', minCollFreq=3, maxItems=COLL_ITEMS)
        t = time.perf_counter() - t0
        top = d['colls'][0] if d['colls'] else {'word': '-', 'freq': 0}
        return Measurement(t, len(d['colls']), f'{top["word"]}:{top["freq"]}', cache=cs)


class KontextClient:

    def __init__(self, url: str, user: str, password: str, clearer_url: str):
        self.url = url.rstrip('/')
        self.clearer_url = clearer_url.rstrip('/')
        self.s = requests.Session()
        r = self.s.post(
            f'{self.url}/user/login', data={'username': user, 'password': password},
            allow_redirects=False, timeout=30)
        if 'kontext_jwt' not in self.s.cookies and 'kontext_session' not in self.s.cookies:
            raise RuntimeError(f'KonText login failed (HTTP {r.status_code})')

    def clear_cache(self, scope: str = 'all') -> dict:
        r = requests.post(
            f'{self.clearer_url}/clear', params={'corpus': CORPUS, 'scope': scope}, timeout=60)
        r.raise_for_status()
        return r.json()

    def _get(self, path: str, **params) -> dict:
        params.update(format='json', corpname=CORPUS)
        r = self.s.get(f'{self.url}{path}', params=params, timeout=HTTP_TIMEOUT)
        r.raise_for_status()
        d = r.json()
        errs = [m for m in d.get('messages', []) if m and m[0] == 'error']
        if errs:
            raise RuntimeError(f'KonText {path}: {errs}')
        return d

    def _submit(self, q: str) -> dict:
        # mimics the query form (async=True is what the UI sends)
        r = self.s.post(
            f'{self.url}/query_submit', params={'format': 'json'},
            json={
                'type': 'concQueryArgs',
                'queries': [{'qtype': 'advanced', 'corpname': CORPUS, 'query': q}],
                'no_query_history': True,
                'shuffle': False,
                'async': True,
            },
            timeout=HTTP_TIMEOUT)
        r.raise_for_status()
        return r.json()

    def _wait_finished(self, cid: str, poll: float = 0.02) -> int:
        while True:
            d = self._get('/get_conc_cache_status', q=cid)
            if d['finished']:
                return d['concsize']
            time.sleep(poll)

    def _submit_and_wait(self, q: str, bd: Dict[str, float]) -> str:
        t0 = time.perf_counter()
        sub = self._submit(q)
        cid = '~' + sub['conc_persistence_op_id']
        bd['submit'] = time.perf_counter() - t0
        if not sub['finished']:
            t1 = time.perf_counter()
            self._wait_finished(cid)
            bd['wait_finished'] = time.perf_counter() - t1
        return cid

    def conc(self, q: str) -> Measurement:
        """Time to the first page of the concordance (what the user sees first).
        The time until the concordance is complete is in the breakdown."""
        bd = {}
        t0 = time.perf_counter()
        sub = self._submit(q)
        cid = '~' + sub['conc_persistence_op_id']
        bd['submit'] = time.perf_counter() - t0
        t1 = time.perf_counter()
        d = self._get(
            '/view', q=cid, pagesize=PAGE_SIZE, fromp=1, attrs='word,lemma,sublemma,tag',
            attr_vmode='mouseover', viewmode='kwic')
        bd['view'] = time.perf_counter() - t1
        t_first_page = time.perf_counter() - t0
        assert len(d['Lines']) > 0, 'no lines'
        size = d['concsize']
        if not d['finished']:
            size = self._wait_finished(cid)
        bd['until_finished'] = time.perf_counter() - t0
        return Measurement(t_first_page, size, f'lines={len(d["Lines"])}', bd)

    def _freqs(self, q: str, fcrit: str, freq_type: str) -> Measurement:
        bd = {}
        t0 = time.perf_counter()
        cid = self._submit_and_wait(q, bd)
        t1 = time.perf_counter()
        d = self._get(
            '/freqs', q=cid, fcrit=fcrit, flimit=1, fpagesize=FREQ_ITEMS, freq_type=freq_type,
            freq_sort='freq')
        bd['freqs'] = time.perf_counter() - t1
        t = time.perf_counter() - t0
        items = d['Blocks'][0]['Items']
        top = max(items, key=lambda x: x['freq'])
        return Measurement(t, len(items), f'{top["Word"][0]["n"]}:{top["freq"]}', bd)

    def freqs_word(self, q: str) -> Measurement:
        return self._freqs(q, 'word/e 0~0>0', 'tokens')

    def freqs_tt(self, q: str) -> Measurement:
        return self._freqs(q, 'doc.txtype 0', 'text-types')

    def colls(self, q: str) -> Measurement:
        bd = {}
        t0 = time.perf_counter()
        cid = self._submit_and_wait(q, bd)
        t1 = time.perf_counter()
        d = self._get(
            '/collx', q=cid, cattr='lemma', cfromw=-3, ctow=3, cminfreq=3, cminbgr=3,
            cbgrfns='d', csortfn='d', citemsperpage=COLL_ITEMS, collpage=1)
        bd['collx'] = time.perf_counter() - t1
        t = time.perf_counter() - t0
        top = d['Items'][0] if d['Items'] else {'str': '-', 'freq': 0}
        return Measurement(t, len(d['Items']), f'{top["str"]}:{top["freq"]}', bd)


OPS = ['conc', 'freqs_word', 'freqs_tt', 'colls']


def pct(vals: List[float], p: float) -> float:
    s = sorted(vals)
    k = (len(s) - 1) * p
    lo, hi = int(k), min(int(k) + 1, len(s) - 1)
    return s[lo] + (s[hi] - s[lo]) * (k - lo)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--mquery', default='http://127.0.0.1:8084', help='instance WITHOUT conc. cache')
    ap.add_argument('--mquery-cached', default='http://127.0.0.1:8083', help='instance WITH conc. cache')
    ap.add_argument('--kontext', default='http://kontext.korpus.test')
    ap.add_argument('--clearer', default='http://10.0.3.32:8099')
    ap.add_argument('--user', default='tomas')
    ap.add_argument('--runs', type=int, default=5)
    ap.add_argument('--only', default='', help='comma-separated ops subset: ' + ','.join(OPS))
    ap.add_argument('--queries', default='', help='comma-separated query labels subset')
    ap.add_argument('--out', default=os.path.join(os.path.dirname(os.path.abspath(__file__)), 'results'))
    args = ap.parse_args()

    password = os.environ.get('KONTEXT_PASSWORD')
    if not password:
        sys.exit('KONTEXT_PASSWORD env variable required')
    ops = args.only.split(',') if args.only else OPS
    qlabels = set(args.queries.split(',')) if args.queries else None

    mq = MQueryClient(args.mquery)
    mqc = MQueryClient(args.mquery_cached, cache_ttl=CACHE_TTL)
    kt = KontextClient(args.kontext, args.user, password, args.clearer)
    if kt.clear_cache('results').get('scope') != 'results':
        sys.exit('the KonText cache clearer does not support `scope` - please restart it with the new version')

    os.makedirs(args.out, exist_ok=True)
    ts = time.strftime('%Y%m%d-%H%M%S')
    raw_path = os.path.join(args.out, f'raw-{ts}.csv')
    raw_f = open(raw_path, 'w', newline='')
    raw = csv.writer(raw_f)
    raw.writerow(['query', 'cql', 'op', 'series', 'run', 'total_s', 'size', 'check', 'mq_cache', 'breakdown'])

    results: Dict[tuple, List[Measurement]] = {}
    errors: List[str] = []
    notes: List[str] = []

    def measure(fn: Callable, cql: str) -> Measurement:
        try:
            return fn(cql)
        except Exception as ex:
            body = ''
            if isinstance(ex, requests.HTTPError) and ex.response is not None:
                body = ex.response.text[:300].replace('\n', ' ')
            return Measurement(float('nan'), None, f'ERROR {ex} {body}')

    def record(qlabel, cql, op, series, run, m: Measurement):
        if m.check.startswith('ERROR'):
            errors.append(f'{qlabel} {op} {series} run={run}: {m.check}')
            raw.writerow([qlabel, cql, op, series, run, '', '', m.check, '', ''])
            raw_f.flush()
            print(f'  {series:16s} run={run} {m.check}', flush=True)
            return
        if series == 'mquery-cached' and m.cache != 'hit':
            notes.append(f'{qlabel} {op} run={run}: expected MQuery cache `hit`, got `{m.cache}`')
        results.setdefault((qlabel, op, series), []).append(m)
        bd = ' '.join(f'{k}={v:.3f}' for k, v in m.breakdown.items())
        raw.writerow([qlabel, cql, op, series, run, f'{m.total:.4f}', m.size, m.check, m.cache, bd])
        raw_f.flush()
        print(f'  {series:16s} run={run} {m.total:8.3f}s size={m.size} {m.check} {m.cache} {bd}', flush=True)

    for qlabel, cql, derived in QUERIES:
        if qlabels and qlabel not in qlabels:
            continue
        for op in ops:
            if op != 'conc' and not derived:
                continue
            print(f'== {qlabel} {cql} :: {op}', flush=True)
            mq_series = [('mquery', getattr(mq, op)), ('mquery-cached', getattr(mqc, op))]
            kt_fn: Callable = getattr(kt, op)
            # warm-up (discarded): OS page cache for both systems,
            # stores the concordance in the MQuery cache
            for name, fn in mq_series:
                m = measure(fn, cql)
                if m.check.startswith('ERROR'):
                    record(qlabel, cql, op, name, 'warmup', m)
                elif name == 'mquery-cached' and m.cache not in ('hit', 'stored'):
                    notes.append(f'{qlabel} {op} warm-up: MQuery cache status `{m.cache}`')
            kt.clear_cache('all')
            m = measure(kt_fn, cql)
            if m.check.startswith('ERROR'):
                record(qlabel, cql, op, 'kontext-cold', 'warmup', m)

            for run in range(args.runs):
                # alternate order to avoid systematic bias
                if run % 2 == 0:
                    for name, fn in mq_series:
                        record(qlabel, cql, op, name, run, measure(fn, cql))
                kt.clear_cache('all')
                record(qlabel, cql, op, 'kontext-cold', run, measure(kt_fn, cql))
                if op != 'conc':
                    kt.clear_cache('results')
                    record(qlabel, cql, op, 'kontext-concwarm', run, measure(kt_fn, cql))
                record(qlabel, cql, op, 'kontext-warm', run, measure(kt_fn, cql))
                if run % 2 == 1:
                    for name, fn in mq_series:
                        record(qlabel, cql, op, name, run, measure(fn, cql))
    raw_f.close()

    # summary
    lines = [
        f'# MQuery vs KonText latency ({CORPUS}, {args.runs} runs, {ts})', '',
        'Times in ms: median (min–p90).', '',
        '- **MQ** = MQuery without cache, **MQ cached** = MQuery with the concordance cached',
        '- **KT cold** = all KonText caches cleared, **KT conc cached** = KonText concordance cached '
        'but freqs/colls results not, **KT warm** = everything cached',
        '- ratios: KT cold / MQ (both without any cache), KT conc cached / MQ cached (both with only '
        'the concordance cached); > 1 means MQuery is faster', '',
        '| query | op | MQ | MQ cached | KT cold | KT conc cached | KT warm | KT cold / MQ '
        '| KT conc cached / MQ cached | sizes MQ / KT |',
        '|---|---|---|---|---|---|---|---|---|---|',
    ]

    def cell(ms: Optional[List[Measurement]]) -> str:
        if not ms:
            return '–'
        v = [m.total * 1000 for m in ms]
        return f'{statistics.median(v):.0f} ({min(v):.0f}–{pct(v, 0.9):.0f})'

    def med(ms):
        return statistics.median([m.total for m in ms]) if ms else None

    def ratio(a, b):
        return f'{med(a) / med(b):.2f}×' if a and b else '–'

    for qlabel, cql, _ in QUERIES:
        for op in ops:
            r = {s: results.get((qlabel, op, s)) for s in SERIES}
            if not r['mquery']:
                continue
            # for `conc`, KonText "concordance cached" equals "warm"
            ktcc = r['kontext-concwarm'] if op != 'conc' else r['kontext-warm']
            sizes = ''
            if r['kontext-cold']:
                sizes = (f'{r["mquery"][0].size} {r["mquery"][0].check} / '
                         f'{r["kontext-cold"][0].size} {r["kontext-cold"][0].check}')
            lines.append(
                f'| {qlabel} `{cql}` | {op} | {cell(r["mquery"])} | {cell(r["mquery-cached"])} '
                f'| {cell(r["kontext-cold"])} | {cell(ktcc)} | {cell(r["kontext-warm"])} '
                f'| {ratio(r["kontext-cold"], r["mquery"])} | {ratio(ktcc, r["mquery-cached"])} | {sizes} |')

    lines += ['', '## KonText breakdown (median ms)', '', '| query | op | series | steps |', '|---|---|---|---|']
    for qlabel, cql, _ in QUERIES:
        for op in ops:
            for s in ('kontext-cold', 'kontext-concwarm', 'kontext-warm'):
                ms = results.get((qlabel, op, s))
                if not ms:
                    continue
                keys = list(dict.fromkeys(k for m in ms for k in m.breakdown))
                steps = ', '.join(
                    f'{k}={statistics.median([m.breakdown.get(k, 0) for m in ms]) * 1000:.0f}' for k in keys)
                lines.append(f'| {qlabel} | {op} | {s} | {steps} |')

    if notes:
        lines += ['', f'## Notes ({len(notes)})', ''] + [f'- {n}' for n in notes]
    if errors:
        lines += ['', f'## Errors ({len(errors)})', ''] + [f'- {e}' for e in errors]
    summary = '\n'.join(lines) + '\n'
    sum_path = os.path.join(args.out, f'summary-{ts}.md')
    with open(sum_path, 'w') as f:
        f.write(summary)
    print('\n' + summary)
    print(f'raw: {raw_path}\nsummary: {sum_path}')


if __name__ == '__main__':
    main()
