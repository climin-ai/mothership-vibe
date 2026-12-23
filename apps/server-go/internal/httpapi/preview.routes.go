package httpapi

import (
	"errors"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

func previewServiceOr503(w http.ResponseWriter, deps Deps) (*services.PreviewService, bool) {
	if deps.Preview == nil {
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Preview service unavailable", nil)
		return nil, false
	}
	return deps.Preview, true
}

// POST /api/v1/workspaces/{id}/preview/start (docs/API.md §5.14)
//
// Body is optional: {"command"?: "...", "session_id"?: "..."}. Without a
// command Go detects how to run the folder; session_id lets Go apply the Vibe
// mode sandbox requirement when the caller is a Vibe session.
func previewStartHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := previewServiceOr503(w, deps)
		if !ok {
			return
		}
		var in services.PreviewStartInput
		if r.Body != nil {
			if err := decodeJSON(r, &in); err != nil && !errors.Is(err, io.EOF) {
				writeError(w, http.StatusBadRequest, CodeValidationError, "Malformed JSON body", nil)
				return
			}
		}
		out, err := svc.Start(r.Context(), chi.URLParam(r, "id"), in)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
}

// POST /api/v1/workspaces/{id}/preview/stop (docs/API.md §5.14)
func previewStopHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := previewServiceOr503(w, deps)
		if !ok {
			return
		}
		stopped, err := svc.Stop(r.Context(), chi.URLParam(r, "id"))
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"stopped": stopped})
	}
}

// GET /api/v1/workspaces/{id}/preview (docs/API.md §5.14)
func previewStatusHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := previewServiceOr503(w, deps)
		if !ok {
			return
		}
		out, err := svc.Status(r.Context(), chi.URLParam(r, "id"))
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
}
