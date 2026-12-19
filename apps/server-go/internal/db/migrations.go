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
// docs/DATABASE.md are added here in later tasks (P1.2, P3.6, P5.1, ...).
// Keep IDs zero-padded and strictly increasing: 001_..., 002_..., ...
var Migrations = []Migration{}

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
