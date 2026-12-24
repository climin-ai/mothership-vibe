package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// ErrNotFound is returned when a row does not exist or is soft-deleted.
var ErrNotFound = errors.New("db: not found")

// ErrInvalidCursor is returned for a malformed or empty pagination cursor.
var ErrInvalidCursor = errors.New("db: invalid cursor")

// ErrConflict is returned when a conditional update lost a race (e.g. a Force
// task that is no longer open, or is claimed by another member).
var ErrConflict = errors.New("db: conflict")

// ListParams are the shared cursor pagination inputs (docs/API.md §2).
type ListParams struct {
	Limit  int
	Cursor string
}

func (p ListParams) limit() int {
	if p.Limit <= 0 {
		return 50
	}
	if p.Limit > 200 {
		return 200
	}
	return p.Limit
}

type cursorPayload struct {
	K string `json:"k"`
	I string `json:"i"`
}

func encodeCursor(key, id string) string {
	raw, _ := json.Marshal(cursorPayload{K: key, I: id})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeCursor(cursor string) (key, id string, err error) {
	if strings.TrimSpace(cursor) == "" {
		return "", "", ErrInvalidCursor
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return "", "", ErrInvalidCursor
	}
	var p cursorPayload
	if err := json.Unmarshal(raw, &p); err != nil || p.I == "" {
		return "", "", ErrInvalidCursor
	}
	return p.K, p.I, nil
}

func nowUTC() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func nullString(p *string) sql.NullString {
	if p == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: *p, Valid: true}
}

func fromNullString(n sql.NullString) *string {
	if !n.Valid {
		return nil
	}
	s := n.String
	return &s
}

