package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/policy"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

// streamingRecorder is an http.ResponseWriter that captures each SSE write on
// a channel, so a test can observe a paused stream while the handler goroutine
// blocks on the approval gate.
type streamingRecorder struct {
	mu     sync.Mutex
	header http.Header
	status int
	body   strings.Builder
	chunks chan string
}

func newStreamingRecorder() *streamingRecorder {
	return &streamingRecorder{header: http.Header{}, chunks: make(chan string, 256)}
}

func (r *streamingRecorder) Header() http.Header { return r.header }

func (r *streamingRecorder) WriteHeader(code int) {
	r.mu.Lock()
	r.status = code
	r.mu.Unlock()
}

func (r *streamingRecorder) Write(p []byte) (int, error) {
	r.mu.Lock()
	r.body.Write(p)
	r.mu.Unlock()
	select {
	case r.chunks <- string(p):
	default:
	}
	return len(p), nil
}

func (r *streamingRecorder) Flush() {}

func (r *streamingRecorder) Body() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.body.String()
}

type chatStream struct {
	rec  *streamingRecorder
	done chan struct{}
}

func startChat(t *testing.T, env *chatTestEnv, sessionID, workspaceID, text string) *chatStream {
	t.Helper()
	rec := newStreamingRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", chatBody(sessionID, workspaceID, text)))
	}()
	return &chatStream{rec: rec, done: done}
}

func (s *chatStream) wait(t *testing.T) {
	t.Helper()
	select {
	case <-s.done:
	case <-time.After(5 * time.Second):
		t.Fatalf("chat did not finish; body so far:\n%s", s.rec.Body())
	}
}

// next returns the next SSE payload (the JSON after "data: ") that satisfies
// pred.
func (s *chatStream) next(t *testing.T, timeout time.Duration, pred func(string) bool) string {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case raw := <-s.rec.chunks:
			line := strings.TrimSpace(raw)
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			payload := strings.TrimPrefix(line, "data: ")
			if pred(payload) {
				return payload
			}
		case <-deadline:
			t.Fatalf("timed out waiting for an SSE chunk; body so far:\n%s", s.rec.Body())
		}
	}
}

// drainUntilFinish collects payloads until the finish chunk and reports
// whether a data-approval chunk was seen.
func (s *chatStream) drainUntilFinish(t *testing.T) (chunks []string, sawApproval bool) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case raw := <-s.rec.chunks:
			line := strings.TrimSpace(raw)
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			payload := strings.TrimPrefix(line, "data: ")
			chunks = append(chunks, payload)
			if strings.Contains(payload, `"type":"data-approval"`) {
				sawApproval = true
			}
			if strings.Contains(payload, `"type":"finish"`) {
				s.wait(t)
				return chunks, sawApproval
			}
		case <-deadline:
			t.Fatalf("timed out waiting for finish; body so far:\n%s", s.rec.Body())
		}
	}
}

type approvalChunk struct {
	Type string `json:"type"`
	Data struct {
		RunID      string `json:"run_id"`
		ToolCallID string `json:"tool_call_id"`
		ToolName   string `json:"tool_name"`
		Args       struct {
			Command string `json:"command"`
		} `json:"args"`
		Reason          string `json:"reason"`
		ResourcePattern string `json:"resource_pattern"`
	} `json:"data"`
}

func parseApprovalChunk(t *testing.T, raw string) approvalChunk {
	t.Helper()
	var chunk approvalChunk
	if err := json.Unmarshal([]byte(raw), &chunk); err != nil {
		t.Fatalf("approval chunk %q: %v", raw, err)
	}
	return chunk
}

func postApproval(t *testing.T, env *chatTestEnv, runID, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/runs/"+runID+"/approvals", body))
	return rec
}

