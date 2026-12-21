package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
)

// migrationIndex returns the index of the named migration in Migrations.
func migrationIndex(t *testing.T, id string) int {
	t.Helper()
	for i, m := range Migrations {
		if m.ID == id {
			return i
		}
	}
	t.Fatalf("migration %s not found", id)
	return -1
}

// forceSeed creates a workspace, one Force run and the major, captain + two
// private sessions and members used by the Force query and constraint tests.
func forceSeed(t *testing.T, q *Queries) {
	t.Helper()
	ctx := context.Background()
	if err := q.CreateWorkspace(ctx, &Workspace{ID: "ws_1", Name: "app", Slug: "app", LocalPath: "/home/u/app"}); err != nil {
		t.Fatalf("workspace: %v", err)
	}
	if err := q.CreateForceRun(ctx, &ForceRun{ID: "fr_1", WorkspaceID: "ws_1", Title: "Docs polish", Goal: "Tighten README"}); err != nil {
		t.Fatalf("force run: %v", err)
	}
	for _, m := range []struct {
		id, session, name, role, title, branch, worktree string
	}{
		{"fm_major", "sess_major", "major", "major", "Major", "", ""},
		{"fm_captain", "sess_captain", "captain", "captain", "Captain", "", ""},
		{"fm_p1", "sess_p1", "private-1", "private", "private-1", "vibe/force-fr_1/private-1", "/data/force/fr_1/worktrees/private-1"},
		{"fm_p2", "sess_p2", "private-2", "private", "private-2", "vibe/force-fr_1/private-2", "/data/force/fr_1/worktrees/private-2"},
	} {
		sess := &Session{
			ID: m.session, WorkspaceID: strPtr("ws_1"), Kind: "force", ForceRunID: strPtr("fr_1"),
			ForceRole: strPtr(m.role), Title: m.title, ModelID: "climin/code-fast", Mode: "force",
		}
		if m.role == "private" {
			sess.BranchName = strPtr(m.branch)
			sess.WorktreePath = strPtr(m.worktree)
		}
		if err := q.CreateSession(ctx, sess); err != nil {
			t.Fatalf("session %s: %v", m.session, err)
		}
		member := &ForceMember{ID: m.id, ForceRunID: "fr_1", SessionID: m.session, Name: m.name, Role: m.role}
		if m.role == "private" {
			member.BranchName = strPtr(m.branch)
			member.WorktreePath = strPtr(m.worktree)
		}
		if err := q.CreateForceMember(ctx, member); err != nil {
			t.Fatalf("member %s: %v", m.id, err)
		}
	}
	run, err := q.GetForceRun(ctx, "fr_1")
	if err != nil {
		t.Fatalf("get force run: %v", err)
	}
	run.CoordinatorSessionID = strPtr("sess_major")
	if err := q.UpdateForceRun(ctx, run); err != nil {
		t.Fatalf("link major session: %v", err)
	}
}

func tableColumns(t *testing.T, conn *sql.DB, table string) map[string]bool {
	t.Helper()
	rows, err := conn.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		t.Fatalf("table_info(%s): %v", table, err)
	}
	defer rows.Close()
	cols := make(map[string]bool)
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			t.Fatalf("scan table_info(%s): %v", table, err)
		}
		cols[name] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("table_info(%s): %v", table, err)
	}
	return cols
}

func assertNoFKViolations(t *testing.T, conn *sql.DB) {
	t.Helper()
	rows, err := conn.Query(`PRAGMA foreign_key_check`)
	if err != nil {
		t.Fatalf("foreign_key_check: %v", err)
	}
	defer rows.Close()
	if rows.Next() {
		var table, parent string
		var rowid sql.NullInt64
		var fkid int
		_ = rows.Scan(&table, &rowid, &parent, &fkid)
		t.Fatalf("foreign_key_check violation: %s rowid=%v -> %s (fk %d)", table, rowid, parent, fkid)
	}
}

func TestForceMigrationSchema(t *testing.T) {
	conn, _ := migratedDB(t)
	ctx := context.Background()

	for _, table := range []string{"force_runs", "force_members", "force_board", "force_tasks"} {
		var n int
		if err := conn.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&n); err != nil {
			t.Fatalf("sqlite_master: %v", err)
		}
		if n != 1 {
			t.Fatalf("table %s missing", table)
		}
	}

	// Session/run extensions.
	sessionCols := tableColumns(t, conn, "sessions")
	for _, col := range []string{"force_run_id", "force_role", "branch_name", "worktree_path"} {
		if !sessionCols[col] {
			t.Fatalf("sessions.%s missing", col)
		}
	}
	if !tableColumns(t, conn, "runs")["force_run_id"] {
		t.Fatal("runs.force_run_id missing")
	}
	// Force tool names, approval_status and sandbox_layer are already part of
	// tool_calls since 007_create_tool_calls.
	toolCols := tableColumns(t, conn, "tool_calls")
	for _, col := range []string{"approval_status", "sandbox_layer"} {
		if !toolCols[col] {
			t.Fatalf("tool_calls.%s missing", col)
		}
	}

	// Every Force index exists (including the ones recreated by the rebuilds).
	for _, index := range []string{
		"idx_force_runs_workspace_created", "idx_force_members_run",
		"idx_force_board_run_seq", "idx_force_board_run_channel",
		"idx_force_tasks_run_status", "idx_force_tasks_claimed_by",
		"idx_sessions_force_run", "idx_sessions_workspace_active",
		"idx_sessions_kind_activity", "idx_sessions_title", "idx_sessions_parent",
		"idx_runs_force_run", "idx_runs_session_created",
	} {
		var n int
		if err := conn.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name=?`, index).Scan(&n); err != nil {
			t.Fatalf("sqlite_master: %v", err)
		}
		if n != 1 {
			t.Fatalf("index %s missing", index)
		}
	}

	// Rebuild migrations restore foreign-key enforcement on the connection.
	var fk int
	if err := conn.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil {
		t.Fatalf("PRAGMA foreign_keys: %v", err)
	}
	if fk != 1 {
		t.Fatalf("foreign_keys = %d after rebuild migration, want 1", fk)
	}
	assertNoFKViolations(t, conn)

	// Migration 017 added the verdict column and rebuilt the rank tables.
	if !tableColumns(t, conn, "force_runs")["verdict"] {
		t.Fatal("force_runs.verdict missing")
	}

	// Migrations 016 and 017 are recorded once; a second Run is a no-op.
	for _, id := range []string{"016_create_force_tables", "017_force_ranks_and_verifier"} {
		var applied int
		if err := conn.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM schema_migrations WHERE id = ?`, id).Scan(&applied); err != nil {
			t.Fatalf("schema_migrations: %v", err)
		}
		if applied != 1 {
			t.Fatalf("%s recorded %d times, want 1", id, applied)
		}
	}
	if err := Run(ctx, conn, Migrations); err != nil {
		t.Fatalf("second Run: %v", err)
	}
}

