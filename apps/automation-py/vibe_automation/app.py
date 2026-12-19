"""FastAPI application for the automation sidecar (docs/API.md §8.3).

* Loopback-only and bearer-token protected with a constant-time compare.
* ``GET /health`` is the unauthenticated liveness probe.
* Workflows register in :class:`WorkflowRegistry`; ``GET /workflows`` lists
  them and ``POST /workflows/run`` invokes one by name.
* No direct file, command, database or LLM access (languages.md §6.3): this
  service is a client of the Go sidecar, never a peer.
"""

from __future__ import annotations

import hmac
from typing import Any

from fastapi import FastAPI, Request
from fastapi.responses import JSONResponse
from pydantic import BaseModel, Field
from starlette.middleware.base import BaseHTTPMiddleware
from starlette.responses import Response

from . import __version__
from .config import Settings
from .registry import UnknownWorkflowError, WorkflowError, WorkflowRegistry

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

    P4.2 adds the ``/next`` PLAN.md workflows here; future automations are
    additive registrations (docs/API.md §8.3).
    """
    return WorkflowRegistry()


def create_app(
    settings: Settings | None = None,
    registry: WorkflowRegistry | None = None,
) -> FastAPI:
    """Create the FastAPI app for the given settings and workflow registry."""
    resolved_settings = settings or Settings()
    resolved_registry = registry or default_registry()

    app = FastAPI(
        title="Mothership Vibe Automation",
        version=__version__,
        docs_url=None,
        redoc_url=None,
        openapi_url=None,
    )
    app.state.settings = resolved_settings
    app.state.registry = resolved_registry
    app.add_middleware(LoopbackAndBearerMiddleware, token=resolved_settings.token)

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
            result = resolved_registry.run(body.workflow, body.params)
        except UnknownWorkflowError as exc:
            return JSONResponse(status_code=404, content=error_body("NOT_FOUND", str(exc)))
        except WorkflowError as exc:
            return JSONResponse(
                status_code=exc.status_code, content=error_body(exc.code, exc.message)
            )
        return JSONResponse(status_code=200, content=result)

    return app
