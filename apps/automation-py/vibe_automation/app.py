"""FastAPI application for the automation sidecar (docs/API.md §8.3).

* Loopback-only and bearer-token protected with a constant-time compare.
* ``GET /health`` is the unauthenticated liveness probe.
* Workflows register in :class:`WorkflowRegistry`; ``GET /workflows`` lists
  them and ``POST /workflows/run`` invokes one by name.
* ``POST /automations/next`` and ``POST /automations/next/complete`` are the
  dedicated ``/next`` PLAN.md routes (Go passes the PLAN.md text in and writes
  the updated text back).
* Workflows built on the P4.6 primitives (``agent()``, ``call_tool()``, …) reach
  Go only through the app's Go callback (``VIBE_AUTOMATION_GO_URL`` +
  ``VIBE_AUTOMATION_GO_TOKEN``, or an injected ``go_callback`` in tests).
* No direct file, command, database or LLM access (languages.md §6.3): this
  service is a client of the Go sidecar, never a peer.
"""

from __future__ import annotations

import hmac
from typing import Any

from fastapi import FastAPI, Request
from fastapi.exceptions import RequestValidationError
from fastapi.responses import JSONResponse
from pydantic import BaseModel, Field
from starlette.middleware.base import BaseHTTPMiddleware
from starlette.responses import Response

from . import __version__
from .config import Settings
from .models import DEFAULT_PLAN_PATH, CompleteRequest, NextRequest
from .registry import UnknownWorkflowError, WorkflowError, WorkflowRegistry
from .workflows.next import complete_slice, parse_next, register_next_workflows
from .workflows.primitives import (
    GoCallback,
    HttpGoCallback,
    UnconfiguredGoCallback,
    bind_callback,
    register_primitive_workflows,
)

#: Unauthenticated liveness path (docs/API.md §8.3).
HEALTH_PATH = "/health"
PUBLIC_PATHS = frozenset({HEALTH_PATH})

#: Client addresses accepted as loopback (defense in depth behind the bind).
LOOPBACK_CLIENTS = frozenset({"127.0.0.1", "::1", "localhost"})


def error_body(code: str, message: str) -> dict[str, Any]:
    """Standard error envelope shared with the Go sidecar (docs/API.md §1.3)."""
    return {"error": {"code": code, "message": message}}


def bearer_token(request: Request) -> str:
    """Extract the token from an ``Authorization: Bearer <token>`` header."""
    scheme, _, credentials = request.headers.get("authorization", "").partition(" ")
    if scheme.lower() != "bearer":
        return ""
    return credentials.strip()


def tokens_match(candidate: str, expected: str) -> bool:
    """Constant-time token comparison (no early exit on prefix matches)."""
    if not candidate or not expected:
        return False
    return hmac.compare_digest(candidate.encode("utf-8"), expected.encode("utf-8"))


def is_loopback_client(request: Request) -> bool:
    """True when the peer address is loopback (or unknown in-process)."""
    client = request.client
    if client is None or not client.host:
        return True
    return client.host in LOOPBACK_CLIENTS


class LoopbackAndBearerMiddleware(BaseHTTPMiddleware):
    """Rejects non-loopback peers (403) and missing/wrong tokens (401).

    ``GET /health`` stays public for liveness probes; everything else requires
    the per-launch bearer token shared with the Go sidecar.
    """

    def __init__(self, app: Any, *, token: str) -> None:
        super().__init__(app)
        self._token = token

    async def dispatch(self, request: Request, call_next: Any) -> Response:
        if not is_loopback_client(request):
            return JSONResponse(
                status_code=403,
                content=error_body("FORBIDDEN", "Automation sidecar only accepts loopback clients"),
            )
        if request.url.path in PUBLIC_PATHS:
            return await call_next(request)
        if not tokens_match(bearer_token(request), self._token):
            return JSONResponse(
                status_code=401,
                content=error_body("UNAUTHORIZED", "Missing or invalid bearer token"),
                headers={"WWW-Authenticate": "Bearer"},
            )
        return await call_next(request)


class RunWorkflowRequest(BaseModel):
    """Body of ``POST /workflows/run`` (docs/API.md §8.3)."""

    workflow: str = Field(min_length=1)
    params: dict[str, Any] = Field(default_factory=dict)


def default_registry() -> WorkflowRegistry:
    """Build the registry with every built-in workflow registered.

    Future automations are additive registrations here (docs/API.md §8.3).
    """
    registry = WorkflowRegistry()
    register_next_workflows(registry)
    register_primitive_workflows(registry)
    return registry


