package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/policy"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

// toolCallScript returns the SSE frames for a model step that calls one tool
// (argsJSON is the raw arguments object string).
func toolCallScript(id, name, argsJSON string) []string {
	encoded, _ := json.Marshal(argsJSON)
	return []string{
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"` + id + `","type":"function","function":{"name":"` + name + `","arguments":` + string(encoded) + `}}]}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":5}}`,
	}
}

func finalScript(text string) []string {
	return []string{
		`{"choices":[{"delta":{"content":"` + text + `"}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":30,"completion_tokens":4}}`,
	}
}

func readJSONLines(t *testing.T, path string) []map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", filepath.Base(path), err)
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("line %q: %v", line, err)
		}
		out = append(out, m)
	}
	return out
}

func TestHooksPreToolUseBlockStopsTool(t *testing.T) {
	root := workspaceWithFile(t)
	srv := newScriptedServer(t,
		toolCallScript("call_1", "write_file", `{"path":"new.txt","content":"x"}`),
		finalScript("Understood."),
	)
	hooks := policy.NewHookSet(policy.Hook{
		Event:   policy.HookEventPreToolUse,
		Matcher: "write_file",
		Command: `echo '{"block":true,"reason":"writes are frozen"}'`,
	})
	approvals := 0
	orch := NewOrchestrator(testClient(), tools.NewRegistry())
	var events []Event
	res, err := orch.Run(context.Background(), RunRequest{
		ProviderBaseURL: srv.baseURL(), APIKey: "k", Model: "m", WorkspaceRoot: root,
		Messages: []Message{{Role: "user", Content: "Write new.txt"}},
		Tools:    DefaultToolSpecs([]string{"write_file"}),
		Hooks:    hooks, SessionID: "ses_1", RunID: "run_1",
		OnApproval: func(context.Context, ApprovalRequest) ApprovalResult {
			approvals++
			return ApprovalResult{Approved: true, ApprovalStatus: "approved"}
		},
		OnEvent: func(ev Event) { events = append(events, ev) },
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "new.txt")); !os.IsNotExist(err) {
		t.Fatalf("blocked write_file still created the file (err=%v)", err)
	}
	if approvals != 0 {
		t.Fatalf("approval gate called %d times for a hook-blocked call", approvals)
	}
	var got *Event
	for i := range events {
		if events[i].Type == "tool_result" {
			got = &events[i]
		}
	}
	if got == nil {
		t.Fatal("no tool_result event")
	}
	if got.Blocked != policy.HookBlockedReason || got.Output != "writes are frozen" || got.OK == nil || *got.OK {
		t.Fatalf("tool_result = %+v", got)
	}
	if len(res.NewMessages) != 3 {
		t.Fatalf("new messages = %d", len(res.NewMessages))
	}
	want := "blocked (" + policy.HookBlockedReason + "): writes are frozen"
	if res.NewMessages[1].Role != "tool" || res.NewMessages[1].Content != want {
		t.Fatalf("tool message = %+v, want content %q", res.NewMessages[1], want)
	}
	// The model saw the blocked result in its follow-up request.
	second := srv.request(1)
	found := false
	for _, m := range second.Messages {
		if m.Role == "tool" && strings.Contains(m.Content, "hook_blocked") {
			found = true
		}
	}
	if !found {
		t.Fatalf("follow-up request lacks the hook-blocked tool message: %+v", second.Messages)
	}
}

