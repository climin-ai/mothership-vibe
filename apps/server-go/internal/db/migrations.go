package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// Migration is one numbered, idempotent schema change. SQL may contain several
// statements; each statement should itself be safe to re-run
// (CREATE TABLE IF NOT EXISTS, CREATE INDEX IF NOT EXISTS, ...).
type Migration struct {
	ID  string
	SQL string
	// Rebuild marks migrations that rebuild tables (SQLite's only way to change
	// a CHECK constraint or add a foreign key to an existing table). They run
	// on a dedicated connection with PRAGMA foreign_keys=OFF and run PRAGMA
	// foreign_key_check before committing (docs/DATABASE.md §7).
	Rebuild bool
}

// Migrations is the ordered list applied on boot. Schema migrations from
// docs/DATABASE.md §7 are added here in later tasks (runs/tool_calls in P1.8,
// attachments in P3.6, force tables in P5.1, ...).
// Keep IDs zero-padded and strictly increasing: 001_..., 002_..., ...
var Migrations = []Migration{
	{
		ID: "001_create_providers",
		SQL: `
CREATE TABLE IF NOT EXISTS providers (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL UNIQUE,
  slug TEXT NOT NULL UNIQUE,
  base_url TEXT NOT NULL,
  api_key_encrypted TEXT DEFAULT NULL,
  default_model TEXT NOT NULL,
  supports_vision INTEGER NOT NULL DEFAULT 0 CHECK (supports_vision IN (0, 1)),
  is_default INTEGER NOT NULL DEFAULT 0 CHECK (is_default IN (0, 1)),
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  deleted_at TEXT DEFAULT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_providers_single_default
  ON providers(is_default) WHERE is_default = 1 AND deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_providers_active ON providers(deleted_at, name);`,
	},
	{
		ID: "002_create_workspaces",
		SQL: `
CREATE TABLE IF NOT EXISTS workspaces (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  slug TEXT NOT NULL,
  local_path TEXT NOT NULL,
  default_branch TEXT NOT NULL DEFAULT 'main',
  remote_url TEXT DEFAULT NULL,
  is_git_repo INTEGER NOT NULL DEFAULT 0 CHECK (is_git_repo IN (0, 1)),
  github_pat_encrypted TEXT DEFAULT NULL,
  default_permission_mode TEXT NOT NULL DEFAULT 'folder_jail'
    CHECK (default_permission_mode IN ('folder_jail', 'read_only', 'extended_path', 'full_disk')),
  has_plan_md INTEGER NOT NULL DEFAULT 0 CHECK (has_plan_md IN (0, 1)),
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  deleted_at TEXT DEFAULT NULL
);
CREATE INDEX IF NOT EXISTS idx_workspaces_active ON workspaces(deleted_at, updated_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS idx_workspaces_active_slug
  ON workspaces(slug) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_workspaces_active_path
  ON workspaces(local_path) WHERE deleted_at IS NULL;`,
	},
	{
		ID: "003_create_sessions",
		SQL: `
CREATE TABLE IF NOT EXISTS sessions (
  id TEXT PRIMARY KEY,
  workspace_id TEXT REFERENCES workspaces(id) ON DELETE CASCADE,
  kind TEXT NOT NULL DEFAULT 'code' CHECK (kind IN ('code', 'chat', 'force')),
  provider_id TEXT REFERENCES providers(id) ON DELETE SET NULL,
  title TEXT NOT NULL DEFAULT 'New session',
  model_id TEXT NOT NULL,
  mode TEXT NOT NULL DEFAULT 'build' CHECK (mode IN ('build', 'plan', 'next', 'ask', 'chat', 'force')),
  reasoning_effort TEXT NOT NULL DEFAULT 'max'
    CHECK (reasoning_effort IN ('default', 'minimal', 'low', 'medium', 'high', 'max')),
  permission_mode TEXT NOT NULL DEFAULT 'folder_jail'
    CHECK (permission_mode IN ('folder_jail', 'read_only', 'extended_path', 'full_disk')),
  total_tokens INTEGER NOT NULL DEFAULT 0 CHECK (total_tokens >= 0),
  total_cost_usd REAL NOT NULL DEFAULT 0.0 CHECK (total_cost_usd >= 0.0),
  last_activity_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  deleted_at TEXT DEFAULT NULL,
  CHECK (kind <> 'force' OR workspace_id IS NOT NULL)
);
CREATE INDEX IF NOT EXISTS idx_sessions_workspace_active
  ON sessions(workspace_id, deleted_at, last_activity_at DESC);
CREATE INDEX IF NOT EXISTS idx_sessions_kind_activity ON sessions(kind, last_activity_at DESC);
CREATE INDEX IF NOT EXISTS idx_sessions_title ON sessions(title) WHERE deleted_at IS NULL;`,
	},
	{
		ID: "004_create_messages",
		SQL: `
CREATE TABLE IF NOT EXISTS messages (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  role TEXT NOT NULL CHECK (role IN ('system', 'user', 'assistant')),
  content TEXT NOT NULL,
  parts_json TEXT DEFAULT NULL,
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_messages_session_created ON messages(session_id, created_at ASC);`,
	},
	{
		ID: "005_seed_builtin_providers",
		SQL: `
-- Climin AI Gateway is the default provider (is_default = 1).
INSERT OR IGNORE INTO providers (id, name, slug, base_url, default_model, supports_vision, is_default)
VALUES
  ('prov_climin', 'Climin AI Gateway', 'climin', 'https://api.climin.ai/v1', 'climin/code-fast', 0, 1),
  ('prov_fireworks', 'Fireworks Nexus', 'fireworks', 'https://api.fireworks.ai/inference/v1', 'auto', 1, 0),
  ('prov_custom', 'Custom OpenAI API', 'custom', 'https://api.openai.com/v1', 'gpt-4o', 0, 0);`,
	},
	{
		ID: "006_create_runs",
		SQL: `
CREATE TABLE IF NOT EXISTS runs (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  provider_id TEXT REFERENCES providers(id) ON DELETE SET NULL,
  model_id TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'completed', 'aborted', 'failed')),
  input_tokens INTEGER NOT NULL DEFAULT 0 CHECK (input_tokens >= 0),
  output_tokens INTEGER NOT NULL DEFAULT 0 CHECK (output_tokens >= 0),
  cache_read_tokens INTEGER NOT NULL DEFAULT 0 CHECK (cache_read_tokens >= 0),
  context_tokens INTEGER DEFAULT NULL CHECK (context_tokens >= 0),
  context_limit INTEGER DEFAULT NULL CHECK (context_limit > 0),
  tokens_per_sec REAL NOT NULL DEFAULT 0.0 CHECK (tokens_per_sec >= 0.0),
  cost_usd REAL NOT NULL DEFAULT 0.0 CHECK (cost_usd >= 0.0),
  duration_ms INTEGER NOT NULL DEFAULT 0 CHECK (duration_ms >= 0),
  error_code TEXT DEFAULT NULL,
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_runs_session_created ON runs(session_id, created_at DESC);`,
	},
	{
		ID: "007_create_tool_calls",
		SQL: `
CREATE TABLE IF NOT EXISTS tool_calls (
  id TEXT PRIMARY KEY,
  run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
  tool_name TEXT NOT NULL CHECK (tool_name IN (
    'list_files','read_file','write_file','search_code','run_command','git_diff','web_fetch',
    'board_post','board_read','force_wait','task_claim','task_complete')),
  args_json TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'success', 'error', 'blocked')),
  approval_status TEXT NOT NULL DEFAULT 'not_required'
    CHECK (approval_status IN ('not_required', 'pending', 'approved', 'denied')),
  sandbox_layer TEXT DEFAULT NULL
    CHECK (sandbox_layer IS NULL OR sandbox_layer IN ('none','bwrap','landlock','seccomp',
      'bwrap+landlock','bwrap+seccomp','bwrap+landlock+seccomp')),
  exit_code INTEGER DEFAULT NULL,
  output_preview TEXT DEFAULT NULL,
  duration_ms INTEGER NOT NULL DEFAULT 0 CHECK (duration_ms >= 0),
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_tool_calls_run_created ON tool_calls(run_id, created_at ASC);`,
	},
	{
		ID: "008_add_messages_run_id",
		SQL: `
ALTER TABLE messages ADD COLUMN run_id TEXT REFERENCES runs(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS idx_messages_run ON messages(run_id) WHERE run_id IS NOT NULL;`,
	},
	{
		ID: "009_create_approval_grants",
		SQL: `
CREATE TABLE IF NOT EXISTS approval_grants (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  tool_name TEXT NOT NULL CHECK (tool_name IN ('list_files','read_file','write_file','search_code','run_command','git_diff','web_fetch')),
  resource_pattern TEXT NOT NULL,
  effect TEXT NOT NULL DEFAULT 'allow' CHECK (effect IN ('allow')),
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_approval_grants_unique
  ON approval_grants(session_id, tool_name, resource_pattern);
CREATE INDEX IF NOT EXISTS idx_approval_grants_session ON approval_grants(session_id, created_at ASC);`,
	},
	{
		ID: "010_create_app_settings",
		SQL: `
CREATE TABLE IF NOT EXISTS app_settings (
  key TEXT PRIMARY KEY,
  value_json TEXT NOT NULL,
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);`,
	},
	{
		ID: "011_create_turn_snapshots",
		SQL: `
CREATE TABLE IF NOT EXISTS turn_snapshots (
  id TEXT PRIMARY KEY,
  workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  run_id TEXT REFERENCES runs(id) ON DELETE SET NULL,
  snapshot_ref TEXT NOT NULL,
  base_head TEXT NOT NULL,
  reverted_at TEXT DEFAULT NULL,
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_turn_snapshots_session_created
  ON turn_snapshots(session_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_turn_snapshots_run
  ON turn_snapshots(run_id) WHERE run_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_turn_snapshots_workspace_created
  ON turn_snapshots(workspace_id, created_at DESC);`,
	},
	{
		ID: "012_create_pull_requests",
		SQL: `
CREATE TABLE IF NOT EXISTS pull_requests (
  id TEXT PRIMARY KEY,
  workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
  session_id TEXT REFERENCES sessions(id) ON DELETE SET NULL,
  branch_name TEXT NOT NULL,
  commit_sha TEXT NOT NULL,
  pr_number INTEGER DEFAULT NULL,
  pr_url TEXT DEFAULT NULL,
  snapshot_id TEXT DEFAULT NULL,
  title TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'merged', 'closed')),
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_pull_requests_workspace
  ON pull_requests(workspace_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_pull_requests_session
  ON pull_requests(session_id, created_at DESC) WHERE session_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_pull_requests_snapshot
  ON pull_requests(workspace_id, snapshot_id) WHERE snapshot_id IS NOT NULL;`,
	},
	{
		ID: "013_create_attachments",
		SQL: `
CREATE TABLE IF NOT EXISTS attachments (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  workspace_id TEXT REFERENCES workspaces(id) ON DELETE CASCADE,
  original_name TEXT NOT NULL,
  media_type TEXT NOT NULL,
  size_bytes INTEGER NOT NULL CHECK (size_bytes >= 0),
  kind TEXT NOT NULL CHECK (kind IN ('text', 'image')),
  storage_key TEXT NOT NULL,
  derived_json TEXT DEFAULT NULL,
  status TEXT NOT NULL DEFAULT 'processing' CHECK (status IN ('processing', 'ready', 'failed')),
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_attachments_session_created
  ON attachments(session_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_attachments_status_updated
  ON attachments(status, updated_at);`,
	},
	{
		ID: "014_add_session_continuation",
		SQL: `
ALTER TABLE sessions ADD COLUMN parent_session_id TEXT REFERENCES sessions(id) ON DELETE SET NULL;
ALTER TABLE sessions ADD COLUMN compacted_at TEXT DEFAULT NULL;
CREATE INDEX IF NOT EXISTS idx_sessions_parent
  ON sessions(parent_session_id) WHERE parent_session_id IS NOT NULL;`,
	},
	{
		// FTS5 search index over messages (docs/DATABASE.md §2.16). The plan
		// numbered this migration 013, but 013/014 are taken by attachments and
		// session continuation; the triggers keep the index in sync and the
		// final rebuild backfills any rows that already exist.
		ID: "015_create_messages_fts",
		SQL: `
CREATE VIRTUAL TABLE IF NOT EXISTS messages_fts USING fts5(
  content,
  content='messages',
  content_rowid='rowid',
  tokenize='unicode61'
);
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
INSERT INTO messages_fts(messages_fts) VALUES('rebuild');`,
	},
	{
		// Multi-agent Force schema (docs/DATABASE.md §2.11–2.14, P5.1). The plan
		// numbered this migration 010; the Force tool names, approval_status and
		// sandbox_layer already live in 007_create_tool_calls, so only the four
		// Force tables plus the sessions/runs extensions are added here. The
		// sessions and runs tables are rebuilt (Rebuild: true) because SQLite
		// cannot ALTER a CHECK constraint or add a column-level FK in place.
		ID:      "016_create_force_tables",
		Rebuild: true,
		SQL: `
CREATE TABLE IF NOT EXISTS force_runs (
  id TEXT PRIMARY KEY,
  workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
  coordinator_session_id TEXT REFERENCES sessions(id) ON DELETE SET NULL,
  title TEXT NOT NULL,
  goal TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'planning'
    CHECK (status IN ('planning','running','completed','stopped','failed')),
  worker_count INTEGER NOT NULL DEFAULT 3 CHECK (worker_count BETWEEN 1 AND 8),
  max_turns_per_worker INTEGER NOT NULL DEFAULT 20 CHECK (max_turns_per_worker > 0),
  wall_clock_seconds INTEGER NOT NULL DEFAULT 1800 CHECK (wall_clock_seconds > 0),
  token_ceiling INTEGER NOT NULL DEFAULT 2000000 CHECK (token_ceiling > 0),
  tokens_used INTEGER NOT NULL DEFAULT 0 CHECK (tokens_used >= 0),
  cost_usd REAL NOT NULL DEFAULT 0.0 CHECK (cost_usd >= 0.0),
  error_code TEXT DEFAULT NULL,
  started_at TEXT DEFAULT NULL,
  finished_at TEXT DEFAULT NULL,
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  deleted_at TEXT DEFAULT NULL
);
CREATE INDEX IF NOT EXISTS idx_force_runs_workspace_created
  ON force_runs(workspace_id, created_at DESC) WHERE deleted_at IS NULL;

CREATE TABLE IF NOT EXISTS force_members (
  id TEXT PRIMARY KEY,
  force_run_id TEXT NOT NULL REFERENCES force_runs(id) ON DELETE CASCADE,
  session_id TEXT NOT NULL UNIQUE REFERENCES sessions(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  role TEXT NOT NULL CHECK (role IN ('coordinator','worker')),
  status TEXT NOT NULL DEFAULT 'idle'
    CHECK (status IN ('idle','working','waiting','done','failed','stopped')),
  branch_name TEXT DEFAULT NULL,
  worktree_path TEXT DEFAULT NULL,
  tokens_used INTEGER NOT NULL DEFAULT 0 CHECK (tokens_used >= 0),
  cost_usd REAL NOT NULL DEFAULT 0.0 CHECK (cost_usd >= 0.0),
  turns_used INTEGER NOT NULL DEFAULT 0 CHECK (turns_used >= 0),
  error_code TEXT DEFAULT NULL,
  finished_at TEXT DEFAULT NULL,
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  UNIQUE (force_run_id, name),
  CHECK (role <> 'worker' OR (branch_name IS NOT NULL AND worktree_path IS NOT NULL))
);
CREATE INDEX IF NOT EXISTS idx_force_members_run ON force_members(force_run_id, name);

CREATE TABLE IF NOT EXISTS force_board (
  id TEXT PRIMARY KEY,
  force_run_id TEXT NOT NULL REFERENCES force_runs(id) ON DELETE CASCADE,
  seq INTEGER NOT NULL CHECK (seq > 0),
  agent TEXT NOT NULL,
  channel TEXT NOT NULL DEFAULT 'DEFAULT' CHECK (channel IN ('ALL','DEFAULT','TOPIC')),
  mentions_json TEXT NOT NULL DEFAULT '[]',
  text TEXT NOT NULL,
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_force_board_run_seq
  ON force_board(force_run_id, seq);
CREATE INDEX IF NOT EXISTS idx_force_board_run_channel
  ON force_board(force_run_id, channel, seq);

CREATE TABLE IF NOT EXISTS force_tasks (
  id TEXT PRIMARY KEY,
  force_run_id TEXT NOT NULL REFERENCES force_runs(id) ON DELETE CASCADE,
  title TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open','claimed','done','failed')),
  claimed_by_member_id TEXT REFERENCES force_members(id) ON DELETE SET NULL,
  result_summary TEXT DEFAULT NULL,
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_force_tasks_run_status ON force_tasks(force_run_id, status);
CREATE INDEX IF NOT EXISTS idx_force_tasks_claimed_by
  ON force_tasks(claimed_by_member_id) WHERE claimed_by_member_id IS NOT NULL;

-- Rebuild sessions: Force columns + kind='force' requires workspace_id and force_run_id.
DROP TABLE IF EXISTS sessions_new;
CREATE TABLE sessions_new (
  id TEXT PRIMARY KEY,
  workspace_id TEXT REFERENCES workspaces(id) ON DELETE CASCADE,
  kind TEXT NOT NULL DEFAULT 'code' CHECK (kind IN ('code', 'chat', 'force')),
  force_run_id TEXT REFERENCES force_runs(id) ON DELETE SET NULL,
  force_role TEXT CHECK (force_role IN ('coordinator', 'worker')),
  branch_name TEXT DEFAULT NULL,
  worktree_path TEXT DEFAULT NULL,
  provider_id TEXT REFERENCES providers(id) ON DELETE SET NULL,
  title TEXT NOT NULL DEFAULT 'New session',
  model_id TEXT NOT NULL,
  mode TEXT NOT NULL DEFAULT 'build' CHECK (mode IN ('build', 'plan', 'next', 'ask', 'chat', 'force')),
  reasoning_effort TEXT NOT NULL DEFAULT 'max'
    CHECK (reasoning_effort IN ('default', 'minimal', 'low', 'medium', 'high', 'max')),
  permission_mode TEXT NOT NULL DEFAULT 'folder_jail'
    CHECK (permission_mode IN ('folder_jail', 'read_only', 'extended_path', 'full_disk')),
  total_tokens INTEGER NOT NULL DEFAULT 0 CHECK (total_tokens >= 0),
  total_cost_usd REAL NOT NULL DEFAULT 0.0 CHECK (total_cost_usd >= 0.0),
  last_activity_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  deleted_at TEXT DEFAULT NULL,
  parent_session_id TEXT REFERENCES sessions(id) ON DELETE SET NULL,
  compacted_at TEXT DEFAULT NULL,
  CHECK (kind <> 'force' OR (workspace_id IS NOT NULL AND force_run_id IS NOT NULL))
);
INSERT INTO sessions_new (id, workspace_id, kind, provider_id, title, model_id, mode,
  reasoning_effort, permission_mode, total_tokens, total_cost_usd, last_activity_at,
  created_at, updated_at, deleted_at, parent_session_id, compacted_at)
SELECT id, workspace_id, kind, provider_id, title, model_id, mode,
  reasoning_effort, permission_mode, total_tokens, total_cost_usd, last_activity_at,
  created_at, updated_at, deleted_at, parent_session_id, compacted_at
FROM sessions;
DROP TABLE sessions;
ALTER TABLE sessions_new RENAME TO sessions;
CREATE INDEX IF NOT EXISTS idx_sessions_workspace_active
  ON sessions(workspace_id, deleted_at, last_activity_at DESC);
CREATE INDEX IF NOT EXISTS idx_sessions_kind_activity ON sessions(kind, last_activity_at DESC);
CREATE INDEX IF NOT EXISTS idx_sessions_title ON sessions(title) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_sessions_parent
  ON sessions(parent_session_id) WHERE parent_session_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_sessions_force_run
  ON sessions(force_run_id) WHERE force_run_id IS NOT NULL;

-- Rebuild runs: add force_run_id for per-run Force aggregation.
DROP TABLE IF EXISTS runs_new;
CREATE TABLE runs_new (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  force_run_id TEXT REFERENCES force_runs(id) ON DELETE SET NULL,
  provider_id TEXT REFERENCES providers(id) ON DELETE SET NULL,
  model_id TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'completed', 'aborted', 'failed')),
  input_tokens INTEGER NOT NULL DEFAULT 0 CHECK (input_tokens >= 0),
  output_tokens INTEGER NOT NULL DEFAULT 0 CHECK (output_tokens >= 0),
  cache_read_tokens INTEGER NOT NULL DEFAULT 0 CHECK (cache_read_tokens >= 0),
  context_tokens INTEGER DEFAULT NULL CHECK (context_tokens >= 0),
  context_limit INTEGER DEFAULT NULL CHECK (context_limit > 0),
  tokens_per_sec REAL NOT NULL DEFAULT 0.0 CHECK (tokens_per_sec >= 0.0),
  cost_usd REAL NOT NULL DEFAULT 0.0 CHECK (cost_usd >= 0.0),
  duration_ms INTEGER NOT NULL DEFAULT 0 CHECK (duration_ms >= 0),
  error_code TEXT DEFAULT NULL,
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
INSERT INTO runs_new (id, session_id, provider_id, model_id, status, input_tokens, output_tokens,
  cache_read_tokens, context_tokens, context_limit, tokens_per_sec, cost_usd, duration_ms,
  error_code, created_at, updated_at)
SELECT id, session_id, provider_id, model_id, status, input_tokens, output_tokens,
  cache_read_tokens, context_tokens, context_limit, tokens_per_sec, cost_usd, duration_ms,
  error_code, created_at, updated_at
FROM runs;
DROP TABLE runs;
ALTER TABLE runs_new RENAME TO runs;
CREATE INDEX IF NOT EXISTS idx_runs_session_created ON runs(session_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_runs_force_run
  ON runs(force_run_id) WHERE force_run_id IS NOT NULL;`,
	},
	{
		// Force ranks + captain verifier (PRD §5.1 D, P5.10). SQLite cannot ALTER
		// a CHECK constraint, so force_members, sessions and tool_calls are
		// rebuilt (Rebuild: true): roles become major | captain | private,
		// member names/session titles are migrated (coordinator → major,
		// worker-N → private-N), tool_calls accepts the captain's branch_diff
		// and verify_report tools, and force_runs gains the captain verdict.
		ID:      "017_force_ranks_and_verifier",
		Rebuild: true,
		SQL: `
ALTER TABLE force_runs ADD COLUMN verdict TEXT DEFAULT NULL
  CHECK (verdict IS NULL OR verdict IN ('pass','fail'));

DROP TABLE IF EXISTS force_members_new;
CREATE TABLE force_members_new (
  id TEXT PRIMARY KEY,
  force_run_id TEXT NOT NULL REFERENCES force_runs(id) ON DELETE CASCADE,
  session_id TEXT NOT NULL UNIQUE REFERENCES sessions(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  role TEXT NOT NULL CHECK (role IN ('major','captain','private')),
  status TEXT NOT NULL DEFAULT 'idle'
    CHECK (status IN ('idle','working','waiting','done','failed','stopped')),
  branch_name TEXT DEFAULT NULL,
  worktree_path TEXT DEFAULT NULL,
  tokens_used INTEGER NOT NULL DEFAULT 0 CHECK (tokens_used >= 0),
  cost_usd REAL NOT NULL DEFAULT 0.0 CHECK (cost_usd >= 0.0),
  turns_used INTEGER NOT NULL DEFAULT 0 CHECK (turns_used >= 0),
  error_code TEXT DEFAULT NULL,
  finished_at TEXT DEFAULT NULL,
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  UNIQUE (force_run_id, name),
  CHECK (role <> 'private' OR (branch_name IS NOT NULL AND worktree_path IS NOT NULL))
);
INSERT INTO force_members_new (id, force_run_id, session_id, name, role, status, branch_name,
  worktree_path, tokens_used, cost_usd, turns_used, error_code, finished_at, created_at, updated_at)
SELECT id, force_run_id, session_id,
  CASE WHEN name = 'coordinator' THEN 'major'
       WHEN name LIKE 'worker-%' THEN 'private-' || substr(name, 8)
       ELSE name END,
  CASE role WHEN 'coordinator' THEN 'major' WHEN 'worker' THEN 'private' ELSE role END,
  status, branch_name, worktree_path, tokens_used, cost_usd, turns_used, error_code, finished_at,
  created_at, updated_at
FROM force_members;
DROP TABLE force_members;
ALTER TABLE force_members_new RENAME TO force_members;
CREATE INDEX IF NOT EXISTS idx_force_members_run ON force_members(force_run_id, name);

DROP TABLE IF EXISTS sessions_new;
CREATE TABLE sessions_new (
  id TEXT PRIMARY KEY,
  workspace_id TEXT REFERENCES workspaces(id) ON DELETE CASCADE,
  kind TEXT NOT NULL DEFAULT 'code' CHECK (kind IN ('code', 'chat', 'force')),
  force_run_id TEXT REFERENCES force_runs(id) ON DELETE SET NULL,
  force_role TEXT CHECK (force_role IN ('major', 'captain', 'private')),
  branch_name TEXT DEFAULT NULL,
  worktree_path TEXT DEFAULT NULL,
  provider_id TEXT REFERENCES providers(id) ON DELETE SET NULL,
  title TEXT NOT NULL DEFAULT 'New session',
  model_id TEXT NOT NULL,
  mode TEXT NOT NULL DEFAULT 'build' CHECK (mode IN ('build', 'plan', 'next', 'ask', 'chat', 'force')),
  reasoning_effort TEXT NOT NULL DEFAULT 'max'
    CHECK (reasoning_effort IN ('default', 'minimal', 'low', 'medium', 'high', 'max')),
  permission_mode TEXT NOT NULL DEFAULT 'folder_jail'
    CHECK (permission_mode IN ('folder_jail', 'read_only', 'extended_path', 'full_disk')),
  total_tokens INTEGER NOT NULL DEFAULT 0 CHECK (total_tokens >= 0),
  total_cost_usd REAL NOT NULL DEFAULT 0.0 CHECK (total_cost_usd >= 0.0),
  last_activity_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  deleted_at TEXT DEFAULT NULL,
  parent_session_id TEXT REFERENCES sessions(id) ON DELETE SET NULL,
  compacted_at TEXT DEFAULT NULL,
  CHECK (kind <> 'force' OR (workspace_id IS NOT NULL AND force_run_id IS NOT NULL))
);
INSERT INTO sessions_new (id, workspace_id, kind, force_run_id, force_role, branch_name,
  worktree_path, provider_id, title, model_id, mode, reasoning_effort, permission_mode,
  total_tokens, total_cost_usd, last_activity_at, created_at, updated_at, deleted_at,
  parent_session_id, compacted_at)
SELECT id, workspace_id, kind, force_run_id,
  CASE force_role WHEN 'coordinator' THEN 'major' WHEN 'worker' THEN 'private' ELSE force_role END,
  branch_name, worktree_path, provider_id,
  CASE WHEN title = 'Coordinator' THEN 'Major'
       WHEN title LIKE 'worker-%' THEN 'private-' || substr(title, 8)
       ELSE title END,
  model_id, mode, reasoning_effort, permission_mode, total_tokens, total_cost_usd,
  last_activity_at, created_at, updated_at, deleted_at, parent_session_id, compacted_at
FROM sessions;
DROP TABLE sessions;
ALTER TABLE sessions_new RENAME TO sessions;
CREATE INDEX IF NOT EXISTS idx_sessions_workspace_active
  ON sessions(workspace_id, deleted_at, last_activity_at DESC);
CREATE INDEX IF NOT EXISTS idx_sessions_kind_activity ON sessions(kind, last_activity_at DESC);
CREATE INDEX IF NOT EXISTS idx_sessions_title ON sessions(title) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_sessions_parent
  ON sessions(parent_session_id) WHERE parent_session_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_sessions_force_run
  ON sessions(force_run_id) WHERE force_run_id IS NOT NULL;

DROP TABLE IF EXISTS tool_calls_new;
CREATE TABLE tool_calls_new (
  id TEXT PRIMARY KEY,
  run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
  tool_name TEXT NOT NULL CHECK (tool_name IN (
    'list_files','read_file','write_file','search_code','run_command','git_diff','web_fetch',
    'board_post','board_read','force_wait','task_claim','task_complete','branch_diff','verify_report')),
  args_json TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'success', 'error', 'blocked')),
  approval_status TEXT NOT NULL DEFAULT 'not_required'
    CHECK (approval_status IN ('not_required', 'pending', 'approved', 'denied')),
  sandbox_layer TEXT DEFAULT NULL
    CHECK (sandbox_layer IS NULL OR sandbox_layer IN ('none','bwrap','landlock','seccomp',
      'bwrap+landlock','bwrap+seccomp','bwrap+landlock+seccomp')),
  exit_code INTEGER DEFAULT NULL,
  output_preview TEXT DEFAULT NULL,
  duration_ms INTEGER NOT NULL DEFAULT 0 CHECK (duration_ms >= 0),
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
INSERT INTO tool_calls_new (id, run_id, tool_name, args_json, status, approval_status, sandbox_layer,
  exit_code, output_preview, duration_ms, created_at, updated_at)
SELECT id, run_id, tool_name, args_json, status, approval_status, sandbox_layer, exit_code,
  output_preview, duration_ms, created_at, updated_at
FROM tool_calls;
DROP TABLE tool_calls;
ALTER TABLE tool_calls_new RENAME TO tool_calls;
CREATE INDEX IF NOT EXISTS idx_tool_calls_run_created ON tool_calls(run_id, created_at ASC);

UPDATE force_board SET agent = 'major' WHERE agent = 'coordinator';
UPDATE force_board SET agent = 'private-' || substr(agent, 8) WHERE agent LIKE 'worker-%';
UPDATE force_board SET mentions_json = replace(mentions_json, '"coordinator"', '"major"')
  WHERE mentions_json LIKE '%"coordinator"%';
UPDATE force_board SET mentions_json = replace(mentions_json, '"worker-', '"private-')
  WHERE mentions_json LIKE '%"worker-%';`,
	},
	{
		// approval_grants gains the synthetic 'hooks' tool so a "remember for
		// session" approval of a workspace's hooks.json (bound to its SHA-256
		// resource pattern) can be persisted. SQLite cannot alter the CHECK
		// constraint, so the table is rebuilt (Rebuild: true).
		ID:      "018_approval_grants_hooks_tool",
		Rebuild: true,
		SQL: `
DROP TABLE IF EXISTS approval_grants_new;
CREATE TABLE approval_grants_new (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  tool_name TEXT NOT NULL CHECK (tool_name IN (
    'list_files','read_file','write_file','search_code','run_command','git_diff','web_fetch','hooks')),
  resource_pattern TEXT NOT NULL,
  effect TEXT NOT NULL DEFAULT 'allow' CHECK (effect IN ('allow')),
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
INSERT INTO approval_grants_new (id, session_id, tool_name, resource_pattern, effect, created_at, updated_at)
SELECT id, session_id, tool_name, resource_pattern, effect, created_at, updated_at
FROM approval_grants;
DROP TABLE approval_grants;
ALTER TABLE approval_grants_new RENAME TO approval_grants;
CREATE UNIQUE INDEX IF NOT EXISTS idx_approval_grants_unique
  ON approval_grants(session_id, tool_name, resource_pattern);
CREATE INDEX IF NOT EXISTS idx_approval_grants_session ON approval_grants(session_id, created_at ASC);`,
	},
	{
		// Continuous work (P6.8): Force runs are no longer token-limited by the
		// app — the provider's own account limits stop a run (PROVIDER_LIMIT)
		// and it can be continued afterwards. token_ceiling becomes 0 = NULL-like
		// unlimited, so the CHECK is relaxed and every existing row resets to 0.
		// SQLite cannot ALTER a CHECK constraint, so force_runs is rebuilt
		// (Rebuild: true).
		ID:      "019_force_runs_unlimited_tokens",
		Rebuild: true,
		SQL: `
DROP TABLE IF EXISTS force_runs_new;
CREATE TABLE force_runs_new (
  id TEXT PRIMARY KEY,
  workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
  coordinator_session_id TEXT REFERENCES sessions(id) ON DELETE SET NULL,
  title TEXT NOT NULL,
  goal TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'planning'
    CHECK (status IN ('planning','running','completed','stopped','failed')),
  worker_count INTEGER NOT NULL DEFAULT 3 CHECK (worker_count BETWEEN 1 AND 8),
  max_turns_per_worker INTEGER NOT NULL DEFAULT 20 CHECK (max_turns_per_worker > 0),
  wall_clock_seconds INTEGER NOT NULL DEFAULT 1800 CHECK (wall_clock_seconds > 0),
  token_ceiling INTEGER NOT NULL DEFAULT 0 CHECK (token_ceiling >= 0),
  tokens_used INTEGER NOT NULL DEFAULT 0 CHECK (tokens_used >= 0),
  cost_usd REAL NOT NULL DEFAULT 0.0 CHECK (cost_usd >= 0.0),
  error_code TEXT DEFAULT NULL,
  started_at TEXT DEFAULT NULL,
  finished_at TEXT DEFAULT NULL,
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  deleted_at TEXT DEFAULT NULL,
  verdict TEXT DEFAULT NULL CHECK (verdict IS NULL OR verdict IN ('pass','fail'))
);
INSERT INTO force_runs_new (id, workspace_id, coordinator_session_id, title, goal, status,
  worker_count, max_turns_per_worker, wall_clock_seconds, token_ceiling, tokens_used, cost_usd,
  error_code, started_at, finished_at, created_at, updated_at, deleted_at, verdict)
SELECT id, workspace_id, coordinator_session_id, title, goal, status,
  worker_count, max_turns_per_worker, wall_clock_seconds, 0, tokens_used, cost_usd,
  error_code, started_at, finished_at, created_at, updated_at, deleted_at, verdict
FROM force_runs;
DROP TABLE force_runs;
ALTER TABLE force_runs_new RENAME TO force_runs;
CREATE INDEX IF NOT EXISTS idx_force_runs_workspace_created
  ON force_runs(workspace_id, created_at DESC) WHERE deleted_at IS NULL;`,
	},
	{
		// Add explicit provider protocol routing override (auto|openai|messages)
		// and native prompt-cache creation token tracking on runs.
		ID: "020_provider_protocol_and_cache_creation",
		SQL: `
ALTER TABLE providers ADD COLUMN protocol TEXT NOT NULL DEFAULT 'auto'
  CHECK (protocol IN ('auto', 'openai', 'messages'));
ALTER TABLE runs ADD COLUMN cache_creation_tokens INTEGER NOT NULL DEFAULT 0
  CHECK (cache_creation_tokens >= 0);`,
	},
	{
		// VB-0: Vibe mode — the third session kind. SQLite cannot ALTER a CHECK
		// constraint, so sessions is rebuilt once more (like 017): kind widens
		// to include 'vibe' and the Vibe plan gate lands as plan_approved_at
		// (NULL until a plan is approved; VB-2's approval route fills it, the
		// chat route refuses build turns while it is NULL). A straight
		// pass-through copy; applyRebuild wraps it in a transaction and runs
		// PRAGMA foreign_key_check, and Run() skips applied IDs so re-running
		// is a no-op.
		ID:      "021_vibe_session_kind",
		Rebuild: true,
		SQL: `
DROP TABLE IF EXISTS sessions_new;
CREATE TABLE sessions_new (
  id TEXT PRIMARY KEY,
  workspace_id TEXT REFERENCES workspaces(id) ON DELETE CASCADE,
  kind TEXT NOT NULL DEFAULT 'code' CHECK (kind IN ('code', 'chat', 'force', 'vibe')),
  force_run_id TEXT REFERENCES force_runs(id) ON DELETE SET NULL,
  force_role TEXT CHECK (force_role IN ('major', 'captain', 'private')),
  branch_name TEXT DEFAULT NULL,
  worktree_path TEXT DEFAULT NULL,
  provider_id TEXT REFERENCES providers(id) ON DELETE SET NULL,
  title TEXT NOT NULL DEFAULT 'New session',
  model_id TEXT NOT NULL,
  mode TEXT NOT NULL DEFAULT 'build' CHECK (mode IN ('build', 'plan', 'next', 'ask', 'chat', 'force')),
  reasoning_effort TEXT NOT NULL DEFAULT 'max'
    CHECK (reasoning_effort IN ('default', 'minimal', 'low', 'medium', 'high', 'max')),
  permission_mode TEXT NOT NULL DEFAULT 'folder_jail'
    CHECK (permission_mode IN ('folder_jail', 'read_only', 'extended_path', 'full_disk')),
  total_tokens INTEGER NOT NULL DEFAULT 0 CHECK (total_tokens >= 0),
  total_cost_usd REAL NOT NULL DEFAULT 0.0 CHECK (total_cost_usd >= 0.0),
  last_activity_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  deleted_at TEXT DEFAULT NULL,
  parent_session_id TEXT REFERENCES sessions(id) ON DELETE SET NULL,
  compacted_at TEXT DEFAULT NULL,
  plan_approved_at TEXT DEFAULT NULL,
  CHECK (kind <> 'force' OR (workspace_id IS NOT NULL AND force_run_id IS NOT NULL))
);
INSERT INTO sessions_new (id, workspace_id, kind, force_run_id, force_role, branch_name,
  worktree_path, provider_id, title, model_id, mode, reasoning_effort, permission_mode,
  total_tokens, total_cost_usd, last_activity_at, created_at, updated_at, deleted_at,
  parent_session_id, compacted_at)
SELECT id, workspace_id, kind, force_run_id, force_role, branch_name,
  worktree_path, provider_id, title, model_id, mode, reasoning_effort, permission_mode,
  total_tokens, total_cost_usd, last_activity_at, created_at, updated_at, deleted_at,
  parent_session_id, compacted_at
FROM sessions;
DROP TABLE sessions;
ALTER TABLE sessions_new RENAME TO sessions;
CREATE INDEX IF NOT EXISTS idx_sessions_workspace_active
  ON sessions(workspace_id, deleted_at, last_activity_at DESC);
CREATE INDEX IF NOT EXISTS idx_sessions_kind_activity ON sessions(kind, last_activity_at DESC);
CREATE INDEX IF NOT EXISTS idx_sessions_title ON sessions(title) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_sessions_parent
  ON sessions(parent_session_id) WHERE parent_session_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_sessions_force_run
  ON sessions(force_run_id) WHERE force_run_id IS NOT NULL;`,
	},
	{
		// VB-2: Enforced Plan mode — the plans table. Every plan-mode turn in
		// Vibe mode proposes a structured plan (validated in Go) stored here
		// with a per-session version; the approval route marks it approved and
		// stamps sessions.plan_approved_at while switching the mode to build.
		// done_steps tracks progress (checkboxes) the dynamic prompt reads.
		ID: "022_create_plans",
		SQL: `
CREATE TABLE IF NOT EXISTS plans (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  version INTEGER NOT NULL DEFAULT 1 CHECK (version > 0),
  status TEXT NOT NULL DEFAULT 'proposed' CHECK (status IN ('proposed', 'approved', 'rejected')),
  plan_json TEXT NOT NULL,
  done_steps TEXT NOT NULL DEFAULT '[]' CHECK (done_steps <> ''),
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_plans_session ON plans(session_id, version DESC);`,
	},
	{
		// VB-11: ask-the-user questions. The questions table stores every
		// ask_user pause (pending → answered | skipped | expired) with its
		// validated payload and the user's answer JSON. runs.status gains
		// waiting_user and tool_calls.tool_name gains ask_user, both through
		// table rebuilds (SQLite cannot ALTER a CHECK constraint); the rebuild
		// flag also runs PRAGMA foreign_key_check. questions_fts indexes the
		// question and answer text for session search.
		ID:      "023_create_questions",
		Rebuild: true,
		SQL: `
CREATE TABLE IF NOT EXISTS questions (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  run_id TEXT REFERENCES runs(id) ON DELETE SET NULL,
  tool_call_id TEXT NOT NULL,
  payload TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'pending'
    CHECK (status IN ('pending', 'answered', 'skipped', 'expired')),
  answer TEXT DEFAULT NULL,
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  answered_at TEXT DEFAULT NULL
);
CREATE INDEX IF NOT EXISTS idx_questions_session_status ON questions(session_id, status);

CREATE VIRTUAL TABLE IF NOT EXISTS questions_fts USING fts5(
  content,
  question_id UNINDEXED,
  session_id UNINDEXED,
  created_at UNINDEXED,
  tokenize='unicode61'
);

DROP TABLE IF EXISTS tool_calls_new;
CREATE TABLE tool_calls_new (
  id TEXT PRIMARY KEY,
  run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
  tool_name TEXT NOT NULL CHECK (tool_name IN (
    'list_files','read_file','write_file','search_code','run_command','git_diff','web_fetch',
    'ask_user',
    'board_post','board_read','force_wait','task_claim','task_complete','branch_diff','verify_report')),
  args_json TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'success', 'error', 'blocked')),
  approval_status TEXT NOT NULL DEFAULT 'not_required'
    CHECK (approval_status IN ('not_required', 'pending', 'approved', 'denied')),
  sandbox_layer TEXT DEFAULT NULL
    CHECK (sandbox_layer IS NULL OR sandbox_layer IN ('none','bwrap','landlock','seccomp',
      'bwrap+landlock','bwrap+seccomp','bwrap+landlock+seccomp')),
  exit_code INTEGER DEFAULT NULL,
  output_preview TEXT DEFAULT NULL,
  duration_ms INTEGER NOT NULL DEFAULT 0 CHECK (duration_ms >= 0),
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
INSERT INTO tool_calls_new (id, run_id, tool_name, args_json, status, approval_status, sandbox_layer,
  exit_code, output_preview, duration_ms, created_at, updated_at)
SELECT id, run_id, tool_name, args_json, status, approval_status, sandbox_layer, exit_code,
  output_preview, duration_ms, created_at, updated_at
FROM tool_calls;
DROP TABLE tool_calls;
ALTER TABLE tool_calls_new RENAME TO tool_calls;
CREATE INDEX IF NOT EXISTS idx_tool_calls_run_created ON tool_calls(run_id, created_at ASC);

DROP TABLE IF EXISTS runs_new;
CREATE TABLE runs_new (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  force_run_id TEXT REFERENCES force_runs(id) ON DELETE SET NULL,
  provider_id TEXT REFERENCES providers(id) ON DELETE SET NULL,
  model_id TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'running'
    CHECK (status IN ('running', 'waiting_user', 'completed', 'aborted', 'failed')),
  input_tokens INTEGER NOT NULL DEFAULT 0 CHECK (input_tokens >= 0),
  output_tokens INTEGER NOT NULL DEFAULT 0 CHECK (output_tokens >= 0),
  cache_read_tokens INTEGER NOT NULL DEFAULT 0 CHECK (cache_read_tokens >= 0),
  cache_creation_tokens INTEGER NOT NULL DEFAULT 0 CHECK (cache_creation_tokens >= 0),
  context_tokens INTEGER DEFAULT NULL CHECK (context_tokens >= 0),
  context_limit INTEGER DEFAULT NULL CHECK (context_limit > 0),
  tokens_per_sec REAL NOT NULL DEFAULT 0.0 CHECK (tokens_per_sec >= 0.0),
  cost_usd REAL NOT NULL DEFAULT 0.0 CHECK (cost_usd >= 0.0),
  duration_ms INTEGER NOT NULL DEFAULT 0 CHECK (duration_ms >= 0),
  error_code TEXT DEFAULT NULL,
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
INSERT INTO runs_new (id, session_id, force_run_id, provider_id, model_id, status, input_tokens,
  output_tokens, cache_read_tokens, cache_creation_tokens, context_tokens, context_limit,
  tokens_per_sec, cost_usd, duration_ms, error_code, created_at, updated_at)
SELECT id, session_id, force_run_id, provider_id, model_id, status, input_tokens,
  output_tokens, cache_read_tokens, cache_creation_tokens, context_tokens, context_limit,
  tokens_per_sec, cost_usd, duration_ms, error_code, created_at, updated_at
FROM runs;
DROP TABLE runs;
ALTER TABLE runs_new RENAME TO runs;
CREATE INDEX IF NOT EXISTS idx_runs_session_created ON runs(session_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_runs_force_run ON runs(force_run_id) WHERE force_run_id IS NOT NULL;`,
	},
	{
		ID: "024_add_snapshot_labels",
		SQL: `
ALTER TABLE turn_snapshots ADD COLUMN label TEXT NOT NULL DEFAULT 'Before turn';
ALTER TABLE turn_snapshots ADD COLUMN kind TEXT NOT NULL DEFAULT 'auto' CHECK(kind IN ('auto','manual','plan_step'));
ALTER TABLE turn_snapshots ADD COLUMN scope TEXT NOT NULL DEFAULT 'turn' CHECK(scope IN ('turn','timeline','worker'));
CREATE INDEX idx_snapshot_timeline ON turn_snapshots(workspace_id, created_at DESC);`,
	},
	{
		ID: "025_add_workspace_preview_enabled",
		SQL: `
ALTER TABLE workspaces ADD COLUMN preview_enabled INTEGER NOT NULL DEFAULT 0 CHECK(preview_enabled IN (0,1));`,
	},
	{
		// Phase 9 MR-1: per-session model role assignments (orchestrator,
		// executor mirror, verifier, judge, memory, fallback). NULL means roles
		// are off and preserves legacy sessions; app_settings.model_roles_default
		// holds the default map for new Code sessions.
		ID: "026_add_session_model_roles",
		SQL: `
ALTER TABLE sessions ADD COLUMN model_roles_json TEXT DEFAULT NULL;`,
	},
	{
		// Phase 9 MR-6: one row per underlying model call so usage can be
		// reconciled by provider, logical role, attempt and fallback origin.
		// Token/cost columns only — no prompts, responses or tool output.
		ID: "027_add_model_calls",
		SQL: `
CREATE TABLE model_calls (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  parent_run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
  role TEXT NOT NULL DEFAULT 'executor'
    CHECK (role IN ('orchestrator', 'executor', 'verifier', 'judge', 'memory', 'fallback')),
  attempt INTEGER NOT NULL DEFAULT 1 CHECK (attempt >= 1),
  provider_id TEXT REFERENCES providers(id) ON DELETE SET NULL,
  model_id TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'completed'
    CHECK (status IN ('completed', 'failed', 'aborted')),
  input_tokens INTEGER NOT NULL DEFAULT 0 CHECK (input_tokens >= 0),
  output_tokens INTEGER NOT NULL DEFAULT 0 CHECK (output_tokens >= 0),
  cache_read_tokens INTEGER NOT NULL DEFAULT 0 CHECK (cache_read_tokens >= 0),
  cache_creation_tokens INTEGER NOT NULL DEFAULT 0 CHECK (cache_creation_tokens >= 0),
  cost_usd REAL DEFAULT NULL CHECK (cost_usd IS NULL OR cost_usd >= 0),
  fallback_of_call_id TEXT REFERENCES model_calls(id) ON DELETE SET NULL,
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
CREATE INDEX idx_model_calls_parent_run ON model_calls(parent_run_id);
CREATE INDEX idx_model_calls_session_created ON model_calls(session_id, created_at);
CREATE INDEX idx_model_calls_created ON model_calls(created_at);
INSERT INTO model_calls (id, session_id, parent_run_id, role, attempt, provider_id, model_id,
  status, input_tokens, output_tokens, cache_read_tokens, cache_creation_tokens, cost_usd,
  created_at, updated_at)
SELECT 'mc_legacy_' || r.id, r.session_id, r.id, 'executor', 1, r.provider_id, r.model_id,
  CASE WHEN r.status IN ('failed', 'aborted') THEN r.status ELSE 'completed' END,
  r.input_tokens, r.output_tokens, r.cache_read_tokens, r.cache_creation_tokens,
  CASE WHEN r.cost_usd > 0 THEN r.cost_usd ELSE NULL END,
  r.created_at, r.updated_at
FROM runs r;`,
	},
	{
		// Phase 9 MR-14: per-parent-turn correction budget and state on the
		// parent run row. Default 0 here for legacy rows; new parent turns set
		// the configured 0–2 limit through EnsureRunCorrectionState. Remaining
		// attempts and in-flight status persist across restarts.
		ID: "028_add_run_corrections",
		SQL: `
ALTER TABLE runs ADD COLUMN correction_limit INTEGER NOT NULL DEFAULT 0 CHECK (correction_limit >= 0 AND correction_limit <= 2);
ALTER TABLE runs ADD COLUMN corrections_used INTEGER NOT NULL DEFAULT 0 CHECK (corrections_used >= 0);
ALTER TABLE runs ADD COLUMN corrections_remaining INTEGER NOT NULL DEFAULT 0 CHECK (corrections_remaining >= 0);
ALTER TABLE runs ADD COLUMN correction_in_flight INTEGER NOT NULL DEFAULT 0 CHECK (correction_in_flight IN (0, 1));
ALTER TABLE runs ADD COLUMN correction_last_candidate_digest TEXT DEFAULT NULL;
ALTER TABLE runs ADD COLUMN correction_last_finding_signature TEXT DEFAULT NULL;
ALTER TABLE runs ADD COLUMN correction_verdict TEXT DEFAULT NULL
  CHECK (correction_verdict IS NULL OR correction_verdict IN ('verified', 'failed', 'blocked', 'incomplete', 'cancelled'));
ALTER TABLE runs ADD COLUMN correction_stop_reason TEXT DEFAULT NULL;
ALTER TABLE runs ADD COLUMN correction_updated_at TEXT DEFAULT NULL;`,
	},
	{
		// Phase 9 MR-16: persisted final reports for human review. The report
		// payload is the bounded, redacted shared report contract
		// (packages/shared/src/report.schema.ts); key fields are indexed so a
		// report can be reopened after restart, listed by session/Force run
		// and revalidated for stale candidate diffs/selections.
		ID: "029_add_reports",
		SQL: `
CREATE TABLE IF NOT EXISTS reports (
  id TEXT PRIMARY KEY,
  session_id TEXT REFERENCES sessions(id) ON DELETE CASCADE,
  run_id TEXT REFERENCES runs(id) ON DELETE SET NULL,
  force_run_id TEXT REFERENCES force_runs(id) ON DELETE SET NULL,
  workspace_id TEXT REFERENCES workspaces(id) ON DELETE SET NULL,
  kind TEXT NOT NULL DEFAULT 'code' CHECK (kind IN ('code', 'force')),
  status TEXT NOT NULL CHECK (status IN ('passed', 'failed', 'blocked', 'incomplete', 'cancelled')),
  candidate_digest TEXT NOT NULL,
  selection_digest TEXT NOT NULL DEFAULT '',
  snapshot_id TEXT NOT NULL DEFAULT '',
  force_worker_ids_json TEXT NOT NULL DEFAULT '[]',
  brief_version INTEGER NOT NULL DEFAULT 0,
  objective_hash TEXT NOT NULL DEFAULT '',
  criteria_digest TEXT NOT NULL DEFAULT '',
  payload_json TEXT NOT NULL,
  review_status TEXT NOT NULL DEFAULT 'pending'
    CHECK (review_status IN ('pending', 'accepted', 'changes_requested')),
  review_note TEXT NOT NULL DEFAULT '',
  reviewed_at TEXT NOT NULL DEFAULT '',
  stale INTEGER NOT NULL DEFAULT 0 CHECK (stale IN (0, 1)),
  stale_reason TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_reports_session_created
  ON reports(session_id, created_at DESC) WHERE session_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_reports_run_created
  ON reports(run_id, created_at DESC) WHERE run_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_reports_force_run_created
  ON reports(force_run_id, created_at DESC) WHERE force_run_id IS NOT NULL;`,
	},
}

