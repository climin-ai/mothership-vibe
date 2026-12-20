package automation

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadPlanMissingReturnsNil(t *testing.T) {
	root := t.TempDir()
	content, err := ReadPlan(root)
	if err != nil {
		t.Fatalf("ReadPlan: %v", err)
	}
	if content != nil {
		t.Fatalf("content = %q, want nil when PLAN.md is absent", *content)
	}
}

func TestReadPlanReadsFile(t *testing.T) {
	root := t.TempDir()
	want := "## Phase 1\n\n- [ ] **Task**\n"
	if err := os.WriteFile(filepath.Join(root, PlanFileName), []byte(want), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	content, err := ReadPlan(root)
	if err != nil {
		t.Fatalf("ReadPlan: %v", err)
	}
	if content == nil || *content != want {
		t.Fatalf("content = %v, want %q", content, want)
	}
}

func TestReadPlanRejectsSymlink(t *testing.T) {
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.md")
	if err := os.WriteFile(secret, []byte("- [ ] **outside**\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	root := t.TempDir()
	if err := os.Symlink(secret, filepath.Join(root, PlanFileName)); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	content, err := ReadPlan(root)
	if !errors.Is(err, ErrPlanNotRegular) {
		t.Fatalf("ReadPlan symlink error = %v, want ErrPlanNotRegular", err)
	}
	if content != nil {
		t.Fatal("symlink target was read")
	}
}

func TestReadPlanRejectsDirectory(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, PlanFileName), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if _, err := ReadPlan(root); !errors.Is(err, ErrPlanNotRegular) {
		t.Fatalf("ReadPlan directory error = %v, want ErrPlanNotRegular", err)
	}
}

func TestReadPlanRejectsTooLarge(t *testing.T) {
	root := t.TempDir()
	big := strings.Repeat("x", MaxPlanBytes+1)
	if err := os.WriteFile(filepath.Join(root, PlanFileName), []byte(big), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := ReadPlan(root); !errors.Is(err, ErrPlanTooLarge) {
		t.Fatalf("ReadPlan large error = %v, want ErrPlanTooLarge", err)
	}
	// Exactly the limit is still readable.
	if err := os.WriteFile(filepath.Join(root, PlanFileName), []byte(big[:MaxPlanBytes]), 0o644); err != nil {
		t.Fatalf("write limit: %v", err)
	}
	content, err := ReadPlan(root)
	if err != nil || content == nil || len(*content) != MaxPlanBytes {
		t.Fatalf("ReadPlan at limit = %d bytes, err=%v", len(*content), err)
	}
}

func TestReadPlanEmptyRoot(t *testing.T) {
	if _, err := ReadPlan(""); err == nil {
		t.Fatal("expected error for empty workspace root")
	}
}

func TestWritePlanReplacesContentAndPreservesMode(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, PlanFileName)
	if err := os.WriteFile(target, []byte("- [ ] **A**\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	updated := "- [x] **A**\n- [ ] **B**\n"
	if err := WritePlan(root, updated); err != nil {
		t.Fatalf("WritePlan: %v", err)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(data) != updated {
		t.Fatalf("content = %q, want %q", data, updated)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600 preserved", info.Mode().Perm())
	}
	// No temp files are left behind.
	entries, _ := os.ReadDir(root)
	if len(entries) != 1 || entries[0].Name() != PlanFileName {
		t.Fatalf("workspace entries = %v, want only PLAN.md", entries)
	}
}

func TestWritePlanCreatesWhenMissing(t *testing.T) {
	root := t.TempDir()
	if err := WritePlan(root, "- [ ] **New**\n"); err != nil {
		t.Fatalf("WritePlan: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(root, PlanFileName))
	if err != nil || string(data) != "- [ ] **New**\n" {
		t.Fatalf("content = %q, err=%v", data, err)
	}
	info, _ := os.Stat(filepath.Join(root, PlanFileName))
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("mode = %v, want 0644", info.Mode().Perm())
	}
}

func TestWritePlanRejectsSymlinkWithoutTouchingTarget(t *testing.T) {
	outside := t.TempDir()
	victim := filepath.Join(outside, "victim.md")
	if err := os.WriteFile(victim, []byte("original\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	root := t.TempDir()
	if err := os.Symlink(victim, filepath.Join(root, PlanFileName)); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if err := WritePlan(root, "replaced\n"); !errors.Is(err, ErrPlanNotRegular) {
		t.Fatalf("WritePlan symlink error = %v, want ErrPlanNotRegular", err)
	}
	data, _ := os.ReadFile(victim)
	if string(data) != "original\n" {
		t.Fatalf("symlink target was modified: %q", data)
	}
}

func TestWritePlanRejectsTooLarge(t *testing.T) {
	root := t.TempDir()
	if err := WritePlan(root, strings.Repeat("x", MaxPlanBytes+1)); !errors.Is(err, ErrPlanTooLarge) {
		t.Fatalf("WritePlan large error = %v, want ErrPlanTooLarge", err)
	}
	if _, err := os.Stat(filepath.Join(root, PlanFileName)); !os.IsNotExist(err) {
		t.Fatalf("PLAN.md was created despite ErrPlanTooLarge: %v", err)
	}
}

func TestWritePlanRejectsDirectory(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, PlanFileName), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := WritePlan(root, "x"); !errors.Is(err, ErrPlanNotRegular) {
		t.Fatalf("WritePlan directory error = %v, want ErrPlanNotRegular", err)
	}
}