func TestForceMigrationRebuildPreservesExistingData(t *testing.T) {
	conn := openTestDB(t)
	ctx := context.Background()
	// Apply everything before the Force migration (001–015).
	if err := Run(ctx, conn, Migrations[:migrationIndex(t, "016_create_force_tables")]); err != nil {
		t.Fatalf("Run pre-force migrations: %v", err)
	}
	// Raw SQL: the queries below always write the Force columns added by 016.
	seed := []string{
		`INSERT INTO workspaces (id, name, slug, local_path) VALUES ('ws_old', 'old', 'old', '/home/u/old')`,
		`INSERT INTO sessions (id, workspace_id, kind, title, model_id, mode) VALUES ('sess_old', 'ws_old', 'code', 'Old', 'm', 'build')`,
		`INSERT INTO sessions (id, kind, title, model_id, mode, parent_session_id) VALUES ('sess_cont', 'chat', 'Cont', 'm', 'chat', 'sess_old')`,
		`INSERT INTO messages (id, session_id, role, content) VALUES ('msg_old', 'sess_old', 'user', 'needle in the haystack')`,
		`INSERT INTO runs (id, session_id, model_id) VALUES ('run_old', 'sess_old', 'm')`,
		`INSERT INTO tool_calls (id, run_id, tool_name, args_json) VALUES ('tc_old', 'run_old', 'read_file', '{}')`,
		`INSERT INTO approval_grants (id, session_id, tool_name, resource_pattern) VALUES ('ag_old', 'sess_old', 'run_command', 'git *')`,
		`INSERT INTO turn_snapshots (id, workspace_id, session_id, run_id, snapshot_ref, base_head) VALUES ('ts_old', 'ws_old', 'sess_old', 'run_old', 'tree1', 'head1')`,
		`INSERT INTO pull_requests (id, workspace_id, session_id, branch_name, commit_sha, title) VALUES ('pr_old', 'ws_old', 'sess_old', 'vibe/old', 'abc', 'Old PR')`,
		`INSERT INTO attachments (id, session_id, workspace_id, original_name, media_type, size_bytes, kind, storage_key) VALUES ('att_old', 'sess_old', 'ws_old', 'a.txt', 'text/plain', 3, 'text', 'sess_old/att_old')`,
	}
	for _, stmt := range seed {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("seed %q: %v", stmt, err)
		}
	}
	q := NewQueries(conn)

	// Apply the Force migration (table rebuilds of sessions and runs).
	if err := Run(ctx, conn, Migrations); err != nil {
		t.Fatalf("Run force migration: %v", err)
	}

	// Rows survive the rebuild with the new Force columns NULL.
	got, err := q.GetSession(ctx, "sess_old")
	if err != nil {
		t.Fatalf("GetSession after rebuild: %v", err)
	}
	if got.Title != "Old" || got.ForceRunID != nil || got.ForceRole != nil || got.BranchName != nil || got.WorktreePath != nil {
		t.Fatalf("rebuilt session = %+v", got)
	}
	cont, err := q.GetSession(ctx, "sess_cont")
	if err != nil || cont.ParentSessionID == nil || *cont.ParentSessionID != "sess_old" {
		t.Fatalf("continuation after rebuild = %+v, %v", cont, err)
	}
	run, err := q.GetRun(ctx, "run_old")
	if err != nil || run.SessionID != "sess_old" || run.ForceRunID != nil {
		t.Fatalf("run after rebuild = %+v, %v", run, err)
	}
	if tcs, err := q.ListToolCalls(ctx, "run_old"); err != nil || len(tcs) != 1 {
		t.Fatalf("tool calls after rebuild = %+v, %v", tcs, err)
	}
	if grants, err := q.ListApprovalGrants(ctx, "sess_old"); err != nil || len(grants) != 1 {
		t.Fatalf("approval grants after rebuild = %+v, %v", grants, err)
	}
	if snaps, err := q.ListTurnSnapshots(ctx, "sess_old"); err != nil || len(snaps) != 1 {
		t.Fatalf("turn snapshots after rebuild = %+v, %v", snaps, err)
	}
	if prs, _, err := q.ListPullRequests(ctx, "ws_old", ListParams{}, ""); err != nil || len(prs) != 1 {
		t.Fatalf("pull requests after rebuild = %+v, %v", prs, err)
	}
	if atts, _, err := q.ListAttachments(ctx, "sess_old", ListParams{}); err != nil || len(atts) != 1 {
		t.Fatalf("attachments after rebuild = %+v, %v", atts, err)
	}
	// The FTS index still finds the old message (triggers reference messages).
	hits, _, err := q.SearchMessages(ctx, BuildFTSQuery("needle"), SearchMessagesFilter{}, ListParams{})
	if err != nil || len(hits) != 1 || hits[0].MessageID != "msg_old" {
		t.Fatalf("FTS search after rebuild = %+v, %v", hits, err)
	}
	// Cascades still work through the rebuilt tables.
	if err := q.CreateForceRun(ctx, &ForceRun{ID: "fr_new", WorkspaceID: "ws_old", Title: "New", Goal: "G"}); err != nil {
		t.Fatalf("force run after rebuild: %v", err)
	}
	if err := q.CreateRun(ctx, &RunRecord{ID: "run_force", SessionID: "sess_old", ForceRunID: strPtr("fr_new"), ModelID: "m"}); err != nil {
		t.Fatalf("run with force_run_id: %v", err)
	}
	if _, err := conn.ExecContext(ctx, `DELETE FROM runs WHERE id = 'run_old'`); err != nil {
		t.Fatalf("delete old run: %v", err)
	}
	if tcs, err := q.ListToolCalls(ctx, "run_old"); err != nil || len(tcs) != 0 {
		t.Fatalf("tool calls after run delete = %+v, %v (cascade broken by rebuild)", tcs, err)
	}
	assertNoFKViolations(t, conn)
}

