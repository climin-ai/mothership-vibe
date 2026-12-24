package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/policy"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

// DefaultMaxSteps bounds the tool loop for Code sessions.
const DefaultMaxSteps = 20

// ChatMaxSteps bounds the tool loop for Chat Mode sessions (PRD.md §5.1 F3:
// chat mode stops after 5 steps).
const ChatMaxSteps = 5

// Finish reasons shared by the chat route and the UI (vibe.md VB-8).
const (
	FinishReasonBudgetExceeded = "budget_exceeded"
	FinishReasonMaxSteps       = "max_steps"
	FinishReasonStopped        = "stopped"
)

// BudgetWarningRatio is the share of a session token budget at which the soft
// warning chunk is emitted (vibe.md VB-8).
const BudgetWarningRatio = 0.8

// BudgetEvent is one data-budget payload (warning at 80%, stopped at 100%).
// CostUSD stays nil until model pricing is known (V2.6); the UI then shows
// tokens instead of a fabricated cost.
type BudgetEvent struct {
	Event       string   `json:"event"` // warning | stopped
	TokensUsed  int      `json:"tokens_used"`
	TokenBudget int      `json:"token_budget"`
	CostUSD     *float64 `json:"cost_usd"`
	Message     string   `json:"message"`
}

// Event is one orchestrator event for the streaming layer (P1.8).
type Event struct {
	Type           string // step | text | reasoning | citation | tool_call_start | tool_call_delta | tool_result | compact_recommended | auto_compacted | budget | fallback
	Step           int
	Text           string
	Citation       *Citation
	ToolCallID     string
	ToolName       string
	Arguments      string
	Output         string
	OK             *bool
	Blocked        string
	Truncated      bool
	SandboxLayer   string
	ExitCode       *int
	ContextTokens  int
	ContextLimit   int
	ApprovalStatus string
	DurationMS     int
	Budget         *BudgetEvent
	Fallback       *FallbackEvent
	// Phase 9 MR-4 role lifecycle fields (role_start / role_end events).
	Role             string
	Attempt          int
	RoleStatus       string
	RoleFinishReason string
	RoleSummary      string
	RoleChangedFiles []string
	RoleBriefVersion int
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
	// StopRun ends the turn immediately after the blocked tool result is
	// recorded (the doom-loop "Stop" option, vibe.md VB-8).
	StopRun bool
}

// AskUserRequest carries a validated ask_user pause to the host (VB-11).
type AskUserRequest struct {
	ToolCallID string
	Questions  []tools.AskUserQuestionPayload
}

