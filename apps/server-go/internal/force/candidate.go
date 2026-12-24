package force

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/policy"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

// Phase 9 MR-11 — Force candidate preparation (HARDENING.md §B.10).
//
// Selected private branches are combined into a disposable temporary snapshot
// without touching the workspace working tree, HEAD or index (and without
// applying them). Any path changed by more than one selected branch is a
// conflict and stops preparation before a candidate is created; the conflict
// details match Apply's shape. Nothing is merged automatically.

func forceGitBytes(ctx context.Context, binary, dir string, timeout time.Duration, args ...string) ([]byte, error) {
	if timeout <= 0 {
		timeout = defaultWorktreeGitTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	hardened := append([]string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null"}, args...)
	cmd := exec.CommandContext(runCtx, services.GitBinary(binary), hardened...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = services.GitEnv()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if runCtx.Err() != nil {
			return nil, runCtx.Err()
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, errors.New(msg)
	}
	return stdout.Bytes(), nil
}

func extractGitArchive(ctx context.Context, binary, repoRoot, ref, dest string, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = defaultWorktreeGitTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	hardened := []string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "archive", "--format=tar", ref}
	cmd := exec.CommandContext(runCtx, services.GitBinary(binary), hardened...)
	cmd.Dir = repoRoot
	cmd.Env = services.GitEnv()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	extractErr := agent.ExtractArchive(stdout, dest)
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if runCtx.Err() != nil {
		return runCtx.Err()
	}
	if extractErr != nil {
		return extractErr
	}
	if waitErr != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = waitErr.Error()
		}
		return errors.New(msg)
	}
	return nil
}

func candidateInsideRoot(root, rel string) (string, error) {
	if !safeRepoPath(rel) || strings.HasPrefix(rel, "/") || strings.Contains(rel, "..") {
		return "", fmt.Errorf("unsafe candidate path %q", rel)
	}
	full := filepath.Join(root, filepath.FromSlash(rel))
	cleanRoot := filepath.Clean(root)
	cleanFull := filepath.Clean(full)
	if cleanFull != cleanRoot && !strings.HasPrefix(cleanFull, cleanRoot+string(filepath.Separator)) {
		return "", fmt.Errorf("candidate path escapes disposable copy: %q", rel)
	}
	return cleanFull, nil
}

