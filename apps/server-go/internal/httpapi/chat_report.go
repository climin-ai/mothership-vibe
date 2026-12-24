package httpapi

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

// Phase 9 MR-16 — build the final report for a completed roles-enabled Code
// turn. The report is bound to the workspace diff snapshot at turn end so a
// later diff change marks it stale; independent verification/judgment data is
// included when Go recorded it (otherwise the honest outcome is incomplete).
func (h *ChatHandler) buildFinalReport(ctx context.Context, session *db.Session, workspace *db.Workspace, runID string, brief *agent.Brief, phase9 *codePhase9Result, fallbackEvents []agent.FallbackEvent) (*services.ReportDTO, error) {
	if h.deps.Reports == nil || brief == nil {
		return nil, nil
	}
	workspaceID := ""
	if session.WorkspaceID != nil {
		workspaceID = *session.WorkspaceID
	}
	diffInfo, derr := h.workspaceCandidateDiff(ctx, workspace)
	if derr != nil {
		slog.Warn("final report diff unavailable", "session", session.ID, "run", runID, "error", derr)
	}

	candidate := agent.CandidateIdentity{Kind: "workspace", WorkspaceID: workspaceID}
	if phase9 != nil && phase9.Candidate.CandidateDigest != "" {
		candidate = phase9.Candidate
		candidate.Kind = "workspace"
		if candidate.WorkspaceID == "" {
			candidate.WorkspaceID = workspaceID
		}
	}
	if candidate.BaseCommit == "" {
		candidate.BaseCommit = diffInfo.Head
	}
	if candidate.CandidateDigest == "" {
		if workspace != nil && workspace.LocalPath != "" {
			digest, gerr := agent.DigestCandidateDir(workspace.LocalPath)
			if gerr == nil {
				candidate.CandidateDigest = digest
				candidate.WorkingDiffDigest = digest
			} else if diffInfo.SnapshotID != "" {
				candidate.CandidateDigest = diffInfo.SnapshotID
				candidate.WorkingDiffDigest = diffInfo.SnapshotID
			} else {
				return nil, fmt.Errorf("candidate identity unavailable: %w", gerr)
			}
		} else if diffInfo.SnapshotID != "" {
			candidate.CandidateDigest = diffInfo.SnapshotID
			candidate.WorkingDiffDigest = diffInfo.SnapshotID
		}
	}
	if candidate.CandidateDigest == "" {
		return nil, fmt.Errorf("candidate identity unavailable for report")
	}
	if candidate.WorkingDiffDigest == "" {
		candidate.WorkingDiffDigest = candidate.CandidateDigest
	}
	candidate.BriefVersion = brief.Version
	candidate.ObjectiveHash = agent.ObjectiveHash(brief.Goal)
	candidate.CriteriaDigest = agent.CriteriaDigest(brief.Criteria)

	corrections := services.ReportCorrections{
		Limit: agent.DefaultCorrectionLimit, Used: 0, Remaining: agent.DefaultCorrectionLimit,
		Events: []agent.CorrectionEvent{},
	}
	if phase9 != nil && phase9.Corrections != nil {
		corrections = *phase9.Corrections
	} else if state, err := h.deps.Queries.GetRunCorrectionState(ctx, runID); err == nil && state != nil && state.UpdatedAt != "" {
		corrections = services.ReportCorrections{
			Limit: state.Limit, Used: state.Used, Remaining: state.Remaining,
			Verdict: state.Verdict, StopReason: state.StopReason,
			Events: []agent.CorrectionEvent{},
		}
	}
	var evidence *agent.VerificationReport
	var evaluation *agent.EvaluationReport
	if phase9 != nil {
		evidence = phase9.Evidence
		evaluation = phase9.Evaluation
	}
	return h.deps.Reports.Create(ctx, services.ReportInput{
		Kind: services.ReportKindCode, SessionID: session.ID, RunID: runID,
		WorkspaceID: workspaceID, SnapshotID: diffInfo.SnapshotID, Goal: brief.Goal,
		BriefVersion: brief.Version, ObjectiveHash: candidate.ObjectiveHash,
		CriteriaDigest: candidate.CriteriaDigest, Brief: brief,
		Candidate: candidate, CandidateDiff: diffInfo.Text, ChangedFiles: diffInfo.ChangedFiles,
		DiffTruncated: diffInfo.Truncated, Evidence: evidence, Evaluation: evaluation,
		Corrections: &corrections, FallbackEvents: fallbackEvents,
	})
}
