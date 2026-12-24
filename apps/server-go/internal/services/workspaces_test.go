package services

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/secrets"
)

func newWorkspaceSvc(t *testing.T) (*WorkspaceService, *providerTestEnv) {
	t.Helper()
	env := newProviderTestEnv(t, nil)
	return NewWorkspaceService(env.q, env.secrets), env
}

func runGitCmd(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v (%s)", args, err, out)
	}
}

func TestRegisterPlainFolder(t *testing.T) {
	svc, _ := newWorkspaceSvc(t)
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "my-app")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	out, err := svc.Create(ctx, CreateWorkspaceInput{LocalPath: dir})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if out.Name != "my-app" || out.Slug != "my-app" {
		t.Fatalf("name/slug = %q/%q", out.Name, out.Slug)
	}
	if out.LocalPath != dir {
		t.Fatalf("local_path = %q, want %q", out.LocalPath, dir)
	}
	if out.IsGitRepo || out.RemoteURL != nil || out.HasPlanMD {
		t.Fatalf("plain folder detection wrong: %+v", out)
	}
	if out.DefaultBranch != "main" || out.DefaultPermissionMode != "folder_jail" {
		t.Fatalf("defaults wrong: %+v", out)
	}
	if out.HasPAT {
		t.Fatal("has_pat should be false")
	}
	if out.Detected != (WorkspaceDetected{IsGitRepo: false, DefaultBranch: "main", HasPlanMD: false}) {
		t.Fatalf("detected = %+v", out.Detected)
	}
}

