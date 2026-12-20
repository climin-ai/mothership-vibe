package db

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

func migratedDB(t *testing.T) (*sql.DB, *Queries) {
	t.Helper()
	conn := openTestDB(t)
	ctx := context.Background()
	if err := Run(ctx, conn, Migrations); err != nil {
		t.Fatalf("Run migrations: %v", err)
	}
	return conn, NewQueries(conn)
}

func TestCoreMigrationsAreIdempotentAndClean(t *testing.T) {
	conn := openTestDB(t)
	ctx := context.Background()

	if err := Run(ctx, conn, Migrations); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	if err := Run(ctx, conn, Migrations); err != nil {
		t.Fatalf("second Run: %v", err)
	}

	var count int
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != len(Migrations) {
		t.Fatalf("schema_migrations = %d, want %d", count, len(Migrations))
	}

	// Every core table exists.
	for _, table := range []string{"providers", "workspaces", "sessions", "messages"} {
		var n int
		if err := conn.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&n); err != nil {
			t.Fatalf("sqlite_master: %v", err)
		}
		if n != 1 {
			t.Fatalf("table %s missing", table)
		}
	}

	// PRAGMA foreign_key_check returns no rows.
	rows, err := conn.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		t.Fatalf("foreign_key_check: %v", err)
	}
	defer rows.Close()
	if rows.Next() {
		t.Fatal("foreign_key_check reported a violation")
	}
}

func TestProviderCRUDAndSingleDefault(t *testing.T) {
	_, q := migratedDB(t)
	ctx := context.Background()

	// Seeds: prov_climin is the default provider.
	seeded, err := q.GetProvider(ctx, "prov_climin")
	if err != nil {
		t.Fatalf("seeded climin: %v", err)
	}
	if !seeded.IsDefault || seeded.BaseURL != "https://api.climin.ai/v1" || seeded.DefaultModel != "climin/code-fast" {
		t.Fatalf("climin seed wrong: %+v", seeded)
	}

	// At most one active default provider (partial unique index).
	dup := &Provider{ID: "prov_dup", Name: "Dup", Slug: "dup", BaseURL: "https://x.test/v1", DefaultModel: "m", IsDefault: true}
	if err := q.CreateProvider(ctx, dup); err == nil {
		t.Fatal("second default provider must violate idx_providers_single_default")
	}

	key := "cipher"
	seeded.APIKeyEncrypted = &key
	seeded.DefaultModel = "climin/code-balanced"
	if err := q.UpdateProvider(ctx, seeded); err != nil {
		t.Fatalf("UpdateProvider: %v", err)
	}
	got, err := q.GetProvider(ctx, "prov_climin")
	if err != nil {
		t.Fatalf("GetProvider: %v", err)
	}
	if got.DefaultModel != "climin/code-balanced" || got.APIKeyEncrypted == nil || *got.APIKeyEncrypted != "cipher" {
		t.Fatalf("provider round trip mismatch: %+v", got)
	}

	items, next, err := q.ListProviders(ctx, ListParams{})
	if err != nil {
		t.Fatalf("ListProviders: %v", err)
	}
	if len(items) != 3 || next != nil {
		t.Fatalf("ListProviders = %d items, next=%v", len(items), next)
	}
	if items[0].Name != "Climin AI Gateway" || items[1].Name != "Custom OpenAI API" || items[2].Name != "Fireworks Nexus" {
		t.Fatalf("providers not sorted by name: %s, %s, %s", items[0].Name, items[1].Name, items[2].Name)
	}

	if _, err := q.SoftDeleteProvider(ctx, "prov_fireworks"); err != nil {
		t.Fatalf("SoftDeleteProvider: %v", err)
	}
	if _, err := q.GetProvider(ctx, "prov_fireworks"); err != ErrNotFound {
		t.Fatalf("soft-deleted provider GetProvider = %v, want ErrNotFound", err)
	}
	// Name/slug remain unique even after soft delete (inline UNIQUE constraints).
	again := &Provider{ID: "prov_f2", Name: "Fireworks Nexus", Slug: "fireworks2", BaseURL: "https://x.test/v1", DefaultModel: "auto"}
	if err := q.CreateProvider(ctx, again); err == nil {
		t.Fatal("soft-deleted provider name must remain reserved")
	}
}

