package services

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

type sessionTestEnv struct {
	sessions *SessionService
	ws       *WorkspaceService
	env      *providerTestEnv
	wsID     string
}

func newSessionTestEnv(t *testing.T) *sessionTestEnv {
	t.Helper()
	env := newProviderTestEnv(t, nil)
	wsSvc := NewWorkspaceService(env.q, env.secrets)
	dir := filepath.Join(t.TempDir(), "app")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	ws, err := wsSvc.Create(context.Background(), CreateWorkspaceInput{LocalPath: dir})
	if err != nil {
		t.Fatalf("workspace create: %v", err)
	}
	return &sessionTestEnv{sessions: NewSessionService(env.q), ws: wsSvc, env: env, wsID: ws.ID}
}

func strp(s string) *string { return &s }

func TestCreateCodeAndChatSessions(t *testing.T) {
	te := newSessionTestEnv(t)
	ctx := context.Background()

	// Code session with workspace + provider.
	code, err := te.sessions.Create(ctx, CreateSessionInput{
		WorkspaceID: &te.wsID,
		Kind:        "code",
		ProviderID:  strp("prov_climin"),
		Title:       strp("Fix retry logic"),
	})
	if err != nil {
		t.Fatalf("create code: %v", err)
	}
	if code.Kind != "code" || code.WorkspaceID == nil || *code.WorkspaceID != te.wsID {
		t.Fatalf("code session = %+v", code)
	}
	if code.ProviderID == nil || *code.ProviderID != "prov_climin" {
		t.Fatalf("provider_id = %v", code.ProviderID)
	}
	if code.ModelID != "climin/code-fast" {
		t.Fatalf("model_id = %q, want provider default climin/code-fast", code.ModelID)
	}
	if code.Mode != "build" || code.ReasoningEffort != "default" || code.PermissionMode != "folder_jail" {
		t.Fatalf("defaults wrong: %+v", code)
	}
	if code.Title != "Fix retry logic" || code.TotalTokens != 0 || code.TotalCostUSD != 0 {
		t.Fatalf("code session fields: %+v", code)
	}

	// Chat session with workspace_id: null.
	chat, err := te.sessions.Create(ctx, CreateSessionInput{
		WorkspaceID: nil,
		Kind:        "chat",
	})
	if err != nil {
		t.Fatalf("create chat: %v", err)
	}
	if chat.Kind != "chat" || chat.WorkspaceID != nil {
		t.Fatalf("chat session = %+v", chat)
	}
	if chat.Mode != "chat" || chat.Title != "New chat" {
		t.Fatalf("chat defaults wrong: %+v", chat)
	}
	// Omitted provider/model resolves to the seeded default provider.
	if chat.ProviderID == nil || *chat.ProviderID != "prov_climin" || chat.ModelID != "climin/code-fast" {
		t.Fatalf("chat provider/model = %v / %q", chat.ProviderID, chat.ModelID)
	}
	if chat.PermissionMode != "folder_jail" {
		t.Fatalf("chat permission = %q", chat.PermissionMode)
	}
}

func TestCreateSessionValidation(t *testing.T) {
	te := newSessionTestEnv(t)
	ctx := context.Background()

	bad := []CreateSessionInput{
		{Kind: "code"},                                             // missing workspace
		{Kind: "chat", WorkspaceID: &te.wsID},                      // chat with workspace
		{Kind: "force", WorkspaceID: &te.wsID},                     // force via public route
		{Kind: "weird", WorkspaceID: &te.wsID},                     // unknown kind
		{Kind: "chat", Mode: strp("build")},                        // chat must be mode chat
		{Kind: "code", WorkspaceID: &te.wsID, Mode: strp("chat")},  // code cannot be chat mode
		{Kind: "code", WorkspaceID: &te.wsID, Mode: strp("force")}, // code cannot be force mode
		{Kind: "code", WorkspaceID: &te.wsID, ReasoningEffort: strp("ultra")},
		{Kind: "code", WorkspaceID: &te.wsID, PermissionMode: strp("root")},
		{Kind: "code", WorkspaceID: &te.wsID, PermissionMode: strp("workspace_jail")},
	}
	for i, in := range bad {
		if _, err := te.sessions.Create(ctx, in); !errors.Is(err, ErrValidation) {
			t.Fatalf("case %d: err = %v, want ErrValidation", i, err)
		}
	}

	if _, err := te.sessions.Create(ctx, CreateSessionInput{Kind: "code", WorkspaceID: strp("ws_nope")}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown workspace err = %v, want ErrNotFound", err)
	}
	if _, err := te.sessions.Create(ctx, CreateSessionInput{Kind: "code", WorkspaceID: &te.wsID, ProviderID: strp("prov_nope")}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown provider err = %v, want ErrNotFound", err)
	}
}

