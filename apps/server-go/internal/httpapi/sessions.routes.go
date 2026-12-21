package httpapi

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

func sessionServiceOr503(w http.ResponseWriter, deps Deps) (*services.SessionService, bool) {
	if deps.Sessions == nil {
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Session service unavailable", nil)
		return nil, false
	}
	return deps.Sessions, true
}

// GET /api/v1/sessions
func listSessionsHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := sessionServiceOr503(w, deps)
		if !ok {
			return
		}
		params, err := parseListParams(r)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		q := r.URL.Query()
		items, next, err := svc.List(r.Context(), params, services.SessionFilter{
			WorkspaceID: q.Get("workspace_id"),
			Kind:        q.Get("kind"),
			Search:      q.Get("q"),
		})
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, newListResponse(items, next))
	}
}

// POST /api/v1/sessions
func createSessionHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := sessionServiceOr503(w, deps)
		if !ok {
			return
		}
		var in services.CreateSessionInput
		if err := decodeJSON(r, &in); err != nil {
			writeError(w, http.StatusBadRequest, CodeValidationError, "Malformed JSON body", nil)
			return
		}
		dto, err := svc.Create(r.Context(), in)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, dto)
	}
}

// GET /api/v1/sessions/{id}
func getSessionHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := sessionServiceOr503(w, deps)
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

// PATCH /api/v1/sessions/{id}
func updateSessionHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := sessionServiceOr503(w, deps)
		if !ok {
			return
		}
		var in services.UpdateSessionInput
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

// DELETE /api/v1/sessions/{id}
func deleteSessionHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := sessionServiceOr503(w, deps)
		if !ok {
			return
		}
		id := chi.URLParam(r, "id")
		deletedAt, err := svc.Delete(r.Context(), id)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "deleted_at": deletedAt})
	}
}

// POST /api/v1/sessions/{id}/fork (docs/API.md §6.17)
//
// Copies the session up to and including the cut-off message (message_id or
// 0-based message_index; exactly one required) into a new session linked by
// parent_session_id.
func forkSessionHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := sessionServiceOr503(w, deps)
		if !ok {
			return
		}
		var in services.ForkSessionInput
		if err := decodeJSON(r, &in); err != nil {
			writeError(w, http.StatusBadRequest, CodeValidationError, "Malformed JSON body", nil)
			return
		}
		dto, err := svc.Fork(r.Context(), chi.URLParam(r, "id"), in)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, dto)
	}
}

// GET /api/v1/sessions/{id}/messages
func listSessionMessagesHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := sessionServiceOr503(w, deps)
		if !ok {
			return
		}
		params, err := parseListParams(r)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		items, next, err := svc.Messages(r.Context(), chi.URLParam(r, "id"), params)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, newListResponse(items, next))
	}
}

// GET /api/v1/sessions/{id}/runs
func listSessionRunsHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := sessionServiceOr503(w, deps)
		if !ok {
			return
		}
		params, err := parseListParams(r)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		items, next, err := svc.Runs(r.Context(), chi.URLParam(r, "id"), params)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, newListResponse(items, next))
	}
}

// GET /api/v1/sessions/{id}/grants
func listSessionGrantsHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := sessionServiceOr503(w, deps)
		if !ok {
			return
		}
		items, err := svc.Grants(r.Context(), chi.URLParam(r, "id"))
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, newListResponse(items, nil))
	}
}

// DELETE /api/v1/sessions/{id}/grants/{grant_id}
func deleteSessionGrantHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := sessionServiceOr503(w, deps)
		if !ok {
			return
		}
		grantID := chi.URLParam(r, "grant_id")
		if err := svc.DeleteGrant(r.Context(), chi.URLParam(r, "id"), grantID); err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": grantID, "deleted": true})
	}
}

// GET /api/v1/sessions/{id}/search?q= (docs/API.md §6.10)
func searchSessionMessagesHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := sessionServiceOr503(w, deps)
		if !ok {
			return
		}
		params, err := parseListParams(r)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		items, next, err := svc.SearchSessionMessages(r.Context(), chi.URLParam(r, "id"), r.URL.Query().Get("q"), params)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, newListResponse(items, next))
	}
}

// GET /api/v1/search/messages?q=&workspace_id= (docs/API.md §6.11)
func searchMessagesHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := sessionServiceOr503(w, deps)
		if !ok {
			return
		}
		params, err := parseListParams(r)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		q := r.URL.Query()
		items, next, err := svc.SearchMessages(r.Context(), q.Get("q"), q.Get("workspace_id"), params)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, newListResponse(items, next))
	}
}

// GET /api/v1/sessions/{id}/export?format=md|json (docs/API.md §6.9)
//
// Returns the transcript as a download: text/markdown (default) or
// application/json, with Content-Disposition: attachment.
func exportSessionHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := sessionServiceOr503(w, deps)
		if !ok {
			return
		}
		exp, err := svc.Export(r.Context(), chi.URLParam(r, "id"), r.URL.Query().Get("format"))
		if err != nil {
			writeServiceError(w, err)
			return
		}
		w.Header().Set("Content-Type", exp.ContentType)
		w.Header().Set("Content-Disposition", `attachment; filename="`+exp.Filename+`"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(exp.Body)
	}
}

// POST /api/v1/sessions/{id}/plan/approve (docs/API.md §6.19)
//
// VB-0: stamps a Vibe session's plan as approved. Build turns are refused
// (409) until this is called, so skipping plan approval is a Go decision,
// not a UI affordance.
func approveSessionPlanHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := sessionServiceOr503(w, deps)
		if !ok {
			return
		}
		dto, err := svc.ApprovePlan(r.Context(), chi.URLParam(r, "id"))
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, dto)
	}
}

// POST /api/v1/sessions/{id}/convert (docs/API.md §6.19)
//
// VB-0: "Open in Code mode" — converts a Vibe session to a Code session in
// the same workspace, keeping its messages and checkpoints. The reverse is
// not allowed.
func convertSessionHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := sessionServiceOr503(w, deps)
		if !ok {
			return
		}
		dto, err := svc.ConvertToCode(r.Context(), chi.URLParam(r, "id"))
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, dto)
	}
}
