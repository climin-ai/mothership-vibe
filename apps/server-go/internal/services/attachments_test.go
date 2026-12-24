package services

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

type attachmentTestEnv struct {
	svc       *AttachmentsService
	q         *db.Queries
	dataDir   string
	sessionID string
}

func newAttachmentTestEnv(t *testing.T) *attachmentTestEnv {
	t.Helper()
	env := newProviderTestEnv(t, nil)
	ctx := context.Background()
	prov := "prov_climin"
	sess, err := NewSessionService(env.q).Create(ctx, CreateSessionInput{Kind: "chat", ProviderID: &prov})
	if err != nil {
		t.Fatalf("session: %v", err)
	}
	dataDir := t.TempDir()
	return &attachmentTestEnv{svc: NewAttachmentsService(env.q, dataDir), q: env.q, dataDir: dataDir, sessionID: sess.ID}
}

func (e *attachmentTestEnv) attachmentDir(id string) string {
	return filepath.Join(e.dataDir, "attachments", e.sessionID, id)
}

func solidImage(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 120, A: 255})
		}
	}
	return img
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func pngChunk(kind string, data []byte) []byte {
	var b bytes.Buffer
	var l [4]byte
	binary.BigEndian.PutUint32(l[:], uint32(len(data)))
	b.Write(l[:])
	b.WriteString(kind)
	b.Write(data)
	crc := crc32.ChecksumIEEE(append([]byte(kind), data...))
	var c [4]byte
	binary.BigEndian.PutUint32(c[:], crc)
	b.Write(c[:])
	return b.Bytes()
}

// pngWithExif injects a fake eXIf chunk right after IHDR so tests can prove
// the normalizer drops metadata.
func pngWithExif(t *testing.T, img image.Image, secret string) []byte {
	t.Helper()
	raw := encodePNG(t, img)
	out := append([]byte{}, raw[:33]...)
	// A valid little-endian TIFF header keeps the eXIf chunk well-formed.
	payload := append([]byte("Exif\x00\x00II*\x00\x08\x00\x00\x00"), []byte(secret)...)
	out = append(out, pngChunk("eXIf", payload)...)
	out = append(out, raw[33:]...)
	return out
}

// pngHeaderOnly builds a PNG signature + IHDR claiming the given dimensions
// (used for the decompression-bomb guard).
func pngHeaderOnly(w, h uint32) []byte {
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], w)
	binary.BigEndian.PutUint32(ihdr[4:8], h)
	ihdr[8] = 8 // bit depth
	ihdr[9] = 2 // truecolor
	out := append([]byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}, pngChunk("IHDR", ihdr)...)
	return out
}

func webpChunk(fourcc string, payload []byte) []byte {
	var b bytes.Buffer
	b.WriteString(fourcc)
	var l [4]byte
	binary.LittleEndian.PutUint32(l[:], uint32(len(payload)))
	b.Write(l[:])
	b.Write(payload)
	if len(payload)%2 == 1 {
		b.WriteByte(0)
	}
	return b.Bytes()
}

func buildWebP(chunks ...[]byte) []byte {
	var body bytes.Buffer
	body.WriteString("WEBP")
	for _, c := range chunks {
		body.Write(c)
	}
	var out bytes.Buffer
	out.WriteString("RIFF")
	var size [4]byte
	binary.LittleEndian.PutUint32(size[:], uint32(body.Len()))
	out.Write(size[:])
	out.Write(body.Bytes())
	return out.Bytes()
}

func vp8xChunk(flags byte, w, h int) []byte {
	p := make([]byte, 10)
	p[0] = flags
	ww := uint32(w - 1)
	hh := uint32(h - 1)
	p[4], p[5], p[6] = byte(ww), byte(ww>>8), byte(ww>>16)
	p[7], p[8], p[9] = byte(hh), byte(hh>>8), byte(hh>>16)
	return webpChunk("VP8X", p)
}

func vp8Chunk(w, h int) []byte {
	p := make([]byte, 10)
	p[3], p[4], p[5] = 0x9D, 0x01, 0x2A
	binary.LittleEndian.PutUint16(p[6:8], uint16(w))
	binary.LittleEndian.PutUint16(p[8:10], uint16(h))
	return webpChunk("VP8 ", p)
}

