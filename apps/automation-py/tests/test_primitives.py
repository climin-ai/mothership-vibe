"""Workflow primitives: agent/call_tool/parallel/pipeline/phase/log + demo entry.

The key test runs a 2-step parallel workflow against a fake Go callback: an
in-process fake for the primitive semantics, and a real loopback HTTP fake of
the Go callback endpoint (docs/API.md §8.4) for ``HttpGoCallback`` and the
``primitives.demo`` registry entry behind ``POST /workflows/run``.
"""

from __future__ import annotations

import json
import socket
import threading
import time
from collections.abc import Callable
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from typing import Any

import pytest
from fastapi.testclient import TestClient

from tests.conftest import TEST_TOKEN, auth_headers
from vibe_automation.app import create_app, default_registry
from vibe_automation.config import Settings
from vibe_automation.registry import WorkflowError
from vibe_automation.workflows.primitives import (
    DEMO_WORKFLOW_NAME,
    GO_CALLBACK_PATH,
    PROMPT_PREVIEW_CHARS,
    HttpGoCallback,
    ToolError,
    UnconfiguredGoCallback,
    agent,
    bind_callback,
    call_tool,
    log,
    parallel,
    phase,
    pipeline,
    run_workflow,
)

GO_TOKEN = "go-callback-token-0123456789abcdef"
LOOPBACK = ("127.0.0.1", 50000)


# ------------------------------------------------------------- in-process fake


class FakeGoCallback:
    """In-process stand-in for the Go sidecar callback."""

    def __init__(self) -> None:
        self._lock = threading.Lock()
        self.agent_calls: list[dict[str, Any]] = []
        self.tool_calls: list[dict[str, Any]] = []
        self.agent_fn: Callable[[str, dict[str, Any] | None, str | None], Any] = (
            lambda prompt, _schema, _workspace: f"answer:{prompt}"
        )
        self.tool_fn: Callable[[str, dict[str, Any]], Any] = lambda name, arguments: {
            "tool": name,
            "arguments": arguments,
        }

    def agent(
        self, prompt: str, *, schema: dict[str, Any] | None = None, workspace: str | None = None
    ) -> Any:
        with self._lock:
            self.agent_calls.append({"prompt": prompt, "schema": schema, "workspace": workspace})
        return self.agent_fn(prompt, schema, workspace)

    def call_tool(self, name: str, arguments: dict[str, Any]) -> Any:
        with self._lock:
            self.tool_calls.append({"name": name, "arguments": arguments})
        return self.tool_fn(name, arguments)


# -------------------------------------------------------- fake Go HTTP server


class FakeGoResponse(Exception):
    """Raised from a fake handler to send a raw response instead of 200 result."""

    def __init__(self, status: int, payload: Any = None, *, raw: bytes | None = None) -> None:
        super().__init__(status)
        self.status = status
        self.payload = payload
        self.raw = raw


