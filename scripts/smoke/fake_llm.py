#!/usr/bin/env python3
"""Deterministic OpenAI-compatible fake LLM for the Phase 1 E2E smoke.

The project never calls a real third-party API in tests (docs/TESTING.md §1):
the smoke points a "Custom OpenAI API" provider at this loopback server.

Protocol (OpenAI chat completions, streamed SSE):
  * first request of a turn (no `role: "tool"` message yet) -> a `list_files`
    tool call, so the Go agent loop executes a real read-only tool;
  * the follow-up request (with the tool result) -> a short streamed reply.

Scenario control (approval-gate smoke): `POST /__control {"command": "..."}``
makes the next tool_call turn emit a one-shot `run_command` tool call instead
(and its follow-up final turn streams the run reply). `GET /__state` reads the
pending override.

Auth: `Authorization: Bearer <key>` (default `smoke-key`) is required, so a
missing or wrong saved key fails the smoke loudly.

Run: python3 scripts/smoke/fake_llm.py --port 47811 --key smoke-key
"""

from __future__ import annotations

import argparse
import json
import signal
import sys
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

MODEL_ID = "smoke-model"
FINAL_DELTAS = [
    "I listed the workspace files. ",
    "The repository contains ",
    "PLAN.md and README.md.",
]
RUN_DELTAS = [
    "I ran the command. ",
    "Anything else?",
]


