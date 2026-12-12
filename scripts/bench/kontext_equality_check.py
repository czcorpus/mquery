#!/usr/bin/env python3
"""
Compare MQuery operation chains (POST /concordance, /freqs, /collocations)
with the KonText legacy (PyConc) backend.

Each chain is translated to KonText raw `q` operations and sent to KonText's
/view (lines, concsize), /freqs (KWIC frequencies) and /collx (collocations).
MQuery receives the same chain as JSON. Compared: concordance size, line
positions (in order), line text (left/KWIC/right, whitespace normalized),
KWIC word/i frequencies and collocations (lemma, -3..3; logDice for each chain,
all other measures for the plain query). Then multi-level frequencies
(MQuery /freqs-ml vs. KonText /freqs with the same fcrit) are compared
for FREQS_ML_CASES.

usage: kontext_equality_check.py MQUERY_URL KONTEXT_URL CORPUS [--lines N]
e.g.:  KONTEXT_AUTH_FILE=/path/to/file kontext_equality_check.py \
           http://127.0.0.1:8082 http://kontext.korpus.test syn2020

KonText /collx requires a logged-in user. Credentials (`user:password`) are read
from the file given by --kontext-auth-file or the KONTEXT_AUTH_FILE env. variable,
or from the KONTEXT_AUTH env. variable (never pass them as arguments). Without
credentials, collocations are skipped.

Notes:
- `shuffle` is not compared (different RNG than KonText's `f`).
- By default, KonText's conc cache is bypassed (see KT_CACHE_BUST).
- Sorting uses the attribute LOCALE resolved by Manatee; if the two backends
  resolve it differently (e.g. registry without ENCODING -> "C" on one side),
  sorted chains differ in collation only.
"""
import argparse
import http.cookiejar
import json
import os
import random
import sys
import urllib.parse
import urllib.request

LEFT_CTX = '-5'
RIGHT_CTX = '5'


def sort_crit(levels):
    items = []
    for lev in levels:
        flags = ('i' if lev.get('ignoreCase') else '') + ('r' if lev.get('retrograde') else '')
        items.append(lev['attr'] + ('/' + flags if flags else '') + ' ' + lev['ctx'])
    return ' '.join(items)


# Number of trailing spaces appended to the first KonText op (run-unique cache key).
# KonText's conc cache returns wrong lines for some reloaded chains (e.g. swapKwicColl,
# sample after sort), so by default each run compares with freshly calculated results.
KT_CACHE_BUST = 0


def to_kontext_ops(ops):
    ans = []
    for op in ops:
        t = op['op']
        if t == 'query':
            ans.append('a{},{}{}'.format(op.get('defaultAttr', 'word'), op['q'], ' ' * KT_CACHE_BUST))
        elif t == 'filter':
            c = 'p' if op.get('positive', True) else 'n'
            if op.get('excludeKwic'):
                c = c.upper()
            ans.append('{}{} {} {} {}'.format(c, op['from'], op['to'], op.get('rank', 1), op['q']))
        elif t == 'sort':
            ans.append('s' + sort_crit(op['levels']))
        elif t == 'sample':
            ans.append('r{}'.format(op['size']))
        elif t == 'removeNested':
            ans.append('D')
        elif t == 'firstInStruct':
            ans.append('F' + op['struct'])
        elif t == 'swapKwicColl':
            ans.append('x{}'.format(op['coll']))
        else:
            raise ValueError('unsupported op for comparison: ' + t)
    return ans


# KonText requests go through a cookie-aware opener (login session)
KT_OPENER = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))


def kontext_login(kt, credentials):
    user, password = credentials.split(':', 1)
    data = urllib.parse.urlencode({'username': user, 'password': password}).encode('utf-8')
    with KT_OPENER.open(kt + '/user/login', data=data, timeout=60) as resp:
        resp.read()  # a failed login shows up later as HTTP 403 from /collx