// Run applies every pending migration inside a transaction and records it in
// schema_migrations. Running it again is a no-op for already-applied IDs.
func Run(ctx context.Context, conn *sql.DB, migrations []Migration) error {
	if _, err := conn.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			id TEXT PRIMARY KEY,
			applied_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
		)`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	applied, err := appliedIDs(ctx, conn)
	if err != nil {
		return err
	}

	for _, m := range migrations {
		if applied[m.ID] {
			continue
		}
		var err error
		if m.Rebuild {
			err = applyRebuild(ctx, conn, m)
		} else {
			err = applyOne(ctx, conn, m)
		}
		if err != nil {
			return fmt.Errorf("migration %s: %w", m.ID, err)
		}
	}
	return nil
}

func appliedIDs(ctx context.Context, conn *sql.DB) (map[string]bool, error) {
	rows, err := conn.QueryContext(ctx, `SELECT id FROM schema_migrations`)
	if err != nil {
		return nil, fmt.Errorf("read schema_migrations: %w", err)
	}
	defer rows.Close()

	out := make(map[string]bool)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan schema_migrations: %w", err)
		}
		out[id] = true
	}
	return out, rows.Err()
}

func applyOne(ctx context.Context, conn *sql.DB, m Migration) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if err := execMigration(ctx, tx, m); err != nil {
		return err
	}
	return tx.Commit()
}

func execMigration(ctx context.Context, tx *sql.Tx, m Migration) error {
	if m.SQL != "" {
		if _, err := tx.ExecContext(ctx, m.SQL); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO schema_migrations (id, applied_at) VALUES (?, ?)`,
		m.ID, time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
	); err != nil {
		return err
	}
	return nil
}

