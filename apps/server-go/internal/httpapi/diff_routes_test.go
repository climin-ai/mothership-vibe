package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

// initGitWorkspace creates a committed git repository and returns its folder.
func initGitWorkspace(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	runGitHTTP(t, dir, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("alpha\n"), 0o644); err != nil {
		t.Fatalf("write a.txt: %v", err)
	}
	runGitHTTP(t, dir, "add", "-A")
	runGitHTTP(t, dir, "commit", "-q", "-m", "initial")
	return dir
}

func runGitHTTP(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v (%s)", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// setupGitSession creates a provider, registers dir as a workspace and opens a
// code session on it.
func setupGitSession(t *testing.T, env *chatTestEnv, baseURL, dir string) (sessionID, workspaceID string) {
	t.Helper()
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/providers", jsonBody(map[string]any{
		"name": "Fake LLM", "slug": "fake-llm", "base_url": baseURL, "api_key": "k", "default_model": "fake-model",
	})))
	var prov services.ProviderDTO
	switch rec.Code {
	case http.StatusCreated:
		_ = json.Unmarshal(rec.Body.Bytes(), &prov)
	case http.StatusConflict:
		// A previous setupGitSession call in the same test already created it.
		rec = httptest.NewRecorder()
		env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/providers", ""))
		var list struct {
			Items []services.ProviderDTO `json:"items"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &list)
		for _, p := range list.Items {
			if p.Slug == "fake-llm" {
				prov = p
			}
		}
	default:
		t.Fatalf("create provider = %d (%s)", rec.Code, rec.Body.String())
	}
	if prov.ID == "" {
		t.Fatalf("no fake-llm provider: %s", rec.Body.String())
	}
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces", jsonBody(map[string]any{"local_path": dir})))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create workspace = %d (%s)", rec.Code, rec.Body.String())
	}
	var ws services.WorkspaceDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &ws)
	if !ws.IsGitRepo {
		t.Fatalf("workspace not detected as a git repo: %+v", ws)
	}
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions", jsonBody(map[string]any{
		"kind": "code", "provider_id": prov.ID, "workspace_id": ws.ID,
	})))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create session = %d (%s)", rec.Code, rec.Body.String())
	}
	var sess services.SessionDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &sess)
	return sess.ID, ws.ID
}

func TestChatTurnSnapshotAndRevertHTTP(t *testing.T) {
	dir := initGitWorkspace(t)
	llm := newFakeLLM(t,
		[]string{
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"a.txt\",\"content\":\"agent\\n\"}"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":1,"id":"call_2","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"new.txt\",\"content\":\"new\\n\"}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":5}}`,
		},
		[]string{
			`{"choices":[{"delta":{"content":"Edited the files."}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":30,"completion_tokens":4}}`,
		},
	)
	env := newChatTestEnv(t)
	sessionID, workspaceID := setupGitSession(t, env, llm.baseURL(), dir)
	ctx := context.Background()

	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", chatBody(sessionID, workspaceID, "Edit a.txt")))
	if rec.Code != http.StatusOK {
		t.Fatalf("chat status = %d (%s)", rec.Code, rec.Body.String())
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(raw) != "agent\n" {
		t.Fatalf("a.txt after turn = %q", raw)
	}
	if _, err := os.Stat(filepath.Join(dir, "new.txt")); err != nil {
		t.Fatalf("new.txt not written: %v", err)
	}

	// A pre-turn snapshot row exists, bound to the run and session.
	snaps, err := env.q.ListTurnSnapshots(ctx, sessionID)
	if err != nil {
		t.Fatalf("ListTurnSnapshots: %v", err)
	}
	if len(snaps) != 1 {
		t.Fatalf("turn snapshots = %d, want 1", len(snaps))
	}
	snap := snaps[0]
	if snap.WorkspaceID != workspaceID || snap.RunID == nil || snap.RevertedAt != nil ||
		len(snap.SnapshotRef) != 40 || len(snap.BaseHead) != 40 {
		t.Fatalf("snapshot = %+v", snap)
	}
	run, err := env.q.GetRun(ctx, *snap.RunID)
	if err != nil || run.Status != "completed" {
		t.Fatalf("snapshot run = %+v (err=%v)", run, err)
	}

	// GET /sessions/{id}/runs exposes the run's turn snapshot (the UI's Revert
	// this turn target); GET /sessions/{id}/messages exposes each message's run_id.
	runsRec := httptest.NewRecorder()
	env.router.ServeHTTP(runsRec, authedRequest(http.MethodGet, "/api/v1/sessions/"+sessionID+"/runs", ""))
	if runsRec.Code != http.StatusOK {
		t.Fatalf("runs status = %d (%s)", runsRec.Code, runsRec.Body.String())
	}
	var runsResp struct {
		Items []services.RunDTO `json:"items"`
	}
	if err := json.Unmarshal(runsRec.Body.Bytes(), &runsResp); err != nil {
		t.Fatalf("runs JSON: %v", err)
	}
	if len(runsResp.Items) != 1 || runsResp.Items[0].TurnSnapshotID == nil || *runsResp.Items[0].TurnSnapshotID != snap.ID ||
		runsResp.Items[0].TurnRevertedAt != nil {
		t.Fatalf("runs response = %+v", runsResp.Items)
	}
	msgsRec := httptest.NewRecorder()
	env.router.ServeHTTP(msgsRec, authedRequest(http.MethodGet, "/api/v1/sessions/"+sessionID+"/messages", ""))
	var msgsResp struct {
		Items []services.MessageDTO `json:"items"`
	}
	if err := json.Unmarshal(msgsRec.Body.Bytes(), &msgsResp); err != nil {
		t.Fatalf("messages JSON: %v", err)
	}
	assistantWithRun := 0
	for _, m := range msgsResp.Items {
		if m.Role == "assistant" && m.RunID != nil && *m.RunID == *snap.RunID {
			assistantWithRun++
		}
		if m.Role == "user" && m.RunID != nil {
			t.Fatalf("user message should not carry a run_id: %+v", m)
		}
	}
	if assistantWithRun == 0 {
		t.Fatalf("assistant messages lack run_id: %+v", msgsResp.Items)
	}

	// Diff since the snapshot shows exactly the turn's edits.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/diff?turn_snapshot_id="+snap.ID, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("diff status = %d (%s)", rec.Code, rec.Body.String())
	}
	var diff services.DiffResult
	if err := json.Unmarshal(rec.Body.Bytes(), &diff); err != nil {
		t.Fatalf("diff JSON: %v", err)
	}
	if diff.Clean || diff.TurnSnapshotID != snap.ID || !strings.HasPrefix(diff.SnapshotID, "snap_") ||
		diff.Head != snap.BaseHead || diff.Branch != "main" {
		t.Fatalf("diff meta = %+v", diff)
	}
	paths := make([]string, 0, len(diff.Files))
	for _, f := range diff.Files {
		paths = append(paths, f.Path+":"+f.Status)
	}
	if len(diff.Files) != 2 {
		t.Fatalf("diff files = %v", paths)
	}
	joined := strings.Join(paths, ",")
	if !strings.Contains(joined, "a.txt:modified") || !strings.Contains(joined, "new.txt:added") {
		t.Fatalf("diff files = %v", paths)
	}

	// Revert restores the working tree + index and stamps reverted_at.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/revert",
		jsonBody(map[string]any{"turn_snapshot_id": snap.ID, "confirm": true})))
	if rec.Code != http.StatusOK {
		t.Fatalf("revert status = %d (%s)", rec.Code, rec.Body.String())
	}
	var reverted services.RevertResult
	if err := json.Unmarshal(rec.Body.Bytes(), &reverted); err != nil {
		t.Fatalf("revert JSON: %v", err)
	}
	if reverted.TurnSnapshotID != snap.ID || reverted.RevertedAt == "" || reverted.Head != snap.BaseHead || !reverted.Clean {
		t.Fatalf("revert result = %+v", reverted)
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(raw) != "alpha\n" {
		t.Fatalf("a.txt after revert = %q", raw)
	}
	if _, err := os.Stat(filepath.Join(dir, "new.txt")); !os.IsNotExist(err) {
		t.Fatalf("new.txt still exists after revert (err=%v)", err)
	}
	if status := runGitHTTP(t, dir, "status", "--porcelain"); status != "" {
		t.Fatalf("git status after revert = %q, want clean", status)
	}
	row, err := env.q.GetTurnSnapshot(ctx, snap.ID)
	if err != nil {
		t.Fatalf("GetTurnSnapshot: %v", err)
	}
	if row.RevertedAt == nil || *row.RevertedAt != reverted.RevertedAt {
		t.Fatalf("reverted_at = %v, want %q", row.RevertedAt, reverted.RevertedAt)
	}
	// The runs list now reports the revert time.
	runsRec = httptest.NewRecorder()
	env.router.ServeHTTP(runsRec, authedRequest(http.MethodGet, "/api/v1/sessions/"+sessionID+"/runs", ""))
	runsResp = struct {
		Items []services.RunDTO `json:"items"`
	}{}
	_ = json.Unmarshal(runsRec.Body.Bytes(), &runsResp)
	if len(runsResp.Items) != 1 || runsResp.Items[0].TurnRevertedAt == nil || *runsResp.Items[0].TurnRevertedAt != reverted.RevertedAt {
		t.Fatalf("runs after revert = %+v", runsResp.Items)
	}

	// Diff since the snapshot is clean now.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/diff?turn_snapshot_id="+snap.ID, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("diff after revert status = %d (%s)", rec.Code, rec.Body.String())
	}
	var cleanDiff services.DiffResult
	_ = json.Unmarshal(rec.Body.Bytes(), &cleanDiff)
	if !cleanDiff.Clean || len(cleanDiff.Files) != 0 {
		t.Fatalf("diff after revert = %+v", cleanDiff)
	}

	// Second revert → 409 CONFLICT.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/revert",
		jsonBody(map[string]any{"turn_snapshot_id": snap.ID, "confirm": true})))
	if rec.Code != http.StatusConflict {
		t.Fatalf("second revert status = %d (%s), want 409", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), CodeConflict) {
		t.Fatalf("second revert body = %s", rec.Body.String())
	}
}

