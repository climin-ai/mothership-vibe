#!/usr/bin/env python3
"""Stateful OpenAI-compatible fake LLM for the Phase 5 Force E2E smoke.

The project never calls a real third-party API in tests (docs/TESTING.md §1):
the smoke points a "Custom OpenAI API" provider at this loopback server.

Behaviour (OpenAI chat completions, streamed SSE):
  * major (system prompt names the Force major): the planning prompt gets a
    JSON array of two tasks; the summary prompt gets a text summary;
  * private-N (system prompt names the private): task_claim -> write_file
    (private-N.txt) -> board_post (@major ...) -> [HOLD gate] ->
    task_complete -> final text;
  * captain (the verifier): branch_diff -> verify_report (verdict pass) ->
    final report.

Role model mapping (Phase 9 MR-7): requests are routed by the Force rank
system prompt, not the model id, so the same fake also serves the Orchestrator
(plan-model), Executor (exec-model) and Verifier (verify-model) assignments.
GET /__state exposes per-model request counts for assertions.

Control endpoints (used by the smoke to hold/release workers):
  POST /__control {"mode": "normal"|"hold"|"block"} or {"release": true}
  GET  /__state

Auth: `Authorization: Bearer <key>` (default `force-key`) is required.

Run: python3 scripts/smoke/fake_force_llm.py --port 47821 --key force-key
"""

from __future__ import annotations

import argparse
import json
import re
import sys
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

MODEL_ID = "force-model"
ROLE_MODEL_IDS = ("force-model", "plan-model", "exec-model", "verify-model")
EXPECTED_KEY = "force-key"
WORKER_RE = re.compile(r"You are (private-\d+), a private in a Force run")
PLAN_TEXT = json.dumps(
    [
        {"title": "Add retry helper", "description": "Create retry.go in the worktree"},
        {"title": "Add retry tests", "description": "Cover the retry helper with tests"},
    ]
)
SUMMARY = "Summary: both tasks completed. Review the worker branches before applying."

STATE = {"mode": "normal", "release": 0, "requests": 0, "models": {}}
COND = threading.Condition()
ID_LOCK = threading.Lock()
ID_SEQ = [0]


def next_call_id() -> str:
    with ID_LOCK:
        ID_SEQ[0] += 1
        return f"call_smoke_{ID_SEQ[0]}"


def hold_gate() -> None:
    """Block a worker between board_post and task_complete until released.

    `hold` waits for POST /__control {"release": true}; `block` waits until the
    client cancels (the Go side cancels the request on Stop force) or 20 s pass.
    """
    with COND:
        if STATE["mode"] == "normal":
            return
        start_gen = STATE["release"]
        mode = STATE["mode"]
        deadline = time.monotonic() + (20.0 if mode == "block" else 120.0)
        while STATE["release"] == start_gen and STATE["mode"] != "normal":
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                break
            COND.wait(min(remaining, 0.5))


def last_user(messages: list) -> str:
    for message in reversed(messages):
        if message.get("role") == "user":
            return str(message.get("content") or "")
    return ""


def tool_name_for(messages: list, call_id: str) -> str:
    for message in reversed(messages):
        for call in message.get("tool_calls") or []:
            if call.get("id") == call_id:
                return str((call.get("function") or {}).get("name") or "")
    return ""


def claimed_task_id(messages: list) -> str:
    for message in reversed(messages):
        content = str(message.get("content") or "")
        if message.get("role") == "tool" and content.startswith("claimed task "):
            return content[len("claimed task ") :].split(":", 1)[0]
    return ""


