#!/usr/bin/env python3
"""Phase 5 E2E smoke for Mothership Vibe (P5.9): multi-agent Force.

Definition of Done — Phase 5 (PLAN.md): a Force run launches from the composer,
the major (Coordinator) + privates (Workers) execute in isolated worktrees over
the shared board and the captain (verifier) reviews the private branches, the
panel shows live status/tokens/budgets, members can be messaged/stopped, the
run obeys budgets, selected privates can be applied as one snapshot into the
normal diff → PR flow; runs persist and reopen read-only.

What this script does, from a brand-new profile directory:

  1. creates a scratch git repo with a local bare remote (origin looks like
     https://github.com/climin-ai/demo.git; the Go sidecar pushes to the bare
     repo through the VIBE_GITHUB_PUSH_URL override) and a fresh data/config
     profile;
  2. starts the stateful fake Force LLM (scripts/smoke/fake_force_llm.py, with
     hold/block control) and the fake GitHub REST API (scripts/smoke/fake_github.py,
     passed to the Go sidecar as VIBE_GITHUB_API_BASE);
  3. launches the real Tauri app (`pnpm dev` in apps/desktop) on the fresh
     profile, adds a provider pointing at the fake LLM, opens the scratch repo
     and saves a workspace GitHub token — all through the UI;
  4. switches the composer to Force mode, sets 2 privates and launches a run
     (privates hold after posting to the board);
  5. asserts the panel streams the roster + board while the run is active
     (`Force · 2 working`, both private posts), messages private-1 from the
     panel and checks the user message lands on the board with its mention;
  6. releases the privates, waits for the captain's verify_report + completion
     (all members/tasks done, verdict pass) and asserts NOTHING was merged
     without Apply: the main tree is clean and has no private files while the
     private branches carry the commits;
  7. opens Review & apply, checks both privates, applies them as one snapshot
     and asserts both files appear in the main tree and the diff card;
  8. fills the ship form and opens a PR (fake GitHub), asserting the branch
     was pushed to the bare remote and the pull_requests row exists;
  9. closes and relaunches the app on the same profile, reopens the finished
     run from the rail and asserts the read-only view (badge, roster, board,
     diffs intact, no Message/Stop/Stop force buttons);
 10. launches a second run in block mode and stops it with Stop force.

Usage:
    python3 scripts/smoke/phase5_force_smoke.py [--workdir DIR] [--keep-workdir]
                                                [--shots DIR] [--llm-port PORT]

Exit code 0 = every assertion passed; 1 = a step failed (see the log and
<workdir>/shots/failure.png).
"""

from __future__ import annotations

import argparse
import json
import os
import signal
import shutil
import subprocess
import sys
import time
import traceback
import urllib.request
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[2]
SMOKE_DIR = Path(__file__).resolve().parent
sys.path.insert(0, str(SMOKE_DIR))

import phase1_smoke as p1  # noqa: E402

# The provider form copy reused from the Phase 1 smoke; the fake Force LLM
# serves this model id and key.
p1.PROVIDER_NAME = "Force Local"
p1.MODEL_ID = "force-model"
p1.API_KEY = "force-key"

GH_TOKEN = "ghp_fake_force_smoke_token_0123456789"
PR_NUMBER = 42
PR_URL = "https://github.com/climin-ai/demo/pull/42"
WEBVIEW_STORAGE = Path.home() / ".local/share/ai.climin.mothership-vibe/localstorage"
WEBVIEW_BACKUP = Path("/tmp/mv-phase5-webview-backup")


