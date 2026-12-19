package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

type fakeGitHubHTTP struct {
	mu      sync.Mutex
	calls   []fakeGitHubHTTPCall
	respond func(call int, w http.ResponseWriter, r *http.Request)
	srv     *httptest.Server
}

type fakeGitHubHTTPCall struct {
	Method string
	Path   string
	Auth   string
	Body   map[string]any
}

func newFakeGitHubHTTP(t *testing.T, respond func(call int, w http.ResponseWriter, r *http.Request)) *fakeGitHubHTTP {
	t.Helper()
	f := &fakeGitHubHTTP{respond: respond}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		idx := len(f.calls)
		f.calls = append(f.calls, fakeGitHubHTTPCall{Method: r.Method, Path: r.URL.Path, Auth: r.Header.Get("Authorization"), Body: body})
		respond := f.respond
		f.mu.Unlock()
		if respond != nil {
			respond(idx, w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprint(w, `{"number":42,"html_url":"https://github.com/climin-ai/demo/pull/42","state":"open"}`)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeGitHubHTTP) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeGitHubHTTP) setRespond(respond func(call int, w http.ResponseWriter, r *http.Request)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.respond = respond
}

// setupPRWorkspace prepares a git workspace whose origin is a GitHub URL
// rewritten to a local bare remote, registers it through the API, creates a
// Code session and (optionally) saves the workspace PAT.
func setupPRWorkspace(t *testing.T, env *chatTestEnv, withPAT bool) (workspaceID, sessionID, dir, bare string) {
	t.Helper()
	dir = initGitWorkspace(t)
	bare = filepath.Join(t.TempDir(), "remote.git")
	if err := os.MkdirAll(bare, 0o755); err != nil {
		t.Fatalf("mkdir bare: %v", err)
	}
	runGitHTTP(t, bare, "init", "--bare", "-q")
	runGitHTTP(t, dir, "remote", "add", "origin", "https://github.com/climin-ai/demo.git")
	runGitHTTP(t, dir, "config", "url.file://"+bare+".insteadOf", "https://github.com/climin-ai/demo.git")

	llm := newFakeLLM(t, []string{`{"choices":[{"delta":{},"finish_reason":"stop"}]}`})
	sessionID, workspaceID = setupGitSession(t, env, llm.baseURL(), dir)
	if withPAT {
		rec := httptest.NewRecorder()
		env.router.ServeHTTP(rec, authedRequest(http.MethodPatch, "/api/v1/workspaces/"+workspaceID,
			jsonBody(map[string]any{"github_pat": "ghp_http_test_token"})))
		if rec.Code != http.StatusOK {
			t.Fatalf("set PAT = %d (%s)", rec.Code, rec.Body.String())
		}
	}
	return workspaceID, sessionID, dir, bare
}

func getDiffSnapshotID(t *testing.T, env *chatTestEnv, workspaceID string) string {
	t.Helper()
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/diff", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET diff = %d (%s)", rec.Code, rec.Body.String())
	}
	var diff services.DiffResult
	if err := json.Unmarshal(rec.Body.Bytes(), &diff); err != nil {
		t.Fatalf("diff JSON: %v", err)
	}
	return diff.SnapshotID
}

func postPR(t *testing.T, env *chatTestEnv, workspaceID, body, idempotencyKey string) *httptest.ResponseRecorder {
	t.Helper()
	req := authedRequest(http.MethodPost, "/api/v1/workspaces/"+workspaceID+"/pr", body)
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, req)
	return rec
}

