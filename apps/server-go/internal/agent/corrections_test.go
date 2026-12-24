package agent

import (
	"context"
	"errors"
	"sync"
	"testing"
)

func correctionCandidateWithDigest(digest string) CandidateIdentity {
	return CandidateIdentity{
		Kind: "workspace", WorkspaceID: "ws_1", BaseCommit: "abc123",
		CandidateDigest: digest, WorkingDiffDigest: digest,
	}
}

func correctionEvidenceFor(t *testing.T, brief *Brief, digest string, statuses map[string]string) (*VerificationReport, CandidateIdentity) {
	t.Helper()
	candidate := correctionCandidateWithDigest(digest)
	candidate.BriefVersion = brief.Version
	candidate.ObjectiveHash = ObjectiveHash(brief.Goal)
	candidate.CriteriaDigest = CriteriaDigest(brief.Criteria)
	report := &VerificationReport{
		ID: "vr_" + digest, RunID: "run_parent", Attempt: 1, BriefVersion: brief.Version,
		Candidate: candidate, Status: VerificationStatusPassed,
		StartedAt: "2026-12-24T10:00:00.000Z", FinishedAt: "2026-12-24T10:00:01.000Z", DurationMS: 1000,
	}
	for i, criterion := range brief.Criteria {
		status := statuses[criterion.ID]
		if status == "" {
			status = EvidenceStatusPassed
		}
		check := EvidenceCheck{
			ID: criterion.ID + ":unit:1", CriterionID: criterion.ID, StepID: criterion.StepID,
			Attempt: 1, Required: criterion.Required, CheckType: CheckTypeUnit, Status: status,
			EvidenceRef:     "vr_" + digest + "#" + criterion.ID + ":unit:1",
			CandidateDigest: candidate.CandidateDigest,
		}
		if status == EvidenceStatusPassed {
			exit := 0
			check.ExitCode = &exit
		}
		if status == EvidenceStatusFailed {
			if report.Status == VerificationStatusPassed {
				report.Status = VerificationStatusFailed
			}
		}
		if status == EvidenceStatusDenied {
			report.Status = VerificationStatusBlocked
			check.Reason = "Blocked by policy: approval_required"
		}
		report.Checks = append(report.Checks, check)
		_ = i
	}
	return report, candidate
}

func correctionEvaluation(t *testing.T, brief *Brief, digest string, findingStatuses map[string]string, checkStatuses map[string]string) (*EvaluationReport, *VerificationReport, CandidateIdentity) {
	t.Helper()
	evidence, candidate := correctionEvidenceFor(t, brief, digest, checkStatuses)
	req := EvaluationRequest{
		RunID: "run_parent", Attempt: 1, OriginalRequest: "Fix login with bounded corrections",
		Brief: brief, Candidate: candidate, CandidateDiff: "diff --git a/login.ts b/login.ts\n+fix", Evidence: evidence,
	}
	findings := make([]JudgeFinding, 0, len(brief.Criteria))
	for _, criterion := range brief.Criteria {
		status := FindingStatusMet
		if findingStatuses != nil && findingStatuses[criterion.ID] != "" {
			status = findingStatuses[criterion.ID]
		}
		findings = append(findings, JudgeFinding{
			CriterionID: criterion.ID, Status: status, Finding: "finding for " + criterion.ID,
			EvidenceRefs: []string{"vr_" + digest + "#" + criterion.ID + ":unit:1"},
		})
	}
	assessment := &JudgeAssessment{Summary: "Assessment summary", Findings: findings}
	report, err := EvaluateJudgeAssessment(req, assessment)
	if err != nil {
		t.Fatalf("EvaluateJudgeAssessment(%s): %v", digest, err)
	}
	return report, evidence, candidate
}