// toolCallLLMScripts returns fake LLM frames for a turn that calls
// run_command with the given id/command and then answers.
func runCommandTurn(id, command, finalText string) [][]string {
	args, _ := json.Marshal(map[string]string{"command": command})
	toolArgs, _ := json.Marshal(string(args))
	return [][]string{
		{
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"` + id + `","type":"function","function":{"name":"run_command","arguments":` + string(toolArgs) + `}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":5}}`,
		},
		{
			`{"choices":[{"delta":{"content":"` + finalText + `"}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":30,"completion_tokens":4}}`,
		},
	}
}

func approvalEnv(t *testing.T, llm *fakeLLM, rules []string, mutate func(*ChatDeps)) *chatTestEnv {
	t.Helper()
	ruleSet, err := policy.RulesFromSpecs(rules)
	if err != nil {
		t.Fatalf("RulesFromSpecs: %v", err)
	}
	registry := tools.NewRegistryWithOptions(tools.Options{ShellEnabled: true, SandboxMode: "off"})
	return newChatTestEnvWithDeps(t, registry, func(deps *ChatDeps) {
		deps.Policy = policy.Config{ShellEnabled: true}
		deps.Rules = ruleSet
		deps.Approvals = policy.NewApprovalManager(5 * time.Second)
		if mutate != nil {
			mutate(deps)
		}
	})
}

