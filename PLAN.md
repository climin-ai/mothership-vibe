# PLAN.md — Mothership Vibe implementation roadmap

Checkbox slices in order; `/next` executes the first unchecked task. Each task is sized for **1–2 hours** and lists what to build, the files it touches and how to verify it. `Deps:` names the tasks that must be done first. Phases are **vertical slices** — the app runs and does something useful after every phase.

Legend: `[x]` done · `[ ]` open · `Deps:` prerequisite task IDs.

**Rules for every slice:** read [languages.md](languages.md) before adding or moving code — it is binding (Rust handles the OS, Go handles the brain, Python handles scripting and analysis, TypeScript handles pixels) and `pnpm lint` runs `scripts/check-languages.mjs`, which enforces its §6 hard boundary rules. Phase 7 slices come from the binding proposals [cockpit.md](cockpit.md) (build order C0–C3) and [vibe.md](vibe.md) (VB-0…VB-11): read the matching section before building and keep these slices in sync with those files. Unscheduled ideas live in [future-requirements.md](future-requirements.md), a parking lot — an item there becomes a slice here only after it is promoted (see that file's "How to promote an item").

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

*Goal: launch a Force (Coordinator + Workers in isolated worktrees), watch it live, steer/stop it, review and apply selected workers.*

- [x] **P5.1 — Force schema + migrations** · Deps: P1.2
  - Build: migration `010` — `force_runs`, `force_members`, `force_board`, `force_tasks` + session/run/tool_calls extensions (`force_run_id`, `force_role`, `branch_name`, `worktree_path`, Force tool names, `approval_status`, `sandbox_layer`).
  - Files: `internal/db/migrations.go`, `internal/db/queries.go`, `packages/shared/src/force.schema.ts`.
  - Verify: migrations idempotent; `foreign_key_check` clean; CHECK constraints reject bad roles.
- [x] **P5.2 — Worktree manager** · Deps: P5.1
  - Build: create/remove per-worker `git worktree` + branch `vibe/force-<run>/<worker>` under `VIBE_DATA_DIR/force/<run>/worktrees`; dirty-tree / non-git guard; cleanup on finish.
  - Files: `internal/force/worktree.go`, `internal/services/git.go`, tests.
  - Verify: unit test creates 3 worktrees on a temp repo; dirty tree → 422; cleanup removes dirs, keeps branches.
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
  - Build: Force launches checkpoint a dirty working tree into one local commit instead of refusing (the model/prompt decides when to commit during the run); remove the app-side token ceiling entirely (launch field, settings key, UI readout, migration `019` → `token_ceiling` always 0 = unlimited); map the provider's own account limits (HTTP 429/402, quota/usage-limit bodies) to a `PROVIDER_LIMIT` stop; `POST /force/{id}/continue` + panel `Continue` button resumes a stopped/failed run with the same roster, branches, worktrees and tasks; enable the beUI MessageScroller navigation rail (jump points) on the canvas.
  - Files: `apps/server-go/internal/{force,agent,services,db,httpapi}/**`, `apps/web/src/**`, `packages/shared/src/force.schema.ts`.
  - Verify: `go test ./...` 12 packages, `pnpm test:web` 692/692, shared 40/40, tsc/lint/build green; live packaged E2E (dirty-tree launch, full Force checklist on the rebuilt package). See docs/TESTING.md rows 87–88.

**Definition of Done — Phase 6:** the three nfpm packages (`.deb`, `.rpm`, `.pkg.tar.zst`) build from the reusable release workflow with matching manifest versions, install and pass the full E2E checklist on a clean profile; docs are complete and accurate; v0.1.0 is tagged and released.

---

---

## Phase 7 — Cockpit & Vibe mode (post-v1 — specs: `cockpit.md`, `vibe.md`)

*Goal: the Cockpit is the first screen and starts Chat, Code or Vibe in two clicks; Vibe mode guides vibe coders from idea to plan to a working app with plain words, required plan approval, questions and easy undo. Detailed specs and acceptance criteria: [cockpit.md](cockpit.md) (C0–C3) and [vibe.md](vibe.md) (VB-0…VB-11).*

> **Order is binding:** follow the dependency lines below (`cockpit.md` §12 and `vibe.md` §3). Code Mode and Chat Mode keep today's defaults; Vibe mode is a profile of the same agent engine, not a fork. Do not enable the Vibe card before VB-0. All decisions (allow / ask / deny / block shipping) stay in Go (`languages.md`).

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
- [ ] **VB-11 — `ask_user` tool + question card** · Deps: VB-0
  - Build: 8th tool `ask_user` (1–4 questions, 2–4 options, unique labels, short header; validation error once) in `packages/shared` + `internal/tools/ask_user.go`; `questions` table (`pending|answered|skipped|expired`); pause/resume via the approval pattern (`data-question`, run `waiting_user`, `POST /api/v1/questions/{id}/answer` with `{answers[]}` or `{skipped:true}`, stop → expired, restart re-shows the pending card and answering starts a continuation turn); allowed in every permission mode, excluded from rules/approvals/doom-loop/step limit, counted against the per-run cap (default 5); decisions log injected into the prompt + Context tab; ask-level setting (Vibe fixed "Ask a lot"); `QuestionCard` above the composer (keys 1–4, Enter, Esc collapses; "Decide for me"; Other…); notification when waiting unfocused; Markdown export + FTS include Q&A; update every 7-tool lock statement to "7 + `ask_user`".
  - Files: `apps/server-go/internal/tools/ask_user.go`, `apps/server-go/internal/agent/orchestrator.go`, `apps/server-go/internal/services/questions.go`, `apps/server-go/internal/httpapi/questions.routes.go`, `apps/server-go/internal/db/migrations.go`, `packages/shared/src/tools.schema.ts`, `apps/web/src/components/composer/QuestionCard.tsx`, `apps/web/src/store/session-store.tsx`, `docs/API.md`, `docs/DATABASE.md`, `PRD.md`, `README.md`.
  - Verify: ambiguous request at "Ask a lot" asks before editing files (even in Plan mode); answering resumes the same run and the question is not repeated; "Decide for me" and skip work; restart keeps a pending question; stop expires it; cap respected; card keyboard + screen-reader; export includes Q&A.
- [ ] **VB-6 — Undo timeline (checkpoints)** · Deps: VB-0
  - Build: `label` + `kind` (`auto|manual|plan_step`) on `turn_snapshots`; auto checkpoints before commands, package installs, Force apply and after each plan step; list + restore routes building on `snapshots.go` (restore is undoable; newer snapshots kept; uncommitted changes snapshotted first); `Timeline` tab with named checkpoints and Restore.
  - Files: `apps/server-go/internal/services/snapshots.go`, `apps/server-go/internal/db/migrations.go`, `apps/server-go/internal/httpapi/diff.routes.go`, `apps/web/src/components/inspector/TimelinePanel.tsx`, `docs/API.md`, `docs/DATABASE.md`.
  - Verify: restore to a checkpoint three turns back and forward again; a checkpoint exists before every command run and package install; unsnapshotted work is never lost.
- [ ] **VB-3 — Run and preview** · Deps: VB-0
  - Build: guided one-time enable of commands per workspace (sandbox required in Vibe mode); `internal/services/preview.go` detects how to run (package.json scripts, Python entry points, static `index.html`), starts it with the `run_command` sandbox/env scrubbing and process-group kill, streams logs, discovers/assigns a loopback port; iframe preview pane (CSP `frame-src http://127.0.0.1:*`, iframe `sandbox`); "Fix this error" sends the last log lines to the agent; one preview per workspace, startup timeout, Stop button, Medium risk label.
  - Files: `apps/server-go/internal/services/preview.go`, `apps/server-go/internal/httpapi/preview.routes.go`, `apps/desktop/src-tauri/tauri.conf.json`, `apps/web/src/components/inspector/PreviewPanel.tsx`, `docs/API.md`.
  - Verify: a static site and a basic Node/Python app start with one click; Stop/app exit leaves no orphan process; a log error can be sent to the agent in one click; sandbox loopback is tested first (see `vibe.md` §8).
- [ ] **VB-4 — Idea-to-plan interview and guided build** · Deps: VB-11, VB-2, VB-6
  - Build: "New idea" interview with up to five `ask_user` multiple-choice questions; agent writes `PLAN.md` in the `/next` format (Build / Files / Verify lines); checklist with progress bar from Go's PLAN.md count; "Build next step" runs `/next` (or a Build turn until P4.4 is live); checkpoint after each step.
  - Files: `apps/server-go/internal/services/workspaces.go`, `apps/web/src/components/canvas/IdeaStart.tsx`, `apps/web/src/components/canvas/PlanProgress.tsx`.
  - Verify: a one-sentence idea produces a valid `PLAN.md` that `/next` runs; progress matches the checkboxes; each finished step has a checkpoint.
- [ ] **VB-8 — Cost and loop control** · Deps: VB-0
  - Build: per-session token budget (soft warning at 80%, hard stop at 100%) surfaced as stream chunks; plain message when the doom-loop breaker fires (try another approach / hint / stop); at `DefaultMaxSteps` (20) finish with a checkpoint and offer Continue from the same state; cost only when pricing is known (tokens otherwise).
  - Files: `apps/server-go/internal/agent/orchestrator.go`, `apps/server-go/internal/policy/ruleset.go`, `apps/web/src/components/canvas/AgentFeed.tsx`, `docs/API.md`.
  - Verify: a run hitting its budget stops with a clear message and a checkpoint; hitting the step limit offers Continue and continuing keeps context.
- [ ] **VB-5 — Safety review before shipping** · Deps: VB-0
  - Build: `internal/services/safety.go` secret scan of the diff (patterns + entropy; report file/line/type only, never the secret) + new-dependency listing (package.json / requirements.txt / lockfiles) + a read-only security-audit review turn returning `{ severity, file, line, title, plain_explanation, suggested_fix }`; "Ready to ship?" checklist with "Fix it" actions; High-severity secrets block Commit unless overridden with typed confirmation; Go decides the block.
  - Files: `apps/server-go/internal/services/safety.go`, `apps/server-go/internal/httpapi/diff.routes.go`, `apps/web/src/components/canvas/ShipChecklist.tsx`, `docs/API.md`.
  - Verify: a test API key in a change is detected and blocks commit; the finding never shows the full secret; fixing and re-running clears the block.
- [ ] **VB-7 — Easy shipping (GitHub device login, save & share, zip export)** · Deps: VB-5
  - Build: GitHub device flow (Go requests/polls, Rust opens the browser, token stored encrypted like provider keys, never returned); "Save and share" wraps `pr.go` with a plain message from the summary (after VB-5); zip export of tracked files respecting `.gitignore` (no `.git`, `.env*`); keep the PAT option.
  - Files: `apps/server-go/internal/services/github_login.go`, `apps/server-go/internal/services/pr.go`, `apps/server-go/internal/httpapi/diff.routes.go`, `apps/desktop/src-tauri/src/main.rs`, `apps/web/src/components/modals/ConnectGitHubDialog.tsx`, `docs/API.md`.
  - Verify: a user with no token connects GitHub and opens a PR; the token never appears in logs or API responses; the zip excludes `.git`, `.env*` and ignored files.
- [ ] **VB-9 — Explain mode** · Deps: VB-0
  - Build: `/explain` composer command (`lib/composer-menus.ts`) + "Explain this" on files, errors and diffs, run through Chat Mode or a read-only session; beginner prompt (short, analogy, offer deeper); glossary tooltips shared with VB-1.
  - Files: `apps/web/src/lib/composer-menus.ts`, `apps/web/src/lib/glossary.ts`, `apps/server-go/internal/agent/prompts.go`.
  - Verify: explaining a file or error changes nothing on disk; Vibe explanations avoid unexplained jargon.
- [ ] **VB-10 — Screenshot-to-UI** · Deps: VB-3
  - Build: "Match this design" attaches an image and sets a prompt template; vision gate offers switching to a vision model when the current one cannot see images; before/after preview using VB-3; pair with FR-3 skills when they exist.
  - Files: `apps/web/src/components/composer/FloatingComposer.tsx`, `apps/web/src/lib/attachment-drafts.ts`.
  - Verify: with a vision model an attached screenshot leads to matching changes; with a text-only model the user gets the clear vision-gate message.

**Definition of Done — Phase 7:** the Cockpit is the first screen and starts all three modes in two clicks; Vibe mode guides idea → plan → build → preview → ship with plain-language summaries, required plan approval, `ask_user` questions, automatic checkpoints and a safety review; Code and Chat modes are unchanged; `cockpit.md` and `vibe.md` acceptance criteria are met and their verification notes updated.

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
```

**Parallelizable:** Phase 4 (Python) can run alongside Phase 2/3 once P0.4 exists; Phase 5 backend (P5.1–P5.6) can start after P1.2 while Phase 3 UI is in flight; Phase 6.4 (release workflow) is independent of P6.5.

## Post-v1 backlog (from `docs/ADOPTION.md` §2 and PRD §5.2–5.3)

The Cockpit landing dashboard and Vibe mode are **scheduled** in Phase 7 above (specs: [cockpit.md](cockpit.md), [vibe.md](vibe.md)). Unscheduled ideas with revisit triggers (RAG, WASM plugin sandbox, built-in skills + HOL Guard) are in [future-requirements.md](future-requirements.md) — promote an item to PRD §5 + slices here before building it.

- [ ] Force V2: Narrator + Monitor roles, battle mode (A/B model arms), multi-machine remote boards
- [ ] Subagent tool for single-agent mode (spawn child session with inherit/branch/share workspace)
- [ ] MCP client + skills (`SKILL.md` progressive disclosure) — repo already ships `hey-hi-hello` as a project-native skill at `.claude/skills/hey-hi-hello/` (reference implementation)
- [ ] Local network proxy with domain allowlist + credential brokering
- [ ] Guardian-style auto-approval reviewer
- [ ] `models.dev` catalog; LSP client tool; scheduled automations; auto-update
- [ ] Cross-session memory (`MEMORY.md` injection, consolidation)
