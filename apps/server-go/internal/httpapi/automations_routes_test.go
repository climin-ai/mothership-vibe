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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/automation"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/secrets"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

const automationTestToken = "automation-test-token-0123456789abcdef"

// fakeAutomation is a minimal in-process stand-in for the Python automation
// sidecar (apps/automation-py): it parses `- [ ]`/`- [x]` lines well enough
// for route tests, checks the bearer token and records every request.
type fakeAutomation struct {
	t        *testing.T
	token    string
	mu       sync.Mutex
	nextReqs []automation.NextRequest
	compReqs []automation.CompleteRequest
	srv      *httptest.Server
}

func newFakeAutomation(t *testing.T, token string) *fakeAutomation {
	t.Helper()
	f := &fakeAutomation{t: t, token: token}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAutomation) url() string { return f.srv.URL }

func (f *fakeAutomation) lastNext() automation.NextRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.nextReqs[len(f.nextReqs)-1]
}

func (f *fakeAutomation) nextCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.nextReqs)
}

func (f *fakeAutomation) completeCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.compReqs)
}

func writeFakeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func fakeError(w http.ResponseWriter, status int, code, message string) {
	writeFakeJSON(w, status, map[string]any{"error": map[string]any{"code": code, "message": message}})
}

func fakeParse(content string) automation.NextResult {
	res := automation.NextResult{Slices: []automation.Task{}}
	phase := "Unphased"
	for i, line := range strings.Split(content, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, "## ") {
			phase = strings.TrimSpace(strings.TrimPrefix(line, "## "))
			continue
		}
		var checked bool
		var rest string
		switch {
		case strings.HasPrefix(line, "- [ ] "):
			rest = strings.TrimPrefix(line, "- [ ] ")
		case strings.HasPrefix(line, "- [x] "):
			checked = true
			rest = strings.TrimPrefix(line, "- [x] ")
		default:
			continue
		}
		title := rest
		if strings.HasPrefix(rest, "**") {
			if end := strings.Index(rest[2:], "**"); end >= 0 {
				title = rest[2 : 2+end]
			}
		}
		res.Slices = append(res.Slices, automation.Task{
			Line: i + 1, Title: title, Phase: phase, Checked: checked,
		})
	}
	res.HasPlanMD = len(res.Slices) > 0
	for _, task := range res.Slices {
		if task.Checked {
			res.CompletedCount++
			continue
		}
		if res.Slice == nil {
			slice := automation.Slice{Line: task.Line, Title: task.Title, Phase: task.Phase}
			res.Slice = &slice
			ctx := "You are executing the next unchecked slice of the repository PLAN.md.\nTask: " + task.Title
			res.PromptContext = &ctx
		}
	}
	res.TotalCount = len(res.Slices)
	return res
}

func (f *fakeAutomation) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/health" {
		writeFakeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+f.token {
		fakeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Missing or invalid bearer token")
		return
	}
	switch r.URL.Path {
	case "/automations/next":
		var req automation.NextRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			fakeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "bad json")
			return
		}
		f.mu.Lock()
		f.nextReqs = append(f.nextReqs, req)
		f.mu.Unlock()
		if req.Content == nil {
			writeFakeJSON(w, http.StatusOK, automation.NextResult{HasPlanMD: false, Slices: []automation.Task{}})
			return
		}
		writeFakeJSON(w, http.StatusOK, fakeParse(*req.Content))
	case "/automations/next/complete":
		var req automation.CompleteRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			fakeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "bad json")
			return
		}
		f.mu.Lock()
		f.compReqs = append(f.compReqs, req)
		f.mu.Unlock()
		lines := strings.Split(req.Content, "\n")
		if req.Line < 1 || req.Line > len(lines) {
			fakeError(w, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "line out of range")
			return
		}
		line := lines[req.Line-1]
		changed := false
		switch {
		case strings.HasPrefix(line, "- [ ] "):
			lines[req.Line-1] = "- [x] " + strings.TrimPrefix(line, "- [ ] ")
			changed = true
		case strings.HasPrefix(line, "- [x] "):
			changed = false
		default:
			fakeError(w, http.StatusConflict, "CONFLICT", "not a PLAN.md task checkbox")
			return
		}
		updated := strings.Join(lines, "\n")
		parsed := fakeParse(updated)
		writeFakeJSON(w, http.StatusOK, automation.CompleteResult{
			Content: updated, Line: req.Line, Checked: true, Changed: changed, Next: parsed.Slice,
		})
	default:
		http.NotFound(w, r)
	}
}

