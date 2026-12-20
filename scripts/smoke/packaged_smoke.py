#!/usr/bin/env python3
"""Packaged E2E smoke for Mothership Vibe (P6.5) — the installed app.

PLAN.md P6.5: drive the installed app (the `.deb` or `.pkg.tar.zst` from
P6.3/P6.4) over AT-SPI: open folder, chat turn, approval, diff→PR, `/next`,
Force run, revert, restart persistence; screenshots.

This script covers the checklist items the other smokes do not, against the
packaged binary; it runs the full Phase 1 scenario first (provider key →
open folder → chat turn) and then adds:

  * **Approval gate:** Settings → Commands → enable shell; a prompt whose
    fake-LLM tool call is `run_command echo … > prod.env` hits the env-guard
    ask → the feed shows the pending ApprovalCard → Approve → the file is
    created and the card reads "Approved — Run command"; a second ask →
    Deny → the file is absent and the card reads "Denied — Run command"
    with a BLOCKED tool call row;
  * **Revert:** a turn diff card's Revert action (RevertTurnDialog) puts the
    workspace tree back to HEAD (prod.env removed, `git status` clean);
  * **/next:** typing `/next` in the composer runs the next PLAN.md slice
    through the packaged Python automation sidecar and checks the slice off
    in PLAN.md on disk;
  * **Restart persistence** (Phase 1 step 4) closes and relaunches the
    packaged app on the same profile and asserts everything is restored.

Run the Force + diff→PR + read-only-restart half of the checklist with the
same package via:

    python3 scripts/smoke/phase5_force_smoke.py --app-bin <prefix>/usr/bin/mothership-vibe

Usage:
    python3 scripts/smoke/packaged_smoke.py --package dist/packages/<file>
                                           [--workdir DIR] [--shots DIR]
                                           [--llm-port PORT] [--keep-workdir]

`--package` accepts the `.pkg.tar.zst` (extracted with tar --zstd) or the
`.deb` (extracted with dpkg-deb, or ar+tar without dpkg; no root needed —
the package is unpacked into a throwaway prefix, mirroring P6.3's packaged
verification). The app is launched from the extracted
`usr/bin/mothership-vibe` so the supervisor wires its own packaged sidecars
(`/usr/lib/mothership-vibe/vibe-server`, `/usr/bin/vibe-automation`).

Exit code 0 = every assertion passed; 1 = a step failed (see the log and
<workdir>/shots/failure.png).
"""

from __future__ import annotations

import argparse
import json
import shutil
import subprocess
import sys
import time
import traceback
import urllib.request
from pathlib import Path

import phase1_smoke as p1

CHECK_COMMAND_APPROVE = "echo smoke-approved > prod.env"
CHECK_COMMAND_DENY = "echo smoke-blocked > blocked.env"
APPROVE_PROMPT = "Create prod.env for me."
DENY_PROMPT = "Create blocked.env too."
APPROVED_FILE = "prod.env"
DENIED_FILE = "blocked.env"


def extract_package(package: Path, prefix: Path) -> Path:
    """Unpack the .pkg.tar.zst or .deb into `prefix`; return the app binary."""
    prefix.mkdir(parents=True, exist_ok=True)
    name = package.name
    if name.endswith(".pkg.tar.zst"):
        result = subprocess.run(
            ["tar", "--zstd", "-xf", str(package), "-C", str(prefix)],
            capture_output=True,
            text=True,
            check=False,
        )
        if result.returncode != 0:
            raise p1.SmokeFailure(f"tar --zstd extract failed: {result.stderr.strip()}")
    elif name.endswith(".deb"):
        if shutil.which("dpkg-deb") is not None:
            result = subprocess.run(
                ["dpkg-deb", "-x", str(package), str(prefix)],
                capture_output=True,
                text=True,
                check=False,
            )
            if result.returncode != 0:
                raise p1.SmokeFailure(f"dpkg-deb -x failed: {result.stderr.strip()}")
        else:
            # ar + unpack data.tar.* manually (no dpkg on this host).
            listed = subprocess.run(
                ["ar", "t", str(package)], capture_output=True, text=True, check=False
            )
            data = next((m for m in listed.stdout.split() if m.startswith("data.tar")), None)
            if data is None:
                raise p1.SmokeFailure(f"no data.tar member in {package}")
            extract = subprocess.run(
                ["ar", "x", str(package), data],
                cwd=str(prefix),
                capture_output=True,
                text=True,
                check=False,
            )
            if extract.returncode != 0:
                raise p1.SmokeFailure(f"ar x failed: {extract.stderr.strip()}")
            untar = subprocess.run(
                ["tar", "-xf", str(prefix / data), "-C", str(prefix)],
                capture_output=True,
                text=True,
                check=False,
            )
            if untar.returncode != 0:
                raise p1.SmokeFailure(f"tar -xf {data} failed: {untar.stderr.strip()}")
    else:
        raise p1.SmokeFailure(f"unsupported package format: {name}")

    binary = prefix / "usr" / "bin" / "mothership-vibe"
    expected = [
        binary,
        prefix / "usr" / "bin" / "vibe-automation",
        prefix / "usr" / "lib" / "mothership-vibe" / "vibe-server",
    ]
    missing = [str(p) for p in expected if not p.is_file()]
    if missing:
        raise p1.SmokeFailure(f"package {name} is missing files: {', '.join(missing)}")
    desktop_entries = list((prefix / "usr" / "share" / "applications").glob("*mothership*"))
    if not desktop_entries:
        raise p1.SmokeFailure(f"package {name} has no desktop entry")
    return binary


