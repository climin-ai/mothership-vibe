package services

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

// Attachment limits mirror packages/shared/src/attachment.schema.ts
// (ATTACHMENT_LIMITS) and docs/API.md §6.13.
const (
	AttachmentMaxTextBytes          = 2 * 1024 * 1024
	AttachmentMaxImageBytes         = 10 * 1024 * 1024
	AttachmentMaxMessageBytes       = 25 * 1024 * 1024
	AttachmentMaxSessionBytes       = 100 * 1024 * 1024
	AttachmentMaxImageDimension     = 1568
	AttachmentMaxImagePixels        = 24_000_000
	AttachmentMaxNameLength         = 120
	AttachmentMaxExtractedTextChars = 100_000
	AttachmentAbandonedRetention    = 24 * time.Hour
	// AttachmentUploadRequestCap bounds one multipart request body (a 10 MB
	// image plus multipart framing).
	AttachmentUploadRequestCap = AttachmentMaxImageBytes + (1 << 20)
)

// AttachmentDerived is the processing metadata stored in attachments.derived_json
// and returned as `derived` (shared attachmentDerivedSchema).
type AttachmentDerived struct {
	Truncated          *bool  `json:"truncated,omitempty"`
	Characters         *int   `json:"characters,omitempty"`
	OriginalCharacters *int   `json:"originalCharacters,omitempty"`
	Width              *int   `json:"width,omitempty"`
	Height             *int   `json:"height,omitempty"`
	Preview            string `json:"preview,omitempty"`
}

// AttachmentDTO is the public attachment shape (shared attachmentMetadataSchema,
// docs/API.md §6.12–6.13). It deliberately carries no storage key or path.
type AttachmentDTO struct {
	ID           string             `json:"id"`
	SessionID    string             `json:"session_id"`
	OriginalName string             `json:"original_name"`
	MediaType    string             `json:"media_type"`
	SizeBytes    int                `json:"size_bytes"`
	Kind         string             `json:"kind"`
	Status       string             `json:"status"`
	Derived      *AttachmentDerived `json:"derived"`
	CreatedAt    string             `json:"created_at"`
	UpdatedAt    string             `json:"updated_at"`
}

// AttachmentFile is the content served by GET /attachments/{id}/raw.
type AttachmentFile struct {
	Data        []byte
	MediaType   string
	Filename    string
	Inline      bool
	ContentType string
}

// AttachmentsService stores text/code and image attachments per session under
// <dataDir>/attachments/<session_id>/<attachment_id>/ (outside every workspace)
// and processes them on upload: magic-byte validation, UTF-8 text extraction
// and image normalization (downscale to ≤1568 px, EXIF stripped).
type AttachmentsService struct {
	q    *db.Queries
	root string
	now  func() time.Time
}

// NewAttachmentsService wires the attachment service. dataDir is the sidecar's
// VIBE_DATA_DIR; files live under <dataDir>/attachments/.
func NewAttachmentsService(q *db.Queries, dataDir string) *AttachmentsService {
	return &AttachmentsService{q: q, root: filepath.Join(dataDir, "attachments"), now: time.Now}
}

func toAttachmentDTO(a *db.AttachmentRecord) AttachmentDTO {
	dto := AttachmentDTO{
		ID:           a.ID,
		SessionID:    a.SessionID,
		OriginalName: a.OriginalName,
		MediaType:    a.MediaType,
		SizeBytes:    a.SizeBytes,
		Kind:         a.Kind,
		Status:       a.Status,
		CreatedAt:    a.CreatedAt,
		UpdatedAt:    a.UpdatedAt,
	}
	if a.DerivedJSON != nil && strings.TrimSpace(*a.DerivedJSON) != "" {
		var derived AttachmentDerived
		if err := json.Unmarshal([]byte(*a.DerivedJSON), &derived); err == nil {
			dto.Derived = &derived
		}
	}
	return dto
}

func attachmentID() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("att_%x", time.Now().UnixNano())
	}
	return "att_" + hex.EncodeToString(b)
}