func TestRegisterGitRepoWithPlan(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	svc, _ := newWorkspaceSvc(t)
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "demo-repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	runGitCmd(t, dir, "init", "-q", "-b", "main")
	runGitCmd(t, dir, "remote", "add", "origin", "https://github.com/climin-ai/demo.git")
	plan := "# Plan\n\n- [x] Done task\n- [ ] Open task\n"
	if err := os.WriteFile(filepath.Join(dir, "PLAN.md"), []byte(plan), 0o644); err != nil {
		t.Fatalf("write PLAN.md: %v", err)
	}

	out, err := svc.Create(ctx, CreateWorkspaceInput{LocalPath: dir, Name: "Demo Repo"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !out.IsGitRepo || out.DefaultBranch != "main" {
		t.Fatalf("git detection wrong: %+v", out)
	}
	if out.RemoteURL == nil || *out.RemoteURL != "https://github.com/climin-ai/demo.git" {
		t.Fatalf("remote_url = %v", out.RemoteURL)
	}
	if !out.HasPlanMD {
		t.Fatal("has_plan_md = false, want true")
	}
	if out.Name != "Demo Repo" || out.Slug != "demo-repo" {
		t.Fatalf("name/slug = %q/%q", out.Name, out.Slug)
	}
	// VB-4: workspace details carry Go-counted PLAN.md progress.
	if out.PlanCompletedCount != 1 || out.PlanRemainingCount != 1 || out.PlanTotalCount != 2 {
		t.Fatalf("plan counts = %d/%d/%d, want 1/1/2", out.PlanCompletedCount, out.PlanRemainingCount, out.PlanTotalCount)
	}
	// The counts refresh live when PLAN.md changes on disk.
	if err := os.WriteFile(filepath.Join(dir, "PLAN.md"), []byte("# Plan\n\n- [x] **Done**\n- [ ] **Open**\n- [X] **Also done**\n  - [ ] **Nested is not a slice**\n"), 0o644); err != nil {
		t.Fatalf("rewrite PLAN.md: %v", err)
	}
	refreshed, err := svc.Get(ctx, out.ID)
	if err != nil {
		t.Fatalf("Get refreshed: %v", err)
	}
	if refreshed.PlanCompletedCount != 2 || refreshed.PlanRemainingCount != 1 || refreshed.PlanTotalCount != 3 {
		t.Fatalf("refreshed plan counts = %d/%d/%d, want 2/1/3", refreshed.PlanCompletedCount, refreshed.PlanRemainingCount, refreshed.PlanTotalCount)
	}
}

func TestHasPlanMDReflectsRemovedPlanTasks(t *testing.T) {
	svc, _ := newWorkspaceSvc(t)
	dir := filepath.Join(t.TempDir(), "plan-removed")
	_ = os.MkdirAll(dir, 0o755)
	plan := filepath.Join(dir, "PLAN.md")
	_ = os.WriteFile(plan, []byte("# Plan\n\n- [ ] Task one\n"), 0o644)
	out, err := svc.Create(context.Background(), CreateWorkspaceInput{LocalPath: dir})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !out.HasPlanMD {
		t.Fatal("has_plan_md = false with tasks")
	}
	if err := os.Remove(plan); err != nil {
		t.Fatal(err)
	}
	got, err := svc.Get(context.Background(), out.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.HasPlanMD || got.PlanTotalCount != 0 {
		t.Fatalf("removed PLAN.md still reported: %+v", got)
	}
}

func TestPLANWithoutCheckboxesIsNotDetected(t *testing.T) {
	svc, _ := newWorkspaceSvc(t)
	dir := filepath.Join(t.TempDir(), "docs-only")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "PLAN.md"), []byte("# Plan\n\nJust prose, no slices.\n"), 0o644)
	out, err := svc.Create(context.Background(), CreateWorkspaceInput{LocalPath: dir})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if out.HasPlanMD {
		t.Fatal("PLAN.md without checkboxes must not set has_plan_md")
	}
	if out.PlanCompletedCount != 0 || out.PlanRemainingCount != 0 || out.PlanTotalCount != 0 {
		t.Fatalf("plan counts without slices = %d/%d/%d, want 0/0/0", out.PlanCompletedCount, out.PlanRemainingCount, out.PlanTotalCount)
	}
}

func TestPlanCheckboxCountingMatchesNextParser(t *testing.T) {
	content := "# Plan\n\n- [x] **1.1 — Done** · Deps: —\n- [ ] **1.2 — Next** · Deps: 1.1\n  - [ ] **nested ignored**\n- [X] Plain done\n- [ ] plain open\n"
	completed, total := CountPlanCheckboxes(content)
	if completed != 2 || total != 4 {
		t.Fatalf("CountPlanCheckboxes = %d/%d, want 2/4", completed, total)
	}
	if got := PlanTaskTitle(content, 3); got != "1.1 — Done" {
		t.Fatalf("PlanTaskTitle bold = %q", got)
	}
	if got := PlanTaskTitle(content, 4); got != "1.2 — Next" {
		t.Fatalf("PlanTaskTitle deps = %q", got)
	}
	if got := PlanTaskTitle(content, 6); got != "Plain done" {
		t.Fatalf("PlanTaskTitle plain = %q", got)
	}
	if got := PlanTaskTitle(content, 5); got != "" {
		t.Fatalf("nested checkbox title = %q, want empty", got)
	}
}

func TestRegisterValidation(t *testing.T) {
	svc, _ := newWorkspaceSvc(t)
	ctx := context.Background()
	tmp := t.TempDir()
	file := filepath.Join(tmp, "file.txt")
	_ = os.WriteFile(file, []byte("x"), 0o644)

	cases := []CreateWorkspaceInput{
		{LocalPath: ""},
		{LocalPath: "relative/path"},
		{LocalPath: filepath.Join(tmp, "missing")},
		{LocalPath: file},
		{LocalPath: tmp, Name: strings.Repeat("x", 121)},
	}
	for i, in := range cases {
		if _, err := svc.Create(ctx, in); !errors.Is(err, ErrValidation) {
			t.Fatalf("case %d (%q): err = %v, want ErrValidation", i, in.LocalPath, err)
		}
	}
}

func TestDuplicatePathAndSymlinkResolve(t *testing.T) {
	svc, _ := newWorkspaceSvc(t)
	ctx := context.Background()
	base := t.TempDir()
	dir := filepath.Join(base, "proj")
	_ = os.MkdirAll(dir, 0o755)
	link := filepath.Join(base, "proj-link")
	if err := os.Symlink(dir, link); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}

	first, err := svc.Create(ctx, CreateWorkspaceInput{LocalPath: link})
	if err != nil {
		t.Fatalf("Create via symlink: %v", err)
	}
	real, _ := filepath.EvalSymlinks(dir)
	if first.LocalPath != real {
		t.Fatalf("local_path = %q, want resolved %q", first.LocalPath, real)
	}
	if _, err := svc.Create(ctx, CreateWorkspaceInput{LocalPath: dir}); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate via real path err = %v, want ErrConflict", err)
	}
	if _, err := svc.Create(ctx, CreateWorkspaceInput{LocalPath: link}); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate via symlink err = %v, want ErrConflict", err)
	}
}

func TestSlugCollisionSuffix(t *testing.T) {
	svc, _ := newWorkspaceSvc(t)
	ctx := context.Background()
	base := t.TempDir()
	a := filepath.Join(base, "one", "app")
	b := filepath.Join(base, "two", "app")
	_ = os.MkdirAll(a, 0o755)
	_ = os.MkdirAll(b, 0o755)

	first, err := svc.Create(ctx, CreateWorkspaceInput{LocalPath: a})
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	second, err := svc.Create(ctx, CreateWorkspaceInput{LocalPath: b})
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	if first.Slug != "app" || second.Slug != "app-2" {
		t.Fatalf("slugs = %q, %q; want app, app-2", first.Slug, second.Slug)
	}
}

