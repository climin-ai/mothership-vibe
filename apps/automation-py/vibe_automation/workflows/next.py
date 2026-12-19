"""PLAN.md parser workflow for ``/next`` (PRD §5.1 I2, docs/API.md §8.3).

Pure text processing: the Go sidecar reads PLAN.md through its jailed
workspace file access and passes the text in; this workflow parses the
checkboxes, returns the first unchecked slice plus a bounded prompt context,
and for completion flips ``- [ ]`` → ``- [x]`` and hands the updated text back
for Go to write. No file, command or LLM access happens here (languages.md
§6.3).
"""

from __future__ import annotations

import re
from dataclasses import dataclass, field
from typing import Any

from pydantic import ValidationError

from ..models import (
    DEFAULT_PLAN_PATH,
    CompleteRequest,
    CompleteResponse,
    NextRequest,
    NextResponse,
    PlanSliceInfo,
    PlanTask,
)
from ..registry import WorkflowError, WorkflowRegistry

#: A plan larger than this is refused rather than parsed.
PLAN_MAX_BYTES = 1024 * 1024

#: Bound on the raw PLAN.md slice lines embedded in the prompt context.
MAX_SLICE_DETAIL_CHARS = 4000

#: A top-level task: ``- [ ] text`` / ``- [x] text`` / ``- [X] text`` at column 0.
TASK_LINE = re.compile(r"^-\s*\[( |x|X)\]\s+(.+?)\s*$")
#: ``**Title**`` followed by optional trailing text (e.g. `` · Deps: P1.8``).
BOLD_TITLE = re.compile(r"^\*\*(.+?)\*\*(.*)$")
PHASE_LINE = re.compile(r"^##\s+(.+?)\s*$")
VERIFY_BOLD = re.compile(r"\*\*Verify:\*\*\s*(.+)$")
VERIFY_PLAIN = re.compile(r"^\s*(?:[-*]\s+)?\*{0,2}Verify\*{0,2}:\s*(.+)$")
BACKTICK = re.compile(r"`([^`]+)`")
#: Only a token that starts with a known runner is treated as a command, so a
#: UI label like "click `Commit & Open PR`" never becomes a shell command.
COMMAND_PREFIX = re.compile(
    r"^(pnpm|npm|yarn|bun|npx|node|cargo|go|python3?|pytest|make|docker|bash|sh|deno)\b"
)
CHECKBOX_UNCHECKED = re.compile(r"^(-\s*)\[ \]")


@dataclass
class _Task:
    line: int
    phase: str
    title: str
    checked: bool
    verify_command: str | None = None
    details: list[str] = field(default_factory=list)


@dataclass(frozen=True)
class PlanParseResult:
    """Parsed PLAN.md: every task plus the first unchecked one."""

    has_plan_md: bool
    tasks: list[PlanTask]
    next_task: PlanTask | None
    completed_count: int
    total_count: int


def extract_verify_command(line: str) -> str | None:
    """Extract the verification command from a ``Verify:`` line.

    Accepts the bold form (``**Verify:** `pnpm test```) and the plain bullet
    form (``- Verify: `pytest```). Only a backticked token that starts with a
    known runner is accepted; when there is no backticked token, a bare runner
    command is accepted. Anything else yields ``None`` rather than inventing a
    command.
    """
    match = VERIFY_BOLD.search(line) or VERIFY_PLAIN.match(line.rstrip())
    if not match:
        return None
    body = match.group(1).strip()
    if not body:
        return None

    backticked = [candidate.strip() for candidate in BACKTICK.findall(body)]
    for candidate in backticked:
        if COMMAND_PREFIX.match(candidate):
            return candidate
    if not backticked and COMMAND_PREFIX.match(body):
        return body
    return None


def _verify_body(line: str) -> str | None:
    """Return the text after a ``Verify:`` marker, or ``None``."""
    match = VERIFY_BOLD.search(line) or VERIFY_PLAIN.match(line.rstrip())
    return match.group(1).strip() if match else None


def _check_size(content: str) -> None:
    if len(content.encode("utf-8")) > PLAN_MAX_BYTES:
        raise WorkflowError(
            f"PLAN.md is larger than {PLAN_MAX_BYTES // (1024 * 1024)} MB",
            code="PLAN_TOO_LARGE",
            status_code=422,
        )