func applyCandidateFileChange(ctx context.Context, gitBinary, repoRoot, candidateRoot, branch string, ch fileChange, timeout time.Duration) error {
	full, err := candidateInsideRoot(candidateRoot, ch.path)
	if err != nil {
		return err
	}
	if ch.status == "D" {
		if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	content, err := forceGitBytes(ctx, gitBinary, repoRoot, timeout, "show", branch+":"+ch.path)
	if err != nil {
		return fmt.Errorf("read %s from %s: %w", ch.path, branch, err)
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if existing, serr := os.Lstat(full); serr == nil && existing.Mode().IsRegular() {
		mode = existing.Mode().Perm()
	}
	if treeOut, terr := forceGitBytes(ctx, gitBinary, repoRoot, timeout, "ls-tree", branch, "--", ch.path); terr == nil {
		if strings.HasPrefix(strings.TrimSpace(string(treeOut)), "100755") {
			mode = 0o755
		}
	}
	if existing, serr := os.Lstat(full); serr == nil && !existing.Mode().IsRegular() {
		if rerr := os.RemoveAll(full); rerr != nil {
			return rerr
		}
	}
	return os.WriteFile(full, content, mode)
}

// PrepareVerificationCandidate creates a disposable combined snapshot of the
// selected private branches for one Force run. Empty workerIDs selects every
// private branch of the run. Conflicts and protected/unsafe paths stop before
// any candidate directory is created; the workspace is never mutated.
func (r *Runtime) PrepareVerificationCandidate(ctx context.Context, runID string, workerIDs []string) (*agent.PreparedCandidate, error) {
	return r.prepareVerificationCandidate(ctx, runID, workerIDs, false)
}

func (r *Runtime) prepareVerificationCandidate(ctx context.Context, runID string, workerIDs []string, allowActive bool) (*agent.PreparedCandidate, error) {
	if r.deps.Queries == nil || r.deps.Worktrees == nil {
		return nil, services.UnprocessableErr("Force runtime is not configured")
	}
	run, err := r.deps.Queries.GetForceRun(ctx, strings.TrimSpace(runID))
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, services.NotFoundErr("Force run not found")
		}
		return nil, err
	}
	if !allowActive && isActiveRunStatus(run.Status) {
		return nil, services.ConflictErr("Force run is not finished")
	}
	members, err := r.deps.Queries.ListForceMembers(ctx, run.ID)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]*db.ForceMember, len(members))
	privates := make([]*db.ForceMember, 0, len(members))
	for i := range members {
		byID[members[i].ID] = &members[i]
		if members[i].Role == "private" {
			privates = append(privates, &members[i])
		}
	}
	selected := make([]*db.ForceMember, 0, len(privates))
	if len(workerIDs) == 0 {
		for _, m := range privates {
			if m.BranchName != nil && strings.TrimSpace(*m.BranchName) != "" {
				selected = append(selected, m)
			}
		}
		if len(selected) == 0 {
			return nil, services.UnprocessableErr("Force run has no private branches to verify")
		}
	} else {
		seen := make(map[string]bool, len(workerIDs))
		for _, raw := range workerIDs {
			id := strings.TrimSpace(raw)
			if id == "" {
				return nil, services.ValidationErr("worker_ids must not contain blank ids")
			}
			if seen[id] {
				continue
			}
			seen[id] = true
			m := byID[id]
			if m == nil {
				return nil, services.NotFoundErr("Member not found: %s", id)
			}
			if m.Role != "private" {
				return nil, services.ValidationErr("Only private branches can be verified (got %s)", m.Name)
			}
			if m.BranchName == nil || strings.TrimSpace(*m.BranchName) == "" {
				return nil, services.UnprocessableErr("%s has no branch to verify", m.Name)
			}
			selected = append(selected, m)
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

	type branchPlan struct {
		member    *db.ForceMember
		branch    string
		tipCommit string
		changes   []fileChange
	}
	plans := make([]branchPlan, 0, len(selected))
	for _, m := range selected {
		branch := strings.TrimSpace(*m.BranchName)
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
		tipBytes, terr := forceGitBytes(ctx, gitBinary, repoRoot, timeout, "rev-parse", branch)
		if terr != nil {
			return nil, terr
		}
		out, _, derr := services.RunGit(ctx, gitBinary, repoRoot, timeout, nil,
			"diff", "--name-status", "-z", "--no-renames", head, branch)
		if derr != nil {
			return nil, derr
		}
		changes := parseNameStatusZ(out)
		for _, ch := range changes {
			if err := validateApplyPath(ch.path); err != nil {
				return nil, err
			}
		}
		plans = append(plans, branchPlan{
			member: m, branch: branch, tipCommit: strings.TrimSpace(string(tipBytes)), changes: changes,
		})
	}

	// Conflicts: any path changed by more than one selected branch. Report and
	// stop before creating a disposable candidate.
	owners := make(map[string][]string)
	order := make([]string, 0)
	for _, p := range plans {
		for _, ch := range p.changes {
			if _, ok := owners[ch.path]; !ok {
				order = append(order, ch.path)
			}
			owners[ch.path] = append(owners[ch.path], p.member.ID)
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
			Message: fmt.Sprintf("Selected private branches conflict on %d path(s); verification cannot build a combined candidate", len(conflicts)),
			Details: map[string]any{"conflicts": conflicts},
		}
	}

	tempDir, err := os.MkdirTemp("", "vibe-verify-force-*")
	if err != nil {
		return nil, err
	}
	cleanup := func() error { return os.RemoveAll(tempDir) }
	if err := os.Chmod(tempDir, 0o700); err != nil {
		_ = cleanup()
		return nil, err
	}
	if err := extractGitArchive(ctx, gitBinary, repoRoot, head, tempDir, timeout); err != nil {
		_ = cleanup()
		return nil, fmt.Errorf("extract workspace base: %w", err)
	}
	for _, p := range plans {
		for _, ch := range p.changes {
			if err := applyCandidateFileChange(ctx, gitBinary, repoRoot, tempDir, p.branch, ch, timeout); err != nil {
				_ = cleanup()
				return nil, err
			}
		}
	}
	digest, err := agent.DigestCandidateDir(tempDir)
	if err != nil {
		_ = cleanup()
		return nil, err
	}
	branches := make([]agent.CandidateBranch, 0, len(plans))
	for _, p := range plans {
		branches = append(branches, agent.CandidateBranch{
			MemberID: p.member.ID, Name: p.member.Name, Branch: p.branch, TipCommit: p.tipCommit,
		})
	}
	closed := false
	identity := agent.CandidateIdentity{
		Kind: "force", WorkspaceID: ws.ID, BaseCommit: head,
		CandidateDigest: digest, WorkingDiffDigest: digest, Branches: branches,
	}
	return agent.NewPreparedCandidate(tempDir, identity, func() error {
		if closed {
			return nil
		}
		closed = true
		return os.RemoveAll(tempDir)
	}), nil
}

// PrepareCandidate is the short alias for PrepareVerificationCandidate.
func (r *Runtime) PrepareCandidate(ctx context.Context, runID string, workerIDs []string) (*agent.PreparedCandidate, error) {
	return r.PrepareVerificationCandidate(ctx, runID, workerIDs)
}

// VerifyCandidate prepares a disposable combined Force candidate, runs the
// independent checks (always cleaning the candidate up), and returns the
// bounded evidence report. It never applies branches or mutates the workspace.
func (r *Runtime) VerifyCandidate(ctx context.Context, runID string, workerIDs []string, req agent.VerificationRequest) (*agent.VerificationReport, error) {
	return r.verifyCandidate(ctx, runID, workerIDs, req, false)
}

func (r *Runtime) verifyCandidate(ctx context.Context, runID string, workerIDs []string, req agent.VerificationRequest, allowActive bool) (*agent.VerificationReport, error) {
	prepared, err := r.prepareVerificationCandidate(ctx, runID, workerIDs, allowActive)
	if err != nil {
		return nil, err
	}
	if req.Policy == (policy.Config{}) {
		req.Policy = r.deps.Policy
		if r.deps.Settings != nil {
			req.Policy.ShellEnabled = r.deps.Settings.Snapshot().ShellEnabled
		}
	}
	if req.Rules == nil {
		req.Rules = r.deps.Rules
	}
	if req.SandboxMode == "" && r.deps.Settings != nil {
		req.SandboxMode = r.deps.Settings.Snapshot().SandboxMode
	}
	req.Prepared = prepared
	return agent.VerifyCandidate(ctx, req)
}
