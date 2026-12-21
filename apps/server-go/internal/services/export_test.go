package services

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

func TestSessionExportMarkdown(t *testing.T) {
	ctx := context.Background()
	env := newProviderTestEnv(t, nil)
	dir := filepath.Join(t.TempDir(), "app")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	wsSvc := NewWorkspaceService(env.q, env.secrets)
	ws, err := wsSvc.Create(ctx, CreateWorkspaceInput{LocalPath: dir, Name: "demo-app"})
	if err != nil {
		t.Fatalf("workspace: %v", err)
	}
	sessSvc := NewSessionService(env.q)
	prov := "prov_climin"
	sess, err := sessSvc.Create(ctx, CreateSessionInput{WorkspaceID: &ws.ID, Kind: "code", ProviderID: &prov, Title: strp("Fix the retry helper")})
	if err != nil {
		t.Fatalf("session: %v", err)
	}

	partsJSON := func(v any) *string {
		b, _ := json.Marshal(v)
		s := string(b)
		return &s
	}
	insert := func(id, role, content string, parts *string) {
		t.Helper()
		if err := env.q.InsertMessage(ctx, &db.Message{
			ID: id, SessionID: sess.ID, Role: role, Content: content, PartsJSON: parts,
			CreatedAt: "2026-12-19T10:00:0" + id[len(id)-1:] + ".000Z",
		}); err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
	}
	insert("m1", "user", "Add a retry helper", partsJSON([]map[string]any{{"type": "text", "text": "Add a retry helper"}}))
	insert("m2", "assistant", "Done — added retry.", partsJSON([]map[string]any{
		{"type": "reasoning", "text": "Think about </details> escaping."},
		{"type": "tool-read_file", "toolCallId": "c1", "state": "output-available", "input": map[string]any{"path": "src/retry.ts"}},
		{"type": "tool-run_command", "toolCallId": "c2", "state": "blocked", "input": map[string]any{"command": "rm -rf /"}},
		{"type": "text", "text": "Done — added retry."},
	}))
	insert("m3", "assistant", "Plain legacy content without parts", nil)
	insert("m4", "system", "system rows are skipped", partsJSON([]map[string]any{{"type": "text", "text": "hidden"}}))

	exp, err := sessSvc.Export(ctx, sess.ID, "")
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if exp.ContentType != "text/markdown; charset=utf-8" || exp.Filename != "session-"+sess.ID+".md" {
		t.Fatalf("export meta = %q / %q", exp.ContentType, exp.Filename)
	}
	md := string(exp.Body)
	for _, want := range []string{
		"# Fix the retry helper",
		"Mode: Code Mode",
		"Provider / Model / Reasoning level: Climin AI Gateway / " + sess.ModelID + " / Default",
		"Workspace: demo-app",
		"Exported: ",
		"---",
		"## You\n\nAdd a retry helper",
		"## Mothership",
		"<details>\n<summary>Reasoning</summary>",
		"Think about &lt;/details&gt; escaping.",
		"Done — added retry.",
		"_Tool activity: read_file (src/retry.ts) — output-available; run_command (rm -rf /) — blocked_",
		"Plain legacy content without parts",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown export missing %q:\n%s", want, md)
		}
	}
	if strings.Contains(md, "system rows are skipped") || strings.Contains(md, "hidden") {
		t.Errorf("system rows must be skipped:\n%s", md)
	}
	if strings.HasSuffix(md, "\n\n") || !strings.HasSuffix(md, "\n") {
		t.Errorf("markdown must end with exactly one newline: %q", md[len(md)-4:])
	}
	// The escaped reasoning must not contain a raw closing tag inside details.
	if strings.Count(md, "</details>") != 1 {
		t.Errorf("reasoning </details> was not escaped:\n%s", md)
	}

	// The "markdown" alias is accepted.
	alias, err := sessSvc.Export(ctx, sess.ID, "markdown")
	if err != nil || alias.Filename != exp.Filename || !strings.HasPrefix(string(alias.Body), "# Fix the retry helper") {
		t.Fatalf("markdown alias export = %+v (err=%v)", alias, err)
	}
}

