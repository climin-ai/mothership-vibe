package httpapi

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

// POST /api/v1/questions/{id}/answer (docs/API.md, vibe.md VB-11).
//
// Body: { "answers": [{ "id", "selected": [], "other": null, "delegated": false }] }
// or { "skipped": true }.
// Returns { "question": QuestionDTO, "resumed": bool }. When resumed is false
// the original run ended (e.g. app restart) and the client should start a
// continuation turn with FormatContinuationPrompt.
func answerQuestionHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if deps.Questions == nil {
			writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Questions service unavailable", nil)
			return
		}
		questionID := strings.TrimSpace(chi.URLParam(r, "id"))
		if questionID == "" {
			writeError(w, http.StatusBadRequest, CodeValidationError, "question id is required", nil)
			return
		}
		var req services.QuestionAnswerRequest
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, CodeValidationError, "Malformed JSON body", nil)
			return
		}
		dto, resumed, err := deps.Questions.Answer(r.Context(), questionID, req)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"question": dto,
			"resumed":  resumed,
			"continuation_prompt": func() string {
				if resumed {
					return ""
				}
				return services.FormatContinuationPrompt(dto)
			}(),
		})
	}
}

// GET /api/v1/sessions/{id}/questions (docs/API.md, vibe.md VB-11).
//
// Returns all persisted questions for the session, the active pending question
// (if any, used for restart recovery), and the summarized decisions log (used
// by the inspector Context tab).
func listSessionQuestionsHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if deps.Questions == nil {
			writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Questions service unavailable", nil)
			return
		}
		sessionID := chi.URLParam(r, "id")
		items, err := deps.Questions.ListForSession(r.Context(), sessionID)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		pending, err := deps.Questions.PendingForSession(r.Context(), sessionID)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		decisions, err := deps.Questions.DecisionsForSession(r.Context(), sessionID)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		if items == nil {
			items = []services.QuestionDTO{}
		}
		if decisions == nil {
			decisions = []services.DecisionEntry{}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"items":     items,
			"pending":   pending,
			"decisions": decisions,
		})
	}
}
