"""Shared pytest fixtures for the automation sidecar tests."""

from __future__ import annotations

from collections.abc import Iterator
from typing import Any

import pytest
from fastapi.testclient import TestClient

from vibe_automation.app import create_app
from vibe_automation.config import Settings
from vibe_automation.registry import WorkflowRegistry

TEST_TOKEN = "test-automation-token-0123456789abcdef"
LOOPBACK = ("127.0.0.1", 50000)


@pytest.fixture
def settings() -> Settings:
    return Settings(token=TEST_TOKEN, port=47614)


@pytest.fixture
def registry() -> WorkflowRegistry:
    return WorkflowRegistry()


@pytest.fixture
def app(settings: Settings, registry: WorkflowRegistry):
    return create_app(settings, registry)


@pytest.fixture
def client(app: Any) -> Iterator[TestClient]:
    """A loopback test client (the sidecar rejects non-loopback peers)."""
    with TestClient(app, client=LOOPBACK) as test_client:
        yield test_client


def auth_headers(token: str = TEST_TOKEN) -> dict[str, str]:
    return {"Authorization": f"Bearer {token}"}