class ForceSmoke(p1.Phase1Smoke):
    def __init__(self, args: argparse.Namespace) -> None:
        super().__init__(args)
        self.gh_port = args.github_port or p1.free_port()
        self.bare = self.workdir / "remote.git"
        self.gh_proc: subprocess.Popen[bytes] | None = None
        self.workspace_id = ""
        self.run_id = ""
        self.backed_up_webview = False

    def log(self, message: str) -> None:
        print(f"[phase5-smoke] {message}", flush=True)

    # ------------------------------------------------------------- AT-SPI utils

    def has_text(self, needle: str) -> bool:
        """True when any accessible node exposes the text in its name or text."""
        root = self.app_root()
        if root is None:
            return False
        wanted = needle.lower()
        for node in self._walk(root):
            try:
                if wanted in (node.get_name() or "").lower():
                    return True
            except Exception:  # noqa: BLE001 - transient AT-SPI errors
                pass
            try:
                if wanted in self.text_of(node).lower():
                    return True
            except Exception:  # noqa: BLE001
                pass
        return False

    def wait_text(self, needle: str, timeout: float = 15, description: str | None = None) -> None:
        self.wait_for(
            lambda: self.has_text(needle),
            timeout=timeout,
            interval=0.3,
            description=description or f"text {needle!r}",
        )

    def wait_text_gone(
        self, needle: str, timeout: float = 15, description: str | None = None
    ) -> None:
        self.wait_for(
            lambda: not self.has_text(needle),
            timeout=timeout,
            interval=0.3,
            description=description or f"disappearance of text {needle!r}",
        )

    def scroll_until_visible(
        self,
        role: str | None = None,
        name: str | None = None,
        contains: str | None = None,
    ):
        """Wheel the canvas until the element sits above the composer dock."""
        window = self.window_bounds(p1.APP_WINDOW_TITLE)
        if window is None:
            self.fail("window not found while scrolling")
        mid_x = window["x"] + window["width"] // 2
        mid_y = window["y"] + int(window["height"] * 0.45)
        top_limit = window["y"] + 60
        bottom_limit = window["y"] + window["height"] - 170
        for _ in range(40):
            nodes = self.find(role=role, name=name, contains=contains)
            if nodes:
                _, y, _, h = self.extents(nodes[-1])
                if y >= top_limit and y + h <= bottom_limit:
                    return nodes[-1]
            self.wheel(-8, mid_x, mid_y)
        self.fail(f"could not scroll {role or 'element'} {name or contains!r} into view")

    # ------------------------------------------------------------- setup

    def prepare_workdir(self) -> None:
        self.workdir.mkdir(parents=True, exist_ok=True)
        self.shots.mkdir(parents=True, exist_ok=True)
        self.data_dir.mkdir(parents=True, exist_ok=True)
        self.config_dir.mkdir(parents=True, exist_ok=True)
        if self.repo.exists():
            shutil.rmtree(self.repo)
        self.repo.mkdir()
        (self.repo / "README.md").write_text(
            "# Force smoke repo\n\nScratch fixture for the Phase 5 Force smoke.\n", encoding="utf-8"
        )
        (self.repo / "a.txt").write_text("alpha\n", encoding="utf-8")
        git_env = dict(os.environ)
        git_env.update(
            {
                "GIT_AUTHOR_NAME": "Smoke",
                "GIT_AUTHOR_EMAIL": "smoke@example.invalid",
                "GIT_COMMITTER_NAME": "Smoke",
                "GIT_COMMITTER_EMAIL": "smoke@example.invalid",
            }
        )
        if self.bare.exists():
            shutil.rmtree(self.bare)
        res = subprocess.run(["git", "init", "--bare", "-q", str(self.bare)], capture_output=True)
        if res.returncode != 0:
            self.fail(f"git init --bare failed: {res.stderr.decode(errors='replace')}")
        for cmd in (
            ["git", "init", "-b", "main"],
            ["git", "add", "-A"],
            ["git", "commit", "-q", "-m", "force smoke fixture"],
            ["git", "remote", "add", "origin", "https://github.com/climin-ai/demo.git"],
            ["git", "push", "-q", f"file://{self.bare}", "main"],
        ):
            result = subprocess.run(
                cmd, cwd=str(self.repo), env=git_env, capture_output=True, text=True
            )
            if result.returncode != 0:
                self.fail(f"{' '.join(cmd)} failed: {result.stdout}{result.stderr}")
        self.log(f"scratch repo {self.repo} with bare remote {self.bare}")

    def start_fake_llm(self) -> None:
        self.fake_llm_log_path.write_text("", encoding="utf-8")
        self.llm_proc = self._spawn(
            [
                sys.executable,
                "-I",
                str(SMOKE_DIR / "fake_force_llm.py"),
                "--port",
                str(self.llm_port),
                "--key",
                self.key,
            ],
            cwd=SMOKE_DIR,
            env=dict(os.environ),
            log_path=self.fake_llm_log_path,
        )
        self.wait_for(
            lambda: p1.port_open(self.llm_port) and self.llm_proc.poll() is None,
            timeout=10,
            interval=0.15,
            description=f"fake Force LLM on 127.0.0.1:{self.llm_port}",
        )
        gh_log = self.workdir / "fake-github.log"
        gh_log.write_text("", encoding="utf-8")
        self.gh_proc = self._spawn(
            [
                sys.executable,
                "-I",
                str(SMOKE_DIR / "fake_github.py"),
                "--port",
                str(self.gh_port),
            ],
            cwd=SMOKE_DIR,
            env=dict(os.environ),
            log_path=gh_log,
        )
        self.wait_for(
            lambda: p1.port_open(self.gh_port) and self.gh_proc.poll() is None,
            timeout=10,
            interval=0.15,
            description=f"fake GitHub on 127.0.0.1:{self.gh_port}",
        )
        self.log(f"fake Force LLM on {self.llm_port}, fake GitHub on {self.gh_port}")

    def control(self, **payload: object) -> None:
        request = urllib.request.Request(
            f"http://127.0.0.1:{self.llm_port}/__control",
            data=json.dumps(payload).encode("utf-8"),
            headers={"Content-Type": "application/json"},
            method="POST",
        )
        with urllib.request.urlopen(request, timeout=5) as response:  # noqa: S310 (loopback)
            response.read()

    def github_requests(self) -> list[dict]:
        with urllib.request.urlopen(  # noqa: S310 (loopback)
            f"http://127.0.0.1:{self.gh_port}/__requests", timeout=5
        ) as response:
            return json.loads(response.read())["requests"]

    def backup_webview_storage(self) -> None:
        """Keep the user's webview localStorage (theme/preferences) intact."""
        if WEBVIEW_STORAGE.exists() and not WEBVIEW_BACKUP.exists():
            shutil.copytree(WEBVIEW_STORAGE, WEBVIEW_BACKUP)
            self.backed_up_webview = True
        if WEBVIEW_STORAGE.exists():
            shutil.rmtree(WEBVIEW_STORAGE, ignore_errors=True)

    def restore_webview_storage(self) -> None:
        if WEBVIEW_BACKUP.exists():
            shutil.rmtree(WEBVIEW_STORAGE, ignore_errors=True)
            shutil.move(str(WEBVIEW_BACKUP), str(WEBVIEW_STORAGE))

    def launch_tauri(self, *, first: bool) -> None:
        self.tauri_log_path.write_text("", encoding="utf-8")
        env = dict(os.environ)
        env.update(
            {
                "NO_AT_BRIDGE": "0",
                "VIBE_DATA_DIR": str(self.data_dir),
                "VIBE_CONFIG_DIR": str(self.config_dir),
                "VIBE_GITHUB_API_BASE": f"http://127.0.0.1:{self.gh_port}",
                "VIBE_GITHUB_PUSH_URL": f"file://{self.bare}",
                "GDK_BACKEND": "x11",

            }
        )
        # The smoke must exercise the supervisor's own automation wiring.
        for key in (
            "VIBE_AUTOMATION_GO_URL",
            "VIBE_AUTOMATION_GO_TOKEN",
            "VIBE_AUTOMATION_URL",
            "VIBE_AUTOMATION_TOKEN",
            "VIBE_API_BIN",
        ):
            env.pop(key, None)
        if self.args.app_bin:
            # Packaged smoke (P6.5): launch the installed binary directly —
            # the supervisor resolves its own packaged sidecars.
            self.tauri_proc = self._spawn(
                [self.args.app_bin], cwd=self.workdir, env=env, log_path=self.tauri_log_path
            )
        else:
            self.tauri_proc = self._spawn(
                ["pnpm", "dev"], cwd=REPO_ROOT / "apps" / "desktop", env=env, log_path=self.tauri_log_path
            )
        self.wait_for(
            lambda: self.app_root() is not None,
            timeout=240,
            interval=0.5,
            description="Tauri app on the AT-SPI bus (NO_AT_BRIDGE=0)",
        )
        if first:
            # Fresh profile: dismiss the Welcome Tour so the rail is reachable.
            try:
                self.click(self.wait_find(role="button", name="Skip", timeout=10))
                self.log("dismissed the Welcome Tour")
            except p1.SmokeFailure:
                self.press("Escape")
        self.wait_for(
            lambda: self.db_ready() and self.find(role="button", contains="Settings"),
            timeout=45,
            interval=0.3,
            description="app shell (rail + SQLite)",
        )
        self.force_first_paint()
        self.log("Tauri app launched on the fresh profile" if first else "Tauri app relaunched")

    def close_app(self) -> None:
        try:
            self.press("Escape")
            time.sleep(0.4)
            self.click(self.wait_find(role="button", name="Close window", timeout=8))
            self.wait_for(
                lambda: self.app_root() is None,
                timeout=15,
                interval=0.4,
                description="app exit",
            )
        except Exception as exc:  # noqa: BLE001
            self.log(f"close_app warning: {exc}")
        self._stop(self.tauri_proc)
        self.tauri_proc = None
        time.sleep(0.6)

    # ------------------------------------------------------------- steps

    def step_set_pat(self) -> None:
        # PR shipping UI (and the per-project GitHub token form) was removed:
        # the agent pushes/pulls through the shell with the user's own SSH/auth.
        self.log("step 3/8: skipped GitHub token (PR shipping UI removed)")

    def switch_to_force_mode(self) -> None:
        self.click(self.wait_find(role="combo box", contains="Mode:", timeout=15))
        self.click(self.wait_find(role="radio menu item", name="Force", timeout=10))
        self.wait_find(role="button", name="Launch force", timeout=10)

    def wait_run(self, run_id: str, statuses: tuple[str, ...], timeout: float = 30) -> tuple:
        def probe():
            rows = self.query(
                "select status, error_code, tokens_used, finished_at from force_runs where id = ?",
                (run_id,),
            )
            if rows and rows[0][0] in statuses:
                return rows[0]
            return None

        return self.wait_for(
            probe, timeout=timeout, interval=0.25, description=f"run {run_id} status {statuses}"
        )

    def git(self, *args: str) -> str:
        result = subprocess.run(
            ["git", "-C", str(self.repo), *args], capture_output=True, text=True
        )
        return (result.stdout + result.stderr).strip()

    def step_force_launch_and_board(self) -> None:
        self.log("step 4/8: Force mode, 2 privates, launch and stream roster + board")
        self.switch_to_force_mode()
        entry = self.wait_find(role="entry", name="Prompt the agent", timeout=10)
        self.click(self.wait_find(role="button", name="Fewer privates", timeout=10))  # 3 -> 2
        self.wait_text("Privates: 2", timeout=10)
        if not self.has_text("wall clock") or not self.has_text("tokens"):
            self.fail("Force launch row budgets readout (wall clock / tokens) missing")
        self.screenshot("01-force-launch-row.png")

        self.control(mode="hold")
        self.fill(entry, "Add retry logic to the client")
        self.click(self.wait_find(role="button", name="Launch force"))
        run = self.wait_for(
            lambda: (
                self.query(
                    "select id from force_runs where workspace_id = ? order by created_at desc limit 1",
                    (self.workspace_id,),
                )
                or [None]
            )[0],
            timeout=20,
            interval=0.25,
            description="force run row",
        )
        self.run_id = run[0]
        self.log(f"launched Force run {self.run_id}")
        self.wait_run(self.run_id, ("running",))
        # Privates post to the board and then hold.
        self.wait_for(
            lambda: self.query(
                "select count(*) from force_board where force_run_id = ?", (self.run_id,)
            )[0][0]
            >= 2,
            timeout=25,
            interval=0.3,
            description="2 private board posts",
        )
        self.wait_text("Force · Add retry logic to the client", timeout=15)
        self.wait_text("Force · 2 working", timeout=15, description="header Force indicator")
        self.wait_text("wrote private-1.txt", timeout=15)
        self.wait_text("wrote private-2.txt", timeout=15)
        members = self.query(
            "select name, status from force_members where force_run_id = ? order by created_at",
            (self.run_id,),
        )
        statuses = [m[1] for m in members]
        if statuses.count("working") != 2 or any(
            s in ("done", "failed", "stopped") for s in statuses
        ):
            self.fail(f"member statuses while running = {members}")
        assignments = self.query(
            "select fm.name, s.provider_id, s.model_id from force_members fm "
            "join sessions s on s.id = fm.session_id where fm.force_run_id = ? order by fm.name",
            (self.run_id,),
        )
        if len(assignments) != 4 or any(not row[1] or row[2] != "force-model" for row in assignments):
            self.fail(f"member model assignments = {assignments!r}, want all on force-model")
        self.screenshot("02-force-panel-live.png")
        self.log("panel streams roster (major waiting, captain idle, 2 privates working) and both board posts; "
                 "each member session keeps its provider/model assignment")

    def step_message_worker(self) -> None:
        self.log("step 5/8: message private-1 from the panel")
        buttons = self.find(role="button", name="Message")
        if len(buttons) < 2:
            self.fail(f"expected Message buttons on the roster cards, found {len(buttons)}")
        self.click(buttons[2])  # major, captain, private-1, private-2
        msg_entry = self.wait_find(role="entry", name="Message private-1", timeout=10)
        self.fill(msg_entry, "Focus on the timeout first")
        self.click(self.wait_find(role="button", name="Send", timeout=10))
        self.wait_for(
            lambda: self.query(
                "select mentions_json from force_board where force_run_id = ? and agent = 'user' and text = ?",
                (self.run_id, "Focus on the timeout first"),
            ),
            timeout=10,
            interval=0.25,
            description="user board message row",
        )
        mentions = self.query(
            "select mentions_json from force_board where force_run_id = ? and agent = 'user'",
            (self.run_id,),
        )[0][0]
        if "private-1" not in mentions:
            self.fail(f"user message mentions = {mentions!r}, want private-1")
        self.wait_text("Focus on the timeout first", timeout=10)
        self.screenshot("03-force-message.png")
        self.log("user message appended to the board with its @private-1 mention")

    def step_release_and_review_diffs(self) -> None:
        self.log("step 6/8: release privates; nothing is merged without Apply")
        head_before = self.git("rev-parse", "HEAD")
        self.control(release=True)
        self.wait_run(self.run_id, ("completed",), timeout=40)
        self.wait_text("Force complete", timeout=15)
        members = self.query(
            "select status from force_members where force_run_id = ?", (self.run_id,)
        )
        if sorted(m[0] for m in members) != ["done", "done", "done", "done"]:
            self.fail(f"member statuses after completion = {members}")
        verdict = self.query("select verdict from force_runs where id = ?", (self.run_id,))[0][0]
        if verdict != "pass":
            self.fail(f"captain verdict = {verdict!r}, want 'pass'")
        board_after = self.query(
            "select agent, text, mentions_json from force_board where force_run_id = ? order by seq",
            (self.run_id,),
        )
        report = board_after[-1]
        if report[0] != "captain" or not report[1].startswith("VERDICT: PASS") or "major" not in report[2]:
            self.fail(f"captain report row = {report!r}")
        self.wait_text("Captain: PASS", timeout=10)
        tasks = self.query("select status from force_tasks where force_run_id = ?", (self.run_id,))
        if len(tasks) != 2 or any(t[0] != "done" for t in tasks):
            self.fail(f"tasks after completion = {tasks}")
        # Nothing merged without Apply: the main tree is clean, has no private
        # files and HEAD has not moved, while the private branches carry commits.
        if self.git("status", "--porcelain") != "":
            self.fail(f"main tree changed before Apply: {self.git('status', '--porcelain')!r}")
        for name in ("private-1.txt", "private-2.txt"):
            if (self.repo / name).exists():
                self.fail(f"{name} appeared in the main tree before Apply")
        if self.git("rev-parse", "HEAD") != head_before:
            self.fail("main HEAD moved before Apply")
        for private in ("private-1", "private-2"):
            content = self.git("show", f"vibe/force-{self.run_id}/{private}:{private}.txt")
            if content != f"work by {private}":
                self.fail(f"{private} branch content = {content!r}")
        self.screenshot("04-force-complete.png")
        self.log("run completed with captain verdict PASS; main tree untouched while private branches hold the work")

    def step_apply_and_pr(self) -> None:
        self.log("step 7/8: Review & apply both privates, then verify the Changes card")
        self.click(self.wait_find(role="button", name="Review & apply", timeout=15))
        self.wait_text("Apply selected privates", timeout=10)
        for name in ("Apply private-1", "Apply private-2"):
            box = self.wait_find(role="check box", name=name, timeout=10)
            x, y, _, h = self.extents(box)
            self.click_xy(x + 8, y + h // 2)
            time.sleep(0.2)
            if not box.get_state_set().contains(self.Atspi.StateType.CHECKED):
                self.click_xy(x + 8, y + h // 2)
                time.sleep(0.2)
            if not box.get_state_set().contains(self.Atspi.StateType.CHECKED):
                self.fail(f"checkbox {name} did not become checked")
        self.screenshot("05-apply-dialog.png")
        self.click(self.wait_find(role="button", name="Apply selected", timeout=10))
        self.wait_gone(role="button", name="Apply selected", description="apply dialog closed")
        for name in ("private-1.txt", "private-2.txt"):
            self.wait_for(
                lambda n=name: (self.repo / n).exists(),
                timeout=10,
                interval=0.2,
                description=f"{name} applied to the main tree",
            )
        status = self.git("status", "--porcelain")
        if "private-1.txt" not in status or "private-2.txt" not in status:
            self.fail(f"git status after Apply = {status!r}")
        self.wait_text("Changes", timeout=15)
        self.wait_text("private-1.txt", timeout=15)
        self.wait_text("private-2.txt", timeout=15)
        self.screenshot("06-diff-card.png")
        self.log("Apply wrote both private files into the main tree; Changes card shows them")

    def step_reopen_readonly(self) -> None:
        self.log("step 8/8: relaunch, reopen the run read-only, then stop a second run")
        git_env = dict(os.environ)
        git_env.update(
            {
                "GIT_AUTHOR_NAME": "Smoke",
                "GIT_AUTHOR_EMAIL": "smoke@example.invalid",
                "GIT_COMMITTER_NAME": "Smoke",
                "GIT_COMMITTER_EMAIL": "smoke@example.invalid",
            }
        )
        for cmd in (
            ["git", "-C", str(self.repo), "add", "-A"],
            ["git", "-C", str(self.repo), "commit", "-q", "-m", "applied force work"],
        ):
            result = subprocess.run(cmd, env=git_env, capture_output=True, text=True)
            if result.returncode != 0:
                self.fail(f"committing applied work failed: {result.stdout}{result.stderr}")

        self.close_app()
        self.launch_tauri(first=False)
        self.wait_text("Add retry logic to the client", timeout=15)
        row = self.wait_find(role="button", contains="Add retry logic to the client", timeout=10)
        self.click(row)
        self.wait_text("Force · Add retry logic to the client", timeout=15)
        self.wait_text("Read-only · finished", timeout=15)
        self.wait_text("wrote private-1.txt", timeout=15)
        self.wait_text("wrote private-2.txt", timeout=15)
        self.wait_text("VERDICT: PASS", timeout=15)
        self.wait_text("Captain: PASS", timeout=15)
        self.wait_text("Private diffs", timeout=15)
        for name in ("Stop force", "Message", "Stop"):
            if self.find(role="button", name=name):
                self.fail(f"read-only Force panel still shows a {name!r} button")
        self.wait_find(role="button", name="Delete run", timeout=10)
        board_rows = self.query(
            "select count(*) from force_board where force_run_id = ?", (self.run_id,)
        )[0][0]
        if board_rows != 4:  # 2 private posts + the user message + the captain report
            self.fail(f"history board rows = {board_rows}, want 4")
        self.screenshot("08-reopened-readonly.png")
        self.log("reopened read-only: badge shown, roster/board/diffs intact, no action buttons")

        # Second run in block mode → Stop force. The private count resets to
        # the default (3) on a fresh launch, so step it down to 2 again.
        self.control(mode="block")
        self.switch_to_force_mode()
        self.click(self.wait_find(role="button", name="Fewer privates", timeout=10))
        self.wait_text("Privates: 2", timeout=10)
        entry = self.wait_find(role="entry", name="Prompt the agent", timeout=10)
        self.fill(entry, "Second goal to stop")
        self.click(self.wait_find(role="button", name="Launch force", timeout=10))
        second = self.wait_for(
            lambda: (
                self.query(
                    "select id from force_runs where workspace_id = ? and goal = ? "
                    "order by created_at desc limit 1",
                    (self.workspace_id, "Second goal to stop"),
                )
                or [None]
            )[0],
            timeout=20,
            interval=0.25,
            description="second force run row",
        )
        second_id = second[0]
        self.wait_run(second_id, ("running",))
        self.wait_for(
            lambda: self.query(
                "select count(*) from force_board where force_run_id = ?", (second_id,)
            )[0][0]
            >= 2,
            timeout=25,
            interval=0.3,
            description="second run board posts",
        )
        self.wait_text("Force · Second goal to stop", timeout=15)
        self.click(self.wait_find(role="button", name="Stop force", timeout=10))
        self.wait_text("Stop force?", timeout=10)
        self.screenshot("09-stop-dialog.png")
        stop_buttons = self.find(role="button", name="Stop force")
        if not stop_buttons:
            self.fail("Stop force button not found in the dialog")
        self.click(stop_buttons[-1])
        self.wait_run(second_id, ("stopped",), timeout=20)
        statuses = [
            s[0]
            for s in self.query(
                "select status from force_members where force_run_id = ?", (second_id,)
            )
        ]
        # A member that had already finished before the stop may be `done`;
        # nothing may still be running or waiting, and the stop must have
        # stopped at least the major and one other member.
        if any(s not in ("stopped", "done") for s in statuses) or statuses.count("stopped") < 2:
            self.fail(f"member statuses after Stop force = {statuses}")
        self.wait_text_gone("Stop force?", description="Stop dialog closed")
        self.wait_text("Force stopped", timeout=15)
        self.screenshot("10-force-stopped.png")
        self.log("Stop force marked the second run and its members stopped")

    # ------------------------------------------------------------- run / cleanup

    def run(self) -> None:
        self.preflight()
        self.backup_webview_storage()
        self.prepare_workdir()
        self.build_sidecar()
        self.start_fake_llm()
        self.ensure_vite()
        self.launch_tauri(first=True)
        self.step_set_provider()
        self.step_open_folder()
        self.step_set_pat()
        self.step_force_launch_and_board()
        self.step_message_worker()
        self.step_release_and_review_diffs()
        self.step_apply_and_pr()
        self.step_reopen_readonly()
        self.log("ALL PHASE 5 FORCE SMOKE CHECKS PASSED")

    # ---- cleanup ------------------------------------------------------------

    def _descendant_pids(self) -> set[int]:
        """Every descendant of our own spawned Tauri process (it is the
        supervisor that spawned the vibe-server / vibe-automation sidecars).
        A blanket `pkill -f vibe-server` would also murder the user's running
        installed app's sidecars — it did exactly that once."""
        pids: set[int] = set()
        if self.tauri_proc is None or self.tauri_proc.poll() is not None:
            return pids
        frontier = [self.tauri_proc.pid]
        while frontier:
            current = frontier.pop()
            out = subprocess.run(
                ["pgrep", "-P", str(current)], capture_output=True, text=True
            ).stdout
            for token in out.split():
                try:
                    pid = int(token)
                except ValueError:
                    continue
                if pid not in pids:
                    pids.add(pid)
                    frontier.append(pid)
        return pids

    def _log_pids(self) -> set[int]:
        """Sidecar pids the supervisor recorded in our own tauri log
        ("automation spawned ... (pid N)") — covers a sidecar that detached
        from the process group."""
        import re

        pids: set[int] = set()
        try:
            log = self.tauri_log_path.read_text(encoding="utf-8", errors="replace")
        except OSError:
            return pids
        for match in re.finditer(r"\(pid (\d+)\)", log):
            pid = int(match.group(1))
            if pid != self.tauri_proc.pid:
                pids.add(pid)
        return pids

    def _kill_pids(self, pids: set[int]) -> None:
        for pid in pids:
            try:
                os.kill(pid, signal.SIGTERM)
            except (ProcessLookupError, PermissionError):
                continue
        if not pids:
            return
        time.sleep(0.5)
        for pid in pids:
            try:
                os.kill(pid, signal.SIGKILL)
            except (ProcessLookupError, PermissionError):
                continue

    def cleanup(self) -> None:
        # Collect OUR sidecar pids while our supervisor is still alive, then
        # stop the process groups; anything escaped is killed by exact pid.
        # Never pkill by name: the user's installed app runs the same binaries.
        sidecar_pids = self._descendant_pids() | self._log_pids()
        self._stop(self.tauri_proc)
        self._stop(self.vite_proc)
        self._stop(self.llm_proc)
        self._stop(self.gh_proc)
        self._kill_pids(sidecar_pids)
        for handle in self._log_files:
            try:
                handle.close()  # type: ignore[attr-defined]
            except Exception:  # noqa: BLE001
                pass
        time.sleep(0.5)
        self.restore_webview_storage()
        if not self.args.keep_workdir:
            shutil.rmtree(self.workdir, ignore_errors=True)
        else:
            self.log(f"kept workdir {self.workdir}")


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="Phase 5 E2E smoke: Force launch -> board -> message -> diffs -> apply -> PR -> read-only -> stop",
    )
    parser.add_argument("--workdir", help="Scratch dir for the fresh profile and scratch repo")
    parser.add_argument("--shots", help="Directory for screenshots (default <workdir>/shots)")
    parser.add_argument("--llm-port", type=int, default=0, help="Port for the fake Force LLM")
    parser.add_argument("--github-port", type=int, default=0, help="Port for the fake GitHub API")
    parser.add_argument("--key", default=p1.API_KEY, help="API key saved for the fake provider")
    parser.add_argument("--vite-url", default="http://localhost:5173", help="Vite dev server URL")
    parser.add_argument(
        "--app-bin",
        help="Launch this packaged binary directly (P6.5 packaged smoke) instead of `pnpm dev` + vite",
    )
    parser.add_argument(
        "--keep-workdir",
        action="store_true",
        help="Keep the workdir (profile, logs, screenshots) after the run",
    )
    return parser.parse_args(argv)


def main(argv: list[str]) -> int:
    args = parse_args(argv)
    smoke = ForceSmoke(args)
    try:
        smoke.run()
    except p1.SmokeFailure as exc:
        print(f"[phase5-smoke] FAIL: {exc}", file=sys.stderr)
        try:
            smoke.screenshot("failure.png")
        except Exception:  # noqa: BLE001
            pass
        if args.keep_workdir:
            print(f"[phase5-smoke] logs and screenshots in {smoke.workdir}", file=sys.stderr)
        return 1
    except Exception:  # noqa: BLE001
        traceback.print_exc()
        print("[phase5-smoke] FAIL: unexpected error", file=sys.stderr)
        try:
            smoke.screenshot("failure.png")
        except Exception:  # noqa: BLE001
            pass
        if args.keep_workdir:
            print(f"[phase5-smoke] logs and screenshots in {smoke.workdir}", file=sys.stderr)
        return 1
    finally:
        smoke.cleanup()
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
