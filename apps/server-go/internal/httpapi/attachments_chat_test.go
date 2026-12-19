package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

func attachmentPart(id, kind, mediaType, name string) map[string]any {
	return map[string]any{
		"type": "data-attachment",
		"data": map[string]any{"id": id, "kind": kind, "media_type": mediaType, "original_name": name},
	}
}

func chatBodyWithParts(sessionID string, parts []map[string]any) string {
	body := map[string]any{
		"session_id": sessionID,
		"messages": []map[string]any{
			{"id": "u1", "role": "user", "parts": parts},
		},
	}
	b, _ := json.Marshal(body)
	return string(b)
}

// createProviderAndSession creates a provider (with an explicit vision flag and
// default model), optionally a git workspace, and a session on it.
func createProviderAndSession(t *testing.T, env *chatTestEnv, baseURL, name, slug, model string, vision bool, kind string) (sessionID, workspaceID string) {
	t.Helper()
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/providers", jsonBody(map[string]any{
		"name": name, "slug": slug, "base_url": baseURL, "api_key": "k", "default_model": model, "supports_vision": vision,
	})))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create provider = %d (%s)", rec.Code, rec.Body.String())
	}
	var prov services.ProviderDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &prov)
	body := map[string]any{"kind": kind, "provider_id": prov.ID}
	if kind == "code" {
		dir := filepath.Join(t.TempDir(), "app")
		_ = os.MkdirAll(dir, 0o755)
		rec = httptest.NewRecorder()
		env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/workspaces", jsonBody(map[string]any{"local_path": dir})))
		if rec.Code != http.StatusCreated {
			t.Fatalf("create workspace = %d (%s)", rec.Code, rec.Body.String())
		}
		var ws services.WorkspaceDTO
		_ = json.Unmarshal(rec.Body.Bytes(), &ws)
		workspaceID = ws.ID
		body["workspace_id"] = workspaceID
	}
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/sessions", jsonBody(body)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create session = %d (%s)", rec.Code, rec.Body.String())
	}
	var sess services.SessionDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &sess)
	return sess.ID, workspaceID
}

func TestChatAttachmentsVisionModel(t *testing.T) {
	scripts := [][]string{
		{
			`{"choices":[{"delta":{"content":"I see the notes and the image."}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":40,"completion_tokens":8}}`,
		},
		{
			`{"choices":[{"delta":{"content":"Follow up answer."}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":60,"completion_tokens":4}}`,
		},
	}
	llm := newFakeLLM(t, scripts...)
	env := newChatTestEnv(t)
	sessionID, _ := createProviderAndSession(t, env, llm.baseURL(), "Vision LLM", "vision-llm", "vision-model", true, "chat")
	ctx := context.Background()

	notes, err := env.attachments.Upload(ctx, sessionID, "notes.md", "text/markdown", []byte("# Notes\nHello attachment"))
	if err != nil {
		t.Fatalf("upload notes: %v", err)
	}
	shot, err := env.attachments.Upload(ctx, sessionID, "shot.png", "image/png", makePNG(t, 800, 600))
	if err != nil {
		t.Fatalf("upload image: %v", err)
	}

	body := chatBodyWithParts(sessionID, []map[string]any{
		{"type": "text", "text": "Review the attachments"},
		attachmentPart(notes.ID, "text", "text/markdown", "notes.md"),
		attachmentPart(shot.ID, "image", "image/png", "shot.png"),
	})
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", body))
	if rec.Code != http.StatusOK {
		t.Fatalf("chat = %d (%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "I see the notes and the image.") {
		t.Fatalf("stream missing final reply:\n%s", rec.Body.String())
	}

	// The model request carries the text attachment inline and the normalized
	// image as an image part.
	llm.mu.Lock()
	firstReq := llm.requests[0]
	llm.mu.Unlock()
	if len(firstReq.Messages) < 2 {
		t.Fatalf("first request messages = %+v", firstReq.Messages)
	}
	user := firstReq.Messages[len(firstReq.Messages)-1]
	if user.Role != "user" {
		t.Fatalf("last message role = %q", user.Role)
	}
	for _, want := range []string{
		"Review the attachments",
		"--- Attachment: notes.md (text/markdown) ---",
		"# Notes\nHello attachment",
		"--- End attachment: notes.md ---",
	} {
		if !strings.Contains(user.Content, want) {
			t.Errorf("model user content missing %q:\n%s", want, user.Content)
		}
	}
	if len(user.Images) != 1 || user.Images[0].MediaType != "image/png" {
		t.Fatalf("model images = %+v", user.Images)
	}
	if !bytes.HasPrefix(user.Images[0].Data, []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}) {
		t.Fatal("image part is not a PNG")
	}
	if len(user.Images[0].Data) == 0 || len(user.Images[0].Data) >= 800*600 {
		t.Fatalf("image part should be the normalized PNG, got %d bytes", len(user.Images[0].Data))
	}

	// The stored user message keeps the plain text and the attachment refs.
	msgs, _, err := env.q.ListMessages(ctx, sessionID, db.ListParams{Limit: 50})
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	if msgs[0].Role != "user" || msgs[0].Content != "Review the attachments" {
		t.Fatalf("stored user message = %+v", msgs[0])
	}
	if msgs[0].PartsJSON == nil || !strings.Contains(*msgs[0].PartsJSON, notes.ID) || !strings.Contains(*msgs[0].PartsJSON, shot.ID) {
		t.Fatalf("stored parts_json lost attachment refs: %v", msgs[0].PartsJSON)
	}

	// Turn 2: history is rebuilt from the DB and re-resolves the attachments.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", chatBody(sessionID, "", "And what about the image?")))
	if rec.Code != http.StatusOK {
		t.Fatalf("chat turn 2 = %d (%s)", rec.Code, rec.Body.String())
	}
	llm.mu.Lock()
	secondReq := llm.requests[1]
	llm.mu.Unlock()
	foundHistory := false
	for i, m := range secondReq.Messages {
		if m.Role == "user" && i < len(secondReq.Messages)-1 && strings.Contains(m.Content, "Hello attachment") {
			foundHistory = true
			if len(m.Images) != 1 || m.Images[0].MediaType != "image/png" {
				t.Fatalf("history image not re-attached: %+v", m.Images)
			}
			if !strings.Contains(m.Content, "--- End attachment: notes.md ---") {
				t.Fatalf("history text attachment missing: %s", m.Content)
			}
		}
	}
	if !foundHistory {
		t.Fatalf("turn 2 history did not re-enrich the attachment message: %+v", secondReq.Messages)
	}
	// The newest user message is the plain follow-up (no attachments).
	last := secondReq.Messages[len(secondReq.Messages)-1]
	if last.Content != "And what about the image?" || len(last.Images) != 0 {
		t.Fatalf("turn 2 last user message = %+v", last)
	}
}

