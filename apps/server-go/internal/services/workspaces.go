package services

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/secrets"
)

// WorkspaceDTO is the public workspace shape (docs/API.md §5.1). The GitHub
// PAT is only ever exposed as has_pat.
type WorkspaceDTO struct {
	ID                    string  `json:"id"`
	Name                  string  `json:"name"`
	Slug                  string  `json:"slug"`
	LocalPath             string  `json:"local_path"`
	DefaultBranch         string  `json:"default_branch"`
	RemoteURL             *string `json:"remote_url"`
	IsGitRepo             bool    `json:"is_git_repo"`
	HasPAT                bool    `json:"has_pat"`
	DefaultPermissionMode string  `json:"default_permission_mode"`
	HasPlanMD             bool    `json:"has_plan_md"`
	PlanCompletedCount    int     `json:"plan_completed_count"`
	PlanRemainingCount    int     `json:"plan_remaining_count"`
	PlanTotalCount        int     `json:"plan_total_count"`
	PreviewEnabled        bool    `json:"preview_enabled"`
	CreatedAt             string  `json:"created_at"`
	UpdatedAt             string  `json:"updated_at"`
}

// WorkspaceDetected is the detection summary returned by POST /workspaces.
type WorkspaceDetected struct {
	IsGitRepo     bool   `json:"is_git_repo"`
	DefaultBranch string `json:"default_branch"`
	HasPlanMD     bool   `json:"has_plan_md"`
}

// WorkspaceCreateResponse is the 201 body of POST /workspaces.
type WorkspaceCreateResponse struct {
	WorkspaceDTO
	Detected WorkspaceDetected `json:"detected"`
}

// CreateWorkspaceInput is the body of POST /workspaces.
type CreateWorkspaceInput struct {
	LocalPath string `json:"local_path"`
	Name      string `json:"name"`
}

// UpdateWorkspaceInput is the body of PATCH /workspaces/{id}; nil fields are
// unchanged. An empty github_pat string clears the stored PAT.
type UpdateWorkspaceInput struct {
	Name                  *string `json:"name"`
	DefaultPermissionMode *string `json:"default_permission_mode"`
	GithubPAT             *string `json:"github_pat"`
	PreviewEnabled        *bool   `json:"preview_enabled"`
}

var permissionModes = map[string]bool{
	"folder_jail":   true,
	"read_only":     true,
	"extended_path": true,
	"full_disk":     true,
}

// WorkspaceService registers local folders as workspaces and manages them.
type WorkspaceService struct {
	q       *db.Queries
	secrets *secrets.Store
	// gitBinary is the executable used for detection (tests may override).
	gitBinary string
}

// NewWorkspaceService wires the service.
func NewWorkspaceService(q *db.Queries, secretStore *secrets.Store) *WorkspaceService {
	return &WorkspaceService{q: q, secrets: secretStore, gitBinary: "git"}
}

// planCheckboxPattern matches the top-level PLAN.md slices /next understands
// (Python automation-py workflows/next.py TASK_LINE): column 0 only, so nested
// checkboxes are never counted as slices.
var planCheckboxPattern = regexp.MustCompile(`^-\s*\[( |x|X)\]\s+(.+?)\s*$`)
var planBoldTitlePattern = regexp.MustCompile(`^\*\*(.+?)\*\*(.*)$`)

// maxPlanDetectBytes matches the automation sidecar's PLAN.md size cap.
const maxPlanDetectBytes = 1024 * 1024

// CountPlanCheckboxes counts checked and total top-level PLAN.md slices in Go
// (vibe.md VB-4). It mirrors the /next parser's task rule.
func CountPlanCheckboxes(content string) (completed, total int) {
	for _, raw := range strings.Split(content, "\n") {
		line := strings.TrimRight(raw, "\r")
		match := planCheckboxPattern.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		total++
		if match[1] == "x" || match[1] == "X" {
			completed++
		}
	}
	return completed, total
}

// PlanTaskTitle extracts the display title of the PLAN.md slice on a 1-based
// line (bold **Title** or the plain checkbox text), or "" when the line is not
// a task checkbox.
func PlanTaskTitle(content string, line int) string {
	lines := strings.Split(content, "\n")
	if line < 1 || line > len(lines) {
		return ""
	}
	match := planCheckboxPattern.FindStringSubmatch(strings.TrimRight(lines[line-1], "\r"))
	if match == nil {
		return ""
	}
	text := strings.TrimSpace(match[2])
	if bold := planBoldTitlePattern.FindStringSubmatch(text); bold != nil && strings.TrimSpace(bold[1]) != "" {
		return strings.TrimSpace(bold[1])
	}
	return text
}

// planCountsFromDir reads <dir>/PLAN.md (regular file only, ≤ 1 MB) and counts
// its top-level checkbox slices. Missing, symlinked or oversized files yield
// zero counts.
func planCountsFromDir(dir string) (completed, total int) {
	path := filepath.Join(dir, "PLAN.md")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return 0, 0
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, 0
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxPlanDetectBytes+1))
	if err != nil || len(data) > maxPlanDetectBytes {
		return 0, 0
	}
	return CountPlanCheckboxes(string(data))
}