func TestChatApprovalApproveRememberAndReuse(t *testing.T) {
	scripts := append(runCommandTurn("call_a", "echo first", "Ran first."), runCommandTurn("call_b", "echo first", "Ran again.")...)
	scripts = append(scripts, runCommandTurn("call_c", "echo first; echo hacked", "Denied.")...)
	llm := newFakeLLM(t, scripts...)
	env := approvalEnv(t, llm, []string{"ask run_command:echo *"}, nil)
	sessionID, workspaceID := env.setupSession(t, llm.baseURL(), "code")
	ctx := context.Background()

	stream := startChat(t, env, sessionID, workspaceID, "Run echo first")
	raw := stream.next(t, 3*time.Second, func(p string) bool { return strings.Contains(p, `"type":"data-approval"`) })
	chunk := parseApprovalChunk(t, raw)
	if chunk.Type != "data-approval" || chunk.Data.RunID == "" || chunk.Data.ToolCallID != "call_a" ||
		chunk.Data.ToolName != "run_command" || chunk.Data.Args.Command != "echo first" {
		t.Fatalf("approval chunk = %s", raw)
	}
	if chunk.Data.Reason == "" || chunk.Data.ResourcePattern != "echo first" {
		t.Fatalf("approval chunk missing reason/pattern: %s", raw)
	}

	// The stream pauses on the approval channel: nothing else arrives until
	// the approval is answered.
	select {
	case extra := <-stream.rec.chunks:
		t.Fatalf("stream was not paused; got chunk %q", extra)
	case <-time.After(150 * time.Millisecond):
	}

	// While waiting, the tool_calls row is pending.
	tcs, err := env.q.ListToolCalls(ctx, chunk.Data.RunID)
	if err != nil || len(tcs) != 1 {
		t.Fatalf("pending tool calls = %+v, %v", tcs, err)
	}
	if tcs[0].Status != "running" || tcs[0].ApprovalStatus != "pending" || tcs[0].ToolName != "run_command" {
		t.Fatalf("pending tool call = %+v", tcs[0])
	}

	// Approve with remember → grant persisted before the stream resumes.
	rec := postApproval(t, env, chunk.Data.RunID, jsonBody(map[string]any{
		"tool_call_id": "call_a", "decision": "approve", "remember": true,
	}))
	if rec.Code != http.StatusOK {
		t.Fatalf("approve = %d (%s)", rec.Code, rec.Body.String())
	}
	approve := decodeBody[map[string]any](t, rec)
	if approve["decision"] != "approve" || approve["approval_status"] != "approved" ||
		approve["tool_call_id"] != "call_a" || approve["run_id"] != chunk.Data.RunID {
		t.Fatalf("approve response = %v", approve)
	}
	grantID, _ := approve["grant_id"].(string)
	if !strings.HasPrefix(grantID, "gr_") {
		t.Fatalf("grant_id = %v, want gr_...", approve["grant_id"])
	}

	// The stream resumes: the tool runs and the turn finishes.
	outputChunk := stream.next(t, 3*time.Second, func(p string) bool { return strings.Contains(p, `"type":"tool-output-available"`) })
	if !strings.Contains(outputChunk, "first") {
		t.Fatalf("tool output chunk = %s", outputChunk)
	}
	stream.next(t, 3*time.Second, func(p string) bool { return strings.Contains(p, `"type":"finish"`) })
	stream.wait(t)

	tcs, _ = env.q.ListToolCalls(ctx, chunk.Data.RunID)
	if len(tcs) != 1 || tcs[0].Status != "success" || tcs[0].ApprovalStatus != "approved" ||
		tcs[0].ExitCode == nil || *tcs[0].ExitCode != 0 {
		t.Fatalf("finished tool call = %+v", tcs)
	}

	// The grant is persisted and listed by GET /sessions/{id}/grants.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions/"+sessionID+"/grants", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("grants = %d (%s)", rec.Code, rec.Body.String())
	}
	grants := decodeBody[struct {
		Items []struct {
			ID              string `json:"id"`
			ToolName        string `json:"tool_name"`
			ResourcePattern string `json:"resource_pattern"`
			Effect          string `json:"effect"`
			CreatedAt       string `json:"created_at"`
		} `json:"items"`
		NextCursor *string `json:"next_cursor"`
		HasMore    bool    `json:"has_more"`
	}](t, rec)
	if len(grants.Items) != 1 || grants.Items[0].ID != grantID || grants.Items[0].ToolName != "run_command" ||
		grants.Items[0].ResourcePattern != "echo first" || grants.Items[0].Effect != "allow" ||
		grants.Items[0].CreatedAt == "" || grants.NextCursor != nil || grants.HasMore {
		t.Fatalf("grants = %+v", grants)
	}

	// Turn 2: the remembered grant auto-approves the exact same command — no
	// data-approval chunk is emitted.
	stream2 := startChat(t, env, sessionID, workspaceID, "Run echo first again")
	chunks, sawApproval := stream2.drainUntilFinish(t)
	if sawApproval {
		t.Fatalf("granted call still asked for approval:\n%s", strings.Join(chunks, "\n"))
	}
	joined := strings.Join(chunks, "\n")
	if !strings.Contains(joined, "first") || !strings.Contains(joined, `"type":"tool-output-available"`) {
		t.Fatalf("turn 2 stream missing the granted tool output:\n%s", joined)
	}
	runs, _, err := env.q.ListRuns(ctx, sessionID, db.ListParams{Limit: 10})
	if err != nil || len(runs) != 2 {
		t.Fatalf("runs = %+v, %v", runs, err)
	}
	var secondRunID string
	for _, run := range runs {
		if run.ID != chunk.Data.RunID {
			secondRunID = run.ID
		}
	}
	tcs2, err := env.q.ListToolCalls(ctx, secondRunID)
	if err != nil || len(tcs2) != 1 {
		t.Fatalf("turn 2 tool calls = %+v, %v", tcs2, err)
	}
	if tcs2[0].Status != "success" || tcs2[0].ApprovalStatus != "not_required" {
		t.Fatalf("turn 2 tool call = %+v, want success + not_required (granted)", tcs2[0])
	}

	// Turn 3: a chained command that merely starts with the remembered one is
	// NOT covered by the exact-match grant (MV-008) — it must prompt again.
	stream3 := startChat(t, env, sessionID, workspaceID, "Run chained")
	raw3 := stream3.next(t, 3*time.Second, func(p string) bool { return strings.Contains(p, `"type":"data-approval"`) })
	chained := parseApprovalChunk(t, raw3)
	if chained.Data.ToolName != "run_command" || chained.Data.Args.Command != "echo first; echo hacked" {
		t.Fatalf("chained command was not gated by the approval prompt: %s", raw3)
	}
	rec = postApproval(t, env, chained.Data.RunID, jsonBody(map[string]any{
		"tool_call_id": chained.Data.ToolCallID, "decision": "deny",
	}))
	if rec.Code != http.StatusOK {
		t.Fatalf("deny chained = %d (%s)", rec.Code, rec.Body.String())
	}
	stream3.drainUntilFinish(t)

	// DELETE the grant: the list empties and a second delete is 404.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodDelete, "/api/v1/sessions/"+sessionID+"/grants/"+grantID, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("delete grant = %d (%s)", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodDelete, "/api/v1/sessions/"+sessionID+"/grants/"+grantID, ""))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("delete missing grant = %d, want 404", rec.Code)
	}
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions/"+sessionID+"/grants", ""))
	empty := decodeBody[struct {
		Items []any `json:"items"`
	}](t, rec)
	if len(empty.Items) != 0 {
		t.Fatalf("grants after delete = %+v", empty.Items)
	}
}