func TestForceCheckConstraints(t *testing.T) {
	conn, q := migratedDB(t)
	ctx := context.Background()
	forceSeed(t, q)
	// A spare session for foreign-key cases that must not trip the session_id UNIQUE.
	if _, err := conn.ExecContext(ctx,
		`INSERT INTO sessions (id, workspace_id, kind, model_id, mode) VALUES ('sess_c2', 'ws_1', 'code', 'm', 'build')`); err != nil {
		t.Fatalf("spare session: %v", err)
	}

	// Baseline: the seeded rows satisfy every constraint.
	assertNoFKViolations(t, conn)

	bad := []struct {
		name string
		sql  string
		want string
	}{
		{"member role old worker", `INSERT INTO force_members (id, force_run_id, session_id, name, role, branch_name, worktree_path) VALUES ('x', 'fr_1', 'sess_extra', 'worker-9', 'worker', 'b', 'w')`, "CHECK constraint failed"},
		{"member role old coordinator", `INSERT INTO force_members (id, force_run_id, session_id, name, role) VALUES ('x', 'fr_1', 'sess_extra', 'coordinator', 'coordinator')`, "CHECK constraint failed"},
		{"member role unknown", `INSERT INTO force_members (id, force_run_id, session_id, name, role) VALUES ('x', 'fr_1', 'sess_extra', 'lead', 'lead')`, "CHECK constraint failed"},
		{"member status", `INSERT INTO force_members (id, force_run_id, session_id, name, role, status, branch_name, worktree_path) VALUES ('x', 'fr_1', 'sess_major', 'private-9', 'private', 'bogus', 'b', 'w')`, "CHECK constraint failed"},
		{"private without branch", `INSERT INTO force_members (id, force_run_id, session_id, name, role) VALUES ('x', 'fr_1', 'sess_major', 'private-9', 'private')`, "CHECK constraint failed"},
		{"private without worktree", `INSERT INTO force_members (id, force_run_id, session_id, name, role, branch_name) VALUES ('x', 'fr_1', 'sess_major', 'private-9', 'private', 'b')`, "CHECK constraint failed"},
		{"member name duplicate", `INSERT INTO force_members (id, force_run_id, session_id, name, role) VALUES ('x', 'fr_1', 'sess_major', 'major', 'major')`, "UNIQUE constraint failed"},
		{"member session duplicate", `INSERT INTO force_members (id, force_run_id, session_id, name, role, branch_name, worktree_path) VALUES ('x', 'fr_1', 'sess_p1', 'private-9', 'private', 'b', 'w')`, "UNIQUE constraint failed"},
		{"member missing run", `INSERT INTO force_members (id, force_run_id, session_id, name, role) VALUES ('x', 'fr_missing', 'sess_c2', 'captain', 'captain')`, "FOREIGN KEY constraint failed"},
		{"run status", `INSERT INTO force_runs (id, workspace_id, title, goal, status) VALUES ('fr_x', 'ws_1', 't', 'g', 'paused')`, "CHECK constraint failed"},
		{"run verdict", `INSERT INTO force_runs (id, workspace_id, title, goal, verdict) VALUES ('fr_x', 'ws_1', 't', 'g', 'maybe')`, "CHECK constraint failed"},
		{"run worker_count 0", `INSERT INTO force_runs (id, workspace_id, title, goal, worker_count) VALUES ('fr_x', 'ws_1', 't', 'g', 0)`, "CHECK constraint failed"},
		{"run worker_count 9", `INSERT INTO force_runs (id, workspace_id, title, goal, worker_count) VALUES ('fr_x', 'ws_1', 't', 'g', 9)`, "CHECK constraint failed"},
		{"run max_turns 0", `INSERT INTO force_runs (id, workspace_id, title, goal, max_turns_per_worker) VALUES ('fr_x', 'ws_1', 't', 'g', 0)`, "CHECK constraint failed"},
		{"run wall_clock 0", `INSERT INTO force_runs (id, workspace_id, title, goal, wall_clock_seconds) VALUES ('fr_x', 'ws_1', 't', 'g', 0)`, "CHECK constraint failed"},
		{"run tokens_used negative", `INSERT INTO force_runs (id, workspace_id, title, goal, tokens_used) VALUES ('fr_x', 'ws_1', 't', 'g', -1)`, "CHECK constraint failed"},
		{"run missing workspace", `INSERT INTO force_runs (id, workspace_id, title, goal) VALUES ('fr_x', 'ws_missing', 't', 'g')`, "FOREIGN KEY constraint failed"},
		{"board channel", `INSERT INTO force_board (id, force_run_id, seq, agent, channel, text) VALUES ('fb_x', 'fr_1', 1, 'user', 'SIDEBAR', 'hi')`, "CHECK constraint failed"},
		{"board seq zero", `INSERT INTO force_board (id, force_run_id, seq, agent, text) VALUES ('fb_x', 'fr_1', 0, 'user', 'hi')`, "CHECK constraint failed"},
		{"task status", `INSERT INTO force_tasks (id, force_run_id, title, status) VALUES ('ft_x', 'fr_1', 't', 'blocked')`, "CHECK constraint failed"},
		{"task missing run", `INSERT INTO force_tasks (id, force_run_id, title) VALUES ('ft_x', 'fr_missing', 't')`, "FOREIGN KEY constraint failed"},
		{"task missing claimer", `INSERT INTO force_tasks (id, force_run_id, title, status, claimed_by_member_id) VALUES ('ft_x', 'fr_1', 't', 'claimed', 'fm_missing')`, "FOREIGN KEY constraint failed"},
		{"run token_ceiling negative", `INSERT INTO force_runs (id, workspace_id, title, goal, token_ceiling) VALUES ('fr_y', 'ws_1', 't', 'g', -1)`, "CHECK constraint failed"},
		{"session force_role", `INSERT INTO sessions (id, workspace_id, kind, force_run_id, force_role, model_id, mode) VALUES ('sess_x', 'ws_1', 'force', 'fr_1', 'admin', 'm', 'force')`, "CHECK constraint failed"},
		{"session kind force without force_run_id", `INSERT INTO sessions (id, workspace_id, kind, model_id, mode) VALUES ('sess_x', 'ws_1', 'force', 'm', 'force')`, "CHECK constraint failed"},
		{"session force_run_id missing run", `INSERT INTO sessions (id, workspace_id, kind, force_run_id, model_id, mode) VALUES ('sess_x', 'ws_1', 'code', 'fr_missing', 'm', 'build')`, "FOREIGN KEY constraint failed"},
		{"run force_run_id missing run", `INSERT INTO runs (id, session_id, force_run_id, model_id) VALUES ('run_x', 'sess_c', 'fr_missing', 'm')`, "FOREIGN KEY constraint failed"},
		{"tool_calls unknown tool", `INSERT INTO tool_calls (id, run_id, tool_name, args_json) VALUES ('tc_x', 'run_missing', 'delete_everything', '{}')`, "CHECK constraint failed"},
	}
	for _, tc := range bad {
		if _, err := conn.ExecContext(ctx, tc.sql); err == nil {
			t.Fatalf("%s: expected error containing %q, got nil", tc.name, tc.want)
		} else if !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: error = %v, want %q", tc.name, err, tc.want)
		}
	}

	// Valid inserts the constraints must accept.
	good := []struct {
		name string
		sql  string
	}{
		{"major without branch", `INSERT INTO sessions (id, workspace_id, kind, force_run_id, force_role, model_id, mode) VALUES ('sess_c3', 'ws_1', 'force', 'fr_1', 'major', 'm', 'force')`},
		{"private session", `INSERT INTO sessions (id, workspace_id, kind, force_run_id, force_role, model_id, mode) VALUES ('sess_c4', 'ws_1', 'force', 'fr_1', 'private', 'm', 'force')`},

		{"private with branch and worktree", `INSERT INTO force_members (id, force_run_id, session_id, name, role, branch_name, worktree_path) VALUES ('fm_c2', 'fr_1', 'sess_c4', 'private-9', 'private', 'vibe/force-fr_1/private-9', '/data/w9')`},
		{"board entry defaults", `INSERT INTO force_board (id, force_run_id, seq, agent, text) VALUES ('fb_ok', 'fr_1', 1, 'user', 'hi')`},
		{"task open", `INSERT INTO force_tasks (id, force_run_id, title) VALUES ('ft_ok', 'fr_1', 'Do it')`},
		{"force tool call", `INSERT INTO runs (id, session_id, model_id) VALUES ('run_ok', 'sess_p1', 'm')`},
		{"run token_ceiling 0 = unlimited", `INSERT INTO force_runs (id, workspace_id, title, goal, token_ceiling) VALUES ('fr_z', 'ws_1', 't', 'g', 0)`},
	}
	for _, tc := range good {
		if _, err := conn.ExecContext(ctx, tc.sql); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
	}
	for _, tool := range []string{"board_post", "board_read", "force_wait", "task_claim", "task_complete", "branch_diff", "verify_report"} {
		if _, err := conn.ExecContext(ctx,
			`INSERT INTO tool_calls (id, run_id, tool_name, args_json) VALUES (?, 'run_ok', ?, '{}')`,
			"tc_"+tool, tool); err != nil {
			t.Fatalf("force tool %s rejected: %v", tool, err)
		}
	}
	// The default channel and mentions_json land as documented.
	var channel, mentions string
	if err := conn.QueryRowContext(ctx, `SELECT channel, mentions_json FROM force_board WHERE id = 'fb_ok'`).Scan(&channel, &mentions); err != nil {
		t.Fatalf("board defaults: %v", err)
	}
	if channel != "DEFAULT" || mentions != "[]" {
		t.Fatalf("board defaults = %q/%q", channel, mentions)
	}
	// Unique board sequence per run.
	if _, err := conn.ExecContext(ctx, `INSERT INTO force_board (id, force_run_id, seq, agent, text) VALUES ('fb_dup', 'fr_1', 1, 'user', 'again')`); err == nil || !strings.Contains(err.Error(), "UNIQUE constraint failed") {
		t.Fatalf("duplicate board seq error = %v", err)
	}
	assertNoFKViolations(t, conn)

	// Cascade: deleting a member session removes the member; deleting the run
	// cascades members, board and tasks.
	if _, err := conn.ExecContext(ctx, `DELETE FROM sessions WHERE id = 'sess_p2'`); err != nil {
		t.Fatalf("delete private session: %v", err)
	}
	if _, err := q.GetForceMember(ctx, "fm_p2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("member after session delete = %v, want ErrNotFound", err)
	}
	if _, err := conn.ExecContext(ctx, `DELETE FROM sessions WHERE force_run_id = 'fr_1'`); err != nil {
		t.Fatalf("delete force sessions: %v", err)
	}
	if _, err := conn.ExecContext(ctx, `DELETE FROM force_runs WHERE id = 'fr_1'`); err != nil {
		t.Fatalf("delete force run: %v", err)
	}
	for _, table := range []string{"force_members", "force_board", "force_tasks"} {
		var n int
		if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE force_run_id = 'fr_1'`).Scan(&n); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if n != 0 {
			t.Fatalf("%s still has %d rows after force run delete", table, n)
		}
	}
	assertNoFKViolations(t, conn)
}

func TestForceRunQueries(t *testing.T) {
	_, q := migratedDB(t)
	ctx := context.Background()
	if err := q.CreateWorkspace(ctx, &Workspace{ID: "ws_1", Name: "app", Slug: "app", LocalPath: "/home/u/app"}); err != nil {
		t.Fatalf("workspace: %v", err)
	}
	run := &ForceRun{ID: "fr_1", WorkspaceID: "ws_1", Title: "Docs", Goal: "Fix docs"}
	if err := q.CreateForceRun(ctx, run); err != nil {
		t.Fatalf("CreateForceRun: %v", err)
	}
	got, err := q.GetForceRun(ctx, "fr_1")
	if err != nil {
		t.Fatalf("GetForceRun: %v", err)
	}
	if got.Status != "planning" || got.WorkerCount != 3 || got.MaxTurnsPerWorker != 20 ||
		got.WallClockSeconds != 1800 || got.TokenCeiling != 0 || got.DeletedAt != nil ||
		got.StartedAt != nil || got.FinishedAt != nil || got.Verdict != nil {
		t.Fatalf("defaults = %+v", got)
	}
	if updatedAt, err := q.SetForceRunVerdict(ctx, "fr_1", "pass"); err != nil || updatedAt == "" {
		t.Fatalf("SetForceRunVerdict = %q, %v", updatedAt, err)
	}
	if got, _ = q.GetForceRun(ctx, "fr_1"); got.Verdict == nil || *got.Verdict != "pass" {
		t.Fatalf("verdict after SetForceRunVerdict = %+v", got)
	}
	if _, err := q.SetForceRunVerdict(ctx, "fr_missing", "fail"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetForceRunVerdict missing = %v, want ErrNotFound", err)
	}

	// Update lifecycle + totals, then add usage atomically.
	got.Status = "running"
	got.StartedAt = strPtr("2026-12-19T12:00:05.000Z")
	got.WorkerCount = 2
	if err := q.UpdateForceRun(ctx, got); err != nil {
		t.Fatalf("UpdateForceRun: %v", err)
	}
	if err := q.AddForceRunUsage(ctx, "fr_1", 1500, 0.25); err != nil {
		t.Fatalf("AddForceRunUsage: %v", err)
	}
	if err := q.AddForceRunUsage(ctx, "fr_1", 500, 0.5); err != nil {
		t.Fatalf("AddForceRunUsage: %v", err)
	}
	got, _ = q.GetForceRun(ctx, "fr_1")
	if got.Status != "running" || got.TokensUsed != 2000 || got.CostUSD != 0.75 || *got.StartedAt != "2026-12-19T12:00:05.000Z" {
		t.Fatalf("after update = %+v", got)
	}
	if err := q.AddForceRunUsage(ctx, "fr_missing", 1, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("AddForceRunUsage missing = %v, want ErrNotFound", err)
	}

	// List with filters and cursor pagination.
	for _, id := range []string{"fr_2", "fr_3"} {
		if err := q.CreateForceRun(ctx, &ForceRun{ID: id, WorkspaceID: "ws_1", Title: id, Goal: "g", Status: "completed"}); err != nil {
			t.Fatalf("create %s: %v", id, err)
		}
	}
	all, next, err := q.ListForceRuns(ctx, ListParams{Limit: 2}, ForceRunFilter{WorkspaceID: "ws_1"})
	if err != nil || len(all) != 2 || next == nil {
		t.Fatalf("page 1 = %+v next=%v err=%v", all, next, err)
	}
	page2, next2, err := q.ListForceRuns(ctx, ListParams{Limit: 2, Cursor: *next}, ForceRunFilter{WorkspaceID: "ws_1"})
	if err != nil || len(page2) != 1 || next2 != nil {
		t.Fatalf("page 2 = %+v next=%v err=%v", page2, next2, err)
	}
	seen := map[string]bool{}
	for _, r := range append(all, page2...) {
		seen[r.ID] = true
	}
	if len(seen) != 3 {
		t.Fatalf("paged runs = %v", seen)
	}
	running, _, err := q.ListForceRuns(ctx, ListParams{}, ForceRunFilter{WorkspaceID: "ws_1", Status: "running"})
	if err != nil || len(running) != 1 || running[0].ID != "fr_1" {
		t.Fatalf("status filter = %+v, %v", running, err)
	}
	if _, _, err := q.ListForceRuns(ctx, ListParams{Cursor: "!!"}, ForceRunFilter{}); !errors.Is(err, ErrInvalidCursor) {
		t.Fatalf("bad cursor = %v, want ErrInvalidCursor", err)
	}

	// Soft delete hides the run from reads and blocks updates.
	deletedAt, err := q.SoftDeleteForceRun(ctx, "fr_2")
	if err != nil || deletedAt == "" {
		t.Fatalf("SoftDeleteForceRun = %q, %v", deletedAt, err)
	}
	if _, err := q.GetForceRun(ctx, "fr_2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetForceRun deleted = %v, want ErrNotFound", err)
	}
	if _, err := q.SoftDeleteForceRun(ctx, "fr_2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second soft delete = %v, want ErrNotFound", err)
	}
	listed, _, _ := q.ListForceRuns(ctx, ListParams{}, ForceRunFilter{WorkspaceID: "ws_1"})
	if len(listed) != 2 {
		t.Fatalf("listed after soft delete = %d, want 2", len(listed))
	}
	got.Status = "stopped"
	if err := q.UpdateForceRun(ctx, got); err != nil {
		t.Fatalf("UpdateForceRun: %v", err)
	}
}

func TestForceMemberBoardAndTaskQueries(t *testing.T) {
	conn, q := migratedDB(t)
	ctx := context.Background()
	forceSeed(t, q)

	members, err := q.ListForceMembers(ctx, "fr_1")
	if err != nil {
		t.Fatalf("ListForceMembers: %v", err)
	}
	if len(members) != 4 || members[0].Name != "major" || members[1].Name != "captain" || members[2].Name != "private-1" || members[3].Name != "private-2" {
		t.Fatalf("roster = %+v", members)
	}
	if members[0].Role != "major" || members[1].Role != "captain" || members[2].Role != "private" || members[3].Role != "private" {
		t.Fatalf("roles = %+v", members)
	}
	if members[0].BranchName != nil || members[0].WorktreePath != nil || members[1].BranchName != nil || members[1].WorktreePath != nil {
		t.Fatalf("major/captain must not have a branch or worktree: %+v", members[:2])
	}
	if members[2].BranchName == nil || *members[2].BranchName != "vibe/force-fr_1/private-1" {
		t.Fatalf("member branch/worktree = %+v", members[2])
	}
	if members[0].Status != "idle" || members[0].TurnsUsed != 0 || members[0].TokensUsed != 0 {
		t.Fatalf("member defaults = %+v", members[0])
	}
	bySession, err := q.GetForceMemberBySession(ctx, "sess_p1")
	if err != nil || bySession.ID != "fm_p1" {
		t.Fatalf("GetForceMemberBySession = %+v, %v", bySession, err)
	}

	m := members[2]
	m.Status = "working"
	m.ErrorCode = nil
	if err := q.UpdateForceMember(ctx, &m); err != nil {
		t.Fatalf("UpdateForceMember: %v", err)
	}
	if err := q.AddForceMemberUsage(ctx, "fm_p1", 1200, 0.25, 1); err != nil {
		t.Fatalf("AddForceMemberUsage: %v", err)
	}
	if err := q.AddForceMemberUsage(ctx, "fm_p1", 800, 0.5, 1); err != nil {
		t.Fatalf("AddForceMemberUsage: %v", err)
	}
	reloadedMember, err := q.GetForceMember(ctx, "fm_p1")
	if err != nil || reloadedMember.Status != "working" || reloadedMember.TokensUsed != 2000 || reloadedMember.CostUSD != 0.75 || reloadedMember.TurnsUsed != 2 {
		t.Fatalf("member after usage = %+v, %v", reloadedMember, err)
	}
	if err := q.AddForceMemberUsage(ctx, "fm_missing", 1, 0, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("AddForceMemberUsage missing = %v, want ErrNotFound", err)
	}

	// Board: monotonic sequence, defaults, filters and pagination.
	for i, text := range []string{"first", "second", "third", "fourth", "fifth"} {
		seq, err := q.NextForceBoardSeq(ctx, "fr_1")
		if err != nil {
			t.Fatalf("NextForceBoardSeq: %v", err)
		}
		if seq != i+1 {
			t.Fatalf("seq = %d, want %d", seq, i+1)
		}
		entry := &ForceBoardEntry{ID: "fb_" + string(rune('a'+i)), ForceRunID: "fr_1", Seq: seq, Agent: "private-1", Text: text}
		if i == 2 {
			entry.Agent = "major"
			entry.Channel = "TOPIC"
			entry.MentionsJSON = `["private-1"]`
		}
		if err := q.CreateForceBoardEntry(ctx, entry); err != nil {
			t.Fatalf("CreateForceBoardEntry: %v", err)
		}
	}
	entries, next, err := q.ListForceBoardEntries(ctx, "fr_1", ForceBoardFilter{}, ListParams{Limit: 2})
	if err != nil || len(entries) != 2 || entries[0].Seq != 1 || entries[1].Seq != 2 || next == nil {
		t.Fatalf("board page 1 = %+v next=%v err=%v", entries, next, err)
	}
	if entries[0].Channel != "DEFAULT" || entries[0].MentionsJSON != "[]" {
		t.Fatalf("board defaults = %+v", entries[0])
	}
	rest := []ForceBoardEntry{}
	cursor := *next
	for cursor != "" {
		page, n, err := q.ListForceBoardEntries(ctx, "fr_1", ForceBoardFilter{}, ListParams{Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatalf("board next page: %v", err)
		}
		rest = append(rest, page...)
		if n == nil {
			cursor = ""
		} else {
			cursor = *n
		}
	}
	if len(rest) != 3 || rest[0].Seq != 3 || rest[2].Seq != 5 {
		t.Fatalf("board rest = %+v", rest)
	}
	topic, _, err := q.ListForceBoardEntries(ctx, "fr_1", ForceBoardFilter{Channel: "TOPIC"}, ListParams{})
	if err != nil || len(topic) != 1 || topic[0].Seq != 3 {
		t.Fatalf("topic filter = %+v, %v", topic, err)
	}
	other, _, err := q.ListForceBoardEntries(ctx, "fr_1", ForceBoardFilter{Channel: "ALL"}, ListParams{})
	if err != nil || len(other) != 0 {
		t.Fatalf("empty channel filter = %+v, %v", other, err)
	}
	topic, _, err = q.ListForceBoardEntries(ctx, "fr_1", ForceBoardFilter{Channel: "TOPIC", Agent: "major"}, ListParams{})
	if err != nil || len(topic) != 1 || topic[0].Seq != 3 || topic[0].MentionsJSON != `["private-1"]` {
		t.Fatalf("topic filter = %+v, %v", topic, err)
	}
	since, _, err := q.ListForceBoardEntries(ctx, "fr_1", ForceBoardFilter{SinceSeq: 3}, ListParams{})
	if err != nil || len(since) != 2 || since[0].Seq != 4 {
		t.Fatalf("since_seq filter = %+v, %v", since, err)
	}
	if _, _, err := q.ListForceBoardEntries(ctx, "fr_1", ForceBoardFilter{}, ListParams{Cursor: "!!"}); !errors.Is(err, ErrInvalidCursor) {
		t.Fatalf("bad cursor = %v, want ErrInvalidCursor", err)
	}

	// Tasks: claim-once, complete by the claimer only.
	for _, id := range []string{"ft_1", "ft_2"} {
		if err := q.CreateForceTask(ctx, &ForceTask{ID: id, ForceRunID: "fr_1", Title: "Task " + id, Description: "details"}); err != nil {
			t.Fatalf("CreateForceTask %s: %v", id, err)
		}
	}
	tasks, err := q.ListForceTasks(ctx, "fr_1")
	if err != nil || len(tasks) != 2 || tasks[0].Status != "open" || tasks[0].ClaimedByMemberID != nil {
		t.Fatalf("tasks = %+v, %v", tasks, err)
	}
	claimed, err := q.ClaimForceTask(ctx, "ft_1", "fm_p1")
	if err != nil || claimed.Status != "claimed" || claimed.ClaimedByMemberID == nil || *claimed.ClaimedByMemberID != "fm_p1" {
		t.Fatalf("ClaimForceTask = %+v, %v", claimed, err)
	}
	if _, err := q.ClaimForceTask(ctx, "ft_1", "fm_p2"); !errors.Is(err, ErrConflict) {
		t.Fatalf("second claim = %v, want ErrConflict", err)
	}
	if _, err := q.ClaimForceTask(ctx, "ft_missing", "fm_p1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("claim missing = %v, want ErrNotFound", err)
	}
	if err := q.CompleteForceTask(ctx, "ft_1", "fm_p2", "done", strPtr("nope")); !errors.Is(err, ErrConflict) {
		t.Fatalf("complete by non-claimer = %v, want ErrConflict", err)
	}
	if err := q.CompleteForceTask(ctx, "ft_1", "fm_p1", "blocked", nil); err == nil {
		t.Fatal("CompleteForceTask with invalid status must error")
	}
	if err := q.CompleteForceTask(ctx, "ft_1", "fm_p1", "done", strPtr("Extracted retry client")); err != nil {
		t.Fatalf("CompleteForceTask: %v", err)
	}
	done, _ := q.GetForceTask(ctx, "ft_1")
	if done.Status != "done" || done.ResultSummary == nil || *done.ResultSummary != "Extracted retry client" {
		t.Fatalf("completed task = %+v", done)
	}
	if err := q.CompleteForceTask(ctx, "ft_missing", "fm_p1", "done", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("complete missing = %v, want ErrNotFound", err)
	}
	if err := q.CompleteForceTask(ctx, "ft_2", "fm_p1", "done", nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("complete open task = %v, want ErrConflict", err)
	}

	// Force runs link to their turns through runs.force_run_id.
	if err := q.CreateRun(ctx, &RunRecord{ID: "run_f", SessionID: "sess_p1", ForceRunID: strPtr("fr_1"), ModelID: "m"}); err != nil {
		t.Fatalf("CreateRun with force_run_id: %v", err)
	}
	runRec, err := q.GetRun(ctx, "run_f")
	if err != nil || runRec.ForceRunID == nil || *runRec.ForceRunID != "fr_1" {
		t.Fatalf("run force_run_id = %+v, %v", runRec, err)
	}
	var indexed int
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs WHERE force_run_id = 'fr_1'`).Scan(&indexed); err != nil || indexed != 1 {
		t.Fatalf("runs by force_run_id = %d, %v", indexed, err)
	}
}