func TestAttachmentsUploadText(t *testing.T) {
	e := newAttachmentTestEnv(t)
	ctx := context.Background()
	content := []byte("# Notes\n\nHello attachment.\n")

	dto, err := e.svc.Upload(ctx, e.sessionID, "notes.md", "text/markdown", content)
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}
	if !strings.HasPrefix(dto.ID, "att_") || dto.SessionID != e.sessionID || dto.OriginalName != "notes.md" ||
		dto.MediaType != "text/markdown" || dto.SizeBytes != len(content) || dto.Kind != "text" ||
		dto.Status != "ready" || dto.CreatedAt == "" || dto.UpdatedAt == "" {
		t.Fatalf("dto = %+v", dto)
	}
	if dto.Derived == nil || dto.Derived.Truncated == nil || *dto.Derived.Truncated ||
		dto.Derived.Characters == nil || *dto.Derived.Characters != len(content) ||
		dto.Derived.OriginalCharacters == nil || *dto.Derived.OriginalCharacters != len(content) {
		t.Fatalf("derived = %+v", dto.Derived)
	}
	// Stored under <dataDir>/attachments/<session>/<id>/.
	stored, err := os.ReadFile(filepath.Join(e.attachmentDir(dto.ID), "file"))
	if err != nil {
		t.Fatalf("stored file: %v", err)
	}
	if !bytes.Equal(stored, content) {
		t.Fatalf("stored bytes differ")
	}
	row, err := e.q.GetAttachment(ctx, dto.ID)
	if err != nil {
		t.Fatalf("GetAttachment: %v", err)
	}
	if row.StorageKey != e.sessionID+"/"+dto.ID || row.Status != "ready" {
		t.Fatalf("row = %+v", row)
	}

	// Raw returns the original bytes for text.
	raw, err := e.svc.Raw(ctx, dto.ID)
	if err != nil {
		t.Fatalf("Raw: %v", err)
	}
	if !bytes.Equal(raw.Data, content) || raw.MediaType != "text/markdown" || raw.Inline || raw.Filename != "notes.md" {
		t.Fatalf("raw = %+v", raw)
	}

	// Truncation metadata for very long text: the stored bytes stay original.
	long := bytes.Repeat([]byte("a"), AttachmentMaxExtractedTextChars+50)
	dto2, err := e.svc.Upload(ctx, e.sessionID, "big.log", "", long)
	if err != nil {
		t.Fatalf("Upload big: %v", err)
	}
	if dto2.Derived == nil || dto2.Derived.Truncated == nil || !*dto2.Derived.Truncated ||
		*dto2.Derived.Characters != AttachmentMaxExtractedTextChars || *dto2.Derived.OriginalCharacters != len(long) {
		t.Fatalf("big derived = %+v", dto2.Derived)
	}
	if dto2.SizeBytes != len(long) || dto2.MediaType != "text/plain" {
		t.Fatalf("big dto = %+v", dto2)
	}

	// Filenames are sanitized.
	for in, want := range map[string]string{
		"../../etc/evil.md":      "evil.md",
		"a/b/c.txt":              "c.txt",
		".hidden.txt":            "hidden.txt",
		"":                       "attachment",
		"name\x00with\x01ctl.md": "namewithctl.md",
	} {
		got := sanitizeAttachmentName(in)
		if got != want {
			t.Errorf("sanitizeAttachmentName(%q) = %q, want %q", in, got, want)
		}
	}
	longName := strings.Repeat("x", 200) + ".md"
	if got := sanitizeAttachmentName(longName); len(got) > AttachmentMaxNameLength || !strings.HasSuffix(got, ".md") {
		t.Errorf("long name sanitized to %q", got)
	}
}

func TestAttachmentsRejectInvalidText(t *testing.T) {
	e := newAttachmentTestEnv(t)
	ctx := context.Background()
	cases := []struct {
		name string
		file string
		data []byte
	}{
		{"nul bytes", "binary.txt", []byte("hello\x00world")},
		{"invalid utf8", "latin.log", []byte{0xFF, 0xFE, 0x41}},
		{"png as text", "fake.md", encodePNG(t, solidImage(4, 4))},
		{"pdf as text", "doc.txt", []byte("%PDF-1.7\n...")},
		{"elf as text", "run.txt", []byte("\x7fELF\x02\x01\x01")},
		{"empty", "empty.md", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := e.svc.Upload(ctx, e.sessionID, tc.file, "", tc.data)
			if !errors.Is(err, ErrValidation) {
				t.Fatalf("err = %v, want validation", err)
			}
		})
	}
	// Nothing was persisted for rejected uploads.
	items, _, err := e.svc.List(ctx, e.sessionID, db.ListParams{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("rejected uploads left rows: %+v", items)
	}
}

