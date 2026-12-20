"""PLAN.md parser workflow (`/next`, P4.2): fixtures, completion, HTTP routes."""

from __future__ import annotations

from pathlib import Path

import pytest
from fastapi.testclient import TestClient

from tests.conftest import TEST_TOKEN, auth_headers
from vibe_automation.app import create_app, default_registry
from vibe_automation.config import Settings
from vibe_automation.registry import WorkflowError, WorkflowRegistry
from vibe_automation.workflows.next import (
    PLAN_MAX_BYTES,
    complete_slice,
    extract_verify_command,
    parse_next,
    parse_plan,
    register_next_workflows,
)

FIXTURES = Path(__file__).resolve().parent / "fixtures"
REPO_PLAN = Path(__file__).resolve().parents[3] / "PLAN.md"


def fixture(name: str) -> str:
    return (FIXTURES / name).read_text(encoding="utf-8")


def test_repo_format_fixture_returns_first_unchecked_slice() -> None:
    content = fixture("plan_repo_format.md")
    response = parse_next(content)

    assert response.has_plan_md is True
    assert response.slice is not None
    assert response.slice.line == 8
    assert response.slice.title == "1.2 — API client"
    assert response.slice.phase == "Phase 1 — Foundation"
    assert response.slice.verify_command == "go test ./internal/automation/"
    assert response.completed_count == 1
    assert response.total_count == 4
    # The slice's line number points at the task line in the fixture.
    assert content.splitlines()[response.slice.line - 1].startswith("- [ ] **1.2 — API client**")

    # Every task is listed for the slice queue (docs/API.md §5.12).
    assert [(task.line, task.checked, task.title) for task in response.slices] == [
        (5, True, "1.1 — Scaffold repo"),
        (8, False, "1.2 — API client"),
        (12, False, "1.3 — Routes"),
        (19, False, "2.1 — Composer mode"),
    ]
    assert response.slices[3].phase == "Phase 2 — UI"
    assert response.slices[3].verify_command == "pnpm test:web"
    assert response.slices[2].verify_command is None

    context = response.prompt_context
    assert context is not None
    for needle in (
        "You are executing the next unchecked slice of the repository PLAN.md.",
        "Phase: Phase 1 — Foundation",
        "Task: 1.2 — API client",
        "PLAN.md line: 8",
        "Verification command: go test ./internal/automation/",
        "Plan file: PLAN.md",
        "Slice details from PLAN.md:",
        "- [ ] **1.2 — API client** · Deps: 1.1",
        "  - Build: loopback HTTP client with timeouts/token.",
        "  - Files: `internal/automation/client.go`.",
        "Implement only this slice. Do not start the next one.",
    ):
        assert needle in context
    # Details stop before the next task/heading.
    assert "1.3 — Routes" not in context
    assert "Phase 2" not in context


def test_prompt_context_includes_optional_paths() -> None:
    content = fixture("plan_repo_format.md")
    response = parse_next(content, plan_path="docs/PLAN.md", workspace_path="/home/u/app")
    assert response.prompt_context is not None
    assert "Plan file: docs/PLAN.md" in response.prompt_context
    assert "Workspace: /home/u/app" in response.prompt_context
    # Blank optional values fall back to the default plan name and no workspace.
    default = parse_next(content, plan_path="  ", workspace_path="  ")
    assert default.prompt_context is not None
    assert "Plan file: PLAN.md" in default.prompt_context
    assert "Workspace:" not in default.prompt_context


def test_mixed_fixture_verify_commands_and_plain_checkbox() -> None:
    content = fixture("plan_mixed.md")
    result = parse_plan(content)
    by_title = {task.title: task for task in result.tasks}

    assert list(by_title) == [
        "3.0 Done",
        "3.1 PR Shipper",
        "3.2 Tests",
        "3.3 Bare command",
        "Plain checkbox task",
        "3.5 Nested",
    ]
    assert by_title["3.0 Done"].checked is True
    # A UI button label in backticks is never reported as a command.
    assert by_title["3.1 PR Shipper"].verify_command is None
    # Non-command backticks are skipped when a runner token exists.
    assert by_title["3.2 Tests"].verify_command == "pnpm test"
    # An unbackticked bare runner command is accepted.
    assert by_title["3.3 Bare command"].verify_command == "pnpm --filter server test"
    # A plain `- [ ]` checkbox is a slice; the `- Verify:` bullet form works.
    assert by_title["Plain checkbox task"].verify_command == "pytest"
    assert by_title["Plain checkbox task"].line == 12
    assert by_title["3.5 Nested"].verify_command is None
    # The nested checkbox is a detail line, not a top-level slice.
    assert result.total_count == 6

    first = parse_next(content)
    assert first.slice is not None
    assert (first.slice.line, first.slice.title) == (6, "3.1 PR Shipper")
    assert first.prompt_context is not None
    assert "No verification command was declared for this slice." in first.prompt_context