def _task_title(text: str) -> str:
    """``**Title** · Deps: P1`` → ``Title``; plain checkbox text stays as is."""
    bold = BOLD_TITLE.match(text.strip())
    if bold and bold.group(1).strip():
        return bold.group(1).strip()
    return text.strip()


def _parse_tasks(content: str | None) -> list[_Task]:
    """Parse PLAN.md text into tasks, keeping each slice's raw detail lines."""
    if not content:
        return []
    _check_size(content)
    tasks: list[_Task] = []
    current: _Task | None = None
    collecting_details = False
    phase = "Unphased"

    for index, raw in enumerate(content.splitlines(), start=1):
        line = raw.rstrip()
        phase_match = PHASE_LINE.match(line)
        if phase_match:
            phase = phase_match.group(1).strip() or "Unphased"
            current = None
            collecting_details = False
            continue

        task_match = TASK_LINE.match(line)
        if task_match:
            current = _Task(
                line=index,
                phase=phase,
                title=_task_title(task_match.group(2)),
                checked=task_match.group(1).lower() == "x",
                details=[raw],
            )
            tasks.append(current)
            collecting_details = True
            continue

        if current is None:
            continue

        # Sub-bullets directly under the task belong to its details; the first
        # non-indented non-blank line ends the slice (prose, `---`, heading).
        if collecting_details:
            if not line.strip():
                collecting_details = False
            elif raw[:1] in (" ", "\t"):
                current.details.append(raw)
            else:
                collecting_details = False

        if current.verify_command is None and _verify_body(line) is not None:
            current.verify_command = extract_verify_command(line)

    return tasks


def _public_task(task: _Task) -> PlanTask:
    return PlanTask(
        line=task.line,
        title=task.title,
        phase=task.phase,
        checked=task.checked,
        verify_command=task.verify_command,
    )


def parse_plan(content: str | None) -> PlanParseResult:
    """Parse PLAN.md checkbox tasks (``- [ ]`` / ``- [x]``) with their phases.

    A task's phase is the most recent ``## Heading`` above it (``Unphased``
    before any heading). Its verification command is the first ``Verify:``
    line below it before the next task/heading. Indented (nested) checkboxes
    are not top-level slices.
    """
    tasks = _parse_tasks(content)
    public_tasks = [_public_task(task) for task in tasks]
    next_task = next((task for task in public_tasks if not task.checked), None)
    completed = sum(1 for task in public_tasks if task.checked)
    return PlanParseResult(
        has_plan_md=len(public_tasks) > 0,
        tasks=public_tasks,
        next_task=next_task,
        completed_count=completed,
        total_count=len(public_tasks),
    )


def _slice_details(task: _Task) -> str:
    details = "\n".join(task.details).strip()
    if len(details) > MAX_SLICE_DETAIL_CHARS:
        return details[:MAX_SLICE_DETAIL_CHARS].rstrip() + "\n[slice details truncated]"
    return details


def build_prompt_context(
    task: _Task,
    *,
    plan_path: str = DEFAULT_PLAN_PATH,
    workspace_path: str | None = None,
) -> str:
    """Bounded handoff context for the agent turn that executes ``task``."""
    lines = [
        "You are executing the next unchecked slice of the repository PLAN.md.",
        f"Phase: {task.phase}",
        f"Task: {task.title}",
        f"PLAN.md line: {task.line}",
        (
            f"Verification command: {task.verify_command}"
            if task.verify_command
            else "No verification command was declared for this slice."
        ),
        f"Plan file: {plan_path}",
    ]
    if workspace_path:
        lines.append(f"Workspace: {workspace_path}")
    lines.append("")
    lines.append("Slice details from PLAN.md:")
    lines.append(_slice_details(task))
    lines.append("")
    lines.append("Implement only this slice. Do not start the next one.")
    return "\n".join(lines)


def _slice_info(task: PlanTask | None) -> PlanSliceInfo | None:
    if task is None:
        return None
    return PlanSliceInfo(
        line=task.line,
        title=task.title,
        phase=task.phase,
        verify_command=task.verify_command,
    )


