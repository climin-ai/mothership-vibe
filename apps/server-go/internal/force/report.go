package force

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

// Phase 9 MR-16 — Force final report assembly.
//
// A Force report is bound to the selected private branches prepared as a
// disposable combined candidate (never applied), the stored Brief, the
// Captain verdict and the run's model-call usage/fallback records. A changed
// worker selection or branch diff marks the earlier verdict stale; accepting a
// report never applies branches (Force Apply remains a separate action).

func (r *Runtime) reportService() *services.ReportsService {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.deps.Reports == nil {
		r.deps.Reports = services.NewReportsService(r.deps.Queries, r.deps.Snapshots)
	}
	return r.deps.Reports
}

// BuildReport builds or reopens the final report for a finished Force run and
// the selected private branches (empty workerIDs = every private branch).
func (r *Runtime) BuildReport(ctx context.Context, runID string, workerIDs []string) (*services.ReportDTO, error) {
	return r.buildReport(ctx, runID, workerIDs, nil)
}

func (r *Runtime) buildReport(ctx context.Context, runID string, workerIDs []string, outcome *forcePhase9Outcome) (*services.ReportDTO, error) {
	if r.deps.Queries == nil || r.deps.Worktrees == nil {
		return nil, services.UnprocessableErr("Force runtime is not configured")
	}
	reports := r.reportService()
	runID = strings.TrimSpace(runID)
	run, err := r.deps.Queries.GetForceRun(ctx, runID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, services.NotFoundErr("Force run not found")
		}
		return nil, err
	}
	if isActiveRunStatus(run.Status) {
		return nil, services.ConflictErr("Force run is not finished")
	}
	// Normalize and validate the selection before looking for an existing
	// report; SelectionDigestForForce rejects unknown/non-private members.
	seen := map[string]bool{}
	requested := make([]string, 0, len(workerIDs))
	for _, raw := range workerIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			return nil, services.ValidationErr("worker_ids must not contain blank ids")
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		requested = append(requested, id)
	}
	selectionDigest, err := reports.SelectionDigestForForce(ctx, runID, requested)
	if err != nil {
		return nil, err
	}
	existing, lerr := reports.LatestForForceRun(ctx, runID)
	if lerr != nil && !errors.Is(lerr, db.ErrNotFound) {
		var se *services.ServiceError
		if !errors.As(lerr, &se) || !errors.Is(se.Kind, services.ErrNotFound) {
			return nil, lerr
		}
	}
	if existing != nil && existing.Selection != nil && existing.Selection.Digest == selectionDigest && !existing.Stale {
		return existing, nil
	}

	var candidate agent.CandidateIdentity
	var closePrepared func()
	if outcome != nil && outcome.Candidate.CandidateDigest != "" && len(requested) == 0 {
		candidate = outcome.Candidate
	} else {
		prepared, perr := r.PrepareVerificationCandidate(ctx, runID, requested)
		if perr != nil {
			return nil, perr
		}
		closePrepared = func() { _ = prepared.Close() }
		candidate = prepared.Identity
	}
	if closePrepared != nil {
		defer closePrepared()
	}
	preparedIDs := make([]string, 0, len(candidate.Branches))
	for _, branch := range candidate.Branches {
		preparedIDs = append(preparedIDs, branch.MemberID)
	}
	sort.Strings(preparedIDs)
	selected := make(map[string]bool, len(preparedIDs))
	for _, id := range preparedIDs {
		selected[id] = true
	}

	_, changedFiles, diffText, truncated, err := r.selectedBranchDiffs(ctx, runID, selected)
	if err != nil {
		return nil, err
	}

	coordSessionID := derefOr(run.CoordinatorSessionID, "")
	if coordSessionID == "" {
		if members, merr := r.deps.Queries.ListForceMembers(ctx, runID); merr == nil {
			for _, m := range members {
				if m.Role == majorName {
					coordSessionID = m.SessionID
					break
				}
			}
		}
	}
	reportBrief := (*agent.Brief)(nil)
	if outcome != nil && outcome.Brief != nil {
		reportBrief = outcome.Brief
	} else if coordSessionID != "" {
		reportBrief = r.loadBriefMarker(ctx, coordSessionID)
	}
	var evidence *agent.VerificationReport
	var evaluation *agent.EvaluationReport
	var corrections *services.ReportCorrections
	var fallbackEvents []agent.FallbackEvent
	phase9RunID := ""
	if outcome != nil {
		phase9RunID = outcome.RunID
		evidence = outcome.Evidence
		evaluation = outcome.Evaluation
		corrections = outcome.Corrections
		fallbackEvents = outcome.FallbackEvents
		if outcome.CandidateDiff != "" {
			diffText = outcome.CandidateDiff
		}
	}

	report, err := reports.Create(ctx, services.ReportInput{
		Kind: services.ReportKindForce, SessionID: coordSessionID, RunID: phase9RunID,
		ForceRunID: run.ID, WorkspaceID: run.WorkspaceID, Goal: run.Goal,
		Brief: reportBrief, Candidate: candidate,
		CandidateDiff: diffText, ChangedFiles: changedFiles, DiffTruncated: truncated,
		Evidence: evidence, Evaluation: evaluation, Corrections: corrections,
		FallbackEvents:     fallbackEvents,
		CaptainVerdict:     derefOr(run.Verdict, ""),
		SelectionWorkerIDs: preparedIDs, SelectionDigest: selectionDigest,
	})
	if err != nil {
		return nil, err
	}
	if existing != nil && !existing.Stale {
		reason := "diff_changed"
		if existing.Selection != nil && existing.Selection.Digest != selectionDigest {
			reason = "selection_changed"
		}
		if merr := reports.MarkStale(ctx, existing.ID, reason); merr != nil {
			return report, nil
		}
	}
	if coordSessionID != "" {
		_ = r.persistMarker(ctx, coordSessionID, "data-review", report)
	}
	return report, nil
}

