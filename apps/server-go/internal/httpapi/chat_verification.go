package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/policy"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

// Phase 9 MR-11/13/14 — Code turn verification, independent judgment and
// bounded correction. The executor has finished; checks run in a disposable
// copy of the workspace, then the read-only Judge assesses the same candidate.
type codePhase9Result struct {
	Evidence    *agent.VerificationReport
	Evaluation  *agent.EvaluationReport
	Candidate   agent.CandidateIdentity
	Corrections *services.ReportCorrections
}

type codePhase9Input struct {
	Session          *db.Session
	Workspace        *db.Workspace
	WorkspaceRoot    string
	RunID            string
	Prompt           string
	Brief            *agent.Brief
	Roles            *agent.ModelRoles
	Policy           policy.Config
	Mode             policy.PermissionMode
	Provider         *db.Provider
	APIKey           string
	ModelID          string
	SystemPrompt     string
	Effort           string
	Fallback         *agent.FallbackConfig
	MaxSteps         int
	ContextLimit     int
	AutoCompact      bool
	AutoCompactRatio float64
	Hooks            *policy.HookSet
	OnApproval       func(context.Context, agent.ApprovalRequest) agent.ApprovalResult
	OnAskUser        func(context.Context, agent.AskUserRequest) tools.ToolResult
	QuestionCap      int
	TokenBudget      int
	OnEvent          func(agent.Event)
	ToolSpecs        []agent.ToolSpec
	Emitter          *agent.Emitter
	History          []agent.Message
	Result           *agent.RunResult
	OnModelCall      agent.ModelCallObserver
}

