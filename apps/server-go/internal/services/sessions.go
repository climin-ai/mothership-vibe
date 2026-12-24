package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

// SessionDTO is the public session shape (docs/API.md §6.1).
type SessionDTO struct {
	ID              string  `json:"id"`
	WorkspaceID     *string `json:"workspace_id"`
	Kind            string  `json:"kind"`
	ProviderID      *string `json:"provider_id"`
	Title           string  `json:"title"`
	ModelID         string  `json:"model_id"`
	Mode            string  `json:"mode"`
	ReasoningEffort string  `json:"reasoning_effort"`
	PermissionMode  string  `json:"permission_mode"`
	TotalTokens     int     `json:"total_tokens"`
	TotalCostUSD    float64 `json:"total_cost_usd"`
	LastActivityAt  string  `json:"last_activity_at"`
	CreatedAt       string  `json:"created_at"`
	UpdatedAt       string  `json:"updated_at"`
	// ParentSessionID links a /compact continuation session to the session it
	// summarized (null for ordinary sessions).
	ParentSessionID *string `json:"parent_session_id"`
	// PlanApprovedAt is set once a Vibe session's plan is approved (docs/API.md
	// §6.19); build turns are refused while it is null. Always null for
	// code/chat/force sessions.
	PlanApprovedAt *string `json:"plan_approved_at"`
	// CompactedAt is set once this session has been compacted into a
	// continuation session.
	CompactedAt *string `json:"compacted_at"`
	// Phase 9 MR-1: model-role configuration. allowed_roles is derived from the
	// agent profile (Code has the six slots; Chat/Vibe/Force are empty);
	// model_roles is null when roles are off or the session is legacy.
	AllowedRoles []string          `json:"allowed_roles"`
	ModelRoles   *agent.ModelRoles `json:"model_roles"`
}

// MessageDTO is one message returned by GET /sessions/{id}/messages.
// RunID links assistant messages to the run (turn) that produced them so the
// feed can attach the turn's diff and Revert this turn action (P2.10).
type MessageDTO struct {
	ID        string  `json:"id"`
	Role      string  `json:"role"`
	Content   string  `json:"content"`
	PartsJSON *string `json:"parts_json"`
	RunID     *string `json:"run_id"`
	CreatedAt string  `json:"created_at"`
}

// RunDTO is one run returned by GET /sessions/{id}/runs (docs/API.md §6.7).
type RunDTO struct {
	ID                  string  `json:"id"`
	ModelID             string  `json:"model_id"`
	Status              string  `json:"status"`
	InputTokens         int     `json:"input_tokens"`
	OutputTokens        int     `json:"output_tokens"`
	CacheReadTokens     int     `json:"cache_read_tokens"`
	CacheCreationTokens int     `json:"cache_creation_tokens"`
	ContextTokens       *int    `json:"context_tokens"`
	ContextLimit        *int    `json:"context_limit"`
	TokensPerSec        float64 `json:"tokens_per_sec"`
	CostUSD             float64 `json:"cost_usd"`
	DurationMS          int     `json:"duration_ms"`
	ErrorCode           *string `json:"error_code"`
	// TurnSnapshotID is the pre-turn snapshot captured for this run (nil for
	// runs that had no snapshot: chat sessions, non-git workspaces, failures).
	TurnSnapshotID *string `json:"turn_snapshot_id"`
	// TurnRevertedAt is when that snapshot was reverted, or nil.
	TurnRevertedAt *string `json:"turn_reverted_at"`
	CreatedAt      string  `json:"created_at"`
}

// CreateSessionInput is the body of POST /sessions (docs/API.md §6.2).
type CreateSessionInput struct {
	WorkspaceID     *string `json:"workspace_id"`
	Kind            string  `json:"kind"`
	ProviderID      *string `json:"provider_id"`
	Title           *string `json:"title"`
	ModelID         *string `json:"model_id"`
	Mode            *string `json:"mode"`
	ReasoningEffort *string `json:"reasoning_effort"`
	PermissionMode  *string `json:"permission_mode"`
	// Phase 9 MR-1: optional model role map; omitted inherits the Code default,
	// null/{} disables roles for this session.
	ModelRoles agent.ModelRolesOption `json:"model_roles"`
}

// ForkSessionInput is the body of POST /sessions/{id}/fork (docs/API.md §6.17):
// exactly one of message_id or message_index identifies the cut-off message
// (0-based over the session's messages in created_at ASC order, the order
// GET /sessions/{id}/messages returns). Pointer fields so an omitted
// message_index is distinguishable from index 0.
type ForkSessionInput struct {
	MessageID    *string `json:"message_id"`
	MessageIndex *int    `json:"message_index"`
}

