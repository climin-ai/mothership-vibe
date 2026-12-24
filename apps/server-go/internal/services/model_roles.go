package services

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

type executorRef struct {
	ProviderID string
	ModelID    string
}

func derefString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// decodeModelRolesOption turns the request wrapper into a strict model-role
// map. The present flag distinguishes omitted (leave unchanged) from explicit
// null/empty (clear or disable) — callers decide the operation semantics.
func decodeModelRolesOption(opt agent.ModelRolesOption) (roles *agent.ModelRoles, present bool, err error) {
	if !opt.Set {
		return nil, false, nil
	}
	roles, derr := opt.Decode()
	if derr != nil {
		return nil, true, unprocessableErr("%s", derr.Error())
	}
	return roles, true, nil
}

// validateIncomingModelRoles applies the Phase 9 MR-1 eligibility rules to an
// explicit assignment map. It returns 422 (ErrUnprocessable) for every
// unsupported or incomplete assignment.
func validateIncomingModelRoles(ctx context.Context, q *db.Queries, kind string, roles *agent.ModelRoles, executor *executorRef) error {
	if roles == nil || roles.IsEmpty() {
		return nil
	}
	profile, perr := agent.ForKind(kind)
	if perr != nil || len(profile.AllowedRoles) == 0 {
		return unprocessableErr("model_roles are not allowed for %s sessions", sessionKindLabel(kind))
	}
	if err := roles.ValidateShape(); err != nil {
		return unprocessableErr("%s", err.Error())
	}
	for _, role := range roles.Roles() {
		assignment := roles.Assignment(role)
		if !profile.AllowsRole(role) {
			return unprocessableErr("model_roles.%s is not allowed for %s sessions", role, kind)
		}
		if assignment == nil {
			continue
		}
		if _, err := q.GetProvider(ctx, assignment.ProviderID); err != nil {
			if errors.Is(err, db.ErrNotFound) {
				return unprocessableErr("model_roles.%s refers to an unknown provider %q", role, assignment.ProviderID)
			}
			return err
		}
	}
	// Planning requires the planner (orchestrator) and the Executor, which is
	// the session's provider/model. The executor must be a real model, not an
	// empty legacy placeholder.
	if (roles.Orchestrator != nil || roles.Verifier != nil || roles.Judge != nil) && executor != nil {
		if strings.TrimSpace(executor.ProviderID) == "" || strings.TrimSpace(executor.ModelID) == "" {
			return unprocessableErr("planning requires model_roles.executor via the session provider_id and model_id")
		}
	}
	return nil
}

// sanitizeModelRoles filters a stored or default map against the profile's
// allowed roles and drops incomplete/unpaired assignments. It is used on
// reads and for inherited defaults so stale disallowed values are ignored
// rather than breaking a legacy session.
func sanitizeModelRoles(profile agent.Profile, roles *agent.ModelRoles) *agent.ModelRoles {
	if roles == nil || len(profile.AllowedRoles) == 0 {
		return nil
	}
	out := &agent.ModelRoles{}
	for _, role := range agent.ModelRoleSlots {
		if !profile.AllowsRole(role) {
			continue
		}
		assignment := roles.Assignment(role)
		if assignment == nil {
			continue
		}
		copied := *assignment
		copied.Normalize()
		if !copied.IsComplete() {
			continue
		}
		out.Set(role, &copied)
	}
	// A verified configuration needs all three of orchestrator/verifier/judge;
	// a stale or partial stored pair is ignored rather than half-applied.
	if out.Orchestrator == nil || out.Verifier == nil || out.Judge == nil {
		out.Verifier = nil
		out.Judge = nil
	}
	if out.IsEmpty() {
		return nil
	}
	return out
}

// sanitizeStoredModelRoles additionally ignores assignments whose provider no
// longer exists (stale settings after provider deletion).
func sanitizeStoredModelRoles(ctx context.Context, q *db.Queries, kind string, roles *agent.ModelRoles) *agent.ModelRoles {
	profile, err := agent.ForKind(kind)
	if err != nil {
		return nil
	}
	clean := sanitizeModelRoles(profile, roles)
	if clean == nil {
		return nil
	}
	for _, role := range clean.Roles() {
		assignment := clean.Assignment(role)
		if assignment == nil {
			continue
		}
		if _, perr := q.GetProvider(ctx, assignment.ProviderID); perr != nil {
			clean.Set(role, nil)
		}
	}
	// Provider deletion can remove one half of a verified set; re-sanitize.
	return sanitizeModelRoles(profile, clean)
}

