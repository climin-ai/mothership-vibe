"""Workflow registry — automations register themselves once.

Each automation is a named workflow ``handler(params) -> dict`` registered in a
:class:`WorkflowRegistry`. The sidecar exposes every registered workflow
through one generic route (``POST /workflows/run``, docs/API.md §8.3) and
through its own dedicated route when it has one, so future automations are
additive registrations rather than new plumbing.
"""

from __future__ import annotations

from collections.abc import Callable
from dataclasses import dataclass
from typing import Any

#: A workflow takes a JSON object of params and returns a JSON object.
WorkflowHandler = Callable[[dict[str, Any]], dict[str, Any]]


class UnknownWorkflowError(KeyError):
    """Raised when a caller asks for a workflow name that is not registered."""

    def __init__(self, name: str) -> None:
        super().__init__(name)
        self.name = name

    def __str__(self) -> str:
        return f"Unknown workflow: {self.name}"


class WorkflowError(Exception):
    """A workflow rejected its input with a client-facing status and code."""

    def __init__(
        self, message: str, *, code: str = "WORKFLOW_ERROR", status_code: int = 422
    ) -> None:
        super().__init__(message)
        self.message = message
        self.code = code
        self.status_code = status_code


@dataclass(frozen=True)
class Workflow:
    """One registered automation."""

    name: str
    description: str
    handler: WorkflowHandler

    def describe(self) -> dict[str, str]:
        return {"name": self.name, "description": self.description}


class WorkflowRegistry:
    """In-memory registry of workflows keyed by their stable name."""

    def __init__(self) -> None:
        self._workflows: dict[str, Workflow] = {}

    def register(self, name: str, handler: WorkflowHandler, *, description: str = "") -> Workflow:
        """Register a workflow; duplicate names are rejected."""
        key = name.strip()
        if not key:
            raise ValueError("workflow name must not be empty")
        if not callable(handler):
            raise TypeError(f"workflow {key!r} handler must be callable")
        if key in self._workflows:
            raise ValueError(f"workflow {key!r} is already registered")
        workflow = Workflow(name=key, description=description.strip(), handler=handler)
        self._workflows[key] = workflow
        return workflow

    def get(self, name: str) -> Workflow | None:
        return self._workflows.get(name)

    def names(self) -> list[str]:
        """Registered workflow names in registration order."""
        return list(self._workflows)

    def describe(self) -> list[dict[str, str]]:
        """Public descriptions for ``GET /workflows``."""
        return [workflow.describe() for workflow in self._workflows.values()]

    def run(self, name: str, params: dict[str, Any] | None = None) -> dict[str, Any]:
        """Invoke a workflow by name. Raises :class:`UnknownWorkflowError`."""
        workflow = self._workflows.get(name)
        if workflow is None:
            raise UnknownWorkflowError(name)
        result = workflow.handler(dict(params or {}))
        if not isinstance(result, dict):
            raise TypeError(f"workflow {name!r} must return a dict, got {type(result).__name__}")
        return result
