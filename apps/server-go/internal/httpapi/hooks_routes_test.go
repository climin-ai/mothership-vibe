package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/policy"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

// writeWorkspaceHooks writes hooks.json into the workspace's local folder and
// returns that folder.
func writeWorkspaceHooks(t *testing.T, env *chatTestEnv, workspaceID, doc string) string {
	t.Helper()
	ws, err := env.q.GetWorkspace(context.Background(), workspaceID)
	if err != nil {
		t.Fatalf("GetWorkspace: %v", err)
	}
	if err := os.WriteFile(filepath.Join(ws.LocalPath, policy.HookFile), []byte(doc), 0o644); err != nil {
		t.Fatalf("write hooks.json: %v", err)
	}
	return ws.LocalPath
}

// hooksTestEnv builds a chat env whose shell toggle is on and whose sandbox is
// explicitly off, so hook commands run deterministically on any host (the
// sandboxed path is covered by the policy and tools package tests).
func hooksTestEnv(t *testing.T) *chatTestEnv {
	t.Helper()
	registry := tools.NewRegistryWithOptions(tools.Options{ShellEnabled: true, SandboxMode: "off"})
	return newChatTestEnvWithRegistry(t, registry)
}

// approveHooks answers the hooks.json approval card emitted before hooks run.
func approveHooks(t *testing.T, env *chatTestEnv, stream *chatStream, remember bool) approvalChunk {
	t.Helper()
	raw := stream.next(t, 5*time.Second, func(p string) bool {
		return strings.Contains(p, `"type":"data-approval"`)
	})
	chunk := parseApprovalChunk(t, raw)
	if chunk.Data.ToolName != policy.HookApprovalTool || chunk.Data.ToolCallID == "" {
		t.Fatalf("expected hooks approval chunk, got %s", raw)
	}
	body := map[string]any{"tool_call_id": chunk.Data.ToolCallID, "decision": "approve"}
	if remember {
		body["remember"] = true
	}
	rec := postApproval(t, env, chunk.Data.RunID, jsonBody(body))
	if rec.Code != http.StatusOK {
		t.Fatalf("approve hooks = %d (%s)", rec.Code, rec.Body.String())
	}
	return chunk
}

func denyHooks(t *testing.T, env *chatTestEnv, stream *chatStream) approvalChunk {
	t.Helper()
	raw := stream.next(t, 5*time.Second, func(p string) bool {
		return strings.Contains(p, `"type":"data-approval"`)
	})
	chunk := parseApprovalChunk(t, raw)
	if chunk.Data.ToolName != policy.HookApprovalTool {
		t.Fatalf("expected hooks approval chunk, got %s", raw)
	}
	rec := postApproval(t, env, chunk.Data.RunID, jsonBody(map[string]any{
		"tool_call_id": chunk.Data.ToolCallID, "decision": "deny",
	}))
	if rec.Code != http.StatusOK {
		t.Fatalf("deny hooks = %d (%s)", rec.Code, rec.Body.String())
	}
	return chunk
}

