package policy

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"time"
)

// DefaultApprovalTimeout is how long a pending approval waits before it is
// denied. Silence never authorises execution.
const DefaultApprovalTimeout = 120 * time.Second

// ApprovalDecision is the user's answer to a pending approval.
type ApprovalDecision string

const (
	DecisionApprove ApprovalDecision = "approve"
	DecisionDeny    ApprovalDecision = "deny"
)

// PendingApproval describes one tool call waiting for the user's decision
// (docs/API.md §3.6 pattern, §7.3 data-approval payload).
type PendingApproval struct {
	ID    string `json:"id"`
	RunID string `json:"run_id"`
	// ToolCallID is the model's tool_call id (the identifier POST
	// /runs/{id}/approvals uses together with run_id).
	ToolCallID     string         `json:"tool_call_id,omitempty"`
	SessionID      string         `json:"session_id"`
	Tool           string         `json:"tool_name"`
	PermissionMode PermissionMode `json:"permission_mode"`
	// Resource is the canonical target the call would touch (path, command,
	// URL).
	Resource string `json:"resource"`
	// Pattern is the resource pattern offered for "remember for session".
	Pattern string `json:"resource_pattern"`
	// Summary is a human-readable description of the exact operation.
	Summary   string    `json:"summary"`
	CreatedAt time.Time `json:"created_at"`
}

// ResolveOutcome is the result of answering a pending approval.
type ResolveOutcome string

const (
	// ResolveAccepted means the decision was delivered to the waiting call.
	ResolveAccepted ResolveOutcome = "accepted"
	// ResolveNotFound means no approval matches the id/run (unknown run or
	// tool call).
	ResolveNotFound ResolveOutcome = "not_found"
	// ResolveConflict means the approval existed but was already decided,
	// timed out or discarded (the stream is no longer waiting).
	ResolveConflict ResolveOutcome = "conflict"
)

type pendingEntry struct {
	approval PendingApproval
	decision chan ApprovalDecision
	once     sync.Once
}

// settle delivers the decision exactly once and closes the channel.
func (e *pendingEntry) settle(decision ApprovalDecision) {
	e.once.Do(func() {
		e.decision <- decision
		close(e.decision)
	})
}

// ApprovalManager holds one-time approval decisions for active runs.
//
// A pending approval is bound to the run, session, mode, tool and validated
// arguments, is consumed exactly once, and is discarded (denied) when the run
// terminates or the timeout elapses — so a rejected, expired or replayed
// decision can never execute a pending call.
type ApprovalManager struct {
	timeout time.Duration
	now     func() time.Time

	mu      sync.Mutex
	pending map[string]*pendingEntry
	// decided records (run_id, tool_call_id) pairs whose approval is no
	// longer pending, so a late answer can be told apart from an unknown call
	// (409 vs 404).
	decided map[string]bool
}

// NewApprovalManager creates a manager with the given pending timeout
// (DefaultApprovalTimeout when <= 0).
func NewApprovalManager(timeout time.Duration) *ApprovalManager {
	if timeout <= 0 {
		timeout = DefaultApprovalTimeout
	}
	return &ApprovalManager{
		timeout: timeout,
		now:     time.Now,
		pending: make(map[string]*pendingEntry),
		decided: make(map[string]bool),
	}
}

func callKey(runID, toolCallID string) string {
	return runID + "\x00" + toolCallID
}

// Request registers a pending approval and returns it plus a channel that
// receives exactly one decision (approve or deny). The timeout resolves to
// deny; the channel is closed after the decision.
func (m *ApprovalManager) Request(runID, sessionID, tool string, mode PermissionMode, resource, summary string) (PendingApproval, <-chan ApprovalDecision) {
	return m.request(runID, sessionID, "", tool, mode, resource, summary)
}

// RequestForCall is Request for a specific model tool call; the approval can
// then be answered through ResolveCall by (run_id, tool_call_id), which is how
// POST /runs/{id}/approvals addresses it.
func (m *ApprovalManager) RequestForCall(runID, sessionID, toolCallID, tool string, mode PermissionMode, resource, summary string) (PendingApproval, <-chan ApprovalDecision) {
	return m.request(runID, sessionID, toolCallID, tool, mode, resource, summary)
}

