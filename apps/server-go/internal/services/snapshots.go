package services

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

const (
	// snapshotGitTimeout bounds each git plumbing command.
	snapshotGitTimeout = 15 * time.Second
	// DiffPreviewCapBytes is the 250 KB unified-diff preview cap (docs/API.md
	// §5.8, PRD.md §5.1 H1).
	DiffPreviewCapBytes = 250 * 1024
	// snapshotIdentity is used for the snapshot commit objects only (they never
	// land on a branch); it keeps capture working when the user has no git
	// identity configured.
	snapshotIdentityName  = "Mothership Vibe"
	snapshotIdentityEmail = "vibe@localhost"
)

// TurnSnapshotDTO is the public turn snapshot shape.
type TurnSnapshotDTO struct {
	ID          string  `json:"id"`
	WorkspaceID string  `json:"workspace_id"`
	SessionID   string  `json:"session_id"`
	RunID       *string `json:"run_id"`
	SnapshotRef string  `json:"snapshot_ref"`
	BaseHead    string  `json:"base_head"`
	RevertedAt  *string `json:"reverted_at"`
	CreatedAt   string  `json:"created_at"`
}

// RevertInput is the body of POST /workspaces/{id}/revert (docs/API.md §5.11).
type RevertInput struct {
	TurnSnapshotID string `json:"turn_snapshot_id"`
	Confirm        bool   `json:"confirm"`
}

// RevertResult is the 200 body of POST /workspaces/{id}/revert.
type RevertResult struct {
	TurnSnapshotID string `json:"turn_snapshot_id"`
	RevertedAt     string `json:"reverted_at"`
	Head           string `json:"head"`
	Clean          bool   `json:"clean"`
}

// DiffOptions selects what GET /workspaces/{id}/diff compares.
type DiffOptions struct {
	// Staged diffs the index against HEAD (ignored when TurnSnapshotID is set).
	Staged bool
	// TurnSnapshotID diffs the working tree since that pre-turn snapshot.
	TurnSnapshotID string
}

// DiffLine is one line inside a unified-diff hunk.
type DiffLine struct {
	Kind string `json:"kind"` // add | del | context
	Text string `json:"text"`
}

// DiffHunk is one unified-diff hunk.
type DiffHunk struct {
	Header string     `json:"header"`
	Lines  []DiffLine `json:"lines"`
}

// DiffFile is one changed file in the diff review payload.
type DiffFile struct {
	Path      string     `json:"path"`
	Status    string     `json:"status"` // added | modified | deleted
	Additions int        `json:"additions"`
	Deletions int        `json:"deletions"`
	Collapsed bool       `json:"collapsed"`
	Hunks     []DiffHunk `json:"hunks,omitempty"`
}

// DiffResult is the 200 body of GET /workspaces/{id}/diff (docs/API.md §5.8).
type DiffResult struct {
	WorkspaceID    string     `json:"workspace_id"`
	SnapshotID     string     `json:"snapshot_id"`
	Head           string     `json:"head"`
	Branch         string     `json:"branch"`
	Clean          bool       `json:"clean"`
	Truncated      bool       `json:"truncated"`
	Bytes          int        `json:"bytes"`
	Files          []DiffFile `json:"files"`
	CollapsedFiles []DiffFile `json:"collapsed_files"`
	TurnSnapshotID string     `json:"turn_snapshot_id,omitempty"`
}

// SnapshotService captures per-turn git tree snapshots, reverts turns and
// computes snapshot-bound diffs (PRD.md §5.1 C5/H1, Flow 7).
//
// Snapshot representation: snapshot_ref is a stash-style commit stored in the
// repository's object database — its tree is the pre-turn working tree
// (tracked + untracked non-ignored files, via a temporary index), its first
// parent is HEAD (base_head; none when HEAD is unborn) and its second parent is
// a commit of the pre-turn index. Reverting therefore restores both the working
// tree and the index exactly.
type SnapshotService struct {
	q         *db.Queries
	gitBinary string
	// mu serializes capture/revert/diff plumbing so a revert never races a
	// capture on the same repository.
	mu sync.Mutex
}