func TestWorkspacePRShipAndListHTTP(t *testing.T) {
	env := newChatTestEnv(t)
	gh := newFakeGitHubHTTP(t, nil)
	env.prs.GitHubAPIBase = gh.srv.URL
	env.prs.RetryBase = time.Millisecond
	workspaceID, sessionID, dir, bare := setupPRWorkspace(t, env, true)
	headBefore := runGitHTTP(t, dir, "rev-parse", "HEAD")

	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("agent change\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	snapshotID := getDiffSnapshotID(t, env, workspaceID)

	rec := postPR(t, env, workspaceID, jsonBody(map[string]any{
		"snapshot_id": snapshotID, "title": "Add new file", "body": "Adds new.txt.", "session_id": sessionID,
	}), "key-1")
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /pr = %d (%s)", rec.Code, rec.Body.String())
	}
	var dto services.PRDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &dto); err != nil {
		t.Fatalf("pr JSON: %v", err)
	}
	if !strings.HasPrefix(dto.ID, "pr_") || dto.WorkspaceID != workspaceID || dto.BranchName != "vibe/repo" ||
		len(dto.CommitSHA) != 40 || dto.PRNumber == nil || *dto.PRNumber != 42 ||
		dto.PRURL == nil || *dto.PRURL != "https://github.com/climin-ai/demo/pull/42" ||
		dto.SnapshotID == nil || *dto.SnapshotID != snapshotID || dto.PendingPR || dto.Status != "open" ||
		dto.SessionID == nil || *dto.SessionID != sessionID {
		t.Fatalf("dto = %+v", dto)
	}
	if got := runGitHTTP(t, bare, "rev-parse", "refs/heads/vibe/repo"); got != dto.CommitSHA {
		t.Fatalf("remote branch = %q, want %q", got, dto.CommitSHA)
	}
	if got := runGitHTTP(t, dir, "rev-parse", "HEAD"); got != headBefore {
		t.Fatalf("HEAD moved to %q", got)
	}
	if gh.callCount() != 1 || gh.calls[0].Auth != "Bearer ghp_http_test_token" || gh.calls[0].Path != "/repos/climin-ai/demo/pulls" {
		t.Fatalf("GitHub call = %+v", gh.calls)
	}

	// Idempotency-Key replay returns the same result without another GitHub call.
	replay := postPR(t, env, workspaceID, jsonBody(map[string]any{"snapshot_id": snapshotID, "title": "Add new file"}), "key-1")
	if replay.Code != http.StatusCreated {
		t.Fatalf("replay = %d (%s)", replay.Code, replay.Body.String())
	}
	var replayDTO services.PRDTO
	_ = json.Unmarshal(replay.Body.Bytes(), &replayDTO)
	if replayDTO.ID != dto.ID || replayDTO.CommitSHA != dto.CommitSHA || gh.callCount() != 1 {
		t.Fatalf("replay dto = %+v, calls = %d", replayDTO, gh.callCount())
	}

	// PR history lists the row.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+workspaceID+"/prs", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /prs = %d (%s)", rec.Code, rec.Body.String())
	}
	var list struct {
		Items    []services.PRDTO `json:"items"`
		HasMore  bool             `json:"has_more"`
		NextCurs *string          `json:"next_cursor"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("prs JSON: %v", err)
	}
	if len(list.Items) != 1 || list.HasMore || list.NextCurs != nil {
		t.Fatalf("prs list = %+v", list)
	}
	item := list.Items[0]
	if item.ID != dto.ID || item.PRNumber == nil || *item.PRNumber != 42 || item.Title != "Add new file" || item.Status != "open" {
		t.Fatalf("prs item = %+v", item)
	}

	// A stale snapshot is rejected with 409 CONFLICT (details.stage validate).
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("edited after review\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	rec = postPR(t, env, workspaceID, jsonBody(map[string]any{"snapshot_id": snapshotID, "title": "Stale"}), "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("stale ship = %d (%s), want 409", rec.Code, rec.Body.String())
	}
	var envl struct {
		Error struct {
			Code    string         `json:"code"`
			Message string         `json:"message"`
			Details map[string]any `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &envl)
	if envl.Error.Code != CodeConflict || envl.Error.Details["stage"] != "validate" || envl.Error.Details["retryable"] != false {
		t.Fatalf("stale error envelope = %+v", envl.Error)
	}
	if gh.callCount() != 1 {
		t.Fatalf("GitHub called for a stale snapshot: %d", gh.callCount())
	}

	// Request validation: malformed JSON and a missing snapshot_id → 400.
	for _, body := range []string{"{", `{"title":"x"}`} {
		rec := postPR(t, env, workspaceID, body, "")
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), CodeValidationError) {
			t.Errorf("invalid body %s = %d (%s), want 400 VALIDATION_ERROR", body, rec.Code, rec.Body.String())
		}
	}
	// Unknown workspace → 404.
	rec = postPR(t, env, "ws_nope", jsonBody(map[string]any{"snapshot_id": "snap_x"}), "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown workspace = %d (%s)", rec.Code, rec.Body.String())
	}
	// Invalid branch name with a valid current snapshot → 400.
	current := getDiffSnapshotID(t, env, workspaceID)
	rec = postPR(t, env, workspaceID, jsonBody(map[string]any{"snapshot_id": current, "branch_name": "bad branch"}), "")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), CodeValidationError) {
		t.Fatalf("invalid branch = %d (%s)", rec.Code, rec.Body.String())
	}
}

