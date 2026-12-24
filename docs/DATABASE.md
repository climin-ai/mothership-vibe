# DATABASE.md — Mothership Vibe

* **Product:** Mothership Vibe — Linux desktop AI coding agent with a multi-agent force
* **Database Engine:** SQLite 3 via `modernc.org/sqlite` (pure Go, embedded in the Go sidecar)
* **Database File Path:** `${VIBE_DATA_DIR}/mothership.db` (default `~/.local/share/mothership-vibe/mothership.db`)
* **Sources of truth:** `PRD.md`, `ARCHITECTURE.md`. Where this file conflicts with either, they win and this file is updated.
* **Schema reference:** ported from Mothership Code `docs/DATABASE.md`, adapted for local folders, no login, per-turn snapshots, approvals and the Force runtime.

---

## 1. SQLite Configuration & Conventions

### Required startup pragmas
Executed on every connection open in `apps/server-go/internal/db/db.go`:

```sql
PRAGMA journal_mode = WAL;          -- Concurrent reads during streaming writes
PRAGMA busy_timeout = 5000;         -- Wait up to 5s before SQLITE_BUSY
PRAGMA foreign_keys = ON;           -- Strictly enforce FOREIGN KEY constraints (per connection!)
PRAGMA synchronous = NORMAL;        -- Optimal durability/speed balance for WAL mode
```

> `foreign_keys` is a **per-connection** pragma in SQLite. With `database/sql` + `modernc.org/sqlite`, the driver DSN must also carry `_pragma=foreign_keys(1)` (and `_pragma=busy_timeout(5000)`, `_pragma=journal_mode(WAL)`) so pooled connections inherit them.

### Schema conventions
* **Naming:** strict `snake_case` for all tables, columns, indexes and constraints. Tables are plural.
* **Primary keys:** server-generated `TEXT` UUIDv4 or ULID values for new records (Go `crypto/rand` / ULID). Reserved constants are used only for the built-in providers and optional dev fixtures in §7. Treat IDs as opaque strings.
* **Timestamps:** every table includes `created_at` and `updated_at` stored as ISO-8601 UTC `TEXT` (`strftime('%Y-%m-%dT%H:%M:%fZ', 'now')`). `updated_at` is set by the application on every `UPDATE` (or by triggers — see §5).
* **Soft deletes:** `deleted_at TEXT DEFAULT NULL` is used on user-managed entities (`providers`, `workspaces`, `sessions`, `force_runs`) so accidental deletions can be recovered and audit history (`runs`, `pull_requests`, `messages`, `tool_calls`) remains intact. Child tables that are pure audit logs (`messages`, `runs`, `tool_calls`, `force_board`, `force_tasks`, `force_members`) have no `deleted_at`; they are removed only by physical cascade.
* **Deletion rules:** in one transaction, mark a workspace and its active sessions deleted together, or mark a provider deleted and clear its active session references. Preserve historical runs, messages, tool calls and PRs. Exclude deleted rows from normal reads and reject runs against deleted resources. Foreign-key actions apply only to physical deletes.
* **Uniqueness after deletion:** reserve unique provider names/slugs and active workspace slugs/paths via partial unique indexes (`WHERE deleted_at IS NULL`). A duplicate create returns `409 CONFLICT`.
* **Secrets at rest:** `providers.api_key_encrypted` and `workspaces.github_pat_encrypted` store AES-256-GCM ciphertexts (`iv:authTag:ciphertext` in hex) encrypted with the keyring-backed master key (`VIBE_MASTER_KEY`, delivered over stdin — never stored in the DB or on disk). Plaintext keys are never written to SQLite or returned by the API.
* **Booleans:** `INTEGER NOT NULL DEFAULT 0 CHECK (col IN (0, 1))`.
* **JSON columns:** `TEXT` holding validated JSON (`args_json`, `parts_json`, `mentions_json`, `value_json`); never queried by JSON functions except FTS/read paths noted below.

---

## 2. Table Definitions

### 2.1 `providers`
Configured OpenAI-compatible API providers (Fireworks Nexus, Climin AI Gateway, Custom).

| Column | Type | Constraints / Default | Description |
| :--- | :--- | :--- | :--- |
| `id` | `TEXT` | `PRIMARY KEY` | Provider ID (e.g., `prov_fireworks`). |
| `name` | `TEXT` | `NOT NULL UNIQUE` | Display name. |
| `slug` | `TEXT` | `NOT NULL UNIQUE` | Preset/custom identifier (`fireworks`, `climin`, `custom`, …). |
| `base_url` | `TEXT` | `NOT NULL` | OpenAI-compatible base URL. |
| `api_key_encrypted` | `TEXT` | `DEFAULT NULL` | AES-256-GCM encrypted API key (nullable for local vLLM). |
| `default_model` | `TEXT` | `NOT NULL` | Default model ID for this provider. |
| `supports_vision` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK (supports_vision IN (0, 1))` | Whether the default model accepts images (unknown → `0`, vision off). |
| `protocol` | `TEXT` | `NOT NULL DEFAULT 'auto' CHECK (protocol IN ('auto', 'openai', 'messages'))` | Added in migration `020_provider_protocol_and_cache_creation`. Wire protocol override (`auto` detects from `base_url`). |
| `is_default` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK (is_default IN (0, 1))` | `1` if the active default provider (at most one active row — partial unique index §5). |
| `created_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Creation timestamp (UTC). |
| `updated_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Last update timestamp (UTC). |
| `deleted_at` | `TEXT` | `DEFAULT NULL` | Soft-delete timestamp. |

### 2.2 `workspaces`
Local folders opened as workspaces (Code Mode). No clone-into-app flow; `local_path` is the user's directory.

