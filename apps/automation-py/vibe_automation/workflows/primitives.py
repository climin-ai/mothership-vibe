"""Workflow primitives for the automation sidecar (P4.6).

Workflows are plain Python functions built from six primitives (ADOPTION §1.8):

* ``agent(prompt, *, schema=None, workspace=None)`` — run one Go agent turn.
* ``call_tool(name, **arguments)`` — invoke one of Go's sandboxed tools.
* ``parallel(items, fn, *, max_workers=None)`` — run ``fn`` over ``items``
  concurrently, results in item order.
* ``pipeline(items, fn)`` — run ``fn`` over ``items`` sequentially, in order.
* ``phase(name)`` — mark the current phase of the workflow.
* ``log(*parts)`` — append a line to the workflow log.

They run inside :func:`run_workflow`, which binds a :class:`WorkflowRuntime`
(the per-run trace plus the Go callback) through a contextvar and returns a
JSON result ``{"result", "phases", "logs", "events"}``.

Python never touches files, commands, databases or LLMs directly
(languages.md §6.3): ``agent()`` and ``call_tool()`` go through a
:class:`GoCallback` — :class:`HttpGoCallback` posts to the Go sidecar's
``POST /api/v1/automations/callback`` endpoint (docs/API.md §8.4), tests pass a
fake. Permission denials raise :class:`ToolError`.

``primitives.demo`` is the registry entry reachable through
``POST /workflows/run`` (not wired to the UI yet).
"""

from __future__ import annotations

import contextvars
import http.client
import json
import re
import threading
from collections.abc import Callable, Iterable, Iterator
from concurrent.futures import ThreadPoolExecutor
from contextlib import contextmanager
from dataclasses import dataclass, field
from typing import Any, Protocol
from urllib.parse import urlsplit

from pydantic import BaseModel, Field, ValidationError, field_validator

from ..config import normalize_loopback_url
from ..registry import WorkflowError, WorkflowRegistry

#: Name of the registry entry that exercises the primitives via POST /workflows/run.
DEMO_WORKFLOW_NAME = "primitives.demo"

#: Default fan-out width for :func:`parallel` when ``max_workers`` is omitted.
DEFAULT_MAX_WORKERS = 8

#: Maximum number of prompts the demo workflow accepts.
MAX_DEMO_PROMPTS = 8

#: Maximum length of one prompt in the demo workflow.
MAX_PROMPT_CHARS = 4000

#: Upper bound on a Go callback response body (bytes).
MAX_CALLBACK_RESPONSE_BYTES = 4 * 1024 * 1024

#: Characters of a prompt kept in the run trace (the full prompt goes to Go).
PROMPT_PREVIEW_CHARS = 200

#: Go callback path for ``agent()`` / ``call_tool()`` (docs/API.md §8.4).
GO_CALLBACK_PATH = "/api/v1/automations/callback"

#: Error codes from the Go callback that mean "permission denied" → ToolError.
TOOL_DENIED_CODES = frozenset({"PERMISSION_DENIED", "TOOL_DENIED"})

_IDENTIFIER = re.compile(r"^[A-Za-z_][A-Za-z0-9_]*$")


class ToolError(WorkflowError):
    """A Go tool call was denied (permission mode, denylist, approval refused)."""

    def __init__(self, tool: str, message: str, *, code: str = "PERMISSION_DENIED") -> None:
        super().__init__(message, code=code, status_code=403)
        self.tool = tool


class GoCallback(Protocol):
    """The Go sidecar surface workflow primitives are allowed to use."""

    def agent(
        self, prompt: str, *, schema: dict[str, Any] | None = None, workspace: str | None = None
    ) -> Any:
        """Run one agent turn in Go and return its result."""
        ...

    def call_tool(self, name: str, arguments: dict[str, Any]) -> Any:
        """Invoke one of Go's sandboxed tools and return its result."""
        ...