def http_get(url, params, timeout=300):
    full = url + '?' + urllib.parse.urlencode(params, doseq=True)
    with KT_OPENER.open(full, timeout=timeout) as resp:
        return json.load(resp)


def http_post(url, body, timeout=300):
    req = urllib.request.Request(
        url, data=json.dumps(body).encode('utf-8'),
        headers={'Content-Type': 'application/json'}, method='POST')
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            return json.load(resp)
    except urllib.error.HTTPError as ex:
        raise RuntimeError('HTTP {}: {}'.format(ex.code, ex.read().decode('utf-8', 'replace')))


def norm_text(*parts):
    return ' '.join(' '.join(parts).split())


def kt_line_text(line):
    # structure tags are shown e.g. for logged-in users with `structs` view settings
    def j(items):
        return ' '.join(x.get('str', '') for x in items if 'strc' not in x.get('class', '').split())
    return norm_text(j(line['Left']), j(line['Kwic']), j(line['Right']))


def mq_line_text(line):
    def j(items):
        return ' '.join(items[0::2])
    return norm_text(j(line['left']), j(line['kwic']), j(line['right']))


def kontext_conc(kt, corpus, ops, nlines):
    d = http_get(kt + '/view', {
        'corpname': corpus, 'q': to_kontext_ops(ops), 'format': 'json',
        'pagesize': nlines, 'shuffle': 0, 'kwicleftctx': LEFT_CTX,
        'kwicrightctx': RIGHT_CTX, 'refs': '#'})
    if d.get('messages') and any(m[0] == 'error' for m in d['messages']):
        raise RuntimeError('KonText error: {}'.format(d['messages']))
    lines = [(ln['toknum'], kt_line_text(ln)) for ln in d.get('Lines', [])]
    # after a sample (`r`) KonText reports the pre-sample size as `concsize`
    return d.get('sampled_size') or d['concsize'], lines


def mquery_conc(mq, corpus, ops, nlines):
    d = http_post(mq + '/concordance/' + corpus, {
        'ops': ops, 'format': 'kwiclines', 'maxRows': nlines,
        'leftCtx': LEFT_CTX, 'rightCtx': RIGHT_CTX})
    lines = [(ln['pos'], mq_line_text(ln)) for ln in d.get('lines', [])]
    return d['concSize'], lines


def kontext_freqs(kt, corpus, ops):
    d = http_get(kt + '/freqs', {
        'corpname': corpus, 'q': to_kontext_ops(ops), 'format': 'json',
        'fcrit': 'word/i 0~0>0', 'flimit': 1, 'fpage': 1, 'fpagesize': 100000})
    items = d['Blocks'][0]['Items']
    # Manatee separates multi-token values by double spaces; MQuery normalizes them
    return {' '.join(it['Word'][0]['n'].split()): it['freq'] for it in items}


def mquery_freqs(mq, corpus, ops):
    d = http_post(mq + '/freqs/' + corpus, {
        'ops': ops, 'attr': 'word', 'matchCase': False, 'flimit': 1, 'maxItems': 100000})
    return {it['word']: it['freq'] for it in d.get('freqs', [])}


# MQuery measure -> KonText (Manatee) collocation function code
COLL_MEASURES = {
    'logDice': 'd', 'tScore': 't', 'mutualInfo': 'm', 'mutualInfo3': '3',
    'logLikelihood': 'l', 'minSensitivity': 's', 'mutualInfoLogF': 'p', 'relFreq': 'r', 'absFreq': 'f'}
COLL_ATTR = 'lemma'
COLL_RANGE = (-3, 3)
COLL_MIN_FREQ = 3
COLL_ITEMS = 50