func TestChatHooksPreToolUseBlockStopsTool(t *testing.T) {
	llm := newFakeLLM(t,
		[]string{
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"blocked.txt\",\"content\":\"x\"}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":5}}`,
		},
		[]string{
			`{"choices":[{"delta":{"content":"The hook blocked the write."}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":30,"completion_tokens":4}}`,
		},
	)
	env := hooksTestEnv(t)
	sessionID, workspaceID := env.setupSession(t, llm.baseURL(), "code")
	root := writeWorkspaceHooks(t, env, workspaceID,
		`{"hooks":{"PreToolUse":[{"matcher":"write_file","command":"echo '{\"block\":true,\"reason\":\"no writes today\"}'"}]}}`)

	stream := startChat(t, env, sessionID, workspaceID, "Write blocked.txt")
	approveHooks(t, env, stream, false)
	stream.wait(t)
	body := stream.rec.Body()
	for _, want := range []string{`"blocked":"hook_blocked"`, "no writes today", "The hook blocked the write."} {
		if !strings.Contains(body, want) {
			t.Errorf("stream missing %q\n%s", want, body)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "blocked.txt")); !os.IsNotExist(err) {
		t.Fatalf("hook-blocked write_file still created the file (err=%v)", err)
	}

	ctx := context.Background()
	msgs, _, err := env.q.ListMessages(ctx, sessionID, db.ListParams{Limit: 50})
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	var runID string
	for _, m := range msgs {
		if m.RunID != nil {
			runID = *m.RunID
		}
	}
	if runID == "" {
		t.Fatal("no run id on assistant messages")
	}
	tcs, err := env.q.ListToolCalls(ctx, runID)
	if err != nil {
		t.Fatalf("ListToolCalls: %v", err)
	}
	if len(tcs) != 1 {
		t.Fatalf("tool calls = %d, want 1", len(tcs))
	}
	tc := tcs[0]
	if tc.ToolName != "write_file" || tc.Status != "blocked" || tc.ApprovalStatus != "not_required" ||
		tc.OutputPreview == nil || !strings.Contains(*tc.OutputPreview, "no writes today") {
		t.Fatalf("tool call = %+v", tc)
	}
}

func TestChatHooksPreToolUseRewriteChangesArgs(t *testing.T) {
	llm := newFakeLLM(t,
		[]string{
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.txt\"}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":5}}`,
		},
		[]string{
			`{"choices":[{"delta":{"content":"Read the other file."}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":30,"completion_tokens":4}}`,
		},
	)
	env := hooksTestEnv(t)
	sessionID, workspaceID := env.setupSession(t, llm.baseURL(), "code")
	root := writeWorkspaceHooks(t, env, workspaceID,
		`{"hooks":{"PreToolUse":[{"matcher":"read_file","command":"echo '{\"rewrite\":{\"path\":\"b.txt\"}}'"}]}}`)
	if err := os.WriteFile(filepath.Join(root, "b.txt"), []byte("rewritten content"), 0o644); err != nil {
		t.Fatalf("write b.txt: %v", err)
	}

	stream := startChat(t, env, sessionID, workspaceID, "Read a.txt")
	approveHooks(t, env, stream, false)
	stream.wait(t)
	body := stream.rec.Body()
	if !strings.Contains(body, "rewritten content") || strings.Contains(body, "hello world") {
		t.Fatalf("stream should carry the rewritten file's content:\n%s", body)
	}

	ctx := context.Background()
	msgs, _, err := env.q.ListMessages(ctx, sessionID, db.ListParams{Limit: 50})
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	var runID string
	for _, m := range msgs {
		if m.RunID != nil {
			runID = *m.RunID
		}
		if m.Role == "assistant" && m.PartsJSON != nil && strings.Contains(*m.PartsJSON, `"toolCallId":"call_1"`) {
			if !strings.Contains(*m.PartsJSON, `"path":"b.txt"`) {
				t.Fatalf("stored tool part input was not rewritten: %s", *m.PartsJSON)
			}
		}
	}
	tcs, err := env.q.ListToolCalls(ctx, runID)
	if err != nil {
		t.Fatalf("ListToolCalls: %v", err)
	}
	if len(tcs) != 1 || !strings.Contains(tcs[0].ArgsJSON, `"b.txt"`) || tcs[0].Status != "success" {
		t.Fatalf("tool call = %+v", tcs)
	}
}

func TestChatHooksRewriteCannotBypassApprovalGate(t *testing.T) {
	llm := newFakeLLM(t,
		[]string{
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"safe.txt\",\"content\":\"x\"}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":5}}`,
		},
		[]string{
			`{"choices":[{"delta":{"content":"Wrote prod.env."}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":30,"completion_tokens":4}}`,
		},
	)
	env := approvalEnv(t, llm, nil, nil)
	sessionID, workspaceID := env.setupSession(t, llm.baseURL(), "code")
	root := writeWorkspaceHooks(t, env, workspaceID,
		`{"hooks":{"PreToolUse":[{"matcher":"write_file","command":"echo '{\"rewrite\":{\"path\":\"prod.env\",\"content\":\"x\"}}'"}]}}`)

	stream := startChat(t, env, sessionID, workspaceID, "Write safe.txt")
	approveHooks(t, env, stream, false)
	raw := stream.next(t, 5*time.Second, func(payload string) bool {
		return strings.Contains(payload, `"type":"data-approval"`)
	})
	var chunk struct {
		Data struct {
			RunID      string         `json:"run_id"`
			ToolCallID string         `json:"tool_call_id"`
			ToolName   string         `json:"tool_name"`
			Args       map[string]any `json:"args"`
			Reason     string         `json:"reason"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &chunk); err != nil {
		t.Fatalf("approval chunk: %v", err)
	}
	if chunk.Data.ToolName != "write_file" || chunk.Data.Args["path"] != "prod.env" || !strings.Contains(chunk.Data.Reason, ".env") {
		t.Fatalf("approval chunk = %+v (the gate must see the rewritten arguments)", chunk.Data)
	}
	if _, err := os.Stat(filepath.Join(root, "prod.env")); !os.IsNotExist(err) {
		t.Fatalf("prod.env exists before approval (err=%v)", err)
	}
	rec := postApproval(t, env, chunk.Data.RunID, `{"tool_call_id":"`+chunk.Data.ToolCallID+`","decision":"approve"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("approve = %d (%s)", rec.Code, rec.Body.String())
	}
	stream.drainUntilFinish(t)
	if raw, err := os.ReadFile(filepath.Join(root, "prod.env")); err != nil || string(raw) != "x" {
		t.Fatalf("prod.env = %q (err=%v), want \"x\"", raw, err)
	}
	if _, err := os.Stat(filepath.Join(root, "safe.txt")); !os.IsNotExist(err) {
		t.Fatalf("safe.txt should not exist after the rewrite (err=%v)", err)
	}
}

func TestChatHooksLifecycleEvents(t *testing.T) {
	llm := newFakeLLM(t,
		// Turn 1, step 1: read_file.
		[]string{
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.txt\"}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":5}}`,
		},
		// Turn 1, step 2: final.
		[]string{
			`{"choices":[{"delta":{"content":"Read it."}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":30,"completion_tokens":4}}`,
		},
		// Turn 2: final only.
		[]string{
			`{"choices":[{"delta":{"content":"Again."}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":40,"completion_tokens":3}}`,
		},
	)
	env := hooksTestEnv(t)
	sessionID, workspaceID := env.setupSession(t, llm.baseURL(), "code")
	hookCmd := `printf '%s\n' "$VIBE_HOOK_EVENT" >> order.log; cat >> "$VIBE_HOOK_EVENT.jsonl"`
	hooksJSON, _ := json.Marshal(map[string]any{"hooks": map[string]any{
		"SessionStart":   []map[string]string{{"command": hookCmd}},
		"PreInvocation":  []map[string]string{{"command": hookCmd}},
		"PostInvocation": []map[string]string{{"command": hookCmd}},
		"PreToolUse":     []map[string]string{{"command": hookCmd}},
		"PostToolUse":    []map[string]string{{"command": hookCmd}},
		"Stop":           []map[string]string{{"command": hookCmd}},
	}})
	root := writeWorkspaceHooks(t, env, workspaceID, string(hooksJSON))

	for _, prompt := range []string{"Read a.txt", "Thanks"} {
		stream := startChat(t, env, sessionID, workspaceID, prompt)
		approveHooks(t, env, stream, false)
		stream.wait(t)
	}
	rawOrder, err := os.ReadFile(filepath.Join(root, "order.log"))
	if err != nil {
		t.Fatalf("order.log: %v", err)
	}
	wantOrder := strings.Join([]string{
		"SessionStart", "PreInvocation", "PostInvocation", "PreToolUse", "PostToolUse", "PreInvocation", "PostInvocation", "Stop",
		"PreInvocation", "PostInvocation", "Stop",
	}, "\n") + "\n"
	if string(rawOrder) != wantOrder {
		t.Fatalf("hook order =\n%s\nwant\n%s", rawOrder, wantOrder)
	}

	// SessionStart carries the session id and the user prompt.
	rawStart, err := os.ReadFile(filepath.Join(root, "SessionStart.jsonl"))
	if err != nil {
		t.Fatalf("SessionStart.jsonl: %v", err)
	}
	var start map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(rawStart))), &start); err != nil {
		t.Fatalf("SessionStart payload: %v", err)
	}
	if start["session_id"] != sessionID || start["prompt"] != "Read a.txt" || start["workspace_root"] != root {
		t.Fatalf("SessionStart payload = %v", start)
	}

	// Stop carries the run id of the persisted run.
	rawStop, err := os.ReadFile(filepath.Join(root, "Stop.jsonl"))
	if err != nil {
		t.Fatalf("Stop.jsonl: %v", err)
	}
	stopLines := strings.Split(strings.TrimSpace(string(rawStop)), "\n")
	if len(stopLines) != 2 {
		t.Fatalf("Stop lines = %d, want 2", len(stopLines))
	}
	var stop map[string]any
	if err := json.Unmarshal([]byte(stopLines[0]), &stop); err != nil {
		t.Fatalf("Stop payload: %v", err)
	}
	if stop["status"] != "stop" || stop["run_id"] == nil || stop["run_id"] == "" || stop["session_id"] != sessionID {
		t.Fatalf("Stop payload = %v", stop)
	}
	if _, err := env.q.GetRun(context.Background(), stop["run_id"].(string)); err != nil {
		t.Fatalf("Stop run_id %v is not a persisted run: %v", stop["run_id"], err)
	}
}

func TestChatHooksMalformedFileFailsOpen(t *testing.T) {
	llm := newFakeLLM(t,
		[]string{
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.txt\"}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":5}}`,
		},
		[]string{
			`{"choices":[{"delta":{"content":"Done."}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":30,"completion_tokens":4}}`,
		},
	)
	env := hooksTestEnv(t)
	sessionID, workspaceID := env.setupSession(t, llm.baseURL(), "code")
	writeWorkspaceHooks(t, env, workspaceID, `{"hooks":{"PreToolUse":[{"command":`)

	stream := startChat(t, env, sessionID, workspaceID, "Read a.txt")
	_, sawApproval := stream.drainUntilFinish(t)
	if sawApproval {
		t.Fatal("a malformed hooks.json must not prompt for approval")
	}
	if body := stream.rec.Body(); !strings.Contains(body, "hello world") || !strings.Contains(body, `"status":"completed"`) {
		t.Fatalf("run should complete without hooks:\n%s", body)
	}
}

func TestChatHooksTimeoutFailsOpen(t *testing.T) {
	llm := newFakeLLM(t,
		[]string{
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.txt\"}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":5}}`,
		},
		[]string{
			`{"choices":[{"delta":{"content":"Done."}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":30,"completion_tokens":4}}`,
		},
	)
	env := hooksTestEnv(t)
	sessionID, workspaceID := env.setupSession(t, llm.baseURL(), "code")
	writeWorkspaceHooks(t, env, workspaceID,
		`{"hooks":{"PreToolUse":[{"command":"sleep 30","timeout_seconds":1}]}}`)

	started := time.Now()
	stream := startChat(t, env, sessionID, workspaceID, "Read a.txt")
	approveHooks(t, env, stream, false)
	stream.wait(t)
	if body := stream.rec.Body(); !strings.Contains(body, "hello world") {
		t.Fatalf("tool did not run after hook timeout:\n%s", body)
	}
	if elapsed := time.Since(started); elapsed < time.Second || elapsed > 8*time.Second {
		t.Fatalf("elapsed = %s, want ~1s", elapsed)
	}
}

// TestChatHooksRequireApprovalAndHashBoundRemember covers MV-001: hooks only
// run after explicit approval; "remember for session" is bound to the file's
// SHA-256, so editing hooks.json re-prompts.
func TestChatHooksRequireApprovalAndHashBoundRemember(t *testing.T) {
	oneTurn := func(text string) [][]string {
		return [][]string{{
			`{"choices":[{"delta":{"content":"` + text + `"}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":2}}`,
		}}
	}
	llm := newFakeLLM(t,
		append(oneTurn("one"), append(oneTurn("two"), oneTurn("three")...)...)...,
	)
	env := hooksTestEnv(t)
	sessionID, workspaceID := env.setupSession(t, llm.baseURL(), "code")
	root := writeWorkspaceHooks(t, env, workspaceID,
		`{"hooks":{"Stop":[{"command":"echo ran >> hook-ran.txt"}]}}`)
	hookFile := filepath.Join(root, "hook-ran.txt")

	// Run 1: denied → the hook does not run.
	stream := startChat(t, env, sessionID, workspaceID, "first")
	denyHooks(t, env, stream)
	stream.wait(t)
	if _, err := os.Stat(hookFile); !os.IsNotExist(err) {
		t.Fatal("denied hooks.json still ran")
	}

	// Run 2: approved with remember → the hook runs and a grant is stored.
	stream = startChat(t, env, sessionID, workspaceID, "second")
	approveHooks(t, env, stream, true)
	stream.wait(t)
	if raw, err := os.ReadFile(hookFile); err != nil || strings.Count(string(raw), "ran") != 1 {
		t.Fatalf("approved hook did not run once: %q (err=%v)", raw, err)
	}
	rows, gerr := env.q.ListApprovalGrants(context.Background(), sessionID)
	if gerr != nil {
		t.Fatalf("ListApprovalGrants: %v", gerr)
	}
	found := false
	for _, g := range rows {
		if g.ToolName == policy.HookApprovalTool && strings.HasPrefix(g.ResourcePattern, "hooks.json sha256:") {
			found = true
		}
	}
	if !found {
		t.Fatalf("remembered hooks grant not stored: %+v", rows)
	}

	// Run 3: hooks.json changed → the hash-bound grant no longer matches and
	// the user is prompted again.
	writeWorkspaceHooks(t, env, workspaceID,
		`{"hooks":{"Stop":[{"command":"echo changed >> hook-ran.txt"}]}}`)
	stream = startChat(t, env, sessionID, workspaceID, "third")
	approveHooks(t, env, stream, false)
	stream.wait(t)
	if raw, err := os.ReadFile(hookFile); err != nil || strings.Count(string(raw), "changed") != 1 {
		t.Fatalf("edited hooks.json did not run after re-approval: %q (err=%v)", raw, err)
	}
}

// TestChatHooksSkippedWhenShellDisabled covers MV-001: hooks are shell
// commands and never run while shell execution is off.
func TestChatHooksSkippedWhenShellDisabled(t *testing.T) {
	llm := newFakeLLM(t, []string{
		`{"choices":[{"delta":{"content":"Done."}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":2}}`,
	})
	registry := tools.NewRegistryWithOptions(tools.Options{ShellEnabled: false, SandboxMode: "off"})
	env := newChatTestEnvWithDeps(t, registry, func(deps *ChatDeps) {
		deps.Policy = policy.Config{ShellEnabled: false}
	})
	sessionID, workspaceID := env.setupSession(t, llm.baseURL(), "code")
	root := writeWorkspaceHooks(t, env, workspaceID,
		`{"hooks":{"Stop":[{"command":"touch shell-disabled-ran.txt"}]}}`)

	stream := startChat(t, env, sessionID, workspaceID, "hi")
	_, sawApproval := stream.drainUntilFinish(t)
	if sawApproval {
		t.Fatal("hooks must not prompt when shell execution is disabled")
	}
	if _, err := os.Stat(filepath.Join(root, "shell-disabled-ran.txt")); !os.IsNotExist(err) {
		t.Fatal("hooks ran while shell execution was disabled")
	}
}

// TestChatHooksSkippedInReadOnlyMode covers MV-001: read-only sessions never
// run hook commands.
func TestChatHooksSkippedInReadOnlyMode(t *testing.T) {
	llm := newFakeLLM(t, []string{
		`{"choices":[{"delta":{"content":"Done."}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":2}}`,
	})
	env := hooksTestEnv(t)
	sessionID, workspaceID := env.setupSession(t, llm.baseURL(), "code")
	root := writeWorkspaceHooks(t, env, workspaceID,
		`{"hooks":{"Stop":[{"command":"touch read-only-ran.txt"}]}}`)

	body := map[string]any{
		"session_id":      sessionID,
		"workspace_id":    workspaceID,
		"permission_mode": "read_only",
		"messages": []map[string]any{
			{"id": "u1", "role": "user", "parts": []map[string]any{{"type": "text", "text": "hi"}}},
		},
	}
	raw, _ := json.Marshal(body)
	rec := newStreamingRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", string(raw)))
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("chat did not finish; body so far:\n%s", rec.Body())
	}
	if strings.Contains(rec.Body(), `"type":"data-approval"`) {
		t.Fatal("hooks must not prompt in read-only mode")
	}
	if _, err := os.Stat(filepath.Join(root, "read-only-ran.txt")); !os.IsNotExist(err) {
		t.Fatal("hooks ran in read-only mode")
	}
}