func newAutomationTestRouter(t *testing.T, client *automation.Client) (http.Handler, *db.Queries) {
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
		Version: "test", StartedAt: time.Now(), Token: routeTestToken,
		AllowedHosts: AllowedHostsForPort(testPort),
		Secrets:      store,
		Providers:    services.NewProviderService(q, store, nil),
		Workspaces:   services.NewWorkspaceService(q, store),
		Sessions:     services.NewSessionService(q),
		Snapshots:    services.NewSnapshotService(q),
		Automation:   client,
	})
	return router, q
}

// seedPlanWorkspace creates a workspace row backed by a temp dir and an
// optional PLAN.md.
func seedPlanWorkspace(t *testing.T, q *db.Queries, id string, git bool, plan string) string {
	t.Helper()
	dir := t.TempDir()
	if plan != "" {
		if err := os.WriteFile(filepath.Join(dir, automation.PlanFileName), []byte(plan), 0o644); err != nil {
			t.Fatalf("write PLAN.md: %v", err)
		}
	}
	err := q.CreateWorkspace(context.Background(), &db.Workspace{
		ID: id, Name: id, Slug: id, LocalPath: dir, IsGitRepo: git, HasPlanMD: plan != "",
	})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	return dir
}

const samplePlan = `# Demo Plan

## Phase 1 — Foundation

- [x] **1.1 — Scaffold** · Deps: —
- [ ] **1.2 — API client** · Deps: 1.1
  - Build: loopback client.
- [ ] **1.3 — Routes** · Deps: 1.2
  - Build: HTTP handlers.
`

func readPlanFile(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, automation.PlanFileName))
	if err != nil {
		t.Fatalf("read PLAN.md: %v", err)
	}
	return string(data)
}

func TestAutomationNextRoute(t *testing.T) {
	fake := newFakeAutomation(t, automationTestToken)
	router, q := newAutomationTestRouter(t, automation.NewClient(fake.url(), automationTestToken))
	dir := seedPlanWorkspace(t, q, "ws_git", true, samplePlan)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/automations/next", jsonBody(map[string]any{"workspace_id": "ws_git"})))
	if rec.Code != http.StatusOK {
		t.Fatalf("next = %d (%s)", rec.Code, rec.Body.String())
	}
	var body automationNextResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !body.HasPlanMD || body.Slice == nil {
		t.Fatalf("body = %+v", body)
	}
	if body.Slice.Line != 6 || body.Slice.Title != "1.2 — API client" || body.Slice.Phase != "Phase 1 — Foundation" {
		t.Fatalf("slice = %+v", body.Slice)
	}
	if body.PromptContext == nil || !strings.Contains(*body.PromptContext, "1.2 — API client") {
		t.Fatalf("prompt_context = %v", body.PromptContext)
	}
	req := fake.lastNext()
	if req.Content == nil || *req.Content != samplePlan {
		t.Fatalf("sidecar content = %v, want the PLAN.md text", req.Content)
	}
	if req.PlanPath != automation.PlanFileName || req.WorkspacePath != dir {
		t.Fatalf("sidecar paths = %q %q", req.PlanPath, req.WorkspacePath)
	}
}

func TestAutomationNextWithoutPlanOrAllDone(t *testing.T) {
	fake := newFakeAutomation(t, automationTestToken)
	router, q := newAutomationTestRouter(t, automation.NewClient(fake.url(), automationTestToken))
	seedPlanWorkspace(t, q, "ws_empty", true, "")
	seedPlanWorkspace(t, q, "ws_done", true, "## Phase 1\n\n- [x] **1.1 Done**\n")

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/automations/next", jsonBody(map[string]any{"workspace_id": "ws_empty"})))
	if rec.Code != http.StatusOK {
		t.Fatalf("no plan = %d (%s)", rec.Code, rec.Body.String())
	}
	body := decodeBody[automationNextResponse](t, rec)
	if body.HasPlanMD || body.Slice != nil || body.PromptContext != nil {
		t.Fatalf("no plan body = %+v", body)
	}
	if fake.lastNext().Content != nil {
		t.Fatal("sidecar received content for a workspace without PLAN.md")
	}

	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/automations/next", jsonBody(map[string]any{"workspace_id": "ws_done"})))
	if rec.Code != http.StatusOK {
		t.Fatalf("all done = %d (%s)", rec.Code, rec.Body.String())
	}
	body = decodeBody[automationNextResponse](t, rec)
	if !body.HasPlanMD || body.Slice != nil || body.PromptContext != nil {
		t.Fatalf("all done body = %+v", body)
	}
}

