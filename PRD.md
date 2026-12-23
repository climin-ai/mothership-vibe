# PRD — Mothership Vibe

**Product:** Mothership Vibe — Linux desktop AI coding agent with a multi-agent force
**Sibling:** Mothership Code (self-hosted VPS web app, [climin-ai/mother-ship-code](https://github.com/climin-ai/mother-ship-code))
**Repository:** [climin-ai/mothership-vibe](https://github.com/climin-ai/mothership-vibe)
**Status:** v0.1 — MVP definition
**Owner:** Product (Climin AI) · **Last updated:** 2026-12-19

---

## 1. Problem Statement

Linux developers who want an AI coding agent currently choose between:

1. **Terminal-only agents** — powerful but opaque: no structured diffs, no visual context telemetry, no persistent sessions, and approvals are easy to misread.
2. **Self-hosted web apps (like Mothership Code)** — excellent for a VPS, but they clone repositories into server-side workspaces. Your real projects live on your laptop/workstation, with your local toolchain, your local git credentials and your own files.
3. **Cloud IDEs / Electron agents** — heavy, subscription-bound, telemetry-heavy, and none of them are built for a Linux desktop-first workflow.

None of them give a Linux developer a **native, local-folder-first desktop agent** that:

- works directly on any folder on the machine, with real OS-level safety (kernel sandbox, permission rules, per-turn undo),
- streams a live, inspectable agent canvas (tools, diffs, tokens/s, context ring),
- ships changes to GitHub PRs in one click,
- and can **run a team of agents in parallel** on one goal — a major that splits work, privates that execute in isolated git worktrees, a captain that verifies their branches, and a shared board so the human can watch and steer.

**Mothership Vibe** is that app: the desktop sibling of Mothership Code, rebuilt as a polyglot native app (Tauri 2 + Go + Python + React/UI SDK) for Linux, with a multi-agent force at the core of the MVP.

---

## 2. Target Users & Personas

### Persona 1 — Maya, the solo indie developer on Arch/CachyOS
- 27, full-stack, runs a rolling-release Linux desktop, lives in the terminal and VS Code.
- Wants an agent that opens her project folder directly, edits with visible diffs, and opens a PR on GitHub without leaving the desktop.
- Cares about: speed, small install footprint, no account/login, BYO API key (**Climin AI Gateway by default**, or Fireworks/OpenRouter/any OpenAI-compatible), keyboard-first UI, sleek dark-first theme with a light twin.
- Pain: terminal agents are hard to audit; cloud IDEs want her code on someone else's machine.

### Persona 2 — Arun, the privacy-conscious senior backend engineer
- 35, works on proprietary repos, self-hosts everything, has a strong opinion on sandboxing.
- Wants: local-only data, secrets in the system keyring, shell commands confined by bubblewrap/Landlock/seccomp, explicit allow/ask/deny rules, per-turn snapshot + revert before anything touches his working tree.
- Pain: agents that run arbitrary shell commands as his user with no containment; no way to undo an agent turn.

### Persona 3 — Lena, the tech lead running spec-driven work
- 31, maintains a multi-package repo with a `PLAN.md` roadmap; she wants the agent to execute the next unchecked slice, and for bigger slices, to fan out a **team of agents** on independent parts and merge the results.
- Wants: `/next` automation, force mode (a major, a captain verifier and privates in isolated worktrees), a live board of who is doing what, cost/token visibility per agent, and a final combined diff to review before PR.
- Pain: single-agent context windows run out; parallel work happens in her head, not in the tool.

### Persona 4 — Sam, the idea-first builder (Vibe coder)
- Builds apps by talking to AI; may not read code, rarely reads diffs, and is afraid of breaking things or leaking something.
- Wants: working results, plain words, a guided path from idea to plan to a running app, and an easy undo. No git or token knowledge needed.
- Wants to: open the app and pick Chat, Code or **Vibe** from the landing **Cockpit**; approve a plain-language plan before any code is written; answer a few multiple-choice questions instead of having the agent guess; see the app running in a preview; restore any earlier point with one click; ship without leaking keys.
- Pain: developer tools assume git, diffs and permissions; one wrong click feels irreversible.
- Full specification: [vibe.md](vibe.md) (Vibe Mode, VB-0…VB-11) and [cockpit.md](cockpit.md) (the Cockpit landing dashboard).

---

## 3. Goals & Non-Goals

### Goals (MVP)
- **G1 — Local-folder-first:** open any directory on the machine as a workspace in ≤ 2 clicks; no clone-into-app flow required.
- **G2 — Trustworthy agent:** 7 + `ask_user` locked tools with the same safety contracts as Mothership Code, plus desktop-grade containment (permission ruleset, kernel sandbox for shell, env scrubbing, per-turn snapshot + revert).
- **G3 — Multi-agent force:** one user prompt can launch a major + N privates executing in parallel in isolated git worktrees with a shared append-only board, and a captain verifier that posts a pass/fail report before the human reviews; the human sees live progress and can message/stop any agent.
- **G4 — Original desktop design system:** the **Vibe Shell** per DESIGN.md ("Sleek Pro" — Carbon dark and Slate light palettes, one primary accent, keyboard-first command palette) designed from scratch for this desktop app and rendered natively via Tauri/WebKitGTK on **UI SDK** (`@ui-sdk/react`) components. No Mothership Code visual design is reused.
- **G5 — Review changes:** inspect a snapshot-bound diff and decide whether to keep or revert the changes. PR creation remains available through the Go API.
- **G6 — Automation:** `/next` executes the next unchecked `PLAN.md` slice via the Python automation sidecar.
- **G7 — No accounts, no telemetry:** single-user desktop app; secrets encrypted at rest, master key in the OS keyring; no data leaves the machine except model API calls and explicit `web_fetch`/git push.

### Non-Goals (MVP)
- Multi-user, teams, or remote collaboration.
- Cloud hosting, VPS deployment, Docker/Caddy.
- Windows/macOS builds (Linux only; keep code portable but don't ship/test other OSes).
- Browser automation, computer-use / OS actuation.
- Mobile or web-hosted version.
- Auto-update infrastructure (manual releases for MVP).
- Full LSP / autocomplete editor (the agent writes code; the UI reviews it).
- Non-OpenAI-compatible provider SDKs (no native Anthropic/Bedrock/Vertex clients in MVP; use an OpenAI-compatible gateway).

---

## 4. Locked Constraints (from product decisions)

| Layer | Locked choice |
| :--- | :--- |
| Shell | **Tauri 2** — Rust native layer (window, lifecycle, dialogs, keyring, sidecar supervision, notifications, tray) |
| API / agent backend | **Go** sidecar binary (`modernc.org/sqlite`, pure Go) |
| Automation | **Python** FastAPI sidecar (workflow primitives: `agent()`, `parallel()`, `pipeline()`, `phase()`, `call_tool()`), PyInstaller binary |
| UI | React + Vite + Tailwind + shadcn-style wrappers over **UI SDK** ([ui-sdk.dev](https://ui-sdk.dev/): `@ui-sdk/core`, `@ui-sdk/react`) + `@ai-sdk/react` (`useChat`); DESIGN.md tokens |
| Icons | **Neat Icons** ([neaticons.com](https://neaticons.com/), `@neaticons/react`) — Rounded Line default on the 24px grid; free-edition icons until a license is added |
| Animated components & motion | **Animate UI** ([animate-ui.com](https://animate-ui.com/), `@animate-ui/react` + `@animate-ui/cli`, built on Motion) — animated primitives and components, `AnimateUIProvider` pace control |
| Brand logos | **SVGL** ([svgl.app](https://svgl.app/), MIT) via its shadcn registry (`@svgl/<name>`) — brand marks only; UI icons stay Neat Icons |
| Agent UI components | **Affect UI** ([affectui.com](https://www.affectui.com/)) — agent-specific components (chat composer, response stream, reasoning summary, tool call card, approval card, token budget, context window, model picker, trace waterfall, agent crew/fleet), restyled to DESIGN.md; free items first, Pro needs a licence |
| Motion recipes | **Transitions.dev** ([transitions.dev/library.html](https://transitions.dev/library.html)) — CSS/React transition recipes incl. agent states (thinking states, reasoning stream, streaming text); free skill `npx skills add Jakubantalik/transitions.dev`; Pro recipes need a plan; DESIGN.md §4 wins on conflicts |
| Optional component sources | **Astryx** ([astryx.atmeta.com](https://astryx.atmeta.com/), Meta, MIT) and **Aceternity UI** ([ui.aceternity.com](https://ui.aceternity.com/)) — used only if a needed component is not covered by UI SDK + Animate UI + Affect UI, on request, restyled to DESIGN.md tokens |
| Contracts | Zod schemas in `packages/shared` (copied from Mothership Code) as the API/tool contract reference |
| Auth model | No login screen — loopback-only sidecars with per-launch bearer tokens generated by Rust |
| Tools | Locked 7 + `ask_user`: `list_files`, `read_file`, `write_file`, `search_code`, `run_command`, `git_diff`, `web_fetch`, `ask_user` (VB-11) |
| Workspaces | Open local folders (no GitHub clone flow in MVP) |
| Data | XDG dirs (`~/.local/share/mothership-vibe`, `~/.config/mothership-vibe`) |

> **UI development rule:** all interactive components use UI SDK primitives (`@ui-sdk/react/*`) wrapped in `src/components/ui/`; animated components and motion come from Animate UI (`@animate-ui/react` / Motion); icons come from Neat Icons; brand logos come from SVGL. Agent-specific components may start from Affect UI; when a component is not covered, an Astryx or Aceternity UI component may be used on request. Every vendor component is restyled to DESIGN.md. No competing component, icon or animation libraries.

> **Language ownership rule:** the per-language ownership table and the hard boundary rules are **binding** and live in [languages.md](languages.md). The quick split: Rust handles the OS, Go handles the brain, Python handles scripting and analysis, TypeScript handles pixels. `pnpm lint` runs `scripts/check-languages.mjs`, which enforces the statically checkable rules.

---

## 5. Core Features

### 5.1 MVP — Must-have (shippable release)

#### A. Desktop shell & lifecycle
- A1. Tauri 2 window loading the SPA; single-instance lock.
- A2. Rust sidecar supervisor: spawns Go (+ Python) sidecars on random loopback ports, tokens via env/stdin (never argv), health wait, stdin liveness pipe, bounded crash restarts (3 per 60 s), kill on exit.
- A3. Loopback request triage on every sidecar request: loopback peer + exact `Host` header + timing-safe bearer token.
- A4. Login-shell environment capture at startup (so `git`, `rg`, `node` resolve when launched from a GUI launcher).
- A5. Native menu bar (File/Edit/View/Window/Help with Edit/View wrappers and zoom shortcuts), desktop notifications on run completion / PR created, tray icon.

#### B. Workspaces (local folders)
- B1. "Open Folder" via native picker → registered as a workspace (absolute path, must be an existing directory); workspace switcher at the top of the rail panel and the workspace list below it.
- B2. Workspace details include the path, Git branch, changed-file count and `PLAN.md` slice queue.
- B3. Remove workspace from the app (does not delete files).

#### C. Agent core (single agent)
- C1. Streaming agent loop against any OpenAI-compatible provider — **Climin AI Gateway is the default** (`https://api.climin.ai/v1`, routing profiles `climin/code-fast`, `climin/code-balanced`, `climin/code-reasoning`), plus Fireworks Nexus and custom base URL + key — with live text, reasoning, tool-call cards, `tok/s` pill and context ring.
- C2. The **7 + `ask_user` locked tools** with Mothership Code safety contracts (`ask_user` — [vibe.md](vibe.md) VB-11 — is the eighth tool, excluded from approvals/doom-loop/step limit):
  - `list_files` (depth-limited, ignores `.git/`, `node_modules/`)
  - `read_file` (path-jail, 500 lines / 50 KB cap)
  - `write_file` (blocks `.git/`, `.env*` outside allowlist)
  - `search_code` (`rg`, 5 s timeout, 50-match cap)
  - `run_command` (denylist, configurable timeout, 20 KB caps, process-group kill; **off by default**)
  - `git_diff` (read-only, 50 KB cap)
  - `web_fetch` (SSRF blocklist + pinned DNS, hop-by-hop redirect checks, 2 MB raw / 50 KB output caps, untrusted-data framing)
- C3. System prompt builder: static/dynamic split (prompt-cache friendly), bounded `AGENTS.md` hierarchy injection with live file-watch reload.
- C4. Context management: prune old bulky tool outputs before summarization; `/compact` handoff; transcript `.md`/`.json` export.
- C5. Per-turn git snapshot + **Revert this turn**; turn diff display.
- C6. Session persistence (SQLite, WAL) + FTS5 session search in the rail panel.
- C7. Attachments: text/code and images (vision-gated by model), session-scoped storage outside the workspace, size caps, magic-byte validation.

#### D. Multi-agent force (MVP — major + captain + privates)
The team follows a Force rank structure: the **major** (coordinator) plans and consolidates, each **private** (worker) executes in its own worktree, and the **captain** (verifier) reviews the privates' branches and posts a pass/fail report before the human reviews. Board handles are `major`, `captain` and `private-1` … `private-N`.
- D1. **Force launch:** user picks "Force" mode (or invokes `/force <goal>`) in a workspace; app spawns a **Major** session (`major`) that sizes the work into tasks, spawns **N Privates** (`private-1` … `private-N`, configurable 1–8, default 3) and a **Captain** session (`captain`).
- D2. **Isolated worktrees:** each private runs in its own `git worktree` (branch `vibe/force-<run>/<private>`) under the app's XDG state dir; the main working tree is never touched by privates.
- D3. **Shared board:** append-only `board.jsonl` (`{seq, agent, text, time}`) + `members.json` roster per force run; supports `@name` / `@all` mentions, channel filters (ALL / DEFAULT / TOPIC), and a `force_wait` tool (wake on MENTIONS / ANYTHING / WORKING).
- D4. **Private tools:** the same 7 + `ask_user` base registry scoped to the private's worktree + board messaging tools (`board_post`, `board_read`, `force_wait`) + task lifecycle (`task_claim`, `task_complete`).
- D4a. **Captain verification:** after the privates finish (and before the major consolidates), the captain runs read-only in the main workspace with `board_post`, `board_read`, `branch_diff` (the review diff of one private branch, or of every private branch) and `verify_report` (verdict `pass` | `fail` + summary). `verify_report` stores the run's `verdict` and posts the pass/fail report to the board mentioning `@major`; a captain failure is recorded on its roster card and does not fail the run.
- D5. **Live force panel** in the UI: roster with status (idle/working/waiting/done/failed), role badges (Major, Captain, Private), per-agent token usage, board feed with `@mention` graph, the captain's verdict, per-private diff summary, stop/steer controls (message an agent, stop an agent, stop the force).
- D6. **Budgets and guardrails.** Enforce worker count, turn and wall-clock limits and the loop breaker. Provider quota exhaustion stops a run with `PROVIDER_LIMIT`. Continue reuses the existing worktrees.
- D7. **Merge & review:** when privates finish and the captain has verified their branches, the major produces a combined summary; the UI shows a per-private diff + a merged-candidate diff; user can **apply selected private branches** into the main working tree (as one snapshot) and then review the resulting diff. Nothing merges automatically.
- D8. **Persistence:** force runs, members, board entries and member transcripts stored in SQLite; a finished force can be re-opened read-only.

#### E. Permissions, safety & policy
- E1. Four permission modes in the composer: **Folder Jail** (default), **Read-Only**, **Extended Path**, **Full Disk** — with the approval contract from Mothership Code (`docs/API.md` §3.6 pattern).
- E2. Declarative **ruleset engine**: `allow | ask | deny` wildcard rules per tool/resource, prefix rules for shell (`run_command:git *`), built-in guards (`*.env` / `*.env.*` → ask, `*.env.example` → allow), `external_directory` check, user-visible `doom_loop` prompt.
- E3. **Shell sandbox layers** (opt-in per workspace, default on where available): bubblewrap + Landlock + seccomp-bpf around `run_command`; child-process env scrubbing (strip API keys, PATs, `MOTHERSHIP_*`, SSH agent vars); report which layer engaged.
- E4. Lifecycle hooks (shell commands from `hooks.json`, 30 s timeout, JSON stdin/stdout): `SessionStart`, `PreInvocation`, `PostInvocation`, `PreToolUse` (can block/rewrite), `PostToolUse`, `Stop`.
- E5. Secrets: provider keys and GitHub PAT encrypted at rest (AES-256-GCM); master key in the OS keyring, created on first boot; never exposed to tools.

#### F. Providers & models
- F1. Provider manager with Climin AI Gateway as the default, Fireworks Nexus, 25 presets and custom provider setup. Support credential replacement and removal, live discovery, catalog refresh and pricing filters.
- F2. Start with provider-default reasoning, offer advertised levels and show supported inputs and a context meter when the catalog supplies the data.

#### G. Modes & UI (Code Mode + Chat Mode + Vibe Mode) + the Cockpit
- G1. **Vibe Shell** per DESIGN.md. A full-height sidebar and main canvas share a hairline divider. The composer shows context usage beside Send or Stop.
- G2. **Three modes** share the engine. Code uses workspace tools, Chat is repo-free, and [Vibe](vibe.md) requires a workspace, folder jail and an approved plan before building. VB-3 through VB-11 remain planned.
- G3. Composer modes: Build, Plan, Run /next, Ask, **Force**; slash commands, `@file` mentions, `#skills` placeholder (V2), `!shell`.
- G4. All interactive components built on UI SDK primitives, styled to DESIGN.md ("Sleek Pro": Carbon dark + Slate light palettes, DM Sans + JetBrains Mono, one primary accent, Neat Icons icons, SVGL brand logos, Animate UI motion).
- G5. Welcome tour (desktop copy) + Settings (provider, shell toggle, timeout, extended paths, keyring status).
- G6. Keyboard-first command surface: `Ctrl+K` command palette (commands, sessions, workspaces), `Ctrl+P` quick open (files), plus the DESIGN.md §6.7 shortcut map.

#### H. Diff & PR shipping
- H1. Snapshot-bound diff review (`GET /workspaces/:id/diff`, 250 KB preview cap, lockfile collapse, full-hash snapshot binding).
- H2. The Go API supports snapshot-bound branch creation, commit, push, GitHub PR creation and history. The desktop Changes card focuses on review and discard.

#### I. Python automation sidecar (`/next`)
- I1. FastAPI sidecar on loopback with bearer token; workflow primitives (`agent`, `parallel`, `pipeline`, `phase`, `log`, `call_tool`).
- I2. `/next` workflow: parse `PLAN.md` checkboxes → first unchecked slice → prompt → run agent turn → mark complete. Attached `PLAN.md` files remain inert.
- I3. Packaged as a PyInstaller sidecar binary.

#### J. Packaging & distribution
- J1. **Locked Zvirox release policy:** every `v*` tag ships exactly three native x86_64 packages built by `nfpm` from one manifest (`packaging/nfpm.yaml`) — `.deb`, `.rpm` and `.pkg.tar.zst` (Arch / CachyOS) — plus `SHA256SUMS`; desktop entry + icons; AppImage, Flatpak, Snap, plain tarballs and AUR/PKGBUILD are retired.
- J2. Releases are published by the shared reusable workflow `zvirox/release-workflows/.github/workflows/linux-release.yml` (recipe: `recipes/mothership-vibe/`): tag ↔ manifest version parity plus clean-container install / `ldd` / desktop / `--version` / remove checks on Ubuntu 22.04/24.04, Fedora and Arch.
- J3. E2E smoke test of the packaged app driven by the `agent-desktop` CLI.

### 5.2 V2 — Should-have

> [Future requirements](future-requirements.md) records the design decisions for FR-1 through FR-3. [PLAN.md](PLAN.md) owns the only task queue.

- V2.1 **Force upgrades:** Narrator (live overview writer) + Monitor (stall detector) roles; multi-machine remote boards; battle mode (A/B model arms in isolated worktrees); configurable worker strategies per force.
- V2.2 **Extensibility.** Phase 15 covers skills under V2.21. The MCP package exists, but runtime integration remains gated by HD-8. See [MCP](docs/MCP.md).
- V2.3 **Subagent tool** for the single-agent mode (spawn child session with `inherit | branch | share` workspace, `send_message`, wait) — distinct from force.
- V2.4 **Local network proxy** with domain allowlist + credential brokering for sandboxed `run_command`.
- V2.5 **Guardian-style auto-approval reviewer** (deterministic vetting + LLM judge) to reduce approval fatigue.
- V2.6 **`models.dev` catalog** for live capabilities, pricing and context windows; per-model request transforms.
- V2.7 **LSP client tool** (diagnostics, symbols, references) for edit verification.
- V2.8 **Scheduled automations** (cron/one-shot) running in the Python sidecar; background daemon mode.
- V2.9 **Cross-session memory** (`MEMORY.md` injection + consolidation of past sessions).
- V2.10 **Auto-update** (Tauri updater against GitHub Releases).
- V2.11 **`apply_patch` / `update_plan` tools** (if the 7 + `ask_user` tool lock is relaxed) + **`ask_user`** interactive question tool (built as [vibe.md](vibe.md) VB-11 — the eighth locked tool).
- V2.12 **Session import** from other agents / Markdown transcripts.
- V2.13 **Vibe Mode & the Cockpit** (C0–C3 and VB-0–VB-4, VB-6, VB-8, VB-11 built, remaining slices in Phase 7): the Cockpit landing dashboard ([cockpit.md](cockpit.md) C0–C3) and Vibe Mode ([vibe.md](vibe.md) VB-0…VB-11) — the third session kind and guided profile (VB-0), plain-language summaries and risk labels (VB-1), enforced Plan mode with approval (VB-2), run & preview (VB-3), idea-to-plan interview (VB-4), safety review before shipping (VB-5), undo timeline (VB-6), easy shipping via GitHub device login (VB-7), cost & loop control (VB-8), explain mode (VB-9), screenshot-to-UI (VB-10) and `ask_user` questions (VB-11).
- V2.14 **Hardening (Phase 8).** Apply HD-1 through HD-7 and HD-9 to Git, previews, provider requests, citations, release controls, documentation and CI. HD-8 gates all MCP wiring.
- V2.15 **Model Orchestration, Verification & Evaluation (Phase 9).** Opt-in Code sessions can plan, execute, independently verify and judge the result, then offer a reviewed lesson. Models can share roles with separate contexts. Explicit Force runs reuse the Major, Privates and Captain. Freeze criteria before execution, allow up to two automatic corrections, report evidence for human review and disclose fallback providers. Keep single-model defaults. Phase 12 handles lesson approval and storage.
- V2.16 **Themes (Phase 10).** Generate, validate and share accessible themes while retaining the built-ins and reduced-motion controls.
- V2.17 **Document search (Phase 11, FR-1).** Index approved project documents locally, cite passages and support optional hybrid retrieval with explicit consent for remote processing.
- V2.18 **Force workflows (Phase 12, V2.9).** Request human input, propose memory edits for approval, resume checkpointed work and supervise runs. Narrator and Monitor remain deferred.
- V2.19 **Terminal client (Phase 13).** Use the same sidecar contracts and permissions for interactive and noninteractive work. Remote handoff remains deferred.
- V2.20 **Browser support (Phase 14).** Separate human preview from approved browser actions and screenshot verification. Runtime and tool integration require a decision before implementation.

The binding local specs are `HARDENING.md` and `advance-features.md`. See [PLAN.md](PLAN.md) for dependencies and delivery status. These entries do not change current API contracts or authorize dependencies.
- V2.21 **Offline skills (FR-3).** Load reviewed, pinned bundles with license notices and requirement checks. Go routes up to three eligible skills per turn without requiring Node. Scan first-party and third-party content equally. Updates require a fresh scan and user approval.
- V2.22 **Plugin isolation decision (FR-2).** Compare the marketplace use case with skills and sandboxed MCP. Only approve a WASM implementation when explicit capabilities, bounded execution or portability justify another runtime.

### 5.3 Later — Nice-to-have

- L1. General OS actuation remains deferred. Browser-only verification moved to V2.20.
- L2. Voice input / narration, generative UI widgets, artifact review workflows.
- L3. Team/remote collaboration RPCs, shared boards across machines, participant presence.
- L4. Windows/macOS builds.
- L5. Marketplace distribution and plugin UI remain deferred. V2.22 covers the isolation decision only.
- L6. Multi-provider native SDKs (Anthropic Messages, Bedrock, Vertex) beyond OpenAI-compatible.
- L7. Code mode / JS REPL programmatic tool calling (V8 isolate).
- L8. Usage dashboard & cost analytics across sessions/forces — **partly promoted**: the usage summary endpoint (`GET /api/v1/usage/summary`, ranges 24h/7d/30d/all, `cost: null` until pricing exists), the Cockpit Usage card and Settings → Usage section are [cockpit.md](cockpit.md) C2; the fuller analytics dashboard remains Later.

---

## 6. User Stories

### Workspaces & shell
- As Maya, I want to open any local folder as a workspace from a native dialog, so that I can work on my real project without cloning it anywhere.
- As Maya, I want my open workspaces in the rail panel's switcher and list, and my sessions as tabs, so that I can switch between repos and sessions quickly.
- As Arun, I want the app to capture my login-shell PATH at startup, so that `git`, `rg` and `node` resolve even when I launch it from the app menu.
- As Maya, I want a desktop notification when a run finishes or a PR is created, so that I can work on something else while the agent runs.

### Single agent & tools
- As Maya, I want to send a prompt and watch the agent stream text, reasoning and tool calls live with tokens/sec and context usage, so that I always know what it is doing and how much it costs.
- As Arun, I want `read_file`/`write_file`/`search_code` jailed to the workspace and `.git`/`.env` writes blocked, so that the agent cannot damage sensitive files.
- As Arun, I want shell execution off by default and, when enabled, confined by bubblewrap/Landlock/seccomp with scrubbed env vars, so that running commands cannot leak secrets or escape my folder.
- As Lena, I want `/compact` and automatic pruning of old tool output, so that long sessions stay within the context window.
- As Arun, I want a git snapshot before every agent turn with a "Revert this turn" button, so that I can undo any turn cleanly.
- As Maya, I want to attach a screenshot or a log file to my prompt and have a vision-capable model read it, so that I can debug visually.

### Permissions & policy
- As Arun, I want to pick a permission mode (Folder Jail / Read-Only / Extended Path / Full Disk) in the composer, so that access is proportional to the task.
- As Arun, I want declarative allow/ask/deny rules with `*.env → ask` defaults and remembered approvals, so that I don't re-approve the same safe operation every time.
- As Arun, I want a clear prompt when a tool call looks like a doom loop, so that I can break out of repeated failures.
- As Lena, I want shell hooks for `PreToolUse`/`PostToolUse`/`Stop`, so that I can add project-specific checks and audits.

### Multi-agent force
- As Lena, I want to start a force with a goal and a worker count, so that independent parts of a large task run in parallel.
- As Lena, I want each worker to work in its own git worktree and branch, so that parallel edits never collide in my working tree.
- As Lena, I want a live force panel showing each agent's status, tokens used and board messages, so that I can see who is doing what and steer or stop any agent.
- As Lena, I want privates to post updates and `@mention` each other on a shared board, so that the major can hand off and consolidate work, and a captain to verify each private's branch and post a pass/fail report before I review.
- As Lena, I want a per-worker diff and a merged-candidate diff with explicit "apply selected workers", so that I decide what lands and nothing merges automatically.
- As Arun, I want limits on workers, turns and elapsed time so I can bound a Force run.
- As Maya, I want a completed force re-openable read-only with its board and transcripts, so that I can review what happened later.

### Diff, PR & automation
- As Maya, I want an inline unified diff of changed files bound to a review snapshot, so that I can verify exactly what will be committed.
- As Maya, I want to commit to a branch, push, and open a GitHub PR in one click, so that my work reaches review without leaving the app.
- As Lena, I want `/next` to execute the first unchecked slice of my repo's `PLAN.md` and mark it done, so that roadmap work proceeds slice by slice.

### Chat Mode & documents
- As Maya, I want a repo-free Chat Mode with a docked Markdown Document Canvas, so that I can think, draft `PLAN.md`/`NOTES.md`, and export transcripts without a workspace.
- As Maya, I want `Send to Document` from assistant replies and code blocks, so that I can assemble documents from chat output.

### Vibe coders & the Cockpit (from `cockpit.md` / `vibe.md`)
- As Sam, I want to open the app and see three clear ways to start — Chat, Code or Vibe — so that I am working within a few seconds without hunting through menus.
- As Sam, I want a guided Vibe mode that asks me a few plain questions, writes a plan I approve before any code is written, and builds one step at a time with a running preview, so that I can build an app without reading code.
- As Sam, I want every Vibe turn to end with a plain-language summary and every approval to show a risk label, so that I understand what will happen.
- As Sam, I want the agent to ask me multiple-choice questions instead of guessing, so that fewer wrong assumptions get built.
- As Sam, I want an undo timeline of automatic checkpoints, so that I can go back to any earlier point with one click.
- As Sam, I want a safety review before shipping and a simple "Save and share" (GitHub device login or zip export), so that I can publish without leaking keys or knowing git.
- As Sam, I want to see how much I am using (tokens for the last 7 days) without leaving the app or sending data anywhere.

### Settings & secrets
- As Arun, I want my provider keys and GitHub PAT encrypted at rest with the master key in my OS keyring, so that a leaked DB file does not leak credentials.
- As Maya, I want Climin AI Gateway to work as the default provider out of the box, and to add another provider with a base URL and key and pick from its live model list, so that I can use Climin AI Gateway (default), Fireworks Nexus or any compatible API.

---

## 7. Key User Flows

### Flow 1 — First launch → first answer
1. User launches Mothership Vibe (single-instance lock; Rust captures login-shell env; spawns Go + Python sidecars on random loopback ports with tokens via env/stdin; health-checks both).
2. Window loads SPA; bootstrap command returns `{apiBaseUrl, token}`; SPA authenticates its loopback calls.
3. Welcome tour (desktop copy) appears; user clicks **Set up provider**.
4. **Climin AI Gateway is preselected as the default preset** (`https://api.climin.ai/v1`); the user pastes a `clm_live_…` API key (or picks another preset / Custom with base URL + key); the key is encrypted with the keyring-backed master key; `/models` is fetched live (showing the profiles their plan allows); user picks a profile (`climin/code-fast` default) + reasoning effort.
5. User clicks **Open Folder**, picks a project directory; workspace tab appears; `AGENTS.md`/`PLAN.md` detected.
6. User types a prompt and sends; agent streams text/tool cards; `tok/s` and context ring update live; turn completes; the rail panel shows the session.

### Flow 2 — Tool call needing approval
1. Agent calls `run_command` (or a write outside the jail / matching an `ask` rule).
2. Go evaluates: deployment toggle → permission mode → ruleset → approval gate.
3. If approval needed, the stream pauses and the UI shows the approval card (command, cwd, mode, reason).
4. User approves (optionally "remember for session") or denies; on deny the tool returns a `blocked` result to the model so it can self-correct.
5. Tool runs (in sandbox layers when enabled) with timeout + output caps; result streams back into the agent loop.

### Flow 3 — Review changes

1. The Changes card shows the workspace diff. Refresh it after external edits.
2. Keep the edits, discard changes or revert a specific turn after confirmation.
3. Publishing is separate. The [Go API](docs/API.md) retains snapshot-bound PR creation and history. The card has no publishing controls.

### Flow 4 — `/next` PLAN.md slice
1. User switches composer to **Run /next** (Code Mode, workspace has `PLAN.md`).
2. Go calls Python sidecar `POST /automations/next` with the workspace path.
3. Python parses checkboxes, returns the first unchecked slice (title, line, prompt context).
4. Go runs an agent turn with the slice prompt (static/dynamic prompt split + bounded `PLAN.md` context).
5. On success, Python marks the checkbox checked in `PLAN.md`; UI shows the slice complete and the next slice.

### Flow 5 — Force run (MVP headline flow)
1. User selects **Force** in the composer, enters a goal and private count (default 3, max 8), and sends.
2. Go creates a force run: a **Major** session sizes the goal into tasks; it spawns N **Private** sessions, each with its own `git worktree` + branch under the XDG state dir, plus one **Captain** session.
3. Privates run the agent loop with the 7 + `ask_user` base registry scoped to their worktree, plus `board_post` / `board_read` / `force_wait` / `task_claim` / `task_complete`; the shared `board.jsonl` records every message; `@mentions` route to the named agent.
4. The Force panel shows live roster (status, tokens, current tool), board feed, and per-private diff summary; user can message an agent, stop an agent, or stop the force.
5. Runtime budgets bound turns and elapsed time. Token usage is tracked without an app-side ceiling.
6. When privates finish, the **Captain** reviews their branches read-only (`branch_diff`), posts findings and records a pass/fail verdict (`verify_report`) on the board; then the Major consolidates a summary. The UI presents the captain's verdict, per-private diffs and a merged-candidate diff.
7. User selects privates to apply → Go applies those branches into the main working tree as a single snapshot → review changes in Flow 3.
8. The run (members, board, transcripts) is persisted and re-openable read-only.

### Flow 6 — Chat Mode (no repo)
1. User switches the rail panel to **Chat Mode**; no workspace is required.
2. Composer hides coding modes/permissions; only `/compact`, `/clear`, attachments and provider/model remain; `web_fetch` is the only tool.
3. User chats; assistant replies can be sent to the docked **Document Canvas** (`PLAN.md`, `AGENTS.md`, `README.md`, `NOTES.md` presets; Preview/Edit; Export `.md`).

### Flow 7 — Revert a turn / crash recovery
1. User clicks **Revert this turn** on a turn card; Go restores the pre-turn git snapshot (working tree + index) after confirmation.
2. If a sidecar crashes mid-run, Rust restarts it (max 3 per 60 s) and the UI shows a retryable error; session state is intact in SQLite; the user retries the prompt.

---

### Flow 8 — Cockpit launch → mode start (cockpit.md C0–C3, built)
1. User launches the app. First run: the Welcome Tour appears once, then the Cockpit.
2. Cockpit: three big cards (Chat / Code / Vibe) and three small status cards (Providers / Appearance / Usage).
3. User presses `1`/`2`/`3` or clicks Start. Chat creates a chat session and opens it. Code and Vibe open the folder step (recent workspaces + `Open folder…`); choosing a folder creates the session.
4. With no provider key, Start leads to provider setup first, then continues into the chosen mode.
5. The small cards open Settings on Providers / Appearance / Usage. The app shows the normal workspace; the Cockpit returns via the rail entry or "Go to Cockpit".

### Flow 9 — Vibe guided build (vibe.md, VB-0 through VB-4, VB-6, VB-8 and VB-11 built, remaining steps planned)
1. User starts Vibe from the Cockpit and picks a folder (a non-git folder offers `git init` with consent). A one-time Vibe welcome explains what it will and will not touch and that everything can be undone.
2. The agent interviews the user with up to five `ask_user` questions (quick-reply options) and writes `PLAN.md` in the `/next` format.
3. The agent investigates in Plan mode (read-only enforced in Go) and shows a Plan card: goal, steps, files likely to change, risks. The user approves, edits or rejects; nothing is written before approval.
4. Build follows the approved plan step by step with plain-language summaries, risk-labelled approvals, automatic checkpoints and `ask_user` questions whenever it would otherwise guess.
5. "Run app" starts a preview (guided one-time enable of commands, sandbox required); errors can be sent straight back to the agent.
6. Before shipping, the safety review lists findings and blocks on high-severity secrets. "Save and share" connects GitHub (device login) or exports a zip. Any checkpoint can be restored from the timeline; "Open in Code mode" hands the session to developers.

---

## 8. Success Metrics

### Activation
- First launch → provider configured → first successful agent turn in **< 5 minutes** median.
- Open Folder → first turn in **< 60 seconds** median.
- ≥ 80% of new users complete provider setup without opening docs.

### Reliability & quality
- Sidecar crash-restart recovery: **100%** of crashes within 60 s recover with no data loss (session/DB intact).
- Streaming: first token latency overhead from the Go layer **< 150 ms** over provider latency; SSE chunks delivered incrementally (no buffering).
- Tool safety: **0** sandbox escapes in security tests (path traversal, denylist, `.git`/`.env` writes, SSRF); 100% of approval-gated calls obey the gate.
- Force: ≥ 90% of force runs complete or stop cleanly within budget; 0 automatic merges without explicit user selection.

### Adoption & retention (4 weeks post-release)
- D7 retention ≥ 30% of installs; ≥ 3 sessions/week for retained users.
- ≥ 25% of active users run `/next` at least once; ≥ 15% run a force at least once.
- ≥ 40% of sessions that produce edits end in a commit or PR.

### Performance & footprint
- Idle RAM (shell + both sidecars) **< 250 MB**; cold start to interactive **< 3 s**; install size **< 200 MB**.
- WebKitGTK fidelity: every Vibe Shell region (rail panel, main header, session tabs, canvas, inspector, composer dock, status strip, command palette) renders without visual regressions vs the Chromium reference.

### Satisfaction
- GitHub stars / issue sentiment as qualitative signal; ≥ 4.5/5 on the in-app first-run feedback prompt (optional, local-only).

---

## 9. Risks, Assumptions & Open Questions

### Risks
| Risk | Likelihood | Impact | Mitigation |
| :--- | :--- | :--- | :--- |
| **Force scope in MVP** bloats the release and delays shipping | High | High | Keep force MVP narrow: major + captain (verifier) + privates + board + worktrees + panel + budgets; Narrator/Monitor/battle/remote boards in V2; feature-flag force if needed |
| **WebKitGTK rendering/behavior quirks** (vs Chromium reference) | Medium | High | M0 spike already passed (fonts, UI SDK controls, streaming); continue visual regression checks per milestone |
| **Go re-implementation of the AI SDK UI Message Stream protocol** breaks `useChat` | Medium | High | Dedicated slice with golden-stream tests; fallback: thin custom SSE + hooks |
| **Kernel sandbox availability varies** (bwrap/Landlock/seccomp on user kernels) | Medium | Medium | Detect capabilities at startup, report which layer engaged, degrade gracefully to ruleset + denylist with a visible warning |
| **Agent running shell as the desktop user** can still harm data | Medium | High | Shell off by default; sandbox layers; per-turn snapshots + revert; approvals; env scrubbing |
| **Multi-agent cost runaway** | Medium | High | Limit turns, concurrency and elapsed time. Display usage and provider limits. |
| **Three runtimes (Rust/Go/Python) increase build complexity** | Medium | Medium | Each in its own app dir with own toolchain; CI builds all three; sidecar health checks |
| **Git worktree edge cases** | Medium | Medium | Snapshot eligible local changes without moving HEAD. Check conflicts and require a clean tree before apply. |
| **Python sidecar size** (~15–30 MB PyInstaller) | Low | Low | Accepted cost; ship as one binary |

### Assumptions
- Users have a Linux desktop with a modern WebKitGTK (2.40+), git, and `rg` available (or bundled).
- Users bring their own OpenAI-compatible API key and (for PRs) a GitHub PAT with repo scope.
- Most target workspaces are git repositories (force worktree isolation depends on git).
- Single-user machine: OS user isolation is an acceptable auth boundary for local sidecars.
- UI SDK (`@ui-sdk/react` 0.1.0-beta.x) API is stable enough for the MVP; pin exact versions.
- The Mothership Code contracts (tool schemas, approval contract, DB schema) can be ported to Go without semantic drift.

### Open Questions
1. **Force worker limit:** is 8 parallel workers right for the MVP, or should we start at 4 to cap RAM/cost?
2. **Apply strategy:** when applying selected workers' branches to the main tree, should conflicts block with a report (recommended) or auto-merge when clean only?
3. **Force trigger UX:** explicit "Force" composer mode only, or also auto-suggest force when the coordinator estimates > N tasks?
4. **Skills (`#skills`):** placeholder in MVP composer or fully hidden until V2?
5. **License/name conflict:** confirm `mothership-vibe` branding vs `Mothership Code` in docs and app IDs.
6. **Telemetry:** confirm zero analytics in MVP (only local logs) — any opt-in crash reports needed for the beta?
7. **Default provider (resolved):** **Climin AI Gateway** ships as the default provider on first run — base URL `https://api.climin.ai/v1`, default model `climin/code-fast`, seeded provider `prov_climin` (`is_default = 1`). Fireworks Nexus and Custom remain presets; `VIBE_DEFAULT_PROVIDER_URL` / `VIBE_DEFAULT_MODEL` can override for development.
8. **Beta channel:** settled by the locked release policy — the three nfpm packages (`.deb`, `.rpm`, `.pkg.tar.zst`) are the only release artifacts.

---

## 10. Glossary

- **Workspace:** a local folder opened in the app (Code Mode) with its own sessions and permission context.
- **Cockpit:** the landing dashboard ([cockpit.md](cockpit.md)): three big cards to start Chat, Code or Vibe, and three small status cards (Providers, Appearance, Usage) that open the matching Settings section.
- **Vibe Mode:** the third session kind ([vibe.md](vibe.md)): a guided profile of the same agent engine for vibe coders — folder jail only, required plan approval, plain-language summaries, questions, automatic checkpoints, preview and a safety review before shipping. Code and Chat modes are unchanged.
- **Vibe coder (Sam):** an idea-first builder who works by talking to AI and wants plain words, safe defaults and an easy undo.
- **Profile:** a named configuration of the agent engine (Chat, Code, Vibe) bundling the prompt block, tool set, permission mode, allowed modes, ask level and limits (vibe.md VB-0).
- **Checkpoint:** an automatic or named snapshot on the undo timeline (vibe.md VB-6) that can be restored, itself undoable.
- **Question card:** the composer card for `ask_user` multiple-choice questions, with "Decide for me" and "Other…" (vibe.md VB-11).
- **Safety review:** the "Ready to ship?" checklist before commit/PR — secret scan, new dependencies and a read-only audit (vibe.md VB-5); Go decides whether shipping is blocked.
- **Usage summary:** `GET /api/v1/usage/summary` — local token totals for 24h/7d/30d/all by day, provider, model and mode, with `cost: null` until pricing is known (cockpit.md §8).
- **Force:** a multi-agent run — Coordinator + Workers in isolated git worktrees sharing an append-only board.
- **Board:** `board.jsonl` append-only message log per force run.
- **Worker:** an agent session in a force, scoped to its own worktree/branch.
- **Coordinator:** the agent session that plans, spawns, messages and consolidates a force.
- **Turn:** one user prompt and the agent's full response (including tool calls).
- **Snapshot:** the pre-turn git tree state used for revert; also the bound review state for diff/PR.
- **Sidecar:** a supervised loopback service binary (Go API, Python automation).
- **Ruleset:** declarative allow/ask/deny rules layered over permission modes.
- **Vibe Shell:** the desktop window layout defined in DESIGN.md §6 — a floating rail panel, a floating main panel (main header, session tab strip, agent canvas, right inspector, composer dock, status strip) and the command palette overlay.
- **Command palette:** the `Ctrl+K` keyboard overlay for running commands and jumping to sessions, workspaces and files (DESIGN.md §5.3).
- **UI SDK:** Vercel Labs behavior/primitive library ([ui-sdk.dev](https://ui-sdk.dev/)) used for all UI components.
- **Neat Icons:** the icon library ([neaticons.com](https://neaticons.com/), `@neaticons/react`) used for every icon in the app (DESIGN.md §3 Iconography).
- **Animate UI:** the animated-component and motion layer ([animate-ui.com](https://animate-ui.com/), `@animate-ui/react` over Motion) — springs, strong ease-out tweens, automatic reduced motion (DESIGN.md §4).
- **SVGL:** the SVG brand-logo library ([svgl.app](https://svgl.app/), MIT) used for third-party logos (provider marks, GitHub, integrations) via its shadcn registry.
- **Transitions.dev:** the UI transition recipe library ([transitions.dev/library.html](https://transitions.dev/library.html)) — CSS + React recipes for standard transitions and agent states (thinking, reasoning stream, streaming text), delivered as an agent skill; adapted to DESIGN.md §4.
- **Affect UI:** agent-UI component catalogue ([affectui.com](https://www.affectui.com/)) — one-file shadcn-compatible React components for AI products (chat composer, response stream, tool call card, approval card, reasoning summary, token budget, context window, model picker, trace waterfall, agent crew/fleet), restyled to DESIGN.md.
- **Astryx / Aceternity UI:** optional component sources used only when a required component is missing from UI SDK + Animate UI + Affect UI — Astryx (Meta, MIT, React 19 + StyleX) and Aceternity UI (free Tailwind + Motion components via the shadcn registry). Their components are restyled to DESIGN.md; none replaces the design system.
