package services

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// DefaultGitTimeout bounds one git command run through RunGit when the caller
// passes a non-positive timeout.
const DefaultGitTimeout = 15 * time.Second

// gitHardening is applied to every app-run git command. Repository hooks and
// fsmonitor never run: both execute commands named by files inside an
// untrusted folder. Use -c flags rather than GIT_CONFIG_* env vars so PR push
// auth (GIT_CONFIG_COUNT in pr.go) is preserved.
var gitHardening = []string{
	"-c", "core.fsmonitor=false",
	"-c", "core.hooksPath=/dev/null",
}

// gitArgs prepends gitHardening to args without mutating either slice.
func gitArgs(args []string) []string {
	out := make([]string, 0, len(gitHardening)+len(args))
	out = append(out, gitHardening...)
	return append(out, args...)
}

// ErrNotGitRepository is returned by RepoRoot when the directory is not inside
// a git work tree.
var ErrNotGitRepository = errors.New("not a git repository")

// Exported ServiceError constructors for sibling packages (internal/force) so
// their errors map to the same HTTP statuses as the services layer.
func ValidationErr(format string, args ...any) error {
	return validationErr(format, args...)
}

func UnprocessableErr(format string, args ...any) error {
	return unprocessableErr(format, args...)
}

func NotFoundErr(format string, args ...any) error {
	return notFoundErr(format, args...)
}

func ConflictErr(format string, args ...any) error {
	return conflictErr(format, args...)
}

// GitBinary returns binary, or "git" when it is blank.
func GitBinary(binary string) string {
	if strings.TrimSpace(binary) == "" {
		return "git"
	}
	return binary
}

// GitEnv returns the scrubbed git environment: it keeps the user's git
// config/identity but drops variables that could redirect git to another
// repository, install external diff programs, or prompt/paginate. Extra
// KEY=VALUE entries are appended last.
func GitEnv(extra ...string) []string {
	blocked := map[string]bool{
		"GIT_DIR":                          true,
		"GIT_WORK_TREE":                    true,
		"GIT_INDEX_FILE":                   true,
		"GIT_OBJECT_DIRECTORY":             true,
		"GIT_ALTERNATE_OBJECT_DIRECTORIES": true,
		"GIT_COMMON_DIR":                   true,
		"GIT_EXTERNAL_DIFF":                true,
		"GIT_DIFF_OPTS":                    true,
		"GIT_PAGER":                        true,
		"GIT_TERMINAL_PROMPT":              true,
		"GIT_OPTIONAL_LOCKS":               true,
	}
	env := make([]string, 0, len(os.Environ())+len(extra)+5)
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if blocked[key] {
			continue
		}
		env = append(env, entry)
	}
	env = append(env,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_PAGER=cat",
		"GIT_EXTERNAL_DIFF=",
		"GIT_OPTIONAL_LOCKS=0",
	)
	return append(env, extra...)
}

// RunGit runs one git command in dir (the current directory when dir is empty)
// with the scrubbed git environment and a timeout. It returns stdout, stderr
// and an error whose message is the first stderr line (or "git <subcommand>
// timed out").
func RunGit(ctx context.Context, binary, dir string, timeout time.Duration, extraEnv []string, args ...string) (string, string, error) {
	if timeout <= 0 {
		timeout = DefaultGitTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, GitBinary(binary), gitArgs(args)...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = GitEnv(extraEnv...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		if runCtx.Err() == context.DeadlineExceeded {
			sub := "command"
			if len(args) > 0 {
				sub = args[0]
			}
			return stdout.String(), stderr.String(), fmt.Errorf("git %s timed out", sub)
		}
		if ctx.Err() != nil {
			return stdout.String(), stderr.String(), ctx.Err()
		}
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return stdout.String(), stderr.String(), errors.New(firstLine(msg))
		}
	}
	return stdout.String(), stderr.String(), err
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

// RepoRoot resolves the git top-level directory for dir. It returns
// ErrNotGitRepository when dir is not inside a git work tree.
func RepoRoot(ctx context.Context, binary, dir string) (string, error) {
	out, _, err := RunGit(ctx, binary, dir, DefaultGitTimeout, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "not a git repository") || strings.Contains(lower, "not a git") {
			return "", ErrNotGitRepository
		}
		return "", err
	}
	root := strings.TrimSpace(out)
	if root == "" {
		return "", ErrNotGitRepository
	}
	return root, nil
}

