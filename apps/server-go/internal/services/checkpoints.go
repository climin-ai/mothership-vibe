package services

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

type Checkpoint struct {
	ID         string  `json:"id"`
	Label      string  `json:"label"`
	Kind       string  `json:"kind"`
	CreatedAt  string  `json:"created_at"`
	RevertedAt *string `json:"reverted_at"`
}

func checkpointLabel(text string) string {
	line := []rune(strings.TrimSpace(firstLine(strings.TrimSpace(text))))
	if len(line) > 120 {
		line = line[:120]
	}
	if len(line) == 0 {
		return "Before turn"
	}
	return string(line)
}

func (s *SnapshotService) checkpointWorkspace(ctx context.Context, id string) (*db.Workspace, error) {
	session, err := s.q.GetSession(ctx, id)
	if errors.Is(err, db.ErrNotFound) {
		return nil, notFoundErr("Session not found")
	}
	if err != nil {
		return nil, err
	}
	if session.WorkspaceID == nil {
		return nil, validationErr("Open a workspace first")
	}
	return s.q.GetWorkspace(ctx, *session.WorkspaceID)
}

func (s *SnapshotService) Checkpoints(ctx context.Context, id string) ([]Checkpoint, error) {
	ws, err := s.checkpointWorkspace(ctx, id)
	if err != nil {
		return nil, err
	}
	rows, err := s.q.WorkspaceCheckpoints(ctx, ws.ID)
	if err != nil {
		return nil, err
	}
	items := make([]Checkpoint, 0, len(rows))
	for _, r := range rows {
		items = append(items, Checkpoint{r.ID, r.Label, r.Kind, r.CreatedAt, r.RevertedAt})
	}
	return items, nil
}