// Upload validates, processes and stores one attachment for a session.
// fileName is the client-supplied name (sanitized here), declaredType the
// multipart part's Content-Type (may be empty).
func (s *AttachmentsService) Upload(ctx context.Context, sessionID, fileName, declaredType string, data []byte) (*AttachmentDTO, error) {
	session, err := s.q.GetSession(ctx, sessionID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Session not found")
		}
		return nil, err
	}
	name := sanitizeAttachmentName(fileName)
	ext := attachmentExtension(name)
	kind, mediaType, ok := attachmentMediaTypeForExt(ext)
	if !ok {
		if ext != "" {
			return nil, serviceErrDetails(ErrUnsupportedMedia, nil, "Unsupported file type %s", ext)
		}
		return nil, serviceErrDetails(ErrUnsupportedMedia, nil, "Choose a file with a supported extension")
	}
	if len(data) == 0 {
		return nil, validationErr("File is empty")
	}
	if kind == "text" && len(data) > AttachmentMaxTextBytes {
		return nil, serviceErrDetails(ErrPayloadTooLarge, nil, "Text files must be 2 MB or smaller")
	}
	if kind == "image" && len(data) > AttachmentMaxImageBytes {
		return nil, serviceErrDetails(ErrPayloadTooLarge, nil, "Images must be 10 MB or smaller")
	}
	if err := validateDeclaredType(kind, mediaType, declaredType); err != nil {
		return nil, err
	}

	var (
		stored      []byte
		derived     *AttachmentDerived
		derivedJSON *string
		previewName string
	)
	if kind == "image" {
		detected := detectImageMediaType(data)
		if detected == "" {
			return nil, validationErr("Image file is corrupt or not a supported image format")
		}
		if detected != mediaType {
			return nil, serviceErrDetails(ErrUnsupportedMedia, nil, "File content (%s) does not match its extension (%s)", detected, ext)
		}
		out, processedType, processedDerived, preview, perr := processImage(data, detected)
		if perr != nil {
			return nil, perr
		}
		stored, mediaType, derived, previewName = out, processedType, processedDerived, preview
	} else {
		if reason := validateTextContent(data); reason != "" {
			return nil, validationErr("%s", reason)
		}
		runes := utf8.RuneCount(data)
		kept := runes
		truncated := false
		if runes > AttachmentMaxExtractedTextChars {
			kept = AttachmentMaxExtractedTextChars
			truncated = true
		}
		derived = &AttachmentDerived{Truncated: &truncated, Characters: &kept, OriginalCharacters: &runes}
		stored = data
	}

	// Session quota (stored bytes).
	used, qerr := s.q.SessionAttachmentBytes(ctx, sessionID)
	if qerr != nil {
		return nil, qerr
	}
	if used+int64(len(stored)) > AttachmentMaxSessionBytes {
		return nil, conflictErr("Session attachment quota exceeded (100 MB)")
	}

	if derived != nil {
		b, _ := json.Marshal(derived)
		str := string(b)
		derivedJSON = &str
	}

	id := attachmentID()
	storageKey := sessionID + "/" + id
	row := &db.AttachmentRecord{
		ID:           id,
		SessionID:    sessionID,
		WorkspaceID:  session.WorkspaceID,
		OriginalName: name,
		MediaType:    mediaType,
		SizeBytes:    len(stored),
		Kind:         kind,
		StorageKey:   storageKey,
		DerivedJSON:  derivedJSON,
		Status:       "processing",
		CreatedAt:    nowStamp(),
	}
	if err := s.q.CreateAttachment(ctx, row); err != nil {
		return nil, err
	}

	dir, derr := s.dirFor(storageKey)
	if derr != nil {
		_ = s.q.MarkAttachmentFailed(ctx, id)
		return nil, derr
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		_ = s.q.MarkAttachmentFailed(ctx, id)
		return nil, fmt.Errorf("attachment storage: %w", err)
	}
	fileNameOnDisk := "file"
	if kind == "image" {
		fileNameOnDisk = previewName
	}
	if err := os.WriteFile(filepath.Join(dir, fileNameOnDisk), stored, 0o600); err != nil {
		_ = os.RemoveAll(dir)
		_ = s.q.MarkAttachmentFailed(ctx, id)
		return nil, fmt.Errorf("attachment storage: %w", err)
	}
	if err := s.q.MarkAttachmentReady(ctx, id, mediaType, len(stored), derivedJSON); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	updated, gerr := s.q.GetAttachment(ctx, id)
	if gerr != nil {
		return nil, gerr
	}
	dto := toAttachmentDTO(updated)
	return &dto, nil
}