// UpdateSessionInput is the body of PATCH /sessions/{id}; nil fields are unchanged.
type UpdateSessionInput struct {
	Title           *string `json:"title"`
	ProviderID      *string `json:"provider_id"`
	ModelID         *string `json:"model_id"`
	Mode            *string `json:"mode"`
	ReasoningEffort *string `json:"reasoning_effort"`
	PermissionMode  *string `json:"permission_mode"`
	// Phase 9 MR-1: omitted leaves roles unchanged; null/{} clears them.
	ModelRoles agent.ModelRolesOption `json:"model_roles"`
}

// SessionFilter narrows GET /sessions.
type SessionFilter struct {
	WorkspaceID string
	Kind        string
	Search      string
}

var reasoningEfforts = map[string]bool{
	"default": true, "minimal": true, "low": true, "medium": true, "high": true, "max": true,
}

// SessionService manages Code/Chat/Vibe sessions.
type SessionService struct {
	q *db.Queries
}

func NewSessionService(q *db.Queries) *SessionService { return &SessionService{q: q} }

func toSessionDTO(s *db.Session) SessionDTO {
	return SessionDTO{
		ID:              s.ID,
		WorkspaceID:     s.WorkspaceID,
		Kind:            s.Kind,
		ProviderID:      s.ProviderID,
		Title:           s.Title,
		ModelID:         s.ModelID,
		Mode:            s.Mode,
		ReasoningEffort: s.ReasoningEffort,
		PermissionMode:  s.PermissionMode,
		TotalTokens:     s.TotalTokens,
		TotalCostUSD:    s.TotalCostUSD,
		LastActivityAt:  s.LastActivityAt,
		CreatedAt:       s.CreatedAt,
		UpdatedAt:       s.UpdatedAt,
		ParentSessionID: s.ParentSessionID,
		CompactedAt:     s.CompactedAt,
		PlanApprovedAt:  s.PlanApprovedAt,
		AllowedRoles:    agent.AllowedRolesForKind(s.Kind),
		ModelRoles:      sessionModelRolesDTO(s.Kind, s.ModelRolesJSON, s.ProviderID, s.ModelID),
	}
}

// defaultProvider returns the active default provider, or the first active one.
func (s *SessionService) defaultProvider(ctx context.Context) (*db.Provider, error) {
	items, _, err := s.q.ListProviders(ctx, db.ListParams{Limit: 200})
	if err != nil {
		return nil, err
	}
	for i := range items {
		if items[i].IsDefault {
			return &items[i], nil
		}
	}
	if len(items) > 0 {
		return &items[0], nil
	}
	return nil, nil
}

func (s *SessionService) resolveProvider(ctx context.Context, providerID *string) (*db.Provider, error) {
	if providerID != nil && strings.TrimSpace(*providerID) != "" {
		p, err := s.q.GetProvider(ctx, strings.TrimSpace(*providerID))
		if err != nil {
			if errors.Is(err, db.ErrNotFound) {
				return nil, notFoundErr("Provider not found")
			}
			return nil, err
		}
		return p, nil
	}
	p, err := s.defaultProvider(ctx)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, validationErr("No provider is configured; add a provider first")
	}
	return p, nil
}

func (s *SessionService) resolveWorkspace(ctx context.Context, workspaceID *string) (*db.Workspace, error) {
	if workspaceID == nil || strings.TrimSpace(*workspaceID) == "" {
		return nil, nil
	}
	w, err := s.q.GetWorkspace(ctx, strings.TrimSpace(*workspaceID))
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Workspace not found")
		}
		return nil, err
	}
	return w, nil
}

