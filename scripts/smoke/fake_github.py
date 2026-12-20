#!/usr/bin/env python3
"""Minimal fake GitHub REST API for the Phase 5 Force E2E smoke (loopback only).

The Go PR shipper posts to `VIBE_GITHUB_API_BASE/repos/{owner}/{repo}/pulls`;
this server records every request and answers `201` with PR #42. `GET
/__requests` returns the recorded requests so the smoke can assert the call.

Run: python3 scripts/smoke/fake_github.py --port 47822
"""

from __future__ import annotations

import argparse
import json
import sys
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

REQUESTS: list[dict] = []
LOCK = threading.Lock()
PR_NUMBER = 42
PR_URL = "https://github.com/climin-ai/demo/pull/42"


class FakeGitHubHandler(BaseHTTPRequestHandler):
    server_version = "FakeGitHub/1.0"
    protocol_version = "HTTP/1.1"

    def log_message(self, fmt: str, *args: object) -> None:  # noqa: D401
        sys.stderr.write("[fake-github] %s\n" % (fmt % args))
        sys.stderr.flush()

    def _json(self, status: int, payload: dict) -> None:
        body = json.dumps(payload).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self) -> None:  # noqa: N802
        if self.path.rstrip("/") == "/__requests":
            with LOCK:
                snapshot = list(REQUESTS)
            self._json(200, {"requests": snapshot})
            return
        self._json(404, {"message": "not found"})

    def do_POST(self) -> None:  # noqa: N802
        length = int(self.headers.get("Content-Length") or "0")
        raw = self.rfile.read(length) if length else b"{}"
        try:
            body = json.loads(raw or b"{}")
        except json.JSONDecodeError:
            body = {}
        with LOCK:
            REQUESTS.append(
                {
                    "path": self.path,
                    "authorization": self.headers.get("Authorization", ""),
                    "body": body,
                }
            )
        if self.path.startswith("/repos/") and self.path.endswith("/pulls"):
            self._json(
                201,
                {
                    "number": PR_NUMBER,
                    "html_url": PR_URL,
                    "state": "open",
                    "title": body.get("title", ""),
                },
            )
            return
        self._json(404, {"message": "not found"})


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--host", default="127.0.0.1")
    parser.add_argument("--port", type=int, default=47822)
    args = parser.parse_args()
    if args.host not in ("127.0.0.1", "localhost", "::1"):
        parser.error("fake_github only binds loopback")
    server = ThreadingHTTPServer((args.host, args.port), FakeGitHubHandler)
    server.daemon_threads = True
    sys.stderr.write(f"[fake-github] listening on {args.host}:{args.port}\n")
    sys.stderr.flush()
    server.serve_forever()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
