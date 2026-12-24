package agent

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Phase 9 MR-14 — bounded corrections (HARDENING.md §B.10).
//
// One shared correction budget covers the whole parent turn across workers.
// Go reserves a round atomically before dispatch, routes precise findings to
// the original Executor or owning Private, requires a new candidate digest,
// reruns verification and independent judgment against the same frozen
// criteria, and stops on no progress, repeated failure, cancellation, policy
// denial, missing approval, unsafe actions or exhausted budget. Remaining
// attempts persist in the store/run row across restarts.

const (
	DefaultCorrectionLimit = 2
	MinCorrectionLimit     = 0
	MaxCorrectionLimit     = 2
)

// Correction stop reasons (packages/shared correction.schema.ts).
const (
	CorrectionStopExhausted       = "exhausted"
	CorrectionStopNoProgress      = "no_progress"
	CorrectionStopRepeatedFailure = "repeated_failure"
	CorrectionStopCancelled       = "cancelled"
	CorrectionStopPolicyDenied    = "policy_denied"
	CorrectionStopMissingApproval = "missing_approval"
	CorrectionStopUnsafeAction    = "unsafe_action"
	CorrectionStopBlocked         = "blocked"
	CorrectionStopIncomplete      = "incomplete"
	CorrectionStopInterrupted     = "interrupted"
	CorrectionStopInProgress      = "in_progress"
	CorrectionStopError           = "error"
)

// Correction event statuses.
const (
	CorrectionStatusDispatched = "dispatched"
	CorrectionStatusVerified   = "verified"
	CorrectionStatusStopped    = "stopped"
)

// Sentinel errors callers return from Dispatch/Observe to stop corrections
// for a specific safety reason.
var (
	ErrCorrectionPolicyDenied    = errors.New("correction stopped: policy denied")
	ErrCorrectionMissingApproval = errors.New("correction stopped: missing approval")
	ErrCorrectionUnsafeAction    = errors.New("correction stopped: unsafe action")
	ErrCorrectionIncomplete      = errors.New("correction stopped: incomplete evidence")
)

// CorrectionState is the persisted shared budget state for one parent turn.
type CorrectionState struct {
	ParentRunID          string `json:"parent_run_id"`
	Limit                int    `json:"limit"`
	Used                 int    `json:"used"`
	Remaining            int    `json:"remaining"`
	InFlight             bool   `json:"in_flight"`
	LastCandidateDigest  string `json:"last_candidate_digest,omitempty"`
	LastFindingSignature string `json:"last_finding_signature,omitempty"`
	Verdict              string `json:"verdict,omitempty"`
	StopReason           string `json:"stop_reason,omitempty"`
	UpdatedAt            string `json:"updated_at,omitempty"`
}

// CorrectionStore persists the shared parent-turn budget. Implementations must
// make ReserveCorrectionRound atomic so concurrent workers cannot overspend.
type CorrectionStore interface {
	EnsureCorrectionState(ctx context.Context, parentRunID string, limit int) (*CorrectionState, error)
	GetCorrectionState(ctx context.Context, parentRunID string) (*CorrectionState, error)
	ReserveCorrectionRound(ctx context.Context, parentRunID, candidateDigest, findingSignature string) (*CorrectionState, bool, error)
	UpdateCorrectionState(ctx context.Context, state *CorrectionState) error
}

// ClampCorrectionLimit clamps a configured correction limit to 0–2.
func ClampCorrectionLimit(limit int) int {
	if limit < MinCorrectionLimit {
		return MinCorrectionLimit
	}
	if limit > MaxCorrectionLimit {
		return MaxCorrectionLimit
	}
	return limit
}

// CorrectionLimitPtr builds an explicit configured limit pointer (nil = default 2).
func CorrectionLimitPtr(limit int) *int { return &limit }

// MemoryCorrectionStore is an in-memory CorrectionStore for tests and callers
// without a database. It preserves restart semantics when reused.
type MemoryCorrectionStore struct {
	mu    sync.Mutex
	state map[string]CorrectionState
}

// NewMemoryCorrectionStore creates an empty in-memory correction store.
func NewMemoryCorrectionStore() *MemoryCorrectionStore {
	return &MemoryCorrectionStore{state: make(map[string]CorrectionState)}
}

