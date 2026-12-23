# Environment Variables — Mothership Vibe

The complete environment-variable reference (mirrors `ARCHITECTURE.md` §6.2). Rules that apply to every variable:

- **Fail closed:** each sidecar parses its variables at startup (Rust `std::env`, Go `internal/config`, Python pydantic-settings); an invalid value aborts the launch with a clear message.
- **Secrets never sit in the environment:** the per-launch bearer tokens and the master key are delivered over **stdin** by the supervisor (Go bootstrap JSON line, Python token line) and are never logged. The `*_TOKEN` env names below exist only for direct-dev runs and tests.
- **Set by "Rust"** means the Tauri supervisor computes and injects it at spawn; you normally never set these by hand.

## Rust shell (Tauri supervisor)

| Variable | Default | Purpose |
| :--- | :--- | :--- |
| `VIBE_DATA_DIR` | `~/.local/share/mothership-vibe` | SQLite DB, attachments, Force state (worktrees, board, members) |
| `VIBE_CONFIG_DIR` | `~/.config/mothership-vibe` | Preferences |
| `VIBE_API_PORT` | random | Go sidecar loopback port |
| `VIBE_API_TOKEN` | random per launch | Bearer token for the Go API (env + stdin bootstrap) |
| `VIBE_AUTOMATION_PORT` | fixed random per launch | Python sidecar loopback port — allocated once, reused on supervisor restart |
| `VIBE_AUTOMATION_TOKEN` | random per launch | Bearer token for the automation sidecar — delivered over stdin (Go bootstrap `automation_token`; Python stdin line), env is the direct-dev fallback |
| `VIBE_AUTOMATION_BIN` | — | Override the automation sidecar launch (standalone binary); otherwise `apps/automation-py/dist/vibe-automation` → bundled `vibe-automation` → `.venv/bin/python -m vibe_automation` |
| `VIBE_MASTER_KEY` | keyring-created | 32-byte AES-256-GCM master key — **stdin only**, never env/argv/disk |
| `VIBE_STDIN_LIVENESS` | `1` (supervisor) | `1` = the sidecar fails closed when the stdin bootstrap is missing/malformed/timed out (token ≥ 16 chars) |
| `VIBE_FORCE_MAX_WORKERS` | `8` | Upper bound on parallel Force workers |
| `VIBE_FORCE_DEFAULT_WORKERS` | `3` | Default worker count in the composer |
| `VIBE_FORCE_WALL_CLOCK_SECONDS` | `1800` | Force run wall-clock timeout |
| `VIBE_DEFAULT_PROVIDER_URL` | `https://api.climin.ai/v1` | First-boot default provider base URL (Climin AI Gateway; seeded once, existing providers survive) |
| `VIBE_DEFAULT_MODEL` | `climin/code-fast` | First-boot default model id |
| `VIBE_KEYRING_SERVICE` | `ai.climin.mothership-vibe` | OS keyring service name for the master key |
| `VIBE_LOG_LEVEL` | `info` | `debug` \| `info` \| `warn` \| `error` |
| `VIBE_DEV` | unset | `1` = dev paths (run Go/Python from source, load the Vite dev server) |
| `VIBE_WEB_DIST` | built `apps/web/dist` | SPA assets directory (dev override) |
| `VIBE_DEV_ORIGINS` | unset | `1` = CORS also accepts the Vite dev origins (`http(s)://localhost:5173`, `http://127.0.0.1:5173`) — **debug builds only**; the debug Tauri shell and `scripts/dev-web.mjs` set it, while the release shell removes any inherited value before spawning the sidecar and release builds allow only the Tauri protocol origins (HD-5) |

## Go sidecar (`vibe-server`)

| Variable | Default | Purpose |
| :--- | :--- | :--- |
| `VIBE_API_PORT` | random (supervisor) | Loopback port to listen on |
| `VIBE_API_TOKEN` | — (stdin bootstrap) | Bearer token; required (≥ 16 chars), never logged |
| `VIBE_AUTOMATION_URL` | empty | Go → Python base URL; set by the supervisor when it spawns Go. Empty disables the `/automations/*` + plan routes (`SERVICE_UNAVAILABLE`) |
| `VIBE_AUTOMATION_TOKEN` | — (stdin bootstrap) | Bearer token for the Python sidecar |
| `VIBE_SHELL_ENABLED` | `false` | Deployment default for `run_command` (strict `true`/`false`); the Settings toggle (app_settings) overrides at runtime; reported by `GET /system` |
| `VIBE_SHELL_TIMEOUT_SECONDS` | `60` | Per-call shell timeout seed (1–600; Settings overrides) |
| `VIBE_SANDBOX_MODE` | `auto` | `auto` (bwrap+Landlock+seccomp when available), `off`, `bwrap`; `auto`/`bwrap` fail closed without bwrap; engaged layers reported by `GET /system` |
| `VIBE_GITHUB_API_BASE` | `https://api.github.com` | GitHub REST base URL for the PR shipper (tests/smoke point it at a local fake) |
| `VIBE_GITHUB_CLIENT_ID` | unset | OAuth app client id for the GitHub device login (VB-7); empty disables device login (422) and keeps the personal-access-token path usable |
| `VIBE_GITHUB_PUSH_URL` | unset | Overrides the PR push target (default: canonical `https://github.com/<owner>/<repo>.git`; `url.*.insteadOf` rewrites are refused) |

## Python sidecar (`vibe-automation`)

All prefixed `VIBE_AUTOMATION_` (pydantic-settings, validated, fail closed):

| Variable | Default | Purpose |
| :--- | :--- | :--- |
| `VIBE_AUTOMATION_HOST` | `127.0.0.1` | Bind address — **loopback only** (non-loopback refuses to start) |
| `VIBE_AUTOMATION_PORT` | `47614` | Loopback port (the supervisor passes a random one) |
| `VIBE_AUTOMATION_TOKEN` | **required** | Per-launch bearer token shared with the Go sidecar; never logged or echoed |
| `VIBE_AUTOMATION_LOG_LEVEL` | `info` | `critical` … `debug` |
| `VIBE_AUTOMATION_GO_URL` | empty | Python → Go callback base URL for workflow primitives — **loopback http(s) only**, no credentials/query/fragment; empty = `agent()`/`call_tool()` answer `503 CALLBACK_UNAVAILABLE` |
| `VIBE_AUTOMATION_GO_TOKEN` | — | Bearer token for the Go callback endpoint; required when the URL is set (and vice versa); never logged |

## Tests & smoke scripts

| Variable | Used by | Purpose |
| :--- | :--- | :--- |
| `VIBE_GITHUB_API_BASE` | `scripts/smoke/phase5_force_smoke.py` | Points the PR shipper at `scripts/smoke/fake_github.py` |
| `VIBE_GITHUB_PUSH_URL` | `phase5_force_smoke.py` | Points the push at the local bare repo (`file://…`) |
| `VIBE_API_BIN` | supervisor/tests | Sidecar binary override (stripped from the smoke's env so the packaged app wires its own sidecars) |
| `VIBE_DATA_DIR` / `VIBE_CONFIG_DIR` | every smoke | Fresh throwaway profiles |
| `DEV_HTTPS` | `pnpm dev:web` | `false` = serve Vite over http (the Tauri devUrl and the smokes require it) |
| `NO_AT_BRIDGE` | smoke scripts | `0` = keep the WebKitGTK webview on the AT-SPI bus for `agent-desktop` |
| `GDK_BACKEND` | smoke scripts | `x11` — the XWayland backend renders and accepts input on KDE Wayland |
