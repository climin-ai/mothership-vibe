package httpapi

import (
	"context"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

// Phase 9 MR-4 — role-start / role-end payloads and the executor change
// summary persisted for follow-up context.

func roleStartPayload(runID string, ev *agent.Event) map[string]any {
	payload := map[string]any{
		"run_id":  runID,
		"role":    ev.Role,
		"attempt": ev.Attempt,
	}
	if ev.RoleBriefVersion > 0 {
		payload["brief_version"] = ev.RoleBriefVersion
	}
	return payload
}

func roleEndPayload(runID string, ev *agent.Event) map[string]any {
	payload := map[string]any{
		"run_id":  runID,
		"role":    ev.Role,
		"attempt": ev.Attempt,
		"status":  ev.RoleStatus,
	}
	if ev.RoleFinishReason != "" {
		payload["finish_reason"] = ev.RoleFinishReason
	}
	if ev.RoleBriefVersion > 0 {
		payload["brief_version"] = ev.RoleBriefVersion
	}
	if ev.RoleSummary != "" {
		payload["summary"] = ev.RoleSummary
	}
	if len(ev.RoleChangedFiles) > 0 {
		payload["changed_files"] = ev.RoleChangedFiles
	}
	return payload
}

// buildChangeSummary returns the executor change summary: the final assistant
// text plus the changed files observed through successful write_file calls
// and, for git workspaces, the pre-turn snapshot diff. It is persisted as a
// data-report marker part so the next planning turn reuses it as context.
func (h *ChatHandler) buildChangeSummary(ctx context.Context, runID string, workspace *db.Workspace, briefVersion int, res agent.RunResult, turnSnapshotID string) *agent.ChangeSummary {
	summary := agent.SummarizeRunMessages(res.NewMessages)
	files := agent.ChangedFilesFromMessages(res.NewMessages)
	if workspace != nil && workspace.IsGitRepo && turnSnapshotID != "" && h.deps.Snapshots != nil {
		dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if diff, err := h.deps.Snapshots.Diff(dctx, workspace.ID, services.DiffOptions{TurnSnapshotID: turnSnapshotID}); err == nil && diff != nil {
			extra := make([]string, 0, len(diff.Files)+len(diff.CollapsedFiles))
			for _, f := range diff.Files {
				extra = append(extra, f.Path)
			}
			for _, f := range diff.CollapsedFiles {
				extra = append(extra, f.Path)
			}
			files = agent.MergeChangedFiles(files, extra...)
		}
	}
	var briefPtr *int
	if briefVersion > 0 {
		v := briefVersion
		briefPtr = &v
	}
	return &agent.ChangeSummary{
		RunID:        runID,
		BriefVersion: briefPtr,
		Status:       agent.RoleEndStatusFor(res, nil, ctx),
		Summary:      summary,
		ChangedFiles: files,
	}
}
