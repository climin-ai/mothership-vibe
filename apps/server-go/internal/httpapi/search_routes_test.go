package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

func TestSearchMessagesRoutes(t *testing.T) {
	env := newChatTestEnv(t)
	ctx := context.Background()

	// One provider, one workspace, two code sessions (different workspaces)
	// and one chat session.
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/providers", jsonBody(map[string]any{
		"name": "Search LLM", "slug": "search-llm", "base_url": "http://127.0.0.1:1/v1",
		"api_key": "k", "default_model": "fake-model",
	})))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create provider = %d (%s)", rec.Code, rec.Body.String())
	}
	var prov services.ProviderDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &prov)

	makeWorkspace := func(name string) string {
		dir := filepath.Join(t.TempDir(), name)
		_ = os.MkdirAll(dir, 0o755)
		rec := httptest.NewRecorder()
		env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces", jsonBody(map[string]any{"local_path": dir})))
		if rec.Code != http.StatusCreated {
			t.Fatalf("create workspace = %d (%s)", rec.Code, rec.Body.String())
		}
		var ws services.WorkspaceDTO
		_ = json.Unmarshal(rec.Body.Bytes(), &ws)
		return ws.ID
	}
	makeSession := func(body map[string]any) string {
		rec := httptest.NewRecorder()
		env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions", jsonBody(body)))
		if rec.Code != http.StatusCreated {
			t.Fatalf("create session = %d (%s)", rec.Code, rec.Body.String())
		}
		var sess services.SessionDTO
		_ = json.Unmarshal(rec.Body.Bytes(), &sess)
		return sess.ID
	}
	ws1 := makeWorkspace("app-one")
	ws2 := makeWorkspace("app-two")
	code1 := makeSession(map[string]any{"workspace_id": ws1, "kind": "code", "provider_id": prov.ID, "title": "Retry logic"})
	code2 := makeSession(map[string]any{"workspace_id": ws2, "kind": "code", "provider_id": prov.ID, "title": "Second repo"})
	chat := makeSession(map[string]any{"kind": "chat", "provider_id": prov.ID, "title": "Policy chat"})

	seed := []db.Message{
		{ID: "m1", SessionID: code1, Role: "user", Content: "Add a retry helper for uploads", CreatedAt: "2026-12-19T10:00:00.000Z"},
		{ID: "m2", SessionID: code1, Role: "assistant", Content: "Added retry with backoff.", CreatedAt: "2026-12-19T10:00:01.000Z"},
		{ID: "m3", SessionID: code2, Role: "user", Content: "Unrelated change to README", CreatedAt: "2026-12-19T10:00:02.000Z"},
		{ID: "m4", SessionID: chat, Role: "user", Content: "What retry policy is best?", CreatedAt: "2026-12-19T10:00:03.000Z"},
	}
	for i := range seed {
		if err := env.q.InsertMessage(ctx, &seed[i]); err != nil {
			t.Fatalf("insert %s: %v", seed[i].ID, err)
		}
	}

	type hit struct {
		MessageID    string `json:"message_id"`
		SessionID    string `json:"session_id"`
		Snippet      string `json:"snippet"`
		CreatedAt    string `json:"created_at"`
		SessionTitle string `json:"session_title"`
	}
	type listResp struct {
		Items      []hit   `json:"items"`
		NextCursor *string `json:"next_cursor"`
		HasMore    bool    `json:"has_more"`
	}
	get := func(path string) (*httptest.ResponseRecorder, listResp) {
		rec := httptest.NewRecorder()
		env.router.ServeHTTP(rec, authedRequest(http.MethodGet, path, ""))
		var out listResp
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec, out
	}

	// 401 without a token (both routes).
	for _, path := range []string{"/api/v1/search/messages?q=retry", "/api/v1/sessions/" + code1 + "/search?q=retry"} {
		rec := httptest.NewRecorder()
		env.router.ServeHTTP(rec, loopbackRequest(http.MethodGet, path))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s unauthenticated = %d, want 401", path, rec.Code)
		}
	}

	// 400 missing/blank q, 400 invalid limit.
	for _, path := range []string{
		"/api/v1/search/messages",
		"/api/v1/search/messages?q=",
		"/api/v1/search/messages?q=%20%20",
		"/api/v1/sessions/" + code1 + "/search",
		"/api/v1/sessions/" + code1 + "/search?q=",
		"/api/v1/search/messages?q=retry&limit=0",
		"/api/v1/search/messages?q=retry&limit=abc",
	} {
		rec := httptest.NewRecorder()
		env.router.ServeHTTP(rec, authedRequest(http.MethodGet, path, ""))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400 (%s)", path, rec.Code, rec.Body.String())
		}
	}

	// 404 unknown session.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions/sess_missing/search?q=retry", ""))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown session search = %d, want 404", rec.Code)
	}

	// Global search: across sessions, with session_title and highlighted snippets.
	rec, out := get("/api/v1/search/messages?q=retry")
	if rec.Code != http.StatusOK {
		t.Fatalf("global search = %d (%s)", rec.Code, rec.Body.String())
	}
	if len(out.Items) != 3 {
		t.Fatalf("global hits = %+v, want 3", out.Items)
	}
	byID := map[string]hit{}
	for _, h := range out.Items {
		byID[h.MessageID] = h
		if !strings.Contains(strings.ToLower(h.Snippet), "[retry]") {
			t.Errorf("snippet for %s lacks [retry]: %q", h.MessageID, h.Snippet)
		}
	}
	if byID["m1"].SessionTitle != "Retry logic" || byID["m4"].SessionTitle != "Policy chat" {
		t.Fatalf("session titles = %+v", byID)
	}
	if out.HasMore || out.NextCursor != nil {
		t.Fatalf("unexpected paging on small result: %+v", out)
	}

	// Workspace filter.
	_, out = get("/api/v1/search/messages?q=retry&workspace_id=" + url.QueryEscape(ws1))
	if len(out.Items) != 2 {
		t.Fatalf("workspace-filtered hits = %+v, want 2 (code1)", out.Items)
	}
	for _, h := range out.Items {
		if h.SessionID != code1 {
			t.Fatalf("workspace filter leaked %s from %s", h.MessageID, h.SessionID)
		}
	}
	_, out = get("/api/v1/search/messages?q=retry&workspace_id=ws_missing")
	if len(out.Items) != 0 {
		t.Fatalf("unknown workspace hits = %+v, want none", out.Items)
	}

	// Session-scoped search: only that session and no session_title field.
	rec, out = get("/api/v1/sessions/" + code1 + "/search?q=retry")
	if rec.Code != http.StatusOK {
		t.Fatalf("session search = %d (%s)", rec.Code, rec.Body.String())
	}
	if len(out.Items) != 2 || out.Items[0].SessionID != code1 || out.Items[1].SessionID != code1 {
		t.Fatalf("session hits = %+v", out.Items)
	}
	if strings.Contains(rec.Body.String(), "session_title") {
		t.Fatalf("session-scoped search leaked session_title: %s", rec.Body.String())
	}

	// Pagination with limit=1 walks all hits without duplicates.
	seen := map[string]bool{}
	cursor := ""
	for page := 0; page < 5; page++ {
		path := "/api/v1/search/messages?q=retry&limit=1"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		rec, out = get(path)
		if rec.Code != http.StatusOK {
			t.Fatalf("paged search = %d (%s)", rec.Code, rec.Body.String())
		}
		if len(out.Items) != 1 {
			t.Fatalf("page %d items = %+v, want 1", page, out.Items)
		}
		if seen[out.Items[0].MessageID] {
			t.Fatalf("duplicate hit %s", out.Items[0].MessageID)
		}
		seen[out.Items[0].MessageID] = true
		if !out.HasMore || out.NextCursor == nil {
			break
		}
		cursor = *out.NextCursor
	}
	if len(seen) != 3 {
		t.Fatalf("paged hits = %v, want 3", seen)
	}

	// Malformed cursor → 400.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/search/messages?q=retry&cursor=bad-cursor", ""))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad cursor = %d, want 400", rec.Code)
	}

	// Punctuation-only query returns an empty items array (not null), 200.
	rec, out = get("/api/v1/search/messages?q=...")
	if rec.Code != http.StatusOK {
		t.Fatalf("punctuation search = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("punctuation search body = %s, want empty items array", rec.Body.String())
	}

	// Soft-deleted sessions drop out of global search.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodDelete, "/api/v1/sessions/"+chat, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("delete chat session = %d (%s)", rec.Code, rec.Body.String())
	}
	_, out = get("/api/v1/search/messages?q=retry")
	if len(out.Items) != 2 {
		t.Fatalf("hits after soft delete = %+v, want 2", out.Items)
	}
	for _, h := range out.Items {
		if h.SessionID == chat {
			t.Fatal("soft-deleted session still searchable")
		}
	}

	// Newly inserted messages are indexed immediately (trigger) and found via
	// the session search route.
	if err := env.q.InsertMessage(ctx, &db.Message{
		ID: "m_new", SessionID: code2, Role: "user", Content: "A brand new quokka mention", CreatedAt: "2026-12-19T10:10:00.000Z",
	}); err != nil {
		t.Fatalf("insert new: %v", err)
	}
	_, out = get("/api/v1/sessions/" + code2 + "/search?q=quokka")
	if len(out.Items) != 1 || out.Items[0].MessageID != "m_new" {
		t.Fatalf("trigger-indexed hit = %+v", out.Items)
	}
}