def default_go_callback(settings: Settings) -> GoCallback:
    """Go callback for workflow primitives from ``VIBE_AUTOMATION_GO_*`` settings.

    Unconfigured (no ``VIBE_AUTOMATION_GO_URL``) → a callback that fails with
    503 when a workflow calls ``agent()`` or ``call_tool()``.
    """
    if settings.go_url:
        return HttpGoCallback(settings.go_url, settings.go_token)
    return UnconfiguredGoCallback()


def create_app(
    settings: Settings | None = None,
    registry: WorkflowRegistry | None = None,
    *,
    go_callback: GoCallback | None = None,
) -> FastAPI:
    """Create the FastAPI app for the given settings and workflow registry.

    ``go_callback`` overrides the Go callback built from settings (tests inject
    a fake); otherwise ``VIBE_AUTOMATION_GO_URL`` + ``VIBE_AUTOMATION_GO_TOKEN``
    configure :class:`HttpGoCallback`.
    """
    resolved_settings = settings or Settings()
    resolved_registry = registry or default_registry()
    resolved_callback = (
        go_callback if go_callback is not None else default_go_callback(resolved_settings)
    )

    app = FastAPI(
        title="Mothership Vibe Automation",
        version=__version__,
        docs_url=None,
        redoc_url=None,
        openapi_url=None,
    )
    app.state.settings = resolved_settings
    app.state.registry = resolved_registry
    app.state.go_callback = resolved_callback
    app.add_middleware(LoopbackAndBearerMiddleware, token=resolved_settings.token)

    @app.exception_handler(RequestValidationError)
    async def validation_error_handler(
        _request: Request, exc: RequestValidationError
    ) -> JSONResponse:
        """Report malformed bodies with the shared error envelope (422)."""
        first = exc.errors()[0] if exc.errors() else {}
        location = ".".join(str(part) for part in first.get("loc", ()) if part != "body")
        message = str(first.get("msg", "Invalid request"))
        detail = f"{location}: {message}" if location else message
        return JSONResponse(status_code=422, content=error_body("VALIDATION_ERROR", detail))

    @app.get(HEALTH_PATH)
    def health() -> dict[str, Any]:
        """Liveness probe (no auth): the sidecar is up and lists its workflows."""
        return {
            "status": "ok",
            "service": "vibe-automation",
            "version": __version__,
            "workflows": resolved_registry.names(),
        }

    @app.get("/workflows")
    def list_workflows() -> dict[str, Any]:
        """Registered automations (registry pattern; docs/API.md §8.3)."""
        return {"items": resolved_registry.describe()}

    @app.post("/workflows/run")
    def run_workflow(body: RunWorkflowRequest) -> Response:
        """Invoke a registered workflow by name with a JSON params object."""
        try:
            with bind_callback(resolved_callback):
                result = resolved_registry.run(body.workflow, body.params)
        except UnknownWorkflowError as exc:
            return JSONResponse(status_code=404, content=error_body("NOT_FOUND", str(exc)))
        except WorkflowError as exc:
            return JSONResponse(
                status_code=exc.status_code, content=error_body(exc.code, exc.message)
            )
        return JSONResponse(status_code=200, content=result)

    @app.post("/automations/next")
    def automations_next(body: NextRequest) -> Response:
        """First unchecked PLAN.md slice + prompt context (docs/API.md §8.3).

        ``content`` is the PLAN.md text read by Go (null/omitted = no PLAN.md).
        """
        try:
            result = parse_next(
                body.content,
                plan_path=(body.plan_path or "").strip() or DEFAULT_PLAN_PATH,
                workspace_path=(body.workspace_path or "").strip() or None,
            )
        except WorkflowError as exc:
            return JSONResponse(
                status_code=exc.status_code, content=error_body(exc.code, exc.message)
            )
        return JSONResponse(status_code=200, content=result.model_dump())

    @app.post("/automations/next/complete")
    def automations_next_complete(body: CompleteRequest) -> Response:
        """Mark a PLAN.md slice checkbox checked; returns the updated content."""
        try:
            result = complete_slice(body.content, body.line)
        except WorkflowError as exc:
            return JSONResponse(
                status_code=exc.status_code, content=error_body(exc.code, exc.message)
            )
        return JSONResponse(status_code=200, content=result.model_dump())

    return app
