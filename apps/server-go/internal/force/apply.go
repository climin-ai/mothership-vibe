package force

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

// ------------------------------------------------------------------- DTOs

// WorkerDiffDetail is the review-shaped diff of one private branch
// (docs/API.md §9.11).
type WorkerDiffDetail struct {
	SnapshotID     string              `json:"snapshot_id"`
	Files          []services.DiffFile `json:"files"`
	CollapsedFiles []services.DiffFile `json:"collapsed_files,omitempty"`
	Truncated      bool                `json:"truncated,omitempty"`
	Bytes          int                 `json:"bytes,omitempty"`
}

// WorkerDiffDTO is one private's entry in GET /force/{id}/diffs.
type WorkerDiffDTO struct {
	MemberID     string           `json:"member_id"`
	Name         string           `json:"name"`
	BranchName   string           `json:"branch_name"`
	FilesChanged int              `json:"files_changed"`
	Additions    int              `json:"additions"`
	Deletions    int              `json:"deletions"`
	Diff         WorkerDiffDetail `json:"diff"`
}

// ApplyConflict names one path changed by more than one private.
type ApplyConflict struct {
	Path    string   `json:"path"`
	Members []string `json:"members"`
}

// MergedCandidateDTO summarizes what applying every private together would
// produce, plus any conflicting paths.
type MergedCandidateDTO struct {
	FilesChanged int             `json:"files_changed"`
	Additions    int             `json:"additions"`
	Deletions    int             `json:"deletions"`
	Conflicts    []ApplyConflict `json:"conflicts"`
}

// ForceDiffsDTO is the 200 body of GET /force/{id}/diffs (docs/API.md §9.11).
type ForceDiffsDTO struct {
	Workers []WorkerDiffDTO     `json:"workers"`
	Merged  *MergedCandidateDTO `json:"merged,omitempty"`
}

// ApplyResultDTO is the 200 body of POST /force/{id}/apply (docs/API.md §9.7).
type ApplyResultDTO struct {
	ForceRunID     string          `json:"force_run_id"`
	AppliedMembers []string        `json:"applied_members"`
	SnapshotID     string          `json:"snapshot_id"`
	TurnSnapshotID string          `json:"turn_snapshot_id"`
	FilesChanged   int             `json:"files_changed"`
	Conflicts      []ApplyConflict `json:"conflicts"`
}

// ------------------------------------------------------------------ helpers

func (r *Runtime) gitBinary() string {
	if r.deps.Worktrees != nil && strings.TrimSpace(r.deps.Worktrees.gitBinary) != "" {
		return r.deps.Worktrees.gitBinary
	}
	return "git"
}

func (r *Runtime) gitTimeout() time.Duration {
	if r.deps.Worktrees != nil && r.deps.Worktrees.timeout > 0 {
		return r.deps.Worktrees.timeout
	}
	return defaultWorktreeGitTimeout
}

func isActiveRunStatus(status string) bool {
	return status == "planning" || status == "running"
}

type fileChange struct {
	status string // A | M | D | T
	path   string
}

// parseNameStatusZ parses `git diff --name-status -z --no-renames` output.
func parseNameStatusZ(out string) []fileChange {
	parts := strings.Split(out, "\x00")
	changes := make([]fileChange, 0, len(parts)/2)
	for i := 0; i+1 < len(parts); i += 2 {
		status := strings.TrimSpace(parts[i])
		path := parts[i+1]
		if status == "" || path == "" {
			continue
		}
		changes = append(changes, fileChange{status: status, path: path})
	}
	return changes
}

// parsePorcelainPaths extracts the paths from `git status --porcelain -z`
// output (rename/copy entries carry a second original-path field).
func parsePorcelainPaths(out string) []string {
	entries := strings.Split(out, "\x00")
	paths := make([]string, 0, len(entries))
	for i := 0; i < len(entries); i++ {
		entry := entries[i]
		if len(entry) < 4 {
			continue
		}
		status := entry[:2]
		paths = append(paths, entry[3:])
		if status[0] == 'R' || status[0] == 'C' {
			i++ // skip the original path entry
		}
	}
	return paths
}

// safeRepoPath reports whether a repo-relative path is safe to write or delete
// inside repoRoot (no absolute paths, "..", NUL or .git segments).
func safeRepoPath(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") || strings.ContainsRune(p, 0) {
		return false
	}
	for _, seg := range strings.Split(filepath.ToSlash(p), "/") {
		if seg == ".." || seg == ".git" {
			return false
		}
	}
	return true
}

