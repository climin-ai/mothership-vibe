package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

// Phase 9 MR-3 — produce a validated planning Brief (HARDENING.md §B.3/B.4).
//
// The Orchestrator role runs the existing agent loop with only read-only
// workspace tools, at most six turns, and no hooks/snapshots/approvals. Its
// JSON output is parsed and validated strictly in Go; invalid output gets one
// repair call, and if that still fails the turn discloses the raw-prompt path
// with evaluation unavailable. Questions and optional Brief review pause the
// turn before any execution.

const plannerMaxSteps = 6

// plannerReadOnlyTools are the only tools the planning Orchestrator may use.
// Shell, write_file and web_fetch are intentionally excluded (B.9).
var plannerReadOnlyTools = []string{"list_files", "read_file", "search_code", "git_diff"}

type plannerOutcome struct {
	Event          agent.BriefEvent
	Pause          bool
	FinishReason   string
	Usage          agent.Usage
	ContextTokens  int
	FallbackEvents []agent.FallbackEvent
}

func addPlannerUsage(dst *agent.Usage, src agent.Usage) {
	dst.InputTokens += src.InputTokens
	dst.OutputTokens += src.OutputTokens
	dst.CacheReadTokens += src.CacheReadTokens
	dst.CacheCreationTokens += src.CacheCreationTokens
}

func plannerReadOnlyApproval(allow map[string]bool) func(context.Context, agent.ApprovalRequest) agent.ApprovalResult {
	return func(_ context.Context, req agent.ApprovalRequest) agent.ApprovalResult {
		if allow[req.ToolName] {
			return agent.ApprovalResult{Approved: true, ApprovalStatus: "not_required"}
		}
		return agent.ApprovalResult{
			Approved:       false,
			ApprovalStatus: "not_required",
			Blocked:        "read_only",
			Reason:         "The planning Orchestrator is read-only; " + req.ToolName + " is not available.",
		}
	}
}

// plannerHistory keeps the conversation context the planner needs (user and
// assistant text) and drops tool traffic and inline images; planning gets
// scoped read-only context through its tools instead.
func plannerHistory(history []agent.Message) []agent.Message {
	out := make([]agent.Message, 0, len(history))
	for _, m := range history {
		switch m.Role {
		case "user":
			out = append(out, agent.Message{Role: "user", Content: m.Content})
		case "assistant":
			if len(m.ToolCalls) > 0 || strings.TrimSpace(m.Content) == "" {
				continue
			}
			out = append(out, agent.Message{Role: "assistant", Content: m.Content})
		}
	}
	return out
}

// latestStoredBrief scans stored messages for the newest validated Brief so a
// follow-up planning turn reuses it as context.
func latestStoredBrief(stored []db.Message) *agent.Brief {
	for i := len(stored) - 1; i >= 0; i-- {
		m := stored[i]
		if m.Role != "assistant" || m.PartsJSON == nil || strings.TrimSpace(*m.PartsJSON) == "" {
			continue
		}
		var parts []storedPart
		if json.Unmarshal([]byte(*m.PartsJSON), &parts) != nil {
			continue
		}
		for _, p := range parts {
			if p.Type != "data-brief" || len(p.Data) == 0 {
				continue
			}
			var ev agent.BriefEvent
			if json.Unmarshal(p.Data, &ev) != nil {
				continue
			}
			if ev.Brief != nil && ev.Brief.Version > 0 && strings.TrimSpace(ev.Brief.Goal) != "" &&
				(ev.Status == agent.BriefStatusReady || ev.Status == agent.BriefStatusQuestions || ev.Status == agent.BriefStatusReview) {
				return ev.Brief
			}
		}
	}
	return nil
}

// latestStoredReport scans stored messages for the newest executor change
// summary (data-report marker) so follow-up planning gets the previous report.
func latestStoredReport(stored []db.Message) *agent.ChangeSummary {
	for i := len(stored) - 1; i >= 0; i-- {
		m := stored[i]
		if m.Role != "assistant" || m.PartsJSON == nil || strings.TrimSpace(*m.PartsJSON) == "" {
			continue
		}
		var parts []storedPart
		if json.Unmarshal([]byte(*m.PartsJSON), &parts) != nil {
			continue
		}
		for _, p := range parts {
			if p.Type != "data-report" || len(p.Data) == 0 {
				continue
			}
			var report agent.ChangeSummary
			if json.Unmarshal(p.Data, &report) == nil && strings.TrimSpace(report.RunID) != "" {
				return &report
			}
		}
	}
	return nil
}