// HeadCommit returns HEAD's commit SHA in dir, or "" when HEAD is unborn (a
// fresh repository with no commits).
func HeadCommit(ctx context.Context, binary, dir string) (string, error) {
	out, stderr, err := RunGit(ctx, binary, dir, DefaultGitTimeout, nil, "rev-parse", "--verify", "--quiet", "HEAD")
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && strings.TrimSpace(stderr) == "" {
			return "", nil
		}
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// IsWorkTreeDirty reports whether dir's work tree has staged, unstaged or
// untracked changes. Ignored files do not count.
func IsWorkTreeDirty(ctx context.Context, binary, dir string) (bool, error) {
	out, _, err := RunGit(ctx, binary, dir, DefaultGitTimeout, nil,
		"status", "--porcelain", "--untracked-files=normal")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != "", nil
}

// CheckpointCommit stages every staged, unstaged and untracked change in dir
// and commits it to the local HEAD with the app identity (continuous work:
// nothing is pushed, and the checkpoint is a normal commit the user can
// reset). Returns false when the tree was already clean or there was nothing
// to commit.
func CheckpointCommit(ctx context.Context, binary, dir, message string) (bool, error) {
	dirty, err := IsWorkTreeDirty(ctx, binary, dir)
	if err != nil || !dirty {
		return false, err
	}
	if _, _, err := RunGit(ctx, binary, dir, DefaultGitTimeout, nil, "add", "-A"); err != nil {
		return false, fmt.Errorf("git add -A: %w", err)
	}
	out, _, err := RunGit(ctx, binary, dir, DefaultGitTimeout, nil,
		"-c", "user.name="+snapshotIdentityName,
		"-c", "user.email="+snapshotIdentityEmail,
		"commit", "-m", message)
	if err != nil {
		// A concurrent commit that emptied the work tree is not a failure.
		if strings.Contains(out, "nothing to commit") {
			return false, nil
		}
		return false, fmt.Errorf("git commit: %w", err)
	}
	return true, nil
}

// DetachedSnapshotCommit creates a detached commit object containing the
// current working tree and index (tracked + untracked non-ignored files,
// minus any path for which skipPath returns true) parented on HEAD, without
// moving HEAD, modifying any branch, or touching the real Git index.
//
// When the resulting tree matches HEAD^{tree}, it returns HEAD with created=false
// so clean trees (or trees whose only changes are skipped secrets) do not
// allocate a redundant commit.
func DetachedSnapshotCommit(ctx context.Context, binary, dir, message string, skipPath func(rel string) bool) (string, bool, error) {
	head, err := HeadCommit(ctx, binary, dir)
	if err != nil {
		return "", false, err
	}
	if head == "" {
		return "", false, errors.New("repository has no commits yet")
	}

	idxOut, _, err := RunGit(ctx, binary, dir, DefaultGitTimeout, nil, "rev-parse", "--git-path", "index")
	if err != nil {
		return "", false, err
	}
	indexPath := strings.TrimSpace(idxOut)
	if !filepath.IsAbs(indexPath) {
		indexPath = filepath.Join(dir, indexPath)
	}

	tmpDir, err := os.MkdirTemp("", "vibe-detached-index-")
	if err != nil {
		return "", false, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()
	tmpIndex := filepath.Join(tmpDir, "index")
	if data, readErr := os.ReadFile(indexPath); readErr == nil {
		if writeErr := os.WriteFile(tmpIndex, data, 0o600); writeErr != nil {
			return "", false, writeErr
		}
	}
	env := []string{"GIT_INDEX_FILE=" + tmpIndex}

	// Stage tracked modifications and deletions in the temporary index only.
	if _, _, err := RunGit(ctx, binary, dir, DefaultGitTimeout, env, "add", "-u"); err != nil {
		return "", false, fmt.Errorf("git add -u: %w", err)
	}

	// Stage untracked non-ignored files unless excluded by skipPath.
	untrackedOut, _, err := RunGit(ctx, binary, dir, DefaultGitTimeout, env,
		"ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return "", false, fmt.Errorf("git ls-files --others: %w", err)
	}
	var allowedUntracked []string
	for _, rel := range strings.Split(untrackedOut, "\x00") {
		if rel == "" {
			continue
		}
		if skipPath != nil && skipPath(rel) {
			continue
		}
		allowedUntracked = append(allowedUntracked, rel)
	}
	if len(allowedUntracked) > 0 {
		if err := runGitWithStdin(ctx, binary, dir, DefaultGitTimeout, env,
			strings.Join(allowedUntracked, "\x00")+"\x00",
			"add", "--pathspec-from-file=-", "--pathspec-file-nul"); err != nil {
			return "", false, fmt.Errorf("git add untracked: %w", err)
		}
	}

	// Ensure protected files cannot enter the snapshot even if tracked.
	if skipPath != nil {
		trackedOut, _, err := RunGit(ctx, binary, dir, DefaultGitTimeout, env, "ls-files", "-z")
		if err != nil {
			return "", false, fmt.Errorf("git ls-files: %w", err)
		}
		var excludedTracked []string
		for _, rel := range strings.Split(trackedOut, "\x00") {
			if rel != "" && skipPath(rel) {
				excludedTracked = append(excludedTracked, rel)
			}
		}
		if len(excludedTracked) > 0 {
			if err := runGitWithStdin(ctx, binary, dir, DefaultGitTimeout, env,
				strings.Join(excludedTracked, "\x00")+"\x00",
				"rm", "--cached", "--ignore-unmatch", "-q", "--pathspec-from-file=-", "--pathspec-file-nul"); err != nil {
				return "", false, fmt.Errorf("git rm --cached protected: %w", err)
			}
		}
	}

	treeOut, _, err := RunGit(ctx, binary, dir, DefaultGitTimeout, env, "write-tree")
	if err != nil {
		return "", false, fmt.Errorf("git write-tree: %w", err)
	}
	tree := strings.TrimSpace(treeOut)

	headTreeOut, _, err := RunGit(ctx, binary, dir, DefaultGitTimeout, nil, "rev-parse", "HEAD^{tree}")
	if err == nil && strings.TrimSpace(headTreeOut) == tree {
		return head, false, nil
	}

	commitOut, _, err := RunGit(ctx, binary, dir, DefaultGitTimeout, nil,
		"-c", "user.name="+snapshotIdentityName,
		"-c", "user.email="+snapshotIdentityEmail,
		"commit-tree", tree, "-p", head, "-m", message)
	if err != nil {
		return "", false, fmt.Errorf("git commit-tree: %w", err)
	}
	return strings.TrimSpace(commitOut), true, nil
}

func runGitWithStdin(ctx context.Context, binary, dir string, timeout time.Duration, extraEnv []string, stdin string, args ...string) error {
	if timeout <= 0 {
		timeout = DefaultGitTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, GitBinary(binary), gitArgs(args)...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = GitEnv(extraEnv...)
	cmd.Stdin = strings.NewReader(stdin)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return errors.New(firstLine(msg))
		}
		return err
	}
	return nil
}

// BranchExists reports whether the local branch refs/heads/<branch> exists.
func BranchExists(ctx context.Context, binary, dir, branch string) (bool, error) {
	_, stderr, err := RunGit(ctx, binary, dir, DefaultGitTimeout, nil,
		"show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 && strings.TrimSpace(stderr) == "" {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// ListBranches returns local branch names matching the glob pattern (e.g.
// "vibe/force-fr_1/*"), sorted by git.
func ListBranches(ctx context.Context, binary, dir, pattern string) ([]string, error) {
	out, _, err := RunGit(ctx, binary, dir, DefaultGitTimeout, nil,
		"for-each-ref", "--format=%(refname:short)", "refs/heads/"+pattern)
	if err != nil {
		return nil, err
	}
	return splitLines(out), nil
}

// ListWorktrees returns the worktree paths registered in the repository at dir
// (the main worktree first, as reported by `git worktree list --porcelain`).
func ListWorktrees(ctx context.Context, binary, dir string) ([]string, error) {
	out, _, err := RunGit(ctx, binary, dir, DefaultGitTimeout, nil, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0)
	for _, line := range strings.Split(out, "\n") {
		if path, ok := strings.CutPrefix(line, "worktree "); ok && strings.TrimSpace(path) != "" {
			paths = append(paths, strings.TrimSpace(path))
		}
	}
	return paths, nil
}

// PruneWorktrees drops stale worktree administrative entries (`git worktree prune`).
func PruneWorktrees(ctx context.Context, binary, dir string) error {
	_, _, err := RunGit(ctx, binary, dir, DefaultGitTimeout, nil, "worktree", "prune")
	return err
}

// DeleteBranch force-deletes a local branch (`git branch -D`). Callers pass
// validated branch names (never starting with "-").
func DeleteBranch(ctx context.Context, binary, dir, branch string) error {
	_, _, err := RunGit(ctx, binary, dir, DefaultGitTimeout, nil, "branch", "-D", branch)
	return err
}

func splitLines(out string) []string {
	lines := make([]string, 0)
	for _, line := range strings.Split(out, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			lines = append(lines, trimmed)
		}
	}
	return lines
}
