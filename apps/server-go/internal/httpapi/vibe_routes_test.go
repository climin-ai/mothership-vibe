package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

// newVibeRouter: a router with the session service over a migrated temp DB.
func newVibeRouter(t *testing.T) (http.Handler, *db.Queries) {
	t.Helper()
	conn, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.Run(context.Background(), conn, db.Migrations); err != nil {
		t.Fatalf("db.Run: %v", err)
	}
	q := db.NewQueries(conn)
	deps := Deps{
		Version:      "0.1.0-test",
		StartedAt:    time.Now(),
		Token:        routeTestToken,
		AllowedHosts: AllowedHostsForPort(testPort),
		Sessions:     services.NewSessionService(q),
		Workspaces:   services.NewWorkspaceService(q, nil),
	}
	return NewRouter(deps), q
}

// seedVibeWorkspace registers a workspace directly and returns its id.
func seedVibeWorkspace(t *testing.T, q *db.Queries) string {
	t.Helper()
	if err := q.CreateWorkspace(context.Background(), &db.Workspace{
		ID: "ws_vibe", Name: "vibe", Slug: "vibe", LocalPath: t.TempDir(), IsGitRepo: true,
	}); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	return "ws_vibe"
}

func TestVibeSessionCreateAndGate(t *testing.T) {
	router, q := newVibeRouter(t)
	wsID := seedVibeWorkspace(t, q)

	// A vibe session requires a workspace.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions", jsonBody(map[string]any{"kind": "vibe"})))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("vibe without workspace = %d (%s)", rec.Code, rec.Body.String())
	}

	// Created with a workspace: kind vibe, folder jail, plan mode, no approval.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions", jsonBody(map[string]any{
		"workspace_id": wsID, "kind": "vibe",
	})))
	if rec.Code != http.StatusCreated {
		t.Fatalf("vibe create = %d (%s)", rec.Code, rec.Body.String())
	}
	var session services.SessionDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &session); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if session.Kind != "vibe" || session.Mode != "plan" || session.PermissionMode != "folder_jail" {
		t.Fatalf("vibe session wrong: %+v", session)
	}
	if session.PlanApprovedAt != nil {
		t.Fatalf("fresh vibe session must not be plan-approved: %+v", session)
	}

	// A hand-crafted create cannot widen the permission mode.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions", jsonBody(map[string]any{
		"workspace_id": wsID, "kind": "vibe", "permission_mode": "full_disk",
	})))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("vibe create with full_disk = %d (%s)", rec.Code, rec.Body.String())
	}

	// ...nor via PATCH.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPatch, "/api/v1/sessions/"+session.ID, jsonBody(map[string]any{
		"permission_mode": "extended_path",
	})))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("vibe patch full_disk = %d (%s)", rec.Code, rec.Body.String())
	}

	// ...and the guided modes only: no `next`.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPatch, "/api/v1/sessions/"+session.ID, jsonBody(map[string]any{
		"mode": "next",
	})))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("vibe patch mode next = %d (%s)", rec.Code, rec.Body.String())
	}

	// GET /sessions?kind=vibe accepts the new kind.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions?kind=vibe", ""))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), session.ID) {
		t.Fatalf("list vibe sessions = %d (%s)", rec.Code, rec.Body.String())
	}

	// Convert to code keeps messages and checkpoints, and lands in build.
	ctx := context.Background()
	if err := q.CreateSession(ctx, &db.Session{ID: "sess_msg_src", WorkspaceID: &wsID, Kind: "vibe", Title: "t", ModelID: "m", Mode: "plan"}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions/"+session.ID+"/convert", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("convert = %d (%s)", rec.Code, rec.Body.String())
	}
	var converted services.SessionDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &converted); err != nil {
		t.Fatalf("unmarshal convert: %v", err)
	}
	if converted.Kind != "code" || converted.Mode != "build" || converted.WorkspaceID == nil || *converted.WorkspaceID != wsID {
		t.Fatalf("converted session wrong: %+v", converted)
	}

	// A code session cannot convert (vibe → code only).
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions/"+session.ID+"/convert", ""))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("convert a code session = %d (%s)", rec.Code, rec.Body.String())
	}
}