func TestAutomationNextValidation(t *testing.T) {
	fake := newFakeAutomation(t, automationTestToken)
	router, q := newAutomationTestRouter(t, automation.NewClient(fake.url(), automationTestToken))
	seedPlanWorkspace(t, q, "ws_plain", false, samplePlan)

	// 401 without token.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, loopbackRequest(http.MethodPost, "/api/v1/automations/next"))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated = %d, want 401", rec.Code)
	}

	cases := []struct {
		name   string
		body   string
		status int
		code   string
	}{
		{"malformed", "{not json", http.StatusBadRequest, CodeValidationError},
		{"missing workspace", `{}`, http.StatusBadRequest, CodeValidationError},
		{"blank workspace", `{"workspace_id":"  "}`, http.StatusBadRequest, CodeValidationError},
		{"unknown workspace", `{"workspace_id":"ws_missing"}`, http.StatusNotFound, CodeNotFound},
		{"non-git workspace", `{"workspace_id":"ws_plain"}`, http.StatusUnprocessableEntity, CodeUnprocessable},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/automations/next", tc.body))
		if rec.Code != tc.status {
			t.Errorf("%s: status = %d, want %d (%s)", tc.name, rec.Code, tc.status, rec.Body.String())
			continue
		}
		env := decodeBody[errorEnvelope](t, rec)
		if env.Error.Code != tc.code {
			t.Errorf("%s: code = %q, want %q", tc.name, env.Error.Code, tc.code)
		}
	}
	if fake.nextCount() != 0 {
		t.Fatalf("rejected requests reached the sidecar %d times", fake.nextCount())
	}
}

func TestAutomationCompleteRouteFlipsCheckbox(t *testing.T) {
	fake := newFakeAutomation(t, automationTestToken)
	router, q := newAutomationTestRouter(t, automation.NewClient(fake.url(), automationTestToken))
	dir := seedPlanWorkspace(t, q, "ws_git", true, samplePlan)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/automations/next/complete",
		jsonBody(map[string]any{"workspace_id": "ws_git", "line": 6, "run_id": "run_1"})))
	if rec.Code != http.StatusOK {
		t.Fatalf("complete = %d (%s)", rec.Code, rec.Body.String())
	}
	body := decodeBody[automationCompleteResponse](t, rec)
	if body.WorkspaceID != "ws_git" || body.Line != 6 || !body.Checked {
		t.Fatalf("body = %+v", body)
	}
	if body.Next == nil || body.Next.Line != 8 || body.Next.Title != "1.3 — Routes" {
		t.Fatalf("next = %+v", body.Next)
	}
	// The file on disk is flipped, and only that line changed.
	updated := readPlanFile(t, dir)
	lines := strings.Split(updated, "\n")
	if lines[5] != "- [x] **1.2 — API client** · Deps: 1.1" {
		t.Fatalf("line 6 = %q", lines[5])
	}
	original := strings.Split(samplePlan, "\n")
	if len(original) != len(lines) {
		t.Fatalf("line count changed: %d -> %d", len(original), len(lines))
	}
	for i := range original {
		if i != 5 && original[i] != lines[i] {
			t.Fatalf("line %d changed unexpectedly: %q -> %q", i+1, original[i], lines[i])
		}
	}
	// A second completion of the same line is a 409 CONFLICT and leaves the
	// file untouched.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/automations/next/complete",
		jsonBody(map[string]any{"workspace_id": "ws_git", "line": 6})))
	if rec.Code != http.StatusConflict {
		t.Fatalf("second complete = %d (%s), want 409", rec.Code, rec.Body.String())
	}
	env := decodeBody[errorEnvelope](t, rec)
	if env.Error.Code != CodeConflict || !strings.Contains(env.Error.Message, "already checked") {
		t.Fatalf("second complete error = %+v", env.Error)
	}
	if readPlanFile(t, dir) != updated {
		t.Fatal("PLAN.md changed on a 409")
	}
	if fake.completeCount() != 2 {
		t.Fatalf("sidecar complete calls = %d, want 2", fake.completeCount())
	}
}