class UnconfiguredGoCallback:
    """Default callback when ``VIBE_AUTOMATION_GO_URL`` is not set.

    The sidecar still serves ``/next`` (content in, content out) and every
    workflow that does not touch Go; ``agent()`` / ``call_tool()`` fail with a
    clear 503 instead of reaching anywhere else (languages.md §6.3).
    """

    _MESSAGE = (
        "Go callback is not configured (set VIBE_AUTOMATION_GO_URL and VIBE_AUTOMATION_GO_TOKEN)"
    )

    def agent(
        self, prompt: str, *, schema: dict[str, Any] | None = None, workspace: str | None = None
    ) -> Any:
        raise WorkflowError(self._MESSAGE, code="CALLBACK_UNAVAILABLE", status_code=503)

    def call_tool(self, name: str, arguments: dict[str, Any]) -> Any:
        raise WorkflowError(self._MESSAGE, code="CALLBACK_UNAVAILABLE", status_code=503)


class HttpGoCallback:
    """Loopback HTTP client for the Go sidecar callback (stdlib ``http.client``).

    Contract (docs/API.md §8.4): ``POST <base_url>/api/v1/automations/callback``
    with ``Authorization: Bearer <token>`` and a JSON body
    ``{"op": "agent", "prompt", "schema"?, "workspace"?}`` or
    ``{"op": "tool", "name", "arguments"}``; ``200 {"result": ...}``; errors use
    the shared ``{"error": {"code", "message"}}`` envelope. A denial
    (``PERMISSION_DENIED`` / ``TOOL_DENIED`` or a 403) for a tool call raises
    :class:`ToolError`; transport failures raise ``CALLBACK_UNAVAILABLE`` (503).
    """

    def __init__(self, base_url: str, token: str, *, timeout: float = 60.0) -> None:
        url = normalize_loopback_url(base_url, name="Go callback URL")
        if not url:
            raise ValueError("Go callback URL must not be empty")
        if not token or not token.strip():
            raise ValueError("Go callback token must not be empty")
        if isinstance(timeout, bool) or not isinstance(timeout, (int, float)) or timeout <= 0:
            raise ValueError("Go callback timeout must be a positive number of seconds")
        parsed = urlsplit(url)
        self._scheme = parsed.scheme
        self._host = parsed.hostname or ""
        self._port = parsed.port
        self._path = f"{parsed.path.rstrip('/')}{GO_CALLBACK_PATH}"
        self._token = token.strip()
        self._timeout = float(timeout)

    def __repr__(self) -> str:
        return f"HttpGoCallback({self._scheme}://{self._host}:{self._port}{self._path})"

    def agent(
        self, prompt: str, *, schema: dict[str, Any] | None = None, workspace: str | None = None
    ) -> Any:
        body: dict[str, Any] = {"op": "agent", "prompt": prompt}
        if schema is not None:
            body["schema"] = schema
        if workspace is not None:
            body["workspace"] = workspace
        return self._post(body, tool=None)

    def call_tool(self, name: str, arguments: dict[str, Any]) -> Any:
        return self._post({"op": "tool", "name": name, "arguments": dict(arguments)}, tool=name)

    def _post(self, body: dict[str, Any], *, tool: str | None) -> Any:
        payload = json.dumps(body, allow_nan=False).encode("utf-8")
        headers = {
            "Authorization": f"Bearer {self._token}",
            "Content-Type": "application/json",
            "Accept": "application/json",
        }
        connection_cls = (
            http.client.HTTPSConnection if self._scheme == "https" else http.client.HTTPConnection
        )
        connection = connection_cls(self._host, self._port, timeout=self._timeout)
        try:
            connection.request("POST", self._path, body=payload, headers=headers)
            response = connection.getresponse()
            status = response.status
            raw = response.read(MAX_CALLBACK_RESPONSE_BYTES + 1)
        except (OSError, http.client.HTTPException) as exc:
            raise WorkflowError(
                f"Go callback request failed: {exc}", code="CALLBACK_UNAVAILABLE", status_code=503
            ) from exc
        finally:
            connection.close()

        if len(raw) > MAX_CALLBACK_RESPONSE_BYTES:
            raise WorkflowError(
                "Go callback response is too large", code="CALLBACK_ERROR", status_code=502
            )
        try:
            decoded = json.loads(raw.decode("utf-8")) if raw else None
        except (UnicodeDecodeError, json.JSONDecodeError) as exc:
            raise WorkflowError(
                "Go callback returned invalid JSON", code="CALLBACK_ERROR", status_code=502
            ) from exc

        if not 200 <= status < 300:
            code, message = _error_envelope(decoded, status)
            if tool is not None and (status == 403 or code in TOOL_DENIED_CODES):
                raise ToolError(tool, message, code=code or "PERMISSION_DENIED")
            raise WorkflowError(message, code=code or "CALLBACK_ERROR", status_code=502)
        if not isinstance(decoded, dict) or "result" not in decoded:
            raise WorkflowError(
                "Go callback response is missing 'result'", code="CALLBACK_ERROR", status_code=502
            )
        return decoded["result"]