// validateApplyPath rejects unsafe and protected paths coming from a private
// branch (.env* and .git are never applied into the main tree).
func validateApplyPath(p string) error {
	if !safeRepoPath(p) {
		return services.UnprocessableErr("Unsafe path in worker branch: %q", p)
	}
	if tools.ContainsProtectedSegment(p) {
		return services.ConflictErr("Refusing to apply protected path %s", p)
	}
	return nil
}

// pruneEmptyParents removes empty directories from dir up to (not including)
// root.
func pruneEmptyParents(root, dir string) {
	for dir != root && strings.HasPrefix(dir, root+string(filepath.Separator)) {
		if err := os.Remove(dir); err != nil {
			return
		}
		dir = filepath.Dir(dir)
	}
}

// insideRepo reports whether full resolves inside repoRoot (symlink-safe).
func insideRepo(repoRoot, full string) bool {
	resolvedRoot, err := filepath.EvalSymlinks(repoRoot)
	if err != nil {
		resolvedRoot = repoRoot
	}
	parent := filepath.Dir(full)
	resolvedParent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		// The parent does not exist yet: walk up to the first existing ancestor.
		probe := parent
		for probe != filepath.Dir(probe) {
			if resolved, rerr := filepath.EvalSymlinks(probe); rerr == nil {
				resolvedParent = filepath.Join(resolved, strings.TrimPrefix(parent, probe))
				break
			}
			probe = filepath.Dir(probe)
		}
	}
	if resolvedParent == "" {
		return false
	}
	return resolvedParent == resolvedRoot || strings.HasPrefix(resolvedParent, resolvedRoot+string(filepath.Separator))
}

// ------------------------------------------------------------ worker commit

// commitWorkerWork commits whatever the private changed in its worktree to
// its branch so the per-private diff and apply read the branch. Protected
// paths (.git, .env*) are never staged or committed; a clean or missing
// worktree is a no-op.
func (run *runtimeRun) commitWorkerWork(m *memberCtx) {
	if m.root == "" || m.row.BranchName == nil || strings.TrimSpace(*m.row.BranchName) == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	gitBinary := run.r.gitBinary()
	timeout := run.r.gitTimeout()
	statusOut, _, err := services.RunGit(ctx, gitBinary, m.root, timeout, nil,
		"status", "--porcelain", "-z", "--untracked-files=all")
	if err != nil || strings.TrimSpace(statusOut) == "" {
		return
	}
	safe := make([]string, 0)
	skipped := 0
	for _, p := range parsePorcelainPaths(statusOut) {
		if !safeRepoPath(p) || tools.ContainsProtectedSegment(p) {
			skipped++
			continue
		}
		safe = append(safe, p)
	}
	if len(safe) == 0 {
		if skipped > 0 {
			slog.Warn("force: worker changes only touched protected paths — nothing committed", "run", run.plan.runID, "member", m.row.Name)
		}
		return
	}
	addArgs := append([]string{"add", "-A", "--"}, safe...)
	if _, _, err := services.RunGit(ctx, gitBinary, m.root, timeout, nil, addArgs...); err != nil {
		slog.Warn("force: worker work could not be staged", "run", run.plan.runID, "member", m.row.Name, "error", err)
		return
	}
	// Exit 0 from diff --quiet means nothing is staged.
	if _, _, err := services.RunGit(ctx, gitBinary, m.root, timeout, nil, "diff", "--cached", "--quiet"); err == nil {
		return
	}
	msg := fmt.Sprintf("force(%s): %s work", run.plan.runID, m.row.Name)
	if _, _, err := services.RunGit(ctx, gitBinary, m.root, timeout, nil,
		"-c", "user.name=Mothership Vibe", "-c", "user.email=vibe@localhost",
		"commit", "--no-verify", "-q", "-m", msg); err != nil {
		slog.Warn("force: worker work could not be committed", "run", run.plan.runID, "member", m.row.Name, "error", err)
	}
}

// ------------------------------------------------------------------- diffs