func TestSessionExportChatModeAndJSON(t *testing.T) {
	ctx := context.Background()
	env := newProviderTestEnv(t, nil)
	sessSvc := NewSessionService(env.q)
	prov := "prov_climin"
	sess, err := sessSvc.Create(ctx, CreateSessionInput{Kind: "chat", ProviderID: &prov})
	if err != nil {
		t.Fatalf("chat session: %v", err)
	}
	if err := env.q.InsertMessage(ctx, &db.Message{
		ID: "m1", SessionID: sess.ID, Role: "user", Content: "Hello there", CreatedAt: "2026-12-19T10:00:00.000Z",
	}); err != nil {
		t.Fatalf("insert: %v", err)
	}
	parts, _ := json.Marshal([]map[string]any{{"type": "text", "text": "Hi! How can I help?"}})
	ps := string(parts)
	if err := env.q.InsertMessage(ctx, &db.Message{
		ID: "m2", SessionID: sess.ID, Role: "assistant", Content: "Hi! How can I help?", PartsJSON: &ps,
		CreatedAt: "2026-12-19T10:00:01.000Z",
	}); err != nil {
		t.Fatalf("insert: %v", err)
	}

	md, err := sessSvc.Export(ctx, sess.ID, "md")
	if err != nil {
		t.Fatalf("Export md: %v", err)
	}
	text := string(md.Body)
	if !strings.Contains(text, "Mode: Chat Mode") || strings.Contains(text, "Workspace:") {
		t.Errorf("chat markdown mode/workspace wrong:\n%s", text)
	}
	if !strings.Contains(text, "# New chat") {
		t.Errorf("chat markdown should use the session title:\n%s", text)
	}
	// A blank title falls back to a mode-specific default.
	fallback := formatSessionMarkdown(&db.Session{ID: "s", Kind: "chat", ModelID: "m", ReasoningEffort: "max", Title: "   "}, nil, "", "", "2026-12-19T00:00:00.000Z")
	if !strings.Contains(fallback, "# Chat transcript") {
		t.Errorf("blank chat title should fall back to 'Chat transcript':\n%s", fallback)
	}
	codeFallback := formatSessionMarkdown(&db.Session{ID: "s", Kind: "code", ModelID: "m", ReasoningEffort: "max", Title: ""}, nil, "", "", "2026-12-19T00:00:00.000Z")
	if !strings.Contains(codeFallback, "# Session transcript") {
		t.Errorf("blank code title should fall back to 'Session transcript':\n%s", codeFallback)
	}
	if !strings.Contains(text, "## You\n\nHello there") || !strings.Contains(text, "Hi! How can I help?") {
		t.Errorf("chat markdown messages missing:\n%s", text)
	}

	exp, err := sessSvc.Export(ctx, sess.ID, "json")
	if err != nil {
		t.Fatalf("Export json: %v", err)
	}
	if exp.ContentType != "application/json; charset=utf-8" || exp.Filename != "session-"+sess.ID+".json" {
		t.Fatalf("json export meta = %q / %q", exp.ContentType, exp.Filename)
	}
	var doc struct {
		Format     string `json:"format"`
		ExportedAt string `json:"exported_at"`
		Session    struct {
			ID   string `json:"id"`
			Kind string `json:"kind"`
		} `json:"session"`
		Messages []struct {
			ID      string          `json:"id"`
			Role    string          `json:"role"`
			Content string          `json:"content"`
			Parts   json.RawMessage `json:"parts"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(exp.Body, &doc); err != nil {
		t.Fatalf("json export invalid: %v\n%s", err, exp.Body)
	}
	if doc.Format != "mothership-vibe.transcript.v1" || doc.ExportedAt == "" || doc.Session.ID != sess.ID || doc.Session.Kind != "chat" {
		t.Fatalf("json doc header = %+v", doc)
	}
	if len(doc.Messages) != 2 || doc.Messages[0].Role != "user" || doc.Messages[1].Role != "assistant" {
		t.Fatalf("json messages = %+v", doc.Messages)
	}
	if string(doc.Messages[0].Parts) != "null" {
		t.Errorf("message without parts_json should export parts: null, got %s", doc.Messages[0].Parts)
	}
	if !strings.Contains(string(doc.Messages[1].Parts), "Hi! How can I help?") {
		t.Errorf("message parts missing from JSON export: %s", doc.Messages[1].Parts)
	}
}

func TestSessionExportErrors(t *testing.T) {
	ctx := context.Background()
	env := newProviderTestEnv(t, nil)
	sessSvc := NewSessionService(env.q)
	prov := "prov_climin"
	sess, err := sessSvc.Create(ctx, CreateSessionInput{Kind: "chat", ProviderID: &prov})
	if err != nil {
		t.Fatalf("session: %v", err)
	}
	if _, err := sessSvc.Export(ctx, sess.ID, "pdf"); !errors.Is(err, ErrValidation) {
		t.Fatalf("bad format err = %v, want validation", err)
	}
	if _, err := sessSvc.Export(ctx, "sess_nope", "md"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown session err = %v, want not found", err)
	}
}