// Create validates and creates a Code, Chat or Vibe session. Force sessions
// are created only by the Force runtime.
func (s *SessionService) Create(ctx context.Context, in CreateSessionInput) (*SessionDTO, error) {
	kind := strings.TrimSpace(in.Kind)
	if kind == "" {
		kind = "code"
	}
	if kind == "force" {
		return nil, validationErr("Force sessions are created by the Force runtime, not POST /sessions")
	}
	// One engine, three profiles (vibe.md VB-0): the kind's allowed modes,
	// permission rules and defaults come from its agent profile.
	profile, profileErr := agent.ForKind(kind)
	if profileErr != nil {
		return nil, validationErr("kind must be code, chat or vibe")
	}

	ws, err := s.resolveWorkspace(ctx, in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	if profile.RequiresWorkspace && ws == nil {
		return nil, validationErr("%s sessions require a workspace_id", sessionKindLabel(kind))
	}
	if !profile.RequiresWorkspace && ws != nil {
		return nil, validationErr("%s sessions cannot target a workspace", sessionKindLabel(kind))
	}

	// Phase 9 MR-1: decode/validate model role assignments before resolving the
	// executor provider/model, because an explicit executor slot is kept as
	// the session's provider/model.
	explicitRoles, rolesPresent, rerr := decodeModelRolesOption(in.ModelRoles)
	if rerr != nil {
		return nil, rerr
	}
	if explicitRoles != nil && !explicitRoles.IsEmpty() && len(profile.AllowedRoles) == 0 {
		return nil, unprocessableErr("model_roles are not allowed for %s sessions", sessionKindLabel(kind))
	}

	var provider *db.Provider
	var modelID string
	if explicitRoles != nil && explicitRoles.Executor != nil {
		exec := explicitRoles.Executor
		if !exec.IsComplete() {
			return nil, unprocessableErr("model_roles.executor requires both provider_id and model_id")
		}
		execProviderID := strings.TrimSpace(exec.ProviderID)
		execModelID := strings.TrimSpace(exec.ModelID)
		if in.ProviderID != nil && strings.TrimSpace(*in.ProviderID) != "" && strings.TrimSpace(*in.ProviderID) != execProviderID {
			return nil, unprocessableErr("model_roles.executor must match provider_id")
		}
		if in.ModelID != nil && strings.TrimSpace(*in.ModelID) != "" && strings.TrimSpace(*in.ModelID) != execModelID {
			return nil, unprocessableErr("model_roles.executor must match model_id")
		}
		p, perr := s.q.GetProvider(ctx, execProviderID)
		if perr != nil {
			if errors.Is(perr, db.ErrNotFound) {
				return nil, unprocessableErr("model_roles.executor refers to an unknown provider %q", execProviderID)
			}
			return nil, perr
		}
		provider = p
		modelID = execModelID
	} else {
		provider, err = s.resolveProvider(ctx, in.ProviderID)
		if err != nil {
			return nil, err
		}
		modelID = provider.DefaultModel
		if in.ModelID != nil {
			if m := strings.TrimSpace(*in.ModelID); m != "" {
				modelID = m
			}
		}
	}

	mode := profile.DefaultMode
	if in.Mode != nil {
		m := strings.TrimSpace(*in.Mode)
		if !profile.AllowsMode(m) {
			return nil, validationErr("%s", profileModeError(kind, profile))
		}
		mode = m
	}

	effort := "default"
	if in.ReasoningEffort != nil {
		e := strings.TrimSpace(*in.ReasoningEffort)
		if !reasoningEfforts[e] {
			return nil, validationErr("reasoning_effort must be default, minimal, low, medium, high or max")
		}
		effort = e
	}

	permission := profile.DefaultPermission
	if ws != nil && profile.AllowsPermission(ws.DefaultPermissionMode) {
		// A Vibe session is folder-jailed regardless of the workspace default
		// (vibe.md rule 1) — the profile refuses the workspace default, Go
		// enforces it, and the UI only hides the picker.
		permission = ws.DefaultPermissionMode
	}
	if in.PermissionMode != nil {
		p := strings.TrimSpace(*in.PermissionMode)
		if !permissionModes[p] {
			return nil, validationErr("permission_mode must be folder_jail, read_only, extended_path or full_disk")
		}
		// The profile decides which permission modes a kind may request. Chat
		// keeps historic leniency here (its turns are forced read_only).
		if profile.StrictPermissions && !profile.AllowsPermission(p) {
			return nil, validationErr("%s sessions only allow permission mode %s", kind, strings.Join(profile.AllowedPermissions, ", "))
		}
		permission = p
	}

	title := "New session"
	if kind == "chat" {
		title = "New chat"
	}
	if in.Title != nil {
		if t := strings.TrimSpace(*in.Title); t != "" {
			if len(t) > 120 {
				return nil, validationErr("title must be at most 120 characters")
			}
			title = t
		}
	}

	var workspaceID *string
	if ws != nil {
		id := ws.ID
		workspaceID = &id
	}
	provID := provider.ID

	var effectiveRoles *agent.ModelRoles
	if kind == "code" {
		if rolesPresent {
			effectiveRoles = explicitRoles
			if effectiveRoles != nil && !effectiveRoles.IsEmpty() {
				if err := validateIncomingModelRoles(ctx, s.q, kind, effectiveRoles, &executorRef{ProviderID: provID, ModelID: modelID}); err != nil {
					return nil, err
				}
			}
		} else {
			// Omitted model_roles inherits the app_settings default for new
			// Code sessions; explicit null/{} opts out for this session.
			effectiveRoles = defaultCodeModelRoles(ctx, s.q)
		}
		if effectiveRoles != nil && !effectiveRoles.IsEmpty() {
			effectiveRoles = effectiveRoles.Clone()
			if effectiveRoles.Executor != nil {
				effectiveRoles.Executor = &agent.ModelRoleAssignment{ProviderID: provID, ModelID: modelID}
			}
			effectiveRoles = sanitizeModelRoles(profile, effectiveRoles)
		} else {
			effectiveRoles = nil
		}
	}

	sess := &db.Session{
		ID:              newID("sess"),
		WorkspaceID:     workspaceID,
		Kind:            kind,
		ProviderID:      &provID,
		Title:           title,
		ModelID:         modelID,
		Mode:            mode,
		ReasoningEffort: effort,
		PermissionMode:  permission,
		ModelRolesJSON:  marshalModelRoles(effectiveRoles),
	}
	if err := s.q.CreateSession(ctx, sess); err != nil {
		return nil, mapConstraintErr(err, "Session could not be created")
	}
	dto := toSessionDTO(sess)
	return &dto, nil
}

// sessionKindLabel capitalizes a session kind for validation messages
// ("Code sessions require a workspace_id").
func sessionKindLabel(kind string) string {
	if kind == "" {
		return kind
	}
	return strings.ToUpper(kind[:1]) + kind[1:]
}

// profileModeError names the modes a profile accepts, for a 400 message.
func profileModeError(kind string, profile agent.Profile) string {
	label := sessionKindLabel(kind)
	if len(profile.AllowedModes) == 1 {
		return fmt.Sprintf("%s sessions must use mode %s", label, profile.AllowedModes[0])
	}
	return fmt.Sprintf("%s sessions use mode %s", label, strings.Join(profile.AllowedModes, ", "))
}

// List returns active sessions ordered by last_activity_at DESC.
func (s *SessionService) List(ctx context.Context, params db.ListParams, filter SessionFilter) ([]SessionDTO, *string, error) {
	if filter.Kind != "" && filter.Kind != "force" {
		if _, err := agent.ForKind(filter.Kind); err != nil {
			return nil, nil, validationErr("kind must be code, chat, force or vibe")
		}
	}
	items, next, err := s.q.ListSessions(ctx, params, db.SessionFilter{
		WorkspaceID: filter.WorkspaceID,
		Kind:        filter.Kind,
		Search:      filter.Search,
	})
	if err != nil {
		if errors.Is(err, db.ErrInvalidCursor) {
			return nil, nil, validationErr("Invalid cursor")
		}
		return nil, nil, err
	}
	out := make([]SessionDTO, 0, len(items))
	for i := range items {
		out = append(out, toSessionDTO(&items[i]))
	}
	return out, next, nil
}

// Get returns one active session.
func (s *SessionService) Get(ctx context.Context, id string) (*SessionDTO, error) {
	sess, err := s.q.GetSession(ctx, id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Session not found")
		}
		return nil, err
	}
	dto := toSessionDTO(sess)
	return &dto, nil
}

