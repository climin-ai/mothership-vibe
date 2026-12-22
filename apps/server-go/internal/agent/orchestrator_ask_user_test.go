package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

type scriptedLLMClient struct {
	calls int
	steps []ChatResult
}

func (c *scriptedLLMClient) StreamChat(_ context.Context, _ ChatRequest, _ func(StreamEvent)) (ChatResult, error) {
	if c.calls >= len(c.steps) {
		return ChatResult{Content: "done", FinishReason: "stop"}, nil
	}
	res := c.steps[c.calls]
	c.calls++
	return res, nil
}

func TestOrchestratorAskUserPauseCapAndValidation(t *testing.T) {
	validArgs := `{"questions":[{"id":"q1","header":"Database","question":"Which DB?","multiSelect":false,"options":[{"label":"SQLite (Recommended)","description":"Simple"},{"label":"Postgres","description":"Server"}]}]}`
	badArgs := `{"questions":[{"id":"q1","header":"TooLongHeaderName","question":"Which DB?","multiSelect":false,"options":[{"label":"A","description":"d"},{"label":"B","description":"d"}]}]}`

	client := &scriptedLLMClient{
		steps: []ChatResult{
			// 1: invalid ask_user -> error returned to model so it can fix it
			{ToolCalls: []ToolCall{{ID: "tc_bad", Type: "function", Function: FunctionCall{Name: "ask_user", Arguments: badArgs}}}},
			// 2: valid ask_user -> pauses via OnAskUser (does not consume step limit)
			{ToolCalls: []ToolCall{{ID: "tc_ok", Type: "function", Function: FunctionCall{Name: "ask_user", Arguments: validArgs}}}},
			// 3: second valid ask_user -> hits QuestionCap=1
			{ToolCalls: []ToolCall{{ID: "tc_cap", Type: "function", Function: FunctionCall{Name: "ask_user", Arguments: validArgs}}}},
			// 4: final answer
			{Content: "Using SQLite (Recommended).", FinishReason: "stop"},
		},
	}

	orch := NewOrchestrator(client, tools.NewRegistry())
	asked := 0
	var events []Event
	res, err := orch.Run(context.Background(), RunRequest{
		MaxSteps:    3, // valid ask_user extends maxSteps by 1, so step 4 still runs
		QuestionCap: 1,
		OnAskUser: func(_ context.Context, req AskUserRequest) tools.ToolResult {
			asked++
			return tools.ToolResult{OK: true, Output: `{"answers":[{"id":"q1","selected":["SQLite (Recommended)"],"other":null,"delegated":false}],"skipped":false}`}
		},
		OnEvent: func(ev Event) { events = append(events, ev) },
	})
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if asked != 1 {
		t.Fatalf("asked = %d, want 1", asked)
	}
	if !strings.Contains(res.NewMessages[1].Content, "header") {
		t.Fatalf("expected validation error for bad args, got %q", res.NewMessages[1].Content)
	}
	if !strings.Contains(res.NewMessages[3].Content, "SQLite (Recommended)") {
		t.Fatalf("expected answer returned to model, got %q", res.NewMessages[3].Content)
	}
	if !strings.Contains(res.NewMessages[5].Content, "Question limit reached") {
		t.Fatalf("expected cap refusal, got %q", res.NewMessages[5].Content)
	}
	// Confirm approval_status stayed not_required for ask_user.
	for _, ev := range events {
		if ev.Type == "tool_result" && ev.ToolName == "ask_user" && ev.ApprovalStatus != "not_required" {
			t.Fatalf("unexpected approval_status %q", ev.ApprovalStatus)
		}
	}
	// Ensure prompt includes VB-11 guidance when ask_user is listed.
	static, dynamic := BuildSystemPrompt(PromptOptions{
		Mode:         "plan",
		SessionKind:  "vibe",
		ToolNames:    []string{"read_file", "ask_user"},
		AskLevel:     "ask_a_lot",
		QuestionCap:  5,
		DecisionsLog: "Session decisions:\n- [Database] Which DB? -> SQLite (Recommended)",
	})
	if !strings.Contains(static, "ask_user") || !strings.Contains(dynamic, "Ask a lot") || !strings.Contains(dynamic, "Session decisions:") {
		t.Fatalf("prompt missing VB-11 sections:\nSTATIC:\n%s\nDYNAMIC:\n%s", static, dynamic)
	}
	// Chat mode prompt excludes ask_user guidance.
	chatStatic, _ := BuildSystemPrompt(PromptOptions{Mode: "chat", SessionKind: "chat", ToolNames: []string{"web_fetch"}})
	if strings.Contains(chatStatic, "ask_user") {
		t.Fatalf("chat mode prompt must not mention ask_user:\n%s", chatStatic)
	}
	// DefaultToolSpecs produces valid ask_user schema.
	specs := DefaultToolSpecs([]string{"ask_user"})
	if len(specs) != 1 || specs[0].Function.Name != "ask_user" {
		t.Fatalf("DefaultToolSpecs(ask_user) = %+v", specs)
	}
	if _, err := json.Marshal(specs); err != nil {
		t.Fatalf("marshal specs: %v", err)
	}
}