class FakeForceLLMHandler(BaseHTTPRequestHandler):
    server_version = "FakeForceLLM/1.0"
    protocol_version = "HTTP/1.1"
    expected_key = EXPECTED_KEY
    model_id = MODEL_ID

    def log_message(self, fmt: str, *args: object) -> None:  # noqa: D401
        sys.stderr.write("[fake-force-llm] %s\n" % (fmt % args))
        sys.stderr.flush()

    def _json(self, status: int, payload: dict) -> None:
        body = json.dumps(payload).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def _authorized(self) -> bool:
        if self.headers.get("Authorization", "") != f"Bearer {self.expected_key}":
            self._json(401, {"error": {"message": "invalid api key"}})
            return False
        return True

    def do_GET(self) -> None:  # noqa: N802
        path = self.path.rstrip("/")
        if path == "/__state":
            with COND:
                self._json(
                    200,
                    {
                        "mode": STATE["mode"],
                        "release": STATE["release"],
                        "requests": STATE["requests"],
                        "models": dict(STATE["models"]),
                    },
                )
            return
        if path == "/v1/models":
            if not self._authorized():
                return
            self._json(
                200,
                {
                    "object": "list",
                    "data": [
                        {
                            "id": model_id,
                            "object": "model",
                            "name": "Force Model" if model_id == self.model_id else model_id,
                            "context_length": 128000,
                        }
                        for model_id in ROLE_MODEL_IDS
                    ],
                },
            )
            return
        self._json(404, {"error": {"message": "not found"}})

    def do_POST(self) -> None:  # noqa: N802
        path = self.path.rstrip("/")
        length = int(self.headers.get("Content-Length") or "0")
        raw = self.rfile.read(length) if length else b"{}"
        if path == "/__control":
            try:
                body = json.loads(raw or b"{}")
            except json.JSONDecodeError:
                self._json(400, {"error": {"message": "invalid json"}})
                return
            with COND:
                if "mode" in body:
                    STATE["mode"] = str(body["mode"])
                if body.get("release"):
                    STATE["release"] += 1
                COND.notify_all()
                snapshot = {"ok": True, "mode": STATE["mode"], "release": STATE["release"]}
            self._json(200, snapshot)
            return
        if path != "/v1/chat/completions":
            self._json(404, {"error": {"message": "not found"}})
            return
        if not self._authorized():
            return
        try:
            body = json.loads(raw or b"{}")
        except json.JSONDecodeError:
            self._json(400, {"error": {"message": "invalid json"}})
            return
        messages = body.get("messages") or []
        requested_model = str(body.get("model") or "")
        with COND:
            STATE["requests"] += 1
            request_no = STATE["requests"]
            counts = STATE["models"]
            counts[requested_model] = counts.get(requested_model, 0) + 1
        system = ""
        if messages and messages[0].get("role") == "system":
            system = str(messages[0].get("content") or "")
        if "You are the major of a Force run" in system:
            if "Reply with ONLY a JSON array" in last_user(messages):
                action = ("text", PLAN_TEXT)
            else:
                action = ("text", SUMMARY)
        elif "You are captain, the verifier in a Force run" in system:
            last = messages[-1] if messages else {}
            if last.get("role") == "user":
                action = ("tool", "branch_diff", "{}")
            elif last.get("role") == "tool" and tool_name_for(
                messages, str(last.get("tool_call_id") or "")
            ) == "branch_diff":
                action = (
                    "tool",
                    "verify_report",
                    json.dumps(
                        {"verdict": "pass", "summary": "Both private branches verified."}
                    ),
                )
            else:
                action = ("text", "VERDICT: PASS — all private branches verified.")
        elif "isolated git worktree" not in system:
            # Not a Force role prompt at all: a plain Chat/Build turn from the
            # regular composer. Reply with a normal streamed answer (no tools).
            action = ("text", "The plan is updated with the glassmorphism phases.")
        else:
            match = WORKER_RE.search(system)
            worker = match.group(1) if match else "private-1"
            last = messages[-1] if messages else {}
            if last.get("role") == "user":
                action = ("tool", "task_claim", "{}")
            elif last.get("role") == "tool":
                name = tool_name_for(messages, str(last.get("tool_call_id") or ""))
                content = str(last.get("content") or "")
                if name == "task_claim":
                    if content.startswith("claimed task "):
                        action = (
                            "tool",
                            "write_file",
                            json.dumps(
                                {"path": f"{worker}.txt", "content": f"work by {worker}"}
                            ),
                        )
                    else:
                        action = ("text", f"No tasks available for {worker}.")
                elif name == "write_file":
                    action = (
                        "tool",
                        "board_post",
                        json.dumps({"text": f"@major {worker} wrote {worker}.txt"}),
                    )
                elif name == "board_post":
                    hold_gate()
                    task_id = claimed_task_id(messages)
                    action = (
                        "tool",
                        "task_complete",
                        json.dumps(
                            {"task_id": task_id, "summary": f"{worker} finished {task_id}"}
                        ),
                    )
                else:
                    action = ("text", f"{worker} done.")
            else:
                action = ("text", f"{worker} done.")
        sys.stderr.write(
            f"[fake-force-llm] req#{request_no} action={action[0]}:{action[1] if len(action) > 1 else ''}\n"
        )
        sys.stderr.flush()
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.send_header("Connection", "close")
        self.end_headers()
        frames = []
        if action[0] == "text":
            frames.append({"choices": [{"delta": {"content": action[1]}}]})
            frames.append({"choices": [{"delta": {}, "finish_reason": "stop"}]})
        else:
            _, name, args = action
            frames.append(
                {
                    "choices": [
                        {
                            "delta": {
                                "tool_calls": [
                                    {
                                        "index": 0,
                                        "id": next_call_id(),
                                        "type": "function",
                                        "function": {"name": name, "arguments": args},
                                    }
                                ]
                            }
                        }
                    ]
                }
            )
            frames.append({"choices": [{"delta": {}, "finish_reason": "tool_calls"}]})
        frames.append(
            {
                "choices": [],
                "usage": {
                    "prompt_tokens": 15,
                    "completion_tokens": 15,
                    "prompt_tokens_details": {"cached_tokens": 0},
                },
            }
        )
        for frame in frames:
            self.wfile.write(f"data: {json.dumps(frame)}\n\n".encode("utf-8"))
            self.wfile.flush()
        self.wfile.write(b"data: [DONE]\n\n")
        self.wfile.flush()
        self.close_connection = True


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--host", default="127.0.0.1")
    parser.add_argument("--port", type=int, default=47821)
    parser.add_argument("--key", default=EXPECTED_KEY)
    args = parser.parse_args()
    if args.host not in ("127.0.0.1", "localhost", "::1"):
        parser.error("fake_force_llm only binds loopback")
    FakeForceLLMHandler.expected_key = args.key
    server = ThreadingHTTPServer((args.host, args.port), FakeForceLLMHandler)
    server.daemon_threads = True
    sys.stderr.write(f"[fake-force-llm] listening on {args.host}:{args.port}\n")
    sys.stderr.flush()
    server.serve_forever()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