// runCodePhase9 verifies the workspace candidate, asks the Judge to assess the
// frozen criteria and runs the shared bounded correction loop. Expected
// verification/judgment gaps become explicit report data rather than failing
// the original executor turn.
func (h *ChatHandler) runCodePhase9(ctx context.Context, in codePhase9Input) *codePhase9Result {
	if in.Session == nil || in.Workspace == nil || in.Brief == nil || in.Roles == nil ||
		in.Roles.Verifier == nil || in.Roles.Judge == nil || h.deps.Orchestrator == nil {
		return nil
	}
	out := &codePhase9Result{}
	evidence, err := h.verifyCodeCandidate(ctx, in, 1)
	if err != nil {
		slog.Warn("code verification could not run", "session", in.Session.ID, "run", in.RunID, "error", err)
		return out
	}
	out.Evidence = evidence
	out.Candidate = evidence.Candidate
	if in.Emitter != nil {
		in.Emitter.DataVerification(evidence)
	}

	judgeProvider, judgeKey, judgeEffort, judgeContextLimit, jerr := h.resolveOrchestratorModel(ctx, in.Roles.Judge, in.Effort)
	var judgeFallback *agent.FallbackConfig
	if jerr == nil {
		judgeFallback = h.resolveFallbackConfigFor(ctx, in.Roles.Fallback, agent.ModelRoleJudge, judgeProvider.ID, judgeContextLimit)
	} else {
		slog.Warn("Judge model unavailable", "session", in.Session.ID, "run", in.RunID, "error", jerr)
	}

	diffInfo, diffErr := h.workspaceCandidateDiff(ctx, in.Workspace)
	if diffErr != nil {
		slog.Warn("candidate diff unavailable for Judge", "session", in.Session.ID, "run", in.RunID, "error", diffErr)
	}
	if jerr == nil && shouldJudge(evidence) {
		evaluation, jerr := h.judgeCodeCandidate(ctx, in, judgeProvider, judgeKey, judgeEffort, judgeFallback, evidence, diffInfo.Text, 1)
		if jerr != nil {
			slog.Warn("independent Judge failed", "session", in.Session.ID, "run", in.RunID, "error", jerr)
		} else if evaluation != nil {
			out.Evaluation = evaluation
			if in.Emitter != nil {
				in.Emitter.DataEvaluation(evaluation)
			}
		}
	}
	if out.Evaluation == nil {
		return out
	}

	store := services.NewCorrectionStore(h.deps.Queries)
	messages := append(append([]agent.Message{}, in.History...), in.Result.NewMessages...)
	correction, loopErr := agent.RunCorrectionLoop(ctx, store, agent.CorrectionLoopRequest{
		ParentRunID: in.RunID,
		Brief:       in.Brief,
		Evaluation:  out.Evaluation,
		Evidence:    out.Evidence,
		Candidate:   out.Candidate,
		OnEvent: func(ev agent.CorrectionEvent) {
			if in.Emitter != nil {
				in.Emitter.DataCorrection(ev)
			}
		},
		Dispatch: func(ctx context.Context, round agent.CorrectionRound) error {
			prompt := buildExecutorCorrectionPrompt(round.Findings)
			runMessages := append(append([]agent.Message{}, messages...), agent.Message{Role: "user", Content: prompt})
			attempt := round.Attempt + 1
			budgetUsed := in.Session.TotalTokens + in.Result.Usage.InputTokens + in.Result.Usage.OutputTokens
			corrRes, corrErr := h.deps.Orchestrator.Run(ctx, agent.RunRequest{
				ProviderBaseURL:  in.Provider.BaseURL,
				ProviderProtocol: in.Provider.Protocol,
				ProviderID:       in.Provider.ID,
				APIKey:           in.APIKey,
				Model:            in.ModelID,
				ReasoningEffort:  in.Effort,
				SystemPrompt:     in.SystemPrompt,
				Messages:         runMessages,
				WorkspaceRoot:    in.WorkspaceRoot,
				Tools:            in.ToolSpecs,
				MaxSteps:         in.MaxSteps,
				ContextLimit:     in.ContextLimit,
				AutoCompact:      in.AutoCompact,
				AutoCompactRatio: in.AutoCompactRatio,
				OnApproval:       in.OnApproval,
				OnAskUser:        in.OnAskUser,
				QuestionCap:      in.QuestionCap,
				Hooks:            in.Hooks,
				SessionID:        in.Session.ID,
				RunID:            in.RunID,
				Prompt:           prompt,
				OnEvent:          in.OnEvent,
				TokenBudget:      in.TokenBudget,
				BudgetUsed:       budgetUsed,
				Fallback:         in.Fallback,
				OnModelCall:      in.OnModelCall,
				Role:             agent.ModelRoleExecutor,
				RoleAttempt:      attempt,
				RoleBriefVersion: in.Brief.Version,
			})
			// Preserve the executor system prompt: the correction run uses the
			// same prompt that was active for the original executor call.
			if err := corrErr; err != nil {
				return err
			}
			in.Result.Usage.InputTokens += corrRes.Usage.InputTokens
			in.Result.Usage.OutputTokens += corrRes.Usage.OutputTokens
			in.Result.Usage.CacheReadTokens += corrRes.Usage.CacheReadTokens
			in.Result.Usage.CacheCreationTokens += corrRes.Usage.CacheCreationTokens
			if corrRes.ContextTokens > 0 {
				in.Result.ContextTokens = corrRes.ContextTokens
			}
			in.Result.NewMessages = append(in.Result.NewMessages, corrRes.NewMessages...)
			messages = append(messages, corrRes.NewMessages...)
			return nil
		},
		Observe: func(ctx context.Context, round agent.CorrectionRound) (*agent.CorrectionObservation, error) {
			attempt := round.Attempt + 1
			evidence, verr := h.verifyCodeCandidate(ctx, in, attempt)
			if verr != nil {
				return nil, verr
			}
			if in.Emitter != nil {
				in.Emitter.DataVerification(evidence)
			}
			diffInfo, derr := h.workspaceCandidateDiff(ctx, in.Workspace)
			if derr != nil {
				return nil, derr
			}
			if jerr != nil {
				return nil, jerr
			}
			if !shouldJudge(evidence) {
				return nil, correctionBlockedError(evidence)
			}
			evaluation, jerr := h.judgeCodeCandidate(ctx, in, judgeProvider, judgeKey, judgeEffort, judgeFallback, evidence, diffInfo.Text, attempt)
			if jerr != nil {
				return nil, jerr
			}
			if in.Emitter != nil && evaluation != nil {
				in.Emitter.DataEvaluation(evaluation)
			}
			return &agent.CorrectionObservation{Candidate: evidence.Candidate, Evidence: evidence, Evaluation: evaluation}, nil
		},
	})
	if loopErr != nil {
		slog.Warn("bounded correction loop ended with an error", "session", in.Session.ID, "run", in.RunID, "error", loopErr)
	}
	if correction != nil {
		out.Evidence = correction.Evidence
		out.Evaluation = correction.Evaluation
		out.Candidate = correction.Candidate
		out.Corrections = &services.ReportCorrections{
			Limit: correction.State.Limit, Used: correction.State.Used, Remaining: correction.State.Remaining,
			Verdict: correction.State.Verdict, StopReason: correction.State.StopReason, Events: correction.Events,
		}
	}
	return out
}

