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

func newWorkspaceRouter(t *testing.T) http.Handler {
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
	})
}

func jsonBody(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestWorkspacesRegisterAndLifecycle(t *testing.T) {
	router := newWorkspaceRouter(t)

	dir := filepath.Join(t.TempDir(), "my-app")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	marker := filepath.Join(dir, "keep.txt")
	_ = os.WriteFile(marker, []byte("keep"), 0o644)

	// Auth required.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, loopbackRequest(http.MethodGet, "/api/v1/workspaces"))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated list = %d, want 401", rec.Code)
	}

	// Register folder -> 201 with detected fields.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces", jsonBody(map[string]any{"local_path": dir})))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d (%s)", rec.Code, rec.Body.String())
	}
	var created struct {
		services.WorkspaceDTO
		Detected services.WorkspaceDetected `json:"detected"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if created.Name != "my-app" || created.LocalPath != dir || created.IsGitRepo {
		t.Fatalf("created = %+v", created)
	}
	if created.Detected.DefaultBranch != "main" || created.Detected.IsGitRepo {
		t.Fatalf("detected = %+v", created.Detected)
	}

	// Duplicate path -> 409.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces", jsonBody(map[string]any{"local_path": dir})))
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate status = %d, want 409 (%s)", rec.Code, rec.Body.String())
	}

	// Non-directory path -> 400.
	file := filepath.Join(t.TempDir(), "not-a-dir.txt")
	_ = os.WriteFile(file, []byte("x"), 0o644)
	for _, body := range []string{
		jsonBody(map[string]any{"local_path": file}),
		jsonBody(map[string]any{"local_path": "relative/dir"}),
		jsonBody(map[string]any{"local_path": filepath.Join(t.TempDir(), "missing")}),
		`{not json`,
	} {
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces", body))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body %q status = %d, want 400 (%s)", body, rec.Code, rec.Body.String())
		}
	}

	// List contains the workspace.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d", rec.Code)
	}
	var list struct {
		Items []services.WorkspaceDTO `json:"items"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list.Items) != 1 || list.Items[0].ID != created.ID {
		t.Fatalf("list = %+v", list.Items)
	}

	// Get one.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+created.ID, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("get status = %d", rec.Code)
	}

	// Patch name + mode.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPatch, "/api/v1/workspaces/"+created.ID, `{"name":"Renamed","default_permission_mode":"read_only"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status = %d (%s)", rec.Code, rec.Body.String())
	}
	var patched services.WorkspaceDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &patched)
	if patched.Name != "Renamed" || patched.DefaultPermissionMode != "read_only" {
		t.Fatalf("patched = %+v", patched)
	}

	// Delete -> 200, files untouched, then 404.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodDelete, "/api/v1/workspaces/"+created.ID, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("delete status = %d (%s)", rec.Code, rec.Body.String())
	}
	var del struct {
		ID           string `json:"id"`
		DeletedAt    string `json:"deleted_at"`
		FilesDeleted bool   `json:"files_deleted"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &del)
	if del.ID != created.ID || del.DeletedAt == "" || del.FilesDeleted {
		t.Fatalf("delete body = %+v", del)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("delete removed files: %v", err)
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+created.ID, ""))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get after delete = %d, want 404", rec.Code)
	}

	// Unknown id -> 404.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/ws_nope", ""))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get unknown = %d, want 404", rec.Code)
	}
}