def parse_next(
    content: str | None,
    *,
    plan_path: str = DEFAULT_PLAN_PATH,
    workspace_path: str | None = None,
) -> NextResponse:
    """Build the ``/automations/next`` response from PLAN.md text."""
    plan_path = (plan_path or "").strip() or DEFAULT_PLAN_PATH
    workspace_path = (workspace_path or "").strip() or None
    raw_tasks = _parse_tasks(content)
    public_tasks = [_public_task(task) for task in raw_tasks]
    if not public_tasks:
        return NextResponse(has_plan_md=False)
    next_public = next((task for task in public_tasks if not task.checked), None)
    completed = sum(1 for task in public_tasks if task.checked)
    if next_public is None:
        return NextResponse(
            has_plan_md=True,
            slice=None,
            prompt_context=None,
            slices=public_tasks,
            completed_count=completed,
            total_count=len(public_tasks),
        )
    raw_next = next(task for task in raw_tasks if task.line == next_public.line)
    return NextResponse(
        has_plan_md=True,
        slice=_slice_info(next_public),
        prompt_context=build_prompt_context(
            raw_next, plan_path=plan_path, workspace_path=workspace_path
        ),
        slices=public_tasks,
        completed_count=completed,
        total_count=len(public_tasks),
    )


def _split_line_ending(raw: str) -> tuple[str, str]:
    if raw.endswith("\r\n"):
        return raw[:-2], "\r\n"
    if raw.endswith("\n"):
        return raw[:-1], "\n"
    return raw, ""


def complete_slice(content: str, line: int) -> CompleteResponse:
    """Flip the unchecked checkbox on ``line`` to ``- [x]``.

    Idempotent: a line that is already checked is returned unchanged with
    ``changed: false``. A line that is not a task checkbox is a conflict; an
    out-of-range line is a validation error.
    """
    _check_size(content)
    raw_lines = content.splitlines(keepends=True)
    if line < 1 or line > len(raw_lines):
        raise WorkflowError(
            f"line {line} is out of range (PLAN.md has {len(raw_lines)} lines)",
            code="VALIDATION_ERROR",
            status_code=422,
        )
    body, ending = _split_line_ending(raw_lines[line - 1])
    match = TASK_LINE.match(body.rstrip())
    if match is None:
        raise WorkflowError(
            f"line {line} is not a PLAN.md task checkbox",
            code="CONFLICT",
            status_code=409,
        )
    if match.group(1).lower() == "x":
        updated = content
        changed = False
    else:
        replaced = CHECKBOX_UNCHECKED.sub(r"\1[x]", body, count=1)
        raw_lines[line - 1] = replaced + ending
        updated = "".join(raw_lines)
        changed = True

    result = parse_plan(updated)
    return CompleteResponse(
        content=updated,
        line=line,
        checked=True,
        changed=changed,
        next=_slice_info(result.next_task),
    )


def _validation_message(exc: ValidationError) -> str:
    first = exc.errors()[0] if exc.errors() else {}
    location = ".".join(str(part) for part in first.get("loc", ()))
    message = str(first.get("msg", "Invalid workflow parameters"))
    return f"{location}: {message}" if location else message


def next_workflow(params: dict[str, Any]) -> dict[str, Any]:
    """Registry handler for ``next`` (``POST /workflows/run``)."""
    try:
        request = NextRequest.model_validate(params)
    except ValidationError as exc:
        raise WorkflowError(_validation_message(exc), code="VALIDATION_ERROR") from exc
    return parse_next(
        request.content,
        plan_path=(request.plan_path or "").strip() or DEFAULT_PLAN_PATH,
        workspace_path=(request.workspace_path or "").strip() or None,
    ).model_dump()


def complete_workflow(params: dict[str, Any]) -> dict[str, Any]:
    """Registry handler for ``next.complete`` (``POST /workflows/run``)."""
    try:
        request = CompleteRequest.model_validate(params)
    except ValidationError as exc:
        raise WorkflowError(_validation_message(exc), code="VALIDATION_ERROR") from exc
    return complete_slice(request.content, request.line).model_dump()


def register_next_workflows(registry: WorkflowRegistry) -> None:
    """Register the ``/next`` workflows in the sidecar registry."""
    registry.register(
        "next",
        next_workflow,
        description="Parse PLAN.md checkboxes; return the first unchecked slice and prompt context",
    )
    registry.register(
        "next.complete",
        complete_workflow,
        description="Mark a PLAN.md slice checkbox checked and return the updated content",
    )
