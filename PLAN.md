# PLAN.md — Mothership Vibe execution roadmap (/next compatible)

Checkbox slices in order. `/next` executes the first unchecked slice.

## M1 — Scaffold
- [x] M1.1 Copy `packages/shared`, DESIGN.md, lint/format configs, LICENSE, `apps/web` source into the new repo
- [x] M1.2 Root package.json + pnpm-workspace.yaml + .gitignore (Rust/Tauri/Python entries)
- [x] M1.3 README, PLAN.md, PRD.md, ARCHITECTURE.md, AGENTS.md

## M2 — Tauri shell + sidecar plumbing
- [x] M2.1 Tauri 2 shell scaffold (apps/desktop/src-tauri) with devUrl + icon
- [ ] M2.2 Scaffold apps/server-go: go.mod, config from env, chi router, /api/v1/health, SQLite open (modernc.org/sqlite) + WAL + migrations runner
- [ ] M2.3 Port SQLite schema from Mothership Code `docs/DATABASE.md` §2 (providers, workspaces, sessions, messages, runs, tool_calls, pull_requests, attachments) as idempotent Go migrations; add force tables (force_runs, force_members, force_board, force_tasks)
- [ ] M2.4 Rust sidecar supervisor: spawn Go binary, random port + bearer token, health wait, kill on exit, restart policy; dev path + resources path; tokens via env/stdin (never argv), stdin liveness pipe, bounded crash restarts (3/60s), single-instance lock
- [ ] M2.5 CSP `connect-src http://127.0.0.1:*` and token bootstrap into the webview
- [ ] M2.6 Loopback request triage: loopback peer + exact Host header + timing-safe Bearer token; login-shell env capture at startup
## M3 — Go backend: agent core
- [ ] M3.1 CRUD routes: workspaces (register local folder, validate real directory), sessions (code/chat kinds), providers (AES-256-GCM encrypted keys), messages/runs/tool_calls persistence; SQLite FTS5 session search index
- [ ] M3.2 Tool layer: port sandbox-core path-jail + denylist + all 7 tools (list_files, read_file, write_file, search_code, run_command, git_diff, web_fetch) with caps; table-driven tests; run_command env scrubbing + optional bwrap/Landlock/seccomp layers (report which engaged)
- [ ] M3.3 Agent loop: OpenAI-compatible streaming client, tool-call round-trips, step limits, pruning + doom-loop breaker, system prompt builder (static/dynamic split for prompt caching, bounded AGENTS.md hierarchy injection + live reload)
- [ ] M3.4 UI Message Stream SSE emitter in Go + golden tests against @ai-sdk/react; tok/s + usage telemetry
- [ ] M3.5 Diff/PR: GET /workspaces/:id/diff (250 KB preview, lockfile collapse, snapshot binding) + PR shipper (branch/commit/push via PAT, GitHub REST); per-turn git snapshot + "Revert this turn"
- [ ] M3.6 Approvals + permission modes (folder jail / read-only / extended path / full disk) + declarative ruleset (allow/ask/deny wildcards, *.env ask guard, external_directory, doom_loop prompt) + lifecycle hooks (SessionStart, PreInvocation, PostInvocation, PreToolUse, PostToolUse, Stop); shell-execution toggle default off
- [ ] M3.7 Attachments flow (F0 spec: multipart, magic-byte validation, size caps, session-scoped storage outside workspaces)
- [ ] M3.8 /compact + transcript export endpoints

## M4 — Web app adaptation
- [ ] M4.1 Token bootstrap replaces auth gate; API base URL from Tauri bootstrap
- [ ] M4.2 "+ Clone Repo" → "Open Folder" native picker → register workspace; remove VPS SSD indicator/domain panel
- [ ] M4.3 Keep all 5 zones, Chat Mode + Document Canvas, attachments UI, telemetry drawers; rewrite welcome tour for desktop — all UI on UI SDK primitives (`@ui-sdk/react/*`, ui-sdk.dev) wrapped in `src/components/ui/`
- [ ] M4.4 Native touches: Tauri menu bar, desktop notification on run completion/PR, tray icon

## M5 — Python automation sidecar
- [ ] M5.1 FastAPI service scaffold: env config, bearer token, /health, registry pattern; workflow primitives (agent, parallel, pipeline, phase, log, call_tool) per docs/ADOPTION.md §1.8
- [ ] M5.2 Port PLAN.md checkbox parser as the first workflow: POST /automations/next (slice parse + prompt + mark-complete)
- [ ] M5.3 Go → Python client with timeouts; wire "Run /next" composer mode end-to-end
- [ ] M5.4 PyInstaller sidecar binary + packaging into Tauri resources

## M6 — Secrets, packaging, distribution
- [ ] M6.1 Keyring integration (Rust `keyring` crate): master encryption key + PATs; first-boot key creation
- [ ] M6.2 Settings: shell-execution toggle, timeout, extended-path config, default provider
- [ ] M6.3 `tauri build` → AppImage + .deb + .rpm; desktop entry + icons
- [ ] M6.4 PKGBUILD for Arch/CachyOS
- [ ] M6.5 E2E smoke via agent-desktop CLI on the packaged app

## M7 — Multi-agent force (MVP — PRD §5.1 D)
- [ ] M7.1 Force persistence: force_runs, force_members, force_board, force_tasks tables + migrations (PRD D8)
- [ ] M7.2 Worktree manager: per-worker `git worktree` + branch `vibe/force-<run>/<worker>` under XDG state dir; dirty/unsupported-repo guard; cleanup on finish
- [ ] M7.3 Force runtime: Coordinator + Worker sessions; shared board service (append-only `board.jsonl` + `members.json`, `@name`/`@all` mentions, channel filters ALL/DEFAULT/TOPIC); worker tools `board_post`, `board_read`, `force_wait` (MENTIONS/ANYTHING/WORKING), `task_claim`, `task_complete` scoped to the worker's worktree
- [ ] M7.4 Budgets & guardrails: max workers 1–8 (default 3), per-worker turn cap, force wall-clock timeout, token/cost ceiling (soft-warn → hard-stop), per-agent doom-loop breaker
- [ ] M7.5 Merge & review: coordinator consolidation summary; per-worker diff + merged-candidate diff; "apply selected workers" into main tree as one snapshot (never auto-merge); persisted read-only run view
- [ ] M7.6 Force UI: composer Force mode + `/force <goal>`; live force panel (roster status/tokens/current tool, board feed + @mention graph, per-worker diff summary); message agent, stop agent, stop force

## Post-v1 backlog (from docs/ADOPTION.md §2 and PRD §5.2–5.3)
- [ ] Force V2: Narrator + Monitor roles, battle mode (A/B model arms), multi-machine remote boards
- [ ] Subagent tool for single-agent mode (spawn child session with inherit/branch/share workspace)
- [ ] MCP client + skills (SKILL.md progressive disclosure)
- [ ] Local network proxy with domain allowlist + credential brokering
- [ ] Guardian-style auto-approval reviewer
- [ ] models.dev catalog; LSP client tool; scheduled automations; auto-update
- [ ] Cross-session memory (MEMORY.md injection, consolidation)