func TestAutomationCompleteValidationAndConflicts(t *testing.T) {
	fake := newFakeAutomation(t, automationTestToken)
	router, q := newAutomationTestRouter(t, automation.NewClient(fake.url(), automationTestToken))
	seedPlanWorkspace(t, q, "ws_git", true, samplePlan)
	seedPlanWorkspace(t, q, "ws_empty", true, "")

	// 401 without token.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, loopbackRequest(http.MethodPost, "/api/v1/automations/next/complete"))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated = %d, want 401", rec.Code)
	}

	cases := []struct {
		name   string
		body   string
		status int
		code   string
	}{
		{"malformed", "{not json", http.StatusBadRequest, CodeValidationError},
		{"missing workspace", `{"line":6}`, http.StatusBadRequest, CodeValidationError},
		{"zero line", `{"workspace_id":"ws_git","line":0}`, http.StatusBadRequest, CodeValidationError},
		{"negative line", `{"workspace_id":"ws_git","line":-3}`, http.StatusBadRequest, CodeValidationError},
		{"unknown workspace", `{"workspace_id":"ws_missing","line":6}`, http.StatusNotFound, CodeNotFound},
		{"no plan file", `{"workspace_id":"ws_empty","line":6}`, http.StatusConflict, CodeConflict},
		{"not a task line", `{"workspace_id":"ws_git","line":1}`, http.StatusConflict, CodeConflict},
		{"out of range", `{"workspace_id":"ws_git","line":999}`, http.StatusUnprocessableEntity, CodeUnprocessable},
		{"already checked", `{"workspace_id":"ws_git","line":5}`, http.StatusConflict, CodeConflict},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/automations/next/complete", tc.body))
		if rec.Code != tc.status {
			t.Errorf("%s: status = %d, want %d (%s)", tc.name, rec.Code, tc.status, rec.Body.String())
			continue
		}
		env := decodeBody[errorEnvelope](t, rec)
		if env.Error.Code != tc.code {
			t.Errorf("%s: code = %q, want %q", tc.name, env.Error.Code, tc.code)
		}
	}
}

func TestAutomationSidecarDownIs503(t *testing.T) {
	closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	closedURL := closed.URL
	closed.Close()

	router, q := newAutomationTestRouter(t, automation.NewClient(closedURL, automationTestToken))
	seedPlanWorkspace(t, q, "ws_git", true, samplePlan)

	for _, tc := range []struct {
		path string
		body string
	}{
		{"/api/v1/automations/next", jsonBody(map[string]any{"workspace_id": "ws_git"})},
		{"/api/v1/automations/next/complete", jsonBody(map[string]any{"workspace_id": "ws_git", "line": 6})},
		{"/api/v1/workspaces/ws_git/plan", ""},
	} {
		method := http.MethodPost
		if tc.body == "" {
			method = http.MethodGet
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, authedRequest(method, tc.path, tc.body))
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s = %d (%s), want 503", tc.path, rec.Code, rec.Body.String())
			continue
		}
		env := decodeBody[errorEnvelope](t, rec)
		if env.Error.Code != CodeServiceUnavailable {
			t.Errorf("%s code = %q, want %q", tc.path, env.Error.Code, CodeServiceUnavailable)
		}
	}
}

func TestAutomationNotConfiguredIs503(t *testing.T) {
	router, q := newAutomationTestRouter(t, nil)
	seedPlanWorkspace(t, q, "ws_git", true, samplePlan)

	for _, tc := range []struct {
		method, path, body string
	}{
		{http.MethodPost, "/api/v1/automations/next", jsonBody(map[string]any{"workspace_id": "ws_git"})},
		{http.MethodPost, "/api/v1/automations/next/complete", jsonBody(map[string]any{"workspace_id": "ws_git", "line": 6})},
		{http.MethodGet, "/api/v1/workspaces/ws_git/plan", ""},
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, authedRequest(tc.method, tc.path, tc.body))
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s = %d (%s), want 503", tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestAutomationSidecarAuthRejectedIs503(t *testing.T) {
	fake := newFakeAutomation(t, "the-real-sidecar-token")
	router, q := newAutomationTestRouter(t, automation.NewClient(fake.url(), "wrong-token"))
	seedPlanWorkspace(t, q, "ws_git", true, samplePlan)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/automations/next", jsonBody(map[string]any{"workspace_id": "ws_git"})))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("auth-rejected = %d (%s), want 503", rec.Code, rec.Body.String())
	}
	env := decodeBody[errorEnvelope](t, rec)
	if !strings.Contains(env.Error.Message, "rejected the request") {
		t.Fatalf("message = %q", env.Error.Message)
	}
}