// List returns a session's attachments newest first (GET /sessions/{id}/attachments).
func (s *AttachmentsService) List(ctx context.Context, sessionID string, params db.ListParams) ([]AttachmentDTO, *string, error) {
	if _, err := s.q.GetSession(ctx, sessionID); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, nil, notFoundErr("Session not found")
		}
		return nil, nil, err
	}
	items, next, err := s.q.ListAttachments(ctx, sessionID, params)
	if err != nil {
		if errors.Is(err, db.ErrInvalidCursor) {
			return nil, nil, validationErr("Invalid cursor")
		}
		return nil, nil, err
	}
	out := make([]AttachmentDTO, 0, len(items))
	for i := range items {
		out = append(out, toAttachmentDTO(&items[i]))
	}
	return out, next, nil
}

// Get returns one attachment's public metadata (GET /attachments/{id}).
func (s *AttachmentsService) Get(ctx context.Context, id string) (*AttachmentDTO, error) {
	row, err := s.q.GetAttachment(ctx, id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Attachment not found")
		}
		return nil, err
	}
	dto := toAttachmentDTO(row)
	return &dto, nil
}

// Raw returns the stored bytes for an attachment (GET /attachments/{id}/raw).
// Only ready attachments are served; text files return the original upload,
// images the normalized (EXIF-stripped, downscaled) preview.
func (s *AttachmentsService) Raw(ctx context.Context, id string) (*AttachmentFile, error) {
	row, err := s.q.GetAttachment(ctx, id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Attachment not found")
		}
		return nil, err
	}
	if row.Status != "ready" {
		return nil, notFoundErr("Attachment not found")
	}
	dir, derr := s.dirFor(row.StorageKey)
	if derr != nil {
		return nil, derr
	}
	fileName := "file"
	if row.Kind == "image" {
		fileName = "preview.png"
		if row.DerivedJSON != nil {
			var derived AttachmentDerived
			if json.Unmarshal([]byte(*row.DerivedJSON), &derived) == nil && derived.Preview != "" && safeComponent(derived.Preview) {
				fileName = derived.Preview
			}
		}
	}
	data, rerr := os.ReadFile(filepath.Join(dir, fileName))
	if rerr != nil {
		if errors.Is(rerr, os.ErrNotExist) {
			return nil, notFoundErr("Attachment not found")
		}
		return nil, rerr
	}
	return &AttachmentFile{
		Data:        data,
		MediaType:   row.MediaType,
		Filename:    row.OriginalName,
		Inline:      row.Kind == "image",
		ContentType: row.MediaType,
	}, nil
}

