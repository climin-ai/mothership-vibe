package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

// multipartUpload builds a multipart/form-data body with one `file` part.
func multipartUpload(t *testing.T, field, filename, contentType string, data []byte) (string, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename=%q`, field, filename))
	if contentType != "" {
		h.Set("Content-Type", contentType)
	}
	part, err := w.CreatePart(h)
	if err != nil {
		t.Fatalf("CreatePart: %v", err)
	}
	_, _ = part.Write(data)
	if err := w.Close(); err != nil {
		t.Fatalf("multipart close: %v", err)
	}
	return buf.String(), w.FormDataContentType()
}

func uploadRequest(t *testing.T, sessionID, field, filename, contentType string, data []byte) *http.Request {
	t.Helper()
	body, ct := multipartUpload(t, field, filename, contentType, data)
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/api/v1/sessions/%s/attachments", testPort, sessionID), strings.NewReader(body))
	req.Host = fmt.Sprintf("127.0.0.1:%d", testPort)
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("Authorization", "Bearer "+routeTestToken)
	req.Header.Set("Content-Type", ct)
	return req
}

func makePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 80, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestAttachmentsRoutesFlow(t *testing.T) {
	env := newChatTestEnv(t)
	llm := newFakeLLM(t, []string{`{"choices":[{"delta":{},"finish_reason":"stop"}]}`})
	sessionID, _ := env.setupSession(t, llm.baseURL(), "chat")
	ctx := context.Background()

	// --- Text upload ----------------------------------------------------------
	content := []byte("# Notes\n\nAttached notes.\n")
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, uploadRequest(t, sessionID, "file", "notes.md", "text/markdown", content))
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload text = %d (%s)", rec.Code, rec.Body.String())
	}
	// The DTO follows the shared AttachmentMetadata schema: no storage_key /
	// derived_json internals leak.
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("upload JSON: %v", err)
	}
	for _, forbidden := range []string{"storage_key", "derived_json"} {
		if _, exists := raw[forbidden]; exists {
			t.Errorf("response leaked internal field %q: %s", forbidden, rec.Body.String())
		}
	}
	var dto services.AttachmentDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &dto); err != nil {
		t.Fatalf("dto JSON: %v", err)
	}
	if !strings.HasPrefix(dto.ID, "att_") || dto.SessionID != sessionID || dto.OriginalName != "notes.md" ||
		dto.MediaType != "text/markdown" || dto.SizeBytes != len(content) || dto.Kind != "text" ||
		dto.Status != "ready" || dto.Derived == nil || dto.Derived.Characters == nil ||
		*dto.Derived.Characters != len(content) || dto.Derived.Truncated == nil || *dto.Derived.Truncated {
		t.Fatalf("dto = %+v", dto)
	}

	// List.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/sessions/"+sessionID+"/attachments", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d (%s)", rec.Code, rec.Body.String())
	}
	var list struct {
		Items []services.AttachmentDTO `json:"items"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list.Items) != 1 || list.Items[0].ID != dto.ID {
		t.Fatalf("list = %+v", list.Items)
	}

	// Metadata by id.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/attachments/"+dto.ID, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("get = %d (%s)", rec.Code, rec.Body.String())
	}

	// Raw: bytes match the uploaded file, served as a download.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/attachments/"+dto.ID+"/raw", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("raw = %d (%s)", rec.Code, rec.Body.String())
	}
	if !bytes.Equal(rec.Body.Bytes(), content) {
		t.Fatalf("raw bytes differ from the upload")
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/markdown" {
		t.Fatalf("raw content-type = %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); cd != `attachment; filename="notes.md"` {
		t.Fatalf("raw content-disposition = %q", cd)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("raw response missing nosniff")
	}

	// --- Image upload: normalized bytes are served inline ----------------------
	imgBytes := makePNG(t, 1600, 1200)
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, uploadRequest(t, sessionID, "file", "shot.png", "image/png", imgBytes))
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload image = %d (%s)", rec.Code, rec.Body.String())
	}
	var imgDTO services.AttachmentDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &imgDTO)
	if imgDTO.Kind != "image" || imgDTO.MediaType != "image/png" || imgDTO.Derived == nil ||
		imgDTO.Derived.Width == nil || *imgDTO.Derived.Width != 1568 || imgDTO.Derived.Preview != "preview.png" {
		t.Fatalf("image dto = %+v / %+v", imgDTO, imgDTO.Derived)
	}
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/attachments/"+imgDTO.ID+"/raw", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("raw image = %d (%s)", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Fatalf("image raw content-type = %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "inline;") {
		t.Fatalf("image raw content-disposition = %q", cd)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(rec.Body.Bytes()))
	if err != nil || cfg.Width != 1568 || cfg.Height != 1176 {
		t.Fatalf("normalized image = %+v (err=%v)", cfg, err)
	}

	// --- Delete ---------------------------------------------------------------
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodDelete, "/api/v1/attachments/"+dto.ID, ""))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"deleted":true`) {
		t.Fatalf("delete = %d (%s)", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/attachments/"+dto.ID+"/raw", ""))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("raw after delete = %d, want 404", rec.Code)
	}
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodDelete, "/api/v1/attachments/"+dto.ID, ""))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("second delete = %d, want 404", rec.Code)
	}
	_ = ctx
}

func TestAttachmentsRoutesErrors(t *testing.T) {
	env := newChatTestEnv(t)
	llm := newFakeLLM(t, []string{`{"choices":[{"delta":{},"finish_reason":"stop"}]}`})
	sessionID, _ := env.setupSession(t, llm.baseURL(), "chat")

	expect := func(t *testing.T, req *http.Request, wantStatus int, wantCode string) {
		t.Helper()
		rec := httptest.NewRecorder()
		env.router.ServeHTTP(rec, req)
		if rec.Code != wantStatus || (wantCode != "" && !strings.Contains(rec.Body.String(), wantCode)) {
			t.Fatalf("status = %d (%s), want %d %s", rec.Code, rec.Body.String(), wantStatus, wantCode)
		}
	}

	// Binary disguised as text → 400.
	expect(t, uploadRequest(t, sessionID, "file", "binary.txt", "text/plain", []byte("hi\x00there")), http.StatusBadRequest, CodeValidationError)
	// Oversized text (> 2 MB) → 413.
	expect(t, uploadRequest(t, sessionID, "file", "big.txt", "text/plain", bytes.Repeat([]byte("a"), services.AttachmentMaxTextBytes+1)), http.StatusRequestEntityTooLarge, CodePayloadTooLarge)
	// Oversized image (> 10 MB) → 413.
	expect(t, uploadRequest(t, sessionID, "file", "big.png", "image/png", append([]byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}, make([]byte, services.AttachmentMaxImageBytes)...)), http.StatusRequestEntityTooLarge, CodePayloadTooLarge)
	// Wrong type → 415.
	expect(t, uploadRequest(t, sessionID, "file", "report.pdf", "application/pdf", []byte("%PDF-1.7")), http.StatusUnsupportedMediaType, CodeUnsupportedMedia)
	expect(t, uploadRequest(t, sessionID, "file", "setup.exe", "application/octet-stream", []byte("MZ")), http.StatusUnsupportedMediaType, CodeUnsupportedMedia)
	// Declared type mismatch → 415.
	expect(t, uploadRequest(t, sessionID, "file", "pic.png", "application/pdf", makePNG(t, 8, 8)), http.StatusUnsupportedMediaType, CodeUnsupportedMedia)
	// Corrupt image → 400.
	expect(t, uploadRequest(t, sessionID, "file", "broken.png", "image/png", append([]byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}, []byte("junk")...)), http.StatusBadRequest, CodeValidationError)
	// Missing file field → 400.
	expect(t, uploadRequest(t, sessionID, "other", "notes.md", "text/markdown", []byte("hello")), http.StatusBadRequest, CodeValidationError)
	// Non-multipart body → 400.
	expect(t, authedRequest(http.MethodPost, "/api/v1/sessions/"+sessionID+"/attachments", `{"file":"x"}`), http.StatusBadRequest, CodeValidationError)
	// Unknown session → 404.
	expect(t, uploadRequest(t, "sess_nope", "file", "notes.md", "text/markdown", []byte("hello")), http.StatusNotFound, CodeNotFound)
	// Unknown attachment → 404 for metadata/raw/delete.
	expect(t, authedRequest(http.MethodGet, "/api/v1/attachments/att_nope", ""), http.StatusNotFound, CodeNotFound)
	expect(t, authedRequest(http.MethodGet, "/api/v1/attachments/att_nope/raw", ""), http.StatusNotFound, CodeNotFound)
	expect(t, authedRequest(http.MethodDelete, "/api/v1/attachments/att_nope", ""), http.StatusNotFound, CodeNotFound)

	// Failed rows are never served by raw.
	if err := env.q.CreateAttachment(context.Background(), &db.AttachmentRecord{
		ID: "att_failed", SessionID: sessionID, OriginalName: "x.txt", MediaType: "text/plain",
		SizeBytes: 3, Kind: "text", StorageKey: sessionID + "/att_failed", Status: "failed",
	}); err != nil {
		t.Fatalf("seed failed row: %v", err)
	}
	expect(t, authedRequest(http.MethodGet, "/api/v1/attachments/att_failed/raw", ""), http.StatusNotFound, CodeNotFound)
	// Metadata of a failed row is still returned (the feed renders unavailable).
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodGet, "/api/v1/attachments/att_failed", ""))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"failed"`) {
		t.Fatalf("failed metadata = %d (%s)", rec.Code, rec.Body.String())
	}

	// Session quota (100 MB) → 409 CONFLICT.
	if err := env.q.CreateAttachment(context.Background(), &db.AttachmentRecord{
		ID: "att_quota", SessionID: sessionID, OriginalName: "old.txt", MediaType: "text/plain",
		SizeBytes: services.AttachmentMaxSessionBytes, Kind: "text", StorageKey: sessionID + "/att_quota", Status: "ready",
	}); err != nil {
		t.Fatalf("seed quota row: %v", err)
	}
	expect(t, uploadRequest(t, sessionID, "file", "more.txt", "text/plain", []byte("hello")), http.StatusConflict, CodeConflict)

	// Unauthenticated upload / raw → 401.
	req := uploadRequest(t, sessionID, "file", "notes.md", "text/markdown", []byte("hello"))
	req.Header.Del("Authorization")
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated upload = %d, want 401", rec.Code)
	}
}
