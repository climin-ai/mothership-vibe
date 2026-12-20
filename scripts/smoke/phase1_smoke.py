#!/usr/bin/env python3
"""Phase 1 E2E smoke for Mothership Vibe (P1.12).

Definition of Done — Phase 1 (PLAN.md): a fresh profile can add a provider
(key encrypted), open a local folder, start a Code session, send a prompt and
receive a streamed reply with at least one tool call; messages/runs/tool_calls
are persisted; restart restores the workspace and session.

What this script does, from a brand-new profile directory:

  1. creates a throwaway git repo fixture and a fresh data/config profile;
  2. starts the deterministic fake LLM (scripts/smoke/fake_llm.py) on loopback;
  3. launches the real Tauri app (`pnpm dev` in apps/desktop) with
     VIBE_DATA_DIR / VIBE_CONFIG_DIR pointing at the fresh profile and
     NO_AT_BRIDGE=0 so the WebKitGTK webview is on the AT-SPI bus;
  4. drives the UI like a user:
       Settings -> AI providers -> Connect Custom OpenAI API -> name "Smoke Local",
       API URL = the fake LLM, model "smoke-model", API key "smoke-key",
       "Set as default" -> Add provider;
       Open folder -> native "Select Folder" dialog -> <workdir>/repo;
       type "List the files in this repository." in the composer and press Enter;
  5. asserts the streamed reply + tool call in the UI and in SQLite:
       providers.api_key_encrypted is set, is not the plaintext key, and the
       plaintext key does not appear anywhere in the DB file bytes;
       messages (user + assistant tool part + assistant final text), runs
       (completed, tokens/tok-per-sec) and tool_calls (list_files, success);
       fake-llm.log shows turn=tool_call then turn=final;
  6. clicks the in-app Close window button, relaunches the app on the same
     profile and asserts the workspace, session tab, provider and conversation
     history are restored;
  7. saves screenshots and cleans up (processes + temp profile).

Requirements on the machine: Linux X11/XWayland desktop session, `pnpm`, `go`,
`git`, `xdotool`, `agent-desktop` CLI, Python 3 with PyGObject + AT-SPI
(`python3 -c 'import gi; gi.require_version("Atspi","2.0")'`). The system
keyring must be unlocked (the Tauri supervisor loads the master key from it).

Why both pyatspi and agent-desktop: `agent-desktop snapshot` prunes WebKitGTK
web content (filler ancestors have no states), so this script uses pyatspi to
locate elements (role/name/extents) and the `agent-desktop` CLI for every
input action (mouse-click, press, clipboard-set, mouse-wheel, list-windows,
screenshot). xdotool is used only for type-ahead text in the native GTK
folder dialog, which has no per-character `agent-desktop` command.

Usage:
    python3 scripts/smoke/phase1_smoke.py [--workdir DIR] [--keep-workdir]
                                          [--shots DIR] [--llm-port PORT]

Exit code 0 = every assertion passed; 1 = a step failed (see the log and
<workdir>/shots/failure.png).
"""

from __future__ import annotations

import argparse
import json
import os
import shutil
import signal
import socket
import sqlite3
import subprocess
import sys
import tempfile
import time
import traceback
import urllib.request
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[2]
SMOKE_DIR = Path(__file__).resolve().parent

APP_NAME = "mothership-vibe"
APP_WINDOW_TITLE = "Mothership Vibe"
DIALOG_TITLE = "Select Folder"

PROVIDER_NAME = "Smoke Local"
MODEL_ID = "smoke-model"
API_KEY = "smoke-key"
PROMPT = "List the files in this repository."
EXPECTED_REPLY = "I listed the workspace files. The repository contains PLAN.md and README.md."

# Offsets inside the GTK "Select Folder" dialog (bounds are read from
# `agent-desktop list-windows`, so these stay valid wherever the window lands).
DIALOG_OTHER_LOCATIONS = (75, 439)
DIALOG_COMPUTER = (242, 84)
DIALOG_OPEN = (1045, 826)

PLAN_MD = "- [ ] **Smoke task**\n"
README_MD = "# Smoke repo\n\nFixture repository for the Phase 1 E2E smoke.\n"


class SmokeFailure(RuntimeError):
    """A smoke assertion failed (message is printed as the step failure)."""


def x11_env() -> dict[str, str]:
    """Env for physical input on an X11/XWayland desktop (KDE Wayland sessions)."""
    env = dict(os.environ)
    env.pop("WAYLAND_DISPLAY", None)
    env["XDG_SESSION_TYPE"] = "x11"
    env.setdefault("DISPLAY", ":0")
    return env


def free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as sock:
        sock.bind(("127.0.0.1", 0))
        return int(sock.getsockname()[1])


def http_ok(url: str) -> bool:
    try:
        with urllib.request.urlopen(url, timeout=1.5) as response:  # noqa: S310 (loopback)
            return 200 <= response.status < 500
    except Exception:
        return False


def port_open(port: int) -> bool:
    try:
        with socket.create_connection(("127.0.0.1", port), timeout=0.3):
            return True
    except OSError:
        return False