// Delete removes an attachment row and its stored files.
func (s *AttachmentsService) Delete(ctx context.Context, id string) (bool, error) {
	row, err := s.q.GetAttachment(ctx, id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	if dir, derr := s.dirFor(row.StorageKey); derr == nil {
		_ = os.RemoveAll(dir)
	}
	return s.q.DeleteAttachment(ctx, id)
}

// Recover runs at boot: attachments left in `processing` by a crashed upload
// become `failed`, and abandoned ready uploads older than 24 h (not referenced
// by any message) are swept.
func (s *AttachmentsService) Recover(ctx context.Context) (failed int64, swept int, err error) {
	failed, err = s.q.FailProcessingAttachments(ctx)
	if err != nil {
		return 0, 0, err
	}
	swept, err = s.SweepAbandoned(ctx)
	return failed, swept, err
}

// SweepAbandoned deletes ready attachments older than the 24 h retention that
// no message in their session references (a data-attachment part), together
// with their files.
func (s *AttachmentsService) SweepAbandoned(ctx context.Context) (int, error) {
	cutoff := s.now().UTC().Add(-AttachmentAbandonedRetention).Truncate(time.Millisecond).Format("2006-01-02T15:04:05.000Z")
	candidates, err := s.q.ListAttachmentsOlderThan(ctx, cutoff)
	if err != nil {
		return 0, err
	}
	swept := 0
	for i := range candidates {
		row := &candidates[i]
		referenced, rerr := s.q.AttachmentReferenced(ctx, row.SessionID, row.ID)
		if rerr != nil {
			return swept, rerr
		}
		if referenced {
			continue
		}
		if dir, derr := s.dirFor(row.StorageKey); derr == nil {
			_ = os.RemoveAll(dir)
		}
		deleted, derr := s.q.DeleteAttachment(ctx, row.ID)
		if derr != nil {
			return swept, derr
		}
		if deleted {
			swept++
		}
	}
	return swept, nil
}

// dirFor resolves a storage key (<session>/<attachment>) to an absolute
// directory inside the attachments root, refusing anything that could escape.
func (s *AttachmentsService) dirFor(storageKey string) (string, error) {
	parts := strings.Split(storageKey, "/")
	if len(parts) != 2 || !safeComponent(parts[0]) || !safeComponent(parts[1]) {
		return "", fmt.Errorf("invalid attachment storage key")
	}
	return filepath.Join(s.root, parts[0], parts[1]), nil
}

func safeComponent(value string) bool {
	if value == "" || len(value) > 80 || strings.HasPrefix(value, ".") {
		return false
	}
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-', r == '.':
		default:
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------------------
// Chat resolution (P3.7)
// ---------------------------------------------------------------------------

// Chat attachment limits (shared ATTACHMENT_LIMITS).
const (
	ChatMaxAttachmentsPerMessage  = 10
	ChatMaxImagesPerTurn          = 3
	ChatMaxMessageAttachmentBytes = 25 * 1024 * 1024
)

// ChatAttachment is one resolved attachment for a chat turn: the row plus its
// stored bytes (the normalized image preview or the original text).
type ChatAttachment struct {
	Record *db.AttachmentRecord
	Data   []byte
}

// ResolveForChat validates the attachment ids referenced by one user message
// for a session: at most 10 files and 25 MB per message (409), at most 3
// images (422), each attachment must exist and belong to the session (404) and
// be ready (422). Duplicate ids count once, in first-seen order.
func (s *AttachmentsService) ResolveForChat(ctx context.Context, sessionID string, ids []string) ([]ChatAttachment, error) {
	seen := make(map[string]bool, len(ids))
	unique := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		unique = append(unique, id)
	}
	if len(unique) > ChatMaxAttachmentsPerMessage {
		return nil, conflictErr("You can attach up to %d files to one message", ChatMaxAttachmentsPerMessage)
	}
	rows := make([]*db.AttachmentRecord, 0, len(unique))
	totalBytes := 0
	images := 0
	for _, id := range unique {
		row, err := s.q.GetAttachment(ctx, id)
		if err != nil {
			if errors.Is(err, db.ErrNotFound) {
				return nil, notFoundErr("Attachment not found")
			}
			return nil, err
		}
		// Attachments are session-scoped: a reference from another session is
		// indistinguishable from a missing one.
		if row.SessionID != sessionID {
			return nil, notFoundErr("Attachment not found")
		}
		if row.Status != "ready" {
			return nil, unprocessableErr("Attachment %q is not ready", row.OriginalName)
		}
		if row.Kind == "image" {
			images++
			if images > ChatMaxImagesPerTurn {
				return nil, unprocessableErr("You can send up to %d images in one message", ChatMaxImagesPerTurn)
			}
		}
		totalBytes += row.SizeBytes
		if totalBytes > ChatMaxMessageAttachmentBytes {
			return nil, conflictErr("Attachments must total 25 MB or less")
		}
		rows = append(rows, row)
	}
	out := make([]ChatAttachment, 0, len(rows))
	for _, row := range rows {
		raw, rerr := s.Raw(ctx, row.ID)
		if rerr != nil {
			return nil, rerr
		}
		out = append(out, ChatAttachment{Record: row, Data: raw.Data})
	}
	return out, nil
}

// ModelText returns the text a text attachment contributes to the model
// prompt, bounded to AttachmentMaxExtractedTextChars runes; truncated reports
// whether it was cut. Images return ("", false).
func (c ChatAttachment) ModelText() (text string, truncated bool) {
	if c.Record.Kind != "text" {
		return "", false
	}
	text = strings.TrimPrefix(string(c.Data), "\ufeff")
	runes := []rune(text)
	if len(runes) > AttachmentMaxExtractedTextChars {
		return string(runes[:AttachmentMaxExtractedTextChars]), true
	}
	return text, false
}

// ---------------------------------------------------------------------------
// Name, extension, MIME and content validation
// ---------------------------------------------------------------------------

// sanitizeAttachmentName mirrors the shared helper: final path segment only,
// control characters removed, no leading dots, bounded length, safe fallback.
func sanitizeAttachmentName(input string) string {
	segments := strings.FieldsFunc(input, func(r rune) bool { return r == '/' || r == '\\' })
	name := ""
	if len(segments) > 0 {
		name = segments[len(segments)-1]
	}
	var cleaned strings.Builder
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			continue
		}
		cleaned.WriteRune(r)
	}
	name = strings.TrimSpace(cleaned.String())
	for strings.HasPrefix(name, ".") {
		name = strings.TrimPrefix(name, ".")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return "attachment"
	}
	if len(name) > AttachmentMaxNameLength {
		dot := strings.LastIndex(name, ".")
		extension := ""
		if dot > 0 && len(name)-dot <= 12 {
			extension = name[dot:]
		}
		stem := name
		if extension != "" {
			stem = name[:dot]
		}
		keep := AttachmentMaxNameLength - len(extension)
		if keep < 1 {
			keep = 1
		}
		if len(stem) > keep {
			stem = stem[:keep]
		}
		name = stem + extension
	}
	return name
}