func TestChatAttachmentsTextOnlyModelRejectsImages(t *testing.T) {
	llm := newFakeLLM(t, [][]string{
		{
			`{"choices":[{"delta":{"content":"Read the notes."}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":30,"completion_tokens":4}}`,
		},
	}...)
	env := newChatTestEnv(t)
	sessionID, _ := env.setupSession(t, llm.baseURL(), "code")
	ctx := context.Background()
	notes, err := env.attachments.Upload(ctx, sessionID, "notes.md", "text/markdown", []byte("# Notes\nPlain text"))
	if err != nil {
		t.Fatalf("upload notes: %v", err)
	}
	shot, err := env.attachments.Upload(ctx, sessionID, "shot.png", "image/png", makePNG(t, 200, 100))
	if err != nil {
		t.Fatalf("upload image: %v", err)
	}

	// Image + text-only model → 422 with a clear explanation, before any model
	// call or run row.
	body := chatBodyWithParts(sessionID, []map[string]any{
		{"type": "text", "text": "Look at this"},
		attachmentPart(notes.ID, "text", "text/markdown", "notes.md"),
		attachmentPart(shot.ID, "image", "image/png", "shot.png"),
	})
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", body))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), CodeUnprocessable) {
		t.Fatalf("image on text-only model = %d (%s), want 422", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "does not support image attachments") {
		t.Fatalf("vision gate message = %s", rec.Body.String())
	}
	llm.mu.Lock()
	modelCalls := len(llm.requests)
	llm.mu.Unlock()
	if modelCalls != 0 {
		t.Fatalf("model called %d times for a vision-gated request", modelCalls)
	}
	if runs, _, _ := env.q.ListRuns(ctx, sessionID, db.ListParams{}); len(runs) != 0 {
		t.Fatalf("vision-gated request created runs: %+v", runs)
	}

	// Text-only attachments still work and are inlined.
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", chatBodyWithParts(sessionID, []map[string]any{
		{"type": "text", "text": "Read the notes"},
		attachmentPart(notes.ID, "text", "text/markdown", "notes.md"),
	})))
	if rec.Code != http.StatusOK {
		t.Fatalf("text attachment = %d (%s)", rec.Code, rec.Body.String())
	}
	llm.mu.Lock()
	req := llm.requests[0]
	llm.mu.Unlock()
	user := req.Messages[len(req.Messages)-1]
	if !strings.Contains(user.Content, "Plain text") || !strings.Contains(user.Content, "--- Attachment: notes.md") || len(user.Images) != 0 {
		t.Fatalf("text-only model message = %+v", user)
	}
}