func TestWorkspacePRMissingPATAndGitHubDownHTTP(t *testing.T) {
	env := newChatTestEnv(t)
	gh := newFakeGitHubHTTP(t, nil)
	env.prs.GitHubAPIBase = gh.srv.URL
	env.prs.RetryBase = time.Millisecond

	// --- Missing PAT → 403 POLICY_BLOCKED ------------------------------------
	wsNoPAT, _, dirNoPAT, _ := setupPRWorkspace(t, env, false)
	if err := os.WriteFile(filepath.Join(dirNoPAT, "a.txt"), []byte("change\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	snapNoPAT := getDiffSnapshotID(t, env, wsNoPAT)
	rec := postPR(t, env, wsNoPAT, jsonBody(map[string]any{"snapshot_id": snapNoPAT, "title": "Ship"}), "")
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), CodePolicyBlocked) {
		t.Fatalf("missing PAT = %d (%s), want 403 POLICY_BLOCKED", rec.Code, rec.Body.String())
	}

	// --- GitHub down → 503 with recovery details, pending row, then retry -----
	ws, _, dir, bare := setupPRWorkspace(t, env, true)
	gh.setRespond(func(_ int, w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = fmt.Fprint(w, `{"message":"Service Unavailable"}`)
	})
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("agent change\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	snap := getDiffSnapshotID(t, env, ws)
	rec = postPR(t, env, ws, jsonBody(map[string]any{"snapshot_id": snap, "title": "Pending PR"}), "")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), CodeServiceUnavailable) {
		t.Fatalf("GitHub down = %d (%s), want 503", rec.Code, rec.Body.String())
	}
	var downEnv struct {
		Error struct {
			Code    string         `json:"code"`
			Details map[string]any `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &downEnv)
	if downEnv.Error.Details["stage"] != "pull_request" || downEnv.Error.Details["retryable"] != true ||
		!strings.HasPrefix(fmt.Sprint(downEnv.Error.Details["branch_name"]), "vibe/repo") ||
		len(fmt.Sprint(downEnv.Error.Details["commit_sha"])) != 40 {
		t.Fatalf("recovery details = %+v", downEnv.Error.Details)
	}
	commitSHA := fmt.Sprint(downEnv.Error.Details["commit_sha"])
	branch := fmt.Sprint(downEnv.Error.Details["branch_name"])
	if got := runGitHTTP(t, bare, "rev-parse", "refs/heads/"+branch); got != commitSHA {
		t.Fatalf("remote branch = %q, want %q", got, commitSHA)
	}

	// The pending row is listed with null pr_number/pr_url.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+ws+"/prs", ""))
	var pendingList struct {
		Items []services.PRDTO `json:"items"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &pendingList)
	if len(pendingList.Items) != 1 || !pendingList.Items[0].PendingPR || pendingList.Items[0].PRNumber != nil ||
		pendingList.Items[0].PRURL != nil || pendingList.Items[0].CommitSHA != commitSHA {
		t.Fatalf("pending list = %+v", pendingList.Items)
	}

	// GitHub recovers: retrying with the same snapshot_id finishes the PR
	// without a second commit/branch.
	gh.setRespond(nil)
	rec = postPR(t, env, ws, jsonBody(map[string]any{"snapshot_id": snap, "title": "Pending PR"}), "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("retry = %d (%s)", rec.Code, rec.Body.String())
	}
	var dto services.PRDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &dto)
	if dto.PRNumber == nil || *dto.PRNumber != 42 || dto.CommitSHA != commitSHA || dto.PendingPR {
		t.Fatalf("retry dto = %+v", dto)
	}
	if got := runGitHTTP(t, bare, "rev-parse", "refs/heads/"+branch); got != commitSHA {
		t.Fatalf("remote branch moved on retry: %q", got)
	}
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+ws+"/prs", ""))
	var doneList struct {
		Items []services.PRDTO `json:"items"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &doneList)
	if len(doneList.Items) != 1 || doneList.Items[0].PRNumber == nil || *doneList.Items[0].PRNumber != 42 {
		t.Fatalf("list after retry = %+v", doneList.Items)
	}
}

func TestWorkspacePRsErrorsHTTP(t *testing.T) {
	env := newChatTestEnv(t)
	gh := newFakeGitHubHTTP(t, nil)
	env.prs.GitHubAPIBase = gh.srv.URL
	env.prs.RetryBase = time.Millisecond
	ws, _, dir, _ := setupPRWorkspace(t, env, true)

	// Unknown workspace → 404; bad status / cursor → 400.
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/ws_nope/prs", ""))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), CodeNotFound) {
		t.Fatalf("unknown workspace prs = %d (%s)", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+ws+"/prs?status=bogus", ""))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), CodeValidationError) {
		t.Fatalf("bad status = %d (%s)", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+ws+"/prs?cursor=!!!", ""))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad cursor = %d (%s)", rec.Code, rec.Body.String())
	}
	// Unauthenticated ship is rejected.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+ws+"/pr", strings.NewReader(`{"snapshot_id":"snap_x"}`)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated ship = %d, want 401", rec.Code)
	}

	// Non-git workspace with a PAT → 422 UNPROCESSABLE.
	plainDir := filepath.Join(t.TempDir(), "plain")
	if err := os.MkdirAll(plainDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces", jsonBody(map[string]any{"local_path": plainDir})))
	var plain services.WorkspaceDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &plain)
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPatch, "/api/v1/workspaces/"+plain.ID, jsonBody(map[string]any{"github_pat": "ghp_plain"})))
	if rec.Code != http.StatusOK {
		t.Fatalf("set PAT on plain = %d (%s)", rec.Code, rec.Body.String())
	}
	rec = postPR(t, env, plain.ID, jsonBody(map[string]any{"snapshot_id": "snap_x"}), "")
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), CodeUnprocessable) {
		t.Fatalf("plain workspace ship = %d (%s), want 422", rec.Code, rec.Body.String())
	}

	// Pagination over two shipped PRs (two branches).
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("first\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	rec = postPR(t, env, ws, jsonBody(map[string]any{"snapshot_id": getDiffSnapshotID(t, env, ws), "title": "First"}), "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("first ship = %d (%s)", rec.Code, rec.Body.String())
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("second\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	rec = postPR(t, env, ws, jsonBody(map[string]any{
		"snapshot_id": getDiffSnapshotID(t, env, ws), "title": "Second", "branch_name": "vibe/second",
	}), "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("second ship = %d (%s)", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+ws+"/prs?limit=1", ""))
	var page struct {
		Items    []services.PRDTO `json:"items"`
		HasMore  bool             `json:"has_more"`
		NextCurs *string          `json:"next_cursor"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &page)
	if len(page.Items) != 1 || !page.HasMore || page.NextCurs == nil {
		t.Fatalf("page 1 = %+v", page)
	}
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/"+ws+"/prs?limit=1&cursor="+*page.NextCurs, ""))
	var page2 struct {
		Items    []services.PRDTO `json:"items"`
		HasMore  bool             `json:"has_more"`
		NextCurs *string          `json:"next_cursor"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &page2)
	if len(page2.Items) != 1 || page2.HasMore || page2.NextCurs != nil || page2.Items[0].ID == page.Items[0].ID {
		t.Fatalf("page 2 = %+v", page2)
	}
}