// NewSnapshotService wires the snapshot service.
func NewSnapshotService(q *db.Queries) *SnapshotService {
	return &SnapshotService{q: q, gitBinary: "git"}
}

func toTurnSnapshotDTO(t *db.TurnSnapshot) TurnSnapshotDTO {
	return TurnSnapshotDTO{
		ID:          t.ID,
		WorkspaceID: t.WorkspaceID,
		SessionID:   t.SessionID,
		RunID:       t.RunID,
		SnapshotRef: t.SnapshotRef,
		BaseHead:    t.BaseHead,
		RevertedAt:  t.RevertedAt,
		CreatedAt:   t.CreatedAt,
	}
}

// ---------------------------------------------------------------------------
// git plumbing
// ---------------------------------------------------------------------------

// snapshotGitEnv keeps the user's git config/identity but drops variables that
// could redirect git to another repository, install external diff programs, or
// prompt/paginate.
func snapshotGitEnv(extra ...string) []string {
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

// git runs one git command in dir and returns stdout, stderr and the error.
func (s *SnapshotService) git(ctx context.Context, dir string, extraEnv []string, args ...string) (string, string, error) {
	runCtx, cancel := context.WithTimeout(ctx, snapshotGitTimeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, s.gitBinary, args...)
	cmd.Dir = dir
	cmd.Env = snapshotGitEnv(extraEnv...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		if runCtx.Err() == context.DeadlineExceeded {
			return stdout.String(), stderr.String(), fmt.Errorf("git %s timed out", args[0])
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

// gitCapped is like git but keeps at most limit bytes of stdout and reports the
// total number of bytes git produced.
func (s *SnapshotService) gitCapped(ctx context.Context, dir string, limit int, args ...string) (stdout []byte, total int, stderr string, err error) {
	runCtx, cancel := context.WithTimeout(ctx, snapshotGitTimeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, s.gitBinary, args...)
	cmd.Dir = dir
	cmd.Env = snapshotGitEnv()
	buf := &cappedBytes{limit: limit}
	var errBuf bytes.Buffer
	cmd.Stdout = buf
	cmd.Stderr = &errBuf
	err = cmd.Run()
	if err != nil {
		if msg := strings.TrimSpace(errBuf.String()); msg != "" {
			err = errors.New(firstLine(msg))
		}
	}
	return buf.buf, buf.total, errBuf.String(), err
}

// cappedBytes keeps the first limit bytes written and counts the rest.
type cappedBytes struct {
	buf   []byte
	limit int
	total int
}

func (b *cappedBytes) Write(p []byte) (int, error) {
	b.total += len(p)
	if remaining := b.limit - len(b.buf); remaining > 0 {
		if len(p) > remaining {
			b.buf = append(b.buf, p[:remaining]...)
		} else {
			b.buf = append(b.buf, p...)
		}
	}
	return len(p), nil
}

// repoRoot resolves the git repository root for a workspace folder.
func (s *SnapshotService) repoRoot(ctx context.Context, dir string) (string, error) {
	out, _, err := s.git(ctx, dir, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "not a git repository") || strings.Contains(lower, "not a git") {
			return "", &ServiceError{Kind: ErrUnprocessable, Message: "Workspace is not a git repository"}
		}
		return "", &ServiceError{Kind: ErrUnprocessable, Message: "git repository could not be inspected: " + err.Error()}
	}
	root := strings.TrimSpace(out)
	if root == "" {
		return "", &ServiceError{Kind: ErrUnprocessable, Message: "Workspace is not a git repository"}
	}
	return root, nil
}

// head returns HEAD's commit SHA, or "" when HEAD is unborn (fresh repo).
func (s *SnapshotService) head(ctx context.Context, repoRoot string) string {
	out, _, err := s.git(ctx, repoRoot, nil, "rev-parse", "--verify", "--quiet", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// emptyTree returns the empty-tree object hash for the repository's object
// format (writing the object so it can be used as a diff base).
func (s *SnapshotService) emptyTree(ctx context.Context, repoRoot string) (string, error) {
	runCtx, cancel := context.WithTimeout(ctx, snapshotGitTimeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, s.gitBinary, "hash-object", "-t", "tree", "-w", "--stdin")
	cmd.Dir = repoRoot
	cmd.Env = snapshotGitEnv()
	cmd.Stdin = strings.NewReader("")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git hash-object: %s", firstLine(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

// workTreeTree writes a tree object for the current working tree (tracked +
// untracked non-ignored files, respecting .gitignore) using a temporary copy of
// the index so the real index is never touched.
func (s *SnapshotService) workTreeTree(ctx context.Context, repoRoot string) (string, error) {
	idxOut, _, err := s.git(ctx, repoRoot, nil, "rev-parse", "--git-path", "index")
	if err != nil {
		return "", err
	}
	indexPath := strings.TrimSpace(idxOut)
	if !filepath.IsAbs(indexPath) {
		indexPath = filepath.Join(repoRoot, indexPath)
	}
	tmpDir, err := os.MkdirTemp("", "vibe-snapshot-index-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()
	tmpIndex := filepath.Join(tmpDir, "index")
	if data, readErr := os.ReadFile(indexPath); readErr == nil {
		if writeErr := os.WriteFile(tmpIndex, data, 0o600); writeErr != nil {
			return "", writeErr
		}
	}
	env := []string{"GIT_INDEX_FILE=" + tmpIndex}
	if _, _, err := s.git(ctx, repoRoot, env, "add", "-A"); err != nil {
		return "", fmt.Errorf("git add -A: %w", err)
	}
	out, _, err := s.git(ctx, repoRoot, env, "write-tree")
	if err != nil {
		return "", fmt.Errorf("git write-tree: %w", err)
	}
	return strings.TrimSpace(out), nil
}

// commitTree creates a commit object for tree with the given parents.
func (s *SnapshotService) commitTree(ctx context.Context, repoRoot, tree, message string, parents ...string) (string, error) {
	args := []string{
		"-c", "user.name=" + snapshotIdentityName,
		"-c", "user.email=" + snapshotIdentityEmail,
		"commit-tree", tree,
	}
	for _, p := range parents {
		if p != "" {
			args = append(args, "-p", p)
		}
	}
	args = append(args, "-m", message)
	out, _, err := s.git(ctx, repoRoot, nil, args...)
	if err != nil {
		return "", fmt.Errorf("git commit-tree: %w", err)
	}
	return strings.TrimSpace(out), nil
}

// ---------------------------------------------------------------------------
// Capture
// ---------------------------------------------------------------------------

// Capture snapshots the workspace repository's working tree and index before a
// turn runs and records a turn_snapshots row bound to (workspace, session, run).
func (s *SnapshotService) Capture(ctx context.Context, workspaceID, sessionID, runID string) (*TurnSnapshotDTO, error) {
	if strings.TrimSpace(workspaceID) == "" || strings.TrimSpace(sessionID) == "" {
		return nil, validationErr("workspace_id and session_id are required")
	}
	ws, err := s.q.GetWorkspace(ctx, workspaceID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Workspace not found")
		}
		return nil, err
	}
	if _, err := s.q.GetSession(ctx, sessionID); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Session not found")
		}
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	repoRoot, err := s.repoRoot(ctx, ws.LocalPath)
	if err != nil {
		return nil, err
	}
	baseHead := s.head(ctx, repoRoot)

	// Pre-turn index tree (real index).
	indexTreeOut, _, err := s.git(ctx, repoRoot, nil, "write-tree")
	if err != nil {
		return nil, unprocessableErr("Index could not be snapshotted: %s", err.Error())
	}
	indexTree := strings.TrimSpace(indexTreeOut)

	// Pre-turn working tree (tracked + untracked non-ignored files).
	workTree, err := s.workTreeTree(ctx, repoRoot)
	if err != nil {
		return nil, unprocessableErr("Working tree could not be snapshotted: %s", err.Error())
	}

	indexCommit, err := s.commitTree(ctx, repoRoot, indexTree, "vibe snapshot index", baseHead)
	if err != nil {
		return nil, err
	}
	snapshotRef, err := s.commitTree(ctx, repoRoot, workTree, "vibe turn snapshot", baseHead, indexCommit)
	if err != nil {
		return nil, err
	}

	row := &db.TurnSnapshot{
		WorkspaceID: workspaceID,
		SessionID:   sessionID,
		SnapshotRef: snapshotRef,
		BaseHead:    baseHead,
		CreatedAt:   nowStamp(),
	}
	if strings.TrimSpace(runID) != "" {
		row.RunID = &runID
	}
	if err := s.q.CreateTurnSnapshot(ctx, row); err != nil {
		return nil, err
	}
	dto := toTurnSnapshotDTO(row)
	return &dto, nil
}

func nowStamp() string {
	return time.Now().UTC().Truncate(time.Millisecond).Format("2006-01-02T15:04:05.000Z")
}

// ---------------------------------------------------------------------------
// Revert
// ---------------------------------------------------------------------------

// Revert restores the workspace repository's working tree and index to the
// pre-turn state captured by turnSnapshotID (PRD.md Flow 7).
//
// Guards (all 409 CONFLICT, tree untouched): snapshot from another workspace,
// already reverted, HEAD moved since the snapshot, a newer un-reverted turn
// snapshot exists in the workspace, or the snapshot objects are missing.
func (s *SnapshotService) Revert(ctx context.Context, workspaceID string, in RevertInput) (*RevertResult, error) {
	if strings.TrimSpace(in.TurnSnapshotID) == "" {
		return nil, validationErr("turn_snapshot_id is required")
	}
	if !in.Confirm {
		return nil, validationErr("confirm must be true to revert a turn")
	}
	ws, err := s.q.GetWorkspace(ctx, workspaceID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Workspace not found")
		}
		return nil, err
	}
	snap, err := s.q.GetTurnSnapshot(ctx, in.TurnSnapshotID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Turn snapshot not found")
		}
		return nil, err
	}
	if snap.WorkspaceID != workspaceID {
		return nil, conflictErr("Turn snapshot does not belong to this workspace")
	}
	if snap.RevertedAt != nil {
		return nil, conflictErr("Turn snapshot was already reverted")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	repoRoot, err := s.repoRoot(ctx, ws.LocalPath)
	if err != nil {
		return nil, err
	}
	if currentHead := s.head(ctx, repoRoot); currentHead != snap.BaseHead {
		return nil, conflictErr("HEAD has moved since this snapshot was taken")
	}
	newer, err := s.q.HasNewerTurnSnapshot(ctx, workspaceID, snap.CreatedAt, snap.ID)
	if err != nil {
		return nil, err
	}
	if newer {
		return nil, conflictErr("A later turn has run since this snapshot; revert the latest turn first")
	}
	if _, _, err := s.git(ctx, repoRoot, nil, "cat-file", "-e", snap.SnapshotRef+"^{commit}"); err != nil {
		return nil, conflictErr("Snapshot objects are missing from the repository")
	}
	workTree, _, err := s.git(ctx, repoRoot, nil, "rev-parse", snap.SnapshotRef+"^{tree}")
	if err != nil {
		return nil, conflictErr("Snapshot objects are missing from the repository")
	}
	workTree = strings.TrimSpace(workTree)
	// The pre-turn index tree is the snapshot commit's second parent; fall back
	// to the working-tree tree for snapshots created without one.
	indexTree := workTree
	if out, _, ierr := s.git(ctx, repoRoot, nil, "rev-parse", snap.SnapshotRef+"^2^{tree}"); ierr == nil {
		if t := strings.TrimSpace(out); t != "" {
			indexTree = t
		}
	}

	// Files that appeared since the snapshot (tracked or untracked) are deleted
	// explicitly: git's tree reset only restores paths present in the tree.
	currentTree, err := s.workTreeTree(ctx, repoRoot)
	if err != nil {
		return nil, unprocessableErr("Working tree could not be inspected: %s", err.Error())
	}
	statusOut, _, err := s.git(ctx, repoRoot, nil, "diff-tree", "-r", "--name-status", "-z", "--no-renames", workTree, currentTree)
	if err != nil {
		return nil, err
	}
	for _, entry := range parseNameStatusZ(statusOut) {
		if entry.status != "A" {
			continue
		}
		if err := removeRepoFile(repoRoot, entry.path); err != nil {
			return nil, fmt.Errorf("revert could not remove %s: %w", entry.path, err)
		}
	}

	// Index = snapshot working tree, then force-write every snapshot file to
	// disk (overwriting anything left in the way), then restore the pre-turn
	// index.
	if _, _, err := s.git(ctx, repoRoot, nil, "read-tree", "--reset", workTree); err != nil {
		return nil, fmt.Errorf("revert read-tree: %w", err)
	}
	if _, _, err := s.git(ctx, repoRoot, nil, "checkout-index", "-a", "-f"); err != nil {
		return nil, fmt.Errorf("revert checkout-index: %w", err)
	}
	if _, _, err := s.git(ctx, repoRoot, nil, "read-tree", indexTree); err != nil {
		return nil, fmt.Errorf("revert read-tree index: %w", err)
	}

	revertedAt := nowStamp()
	if err := s.q.MarkTurnSnapshotReverted(ctx, snap.ID, revertedAt); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, conflictErr("Turn snapshot was already reverted")
		}
		return nil, err
	}

	clean := false
	if status, _, serr := s.git(ctx, repoRoot, nil, "status", "--porcelain"); serr == nil {
		clean = strings.TrimSpace(status) == ""
	}
	return &RevertResult{
		TurnSnapshotID: snap.ID,
		RevertedAt:     revertedAt,
		Head:           s.head(ctx, repoRoot),
		Clean:          clean,
	}, nil
}

// removeRepoFile deletes one repo-relative file and prunes any parent
// directories it leaves empty (never .git).
func removeRepoFile(repoRoot, rel string) error {
	if rel == "" || filepath.IsAbs(rel) || strings.ContainsRune(rel, 0) {
		return fmt.Errorf("unsafe path %q", rel)
	}
	for _, seg := range strings.Split(filepath.ToSlash(rel), "/") {
		if seg == ".." || seg == ".git" {
			return fmt.Errorf("unsafe path %q", rel)
		}
	}
	full := filepath.Join(repoRoot, filepath.FromSlash(rel))
	if !strings.HasPrefix(full, repoRoot+string(filepath.Separator)) {
		return fmt.Errorf("unsafe path %q", rel)
	}
	if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	dir := filepath.Dir(full)
	for dir != repoRoot && strings.HasPrefix(dir, repoRoot+string(filepath.Separator)) {
		if err := os.Remove(dir); err != nil {
			break // not empty (or already gone) — stop pruning
		}
		dir = filepath.Dir(dir)
	}
	return nil
}

type nameStatus struct {
	status string
	path   string
}

func parseNameStatusZ(out string) []nameStatus {
	parts := strings.Split(out, "\x00")
	var res []nameStatus
	for i := 0; i+1 < len(parts); i += 2 {
		status := strings.TrimSpace(parts[i])
		path := parts[i+1]
		if status == "" || path == "" {
			continue
		}
		res = append(res, nameStatus{status: status, path: path})
	}
	return res
}

// ---------------------------------------------------------------------------
// Diff
// ---------------------------------------------------------------------------

// Diff computes the snapshot-bound review diff (docs/API.md §5.8): the working
// tree against HEAD, the index against HEAD (`staged`), or the working tree
// since a turn snapshot (`turn_snapshot_id`). Lockfiles are collapsed (counted,
// hunks omitted) and the unified diff is capped at 250 KB.
func (s *SnapshotService) Diff(ctx context.Context, workspaceID string, opts DiffOptions) (*DiffResult, error) {
	ws, err := s.q.GetWorkspace(ctx, workspaceID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Workspace not found")
		}
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	repoRoot, err := s.repoRoot(ctx, ws.LocalPath)
	if err != nil {
		return nil, err
	}
	head := s.head(ctx, repoRoot)

	var baseTree, targetTree string
	turnSnapshotID := ""
	if id := strings.TrimSpace(opts.TurnSnapshotID); id != "" {
		snap, serr := s.q.GetTurnSnapshot(ctx, id)
		if serr != nil {
			if errors.Is(serr, db.ErrNotFound) {
				return nil, notFoundErr("Turn snapshot not found")
			}
			return nil, serr
		}
		if snap.WorkspaceID != workspaceID {
			return nil, conflictErr("Turn snapshot does not belong to this workspace")
		}
		out, _, gerr := s.git(ctx, repoRoot, nil, "rev-parse", snap.SnapshotRef+"^{tree}")
		if gerr != nil {
			return nil, conflictErr("Snapshot objects are missing from the repository")
		}
		baseTree = strings.TrimSpace(out)
		turnSnapshotID = snap.ID
	} else {
		if head == "" {
			baseTree, err = s.emptyTree(ctx, repoRoot)
			if err != nil {
				return nil, err
			}
		} else {
			out, _, gerr := s.git(ctx, repoRoot, nil, "rev-parse", head+"^{tree}")
			if gerr != nil {
				return nil, gerr
			}
			baseTree = strings.TrimSpace(out)
		}
	}

	if turnSnapshotID == "" && opts.Staged {
		out, _, gerr := s.git(ctx, repoRoot, nil, "write-tree")
		if gerr != nil {
			return nil, unprocessableErr("Index could not be read: %s", gerr.Error())
		}
		targetTree = strings.TrimSpace(out)
	} else {
		targetTree, err = s.workTreeTree(ctx, repoRoot)
		if err != nil {
			return nil, unprocessableErr("Working tree could not be inspected: %s", err.Error())
		}
	}

	raw, totalBytes, _, err := s.gitCapped(ctx, repoRoot, DiffPreviewCapBytes, "diff",
		"--no-color", "--no-ext-diff", "--no-textconv", "--no-renames", baseTree, targetTree)
	if err != nil {
		return nil, err
	}
	truncated := totalBytes > DiffPreviewCapBytes
	if truncated {
		// Drop the partial last line so the parser only sees complete lines.
		if idx := bytes.LastIndexByte(raw, '\n'); idx >= 0 {
			raw = raw[:idx+1]
		}
	}
	files, collapsed := parseUnifiedDiff(string(raw))
	if files == nil {
		files = []DiffFile{}
	}
	if collapsed == nil {
		collapsed = []DiffFile{}
	}

	lsTree, _, err := s.git(ctx, repoRoot, nil, "ls-tree", "-r", "-z", targetTree)
	if err != nil {
		return nil, err
	}
	snapshotID := computeSnapshotID(ws.ID, head, baseTree, targetTree, lsTree)

	branch := ""
	if out, _, berr := s.git(ctx, repoRoot, nil, "symbolic-ref", "--short", "HEAD"); berr == nil {
		branch = strings.TrimSpace(out)
	}
	if branch == "" {
		branch = ws.DefaultBranch
	}

	return &DiffResult{
		WorkspaceID:    ws.ID,
		SnapshotID:     snapshotID,
		Head:           head,
		Branch:         branch,
		Clean:          len(files) == 0 && len(collapsed) == 0,
		Truncated:      truncated,
		Bytes:          totalBytes,
		Files:          files,
		CollapsedFiles: collapsed,
		TurnSnapshotID: turnSnapshotID,
	}, nil
}

// computeSnapshotID binds a review to the workspace, HEAD, both trees and the
// full target file list (path + content hash), so the same tree yields the same
// id and any file change yields a new one.
func computeSnapshotID(workspaceID, head, baseTree, targetTree, lsTree string) string {
	h := sha256.New()
	for _, part := range []string{workspaceID, head, baseTree, targetTree, lsTree} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return "snap_" + hex.EncodeToString(h.Sum(nil))[:16]
}

// collapsedLockfiles are dependency lockfiles whose diffs are collapsed in the
// review (counted, hunks omitted).
var collapsedLockfiles = map[string]bool{
	"pnpm-lock.yaml":      true,
	"package-lock.json":   true,
	"npm-shrinkwrap.json": true,
	"yarn.lock":           true,
	"bun.lockb":           true,
	"bun.lock":            true,
	"Cargo.lock":          true,
	"go.sum":              true,
	"poetry.lock":         true,
	"uv.lock":             true,
	"Pipfile.lock":        true,
	"Gemfile.lock":        true,
	"composer.lock":       true,
	"flake.lock":          true,
}

// parseUnifiedDiff splits `git diff` output into files/hunks, collapses
// lockfiles into the second return value, and filters protected paths (.git/,
// .env* — same rules as the file tools).
func parseUnifiedDiff(diff string) (files []DiffFile, collapsed []DiffFile) {
	var current *DiffFile
	var currentCollapsed bool
	var hunk *DiffHunk
	var inHunk bool
	flush := func() {
		if current == nil {
			return
		}
		if currentCollapsed {
			collapsed = append(collapsed, *current)
		} else {
			files = append(files, *current)
		}
		current = nil
		currentCollapsed = false
		hunk = nil
		inHunk = false
	}
	for _, line := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "diff --git "):
			flush()
			path := pathFromDiffHeader(line)
			if path == "" || tools.ContainsProtectedSegment(path) {
				current = nil
				continue
			}
			current = &DiffFile{Path: path, Status: "modified"}
			currentCollapsed = collapsedLockfiles[filepath.Base(path)]
			current.Collapsed = currentCollapsed
		case current == nil:
			continue
		case strings.HasPrefix(line, "new file mode "):
			current.Status = "added"
		case strings.HasPrefix(line, "deleted file mode "):
			current.Status = "deleted"
		case strings.HasPrefix(line, "--- "):
			if p := stripDiffPath(strings.TrimPrefix(line, "--- "), "a/"); p != "" && p != "/dev/null" {
				current.Path = p
			}
		case strings.HasPrefix(line, "+++ "):
			if p := stripDiffPath(strings.TrimPrefix(line, "+++ "), "b/"); p != "" && p != "/dev/null" {
				current.Path = p
			}
		case strings.HasPrefix(line, "@@ "):
			inHunk = true
			if currentCollapsed {
				// Collapsed files are counted but their hunks are omitted.
				hunk = nil
				continue
			}
			current.Hunks = append(current.Hunks, DiffHunk{Header: strings.TrimRight(line, "\r")})
			hunk = &current.Hunks[len(current.Hunks)-1]
		case strings.HasPrefix(line, "\\"):
			// "\ No newline at end of file" — metadata, not a line.
		case inHunk && (strings.HasPrefix(line, "+") || strings.HasPrefix(line, "-") || strings.HasPrefix(line, " ")):
			kind := "context"
			text := line
			switch line[0] {
			case '+':
				kind, text = "add", line[1:]
				current.Additions++
			case '-':
				kind, text = "del", line[1:]
				current.Deletions++
			case ' ':
				text = line[1:]
			}
			if hunk != nil {
				hunk.Lines = append(hunk.Lines, DiffLine{Kind: kind, Text: text})
			}
		}
	}
	flush()
	return files, collapsed
}

