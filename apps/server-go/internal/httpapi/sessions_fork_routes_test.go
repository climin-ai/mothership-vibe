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

// newForkRouter builds a router like newSessionsRouter but also returns the
// Queries handle so tests can seed messages and runs directly.
func newForkRouter(t *testing.T) (http.Handler, *db.Queries) {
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
	router := NewRouter(Deps{
		Version:      "0.1.0-test",
		StartedAt:    time.Now(),
		Token:        routeTestToken,
		AllowedHosts: AllowedHostsForPort(testPort),
		Secrets:      store,
		Providers:    services.NewProviderService(q, store, nil),
		Workspaces:   services.NewWorkspaceService(q, store),
		Sessions:     services.NewSessionService(q),
	})
	return router, q
}

// seedForkFixture registers a workspace, creates a code session through the
// API and stores five messages (two assistant rows linked to one run) with
// strictly increasing created_at, returning the session and message ids.
func seedForkFixture(t *testing.T, router http.Handler, q *db.Queries) (services.SessionDTO, []string) {
	t.Helper()

	dir := filepath.Join(t.TempDir(), "app")
	_ = os.MkdirAll(dir, 0o755)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces", jsonBody(map[string]any{"local_path": dir})))
	if rec.Code != http.StatusCreated {
		t.Fatalf("workspace create = %d (%s)", rec.Code, rec.Body.String())
	}
	var ws services.WorkspaceDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &ws)

	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions", jsonBody(map[string]any{
		"workspace_id": ws.ID, "kind": "code", "title": "Fix retry logic",
	})))
	if rec.Code != http.StatusCreated {
		t.Fatalf("session create = %d (%s)", rec.Code, rec.Body.String())
	}
	var sess services.SessionDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &sess)

	ctx := context.Background()
	runID := "run_fork_1"
	if err := q.CreateRun(ctx, &db.RunRecord{
		ID: runID, SessionID: sess.ID, ModelID: "climin/code-fast", Status: "completed",
		CreatedAt: "2026-12-20T10:00:00.000Z",
	}); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}

	roles := []string{"user", "assistant", "user", "assistant", "user"}
	ids := make([]string, len(roles))
	for i, role := range roles {
		ids[i] = "msg_fork_" + string(rune('a'+i))
		m := &db.Message{
			ID:        ids[i],
			SessionID: sess.ID,
			Role:      role,
			Content:   role + " message " + string(rune('0'+i)),
			CreatedAt: "2026-12-20T10:00:0" + string(rune('0'+i)) + ".000Z",
		}
		if role == "assistant" {
			m.RunID = &runID
		}
		if err := q.InsertMessage(ctx, m); err != nil {
			t.Fatalf("InsertMessage %d: %v", i, err)
		}
	}
	return sess, ids
}

// forkMessages fetches a session's messages through the API.
func forkMessages(t *testing.T, router http.Handler, sessionID string) []services.MessageDTO {
	t.Helper()
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions/"+sessionID+"/messages", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("messages = %d (%s)", rec.Code, rec.Body.String())
	}
	var page struct {
		Items []services.MessageDTO `json:"items"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &page)
	return page.Items
}

func TestForkSessionByMessageID(t *testing.T) {
	router, q := newForkRouter(t)
	sess, ids := seedForkFixture(t, router, q)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions/"+sess.ID+"/fork",
		`{"message_id":"`+ids[3]+`"}`))
	if rec.Code != http.StatusCreated {
		t.Fatalf("fork by message_id = %d (%s)", rec.Code, rec.Body.String())
	}
	var fork services.SessionDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &fork)
	if fork.ID == "" || fork.ID == sess.ID {
		t.Fatalf("fork id = %q", fork.ID)
	}
	if fork.ParentSessionID == nil || *fork.ParentSessionID != sess.ID {
		t.Fatalf("fork parent_session_id = %v, want %q", fork.ParentSessionID, sess.ID)
	}
	if fork.Kind != sess.Kind || fork.WorkspaceID == nil || *fork.WorkspaceID != *sess.WorkspaceID {
		t.Fatalf("fork kind/workspace not copied: %+v vs %+v", fork, sess)
	}
	if fork.Title != "Fix retry logic (fork)" {
		t.Fatalf("fork title = %q", fork.Title)
	}
	if fork.ModelID != sess.ModelID || fork.Mode != sess.Mode ||
		fork.ReasoningEffort != sess.ReasoningEffort || fork.PermissionMode != sess.PermissionMode {
		t.Fatalf("fork settings not copied: %+v vs %+v", fork, sess)
	}

	// Inclusive cut: message ids[3] is index 3 -> 4 copied messages.
	msgs := forkMessages(t, router, fork.ID)
	if len(msgs) != 4 {
		t.Fatalf("fork messages = %d, want 4", len(msgs))
	}
	for i, m := range msgs {
		if m.Role != []string{"user", "assistant", "user", "assistant"}[i] {
			t.Fatalf("fork message %d role = %q", i, m.Role)
		}
		if m.Content != m.Role+" message "+string(rune('0'+i)) {
			t.Fatalf("fork message %d content = %q", i, m.Content)
		}
		if i > 0 && msgs[i-1].CreatedAt >= m.CreatedAt {
			t.Fatalf("fork messages not in order: %q before %q", msgs[i-1].CreatedAt, m.CreatedAt)
		}
	}
	// run_id is carried over on assistant rows.
	if msgs[1].RunID == nil || *msgs[1].RunID != "run_fork_1" || msgs[3].RunID == nil || *msgs[3].RunID != "run_fork_1" {
		t.Fatalf("fork run_id not copied: %+v %+v", msgs[1], msgs[3])
	}
	// The fork has no runs of its own.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions/"+fork.ID+"/runs", ""))
	var runs struct {
		Items []services.RunDTO `json:"items"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &runs)
	if len(runs.Items) != 0 {
		t.Fatalf("fork runs = %d, want 0", len(runs.Items))
	}

	// Source session untouched: same five messages, same ids and order.
	src := forkMessages(t, router, sess.ID)
	if len(src) != 5 {
		t.Fatalf("source messages = %d, want 5", len(src))
	}
	for i, m := range src {
		if m.ID != ids[i] {
			t.Fatalf("source message %d id = %q, want %q", i, m.ID, ids[i])
		}
	}
}