class FakeGoServer:
    """A threaded loopback HTTP server implementing the Go callback contract."""

    def __init__(self, token: str = GO_TOKEN) -> None:
        self.token = token
        self.lock = threading.Lock()
        self.requests: list[dict[str, Any]] = []
        self.agent_fn: Callable[[dict[str, Any]], Any] = lambda body: f"answer:{body['prompt']}"
        self.tool_fn: Callable[[dict[str, Any]], Any] = lambda body: {
            "tool": body["name"],
            "arguments": body["arguments"],
        }
        server = self

        class Handler(BaseHTTPRequestHandler):
            def do_POST(self) -> None:  # noqa: N802 (http.server naming)
                length = int(self.headers.get("content-length", "0"))
                raw = self.rfile.read(length) if length else b""
                try:
                    body = json.loads(raw.decode("utf-8")) if raw else {}
                except (UnicodeDecodeError, json.JSONDecodeError):
                    body = None
                with server.lock:
                    server.requests.append(
                        {
                            "path": self.path,
                            "authorization": self.headers.get("authorization", ""),
                            "body": body,
                        }
                    )
                if self.headers.get("authorization", "") != f"Bearer {server.token}":
                    self._send(401, {"error": {"code": "UNAUTHORIZED", "message": "bad token"}})
                    return
                if self.path != GO_CALLBACK_PATH or not isinstance(body, dict):
                    self._send(404, {"error": {"code": "NOT_FOUND", "message": "bad path"}})
                    return
                try:
                    if body.get("op") == "agent":
                        result = server.agent_fn(body)
                    elif body.get("op") == "tool":
                        result = server.tool_fn(body)
                    else:
                        raise FakeGoResponse(
                            400, {"error": {"code": "BAD_OP", "message": "unknown op"}}
                        )
                except FakeGoResponse as exc:
                    if exc.raw is not None:
                        self._send_raw(exc.status, exc.raw)
                    else:
                        self._send(exc.status, exc.payload)
                    return
                self._send(200, {"result": result})

            def _send(self, status: int, payload: Any) -> None:
                self._send_raw(status, json.dumps(payload).encode("utf-8"))

            def _send_raw(self, status: int, raw: bytes) -> None:
                self.send_response(status)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(raw)))
                self.end_headers()
                try:
                    self.wfile.write(raw)
                except (BrokenPipeError, ConnectionResetError):
                    # The client timed out and closed first (timeout test).
                    pass

            def log_message(self, *_args: Any) -> None:
                """Silence http.server request logging in test output."""

        self._httpd = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self._thread = threading.Thread(
            target=self._httpd.serve_forever, name="fake-go-callback", daemon=True
        )

    @property
    def url(self) -> str:
        host, port = self._httpd.server_address[:2]
        return f"http://{host}:{port}"

    def __enter__(self) -> FakeGoServer:
        self._thread.start()
        return self

    def __exit__(self, *_exc: object) -> None:
        self._httpd.shutdown()
        self._httpd.server_close()
        self._thread.join(timeout=5)


def closed_port() -> int:
    """A loopback port with nothing listening on it."""
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as sock:
        sock.bind(("127.0.0.1", 0))
        return int(sock.getsockname()[1])


# ------------------------------------------------------- primitive behaviour


def test_parallel_runs_two_steps_concurrently_and_preserves_order() -> None:
    fake = FakeGoCallback()
    barrier = threading.Barrier(2, timeout=2)

    def step(prompt: str) -> str:
        # Only releases when both steps are in flight at the same time.
        barrier.wait()
        return agent(prompt)

    trace = run_workflow(lambda: parallel(["step one", "step two"], step), callback=fake)

    assert trace["result"] == ["answer:step one", "answer:step two"]
    assert sorted(call["prompt"] for call in fake.agent_calls) == ["step one", "step two"]
    assert trace["events"][0] == {
        "type": "parallel",
        "phase": None,
        "count": 2,
        "max_workers": None,
    }
    agent_events = [event for event in trace["events"] if event["type"] == "agent"]
    assert sorted(event["prompt"] for event in agent_events) == ["step one", "step two"]


def test_parallel_results_follow_item_order_not_completion_order() -> None:
    fake = FakeGoCallback()

    def slow_for_first(prompt: str, _schema: Any, _workspace: Any) -> str:
        if prompt == "slow":
            time.sleep(0.1)
        return f"answer:{prompt}"

    fake.agent_fn = slow_for_first
    trace = run_workflow(
        lambda: parallel(["slow", "fast"], lambda prompt: agent(prompt), max_workers=2),
        callback=fake,
    )
    assert trace["result"] == ["answer:slow", "answer:fast"]


def test_parallel_runs_every_step_then_raises_first_error_in_item_order() -> None:
    fake = FakeGoCallback()
    seen: list[str] = []
    seen_lock = threading.Lock()

    def flaky(prompt: str, _schema: Any, _workspace: Any) -> str:
        with seen_lock:
            seen.append(prompt)
        if prompt in {"a", "c"}:
            raise RuntimeError(f"boom-{prompt}")
        return prompt

    fake.agent_fn = flaky
    with pytest.raises(RuntimeError, match="boom-a"):
        run_workflow(lambda: parallel(["a", "b", "c"], lambda prompt: agent(prompt)), callback=fake)
    assert sorted(seen) == ["a", "b", "c"]
    # The runtime context is restored after a failure.
    with pytest.raises(WorkflowError, match="inside run_workflow"):
        agent("after")