func TestAttachmentsRejectUnsupportedTypes(t *testing.T) {
	e := newAttachmentTestEnv(t)
	ctx := context.Background()
	for _, name := range []string{"report.pdf", "setup.exe", "archive.zip", "noext"} {
		_, err := e.svc.Upload(ctx, e.sessionID, name, "", []byte("some content"))
		if !errors.Is(err, ErrUnsupportedMedia) {
			t.Errorf("Upload %q err = %v, want unsupported media", name, err)
		}
	}
	// Declared type mismatches → 415.
	pngData := encodePNG(t, solidImage(4, 4))
	if _, err := e.svc.Upload(ctx, e.sessionID, "pic.png", "image/jpeg", pngData); !errors.Is(err, ErrUnsupportedMedia) {
		t.Errorf("png declared jpeg err = %v, want unsupported media", err)
	}
	if _, err := e.svc.Upload(ctx, e.sessionID, "notes.md", "image/png", []byte("hello")); !errors.Is(err, ErrUnsupportedMedia) {
		t.Errorf("md declared png err = %v, want unsupported media", err)
	}
	// Extension vs magic mismatch → 415.
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, solidImage(4, 4), nil); err != nil {
		t.Fatalf("jpeg: %v", err)
	}
	if _, err := e.svc.Upload(ctx, e.sessionID, "pic.png", "", jpgBuf.Bytes()); !errors.Is(err, ErrUnsupportedMedia) {
		t.Errorf("jpeg bytes as .png err = %v, want unsupported media", err)
	}
	// Accepted declaration variants: empty, octet-stream, text/plain for .md, image/jpg alias.
	for _, tc := range []struct {
		file, declared string
		data           []byte
	}{
		{"a.md", "text/plain", []byte("# hi")},
		{"b.md", "application/octet-stream", []byte("# hi")},
		{"c.json", "application/json", []byte(`{"a":1}`)},
		{"d.png", "image/jpg", jpgBuf.Bytes()}, // extension mismatch still wins
	} {
		if tc.file == "d.png" {
			continue
		}
		if _, err := e.svc.Upload(ctx, e.sessionID, tc.file, tc.declared, tc.data); err != nil {
			t.Errorf("Upload %s declared %q: %v", tc.file, tc.declared, err)
		}
	}
	var jpgAlias bytes.Buffer
	if err := jpeg.Encode(&jpgAlias, solidImage(4, 4), nil); err != nil {
		t.Fatalf("jpeg: %v", err)
	}
	if _, err := e.svc.Upload(ctx, e.sessionID, "e.jpg", "image/jpg", jpgAlias.Bytes()); err != nil {
		t.Errorf("image/jpg alias rejected: %v", err)
	}
}

func TestAttachmentsSizeCaps(t *testing.T) {
	e := newAttachmentTestEnv(t)
	ctx := context.Background()
	bigText := bytes.Repeat([]byte("a"), AttachmentMaxTextBytes+1)
	if _, err := e.svc.Upload(ctx, e.sessionID, "big.txt", "", bigText); !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("oversized text err = %v, want payload too large", err)
	}
	bigImage := append([]byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}, make([]byte, AttachmentMaxImageBytes)...)
	if _, err := e.svc.Upload(ctx, e.sessionID, "big.png", "", bigImage); !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("oversized image err = %v, want payload too large", err)
	}
}

