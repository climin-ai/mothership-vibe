"""Pydantic request/response models for the automation sidecar.

Shared shapes for ``POST /automations/next`` and ``POST /automations/next/complete``
(docs/API.md §8.3) and the ``next`` / ``next.complete`` workflows.
"""

from __future__ import annotations

from pydantic import BaseModel, Field

#: Default plan file name used in prompt context when Go does not send a path.
DEFAULT_PLAN_PATH = "PLAN.md"


class PlanSliceInfo(BaseModel):
    """The next unchecked slice (docs/API.md §8.1)."""

    line: int = Field(ge=1, description="1-based line number of the task in PLAN.md")
    title: str
    phase: str = "Unphased"
    verify_command: str | None = None


class PlanTask(BaseModel):
    """One PLAN.md checkbox task (for the slice queue, docs/API.md §5.12)."""

    line: int = Field(ge=1)
    title: str
    phase: str = "Unphased"
    checked: bool
    verify_command: str | None = None


class NextRequest(BaseModel):
    """Body of ``POST /automations/next``.

    ``content`` is the PLAN.md text read by Go through its jailed workspace
    file access; Python never touches the file itself (languages.md §6.3).
    ``content`` omitted or ``null`` means there is no PLAN.md.
    """

    content: str | None = None
    plan_path: str | None = None
    workspace_path: str | None = None


class NextResponse(BaseModel):
    """Result of ``POST /automations/next``."""

    has_plan_md: bool
    slice: PlanSliceInfo | None = None
    prompt_context: str | None = None
    slices: list[PlanTask] = Field(default_factory=list)
    completed_count: int = 0
    total_count: int = 0


class CompleteRequest(BaseModel):
    """Body of ``POST /automations/next/complete``."""

    content: str
    line: int = Field(ge=1, description="1-based line number of the slice to mark checked")


class CompleteResponse(BaseModel):
    """Result of ``POST /automations/next/complete``.

    ``content`` is the updated PLAN.md text for Go to write back through its
    jailed write path; ``changed`` is ``false`` when the line was already
    checked (the flip is idempotent).
    """

    content: str
    line: int
    checked: bool
    changed: bool
    next: PlanSliceInfo | None = None
