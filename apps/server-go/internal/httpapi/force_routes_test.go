package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/force"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/policy"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/secrets"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

// ------------------------------------------------------------ fake LLM (Force)

var forceWorkerNamePattern = regexp.MustCompile(`You are (private-\d+), a private in a Force run`)

// forceRouteLLM is a stateful OpenAI-compatible fake for the Force routes:
// the major answers planning/summary prompts; privates advance their task
// lifecycle from the tool results in their conversation; the captain runs
// branch_diff → verify_report → final report. When blockAfter is >= 0,
// requests from that index on hang until the client cancels.
type forceRouteLLM struct {
	mu               sync.Mutex
	planText         string
	summary          string
	coordinatorUsage int
	workerUsage      int
	captainUsage     int
	blockAfter       int
	entered          chan struct{}
	enteredOnce      sync.Once
	callSeq          int
	idSeq            atomic.Uint64
	srv              *httptest.Server
}

func newForceRouteLLM(t *testing.T) *forceRouteLLM {
	t.Helper()
	f := &forceRouteLLM{
		planText:         `[{"title":"Add retry helper","description":"Create retry.go in the worktree"},{"title":"Add retry tests","description":"Cover the retry helper with tests"}]`,
		summary:          "Summary: both tasks completed. Review worker branches before applying.",
		coordinatorUsage: 20,
		workerUsage:      30,
		captainUsage:     20,
		blockAfter:       -1,
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *forceRouteLLM) baseURL() string { return f.srv.URL + "/v1" }

func (f *forceRouteLLM) setBlockAfter(n int) {
	f.mu.Lock()
	f.blockAfter = n
	f.mu.Unlock()
}

func (f *forceRouteLLM) serve(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Messages []agent.Message `json:"messages"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	f.mu.Lock()
	idx := f.callSeq
	f.callSeq++
	blockAfter := f.blockAfter
	f.mu.Unlock()
	if blockAfter >= 0 && idx >= blockAfter {
		f.enteredOnce.Do(func() {
			if f.entered != nil {
				close(f.entered)
			}
		})
		select {
		case <-r.Context().Done():
			return
		case <-time.After(10 * time.Second):
			return
		}
	}
	frames := f.respond(req.Messages)
	w.Header().Set("Content-Type", "text/event-stream")
	fl, _ := w.(http.Flusher)
	for _, frame := range frames {
		fmt.Fprintf(w, "data: %s\n\n", frame)
		if fl != nil {
			fl.Flush()
		}
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
}

func (f *forceRouteLLM) respond(msgs []agent.Message) []string {
	system := ""
	if len(msgs) > 0 && msgs[0].Role == "system" {
		system = msgs[0].Content
	}
	if strings.Contains(system, "You are the major of a Force run") {
		text := f.summary
		for i := len(msgs) - 1; i >= 0; i-- {
			if msgs[i].Role == "user" {
				if strings.Contains(msgs[i].Content, "Reply with ONLY a JSON array") {
					text = f.planText
				}
				break
			}
		}
		return f.textFrames(text, f.coordinatorUsage)
	}
	if strings.Contains(system, "You are captain, the verifier in a Force run") {
		last := msgs[len(msgs)-1]
		if last.Role == "user" {
			return f.toolCallFrames("branch_diff", `{}`, f.captainUsage)
		}
		if last.Role == "tool" {
			switch forceToolNameFor(msgs, last.ToolCallID) {
			case "branch_diff":
				return f.toolCallFrames("verify_report", `{"verdict":"pass","summary":"Both private branches verified."}`, f.captainUsage)
			}
		}
		return f.textFrames("VERDICT: PASS — all private branches verified.", f.captainUsage)
	}
	worker := "private-1"
	if m := forceWorkerNamePattern.FindStringSubmatch(system); len(m) == 2 {
		worker = m[1]
	}
	last := msgs[len(msgs)-1]
	if last.Role == "user" {
		return f.toolCallFrames("task_claim", `{}`, f.workerUsage)
	}
	if last.Role != "tool" {
		return f.textFrames(worker+" done.", f.workerUsage)
	}
	switch forceToolNameFor(msgs, last.ToolCallID) {
	case "task_claim":
		if !strings.HasPrefix(last.Content, "claimed task ") {
			return f.textFrames("No tasks available for "+worker+".", f.workerUsage)
		}
		return f.toolCallFrames("write_file", fmt.Sprintf(`{"path":%q,"content":%q}`, worker+".txt", "work by "+worker), f.workerUsage)
	case "write_file":
		return f.toolCallFrames("board_post", fmt.Sprintf(`{"text":"@major %s wrote %s.txt"}`, worker, worker), f.workerUsage)
	case "board_post":
		return f.toolCallFrames("task_complete", fmt.Sprintf(`{"task_id":%q,"summary":%q}`, forceClaimedTaskID(msgs), worker+" finished"), f.workerUsage)
	default:
		return f.textFrames(worker+" done.", f.workerUsage)
	}
}

func forceToolNameFor(msgs []agent.Message, callID string) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		for _, tc := range msgs[i].ToolCalls {
			if tc.ID == callID {
				return tc.Function.Name
			}
		}
	}
	return ""
}

func forceClaimedTaskID(msgs []agent.Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "tool" && strings.HasPrefix(msgs[i].Content, "claimed task ") {
			rest := strings.TrimPrefix(msgs[i].Content, "claimed task ")
			if idx := strings.Index(rest, ":"); idx > 0 {
				return rest[:idx]
			}
			return rest
		}
	}
	return ""
}

func (f *forceRouteLLM) textFrames(text string, usage int) []string {
	b, _ := json.Marshal(text)
	return []string{
		`{"choices":[{"delta":{"content":` + string(b) + `}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		f.usageFrame(usage),
	}
}

func (f *forceRouteLLM) toolCallFrames(name, args string, usage int) []string {
	id := fmt.Sprintf("call_%d", f.idSeq.Add(1))
	argJSON, _ := json.Marshal(args)
	return []string{
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"` + id + `","type":"function","function":{"name":"` + name + `","arguments":` + string(argJSON) + `}}]}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		f.usageFrame(usage),
	}
}

func (f *forceRouteLLM) usageFrame(usage int) string {
	in := usage / 2
	return fmt.Sprintf(`{"choices":[],"usage":{"prompt_tokens":%d,"completion_tokens":%d}}`, in, usage-in)
}

// ------------------------------------------------------------------ test env

type forceRouteEnv struct {
	router  http.Handler
	server  *httptest.Server
	q       *db.Queries
	rt      *force.Runtime
	board   *force.BoardService
	reports *services.ReportsService
	repo    string
	llm     *forceRouteLLM
}

func initForceRouteRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	run := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("alpha\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	run("add", "-A")
	run("commit", "-q", "-m", "initial")
	return dir
}

