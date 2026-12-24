package httpapi

import (
	"errors"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

// Phase 9 MR-16 report review routes (docs/API.md §6.21). Reports are built
// by Go runtimes; clients can read, list and record an accept/request-changes
// decision. Acceptance never commits, pushes or applies.

func reportServiceOr503(w http.ResponseWriter, deps Deps) (*services.ReportsService, bool) {
	if deps.Reports == nil {
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Report service unavailable", nil)
		return nil, false
	}
	return deps.Reports, true
}

// GET /api/v1/sessions/{id}/reports
func listSessionReportsHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := reportServiceOr503(w, deps)
		if !ok {
			return
		}
		items, err := svc.ListBySession(r.Context(), chi.URLParam(r, "id"))
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, newListResponse(items, nil))
	}
}

// GET /api/v1/reports/{id}
func getReportHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := reportServiceOr503(w, deps)
		if !ok {
			return
		}
		report, err := svc.Get(r.Context(), chi.URLParam(r, "id"))
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, report)
	}
}

type reportReviewRequest struct {
	Action string `json:"action"`
	Note   string `json:"note,omitempty"`
}

// POST /api/v1/reports/{id}/review
func reviewReportHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := reportServiceOr503(w, deps)
		if !ok {
			return
		}
		var req reportReviewRequest
		if err := decodeJSON(r, &req); err != nil {
			if errors.Is(err, io.EOF) {
				writeError(w, http.StatusBadRequest, CodeValidationError, "action is required", nil)
				return
			}
			writeError(w, http.StatusBadRequest, CodeValidationError, "Malformed JSON body", nil)
			return
		}
		report, err := svc.Review(r.Context(), chi.URLParam(r, "id"), req.Action, req.Note)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, report)
	}
}

type reportLessonResponse struct {
	Proposal *agent.LessonProposal `json:"proposal"`
}

// POST /api/v1/reports/{id}/lesson — optional Memory lesson proposal
// (Phase 9 MR-15). The response carries a proposal only; nothing is persisted
// and no file or memory entry is written.
func proposeReportLessonHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := reportServiceOr503(w, deps)
		if !ok {
			return
		}
		proposal, err := svc.ProposeLesson(r.Context(), chi.URLParam(r, "id"))
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, reportLessonResponse{Proposal: proposal})
	}
}
