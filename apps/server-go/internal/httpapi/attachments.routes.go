package httpapi

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

func attachmentServiceOr503(w http.ResponseWriter, deps Deps) (*services.AttachmentsService, bool) {
	if deps.Attachments == nil {
		writeError(w, http.StatusServiceUnavailable, CodeServiceUnavailable, "Attachment service unavailable", nil)
		return nil, false
	}
	return deps.Attachments, true
}

// GET /api/v1/sessions/{id}/attachments (docs/API.md §6.12)
func listSessionAttachmentsHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := attachmentServiceOr503(w, deps)
		if !ok {
			return
		}
		params, err := parseListParams(r)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		items, next, err := svc.List(r.Context(), chi.URLParam(r, "id"), params)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, newListResponse(items, next))
	}
}

// POST /api/v1/sessions/{id}/attachments (docs/API.md §6.13)
//
// multipart/form-data with a single `file` field. The request body is capped
// at AttachmentUploadRequestCap (a 10 MB image plus multipart framing); per-kind
// caps (2 MB text / 10 MB image) are enforced by the service.
func uploadSessionAttachmentHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := attachmentServiceOr503(w, deps)
		if !ok {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, services.AttachmentUploadRequestCap)
		reader, err := r.MultipartReader()
		if err != nil {
			writeError(w, http.StatusBadRequest, CodeValidationError, "Request must be multipart/form-data with a 'file' field", nil)
			return
		}
		var (
			fileName     string
			declaredType string
			data         []byte
			found        bool
		)
		for {
			part, perr := reader.NextPart()
			if errors.Is(perr, io.EOF) {
				break
			}
			if perr != nil {
				if isMaxBytesError(perr) {
					writeError(w, http.StatusRequestEntityTooLarge, CodePayloadTooLarge, "Attachment exceeds the upload size limit", nil)
					return
				}
				writeError(w, http.StatusBadRequest, CodeValidationError, "Malformed multipart body", nil)
				return
			}
			if part.FormName() != "file" {
				_ = part.Close()
				continue
			}
			found = true
			fileName = part.FileName()
			declaredType = part.Header.Get("Content-Type")
			// Read at most one byte past the image cap so an oversized upload is
			// detected without buffering the whole body.
			limited := io.LimitReader(part, services.AttachmentMaxImageBytes+1)
			body, rerr := io.ReadAll(limited)
			_ = part.Close()
			if rerr != nil {
				if isMaxBytesError(rerr) {
					writeError(w, http.StatusRequestEntityTooLarge, CodePayloadTooLarge, "Attachment exceeds the upload size limit", nil)
					return
				}
				writeError(w, http.StatusBadRequest, CodeValidationError, "Could not read the uploaded file", nil)
				return
			}
			if len(body) > services.AttachmentMaxImageBytes {
				writeError(w, http.StatusRequestEntityTooLarge, CodePayloadTooLarge, "Images must be 10 MB or smaller", nil)
				return
			}
			data = body
			break
		}
		if !found {
			writeError(w, http.StatusBadRequest, CodeValidationError, "multipart field 'file' is required", nil)
			return
		}
		dto, uerr := svc.Upload(r.Context(), chi.URLParam(r, "id"), fileName, declaredType, data)
		if uerr != nil {
			writeServiceError(w, uerr)
			return
		}
		writeJSON(w, http.StatusCreated, dto)
	}
}

func isMaxBytesError(err error) bool {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		return true
	}
	return strings.Contains(strings.ToLower(err.Error()), "request body too large")
}

// GET /api/v1/attachments/{id} — public metadata for one attachment (used by
// the feed's attachment cards when the session list is not loaded).
func getAttachmentHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := attachmentServiceOr503(w, deps)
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

// GET /api/v1/attachments/{id}/raw (docs/API.md §6.14)
//
// Raw bytes with the attachment's media type: images are served inline (the
// normalized, EXIF-stripped preview), text files as a download of the original.
func rawAttachmentHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := attachmentServiceOr503(w, deps)
		if !ok {
			return
		}
		file, err := svc.Raw(r.Context(), chi.URLParam(r, "id"))
		if err != nil {
			writeServiceError(w, err)
			return
		}
		disposition := "attachment"
		if file.Inline {
			disposition = "inline"
		}
		w.Header().Set("Content-Type", file.ContentType)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Disposition", disposition+`; filename="`+contentDispositionName(file.Filename)+`"`)
		w.Header().Set("Content-Length", strconv.Itoa(len(file.Data)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(file.Data)
	}
}

// DELETE /api/v1/attachments/{id} (docs/API.md §6.15)
func deleteAttachmentHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := attachmentServiceOr503(w, deps)
		if !ok {
			return
		}
		id := chi.URLParam(r, "id")
		deleted, err := svc.Delete(r.Context(), id)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		if !deleted {
			writeError(w, http.StatusNotFound, CodeNotFound, "Attachment not found", nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "deleted": true})
	}
}

// contentDispositionName makes a filename safe inside a quoted
// Content-Disposition value (no quotes, backslashes, control chars or path
// separators).
func contentDispositionName(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r == '"' || r == '\\' || r == '/' || r < 0x20 || r == 0x7f:
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "attachment"
	}
	return out
}
