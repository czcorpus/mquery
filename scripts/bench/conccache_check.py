#!/usr/bin/env python3
"""
End-to-end check of the MQuery concordance cache (MQuery-Conc-Cache header).

For each query and endpoint it compares a response calculated without the
cache (baseline) with a response produced from a cached concordance.
The concordance is stored by a *different* endpoint than the checked one
(collocations), so the test also verifies sharing across endpoints.

Requires an MQuery instance with `corpora.concCache` enabled whose cache
directory is passed via --cache-dir (the script clears it).

Usage:
    python3 conccache_check.py --url http://127.0.0.1:8083 --cache-dir /tmp/ccitest/cache
"""

import argparse
import glob
import os
import shutil
import sys
import time

import requests

HEADER = 'MQuery-Conc-Cache'
CORPUS = 'syn2020'

QUERIES = [
    '[lemma="hrad"]',
    '[lemma="dům"]',
    '[tag="A.*"][lemma="dům"]',
    '[lemma="a"]',
]

COLLS = dict(srchAttr='lemma', srchLeft=3, srchRight=3, measure='logDice', minCollFreq=3, maxItems=50)

ENDPOINTS = [
    ('concordance', '/concordance', dict(maxRows=40, noShuffle=1)),
    ('concordance-shuffled', '/concordance', dict(maxRows=40)),
    ('concordance-offset', '/concordance', dict(maxRows=20, rowsOffset=100, noShuffle=1)),
    ('concordance-coll', '/concordance', dict(maxRows=40, noShuffle=1, coll='[lemma="velký"]', collRange='-3,3')),
    ('freqs', '/freqs', dict(attr='word', matchCase=1, maxItems=50)),
    ('text-types', '/text-types', dict(attr='doc.txtype', maxItems=50)),
    ('term-frequency', '/term-frequency', dict()),
    ('collocations', '/collocations', COLLS),
]


def get(base, path, q, params, cache_ttl=None):
    headers = {HEADER: cache_ttl} if cache_ttl else {}
    t0 = time.perf_counter()
    r = requests.get(f'{base}{path}/{CORPUS}', params=dict(params, q=q), headers=headers, timeout=600)
    dt = time.perf_counter() - t0
    r.raise_for_status()
    return r.json(), r.headers.get(HEADER, ''), dt


def clear(cache_dir):
    for p in glob.glob(os.path.join(cache_dir, '*')):
        shutil.rmtree(p) if os.path.isdir(p) else os.unlink(p)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--url', default='http://127.0.0.1:8083')
    ap.add_argument('--cache-dir', required=True)
    args = ap.parse_args()
    failures = []

    def check(cond, msg):
        if not cond:
            failures.append(msg)
            print(f'    FAIL: {msg}')

    for q in QUERIES:
        print(f'== {q}')
        clear(args.cache_dir)
        baselines = {}
        for name, path, params in ENDPOINTS:
            body, status, dt = get(args.url, path, q, params)
            check(status == 'miss', f'{q} {name}: expected miss before storing, got `{status}`')
            baselines[name] = body
        # store via collocations
        _, status, dt_store = get(args.url, '/collocations', q, COLLS, cache_ttl='5m')
        check(status == 'stored', f'{q}: expected `stored`, got `{status}`')
        files = glob.glob(os.path.join(args.cache_dir, CORPUS, '*.conc'))
        tmp = glob.glob(os.path.join(args.cache_dir, CORPUS, '*.tmp.*'))
        check(len(files) == 1 and not tmp, f'{q}: expected 1 cache file and no tmp, got {files} {tmp}')
        if files:
            remaining = os.path.getmtime(files[0]) - time.time()
            check(250 < remaining <= 301, f'{q}: unexpected expiry in {remaining:.0f}s')
        print(f'  stored in {dt_store:.3f}s, file size {os.path.getsize(files[0]) if files else 0}')
        for name, path, params in ENDPOINTS:
            body, status, dt = get(args.url, path, q, params)
            check(status == 'hit', f'{q} {name}: expected hit, got `{status}`')
            same = body == baselines[name]
            check(same, f'{q} {name}: cached result differs from baseline')
            print(f'  {name:22s} {status:5s} {dt:7.3f}s identical={same}')

    # a corrupted file must be detected, removed and replaced
    q = QUERIES[0]
    print(f'== corrupted file ({q})')
    clear(args.cache_dir)
    get(args.url, '/collocations', q, COLLS, cache_ttl='5m')
    path = glob.glob(os.path.join(args.cache_dir, CORPUS, '*.conc'))[0]
    mtime = os.path.getmtime(path)
    with open(path, 'r+b') as f:
        f.truncate(os.path.getsize(path) // 2)
    os.utime(path, (mtime, mtime))
    body, status, _ = get(args.url, '/freqs', q, dict(attr='word', matchCase=1, maxItems=50), cache_ttl='5m')
    check(status == 'stored', f'corrupted: expected recalculation + `stored`, got `{status}`')
    _, status, _ = get(args.url, '/freqs', q, dict(attr='word', matchCase=1, maxItems=50))
    check(status == 'hit', f'corrupted: expected `hit` after re-store, got `{status}`')
    print(f'  ok' if not failures else '')

    # invalid header
    r = requests.get(f'{args.url}/freqs/{CORPUS}', params=dict(q=q), headers={HEADER: 'foo'}, timeout=60)
    check(r.status_code == 400, f'invalid header: expected 400, got {r.status_code}')

    print()
    if failures:
        print(f'{len(failures)} FAILURES')
        sys.exit(1)
    print('ALL OK')


if __name__ == '__main__':
    main()