func TestAttachmentsImageNormalization(t *testing.T) {
	e := newAttachmentTestEnv(t)
	ctx := context.Background()

	// 4000×3000 PNG with an eXIf chunk → downscaled to ≤1568 px, EXIF gone.
	orig := pngWithExif(t, solidImage(4000, 3000), "SECRET-EXIF-PAYLOAD")
	if !bytes.Contains(orig, []byte("SECRET-EXIF-PAYLOAD")) {
		t.Fatal("test fixture missing EXIF payload")
	}
	dto, err := e.svc.Upload(ctx, e.sessionID, "screenshot.png", "image/png", orig)
	if err != nil {
		t.Fatalf("Upload png: %v", err)
	}
	if dto.Kind != "image" || dto.MediaType != "image/png" || dto.Status != "ready" {
		t.Fatalf("dto = %+v", dto)
	}
	if dto.Derived == nil || dto.Derived.Width == nil || dto.Derived.Height == nil ||
		*dto.Derived.Width != 1568 || *dto.Derived.Height != 1176 || dto.Derived.Preview != "preview.png" {
		t.Fatalf("derived = %+v", dto.Derived)
	}
	raw, err := e.svc.Raw(ctx, dto.ID)
	if err != nil {
		t.Fatalf("Raw: %v", err)
	}
	if !raw.Inline || raw.ContentType != "image/png" || raw.Filename != "screenshot.png" {
		t.Fatalf("raw meta = %+v", raw)
	}
	if bytes.Contains(raw.Data, []byte("SECRET-EXIF-PAYLOAD")) || bytes.Contains(raw.Data, []byte("eXIf")) {
		t.Fatal("EXIF metadata survived image normalization")
	}
	if dto.SizeBytes != len(raw.Data) {
		t.Fatalf("size_bytes = %d, stored = %d", dto.SizeBytes, len(raw.Data))
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(raw.Data))
	if err != nil {
		t.Fatalf("normalized PNG invalid: %v", err)
	}
	if cfg.Width != 1568 || cfg.Height != 1176 {
		t.Fatalf("normalized dims = %dx%d", cfg.Width, cfg.Height)
	}
	if _, err := os.Stat(filepath.Join(e.attachmentDir(dto.ID), "preview.png")); err != nil {
		t.Fatalf("preview file missing: %v", err)
	}
	// The original upload was not kept on disk.
	if _, err := os.Stat(filepath.Join(e.attachmentDir(dto.ID), "file")); !os.IsNotExist(err) {
		t.Fatalf("original file kept alongside preview (err=%v)", err)
	}

	// 2000×1000 JPEG → 1568×784, re-encoded as JPEG.
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, solidImage(2000, 1000), &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("jpeg: %v", err)
	}
	jdto, err := e.svc.Upload(ctx, e.sessionID, "photo.jpeg", "image/jpeg", jpgBuf.Bytes())
	if err != nil {
		t.Fatalf("Upload jpeg: %v", err)
	}
	if jdto.MediaType != "image/jpeg" || jdto.Derived == nil || *jdto.Derived.Width != 1568 || *jdto.Derived.Height != 784 || jdto.Derived.Preview != "preview.jpg" {
		t.Fatalf("jpeg dto = %+v / %+v", jdto, jdto.Derived)
	}
	jraw, err := e.svc.Raw(ctx, jdto.ID)
	if err != nil {
		t.Fatalf("Raw jpeg: %v", err)
	}
	jcfg, err := jpeg.DecodeConfig(bytes.NewReader(jraw.Data))
	if err != nil || jcfg.Width != 1568 || jcfg.Height != 784 {
		t.Fatalf("normalized jpeg = %+v (err=%v)", jcfg, err)
	}

	// Small images keep their dimensions.
	sdto, err := e.svc.Upload(ctx, e.sessionID, "small.png", "", encodePNG(t, solidImage(100, 50)))
	if err != nil {
		t.Fatalf("Upload small: %v", err)
	}
	if *sdto.Derived.Width != 100 || *sdto.Derived.Height != 50 {
		t.Fatalf("small derived = %+v", sdto.Derived)
	}

	// Corrupt image → 400 (row marked failed, no files left).
	if _, err := e.svc.Upload(ctx, e.sessionID, "broken.png", "", append([]byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}, []byte("garbage")...)); !errors.Is(err, ErrValidation) {
		t.Fatalf("corrupt png err = %v, want validation", err)
	}
	// Decompression bomb: header claims 6000×5000 = 30 MP > 24 MP.
	if _, err := e.svc.Upload(ctx, e.sessionID, "bomb.png", "", pngHeaderOnly(6000, 5000)); !errors.Is(err, ErrValidation) {
		t.Fatalf("bomb png err = %v, want validation", err)
	}
}