func TestWorkspaceDiffAndRevertErrors(t *testing.T) {
	dir := initGitWorkspace(t)
	env := newChatTestEnv(t)
	llm := newFakeLLM(t, []string{`{"choices":[{"delta":{},"finish_reason":"stop"}]}`})
	_, workspaceID := setupGitSession(t, env, llm.baseURL(), dir)

	// Working-tree diff without a snapshot.
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("edited\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/diff", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("diff status = %d (%s)", rec.Code, rec.Body.String())
	}
	var diff services.DiffResult
	_ = json.Unmarshal(rec.Body.Bytes(), &diff)
	if diff.Clean || len(diff.Files) != 1 || diff.Files[0].Path != "a.txt" || diff.TurnSnapshotID != "" {
		t.Fatalf("diff = %+v", diff)
	}

	// Bad staged value → 400.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/diff?staged=maybe", ""))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), CodeValidationError) {
		t.Fatalf("bad staged = %d (%s)", rec.Code, rec.Body.String())
	}
	// Unknown workspace → 404; unknown snapshot → 404.
	for _, path := range []string{
		"/api/v1/workspaces/ws_nope/diff",
		"/api/v1/workspaces/" + workspaceID + "/diff?turn_snapshot_id=ts_nope",
	} {
		rec = httptest.NewRecorder()
		env.router.ServeHTTP(rec, authedRequest(http.MethodGet, path, ""))
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), CodeNotFound) {
			t.Fatalf("GET %s = %d (%s), want 404", path, rec.Code, rec.Body.String())
		}
	}

	// Revert validation: malformed JSON, confirm false, missing id → 400.
	for _, body := range []string{
		`{`,
		`{"turn_snapshot_id":"ts_x","confirm":false}`,
		`{"confirm":true}`,
	} {
		rec = httptest.NewRecorder()
		env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/revert", body))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), CodeValidationError) {
			t.Fatalf("revert %s = %d (%s), want 400", body, rec.Code, rec.Body.String())
		}
	}
	// Unknown snapshot / workspace → 404.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/revert",
		`{"turn_snapshot_id":"ts_nope","confirm":true}`))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown snapshot revert = %d (%s)", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces/ws_nope/revert",
		`{"turn_snapshot_id":"ts_x","confirm":true}`))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown workspace revert = %d (%s)", rec.Code, rec.Body.String())
	}
	// The rejected requests left the working tree untouched.
	if raw, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(raw) != "edited\n" {
		t.Fatalf("a.txt changed by rejected requests: %q", raw)
	}

	// Non-git workspace → 422 UNPROCESSABLE on diff.
	plainDir := filepath.Join(t.TempDir(), "plain")
	if err := os.MkdirAll(plainDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces", jsonBody(map[string]any{"local_path": plainDir})))
	if rec.Code != http.StatusCreated {
		t.Fatalf("plain workspace = %d (%s)", rec.Code, rec.Body.String())
	}
	var plain services.WorkspaceDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &plain)
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+plain.ID+"/diff", ""))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), CodeUnprocessable) {
		t.Fatalf("plain diff = %d (%s), want 422", rec.Code, rec.Body.String())
	}
}