func newForceRouteEnv(t *testing.T, llm *forceRouteLLM) *forceRouteEnv {
	t.Helper()
	repo := initForceRouteRepo(t)
	conn, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.Run(context.Background(), conn, db.Migrations); err != nil {
		t.Fatalf("db.Run: %v", err)
	}
	q := db.NewQueries(conn)
	ctx := context.Background()
	store, err := secrets.NewStore(strings.Repeat("cd", secrets.KeySize), "2026-12-19T09:50:00.000Z")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	enc, err := store.Encrypt("fake-key")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if err := q.CreateProvider(ctx, &db.Provider{
		ID: "prov_fake", Name: "Fake LLM", Slug: "fake-llm", BaseURL: llm.baseURL(),
		APIKeyEncrypted: &enc, DefaultModel: "fake-model",
	}); err != nil {
		t.Fatalf("provider: %v", err)
	}
	if err := q.ClearDefaultProvider(ctx); err != nil {
		t.Fatalf("clear default provider: %v", err)
	}
	fakeProv, err := q.GetProvider(ctx, "prov_fake")
	if err != nil {
		t.Fatalf("get provider: %v", err)
	}
	fakeProv.IsDefault = true
	if err := q.UpdateProvider(ctx, fakeProv); err != nil {
		t.Fatalf("set default provider: %v", err)
	}
	if err := q.CreateWorkspace(ctx, &db.Workspace{
		ID: "ws_1", Name: "app", Slug: "app", LocalPath: repo, DefaultBranch: "main",
		IsGitRepo: true, DefaultPermissionMode: "folder_jail",
	}); err != nil {
		t.Fatalf("workspace: %v", err)
	}
	settings, err := services.NewSettingsService(ctx, q, services.Settings{
		ShellEnabled: false, ShellTimeoutSeconds: 60, SandboxMode: "off",
		ForceMaxWorkers: 8, ForceDefaultWorkers: 3, ForceWallClockSeconds: 1800,
		DefaultProviderID: "prov_fake",
	}, nil)
	if err != nil {
		t.Fatalf("settings: %v", err)
	}
	dataDir := filepath.Join(t.TempDir(), "data")
	registry := tools.NewRegistryWithOptions(tools.Options{ShellEnabled: false})
	orch := agent.NewOrchestrator(agent.NewOpenAIClient(), registry)
	board := force.NewBoardService(q, dataDir)
	worktrees := force.NewWorktreeManager(dataDir)
	rt := force.NewRuntime(force.RuntimeDeps{
		Queries: q, Board: board, Worktrees: worktrees, Orchestrator: orch, Secrets: store,
		Settings: settings, Policy: policy.Config{ShellEnabled: false}, Registry: registry,
	})
	handler := NewForceHandler(rt, board)
	providerSvc := services.NewProviderService(q, store, nil)
	workspaceSvc := services.NewWorkspaceService(q, store)
	sessionSvc := services.NewSessionService(q)
	reportSvc := services.NewReportsService(q, services.NewSnapshotService(q))
	router := NewRouter(Deps{
		Version: "test", StartedAt: time.Now(), Token: routeTestToken,
		AllowedHosts: AllowedHostsForPort(testPort),
		Secrets:      store, Providers: providerSvc, Workspaces: workspaceSvc, Sessions: sessionSvc,
		Snapshots: services.NewSnapshotService(q),
		Force:     handler,
		Reports:   reportSvc,
	})
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	t.Cleanup(rt.Shutdown) // runs before server.Close (LIFO)
	return &forceRouteEnv{router: router, server: server, q: q, rt: rt, board: board, reports: reportSvc, repo: repo, llm: llm}
}

func (e *forceRouteEnv) do(t *testing.T, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, authedRequest(method, path, body))
	return rec
}

func (e *forceRouteEnv) launch(t *testing.T, body string) force.RunDTO {
	t.Helper()
	rec := e.do(t, http.MethodPost, "/api/v1/force", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /force = %d (%s)", rec.Code, rec.Body.String())
	}
	var dto force.RunDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &dto); err != nil {
		t.Fatalf("decode run: %v", err)
	}
	return dto
}

func (e *forceRouteEnv) waitRun(t *testing.T, runID string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := e.rt.Wait(ctx, runID); err != nil {
		t.Fatalf("Wait(%s): %v", runID, err)
	}
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var env errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode error envelope: %v (%s)", err, rec.Body.String())
	}
	return env.Error.Code
}

// sseEvent is one parsed Server-Sent Event.
type sseEvent struct {
	Event string
	Data  string
}

// readSSE reads events from a stream until until returns true, the stream
// ends, or the body's context deadline fires.
func readSSEUntil(t *testing.T, body io.Reader, until func(sseEvent) bool) []sseEvent {
	t.Helper()
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var events []sseEvent
	var cur sseEvent
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case line == "":
			if cur.Event != "" || cur.Data != "" {
				events = append(events, cur)
				if until != nil && until(cur) {
					return events
				}
				cur = sseEvent{}
			}
		case strings.HasPrefix(line, "event: "):
			cur.Event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			cur.Data = strings.TrimPrefix(line, "data: ")
		}
	}
	return events
}