func TestAttachmentsWebP(t *testing.T) {
	e := newAttachmentTestEnv(t)
	ctx := context.Background()

	// VP8X container with an EXIF chunk: EXIF is stripped, dimensions parsed.
	webp := buildWebP(
		vp8xChunk(0x08, 800, 600), // EXIF flag set
		vp8Chunk(800, 600),
		webpChunk("EXIF", []byte("Exif\x00\x00SECRET-WEBP-EXIF")),
	)
	if !bytes.Contains(webp, []byte("SECRET-WEBP-EXIF")) {
		t.Fatal("fixture missing EXIF")
	}
	dto, err := e.svc.Upload(ctx, e.sessionID, "anim.webp", "image/webp", webp)
	if err != nil {
		t.Fatalf("Upload webp: %v", err)
	}
	if dto.MediaType != "image/webp" || *dto.Derived.Width != 800 || *dto.Derived.Height != 600 || dto.Derived.Preview != "preview.webp" {
		t.Fatalf("webp dto = %+v / %+v", dto, dto.Derived)
	}
	raw, err := e.svc.Raw(ctx, dto.ID)
	if err != nil {
		t.Fatalf("Raw webp: %v", err)
	}
	if bytes.Contains(raw.Data, []byte("SECRET-WEBP-EXIF")) || bytes.Contains(raw.Data, []byte("EXIF")) {
		t.Fatal("WebP EXIF chunk survived")
	}
	if raw.Data[0] != 'R' || raw.Data[1] != 'I' || raw.Data[2] != 'F' || raw.Data[3] != 'F' {
		t.Fatal("cleaned WebP is not a RIFF container")
	}
	// The VP8X EXIF flag is cleared (first chunk payload flags byte at offset 20).
	if raw.Data[20]&0x08 != 0 {
		t.Fatalf("VP8X EXIF flag still set: %#x", raw.Data[20])
	}
	if !bytes.Contains(raw.Data, []byte("VP8 ")) {
		t.Fatal("VP8 payload lost while stripping EXIF")
	}

	// Simple lossy WebP (no metadata) passes through unchanged.
	simple := buildWebP(vp8Chunk(640, 480))
	sdto, err := e.svc.Upload(ctx, e.sessionID, "simple.webp", "", simple)
	if err != nil {
		t.Fatalf("Upload simple webp: %v", err)
	}
	if *sdto.Derived.Width != 640 || *sdto.Derived.Height != 480 {
		t.Fatalf("simple webp derived = %+v", sdto.Derived)
	}
	sraw, _ := e.svc.Raw(ctx, sdto.ID)
	if !bytes.Equal(sraw.Data, simple) {
		t.Fatal("metadata-free WebP should pass through unchanged")
	}

	// Oversized WebP cannot be downscaled without a decoder → 400.
	big := buildWebP(vp8xChunk(0, 2000, 1000), vp8Chunk(2000, 1000))
	if _, err := e.svc.Upload(ctx, e.sessionID, "big.webp", "", big); !errors.Is(err, ErrValidation) {
		t.Fatalf("oversized webp err = %v, want validation", err)
	}
	// Corrupt WebP → 400.
	if _, err := e.svc.Upload(ctx, e.sessionID, "bad.webp", "", []byte("RIFF\x04\x00\x00\x00WEBP")); !errors.Is(err, ErrValidation) {
		t.Fatalf("corrupt webp err = %v, want validation", err)
	}
}