func TestUpdateWorkspaceAndPAT(t *testing.T) {
	svc, env := newWorkspaceSvc(t)
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "app")
	_ = os.MkdirAll(dir, 0o755)
	created, err := svc.Create(ctx, CreateWorkspaceInput{LocalPath: dir})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	bad := "root"
	if _, err := svc.Update(ctx, created.ID, UpdateWorkspaceInput{DefaultPermissionMode: &bad}); !errors.Is(err, ErrValidation) {
		t.Fatalf("bad mode err = %v, want ErrValidation", err)
	}

	name := "Renamed App"
	mode := "read_only"
	pat := "ghp_secret_pat_value"
	updated, err := svc.Update(ctx, created.ID, UpdateWorkspaceInput{Name: &name, DefaultPermissionMode: &mode, GithubPAT: &pat})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.Name != "Renamed App" || updated.DefaultPermissionMode != "read_only" || !updated.HasPAT {
		t.Fatalf("updated = %+v", updated)
	}
	// PAT stored encrypted, never plaintext.
	row, _ := env.q.GetWorkspace(ctx, created.ID)
	if row.GithubPATEncrypted == nil || strings.Contains(*row.GithubPATEncrypted, pat) {
		t.Fatal("PAT stored in plaintext")
	}
	decrypted, err := env.secrets.Decrypt(*row.GithubPATEncrypted)
	if err != nil || decrypted != pat {
		t.Fatalf("decrypt = %q, %v", decrypted, err)
	}
	// Clear the PAT with an empty string.
	empty := ""
	cleared, err := svc.Update(ctx, created.ID, UpdateWorkspaceInput{GithubPAT: &empty})
	if err != nil {
		t.Fatalf("clear PAT: %v", err)
	}
	if cleared.HasPAT {
		t.Fatal("PAT not cleared")
	}

	// Keyring unavailable -> saving a PAT fails closed.
	down, _ := secrets.NewStore("", "")
	svcDown := NewWorkspaceService(env.q, down)
	if _, err := svcDown.Update(ctx, created.ID, UpdateWorkspaceInput{GithubPAT: &pat}); !errors.Is(err, ErrSecretsUnavailable) {
		t.Fatalf("PAT with keyring down = %v, want ErrSecretsUnavailable", err)
	}
}

func TestDeleteDoesNotTouchFiles(t *testing.T) {
	svc, _ := newWorkspaceSvc(t)
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "keep-me")
	_ = os.MkdirAll(dir, 0o755)
	marker := filepath.Join(dir, "important.txt")
	_ = os.WriteFile(marker, []byte("data"), 0o644)

	created, err := svc.Create(ctx, CreateWorkspaceInput{LocalPath: dir})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	deletedAt, err := svc.Delete(ctx, created.ID)
	if err != nil || deletedAt == "" {
		t.Fatalf("Delete = %q, %v", deletedAt, err)
	}
	if _, err := svc.Get(ctx, created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get after delete = %v, want ErrNotFound", err)
	}
	// Files on disk are untouched.
	if data, err := os.ReadFile(marker); err != nil || string(data) != "data" {
		t.Fatalf("file removed or changed by workspace delete: %v", err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("workspace directory removed: %v", err)
	}
	// The same folder can be registered again after delete.
	if _, err := svc.Create(ctx, CreateWorkspaceInput{LocalPath: dir}); err != nil {
		t.Fatalf("re-register after delete: %v", err)
	}
}

// TestDetectIgnoresInheritedGitEnv covers MV-014: workspace detection runs git
// with the scrubbed environment, so GIT_DIR/GIT_WORK_TREE from the parent
// process cannot redirect it to another repository.
func TestDetectIgnoresInheritedGitEnv(t *testing.T) {
	env := newProviderTestEnv(t, nil)
	dir := initRepo(t)
	// Set the hostile environment only after the fixture repo is built.
	t.Setenv("GIT_DIR", filepath.Join(t.TempDir(), "elsewhere.git"))
	t.Setenv("GIT_WORK_TREE", t.TempDir())
	svc := NewWorkspaceService(env.q, env.secrets)
	resp, err := svc.Create(context.Background(), CreateWorkspaceInput{LocalPath: dir, Name: "repo"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !resp.Detected.IsGitRepo || resp.Detected.DefaultBranch != "main" {
		t.Fatalf("detected = %+v, want git repo on main despite GIT_DIR/GIT_WORK_TREE", resp.Detected)
	}
}
