package force

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/policy"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

// Phase 9 MR-11/13/14 — Force verification, independent judgment and bounded
// correction on the selected private branches. The Captain remains read-only;
// a failed Captain verdict stays visible and is never overridden by the Judge.
type forcePhase9Outcome struct {
	RunID          string
	Brief          *agent.Brief
	Evidence       *agent.VerificationReport
	Evaluation     *agent.EvaluationReport
	Candidate      agent.CandidateIdentity
	CandidateDiff  string
	Corrections    *services.ReportCorrections
	FallbackEvents []agent.FallbackEvent
}

func (run *runtimeRun) setPhase9Outcome(outcome *forcePhase9Outcome) {
	run.mu.Lock()
	run.phase9 = outcome
	run.mu.Unlock()
}

func (run *runtimeRun) phase9Outcome() *forcePhase9Outcome {
	run.mu.Lock()
	defer run.mu.Unlock()
	if run.phase9 == nil {
		return nil
	}
	copy := *run.phase9
	return &copy
}

func (run *runtimeRun) appendFallbackEvent(ev agent.FallbackEvent) {
	run.mu.Lock()
	run.fallbackEvents = append(run.fallbackEvents, ev)
	run.mu.Unlock()
}

func (run *runtimeRun) fallbackEventsSnapshot() []agent.FallbackEvent {
	run.mu.Lock()
	defer run.mu.Unlock()
	return append([]agent.FallbackEvent(nil), run.fallbackEvents...)
}