func TestProviderPaginationCursor(t *testing.T) {
	_, q := migratedDB(t)
	ctx := context.Background()
	for _, n := range []string{"Alpha", "Bravo", "Charlie"} {
		if err := q.CreateProvider(ctx, &Provider{ID: "p_" + strings.ToLower(n), Name: n, Slug: strings.ToLower(n), BaseURL: "https://x.test/v1", DefaultModel: "m"}); err != nil {
			t.Fatalf("create %s: %v", n, err)
		}
	}
	// 3 seeds + 3 new = 6 providers; walk every page of size 2.
	var all []string
	cursor := ""
	pages := 0
	for {
		page, next, err := q.ListProviders(ctx, ListParams{Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatalf("page %d: %v", pages, err)
		}
		pages++
		for _, p := range page {
			all = append(all, p.Name)
		}
		if next == nil {
			break
		}
		cursor = *next
		if pages > 10 {
			t.Fatal("pagination did not terminate")
		}
	}
	want := []string{"Alpha", "Bravo", "Charlie", "Climin AI Gateway", "Custom OpenAI API", "Fireworks Nexus"}
	if strings.Join(all, ",") != strings.Join(want, ",") {
		t.Fatalf("paged providers = %v, want %v", all, want)
	}
	if pages != 3 {
		t.Fatalf("pages = %d, want 3", pages)
	}
	if _, _, err := q.ListProviders(ctx, ListParams{Cursor: "!!not-a-cursor"}); err != ErrInvalidCursor {
		t.Fatalf("bad cursor err = %v, want ErrInvalidCursor", err)
	}
}

func TestWorkspaceActiveUniquenessAndSoftDelete(t *testing.T) {
	_, q := migratedDB(t)
	ctx := context.Background()

	w := &Workspace{ID: "ws_1", Name: "app", Slug: "app", LocalPath: "/home/u/app", IsGitRepo: true, HasPlanMD: true}
	if err := q.CreateWorkspace(ctx, w); err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	if w.DefaultPermissionMode != "folder_jail" {
		t.Fatalf("default permission mode = %q", w.DefaultPermissionMode)
	}
	// Duplicate active path rejected by the partial unique index.
	if err := q.CreateWorkspace(ctx, &Workspace{ID: "ws_dup", Name: "app2", Slug: "app2", LocalPath: "/home/u/app"}); err == nil {
		t.Fatal("duplicate active local_path must fail")
	}

	// A session under the workspace is soft-deleted with it.
	s := &Session{ID: "sess_1", WorkspaceID: strPtr("ws_1"), Kind: "code", ModelID: "climin/code-fast"}
	if err := q.CreateSession(ctx, s); err != nil {
		t.Fatalf("create session: %v", err)
	}
	if _, err := q.SoftDeleteWorkspace(ctx, "ws_1"); err != nil {
		t.Fatalf("SoftDeleteWorkspace: %v", err)
	}
	if _, err := q.GetSession(ctx, "sess_1"); err != ErrNotFound {
		t.Fatalf("session under deleted workspace = %v, want ErrNotFound", err)
	}
	// Soft-deleted workspace frees the path for a fresh row.
	if err := q.CreateWorkspace(ctx, &Workspace{ID: "ws_2", Name: "app", Slug: "app", LocalPath: "/home/u/app"}); err != nil {
		t.Fatalf("re-register path after soft delete: %v", err)
	}
}

func TestSessionCRUDAndFilters(t *testing.T) {
	_, q := migratedDB(t)
	ctx := context.Background()
	if err := q.CreateWorkspace(ctx, &Workspace{ID: "ws_1", Name: "app", Slug: "app", LocalPath: "/home/u/app"}); err != nil {
		t.Fatalf("workspace: %v", err)
	}

	code := &Session{ID: "sess_code", WorkspaceID: strPtr("ws_1"), Kind: "code", ProviderID: strPtr("prov_climin"), Title: "Fix retry logic", ModelID: "climin/code-fast", Mode: "build", ReasoningEffort: "max", PermissionMode: "folder_jail"}
	chat := &Session{ID: "sess_chat", Kind: "chat", Title: "Draft notes", ModelID: "climin/code-fast", Mode: "chat"}
	if err := q.CreateSession(ctx, code); err != nil {
		t.Fatalf("create code session: %v", err)
	}
	if err := q.CreateSession(ctx, chat); err != nil {
		t.Fatalf("create chat session: %v", err)
	}

	// Chat session without workspace is valid; force sessions need a workspace
	// AND a Force run (docs/DATABASE.md §2.3 CHECK).
	if err := q.CreateForceRun(ctx, &ForceRun{ID: "fr_1", WorkspaceID: "ws_1", Title: "Force", Goal: "Do work"}); err != nil {
		t.Fatalf("force run: %v", err)
	}
	if err := q.CreateSession(ctx, &Session{ID: "sess_bad_force", Kind: "force", ModelID: "m", Mode: "force"}); err == nil {
		t.Fatal("force session without workspace must violate the CHECK constraint")
	}
	if err := q.CreateSession(ctx, &Session{ID: "sess_bad_force_run", WorkspaceID: strPtr("ws_1"), Kind: "force", ModelID: "m", Mode: "force"}); err == nil {
		t.Fatal("force session without force_run_id must violate the CHECK constraint")
	}
	if err := q.CreateSession(ctx, &Session{ID: "sess_force", WorkspaceID: strPtr("ws_1"), Kind: "force", ForceRunID: strPtr("fr_1"), ForceRole: strPtr("coordinator"), ModelID: "m", Mode: "force"}); err != nil {
		t.Fatalf("force session with workspace: %v", err)
	}

	byKind, _, err := q.ListSessions(ctx, ListParams{}, SessionFilter{Kind: "chat"})
	if err != nil {
		t.Fatalf("list chat: %v", err)
	}
	if len(byKind) != 1 || byKind[0].ID != "sess_chat" {
		t.Fatalf("chat sessions = %+v", byKind)
	}
	bySearch, _, err := q.ListSessions(ctx, ListParams{}, SessionFilter{Search: "retry"})
	if err != nil {
		t.Fatalf("list search: %v", err)
	}
	if len(bySearch) != 1 || bySearch[0].ID != "sess_code" {
		t.Fatalf("search sessions = %+v", bySearch)
	}
	byWS, _, err := q.ListSessions(ctx, ListParams{}, SessionFilter{WorkspaceID: "ws_1"})
	if err != nil {
		t.Fatalf("list workspace: %v", err)
	}
	if len(byWS) != 2 {
		t.Fatalf("workspace sessions = %d, want 2 (code + force)", len(byWS))
	}

	// Soft-deleting the provider clears the session reference.
	if _, err := q.SoftDeleteProvider(ctx, "prov_climin"); err != nil {
		t.Fatalf("SoftDeleteProvider: %v", err)
	}
	reloaded, err := q.GetSession(ctx, "sess_code")
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if reloaded.ProviderID != nil {
		t.Fatalf("provider_id = %v, want nil after provider soft delete", *reloaded.ProviderID)
	}

	// Soft-deleted session is invisible and rejected for updates.
	if _, err := q.SoftDeleteSession(ctx, "sess_chat"); err != nil {
		t.Fatalf("SoftDeleteSession: %v", err)
	}
	if _, err := q.GetSession(ctx, "sess_chat"); err != ErrNotFound {
		t.Fatalf("deleted session GetSession = %v, want ErrNotFound", err)
	}
}

func TestSessionContinuationColumns(t *testing.T) {
	_, q := migratedDB(t)
	ctx := context.Background()
	parent := &Session{ID: "sess_parent", Kind: "chat", Title: "Parent", ModelID: "m", Mode: "chat"}
	if err := q.CreateSession(ctx, parent); err != nil {
		t.Fatalf("create parent: %v", err)
	}
	got, err := q.GetSession(ctx, "sess_parent")
	if err != nil {
		t.Fatalf("get parent: %v", err)
	}
	if got.ParentSessionID != nil || got.CompactedAt != nil {
		t.Fatalf("fresh session continuation columns = %+v", got)
	}

	cont := &Session{
		ID: "sess_cont", Kind: "chat", Title: "Parent (continued)", ModelID: "m", Mode: "chat",
		ParentSessionID: strPtr("sess_parent"),
	}
	if err := q.CreateSession(ctx, cont); err != nil {
		t.Fatalf("create continuation: %v", err)
	}
	got, err = q.GetSession(ctx, "sess_cont")
	if err != nil {
		t.Fatalf("get continuation: %v", err)
	}
	if got.ParentSessionID == nil || *got.ParentSessionID != "sess_parent" || got.CompactedAt != nil {
		t.Fatalf("continuation columns = %+v", got)
	}
	// The parent link appears in list results too.
	listed, _, err := q.ListSessions(ctx, ListParams{}, SessionFilter{Kind: "chat"})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	found := false
	for _, s := range listed {
		if s.ID == "sess_cont" && s.ParentSessionID != nil && *s.ParentSessionID == "sess_parent" {
			found = true
		}
	}
	if !found {
		t.Fatalf("continuation parent link missing from list: %+v", listed)
	}

	// UpdateSession persists compacted_at and keeps parent_session_id.
	got.CompactedAt = strPtr("2026-12-19T12:00:00.000Z")
	if err := q.UpdateSession(ctx, got); err != nil {
		t.Fatalf("update continuation: %v", err)
	}
	reloaded, err := q.GetSession(ctx, "sess_cont")
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if reloaded.CompactedAt == nil || *reloaded.CompactedAt != "2026-12-19T12:00:00.000Z" {
		t.Fatalf("compacted_at = %v", reloaded.CompactedAt)
	}
	if reloaded.ParentSessionID == nil || *reloaded.ParentSessionID != "sess_parent" {
		t.Fatalf("parent_session_id lost on update: %v", reloaded.ParentSessionID)
	}
}

func TestMessagesOrderAndCursor(t *testing.T) {
	_, q := migratedDB(t)
	ctx := context.Background()
	if err := q.CreateSession(ctx, &Session{ID: "sess_1", Kind: "chat", ModelID: "m", Mode: "chat"}); err != nil {
		t.Fatalf("session: %v", err)
	}
	for i, m := range []Message{
		{ID: "msg_1", SessionID: "sess_1", Role: "user", Content: "hi", CreatedAt: "2026-12-19T10:00:00.000Z"},
		{ID: "msg_2", SessionID: "sess_1", Role: "assistant", Content: "hello", CreatedAt: "2026-12-19T10:00:05.000Z"},
		{ID: "msg_3", SessionID: "sess_1", Role: "user", Content: "again", CreatedAt: "2026-12-19T10:00:10.000Z"},
	} {
		msg := m
		if err := q.InsertMessage(ctx, &msg); err != nil {
			t.Fatalf("insert %d: %v", i, err)
		}
	}
	page1, next, err := q.ListMessages(ctx, "sess_1", ListParams{Limit: 2})
	if err != nil {
		t.Fatalf("page1: %v", err)
	}
	if len(page1) != 2 || page1[0].ID != "msg_1" || page1[1].ID != "msg_2" || next == nil {
		t.Fatalf("page1 = %+v next=%v", page1, next)
	}
	page2, next2, err := q.ListMessages(ctx, "sess_1", ListParams{Limit: 2, Cursor: *next})
	if err != nil {
		t.Fatalf("page2: %v", err)
	}
	if len(page2) != 1 || page2[0].ID != "msg_3" || next2 != nil {
		t.Fatalf("page2 = %+v next=%v", page2, next2)
	}
}

func TestCountEncryptedSecrets(t *testing.T) {
	_, q := migratedDB(t)
	ctx := context.Background()
	key := "cipher"
	pat := "patcipher"
	if err := q.CreateProvider(ctx, &Provider{ID: "p1", Name: "P1", Slug: "p1", BaseURL: "https://x.test/v1", DefaultModel: "m", APIKeyEncrypted: &key}); err != nil {
		t.Fatalf("provider: %v", err)
	}
	if err := q.CreateProvider(ctx, &Provider{ID: "p2", Name: "P2", Slug: "p2", BaseURL: "https://x.test/v1", DefaultModel: "m"}); err != nil {
		t.Fatalf("provider: %v", err)
	}
	if err := q.CreateWorkspace(ctx, &Workspace{ID: "w1", Name: "w", Slug: "w", LocalPath: "/tmp/w", GithubPATEncrypted: &pat}); err != nil {
		t.Fatalf("workspace: %v", err)
	}
	n, err := q.CountEncryptedSecrets(ctx)
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 2 {
		t.Fatalf("encrypted secrets = %d, want 2", n)
	}
}

func strPtr(s string) *string { return &s }

func TestRunsToolCallsAndMessageRunID(t *testing.T) {
	_, q := migratedDB(t)
	ctx := context.Background()
	if err := q.CreateSession(ctx, &Session{ID: "sess_r", Kind: "chat", ModelID: "m", Mode: "chat"}); err != nil {
		t.Fatalf("session: %v", err)
	}
	run := &RunRecord{ID: "run_1", SessionID: "sess_r", ModelID: "m"}
	if err := q.CreateRun(ctx, run); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	run.Status = "completed"
	run.InputTokens, run.OutputTokens, run.CacheReadTokens = 10, 5, 2
	run.DurationMS = 500
	run.TokensPerSec = 10.0
	ct := 15
	run.ContextTokens = &ct
	if err := q.FinishRun(ctx, run); err != nil {
		t.Fatalf("FinishRun: %v", err)
	}
	got, err := q.GetRun(ctx, "run_1")
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if got.Status != "completed" || got.InputTokens != 10 || got.OutputTokens != 5 || got.ContextTokens == nil || *got.ContextTokens != 15 {
		t.Fatalf("run = %+v", got)
	}

	preview := "hello"
	tc := &ToolCallRecord{ID: "tc_1", RunID: "run_1", ToolName: "read_file", ArgsJSON: `{"path":"a.txt"}`, Status: "success", OutputPreview: &preview, DurationMS: 3}
	if err := q.CreateToolCall(ctx, tc); err != nil {
		t.Fatalf("CreateToolCall: %v", err)
	}
	tcs, err := q.ListToolCalls(ctx, "run_1")
	if err != nil || len(tcs) != 1 || tcs[0].ToolName != "read_file" || tcs[0].Status != "success" {
		t.Fatalf("ListToolCalls = %+v, %v", tcs, err)
	}

	msg := &Message{ID: "msg_r", SessionID: "sess_r", RunID: strPtr("run_1"), Role: "assistant", Content: "hi"}
	if err := q.InsertMessage(ctx, msg); err != nil {
		t.Fatalf("InsertMessage with run_id: %v", err)
	}
	msgs, _, err := q.ListMessages(ctx, "sess_r", ListParams{})
	if err != nil || len(msgs) != 1 || msgs[0].RunID == nil || *msgs[0].RunID != "run_1" {
		t.Fatalf("messages = %+v, %v", msgs, err)
	}
}
