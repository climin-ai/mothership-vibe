# SETUP.md — Run Mothership Vibe locally

Exact, tested steps to run the project on your machine. Commands were verified against the repo's real `package.json`, `vite.config.ts`, `vitest.config.ts` and `apps/desktop/src-tauri/tauri.conf.json`.

> **Current state of the repo:** the SPA (`apps/web`), the Tauri 2 shell (`apps/desktop`), the Go API sidecar (`apps/server-go`) and the Python automation sidecar (`apps/automation-py`, built as a PyInstaller binary and supervised by the Tauri shell since P4.5) all run today — see [PLAN.md](../PLAN.md) for what is still pending.

---

## 1. Prerequisites

| Tool | Version | Needed for | Linux (Debian/Ubuntu) | Linux (Fedora) | Linux (Arch/CachyOS) | macOS | Windows |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| **Node.js** | `>= 22` (tested `26.15.0`) | SPA + Tauri CLI | [nodejs.org](https://nodejs.org) or nvm | `sudo dnf install nodejs` | `sudo pacman -S nodejs npm` | `brew install node` | [nodejs.org](https://nodejs.org) / nvm-windows |
| **pnpm** | `12.29.0` (`packageManager` field) | Workspace installs/scripts | `corepack enable && corepack prepare pnpm@12.29.0 --activate` | same | `sudo pacman -S pnpm` | `corepack enable` | `corepack enable` (PowerShell as admin) |
| **Rust** | stable (tested `1.100.0`) + Cargo | Tauri shell | `curl --proto '=https' --tlsv1.2 -sSf https://sh.rustup.rs | sh` | same | same | `brew install rust` | [rustup.rs](https://rustup.rs) |
| **Tauri Linux deps** | WebKitGTK `4.1` (tested `2.54.5`), GTK 3 | Tauri shell | `sudo apt install libwebkit2gtk-4.1-dev libgtk-3-dev libayatana-appindicator3-dev librsvg2-dev libssl-dev pkg-config build-essential` | `sudo dnf install webkit2gtk4.1-devel gtk3-devel libappindicator-gtk3-devel librsvg2-devel openssl-devel pkgconf-pkg-config gcc` | `sudo pacman -S webkit2gtk-4.1 gtk3 libayatana-appindicator librsvg base-devel pkgconf openssl` | `xcode-select --install` | see note below |
| **git** | any recent (tested `2.56.1`) | clone + agent tools | `sudo apt install git` | `sudo dnf install git` | `sudo pacman -S git` | preinstalled / `brew install git` | [git-scm.com](https://git-scm.com) |
| **ripgrep** (`rg`) | any recent (tested `16.0.0`) | agent `search_code` tool | `sudo apt install ripgrep` | `sudo dnf install ripgrep` | `sudo pacman -S ripgrep` | `brew install ripgrep` | `winget install BurntSushi.ripgrep.MSVC` |
| **Go** | `1.27+` | Go API sidecar **(once P0.3 lands)** | [go.dev/dl](https://go.dev/dl/) | `sudo dnf install golang` | `sudo pacman -S go` | `brew install go` | [go.dev/dl](https://go.dev/dl/) |
| **Python** | `3.12+` (tested `3.14.10`) + `uv` (or `pip`) | Python automation sidecar source, tests, PyInstaller build | `sudo apt install python3 python3-venv` | `sudo dnf install python3` | `sudo pacman -S python` | `brew install python` | [python.org](https://python.org) |
| **SQLite** | embedded (`modernc.org/sqlite`) | Database | none — no server, no CLI needed | — | — | — | — |

> **Platform note:** Mothership Vibe v1 targets **Linux desktop** (Wayland and X11). The SPA (`apps/web`) runs on any OS with Node 22+. On **Windows**, use **WSL2** (Ubuntu) for the desktop shell and sidecars; the Tauri window does not build natively on Windows in v1. On **macOS**, the SPA and tests run natively; the Tauri shell is Linux-only for v1.

Verify everything at once:

```bash
node --version && pnpm --version && rustc --version && git --version && rg --version | head -1
```

---

## 2. Clone and install

```bash
git clone https://github.com/climin-ai/mothership-vibe.git
cd mothership-vibe
pnpm install
```

Expected: `Done in … using pnpm v12.29.0`. A message about **"Packages awaiting approval: @ui-sdk/core"** is harmless — `@ui-sdk/core` ships no executable install script, so nothing needs approving.

Then set up the Python automation sidecar and build its binary (Tauri's `externalBin` requires it — `cargo build` fails if it is missing):

```bash
cd apps/automation-py
uv venv .venv && uv pip install --python .venv/bin/python -e ".[dev,build]"
./build.sh
cd ../..
```

`./build.sh` runs PyInstaller (`automation-py.spec`) → `apps/automation-py/dist/vibe-automation` (~20 MB, one file) and stages it as `apps/desktop/src-tauri/binaries/vibe-automation-<rust-host-triple>`. It is a no-op when up to date (`FORCE=1 ./build.sh` rebuilds; `SKIP_STAGE=1 ./build.sh` skips the copy). `pnpm dev:desktop` and `pnpm build:desktop` run `../automation-py/build.sh` for you before launching Tauri; `cargo test`/`cargo build` run directly in `apps/desktop/src-tauri` need the staged file to exist already. With pip instead of uv: `python3 -m venv .venv && .venv/bin/pip install -e ".[dev,build]"`.

Windows (PowerShell) is the same except path separators:

```powershell
git clone https://github.com/climin-ai/mothership-vibe.git
cd mothership-vibe
pnpm install
```

---

## 3. Environment file (`.env`)

The Rust shell generates the per-launch ports and bearer tokens and injects every `VIBE_*` variable into the sidecars. **No `.env` is required for the SPA or the Tauri shell today.**

Copy the template when you want to override values (e.g., while developing the Go/Python sidecars):

```bash
cp .env.example .env
```

PowerShell: `Copy-Item .env.example .env`

`.env` is gitignored — never commit it. All variables are documented in [ARCHITECTURE.md §6.2](../ARCHITECTURE.md#62-environment-variables) and the [README env table](../README.md#environment-variables).

---

## 4. Database setup, migrations and seed

**The database is embedded SQLite** — there is no server to install, no connection string, no `db create` command.

- **Location (once the Go sidecar lands, P0.3):** `$VIBE_DATA_DIR/mothership.db` → default `~/.local/share/mothership-vibe/mothership.db`.
- **Migrations** run automatically and idempotently on Go sidecar boot (`apps/server-go/internal/db/migrations.go`, tracked in `schema_migrations`). No manual command exists.
- **Seed data** (built-in providers, default `app_settings`) is inserted idempotently by the migrations on first boot.
- **Reset the database** (safe dev wipe — deletes sessions, workspaces, settings and keys' ciphertext; re-runs migrations on next boot):

  Linux / macOS / WSL:
  ```bash
  rm -f ~/.local/share/mothership-vibe/mothership.db ~/.local/share/mothership-vibe/mothership.db-wal ~/.local/share/mothership-vibe/mothership.db-shm
  ```
  PowerShell:
  ```powershell
  Remove-Item "$env:LOCALAPPDATA\mothership-vibe\mothership.db*" -ErrorAction SilentlyContinue
  ```

Full schema, indexes and migration order: [DATABASE.md](DATABASE.md).

---

## 5. Start the dev servers

Run **two terminals** from the repo root.

**Terminal 1 — SPA dev server** (serves `apps/web` on port 5173):

```bash
DEV_HTTPS=false pnpm dev:web
```

Open **http://localhost:5173/** — Vite prints `VITE v6.4.6 ready`, `Local: http://localhost:5173/`. (Without `DEV_HTTPS=false`, the config uses `vite-plugin-mkcert` and serves **https://localhost:5173**; it may ask for `sudo` to install a local CA.)

**Terminal 2 — Tauri 2 desktop shell** (loads `devUrl: http://localhost:5173` from `apps/desktop/src-tauri/tauri.conf.json`):

```bash
pnpm dev:desktop
```

First run compiles the Rust crates (several minutes); the window title is **Mothership Vibe**. Without Terminal 1 running, the window cannot load `devUrl`. The shell then spawns and supervises **both** sidecars — the Go API (`vibe-server`) and the Python automation binary (`vibe-automation`, built by `apps/automation-py/build.sh` first) — each on its own loopback port with its own per-launch bearer token, logging `[supervisor] spawned …` and `[supervisor] automation spawned …` lines to the terminal. Settings → Security shows the automation sidecar as `reachable`.

**Other commands:**

| Command | What it does |
| :--- | :--- |
| `pnpm build:web` | Type-check + build the SPA → `apps/web/dist` |
| `pnpm preview` (in `apps/web`) | Serve the built SPA on `http://localhost:4173` |
| `pnpm build:desktop` | Build the Tauri app (bundling is disabled in `tauri.conf.json` until Phase 6) |

> Until the token bootstrap lands (P0.5) the SPA still shows the copied Mothership Code login screen, and Vite's `/api/v1` proxy points at `http://127.0.0.1:3000` (the old sibling server) — harmless during the render-only phase.

Windows PowerShell equivalents:

```powershell
$env:DEV_HTTPS="false"; pnpm dev:web
pnpm dev:desktop
```

---

## 6. Run tests and checks

From the repo root:

```bash
pnpm test:web        # Vitest (apps/web) — 40 files, 493 tests, all passing
pnpm typecheck       # tsc across workspace packages
pnpm lint            # ESLint
pnpm format:check    # Prettier check (pnpm format to fix)
```

Verified results: `pnpm build:web` ✓, `pnpm test:web` 40/40 files · 493/493 tests ✓, `pnpm test:shared` 38/38 ✓, `pnpm lint` ✓, `pnpm typecheck` ✓, `pnpm format:check` ✓.

**Sidecar tests:**

```bash
# Go
cd apps/server-go && go test ./...

# Python (FastAPI automation sidecar)
cd apps/automation-py && uv venv .venv && uv pip install --python .venv/bin/python -e ".[dev,build]" && .venv/bin/pytest
# or with pip: python3 -m venv .venv && . .venv/bin/activate && pip install -e ".[dev,build]" && pytest

# Rust (Tauri shell + sidecar supervisor) — needs the staged automation binary first
cd apps/automation-py && ./build.sh && cd ../desktop/src-tauri && cargo test
```

---

## 7. Common setup errors and fixes

| # | Symptom | Cause | Fix |
| :-: | :--- | :--- | :--- |
| 1 | `pnpm: command not found` or `ERR_PNPM_UNSUPPORTED_ENGINE` | pnpm missing or wrong major | `corepack enable && corepack prepare pnpm@12.29.0 --activate` (or `npm i -g pnpm@12`) |
| 2 | `The engine "node" is incompatible … Expected ">=22.0.0"` | Node older than 22 | Install Node 22+ (`node --version`) |
| 3 | `vite.config.ts(41,39): error TS2591: Cannot find name 'process'` | `@types/node` not installed / not in tsconfig `types` | Already fixed in repo (`@types/node` in `apps/web/package.json`, `"node"` in `apps/web/tsconfig.json`); run `pnpm install` |
| 4 | `Port 5173 is already in use` (Vite `strictPort`) | Old dev server still running | `ss -ltnp \| grep 5173` then `kill <pid>` (or `npx kill-port 5173`) |
| 5 | `mkcert` asks for `sudo` / certificate install fails (containers, no NSS DB) | HTTPS dev cert setup | Run with `DEV_HTTPS=false pnpm dev:web` → `http://localhost:5173` |
| 6 | Tauri window stays blank / "Could not connect to devUrl" | `pnpm dev:web` not running, or it is serving HTTPS while `devUrl` is HTTP | Start Terminal 1 with `DEV_HTTPS=false pnpm dev:web` first (matches `devUrl: http://localhost:5173`) |
| 7 | `failed to open icon …/src-tauri/icons/icon.png` (proc macro panicked) | Icon file missing | `apps/desktop/src-tauri/icons/icon.png` is committed — `git status` it and restore with `git checkout -- apps/desktop/src-tauri/icons/icon.png` |
| 8 | `pkg-config` / `glib-sys` / `webkit2gtk` build errors | Tauri Linux libraries missing | Install the Tauri deps from §1 (e.g., `sudo apt install libwebkit2gtk-4.1-dev libgtk-3-dev libayatana-appindicator3-dev librsvg2-dev`) |
| 9 | `error: linker 'cc' not found` during `cargo` build | No C compiler | `sudo apt install build-essential` (Debian) / `sudo dnf groupinstall "Development Tools"` (Fedora) / `sudo pacman -S base-devel` (Arch) |
| 10 | `eslint` reports `__global-api-script.js` inside `src-tauri/target/` | ESLint scanned Rust build output | Already ignored in `eslint.config.js` (`**/target/**`, `**/gen/**`); don't remove those entries |
| 11 | `pnpm install` says `Packages awaiting approval: @ui-sdk/core` | pnpm 12 blocks lifecycle scripts by default | Harmless — `@ui-sdk/core` has no install script; no action needed |
| 12 | `Cannot find module '@mothership/shared'` or TS errors in `apps/web` | Workspace link not installed | Run `pnpm install` from the **repo root**, not inside `apps/web` |
| 13 | WebKitGTK window blank or flickering on Wayland (GPU/compositing) | WebKitGTK compositing bug on some drivers | Launch with `WEBKIT_DISABLE_COMPOSITING_MODE=1 pnpm dev:desktop` |
| 14 | `go: command not found` (when you reach P0.3) | Go not installed | Install Go 1.27+ from [go.dev/dl](https://go.dev/dl/) or your distro package manager |
| 15 | `SQLITE_BUSY` / `database is locked` (once the Go sidecar exists) | Stale sidecar holding the DB, or leftover WAL | Kill stray `vibe-server` processes; if it persists, remove `mothership.db-wal` and `mothership.db-shm` (with the app closed) |
| 16 | `resource path binaries/vibe-automation-x86_64-unknown-linux-gnu doesn't exist` (tauri-build) | The automation sidecar binary was not staged for `externalBin` | Run `apps/automation-py/build.sh` (after creating `.venv` with the `build` extra); `pnpm dev:desktop` does this automatically |
| 17 | `build.sh` exits with `missing …/.venv/bin/python` or `PyInstaller is not installed` | Python venv not created, or created without the `build` extra | `cd apps/automation-py && uv venv .venv && uv pip install --python .venv/bin/python -e ".[dev,build]"` |
| 18 | Settings → Security shows Automation sidecar `unreachable` | The Python sidecar failed to start or crashed repeatedly | Check the terminal for `[supervisor] automation …` lines; run `apps/automation-py/dist/vibe-automation` by hand with `VIBE_AUTOMATION_TOKEN=test` to see the Python traceback; `FORCE=1 apps/automation-py/build.sh` after upgrading dependencies |

---

## 8. Project-native skill (no install needed)

The repo ships the **hey-hi-hello** skill router at `.claude/skills/hey-hi-hello/` with a vendored, self-contained CLI (Node 20+, offline, no `npx`). Agents working in this repo run it at the start of each task; you can run it too:

```bash
node .claude/skills/hey-hi-hello/dist/cli.js rank --stdin --json --top 3 --cwd . <<'HEYHIHELLO_TASK'
Implement the Go sidecar skeleton with SQLite migrations and health endpoint
HEYHIHELLO_TASK
```

`--version` prints `1.2.0`. Nothing to install — `pnpm install` is not required for the skill. See `.claude/skills/hey-hi-hello/SKILL.md` for the agent instructions.

## 9. Quick reference

```bash
# one-time
git clone https://github.com/climin-ai/mothership-vibe.git && cd mothership-vibe
pnpm install
(cd apps/automation-py && uv venv .venv && uv pip install --python .venv/bin/python -e ".[dev,build]" && ./build.sh)

# daily
DEV_HTTPS=false pnpm dev:web     # terminal 1 → http://localhost:5173
pnpm dev:desktop                 # terminal 2 → Tauri window

# checks
pnpm test:web && pnpm typecheck && pnpm lint && pnpm format:check
```
