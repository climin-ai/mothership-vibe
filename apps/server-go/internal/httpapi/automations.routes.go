package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/automation"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

func automationClientOr503(w http.ResponseWriter, deps Deps) (*automation.Client, bool) {
	if deps.Automation == nil {
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Automation sidecar unavailable", nil)
		return nil, false
	}
	return deps.Automation, true
}

// writeAutomationError maps automation client, PLAN.md and sidecar errors to
// the standard envelope (docs/API.md §8.1/§8.2/§5.12).
func writeAutomationError(w http.ResponseWriter, err error) {
	var sidecarErr *automation.Error
	switch {
	case errors.Is(err, automation.ErrUnavailable),
		errors.Is(err, context.Canceled),
		errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Automation sidecar unavailable", nil)
	case errors.Is(err, automation.ErrPlanNotRegular), errors.Is(err, automation.ErrPlanTooLarge):
		writeError(w, http.StatusUnprocessableEntity, CodeUnprocessable, err.Error(), nil)
	case errors.As(err, &sidecarErr):
		switch sidecarErr.StatusCode {
		case http.StatusBadRequest:
			writeError(w, http.StatusBadRequest, CodeValidationError, sidecarErr.Message, nil)
		case http.StatusNotFound:
			writeError(w, http.StatusNotFound, CodeNotFound, sidecarErr.Message, nil)
		case http.StatusConflict:
			writeError(w, http.StatusConflict, CodeConflict, sidecarErr.Message, nil)
		case http.StatusUnprocessableEntity:
			writeError(w, http.StatusUnprocessableEntity, CodeUnprocessable, sidecarErr.Message, nil)
		case http.StatusUnauthorized, http.StatusForbidden:
			// Our token or peer was rejected: the sidecar is misconfigured for
			// this launch, not the caller's fault. Never echo the sidecar's
			// auth detail.
			writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Automation sidecar rejected the request", nil)
		default:
			writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Automation sidecar error", nil)
		}
	default:
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Internal server error", nil)
	}
}

// automationSliceDTO is the next PLAN.md slice in API responses.
type automationSliceDTO struct {
	Line          int    `json:"line"`
	Title         string `json:"title"`
	Phase         string `json:"phase,omitempty"`
	VerifyCommand string `json:"verify_command,omitempty"`
}

func toAutomationSliceDTO(slice *automation.Slice) *automationSliceDTO {
	if slice == nil {
		return nil
	}
	return &automationSliceDTO{
		Line:          slice.Line,
		Title:         slice.Title,
		Phase:         slice.Phase,
		VerifyCommand: slice.VerifyCommand,
	}
}

type automationNextInput struct {
	WorkspaceID string `json:"workspace_id"`
}

type automationNextResponse struct {
	HasPlanMD     bool                `json:"has_plan_md"`
	Slice         *automationSliceDTO `json:"slice"`
	PromptContext *string             `json:"prompt_context"`
}

// POST /api/v1/automations/next (docs/API.md §8.1)
//
// Reads the workspace PLAN.md through Go's jailed read, asks the Python
// automation sidecar for the first unchecked slice + prompt context and
// returns them. No PLAN.md → has_plan_md:false; every slice checked →
// slice:null with has_plan_md:true. Sidecar down → 503.
func automationNextHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in automationNextInput
		if err := decodeJSON(r, &in); err != nil {
			writeError(w, http.StatusBadRequest, CodeValidationError, "Malformed JSON body", nil)
			return
		}
		workspaceID := strings.TrimSpace(in.WorkspaceID)
		if workspaceID == "" {
			writeError(w, http.StatusBadRequest, CodeValidationError, "workspace_id is required", nil)
			return
		}
		svc, ok := workspaceServiceOr503(w, deps)
		if !ok {
			return
		}
		ws, err := svc.Get(r.Context(), workspaceID)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		client, ok := automationClientOr503(w, deps)
		if !ok {
			return
		}
		if !ws.IsGitRepo {
			writeError(w, http.StatusUnprocessableEntity, CodeUnprocessable, "Workspace is not a git repository", nil)
			return
		}
		content, err := automation.ReadPlan(ws.LocalPath)
		if err != nil {
			writeAutomationError(w, err)
			return
		}
		res, err := client.Next(r.Context(), automation.NextRequest{
			Content:       content,
			PlanPath:      automation.PlanFileName,
			WorkspacePath: ws.LocalPath,
		})
		if err != nil {
			writeAutomationError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, automationNextResponse{
			HasPlanMD:     res.HasPlanMD,
			Slice:         toAutomationSliceDTO(res.Slice),
			PromptContext: res.PromptContext,
		})
	}
}