func shouldJudge(evidence *agent.VerificationReport) bool {
	if evidence == nil {
		return false
	}
	switch evidence.Status {
	case agent.VerificationStatusPassed, agent.VerificationStatusFailed:
		return true
	default:
		return false
	}
}

func correctionBlockedError(evidence *agent.VerificationReport) error {
	if evidence == nil {
		return agent.ErrCorrectionUnsafeAction
	}
	if evidence.Status == agent.VerificationStatusIncomplete || evidence.Status == agent.VerificationStatusConflict {
		return agent.ErrCorrectionIncomplete
	}
	if evidence.Status == agent.VerificationStatusCancelled {
		return context.Canceled
	}
	joined := strings.ToLower(evidence.Reason)
	for _, check := range evidence.Checks {
		if check.Status == agent.EvidenceStatusDenied {
			joined += " " + strings.ToLower(check.Reason) + " " + strings.ToLower(check.Output)
		}
	}
	if strings.Contains(joined, "approval") || strings.Contains(joined, "permission") {
		return agent.ErrCorrectionMissingApproval
	}
	return agent.ErrCorrectionPolicyDenied
}

func (h *ChatHandler) verifyCodeCandidate(ctx context.Context, in codePhase9Input, attempt int) (*agent.VerificationReport, error) {
	prepared, err := agent.PrepareWorkspaceCandidate(ctx, in.Workspace.ID, in.WorkspaceRoot)
	if err != nil {
		return nil, err
	}
	vreq := agent.VerificationRequest{
		RunID: in.RunID, SessionID: in.Session.ID, Attempt: attempt, Brief: in.Brief,
		Prepared: prepared, Policy: in.Policy, Mode: in.Mode,
		Rules: h.deps.Rules, Grants: h.sessionGrants(ctx, in.Session.ID),
		Registry: h.deps.Registry,
	}
	if h.deps.Settings != nil {
		vreq.SandboxMode = h.deps.Settings.Snapshot().SandboxMode
	}
	vreq.OnApproval = h.verificationApproval(in)
	return agent.VerifyCandidate(ctx, vreq)
}

func (h *ChatHandler) verificationApproval(in codePhase9Input) func(context.Context, agent.ApprovalRequest) agent.ApprovalResult {
	return func(ctx context.Context, call agent.ApprovalRequest) agent.ApprovalResult {
		resource, callPath := policyCall(call.ToolName, call.Arguments, in.WorkspaceRoot)
		decision := policy.Evaluate(in.Policy, policy.Request{
			Mode: in.Mode, Tool: call.ToolName, Resource: resource, Path: callPath,
			Workspace: in.WorkspaceRoot, Rules: h.deps.Rules, Grants: h.sessionGrants(ctx, in.Session.ID),
		})
		switch decision.Effect {
		case policy.EffectDeny:
			return agent.ApprovalResult{Approved: false, ApprovalStatus: "not_required", Blocked: decision.Blocked, Reason: decision.Reason}
		case policy.EffectAsk:
			approval, decisionCh := h.deps.Approvals.RequestForCall(
				in.RunID, in.Session.ID, call.ToolCallID, call.ToolName, in.Mode, resource, decision.Reason,
			)
			if in.Emitter != nil {
				argsPayload := json.RawMessage(call.Arguments)
				if !json.Valid(argsPayload) {
					argsPayload = json.RawMessage("{}")
				}
				in.Emitter.DataApproval(map[string]any{
					"run_id": in.RunID, "tool_call_id": call.ToolCallID, "tool_name": call.ToolName,
					"args": argsPayload, "reason": decision.Reason,
					"risk":             policy.RiskFor(call.ToolName, decision.Rule),
					"plain_reason":     policy.PlainReason(decision.Rule, decision.Source),
					"resource_pattern": approval.Pattern,
				})
			}
			select {
			case d, ok := <-decisionCh:
				if ok && d == policy.DecisionApprove {
					return agent.ApprovalResult{Approved: true, ApprovalStatus: "approved"}
				}
				return agent.ApprovalResult{Approved: false, ApprovalStatus: "denied", Blocked: "approval_required", Reason: "Approval denied by the user"}
			case <-ctx.Done():
				h.deps.Approvals.DiscardRun(in.RunID)
				return agent.ApprovalResult{Approved: false, ApprovalStatus: "denied", Blocked: "approval_required", Reason: "Run aborted while waiting for approval"}
			}
		default:
			return agent.ApprovalResult{Approved: true, ApprovalStatus: "not_required"}
		}
	}
}