class FakeLLMHandler(BaseHTTPRequestHandler):
    server_version = "FakeLLM/1.0"
    expected_key = "smoke-key"
    frame_delay = 0.06

    def log_message(self, fmt: str, *args: object) -> None:  # noqa: D401
        sys.stderr.write("[fake-llm] %s\n" % (fmt % args))

    def _authorized(self) -> bool:
        header = self.headers.get("Authorization", "")
        if header != f"Bearer {self.expected_key}":
            self._json(401, {"error": {"message": "invalid api key", "type": "authentication_error"}})
            return False
        return True

    def _json(self, status: int, payload: dict) -> None:
        body = json.dumps(payload).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def _frame(self, payload: object) -> None:
        data = payload if isinstance(payload, str) else json.dumps(payload)
        self.wfile.write(f"data: {data}\n\n".encode("utf-8"))
        self.wfile.flush()
        if self.frame_delay > 0:
            time.sleep(self.frame_delay)

    def do_GET(self) -> None:  # noqa: N802
        if self.path.rstrip("/") == "/__state":
            self._json(200, {"command": getattr(self.server, "command_override", None)})
            return
        if self.path.rstrip("/") != "/v1/models":
            self._json(404, {"error": {"message": "not found"}})
            return
        if not self._authorized():
            return
        self._json(
            200,
            {
                "object": "list",
                "data": [
                    {
                        "id": MODEL_ID,
                        "object": "model",
                        "name": "Smoke Model",
                        "context_length": 32768,
                    }
                ],
            },
        )

    def do_POST(self) -> None:  # noqa: N802
        if self.path.rstrip("/") == "/__control":
            # One-shot scenario control: the next tool_call turn emits a
            # `run_command` tool call with the given command instead of
            # `list_files` (used by the approval-gate smoke).
            length = int(self.headers.get("Content-Length") or "0")
            try:
                payload = json.loads(self.rfile.read(length) or b"{}")
            except json.JSONDecodeError:
                self._json(400, {"error": {"message": "invalid json"}})
                return
            command = str(payload.get("command") or "").strip()
            if not command:
                self._json(422, {"error": {"message": "command required"}})
                return
            self.server.command_override = command
            self._json(200, {"command": command})
            return
        if self.path.rstrip("/") != "/v1/chat/completions":
            self._json(404, {"error": {"message": "not found"}})
            return
        if not self._authorized():
            return

        length = int(self.headers.get("Content-Length") or "0")
        try:
            body = json.loads(self.rfile.read(length) or b"{}")
        except json.JSONDecodeError:
            self._json(400, {"error": {"message": "invalid json"}})
            return

        messages = body.get("messages") or []
        has_tool_result = any(m.get("role") == "tool" for m in messages)
        command_override = getattr(self.server, "command_override", None)
        turn = "final" if has_tool_result else "tool_call"
        sys.stderr.write(f"[fake-llm] chat turn={turn} model={body.get('model')}\n")
        sys.stderr.flush()

        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.send_header("Connection", "close")
        self.end_headers()

        if command_override:
            # One-shot run_command scenario (approval-gate smoke); takes
            # precedence over the turn shape because a later prompt's history
            # already carries the first turn's tool result. The follow-up
            # final turn streams RUN_DELTAS.
            self.server.command_override = None
            self.server.pending_final = RUN_DELTAS
            self._frame(
                {"choices": [{"delta": {"reasoning_content": "Running the requested command."}}]}
            )
            self._frame(
                {
                    "choices": [
                        {
                            "delta": {
                                "tool_calls": [
                                    {
                                        "index": 0,
                                        "id": "call_smoke_cmd",
                                        "type": "function",
                                        "function": {
                                            "name": "run_command",
                                            "arguments": json.dumps(
                                                {"command": command_override}
                                            ),
                                        },
                                    }
                                ]
                            }
                        }
                    ]
                }
            )
            self._frame({"choices": [{"delta": {}, "finish_reason": "tool_calls"}]})
            self._frame(
                {
                    "choices": [],
                    "usage": {
                        "prompt_tokens": 120,
                        "completion_tokens": 24,
                        "prompt_tokens_details": {"cached_tokens": 0},
                    },
                }
            )
        elif not has_tool_result:
            self._frame(
                {"choices": [{"delta": {"reasoning_content": "Checking the workspace files first."}}]}
            )
            # Step 1: ask the agent to run a real read-only tool.
            self._frame(
                {
                    "choices": [
                        {
                            "delta": {
                                "tool_calls": [
                                    {
                                        "index": 0,
                                        "id": "call_smoke_1",
                                        "type": "function",
                                        "function": {
                                            "name": "list_files",
                                            "arguments": '{"path":".","maxDepth":2}',
                                        },
                                    }
                                ]
                            }
                        }
                    ]
                }
            )
            self._frame({"choices": [{"delta": {}, "finish_reason": "tool_calls"}]})
            self._frame(
                {
                    "choices": [],
                    "usage": {
                        "prompt_tokens": 120,
                        "completion_tokens": 24,
                        "prompt_tokens_details": {"cached_tokens": 0},
                    },
                }
            )
        else:
            # Step 2: stream the final reply after the tool result arrives.
            deltas = getattr(self.server, "pending_final", None) or FINAL_DELTAS
            self.server.pending_final = None
            for delta in deltas:
                self._frame({"choices": [{"delta": {"content": delta}}]})
            self._frame({"choices": [{"delta": {}, "finish_reason": "stop"}]})
            self._frame(
                {
                    "choices": [],
                    "usage": {
                        "prompt_tokens": 180,
                        "completion_tokens": 18,
                        "prompt_tokens_details": {"cached_tokens": 0},
                    },
                }
            )

        self._frame("[DONE]")
        self.close_connection = True


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--host", default="127.0.0.1")
    parser.add_argument("--port", type=int, default=47811)
    parser.add_argument("--key", default="smoke-key")
    parser.add_argument("--delay-ms", type=int, default=60, help="Delay between SSE frames")
    args = parser.parse_args()

    if args.host not in ("127.0.0.1", "localhost", "::1"):
        parser.error("fake_llm only binds loopback")

    handler = type(
        "BoundFakeLLMHandler",
        (FakeLLMHandler,),
        {"expected_key": args.key, "frame_delay": max(0, args.delay_ms) / 1000.0},
    )
    server = ThreadingHTTPServer((args.host, args.port), handler)
    server.daemon_threads = True

    def stop(_signum: int, _frame: object) -> None:
        threading.Thread(target=server.shutdown, daemon=True).start()

    signal.signal(signal.SIGTERM, stop)
    signal.signal(signal.SIGINT, stop)

    sys.stderr.write(f"[fake-llm] listening on http://{args.host}:{args.port}/v1\n")
    sys.stderr.flush()
    try:
        server.serve_forever()
    finally:
        server.server_close()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