func TestChatApprovalDeny(t *testing.T) {
	llm := newFakeLLM(t, runCommandTurn("call_deny", "echo denied", "Okay.")...)
	env := approvalEnv(t, llm, []string{"ask run_command:echo *"}, nil)
	sessionID, workspaceID := env.setupSession(t, llm.baseURL(), "code")
	ctx := context.Background()

	stream := startChat(t, env, sessionID, workspaceID, "Run echo denied")
	raw := stream.next(t, 3*time.Second, func(p string) bool { return strings.Contains(p, `"type":"data-approval"`) })
	chunk := parseApprovalChunk(t, raw)

	// remember:true on a deny must NOT create a grant.
	rec := postApproval(t, env, chunk.Data.RunID, jsonBody(map[string]any{
		"tool_call_id": "call_deny", "decision": "deny", "remember": true,
	}))
	if rec.Code != http.StatusOK {
		t.Fatalf("deny = %d (%s)", rec.Code, rec.Body.String())
	}
	deny := decodeBody[map[string]any](t, rec)
	if deny["decision"] != "deny" || deny["approval_status"] != "denied" {
		t.Fatalf("deny response = %v", deny)
	}
	if _, hasGrant := deny["grant_id"]; hasGrant {
		t.Fatalf("deny response must not carry a grant_id: %v", deny)
	}

	chunks, _ := stream.drainUntilFinish(t)
	joined := strings.Join(chunks, "\n")
	if !strings.Contains(joined, `"blocked":"approval_required"`) || !strings.Contains(joined, "Approval denied by the user") {
		t.Fatalf("denied stream missing blocked tool result:\n%s", joined)
	}

	tcs, err := env.q.ListToolCalls(ctx, chunk.Data.RunID)
	if err != nil || len(tcs) != 1 {
		t.Fatalf("tool calls = %+v, %v", tcs, err)
	}
	if tcs[0].Status != "blocked" || tcs[0].ApprovalStatus != "denied" ||
		tcs[0].OutputPreview == nil || !strings.Contains(*tcs[0].OutputPreview, "Approval denied") {
		t.Fatalf("denied tool call = %+v", tcs[0])
	}
	rows, _ := env.q.ListApprovalGrants(ctx, sessionID)
	if len(rows) != 0 {
		t.Fatalf("deny created grants: %+v", rows)
	}

	// Replaying the decision → 409; an unknown tool call → 404.
	if rec = postApproval(t, env, chunk.Data.RunID, jsonBody(map[string]any{"tool_call_id": "call_deny", "decision": "approve"})); rec.Code != http.StatusConflict {
		t.Fatalf("replay = %d, want 409 (%s)", rec.Code, rec.Body.String())
	}
	if rec = postApproval(t, env, chunk.Data.RunID, jsonBody(map[string]any{"tool_call_id": "call_unknown", "decision": "approve"})); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown tool call = %d, want 404 (%s)", rec.Code, rec.Body.String())
	}
	if rec = postApproval(t, env, "run_unknown", jsonBody(map[string]any{"tool_call_id": "call_deny", "decision": "approve"})); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown run = %d, want 404 (%s)", rec.Code, rec.Body.String())
	}
	// Validation: bad decision, missing tool_call_id, malformed JSON.
	for _, body := range []string{
		`{"tool_call_id":"call_deny","decision":"maybe"}`,
		`{"decision":"approve"}`,
		`{`,
	} {
		if rec = postApproval(t, env, chunk.Data.RunID, body); rec.Code != http.StatusBadRequest {
			t.Fatalf("body %q = %d, want 400 (%s)", body, rec.Code, rec.Body.String())
		}
	}
	// 401 without the bearer token.
	unauth := httptest.NewRecorder()
	env.router.ServeHTTP(unauth, loopbackRequest(http.MethodPost, "/api/v1/runs/"+chunk.Data.RunID+"/approvals"))
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated approval = %d, want 401", unauth.Code)
	}
}