@pytest.mark.parametrize(
    ("line", "expected"),
    [
        ("  * **Verify:** `pnpm -r typecheck` succeeds.", "pnpm -r typecheck"),
        ("  * **Verify:** click `Commit & Open PR` and confirm.", None),
        ("  * **Verify:** pnpm --filter server test", "pnpm --filter server test"),
        (
            "  * **Verify:** click `Commit & Open PR` after `pnpm test` succeeds.",
            "pnpm test",
        ),
        ("  - Verify: `pytest -q`", "pytest -q"),
        ("- Verify: `cargo test`", "cargo test"),
        ("  - Verify: click `Run /next` in the composer.", None),
        ("  - Build: no verify marker here", None),
        ("  * **Verify:**", None),
    ],
)
def test_extract_verify_command(line: str, expected: str | None) -> None:
    assert extract_verify_command(line) == expected


def test_all_done_fixture_reports_nothing_to_run() -> None:
    content = fixture("plan_all_done.md")
    response = parse_next(content)
    assert response.has_plan_md is True
    assert response.slice is None
    assert response.prompt_context is None
    assert response.completed_count == 2
    assert response.total_count == 2
    assert all(task.checked for task in response.slices)


def test_unrunnable_fixture_is_not_a_plan() -> None:
    response = parse_next(fixture("plan_unrunnable.md"))
    assert response.has_plan_md is False
    assert response.slice is None
    assert response.prompt_context is None
    assert response.slices == []
    assert response.total_count == 0


@pytest.mark.parametrize("content", [None, ""])
def test_missing_content_means_no_plan(content: str | None) -> None:
    response = parse_next(content)
    assert response.has_plan_md is False
    assert response.slice is None


def test_nested_and_indented_checkboxes_are_ignored() -> None:
    content = "## Phase 1\n\n  - [ ] indented task\n- [ ] **Top level**\n"
    result = parse_plan(content)
    assert [task.title for task in result.tasks] == ["Top level"]
    assert result.tasks[0].line == 4


def test_uppercase_x_counts_as_checked_and_phase_defaults_to_unphased() -> None:
    content = "- [X] **Done first**\n- [ ] **Next**\n"
    result = parse_plan(content)
    assert result.tasks[0].checked is True
    assert result.tasks[0].phase == "Unphased"
    assert result.next_task is not None
    assert result.next_task.line == 2


def test_prompt_context_details_are_bounded() -> None:
    long_bullet = "  - Build: " + ("x" * 6000)
    content = f"## Phase 1\n\n- [ ] **Huge slice**\n{long_bullet}\n"
    response = parse_next(content)
    assert response.prompt_context is not None
    assert "[slice details truncated]" in response.prompt_context
    assert len(response.prompt_context) < 4500
    assert "Implement only this slice. Do not start the next one." in response.prompt_context


def test_plan_too_large_is_rejected() -> None:
    content = "- [ ] **Big**\n" + ("x" * (PLAN_MAX_BYTES + 1))
    with pytest.raises(WorkflowError) as excinfo:
        parse_next(content)
    assert excinfo.value.code == "PLAN_TOO_LARGE"
    assert excinfo.value.status_code == 422
    with pytest.raises(WorkflowError) as excinfo:
        complete_slice(content, 1)
    assert excinfo.value.code == "PLAN_TOO_LARGE"


def test_real_repo_plan_md_parses() -> None:
    content = REPO_PLAN.read_text(encoding="utf-8")
    lines = content.splitlines()
    result = parse_plan(content)

    assert result.has_plan_md is True
    assert result.total_count >= 5
    assert result.completed_count + sum(1 for t in result.tasks if not t.checked) == (
        result.total_count
    )
    for task in result.tasks:
        raw = lines[task.line - 1]
        assert raw.startswith(("- [ ]", "- [x]", "- [X]"))
        assert task.title and task.title in raw
        assert task.phase != ""
    expected_next = next(
        (i for i, line in enumerate(lines, start=1) if line.startswith("- [ ] ")), None
    )
    assert (result.next_task.line if result.next_task else None) == expected_next


# --------------------------------------------------------------------- complete