func TestWorkspacePlanRoute(t *testing.T) {
	fake := newFakeAutomation(t, automationTestToken)
	router, q := newAutomationTestRouter(t, automation.NewClient(fake.url(), automationTestToken))
	dir := seedPlanWorkspace(t, q, "ws_git", true, samplePlan)
	seedPlanWorkspace(t, q, "ws_empty", true, "")

	// 401 without token.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, loopbackRequest(http.MethodGet, "/api/v1/workspaces/ws_git/plan"))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated = %d, want 401", rec.Code)
	}

	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/ws_git/plan", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("plan = %d (%s)", rec.Code, rec.Body.String())
	}
	body := decodeBody[workspacePlanResponse](t, rec)
	if !body.HasPlanMD || body.Path != "PLAN.md" {
		t.Fatalf("body = %+v", body)
	}
	if len(body.Slices) != 3 {
		t.Fatalf("slices = %+v, want 3", body.Slices)
	}
	if body.CompletedCount != 1 || body.TotalCount != 3 {
		t.Fatalf("Go plan counts = %d/%d, want 1/3", body.CompletedCount, body.TotalCount)
	}
	// The queue matches the file line by line.
	fileLines := strings.Split(samplePlan, "\n")
	for _, slice := range body.Slices {
		raw := fileLines[slice.Line-1]
		if !strings.Contains(raw, slice.Title) {
			t.Errorf("slice %+v does not match file line %q", slice, raw)
		}
		wantChecked := strings.HasPrefix(raw, "- [x] ")
		if slice.Checked != wantChecked {
			t.Errorf("slice line %d checked = %v, want %v", slice.Line, slice.Checked, wantChecked)
		}
	}
	if !body.Slices[0].Checked || body.Slices[1].Checked || body.Slices[2].Checked {
		t.Fatalf("checked flags = %+v", body.Slices)
	}
	if body.Next == nil || body.Next.Line != 6 || body.Next.Title != "1.2 — API client" {
		t.Fatalf("next = %+v", body.Next)
	}
	if body.Next.Phase != "Phase 1 — Foundation" {
		t.Fatalf("next phase = %q", body.Next.Phase)
	}
	if fake.lastNext().Content == nil || *fake.lastNext().Content != readPlanFile(t, dir) {
		t.Fatal("sidecar did not receive the PLAN.md text")
	}

	// Completing the next slice updates the queue on the next read.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/automations/next/complete",
		jsonBody(map[string]any{"workspace_id": "ws_git", "line": 6})))
	if rec.Code != http.StatusOK {
		t.Fatalf("complete = %d (%s)", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/ws_git/plan", ""))
	body = decodeBody[workspacePlanResponse](t, rec)
	if !body.Slices[1].Checked {
		t.Fatalf("slice 2 not checked after complete: %+v", body.Slices[1])
	}
	if body.Next == nil || body.Next.Line != 8 {
		t.Fatalf("next after complete = %+v", body.Next)
	}
	if body.CompletedCount != 2 || body.TotalCount != 3 {
		t.Fatalf("plan counts after complete = %d/%d, want 2/3", body.CompletedCount, body.TotalCount)
	}

	// Workspace without PLAN.md → empty queue.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/ws_empty/plan", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("empty plan = %d (%s)", rec.Code, rec.Body.String())
	}
	body = decodeBody[workspacePlanResponse](t, rec)
	if body.HasPlanMD || len(body.Slices) != 0 || body.Next != nil || body.Path != "PLAN.md" {
		t.Fatalf("empty plan body = %+v", body)
	}

	// Unknown workspace → 404.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/ws_missing/plan", ""))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown workspace plan = %d, want 404", rec.Code)
	}
}