func TestChatApprovalTimeoutDenies(t *testing.T) {
	llm := newFakeLLM(t, runCommandTurn("call_t", "echo slow", "Never.")...)
	env := approvalEnv(t, llm, []string{"ask run_command:echo *"}, func(deps *ChatDeps) {
		deps.Approvals = policy.NewApprovalManager(80 * time.Millisecond)
	})
	sessionID, workspaceID := env.setupSession(t, llm.baseURL(), "code")
	ctx := context.Background()

	stream := startChat(t, env, sessionID, workspaceID, "Run echo slow")
	raw := stream.next(t, 3*time.Second, func(p string) bool { return strings.Contains(p, `"type":"data-approval"`) })
	chunk := parseApprovalChunk(t, raw)

	// No answer: the timeout denies and the stream continues.
	chunks, _ := stream.drainUntilFinish(t)
	joined := strings.Join(chunks, "\n")
	if !strings.Contains(joined, `"blocked":"approval_required"`) {
		t.Fatalf("timed-out stream missing blocked result:\n%s", joined)
	}
	tcs, _ := env.q.ListToolCalls(ctx, chunk.Data.RunID)
	if len(tcs) != 1 || tcs[0].Status != "blocked" || tcs[0].ApprovalStatus != "denied" {
		t.Fatalf("timed-out tool call = %+v", tcs)
	}
	// A late answer is a conflict (the stream is no longer waiting).
	if rec := postApproval(t, env, chunk.Data.RunID, jsonBody(map[string]any{"tool_call_id": "call_t", "decision": "approve"})); rec.Code != http.StatusConflict {
		t.Fatalf("late approval = %d, want 409 (%s)", rec.Code, rec.Body.String())
	}
}

func TestChatPolicyDenyReadOnly(t *testing.T) {
	args, _ := json.Marshal(map[string]string{"path": "blocked.txt", "content": "nope"})
	toolArgs, _ := json.Marshal(string(args))
	llm := newFakeLLM(t,
		[]string{
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_w","type":"function","function":{"name":"write_file","arguments":` + string(toolArgs) + `}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":5}}`,
		},
		[]string{
			`{"choices":[{"delta":{"content":"Understood."}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":30,"completion_tokens":4}}`,
		},
	)
	env := newChatTestEnvWithDeps(t, tools.NewRegistry(), nil)
	sessionID, workspaceID := env.setupSession(t, llm.baseURL(), "code")

	// Switch the session to read_only.
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPatch, "/api/v1/sessions/"+sessionID, jsonBody(map[string]any{"permission_mode": "read_only"})))
	if rec.Code != http.StatusOK {
		t.Fatalf("patch session = %d (%s)", rec.Code, rec.Body.String())
	}

	stream := startChat(t, env, sessionID, workspaceID, "Write a file")
	chunks, sawApproval := stream.drainUntilFinish(t)
	if sawApproval {
		t.Fatal("read_only must deny, not ask for approval")
	}
	joined := strings.Join(chunks, "\n")
	if !strings.Contains(joined, `"blocked":"read_only"`) || !strings.Contains(joined, "not available in read-only mode") {
		t.Fatalf("read_only stream missing blocked result:\n%s", joined)
	}
	// The file was never written.
	ws, _ := env.q.GetWorkspace(context.Background(), workspaceID)
	if _, err := os.Stat(filepath.Join(ws.LocalPath, "blocked.txt")); !os.IsNotExist(err) {
		t.Fatal("read_only still wrote the file")
	}
	runs, _, _ := env.q.ListRuns(context.Background(), sessionID, db.ListParams{Limit: 5})
	if len(runs) != 1 {
		t.Fatalf("runs = %+v", runs)
	}
	tcs, _ := env.q.ListToolCalls(context.Background(), runs[0].ID)
	if len(tcs) != 1 || tcs[0].Status != "blocked" || tcs[0].ApprovalStatus != "not_required" {
		t.Fatalf("read_only tool call = %+v", tcs)
	}
}