// privateBranchDiff computes one private's review diff: its branch against
// the merge-base with the workspace HEAD (the commit the private branched
// from). A missing branch yields an empty diff entry.
func (r *Runtime) privateBranchDiff(ctx context.Context, gitBinary, repoRoot, wsID, head string, m *db.ForceMember) (WorkerDiffDTO, error) {
	entry := WorkerDiffDTO{
		MemberID: m.ID, Name: m.Name,
		Diff: WorkerDiffDetail{Files: []services.DiffFile{}},
	}
	if m.BranchName == nil || strings.TrimSpace(*m.BranchName) == "" {
		return entry, nil
	}
	branch := *m.BranchName
	entry.BranchName = branch
	exists, berr := services.BranchExists(ctx, gitBinary, repoRoot, branch)
	if berr != nil || !exists {
		return entry, nil
	}
	base := head
	if out, _, merr := services.RunGit(ctx, gitBinary, repoRoot, r.gitTimeout(), nil, "merge-base", head, branch); merr == nil {
		if t := strings.TrimSpace(out); t != "" {
			base = t
		}
	}
	diff, derr := r.deps.Snapshots.DiffRefs(ctx, wsID, base, branch)
	if derr != nil {
		return entry, derr
	}
	entry.Diff = WorkerDiffDetail{
		SnapshotID:     diff.SnapshotID,
		Files:          diff.Files,
		CollapsedFiles: diff.CollapsedFiles,
		Truncated:      diff.Truncated,
		Bytes:          diff.Bytes,
	}
	all := make([]services.DiffFile, 0, len(diff.Files)+len(diff.CollapsedFiles))
	all = append(all, diff.Files...)
	all = append(all, diff.CollapsedFiles...)
	for _, f := range all {
		entry.FilesChanged++
		entry.Additions += f.Additions
		entry.Deletions += f.Deletions
	}
	return entry, nil
}

// Diffs returns the per-private diff summary and the merged-candidate summary
// for a finished Force run (GET /force/{id}/diffs, docs/API.md §9.11). Each
// private's diff compares its branch against the merge-base with the workspace
// HEAD (the commit the private branched from).
func (r *Runtime) Diffs(ctx context.Context, runID string) (*ForceDiffsDTO, error) {
	if r.deps.Queries == nil || r.deps.Snapshots == nil {
		return nil, services.UnprocessableErr("Force runtime is not configured")
	}
	run, err := r.deps.Queries.GetForceRun(ctx, runID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, services.NotFoundErr("Force run not found")
		}
		return nil, err
	}
	if isActiveRunStatus(run.Status) {
		return nil, services.ConflictErr("Force run is not finished")
	}
	members, err := r.deps.Queries.ListForceMembers(ctx, runID)
	if err != nil {
		return nil, err
	}
	ws, err := r.deps.Queries.GetWorkspace(ctx, run.WorkspaceID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, services.NotFoundErr("Workspace not found")
		}
		return nil, err
	}
	gitBinary := r.gitBinary()
	repoRoot, err := services.RepoRoot(ctx, gitBinary, ws.LocalPath)
	if err != nil {
		if errors.Is(err, services.ErrNotGitRepository) {
			return nil, services.UnprocessableErr("Workspace is not a git repository")
		}
		return nil, err
	}
	head, err := services.HeadCommit(ctx, gitBinary, repoRoot)
	if err != nil {
		return nil, err
	}

	dto := &ForceDiffsDTO{Workers: make([]WorkerDiffDTO, 0, len(members))}
	type pathStat struct {
		members   []string
		additions int
		deletions int
	}
	union := make(map[string]*pathStat)
	order := make([]string, 0)
	for i := range members {
		m := &members[i]
		if m.Role != "private" || m.BranchName == nil || strings.TrimSpace(*m.BranchName) == "" {
			continue
		}
		entry, derr := r.privateBranchDiff(ctx, gitBinary, repoRoot, ws.ID, head, m)
		if derr != nil {
			return nil, derr
		}
		all := make([]services.DiffFile, 0, len(entry.Diff.Files)+len(entry.Diff.CollapsedFiles))
		all = append(all, entry.Diff.Files...)
		all = append(all, entry.Diff.CollapsedFiles...)
		for _, f := range all {
			st := union[f.Path]
			if st == nil {
				st = &pathStat{}
				union[f.Path] = st
				order = append(order, f.Path)
			}
			st.members = append(st.members, m.ID)
			if len(st.members) == 1 {
				st.additions += f.Additions
				st.deletions += f.Deletions
			}
		}
		dto.Workers = append(dto.Workers, entry)
	}

	merged := &MergedCandidateDTO{FilesChanged: len(union), Conflicts: []ApplyConflict{}}
	conflictPaths := make([]string, 0)
	for _, path := range order {
		st := union[path]
		merged.Additions += st.additions
		merged.Deletions += st.deletions
		if len(st.members) > 1 {
			conflictPaths = append(conflictPaths, path)
		}
	}
	sort.Strings(conflictPaths)
	for _, path := range conflictPaths {
		merged.Conflicts = append(merged.Conflicts, ApplyConflict{Path: path, Members: union[path].members})
	}
	dto.Merged = merged
	return dto, nil
}