func (h *ChatHandler) judgeCodeCandidate(ctx context.Context, in codePhase9Input, provider *db.Provider, apiKey, effort string, fallback *agent.FallbackConfig, evidence *agent.VerificationReport, diffText string, attempt int) (*agent.EvaluationReport, error) {
	return agent.RunJudge(ctx, agent.JudgeRunRequest{
		EvaluationRequest: agent.EvaluationRequest{
			RunID: in.RunID, Attempt: attempt, OriginalRequest: in.Prompt,
			Brief: in.Brief, Candidate: evidence.Candidate, CandidateDiff: diffText, Evidence: evidence,
		},
		Orchestrator:     h.deps.Orchestrator,
		ProviderBaseURL:  provider.BaseURL,
		ProviderProtocol: provider.Protocol,
		ProviderID:       provider.ID,
		APIKey:           apiKey,
		Model:            in.Roles.Judge.ModelID,
		ReasoningEffort:  effort,
		Fallback:         fallback,
		SessionID:        in.Session.ID,
		OnModelCall:      in.OnModelCall,
		OnEvent:          in.OnEvent,
	})
}

func buildExecutorCorrectionPrompt(findings []agent.ActionableFinding) string {
	var b strings.Builder
	b.WriteString("Correction round for the executor. Fix ONLY the actionable findings below in the workspace, using the existing tools and policy. Do not replay prior tool calls or repeat side effects that already succeeded; inspect the current workspace first. Do not weaken or reinterpret the frozen Brief criteria.\n\nFindings:\n")
	if len(findings) == 0 {
		b.WriteString("- (none)\n")
	}
	for _, finding := range findings {
		fmt.Fprintf(&b, "- [%s] %s: %s", finding.CriterionID, finding.Status, finding.Finding)
		if len(finding.EvidenceRefs) > 0 {
			fmt.Fprintf(&b, " (evidence: %s)", strings.Join(finding.EvidenceRefs, ", "))
		}
		b.WriteString("\n")
	}
	b.WriteString("\nFinish with a short summary of what changed.")
	return b.String()
}

type workspaceDiffInfo struct {
	SnapshotID   string
	Head         string
	Text         string
	ChangedFiles []string
	Truncated    bool
}

func (h *ChatHandler) workspaceCandidateDiff(ctx context.Context, workspace *db.Workspace) (workspaceDiffInfo, error) {
	var out workspaceDiffInfo
	if workspace == nil || !workspace.IsGitRepo || h.deps.Snapshots == nil || strings.TrimSpace(workspace.LocalPath) == "" {
		return out, nil
	}
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	diff, err := h.deps.Snapshots.Diff(dctx, workspace.ID, services.DiffOptions{})
	if err != nil {
		return out, err
	}
	if diff == nil {
		return out, nil
	}
	out.SnapshotID = diff.SnapshotID
	out.Head = diff.Head
	out.Text, out.Truncated = services.RenderDiffText(diff, services.MaxReportDiffChars)
	seen := map[string]bool{}
	for _, file := range append(append([]services.DiffFile{}, diff.Files...), diff.CollapsedFiles...) {
		if file.Path != "" && !seen[file.Path] {
			seen[file.Path] = true
			out.ChangedFiles = append(out.ChangedFiles, file.Path)
		}
	}
	return out, nil
}