| Column | Type | Constraints / Default | Description |
| :--- | :--- | :--- | :--- |
| `id` | `TEXT` | `PRIMARY KEY` | Unique workspace ID. |
| `name` | `TEXT` | `NOT NULL` | Display name (folder basename by default). |
| `slug` | `TEXT` | `NOT NULL` | Single directory segment matching `^[a-z0-9_-]+$` (used in branch names `vibe/<slug>`). Unique among active rows via `idx_workspaces_active_slug`. |
| `local_path` | `TEXT` | `NOT NULL` | Canonical absolute path of the opened folder (symlinks resolved). Unique among active rows via `idx_workspaces_active_path`. |
| `default_branch` | `TEXT` | `NOT NULL DEFAULT 'main'` | Detected git branch (empty-safe default when not a repo). |
| `remote_url` | `TEXT` | `DEFAULT NULL` | Detected git remote URL (for PR links/display); `NULL` for non-git folders. |
| `is_git_repo` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK (is_git_repo IN (0, 1))` | `1` if the folder is a git repository (required for Force and PR shipping). |
| `github_pat_encrypted` | `TEXT` | `DEFAULT NULL` | Optional AES-256-GCM encrypted GitHub PAT for PR creation/push. |
| `default_permission_mode` | `TEXT` | `NOT NULL DEFAULT 'folder_jail' CHECK (default_permission_mode IN ('folder_jail','read_only','extended_path','full_disk'))` | Default permission mode for this workspace. |
| `has_plan_md` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK (has_plan_md IN (0, 1))` | `1` if a root `PLAN.md` with runnable checkbox slices was detected. |
| `preview_enabled` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK (preview_enabled IN (0, 1))` | Migration `025`: one-time per-workspace preview/commands opt-in (vibe.md VB-3). |
| `created_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Creation timestamp (UTC). |
| `updated_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Last update timestamp (UTC). |
| `deleted_at` | `TEXT` | `DEFAULT NULL` | Soft-delete timestamp (removes from the app; never deletes files). |

### 2.3 `sessions`
Code Mode sessions under a workspace, repo-free Chat Mode sessions (`workspace_id = NULL`), guided Vibe Mode sessions (`vibe`, migration `021`), and Force sessions (major, captain, privates).

| Column | Type | Constraints / Default | Description |
| :--- | :--- | :--- | :--- |
| `id` | `TEXT` | `PRIMARY KEY` | Unique session ID. |
| `workspace_id` | `TEXT` | `REFERENCES workspaces(id) ON DELETE CASCADE` (nullable) | Parent workspace for Code Mode / Force sessions; `NULL` for Chat Mode. |
| `kind` | `TEXT` | `NOT NULL DEFAULT 'code' CHECK (kind IN ('code','chat','force','vibe'))` (migration `021` widens with `vibe`) | Workspace mode: local folder + tools (`code`), repo-free chat with only `web_fetch` (`chat`), a Force session (`force`), or a guided Vibe session (`vibe` — workspace required, folder jail only, plan approval gated). |
| `force_run_id` | `TEXT` | `REFERENCES force_runs(id) ON DELETE SET NULL` (nullable) | Force run this session belongs to (major, captain or private); `NULL` for ordinary sessions. |
| `force_role` | `TEXT` | `CHECK (force_role IN ('major','captain','private'))` (nullable) | Rank inside a Force run. |
| `branch_name` | `TEXT` | `DEFAULT NULL` | Branch for a Force private (`vibe/force-<run>/<private>`); `NULL` otherwise. |
| `worktree_path` | `TEXT` | `DEFAULT NULL` | Absolute path of the Force private's git worktree under `${VIBE_DATA_DIR}/force/<run>/worktrees/`; `NULL` otherwise. |
| `provider_id` | `TEXT` | `REFERENCES providers(id) ON DELETE SET NULL` | Last selected provider for this session. |
| `title` | `TEXT` | `NOT NULL DEFAULT 'New session'` | Editable session title (`New chat` default in Chat Mode). |
| `model_id` | `TEXT` | `NOT NULL` | Active model identifier. |
| `mode` | `TEXT` | `NOT NULL DEFAULT 'build' CHECK (mode IN ('build','plan','next','ask','chat','force'))` | Active composer mode (`chat` reserved for Chat Mode, `force` for Force sessions). |
| `reasoning_effort` | `TEXT` | `NOT NULL DEFAULT 'max' CHECK (reasoning_effort IN ('default','minimal','low','medium','high','max'))` | Selected reasoning effort level. |
| `permission_mode` | `TEXT` | `NOT NULL DEFAULT 'folder_jail' CHECK (permission_mode IN ('folder_jail','read_only','extended_path','full_disk'))` | Active permission mode. |
| `total_tokens` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK (total_tokens >= 0)` | Cumulative tokens used in this session. |
| `total_cost_usd` | `REAL` | `NOT NULL DEFAULT 0.0 CHECK (total_cost_usd >= 0.0)` | Cumulative estimated session cost (USD). |
| `last_activity_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Timestamp of most recent message or run. |
| `created_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Creation timestamp (UTC). |
| `updated_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Last update timestamp (UTC). |
| `deleted_at` | `TEXT` | `DEFAULT NULL` | Soft-delete timestamp. |
| `parent_session_id` | `TEXT` | `REFERENCES sessions(id) ON DELETE SET NULL` (nullable, migration `014`) | Source session of a `/compact` continuation; `NULL` for ordinary sessions. |
| `compacted_at` | `TEXT` | `DEFAULT NULL` (migration `014`) | When this session was compacted into a continuation session. |
| `plan_approved_at` | `TEXT` | `DEFAULT NULL` (migration `021`) | Vibe plan-approval stamp (`POST /sessions/{id}/plan/approve`); build turns are refused while `NULL`. Always `NULL` for code/chat/force sessions. |
| `model_roles_json` | `TEXT` | `DEFAULT NULL` (migration `026`) | Phase 9 MR-1 per-session model-role map (`orchestrator`, `executor`, `verifier`, `judge`, `memory`, `fallback`) with provider/model IDs only. `NULL` means roles off (all legacy rows). |

Constraint: `CHECK (kind <> 'force' OR (workspace_id IS NOT NULL AND force_run_id IS NOT NULL))` — a Force session must belong to a workspace and a Force run.

### 2.4 `messages`
Ordered conversation turns (`user`, `assistant`, `system`) for session replay, FTS search and export.

| Column | Type | Constraints / Default | Description |
| :--- | :--- | :--- | :--- |
| `id` | `TEXT` | `PRIMARY KEY` | Server-generated UUID/ULID, independent of the incoming UI message ID. |
| `session_id` | `TEXT` | `NOT NULL REFERENCES sessions(id) ON DELETE CASCADE` | Parent session. |
| `run_id` | `TEXT` | `REFERENCES runs(id) ON DELETE SET NULL` (nullable) | Run that produced this message (assistant messages); `NULL` for user/system messages. |
| `role` | `TEXT` | `NOT NULL CHECK (role IN ('system','user','assistant'))` | Message author role. |
| `content` | `TEXT` | `NOT NULL` | Text derived from the message's text parts (empty string when none). |
| `parts_json` | `TEXT` | `DEFAULT NULL` | Serialized `UIMessage.parts` for replay (includes attachment refs, tool parts). |
| `created_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Creation timestamp (UTC). |
| `updated_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Last update timestamp (UTC). |

### 2.5 `runs`
Telemetry and execution metrics for every streaming agent turn (`POST /api/v1/chat`) and every Force worker turn.

| Column | Type | Constraints / Default | Description |
| :--- | :--- | :--- | :--- |
| `id` | `TEXT` | `PRIMARY KEY` | Unique run ID. |
| `session_id` | `TEXT` | `NOT NULL REFERENCES sessions(id) ON DELETE CASCADE` | Parent session. |
| `force_run_id` | `TEXT` | `REFERENCES force_runs(id) ON DELETE SET NULL` (nullable) | Force run this turn belongs to (for per-run aggregation); `NULL` for ordinary turns. |
| `provider_id` | `TEXT` | `REFERENCES providers(id) ON DELETE SET NULL` | Provider used for this run. |
| `model_id` | `TEXT` | `NOT NULL` | Model ID executed. |
| `status` | `TEXT` | `NOT NULL DEFAULT 'running' CHECK (status IN ('running','completed','aborted','failed'))` | Run lifecycle state. |
| `input_tokens` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK (input_tokens >= 0)` | Prompt tokens consumed. |
| `output_tokens` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK (output_tokens >= 0)` | Completion tokens generated. |
| `cache_read_tokens` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK (cache_read_tokens >= 0)` | Cached prompt tokens read. |
| `cache_creation_tokens` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK (cache_creation_tokens >= 0)` | Added in migration `020_provider_protocol_and_cache_creation`. Prompt-cache tokens written (reported by native `/v1/messages`). |
| `context_tokens` | `INTEGER` | `DEFAULT NULL CHECK (context_tokens >= 0)` | Tokens occupying the last model request's context (`NULL` when unknown — never a cumulative total or stand-in zero). |
| `context_limit` | `INTEGER` | `DEFAULT NULL CHECK (context_limit > 0)` | Model context capacity when known. |
| `tokens_per_sec` | `REAL` | `NOT NULL DEFAULT 0.0 CHECK (tokens_per_sec >= 0.0)` | Measured throughput (`tok/s` pill). |
| `cost_usd` | `REAL` | `NOT NULL DEFAULT 0.0 CHECK (cost_usd >= 0.0)` | Estimated run cost (USD); `0.0` = not calculated. |
| `duration_ms` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK (duration_ms >= 0)` | Wall-clock duration in milliseconds. |
| `error_code` | `TEXT` | `DEFAULT NULL` | Standardized error code if `status = 'failed'`. |
| `correction_limit` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK (correction_limit >= 0 AND correction_limit <= 2)` (migration `028`) | Parent-turn shared correction budget (default 2 for new parent turns; legacy rows 0). |
| `corrections_used` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK (corrections_used >= 0)` (migration `028`) | Correction rounds reserved/dispatched for this parent turn across all workers. |
| `corrections_remaining` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK (corrections_remaining >= 0)` (migration `028`) | Remaining attempts; decremented atomically before dispatch and preserved across restarts. |
| `correction_in_flight` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK (correction_in_flight IN (0,1))` (migration `028`) | A correction round is dispatched and awaiting fresh evidence/judgment; an interrupted in-flight row stops instead of replaying side effects. |
| `correction_last_candidate_digest` | `TEXT` | `DEFAULT NULL` (migration `028`) | Candidate digest at the last reserved correction/dispatch (used for no-progress detection). |
| `correction_last_finding_signature` | `TEXT` | `DEFAULT NULL` (migration `028`) | Canonical actionable-finding signature for repeated-failure detection. |
| `correction_verdict` | `TEXT` | `DEFAULT NULL CHECK (correction_verdict IS NULL OR correction_verdict IN ('verified','failed','blocked','incomplete','cancelled'))` (migration `028`) | Last Go-derived evaluation verdict for the correction flow. |
| `correction_stop_reason` | `TEXT` | `DEFAULT NULL` (migration `028`) | Terminal correction stop reason (`exhausted`, `no_progress`, `repeated_failure`, `cancelled`, `policy_denied`, `missing_approval`, `unsafe_action`, `interrupted`, `in_progress`, `blocked`, `incomplete`, `error`) once stopped. |
| `correction_updated_at` | `TEXT` | `DEFAULT NULL` (migration `028`) | Set once when the correction state is initialized; `NULL` marks rows not yet initialized. |
| `created_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Run start timestamp (UTC). |
| `updated_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Run completion/update timestamp (UTC). |

**Correction budget (MR-14):** `EnsureRunCorrectionState` initializes the budget once (`correction_updated_at` non-null); restarts reuse it and never refill remaining attempts. `ReserveRunCorrection` atomically increments `corrections_used`, decrements `corrections_remaining`, and sets `correction_in_flight = 1` only when remaining > 0, no stop reason is recorded and no round is in flight, so concurrent findings cannot overspend the shared parent-turn budget. State lives on the parent run row (`runs`), and `UpdateRunCorrectionState` persists round completion/verdict/stop reason for restart-safe reporting.

**Usage aggregation (C2/MR-6, docs/API.md §6.18):** `GET /api/v1/usage/summary` aggregates per-model-call rows from `model_calls` (§2.5.1) and includes legacy `runs` rows that have no recorded calls exactly once (unified view). It reads only counts and token/cost columns — no prompt or response text. `DELETE /api/v1/usage` never deletes run or call rows; it stamps `app_settings["usage_cleared_at"]` (RFC3339, millisecond layout) and summaries exclude rows with `created_at` at or before the marker. `cost` aggregates to `null` unless at least one row in the group carries a priced cost (`cost_usd > 0` for legacy runs; non-null priced `cost_usd` for calls). `totals.runs` counts the unified call rows (model calls, including failed calls with reported usage; a legacy run row counts once as an executor call). `by_role` groups by logical role; fallback calls keep their original role.

### 2.5.1 `model_calls`

One row per underlying provider model call (Phase 9 MR-6). Only identifiers, role/attempt, status and token/cost counters are stored — never prompt, response or tool text.