func TestCorrectionLoopFailThenPassReverifiesAndRejudgesSameCriteria(t *testing.T) {
	brief := evaluationBrief(t, false)
	failedEval, failedEvidence, failedCandidate := correctionEvaluation(t, brief, "sha256:cand1", map[string]string{"c-success": FindingStatusNotMet}, nil)
	if failedEval.Verdict != EvaluationVerdictFailed {
		t.Fatalf("initial eval verdict = %q", failedEval.Verdict)
	}
	passedEval, passedEvidence, passedCandidate := correctionEvaluation(t, brief, "sha256:cand2", nil, nil)
	store := NewMemoryCorrectionStore()
	var rounds []CorrectionRound
	var events []CorrectionEvent
	result, err := RunCorrectionLoop(context.Background(), store, CorrectionLoopRequest{
		ParentRunID: "run_parent", Brief: brief, Evaluation: failedEval, Evidence: failedEvidence, Candidate: failedCandidate,
		Dispatch: func(_ context.Context, round CorrectionRound) error {
			rounds = append(rounds, round)
			return nil
		},
		Observe: func(context.Context, CorrectionRound) (*CorrectionObservation, error) {
			return &CorrectionObservation{Candidate: passedCandidate, Evidence: passedEvidence, Evaluation: passedEval}, nil
		},
		OnEvent: func(ev CorrectionEvent) { events = append(events, ev) },
	})
	if err != nil {
		t.Fatalf("RunCorrectionLoop: %v", err)
	}
	if result.Verdict != EvaluationVerdictVerified || result.StoppedReason != "" || result.Rounds != 1 {
		t.Fatalf("result = %+v", result)
	}
	if len(rounds) != 1 || rounds[0].Attempt != 1 || rounds[0].Limit != 2 || rounds[0].Remaining != 1 ||
		len(rounds[0].Findings) != 1 || rounds[0].Findings[0].CriterionID != "c-success" ||
		rounds[0].Assignments[0].Target.Kind != "executor" || rounds[0].PreviousCandidateDigest != "sha256:cand1" {
		t.Fatalf("round = %+v", rounds)
	}
	if result.State.Used != 1 || result.State.Remaining != 1 || result.State.Verdict != EvaluationVerdictVerified {
		t.Fatalf("state = %+v", result.State)
	}
	if len(events) != 2 || events[0].Status != CorrectionStatusDispatched || events[1].Status != CorrectionStatusVerified ||
		events[0].CorrectionLimit != 2 || events[1].CorrectionsRemaining != 1 ||
		events[1].CandidateDigest != "sha256:cand2" {
		t.Fatalf("events = %+v", events)
	}
}

func TestCorrectionLoopConfiguredZeroAndExhaustedBudget(t *testing.T) {
	brief := evaluationBrief(t, false)
	failedEval, failedEvidence, failedCandidate := correctionEvaluation(t, brief, "sha256:cand1", map[string]string{"c-success": FindingStatusNotMet}, nil)

	// Explicit limit 0 stops before any dispatch.
	store := NewMemoryCorrectionStore()
	calls := 0
	result, err := RunCorrectionLoop(context.Background(), store, CorrectionLoopRequest{
		ParentRunID: "run_zero", Brief: brief, Evaluation: failedEval, Evidence: failedEvidence, Candidate: failedCandidate,
		Limit:    CorrectionLimitPtr(0),
		Dispatch: func(context.Context, CorrectionRound) error { calls++; return nil },
		Observe: func(context.Context, CorrectionRound) (*CorrectionObservation, error) {
			return nil, errors.New("must not observe")
		},
	})
	if err != nil || result.StoppedReason != CorrectionStopExhausted || calls != 0 || result.State.Limit != 0 ||
		result.State.Remaining != 0 || result.State.Used != 0 {
		t.Fatalf("limit0 result=%+v err=%v calls=%d", result, err, calls)
	}

	// Repeated failure with new candidate digests spends both default retries
	// then stops exhausted (one shared budget).
	store = NewMemoryCorrectionStore()
	evalSeq := []string{"sha256:cand2", "sha256:cand3"}
	idx := 0
	result, err = RunCorrectionLoop(context.Background(), store, CorrectionLoopRequest{
		ParentRunID: "run_exhaust", Brief: brief, Evaluation: failedEval, Evidence: failedEvidence, Candidate: failedCandidate,
		Dispatch: func(context.Context, CorrectionRound) error { calls++; return nil },
		Observe: func(context.Context, CorrectionRound) (*CorrectionObservation, error) {
			e, ev, c := correctionEvaluation(t, brief, evalSeq[idx], map[string]string{"c-success": FindingStatusNotMet}, nil)
			idx++
			return &CorrectionObservation{Candidate: c, Evidence: ev, Evaluation: e}, nil
		},
	})
	if err != nil || result.StoppedReason != CorrectionStopExhausted || calls != 2 ||
		result.State.Used != 2 || result.State.Remaining != 0 || result.Rounds != 2 {
		t.Fatalf("exhausted result=%+v err=%v calls=%d", result, err, calls)
	}
	if len(result.Events) != 3 || result.Events[0].Status != CorrectionStatusDispatched ||
		result.Events[1].Status != CorrectionStatusDispatched || result.Events[2].Status != CorrectionStatusStopped ||
		result.Events[2].Reason != CorrectionStopExhausted {
		t.Fatalf("exhausted events = %+v", result.Events)
	}
}

