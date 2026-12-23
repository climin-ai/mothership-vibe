package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

// recordedRequest is the subset of a chat-completions request the tests assert on.
type recordedRequest struct {
	Model    string     `json:"model"`
	Stream   bool       `json:"stream"`
	Messages []Message  `json:"messages"`
	Tools    []ToolSpec `json:"tools"`
}

// scriptedServer serves one scripted SSE response per request, recording the
// decoded requests.
type scriptedServer struct {
	mu       sync.Mutex
	scripts  [][]string // each entry: SSE data frames (without the data: prefix)
	requests []recordedRequest
	srv      *httptest.Server
}

func newScriptedServer(t *testing.T, scripts ...[]string) *scriptedServer {
	t.Helper()
	ss := &scriptedServer{scripts: scripts}
	ss.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req recordedRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		ss.mu.Lock()
		idx := len(ss.requests)
		ss.requests = append(ss.requests, req)
		var frames []string
		if idx < len(ss.scripts) {
			frames = ss.scripts[idx]
		} else if len(ss.scripts) > 0 {
			frames = ss.scripts[len(ss.scripts)-1]
		}
		ss.mu.Unlock()
		writeSSE(w, frames...)
	}))
	t.Cleanup(ss.srv.Close)
	return ss
}

func (s *scriptedServer) baseURL() string { return s.srv.URL + "/v1" }

func (s *scriptedServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.requests)
}

func (s *scriptedServer) request(i int) recordedRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests[i]
}