def kontext_colls(kt, corpus, ops, measure):
    q = to_kontext_ops(ops)
    # collx requires an existing concordance
    http_get(kt + '/view', {'corpname': corpus, 'q': q, 'format': 'json', 'pagesize': 1, 'shuffle': 0})
    fn = COLL_MEASURES[measure]
    d = http_get(kt + '/collx', {
        'corpname': corpus, 'q': q, 'format': 'json', 'cattr': COLL_ATTR,
        'cfromw': COLL_RANGE[0], 'ctow': COLL_RANGE[1], 'cminfreq': COLL_MIN_FREQ,
        'cminbgr': COLL_MIN_FREQ, 'cbgrfns': fn, 'csortfn': fn, 'citemsperpage': COLL_ITEMS,
        'collpage': 1})
    if d.get('messages') and any(m[0] == 'error' for m in d['messages']):
        raise RuntimeError('KonText error: {}'.format(d['messages']))
    return [(it['str'], it['freq'], float(it['Stats'][0]['s'])) for it in d.get('Items', [])]


def mquery_colls(mq, corpus, ops, measure, conc_size):
    # KonText calls CollocItems with maxitems = conc size and pages the result itself.
    # Manatee's top-N selection orders ties differently for different N, so we do the same.
    d = http_post(mq + '/collocations/' + corpus, {
        'ops': ops, 'srchAttr': COLL_ATTR, 'srchLeft': -COLL_RANGE[0], 'srchRight': COLL_RANGE[1],
        'minCollFreq': COLL_MIN_FREQ, 'minCorpFreq': COLL_MIN_FREQ, 'measure': measure,
        'maxItems': max(conc_size, COLL_ITEMS)})
    return [(it['word'], it['freq'], it['score']) for it in d.get('colls', [])][:COLL_ITEMS]


def compare_colls(kc, mc):
    """KonText formats scores with 3 decimal places"""
    if len(kc) != len(mc):
        return 'colls: {} vs {} items'.format(len(kc), len(mc))
    for i, (a, b) in enumerate(zip(kc, mc)):
        if a[0] != b[0] or a[1] != b[1] or abs(a[2] - b[2]) > 0.0006:
            return 'colls differ at item {}: kontext {} vs mquery {}'.format(i, a, b)
    return None


def kontext_freqs_ml(kt, corpus, ops, fcrit):
    q = to_kontext_ops(ops)
    # KonText requires an existing concordance
    http_get(kt + '/view', {'corpname': corpus, 'q': q, 'format': 'json', 'pagesize': 1, 'shuffle': 0})
    d = http_get(kt + '/freqs', {
        'corpname': corpus, 'q': q, 'format': 'json', 'fcrit': fcrit, 'flimit': 1,
        'fpage': 1, 'fpagesize': 100000})
    if d.get('messages') and any(m[0] == 'error' for m in d['messages']):
        raise RuntimeError('KonText error: {}'.format(d['messages'][0][1]))
    return {
        tuple(' '.join(w['n'].split()) for w in it['Word']): (it['freq'], it['norm'])
        for it in d['Blocks'][0]['Items']}


def mquery_freqs_ml(mq, corpus, ops, levels):
    d = http_post(mq + '/freqs-ml/' + corpus, {
        'ops': ops, 'levels': levels, 'flimit': 1, 'maxItems': 100000})
    return d['fcrit'], {tuple(it['values']): (it['freq'], it['base']) for it in d['items']}


BASE = {'op': 'query', 'q': '[lemma="pejsek"]', 'defaultAttr': 'lemma'}
BASE_WORD = {'op': 'query', 'q': '"pes"'}
FILT_ADJ = {'op': 'filter', 'positive': True, 'q': '[tag="A.*"]', 'from': '-1', 'to': '-1', 'rank': 1}