def test_parallel_empty_items_and_validation() -> None:
    fake = FakeGoCallback()
    assert run_workflow(lambda: parallel([], str), callback=fake)["result"] == []
    with pytest.raises(TypeError, match="callable"):
        run_workflow(lambda: parallel(["a"], "not-callable"), callback=fake)  # type: ignore[arg-type]
    with pytest.raises(ValueError, match="max_workers"):
        run_workflow(lambda: parallel(["a"], str, max_workers=0), callback=fake)
    with pytest.raises(ValueError, match="max_workers"):
        run_workflow(lambda: parallel(["a"], str, max_workers=True), callback=fake)


def test_pipeline_is_sequential_in_order_and_stops_on_error() -> None:
    fake = FakeGoCallback()
    order: list[str] = []
    active = 0
    active_lock = threading.Lock()

    def step(item: str) -> str:
        nonlocal active
        with active_lock:
            active += 1
            assert active == 1, "pipeline steps must not overlap"
        time.sleep(0.005)
        order.append(item)
        with active_lock:
            active -= 1
        return item.upper()

    trace = run_workflow(lambda: pipeline(["a", "b", "c"], step), callback=fake)
    assert trace["result"] == ["A", "B", "C"]
    assert order == ["a", "b", "c"]
    assert {"type": "pipeline", "phase": None, "count": 3} in trace["events"]

    called: list[str] = []

    def fail_on_b(item: str) -> str:
        called.append(item)
        if item == "b":
            raise ValueError("bad item")
        return item

    with pytest.raises(ValueError, match="bad item"):
        run_workflow(lambda: pipeline(["a", "b", "c"], fail_on_b), callback=fake)
    assert called == ["a", "b"]
    with pytest.raises(TypeError, match="callable"):
        run_workflow(lambda: pipeline(["a"], 42), callback=fake)  # type: ignore[arg-type]


def test_phase_and_log_are_recorded_with_phase_attribution() -> None:
    fake = FakeGoCallback()

    def workflow() -> str:
        phase("Gather")
        log("starting", 2, "steps")
        phase("Fan out")
        phase("Gather")  # repeated phase is not duplicated in `phases`
        log("done")
        return "ok"

    trace = run_workflow(workflow, callback=fake)
    assert trace["result"] == "ok"
    assert trace["phases"] == ["Gather", "Fan out"]
    assert trace["logs"] == ["starting 2 steps", "done"]
    assert trace["events"] == [
        {"type": "phase", "phase": "Gather"},
        {"type": "log", "phase": "Gather", "message": "starting 2 steps"},
        {"type": "phase", "phase": "Fan out"},
        {"type": "phase", "phase": "Gather"},
        {"type": "log", "phase": "Gather", "message": "done"},
    ]

    with pytest.raises(ValueError, match="phase"):
        run_workflow(lambda: phase("  "), callback=fake)
    with pytest.raises(ValueError, match="log"):
        run_workflow(lambda: log(""), callback=fake)


def test_agent_forwards_schema_and_workspace_and_bounds_the_trace() -> None:
    fake = FakeGoCallback()
    long_prompt = "p" * (PROMPT_PREVIEW_CHARS + 50)
    schema = {"type": "object", "properties": {"summary": {"type": "string"}}}

    trace = run_workflow(lambda: agent(long_prompt, schema=schema, workspace="/ws"), callback=fake)
    assert trace["result"] == f"answer:{long_prompt}"
    assert fake.agent_calls == [{"prompt": long_prompt, "schema": schema, "workspace": "/ws"}]
    assert trace["events"] == [
        {
            "type": "agent",
            "phase": None,
            "prompt": "p" * PROMPT_PREVIEW_CHARS,
            "schema": True,
            "workspace": "/ws",
        }
    ]

    with pytest.raises(ValueError, match="prompt"):
        run_workflow(lambda: agent("   "), callback=fake)
    with pytest.raises(TypeError, match="schema"):
        run_workflow(lambda: agent("hi", schema="not-a-dict"), callback=fake)  # type: ignore[arg-type]
    with pytest.raises(ValueError, match="workspace"):
        run_workflow(lambda: agent("hi", workspace=" "), callback=fake)


