package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/secrets"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

func newSessionsRouter(t *testing.T) http.Handler {
	t.Helper()
	conn, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.Run(context.Background(), conn, db.Migrations); err != nil {
		t.Fatalf("db.Run: %v", err)
	}
	key := make([]byte, secrets.KeySize)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("rand: %v", err)
	}
	store, err := secrets.NewStore(hex.EncodeToString(key), "2026-12-19T09:50:00.000Z")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	q := db.NewQueries(conn)
	return NewRouter(Deps{
		Version:      "0.1.0-test",
		StartedAt:    time.Now(),
		Token:        routeTestToken,
		AllowedHosts: AllowedHostsForPort(testPort),
		Secrets:      store,
		Providers:    services.NewProviderService(q, store, nil),
		Workspaces:   services.NewWorkspaceService(q, store),
		Sessions:     services.NewSessionService(q),
	})
}

func TestSessionsRoutesFlow(t *testing.T) {
	router := newSessionsRouter(t)

	// 401 without token.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, loopbackRequest(http.MethodGet, "/api/v1/sessions"))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated list = %d, want 401", rec.Code)
	}

	// Register a workspace first.
	dir := filepath.Join(t.TempDir(), "app")
	_ = os.MkdirAll(dir, 0o755)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces", jsonBody(map[string]any{"local_path": dir})))
	if rec.Code != http.StatusCreated {
		t.Fatalf("workspace create = %d (%s)", rec.Code, rec.Body.String())
	}
	var ws services.WorkspaceDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &ws)

	// Code session with workspace + provider -> 201.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions", jsonBody(map[string]any{
		"workspace_id": ws.ID, "kind": "code", "provider_id": "prov_climin", "title": "Fix retry logic",
	})))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create code session = %d (%s)", rec.Code, rec.Body.String())
	}
	var code services.SessionDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &code)
	if code.Kind != "code" || code.WorkspaceID == nil || *code.WorkspaceID != ws.ID || code.ModelID != "climin/code-fast" {
		t.Fatalf("code session = %+v", code)
	}

	// Chat session with workspace_id: null -> 201.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions", jsonBody(map[string]any{"workspace_id": nil, "kind": "chat"})))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create chat session = %d (%s)", rec.Code, rec.Body.String())
	}
	var chat services.SessionDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &chat)
	if chat.Kind != "chat" || chat.WorkspaceID != nil || chat.Mode != "chat" {
		t.Fatalf("chat session = %+v", chat)
	}

	// Invalid creations -> 400.
	for _, body := range []string{
		`{"kind":"code"}`,
		`{"kind":"chat","workspace_id":"` + ws.ID + `"}`,
		`{"kind":"force","workspace_id":"` + ws.ID + `"}`,
		`{not json`,
	} {
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions", body))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body %q status = %d, want 400 (%s)", body, rec.Code, rec.Body.String())
		}
	}

	// List: both sessions, sorted by last_activity_at desc (newest first).
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d", rec.Code)
	}
	var list struct {
		Items      []services.SessionDTO `json:"items"`
		NextCursor *string               `json:"next_cursor"`
		HasMore    bool                  `json:"has_more"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list.Items) != 2 || list.HasMore || list.NextCursor != nil {
		t.Fatalf("list = %+v", list)
	}
	for i := 1; i < len(list.Items); i++ {
		if list.Items[i-1].LastActivityAt < list.Items[i].LastActivityAt {
			t.Fatalf("sessions not sorted desc: %q before %q", list.Items[i-1].LastActivityAt, list.Items[i].LastActivityAt)
		}
	}

	// Filters.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions?kind=chat", ""))
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list.Items) != 1 || list.Items[0].ID != chat.ID {
		t.Fatalf("kind=chat list = %+v", list.Items)
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions?workspace_id="+ws.ID, ""))
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list.Items) != 1 || list.Items[0].ID != code.ID {
		t.Fatalf("workspace filter list = %+v", list.Items)
	}

	// GET one + 404.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions/"+code.ID, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("get = %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions/sess_nope", ""))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get unknown = %d, want 404", rec.Code)
	}

	// PATCH.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPatch, "/api/v1/sessions/"+code.ID, `{"title":"Retry helper","mode":"plan"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("patch = %d (%s)", rec.Code, rec.Body.String())
	}
	var patched services.SessionDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &patched)
	if patched.Title != "Retry helper" || patched.Mode != "plan" {
		t.Fatalf("patched = %+v", patched)
	}

	// Messages: empty list, unknown session -> 404.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions/"+code.ID+"/messages", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("messages = %d (%s)", rec.Code, rec.Body.String())
	}
	var msgs struct {
		Items []services.MessageDTO `json:"items"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &msgs)
	if len(msgs.Items) != 0 {
		t.Fatalf("messages = %+v", msgs.Items)
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions/sess_nope/messages", ""))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("messages unknown = %d, want 404", rec.Code)
	}

	// DELETE -> 200 then GET 404.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodDelete, "/api/v1/sessions/"+code.ID, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("delete = %d (%s)", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions/"+code.ID, ""))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get after delete = %d, want 404", rec.Code)
	}
}

func TestSessionRunsEndpoint(t *testing.T) {
	conn, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.Run(context.Background(), conn, db.Migrations); err != nil {
		t.Fatalf("db.Run: %v", err)
	}
	q := db.NewQueries(conn)
	router := NewRouter(Deps{
		Version:      "0.1.0-test",
		StartedAt:    time.Now(),
		Token:        routeTestToken,
		AllowedHosts: AllowedHostsForPort(testPort),
		Sessions:     services.NewSessionService(q),
	})

	// Create a chat session through the API.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions", jsonBody(map[string]any{"kind": "chat"})))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create chat session = %d (%s)", rec.Code, rec.Body.String())
	}
	var chat services.SessionDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &chat)

	// Empty list first.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions/"+chat.ID+"/runs", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("runs = %d (%s)", rec.Code, rec.Body.String())
	}
	var page struct {
		Items      []services.RunDTO `json:"items"`
		NextCursor *string           `json:"next_cursor"`
		HasMore    bool              `json:"has_more"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &page)
	if len(page.Items) != 0 || page.HasMore || page.NextCursor != nil {
		t.Fatalf("empty runs = %+v", page)
	}

	// Insert two finished runs 1 s apart with telemetry.
	ctxTokens, ctxLimit := 67, 262144
	older := &db.RunRecord{
		ID: "run_older", SessionID: chat.ID, ModelID: "climin/code-fast", Status: "completed",
		InputTokens: 30, OutputTokens: 9, ContextTokens: &ctxTokens, ContextLimit: &ctxLimit,
		TokensPerSec: 21, DurationMS: 420, CreatedAt: "2026-12-19T10:00:00.000Z",
	}
	newer := &db.RunRecord{
		ID: "run_newer", SessionID: chat.ID, ModelID: "climin/code-fast", Status: "completed",
		InputTokens: 50, OutputTokens: 12, ContextTokens: &ctxTokens, ContextLimit: &ctxLimit,
		TokensPerSec: 42, DurationMS: 300, CreatedAt: "2026-12-19T10:00:01.000Z",
	}
	for _, r := range []*db.RunRecord{older, newer} {
		if err := q.CreateRun(context.Background(), r); err != nil {
			t.Fatalf("CreateRun: %v", err)
		}
	}

	// Newest first.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions/"+chat.ID+"/runs", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("runs = %d (%s)", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &page)
	if len(page.Items) != 2 || page.Items[0].ID != "run_newer" || page.Items[1].ID != "run_older" {
		t.Fatalf("runs order = %+v", page.Items)
	}
	got := page.Items[0]
	if got.TokensPerSec != 42 || got.ContextTokens == nil || *got.ContextTokens != 67 ||
		got.ContextLimit == nil || *got.ContextLimit != 262144 || got.DurationMS != 300 ||
		got.InputTokens != 50 || got.OutputTokens != 12 || got.Status != "completed" {
		t.Fatalf("run telemetry = %+v", got)
	}

	// Cursor pagination: limit=1 -> has_more with the older run next.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions/"+chat.ID+"/runs?limit=1", ""))
	_ = json.Unmarshal(rec.Body.Bytes(), &page)
	if len(page.Items) != 1 || page.Items[0].ID != "run_newer" || !page.HasMore || page.NextCursor == nil {
		t.Fatalf("runs page 1 = %+v", page)
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions/"+chat.ID+"/runs?limit=1&cursor="+*page.NextCursor, ""))
	_ = json.Unmarshal(rec.Body.Bytes(), &page)
	if len(page.Items) != 1 || page.Items[0].ID != "run_older" || page.HasMore {
		t.Fatalf("runs page 2 = %+v", page)
	}

	// Unknown session -> 404.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions/sess_nope/runs", ""))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("runs unknown = %d, want 404", rec.Code)
	}
}