func (h *ChatHandler) resolveOrchestratorModel(ctx context.Context, assignment *agent.ModelRoleAssignment, defaultEffort string) (*db.Provider, string, string, int, error) {
	if assignment == nil || !assignment.IsComplete() {
		return nil, "", "", 0, errors.New("orchestrator role is not configured")
	}
	if h.deps.Queries == nil || h.deps.Secrets == nil || !h.deps.Secrets.Available() {
		return nil, "", "", 0, errors.New("keyring unavailable")
	}
	provider, err := h.deps.Queries.GetProvider(ctx, assignment.ProviderID)
	if err != nil || provider == nil {
		return nil, "", "", 0, errors.New("orchestrator provider not found")
	}
	if provider.APIKeyEncrypted == nil || strings.TrimSpace(*provider.APIKeyEncrypted) == "" {
		return nil, "", "", 0, errors.New("orchestrator provider has no API key")
	}
	apiKey, derr := h.deps.Secrets.Decrypt(*provider.APIKeyEncrypted)
	if derr != nil {
		return nil, "", "", 0, errors.New("orchestrator provider key could not be decrypted")
	}
	_, effort := h.modelControls(ctx, provider, assignment.ModelID, defaultEffort)
	contextLimit := 0
	if ptr := h.resolveContextLimit(provider.ID, assignment.ModelID); ptr != nil {
		contextLimit = *ptr
	}
	return provider, apiKey, effort, contextLimit, nil
}