def test_call_tool_forwards_arguments_and_maps_permission_denials() -> None:
    fake = FakeGoCallback()
    trace = run_workflow(lambda: call_tool("list_files", path="."), callback=fake)
    assert trace["result"] == {"tool": "list_files", "arguments": {"path": "."}}
    assert fake.tool_calls == [{"name": "list_files", "arguments": {"path": "."}}]
    assert trace["events"] == [
        {
            "type": "tool",
            "phase": None,
            "name": "list_files",
            "arguments": {"path": "."},
        }
    ]

    def deny(name: str, _arguments: dict[str, Any]) -> Any:
        raise ToolError(name, "write_file is blocked by policy")

    fake.tool_fn = deny
    with pytest.raises(ToolError) as excinfo:
        run_workflow(lambda: call_tool("write_file", path=".env"), callback=fake)
    error = excinfo.value
    assert isinstance(error, WorkflowError)
    assert error.tool == "write_file"
    assert error.code == "PERMISSION_DENIED"
    assert error.status_code == 403

    with pytest.raises(ValueError, match="tool name"):
        run_workflow(lambda: call_tool(""), callback=fake)


def test_primitives_outside_run_workflow_are_rejected() -> None:
    for call in (
        lambda: phase("x"),
        lambda: log("x"),
        lambda: agent("x"),
        lambda: call_tool("list_files"),
        lambda: parallel([1], str),
        lambda: pipeline([1], str),
    ):
        with pytest.raises(WorkflowError, match="inside run_workflow"):
            call()


def test_run_workflow_requires_a_callback() -> None:
    with pytest.raises(WorkflowError) as excinfo:
        run_workflow(lambda: "no callback")
    assert (excinfo.value.code, excinfo.value.status_code) == ("CALLBACK_UNAVAILABLE", 503)
    assert "VIBE_AUTOMATION_GO_URL" in excinfo.value.message

    with pytest.raises(TypeError, match="callable"):
        run_workflow("not-a-workflow")  # type: ignore[arg-type]

    # A workflow that never touches Go still runs with the unconfigured callback.
    assert run_workflow(lambda: 7, callback=UnconfiguredGoCallback())["result"] == 7
    with pytest.raises(WorkflowError) as excinfo:
        run_workflow(lambda: agent("hi"), callback=UnconfiguredGoCallback())
    assert (excinfo.value.code, excinfo.value.status_code) == ("CALLBACK_UNAVAILABLE", 503)
    with pytest.raises(WorkflowError) as excinfo:
        run_workflow(lambda: call_tool("list_files"), callback=UnconfiguredGoCallback())
    assert excinfo.value.code == "CALLBACK_UNAVAILABLE"


def test_bind_callback_supplies_the_default_callback() -> None:
    fake = FakeGoCallback()
    with bind_callback(fake):
        assert run_workflow(lambda: agent("bound"))["result"] == "answer:bound"
    with pytest.raises(WorkflowError) as excinfo:
        run_workflow(lambda: agent("unbound"))
    assert excinfo.value.code == "CALLBACK_UNAVAILABLE"


def test_run_workflow_rejects_non_json_results() -> None:
    fake = FakeGoCallback()
    with pytest.raises(WorkflowError) as excinfo:
        run_workflow(lambda: {1, 2}, callback=fake)
    assert (excinfo.value.code, excinfo.value.status_code) == ("WORKFLOW_ERROR", 500)
    with pytest.raises(WorkflowError, match="JSON-serializable"):
        run_workflow(lambda: float("nan"), callback=fake)


# ------------------------------------------------- HttpGoCallback + fake Go