CHAINS = [
    ('plain query', [BASE]),
    ('plain query (default attr word)', [BASE_WORD]),
    ('positive filter', [BASE, FILT_ADJ]),
    ('negative filter', [BASE, dict(FILT_ADJ, positive=False)]),
    ('filter range -3..3, rank -1', [BASE, {
        'op': 'filter', 'positive': True, 'q': '[lemma="malý"]', 'from': '-3', 'to': '3', 'rank': -1}]),
    ('filter excludeKwic', [BASE, {
        'op': 'filter', 'positive': True, 'q': '[lemma="pejsek"]', 'from': '-5', 'to': '5', 'rank': 1,
        'excludeKwic': True}]),
    ('filter struct range -1:s 1:s', [BASE, {
        'op': 'filter', 'positive': True, 'q': '[lemma="kočka"]', 'from': '-1:s', 'to': '1:s', 'rank': 1}]),
    ('sort word/i left', [BASE, {'op': 'sort', 'levels': [
        {'attr': 'word', 'ignoreCase': True, 'ctx': '-1<0'}]}]),
    ('multi-level sort', [BASE, {'op': 'sort', 'levels': [
        {'attr': 'word', 'ignoreCase': True, 'ctx': '-1<0'},
        {'attr': 'lemma', 'ctx': '1>0'}]}]),
    ('retrograde sort kwic', [BASE, {'op': 'sort', 'levels': [
        {'attr': 'word', 'retrograde': True, 'ctx': '0~0>0'}]}]),
    ('sample 100', [BASE, {'op': 'sample', 'size': 100}]),
    ('sort then sample', [BASE, {'op': 'sort', 'levels': [
        {'attr': 'word', 'ignoreCase': True, 'ctx': '1>0'}]}, {'op': 'sample', 'size': 50}]),
    ('firstInStruct doc', [BASE, {'op': 'firstInStruct', 'struct': 'doc'}]),
    ('removeNested', [{'op': 'query', 'q': '[tag="A.*"]{1,3}[lemma="pes"]'}, {'op': 'removeNested'}]),
    ('swapKwicColl after filter', [BASE, FILT_ADJ, {'op': 'swapKwicColl', 'coll': 1}]),
    ('filter + sort + firstInStruct', [BASE, FILT_ADJ, {'op': 'sort', 'levels': [
        {'attr': 'lemma', 'ctx': '-1<0'}]}, {'op': 'firstInStruct', 'struct': 'doc'}]),
]