// Update applies a partial update.
func (s *SessionService) Update(ctx context.Context, id string, in UpdateSessionInput) (*SessionDTO, error) {
	sess, err := s.q.GetSession(ctx, id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Session not found")
		}
		return nil, err
	}
	profile, profileErr := agent.ForKind(sess.Kind)

	// Phase 9 MR-1: decode/validate model roles first; an explicit executor
	// slot is kept equal to the session's provider/model.
	explicitRoles, rolesPresent, rerr := decodeModelRolesOption(in.ModelRoles)
	if rerr != nil {
		return nil, rerr
	}
	if explicitRoles != nil && !explicitRoles.IsEmpty() {
		if profileErr != nil || len(profile.AllowedRoles) == 0 {
			return nil, unprocessableErr("model_roles are not allowed for %s sessions", sessionKindLabel(sess.Kind))
		}
	}

	if in.Title != nil {
		title := strings.TrimSpace(*in.Title)
		if title == "" || len(title) > 120 {
			return nil, validationErr("title is required and must be at most 120 characters")
		}
		sess.Title = title
	}
	executorFromRoles := explicitRoles != nil && explicitRoles.Executor != nil
	if executorFromRoles {
		exec := explicitRoles.Executor
		if !exec.IsComplete() {
			return nil, unprocessableErr("model_roles.executor requires both provider_id and model_id")
		}
		execProviderID := strings.TrimSpace(exec.ProviderID)
		execModelID := strings.TrimSpace(exec.ModelID)
		if in.ProviderID != nil && strings.TrimSpace(*in.ProviderID) != "" && strings.TrimSpace(*in.ProviderID) != execProviderID {
			return nil, unprocessableErr("model_roles.executor must match provider_id")
		}
		if in.ModelID != nil && strings.TrimSpace(*in.ModelID) != "" && strings.TrimSpace(*in.ModelID) != execModelID {
			return nil, unprocessableErr("model_roles.executor must match model_id")
		}
		p, perr := s.q.GetProvider(ctx, execProviderID)
		if perr != nil {
			if errors.Is(perr, db.ErrNotFound) {
				return nil, unprocessableErr("model_roles.executor refers to an unknown provider %q", execProviderID)
			}
			return nil, perr
		}
		provID := p.ID
		sess.ProviderID = &provID
		sess.ModelID = execModelID
	} else {
		if in.ProviderID != nil {
			provider, perr := s.resolveProvider(ctx, in.ProviderID)
			if perr != nil {
				return nil, perr
			}
			provID := provider.ID
			sess.ProviderID = &provID
			// Changing provider with an omitted model_id resolves to the provider's
			// default_model (docs/DATABASE.md §2.1).
			if in.ModelID == nil {
				sess.ModelID = provider.DefaultModel
			}
		}
		if in.ModelID != nil {
			m := strings.TrimSpace(*in.ModelID)
			if m == "" {
				return nil, validationErr("model_id must not be empty")
			}
			sess.ModelID = m
		}
	}
	if in.Mode != nil {
		m := strings.TrimSpace(*in.Mode)
		// Profile-driven (VB-0): every kind validates its modes through its
		// agent profile; a hand-crafted PATCH cannot move a Vibe session out
		// of plan/build/ask.
		if profileErr != nil {
			// Force sessions keep their runtime-only rule (no profile).
			if sess.Kind != "force" {
				return nil, validationErr("Unsupported session kind")
			}
			if m != "force" {
				return nil, validationErr("Force sessions must use mode force")
			}
		} else if !profile.AllowsMode(m) {
			return nil, validationErr("%s", profileModeError(sess.Kind, profile))
		}
		sess.Mode = m
	}
	if in.ReasoningEffort != nil {
		e := strings.TrimSpace(*in.ReasoningEffort)
		if !reasoningEfforts[e] {
			return nil, validationErr("reasoning_effort must be default, minimal, low, medium, high or max")
		}
		sess.ReasoningEffort = e
	}
	if in.PermissionMode != nil {
		p := strings.TrimSpace(*in.PermissionMode)
		if !permissionModes[p] {
			return nil, validationErr("permission_mode must be folder_jail, read_only, extended_path or full_disk")
		}
		// The profile decides which permission modes a kind may store. Chat
		// and Force keep their historic PATCH leniency; the turn route still
		// forces chat turns to read_only.
		if profileErr == nil && profile.StrictPermissions && !profile.AllowsPermission(p) {
			return nil, validationErr("%s sessions only allow permission mode %s", sess.Kind, strings.Join(profile.AllowedPermissions, ", "))
		}
		sess.PermissionMode = p
	}

	if rolesPresent {
		if explicitRoles == nil || explicitRoles.IsEmpty() {
			sess.ModelRolesJSON = nil
		} else {
			ex := &executorRef{ModelID: sess.ModelID}
			if sess.ProviderID != nil {
				ex.ProviderID = *sess.ProviderID
			}
			if err := validateIncomingModelRoles(ctx, s.q, sess.Kind, explicitRoles, ex); err != nil {
				return nil, err
			}
			roles := explicitRoles.Clone()
			if roles.Executor != nil {
				roles.Executor = &agent.ModelRoleAssignment{ProviderID: ex.ProviderID, ModelID: ex.ModelID}
			}
			roles = sanitizeModelRoles(profile, roles)
			sess.ModelRolesJSON = marshalModelRoles(roles)
		}
	} else if sess.ModelRolesJSON != nil {
		// Provider/model changes keep an explicit executor slot synchronized;
		// stale/disallowed stored roles are ignored and normalized.
		if profileErr != nil || len(profile.AllowedRoles) == 0 {
			sess.ModelRolesJSON = nil
		} else {
			roles := sanitizeModelRoles(profile, agent.ParseStoredModelRoles(*sess.ModelRolesJSON))
			if roles != nil && roles.Executor != nil {
				prov := ""
				if sess.ProviderID != nil {
					prov = *sess.ProviderID
				}
				roles.Executor = &agent.ModelRoleAssignment{ProviderID: prov, ModelID: sess.ModelID}
			}
			sess.ModelRolesJSON = marshalModelRoles(roles)
		}
	}

	if err := s.q.UpdateSession(ctx, sess); err != nil {
		return nil, mapConstraintErr(err, "Session could not be updated")
	}
	dto := toSessionDTO(sess)
	return &dto, nil
}