func (m *ApprovalManager) request(runID, sessionID, toolCallID, tool string, mode PermissionMode, resource, summary string) (PendingApproval, <-chan ApprovalDecision) {
	entry := &pendingEntry{decision: make(chan ApprovalDecision, 1)}
	entry.approval = PendingApproval{
		ID:             newApprovalID(),
		RunID:          runID,
		ToolCallID:     toolCallID,
		SessionID:      sessionID,
		Tool:           tool,
		PermissionMode: mode,
		Resource:       resource,
		Pattern:        GrantPattern(tool, resource),
		Summary:        summary,
		CreatedAt:      m.now(),
	}
	id := entry.approval.ID
	m.mu.Lock()
	m.pending[id] = entry
	m.mu.Unlock()

	time.AfterFunc(m.timeout, func() {
		m.mu.Lock()
		current, ok := m.pending[id]
		if ok {
			delete(m.pending, id)
			if current.approval.ToolCallID != "" {
				m.decided[callKey(current.approval.RunID, current.approval.ToolCallID)] = true
			}
		}
		m.mu.Unlock()
		if ok {
			current.settle(DecisionDeny)
		}
	})
	return entry.approval, entry.decision
}

// Resolve consumes a pending decision. The approval must exist and belong to
// runID; a second resolve (or an unknown id) returns ResolveNotFound.
func (m *ApprovalManager) Resolve(id, runID string, decision ApprovalDecision) (ResolveOutcome, error) {
	if decision != DecisionApprove && decision != DecisionDeny {
		return "", fmt.Errorf("decision must be %q or %q", DecisionApprove, DecisionDeny)
	}
	m.mu.Lock()
	entry, ok := m.pending[id]
	if !ok || entry.approval.RunID != runID {
		m.mu.Unlock()
		return ResolveNotFound, nil
	}
	delete(m.pending, id)
	if entry.approval.ToolCallID != "" {
		m.decided[callKey(runID, entry.approval.ToolCallID)] = true
	}
	m.mu.Unlock()
	entry.settle(decision)
	return ResolveAccepted, nil
}

// FindPending returns the approval waiting for (runID, toolCallID) without
// consuming it. The caller can inspect SessionID/Tool/Pattern before deciding.
func (m *ApprovalManager) FindPending(runID, toolCallID string) (PendingApproval, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, entry := range m.pending {
		if entry.approval.RunID == runID && entry.approval.ToolCallID == toolCallID && toolCallID != "" {
			return entry.approval, true
		}
	}
	return PendingApproval{}, false
}

// WasDecided reports whether an approval for (runID, toolCallID) was pending
// and has already been decided, timed out or discarded.
func (m *ApprovalManager) WasDecided(runID, toolCallID string) bool {
	if toolCallID == "" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.decided[callKey(runID, toolCallID)]
}

// ResolveCall consumes the pending approval of one model tool call. It returns
// the approval (for grant creation), an outcome and an error for an invalid
// decision. ResolveNotFound means no approval ever existed for that run/tool
// call; ResolveConflict means it was already decided, timed out or discarded.
func (m *ApprovalManager) ResolveCall(runID, toolCallID string, decision ApprovalDecision) (PendingApproval, ResolveOutcome, error) {
	if decision != DecisionApprove && decision != DecisionDeny {
		return PendingApproval{}, "", fmt.Errorf("decision must be %q or %q", DecisionApprove, DecisionDeny)
	}
	if toolCallID == "" {
		return PendingApproval{}, ResolveNotFound, nil
	}
	m.mu.Lock()
	var entry *pendingEntry
	for id, candidate := range m.pending {
		if candidate.approval.RunID == runID && candidate.approval.ToolCallID == toolCallID {
			entry = candidate
			delete(m.pending, id)
			break
		}
	}
	if entry == nil {
		conflict := m.decided[callKey(runID, toolCallID)]
		m.mu.Unlock()
		if conflict {
			return PendingApproval{}, ResolveConflict, nil
		}
		return PendingApproval{}, ResolveNotFound, nil
	}
	m.decided[callKey(runID, toolCallID)] = true
	m.mu.Unlock()
	entry.settle(decision)
	return entry.approval, ResolveAccepted, nil
}

