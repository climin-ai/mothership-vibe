package httpapi

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/automation"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

func workspaceServiceOr503(w http.ResponseWriter, deps Deps) (*services.WorkspaceService, bool) {
	if deps.Workspaces == nil {
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Workspace service unavailable", nil)
		return nil, false
	}
	return deps.Workspaces, true
}

// GET /api/v1/workspaces
func listWorkspacesHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := workspaceServiceOr503(w, deps)
		if !ok {
			return
		}
		params, err := parseListParams(r)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		items, next, err := svc.List(r.Context(), params, r.URL.Query().Get("q"))
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, newListResponse(items, next))
	}
}

// POST /api/v1/workspaces
func createWorkspaceHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := workspaceServiceOr503(w, deps)
		if !ok {
			return
		}
		var in services.CreateWorkspaceInput
		if err := decodeJSON(r, &in); err != nil {
			writeError(w, http.StatusBadRequest, CodeValidationError, "Malformed JSON body", nil)
			return
		}
		out, err := svc.Create(r.Context(), in)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, out)
	}
}

// GET /api/v1/workspaces/{id}
func getWorkspaceHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := workspaceServiceOr503(w, deps)
		if !ok {
			return
		}
		dto, err := svc.Get(r.Context(), chi.URLParam(r, "id"))
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, dto)
	}
}

// PATCH /api/v1/workspaces/{id}
func updateWorkspaceHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := workspaceServiceOr503(w, deps)
		if !ok {
			return
		}
		var in services.UpdateWorkspaceInput
		if err := decodeJSON(r, &in); err != nil {
			writeError(w, http.StatusBadRequest, CodeValidationError, "Malformed JSON body", nil)
			return
		}
		dto, err := svc.Update(r.Context(), chi.URLParam(r, "id"), in)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, dto)
	}
}

// DELETE /api/v1/workspaces/{id}
func deleteWorkspaceHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := workspaceServiceOr503(w, deps)
		if !ok {
			return
		}
		id := chi.URLParam(r, "id")
		deletedAt, err := svc.Delete(r.Context(), id)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		if deps.Preview != nil {
			deps.Preview.StopWorkspace(id)
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "deleted_at": deletedAt, "files_deleted": false})
	}
}

// GET /api/v1/workspaces/{id}/plan (docs/API.md §5.12)
//
// PLAN.md slice queue for the inspector Files panel and the /next composer
// mode: Go reads the workspace PLAN.md through its jailed read, the Python
// automation sidecar parses the checkboxes and returns every slice plus the
// first unchecked one. Sidecar down → 503.
func workspacePlanHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := workspaceServiceOr503(w, deps)
		if !ok {
			return
		}
		ws, err := svc.Get(r.Context(), chi.URLParam(r, "id"))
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
		res, err := client.Next(r.Context(), automation.NextRequest{
			Content:       content,
			PlanPath:      automation.PlanFileName,
			WorkspacePath: ws.LocalPath,
		})
		if err != nil {
			writeAutomationError(w, err)
			return
		}
		slices := make([]workspacePlanTaskDTO, 0, len(res.Slices))
		for _, task := range res.Slices {
			slices = append(slices, workspacePlanTaskDTO{
				Line:          task.Line,
				Title:         task.Title,
				Checked:       task.Checked,
				Phase:         task.Phase,
				VerifyCommand: task.VerifyCommand,
			})
		}
		completedCount, totalCount := 0, 0
		if content != nil {
			completedCount, totalCount = services.CountPlanCheckboxes(*content)
		}
		writeJSON(w, http.StatusOK, workspacePlanResponse{
			HasPlanMD:      res.HasPlanMD,
			Path:           automation.PlanFileName,
			Slices:         slices,
			Next:           toAutomationSliceDTO(res.Slice),
			CompletedCount: completedCount,
			TotalCount:     totalCount,
		})
	}
}

// POST /api/v1/workspaces/{id}/git/init (docs/API.md §5.x, cockpit.md C3)
//
// Vibe mode offers `git init` on a non-git folder with the user's explicit
// consent — this route is that consent's only executor. Never called
// automatically; already-a-repo is a 409 (a stale row just re-detects).
func initWorkspaceGitHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := workspaceServiceOr503(w, deps)
		if !ok {
			return
		}
		dto, err := svc.InitGit(r.Context(), chi.URLParam(r, "id"))
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, dto)
	}
}