func forceShouldJudge(evidence *agent.VerificationReport) bool {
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

func forceCorrectionBlockedError(evidence *agent.VerificationReport) error {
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

func (run *runtimeRun) verifyForceCandidate(ctx context.Context, parentRunID, sessionID string, attempt int) (*agent.VerificationReport, error) {
	return run.r.verifyCandidate(ctx, run.plan.runID, nil, agent.VerificationRequest{
		RunID: parentRunID, SessionID: sessionID, Attempt: attempt,
		Brief: run.plan.brief, Mode: policy.ModeFolderJail,
	}, true)
}

func (run *runtimeRun) judgeForceCandidate(ctx context.Context, parentRunID, sessionID string, evidence *agent.VerificationReport, diffText string, attempt int) (*agent.EvaluationReport, error) {
	model := run.plan.judgeModel
	if model == nil {
		return nil, errors.New("Judge model is not configured")
	}
	onModelCall := func(rec agent.ModelCallRecord) {
		run.recordModelCall(parentRunID, sessionID, rec)
		if tokens := rec.InputTokens + rec.OutputTokens; tokens > 0 {
			if err := run.r.deps.Queries.AddForceRunUsage(context.Background(), run.plan.runID, tokens, 0); err != nil {
				slog.Warn("force: judge usage update failed", "run", run.plan.runID, "error", err)
			}
		}
	}
	return agent.RunJudge(ctx, agent.JudgeRunRequest{
		EvaluationRequest: agent.EvaluationRequest{
			RunID: parentRunID, Attempt: attempt, OriginalRequest: run.plan.goal,
			Brief: run.plan.brief, Candidate: evidence.Candidate, CandidateDiff: diffText, Evidence: evidence,
		},
		Orchestrator:     run.r.deps.Orchestrator,
		ProviderBaseURL:  model.baseURL,
		ProviderProtocol: model.protocol,
		ProviderID:       model.providerID,
		APIKey:           model.apiKey,
		Model:            model.modelID,
		ReasoningEffort:  "max",
		Fallback:         run.fallbackConfigFor(*model),
		SessionID:        sessionID,
		OnModelCall:      onModelCall,
		OnEvent: func(ev agent.Event) {
			if ev.Type == "fallback" && ev.Fallback != nil {
				run.appendFallbackEvent(*ev.Fallback)
			}
		},
	})
}

func (run *runtimeRun) runPhase9(ctx context.Context, coord *memberCtx, workers []*memberCtx) {
	plan := run.plan
	if plan.brief == nil || plan.modelRoles == nil || plan.modelRoles.Verifier == nil ||
		plan.modelRoles.Judge == nil || plan.judgeModel == nil || run.r.deps.Orchestrator == nil {
		return
	}
	parentRunID := newForceID("run")
	providerID := plan.judgeModel.providerID
	runRec := &db.RunRecord{
		ID: parentRunID, SessionID: coord.session.ID, ForceRunID: &plan.runID,
		ProviderID: &providerID, ModelID: plan.judgeModel.modelID, Status: "running",
	}
	if err := run.r.deps.Queries.CreateRun(context.WithoutCancel(ctx), runRec); err != nil {
		slog.Warn("force: could not create Phase 9 evaluation run", "run", plan.runID, "error", err)
		return
	}
	defer func() {
		status := "completed"
		if ctx.Err() != nil {
			status = "aborted"
		}
		runRec.Status = status
		_ = run.r.deps.Queries.FinishRun(context.Background(), runRec)
	}()

	outcome := &forcePhase9Outcome{Brief: plan.brief, RunID: parentRunID}
	fail := func(stage string, err error) {
		slog.Warn("force: Phase 9 stage failed", "run", plan.runID, "stage", stage, "error", err)
		outcome.FallbackEvents = run.fallbackEventsSnapshot()
		run.setPhase9Outcome(outcome)
	}
	evidence, err := run.verifyForceCandidate(ctx, parentRunID, coord.session.ID, 1)
	if err != nil {
		fail("verification", err)
		return
	}
	outcome.Evidence = evidence
	outcome.Candidate = evidence.Candidate
	diffText, diffErr := run.r.selectedBranchDiffText(ctx, plan.runID, nil)
	if diffErr != nil {
		slog.Warn("force: candidate diff unavailable for Judge", "run", plan.runID, "error", diffErr)
	}
	outcome.CandidateDiff = diffText
	if !forceShouldJudge(evidence) {
		outcome.FallbackEvents = run.fallbackEventsSnapshot()
		run.setPhase9Outcome(outcome)
		return
	}
	evaluation, err := run.judgeForceCandidate(ctx, parentRunID, coord.session.ID, evidence, diffText, 1)
	if err != nil {
		fail("judge", err)
		return
	}
	outcome.Evaluation = evaluation
	latestDiff := diffText
	store := services.NewCorrectionStore(run.r.deps.Queries)
	correction, loopErr := agent.RunCorrectionLoop(ctx, store, agent.CorrectionLoopRequest{
		ParentRunID: parentRunID,
		Brief:       plan.brief,
		Evaluation:  evaluation,
		Evidence:    evidence,
		Candidate:   evidence.Candidate,
		ResolveTarget: func(finding agent.ActionableFinding) agent.CorrectionTarget {
			assignments, err := run.r.ResolveCorrectionAssignments(ctx, plan.runID, plan.brief, []agent.ActionableFinding{finding})
			if err != nil || len(assignments) == 0 {
				if err != nil {
					slog.Warn("force: correction target resolution failed", "run", plan.runID, "criterion", finding.CriterionID, "error", err)
				}
				return agent.DefaultExecutorTarget()
			}
			return assignments[0].Target
		},
		Dispatch: func(ctx context.Context, round agent.CorrectionRound) error {
			return run.dispatchForceCorrection(ctx, workers, round)
		},
		Observe: func(ctx context.Context, round agent.CorrectionRound) (*agent.CorrectionObservation, error) {
			attempt := round.Attempt + 1
			freshEvidence, verr := run.verifyForceCandidate(ctx, parentRunID, coord.session.ID, attempt)
			if verr != nil {
				return nil, verr
			}
			freshDiff, derr := run.r.selectedBranchDiffText(ctx, plan.runID, nil)
			if derr != nil {
				return nil, derr
			}
			latestDiff = freshDiff
			if !forceShouldJudge(freshEvidence) {
				return nil, forceCorrectionBlockedError(freshEvidence)
			}
			freshEval, jerr := run.judgeForceCandidate(ctx, parentRunID, coord.session.ID, freshEvidence, freshDiff, attempt)
			if jerr != nil {
				return nil, jerr
			}
			return &agent.CorrectionObservation{Candidate: freshEvidence.Candidate, Evidence: freshEvidence, Evaluation: freshEval}, nil
		},
	})
	if loopErr != nil {
		slog.Warn("force: bounded correction loop ended with an error", "run", plan.runID, "error", loopErr)
	}
	if correction != nil {
		outcome.Evidence = correction.Evidence
		outcome.Evaluation = correction.Evaluation
		outcome.Candidate = correction.Candidate
		outcome.Corrections = &services.ReportCorrections{
			Limit: correction.State.Limit, Used: correction.State.Used, Remaining: correction.State.Remaining,
			Verdict: correction.State.Verdict, StopReason: correction.State.StopReason, Events: correction.Events,
		}
	}
	outcome.CandidateDiff = latestDiff
	outcome.FallbackEvents = run.fallbackEventsSnapshot()
	run.setPhase9Outcome(outcome)
}

func (run *runtimeRun) dispatchForceCorrection(ctx context.Context, workers []*memberCtx, round agent.CorrectionRound) error {
	byID := make(map[string]*memberCtx, len(workers))
	byName := make(map[string]*memberCtx, len(workers))
	for _, w := range workers {
		byID[w.row.ID] = w
		byName[w.row.Name] = w
	}
	for _, assignment := range round.Assignments {
		member := byID[assignment.Target.MemberID]
		if member == nil {
			member = byName[assignment.Target.MemberName]
		}
		if member == nil {
			return errors.New("correction target private is not available")
		}
		if err := run.budgets.AllowWorkerTurn(member.row.Name); err != nil {
			return err
		}
		pctx := context.WithoutCancel(ctx)
		if err := run.r.deps.Queries.AddForceMemberUsage(pctx, member.row.ID, 0, 0, 1); err != nil {
			slog.Warn("force: could not count correction turn", "run", run.plan.runID, "member", member.row.Name, "error", err)
		}
		run.setMemberStatus(member, "working")
		registry := run.memberRegistry(member.row.Name)
		member.systemPrompt = buildMemberSystemPrompt(run.plan, member, registry)
		prompt := BuildPrivateCorrectionPrompt(member.row.Name, assignment.Findings)
		history := []agent.Message{{Role: "user", Content: prompt}}
		out := run.runTurn(ctx, member, registry, history, prompt, workerMaxSteps)
		if out.err != nil {
			return out.err
		}
		run.commitWorkerWork(member)
		run.setMemberStatus(member, "done")
	}
	return nil
}
