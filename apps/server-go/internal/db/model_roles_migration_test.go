package db

import (
	"context"
	"testing"
)

// TestModelRolesMigrationPreservesLegacySessions covers migration 026: it adds
// a nullable column only, so pre-existing sessions (roles off) survive
// untouched with model_roles_json = NULL.
func TestModelRolesMigrationPreservesLegacySessions(t *testing.T) {
	conn := openTestDB(t)
	ctx := context.Background()
	idx := migrationIndex(t, "026_add_session_model_roles")
	if err := Run(ctx, conn, Migrations[:idx]); err != nil {
		t.Fatalf("pre-026 migrations: %v", err)
	}
	if _, err := conn.ExecContext(ctx, `
		INSERT INTO sessions (id, workspace_id, kind, provider_id, title, model_id, mode)
		VALUES ('sess_legacy_a', NULL, 'chat', 'prov_climin', 'Old chat', 'climin/code-fast', 'chat')`); err != nil {
		t.Fatalf("seed legacy session: %v", err)
	}
	if err := Run(ctx, conn, Migrations); err != nil {
		t.Fatalf("full migrations: %v", err)
	}
	var count int
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM sessions WHERE id = 'sess_legacy_a'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("legacy session count = %d, %v", count, err)
	}
	var roles *string
	if err := conn.QueryRowContext(ctx, `SELECT model_roles_json FROM sessions WHERE id = 'sess_legacy_a'`).Scan(&roles); err != nil {
		t.Fatalf("read model_roles_json: %v", err)
	}
	if roles != nil {
		t.Fatalf("legacy model_roles_json = %v, want NULL", *roles)
	}
	// The new column is writable and round-trips through the query layer.
	if _, err := conn.ExecContext(ctx, `UPDATE sessions SET model_roles_json = ? WHERE id = 'sess_legacy_a'`,
		`{"orchestrator":{"provider_id":"prov_climin","model_id":"climin/code-fast"}}`); err != nil {
		t.Fatalf("update model_roles_json: %v", err)
	}
	q := NewQueries(conn)
	sess, err := q.GetSession(ctx, "sess_legacy_a")
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if sess.ModelRolesJSON == nil || *sess.ModelRolesJSON == "" {
		t.Fatalf("model_roles_json not read back: %v", sess.ModelRolesJSON)
	}
}