func TestForceRanksMigrationConvertsExistingRuns(t *testing.T) {
	conn := openTestDB(t)
	ctx := context.Background()
	// Apply 001–016, seed a pre-ranks Force run (coordinator + worker-N), then apply 017.
	if err := Run(ctx, conn, Migrations[:migrationIndex(t, "017_force_ranks_and_verifier")]); err != nil {
		t.Fatalf("Run up to 016: %v", err)
	}
	seed := []string{
		`INSERT INTO workspaces (id, name, slug, local_path) VALUES ('ws_1', 'app', 'app', '/home/u/app')`,
		`INSERT INTO force_runs (id, workspace_id, coordinator_session_id, title, goal, status) VALUES ('fr_old', 'ws_1', NULL, 'Old run', 'Goal', 'completed')`,
		`INSERT INTO sessions (id, workspace_id, kind, force_run_id, force_role, title, model_id, mode) VALUES ('sess_c', 'ws_1', 'force', 'fr_old', 'coordinator', 'Coordinator', 'm', 'force')`,
		`INSERT INTO sessions (id, workspace_id, kind, force_run_id, force_role, branch_name, worktree_path, title, model_id, mode) VALUES ('sess_w1', 'ws_1', 'force', 'fr_old', 'worker', 'vibe/force-fr_old/worker-1', '/data/force/fr_old/worktrees/worker-1', 'worker-1', 'm', 'force')`,
		`UPDATE force_runs SET coordinator_session_id = 'sess_c' WHERE id = 'fr_old'`,
		`INSERT INTO force_members (id, force_run_id, session_id, name, role, status, branch_name, worktree_path) VALUES ('fm_c', 'fr_old', 'sess_c', 'coordinator', 'coordinator', 'done', NULL, NULL)`,
		`INSERT INTO force_members (id, force_run_id, session_id, name, role, status, branch_name, worktree_path) VALUES ('fm_w1', 'fr_old', 'sess_w1', 'worker-1', 'worker', 'done', 'vibe/force-fr_old/worker-1', '/data/force/fr_old/worktrees/worker-1')`,
		`INSERT INTO force_board (id, force_run_id, seq, agent, mentions_json, text) VALUES ('fb_1', 'fr_old', 1, 'worker-1', '["coordinator"]', '@coordinator wrote worker-1.txt')`,
		`INSERT INTO force_board (id, force_run_id, seq, agent, mentions_json, text) VALUES ('fb_2', 'fr_old', 2, 'coordinator', '["worker-1"]', 'Looks good')`,
		`INSERT INTO runs (id, session_id, force_run_id, model_id) VALUES ('run_old', 'sess_w1', 'fr_old', 'm')`,
		`INSERT INTO tool_calls (id, run_id, tool_name, args_json) VALUES ('tc_old', 'run_old', 'board_post', '{}')`,
	}
	for _, stmt := range seed {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("seed %q: %v", stmt, err)
		}
	}

	if err := Run(ctx, conn, Migrations); err != nil {
		t.Fatalf("Run 017: %v", err)
	}
	q := NewQueries(conn)

	members, err := q.ListForceMembers(ctx, "fr_old")
	if err != nil || len(members) != 2 {
		t.Fatalf("members = %+v, %v", members, err)
	}
	if members[0].Name != "major" || members[0].Role != "major" || members[0].Status != "done" {
		t.Fatalf("converted major = %+v", members[0])
	}
	if members[1].Name != "private-1" || members[1].Role != "private" || members[1].BranchName == nil || *members[1].BranchName != "vibe/force-fr_old/worker-1" {
		t.Fatalf("converted private = %+v", members[1])
	}
	sessMajor, err := q.GetSession(ctx, "sess_c")
	if err != nil || sessMajor.ForceRole == nil || *sessMajor.ForceRole != "major" || sessMajor.Title != "Major" {
		t.Fatalf("converted major session = %+v, %v", sessMajor, err)
	}
	sessPrivate, err := q.GetSession(ctx, "sess_w1")
	if err != nil || sessPrivate.ForceRole == nil || *sessPrivate.ForceRole != "private" || sessPrivate.Title != "private-1" {
		t.Fatalf("converted private session = %+v, %v", sessPrivate, err)
	}
	entries, _, err := q.ListForceBoardEntries(ctx, "fr_old", ForceBoardFilter{}, ListParams{})
	if err != nil || len(entries) != 2 {
		t.Fatalf("board = %+v, %v", entries, err)
	}
	if entries[0].Agent != "private-1" || entries[0].MentionsJSON != `["major"]` {
		t.Fatalf("converted board[0] = %+v", entries[0])
	}
	if entries[1].Agent != "major" || entries[1].MentionsJSON != `["private-1"]` {
		t.Fatalf("converted board[1] = %+v", entries[1])
	}
	run, err := q.GetForceRun(ctx, "fr_old")
	if err != nil || run.Verdict != nil {
		t.Fatalf("converted run = %+v, %v", run, err)
	}
	if calls, err := q.ListToolCalls(ctx, "run_old"); err != nil || len(calls) != 1 || calls[0].ToolName != "board_post" {
		t.Fatalf("tool calls after rebuild = %+v, %v", calls, err)
	}
	assertNoFKViolations(t, conn)
	var fk int
	if err := conn.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys = %d, %v after 017 (want 1)", fk, err)
	}
}

