# PLAN.md — Mothership Vibe implementation roadmap

Checkbox slices in order; `/next` executes the first unchecked task. Each task targets **1–2 hours** (split larger integrations before starting) and lists what to build, the files it touches and how to verify it. `Deps:` names the tasks that must be done first. Phases are **vertical slices** — the app runs and does something useful after every phase.

Legend: `[x]` done · `[ ]` open · `Deps:` prerequisite task IDs.

**Day-zero bot work.** Start BOT-1 in [Phase 10A](#phase-10a--mammoth-and-sabretooth-integration) alongside the active theme work. The ordered `/next` queue reaches this track after TH-7. Mammoth and Sabretooth share Vibe’s platform services and prove access independently.

**Rules for every slice.** Follow [language boundaries](languages.md) and run `pnpm lint` after code changes. [Cockpit](cockpit.md) and [Vibe](vibe.md) govern Phase 7. Local `HARDENING.md` and `advance-features.md` govern Phases 8–14. [Future requirements](future-requirements.md) maps FR-1 to Phase 11, FR-3 to Phase 15 and FR-2 to Phase 16. This file alone owns execution order and completion. Keep deferred decisions out of the checkbox queue.

---

## Phase 0 — Foundation (sidecars, tokens, shell)

*Goal: the desktop app boots, spawns the Go sidecar, hands the SPA a token, and the SPA can talk to the sidecar.*

- [x] **P0.1 — WebKitGTK render + streaming spike** · Deps: none
  - Build: minimal Tauri 2 window loading the existing SPA; probe that `ReadableStream` delivers SSE chunks incrementally.
  - Files: `apps/desktop/src-tauri/*` (probe removed after).
  - Verify: window renders the SPA (fonts, shadcn controls, globe) and SSE chunks arrive incrementally (passed, M0).
- [x] **P0.2 — Repo scaffold + docs** · Deps: none
  - Build: pnpm workspace, `packages/shared` copied, `apps/web` copied, Tauri shell scaffold, configs, `.gitignore`, LICENSE, README/PRD/DESIGN/ARCHITECTURE/AGENTS/PLAN, `docs/{API,DATABASE,ADOPTION}.md`.
  - Files: `package.json`, `pnpm-workspace.yaml`, `packages/shared/**`, `apps/web/**`, `apps/desktop/**`, `docs/*`, `*.md`.
  - Verify: `pnpm install`, `pnpm typecheck`, repo pushed to GitHub (passed, M1).
- [x] **P0.3 — Go sidecar skeleton** · Deps: P0.2
  - Build: `go.mod`, env config parsing (fail closed), `chi` router under `/api/v1`, `GET /api/v1/health`, SQLite open (`modernc.org/sqlite`) with WAL + pragmas, `schema_migrations` runner, loopback bind.
  - Files: `apps/server-go/go.mod`, `cmd/vibe-server/main.go`, `internal/config/`, `internal/httpapi/router.go`, `internal/httpapi/system.routes.go`, `internal/db/db.go`, `internal/db/migrations.go`.
  - Verify: `go run ./cmd/vibe-server` serves `GET /api/v1/health` → 200; non-loopback bind fails; `go test ./...` passes.
- [x] **P0.4 — Rust sidecar supervisor** · Deps: P0.3
  - Build: spawn Go binary on a random port with `VIBE_API_TOKEN` via env + stdin, stdin liveness pipe, health-poll `/health`, kill on exit, bounded restarts (3/60s), single-instance lock.
  - Files: `apps/desktop/src-tauri/src/supervisor.rs`, `main.rs`, `tauri.conf.json` (`externalBin`).
  - Verify: launching the app spawns the sidecar (`pgrep vibe-server`), killing it restarts ≤3 times; closing the app kills it (no orphan).
- [x] **P0.5 — Token bootstrap into the SPA** · Deps: P0.4
  - Build: `vibe_bootstrap` Tauri command returning `{ apiBaseUrl, token, dataDir }`; SPA `lib/bootstrap.ts` + `lib/api.ts` sending `Authorization: Bearer`; CSP `connect-src http://127.0.0.1:*`.
  - Files: `apps/desktop/src-tauri/src/bootstrap.rs`, `capabilities/default.json`, `apps/web/src/lib/bootstrap.ts`, `apps/web/src/lib/api.ts`, `apps/web/src/App.tsx`, `apps/desktop/src-tauri/tauri.conf.json`.
  - Verify: SPA loads in the Tauri window and `GET /api/v1/health` from the SPA returns 200; a request without the token returns 401.
- [x] **P0.6 — Loopback request triage + login-shell env** · Deps: P0.4
  - Build: Go middleware checking loopback peer + exact `Host` header + timing-safe bearer token; Rust captures login-shell `PATH` at startup and passes it to sidecars.
  - Files: `apps/server-go/internal/httpapi/middleware.go`, `apps/desktop/src-tauri/src/supervisor.rs`.
  - Verify: tests for wrong Host / wrong token / non-loopback peer → 401; `git`/`rg` resolve when the app is launched from the desktop launcher.

**Definition of Done — Phase 0:** `pnpm dev:desktop` opens the window; Rust spawns the Go sidecar; the SPA authenticates via `vibe_bootstrap` and shows a live status dot from `GET /api/v1/health`; SQLite file + `schema_migrations` exist under `VIBE_DATA_DIR`.

---

## Phase 1 — First vertical slice: provider → open folder → first streaming turn

*Goal: a user adds a provider, opens a folder, sends a prompt and watches the agent stream text + tool calls.*

- [x] **P1.1 — Master key + crypto** · Deps: P0.4
  - Build: Rust `keyring` command creating/reading the 32-byte master key (service `ai.climin.mothership-vibe`) and passing it to Go over stdin; Go AES-256-GCM encrypt/decrypt helpers.
  - Files: `apps/desktop/src-tauri/src/keyring.rs`, `apps/server-go/internal/secrets/crypto.go`, `internal/secrets/keyring.go`.
  - Verify: unit tests round-trip encrypt/decrypt; key never appears in env/argv/logs; `GET /api/v1/system` reports `keyring.available: true`.
- [x] **P1.2 — Core migrations + queries + shared contract sync** · Deps: P0.3
  - Build: migrations `001`–`004` (`providers`, `workspaces`, `sessions`, `messages`) + indexes + prepared queries; `schema_migrations` skip logic; reconcile `packages/shared` with Vibe docs (error codes `POLICY_BLOCKED`/`UNPROCESSABLE`/`METHOD_NOT_ALLOWED`/`SERVICE_UNAVAILABLE`, cursor pagination, `folder_jail`/`full_disk`/`force` enums, `force.schema.ts`) — see docs/TESTING.md §8.
  - Files: `apps/server-go/internal/db/migrations.go`, `internal/db/queries.go`, `packages/shared/src/*.ts`, `packages/shared/src/__tests__/contracts.test.ts`.
  - Verify: `go test ./internal/db` — migrate twice is idempotent; `PRAGMA foreign_key_check` clean.
- [x] **P1.3 — Providers routes + live `/models`** · Deps: P1.1, P1.2
  - Build: `GET/POST /providers`, `GET/PATCH/DELETE /providers/{id}`, `GET /providers/{id}/models` (live fetch + 5-min cache + catalog fallback); seed 3 built-in providers.
  - Files: `internal/httpapi/providers.routes.go`, `internal/services/providers.go`, `internal/db/migrations.go` (seed).
  - Verify: `go test` + `curl` create provider → `has_api_key: true`; `GET /models` returns live or fallback; key never returned.
- [x] **P1.4 — Workspaces: register local folder** · Deps: P1.2
  - Build: `POST /workspaces` (absolute real dir, symlink-resolved, detects git/branch/remote/`PLAN.md`), `GET/PATCH/DELETE /workspaces`; Tauri `pick_folder` command.
  - Files: `internal/httpapi/workspaces.routes.go`, `internal/services/workspaces.go`, `apps/desktop/src-tauri/src/dialogs.rs`.
  - Verify: register a folder → 201 with detected fields; duplicate path → 409; non-directory → 400; delete does not touch files.
- [x] **P1.5 — Sessions CRUD + list** · Deps: P1.4, P1.3
  - Build: `GET/POST/PATCH/DELETE /sessions` (code/chat kinds), `GET /sessions/{id}`, `GET /sessions/{id}/messages`.
  - Files: `internal/httpapi/sessions.routes.go`, `internal/services/sessions.go`.
  - Verify: create Code session with workspace + provider; chat session with `workspace_id: null`; list sorted by `last_activity_at`.
- [x] **P1.6 — Tool base: path-jail + read-only tools** · Deps: P1.2
  - Build: canonical path resolution (symlinks), protected paths (`.git/`, `.env*`), `list_files`, `read_file` (500 lines/50 KB), `search_code` (`rg`, 5 s/50 matches) with table-driven tests.
  - Files: `internal/tools/sandbox.go`, `internal/tools/registry.go`, `list_files.go`, `read_file.go`, `search_code.go`, `internal/tools/__tests__/*_test.go`.
  - Verify: `go test ./internal/tools` — traversal blocked, `.git`/`.env` writes blocked, caps applied.
- [x] **P1.7 — Agent loop: OpenAI-compatible client** · Deps: P1.3, P1.6
  - Build: streaming chat-completions client (SSE parse, tool-call deltas, usage), orchestrator loop with step limits, static/dynamic system prompt builder, bounded `AGENTS.md` injection.
  - Files: `internal/agent/llm.go`, `internal/agent/orchestrator.go`, `internal/agent/prompts.go`.
  - Verify: `go test` against a fake SSE server — text + tool-call round-trip completes; prompt split asserted.
- [x] **P1.8 — AI SDK UI Message Stream emitter** · Deps: P1.7
  - Build: Go SSE emitter for `text-*`, `reasoning-*`, `tool-input-*`, `tool-output-*`, `data-run`, `data-telemetry`, `finish`, `error` chunks; golden-file tests; persist messages/runs/tool_calls.
  - Files: `internal/agent/stream.go`, `internal/httpapi/chat.routes.go`, `internal/agent/__tests__/stream_golden_test.go`.
  - Verify: golden tests pass; `curl -N POST /api/v1/chat` streams valid chunks and rows appear in SQLite.
- [x] **P1.9 — Web: wire `useChat` to the Go stream** · Deps: P1.8, P1.5
  - Build: `AgentWorkspace` posts to `/api/v1/chat` with token; render streaming text, tool cards, `tok/s` pill, ContextRing; provider/model selector modal works.
  - Files: `apps/web/src/components/canvas/AgentWorkspace.tsx`, `AgentFeed.tsx`, `ToolCallCard.tsx`, `apps/web/src/store/session-store.tsx`, `apps/web/src/lib/api.ts`.
  - Verify: in the Tauri window, send a prompt → text streams, tool card renders, tok/s updates; reload restores the session.
- [x] **P1.10 — Sleek Pro design foundation: tokens + fonts + theme tests** · Deps: P1.9
  - Build: replace the copied Mothership Code token layer with DESIGN.md §2 (Velvet dark default + Glacier light, Vibe aliases, heat/gradient/overlay tokens) in `index.css`; swap fonts to `@fontsource-variable/inter` + `@fontsource-variable/jetbrains-mono` (drop Geist); swap icons to `@neaticons/react` (Rounded Line default, free-edition icons; drop `@phosphor-icons/react` + `lucide-react`); add `motion` + `@animate-ui/react` and wrap the app in `AnimateUIProvider` (`tempo={1}`, `checkAnimation="draw"`); declare the SVGL registry (`"@svgl": "https://svgl.app/r/{name}.json"`) in `components.json`; remove old palette aliases and Mothership Code styling; rewrite `theme-tokens.test.ts` to assert every DESIGN.md §2.7 contrast pair in both themes; set the Tauri window to `decorations: false`, `minWidth: 1024`, `minHeight: 680` with window control commands.
  - Files: `apps/web/src/index.css`, `apps/web/src/main.tsx`, `apps/web/package.json`, `apps/web/components.json`, `apps/web/src/lib/__tests__/theme-tokens.test.ts`, `apps/desktop/src-tauri/tauri.conf.json`, `apps/desktop/src-tauri/src/main.rs`.
  - Verify: `pnpm test:web` + `pnpm typecheck`; the Tauri window opens dark-first with Inter + JetBrains Mono; every contrast assertion passes.
- [x] **P1.11 — Vibe Shell: floating rail + main panels, tabs, inspector, command palette, Open Folder wiring** · Deps: P1.10, P1.4, P1.5, P1.9
  - Build: build the Vibe Shell per DESIGN.md §5.6 / §6.2 — two floating panels (`p-2 gap-2`, `rounded-xl`): `RailPanel` (brand row with Vibe glyph + workspace switcher + Search/Collapse, palette trigger, count-badged nav, `Workspaces` section with identity tiles + collapsible session tree + live search, `Forces`, usage card, Settings, provider card) and the main panel: `MainHeader` (breadcrumb, `…` menu, streaming waveform + `tok/s`, Force indicator, context ring, Export, API dot, inspector toggle, window controls), `SessionTabs`, `Inspector` with Context/Files tabs (Document/Force shells), `FloatingComposer` dock + `ActivityStrip`, `StatusStrip`, `CommandPalette` (`Ctrl+K`) + `QuickOpen` (`Ctrl+P`) with the §6.7 shortcut map, and the §5.14 data widgets (ring meter, heatmap, sparkline, usage card); `Open Folder` → `pick_folder` → `POST /workspaces` → rail workspace + session tab; remove VPS/domain bits; agent-specific components (composer, response stream, tool call card, approval card, …) may start from Affect UI; agent-state motion (thinking states, reasoning stream, streaming text) follows Transitions.dev recipes adapted to DESIGN.md §4; if a component is missing from UI SDK + Animate UI + Affect UI, pull it from Astryx or Aceternity UI (DESIGN.md §9) and restyle it.
  - Files: `apps/web/src/components/layout/{RailPanel,MainHeader,SessionTabs,StatusStrip}.tsx`, `components/command/{CommandPalette,QuickOpen}.tsx`, `components/inspector/{Inspector,ContextPanel,FilesPanel}.tsx`, `components/composer/ActivityStrip.tsx`, `components/widgets/{RingMeter,Heatmap,Sparkline,UsageCard}.tsx`, `pages/WorkspacePage.tsx`, `store/{workspace-store,command-store}.tsx`, `lib/shortcuts.ts`.
  - Verify: click `Open Folder`, pick a repo → workspace appears in the rail and a session tab opens, sessions listed; `Ctrl+K` runs commands, `Ctrl+P` opens files, `Ctrl+B` / `Ctrl+Shift+I` toggle rail/inspector; reopen app → workspace persists.
- [x] **P1.12 — Phase 1 E2E smoke** · Deps: P1.9, P1.11
  - Build: scripted smoke: set provider key → open folder → send prompt → expect streamed reply + tool call.
  - Files: `docs/TESTING.md` (smoke steps).
  - Verify: passes manually and via `agent-desktop` CLI in a fresh profile.

**Definition of Done — Phase 1:** a fresh profile can add a provider (key encrypted), open a local folder, start a Code session, send a prompt and receive a streamed reply with at least one tool call; messages/runs/tool_calls are persisted; restart restores the workspace and session.

---

## Phase 2 — Full toolset, permissions, approvals, snapshots

*Goal: the agent can edit, diff, run commands safely, ask for approval, and any turn can be reverted.*

- [x] **P2.1 — `write_file` + `git_diff` tools** · Deps: P1.6
  - Build: `write_file` (blocks `.git/`, `.env*`, outside-jail), `git_diff` (read-only, 50 KB cap) + tests.
  - Files: `internal/tools/write_file.go`, `internal/tools/git_diff.go`, `internal/tools/__tests__/write-containment_test.go`.
  - Verify: writes inside jail succeed; protected paths blocked; `git_diff` truncates at 50 KB.
- [x] **P2.2 — `run_command` core** · Deps: P1.6
  - Build: exec in workspace cwd, denylist (`rm -rf /`, `sudo`, fork bombs, `chmod 777`), configurable timeout, 20 KB caps, process-group kill, child env scrubbing (strip `VIBE_*`, keys, PATs, SSH agent).
  - Files: `internal/tools/run_command.go`, `internal/tools/__tests__/run_command_test.go`.
  - Verify: tests for denylist, timeout kill (no orphan processes), output caps, scrubbed env; shell off → `blocked` result.
- [x] **P2.3 — Kernel sandbox layers** · Deps: P2.2
  - Build: detect `bwrap`/Landlock/seccomp; wrap `run_command` when `VIBE_SANDBOX_MODE=auto|bwrap`; report `sandbox_layer` on `tool_calls`.
  - Files: `internal/tools/sandbox_linux.go`, `internal/tools/run_command.go`, `internal/httpapi/system.routes.go`.
  - Verify: `GET /system` lists engaged layers; a command writing outside the jail fails under `bwrap`; `tool_calls.sandbox_layer` recorded.
- [x] **P2.4 — `web_fetch` tool** · Deps: P1.6
  - Build: HTTP/HTTPS only, SSRF blocklist (private/loopback/link-local/metadata, IPv4-mapped), pinned DNS lookup, hop-by-hop redirect validation (max 5), 10 s timeout, 2 MB raw / 50 KB output caps, untrusted-data framing.
  - Files: `internal/tools/web_fetch.go`, `internal/tools/__tests__/web_fetch_test.go`.
  - Verify: tests reject `localhost`, `169.254.169.254`, redirects to private IPs; HTML stripped; output capped.
- [x] **P2.5 — Permission modes + ruleset engine** · Deps: P1.8
  - Build: 4 modes (`folder_jail`/`read_only`/`extended_path`/`full_disk`), allow/ask/deny wildcard rules, `*.env → ask` guard, `external_directory`, `doom_loop` prompt; policy order (deployment toggle → mode → ruleset → approval).
  - Files: `internal/policy/modes.go`, `internal/policy/ruleset.go`, `internal/policy/approvals.go`, tests.
  - Verify: table tests: read-only blocks `write_file`; `folder_jail` denies outside path; `.env` asks; shell toggle outranks all.
- [x] **P2.6 — Approval gate over SSE** · Deps: P2.5
  - Build: emit `data-approval`, pause stream on a channel, `POST /runs/{id}/approvals` resumes/denies; `tool_calls.approval_status`; remember-for-session → `approval_grants`.
  - Files: `internal/httpapi/chat.routes.go`, `internal/policy/approvals.go`, `internal/httpapi/sessions.routes.go` (grants).
  - Verify: `curl -N` stream pauses on approval, resumes on approve, returns `blocked` on deny; grant persisted and reused.
- [x] **P2.7 — UI: ApprovalCard + PermissionSelector** · Deps: P2.6
  - Build: ApprovalCard (Approve/Deny/Remember; may start from Affect UI's Approval Card and be restyled to DESIGN.md §5.5), PermissionSelector pill in composer, Settings → Shell & Sandbox toggle + timeout + sandbox status.
  - Files: `apps/web/src/components/canvas/ApprovalCard.tsx`, `apps/web/src/components/composer/PermissionSelector.tsx`, `apps/web/src/components/settings/SettingsDialog.tsx`, `apps/web/src/store/workspace-store.tsx`.
  - Verify: tool call needing approval renders the card; Approve continues the stream; Deny shows BLOCKED card; Settings persists `shell_enabled`.
- [x] **P2.8 — Lifecycle hooks (`hooks.json`)** · Deps: P1.7
  - Build: shell-command hooks for `SessionStart`, `PreInvocation`, `PostInvocation`, `PreToolUse` (block/rewrite), `PostToolUse`, `Stop`; 30 s timeout, JSON stdin/stdout.
  - Files: `internal/policy/hooks.go`, `internal/agent/orchestrator.go`, tests.
  - Verify: a `PreToolUse` hook returning `block: true` stops the tool; a rewrite changes args; timeouts fail open with a logged warning.
- [x] **P2.9 — Per-turn snapshots + revert** · Deps: P1.8
  - Build: migration `011` `turn_snapshots`; capture tree snapshot before each turn; `POST /workspaces/{id}/revert`; turn diff via `turn_snapshot_id`.
  - Files: `internal/services/snapshots.go`, `internal/httpapi/diff.routes.go` (revert), `internal/db/migrations.go`, `internal/agent/orchestrator.go`.
  - Verify: make edits via agent → revert restores working tree + index; snapshot row marked `reverted_at`; diff-since-snapshot works.
- [x] **P2.10 — UI: Revert turn + turn diff** · Deps: P2.9
  - Build: `Revert this turn` quiet button + `RevertTurnDialog`; turn diff card.
  - Files: `apps/web/src/components/modals/RevertTurnDialog.tsx`, `AgentFeed.tsx`, `apps/web/src/lib/diff-review.ts`.
  - Verify: revert restores files; dialog loading/error states per DESIGN.md §5.4.
- [x] **P2.11 — Security spot-check tests** · Deps: P2.1–P2.4
  - Build: consolidated security test suite (traversal, denylist, `.git`/`.env`, SSRF, untokened/Host checks, env scrub).
  - Files: `apps/server-go/internal/__tests__/security_test.go`.
  - Verify: `go test ./... -run Security` green.

**Definition of Done — Phase 2:** all 7 tools work with caps and jail; shell execution is off by default and sandboxed when on; approvals pause/resume the stream and can be remembered; hooks run; any turn can be reverted; security suite green.

---

## Phase 3 — Diff → PR, Chat Mode, attachments, context & polish

*Goal: full Code/Chat parity — review diffs, ship PRs, chat without a repo, attach files, compact, search, settings.*

- [x] **P3.1 — Diff review endpoint** · Deps: P2.9
  - Build: `GET /workspaces/{id}/diff` — staged/unstaged/new, lockfile collapse, 250 KB cap, `snapshot_id` binding (workspace + HEAD + file list + hashes).
  - Files: `internal/services/diff.go`, `internal/httpapi/diff.routes.go`, tests.
  - Verify: `snapshot_id` stable for same tree, changes when files change; lockfile collapsed but counted; >250 KB → `truncated: true`.
- [x] **P3.2 — PR shipper** · Deps: P3.1
  - Build: `POST /workspaces/{id}/pr` (revalidate snapshot, branch `vibe/<slug>`, commit snapshot only, push with PAT, GitHub REST PR), `GET /workspaces/{id}/prs`; `pull_requests` row with recovery fields.
  - Files: `internal/services/pr.go`, `internal/httpapi/diff.routes.go`, `internal/db/migrations.go` (`007`).
  - Verify: against a scratch repo — PR created and URL returned; stale snapshot → 409; pending PR row when GitHub fails.
- [x] **P3.3 — UI: DiffViewerCard + Commit & Open PR + PR history** · Deps: P3.1, P3.2
  - Build: `DiffViewerCard` (changed files, unified diff, loading/clean/truncated/error states), `Commit & Open PR` button, PR history table.
  - Files: `apps/web/src/components/canvas/DiffViewerCard.tsx`, `WorkspaceDetails.tsx`, `apps/web/src/lib/diff-review.ts`, `apps/web/src/store/inspector-store.tsx`.
  - Verify: review → ship → PR link opens; stale review disabled; history lists PR.
- [x] **P3.4 — Chat Mode** · Deps: P1.9
  - Build: `kind: 'chat'` session flow (no workspace, `web_fetch` only, 5-step limit, chat prompt), `ChatModeWelcome`, composer Chat contract.
  - Files: `internal/agent/orchestrator.go`, `internal/agent/prompts.go`, `internal/httpapi/chat.routes.go`, `apps/web/src/components/canvas/ChatModeWelcome.tsx`, `AgentWorkspace.tsx`, `FloatingComposer.tsx`.
  - Verify: Chat session streams with only `web_fetch`; coding tools absent; mode/permission hidden.
- [x] **P3.5 — Document Canvas + export** · Deps: P3.4
  - Build: inspector `DocumentPanel` (presets, Preview/Edit, Copy, Export `.md`, Clear), `Send to Document` from replies/code blocks, `GET /sessions/{id}/export`.
  - Files: `apps/web/src/components/inspector/DocumentPanel.tsx`, `apps/web/src/lib/document-draft.ts`, `apps/web/src/lib/chat-export.ts`, `internal/httpapi/sessions.routes.go`.
  - Verify: `Send to Document` fills the canvas; Export `.md` downloads; drafts survive reload.
- [x] **P3.6 — Attachments backend** · Deps: P1.5
  - Build: migration `008` `attachments`; multipart upload (magic-byte check, size/count/quota caps, UTF-8 text decode, image downscale ≤1568 px + EXIF strip), `GET /attachments/{id}/raw`, `DELETE`, session-scoped storage; boot recovery + 24 h abandoned sweep.
  - Files: `internal/services/attachments.go`, `internal/httpapi/attachments.routes.go`, `internal/db/migrations.go`.
  - Verify: valid text/image → `ready`; binary-as-text → 400; oversized → 413; wrong type → 415; raw bytes match.
- [x] **P3.7 — Attachments in chat + UI** · Deps: P3.6, P1.9
  - Build: resolve attachment refs in `POST /chat` (text parts; image parts only for vision models; vision-disabled → 422), composer chips/drag/paste, feed cards.
  - Files: `internal/agent/orchestrator.go`, `apps/web/src/components/composer/AttachmentBar.tsx`, `AttachmentCard.tsx`.
  - Verify: attach text + image to a vision model → model sees them; text-only model → clear error; attachments never in diff/PR.
- [x] **P3.8 — Context pruning + `/compact` + telemetry panel** · Deps: P1.8
  - Build: prune bulky old read-only tool outputs; `POST /sessions/{id}/compact` (continuation session); `GET /sessions/{id}/runs`; inspector `ContextPanel` (metrics, raw log, Export JSON, Compact).
  - Files: `internal/agent/prune.go`, `internal/agent/compact.go`, `apps/web/src/components/inspector/ContextPanel.tsx`.
  - Verify: long session prunes; compact creates continuation; telemetry matches runs.
- [x] **P3.9 — FTS5 session search** · Deps: P1.5
  - Build: migration `013` `messages_fts` + triggers + rebuild; `GET /sessions/{id}/search`, `GET /search/messages`; rail session search UI.
  - Files: `internal/db/migrations.go`, `internal/httpapi/sessions.routes.go`, `apps/web/src/components/layout/RailPanel.tsx`.
  - Verify: search finds text across sessions; snippets highlight; triggers keep index in sync.
- [x] **P3.10 — Settings full-pane + Welcome tour + About + native touches** · Deps: P1.11
  - Build: `SettingsDialog` sections (Preferences, Appearance, Shortcuts, Providers, Models, Workspaces, Shell & Sandbox, Security, About), `WelcomeTourDialog`, theme switching, native menu/notifications/tray.
  - Files: `apps/web/src/components/settings/SettingsDialog.tsx`, `modals/WelcomeTourDialog.tsx`, `apps/desktop/src-tauri/src/notifications.rs`, `main.rs` (menu/tray).
  - Verify: settings persist; Escape/focus behavior per DESIGN.md §5.4; notification fires on run complete.

**Definition of Done — Phase 3:** a Code session can edit, review a snapshot-bound diff and open a GitHub PR; Chat Mode works without a repo with Document Canvas and export; attachments work with vision gating; `/compact`, pruning, FTS search, Settings and the welcome tour are live.

---

## Phase 4 — Python automation sidecar (`/next`)

*Goal: `/next` executes the first unchecked `PLAN.md` slice end-to-end.*

- [x] **P4.1 — FastAPI scaffold** · Deps: P0.4
  - Build: `apps/automation-py` — env config (`VIBE_AUTOMATION_PORT`, `VIBE_AUTOMATION_TOKEN`), bearer middleware, `GET /health`, registry pattern.
  - Files: `apps/automation-py/pyproject.toml`, `vibe_automation/__main__.py`, `app.py`, `registry.py`.
  - Verify: `pytest`; `curl` with token → 200, without → 401.
- [x] **P4.2 — PLAN.md parser workflow** · Deps: P4.1
  - Build: `POST /automations/next` (parse checkboxes → first unchecked slice + prompt context), `POST /automations/next/complete` (mark checkbox), pytest against real `PLAN.md` fixtures.
  - Files: `vibe_automation/workflows/next.py`, `tests/test_next.py`.
  - Verify: returns the first unchecked slice from a fixture; complete flips `- [ ]` → `- [x]` idempotently.
- [x] **P4.3 — Go automation client + routes** · Deps: P4.2
  - Build: loopback HTTP client with timeouts/token; `POST /api/v1/automations/next`, `POST /api/v1/automations/next/complete`, `GET /api/v1/workspaces/{id}/plan`.
  - Files: `internal/automation/client.go`, `internal/httpapi/workspaces.routes.go`.
  - Verify: routes proxy to Python; sidecar down → 503; plan queue matches file.
- [x] **P4.4 — UI: `Run /next` composer mode + PLAN queue** · Deps: P4.3
  - Build: composer mode `Run /next` (visible in Code Mode when `has_plan_md`), inspector Files panel `PLAN.md` queue card, refresh after completion.
  - Files: `apps/web/src/components/composer/FloatingComposer.tsx`, `inspector/FilesPanel.tsx`, `apps/web/src/store/session-store.tsx`.
  - Verify: clicking Run `/next` starts a turn with the slice prompt and checks the box on success; queue shows next slice.
- [x] **P4.5 — Rust spawns Python sidecar + PyInstaller** · Deps: P4.1
  - Build: supervisor spawns both sidecars with their own port/token; PyInstaller spec + build script; `externalBin` entry.
  - Files: `apps/desktop/src-tauri/src/supervisor.rs`, `tauri.conf.json`, `apps/automation-py/automation-py.spec`.
  - Verify: packaged run starts both sidecars; `/system` reports `automation.reachable: true`; killing Python restarts it.
- [x] **P4.6 — Workflow primitives** · Deps: P4.1
  - Build: `agent()`, `parallel()`, `pipeline()`, `phase()`, `log()`, `call_tool()` in `workflows/primitives.py` + `POST /workflows/run` registry entry (not wired to UI yet).
  - Files: `vibe_automation/workflows/primitives.py`, `app.py`, `tests/test_primitives.py`.
  - Verify: pytest runs a 2-step parallel workflow against a fake Go callback.

**Definition of Done — Phase 4:** with a repo containing `PLAN.md`, `Run /next` asks the Python sidecar for the next slice, runs an agent turn, marks the slice checked on success and shows the next one; the Python sidecar is bundled and supervised like the Go one.

---

## Phase 5 — Multi-agent Force

*Goal: launch a Force (Major, Captain and Privates in isolated worktrees), watch it live, steer/stop it, review and apply selected workers.*

- [x] **P5.1 — Force schema + migrations** · Deps: P1.2
  - Build: migration `010` — `force_runs`, `force_members`, `force_board`, `force_tasks` + session/run/tool_calls extensions (`force_run_id`, `force_role`, `branch_name`, `worktree_path`, Force tool names, `approval_status`, `sandbox_layer`).
  - Files: `internal/db/migrations.go`, `internal/db/queries.go`, `packages/shared/src/force.schema.ts`.
  - Verify: migrations idempotent; `foreign_key_check` clean; CHECK constraints reject bad roles.
- [x] **P5.2 — Worktree manager** · Deps: P5.1
  - Build: create/remove per-worker `git worktree` + branch `vibe/force-<run>/<worker>` under `VIBE_DATA_DIR/force/<run>/worktrees`; repository eligibility checks; cleanup on finish.
  - Files: `internal/force/worktree.go`, `internal/services/git.go`, tests.
  - Verify: unit test creates 3 worktrees on a temp repo; invalid repository → 422, dirty launch covered by P6.8; cleanup removes dirs, keeps branches.
- [x] **P5.3 — Board service + Force tools** · Deps: P5.1
  - Build: append-only `board.jsonl` + `members.json` mirror and `force_board` rows; `@name`/`@all` mentions, channels `ALL|DEFAULT|TOPIC`; tools `board_post`, `board_read`, `force_wait` (MENTIONS/ANYTHING/WORKING), `task_claim`, `task_complete`.
  - Files: `internal/force/board.go`, `internal/tools/force_tools.go`, tests.
  - Verify: seq monotonic; mention wake-up unblocks `force_wait`; tasks claimable once.
- [x] **P5.4 — Force runtime + budgets** · Deps: P5.2, P5.3
  - Build: run lifecycle (`planning → running → completed/stopped/failed`), Coordinator session spawns N workers (1–8), worker loop scoped to its worktree, per-worker turn cap, wall-clock timeout, token/cost ceiling (soft-warn 80% → hard-stop), per-agent doom-loop breaker.
  - Files: `internal/force/runtime.go`, `internal/force/budgets.go`, `internal/agent/orchestrator.go`.
  - Verify: fake-LLM test: 2 workers run, board messages flow, ceiling stops the run; statuses recorded.
- [x] **P5.5 — Force routes + SSE stream** · Deps: P5.4
  - Build: `POST /force`, `GET /force`, `GET /force/{id}`, `GET /force/{id}/stream` (member/board/task/budget/run events), `POST /force/{id}/message`, `POST /force/{id}/stop`, `DELETE /force/{id}`.
  - Files: `internal/httpapi/force.routes.go`, tests.
  - Verify: `curl -N` stream shows member status changes; message appends to board; stop marks run `stopped`.
- [x] **P5.6 — Per-worker diffs + apply selected** · Deps: P5.4
  - Build: `GET /force/{id}/diffs`; `POST /force/{id}/apply` applies selected branches into main tree as one snapshot (no auto-merge; conflicts → 409 report), records `turn_snapshots`.
  - Files: `internal/force/apply.go`, `internal/httpapi/force.routes.go`, tests.
  - Verify: apply 2 clean workers → main tree updated + snapshot_id; conflicting edits → 409 with paths, tree untouched.
- [x] **P5.7 — UI: Force launch + Force panel** · Deps: P5.5, P5.6, P3.3
  - Build: composer `Force` mode + `ForceLaunchRow` (worker stepper 1–8, budgets), inspector `ForcePanel` (roster cards/table, board feed, channels, mention graph, budgets, Message/Stop), `StopForceDialog`, `ApplyWorkersDialog`, `ForceSummaryCard`, main-header Force indicator.
  - Files: `apps/web/src/store/force-store.tsx`, `apps/web/src/components/composer/ForceLaunchRow.tsx`, `inspector/ForcePanel.tsx`, `modals/StopForceDialog.tsx`, `ApplyWorkersDialog.tsx`, `canvas/ForceSummaryCard.tsx`.
  - Verify: launch from UI → panel streams roster/board; message worker; stop run; apply selected → diff card → PR flow.
- [x] **P5.8 — Force history + read-only view** · Deps: P5.7
  - Build: finished runs listed in the rail, re-open read-only (roster, board, per-worker diffs, no actions); `GET /force/{id}/board|tasks`.
  - Files: `apps/web/src/components/layout/RailPanel.tsx`, `inspector/ForcePanel.tsx`, `internal/httpapi/force.routes.go`.
  - Verify: reopen a completed run → read-only badge, data intact; delete soft-hides it and cleans worktrees.
- [x] **P5.9 — Phase 5 E2E smoke** · Deps: P5.7
  - Build: scripted smoke: launch Force with 2 workers on a scratch repo → wait → review diffs → apply → PR.
  - Files: `docs/TESTING.md`.
  - Verify: passes via `agent-desktop` CLI; nothing merged without Apply.
- [x] **P5.10 — Captain (verifier) role + Force ranks** · Deps: P5.9
  - Build: add the **captain** (verifier) role: after the privates finish, the captain reviews their branches read-only (`branch_diff`) and records a pass/fail verdict (`verify_report`) on the board before the major consolidates and the human reviews; rename the ranks — major (coordinator), captain (verifier), private-N (worker-N) — across schema, board handles/mentions, prompts, UI labels and history (migration 017); `force_runs.verdict`.
  - Files: `internal/db/migrations.go`, `internal/force/runtime.go`, `internal/force/apply.go`, `internal/tools/force_tools.go`, `internal/agent/prompts.go`, `internal/httpapi/force.routes.go`, `packages/shared/src/force.schema.ts`, `apps/web/src/lib/force-ui.ts`, `apps/web/src/components/**`, `scripts/smoke/**`, docs.
  - Verify: Go + web + shared tests; Phase 5 smoke shows the captain's verdict and the new rank labels; migration 017 converts existing runs.

**Definition of Done — Phase 5:** a Force run launches from the composer, Coordinator + Workers execute in isolated worktrees over the shared board, the panel shows live status/tokens/budgets, workers can be messaged/stopped, the run obeys budgets, and selected workers can be applied as one snapshot into the normal diff → PR flow; runs persist and reopen read-only.

---

## Phase 6 — Polish, packaging, launch

*Goal: a packaged, installable Linux app with complete docs.*

> **Packaging policy (locked — `zvirox/release-workflows` README + `recipes/mothership-vibe/`):** every `v*` tag ships **exactly three** native x86_64 packages built by `nfpm` from one manifest (`packaging/nfpm.yaml`) — `mothership-vibe_<version>_amd64.deb`, `mothership-vibe-<version>-1.x86_64.rpm` and `mothership-vibe-<version>-1-x86_64.pkg.tar.zst` (Arch / CachyOS / Manjaro / EndeavourOS) — plus `SHA256SUMS` (and `SHA256SUMS.sig` when `SIGNING_KEY` is set). AppImage, Flatpak, Snap, plain `.tar.gz` archives and AUR/PKGBUILD are retired. The reusable `zvirox/release-workflows/.github/workflows/linux-release.yml` enforces tag ↔ manifest version parity (`apps/web/package.json`, `tauri.conf.json`, `Cargo.toml`) and verifies install / `ldd` / desktop entry / `--version` / clean removal in `ubuntu:22.04`, `ubuntu:24.04`, `fedora:latest` and `archlinux:latest` containers.

- [x] **P6.1 — Settings polish** · Deps: P2.3, P5.5
  - Build: Shell & Sandbox section (toggle, timeout, sandbox mode, engaged layers), Security section (keyring status, encrypted secret count), default provider selection.
  - Files: `apps/web/src/components/settings/SettingsDialog.tsx`, `internal/httpapi/system.routes.go`.
  - Verify: changes persist in `app_settings`; `/system` reflects them.
- [x] **P6.2 — Native menu, tray, notifications polish** · Deps: P3.10
  - Build: Edit/View wrappers, zoom shortcuts, tray (`Open`, `Open Folder…`, `Quit`), notification copy (`Run complete`, `PR created`, `Force finished`).
  - Files: `apps/desktop/src-tauri/src/main.rs`, `notifications.rs`.
  - Verify: menu shortcuts work in the window; tray shows menu; notifications appear on completion.
- [x] **P6.3 — nfpm packaging (deb, rpm, pkg.tar.zst)** · Deps: P4.5, P5.7
  - Build: production Tauri build that embeds the web SPA (copy `apps/web/dist` → `apps/desktop/dist`, `cargo build --release --locked --manifest-path apps/desktop/src-tauri/Cargo.toml --features tauri/custom-protocol`), the static Go sidecar (`CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o target/release/vibe-server ./cmd/vibe-server`) and the PyInstaller automation sidecar (`apps/automation-py/build.sh` → `target/release/vibe-automation`); one `nfpm` manifest (`packaging/nfpm.yaml`, already added with desktop entry, hicolor icons 32–512, postinstall/preremove and LICENSE) producing the `.deb`, `.rpm` and `.pkg.tar.zst` — no AppImage/Flatpak/tarball; package `/usr/bin/mothership-vibe`, `/usr/bin/vibe-automation`, `/usr/lib/mothership-vibe/vibe-server`; `mothership-vibe --version` (done); version parity across `apps/web/package.json`, `packages/shared/package.json`, `apps/desktop/package.json`, `tauri.conf.json` and `Cargo.toml` (aligned to `0.1.0`).
  - Files: `packaging/**`, `apps/desktop/src-tauri/tauri.conf.json`, `apps/desktop/src-tauri/src/main.rs`, `apps/desktop/src-tauri/src/supervisor.rs`, `apps/web/package.json`, `apps/desktop/package.json`, `packages/shared/package.json`.
  - Verify: `VERSION=0.1.0 nfpm pkg --config packaging/nfpm.yaml --packager deb|rpm|archlinux` builds the three packages with the expected file list; install the `.deb` in a clean user profile → the app launches from the embedded SPA, both sidecars start (`/usr/lib/mothership-vibe/vibe-server`, `/usr/bin/vibe-automation`), a chat turn works.
- [x] **P6.4 — Release workflow integration (`zvirox/release-workflows`)** · Deps: P6.3
  - Build: `.github/workflows/release.yml` calls `zvirox/release-workflows/.github/workflows/linux-release.yml@v1` with the Mothership Vibe recipe (`recipes/mothership-vibe/` in the release-workflows repo): `package_manager: pnpm`, `pnpm_version: 12.29.0`, `frontend_dir: apps/web`, `go_version: 1.27.x`, `extra_binaries_cmd` (Go + `uv`/PyInstaller), `build_cmd` (frontend copy + `--features tauri/custom-protocol`), `binary_path: apps/desktop/src-tauri/target/release/mothership-vibe`, `nfpm_config: packaging/nfpm.yaml`, `check_version_flag: true`, explicit `SIGNING_KEY*` secrets. The reusable workflow gained `pnpm_version` and `go_version` inputs for multi-toolchain apps.
  - Files: `.github/workflows/release.yml`, `packaging/**` (mirrors `recipes/mothership-vibe/`), `zvirox/release-workflows` (`linux-release.yml`, `recipes/mothership-vibe/`).
  - Verify: pushing a `v0.1.0-rc.1` tag runs validate-version → build → nfpm → container smoke tests (ubuntu 22.04/24.04, fedora, archlinux) → GitHub pre-release with the three packages + `SHA256SUMS`; the `.pkg.tar.zst` installs on Arch/CachyOS.
- [x] **P6.5 — Packaged E2E smoke via `agent-desktop`** · Deps: P6.3
  - Build: drive the installed app (the `.deb` or `.pkg.tar.zst` from P6.3/P6.4) over AT-SPI: open folder, chat turn, approval, diff→PR, `/next`, Force run, revert, restart persistence; screenshots.
  - Files: `docs/TESTING.md`.
  - Verify: full checklist green; screenshots captured for README. Done: `scripts/smoke/packaged_smoke.py` (packaged launch via `--app-bin` in both smokes) — chat, approval (Approve/Deny), turn revert, `/next`, Force + diff→PR + read-only restart all green on the installed package; SSE keep-alive fix for the stalled WebKitGTK approval stream; README screenshots in `.github/assets/screenshots/`. See docs/TESTING.md row 85.
- [x] **P6.6 — Final docs** · Deps: P6.5
  - Build: `docs/TESTING.md`, `docs/SECURITY.md`, `docs/ENVIRONMENT.md`; README screenshots replace placeholders; update PLAN checkboxes.
  - Files: `docs/*.md`, `README.md`, `PLAN.md`.
  - Verify: links valid; every checkbox reflects reality. Done: `docs/SECURITY.md` (threat model, secrets + transport, sandbox/approval contract, SSRF, test-coverage map) and `docs/ENVIRONMENT.md` (per-component variable reference) written; README hero + 4 feature screenshots wired from the packaged smoke captures; TESTING.md §1/§7 updated for the packaged smokes; all relative doc links resolve; only P6.7 and the post-v1 backlog remain unchecked.
- [x] **P6.7 — v0.1.0 release** · Deps: P6.4–P6.6
  - Build: bump the version in every manifest, tag `v0.1.0`, let the reusable release workflow publish the GitHub Release with `mothership-vibe_0.1.0_amd64.deb`, `mothership-vibe-0.1.0-1.x86_64.rpm`, `mothership-vibe-0.1.0-1-x86_64.pkg.tar.zst` and `SHA256SUMS` (+ `SHA256SUMS.sig`).
  - Files: release assets.
  - Verify: fresh download → install on Debian/Ubuntu, Fedora and Arch/CachyOS → run the packaged E2E checklist. Done: every manifest bumped `0.1.0-rc.3` → `0.1.0` (workflow's validate-version confirmed parity), tag `v0.1.0` pushed → the reusable workflow built and published the release with all five assets; fresh download verifies against `SHA256SUMS` (all OK) and the detached PGP signature (`Mothership Vibe Release <releases@climin.ai>`, Good); the workflow's container smokes install the packages on ubuntu 22.04/24.04, fedora and archlinux; on the real Arch/CachyOS machine the package is installed (`pacman -Q mothership-vibe` → 0.1.0-1) and the **full packaged E2E checklist passed against the freshly downloaded release assets** (`packaged_smoke.py` on the downloaded `.pkg.tar.zst`: provider encryption → open folder → chat turn → shell enable → Approve → revert → Deny → `/next` → restart persistence; `phase5_force_smoke.py --app-bin` on the same download: Force launch → board → message → verdict PASS → apply → PR #42 → read-only relaunch → Stop force). The release binary reports `mothership-vibe 0.1.0`.

- [x] **P6.8 — Continuous work: dirty-tree launch, no token limit, Continue (post-release fix)** · Deps: P6.7
  - Build: Force launches use a detached snapshot of eligible changes via a temporary index, preserving the original branch and staging area; remove the app-side token ceiling entirely (launch field, settings key, UI readout, migration `019` → `token_ceiling` always 0 = unlimited); map the provider's own account limits (HTTP 429/402, quota/usage-limit bodies) to a `PROVIDER_LIMIT` stop; `POST /force/{id}/continue` + panel `Continue` button resumes a stopped/failed run with the same roster, branches, worktrees and tasks; enable the beUI MessageScroller navigation rail (jump points) on the canvas.
  - Files: `apps/server-go/internal/{force,agent,services,db,httpapi}/**`, `apps/web/src/**`, `packages/shared/src/force.schema.ts`.
  - Verify: `go test ./...` 12 packages, `pnpm test:web` 692/692, shared 40/40, tsc/lint/build green; live packaged E2E (dirty-tree launch, full Force checklist on the rebuilt package). See docs/TESTING.md rows 87–88.

**Definition of Done — Phase 6:** the three nfpm packages (`.deb`, `.rpm`, `.pkg.tar.zst`) build from the reusable release workflow with matching manifest versions, install and pass the full E2E checklist on a clean profile; docs are complete and accurate; v0.1.0 is tagged and released.

---

---

## Phase 7 — Cockpit & Vibe mode (post-v1 — specs: `cockpit.md`, `vibe.md`)

*Goal: the Cockpit is the first screen and starts Chat, Code or Vibe in two clicks; Vibe mode guides vibe coders from idea to plan to a working app with plain words, required plan approval, questions and easy undo. Detailed specs and acceptance criteria: [cockpit.md](cockpit.md) (C0–C3) and [vibe.md](vibe.md) (VB-0…VB-11).*

> **Order is binding:** follow the dependency lines below (`cockpit.md` §12 and `vibe.md` §3). Code Mode and Chat Mode keep today's defaults; Vibe mode is a profile of the same agent engine, not a fork. C3 enables the Vibe card on the VB-0 profile. All decisions (allow / ask / deny / block shipping) stay in Go (`languages.md`).

- [x] **C0 — Cockpit shell + Chat, Providers and Appearance cards** · Deps: none
  - Build: `view: 'cockpit' | 'workspace'` store rendered by `App.tsx`; `CockpitPage` with three big mode cards (Chat ready; Code/Vibe per C1/VB-0) and three small status cards (Providers: connected / add key; Appearance: theme + palette name; Usage per C2); `openSettings(trigger?, section?)` with one shared `SETTINGS_SECTIONS` constant; Cockpit entry in the rail and "Go to Cockpit" in the Ctrl+K palette; keys 1/2/3; no provider key → start leads to provider setup first.
  - Files: `apps/web/src/store/app-view-store.tsx`, `apps/web/src/pages/CockpitPage.tsx`, `apps/web/src/components/cockpit/{ModeCard,ShortcutCard}.tsx`, `apps/web/src/components/settings/SettingsDialog.tsx`, `apps/web/src/store/workspace-store.tsx`, `apps/web/src/components/layout/RailPanel.tsx`, `apps/web/src/components/command/CommandPalette.tsx`, `DESIGN.md`.
  - Verify: on launch the Cockpit appears (unless the preference is off); Chat starts in two clicks; the three small cards open Settings on their section; keyboard 1/2/3 + focus rings; empty usage shows `—`.
- [x] **C1 — Code card + folder step + Continue link + launch preference** · Deps: C0
  - Build: Code card → `FolderPicker` panel (recent workspaces + `Open folder…` via the existing `pick_folder` flow; cancel returns to the Cockpit) → code session; `Continue: <session>` link (most recent session across modes, hidden when none); `openCockpitOnLaunch` preference (default on) — off reopens the last session at startup.
  - Files: `apps/web/src/components/cockpit/{ModeCard,FolderPicker}.tsx`, `apps/web/src/pages/CockpitPage.tsx`, `apps/web/src/lib/preferences.ts`, `apps/web/src/pages/WorkspacePage.tsx`.
  - Verify: Code starts after choosing a folder; cancelling creates nothing; turning the preference off reopens the last session; the tour still runs first on a fresh profile. Done: `FolderPicker.tsx` (recent workspaces minus the active one, `No recent workspaces yet.` empty state, `Open folder…` → `useOpenFolder`, Cancel closes with nothing created — the picker itself calls no API); `CockpitPage` Code card opens it (a workspace already open goes straight back), picking a recent workspace selects it + starts a code session when none exists; header `Continue: <title>` link (most recent session across all modes, hidden when none) and per-card `Continue: <name>` links on ModeCard; `openCockpitOnLaunch` (default on, Settings → General toggle) seeds `AppViewProvider initialView`. Tests: `cockpit-c1.test.ts` (6 source contracts) + preferences round-trip; `pnpm test:web` 709/709, tsc/eslint/build green. Live check: fresh-profile tour → Cockpit → picker cancel → folder open → Continue link → preference-off relaunch — run when the packaged/dev app is not already open (single-instance).
- [x] **C2 — Usage summary endpoint + Usage card + Settings → Usage** · Deps: C1
  - Build (Go): `GET /api/v1/usage/summary?range=24h|7d|30d|all` over `runs` (totals, by_day, by_provider, by_model, by_mode via `sessions.kind`; `cost: null` unless pricing exists); `DELETE /api/v1/usage` + a retention setting ("Clear usage history"); loopback/Host/token checks. Build (Web): Usage card (7-day tokens + meter + `—` when no data) and the Settings → Usage section (range selector, totals, per-day chart with a table/text alternative, breakdowns, empty state `No usage yet. Start a session to see it here.`). **Done:** `services.UsageService` (`internal/services/usage.go`) aggregates with UTC-day buckets and a `app_settings["usage_cleared_at"]` marker (DELETE never deletes run rows); routes `usage.routes.go` mounted in `router.go` (global loopback/Host/token middleware applies); `packages/shared/src/usage.schema.ts` mirrors the JSON; web: cockpit Usage card shows 7-day tokens + a by-day micro meter (`ShortcutCard.meter`) with `—`/`No usage yet` when empty, and `UsageSection.tsx` gives Settings → Usage its range selector, totals grid, per-day bars + `<table>` alternative, provider/model/mode breakdowns, exact empty state and the destructive Clear button. `TestUsageSummaryAggregatesRanges` / `TestUsageSummaryEmptyAndBadRange` / `TestUsageClear` + web `usage-ui.test.ts`.
  - Files: `apps/server-go/internal/services/usage.go`, `apps/server-go/internal/httpapi/usage.routes.go`, `packages/shared/src/usage.schema.ts`, `apps/web/src/components/cockpit/ShortcutCard.tsx`, `apps/web/src/components/settings/SettingsDialog.tsx`, `docs/API.md`, `docs/DATABASE.md`.
  - Verify: ranges aggregate seeded runs correctly; empty DB → `null`/`—` (never `0`); bad range → 400; no prompt/response text stored in usage; the card and section agree.
- [x] **VB-0 — Vibe mode: the third session kind** · Deps: C0
  - Build: `internal/agent/profiles.go` (Chat / Code / Vibe profiles: prompt block, tool set, permission mode, allowed modes, ask level, summary style, step limits) — orchestrator takes a profile, no mode-name branching elsewhere; `vibe` session kind (table-rebuild migration widening `sessions.kind`, `foreign_key_check`, idempotent); session service + shared schema accept `vibe` (workspace required, folder jail only, plan approval required, Force hidden, commands only with a sandbox layer — enforced in Go); Vibe shell layout (stepper Idea → Plan → Build → Preview → Ship, hidden tool cards/permission picker/Force behind "Show details"); one-time Vibe welcome; "Open in Code mode" converts a vibe session to code keeping history/checkpoints. **Done:** `agent.Profile` (`ForKind`, `AllowsMode`, `AllowsPermission`) drives create/turn validation for all three kinds (chat/code behavior unchanged — profile values match the old literals; force stays runtime-only); migration `021_vibe_session_kind` (`Rebuild: true`) widens `kind` and adds `sessions.plan_approved_at`; `POST /sessions/{id}/plan/approve` stamps the gate (409 on build turns until stamped — `TestVibeTurnPlanGate`) and `POST /sessions/{id}/convert` is the one-way vibe→code escape hatch; vibe turns force `folder_jail` and disable shell when no sandbox layer is engaged; web: `VibeShell.tsx` stepper + `VibeWelcomeDialog` (one-time, localStorage), AgentFeed hides tool cards behind Show details, composer hides the mode dropdown/permission picker/Force, Cockpit Vibe card + key `3` live (`createVibeSession`). Tests: Go `profiles_test.go`, `vibe_migration_test.go`, `vibe_routes_test.go`, `vibe_turn_test.go`; web `vibe-mode.test.ts`; shared contracts updated.
  - Files: `apps/server-go/internal/agent/profiles.go`, `apps/server-go/internal/db/migrations.go`, `apps/server-go/internal/services/sessions.go`, `apps/server-go/internal/httpapi/chat.routes.go`, `packages/shared/src/workspace.schema.ts`, `apps/web/src/components/canvas/AgentWorkspace.tsx`, `apps/web/src/components/cockpit/ModeCard.tsx`, `DESIGN.md`.
- [x] **C3 — Enable the Vibe card + Vibe welcome + git-init offer** · Deps: C2, VB-0
  - Build: Vibe card enabled (remove "Coming soon"); first time opens the Vibe welcome (what it will/will not touch, everything can be undone); non-git folder → offer `git init` with consent. **Done:** the card + welcome shipped with VB-0 (`onStart={startVibe}`, `VibeWelcomeDialog` one-time). The git-init offer: `POST /workspaces/{id}/git/init` (`InitGit` in the workspace service — Go runs `git init` with the scrubbed env and re-detects; already-a-repo is `409`) and a `data-git-init-offer` consent card in the VibeShell column (warning pair, `Initialize git` / `Not now`, once per visit, only on consent).
  - Files: `apps/web/src/components/cockpit/{ModeCard,FolderPicker}.tsx`, `apps/web/src/components/modals/VibeWelcomeDialog.tsx`. Plus `apps/server-go/internal/services/workspaces.go`, `internal/httpapi/workspaces.routes.go`, `apps/web/src/components/canvas/{VibeShell,AgentWorkspace}.tsx`, `docs/API.md`.
  - Verify: Vibe starts from the Cockpit after choosing a folder; a non-git folder offers `git init` and only runs it on consent. Go `TestWorkspaceGitInit` (200 + `.git` created, second call 409, unknown 404); web `vibe-mode.test.ts` consent contract.
- [x] **VB-1 — Plain-language summaries + risk labels** · Deps: VB-0
  - Build: Vibe profile prompt block (plain-words end-of-turn summary, dynamic part); `data-summary` chunk (fallback to the normal message); `internal/policy/risk.go` mapping tool calls to Low / Medium / High + plain reasons for `Decision.Rule`/`Source`; `SummaryCard`, risk badge on approval cards, "Show code" toggle on diffs; `glossary.ts` tooltips. **Done:** the Vibe prompt block lives in the **dynamic** part (`prompts.go`, `SessionKind` option; `--- summary ---` fixed block); `agent.SplitVibeSummary` lifts it (`summary.go` — missing/junk block falls back to the normal message); `Emitter.DataSummary` emits before the final `data-run` and the summary persists as a `data-summary` part (survives reloads); `policy.RiskFor` + `policy.PlainReason` (`risk.go`) feed `risk` + `plain_reason` on both `data-approval` payloads; web `SummaryCard.tsx` (+ `GlossaryTerm`/`glossary.ts`), the risk badge + plain sentence on the approval card, and the `Show code`/`Hide code` toggle on the per-turn diff in vibe mode (Code mode untouched).
  - Files: `apps/server-go/internal/agent/{prompts.go,stream.go}`, `apps/server-go/internal/policy/risk.go`, `apps/web/src/components/canvas/{SummaryCard.tsx,AgentFeed.tsx}`, `apps/web/src/lib/glossary.ts`, `packages/shared`, `docs/API.md`.
  - Verify: every Vibe turn shows a summary card; approval cards show a risk label and plain sentence; Code mode views unchanged; golden stream test for `data-summary`.
- [x] **VB-2 — Enforced Plan mode with approval** · Deps: VB-0
  - Build: in `plan` mode evaluate every tool call as `read_only` (reuse `policy` read-only mode → `POLICY_BLOCKED`); structured plan block `{ goal, steps[{id,title,detail,files[],risk}], assumptions[], questions[] }` validated in Go (one retry); `data-plan` chunk; `plans` table; `POST /sessions/{id}/plan/approve` (stores the approved plan, switches mode to `build`); approved plan injected into the dynamic prompt with step progress; `PlanCard` (steps, edit, Approve and build / Edit plan / Ask a question / Reject).
  - Files: `apps/server-go/internal/agent/orchestrator.go`, `apps/server-go/internal/services/plans.go`, `apps/server-go/internal/httpapi/chat.routes.go`, `apps/server-go/internal/db/migrations.go`, `apps/web/src/components/canvas/PlanCard.tsx`, `docs/API.md`, `docs/DATABASE.md`.
  - Verify: plan-mode writes/shell calls are blocked with the reason; no file changes before approval; approved plan visible and marks steps done; reject changes nothing on disk. **Done:** plan mode is enforced read-only in Go (`approvalMode = read_only` when `mode == "plan"` — writes/shell return the normal `POLICY_BLOCKED`); the `--- plan ---` JSON block is validated in Go (`agent.SplitPlanBlock`/`ValidatePlanJSON` — goal + ≥1 step with id/title, risks low/medium/high) with exactly one corrective retry; valid plans are stored in the `plans` table (migration `022`: id/session_id/version/status/plan_json/done_steps) and travel as a `data-plan` chunk + persisted part; `POST /sessions/{id}/plan/approve` (optional `plan_id`, default newest proposed) stamps `plan_approved_at` + switches to build; `plan/reject` closes it with nothing changed on disk; `PATCH /sessions/{id}/plan` saves edits as a new version; `plan/progress` stores done step ids; the approved plan is injected into the dynamic prompt with `[x]`/`[ ]` step marks. Web: `PlanCard.tsx` (goal, steps with checkboxes + risk badges, assumptions/questions rows, Approve and build / Edit plan (inline editor → new version) / Ask a question / Reject) driven by the `data-plan` parts. Tests: Go `vibe_plan_test.go` (read-only block, validation + retry → data-plan → approve → progress; reject), web `vibe-plan.test.ts`.
- [x] **VB-11 — `ask_user` tool + question card** · Deps: VB-0
  - Build: 8th tool `ask_user` (1–4 questions, 2–4 options, unique labels, short header; validation error once) in `packages/shared` + `internal/tools/ask_user.go`; `questions` table (`pending|answered|skipped|expired`); pause/resume via the approval pattern (`data-question`, run `waiting_user`, `POST /api/v1/questions/{id}/answer` with `{answers[]}` or `{skipped:true}`, stop → expired, restart re-shows the pending card and answering starts a continuation turn); allowed in every permission mode, excluded from rules/approvals/doom-loop/step limit, counted against the per-run cap (default 5); decisions log injected into the prompt + Context tab; ask-level setting (Vibe fixed "Ask a lot"); `QuestionCard` above the composer (keys 1–4, Enter, Esc collapses; "Decide for me"; Other…); notification when waiting unfocused; Markdown export + FTS include Q&A; update every 7-tool lock statement to "7 + `ask_user`".
  - Files: `apps/server-go/internal/tools/ask_user.go`, `apps/server-go/internal/agent/orchestrator.go`, `apps/server-go/internal/services/questions.go`, `apps/server-go/internal/httpapi/questions.routes.go`, `apps/server-go/internal/db/migrations.go`, `packages/shared/src/tools.schema.ts`, `apps/web/src/components/composer/QuestionCard.tsx`, `apps/web/src/store/session-store.tsx`, `docs/API.md`, `docs/DATABASE.md`, `PRD.md`, `README.md`.
  - Verify: ambiguous request at "Ask a lot" asks before editing files (even in Plan mode); answering resumes the same run and the question is not repeated; "Decide for me" and skip work; restart keeps a pending question; stop expires it; cap respected; card keyboard + screen-reader; export includes Q&A. **Done:** migration `023_create_questions` (`questions`, `questions_fts`, `tool_calls.tool_name` with `ask_user`, `runs.status` with `waiting_user`); `ask_user` registered as the 8th tool in `internal/tools/ask_user.go` + `registry.go` (`7 + ask_user` across `AGENTS.md`, `PRD.md`, `README.md`, `docs/API.md`, `docs/DATABASE.md`, `packages/shared`, tests); `services.QuestionsService` (`CreatePending`, `Answer`, `SkipPendingForSession`, `ExpireForRun`, `DecisionsForSession`, `FormatDecisionsPrompt`, `FormatContinuationPrompt`, `FormatQuestionsMarkdown`); `orchestrator.Run` handles `ask_user` before hooks/approvals/doom-loop/step-limit with validation error feedback and `QuestionCap` (default 5); `prompts.go` injects static guidance + dynamic ask level (`vibe` fixed at `ask_a_lot`) + decisions log; `POST /api/v1/questions/{id}/answer` and `GET /api/v1/sessions/{id}/questions`; SSE `data-question` + `waiting_user` + keep-alive + persistence into `parts_json`; Markdown/JSON export and FTS5 session/global search include Q&A; Web: `QuestionCard` (stepper, keys `1`–`4`, `Enter`, `Esc` collapse pill, `Other…`, `Decide for me`, `Skip`, accessible radiogroup/checkbox/live announcement) + `QuestionSummary` in feed + Decisions section in `ContextPanel` + Ask level & cap settings in `CommandsSection` + unfocused desktop notification via `notifyDesktop` + post-restart continuation turn. Tests: Go `ask_user_test.go`, `orchestrator_ask_user_test.go`, `questions_routes_test.go`; shared `contracts.test.ts`; web `question-card.test.ts`, `languages-contract.test.ts`.
- [x] **VB-6 — Undo timeline (checkpoints)** · Deps: VB-0
  - Build: `label` + `kind` (`auto|manual|plan_step`) on `turn_snapshots`; auto checkpoints before commands, package installs, Force apply and after each plan step; list + restore routes building on `snapshots.go` (restore is undoable; newer snapshots kept; uncommitted changes snapshotted first); `Timeline` tab with named checkpoints and Restore.
  - Files: `apps/server-go/internal/services/snapshots.go`, `apps/server-go/internal/db/migrations.go`, `apps/server-go/internal/httpapi/diff.routes.go`, `apps/web/src/components/inspector/TimelinePanel.tsx`, `docs/API.md`, `docs/DATABASE.md`.
  - Verify: restore to a checkpoint three turns back and forward again; a checkpoint exists before every command run and package install; unsnapshotted work is never lost.
- [x] **VB-3 — Run and preview** · Deps: VB-0
  - Build: guided one-time enable of commands per workspace (sandbox required in Vibe mode); `internal/services/preview.go` detects how to run (package.json scripts, Python entry points, static `index.html`), starts it with the `run_command` sandbox/env scrubbing and process-group kill, streams logs, discovers/assigns a loopback port; iframe preview pane (CSP `frame-src http://127.0.0.1:*`, iframe `sandbox`); "Fix this error" sends the last log lines to the agent; one preview per workspace, startup timeout, Stop button, Medium risk label.
  - Files: `apps/server-go/internal/services/preview.go`, `apps/server-go/internal/httpapi/preview.routes.go`, `apps/desktop/src-tauri/tauri.conf.json`, `apps/web/src/components/inspector/PreviewPanel.tsx`, `docs/API.md`.
  - Verify: a static site and a basic Node/Python app start with one click; Stop/app exit leaves no orphan process; a log error can be sent to the agent in one click; sandbox loopback is tested first (see `vibe.md` §8). **Done:** migration `025_add_workspace_preview_enabled` adds `workspaces.preview_enabled` (per-workspace guided Enable via `PATCH /workspaces/{id}`, workspace DTO + shared schema + `docs/API.md` §5.1/§5.4/§5.14); `services.PreviewService` detects `package.json` `dev`/`start` (Vite/Next/Astro loopback args, lockfile-selected npm/pnpm/yarn), Python `app.py`/`manage.py`/`main.py`, or static `index.html`; static sites are served in-process on loopback through `tools.ResolvePath` (protected files 404); commands run with `tools.BuildPreviewShell` (same bwrap/Landlock/seccomp stack, `ScrubbedEnv` + loopback `PORT`/`HOST` + cache dirs, 2 GiB ulimit + Node heap cap, 30 s startup timeout, 200-line log ring, log port discovery, process-group kill on Stop/shutdown/workspace-delete, one preview per workspace); Vibe sessions require an active sandbox layer and fall back to static `index.html` with an explanation when none is active; the preview network-namespace exception is recorded in `docs/SECURITY.md` §3.14. `GET/POST /workspaces/{id}/preview` routes + `main.go` wiring/shutdown + CSP `frame-src http://127.0.0.1:*` (both CSPs); `PreviewPanel.tsx` (guided Enable, Run app/Stop, command override, status/risk labels, sandboxed iframe, logs with error highlighting, one-click "Fix this error" → queued agent prompt), Preview inspector tab, Vibe Shell Preview step opens it. Tests: Go `preview_test.go` (detection, static/protected, Node/Python start, process-group no-orphan, port discovery, timeout/logs, Vibe sandbox/static fallback, real bwrap loopback, shutdown), `preview_routes_test.go` (503/409/422 lifecycle), web `preview.test.ts` + shared `preview.test.ts`.
- [x] **VB-4 — Idea-to-plan interview and guided build** · Deps: VB-11, VB-2, VB-6
  - Build: "New idea" interview with up to five `ask_user` multiple-choice questions; agent writes `PLAN.md` in the `/next` format (Build / Files / Verify lines); checklist with progress bar from Go's PLAN.md count; "Build next step" runs `/next` (or a Build turn until P4.4 is live); checkpoint after each step.
  - Files: `apps/server-go/internal/services/workspaces.go`, `apps/web/src/components/canvas/IdeaStart.tsx`, `apps/web/src/components/canvas/PlanProgress.tsx`.
  - Verify: a one-sentence idea produces a valid `PLAN.md` that `/next` runs; progress matches the checkboxes; each finished step has a checkpoint. **Done:** `IdeaStart.tsx` is the empty-Vibe `New idea` screen; its prompt (`lib/idea-start.ts`) asks the agent to interview with `ask_user` (up to five quick-reply questions total, at most four per call) and propose a structured plan, and Vibe prompt guidance (`agent/prompts.go`) carries the interview contract + exact `/next` `PLAN.md` format (Build/Files/Verify). After plan approval in Vibe mode, a build turn runs automatically to write `PLAN.md` (the mode ref flips to `build` before the streamed request). `services.WorkspaceDTO` adds Go-counted `plan_completed_count`/`plan_remaining_count`/`plan_total_count` (`CountPlanCheckboxes`, matching the `/next` top-level checkbox rule) and `GET /workspaces/{id}/plan` returns `completed_count`/`total_count`; `PlanProgress.tsx` renders the checklist, accessible progress bar and "Build next step" (runs the existing `/next` path) inside the Vibe shell. `POST /automations/next/complete` now saves a named `plan_step` checkpoint (`After <slice title>`) via `SnapshotService.SavePlanStepCheckpoint` when `run_id` resolves, returning `checkpoint_id`; the Timeline can restore each finished slice. Tests: Go `TestPlanCheckboxCountingMatchesNextParser`, `TestVibePromptIncludesIdeaInterviewAndPlanMdFormat`, `TestCheckpointAfterPlanStep`, `TestWorkspacePlanRoute` counts, `TestAutomationCompleteSavesPlanStepCheckpoint`; web `vibe-idea.test.ts` (prompt helpers, SSR screen/checklist/progress, wiring, contracts).
- [x] **VB-8 — Cost and loop control** · Deps: VB-0
  - Build: per-session token budget (soft warning at 80%, hard stop at 100%) surfaced as stream chunks; plain message when the doom-loop breaker fires (try another approach / hint / stop); at `DefaultMaxSteps` (20) finish with a checkpoint and offer Continue from the same state; cost only when pricing is known (tokens otherwise).
  - Files: `apps/server-go/internal/agent/orchestrator.go`, `apps/server-go/internal/policy/ruleset.go`, `apps/web/src/components/canvas/AgentFeed.tsx`, `docs/API.md`.
  - Verify: a run hitting its budget stops with a clear message and a checkpoint; hitting the step limit offers Continue and continuing keeps context. **Done:** `app_settings.session_token_budget` (0–100,000,000, default 0 off) in Settings → Commands → Budget & loops; `agent.Orchestrator` takes `TokenBudget`/`BudgetUsed`, emits `budget` warning (80%) and hard-stop (100%) events, ends with `finish_reason: "budget_exceeded"` without starting new tool calls, and supports `ApprovalResult.StopRun`; `policy/ruleset.go` carries the doom-loop plain message + three options (`try_another` | `hint` | `stop`), and `POST /runs/{id}/approvals` accepts `guidance`/`hint` (validation, feedback as a blocked `doom_loop` result, stop ends the run). `POST /chat` emits `data-budget` warning/stopped and `data-continue` (`{reason:"max_steps",steps,message,checkpoint_id}`) chunks, saves a named `auto` checkpoint for budget/step-limit stops (`Stopped at token budget` / `Stopped after N steps`), and persists the notice markers for reloads. `AgentFeed` renders budget notices (tokens only unless `cost_usd` is a known number), the doom-loop card (`ApprovalCard`: Try another approach / Give a hint / Stop), and the step-limit Continue card (`onContinue` sends a context-preserving Continue prompt). Tests: Go `TestTokenBudgetWarningAndHardStop`, `TestApprovalStopRunEndsTurnImmediately`, `TestChatBudgetStopsWithMessageAndCheckpoint`, `TestChatStepLimitContinueKeepsContext`, `TestChatDoomLoopGuidance`; web `loop-control.test.ts` (parsers/formatting, SSR notices/doom card, wiring/contracts).
- [x] **VB-5 — Safety review before shipping** · Deps: VB-0
  - Build: `internal/services/safety.go` secret scan of the diff (patterns + entropy; report file/line/type only, never the secret) + new-dependency listing (package.json / requirements.txt / lockfiles) + a read-only security-audit review turn returning `{ severity, file, line, title, plain_explanation, suggested_fix }`; "Ready to ship?" checklist with "Fix it" actions; High-severity secrets block Commit unless overridden with typed confirmation; Go decides the block.
  - Files: `apps/server-go/internal/services/safety.go`, `apps/server-go/internal/httpapi/diff.routes.go`, `apps/web/src/components/canvas/ShipChecklist.tsx`, `docs/API.md`.
  - Verify: a test API key in a change is detected and blocks commit; the finding never shows the full secret; fixing and re-running clears the block. **Done:** `services.SafetyService` scans added diff lines with provider patterns + Shannon entropy on credential assignments (file/line/type only, never the secret; placeholders ignored), lists added/removed/updated dependencies from `package.json` / `requirements.txt` and lockfiles, flags known-bad/suspicious sources, and runs `RunAudit` (read-only security-review prompt, fixed-shape JSON findings parsed + secrets redacted). `GET /workspaces/{id}/ship-review` returns `{ workspace_id, snapshot_id, blocked, blocked_reason, findings, dependencies }`; Go sets `blocked` for high-severity secrets. `POST /workspaces/{id}/pr` gates commit/push on the same scan and returns `403 POLICY_BLOCKED` (`stage: "safety_review"`, findings) unless `override_confirmation: "ship anyway"` (case-insensitive). `POST /workspaces/{id}/ship-review/audit` runs the read-only review turn (only `list_files`/`read_file`/`search_code`/`git_diff` advertised; policy denies mutating calls). New `ShipChecklist.tsx` renders "Ready to ship?" grouped findings, dependency confirmation, "Fix it" (sends a prompt to the agent), "Run security audit", and the typed-confirmation override; wired into the Vibe shell's Ship step and `AgentWorkspace` commit action. Shared contract `packages/shared/src/safety.schema.ts`. Tests: Go `TestSafetyReviewDetectsSecretBlocksAndClearsAfterFix`, `TestSafetyReviewListsNewDependencies`, `TestSafetyPRBlocksHighSecretUntilOverriddenOrFixed`, `TestSafetyPRAllowsTypedOverride`, `TestSafetyAuditParsingAndRedaction`, `TestShipReviewRouteDetectsSecretAndClearsAfterFix`, `TestShipReviewAuditRouteReturnsFixedShapeFindings`, `TestShipReviewAuditIsReadOnly`, `TestShipReviewRouteUnavailableAndUnknownWorkspace`; web `safety-review.test.ts` + shared `safety.test.ts`.
- [x] **VB-7 — Easy shipping (GitHub device login, save & share, zip export)** · Deps: VB-5
  - Build: GitHub device flow (Go requests/polls, Rust opens the browser, token stored encrypted like provider keys, never returned); "Save and share" wraps `pr.go` with a plain message from the summary (after VB-5); zip export of tracked files respecting `.gitignore` (no `.git`, `.env*`); keep the PAT option.
  - Files: `apps/server-go/internal/services/github_login.go`, `apps/server-go/internal/services/pr.go`, `apps/server-go/internal/httpapi/diff.routes.go`, `apps/desktop/src-tauri/src/main.rs`, `apps/web/src/components/modals/ConnectGitHubDialog.tsx`, `docs/API.md`.
  - Verify: a user with no token connects GitHub and opens a PR; the token never appears in logs or API responses; the zip excludes `.git`, `.env*` and ignored files. **Done:** `services.GitHubLoginService` drives GitHub's OAuth device flow (`POST /workspaces/{id}/github/device` → `user_code`/`verification_uri`/`device_code`/`interval`/`expires_in`; `POST .../device/poll` → `pending|authorized|expired`) using `VIBE_GITHUB_CLIENT_ID`; on authorization the access token is encrypted and saved through `WorkspaceService` (same keyring/AES-GCM path as a PAT, only `has_pat` exposed) and never returned or logged. Rust `open_external` validates http(s) URLs, opens the browser with `xdg-open` via argv (no shell), and is exposed to the SPA as `openExternal`; `ConnectGitHubDialog.tsx` shows the code, auto-opens/links GitHub, polls at the GitHub interval, and keeps a personal-access-token fallback. Save and share wraps `POST /workspaces/{id}/pr`: when title/commit copy is omitted, Go derives a plain title/body/commit message from the latest VB-1 `data-summary` (`ship_plain.go`), with the VB-5 safety gate still blocking high-severity secrets. `SnapshotService.ExportZip` archives `git ls-files -z` tracked files with Go `archive/zip`, excluding `.git`, every `.env*`, symlinks and out-of-repo paths (`POST /workspaces/{id}/export/zip`); `ShipChecklist` adds Connect GitHub, Save and share, and Export as zip. Shared contract `packages/shared/src/shipping.schema.ts`. Tests: Go `TestGitHubDeviceFlowStoresEncryptedTokenNeverReturnsIt`, `TestGitHubDeviceFlowValidationAndExpiry`, `TestWorkspaceExportZipExcludesGitEnvAndIgnored`, `TestPRSaveAndShareDerivesPlainMessageFromSummary`, `TestGitHubDeviceConnectThenOpenPR`, `TestGitHubDeviceRouteNotConfigured`, `TestWorkspaceZipExportRoute`; shared `shipping.test.ts`; web `shipping.test.ts`; Rust `validate_external_url` unit tests.
- [x] **VB-9 — Explain mode** · Deps: VB-0
  - Build: `/explain` composer command (`lib/composer-menus.ts`) + "Explain this" on files, errors and diffs, run through Chat Mode or a read-only session; beginner prompt (short, analogy, offer deeper); glossary tooltips shared with VB-1.
  - Files: `apps/web/src/lib/composer-menus.ts`, `apps/web/src/lib/glossary.ts`, `apps/server-go/internal/agent/prompts.go`.
  - Verify: explaining a file or error changes nothing on disk; Vibe explanations avoid unexplained jargon. **Done:** `/explain` is a composer slash command (`composer-menus.ts`, inserts `/explain `; Chat Mode offers it too) and `lib/explain.ts` builds the beginner prompts for files, preview errors, diffs and pasted text. "Explain this" actions live on `FilesPanel` (file preview), `PreviewPanel` (preview error logs), `TurnDiffCard` and `DiffViewerCard`, queued through the session store (`queuedExplainPrompt`). `AgentWorkspace` sends every explain turn with `explain: true` and Go (`chatRequestBody.Explain`) forces that turn to `read_only` permissions (policy denies writes/commands), skips plan/summary blocks and turn snapshots, and adds the VB-9 beginner contract in `agent/prompts.go` (`Explain` option, `explainPromptGuidance`: short plain words, everyday analogy, offer a deeper version, explain jargon; Vibe lists the shared glossary words). `GlossaryText`/`GlossaryTerm` (`components/agents/glossary-text.tsx`) render VB-1's expanded `lib/glossary.ts` as tooltips in the SummaryCard and in Vibe assistant Markdown (`MarkdownText glossary`), so Vibe explanations never leave jargon unexplained. Tests: Go `TestExplainPromptGuidanceVibeAndCode`, `TestExplainTurnIsReadOnlyAndUsesExplainPrompt`; web `explain.test.ts` (command parsing/prompts/glossary SSR/SSR wiring + Go contract).
- [x] **VB-10 — Screenshot-to-UI** · Deps: VB-3
  - Build: "Match this design" attaches an image and sets a prompt template; vision gate offers switching to a vision model when the current one cannot see images; before/after preview using VB-3; pair with FR-3 skills when they exist.
  - Files: `apps/web/src/components/composer/FloatingComposer.tsx`, `apps/web/src/lib/attachment-drafts.ts`.
  - Verify: with a vision model an attached screenshot leads to matching changes; with a text-only model the user gets the clear vision-gate message. **Done:** `attachment-drafts.ts` adds the VB-10 helpers (`MATCH_DESIGN_ACCEPT`, `MATCH_DESIGN_PROMPT`, `buildMatchDesignPrompt`, `validateMatchDesignFile` image-only check, `hasImageAttachment`, `visionGateMessage`, `findVisionModel`, and `purpose: 'design'` on drafts). `FloatingComposer.tsx` adds the **Match this design** button + image-only picker (Code/Vibe), which attaches the screenshot as a design draft and sets/appends the prompt template (layout, spacing, typography, colours, existing components/tokens, keep behaviour, use a design/UI skill if one is available — FR-3 skills are Phase 15 and the conditional line pairs with them when they land, and run the preview before/after). The vision gate checks the live `/models` `supports_vision` flag with the shared static catalog as fail-closed fallback: with an image attached and a text-only model it shows the clear inline message + a one-click **Switch to <vision model>** button (or **Choose a vision model** opening the model picker) and disables Send; Go's existing 422 vision-gate message remains the enforcement. `AgentWorkspace` records the uploaded design attachment id in the session store; `PreviewPanel` shows a **Before / after** comparison (design reference vs the live VB-3 preview iframe in `data-before-after`). Tests: existing Go `TestChatAttachmentsVisionModel` / `TestChatAttachmentsTextOnlyModelRejectsImages` + web `screenshot-ui.test.ts`.

**Definition of Done — Phase 7:** the Cockpit is the first screen and starts all three modes in two clicks; Vibe mode guides idea → plan → build → preview → ship with plain-language summaries, required plan approval, `ask_user` questions, automatic checkpoints and a safety review; Code and Chat modes are unchanged; `cockpit.md` and `vibe.md` acceptance criteria are met and their verification notes updated.

---

## Roadmap rules for Phases 8–16

The local specs below govern design and acceptance. This tracked queue carries the implementation scope for fresh clones. Read the relevant local section when available and resolve missing design decisions before implementing them. Existing language, approval, secret and tool boundaries still apply. Each slice includes its tests and matching contract updates. Go paths below are relative to `apps/server-go/internal`, web paths to `apps/web/src`.

**HD-8 · MCP release gate.** Before any MCP wiring, document the security model, require app-level configuration, scrub child environments, sandbox or block execution, enforce per-call approvals and grants, limit result size and treat metadata as untrusted. Record evidence in `docs/SECURITY.md` and `docs/TESTING.md`. This gate also applies if BR-3 uses MCP.

## Phase 8 — Security hardening

Source: `HARDENING.md Part A`.

- [x] **HD-1 — Isolate Git operations from repository hooks** · Deps: none
  - Build: Set hooksPath to /dev/null and fsmonitor to false on every Git invocation, including stdin and Force paths. Preserve existing authentication settings.
  - Files: Go services/git.go, Force and tools Git callers, internal/securitytest, docs/TESTING.md.
  - Verify: MV-016 and MV-017 exercise both helpers with harmless local fixtures. Neither callback runs and ordinary Git operations succeed.
- [x] **HD-2 — Bound Files preview reads** · Deps: none
  - Build: Read at most the 2 MiB preview limit plus one byte after path validation. Preserve truncation and binary handling.
  - Files: Go httpapi/workspaces.files.routes.go and handler tests.
  - Verify: Preview a sparse 3 GiB file with less than 16 MiB allocated. Check exact-limit and protected files.
- [x] **HD-3 — Reject provider redirects** · Deps: none
  - Build: Apply a shared no-redirect policy to both protocols and model discovery. Return a clear error without credentials.
  - Files: Go agent/{llm,messages_client}.go, services/providers.go and tests.
  - Verify: A local 307 fixture receives one request and its destination receives none. Check direct streaming still works.
- [x] **HD-4 — Validate citation links** · Deps: none
  - Build: Keep only absolute HTTP(S) URLs and cap citation fields in Go. Render other sources as plain text in React.
  - Files: Go agent/stream.go, messages_client.go, web components/agents/citations.tsx and tests.
  - Verify: Cover missing, relative and unsupported URLs, long titles and valid links in Go and Vitest.
- [x] **HD-5 — Enforce debug-only origins** · Deps: none
  - Build: Remove inherited VIBE_DEV_ORIGINS from the release sidecar environment and keep the debug opt-in.
  - Files: desktop/src-tauri/src/supervisor.rs, Go httpapi/router_test.go, docs/ENVIRONMENT.md.
  - Verify: Launch release with the variable set and confirm dev origins fail while desktop requests and debug opt-in work.
- [x] **HD-6 — Limit release workflow permissions** · Deps: none
  - Build: Pin the reusable workflow to a reviewed SHA, default to read access and scope write access to publishing. Configure dependency updates and document upstream branch and tag protections.
  - Files: .github/workflows/release.yml, dependency update configuration, docs/SECURITY.md.
  - Verify: Review effective permissions and pin, verify upstream protections and run the release build without publishing.
- [x] **HD-7 — Reconcile security documentation** · Deps: HD-1, HD-2, HD-3, HD-4, HD-5, HD-6
  - Build: Describe verified preview, Force cleanup, provider, citation, MCP and origin behavior. Correct stale checkpoint comments and flag future transcript sharing.
  - Files: docs/SECURITY.md, Go force/runtime.go.
  - Verify: Trace each claim to a test or caller and distinguish proposed controls from deployed ones.
- [x] **HD-9 — Close review and CI coverage gaps** · Deps: HD-3
  - Build: Run the Go suite on the declared toolchain. Check worktree cleanup ownership and containment, provider parity and dependency changes since v0.2.1. Add path resolution fuzz coverage and CI checks for Go, Cargo, pnpm and Python.
  - Files: .github/workflows/, Go force/worktree_gc.go, agent/llm.go, tools tests, docs/TESTING.md.
  - Verify: Record all four scanner results, review outcomes and Go test results. Confirm path containment on symlink, Unicode and traversal fixtures.

**Phase 8 acceptance.** Record regression evidence and documentation for each control. HD-8 remains a separate prerequisite for MCP.

## Phase 9 — Model Orchestration, Verification & Evaluation

Source: local `HARDENING.md` Part B and [PRD V2.15](PRD.md). All slices below are planned. Roles are opt-in for Code, including explicitly launched Force runs. Keep Chat, Vibe and roles-off behavior unchanged. Follow document order. MR-12 defines what to test before MR-11 runs checks. MR-8 through MR-10 stay deferred.

### 9A · Configure and route model calls

- [x] **MR-1 — Store role assignments and enforce eligibility** · Deps: HD-3
  - Build: Define Orchestrator, Executor, Verifier, Judge, Memory and Fallback slots. Store defaults and per-session overrides. Allow shared model IDs with independent contexts. Go validates allowed_roles, keeps the Executor as the session model and clears incompatible assignments on conversion.
  - Files: Go db/, agent/profiles.go, services/sessions.go, httpapi/, packages/shared, docs/API.md and docs/DATABASE.md.
  - Verify: Round-trip and fork Code settings. Reject incomplete assignments and Chat or Vibe overrides with 422. Ignore stale disallowed settings and preserve legacy sessions.
- [x] **MR-2 — Recover a failed provider call** · Deps: MR-1
  - Build: Limit fallback to an explicitly selected compatible model. Discard partial output, emit data-fallback and use a five-minute provider breaker. Retry only the failed model call within its original role and permissions.
  - Files: Go agent/roles.go, provider clients, shared events, docs/API.md and docs/SECURITY.md.
  - Verify: Cover exhausted retries, throttling, outages and context limits. Skip auth failures, denied actions, refusals, incompatible inputs and cancellation. Test one-hop recovery, breaker expiry and zero tool replays.
- [x] **MR-3 — Produce a validated planning Brief** · Deps: MR-1, MR-2
  - Build: Use a read-only Orchestrator with up to six turns. Preserve follow-up context and optional Brief review. Pause for questions, allow one format repair and disclose raw-prompt fallback. Support /direct for one turn.
  - Files: Go agent/roles.go, httpapi/chat.routes.go, packages/shared and docs/API.md.
  - Verify: Enforce 16 KiB, 20 steps and 30 files. Reject unknown fields, exclude protected paths and prove a Brief cannot change permissions. Exercise questions, edits, bypass and invalid output.
- [x] **MR-4 — Hand off to the existing execution loop** · Deps: MR-3
  - Build: Deliver the original request verbatim with the validated Brief as guidance. Use the existing tools, snapshot and approval flow. Emit role-start and role-end, return a change summary and preserve the last Brief and report for follow-ups.
  - Files: Go agent/{roles,orchestrator}.go, httpapi/chat.routes.go, packages/shared and docs/API.md.
  - Verify: The original request takes precedence on conflict. Approvals still pause, cancellation stops the turn and no second planner review or retry loop runs here.
- [x] **MR-5 — Configure roles in the composer** · Deps: MR-4
  - Build: Add Settings defaults, per-session presets, keyboard-accessible selectors, optional Brief approval, role labels and fallback notices. Explain provider data sharing, model compatibility, estimated cost when known and configurable correction limits. Hide unavailable capabilities.
  - Files: Web settings, composer and canvas components, session store, DESIGN.md.
  - Verify: Exercise one shared model and distinct providers, warnings, explicit consent and keyboard navigation. Snapshot unchanged Chat, Vibe and single-model views.
- [x] **MR-6 — Reconcile usage by role and attempt** · Deps: MR-5, C2
  - Build: Link each model call to its parent turn, logical role, attempt and fallback origin. Aggregate in Go and extend existing Cockpit usage with by_role. Preserve unknown cost as null.
  - Files: Go db/ and usage services, packages/shared, web Cockpit, cockpit.md, docs/API.md and docs/DATABASE.md.
  - Verify: Include failed calls with reported usage, corrections and fallbacks exactly once. Reconcile provider, role and total views. Store no prompt, response or tool output in usage.

### 9B · Execute and verify against the original objective

- [x] **MR-7 — Map Code model assignments onto Force ranks** · Deps: MR-6, P5.10
  - Build: On explicit Force launch, pass the Brief to the Major, route Privates to the Executor model and assign the Verifier model to the read-only Captain. Reuse Phase 5 scheduling, worktrees, board, budgets, verdict and Apply. Keep ordinary Code turns single-worker.
  - Files: Go force/runtime.go, httpapi/force.routes.go, shared Force contracts, ForcePanel.tsx and Phase 5 smoke fixtures.
  - Verify: Two Privates use separate existing worktrees. Confirm one task board, one Captain verdict and no nested Force launch. Stop and Continue preserve assignments and pending approvals. No automatic Apply.
- [x] **MR-12 — Generate evaluation criteria before execution** · Deps: MR-3, MR-4
  - Build: Extend the same Brief with stable criterion IDs, expected behavior, required flags, check types and evidence requirements for correctness, edge cases and regressions. Freeze the approved version before dispatch. Let Go map declarative checks to permitted runners.
  - Files: Shared Brief schema, Go agent/roles.go, evaluation validation tests, Brief card and docs/API.md.
  - Verify: A login fixture covers success, invalid credentials, empty inputs and regressions. Reject arbitrary commands and duplicate IDs. A changed objective requires a new version and invalidates prior evidence.
- [x] **MR-11 — Verify a specific candidate independently** · Deps: MR-7, MR-12
  - Build: In a separate context, request approved unit, integration, lint, type, build and E2E checks on the exact candidate. For Force use a disposable combined snapshot of selected branches. Go invokes existing sandbox and approval paths. Record bounded evidence, exit status and candidate identity. Keep the Captain read-only.
  - Files: Go agent/verification.go, force/ candidate preparation, existing tools and policy adapters, shared evidence types and docs/SECURITY.md.
  - Verify: Catch an integration failure across individually passing branches. Check failure, unavailable runner, denied command, timeout, cancellation and cleanup. No workspace mutation. Browser checks remain unavailable until BR-4.
- [x] **MR-13 — Judge objective coverage independently** · Deps: MR-11
  - Build: Give a separate read-only Judge the original request, frozen criteria, candidate diff and evidence. Require per-criterion findings and evidence references. Go validates coverage and derives the verdict. Display optional advisory scores only for supported assessments.
  - Files: Go agent/evaluation.go, packages/shared, HTTP stream adapters and docs/API.md.
  - Verify: Catch a missing requirement despite green tests. Reject invented evidence, outdated results and malformed assessments. A high score cannot pass a required failure, blocked check or policy violation.
- [x] **MR-14 — Route bounded corrections to the responsible worker** · Deps: MR-13
  - Build: Track one shared correction budget per parent turn, default two retries after the initial attempt, configurable down to zero. Route actionable findings to the original Executor or owning Private. Reverify the changed candidate and rejudge against the same criteria. Persist remaining attempts across restarts.
  - Files: Go agent/roles.go, force/runtime.go, db/ run state, shared progress events and docs/DATABASE.md.
  - Verify: Exercise fail then pass, repeated failure, no progress, restart and concurrent findings. Stop on cancellation, exhausted budgets, missing approvals or unsafe actions. No replay of prior side effects or provider fallback on test failures.

### 9C · Human review and lessons

- [x] **MR-16 — Present the final report for human review** · Deps: MR-14, P5.6
  - Build: Show the candidate diff, each criterion and evidence, missing checks, Judge findings, corrections, fallback calls and usage. Offer request changes or accept. Force retains its existing explicit Apply action and conflict checks. A changed selection or diff invalidates the verdict.
  - Files: Web canvas and Force panel, Go report service, shared report types, DESIGN.md, docs/API.md and docs/TESTING.md.
  - Verify: Reopen a report after restart. Exercise pass, failed and incomplete states, keyboard review and stale candidates. Acceptance never commits, pushes or applies automatically.
- [x] **MR-15 — Propose reusable lessons from reviewed outcomes** · Deps: MR-16
  - Build: The optional Memory model derives a short root cause, proven fix and prevention rule from reviewed, redacted evidence. Emit a proposal only. Test the handoff against an in-memory receiver and keep persistence unavailable until MA-2 and MA-3 are integrated.
  - Files: Go agent/lessons.go, shared proposal schema, web report action and docs/SECURITY.md.
  - Verify: Check reviewed fixes, rejected findings, no useful lesson, secret filtering and cancellation. No model writes files. The Phase 12 integration test proves approved lessons reach the next session.

**Phase 9 acceptance.** Exercise both a Code turn and an explicit two-Private Force run with two opted-in providers and an unavailable endpoint. Demonstrate fallback, a failing check, bounded correction, independent reassessment, human review and a lesson proposal. Confirm roles-off parity, exact usage and no implicit Apply. Phase 12 owns the durable memory round trip.

## Phase 10 — Custom themes

Source: `advance-features.md §3`.

- [x] **TH-1 — Theme schema, derivation and apply** · Deps: none
  - Build: `theme.schema.ts` (seeds, wallpapers, limits); `deriveTokens(seed, mode)` building every token for both modes; apply and remove through CSS custom properties; contrast fixer using the existing helpers; built-in themes expressed as read-only themes without changing their rendered values.
  - Files: `packages/shared/src/theme.schema.ts`, `apps/web/src/lib/theme-derive.ts`, `apps/web/src/lib/theme.ts`, `apps/web/src/lib/theme-contrast.ts`, `apps/web/src/lib/__tests__/theme-derive.test.ts`.
  - Verify: for random seeds, every token exists in both modes and every `DESIGN.md` §2.7 pair meets its threshold; built-in themes render exactly as before; schema rejects bad colours and oversized files.
- [ ] **TH-2 — Theme storage and one-click apply** · Deps: TH-1
  - Build: `themes` table; routes to list, get, create, update, delete and activate; Settings → Appearance lists built-in and saved themes with one-click apply; `localStorage` cache and `/theme.js` extension for no-flash launch; fall back to built-in palettes if a theme fails validation.
  - Files: `apps/server-go/internal/db/migrations.go`, `apps/server-go/internal/services/themes.go`, `apps/server-go/internal/httpapi/themes.routes.go`, `apps/web/src/components/settings/AppearanceSection.tsx`, `apps/web/src/lib/theme-bootstrap.ts`, `docs/API.md`, `docs/DATABASE.md`.
  - Verify: a saved theme applies on the next launch before first paint; a corrupt stored theme falls back safely; Go and web tests.
- [ ] **TH-3 — `/theme` generator** · Deps: TH-2
  - Build: `/theme` slash entry; prompt and image input panel; tool-less structured-output turn; Go validation; contrast fixing; live preview with Apply, Tweak, Regenerate, Save, Export and Cancel; vision-gating message.
  - Files: `apps/web/src/lib/composer-menus.ts`, `apps/web/src/components/theme/ThemeStudio.tsx`, `apps/server-go/internal/services/themegen.go`, `apps/server-go/internal/httpapi/themes.routes.go`, `apps/server-go/internal/agent/prompts.go`.
  - Verify: a text prompt and a screenshot each produce a valid theme; invalid model output is retried once then reported; Cancel restores the previous theme; no provider key or private data goes into the prompt.
- [ ] **TH-4 — Syntax tokens and highlighter** · Deps: TH-1
  - Build: `--syntax-*` tokens in both built-in themes; wire CSS-variable syntax theme into Shiki (`agent-code.tsx`); contrast tests.
  - Files: `apps/web/src/index.css`, `apps/web/src/components/agents/agent-code.tsx`, `apps/web/src/lib/__tests__/theme-tokens.test.ts`.
  - Verify: built-in themes look unchanged; a custom theme changes code colours; every syntax colour meets contrast on the code background.
- [ ] **TH-5 — Wallpapers for Home and empty chat** · Deps: TH-2, C0
  - Build: `gradient` and `image` wallpaper types; Home (Cockpit) and empty-chat placement behind content; scrim control; image import with size, type and dimension checks and metadata stripping; assets stored by Go and delivered as blob URLs.
  - Files: `apps/web/src/components/theme/Wallpaper.tsx`, `apps/web/src/pages/CockpitPage.tsx`, `apps/web/src/components/canvas/ChatModeWelcome.tsx`, `apps/server-go/internal/services/themes.go`, `DESIGN.md`.
  - Verify: wallpapers appear only on the allowed surfaces; text contrast holds with the scrim; an oversized or wrong-type image is rejected.
- [ ] **TH-6 — Animated presets and motion guards** · Deps: TH-5
  - Build: bundled animated presets with bounded parameters; pause on hidden or unfocused window; stop under reduced motion; frame cap; "Wallpaper motion" toggle; `DESIGN.md` motion exception.
  - Files: `apps/web/src/components/theme/presets/`, `apps/web/src/components/theme/Wallpaper.tsx`, `DESIGN.md`.
  - Verify: animation stops when hidden and under reduced motion; CPU use stays within an agreed budget on a reference machine; a theme cannot reference a preset that does not exist.
- [ ] **TH-7 — Import, export and sharing** · Deps: TH-2
  - Build: `.vibetheme` export and import with full validation; duplicate id handling; preview before import; never load remote URLs.
  - Files: `apps/web/src/components/theme/ThemeImportDialog.tsx`, `apps/server-go/internal/services/themes.go`, `packages/shared/src/theme.schema.ts`.
  - Verify: a malformed or oversized file is rejected with a clear message; export then import reproduces the theme; a theme with a remote URL is rejected.

**Phase 10 acceptance.** Round-trip a validated pack and restore built-ins. Check contrast in both modes and reduced motion.

## Phase 10A — Mammoth and Sabretooth integration

**Day zero starts at BOT-1 in parallel with Phase 10.** Neither bot depends on themes or on the other bot shipping. Vibe supplies one restricted local bridge and one canvas host pattern. Each sibling must prove its own read-only connection to a real Vibe build during its P0. Keep capabilities disabled until their own checks pass.

| Sibling and pinned source | Vibe work by sibling milestone |
| --- | --- |
| Mammoth · [architecture](https://github.com/climin-ai/mammoth/blob/7c4fbd7e6524f9469cb116b74af2f3e97229cc1c59c3176d6ca0013e158c22d8/architecture.md) · [plan](https://github.com/climin-ai/mammoth/blob/7c4fbd7e6524f9469cb116b74af2f3e97229cc1c59c3176d6ca0013e158c22d8/plan.md) | P0 pairing, P1 host, P2 context invalidation, P3 text, P4 consent, P5 approved delegation, P6 voice, P7 compatibility |
| Sabretooth · [architecture](https://github.com/climin-ai/sabretooth/blob/4a750a61bf206733cd2838848329ca6250977fea211918131b52a92356574289/architecture.md) · [plan](https://github.com/climin-ai/sabretooth/blob/4a750a61bf206733cd2838848329ca6250977fea211918131b52a92356574289/plan.md) | P0 pairing, P1 goal binding, P2 bounded execution, P3 verification and recovery, P4 host and controls, P5–P6 factory workflows, P7 compatibility |

**Ownership.** Vibe owns workspace and session identity, conversation, approvals, sandboxed tools, Git, Force and review. Mammoth owns sensing, shutter, interruption policy, memory and voice. Sabretooth owns Goal Contracts, iteration history, spending decisions, cloud jobs and Mission Control. Each process owns its data and lifetime. Neither sibling reads Vibe’s database or runs local project commands. Their optional escalation channel carries a redacted notification and confers no Vibe authority.

### Shared day-zero connection · both P0.1–P0.8

- [ ] **BOT-1 — Record the platform contract and baseline** · Deps: HD-7, C3
  - Build: Read both siblings’ pinned architecture and plan links at the start of Phase 10A. Record the shared bridge and separate bot scopes in Vibe’s PRD and architecture. Inventory the actual router, bootstrap, selection stores, evidence, stop and Force limits. Match capability IDs and revisions to each P0 compatibility record.
  - Files: `PRD.md`, `ARCHITECTURE.md`, `docs/API.md`, `docs/TESTING.md`.
  - Verify: Open two disposable Git workspaces and a workspace-free Chat session. Record selection and window changes. Demonstrate why the webview’s `vibe_bootstrap` and ordinary operator token cannot be handed to a bot.
- [ ] **BOT-2 — Export bridge v1 contracts** · Deps: BOT-1
  - Build: Define hello, protocol version, peer and launch identity, capabilities, expiry, revocation and presence in Vibe’s private shared package. Export versioned schemas and sanitized conformance fixtures for both Go clients without checkout-relative imports.
  - Files: `packages/shared/src/bot-bridge.schema.ts`, `packages/shared/src/index.ts`, shared tests, `docs/API.md`.
  - Verify: Validate fixtures in Zod and Go. Reject unknown actions and incompatible versions. Exercise duplicate event IDs, sequence gaps and a new launch requiring a fresh snapshot.
- [ ] **BOT-3 — Specify local pairing and revocation** · Deps: BOT-2
  - Build: Review the proposed user-private runtime socket for discovery, peer checks, expiring confirmation tied to the requesting instance, restart authentication and immediate revocation. Specify separate per-bot grants held in Go memory. Keep discovery separate from loopback transport.
  - Files: `docs/SECURITY.md`, `docs/API.md`, Go bridge policy tests.
  - Verify: Cover impersonation, same-user unapproved peers, stale prompts and cross-bot token reuse. No port probing, grants in URLs, or reuse of provider, operator or automation credentials.
- [ ] **BOT-4 — Pair one named bot through Vibe** · Deps: BOT-3
  - Build: Add explicit pair, deny and revoke in existing Settings. Implement the reviewed rendezvous in Go. Issue short-lived read-only grants to the confirmed instance. Keep peer credentials out of TypeScript and persistent storage.
  - Files: Go `bots/`, web `components/settings/SecuritySection.tsx`, `docs/SECURITY.md`.
  - Verify: Pair each bot independently. Deny or revoke one without affecting the other. Restart Vibe and reject stale grants. Declining leaves no access.
- [ ] **BOT-5 — Publish authoritative presence and selection** · Deps: BOT-2
  - Build: Report visible, minimized and closing from Tauri. Combine canvas readiness, selection revision, nullable workspace and session IDs and mode in Go. Clear stale selection during navigation. Never infer focus from recency.
  - Files: `apps/desktop/src-tauri/src/main.rs`, web `pages/WorkspacePage.tsx`, `store/{workspace,session}-store.tsx`, Go `bots/`.
  - Verify: Switch folders, sessions, Chat, Code, Vibe Mode and Cockpit. An unfocused visible window stays visible. No prompt, draft, attachment or file content enters presence.
- [ ] **BOT-6 — Serve a read-only snapshot and ordered events** · Deps: BOT-4, BOT-5
  - Build: Mount a restricted Go adapter isolated from operator routes. Enforce loopback peer, exact Host, timing-safe launch authentication and per-operation scope. Send a snapshot and bounded ordered updates. Expire streams on revocation.
  - Files: Go `httpapi/{router,middleware,bots.routes}.go`, `bots/`, route tests, `docs/API.md`.
  - Verify: A presence grant can read only consented fields. Reject operator endpoints, writes, wrong peers and expired grants. Reconnect after a gap using a snapshot without replaying actions.
- [ ] **BOT-7 — Prove Mammoth P0 with real processes** · Deps: BOT-6
  - Build: Exercise the Mammoth Go client and Vibe in both startup orders. Record synthetic selection and visibility traces with both revisions.
  - Files: `scripts/smoke/`, `docs/TESTING.md`.
  - Verify: Switch, minimize, restore, revoke and restart. Confirm correct IDs, no stale access, no media capture, turns, provider calls or project changes.
- [ ] **BOT-8 — Prove Sabretooth P0 and pin the P1 target** · Deps: BOT-6
  - Build: Repeat the real read-only exchange with Sabretooth Go. Expose the authorized identity for explicit goal binding. Distinguish the selected tab from a previously confirmed workspace.
  - Files: Go `bots/`, `scripts/smoke/`, `docs/TESTING.md`.
  - Verify: Revoke and restart in both launch orders. A tab switch never retargets a goal. A missing, replaced or revoked target blocks future dispatch. Count zero created sessions, turns, jobs and mutations.

### Shared presentation and execution services

- [ ] **BOT-9 — Host distinct sibling avatars in the existing canvas** · Deps: BOT-6
  - Build: Consume pinned, reviewed component exports with scoped CSS and one React runtime. Use a common accessible 64 px slot per bot. Default to Mammoth’s blue Clover and Sabretooth’s amber fanged Cat. Support either alone, both or neither.
  - Files: Web `components/canvas/{AgentWorkspace,AgentFeed}.tsx`, bot host and tests, `DESIGN.md`.
  - Verify: Check both themes, keyboard, reduced motion, distinct names and states, and the two-second thinking orb. Preserve composer drafts, attachments, scroll and focus. No preview entry points or hardcoded sibling paths.
- [ ] **BOT-10 — Transfer each avatar between canvas and HUD** · Deps: BOT-9
  - Build: Use per-bot host generations, readiness, release acknowledgement and expiring display grants. Each sibling owns its 96 px avatar in a 144 px desktop HUD while Vibe is minimized or closed. Restore the intended conversation only on deliberate activation.
  - Files: Go `bots/`, web canvas host, Tauri window events, `docs/TESTING.md`.
  - Verify: Exercise Mammoth P1 and Sabretooth P4 independently through close, reopen, rapid switches and crashed peers. No duplicate avatar, focus theft or action on restore. Pausing a goal never toggles Mammoth’s shutter.
- [ ] **BOT-11 — Persist caller-scoped action receipts** · Deps: BOT-6
  - Build: Store peer, stable intent ID, payload digest, authorized target, expiry and outcome before dispatch. Correlate created sessions and run IDs. Expose scoped lookup and reconcile interrupted writes. Keep unknown outcomes blocked.
  - Files: Shared action schemas, Go `db/{migrations,queries}.go`, `bots/`, `docs/DATABASE.md`, `docs/API.md`.
  - Verify: Concurrent duplicates return one receipt. Conflicting reuse fails. Lose the acknowledgement, crash before recording a run ID and recover without resubmission. Peers cannot read each other’s records.
- [ ] **BOT-12 — Delegate approved turns through the existing engine** · Deps: BOT-11, VB-2, VB-11
  - Build: Require a reviewed Mammoth intent (MAM-4) or a pinned Sabretooth goal with an enforceable allowance and stop path (SAB-1–SAB-3). Recheck scope, identity, session kind, permission mode and busy state in Go. Resolve or create the intended session once. Vibe owns the stream, questions, plan approval, tool policy, jail, sandbox and snapshots. Test with fixtures until the caller’s gates pass.
  - Files: Go `bots/`, `services/sessions.go`, `httpapi/{sessions.routes,chat.routes}.go`, integration tests.
  - Verify: Exercise denial, stale context, disconnect and session conflict. Preserve workspace-free Chat and existing Code and Vibe Mode defaults. No new tool, implicit approval or automatic retry.
- [ ] **BOT-13 — Reuse explicit Force launch and review** · Deps: BOT-11, P5.10, MR-16
  - Build: Require a separately authorized Force choice and existing launch checks. Correlate status, stop, selected workers, branch tips, diffs and report. Preserve the Captain, worker worktrees and human Apply decision.
  - Files: Go `httpapi/force.routes.go`, `force/{runtime,apply}.go`, Force tests, `docs/API.md`.
  - Verify: A normal turn never launches Force. Reject wrong targets and stale selections. A verdict, accepted report or goal cannot implicitly apply, commit, push or deploy.

### Mammoth · ambient assistance in Vibe

- [ ] **MAM-1 — Supply minimal context for Mammoth P2–P3** · Deps: BOT-7
  - Build: Grant selected context separately from presence. Return bounded change counts, run status, sanitized failure category and freshness. Invalidate pending suggestions when selection, launch or access changes.
  - Files: Go `bots/`, session, diff and Force services, shared schemas and `docs/API.md`.
  - Verify: Test stale replies, quiet idle time, missing Git, disconnected Vibe and Chat with no workspace. No raw patch, terminal log, transcript or draft crosses the bridge.
- [ ] **MAM-2 — Render suggestions and route explicit replies** · Deps: MAM-1, BOT-10
  - Build: Bind display-only messages to origin, suggestion ID, destination and expiry. Route an explicit Mammoth reply through Vibe Go to Mammoth. Leave ordinary composer submissions on the existing path.
  - Files: Web `components/canvas/AgentFeed.tsx`, `components/composer/FloatingComposer.tsx`, Go `bots/`, shared message fixtures.
  - Verify: Complete Mammoth P3 with one suggestion and one reply in the correct conversation. Dismissal, silence, display, restart and HUD activation never invoke `POST /chat`.
- [ ] **MAM-3 — Reflect Mammoth P4 privacy controls** · Deps: MAM-2
  - Build: Present separate camera, microphone, one-shot screen and remote evaluation opt-ins in Settings. Mirror the authoritative shutter and consent generation from Mammoth. Clear pending effects on closure or disconnect.
  - Files: Web `components/settings/`, canvas host, Go `bots/`, `docs/SECURITY.md`.
  - Verify: Pairing never enables sensing. Test refusal, revocation, shutter during a pending cue and late callbacks. Vibe receives no raw media and cannot reopen capture on reconnect.
- [ ] **MAM-4 — Confirm one reviewed handoff for Mammoth P5** · Deps: MAM-3, BOT-12, BOT-13
  - Build: Show the editable prompt, target, mode and action. Bind acceptance to the final content, selection revision and short-lived approval in Go. Invalidate on change. Require a separate Force choice.
  - Files: Web canvas approval controls, Go `bots/`, shared intent tests, `docs/TESTING.md`.
  - Verify: A failing-build suggestion creates one intended turn on acceptance. Editing after approval, dismissal, expiry, wrong session, repeated clicks and disconnect never create an extra run. Plan, tool and Apply approvals remain separate.
- [ ] **MAM-5 — Mirror authorized voice activity for Mammoth P6** · Deps: MAM-4
  - Build: Show the composer effect from state and numeric level only. Hand presentation back to the HUD when minimized. Keep capture, playback and interruption in Mammoth. Bind a spoken response to one current reviewed proposal.
  - Files: Web composer and canvas host, Go `bots/`, shared activity schema, `DESIGN.md`.
  - Verify: Test interruption, shutter, ambiguous assent and session switch. Require canvas confirmation when ambiguous. Only one effect appears and no audio stream enters Vibe.

### Sabretooth · bounded engineering goals in Vibe

- [ ] **SAB-1 — Negotiate a hard per-action allowance for Sabretooth P2** · Deps: BOT-8, BOT-11, C2
  - Build: Bind goal revision, approved workspace, allowed operations, expiry, token and API cost reservations to one action. Report enforceable bounds and final usage by receipt. Sabretooth owns cumulative limits. Reject unknown prices or unbounded requests.
  - Files: Shared allowance schema, Go `bots/`, `services/usage.go`, `docs/API.md`.
  - Verify: Test exact fit, one unit over, stale revision, conflicting reservations, duplicate settlement and a missing price. Unknown cost stays unknown. A mere usage report cannot authorize spending.
- [ ] **SAB-2 — Enforce delegated limits across Vibe calls** · Deps: SAB-1, BOT-12, BOT-13, MR-14
  - Build: Enforce the accepted allowance before billable work across planning, execution, concurrent workers, corrections and fallback. The baseline Force `token_ceiling` is zero (unlimited). Require a proven upper bound or disable that operation. Preserve normal interactive defaults.
  - Files: Go `agent/`, `force/{runtime,budgets}.go`, `bots/`, usage and concurrency tests.
  - Verify: Exhaust the shared allowance mid-run with counting providers. Race workers, retry a correction, disconnect and expire the deadline. No excess call starts. A denied Force run creates no worker.
- [ ] **SAB-3 — Track and stop the exact delegated run** · Deps: SAB-2
  - Build: Expose scoped stop and terminal reconciliation for single turns. Reconcile the documented `POST /runs/{id}/stop` with its absence from the baseline router. Reuse Force stop. Keep cancellation pending until confirmed and retain final charges.
  - Files: Go `httpapi/{router,chat.routes,force.routes}.go`, `bots/`, `docs/API.md`.
  - Verify: Complete Sabretooth P2 with bounded Code, approved Vibe planning and explicit Force runs. Stop a live turn and Force run, reject another caller’s stop and reconnect after a lost response without launching a replacement.
- [ ] **SAB-4 — Return candidate-bound evidence for Sabretooth P3** · Deps: SAB-3, MR-11, MR-16
  - Build: Reuse matching structured verification evidence. For missing coverage expose only approved declarative checks through the existing sandbox and policy path. Bind criterion, revision, runner, result and redacted output to the exact workspace digest or combined worker tips.
  - Files: Go `agent/verification.go`, `httpapi/chat_verification.go`, `force/candidate.go`, shared evidence fixtures, `docs/API.md`.
  - Verify: Exercise tests, builds, lint, health probes and unsupported checks. Reject mixed candidates, stale tips and missing, skipped or denied results. A Captain pass cannot replace required evidence.
- [ ] **SAB-5 — Guard checkpoints, Apply and rollback** · Deps: SAB-4, P2.9, VB-4
  - Build: Bind named checkpoints to verified content. Check current tree and authorization atomically before restore. Distinguish a pre-turn `turn_snapshot_id` from a review `snapshot_id` whose discard restores toward HEAD. Record the undo checkpoint and verify again after approved Apply or restore.
  - Files: Go `services/{checkpoints,snapshots}.go`, `httpapi/diff.routes.go`, `force/apply.go`, regression tests.
  - Verify: Complete a two-iteration build-test-fix loop. Regress and restore a known good tree. Preserve unrelated edits, refuse missing or stale checkpoints and confirm three identical failures cause no fourth dispatch.
- [ ] **SAB-6 — Connect the canvas to Mission Control for Sabretooth P4** · Deps: SAB-5, BOT-10
  - Build: Show scoped stage and check status in the bound conversation. Open the matching goal deliberately. Keep Pause, Resume, Steer and Abort authoritative in Sabretooth Go. Reflect pending cancellation and clear working indicators during cloud waits.
  - Files: Web canvas host, shared goal status schema, Go `bots/`, `docs/TESTING.md`.
  - Verify: Switch tabs mid-goal, pause, steer, resume and abort. Reconnect both processes. Confirm the original target, one run history, unchanged draft and no implicit approval or budget increase.
- [ ] **SAB-7 — Verify factory handoffs for Sabretooth P5–P6** · Deps: SAB-6
  - Build: Exercise approved bot, coding-agent and training templates through the existing workspace services. Return only the approved versioned artifact reference. Keep runner credentials, submission keys, polling and GPU accounting in Sabretooth.
  - Files: Go bridge fixtures, `scripts/smoke/`, `docs/TESTING.md`.
  - Verify: Simulate a lost submission response, restart and OOM. Trace one job per intended attempt, zero model calls while polling and a Vibe configuration fix only after reconciliation. Verify disconnected Vibe blocks edits while job accounting continues. Label dry-run and live results separately.

### Climin Gateway bot keys, BYO GPU vault & lifecycle controls · `BOT-15`–`BOT-18`

Aligns Mothership Vibe host infrastructure with locked **Vibe Bots Pricing v1.0** (`Climin AI/docs/business/04-vibe-bots-pricing-v1.0.md`). Existing Gateway coding-hour plans (`Lite $12`–`Max $99/mo`) and Vibe's standard `Providers` keys remain untouched.

- [ ] **BOT-15 — Scoped Climin Bot API key & separate plan wiring** · Deps: BOT-4, BOT-6
  - Build: Add **Settings → Bots & API Keys** for storing **scoped `clm_live_` bot credentials** (`mammoth`, `sabretooth`, or bundle key) under a separate `product_line = 'bot'` section — never mixed into coding `Providers`. Encrypt keys with AES-256-GCM under Vibe's existing OS keyring master key inside Go; never expose raw keys to TypeScript, React, logs, or SQLite plaintext. Expose a **Vibe Go bot-inference proxy/grant** so paired bots power LLM/multimodal calls through Vibe's configured bot key without receiving raw Climin credentials over the bridge (standalone bot-local keyring remains an opt-in fallback when Vibe is absent).
  - Files: Go `bots/{keys,proxy}.go`, `db/{migrations,queries}.go`, `httpapi/bots.routes.go`, web `components/settings/BotsSection.tsx`, `docs/SECURITY.md`, `docs/API.md`.
  - Verify: Save/rotate/revoke each bot key independently. Confirm `GET` endpoints return only `has_key`, scope, and plan summary — never key bytes. Test a paired bot completing one authorized call via the Vibe Go proxy while coding `Providers` keys stay isolated. Reject cross-bot key reuse and missing/expired scopes with `403`.
- [ ] **BOT-16 — Independent On/Off toggles & bot lifecycle supervision** · Deps: BOT-4, BOT-10, BOT-15
  - Build: Add **master On / Off switches** for **Mammoth** and **Sabretooth** in **Settings → Bots** (and compact status-menu quick toggle in Cockpit/topbar). Default **Off** on fresh install (zero child process, zero bridge grant, zero cloud calls). States: `Off` (revokes grant, terminates/detaches supervised process, closes Mammoth shutter, halts new Sabretooth dispatches), `Standby` (connected, `$0` idle/waiting), `Paused` (keeps bridge/state warm, blocks new cues or iterations), and `Active` (running authorized work). Add an independent *"Quit bots when Vibe closes"* preference (default **false** so enabled bots hand off cleanly to HUD mode). If Sabretooth has an active `waiting_async` cloud GPU job when toggled Off, warn before stopping and preserve job reconciliation state in SQLite.
  - Files: Rust `apps/desktop/src-tauri/src/{supervisor,bots}.rs`, Go `bots/lifecycle.go`, web `components/settings/BotsSection.tsx`, Cockpit status chip, `docs/TESTING.md`.
  - Verify: Toggle Mammoth Off/On without affecting Sabretooth (and vice versa). Confirm Off leaves zero active camera/mic tracks, zero bridge grants, and zero outbound calls. Verify restart honors saved On/Off defaults and preserves pending Sabretooth job IDs.
- [ ] **BOT-17 — BYO Cloud GPU Key Vault for Sabretooth (token-only Gateway boundary)** · Deps: BOT-15, SAB-1
  - Build: Add **Settings → Bots → Cloud GPU Keys (BYO)** inside Mothership Vibe so users bring their own cloud GPU credentials (e.g., Modal, RunPod, AWS/SageMaker, custom runner) for Sabretooth `cloud_model_training` goals. Climin Gateway remains **strictly token-only** (zero managed GPU billing or markup). Encrypt GPU keys via AES-256-GCM under Vibe's OS keyring inside Go, bind each key to an **opaque runner alias** (`gpu_runner_id`) plus user-configured max runtime/spend guardrail, and let Sabretooth invoke approved runner operations by alias without ever receiving raw GPU secrets.
  - Files: Go `bots/gpu_vault.go`, `db/{migrations,queries}.go`, shared `bot-gpu.schema.ts`, web `components/settings/BotsGpuSection.tsx`, `docs/SECURITY.md`.
  - Verify: Add, test-ping (metadata only), rotate, and delete a GPU runner alias. Confirm Sabretooth receives only alias, capabilities, and status — never raw keys. Refuse `cloud_model_training` dispatch when no GPU alias is configured or spend ceiling is unset. Verify zero GPU charges hit Climin Gateway usage endpoints.
- [ ] **BOT-18 — Bot usage meters, weekly pacing, Boost toggles & top-up UX** · Deps: BOT-15, BOT-16
  - Build: Show separate live meters in **Settings → Bots** and the bot panel backed by Climin Gateway status: **Mammoth** (`Lite $19 / 10,700 credits`, `Pro $49 / 27,500 credits`, est. active voice/vision hrs, `$0` local idle indicator, **Boost Voice** toggle), **Sabretooth** (`Loop $29 / 16,300 credits`, `Factory $79 / 44,300 credits`, `$0` `waiting_async` polling indicator, **Boost Reasoning** toggle), and **Bundles** (`Starter $39` `8,700 + 13,200` / `Factory $109` `23,400 + 37,700` **isolated sub-buckets**). Enforce 25%/week pacing display, clean `429` capped state, zero auto-overage, and an explicit link to buy an optional **$20 Bot Top-Up Pack** (`11,200` credits, 60-day expiry).
  - Files: Go `bots/usage.go`, web `components/settings/BotsUsageCard.tsx`, shared bot-usage fixtures, `docs/API.md`.
  - Verify: Render individual plans, isolated bundle sub-buckets (prove Sabretooth exhaustion cannot zero out Mammoth), weekly reset countdown, and `429` capped state with top-up CTA. Confirm coding-hour plan meters (`Lite–Max`) remain unchanged.

### Joint release checks · both P7

- [ ] **BOT-14 — Exercise independent upgrades and coexistence** · Deps: MAM-5, SAB-7, BOT-18
  - Build: Record supported revisions, capability matrix and safe fallbacks for Vibe alone, each bot alone with Vibe and all three together. Include missing or incompatible peers, both startup orders, suspend and revocation.
  - Files: `scripts/smoke/`, `docs/TESTING.md`, `docs/SECURITY.md`.
  - Verify: On Linux, check focus, themes, reduced motion, restart and independent shutdown. Revoke one bot while the other works. Verify no crossed grants, stale displays, secret leakage or unsolicited turns. Exercise optional Mammoth notification suppression if available.

**Phase 10A acceptance.** Record each sibling’s real P0 exchange separately before enabling its later capabilities. Demonstrate one approved Mammoth handoff and one bounded Sabretooth correction with independent evidence. Verify `BOT-15`–`BOT-18` (scoped bot key isolation, independent On/Off shutdown, BYO GPU alias vault, and isolated bundle sub-buckets) before opening paid bot checkout. Keep fixtures and live traces distinct. BOT-14 covers coexistence and does not gate either sibling’s independent P0.

## Phase 11 — Document retrieval

Source: `advance-features.md §2`.

- [ ] **RG-1 — Document index core** · Deps: none
  - Build: migration for `doc_sources`, `doc_files`, `doc_chunks`, `doc_chunks_fts` (with sync triggers like `messages_fts`); scanner under the folder jail with default excludes; Markdown and text chunker (split on headings, about 500 tokens with small overlap, line ranges kept); per-workspace opt-in; index job with status and progress; caps.
  - Files: `apps/server-go/internal/db/migrations.go`, `apps/server-go/internal/services/docindex.go`, `apps/server-go/internal/httpapi/docs.routes.go`, `packages/shared/src/docs.schema.ts`, `docs/DATABASE.md`, `docs/API.md`.
  - Verify: indexing a sample folder produces chunks with correct line ranges; excluded paths and symlinks outside the folder are skipped; a second run changes nothing; removing the workspace removes the index; Go tests.
- [ ] **RG-2 — `search_docs` tool with keyword search and citations** · Deps: RG-1
  - Build: `search_docs` tool (read-only) over FTS5 with `bm25()`; result shape with file, heading, lines; prompt rules (answer only from chunks, cite, say when nothing found, chunks are untrusted); tool registered for Code and Vibe sessions (the tool count changes, so update the tool-lock statements).
  - Files: `apps/server-go/internal/tools/search_docs.go`, `apps/server-go/internal/agent/prompts.go`, `apps/server-go/internal/policy/`, `packages/shared/src/tools.schema.ts`, docs.
  - Verify: a question about a known passage returns the right chunk; the tool is allowed in read-only mode; a planted instruction inside a document does not change agent behaviour in a test; Go tests with the fake LLM server.
- [ ] **RG-3 — Documents panel, citation chips, "Analyse this folder"** · Deps: RG-2
  - Build: Documents panel (status, rules, re-index, clear); citation chips opening the file at lines; "Analyse this folder" read-only turn.
  - Files: `apps/web/src/components/inspector/DocumentsPanel.tsx`, `apps/web/src/components/canvas/CitationChip.tsx`, `apps/web/src/components/canvas/WorkspaceDetails.tsx`, `apps/web/src/lib/composer-menus.ts`.
  - Verify: chips open the correct lines; the panel reflects real status; the analysis turn makes no file changes.
- [ ] **RG-4 — Embeddings** · Deps: RG-1
  - Build: embedding provider setting (OpenAI-compatible `/embeddings` endpoint, or a local model); consent screen before any remote embedding; `doc_chunk_vectors` table; batch embedding with rate and retry handling; brute-force cosine search in Go with a chunk cap; store the model id and dimension and re-embed when they change.
  - Files: `apps/server-go/internal/services/embeddings.go`, `apps/server-go/internal/db/migrations.go`, `apps/web/src/components/settings/SettingsDialog.tsx`, docs.
  - Verify: nothing is sent remotely before consent; changing the embedding model triggers re-embedding; vector search returns the expected nearest chunks on a fixture; the API key is never logged.
- [ ] **RG-5 — Hybrid fusion and rerank** · Deps: RG-2, RG-4
  - Build: Reciprocal Rank Fusion of keyword and vector lists; model rerank of the top 20; setting to turn rerank off; fall back to keyword only when no embeddings exist.
  - Files: `apps/server-go/internal/services/docsearch.go`, `apps/server-go/internal/tools/search_docs.go`.
  - Verify: compare hybrid and keyword ranking on a small local fixture and confirm keyword fallback with no vectors. RG-8 owns the corpus-wide recall check.
- [ ] **RG-6 — Document parsers (Python)** · Deps: RG-1, P4.1
  - Build: sidecar endpoint (for example `/ingest/parse`) that returns text and structure for PDF, docx and html using lightweight libraries; Go calls it, never the UI; size and time limits; parser errors are recorded on the file row.
  - Files: `apps/automation-py/vibe_automation/ingest.py`, `apps/automation-py/requirements.txt`, `apps/server-go/internal/services/docindex.go`, `apps/automation-py/tests/`.
  - Verify: sample PDF, docx and html fixtures parse to chunks with headings; a corrupt file is skipped with a recorded reason; the packaged binary size stays within an agreed budget.
- [ ] **RG-7 — Incremental indexing** · Deps: RG-1
  - Build: file watcher (verify the library choice) plus content hashes so only changed files are re-chunked and re-embedded; debounce; handle renames and deletes.
  - Files: `apps/server-go/internal/services/docindex.go`.
  - Verify: editing one file re-processes only that file; deleting a file removes its chunks; a burst of edits is debounced.
- [ ] **RG-8 — Retrieval evaluations** · Deps: RG-5
  - Build: a small fixture corpus with golden questions and expected sources; a script that reports recall@k and MRR for keyword, vector and hybrid; optional groundedness check using a judge model (off by default).
  - Files: `scripts/eval/rag_eval.py`, `scripts/eval/fixtures/`, `docs/TESTING.md`.
  - Verify: the script runs offline for the keyword path; results are reproducible. Compare hybrid recall@5 with the keyword baseline and fail the check on regression.

**Phase 11 acceptance.** Demonstrate scoped, cited retrieval, deletion and offline keyword fallback. Require consent before sending document text for embeddings.

## Phase 12 — Multi-agent workflows

Source: `advance-features.md §1`. Phase 5 owns worker execution. Phase 9 owns evaluation and correction. This phase owns handoff, durable memory, resumable Python workflows and the supervision timeline.

- [ ] **MA-1 — Human handoff for Force** · Deps: VB-11, P5.10, MR-14
  - Build: board entry kind `needs_human` (migration, next free number); tool or board helper for privates to post a question with options; the major converts pending `needs_human` entries into one `ask_user` call; run state `waiting_user`; answer posted back to the board and delivered to the blocked member; route MR-14 exhaustion to `needs_human` without adding a second retry counter; desktop notification when unfocused; budget-about-to-run-out escalation; per-run cap on questions.
  - Files: `apps/server-go/internal/force/{board,runtime}.go`, `apps/server-go/internal/tools/force_tools.go`, `apps/server-go/internal/agent/prompts.go`, `apps/server-go/internal/db/migrations.go`, `packages/shared/src/force.schema.ts`, `apps/web/src/components/inspector/ForcePanel.tsx`, `apps/web/src/lib/force-ui.ts`, `scripts/smoke/phase5_force_smoke.py`, docs.
  - Verify: a worker that posts `needs_human` causes one question card, the run shows `waiting_user`, the answer reaches the worker and the run completes; stop during the wait expires the question; app restart keeps the pending question; a private cannot call `ask_user` directly; Go tests with the fake LLM server and the Phase 5 smoke test pass.
- [ ] **MA-2 — Project memory (`MEMORY.md`)** · Deps: none
  - Build: read `MEMORY.md` from the workspace root into the dynamic prompt block (size-capped); "Remember this" action on a message that proposes a short memory line; Go writes `MEMORY.md` only after the user approves a diff; secret scan on proposed lines; memory view in the inspector with edit and delete.
  - Files: `apps/server-go/internal/agent/prompts.go`, `apps/server-go/internal/services/memory.go`, `apps/server-go/internal/httpapi/memory.routes.go`, `packages/shared/src/memory.schema.ts`, `apps/web/src/components/inspector/MemoryPanel.tsx`, docs.
  - Verify: an approved line appears in `MEMORY.md` and in the next session's prompt; rejecting writes nothing; a line containing a test API key is refused; the file respects the folder jail and the size cap.
- [ ] **MA-3 — Memory consolidation and search** · Deps: MA-2, RG-2, MR-15
  - Build: Connect MR-15 proposals to MA-2 review and storage. Use a Python workflow that proposes a deduplicated `MEMORY.md`; Go shows the diff for approval; `MEMORY.md` content included in the doc index so `search_docs` can find it.
  - Files: `apps/automation-py/vibe_automation/workflows/consolidate_memory.py`, `apps/server-go/internal/services/memory.go`, `apps/web/src/components/inspector/MemoryPanel.tsx`.
  - Verify: consolidation never writes without approval; the diff shows removed and merged lines; search finds a memory line. Confirm an accepted MR-15 fix appears once in the next session and a rejected proposal never enters memory.
- [ ] **MA-4 — Resumable Python workflows** · Deps: P4.3, VB-11
  - Build: `workflow_runs` and `workflow_checkpoints` tables; sidecar posts a checkpoint after each step through a Go route; resume from the last checkpoint after restart; `idempotent` flag per step; approval-gate step helper that calls `ask_user` through Go.
  - Files: `apps/automation-py/vibe_automation/{app,registry}.py`, `apps/automation-py/vibe_automation/workflows/`, `apps/server-go/internal/services/automation.go`, `apps/server-go/internal/httpapi/automation.routes.go`, `apps/server-go/internal/db/migrations.go`, `docs/API.md`, `docs/DATABASE.md`.
  - Verify: killing the sidecar mid-workflow and restarting resumes after the last checkpoint; a non-idempotent step is not repeated without confirmation; an approval gate pauses and resumes.
- [ ] **MA-5 — Supervision timeline** · Deps: MA-1
  - Build: Force panel timeline of board entries, handoffs, verdicts and budget use; "redirect with a note" to a member; Markdown export of the board and timeline.
  - Files: `apps/web/src/components/inspector/ForcePanel.tsx`, `apps/web/src/lib/force-ui.ts`, `apps/server-go/internal/httpapi/force.routes.go`.
  - Verify: the timeline matches the board; a redirect note reaches the member; export contains no secrets.

**Phase 12 acceptance.** Exercise a human handoff, approved memory update, interrupted workflow and redacted supervision export.

## Phase 13 — Terminal client

Source: `advance-features.md §4`.

- [ ] **TU-1 — Sidecar client & discovery (Phase 1: Plumbing)** · Deps: none
  - Build: Go HTTP + SSE client package (`internal/tuiclient/`) covering health, workspaces, sessions (list/create/get/rename/delete), chat turn SSE stream parser (text deltas, reasoning deltas, tool calls/results, `data-approval`, `data-telemetry`, `data-compact`, `data-citation`, errors), `POST /runs/{id}/approvals`, providers/models, and usage summary; `vibe-tui` CLI skeleton (`cmd/vibe-tui/main.go`) supporting `--workspace`, `--mode`, `--attach`, `--standalone`, and `--print` (one-shot non-interactive output for scripts/CI).
  - Standalone launcher: spawns sibling `vibe-server` with random loopback port + generated token + stdin bootstrap/liveness pipe (mirroring `apps/desktop/src-tauri/src/supervisor.rs`).
  - Files: `apps/server-go/cmd/vibe-tui/main.go`, `apps/server-go/internal/tuiclient/{client,sse,launcher}.go`, `apps/server-go/internal/tuiclient/*_test.go`, `docs/ENVIRONMENT.md`.
  - Verify: unit tests against `httptest` fake server parse every SSE chunk type cleanly; cancelling context stops a run; token never appears in argv or logs; `--standalone` cleanly terminates `vibe-server` on exit and `SIGTERM`.
- [ ] **TU-2 — Core Bubble Tea chat shell (Phase 2: Usable MVP)** · Deps: TU-1
  - Build: add Charm deps (`bubbletea`, `bubbles`, `lipgloss`, `huh` — confirm versions before adding to `go.mod`); root Bubble Tea `Model`/`Update`/`View` loop; adaptive Carbon/Slate + `NO_COLOR` theme palette; scrollable transcript viewport (`bubbles/viewport`) with streaming Markdown rendering; multi-line composer (`bubbles/textarea`) with submit/stop (`Enter` / `Ctrl+C` / `Esc`); top status bar (mode, workspace, provider/model, context `%` meter, live elapsed/streaming indicator); clean session picker & creation (`huh` or list overlay) for `chat`, `code`, and `vibe` sessions.
  - Files: `apps/server-go/go.mod`, `apps/server-go/go.sum`, `apps/server-go/internal/tui/{app,theme,header,transcript,composer,sessions}.go`, `apps/server-go/internal/tui/*_test.go`.
  - Verify: interactive Bubble Tea tests via `teatest` (or direct `Update()` state-machine tests) cover streaming text append, scroll lock/follow-bottom, resize reflow, `NO_COLOR`, and clean raw-mode teardown; manual run in real terminal against local `vibe-server`.
- [ ] **TU-3 — Tool cards, approvals & slash commands (Phase 3: Full Agent Loop)** · Deps: TU-2
  - Build: collapsible tool-call cards (status dot, tool name, compact summary, expandable output); inline approval prompt card (`a` approve, `d` deny, `r` toggle remember-for-session, `Enter` confirm) posting to `/runs/{id}/approvals`; slash command autocomplete (`/compact`, `/clear`, `/diff`, `/model`, `/mode`, `/provider`, `/usage`, `/quit`, `/help`); `@path` fuzzy workspace file mention picker via `GET /workspaces/{id}/files`; desktop bell / OSC 9 notification when waiting for approval.
  - Files: `apps/server-go/internal/tui/{tools,approval,commands,mentions,overlays}.go`, `apps/server-go/internal/tui/*_test.go`.
  - Verify: blocked tool pauses stream until operator presses `a` or `d`, resuming or rendering `BLOCKED` cleanly; `/compact` switches to continuation session; `/model` updates session provider/model; all keyboard bindings work without mouse.
- [ ] **TU-4 — Diff viewer, undo & Force monitor (Phase 4: Power Workflows)** · Deps: TU-3
  - Build: side-by-side / unified colored diff view (`git_diff` + turn snapshots) with `Ctrl+D` toggle and revert confirmation dialog; Force run monitor pane (live SSE roster statuses, budget meter, board feed with channel filter `ALL`/`DEFAULT`/`TOPIC`, `Stop` / `StopMember`, post board message).
  - Files: `apps/server-go/internal/tui/{diff,force,help}.go`, `apps/server-go/internal/tui/*_test.go`.
  - Verify: reverting a turn calls the Go snapshot revert API only after explicit confirmation; Force pane reflects live worker transitions and stops cleanly on `Ctrl+C` without killing the background run unless confirmed.
- [ ] **TU-5 — Packaging, headless keyring & release polish (Phase 5: Ship)** · Deps: TU-4
  - Build: build `vibe-tui` binary alongside `vibe-server` in release workflow; read OS keyring master key safely when running standalone (or prompt clearly in headless SSH sessions with no Secret Service daemon, failing closed on secrets); `--version` matching `vibe-server`; shell-safe `--json` output mode for `--print`.
  - Files: `scripts/build-release.*` (verify exact release scripts), `apps/server-go/cmd/vibe-tui/main.go`, `docs/SETUP.md`, `README.md`.
  - Verify: binary builds with `CGO_ENABLED=0` and passes `gofmt -l . && go test ./...`; runs cleanly inside `tmux` and over SSH with `TERM=xterm-256color`; `pnpm check:languages` passes.

**Phase 13 acceptance.** Verify attached and standalone sessions with identical Go policy decisions. Get approval for new dependencies before TU-2.

## Phase 14 — Preview and browser support

Source: `advance-features.md §5`.

- [ ] **BR-1 — Human visual preview window (Phase 1: Preview MVP)** · Deps: VB-3
  - Build: Reuse the VB-3 server lifecycle and logs. Add only the separate window via Rust Tauri command `open_preview_window(url, title)` spawning a separate native `WebviewWindow` (no `add_child` embedded webview on Linux); strict URL validation in Rust/Go (`http://127.0.0.1:*`, `http://localhost:*`, or `https://*`; rejects `file://`, `data:`, `javascript:`); Preview button in workspace/inspector toolbar + Vibe Mode preview hook; handles WebKitGTK `WEBKIT_DISABLE_DMABUF_RENDERER` gracefully if configured.
  - Files: `apps/desktop/src-tauri/src/{main,preview}.rs` (verify command registration), `apps/web/src/lib/desktop.ts`, `apps/web/src/components/inspector/`, `docs/API.md`.
  - Verify: clicking Preview opens a separate native window pointed at a local dev server; `file://` and `javascript:` URLs are refused; closing the main app closes preview windows cleanly; no layout desync under Wayland/X11.
- [ ] **BR-2 — Browser detector & lifecycle manager (Phase 2: Runtime)** · Deps: none
  - Build: `apps/server-go/internal/browser/launcher.go` detecting system `chromium`, `google-chrome`, `chromium-browser`, or `brave-browser`; Settings → Browser status readout (detected path/version or `"Not installed"` + clear optional download action for Chromium into `VIBE_DATA_DIR/browser/` with missing Linux host-lib check); launch with ephemeral `--user-data-dir`, `--no-first-run`, `--remote-debugging-port=0`, loopback bind only, clean process-group shutdown and idle timeout reaper.
  - Files: `apps/server-go/internal/browser/{launcher,detect}.go`, `apps/server-go/internal/httpapi/browser.routes.go`, `apps/web/src/components/settings/SettingsDialog.tsx`, `docs/ENVIRONMENT.md`, `docs/API.md`.
  - Verify: Go unit tests verify flag sanitization, ephemeral dir cleanup on crash/exit, and idle reap; Settings shows real detection status without bundling Chromium.
- [ ] **BR-3 — CDP client, indexed DOM & Go approval gate (Phase 3: Core Automation)** · Deps: BR-2
  - Build: minimal Go CDP client (WebSocket + JSON-RPC over loopback) — evaluate `chromedp` vs small custom CDP client before adding deps; core actions (`navigate`, `snapshot` returning compact numbered interactive elements + visible text, `click`, `fill`, `select`, `press_key`, `wait_for`, `console_logs`, `network_errors`, `close`); CDP request-level SSRF + scheme guard; Go policy engine gating (origin allowlist, read-only browsing vs mutating clicks/submits, approval cards with session origin grants); untrusted-data framing matching `web_fetch.go`.
  - Confirm the V2.20 scope in `PRD.md` and decide whether to expose via `internal/mcp/` (keeps 7-tool lock) or formally add browser tool(s) across `PRD.md`, `README.md`, `docs/API.md`, `AGENTS.md`, `packages/shared`, and `registry.go`.
  - Files: `apps/server-go/internal/browser/{cdp,snapshot,guard}.go`, `apps/server-go/internal/policy/`, `apps/server-go/internal/mcp/` (if MCP-backed) or `apps/server-go/internal/tools/`, `packages/shared/src/`, docs.
  - Verify: Go tests against a local `httptest` SPA verify snapshot indexing, click/fill/console capture, SSRF blocking (`169.254.169.254`, `file://`, private IPs unless allowlisted localhost), approval-card pause/resume, and prompt-injection framing.
- [ ] **BR-4 — Visual screenshots & UI audit flow (Phase 4: Vision Verification)** · Deps: BR-3
  - Build: `screenshot` action (viewport / full-page / element bounding box, PNG/WebP size-capped, stored as session attachment blob, never leaked into logs); vision-gating check (falls back to DOM snapshot + clear note when selected model lacks vision support); compact browser-step card in `AgentFeed.tsx` showing URL, action, status, and collapsible screenshot thumbnail.
  - Files: `apps/server-go/internal/browser/screenshot.go`, `apps/web/src/components/canvas/AgentFeed.tsx`, `apps/web/src/lib/tool-cards.ts` (verify path).
  - Verify: vision-capable model receives screenshot + indexed DOM and identifies a visual regression on a fixture page; non-vision model skips image payload gracefully; screenshots clean up with session deletion.

**Phase 14 acceptance.** Keep preview separate from automation. Confirm the runtime choice before BR-2 and tool exposure before BR-3. Verify isolation, approval and cleanup.

## Phase 15 — Offline skills (FR-3)

[FR-3](future-requirements.md#fr-3--built-in-open-source-skills) covers trust, provenance and compatibility. This phase delivers the skills portion of V2.2 independently of MCP. The existing developer CLI is a reference, not an installed app feature. Confirm new dependencies and licensing before adoption.

- [ ] **SK-1 — Load skill metadata and requirements** · Deps: none
  - Build: Define shared metadata for source, pinned revision, license, trust tier, digest and required capabilities. Discover app and user skill roots in Go. Load references only on demand and leave user additions disabled.
  - Files: `packages/shared/src/`, Go `internal/services/skills.go`, `docs/API.md`.
  - Verify: Reject malformed or out-of-root references. Missing capabilities mark the skill unavailable. Discovery executes no scripts.
- [ ] **SK-2 — Review and prepare offline snapshots** · Deps: SK-1
  - Build: Check the exact revision, license and redistribution terms for each candidate. Preserve notices, record modifications and exclude paid content, telemetry, live integrations and automatic scripts. Build reproducibly from locked sources.
  - Files: `packaging/`, `scripts/`, `THIRD_PARTY_NOTICES.md`.
  - Verify: Rebuild a fixture twice and compare digests. Unverified repositories and unlicensed content remain outside the bundle.
- [ ] **SK-3 — Scan snapshots before admission** · Deps: SK-2
  - Build: Check skill contents locally against the packaging rules. CI and Python automation report findings in the same format. Go checks the digest and report before admission for every trust tier.
  - Files: `apps/automation-py/vibe_automation/workflows/`, Go `internal/services/`, `.github/workflows/`, `docs/SECURITY.md`.
  - Verify: Use clean and rejected fixtures for both bundled tiers. Missing, invalid or mismatched reports prevent activation.
- [ ] **SK-4 — Route eligible skills offline** · Deps: SK-3
  - Build: Choose a Go ranker or approved standalone equivalent for hey-hi-hello. Select at most three compatible, enabled, admitted skills before each turn. Keep instructions untrusted and scripts behind existing sandboxed command approvals.
  - Files: Go `internal/agent/`, `internal/services/`, `languages.md`.
  - Verify: Check deterministic ranking, no-match behavior and a no-Node environment with shell access off. Skills cannot grant tools or permissions.
- [ ] **SK-5 — Manage skills in Settings** · Deps: SK-4
  - Build: Show source, revision, license, trust, scan result and unmet requirements. Persist per-skill choices through Go and require explicit approval for user additions.
  - Files: Web `components/settings/`, Go `internal/httpapi/`, `packages/shared/`, `docs/API.md`, `DESIGN.md`.
  - Verify: Test keyboard use, unavailable dependencies, rejected scans, empty state, retry and persistence across restart.
- [ ] **SK-6 — Review signed updates** · Deps: SK-5
  - Build: Define signing ownership and an opt-in update check. Fetch through Go, coordinate verification in Python and reuse SK-3. Show changes and request approval before replacing a pin.
  - Files: Go `internal/services/`, Python workflows, web Settings, `packaging/`, `docs/SECURITY.md`.
  - Verify: Invalid signatures, denied updates and interrupted installs retain the previous snapshot. Accepted revisions are rescanned and work offline.
- [ ] **SK-7 — Detect changes after installation** · Deps: SK-6
  - Build: Compare installed inventory against admitted digests. Suspend changed entries in Go and expose review, rescan and restore actions.
  - Files: Go skill services, Python inventory workflow, web Settings.
  - Verify: Edit a fixture after installation. It leaves routing immediately on detection and requires review before reuse.
**Phase 15 acceptance.** A fresh offline profile can discover approved bundles, route at most three and review provenance. Changed or rejected content cannot silently activate.

## Phase 16 — Third-party plugin isolation (FR-2)

- [ ] **WS-1 — Compare plugin isolation options** · Deps: SK-7
  - Build: Compare documented marketplace requirements with the delivered skills system and sandboxed MCP design. Identify specific capability, resource or portability gaps. Record a defer decision if evidence is insufficient.
  - Files: [FR-2](future-requirements.md#fr-2--webassembly-sandbox-for-third-party-plugins), `docs/MCP.md`, `docs/SECURITY.md`, `PRD.md`.
  - Verify: Document the decision against representative workloads, including file, command and network access. No runtime is installed by this evaluation.

**Conditional slices.** Promote these in order only after WS-1 documents an unmet need, marketplace scope is approved and a runtime dependency is authorized. Until then they stay outside `/next`.

| ID | Dependency | Work and ownership | Acceptance |
| --- | --- | --- | --- |
| WS-2 | WS-1 | Go plugin service and shared manifests for signed bundles, declared capabilities and installation consent | Unknown signers, altered bundles and declined capabilities leave nothing enabled |
| WS-3 | WS-2 | Embed the selected no-cgo runtime in Go with explicit host functions and per-call memory, CPU and time limits | A missing grant denies access. Exhausted budgets stop only the plugin |
| WS-4 | WS-3 | Reuse Go policy, approvals and audit records for file, command and network access. Show grants and revocation in Settings | Allow, deny, revoke and restart tests agree with built-in tool behavior |

**Phase 16 acceptance.** Record the WS-1 decision. If implementation is approved, publish the WS-2 through WS-4 evidence before shipping plugins.

## Deferred work outside the automation queue

| ID | Scope | Revisit after |
| --- | --- | --- |
| MR-8 | Chat fallback only | MR-6 and approval of transcript sharing UX |
| MR-9 | Vibe fallback only | MR-8 and explicit opt-in design |
| MR-10 | Vibe planning and execution | MR-9 and integration with the existing VB-2 gate |
| MA-6 | Narrator and Monitor | MA-5 and Force V2 prioritization |
| TU-6 | Remote attach and handoff | TU-5 and secure transport review |
| BR-5 | Optional Lightpanda backend | BR-3 and a verified compatibility case |

---

## Critical path & dependency summary

```text
P0.3 → P0.4 → P0.5 → P1.1 → P1.3 ─┐
P0.3 → P1.2 → P1.4 → P1.5 ────────┼→ P1.7 → P1.8 → P1.9 → P1.10 → P1.11 → P1.12
P1.2 → P1.6 ──────────────────────┘
P1.8 → P2.5 → P2.6 → P2.7
P2.9 → P3.1 → P3.2 → P3.3
P1.5 → P3.6 → P3.7
P1.8 → P3.4 → P3.5
P1.2 → P5.1 → P5.2/P5.3 → P5.4 → P5.5 → P5.6 → P5.7 → P5.9
P4.1 → P4.2 → P4.3 → P4.4
P4.1 → P4.5
P3.10 → P6.2 ; P4.5 + P5.7 → P6.3 → P6.4/P6.5 → P6.6 → P6.7
# Phase 7 (cockpit.md C0–C3, vibe.md VB-0…VB-11)
C0 → C1 → C2 ; C0 → VB-0 → C3 (needs C2) ; VB-0 → VB-1/VB-2/VB-11/VB-6/VB-3/VB-8/VB-5/VB-9
VB-11 + VB-2 + VB-6 → VB-4 ; VB-5 → VB-7 ; VB-3 → VB-10
HD-3 → MR-1 → MR-2 → MR-3 → MR-4 → MR-5 → MR-6 (also C2) → MR-7 (also P5.10)
MR-4 → MR-12 ; MR-7 + MR-12 → MR-11 → MR-13 → MR-14 → MR-16 → MR-15
MR-15 + MA-2 + RG-2 → MA-3
C0 + TH-2 → TH-5 → TH-6
HD-7 + C3 → BOT-1 → BOT-2 → BOT-3 → BOT-4
BOT-2 → BOT-5 ; BOT-4 + BOT-5 → BOT-6 → BOT-7 / BOT-8 / BOT-9 / BOT-11
BOT-9 → BOT-10 ; BOT-11 → BOT-12 / BOT-13
BOT-7 → MAM-1 ; MAM-1 + BOT-10 → MAM-2 → MAM-3 ; MAM-3 + BOT-12 + BOT-13 → MAM-4 → MAM-5
BOT-8 + BOT-11 + C2 → SAB-1 ; SAB-1 + BOT-12 + BOT-13 + MR-14 → SAB-2 → SAB-3 → SAB-4 → SAB-5
SAB-5 + BOT-10 → SAB-6 → SAB-7 ; MAM-5 + SAB-7 → BOT-14
VB-11 + P5.10 → MA-1 → MA-5
TU-1 → TU-2 → TU-3 → TU-4 → TU-5 ; VB-3 → BR-1 ; BR-2 → BR-3 → BR-4
SK-1 → SK-2 → SK-3 → SK-4 → SK-5 → SK-6 → SK-7 → WS-1
```

**Parallelizable:** Phase 4 (Python) can run alongside Phase 2/3 once P0.4 exists; Phase 5 backend (P5.1–P5.6) can start after P1.2 while Phase 3 UI is in flight; Phase 6.4 (release workflow) is independent of P6.5.

## Post-v1 backlog (from `docs/ADOPTION.md` §2 and PRD §5.2–5.3)

Unscheduled candidates stay outside `/next` until promoted to a numbered slice.

- Force V2: battle mode (A/B model arms), multi-machine remote boards
- Subagent tool for single-agent mode (spawn child session with inherit/branch/share workspace)
- MCP transport and tool integration remain gated by HD-8. See [MCP scope](docs/MCP.md).
- Local network proxy with domain allowlist + credential brokering
- Guardian-style auto-approval reviewer
- `models.dev` catalog; LSP client tool; scheduled automations; auto-update