def _error_envelope(decoded: Any, status: int) -> tuple[str, str]:
    """Extract ``(code, message)`` from the shared error envelope, if present."""
    if isinstance(decoded, dict) and isinstance(decoded.get("error"), dict):
        error = decoded["error"]
        code = error.get("code")
        message = error.get("message")
        return (
            code if isinstance(code, str) else "",
            message if isinstance(message, str) else f"Go callback returned HTTP {status}",
        )
    return "", f"Go callback returned HTTP {status}"


# --------------------------------------------------------------------- runtime


@dataclass
class WorkflowRuntime:
    """Per-run state: the Go callback, phases, logs and the event trace."""

    callback: GoCallback
    phases: list[str] = field(default_factory=list)
    logs: list[str] = field(default_factory=list)
    events: list[dict[str, Any]] = field(default_factory=list)
    _current_phase: str | None = field(default=None, repr=False)
    _lock: threading.Lock = field(default_factory=threading.Lock, repr=False)

    def record_phase(self, name: str) -> None:
        with self._lock:
            self._current_phase = name
            if name not in self.phases:
                self.phases.append(name)
            self.events.append({"type": "phase", "phase": name})

    def record_log(self, message: str) -> None:
        with self._lock:
            self.logs.append(message)
            self.events.append({"type": "log", "phase": self._current_phase, "message": message})

    def record_event(self, event_type: str, **fields: Any) -> None:
        with self._lock:
            self.events.append({"type": event_type, "phase": self._current_phase, **fields})


_runtime: contextvars.ContextVar[WorkflowRuntime | None] = contextvars.ContextVar(
    "vibe_workflow_runtime", default=None
)
_bound_callback: contextvars.ContextVar[GoCallback | None] = contextvars.ContextVar(
    "vibe_go_callback", default=None
)


def current_runtime() -> WorkflowRuntime:
    """The active :class:`WorkflowRuntime`; raises outside :func:`run_workflow`."""
    runtime = _runtime.get()
    if runtime is None:
        raise WorkflowError(
            "workflow primitives must run inside run_workflow()",
            code="WORKFLOW_ERROR",
            status_code=500,
        )
    return runtime


@contextmanager
def bind_callback(callback: GoCallback) -> Iterator[None]:
    """Make ``callback`` the default for :func:`run_workflow` in this context."""
    token = _bound_callback.set(callback)
    try:
        yield
    finally:
        _bound_callback.reset(token)