| Column | Type | Constraints / Default | Description |
| :--- | :--- | :--- | :--- |
| `id` | `TEXT` | `PRIMARY KEY` | Unique model-call id (`mc_...`). |
| `session_id` | `TEXT` | `NOT NULL REFERENCES sessions(id) ON DELETE CASCADE` | Session that owns the parent turn. |
| `parent_run_id` | `TEXT` | `NOT NULL REFERENCES runs(id) ON DELETE CASCADE` | Parent turn run row (planner, executor, verifier, judge, memory shares it). |
| `role` | `TEXT` | `NOT NULL DEFAULT 'executor' CHECK (role IN ('orchestrator','executor','verifier','judge','memory','fallback'))` | Logical model role; a fallback call keeps the role whose call failed. |
| `attempt` | `INTEGER` | `NOT NULL DEFAULT 1 CHECK (attempt >= 1)` | Logical attempt number (e.g., planner format repair is attempt 2; later corrections increment it). |
| `provider_id` | `TEXT` | `REFERENCES providers(id) ON DELETE SET NULL` | Actual provider called. |
| `model_id` | `TEXT` | `NOT NULL` | Actual model called. |
| `status` | `TEXT` | `NOT NULL DEFAULT 'completed' CHECK (status IN ('completed','failed','aborted'))` | Call outcome; failed calls with reported usage are included in usage. |
| `input_tokens` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK (input_tokens >= 0)` | Reported input tokens. |
| `output_tokens` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK (output_tokens >= 0)` | Reported output tokens. |
| `cache_read_tokens` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK (cache_read_tokens >= 0)` | Reported cache-read tokens. |
| `cache_creation_tokens` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK (cache_creation_tokens >= 0)` | Reported cache-creation tokens. |
| `cost_usd` | `REAL` | `DEFAULT NULL CHECK (cost_usd IS NULL OR cost_usd >= 0)` | Priced USD cost; `NULL` means unknown (never rendered as `0`). |
| `fallback_of_call_id` | `TEXT` | `REFERENCES model_calls(id) ON DELETE SET NULL` | Failed primary call this call fell back from (HARDENING §B.7 `fallback_of_run_id` relationship). |
| `created_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Call time (UTC) used for range/clear/day filters. |
| `updated_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Last update time (UTC). |

Indexes: `idx_model_calls_parent_run (parent_run_id)`, `idx_model_calls_session_created (session_id, created_at)`, `idx_model_calls_created (created_at)`. Migration `027_add_model_calls` also backfills existing `runs` rows as `mc_legacy_<run_id>` executor calls.

### 2.6 `tool_calls`
Audit log of every tool invocation during a run — the 7 locked tools plus the 5 Force board/task tools.

