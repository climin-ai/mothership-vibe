"""Workflow registry: registration, lookup, run and error mapping."""

from __future__ import annotations

import pytest

from vibe_automation.registry import UnknownWorkflowError, WorkflowError, WorkflowRegistry


def test_register_list_and_describe_in_order() -> None:
    registry = WorkflowRegistry()

    def echo(params: dict) -> dict:
        return {"echo": params.get("text", "")}

    registry.register("echo", echo, description="  Echo text back.  ")
    registry.register("noop", lambda _params: {"ok": True})

    assert registry.names() == ["echo", "noop"]
    assert registry.describe() == [
        {"name": "echo", "description": "Echo text back."},
        {"name": "noop", "description": ""},
    ]
    assert registry.get("echo") is not None
    assert registry.get("missing") is None


def test_duplicate_name_is_rejected() -> None:
    registry = WorkflowRegistry()
    registry.register("next", lambda _params: {})
    with pytest.raises(ValueError, match="already registered"):
        registry.register("next", lambda _params: {})


def test_blank_name_and_non_callable_are_rejected() -> None:
    registry = WorkflowRegistry()
    with pytest.raises(ValueError, match="must not be empty"):
        registry.register("   ", lambda _params: {})
    with pytest.raises(TypeError, match="callable"):
        registry.register("bad", "not-callable")  # type: ignore[arg-type]


def test_run_passes_a_copy_of_params() -> None:
    registry = WorkflowRegistry()
    seen: list[dict] = []

    def handler(params: dict) -> dict:
        seen.append(params)
        count = len(params)
        params["mutated"] = True
        return {"count": count}

    registry.register("inspect", handler)
    original = {"a": 1}
    assert registry.run("inspect", original) == {"count": 1}
    assert original == {"a": 1}
    assert registry.run("inspect") == {"count": 0}


def test_run_unknown_workflow_raises() -> None:
    registry = WorkflowRegistry()
    with pytest.raises(UnknownWorkflowError) as excinfo:
        registry.run("missing")
    assert excinfo.value.name == "missing"
    assert str(excinfo.value) == "Unknown workflow: missing"


def test_handler_must_return_a_dict() -> None:
    registry = WorkflowRegistry()
    registry.register("bad", lambda _params: ["not", "a", "dict"])  # type: ignore[arg-type,return-value]
    with pytest.raises(TypeError, match="must return a dict"):
        registry.run("bad")


def test_workflow_error_carries_status_and_code() -> None:
    error = WorkflowError("PLAN.md not found", code="PLAN_MISSING", status_code=404)
    assert error.message == "PLAN.md not found"
    assert error.code == "PLAN_MISSING"
    assert error.status_code == 404
    default = WorkflowError("bad input")
    assert (default.code, default.status_code) == ("WORKFLOW_ERROR", 422)