def running_app_pids() -> list[int]:
    """PIDs of a running `mothership-vibe` dev binary (empty when none)."""
    pids: list[int] = []
    for entry in Path("/proc").iterdir():
        if not entry.name.isdigit():
            continue
        try:
            cmdline = (entry / "cmdline").read_bytes().decode("utf-8", "replace")
        except OSError:
            continue
        if "target/debug/mothership-vibe" in cmdline and "cargo" not in cmdline:
            pids.append(int(entry.name))
    return pids


class Phase1Smoke:
    def __init__(self, args: argparse.Namespace) -> None:
        self.args = args
        self.workdir = Path(args.workdir).resolve() if args.workdir else Path(
            tempfile.mkdtemp(prefix="mv-phase1-", dir="/tmp")
        )
        self.repo = self.workdir / "repo"
        self.data_dir = self.workdir / "data"
        self.config_dir = self.workdir / "config"
        self.shots = Path(args.shots).resolve() if args.shots else self.workdir / "shots"
        self.db_path = self.data_dir / "mothership.db"
        self.llm_port = args.llm_port or free_port()
        self.base_url = f"http://127.0.0.1:{self.llm_port}/v1"
        self.key = args.key
        self.vite_url = args.vite_url.rstrip("/")

        self.llm_proc: subprocess.Popen[bytes] | None = None
        self.vite_proc: subprocess.Popen[bytes] | None = None
        self.tauri_proc: subprocess.Popen[bytes] | None = None
        self.tauri_log_path = self.workdir / "tauri.log"
        self.fake_llm_log_path = self.workdir / "fake-llm.log"
        self.vite_log_path = self.workdir / "vite.log"
        self._log_files: list[object] = []

        self.Atspi = None

    # ------------------------------------------------------------------ utils

    def log(self, message: str) -> None:
        print(f"[phase1-smoke] {message}", flush=True)

    def fail(self, message: str) -> None:
        raise SmokeFailure(message)

    def wait_for(self, predicate, timeout: float, interval: float, description: str):
        deadline = time.monotonic() + timeout
        last_error: Exception | None = None
        while time.monotonic() < deadline:
            try:
                value = predicate()
            except Exception as exc:  # noqa: BLE001 - polling helper
                last_error = exc
                value = None
            if value:
                return value
            time.sleep(interval)
        suffix = f" (last error: {last_error})" if last_error else ""
        self.fail(f"timed out after {timeout:.0f}s waiting for {description}{suffix}")

    # ------------------------------------------------------------ subprocess

    def _spawn(self, cmd: list[str], cwd: Path, env: dict[str, str], log_path: Path):
        handle = open(log_path, "ab")  # noqa: SIM115 - kept open for the child's life
        self._log_files.append(handle)
        return subprocess.Popen(
            cmd,
            cwd=str(cwd),
            env=env,
            stdout=handle,
            stderr=subprocess.STDOUT,
            stdin=subprocess.DEVNULL,
            start_new_session=True,
        )

    @staticmethod
    def _stop(proc: subprocess.Popen[bytes] | None) -> None:
        if proc is None or proc.poll() is not None:
            return
        try:
            os.killpg(os.getpgid(proc.pid), signal.SIGTERM)
        except ProcessLookupError:
            return
        try:
            proc.wait(timeout=8)
        except subprocess.TimeoutExpired:
            try:
                os.killpg(os.getpgid(proc.pid), signal.SIGKILL)
            except ProcessLookupError:
                pass

    def ad(self, *args: str, timeout: float = 30) -> str:
        """Run the `agent-desktop` CLI with X11 input env; raise on failure."""
        result = subprocess.run(
            ["agent-desktop", *args],
            capture_output=True,
            text=True,
            env=x11_env(),
            timeout=timeout,
            check=False,
        )
        if result.returncode != 0:
            self.fail(f"agent-desktop {' '.join(args)} failed: {result.stdout}{result.stderr}")
        return result.stdout

    def ad_plain(self, *args: str, timeout: float = 30) -> str:
        """Run the `agent-desktop` CLI with the untouched session env (screenshots, windows)."""
        result = subprocess.run(
            ["agent-desktop", *args],
            capture_output=True,
            text=True,
            timeout=timeout,
            check=False,
        )
        if result.returncode != 0:
            self.fail(f"agent-desktop {' '.join(args)} failed: {result.stdout}{result.stderr}")
        return result.stdout

    def xdo(self, *args: str, timeout: float = 20) -> None:
        result = subprocess.run(
            ["xdotool", *args],
            capture_output=True,
            text=True,
            env=x11_env(),
            timeout=timeout,
            check=False,
        )
        if result.returncode != 0:
            self.fail(f"xdotool {' '.join(args)} failed: {result.stdout}{result.stderr}")

    def screenshot(self, name: str) -> None:
        path = self.shots / name
        self.ad_plain("screenshot", str(path), timeout=30)
        self.log(f"screenshot -> {path}")

    def windows(self) -> list[dict]:
        payload = json.loads(self.ad_plain("list-windows"))
        return list(payload.get("data") or [])

    def window_bounds(self, title: str) -> dict | None:
        for window in self.windows():
            if window.get("title") == title and window.get("visible"):
                bounds = window.get("bounds") or {}
                return {
                    "x": int(bounds.get("x", 0)),
                    "y": int(bounds.get("y", 0)),
                    "width": int(bounds.get("width", 0)),
                    "height": int(bounds.get("height", 0)),
                }
        return None

    # ------------------------------------------------------------ AT-SPI tree

    def app_root(self):
        if self.Atspi is None:
            import gi  # noqa: PLC0415

            gi.require_version("Atspi", "2.0")
            from gi.repository import Atspi  # noqa: PLC0415

            self.Atspi = Atspi
        desktop = self.Atspi.get_desktop(0)
        for index in range(desktop.get_child_count()):
            child = desktop.get_child_at_index(index)
            if child is not None and child.get_name() == APP_NAME:
                return child
        return None

    def _walk(self, node):
        yield node
        try:
            count = node.get_child_count()
        except Exception:  # noqa: BLE001 - transient AT-SPI errors
            return
        for index in range(count):
            try:
                child = node.get_child_at_index(index)
            except Exception:  # noqa: BLE001
                child = None
            if child is not None:
                yield from self._walk(child)

    def find(self, role: str | None = None, name: str | None = None, contains: str | None = None):
        root = self.app_root()
        if root is None:
            return []
        matches = []
        for node in self._walk(root):
            try:
                node_role = node.get_role_name()
                node_name = node.get_name() or ""
            except Exception:  # noqa: BLE001
                continue
            if role is not None and node_role != role:
                continue
            if name is not None and node_name != name:
                continue
            if contains is not None and contains.lower() not in node_name.lower():
                continue
            matches.append(node)
        return matches

    def wait_find(
        self,
        role: str | None = None,
        name: str | None = None,
        contains: str | None = None,
        timeout: float = 30,
        description: str | None = None,
    ):
        def probe():
            found = self.find(role=role, name=name, contains=contains)
            return found[0] if found else None

        return self.wait_for(
            probe,
            timeout=timeout,
            interval=0.25,
            description=description or f"{role or 'element'} {name or contains!r}",
        )

    def wait_gone(
        self,
        role: str | None = None,
        name: str | None = None,
        contains: str | None = None,
        timeout: float = 20,
        description: str | None = None,
    ) -> None:
        self.wait_for(
            lambda: not self.find(role=role, name=name, contains=contains),
            timeout=timeout,
            interval=0.25,
            description=description or f"disappearance of {role or 'element'} {name or contains!r}",
        )

    def extents(self, node) -> tuple[int, int, int, int]:
        box = node.get_extents(self.Atspi.CoordType.SCREEN)
        return int(box.x), int(box.y), int(box.width), int(box.height)

    def text_of(self, node) -> str:
        try:
            count = self.Atspi.Text.get_character_count(node)
            return self.Atspi.Text.get_text(node, 0, count) or ""
        except Exception:  # noqa: BLE001
            return ""

    def conversation_text(self) -> str:
        # WebKitGTK exposes the Text interface on leaf text nodes, not on the
        # section container, so aggregate every node's text and name under the
        # app (phase 5's has_text approach).
        root = self.app_root()
        if root is None:
            return ""
        chunks: list[str] = []
        for node in self._walk(root):
            try:
                name = node.get_name() or ""
            except Exception:  # noqa: BLE001 - transient AT-SPI errors
                continue
            if name:
                chunks.append(name)
            text = self.text_of(node)
            if text:
                chunks.append(text)
        return "\n".join(chunks)

    # ------------------------------------------------------------ UI actions

    def keep_on_top(self) -> None:
        """Raise + keepAbove the app window via KWin (best effort).

        The smoke drives physical input (paste, Return); if another window —
        the user's, or another app that re-raises itself — sits on top, the
        input goes to the wrong window. KDE Wayland buries X11 active-state,
        so pin the window for the run.
        """
        try:
            script_path = Path("/tmp/mv-smoke-keep-on-top.js")
            script_path.write_text(
                "workspace.windowList().forEach(w => {"
                "var c = w.resourceClass.toString().toLowerCase();"
                "if (c.indexOf('mothership') >= 0) {"
                "w.minimized = false; w.keepAbove = true; workspace.activeWindow = w; } });",
                encoding="utf-8",
            )
            listed = subprocess.run(
                ["qdbus6", "org.kde.KWin", "/Scripting", "org.kde.kwin.Scripting", "loadScript", str(script_path), "mv-smoke-keep"],
                capture_output=True, text=True, timeout=10, check=False,
            )
            script_id = listed.stdout.strip()
            subprocess.run(
                ["qdbus6", "org.kde.KWin", f"/Scripting/Script{script_id}", "org.kde.kwin.Script", "run"],
                capture_output=True, text=True, timeout=10, check=False,
            )
            subprocess.run(
                ["qdbus6", "org.kde.KWin", "/Scripting", "org.kde.kwin.Scripting", "unloadScript", "mv-smoke-keep"],
                capture_output=True, text=True, timeout=10, check=False,
            )
        except Exception as exc:  # noqa: BLE001 - best-effort window management
            self.log(f"keep_on_top skipped: {exc}")

    def release_on_top(self) -> None:
        try:
            script_path = Path("/tmp/mv-smoke-release-on-top.js")
            script_path.write_text(
                "workspace.windowList().forEach(w => {"
                "var c = w.resourceClass.toString().toLowerCase();"
                "if (c.indexOf('mothership') >= 0) { w.keepAbove = false; } });",
                encoding="utf-8",
            )
            listed = subprocess.run(
                ["qdbus6", "org.kde.KWin", "/Scripting", "org.kde.kwin.Scripting", "loadScript", str(script_path), "mv-smoke-release"],
                capture_output=True, text=True, timeout=10, check=False,
            )
            script_id = listed.stdout.strip()
            subprocess.run(
                ["qdbus6", "org.kde.KWin", f"/Scripting/Script{script_id}", "org.kde.kwin.Script", "run"],
                capture_output=True, text=True, timeout=10, check=False,
            )
            subprocess.run(
                ["qdbus6", "org.kde.KWin", "/Scripting", "org.kde.kwin.Scripting", "unloadScript", "mv-smoke-release"],
                capture_output=True, text=True, timeout=10, check=False,
            )
        except Exception:  # noqa: BLE001 - best effort
            pass

    def click_xy(self, x: int, y: int, count: int = 1) -> None:
        self.ad(
            "mouse-click",
            "--headed",
            "--xy",
            f"{x},{y}",
            "--count",
            str(count),
        )

    def click(self, node, dx: float = 0.5, dy: float = 0.5) -> None:
        # Prefer the AT-SPI press action: it lands regardless of window
        # stacking, and never clicks through to another app's window.
        try:
            action = node.get_action()
            for index in range(action.get_n_actions()):
                if action.get_action_name(index) in ("press", "click"):
                    if action.do_action(index):
                        time.sleep(0.15)
                        return
        except Exception:  # noqa: BLE001 - fall back to physical input
            pass
        x, y, w, h = self.extents(node)
        self.click_xy(int(x + w * dx), int(y + h * dy))
        time.sleep(0.15)

    def press(self, key: str) -> None:
        self.ad("press", "--headed", "--app", APP_NAME, key)
        time.sleep(0.1)

    def paste(self, text: str) -> None:
        self.ad("clipboard-set", text)
        self.press("ctrl+v")
        time.sleep(0.15)

    def fill(self, node, text: str) -> None:
        self.keep_on_top()
        self.click(node)
        self.press("ctrl+a")
        self.paste(text)

    def wheel(self, dy: int, x: int, y: int) -> None:
        self.ad(
            "mouse-wheel",
            "--headed",
            "--x",
            str(x),
            "--y",
            str(y),
            "--dy",
            str(dy),
        )
        time.sleep(0.25)

    # ------------------------------------------------------------------- DB

    def query(self, sql: str, params: tuple = ()) -> list[tuple]:
        connection = sqlite3.connect(f"file:{self.db_path}?mode=ro", uri=True, timeout=5)
        try:
            return list(connection.execute(sql, params).fetchall())
        finally:
            connection.close()

    def db_ready(self) -> bool:
        if not self.db_path.exists():
            return False
        try:
            tables = {row[0] for row in self.query("select name from sqlite_master where type='table'")}
        except sqlite3.Error:
            return False
        return {"providers", "workspaces", "sessions", "messages", "runs", "tool_calls"} <= tables

    # ---------------------------------------------------------------- setup

    def prepare_workdir(self) -> None:
        self.workdir.mkdir(parents=True, exist_ok=True)
        self.shots.mkdir(parents=True, exist_ok=True)
        self.data_dir.mkdir(parents=True, exist_ok=True)
        self.config_dir.mkdir(parents=True, exist_ok=True)

        if self.repo.exists():
            shutil.rmtree(self.repo)
        self.repo.mkdir()
        (self.repo / "PLAN.md").write_text(PLAN_MD, encoding="utf-8")
        (self.repo / "README.md").write_text(README_MD, encoding="utf-8")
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
            ["git", "init", "-b", "main"],
            ["git", "add", "-A"],
            ["git", "commit", "-m", "smoke fixture"],
        ):
            result = subprocess.run(
                cmd, cwd=str(self.repo), env=git_env, capture_output=True, text=True, check=False
            )
            if result.returncode != 0:
                self.fail(f"{' '.join(cmd)} failed in fixture repo: {result.stdout}{result.stderr}")
        self.log(f"workdir {self.workdir} (fixture repo {self.repo})")

    def preflight(self) -> None:
        for binary in ("agent-desktop", "xdotool", "pnpm", "go", "git"):
            if shutil.which(binary) is None:
                self.fail(f"required binary not on PATH: {binary}")
        if self.args.app_bin and not Path(self.args.app_bin).is_file():
            self.fail(f"--app-bin binary not found: {self.args.app_bin}")
        try:
            import gi  # noqa: PLC0415

            gi.require_version("Atspi", "2.0")
            from gi.repository import Atspi  # noqa: F401,PLC0415
        except Exception as exc:  # noqa: BLE001
            self.fail(f"PyGObject AT-SPI bindings unavailable: {exc}")
        if not os.environ.get("DISPLAY"):
            os.environ["DISPLAY"] = ":0"
        leftovers = running_app_pids()
        if leftovers:
            self.fail(
                "a Mothership Vibe dev instance is already running "
                f"(pid {leftovers}); close it before running the smoke"
            )
        self.log("preflight ok")

    def build_sidecar(self) -> None:
        if self.args.app_bin:
            self.log("packaged launch (--app-bin): the package carries its own sidecar, skip go build")
            return
        log_path = self.workdir / "go-build.log"
        result = subprocess.run(
            ["go", "build", "-o", "bin/vibe-server", "./cmd/vibe-server"],
            cwd=str(REPO_ROOT / "apps" / "server-go"),
            capture_output=True,
            text=True,
            check=False,
        )
        log_path.write_text(result.stdout + result.stderr, encoding="utf-8")
        if result.returncode != 0:
            self.fail(f"go build failed (see {log_path}): {result.stderr.strip()}")
        self.log("built Go sidecar apps/server-go/bin/vibe-server")

    def start_fake_llm(self) -> None:
        self.fake_llm_log_path.write_text("", encoding="utf-8")
        self.llm_proc = self._spawn(
            [
                sys.executable,
                "-I",
                str(SMOKE_DIR / "fake_llm.py"),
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
            lambda: port_open(self.llm_port) and self.llm_proc.poll() is None,
            timeout=10,
            interval=0.15,
            description=f"fake LLM on 127.0.0.1:{self.llm_port}",
        )
        self.log(f"fake LLM listening on {self.base_url}")

    def ensure_vite(self) -> None:
        if self.args.app_bin:
            self.log("packaged launch (--app-bin): embedded SPA, no vite needed")
            return
        if http_ok(self.vite_url):
            self.log(f"reusing vite dev server at {self.vite_url}")
            return
        self.vite_log_path.write_text("", encoding="utf-8")
        env = dict(os.environ)
        env["DEV_HTTPS"] = "false"
        self.vite_proc = self._spawn(
            ["pnpm", "dev:web"], cwd=REPO_ROOT, env=env, log_path=self.vite_log_path
        )
        try:
            self.wait_for(
                lambda: http_ok(self.vite_url) and self.vite_proc.poll() is None,
                timeout=45,
                interval=0.4,
                description=f"vite dev server at {self.vite_url}",
            )
        except SmokeFailure:
            tail = self.vite_log_path.read_text(encoding="utf-8", errors="replace")[-1500:]
            self.fail(f"vite did not start at {self.vite_url}; log tail:\n{tail}")
        self.log(f"started vite dev server at {self.vite_url}")

    def force_first_paint(self) -> None:
        """Nudge the window geometry so the webview paints its first frame.

        On KDE Wayland a fully-occluded XWayland window can sit on an empty
        buffer until a geometry event forces an expose; every AT-SPI node is
        already visible in the tree while the screen still shows the window
        behind it. A small move + resize (and back) forces the repaint.
        """
        try:
            found = subprocess.run(
                ["xdotool", "search", "--class", "Mothership"],
                env=x11_env(),
                capture_output=True,
                text=True,
                timeout=10,
                check=False,
            )
            wids = [int(x) for x in found.stdout.split()]
            wid = wids[0] if wids else None
            for candidate in wids:
                named = subprocess.run(
                    ["xdotool", "getwindowname", str(candidate)],
                    env=x11_env(),
                    capture_output=True,
                    text=True,
                    timeout=5,
                    check=False,
                )
                if named.stdout.strip() == APP_WINDOW_TITLE:
                    wid = candidate
                    break
            if wid is None:
                self.log("geometry nudge skipped: no window")
                return
            self.xdo("windowactivate", "--sync", str(wid))
            self.xdo("windowmove", str(wid), "301", "93")
            self.xdo("windowsize", str(wid), "1439", "899")
            time.sleep(0.4)
            self.xdo("windowmove", str(wid), "297", "91")
            self.xdo("windowsize", str(wid), "1440", "900")
            self.log(f"forced first paint on window {wid} (geometry nudge)")
        except SmokeFailure:
            raise
        except Exception as exc:  # noqa: BLE001 - best-effort nudge
            self.log(f"geometry nudge skipped: {exc}")

    def launch_tauri(self) -> None:
        self.tauri_log_path.write_text("", encoding="utf-8")
        env = dict(os.environ)
        env.update(
            {
                "NO_AT_BRIDGE": "0",
                "VIBE_DATA_DIR": str(self.data_dir),
                "VIBE_CONFIG_DIR": str(self.config_dir),
                "GDK_BACKEND": "x11",
                # WEBKIT_DISABLE_COMPOSITING_MODE=1 (used in earlier phases)
                # now leaves the webview painting stale/empty buffers on this
                # XWayland stack — the window renders correctly without it.
            }
        )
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
        self.wait_for(
            lambda: self.db_ready() and self.find(role="button", contains="Settings"),
            timeout=45,
            interval=0.3,
            description="app shell (rail + SQLite)",
        )
        self.force_first_paint()
        self.keep_on_top()
        self.log("Tauri app launched on a fresh profile")

    # ---------------------------------------------------------------- steps

    def step_set_provider(self) -> None:
        self.log("step 1/5: add a custom provider with an encrypted key")
        self.click(self.wait_find(role="button", name="Settings"))
        self.click(self.wait_find(role="button", name="AI providers"))
        self.click(self.wait_find(role="button", name="Connect Custom OpenAI API"))
        self.wait_find(role="entry", name="API URL")

        window = self.window_bounds(APP_WINDOW_TITLE)
        if window is None:
            self.fail("Mothership Vibe window not found in list-windows")
        mid_x = window["x"] + window["width"] // 2
        mid_y = window["y"] + window["height"] // 2
        for _ in range(40):
            buttons = self.find(role="button", name="Add provider")
            if buttons:
                _, y, _, h = self.extents(buttons[0])
                if y >= window["y"] + 30 and y + h <= window["y"] + window["height"] - 8:
                    break
            self.wheel(-6, mid_x, mid_y)
        else:
            self.fail("could not scroll the Add provider form into view")

        self.fill(self.find(role="entry", name="Name")[0], PROVIDER_NAME)
        self.fill(self.find(role="entry", name="API URL")[0], self.base_url)
        self.fill(self.find(role="entry", name="Default model")[0], MODEL_ID)
        self.fill(self.find(role="password text", name="API key (optional)")[0], self.key)

        checkbox = self.find(role="check box", name="Set as default")[0]
        if not checkbox.get_state_set().contains(self.Atspi.StateType.CHECKED):
            x, y, _, h = self.extents(checkbox)
            self.click_xy(x + 8, y + h // 2)
            time.sleep(0.25)
        if not checkbox.get_state_set().contains(self.Atspi.StateType.CHECKED):
            self.fail("'Set as default' checkbox did not become checked")
        self.screenshot("01-provider-form.png")

        self.click(self.find(role="button", name="Add provider")[0])

        def provider_row():
            rows = self.query(
                "select id, name, base_url, default_model, is_default, api_key_encrypted "
                "from providers where name = ? and deleted_at is null",
                (PROVIDER_NAME,),
            )
            return rows[0] if rows else None

        row = self.wait_for(provider_row, timeout=15, interval=0.25, description="provider row")
        provider_id, _, base_url, default_model, is_default, encrypted = row
        if base_url != self.base_url:
            self.fail(f"provider base_url {base_url!r} != {self.base_url!r}")
        if default_model != MODEL_ID:
            self.fail(f"provider default_model {default_model!r} != {MODEL_ID!r}")
        if is_default != 1:
            self.fail("new provider is not the default (is_default != 1)")
        if not encrypted:
            self.fail("provider api_key_encrypted is empty")
        if self.key in encrypted:
            self.fail("api_key_encrypted contains the plaintext key")
        raw_db = self.db_path.read_bytes()
        if self.key.encode("utf-8") in raw_db:
            self.fail("plaintext API key found in the SQLite file bytes")
        others = self.query(
            "select count(*) from providers where is_default = 1 and id != ? and deleted_at is null",
            (provider_id,),
        )[0][0]
        if others != 0:
            self.fail("more than one provider is marked default")
        self.log(
            f"provider {provider_id} stored: is_default=1, key encrypted "
            f"({len(encrypted)} chars), plaintext absent from DB bytes"
        )

        self.wait_find(role="button", contains="Close settings")
        self.click(self.find(role="button", contains="Close settings")[0])
        self.wait_gone(role="button", contains="Close settings", description="Settings closed")
        # The redesign moved the provider readout into the composer's model
        # chip (`Provider and model: <provider>, <model>, reasoning effort
        # …`), which renders once a session is open — asserted in
        # step_open_folder; the default itself is asserted in the DB above.
        self.screenshot("02-provider-active.png")
        self.log("provider stored and set as default")

    def step_open_folder(self) -> None:
        self.log("step 2/5: open the fixture folder via the native picker")
        self.click(self.wait_find(role="button", name="Open folder"))
        dialog = self.wait_for(
            lambda: self.window_bounds(DIALOG_TITLE),
            timeout=15,
            interval=0.3,
            description="native 'Select Folder' dialog",
        )
        dx, dy = dialog["x"], dialog["y"]
        time.sleep(0.6)
        self.click_xy(dx + DIALOG_OTHER_LOCATIONS[0], dy + DIALOG_OTHER_LOCATIONS[1])
        time.sleep(1.0)
        self.click_xy(dx + DIALOG_COMPUTER[0], dy + DIALOG_COMPUTER[1], count=2)
        time.sleep(1.2)
        for part in [segment for segment in self.repo.parts if segment != "/"]:
            self.xdo("type", "--delay", "50", part)
            time.sleep(0.5)
            self.xdo("key", "Return")
            time.sleep(0.9)
        self.click_xy(dx + DIALOG_OPEN[0], dy + DIALOG_OPEN[1])
        self.wait_for(
            lambda: self.window_bounds(DIALOG_TITLE) is None,
            timeout=10,
            interval=0.25,
            description="folder dialog to close",
        )

        workspace = self.wait_for(
            lambda: (
                self.query(
                    "select id, name, is_git_repo from workspaces where local_path = ?",
                    (str(self.repo),),
                )
                or [None]
            )[0],
            timeout=15,
            interval=0.25,
            description="workspace row for the fixture repo",
        )
        workspace_id, workspace_name, is_git_repo = workspace
        if is_git_repo != 1:
            self.fail("workspace is_git_repo != 1 for the git fixture")
        session = self.wait_for(
            lambda: (
                self.query(
                    "select id from sessions where workspace_id = ? and kind = 'code' "
                    "and deleted_at is null order by created_at desc limit 1",
                    (workspace_id,),
                )
                or [None]
            )[0],
            timeout=15,
            interval=0.25,
            description="Code session for the workspace",
        )
        self.session_id = session[0]
        self.workspace_id = workspace_id

        self.wait_find(role="button", contains=workspace_name, timeout=15, description="rail workspace")
        self.wait_find(role="button", name="New session", timeout=15, description="New session button")
        self.wait_find(
            role="button",
            contains=f"Provider and model: {PROVIDER_NAME}, {MODEL_ID}",
            timeout=30,
            description="composer model chip showing the new default provider",
        )
        self.screenshot("03-folder-open.png")
        self.log(f"workspace {workspace_id} ({workspace_name}) and session {self.session_id} open")

    def step_send_prompt(self) -> None:
        self.log("step 3/5: send a prompt and expect a streamed reply + tool call")
        entry = self.wait_find(role="entry", name="Prompt the agent", timeout=15)
        self.fill(entry, PROMPT)
        self.press("Return")

        def llm_log() -> str:
            return self.fake_llm_log_path.read_text(encoding="utf-8", errors="replace")

        self.wait_for(
            lambda: "chat turn=tool_call model=" in llm_log() and "chat turn=final model=" in llm_log(),
            timeout=30,
            interval=0.3,
            description="fake LLM to serve both the tool-call and final turns",
        )
        log_text = llm_log()
        if "chat turn=tool_call model=smoke-model" not in log_text:
            self.fail("fake LLM did not receive the tool-call turn with model=smoke-model")
        if "chat turn=final model=smoke-model" not in log_text:
            self.fail("fake LLM did not receive the final turn with model=smoke-model")

        def settled_run():
            rows = self.query(
                "select id, status, input_tokens, output_tokens, tokens_per_sec "
                "from runs where session_id = ? order by created_at desc limit 1",
                (self.session_id,),
            )
            if not rows or rows[0][1] == "running":
                return None
            return rows[0]

        run = self.wait_for(settled_run, timeout=20, interval=0.25, description="settled run row")
        run_id, status, input_tokens, output_tokens, tokens_per_sec = run
        if status != "completed":
            self.fail(f"run status {status!r} != 'completed'")
        if input_tokens <= 0 or output_tokens <= 0:
            self.fail(f"run tokens not recorded (in={input_tokens}, out={output_tokens})")
        if tokens_per_sec <= 0:
            self.fail("run tokens_per_sec not recorded")

        messages = self.query(
            "select role, content, parts_json from messages where session_id = ? order by created_at, rowid",
            (self.session_id,),
        )
        user_messages = [row for row in messages if row[0] == "user"]
        if not user_messages or user_messages[0][1] != PROMPT:
            self.fail(f"user message not persisted as expected: {user_messages!r}")
        tool_parts = [
            row for row in messages if row[0] == "assistant" and row[2] and '"tool-list_files"' in row[2]
        ]
        if not tool_parts or '"output-available"' not in tool_parts[0][2]:
            self.fail("assistant tool-call part (tool-list_files, output-available) not persisted")
        final_messages = [
            row for row in messages if row[0] == "assistant" and EXPECTED_REPLY in row[1]
        ]
        if not final_messages:
            self.fail(f"assistant final reply not persisted; contents: {[r[1] for r in messages]}")

        tool_calls = self.query(
            "select tool_name, status, args_json, output_preview from tool_calls where run_id = ?",
            (run_id,),
        )
        if not tool_calls:
            self.fail("no tool_calls row persisted for the run")
        tool_name, tool_status, args_json, output_preview = tool_calls[0]
        if tool_name != "list_files" or tool_status != "success":
            self.fail(f"unexpected tool call row: {tool_calls[0]!r}")
        if '"path":"."' not in args_json:
            self.fail(f"unexpected list_files args: {args_json}")
        if "PLAN.md" not in (output_preview or "") or "README.md" not in (output_preview or ""):
            self.fail(f"list_files output preview missing fixture files: {output_preview!r}")

        self.wait_for(
            lambda: "List files" in self.conversation_text()
            and "PLAN.md and README.md." in self.conversation_text(),
            timeout=20,
            interval=0.3,
            description="streamed reply and List files tool card in the conversation",
        )
        self.screenshot("04-streamed-reply.png")
        self.log(
            f"run {run_id} completed (in={input_tokens}, out={output_tokens}, "
            f"{tokens_per_sec:.1f} tok/s), tool_calls list_files=success, messages persisted"
        )

    def step_restart(self) -> None:
        self.log("step 4/5: close the app and relaunch on the same profile")
        counts_before = self._row_counts()
        self.click(self.wait_find(role="button", name="Close window"))
        self.wait_for(
            lambda: not running_app_pids() and self.app_root() is None,
            timeout=20,
            interval=0.3,
            description="app process to exit after Close window",
        )
        self._stop(self.tauri_proc)
        self.tauri_proc = None
        time.sleep(0.5)

        self.launch_tauri()
        self.wait_find(role="button", contains="repo", timeout=25, description="restored workspace in rail")
        # The shell keeps sessions in the rail (no session tab strip); the
        # composer's provider chip appears once the session canvas is open.
        # If the relaunch lands on the workspace overview, reopen the session
        # from the rail row.
        try:
            self.wait_find(
                role="button",
                contains=f"Provider and model: {PROVIDER_NAME}, {MODEL_ID}",
                timeout=10,
                description="composer chip (session canvas open)",
            )
        except SmokeFailure:
            self.log("session canvas not restored — reopening the session from the rail")
            self.click(self.wait_find(role="button", contains="New session", timeout=15))
        self.wait_find(
            role="button",
            contains=f"Provider and model: {PROVIDER_NAME}, {MODEL_ID}",
            timeout=25,
            description="restored default provider",
        )
        self.wait_for(
            lambda: PROMPT in self.conversation_text()
            and "PLAN.md and README.md." in self.conversation_text()
            and "List files" in self.conversation_text(),
            timeout=25,
            interval=0.3,
            description="restored conversation history (prompt, tool card, reply)",
        )
        counts_after = self._row_counts()
        if counts_after != counts_before:
            self.fail(f"DB row counts changed across restart: {counts_before} -> {counts_after}")
        if not (self.workspace_id and self.session_id):
            self.fail("workspace/session ids missing")
        self.screenshot("05-after-restart.png")
        self.log("workspace, session tab, provider and conversation restored after restart")

    def _row_counts(self) -> dict[str, int]:
        return {
            table: self.query(f"select count(*) from {table}")[0][0]  # noqa: S608 - fixed names
            for table in ("providers", "workspaces", "sessions", "messages", "runs", "tool_calls")
        }

    # ---------------------------------------------------------------- runner

    def run(self) -> None:
        try:
            self.preflight()
            self.prepare_workdir()
            self.build_sidecar()
            self.start_fake_llm()
            self.ensure_vite()
            self.launch_tauri()
            self.step_set_provider()
            self.step_open_folder()
            self.step_send_prompt()
            self.step_restart()
            self.log("step 5/5: PASS — Phase 1 Definition of Done verified")
        except Exception:
            try:
                self.screenshot("failure.png")
            except Exception:  # noqa: BLE001 - best-effort diagnostic
                pass
            raise
        finally:
            self.cleanup()

    def cleanup(self) -> None:
        self.release_on_top()
        self._stop(self.tauri_proc)
        self._stop(self.vite_proc)
        self._stop(self.llm_proc)
        for handle in self._log_files:
            try:
                handle.close()  # type: ignore[attr-defined]
            except Exception:  # noqa: BLE001
                pass
        if not self.args.keep_workdir:
            shutil.rmtree(self.workdir, ignore_errors=True)
        else:
            self.log(f"kept workdir {self.workdir}")


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="Phase 1 E2E smoke: provider key -> open folder -> prompt -> streamed reply + tool call -> restart",
    )
    parser.add_argument("--workdir", help="Scratch dir for the fresh profile and fixture repo")
    parser.add_argument("--shots", help="Directory for screenshots (default <workdir>/shots)")
    parser.add_argument("--llm-port", type=int, default=0, help="Port for the fake LLM (default: free)")
    parser.add_argument("--key", default=API_KEY, help="API key saved for the fake provider")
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
    smoke = Phase1Smoke(args)
    try:
        smoke.run()
    except SmokeFailure as exc:
        print(f"[phase1-smoke] FAIL: {exc}", file=sys.stderr)
        if args.keep_workdir:
            print(f"[phase1-smoke] logs and screenshots in {smoke.workdir}", file=sys.stderr)
        return 1
    except Exception:  # noqa: BLE001
        traceback.print_exc()
        print("[phase1-smoke] FAIL: unexpected error", file=sys.stderr)
        if args.keep_workdir:
            print(f"[phase1-smoke] logs and screenshots in {smoke.workdir}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