func TestWorkspaceRevertForeignSnapshotConflict(t *testing.T) {
	dirA := initGitWorkspace(t)
	dirB := initGitWorkspace(t)
	env := newChatTestEnv(t)
	llm := newFakeLLM(t, []string{`{"choices":[{"delta":{},"finish_reason":"stop"}]}`})
	sessB, wsB := setupGitSession(t, env, llm.baseURL(), dirB)
	_, wsA := setupGitSession(t, env, llm.baseURL(), dirA)

	snapB, err := env.snapshots.Capture(context.Background(), wsB, sessB, "")
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces/"+wsA+"/revert",
		jsonBody(map[string]any{"turn_snapshot_id": snapB.ID, "confirm": true})))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), CodeConflict) {
		t.Fatalf("foreign revert = %d (%s), want 409", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+wsA+"/diff?turn_snapshot_id="+snapB.ID, ""))
	if rec.Code != http.StatusConflict {
		t.Fatalf("foreign diff = %d (%s), want 409", rec.Code, rec.Body.String())
	}
	// The snapshot of wsB is untouched.
	row, err := env.q.GetTurnSnapshot(context.Background(), snapB.ID)
	if err != nil || row.RevertedAt != nil {
		t.Fatalf("snapB = %+v (err=%v)", row, err)
	}
}

