package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

func testLoopSettings(budget int) services.Settings {
	return services.Settings{
		ShellEnabled: false, ShellTimeoutSeconds: 60, SandboxMode: "auto",
		ForceMaxWorkers: 8, ForceDefaultWorkers: 3, ForceWallClockSeconds: 1800,
		DefaultProviderID:  "prov_climin",
		AutoCompactRatio:   services.DefaultAutoCompactRatio,
		AskLevel:           "balanced",
		QuestionMaxPerRun:  services.DefaultQuestionMaxPerRun,
		SessionTokenBudget: budget,
	}
}

func TestChatBudgetStopsWithMessageAndCheckpoint(t *testing.T) {
	llm := newFakeLLM(t, []string{
		`{"choices":[{"delta":{"content":"Working on it."}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":90,"completion_tokens":20}}`,
	})
	env := newChatTestEnv(t)
	ctx := context.Background()
	settingsSvc, err := services.NewSettingsService(ctx, env.q, testLoopSettings(100), nil)
	if err != nil {
		t.Fatalf("NewSettingsService: %v", err)
	}
	env.chat.deps.Settings = settingsSvc
	dir := initGitWorkspace(t)
	sessionID, workspaceID := setupGitSession(t, env, llm.baseURL(), dir)

	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", chatBody(sessionID, workspaceID, "Do work")))
	if rec.Code != http.StatusOK {
		t.Fatalf("chat = %d (%s)", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		`"type":"data-budget"`,
		`"event":"warning"`,
		`"event":"stopped"`,
		`"token_budget":100`,
		`"tokens_used":110`,
		`"finishReason":"budget_exceeded"`,
		"token budget",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("budget stream missing %q:\n%s", want, body)
		}
	}

	// The run finished cleanly and the session total includes the run.
	runs, _, err := env.q.ListRuns(ctx, sessionID, db.ListParams{Limit: 5})
	if err != nil || len(runs) != 1 || runs[0].Status != "completed" {
		t.Fatalf("runs = %+v, %v", runs, err)
	}
	sess, err := env.q.GetSession(ctx, sessionID)
	if err != nil || sess.TotalTokens != 110 {
		t.Fatalf("session total tokens = %d, %v; want 110", sess.TotalTokens, err)
	}

	// A checkpoint was saved for the budget stop.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions/"+sessionID+"/checkpoints", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("checkpoints = %d (%s)", rec.Code, rec.Body.String())
	}
	var list struct {
		Items []services.Checkpoint `json:"items"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	found := false
	for _, item := range list.Items {
		if item.Label == "Stopped at token budget" && item.Kind == "auto" {
			found = true
		}
	}
	if !found {
		t.Fatalf("budget stop checkpoint missing: %+v", list.Items)
	}

	// The stop notice is persisted as a marker message so reloads keep it.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions/"+sessionID+"/messages?limit=50", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("messages = %d (%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "data-budget") || !strings.Contains(rec.Body.String(), "stopped") || !strings.Contains(rec.Body.String(), "token budget") {
		t.Fatalf("messages missing persisted budget notice: %s", rec.Body.String())
	}
}

func TestChatStepLimitContinueKeepsContext(t *testing.T) {
	scripts := make([][]string, 0, agent.DefaultMaxSteps+1)
	for i := 1; i <= agent.DefaultMaxSteps; i++ {
		args, _ := json.Marshal(map[string]string{"path": "a.txt"})
		toolArgs, _ := json.Marshal(string(args))
		id := fmt.Sprintf("call_step_%d", i)
		scripts = append(scripts, []string{
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"` + id + `","type":"function","function":{"name":"read_file","arguments":` + string(toolArgs) + `}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":2}}`,
		})
	}
	scripts = append(scripts, []string{
		`{"choices":[{"delta":{"content":"Continuing after the limit."}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":11,"completion_tokens":3}}`,
	})
	llm := newFakeLLM(t, scripts...)
	env := newChatTestEnv(t)
	ctx := context.Background()
	dir := initGitWorkspace(t)
	sessionID, workspaceID := setupGitSession(t, env, llm.baseURL(), dir)

	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", chatBody(sessionID, workspaceID, "Keep reading")))
	if rec.Code != http.StatusOK {
		t.Fatalf("chat = %d (%s)", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		`"finishReason":"max_steps"`,
		`"type":"data-continue"`,
		`"reason":"max_steps"`,
		`"steps":20`,
		`"checkpoint_id":"ts_`,
		"per-run limit",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("step-limit stream missing %q:\n%s", want, body)
		}
	}

	// The step-limit checkpoint is saved.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions/"+sessionID+"/checkpoints", ""))
	var list struct {
		Items []services.Checkpoint `json:"items"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	found := false
	for _, item := range list.Items {
		if item.Label == "Stopped after 20 steps" && item.Kind == "auto" {
			found = true
		}
	}
	if !found {
		t.Fatalf("step-limit checkpoint missing: %+v", list.Items)
	}

	// Continue starts a new run with the prior conversation (assistant + tool
	// turns) in its context.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", chatBody(sessionID, workspaceID, "Continue from where you stopped.")))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Continuing after the limit.") {
		t.Fatalf("continue turn = %d (%s)", rec.Code, rec.Body.String())
	}
	llm.mu.Lock()
	reqCount := len(llm.requests)
	lastMessages := append([]agent.Message(nil), llm.requests[reqCount-1].Messages...)
	llm.mu.Unlock()
	if reqCount != agent.DefaultMaxSteps+1 {
		t.Fatalf("provider requests = %d, want %d", reqCount, agent.DefaultMaxSteps+1)
	}
	if len(lastMessages) < 21 {
		t.Fatalf("continue request messages = %d, want prior context kept", len(lastMessages))
	}
	roles := map[string]int{}
	for _, m := range lastMessages {
		roles[m.Role]++
	}
	if roles["assistant"] == 0 || roles["tool"] == 0 || roles["user"] == 0 {
		t.Fatalf("continue context roles = %v", roles)
	}
	foundContinue := false
	for _, m := range lastMessages {
		if m.Role == "user" && strings.Contains(m.Content, "Continue from where you stopped") {
			foundContinue = true
		}
	}
	if !foundContinue {
		t.Fatal("continue prompt missing from request context")
	}
	_ = ctx
}

func TestChatDoomLoopGuidance(t *testing.T) {
	missingCall := func(id string) []string {
		args, _ := json.Marshal(map[string]string{"path": "missing.txt"})
		toolArgs, _ := json.Marshal(string(args))
		return []string{
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"` + id + `","type":"function","function":{"name":"read_file","arguments":` + string(toolArgs) + `}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":2}}`,
		}
	}
	scripts := [][]string{
		missingCall("call_d1"), missingCall("call_d2"), missingCall("call_d3"), missingCall("call_d4"),
		vibeTextTurn("Trying a different approach."),
	}
	parseApprovalData := func(t *testing.T, raw string) map[string]any {
		t.Helper()
		var envelope struct {
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal([]byte(raw), &envelope); err != nil {
			t.Fatalf("approval chunk %q: %v", raw, err)
		}
		return envelope.Data
	}

	t.Run("try another approach and validation", func(t *testing.T) {
		llm := newFakeLLM(t, scripts...)
		env := newChatTestEnv(t)
		sessionID, workspaceID := env.setupSession(t, llm.baseURL(), "code")
		stream := startChat(t, env, sessionID, workspaceID, "Read missing.txt")
		raw := stream.next(t, 3*time.Second, func(p string) bool { return strings.Contains(p, `"type":"data-approval"`) })
		data := parseApprovalData(t, raw)
		if data["kind"] != "doom_loop" || data["message"] != "The agent seems stuck. Try a different approach?" {
			t.Fatalf("doom loop payload = %v", data)
		}
		if attempts, _ := data["attempts"].(float64); attempts != 3 {
			t.Fatalf("attempts = %v, want 3", data["attempts"])
		}
		options, _ := data["options"].([]any)
		if len(options) != 3 || options[0] != "try_another" || options[1] != "hint" || options[2] != "stop" {
			t.Fatalf("options = %v", data["options"])
		}
		runID, _ := data["run_id"].(string)
		toolCallID, _ := data["tool_call_id"].(string)

		// Validation: bad guidance / missing hint leave the approval pending.
		if rec := postApproval(t, env, runID, jsonBody(map[string]any{
			"tool_call_id": toolCallID, "decision": "deny", "guidance": "bogus",
		})); rec.Code != http.StatusBadRequest {
			t.Fatalf("bad guidance = %d (%s)", rec.Code, rec.Body.String())
		}
		if rec := postApproval(t, env, runID, jsonBody(map[string]any{
			"tool_call_id": toolCallID, "decision": "deny", "guidance": "hint",
		})); rec.Code != http.StatusBadRequest {
			t.Fatalf("hint without text = %d (%s)", rec.Code, rec.Body.String())
		}

		rec := postApproval(t, env, runID, jsonBody(map[string]any{
			"tool_call_id": toolCallID, "decision": "deny", "guidance": "try_another",
		}))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"guidance":"try_another"`) {
			t.Fatalf("try_another = %d (%s)", rec.Code, rec.Body.String())
		}
		chunks, _ := stream.drainUntilFinish(t)
		joined := strings.Join(chunks, "\n")
		if !strings.Contains(joined, `"blocked":"doom_loop"`) || !strings.Contains(joined, "try a different approach") {
			t.Fatalf("doom loop stream missing plain guidance/blocked result:\n%s", joined)
		}
		tcs, _ := env.q.ListToolCalls(context.Background(), runID)
		blocked := false
		for _, tc := range tcs {
			if tc.Status == "blocked" && tc.ApprovalStatus == "denied" && tc.ToolName == "read_file" {
				blocked = true
			}
		}
		if !blocked {
			t.Fatalf("doom loop tool calls = %+v", tcs)
		}
		if !strings.Contains(joined, "Trying a different approach.") {
			t.Fatalf("run did not continue after try another approach:\n%s", joined)
		}
	})

	t.Run("give a hint", func(t *testing.T) {
		llm := newFakeLLM(t, scripts...)
		env := newChatTestEnv(t)
		sessionID, workspaceID := env.setupSession(t, llm.baseURL(), "code")
		stream := startChat(t, env, sessionID, workspaceID, "Read missing.txt")
		raw := stream.next(t, 3*time.Second, func(p string) bool { return strings.Contains(p, `"type":"data-approval"`) })
		data := parseApprovalData(t, raw)
		runID, _ := data["run_id"].(string)
		toolCallID, _ := data["tool_call_id"].(string)
		rec := postApproval(t, env, runID, jsonBody(map[string]any{
			"tool_call_id": toolCallID, "decision": "deny", "guidance": "hint",
			"hint": "Try reading a.txt instead.",
		}))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"guidance":"hint"`) {
			t.Fatalf("hint = %d (%s)", rec.Code, rec.Body.String())
		}
		chunks, _ := stream.drainUntilFinish(t)
		joined := strings.Join(chunks, "\n")
		if !strings.Contains(joined, "Try reading a.txt instead.") || !strings.Contains(joined, "Trying a different approach.") {
			t.Fatalf("hint stream missing hint/continuation:\n%s", joined)
		}
	})

	t.Run("stop ends the run", func(t *testing.T) {
		llm := newFakeLLM(t, scripts...)
		env := newChatTestEnv(t)
		sessionID, workspaceID := env.setupSession(t, llm.baseURL(), "code")
		stream := startChat(t, env, sessionID, workspaceID, "Read missing.txt")
		raw := stream.next(t, 3*time.Second, func(p string) bool { return strings.Contains(p, `"type":"data-approval"`) })
		data := parseApprovalData(t, raw)
		runID, _ := data["run_id"].(string)
		toolCallID, _ := data["tool_call_id"].(string)
		rec := postApproval(t, env, runID, jsonBody(map[string]any{
			"tool_call_id": toolCallID, "decision": "deny", "guidance": "stop",
		}))
		if rec.Code != http.StatusOK {
			t.Fatalf("stop = %d (%s)", rec.Code, rec.Body.String())
		}
		chunks, _ := stream.drainUntilFinish(t)
		joined := strings.Join(chunks, "\n")
		if !strings.Contains(joined, `"finishReason":"stopped"`) || !strings.Contains(joined, "Stopped by the user") {
			t.Fatalf("stop stream = \n%s", joined)
		}
		llm.mu.Lock()
		requests := len(llm.requests)
		llm.mu.Unlock()
		if requests != 4 {
			t.Fatalf("provider requests after stop = %d, want 4 (no turn after stop)", requests)
		}
		if strings.Contains(joined, "Trying a different approach.") {
			t.Fatalf("stopped run kept calling the model:\n%s", joined)
		}
	})
}