func TestChatAttachmentsValidation(t *testing.T) {
	llm := newFakeLLM(t, [][]string{
		{
			`{"choices":[{"delta":{"content":"OK."}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":2}}`,
		},
	}...)
	env := newChatTestEnv(t)
	sessionID, _ := env.setupSession(t, llm.baseURL(), "chat")
	ctx := context.Background()

	// A second session for the cross-session reference check.
	prov := "prov_climin"
	other, err := services.NewSessionService(env.q).Create(ctx, services.CreateSessionInput{Kind: "chat", ProviderID: &prov})
	if err != nil {
		t.Fatalf("other session: %v", err)
	}
	otherAtt, err := env.attachments.Upload(ctx, other.ID, "other.txt", "text/plain", []byte("secret"))
	if err != nil {
		t.Fatalf("upload other: %v", err)
	}
	notes, err := env.attachments.Upload(ctx, sessionID, "notes.md", "text/markdown", []byte("# Notes"))
	if err != nil {
		t.Fatalf("upload notes: %v", err)
	}

	post := func(t *testing.T, body string) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", body))
		return rec
	}

	// Unknown attachment → 404.
	rec := post(t, chatBodyWithParts(sessionID, []map[string]any{
		{"type": "text", "text": "hi"}, attachmentPart("att_nope", "text", "text/plain", "x.txt"),
	}))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), CodeNotFound) {
		t.Fatalf("unknown attachment = %d (%s), want 404", rec.Code, rec.Body.String())
	}
	// Attachment from another session → 404 (indistinguishable from missing).
	rec = post(t, chatBodyWithParts(sessionID, []map[string]any{
		{"type": "text", "text": "hi"}, attachmentPart(otherAtt.ID, "text", "text/plain", "other.txt"),
	}))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("cross-session attachment = %d (%s), want 404", rec.Code, rec.Body.String())
	}
	// Malformed data-attachment part → 400.
	rec = post(t, chatBodyWithParts(sessionID, []map[string]any{
		{"type": "text", "text": "hi"}, map[string]any{"type": "data-attachment", "data": map[string]any{"name": "x"}},
	}))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), CodeValidationError) {
		t.Fatalf("malformed attachment part = %d (%s), want 400", rec.Code, rec.Body.String())
	}
	// Empty message (no text, no attachment) → 400.
	rec = post(t, chatBodyWithParts(sessionID, []map[string]any{{"type": "text", "text": "   "}}))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), CodeValidationError) {
		t.Fatalf("empty message = %d (%s), want 400", rec.Code, rec.Body.String())
	}
	// Not-ready attachment → 422.
	if err := env.q.CreateAttachment(ctx, &db.AttachmentRecord{
		ID: "att_processing", SessionID: sessionID, OriginalName: "p.txt", MediaType: "text/plain",
		SizeBytes: 3, Kind: "text", StorageKey: sessionID + "/att_processing", Status: "processing",
	}); err != nil {
		t.Fatalf("seed processing row: %v", err)
	}
	rec = post(t, chatBodyWithParts(sessionID, []map[string]any{
		{"type": "text", "text": "hi"}, attachmentPart("att_processing", "text", "text/plain", "p.txt"),
	}))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "not ready") {
		t.Fatalf("processing attachment = %d (%s), want 422", rec.Code, rec.Body.String())
	}

	// 11 attachments in one message → 409.
	eleven := []map[string]any{{"type": "text", "text": "many"}}
	for i := 0; i < 11; i++ {
		att, uerr := env.attachments.Upload(ctx, sessionID, "f"+string(rune('a'+i))+".txt", "text/plain", []byte("x"))
		if uerr != nil {
			t.Fatalf("upload %d: %v", i, uerr)
		}
		eleven = append(eleven, attachmentPart(att.ID, "text", "text/plain", att.OriginalName))
	}
	rec = post(t, chatBodyWithParts(sessionID, eleven))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), CodeConflict) {
		t.Fatalf("11 attachments = %d (%s), want 409", rec.Code, rec.Body.String())
	}

	// More than 3 images → 422.
	four := []map[string]any{{"type": "text", "text": "pics"}}
	for i := 0; i < 4; i++ {
		img, uerr := env.attachments.Upload(ctx, sessionID, "p"+string(rune('a'+i))+".png", "image/png", makePNG(t, 20, 20))
		if uerr != nil {
			t.Fatalf("upload image %d: %v", i, uerr)
		}
		four = append(four, attachmentPart(img.ID, "image", "image/png", img.OriginalName))
	}
	rec = post(t, chatBodyWithParts(sessionID, four))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "up to 3 images") {
		t.Fatalf("4 images = %d (%s), want 422", rec.Code, rec.Body.String())
	}

	// More than 25 MB per message → 409 (checked before reading the files).
	big := []map[string]any{{"type": "text", "text": "big"}}
	for i := 0; i < 6; i++ {
		id := "att_big_" + string(rune('a'+i))
		if err := env.q.CreateAttachment(ctx, &db.AttachmentRecord{
			ID: id, SessionID: sessionID, OriginalName: id + ".txt", MediaType: "text/plain",
			SizeBytes: 5 * 1024 * 1024, Kind: "text", StorageKey: sessionID + "/" + id, Status: "ready",
		}); err != nil {
			t.Fatalf("seed big row: %v", err)
		}
		big = append(big, attachmentPart(id, "text", "text/plain", id+".txt"))
	}
	rec = post(t, chatBodyWithParts(sessionID, big))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "25 MB") {
		t.Fatalf("25 MB limit = %d (%s), want 409", rec.Code, rec.Body.String())
	}

	// Attachment-only message (no text) is allowed.
	rec = post(t, chatBodyWithParts(sessionID, []map[string]any{
		attachmentPart(notes.ID, "text", "text/markdown", "notes.md"),
	}))
	if rec.Code != http.StatusOK {
		t.Fatalf("attachment-only message = %d (%s)", rec.Code, rec.Body.String())
	}
	llm.mu.Lock()
	last := llm.requests[len(llm.requests)-1]
	llm.mu.Unlock()
	user := last.Messages[len(last.Messages)-1]
	if !strings.HasPrefix(user.Content, "--- Attachment: notes.md (text/markdown) ---") {
		t.Fatalf("attachment-only prompt = %q", user.Content)
	}
}

