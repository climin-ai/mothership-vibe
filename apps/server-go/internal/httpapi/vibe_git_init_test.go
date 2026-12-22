package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

// TestWorkspaceGitInit (cockpit.md C3): the Vibe consent offer's executor —
// `git init` runs only through this route, on an existing non-git workspace,
// and refuses a folder that already is a repository.
func TestWorkspaceGitInit(t *testing.T) {
	router, q := newVibeRouter(t)
	ctx := context.Background()

	// A folder with no repository.
	dir := filepath.Join(t.TempDir(), "plain")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := q.CreateWorkspace(ctx, &db.Workspace{
		ID: "ws_nogit", Name: "plain", Slug: "plain", LocalPath: dir, IsGitRepo: false,
	}); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces/ws_nogit/git/init", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("git init = %d (%s)", rec.Code, rec.Body.String())
	}
	var dto struct {
		ID         string `json:"id"`
		IsGitRepo  bool   `json:"is_git_repo"`
		GitDefault bool   `json:"-"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &dto); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !dto.IsGitRepo {
		t.Fatalf("workspace still not a git repo: %+v", dto)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		t.Fatalf(".git not created: %v", err)
	}

	// A second call is a 409: the folder is already a repository.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces/ws_nogit/git/init", ""))
	if rec.Code != http.StatusConflict {
		t.Fatalf("second git init = %d (%s), want 409", rec.Code, rec.Body.String())
	}

	// An unknown workspace is a 404.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces/ws_nope/git/init", ""))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("git init on unknown workspace = %d, want 404", rec.Code)
	}
}