def test_http_go_callback_runs_a_two_step_parallel_workflow_against_a_fake_go() -> None:
    with FakeGoServer() as go:
        barrier = threading.Barrier(2, timeout=2)

        def answer_concurrently(body: dict[str, Any]) -> str:
            # The fake Go only answers once both parallel requests are in flight.
            barrier.wait()
            return f"answer:{body['prompt']}"

        go.agent_fn = answer_concurrently
        callback = HttpGoCallback(go.url, GO_TOKEN)

        def workflow() -> list[str]:
            phase("Fan out")
            log("running 2 agent step(s) in parallel")
            return parallel(
                ["step one", "step two"],
                lambda prompt: agent(prompt, workspace="/ws"),
            )

        trace = run_workflow(workflow, callback=callback)

    assert trace["result"] == ["answer:step one", "answer:step two"]
    assert trace["phases"] == ["Fan out"]
    assert trace["logs"] == ["running 2 agent step(s) in parallel"]
    assert len(go.requests) == 2
    for request in go.requests:
        assert request["path"] == GO_CALLBACK_PATH
        assert request["authorization"] == f"Bearer {GO_TOKEN}"
        assert request["body"]["op"] == "agent"
        assert request["body"]["workspace"] == "/ws"
    assert sorted(request["body"]["prompt"] for request in go.requests) == [
        "step one",
        "step two",
    ]
    agent_events = [event for event in trace["events"] if event["type"] == "agent"]
    assert all(event["phase"] == "Fan out" for event in agent_events)


def test_http_go_callback_sends_schema_only_when_given() -> None:
    with FakeGoServer() as go:
        callback = HttpGoCallback(go.url, GO_TOKEN)
        run_workflow(lambda: agent("plain"), callback=callback)
        run_workflow(lambda: agent("json", schema={"type": "object"}), callback=callback)
    assert "schema" not in go.requests[0]["body"]
    assert go.requests[1]["body"]["schema"] == {"type": "object"}


def test_http_go_callback_tool_call_and_permission_denied() -> None:
    with FakeGoServer() as go:
        callback = HttpGoCallback(go.url, GO_TOKEN)
        trace = run_workflow(lambda: call_tool("read_file", path="README.md"), callback=callback)
        assert trace["result"] == {
            "tool": "read_file",
            "arguments": {"path": "README.md"},
        }
        assert go.requests[0]["body"] == {
            "op": "tool",
            "name": "read_file",
            "arguments": {"path": "README.md"},
        }

        def deny(_body: dict[str, Any]) -> Any:
            raise FakeGoResponse(
                403, {"error": {"code": "PERMISSION_DENIED", "message": "write_file is blocked"}}
            )

        go.tool_fn = deny
        with pytest.raises(ToolError) as excinfo:
            run_workflow(lambda: call_tool("write_file", path=".env"), callback=callback)
        assert excinfo.value.tool == "write_file"
        assert excinfo.value.code == "PERMISSION_DENIED"
        assert excinfo.value.message == "write_file is blocked"
        assert excinfo.value.status_code == 403

        def fail(_body: dict[str, Any]) -> Any:
            raise FakeGoResponse(500, {"error": {"code": "TOOL_FAILED", "message": "boom"}})

        go.tool_fn = fail
        with pytest.raises(WorkflowError) as excinfo:
            run_workflow(lambda: call_tool("list_files"), callback=callback)
        assert not isinstance(excinfo.value, ToolError)
        assert (excinfo.value.code, excinfo.value.status_code) == ("TOOL_FAILED", 502)