func TestAutomationCompleteSavesPlanStepCheckpoint(t *testing.T) {
	fake := newFakeAutomation(t, automationTestToken)
	router, q := newAutomationTestRouter(t, automation.NewClient(fake.url(), automationTestToken))
	dir := initGitWorkspace(t)
	if err := os.WriteFile(filepath.Join(dir, "PLAN.md"), []byte(samplePlan), 0o644); err != nil {
		t.Fatalf("write PLAN.md: %v", err)
	}
	ctx := context.Background()
	const wsID = "ws_plan_ckpt"
	if err := q.CreateWorkspace(ctx, &db.Workspace{
		ID: wsID, Name: "plan ckpt", Slug: wsID, LocalPath: dir, IsGitRepo: true, HasPlanMD: true,
	}); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	const sessionID = "sess_plan_ckpt"
	wsPtr := wsID
	if err := q.CreateSession(ctx, &db.Session{
		ID: sessionID, WorkspaceID: &wsPtr, Kind: "vibe", Title: "idea", ModelID: "m", Mode: "build",
	}); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	const runID = "run_plan_ckpt"
	if err := q.CreateRun(ctx, &db.RunRecord{ID: runID, SessionID: sessionID, ModelID: "m", Status: "completed"}); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/automations/next/complete",
		jsonBody(map[string]any{"workspace_id": wsID, "line": 6, "run_id": runID})))
	if rec.Code != http.StatusOK {
		t.Fatalf("complete = %d (%s)", rec.Code, rec.Body.String())
	}
	body := decodeBody[automationCompleteResponse](t, rec)
	if body.CheckpointID == nil || *body.CheckpointID == "" {
		t.Fatalf("complete response missing checkpoint_id: %+v", body)
	}
	if got := readPlanFile(t, dir); !strings.Contains(got, "- [x] **1.2 — API client**") {
		t.Fatalf("PLAN.md not checked:\n%s", got)
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions/"+sessionID+"/checkpoints", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("checkpoints = %d (%s)", rec.Code, rec.Body.String())
	}
	var list struct {
		Items []services.Checkpoint `json:"items"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list.Items) != 1 || list.Items[0].ID != *body.CheckpointID || list.Items[0].Kind != "plan_step" || list.Items[0].Label != "After 1.2 — API client" {
		t.Fatalf("checkpoints = %+v (checkpoint_id=%v)", list.Items, *body.CheckpointID)
	}
}

func TestWorkspacePlanRejectsSymlinkedPlanMD(t *testing.T) {
	fake := newFakeAutomation(t, automationTestToken)
	router, q := newAutomationTestRouter(t, automation.NewClient(fake.url(), automationTestToken))
	dir := seedPlanWorkspace(t, q, "ws_git", true, "")
	outside := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(outside, []byte("- [ ] **outside**\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, automation.PlanFileName)); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/workspaces/ws_git/plan", ""))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("symlink plan = %d (%s), want 422", rec.Code, rec.Body.String())
	}
	if fake.nextCount() != 0 {
		t.Fatal("symlinked PLAN.md reached the sidecar")
	}
}

func TestSystemReportsAutomationReachable(t *testing.T) {
	fake := newFakeAutomation(t, automationTestToken)
	router, _ := newAutomationTestRouter(t, automation.NewClient(fake.url(), automationTestToken))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/system", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("system = %d", rec.Code)
	}
	sys := decodeBody[systemResponse](t, rec)
	if !sys.Automation.Reachable {
		t.Fatalf("automation.reachable = false, want true: %+v", sys.Automation)
	}

	// Unconfigured sidecar → reachable false.
	routerNo, _ := newAutomationTestRouter(t, nil)
	rec = httptest.NewRecorder()
	routerNo.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/system", ""))
	if decodeBody[systemResponse](t, rec).Automation.Reachable {
		t.Fatal("automation.reachable = true without a configured sidecar")
	}

	// Down sidecar → reachable false.
	closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	closedURL := closed.URL
	closed.Close()
	routerDown, _ := newAutomationTestRouter(t, automation.NewClient(closedURL, automationTestToken))
	rec = httptest.NewRecorder()
	routerDown.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/system", ""))
	if decodeBody[systemResponse](t, rec).Automation.Reachable {
		t.Fatal("automation.reachable = true when the sidecar is down")
	}
}