// applyRebuild runs a table-rebuilding migration with foreign-key enforcement
// turned off on a dedicated connection (PRAGMA foreign_keys is per-connection
// and cannot change inside a transaction), then verifies the whole schema with
// PRAGMA foreign_key_check before committing. Enforcement is restored on the
// connection afterwards, whether the migration succeeded or not.
func applyRebuild(ctx context.Context, conn *sql.DB, m Migration) error {
	c, err := conn.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire connection: %w", err)
	}
	defer func() { _ = c.Close() }()

	if _, err := c.ExecContext(ctx, `PRAGMA foreign_keys=OFF`); err != nil {
		return fmt.Errorf("disable foreign keys: %w", err)
	}
	defer func() {
		// Restore enforcement even when the migration failed or ctx was cancelled.
		_, _ = c.ExecContext(context.WithoutCancel(ctx), `PRAGMA foreign_keys=ON`)
	}()

	tx, err := c.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if err := execMigration(ctx, tx, m); err != nil {
		return err
	}
	if err := foreignKeyCheck(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

// foreignKeyCheck runs PRAGMA foreign_key_check and reports any violations.
func foreignKeyCheck(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return fmt.Errorf("foreign_key_check: %w", err)
	}
	defer rows.Close()

	var violations []string
	for rows.Next() {
		var table, parent string
		var rowid sql.NullInt64
		var fkid int
		if err := rows.Scan(&table, &rowid, &parent, &fkid); err != nil {
			return fmt.Errorf("scan foreign_key_check: %w", err)
		}
		violations = append(violations, fmt.Sprintf("%s rowid=%v -> %s (fk %d)", table, rowid, parent, fkid))
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("foreign_key_check: %w", err)
	}
	if len(violations) > 0 {
		return fmt.Errorf("foreign_key_check failed: %s", strings.Join(violations, "; "))
	}
	return nil
}
