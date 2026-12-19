package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// Migration is one numbered, idempotent schema change. SQL may contain several
// statements; each statement should itself be safe to re-run
// (CREATE TABLE IF NOT EXISTS, CREATE INDEX IF NOT EXISTS, ...).
type Migration struct {
	ID  string
	SQL string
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
		if err := applyOne(ctx, conn, m); err != nil {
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
	return tx.Commit()
}
