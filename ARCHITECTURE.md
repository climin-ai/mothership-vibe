# ARCHITECTURE.md — Mothership Vibe

## 1. Process topology

```
Tauri 2 (Rust main process)
 ├─ window mgmt, native folder dialog, keyring, notifications, tray
 ├─ spawns Go sidecar  → 127.0.0.1:<random>  (bearer token A)
 └─ spawns Python sidecar → 127.0.0.1:<random> (bearer token B)
        │
        ├─ WebKitGTK webview loads the React SPA
        │     └─ SPA → Go API (loopback HTTP + token A, AI SDK UI Message Stream SSE)
        └─ Go API → Python automation service (loopback HTTP + token B)
```

- Rust generates per-launch random tokens and ports; passes them to each sidecar via env and exposes them to the SPA via a Tauri command (`vibe_bootstrap`) returning `{ apiBaseUrl, token }`.
- Sidecars are killed on app exit and restarted (bounded retries) if they crash.
- No auth screen: loopback + token is the boundary.

## 2. Apps

### `apps/desktop` (Tauri 2, Rust)
`src-tauri/src/main.rs` stays thin: window, sidecar supervisor, keyring commands, dialog plugin, notifications. Dev: spawns `go run`/built binary from `apps/server-go`. Prod: sidecar binaries in `resources/` via `tauri.conf.json` `bundle.externalBin`.

### `apps/server-go` (Go)
- Router: `chi` or stdlib; all routes under `/api/v1`, bearer-token middleware.
- Storage: `modernc.org/sqlite` (pure Go), WAL + busy_timeout, idempotent migrations mirroring Mothership Code's `docs/DATABASE.md`.
- Agent loop: OpenAI-compatible streaming client; tool-call round-trips; step limits; pruning/doom-loop breaker; system prompts ported from `apps/server/src/agent/prompts.ts`.
- Tools: 7 tools with the same names/params/safety contracts as Mothership Code `PRD.md` §4.
- Streaming: emits the **Vercel AI SDK UI Message Stream** SSE format so `@ai-sdk/react` `useChat` works unchanged.
- Diff/PR: snapshot-bound diff review (250 KB preview, lockfile collapse) + git branch/commit/push + GitHub REST PR.
- Workspaces: register local folder (absolute, real directory); no clone flow.
- **Swarm runtime (MVP, PRD §5.1 D):** Coordinator session plans and spawns N Worker sessions (1–8, default 3); each worker gets its own `git worktree` + branch `vibe/swarm-<run>/<worker>` under the XDG state dir; shared append-only `board.jsonl` + `members.json` roster with `@mention` routing, channel filters, and a `swarm_wait` wake tool; worker tools `board_post`/`board_read`/`swarm_wait`/`task_claim`/`task_complete` layered on the 7 locked tools scoped to the worker's worktree; budgets (turn cap, wall-clock timeout, token/cost ceiling); per-worker diffs + merged-candidate diff with explicit "apply selected workers" (never auto-merge); runs persisted in SQLite (swarm_runs, swarm_members, swarm_board, swarm_tasks).

### `apps/automation-py` (Python)
- FastAPI on loopback with bearer token; `/health`, `/automations/next`.
- `next`: parse `PLAN.md` checkboxes → first unchecked slice → prompt payload; report slice completion.
- Registry pattern: future automations add routes.
- Packaged with PyInstaller.

### `apps/web` (React)
Copied from Mothership Code; adapted in M4 (token bootstrap, Open Folder, VPS bits removed). DESIGN.md tokens, `useChat`.
**UI components use UI SDK** ([ui-sdk.dev](https://ui-sdk.dev/)): `@ui-sdk/core` + `@ui-sdk/react` primitives (button, dialog, menu, toast, input, separator, …) wrapped shadcn-style in `src/components/ui/`, styled with Tailwind + DESIGN.md tokens. New UI work extends those wrappers; no other component/behavior library is introduced.

### `packages/shared`
Zod schemas copied from Mothership Code — the contract reference for Go structs and used by the web app.

## 3. Data locations (XDG)

- `~/.local/share/mothership-vibe/` — SQLite DB, attachments, swarm state (`swarm/<run>/worktrees`, `board.jsonl`, `members.json`)
- `~/.config/mothership-vibe/` — preferences
- Secrets: system keyring (master key, provider keys encrypted at rest with AES-256-GCM)

## 4. Security

Mirrors Mothership Code `docs/SECURITY.md` + `docs/API.md` §3.6 approval contract, adapted: no Docker runner — `run_command` runs as the desktop user inside the picked folder with denylist, timeout, output caps, process-group kill; shell toggle default off; permission modes Folder Jail (default) / Read-Only / Extended Path / Full Disk with mandatory approvals.
