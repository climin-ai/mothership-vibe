<div align="center">
  <a id="top"></a>
  <p>
    <img src="apps/web/public/mothership-logo.png" alt="Mothership Vibe official logo" width="140" height="140" />
  </p>

  <h1>Mothership Vibe</h1>

  <h3>Linux desktop AI coding agent with a multi-agent Force</h3>

  <p>
    Open any local folder as a workspace, run a 7-tool agent against any OpenAI-compatible API, fan out a Major + Captain + Privates Force in isolated git worktrees, review snapshot-bound diffs and ship GitHub PRs — all from a native Tauri window.
  </p>

  <p>
    <a href="PRD.md">Product Requirements</a> ·
    <a href="ARCHITECTURE.md">Architecture</a> ·
    <a href="DESIGN.md">Design System</a> ·
    <a href="languages.md">Language Split</a> ·
    <a href="cockpit.md">Cockpit</a> ·
    <a href="vibe.md">Vibe Mode</a> ·
    <a href="PLAN.md">Roadmap</a> ·
    <a href="docs/API.md">API</a> ·
    <a href="docs/DATABASE.md">Database</a>
  </p>

  <p>
    <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-10b981?style=flat-square&labelColor=17171c" alt="License: MIT" /></a>
    <img src="https://img.shields.io/badge/platform-Linux_(Wayland_%26_X11)-f97316?style=flat-square&labelColor=17171c" alt="Platform: Linux Wayland and X11" />
    <img src="https://img.shields.io/badge/stack-Rust_%C2%B7_Tauri_2_%C2%B7_Go_%C2%B7_Python_%C2%B7_React_19-6366f1?style=flat-square&labelColor=17171c" alt="Stack: Rust, Tauri 2, Go, Python, React 19" />
    <img src="https://img.shields.io/badge/status-M0_%E2%9C%93_%C2%B7_M1_%E2%9C%93_%C2%B7_M2%2B_in_progress-c8407a?style=flat-square&labelColor=120A14" alt="Status: M0 and M1 complete, M2+ in progress" />
  </p>

  <table>
    <tr>
      <td align="right"><b>Start</b></td>
      <td align="center"><a href="#what-is-mothership-vibe">What It Is</a></td>
      <td align="center"><a href="#workspace-previews">Previews</a></td>
      <td align="center"><a href="#quick-start">Quick Start</a></td>
    </tr>
    <tr>
      <td align="right"><b>Safety &amp; Features</b></td>
      <td align="center"><a href="#core-safety-principles">Safety Principles</a></td>
      <td align="center"><a href="#key-features">Key Features</a></td>
      <td align="center"><a href="#tech-stack">Tech Stack</a></td>
    </tr>
    <tr>
      <td align="right"><b>Reference</b></td>
      <td align="center"><a href="#environment-variables">Environment Variables</a></td>
      <td align="center"><a href="#folder-structure">Folder Structure</a></td>
      <td align="center"><a href="#available-scripts">Scripts</a></td>
    </tr>
    <tr>
      <td align="right"><b>Community</b></td>
      <td align="center"><a href="#frequently-asked-questions">FAQ</a></td>
      <td align="center"><a href="#contributing">Contributing</a></td>
      <td align="center"><a href="#maintainer-and-ecosystem">Maintainer</a></td>
    </tr>
  </table>
</div>

<br />

<p align="center">
  <img src=".github/assets/screenshots/hero-placeholder.svg" alt="Mothership Vibe main workspace preview placeholder" width="100%" />
  <br />
  <sub><b>Screenshot placeholder.</b> Main Agent Workspace — the Vibe Shell: floating rail panel with the Ctrl+K command palette, floating main panel with session tabs, live agent canvas, right inspector and composer dock.</sub>
</p>

---

## What is Mothership Vibe?