func TestChatAttachmentsNeverInDiffOrPR(t *testing.T) {
	dir := initGitWorkspace(t)
	llm := newFakeLLM(t, [][]string{
		{
			`{"choices":[{"delta":{"content":"Noted."}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":2}}`,
		},
	}...)
	env := newChatTestEnv(t)
	sessionID, workspaceID := setupGitSession(t, env, llm.baseURL(), dir)
	ctx := context.Background()

	att, err := env.attachments.Upload(ctx, sessionID, "notes.md", "text/markdown", []byte("# Notes\nKeep me out of git"))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	_ = att
	// The attachment lives under the data dir, never inside the workspace.
	attDir := filepath.Join(env.dataDir, "attachments", sessionID, att.ID)
	if _, err := os.Stat(filepath.Join(attDir, "file")); err != nil {
		t.Fatalf("attachment file missing from data dir: %v", err)
	}
	if strings.HasPrefix(attDir, dir) {
		t.Fatalf("attachment stored inside the workspace: %s", attDir)
	}
	// The workspace git state is untouched: no new files, clean diff.
	if status := runGitHTTP(t, dir, "status", "--porcelain"); status != "" {
		t.Fatalf("git status after attachment upload = %q, want clean", status)
	}
	diff, err := env.snapshots.Diff(ctx, workspaceID, services.DiffOptions{})
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if !diff.Clean || len(diff.Files) != 0 || len(diff.CollapsedFiles) != 0 {
		t.Fatalf("attachment leaked into the workspace diff: %+v", diff)
	}
	// A chat turn using the attachment does not touch the workspace either.
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, authedRequest(http.MethodPost, "/api/v1/chat", chatBodyWithParts(sessionID, []map[string]any{
		{"type": "text", "text": "Read the notes"},
		attachmentPart(att.ID, "text", "text/markdown", "notes.md"),
	})))
	if rec.Code != http.StatusOK {
		t.Fatalf("chat = %d (%s)", rec.Code, rec.Body.String())
	}
	if status := runGitHTTP(t, dir, "status", "--porcelain"); status != "" {
		t.Fatalf("git status after attachment turn = %q, want clean", status)
	}
	diff, err = env.snapshots.Diff(ctx, workspaceID, services.DiffOptions{})
	if err != nil || !diff.Clean {
		t.Fatalf("diff after attachment turn = %+v (err=%v)", diff, err)
	}
}