def test_http_go_callback_transport_and_protocol_errors() -> None:
    callback = HttpGoCallback(f"http://127.0.0.1:{closed_port()}", GO_TOKEN)
    with pytest.raises(WorkflowError) as excinfo:
        run_workflow(lambda: agent("hi"), callback=callback)
    assert (excinfo.value.code, excinfo.value.status_code) == ("CALLBACK_UNAVAILABLE", 503)

    with FakeGoServer() as go:
        # Wrong token: the fake Go answers 401 → not a ToolError, a callback error.
        with pytest.raises(WorkflowError) as excinfo:
            run_workflow(lambda: agent("hi"), callback=HttpGoCallback(go.url, "wrong-token"))
        assert (excinfo.value.code, excinfo.value.status_code) == ("UNAUTHORIZED", 502)

        # Invalid JSON body.
        go.agent_fn = lambda _body: (_ for _ in ()).throw(FakeGoResponse(200, raw=b"not json"))
        with pytest.raises(WorkflowError, match="invalid JSON"):
            run_workflow(lambda: agent("hi"), callback=HttpGoCallback(go.url, GO_TOKEN))

        # 200 without a "result" key.
        go.agent_fn = lambda _body: (_ for _ in ()).throw(FakeGoResponse(200, {"ok": True}))
        with pytest.raises(WorkflowError, match="missing 'result'"):
            run_workflow(lambda: agent("hi"), callback=HttpGoCallback(go.url, GO_TOKEN))

        # Timeout → CALLBACK_UNAVAILABLE.
        go.agent_fn = lambda _body: time.sleep(0.5)
        with pytest.raises(WorkflowError) as excinfo:
            run_workflow(
                lambda: agent("hi"), callback=HttpGoCallback(go.url, GO_TOKEN, timeout=0.05)
            )
        assert (excinfo.value.code, excinfo.value.status_code) == ("CALLBACK_UNAVAILABLE", 503)


def test_http_go_callback_validates_its_configuration() -> None:
    for url in (
        "",
        "   ",
        "http://example.com:47613",
        "http://10.0.0.5:47613",
        "ftp://127.0.0.1:47613",
        "http://user:pw@127.0.0.1:47613",
        "http://127.0.0.1:47613/?x=1",
    ):
        with pytest.raises(ValueError):
            HttpGoCallback(url, GO_TOKEN)
    with pytest.raises(ValueError, match="token"):
        HttpGoCallback("http://127.0.0.1:47613", "  ")
    for timeout in (0, -1, True):
        with pytest.raises(ValueError, match="timeout"):
            HttpGoCallback("http://127.0.0.1:47613", GO_TOKEN, timeout=timeout)  # type: ignore[arg-type]
    callback = HttpGoCallback("http://127.0.0.1:47613/", GO_TOKEN)
    assert GO_TOKEN not in repr(callback)
    assert repr(callback) == f"HttpGoCallback(http://127.0.0.1:47613{GO_CALLBACK_PATH})"


# ---------------------------------------------- registry entry + HTTP route


def test_default_registry_includes_primitives_demo() -> None:
    assert default_registry().names() == ["next", "next.complete", DEMO_WORKFLOW_NAME]


def test_demo_workflow_through_workflows_run_with_fake_go_callback() -> None:
    fake = FakeGoCallback()
    settings = Settings(token=TEST_TOKEN, port=47614)
    app = create_app(settings, default_registry(), go_callback=fake)
    with TestClient(app, client=LOOPBACK) as client:
        response = client.post(
            "/workflows/run",
            headers=auth_headers(),
            json={
                "workflow": DEMO_WORKFLOW_NAME,
                "params": {
                    "prompts": ["first", "second"],
                    "workspace": "/ws",
                    "tool": {"name": "list_files", "arguments": {"path": "."}},
                },
            },
        )
        assert response.status_code == 200
        body = response.json()
        assert body["result"] == {
            "answers": ["answer:first", "answer:second"],
            "tool_result": {"tool": "list_files", "arguments": {"path": "."}},
        }
        assert body["phases"] == ["Fan out", "Tool"]
        assert body["logs"] == [
            "running 2 agent step(s) in parallel",
            "calling tool list_files",
        ]
        events = body["events"]
        assert {"type": "parallel", "phase": "Fan out", "count": 2, "max_workers": None} in events
        assert {
            "type": "tool",
            "phase": "Tool",
            "name": "list_files",
            "arguments": {"path": "."},
        } in events
        assert sum(1 for event in events if event["type"] == "agent") == 2

        # The generic route stays token-protected.
        unauthenticated = client.post("/workflows/run", json={"workflow": DEMO_WORKFLOW_NAME})
        assert unauthenticated.status_code == 401
    assert [call["workspace"] for call in fake.agent_calls] == ["/ws", "/ws"]
    assert fake.tool_calls == [{"name": "list_files", "arguments": {"path": "."}}]


