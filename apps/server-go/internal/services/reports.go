package services

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

// Phase 9 MR-16 — final report for human review (HARDENING.md §B.8).
//
// Reports are built in Go from the frozen Brief, verification evidence,
// independent Judge findings, bounded correction history, fallback calls and
// per-call usage, then persisted so they reopen after restart. Each report is
// bound to an exact candidate diff and (for Force) a selected worker set; a
// changed diff or selection marks the report stale and rejects review actions.
// Accepting a report records the human decision only: it never commits,
// pushes or applies changes.

const (
	ReportKindCode  = "code"
	ReportKindForce = "force"

	ReportStatusPassed     = "passed"
	ReportStatusFailed     = "failed"
	ReportStatusBlocked    = "blocked"
	ReportStatusIncomplete = "incomplete"
	ReportStatusCancelled  = "cancelled"

	ReviewStatusPending          = "pending"
	ReviewStatusAccepted         = "accepted"
	ReviewStatusChangesRequested = "changes_requested"

	ReviewActionAccept         = "accept"
	ReviewActionRequestChanges = "request_changes"

	// MaxReportDiffChars bounds the stored candidate diff (redacted).
	MaxReportDiffChars = agent.MaxCandidateDiffChars
	// MaxReportReviewNoteChars bounds a human review note.
	MaxReportReviewNoteChars = 4000
)

var reportSecretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(authorization\s*:\s*bearer\s+)\S+`),
	regexp.MustCompile(`\b(?:sk|pk)-[A-Za-z0-9_-]{8,}\b`),
	regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{8,}\b`),
	regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{8,}\b`),
	regexp.MustCompile(`\bAKIA[0-9A-Z]{12,}\b`),
	regexp.MustCompile(`(?i)\b(password|passwd|secret|token|api[_-]?key)\s*[=:]\s*\S+`),
}

// ReportEndpoint is one provider/model endpoint in a fallback call.
type ReportEndpoint struct {
	ProviderID string `json:"provider_id"`
	ModelID    string `json:"model_id"`
}

// ReportReview is the retained human-review state for a report.
type ReportReview struct {
	Status     string `json:"status"`
	Note       string `json:"note,omitempty"`
	ReviewedAt string `json:"reviewed_at,omitempty"`
}

// ReportCriterion is one frozen criterion with its Judge finding and evidence.
type ReportCriterion struct {
	ID           string                `json:"id"`
	StepID       string                `json:"step_id,omitempty"`
	Category     string                `json:"category,omitempty"`
	Required     bool                  `json:"required"`
	Expected     string                `json:"expected"`
	Status       string                `json:"status"`
	Finding      string                `json:"finding"`
	EvidenceRefs []string              `json:"evidence_refs"`
	Checks       []agent.EvidenceCheck `json:"checks"`
	Missing      bool                  `json:"missing"`
}

// ReportMissingCheck is one required check that did not pass or was absent.
type ReportMissingCheck struct {
	CriterionID string `json:"criterion_id"`
	StepID      string `json:"step_id,omitempty"`
	CheckType   string `json:"check_type"`
	Status      string `json:"status"`
	Required    bool   `json:"required"`
	Reason      string `json:"reason"`
}

// ReportCorrections summarizes the shared correction budget and progress.
type ReportCorrections struct {
	Limit      int                     `json:"limit"`
	Used       int                     `json:"used"`
	Remaining  int                     `json:"remaining"`
	Verdict    string                  `json:"verdict,omitempty"`
	StopReason string                  `json:"stop_reason,omitempty"`
	Events     []agent.CorrectionEvent `json:"events"`
}

// ReportFallbackCall is one visible fallback switch or fallback model call.
type ReportFallbackCall struct {
	CallID      string          `json:"call_id,omitempty"`
	Role        string          `json:"role"`
	Source      *ReportEndpoint `json:"source,omitempty"`
	Destination ReportEndpoint  `json:"destination"`
	Reason      string          `json:"reason,omitempty"`
	Skipped     bool            `json:"skipped"`
	Message     string          `json:"message,omitempty"`
}

// ReportUsageCall is one underlying model call shown in the report.
type ReportUsageCall struct {
	ID                  string   `json:"id"`
	Role                string   `json:"role"`
	Attempt             int      `json:"attempt"`
	ProviderID          string   `json:"provider_id,omitempty"`
	ModelID             string   `json:"model_id"`
	Status              string   `json:"status"`
	InputTokens         int      `json:"input_tokens"`
	OutputTokens        int      `json:"output_tokens"`
	CacheReadTokens     int      `json:"cache_read_tokens"`
	CacheCreationTokens int      `json:"cache_creation_tokens"`
	CostUSD             *float64 `json:"cost_usd"`
	FallbackOfCallID    string   `json:"fallback_of_call_id,omitempty"`
}

// ReportUsage summarizes per-call usage; cost is null unless priced.
type ReportUsage struct {
	Calls               []ReportUsageCall `json:"calls"`
	InputTokens         int               `json:"input_tokens"`
	OutputTokens        int               `json:"output_tokens"`
	CacheReadTokens     int               `json:"cache_read_tokens"`
	CacheCreationTokens int               `json:"cache_creation_tokens"`
	CostUSD             *float64          `json:"cost_usd"`
}

// ReportSelection binds a Force report to the selected worker set and tips.
type ReportSelection struct {
	WorkerIDs []string `json:"worker_ids"`
	Digest    string   `json:"digest"`
}

// ReportDTO is the persisted final report and `data-review` event payload.
type ReportDTO struct {
	ID             string                    `json:"id"`
	Kind           string                    `json:"kind"`
	SessionID      string                    `json:"session_id,omitempty"`
	RunID          string                    `json:"run_id,omitempty"`
	ForceRunID     string                    `json:"force_run_id,omitempty"`
	WorkspaceID    string                    `json:"workspace_id,omitempty"`
	Goal           string                    `json:"goal"`
	BriefVersion   int                       `json:"brief_version,omitempty"`
	ObjectiveHash  string                    `json:"objective_hash,omitempty"`
	CriteriaDigest string                    `json:"criteria_digest,omitempty"`
	Candidate      agent.CandidateIdentity   `json:"candidate"`
	CandidateDiff  string                    `json:"candidate_diff"`
	ChangedFiles   []string                  `json:"changed_files"`
	DiffTruncated  bool                      `json:"diff_truncated"`
	Status         string                    `json:"status"`
	Summary        string                    `json:"summary"`
	Reason         string                    `json:"reason,omitempty"`
	CaptainVerdict string                    `json:"captain_verdict,omitempty"`
	Criteria       []ReportCriterion         `json:"criteria"`
	Evidence       *agent.VerificationReport `json:"evidence,omitempty"`
	Evaluation     *agent.EvaluationReport   `json:"evaluation,omitempty"`
	MissingChecks  []ReportMissingCheck      `json:"missing_checks"`
	Corrections    ReportCorrections         `json:"corrections"`
	FallbackCalls  []ReportFallbackCall      `json:"fallback_calls"`
	Usage          ReportUsage               `json:"usage"`
	Review         ReportReview              `json:"review"`
	Stale          bool                      `json:"stale"`
	StaleReason    string                    `json:"stale_reason,omitempty"`
	VerdictValid   bool                      `json:"verdict_valid"`
	Selection      *ReportSelection          `json:"selection,omitempty"`
	CreatedAt      string                    `json:"created_at"`
	UpdatedAt      string                    `json:"updated_at"`
}

// ReportInput is the Go-side input to build a report. Callers pass trusted
// Go data (evidence, evaluation, correction result, candidate identity), not
// raw client verdicts.
type ReportInput struct {
	Kind               string
	SessionID          string
	RunID              string
	ForceRunID         string
	WorkspaceID        string
	SnapshotID         string
	Goal               string
	BriefVersion       int
	ObjectiveHash      string
	CriteriaDigest     string
	Brief              *agent.Brief
	Candidate          agent.CandidateIdentity
	CandidateDiff      string
	ChangedFiles       []string
	DiffTruncated      bool
	Evidence           *agent.VerificationReport
	Evaluation         *agent.EvaluationReport
	Corrections        *ReportCorrections
	FallbackEvents     []agent.FallbackEvent
	FallbackCalls      []ReportFallbackCall
	Usage              *ReportUsage
	CaptainVerdict     string
	SelectionWorkerIDs []string
	SelectionDigest    string
}

// ReportsService builds, persists, reopens and reviews final reports.
type ReportsService struct {
	q         *db.Queries
	snapshots *SnapshotService
	// Phase 9 MR-15 optional Memory lesson runtime (configured at startup).
	lessonMu sync.Mutex
	lessons  LessonRuntime
}

// NewReportsService wires the report service.
func NewReportsService(q *db.Queries, snapshots *SnapshotService) *ReportsService {
	if snapshots == nil && q != nil {
		snapshots = NewSnapshotService(q)
	}
	return &ReportsService{q: q, snapshots: snapshots}
}

func reportNow() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }

func reportRole(raw string) string {
	role := strings.TrimSpace(raw)
	for _, slot := range agent.ModelRoleSlots {
		if role == slot {
			return role
		}
	}
	if role == "" {
		return agent.ModelRoleExecutor
	}
	return agent.ModelRoleExecutor
}

func redactReportText(value string) string {
	redacted := value
	for i, pattern := range reportSecretPatterns {
		switch i {
		case 0:
			redacted = pattern.ReplaceAllString(redacted, "${1}[redacted]")
		case 5:
			redacted = pattern.ReplaceAllString(redacted, "${1}=[redacted]")
		default:
			redacted = pattern.ReplaceAllString(redacted, "[redacted]")
		}
	}
	return redacted
}

func boundReportText(value string, limit int) (string, bool) {
	if limit <= 0 {
		limit = MaxReportDiffChars
	}
	redacted := redactReportText(value)
	truncated := false
	if len(redacted) > limit {
		redacted = redacted[:limit]
		for len(redacted) > 0 && redacted[len(redacted)-1]&0xc0 == 0x80 {
			redacted = redacted[:len(redacted)-1]
		}
		truncated = true
	}
	return redacted, truncated
}

func normalizeStringSlice(values []string, trimEmpty bool) []string {
	out := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, raw := range values {
		v := strings.TrimSpace(raw)
		if trimEmpty && v == "" {
			continue
		}
		if seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

func normalizeReportEvidence(in *agent.VerificationReport) *agent.VerificationReport {
	if in == nil {
		return nil
	}
	out := *in
	out.Checks = make([]agent.EvidenceCheck, 0, len(in.Checks))
	for _, check := range in.Checks {
		cp := check
		if cp.Command != nil {
			cp.Command = append([]string(nil), check.Command...)
		}
		out.Checks = append(out.Checks, cp)
	}
	return &out
}

func normalizeReportEvaluation(in *agent.EvaluationReport) *agent.EvaluationReport {
	if in == nil {
		return nil
	}
	out := *in
	out.Findings = make([]agent.EvaluationFinding, 0, len(in.Findings))
	for _, finding := range in.Findings {
		cp := finding
		cp.EvidenceRefs = append([]string{}, finding.EvidenceRefs...)
		out.Findings = append(out.Findings, cp)
	}
	out.MissingCriteria = append([]string{}, in.MissingCriteria...)
	if out.Scores != nil {
		scores := *in.Scores
		out.Scores = &scores
	}
	return &out
}

func normalizeReportCorrections(in *ReportCorrections, parentRunID string) ReportCorrections {
	if in == nil {
		return ReportCorrections{Events: make([]agent.CorrectionEvent, 0)}
	}
	out := *in
	if out.Limit < 0 {
		out.Limit = 0
	}
	if out.Limit > 2 {
		out.Limit = 2
	}
	if out.Used < 0 {
		out.Used = 0
	}
	if out.Remaining < 0 {
		out.Remaining = 0
	}
	out.Events = make([]agent.CorrectionEvent, 0, len(in.Events))
	for _, event := range in.Events {
		cp := event
		if strings.TrimSpace(cp.RunID) == "" {
			cp.RunID = parentRunID
		}
		if strings.TrimSpace(cp.RunID) == "" {
			cp.RunID = "run_unknown"
		}
		if cp.Findings == nil {
			cp.Findings = []agent.CorrectionFinding{}
		}
		if cp.Assignments == nil {
			cp.Assignments = []agent.CorrectionAssignment{}
		}
		for i := range cp.Findings {
			if cp.Findings[i].EvidenceRefs == nil {
				cp.Findings[i].EvidenceRefs = []string{}
			}
		}
		for i := range cp.Assignments {
			if cp.Assignments[i].Findings == nil {
				cp.Assignments[i].Findings = []agent.CorrectionFinding{}
			}
			for j := range cp.Assignments[i].Findings {
				if cp.Assignments[i].Findings[j].EvidenceRefs == nil {
					cp.Assignments[i].Findings[j].EvidenceRefs = []string{}
				}
			}
		}
		out.Events = append(out.Events, cp)
	}
	return out
}

type reportCriterionSource struct {
	id        string
	stepID    string
	category  string
	required  bool
	expected  string
	checkType string
}

func reportCriteriaFromBrief(brief *agent.Brief) ([]reportCriterionSource, map[string]reportCriterionSource) {
	order := make([]reportCriterionSource, 0)
	byID := make(map[string]reportCriterionSource)
	if brief == nil {
		return order, byID
	}
	for _, c := range brief.Criteria {
		checkType := strings.TrimSpace(c.CheckType)
		if checkType == "" && len(c.CheckTypes) > 0 {
			checkType = strings.TrimSpace(c.CheckTypes[0])
		}
		if checkType == "" && len(c.Checks) > 0 {
			checkType = strings.TrimSpace(c.Checks[0].Type)
		}
		if checkType == "" {
			checkType = agent.CheckTypeUnit
		}
		src := reportCriterionSource{
			id: c.ID, stepID: c.StepID, category: c.Category,
			required: c.Required, expected: c.Expected, checkType: checkType,
		}
		if _, exists := byID[src.id]; exists {
			continue
		}
		byID[src.id] = src
		order = append(order, src)
	}
	return order, byID
}

func ensureCriterionSource(sources []reportCriterionSource, byID map[string]reportCriterionSource, id, stepID, category string, required bool, expected, checkType string) []reportCriterionSource {
	if strings.TrimSpace(id) == "" {
		return sources
	}
	if existing, ok := byID[id]; ok {
		if existing.stepID == "" {
			existing.stepID = stepID
		}
		if existing.category == "" {
			existing.category = category
		}
		if existing.expected == "" {
			existing.expected = expected
		}
		if existing.checkType == "" {
			existing.checkType = checkType
		}
		byID[id] = existing
		for i := range sources {
			if sources[i].id == id {
				sources[i] = existing
				break
			}
		}
		return sources
	}
	if strings.TrimSpace(checkType) == "" {
		checkType = agent.CheckTypeUnit
	}
	src := reportCriterionSource{
		id: id, stepID: stepID, category: category, required: required,
		expected: expected, checkType: checkType,
	}
	byID[id] = src
	return append(sources, src)
}

func buildReportCriteria(brief *agent.Brief, evaluation *agent.EvaluationReport, evidence *agent.VerificationReport) ([]ReportCriterion, []ReportMissingCheck, string, string) {
	sources, byID := reportCriteriaFromBrief(brief)
	evalFinding := make(map[string]agent.EvaluationFinding)
	missingJudged := make(map[string]bool)
	if evaluation != nil {
		for _, id := range evaluation.MissingCriteria {
			missingJudged[id] = true
		}
		for _, finding := range evaluation.Findings {
			evalFinding[finding.CriterionID] = finding
			checkType := agent.CheckTypeUnit
			if evidence != nil {
				for _, check := range evidence.Checks {
					if check.CriterionID == finding.CriterionID && strings.TrimSpace(check.CheckType) != "" {
						checkType = check.CheckType
						break
					}
				}
			}
			sources = ensureCriterionSource(sources, byID, finding.CriterionID, finding.StepID,
				finding.Category, finding.Required, finding.Expected, checkType)
		}
	}
	checksByCriterion := make(map[string][]agent.EvidenceCheck)
	if evidence != nil {
		for _, check := range evidence.Checks {
			if strings.TrimSpace(check.CriterionID) == "" {
				continue
			}
			checksByCriterion[check.CriterionID] = append(checksByCriterion[check.CriterionID], check)
			if _, ok := byID[check.CriterionID]; !ok {
				sources = ensureCriterionSource(sources, byID, check.CriterionID, check.StepID,
					check.Category, check.Required, "", check.CheckType)
			}
		}
	}

	criteria := make([]ReportCriterion, 0, len(sources))
	missing := make([]ReportMissingCheck, 0)
	for _, src := range sources {
		checks := append([]agent.EvidenceCheck{}, checksByCriterion[src.id]...)
		finding, hasFinding := evalFinding[src.id]
		criterion := ReportCriterion{
			ID: src.id, StepID: src.stepID, Category: src.category, Required: src.required,
			Expected: src.expected, Checks: checks, EvidenceRefs: []string{},
		}
		if hasFinding {
			criterion.Status = finding.Status
			if criterion.Status == "" {
				criterion.Status = agent.FindingStatusUnverified
			}
			criterion.Finding = finding.Finding
			criterion.EvidenceRefs = append([]string{}, finding.EvidenceRefs...)
			criterion.Missing = missingJudged[src.id]
		} else {
			criterion.Missing = true
			if criterion.Expected == "" {
				criterion.Expected = "Criterion " + src.id
			}
			failed := false
			for _, check := range checks {
				if check.Status == agent.EvidenceStatusFailed || check.Status == agent.EvidenceStatusTimedOut || check.Status == agent.EvidenceStatusError {
					failed = true
					break
				}
			}
			if failed {
				criterion.Status = agent.FindingStatusNotMet
				criterion.Finding = "A required verification check failed; no independent Judge finding was recorded."
			} else if evaluation == nil && len(checks) > 0 {
				criterion.Status = agent.FindingStatusUnverified
				criterion.Finding = "Verification ran, but no independent Judge finding was recorded."
			} else {
				criterion.Status = agent.FindingStatusUnverified
				criterion.Finding = "No Judge finding or verification check was recorded for this criterion."
			}
		}
		criteria = append(criteria, criterion)

		if src.required && criterion.Status != agent.FindingStatusMet {
			failedChecks := 0
			for _, check := range checks {
				if !check.Required {
					continue
				}
				if check.Status == agent.EvidenceStatusPassed {
					continue
				}
				status := check.Status
				switch status {
				case agent.EvidenceStatusFailed, agent.EvidenceStatusTimedOut, agent.EvidenceStatusError,
					agent.EvidenceStatusDenied, agent.EvidenceStatusCancelled, agent.EvidenceStatusSkipped:
				default:
					status = agent.EvidenceStatusUnavailable
				}
				reason := strings.TrimSpace(check.Reason)
				if reason == "" {
					reason = strings.TrimSpace(check.Output)
				}
				if reason == "" {
					reason = "check status: " + check.Status
				}
				if len(reason) > 500 {
					reason = reason[:500]
				}
				missing = append(missing, ReportMissingCheck{
					CriterionID: src.id, StepID: check.StepID, CheckType: check.CheckType,
					Status: status, Required: true, Reason: reason,
				})
				failedChecks++
			}
			if failedChecks == 0 {
				reason := strings.TrimSpace(criterion.Finding)
				if reason == "" {
					reason = "No verification check covers the expected behavior."
				}
				missing = append(missing, ReportMissingCheck{
					CriterionID: src.id, StepID: src.stepID, CheckType: src.checkType,
					Status: agent.EvidenceStatusUnavailable, Required: true, Reason: reason,
				})
			}
		}
	}
	if missing == nil {
		missing = []ReportMissingCheck{}
	}
	return criteria, missing, sourcesDigest(brief), sourcesObjective(brief)
}

func sourcesObjective(brief *agent.Brief) string {
	if brief == nil {
		return ""
	}
	if strings.TrimSpace(brief.ObjectiveHash) != "" {
		return brief.ObjectiveHash
	}
	return agent.ObjectiveHash(brief.Goal)
}

func sourcesDigest(brief *agent.Brief) string {
	if brief == nil {
		return ""
	}
	return agent.CriteriaDigest(brief.Criteria)
}

func mapEvaluationVerdict(verdict string) string {
	switch verdict {
	case agent.EvaluationVerdictVerified:
		return ReportStatusPassed
	case agent.EvaluationVerdictFailed:
		return ReportStatusFailed
	case agent.EvaluationVerdictBlocked:
		return ReportStatusBlocked
	case agent.EvaluationVerdictIncomplete:
		return ReportStatusIncomplete
	case agent.EvaluationVerdictCancelled:
		return ReportStatusCancelled
	default:
		return ReportStatusIncomplete
	}
}

func deriveReportStatus(in *ReportInput, criteria []ReportCriterion) (string, string) {
	// A failing Captain verdict is never overridden by a passing Judge.
	if in.CaptainVerdict == "fail" {
		return ReportStatusFailed, "The Force Captain reported a failing verdict."
	}
	if in.Evaluation != nil {
		return mapEvaluationVerdict(in.Evaluation.Verdict), strings.TrimSpace(in.Evaluation.Reason)
	}
	if in.Evidence != nil {
		switch in.Evidence.Status {
		case agent.VerificationStatusFailed:
			return ReportStatusFailed, strings.TrimSpace(in.Evidence.Reason)
		case agent.VerificationStatusBlocked:
			return ReportStatusBlocked, strings.TrimSpace(in.Evidence.Reason)
		case agent.VerificationStatusCancelled:
			return ReportStatusCancelled, strings.TrimSpace(in.Evidence.Reason)
		case agent.VerificationStatusConflict, agent.VerificationStatusIncomplete:
			return ReportStatusIncomplete, strings.TrimSpace(in.Evidence.Reason)
		}
	}
	if in.CaptainVerdict == "pass" && len(criteria) == 0 {
		return ReportStatusPassed, ""
	}
	if in.Evidence != nil && len(criteria) == 0 && in.Evaluation == nil {
		if in.Evidence.Status == agent.VerificationStatusPassed {
			return ReportStatusPassed, ""
		}
	}
	if len(criteria) > 0 {
		return ReportStatusIncomplete, "Verification evidence and independent judgment are unavailable for the frozen criteria."
	}
	return ReportStatusIncomplete, "Independent evaluation is unavailable for this turn."
}

func buildReportSummary(in *ReportInput, status, reason string) string {
	if in.CaptainVerdict == "fail" {
		summary := "Captain verdict: FAIL."
		if reason != "" {
			summary += " " + reason
		}
		return summary
	}
	if in.Evaluation != nil && strings.TrimSpace(in.Evaluation.Summary) != "" {
		return strings.TrimSpace(in.Evaluation.Summary)
	}
	if in.CaptainVerdict != "" {
		summary := fmt.Sprintf("Captain verdict: %s.", strings.ToUpper(in.CaptainVerdict))
		if reason != "" {
			summary += " " + reason
		}
		return summary
	}
	if in.Evidence != nil {
		summary := fmt.Sprintf("Verification status: %s.", in.Evidence.Status)
		if reason != "" {
			summary += " " + reason
		}
		return summary
	}
	switch status {
	case ReportStatusPassed:
		return "The candidate passed the recorded review."
	case ReportStatusCancelled:
		return "Verification or judgment was cancelled."
	default:
		if reason != "" {
			return reason
		}
		return "The report is incomplete; review the unresolved checks before relying on this result."
	}
}

func reportUsageFromModelCalls(records []db.ModelCallRecord) ReportUsage {
	usage := ReportUsage{Calls: make([]ReportUsageCall, 0, len(records))}
	var priced bool
	var costSum float64
	for _, rec := range records {
		call := ReportUsageCall{
			ID: rec.ID, Role: reportRole(rec.Role), Attempt: rec.Attempt,
			ModelID: rec.ModelID, Status: rec.Status,
			InputTokens: rec.InputTokens, OutputTokens: rec.OutputTokens,
			CacheReadTokens: rec.CacheReadTokens, CacheCreationTokens: rec.CacheCreationTokens,
			CostUSD: rec.CostUSD,
		}
		if rec.ProviderID != nil {
			call.ProviderID = *rec.ProviderID
		}
		if rec.FallbackOfCallID != nil {
			call.FallbackOfCallID = *rec.FallbackOfCallID
		}
		if call.Status == "" {
			call.Status = agent.ModelCallStatusCompleted
		}
		if call.Attempt <= 0 {
			call.Attempt = 1
		}
		if call.CostUSD != nil {
			priced = true
			costSum += *call.CostUSD
		}
		usage.Calls = append(usage.Calls, call)
		usage.InputTokens += call.InputTokens
		usage.OutputTokens += call.OutputTokens
		usage.CacheReadTokens += call.CacheReadTokens
		usage.CacheCreationTokens += call.CacheCreationTokens
	}
	if priced {
		usage.CostUSD = &costSum
	}
	return usage
}

func normalizeReportUsage(in *ReportUsage) ReportUsage {
	if in == nil {
		return ReportUsage{Calls: []ReportUsageCall{}}
	}
	out := *in
	out.Calls = make([]ReportUsageCall, 0, len(in.Calls))
	var priced bool
	var costSum float64
	for _, call := range in.Calls {
		cp := call
		cp.Role = reportRole(cp.Role)
		if cp.Attempt <= 0 {
			cp.Attempt = 1
		}
		out.Calls = append(out.Calls, cp)
		if cp.CostUSD != nil {
			priced = true
			costSum += *cp.CostUSD
		}
	}
	if priced {
		out.CostUSD = &costSum
	}
	return out
}

func reportFallbackCallsFromModelCalls(records []db.ModelCallRecord) []ReportFallbackCall {
	byID := make(map[string]db.ModelCallRecord, len(records))
	for _, rec := range records {
		byID[rec.ID] = rec
	}
	out := make([]ReportFallbackCall, 0)
	for _, rec := range records {
		if rec.FallbackOfCallID == nil || strings.TrimSpace(*rec.FallbackOfCallID) == "" {
			continue
		}
		destination := ReportEndpoint{ModelID: rec.ModelID}
		if rec.ProviderID != nil {
			destination.ProviderID = *rec.ProviderID
		}
		call := ReportFallbackCall{
			CallID: rec.ID, Role: reportRole(rec.Role), Destination: destination,
			Reason: "fallback", Skipped: false,
		}
		if source, ok := byID[*rec.FallbackOfCallID]; ok {
			endpoint := ReportEndpoint{ModelID: source.ModelID}
			if source.ProviderID != nil {
				endpoint.ProviderID = *source.ProviderID
			}
			call.Source = &endpoint
		}
		out = append(out, call)
	}
	return out
}

func reportFallbackCalls(in *ReportInput, records []db.ModelCallRecord) []ReportFallbackCall {
	out := make([]ReportFallbackCall, 0)
	seen := make(map[string]bool)
	add := func(call ReportFallbackCall) {
		call.Role = reportRole(call.Role)
		key := call.Role + "\x00" + call.Destination.ProviderID + "\x00" + call.Destination.ModelID
		if call.Source != nil {
			key += "\x00" + call.Source.ProviderID + "\x00" + call.Source.ModelID
		}
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, call)
	}
	for _, event := range in.FallbackEvents {
		call := ReportFallbackCall{
			Role:        reportRole(event.Role),
			Source:      &ReportEndpoint{ProviderID: event.Source.ProviderID, ModelID: event.Source.ModelID},
			Destination: ReportEndpoint{ProviderID: event.Destination.ProviderID, ModelID: event.Destination.ModelID},
			Reason:      strings.TrimSpace(event.Reason), Skipped: event.Skipped, Message: event.Message,
		}
		add(call)
	}
	for _, call := range in.FallbackCalls {
		add(call)
	}
	for _, call := range reportFallbackCallsFromModelCalls(records) {
		add(call)
	}
	return out
}

func reportCorrectionsForInput(ctx context.Context, s *ReportsService, in *ReportInput) ReportCorrections {
	if in.Corrections != nil {
		return normalizeReportCorrections(in.Corrections, reportFirstNonEmpty(in.RunID, in.ForceRunID))
	}
	if s != nil && s.q != nil && strings.TrimSpace(in.RunID) != "" {
		if state, err := s.q.GetRunCorrectionState(ctx, in.RunID); err == nil && state != nil && state.UpdatedAt != "" {
			return normalizeReportCorrections(&ReportCorrections{
				Limit: state.Limit, Used: state.Used, Remaining: state.Remaining,
				Verdict: state.Verdict, StopReason: state.StopReason,
			}, in.RunID)
		}
	}
	return ReportCorrections{Events: []agent.CorrectionEvent{}}
}

func reportFirstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// Create builds and persists a report from trusted Go inputs.
func (s *ReportsService) Create(ctx context.Context, in ReportInput) (*ReportDTO, error) {
	if s == nil || s.q == nil {
		return nil, UnprocessableErr("Report service is not configured")
	}
	kind := strings.TrimSpace(in.Kind)
	if kind == "" {
		kind = ReportKindCode
	}
	if kind != ReportKindCode && kind != ReportKindForce {
		return nil, ValidationErr("report kind must be code or force")
	}
	in.Kind = kind
	in.SessionID = strings.TrimSpace(in.SessionID)
	in.RunID = strings.TrimSpace(in.RunID)
	in.ForceRunID = strings.TrimSpace(in.ForceRunID)
	in.WorkspaceID = strings.TrimSpace(in.WorkspaceID)
	in.SnapshotID = strings.TrimSpace(in.SnapshotID)
	in.Goal = strings.TrimSpace(in.Goal)
	in.CaptainVerdict = strings.ToLower(strings.TrimSpace(in.CaptainVerdict))
	if in.CaptainVerdict != "" && in.CaptainVerdict != "pass" && in.CaptainVerdict != "fail" {
		return nil, ValidationErr("captain verdict must be pass or fail")
	}
	in.Evidence = normalizeReportEvidence(in.Evidence)
	in.Evaluation = normalizeReportEvaluation(in.Evaluation)
	if digest := strings.TrimSpace(in.Candidate.CandidateDigest); digest != "" {
		if in.Evidence != nil && strings.TrimSpace(in.Evidence.Candidate.CandidateDigest) != "" &&
			in.Evidence.Candidate.CandidateDigest != digest {
			return nil, ValidationErr("verification evidence belongs to a different candidate")
		}
		if in.Evaluation != nil && strings.TrimSpace(in.Evaluation.Candidate.CandidateDigest) != "" &&
			in.Evaluation.Candidate.CandidateDigest != digest {
			return nil, ValidationErr("Judge evaluation belongs to a different candidate")
		}
	}

	candidate := in.Candidate
	if strings.TrimSpace(candidate.CandidateDigest) == "" && in.Evaluation != nil {
		candidate = in.Evaluation.Candidate
	}
	if strings.TrimSpace(candidate.CandidateDigest) == "" && in.Evidence != nil {
		candidate = in.Evidence.Candidate
	}
	if strings.TrimSpace(candidate.CandidateDigest) == "" {
		return nil, ValidationErr("candidate identity is required for a report")
	}
	if candidate.Kind == "" {
		candidate.Kind = "workspace"
	}
	if brief := in.Brief; brief != nil {
		if in.Goal == "" {
			in.Goal = strings.TrimSpace(brief.Goal)
		}
		if candidate.BriefVersion == 0 {
			candidate.BriefVersion = brief.Version
		}
		if candidate.ObjectiveHash == "" {
			candidate.ObjectiveHash = sourcesObjective(brief)
		}
		if candidate.CriteriaDigest == "" {
			candidate.CriteriaDigest = sourcesDigest(brief)
		}
	}
	if candidate.ObjectiveHash == "" && in.Evaluation != nil {
		candidate.ObjectiveHash = in.Evaluation.ObjectiveHash
	}
	if candidate.CriteriaDigest == "" && in.Evaluation != nil {
		candidate.CriteriaDigest = in.Evaluation.CriteriaDigest
	}
	in.Candidate = candidate

	criteria, missing, _, _ := buildReportCriteria(in.Brief, in.Evaluation, in.Evidence)
	status, reason := deriveReportStatus(&in, criteria)
	summary := buildReportSummary(&in, status, reason)

	diff, truncated := boundReportText(in.CandidateDiff, MaxReportDiffChars)
	if truncated {
		in.DiffTruncated = true
	}
	changedFiles := normalizeStringSlice(in.ChangedFiles, true)

	var records []db.ModelCallRecord
	if in.Usage == nil {
		var err error
		if in.ForceRunID != "" {
			records, err = s.q.ListModelCallsByForceRun(ctx, in.ForceRunID)
		} else if in.RunID != "" {
			records, err = s.q.ListModelCallsByParentRun(ctx, in.RunID)
		}
		if err != nil {
			return nil, err
		}
	}
	var usage ReportUsage
	if in.Usage != nil {
		usage = normalizeReportUsage(in.Usage)
	} else {
		usage = reportUsageFromModelCalls(records)
	}
	fallbacks := reportFallbackCalls(&in, records)
	corrections := reportCorrectionsForInput(ctx, s, &in)
	if corrections.Limit < 0 || corrections.Limit > 2 {
		corrections = normalizeReportCorrections(&corrections, reportFirstNonEmpty(in.RunID, in.ForceRunID))
	}
	if in.BriefVersion == 0 && in.Brief != nil {
		in.BriefVersion = in.Brief.Version
	}
	if in.ObjectiveHash == "" {
		in.ObjectiveHash = candidate.ObjectiveHash
	}
	if in.CriteriaDigest == "" {
		in.CriteriaDigest = candidate.CriteriaDigest
	}

	snapshotID := strings.TrimSpace(in.SnapshotID)
	if kind == ReportKindCode && snapshotID == "" && in.WorkspaceID != "" && s.snapshots != nil {
		if diff, derr := s.snapshots.Diff(ctx, in.WorkspaceID, DiffOptions{}); derr == nil && diff != nil {
			snapshotID = diff.SnapshotID
		}
	}
	if kind == ReportKindForce && strings.TrimSpace(in.SelectionDigest) == "" && in.ForceRunID != "" {
		if digest, derr := s.SelectionDigestForForce(ctx, in.ForceRunID, in.SelectionWorkerIDs); derr == nil {
			in.SelectionDigest = digest
		}
	}

	now := reportNow()
	id := agent.NewVerificationID("rep")
	doc := &ReportDTO{
		ID: id, Kind: kind, SessionID: in.SessionID, RunID: in.RunID,
		ForceRunID: in.ForceRunID, WorkspaceID: in.WorkspaceID, Goal: in.Goal,
		BriefVersion: in.BriefVersion, ObjectiveHash: in.ObjectiveHash,
		CriteriaDigest: in.CriteriaDigest, Candidate: candidate,
		CandidateDiff: diff, ChangedFiles: changedFiles, DiffTruncated: in.DiffTruncated,
		Status: status, Summary: summary, Reason: reason, CaptainVerdict: in.CaptainVerdict,
		Criteria: criteria, Evidence: in.Evidence, Evaluation: in.Evaluation,
		MissingChecks: missing, Corrections: corrections, FallbackCalls: fallbacks,
		Usage: usage, Review: ReportReview{Status: ReviewStatusPending},
		Stale: false, VerdictValid: true, CreatedAt: now, UpdatedAt: now,
	}
	if strings.TrimSpace(in.SelectionDigest) != "" {
		ids := normalizeStringSlice(in.SelectionWorkerIDs, true)
		sort.Strings(ids)
		doc.Selection = &ReportSelection{WorkerIDs: ids, Digest: strings.TrimSpace(in.SelectionDigest)}
	}
	if doc.Corrections.Events == nil {
		doc.Corrections.Events = []agent.CorrectionEvent{}
	}
	if doc.MissingChecks == nil {
		doc.MissingChecks = []ReportMissingCheck{}
	}
	if doc.FallbackCalls == nil {
		doc.FallbackCalls = []ReportFallbackCall{}
	}
	if err := s.persistReportWithSnapshot(ctx, doc, snapshotID); err != nil {
		return nil, err
	}
	return doc, nil
}

func optionalString(value string) *string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	v := strings.TrimSpace(value)
	return &v
}

func reportRecordFor(doc *ReportDTO, existing *db.ReportRecord) (*db.ReportRecord, error) {
	payload, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	workerJSON := "[]"
	selectionDigest := ""
	if doc.Selection != nil {
		selectionDigest = doc.Selection.Digest
		if raw, merr := json.Marshal(doc.Selection.WorkerIDs); merr == nil {
			workerJSON = string(raw)
		}
	}
	rec := &db.ReportRecord{
		ID: doc.ID, SessionID: optionalString(doc.SessionID), RunID: optionalString(doc.RunID),
		ForceRunID: optionalString(doc.ForceRunID), WorkspaceID: optionalString(doc.WorkspaceID),
		Kind: doc.Kind, Status: doc.Status, CandidateDigest: doc.Candidate.CandidateDigest,
		SelectionDigest: selectionDigest, SnapshotID: existingSnapshot(existing),
		ForceWorkerIDsJS: workerJSON, BriefVersion: doc.BriefVersion,
		ObjectiveHash: doc.ObjectiveHash, CriteriaDigest: doc.CriteriaDigest,
		PayloadJSON: string(payload), ReviewStatus: doc.Review.Status, ReviewNote: doc.Review.Note,
		ReviewedAt: doc.Review.ReviewedAt, Stale: doc.Stale, StaleReason: doc.StaleReason,
		CreatedAt: doc.CreatedAt, UpdatedAt: doc.UpdatedAt,
	}
	if existing != nil {
		rec.SnapshotID = existing.SnapshotID
		if existing.CreatedAt != "" {
			rec.CreatedAt = existing.CreatedAt
		}
	}
	return rec, nil
}

func existingSnapshot(existing *db.ReportRecord) string {
	if existing != nil {
		return existing.SnapshotID
	}
	return ""
}

func (s *ReportsService) persistReportWithSnapshot(ctx context.Context, doc *ReportDTO, snapshotID string) error {
	rec, err := reportRecordFor(doc, &db.ReportRecord{SnapshotID: strings.TrimSpace(snapshotID)})
	if err != nil {
		return err
	}
	rec.SnapshotID = strings.TrimSpace(snapshotID)
	return s.q.CreateReport(ctx, rec)
}

func hydrateReport(rec *db.ReportRecord, doc *ReportDTO) *ReportDTO {
	if doc == nil {
		doc = &ReportDTO{}
	}
	doc.ID = rec.ID
	doc.Kind = rec.Kind
	if rec.SessionID != nil {
		doc.SessionID = *rec.SessionID
	} else {
		doc.SessionID = ""
	}
	if rec.RunID != nil {
		doc.RunID = *rec.RunID
	} else {
		doc.RunID = ""
	}
	if rec.ForceRunID != nil {
		doc.ForceRunID = *rec.ForceRunID
	} else {
		doc.ForceRunID = ""
	}
	if rec.WorkspaceID != nil {
		doc.WorkspaceID = *rec.WorkspaceID
	} else {
		doc.WorkspaceID = ""
	}
	doc.Status = rec.Status
	doc.BriefVersion = rec.BriefVersion
	doc.ObjectiveHash = rec.ObjectiveHash
	doc.CriteriaDigest = rec.CriteriaDigest
	doc.Review.Status = rec.ReviewStatus
	doc.Review.Note = rec.ReviewNote
	doc.Review.ReviewedAt = rec.ReviewedAt
	if doc.Review.Status == "" {
		doc.Review.Status = ReviewStatusPending
	}
	doc.Stale = rec.Stale
	doc.StaleReason = rec.StaleReason
	doc.VerdictValid = !rec.Stale
	if doc.CreatedAt == "" {
		doc.CreatedAt = rec.CreatedAt
	}
	doc.UpdatedAt = rec.UpdatedAt
	if doc.ChangedFiles == nil {
		doc.ChangedFiles = []string{}
	}
	if doc.Criteria == nil {
		doc.Criteria = []ReportCriterion{}
	}
	for i := range doc.Criteria {
		if doc.Criteria[i].EvidenceRefs == nil {
			doc.Criteria[i].EvidenceRefs = []string{}
		}
		if doc.Criteria[i].Checks == nil {
			doc.Criteria[i].Checks = []agent.EvidenceCheck{}
		}
	}
	if doc.MissingChecks == nil {
		doc.MissingChecks = []ReportMissingCheck{}
	}
	if doc.Corrections.Events == nil {
		doc.Corrections.Events = []agent.CorrectionEvent{}
	}
	if doc.FallbackCalls == nil {
		doc.FallbackCalls = []ReportFallbackCall{}
	}
	if doc.Usage.Calls == nil {
		doc.Usage.Calls = []ReportUsageCall{}
	}
	return doc
}

func decodeReport(rec *db.ReportRecord) (*ReportDTO, error) {
	doc := &ReportDTO{}
	if strings.TrimSpace(rec.PayloadJSON) != "" {
		if err := json.Unmarshal([]byte(rec.PayloadJSON), doc); err != nil {
			return nil, fmt.Errorf("decode report %s: %w", rec.ID, err)
		}
	}
	return hydrateReport(rec, doc), nil
}

func selectionDigestFromRecord(rec *db.ReportRecord) string {
	return strings.TrimSpace(rec.SelectionDigest)
}

func (s *ReportsService) markStaleRecord(ctx context.Context, rec *db.ReportRecord, doc *ReportDTO, reason string) error {
	if rec.Stale && rec.StaleReason == reason && !doc.VerdictValid {
		return nil
	}
	doc.Stale = true
	doc.StaleReason = reason
	doc.VerdictValid = false
	doc.UpdatedAt = reportNow()
	rec.Stale = true
	rec.StaleReason = reason
	rec.UpdatedAt = doc.UpdatedAt
	payload, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	rec.PayloadJSON = string(payload)
	return s.q.UpdateReportState(ctx, rec)
}

type revalidateSnapshotEntry struct {
	id       string
	notFound bool
	err      error
}

type revalidateDigestEntry struct {
	digest   string
	notFound bool
	err      error
}

type reportRevalidateCache struct {
	codeSnapshots map[string]revalidateSnapshotEntry
	codeDigests   map[string]revalidateDigestEntry
	forceDigests  map[string]revalidateDigestEntry
}

func newReportRevalidateCache() *reportRevalidateCache {
	return &reportRevalidateCache{
		codeSnapshots: make(map[string]revalidateSnapshotEntry),
		codeDigests:   make(map[string]revalidateDigestEntry),
		forceDigests:  make(map[string]revalidateDigestEntry),
	}
}

func (s *ReportsService) currentWorkspaceSnapshot(ctx context.Context, workspaceID string, cache *reportRevalidateCache) (string, bool, error) {
	if entry, ok := cache.codeSnapshots[workspaceID]; ok {
		return entry.id, entry.notFound, entry.err
	}
	var entry revalidateSnapshotEntry
	if s.snapshots == nil {
		entry.err = errors.New("snapshot service unavailable")
	} else if current, err := s.snapshots.Diff(ctx, workspaceID, DiffOptions{}); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			entry.notFound = true
		} else {
			entry.err = err
		}
	} else if current != nil {
		entry.id = current.SnapshotID
	}
	cache.codeSnapshots[workspaceID] = entry
	return entry.id, entry.notFound, entry.err
}

func (s *ReportsService) currentWorkspaceContentDigest(ctx context.Context, workspaceID string, cache *reportRevalidateCache) (string, bool, error) {
	if entry, ok := cache.codeDigests[workspaceID]; ok {
		return entry.digest, entry.notFound, entry.err
	}
	var entry revalidateDigestEntry
	ws, err := s.q.GetWorkspace(ctx, workspaceID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			entry.notFound = true
		} else {
			entry.err = err
		}
	} else if digest, derr := agent.DigestCandidateDir(ws.LocalPath); derr != nil {
		entry.err = derr
	} else {
		entry.digest = digest
	}
	cache.codeDigests[workspaceID] = entry
	return entry.digest, entry.notFound, entry.err
}

func (s *ReportsService) currentForceSelectionDigest(ctx context.Context, forceRunID string, workerIDs []string, cache *reportRevalidateCache) (string, error) {
	ids := append([]string(nil), workerIDs...)
	sort.Strings(ids)
	key := forceRunID + "\x00" + strings.Join(ids, "\x00")
	if entry, ok := cache.forceDigests[key]; ok {
		return entry.digest, entry.err
	}
	digest, err := s.SelectionDigestForForce(ctx, forceRunID, workerIDs)
	cache.forceDigests[key] = revalidateDigestEntry{digest: digest, err: err}
	return digest, err
}

func (s *ReportsService) revalidate(ctx context.Context, rec *db.ReportRecord, doc *ReportDTO, cache *reportRevalidateCache) error {
	if doc.Stale {
		rec.Stale = true
		rec.StaleReason = doc.StaleReason
		return nil
	}
	if cache == nil {
		cache = newReportRevalidateCache()
	}
	switch doc.Kind {
	case ReportKindForce:
		if doc.ForceRunID == "" {
			return s.markStaleRecord(ctx, rec, doc, "selection_changed")
		}
		workerIDs := []string{}
		if doc.Selection != nil {
			workerIDs = doc.Selection.WorkerIDs
		}
		digest, err := s.currentForceSelectionDigest(ctx, doc.ForceRunID, workerIDs, cache)
		if err != nil || digest != selectionDigestFromRecord(rec) {
			return s.markStaleRecord(ctx, rec, doc, "diff_changed")
		}
	case ReportKindCode:
		if doc.WorkspaceID == "" || s.snapshots == nil {
			return nil
		}
		if rec.SnapshotID != "" {
			current, notFound, err := s.currentWorkspaceSnapshot(ctx, doc.WorkspaceID, cache)
			if err != nil {
				return err
			}
			if notFound || current == "" || current != rec.SnapshotID {
				return s.markStaleRecord(ctx, rec, doc, "diff_changed")
			}
			return nil
		}
		// No git snapshot (for example a non-git workspace): compare a
		// content-based candidate digest instead of skipping stale checks.
		current, notFound, err := s.currentWorkspaceContentDigest(ctx, doc.WorkspaceID, cache)
		if err != nil {
			return err
		}
		if notFound || current == "" || current != rec.CandidateDigest {
			return s.markStaleRecord(ctx, rec, doc, "diff_changed")
		}
	}
	return nil
}

func (s *ReportsService) loadAndRevalidate(ctx context.Context, id string) (*db.ReportRecord, *ReportDTO, error) {
	if s == nil || s.q == nil {
		return nil, nil, UnprocessableErr("Report service is not configured")
	}
	rec, err := s.q.GetReport(ctx, strings.TrimSpace(id))
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, nil, NotFoundErr("Report not found")
		}
		return nil, nil, err
	}
	doc, err := decodeReport(rec)
	if err != nil {
		return nil, nil, err
	}
	if err := s.revalidate(ctx, rec, doc, nil); err != nil {
		return nil, nil, err
	}
	return rec, doc, nil
}

// Get returns one persisted report, revalidated against the current candidate
// so a changed diff or selection marks it stale and invalidates its verdict.
func (s *ReportsService) Get(ctx context.Context, id string) (*ReportDTO, error) {
	_, doc, err := s.loadAndRevalidate(ctx, id)
	if err != nil {
		return nil, err
	}
	return doc, nil
}

// Review records an explicit human accept or change request. It never performs
// a Git action, commit, push or Force Apply. Stale reports reject with 409.
func (s *ReportsService) Review(ctx context.Context, id, action, note string) (*ReportDTO, error) {
	action = strings.TrimSpace(action)
	if action != ReviewActionAccept && action != ReviewActionRequestChanges {
		return nil, ValidationErr("action must be accept or request_changes")
	}
	note = strings.TrimSpace(note)
	if len([]rune(note)) > MaxReportReviewNoteChars {
		return nil, ValidationErr("note must be at most %d characters", MaxReportReviewNoteChars)
	}
	rec, doc, err := s.loadAndRevalidate(ctx, id)
	if err != nil {
		return nil, err
	}
	if doc.Stale {
		return nil, &ServiceError{
			Kind:    ErrConflict,
			Message: "Report is stale; the candidate or selection changed after the verdict",
			Details: map[string]any{"stale": true, "stale_reason": doc.StaleReason},
		}
	}
	if action == ReviewActionAccept {
		doc.Review.Status = ReviewStatusAccepted
	} else {
		doc.Review.Status = ReviewStatusChangesRequested
	}
	doc.Review.Note = note
	now := reportNow()
	doc.Review.ReviewedAt = now
	doc.UpdatedAt = now
	rec.ReviewStatus = doc.Review.Status
	rec.ReviewNote = doc.Review.Note
	rec.ReviewedAt = doc.Review.ReviewedAt
	rec.UpdatedAt = doc.UpdatedAt
	payload, merr := json.Marshal(doc)
	if merr != nil {
		return nil, merr
	}
	rec.PayloadJSON = string(payload)
	if err := s.q.UpdateReportState(ctx, rec); err != nil {
		return nil, err
	}
	return doc, nil
}

// ListBySession returns a session's persisted reports newest-first.
func (s *ReportsService) ListBySession(ctx context.Context, sessionID string) ([]ReportDTO, error) {
	if s == nil || s.q == nil {
		return nil, UnprocessableErr("Report service is not configured")
	}
	sessionID = strings.TrimSpace(sessionID)
	if _, err := s.q.GetSession(ctx, sessionID); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, NotFoundErr("Session not found")
		}
		return nil, err
	}
	records, err := s.q.ListReportsBySession(ctx, sessionID, 200)
	if err != nil {
		return nil, err
	}
	cache := newReportRevalidateCache()
	out := make([]ReportDTO, 0, len(records))
	for i := range records {
		rec := &records[i]
		doc, derr := decodeReport(rec)
		if derr != nil {
			return nil, derr
		}
		if rerr := s.revalidate(ctx, rec, doc, cache); rerr != nil {
			return nil, rerr
		}
		out = append(out, *doc)
	}
	return out, nil
}

// LatestForForceRun returns the newest report for a Force run, revalidated.
func (s *ReportsService) LatestForForceRun(ctx context.Context, forceRunID string) (*ReportDTO, error) {
	if s == nil || s.q == nil {
		return nil, UnprocessableErr("Report service is not configured")
	}
	records, err := s.q.ListReportsByForceRun(ctx, strings.TrimSpace(forceRunID), 20)
	if err != nil {
		return nil, err
	}
	if len(records) == 0 {
		return nil, NotFoundErr("Report not found")
	}
	rec := &records[0]
	doc, err := decodeReport(rec)
	if err != nil {
		return nil, err
	}
	if err := s.revalidate(ctx, rec, doc, nil); err != nil {
		return nil, err
	}
	return doc, nil
}

// MarkStale marks a report stale (e.g. a Force selection changed).
func (s *ReportsService) MarkStale(ctx context.Context, id, reason string) error {
	if s == nil || s.q == nil {
		return nil
	}
	rec, err := s.q.GetReport(ctx, strings.TrimSpace(id))
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil
		}
		return err
	}
	doc, err := decodeReport(rec)
	if err != nil {
		return err
	}
	return s.markStaleRecord(ctx, rec, doc, reason)
}

// SelectionDigestForForce computes a deterministic digest over the Force base
// commit and the selected private branch tips. A changed selection, branch tip
// or workspace HEAD invalidates an earlier report/verdict.
func (s *ReportsService) SelectionDigestForForce(ctx context.Context, forceRunID string, workerIDs []string) (string, error) {
	if s == nil || s.q == nil {
		return "", UnprocessableErr("Report service is not configured")
	}
	run, err := s.q.GetForceRun(ctx, strings.TrimSpace(forceRunID))
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return "", NotFoundErr("Force run not found")
		}
		return "", err
	}
	members, err := s.q.ListForceMembers(ctx, run.ID)
	if err != nil {
		return "", err
	}
	byID := make(map[string]db.ForceMember, len(members))
	for _, m := range members {
		byID[m.ID] = m
	}
	var selected []db.ForceMember
	if len(workerIDs) == 0 {
		for _, m := range members {
			if m.Role == "private" && m.BranchName != nil && strings.TrimSpace(*m.BranchName) != "" {
				selected = append(selected, m)
			}
		}
		if len(selected) == 0 {
			return "", UnprocessableErr("Force run has no private branches to review")
		}
	} else {
		seen := make(map[string]bool, len(workerIDs))
		for _, raw := range workerIDs {
			id := strings.TrimSpace(raw)
			if id == "" {
				return "", ValidationErr("worker_ids must not contain blank ids")
			}
			if seen[id] {
				continue
			}
			seen[id] = true
			m, ok := byID[id]
			if !ok {
				return "", NotFoundErr("Member not found: %s", id)
			}
			if m.Role != "private" || m.BranchName == nil || strings.TrimSpace(*m.BranchName) == "" {
				return "", ValidationErr("Only private branches can be reviewed (got %s)", m.Name)
			}
			selected = append(selected, m)
		}
	}
	ws, err := s.q.GetWorkspace(ctx, run.WorkspaceID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return "", NotFoundErr("Workspace not found")
		}
		return "", err
	}
	repoRoot, err := RepoRoot(ctx, "git", ws.LocalPath)
	if err != nil {
		if errors.Is(err, ErrNotGitRepository) {
			return "", UnprocessableErr("Workspace is not a git repository")
		}
		return "", err
	}
	head, err := HeadCommit(ctx, "git", repoRoot)
	if err != nil {
		return "", err
	}
	if head == "" {
		return "", ConflictErr("The workspace has no commits yet")
	}
	parts := make([]string, 0, len(selected)+2)
	parts = append(parts, "run="+run.ID, "head="+head)
	for _, m := range selected {
		branch := strings.TrimSpace(*m.BranchName)
		out, _, gerr := RunGit(ctx, "git", repoRoot, snapshotGitTimeout, nil,
			"rev-parse", "--verify", branch+"^{commit}")
		if gerr != nil {
			return "", ConflictErr("Private branch %s is missing", branch)
		}
		parts = append(parts, "member="+m.ID+";name="+m.Name+";branch="+branch+";tip="+strings.TrimSpace(out))
	}
	sort.Strings(parts)
	h := sha256.New()
	for _, part := range parts {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// RenderDiffText renders a DiffResult into a bounded unified-diff preview for
// report cards. It returns the redacted text and whether it was truncated.
func RenderDiffText(diff *DiffResult, limit int) (string, bool) {
	if diff == nil {
		return "", false
	}
	var b strings.Builder
	writeFileDiff := func(file DiffFile) {
		header := fmt.Sprintf("diff --git a/%s b/%s\n--- a/%s\n+++ b/%s\n", file.Path, file.Path, file.Path, file.Path)
		b.WriteString(header)
		for _, hunk := range file.Hunks {
			b.WriteString(hunk.Header + "\n")
			for _, line := range hunk.Lines {
				switch line.Kind {
				case "add":
					b.WriteString("+")
				case "del":
					b.WriteString("-")
				default:
					b.WriteString(" ")
				}
				b.WriteString(line.Text + "\n")
			}
		}
	}
	for _, file := range diff.Files {
		writeFileDiff(file)
	}
	for _, file := range diff.CollapsedFiles {
		writeFileDiff(file)
	}
	if b.Len() == 0 && diff.Clean {
		return "", false
	}
	return boundReportText(b.String(), limit)
}