func TestAttachmentsQuotaDeleteListGet(t *testing.T) {
	e := newAttachmentTestEnv(t)
	ctx := context.Background()

	// Session quota: seed a 100 MB row, then any upload is 409.
	big := 100 * 1024 * 1024
	if err := e.q.CreateAttachment(ctx, &db.AttachmentRecord{
		ID: "att_quota", SessionID: e.sessionID, OriginalName: "old.txt", MediaType: "text/plain",
		SizeBytes: big, Kind: "text", StorageKey: e.sessionID + "/att_quota", Status: "ready",
	}); err != nil {
		t.Fatalf("seed quota row: %v", err)
	}
	if _, err := e.svc.Upload(ctx, e.sessionID, "more.txt", "", []byte("hello")); !errors.Is(err, ErrConflict) {
		t.Fatalf("quota err = %v, want conflict", err)
	}
	if _, err := e.q.DeleteAttachment(ctx, "att_quota"); err != nil {
		t.Fatalf("cleanup quota row: %v", err)
	}

	// Upload three text files and paginate.
	ids := make([]string, 0, 3)
	for _, name := range []string{"one.md", "two.txt", "three.json"} {
		dto, err := e.svc.Upload(ctx, e.sessionID, name, "", []byte("content of "+name))
		if err != nil {
			t.Fatalf("Upload %s: %v", name, err)
		}
		ids = append(ids, dto.ID)
	}
	page1, cursor, err := e.svc.List(ctx, e.sessionID, db.ListParams{Limit: 2})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(page1) != 2 || cursor == nil {
		t.Fatalf("page1 = %d, cursor = %v", len(page1), cursor)
	}
	page2, cursor2, err := e.svc.List(ctx, e.sessionID, db.ListParams{Limit: 2, Cursor: *cursor})
	if err != nil {
		t.Fatalf("List page2: %v", err)
	}
	if len(page2) != 1 || cursor2 != nil || page2[0].ID == page1[0].ID || page2[0].ID == page1[1].ID {
		t.Fatalf("page2 = %+v, cursor2 = %v", page2, cursor2)
	}
	if _, _, err := e.svc.List(ctx, "sess_nope", db.ListParams{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown session list err = %v", err)
	}

	// Get + Delete.
	if _, err := e.svc.Get(ctx, ids[0]); err != nil {
		t.Fatalf("Get: %v", err)
	}
	if _, err := e.svc.Get(ctx, "att_nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get unknown err = %v", err)
	}
	if _, err := e.svc.Upload(ctx, "sess_nope", "a.txt", "", []byte("x")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("upload unknown session err = %v", err)
	}
	deleted, err := e.svc.Delete(ctx, ids[0])
	if err != nil || !deleted {
		t.Fatalf("Delete = %v, %v", deleted, err)
	}
	if _, err := os.Stat(e.attachmentDir(ids[0])); !os.IsNotExist(err) {
		t.Fatalf("attachment dir survived delete (err=%v)", err)
	}
	if deleted, _ := e.svc.Delete(ctx, ids[0]); deleted {
		t.Fatal("second delete should report false")
	}
	if _, err := e.svc.Raw(ctx, ids[0]); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Raw after delete err = %v", err)
	}
}

func TestAttachmentsQuotaConcurrentUploads(t *testing.T) {
	e := newAttachmentTestEnv(t)
	ctx := context.Background()
	oneMB := int64(1 << 20)
	if err := e.q.CreateAttachment(ctx, &db.AttachmentRecord{
		ID: "att_quota_race", SessionID: e.sessionID, OriginalName: "old.txt", MediaType: "text/plain",
		SizeBytes: AttachmentMaxSessionBytes - int(oneMB), Kind: "text", StorageKey: e.sessionID + "/att_quota_race", Status: "ready",
	}); err != nil {
		t.Fatalf("seed quota row: %v", err)
	}
	data := bytes.Repeat([]byte("a"), int(oneMB))
	start := make(chan struct{})
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, err := e.svc.Upload(ctx, e.sessionID, fmt.Sprintf("race-%d.txt", i), "", data)
			errs <- err
		}(i)
	}
	close(start)
	wg.Wait()
	close(errs)
	success, conflicts := 0, 0
	for err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, ErrConflict):
			conflicts++
		default:
			t.Fatalf("upload error = %v", err)
		}
	}
	if success != 1 || conflicts != 1 {
		t.Fatalf("concurrent quota results: success=%d conflicts=%d", success, conflicts)
	}
	total, err := e.q.SessionAttachmentBytes(ctx, e.sessionID)
	if err != nil {
		t.Fatalf("SessionAttachmentBytes: %v", err)
	}
	if total > AttachmentMaxSessionBytes {
		t.Fatalf("total bytes = %d, quota = %d", total, AttachmentMaxSessionBytes)
	}
}