func TestChatShellDisabledPolicyOutranksRule(t *testing.T) {
	llm := newFakeLLM(t, runCommandTurn("call_sh", "echo should-not-run", "Done.")...)
	env := approvalEnv(t, llm, []string{"ask run_command:*"}, func(deps *ChatDeps) {
		// Deployment toggle off: run_command is denied before the ruleset.
		deps.Policy = policy.Config{ShellEnabled: false}
	})
	sessionID, workspaceID := env.setupSession(t, llm.baseURL(), "code")

	stream := startChat(t, env, sessionID, workspaceID, "Run echo")
	chunks, sawApproval := stream.drainUntilFinish(t)
	if sawApproval {
		t.Fatal("shell-disabled run_command must not ask for approval")
	}
	joined := strings.Join(chunks, "\n")
	if !strings.Contains(joined, `"blocked":"sandbox_violation"`) || !strings.Contains(joined, "Command execution is disabled") {
		t.Fatalf("shell-disabled stream:\n%s", joined)
	}
	for _, payload := range chunks {
		if strings.Contains(payload, `"type":"tool-output-available"`) && strings.Contains(payload, "should-not-run") {
			t.Fatalf("command output leaked despite disabled shell: %s", payload)
		}
	}
	runs, _, _ := env.q.ListRuns(context.Background(), sessionID, db.ListParams{Limit: 5})
	tcs, _ := env.q.ListToolCalls(context.Background(), runs[0].ID)
	if len(tcs) != 1 || tcs[0].Status != "blocked" || tcs[0].ApprovalStatus != "not_required" {
		t.Fatalf("shell-disabled tool call = %+v", tcs)
	}
}

func TestPolicyCall(t *testing.T) {
	ws := "/tmp/mv-ws"
	cases := []struct {
		tool     string
		args     string
		resource string
		path     string
	}{
		{"read_file", `{"path":"src/a.ts"}`, "src/a.ts", "/tmp/mv-ws/src/a.ts"},
		{"write_file", `{"path":"/etc/x","content":"x"}`, "/etc/x", "/etc/x"},
		{"list_files", `{}`, ".", "/tmp/mv-ws"},
		{"search_code", `{"query":"x","path":"sub"}`, "sub", "/tmp/mv-ws/sub"},
		{"run_command", `{"command":"git status"}`, "git status", ws},
		{"run_command", `{"command":"ls","cwd":"sub"}`, "ls", "/tmp/mv-ws/sub"},
		{"web_fetch", `{"url":" https://example.com/ "}`, "https://example.com/", ""},
		{"git_diff", `{}`, "", ""},
		{"unknown_tool", `{"path":"x"}`, "", ""},
		{"read_file", `not json`, "", ""},
	}
	for _, tc := range cases {
		resource, path := policyCall(tc.tool, tc.args, ws)
		if resource != tc.resource || path != tc.path {
			t.Errorf("policyCall(%q, %q) = (%q, %q), want (%q, %q)", tc.tool, tc.args, resource, path, tc.resource, tc.path)
		}
	}
}