Terminal-only agents are powerful but opaque. Self-hosted web apps (like its sibling [Mothership Code](https://github.com/climin-ai/mother-ship-code)) clone repositories onto a VPS — but your real projects live on your Linux desktop, with your toolchain, your git credentials and your own files.

Mothership Vibe is the **desktop sibling** of Mothership Code, rebuilt as a polyglot native app for Linux. It opens **local folders** as workspaces, streams the agent's work live (tool cards, diffs, tokens/sec, context ring) into a Tauri 2 window, ships changes to GitHub PRs in one click, and can run a **multi-agent Force**: a Major (coordinator) that splits a goal, Privates (workers) that execute in parallel in isolated git worktrees over a shared board, a Captain (verifier) that reviews their branches and posts a pass/fail report, and a review step where you decide what lands.

---

## Workspace Previews

<table>
  <tr>
    <td width="50%" valign="top">
      <img src=".github/assets/screenshots/feature-1-placeholder.svg" alt="Agent execution canvas placeholder" width="100%" /><br />
      <strong>Live Agent Canvas</strong><br />
      Streaming text, reasoning, collapsible tool cards (<code>read_file</code>, <code>search_code</code>, <code>run_command</code>, …), diff cards and a <code>tok/s</code> + context-ring readout.
    </td>
    <td width="50%" valign="top">
      <img src=".github/assets/screenshots/feature-2-placeholder.svg" alt="Force panel placeholder" width="100%" /><br />
      <strong>Multi-Agent Force</strong><br />
      Major + Captain (verifier) + Privates (1–8) in isolated git worktrees sharing an append-only board, with live roster, budgets, a pass/fail captain verdict and per-private diffs.
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <img src=".github/assets/screenshots/feature-3-placeholder.svg" alt="Diff and PR placeholder" width="100%" /><br />
      <strong>Diff Review &amp; PR Shipping</strong><br />
      Snapshot-bound unified diff with lockfile collapse, per-turn <strong>Revert this turn</strong>, and one-click branch → commit → push → GitHub PR.
    </td>
    <td width="50%" valign="top">
      <img src=".github/assets/screenshots/feature-4-placeholder.svg" alt="Chat mode and Document Canvas placeholder" width="100%" /><br />
      <strong>Chat Mode &amp; Document Canvas</strong><br />
      Repo-free chat with <code>web_fetch</code> only, a docked Markdown Document Canvas (<code>PLAN.md</code>, <code>AGENTS.md</code>, …) and <code>.md</code> transcript export.
    </td>
  </tr>
</table>

---

## Core Safety Principles

| Safety Guarantee | How It Works | What It Prevents |
| :--- | :--- | :--- |
| **No Login, Loopback Only** | Go and Python sidecars bind `127.0.0.1` on random ports with per-launch bearer tokens generated by the Rust shell; every request is checked for loopback peer, exact `Host` header and timing-safe token | Remote access, DNS rebinding, other local processes hitting the API |
| **Folder Jail by Default** | All file tools resolve paths inside the opened folder (symlinks resolved); `.git/` and `.env*` writes are blocked | Path traversal and accidental edits to sensitive files |
| **Kernel Sandbox for Shell** | `run_command` is **off by default**; when enabled it runs with denylist, timeout, output caps, process-group kill, env scrubbing and optional `bwrap` + Landlock + seccomp — reporting which layer engaged | Runaway commands, secret leaks into child processes, sandbox escapes |
| **Per-Turn Snapshots** | A git tree snapshot is captured before every turn; **Revert this turn** restores the working tree + index | Losing work to an agent edit |
| **Explicit Approval & Force Apply** | Permission rules (`allow` / `ask` / `deny`), approval cards, and a Force apply step where nothing merges without your selection | Silent destructive actions and runaway multi-agent merges |
| **Secrets in the Keyring** | Master key lives in the OS keyring; provider keys and GitHub PATs are AES-256-GCM encrypted at rest and never returned by the API | Credential leaks from a copied database file |

---

## Key Features

- **Local-folder workspaces** — native folder picker opens any directory; tabs, git branch, changed-file count, `PLAN.md` queue and PR history per workspace.
- **Three modes** — **Code Mode** (workspace + 7 tools + diff/PR), **Chat Mode** (repo-free, `web_fetch` only, Document Canvas, `.md` export) and **Vibe Mode** (planned — [vibe.md](vibe.md): guided idea → plan → build → preview → ship flow for vibe coders with plain-language summaries, `ask_user` questions, automatic checkpoints and a safety review; Code and Chat defaults never change).
- **Cockpit landing dashboard** (planned — [cockpit.md](cockpit.md)) — the first screen: three big cards start Chat, Code or Vibe; three small status cards open Settings → Providers, Appearance and Usage (local usage summary from `GET /api/v1/usage/summary`).
- **7 locked tools with safety contracts** — `list_files`, `read_file`, `write_file`, `search_code`, `run_command`, `git_diff`, `web_fetch` (SSRF-guarded). (`ask_user` — [vibe.md](vibe.md) VB-11 — is planned as the eighth tool.)
- **Multi-agent Force** — Major (planner), Captain (verifier) and Privates (1–8) in isolated `git worktree`s (`vibe/force-<run>/<private-N>`), shared `board.jsonl` with `@mentions` and channels, live roster/budget panel, the captain's `verify_report` pass/fail verdict, per-private diffs, explicit "apply selected privates".
- **AI providers — Climin AI Gateway is the default** (`https://api.climin.ai/v1`, `clm_live_…` key, profiles `climin/code-fast` · `climin/code-balanced` · `climin/code-reasoning`); Fireworks Nexus and any custom OpenAI-compatible base URL/key are also supported; live `/models` fetch; reasoning effort; vision gating per model.
- **Context engineering** — static/dynamic system-prompt split for prompt caching, bounded `AGENTS.md` hierarchy with live reload, pruning of bulky tool output, `/compact` continuation summaries, SQLite FTS5 session search.
- **Python automation sidecar** — `/next` runs the first unchecked `PLAN.md` slice via workflow primitives (`agent()`, `parallel()`, `pipeline()`, `phase()`, `call_tool()`).
- **Sleek Pro desktop UI on UI SDK** — an original design system built for the desktop: Carbon (dark) and Linen (light) palettes — `#121314` canvas with `#1E2022` sidebar/chat box, `#F8F7F4` canvas with `#F2F0EB` sidebar/chat box, deep-blue primary `#0047AB`, orange companion `#E66A3B`, color-card emerald/crimson/yellow code and diff colours — subtle spotlight/mesh gradients, Instrument Sans + JetBrains Mono, [Animate UI](https://animate-ui.com/) motion, Neat Icons, SVGL brand logos, agent UI components sourced from Affect UI, motion recipes from Transitions.dev, optional Astryx / Aceternity UI components when required — all restyled to the design system, shadcn/ui wrappers over [UI SDK](https://ui-sdk.dev/) primitives, and the keyboard-first Vibe Shell (floating rail panel with badge-rich nav, main header, session tabs, agent canvas, unified inspector, composer dock, `Ctrl+K` command palette).

### How a turn flows

```mermaid
flowchart LR
    User["Prompt in Composer"] --> Go["Go API /api/v1/chat"]
    Go --> LLM["OpenAI-compatible LLM (SSE)"]
    LLM -->|text / reasoning / tool calls| Go
    Go -->|policy: mode -> ruleset -> approval| Tools["7 sandboxed tools (folder jail)"]
    Tools --> Go
    Go -->|AI SDK UI Message Stream| UI["React useChat canvas"]
    Go --> DB[("SQLite (WAL)")]
```

### How Force works

```mermaid
flowchart LR
    Goal["Force goal + private count"] --> Major["Major session (plans + consolidates)"]
    Major --> P1["Private 1 (git worktree)"]
    Major --> P2["Private 2 (git worktree)"]
    Major --> P3["Private 3 (git worktree)"]
    P1 <--> Board["board.jsonl (shared board, @mentions)"]
    P2 <--> Board
    P3 <--> Board
    P1 --> Captain["Captain (verifier, read-only): branch_diff + verify_report"]
    P2 --> Captain
    P3 --> Captain
    Captain -->|VERDICT: PASS/FAIL on the board| Board
    Captain --> Review["Per-private diffs + merged candidate"]
    Review -->|explicit Apply selected| Main["Main working tree snapshot"]
    Main --> PR["Diff -> Commit -> GitHub PR"]
```

---

## Tech Stack

| Layer | Technology | Role |
| :--- | :--- | :--- |
| **Desktop Shell** | Tauri 2 (Rust) | Native Linux window, lifecycle, dialogs, keyring, notifications, sidecar supervision |
| **API / Agent Backend** | Go 1.27 + `chi` + `modernc.org/sqlite` | Agent loop, 7 locked tools, diff/PR, Force runtime, AI SDK UI Message Stream SSE |
| **Automation** | Python 3.12+ FastAPI (PyInstaller) | `/next` PLAN.md workflows and future automations |
| **Frontend UI** | React 19 + Vite + Tailwind CSS 4 + shadcn/ui wrappers over **UI SDK** (`@ui-sdk/core`, `@ui-sdk/react`) + **Animate UI** (`@animate-ui/react` / Motion) + `@ai-sdk/react` + **Neat Icons** (`@neaticons/react`) + **SVGL** | DESIGN.md Vibe Shell — floating rail + main panels, tabs, canvas, inspector, composer dock, command palette, `useChat` streaming |
| **Database** | SQLite (pure-Go driver, WAL + FTS5) | Embedded storage: providers, workspaces, sessions, messages, runs, tool calls, Force tables |
| **Secrets** | OS keyring (`keyring` crate) + AES-256-GCM | Master key in the keyring; provider keys and PATs encrypted at rest |
| **Host Tools** | `git`, `ripgrep`, `bubblewrap` + Landlock + seccomp | Worktrees, diffs, search, kernel-level command containment |
| **Packaging** | `nfpm` (one manifest) → `.deb`, `.rpm`, `.pkg.tar.zst`; shared `zvirox/release-workflows` | Three native Linux packages per release (no AppImage/Flatpak/tarball/AUR) |

> **Project status:** Phases 0–3 are complete (Tauri shell, Go API + agent + tools + policy + diff/PR + snapshots + attachments + FTS/context tools, web Vibe Shell); Phase 4 (Python automation sidecar) is under way; Phase 7 (the Cockpit landing dashboard and Vibe Mode — [cockpit.md](cockpit.md), [vibe.md](vibe.md)) is scheduled as post-v1 slices. Remaining work is tracked as checkbox slices in [PLAN.md](PLAN.md).

---

## Quick Start

**Prerequisites:** Linux with a graphical session (Wayland or X11), Rust stable, Node.js 22+, pnpm 12, `git`, `ripgrep`, and the Tauri Linux dependencies (`libwebkit2gtk-4.1-dev`, `libgtk-3-dev`, `libayatana-appindicator3-dev`, `libssl-dev`, `pkg-config`).

1. **Clone and install dependencies**
   ```bash
   git clone https://github.com/climin-ai/mothership-vibe.git
   cd mothership-vibe
   pnpm install
   ```
2. **Build the SPA** (or run the Vite dev server with `pnpm dev:web`)
   ```bash
   pnpm build:web
   ```
3. **Launch the Tauri 2 shell** (first run compiles the Rust crates)
   ```bash
   pnpm dev:desktop
   ```
4. **Verify** the web package
   ```bash
   pnpm test:web && pnpm typecheck && pnpm lint
   ```
5. **Read the docs** before changing code — start with [AGENTS.md](AGENTS.md) and the binding [languages.md](languages.md), then [PRD.md](PRD.md) and [ARCHITECTURE.md](ARCHITECTURE.md). Unscheduled ideas live in [future-requirements.md](future-requirements.md) (a parking lot, not a roadmap).

---

## Environment Variables

All `VIBE_*` variables are **set by the Rust shell at launch** (or overridden in development). No `.env` file is required for development today.

| Name | Purpose | Example value |
| :--- | :--- | :--- |
| `VIBE_DATA_DIR` | SQLite DB, attachments, Force state (worktrees, board, members) | `~/.local/share/mothership-vibe` |
| `VIBE_CONFIG_DIR` | Preferences directory | `~/.config/mothership-vibe` |
| `VIBE_API_PORT` | Go sidecar loopback port (dev override) | `47613` |
| `VIBE_API_TOKEN` | Per-launch bearer token for the Go API (env + stdin) | `9f2c…` (random, never committed) |
| `VIBE_AUTOMATION_PORT` | Python sidecar loopback port (dev override) | `47614` |
| `VIBE_AUTOMATION_TOKEN` | Per-launch bearer token for the automation sidecar | `a71e…` (random) |
| `VIBE_AUTOMATION_URL` | Go → Python base URL | `http://127.0.0.1:47614` |
| `VIBE_AUTOMATION_GO_URL` | Python → Go callback base URL for workflow primitives (loopback only; optional) | `http://127.0.0.1:47613` |
| `VIBE_AUTOMATION_GO_TOKEN` | Bearer token for the Go callback endpoint (required with the URL) | `c3d9…` (random) |
| `VIBE_MASTER_KEY` | 32-byte AES-256-GCM master key (stdin only, never env/argv/disk) | created in the OS keyring on first boot |
| `VIBE_SHELL_ENABLED` | Deployment toggle for `run_command` (strict `true`/`false`, default off) | `false` |
| `VIBE_SHELL_TIMEOUT_SECONDS` | Per-call shell timeout (1–600) | `60` |
| `VIBE_SANDBOX_MODE` | Kernel sandbox mode: `auto`, `off`, `bwrap` | `auto` |
| `VIBE_FORCE_MAX_WORKERS` | Upper bound on parallel Force privates | `8` |
| `VIBE_FORCE_DEFAULT_WORKERS` | Default private count in the composer | `3` |
| `VIBE_FORCE_WALL_CLOCK_SECONDS` | Force run wall-clock timeout | `1800` |
| `VIBE_FORCE_TOKEN_CEILING` | Per-run token ceiling (soft-warn 80% → hard-stop) | `2000000` |
| `VIBE_DEFAULT_PROVIDER_URL` | First-boot default provider base URL (Climin AI Gateway) | `https://api.climin.ai/v1` |
| `VIBE_DEFAULT_MODEL` | First-boot default model id (Climin Code Fast) | `climin/code-fast` |
| `VIBE_LOG_LEVEL` | Log verbosity: `debug`, `info`, `warn`, `error` | `info` |
| `VIBE_KEYRING_SERVICE` | Keyring service name | `ai.climin.mothership-vibe` |
| `VIBE_DEV` | `1` = dev paths (run sidecars from source, load Vite dev server) | `1` |
| `VIBE_WEB_DIST` | SPA assets directory | `apps/web/dist` |
| `VIBE_API_BIN` / `VIBE_AUTOMATION_BIN` | Sidecar binary paths | bundled resources |

---

## Folder Structure

```text
mothership-vibe/
├── PRD.md / DESIGN.md / ARCHITECTURE.md / AGENTS.md / PLAN.md   # Source-of-truth docs
├── languages.md / future-requirements.md   # Binding language split · unscheduled-ideas parking lot
├── cockpit.md / vibe.md                    # Binding proposals: Cockpit landing dashboard · Vibe Mode (PLAN Phase 7)
├── docs/                         # API.md · DATABASE.md · ADOPTION.md · SETUP.md · MCP.md · INTEGRATIONS.md · TESTING.md
├── .claude/skills/hey-hi-hello/  # Project-native skill: offline skill router (SKILL.md + vendored dist/ CLI)
├── packages/
│   └── shared/                   # Zod contracts (tools, provider, workspace, force, attachment, chat, errors)
└── apps/
    ├── desktop/                  # Tauri 2 shell (src-tauri/: supervisor, keyring, dialogs, bootstrap)
    ├── web/                      # React SPA (src/: lib, store, pages, components/{ui,layout,command,canvas,composer,inspector,settings,modals})
    ├── server-go/                # Go API + agent backend
    └── automation-py/            # Python FastAPI automation sidecar (FastAPI app, workflow registry, PyInstaller spec + build.sh, pytest)
```

Root docs: [PRD.md](PRD.md) · [DESIGN.md](DESIGN.md) · [ARCHITECTURE.md](ARCHITECTURE.md) · [AGENTS.md](AGENTS.md) · [languages.md](languages.md) · [cockpit.md](cockpit.md) · [vibe.md](vibe.md) · [future-requirements.md](future-requirements.md) · [PLAN.md](PLAN.md).

Full tree with every file: [ARCHITECTURE.md §3](ARCHITECTURE.md#3-complete-folder--file-structure).

---

## Available Scripts

Run from the repository root:

| Command | What it does |
| :--- | :--- |
| `pnpm dev:web` | Start the Vite dev server for `apps/web` |
| `pnpm build:web` | Type-check and build the SPA (`tsc` + `vite build`) |
| `pnpm dev:desktop` | Launch the Tauri 2 desktop shell in dev mode |
| `pnpm build:desktop` | Build the Tauri desktop app |
| `pnpm build:packages` | Build the production binaries and the three Linux packages (`.deb`, `.rpm`, `.pkg.tar.zst` + `SHA256SUMS`) into `dist/packages/` via `packaging/build.sh` (requires `nfpm` on PATH) |
| `pnpm test:web` | Run the web Vitest suite (`--passWithNoTests`) |
| `pnpm typecheck` | Run `typecheck` across all workspace packages |
| `pnpm lint` | ESLint across the repo + the [languages.md](languages.md) boundary check |
| `pnpm check:languages` | Run only `scripts/check-languages.mjs` (enforces the `languages.md` §6 hard boundary rules) |
| `pnpm format` / `pnpm format:check` | Prettier write / check |

Package-level scripts: `apps/web` (`dev`, `build`, `preview`, `typecheck`, `test`) and `apps/desktop` (`dev`, `build`, `tauri`, `build:automation`). `apps/desktop` `dev`/`build` first run `../automation-py/build.sh` to build and stage the PyInstaller automation binary (`binaries/vibe-automation-<triple>`) that `tauri.conf.json`'s `bundle.externalBin` requires — create `apps/automation-py/.venv` with the `build` extra first (see [docs/SETUP.md](docs/SETUP.md#2-clone-and-install)).

### Build the Linux packages

`packaging/build.sh` (wrapped by `pnpm build:packages`) produces the same three x86_64 packages the release workflow publishes: it checks manifest version parity (`apps/web`, `packages/shared`, `apps/desktop`, `tauri.conf.json`, `Cargo.toml`), builds the SPA and copies it into `apps/desktop/dist`, builds the static Go sidecar (`target/release/vibe-server`) and the PyInstaller automation sidecar (`target/release/vibe-automation`), runs the production Tauri build with `--features tauri/custom-protocol`, verifies `mothership-vibe --version`, then packages with `nfpm` from `packaging/nfpm.yaml`:

```bash
pnpm build:packages              # version comes from apps/web/package.json
packaging/build.sh --skip-build  # re-package existing artifacts
VERSION=0.1.0 pnpm build:packages  # optional explicit version (must match all manifests)
```

The package layout is `/usr/bin/mothership-vibe`, `/usr/bin/vibe-automation`, `/usr/lib/mothership-vibe/vibe-server`, a desktop entry, hicolor icons 32–512 and the LICENSE; installs are `/usr/share/doc/mothership-vibe/LICENSE` (deb/rpm) or `/usr/share/licenses/mothership-vibe/LICENSE` (Arch). AppImage, Flatpak, Snap and tarballs are not produced.

---

## Frequently Asked Questions

**Does Mothership Vibe need a login or an account?**
No. It is a single-user desktop app — the OS user is the auth boundary. Sidecars bind loopback only with per-launch tokens; no data leaves the machine except model API calls, explicit `web_fetch` requests and git pushes.

**Do I need Docker or a VPS?**
No. That is Mothership Code (the self-hosted web sibling). Mothership Vibe runs entirely on your Linux desktop.

**Which model providers work?**
**Climin AI Gateway is the default provider** (`https://api.climin.ai/v1`, key `clm_live_…`, profiles `climin/code-fast` / `climin/code-balanced` / `climin/code-reasoning`). Any OpenAI-compatible API also works — Fireworks Nexus and Custom presets, or your own base URL and key. Keys are encrypted at rest with a keyring-backed master key.

**Is shell execution on by default?**
No. `run_command` is off by default (`VIBE_SHELL_ENABLED=false`); when enabled it runs inside the folder with denylist, timeout, output caps, env scrubbing and optional `bwrap` + Landlock + seccomp layers.

**What does "Force" mean?**
A multi-agent run: one Major splits the goal into tasks, N Privates execute in parallel in isolated git worktrees, all posting to a shared board, then the Captain (verifier) reviews their branches and posts a pass/fail report. Nothing merges automatically — you review per-private diffs and apply selected privates as one snapshot.

---

## Contributing

1. Read [AGENTS.md](AGENTS.md) — it lists the source-of-truth files in priority order and the DO / DO NOT rules.
2. Check [languages.md](languages.md) before adding or moving code — it is binding: Rust handles the OS, Go handles the brain, Python handles scripting and analysis, TypeScript handles pixels. `pnpm lint` runs `scripts/check-languages.mjs`, which enforces the §6 hard boundary rules. Cockpit and Vibe-mode work follows the binding specs in [cockpit.md](cockpit.md) and [vibe.md](vibe.md) in their documented build order (PLAN Phase 7).
3. Check [PLAN.md](PLAN.md) for the next unchecked slice; pick one and open an issue or draft PR if you want to discuss it first. [future-requirements.md](future-requirements.md) is a parking lot, not a roadmap — promote an item to `PRD.md` + `PLAN.md` before building it.
4. Keep changes small and focused; add tests for behavior you change; run `pnpm test:web`, `pnpm typecheck` and `pnpm lint` before opening a PR.
5. If a change touches the database schema, API contract, UI tokens, product scope or a language boundary, update `docs/DATABASE.md`, `docs/API.md`, `DESIGN.md`, `PRD.md` or `languages.md` (§8 for exceptions) in the same PR.
6. Never commit secrets, tokens, `.env` files or build output.

---

## Maintainer and Ecosystem

<p align="center">
  <a href="https://www.zvirox.in">
    <img src="apps/web/public/zvirox-logo.png" alt="Zvirox Logo" width="220" />
  </a>
</p>

<p align="center">
  <strong>Prakashpuri Gauswami (<a href="https://github.com/zvirox">@zvirox</a>)</strong><br />
  Cybersecurity Analyst &amp; SOC Practitioner · Agentic AI Builder · Blue Team &amp; SIEM · Patan, Gujarat, India
</p>

<p align="center">
  <a href="https://github.com/sponsors/zvirox"><img src="https://img.shields.io/badge/Sponsor-GitHub%20Sponsors-ea4aaa?style=for-the-badge&logo=githubsponsors&logoColor=white" alt="Sponsor on GitHub Sponsors" /></a>
  <a href="https://ko-fi.com/zvirox"><img src="https://img.shields.io/badge/Support-Ko--fi-ff5e5b?style=for-the-badge&logo=ko-fi&logoColor=white" alt="Support on Ko-fi" /></a>
</p>

I build local-first open-source Linux and Android tools under **Zvirox**. Writing real software helps me study system boundaries and security architecture hands-on while giving creators and Linux users fast desktop tools free from subscriptions and telemetry.

### Connect and Support

- **GitHub Profile**: [github.com/zvirox](https://github.com/zvirox)
- **Website**: [www.zvirox.in](https://www.zvirox.in)
- **Email**: [info@zvirox.in](mailto:info@zvirox.in)
- **Sponsor**: [GitHub Sponsors](https://github.com/sponsors/zvirox) · [Ko-fi](https://ko-fi.com/zvirox)
- **Socials**: [LinkedIn (`in/plgsevala`)](https://www.linkedin.com/in/plgsevala) · [YouTube (`@zvirox_in`)](https://www.youtube.com/@zvirox_in) · [Instagram (`plg.sevala`)](https://www.instagram.com/plg.sevala/) · [Facebook (`plg.sevala`)](https://www.facebook.com/plg.sevala)

### Zvirox App Suite (Open-Source Project List)

All six applications in the Zvirox desktop suite work standalone and connect together through Starship Control:

| Logo | Application | Purpose | Repository | Download & Project |
| :---: | :--- | :--- | :--- | :--- |
| <img src="https://raw.githubusercontent.com/zvirox/starship-control/main/assets/logo.png" alt="Starship Control logo" width="32" height="32" /> | **[Starship Control](https://zvirox.in/projects/sc/)** | Local-first AI desktop cockpit and floating HUD | [github.com/zvirox/starship-control](https://github.com/zvirox/starship-control) | [Download](https://zvirox.in/downloads/sc/) · [Releases](https://github.com/zvirox/starship-control/releases) |
| <img src="https://raw.githubusercontent.com/zvirox/screen-studio-pro/main/src/assets/screen-studio-pro-logo.png" alt="Screen Studio Pro logo" width="32" height="32" /> | **[Screen Studio Pro](https://zvirox.in/projects/ssp/)** | Wayland and X11 screen recorder with PipeWire | [github.com/zvirox/screen-studio-pro](https://github.com/zvirox/screen-studio-pro) | [Download](https://zvirox.in/downloads/ssp/) · [Releases](https://github.com/zvirox/screen-studio-pro/releases) |
| <img src="https://raw.githubusercontent.com/zvirox/easy-edits-pro/main/docs/assets/easy-edits-pro-logo.png" alt="Easy Edits Pro logo" width="32" height="32" /> | **[Easy Edits Pro](https://zvirox.in/projects/eep/)** | Non-destructive multitrack video editor | [github.com/zvirox/easy-edits-pro](https://github.com/zvirox/easy-edits-pro) | [Download](https://zvirox.in/downloads/eep/) · [Releases](https://github.com/zvirox/easy-edits-pro/releases) |
| <img src="https://raw.githubusercontent.com/zvirox/audio-labs-pro/main/packaging/branding/audio-labs-pro-logo.png" alt="Audio Labs Pro logo" width="32" height="32" /> | **[Audio Labs Pro](https://zvirox.in/projects/alp/)** | Offline voice studio and multitrack audio editor | [github.com/zvirox/audio-labs-pro](https://github.com/zvirox/audio-labs-pro) | [Download](https://zvirox.in/downloads/alp/) · [Releases](https://github.com/zvirox/audio-labs-pro/releases) |
| <img src="https://raw.githubusercontent.com/zvirox/agentic-tuneup-pro/main/.github/assets/logo.png" alt="Agentic Tuneup Pro logo" width="32" height="32" /> | **[Agentic Tuneup Pro](https://zvirox.in/projects/atp/)** | Safety-first disk cleaner and system optimizer | [github.com/zvirox/agentic-tuneup-pro](https://github.com/zvirox/agentic-tuneup-pro) | [Download](https://zvirox.in/downloads/atp/) · [Releases](https://github.com/zvirox/agentic-tuneup-pro/releases) |
| <img src="https://raw.githubusercontent.com/zvirox/net-watch-pro/main/docs/assets/net-watch-pro-logo.png" alt="Net Watch Pro logo" width="32" height="32" /> | **[Net Watch Pro](https://zvirox.in/projects/nwp/)** | Real-time network speed and per-app data tracker | [github.com/zvirox/net-watch-pro](https://github.com/zvirox/net-watch-pro) | [Download](https://zvirox.in/downloads/nwp/) · [Releases](https://github.com/zvirox/net-watch-pro/releases) |
| - | **[Your TV Friend](https://zvirox.in/projects/ytf/)** | Native Android TV & Google TV launcher in 5 looks (Your UI) | [github.com/zvirox/your-tv-friend](https://github.com/zvirox/your-tv-friend) | [Download APK](https://zvirox.in/downloads/ytf/) · [Releases](https://github.com/zvirox/your-tv-friend/releases) |

---

## License

Mothership Vibe is free, open-source software licensed under the [MIT License](LICENSE).

<div align="center">
  <br />
  <a href="#top"><strong>Back to top</strong></a> · Built in public by <a href="https://www.zvirox.in">Zvirox</a>
</div>