// syncExecutorRole keeps the stored executor slot, when present, equal to the
// session's provider_id/model_id (the source of truth for the Executor role).
func syncExecutorRole(roles *agent.ModelRoles, providerID, modelID string) *agent.ModelRoles {
	if roles == nil || roles.Executor == nil {
		return roles
	}
	providerID = strings.TrimSpace(providerID)
	modelID = strings.TrimSpace(modelID)
	if providerID == "" || modelID == "" {
		roles.Executor = nil
		return roles
	}
	roles.Executor = &agent.ModelRoleAssignment{ProviderID: providerID, ModelID: modelID}
	return roles
}

func marshalModelRoles(roles *agent.ModelRoles) *string {
	if roles == nil || roles.IsEmpty() {
		return nil
	}
	raw, err := json.Marshal(roles)
	if err != nil {
		return nil
	}
	value := string(raw)
	return &value
}

func encodeModelRolesSetting(roles *agent.ModelRoles) string {
	if roles == nil || roles.IsEmpty() {
		return "null"
	}
	raw, err := json.Marshal(roles)
	if err != nil {
		return "null"
	}
	return string(raw)
}

// ModelRolesForCopy produces a sanitized/executor-synced copy of a session's
// persisted role map for fork and compact continuation sessions. Chat, Vibe
// and malformed/stale stored values yield nil.
func ModelRolesForCopy(kind string, raw *string, providerID, modelID string) *string {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil
	}
	profile, err := agent.ForKind(kind)
	if err != nil || len(profile.AllowedRoles) == 0 {
		return nil
	}
	roles := sanitizeModelRoles(profile, agent.ParseStoredModelRoles(*raw))
	if roles == nil {
		return nil
	}
	if roles.Executor != nil {
		roles = syncExecutorRole(roles, providerID, modelID)
	}
	return marshalModelRoles(roles)
}

// SessionModelRolesDTO exposes the read-path normalization for callers that
// build a fallback SessionDTO outside the service (compact route).
func SessionModelRolesDTO(kind string, raw *string, providerID *string, modelID string) *agent.ModelRoles {
	return sessionModelRolesDTO(kind, raw, providerID, modelID)
}

// sessionModelRolesDTO is the read path for SessionDTO.model_roles. It
// tolerates legacy NULL, corrupt JSON and stale/disallowed role slots.
func sessionModelRolesDTO(kind string, raw *string, providerID *string, modelID string) *agent.ModelRoles {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil
	}
	profile, err := agent.ForKind(kind)
	if err != nil || len(profile.AllowedRoles) == 0 {
		return nil
	}
	roles := sanitizeModelRoles(profile, agent.ParseStoredModelRoles(*raw))
	if roles == nil {
		return nil
	}
	if roles.Executor != nil {
		prov := ""
		if providerID != nil {
			prov = strings.TrimSpace(*providerID)
		}
		if prov == "" || strings.TrimSpace(modelID) == "" {
			roles.Executor = nil
		} else {
			roles.Executor = &agent.ModelRoleAssignment{ProviderID: prov, ModelID: strings.TrimSpace(modelID)}
		}
	}
	if roles.IsEmpty() {
		return nil
	}
	return roles
}

// defaultCodeModelRoles returns the app_settings.model_roles_default sanitized
// for a new Code session. Corrupt/stale defaults are ignored (roles off).
func defaultCodeModelRoles(ctx context.Context, q *db.Queries) *agent.ModelRoles {
	raw, ok, err := q.GetSetting(ctx, "model_roles_default")
	if err != nil || !ok {
		return nil
	}
	roles := agent.ParseStoredModelRoles(raw)
	if roles == nil {
		return nil
	}
	return sanitizeStoredModelRoles(ctx, q, "code", roles)
}

// DecodeForceModelRoles decodes the optional Force launch model_roles snapshot.
// A malformed/unknown-field map is rejected with 422 (matching MR-1 session
// validation); an omitted/null/empty map means roles are off.
func DecodeForceModelRoles(opt agent.ModelRolesOption) (*agent.ModelRoles, error) {
	if !opt.Set {
		return nil, nil
	}
	roles, err := opt.Decode()
	if err != nil {
		return nil, unprocessableErr("%s", err.Error())
	}
	if roles == nil || roles.IsEmpty() {
		return nil, nil
	}
	return roles, nil
}