// pathFromDiffHeader extracts the path from `diff --git a/<p> b/<p>`.
func pathFromDiffHeader(line string) string {
	rest := strings.TrimPrefix(line, "diff --git ")
	if idx := strings.LastIndex(rest, " b/"); idx > 0 {
		return stripDiffPath(rest[:idx], "a/")
	}
	return ""
}

// stripDiffPath removes the a/ or b/ prefix and surrounding quotes from a diff
// path.
func stripDiffPath(raw, prefix string) string {
	p := strings.TrimSpace(strings.TrimRight(raw, "\r"))
	if len(p) >= 2 && p[0] == '"' && p[len(p)-1] == '"' {
		if unquoted, err := strconv.Unquote(p); err == nil {
			p = unquoted
		}
	}
	if p == "/dev/null" {
		return p
	}
	if strings.HasPrefix(p, prefix) {
		p = strings.TrimPrefix(p, prefix)
	}
	if p == "" || strings.HasPrefix(p, "/") {
		return ""
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return ""
		}
	}
	return p
}

// sortedPaths is a small helper used by tests and callers that need a stable
// path ordering.
func sortedPaths(files []DiffFile) []string {
	out := make([]string, 0, len(files))
	for _, f := range files {
		out = append(out, f.Path)
	}
	sort.Strings(out)
	return out
}