func attachmentExtension(name string) string {
	dot := strings.LastIndex(name, ".")
	if dot <= 0 {
		return ""
	}
	return strings.ToLower(name[dot:])
}

// attachmentMediaTypeForExt maps the allowlisted extensions to (kind, media type).
func attachmentMediaTypeForExt(ext string) (kind, mediaType string, ok bool) {
	switch ext {
	case ".md":
		return "text", "text/markdown", true
	case ".txt", ".log", ".ts", ".tsx", ".js", ".py", ".css":
		return "text", "text/plain", true
	case ".json":
		return "text", "application/json", true
	case ".yaml", ".yml":
		return "text", "text/yaml", true
	case ".xml":
		return "text", "application/xml", true
	case ".csv":
		return "text", "text/csv", true
	case ".png":
		return "image", "image/png", true
	case ".jpg", ".jpeg":
		return "image", "image/jpeg", true
	case ".webp":
		return "image", "image/webp", true
	}
	return "", "", false
}

// validateDeclaredType checks the multipart part's Content-Type against the
// extension's media type. Empty / application/octet-stream declarations are
// accepted (clients often omit the type); a clearly wrong type is 415.
func validateDeclaredType(kind, expectedMedia, declared string) error {
	declared = strings.ToLower(strings.TrimSpace(strings.Split(declared, ";")[0]))
	if declared == "" || declared == "application/octet-stream" {
		return nil
	}
	if kind == "image" {
		if declared == "image/jpg" {
			declared = "image/jpeg"
		}
		if declared != expectedMedia {
			return serviceErrDetails(ErrUnsupportedMedia, nil, "Declared content type %q does not match %s", declared, expectedMedia)
		}
		return nil
	}
	if strings.HasPrefix(declared, "text/") {
		return nil
	}
	switch declared {
	case "application/json", "application/xml", "application/yaml", "application/x-yaml",
		"application/csv", "application/javascript", "application/x-javascript",
		"application/typescript", "application/x-typescript":
		return nil
	}
	return serviceErrDetails(ErrUnsupportedMedia, nil, "Declared content type %q is not a text type", declared)
}

