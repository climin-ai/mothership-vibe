"""FastAPI scaffold: /health, bearer auth, loopback guard, workflow routes."""

from __future__ import annotations

from fastapi.testclient import TestClient

from tests.conftest import TEST_TOKEN, auth_headers
from vibe_automation import __version__
from vibe_automation.app import bearer_token, create_app, tokens_match
from vibe_automation.config import Settings
from vibe_automation.registry import WorkflowError, WorkflowRegistry


def test_health_is_public_and_lists_workflows(client: TestClient) -> None:
    response = client.get("/health")
    assert response.status_code == 200
    assert response.json() == {
        "status": "ok",
        "service": "vibe-automation",
        "version": __version__,
        "workflows": [],
    }


def test_health_ignores_a_bad_token(client: TestClient) -> None:
    response = client.get("/health", headers=auth_headers("wrong-token"))
    assert response.status_code == 200


def test_health_lists_registered_workflows(settings: Settings) -> None:
    registry = WorkflowRegistry()
    registry.register("next", lambda _params: {}, description="Next PLAN.md slice")
    app = create_app(settings, registry)
    with TestClient(app, client=("127.0.0.1", 50000)) as test_client:
        body = test_client.get("/health").json()
    assert body["workflows"] == ["next"]


def test_missing_token_is_401(client: TestClient) -> None:
    for method, path in (("GET", "/workflows"), ("POST", "/workflows/run")):
        response = client.request(method, path, json={} if method == "POST" else None)
        assert response.status_code == 401
        assert response.json()["error"]["code"] == "UNAUTHORIZED"
        assert response.headers["www-authenticate"] == "Bearer"


def test_wrong_token_is_401(client: TestClient) -> None:
    response = client.get("/workflows", headers=auth_headers("not-the-token"))
    assert response.status_code == 401
    assert response.json()["error"]["message"] == "Missing or invalid bearer token"


def test_non_bearer_scheme_is_401(client: TestClient) -> None:
    import base64

    basic = base64.b64encode(f"user:{TEST_TOKEN}".encode()).decode()
    response = client.get("/workflows", headers={"Authorization": f"Basic {basic}"})
    assert response.status_code == 401
    # A bare token without the Bearer scheme is rejected too.
    assert client.get("/workflows", headers={"Authorization": TEST_TOKEN}).status_code == 401


def test_valid_token_lists_workflows(client: TestClient, registry: WorkflowRegistry) -> None:
    registry.register("echo", lambda params: {"echo": params}, description="Echo params")
    response = client.get("/workflows", headers=auth_headers())
    assert response.status_code == 200
    assert response.json() == {"items": [{"name": "echo", "description": "Echo params"}]}


def test_workflows_run_invokes_registered_workflow(
    client: TestClient, registry: WorkflowRegistry
) -> None:
    registry.register("echo", lambda params: {"echo": params.get("text")})
    response = client.post(
        "/workflows/run",
        headers=auth_headers(),
        json={"workflow": "echo", "params": {"text": "hello"}},
    )
    assert response.status_code == 200
    assert response.json() == {"echo": "hello"}

    # `params` is optional and defaults to an empty object.
    response = client.post("/workflows/run", headers=auth_headers(), json={"workflow": "echo"})
    assert response.status_code == 200
    assert response.json() == {"echo": None}


def test_workflows_run_unknown_workflow_is_404(client: TestClient) -> None:
    response = client.post(
        "/workflows/run", headers=auth_headers(), json={"workflow": "missing", "params": {}}
    )
    assert response.status_code == 404
    assert response.json() == {
        "error": {"code": "NOT_FOUND", "message": "Unknown workflow: missing"}
    }


def test_workflows_run_maps_workflow_error(client: TestClient, registry: WorkflowRegistry) -> None:
    def reject(_params: dict) -> dict:
        raise WorkflowError("PLAN.md is not readable", code="PLAN_UNREADABLE", status_code=422)

    registry.register("next", reject)
    response = client.post("/workflows/run", headers=auth_headers(), json={"workflow": "next"})
    assert response.status_code == 422
    assert response.json() == {
        "error": {"code": "PLAN_UNREADABLE", "message": "PLAN.md is not readable"}
    }


def test_workflows_run_validates_body(client: TestClient) -> None:
    response = client.post("/workflows/run", headers=auth_headers(), json={"params": {}})
    assert response.status_code == 422
    response = client.post("/workflows/run", headers=auth_headers(), json={"workflow": ""})
    assert response.status_code == 422


def test_non_loopback_client_is_403_even_with_token(app) -> None:  # noqa: ANN001
    with TestClient(app, client=("192.168.1.50", 50000)) as remote_client:
        response = remote_client.get("/health")
        assert response.status_code == 403
        assert response.json()["error"]["code"] == "FORBIDDEN"
        assert remote_client.get("/workflows", headers=auth_headers()).status_code == 403


def test_bearer_token_parsing() -> None:
    class FakeRequest:
        def __init__(self, header: str) -> None:
            self.headers = {"authorization": header}

    assert bearer_token(FakeRequest("Bearer abc")) == "abc"  # type: ignore[arg-type]
    assert bearer_token(FakeRequest("bearer  abc  ")) == "abc"  # type: ignore[arg-type]
    assert bearer_token(FakeRequest("Basic abc")) == ""  # type: ignore[arg-type]
    assert bearer_token(FakeRequest("")) == ""  # type: ignore[arg-type]


def test_tokens_match_is_exact() -> None:
    assert tokens_match("abc", "abc")
    assert not tokens_match("abc", "abcd")
    assert not tokens_match("", "")
    assert not tokens_match("abc", "")


def test_app_exposes_settings_and_registry(settings: Settings, registry: WorkflowRegistry) -> None:
    app = create_app(settings, registry)
    assert app.state.settings is settings
    assert app.state.registry is registry
    # Internal service: no OpenAPI/docs surface.
    assert app.openapi_url is None
    assert app.docs_url is None