// Delete soft-deletes a session.
func (s *SessionService) Delete(ctx context.Context, id string) (string, error) {
	deletedAt, err := s.q.SoftDeleteSession(ctx, id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return "", notFoundErr("Session not found")
		}
		return "", err
	}
	return deletedAt, nil
}

// ApprovePlan stamps a Vibe session's plan as approved (docs/API.md §6.19).
// The turn route refuses build turns while the stamp is missing, so this is
// the only way out of plan-only Vibe mode — a decision that lives in Go, not
// the UI. VB-2 extends this route with plan storage and versions.
func (s *SessionService) ApprovePlan(ctx context.Context, id string) (*SessionDTO, error) {
	sess, err := s.q.GetSession(ctx, id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Session not found")
		}
		return nil, err
	}
	if profile, profileErr := agent.ForKind(sess.Kind); profileErr != nil || !profile.RequiresPlanApproval {
		return nil, validationErr("Only Vibe sessions have a plan approval")
	}
	if sess.PlanApprovedAt != nil {
		dto := toSessionDTO(sess)
		return &dto, nil
	}
	stamp := time.Now().UTC().Truncate(time.Millisecond).Format("2006-01-02T15:04:05.000Z")
	sess.PlanApprovedAt = &stamp
	if err := s.q.UpdateSession(ctx, sess); err != nil {
		return nil, mapConstraintErr(err, "Session could not be updated")
	}
	dto := toSessionDTO(sess)
	return &dto, nil
}