func toWorkspaceDTO(w *db.Workspace) WorkspaceDTO {
	planDone, planTotal := planCountsFromDir(w.LocalPath)
	return WorkspaceDTO{
		ID:                    w.ID,
		Name:                  w.Name,
		Slug:                  w.Slug,
		LocalPath:             w.LocalPath,
		DefaultBranch:         w.DefaultBranch,
		RemoteURL:             w.RemoteURL,
		IsGitRepo:             w.IsGitRepo,
		HasPAT:                w.GithubPATEncrypted != nil && *w.GithubPATEncrypted != "",
		DefaultPermissionMode: w.DefaultPermissionMode,
		HasPlanMD:             w.HasPlanMD || planTotal > 0,
		PlanCompletedCount:    planDone,
		PlanRemainingCount:    planTotal - planDone,
		PlanTotalCount:        planTotal,
		PreviewEnabled:        w.PreviewEnabled,
		CreatedAt:             w.CreatedAt,
		UpdatedAt:             w.UpdatedAt,
	}
}

// detect inspects a folder: git repo/branch/remote and runnable PLAN.md.
func (s *WorkspaceService) detect(ctx context.Context, path string) (isGit bool, branch string, remote *string, hasPlan bool) {
	branch = "main"

	// PLAN.md with at least one top-level checkbox slice (- [ ] / - [x]).
	_, planTotal := planCountsFromDir(path)
	hasPlan = planTotal > 0

	// git detection: only when a .git entry exists (dir or worktree file).
	if _, err := os.Stat(filepath.Join(path, ".git")); err != nil {
		return false, branch, nil, hasPlan
	}
	runGit := func(args ...string) (string, error) {
		// RunGit applies the scrubbed git environment (GIT_DIR, GIT_WORK_TREE,
		// GIT_EXTERNAL_DIFF, … are dropped) so detection cannot be redirected
		// by inherited environment variables.
		out, _, err := RunGit(ctx, s.gitBinary, path, 5*time.Second, nil, args...)
		return strings.TrimSpace(out), err
	}
	if inside, err := runGit("rev-parse", "--is-inside-work-tree"); err != nil || inside != "true" {
		return false, branch, nil, hasPlan
	}
	isGit = true
	if b, err := runGit("rev-parse", "--abbrev-ref", "HEAD"); err == nil && b != "" && b != "HEAD" {
		branch = b
	}
	if r, err := runGit("remote", "get-url", "origin"); err == nil && r != "" {
		remote = &r
	}
	return isGit, branch, remote, hasPlan
}

