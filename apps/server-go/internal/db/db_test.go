package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	conn, err := Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func TestOpenAppliesPragmas(t *testing.T) {
	conn := openTestDB(t)
	ctx := context.Background()

	var mode string
	if err := conn.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil {
		t.Fatalf("journal_mode: %v", err)
	}
	if mode != "wal" {
		t.Fatalf("journal_mode = %q, want wal", mode)
	}

	var fk int
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk); err != nil {
		t.Fatalf("foreign_keys: %v", err)
	}
	if fk != 1 {
		t.Fatalf("foreign_keys = %d, want 1", fk)
	}

	var busy int
	if err := conn.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&busy); err != nil {
		t.Fatalf("busy_timeout: %v", err)
	}
	if busy != 5000 {
		t.Fatalf("busy_timeout = %d, want 5000", busy)
	}
}

func TestRunAppliesAndIsIdempotent(t *testing.T) {
	conn := openTestDB(t)
	ctx := context.Background()

	migrations := []Migration{
		{ID: "001_create_widgets", SQL: `CREATE TABLE IF NOT EXISTS widgets (id TEXT PRIMARY KEY, name TEXT NOT NULL)`},
		{ID: "002_index_widgets", SQL: `CREATE INDEX IF NOT EXISTS idx_widgets_name ON widgets(name)`},
	}

	if err := Run(ctx, conn, migrations); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	// Second run must be a no-op (already applied).
	if err := Run(ctx, conn, migrations); err != nil {
		t.Fatalf("second Run: %v", err)
	}

	var count int
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 2 {
		t.Fatalf("schema_migrations count = %d, want 2", count)
	}

	if _, err := conn.ExecContext(ctx, `INSERT INTO widgets (id, name) VALUES ('w1', 'one')`); err != nil {
		t.Fatalf("insert widget: %v", err)
	}
}

func TestRunRollsBackFailedMigration(t *testing.T) {
	conn := openTestDB(t)
	ctx := context.Background()

	migrations := []Migration{
		{ID: "001_bad", SQL: `CREATE TABLE broken (id TEXT PRIMARY KEY); THIS IS NOT SQL;`},
	}
	if err := Run(ctx, conn, migrations); err == nil {
		t.Fatal("expected error from invalid SQL")
	}

	var count int
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 0 {
		t.Fatalf("schema_migrations count = %d, want 0 (failed migration must roll back)", count)
	}

	var exists int
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='broken'`).Scan(&exists); err != nil {
		t.Fatalf("sqlite_master: %v", err)
	}
	if exists != 0 {
		t.Fatalf("broken table exists after failed migration")
	}
}

func TestRunForeignKeysEnforced(t *testing.T) {
	conn := openTestDB(t)
	ctx := context.Background()

	migrations := []Migration{
		{ID: "001_parent_child", SQL: `
			CREATE TABLE IF NOT EXISTS parents (id TEXT PRIMARY KEY);
			CREATE TABLE IF NOT EXISTS children (
				id TEXT PRIMARY KEY,
				parent_id TEXT NOT NULL REFERENCES parents(id) ON DELETE CASCADE
			);`},
	}
	if err := Run(ctx, conn, migrations); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if _, err := conn.ExecContext(ctx, `INSERT INTO children (id, parent_id) VALUES ('c1', 'missing')`); err == nil {
		t.Fatal("expected foreign key violation")
	}
}