| Column | Type | Constraints / Default | Description |
| :--- | :--- | :--- | :--- |
| `id` | `TEXT` | `PRIMARY KEY` | Unique tool call ID. |
| `run_id` | `TEXT` | `NOT NULL REFERENCES runs(id) ON DELETE CASCADE` | Parent agent run. |
| `tool_name` | `TEXT` | `NOT NULL CHECK (tool_name IN ('list_files','read_file','write_file','search_code','run_command','git_diff','web_fetch','board_post','board_read','force_wait','task_claim','task_complete'))` | Locked 7 tools + Force tools. |
| `args_json` | `TEXT` | `NOT NULL` | JSON-serialized validated tool parameters. |
| `status` | `TEXT` | `NOT NULL DEFAULT 'running' CHECK (status IN ('running','success','error','blocked'))` | Execution outcome (`blocked` = sandbox/policy/approval denial). |
| `approval_status` | `TEXT` | `NOT NULL DEFAULT 'not_required' CHECK (approval_status IN ('not_required','pending','approved','denied'))` | Approval gate state for this call. |
| `sandbox_layer` | `TEXT` | `DEFAULT NULL CHECK (sandbox_layer IN ('none','bwrap','landlock','seccomp','bwrap+landlock','bwrap+seccomp','bwrap+landlock+seccomp'))` | Which containment layer(s) engaged for `run_command` (reported to the UI). |
| `exit_code` | `INTEGER` | `DEFAULT NULL` | Process exit code (for `run_command`). |
| `output_preview` | `TEXT` | `DEFAULT NULL` | Truncated stdout/stderr or result summary (max 4 KB). |
| `duration_ms` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK (duration_ms >= 0)` | Tool execution duration in milliseconds. |
| `created_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Creation timestamp (UTC). |
| `updated_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Last update timestamp (UTC). |

### 2.7 `approval_grants`
Session-scoped "remember for session" approval rules created from the Approval card.

| Column | Type | Constraints / Default | Description |
| :--- | :--- | :--- | :--- |
| `id` | `TEXT` | `PRIMARY KEY` | Grant ID. |
| `session_id` | `TEXT` | `NOT NULL REFERENCES sessions(id) ON DELETE CASCADE` | Session the grant applies to. |
| `tool_name` | `TEXT` | `NOT NULL CHECK (tool_name IN ('list_files','read_file','write_file','search_code','run_command','git_diff','web_fetch'))` | Tool the grant covers. |
| `resource_pattern` | `TEXT` | `NOT NULL` | Wildcard/prefix pattern (e.g., `git *`, `src/**`). |
| `effect` | `TEXT` | `NOT NULL DEFAULT 'allow' CHECK (effect IN ('allow'))` | Only `allow` grants are persisted; `deny` is never remembered. |
| `created_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Creation timestamp (UTC). |
| `updated_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Last update timestamp (UTC). |

Unique: `UNIQUE (session_id, tool_name, resource_pattern)`.

### 2.8 `pull_requests`
Branches, commits and GitHub PRs shipped from Mothership Vibe.

| Column | Type | Constraints / Default | Description |
| :--- | :--- | :--- | :--- |
| `id` | `TEXT` | `PRIMARY KEY` | Unique PR record ID. |
| `workspace_id` | `TEXT` | `NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE` | Target workspace. |
| `session_id` | `TEXT` | `REFERENCES sessions(id) ON DELETE SET NULL` | Session that produced the changes. |
| `branch_name` | `TEXT` | `NOT NULL` | Created feature branch name. |
| `commit_sha` | `TEXT` | `NOT NULL` | Git commit hash pushed to remote. |
| `pr_number` | `INTEGER` | `DEFAULT NULL` | GitHub PR number (NULL while the PR is pending after a successful push). |
| `pr_url` | `TEXT` | `DEFAULT NULL` | Live GitHub Pull Request URL. |
| `snapshot_id` | `TEXT` | `DEFAULT NULL` | Reviewed snapshot bound to this commit (recovery). `NULL` on rows without a completed review. |
| `title` | `TEXT` | `NOT NULL` | Pull Request title. |
| `status` | `TEXT` | `NOT NULL DEFAULT 'open' CHECK (status IN ('open','merged','closed'))` | PR state. |
| `created_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Creation timestamp (UTC). |
| `updated_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Last update timestamp (UTC). |

### 2.9 `attachments`
Session-scoped uploaded files. Bytes live on disk under `${VIBE_DATA_DIR}/attachments/<session_id>/<attachment_id>/`; this table is the metadata record.

| Column | Type | Constraints / Default | Description |
| :--- | :--- | :--- | :--- |
| `id` | `TEXT` | `PRIMARY KEY` | Server-generated attachment ID. |
| `session_id` | `TEXT` | `NOT NULL REFERENCES sessions(id) ON DELETE CASCADE` | Owning session. |
| `workspace_id` | `TEXT` | `REFERENCES workspaces(id) ON DELETE CASCADE` (nullable) | Owning workspace for Code Mode; `NULL` for Chat Mode. |
| `original_name` | `TEXT` | `NOT NULL` | Sanitized display name (no path separators, bounded length). |
| `media_type` | `TEXT` | `NOT NULL` | Validated MIME type (from magic bytes, not the extension alone). |
| `size_bytes` | `INTEGER` | `NOT NULL CHECK (size_bytes >= 0)` | Uploaded size in bytes. |
| `kind` | `TEXT` | `NOT NULL CHECK (kind IN ('text','image'))` | Attachment category. |
| `storage_key` | `TEXT` | `NOT NULL` | Server-managed relative reference (`<session_id>/<attachment_id>`), never an absolute path. |
| `derived_json` | `TEXT` | `DEFAULT NULL` | Processing metadata: truncated flag, byte/char counts, image width/height, preview name. |
| `status` | `TEXT` | `NOT NULL DEFAULT 'processing' CHECK (status IN ('processing','ready','failed'))` | Processing state; `ready` is required before the model may read it. |
| `created_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Creation timestamp (UTC). |
| `updated_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Last update timestamp (UTC). |

### 2.10 `turn_snapshots`
Git snapshots power the workspace timeline, **Revert this turn** and the turn diff.

| Column | Type | Constraints / Default | Description |
| :--- | :--- | :--- | :--- |
| `id` | `TEXT` | `PRIMARY KEY` | Snapshot ID. |
| `workspace_id` | `TEXT` | `NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE` | Workspace the snapshot belongs to. |
| `session_id` | `TEXT` | `NOT NULL REFERENCES sessions(id) ON DELETE CASCADE` | Session that owns the turn. |
| `run_id` | `TEXT` | `REFERENCES runs(id) ON DELETE SET NULL` (nullable) | Run (turn) this snapshot precedes. |
| `label` | `TEXT` | `NOT NULL DEFAULT 'Before turn'` | First prompt line, action, manual name or plan step. |
| `kind` | `TEXT` | `NOT NULL DEFAULT 'auto'` | One of `auto`, `manual`, `plan_step`. |
| `scope` | `TEXT` | `NOT NULL DEFAULT 'turn'` | `turn` participates in one-turn revert, `timeline` is an extra workspace checkpoint, `worker` belongs to an isolated worktree. |
| `snapshot_ref` | `TEXT` | `NOT NULL` | Git tree/commit object ref created with `git stash create`-style tree capture (or `git write-tree` + commit-tree) stored in the repo's object DB. |
| `base_head` | `TEXT` | `NOT NULL` | `HEAD` commit SHA at snapshot time. |
| `reverted_at` | `TEXT` | `DEFAULT NULL` | When the user reverted to this snapshot (`NULL` if never reverted). |
| `created_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Creation timestamp (UTC). |
| `updated_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Last update timestamp (UTC). |

### 2.11 `force_runs`
A multi-agent Force run: goal, budgets, status and totals.

| Column | Type | Constraints / Default | Description |
| :--- | :--- | :--- | :--- |
| `id` | `TEXT` | `PRIMARY KEY` | Force run ID. |
| `workspace_id` | `TEXT` | `NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE` | Workspace the Force runs against. |
| `coordinator_session_id` | `TEXT` | `REFERENCES sessions(id) ON DELETE SET NULL` | The Major session (the planner/consolidator). |
| `title` | `TEXT` | `NOT NULL` | Run title (derived from goal, editable). |
| `goal` | `TEXT` | `NOT NULL` | User-supplied goal prompt. |
| `status` | `TEXT` | `NOT NULL DEFAULT 'planning' CHECK (status IN ('planning','running','completed','stopped','failed'))` | Run lifecycle. |
| `worker_count` | `INTEGER` | `NOT NULL CHECK (worker_count BETWEEN 1 AND 8)` | Requested private count (default 3, max 8). |
| `max_turns_per_worker` | `INTEGER` | `NOT NULL DEFAULT 20 CHECK (max_turns_per_worker > 0)` | Per-private turn cap (also caps the captain). |
| `wall_clock_seconds` | `INTEGER` | `NOT NULL DEFAULT 1800 CHECK (wall_clock_seconds > 0)` | Run wall-clock timeout. |
| `token_ceiling` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK (token_ceiling >= 0)` | Always `0` (unlimited) since P6.8: the app does not token-limit Force runs — the provider's own account limits stop a run (`PROVIDER_LIMIT`) and it can be continued. Legacy rows keep their old value. |
| `tokens_used` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK (tokens_used >= 0)` | Running token total across all members. |
| `cost_usd` | `REAL` | `NOT NULL DEFAULT 0.0 CHECK (cost_usd >= 0.0)` | Running estimated cost. |
| `error_code` | `TEXT` | `DEFAULT NULL` | Standardized error code on `failed`. |
| `verdict` | `TEXT` | `DEFAULT NULL CHECK (verdict IS NULL OR verdict IN ('pass','fail'))` | The captain's verdict from `verify_report` (`NULL` until the captain reports). |
| `started_at` | `TEXT` | `DEFAULT NULL` | When execution started (after planning). |
| `finished_at` | `TEXT` | `DEFAULT NULL` | When the run reached a terminal status. |
| `created_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Creation timestamp (UTC). |
| `updated_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Last update timestamp (UTC). |
| `deleted_at` | `TEXT` | `DEFAULT NULL` | Soft-delete timestamp (hides a finished run from history; worktrees cleaned up). |

### 2.12 `force_members`
One row per participant in a Force run: the Major, the Captain (verifier) and each Private.

| Column | Type | Constraints / Default | Description |
| :--- | :--- | :--- | :--- |
| `id` | `TEXT` | `PRIMARY KEY` | Member ID. |
| `force_run_id` | `TEXT` | `NOT NULL REFERENCES force_runs(id) ON DELETE CASCADE` | Parent Force run. |
| `session_id` | `TEXT` | `NOT NULL UNIQUE REFERENCES sessions(id) ON DELETE CASCADE` | The member's own session. |
| `name` | `TEXT` | `NOT NULL` | Board handle (`major`, `captain`, `private-1` … `private-8`); unique per run via `UNIQUE (force_run_id, name)`. |
| `role` | `TEXT` | `NOT NULL CHECK (role IN ('major','captain','private'))` | Member rank. |
| `status` | `TEXT` | `NOT NULL DEFAULT 'idle' CHECK (status IN ('idle','working','waiting','done','failed','stopped'))` | Live status shown in the Force panel. |
| `branch_name` | `TEXT` | `DEFAULT NULL` | Private branch (`vibe/force-<run>/<private>`); `NULL` for the Major and the Captain. |
| `worktree_path` | `TEXT` | `DEFAULT NULL` | Private worktree path; `NULL` for the Major and the Captain. |
| `tokens_used` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK (tokens_used >= 0)` | Member token total. |
| `cost_usd` | `REAL` | `NOT NULL DEFAULT 0.0 CHECK (cost_usd >= 0.0)` | Member estimated cost. |
| `turns_used` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK (turns_used >= 0)` | Turns consumed (against `max_turns_per_worker`). |
| `error_code` | `TEXT` | `DEFAULT NULL` | Error code when `status = 'failed'`. |
| `finished_at` | `TEXT` | `DEFAULT NULL` | When the member reached a terminal status. |
| `created_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Creation timestamp (UTC). |
| `updated_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Last update timestamp (UTC). |

Constraint: `CHECK (role <> 'private' OR (branch_name IS NOT NULL AND worktree_path IS NOT NULL))` (migration 017; 016 had `coordinator`/`worker`).

### 2.13 `force_board`
Append-only shared board mirroring `board.jsonl` on disk (DB is the queryable copy; the file is the append log). Each `board.jsonl` line is `{ "seq", "id", "agent", "channel", "mentions", "text", "time" }` — PRD §5.1 D3's `{seq, agent, text, time}` plus the row's `id`, `channel` and parsed `mentions` — appended in `seq` order under the same lock that assigns the sequence (`internal/force/board.go`); `members.json` in the run directory mirrors the `force_members` roster.

| Column | Type | Constraints / Default | Description |
| :--- | :--- | :--- | :--- |
| `id` | `TEXT` | `PRIMARY KEY` | Board entry ID. |
| `force_run_id` | `TEXT` | `NOT NULL REFERENCES force_runs(id) ON DELETE CASCADE` | Parent Force run. |
| `seq` | `INTEGER` | `NOT NULL CHECK (seq > 0)` | Monotonic sequence per run; `UNIQUE (force_run_id, seq)`. |
| `agent` | `TEXT` | `NOT NULL` | Author member name (matches `force_members.name`). |
| `channel` | `TEXT` | `NOT NULL DEFAULT 'DEFAULT' CHECK (channel IN ('ALL','DEFAULT','TOPIC'))` | Channel filter shown in the Force panel. |
| `mentions_json` | `TEXT` | `NOT NULL DEFAULT '[]'` | JSON array of mentioned member names (`@name` / `@all`). |
| `text` | `TEXT` | `NOT NULL` | Message body (plain text/markdown). |
| `created_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Creation timestamp (UTC). |
| `updated_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Last update timestamp (UTC). |

### 2.14 `force_tasks`
Work items the Coordinator creates and Workers claim.

| Column | Type | Constraints / Default | Description |
| :--- | :--- | :--- | :--- |
| `id` | `TEXT` | `PRIMARY KEY` | Task ID. |
| `force_run_id` | `TEXT` | `NOT NULL REFERENCES force_runs(id) ON DELETE CASCADE` | Parent Force run. |
| `title` | `TEXT` | `NOT NULL` | Short task title. |
| `description` | `TEXT` | `NOT NULL DEFAULT ''` | Task details/prompt context. |
| `status` | `TEXT` | `NOT NULL DEFAULT 'open' CHECK (status IN ('open','claimed','done','failed'))` | Task state. |
| `claimed_by_member_id` | `TEXT` | `REFERENCES force_members(id) ON DELETE SET NULL` (nullable) | Worker that claimed the task. |
| `result_summary` | `TEXT` | `DEFAULT NULL` | Worker's completion summary. |
| `created_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Creation timestamp (UTC). |
| `updated_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Last update timestamp (UTC). |

### 2.15 `app_settings`
Small key-value store for app-level settings that must survive across the SPA and sidecars (shell toggle, timeouts, sandbox mode, default provider, etc.). UI preferences stay in `localStorage`.

| Column | Type | Constraints / Default | Description |
| :--- | :--- | :--- | :--- |
| `key` | `TEXT` | `PRIMARY KEY` | Setting key (e.g., `shell_enabled`, `shell_timeout_seconds`, `sandbox_mode`, `default_provider_id`, `usage_cleared_at`). |
| `value_json` | `TEXT` | `NOT NULL` | JSON-encoded value (string, number, boolean, object). |
| `created_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Creation timestamp (UTC). |
| `updated_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Last update timestamp (UTC). |

### 2.16 `plans` (VB-2)
Vibe plan proposals (migration `022`): every Vibe plan-mode turn proposes the validated plan block; approval stamps `sessions.plan_approved_at` and switches the mode to build. Edits save as a NEW version; the original proposal stays.

| Column | Type | Constraints / Default | Description |
| :--- | :--- | :--- | :--- |
| `id` | `TEXT` | `PRIMARY KEY` | Unique plan ID. |
| `session_id` | `TEXT` | `NOT NULL REFERENCES sessions(id) ON DELETE CASCADE` | Owning Vibe session. |
| `version` | `INTEGER` | `NOT NULL DEFAULT 1 CHECK (version > 0)` | Per-session monotonic version (edits bump it). |
| `status` | `TEXT` | `NOT NULL DEFAULT 'proposed' CHECK (status IN ('proposed','approved','rejected'))` | Proposal lifecycle. |
| `plan_json` | `TEXT` | `NOT NULL` | The validated plan block: `{ goal, steps[{id,title,detail,files[],risk}], assumptions[], questions[] }`. |
| `done_steps` | `TEXT` | `NOT NULL DEFAULT '[]' CHECK (done_steps <> '')` | JSON array of done step ids (the approved plan's checkboxes). |
| `created_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Creation timestamp (UTC). |
| `updated_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))` | Last update timestamp (UTC). |

Index: `idx_plans_session ON plans(session_id, version DESC)` — the latest plan for a session (the PlanCard's source).

### 2.17 `messages_fts` (FTS5 virtual table)
Full-text search over session messages powering the sidebar `Search sessions…`.

```sql
CREATE VIRTUAL TABLE IF NOT EXISTS messages_fts USING fts5(
  content,
  content='messages',
  content_rowid='rowid',
  tokenize='unicode61'
);
```

Kept in sync by triggers on `messages`:

```sql
CREATE TRIGGER IF NOT EXISTS trg_messages_fts_ai AFTER INSERT ON messages BEGIN
  INSERT INTO messages_fts(rowid, content) VALUES (new.rowid, new.content);
END;
CREATE TRIGGER IF NOT EXISTS trg_messages_fts_ad AFTER DELETE ON messages BEGIN
  INSERT INTO messages_fts(messages_fts, rowid, content) VALUES ('delete', old.rowid, old.content);
END;
CREATE TRIGGER IF NOT EXISTS trg_messages_fts_au AFTER UPDATE OF content ON messages BEGIN
  INSERT INTO messages_fts(messages_fts, rowid, content) VALUES ('delete', old.rowid, old.content);
  INSERT INTO messages_fts(rowid, content) VALUES (new.rowid, new.content);
END;
```

Query: `SELECT m.session_id, snippet(messages_fts, 0, '[', ']', '…', 12) FROM messages_fts JOIN messages m ON m.rowid = messages_fts.rowid WHERE messages_fts MATCH ? ORDER BY rank LIMIT 50;`

### 2.18 `reports` (Phase 9 MR-16)
Persisted final reports for human review (migration `029_add_reports`). `payload_json` holds the strict shared `reviewReportSchema` — bounded, redacted candidate diff, criteria/evidence, Judge findings, corrections, fallback calls and per-call usage. Key fields are columns so reports reopen after restart and stale review actions are rejected.

| Column | Type | Constraints / Default | Description |
| :--- | :--- | :--- | :--- |
| `id` | `TEXT` | `PRIMARY KEY` | Report id (`rep_...`). |
| `session_id` | `TEXT` | `REFERENCES sessions(id) ON DELETE CASCADE` (nullable) | Session that owns the report (Code session or Force coordinator). |
| `run_id` | `TEXT` | `REFERENCES runs(id) ON DELETE SET NULL` (nullable) | Parent Code turn run. |
| `force_run_id` | `TEXT` | `REFERENCES force_runs(id) ON DELETE SET NULL` (nullable) | Force run for Force reports. |
| `workspace_id` | `TEXT` | `REFERENCES workspaces(id) ON DELETE SET NULL` (nullable) | Workspace whose diff snapshot binds staleness. |
| `kind` | `TEXT` | `NOT NULL DEFAULT 'code' CHECK (kind IN ('code','force'))` | Report source. |
| `status` | `TEXT` | `NOT NULL CHECK (status IN ('passed','failed','blocked','incomplete','cancelled'))` | Go-derived outcome. |
| `candidate_digest` | `TEXT` | `NOT NULL` | Exact candidate identity digest. |
| `selection_digest` | `TEXT` | `NOT NULL DEFAULT ''` | Force base commit + selected branch-tip digest. |
| `snapshot_id` | `TEXT` | `NOT NULL DEFAULT ''` | Workspace review snapshot binding for Code reports. |
| `force_worker_ids_json` | `TEXT` | `NOT NULL DEFAULT '[]'` | Selected Force private member ids. |
| `brief_version` | `INTEGER` | `NOT NULL DEFAULT 0` | Frozen Brief revision. |
| `objective_hash` | `TEXT` | `NOT NULL DEFAULT ''` | Frozen objective hash. |
| `criteria_digest` | `TEXT` | `NOT NULL DEFAULT ''` | Frozen criteria digest. |
| `payload_json` | `TEXT` | `NOT NULL` | Canonical shared report payload (redacted, bounded). |
| `review_status` | `TEXT` | `NOT NULL DEFAULT 'pending' CHECK (review_status IN ('pending','accepted','changes_requested'))` | Human review decision; never triggers Git or Force Apply. |
| `review_note` | `TEXT` | `NOT NULL DEFAULT ''` | Optional human note. |
| `reviewed_at` | `TEXT` | `NOT NULL DEFAULT ''` | Review timestamp (UTC). |
| `stale` | `INTEGER` | `NOT NULL DEFAULT 0 CHECK (stale IN (0,1))` | Candidate diff/selection changed after the verdict. |
| `stale_reason` | `TEXT` | `NOT NULL DEFAULT ''` | `diff_changed`, `selection_changed`, etc. |
| `created_at` / `updated_at` | `TEXT` | `NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))` | Timestamps (UTC). |

Indexes: `idx_reports_session_created (session_id, created_at DESC)`, `idx_reports_run_created (run_id, created_at DESC)`, `idx_reports_force_run_created (force_run_id, created_at DESC)`.

---

## 3. Relationships

* **`providers` → `sessions` (One-to-Many):** one provider configures many sessions; soft-deleting a provider clears active session references; physical delete sets `sessions.provider_id = NULL`.
* **`providers` → `runs` (One-to-Many):** each run records which provider powered it.
* **`workspaces` → `sessions` (One-to-Many):** one local folder has many Code/Force sessions; Chat Mode sessions have `workspace_id = NULL`.
* **`workspaces` → `pull_requests` (One-to-Many) and `sessions` → `pull_requests` (One-to-Many, optional):** a workspace ships many PRs, each optionally linked to the originating session.
* **`workspaces` → `attachments` (One-to-Many, optional):** Code Mode attachments carry `workspace_id`; Chat Mode attachments are `NULL` and owned through their session.
* **`sessions` → `messages` (One-to-Many):** ordered timeline per session.
* **`sessions` → `runs` (One-to-Many):** each streaming turn is a run.
* **`runs` → `tool_calls` (One-to-Many):** one run invokes 0..N tools.
* **`runs` → `messages` (One-to-Many, optional):** assistant messages produced by a run carry `run_id`.
* **`sessions` → `attachments` (One-to-Many):** every attachment belongs to exactly one session.
* **`sessions` → `approval_grants` (One-to-Many):** session-scoped remembered approvals.
* **`sessions` → `turn_snapshots` (One-to-Many):** pre-turn snapshots and additional checkpoints.
* **`workspaces` → `turn_snapshots` (One-to-Many):** snapshots are scoped to the workspace's git repo.
* **`workspaces` → `force_runs` (One-to-Many):** a workspace can run many Force runs.
* **`force_runs` → `force_members` (One-to-Many):** one run has exactly one Coordinator + N Workers (1–8).
* **`force_members` ↔ `sessions` (One-to-One):** each member has exactly one session (`force_members.session_id UNIQUE`); a session belongs to at most one member.
* **`force_runs` → `force_board` (One-to-Many):** append-only board entries per run.
* **`force_runs` → `force_tasks` (One-to-Many):** tasks per run; **`force_members` → `force_tasks` (One-to-Many, optional):** a worker claims many tasks (`claimed_by_member_id`).
* **`force_runs` → `runs` (One-to-Many, optional):** every worker/coordinator turn is a run with `force_run_id` set.
* **Many-to-many:** none required in MVP. The closest is *member mentions on the board* (`force_board.mentions_json`), which is a denormalized many-to-many between `force_members` and `force_board` entries — kept as a JSON array because it is written once, read for display, and never joined on. `force_members ↔ force_tasks` (a worker claims many tasks, a task has one claimer) is one-to-many.

### Deletion & lifecycle summary

| Action | Effect |
| :--- | :--- |
| Soft-delete workspace | `workspaces.deleted_at = now`; its active sessions marked deleted in the same transaction. Files on disk untouched. |
| Soft-delete session | `sessions.deleted_at = now`; attachments hidden; files swept by purge job. |
| Soft-delete provider | `providers.deleted_at = now`; active sessions' `provider_id` cleared. |
| Soft-delete Force run | `force_runs.deleted_at = now`; worker worktrees cleaned up; branches kept until purge. |
| Physical delete workspace | cascades to sessions → messages/runs/tool_calls/attachments/turn_snapshots/approval_grants and pull_requests; `force_runs` cascade → members/board/tasks. |
| Physical delete session | cascades messages/runs/tool_calls/attachments/turn_snapshots/approval_grants; `pull_requests.session_id` and `force_members.session_id` are handled by `SET NULL`/cascade as declared. |
| Delete attachment | row cascade + files under `${VIBE_DATA_DIR}/attachments/<session_id>/<attachment_id>/` removed. |
| Interrupted processing | On boot/sweep, `attachments` rows stuck in `processing` past timeout → `failed`, partial files removed. |
| Abandoned uploads | `ready` attachments never referenced by a persisted message are deleted after 24 h. |
| Checkpoint retention | Deleting rows does not delete local checkpoint refs. Automatic ref cleanup is not implemented. |

---

## 4. ER Diagram (Mermaid)

```mermaid
erDiagram
    providers |o--o{ sessions : "configures"
    providers |o--o{ runs : "powers"
    workspaces ||--o{ sessions : "contains"
    workspaces ||--o{ pull_requests : "ships"
    workspaces ||--o{ attachments : "scopes"
    workspaces ||--o{ turn_snapshots : "owns"
    workspaces ||--o{ force_runs : "runs"
    sessions ||--o{ messages : "has"
    sessions ||--o{ runs : "executes"
    sessions ||--o{ attachments : "owns"
    sessions ||--o{ approval_grants : "remembers"
    sessions ||--o{ turn_snapshots : "snapshots"
    sessions |o--o{ pull_requests : "originates"
    runs ||--o{ tool_calls : "invokes"
    runs |o--o{ messages : "produces"
    force_runs ||--o{ force_members : "has"
    force_runs ||--o{ force_board : "logs"
    force_runs ||--o{ force_tasks : "plans"
    force_runs |o--o{ runs : "aggregates"
    force_runs |o--o{ sessions : "spawns"
    force_members ||--|| sessions : "owns"
    force_members |o--o{ force_tasks : "claims"

    providers {
        TEXT id PK
        TEXT name UK
        TEXT slug UK
        TEXT base_url
        TEXT api_key_encrypted
        TEXT default_model
        INTEGER supports_vision
        INTEGER is_default
        TEXT created_at
        TEXT updated_at
        TEXT deleted_at
    }

    workspaces {
        TEXT id PK
        TEXT name
        TEXT slug
        TEXT local_path
        TEXT default_branch
        TEXT remote_url
        INTEGER is_git_repo
        TEXT github_pat_encrypted
        TEXT default_permission_mode
        INTEGER has_plan_md
        INTEGER preview_enabled
        TEXT created_at
        TEXT updated_at
        TEXT deleted_at
    }

    sessions {
        TEXT id PK
        TEXT workspace_id FK
        TEXT kind
        TEXT force_run_id FK
        TEXT force_role
        TEXT branch_name
        TEXT worktree_path
        TEXT provider_id FK
        TEXT title
        TEXT model_id
        TEXT mode
        TEXT reasoning_effort
        TEXT permission_mode
        INTEGER total_tokens
        REAL total_cost_usd
        TEXT last_activity_at
        TEXT created_at
        TEXT updated_at
        TEXT deleted_at
    }

    messages {
        TEXT id PK
        TEXT session_id FK
        TEXT run_id FK
        TEXT role
        TEXT content
        TEXT parts_json
        TEXT created_at
        TEXT updated_at
    }

    runs {
        TEXT id PK
        TEXT session_id FK
        TEXT force_run_id FK
        TEXT provider_id FK
        TEXT model_id
        TEXT status
        INTEGER input_tokens
        INTEGER output_tokens
        INTEGER cache_read_tokens
        INTEGER context_tokens
        INTEGER context_limit
        REAL tokens_per_sec
        REAL cost_usd
        INTEGER duration_ms
        TEXT error_code
        TEXT created_at
        TEXT updated_at
    }

    tool_calls {
        TEXT id PK
        TEXT run_id FK
        TEXT tool_name
        TEXT args_json
        TEXT status
        TEXT approval_status
        TEXT sandbox_layer
        INTEGER exit_code
        TEXT output_preview
        INTEGER duration_ms
        TEXT created_at
        TEXT updated_at
    }

    approval_grants {
        TEXT id PK
        TEXT session_id FK
        TEXT tool_name
        TEXT resource_pattern
        TEXT effect
        TEXT created_at
        TEXT updated_at
    }

    pull_requests {
        TEXT id PK
        TEXT workspace_id FK
        TEXT session_id FK
        TEXT branch_name
        TEXT commit_sha
        INTEGER pr_number
        TEXT pr_url
        TEXT snapshot_id
        TEXT title
        TEXT status
        TEXT created_at
        TEXT updated_at
    }

    attachments {
        TEXT id PK
        TEXT session_id FK
        TEXT workspace_id FK
        TEXT original_name
        TEXT media_type
        INTEGER size_bytes
        TEXT kind
        TEXT storage_key
        TEXT derived_json
        TEXT status
        TEXT created_at
        TEXT updated_at
    }

    turn_snapshots {
        TEXT id PK
        TEXT workspace_id FK
        TEXT session_id FK
        TEXT run_id FK
        TEXT label
        TEXT kind
        TEXT scope
        TEXT snapshot_ref
        TEXT base_head
        TEXT reverted_at
        TEXT created_at
        TEXT updated_at
    }

    force_runs {
        TEXT id PK
        TEXT workspace_id FK
        TEXT coordinator_session_id FK
        TEXT title
        TEXT goal
        TEXT status
        INTEGER worker_count
        INTEGER max_turns_per_worker
        INTEGER wall_clock_seconds
        INTEGER token_ceiling "0 = unlimited (app does not token-limit runs)"
        INTEGER tokens_used
        REAL cost_usd
        TEXT error_code
        TEXT started_at
        TEXT finished_at
        TEXT created_at
        TEXT updated_at
        TEXT deleted_at
    }

    force_members {
        TEXT id PK
        TEXT force_run_id FK
        TEXT session_id FK
        TEXT name
        TEXT role
        TEXT status
        TEXT branch_name
        TEXT worktree_path
        INTEGER tokens_used
        REAL cost_usd
        INTEGER turns_used
        TEXT error_code
        TEXT finished_at
        TEXT created_at
        TEXT updated_at
    }

    force_board {
        TEXT id PK
        TEXT force_run_id FK
        INTEGER seq
        TEXT agent
        TEXT channel
        TEXT mentions_json
        TEXT text
        TEXT created_at
        TEXT updated_at
    }

    force_tasks {
        TEXT id PK
        TEXT force_run_id FK
        TEXT title
        TEXT description
        TEXT status
        TEXT claimed_by_member_id FK
        TEXT result_summary
        TEXT created_at
        TEXT updated_at
    }

    app_settings {
        TEXT key PK
        TEXT value_json
        TEXT created_at
        TEXT updated_at
    }
```

---

## 5. Indexes

```sql
-- At most one active default provider (partial unique index)
CREATE UNIQUE INDEX IF NOT EXISTS idx_providers_single_default
  ON providers(is_default) WHERE is_default = 1 AND deleted_at IS NULL;

-- Active providers list
CREATE INDEX IF NOT EXISTS idx_providers_active
  ON providers(deleted_at, name);

-- Active (non-deleted) workspaces for Top Workspace Bar & Left Sidebar
CREATE INDEX IF NOT EXISTS idx_workspaces_active
  ON workspaces(deleted_at, updated_at DESC);

-- Active-row uniqueness only: soft-deleted history never blocks reopening a folder
CREATE UNIQUE INDEX IF NOT EXISTS idx_workspaces_active_slug
  ON workspaces(slug) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_workspaces_active_path
  ON workspaces(local_path) WHERE deleted_at IS NULL;

-- Active sessions per workspace sorted by recent activity (Left Sidebar accordion)
CREATE INDEX IF NOT EXISTS idx_sessions_workspace_active
  ON sessions(workspace_id, deleted_at, last_activity_at DESC);

-- Chat Mode session list sorted by recent activity
CREATE INDEX IF NOT EXISTS idx_sessions_kind_activity
  ON sessions(kind, last_activity_at DESC);

-- Force sessions per run
CREATE INDEX IF NOT EXISTS idx_sessions_force_run
  ON sessions(force_run_id) WHERE force_run_id IS NOT NULL;

-- Fast session title search in Left Sidebar
CREATE INDEX IF NOT EXISTS idx_sessions_title
  ON sessions(title) WHERE deleted_at IS NULL;

-- Chronological message replay for the Agent Execution Canvas
CREATE INDEX IF NOT EXISTS idx_messages_session_created
  ON messages(session_id, created_at ASC);

-- Messages produced by a run
CREATE INDEX IF NOT EXISTS idx_messages_run
  ON messages(run_id) WHERE run_id IS NOT NULL;

-- inspector Context panel: recent runs per session
CREATE INDEX IF NOT EXISTS idx_runs_session_created
  ON runs(session_id, created_at DESC);

-- Per-Force-run token aggregation and run history
CREATE INDEX IF NOT EXISTS idx_runs_force_run
  ON runs(force_run_id) WHERE force_run_id IS NOT NULL;

-- Tool call audit timeline per run
CREATE INDEX IF NOT EXISTS idx_tool_calls_run_created
  ON tool_calls(run_id, created_at ASC);

-- Pending approvals lookup
CREATE INDEX IF NOT EXISTS idx_tool_calls_approval_pending
  ON tool_calls(approval_status) WHERE approval_status = 'pending';

-- Session-scoped approval grants
CREATE UNIQUE INDEX IF NOT EXISTS idx_approval_grants_unique
  ON approval_grants(session_id, tool_name, resource_pattern);

-- PR history per workspace
CREATE INDEX IF NOT EXISTS idx_pull_requests_workspace
  ON pull_requests(workspace_id, created_at DESC);

-- PR history per session
CREATE INDEX IF NOT EXISTS idx_pull_requests_session
  ON pull_requests(session_id, created_at DESC) WHERE session_id IS NOT NULL;

-- Session attachment list, newest first
CREATE INDEX IF NOT EXISTS idx_attachments_session_created
  ON attachments(session_id, created_at);

-- Boot recovery of interrupted processing rows + abandoned-upload sweep
CREATE INDEX IF NOT EXISTS idx_attachments_status_updated
  ON attachments(status, updated_at);

-- Turn snapshots per session (newest first) and per run
CREATE INDEX IF NOT EXISTS idx_turn_snapshots_session_created
  ON turn_snapshots(session_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_turn_snapshots_run
  ON turn_snapshots(run_id) WHERE run_id IS NOT NULL;

-- Force run history per workspace (newest first)
CREATE INDEX IF NOT EXISTS idx_force_runs_workspace_created
  ON force_runs(workspace_id, created_at DESC) WHERE deleted_at IS NULL;

-- Force members per run (roster)
CREATE INDEX IF NOT EXISTS idx_force_members_run
  ON force_members(force_run_id, name);

-- Force board feed per run (ordered)
CREATE UNIQUE INDEX IF NOT EXISTS idx_force_board_run_seq
  ON force_board(force_run_id, seq);
CREATE INDEX IF NOT EXISTS idx_force_board_run_channel
  ON force_board(force_run_id, channel, seq);

-- Force tasks per run
CREATE INDEX IF NOT EXISTS idx_force_tasks_run_status
  ON force_tasks(force_run_id, status);
CREATE INDEX IF NOT EXISTS idx_force_tasks_claimed_by
  ON force_tasks(claimed_by_member_id) WHERE claimed_by_member_id IS NOT NULL;
```

### Common queries these indexes serve

| Query | Index used |
| :--- | :--- |
| Sidebar: sessions for a workspace by recent activity | `idx_sessions_workspace_active` |
| Sidebar: Chat Mode sessions by recent activity | `idx_sessions_kind_activity` |
| Sidebar: session title search | `idx_sessions_title` |
| Sidebar: message full-text search | `messages_fts` (FTS5) |
| Canvas replay: messages of a session in order | `idx_messages_session_created` |
| inspector Context panel: recent runs | `idx_runs_session_created` |
| Tool audit timeline for a run | `idx_tool_calls_run_created` |
| Pending approval lookup on stream resume | `idx_tool_calls_approval_pending` |
| PR history for a workspace | `idx_pull_requests_workspace` |
| Force panel roster / board / tasks | `idx_force_members_run`, `idx_force_board_run_channel`, `idx_force_tasks_run_status` |
| Force run history | `idx_force_runs_workspace_created` |
| Open-folder duplicate check | `idx_workspaces_active_path` (partial unique) |

---

## 6. Access Rules & Security (SQLite)

SQLite has **no native Row-Level Security (RLS)** like PostgreSQL. Security is enforced strictly at the application and OS layers:

1. **Loopback + token gate:** every `/api/v1/*` route (except `GET /api/v1/health`) passes through the Go middleware in `apps/server-go/internal/httpapi/middleware.go`: loopback peer check (`127.0.0.1`/`::1`), exact `Host` header check, and timing-safe `Bearer` token comparison against the per-launch token. No query executes before the gate passes.
2. **OS user is the boundary:** the app runs as the desktop user; there is no login screen. File permissions on the data directory are the OS-level protection.
3. **Column-level secret encryption:** `providers.api_key_encrypted` and `workspaces.github_pat_encrypted` are AES-256-GCM encrypted with the keyring-backed master key before `INSERT`/`UPDATE` and are **never** returned in API responses (only booleans like `has_api_key: true`).
4. **Parameterized queries only:** every query uses `database/sql` prepared statements with `?` bindings — no string-built SQL (no SQL injection).
5. **Filesystem isolation:** the SQLite database and its WAL/SHM files live under `${VIBE_DATA_DIR}`, which is outside every workspace and blocked by the path-jail, the command denylist and the kernel sandbox layers. Tools can never read or write the DB or attachments.
6. **Logical scoping (application-level "row security"):**
   * Every session-scoped route resolves the owning session/workspace first and rejects cross-session IDs (e.g., an attachment referenced from another session).
   * Soft-deleted rows (`deleted_at IS NOT NULL`) are excluded from every read path and rejected for new runs.
   * `approval_grants` only persist `allow`; deny decisions are never remembered.
   * `tool_calls` are immutable audit records once finished (no update of `args_json`, `status`, `output_preview` after completion).
7. **WAL & backup:** `*.db-wal` / `*.db-shm` carry the same sensitivity as the DB file; backup/export copies must include them or use `VACUUM INTO`.

---

## 7. Migration Order & Sample Seed Data

### Migration order (`apps/server-go/internal/db/migrations.go`)

Migrations run synchronously and idempotently on Go sidecar boot, respecting foreign-key dependencies. Each pending migration runs in its own transaction and records its ID; re-running skips applied IDs. Migrations marked `Rebuild: true` follow SQLite's table-rebuild pattern to change a CHECK constraint or add a column-level FK: `PRAGMA foreign_keys=OFF` on a dedicated connection **outside** the transaction → create `*_new` → copy rows → drop old → rename → recreate indexes → `PRAGMA foreign_key_check` → commit → `PRAGMA foreign_keys=ON` in `defer` (even on failure). The plan's earlier numbering (force at 010, FTS at 013) predates the order the slices actually landed in; the IDs below are the ones in code.

| # | Migration | Contents |
| :--- | :--- | :--- |
| 001 | `create_providers` | `providers` table + single-default and active indexes |
| 002 | `create_workspaces` | `workspaces` table + partial unique active indexes |
| 003 | `create_sessions` | `sessions` table (nullable `workspace_id`, `kind IN ('code','chat','force')`, `mode` incl. `force`) |
| 004 | `create_messages` | `messages` table + `idx_messages_session_created` |
| 005 | `seed_builtin_providers` | Built-in provider presets (`INSERT OR IGNORE`) — see below |
| 006 | `create_runs` | `runs` table + `idx_runs_session_created` |
| 007 | `create_tool_calls` | `tool_calls` table (12-tool CHECK incl. the 5 Force tools, `approval_status`, `sandbox_layer`) |
| 008 | `add_messages_run_id` | `messages.run_id` FK + `idx_messages_run` |
| 009 | `create_approval_grants` | `approval_grants` table + unique index |
| 010 | `create_app_settings` | `app_settings` table |
| 011 | `create_turn_snapshots` | `turn_snapshots` table + indexes |
| 012 | `create_pull_requests` | `pull_requests` table + indexes |
| 013 | `create_attachments` | `attachments` table + 2 indexes |
| 014 | `add_session_continuation` | `sessions.parent_session_id`, `sessions.compacted_at`, `idx_sessions_parent` (`/compact` continuations) |
| 015 | `create_messages_fts` | §2.17 `messages_fts` FTS5 virtual table, the three `messages` sync triggers (`trg_messages_fts_ai`/`_ad`/`_au`) and the `rebuild` backfill |
| 016 | `create_force_tables` (P5.1) | `force_runs`, `force_members`, `force_board`, `force_tasks` + their indexes (`idx_force_*`); then table rebuilds (`Rebuild: true`): `sessions` gains `force_run_id`/`force_role`/`branch_name`/`worktree_path` and the `CHECK (kind <> 'force' OR (workspace_id IS NOT NULL AND force_run_id IS NOT NULL))`; `runs` gains `force_run_id` + `idx_runs_force_run`. The Force tool names, `approval_status` and `sandbox_layer` already shipped in 007, so `tool_calls` is not rebuilt |
| 017 | `force_ranks_and_verifier` (P5.10) | Force ranks + captain verifier: `force_runs.verdict` (`pass`/`fail`, `NULL` until reported); table rebuilds (`Rebuild: true`) of `force_members` (roles `major`/`captain`/`private`, `CHECK (role <> 'private' OR (branch_name IS NOT NULL AND worktree_path IS NOT NULL))`, rows migrated `coordinator`→`major`, `worker-N`→`private-N`), `sessions` (`force_role` CHECK widened to the new ranks; titles `Coordinator`→`Major`, `worker-N`→`private-N`; session indexes recreated) and `tool_calls` (accepts the captain's `branch_diff` and `verify_report` tools); `force_board` agent/mentions rewritten to the new handles for existing runs |
| 018 | `approval_grants_hooks_tool` | Rebuild approval grants to allow the hooks tool. |
| 019 | `force_runs_unlimited_tokens` | Rebuild Force runs and set token ceilings to zero for unlimited usage. |
| 020 | `provider_protocol_and_cache_creation` | Add provider protocol and cache creation tokens. |
| 021 | `vibe_session_kind` | Rebuild sessions for the Vibe kind and plan approval timestamp (§2.3). |
| 022 | `create_plans` (VB-2) | `plans` table (§2.16: session_id/version/status/plan_json/done_steps) + `idx_plans_session` |
| 023 | `create_questions` | vibe.md VB-11 — `questions` table + `(session_id, status)` index |
| 024 | `add_snapshot_labels` | vibe.md VB-6 — `turn_snapshots.label` + `turn_snapshots.kind` (`auto`/`manual`/`plan_step`) |
| 025 | `add_workspace_preview_enabled` | vibe.md VB-3 — `workspaces.preview_enabled` (default `0`; set once by the Preview panel's Enable) |
| 026 | `add_session_model_roles` | Phase 9 MR-1 — nullable `sessions.model_roles_json` (role → provider/model IDs only; `NULL` = roles off, legacy sessions preserved) |
| 027 | `add_model_calls` | Phase 9 MR-6 — `model_calls` table + indexes (§2.5.1), backfilling legacy `runs` rows as `mc_legacy_<run_id>` executor calls |
| 028 | `add_run_corrections` | Phase 9 MR-14 — correction budget/state columns on `runs` (`correction_limit`, `corrections_used`, `corrections_remaining`, `correction_in_flight`, last digest/signature, verdict, stop reason, updated-at); legacy rows default to 0 remaining |
| 029 | `add_reports` | Phase 9 MR-16 — `reports` table + session/run/Force indexes (§2.18) for persisted final reports, review state and stale-candidate revalidation |

Every migration records its ID in `schema_migrations (id TEXT PRIMARY KEY, applied_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')))` so re-runs skip applied IDs while still being safe to execute idempotently.

### Sample seed data (first boot)

Provider seeds are inserted idempotently so **Climin AI Gateway (the default provider)**, **Fireworks Nexus** and **Custom OpenAI API** are available immediately. API keys are added later via Settings → Providers (encrypted with the keyring master key); Climin keys use the `clm_live_…` format.

```sql
-- 1. Built-in providers (migration 015, INSERT OR IGNORE)
--    Climin AI Gateway is the default provider (is_default = 1).
INSERT OR IGNORE INTO providers (id, name, slug, base_url, default_model, supports_vision, is_default)
VALUES
  ('prov_climin', 'Climin AI Gateway', 'climin', 'https://api.climin.ai/v1', 'climin/code-fast', 0, 1),
  ('prov_fireworks', 'Fireworks Nexus', 'fireworks', 'https://api.fireworks.ai/inference/v1', 'auto', 1, 0),
  ('prov_custom', 'Custom OpenAI API', 'custom', 'https://api.openai.com/v1', 'gpt-4o', 0, 0);

-- 2. Default app settings (applied on boot by internal/services/settings.go, not a migration)
INSERT OR IGNORE INTO app_settings (key, value_json) VALUES
  ('shell_enabled', 'false'),
  ('shell_timeout_seconds', '60'),
  ('sandbox_mode', '"auto"'),
  ('force_max_workers', '8'),
  ('force_default_workers', '3'),
  ('force_wall_clock_seconds', '1800'),
  ('default_provider_id', '"prov_climin"'),
  ('auto_compact_enabled', 'false'),
  ('auto_compact_ratio', '0.85');
```

Climin AI Gateway routing profiles (the model IDs accepted as `default_model` / `model_id`): `climin/code-fast` (default), `climin/code-balanced`, `climin/code-reasoning` — the live `GET https://api.climin.ai/v1/models` call is the source of truth for which profiles a caller's key and plan allow.

Optional development seed (only when a demo checkout exists — never created automatically for users; local folders are opened by the user):

```sql
-- 3. Optional dev workspace (open a local folder)
INSERT OR IGNORE INTO workspaces (id, name, slug, local_path, default_branch, is_git_repo, default_permission_mode, has_plan_md)
VALUES
  ('ws_mothership_vibe', 'mothership-vibe', 'mothership-vibe', '/home/zvirox/Projects/Mother Ship/Mothership Vibe', 'main', 1, 'folder_jail', 1);

-- 4. Optional dev session
INSERT OR IGNORE INTO sessions (id, workspace_id, provider_id, title, model_id, mode, reasoning_effort, permission_mode)
VALUES
  ('sess_dev_01', 'ws_mothership_vibe', 'prov_fireworks', 'scaffold-check', 'auto', 'build', 'max', 'folder_jail');

-- 5. Optional dev Force run sample (status completed, read-only in UI)
INSERT OR IGNORE INTO force_runs (id, workspace_id, coordinator_session_id, title, goal, status, worker_count, started_at, finished_at)
VALUES
  ('fr_dev_01', 'ws_mothership_vibe', NULL, 'Docs polish', 'Tighten README and PRD typos across packages', 'completed', 2,
   '2026-12-19T10:00:00.000Z', '2026-12-19T10:04:12.000Z');
```

> All timestamps in seeds use the same ISO-8601 UTC format as the defaults. `supports_vision = 1` for Fireworks `auto` (Nexus Auto) is the only built-in vision opt-in; every other catalog entry and unknown/custom model defaults to vision disabled until configured or verified.

---

## 8. Cockpit and Vibe schema

### 8.1 Usage

See §2.5 and §2.15. Clearing usage sets `usage_cleared_at` in app settings. It preserves run rows, messages and tool history. No retention-period migration has shipped.

### 8.2 Session profiles

Migration 021 is documented in §2.3. Go applies the matching profile.

### 8.3 Plans

Migration 022 is documented in §2.16. See [API §6.20](API.md) for proposals, edits, approval and progress. Section 8.5 documents migration 024.

### 8.4 `questions` (vibe.md VB-11)

| Column | Type | Constraints / Default | Description |
| :--- | :--- | :--- | :--- |
| `id` | `TEXT` | `PRIMARY KEY` | Question request ID (`q_…`). |
| `session_id` | `TEXT` | `NOT NULL REFERENCES sessions(id) ON DELETE CASCADE` | Session that asked. |
| `run_id` | `TEXT` | `REFERENCES runs(id) ON DELETE SET NULL` | Run paused while waiting (`runs.status` gains `waiting_user` via a rebuild, or the waiting state is derived from the pending row — decide in VB-11). |
| `tool_call_id` | `TEXT` | `NOT NULL` | The `ask_user` tool call id. |
| `payload` | `TEXT` | `NOT NULL` | Validated questions JSON (1–4 questions, 2–4 options each). |
| `status` | `TEXT` | `NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','answered','skipped','expired'))` | Lifecycle state. |
| `answer` | `TEXT` | `DEFAULT NULL` | Answers JSON `{ answers: [{ id, selected[], other, delegated }], skipped }`. |
| `created_at` / `answered_at` | `TEXT` | `created_at` NOT NULL default now; `answered_at` nullable | Timestamps (UTC). |

Index: `idx_questions_session_status ON questions(session_id, status)`.

### 8.5 `turn_snapshots` labels (vibe.md VB-6)

Migration `024_add_snapshot_labels` extends §2.10 and adds `idx_snapshot_timeline(workspace_id, created_at DESC)`. Existing snapshots default to automatic turn records. New workspace checkpoints are retained under local `refs/mothership/checkpoints/<commit>` so Git garbage collection preserves the working tree and index. These refs do not move HEAD. Mirror pushes can include them. Snapshot data can include untracked non-ignored files. Keep sensitive files ignored. Restoring keeps newer rows and records another checkpoint for undo. VB-4 reuses `turn_snapshots` with `kind = 'plan_step'`: completing a `/next` slice with a resolvable `run_id` saves `After <slice title>` after the checkbox flip. Workspace `PLAN.md` counts (`plan_completed_count` / `plan_remaining_count` / `plan_total_count`) are derived from the file on read, not stored in SQLite.

### 8.6 Workspace preview enable (vibe.md VB-3)

Migration `025_add_workspace_preview_enabled` adds `workspaces.preview_enabled` (`INTEGER NOT NULL DEFAULT 0 CHECK (preview_enabled IN (0,1))`). It is the guided one-time per-workspace opt-in; `PATCH /workspaces/{id} {"preview_enabled": true}` sets it, and `GET /workspaces` exposes it on the workspace object. Preview processes, ports and the last 200 log lines are runtime state in Go (`services.PreviewService`) — not persisted in SQLite — and stop on Stop, sidecar shutdown or workspace deletion. See [API §5.14](API.md).

### 8.7 Settings keys

| Key (`app_settings`) | Default | Spec |
| :--- | :--- | :--- |
| `ask_level` | `balanced` for Code mode; Vibe fixed `ask_a_lot` | vibe.md VB-11 |
| `question_max_per_run` | `5` (1–20) | vibe.md VB-11 |
| `session_token_budget` | `0` (off; 0–100,000,000) | vibe.md VB-8 — warning at 80%, hard stop at 100% |
| `model_roles_default` | `null` (roles off) | Phase 9 MR-1 — isolated `model_roles` JSON applied to new Code sessions when `model_roles` is omitted; only provider/model IDs stored |

VB-8 reuses `turn_snapshots` with `kind = 'auto'`: a run that stops at the token budget or the 20-step limit saves `Stopped at token budget` / `Stopped after N steps` before finishing. The notice markers (`data-budget`, `data-continue`) are persisted on assistant messages; no schema migration is required.

"Open Cockpit on launch" is a UI preference in `localStorage` (`mothership.preferences`), not an `app_settings` row.

## 9. Phase 9 storage

MR-1 (built) adds migration `026_add_session_model_roles`: nullable `sessions.model_roles_json` and the `app_settings.model_roles_default` key. Executor IDs stay in the existing `sessions.provider_id`/`model_id` fields; when an explicit `executor` role is present it is kept synchronized with them. Only provider/model IDs are stored. `NULL` keeps roles off and preserves legacy sessions; stored roles disallowed by the current profile are ignored on read.

MR-6 links a call to its logical role, parent turn, attempt and fallback origin. Count chargeable calls once even if the parent summarizes them. Use the existing usage-clear marker. Keep redacted Brief revisions, candidate digests, evidence references and human review records separate from usage aggregates. MR-14 persists the remaining correction budget and atomically reserves each round. Reuse existing Force member and task IDs. MR-15 needs no second memory table: it returns an in-memory lesson proposal only and adds no migration; MA-2 and MA-3 own durable lessons.


### Migration `023_create_questions` (VB-11)

- Adds `questions` table (`id`, `session_id`, `run_id`, `tool_call_id`, `payload`, `status` CHECK `pending|answered|skipped|expired`, `answer`, `created_at`, `answered_at`) with index `idx_questions_session_status(session_id, status)`.
- Adds `questions_fts` FTS5 virtual table (`content`, `question_id`, `session_id`, `created_at`, `unicode61`) so session and global search return Q&A hits.
- Rebuilds `tool_calls` to allow `tool_name = 'ask_user'` and `runs` to allow `status = 'waiting_user'`.
- App settings keys: `ask_level` (`ask_a_lot` | `balanced` | `autonomous`, default `balanced`; Vibe mode fixed at `ask_a_lot`) and `question_max_per_run` (`1`–`20`, default `5`).