func TestCorrectionLoopStopsOnNoProgressRepeatedFailureAndSafetyConditions(t *testing.T) {
	brief := evaluationBrief(t, false)
	failedEval, failedEvidence, failedCandidate := correctionEvaluation(t, brief, "sha256:cand1", map[string]string{"c-success": FindingStatusNotMet}, nil)

	// No progress: observation returns the unchanged candidate digest.
	store := NewMemoryCorrectionStore()
	dispatches := 0
	result, err := RunCorrectionLoop(context.Background(), store, CorrectionLoopRequest{
		ParentRunID: "run_no_progress", Brief: brief, Evaluation: failedEval, Evidence: failedEvidence, Candidate: failedCandidate,
		Dispatch: func(context.Context, CorrectionRound) error { dispatches++; return nil },
		Observe: func(context.Context, CorrectionRound) (*CorrectionObservation, error) {
			return &CorrectionObservation{Candidate: failedCandidate, Evidence: failedEvidence, Evaluation: failedEval}, nil
		},
	})
	if err != nil || result.StoppedReason != CorrectionStopNoProgress || dispatches != 1 {
		t.Fatalf("no progress result=%+v err=%v dispatches=%d", result, err, dispatches)
	}

	// Repeated unchanged failure (resumed state with same digest+signature).
	store = NewMemoryCorrectionStore()
	state, _ := store.EnsureCorrectionState(context.Background(), "run_repeat", 2)
	state.Used, state.Remaining = 1, 1
	state.LastCandidateDigest = "sha256:cand1"
	// derive signature from same findings
	actionable := ActionableFindingsFromEvaluation(failedEval, failedEvidence)
	state.LastFindingSignature = correctionFindingSignature(actionable)
	_ = store.UpdateCorrectionState(context.Background(), state)
	dispatches = 0
	result, err = RunCorrectionLoop(context.Background(), store, CorrectionLoopRequest{
		ParentRunID: "run_repeat", Brief: brief, Evaluation: failedEval, Evidence: failedEvidence, Candidate: failedCandidate,
		Dispatch: func(context.Context, CorrectionRound) error { dispatches++; return nil },
	})
	if err != nil || result.StoppedReason != CorrectionStopRepeatedFailure || dispatches != 0 || result.State.Remaining != 1 {
		t.Fatalf("repeated failure result=%+v err=%v dispatches=%d", result, err, dispatches)
	}

	// Cancellation before dispatch.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	store = NewMemoryCorrectionStore()
	dispatches = 0
	result, err = RunCorrectionLoop(ctx, store, CorrectionLoopRequest{
		ParentRunID: "run_cancel", Brief: brief, Evaluation: failedEval, Evidence: failedEvidence, Candidate: failedCandidate,
		Dispatch: func(context.Context, CorrectionRound) error { dispatches++; return nil },
	})
	if result.StoppedReason != CorrectionStopCancelled || dispatches != 0 {
		t.Fatalf("cancel result=%+v err=%v dispatches=%d", result, err, dispatches)
	}

	// Missing approval and unsafe actions from Dispatch stop without retrying.
	for _, tc := range []struct {
		err    error
		reason string
	}{
		{ErrCorrectionMissingApproval, CorrectionStopMissingApproval},
		{ErrCorrectionUnsafeAction, CorrectionStopUnsafeAction},
		{ErrCorrectionPolicyDenied, CorrectionStopPolicyDenied},
	} {
		store = NewMemoryCorrectionStore()
		dispatches = 0
		result, err = RunCorrectionLoop(context.Background(), store, CorrectionLoopRequest{
			ParentRunID: "run_" + tc.reason, Brief: brief, Evaluation: failedEval, Evidence: failedEvidence, Candidate: failedCandidate,
			Dispatch: func(context.Context, CorrectionRound) error { dispatches++; return tc.err },
		})
		if err != nil || result.StoppedReason != tc.reason || dispatches != 1 || result.State.StopReason != tc.reason {
			t.Fatalf("%s result=%+v err=%v dispatches=%d", tc.reason, result, err, dispatches)
		}
	}

	// Frozen criteria cannot be weakened by an observation.
	weakened := *failedEval
	weakened.CriteriaDigest = "sha256:weakened"
	store = NewMemoryCorrectionStore()
	result, err = RunCorrectionLoop(context.Background(), store, CorrectionLoopRequest{
		ParentRunID: "run_weaken", Brief: brief, Evaluation: failedEval, Evidence: failedEvidence, Candidate: failedCandidate,
		Dispatch: func(context.Context, CorrectionRound) error { return nil },
		Observe: func(context.Context, CorrectionRound) (*CorrectionObservation, error) {
			_, ev, c := correctionEvaluation(t, brief, "sha256:cand2", nil, nil)
			return &CorrectionObservation{Candidate: c, Evidence: ev, Evaluation: &weakened}, nil
		},
	})
	if err != nil || result.StoppedReason != CorrectionStopUnsafeAction {
		t.Fatalf("weakened criteria result=%+v err=%v", result, err)
	}
}

