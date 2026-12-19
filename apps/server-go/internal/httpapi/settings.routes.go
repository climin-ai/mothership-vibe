package httpapi

import (
	"net/http"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

// GET /api/v1/settings (docs/API.md §10.1)
func getSettingsHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if deps.Settings == nil {
			writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Settings service unavailable", nil)
			return
		}
		writeJSON(w, http.StatusOK, deps.Settings.Get(r.Context()))
	}
}

// PATCH /api/v1/settings (docs/API.md §10.2)
func patchSettingsHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if deps.Settings == nil {
			writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Settings service unavailable", nil)
			return
		}
		var patch services.SettingsPatch
		if err := decodeJSON(r, &patch); err != nil {
			writeError(w, http.StatusBadRequest, CodeValidationError, "Malformed JSON body", nil)
			return
		}
		next, err := deps.Settings.Patch(r.Context(), patch)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, next)
	}
}