func TestAttachmentsRecoveryAndAbandonedSweep(t *testing.T) {
	e := newAttachmentTestEnv(t)
	ctx := context.Background()
	old := "2020-01-01T00:00:00.000Z"

	makeRow := func(id, status, createdAt string) {
		t.Helper()
		if err := e.q.CreateAttachment(ctx, &db.AttachmentRecord{
			ID: id, SessionID: e.sessionID, OriginalName: id + ".txt", MediaType: "text/plain",
			SizeBytes: 3, Kind: "text", StorageKey: e.sessionID + "/" + id, Status: status, CreatedAt: createdAt,
		}); err != nil {
			t.Fatalf("create %s: %v", id, err)
		}
		dir := e.attachmentDir(id)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "file"), []byte("abc"), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
	}

	// A crashed upload left in processing → failed on recovery.
	makeRow("att_stuck", "processing", old)
	// Abandoned ready uploads older than 24 h: one referenced, one not.
	makeRow("att_abandoned", "ready", old)
	makeRow("att_referenced", "ready", old)
	// A fresh upload is never swept.
	fresh := nowStamp()
	makeRow("att_fresh", "ready", fresh)

	parts, _ := json.Marshal([]map[string]any{{"type": "data-attachment", "data": map[string]any{"id": "att_referenced", "name": "att_referenced.txt", "kind": "text"}}})
	ps := string(parts)
	if err := e.q.InsertMessage(ctx, &db.Message{
		ID: "msg_ref", SessionID: e.sessionID, Role: "user", Content: "see attached", PartsJSON: &ps, CreatedAt: fresh,
	}); err != nil {
		t.Fatalf("insert message: %v", err)
	}

	failed, swept, err := e.svc.Recover(ctx)
	if err != nil {
		t.Fatalf("Recover: %v", err)
	}
	if failed != 1 || swept != 1 {
		t.Fatalf("Recover failed=%d swept=%d, want 1/1", failed, swept)
	}
	stuck, err := e.q.GetAttachment(ctx, "att_stuck")
	if err != nil || stuck.Status != "failed" {
		t.Fatalf("stuck row = %+v (err=%v)", stuck, err)
	}
	if _, err := e.q.GetAttachment(ctx, "att_abandoned"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("abandoned row still present: %v", err)
	}
	if _, err := os.Stat(e.attachmentDir("att_abandoned")); !os.IsNotExist(err) {
		t.Fatalf("abandoned files not removed (err=%v)", err)
	}
	if _, err := e.q.GetAttachment(ctx, "att_referenced"); err != nil {
		t.Fatalf("referenced row was swept: %v", err)
	}
	if _, err := e.q.GetAttachment(ctx, "att_fresh"); err != nil {
		t.Fatalf("fresh row was swept: %v", err)
	}
	// Failed rows are not served by raw.
	if _, err := e.svc.Raw(ctx, "att_stuck"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("raw of failed attachment err = %v, want not found", err)
	}
}