def run_workflow(fn: Callable[[], Any], *, callback: GoCallback | None = None) -> dict[str, Any]:
    """Run ``fn`` with the primitives bound to ``callback`` (or the bound one).

    Returns ``{"result": <JSON value>, "phases": [...], "logs": [...],
    "events": [...]}``; the registry handler returns this dict directly.
    """
    if not callable(fn):
        raise TypeError("run_workflow() requires a callable workflow")
    resolved = callback if callback is not None else _bound_callback.get()
    if resolved is None:
        raise WorkflowError(
            "Go callback is not configured (set VIBE_AUTOMATION_GO_URL and "
            "VIBE_AUTOMATION_GO_TOKEN)",
            code="CALLBACK_UNAVAILABLE",
            status_code=503,
        )
    runtime = WorkflowRuntime(callback=resolved)
    token = _runtime.set(runtime)
    try:
        result = fn()
    finally:
        _runtime.reset(token)
    try:
        json.dumps(result, allow_nan=False)
    except (TypeError, ValueError) as exc:
        raise WorkflowError(
            f"workflow result is not JSON-serializable: {exc}",
            code="WORKFLOW_ERROR",
            status_code=500,
        ) from exc
    return {
        "result": result,
        "phases": list(runtime.phases),
        "logs": list(runtime.logs),
        "events": list(runtime.events),
    }


# ------------------------------------------------------------------ primitives


def phase(name: str) -> None:
    """Mark the current phase of the workflow (recorded in ``phases``/``events``)."""
    runtime = current_runtime()
    if not isinstance(name, str) or not name.strip():
        raise ValueError("phase() requires a non-empty name")
    runtime.record_phase(name.strip())


def log(*parts: Any) -> None:
    """Append a line to the workflow log (recorded in ``logs``/``events``)."""
    runtime = current_runtime()
    message = " ".join(str(part) for part in parts).strip()
    if not message:
        raise ValueError("log() requires a message")
    runtime.record_log(message)


def agent(
    prompt: str, *, schema: dict[str, Any] | None = None, workspace: str | None = None
) -> Any:
    """Run one agent turn through the Go callback (languages.md §6.3)."""
    runtime = current_runtime()
    if not isinstance(prompt, str) or not prompt.strip():
        raise ValueError("agent() requires a non-empty prompt")
    if schema is not None and not isinstance(schema, dict):
        raise TypeError("agent() schema must be a JSON-schema dict")
    if workspace is not None and (not isinstance(workspace, str) or not workspace.strip()):
        raise ValueError("agent() workspace must be a non-empty string")
    runtime.record_event(
        "agent",
        prompt=prompt[:PROMPT_PREVIEW_CHARS],
        schema=bool(schema),
        workspace=workspace,
    )
    return runtime.callback.agent(prompt, schema=schema, workspace=workspace)


def call_tool(name: str, /, **arguments: Any) -> Any:
    """Invoke one of Go's sandboxed tools through the Go callback.

    A permission denial raises :class:`ToolError` (a ``WorkflowError``).
    """
    runtime = current_runtime()
    if not isinstance(name, str) or not name.strip():
        raise ValueError("call_tool() requires a non-empty tool name")
    tool = name.strip()
    runtime.record_event("tool", name=tool, arguments=dict(arguments))
    return runtime.callback.call_tool(tool, dict(arguments))


def parallel(
    items: Iterable[Any],
    fn: Callable[[Any], Any],
    *,
    max_workers: int | None = None,
) -> list[Any]:
    """Run ``fn(item)`` for every item concurrently; results in item order.

    Each step runs with its own copy of the context (so the primitives and
    trace work inside worker threads). All steps run to completion, then the
    first exception in item order is re-raised.
    """
    runtime = current_runtime()
    if not callable(fn):
        raise TypeError("parallel() requires a callable fn")
    if max_workers is not None and (
        isinstance(max_workers, bool) or not isinstance(max_workers, int) or max_workers < 1
    ):
        raise ValueError("parallel() max_workers must be a positive integer")
    values = list(items)
    runtime.record_event("parallel", count=len(values), max_workers=max_workers)
    if not values:
        return []
    workers = min(len(values), max_workers or DEFAULT_MAX_WORKERS)
    results: list[Any] = [None] * len(values)
    first_error: BaseException | None = None
    with ThreadPoolExecutor(max_workers=workers, thread_name_prefix="vibe-workflow") as pool:
        futures = [pool.submit(contextvars.copy_context().run, fn, item) for item in values]
        for index, future in enumerate(futures):
            error = future.exception()
            if error is not None:
                if first_error is None:
                    first_error = error
            else:
                results[index] = future.result()
    if first_error is not None:
        raise first_error
    return results