func TestListSessionsSortedAndFiltered(t *testing.T) {
	te := newSessionTestEnv(t)
	ctx := context.Background()

	s1, _ := te.sessions.Create(ctx, CreateSessionInput{Kind: "code", WorkspaceID: &te.wsID, Title: strp("first")})
	s2, _ := te.sessions.Create(ctx, CreateSessionInput{Kind: "code", WorkspaceID: &te.wsID, Title: strp("second retry")})
	chat, _ := te.sessions.Create(ctx, CreateSessionInput{Kind: "chat", Title: strp("draft notes")})

	// Move s1's last_activity_at into the future so it sorts first.
	row, _ := te.env.q.GetSession(ctx, s1.ID)
	row.LastActivityAt = "2099-01-01T00:00:00.000Z"
	if err := te.env.q.UpdateSession(ctx, row); err != nil {
		t.Fatalf("update activity: %v", err)
	}

	all, next, err := te.sessions.List(ctx, db.ListParams{}, SessionFilter{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if next != nil || len(all) != 3 {
		t.Fatalf("list = %d items next=%v", len(all), next)
	}
	if all[0].ID != s1.ID {
		t.Fatalf("first session = %s, want %s (most recent activity)", all[0].ID, s1.ID)
	}
	if all[0].LastActivityAt != "2099-01-01T00:00:00.000Z" {
		t.Fatalf("last_activity_at = %q", all[0].LastActivityAt)
	}

	chats, _, _ := te.sessions.List(ctx, db.ListParams{}, SessionFilter{Kind: "chat"})
	if len(chats) != 1 || chats[0].ID != chat.ID {
		t.Fatalf("chat filter = %+v", chats)
	}
	byWS, _, _ := te.sessions.List(ctx, db.ListParams{}, SessionFilter{WorkspaceID: te.wsID})
	if len(byWS) != 2 {
		t.Fatalf("workspace filter = %d, want 2", len(byWS))
	}
	search, _, _ := te.sessions.List(ctx, db.ListParams{}, SessionFilter{Search: "retry"})
	if len(search) != 1 || search[0].ID != s2.ID {
		t.Fatalf("search = %+v", search)
	}
	if _, _, err := te.sessions.List(ctx, db.ListParams{}, SessionFilter{Kind: "bogus"}); !errors.Is(err, ErrValidation) {
		t.Fatalf("bad kind filter err = %v", err)
	}
}

func TestUpdateSession(t *testing.T) {
	te := newSessionTestEnv(t)
	ctx := context.Background()

	code, _ := te.sessions.Create(ctx, CreateSessionInput{Kind: "code", WorkspaceID: &te.wsID})
	chat, _ := te.sessions.Create(ctx, CreateSessionInput{Kind: "chat"})

	// Title + mode + reasoning + permission.
	updated, err := te.sessions.Update(ctx, code.ID, UpdateSessionInput{
		Title:           strp("Retry helper"),
		Mode:            strp("plan"),
		ReasoningEffort: strp("high"),
		PermissionMode:  strp("read_only"),
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.Title != "Retry helper" || updated.Mode != "plan" || updated.ReasoningEffort != "high" || updated.PermissionMode != "read_only" {
		t.Fatalf("updated = %+v", updated)
	}

	// Changing provider without model_id resolves to the new provider default.
	updated, err = te.sessions.Update(ctx, code.ID, UpdateSessionInput{ProviderID: strp("prov_fireworks")})
	if err != nil {
		t.Fatalf("provider switch: %v", err)
	}
	if updated.ProviderID == nil || *updated.ProviderID != "prov_fireworks" || updated.ModelID != "auto" {
		t.Fatalf("provider switch result = %+v", updated)
	}
	// Explicit model_id wins over the provider default.
	updated, err = te.sessions.Update(ctx, code.ID, UpdateSessionInput{ProviderID: strp("prov_fireworks"), ModelID: strp("accounts/fireworks/models/custom")})
	if err != nil {
		t.Fatalf("provider + model: %v", err)
	}
	if updated.ModelID != "accounts/fireworks/models/custom" {
		t.Fatalf("model_id = %q", updated.ModelID)
	}

	// Chat session rejects non-chat modes; code rejects chat/force modes.
	if _, err := te.sessions.Update(ctx, chat.ID, UpdateSessionInput{Mode: strp("build")}); !errors.Is(err, ErrValidation) {
		t.Fatalf("chat mode build err = %v", err)
	}
	if _, err := te.sessions.Update(ctx, code.ID, UpdateSessionInput{Mode: strp("chat")}); !errors.Is(err, ErrValidation) {
		t.Fatalf("code mode chat err = %v", err)
	}
	if _, err := te.sessions.Update(ctx, code.ID, UpdateSessionInput{Title: strp("")}); !errors.Is(err, ErrValidation) {
		t.Fatalf("empty title err = %v", err)
	}
	if _, err := te.sessions.Update(ctx, "sess_nope", UpdateSessionInput{Title: strp("x")}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown session err = %v", err)
	}
}

func TestDeleteSessionAndMessages(t *testing.T) {
	te := newSessionTestEnv(t)
	ctx := context.Background()
	sess, _ := te.sessions.Create(ctx, CreateSessionInput{Kind: "chat"})

	for _, m := range []db.Message{
		{ID: "msg_1", SessionID: sess.ID, Role: "user", Content: "hi", CreatedAt: "2026-12-19T10:00:00.000Z"},
		{ID: "msg_2", SessionID: sess.ID, Role: "assistant", Content: "hello", CreatedAt: "2026-12-19T10:00:05.000Z"},
	} {
		msg := m
		if err := te.env.q.InsertMessage(ctx, &msg); err != nil {
			t.Fatalf("insert message: %v", err)
		}
	}
	msgs, next, err := te.sessions.Messages(ctx, sess.ID, db.ListParams{})
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}
	if next != nil || len(msgs) != 2 || msgs[0].Content != "hi" || msgs[1].Content != "hello" {
		t.Fatalf("messages = %+v", msgs)
	}
	if _, _, err := te.sessions.Messages(ctx, "sess_nope", db.ListParams{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("messages unknown session err = %v", err)
	}

	deletedAt, err := te.sessions.Delete(ctx, sess.ID)
	if err != nil || deletedAt == "" {
		t.Fatalf("Delete = %q, %v", deletedAt, err)
	}
	if _, err := te.sessions.Get(ctx, sess.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get deleted = %v, want ErrNotFound", err)
	}
}