func TestWorkspaceDiffReviewEndpoint(t *testing.T) {
	dir := initGitWorkspace(t)
	env := newChatTestEnv(t)
	llm := newFakeLLM(t, []string{`{"choices":[{"delta":{},"finish_reason":"stop"}]}`})
	_, workspaceID := setupGitSession(t, env, llm.baseURL(), dir)

	getDiff := func(query string) services.DiffResult {
		t.Helper()
		rec := httptest.NewRecorder()
		env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/diff"+query, ""))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET diff%s = %d (%s)", query, rec.Code, rec.Body.String())
		}
		var out services.DiffResult
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("diff JSON: %v", err)
		}
		return out
	}
	paths := func(files []services.DiffFile) string {
		out := make([]string, 0, len(files))
		for _, f := range files {
			out = append(out, f.Path+":"+f.Status)
		}
		return strings.Join(out, ",")
	}

	// Clean tree.
	clean := getDiff("")
	if !clean.Clean || len(clean.Files) != 0 || len(clean.CollapsedFiles) != 0 || clean.Truncated ||
		!strings.HasPrefix(clean.SnapshotID, "snap_") || clean.Head == "" || clean.Branch != "main" {
		t.Fatalf("clean diff = %+v", clean)
	}

	// Unstaged modification + a new untracked file.
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("changed\n"), 0o644); err != nil {
		t.Fatalf("write a.txt: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("brand new\n"), 0o644); err != nil {
		t.Fatalf("write new.txt: %v", err)
	}
	first := getDiff("")
	if first.Clean || paths(first.Files) != "a.txt:modified,new.txt:added" {
		t.Fatalf("working diff files = %q", paths(first.Files))
	}
	if first.Files[0].Additions != 1 || first.Files[0].Deletions != 1 || len(first.Files[0].Hunks) != 1 {
		t.Fatalf("a.txt = %+v", first.Files[0])
	}
	// snapshot_id is stable for the same tree and changes when a file changes.
	if second := getDiff(""); second.SnapshotID != first.SnapshotID {
		t.Fatalf("snapshot_id changed for the same tree: %q vs %q", first.SnapshotID, second.SnapshotID)
	}
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("edited again\n"), 0o644); err != nil {
		t.Fatalf("write new.txt: %v", err)
	}
	edited := getDiff("")
	if edited.SnapshotID == first.SnapshotID {
		t.Fatalf("snapshot_id did not change after an edit: %q", edited.SnapshotID)
	}

	// Staged diff shows only the index (a.txt), never untracked new.txt.
	runGitHTTP(t, dir, "add", "a.txt")
	staged := getDiff("?staged=true")
	if paths(staged.Files) != "a.txt:modified" {
		t.Fatalf("staged diff files = %q, want only a.txt", paths(staged.Files))
	}
	if staged.SnapshotID == edited.SnapshotID {
		t.Fatal("staged review shares the working-tree snapshot_id")
	}
	// The default diff still covers staged + unstaged + new.
	if working := getDiff(""); paths(working.Files) != "a.txt:modified,new.txt:added" {
		t.Fatalf("working diff after staging = %q", paths(working.Files))
	}

	// Lockfiles are collapsed but counted (additions/deletions kept, no hunks).
	if err := os.WriteFile(filepath.Join(dir, "pnpm-lock.yaml"), []byte("lockfileVersion: 9\npackages:\n  a: 1\n  b: 2\n"), 0o644); err != nil {
		t.Fatalf("write lockfile: %v", err)
	}
	withLock := getDiff("")
	if len(withLock.CollapsedFiles) != 1 {
		t.Fatalf("collapsed_files = %+v", withLock.CollapsedFiles)
	}
	lock := withLock.CollapsedFiles[0]
	if lock.Path != "pnpm-lock.yaml" || lock.Status != "added" || !lock.Collapsed || lock.Additions != 4 || len(lock.Hunks) != 0 {
		t.Fatalf("collapsed lockfile = %+v", lock)
	}
	for _, f := range withLock.Files {
		if f.Path == "pnpm-lock.yaml" {
			t.Fatalf("lockfile leaked into files: %+v", f)
		}
	}
	if withLock.SnapshotID == edited.SnapshotID {
		t.Fatal("snapshot_id ignored the lockfile change")
	}

	// A diff over 250 KB is capped and flagged truncated.
	var big strings.Builder
	for i := 0; i < 20000; i++ {
		fmt.Fprintf(&big, "line %05d padding to push the diff past the 250 KB preview cap\n", i)
	}
	if err := os.WriteFile(filepath.Join(dir, "big.txt"), []byte(big.String()), 0o644); err != nil {
		t.Fatalf("write big.txt: %v", err)
	}
	huge := getDiff("")
	if !huge.Truncated || huge.Bytes <= services.DiffPreviewCapBytes {
		t.Fatalf("big diff truncated=%v bytes=%d, want > %d", huge.Truncated, huge.Bytes, services.DiffPreviewCapBytes)
	}
	if huge.Clean {
		t.Fatal("big diff should not be clean")
	}
}