// P3.7: POST /chat resolves data-attachment references through ResolveForChat.
func TestAttachmentsResolveForChat(t *testing.T) {
	e := newAttachmentTestEnv(t)
	ctx := context.Background()

	notes, err := e.svc.Upload(ctx, e.sessionID, "notes.md", "text/markdown", []byte("# Notes\n"))
	if err != nil {
		t.Fatalf("Upload notes: %v", err)
	}
	shot, err := e.svc.Upload(ctx, e.sessionID, "shot.png", "image/png", encodePNG(t, solidImage(64, 48)))
	if err != nil {
		t.Fatalf("Upload shot: %v", err)
	}

	// Duplicates collapse in first-seen order; blank ids are ignored.
	items, err := e.svc.ResolveForChat(ctx, e.sessionID, []string{notes.ID, shot.ID, notes.ID, " "})
	if err != nil {
		t.Fatalf("ResolveForChat: %v", err)
	}
	if len(items) != 2 || items[0].Record.ID != notes.ID || items[1].Record.ID != shot.ID {
		t.Fatalf("items = %+v", items)
	}
	if text, truncated := items[0].ModelText(); text != "# Notes\n" || truncated {
		t.Fatalf("notes ModelText = %q, %v", text, truncated)
	}
	if text, truncated := items[1].ModelText(); text != "" || truncated {
		t.Fatalf("image ModelText = %q, %v", text, truncated)
	}

	// Unknown id and another session's id are both 404 (indistinguishable).
	if _, err := e.svc.ResolveForChat(ctx, e.sessionID, []string{"att_missing"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown id err = %v, want not found", err)
	}
	prov := "prov_climin"
	other, err := NewSessionService(e.q).Create(ctx, CreateSessionInput{Kind: "chat", ProviderID: &prov})
	if err != nil {
		t.Fatalf("second session: %v", err)
	}
	if _, err := e.svc.ResolveForChat(ctx, other.ID, []string{notes.ID}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-session err = %v, want not found", err)
	}

	// A row that is not ready yet is 422.
	if err := e.q.CreateAttachment(ctx, &db.AttachmentRecord{
		ID: "att_proc", SessionID: e.sessionID, OriginalName: "slow.txt", MediaType: "text/plain",
		SizeBytes: 5, Kind: "text", StorageKey: e.sessionID + "/att_proc", Status: "processing",
	}); err != nil {
		t.Fatalf("seed processing row: %v", err)
	}
	if _, err := e.svc.ResolveForChat(ctx, e.sessionID, []string{"att_proc"}); !errors.Is(err, ErrUnprocessable) {
		t.Fatalf("not-ready err = %v, want unprocessable", err)
	}

	// More than 3 images in one message is 422.
	imageIDs := []string{shot.ID}
	for i := 0; i < 3; i++ {
		dto, err := e.svc.Upload(ctx, e.sessionID, fmt.Sprintf("extra%d.png", i), "image/png", encodePNG(t, solidImage(8, 8)))
		if err != nil {
			t.Fatalf("Upload extra image %d: %v", i, err)
		}
		imageIDs = append(imageIDs, dto.ID)
	}
	if _, err := e.svc.ResolveForChat(ctx, e.sessionID, imageIDs); !errors.Is(err, ErrUnprocessable) {
		t.Fatalf("4 images err = %v, want unprocessable", err)
	}

	// More than 10 files in one message is 409.
	fileIDs := make([]string, 0, ChatMaxAttachmentsPerMessage+1)
	for i := 0; i < ChatMaxAttachmentsPerMessage+1; i++ {
		dto, err := e.svc.Upload(ctx, e.sessionID, fmt.Sprintf("f%d.txt", i), "", []byte("x"))
		if err != nil {
			t.Fatalf("Upload file %d: %v", i, err)
		}
		fileIDs = append(fileIDs, dto.ID)
	}
	if _, err := e.svc.ResolveForChat(ctx, e.sessionID, fileIDs); !errors.Is(err, ErrConflict) {
		t.Fatalf("11 files err = %v, want conflict", err)
	}

	// More than 25 MB in one message is 409 (checked before any raw read).
	if err := e.q.CreateAttachment(ctx, &db.AttachmentRecord{
		ID: "att_huge", SessionID: e.sessionID, OriginalName: "huge.txt", MediaType: "text/plain",
		SizeBytes: ChatMaxMessageAttachmentBytes + 1, Kind: "text", StorageKey: e.sessionID + "/att_huge", Status: "ready",
	}); err != nil {
		t.Fatalf("seed huge row: %v", err)
	}
	if _, err := e.svc.ResolveForChat(ctx, e.sessionID, []string{notes.ID, "att_huge"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("25 MB err = %v, want conflict", err)
	}
}

// P3.7: text attachments reach the model without a BOM and bounded to 100k runes.
func TestChatAttachmentModelText(t *testing.T) {
	bom := ChatAttachment{Record: &db.AttachmentRecord{Kind: "text"}, Data: []byte("\ufeffhello")}
	if text, truncated := bom.ModelText(); text != "hello" || truncated {
		t.Fatalf("BOM ModelText = %q, %v", text, truncated)
	}
	long := ChatAttachment{
		Record: &db.AttachmentRecord{Kind: "text"},
		Data:   []byte(strings.Repeat("é", AttachmentMaxExtractedTextChars+10)),
	}
	text, truncated := long.ModelText()
	if !truncated || len([]rune(text)) != AttachmentMaxExtractedTextChars {
		t.Fatalf("long ModelText truncated=%v runes=%d", truncated, len([]rune(text)))
	}
	img := ChatAttachment{Record: &db.AttachmentRecord{Kind: "image"}, Data: []byte("png")}
	if text, truncated := img.ModelText(); text != "" || truncated {
		t.Fatalf("image ModelText = %q, %v", text, truncated)
	}
}