// ------------------------------------------------------------------- apply

// Apply applies the selected privates' branches into the main working tree as
// one snapshot (POST /force/{id}/apply, docs/API.md §9.7).
//
// Nothing is merged automatically: if two selected privates changed the same
// path the call fails with 409 CONFLICT and a conflicts report, and the tree is
// left untouched. Otherwise the changed files are written from each private's
// branch (deletions remove the file), a pre-apply turn snapshot is recorded so
// the whole apply can be reverted as one turn, and the resulting review
// snapshot id is returned.
func (r *Runtime) Apply(ctx context.Context, runID string, workerIDs []string) (*ApplyResultDTO, error) {
	if r.deps.Queries == nil || r.deps.Snapshots == nil {
		return nil, services.UnprocessableErr("Force runtime is not configured")
	}
	run, err := r.deps.Queries.GetForceRun(ctx, runID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, services.NotFoundErr("Force run not found")
		}
		return nil, err
	}
	if run.Status != "completed" {
		return nil, services.ConflictErr("Force run is not completed")
	}
	if len(workerIDs) == 0 {
		return nil, services.ValidationErr("worker_ids must not be empty")
	}
	if len(workerIDs) > 8 {
		return nil, services.ValidationErr("worker_ids must contain at most 8 members")
	}
	ids := make([]string, 0, len(workerIDs))
	seen := make(map[string]bool, len(workerIDs))
	for _, raw := range workerIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			return nil, services.ValidationErr("worker_ids must not contain blank ids")
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	members, err := r.deps.Queries.ListForceMembers(ctx, runID)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]*db.ForceMember, len(members))
	for i := range members {
		byID[members[i].ID] = &members[i]
	}
	for _, id := range ids {
		m := byID[id]
		if m == nil {
			return nil, services.NotFoundErr("Member not found: %s", id)
		}
		if m.Role != "private" {
			return nil, services.ValidationErr("Only private members can be applied (got %s)", m.Name)
		}
		if m.BranchName == nil || strings.TrimSpace(*m.BranchName) == "" {
			return nil, services.UnprocessableErr("%s has no branch to apply", m.Name)
		}
	}

	ws, err := r.deps.Queries.GetWorkspace(ctx, run.WorkspaceID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, services.NotFoundErr("Workspace not found")
		}
		return nil, err
	}
	gitBinary := r.gitBinary()
	timeout := r.gitTimeout()
	repoRoot, err := services.RepoRoot(ctx, gitBinary, ws.LocalPath)
	if err != nil {
		if errors.Is(err, services.ErrNotGitRepository) {
			return nil, services.UnprocessableErr("Workspace is not a git repository")
		}
		return nil, err
	}
	head, err := services.HeadCommit(ctx, gitBinary, repoRoot)
	if err != nil {
		return nil, err
	}
	if head == "" {
		return nil, services.ConflictErr("The workspace has no commits yet")
	}
	dirty, err := services.IsWorkTreeDirty(ctx, gitBinary, repoRoot)
	if err != nil {
		return nil, err
	}
	if dirty {
		return nil, services.ConflictErr("Workspace has uncommitted changes; commit or stash them before applying")
	}

	// Per-private change lists against HEAD (the commit every private branched from).
	type applyPlan struct {
		memberID string
		name     string
		branch   string
		changes  []fileChange
	}
	plans := make([]applyPlan, 0, len(ids))
	for _, id := range ids {
		m := byID[id]
		branch := *m.BranchName
		exists, berr := services.BranchExists(ctx, gitBinary, repoRoot, branch)
		if berr != nil {
			return nil, berr
		}
		if !exists {
			return nil, services.ConflictErr("Private branch %s is missing", branch)
		}
		if _, _, aerr := services.RunGit(ctx, gitBinary, repoRoot, timeout, nil, "merge-base", "--is-ancestor", head, branch); aerr != nil {
			return nil, services.ConflictErr("Workspace HEAD has moved since the Force run started")
		}
		out, _, derr := services.RunGit(ctx, gitBinary, repoRoot, timeout, nil,
			"diff", "--name-status", "-z", "--no-renames", head, branch)
		if derr != nil {
			return nil, derr
		}
		changes := parseNameStatusZ(out)
		if len(changes) == 0 {
			return nil, services.UnprocessableErr("%s has no commits to apply", m.Name)
		}
		for _, ch := range changes {
			if err := validateApplyPath(ch.path); err != nil {
				return nil, err
			}
		}
		plans = append(plans, applyPlan{memberID: id, name: m.Name, branch: branch, changes: changes})
	}

	// Conflicts: any path changed by more than one selected private. Nothing has
	// been written yet, so the tree is untouched.
	owners := make(map[string][]string)
	order := make([]string, 0)
	for _, p := range plans {
		for _, ch := range p.changes {
			if _, ok := owners[ch.path]; !ok {
				order = append(order, ch.path)
			}
			owners[ch.path] = append(owners[ch.path], p.memberID)
		}
	}
	conflictPaths := make([]string, 0)
	for _, path := range order {
		if len(owners[path]) > 1 {
			conflictPaths = append(conflictPaths, path)
		}
	}
	if len(conflictPaths) > 0 {
		sort.Strings(conflictPaths)
		conflicts := make([]ApplyConflict, 0, len(conflictPaths))
		for _, path := range conflictPaths {
			conflicts = append(conflicts, ApplyConflict{Path: path, Members: owners[path]})
		}
		return nil, &services.ServiceError{
			Kind:    services.ErrConflict,
			Message: fmt.Sprintf("Selected privates conflict on %d path(s); nothing was applied", len(conflicts)),
			Details: map[string]any{"conflicts": conflicts},
		}
	}

	// Record the pre-apply state as a turn snapshot so the whole apply can be
	// reverted as one turn.
	sessionID := ""
	if run.CoordinatorSessionID != nil {
		sessionID = *run.CoordinatorSessionID
	}
	if sessionID == "" && len(members) > 0 {
		sessionID = members[0].SessionID
	}
	snap, err := r.deps.Snapshots.CaptureTurn(ctx, ws.ID, sessionID, "", "Before Force apply")
	if err != nil {
		return nil, err
	}
	rollback := func(cause error) error {
		if _, rerr := r.deps.Snapshots.Revert(context.WithoutCancel(ctx), ws.ID, services.RevertInput{
			TurnSnapshotID: snap.ID, Confirm: true,
		}); rerr != nil {
			slog.Warn("force: apply rollback failed", "run", runID, "error", rerr)
		}
		return cause
	}

	applied := 0
	for _, p := range plans {
		for _, ch := range p.changes {
			if err := applyFileChange(ctx, gitBinary, repoRoot, p.branch, ch, timeout); err != nil {
				return nil, rollback(err)
			}
			applied++
		}
	}
	diff, err := r.deps.Snapshots.Diff(ctx, ws.ID, services.DiffOptions{})
	if err != nil {
		return nil, rollback(err)
	}
	return &ApplyResultDTO{
		ForceRunID:     runID,
		AppliedMembers: ids,
		SnapshotID:     diff.SnapshotID,
		TurnSnapshotID: snap.ID,
		FilesChanged:   applied,
		Conflicts:      []ApplyConflict{},
	}, nil
}