func TestForkSessionByMessageIndex(t *testing.T) {
	router, q := newForkRouter(t)
	sess, _ := seedForkFixture(t, router, q)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions/"+sess.ID+"/fork",
		`{"message_index":2}`))
	if rec.Code != http.StatusCreated {
		t.Fatalf("fork by index = %d (%s)", rec.Code, rec.Body.String())
	}
	var fork services.SessionDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &fork)
	if fork.ParentSessionID == nil || *fork.ParentSessionID != sess.ID {
		t.Fatalf("fork parent_session_id = %v, want %q", fork.ParentSessionID, sess.ID)
	}
	if fork.Kind != "code" || fork.WorkspaceID == nil || *fork.WorkspaceID != *sess.WorkspaceID {
		t.Fatalf("fork kind/workspace not copied: %+v", fork)
	}
	// Inclusive cut at index 2 -> 3 copied messages.
	if msgs := forkMessages(t, router, fork.ID); len(msgs) != 3 {
		t.Fatalf("fork messages = %d, want 3", len(msgs))
	}

	// Index 0 copies exactly one message.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions/"+sess.ID+"/fork",
		`{"message_index":0}`))
	if rec.Code != http.StatusCreated {
		t.Fatalf("fork by index 0 = %d (%s)", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &fork)
	if msgs := forkMessages(t, router, fork.ID); len(msgs) != 1 {
		t.Fatalf("fork at index 0 messages = %d, want 1", len(msgs))
	}
}

func TestForkSessionValidationAndNotFound(t *testing.T) {
	router, q := newForkRouter(t)
	sess, ids := seedForkFixture(t, router, q)

	// Both or neither field -> 400 VALIDATION_ERROR; malformed/unknown fields -> 400.
	for _, body := range []string{
		`{"message_id":"` + ids[0] + `","message_index":0}`,
		`{}`,
		`{not json`,
		`{"nope":1}`,
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions/"+sess.ID+"/fork", body))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body %q status = %d, want 400 (%s)", body, rec.Code, rec.Body.String())
		}
	}

	// Unknown session -> 404.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions/sess_nope/fork", `{"message_index":0}`))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown session = %d, want 404", rec.Code)
	}
	// Out-of-range index -> 404.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions/"+sess.ID+"/fork", `{"message_index":99}`))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("out-of-range index = %d, want 404", rec.Code)
	}
	// Message id from another session -> 404.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions/"+sess.ID+"/fork", `{"message_id":"msg_elsewhere"}`))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown message_id = %d, want 404", rec.Code)
	}

	// None of the 400/404 attempts created anything: the source still has its
	// five messages and only one session exists for the workspace.
	if msgs := forkMessages(t, router, sess.ID); len(msgs) != 5 {
		t.Fatalf("source messages = %d, want 5", len(msgs))
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions?workspace_id="+*sess.WorkspaceID, ""))
	var list struct {
		Items []services.SessionDTO `json:"items"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list.Items) != 1 || list.Items[0].ID != sess.ID {
		t.Fatalf("workspace sessions after failed forks = %+v", list.Items)
	}
}
