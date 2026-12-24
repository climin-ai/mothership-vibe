package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Model role slots for Phase 9 (PRD V2.15, HARDENING.md §B.1/B.7). A role
// assignment changes which model a stage uses; it never grants capabilities.
const (
	ModelRoleOrchestrator = "orchestrator"
	ModelRoleExecutor     = "executor"
	ModelRoleVerifier     = "verifier"
	ModelRoleJudge        = "judge"
	ModelRoleMemory       = "memory"
	ModelRoleFallback     = "fallback"
)

// ModelRoleSlots is the fixed, ordered set of role names. Every slot can
// reuse a provider/model already used by another slot with its own context.
var ModelRoleSlots = []string{
	ModelRoleOrchestrator,
	ModelRoleExecutor,
	ModelRoleVerifier,
	ModelRoleJudge,
	ModelRoleMemory,
	ModelRoleFallback,
}

// ModelRoleAssignment is one role's provider/model reference. Only IDs are
// stored; credentials stay in the provider store and are never copied here.
type ModelRoleAssignment struct {
	ProviderID string `json:"provider_id"`
	ModelID    string `json:"model_id"`
}

// Normalize trims whitespace around the stored IDs.
func (a *ModelRoleAssignment) Normalize() {
	if a == nil {
		return
	}
	a.ProviderID = strings.TrimSpace(a.ProviderID)
	a.ModelID = strings.TrimSpace(a.ModelID)
}

// IsComplete reports whether the assignment carries both IDs.
func (a *ModelRoleAssignment) IsComplete() bool {
	return a != nil && strings.TrimSpace(a.ProviderID) != "" && strings.TrimSpace(a.ModelID) != ""
}

// ModelRoles is the persisted per-role model map. Executor is also mirrored by
// the session's provider_id/model_id (kept in sync by the session service).
type ModelRoles struct {
	Orchestrator *ModelRoleAssignment `json:"orchestrator,omitempty"`
	Executor     *ModelRoleAssignment `json:"executor,omitempty"`
	Verifier     *ModelRoleAssignment `json:"verifier,omitempty"`
	Judge        *ModelRoleAssignment `json:"judge,omitempty"`
	Memory       *ModelRoleAssignment `json:"memory,omitempty"`
	Fallback     *ModelRoleAssignment `json:"fallback,omitempty"`
}

// Normalize trims every supplied assignment.
func (r *ModelRoles) Normalize() {
	if r == nil {
		return
	}
	for _, role := range ModelRoleSlots {
		r.Assignment(role).Normalize()
	}
}

// IsEmpty reports whether no slot is assigned.
func (r *ModelRoles) IsEmpty() bool {
	if r == nil {
		return true
	}
	for _, role := range ModelRoleSlots {
		if r.Assignment(role) != nil {
			return false
		}
	}
	return true
}

// Assignment returns the pointer for one slot (nil when unset/unknown).
func (r *ModelRoles) Assignment(role string) *ModelRoleAssignment {
	if r == nil {
		return nil
	}
	switch strings.ToLower(strings.TrimSpace(role)) {
	case ModelRoleOrchestrator:
		return r.Orchestrator
	case ModelRoleExecutor:
		return r.Executor
	case ModelRoleVerifier:
		return r.Verifier
	case ModelRoleJudge:
		return r.Judge
	case ModelRoleMemory:
		return r.Memory
	case ModelRoleFallback:
		return r.Fallback
	default:
		return nil
	}
}

// Set replaces one slot; an unknown role is ignored and returns false.
func (r *ModelRoles) Set(role string, value *ModelRoleAssignment) bool {
	if r == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(role)) {
	case ModelRoleOrchestrator:
		r.Orchestrator = value
	case ModelRoleExecutor:
		r.Executor = value
	case ModelRoleVerifier:
		r.Verifier = value
	case ModelRoleJudge:
		r.Judge = value
	case ModelRoleMemory:
		r.Memory = value
	case ModelRoleFallback:
		r.Fallback = value
	default:
		return false
	}
	return true
}

// Clone returns a deep copy so sanitizing one session never mutates another.
func (r *ModelRoles) Clone() *ModelRoles {
	if r == nil {
		return nil
	}
	out := &ModelRoles{}
	for _, role := range ModelRoleSlots {
		if a := r.Assignment(role); a != nil {
			copyAssignment := *a
			out.Set(role, &copyAssignment)
		}
	}
	return out
}