// SetMode switches a session's composer mode (plan approval → build, VB-2).
// Kind rules still apply through the profile.
func (s *SessionService) SetMode(ctx context.Context, id, mode string) (*SessionDTO, error) {
	return s.Update(ctx, id, UpdateSessionInput{Mode: &mode})
}

// ConvertToCode turns a Vibe session into a Code session in the same
// workspace, keeping every message and checkpoint (turn snapshots). The
// reverse is not allowed (vibe.md VB-0 decisions): Code is the escape hatch,
// not a destination you can come back from.
func (s *SessionService) ConvertToCode(ctx context.Context, id string) (*SessionDTO, error) {
	sess, err := s.q.GetSession(ctx, id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Session not found")
		}
		return nil, err
	}
	if sess.Kind != "vibe" {
		return nil, validationErr("Only Vibe sessions can be converted to Code mode")
	}
	if sess.WorkspaceID == nil {
		return nil, validationErr("Vibe session has no workspace")
	}
	sess.Kind = "code"
	sess.Mode = "build"
	// Conversion clears role assignments that were incompatible with the old
	// kind (Vibe has no allowed roles; stale JSON must never survive a kind
	// change). Code roles can be configured explicitly afterwards.
	sess.ModelRolesJSON = nil
	if err := s.q.UpdateSession(ctx, sess); err != nil {
		return nil, mapConstraintErr(err, "Session could not be updated")
	}
	dto := toSessionDTO(sess)
	return &dto, nil
}

// forkSuffix is appended to the source title for a forked session.
const forkSuffix = " (fork)"

// forkMaxMessages bounds how many messages Fork loads from the source session
// (far above any real session, but finite).
const forkMaxMessages = 10000

// forkTitle derives the forked session title from the source title, keeping it
// within the 120-character session title limit.
func forkTitle(title string) string {
	title = strings.TrimSpace(title)
	if title == "" {
		title = "Session"
	}
	max := 120 - len([]rune(forkSuffix))
	if r := []rune(title); len(r) > max {
		title = string(r[:max])
	}
	return title + forkSuffix
}

// loadAllMessages returns every stored message of a session in chronological
// order (bounded by forkMaxMessages), like the /compact loader in httpapi.
func (s *SessionService) loadAllMessages(ctx context.Context, sessionID string) ([]db.Message, error) {
	var all []db.Message
	cursor := ""
	for len(all) < forkMaxMessages {
		items, next, err := s.q.ListMessages(ctx, sessionID, db.ListParams{Limit: 200, Cursor: cursor})
		if err != nil {
			return nil, err
		}
		all = append(all, items...)
		if next == nil || *next == "" || len(items) == 0 {
			break
		}
		cursor = *next
	}
	if len(all) > forkMaxMessages {
		all = all[:forkMaxMessages]
	}
	return all, nil
}

// Fork copies a session up to and including a cut-off message into a new
// session linked to the source by parent_session_id (POST /sessions/{id}/fork,
// docs/API.md §6.17). Exactly one of in.MessageID or in.MessageIndex selects
// the cut-off; the index is 0-based over the session's messages ordered by
// created_at ASC (the order GET /sessions/{id}/messages returns). Only the
// session row and the copied messages are duplicated — runs, tool calls,
// snapshots, attachments and grants stay on the source session, and neither
// the source session nor the working tree is touched.
func (s *SessionService) Fork(ctx context.Context, id string, in ForkSessionInput) (*SessionDTO, error) {
	if (in.MessageID == nil) == (in.MessageIndex == nil) {
		return nil, validationErr("exactly one of message_id or message_index is required")
	}
	sess, err := s.q.GetSession(ctx, id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Session not found")
		}
		return nil, err
	}
	msgs, err := s.loadAllMessages(ctx, sess.ID)
	if err != nil {
		return nil, err
	}
	cut := -1
	if in.MessageID != nil {
		want := strings.TrimSpace(*in.MessageID)
		for i := range msgs {
			if msgs[i].ID == want {
				cut = i
				break
			}
		}
		if cut == -1 {
			return nil, notFoundErr("Message not found in this session")
		}
	} else if *in.MessageIndex < 0 || *in.MessageIndex >= len(msgs) {
		return nil, notFoundErr("message_index is out of range")
	} else {
		cut = *in.MessageIndex
	}

	parentID := sess.ID
	forked := &db.Session{
		ID:              newID("sess"),
		WorkspaceID:     sess.WorkspaceID,
		Kind:            sess.Kind,
		BranchName:      sess.BranchName,
		WorktreePath:    sess.WorktreePath,
		ProviderID:      sess.ProviderID,
		Title:           forkTitle(sess.Title),
		ModelID:         sess.ModelID,
		Mode:            sess.Mode,
		ReasoningEffort: sess.ReasoningEffort,
		PermissionMode:  sess.PermissionMode,
		ParentSessionID: &parentID,
		ModelRolesJSON:  ModelRolesForCopy(sess.Kind, sess.ModelRolesJSON, derefString(sess.ProviderID), sess.ModelID),
	}

	// The session row and every copied message go in as one transaction, so a
	// failure part-way never leaves a half-forked session behind.
	tx, err := s.q.DB().BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	qtx := s.q.WithTx(tx)
	if err := qtx.CreateSession(ctx, forked); err != nil {
		return nil, mapConstraintErr(err, "Session could not be created")
	}
	// created_at/updated_at are regenerated (1 ms apart, in order) so the new
	// session's history keeps the source's relative order.
	base := time.Now().UTC().Truncate(time.Millisecond)
	for i, m := range msgs[:cut+1] {
		ts := base.Add(time.Duration(i) * time.Millisecond).Format("2006-01-02T15:04:05.000Z")
		cp := &db.Message{
			ID:        newID("msg"),
			SessionID: forked.ID,
			RunID:     m.RunID,
			Role:      m.Role,
			Content:   m.Content,
			PartsJSON: m.PartsJSON,
			CreatedAt: ts,
		}
		if err := qtx.InsertMessage(ctx, cp); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	dto := toSessionDTO(forked)
	return &dto, nil
}

