package services

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

func roleAssignment(providerID, modelID string) *agent.ModelRoleAssignment {
	return &agent.ModelRoleAssignment{ProviderID: providerID, ModelID: modelID}
}

func requireUnprocessable(t *testing.T, err error, label string) {
	t.Helper()
	var se *ServiceError
	if !errors.As(err, &se) || !errors.Is(se.Kind, ErrUnprocessable) {
		t.Fatalf("%s: err = %v, want ErrUnprocessable", label, err)
	}
}

func TestSessionModelRolesRoundTripForkSyncAndClear(t *testing.T) {
	te := newSessionTestEnv(t)
	ctx := context.Background()

	roles := &agent.ModelRoles{
		Orchestrator: roleAssignment("prov_climin", "climin/code-fast"),
		Executor:     roleAssignment("prov_climin", "climin/code-fast"),
		Verifier:     roleAssignment("prov_fireworks", "auto"),
		Judge:        roleAssignment("prov_climin", "climin/code-fast"),
		Memory:       roleAssignment("prov_fireworks", "auto"),
		Fallback:     roleAssignment("prov_climin", "climin/code-fast"),
	}
	created, err := te.sessions.Create(ctx, CreateSessionInput{
		WorkspaceID: &te.wsID,
		Kind:        "code",
		ProviderID:  strp("prov_climin"),
		ModelID:     strp("climin/code-fast"),
		ModelRoles:  agent.NewModelRolesOption(roles),
	})
	if err != nil {
		t.Fatalf("create with model_roles: %v", err)
	}
	if strings.Join(created.AllowedRoles, ",") != strings.Join(agent.ModelRoleSlots, ",") {
		t.Fatalf("allowed_roles = %v", created.AllowedRoles)
	}
	if created.ModelRoles == nil {
		t.Fatal("model_roles missing on create response")
	}
	for _, role := range agent.ModelRoleSlots {
		want := roles.Assignment(role)
		got := created.ModelRoles.Assignment(role)
		if want == nil || got == nil || *got != *want {
			t.Fatalf("role %s = %+v, want %+v", role, got, want)
		}
	}
	// Only provider/model IDs are stored in SQLite; no credentials or labels.
	row, err := te.env.q.GetSession(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if row.ModelRolesJSON == nil || !strings.Contains(*row.ModelRolesJSON, "prov_climin") ||
		!strings.Contains(*row.ModelRolesJSON, "prov_fireworks") || strings.Contains(*row.ModelRolesJSON, "api_key") ||
		strings.Contains(*row.ModelRolesJSON, "key") {
		t.Fatalf("stored model_roles_json = %v", row.ModelRolesJSON)
	}

	got, err := te.sessions.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.ModelRoles == nil || got.ModelRoles.Fallback == nil ||
		got.ModelRoles.Fallback.ProviderID != "prov_climin" || got.ModelRoles.Fallback.ModelID != "climin/code-fast" {
		t.Fatalf("round-trip model_roles = %+v", got.ModelRoles)
	}

	// Fork copies Code role settings and keeps the executor aligned.
	if err := te.env.q.InsertMessage(ctx, &db.Message{
		ID: "msg_fork_roles", SessionID: created.ID, Role: "user", Content: "hello", CreatedAt: "2026-12-23T10:00:00.000Z",
	}); err != nil {
		t.Fatalf("InsertMessage: %v", err)
	}
	forked, err := te.sessions.Fork(ctx, created.ID, ForkSessionInput{MessageIndex: intPtr(0)})
	if err != nil {
		t.Fatalf("Fork: %v", err)
	}
	if forked.ModelRoles == nil || forked.ModelRoles.Orchestrator == nil ||
		*forked.ModelRoles.Orchestrator != *roles.Orchestrator ||
		forked.ModelRoles.Verifier == nil || *forked.ModelRoles.Verifier != *roles.Verifier {
		t.Fatalf("fork model_roles = %+v, want copied %+v", forked.ModelRoles, roles)
	}
	if strings.Join(forked.AllowedRoles, ",") != strings.Join(agent.ModelRoleSlots, ",") {
		t.Fatalf("fork allowed_roles = %v", forked.AllowedRoles)
	}

	// Changing the session model keeps an explicit executor slot synchronized.
	updated, err := te.sessions.Update(ctx, created.ID, UpdateSessionInput{
		ProviderID: strp("prov_fireworks"),
		ModelID:    strp("accounts/fireworks/models/custom"),
	})
	if err != nil {
		t.Fatalf("Update model: %v", err)
	}
	if updated.ProviderID == nil || *updated.ProviderID != "prov_fireworks" ||
		updated.ModelID != "accounts/fireworks/models/custom" {
		t.Fatalf("updated executor = %v / %q", updated.ProviderID, updated.ModelID)
	}
	if updated.ModelRoles == nil || updated.ModelRoles.Executor == nil ||
		*updated.ModelRoles.Executor != (agent.ModelRoleAssignment{ProviderID: "prov_fireworks", ModelID: "accounts/fireworks/models/custom"}) {
		t.Fatalf("executor slot not synced: %+v", updated.ModelRoles)
	}

	// PATCH model_roles round-trip: planning-only assignment replaces the map.
	planning := &agent.ModelRoles{Orchestrator: roleAssignment("prov_climin", "climin/code-fast")}
	updated, err = te.sessions.Update(ctx, created.ID, UpdateSessionInput{ModelRoles: agent.NewModelRolesOption(planning)})
	if err != nil {
		t.Fatalf("Update roles: %v", err)
	}
	if updated.ModelRoles == nil || updated.ModelRoles.Orchestrator == nil ||
		updated.ModelRoles.Verifier != nil || updated.ModelRoles.Judge != nil || updated.ModelRoles.Fallback != nil {
		t.Fatalf("patched model_roles = %+v", updated.ModelRoles)
	}

	// Explicit null/empty disables roles for the session.
	cleared, err := te.sessions.Update(ctx, created.ID, UpdateSessionInput{ModelRoles: agent.NewModelRolesOption(nil)})
	if err != nil {
		t.Fatalf("clear roles: %v", err)
	}
	if cleared.ModelRoles != nil {
		t.Fatalf("cleared model_roles = %+v, want nil", cleared.ModelRoles)
	}
	row, _ = te.env.q.GetSession(ctx, created.ID)
	if row.ModelRolesJSON != nil {
		t.Fatalf("stored model_roles_json after clear = %v, want nil", row.ModelRolesJSON)
	}
}

func TestSessionModelRolesExecutorAssignmentBecomesSessionModel(t *testing.T) {
	te := newSessionTestEnv(t)
	ctx := context.Background()

	roles := &agent.ModelRoles{
		Executor: roleAssignment("prov_fireworks", "custom-executor-model"),
	}
	created, err := te.sessions.Create(ctx, CreateSessionInput{
		WorkspaceID: &te.wsID,
		Kind:        "code",
		ProviderID:  strp("prov_climin"),
		ModelID:     strp("climin/code-fast"),
		ModelRoles:  agent.NewModelRolesOption(roles),
	})
	requireUnprocessable(t, err, "conflicting executor assignment")
	if created != nil {
		t.Fatalf("conflicting create returned %+v", created)
	}

	// With no explicit top-level provider/model, the executor assignment sets
	// the session model.
	adopted, err := te.sessions.Create(ctx, CreateSessionInput{
		WorkspaceID: &te.wsID,
		Kind:        "code",
		ModelRoles:  agent.NewModelRolesOption(roles),
	})
	if err != nil {
		t.Fatalf("create with executor assignment: %v", err)
	}
	if adopted.ProviderID == nil || *adopted.ProviderID != "prov_fireworks" || adopted.ModelID != "custom-executor-model" {
		t.Fatalf("adopted executor = %v / %q", adopted.ProviderID, adopted.ModelID)
	}
	if adopted.ModelRoles == nil || adopted.ModelRoles.Executor == nil ||
		*adopted.ModelRoles.Executor != (agent.ModelRoleAssignment{ProviderID: "prov_fireworks", ModelID: "custom-executor-model"}) {
		t.Fatalf("adopted model_roles = %+v", adopted.ModelRoles)
	}

	// PATCH executor assignment updates session provider/model; conflicting
	// top-level fields are rejected.
	updated, err := te.sessions.Update(ctx, adopted.ID, UpdateSessionInput{
		ModelRoles: agent.NewModelRolesOption(&agent.ModelRoles{
			Orchestrator: roleAssignment("prov_climin", "climin/code-fast"),
			Executor:     roleAssignment("prov_climin", "climin/code-fast"),
		}),
	})
	if err != nil {
		t.Fatalf("update executor role: %v", err)
	}
	if updated.ProviderID == nil || *updated.ProviderID != "prov_climin" || updated.ModelID != "climin/code-fast" {
		t.Fatalf("updated session model = %v / %q", updated.ProviderID, updated.ModelID)
	}
	_, err = te.sessions.Update(ctx, adopted.ID, UpdateSessionInput{
		ProviderID: strp("prov_fireworks"),
		ModelRoles: agent.NewModelRolesOption(&agent.ModelRoles{
			Executor: roleAssignment("prov_climin", "climin/code-fast"),
		}),
	})
	requireUnprocessable(t, err, "conflicting patch executor")
}

func TestSessionModelRolesValidationAndProfileEligibility(t *testing.T) {
	te := newSessionTestEnv(t)
	ctx := context.Background()

	// Chat and Vibe reject any non-empty override with 422.
	chat, err := te.sessions.Create(ctx, CreateSessionInput{Kind: "chat"})
	if err != nil {
		t.Fatalf("create chat: %v", err)
	}
	if chat.AllowedRoles == nil || len(chat.AllowedRoles) != 0 {
		t.Fatalf("chat allowed_roles = %v, want []", chat.AllowedRoles)
	}
	vibe, err := te.sessions.Create(ctx, CreateSessionInput{WorkspaceID: &te.wsID, Kind: "vibe"})
	if err != nil {
		t.Fatalf("create vibe: %v", err)
	}
	if len(vibe.AllowedRoles) != 0 || vibe.ModelRoles != nil {
		t.Fatalf("vibe roles = %v / %+v", vibe.AllowedRoles, vibe.ModelRoles)
	}
	_, err = te.sessions.Create(ctx, CreateSessionInput{
		Kind: "chat", ModelRoles: agent.NewModelRolesOption(&agent.ModelRoles{
			Fallback: roleAssignment("prov_climin", "climin/code-fast"),
		}),
	})
	requireUnprocessable(t, err, "chat create roles")
	_, err = te.sessions.Create(ctx, CreateSessionInput{
		WorkspaceID: &te.wsID, Kind: "vibe",
		ModelRoles: agent.NewModelRolesOption(&agent.ModelRoles{
			Orchestrator: roleAssignment("prov_climin", "climin/code-fast"),
		}),
	})
	requireUnprocessable(t, err, "vibe create roles")
	_, err = te.sessions.Update(ctx, chat.ID, UpdateSessionInput{
		ModelRoles: agent.NewModelRolesOption(&agent.ModelRoles{
			Fallback: roleAssignment("prov_climin", "climin/code-fast"),
		}),
	})
	requireUnprocessable(t, err, "chat patch roles")

	bad := []struct {
		name  string
		roles *agent.ModelRoles
	}{
		{"orchestrator missing model_id", &agent.ModelRoles{Orchestrator: &agent.ModelRoleAssignment{ProviderID: "prov_climin"}}},
		{"assignment missing provider_id", &agent.ModelRoles{Memory: &agent.ModelRoleAssignment{ModelID: "m"}}},
		{"verifier without judge", &agent.ModelRoles{
			Orchestrator: roleAssignment("prov_climin", "m"), Verifier: roleAssignment("prov_climin", "m"),
		}},
		{"judge without verifier", &agent.ModelRoles{
			Orchestrator: roleAssignment("prov_climin", "m"), Judge: roleAssignment("prov_climin", "m"),
		}},
		{"verified without orchestrator", &agent.ModelRoles{
			Verifier: roleAssignment("prov_climin", "m"), Judge: roleAssignment("prov_climin", "m"),
		}},
		{"unknown provider", &agent.ModelRoles{Orchestrator: roleAssignment("prov_missing", "m")}},
	}
	for _, tc := range bad {
		_, err := te.sessions.Create(ctx, CreateSessionInput{
			WorkspaceID: &te.wsID, Kind: "code", ModelRoles: agent.NewModelRolesOption(tc.roles),
		})
		requireUnprocessable(t, err, "create "+tc.name)
	}

	// Unknown role keys are rejected strictly (rather than ignored).
	var rawIn CreateSessionInput
	if err := json.Unmarshal([]byte(`{
		"workspace_id":"`+te.wsID+`","kind":"code",
		"model_roles":{"planner":{"provider_id":"prov_climin","model_id":"m"}}
	}`), &rawIn); err != nil {
		t.Fatalf("raw input unmarshal: %v", err)
	}
	_, err = te.sessions.Create(ctx, rawIn)
	requireUnprocessable(t, err, "unknown role key")

	// Valid planning configuration needs only the orchestrator slot because
	// the session's provider/model is the Executor.
	planning, err := te.sessions.Create(ctx, CreateSessionInput{
		WorkspaceID: &te.wsID, Kind: "code",
		ModelRoles: agent.NewModelRolesOption(&agent.ModelRoles{
			Orchestrator: roleAssignment("prov_fireworks", "auto"),
		}),
	})
	if err != nil {
		t.Fatalf("valid planning roles: %v", err)
	}
	if planning.ModelRoles == nil || planning.ModelRoles.Orchestrator == nil || planning.ModelRoles.Executor != nil {
		t.Fatalf("planning roles = %+v", planning.ModelRoles)
	}
	// Verified configuration with shared IDs is accepted and round-trips.
	shared := &agent.ModelRoles{
		Orchestrator: roleAssignment("prov_climin", "climin/code-fast"),
		Verifier:     roleAssignment("prov_climin", "climin/code-fast"),
		Judge:        roleAssignment("prov_climin", "climin/code-fast"),
	}
	verified, err := te.sessions.Create(ctx, CreateSessionInput{
		WorkspaceID: &te.wsID, Kind: "code", ModelRoles: agent.NewModelRolesOption(shared),
	})
	if err != nil {
		t.Fatalf("valid verified shared model roles: %v", err)
	}
	if verified.ModelRoles == nil || *verified.ModelRoles.Verifier != *verified.ModelRoles.Judge {
		t.Fatalf("shared model roles not preserved: %+v", verified.ModelRoles)
	}
	// Update validation also returns 422 for incomplete assignments.
	_, err = te.sessions.Update(ctx, verified.ID, UpdateSessionInput{
		ModelRoles: agent.NewModelRolesOption(&agent.ModelRoles{Verifier: roleAssignment("prov_climin", "m")}),
	})
	requireUnprocessable(t, err, "patch incomplete")
	// An explicit empty/null map on Chat is a harmless no-op (roles stay off).
	emptyChat, err := te.sessions.Create(ctx, CreateSessionInput{
		Kind: "chat", ModelRoles: agent.NewModelRolesOption(nil),
	})
	if err != nil || emptyChat.ModelRoles != nil {
		t.Fatalf("chat explicit empty roles = %+v, %v", emptyChat, err)
	}
}

func TestSessionModelRolesStaleLegacyAndConversion(t *testing.T) {
	te := newSessionTestEnv(t)
	ctx := context.Background()

	// Legacy sessions have NULL model_roles_json and remain readable.
	legacy := &db.Session{
		ID: "sess_legacy_roles", WorkspaceID: &te.wsID, Kind: "code", ProviderID: strp("prov_climin"),
		Title: "Legacy", ModelID: "climin/code-fast", Mode: "build", ReasoningEffort: "default", PermissionMode: "folder_jail",
	}
	if err := te.env.q.CreateSession(ctx, legacy); err != nil {
		t.Fatalf("seed legacy: %v", err)
	}
	got, err := te.sessions.Get(ctx, legacy.ID)
	if err != nil {
		t.Fatalf("Get legacy: %v", err)
	}
	if got.ModelRoles != nil || len(got.AllowedRoles) != len(agent.ModelRoleSlots) {
		t.Fatalf("legacy session roles = %+v allowed = %v", got.ModelRoles, got.AllowedRoles)
	}

	// A stale stored map on a Chat session is ignored (empty allowed set).
	staleChatJSON := `{"orchestrator":{"provider_id":"prov_climin","model_id":"m"},"unknown":1}`
	staleChat := &db.Session{
		ID: "sess_chat_stale", Kind: "chat", ProviderID: strp("prov_climin"), Title: "Chat",
		ModelID: "climin/code-fast", Mode: "chat", ReasoningEffort: "default", PermissionMode: "folder_jail",
		ModelRolesJSON: &staleChatJSON,
	}
	if err := te.env.q.CreateSession(ctx, staleChat); err != nil {
		t.Fatalf("seed stale chat: %v", err)
	}
	chatDTO, err := te.sessions.Get(ctx, staleChat.ID)
	if err != nil || chatDTO.ModelRoles != nil || len(chatDTO.AllowedRoles) != 0 {
		t.Fatalf("stale chat roles = %+v / %v, err=%v", chatDTO.ModelRoles, chatDTO.AllowedRoles, err)
	}

	// A stale partial verified map on Code keeps only valid complete roles.
	partialJSON := `{"orchestrator":{"provider_id":"prov_climin","model_id":"m"},"verifier":{"provider_id":"prov_climin"},"judge":{"provider_id":"prov_climin","model_id":"m"},"bogus":{"provider_id":"prov_fireworks","model_id":"auto"}}`
	partial := &db.Session{
		ID: "sess_code_partial", WorkspaceID: &te.wsID, Kind: "code", ProviderID: strp("prov_climin"),
		Title: "Partial", ModelID: "climin/code-fast", Mode: "build", ReasoningEffort: "default", PermissionMode: "folder_jail",
		ModelRolesJSON: &partialJSON,
	}
	if err := te.env.q.CreateSession(ctx, partial); err != nil {
		t.Fatalf("seed partial: %v", err)
	}
	partialDTO, err := te.sessions.Get(ctx, partial.ID)
	if err != nil {
		t.Fatalf("Get partial: %v", err)
	}
	if partialDTO.ModelRoles == nil || partialDTO.ModelRoles.Orchestrator == nil {
		t.Fatalf("partial roles lost valid orchestrator: %+v", partialDTO.ModelRoles)
	}
	if partialDTO.ModelRoles.Verifier != nil || partialDTO.ModelRoles.Judge != nil {
		t.Fatalf("stale partial verified pair kept: %+v", partialDTO.ModelRoles)
	}
	invalidJSON := "{not json"
	broken := &db.Session{
		ID: "sess_code_broken", WorkspaceID: &te.wsID, Kind: "code", ProviderID: strp("prov_climin"),
		Title: "Broken", ModelID: "climin/code-fast", Mode: "build", ReasoningEffort: "default", PermissionMode: "folder_jail",
		ModelRolesJSON: &invalidJSON,
	}
	if err := te.env.q.CreateSession(ctx, broken); err != nil {
		t.Fatalf("seed broken: %v", err)
	}
	if brokenDTO, err := te.sessions.Get(ctx, broken.ID); err != nil || brokenDTO.ModelRoles != nil {
		t.Fatalf("corrupt model_roles_json = %+v, err=%v", brokenDTO, err)
	}

	// Converting a Vibe session to Code clears incompatible (stale) assignments.
	vibeRoles := `{"orchestrator":{"provider_id":"prov_climin","model_id":"m"}}`
	vibe := &db.Session{
		ID: "sess_vibe_roles", WorkspaceID: &te.wsID, Kind: "vibe", ProviderID: strp("prov_climin"),
		Title: "Vibe", ModelID: "climin/code-fast", Mode: "plan", ReasoningEffort: "default", PermissionMode: "folder_jail",
		ModelRolesJSON: &vibeRoles,
	}
	if err := te.env.q.CreateSession(ctx, vibe); err != nil {
		t.Fatalf("seed vibe: %v", err)
	}
	converted, err := te.sessions.ConvertToCode(ctx, vibe.ID)
	if err != nil {
		t.Fatalf("ConvertToCode: %v", err)
	}
	if converted.Kind != "code" || converted.ModelRoles != nil || len(converted.AllowedRoles) != len(agent.ModelRoleSlots) {
		t.Fatalf("converted roles = %+v allowed=%v", converted.ModelRoles, converted.AllowedRoles)
	}
	row, _ := te.env.q.GetSession(ctx, vibe.ID)
	if row.ModelRolesJSON != nil {
		t.Fatalf("conversion kept stale model_roles_json: %v", *row.ModelRolesJSON)
	}
}

func TestSettingsModelRolesDefaultAndInheritance(t *testing.T) {
	te := newSessionTestEnv(t)
	ctx := context.Background()
	settings, err := NewSettingsService(ctx, te.env.q, defaultSettings(), nil)
	if err != nil {
		t.Fatalf("NewSettingsService: %v", err)
	}
	if settings.Get(ctx).ModelRolesDefault != nil {
		t.Fatalf("default roles must start off: %+v", settings.Get(ctx).ModelRolesDefault)
	}
	if _, ok, _ := te.env.q.GetSetting(ctx, "model_roles_default"); !ok {
		t.Fatal("model_roles_default key was not seeded")
	}

	// Invalid defaults are rejected with 422 and leave settings untouched.
	for _, bad := range []*agent.ModelRoles{
		{Orchestrator: &agent.ModelRoleAssignment{ProviderID: "prov_climin"}},
		{Verifier: roleAssignment("prov_climin", "m"), Judge: roleAssignment("prov_climin", "m")},
		{Orchestrator: roleAssignment("prov_missing", "m")},
	} {
		_, err := settings.Patch(ctx, SettingsPatch{ModelRolesDefault: agent.NewModelRolesOption(bad)})
		requireUnprocessable(t, err, "invalid settings default")
	}
	if settings.Get(ctx).ModelRolesDefault != nil {
		t.Fatal("invalid default mutated settings")
	}

	defaults := &agent.ModelRoles{
		Orchestrator: roleAssignment("prov_climin", "climin/code-fast"),
		Verifier:     roleAssignment("prov_fireworks", "auto"),
		Judge:        roleAssignment("prov_fireworks", "auto"),
	}
	next, err := settings.Patch(ctx, SettingsPatch{ModelRolesDefault: agent.NewModelRolesOption(defaults)})
	if err != nil {
		t.Fatalf("patch valid default: %v", err)
	}
	if next.ModelRolesDefault == nil || next.ModelRolesDefault.Orchestrator == nil || next.ModelRolesDefault.Verifier == nil {
		t.Fatalf("patched settings default = %+v", next.ModelRolesDefault)
	}
	stored, _, _ := te.env.q.GetSetting(ctx, "model_roles_default")
	if !strings.Contains(stored, "prov_fireworks") {
		t.Fatalf("persisted model_roles_default = %q", stored)
	}

	// New Code sessions inherit the default when model_roles is omitted.
	inherited, err := te.sessions.Create(ctx, CreateSessionInput{WorkspaceID: &te.wsID, Kind: "code"})
	if err != nil {
		t.Fatalf("create inherited: %v", err)
	}
	if inherited.ModelRoles == nil || inherited.ModelRoles.Orchestrator == nil || inherited.ModelRoles.Verifier == nil {
		t.Fatalf("inherited roles = %+v", inherited.ModelRoles)
	}
	// Explicit null opts out for this session.
	optedOut, err := te.sessions.Create(ctx, CreateSessionInput{
		WorkspaceID: &te.wsID, Kind: "code", ModelRoles: agent.NewModelRolesOption(nil),
	})
	if err != nil || optedOut.ModelRoles != nil {
		t.Fatalf("explicit opt-out = %+v, %v", optedOut, err)
	}
	// Chat and Vibe never inherit defaults.
	chat, err := te.sessions.Create(ctx, CreateSessionInput{Kind: "chat"})
	if err != nil || chat.ModelRoles != nil {
		t.Fatalf("chat inherited roles: %+v, %v", chat, err)
	}

	// A restart loads the persisted default; stale defaults are sanitized.
	restarted, err := NewSettingsService(ctx, te.env.q, defaultSettings(), nil)
	if err != nil {
		t.Fatalf("restart settings: %v", err)
	}
	if restarted.Get(ctx).ModelRolesDefault == nil || restarted.Get(ctx).ModelRolesDefault.Verifier == nil {
		t.Fatalf("restarted default = %+v", restarted.Get(ctx).ModelRolesDefault)
	}
	if err := te.env.q.SetSetting(ctx, "model_roles_default", `{"executor":{"provider_id":"prov_missing","model_id":"m"}}`); err != nil {
		t.Fatalf("seed stale default: %v", err)
	}
	repaired, err := NewSettingsService(ctx, te.env.q, defaultSettings(), nil)
	if err != nil {
		t.Fatalf("restart sanitized settings: %v", err)
	}
	if repaired.Get(ctx).ModelRolesDefault != nil {
		t.Fatalf("stale default not ignored: %+v", repaired.Get(ctx).ModelRolesDefault)
	}
	if raw, _, _ := te.env.q.GetSetting(ctx, "model_roles_default"); raw != "null" {
		t.Fatalf("stale default not repaired: %q", raw)
	}
}

func TestEffectiveChatModelRolesResolution(t *testing.T) {
	te := newSessionTestEnv(t)
	ctx := context.Background()
	stored := `{"fallback":{"provider_id":"prov_climin","model_id":"climin/code-fast"}}`

	// Omitted per-turn override uses stored Code roles.
	roles, err := EffectiveChatModelRoles(ctx, te.env.q, "code", &stored, agent.ModelRolesOption{})
	if err != nil || roles == nil || roles.Fallback == nil ||
		roles.Fallback.ProviderID != "prov_climin" || roles.Fallback.ModelID != "climin/code-fast" {
		t.Fatalf("stored effective roles = %+v, err=%v", roles, err)
	}
	// Explicit null disables roles for the turn (single-model path).
	roles, err = EffectiveChatModelRoles(ctx, te.env.q, "code", &stored, agent.NewModelRolesOption(nil))
	if err != nil || roles != nil {
		t.Fatalf("null override roles = %+v, err=%v, want nil", roles, err)
	}
	// Explicit override replaces stored roles for the turn.
	override := agent.NewModelRolesOption(&agent.ModelRoles{
		Fallback: roleAssignment("prov_fireworks", "auto"),
	})
	roles, err = EffectiveChatModelRoles(ctx, te.env.q, "code", &stored, override)
	if err != nil || roles == nil || roles.Fallback == nil ||
		roles.Fallback.ProviderID != "prov_fireworks" || roles.Fallback.ModelID != "auto" {
		t.Fatalf("override roles = %+v, err=%v", roles, err)
	}
	// Chat and Vibe never have effective roles; stale stored providers are ignored.
	if r, err := EffectiveChatModelRoles(ctx, te.env.q, "chat", &stored, agent.ModelRolesOption{}); err != nil || r != nil {
		t.Fatalf("chat effective roles = %+v, err=%v", r, err)
	}
	stale := `{"fallback":{"provider_id":"prov_missing","model_id":"m"}}`
	if r, err := EffectiveChatModelRoles(ctx, te.env.q, "code", &stale, agent.ModelRolesOption{}); err != nil || r != nil {
		t.Fatalf("stale effective roles = %+v, err=%v", r, err)
	}
}