def test_demo_workflow_uses_the_http_go_callback_from_settings() -> None:
    with FakeGoServer() as go:
        settings = Settings(token=TEST_TOKEN, port=47614, go_url=go.url, go_token=GO_TOKEN)
        app = create_app(settings, default_registry())
        with TestClient(app, client=LOOPBACK) as client:
            response = client.post(
                "/workflows/run",
                headers=auth_headers(),
                json={"workflow": DEMO_WORKFLOW_NAME, "params": {"prompts": ["a", "b"]}},
            )
    assert response.status_code == 200
    body = response.json()
    assert body["result"] == {"answers": ["answer:a", "answer:b"], "tool_result": None}
    assert body["phases"] == ["Fan out"]
    assert len(go.requests) == 2
    assert all(request["authorization"] == f"Bearer {GO_TOKEN}" for request in go.requests)


def test_demo_workflow_without_go_callback_is_503() -> None:
    settings = Settings(token=TEST_TOKEN, port=47614)
    app = create_app(settings, default_registry())
    with TestClient(app, client=LOOPBACK) as client:
        response = client.post(
            "/workflows/run",
            headers=auth_headers(),
            json={"workflow": DEMO_WORKFLOW_NAME, "params": {"prompts": ["a"]}},
        )
    assert response.status_code == 503
    assert response.json()["error"]["code"] == "CALLBACK_UNAVAILABLE"


def test_demo_workflow_maps_tool_denial_to_403() -> None:
    fake = FakeGoCallback()

    def deny(name: str, _arguments: dict[str, Any]) -> Any:
        raise ToolError(name, "write_file is blocked by policy")

    fake.tool_fn = deny
    settings = Settings(token=TEST_TOKEN, port=47614)
    app = create_app(settings, default_registry(), go_callback=fake)
    with TestClient(app, client=LOOPBACK) as client:
        response = client.post(
            "/workflows/run",
            headers=auth_headers(),
            json={
                "workflow": DEMO_WORKFLOW_NAME,
                "params": {
                    "prompts": ["a"],
                    "tool": {"name": "write_file", "arguments": {"path": ".env"}},
                },
            },
        )
    assert response.status_code == 403
    assert response.json() == {
        "error": {"code": "PERMISSION_DENIED", "message": "write_file is blocked by policy"}
    }


@pytest.mark.parametrize(
    "params",
    [
        {},
        {"prompts": []},
        {"prompts": ["a"] * 9},
        {"prompts": ["ok", "   "]},
        {"prompts": ["x" * 4001]},
        {"prompts": ["a"], "tool": {"name": "  "}},
        {"prompts": ["a"], "tool": {"name": "list_files", "arguments": {"bad-key": 1}}},
    ],
)
def test_demo_workflow_validates_params(params: dict[str, Any]) -> None:
    fake = FakeGoCallback()
    settings = Settings(token=TEST_TOKEN, port=47614)
    app = create_app(settings, default_registry(), go_callback=fake)
    with TestClient(app, client=LOOPBACK) as client:
        response = client.post(
            "/workflows/run",
            headers=auth_headers(),
            json={"workflow": DEMO_WORKFLOW_NAME, "params": params},
        )
    assert response.status_code == 422
    assert response.json()["error"]["code"] == "VALIDATION_ERROR"
    assert fake.agent_calls == []
    assert fake.tool_calls == []


def test_demo_workflow_blank_workspace_is_treated_as_none() -> None:
    fake = FakeGoCallback()
    settings = Settings(token=TEST_TOKEN, port=47614)
    app = create_app(settings, default_registry(), go_callback=fake)
    with TestClient(app, client=LOOPBACK) as client:
        response = client.post(
            "/workflows/run",
            headers=auth_headers(),
            json={
                "workflow": DEMO_WORKFLOW_NAME,
                "params": {"prompts": ["a"], "workspace": "   "},
            },
        )
    assert response.status_code == 200
    assert fake.agent_calls == [{"prompt": "a", "schema": None, "workspace": None}]