func (e *forceRouteEnv) openStream(t *testing.T, runID string) (*http.Response, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.server.URL+"/api/v1/force/"+runID+"/stream", nil)
	if err != nil {
		cancel()
		t.Fatalf("stream request: %v", err)
	}
	req.Host = fmt.Sprintf("127.0.0.1:%d", testPort)
	req.Header.Set("Authorization", "Bearer "+routeTestToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatalf("stream GET: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		cancel()
		t.Fatalf("stream status = %d (%s)", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("stream Content-Type = %q", ct)
	}
	return resp, cancel
}

// --------------------------------------------------------------------- tests

func TestForceLaunchListGetAndAuth(t *testing.T) {
	llm := newForceRouteLLM(t)
	env := newForceRouteEnv(t, llm)

	// Auth: every Force route requires the bearer token.
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/v1/force"},
		{http.MethodGet, "/api/v1/force"},
		{http.MethodGet, "/api/v1/force/fr_x"},
		{http.MethodGet, "/api/v1/force/fr_x/stream"},
		{http.MethodPost, "/api/v1/force/fr_x/message"},
		{http.MethodPost, "/api/v1/force/fr_x/stop"},
		{http.MethodGet, "/api/v1/force/fr_x/diffs"},
		{http.MethodPost, "/api/v1/force/fr_x/apply"},
		{http.MethodGet, "/api/v1/force/fr_x/board"},
		{http.MethodGet, "/api/v1/force/fr_x/tasks"},
		{http.MethodDelete, "/api/v1/force/fr_x"},
	} {
		rec := httptest.NewRecorder()
		env.router.ServeHTTP(rec, loopbackRequest(tc.method, tc.path))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s without token = %d, want 401", tc.method, tc.path, rec.Code)
		}
	}

	// Launch.
	rec := env.do(t, http.MethodPost, "/api/v1/force", jsonBody(map[string]any{
		"workspace_id": "ws_1", "goal": "Add retry logic to the client", "worker_count": 2,
	}))
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /force = %d (%s)", rec.Code, rec.Body.String())
	}
	var launched force.RunDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &launched); err != nil {
		t.Fatalf("decode launch: %v", err)
	}
	if !strings.HasPrefix(launched.ID, "fr_") || launched.Status != "planning" || launched.WorkerCount != 2 || len(launched.Members) != 4 {
		t.Fatalf("launch = %+v", launched)
	}
	runID := launched.ID
	env.waitRun(t, runID)

	// Detail: completed run with roster and tasks.
	rec = env.do(t, http.MethodGet, "/api/v1/force/"+runID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /force/{id} = %d (%s)", rec.Code, rec.Body.String())
	}
	var detail force.RunDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if detail.Status != "completed" || detail.TokensUsed != 400 || detail.StartedAt == nil || detail.FinishedAt == nil {
		t.Fatalf("detail = %+v", detail)
	}
	if detail.Verdict == nil || *detail.Verdict != "pass" {
		t.Fatalf("detail verdict = %v, want pass", detail.Verdict)
	}
	if len(detail.Members) != 4 || len(detail.Tasks) != 2 {
		t.Fatalf("detail members/tasks = %d/%d", len(detail.Members), len(detail.Tasks))
	}
	for _, m := range detail.Members {
		if m.Status != "done" {
			t.Fatalf("member %s = %+v", m.Name, m)
		}
	}
	for _, task := range detail.Tasks {
		if task.Status != "done" || task.ClaimedByMemberID == nil {
			t.Fatalf("task = %+v", task)
		}
	}

	// List + filters.
	rec = env.do(t, http.MethodGet, "/api/v1/force?workspace_id=ws_1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /force = %d (%s)", rec.Code, rec.Body.String())
	}
	var list struct {
		Items      []force.RunDTO `json:"items"`
		NextCursor *string        `json:"next_cursor"`
		HasMore    bool           `json:"has_more"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(list.Items) != 1 || list.Items[0].ID != runID || list.HasMore || list.NextCursor != nil {
		t.Fatalf("list = %+v", list)
	}
	if len(list.Items[0].Members) != 0 {
		t.Fatalf("list items must be summaries without members: %+v", list.Items[0])
	}
	if rec := env.do(t, http.MethodGet, "/api/v1/force?status=completed", ""); rec.Code != http.StatusOK {
		t.Fatalf("status filter = %d", rec.Code)
	}
	if rec := env.do(t, http.MethodGet, "/api/v1/force?status=running", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("empty status filter = %d (%s)", rec.Code, rec.Body.String())
	}
	for _, query := range []string{"status=bogus", "sort=created_at", "cursor=!!", "limit=999"} {
		if rec := env.do(t, http.MethodGet, "/api/v1/force?"+query, ""); rec.Code != http.StatusBadRequest {
			t.Fatalf("GET /force?%s = %d, want 400", query, rec.Code)
		}
	}

	// Missing run → 404.
	rec = env.do(t, http.MethodGet, "/api/v1/force/fr_missing", "")
	if rec.Code != http.StatusNotFound || errorCode(t, rec) != CodeNotFound {
		t.Fatalf("GET missing = %d (%s)", rec.Code, rec.Body.String())
	}

	// Launch validation.
	if rec := env.do(t, http.MethodPost, "/api/v1/force", "{bad"); rec.Code != http.StatusBadRequest || errorCode(t, rec) != CodeValidationError {
		t.Fatalf("malformed launch = %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := env.do(t, http.MethodPost, "/api/v1/force", jsonBody(map[string]any{"workspace_id": "ws_1", "goal": " "})); rec.Code != http.StatusBadRequest || errorCode(t, rec) != CodeValidationError {
		t.Fatalf("blank goal = %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := env.do(t, http.MethodPost, "/api/v1/force", jsonBody(map[string]any{"workspace_id": "ws_missing", "goal": "g"})); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown workspace = %d", rec.Code)
	}
	if rec := env.do(t, http.MethodPost, "/api/v1/force", jsonBody(map[string]any{"workspace_id": "ws_1", "goal": "g", "worker_count": 9})); rec.Code != http.StatusBadRequest {
		t.Fatalf("worker_count 9 = %d", rec.Code)
	}
	if rec := env.do(t, http.MethodPost, "/api/v1/force", jsonBody(map[string]any{"workspace_id": "ws_1", "goal": "g", "unknown_field": 1})); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field = %d", rec.Code)
	}
	// A dirty tree is not refused: the launch captures a detached
	// temporary-index snapshot commit so the user's HEAD and working tree stay
	// untouched while workers start from the dirty content.
	headBeforeOut, err := exec.Command("git", "-C", env.repo, "rev-parse", "HEAD").CombinedOutput()
	if err != nil {
		t.Fatalf("rev-parse HEAD: %v", err)
	}
	headBefore := strings.TrimSpace(string(headBeforeOut))
	if err := os.WriteFile(filepath.Join(env.repo, "dirty.txt"), []byte("x"), 0o644); err != nil {
		t.Fatalf("dirty: %v", err)
	}
	dirtyRun := env.launch(t, jsonBody(map[string]any{"workspace_id": "ws_1", "goal": "checkpoint goal", "worker_count": 1}))
	env.rt.Stop(dirtyRun.ID)
	env.waitRun(t, dirtyRun.ID)
	headAfterOut, err := exec.Command("git", "-C", env.repo, "rev-parse", "HEAD").CombinedOutput()
	if err != nil || strings.TrimSpace(string(headAfterOut)) != headBefore {
		t.Fatalf("user HEAD moved after dirty launch: got %q, want %q (%v)", headAfterOut, headBefore, err)
	}
	statusOut, err := exec.Command("git", "-C", env.repo, "status", "--porcelain").CombinedOutput()
	if err != nil || !strings.Contains(string(statusOut), "dirty.txt") {
		t.Fatalf("expected dirty.txt to remain in user workspace: %q (%v)", statusOut, err)
	}
	_ = os.Remove(filepath.Join(env.repo, "dirty.txt"))

	// One active run per workspace → 409.
	llm.entered = make(chan struct{})
	llm.setBlockAfter(1)
	first := env.launch(t, jsonBody(map[string]any{"workspace_id": "ws_1", "goal": "g", "worker_count": 1}))
	select {
	case <-llm.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("first run never reached the model")
	}
	rec = env.do(t, http.MethodPost, "/api/v1/force", jsonBody(map[string]any{"workspace_id": "ws_1", "goal": "g2"}))
	if rec.Code != http.StatusConflict || errorCode(t, rec) != CodeConflict {
		t.Fatalf("second active run = %d (%s)", rec.Code, rec.Body.String())
	}
	env.rt.Stop(first.ID)
	env.waitRun(t, first.ID)
}

func TestForceRoutesUnavailableWithoutHandler(t *testing.T) {
	router := NewRouter(Deps{
		Version: "test", Token: routeTestToken, AllowedHosts: AllowedHostsForPort(testPort),
	})
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/force", "{}"},
		{http.MethodGet, "/api/v1/force", ""},
		{http.MethodGet, "/api/v1/force/fr_x", ""},
		{http.MethodGet, "/api/v1/force/fr_x/stream", ""},
		{http.MethodPost, "/api/v1/force/fr_x/message", "{}"},
		{http.MethodPost, "/api/v1/force/fr_x/stop", "{}"},
		{http.MethodGet, "/api/v1/force/fr_x/diffs", ""},
		{http.MethodPost, "/api/v1/force/fr_x/apply", "{}"},
		{http.MethodGet, "/api/v1/force/fr_x/board", ""},
		{http.MethodGet, "/api/v1/force/fr_x/tasks", ""},
		{http.MethodDelete, "/api/v1/force/fr_x", ""},
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, authedRequest(tc.method, tc.path, tc.body))
		if rec.Code != http.StatusServiceUnavailable || errorCode(t, rec) != CodeServiceUnavailable {
			t.Fatalf("%s %s without handler = %d (%s)", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestForceStreamShowsMemberStatusChangesAndMessageAndStop(t *testing.T) {
	llm := newForceRouteLLM(t)
	llm.entered = make(chan struct{})
	llm.setBlockAfter(1) // planning succeeds, worker model calls block
	env := newForceRouteEnv(t, llm)

	launched := env.launch(t, jsonBody(map[string]any{"workspace_id": "ws_1", "goal": "Add retry logic", "worker_count": 1}))
	runID := launched.ID

	// Open the SSE stream while the run is active.
	resp, cancel := env.openStream(t, runID)
	defer cancel()
	defer func() { _ = resp.Body.Close() }()

	// The stream must show member status changes: private-1 becomes working.
	events := readSSEUntil(t, resp.Body, func(ev sseEvent) bool {
		if ev.Event != "member" {
			return false
		}
		var m force.MemberEvent
		if err := json.Unmarshal([]byte(ev.Data), &m); err != nil {
			t.Fatalf("member event: %v", err)
		}
		return m.Name == "private-1" && m.Status == "working"
	})
	var sawRunRunning, sawWorkerWorking, sawCoordWaiting bool
	for _, ev := range events {
		switch ev.Event {
		case "run":
			var rs force.RunStatusEvent
			_ = json.Unmarshal([]byte(ev.Data), &rs)
			if rs.Status == "running" {
				sawRunRunning = true
			}
		case "member":
			var m force.MemberEvent
			_ = json.Unmarshal([]byte(ev.Data), &m)
			if m.Name == "private-1" && m.Status == "working" {
				sawWorkerWorking = true
			}
			if m.Name == "major" && m.Status == "waiting" {
				sawCoordWaiting = true
			}
		}
	}
	if !sawRunRunning || !sawWorkerWorking || !sawCoordWaiting {
		t.Fatalf("stream events missing status changes: running=%v working=%v waiting=%v (%+v)", sawRunRunning, sawWorkerWorking, sawCoordWaiting, events)
	}

	// A user message appends to the board and streams as a board event.
	rec := env.do(t, http.MethodPost, "/api/v1/force/"+runID+"/message", jsonBody(map[string]any{"to": "private-1", "text": "Focus on the timeout first"}))
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST message = %d (%s)", rec.Code, rec.Body.String())
	}
	var msg forceMessageResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &msg); err != nil {
		t.Fatalf("decode message: %v", err)
	}
	if msg.Agent != "user" || msg.Channel != "DEFAULT" || msg.Seq != 1 || msg.Text != "Focus on the timeout first" ||
		len(msg.Mentions) != 1 || msg.Mentions[0] != "private-1" || !strings.HasPrefix(msg.ID, "fb_") {
		t.Fatalf("message response = %+v", msg)
	}
	events = readSSEUntil(t, resp.Body, func(ev sseEvent) bool {
		if ev.Event != "board" {
			return false
		}
		var be force.BoardEvent
		_ = json.Unmarshal([]byte(ev.Data), &be)
		return be.Seq == msg.Seq && be.Agent == "user"
	})
	var boardEvent *force.BoardEvent
	for i := range events {
		if events[i].Event == "board" {
			var be force.BoardEvent
			if err := json.Unmarshal([]byte(events[i].Data), &be); err == nil && be.Seq == msg.Seq {
				boardEvent = &be
			}
		}
	}
	if boardEvent == nil || boardEvent.Text != "Focus on the timeout first" || boardEvent.Channel != "DEFAULT" ||
		len(boardEvent.Mentions) != 1 || boardEvent.Mentions[0] != "private-1" {
		t.Fatalf("board event = %+v (events %+v)", boardEvent, events)
	}

	// Stop marks the run stopped and the stream ends with the terminal run event.
	rec = env.do(t, http.MethodPost, "/api/v1/force/"+runID+"/stop", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("POST stop = %d (%s)", rec.Code, rec.Body.String())
	}
	var stop forceStopResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &stop); err != nil {
		t.Fatalf("decode stop: %v", err)
	}
	if stop.ID != runID || stop.Status != "stopped" || stop.FinishedAt == nil || len(stop.StoppedMembers) != 3 {
		t.Fatalf("stop response = %+v", stop)
	}
	events = readSSEUntil(t, resp.Body, func(ev sseEvent) bool {
		if ev.Event != "run" {
			return false
		}
		var rs force.RunStatusEvent
		_ = json.Unmarshal([]byte(ev.Data), &rs)
		return rs.Status == "stopped"
	})
	var stoppedEvent *force.RunStatusEvent
	var sawStoppedMember bool
	for i := range events {
		switch events[i].Event {
		case "run":
			var rs force.RunStatusEvent
			_ = json.Unmarshal([]byte(events[i].Data), &rs)
			if rs.Status == "stopped" {
				stoppedEvent = &rs
			}
		case "member":
			var m force.MemberEvent
			_ = json.Unmarshal([]byte(events[i].Data), &m)
			if m.Name == "private-1" && m.Status == "stopped" {
				sawStoppedMember = true
			}
		}
	}
	if stoppedEvent == nil || stoppedEvent.FinishedAt == nil {
		t.Fatalf("terminal run event missing: %+v", events)
	}
	if !sawStoppedMember {
		t.Fatalf("private-1 stopped member event missing: %+v", events)
	}
	// After the terminal event the server closes the stream (EOF).
	rest := readSSE(t, resp.Body)
	if len(rest) != 0 {
		t.Fatalf("events after terminal run event: %+v", rest)
	}

	// Persisted state matches.
	rec = env.do(t, http.MethodGet, "/api/v1/force/"+runID, "")
	var detail force.RunDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &detail)
	if detail.Status != "stopped" || detail.ErrorCode != nil {
		t.Fatalf("final run = %+v", detail)
	}
	for _, m := range detail.Members {
		if m.Status != "stopped" {
			t.Fatalf("member %s = %q, want stopped", m.Name, m.Status)
		}
	}
	entries, err := env.board.Read(context.Background(), runID, force.ReadFilter{})
	if err != nil || len(entries) != 1 || entries[0].Agent != "user" || entries[0].Text != "Focus on the timeout first" {
		t.Fatalf("board entries = %+v, %v", entries, err)
	}
	raw, err := os.ReadFile(env.board.BoardPath(runID))
	if err != nil || !strings.Contains(string(raw), `"agent":"user"`) {
		t.Fatalf("board.jsonl = %q, %v", raw, err)
	}
}

// readSSE drains the remaining events of a stream until EOF.
func readSSE(t *testing.T, body io.Reader) []sseEvent {
	t.Helper()
	return readSSEUntil(t, body, nil)
}

func TestForceStreamFinishedRunSnapshot(t *testing.T) {
	llm := newForceRouteLLM(t)
	env := newForceRouteEnv(t, llm)
	launched := env.launch(t, jsonBody(map[string]any{"workspace_id": "ws_1", "goal": "Add retry logic", "worker_count": 2}))
	env.waitRun(t, launched.ID)

	resp, cancel := env.openStream(t, launched.ID)
	defer cancel()
	defer func() { _ = resp.Body.Close() }()
	events := readSSE(t, resp.Body)

	counts := map[string]int{}
	statuses := map[string]string{}
	for _, ev := range events {
		counts[ev.Event]++
		if ev.Event == "run" {
			var rs force.RunStatusEvent
			_ = json.Unmarshal([]byte(ev.Data), &rs)
			statuses[rs.Status] = rs.ID
		}
	}
	if counts["run"] != 1 || statuses["completed"] != launched.ID {
		t.Fatalf("snapshot run events = %+v (%+v)", counts, events)
	}
	if counts["member"] != 4 || counts["task"] != 2 || counts["board"] != 3 {
		t.Fatalf("snapshot counts = %+v", counts)
	}
}

func TestForceMessageValidation(t *testing.T) {
	llm := newForceRouteLLM(t)
	env := newForceRouteEnv(t, llm)

	// Completed run: not active → 409.
	launched := env.launch(t, jsonBody(map[string]any{"workspace_id": "ws_1", "goal": "Add retry logic", "worker_count": 1}))
	env.waitRun(t, launched.ID)
	if rec := env.do(t, http.MethodPost, "/api/v1/force/"+launched.ID+"/message", jsonBody(map[string]any{"text": "hi"})); rec.Code != http.StatusConflict || errorCode(t, rec) != CodeConflict {
		t.Fatalf("message on finished run = %d (%s)", rec.Code, rec.Body.String())
	}

	// Active (blocked) run for validation cases.
	llm.entered = make(chan struct{})
	llm.setBlockAfter(0) // block everything (planning included)
	active := env.launch(t, jsonBody(map[string]any{"workspace_id": "ws_1", "goal": "Another goal", "worker_count": 1}))
	select {
	case <-llm.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("run never reached the model")
	}
	defer func() {
		env.rt.Stop(active.ID)
		env.waitRun(t, active.ID)
	}()
	base := "/api/v1/force/" + active.ID + "/message"
	if rec := env.do(t, http.MethodPost, base, "{bad"); rec.Code != http.StatusBadRequest || errorCode(t, rec) != CodeValidationError {
		t.Fatalf("malformed = %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := env.do(t, http.MethodPost, base, jsonBody(map[string]any{"text": "  "})); rec.Code != http.StatusBadRequest || errorCode(t, rec) != CodeValidationError {
		t.Fatalf("blank text = %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := env.do(t, http.MethodPost, base, jsonBody(map[string]any{"text": strings.Repeat("x", 4001)})); rec.Code != http.StatusBadRequest {
		t.Fatalf("long text = %d", rec.Code)
	}
	if rec := env.do(t, http.MethodPost, base, jsonBody(map[string]any{"text": "hi", "extra": 1})); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field = %d", rec.Code)
	}
	if rec := env.do(t, http.MethodPost, base, jsonBody(map[string]any{"to": "private-9", "text": "hi"})); rec.Code != http.StatusNotFound || errorCode(t, rec) != CodeNotFound {
		t.Fatalf("unknown member = %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := env.do(t, http.MethodPost, "/api/v1/force/fr_missing/message", jsonBody(map[string]any{"text": "hi"})); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown run = %d", rec.Code)
	}
	// No `to` → the major; @mention in text is merged.
	rec := env.do(t, http.MethodPost, base, jsonBody(map[string]any{"text": "@private-1 please sync with the major"}))
	if rec.Code != http.StatusCreated {
		t.Fatalf("message default recipient = %d (%s)", rec.Code, rec.Body.String())
	}
	var msg forceMessageResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &msg)
	if len(msg.Mentions) != 2 || msg.Mentions[0] != "major" || msg.Mentions[1] != "private-1" {
		t.Fatalf("mentions = %+v", msg.Mentions)
	}
}

func TestForceStopValidationAndMemberStop(t *testing.T) {
	llm := newForceRouteLLM(t)
	env := newForceRouteEnv(t, llm)

	// Completed run → 409; unknown run → 404.
	done := env.launch(t, jsonBody(map[string]any{"workspace_id": "ws_1", "goal": "first", "worker_count": 1}))
	env.waitRun(t, done.ID)
	if rec := env.do(t, http.MethodPost, "/api/v1/force/"+done.ID+"/stop", "{}"); rec.Code != http.StatusConflict || errorCode(t, rec) != CodeConflict {
		t.Fatalf("stop finished = %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := env.do(t, http.MethodPost, "/api/v1/force/fr_missing/stop", "{}"); rec.Code != http.StatusNotFound {
		t.Fatalf("stop missing = %d", rec.Code)
	}

	// Active run with 2 workers; both block in their first model call.
	llm.mu.Lock()
	llm.callSeq = 0
	llm.blockAfter = 1
	llm.entered = make(chan struct{})
	llm.enteredOnce = sync.Once{}
	llm.mu.Unlock()
	active := env.launch(t, jsonBody(map[string]any{"workspace_id": "ws_1", "goal": "second", "worker_count": 2}))
	select {
	case <-llm.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("run never reached the model")
	}
	// Wait until both workers are working.
	deadline := time.Now().Add(5 * time.Second)
	var detail force.RunDTO
	for time.Now().Before(deadline) {
		rec := env.do(t, http.MethodGet, "/api/v1/force/"+active.ID, "")
		_ = json.Unmarshal(rec.Body.Bytes(), &detail)
		working := 0
		for _, m := range detail.Members {
			if m.Name != "major" && m.Status == "working" {
				working++
			}
		}
		if working == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	var w1, w2 force.MemberDTO
	for _, m := range detail.Members {
		switch m.Name {
		case "private-1":
			w1 = m
		case "private-2":
			w2 = m
		}
	}
	if w1.Status != "working" || w2.Status != "working" {
		t.Fatalf("workers not working: %+v", detail.Members)
	}

	// Unknown member → 404; malformed body → 400.
	if rec := env.do(t, http.MethodPost, "/api/v1/force/"+active.ID+"/stop", jsonBody(map[string]any{"member_id": "fm_missing"})); rec.Code != http.StatusNotFound || errorCode(t, rec) != CodeNotFound {
		t.Fatalf("stop unknown member = %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := env.do(t, http.MethodPost, "/api/v1/force/"+active.ID+"/stop", "{bad"); rec.Code != http.StatusBadRequest {
		t.Fatalf("stop malformed = %d", rec.Code)
	}

	// Stop worker-1 alone: worker-1 stops, worker-2 keeps working, run stays running.
	rec := env.do(t, http.MethodPost, "/api/v1/force/"+active.ID+"/stop", jsonBody(map[string]any{"member_id": w1.ID}))
	if rec.Code != http.StatusOK {
		t.Fatalf("stop member = %d (%s)", rec.Code, rec.Body.String())
	}
	var stop forceStopResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &stop)
	if stop.ID != active.ID || stop.Status != "running" || len(stop.StoppedMembers) != 1 || stop.StoppedMembers[0] != w1.ID || stop.FinishedAt != nil {
		t.Fatalf("member stop response = %+v", stop)
	}
	rec = env.do(t, http.MethodGet, "/api/v1/force/"+active.ID, "")
	_ = json.Unmarshal(rec.Body.Bytes(), &detail)
	for _, m := range detail.Members {
		switch m.Name {
		case "private-1":
			if m.Status != "stopped" {
				t.Fatalf("private-1 = %+v, want stopped", m)
			}
		case "private-2":
			if m.Status != "working" {
				t.Fatalf("private-2 = %+v, want still working", m)
			}
		}
	}
	// Stopping the same finished member again → 409.
	if rec := env.do(t, http.MethodPost, "/api/v1/force/"+active.ID+"/stop", jsonBody(map[string]any{"member_id": w1.ID})); rec.Code != http.StatusConflict || errorCode(t, rec) != CodeConflict {
		t.Fatalf("stop finished member = %d (%s)", rec.Code, rec.Body.String())
	}

	// Stop the whole run (empty body allowed): everything settles stopped.
	rec = env.do(t, http.MethodPost, "/api/v1/force/"+active.ID+"/stop", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("stop run = %d (%s)", rec.Code, rec.Body.String())
	}
	stop = forceStopResponse{}
	_ = json.Unmarshal(rec.Body.Bytes(), &stop)
	if stop.Status != "stopped" || stop.FinishedAt == nil || len(stop.StoppedMembers) == 0 {
		t.Fatalf("run stop response = %+v", stop)
	}
	rec = env.do(t, http.MethodGet, "/api/v1/force/"+active.ID, "")
	_ = json.Unmarshal(rec.Body.Bytes(), &detail)
	if detail.Status != "stopped" {
		t.Fatalf("run after stop = %+v", detail)
	}
	for _, m := range detail.Members {
		if m.Status != "stopped" {
			t.Fatalf("member %s = %q after stop", m.Name, m.Status)
		}
	}
	// A second stop → 409.
	if rec := env.do(t, http.MethodPost, "/api/v1/force/"+active.ID+"/stop", "{}"); rec.Code != http.StatusConflict {
		t.Fatalf("second stop = %d", rec.Code)
	}
}

func TestForceDelete(t *testing.T) {
	llm := newForceRouteLLM(t)
	env := newForceRouteEnv(t, llm)

	// Completed run with 2 workers → delete removes worktrees, keeps branches.
	done := env.launch(t, jsonBody(map[string]any{"workspace_id": "ws_1", "goal": "Add retry logic", "worker_count": 2}))
	env.waitRun(t, done.ID)
	wtPaths := make([]string, 0, 2)
	for _, m := range done.Members {
		if m.WorktreePath != nil {
			wtPaths = append(wtPaths, *m.WorktreePath)
		}
	}
	if len(wtPaths) != 2 {
		t.Fatalf("worktree paths = %v", wtPaths)
	}
	rec := env.do(t, http.MethodDelete, "/api/v1/force/"+done.ID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE = %d (%s)", rec.Code, rec.Body.String())
	}
	var del forceDeleteResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &del)
	if del.ID != done.ID || del.DeletedAt == "" || del.WorktreesRemoved != 2 {
		t.Fatalf("delete response = %+v", del)
	}
	for _, path := range wtPaths {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("worktree %s still exists: %v", path, err)
		}
	}
	// Branches are kept.
	out, err := exec.Command("git", "-C", env.repo, "branch", "--list", "vibe/force-"+done.ID+"/*").CombinedOutput()
	if err != nil || strings.Count(strings.TrimSpace(string(out)), "\n")+1 != 2 {
		t.Fatalf("branches after delete = %q, %v", out, err)
	}
	// The run is hidden from reads and lists; a second delete is 404.
	if rec := env.do(t, http.MethodGet, "/api/v1/force/"+done.ID, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("GET deleted = %d", rec.Code)
	}
	rec = env.do(t, http.MethodGet, "/api/v1/force", "")
	if strings.Contains(rec.Body.String(), done.ID) {
		t.Fatalf("deleted run still listed: %s", rec.Body.String())
	}
	if rec := env.do(t, http.MethodDelete, "/api/v1/force/"+done.ID, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("second delete = %d", rec.Code)
	}
	if rec := env.do(t, http.MethodDelete, "/api/v1/force/fr_missing", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("delete missing = %d", rec.Code)
	}

	// An active run cannot be deleted → 409.
	llm.mu.Lock()
	llm.callSeq = 0
	llm.blockAfter = 0
	llm.entered = make(chan struct{})
	llm.enteredOnce = sync.Once{}
	llm.mu.Unlock()
	active := env.launch(t, jsonBody(map[string]any{"workspace_id": "ws_1", "goal": "active", "worker_count": 1}))
	select {
	case <-llm.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("run never reached the model")
	}
	if rec := env.do(t, http.MethodDelete, "/api/v1/force/"+active.ID, ""); rec.Code != http.StatusConflict || errorCode(t, rec) != CodeConflict {
		t.Fatalf("delete active = %d (%s)", rec.Code, rec.Body.String())
	}
	env.rt.Stop(active.ID)
	env.waitRun(t, active.ID)
	llm.setBlockAfter(-1)

	// Deleting a finished run whose workspace was removed still cleans the
	// worktree directories (workspace lookup fails → path-only cleanup).
	second := env.launch(t, jsonBody(map[string]any{"workspace_id": "ws_1", "goal": "second", "worker_count": 1}))
	env.waitRun(t, second.ID)
	if _, err := env.q.SoftDeleteWorkspace(context.Background(), "ws_1"); err != nil {
		t.Fatalf("soft delete workspace: %v", err)
	}
	rec = env.do(t, http.MethodDelete, "/api/v1/force/"+second.ID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE after workspace removal = %d (%s)", rec.Code, rec.Body.String())
	}
	del = forceDeleteResponse{}
	_ = json.Unmarshal(rec.Body.Bytes(), &del)
	if del.WorktreesRemoved != 1 {
		t.Fatalf("worktrees removed = %d, want 1", del.WorktreesRemoved)
	}
}

func TestForceSSEBrokerDropsOldestButNeverTerminal(t *testing.T) {
	h := NewForceHandler(nil, nil)
	ch, cancel := h.subscribe("fr_x")
	defer cancel()
	for i := 0; i < forceStreamBuffer; i++ {
		h.publish("fr_x", force.RunEvent{Type: "member", Data: force.MemberEvent{Name: "private-1", Status: "working"}})
	}
	// A non-terminal event on a full queue is dropped.
	h.publish("fr_x", force.RunEvent{Type: "board", Data: force.BoardEvent{Seq: 99}})
	// The terminal run event replaces the oldest queued event.
	h.publish("fr_x", force.RunEvent{Type: "run", Data: force.RunStatusEvent{ID: "fr_x", Status: "completed"}})
	last := <-ch
	for len(ch) > 0 {
		last = <-ch
	}
	if last.Type != "run" {
		t.Fatalf("last queued event = %+v, want the terminal run event", last)
	}
	rs, ok := last.Data.(force.RunStatusEvent)
	if !ok || rs.Status != "completed" {
		t.Fatalf("terminal event data = %+v", last.Data)
	}
	// Unsubscribing removes the run's subscriber set.
	cancel()
	h.mu.Lock()
	n := len(h.subs)
	h.mu.Unlock()
	if n != 0 {
		t.Fatalf("subscribers left = %d", n)
	}
}

func TestForceDiffsAndApplyRoutes(t *testing.T) {
	llm := newForceRouteLLM(t)
	env := newForceRouteEnv(t, llm)

	run := env.launch(t, jsonBody(map[string]any{"workspace_id": "ws_1", "goal": "Add retry logic", "worker_count": 2}))
	env.waitRun(t, run.ID)
	var detail force.RunDTO
	rec := env.do(t, http.MethodGet, "/api/v1/force/"+run.ID, "")
	_ = json.Unmarshal(rec.Body.Bytes(), &detail)
	var w1, w2 force.MemberDTO
	for _, m := range detail.Members {
		switch m.Name {
		case "private-1":
			w1 = m
		case "private-2":
			w2 = m
		}
	}

	// GET /force/{id}/diffs: per-private + merged-candidate summaries.
	rec = env.do(t, http.MethodGet, "/api/v1/force/"+run.ID+"/diffs", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET diffs = %d (%s)", rec.Code, rec.Body.String())
	}
	var diffs force.ForceDiffsDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &diffs); err != nil {
		t.Fatalf("decode diffs: %v", err)
	}
	if len(diffs.Workers) != 2 || diffs.Workers[0].Name != "private-1" || diffs.Workers[1].Name != "private-2" {
		t.Fatalf("workers = %+v", diffs.Workers)
	}
	for i, w := range diffs.Workers {
		if w.FilesChanged != 1 || w.Additions != 1 || w.Deletions != 0 || !strings.HasPrefix(w.Diff.SnapshotID, "snap_") || len(w.Diff.Files) != 1 {
			t.Fatalf("worker[%d] diff = %+v", i, w)
		}
		if w.Diff.Files[0].Path != w.Name+".txt" || w.Diff.Files[0].Status != "added" {
			t.Fatalf("worker[%d] file = %+v", i, w.Diff.Files[0])
		}
	}
	if diffs.Merged == nil || diffs.Merged.FilesChanged != 2 || diffs.Merged.Additions != 2 || len(diffs.Merged.Conflicts) != 0 {
		t.Fatalf("merged = %+v", diffs.Merged)
	}

	// POST /force/{id}/apply: applies both clean workers as one snapshot.
	rec = env.do(t, http.MethodPost, "/api/v1/force/"+run.ID+"/apply", jsonBody(map[string]any{"worker_ids": []string{w1.ID, w2.ID}}))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST apply = %d (%s)", rec.Code, rec.Body.String())
	}
	var applied force.ApplyResultDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &applied); err != nil {
		t.Fatalf("decode apply: %v", err)
	}
	if applied.ForceRunID != run.ID || len(applied.AppliedMembers) != 2 || applied.FilesChanged != 2 ||
		!strings.HasPrefix(applied.SnapshotID, "snap_") || !strings.HasPrefix(applied.TurnSnapshotID, "ts_") || len(applied.Conflicts) != 0 {
		t.Fatalf("apply = %+v", applied)
	}
	for _, name := range []string{"private-1.txt", "private-2.txt"} {
		if _, err := os.Stat(filepath.Join(env.repo, name)); err != nil {
			t.Fatalf("main tree missing %s: %v", name, err)
		}
	}
	// The workspace review diff is bound to the returned snapshot id.
	rec = env.do(t, http.MethodGet, "/api/v1/workspaces/ws_1/diff", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET workspace diff = %d (%s)", rec.Code, rec.Body.String())
	}
	var review services.DiffResult
	_ = json.Unmarshal(rec.Body.Bytes(), &review)
	if review.SnapshotID != applied.SnapshotID || len(review.Files) != 2 {
		t.Fatalf("review diff = %q (apply %q), %d files", review.SnapshotID, applied.SnapshotID, len(review.Files))
	}
	// The recorded turn snapshot reverts the whole apply as one turn.
	rec = env.do(t, http.MethodPost, "/api/v1/workspaces/ws_1/revert", jsonBody(map[string]any{"turn_snapshot_id": applied.TurnSnapshotID, "confirm": true}))
	if rec.Code != http.StatusOK {
		t.Fatalf("revert apply snapshot = %d (%s)", rec.Code, rec.Body.String())
	}
	for _, name := range []string{"private-1.txt", "private-2.txt"} {
		if _, err := os.Stat(filepath.Join(env.repo, name)); !os.IsNotExist(err) {
			t.Fatalf("%s still present after revert: %v", name, err)
		}
	}

	// Conflict: both workers edit the same file → 409 with details.conflicts,
	// main tree untouched.
	run2 := env.launch(t, jsonBody(map[string]any{"workspace_id": "ws_1", "goal": "Edit a.txt", "worker_count": 2}))
	env.waitRun(t, run2.ID)
	rec = env.do(t, http.MethodGet, "/api/v1/force/"+run2.ID, "")
	detail = force.RunDTO{}
	_ = json.Unmarshal(rec.Body.Bytes(), &detail)
	var c1, c2, coord2, captain2 force.MemberDTO
	for _, m := range detail.Members {
		switch m.Name {
		case "private-1":
			c1 = m
		case "private-2":
			c2 = m
		case "major":
			coord2 = m
		case "captain":
			captain2 = m
		}
	}
	commitInWorktree := func(wt, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(wt, "a.txt"), []byte(content), 0o644); err != nil {
			t.Fatalf("write a.txt: %v", err)
		}
		for _, args := range [][]string{{"add", "a.txt"}, {"commit", "-q", "-m", "edit a.txt"}} {
			cmd := exec.Command("git", append([]string{"-C", wt}, args...)...)
			cmd.Env = append(os.Environ(),
				"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v (%s)", args, err, out)
			}
		}
	}
	commitInWorktree(*c1.WorktreePath, "from private-1\n")
	commitInWorktree(*c2.WorktreePath, "from private-2\n")
	rec = env.do(t, http.MethodPost, "/api/v1/force/"+run2.ID+"/apply", jsonBody(map[string]any{"worker_ids": []string{c1.ID, c2.ID}}))
	if rec.Code != http.StatusConflict {
		t.Fatalf("conflicting apply = %d (%s)", rec.Code, rec.Body.String())
	}
	var conflictEnv struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Details struct {
				Conflicts []force.ApplyConflict `json:"conflicts"`
			} `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &conflictEnv); err != nil {
		t.Fatalf("decode conflict: %v", err)
	}
	if conflictEnv.Error.Code != CodeConflict || len(conflictEnv.Error.Details.Conflicts) != 1 ||
		conflictEnv.Error.Details.Conflicts[0].Path != "a.txt" ||
		len(conflictEnv.Error.Details.Conflicts[0].Members) != 2 {
		t.Fatalf("conflict envelope = %+v (%s)", conflictEnv, rec.Body.String())
	}
	if raw, err := os.ReadFile(filepath.Join(env.repo, "a.txt")); err != nil || string(raw) != "alpha\n" {
		t.Fatalf("main a.txt = %q, %v (must be untouched)", raw, err)
	}
	out, err := exec.Command("git", "-C", env.repo, "status", "--porcelain").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "" {
		t.Fatalf("main tree dirty after conflict: %q, %v", out, err)
	}
	// The diffs endpoint reports the conflict in the merged candidate.
	rec = env.do(t, http.MethodGet, "/api/v1/force/"+run2.ID+"/diffs", "")
	diffs = force.ForceDiffsDTO{}
	_ = json.Unmarshal(rec.Body.Bytes(), &diffs)
	if diffs.Merged == nil || len(diffs.Merged.Conflicts) != 1 || diffs.Merged.Conflicts[0].Path != "a.txt" {
		t.Fatalf("merged conflicts = %+v", diffs.Merged)
	}

	// Validation.
	if rec := env.do(t, http.MethodPost, "/api/v1/force/"+run2.ID+"/apply", jsonBody(map[string]any{"worker_ids": []string{}})); rec.Code != http.StatusBadRequest || errorCode(t, rec) != CodeValidationError {
		t.Fatalf("empty worker_ids = %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := env.do(t, http.MethodPost, "/api/v1/force/"+run2.ID+"/apply", "{bad"); rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed apply = %d", rec.Code)
	}
	if rec := env.do(t, http.MethodPost, "/api/v1/force/"+run2.ID+"/apply", jsonBody(map[string]any{"worker_ids": []string{c1.ID}, "extra": 1})); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field apply = %d", rec.Code)
	}
	if rec := env.do(t, http.MethodPost, "/api/v1/force/"+run2.ID+"/apply", jsonBody(map[string]any{"worker_ids": []string{"fm_missing"}})); rec.Code != http.StatusNotFound || errorCode(t, rec) != CodeNotFound {
		t.Fatalf("unknown member apply = %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := env.do(t, http.MethodPost, "/api/v1/force/"+run2.ID+"/apply", jsonBody(map[string]any{"worker_ids": []string{coord2.ID}})); rec.Code != http.StatusBadRequest {
		t.Fatalf("major apply = %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := env.do(t, http.MethodPost, "/api/v1/force/"+run2.ID+"/apply", jsonBody(map[string]any{"worker_ids": []string{captain2.ID}})); rec.Code != http.StatusBadRequest {
		t.Fatalf("captain apply = %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := env.do(t, http.MethodGet, "/api/v1/force/fr_missing/diffs", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("diffs missing = %d", rec.Code)
	}
	if rec := env.do(t, http.MethodPost, "/api/v1/force/fr_missing/apply", jsonBody(map[string]any{"worker_ids": []string{c1.ID}})); rec.Code != http.StatusNotFound {
		t.Fatalf("apply missing = %d", rec.Code)
	}

	// Active run → diffs and apply are 409.
	llm.mu.Lock()
	llm.callSeq = 0
	llm.blockAfter = 0
	llm.entered = make(chan struct{})
	llm.enteredOnce = sync.Once{}
	llm.mu.Unlock()
	active := env.launch(t, jsonBody(map[string]any{"workspace_id": "ws_1", "goal": "active", "worker_count": 1}))
	select {
	case <-llm.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("run never reached the model")
	}
	if rec := env.do(t, http.MethodGet, "/api/v1/force/"+active.ID+"/diffs", ""); rec.Code != http.StatusConflict || errorCode(t, rec) != CodeConflict {
		t.Fatalf("diffs active = %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := env.do(t, http.MethodPost, "/api/v1/force/"+active.ID+"/apply", jsonBody(map[string]any{"worker_ids": []string{c1.ID}})); rec.Code != http.StatusConflict {
		t.Fatalf("apply active = %d (%s)", rec.Code, rec.Body.String())
	}
	env.rt.Stop(active.ID)
	env.waitRun(t, active.ID)
}

func TestForceBoardAndTasksRoutes(t *testing.T) {
	llm := newForceRouteLLM(t)
	env := newForceRouteEnv(t, llm)

	run := env.launch(t, jsonBody(map[string]any{"workspace_id": "ws_1", "goal": "Add retry logic", "worker_count": 2}))
	env.waitRun(t, run.ID)

	type boardList struct {
		Items      []forceBoardEntryResponse `json:"items"`
		NextCursor *string                   `json:"next_cursor"`
		HasMore    bool                      `json:"has_more"`
	}
	// GET /force/{id}/board: entries in seq order with the documented row shape.
	rec := env.do(t, http.MethodGet, "/api/v1/force/"+run.ID+"/board", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET board = %d (%s)", rec.Code, rec.Body.String())
	}
	var board boardList
	if err := json.Unmarshal(rec.Body.Bytes(), &board); err != nil {
		t.Fatalf("decode board: %v", err)
	}
	if len(board.Items) != 3 || board.HasMore || board.NextCursor != nil {
		t.Fatalf("board = %+v", board)
	}
	if board.Items[0].Seq != 1 || board.Items[1].Seq != 2 || board.Items[2].Seq != 3 {
		t.Fatalf("board seqs = %d,%d,%d", board.Items[0].Seq, board.Items[1].Seq, board.Items[2].Seq)
	}
	agents := map[string]bool{}
	for _, item := range board.Items[:2] {
		agents[item.Agent] = true
		if item.ID == "" || item.Channel != "DEFAULT" || item.MentionsJSON != `["major"]` ||
			!strings.Contains(item.Text, "wrote") || item.CreatedAt == "" {
			t.Fatalf("board item = %+v", item)
		}
	}
	if !agents["private-1"] || !agents["private-2"] {
		t.Fatalf("board agents = %v", agents)
	}
	if report := board.Items[2]; report.Agent != "captain" || report.MentionsJSON != `["major"]` ||
		!strings.HasPrefix(report.Text, "VERDICT: PASS") {
		t.Fatalf("captain report = %+v", report)
	}

	// Filters: channel (ALL = every channel), agent, since_seq, limit + cursor.
	getBoard := func(query string) boardList {
		t.Helper()
		rec := env.do(t, http.MethodGet, "/api/v1/force/"+run.ID+"/board?"+query, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET board?%s = %d (%s)", query, rec.Code, rec.Body.String())
		}
		var out boardList
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode board?%s: %v", query, err)
		}
		return out
	}
	if got := getBoard("channel=ALL"); len(got.Items) != 3 {
		t.Fatalf("channel=ALL items = %d", len(got.Items))
	}
	if got := getBoard("channel=DEFAULT"); len(got.Items) != 3 {
		t.Fatalf("channel=DEFAULT items = %d", len(got.Items))
	}
	if got := getBoard("channel=TOPIC"); len(got.Items) != 0 {
		t.Fatalf("channel=TOPIC items = %d", len(got.Items))
	}
	// The two privates post concurrently, so the author of seq 2 is whichever
	// private finished second.
	secondAgent := board.Items[1].Agent
	if got := getBoard("agent=" + url.QueryEscape(secondAgent)); len(got.Items) != 1 || got.Items[0].Seq != 2 {
		t.Fatalf("agent filter (%s) = %+v", secondAgent, got.Items)
	}
	if got := getBoard("agent=captain"); len(got.Items) != 1 || got.Items[0].Seq != 3 {
		t.Fatalf("agent filter (captain) = %+v", got.Items)
	}
	if got := getBoard("since_seq=1"); len(got.Items) != 2 || got.Items[0].Seq != 2 || got.Items[1].Seq != 3 {
		t.Fatalf("since_seq filter = %+v", got.Items)
	}
	page1 := getBoard("limit=1")
	if len(page1.Items) != 1 || page1.Items[0].Seq != 1 || !page1.HasMore || page1.NextCursor == nil {
		t.Fatalf("page 1 = %+v", page1)
	}
	page2 := getBoard("limit=2&cursor=" + url.QueryEscape(*page1.NextCursor))
	if len(page2.Items) != 2 || page2.Items[0].Seq != 2 || page2.Items[1].Seq != 3 || page2.HasMore || page2.NextCursor != nil {
		t.Fatalf("page 2 = %+v", page2)
	}

	// Invalid filters → 400; missing run → 404.
	for _, query := range []string{"channel=SIDEBAR", "limit=0", "limit=501", "limit=abc", "since_seq=-1", "since_seq=x", "cursor=!!"} {
		rec := env.do(t, http.MethodGet, "/api/v1/force/"+run.ID+"/board?"+query, "")
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != CodeValidationError {
			t.Fatalf("GET board?%s = %d (%s)", query, rec.Code, rec.Body.String())
		}
	}
	if rec := env.do(t, http.MethodGet, "/api/v1/force/fr_missing/board", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("board missing run = %d", rec.Code)
	}

	// GET /force/{id}/tasks: list envelope of the run's tasks.
	rec = env.do(t, http.MethodGet, "/api/v1/force/"+run.ID+"/tasks", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET tasks = %d (%s)", rec.Code, rec.Body.String())
	}
	var tasks struct {
		Items      []force.TaskDTO `json:"items"`
		NextCursor *string         `json:"next_cursor"`
		HasMore    bool            `json:"has_more"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &tasks); err != nil {
		t.Fatalf("decode tasks: %v", err)
	}
	if len(tasks.Items) != 2 || tasks.HasMore || tasks.NextCursor != nil {
		t.Fatalf("tasks = %+v", tasks)
	}
	if tasks.Items[0].Title != "Add retry helper" || tasks.Items[0].Status != "done" ||
		tasks.Items[0].ClaimedByMemberID == nil || tasks.Items[0].ResultSummary == nil ||
		tasks.Items[0].Description == "" {
		t.Fatalf("task[0] = %+v", tasks.Items[0])
	}
	if rec := env.do(t, http.MethodGet, "/api/v1/force/fr_missing/tasks", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("tasks missing run = %d", rec.Code)
	}

	// Deleting the finished run soft-hides it (board + tasks 404 afterwards).
	if rec := env.do(t, http.MethodDelete, "/api/v1/force/"+run.ID, ""); rec.Code != http.StatusOK {
		t.Fatalf("DELETE = %d (%s)", rec.Code, rec.Body.String())
	}
	for _, path := range []string{"/board", "/tasks", "/diffs", "/stream", ""} {
		if rec := env.do(t, http.MethodGet, "/api/v1/force/"+run.ID+path, ""); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s after delete = %d", path, rec.Code)
		}
	}

	// Board and tasks are also served while a run is active (after planning).
	llm.mu.Lock()
	llm.callSeq = 0
	llm.blockAfter = 1 // planning succeeds, worker calls block
	llm.entered = make(chan struct{})
	llm.enteredOnce = sync.Once{}
	llm.mu.Unlock()
	active := env.launch(t, jsonBody(map[string]any{"workspace_id": "ws_1", "goal": "active run", "worker_count": 1}))
	select {
	case <-llm.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("active run never reached the model")
	}
	rec = env.do(t, http.MethodGet, "/api/v1/force/"+active.ID+"/tasks", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Add retry helper") {
		t.Fatalf("active tasks = %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := env.do(t, http.MethodGet, "/api/v1/force/"+active.ID+"/board", ""); rec.Code != http.StatusOK {
		t.Fatalf("active board = %d (%s)", rec.Code, rec.Body.String())
	}
	env.rt.Stop(active.ID)
	env.waitRun(t, active.ID)
}
