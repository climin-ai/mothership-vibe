package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/policy"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/secrets"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

type fakeLLM struct {
	mu       sync.Mutex
	scripts  [][]string
	requests []struct {
		Messages []agent.Message  `json:"messages"`
		Model    string           `json:"model"`
		Tools    []agent.ToolSpec `json:"tools"`
	}
	block   chan struct{} // when non-nil the first response waits for close
	entered chan struct{}
	srv     *httptest.Server
}

func newFakeLLM(t *testing.T, scripts ...[]string) *fakeLLM {
	t.Helper()
	f := &fakeLLM{scripts: scripts}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The provider model list is a plain JSON GET, not an LLM call.
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"data":[{"id":"fake-model","name":"Fake Model","context_length":128000}]}`)
			return
		}
		var req struct {
			Messages []agent.Message  `json:"messages"`
			Model    string           `json:"model"`
			Tools    []agent.ToolSpec `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.mu.Lock()
		idx := len(f.requests)
		f.requests = append(f.requests, req)
		block, entered := f.block, f.entered
		var frames []string
		if idx < len(f.scripts) {
			frames = f.scripts[idx]
		} else if len(f.scripts) > 0 {
			frames = f.scripts[len(f.scripts)-1]
		}
		f.mu.Unlock()
		if block != nil && idx == 0 {
			if entered != nil {
				close(entered)
			}
			select {
			case <-block:
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fl, _ := w.(http.Flusher)
		for _, frame := range frames {
			fmt.Fprintf(w, "data: %s\n\n", frame)
			if fl != nil {
				fl.Flush()
			}
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeLLM) baseURL() string { return f.srv.URL + "/v1" }

type chatTestEnv struct {
	router      http.Handler
	q           *db.Queries
	chat        *ChatHandler
	snapshots   *services.SnapshotService
	prs         *services.PRService
	attachments *services.AttachmentsService
	githubLogin *services.GitHubLoginService
	dataDir     string
}

func newChatTestEnv(t *testing.T) *chatTestEnv {
	t.Helper()
	return newChatTestEnvWithRegistry(t, tools.NewRegistry())
}

func newChatTestEnvWithRegistry(t *testing.T, registry *tools.Registry) *chatTestEnv {
	t.Helper()
	return newChatTestEnvWithDeps(t, registry, nil)
}

// newChatTestEnvWithDeps builds the chat test env; mutate (optional) adjusts
// the ChatDeps (policy config, ruleset, approval manager) before the handler
// and router are built.
func newChatTestEnvWithDeps(t *testing.T, registry *tools.Registry, mutate func(*ChatDeps)) *chatTestEnv {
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
	orch := agent.NewOrchestrator(agent.NewOpenAIClient(), registry)
	providerSvc := services.NewProviderService(q, store, nil)
	workspaceSvc := services.NewWorkspaceService(q, store)
	sessionSvc := services.NewSessionService(q)
	dataDir := t.TempDir()
	attachmentSvc := services.NewAttachmentsService(q, dataDir)
	chatDeps := ChatDeps{
		Queries: q, Secrets: store, Providers: providerSvc, Orchestrator: orch, Registry: registry,
		Policy:      policy.Config{ShellEnabled: true},
		Snapshots:   services.NewSnapshotService(q),
		Attachments: attachmentSvc,
		Sessions:    sessionSvc,
		Plans:       services.NewPlansService(q, sessionSvc),
	}
	if mutate != nil {
		mutate(&chatDeps)
	}
	chat := NewChatHandler(chatDeps)
	snapshotSvc := chatDeps.Snapshots
	if snapshotSvc == nil {
		snapshotSvc = services.NewSnapshotService(q)
	}
	prSvc := services.NewPRService(q, store, snapshotSvc)
	prSvc.Safety = chatDeps.Safety
	githubLogin := services.NewGitHubLoginService(q, workspaceSvc)
	router := NewRouter(Deps{
		Version: "test", StartedAt: time.Now(), Token: routeTestToken,
		AllowedHosts: AllowedHostsForPort(testPort),
		Secrets:      store, Providers: providerSvc, Workspaces: workspaceSvc, Sessions: sessionSvc, Chat: chat,
		Snapshots:   snapshotSvc,
		PRs:         prSvc,
		Attachments: attachmentSvc,
		Plans:       chatDeps.Plans,
		Safety:      chatDeps.Safety,
		GitHubLogin: githubLogin,
		Reports:     chatDeps.Reports,
	})
	return &chatTestEnv{router: router, q: q, chat: chat, snapshots: snapshotSvc, prs: prSvc, attachments: attachmentSvc, githubLogin: githubLogin, dataDir: dataDir}
}

func (e *chatTestEnv) setupSession(t *testing.T, baseURL string, kind string) (sessionID, workspaceID string) {
	t.Helper()
	// Provider pointing at the fake LLM, with an API key.
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/providers", jsonBody(map[string]any{
		"name": "Fake LLM", "slug": "fake-llm", "base_url": baseURL, "api_key": "k", "default_model": "fake-model",
	})))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create provider = %d (%s)", rec.Code, rec.Body.String())
	}
	var prov services.ProviderDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &prov)

	if kind == "code" {
		dir := filepath.Join(t.TempDir(), "app")
		_ = os.MkdirAll(dir, 0o755)
		_ = os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello world\n"), 0o644)
		rec = httptest.NewRecorder()
		e.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces", jsonBody(map[string]any{"local_path": dir})))
		if rec.Code != http.StatusCreated {
			t.Fatalf("create workspace = %d (%s)", rec.Code, rec.Body.String())
		}
		var ws services.WorkspaceDTO
		_ = json.Unmarshal(rec.Body.Bytes(), &ws)
		workspaceID = ws.ID
	}
	body := map[string]any{"kind": kind, "provider_id": prov.ID}
	if kind == "code" {
		body["workspace_id"] = workspaceID
	}
	rec = httptest.NewRecorder()
	e.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions", jsonBody(body)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create session = %d (%s)", rec.Code, rec.Body.String())
	}
	var sess services.SessionDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &sess)
	return sess.ID, workspaceID
}

