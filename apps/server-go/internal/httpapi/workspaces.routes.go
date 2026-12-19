package httpapi

import (
	"net/http"

	"github.com/go-chi/chi/v5"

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
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "deleted_at": deletedAt, "files_deleted": false})
	}
}