func TestCorrectionLoopRoutesFindingsToOwningWorkersAndPersistsAcrossRestart(t *testing.T) {
	brief := evaluationBrief(t, false)
	failedEval, failedEvidence, failedCandidate := correctionEvaluation(t, brief, "sha256:cand1",
		map[string]string{"c-success": FindingStatusNotMet, "c-invalid": FindingStatusNotMet}, nil)

	store := NewMemoryCorrectionStore()
	var assignments []CorrectionAssignment
	result, err := RunCorrectionLoop(context.Background(), store, CorrectionLoopRequest{
		ParentRunID: "run_route", Brief: brief, Evaluation: failedEval, Evidence: failedEvidence, Candidate: failedCandidate,
		ResolveTarget: func(f ActionableFinding) CorrectionTarget {
			if f.CriterionID == "c-invalid" {
				return CorrectionTarget{Kind: "private", Role: "private", MemberID: "fm_2", MemberName: "private-2"}
			}
			return DefaultExecutorTarget()
		},
		Dispatch: func(_ context.Context, round CorrectionRound) error {
			assignments = append(assignments, round.Assignments...)
			return nil
		},
		Observe: func(context.Context, CorrectionRound) (*CorrectionObservation, error) {
			_, ev, c := correctionEvaluation(t, brief, "sha256:cand2", nil, nil)
			e, _ := EvaluateJudgeAssessment(EvaluationRequest{
				RunID: "run_route", Brief: brief, Candidate: c, CandidateDiff: "diff", Evidence: ev,
			}, assessmentFromEvidence(brief, ev))
			return &CorrectionObservation{Candidate: c, Evidence: ev, Evaluation: e}, nil
		},
	})
	if err != nil || result.Verdict != EvaluationVerdictVerified || len(assignments) != 2 {
		t.Fatalf("route result=%+v err=%v assignments=%+v", result, err, assignments)
	}
	if assignments[0].Target.Kind != "executor" || assignments[1].Target.Kind != "private" ||
		assignments[1].Target.MemberID != "fm_2" || assignments[0].Findings[0].CriterionID != "c-success" ||
		assignments[1].Findings[0].CriterionID != "c-invalid" {
		t.Fatalf("assignments = %+v", assignments)
	}

	// Restart simulation: a fresh controller reuses persisted remaining attempts.
	store = NewMemoryCorrectionStore()
	state, _ := store.EnsureCorrectionState(context.Background(), "run_restart", 2)
	state.Used, state.Remaining, state.InFlight = 1, 1, false
	state.LastCandidateDigest = "sha256:cand1"
	state.LastFindingSignature = "c-invalid:not_met,c-success:not_met"
	if err := store.UpdateCorrectionState(context.Background(), state); err != nil {
		t.Fatalf("UpdateCorrectionState: %v", err)
	}
	// New candidate digest = progress; one remaining attempt is preserved and
	// used, never refilled to 2.
	obsFailedEval, obsEvidence, obsCandidate := correctionEvaluation(t, brief, "sha256:cand2",
		map[string]string{"c-success": FindingStatusNotMet, "c-invalid": FindingStatusNotMet}, nil)
	dispatches := 0
	result, err = RunCorrectionLoop(context.Background(), store, CorrectionLoopRequest{
		ParentRunID: "run_restart", Brief: brief, Evaluation: obsFailedEval, Evidence: obsEvidence, Candidate: obsCandidate,
		Limit:    CorrectionLimitPtr(2),
		Dispatch: func(context.Context, CorrectionRound) error { dispatches++; return nil },
		Observe: func(context.Context, CorrectionRound) (*CorrectionObservation, error) {
			e, ev, c := correctionEvaluation(t, brief, "sha256:cand3",
				map[string]string{"c-success": FindingStatusNotMet, "c-invalid": FindingStatusNotMet}, nil)
			return &CorrectionObservation{Candidate: c, Evidence: ev, Evaluation: e}, nil
		},
	})
	if err != nil || result.StoppedReason != CorrectionStopExhausted || dispatches != 1 ||
		result.State.Used != 2 || result.State.Remaining != 0 {
		t.Fatalf("restart result=%+v err=%v dispatches=%d", result, err, dispatches)
	}

	// In-flight state after restart stops as interrupted and does not re-dispatch.
	store = NewMemoryCorrectionStore()
	_, _ = store.EnsureCorrectionState(context.Background(), "run_interrupted", 2)
	_, ok, _ := store.ReserveCorrectionRound(context.Background(), "run_interrupted", "sha256:cand1", "sig")
	if !ok {
		t.Fatal("reserve failed")
	}
	dispatches = 0
	result, err = RunCorrectionLoop(context.Background(), store, CorrectionLoopRequest{
		ParentRunID: "run_interrupted", Brief: brief, Evaluation: failedEval, Evidence: failedEvidence, Candidate: failedCandidate,
		Dispatch: func(context.Context, CorrectionRound) error { dispatches++; return nil },
	})
	if err != nil || result.StoppedReason != CorrectionStopInterrupted || dispatches != 0 ||
		result.State.Remaining != 1 {
		t.Fatalf("interrupted result=%+v err=%v dispatches=%d", result, err, dispatches)
	}
}