// Messages returns a session's messages in chronological order.
func (s *SessionService) Messages(ctx context.Context, sessionID string, params db.ListParams) ([]MessageDTO, *string, error) {
	if _, err := s.q.GetSession(ctx, sessionID); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, nil, notFoundErr("Session not found")
		}
		return nil, nil, err
	}
	items, next, err := s.q.ListMessages(ctx, sessionID, params)
	if err != nil {
		if errors.Is(err, db.ErrInvalidCursor) {
			return nil, nil, validationErr("Invalid cursor")
		}
		return nil, nil, err
	}
	out := make([]MessageDTO, 0, len(items))
	for _, m := range items {
		out = append(out, MessageDTO{ID: m.ID, Role: m.Role, Content: m.Content, PartsJSON: m.PartsJSON, RunID: m.RunID, CreatedAt: m.CreatedAt})
	}
	return out, next, nil
}

// Runs returns a session's runs newest-first with token/cost/throughput
// telemetry for the Context Ring and telemetry drawer (docs/API.md §6.7).
func (s *SessionService) Runs(ctx context.Context, sessionID string, params db.ListParams) ([]RunDTO, *string, error) {
	if _, err := s.q.GetSession(ctx, sessionID); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, nil, notFoundErr("Session not found")
		}
		return nil, nil, err
	}
	items, next, err := s.q.ListRuns(ctx, sessionID, params)
	if err != nil {
		if errors.Is(err, db.ErrInvalidCursor) {
			return nil, nil, validationErr("Invalid cursor")
		}
		return nil, nil, err
	}
	// Turn snapshots keyed by run id (newest first wins if a run ever had more
	// than one) so each run row carries its Revert this turn target.
	snaps, err := s.q.ListTurnSnapshots(ctx, sessionID)
	if err != nil {
		return nil, nil, err
	}
	byRun := make(map[string]db.TurnSnapshot, len(snaps))
	for _, snap := range snaps {
		if snap.RunID == nil {
			continue
		}
		if _, exists := byRun[*snap.RunID]; !exists {
			byRun[*snap.RunID] = snap
		}
	}
	out := make([]RunDTO, 0, len(items))
	for _, r := range items {
		dto := RunDTO{
			ID:                  r.ID,
			ModelID:             r.ModelID,
			Status:              r.Status,
			InputTokens:         r.InputTokens,
			OutputTokens:        r.OutputTokens,
			CacheReadTokens:     r.CacheReadTokens,
			CacheCreationTokens: r.CacheCreationTokens,
			ContextTokens:       r.ContextTokens,
			ContextLimit:        r.ContextLimit,
			TokensPerSec:        r.TokensPerSec,
			CostUSD:             r.CostUSD,
			DurationMS:          r.DurationMS,
			ErrorCode:           r.ErrorCode,
			CreatedAt:           r.CreatedAt,
		}
		if snap, ok := byRun[r.ID]; ok {
			id := snap.ID
			dto.TurnSnapshotID = &id
			dto.TurnRevertedAt = snap.RevertedAt
		}
		out = append(out, dto)
	}
	return out, next, nil
}

// ApprovalGrantDTO is one session-scoped remembered approval (docs/API.md §6.16).
type ApprovalGrantDTO struct {
	ID              string `json:"id"`
	ToolName        string `json:"tool_name"`
	ResourcePattern string `json:"resource_pattern"`
	Effect          string `json:"effect"`
	CreatedAt       string `json:"created_at"`
}