def test_complete_flips_checkbox_and_reports_next() -> None:
    content = fixture("plan_repo_format.md")
    response = complete_slice(content, 8)

    assert response.checked is True
    assert response.changed is True
    assert response.line == 8
    updated_lines = response.content.splitlines()
    original_lines = content.splitlines()
    assert updated_lines[7] == "- [x] **1.2 — API client** · Deps: 1.1"
    # Only the target line changed.
    for index, (before, after) in enumerate(zip(original_lines, updated_lines, strict=True)):
        if index != 7:
            assert before == after
    assert response.next is not None
    assert (response.next.line, response.next.title) == (12, "1.3 — Routes")
    # The updated content re-parses as the new state.
    reparsed = parse_plan(response.content)
    assert reparsed.completed_count == 2
    assert reparsed.next_task is not None and reparsed.next_task.line == 12


def test_complete_is_idempotent() -> None:
    content = fixture("plan_repo_format.md")
    first = complete_slice(content, 8)
    second = complete_slice(first.content, 8)
    assert second.changed is False
    assert second.checked is True
    assert second.content == first.content
    assert second.next == first.next

    # Completing an already-checked fixture line is also a no-op.
    already = complete_slice(content, 5)
    assert already.changed is False
    assert already.content == content
    assert already.next is not None and already.next.line == 8


def test_complete_last_slice_has_no_next() -> None:
    content = fixture("plan_repo_format.md")
    # Complete the two earlier unchecked slices first, then the last one.
    step1 = complete_slice(content, 8)
    step2 = complete_slice(step1.content, 12)
    assert step2.next is not None and step2.next.line == 19
    response = complete_slice(step2.content, 19)
    assert response.changed is True
    assert response.next is None
    assert "- [x] **2.1 — Composer mode**" in response.content
    assert parse_plan(response.content).next_task is None


def test_complete_preserves_trailing_text_and_plain_checkbox() -> None:
    content = fixture("plan_mixed.md")
    # Walk the mixed fixture in order; the plain checkbox is fourth.
    current = content
    for line in (6, 8, 10, 12):
        response = complete_slice(current, line)
        assert response.changed is True
        current = response.content
    assert current.splitlines()[11] == "- [x] Plain checkbox task"
    assert response.next is not None
    assert (response.next.line, response.next.title) == (14, "3.5 Nested")


def test_complete_rejects_non_task_lines() -> None:
    content = fixture("plan_repo_format.md")
    # Heading (line 3), prose/blank (line 4), detail bullet (line 9).
    for line in (1, 3, 4, 9, 15):
        with pytest.raises(WorkflowError) as excinfo:
            complete_slice(content, line)
        assert excinfo.value.code == "CONFLICT"
        assert excinfo.value.status_code == 409
        assert "not a PLAN.md task checkbox" in excinfo.value.message


@pytest.mark.parametrize("line", [0, -1, 1000])
def test_complete_rejects_out_of_range_lines(line: int) -> None:
    with pytest.raises(WorkflowError) as excinfo:
        complete_slice(fixture("plan_repo_format.md"), line)
    assert excinfo.value.code == "VALIDATION_ERROR"
    assert excinfo.value.status_code == 422


def test_complete_preserves_crlf_and_missing_trailing_newline() -> None:
    content = "## Phase 1\r\n\r\n- [ ] **First**\r\n- [ ] **Last**"
    response = complete_slice(content, 3)
    assert response.changed is True
    assert response.content == "## Phase 1\r\n\r\n- [x] **First**\r\n- [ ] **Last**"
    assert "\n" not in response.content.replace("\r\n", "")
    # The last line has no trailing newline; flipping it keeps it that way.
    last = complete_slice(response.content, 4)
    assert last.content == "## Phase 1\r\n\r\n- [x] **First**\r\n- [x] **Last**"
    assert last.next is None


# ------------------------------------------------------------------- workflows


def test_register_next_workflows_into_a_registry() -> None:
    registry = WorkflowRegistry()
    register_next_workflows(registry)
    assert registry.names() == ["next", "next.complete"]

    content = fixture("plan_repo_format.md")
    next_result = registry.run("next", {"content": content, "plan_path": "PLAN.md"})
    assert next_result["has_plan_md"] is True
    assert next_result["slice"]["line"] == 8
    assert "Task: 1.2 — API client" in next_result["prompt_context"]

    complete_result = registry.run("next.complete", {"content": content, "line": 8})
    assert complete_result["changed"] is True
    assert "- [x] **1.2 — API client**" in complete_result["content"]

    # Workflow parameter validation maps to a 422 WorkflowError.
    with pytest.raises(WorkflowError) as excinfo:
        registry.run("next.complete", {"content": content, "line": 0})
    assert excinfo.value.code == "VALIDATION_ERROR"