// ForceModelRolesFromStored returns a sanitized Code role map for a Force
// launch source session. Stale/disallowed stored values are ignored (nil means
// roles off) rather than failing the launch; explicit launch roles are still
// validated with 422 by ValidateForceModelRoles.
func ForceModelRolesFromStored(ctx context.Context, q *db.Queries, raw string) *agent.ModelRoles {
	roles := agent.ParseStoredModelRoles(raw)
	if roles == nil {
		return nil
	}
	return sanitizeStoredModelRoles(ctx, q, "code", roles)
}

// ValidateForceModelRoles validates an eligible Code model-role launch snapshot
// for an explicit Force launch (HARDENING.md §B.7). Force sessions stay kind
// "force" with their existing profiles; this only checks the role map using the
// Code profile rules and requires an explicit executor slot to match the
// resolved Privates model.
func ValidateForceModelRoles(ctx context.Context, q *db.Queries, roles *agent.ModelRoles, executorProviderID, executorModelID string) error {
	if roles == nil || roles.IsEmpty() {
		return nil
	}
	executorProviderID = strings.TrimSpace(executorProviderID)
	executorModelID = strings.TrimSpace(executorModelID)
	if roles.Executor != nil {
		roles.Normalize()
		if roles.Executor.ProviderID != executorProviderID || roles.Executor.ModelID != executorModelID {
			return unprocessableErr("model_roles.executor must match the Force executor model")
		}
	}
	return validateIncomingModelRoles(ctx, q, "code", roles, &executorRef{
		ProviderID: executorProviderID,
		ModelID:    executorModelID,
	})
}

// ValidateChatRoleOverrides validates the optional per-turn model_roles
// override, skip_planner (/direct) and brief_review flags on POST /chat. Only
// Code supports role overrides and planning controls; Chat and Vibe reject
// assignments with 422. The effective executor comes from the
// request/session provider and model resolved by the chat route, and an
// explicit executor slot must match it.
func ValidateChatRoleOverrides(ctx context.Context, q *db.Queries, kind string, opt agent.ModelRolesOption, skipPlanner, briefReview bool, providerID, modelID string) error {
	if skipPlanner && kind != "code" {
		return unprocessableErr("skip_planner is only supported for Code sessions")
	}
	if briefReview && kind != "code" {
		return unprocessableErr("brief_review is only supported for Code sessions")
	}
	roles, present, err := decodeModelRolesOption(opt)
	if err != nil {
		return err
	}
	if !present || roles == nil || roles.IsEmpty() {
		return nil
	}
	profile, perr := agent.ForKind(kind)
	if perr != nil || len(profile.AllowedRoles) == 0 {
		return unprocessableErr("model_roles overrides are not allowed for %s sessions", sessionKindLabel(kind))
	}
	executor := &executorRef{ProviderID: strings.TrimSpace(providerID), ModelID: strings.TrimSpace(modelID)}
	if roles.Executor != nil {
		if roles.Executor.ProviderID != executor.ProviderID || roles.Executor.ModelID != executor.ModelID {
			return unprocessableErr("model_roles.executor must match the session executor model")
		}
	}
	return validateIncomingModelRoles(ctx, q, kind, roles, executor)
}

// EffectiveChatModelRoles returns the role map that applies to one POST /chat
// turn. An explicit per-turn model_roles value replaces the stored map for
// that turn (null/{} disables roles for the turn); an omitted value uses the
// session's persisted roles. Only profiles with allowed role slots (Code) can
// have effective roles; Chat and Vibe always return nil.
func EffectiveChatModelRoles(ctx context.Context, q *db.Queries, kind string, storedJSON *string, opt agent.ModelRolesOption) (*agent.ModelRoles, error) {
	profile, err := agent.ForKind(kind)
	if err != nil || len(profile.AllowedRoles) == 0 {
		return nil, nil
	}
	if opt.Set {
		roles, derr := opt.Decode()
		if derr != nil {
			return nil, unprocessableErr("%s", derr.Error())
		}
		if roles == nil || roles.IsEmpty() {
			return nil, nil
		}
		return sanitizeStoredModelRoles(ctx, q, kind, roles), nil
	}
	if storedJSON == nil || strings.TrimSpace(*storedJSON) == "" {
		return nil, nil
	}
	return sanitizeStoredModelRoles(ctx, q, kind, agent.ParseStoredModelRoles(*storedJSON)), nil
}
