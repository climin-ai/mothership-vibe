package httpapi

import (
	"net/http"
	"strings"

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
// VB-2: approves the session's plan — marks the plan row approved, stamps
// the session's plan_approved_at (VB-0's build gate) and switches the mode
// to build. Body (optional): { "plan_id": "plan_..." } — default: the
// session's newest proposed plan. Skipping plan approval is a Go decision,
// not a UI affordance.
func approveSessionPlanHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if deps.Plans == nil {
			writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Plans service unavailable", nil)
			return
		}
		sessionID := chi.URLParam(r, "id")
		var body struct {
			PlanID string `json:"plan_id"`
		}
		_ = decodeJSON(r, &body) // an empty body is fine
		planID := strings.TrimSpace(body.PlanID)
		if planID == "" {
			latest, err := deps.Plans.Latest(r.Context(), sessionID)
			if err != nil {
				writeServiceError(w, err)
				return
			}
			if latest == nil {
				writeError(w, http.StatusConflict, CodeConflict, "No plan to approve yet", nil)
				return
			}
			planID = latest.ID
		}
		plan, session, err := deps.Plans.Approve(r.Context(), sessionID, planID)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"plan": plan, "session": session})
	}
}

// POST /api/v1/sessions/{id}/plan/reject (docs/API.md §6.19)
//
// VB-2: Reject — closes the proposal; nothing on disk ever changed (plan
// mode is read-only). Body (optional): { "plan_id": "plan_..." }.
func rejectSessionPlanHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if deps.Plans == nil {
			writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Plans service unavailable", nil)
			return
		}
		sessionID := chi.URLParam(r, "id")
		var body struct {
			PlanID string `json:"plan_id"`
		}
		_ = decodeJSON(r, &body)
		planID := strings.TrimSpace(body.PlanID)
		if planID == "" {
			latest, err := deps.Plans.Latest(r.Context(), sessionID)
			if err != nil {
				writeServiceError(w, err)
				return
			}
			if latest == nil {
				writeError(w, http.StatusConflict, CodeConflict, "No plan to reject", nil)
				return
			}
			planID = latest.ID
		}
		plan, err := deps.Plans.Reject(r.Context(), sessionID, planID)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, plan)
	}
}

// POST /api/v1/sessions/{id}/plan/progress (docs/API.md §6.19)
//
// VB-2: step checkboxes on an approved plan — { "plan_id": "...", "done": ["s1", ...] }.
func sessionPlanProgressHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if deps.Plans == nil {
			writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Plans service unavailable", nil)
			return
		}
		var body struct {
			PlanID string   `json:"plan_id"`
			Done   []string `json:"done"`
		}
		if err := decodeJSON(r, &body); err != nil {
			writeError(w, http.StatusBadRequest, CodeValidationError, "Malformed JSON body", nil)
			return
		}
		planID := strings.TrimSpace(body.PlanID)
		if planID == "" {
			writeError(w, http.StatusBadRequest, CodeValidationError, "plan_id is required", nil)
			return
		}
		plan, err := deps.Plans.Progress(r.Context(), chi.URLParam(r, "id"), planID, body.Done)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, plan)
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

// GET /api/v1/sessions/{id}/plan (docs/API.md §6.20)
//
// VB-2: the session's newest plan (any status), or `null` when none exists —
// never a fake plan.
func latestSessionPlanHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if deps.Plans == nil {
			writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Plans service unavailable", nil)
			return
		}
		plan, err := deps.Plans.Latest(r.Context(), chi.URLParam(r, "id"))
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, plan)
	}
}

// PATCH /api/v1/sessions/{id}/plan (docs/API.md §6.20)
//
// VB-2: "Edit plan" — saves an edited step list as a new version of the plan
// (proposed again, so approval happens on the edited plan).
// Body: { "plan_id": "...", "steps": [...], "assumptions": [...], "questions": [...] }.
func editSessionPlanHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if deps.Plans == nil {
			writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Plans service unavailable", nil)
			return
		}
		var body struct {
			PlanID      string              `json:"plan_id"`
			Steps       []services.PlanStep `json:"steps"`
			Assumptions []string            `json:"assumptions"`
			Questions   []string            `json:"questions"`
		}
		if err := decodeJSON(r, &body); err != nil {
			writeError(w, http.StatusBadRequest, CodeValidationError, "Malformed JSON body", nil)
			return
		}
		planID := strings.TrimSpace(body.PlanID)
		if planID == "" {
			writeError(w, http.StatusBadRequest, CodeValidationError, "plan_id is required", nil)
			return
		}
		plan, err := deps.Plans.EditSteps(r.Context(), chi.URLParam(r, "id"), planID, body.Steps, body.Assumptions, body.Questions)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, plan)
	}
}
