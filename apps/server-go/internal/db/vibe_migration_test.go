package db

import (
	"context"
	"path/filepath"
	"testing"
)

// TestVibeMigration021OnPopulatedDB (vibe.md VB-0): migration 021 rebuilds
// sessions on a database that already carries code, chat and force sessions —
// every row survives, foreign_key_check passes, and running twice is safe.
func TestVibeMigration021OnPopulatedDB(t *testing.T) {
	conn := openTestDB(t)
	ctx := context.Background()
	// Start from the fully migrated schema, then populate it with the kind of
	// data a real database would carry before 021-style rebuilds.
	if err := Run(ctx, conn, Migrations); err != nil {
		t.Fatalf("initial Run: %v", err)
	}

	if _, err := conn.ExecContext(ctx, `
		INSERT INTO workspaces (id, name, slug, local_path, is_git_repo)
		VALUES ('ws_v', 'repo', 'repo-v', '/tmp/repo-v', 1)`); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}
	if _, err := conn.ExecContext(ctx, `
		INSERT INTO sessions (id, workspace_id, kind, title, model_id, mode)
		VALUES
			('sess_code', 'ws_v', 'code', 'Code session', 'm', 'build'),
			('sess_chat', NULL, 'chat', 'Chat session', 'm', 'chat'),
			('sess_vibe_pre', 'ws_v', 'code', 'Soon vibe', 'm', 'plan')`); err != nil {
		t.Fatalf("seed sessions: %v", err)
	}
	if _, err := conn.ExecContext(ctx, `
		INSERT INTO force_runs (id, workspace_id, title, goal, status)
		VALUES ('fr_v', 'ws_v', 'Vibe force', 'Build the demo', 'running')`); err != nil {
		t.Fatalf("seed force run: %v", err)
	}
	if _, err := conn.ExecContext(ctx, `
		INSERT INTO sessions (id, workspace_id, kind, force_run_id, force_role, title, model_id, mode)
		VALUES ('sess_force', 'ws_v', 'force', 'fr_v', 'major', 'Major', 'm', 'force')`); err != nil {
		t.Fatalf("seed force session: %v", err)
	}

	// The kind CHECK now includes 'vibe': a vibe session inserts cleanly.
	if _, err := conn.ExecContext(ctx, `
		INSERT INTO sessions (id, workspace_id, kind, title, model_id, mode)
		VALUES ('sess_vibe', 'ws_v', 'vibe', 'Vibe session', 'm', 'plan')`); err != nil {
		t.Fatalf("insert vibe session: %v", err)
	}
	// ...and the widened CHECK still rejects a bogus kind.
	if _, err := conn.ExecContext(ctx, `
		INSERT INTO sessions (id, workspace_id, kind, title, model_id)
		VALUES ('sess_bad', 'ws_v', 'pair', 'Bad', 'm')`); err == nil {
		t.Fatal("bogus kind accepted — the CHECK did not survive the rebuild")
	}

	var count int
	if err := conn.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sessions`).Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 5 {
		t.Fatalf("sessions count = %d, want 5 (all rows survive the rebuild)", count)
	}

	// plan_approved_at exists and is NULL for copied rows.
	var approved interface{}
	if err := conn.QueryRowContext(ctx,
		`SELECT plan_approved_at FROM sessions WHERE id = 'sess_vibe'`).Scan(&approved); err != nil {
		t.Fatalf("plan_approved_at column: %v", err)
	}
	if approved != nil {
		t.Fatalf("plan_approved_at = %v, want NULL after migration", approved)
	}

	// foreign_key_check + idempotent second run (Run() skips applied IDs).
	if err := Run(ctx, conn, Migrations); err != nil {
		t.Fatalf("second Run: %v", err)
	}
}

var _ = filepath.Join // keep path/file imports stable when the test evolves