// dbtx is the subset of *sql.DB and *sql.Tx the queries need, so a Queries can
// run inside a transaction via WithTx.
type dbtx interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Queries is the data-access layer over the core tables (providers, workspaces,
// sessions, messages). Every statement is parameterized.
type Queries struct {
	conn *sql.DB
	db   dbtx
}

func NewQueries(conn *sql.DB) *Queries { return &Queries{conn: conn, db: conn} }

// WithTx returns a Queries bound to tx; the caller commits or rolls back.
func (q *Queries) WithTx(tx *sql.Tx) *Queries { return &Queries{conn: q.conn, db: tx} }

// DB exposes the underlying connection (for services that run their own transactions).
func (q *Queries) DB() *sql.DB { return q.conn }

// ClearDefaultProvider unsets the active default flag (used before setting a
// new default inside a transaction).
func (q *Queries) ClearDefaultProvider(ctx context.Context) error {
	_, err := q.db.ExecContext(ctx,
		`UPDATE providers SET is_default = 0, updated_at = ? WHERE is_default = 1 AND deleted_at IS NULL`,
		nowUTC())
	return err
}

// ---------------------------------------------------------------------------
// Providers
// ---------------------------------------------------------------------------

type Provider struct {
	ID              string
	Name            string
	Slug            string
	BaseURL         string
	Protocol        string
	APIKeyEncrypted *string
	DefaultModel    string
	SupportsVision  bool
	IsDefault       bool
	CreatedAt       string
	UpdatedAt       string
	DeletedAt       *string
}

func (q *Queries) CreateProvider(ctx context.Context, p *Provider) error {
	now := nowUTC()
	if p.CreatedAt == "" {
		p.CreatedAt = now
	}
	if p.UpdatedAt == "" {
		p.UpdatedAt = now
	}
	if p.Protocol == "" {
		p.Protocol = "auto"
	}
	_, err := q.db.ExecContext(ctx, `
		INSERT INTO providers (id, name, slug, base_url, protocol, api_key_encrypted, default_model,
			supports_vision, is_default, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.Name, p.Slug, p.BaseURL, p.Protocol, nullString(p.APIKeyEncrypted), p.DefaultModel,
		boolToInt(p.SupportsVision), boolToInt(p.IsDefault), p.CreatedAt, p.UpdatedAt)
	return err
}

func scanProvider(row interface{ Scan(...any) error }) (*Provider, error) {
	var p Provider
	var key sql.NullString
	var vision, isDefault int
	var deleted sql.NullString
	if err := row.Scan(&p.ID, &p.Name, &p.Slug, &p.BaseURL, &p.Protocol, &key, &p.DefaultModel,
		&vision, &isDefault, &p.CreatedAt, &p.UpdatedAt, &deleted); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	p.APIKeyEncrypted = fromNullString(key)
	p.SupportsVision = vision == 1
	p.IsDefault = isDefault == 1
	p.DeletedAt = fromNullString(deleted)
	return &p, nil
}

const providerCols = `id, name, slug, base_url, protocol, api_key_encrypted, default_model,
	supports_vision, is_default, created_at, updated_at, deleted_at`

func (q *Queries) GetProvider(ctx context.Context, id string) (*Provider, error) {
	row := q.db.QueryRowContext(ctx,
		`SELECT `+providerCols+` FROM providers WHERE id = ? AND deleted_at IS NULL`, id)
	return scanProvider(row)
}

// ListProviders returns active providers ordered by name, with cursor paging.
func (q *Queries) ListProviders(ctx context.Context, params ListParams) ([]Provider, *string, error) {
	limit := params.limit()
	var (
		rows *sql.Rows
		err  error
	)
	if params.Cursor == "" {
		rows, err = q.db.QueryContext(ctx,
			`SELECT `+providerCols+` FROM providers WHERE deleted_at IS NULL
			 ORDER BY name ASC, id ASC LIMIT ?`, limit+1)
	} else {
		key, id, cerr := decodeCursor(params.Cursor)
		if cerr != nil {
			return nil, nil, cerr
		}
		rows, err = q.db.QueryContext(ctx,
			`SELECT `+providerCols+` FROM providers
			 WHERE deleted_at IS NULL AND (name > ? OR (name = ? AND id > ?))
			 ORDER BY name ASC, id ASC LIMIT ?`, key, key, id, limit+1)
	}
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	return collectPage(rows, scanProvider, limit, func(p *Provider) string { return p.Name }, func(p *Provider) string { return p.ID })
}

// UpdateProvider writes every mutable column for an existing active provider.
func (q *Queries) UpdateProvider(ctx context.Context, p *Provider) error {
	p.UpdatedAt = nowUTC()
	if p.Protocol == "" {
		p.Protocol = "auto"
	}
	res, err := q.db.ExecContext(ctx, `
		UPDATE providers SET name = ?, slug = ?, base_url = ?, protocol = ?, api_key_encrypted = ?,
			default_model = ?, supports_vision = ?, is_default = ?, updated_at = ?
		WHERE id = ? AND deleted_at IS NULL`,
		p.Name, p.Slug, p.BaseURL, p.Protocol, nullString(p.APIKeyEncrypted), p.DefaultModel,
		boolToInt(p.SupportsVision), boolToInt(p.IsDefault), p.UpdatedAt, p.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SoftDeleteProvider marks the provider deleted and clears active session
// references in the same transaction (docs/DATABASE.md §1).
func (q *Queries) SoftDeleteProvider(ctx context.Context, id string) (string, error) {
	tx, err := q.conn.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()

	now := nowUTC()
	res, err := tx.ExecContext(ctx,
		`UPDATE providers SET deleted_at = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`,
		now, now, id)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrNotFound
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE sessions SET provider_id = NULL, updated_at = ? WHERE provider_id = ?`, now, id); err != nil {
		return "", err
	}
	return now, tx.Commit()
}

// CountEncryptedSecrets counts provider API keys and workspace PATs stored
// encrypted (reported by GET /api/v1/system).
func (q *Queries) CountEncryptedSecrets(ctx context.Context) (int, error) {
	var n int
	err := q.db.QueryRowContext(ctx, `
		SELECT
			(SELECT COUNT(*) FROM providers WHERE api_key_encrypted IS NOT NULL AND deleted_at IS NULL) +
			(SELECT COUNT(*) FROM workspaces WHERE github_pat_encrypted IS NOT NULL AND deleted_at IS NULL)`,
	).Scan(&n)
	return n, err
}

// ---------------------------------------------------------------------------
// Workspaces
// ---------------------------------------------------------------------------

type Workspace struct {
	ID                    string
	Name                  string
	Slug                  string
	LocalPath             string
	DefaultBranch         string
	RemoteURL             *string
	IsGitRepo             bool
	GithubPATEncrypted    *string
	DefaultPermissionMode string
	HasPlanMD             bool
	PreviewEnabled        bool
	CreatedAt             string
	UpdatedAt             string
	DeletedAt             *string
}

const workspaceCols = `id, name, slug, local_path, default_branch, remote_url, is_git_repo,
	github_pat_encrypted, default_permission_mode, has_plan_md, preview_enabled, created_at, updated_at, deleted_at`

func scanWorkspace(row interface{ Scan(...any) error }) (*Workspace, error) {
	var w Workspace
	var remote, pat, deleted sql.NullString
	var gitRepo, hasPlan, previewEnabled int
	if err := row.Scan(&w.ID, &w.Name, &w.Slug, &w.LocalPath, &w.DefaultBranch, &remote,
		&gitRepo, &pat, &w.DefaultPermissionMode, &hasPlan, &previewEnabled, &w.CreatedAt, &w.UpdatedAt, &deleted); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	w.RemoteURL = fromNullString(remote)
	w.GithubPATEncrypted = fromNullString(pat)
	w.IsGitRepo = gitRepo == 1
	w.HasPlanMD = hasPlan == 1
	w.PreviewEnabled = previewEnabled == 1
	w.DeletedAt = fromNullString(deleted)
	return &w, nil
}

func (q *Queries) CreateWorkspace(ctx context.Context, w *Workspace) error {
	now := nowUTC()
	if w.CreatedAt == "" {
		w.CreatedAt = now
	}
	if w.UpdatedAt == "" {
		w.UpdatedAt = now
	}
	if w.DefaultBranch == "" {
		w.DefaultBranch = "main"
	}
	if w.DefaultPermissionMode == "" {
		w.DefaultPermissionMode = "folder_jail"
	}
	_, err := q.db.ExecContext(ctx, `
		INSERT INTO workspaces (id, name, slug, local_path, default_branch, remote_url, is_git_repo,
			github_pat_encrypted, default_permission_mode, has_plan_md, preview_enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		w.ID, w.Name, w.Slug, w.LocalPath, w.DefaultBranch, nullString(w.RemoteURL),
		boolToInt(w.IsGitRepo), nullString(w.GithubPATEncrypted), w.DefaultPermissionMode,
		boolToInt(w.HasPlanMD), boolToInt(w.PreviewEnabled), w.CreatedAt, w.UpdatedAt)
	return err
}

func (q *Queries) GetWorkspace(ctx context.Context, id string) (*Workspace, error) {
	row := q.db.QueryRowContext(ctx,
		`SELECT `+workspaceCols+` FROM workspaces WHERE id = ? AND deleted_at IS NULL`, id)
	return scanWorkspace(row)
}

// ListWorkspaces returns active workspaces ordered by updated_at DESC, with
// cursor paging. q filters by name substring.
func (q *Queries) ListWorkspaces(ctx context.Context, params ListParams, search string) ([]Workspace, *string, error) {
	limit := params.limit()
	search = strings.TrimSpace(search)
	var (
		rows *sql.Rows
		err  error
	)
	switch {
	case params.Cursor == "" && search == "":
		rows, err = q.db.QueryContext(ctx,
			`SELECT `+workspaceCols+` FROM workspaces WHERE deleted_at IS NULL
			 ORDER BY updated_at DESC, id DESC LIMIT ?`, limit+1)
	case params.Cursor == "":
		rows, err = q.db.QueryContext(ctx,
			`SELECT `+workspaceCols+` FROM workspaces WHERE deleted_at IS NULL AND name LIKE ? ESCAPE '\'
			 ORDER BY updated_at DESC, id DESC LIMIT ?`, likePattern(search), limit+1)
	default:
		key, id, cerr := decodeCursor(params.Cursor)
		if cerr != nil {
			return nil, nil, cerr
		}
		if search == "" {
			rows, err = q.db.QueryContext(ctx,
				`SELECT `+workspaceCols+` FROM workspaces
				 WHERE deleted_at IS NULL AND (updated_at < ? OR (updated_at = ? AND id < ?))
				 ORDER BY updated_at DESC, id DESC LIMIT ?`, key, key, id, limit+1)
		} else {
			rows, err = q.db.QueryContext(ctx,
				`SELECT `+workspaceCols+` FROM workspaces
				 WHERE deleted_at IS NULL AND name LIKE ? ESCAPE '\'
				   AND (updated_at < ? OR (updated_at = ? AND id < ?))
				 ORDER BY updated_at DESC, id DESC LIMIT ?`, likePattern(search), key, key, id, limit+1)
		}
	}
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	return collectPage(rows, scanWorkspace, limit, func(w *Workspace) string { return w.UpdatedAt }, func(w *Workspace) string { return w.ID })
}

func (q *Queries) UpdateWorkspace(ctx context.Context, w *Workspace) error {
	w.UpdatedAt = nowUTC()
	res, err := q.db.ExecContext(ctx, `
		UPDATE workspaces SET name = ?, slug = ?, local_path = ?, default_branch = ?, remote_url = ?,
			is_git_repo = ?, github_pat_encrypted = ?, default_permission_mode = ?, has_plan_md = ?,
			preview_enabled = ?, updated_at = ?
		WHERE id = ? AND deleted_at IS NULL`,
		w.Name, w.Slug, w.LocalPath, w.DefaultBranch, nullString(w.RemoteURL), boolToInt(w.IsGitRepo),
		nullString(w.GithubPATEncrypted), w.DefaultPermissionMode, boolToInt(w.HasPlanMD),
		boolToInt(w.PreviewEnabled), w.UpdatedAt, w.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SoftDeleteWorkspace marks the workspace and its active sessions deleted in
// one transaction. Files on disk are never touched.
func (q *Queries) SoftDeleteWorkspace(ctx context.Context, id string) (string, error) {
	tx, err := q.conn.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()

	now := nowUTC()
	res, err := tx.ExecContext(ctx,
		`UPDATE workspaces SET deleted_at = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`,
		now, now, id)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrNotFound
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE sessions SET deleted_at = COALESCE(deleted_at, ?), updated_at = ? WHERE workspace_id = ?`,
		now, now, id); err != nil {
		return "", err
	}
	return now, tx.Commit()
}

// ---------------------------------------------------------------------------
// Sessions
// ---------------------------------------------------------------------------

type Session struct {
	ID              string
	WorkspaceID     *string
	Kind            string
	ForceRunID      *string
	ForceRole       *string
	BranchName      *string
	WorktreePath    *string
	ProviderID      *string
	Title           string
	ModelID         string
	Mode            string
	ReasoningEffort string
	PermissionMode  string
	TotalTokens     int
	TotalCostUSD    float64
	LastActivityAt  string
	CreatedAt       string
	UpdatedAt       string
	DeletedAt       *string
	// ParentSessionID links a /compact continuation to the session it
	// summarized (nil for ordinary sessions).
	ParentSessionID *string
	// CompactedAt is set on a session once it has been compacted into a
	// continuation session.
	CompactedAt *string
	// PlanApprovedAt is set when a Vibe session's plan is approved (VB-2's
	// approval route writes it; the turn route refuses build turns while it
	// is NULL). Always NULL for code/chat/force sessions.
	PlanApprovedAt *string
	// ModelRolesJSON is the nullable per-session model-role map (Phase 9
	// MR-1). NULL means roles are off; legacy sessions keep NULL.
	ModelRolesJSON *string
}

const sessionCols = `id, workspace_id, kind, force_run_id, force_role, branch_name, worktree_path,
	provider_id, title, model_id, mode, reasoning_effort, permission_mode, total_tokens,
	total_cost_usd, last_activity_at, created_at, updated_at, deleted_at, parent_session_id,
	compacted_at, plan_approved_at, model_roles_json`

func scanSession(row interface{ Scan(...any) error }) (*Session, error) {
	var s Session
	var ws, forceRun, forceRole, branch, worktree, prov, deleted, parent, compacted, planApproved, modelRoles sql.NullString
	if err := row.Scan(&s.ID, &ws, &s.Kind, &forceRun, &forceRole, &branch, &worktree, &prov,
		&s.Title, &s.ModelID, &s.Mode, &s.ReasoningEffort, &s.PermissionMode, &s.TotalTokens,
		&s.TotalCostUSD, &s.LastActivityAt, &s.CreatedAt, &s.UpdatedAt, &deleted, &parent,
		&compacted, &planApproved, &modelRoles); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	s.WorkspaceID = fromNullString(ws)
	s.ForceRunID = fromNullString(forceRun)
	s.ForceRole = fromNullString(forceRole)
	s.BranchName = fromNullString(branch)
	s.WorktreePath = fromNullString(worktree)
	s.ProviderID = fromNullString(prov)
	s.DeletedAt = fromNullString(deleted)
	s.ParentSessionID = fromNullString(parent)
	s.CompactedAt = fromNullString(compacted)
	s.PlanApprovedAt = fromNullString(planApproved)
	s.ModelRolesJSON = fromNullString(modelRoles)
	return &s, nil
}

func (q *Queries) CreateSession(ctx context.Context, s *Session) error {
	now := nowUTC()
	if s.CreatedAt == "" {
		s.CreatedAt = now
	}
	if s.UpdatedAt == "" {
		s.UpdatedAt = now
	}
	if s.LastActivityAt == "" {
		s.LastActivityAt = now
	}
	if s.Kind == "" {
		s.Kind = "code"
	}
	if s.Title == "" {
		s.Title = "New session"
	}
	if s.Mode == "" {
		s.Mode = "build"
	}
	if s.ReasoningEffort == "" {
		s.ReasoningEffort = "max"
	}
	if s.PermissionMode == "" {
		s.PermissionMode = "folder_jail"
	}
	_, err := q.db.ExecContext(ctx, `
		INSERT INTO sessions (id, workspace_id, kind, force_run_id, force_role, branch_name,
			worktree_path, provider_id, title, model_id, mode, reasoning_effort, permission_mode,
			total_tokens, total_cost_usd, last_activity_at, created_at, updated_at,
			parent_session_id, compacted_at, plan_approved_at, model_roles_json)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, nullString(s.WorkspaceID), s.Kind, nullString(s.ForceRunID), nullString(s.ForceRole),
		nullString(s.BranchName), nullString(s.WorktreePath), nullString(s.ProviderID), s.Title,
		s.ModelID, s.Mode, s.ReasoningEffort, s.PermissionMode, s.TotalTokens, s.TotalCostUSD,
		s.LastActivityAt, s.CreatedAt, s.UpdatedAt, nullString(s.ParentSessionID),
		nullString(s.CompactedAt), nullString(s.PlanApprovedAt), nullString(s.ModelRolesJSON))
	return err
}

func (q *Queries) GetSession(ctx context.Context, id string) (*Session, error) {
	row := q.db.QueryRowContext(ctx,
		`SELECT `+sessionCols+` FROM sessions WHERE id = ? AND deleted_at IS NULL`, id)
	return scanSession(row)
}

// SessionFilter narrows ListSessions.
type SessionFilter struct {
	WorkspaceID string
	Kind        string
	Search      string
}

// ListSessions returns active sessions ordered by last_activity_at DESC with
// cursor paging, filtered by workspace, kind and title substring.
func (q *Queries) ListSessions(ctx context.Context, params ListParams, filter SessionFilter) ([]Session, *string, error) {
	limit := params.limit()
	var where []string
	var args []any
	where = append(where, "deleted_at IS NULL")
	if filter.WorkspaceID != "" {
		where = append(where, "workspace_id = ?")
		args = append(args, filter.WorkspaceID)
	}
	if filter.Kind != "" {
		where = append(where, "kind = ?")
		args = append(args, filter.Kind)
	}
	if s := strings.TrimSpace(filter.Search); s != "" {
		where = append(where, "title LIKE ? ESCAPE '\\'")
		args = append(args, likePattern(s))
	}
	if params.Cursor != "" {
		key, id, cerr := decodeCursor(params.Cursor)
		if cerr != nil {
			return nil, nil, cerr
		}
		where = append(where, "(last_activity_at < ? OR (last_activity_at = ? AND id < ?))")
		args = append(args, key, key, id)
	}
	query := `SELECT ` + sessionCols + ` FROM sessions WHERE ` + strings.Join(where, " AND ") +
		` ORDER BY last_activity_at DESC, id DESC LIMIT ?`
	args = append(args, limit+1)
	rows, err := q.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	return collectPage(rows, scanSession, limit, func(s *Session) string { return s.LastActivityAt }, func(s *Session) string { return s.ID })
}

func (q *Queries) UpdateSession(ctx context.Context, s *Session) error {
	now := nowUTC()
	s.UpdatedAt = now
	if s.LastActivityAt == "" {
		s.LastActivityAt = now
	}
	res, err := q.db.ExecContext(ctx, `
		UPDATE sessions SET workspace_id = ?, kind = ?, force_run_id = ?, force_role = ?,
			branch_name = ?, worktree_path = ?, provider_id = ?, title = ?, model_id = ?,
			mode = ?, reasoning_effort = ?, permission_mode = ?, total_tokens = ?, total_cost_usd = ?,
			last_activity_at = ?, updated_at = ?, parent_session_id = ?, compacted_at = ?,
			plan_approved_at = ?, model_roles_json = ?
		WHERE id = ? AND deleted_at IS NULL`,
		nullString(s.WorkspaceID), s.Kind, nullString(s.ForceRunID), nullString(s.ForceRole),
		nullString(s.BranchName), nullString(s.WorktreePath), nullString(s.ProviderID), s.Title,
		s.ModelID, s.Mode, s.ReasoningEffort, s.PermissionMode, s.TotalTokens, s.TotalCostUSD,
		s.LastActivityAt, s.UpdatedAt, nullString(s.ParentSessionID), nullString(s.CompactedAt),
		nullString(s.PlanApprovedAt), nullString(s.ModelRolesJSON), s.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SoftDeleteSession marks one session deleted.
func (q *Queries) SoftDeleteSession(ctx context.Context, id string) (string, error) {
	now := nowUTC()
	res, err := q.db.ExecContext(ctx,
		`UPDATE sessions SET deleted_at = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`,
		now, now, id)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrNotFound
	}
	return now, nil
}

// ---------------------------------------------------------------------------
// Messages
// ---------------------------------------------------------------------------

type Message struct {
	ID        string
	SessionID string
	RunID     *string
	Role      string
	Content   string
	PartsJSON *string
	CreatedAt string
	UpdatedAt string
}

const messageCols = `id, session_id, run_id, role, content, parts_json, created_at, updated_at`

func scanMessage(row interface{ Scan(...any) error }) (*Message, error) {
	var m Message
	var parts, runID sql.NullString
	if err := row.Scan(&m.ID, &m.SessionID, &runID, &m.Role, &m.Content, &parts, &m.CreatedAt, &m.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	m.RunID = fromNullString(runID)
	m.PartsJSON = fromNullString(parts)
	return &m, nil
}

func (q *Queries) InsertMessage(ctx context.Context, m *Message) error {
	now := nowUTC()
	if m.CreatedAt == "" {
		m.CreatedAt = now
	}
	if m.UpdatedAt == "" {
		m.UpdatedAt = now
	}
	_, err := q.db.ExecContext(ctx, `
		INSERT INTO messages (id, session_id, run_id, role, content, parts_json, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.SessionID, nullString(m.RunID), m.Role, m.Content, nullString(m.PartsJSON), m.CreatedAt, m.UpdatedAt)
	return err
}

// ListMessages returns a session's messages in chronological order with cursor
// paging (ascending by created_at).
func (q *Queries) ListMessages(ctx context.Context, sessionID string, params ListParams) ([]Message, *string, error) {
	limit := params.limit()
	var (
		rows *sql.Rows
		err  error
	)
	if params.Cursor == "" {
		rows, err = q.db.QueryContext(ctx,
			`SELECT `+messageCols+` FROM messages WHERE session_id = ?
			 ORDER BY created_at ASC, id ASC LIMIT ?`, sessionID, limit+1)
	} else {
		key, id, cerr := decodeCursor(params.Cursor)
		if cerr != nil {
			return nil, nil, cerr
		}
		rows, err = q.db.QueryContext(ctx,
			`SELECT `+messageCols+` FROM messages
			 WHERE session_id = ? AND (created_at > ? OR (created_at = ? AND id > ?))
			 ORDER BY created_at ASC, id ASC LIMIT ?`, sessionID, key, key, id, limit+1)
	}
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	return collectPage(rows, scanMessage, limit, func(m *Message) string { return m.CreatedAt }, func(m *Message) string { return m.ID })
}

// ---------------------------------------------------------------------------
// Full-text search (messages_fts, migration 015; docs/DATABASE.md §2.16)
// ---------------------------------------------------------------------------

// MessageSearchHit is one FTS5 match with its highlighted snippet.
type MessageSearchHit struct {
	MessageID    string
	SessionID    string
	SessionTitle string
	Snippet      string
	CreatedAt    string
	// score is the bm25 rank (lower is better); it drives relevance order and
	// keyset pagination.
	score float64
}

// SearchMessagesFilter narrows SearchMessages.
type SearchMessagesFilter struct {
	// SessionID limits the search to one session ("" = every active session).
	SessionID string
	// WorkspaceID limits the search to sessions of one workspace ("" = any).
	WorkspaceID string
}

// BuildFTSQuery turns a user query into a safe FTS5 MATCH expression: every
// run of letters/digits becomes a quoted prefix term, and terms are joined
// with implicit AND. FTS5 operators in the raw text (AND/OR/NOT/NEAR, quotes,
// colons, dashes, parens) are never interpreted. It returns "" when the query
// has no searchable term (e.g. only punctuation).
func BuildFTSQuery(raw string) string {
	var terms []string
	var b strings.Builder
	flush := func() {
		if b.Len() > 0 {
			terms = append(terms, `"`+b.String()+`"*`)
			b.Reset()
		}
	}
	for _, r := range raw {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Mc, r) {
			b.WriteRune(r)
			continue
		}
		flush()
	}
	flush()
	return strings.Join(terms, " ")
}

func scanSearchHit(row interface{ Scan(...any) error }) (*MessageSearchHit, error) {
	var h MessageSearchHit
	if err := row.Scan(&h.MessageID, &h.SessionID, &h.CreatedAt, &h.SessionTitle, &h.Snippet, &h.score); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &h, nil
}

// SearchMessages returns FTS5 matches for a MATCH expression (see
// BuildFTSQuery), best bm25 rank first, with cursor paging. Soft-deleted
// sessions are excluded. Snippets wrap matched terms in [ ].
func (q *Queries) SearchMessages(ctx context.Context, match string, filter SearchMessagesFilter, params ListParams) ([]MessageSearchHit, *string, error) {
	if strings.TrimSpace(match) == "" {
		return []MessageSearchHit{}, nil, nil
	}
	limit := params.limit()
	inner := `SELECT m.id AS message_id, m.session_id AS session_id, m.created_at AS created_at,
		s.title AS session_title,
		snippet(messages_fts, 0, '[', ']', '…', 12) AS snippet,
		bm25(messages_fts) AS score
	FROM messages_fts
	JOIN messages m ON m.rowid = messages_fts.rowid
	JOIN sessions s ON s.id = m.session_id
	WHERE messages_fts MATCH ? AND s.deleted_at IS NULL`
	args := []any{match}
	if filter.SessionID != "" {
		inner += " AND m.session_id = ?"
		args = append(args, filter.SessionID)
	}
	if filter.WorkspaceID != "" {
		inner += " AND s.workspace_id = ?"
		args = append(args, filter.WorkspaceID)
	}
	query := `SELECT message_id, session_id, created_at, session_title, snippet, score FROM (` + inner + `)`
	if params.Cursor != "" {
		key, id, cerr := decodeCursor(params.Cursor)
		if cerr != nil {
			return nil, nil, cerr
		}
		score, perr := strconv.ParseFloat(key, 64)
		if perr != nil {
			return nil, nil, ErrInvalidCursor
		}
		query += ` WHERE (score > ? OR (score = ? AND message_id > ?))`
		args = append(args, score, score, id)
	}
	query += ` ORDER BY score ASC, message_id ASC LIMIT ?`
	args = append(args, limit+1)
	rows, err := q.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	return collectPage(rows, scanSearchHit, limit,
		func(h *MessageSearchHit) string { return strconv.FormatFloat(h.score, 'g', -1, 64) },
		func(h *MessageSearchHit) string { return h.MessageID })
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

// collectPage turns limit+1 scanned rows into a page plus the next cursor.
func collectPage[T any](
	rows *sql.Rows,
	scan func(interface{ Scan(...any) error }) (*T, error),
	limit int,
	keyOf func(*T) string,
	idOf func(*T) string,
) ([]T, *string, error) {
	items := make([]T, 0, limit)
	var next *string
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, nil, err
		}
		if len(items) == limit {
			// Extra row: there is another page; the cursor points at the last
			// item already collected.
			last := items[limit-1]
			c := encodeCursor(keyOf(&last), idOf(&last))
			next = &c
			break
		}
		items = append(items, *item)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return items, next, nil
}

// likePattern escapes %, _ and \ for a LIKE ... ESCAPE '\' substring match.
func likePattern(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(s) + "%"
}

// ---------------------------------------------------------------------------
// Runs and tool calls
// ---------------------------------------------------------------------------

type RunRecord struct {
	ID                  string
	SessionID           string
	ForceRunID          *string
	ProviderID          *string
	ModelID             string
	Status              string
	InputTokens         int
	OutputTokens        int
	CacheReadTokens     int
	CacheCreationTokens int
	ContextTokens       *int
	ContextLimit        *int
	TokensPerSec        float64
	CostUSD             float64
	DurationMS          int
	ErrorCode           *string
	// Phase 9 MR-14 correction budget/state (parent turn rows; persists
	// remaining attempts and in-flight status across restarts).
	CorrectionLimit                int
	CorrectionsUsed                int
	CorrectionsRemaining           int
	CorrectionInFlight             bool
	CorrectionLastCandidateDigest  *string
	CorrectionLastFindingSignature *string
	CorrectionVerdict              *string
	CorrectionStopReason           *string
	CorrectionUpdatedAt            *string
	CreatedAt                      string
	UpdatedAt                      string
}

func (q *Queries) CreateRun(ctx context.Context, r *RunRecord) error {
	now := nowUTC()
	if r.CreatedAt == "" {
		r.CreatedAt = now
	}
	if r.UpdatedAt == "" {
		r.UpdatedAt = now
	}
	if r.Status == "" {
		r.Status = "running"
	}
	_, err := q.db.ExecContext(ctx, `
		INSERT INTO runs (id, session_id, force_run_id, provider_id, model_id, status, input_tokens,
			output_tokens, cache_read_tokens, cache_creation_tokens, context_tokens, context_limit, tokens_per_sec, cost_usd,
			duration_ms, error_code, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.SessionID, nullString(r.ForceRunID), nullString(r.ProviderID), r.ModelID, r.Status,
		r.InputTokens, r.OutputTokens, r.CacheReadTokens, r.CacheCreationTokens, r.ContextTokens, r.ContextLimit,
		r.TokensPerSec, r.CostUSD, r.DurationMS, nullString(r.ErrorCode), r.CreatedAt, r.UpdatedAt)
	return err
}

// FinishRun writes the terminal state and telemetry for a run.
func (q *Queries) FinishRun(ctx context.Context, r *RunRecord) error {
	r.UpdatedAt = nowUTC()
	_, err := q.db.ExecContext(ctx, `
		UPDATE runs SET status = ?, input_tokens = ?, output_tokens = ?, cache_read_tokens = ?,
			cache_creation_tokens = ?, context_tokens = ?, context_limit = ?, tokens_per_sec = ?, cost_usd = ?, duration_ms = ?,
			error_code = ?, updated_at = ?
		WHERE id = ?`,
		r.Status, r.InputTokens, r.OutputTokens, r.CacheReadTokens, r.CacheCreationTokens, r.ContextTokens, r.ContextLimit,
		r.TokensPerSec, r.CostUSD, r.DurationMS, nullString(r.ErrorCode), r.UpdatedAt, r.ID)
	return err
}

const runCols = `id, session_id, force_run_id, provider_id, model_id, status, input_tokens,
	output_tokens, cache_read_tokens, cache_creation_tokens, context_tokens, context_limit, tokens_per_sec, cost_usd,
	duration_ms, error_code, created_at, updated_at, correction_limit, corrections_used,
	corrections_remaining, correction_in_flight, correction_last_candidate_digest,
	correction_last_finding_signature, correction_verdict, correction_stop_reason,
	correction_updated_at`

func scanRun(row interface{ Scan(...any) error }) (*RunRecord, error) {
	var r RunRecord
	var forceRun, prov, ctxTokens, ctxLimit, errCode sql.NullString
	var inFlight int
	var lastDigest, lastSignature, verdict, stopReason, correctionUpdated sql.NullString
	if err := row.Scan(&r.ID, &r.SessionID, &forceRun, &prov, &r.ModelID, &r.Status, &r.InputTokens,
		&r.OutputTokens, &r.CacheReadTokens, &r.CacheCreationTokens, &ctxTokens, &ctxLimit, &r.TokensPerSec, &r.CostUSD,
		&r.DurationMS, &errCode, &r.CreatedAt, &r.UpdatedAt, &r.CorrectionLimit, &r.CorrectionsUsed,
		&r.CorrectionsRemaining, &inFlight, &lastDigest, &lastSignature, &verdict, &stopReason, &correctionUpdated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	r.ForceRunID = fromNullString(forceRun)
	r.ProviderID = fromNullString(prov)
	r.ErrorCode = fromNullString(errCode)
	r.CorrectionInFlight = inFlight != 0
	r.CorrectionLastCandidateDigest = fromNullString(lastDigest)
	r.CorrectionLastFindingSignature = fromNullString(lastSignature)
	r.CorrectionVerdict = fromNullString(verdict)
	r.CorrectionStopReason = fromNullString(stopReason)
	r.CorrectionUpdatedAt = fromNullString(correctionUpdated)
	if ctxTokens.Valid {
		var n int
		_, _ = fmt.Sscanf(ctxTokens.String, "%d", &n)
		r.ContextTokens = &n
	}
	if ctxLimit.Valid {
		var n int
		_, _ = fmt.Sscanf(ctxLimit.String, "%d", &n)
		r.ContextLimit = &n
	}
	return &r, nil
}

func (q *Queries) GetRun(ctx context.Context, id string) (*RunRecord, error) {
	row := q.db.QueryRowContext(ctx, `SELECT `+runCols+` FROM runs WHERE id = ?`, id)
	return scanRun(row)
}

// ListRuns returns a session's runs newest-first (docs/API.md §6.7).
func (q *Queries) ListRuns(ctx context.Context, sessionID string, params ListParams) ([]RunRecord, *string, error) {
	limit := params.limit()
	var (
		rows *sql.Rows
		err  error
	)
	if params.Cursor == "" {
		rows, err = q.db.QueryContext(ctx,
			`SELECT `+runCols+` FROM runs WHERE session_id = ?
			 ORDER BY created_at DESC, id DESC LIMIT ?`, sessionID, limit+1)
	} else {
		key, id, cerr := decodeCursor(params.Cursor)
		if cerr != nil {
			return nil, nil, cerr
		}
		rows, err = q.db.QueryContext(ctx,
			`SELECT `+runCols+` FROM runs
			 WHERE session_id = ? AND (created_at < ? OR (created_at = ? AND id < ?))
			 ORDER BY created_at DESC, id DESC LIMIT ?`, sessionID, key, key, id, limit+1)
	}
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	return collectPage(rows, scanRun, limit, func(r *RunRecord) string { return r.CreatedAt }, func(r *RunRecord) string { return r.ID })
}

// RunCorrectionState is the persisted correction budget/state for one parent
// run (Phase 9 MR-14). Used and Remaining count shared correction rounds
// across all workers of that parent turn.
type RunCorrectionState struct {
	ParentRunID          string
	Limit                int
	Used                 int
	Remaining            int
	InFlight             bool
	LastCandidateDigest  string
	LastFindingSignature string
	Verdict              string
	StopReason           string
	UpdatedAt            string
}

const runCorrectionCols = `id, correction_limit, corrections_used, corrections_remaining,
	correction_in_flight, correction_last_candidate_digest, correction_last_finding_signature,
	correction_verdict, correction_stop_reason, correction_updated_at`

func scanRunCorrection(row interface{ Scan(...any) error }) (*RunCorrectionState, error) {
	var st RunCorrectionState
	var inFlight int
	var lastDigest, lastSig, verdict, stopReason, updated sql.NullString
	if err := row.Scan(&st.ParentRunID, &st.Limit, &st.Used, &st.Remaining, &inFlight,
		&lastDigest, &lastSig, &verdict, &stopReason, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	st.InFlight = inFlight != 0
	st.LastCandidateDigest = derefNullString(lastDigest)
	st.LastFindingSignature = derefNullString(lastSig)
	st.Verdict = derefNullString(verdict)
	st.StopReason = derefNullString(stopReason)
	st.UpdatedAt = derefNullString(updated)
	return &st, nil
}

func derefNullString(v sql.NullString) string {
	if !v.Valid {
		return ""
	}
	return v.String
}

// GetRunCorrectionState returns the correction state for a parent run.
func (q *Queries) GetRunCorrectionState(ctx context.Context, runID string) (*RunCorrectionState, error) {
	row := q.db.QueryRowContext(ctx, `SELECT `+runCorrectionCols+` FROM runs WHERE id = ?`, runID)
	return scanRunCorrection(row)
}

// EnsureRunCorrectionState initializes the correction budget once for a
// parent turn. Re-running it after restart returns the existing state and
// never refills remaining attempts. Limit is clamped to 0–2.
func (q *Queries) EnsureRunCorrectionState(ctx context.Context, runID string, limit int) (*RunCorrectionState, error) {
	if limit < 0 {
		limit = 0
	}
	if limit > 2 {
		limit = 2
	}
	now := nowUTC()
	if _, err := q.db.ExecContext(ctx, `
		UPDATE runs SET correction_limit = ?, corrections_used = 0, corrections_remaining = ?,
			correction_in_flight = 0, correction_last_candidate_digest = NULL,
			correction_last_finding_signature = NULL, correction_verdict = NULL,
			correction_stop_reason = NULL, correction_updated_at = ?
		WHERE id = ? AND correction_updated_at IS NULL`,
		limit, limit, now, runID); err != nil {
		return nil, err
	}
	return q.GetRunCorrectionState(ctx, runID)
}

// ReserveRunCorrection atomically reserves one shared correction round before
// dispatch. It fails (false) when no attempts remain, the state is stopped, or
// another round is already in flight. Concurrent callers can never spend more
// than the configured limit.
func (q *Queries) ReserveRunCorrection(ctx context.Context, runID, candidateDigest, findingSignature string) (*RunCorrectionState, bool, error) {
	now := nowUTC()
	res, err := q.db.ExecContext(ctx, `
		UPDATE runs SET corrections_used = corrections_used + 1,
			corrections_remaining = corrections_remaining - 1,
			correction_in_flight = 1,
			correction_last_candidate_digest = ?, correction_last_finding_signature = ?,
			correction_verdict = NULL,
			correction_stop_reason = NULL,
			correction_updated_at = ?
		WHERE id = ? AND correction_updated_at IS NOT NULL
			AND corrections_remaining > 0 AND correction_in_flight = 0
			AND (correction_stop_reason IS NULL OR correction_stop_reason = '')`,
		candidateDigest, findingSignature, now, runID)
	if err != nil {
		return nil, false, err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		state, gerr := q.GetRunCorrectionState(ctx, runID)
		if gerr != nil {
			return nil, false, gerr
		}
		return state, false, nil
	}
	state, err := q.GetRunCorrectionState(ctx, runID)
	if err != nil {
		return nil, false, err
	}
	return state, true, nil
}

// UpdateRunCorrectionState persists correction state fields (in-flight completion,
// verdict and stop reason) for restart-safe resumption.
func (q *Queries) UpdateRunCorrectionState(ctx context.Context, st *RunCorrectionState) error {
	if st == nil {
		return errors.New("nil correction state")
	}
	if st.Limit < 0 {
		st.Limit = 0
	}
	if st.Limit > 2 {
		st.Limit = 2
	}
	if st.Used < 0 {
		st.Used = 0
	}
	if st.Remaining < 0 {
		st.Remaining = 0
	}
	now := nowUTC()
	st.UpdatedAt = now
	res, err := q.db.ExecContext(ctx, `
		UPDATE runs SET correction_limit = ?, corrections_used = ?, corrections_remaining = ?,
			correction_in_flight = ?, correction_last_candidate_digest = ?,
			correction_last_finding_signature = ?, correction_verdict = ?, correction_stop_reason = ?,
			correction_updated_at = ?
		WHERE id = ?`,
		st.Limit, st.Used, st.Remaining, boolToInt(st.InFlight),
		nullString(stringPtrOrNil(st.LastCandidateDigest)), nullString(stringPtrOrNil(st.LastFindingSignature)),
		nullString(stringPtrOrNil(st.Verdict)), nullString(stringPtrOrNil(st.StopReason)),
		now, st.ParentRunID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func stringPtrOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// ReportRecord is one persisted final report for human review (Phase 9
// MR-16). PayloadJSON is the shared report contract; the remaining columns
// carry the candidate/selection binding and review state needed for reopening
// and stale-action rejection.
type ReportRecord struct {
	ID               string
	SessionID        *string
	RunID            *string
	ForceRunID       *string
	WorkspaceID      *string
	Kind             string
	Status           string
	CandidateDigest  string
	SelectionDigest  string
	SnapshotID       string
	ForceWorkerIDsJS string
	BriefVersion     int
	ObjectiveHash    string
	CriteriaDigest   string
	PayloadJSON      string
	ReviewStatus     string
	ReviewNote       string
	ReviewedAt       string
	Stale            bool
	StaleReason      string
	CreatedAt        string
	UpdatedAt        string
}

const reportCols = `id, session_id, run_id, force_run_id, workspace_id, kind, status,
	candidate_digest, selection_digest, snapshot_id, force_worker_ids_json, brief_version,
	objective_hash, criteria_digest, payload_json, review_status, review_note, reviewed_at,
	stale, stale_reason, created_at, updated_at`

func scanReport(row interface{ Scan(...any) error }) (*ReportRecord, error) {
	var r ReportRecord
	var session, run, forceRun, workspace sql.NullString
	var stale int
	if err := row.Scan(&r.ID, &session, &run, &forceRun, &workspace, &r.Kind, &r.Status,
		&r.CandidateDigest, &r.SelectionDigest, &r.SnapshotID, &r.ForceWorkerIDsJS, &r.BriefVersion,
		&r.ObjectiveHash, &r.CriteriaDigest, &r.PayloadJSON, &r.ReviewStatus, &r.ReviewNote,
		&r.ReviewedAt, &stale, &r.StaleReason, &r.CreatedAt, &r.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	r.SessionID = fromNullString(session)
	r.RunID = fromNullString(run)
	r.ForceRunID = fromNullString(forceRun)
	r.WorkspaceID = fromNullString(workspace)
	r.Stale = stale != 0
	return &r, nil
}

// CreateReport inserts one persisted report row.
func (q *Queries) CreateReport(ctx context.Context, r *ReportRecord) error {
	now := nowUTC()
	if r.CreatedAt == "" {
		r.CreatedAt = now
	}
	if r.UpdatedAt == "" {
		r.UpdatedAt = now
	}
	if r.Kind == "" {
		r.Kind = "code"
	}
	if r.ReviewStatus == "" {
		r.ReviewStatus = "pending"
	}
	if r.ForceWorkerIDsJS == "" {
		r.ForceWorkerIDsJS = "[]"
	}
	_, err := q.db.ExecContext(ctx, `
		INSERT INTO reports (id, session_id, run_id, force_run_id, workspace_id, kind, status,
			candidate_digest, selection_digest, snapshot_id, force_worker_ids_json, brief_version,
			objective_hash, criteria_digest, payload_json, review_status, review_note, reviewed_at,
			stale, stale_reason, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, nullString(r.SessionID), nullString(r.RunID), nullString(r.ForceRunID),
		nullString(r.WorkspaceID), r.Kind, r.Status, r.CandidateDigest, r.SelectionDigest,
		r.SnapshotID, r.ForceWorkerIDsJS, r.BriefVersion, r.ObjectiveHash, r.CriteriaDigest,
		r.PayloadJSON, r.ReviewStatus, r.ReviewNote, r.ReviewedAt, boolToInt(r.Stale),
		r.StaleReason, r.CreatedAt, r.UpdatedAt)
	return err
}

// GetReport returns one report by id.
func (q *Queries) GetReport(ctx context.Context, id string) (*ReportRecord, error) {
	row := q.db.QueryRowContext(ctx, `SELECT `+reportCols+` FROM reports WHERE id = ?`, id)
	return scanReport(row)
}

// UpdateReportState persists the canonical payload plus review/stale fields.
func (q *Queries) UpdateReportState(ctx context.Context, r *ReportRecord) error {
	r.UpdatedAt = nowUTC()
	res, err := q.db.ExecContext(ctx, `
		UPDATE reports SET status = ?, candidate_digest = ?, selection_digest = ?, snapshot_id = ?,
			force_worker_ids_json = ?, brief_version = ?, objective_hash = ?, criteria_digest = ?,
			payload_json = ?, review_status = ?, review_note = ?, reviewed_at = ?, stale = ?,
			stale_reason = ?, updated_at = ?
		WHERE id = ?`,
		r.Status, r.CandidateDigest, r.SelectionDigest, r.SnapshotID, r.ForceWorkerIDsJS,
		r.BriefVersion, r.ObjectiveHash, r.CriteriaDigest, r.PayloadJSON, r.ReviewStatus,
		r.ReviewNote, r.ReviewedAt, boolToInt(r.Stale), r.StaleReason, r.UpdatedAt, r.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ListReportsBySession returns a session's reports newest-first (bounded).
func (q *Queries) ListReportsBySession(ctx context.Context, sessionID string, limit int) ([]ReportRecord, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := q.db.QueryContext(ctx,
		`SELECT `+reportCols+` FROM reports WHERE session_id = ? ORDER BY created_at DESC, id DESC LIMIT ?`,
		sessionID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectReports(rows)
}

// ListReportsByForceRun returns a Force run's reports newest-first.
func (q *Queries) ListReportsByForceRun(ctx context.Context, forceRunID string, limit int) ([]ReportRecord, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := q.db.QueryContext(ctx,
		`SELECT `+reportCols+` FROM reports WHERE force_run_id = ? ORDER BY created_at DESC, id DESC LIMIT ?`,
		forceRunID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectReports(rows)
}

func collectReports(rows *sql.Rows) ([]ReportRecord, error) {
	out := make([]ReportRecord, 0)
	for rows.Next() {
		rec, err := scanReport(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *rec)
	}
	return out, rows.Err()
}

// ListModelCallsByParentRun returns the model calls of one parent turn.
func (q *Queries) ListModelCallsByParentRun(ctx context.Context, parentRunID string) ([]ModelCallRecord, error) {
	rows, err := q.db.QueryContext(ctx,
		`SELECT `+modelCallCols+` FROM model_calls WHERE parent_run_id = ?
		 ORDER BY created_at ASC, id ASC`, parentRunID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectModelCalls(rows)
}

// ListModelCallsByForceRun returns every model call recorded by a Force run's
// member turns (joined through runs.force_run_id).
func (q *Queries) ListModelCallsByForceRun(ctx context.Context, forceRunID string) ([]ModelCallRecord, error) {
	rows, err := q.db.QueryContext(ctx,
		`SELECT mc.id, mc.session_id, mc.parent_run_id, mc.role, mc.attempt, mc.provider_id,
		        mc.model_id, mc.status, mc.input_tokens, mc.output_tokens, mc.cache_read_tokens,
		        mc.cache_creation_tokens, mc.cost_usd, mc.fallback_of_call_id, mc.created_at, mc.updated_at
		 FROM model_calls mc JOIN runs r ON r.id = mc.parent_run_id
		 WHERE r.force_run_id = ? ORDER BY mc.created_at ASC, mc.id ASC`, forceRunID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectModelCalls(rows)
}

func collectModelCalls(rows *sql.Rows) ([]ModelCallRecord, error) {
	out := make([]ModelCallRecord, 0)
	for rows.Next() {
		rec, err := scanModelCall(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *rec)
	}
	return out, rows.Err()
}

// ToolCallRecord is one audited tool invocation.
type ToolCallRecord struct {
	ID             string
	RunID          string
	ToolName       string
	ArgsJSON       string
	Status         string
	ApprovalStatus string
	SandboxLayer   *string
	ExitCode       *int
	OutputPreview  *string
	DurationMS     int
	CreatedAt      string
	UpdatedAt      string
}

func (q *Queries) CreateToolCall(ctx context.Context, t *ToolCallRecord) error {
	now := nowUTC()
	if t.CreatedAt == "" {
		t.CreatedAt = now
	}
	if t.UpdatedAt == "" {
		t.UpdatedAt = now
	}
	if t.Status == "" {
		t.Status = "running"
	}
	if t.ApprovalStatus == "" {
		t.ApprovalStatus = "not_required"
	}
	_, err := q.db.ExecContext(ctx, `
		INSERT INTO tool_calls (id, run_id, tool_name, args_json, status, approval_status, sandbox_layer,
			exit_code, output_preview, duration_ms, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.RunID, t.ToolName, t.ArgsJSON, t.Status, t.ApprovalStatus, nullString(t.SandboxLayer),
		t.ExitCode, nullString(t.OutputPreview), t.DurationMS, t.CreatedAt, t.UpdatedAt)
	return err
}

func (q *Queries) FinishToolCall(ctx context.Context, t *ToolCallRecord) error {
	t.UpdatedAt = nowUTC()
	_, err := q.db.ExecContext(ctx, `
		UPDATE tool_calls SET status = ?, approval_status = ?, sandbox_layer = ?, exit_code = ?,
			output_preview = ?, duration_ms = ?, updated_at = ?
		WHERE id = ?`,
		t.Status, t.ApprovalStatus, nullString(t.SandboxLayer), t.ExitCode, nullString(t.OutputPreview),
		t.DurationMS, t.UpdatedAt, t.ID)
	return err
}

// ListToolCalls returns a run's tool calls in chronological order.
func (q *Queries) ListToolCalls(ctx context.Context, runID string) ([]ToolCallRecord, error) {
	rows, err := q.db.QueryContext(ctx, `
		SELECT id, run_id, tool_name, args_json, status, approval_status, sandbox_layer, exit_code,
			output_preview, duration_ms, created_at, updated_at
		FROM tool_calls WHERE run_id = ? ORDER BY created_at ASC, id ASC`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ToolCallRecord
	for rows.Next() {
		var t ToolCallRecord
		var layer, preview sql.NullString
		var exitCode sql.NullInt64
		if err := rows.Scan(&t.ID, &t.RunID, &t.ToolName, &t.ArgsJSON, &t.Status, &t.ApprovalStatus,
			&layer, &exitCode, &preview, &t.DurationMS, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, err
		}
		t.SandboxLayer = fromNullString(layer)
		t.OutputPreview = fromNullString(preview)
		if exitCode.Valid {
			v := int(exitCode.Int64)
			t.ExitCode = &v
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ApprovalGrant is one session-scoped "remember for session" approval
// (docs/DATABASE.md §2.7). Only allow grants are persisted.
type ApprovalGrant struct {
	ID              string
	SessionID       string
	ToolName        string
	ResourcePattern string
	Effect          string
	CreatedAt       string
	UpdatedAt       string
}

const approvalGrantCols = `id, session_id, tool_name, resource_pattern, effect, created_at, updated_at`

func scanApprovalGrant(row interface{ Scan(...any) error }) (*ApprovalGrant, error) {
	var g ApprovalGrant
	if err := row.Scan(&g.ID, &g.SessionID, &g.ToolName, &g.ResourcePattern, &g.Effect, &g.CreatedAt, &g.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &g, nil
}

// EnsureApprovalGrant returns the existing allow grant for
// (session, tool, pattern) or creates one. The unique index guarantees a
// single row per pattern.
func (q *Queries) EnsureApprovalGrant(ctx context.Context, sessionID, toolName, pattern string) (*ApprovalGrant, error) {
	existing, err := scanApprovalGrant(q.db.QueryRowContext(ctx,
		`SELECT `+approvalGrantCols+` FROM approval_grants WHERE session_id = ? AND tool_name = ? AND resource_pattern = ?`,
		sessionID, toolName, pattern))
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	now := nowUTC()
	g := &ApprovalGrant{
		ID:              "gr_" + randomHex(12),
		SessionID:       sessionID,
		ToolName:        toolName,
		ResourcePattern: pattern,
		Effect:          "allow",
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	_, err = q.db.ExecContext(ctx, `
		INSERT INTO approval_grants (id, session_id, tool_name, resource_pattern, effect, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		g.ID, g.SessionID, g.ToolName, g.ResourcePattern, g.Effect, g.CreatedAt, g.UpdatedAt)
	if err != nil {
		// A concurrent request may have created the same grant; return it.
		if again, rerr := scanApprovalGrant(q.db.QueryRowContext(ctx,
			`SELECT `+approvalGrantCols+` FROM approval_grants WHERE session_id = ? AND tool_name = ? AND resource_pattern = ?`,
			sessionID, toolName, pattern)); rerr == nil {
			return again, nil
		}
		return nil, err
	}
	return g, nil
}

// ListApprovalGrants returns a session's grants in creation order.
func (q *Queries) ListApprovalGrants(ctx context.Context, sessionID string) ([]ApprovalGrant, error) {
	rows, err := q.db.QueryContext(ctx,
		`SELECT `+approvalGrantCols+` FROM approval_grants WHERE session_id = ? ORDER BY created_at ASC, id ASC`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ApprovalGrant
	for rows.Next() {
		var g ApprovalGrant
		if err := rows.Scan(&g.ID, &g.SessionID, &g.ToolName, &g.ResourcePattern, &g.Effect, &g.CreatedAt, &g.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// DeleteApprovalGrant removes one grant of a session; it reports whether a row
// was deleted.
func (q *Queries) DeleteApprovalGrant(ctx context.Context, sessionID, grantID string) (bool, error) {
	res, err := q.db.ExecContext(ctx, `DELETE FROM approval_grants WHERE id = ? AND session_id = ?`, grantID, sessionID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// randomHex returns n random bytes as lowercase hex (or a time-based fallback
// when the OS entropy source is unavailable).
func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

// TurnSnapshot is one per-turn git snapshot (docs/DATABASE.md §2.10). It
// records the pre-turn working tree (snapshot_ref, a stash-style commit) and
// index, so a turn can be reverted and its diff reviewed.
type TurnSnapshot struct {
	Label, Kind, Scope string
	ID                 string
	WorkspaceID        string
	SessionID          string
	RunID              *string
	SnapshotRef        string
	BaseHead           string
	RevertedAt         *string
	CreatedAt          string
	UpdatedAt          string
}

const turnSnapshotCols = `id, workspace_id, session_id, run_id, snapshot_ref, base_head, reverted_at, created_at, updated_at, label, kind, scope`

func scanTurnSnapshot(row interface{ Scan(...any) error }) (*TurnSnapshot, error) {
	var t TurnSnapshot
	var runID, revertedAt sql.NullString
	if err := row.Scan(&t.ID, &t.WorkspaceID, &t.SessionID, &runID, &t.SnapshotRef, &t.BaseHead, &revertedAt, &t.CreatedAt, &t.UpdatedAt, &t.Label, &t.Kind, &t.Scope); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	t.RunID = fromNullString(runID)
	t.RevertedAt = fromNullString(revertedAt)
	return &t, nil
}

// CreateTurnSnapshot inserts a snapshot row, assigning an ID and timestamps
// when the caller left them empty.
func (q *Queries) CreateTurnSnapshot(ctx context.Context, t *TurnSnapshot) error {
	now := nowUTC()
	if t.ID == "" {
		t.ID = "ts_" + randomHex(12)
	}
	if t.CreatedAt == "" {
		t.CreatedAt = now
	}
	if t.UpdatedAt == "" {
		t.UpdatedAt = t.CreatedAt
	}
	if t.Label == "" {
		t.Label = "Before turn"
	}
	if t.Kind == "" {
		t.Kind = "auto"
	}
	if t.Scope == "" {
		t.Scope = "turn"
	}
	var runID any
	if t.RunID != nil {
		runID = *t.RunID
	}
	_, err := q.db.ExecContext(ctx, `
		INSERT INTO turn_snapshots (id, workspace_id, session_id, run_id, snapshot_ref, base_head, reverted_at, created_at, updated_at, label, kind, scope)
		VALUES (?, ?, ?, ?, ?, ?, NULL, ?, ?, ?, ?, ?)`,
		t.ID, t.WorkspaceID, t.SessionID, runID, t.SnapshotRef, t.BaseHead, t.CreatedAt, t.UpdatedAt, t.Label, t.Kind, t.Scope)
	return err
}

// GetTurnSnapshot loads one snapshot by ID.
func (q *Queries) GetTurnSnapshot(ctx context.Context, id string) (*TurnSnapshot, error) {
	return scanTurnSnapshot(q.db.QueryRowContext(ctx,
		`SELECT `+turnSnapshotCols+` FROM turn_snapshots WHERE id = ?`, id))
}

// ListTurnSnapshots returns a session's snapshots, newest first.
func (q *Queries) ListTurnSnapshots(ctx context.Context, sessionID string) ([]TurnSnapshot, error) {
	return q.listSnapshots(ctx, "session_id = ? AND scope = 'turn'", sessionID)
}
func (q *Queries) WorkspaceCheckpoints(ctx context.Context, id string) ([]TurnSnapshot, error) {
	return q.listSnapshots(ctx, "workspace_id = ? AND scope <> 'worker'", id)
}
func (q *Queries) listSnapshots(ctx context.Context, filter, id string) ([]TurnSnapshot, error) {
	rows, err := q.db.QueryContext(ctx, `SELECT `+turnSnapshotCols+` FROM turn_snapshots WHERE `+filter+` ORDER BY created_at DESC, rowid DESC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TurnSnapshot
	for rows.Next() {
		t, err := scanTurnSnapshot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// MarkTurnSnapshotReverted stamps reverted_at on a snapshot row.
func (q *Queries) MarkTurnSnapshotReverted(ctx context.Context, id, revertedAt string) error {
	res, err := q.db.ExecContext(ctx,
		`UPDATE turn_snapshots SET reverted_at = ?, updated_at = ? WHERE id = ? AND reverted_at IS NULL`,
		revertedAt, revertedAt, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// HasNewerTurnSnapshot reports whether the workspace has a snapshot created
// after (createdAt, id) that has not been reverted — i.e. a later turn whose
// edits reverting this snapshot would silently discard.
func (q *Queries) HasNewerTurnSnapshot(ctx context.Context, workspaceID, createdAt, id string) (bool, error) {
	var exists int
	err := q.db.QueryRowContext(ctx, `
		SELECT 1 FROM turn_snapshots
		WHERE workspace_id = ? AND scope = 'turn' AND id <> ? AND reverted_at IS NULL
		  AND (created_at > ? OR (created_at = ? AND id > ?))
		LIMIT 1`, workspaceID, id, createdAt, createdAt, id).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// PullRequestRecord is one shipped branch/PR (docs/DATABASE.md §2.8). PRNumber
// and PRURL stay NULL while a pushed branch is waiting for its pull request.
type PullRequestRecord struct {
	ID          string
	WorkspaceID string
	SessionID   *string
	BranchName  string
	CommitSHA   string
	PRNumber    *int
	PRURL       *string
	SnapshotID  *string
	Title       string
	Status      string
	CreatedAt   string
	UpdatedAt   string
}

const pullRequestCols = `id, workspace_id, session_id, branch_name, commit_sha, pr_number, pr_url, snapshot_id, title, status, created_at, updated_at`

func scanPullRequest(row interface{ Scan(...any) error }) (*PullRequestRecord, error) {
	var p PullRequestRecord
	var sessionID sql.NullString
	var prNumber sql.NullInt64
	var prURL, snapshotID sql.NullString
	if err := row.Scan(&p.ID, &p.WorkspaceID, &sessionID, &p.BranchName, &p.CommitSHA, &prNumber, &prURL, &snapshotID, &p.Title, &p.Status, &p.CreatedAt, &p.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	p.SessionID = fromNullString(sessionID)
	if prNumber.Valid {
		n := int(prNumber.Int64)
		p.PRNumber = &n
	}
	p.PRURL = fromNullString(prURL)
	p.SnapshotID = fromNullString(snapshotID)
	return &p, nil
}

// CreatePullRequest inserts a pull_requests row, assigning an ID and
// timestamps when the caller left them empty.
func (q *Queries) CreatePullRequest(ctx context.Context, p *PullRequestRecord) error {
	now := nowUTC()
	if p.ID == "" {
		p.ID = "pr_" + randomHex(12)
	}
	if p.CreatedAt == "" {
		p.CreatedAt = now
	}
	if p.UpdatedAt == "" {
		p.UpdatedAt = p.CreatedAt
	}
	if p.Status == "" {
		p.Status = "open"
	}
	var sessionID, snapshotID, prURL any
	if p.SessionID != nil {
		sessionID = *p.SessionID
	}
	if p.SnapshotID != nil {
		snapshotID = *p.SnapshotID
	}
	if p.PRURL != nil {
		prURL = *p.PRURL
	}
	var prNumber any
	if p.PRNumber != nil {
		prNumber = *p.PRNumber
	}
	_, err := q.db.ExecContext(ctx, `
		INSERT INTO pull_requests (id, workspace_id, session_id, branch_name, commit_sha, pr_number, pr_url, snapshot_id, title, status, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.WorkspaceID, sessionID, p.BranchName, p.CommitSHA, prNumber, prURL, snapshotID, p.Title, p.Status, p.CreatedAt, p.UpdatedAt)
	return err
}

// UpdatePullRequestResult records the created pull request on a row.
func (q *Queries) UpdatePullRequestResult(ctx context.Context, id string, prNumber int, prURL, status string) error {
	now := nowUTC()
	res, err := q.db.ExecContext(ctx, `
		UPDATE pull_requests SET pr_number = ?, pr_url = ?, status = ?, updated_at = ? WHERE id = ?`,
		prNumber, prURL, status, now, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// GetPullRequest loads one pull_requests row by ID.
func (q *Queries) GetPullRequest(ctx context.Context, id string) (*PullRequestRecord, error) {
	return scanPullRequest(q.db.QueryRowContext(ctx, `SELECT `+pullRequestCols+` FROM pull_requests WHERE id = ?`, id))
}

// FindPullRequestBySnapshot returns the newest pull_requests row for a
// (workspace, reviewed snapshot) pair, or ErrNotFound.
func (q *Queries) FindPullRequestBySnapshot(ctx context.Context, workspaceID, snapshotID string) (*PullRequestRecord, error) {
	return scanPullRequest(q.db.QueryRowContext(ctx, `
		SELECT `+pullRequestCols+` FROM pull_requests
		WHERE workspace_id = ? AND snapshot_id = ?
		ORDER BY created_at DESC, id DESC LIMIT 1`, workspaceID, snapshotID))
}

// ListPullRequests returns a workspace's PR history newest first, optionally
// filtered by status, with cursor pagination.
func (q *Queries) ListPullRequests(ctx context.Context, workspaceID string, params ListParams, status string) ([]PullRequestRecord, *string, error) {
	limit := params.limit()
	where := `workspace_id = ?`
	args := []any{workspaceID}
	if status != "" {
		where += ` AND status = ?`
		args = append(args, status)
	}
	var rows *sql.Rows
	var err error
	if params.Cursor == "" {
		args = append(args, limit+1)
		rows, err = q.db.QueryContext(ctx,
			`SELECT `+pullRequestCols+` FROM pull_requests WHERE `+where+`
			 ORDER BY created_at DESC, id DESC LIMIT ?`, args...)
	} else {
		key, id, cerr := decodeCursor(params.Cursor)
		if cerr != nil {
			return nil, nil, cerr
		}
		args = append(args, key, key, id, limit+1)
		rows, err = q.db.QueryContext(ctx,
			`SELECT `+pullRequestCols+` FROM pull_requests WHERE `+where+`
			 AND (created_at < ? OR (created_at = ? AND id < ?))
			 ORDER BY created_at DESC, id DESC LIMIT ?`, args...)
	}
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	return collectPage(rows, scanPullRequest, limit, func(p *PullRequestRecord) string { return p.CreatedAt }, func(p *PullRequestRecord) string { return p.ID })
}

// AttachmentRecord is one uploaded attachment (docs/DATABASE.md §2.9).
type AttachmentRecord struct {
	ID           string
	SessionID    string
	WorkspaceID  *string
	OriginalName string
	MediaType    string
	SizeBytes    int
	Kind         string
	StorageKey   string
	DerivedJSON  *string
	Status       string
	CreatedAt    string
	UpdatedAt    string
}

const attachmentCols = `id, session_id, workspace_id, original_name, media_type, size_bytes, kind, storage_key, derived_json, status, created_at, updated_at`

func scanAttachment(row interface{ Scan(...any) error }) (*AttachmentRecord, error) {
	var a AttachmentRecord
	var workspaceID, derived sql.NullString
	if err := row.Scan(&a.ID, &a.SessionID, &workspaceID, &a.OriginalName, &a.MediaType, &a.SizeBytes, &a.Kind, &a.StorageKey, &derived, &a.Status, &a.CreatedAt, &a.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	a.WorkspaceID = fromNullString(workspaceID)
	a.DerivedJSON = fromNullString(derived)
	return &a, nil
}

// CreateAttachment inserts a new attachment row (status processing by default).
func (q *Queries) CreateAttachment(ctx context.Context, a *AttachmentRecord) error {
	now := nowUTC()
	if a.ID == "" {
		a.ID = "att_" + randomHex(12)
	}
	if a.Status == "" {
		a.Status = "processing"
	}
	if a.CreatedAt == "" {
		a.CreatedAt = now
	}
	if a.UpdatedAt == "" {
		a.UpdatedAt = a.CreatedAt
	}
	var workspaceID, derived any
	if a.WorkspaceID != nil {
		workspaceID = *a.WorkspaceID
	}
	if a.DerivedJSON != nil {
		derived = *a.DerivedJSON
	}
	_, err := q.db.ExecContext(ctx, `
		INSERT INTO attachments (id, session_id, workspace_id, original_name, media_type, size_bytes, kind, storage_key, derived_json, status, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.SessionID, workspaceID, a.OriginalName, a.MediaType, a.SizeBytes, a.Kind, a.StorageKey, derived, a.Status, a.CreatedAt, a.UpdatedAt)
	return err
}

// CreateAttachmentWithinQuota inserts one attachment row only when the session's
// existing stored bytes plus this file stay within maxBytes. The check and insert
// are one SQL statement, so concurrent uploads cannot overspend the quota.
func (q *Queries) CreateAttachmentWithinQuota(ctx context.Context, a *AttachmentRecord, maxBytes int64) (bool, error) {
	now := nowUTC()
	if a.ID == "" {
		a.ID = "att_" + randomHex(12)
	}
	if a.Status == "" {
		a.Status = "processing"
	}
	if a.CreatedAt == "" {
		a.CreatedAt = now
	}
	if a.UpdatedAt == "" {
		a.UpdatedAt = a.CreatedAt
	}
	var workspaceID, derived any
	if a.WorkspaceID != nil {
		workspaceID = *a.WorkspaceID
	}
	if a.DerivedJSON != nil {
		derived = *a.DerivedJSON
	}
	res, err := q.db.ExecContext(ctx, `
		INSERT INTO attachments (id, session_id, workspace_id, original_name, media_type, size_bytes, kind, storage_key, derived_json, status, created_at, updated_at)
		SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
		WHERE (SELECT COALESCE(SUM(size_bytes), 0) FROM attachments WHERE session_id = ?) + ? <= ?`,
		a.ID, a.SessionID, workspaceID, a.OriginalName, a.MediaType, a.SizeBytes, a.Kind, a.StorageKey, derived, a.Status, a.CreatedAt, a.UpdatedAt,
		a.SessionID, a.SizeBytes, maxBytes)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// GetAttachment loads one attachment row by ID.
func (q *Queries) GetAttachment(ctx context.Context, id string) (*AttachmentRecord, error) {
	return scanAttachment(q.db.QueryRowContext(ctx, `SELECT `+attachmentCols+` FROM attachments WHERE id = ?`, id))
}

// ListAttachments returns a session's attachments newest first with cursor pagination.
func (q *Queries) ListAttachments(ctx context.Context, sessionID string, params ListParams) ([]AttachmentRecord, *string, error) {
	limit := params.limit()
	var (
		rows *sql.Rows
		err  error
	)
	if params.Cursor == "" {
		rows, err = q.db.QueryContext(ctx,
			`SELECT `+attachmentCols+` FROM attachments WHERE session_id = ?
			 ORDER BY created_at DESC, id DESC LIMIT ?`, sessionID, limit+1)
	} else {
		key, id, cerr := decodeCursor(params.Cursor)
		if cerr != nil {
			return nil, nil, cerr
		}
		rows, err = q.db.QueryContext(ctx,
			`SELECT `+attachmentCols+` FROM attachments
			 WHERE session_id = ? AND (created_at < ? OR (created_at = ? AND id < ?))
			 ORDER BY created_at DESC, id DESC LIMIT ?`, sessionID, key, key, id, limit+1)
	}
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	return collectPage(rows, scanAttachment, limit, func(a *AttachmentRecord) string { return a.CreatedAt }, func(a *AttachmentRecord) string { return a.ID })
}

// MarkAttachmentReady records the processed media type, stored size and derived metadata.
func (q *Queries) MarkAttachmentReady(ctx context.Context, id, mediaType string, sizeBytes int, derivedJSON *string) error {
	var derived any
	if derivedJSON != nil {
		derived = *derivedJSON
	}
	res, err := q.db.ExecContext(ctx,
		`UPDATE attachments SET media_type = ?, size_bytes = ?, derived_json = ?, status = 'ready', updated_at = ? WHERE id = ?`,
		mediaType, sizeBytes, derived, nowUTC(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// MarkAttachmentFailed marks a processing attachment as failed.
func (q *Queries) MarkAttachmentFailed(ctx context.Context, id string) error {
	res, err := q.db.ExecContext(ctx,
		`UPDATE attachments SET status = 'failed', updated_at = ? WHERE id = ?`, nowUTC(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteAttachment removes an attachment row; it reports whether a row was deleted.
func (q *Queries) DeleteAttachment(ctx context.Context, id string) (bool, error) {
	res, err := q.db.ExecContext(ctx, `DELETE FROM attachments WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// SessionAttachmentBytes is the total stored size of a session's attachments.
func (q *Queries) SessionAttachmentBytes(ctx context.Context, sessionID string) (int64, error) {
	var total sql.NullInt64
	if err := q.db.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(size_bytes), 0) FROM attachments WHERE session_id = ?`, sessionID).Scan(&total); err != nil {
		return 0, err
	}
	return total.Int64, nil
}

// FailProcessingAttachments marks every attachment left in processing (a
// crashed upload) as failed; used by boot recovery.
func (q *Queries) FailProcessingAttachments(ctx context.Context) (int64, error) {
	res, err := q.db.ExecContext(ctx,
		`UPDATE attachments SET status = 'failed', updated_at = ? WHERE status = 'processing'`, nowUTC())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ListAttachmentsOlderThan returns ready attachments created before cutoff
// (candidates for the abandoned-upload sweep).
func (q *Queries) ListAttachmentsOlderThan(ctx context.Context, cutoff string) ([]AttachmentRecord, error) {
	rows, err := q.db.QueryContext(ctx,
		`SELECT `+attachmentCols+` FROM attachments WHERE status = 'ready' AND created_at < ? ORDER BY created_at ASC`, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AttachmentRecord
	for rows.Next() {
		var a AttachmentRecord
		var workspaceID, derived sql.NullString
		if err := rows.Scan(&a.ID, &a.SessionID, &workspaceID, &a.OriginalName, &a.MediaType, &a.SizeBytes, &a.Kind, &a.StorageKey, &derived, &a.Status, &a.CreatedAt, &a.UpdatedAt); err != nil {
			return nil, err
		}
		a.WorkspaceID = fromNullString(workspaceID)
		a.DerivedJSON = fromNullString(derived)
		out = append(out, a)
	}
	return out, rows.Err()
}

// AttachmentReferenced reports whether any message in the session mentions the
// attachment id in its parts_json (a data-attachment reference).
func (q *Queries) AttachmentReferenced(ctx context.Context, sessionID, attachmentID string) (bool, error) {
	var one int
	err := q.db.QueryRowContext(ctx,
		`SELECT 1 FROM messages WHERE session_id = ? AND parts_json IS NOT NULL AND parts_json LIKE ? LIMIT 1`,
		sessionID, "%"+attachmentID+"%").Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// GetSetting returns the raw JSON value of one app_settings key.
func (q *Queries) GetSetting(ctx context.Context, key string) (string, bool, error) {
	var value string
	err := q.db.QueryRowContext(ctx, `SELECT value_json FROM app_settings WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, true, nil
}

// SetSetting upserts one app_settings key with its JSON value.
func (q *Queries) SetSetting(ctx context.Context, key, valueJSON string) error {
	now := nowUTC()
	_, err := q.db.ExecContext(ctx, `
		INSERT INTO app_settings (key, value_json, created_at, updated_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value_json = excluded.value_json, updated_at = excluded.updated_at`,
		key, valueJSON, now, now)
	return err
}

// ListSettings returns every app_settings row as key → raw JSON value.
func (q *Queries) ListSettings(ctx context.Context) (map[string]string, error) {
	rows, err := q.db.QueryContext(ctx, `SELECT key, value_json FROM app_settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]string)
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, err
		}
		out[key] = value
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------------------
// Force runs, members, board and tasks (docs/DATABASE.md §2.11–2.14)
// ---------------------------------------------------------------------------

// ForceRun is one multi-agent Force run.
type ForceRun struct {
	ID                   string
	WorkspaceID          string
	CoordinatorSessionID *string
	Title                string
	Goal                 string
	Status               string
	WorkerCount          int
	MaxTurnsPerWorker    int
	WallClockSeconds     int
	TokenCeiling         int
	TokensUsed           int
	CostUSD              float64
	ErrorCode            *string
	// Verdict is the captain's verify_report verdict ("pass" | "fail"), or nil.
	Verdict    *string
	StartedAt  *string
	FinishedAt *string
	CreatedAt  string
	UpdatedAt  string
	DeletedAt  *string
}

const forceRunCols = `id, workspace_id, coordinator_session_id, title, goal, status, worker_count,
	max_turns_per_worker, wall_clock_seconds, token_ceiling, tokens_used, cost_usd, error_code,
	verdict, started_at, finished_at, created_at, updated_at, deleted_at`

func scanForceRun(row interface{ Scan(...any) error }) (*ForceRun, error) {
	var r ForceRun
	var coord, errCode, verdict, started, finished, deleted sql.NullString
	if err := row.Scan(&r.ID, &r.WorkspaceID, &coord, &r.Title, &r.Goal, &r.Status, &r.WorkerCount,
		&r.MaxTurnsPerWorker, &r.WallClockSeconds, &r.TokenCeiling, &r.TokensUsed, &r.CostUSD,
		&errCode, &verdict, &started, &finished, &r.CreatedAt, &r.UpdatedAt, &deleted); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	r.CoordinatorSessionID = fromNullString(coord)
	r.ErrorCode = fromNullString(errCode)
	r.Verdict = fromNullString(verdict)
	r.StartedAt = fromNullString(started)
	r.FinishedAt = fromNullString(finished)
	r.DeletedAt = fromNullString(deleted)
	return &r, nil
}

// CreateForceRun inserts a Force run, filling the documented defaults for
// status (planning), worker_count (3) and the budgets when left zero.
func (q *Queries) CreateForceRun(ctx context.Context, r *ForceRun) error {
	now := nowUTC()
	if r.CreatedAt == "" {
		r.CreatedAt = now
	}
	if r.UpdatedAt == "" {
		r.UpdatedAt = now
	}
	if r.Status == "" {
		r.Status = "planning"
	}
	if r.WorkerCount == 0 {
		r.WorkerCount = 3
	}
	if r.MaxTurnsPerWorker == 0 {
		r.MaxTurnsPerWorker = 20
	}
	if r.WallClockSeconds == 0 {
		r.WallClockSeconds = 1800
	}
	// TokenCeiling 0 is stored as-is: 0 = unlimited (Force runs are not
	// token-limited by the app).
	_, err := q.db.ExecContext(ctx, `
		INSERT INTO force_runs (id, workspace_id, coordinator_session_id, title, goal, status,
			worker_count, max_turns_per_worker, wall_clock_seconds, token_ceiling, tokens_used,
			cost_usd, error_code, started_at, finished_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.WorkspaceID, nullString(r.CoordinatorSessionID), r.Title, r.Goal, r.Status,
		r.WorkerCount, r.MaxTurnsPerWorker, r.WallClockSeconds, r.TokenCeiling, r.TokensUsed,
		r.CostUSD, nullString(r.ErrorCode), nullString(r.StartedAt), nullString(r.FinishedAt),
		r.CreatedAt, r.UpdatedAt)
	return err
}

func (q *Queries) GetForceRun(ctx context.Context, id string) (*ForceRun, error) {
	row := q.db.QueryRowContext(ctx,
		`SELECT `+forceRunCols+` FROM force_runs WHERE id = ? AND deleted_at IS NULL`, id)
	return scanForceRun(row)
}

// ForceRunFilter narrows ListForceRuns.
type ForceRunFilter struct {
	WorkspaceID string
	Status      string
}

// ListForceRuns returns active Force runs newest-first with cursor paging.
func (q *Queries) ListForceRuns(ctx context.Context, params ListParams, filter ForceRunFilter) ([]ForceRun, *string, error) {
	limit := params.limit()
	where := []string{"deleted_at IS NULL"}
	var args []any
	if filter.WorkspaceID != "" {
		where = append(where, "workspace_id = ?")
		args = append(args, filter.WorkspaceID)
	}
	if filter.Status != "" {
		where = append(where, "status = ?")
		args = append(args, filter.Status)
	}
	if params.Cursor != "" {
		key, id, cerr := decodeCursor(params.Cursor)
		if cerr != nil {
			return nil, nil, cerr
		}
		where = append(where, "(created_at < ? OR (created_at = ? AND id < ?))")
		args = append(args, key, key, id)
	}
	query := `SELECT ` + forceRunCols + ` FROM force_runs WHERE ` + strings.Join(where, " AND ") +
		` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, limit+1)
	rows, err := q.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	return collectPage(rows, scanForceRun, limit, func(r *ForceRun) string { return r.CreatedAt }, func(r *ForceRun) string { return r.ID })
}

// UpdateForceRun persists lifecycle, totals and timing fields of a run.
func (q *Queries) UpdateForceRun(ctx context.Context, r *ForceRun) error {
	r.UpdatedAt = nowUTC()
	res, err := q.db.ExecContext(ctx, `
		UPDATE force_runs SET coordinator_session_id = ?, title = ?, status = ?, worker_count = ?,
			max_turns_per_worker = ?, wall_clock_seconds = ?, token_ceiling = ?, tokens_used = ?,
			cost_usd = ?, error_code = ?, verdict = ?, started_at = ?, finished_at = ?, updated_at = ?
		WHERE id = ? AND deleted_at IS NULL`,
		nullString(r.CoordinatorSessionID), r.Title, r.Status, r.WorkerCount,
		r.MaxTurnsPerWorker, r.WallClockSeconds, r.TokenCeiling, r.TokensUsed, r.CostUSD,
		nullString(r.ErrorCode), nullString(r.Verdict), nullString(r.StartedAt), nullString(r.FinishedAt), r.UpdatedAt, r.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetForceRunVerdict records the captain's pass/fail verdict on a run and
// returns the update timestamp.
func (q *Queries) SetForceRunVerdict(ctx context.Context, id, verdict string) (string, error) {
	now := nowUTC()
	res, err := q.db.ExecContext(ctx,
		`UPDATE force_runs SET verdict = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`,
		verdict, now, id)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrNotFound
	}
	return now, nil
}

// AddForceRunUsage atomically adds a turn's tokens and cost to a run's totals.
func (q *Queries) AddForceRunUsage(ctx context.Context, id string, tokens int, costUSD float64) error {
	res, err := q.db.ExecContext(ctx, `
		UPDATE force_runs SET tokens_used = tokens_used + ?, cost_usd = cost_usd + ?, updated_at = ?
		WHERE id = ? AND deleted_at IS NULL`,
		tokens, costUSD, nowUTC(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SoftDeleteForceRun marks one Force run deleted (history hides it).
func (q *Queries) SoftDeleteForceRun(ctx context.Context, id string) (string, error) {
	now := nowUTC()
	res, err := q.db.ExecContext(ctx,
		`UPDATE force_runs SET deleted_at = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`,
		now, now, id)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrNotFound
	}
	return now, nil
}

// ForceMember is one participant (major, captain or private) in a Force run.
type ForceMember struct {
	ID           string
	ForceRunID   string
	SessionID    string
	Name         string
	Role         string
	Status       string
	BranchName   *string
	WorktreePath *string
	TokensUsed   int
	CostUSD      float64
	TurnsUsed    int
	ErrorCode    *string
	FinishedAt   *string
	CreatedAt    string
	UpdatedAt    string
}

const forceMemberCols = `id, force_run_id, session_id, name, role, status, branch_name,
	worktree_path, tokens_used, cost_usd, turns_used, error_code, finished_at, created_at, updated_at`

func scanForceMember(row interface{ Scan(...any) error }) (*ForceMember, error) {
	var m ForceMember
	var branch, worktree, errCode, finished sql.NullString
	if err := row.Scan(&m.ID, &m.ForceRunID, &m.SessionID, &m.Name, &m.Role, &m.Status, &branch,
		&worktree, &m.TokensUsed, &m.CostUSD, &m.TurnsUsed, &errCode, &finished, &m.CreatedAt,
		&m.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	m.BranchName = fromNullString(branch)
	m.WorktreePath = fromNullString(worktree)
	m.ErrorCode = fromNullString(errCode)
	m.FinishedAt = fromNullString(finished)
	return &m, nil
}

func (q *Queries) CreateForceMember(ctx context.Context, m *ForceMember) error {
	now := nowUTC()
	if m.CreatedAt == "" {
		m.CreatedAt = now
	}
	if m.UpdatedAt == "" {
		m.UpdatedAt = now
	}
	if m.Status == "" {
		m.Status = "idle"
	}
	_, err := q.db.ExecContext(ctx, `
		INSERT INTO force_members (id, force_run_id, session_id, name, role, status, branch_name,
			worktree_path, tokens_used, cost_usd, turns_used, error_code, finished_at, created_at,
			updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.ForceRunID, m.SessionID, m.Name, m.Role, m.Status, nullString(m.BranchName),
		nullString(m.WorktreePath), m.TokensUsed, m.CostUSD, m.TurnsUsed, nullString(m.ErrorCode),
		nullString(m.FinishedAt), m.CreatedAt, m.UpdatedAt)
	return err
}

func (q *Queries) GetForceMember(ctx context.Context, id string) (*ForceMember, error) {
	row := q.db.QueryRowContext(ctx,
		`SELECT `+forceMemberCols+` FROM force_members WHERE id = ?`, id)
	return scanForceMember(row)
}

// GetForceMemberBySession resolves the member that owns a session (one-to-one).
func (q *Queries) GetForceMemberBySession(ctx context.Context, sessionID string) (*ForceMember, error) {
	row := q.db.QueryRowContext(ctx,
		`SELECT `+forceMemberCols+` FROM force_members WHERE session_id = ?`, sessionID)
	return scanForceMember(row)
}

// ListForceMembers returns a run's roster in insertion order (major, captain, then privates).
func (q *Queries) ListForceMembers(ctx context.Context, forceRunID string) ([]ForceMember, error) {
	rows, err := q.db.QueryContext(ctx,
		`SELECT `+forceMemberCols+` FROM force_members WHERE force_run_id = ?
		 ORDER BY rowid ASC`, forceRunID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	members := make([]ForceMember, 0)
	for rows.Next() {
		m, err := scanForceMember(rows)
		if err != nil {
			return nil, err
		}
		members = append(members, *m)
	}
	return members, rows.Err()
}

// UpdateForceMember persists a member's live status, branch/worktree, totals
// and terminal fields.
func (q *Queries) UpdateForceMember(ctx context.Context, m *ForceMember) error {
	m.UpdatedAt = nowUTC()
	res, err := q.db.ExecContext(ctx, `
		UPDATE force_members SET status = ?, branch_name = ?, worktree_path = ?, tokens_used = ?,
			cost_usd = ?, turns_used = ?, error_code = ?, finished_at = ?, updated_at = ?
		WHERE id = ?`,
		m.Status, nullString(m.BranchName), nullString(m.WorktreePath), m.TokensUsed,
		m.CostUSD, m.TurnsUsed, nullString(m.ErrorCode), nullString(m.FinishedAt), m.UpdatedAt, m.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// AddForceMemberUsage atomically adds one turn's tokens, cost and turn count.
func (q *Queries) AddForceMemberUsage(ctx context.Context, id string, tokens int, costUSD float64, turns int) error {
	res, err := q.db.ExecContext(ctx, `
		UPDATE force_members SET tokens_used = tokens_used + ?, cost_usd = cost_usd + ?,
			turns_used = turns_used + ?, updated_at = ?
		WHERE id = ?`,
		tokens, costUSD, turns, nowUTC(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ForceBoardEntry is one append-only board message.
type ForceBoardEntry struct {
	ID           string
	ForceRunID   string
	Seq          int
	Agent        string
	Channel      string
	MentionsJSON string
	Text         string
	CreatedAt    string
	UpdatedAt    string
}

const forceBoardCols = `id, force_run_id, seq, agent, channel, mentions_json, text, created_at, updated_at`

func scanForceBoardEntry(row interface{ Scan(...any) error }) (*ForceBoardEntry, error) {
	var e ForceBoardEntry
	if err := row.Scan(&e.ID, &e.ForceRunID, &e.Seq, &e.Agent, &e.Channel, &e.MentionsJSON,
		&e.Text, &e.CreatedAt, &e.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &e, nil
}

func (q *Queries) CreateForceBoardEntry(ctx context.Context, e *ForceBoardEntry) error {
	now := nowUTC()
	if e.CreatedAt == "" {
		e.CreatedAt = now
	}
	if e.UpdatedAt == "" {
		e.UpdatedAt = now
	}
	if e.Channel == "" {
		e.Channel = "DEFAULT"
	}
	if e.MentionsJSON == "" {
		e.MentionsJSON = "[]"
	}
	_, err := q.db.ExecContext(ctx, `
		INSERT INTO force_board (id, force_run_id, seq, agent, channel, mentions_json, text,
			created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.ID, e.ForceRunID, e.Seq, e.Agent, e.Channel, e.MentionsJSON, e.Text, e.CreatedAt, e.UpdatedAt)
	return err
}

// NextForceBoardSeq returns the next board sequence number for a run (max + 1).
// Callers that must not race wrap it and CreateForceBoardEntry in one transaction.
func (q *Queries) NextForceBoardSeq(ctx context.Context, forceRunID string) (int, error) {
	var next int
	err := q.db.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(seq), 0) + 1 FROM force_board WHERE force_run_id = ?`, forceRunID).Scan(&next)
	return next, err
}

// ForceBoardFilter narrows ListForceBoardEntries.
type ForceBoardFilter struct {
	Channel  string
	Agent    string
	SinceSeq int
}

// ListForceBoardEntries returns board entries ordered by seq ascending.
func (q *Queries) ListForceBoardEntries(ctx context.Context, forceRunID string, filter ForceBoardFilter, params ListParams) ([]ForceBoardEntry, *string, error) {
	limit := params.limit()
	where := []string{"force_run_id = ?"}
	args := []any{forceRunID}
	if filter.Channel != "" {
		where = append(where, "channel = ?")
		args = append(args, filter.Channel)
	}
	if filter.Agent != "" {
		where = append(where, "agent = ?")
		args = append(args, filter.Agent)
	}
	if filter.SinceSeq > 0 {
		where = append(where, "seq > ?")
		args = append(args, filter.SinceSeq)
	}
	if params.Cursor != "" {
		key, id, cerr := decodeCursor(params.Cursor)
		if cerr != nil {
			return nil, nil, cerr
		}
		where = append(where, "(seq > ? OR (seq = ? AND id > ?))")
		args = append(args, key, key, id)
	}
	query := `SELECT ` + forceBoardCols + ` FROM force_board WHERE ` + strings.Join(where, " AND ") +
		` ORDER BY seq ASC, id ASC LIMIT ?`
	args = append(args, limit+1)
	rows, err := q.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	return collectPage(rows, scanForceBoardEntry, limit,
		func(e *ForceBoardEntry) string { return strconv.Itoa(e.Seq) },
		func(e *ForceBoardEntry) string { return e.ID })
}

// ForceTask is one work item the major creates and privates claim.
type ForceTask struct {
	ID                string
	ForceRunID        string
	Title             string
	Description       string
	Status            string
	ClaimedByMemberID *string
	ResultSummary     *string
	CreatedAt         string
	UpdatedAt         string
}

const forceTaskCols = `id, force_run_id, title, description, status, claimed_by_member_id,
	result_summary, created_at, updated_at`

func scanForceTask(row interface{ Scan(...any) error }) (*ForceTask, error) {
	var t ForceTask
	var claimed, summary sql.NullString
	if err := row.Scan(&t.ID, &t.ForceRunID, &t.Title, &t.Description, &t.Status, &claimed,
		&summary, &t.CreatedAt, &t.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	t.ClaimedByMemberID = fromNullString(claimed)
	t.ResultSummary = fromNullString(summary)
	return &t, nil
}

func (q *Queries) CreateForceTask(ctx context.Context, t *ForceTask) error {
	now := nowUTC()
	if t.CreatedAt == "" {
		t.CreatedAt = now
	}
	if t.UpdatedAt == "" {
		t.UpdatedAt = now
	}
	if t.Status == "" {
		t.Status = "open"
	}
	_, err := q.db.ExecContext(ctx, `
		INSERT INTO force_tasks (id, force_run_id, title, description, status, claimed_by_member_id,
			result_summary, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.ForceRunID, t.Title, t.Description, t.Status, nullString(t.ClaimedByMemberID),
		nullString(t.ResultSummary), t.CreatedAt, t.UpdatedAt)
	return err
}

func (q *Queries) GetForceTask(ctx context.Context, id string) (*ForceTask, error) {
	row := q.db.QueryRowContext(ctx, `SELECT `+forceTaskCols+` FROM force_tasks WHERE id = ?`, id)
	return scanForceTask(row)
}

// ListForceTasks returns a run's tasks in insertion (creation) order.
func (q *Queries) ListForceTasks(ctx context.Context, forceRunID string) ([]ForceTask, error) {
	rows, err := q.db.QueryContext(ctx,
		`SELECT `+forceTaskCols+` FROM force_tasks WHERE force_run_id = ?
		 ORDER BY rowid ASC`, forceRunID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tasks := make([]ForceTask, 0)
	for rows.Next() {
		t, err := scanForceTask(rows)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, *t)
	}
	return tasks, rows.Err()
}

// ClaimForceTask atomically moves an open task to claimed by memberID. It
// returns ErrNotFound when the task does not exist and ErrConflict when the
// task is already claimed, done or failed.
func (q *Queries) ClaimForceTask(ctx context.Context, taskID, memberID string) (*ForceTask, error) {
	res, err := q.db.ExecContext(ctx, `
		UPDATE force_tasks SET status = 'claimed', claimed_by_member_id = ?, updated_at = ?
		WHERE id = ? AND status = 'open'`,
		memberID, nowUTC(), taskID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := q.GetForceTask(ctx, taskID); err != nil {
			return nil, err
		}
		return nil, ErrConflict
	}
	return q.GetForceTask(ctx, taskID)
}

// CompleteForceTask marks a task claimed by memberID as done or failed with a
// result summary. It returns ErrNotFound when the task does not exist and
// ErrConflict when it is not claimed by memberID.
func (q *Queries) CompleteForceTask(ctx context.Context, taskID, memberID, status string, resultSummary *string) error {
	if status != "done" && status != "failed" {
		return fmt.Errorf("invalid task completion status %q", status)
	}
	res, err := q.db.ExecContext(ctx, `
		UPDATE force_tasks SET status = ?, result_summary = ?, updated_at = ?
		WHERE id = ? AND status = 'claimed' AND claimed_by_member_id = ?`,
		status, nullString(resultSummary), nowUTC(), taskID, memberID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := q.GetForceTask(ctx, taskID); err != nil {
			return err
		}
		return ErrConflict
	}
	return nil
}

// PlanRecord is one structured plan proposal (vibe.md VB-2).
type PlanRecord struct {
	ID        string
	SessionID string
	Version   int
	Status    string // proposed | approved | rejected
	PlanJSON  string
	DoneSteps string // JSON array of done step ids
	CreatedAt string
	UpdatedAt string
}

// CreatePlan stores a newly proposed plan; version = the session's max + 1.
func (q *Queries) CreatePlan(ctx context.Context, p *PlanRecord) error {
	var maxVersion int
	if err := q.db.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(version), 0) FROM plans WHERE session_id = ?`, p.SessionID,
	).Scan(&maxVersion); err != nil {
		return err
	}
	p.Version = maxVersion + 1
	if p.Status == "" {
		p.Status = "proposed"
	}
	if p.DoneSteps == "" {
		p.DoneSteps = "[]"
	}
	now := nowUTC()
	if p.CreatedAt == "" {
		p.CreatedAt = now
	}
	p.UpdatedAt = now
	_, err := q.db.ExecContext(ctx, `
		INSERT INTO plans (id, session_id, version, status, plan_json, done_steps, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.SessionID, p.Version, p.Status, p.PlanJSON, p.DoneSteps, p.CreatedAt, p.UpdatedAt)
	return err
}

func scanPlan(row interface{ Scan(...any) error }) (*PlanRecord, error) {
	var p PlanRecord
	err := row.Scan(&p.ID, &p.SessionID, &p.Version, &p.Status, &p.PlanJSON, &p.DoneSteps, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &p, nil
}

// LatestPlan returns the session's newest plan by version.
func (q *Queries) LatestPlan(ctx context.Context, sessionID string) (*PlanRecord, error) {
	row := q.db.QueryRowContext(ctx, `
		SELECT id, session_id, version, status, plan_json, done_steps, created_at, updated_at
		FROM plans WHERE session_id = ? ORDER BY version DESC LIMIT 1`, sessionID)
	return scanPlan(row)
}

// GetPlan returns one plan row.
func (q *Queries) GetPlan(ctx context.Context, id string) (*PlanRecord, error) {
	row := q.db.QueryRowContext(ctx, `
		SELECT id, session_id, version, status, plan_json, done_steps, created_at, updated_at
		FROM plans WHERE id = ?`, id)
	return scanPlan(row)
}

// UpdatePlanStatus moves a plan's status (approval or rejection).
func (q *Queries) UpdatePlanStatus(ctx context.Context, id, status string) error {
	_, err := q.db.ExecContext(ctx, `
		UPDATE plans SET status = ?, updated_at = ? WHERE id = ?`, status, nowUTC(), id)
	return err
}

// UpdatePlanProgress stores the done step ids of an approved plan.
func (q *Queries) UpdatePlanProgress(ctx context.Context, id, doneStepsJSON string) error {
	_, err := q.db.ExecContext(ctx, `
		UPDATE plans SET done_steps = ?, updated_at = ? WHERE id = ?`, doneStepsJSON, nowUTC(), id)
	return err
}

func (q *Queries) WorkspaceHasActiveRun(ctx context.Context, id string) (bool, error) {
	var busy bool
	err := q.db.QueryRowContext(ctx, `SELECT EXISTS(
 SELECT 1 FROM runs r JOIN sessions s ON s.id=r.session_id
 WHERE s.workspace_id=? AND r.status IN ('running','waiting_user')
 UNION ALL SELECT 1 FROM force_runs WHERE workspace_id=? AND status IN ('planning','running'))`, id, id).Scan(&busy)
	return busy, err
}

// Phase 9 MR-6 — per-model-call usage accounting. Rows carry only provider,
// model, logical role, attempt, fallback relationship, status and token/cost
// columns; no prompt, response or tool output text is stored.
type ModelCallRecord struct {
	ID                  string
	SessionID           string
	ParentRunID         string
	Role                string
	Attempt             int
	ProviderID          *string
	ModelID             string
	Status              string
	InputTokens         int
	OutputTokens        int
	CacheReadTokens     int
	CacheCreationTokens int
	CostUSD             *float64
	FallbackOfCallID    *string
	CreatedAt           string
	UpdatedAt           string
}

func nullFloatValue(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func fromNullFloat(n sql.NullFloat64) *float64 {
	if !n.Valid {
		return nil
	}
	v := n.Float64
	return &v
}

// CreateModelCall inserts one underlying model call row.
func (q *Queries) CreateModelCall(ctx context.Context, r *ModelCallRecord) error {
	now := nowUTC()
	if r.CreatedAt == "" {
		r.CreatedAt = now
	}
	if r.UpdatedAt == "" {
		r.UpdatedAt = r.CreatedAt
	}
	if r.Role == "" {
		r.Role = "executor"
	}
	if r.Attempt <= 0 {
		r.Attempt = 1
	}
	if r.Status == "" {
		r.Status = "completed"
	}
	_, err := q.db.ExecContext(ctx, `
		INSERT INTO model_calls (id, session_id, parent_run_id, role, attempt, provider_id, model_id,
			status, input_tokens, output_tokens, cache_read_tokens, cache_creation_tokens, cost_usd,
			fallback_of_call_id, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.SessionID, r.ParentRunID, r.Role, r.Attempt, nullString(r.ProviderID), r.ModelID,
		r.Status, r.InputTokens, r.OutputTokens, r.CacheReadTokens, r.CacheCreationTokens,
		nullFloatValue(r.CostUSD), nullString(r.FallbackOfCallID), r.CreatedAt, r.UpdatedAt)
	return err
}

const modelCallCols = `id, session_id, parent_run_id, role, attempt, provider_id, model_id,
	status, input_tokens, output_tokens, cache_read_tokens, cache_creation_tokens, cost_usd,
	fallback_of_call_id, created_at, updated_at`

func scanModelCall(row interface{ Scan(...any) error }) (*ModelCallRecord, error) {
	var r ModelCallRecord
	var provider, fallback sql.NullString
	var cost sql.NullFloat64
	if err := row.Scan(&r.ID, &r.SessionID, &r.ParentRunID, &r.Role, &r.Attempt, &provider,
		&r.ModelID, &r.Status, &r.InputTokens, &r.OutputTokens, &r.CacheReadTokens,
		&r.CacheCreationTokens, &cost, &fallback, &r.CreatedAt, &r.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	r.ProviderID = fromNullString(provider)
	r.CostUSD = fromNullFloat(cost)
	r.FallbackOfCallID = fromNullString(fallback)
	return &r, nil
}

// ListModelCalls returns a session's model calls in chronological order.
func (q *Queries) ListModelCalls(ctx context.Context, sessionID string) ([]ModelCallRecord, error) {
	rows, err := q.db.QueryContext(ctx,
		`SELECT `+modelCallCols+` FROM model_calls WHERE session_id = ?
		 ORDER BY created_at ASC, id ASC`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ModelCallRecord
	for rows.Next() {
		row, serr := scanModelCall(rows)
		if serr != nil {
			return nil, serr
		}
		out = append(out, *row)
	}
	return out, rows.Err()
}

// GetModelCall returns one model call row by id.
func (q *Queries) GetModelCall(ctx context.Context, id string) (*ModelCallRecord, error) {
	row := q.db.QueryRowContext(ctx, `SELECT `+modelCallCols+` FROM model_calls WHERE id = ?`, id)
	return scanModelCall(row)
}
