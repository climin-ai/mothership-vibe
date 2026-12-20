# ARCHITECTURE.md — Mothership Vibe

* **Product:** Mothership Vibe — Linux desktop AI coding agent with a multi-agent force
* **Sources of truth:** `languages.md` (binding language ownership and boundary rules), `PRD.md` (scope, features, flows) and `DESIGN.md` (UI system). Where this file conflicts with them, they win and this file is updated.
* **Repository:** [climin-ai/mothership-vibe](https://github.com/climin-ai/mothership-vibe)
* **Deployment model:** single-user Linux desktop app (Tauri 2 window + supervised local sidecars). No server, no login, no cloud.

---

## 1. Recommended Tech Stack

Every choice is a popular, well-documented tool chosen for maximum reuse of the Mothership Code contracts and minimum glue.

| Layer | Technology | One-line reason |
| :--- | :--- | :--- |
| **Desktop shell** | **Tauri 2 (Rust)** | Native Linux window, lifecycle, dialogs, keyring and sidecar supervision with ~10× less RAM than Electron, and Rust is the native language for the shell. |
| **Frontend** | **React 19 + Vite + Tailwind CSS 4 + shadcn/ui wrappers over UI SDK (`@ui-sdk/core`, `@ui-sdk/react`) + `@ai-sdk/react`** | The **Vibe Shell** per DESIGN.md ("Sleek Pro", designed from scratch for this desktop app) is a React/Vite SPA on UI SDK primitives with **Animate UI** (`@animate-ui/react` + Motion) for animated components and motion, **Neat Icons** (`@neaticons/react`) for icons and **SVGL** for brand logos; agent-specific components may start from **Affect UI**, motion recipes follow **Transitions.dev** (adapted to DESIGN.md §4), and optional vendor components (Astryx, Aceternity UI) are pulled in only when required — all restyled to DESIGN.md. `useChat` gives streaming, tool cards and abort out of the box. The current `apps/web` is the copied scaffold and is migrated to the new tokens in PLAN task P1.10 and the new shell in P1.11. |
| **Backend / API** | **Go 1.27** (single static sidecar binary; `chi` router; `net/http` streaming) | Fast, small, dependency-light binary for the agent loop, 7 tools, Force runtime and SSE streaming — no Node runtime to ship. |
| **Automation** | **Python 3.12+ FastAPI** sidecar (PyInstaller binary) | `/next` PLAN.md workflows and future automations are scripting-shaped; FastAPI is the simplest token-authed loopback service. |
| **Database** | **SQLite via `modernc.org/sqlite`** (pure Go, WAL mode, FTS5) | Zero external DB, synchronous speed, no cgo for trivial cross-compilation, and the schema ports directly from Mothership Code `docs/DATABASE.md`. |
| **LLM client** | **OpenAI-compatible HTTP + SSE** (Go `net/http`) | One adapter covers **Climin AI Gateway (the default provider)** — `https://api.climin.ai/v1`, profiles `climin/code-fast` / `climin/code-balanced` / `climin/code-reasoning` — plus Fireworks Nexus and any custom OpenAI-compatible endpoint. |
| **Streaming protocol** | **Vercel AI SDK UI Message Stream** (SSE) emitted by Go | Lets `@ai-sdk/react`'s `useChat` consume Go streams unchanged. |
| **Validation & contracts** | **Zod schemas in `packages/shared`** (TS) + Go structs mirroring them | Single contract reference for tool args, API payloads and enums; no drift between web and Go. |
| **Secrets & crypto** | **OS keyring (Rust `keyring` crate) + AES-256-GCM in Go** | Master key never touches disk; provider keys and PATs encrypted at rest. |
| **Host tools** | `git` CLI, `ripgrep` (`rg`), `bubblewrap` (`bwrap`) + Landlock + seccomp | Battle-tested native binaries for worktrees/diffs/search and kernel-level command containment. |
| **Packaging** | `nfpm` (single `packaging/nfpm.yaml`) → `.deb`, `.rpm`, `.pkg.tar.zst`; `packaging/build.sh` (`pnpm build:packages`) local build; shared `zvirox/release-workflows` reusable workflow | Locked Zvirox release policy: exactly three native x86_64 packages per `v*` tag (deb, rpm, prebuilt Arch/CachyOS `.pkg.tar.zst`) + `SHA256SUMS`; AppImage, Flatpak, Snap, tarballs and AUR/PKGBUILD are retired. Layout: `/usr/bin/mothership-vibe` (embedded SPA via `tauri/custom-protocol`), `/usr/bin/vibe-automation`, `/usr/lib/mothership-vibe/vibe-server`; the supervisor resolves the resource dir that actually holds `vibe-server` (Tauri's `/usr/lib/<productName>` first, then `/usr/lib/mothership-vibe`). |
| **Testing** | Go `testing` (table-driven), Vitest (web), pytest (Python), `agent-desktop` CLI (E2E) | Matches each language's default tooling; E2E drives the real window over AT-SPI. |

**Why not the alternatives:** Electron (heavier, no Rust-native shell); Tauri without sidecars (would mean rewriting the backend in Rust — slower to ship, less familiar); Node/Hono backend (duplicate of Mothership Code — PRD locks Go for API speed and Python for automation); Postgres (a desktop app needs an embedded DB, not a server).

### 1.1 Language ownership (binding — `languages.md`)

`languages.md` is the binding rulebook for **which language owns which job**: Rust handles the OS, Go handles the brain, Python handles scripting and analysis, TypeScript handles pixels. Read its §7 decision tree before adding or moving code.

| Language | Owns | Lives in | Never owns |
| :--- | :--- | :--- | :--- |
| **Rust** | Native shell, OS glue, secrets handoff | `apps/desktop/src-tauri/` | Business logic, agent logic, database |
| **Go** | Agent, tools, policy, database, git, Force, MCP/LSP | `apps/server-go/` | UI, user-authored scripts |
| **Python** | Automation workflows, document analysis, dev scripts | `apps/automation-py/`, `scripts/` | Policy decisions, database writes, direct disk/command access, direct LLM calls |
| **TypeScript** | UI, stream rendering, shared API contracts | `apps/web/`, `packages/shared/` | Secrets, business rules, direct disk access |

Hard boundary rules (`languages.md` §6): only Go writes to SQLite; only Go decides allow, ask or deny; Python reaches files, commands and LLMs only through Go (`call_tool()`, `agent()`); TypeScript talks to Go over HTTP and to Rust only for native actions; Rust holds no business logic; secrets never cross into TypeScript or Python (the master key goes Rust → Go over stdin only); contracts are defined once in `packages/shared`. Exceptions are recorded in `languages.md` §8. The statically checkable rules are enforced by `scripts/check-languages.mjs` (`pnpm check:languages`, also run by `pnpm lint`); the rest stay on the `languages.md` §9 PR checklist.

Unscheduled ideas (RAG, WASM plugin sandbox, built-in skills + HOL Guard) live in `future-requirements.md`, a parking lot with revisit triggers — they are not part of the roadmap until promoted to `PRD.md` + `PLAN.md`.

---

## 2. Process Topology

```
┌───────────────────────────── Tauri 2 (Rust main process) ─────────────────────────────┐
│  window mgmt · native dialogs · keyring · notifications · tray · single-instance lock │
│  sidecar supervisor: spawns Go + Python on 127.0.0.1:<random>, tokens via env/stdin,  │
│  stdin liveness pipe, health wait, bounded restarts (3/60s), kill on exit             │
│                                                                                        │
│  ┌──────────────── WebKitGTK webview ────────────────┐                                 │
│  │ React SPA (UI SDK + @ai-sdk/react useChat)        │                                 │
│  │ DESIGN.md Vibe Shell · rail · canvas · inspector  │                                 │
│  └──────────────┬────────────────────────────────────┘                                 │
│                 │ loopback HTTP + bearer token (from Tauri `vibe_bootstrap`)           │
│  ┌──────────────▼──────────────────────┐   ┌──────────────────────────────────────┐    │
│  │ Go API sidecar (static binary)      │──►│ Python automation sidecar (FastAPI)  │    │
│  │ chi router · agent loop · 7 tools   │   │ workflow primitives · /automations/  │    │
│  │ SQLite (modernc) · diff/PR · Force  │   │ next (PLAN.md) · future automations  │    │
│  │ hooks · approvals · attachments     │   └──────────────────────────────────────┘    │
│  └─────────────────────────────────────┘                                               │
└────────────────────────────────────────────────────────────────────────────────────────┘
```

Key invariants:
- **Rust stays thin:** window, sidecar lifecycle, keyring, dialogs, notifications. No business logic in Rust.
- **Two supervised sidecars (P4.5):** the supervisor spawns the Go API sidecar (fresh random port/token per spawn, stdin bootstrap + liveness) and the Python automation sidecar (PyInstaller `vibe-automation` binary or, in dev without a build, the venv running `-m vibe_automation`) in parallel threads. Python gets a fixed loopback port + token allocated once per launch — reused on every restart so the Go sidecar's `VIBE_AUTOMATION_URL`/`VIBE_AUTOMATION_TOKEN` stay valid — its own process group (SIGTERM/SIGKILL to `-pid` reaches the PyInstaller bootloader and its worker), `PR_SET_PDEATHSIG(SIGTERM)` so it dies with the app even on SIGKILL, health polling at `GET /health`, and the same restart budget (3 per 60 s, 2 s cooldown). `shutdown()` stops both.
- **Loopback only:** both sidecars bind `127.0.0.1` on random ports and require a per-launch bearer token (timing-safe compare) plus loopback-peer and exact-`Host` checks.
- **No login:** the OS user is the auth boundary. Tokens are generated by Rust per launch and handed to the webview through the `vibe_bootstrap` Tauri command (never in argv).
- **Fail closed:** a dead sidecar shows a retryable error; policy checks default to deny.

---

## 3. Complete Folder & File Structure

```text
mothership-vibe/
├── README.md                           # Overview, stack, dev quickstart
├── PRD.md                              # Product requirements (source of truth for scope)
├── DESIGN.md                           # UI design system (source of truth for UI)
├── ARCHITECTURE.md                     # This file
├── AGENTS.md                           # AI coding rulebook (conventions, safety invariants)
├── languages.md                        # Binding language split (ownership + hard boundary rules)
├── cockpit.md                          # Binding proposal: Cockpit landing dashboard (C0–C3) — PLAN Phase 7
├── vibe.md                             # Binding proposal: Vibe Mode (VB-0…VB-11) — PLAN Phase 7
├── future-requirements.md              # Parking lot for unscheduled ideas (revisit triggers)
├── PLAN.md                             # Slice-by-slice roadmap (/next compatible; Phase 7 = C0–C3, VB-0…VB-11)
├── LICENSE                             # MIT
├── package.json                        # Root scripts (dev:web, build:web, dev:desktop, lint, format)
├── pnpm-workspace.yaml                 # packages/*, apps/web, apps/desktop
├── pnpm-lock.yaml
├── tsconfig.base.json                  # Shared strict TS options
├── eslint.config.js / .prettierrc / .prettierignore / .gitignore
│
├── .claude/
│   └── skills/
│       └── hey-hi-hello/               # Project-native skill (offline skill router)
│           ├── SKILL.md                # Instructions: run dist/cli.js rank --stdin --json
│           ├── package.json            # name/version 1.2.0 (source: github.com/zvirox/hey-hi-hello)
│           ├── LICENSE                 # MIT (upstream)
│           └── dist/                   # Vendored self-contained bundle (cli.js + hybrid-worker.js)
│
├── docs/
│   ├── ADOPTION.md                     # Lessons adopted from the five-agent landscape analysis
│   ├── API.md                          # REST + SSE endpoint contracts (/api/v1/*)
│   ├── DATABASE.md                     # SQLite schema + migrations
│   ├── SECURITY.md                     # Sandbox layers, path-jail, denylist, approval contract
│   ├── TESTING.md                      # Unit, security and E2E strategy
│   └── ENVIRONMENT.md                  # Environment variable reference (mirrors §7)
│
├── packages/
│   └── shared/                         # Zod contracts (TS) — reference for Go structs and used by web
│       ├── package.json
│       ├── tsconfig.json
│       └── src/
│           ├── index.ts
│           ├── tools.schema.ts         # 7 locked tools + Force board/task tools
│           ├── provider.schema.ts      # Model presets, vision flags, effort levels
│           ├── workspace.schema.ts     # Workspace, session, permission modes, PLAN.md slices
│           ├── force.schema.ts         # Force run, member, board entry, task, budget types
│           ├── attachment.schema.ts    # Attachment refs, kinds, limits
│           ├── chat.schema.ts          # UIMessage parts, run status
│           ├── cost.ts                 # Token/cost helpers
│           ├── errors.schema.ts        # Error codes + response shape
│           └── (planned — cockpit.md/vibe.md) usage.schema.ts, plan.schema.ts, question.schema.ts, summary.schema.ts, safety.schema.ts, checkpoint.schema.ts
│
├── apps/
│   ├── desktop/                        # Tauri 2 shell
│   │   ├── package.json                # @mothership/desktop (tauri CLI devDependency)
│   │   ├── dist/                       # Placeholder frontendDist for dev; real build from apps/web
│   │   └── src-tauri/
│   │       ├── Cargo.toml / Cargo.lock
│   │       ├── build.rs
│   │       ├── tauri.conf.json         # productName, identifier, devUrl, frontendDist, CSP, externalBin
│   │       ├── capabilities/
│   │       │   └── default.json        # core:default + dialog/notification/keyring commands
│   │       ├── icons/                  # icon.png + bundle icons
│   │       └── src/
│   │           ├── main.rs             # Builder: plugins, managed state, setup hook
│   │           ├── supervisor.rs       # Spawn Go + Python sidecars, ports, tokens, health, restart caps
│   │           ├── keyring.rs          # Master key + secret get/set/delete commands
│   │           ├── dialogs.rs          # Native folder picker command
│   │           ├── bootstrap.rs        # `vibe_bootstrap` command → {apiBaseUrl, token}
│   │           └── notifications.rs    # Run complete / PR created / Force finished
│   │
│   ├── server-go/                      # Go API + agent backend
│   │   ├── go.mod / go.sum
│   │   ├── cmd/
│   │   │   └── vibe-server/
│   │   │       └── main.go             # Entry: config, DB, router, serve on 127.0.0.1:<port>
│   │   └── internal/
│   │       ├── config/                 # Env parsing + validation (fail closed)
│   │       ├── httpapi/
│   │       │   ├── router.go           # chi routes under /api/v1
│   │       │   ├── middleware.go       # loopback + Host + timing-safe bearer token
│   │       │   ├── errors.go           # Standard JSON error envelope
│   │       │   ├── workspaces.routes.go
│   │       │   ├── sessions.routes.go
│   │       │   ├── providers.routes.go
│   │       │   ├── chat.routes.go      # POST /chat (SSE), POST /runs/:id/approvals
│   │       │   ├── diff.routes.go      # GET /diff, POST /pr, GET /prs, POST /revert
│   │       │   ├── attachments.routes.go
│   │       │   ├── force.routes.go     # POST /force, GET /force/:id, POST /force/:id/apply
│   │       │   └── system.routes.go    # /health, /system
│   │       ├── db/
│   │       │   ├── db.go               # modernc.org/sqlite open, WAL, busy_timeout
│   │       │   ├── migrations.go       # Idempotent migrations incl. FTS5 + force tables
│   │       │   └── queries.go          # Prepared statements
│   │       ├── secrets/
│   │       │   ├── crypto.go           # AES-256-GCM encrypt/decrypt
│   │       │   └── keyring.go          # Master key via Rust-provided stdin secret
│   │       ├── agent/
│   │       │   ├── orchestrator.go     # UIMessage → model messages → streamText-equivalent loop
│   │       │   ├── llm.go              # OpenAI-compatible client (chat completions, SSE, usage)
│   │       │   ├── prompts.go          # Static/dynamic system prompt split, AGENTS.md injection
│   │       │   ├── prune.go            # Prune bulky old tool outputs before summarization
│   │       │   ├── compact.go          # /compact continuation summary
│   │       │   ├── profiles.go         # (planned — VB-0) Chat/Code/Vibe agent profiles; orchestrator takes a profile
│   │       │   └── stream.go           # AI SDK UI Message Stream SSE emitter + tok/s telemetry (planned chunks: data-summary, data-plan, data-question)
│   │       ├── tools/
│   │       │   ├── sandbox.go          # Canonical path-jail, protected paths, denylist
│   │       │   ├── registry.go         # Tool schemas + dispatch
│   │       │   ├── list_files.go / read_file.go / write_file.go
│   │       │   ├── search_code.go      # rg, 5s timeout, 50-match cap
│   │       │   ├── run_command.go      # denylist, timeout, caps, process-group kill, bwrap/Landlock/seccomp, env scrub
│   │       │   ├── git_diff.go
│   │       │   ├── web_fetch.go        # SSRF blocklist, pinned DNS, redirect hops, caps
│   │       │   ├── force_tools.go      # board_post, board_read, force_wait, task_claim, task_complete
│   │       │   └── ask_user.go         # (planned — VB-11) 8th tool: multiple-choice questions to the user
│   │       ├── policy/
│   │       │   ├── modes.go            # folder jail / read-only / extended / full disk
│   │       │   ├── ruleset.go          # allow/ask/deny wildcards, *.env guard, external_directory
│   │       │   ├── approvals.go        # Pause/resume approval gate + remembered session grants
│   │       │   └── hooks.go            # hooks.json lifecycle hooks (6 events, 30s timeout, block/rewrite, fail-open)
│   │       ├── services/
│   │       │   ├── workspaces.go       # Register local folder (real dir validation)
│   │       │   ├── sessions.go         # CRUD, FTS5 search, export .md/.json
│   │       │   ├── providers.go        # Presets, live /models fetch, encrypted keys
│   │       │   ├── git.go              # Shared hardened git runner (env scrub, timeouts), repo/branch/worktree helpers
│   │       │   ├── diff.go             # Snapshot-bound diff review (250 KB, lockfile collapse)
│   │       │   ├── pr.go               # GitHub REST PR creation, PR history
│   │       │   ├── snapshots.go        # Per-turn git tree snapshot + revert (planned VB-6: labels, kinds, restore)
│   │       │   ├── attachments.go      # Multipart, magic-byte check, caps, session-scoped storage
│   │       │   ├── usage.go            # (planned — C2) GET /usage/summary aggregation over runs
│   │       │   ├── plans.go            # (planned — VB-2) approved plans + step progress
│   │       │   ├── questions.go        # (planned — VB-11) ask_user question store, pause/resume, answers, decisions log
│   │       │   ├── preview.go          # (planned — VB-3) detect/start/supervise the app preview server
│   │       │   ├── safety.go           # (planned — VB-5) secret scan, dependency check, ship findings
│   │       │   └── github_login.go     # (planned — VB-7) GitHub device flow
│   │       ├── force/
│   │       │   ├── runtime.go          # Coordinator + worker sessions, run lifecycle
│   │       │   ├── worktree.go         # Per-worker git worktree + branch vibe/force-<run>/<worker>
│   │       │   ├── board.go            # board.jsonl append, members.json, mentions, channels
│   │       │   ├── budgets.go          # worker cap, turn cap, wall-clock, token/cost ceiling
│   │       │   └── apply.go            # Apply selected worker branches as one snapshot
│   │       ├── automation/
│   │       │   ├── client.go           # Loopback HTTP client to Python sidecar (timeouts, token)
│   │       │   └── planfile.go         # Jailed PLAN.md read (O_NOFOLLOW, 1 MB cap) + atomic write
│   │       └── __tests__/              # *_test.go co-located per package
│   │
│   ├── automation-py/                  # Python automation sidecar
│   │   ├── pyproject.toml              # deps + dev/build extras (pyinstaller)
│   │   ├── requirements.txt
│   │   ├── automation-py.spec          # PyInstaller one-file spec → dist/vibe-automation
│   │   ├── automation_entry.py         # PyInstaller entry script (imports vibe_automation.__main__)
│   │   ├── build.sh                    # builds + stages src-tauri/binaries/vibe-automation-<triple>
│   │   ├── vibe_automation/
│   │   │   ├── __main__.py             # uvicorn entry, port/token from env
│   │   │   ├── app.py                  # FastAPI app, bearer-token middleware, /health
│   │   │   ├── registry.py             # Automation registry (routes register themselves)
│   │   │   ├── workflows/
│   │   │   │   ├── primitives.py       # agent(), parallel(), pipeline(), phase(), log(), call_tool()
│   │   │   │   └── next.py             # PLAN.md checkbox parser → slice → prompt → mark complete
│   │   │   └── models.py               # Pydantic request/response models
│   │   └── tests/                      # pytest + PLAN.md fixtures
│   │
│   └── web/                            # React SPA — Vibe Shell (DESIGN.md "Sleek Pro")
│       ├── package.json                # @mothership/web
│       ├── index.html                  # class="dark" default
│       ├── vite.config.ts              # dev proxy /api/v1, Tailwind 4 plugin
│       ├── tsconfig.json / vitest.config.ts / components.json
│       ├── public/                     # logos, csp-eval-guard.js
│       └── src/
│           ├── main.tsx                # React root, @fontsource-variable inter + jetbrains-mono
│           ├── App.tsx                 # Bootstrap gate: vibe_bootstrap → token → app shell
│           ├── index.css               # DESIGN.md tokens (dark + light)
│           ├── lib/
│           │   ├── api.ts              # Typed fetch wrapper (base URL + bearer token; planned: usage.summary/clear, plan.approve, questions.answer, preview, safety)
│           │   ├── glossary.ts         # (planned — VB-1/VB-9) plain-language jargon tooltips
│           │   ├── bootstrap.ts        # Reads {apiBaseUrl, token} from Tauri command
│           │   ├── preferences.ts      # localStorage preferences
│           │   ├── agent-activity.ts   # Thinking…/Working…/Writing… derivation
│           │   ├── auto-scroll.ts      # Sticky auto-scroll helpers
│           │   ├── code-highlight.ts   # Zero-dependency tokenizer
│           │   ├── file-tree.ts        # Flat list → collapsible tree
│           │   ├── composer-menus.ts   # @file / slash command lifecycle
│           │   ├── provider-form.ts    # Provider validation
│           │   ├── model-filters.ts    # All/Free/Paid filtering
│           │   ├── chat-export.ts      # .md transcript export
│           │   ├── document-draft.ts   # Document Canvas drafts
│           │   ├── diff-review.ts      # Snapshot-bound review state machine
│           │   ├── shortcuts.ts        # DESIGN.md §6.7 keyboard map
│           │   └── utils.ts            # cn(), formatters
│           ├── store/
│           │   ├── app-view-store.tsx  # (planned — C0) view: 'cockpit' | 'workspace'
│           │   ├── workspace-store.tsx # Active tabs, inspector tab, overlays, appMode, provider/effort
│           │   ├── session-store.tsx   # Providers, sessions, streaming, compact handoff
│           │   ├── inspector-store.tsx # Diff, plan, file tree, telemetry fetches
│           │   ├── force-store.tsx     # Force run state, roster, board feed, budgets
│           │   └── command-store.tsx   # Command palette / quick open state
│           ├── pages/
│           │   ├── CockpitPage.tsx     # (planned — C0) Cockpit landing dashboard: mode cards + shortcut cards
│           │   └── WorkspacePage.tsx   # Vibe Shell: floating rail + main panels (header, tabs, canvas, inspector, composer dock, status strip)
│           └── components/
│               ├── ui/                 # UI SDK wrappers + Animate UI animated primitives + Neat Icons
│               ├── layout/
│               │   ├── RailPanel.tsx         # Brand row, workspace switcher, palette trigger, nav, workspace tree, usage + provider cards
│               │   ├── MainHeader.tsx        # Breadcrumb, tok/s waveform, Force, context ring, window controls
│               │   ├── SessionTabs.tsx
│               │   └── StatusStrip.tsx
│               ├── command/
│               │   ├── CommandPalette.tsx    # Ctrl+K commands / sessions / workspaces
│               │   └── QuickOpen.tsx         # Ctrl+P files
│               ├── cockpit/            # (planned — C0/C1) ModeCard.tsx, ShortcutCard.tsx, FolderPicker.tsx
│               ├── canvas/
│               │   ├── ChatModeWelcome.tsx
│               │   ├── AgentFeed.tsx
│               │   ├── ActivityStrip.tsx     # Vibe waveform + Thinking…/Working…/Writing…
│               │   ├── AgentWorkspace.tsx
│               │   ├── MarkdownText.tsx
│               │   ├── WorkspaceDetails.tsx
│               │   ├── AttachmentCard.tsx
│               │   ├── ToolCallCard.tsx
│               │   ├── ApprovalCard.tsx
│               │   ├── DiffViewerCard.tsx
│               │   ├── ForceSummaryCard.tsx
│               │   ├── SummaryCard.tsx      # (planned — VB-1) plain-language "What I did" + risk badge
│               │   ├── PlanCard.tsx         # (planned — VB-2) plan steps, edit, Approve and build / Edit plan / Ask a question / Reject
│               │   ├── IdeaStart.tsx / PlanProgress.tsx  # (planned — VB-4) interview start + PLAN.md progress
│               │   └── ShipChecklist.tsx    # (planned — VB-5) "Ready to ship?" findings
│               ├── composer/
│               │   ├── FloatingComposer.tsx
│               │   ├── QuestionCard.tsx      # (planned — VB-11) ask_user question card above the composer
│               │   ├── AttachmentBar.tsx
│               │   ├── PermissionSelector.tsx
│               │   └── ForceLaunchRow.tsx
│               ├── inspector/
│               │   ├── Inspector.tsx         # Right dock with Context / Files / Document / Force tabs
│               │   ├── ContextPanel.tsx
│               │   ├── DocumentPanel.tsx
│               │   ├── FilesPanel.tsx
│               │   ├── ForcePanel.tsx        # Roster cards, board feed, mention graph, budgets
│               │   ├── TimelinePanel.tsx     # (planned — VB-6) checkpoint timeline + Restore
│               │   └── PreviewPanel.tsx      # (planned — VB-3) iframe preview + logs + Fix this error
│               ├── settings/
│               │   └── SettingsDialog.tsx
│               └── modals/
│                   ├── WelcomeTourDialog.tsx
│                   ├── VibeWelcomeDialog.tsx   # (planned — VB-0/C3) one-time Vibe welcome
│                   ├── ConnectGitHubDialog.tsx # (planned — VB-7) device-code login
│                   ├── ModelProviderModal.tsx
│                   ├── RemoveWorkspaceDialog.tsx
│                   ├── DeleteSessionDialog.tsx
│                   ├── RevertTurnDialog.tsx
│                   ├── StopForceDialog.tsx
│                   └── ApplyWorkersDialog.tsx
```

> **Migration note (P1.10–P1.11):** the checked-in `apps/web` currently still carries the Mothership Code scaffold (`TopWorkspaceBar`, `LeftSidebar`, `drawers/`, Geist fonts, old palette). P1.10 replaces its token layer, fonts and theme tests; P1.11 replaces its shell with the files above. Later tasks (P2.7, P3.x, P5.7) touch only the Vibe Shell structure.

---

## 4. Data Flow

### 4.1 Startup & bootstrap
1. Tauri `setup` generates a random port + 32-byte bearer token per sidecar; reads/creates the master key in the OS keyring (first boot creates it).
2. Rust spawns the Go sidecar (`VIBE_API_PORT`, `VIBE_API_TOKEN`, data/config dirs, provider defaults, shell policy, `VIBE_AUTOMATION_URL`, `VIBE_AUTOMATION_TOKEN`) and the Python sidecar (`VIBE_AUTOMATION_PORT`, `VIBE_AUTOMATION_TOKEN`; P4.5 — a fixed port/token per launch shared with Go). The Go sidecar's stdin receives one JSON bootstrap line — `{"token", "master_key", "master_key_created_at"}` (the master key comes from the OS keyring and is never in env/argv/logs) — and the pipe then stays open as a liveness signal (EOF = parent gone). Both sidecars are health-polled (`/api/v1/health`, `/health`) and restarted independently within the same budget.
3. Rust polls `GET /health` on both until ready (or surfaces a retryable error).
4. The webview calls the `vibe_bootstrap` Tauri command → `{ apiBaseUrl, token }`; the SPA stores it in memory (never localStorage) and all API calls send `Authorization: Bearer <token>`.
5. Go opens SQLite (`VIBE_DATA_DIR/mothership.db`, WAL), runs idempotent migrations, and serves.

### 4.2 Agent turn streaming (single agent)
```
[React useChat] ──POST /api/v1/chat {session_id, workspace_id, provider_id, model_id, mode,
        │            reasoning_effort, permission_mode, messages: UIMessage[]}
        ▼
[Go httpapi/chat.routes.go] ── validate session/workspace/provider, enforce mode/permission
        │
        ▼
[Go agent/orchestrator.go] ── convert UIMessage[] → model messages, build system prompt
        │                      (static prefix + dynamic cwd/git/date block)
        ▼
[LLM API (OpenAI-compatible SSE)] ◄──► [7 tools, path-jailed to workspace]
        │  stream deltas, reasoning, tool calls, usage
        ▼
[Go agent/stream.go] ── emit AI SDK UI Message Stream SSE chunks (text, reasoning,
        │               tool-call, tool-result, finish, usage) + tok/s
        ▼
[React useChat] ── renders ToolCallCards, DiffViewerCard, ContextRing, tok/s pill
[Go db] ── persist messages, runs, tool_calls, token counts after each step
```

- **Tool loop:** model emits a tool call → policy check (deployment toggle → permission mode → ruleset → approval gate) → execute → tool result appended → loop (step limit; pruning of bulky old read-only outputs; doom-loop breaker).
- **Approval gate:** if a call needs approval, the stream emits an `approval-required` event and pauses; the UI shows the `ApprovalCard`; `POST /api/v1/runs/:id/approvals` resumes or denies (denied → `blocked` tool result returned to the model).

### 4.3 Diff → PR flow
1. `GET /api/v1/workspaces/:id/diff` → Go runs git diff, collapses lockfiles, caps preview at 250 KB, binds a `snapshot_id` (workspace + HEAD + file list + full content hashes).
2. User reviews; `POST /api/v1/workspaces/:id/pr` revalidates every path and hash (stale/incomplete → `409 CONFLICT`), creates branch `vibe/<slug>`, commits only the snapshot, pushes with the keyring-stored PAT, calls GitHub REST `POST /repos/{owner}/{repo}/pulls`, stores PR history.
3. `POST /api/v1/workspaces/:id/revert` restores the pre-turn snapshot (working tree + index) after confirmation.

### 4.4 `/next` automation flow
1. Composer mode `Run /next` → Go `POST /automations/next` to the Python sidecar with the workspace path.
2. Python parses `PLAN.md` checkboxes → returns the first unchecked slice (title, line, prompt context).
3. Go runs an agent turn with the slice prompt (bounded `PLAN.md` context injected).
4. On success Go calls Python `POST /automations/next/complete` → Python marks the checkbox checked; UI refreshes the queue.

### 4.4a Workflow primitives (P4.6)
Workflows are plain Python functions built from `agent()`, `call_tool()`, `parallel()`, `pipeline()`, `phase()` and `log()` (`apps/automation-py/vibe_automation/workflows/primitives.py`). `run_workflow(fn, callback=…)` binds a per-run runtime (trace of phases/logs/events + the Go callback) through a contextvar and returns `{result, phases, logs, events}`; `parallel()` fans out with a thread pool (each step runs in its own copied context, results in item order, first error in item order re-raised) and `pipeline()` runs sequentially. Python still never touches files, commands or LLMs (languages.md §6.3): `agent()`/`call_tool()` go through `HttpGoCallback` → Go `POST /api/v1/automations/callback` (loopback only, bearer token from `VIBE_AUTOMATION_GO_URL`/`VIBE_AUTOMATION_GO_TOKEN`, 60 s default timeout); a permission denial raises `ToolError` (403). Without a configured callback those two primitives fail with `503 CALLBACK_UNAVAILABLE`. The `primitives.demo` registry entry (runs prompts through `agent()` in parallel + an optional `call_tool()` call) is reachable via `POST /workflows/run` and is not wired to the UI yet; `create_app(..., go_callback=…)` lets tests inject a fake.

### 4.5 Force (multi-agent) flow
> **Implementation (P5.1–P5.5):** `internal/force/runtime.go` implements steps 1–6 (launch → coordinator planning turn → tasks → parallel workers in their worktrees → coordinator summary → finalize), `budgets.go` the budgets + doom-loop breaker, and `internal/httpapi/force.routes.go` step 5 (`POST /force`, `GET /force`, `GET /force/{id}`, `GET /force/{id}/stream` SSE, `POST /force/{id}/message`, `POST /force/{id}/stop`, `DELETE /force/{id}`) and `internal/force/apply.go` step 7 (`GET /force/{id}/diffs`, `POST /force/{id}/apply`; workers' worktree changes are auto-committed to their branches when a worker ends); P5.7 adds the Force UI (`store/force-store.tsx` SSE client, composer `Force` mode + `ForceLaunchRow`, inspector `ForcePanel`, `ForceSummaryCard`, `StopForceDialog`, `ApplyWorkersDialog`, main-header indicator); P5.8 adds step 8 (`GET /force/{id}/board|tasks`, the rail's Forces history list, the read-only reopen of finished runs and `Delete run` → soft-delete + worktree cleanup); P5.9 adds the scripted Phase 5 E2E smoke (`scripts/smoke/phase5_force_smoke.py` + `fake_force_llm.py` + `fake_github.py`, see `docs/TESTING.md`), closing Phase 5; P5.10 adds the **captain** (verifier) role and renames the ranks — **major** (was coordinator), **captain** (verifier), **private-N** (was worker-N) — with the captain's read-only `branch_diff` + `verify_report` tools and `force_runs.verdict` (migration 017).

1. Composer **Force** mode (or `/force <goal>`) → `POST /api/v1/force {workspace_id, goal, workers, budgets}`.
2. Go validates the workspace is a git repo with a clean tree, creates a `force_run` row, spawns a **Major** session (`major`) which sizes the goal into tasks and spawns N **Private** sessions (`private-1` … `private-N`, 1–8, default 3) plus a **Captain** session (`captain`, verifier).
3. Each private gets its own `git worktree` + branch `vibe/force-<run>/<private-N>` under `VIBE_DATA_DIR/force/<run>/worktrees`; private tools = the 7 locked tools scoped to its worktree + `board_post`, `board_read`, `force_wait`, `task_claim`, `task_complete`.
4. **Shared board:** append-only `VIBE_DATA_DIR/force/<run>/board.jsonl` (`{seq, agent, text, time}`) + `members.json`; `@name`/`@all` mentions route wake-ups; channel filters `ALL` / `DEFAULT` / `TOPIC`; `force_wait` wakes on `MENTIONS` / `ANYTHING` / `WORKING`.
5. **Live UI:** `GET /api/v1/force/:id/stream` (SSE) pushes roster status, token usage, board entries and per-worker diff summaries to the Force panel; `POST /api/v1/force/:id/message` and `/stop` steer or stop.
6. **Budgets:** per-private turn cap (also caps the captain), wall-clock timeout, token/cost ceiling (soft-warn at 80% → hard-stop), per-agent doom-loop breaker.
7. **Verification (captain):** after every private finishes (its worktree changes are auto-committed to its branch), the **Captain** runs read-only in the main workspace with `board_post`, `board_read`, `branch_diff` (review diff of one private branch or all of them) and `verify_report` (`pass` | `fail` + summary). `verify_report` records `force_runs.verdict`, posts `VERDICT: PASS|FAIL — <summary>` to the board mentioning `@major`, and emits a `run` event carrying the verdict. A captain failure is recorded on its roster card and does not fail the run.
8. **Apply:** the major consolidates (reading the captain's report); `POST /api/v1/force/:id/apply {worker_ids}` applies selected **private** branches into the main working tree as one snapshot (never auto-merge; conflicts return a report); the normal diff → PR flow follows. Runs persist in SQLite (`force_runs`, `force_members`, `force_board`, `force_tasks`) and re-open read-only.

### 4.6 Attachments flow
1. `POST /api/v1/sessions/:id/attachments` (multipart) → Go validates extension + declared MIME + magic bytes, size caps (2 MB text/code, 10 MB image), count (10/message) and quotas; text decoded UTF-8 (binary rejected); images decoded, downscaled to ≤1568 px, EXIF stripped.
2. Stored under `VIBE_DATA_DIR/attachments/<session_id>/<attachment_id>/` (outside the workspace — never in a diff/PR).
3. `POST /api/v1/chat` carries `{type:'data-attachment'}` references; Go resolves them within the same session, converts text to bounded context parts and images to vision parts only when the model supports vision; unknown model → vision disabled with an explanation.

### 4.7 Secrets flow
- First boot: Rust `keyring` (`apps/desktop/src-tauri/src/keyring.rs`) creates a random 32-byte master key in the OS keyring (`ai.climin.mothership-vibe`, override `VIBE_KEYRING_SERVICE`), stores its creation timestamp alongside, and passes the key to Go as the first stdin JSON bootstrap line at spawn (never env/argv/disk). Go seals secrets with AES-256-GCM (`internal/secrets/crypto.go`, envelope `iv:authTag:ciphertext` hex) behind `secrets.Store` (fail closed with `ErrNoMasterKey` when the keyring was unavailable). `GET /api/v1/system` reports `keyring.{available, master_key_created_at, encrypted_secret_count}`; the Tauri `keyring_status` command reports availability only.
- Provider API keys and GitHub PATs are submitted to Go → AES-256-GCM encrypted → stored in SQLite; the plaintext is never returned to the UI (masked readouts only).
- Settings shows keyring status (available/unavailable, master key created date, encrypted secret count).

### 4.8 Third-party services
| Service | Direction | Data |
| :--- | :--- | :--- |
| OpenAI-compatible LLM API (**Climin AI Gateway — default** · Fireworks Nexus · custom) | outbound HTTPS | chat completions, streamed tokens, tool calls, usage |
| GitHub REST API | outbound HTTPS | PR creation (`POST /repos/{owner}/{repo}/pulls`), PR history |
| `git remote` (push) | outbound (user's git config/credentials) | branch push with keyring PAT |
| `web_fetch` targets | outbound HTTPS (SSRF-guarded) | read-only URL content, framed as untrusted data |
| OS keyring (D-Bus Secret Service) | local | master key |

No telemetry, no analytics, no vendor login. Everything else stays on the machine.

---

### 4.9 Cockpit launch → mode start (planned — cockpit.md C0–C3)
1. `App.tsx` reads `app-view-store` (`view: 'cockpit' | 'workspace'`). On launch: Welcome Tour once (first run), then the Cockpit when `openCockpitOnLaunch` is on (default) or no session exists.
2. The Cockpit fetches `GET /providers` (connected state from `has_api_key`), the theme preference (`lib/theme.ts` → Velvet/Glacier), `GET /usage/summary?range=7d` (C2), `GET /sessions?limit=1` (Continue) and `GET /workspaces?limit=20` (folder step).
3. Chat: `POST /sessions {kind:"chat"}` → open. Code/Vibe: folder step (`pick_folder` → `POST /workspaces` if new) → `POST /sessions {kind:"code"|"vibe", workspace_id}`. No provider key → provider setup first, then the chosen mode.
4. The view switches to `workspace`; the Cockpit returns via the rail entry / "Go to Cockpit".

### 4.10 Vibe guided build (planned — vibe.md VB-0…VB-11)
1. VB-0: `POST /sessions {kind:"vibe", workspace_id}` → the orchestrator runs the **Vibe profile** (`internal/agent/profiles.go`): folder jail only, plan approval required, `ask_user` at "Ask a lot", plain-language summaries, checkpoints, commands only with a sandbox layer, Force hidden — all enforced in Go.
2. VB-2: Plan turns run read-only (every tool call evaluated as `read_only`), end with a structured plan → `data-plan` → `POST /sessions/{id}/plan/approve` stores the plan (`plans` table), switches the session to `build` and injects the approved plan into the dynamic prompt.
3. VB-11: `ask_user` pauses the run on a `questions` row, emits `data-question`, and resumes on `POST /questions/{id}/answer` (or marks it skipped/expired); answers feed the per-session decisions log.
4. VB-3: `POST /workspaces/{id}/preview/start` detects and starts the app (sandboxed, loopback, process-group kill), streams logs, and the inspector renders the iframe; "Fix this error" sends the log tail as a normal prompt.
5. VB-5/VB-7: `GET /workspaces/{id}/ship-review` runs the secret/dependency/audit checks (Go decides `blocked`); `POST /workspaces/{id}/github/device` + poll drives device login; `Save and share` wraps `pr.go`; zip export writes tracked files.
6. VB-6: `GET /sessions/{id}/checkpoints` + `POST /sessions/{id}/checkpoints/{cid}/restore` build on `snapshots.go` (`turn_snapshots.label`/`kind`).

---

## 5. State Management & Error-Handling Strategy

### 5.1 Frontend state management
- **Streaming chat state:** owned by `@ai-sdk/react` `useChat()` (messages, tool parts, `status`, `stop()`).
- **UI shell state:** lightweight React Context stores — `workspace-store` (open tabs, active workspace/session, inspector tab, overlays, `appMode`, provider/model/effort, permission mode), `session-store` (providers, sessions, streaming, compact handoff), `inspector-store` (diff, plan, file tree, telemetry fetches with per-resource request tokens), `force-store` (run, roster, board feed, budgets), `command-store` (command palette / quick open).
- **Server data:** typed `fetch` helpers in `lib/api.ts` with local React state; `collectPaginated` reads every page; latest-request tokens ensure stale responses never overwrite newer ones; offline marks capability unknown (fail closed).
- **Persistence:** `localStorage` for preferences (`mothership.*` keys, guarded reads/writes); per-session Document Canvas drafts; theme (`dark`/`light`/`system`).
- **No Redux, no heavy state library.**

### 5.2 Backend state management
- **Go:** SQLite is the source of truth; in-memory run registry holds active SSE streams, approval waiters and Force run goroutines with per-run mutexes; context cancellation aborts streams and kills tool process groups.
- **Python:** stateless request handlers; workflow runs isolated per request with explicit timeouts.
- **Rust:** managed state for sidecar handles (child PIDs, ports, tokens), restart counters and keyring availability.

### 5.3 Error-handling strategy
- **Standard API error envelope** (validated by `errors.schema.ts`):
  ```json
  { "error": { "code": "SANDBOX_VIOLATION", "message": "Path escapes workspace" } }
  ```
  Codes: `VALIDATION_ERROR` (400), `UNAUTHORIZED` (401), `NOT_FOUND` (404), `CONFLICT` (409), `SANDBOX_VIOLATION` (403), `POLICY_BLOCKED` (403), `RATE_LIMITED` (429), `INTERNAL_ERROR` (500).
- **Tool-level resilience:** a failing shell command, timeout, denylist hit or sandbox denial never crashes the stream — it returns a structured `blocked`/`error` tool result to the model so it can self-correct; the UI renders `EXIT n` / `BLOCKED` / `TRUNCATED` badges.
- **Stream recovery:** mid-stream provider errors emit an SSE `error` chunk; the UI shows an error toast (`role="alert"`), preserves the prompt in the composer for retry, and keeps session state in SQLite. Sidecar crash → Rust restarts (max 3 per 60 s) and the UI shows a retryable banner.
- **Diff/PR recovery:** stale or truncated reviews disable shipping; `409` triggers a fresh review; incomplete rollback is a distinct checkout-safety state that never fabricates identity or permits retry.
- **Force errors:** worker failure marks its card `failed` with `Retry worker`; budget hard-stop keeps partial results reviewable; apply conflicts return a conflict report and never leave a half-merged tree.
- **UI errors:** one live owner per failure (toast **or** inline alert, never both); field errors linked via `aria-describedby`; loading states reserve final size (no layout shift).

---

## 6. Naming Conventions & Code Style

### 6.1 Conventions
| Area | Rule |
| :--- | :--- |
| **Go** | `snake_case.go` files; exported `PascalCase`, unexported `camelCase`; interfaces end in `-er`; packages by responsibility (`agent`, `tools`, `policy`, `force`). `gofmt` + `go vet` + table-driven tests. |
| **Rust** | `snake_case.rs` modules; `PascalCase` types; `cargo fmt` + `cargo clippy -D warnings`; no business logic in the shell. |
| **Python** | `snake_case.py` modules; `PascalCase` classes; type hints everywhere; `ruff` + `pytest`. |
| **TypeScript** | `kebab-case.ts` libs, `PascalCase.tsx` components; strict mode, no `any`; Prettier (2-space, single quotes, semicolons) + ESLint. |
| **SQLite** | `snake_case` tables/columns, plural table names; migrations numbered `001_…`, `002_…` idempotent. |
| **Tool names & params** | Locked snake_case from PRD §5.1 C2: `list_files`, `read_file`, `write_file`, `search_code`, `run_command`, `git_diff`, `web_fetch`; Force tools `board_post`, `board_read`, `force_wait`, `task_claim`, `task_complete`. |
| **API JSON** | `snake_case` fields around SDK messages; camelCase only inside TypeScript types (mapped at the boundary). |
| **Env vars** | `VIBE_` prefix, `UPPER_SNAKE_CASE`. |
| **Force identifiers** | Run branch `vibe/force-<run>/<worker>`; tables `force_runs`, `force_members`, `force_board`, `force_tasks`. |
| **UI** | All interactive components use UI SDK primitives wrapped in `src/components/ui/`; DESIGN.md tokens only; animated components and motion from Animate UI (`@animate-ui/react` / Motion); icons only from Neat Icons (`@neaticons/react`); brand logos only from SVGL (`@svgl/<name>`); agent UI components from Affect UI (restyled to DESIGN.md); motion recipes from Transitions.dev adapted to DESIGN.md §4; optional vendor components (Astryx / Aceternity UI) only on request, restyled to DESIGN.md. |

### 6.2 Environment variables

| Variable | Set by | Default | Purpose |
| :--- | :--- | :--- | :--- |
| `VIBE_DATA_DIR` | Rust | `~/.local/share/mothership-vibe` | SQLite DB, attachments, Force state (worktrees, board, members) |
| `VIBE_CONFIG_DIR` | Rust | `~/.config/mothership-vibe` | Preferences |
| `VIBE_API_PORT` | Rust | random | Go sidecar loopback port (dev override) |
| `VIBE_API_TOKEN` | Rust | random per launch | Bearer token for the Go API (env + stdin) |
| `VIBE_AUTOMATION_PORT` | Rust (supervisor) | fixed random per launch | Python sidecar loopback port — allocated once, reused on restart (dev override) |
| `VIBE_AUTOMATION_TOKEN` | Rust (stdin bootstrap) / Developer env | random per launch | Bearer token for the automation sidecar — delivered over stdin (Go bootstrap JSON `automation_token`, Python stdin line `{"token": "..."}`), not process env; env is only the direct-dev fallback |
| `VIBE_AUTOMATION_URL` | Rust (supervisor) | `http://127.0.0.1:<port>` | Go → Python base URL (set by the supervisor when it spawns Go; empty disables the automation routes in direct dev runs) |
| `VIBE_AUTOMATION_BIN` | Developer | — | Override how the supervisor launches the automation sidecar (a standalone binary); otherwise `apps/automation-py/dist/vibe-automation` → bundled `vibe-automation` → `apps/automation-py/.venv/bin/python -m vibe_automation` |
| `VIBE_AUTOMATION_GO_URL` | Developer (dev/tests) | — | Python → Go callback base URL for workflow primitives (loopback http(s) only; empty = `agent()`/`call_tool()` answer `503 CALLBACK_UNAVAILABLE`). Not yet injected by the supervisor — the Go callback endpoint (docs/API.md §8.4) lands with the wiring slice |
| `VIBE_AUTOMATION_GO_TOKEN` | Developer (dev/tests) | — | Bearer token for the Go callback endpoint; required when `VIBE_AUTOMATION_GO_URL` is set, never logged |
| `VIBE_MASTER_KEY` | Rust (stdin) | keyring-created | 32-byte AES-256-GCM master key, stdin only, never env/argv/disk |
| `VIBE_SHELL_ENABLED` | Go (inherited env) / Settings | `false` | Deployment toggle for `run_command`; strict `true`/`false`; default off; reported by `GET /system` as `run_command_enabled` |
| `VIBE_SHELL_TIMEOUT_SECONDS` | Go (inherited env) / Settings | `60` | Per-call shell timeout (1–600) |
| `VIBE_SANDBOX_MODE` | Go (inherited env) / Settings | `auto` | `auto` (bwrap+Landlock+seccomp when available), `off`, or `bwrap`; `auto`/`bwrap` fail closed when bwrap is missing; engaged layers reported by `GET /system` as `shell.layers`. The bwrap sandbox has no network namespace (`--unshare-net`), a private tmpfs `/tmp`, and masks protected workspace paths (`.git/hooks`, `.git/config`, `.env*`, `.envrc`, `.gitconfig`, `hooks.json`) read-only |
| `VIBE_GITHUB_API_BASE` | Go (inherited env) | `https://api.github.com` | GitHub REST base URL for the PR shipper; tests and live smoke point it at a local fake GitHub server |
| `VIBE_GITHUB_PUSH_URL` | Developer (tests/smoke) | unset | Overrides the PR push target (default: canonical `https://github.com/<owner>/<repo>.git`); tests and live smoke point it at a local bare repository |
| `VIBE_DEV_ORIGINS` | Rust (debug builds only) / dev runner | unset | `1` = accept the Vite dev-server origins in CORS (`http(s)://localhost:5173`, `http://127.0.0.1:5173`); release builds allow only the Tauri custom protocol origins |
| `VIBE_FORCE_MAX_WORKERS` | Rust | `8` | Upper bound on parallel Force workers |
| `VIBE_FORCE_DEFAULT_WORKERS` | Rust | `3` | Default worker count in the composer |
| `VIBE_FORCE_WALL_CLOCK_SECONDS` | Rust | `1800` | Force run wall-clock timeout |
| `VIBE_FORCE_TOKEN_CEILING` | Rust | `2000000` | Per-run token ceiling (soft-warn 80% → hard-stop) |
| `VIBE_DEFAULT_PROVIDER_URL` | Rust | `https://api.climin.ai/v1` | First-boot default provider base URL (Climin AI Gateway) |
| `VIBE_DEFAULT_MODEL` | Rust | `climin/code-fast` | First-boot default model id (Climin Code Fast profile) |
| `VIBE_LOG_LEVEL` | Rust | `info` | `debug` \| `info` \| `warn` \| `error` |
| `VIBE_KEYRING_SERVICE` | Rust | `ai.climin.mothership-vibe` | Keyring service name |
| `VIBE_DEV` | Developer | unset | `1` = dev paths (run Go/Python from source, load Vite dev server) |
| `VIBE_WEB_DIST` | Developer | built `apps/web/dist` | SPA assets directory |
| `VIBE_API_BIN` / `VIBE_AUTOMATION_BIN` | Developer | bundled resources | Sidecar binary paths |

**Default AI provider — Climin AI Gateway.** First boot seeds `prov_climin` as the default provider (`is_default = 1`): base URL `https://api.climin.ai/v1`, default model `climin/code-fast`, API key format `clm_live_…` (stored encrypted, never returned). Climin exposes OpenAI-compatible `/v1/chat/completions` and `/v1/models` (plus an Anthropic protocol, unused by v1) behind one key; its three curated coding profiles are `climin/code-fast`, `climin/code-balanced` and `climin/code-reasoning`. Fireworks Nexus (`https://api.fireworks.ai/inference/v1`, model `auto`) and Custom remain available presets.

Rules: env is parsed and validated at startup (Go `config`, Python `pydantic-settings`, Rust `std::env`); invalid values fail closed with a clear message. Secrets (`VIBE_API_TOKEN`, `VIBE_AUTOMATION_TOKEN`, `VIBE_AUTOMATION_GO_TOKEN`, `VIBE_MASTER_KEY`) are never logged or written to files; the Rust supervisor delivers the per-launch sidecar bearer tokens over stdin (the Go bootstrap line and the Python stdin line) so they do not sit in `/proc/<pid>/environ`. A launch with `VIBE_STDIN_LIVENESS=1` fails closed when the bootstrap is missing, malformed or times out without a valid token (≥ 16 chars). Only the first boot uses provider defaults; existing provider settings survive restarts.

---

## 7. Scalability & Performance Notes

- **Desktop scale, not server scale.** One user, a handful of workspaces, sessions up to tens of thousands of messages. The design optimizes for startup, streaming latency and memory, not horizontal scaling.
- **SQLite tuning:** `PRAGMA journal_mode=WAL; PRAGMA busy_timeout=5000; PRAGMA synchronous=NORMAL;` — concurrent session reads never block stream writes. FTS5 virtual table for session search. Indexes on `(workspace_id, updated_at)` for sessions, `(run_id)` for messages/tool_calls, `(force_run_id)` for force tables.
- **Streaming latency:** Go writes SSE chunks through `http.Flusher` immediately as provider deltas arrive (no buffering); first-token overhead target < 150 ms over provider latency; the webview's `ReadableStream` consumes incrementally (verified in the M0 WebKitGTK spike).
- **Memory footprint:** idle target < 250 MB (Rust shell ~30 MB + Go sidecar ~20 MB + Python sidecar ~40 MB + WebKitGTK webview); Go binary ~15 MB thanks to pure-Go SQLite; Python binary ~15–30 MB via PyInstaller; install < 200 MB.
- **Cold start:** sidecars start in parallel; Rust health-polls both; first interactive target < 3 s. Lazy-init heavy services (SQLite migrations, provider model cache) on first use where possible.
- **Force concurrency:** worker count capped at 8 (default 3) via a semaphore; each worker is a goroutine with its own context, worktree and token budget; a shared per-run token/cost meter enforces the ceiling; wall-clock timer stops the run; finished worktrees are cleaned up (branches kept for apply until run is discarded).
- **Tool caps protect memory and context:** `read_file` 500 lines / 50 KB, `search_code` 5 s / 50 matches, `run_command` 20 KB stdout/stderr, `git_diff` 50 KB, `web_fetch` 2 MB raw / 50 KB output; old bulky tool outputs are pruned before summarization; `/compact` bounds long sessions.
- **Context engineering:** static system prompt prefix (instructions + tool specs) separated from dynamic block (cwd, git status, date) to maximize provider prompt-cache hits; bounded `AGENTS.md` hierarchy injection with live reload.
- **DB write path:** synchronous prepared statements in Go are fast enough; batch tool-call writes per step; use transactions for multi-row updates (message + run + tool_calls).
- **Frontend:** Vite code-splitting for inspector panels, the command palette and modals, virtualized feed if message counts grow (plain windowing by turn), memoized Markdown rendering, coalesced `requestAnimationFrame` + `ResizeObserver` for sticky auto-scroll, Animate UI / Motion animation limited to transform and opacity, no external font/CDN requests (CSP `default-src 'self'`).
- **Security scales down, not up:** every request passes loopback + Host + timing-safe token checks; path-jail resolution uses `filepath.EvalSymlinks` + prefix check; `run_command` kills the whole process group on timeout/abort; env scrubbing strips `VIBE_*`, provider keys, PATs and SSH agent variables from child processes.

---

## 8. Architecture Decisions & Trade-offs

| Decision | Alternative considered | Why this one |
| :--- | :--- | :--- |
| Tauri 2 + thin Rust shell spawning Go/Python sidecars | Electron + Node server (Mothership Code as-is); pure Rust rewrite | Locked product decision: Rust native + Go API + Python automation; keeps the web UI and contracts while giving a native footprint |
| Loopback HTTP + bearer token between webview and sidecars | Electron IPC; Unix domain sockets | Reuses the existing SPA HTTP client and `useChat` streaming with zero protocol rewrite; loopback + token is the simplest auditable boundary |
| AI SDK UI Message Stream SSE emitted by Go | Custom SSE protocol + custom React hooks | Keeps `@ai-sdk/react`'s `useChat`, tool-part rendering and abort semantics unchanged; fallback path exists if golden tests fail |
| `modernc.org/sqlite` | `mattn/go-sqlite3` (cgo) | No cgo → trivial static cross-compile and packaging; performance is ample at desktop scale |
| Python sidecar for `/next` and Force workflow primitives | Go-only automation; Rust-embedded Python | Python is the right tool for scripting workflows; FastAPI + PyInstaller is simple and isolated |
| Local folders as workspaces, no login | Clone-into-app like Mothership Code; JWT login | Desktop users work on local repos; the OS user is the auth boundary; removes login and clone complexity |
| Force worktrees under XDG state dir | Worktrees inside the repo; in-memory branches | Keeps the user's working tree untouched; easy cleanup; avoids nested-worktree confusion |
| Static/dynamic prompt split | Single monolithic system prompt | Provider prompt-cache hits lower cost and latency on every turn |
| Kernel sandbox layers optional (`auto`) | Always-on bwrap | Some kernels lack user namespaces; report which layer engaged and degrade with a visible warning rather than refusing to run |

---

## 9. Verification Strategy (summary — details in `docs/TESTING.md`)

- **Go:** table-driven unit tests for sandbox (traversal, denylist, caps, env scrub), policy ruleset, stream emitter golden files, migrations (`foreign_key_check`), Force board/worktree/budget logic.
- **Python:** pytest for the PLAN.md parser against real fixtures and workflow primitives.
- **Web:** Vitest for stores, diff-review state machine, token contrast assertions (`theme-tokens.test.ts`).
- **E2E:** launch the packaged app, drive the window with the `agent-desktop` CLI (open folder, chat turn, approval, diff→PR, `/next`, Force run, revert, restart persistence) and capture screenshots for visual checks.
- **Security spot-checks:** untokened/wrong-Host requests rejected; loopback-only bind; path traversal and `.git`/`.env` writes blocked; `rm -rf /` and `sudo` denied; SSRF blocklist intact; master key never appears in env/argv/logs.

---

## 10. Planned Architecture — Cockpit & Vibe Mode (`cockpit.md`, `vibe.md` — not yet built)

The specs in [cockpit.md](cockpit.md) and [vibe.md](vibe.md) are binding for PLAN Phase 7. This section records the architectural additions they imply; nothing here exists until its slice is checked off.

| Area | Planned addition | Spec |
| :--- | :--- | :--- |
| Session kinds | `sessions.kind` gains `vibe` via a table-rebuild migration (`CHECK` change; `PRAGMA foreign_key_check`; idempotent); `SESSION_KINDS` in `packages/shared` gains `vibe` | vibe.md VB-0 |
| Agent profiles | `internal/agent/profiles.go`: Chat / Code / Vibe profiles (prompt block, tool set, permission mode, allowed modes, ask level, summary style, step limits); the orchestrator takes a profile — no mode-name branching elsewhere | vibe.md VB-0 |
| Tools | 8th tool `ask_user` (`internal/tools/ask_user.go`, `packages/shared` schema); updates every 7-tool statement when built | vibe.md VB-11 |
| Stream chunks | `data-summary` (VB-1), `data-plan` (VB-2), `data-question` (VB-11), budget warning/stop chunks (VB-8) — same `{"type":"data-…","data":…}` shape as `data-run`/`data-telemetry`/`data-approval` | vibe.md VB-1/2/8/11 |
| Tables (new) | `plans` (id, session_id, version, status, json, created_at); `questions` (id, session_id, run_id, tool_call_id, payload, status pending/answered/skipped/expired, answer, created_at, answered_at); `turn_snapshots.label` + `kind` (`auto`/`manual`/`plan_step`) | vibe.md VB-2/6/11 |
| Services (Go) | `usage.go` (`GET /usage/summary`, `DELETE /usage`, retention over `runs` — no new `runs` columns needed), `plans.go`, `questions.go`, `preview.go` (detect/start/supervise preview; sandbox loopback test first), `safety.go` (secret scan, dependency check, audit findings), `github_login.go` (device flow, token encrypted like provider keys) | cockpit.md C2; vibe.md VB-2/3/5/7/11 |
| API routes | `GET /api/v1/usage/summary?range=24h|7d|30d|all`, `DELETE /api/v1/usage`, `POST /api/v1/sessions/{id}/plan/approve`, `POST /api/v1/questions/{id}/answer`, preview start/stop/logs, `GET /workspaces/{id}/ship-review`, GitHub device login routes, `GET /sessions/{id}/checkpoints` + restore, `POST /sessions/{id}/convert` (vibe → code) | docs/API.md §15 (planned) |
| Settings | `app_settings`: usage retention, ask level (Code mode; Vibe fixed "Ask a lot"), per-run question cap, per-session budget; preference `openCockpitOnLaunch` in `mothership.preferences` | cockpit.md C1/C2; vibe.md VB-8/11 |
| CSP | VB-3 adds `frame-src http://127.0.0.1:*` for the preview iframe (iframe `sandbox`, loopback only) | vibe.md VB-3 |
| UI | `app-view-store`, `CockpitPage` + `components/cockpit/`, `SummaryCard`, `PlanCard`, `QuestionCard`, `TimelinePanel`, `PreviewPanel`, `ShipChecklist`, `IdeaStart`, `PlanProgress`, `VibeWelcomeDialog`, `ConnectGitHubDialog`, `glossary.ts`, Settings → Usage / Vibe sections | cockpit.md C0–C3; vibe.md VB-0…VB-11 |