class PackagedSmoke(p1.Phase1Smoke):
    def __init__(self, args: argparse.Namespace) -> None:
        super().__init__(args)
        self.prefix = self.workdir / "prefix"

    def log(self, message: str) -> None:
        print(f"[packaged-smoke] {message}", flush=True)

    # ------------------------------------------------------------- AT-SPI text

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
            except Exception:  # noqa: BLE001 - transient AT-SPI errors
                pass
        return False

    def wait_text(self, needle: str, timeout: float = 15, description: str | None = None) -> None:
        self.wait_for(
            lambda: self.has_text(needle),
            timeout=timeout,
            interval=0.3,
            description=description or f"text {needle!r}",
        )

    # ------------------------------------------------------------- overrides

    def preflight(self) -> None:
        super().preflight()
        package = Path(self.args.package).resolve()
        if not package.is_file():
            self.fail(f"--package not found: {package}")
        self.log(f"extracting {package.name} → {self.prefix}")
        try:
            binary = extract_package(package, self.prefix)
        except p1.SmokeFailure as exc:
            self.fail(str(exc))
        self.args.app_bin = str(binary)
        self.log(f"packaged app binary ready: {binary}")

    # ----------------------------------------------------------------- steps

    def step_enable_shell(self) -> None:
        self.log("step 5/9: enable shell commands in Settings → Commands")
        self.click(self.wait_find(role="button", name="Settings"))
        self.click(self.wait_find(role="button", name="Commands"))
        switch = self.wait_find(name="Allow shell commands", description="shell toggle")

        def checked() -> bool:
            state = switch.get_state_set()
            return state.contains(self.Atspi.StateType.CHECKED) or state.contains(
                self.Atspi.StateType.PRESSED
            )

        if not checked():
            self.click(switch)
        row = self.wait_for(
            lambda: (
                self.query(
                    "select value_json from app_settings where key = 'shell_enabled'"
                )
                or [None]
            )[0],
            timeout=10,
            interval=0.25,
            description="app_settings.shell_enabled row",
        )
        if json.loads(row[0]) is not True:
            self.fail(f"app_settings shell_enabled = {row[0]!r}, expected true")
        self.screenshot("06-shell-enabled.png")
        self.click(self.find(role="button", contains="Close settings")[0])
        self.wait_gone(role="button", contains="Close settings", description="Settings closed")
        self.log("shell enabled and persisted in app_settings")

    def _send_and_wait_card(self, prompt: str, command: str) -> object:
        """Set the fake-LLM one-shot run_command scenario, send `prompt`,
        wait for the pending ApprovalCard, return its Approve button."""
        request = urllib.request.Request(
            f"http://127.0.0.1:{self.llm_port}/__control",
            data=json.dumps({"command": command}).encode(),
            headers={"Content-Type": "application/json"},
            method="POST",
        )
        with urllib.request.urlopen(request, timeout=5) as response:  # noqa: S310 (loopback)
            if response.status != 200:
                self.fail(f"fake LLM __control failed: {response.status}")
        entry = self.wait_find(role="entry", name="Prompt the agent", timeout=15)
        self.fill(entry, prompt)
        self.press("Return")
        return self.wait_find(role="button", name="Approve", timeout=30, description="pending ApprovalCard")

    def step_approval(self) -> None:
        self.log("step 6/9: env-guard ask → Approve creates prod.env")
        approve_button = self._send_and_wait_card(APPROVE_PROMPT, CHECK_COMMAND_APPROVE)
        self.screenshot("07-approval-pending.png")
        if (self.repo / APPROVED_FILE).exists():
            self.fail(f"{APPROVED_FILE} exists before Approve")
        self.click(approve_button)

        self.wait_for(
            lambda: (self.repo / APPROVED_FILE).exists(),
            timeout=20,
            interval=0.25,
            description=f"{APPROVED_FILE} to be created after Approve",
        )
        self.wait_text("Approved — Run command", timeout=15, description="resolved approval card")

        def approved_call():
            rows = self.query(
                "select tool_name, status, approval_status from tool_calls "
                "where tool_name = 'run_command' order by created_at desc limit 1"
            )
            return rows[0] if rows else None

        row = self.wait_for(approved_call, timeout=10, interval=0.25, description="run_command row")
        if row[1] != "success" or row[2] != "approved":
            self.fail(f"approved run_command row {row!r}, expected (success, approved)")
        self.screenshot("08-approval-approved.png")
        self.log(f"Approve: {APPROVED_FILE} created, tool_calls (success, approved)")

        self.log("step 6a/9: Revert this turn restores the workspace tree")
        # Revert the approve turn while it is the newest un-reverted snapshot
        # (a turn revert restores the pre-turn state, so reverting a LATER
        # turn never removes files created by an earlier one; and an older
        # turn's revert is refused with 409 while a newer snapshot exists).
        revert_buttons = self.find(role="button", name="Revert")
        if not revert_buttons:
            self.fail("no Revert button on any turn diff card")
        self.click(revert_buttons[-1])
        self.wait_find(role="button", name="Revert turn", timeout=10, description="RevertTurnDialog")
        self.screenshot("10-revert-dialog.png")
        self.click(self.wait_find(role="button", name="Revert turn"))
        self.wait_for(
            lambda: not (self.repo / APPROVED_FILE).exists(),
            timeout=20,
            interval=0.25,
            description=f"{APPROVED_FILE} to be removed by the revert",
        )
        status = subprocess.run(
            ["git", "status", "--porcelain"],
            cwd=str(self.repo),
            capture_output=True,
            text=True,
            check=False,
        )
        if status.returncode != 0 or status.stdout.strip():
            self.fail(f"git status not clean after revert: {status.stdout!r} {status.stderr!r}")
        self.wait_text("Reverted", timeout=15, description="turn diff card 'Reverted' state")
        self.screenshot("11-reverted.png")
        self.log("revert: prod.env removed, git status clean, card shows Reverted")

        self.log("step 6b/9: second ask → Deny blocks the tool")
        self._send_and_wait_card(DENY_PROMPT, CHECK_COMMAND_DENY)
        deny_button = self.wait_find(role="button", name="Deny", timeout=10, description="Deny button")
        self.click(deny_button)
        self.wait_text("Denied — Run command", timeout=15, description="denied approval card")
        time.sleep(1.0)
        if (self.repo / DENIED_FILE).exists():
            self.fail(f"{DENIED_FILE} exists after Deny")

        def denied_call():
            rows = self.query(
                "select tool_name, status, approval_status from tool_calls "
                "where tool_name = 'run_command' and approval_status = 'denied' "
                "order by created_at desc limit 1"
            )
            return rows[0] if rows else None

        row = self.wait_for(
            denied_call, timeout=10, interval=0.25, description="denied run_command row"
        )
        if row[1] != "blocked":
            self.fail(f"denied run_command row {row!r}, expected status 'blocked'")
        self.screenshot("09-approval-denied.png")
        self.log(f"Deny: {DENIED_FILE} absent, tool_calls (blocked, denied)")

    def step_next_slice(self) -> None:
        self.log("step 8/9: /next checks off the next PLAN.md slice")
        plan_path = self.repo / "PLAN.md"
        before = plan_path.read_text(encoding="utf-8")
        if "- [x]" in before:
            self.fail("fixture PLAN.md already fully checked before /next")
        # Switch the composer to Run /next mode (the slash-command palette
        # intercepts Return on "/next" text; the mode route is the reliable
        # one) and send with the empty composer.
        self.click(self.wait_find(role="combo box", contains="Mode:"))
        self.click(self.wait_find(role="radio menu item", name="Run /next", timeout=10))
        send = self.wait_find(role="button", name="Send prompt", timeout=10)
        self.click(send)

        self.wait_for(
            lambda: "- [x]" in plan_path.read_text(encoding="utf-8"),
            timeout=60,
            interval=0.5,
            description="/next run to settle and check off the PLAN.md slice",
        )
        after = plan_path.read_text(encoding="utf-8")
        if after != before.replace("- [ ]", "- [x]"):
            self.fail(f"PLAN.md changed unexpectedly across /next: {before!r} -> {after!r}")
        self.wait_text("Checked off", timeout=15, description="'Checked off' toast")
        rows = self.query(
            "select count(*) from runs where session_id = ? and status = 'completed'",
            (self.session_id,),
        )[0][0]
        if rows < 2:
            self.fail(f"expected >= 2 completed runs after /next, found {rows}")
        self.screenshot("12-next-checked.png")
        self.log("/next: PLAN.md slice checked off through the packaged automation sidecar")

    # ---------------------------------------------------------------- runner

    def run(self) -> None:
        try:
            self.preflight()
            self.prepare_workdir()
            self.start_fake_llm()
            self.launch_tauri()
            self.step_set_provider()
            self.step_open_folder()
            self.step_send_prompt()
            self.step_enable_shell()
            self.step_approval()
            self.step_next_slice()
            self.step_restart()
            self.log(
                "step 9/9: PASS — packaged E2E checklist (chat, approval, revert, /next, restart) verified"
            )
        except Exception:
            try:
                self.screenshot("failure.png")
                # Diagnostic: the rail's Notifications landmark keeps the last
                # toast (e.g. "Could not finish: …"), and the full named-node
                # tree shows what the feed actually rendered.
                try:
                    root = self.app_root()
                    if root is not None:
                        lines = []
                        for node in self._walk(root):
                            try:
                                name = node.get_name() or ""
                                role = node.get_role_name()
                            except Exception:  # noqa: BLE001
                                continue
                            if name:
                                lines.append(f"{role} | {name[:90]}")
                        (self.workdir / "failure-tree.log").write_text(
                            "\n".join(lines), encoding="utf-8"
                        )
                        self.log("failure tree dumped to failure-tree.log")
                except Exception:  # noqa: BLE001 - best-effort diagnostic
                    pass
            except Exception:  # noqa: BLE001 - best-effort diagnostic
                pass
            raise
        finally:
            self.cleanup()


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="P6.5 packaged E2E smoke: installed app over AT-SPI (approval, /next, revert, restart)",
    )
    parser.add_argument("--package", help="Path to the .pkg.tar.zst or .deb to install/extract")
    parser.add_argument("--workdir", help="Scratch dir for the fresh profile and fixture repo")
    parser.add_argument("--shots", help="Directory for screenshots (default <workdir>/shots)")
    parser.add_argument("--llm-port", type=int, default=0, help="Port for the fake LLM (default: free)")
    parser.add_argument("--key", default=p1.API_KEY, help="API key saved for the fake provider")
    parser.add_argument(
        "--keep-workdir",
        action="store_true",
        help="Keep the workdir (profile, logs, screenshots) after the run",
    )
    return parser.parse_args(argv)


def main(argv: list[str]) -> int:
    args = parse_args(argv)
    if not args.package:
        print("[packaged-smoke] FAIL: --package is required", file=sys.stderr)
        return 1
    args.app_bin = ""  # set by preflight once the package is extracted
    args.vite_url = "http://localhost:5173"  # unused (packaged SPA is embedded)
    smoke = PackagedSmoke(args)
    try:
        smoke.run()
    except p1.SmokeFailure as exc:
        print(f"[packaged-smoke] FAIL: {exc}", file=sys.stderr)
        if args.keep_workdir:
            print(f"[packaged-smoke] logs and screenshots in {smoke.workdir}", file=sys.stderr)
        return 1
    except Exception:  # noqa: BLE001
        traceback.print_exc()
        print("[packaged-smoke] FAIL: unexpected error", file=sys.stderr)
        if args.keep_workdir:
            print(f"[packaged-smoke] logs and screenshots in {smoke.workdir}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