// detectImageMediaType returns the image type from magic bytes, or "".
func detectImageMediaType(data []byte) string {
	switch {
	case len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}):
		return "image/png"
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		return "image/jpeg"
	case len(data) >= 12 && bytes.HasPrefix(data, []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return "image/webp"
	}
	return ""
}

var binaryMagic = [][]byte{
	{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A},
	{0xFF, 0xD8, 0xFF},
	[]byte("GIF8"),
	[]byte("%PDF"),
	[]byte("PK\x03\x04"),
	[]byte("\x7fELF"),
	[]byte("MZ"),
	[]byte("\xD0\xCF\x11\xE0"),
	[]byte("7z\xBC\xAF"),
	[]byte{0x1F, 0x8B},
	[]byte("BZh"),
	[]byte("SQLite format 3"),
}

// validateTextContent returns a refusal message when the bytes are not plain
// UTF-8 text (binary disguised as text), or "" when they are fine.
func validateTextContent(data []byte) string {
	if bytes.IndexByte(data, 0) >= 0 {
		return "Binary files are not accepted as text (NUL bytes found)"
	}
	if !utf8.Valid(data) {
		return "File is not valid UTF-8 text"
	}
	for _, magic := range binaryMagic {
		if bytes.HasPrefix(data, magic) {
			return "Binary files are not accepted as text"
		}
	}
	if len(data) >= 12 && bytes.HasPrefix(data, []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")) {
		return "Binary files are not accepted as text"
	}
	return ""
}

// ---------------------------------------------------------------------------
// Image normalization
// ---------------------------------------------------------------------------

// processImage decodes, validates dimensions and re-encodes an image: PNG and
// JPEG are downscaled to ≤1568 px and re-encoded from pixels (which drops all
// metadata, including EXIF); WebP is validated, stripped of EXIF/XMP chunks and
// must already be within the 1568 px bound (the standard library has no WebP
// decoder, so larger WebP files are refused rather than stored unnormalized).
func processImage(data []byte, detected string) (out []byte, mediaType string, derived *AttachmentDerived, previewName string, err error) {
	switch detected {
	case "image/png":
		cfg, cerr := png.DecodeConfig(bytes.NewReader(data))
		if cerr != nil {
			return nil, "", nil, "", validationErr("Image file is corrupt or not a supported image format")
		}
		if reason := checkImageDimensions(cfg.Width, cfg.Height); reason != "" {
			return nil, "", nil, "", validationErr("%s", reason)
		}
		img, derr := png.Decode(bytes.NewReader(data))
		if derr != nil {
			return nil, "", nil, "", validationErr("Image file is corrupt or not a supported image format")
		}
		img = downscaleToFit(img, AttachmentMaxImageDimension)
		var buf bytes.Buffer
		if eerr := png.Encode(&buf, img); eerr != nil {
			return nil, "", nil, "", validationErr("Image could not be normalized")
		}
		w, h := img.Bounds().Dx(), img.Bounds().Dy()
		return buf.Bytes(), "image/png", imageDerived(w, h, "preview.png"), "preview.png", nil
	case "image/jpeg":
		cfg, cerr := jpeg.DecodeConfig(bytes.NewReader(data))
		if cerr != nil {
			return nil, "", nil, "", validationErr("Image file is corrupt or not a supported image format")
		}
		if reason := checkImageDimensions(cfg.Width, cfg.Height); reason != "" {
			return nil, "", nil, "", validationErr("%s", reason)
		}
		img, derr := jpeg.Decode(bytes.NewReader(data))
		if derr != nil {
			return nil, "", nil, "", validationErr("Image file is corrupt or not a supported image format")
		}
		img = downscaleToFit(img, AttachmentMaxImageDimension)
		var buf bytes.Buffer
		if eerr := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); eerr != nil {
			return nil, "", nil, "", validationErr("Image could not be normalized")
		}
		w, h := img.Bounds().Dx(), img.Bounds().Dy()
		return buf.Bytes(), "image/jpeg", imageDerived(w, h, "preview.jpg"), "preview.jpg", nil
	case "image/webp":
		clean, w, h, werr := processWebP(data)
		if werr != nil {
			return nil, "", nil, "", werr
		}
		if reason := checkImageDimensions(w, h); reason != "" {
			return nil, "", nil, "", validationErr("%s", reason)
		}
		if max(w, h) > AttachmentMaxImageDimension {
			return nil, "", nil, "", validationErr(
				"WebP images larger than %d px are not supported — convert the image to PNG or JPEG", AttachmentMaxImageDimension)
		}
		return clean, "image/webp", imageDerived(w, h, "preview.webp"), "preview.webp", nil
	}
	return nil, "", nil, "", validationErr("Image file is corrupt or not a supported image format")
}