// Grants lists a session's "remember for session" approval grants.
func (s *SessionService) Grants(ctx context.Context, sessionID string) ([]ApprovalGrantDTO, error) {
	if _, err := s.q.GetSession(ctx, sessionID); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Session not found")
		}
		return nil, err
	}
	rows, err := s.q.ListApprovalGrants(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	out := make([]ApprovalGrantDTO, 0, len(rows))
	for _, g := range rows {
		out = append(out, ApprovalGrantDTO{
			ID:              g.ID,
			ToolName:        g.ToolName,
			ResourcePattern: g.ResourcePattern,
			Effect:          g.Effect,
			CreatedAt:       g.CreatedAt,
		})
	}
	return out, nil
}

// DeleteGrant removes one remembered approval grant of a session.
func (s *SessionService) DeleteGrant(ctx context.Context, sessionID, grantID string) error {
	if _, err := s.q.GetSession(ctx, sessionID); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return notFoundErr("Session not found")
		}
		return err
	}
	deleted, err := s.q.DeleteApprovalGrant(ctx, sessionID, grantID)
	if err != nil {
		return err
	}
	if !deleted {
		return notFoundErr("Grant not found")
	}
	return nil
}

// MessageSearchHitDTO is one full-text match (docs/API.md §6.10/§6.11). The
// snippet wraps matched terms in [ ].
type MessageSearchHitDTO struct {
	MessageID    string `json:"message_id"`
	SessionID    string `json:"session_id"`
	Snippet      string `json:"snippet"`
	CreatedAt    string `json:"created_at"`
	SessionTitle string `json:"session_title,omitempty"`
}

// searchListParams applies the search paging defaults (limit 20, max 50).
func searchListParams(params db.ListParams) db.ListParams {
	if params.Limit <= 0 {
		params.Limit = 20
	}
	if params.Limit > 50 {
		params.Limit = 50
	}
	return params
}

func searchDTO(hits []db.MessageSearchHit, withTitle bool) []MessageSearchHitDTO {
	out := make([]MessageSearchHitDTO, 0, len(hits))
	for _, h := range hits {
		dto := MessageSearchHitDTO{
			MessageID: h.MessageID,
			SessionID: h.SessionID,
			Snippet:   h.Snippet,
			CreatedAt: h.CreatedAt,
		}
		if withTitle {
			dto.SessionTitle = h.SessionTitle
		}
		out = append(out, dto)
	}
	return out
}

// SearchSessionMessages searches one session's messages with FTS5
// (GET /sessions/{id}/search, docs/API.md §6.10).
func (s *SessionService) SearchSessionMessages(ctx context.Context, sessionID, query string, params db.ListParams) ([]MessageSearchHitDTO, *string, error) {
	if strings.TrimSpace(query) == "" {
		return nil, nil, validationErr("q is required")
	}
	if _, err := s.q.GetSession(ctx, sessionID); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, nil, notFoundErr("Session not found")
		}
		return nil, nil, err
	}
	items, next, err := s.q.SearchMessages(ctx, db.BuildFTSQuery(query),
		db.SearchMessagesFilter{SessionID: sessionID}, searchListParams(params))
	if err != nil {
		if errors.Is(err, db.ErrInvalidCursor) {
			return nil, nil, validationErr("Invalid cursor")
		}
		return nil, nil, err
	}
	hits := searchDTO(items, false)
	if params.Cursor == "" {
		if qhits, qerr := s.q.SearchQuestionsFTS(ctx, db.BuildFTSQuery(query),
			db.SearchMessagesFilter{SessionID: sessionID}, 10); qerr == nil && len(qhits) > 0 {
			hits = append(hits, searchDTO(qhits, false)...)
		}
	}
	return hits, next, nil
}

// SearchMessages searches every active session's messages with FTS5
// (GET /search/messages, docs/API.md §6.11), optionally limited to one
// workspace.
func (s *SessionService) SearchMessages(ctx context.Context, query, workspaceID string, params db.ListParams) ([]MessageSearchHitDTO, *string, error) {
	if strings.TrimSpace(query) == "" {
		return nil, nil, validationErr("q is required")
	}
	items, next, err := s.q.SearchMessages(ctx, db.BuildFTSQuery(query),
		db.SearchMessagesFilter{WorkspaceID: strings.TrimSpace(workspaceID)}, searchListParams(params))
	if err != nil {
		if errors.Is(err, db.ErrInvalidCursor) {
			return nil, nil, validationErr("Invalid cursor")
		}
		return nil, nil, err
	}
	hits := searchDTO(items, true)
	if params.Cursor == "" {
		if qhits, qerr := s.q.SearchQuestionsFTS(ctx, db.BuildFTSQuery(query),
			db.SearchMessagesFilter{WorkspaceID: strings.TrimSpace(workspaceID)}, 10); qerr == nil && len(qhits) > 0 {
			hits = append(hits, searchDTO(qhits, true)...)
		}
	}
	return hits, next, nil
}
