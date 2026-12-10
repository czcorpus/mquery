#!/usr/bin/env python3
"""
Tiny HTTP service for clearing KonText result caches (benchmarking helper).

Run it inside the KonText container/host as a user allowed to write the cache
dirs (www-data or root). Stdlib only, no KonText imports.

    python3 kontext_cache_clearer.py --listen 0.0.0.0 --port 8099

Then from the benchmark machine:

    curl -X POST 'http://10.0.3.32:8099/clear?corpus=syn2020'

It removes:
  * <conc-cache-dir>/<corpus>/*        (concordance files)
  * <freqs-cache-dir>/<corpus>/*       (freq. distribution results)
  * <colls-cache-dir>/*                (collocation results; flat dir)
  * Redis hashes conc_cache:<corpus> and conc_cache:debug:<corpus>
    (otherwise KonText keeps mapping entries pointing to deleted files)
"""

import argparse
import json
import os
import shutil
import socket
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse


def redis_cmd(host: str, port: int, db: int, *args: str):
    """Minimal RESP client - enough for SELECT + DEL."""
    def enc(parts):
        out = [f'*{len(parts)}\r\n'.encode()]
        for p in parts:
            b = p.encode()
            out.append(f'${len(b)}\r\n'.encode() + b + b'\r\n')
        return b''.join(out)

    with socket.create_connection((host, port), timeout=5) as s:
        s.sendall(enc(['SELECT', str(db)]) + enc(list(args)))
        f = s.makefile('rb')
        replies = [f.readline().decode().strip() for _ in range(2)]
    for r in replies:
        if r.startswith('-'):
            raise RuntimeError(f'redis error: {r}')
    return replies[1]


def clear_dir_contents(path: str) -> int:
    if not os.path.isdir(path):
        return 0
    n = 0
    for name in os.listdir(path):
        p = os.path.join(path, name)
        if os.path.isdir(p) and not os.path.islink(p):
            shutil.rmtree(p)
        else:
            os.unlink(p)
        n += 1
    return n


def valid_corpus_id(c: str) -> bool:
    return bool(c) and all(ch.isalnum() or ch in '_-' for ch in c)


class Handler(BaseHTTPRequestHandler):
    conf: argparse.Namespace = None

    def _respond(self, status: int, data: dict):
        body = json.dumps(data).encode()
        self.send_response(status)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_POST(self):
        url = urlparse(self.path)
        if url.path != '/clear':
            return self._respond(404, {'error': 'not found'})
        qargs = parse_qs(url.query)
        corpus = qargs.get('corpus', [''])[0]
        if not valid_corpus_id(corpus):
            return self._respond(400, {'error': 'missing or invalid corpus'})
        # scope=all (default): concordances + freqs + colls
        # scope=results: only freqs + colls (concordance cache is kept)
        scope = qargs.get('scope', ['all'])[0]
        if scope not in ('all', 'results'):
            return self._respond(400, {'error': 'invalid scope (all, results)'})
        c = self.conf
        try:
            ans = {
                'scope': scope,
                'freqs_files': clear_dir_contents(os.path.join(c.freqs_cache_dir, corpus)),
                'colls_files': clear_dir_contents(c.colls_cache_dir),
            }
            if scope == 'all':
                ans['conc_files'] = clear_dir_contents(os.path.join(c.conc_cache_dir, corpus))
                ans['redis_del'] = redis_cmd(
                    c.redis_host, c.redis_port, c.redis_db,
                    'DEL', f'conc_cache:{corpus.lower()}', f'conc_cache:debug:{corpus.lower()}')
            self._respond(200, ans)
        except Exception as ex:
            self._respond(500, {'error': repr(ex)})


def main():
    ap = argparse.ArgumentParser(description='HTTP service clearing KonText caches')
    ap.add_argument('--listen', default='0.0.0.0')
    ap.add_argument('--port', type=int, default=8099)
    ap.add_argument('--conc-cache-dir', default='/var/opt/kontext/cache')
    ap.add_argument('--freqs-cache-dir', default='/var/opt/kontext/freqs-cache')
    ap.add_argument('--colls-cache-dir', default='/var/opt/kontext/colls-cache')
    ap.add_argument('--redis-host', default='localhost')
    ap.add_argument('--redis-port', type=int, default=6379)
    ap.add_argument('--redis-db', type=int, default=1, help='KonText "db" plugin Redis db (not the rq one)')
    Handler.conf = ap.parse_args()
    srv = ThreadingHTTPServer((Handler.conf.listen, Handler.conf.port), Handler)
    print(f'listening on {Handler.conf.listen}:{Handler.conf.port}')
    srv.serve_forever()


if __name__ == '__main__':
    main()