func copyCorrectionState(s CorrectionState) CorrectionState { return s }

func correctionNow() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }

func (m *MemoryCorrectionStore) EnsureCorrectionState(_ context.Context, parentRunID string, limit int) (*CorrectionState, error) {
	if strings.TrimSpace(parentRunID) == "" {
		return nil, errors.New("parent run id is required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.state[parentRunID]; ok {
		copied := copyCorrectionState(existing)
		return &copied, nil
	}
	limit = ClampCorrectionLimit(limit)
	st := CorrectionState{
		ParentRunID: parentRunID, Limit: limit, Remaining: limit, UpdatedAt: correctionNow(),
	}
	m.state[parentRunID] = st
	copied := copyCorrectionState(st)
	return &copied, nil
}

func (m *MemoryCorrectionStore) GetCorrectionState(_ context.Context, parentRunID string) (*CorrectionState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, ok := m.state[parentRunID]
	if !ok {
		return nil, fmt.Errorf("correction state not found for run %q", parentRunID)
	}
	copied := copyCorrectionState(st)
	return &copied, nil
}

func (m *MemoryCorrectionStore) ReserveCorrectionRound(_ context.Context, parentRunID, candidateDigest, findingSignature string) (*CorrectionState, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, ok := m.state[parentRunID]
	if !ok {
		return nil, false, fmt.Errorf("correction state not found for run %q", parentRunID)
	}
	if st.Remaining <= 0 || st.InFlight || st.StopReason != "" {
		copied := copyCorrectionState(st)
		return &copied, false, nil
	}
	st.Used++
	st.Remaining--
	st.InFlight = true
	st.LastCandidateDigest = candidateDigest
	st.LastFindingSignature = findingSignature
	st.Verdict = ""
	st.StopReason = ""
	st.UpdatedAt = correctionNow()
	m.state[parentRunID] = st
	copied := copyCorrectionState(st)
	return &copied, true, nil
}

func (m *MemoryCorrectionStore) UpdateCorrectionState(_ context.Context, state *CorrectionState) error {
	if state == nil || strings.TrimSpace(state.ParentRunID) == "" {
		return errors.New("correction state is invalid")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st := copyCorrectionState(*state)
	st.Limit = ClampCorrectionLimit(st.Limit)
	st.UpdatedAt = correctionNow()
	state.UpdatedAt = st.UpdatedAt
	m.state[st.ParentRunID] = st
	return nil
}

// CorrectionTarget identifies the worker responsible for actionable findings.
type CorrectionTarget struct {
	Kind       string `json:"kind"` // executor | private
	Role       string `json:"role,omitempty"`
	MemberID   string `json:"member_id,omitempty"`
	MemberName string `json:"member_name,omitempty"`
}

// DefaultExecutorTarget returns the Code Executor routing target.
func DefaultExecutorTarget() CorrectionTarget {
	return CorrectionTarget{Kind: "executor", Role: ModelRoleExecutor, MemberName: ModelRoleExecutor}
}

// CorrectionFinding is one actionable finding sent to a worker.
type CorrectionFinding struct {
	CriterionID  string   `json:"criterion_id"`
	Status       string   `json:"status"`
	Finding      string   `json:"finding"`
	Required     bool     `json:"required"`
	EvidenceRefs []string `json:"evidence_refs"`
}

// ActionableFinding couples a finding with its routing target.
type ActionableFinding struct {
	CorrectionFinding
	Target CorrectionTarget
}

// CorrectionAssignment groups findings for one responsible worker.
type CorrectionAssignment struct {
	Target   CorrectionTarget    `json:"target"`
	Findings []CorrectionFinding `json:"findings"`
}

// CorrectionRound is one atomically reserved correction dispatch.
type CorrectionRound struct {
	ParentRunID             string
	Attempt                 int
	Limit                   int
	Remaining               int
	BriefVersion            int
	ObjectiveHash           string
	CriteriaDigest          string
	PreviousCandidateDigest string
	Findings                []ActionableFinding
	Assignments             []CorrectionAssignment
}

// CorrectionObservation is the callback's fresh verification/judgment of the
// changed candidate against the same frozen criteria.
type CorrectionObservation struct {
	Candidate  CandidateIdentity
	Evidence   *VerificationReport
	Evaluation *EvaluationReport
}

// CorrectionEvent is the `data-correction` progress payload.
type CorrectionEvent struct {
	ID                      string                 `json:"id"`
	RunID                   string                 `json:"run_id"`
	Attempt                 int                    `json:"attempt"`
	BriefVersion            int                    `json:"brief_version"`
	ObjectiveHash           string                 `json:"objective_hash,omitempty"`
	CriteriaDigest          string                 `json:"criteria_digest,omitempty"`
	Status                  string                 `json:"status"`
	Reason                  string                 `json:"reason,omitempty"`
	CorrectionLimit         int                    `json:"correction_limit"`
	CorrectionsUsed         int                    `json:"corrections_used"`
	CorrectionsRemaining    int                    `json:"corrections_remaining"`
	PreviousCandidateDigest string                 `json:"previous_candidate_digest,omitempty"`
	CandidateDigest         string                 `json:"candidate_digest,omitempty"`
	EvaluationID            string                 `json:"evaluation_id,omitempty"`
	EvidenceID              string                 `json:"evidence_id,omitempty"`
	Findings                []CorrectionFinding    `json:"findings"`
	Assignments             []CorrectionAssignment `json:"assignments"`
	StartedAt               string                 `json:"started_at"`
	FinishedAt              string                 `json:"finished_at,omitempty"`
	DurationMS              int64                  `json:"duration_ms,omitempty"`
}

// CorrectionLoopRequest configures bounded correction execution.
type CorrectionLoopRequest struct {
	ParentRunID string
	Brief       *Brief
	Evaluation  *EvaluationReport
	Evidence    *VerificationReport
	Candidate   CandidateIdentity
	// Limit nil uses the default 2; explicit values clamp to 0–2. Only the
	// initial store initialization uses this value; restarts keep persisted
	// remaining attempts.
	Limit         *int
	ResolveTarget func(ActionableFinding) CorrectionTarget
	// Dispatch routes round.Findings/round.Assignments to the responsible
	// Executor or Private. Implementations must not replay prior side effects.
	Dispatch func(ctx context.Context, round CorrectionRound) error
	// Observe must capture the changed candidate, reverify it and rejudge the
	// same frozen criteria. Returning the same candidate digest stops as
	// no_progress.
	Observe func(ctx context.Context, round CorrectionRound) (*CorrectionObservation, error)
	OnEvent func(CorrectionEvent)
}

// CorrectionResult summarizes the bounded correction loop.
type CorrectionResult struct {
	Verdict       string
	StoppedReason string
	State         CorrectionState
	Evaluation    *EvaluationReport
	Evidence      *VerificationReport
	Candidate     CandidateIdentity
	Rounds        int
	Events        []CorrectionEvent
}

func correctionFindingStatus(status string) string {
	status = strings.ToLower(strings.TrimSpace(status))
	switch status {
	case FindingStatusMet, FindingStatusNotMet, FindingStatusUnverified:
		return status
	default:
		return FindingStatusNotMet
	}
}

// ActionableFindingsFromEvaluation extracts required findings that a worker
// can act on: required `not_met` findings and required failed/timed-out/error
// verification checks. Policy/approval/unsafe failures are stop conditions,
// not correction work.
func ActionableFindingsFromEvaluation(evaluation *EvaluationReport, evidence *VerificationReport) []ActionableFinding {
	if evaluation == nil {
		return nil
	}
	failedChecks := map[string][]EvidenceCheck{}
	if evidence != nil {
		for _, check := range evidence.Checks {
			if !check.Required {
				continue
			}
			switch check.Status {
			case EvidenceStatusFailed, EvidenceStatusTimedOut, EvidenceStatusError:
				failedChecks[check.CriterionID] = append(failedChecks[check.CriterionID], check)
			}
		}
	}
	seen := map[string]bool{}
	out := make([]ActionableFinding, 0)
	for _, finding := range evaluation.Findings {
		if !finding.Required || seen[finding.CriterionID] {
			continue
		}
		status := correctionFindingStatus(finding.Status)
		actionable := status == FindingStatusNotMet
		refs := append([]string(nil), finding.EvidenceRefs...)
		prose := finding.Finding
		if checks := failedChecks[finding.CriterionID]; len(checks) > 0 {
			actionable = true
			status = FindingStatusNotMet
			parts := make([]string, 0, len(checks))
			for _, check := range checks {
				detail := check.Reason
				if detail == "" {
					detail = strings.TrimSpace(check.Output)
				}
				if detail == "" {
					detail = check.Status
				}
				parts = append(parts, fmt.Sprintf("%s (%s) %s", check.ID, check.Status, detail))
				if check.EvidenceRef != "" {
					refs = append(refs, check.EvidenceRef)
				}
			}
			prose = strings.TrimSpace(prose + " Failed checks: " + strings.Join(parts, "; "))
		}
		if !actionable {
			continue
		}
		seen[finding.CriterionID] = true
		out = append(out, ActionableFinding{
			CorrectionFinding: CorrectionFinding{
				CriterionID: finding.CriterionID, Status: status, Finding: prose,
				Required: true, EvidenceRefs: uniqueStrings(refs),
			},
		})
	}
	return out
}

func correctionTargetKey(target CorrectionTarget) string {
	return strings.Join([]string{target.Kind, target.Role, target.MemberID, target.MemberName}, "\x00")
}

// GroupCorrectionAssignments groups findings by responsible worker while
// preserving finding and target order. Findings without a target default to
// the original Executor.
func GroupCorrectionAssignments(findings []ActionableFinding) []CorrectionAssignment {
	order := make([]string, 0)
	byKey := make(map[string]*CorrectionAssignment)
	for _, finding := range findings {
		target := finding.Target
		if target.Kind == "" {
			target = DefaultExecutorTarget()
		}
		key := correctionTargetKey(target)
		assignment := byKey[key]
		if assignment == nil {
			assignment = &CorrectionAssignment{Target: target, Findings: []CorrectionFinding{}}
			byKey[key] = assignment
			order = append(order, key)
		}
		assignment.Findings = append(assignment.Findings, finding.CorrectionFinding)
	}
	out := make([]CorrectionAssignment, 0, len(order))
	for _, key := range order {
		out = append(out, *byKey[key])
	}
	return out
}

func correctionFindingSignature(findings []ActionableFinding) string {
	parts := make([]string, 0, len(findings))
	for _, f := range findings {
		parts = append(parts, f.CriterionID+":"+correctionFindingStatus(f.Status))
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

func correctionCandidateDigest(candidate CandidateIdentity, eval *EvaluationReport, evidence *VerificationReport) string {
	if strings.TrimSpace(candidate.CandidateDigest) != "" {
		return candidate.CandidateDigest
	}
	if eval != nil && strings.TrimSpace(eval.Candidate.CandidateDigest) != "" {
		return eval.Candidate.CandidateDigest
	}
	if evidence != nil && strings.TrimSpace(evidence.Candidate.CandidateDigest) != "" {
		return evidence.Candidate.CandidateDigest
	}
	return ""
}

func classifyCorrectionError(ctx context.Context, err error) (string, bool) {
	if err == nil {
		return "", true
	}
	if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return CorrectionStopCancelled, true
	}
	switch {
	case errors.Is(err, ErrCorrectionPolicyDenied):
		return CorrectionStopPolicyDenied, true
	case errors.Is(err, ErrCorrectionMissingApproval):
		return CorrectionStopMissingApproval, true
	case errors.Is(err, ErrCorrectionUnsafeAction):
		return CorrectionStopUnsafeAction, true
	case errors.Is(err, ErrCorrectionIncomplete):
		return CorrectionStopIncomplete, true
	default:
		return CorrectionStopError, false
	}
}

func stopReasonForBlockedEvaluation(evaluation *EvaluationReport, evidence *VerificationReport) string {
	var reasons []string
	if evaluation != nil {
		reasons = append(reasons, strings.ToLower(evaluation.Reason))
	}
	if evidence != nil {
		for _, check := range evidence.Checks {
			if check.Status == EvidenceStatusDenied {
				reasons = append(reasons, strings.ToLower(check.Reason), strings.ToLower(check.Output))
			}
		}
	}
	joined := strings.Join(reasons, " ")
	switch {
	case strings.Contains(joined, "approval required") || strings.Contains(joined, "missing approval") ||
		strings.Contains(joined, "no approval handler"):
		return CorrectionStopMissingApproval
	case strings.Contains(joined, "destructive") || strings.Contains(joined, "unsafe") ||
		strings.Contains(joined, "protected path"):
		return CorrectionStopUnsafeAction
	default:
		return CorrectionStopPolicyDenied
	}
}

func buildCorrectionEvent(id, runID string, state CorrectionState, brief *Brief, status, reason string, attempt int, prevDigest, digest, evalID, evidenceID string, findings []ActionableFinding, assignments []CorrectionAssignment, started time.Time) CorrectionEvent {
	if attempt <= 0 {
		attempt = state.Used
	}
	if attempt <= 0 {
		attempt = 1
	}
	event := CorrectionEvent{
		ID: id, RunID: runID, Attempt: attempt, Status: status, Reason: reason,
		CorrectionLimit: state.Limit, CorrectionsUsed: state.Used, CorrectionsRemaining: state.Remaining,
		PreviousCandidateDigest: prevDigest, CandidateDigest: digest,
		EvaluationID: evalID, EvidenceID: evidenceID,
		Findings:    make([]CorrectionFinding, 0, len(findings)),
		Assignments: make([]CorrectionAssignment, 0, len(assignments)),
		StartedAt:   started.UTC().Format("2006-01-02T15:04:05.000Z"),
	}
	if brief != nil {
		event.BriefVersion = brief.Version
		event.ObjectiveHash = ObjectiveHash(brief.Goal)
		event.CriteriaDigest = CriteriaDigest(brief.Criteria)
	}
	for _, f := range findings {
		event.Findings = append(event.Findings, f.CorrectionFinding)
	}
	event.Assignments = append(event.Assignments, assignments...)
	return event
}

func finalizeCorrectionEvent(event *CorrectionEvent, started time.Time) {
	now := time.Now().UTC()
	event.FinishedAt = now.Format("2006-01-02T15:04:05.000Z")
	event.DurationMS = now.Sub(started).Milliseconds()
}

// RunCorrectionLoop runs the bounded shared correction lifecycle. It returns a
// result for expected stop conditions (exhausted, no_progress, repeated_failure,
// cancelled, policy_denied, missing_approval, unsafe_action, interrupted,
// in_progress, incomplete) and an error only for invalid input/store failures
// or unclassified dispatch/observation errors.
func RunCorrectionLoop(ctx context.Context, store CorrectionStore, req CorrectionLoopRequest) (*CorrectionResult, error) {
	if store == nil {
		return nil, errors.New("correction store is required")
	}
	if strings.TrimSpace(req.ParentRunID) == "" {
		return nil, errors.New("parent run id is required")
	}
	if req.Brief == nil {
		return nil, errors.New("frozen Brief is required for corrections")
	}
	if req.Evaluation == nil {
		return nil, errors.New("evaluation is required for corrections")
	}
	limit := DefaultCorrectionLimit
	if req.Limit != nil {
		limit = ClampCorrectionLimit(*req.Limit)
	}
	state, err := store.EnsureCorrectionState(ctx, req.ParentRunID, limit)
	if err != nil {
		return nil, err
	}
	started := time.Now().UTC()
	events := make([]CorrectionEvent, 0)
	emit := func(event CorrectionEvent) {
		events = append(events, event)
		if req.OnEvent != nil {
			req.OnEvent(event)
		}
	}
	currentEval := req.Evaluation
	currentEvidence := req.Evidence
	currentCandidate := req.Candidate
	if strings.TrimSpace(currentCandidate.CandidateDigest) == "" {
		currentCandidate = currentEval.Candidate
	}
	result := &CorrectionResult{
		State: *state, Evaluation: currentEval, Evidence: currentEvidence, Candidate: currentCandidate,
		Events: events,
	}
	finishStop := func(reason string, expected bool, cause error) (*CorrectionResult, error) {
		st := *state
		st.InFlight = false
		st.StopReason = reason
		if currentEval != nil {
			st.Verdict = currentEval.Verdict
		}
		if uerr := store.UpdateCorrectionState(ctx, &st); uerr != nil {
			return result, uerr
		}
		state = &st
		digest := correctionCandidateDigest(currentCandidate, currentEval, currentEvidence)
		ev := buildCorrectionEvent(NewVerificationID("cor"), req.ParentRunID, st, req.Brief,
			CorrectionStatusStopped, reason, st.Used, st.LastCandidateDigest, digest,
			evalID(currentEval), evidenceID(currentEvidence), nil, nil, started)
		finalizeCorrectionEvent(&ev, started)
		emit(ev)
		result.State = st
		result.StoppedReason = reason
		result.Verdict = valueOr(currentEval.Verdict, "")
		result.Events = events
		if expected {
			return result, nil
		}
		return result, cause
	}

	// A previous process was interrupted mid-round: never re-dispatch or refill.
	if state.InFlight {
		return finishStop(CorrectionStopInterrupted, true, nil)
	}
	if state.StopReason != "" {
		result.State = *state
		result.StoppedReason = state.StopReason
		if currentEval != nil {
			result.Verdict = currentEval.Verdict
		}
		result.Events = events
		return result, nil
	}

	for {
		if ctx.Err() != nil {
			return finishStop(CorrectionStopCancelled, true, ctx.Err())
		}
		verdict := currentEval.Verdict
		switch verdict {
		case EvaluationVerdictVerified:
			st := *state
			st.InFlight = false
			st.StopReason = ""
			st.Verdict = EvaluationVerdictVerified
			if uerr := store.UpdateCorrectionState(ctx, &st); uerr != nil {
				return result, uerr
			}
			state = &st
			result.State = st
			result.Verdict = verdict
			result.StoppedReason = ""
			result.Candidate = currentCandidate
			result.Evaluation = currentEval
			result.Evidence = currentEvidence
			result.Rounds = st.Used
			if st.Used > 0 {
				digest := correctionCandidateDigest(currentCandidate, currentEval, currentEvidence)
				ev := buildCorrectionEvent(NewVerificationID("cor"), req.ParentRunID, st, req.Brief,
					CorrectionStatusVerified, "", st.Used, st.LastCandidateDigest, digest,
					evalID(currentEval), evidenceID(currentEvidence), nil, nil, started)
				finalizeCorrectionEvent(&ev, started)
				emit(ev)
			}
			result.Events = events
			return result, nil
		case EvaluationVerdictCancelled:
			return finishStop(CorrectionStopCancelled, true, nil)
		case EvaluationVerdictBlocked:
			return finishStop(stopReasonForBlockedEvaluation(currentEval, currentEvidence), true, nil)
		case EvaluationVerdictIncomplete:
			return finishStop(CorrectionStopIncomplete, true, nil)
		case EvaluationVerdictFailed:
			// actionable correction loop continues below
		default:
			return nil, fmt.Errorf("unsupported evaluation verdict %q", verdict)
		}

		findings := ActionableFindingsFromEvaluation(currentEval, currentEvidence)
		if len(findings) == 0 {
			return finishStop(CorrectionStopIncomplete, true, nil)
		}
		for i := range findings {
			target := DefaultExecutorTarget()
			if req.ResolveTarget != nil {
				if resolved := req.ResolveTarget(findings[i]); resolved.Kind != "" {
					target = resolved
				}
			}
			findings[i].Target = target
		}
		assignments := GroupCorrectionAssignments(findings)
		signature := correctionFindingSignature(findings)
		digest := correctionCandidateDigest(currentCandidate, currentEval, currentEvidence)
		if digest == "" {
			return nil, errors.New("candidate digest is required for corrections")
		}
		if state.Used > 0 && state.LastCandidateDigest != "" && digest == state.LastCandidateDigest {
			if signature == state.LastFindingSignature {
				return finishStop(CorrectionStopRepeatedFailure, true, nil)
			}
			return finishStop(CorrectionStopNoProgress, true, nil)
		}
		if state.Remaining <= 0 {
			return finishStop(CorrectionStopExhausted, true, nil)
		}
		if ctx.Err() != nil {
			return finishStop(CorrectionStopCancelled, true, ctx.Err())
		}
		reserved, ok, rerr := store.ReserveCorrectionRound(ctx, req.ParentRunID, digest, signature)
		if rerr != nil {
			return result, rerr
		}
		if !ok {
			latest, gerr := store.GetCorrectionState(ctx, req.ParentRunID)
			if gerr != nil {
				return result, gerr
			}
			if latest.StopReason != "" {
				return finishStop(latest.StopReason, true, nil)
			}
			if latest.InFlight {
				return finishStop(CorrectionStopInProgress, true, nil)
			}
			return finishStop(CorrectionStopExhausted, true, nil)
		}
		state = reserved
		result.State = *state
		roundStarted := time.Now()
		round := CorrectionRound{
			ParentRunID: req.ParentRunID, Attempt: state.Used, Limit: state.Limit,
			Remaining: state.Remaining, BriefVersion: req.Brief.Version,
			ObjectiveHash: ObjectiveHash(req.Brief.Goal), CriteriaDigest: CriteriaDigest(req.Brief.Criteria),
			PreviousCandidateDigest: digest, Findings: findings, Assignments: assignments,
		}
		ev := buildCorrectionEvent(NewVerificationID("cor"), req.ParentRunID, *state, req.Brief,
			CorrectionStatusDispatched, "", state.Used, digest, digest,
			evalID(currentEval), evidenceID(currentEvidence), findings, assignments, roundStarted)
		emit(ev)
		if req.Dispatch == nil {
			return result, errors.New("correction dispatch callback is required")
		}
		if derr := req.Dispatch(ctx, round); derr != nil {
			reason, expected := classifyCorrectionError(ctx, derr)
			return finishStop(reason, expected, derr)
		}
		if ctx.Err() != nil {
			return finishStop(CorrectionStopCancelled, true, ctx.Err())
		}
		if req.Observe == nil {
			return result, errors.New("correction observe callback is required")
		}
		obs, oerr := req.Observe(ctx, round)
		if oerr != nil {
			reason, expected := classifyCorrectionError(ctx, oerr)
			return finishStop(reason, expected, oerr)
		}
		if obs == nil || obs.Evaluation == nil {
			return finishStop(CorrectionStopError, true, errors.New("correction observation is missing evaluation"))
		}
		// Criteria are frozen: a correction can never weaken or replace them.
		if obs.Evaluation.ObjectiveHash != "" && obs.Evaluation.ObjectiveHash != round.ObjectiveHash {
			return finishStop(CorrectionStopUnsafeAction, true, errors.New("objective changed during correction"))
		}
		if obs.Evaluation.CriteriaDigest != "" && obs.Evaluation.CriteriaDigest != round.CriteriaDigest {
			return finishStop(CorrectionStopUnsafeAction, true, errors.New("criteria changed during correction"))
		}
		if obs.Evaluation.BriefVersion != 0 && obs.Evaluation.BriefVersion != req.Brief.Version {
			return finishStop(CorrectionStopUnsafeAction, true, errors.New("Brief version changed during correction"))
		}
		nextCandidate := obs.Candidate
		if strings.TrimSpace(nextCandidate.CandidateDigest) == "" {
			nextCandidate = obs.Evaluation.Candidate
		}
		if strings.TrimSpace(nextCandidate.CandidateDigest) == "" {
			return finishStop(CorrectionStopError, true, errors.New("correction observation is missing candidate identity"))
		}
		st := *state
		st.InFlight = false
		st.Verdict = obs.Evaluation.Verdict
		if uerr := store.UpdateCorrectionState(ctx, &st); uerr != nil {
			return result, uerr
		}
		state = &st
		if nextCandidate.CandidateDigest == digest {
			return finishStop(CorrectionStopNoProgress, true, nil)
		}
		currentCandidate = nextCandidate
		currentEvidence = obs.Evidence
		currentEval = obs.Evaluation
		result.Candidate = currentCandidate
		result.Evidence = currentEvidence
		result.Evaluation = currentEval
		result.Rounds = state.Used
	}
}

func evalID(eval *EvaluationReport) string {
	if eval == nil {
		return ""
	}
	return eval.ID
}

func evidenceID(evidence *VerificationReport) string {
	if evidence == nil {
		return ""
	}
	return evidence.ID
}

func valueOr(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