// DiscardRun denies every pending approval of a run; called when the run ends
// so nothing outlives it.
func (m *ApprovalManager) DiscardRun(runID string) {
	m.mu.Lock()
	entries := make([]*pendingEntry, 0)
	for id, entry := range m.pending {
		if entry.approval.RunID == runID {
			delete(m.pending, id)
			if entry.approval.ToolCallID != "" {
				m.decided[callKey(runID, entry.approval.ToolCallID)] = true
			}
			entries = append(entries, entry)
		}
	}
	m.mu.Unlock()
	for _, entry := range entries {
		entry.settle(DecisionDeny)
	}
}

// PendingCount returns the number of approvals waiting for a decision.
func (m *ApprovalManager) PendingCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.pending)
}

// PendingForRun lists the approvals of one run that are still waiting.
func (m *ApprovalManager) PendingForRun(runID string) []PendingApproval {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]PendingApproval, 0)
	for _, entry := range m.pending {
		if entry.approval.RunID == runID {
			out = append(out, entry.approval)
		}
	}
	return out
}

func newApprovalID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("ap_%d", time.Now().UnixNano())
	}
	return "ap_" + hex.EncodeToString(b[:])
}

// Grant is a session-scoped "remember for session" approval. Only allow
// grants exist: a deny decision is never remembered.
type Grant struct {
	SessionID string `json:"session_id,omitempty"`
	Tool      string `json:"tool_name"`
	Pattern   string `json:"resource_pattern"`
	Effect    Effect `json:"effect"`
}

// Matches reports whether the grant covers a tool call. An empty Effect is
// treated as allow (grants are allow-only by construction). Shell commands
// (run_command) are matched verbatim — never as a glob — so a remembered
// approval for `git status` cannot auto-approve `git status; rm -rf ~` or any
// other chained command.
func (g Grant) Matches(tool, resource string) bool {
	if g.Effect != "" && g.Effect != EffectAllow {
		return false
	}
	if !ToolMatches(g.Tool, tool) {
		return false
	}
	if strings.EqualFold(tool, "run_command") {
		return g.Pattern != "" && g.Pattern == strings.TrimSpace(resource)
	}
	return MatchPattern(g.Pattern, resource)
}

// GrantPattern derives the resource pattern offered for "remember for
// session" from a call: shell commands remember the exact command string;
// other tools remember the resource as-is.
func GrantPattern(tool, resource string) string {
	trimmed := strings.TrimSpace(resource)
	if tool == "run_command" {
		return trimmed
	}
	if trimmed == "" {
		return "*"
	}
	return trimmed
}

// GrantStore is an in-memory, session-scoped grant store (the policy engine's
// view of approval_grants; P2.6 persists grants to SQLite as well).
type GrantStore struct {
	mu     sync.Mutex
	grants map[string][]Grant
}

// NewGrantStore creates an empty grant store.
func NewGrantStore() *GrantStore {
	return &GrantStore{grants: make(map[string][]Grant)}
}

// Add remembers an allow grant for a session. Duplicate (session, tool,
// pattern) entries are ignored.
func (s *GrantStore) Add(sessionID, tool, pattern string) Grant {
	grant := Grant{SessionID: sessionID, Tool: tool, Pattern: pattern, Effect: EffectAllow}
	if strings.TrimSpace(pattern) == "" {
		grant.Pattern = "*"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.grants[sessionID] {
		if existing.Tool == grant.Tool && existing.Pattern == grant.Pattern {
			return existing
		}
	}
	s.grants[sessionID] = append(s.grants[sessionID], grant)
	return grant
}

// List returns the session's grants (nil when the session has none).
func (s *GrantStore) List(sessionID string) []Grant {
	s.mu.Lock()
	defer s.mu.Unlock()
	grants := s.grants[sessionID]
	if len(grants) == 0 {
		return nil
	}
	out := make([]Grant, len(grants))
	copy(out, grants)
	return out
}

// Remove deletes one grant; it reports whether a grant was removed.
func (s *GrantStore) Remove(sessionID, tool, pattern string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	grants := s.grants[sessionID]
	for i, grant := range grants {
		if grant.Tool == tool && grant.Pattern == pattern {
			s.grants[sessionID] = append(grants[:i], grants[i+1:]...)
			if len(s.grants[sessionID]) == 0 {
				delete(s.grants, sessionID)
			}
			return true
		}
	}
	return false
}