// Roles lists the assigned slots in canonical order.
func (r *ModelRoles) Roles() []string {
	if r == nil {
		return nil
	}
	out := make([]string, 0, len(ModelRoleSlots))
	for _, role := range ModelRoleSlots {
		if r.Assignment(role) != nil {
			out = append(out, role)
		}
	}
	return out
}

// ValidateShape enforces the slot-level rules that do not depend on a profile
// or provider store: complete IDs, Verifier + Judge together, and verified
// runs also carrying the Orchestrator (planning) slot. Planning itself always
// has the session Executor model; the session service checks that executor is
// present when role assignments are written.
func (r *ModelRoles) ValidateShape() error {
	if r == nil || r.IsEmpty() {
		return nil
	}
	r.Normalize()
	for _, role := range r.Roles() {
		if !r.Assignment(role).IsComplete() {
			return fmt.Errorf("model_roles.%s requires both provider_id and model_id", role)
		}
	}
	if (r.Verifier != nil) != (r.Judge != nil) {
		return errors.New("model_roles.verifier and model_roles.judge must be assigned together")
	}
	if r.Verifier != nil && r.Orchestrator == nil {
		return errors.New("verified runs require model_roles.orchestrator as well as verifier and judge")
	}
	return nil
}

// ModelRolesOption is the request-only optional wrapper for model_roles. It
// distinguishes an omitted field (Set=false, leave unchanged), an explicit
// null (Set=true, clear/disable roles) and an object (Set=true, value). The
// raw JSON is decoded later with strict unknown-field handling so the service
// layer can return a consistent 422 for invalid role assignments.
type ModelRolesOption struct {
	Set   bool
	Value *ModelRoles
	raw   []byte
}

// UnmarshalJSON records the raw value without failing the outer request
// decoder; service validation returns the user-facing 422 error.
func (o *ModelRolesOption) UnmarshalJSON(data []byte) error {
	o.Set = true
	o.raw = append(o.raw[:0], data...)
	return nil
}

// NewModelRolesOption builds an explicit option value for internal callers
// and tests (nil/null clears roles).
func NewModelRolesOption(roles *ModelRoles) ModelRolesOption {
	if roles == nil {
		return ModelRolesOption{Set: true, raw: []byte("null")}
	}
	raw, err := json.Marshal(roles)
	if err != nil {
		return ModelRolesOption{Set: true, raw: []byte("null")}
	}
	return ModelRolesOption{Set: true, Value: roles, raw: raw}
}

// Decode parses the recorded JSON value. An explicit null yields (nil, nil);
// an omitted field also yields nil, and callers distinguish with Set.
func (o *ModelRolesOption) Decode() (*ModelRoles, error) {
	if !o.Set {
		return nil, nil
	}
	trimmed := bytes.TrimSpace(o.raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	var roles ModelRoles
	if err := dec.Decode(&roles); err != nil {
		return nil, fmt.Errorf("model_roles: %v", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, errors.New("model_roles: unexpected trailing data")
		}
		return nil, fmt.Errorf("model_roles: %v", err)
	}
	roles.Normalize()
	if roles.IsEmpty() {
		return nil, nil
	}
	return &roles, nil
}

// ParseStoredModelRoles leniently parses persisted JSON. Corrupt values and
// unknown fields are ignored (treated as no roles) so legacy or stale rows
// never break session reads; callers sanitize roles against the profile.
func ParseStoredModelRoles(raw string) *ModelRoles {
	trimmed := bytes.TrimSpace([]byte(raw))
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	var roles ModelRoles
	if err := json.Unmarshal(trimmed, &roles); err != nil {
		return nil
	}
	roles.Normalize()
	if roles.IsEmpty() {
		return nil
	}
	return &roles
}

// AllowedRolesForKind returns the role slots a session kind may use. Only
// Code enables model roles; Chat and Vibe return an empty set and Force has no
// profile (MR-7 adapts Force explicitly).
func AllowedRolesForKind(kind string) []string {
	profile, err := ForKind(kind)
	if err != nil || len(profile.AllowedRoles) == 0 {
		return []string{}
	}
	out := make([]string, len(profile.AllowedRoles))
	copy(out, profile.AllowedRoles)
	return out
}
