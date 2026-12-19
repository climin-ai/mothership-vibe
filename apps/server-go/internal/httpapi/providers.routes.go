package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

// maxJSONBody bounds every JSON request body.
const maxJSONBody = 1 << 20

// decodeJSON strictly decodes one JSON object (unknown fields rejected).
func decodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, maxJSONBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("unexpected trailing data")
	}
	return nil
}

// writeServiceError maps service errors to the standard envelope.
func writeServiceError(w http.ResponseWriter, err error) {
	var se *services.ServiceError
	switch {
	case errors.As(err, &se):
		switch {
		case errors.Is(se.Kind, services.ErrValidation):
			writeError(w, http.StatusBadRequest, CodeValidationError, se.Message, se.Details)
		case errors.Is(se.Kind, services.ErrNotFound):
			writeError(w, http.StatusNotFound, CodeNotFound, se.Message, se.Details)
		case errors.Is(se.Kind, services.ErrConflict):
			writeError(w, http.StatusConflict, CodeConflict, se.Message, se.Details)
		case errors.Is(se.Kind, services.ErrUnprocessable):
			writeError(w, http.StatusUnprocessableEntity, CodeUnprocessable, se.Message, se.Details)
		case errors.Is(se.Kind, services.ErrPayloadTooLarge):
			writeError(w, http.StatusRequestEntityTooLarge, CodePayloadTooLarge, se.Message, se.Details)
		case errors.Is(se.Kind, services.ErrUnsupportedMedia):
			writeError(w, http.StatusUnsupportedMediaType, CodeUnsupportedMedia, se.Message, se.Details)
		case errors.Is(se.Kind, services.ErrPolicyBlocked):
			writeError(w, http.StatusForbidden, CodePolicyBlocked, se.Message, se.Details)
		case errors.Is(se.Kind, services.ErrServiceUnavailable), errors.Is(se.Kind, services.ErrSecretsUnavailable):
			writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, se.Message, se.Details)
		case errors.Is(se.Kind, services.ErrInternal):
			writeError(w, http.StatusInternalServerError, CodeInternalError, se.Message, se.Details)
		default:
			writeError(w, http.StatusInternalServerError, CodeInternalError, "Internal server error", nil)
		}
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, CodeNotFound, "Not found", nil)
	case errors.Is(err, db.ErrInvalidCursor):
		writeError(w, http.StatusBadRequest, CodeValidationError, "Invalid cursor", nil)
	default:
		writeError(w, http.StatusInternalServerError, CodeInternalError, "Internal server error", nil)
	}
}

// parseListParams reads ?limit=&cursor= (docs/API.md §2.1).
func parseListParams(r *http.Request) (db.ListParams, error) {
	params := db.ListParams{}
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 200 {
			return params, &services.ServiceError{Kind: services.ErrValidation, Message: "limit must be an integer between 1 and 200"}
		}
		params.Limit = n
	}
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		if strings.TrimSpace(raw) == "" {
			return params, &services.ServiceError{Kind: services.ErrValidation, Message: "cursor must not be empty"}
		}
		params.Cursor = raw
	}
	return params, nil
}

// listResponse is the cursor envelope (docs/API.md §2.1).
type listResponse[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *string `json:"next_cursor"`
	HasMore    bool    `json:"has_more"`
}

func newListResponse[T any](items []T, next *string) listResponse[T] {
	if items == nil {
		items = []T{}
	}
	return listResponse[T]{Items: items, NextCursor: next, HasMore: next != nil}
}

func providerServiceOr503(w http.ResponseWriter, deps Deps) (*services.ProviderService, bool) {
	if deps.Providers == nil {
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Provider service unavailable", nil)
		return nil, false
	}
	return deps.Providers, true
}

// GET /api/v1/providers
func listProvidersHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := providerServiceOr503(w, deps)
		if !ok {
			return
		}
		params, err := parseListParams(r)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		items, next, err := svc.List(r.Context(), params)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, newListResponse(items, next))
	}
}

// POST /api/v1/providers
func createProviderHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := providerServiceOr503(w, deps)
		if !ok {
			return
		}
		var in services.CreateProviderInput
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

// GET /api/v1/providers/{id}
func getProviderHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := providerServiceOr503(w, deps)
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

// PATCH /api/v1/providers/{id}
func updateProviderHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := providerServiceOr503(w, deps)
		if !ok {
			return
		}
		var in services.UpdateProviderInput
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

// DELETE /api/v1/providers/{id}
func deleteProviderHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := providerServiceOr503(w, deps)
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

// GET /api/v1/providers/{id}/models
func providerModelsHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := providerServiceOr503(w, deps)
		if !ok {
			return
		}
		refresh := r.URL.Query().Get("refresh") == "true"
		out, err := svc.Models(r.Context(), chi.URLParam(r, "id"), refresh)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
}