// selectedBranchDiffs collects the per-private review diffs for the selected
// workers (nil = every private branch) without requiring a finished run status,
// so the active run controller can render the candidate for the Judge.
func (r *Runtime) selectedBranchDiffs(ctx context.Context, runID string, selected map[string]bool) ([]services.DiffFile, []string, string, bool, error) {
	run, err := r.deps.Queries.GetForceRun(ctx, runID)
	if err != nil {
		return nil, nil, "", false, err
	}
	members, err := r.deps.Queries.ListForceMembers(ctx, runID)
	if err != nil {
		return nil, nil, "", false, err
	}
	ws, err := r.deps.Queries.GetWorkspace(ctx, run.WorkspaceID)
	if err != nil {
		return nil, nil, "", false, err
	}
	gitBinary := r.gitBinary()
	repoRoot, err := services.RepoRoot(ctx, gitBinary, ws.LocalPath)
	if err != nil {
		return nil, nil, "", false, err
	}
	head, err := services.HeadCommit(ctx, gitBinary, repoRoot)
	if err != nil {
		return nil, nil, "", false, err
	}
	allFiles := make([]services.DiffFile, 0)
	changedSet := make(map[string]bool)
	for i := range members {
		m := &members[i]
		if m.Role != "private" || m.BranchName == nil || strings.TrimSpace(*m.BranchName) == "" {
			continue
		}
		if selected != nil && !selected[m.ID] {
			continue
		}
		entry, derr := r.privateBranchDiff(ctx, gitBinary, repoRoot, ws.ID, head, m)
		if derr != nil {
			return nil, nil, "", false, derr
		}
		for _, file := range append(append([]services.DiffFile{}, entry.Diff.Files...), entry.Diff.CollapsedFiles...) {
			allFiles = append(allFiles, file)
			changedSet[file.Path] = true
		}
	}
	changedFiles := make([]string, 0, len(changedSet))
	for path := range changedSet {
		changedFiles = append(changedFiles, path)
	}
	sort.Strings(changedFiles)
	diffText, truncated := services.RenderDiffText(&services.DiffResult{
		Clean: len(allFiles) == 0, Files: allFiles,
	}, services.MaxReportDiffChars)
	return allFiles, changedFiles, diffText, truncated, nil
}

func (r *Runtime) selectedBranchDiffText(ctx context.Context, runID string, selected map[string]bool) (string, error) {
	_, _, diffText, _, err := r.selectedBranchDiffs(ctx, runID, selected)
	return diffText, err
}

// LatestReport returns the newest persisted Force report for a run,
// revalidated against the current branch selection/diff.
func (r *Runtime) LatestReport(ctx context.Context, runID string) (*services.ReportDTO, error) {
	return r.reportService().LatestForForceRun(ctx, strings.TrimSpace(runID))
}