func chatBody(sessionID, workspaceID, text string) string {
	body := map[string]any{
		"session_id": sessionID,
		"messages": []map[string]any{
			{"id": "u1", "role": "user", "parts": []map[string]any{{"type": "text", "text": text}}},
		},
	}
	if workspaceID != "" {
		body["workspace_id"] = workspaceID
	}
	b, _ := json.Marshal(body)
	return string(b)
}

func TestChatStreamsToolRoundTripAndPersists(t *testing.T) {
	llm := newFakeLLM(t,
		// Turn 1, step 1: tool call read_file.
		[]string{
			`{"choices":[{"delta":{"content":"Let me read it."}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.txt\"}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":40,"completion_tokens":8}}`,
		},
		// Turn 1, step 2: final answer.
		[]string{
			`{"choices":[{"delta":{"content":"Done."}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":60,"completion_tokens":4}}`,
		},
		// Turn 2: follow-up.
		[]string{
			`{"choices":[{"delta":{"content":"Again."}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":90,"completion_tokens":2}}`,
		},
	)
	env := newChatTestEnv(t)
	sessionID, workspaceID := env.setupSession(t, llm.baseURL(), "code")

	// --- Turn 1 -----------------------------------------------------------------
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", chatBody(sessionID, workspaceID, "Read a.txt")))
	if rec.Code != http.StatusOK {
		t.Fatalf("chat status = %d (%s)", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream; charset=utf-8" {
		t.Fatalf("content-type = %q", ct)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`"type":"start"`, `"type":"text-delta"`, `"type":"tool-input-start"`,
		`"type":"tool-input-delta"`, `"type":"tool-input-available"`,
		`"type":"tool-output-available"`, `hello world`,
		`"type":"data-telemetry"`, `"type":"data-run"`, `"status":"completed"`,
		`"type":"finish"`, `data: [DONE]`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("stream missing %q\n%s", want, body)
		}
	}
	if !strings.HasSuffix(body, "data: [DONE]\n\n") {
		t.Fatal("stream must end with [DONE]")
	}

	// DB: messages, run, tool_calls.
	ctx := context.Background()
	msgs, _, err := env.q.ListMessages(ctx, sessionID, db.ListParams{Limit: 50})
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	if len(msgs) != 3 {
		t.Fatalf("messages = %d, want 3 (user + assistant step1 + assistant final)", len(msgs))
	}
	if msgs[0].Role != "user" || msgs[0].Content != "Read a.txt" || msgs[0].RunID != nil {
		t.Fatalf("user message = %+v", msgs[0])
	}
	if msgs[1].Role != "assistant" || msgs[1].RunID == nil || msgs[1].PartsJSON == nil ||
		!strings.Contains(*msgs[1].PartsJSON, `"type":"tool-read_file"`) ||
		!strings.Contains(*msgs[1].PartsJSON, `"state":"output-available"`) ||
		!strings.Contains(*msgs[1].PartsJSON, `"toolCallId":"call_1"`) {
		t.Fatalf("assistant step1 = %+v (%v)", msgs[1], msgs[1].PartsJSON)
	}
	if msgs[2].Role != "assistant" || msgs[2].Content != "Done." || msgs[2].RunID == nil {
		t.Fatalf("assistant final = %+v", msgs[2])
	}
	if *msgs[1].RunID != *msgs[2].RunID {
		t.Fatal("assistant messages of one turn must share the run_id")
	}
	runID := *msgs[2].RunID

	run, err := env.q.GetRun(ctx, runID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if run.Status != "completed" || run.InputTokens != 100 || run.OutputTokens != 12 {
		t.Fatalf("run = %+v", run)
	}
	if run.DurationMS < 0 || run.TokensPerSec < 0 {
		t.Fatalf("run telemetry = %+v", run)
	}
	if run.ContextLimit == nil || *run.ContextLimit != 128000 {
		t.Fatalf("run context_limit = %v, want 128000 from the provider model list", run.ContextLimit)
	}

	tcs, err := env.q.ListToolCalls(ctx, runID)
	if err != nil {
		t.Fatalf("ListToolCalls: %v", err)
	}
	if len(tcs) != 1 {
		t.Fatalf("tool calls = %d, want 1", len(tcs))
	}
	tc := tcs[0]
	if tc.ToolName != "read_file" || tc.Status != "success" || tc.OutputPreview == nil || !strings.Contains(*tc.OutputPreview, "hello world") {
		t.Fatalf("tool call = %+v", tc)
	}
	if !strings.Contains(tc.ArgsJSON, `"a.txt"`) {
		t.Fatalf("tool args = %q", tc.ArgsJSON)
	}

	// Session totals updated.
	sess, _ := env.q.GetSession(ctx, sessionID)
	if sess.TotalTokens != 112 {
		t.Fatalf("session total_tokens = %d, want 112", sess.TotalTokens)
	}

	// --- Turn 2: history is rebuilt from the DB ---------------------------------
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", chatBody(sessionID, workspaceID, "Thanks")))
	if rec.Code != http.StatusOK {
		t.Fatalf("chat turn2 status = %d (%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "Again.") {
		t.Fatalf("turn2 stream = %s", rec.Body.String())
	}
	llm.mu.Lock()
	defer llm.mu.Unlock()
	if len(llm.requests) != 3 {
		t.Fatalf("LLM requests = %d, want 3 (2 for turn1 + 1 for turn2)", len(llm.requests))
	}
	roles := make([]string, 0, len(llm.requests[2].Messages))
	for _, m := range llm.requests[2].Messages {
		roles = append(roles, m.Role)
	}
	wantRoles := "system,user,assistant,tool,assistant,user"
	if strings.Join(roles, ",") != wantRoles {
		t.Fatalf("turn2 history roles = %v, want %s", roles, wantRoles)
	}
	if llm.requests[2].Messages[0].Role != "system" || !strings.Contains(llm.requests[2].Messages[0].Content, "Mothership Vibe") {
		t.Fatalf("system prompt = %q", llm.requests[2].Messages[0].Content)
	}
}

func TestChatPersistsRunCommandSandboxLayer(t *testing.T) {
	if _, err := exec.LookPath("bwrap"); err != nil {
		t.Skip("bwrap not installed")
	}
	llm := newFakeLLM(t,
		// Step 1: run_command tool call.
		[]string{
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_cmd","type":"function","function":{"name":"run_command","arguments":"{\"command\":\"echo sandboxed\"}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":30,"completion_tokens":6}}`,
		},
		// Step 2: final answer.
		[]string{
			`{"choices":[{"delta":{"content":"Ran it."}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":50,"completion_tokens":4}}`,
		},
	)
	registry := tools.NewRegistryWithOptions(tools.Options{
		ShellEnabled: true,
		SandboxMode:  "auto",
		SandboxCaps:  &tools.SandboxCapabilities{Bwrap: true, Seccomp: true},
	})
	env := newChatTestEnvWithRegistry(t, registry)
	sessionID, workspaceID := env.setupSession(t, llm.baseURL(), "code")

	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", chatBody(sessionID, workspaceID, "Run echo")))
	if rec.Code != http.StatusOK {
		t.Fatalf("chat status = %d (%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "sandboxed") {
		t.Fatalf("stream missing tool output: %s", rec.Body.String())
	}

	ctx := context.Background()
	msgs, _, err := env.q.ListMessages(ctx, sessionID, db.ListParams{Limit: 50})
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	if len(msgs) != 3 || msgs[1].RunID == nil {
		t.Fatalf("messages = %+v", msgs)
	}
	runID := *msgs[1].RunID
	tcs, err := env.q.ListToolCalls(ctx, runID)
	if err != nil {
		t.Fatalf("ListToolCalls: %v", err)
	}
	if len(tcs) != 1 {
		t.Fatalf("tool calls = %d, want 1", len(tcs))
	}
	tc := tcs[0]
	if tc.ToolName != "run_command" || tc.Status != "success" {
		t.Fatalf("tool call = %+v", tc)
	}
	if tc.SandboxLayer == nil || *tc.SandboxLayer != "bwrap+seccomp" {
		t.Fatalf("sandbox_layer = %v, want bwrap+seccomp", tc.SandboxLayer)
	}
	if tc.ExitCode == nil || *tc.ExitCode != 0 {
		t.Fatalf("exit_code = %v, want 0", tc.ExitCode)
	}
	if tc.OutputPreview == nil || !strings.Contains(*tc.OutputPreview, "sandboxed") {
		t.Fatalf("output_preview = %v", tc.OutputPreview)
	}
}

func TestChatConcurrencyAndErrors(t *testing.T) {
	// Blocking LLM for the concurrency check.
	block := make(chan struct{})
	entered := make(chan struct{})
	slow := newFakeLLM(t, []string{`{"choices":[{"delta":{"content":"slow"},"finish_reason":"stop"}]}`})
	slow.mu.Lock()
	slow.block = block
	slow.entered = entered
	slow.mu.Unlock()

	env := newChatTestEnv(t)
	sessionID, workspaceID := env.setupSession(t, slow.baseURL(), "code")

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec := httptest.NewRecorder()
		env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", chatBody(sessionID, workspaceID, "first")))
		done <- rec
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("first chat never reached the LLM")
	}
	// Second concurrent turn on the same session -> 409.
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", chatBody(sessionID, workspaceID, "second")))
	if rec.Code != http.StatusConflict {
		t.Fatalf("concurrent chat = %d, want 409 (%s)", rec.Code, rec.Body.String())
	}
	close(block)
	first := <-done
	if first.Code != http.StatusOK {
		t.Fatalf("first chat = %d (%s)", first.Code, first.Body.String())
	}

	// 401 without token.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, loopbackRequest(http.MethodPost, "/api/v1/chat"))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated chat = %d, want 401", rec.Code)
	}
	// 404 unknown session.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", chatBody("sess_nope", "", "hi")))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown session = %d, want 404", rec.Code)
	}
	// 400 empty user text.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", `{"session_id":"`+sessionID+`","messages":[{"id":"u","role":"user","parts":[{"type":"text","text":"  "}]}]}`))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty prompt = %d, want 400", rec.Code)
	}
	// 400 chat session with a workspace_id.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions", `{"kind":"chat","provider_id":"prov_fake-llm"}`))
	var chatSess services.SessionDTO
	if rec.Code == http.StatusCreated {
		_ = json.Unmarshal(rec.Body.Bytes(), &chatSess)
		rec = httptest.NewRecorder()
		env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", chatBody(chatSess.ID, workspaceID, "hi")))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("chat session with workspace = %d, want 400", rec.Code)
		}
	}
	// 400 code session with mode chat.
	rec = httptest.NewRecorder()
	body := `{"session_id":"` + sessionID + `","mode":"chat","messages":[{"id":"u","role":"user","parts":[{"type":"text","text":"hi"}]}]}`
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", body))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("code session mode chat = %d, want 400", rec.Code)
	}
	// 422 provider without an API key.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/providers", `{"name":"No Key","slug":"nokey","base_url":"https://x.test/v1","default_model":"m"}`))
	var noKey services.ProviderDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &noKey)
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPatch, "/api/v1/sessions/"+sessionID, `{"provider_id":"`+noKey.ID+`"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("patch session provider = %d (%s)", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", chatBody(sessionID, workspaceID, "hi")))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("provider without key = %d, want 422 (%s)", rec.Code, rec.Body.String())
	}
}