// Create registers a local folder as a workspace.
func (s *WorkspaceService) Create(ctx context.Context, in CreateWorkspaceInput) (*WorkspaceCreateResponse, error) {
	raw := strings.TrimSpace(in.LocalPath)
	if raw == "" {
		return nil, validationErr("local_path is required")
	}
	if !filepath.IsAbs(raw) {
		return nil, validationErr("local_path must be an absolute path")
	}
	resolved, err := filepath.EvalSymlinks(raw)
	if err != nil {
		return nil, validationErr("local_path does not exist or cannot be resolved")
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, validationErr("local_path cannot be read")
	}
	if !info.IsDir() {
		return nil, validationErr("local_path must be a directory")
	}
	// Must be readable.
	if f, err := os.Open(resolved); err != nil {
		return nil, validationErr("local_path is not readable")
	} else {
		_ = f.Close()
	}
	resolved = filepath.Clean(resolved)

	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = filepath.Base(resolved)
	}
	if len(name) > 120 {
		return nil, validationErr("name must be at most 120 characters")
	}

	// Duplicate active path -> conflict (also guarded by the partial unique index).
	var existing int
	if err := s.q.DB().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM workspaces WHERE local_path = ? AND deleted_at IS NULL`, resolved).Scan(&existing); err != nil {
		return nil, err
	}
	if existing > 0 {
		return nil, conflictErr("This folder is already open as a workspace")
	}

	isGit, branch, remote, hasPlan := s.detect(ctx, resolved)

	// Unique active slug: derive from the name and suffix on collision.
	base := deriveSlug(name)
	slug := base
	for i := 2; i < 1000; i++ {
		var n int
		if err := s.q.DB().QueryRowContext(ctx,
			`SELECT COUNT(*) FROM workspaces WHERE slug = ? AND deleted_at IS NULL`, slug).Scan(&n); err != nil {
			return nil, err
		}
		if n == 0 {
			break
		}
		slug = base + "-" + itoa(i)
	}

	w := &db.Workspace{
		ID:                    newID("ws"),
		Name:                  name,
		Slug:                  slug,
		LocalPath:             resolved,
		DefaultBranch:         branch,
		RemoteURL:             remote,
		IsGitRepo:             isGit,
		DefaultPermissionMode: "folder_jail",
		HasPlanMD:             hasPlan,
	}
	if err := s.q.CreateWorkspace(ctx, w); err != nil {
		return nil, mapConstraintErr(err, "This folder is already open as a workspace")
	}

	return &WorkspaceCreateResponse{
		WorkspaceDTO: toWorkspaceDTO(w),
		Detected: WorkspaceDetected{
			IsGitRepo:     isGit,
			DefaultBranch: branch,
			HasPlanMD:     hasPlan,
		},
	}, nil
}

// List returns active workspaces with cursor pagination and optional name search.
func (s *WorkspaceService) List(ctx context.Context, params db.ListParams, search string) ([]WorkspaceDTO, *string, error) {
	items, next, err := s.q.ListWorkspaces(ctx, params, search)
	if err != nil {
		if errors.Is(err, db.ErrInvalidCursor) {
			return nil, nil, validationErr("Invalid cursor")
		}
		return nil, nil, err
	}
	out := make([]WorkspaceDTO, 0, len(items))
	for i := range items {
		out = append(out, toWorkspaceDTO(&items[i]))
	}
	return out, next, nil
}

// Get returns one active workspace.
func (s *WorkspaceService) Get(ctx context.Context, id string) (*WorkspaceDTO, error) {
	w, err := s.q.GetWorkspace(ctx, id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Workspace not found")
		}
		return nil, err
	}
	dto := toWorkspaceDTO(w)
	return &dto, nil
}

// Update applies a partial update (rename, default permission mode, PAT).
func (s *WorkspaceService) Update(ctx context.Context, id string, in UpdateWorkspaceInput) (*WorkspaceDTO, error) {
	w, err := s.q.GetWorkspace(ctx, id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Workspace not found")
		}
		return nil, err
	}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" || len(name) > 120 {
			return nil, validationErr("name is required and must be at most 120 characters")
		}
		w.Name = name
	}
	if in.DefaultPermissionMode != nil {
		mode := strings.TrimSpace(*in.DefaultPermissionMode)
		if !permissionModes[mode] {
			return nil, validationErr("default_permission_mode must be folder_jail, read_only, extended_path or full_disk")
		}
		w.DefaultPermissionMode = mode
	}
	if in.PreviewEnabled != nil {
		w.PreviewEnabled = *in.PreviewEnabled
	}
	if in.GithubPAT != nil {
		pat := strings.TrimSpace(*in.GithubPAT)
		if pat == "" {
			w.GithubPATEncrypted = nil
		} else {
			if !s.secrets.Available() {
				return nil, &ServiceError{Kind: ErrSecretsUnavailable, Message: "Keyring unavailable — GitHub PAT cannot be saved"}
			}
			cipher, encErr := s.secrets.Encrypt(pat)
			if encErr != nil {
				return nil, encErr
			}
			w.GithubPATEncrypted = &cipher
		}
	}
	if err := s.q.UpdateWorkspace(ctx, w); err != nil {
		return nil, mapConstraintErr(err, "Workspace slug or path already exists")
	}
	dto := toWorkspaceDTO(w)
	return &dto, nil
}

// InitGit runs `git init` in the workspace folder — only on explicit request
// (cockpit.md C3: Vibe mode offers it with consent; it is never run
// automatically, and TypeScript only ever calls this route). Snapshots,
// checkpoints and Force all depend on git, so a non-git Vibe folder is
// offered this once. A stale row (a .git that appeared) just re-detects.
func (s *WorkspaceService) InitGit(ctx context.Context, id string) (*WorkspaceDTO, error) {
	w, err := s.q.GetWorkspace(ctx, id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Workspace not found")
		}
		return nil, err
	}
	if w.IsGitRepo {
		return nil, conflictErr("This folder is already a git repository")
	}
	// Re-detect first: a stale row (a .git that appeared after the row was
	// written) is caught up, not a conflict.
	if _, statErr := os.Stat(filepath.Join(w.LocalPath, ".git")); statErr != nil {
		if _, _, err := RunGit(ctx, s.gitBinary, w.LocalPath, 10*time.Second, nil, "init"); err != nil {
			return nil, fmt.Errorf("git init in %s: %w", w.LocalPath, err)
		}
	}
	isGit, branch, remote, hasPlan := s.detect(ctx, w.LocalPath)
	w.IsGitRepo = isGit
	w.DefaultBranch = branch
	w.RemoteURL = remote
	if hasPlan {
		w.HasPlanMD = true
	}
	if err := s.q.UpdateWorkspace(ctx, w); err != nil {
		return nil, mapConstraintErr(err, "Workspace could not be updated")
	}
	dto := toWorkspaceDTO(w)
	return &dto, nil
}

// Delete soft-deletes a workspace and its active sessions. Files on disk are
// never touched.
func (s *WorkspaceService) Delete(ctx context.Context, id string) (string, error) {
	deletedAt, err := s.q.SoftDeleteWorkspace(ctx, id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return "", notFoundErr("Workspace not found")
		}
		return "", err
	}
	return deletedAt, nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