func imageDerived(w, h int, preview string) *AttachmentDerived {
	return &AttachmentDerived{Width: &w, Height: &h, Preview: preview}
}

func checkImageDimensions(w, h int) string {
	if w <= 0 || h <= 0 {
		return "Image has invalid dimensions"
	}
	if int64(w)*int64(h) > AttachmentMaxImagePixels {
		return fmt.Sprintf("Image is too large (%dx%d exceeds %d megapixels)", w, h, AttachmentMaxImagePixels/1_000_000)
	}
	return ""
}

// downscaleToFit scales img down (bilinear) so its longest side is at most
// maxSide. Smaller images are returned unchanged.
func downscaleToFit(src image.Image, maxSide int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= maxSide && h <= maxSide {
		return src
	}
	scale := float64(maxSide) / float64(max(w, h))
	nw := int(math.Round(float64(w) * scale))
	nh := int(math.Round(float64(h) * scale))
	if nw < 1 {
		nw = 1
	}
	if nh < 1 {
		nh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < nh; y++ {
		sy := (float64(y)+0.5)*float64(h)/float64(nh) - 0.5
		y0 := int(math.Floor(sy))
		fy := sy - float64(y0)
		y1 := y0 + 1
		y0 = clampInt(y0, 0, h-1)
		y1 = clampInt(y1, 0, h-1)
		for x := 0; x < nw; x++ {
			sx := (float64(x)+0.5)*float64(w)/float64(nw) - 0.5
			x0 := int(math.Floor(sx))
			fx := sx - float64(x0)
			x1 := x0 + 1
			x0 = clampInt(x0, 0, w-1)
			x1 = clampInt(x1, 0, w-1)
			r00, g00, b00, a00 := src.At(b.Min.X+x0, b.Min.Y+y0).RGBA()
			r10, g10, b10, a10 := src.At(b.Min.X+x1, b.Min.Y+y0).RGBA()
			r01, g01, b01, a01 := src.At(b.Min.X+x0, b.Min.Y+y1).RGBA()
			r11, g11, b11, a11 := src.At(b.Min.X+x1, b.Min.Y+y1).RGBA()
			r := bilerp(float64(r00), float64(r10), float64(r01), float64(r11), fx, fy)
			g := bilerp(float64(g00), float64(g10), float64(g01), float64(g11), fx, fy)
			bl := bilerp(float64(b00), float64(b10), float64(b01), float64(b11), fx, fy)
			a := bilerp(float64(a00), float64(a10), float64(a01), float64(a11), fx, fy)
			idx := dst.PixOffset(x, y)
			dst.Pix[idx] = uint8(clampFloat(r/257.0, 0, 255))
			dst.Pix[idx+1] = uint8(clampFloat(g/257.0, 0, 255))
			dst.Pix[idx+2] = uint8(clampFloat(bl/257.0, 0, 255))
			dst.Pix[idx+3] = uint8(clampFloat(a/257.0, 0, 255))
		}
	}
	return dst
}

func bilerp(c00, c10, c01, c11, fx, fy float64) float64 {
	top := c00*(1-fx) + c10*fx
	bottom := c01*(1-fx) + c11*fx
	return top*(1-fy) + bottom*fy
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// processWebP validates a WebP container, reads its dimensions and strips the
// EXIF and XMP metadata chunks (rebuilding the RIFF container when needed).
func processWebP(data []byte) (out []byte, width, height int, err error) {
	corrupt := validationErr("Image file is corrupt or not a supported image format")
	if len(data) < 16 || !bytes.HasPrefix(data, []byte("RIFF")) || !bytes.Equal(data[8:12], []byte("WEBP")) {
		return nil, 0, 0, corrupt
	}
	type chunk struct {
		fourcc  string
		payload []byte
	}
	var chunks []chunk
	offset := 12
	for offset+8 <= len(data) {
		fourcc := string(data[offset : offset+4])
		size := int(binary.LittleEndian.Uint32(data[offset+4 : offset+8]))
		if size < 0 || offset+8+size > len(data) {
			return nil, 0, 0, corrupt
		}
		chunks = append(chunks, chunk{fourcc: fourcc, payload: data[offset+8 : offset+8+size]})
		offset += 8 + size
		if size%2 == 1 {
			offset++
		}
	}
	if len(chunks) == 0 {
		return nil, 0, 0, corrupt
	}
	var vp8x *chunk
	for i := range chunks {
		if chunks[i].fourcc == "VP8X" {
			vp8x = &chunks[i]
		}
	}
	switch {
	case vp8x != nil:
		if len(vp8x.payload) < 10 {
			return nil, 0, 0, corrupt
		}
		width = 1 + int(vp8x.payload[4]) | int(vp8x.payload[5])<<8 | int(vp8x.payload[6])<<16
		height = 1 + int(vp8x.payload[7]) | int(vp8x.payload[8])<<8 | int(vp8x.payload[9])<<16
	case chunks[0].fourcc == "VP8 ":
		p := chunks[0].payload
		if len(p) < 10 || p[3] != 0x9D || p[4] != 0x01 || p[5] != 0x2A {
			return nil, 0, 0, corrupt
		}
		width = int(binary.LittleEndian.Uint16(p[6:8])) & 0x3FFF
		height = int(binary.LittleEndian.Uint16(p[8:10])) & 0x3FFF
	case chunks[0].fourcc == "VP8L":
		p := chunks[0].payload
		if len(p) < 5 || p[0] != 0x2F {
			return nil, 0, 0, corrupt
		}
		bits := binary.LittleEndian.Uint32(p[1:5])
		width = 1 + int(bits&0x3FFF)
		height = 1 + int((bits>>14)&0x3FFF)
	default:
		return nil, 0, 0, corrupt
	}
	if width <= 0 || height <= 0 {
		return nil, 0, 0, corrupt
	}

	// Strip EXIF/XMP chunks when present; otherwise the bytes are already clean.
	needsStrip := false
	for _, c := range chunks {
		if c.fourcc == "EXIF" || c.fourcc == "XMP " {
			needsStrip = true
			break
		}
	}
	if !needsStrip {
		return data, width, height, nil
	}
	kept := make([]chunk, 0, len(chunks))
	for _, c := range chunks {
		if c.fourcc == "EXIF" || c.fourcc == "XMP " {
			continue
		}
		if c.fourcc == "VP8X" {
			flags := append([]byte(nil), c.payload...)
			flags[0] &^= 0x08 | 0x04 // clear EXIF and XMP flags
			c.payload = flags
		}
		kept = append(kept, c)
	}
	var body bytes.Buffer
	body.WriteString("WEBP")
	for _, c := range kept {
		body.WriteString(c.fourcc)
		var size [4]byte
		binary.LittleEndian.PutUint32(size[:], uint32(len(c.payload)))
		body.Write(size[:])
		body.Write(c.payload)
		if len(c.payload)%2 == 1 {
			body.WriteByte(0)
		}
	}
	var riff bytes.Buffer
	riff.WriteString("RIFF")
	var riffSize [4]byte
	binary.LittleEndian.PutUint32(riffSize[:], uint32(body.Len()))
	riff.Write(riffSize[:])
	riff.Write(body.Bytes())
	return riff.Bytes(), width, height, nil
}
