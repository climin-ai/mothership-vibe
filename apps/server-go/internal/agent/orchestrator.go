package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

// DefaultMaxSteps bounds the tool loop for Code sessions.
const DefaultMaxSteps = 20

// Event is one orchestrator event for the streaming layer (P1.8).
type Event struct {
	Type         string // step | text | reasoning | tool_call_start | tool_call_delta | tool_result
	Step         int
	Text         string
	ToolCallID   string
	ToolName     string
	Arguments    string
	Output       string
	OK           *bool
	Blocked      string
	Truncated    bool
	SandboxLayer string
	ExitCode     *int
	// ApprovalStatus is the tool_calls.approval_status value:
	// not_required | approved | denied.
	ApprovalStatus string
	DurationMS     int
}

// ApprovalRequest is one tool call presented to the approval gate before it
// executes.
type ApprovalRequest struct {
	ToolCallID string
	ToolName   string
	Arguments  string
}

// ApprovalResult is the approval gate's verdict.
type ApprovalResult struct {
	// Approved is true when the tool may execute.
	Approved bool
	// ApprovalStatus is recorded on the tool_calls row: not_required (the
	// call was allowed without a prompt), approved (the user approved it) or
	// denied.
	ApprovalStatus string
	// Blocked is the ToolResult.blocked reason when not approved; defaults to
	// "approval_required".
	Blocked string
	// Reason becomes the tool result output when not approved.
	Reason string
}

// RunRequest is one agent turn.
type RunRequest struct {
	ProviderBaseURL string
	APIKey          string
	Model           string
	ReasoningEffort string
	SystemPrompt    string
	// Messages is the conversation history without the system message.
	Messages      []Message
	WorkspaceRoot string
	Tools         []ToolSpec
	// MaxSteps bounds the tool-call loop (default DefaultMaxSteps).
	MaxSteps int
	// OnApproval is the approval gate, called before every tool call. Nil
	// means every tool call executes without asking.
	OnApproval func(ctx context.Context, req ApprovalRequest) ApprovalResult
	OnEvent    func(Event)
}

// RunResult is the outcome of one agent turn.
type RunResult struct {
	// NewMessages are the assistant/tool messages produced during this run.
	NewMessages  []Message
	Usage        Usage
	Steps        int
	FinishReason string
	// ContextTokens is the last model call's input + output tokens (the
	// context window occupancy reported to the UI); 0 when no call completed.
	ContextTokens int
}

// Orchestrator runs the model <-> tools loop.
type Orchestrator struct {
	client   LLMClient
	registry *tools.Registry
}

// NewOrchestrator wires the loop with a model client and a tool registry.
func NewOrchestrator(client LLMClient, registry *tools.Registry) *Orchestrator {
	return &Orchestrator{client: client, registry: registry}
}

