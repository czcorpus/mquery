#!/usr/bin/env python3
"""
End-to-end check of concordances defined by a chain of operations (`ops`).

It checks invariants of the operations (e.g. positive + negative filter = all lines),
equality of GET and POST variants, determinism of `sample` and `shuffle`, results of
freqs/colls/term-frequency on a chain, error reporting (`opIndex`, `code`) and the
concordance cache incl. loading of a cached prefix of a chain.

The checks are written for the `susanne` corpus (lemma, tag, doc.file). For the cache
checks, `corpora.concCache` must be enabled.

Usage:
    python3 concops_check.py [URL] [CORPUS]
    python3 concops_check.py http://127.0.0.1:8082 susanne
"""
import json
import sys
import urllib.parse
import urllib.request

BASE = sys.argv[1] if len(sys.argv) > 1 else 'http://127.0.0.1:8082'
CORP = sys.argv[2] if len(sys.argv) > 2 else 'susanne'
FAILED = []


def call(endpoint, body=None, get=None, headers=None):
    url = f'{BASE}/{endpoint}/{CORP}'
    data = None
    hdrs = dict(headers or {})
    if get is not None:
        url += '?' + urllib.parse.urlencode(get)
    if body is not None:
        data = json.dumps(body).encode()
        hdrs['Content-Type'] = 'application/json'
    req = urllib.request.Request(url, data=data, headers=hdrs, method='POST' if body is not None else 'GET')
    try:
        with urllib.request.urlopen(req) as resp:
            return resp.status, json.loads(resp.read()), resp.headers.get('MQuery-Conc-Cache')
    except urllib.error.HTTPError as ex:
        return ex.code, json.loads(ex.read()), ex.headers.get('MQuery-Conc-Cache')


def check(name, cond, info=''):
    print(('OK   ' if cond else 'FAIL ') + name + (f'  [{info}]' if info else ''))
    if not cond:
        FAILED.append(name)


def words(line, part):
    return [t['word'] for t in line.get(part, []) if isinstance(t, dict) and 'word' in t]


def kwic_lines(d):
    return [json.dumps(l, sort_keys=True) for l in d['lines']]


Q = {'op': 'query', 'q': '[lemma="man"]'}
ADJ_LEFT = {'op': 'filter', 'positive': True, 'q': '[tag="J.*"]', 'from': '-1', 'to': '-1'}
ADJ_LEFT_NEG = dict(ADJ_LEFT, positive=False)

# --- plain query vs. chain
_, base, _ = call('concordance', get={'q': Q['q'], 'noShuffle': 1, 'maxRows': 1000})
_, base2, _ = call('concordance', body={'ops': [Q], 'maxRows': 1000})
check('single-query chain = noShuffle query', kwic_lines(base) == kwic_lines(base2), base['concSize'])
total = base['concSize']

# --- filters
st, pos, _ = call('concordance', body={'ops': [Q, ADJ_LEFT], 'maxRows': 1000})
_, neg, _ = call('concordance', body={'ops': [Q, ADJ_LEFT_NEG], 'maxRows': 1000})
check('filter status', st == 200, pos.get('error'))
check('positive + negative filter = total', pos['concSize'] + neg['concSize'] == total,
      f"{pos['concSize']} + {neg['concSize']} vs {total}")
check('positive filter non-trivial', 0 < pos['concSize'] < total)
_, pos_get, _ = call('concordance', get={'ops': json.dumps([Q, ADJ_LEFT]), 'maxRows': 1000})
check('GET ops = POST ops', kwic_lines(pos_get) == kwic_lines(pos))

# --- sort by the word left of KWIC
SORT = {'op': 'sort', 'levels': [{'attr': 'word', 'ignoreCase': True, 'ctx': '-1<0'}]}
_, srt, _ = call('concordance', body={'ops': [Q, ADJ_LEFT, SORT], 'maxRows': 1000})
check('sort keeps size', srt['concSize'] == pos['concSize'])
check('sort changes order', kwic_lines(srt) != kwic_lines(pos))
check('sort = same set of lines', sorted(kwic_lines(srt)) == sorted(kwic_lines(pos)))

# --- sample (deterministic)
SAMPLE = {'op': 'sample', 'size': 50}
_, s1, _ = call('concordance', body={'ops': [Q, SAMPLE], 'maxRows': 1000})
_, s2, _ = call('concordance', body={'ops': [Q, SAMPLE], 'maxRows': 1000})
check('sample size', s1['concSize'] == 50, s1['concSize'])
check('sample deterministic', kwic_lines(s1) == kwic_lines(s2))
check('sample subset', set(kwic_lines(s1)) <= set(kwic_lines(base)))

# --- shuffle
def shuffled(seed):
    return call('concordance', body={'ops': [Q, {'op': 'shuffle', 'seed': seed}], 'maxRows': 1000})[1]