def pipeline(items: Iterable[Any], fn: Callable[[Any], Any]) -> list[Any]:
    """Run ``fn(item)`` for every item sequentially, in order; stops on error."""
    runtime = current_runtime()
    if not callable(fn):
        raise TypeError("pipeline() requires a callable fn")
    values = list(items)
    runtime.record_event("pipeline", count=len(values))
    return [fn(item) for item in values]


# -------------------------------------------------------------- demo workflow


class DemoToolCall(BaseModel):
    """One tool call the demo workflow performs via ``call_tool()``."""

    name: str = Field(min_length=1)
    arguments: dict[str, Any] = Field(default_factory=dict)

    @field_validator("name")
    @classmethod
    def _name_non_blank(cls, value: str) -> str:
        name = value.strip()
        if not name:
            raise ValueError("tool name must not be blank")
        return name

    @field_validator("arguments")
    @classmethod
    def _identifier_keys(cls, value: dict[str, Any]) -> dict[str, Any]:
        for key in value:
            if not _IDENTIFIER.match(key):
                raise ValueError(f"tool argument {key!r} must be a valid identifier")
        return value


class DemoRequest(BaseModel):
    """Params of the ``primitives.demo`` workflow."""

    prompts: list[str] = Field(min_length=1, max_length=MAX_DEMO_PROMPTS)
    workspace: str | None = None
    tool: DemoToolCall | None = None

    @field_validator("prompts")
    @classmethod
    def _prompts_valid(cls, value: list[str]) -> list[str]:
        for prompt in value:
            if not prompt.strip():
                raise ValueError("prompts must not contain blank entries")
            if len(prompt) > MAX_PROMPT_CHARS:
                raise ValueError(f"each prompt must be at most {MAX_PROMPT_CHARS} characters")
        return value

    @field_validator("workspace")
    @classmethod
    def _workspace_optional(cls, value: str | None) -> str | None:
        if value is None:
            return None
        return value.strip() or None


def _validation_message(exc: ValidationError) -> str:
    first = exc.errors()[0] if exc.errors() else {}
    location = ".".join(str(part) for part in first.get("loc", ()))
    message = str(first.get("msg", "Invalid workflow parameters"))
    return f"{location}: {message}" if location else message


def demo_workflow(params: dict[str, Any]) -> dict[str, Any]:
    """Registry handler for ``primitives.demo`` (``POST /workflows/run``).

    Runs every prompt through ``agent()`` in parallel, then — when ``tool`` is
    given — one ``call_tool()`` call, and returns the full run trace.
    """
    try:
        request = DemoRequest.model_validate(params)
    except ValidationError as exc:
        raise WorkflowError(_validation_message(exc), code="VALIDATION_ERROR") from exc

    def run() -> dict[str, Any]:
        phase("Fan out")
        log(f"running {len(request.prompts)} agent step(s) in parallel")
        answers = parallel(
            request.prompts, lambda prompt: agent(prompt, workspace=request.workspace)
        )
        tool_result: Any = None
        if request.tool is not None:
            phase("Tool")
            log(f"calling tool {request.tool.name}")
            tool_result = call_tool(request.tool.name, **request.tool.arguments)
        return {"answers": answers, "tool_result": tool_result}

    return run_workflow(run)


def register_primitive_workflows(registry: WorkflowRegistry) -> None:
    """Register the workflow-primitives demo in the sidecar registry."""
    registry.register(
        DEMO_WORKFLOW_NAME,
        demo_workflow,
        description=(
            "Run agent prompts in parallel and an optional tool call through the Go "
            "callback (workflow primitives demo)"
        ),
    )
