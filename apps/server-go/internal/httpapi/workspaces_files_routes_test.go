package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestWorkspaceFilesRoutes covers GET /workspaces/{id}/files (the inspector
// Files tree) and GET /workspaces/{id}/file (the read-only preview) — the
// routes the web app calls on every file open; they used to answer 404
// "Route not found".
func TestWorkspaceFilesRoutes(t *testing.T) {
	router := newWorkspaceRouter(t)

	// Fixture repo: tracked + staged + untracked + ignored + protected files.
	dir := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(filepath.Join(dir, "src", "nested"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, path), []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	write("README.md", "# repo\n")
	write("src/main.go", "package main\n")
	write("src/nested/deep.txt", "deep\n")
	write(".env", "SECRET=1\n")
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v", args, out)
		}
	}
	git("init", "-b", "main")
	git("config", "user.email", "test@example.invalid")
	git("config", "user.name", "Test")
	git("add", "README.md", "src/main.go")
	git("commit", "-m", "init")
	write("modified.txt", "changed later\n")
	git("add", "modified.txt")
	write("untracked.txt", "new\n")
	write("ignored.log", "noise\n")
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("*.log\n"), 0o644); err != nil {
		t.Fatalf("gitignore: %v", err)
	}

	// Register the workspace.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces", jsonBody(map[string]any{"local_path": dir})))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d (%s)", rec.Code, rec.Body.String())
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}

	// --- GET /files: the whole tree (default depth 5) ----------------------
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+created.ID+"/files", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("files status = %d (%s)", rec.Code, rec.Body.String())
	}
	var list struct {
		WorkspaceID string                `json:"workspace_id"`
		Files       []workspaceFilesEntry `json:"files"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if list.WorkspaceID != created.ID {
		t.Fatalf("workspace_id = %q", list.WorkspaceID)
	}
	paths := map[string]workspaceFilesEntry{}
	for _, entry := range list.Files {
		paths[entry.Path] = entry
	}
	for _, want := range []string{"README.md", "src", "src/main.go", "src/nested", "src/nested/deep.txt", "modified.txt", "untracked.txt", ".gitignore"} {
		if _, ok := paths[want]; !ok {
			t.Fatalf("files missing %q: %+v", want, list.Files)
		}
	}
	if paths["README.md"].Type != "file" || paths["src"].Type != "dir" {
		t.Fatalf("types wrong: %+v", paths)
	}
	// Ignored (*.log via .gitignore) and protected (.env) never appear.
	if _, ok := paths["ignored.log"]; ok {
		t.Fatal("ignored file listed")
	}
	if _, ok := paths[".env"]; ok {
		t.Fatal("protected .env listed")
	}
	// Git statuses surface.
	if paths["modified.txt"].GitStatus != "added" {
		t.Fatalf("modified.txt status = %q, want added (staged)", paths["modified.txt"].GitStatus)
	}
	if paths["untracked.txt"].GitStatus != "untracked" {
		t.Fatalf("untracked.txt status = %q", paths["untracked.txt"].GitStatus)
	}
	if paths["README.md"].GitStatus != "" {
		t.Fatalf("clean README status = %q", paths["README.md"].GitStatus)
	}

	// Scoped by path.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+created.ID+"/files?path=src", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("scoped status = %d (%s)", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	for _, entry := range list.Files {
		if entry.Path != "main.go" && entry.Path != "nested" && entry.Path != "nested/deep.txt" {
			t.Fatalf("scoped list has %q", entry.Path)
		}
	}

	// Depth cap: depth 1 lists only the root's own children.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+created.ID+"/files?max_depth=1", ""))
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	for _, entry := range list.Files {
		if entry.Path == "nested/deep.txt" || entry.Path == "main.go" {
			t.Fatalf("depth 1 listed %q", entry.Path)
		}
	}

	// Traversal refused.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+created.ID+"/files?path=../", ""))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("traversal status = %d (%s)", rec.Code, rec.Body.String())
	}
	// Missing workspace.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/ws_missing/files", ""))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing workspace status = %d", rec.Code)
	}

	// --- GET /file: preview -------------------------------------------------
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+created.ID+"/file?path=src/main.go", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("file status = %d (%s)", rec.Code, rec.Body.String())
	}
	var preview struct {
		Path       string `json:"path"`
		Content    string `json:"content"`
		StartLine  int    `json:"start_line"`
		EndLine    int    `json:"end_line"`
		Truncated  bool   `json:"truncated"`
		TotalLines int    `json:"total_lines"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &preview); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if preview.Content != "package main" || preview.TotalLines != 1 || preview.Truncated {
		t.Fatalf("preview = %+v", preview)
	}

	// Line window + truncation flag.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+created.ID+"/file?path=README.md", ""))
	if err := json.Unmarshal(rec.Body.Bytes(), &preview); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if preview.Content != "# repo" || preview.Truncated {
		t.Fatalf("readme preview = %+v", preview)
	}

	// Missing path → 400; traversal → 403; protected path → 404 (never listed)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+created.ID+"/file", ""))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("no path status = %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+created.ID+"/file?path=../../etc/passwd", ""))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("traversal file status = %d (%s)", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+created.ID+"/file?path=.env", ""))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("protected file status = %d, want 404", rec.Code)
	}

	// Binary file → 422.
	if err := os.WriteFile(filepath.Join(dir, "blob.bin"), []byte{0x00, 0x01, 0x02}, 0o644); err != nil {
		t.Fatalf("write binary: %v", err)
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+created.ID+"/file?path=blob.bin", ""))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("binary status = %d, want 422", rec.Code)
	}
}