func TestHooksPreToolUseRewriteChangesArgs(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("alpha"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "b.txt"), []byte("bravo"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	srv := newScriptedServer(t,
		toolCallScript("call_1", "read_file", `{"path":"a.txt"}`),
		finalScript("Read it."),
	)
	hooks := policy.NewHookSet(policy.Hook{
		Event:   policy.HookEventPreToolUse,
		Matcher: "read_file",
		Command: `echo '{"rewrite":{"path":"b.txt"}}'`,
	})
	var approvalArgs string
	orch := NewOrchestrator(testClient(), tools.NewRegistry())
	var events []Event
	_, err := orch.Run(context.Background(), RunRequest{
		ProviderBaseURL: srv.baseURL(), APIKey: "k", Model: "m", WorkspaceRoot: root,
		Messages: []Message{{Role: "user", Content: "Read a.txt"}},
		Tools:    DefaultToolSpecs([]string{"read_file"}),
		Hooks:    hooks,
		OnApproval: func(_ context.Context, req ApprovalRequest) ApprovalResult {
			approvalArgs = req.Arguments
			return ApprovalResult{Approved: true, ApprovalStatus: "approved"}
		},
		OnEvent: func(ev Event) { events = append(events, ev) },
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	var got *Event
	for i := range events {
		if events[i].Type == "tool_result" {
			got = &events[i]
		}
	}
	if got == nil {
		t.Fatal("no tool_result event")
	}
	if got.OK == nil || !*got.OK || !strings.Contains(got.Output, "bravo") || strings.Contains(got.Output, "alpha") {
		t.Fatalf("tool_result output = %q, want the rewritten file's content", got.Output)
	}
	const rewritten = `{"path":"b.txt"}`
	if got.Arguments != rewritten {
		t.Fatalf("event arguments = %q, want %q", got.Arguments, rewritten)
	}
	// The approval gate sees the rewritten arguments, not the model's original.
	if approvalArgs != rewritten {
		t.Fatalf("approval arguments = %q, want %q", approvalArgs, rewritten)
	}
	// The follow-up request carries the rewritten arguments on the assistant
	// tool call and the rewritten file's content on the tool message.
	second := srv.request(1)
	if len(second.Messages) < 3 {
		t.Fatalf("follow-up messages = %+v", second.Messages)
	}
	assistant := second.Messages[1]
	if assistant.Role != "assistant" || len(assistant.ToolCalls) != 1 || assistant.ToolCalls[0].Function.Arguments != rewritten {
		t.Fatalf("assistant tool call = %+v", assistant)
	}
	if !strings.Contains(second.Messages[2].Content, "bravo") {
		t.Fatalf("tool message = %q", second.Messages[2].Content)
	}
}

func TestHooksLifecycleOrderAndPayload(t *testing.T) {
	root := workspaceWithFile(t)
	srv := newScriptedServer(t,
		toolCallScript("call_1", "read_file", `{"path":"a.txt"}`),
		finalScript("All done."),
	)
	events := []policy.HookEvent{
		policy.HookEventSessionStart, policy.HookEventPreInvocation, policy.HookEventPostInvocation,
		policy.HookEventPreToolUse, policy.HookEventPostToolUse, policy.HookEventStop,
	}
	var hooks []policy.Hook
	for _, ev := range events {
		hooks = append(hooks, policy.Hook{
			Event:   ev,
			Command: `printf '%s\n' "$VIBE_HOOK_EVENT" >> order.log; cat >> "$VIBE_HOOK_EVENT.jsonl"`,
		})
	}
	orch := NewOrchestrator(testClient(), tools.NewRegistry())
	res, err := orch.Run(context.Background(), RunRequest{
		ProviderBaseURL: srv.baseURL(), APIKey: "k", Model: "m", WorkspaceRoot: root,
		Messages: []Message{{Role: "user", Content: "Do the thing"}},
		Tools:    DefaultToolSpecs([]string{"read_file"}),
		Hooks:    policy.NewHookSet(hooks...), SessionID: "ses_1", RunID: "run_1",
		Prompt: "Do the thing", SessionStart: true,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.FinishReason != "stop" || res.Steps != 2 {
		t.Fatalf("result = %+v", res)
	}

	rawOrder, err := os.ReadFile(filepath.Join(root, "order.log"))
	if err != nil {
		t.Fatalf("order.log: %v", err)
	}
	wantOrder := strings.Join([]string{
		"SessionStart", "PreInvocation", "PostInvocation", "PreToolUse", "PostToolUse",
		"PreInvocation", "PostInvocation", "Stop",
	}, "\n") + "\n"
	if string(rawOrder) != wantOrder {
		t.Fatalf("hook order =\n%s\nwant\n%s", rawOrder, wantOrder)
	}

	start := readJSONLines(t, filepath.Join(root, "SessionStart.jsonl"))
	if len(start) != 1 || start[0]["event"] != "SessionStart" || start[0]["session_id"] != "ses_1" ||
		start[0]["run_id"] != "run_1" || start[0]["workspace_root"] != root || start[0]["prompt"] != "Do the thing" {
		t.Fatalf("SessionStart payload = %v", start)
	}

	preInv := readJSONLines(t, filepath.Join(root, "PreInvocation.jsonl"))
	if len(preInv) != 2 || preInv[0]["step"] != float64(1) || preInv[1]["step"] != float64(2) {
		t.Fatalf("PreInvocation payloads = %v", preInv)
	}

	postInv := readJSONLines(t, filepath.Join(root, "PostInvocation.jsonl"))
	if len(postInv) != 2 {
		t.Fatalf("PostInvocation payloads = %d", len(postInv))
	}
	if postInv[0]["finish_reason"] != "tool_calls" {
		t.Fatalf("PostInvocation[0] = %v", postInv[0])
	}
	calls, ok := postInv[0]["tool_calls"].([]any)
	if !ok || len(calls) != 1 {
		t.Fatalf("PostInvocation[0].tool_calls = %v", postInv[0]["tool_calls"])
	}
	call := calls[0].(map[string]any)
	if call["id"] != "call_1" || call["name"] != "read_file" {
		t.Fatalf("PostInvocation[0].tool_calls[0] = %v", call)
	}
	usage := postInv[0]["usage"].(map[string]any)
	if usage["input_tokens"] != float64(20) || usage["output_tokens"] != float64(5) {
		t.Fatalf("PostInvocation[0].usage = %v", usage)
	}
	if postInv[1]["text"] != "All done." || postInv[1]["finish_reason"] != "stop" {
		t.Fatalf("PostInvocation[1] = %v", postInv[1])
	}

	preTool := readJSONLines(t, filepath.Join(root, "PreToolUse.jsonl"))
	if len(preTool) != 1 || preTool[0]["tool_name"] != "read_file" || preTool[0]["tool_call_id"] != "call_1" || preTool[0]["step"] != float64(1) {
		t.Fatalf("PreToolUse payload = %v", preTool)
	}
	input := preTool[0]["tool_input"].(map[string]any)
	if input["path"] != "a.txt" {
		t.Fatalf("PreToolUse tool_input = %v", input)
	}

	postTool := readJSONLines(t, filepath.Join(root, "PostToolUse.jsonl"))
	if len(postTool) != 1 || postTool[0]["tool_name"] != "read_file" {
		t.Fatalf("PostToolUse payload = %v", postTool)
	}
	output := postTool[0]["tool_output"].(map[string]any)
	if output["ok"] != true || !strings.Contains(output["output"].(string), "hello world") {
		t.Fatalf("PostToolUse tool_output = %v", output)
	}

	stop := readJSONLines(t, filepath.Join(root, "Stop.jsonl"))
	if len(stop) != 1 || stop[0]["status"] != "stop" || stop[0]["finish_reason"] != "stop" || stop[0]["steps"] != float64(2) {
		t.Fatalf("Stop payload = %v", stop)
	}
	stopUsage := stop[0]["usage"].(map[string]any)
	if stopUsage["input_tokens"] != float64(50) || stopUsage["output_tokens"] != float64(9) {
		t.Fatalf("Stop usage = %v", stopUsage)
	}
}

func TestHooksStopFiresOnErrorAndAbort(t *testing.T) {
	root := t.TempDir()
	hooks := policy.NewHookSet(policy.Hook{
		Event:   policy.HookEventStop,
		Command: `cat >> "$VIBE_HOOK_EVENT.jsonl"`,
	})
	orch := NewOrchestrator(testClient(), tools.NewRegistry())

	// Provider returns a non-retryable error → Stop status "error".
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad request", http.StatusBadRequest)
	}))
	defer bad.Close()
	_, err := orch.Run(context.Background(), RunRequest{
		ProviderBaseURL: bad.URL + "/v1", APIKey: "k", Model: "m", WorkspaceRoot: root,
		Messages: []Message{{Role: "user", Content: "hi"}}, Hooks: hooks,
	})
	if err == nil {
		t.Fatal("expected an error from the provider")
	}

	// Cancelled context → Stop status "aborted".
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := orch.Run(ctx, RunRequest{
		ProviderBaseURL: bad.URL + "/v1", APIKey: "k", Model: "m", WorkspaceRoot: root,
		Messages: []Message{{Role: "user", Content: "hi"}}, Hooks: hooks,
	}); err == nil {
		t.Fatal("expected a context error")
	}

	stop := readJSONLines(t, filepath.Join(root, "Stop.jsonl"))
	if len(stop) != 2 {
		t.Fatalf("Stop payloads = %d: %v", len(stop), stop)
	}
	if stop[0]["status"] != "error" {
		t.Fatalf("Stop[0] = %v, want status error", stop[0])
	}
	if stop[1]["status"] != "aborted" {
		t.Fatalf("Stop[1] = %v, want status aborted", stop[1])
	}
}

func TestHooksPostToolUseSkippedWhenNotExecuted(t *testing.T) {
	root := workspaceWithFile(t)
	srv := newScriptedServer(t,
		toolCallScript("call_1", "read_file", `{"path":"a.txt"}`),
		finalScript("Denied."),
	)
	hooks := policy.NewHookSet(
		policy.Hook{Event: policy.HookEventPreToolUse, Command: `touch pre-tool.ran`},
		policy.Hook{Event: policy.HookEventPostToolUse, Command: `touch post-tool.ran`},
	)
	orch := NewOrchestrator(testClient(), tools.NewRegistry())
	_, err := orch.Run(context.Background(), RunRequest{
		ProviderBaseURL: srv.baseURL(), APIKey: "k", Model: "m", WorkspaceRoot: root,
		Messages: []Message{{Role: "user", Content: "Read a.txt"}},
		Tools:    DefaultToolSpecs([]string{"read_file"}), Hooks: hooks,
		OnApproval: func(context.Context, ApprovalRequest) ApprovalResult {
			return ApprovalResult{Approved: false, ApprovalStatus: "denied", Reason: "nope"}
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "pre-tool.ran")); err != nil {
		t.Fatalf("PreToolUse hook did not run: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "post-tool.ran")); !os.IsNotExist(err) {
		t.Fatalf("PostToolUse hook ran for a call that never executed (err=%v)", err)
	}
}

func TestHooksTimeoutFailsOpenInOrchestrator(t *testing.T) {
	root := workspaceWithFile(t)
	srv := newScriptedServer(t,
		toolCallScript("call_1", "read_file", `{"path":"a.txt"}`),
		finalScript("Read it."),
	)
	var logBuf bytes.Buffer
	hooks := policy.NewHookSet(policy.Hook{
		Event:   policy.HookEventPreToolUse,
		Command: `sleep 30`,
		Timeout: time.Second,
	})
	hooks.Logger = slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	orch := NewOrchestrator(testClient(), tools.NewRegistry())
	var output string
	started := time.Now()
	_, err := orch.Run(context.Background(), RunRequest{
		ProviderBaseURL: srv.baseURL(), APIKey: "k", Model: "m", WorkspaceRoot: root,
		Messages: []Message{{Role: "user", Content: "Read a.txt"}},
		Tools:    DefaultToolSpecs([]string{"read_file"}), Hooks: hooks,
		OnEvent: func(ev Event) {
			if ev.Type == "tool_result" {
				output = ev.Output
			}
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.Contains(output, "hello world") {
		t.Fatalf("tool did not run after hook timeout: %q", output)
	}
	if elapsed := time.Since(started); elapsed < time.Second || elapsed > 6*time.Second {
		t.Fatalf("elapsed = %s, want ~1s", elapsed)
	}
	if !strings.Contains(logBuf.String(), "hook timed out — failing open") {
		t.Fatalf("missing timeout warning in log: %q", logBuf.String())
	}
}

func TestOrchestratorOnTurnStartRunsOnceBeforeHooksAndModel(t *testing.T) {
	root := t.TempDir()
	srv := newScriptedServer(t, finalScript("Done."))
	var order []string
	hooks := policy.NewHookSet(
		policy.Hook{Event: policy.HookEventSessionStart, Command: `printf 'session-start\n' >> order.log`},
		policy.Hook{Event: policy.HookEventPreInvocation, Command: `printf 'pre-invocation\n' >> order.log`},
	)
	orch := NewOrchestrator(testClient(), tools.NewRegistry())
	_, err := orch.Run(context.Background(), RunRequest{
		ProviderBaseURL: srv.baseURL(), APIKey: "k", Model: "m", WorkspaceRoot: root,
		Messages: []Message{{Role: "user", Content: "hi"}},
		Hooks:    hooks, SessionStart: true,
		OnTurnStart: func(context.Context) {
			order = append(order, "turn-start")
			f, ferr := os.OpenFile(filepath.Join(root, "order.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
			if ferr != nil {
				t.Errorf("open order.log: %v", ferr)
				return
			}
			_, _ = f.WriteString("turn-start\n")
			_ = f.Close()
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(order) != 1 || order[0] != "turn-start" {
		t.Fatalf("OnTurnStart calls = %v, want one call", order)
	}
	raw, err := os.ReadFile(filepath.Join(root, "order.log"))
	if err != nil {
		t.Fatalf("order.log: %v", err)
	}
	// The pre-turn snapshot callback runs before any hook or model call.
	want := "turn-start\nsession-start\npre-invocation\n"
	if string(raw) != want {
		t.Fatalf("order = %q, want %q", raw, want)
	}
	if srv.count() != 1 {
		t.Fatalf("provider requests = %d", srv.count())
	}
}