def test_default_registry_includes_next_workflows(settings: Settings) -> None:
    registry = default_registry()
    assert registry.names() == ["next", "next.complete", "primitives.demo"]
    app = create_app(settings)
    with TestClient(app, client=("127.0.0.1", 50000)) as client:
        health = client.get("/health").json()
    assert health["workflows"] == ["next", "next.complete", "primitives.demo"]


# ----------------------------------------------------------------------- HTTP


def make_client(settings: Settings) -> TestClient:
    return TestClient(create_app(settings), client=("127.0.0.1", 50000))


def test_http_next_returns_slice_and_prompt_context(settings: Settings) -> None:
    content = fixture("plan_repo_format.md")
    with make_client(settings) as client:
        response = client.post(
            "/automations/next",
            headers=auth_headers(),
            json={"content": content, "plan_path": "PLAN.md"},
        )
    assert response.status_code == 200
    body = response.json()
    assert body["has_plan_md"] is True
    assert body["slice"] == {
        "line": 8,
        "title": "1.2 — API client",
        "phase": "Phase 1 — Foundation",
        "verify_command": "go test ./internal/automation/",
    }
    assert "Implement only this slice." in body["prompt_context"]
    assert body["completed_count"] == 1
    assert body["total_count"] == 4
    assert len(body["slices"]) == 4


def test_http_next_without_content_is_no_plan(settings: Settings) -> None:
    with make_client(settings) as client:
        response = client.post("/automations/next", headers=auth_headers(), json={})
        assert response.status_code == 200
        body = response.json()
        assert body["has_plan_md"] is False
        assert body["slice"] is None
        assert body["prompt_context"] is None
        assert body["slices"] == []


def test_http_next_all_done(settings: Settings) -> None:
    with make_client(settings) as client:
        response = client.post(
            "/automations/next",
            headers=auth_headers(),
            json={"content": fixture("plan_all_done.md")},
        )
    assert response.status_code == 200
    body = response.json()
    assert body["has_plan_md"] is True
    assert body["slice"] is None
    assert body["prompt_context"] is None
    assert body["completed_count"] == body["total_count"] == 2


def test_http_complete_flips_and_is_idempotent(settings: Settings) -> None:
    content = fixture("plan_repo_format.md")
    with make_client(settings) as client:
        first = client.post(
            "/automations/next/complete",
            headers=auth_headers(),
            json={"content": content, "line": 8},
        )
        assert first.status_code == 200
        body = first.json()
        assert body["checked"] is True
        assert body["changed"] is True
        assert body["line"] == 8
        assert body["next"]["line"] == 12
        assert "- [x] **1.2 — API client** · Deps: 1.1" in body["content"]

        second = client.post(
            "/automations/next/complete",
            headers=auth_headers(),
            json={"content": body["content"], "line": 8},
        )
        assert second.status_code == 200
        assert second.json()["changed"] is False
        assert second.json()["content"] == body["content"]


def test_http_complete_error_mapping(settings: Settings) -> None:
    content = fixture("plan_repo_format.md")
    with make_client(settings) as client:
        conflict = client.post(
            "/automations/next/complete",
            headers=auth_headers(),
            json={"content": content, "line": 9},
        )
        assert conflict.status_code == 409
        assert conflict.json()["error"]["code"] == "CONFLICT"

        out_of_range = client.post(
            "/automations/next/complete",
            headers=auth_headers(),
            json={"content": content, "line": 999},
        )
        assert out_of_range.status_code == 422
        assert out_of_range.json()["error"]["code"] == "VALIDATION_ERROR"

        # FastAPI body validation uses the shared error envelope too.
        malformed = client.post(
            "/automations/next/complete", headers=auth_headers(), json={"line": 0}
        )
        assert malformed.status_code == 422
        assert malformed.json()["error"]["code"] == "VALIDATION_ERROR"


def test_http_next_routes_require_the_bearer_token(settings: Settings) -> None:
    content = fixture("plan_repo_format.md")
    with make_client(settings) as client:
        for path, body in (
            ("/automations/next", {"content": content}),
            ("/automations/next/complete", {"content": content, "line": 8}),
        ):
            assert client.post(path, json=body).status_code == 401
            assert client.post(path, headers=auth_headers("nope"), json=body).status_code == 401
            assert client.post(path, headers=auth_headers(TEST_TOKEN), json=body).status_code == 200


def test_http_generic_workflows_run_reaches_next(settings: Settings) -> None:
    content = fixture("plan_repo_format.md")
    with make_client(settings) as client:
        response = client.post(
            "/workflows/run",
            headers=auth_headers(),
            json={"workflow": "next", "params": {"content": content}},
        )
        assert response.status_code == 200
        assert response.json()["slice"]["line"] == 8