// applyFileChange writes one path from a private branch into the main working
// tree (deletions remove the file). The index is left untouched so the change
// shows up as a normal working-tree change in the review diff.
func applyFileChange(ctx context.Context, gitBinary, repoRoot, branch string, ch fileChange, timeout time.Duration) error {
	full := filepath.Join(repoRoot, filepath.FromSlash(ch.path))
	if !insideRepo(repoRoot, full) {
		return fmt.Errorf("unsafe path %q", ch.path)
	}
	if ch.status == "D" {
		if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		pruneEmptyParents(repoRoot, filepath.Dir(full))
		return nil
	}
	content, _, err := services.RunGit(ctx, gitBinary, repoRoot, timeout, nil, "show", branch+":"+ch.path)
	if err != nil {
		return fmt.Errorf("read %s from %s: %w", ch.path, branch, err)
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if info, serr := os.Lstat(full); serr == nil {
		if !info.Mode().IsRegular() {
			// Never write through a symlink or over a special file.
			if rerr := os.Remove(full); rerr != nil {
				return rerr
			}
		} else {
			mode = info.Mode().Perm()
		}
	}
	if !insideRepo(repoRoot, full) {
		return fmt.Errorf("unsafe path %q", ch.path)
	}
	return os.WriteFile(full, []byte(content), mode)
}