// Run executes one agent turn: stream a completion, run any requested tools,
// feed the results back, and repeat until the model stops or MaxSteps is hit.
func (o *Orchestrator) Run(ctx context.Context, req RunRequest) (RunResult, error) {
	var res RunResult
	maxSteps := req.MaxSteps
	if maxSteps <= 0 {
		maxSteps = DefaultMaxSteps
	}
	emit := func(ev Event) {
		if req.OnEvent != nil {
			req.OnEvent(ev)
		}
	}

	msgs := make([]Message, 0, len(req.Messages)+4)
	if strings.TrimSpace(req.SystemPrompt) != "" {
		msgs = append(msgs, Message{Role: "system", Content: req.SystemPrompt})
	}
	msgs = append(msgs, req.Messages...)

	for step := 1; step <= maxSteps; step++ {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		res.Steps = step
		emit(Event{Type: "step", Step: step})

		seenToolCalls := make(map[int]bool)
		chatRes, err := o.client.StreamChat(ctx, ChatRequest{
			BaseURL:         req.ProviderBaseURL,
			APIKey:          req.APIKey,
			Model:           req.Model,
			ReasoningEffort: req.ReasoningEffort,
			Messages:        msgs,
			Tools:           req.Tools,
		}, func(se StreamEvent) {
			switch se.Type {
			case EventTextDelta:
				emit(Event{Type: "text", Text: se.Text, Step: step})
			case EventReasoningDelta:
				emit(Event{Type: "reasoning", Text: se.Text, Step: step})
			case EventToolCallDelta:
				if !seenToolCalls[se.Index] {
					seenToolCalls[se.Index] = true
					emit(Event{Type: "tool_call_start", ToolCallID: se.ID, ToolName: se.Name, Step: step})
				}
				emit(Event{Type: "tool_call_delta", ToolCallID: se.ID, ToolName: se.Name, Arguments: se.ArgumentsDelta, Step: step})
			}
		})
		res.Usage.InputTokens += chatRes.Usage.InputTokens
		res.Usage.OutputTokens += chatRes.Usage.OutputTokens
		res.Usage.CacheReadTokens += chatRes.Usage.CacheReadTokens
		if chatRes.Usage.InputTokens+chatRes.Usage.OutputTokens > 0 {
			res.ContextTokens = chatRes.Usage.InputTokens + chatRes.Usage.OutputTokens
		}
		if err != nil {
			return res, err
		}

		assistant := Message{Role: "assistant", Content: chatRes.Content, ToolCalls: chatRes.ToolCalls}
		msgs = append(msgs, assistant)
		res.NewMessages = append(res.NewMessages, assistant)

		if len(chatRes.ToolCalls) == 0 {
			reason := chatRes.FinishReason
			if reason == "" {
				reason = "stop"
			}
			res.FinishReason = reason
			return res, nil
		}

		for _, tc := range chatRes.ToolCalls {
			var tr tools.ToolResult
			started := time.Now()
			approvalStatus := "not_required"
			approved := true
			if req.OnApproval != nil {
				result := req.OnApproval(ctx, ApprovalRequest{
					ToolCallID: tc.ID,
					ToolName:   tc.Function.Name,
					Arguments:  tc.Function.Arguments,
				})
				if result.ApprovalStatus != "" {
					approvalStatus = result.ApprovalStatus
				}
				if !result.Approved {
					approved = false
					blocked := result.Blocked
					if blocked == "" {
						blocked = "approval_required"
					}
					reason := result.Reason
					if reason == "" {
						reason = "Approval denied"
					}
					tr = tools.ToolResult{OK: false, Output: reason, Blocked: blocked}
				}
			}
			if approved {
				if o.registry == nil {
					tr = tools.ToolResult{OK: false, Output: "tool registry unavailable"}
				} else {
					args := json.RawMessage(tc.Function.Arguments)
					tr = o.registry.Execute(ctx, tc.Function.Name, req.WorkspaceRoot, args)
				}
			}
			durationMS := int(time.Since(started).Milliseconds())
			ok := tr.OK
			emit(Event{
				Type:           "tool_result",
				ToolCallID:     tc.ID,
				ToolName:       tc.Function.Name,
				Arguments:      tc.Function.Arguments,
				Output:         tr.Output,
				OK:             &ok,
				Blocked:        tr.Blocked,
				Truncated:      tr.Truncated,
				SandboxLayer:   tr.SandboxLayer,
				ExitCode:       tr.ExitCode,
				ApprovalStatus: approvalStatus,
				DurationMS:     durationMS,
				Step:           step,
			})
			toolMsg := Message{
				Role:       "tool",
				ToolCallID: tc.ID,
				Content:    toolMessageContent(tc.Function.Name, tr),
			}
			msgs = append(msgs, toolMsg)
			res.NewMessages = append(res.NewMessages, toolMsg)
		}
	}

	res.FinishReason = "max_steps"
	return res, nil
}

// toolMessageContent renders a ToolResult as the tool message content.
func toolMessageContent(name string, tr tools.ToolResult) string {
	switch {
	case tr.Blocked != "":
		return fmt.Sprintf("blocked (%s): %s", tr.Blocked, tr.Output)
	case !tr.OK:
		return "error: " + tr.Output
	case tr.Truncated:
		return tr.Output + "\n[truncated]"
	default:
		return tr.Output
	}
}