func workspaceWithFile(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("hello world\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	return root
}

func TestToolCallRoundTrip(t *testing.T) {
	root := workspaceWithFile(t)
	srv := newScriptedServer(t,
		// Step 1: tool call whose arguments arrive in two deltas.
		[]string{
			`{"choices":[{"delta":{"content":"Let me read that."}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"a.txt\"}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":50,"completion_tokens":10}}`,
		},
		// Step 2: final answer after the tool result.
		[]string{
			`{"choices":[{"delta":{"content":"All done."}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":80,"completion_tokens":5}}`,
		},
	)

	orch := NewOrchestrator(testClient(), tools.NewRegistry())
	var events []Event
	res, err := orch.Run(context.Background(), RunRequest{
		ProviderBaseURL: srv.baseURL(), APIKey: "k", Model: "climin/code-fast",
		SystemPrompt: "SYSTEM PROMPT", WorkspaceRoot: root,
		Messages: []Message{{Role: "user", Content: "Read a.txt"}},
		Tools:    DefaultToolSpecs([]string{"list_files", "read_file", "search_code"}),
		OnEvent:  func(ev Event) { events = append(events, ev) },
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Steps != 2 || res.FinishReason != "stop" {
		t.Fatalf("result steps=%d finish=%q", res.Steps, res.FinishReason)
	}
	if res.Usage.InputTokens != 130 || res.Usage.OutputTokens != 15 {
		t.Fatalf("usage = %+v", res.Usage)
	}

	// NewMessages: assistant(tool_calls) -> tool(result) -> assistant(final).
	if len(res.NewMessages) != 3 {
		t.Fatalf("new messages = %d: %+v", len(res.NewMessages), res.NewMessages)
	}
	assistant1, toolMsg, assistant2 := res.NewMessages[0], res.NewMessages[1], res.NewMessages[2]
	if assistant1.Role != "assistant" || len(assistant1.ToolCalls) != 1 || assistant1.ToolCalls[0].Function.Name != "read_file" || assistant1.ToolCalls[0].Function.Arguments != `{"path":"a.txt"}` {
		t.Fatalf("assistant1 = %+v", assistant1)
	}
	if toolMsg.Role != "tool" || toolMsg.ToolCallID != "call_1" || !strings.Contains(toolMsg.Content, "hello world") {
		t.Fatalf("tool message = %+v", toolMsg)
	}
	if assistant2.Role != "assistant" || assistant2.Content != "All done." {
		t.Fatalf("assistant2 = %+v", assistant2)
	}

	// Events: step, text, tool_call_start, tool_result, step, text.
	var sawText, sawStart, sawResult bool
	for _, ev := range events {
		switch ev.Type {
		case "text":
			sawText = true
		case "tool_call_start":
			sawStart = ev.ToolName == "read_file" && ev.ToolCallID == "call_1"
		case "tool_result":
			sawResult = ev.ToolName == "read_file" && ev.OK != nil && *ev.OK && strings.Contains(ev.Output, "hello world")
		}
	}
	if !sawText || !sawStart || !sawResult {
		t.Fatalf("events missing: text=%v start=%v result=%v", sawText, sawStart, sawResult)
	}

	// Two provider requests; the second carries system + user + assistant + tool.
	if srv.count() != 2 {
		t.Fatalf("provider requests = %d, want 2", srv.count())
	}
	second := srv.request(1)
	if second.Model != "climin/code-fast" || !second.Stream || len(second.Tools) != 3 {
		t.Fatalf("second request = %+v", second)
	}
	if len(second.Messages) != 4 {
		t.Fatalf("second request messages = %d: %+v", len(second.Messages), second.Messages)
	}
	if second.Messages[0].Role != "system" || second.Messages[0].Content != "SYSTEM PROMPT" {
		t.Fatalf("first message = %+v", second.Messages[0])
	}
	if second.Messages[3].Role != "tool" || second.Messages[3].ToolCallID != "call_1" || !strings.Contains(second.Messages[3].Content, "hello world") {
		t.Fatalf("tool message in request = %+v", second.Messages[3])
	}
}

func TestMaxStepsStops(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "a.txt"), []byte("x\n"), 0o644)
	loop := []string{
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_l","type":"function","function":{"name":"list_files","arguments":"{}"}}]}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
	}
	srv := newScriptedServer(t, loop)
	orch := NewOrchestrator(testClient(), tools.NewRegistry())
	res, err := orch.Run(context.Background(), RunRequest{
		ProviderBaseURL: srv.baseURL(), Model: "m", WorkspaceRoot: root,
		Messages: []Message{{Role: "user", Content: "loop"}}, MaxSteps: 2,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Steps != 2 || res.FinishReason != "max_steps" {
		t.Fatalf("result = steps:%d finish:%q", res.Steps, res.FinishReason)
	}
	if srv.count() != 2 {
		t.Fatalf("provider requests = %d, want 2", srv.count())
	}
}

func TestUnknownToolAndBlockedToolAreReportedToModel(t *testing.T) {
	root := workspaceWithFile(t)
	_ = os.WriteFile(filepath.Join(root, ".env"), []byte("SECRET=1\n"), 0o644)
	srv := newScriptedServer(t,
		[]string{
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_x","type":"function","function":{"name":"bogus_tool","arguments":"{}"}},{"index":1,"id":"call_env","type":"function","function":{"name":"read_file","arguments":"{\"path\":\".env\"}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		},
		[]string{`{"choices":[{"delta":{"content":"Understood."},"finish_reason":"stop"}]}`},
	)
	orch := NewOrchestrator(testClient(), tools.NewRegistry())
	var blocked string
	res, err := orch.Run(context.Background(), RunRequest{
		ProviderBaseURL: srv.baseURL(), Model: "m", WorkspaceRoot: root,
		Messages: []Message{{Role: "user", Content: "x"}},
		OnEvent: func(ev Event) {
			if ev.Type == "tool_result" && ev.Blocked != "" {
				blocked = ev.Blocked
			}
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.FinishReason != "stop" || res.Steps != 2 {
		t.Fatalf("result = %+v", res)
	}
	if blocked != "protected_path" {
		t.Fatalf("blocked event = %q, want protected_path", blocked)
	}
	// Tool messages fed back to the model.
	var toolMsgs []Message
	for _, m := range res.NewMessages {
		if m.Role == "tool" {
			toolMsgs = append(toolMsgs, m)
		}
	}
	if len(toolMsgs) != 2 {
		t.Fatalf("tool messages = %+v", toolMsgs)
	}
	if !strings.Contains(toolMsgs[0].Content, "unknown tool") {
		t.Fatalf("unknown tool message = %q", toolMsgs[0].Content)
	}
	if !strings.HasPrefix(toolMsgs[1].Content, "blocked (protected_path)") {
		t.Fatalf("blocked tool message = %q", toolMsgs[1].Content)
	}
	if strings.Contains(toolMsgs[1].Content, "SECRET=1") {
		t.Fatal("blocked read leaked protected file content")
	}
}

func TestProviderFailureReturnsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
	c := testClient()
	c.MaxRetries = 0
	orch := NewOrchestrator(c, tools.NewRegistry())
	_, err := orch.Run(context.Background(), RunRequest{
		ProviderBaseURL: srv.URL + "/v1", Model: "m", WorkspaceRoot: t.TempDir(),
		Messages: []Message{{Role: "user", Content: "x"}},
	})
	if err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Fatalf("err = %v, want HTTP 500", err)
	}
}

func TestOrchestratorCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	orch := NewOrchestrator(testClient(), tools.NewRegistry())
	_, err := orch.Run(ctx, RunRequest{
		ProviderBaseURL: "http://127.0.0.1:1/v1", Model: "m", WorkspaceRoot: t.TempDir(),
		Messages: []Message{{Role: "user", Content: "x"}},
	})
	if err == nil {
		t.Fatal("expected context error")
	}
	_ = fmt.Sprintf
}

// staticTool is a minimal Tool for registry-override tests.
type staticTool struct {
	name   string
	result tools.ToolResult
}

func (t staticTool) Name() string { return t.name }
func (t staticTool) Execute(context.Context, string, json.RawMessage) tools.ToolResult {
	return t.result
}

func TestOnUsageStopsTheLoop(t *testing.T) {
	root := workspaceWithFile(t)
	srv := newScriptedServer(t,
		[]string{
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.txt\"}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":50,"completion_tokens":10}}`,
		},
		[]string{`{"choices":[{"delta":{"content":"never reached"}}]}`, `{"choices":[{"delta":{},"finish_reason":"stop"}]}`},
	)
	stop := errors.New("ceiling reached")
	var seen []Usage
	orch := NewOrchestrator(testClient(), tools.NewRegistry())
	res, err := orch.Run(context.Background(), RunRequest{
		ProviderBaseURL: srv.baseURL(), APIKey: "k", Model: "m", WorkspaceRoot: root,
		Messages: []Message{{Role: "user", Content: "go"}},
		Tools:    DefaultToolSpecs([]string{"read_file"}),
		OnUsage: func(u Usage) error {
			seen = append(seen, u)
			return stop
		},
	})
	if !errors.Is(err, stop) {
		t.Fatalf("Run err = %v, want the OnUsage error", err)
	}
	if srv.count() != 1 {
		t.Fatalf("provider requests = %d, want 1 (the loop must stop right after the usage callback)", srv.count())
	}
	if len(seen) != 1 || seen[0].InputTokens != 50 || seen[0].OutputTokens != 10 {
		t.Fatalf("usage callbacks = %+v", seen)
	}
	if res.Steps != 1 {
		t.Fatalf("steps = %d, want 1", res.Steps)
	}
}

func TestPerRequestRegistryOverridesTools(t *testing.T) {
	root := workspaceWithFile(t)
	srv := newScriptedServer(t,
		[]string{
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"custom_tool","arguments":"{}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":2}}`,
		},
		[]string{`{"choices":[{"delta":{"content":"ok"}}]}`, `{"choices":[{"delta":{},"finish_reason":"stop"}]}`},
	)
	custom := tools.NewRegistry()
	custom.Register(staticTool{name: "custom_tool", result: tools.ToolResult{OK: true, Output: "custom output"}})
	// The orchestrator's own registry does not know custom_tool; the request's
	// registry must be used for execution instead.
	orch := NewOrchestrator(testClient(), tools.NewRegistry())
	var output string
	_, err := orch.Run(context.Background(), RunRequest{
		ProviderBaseURL: srv.baseURL(), APIKey: "k", Model: "m", WorkspaceRoot: root,
		Messages: []Message{{Role: "user", Content: "go"}},
		Tools:    DefaultToolSpecs([]string{"custom_tool"}),
		Registry: custom,
		OnEvent: func(ev Event) {
			if ev.Type == "tool_result" {
				output = ev.Output
			}
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if output != "custom output" {
		t.Fatalf("tool output = %q, want custom output", output)
	}
}

func TestTokenBudgetWarningAndHardStop(t *testing.T) {
	root := workspaceWithFile(t)
	// A 90 / 100 run completes normally but emits the 80% warning.
	srv := newScriptedServer(t, []string{
		`{"choices":[{"delta":{"content":"Almost there."}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":60,"completion_tokens":30}}`,
	})
	orch := NewOrchestrator(testClient(), tools.NewRegistry())
	var events []Event
	res, err := orch.Run(context.Background(), RunRequest{
		ProviderBaseURL: srv.baseURL(), Model: "m", WorkspaceRoot: root,
		Messages:    []Message{{Role: "user", Content: "hello"}},
		TokenBudget: 100,
		OnEvent:     func(ev Event) { events = append(events, ev) },
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.FinishReason != "stop" {
		t.Fatalf("finish = %q, want stop", res.FinishReason)
	}
	var budgetEvents []BudgetEvent
	for _, ev := range events {
		if ev.Type == "budget" && ev.Budget != nil {
			budgetEvents = append(budgetEvents, *ev.Budget)
		}
	}
	if len(budgetEvents) != 1 || budgetEvents[0].Event != "warning" || budgetEvents[0].TokensUsed != 90 ||
		budgetEvents[0].TokenBudget != 100 || budgetEvents[0].CostUSD != nil || budgetEvents[0].Message == "" {
		t.Fatalf("budget events = %+v", budgetEvents)
	}

	// Cross 100%: hard stop before any tool call from that model response.
	stopSrv := newScriptedServer(t, []string{
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_budget","type":"function","function":{"name":"list_files","arguments":"{}"}}]}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":80,"completion_tokens":40}}`,
	})
	var stopEvents []Event
	stopOrch := NewOrchestrator(testClient(), tools.NewRegistry())
	stopRes, err := stopOrch.Run(context.Background(), RunRequest{
		ProviderBaseURL: stopSrv.baseURL(), Model: "m", WorkspaceRoot: root,
		Messages: []Message{{Role: "user", Content: "go"}}, TokenBudget: 100, BudgetUsed: 0,
		OnEvent: func(ev Event) { stopEvents = append(stopEvents, ev) },
	})
	if err != nil {
		t.Fatalf("Run stop: %v", err)
	}
	if stopRes.FinishReason != FinishReasonBudgetExceeded || stopRes.Steps != 1 {
		t.Fatalf("stop result = steps:%d finish:%q", stopRes.Steps, stopRes.FinishReason)
	}
	var kinds []string
	sawToolResult := false
	for _, ev := range stopEvents {
		if ev.Type == "budget" && ev.Budget != nil {
			kinds = append(kinds, ev.Budget.Event)
		}
		if ev.Type == "tool_result" {
			sawToolResult = true
		}
	}
	if strings.Join(kinds, ",") != "warning,stopped" {
		t.Fatalf("budget events = %v, want warning,stopped", kinds)
	}
	if sawToolResult {
		t.Fatal("a tool ran after the budget was exceeded")
	}
	if stopSrv.count() != 1 {
		t.Fatalf("provider requests = %d, want 1", stopSrv.count())
	}

	// Already over budget before the run: stop without calling the provider.
	preSrv := newScriptedServer(t, []string{`{"choices":[{"delta":{"content":"never"}}]}`})
	preOrch := NewOrchestrator(testClient(), tools.NewRegistry())
	var preStopped bool
	preRes, err := preOrch.Run(context.Background(), RunRequest{
		ProviderBaseURL: preSrv.baseURL(), Model: "m", WorkspaceRoot: root,
		Messages: []Message{{Role: "user", Content: "hi"}}, TokenBudget: 100, BudgetUsed: 100,
		OnEvent: func(ev Event) {
			if ev.Type == "budget" && ev.Budget != nil && ev.Budget.Event == "stopped" {
				preStopped = true
			}
		},
	})
	if err != nil || preRes.FinishReason != FinishReasonBudgetExceeded || !preStopped || preSrv.count() != 0 {
		t.Fatalf("preflight budget = res:%+v err:%v stopped:%v requests:%d", preRes, err, preStopped, preSrv.count())
	}
}

func TestApprovalStopRunEndsTurnImmediately(t *testing.T) {
	root := workspaceWithFile(t)
	srv := newScriptedServer(t,
		[]string{
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_stop","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"missing.txt\"}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		},
		[]string{`{"choices":[{"delta":{"content":"should not run"}}]}`},
	)
	orch := NewOrchestrator(testClient(), tools.NewRegistry())
	var blocked string
	res, err := orch.Run(context.Background(), RunRequest{
		ProviderBaseURL: srv.baseURL(), Model: "m", WorkspaceRoot: root,
		Messages: []Message{{Role: "user", Content: "x"}},
		OnApproval: func(context.Context, ApprovalRequest) ApprovalResult {
			return ApprovalResult{Approved: false, ApprovalStatus: "denied", Blocked: "doom_loop", Reason: "Stopped by the user.", StopRun: true}
		},
		OnEvent: func(ev Event) {
			if ev.Type == "tool_result" && ev.Blocked == "doom_loop" {
				blocked = ev.Blocked
			}
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.FinishReason != FinishReasonStopped || srv.count() != 1 || blocked != "doom_loop" {
		t.Fatalf("result = finish:%q requests:%d blocked:%q", res.FinishReason, srv.count(), blocked)
	}
}