func TestWorkspaceRevertDiscardFormHTTP(t *testing.T) {
	dir := initGitWorkspace(t)
	env := newChatTestEnv(t)
	llm := newFakeLLM(t, []string{`{"choices":[{"delta":{},"finish_reason":"stop"}]}`})
	_, workspaceID := setupGitSession(t, env, llm.baseURL(), dir)

	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("edited\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	snapshotID := getDiffSnapshotID(t, env, workspaceID)

	// Discard form: {snapshot_id} restores the working tree + index to HEAD.
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/revert",
		jsonBody(map[string]any{"snapshot_id": snapshotID})))
	if rec.Code != http.StatusOK {
		t.Fatalf("discard = %d (%s)", rec.Code, rec.Body.String())
	}
	var res services.DiscardResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("discard JSON: %v", err)
	}
	if !res.Reverted || res.WorkspaceID != workspaceID || res.SnapshotID != snapshotID {
		t.Fatalf("discard result = %+v", res)
	}
	if got := strings.Join(res.RevertedPaths, ","); got != "a.txt,new.txt" {
		t.Fatalf("reverted_paths = %v", res.RevertedPaths)
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(raw) != "alpha\n" {
		t.Fatalf("a.txt = %q, want HEAD content", raw)
	}
	if _, err := os.Stat(filepath.Join(dir, "new.txt")); !os.IsNotExist(err) {
		t.Fatalf("new.txt still exists after discard (err=%v)", err)
	}
	if status := runGitHTTP(t, dir, "status", "--porcelain"); status != "" {
		t.Fatalf("git status after discard = %q, want clean", status)
	}

	// A snapshot from before a later edit → 409 CONFLICT, tree untouched.
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("reviewed\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	stale := getDiffSnapshotID(t, env, workspaceID)
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("changed after review\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/revert",
		jsonBody(map[string]any{"snapshot_id": stale})))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), CodeConflict) {
		t.Fatalf("stale discard = %d (%s), want 409", rec.Code, rec.Body.String())
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(raw) != "changed after review\n" {
		t.Fatalf("stale discard touched the tree: %q", raw)
	}
}

func TestCheckpointRoutes(t *testing.T) {
	env := newChatTestEnv(t)
	id, _ := setupGitSession(t, env, "https://example.com", initGitWorkspace(t))
	url := "/api/v1/sessions/" + id + "/checkpoints"
	call := func(method, path, body string, want int) string {
		t.Helper()
		rec := httptest.NewRecorder()
		env.router.ServeHTTP(rec, authedRequest(method, path, body))
		if rec.Code != want {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}
	call("POST", url, `{"label":"Before edit"}`, 201)
	var list struct {
		Items []services.Checkpoint `json:"items"`
	}
	if err := json.Unmarshal([]byte(call("GET", url, "", 200)), &list); err != nil || len(list.Items) != 1 || list.Items[0].Kind != "manual" {
		t.Fatal(list, err)
	}
	restore := url + "/" + list.Items[0].ID + "/restore"
	call("POST", restore, `{"confirm":false}`, 400)
	call("POST", restore, `{"confirm":true}`, 200)
}