// RunRequest is one agent turn.
type RunRequest struct {
	ProviderBaseURL  string
	ProviderProtocol string
	// ProviderID identifies the selected provider for model-call accounting
	// (Phase 9 MR-6); empty on legacy callers.
	ProviderID      string
	APIKey          string
	Model           string
	ReasoningEffort string
	SystemPrompt    string
	// Messages is the conversation history without the system message.
	Messages      []Message
	WorkspaceRoot string
	Tools         []ToolSpec
	// MaxSteps bounds the tool-call loop (default DefaultMaxSteps). When zero,
	// Profile.MaxSteps is used if a Profile is set.
	MaxSteps int
	// Profile, when set, is the agent configuration for this turn (VB-0):
	// the same profile that validated the session supplies the loop bound.
	Profile *Profile
	// OnApproval is the approval gate, called before every tool call. Nil
	// means every tool call executes without asking.
	OnApproval func(ctx context.Context, req ApprovalRequest) ApprovalResult
	// OnAskUser handles validated ask_user calls (VB-11). It is excluded from
	// rules, approvals, doom-loop counting, and the step limit, and bounded by
	// QuestionCap (default tools.DefaultQuestionCap = 5).
	OnAskUser   func(ctx context.Context, req AskUserRequest) tools.ToolResult
	QuestionCap int
	OnEvent     func(Event)
	// OnUsage, when set, is called after every model call with the cumulative
	// usage of this turn. A non-nil error stops the loop immediately and is
	// returned from Run (the Force runtime uses it to hard-stop a run at the
	// token ceiling mid-turn).
	OnUsage func(usage Usage) error
	// Registry, when set, overrides the orchestrator's tool registry for this
	// run (the Force runtime passes a per-member clone with the Force tools
	// registered; nil uses the orchestrator's own registry).
	Registry *tools.Registry
	// Hooks runs the workspace's lifecycle hooks (hooks.json); nil disables
	// hooks for the run.
	Hooks *policy.HookSet
	// SessionID and RunID identify the run to hooks.
	SessionID string
	RunID     string
	// Prompt is the user's prompt passed to hooks; empty falls back to the
	// last user message in Messages.
	Prompt string
	// SessionStart fires the SessionStart hook at the start of the run (the
	// first invocation in a session).
	SessionStart bool
	// OnTurnStart, when set, is called once at the start of Run before any
	// hook or model call. The chat route uses it to capture the pre-turn
	// workspace snapshot so the turn can be reverted.
	OnTurnStart func(ctx context.Context)
	// ContextLimit enables pre-flight token estimation and compaction signaling
	// when > 0.
	ContextLimit int
	// AutoCompact runs Compact() automatically when estimated tokens reach
	// ContextLimit * AutoCompactRatio (default 0.85).
	AutoCompact bool
	// AutoCompactRatio overrides DefaultAutoCompactRatio when in (0, 1).
	AutoCompactRatio float64
	// TokenBudget is the per-session token ceiling (0 = unlimited). BudgetUsed
	// is the session's token total before this run; the warning/stop chunks are
	// measured against TokenBudget (vibe.md VB-8).
	TokenBudget int
	BudgetUsed  int
	// Fallback, when set, wraps the model client for this run with an
	// explicitly selected fallback provider/model (Phase 9 MR-2). Nil keeps
	// the single-model path unchanged.
	Fallback *FallbackConfig
	// Role, when set, marks this run as one model-role invocation (Phase 9
	// MR-4): role_start is emitted before any model call and role_end with the
	// outcome/change summary when Run returns. Empty keeps roles-off/Force
	// paths unchanged (no role events).
	Role             string
	RoleAttempt      int
	RoleBriefVersion int
	// OnModelCall, when set, receives one usage-only record per underlying
	// model call attempt (including failed and fallback calls). Never carries
	// prompt, response or tool text.
	OnModelCall ModelCallObserver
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
	// PrunedOutputs is the number of bulky old read-only tool outputs replaced
	// by tombstones before model calls during this run (G7).
	PrunedOutputs int
	// AutoCompacted reports whether the orchestrator compacted history mid-run.
	AutoCompacted bool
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

// Client exposes the model client the orchestrator streams through so other
// model-backed flows (/compact) share the same retry/SSE implementation.
func (o *Orchestrator) Client() LLMClient { return o.client }

// Run executes one agent turn: stream a completion, run any requested tools,
// feed the results back, and repeat until the model stops or MaxSteps is hit.
//
// Lifecycle hooks (req.Hooks, loaded from the workspace's hooks.json) fire in
// order: SessionStart once when req.SessionStart is set, PreInvocation and
// PostInvocation around every model call, PreToolUse before every tool call
// (it can block or rewrite the arguments before the approval gate sees them),
// PostToolUse after a tool has executed, and Stop when the run ends.
func (o *Orchestrator) Run(ctx context.Context, req RunRequest) (res RunResult, runErr error) {
	maxSteps := req.MaxSteps
	if maxSteps <= 0 && req.Profile != nil {
		maxSteps = req.Profile.MaxSteps
	}
	if maxSteps <= 0 {
		maxSteps = DefaultMaxSteps
	}
	emit := func(ev Event) {
		if req.OnEvent != nil {
			req.OnEvent(ev)
		}
	}

	roleAttempt := req.RoleAttempt
	if roleAttempt <= 0 {
		roleAttempt = 1
	}
	callRole := req.Role
	if callRole == "" {
		callRole = ModelRoleExecutor
	}

	// Phase 9 MR-4: role lifecycle events wrap the whole run (including early
	// budget stops and cancellation) so every role attempt is correlated by
	// run + attempt.
	if req.Role != "" {
		emit(Event{
			Type: "role_start", Role: req.Role, Attempt: roleAttempt,
			RoleBriefVersion: req.RoleBriefVersion,
		})
		defer func() {
			emit(Event{
				Type:             "role_end",
				Role:             req.Role,
				Attempt:          roleAttempt,
				RoleStatus:       RoleEndStatusFor(res, runErr, ctx),
				RoleFinishReason: res.FinishReason,
				RoleSummary:      SummarizeRunMessages(res.NewMessages),
				RoleChangedFiles: ChangedFilesFromMessages(res.NewMessages),
				RoleBriefVersion: req.RoleBriefVersion,
			})
		}()
	}

	// VB-8: per-session token budget — soft warning at 80%, hard stop at 100%.
	// The ceiling is measured on input + output tokens (matching sessions.total_tokens).
	budgetWarned := false
	budgetStopped := false
	checkBudget := func() bool {
		if req.TokenBudget <= 0 {
			return false
		}
		used := req.BudgetUsed + res.Usage.InputTokens + res.Usage.OutputTokens
		if !budgetWarned && float64(used) >= BudgetWarningRatio*float64(req.TokenBudget) {
			budgetWarned = true
			pct := int(float64(used) / float64(req.TokenBudget) * 100)
			emit(Event{Type: "budget", Budget: &BudgetEvent{
				Event:       "warning",
				TokensUsed:  used,
				TokenBudget: req.TokenBudget,
				Message: fmt.Sprintf("You have used %d of %d tokens (%d%% of this session's budget).",
					used, req.TokenBudget, pct),
			}})
		}
		if used >= req.TokenBudget {
			if !budgetStopped {
				budgetStopped = true
				emit(Event{Type: "budget", Budget: &BudgetEvent{
					Event:       "stopped",
					TokensUsed:  used,
					TokenBudget: req.TokenBudget,
					Message: fmt.Sprintf("This session reached its token budget (%d of %d tokens), so the run stopped. Raise the session token budget in Settings to continue.",
						used, req.TokenBudget),
				}})
			}
			return true
		}
		return false
	}
	if checkBudget() {
		res.FinishReason = FinishReasonBudgetExceeded
		return res, nil
	}

	prompt := req.Prompt
	if prompt == "" {
		for i := len(req.Messages) - 1; i >= 0; i-- {
			if req.Messages[i].Role == "user" {
				prompt = req.Messages[i].Content
				break
			}
		}
	}
	hookBase := policy.HookInput{
		SessionID:     req.SessionID,
		RunID:         req.RunID,
		WorkspaceRoot: req.WorkspaceRoot,
		Prompt:        prompt,
	}
	// Pre-turn snapshot capture happens before any hook or model call so the
	// snapshot reflects the state the turn started from.
	if req.OnTurnStart != nil {
		req.OnTurnStart(ctx)
	}
	if req.Hooks != nil {
		if req.SessionStart {
			req.Hooks.Run(ctx, policy.HookEventSessionStart, hookBase)
		}
		// Stop always fires when the run ends — completed, failed, aborted or
		// max_steps — even if the run context was cancelled.
		defer func() {
			stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), policy.MaxHookTimeout)
			defer cancel()
			status := res.FinishReason
			if runErr != nil {
				if ctx.Err() != nil {
					status = "aborted"
				} else {
					status = "error"
				}
			}
			if status == "" {
				status = "completed"
			}
			in := hookBase
			in.Status = status
			in.FinishReason = res.FinishReason
			in.Steps = res.Steps
			in.Usage = &policy.HookUsage{
				InputTokens:  res.Usage.InputTokens,
				OutputTokens: res.Usage.OutputTokens,
			}
			req.Hooks.Run(stopCtx, policy.HookEventStop, in)
		}()
	}

	msgs := make([]Message, 0, len(req.Messages)+4)
	if strings.TrimSpace(req.SystemPrompt) != "" {
		msgs = append(msgs, Message{Role: "system", Content: req.SystemPrompt})
	}
	msgs = append(msgs, req.Messages...)
	registry := o.registry
	if req.Registry != nil {
		registry = req.Registry
	}

	// Phase 9 MR-2: fallback wraps the model client at the LLM call boundary.
	// The wrapper is shared across steps of this run (breaker state lives in
	// the host-supplied ProviderBreaker); events emit with the current step.
	currentStep := 0
	client := o.client
	recordCall := func(rec ModelCallRecord) {
		if req.OnModelCall == nil {
			return
		}
		rec.SessionID = req.SessionID
		rec.ParentRunID = req.RunID
		rec.Role = callRole
		rec.Attempt = roleAttempt
		if rec.ProviderID == "" {
			rec.ProviderID = req.ProviderID
		}
		if rec.ModelID == "" {
			rec.ModelID = req.Model
		}
		req.OnModelCall(rec)
	}
	if req.Fallback != nil {
		fc := NewFallbackClient(o.client, *req.Fallback)
		fc.OnFallback = func(fe FallbackEvent) {
			copy := fe
			emit(Event{Type: "fallback", Step: currentStep, Fallback: &copy})
		}
		if req.OnModelCall != nil {
			fc.OnCall = recordCall
		}
		client = fc
	}

	questionCap := req.QuestionCap
	if questionCap <= 0 {
		questionCap = tools.DefaultQuestionCap
	}
	questionsAsked := 0
	for step := 1; step <= maxSteps; step++ {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		currentStep = step
		res.Steps = step
		emit(Event{Type: "step", Step: step})
		if req.Hooks != nil {
			in := hookBase
			in.Step = step
			req.Hooks.Run(ctx, policy.HookEventPreInvocation, in)
		}

		// G7: replace bulky old read-only tool outputs with tombstones before
		// every model call so long sessions stay inside the context window.
		// The persisted messages (res.NewMessages) keep the full outputs.
		prunedMsgs, pruneStats := PruneHistory(msgs, DefaultPruneOptions())
		msgs = prunedMsgs
		res.PrunedOutputs += pruneStats.Pruned

		// Pre-flight context budget check: estimate/count tokens and either
		// auto-compact or emit compact_recommended when crossing threshold.
		if req.ContextLimit > 0 {
			ratio := req.AutoCompactRatio
			if ratio <= 0 || ratio >= 1 {
				ratio = DefaultAutoCompactRatio
			}
			threshold := int(float64(req.ContextLimit) * ratio)
			estimated, _ := EstimateOrCountTokens(ctx, o.client, ChatRequest{
				BaseURL:         req.ProviderBaseURL,
				Protocol:        req.ProviderProtocol,
				APIKey:          req.APIKey,
				Model:           req.Model,
				ReasoningEffort: req.ReasoningEffort,
				Messages:        msgs,
				Tools:           req.Tools,
			})
			if threshold > 0 && estimated >= threshold {
				if req.AutoCompact && len(msgs) > 2 {
					compactCallID := ""
					if req.OnModelCall != nil {
						compactCallID = NewModelCallID()
					}
					compactRes, cerr := Compact(ctx, o.client, CompactRequest{
						BaseURL:         req.ProviderBaseURL,
						APIKey:          req.APIKey,
						Model:           req.Model,
						ReasoningEffort: req.ReasoningEffort,
						Messages:        msgs,
					})
					if req.OnModelCall != nil {
						in, out, cacheRead, cacheCreation := usageFields(compactRes.Usage)
						recordCall(ModelCallRecord{
							ID: compactCallID, ProviderID: req.ProviderID, ModelID: req.Model,
							Status: modelCallStatus(ctx, cerr), InputTokens: in, OutputTokens: out,
							CacheReadTokens: cacheRead, CacheCreationTokens: cacheCreation,
						})
					}
					if cerr == nil && strings.TrimSpace(compactRes.Summary) != "" {
						res.Usage.InputTokens += compactRes.Usage.InputTokens
						res.Usage.OutputTokens += compactRes.Usage.OutputTokens
						res.Usage.CacheReadTokens += compactRes.Usage.CacheReadTokens
						res.Usage.CacheCreationTokens += compactRes.Usage.CacheCreationTokens
						res.PrunedOutputs += compactRes.PrunedOutputs
						res.AutoCompacted = true
						var next []Message
						if len(msgs) > 0 && msgs[0].Role == "system" {
							next = append(next, msgs[0])
						}
						next = append(next, Message{Role: "user", Content: CompactSummaryMessage(compactRes.Summary)})
						if last := msgs[len(msgs)-1]; last.Role == "user" && last.Content != "" {
							next = append(next, last)
						}
						msgs = next
						emit(Event{
							Type:          "auto_compacted",
							Step:          step,
							Text:          compactRes.Summary,
							ContextTokens: estimated,
							ContextLimit:  req.ContextLimit,
						})
					} else {
						emit(Event{
							Type:          "compact_recommended",
							Step:          step,
							ContextTokens: estimated,
							ContextLimit:  req.ContextLimit,
						})
					}
				} else {
					emit(Event{
						Type:          "compact_recommended",
						Step:          step,
						ContextTokens: estimated,
						ContextLimit:  req.ContextLimit,
					})
				}
			}
		}

		seenToolCalls := make(map[int]bool)
		callID := ""
		directRecord := req.OnModelCall != nil && req.Fallback == nil
		if directRecord {
			callID = NewModelCallID()
		}
		chatRes, err := client.StreamChat(ctx, ChatRequest{
			BaseURL:         req.ProviderBaseURL,
			Protocol:        req.ProviderProtocol,
			ProviderID:      req.ProviderID,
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
			case EventCitationDelta:
				if se.Citation != nil {
					cit := *se.Citation
					emit(Event{Type: "citation", Citation: &cit, Step: step})
				}
			case EventToolCallDelta:
				if !seenToolCalls[se.Index] {
					seenToolCalls[se.Index] = true
					emit(Event{Type: "tool_call_start", ToolCallID: se.ID, ToolName: se.Name, Step: step})
				}
				emit(Event{Type: "tool_call_delta", ToolCallID: se.ID, ToolName: se.Name, Arguments: se.ArgumentsDelta, Step: step})
			}
		})
		if directRecord {
			in, out, cacheRead, cacheCreation := usageFields(chatRes.Usage)
			recordCall(ModelCallRecord{
				ID: callID, ProviderID: req.ProviderID, ModelID: req.Model,
				Status: modelCallStatus(ctx, err), InputTokens: in, OutputTokens: out,
				CacheReadTokens: cacheRead, CacheCreationTokens: cacheCreation,
			})
		}
		res.Usage.InputTokens += chatRes.Usage.InputTokens
		res.Usage.OutputTokens += chatRes.Usage.OutputTokens
		res.Usage.CacheReadTokens += chatRes.Usage.CacheReadTokens
		res.Usage.CacheCreationTokens += chatRes.Usage.CacheCreationTokens
		if chatRes.Usage.InputTokens+chatRes.Usage.OutputTokens > 0 {
			res.ContextTokens = chatRes.Usage.InputTokens + chatRes.Usage.OutputTokens
		}
		if err != nil {
			return res, err
		}
		if req.OnUsage != nil {
			if uerr := req.OnUsage(res.Usage); uerr != nil {
				return res, uerr
			}
		}
		budgetHit := checkBudget()
		if req.Hooks != nil {
			in := hookBase
			in.Step = step
			in.Text = chatRes.Content
			in.FinishReason = chatRes.FinishReason
			in.Usage = &policy.HookUsage{
				InputTokens:  chatRes.Usage.InputTokens,
				OutputTokens: chatRes.Usage.OutputTokens,
			}
			for _, tc := range chatRes.ToolCalls {
				in.ToolCalls = append(in.ToolCalls, policy.HookToolCall{ID: tc.ID, Name: tc.Function.Name})
			}
			req.Hooks.Run(ctx, policy.HookEventPostInvocation, in)
		}

		assistant := Message{
			Role:              "assistant",
			Content:           chatRes.Content,
			ToolCalls:         chatRes.ToolCalls,
			Thinking:          chatRes.Reasoning,
			ThinkingSignature: chatRes.ThinkingSignature,
		}
		if budgetHit {
			// Hard stop: never start new tool calls after the budget is hit.
			assistant.ToolCalls = nil
			if strings.TrimSpace(assistant.Content) != "" || strings.TrimSpace(assistant.Thinking) != "" {
				msgs = append(msgs, assistant)
				res.NewMessages = append(res.NewMessages, assistant)
			}
			res.FinishReason = FinishReasonBudgetExceeded
			return res, nil
		}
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

		for i := range chatRes.ToolCalls {
			// Pointer so a PreToolUse rewrite updates the tool call shared with
			// the assistant message (and thus the conversation history).
			tc := &chatRes.ToolCalls[i]
			var tr tools.ToolResult
			started := time.Now()
			approvalStatus := "not_required"
			approved := true
			executed := false
			hookBlocked := false
			stopRun := false
			// VB-11: ask_user is allowed in every permission mode (including Plan
			// and read-only), excluded from rules/approvals/doom-loop/step limit,
			// and bounded only by the per-run question cap.
			if tc.Function.Name == "ask_user" {
				qs, verr := tools.ValidateAskUserArgs(json.RawMessage(tc.Function.Arguments))
				switch {
				case verr != nil:
					tr = tools.ToolResult{OK: false, Output: verr.Error()}
				case questionsAsked >= questionCap:
					tr = tools.ToolResult{
						OK:     false,
						Output: fmt.Sprintf("Question limit reached for this run (%d). Continue using recommended options and state what you chose.", questionCap),
					}
				case req.OnAskUser == nil:
					tr = tools.ToolResult{OK: false, Output: "ask_user is unavailable in this execution context"}
				default:
					questionsAsked++
					// Exclude ask_user pauses from the turn's step limit.
					if len(chatRes.ToolCalls) == 1 {
						maxSteps++
					}
					tr = req.OnAskUser(ctx, AskUserRequest{
						ToolCallID: tc.ID,
						Questions:  qs,
					})
					executed = true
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
					ApprovalStatus: "not_required",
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
				continue
			}
			// PreToolUse hooks run before the approval gate: a block stops the
			// call outright, and a rewrite replaces the arguments the policy
			// and the tool see (so a hook cannot smuggle unapproved arguments
			// past the gate).
			if req.Hooks != nil {
				in := hookBase
				in.Step = step
				in.ToolName = tc.Function.Name
				in.ToolCallID = tc.ID
				in.ToolInput = rawArgsObject(tc.Function.Arguments)
				verdict := req.Hooks.Run(ctx, policy.HookEventPreToolUse, in)
				switch {
				case verdict.Block:
					hookBlocked = true
					approved = false
					tr = tools.ToolResult{OK: false, Output: verdict.Reason, Blocked: policy.HookBlockedReason}
				case len(verdict.Rewrite) > 0:
					tc.Function.Arguments = string(verdict.Rewrite)
				}
			}
			if !hookBlocked && req.OnApproval != nil {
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
					if result.StopRun {
						stopRun = true
					}
				}
			}
			if approved {
				if registry == nil {
					tr = tools.ToolResult{OK: false, Output: "tool registry unavailable"}
				} else {
					args := json.RawMessage(tc.Function.Arguments)
					tr = registry.Execute(ctx, tc.Function.Name, req.WorkspaceRoot, args)
					executed = true
				}
			}
			if req.Hooks != nil && executed {
				in := hookBase
				in.Step = step
				in.ToolName = tc.Function.Name
				in.ToolCallID = tc.ID
				in.ToolInput = rawArgsObject(tc.Function.Arguments)
				in.ToolOutput = &policy.HookToolOutput{
					OK:           tr.OK,
					Blocked:      tr.Blocked,
					Output:       tr.Output,
					Truncated:    tr.Truncated,
					ExitCode:     tr.ExitCode,
					SandboxLayer: tr.SandboxLayer,
				}
				req.Hooks.Run(ctx, policy.HookEventPostToolUse, in)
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
			if stopRun {
				// The user stopped a doomed loop: close out any sibling tool
				// calls from this same model step so history stays coherent,
				// then end the turn cleanly.
				for j := i + 1; j < len(chatRes.ToolCalls); j++ {
					rest := chatRes.ToolCalls[j]
					restResult := tools.ToolResult{OK: false, Output: "Run stopped by the user", Blocked: "doom_loop"}
					okRest := false
					emit(Event{
						Type: "tool_result", ToolCallID: rest.ID, ToolName: rest.Function.Name,
						Arguments: rest.Function.Arguments, Output: restResult.Output, OK: &okRest,
						Blocked: restResult.Blocked, ApprovalStatus: "denied", Step: step,
					})
					restMsg := Message{Role: "tool", ToolCallID: rest.ID, Content: toolMessageContent(rest.Function.Name, restResult)}
					msgs = append(msgs, restMsg)
					res.NewMessages = append(res.NewMessages, restMsg)
				}
				res.FinishReason = FinishReasonStopped
				return res, nil
			}
		}
	}

	res.FinishReason = FinishReasonMaxSteps
	return res, nil
}

// TextAttachment is one resolved text attachment for a user message.
type TextAttachment struct {
	Name      string
	MediaType string
	Text      string
	Truncated bool
}

// UserContentWithAttachments appends each text attachment to the prompt in a
// clearly delimited block so the model can attribute content to its file.
func UserContentWithAttachments(prompt string, attachments []TextAttachment) string {
	if len(attachments) == 0 {
		return prompt
	}
	var b strings.Builder
	b.WriteString(prompt)
	for _, a := range attachments {
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "--- Attachment: %s (%s) ---\n%s", a.Name, a.MediaType, a.Text)
		if a.Truncated {
			b.WriteString("\n[attachment truncated at 100000 characters]")
		}
		fmt.Fprintf(&b, "\n--- End attachment: %s ---", a.Name)
	}
	return b.String()
}

// rawArgsObject returns tool arguments as a JSON object for hook input,
// substituting {} for empty, invalid or non-object arguments.
func rawArgsObject(args string) json.RawMessage {
	trimmed := strings.TrimSpace(args)
	if trimmed == "" || trimmed[0] != '{' || !json.Valid([]byte(trimmed)) {
		return json.RawMessage("{}")
	}
	return json.RawMessage(trimmed)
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