func (s *SnapshotService) SaveCheckpoint(ctx context.Context, id, label, kind string) (*TurnSnapshotDTO, error) {
	if strings.TrimSpace(label) == "" {
		return nil, validationErr("Name the checkpoint")
	}
	ws, err := s.checkpointWorkspace(ctx, id)
	if err != nil {
		return nil, err
	}
	if !ws.IsGitRepo && kind == "plan_step" {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.captureLocked(ctx, ws.ID, id, "", label, kind, "timeline", "")
}

// SavePlanStepCheckpoint records a named plan_step checkpoint after a /next
// slice finishes (vibe.md VB-4). runID identifies the session; an unknown run
// or a session from another workspace is a no-op so completion stays
// idempotent. Non-git workspaces also no-op (SaveCheckpoint skips plan_step).
func (s *SnapshotService) SavePlanStepCheckpoint(ctx context.Context, workspaceID, runID, title string) (*TurnSnapshotDTO, error) {
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return nil, nil
	}
	run, err := s.q.GetRun(ctx, runID)
	if errors.Is(err, db.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	session, err := s.q.GetSession(ctx, run.SessionID)
	if errors.Is(err, db.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if session.WorkspaceID == nil || *session.WorkspaceID != workspaceID {
		return nil, nil
	}
	label := "After PLAN.md step"
	if trimmed := strings.TrimSpace(title); trimmed != "" {
		label = "After " + trimmed
	}
	return s.SaveCheckpoint(ctx, run.SessionID, label, "plan_step")
}

// Never persist the command itself. It can contain credentials.
var installCommand = regexp.MustCompile(`\b(npm|pnpm|yarn|bun|pip3?|uv|cargo|go|apt(-get)?|dnf|gem|composer)\s+(install|add|ci|i|get)\b`)

func (s *SnapshotService) WithCommandCheckpoints(ctx context.Context, workspaceID, sessionID, workerRoot string) context.Context {
	return tools.WithBeforeCommand(ctx, func(ctx context.Context, command string) error {
		label, scope := "Before command", "timeline"
		if installCommand.MatchString(command) {
			label = "Before installing packages"
		}
		if workerRoot != "" {
			scope = "worker"
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		_, err := s.captureLocked(ctx, workspaceID, sessionID, "", label, "auto", scope, workerRoot)
		return err
	})
}

// RestoreCheckpoint never moves HEAD or consumes a checkpoint. The return value
// identifies the state immediately before the restore, including the real index.
func (s *SnapshotService) RestoreCheckpoint(ctx context.Context, id, cid string, confirm bool) (string, error) {
	if !confirm {
		return "", validationErr("Confirm restore first")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ws, err := s.checkpointWorkspace(ctx, id)
	if err != nil {
		return "", err
	}
	target, err := s.q.GetTurnSnapshot(ctx, cid)
	if errors.Is(err, db.ErrNotFound) || err == nil && (target.WorkspaceID != ws.ID || target.Scope == "worker") {
		return "", notFoundErr("Checkpoint not found")
	}
	if err != nil {
		return "", err
	}
	busy, err := s.q.WorkspaceHasActiveRun(ctx, ws.ID)
	if err != nil {
		return "", err
	}
	if busy {
		return "", conflictErr("Wait for the current run to finish before restoring")
	}
	root, err := s.repoRoot(ctx, ws.LocalPath)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(ws.LocalPath)
	if err != nil || root != real {
		return "", conflictErr("Open the repository root to restore checkpoints")
	}
	index := indexTreeRef(target.SnapshotRef, target.BaseHead)
	tree := target.SnapshotRef + "^{tree}"
	for _, ref := range []string{index, tree} {
		if _, _, err = s.git(ctx, root, nil, "cat-file", "-e", ref); err != nil {
			return "", conflictErr("Checkpoint data is missing")
		}
	}
	before, err := s.captureLocked(ctx, ws.ID, id, "", "Before restoring "+target.Label, "auto", "timeline", "")
	if err != nil {
		return "", err
	}
	current := before.SnapshotRef + "^{tree}"
	for _, pair := range [][2]string{{current, tree}, {indexTreeRef(before.SnapshotRef, before.BaseHead), index}} {
		paths, _, err := s.git(ctx, root, nil, "diff-tree", "-r", "--no-renames", "--name-only", "-z", pair[0], pair[1])
		if err != nil {
			return "", err
		}
		for _, path := range strings.Split(paths, "\x00") {
			if tools.ContainsProtectedSegment(path) {
				return "", conflictErr("Restore would change protected files")
			}
		}
	}
	// Git can overwrite ignored files even during a two-tree merge. Refuse
	// additions where an unsaved file or a symlink occupies the destination.
	added, _, err := s.git(ctx, root, nil, "diff-tree", "-r", "--no-renames", "--diff-filter=A", "--name-only", "-z", current, tree)
	if err != nil {
		return "", err
	}
	for _, path := range strings.Split(added, "\x00") {
		if path == "" {
			continue
		}
		dest := root
		for _, segment := range strings.Split(path, "/") {
			dest = filepath.Join(dest, segment)
			info, statErr := os.Lstat(dest)
			if os.IsNotExist(statErr) {
				break
			}
			if statErr != nil || !info.IsDir() || dest == filepath.Join(root, path) {
				return "", conflictErr("Move conflicting files before restoring")
			}
		}
	}
	tmp, err := os.MkdirTemp("", "vibe-restore-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	env := []string{"GIT_INDEX_FILE=" + filepath.Join(tmp, "index")}
	for _, args := range [][]string{{"read-tree", current}, {"update-index", "--refresh"}, {"read-tree", "-m", "-u", current, tree}} {
		if _, _, err = s.git(ctx, root, env, args...); err != nil {
			return "", conflictErr("Could not restore safely. Check for conflicting files and retry. Recovery point saved as %s", before.ID)
		}
	}
	if _, _, err = s.git(context.WithoutCancel(ctx), root, nil, "read-tree", index); err != nil {
		return "", conflictErr("Could not restore the index. Restore recovery point %s", before.ID)
	}
	return before.ID, nil
}

func indexTreeRef(ref, head string) string {
	// On an unborn branch the index is the snapshot's only parent.
	if head == "" {
		return ref + "^1^{tree}"
	}
	return ref + "^2^{tree}"
}
