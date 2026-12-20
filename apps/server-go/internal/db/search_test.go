package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestBuildFTSQuery(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"retry", `"retry"*`},
		{"add retry helper", `"add"* "retry"* "helper"*`},
		// FTS5 operators and syntax are quoted as plain terms, never interpreted.
		{"AND OR NOT NEAR", `"AND"* "OR"* "NOT"* "NEAR"*`},
		{`foo-bar`, `"foo"* "bar"*`},
		{`"quoted" (parens) retry: col:x`, `"quoted"* "parens"* "retry"* "col"* "x"*`},
		{"  ... ---  ", ""},
		{"", ""},
		{"café", `"café"*`},
		{"CamelCase", `"CamelCase"*`},
		{"snake_case", `"snake"* "case"*`},
		{"123", `"123"*`},
	}
	for _, tc := range cases {
		if got := BuildFTSQuery(tc.in); got != tc.want {
			t.Errorf("BuildFTSQuery(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func seedSearchFixtures(t *testing.T, q *Queries) context.Context {
	t.Helper()
	ctx := context.Background()
	if err := q.CreateWorkspace(ctx, &Workspace{ID: "ws_1", Name: "app", Slug: "app", LocalPath: "/home/u/app"}); err != nil {
		t.Fatalf("workspace: %v", err)
	}
	if err := q.CreateSession(ctx, &Session{ID: "sess_code", WorkspaceID: strPtr("ws_1"), Kind: "code", Title: "Retry logic", ModelID: "m", Mode: "build"}); err != nil {
		t.Fatalf("session code: %v", err)
	}
	if err := q.CreateSession(ctx, &Session{ID: "sess_chat", Kind: "chat", Title: "Notes chat", ModelID: "m", Mode: "chat"}); err != nil {
		t.Fatalf("session chat: %v", err)
	}
	if err := q.CreateSession(ctx, &Session{ID: "sess_gone", WorkspaceID: strPtr("ws_1"), Kind: "code", Title: "Deleted", ModelID: "m", Mode: "build"}); err != nil {
		t.Fatalf("session gone: %v", err)
	}
	msgs := []Message{
		{ID: "m_code", SessionID: "sess_code", Role: "user", Content: "Add a retry helper for flaky uploads", CreatedAt: "2026-12-19T10:00:00.000Z"},
		{ID: "m_code2", SessionID: "sess_code", Role: "assistant", Content: "Done — the uploader will retry twice.", CreatedAt: "2026-12-19T10:00:01.000Z"},
		{ID: "m_unrelated", SessionID: "sess_code", Role: "user", Content: "Also update the README", CreatedAt: "2026-12-19T10:00:02.000Z"},
		{ID: "m_chat", SessionID: "sess_chat", Role: "user", Content: "What is a good retry policy?", CreatedAt: "2026-12-19T10:00:03.000Z"},
		{ID: "m_gone", SessionID: "sess_gone", Role: "user", Content: "retry in a deleted session", CreatedAt: "2026-12-19T10:00:04.000Z"},
	}
	for i := range msgs {
		if err := q.InsertMessage(ctx, &msgs[i]); err != nil {
			t.Fatalf("insert %s: %v", msgs[i].ID, err)
		}
	}
	if _, err := q.SoftDeleteSession(ctx, "sess_gone"); err != nil {
		t.Fatalf("soft delete: %v", err)
	}
	return ctx
}

func hitIDs(hits []MessageSearchHit) []string {
	ids := make([]string, 0, len(hits))
	for _, h := range hits {
		ids = append(ids, h.MessageID)
	}
	return ids
}

func TestMessagesFTSSearch(t *testing.T) {
	_, q := migratedDB(t)
	ctx := seedSearchFixtures(t, q)

	// Global search: matches in both active sessions, deleted session excluded.
	hits, next, err := q.SearchMessages(ctx, BuildFTSQuery("retry"), SearchMessagesFilter{}, ListParams{Limit: 20})
	if err != nil {
		t.Fatalf("SearchMessages: %v", err)
	}
	if next != nil {
		t.Fatalf("next cursor = %q, want nil", *next)
	}
	got := hitIDs(hits)
	if len(got) != 3 {
		t.Fatalf("hits = %v, want 3 (m_code, m_code2, m_chat; m_gone excluded)", got)
	}
	seen := map[string]MessageSearchHit{}
	for _, h := range hits {
		seen[h.MessageID] = h
		if !strings.Contains(strings.ToLower(h.Snippet), "[retry]") {
			t.Errorf("snippet for %s lacks [retry] highlight: %q", h.MessageID, h.Snippet)
		}
		if h.SessionTitle == "" {
			t.Errorf("hit %s missing session_title", h.MessageID)
		}
	}
	if seen["m_code"].SessionTitle != "Retry logic" || seen["m_chat"].SessionTitle != "Notes chat" {
		t.Fatalf("session titles = %q / %q", seen["m_code"].SessionTitle, seen["m_chat"].SessionTitle)
	}
	if _, ok := seen["m_gone"]; ok {
		t.Fatal("soft-deleted session message returned")
	}

	// Session-scoped search.
	hits, _, err = q.SearchMessages(ctx, BuildFTSQuery("retry"), SearchMessagesFilter{SessionID: "sess_missing"}, ListParams{})
	if err != nil {
		t.Fatalf("SearchMessages (missing session): %v", err)
	}
	if len(hits) != 0 {
		t.Fatalf("unknown session scope returned %v", hitIDs(hits))
	}
	hits, _, err = q.SearchMessages(ctx, BuildFTSQuery("retry"), SearchMessagesFilter{SessionID: "sess_code"}, ListParams{})
	if err != nil {
		t.Fatalf("SearchMessages (session): %v", err)
	}
	if got := hitIDs(hits); len(got) != 2 || !strings.Contains(strings.Join(got, ","), "m_code") {
		t.Fatalf("session hits = %v, want m_code + m_code2", got)
	}
	for _, h := range hits {
		if h.SessionID != "sess_code" {
			t.Fatalf("session scope leaked %s from %s", h.MessageID, h.SessionID)
		}
	}

	// Workspace filter: only the workspace's session.
	hits, _, err = q.SearchMessages(ctx, BuildFTSQuery("retry"), SearchMessagesFilter{WorkspaceID: "ws_1"}, ListParams{})
	if err != nil {
		t.Fatalf("SearchMessages (workspace): %v", err)
	}
	if got := hitIDs(hits); len(got) != 2 || hits[0].SessionID != "sess_code" {
		t.Fatalf("workspace hits = %v", got)
	}
	hits, _, err = q.SearchMessages(ctx, BuildFTSQuery("retry"), SearchMessagesFilter{WorkspaceID: "ws_other"}, ListParams{})
	if err != nil || len(hits) != 0 {
		t.Fatalf("other workspace hits = %v, err=%v", hitIDs(hits), err)
	}

	// Prefix + case-insensitive matching.
	hits, _, err = q.SearchMessages(ctx, BuildFTSQuery("RET"), SearchMessagesFilter{}, ListParams{})
	if err != nil {
		t.Fatalf("prefix search: %v", err)
	}
	if len(hits) != 3 {
		t.Fatalf("prefix hits = %v, want 3", hitIDs(hits))
	}

	// Multi-term AND.
	hits, _, err = q.SearchMessages(ctx, BuildFTSQuery("retry helper"), SearchMessagesFilter{}, ListParams{})
	if err != nil {
		t.Fatalf("multi-term search: %v", err)
	}
	if got := hitIDs(hits); len(got) != 1 || got[0] != "m_code" {
		t.Fatalf("multi-term hits = %v, want [m_code]", got)
	}

	// No searchable terms → empty result, no error.
	hits, _, err = q.SearchMessages(ctx, BuildFTSQuery("..."), SearchMessagesFilter{}, ListParams{})
	if err != nil || len(hits) != 0 {
		t.Fatalf("punctuation query = %v, err=%v", hitIDs(hits), err)
	}
}

func TestMessagesFTSTriggersKeepIndexInSync(t *testing.T) {
	conn, q := migratedDB(t)
	ctx := seedSearchFixtures(t, q)

	// Insert is indexed by the AFTER INSERT trigger.
	if hits, _, err := q.SearchMessages(ctx, BuildFTSQuery("zebra"), SearchMessagesFilter{}, ListParams{}); err != nil || len(hits) != 0 {
		t.Fatalf("pre-insert zebra = %v, err=%v", hitIDs(hits), err)
	}
	if err := q.InsertMessage(ctx, &Message{ID: "m_new", SessionID: "sess_code", Role: "user", Content: "a zebra appears", CreatedAt: "2026-12-19T10:05:00.000Z"}); err != nil {
		t.Fatalf("insert: %v", err)
	}
	hits, _, err := q.SearchMessages(ctx, BuildFTSQuery("zebra"), SearchMessagesFilter{}, ListParams{})
	if err != nil || len(hits) != 1 || hits[0].MessageID != "m_new" {
		t.Fatalf("post-insert zebra = %v, err=%v", hitIDs(hits), err)
	}

	// Update of content re-indexes (old term gone, new term found).
	if _, err := conn.ExecContext(ctx, `UPDATE messages SET content = 'now a quokka', updated_at = ? WHERE id = ?`, nowUTC(), "m_new"); err != nil {
		t.Fatalf("update: %v", err)
	}
	if hits, _, err := q.SearchMessages(ctx, BuildFTSQuery("zebra"), SearchMessagesFilter{}, ListParams{}); err != nil || len(hits) != 0 {
		t.Fatalf("zebra after update = %v, err=%v", hitIDs(hits), err)
	}
	hits, _, err = q.SearchMessages(ctx, BuildFTSQuery("quokka"), SearchMessagesFilter{}, ListParams{})
	if err != nil || len(hits) != 1 || hits[0].MessageID != "m_new" {
		t.Fatalf("quokka after update = %v, err=%v", hitIDs(hits), err)
	}

	// Delete removes the row from the index.
	if _, err := conn.ExecContext(ctx, `DELETE FROM messages WHERE id = ?`, "m_new"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if hits, _, err := q.SearchMessages(ctx, BuildFTSQuery("quokka"), SearchMessagesFilter{}, ListParams{}); err != nil || len(hits) != 0 {
		t.Fatalf("quokka after delete = %v, err=%v", hitIDs(hits), err)
	}
}

func TestMessagesFTSPagination(t *testing.T) {
	_, q := migratedDB(t)
	ctx := context.Background()
	if err := q.CreateSession(ctx, &Session{ID: "sess_page", Kind: "chat", Title: "Paging", ModelID: "m", Mode: "chat"}); err != nil {
		t.Fatalf("session: %v", err)
	}
	const total = 7
	for i := 0; i < total; i++ {
		if err := q.InsertMessage(ctx, &Message{
			ID:        fmt.Sprintf("m_%02d", i),
			SessionID: "sess_page",
			Role:      "user",
			Content:   fmt.Sprintf("message %d about wombats and their burrows", i),
			CreatedAt: fmt.Sprintf("2026-12-19T10:00:%02d.000Z", i),
		}); err != nil {
			t.Fatalf("insert %d: %v", i, err)
		}
	}

	seen := map[string]bool{}
	cursor := ""
	pages := 0
	for {
		hits, next, err := q.SearchMessages(ctx, BuildFTSQuery("wombat"), SearchMessagesFilter{}, ListParams{Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatalf("page %d: %v", pages, err)
		}
		pages++
		for _, h := range hits {
			if seen[h.MessageID] {
				t.Fatalf("duplicate hit %s across pages", h.MessageID)
			}
			seen[h.MessageID] = true
		}
		if next == nil {
			break
		}
		cursor = *next
		if pages > total {
			t.Fatal("pagination did not terminate")
		}
	}
	if len(seen) != total {
		t.Fatalf("paged hits = %d, want %d", len(seen), total)
	}
	if pages != 4 {
		t.Fatalf("pages = %d, want 4 (2+2+2+1)", pages)
	}

	// Malformed cursors are rejected.
	for _, bad := range []string{"not-base64!!", "eyJpIjoiIn0", encodeCursor("not-a-float", "m_00")} {
		if _, _, err := q.SearchMessages(ctx, BuildFTSQuery("wombat"), SearchMessagesFilter{}, ListParams{Cursor: bad}); !errors.Is(err, ErrInvalidCursor) {
			t.Errorf("cursor %q error = %v, want ErrInvalidCursor", bad, err)
		}
	}
}

func TestMessagesFTSSnippetTruncatesLongContent(t *testing.T) {
	_, q := migratedDB(t)
	ctx := context.Background()
	if err := q.CreateSession(ctx, &Session{ID: "sess_long", Kind: "chat", Title: "Long", ModelID: "m", Mode: "chat"}); err != nil {
		t.Fatalf("session: %v", err)
	}
	filler := strings.Repeat("lorem ipsum dolor sit amet ", 40)
	if err := q.InsertMessage(ctx, &Message{
		ID: "m_long", SessionID: "sess_long", Role: "user",
		Content: filler + "the rare axolotl appears here " + filler,
	}); err != nil {
		t.Fatalf("insert: %v", err)
	}
	hits, _, err := q.SearchMessages(ctx, BuildFTSQuery("axolotl"), SearchMessagesFilter{}, ListParams{})
	if err != nil || len(hits) != 1 {
		t.Fatalf("hits = %v, err=%v", hitIDs(hits), err)
	}
	snippet := hits[0].Snippet
	if !strings.Contains(snippet, "[axolotl]") {
		t.Fatalf("snippet lacks highlight: %q", snippet)
	}
	if len(snippet) >= len(filler) || !strings.Contains(snippet, "…") {
		t.Fatalf("snippet was not windowed: %q", snippet)
	}
}

func TestMessagesFTSRebuildBackfillsExistingRows(t *testing.T) {
	conn := openTestDB(t)
	ctx := context.Background()
	// Apply every migration before the FTS one, seed messages (raw SQL: the
	// sessions/runs Force columns arrive later in 016), then apply the rest.
	ftsIdx := -1
	for i, m := range Migrations {
		if m.ID == "015_create_messages_fts" {
			ftsIdx = i
			break
		}
	}
	if ftsIdx < 0 {
		t.Fatal("015_create_messages_fts migration not found")
	}
	if err := Run(ctx, conn, Migrations[:ftsIdx]); err != nil {
		t.Fatalf("pre-FTS migrations: %v", err)
	}
	if _, err := conn.ExecContext(ctx,
		`INSERT INTO sessions (id, kind, title, model_id, mode) VALUES ('sess_old', 'chat', 'Old', 'm', 'chat')`); err != nil {
		t.Fatalf("session: %v", err)
	}
	if _, err := conn.ExecContext(ctx,
		`INSERT INTO messages (id, session_id, role, content) VALUES ('m_old', 'sess_old', 'user', 'a message from before the index existed')`); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if err := Run(ctx, conn, Migrations); err != nil {
		t.Fatalf("full migrations: %v", err)
	}
	q := NewQueries(conn)
	hits, _, err := q.SearchMessages(ctx, BuildFTSQuery("index existed"), SearchMessagesFilter{}, ListParams{})
	if err != nil {
		t.Fatalf("search after rebuild: %v", err)
	}
	if len(hits) != 1 || hits[0].MessageID != "m_old" {
		t.Fatalf("rebuilt index hits = %v, want [m_old]", hitIDs(hits))
	}
}