// producePlanningBrief runs the read-only planning stage (initial attempt plus
// one format repair). A provider/cancellation error is returned to fail the
// turn; invalid output after repair becomes a raw-prompt fallback outcome.
func (h *ChatHandler) producePlanningBrief(
	ctx context.Context,
	session *db.Session,
	roles *agent.ModelRoles,
	workspaceRoot, workspaceName, mode, effort, promptText, runID string,
	history []agent.Message,
	briefReview bool,
	emitter *agent.Emitter,
) (plannerOutcome, error) {
	if h.deps.Orchestrator == nil || roles == nil || roles.Orchestrator == nil {
		return rawPromptOutcome(runID, "Planning is unavailable for this turn; continuing with the original request. Evaluation is unavailable."), nil
	}
	previousBrief := (*agent.Brief)(nil)
	var previousReport *agent.ChangeSummary
	if stored, lerr := h.loadAllMessages(ctx, session.ID); lerr == nil {
		previousBrief = latestStoredBrief(stored)
		previousReport = latestStoredReport(stored)
	} else {
		slog.Warn("planner could not load prior messages", "session", session.ID, "error", lerr)
	}
	provider, apiKey, plannerEffort, contextLimit, rerr := h.resolveOrchestratorModel(ctx, roles.Orchestrator, effort)
	if rerr != nil {
		slog.Warn("planner model unavailable; continuing with raw prompt", "session", session.ID, "provider", roles.Orchestrator.ProviderID, "error", rerr)
		return rawPromptOutcome(runID, "The planning model is unavailable; continuing with the original request without a Brief. Evaluation is unavailable for this turn."), nil
	}

	verified := roles.Verifier != nil && roles.Judge != nil
	systemPrompt := agent.BuildPlannerSystemPrompt(agent.PlannerPromptOptions{
		WorkspacePath:  workspaceRoot,
		WorkspaceName:  workspaceName,
		Mode:           mode,
		Verified:       verified,
		PreviousBrief:  previousBrief,
		PreviousReport: previousReport,
	})
	baseMessages := plannerHistory(history)
	allow := make(map[string]bool, len(plannerReadOnlyTools))
	for _, name := range plannerReadOnlyTools {
		allow[name] = true
	}
	onApproval := plannerReadOnlyApproval(allow)
	fallbackConfig := h.resolveFallbackConfigFor(ctx, roles.Fallback, agent.ModelRoleOrchestrator, provider.ID, contextLimit)
	outcome := plannerOutcome{}
	onEvent := func(ev agent.Event) {
		switch ev.Type {
		case "fallback":
			if ev.Fallback != nil {
				outcome.FallbackEvents = append(outcome.FallbackEvents, *ev.Fallback)
				emitter.DataFallback(fallbackEventPayload(runID, ev.Step, ev.Fallback))
			}
		case "role_start":
			emitter.RoleStart(roleStartPayload(runID, &ev))
		case "role_end":
			emitter.RoleEnd(roleEndPayload(runID, &ev))
		}
	}
	toolSpecs := agent.DefaultToolSpecs(plannerReadOnlyTools)
	runPlanner := func(messages []agent.Message, maxSteps, attempt int) (agent.RunResult, error) {
		return h.deps.Orchestrator.Run(ctx, agent.RunRequest{
			ProviderBaseURL:  provider.BaseURL,
			ProviderProtocol: provider.Protocol,
			ProviderID:       provider.ID,
			APIKey:           apiKey,
			Model:            roles.Orchestrator.ModelID,
			ReasoningEffort:  plannerEffort,
			SystemPrompt:     systemPrompt,
			Messages:         messages,
			WorkspaceRoot:    workspaceRoot,
			Tools:            toolSpecs,
			MaxSteps:         maxSteps,
			OnApproval:       onApproval,
			SessionID:        session.ID,
			RunID:            runID,
			Prompt:           promptText,
			OnEvent:          onEvent,
			Fallback:         fallbackConfig,
			Role:             agent.ModelRoleOrchestrator,
			RoleAttempt:      attempt,
			OnModelCall:      h.recordModelCall,
		})
	}

	addUsage := func(res agent.RunResult) {
		addPlannerUsage(&outcome.Usage, res.Usage)
		if res.ContextTokens > 0 {
			outcome.ContextTokens = res.ContextTokens
		}
	}

	res, err := runPlanner(baseMessages, plannerMaxSteps, 1)
	addUsage(res)
	if err != nil {
		return outcome, err
	}
	validateOpts := agent.BriefValidationOptions{WorkspaceRoot: workspaceRoot, Verified: verified}
	brief, verr := agent.ParseBrief(lastAssistantText(res.NewMessages), validateOpts)
	if verr != nil {
		// One format repair: include the planner's invalid turn and the
		// validation error, then require a single corrected JSON response.
		repairMessages := append([]agent.Message{}, baseMessages...)
		repairMessages = append(repairMessages, res.NewMessages...)
		repairMessages = append(repairMessages, agent.Message{
			Role: "user",
			Content: fmt.Sprintf("Your previous planning Brief output was invalid: %s\nReply with only the corrected Brief JSON object, no markdown fences and no extra text.",
				verr.Error()),
		})
		res2, rerr := runPlanner(repairMessages, 1, 2)
		addUsage(res2)
		if rerr != nil {
			return outcome, rerr
		}
		brief, verr = agent.ParseBrief(lastAssistantText(res2.NewMessages), validateOpts)
		if verr != nil {
			raw := rawPromptOutcomeWithUsage(runID,
				"The planning model could not produce a valid Brief after one repair attempt. Continuing with the original request without a Brief; evaluation is unavailable for this turn.",
				outcome.Usage, outcome.ContextTokens)
			raw.FallbackEvents = outcome.FallbackEvents
			return raw, nil
		}
	}

	// Go binds the frozen revision: first accepted Brief is revision 1; each
	// accepted follow-up Brief increments it, invalidating earlier results.
	// MR-12: a changed objective requires a strictly newer version, and the
	// ready/dispatched version is frozen before execution starts.
	if previousBrief == nil {
		brief.Version = 1
	} else {
		brief.Version = previousBrief.Version + 1
	}
	if rerr := agent.ValidateBriefRevision(previousBrief, brief); rerr != nil {
		return outcome, rerr
	}
	status := agent.BriefStatusReady
	pause := false
	finishReason := ""
	message := ""
	if brief.HasQuestions() {
		status = agent.BriefStatusQuestions
		pause = true
		finishReason = "questions"
	} else if briefReview {
		status = agent.BriefStatusReview
		pause = true
		finishReason = "review"
		message = "The planning Brief is ready for review before execution."
	}
	frozen, ferr := agent.FreezeBrief(brief)
	if ferr != nil {
		return outcome, ferr
	}
	if !pause {
		brief = frozen.Brief
	}
	outcome.Event = agent.BriefEvent{
		RunID:               runID,
		Status:              status,
		Brief:               brief,
		EvaluationAvailable: verified,
		Message:             message,
		Frozen:              !pause,
		ObjectiveHash:       frozen.ObjectiveHash,
	}
	outcome.Pause = pause
	outcome.FinishReason = finishReason
	return outcome, nil
}

func rawPromptOutcome(runID, message string) plannerOutcome {
	return rawPromptOutcomeWithUsage(runID, message, agent.Usage{}, 0)
}

func rawPromptOutcomeWithUsage(runID, message string, usage agent.Usage, contextTokens int) plannerOutcome {
	return plannerOutcome{
		Event: agent.BriefEvent{
			RunID:               runID,
			Status:              agent.BriefStatusRawPrompt,
			Brief:               nil,
			EvaluationAvailable: false,
			Message:             message,
		},
		Usage:         usage,
		ContextTokens: contextTokens,
	}
}