a, b, c = shuffled(1), shuffled(1), shuffled(2)
check('shuffle deterministic', kwic_lines(a) == kwic_lines(b))
check('shuffle seed matters', kwic_lines(a) != kwic_lines(c))
check('shuffle = permutation', sorted(kwic_lines(a)) == sorted(kwic_lines(base)))

# --- firstInStruct, removeNested
_, fis, _ = call('concordance', body={'ops': [Q, {'op': 'firstInStruct', 'struct': 'doc'}], 'maxRows': 1000})
check('firstInStruct reduces', 0 < fis['concSize'] < total, fis['concSize'])
st, rn, _ = call('concordance', body={'ops': [Q, {'op': 'removeNested'}], 'maxRows': 10})
check('removeNested ok', st == 200 and rn['concSize'] == total, rn.get('error'))

# --- other endpoints work on the chain result
_, fr, _ = call('freqs', body={'ops': [Q, ADJ_LEFT], 'attr': 'word', 'maxItems': 100})
check('freqs concSize = filtered', fr['concSize'] == pos['concSize'], fr.get('error'))
check('freqs sum = filtered', sum(i['freq'] for i in fr['freqs']) == pos['concSize'])
_, co, _ = call('collocations', body={'ops': [Q, ADJ_LEFT], 'srchLeft': 2, 'srchRight': 0, 'minCollFreq': 1})
check('colls concSize = filtered', co.get('concSize') == pos['concSize'], co.get('error'))
_, tf, _ = call('term-frequency', body={'ops': [Q, ADJ_LEFT]})
check('term-frequency = filtered', tf.get('total') == pos['concSize'], tf)
_, tt, _ = call('text-types', body={'ops': [Q, ADJ_LEFT], 'attr': 'doc.file', 'maxItems': 1000})
if '.token' in str(tt.get('error', '')):
    print('SKIP text-types (corpus lacks .token data)')
else:
    check('text-types sum = filtered', sum(i['freq'] for i in tt['freqs']) == pos['concSize'], tt.get('error'))
st, sn, _ = call('sentences', body={'ops': [Q, ADJ_LEFT]})
check('sentences ok', st in (200, 400), (st, sn.get('error')))

# --- errors
st, e, _ = call('concordance', body={'ops': [Q, dict(ADJ_LEFT, q='[tag="J.*"')]})
check('CQL error in filter', st == 400 and e.get('opIndex') == 1 and e.get('code') == 'cqlSyntaxError', (st, e))
st, e, _ = call('concordance', body={'ops': [Q, {'op': 'sort'}]})
check('invalid op', st == 400 and e.get('opIndex') == 1 and e.get('code') == 'invalidOp', (st, e))
st, e, _ = call('concordance', body={'ops': [{'op': 'query', 'q': '[lemma="man"'}]})
check('CQL error in query', st == 400 and e.get('opIndex') == 0 and e.get('code') == 'cqlSyntaxError', (st, e))
st, e, _ = call('concordance', body={'q': '[]', 'ops': [Q]})
check('q + ops rejected', st == 400, (st, e))
st, e, _ = call('concordance', body={'ops': [Q], 'maxRow': 3})
check('unknown arg rejected', st == 400, (st, e))
st, e, _ = call('concordance', body={'ops': [Q, {'op': 'firstInStruct', 'struct': 'nosuch'}]})
check('unknown struct', st == 400 and e.get('opIndex') == 1, (st, e))

# --- cache: prefix hits must give identical results
H = {'MQuery-Conc-Cache': '60s'}
chain = [Q, ADJ_LEFT, SORT]
_, c1, h1 = call('concordance', body={'ops': chain, 'maxRows': 1000}, headers=H)
_, c2, h2 = call('concordance', body={'ops': chain, 'maxRows': 1000}, headers=H)
check('cache stored then hit', h1 in ('stored', 'hit') and h2 == 'hit', (h1, h2))
check('cache hit = uncached', kwic_lines(c2) == kwic_lines(srt))
longer = chain + [{'op': 'firstInStruct', 'struct': 'doc'}]
_, c3, h3 = call('concordance', body={'ops': longer, 'maxRows': 1000}, headers=H)
_, c3n, _ = call('concordance', body={'ops': longer, 'maxRows': 1000})
check('prefix hit reported', h3 is not None and 'prefix-hit=3' in h3, h3)
check('prefix hit = full computation', kwic_lines(c3) == kwic_lines(c3n))
_, f3, hf = call('freqs', body={'ops': chain, 'attr': 'word'}, headers=H)
check('freqs hit on chain cache', hf == 'hit' and f3['concSize'] == pos['concSize'], hf)

print()
print('FAILED: ' + ', '.join(FAILED) if FAILED else 'ALL OK')
sys.exit(1 if FAILED else 0)