type automationCompleteInput struct {
	WorkspaceID string `json:"workspace_id"`
	Line        int    `json:"line"`
	RunID       string `json:"run_id"`
}

type automationCompleteResponse struct {
	WorkspaceID  string              `json:"workspace_id"`
	Line         int                 `json:"line"`
	Checked      bool                `json:"checked"`
	Next         *automationSliceDTO `json:"next"`
	CheckpointID *string             `json:"checkpoint_id,omitempty"`
}

// POST /api/v1/automations/next/complete (docs/API.md §8.2)
//
// Marks one PLAN.md checkbox checked after the agent turn succeeded: Go reads
// PLAN.md, the Python sidecar flips the line and returns the updated text, Go
// writes it back atomically through its jailed write. An already-checked line
// is a 409 CONFLICT (the sidecar's idempotent changed:false).
func automationNextCompleteHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in automationCompleteInput
		if err := decodeJSON(r, &in); err != nil {
			writeError(w, http.StatusBadRequest, CodeValidationError, "Malformed JSON body", nil)
			return
		}
		workspaceID := strings.TrimSpace(in.WorkspaceID)
		if workspaceID == "" {
			writeError(w, http.StatusBadRequest, CodeValidationError, "workspace_id is required", nil)
			return
		}
		if in.Line < 1 {
			writeError(w, http.StatusBadRequest, CodeValidationError, "line must be a positive line number", nil)
			return
		}
		svc, ok := workspaceServiceOr503(w, deps)
		if !ok {
			return
		}
		ws, err := svc.Get(r.Context(), workspaceID)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		client, ok := automationClientOr503(w, deps)
		if !ok {
			return
		}
		content, err := automation.ReadPlan(ws.LocalPath)
		if err != nil {
			writeAutomationError(w, err)
			return
		}
		if content == nil {
			writeError(w, http.StatusConflict, CodeConflict, "This workspace has no PLAN.md", nil)
			return
		}
		res, err := client.Complete(r.Context(), automation.CompleteRequest{
			Content: *content,
			Line:    in.Line,
		})
		if err != nil {
			writeAutomationError(w, err)
			return
		}
		if !res.Changed {
			writeError(w, http.StatusConflict, CodeConflict, "This PLAN.md slice is already checked", nil)
			return
		}
		if err := automation.WritePlan(ws.LocalPath, res.Content); err != nil {
			writeAutomationError(w, err)
			return
		}
		// VB-4: every finished slice gets a named plan_step checkpoint Sam can
		// restore from the timeline. run_id resolves the session; a missing run
		// (old callers/tests) or non-git workspace is skipped.
		var checkpointID *string
		if deps.Snapshots != nil && strings.TrimSpace(in.RunID) != "" {
			title := services.PlanTaskTitle(*content, in.Line)
			snap, cerr := deps.Snapshots.SavePlanStepCheckpoint(r.Context(), ws.ID, in.RunID, title)
			if cerr != nil {
				slog.Warn("plan step checkpoint could not be saved", "workspace", ws.ID, "line", in.Line, "error", cerr)
			} else if snap != nil {
				id := snap.ID
				checkpointID = &id
			}
		}
		writeJSON(w, http.StatusOK, automationCompleteResponse{
			WorkspaceID:  ws.ID,
			Line:         res.Line,
			Checked:      true,
			Next:         toAutomationSliceDTO(res.Next),
			CheckpointID: checkpointID,
		})
	}
}

// workspacePlanTaskDTO is one PLAN.md task in GET /workspaces/{id}/plan.
type workspacePlanTaskDTO struct {
	Line          int    `json:"line"`
	Title         string `json:"title"`
	Checked       bool   `json:"checked"`
	Phase         string `json:"phase,omitempty"`
	VerifyCommand string `json:"verify_command,omitempty"`
}

type workspacePlanResponse struct {
	HasPlanMD      bool                   `json:"has_plan_md"`
	Path           string                 `json:"path"`
	Slices         []workspacePlanTaskDTO `json:"slices"`
	Next           *automationSliceDTO    `json:"next"`
	CompletedCount int                    `json:"completed_count"`
	TotalCount     int                    `json:"total_count"`
}