func TestCorrectionBudgetAtomicReservationConcurrency(t *testing.T) {
	store := NewMemoryCorrectionStore()
	_, _ = store.EnsureCorrectionState(context.Background(), "run_concurrent", 1)
	var wg sync.WaitGroup
	var mu sync.Mutex
	successes := 0
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, ok, err := store.ReserveCorrectionRound(context.Background(), "run_concurrent", "sha256:cand1", "sig")
			if err != nil {
				t.Errorf("reserve: %v", err)
				return
			}
			if ok {
				mu.Lock()
				successes++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if successes != 1 {
		t.Fatalf("concurrent reservations succeeded = %d, want 1 (shared budget)", successes)
	}
	state, _ := store.GetCorrectionState(context.Background(), "run_concurrent")
	if state.Used != 1 || state.Remaining != 0 {
		t.Fatalf("state = %+v", state)
	}
}

// helper used only in the routing test
func assessmentFromEvidence(brief *Brief, evidence *VerificationReport) *JudgeAssessment {
	findings := make([]JudgeFinding, 0, len(brief.Criteria))
	for _, c := range brief.Criteria {
		ref := ""
		for _, check := range evidence.Checks {
			if check.CriterionID == c.ID {
				ref = check.EvidenceRef
				break
			}
		}
		findings = append(findings, JudgeFinding{CriterionID: c.ID, Status: FindingStatusMet, Finding: "met", EvidenceRefs: []string{ref}})
	}
	return &JudgeAssessment{Summary: "all met", Findings: findings}
}
