package automation

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// PlanFileName is the PLAN.md file at a workspace root (docs/API.md §5.12).
const PlanFileName = "PLAN.md"

// MaxPlanBytes bounds PLAN.md; larger files are refused rather than parsed
// (mirrors apps/automation-py/vibe_automation/workflows/next.py).
const MaxPlanBytes = 1024 * 1024

var (
	// ErrPlanNotRegular means PLAN.md exists but is not a regular file (a
	// symlink, directory, FIFO, …): only a regular file inside the workspace
	// root is read or written.
	ErrPlanNotRegular = errors.New("PLAN.md is not a regular file")
	// ErrPlanTooLarge means PLAN.md is larger than MaxPlanBytes.
	ErrPlanTooLarge = errors.New("PLAN.md is larger than 1 MB")
)

// ReadPlan reads <workspaceRoot>/PLAN.md through a jailed read: the file is
// opened with O_NOFOLLOW (a symlink named PLAN.md can never escape the
// workspace), must be a regular file and is bounded to MaxPlanBytes. It
// returns (nil, nil) when PLAN.md does not exist.
func ReadPlan(workspaceRoot string) (*string, error) {
	if workspaceRoot == "" {
		return nil, fmt.Errorf("workspace root is empty")
	}
	root, err := os.Stat(workspaceRoot)
	if err != nil {
		return nil, err
	}
	if !root.IsDir() {
		return nil, fmt.Errorf("workspace root %s is not a directory", workspaceRoot)
	}
	path := filepath.Join(workspaceRoot, PlanFileName)

	// O_NOFOLLOW refuses a symlink at PLAN.md itself; the parent is the
	// canonical workspace root, so the file cannot escape the workspace.
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		if errors.Is(err, syscall.ELOOP) {
			return nil, ErrPlanNotRegular
		}
		return nil, err
	}
	defer func() { _ = file.Close() }()

	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, ErrPlanNotRegular
	}
	if info.Size() > MaxPlanBytes {
		return nil, ErrPlanTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(file, MaxPlanBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxPlanBytes {
		return nil, ErrPlanTooLarge
	}
	content := string(data)
	return &content, nil
}

// WritePlan atomically replaces <workspaceRoot>/PLAN.md with content. The
// existing file must be a regular file (never a symlink); the new content is
// written to a temp file in the workspace root and renamed into place, so a
// crash never leaves a half-written PLAN.md. The existing file mode is kept.
func WritePlan(workspaceRoot string, content string) error {
	if workspaceRoot == "" {
		return fmt.Errorf("workspace root is empty")
	}
	if len(content) > MaxPlanBytes {
		return ErrPlanTooLarge
	}
	root, err := os.Stat(workspaceRoot)
	if err != nil {
		return err
	}
	if !root.IsDir() {
		return fmt.Errorf("workspace root %s is not a directory", workspaceRoot)
	}
	target := filepath.Join(workspaceRoot, PlanFileName)

	mode := os.FileMode(0o644)
	if info, statErr := os.Lstat(target); statErr == nil {
		if !info.Mode().IsRegular() {
			return ErrPlanNotRegular
		}
		mode = info.Mode().Perm()
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return statErr
	}

	tmp, err := os.CreateTemp(workspaceRoot, ".PLAN.md-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if _, err := tmp.WriteString(content); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	// Rename replaces the PLAN.md directory entry itself, so it can never
	// follow a symlink planted between the Lstat above and this call.
	if err := os.Rename(tmpPath, target); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}