func TestRebuildMigrationRollsBackAndRestoresForeignKeys(t *testing.T) {
	conn := openTestDB(t)
	ctx := context.Background()

	base := []Migration{{
		ID:  "001_parents",
		SQL: `CREATE TABLE parents (id TEXT PRIMARY KEY); CREATE TABLE children (id TEXT PRIMARY KEY, parent_id TEXT REFERENCES parents(id));`,
	}}
	if err := Run(ctx, conn, base); err != nil {
		t.Fatalf("base Run: %v", err)
	}

	// A rebuild migration that leaves an orphan row must fail its
	// foreign_key_check, roll back and restore foreign_keys=ON.
	broken := []Migration{
		base[0],
		{ID: "002_orphan", Rebuild: true, SQL: `INSERT INTO children (id, parent_id) VALUES ('c1', 'missing');`},
	}
	err := Run(ctx, conn, broken)
	if err == nil || !strings.Contains(err.Error(), "foreign_key_check failed") {
		t.Fatalf("Run broken rebuild = %v, want foreign_key_check failure", err)
	}
	var count int
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("schema_migrations = %d, %v (want 1: rebuild rolled back)", count, err)
	}
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM children`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("children = %d, %v (want 0 after rollback)", count, err)
	}
	var fk int
	if err := conn.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys = %d, %v after failed rebuild (want 1)", fk, err)
	}

	// A rebuild with invalid SQL also rolls back and restores the pragma.
	syntax := []Migration{
		base[0],
		{ID: "002_syntax", Rebuild: true, SQL: `CREATE TABLE broken (id TEXT PRIMARY KEY); THIS IS NOT SQL;`},
	}
	if err := Run(ctx, conn, syntax); err == nil {
		t.Fatal("expected error from invalid SQL in rebuild migration")
	}
	if err := conn.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys = %d, %v after syntax error (want 1)", fk, err)
	}

	// A valid rebuild commits, restores the pragma, and FK enforcement holds.
	good := []Migration{
		base[0],
		{ID: "002_valid", Rebuild: true, SQL: `
			DROP TABLE IF EXISTS children_new;
			CREATE TABLE children_new (id TEXT PRIMARY KEY, parent_id TEXT REFERENCES parents(id), note TEXT DEFAULT NULL);
			INSERT INTO children_new (id, parent_id) SELECT id, parent_id FROM children;
			DROP TABLE children;
			ALTER TABLE children_new RENAME TO children;`},
	}
	if err := Run(ctx, conn, good); err != nil {
		t.Fatalf("valid rebuild: %v", err)
	}
	if err := conn.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys = %d, %v after valid rebuild (want 1)", fk, err)
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO children (id, parent_id) VALUES ('c1', 'missing')`); err == nil {
		t.Fatal("FK enforcement not restored after valid rebuild")
	}
}