# (name, chain, levels); levels with structural attributes are tested only
# as a single level (KonText fails with multi-level ones)
FREQS_ML_CASES = [
    ('left word + KWIC lemma', [BASE], [
        {'attr': 'word', 'ignoreCase': True, 'ctx': '-1<0'}, {'attr': 'lemma'}]),
    ('filtered, tag right + KWIC word', [BASE, FILT_ADJ], [
        {'attr': 'tag', 'ctx': '1>0'}, {'attr': 'word', 'ignoreCase': True, 'ctx': '0~0>0'}]),
    ('multi-token KWIC + lemma after', [{'op': 'query', 'q': '[tag="A.*"]{1,3}[lemma="pes"]'}, {'op': 'removeNested'}], [
        {'attr': 'word', 'ctx': '0~0>0'}, {'attr': 'lemma', 'ctx': '1>0'}]),
    ('context range, three levels', [BASE, {'op': 'firstInStruct', 'struct': 'doc'}], [
        {'attr': 'lemma', 'ctx': '-2<0~-1<0'}, {'attr': 'word', 'ignoreCase': True}, {'attr': 'tag', 'ctx': '1>0'}]),
    ('structural attribute', [BASE], [{'attr': 'doc.txtype_group', 'ctx': '0'}]),
]


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('mquery')
    ap.add_argument('kontext')
    ap.add_argument('corpus')
    ap.add_argument('--lines', type=int, default=500)
    ap.add_argument('--no-freqs', action='store_true')
    ap.add_argument('--no-colls', action='store_true')
    ap.add_argument('--kontext-auth-file', default=os.environ.get('KONTEXT_AUTH_FILE'),
                    help='file with `user:password` for KonText (needed for collocations)')
    ap.add_argument('--kontext-cached', action='store_true',
                    help='do not bypass KonText conc cache')
    args = ap.parse_args()
    global KT_CACHE_BUST
    if not args.kontext_cached:
        KT_CACHE_BUST = random.randint(1, 500)
    mq, kt = args.mquery.rstrip('/'), args.kontext.rstrip('/')
    credentials = os.environ.get('KONTEXT_AUTH')
    if args.kontext_auth_file:
        with open(args.kontext_auth_file) as fr:
            credentials = fr.read().strip()
    do_colls = not args.no_colls
    if do_colls and not credentials:
        print('no KonText credentials -> skipping collocations\n')
        do_colls = False
    elif do_colls:
        kontext_login(kt, credentials)

    failed = 0
    for name, ops in CHAINS:
        problems = []
        try:
            ksize, klines = kontext_conc(kt, args.corpus, ops, args.lines)
            msize, mlines = mquery_conc(mq, args.corpus, ops, args.lines)
            if ksize != msize:
                problems.append('size: kontext={} mquery={}'.format(ksize, msize))
            kpos, mpos = [x[0] for x in klines], [x[0] for x in mlines]
            if kpos != mpos:
                idx = next((i for i, (a, b) in enumerate(zip(kpos, mpos)) if a != b), min(len(kpos), len(mpos)))
                problems.append('positions differ from line {} (kontext {} lines, mquery {} lines): {} vs {}'.format(
                    idx, len(kpos), len(mpos), kpos[idx:idx + 3], mpos[idx:idx + 3]))
            else:
                for i, (a, b) in enumerate(zip(klines, mlines)):
                    if a[1] != b[1]:
                        problems.append('text differs at line {} (pos {}):\n    kontext: {}\n    mquery:  {}'.format(
                            i, a[0], a[1], b[1]))
                        break
            if not args.no_freqs:
                kf, mf = kontext_freqs(kt, args.corpus, ops), mquery_freqs(mq, args.corpus, ops)
                if kf != mf:
                    diff = sorted(set(kf.items()) ^ set(mf.items()))[:6]
                    problems.append('freqs differ ({} vs {} items), e.g. {}'.format(len(kf), len(mf), diff))
            if do_colls:
                measures = list(COLL_MEASURES) if ops == CHAINS[0][1] else ['logDice']
                for measure in measures:
                    err = compare_colls(
                        kontext_colls(kt, args.corpus, ops, measure),
                        mquery_colls(mq, args.corpus, ops, measure, msize))
                    if err:
                        problems.append('{} {}'.format(measure, err))
            summary = 'size={}, lines={}'.format(msize, len(mlines))
        except Exception as ex:
            problems.append('error: {}'.format(ex))
            summary = ''
        if problems:
            failed += 1
            print('FAIL {}: {}'.format(name, summary))
            for p in problems:
                print('  - ' + p)
        else:
            print('OK   {}: {}'.format(name, summary))
    print('\n{} of {} chains differ\n'.format(failed, len(CHAINS)))

    failed_ml = 0
    for name, ops, levels in FREQS_ML_CASES:
        try:
            fcrit, mf = mquery_freqs_ml(mq, args.corpus, ops, levels)
            kf = kontext_freqs_ml(kt, args.corpus, ops, fcrit)
            if kf == mf:
                print('OK   freqs-ml {}: {} items, fcrit={}'.format(name, len(mf), fcrit))
                continue
            diff = sorted(set(kf.items()) ^ set(mf.items()))[:6]
            problem = '{} vs {} items, e.g. {}'.format(len(kf), len(mf), diff)
        except Exception as ex:
            problem = 'error: {}'.format(ex)
        failed_ml += 1
        print('FAIL freqs-ml {}:\n  - {}'.format(name, problem))
    print('\n{} of {} freqs-ml cases differ'.format(failed_ml, len(FREQS_ML_CASES)))
    sys.exit(1 if failed or failed_ml else 0)


if __name__ == '__main__':
    main()
