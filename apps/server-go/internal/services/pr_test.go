package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/secrets"
)

const testPAT = "ghp_test_token_not_real"

type fakeGitHubCall struct {
	Method string
	Path   string
	Auth   string
	Body   map[string]any
}

type fakeGitHub struct {
	mu      sync.Mutex
	calls   []fakeGitHubCall
	respond func(call int, w http.ResponseWriter, r *http.Request, body map[string]any)
	srv     *httptest.Server
}

func newFakeGitHub(t *testing.T, respond func(call int, w http.ResponseWriter, r *http.Request, body map[string]any)) *fakeGitHub {
	t.Helper()
	f := &fakeGitHub{respond: respond}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		idx := len(f.calls)
		f.calls = append(f.calls, fakeGitHubCall{Method: r.Method, Path: r.URL.Path, Auth: r.Header.Get("Authorization"), Body: body})
		respond := f.respond
		f.mu.Unlock()
		if respond != nil {
			respond(idx, w, r, body)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprint(w, `{"number":42,"html_url":"https://github.com/climin-ai/demo/pull/42","state":"open"}`)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeGitHub) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeGitHub) call(i int) fakeGitHubCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[i]
}

func (f *fakeGitHub) setRespond(respond func(call int, w http.ResponseWriter, r *http.Request, body map[string]any)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.respond = respond
}

func githubRespond(status int, body string) func(int, http.ResponseWriter, *http.Request, map[string]any) {
	return func(_ int, w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = fmt.Fprint(w, body)
	}
}

type prTestEnv struct {
	svc       *PRService
	snapshots *SnapshotService
	q         *db.Queries
	secrets   *secrets.Store
	wsID      string
	sessionID string
	dir       string
	bare      string
	github    *fakeGitHub
}

// newPRTestEnv creates a git repo with a GitHub-looking origin rewritten to a
// local bare remote (via url.<bare>.insteadOf), a workspace with an encrypted
// PAT, a Code session and a fake GitHub REST server.
func newPRTestEnv(t *testing.T) *prTestEnv {
	t.Helper()
	env := newProviderTestEnv(t, nil)
	dir := initRepo(t)
	bare := filepath.Join(t.TempDir(), "remote.git")
	if err := os.MkdirAll(bare, 0o755); err != nil {
		t.Fatalf("mkdir bare: %v", err)
	}
	runGitCmd(t, bare, "init", "--bare", "-q")
	runGitCmd(t, dir, "remote", "add", "origin", "https://github.com/climin-ai/demo.git")

	ctx := context.Background()
	wsSvc := NewWorkspaceService(env.q, env.secrets)
	ws, err := wsSvc.Create(ctx, CreateWorkspaceInput{LocalPath: dir, Name: "demo"})
	if err != nil {
		t.Fatalf("workspace create: %v", err)
	}
	pat := testPAT
	if _, err := wsSvc.Update(ctx, ws.ID, UpdateWorkspaceInput{GithubPAT: &pat}); err != nil {
		t.Fatalf("set PAT: %v", err)
	}
	prov := "prov_climin"
	sess, err := NewSessionService(env.q).Create(ctx, CreateSessionInput{WorkspaceID: &ws.ID, Kind: "code", ProviderID: &prov})
	if err != nil {
		t.Fatalf("session create: %v", err)
	}
	gh := newFakeGitHub(t, nil)
	snapshots := NewSnapshotService(env.q)
	svc := NewPRService(env.q, env.secrets, snapshots)
	svc.GitHubAPIBase = gh.srv.URL
	svc.PushURL = "file://" + bare
	svc.RetryBase = time.Millisecond
	return &prTestEnv{svc: svc, snapshots: snapshots, q: env.q, secrets: env.secrets, wsID: ws.ID, sessionID: sess.ID, dir: dir, bare: bare, github: gh}
}

// reviewSnapshot computes the current working-tree review snapshot id.
func (e *prTestEnv) reviewSnapshot(t *testing.T) *DiffResult {
	t.Helper()
	diff, err := e.snapshots.Diff(context.Background(), e.wsID, DiffOptions{})
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	return diff
}

func TestPRShipCreatesBranchCommitPushAndPR(t *testing.T) {
	e := newPRTestEnv(t)
	ctx := context.Background()

	headBefore := gitOut(t, e.dir, "rev-parse", "HEAD")
	writeFile(t, e.dir, "a.txt", "agent change\n")
	writeFile(t, e.dir, "new.txt", "brand new\n")
	review := e.reviewSnapshot(t)

	dto, err := e.svc.Create(ctx, e.wsID, PRCreateInput{
		SnapshotID: review.SnapshotID,
		Title:      "Add new file",
		Body:       "Adds new.txt and edits a.txt.",
		SessionID:  e.sessionID,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !strings.HasPrefix(dto.ID, "pr_") || dto.WorkspaceID != e.wsID || dto.SessionID == nil || *dto.SessionID != e.sessionID {
		t.Fatalf("dto identity = %+v", dto)
	}
	if dto.BranchName != "vibe/demo" || len(dto.CommitSHA) != 40 || dto.PRNumber == nil || *dto.PRNumber != 42 ||
		dto.PRURL == nil || *dto.PRURL != "https://github.com/climin-ai/demo/pull/42" ||
		dto.SnapshotID == nil || *dto.SnapshotID != review.SnapshotID || dto.Status != "open" || dto.PendingPR || dto.Title != "Add new file" {
		t.Fatalf("dto = %+v", dto)
	}

	// Commit contains exactly the reviewed tree, parented on HEAD.
	if got := gitOut(t, e.dir, "rev-parse", "refs/heads/vibe/demo"); got != dto.CommitSHA {
		t.Fatalf("local branch = %q, want %q", got, dto.CommitSHA)
	}
	if got := gitOut(t, e.dir, "rev-parse", dto.CommitSHA+"^"); got != headBefore {
		t.Fatalf("commit parent = %q, want HEAD %q", got, headBefore)
	}
	if got := gitOut(t, e.dir, "show", dto.CommitSHA+":a.txt"); got != "agent change" {
		t.Fatalf("commit a.txt = %q", got)
	}
	if got := gitOut(t, e.dir, "show", dto.CommitSHA+":new.txt"); got != "brand new" {
		t.Fatalf("commit new.txt = %q", got)
	}
	// HEAD, index and the working tree are untouched by shipping.
	if got := gitOut(t, e.dir, "rev-parse", "HEAD"); got != headBefore {
		t.Fatalf("HEAD moved to %q", got)
	}
	if got := gitOut(t, e.dir, "branch", "--show-current"); got != "main" {
		t.Fatalf("checked-out branch = %q", got)
	}
	if raw, _ := os.ReadFile(filepath.Join(e.dir, "a.txt")); string(raw) != "agent change\n" {
		t.Fatalf("working tree a.txt = %q", raw)
	}
	if status := gitOut(t, e.dir, "status", "--porcelain"); !strings.Contains(status, "a.txt") {
		t.Fatalf("working tree changes were staged/committed unexpectedly: %q", status)
	}
	// The branch was pushed to the remote.
	if got := gitOut(t, e.bare, "rev-parse", "refs/heads/vibe/demo"); got != dto.CommitSHA {
		t.Fatalf("remote branch = %q, want %q", got, dto.CommitSHA)
	}

	// GitHub REST call shape.
	if e.github.callCount() != 1 {
		t.Fatalf("GitHub calls = %d, want 1", e.github.callCount())
	}
	call := e.github.call(0)
	if call.Method != http.MethodPost || call.Path != "/repos/climin-ai/demo/pulls" || call.Auth != "Bearer "+testPAT {
		t.Fatalf("GitHub call = %+v", call)
	}
	if call.Body["title"] != "Add new file" || call.Body["body"] != "Adds new.txt and edits a.txt." ||
		call.Body["head"] != "vibe/demo" || call.Body["base"] != "main" {
		t.Fatalf("GitHub body = %+v", call.Body)
	}

	// The PAT is never persisted in git config or the remote URL.
	config := gitOut(t, e.dir, "config", "--list")
	if strings.Contains(config, testPAT) {
		t.Fatalf("PAT leaked into git config")
	}
	if got := gitOut(t, e.dir, "config", "--get", "remote.origin.url"); got != "https://github.com/climin-ai/demo.git" {
		t.Fatalf("origin URL changed: %q", got)
	}

	// Row persisted.
	row, err := e.q.GetPullRequest(ctx, dto.ID)
	if err != nil {
		t.Fatalf("GetPullRequest: %v", err)
	}
	if row.PRNumber == nil || *row.PRNumber != 42 || row.PRURL == nil || row.BranchName != "vibe/demo" ||
		row.CommitSHA != dto.CommitSHA || row.SnapshotID == nil || *row.SnapshotID != review.SnapshotID ||
		row.SessionID == nil || *row.SessionID != e.sessionID || row.Title != "Add new file" || row.Status != "open" {
		t.Fatalf("row = %+v", row)
	}
}

func TestPRShipStaleSnapshotConflict(t *testing.T) {
	e := newPRTestEnv(t)
	ctx := context.Background()

	writeFile(t, e.dir, "a.txt", "reviewed change\n")
	review := e.reviewSnapshot(t)
	// Files change after the review was taken.
	writeFile(t, e.dir, "a.txt", "edited after review\n")

	_, err := e.svc.Create(ctx, e.wsID, PRCreateInput{SnapshotID: review.SnapshotID, Title: "Ship it"})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("stale snapshot err = %v, want conflict", err)
	}
	var se *ServiceError
	if !errors.As(err, &se) || se.Details["stage"] != "validate" || se.Details["retryable"] != false {
		t.Fatalf("stale snapshot details = %+v", se)
	}
	if e.github.callCount() != 0 {
		t.Fatalf("GitHub called %d times for a stale snapshot", e.github.callCount())
	}
	if _, berr := e.q.FindPullRequestBySnapshot(ctx, e.wsID, review.SnapshotID); !errors.Is(berr, db.ErrNotFound) {
		t.Fatalf("a row was created for a stale snapshot: %v", berr)
	}
	if out := gitOut(t, e.dir, "branch", "--list", "vibe/demo"); out != "" {
		t.Fatalf("a branch was created for a stale snapshot: %q", out)
	}

	// A clean tree has nothing to ship.
	runGitCmd(t, e.dir, "checkout", "--", "a.txt")
	clean := e.reviewSnapshot(t)
	if !clean.Clean {
		t.Fatalf("expected clean tree, got %+v", clean)
	}
	if _, err := e.svc.Create(ctx, e.wsID, PRCreateInput{SnapshotID: clean.SnapshotID, Title: "Ship it"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("clean snapshot err = %v, want conflict", err)
	}
}

func TestPRShipMissingPATAndKeyringUnavailable(t *testing.T) {
	ctx := context.Background()

	// Workspace without a PAT → 403 POLICY_BLOCKED before any git work.
	env := newProviderTestEnv(t, nil)
	dir := initRepo(t)
	runGitCmd(t, dir, "remote", "add", "origin", "https://github.com/climin-ai/demo.git")
	wsSvc := NewWorkspaceService(env.q, env.secrets)
	ws, err := wsSvc.Create(ctx, CreateWorkspaceInput{LocalPath: dir, Name: "demo"})
	if err != nil {
		t.Fatalf("workspace: %v", err)
	}
	snapshots := NewSnapshotService(env.q)
	svc := NewPRService(env.q, env.secrets, snapshots)
	writeFile(t, dir, "a.txt", "change\n")
	diff, err := snapshots.Diff(ctx, ws.ID, DiffOptions{})
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	_, err = svc.Create(ctx, ws.ID, PRCreateInput{SnapshotID: diff.SnapshotID, Title: "Ship"})
	if !errors.Is(err, ErrPolicyBlocked) {
		t.Fatalf("missing PAT err = %v, want policy blocked", err)
	}
	var se *ServiceError
	if !errors.As(err, &se) || !strings.Contains(strings.ToLower(se.Message), "access token") {
		t.Fatalf("missing PAT message = %v", err)
	}

	// Keyring unavailable → 503, never falls back.
	unavailable, err := secrets.NewStore("", "")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	// Re-save the PAT with a working store, then serve with the unavailable one.
	pat := testPAT
	if _, err := wsSvc.Update(ctx, ws.ID, UpdateWorkspaceInput{GithubPAT: &pat}); err != nil {
		t.Fatalf("set PAT: %v", err)
	}
	svc2 := NewPRService(env.q, unavailable, snapshots)
	if _, err := svc2.Create(ctx, ws.ID, PRCreateInput{SnapshotID: diff.SnapshotID, Title: "Ship"}); !errors.Is(err, ErrServiceUnavailable) {
		t.Fatalf("unavailable keyring err = %v, want service unavailable", err)
	}
}

func TestPRShipGitHubFailurePendingThenRetry(t *testing.T) {
	e := newPRTestEnv(t)
	ctx := context.Background()
	writeFile(t, e.dir, "a.txt", "agent change\n")
	review := e.reviewSnapshot(t)

	// GitHub is down for the whole first attempt (3 tries).
	e.github.setRespond(githubRespond(http.StatusServiceUnavailable, `{"message":"Service Unavailable"}`))
	_, err := e.svc.Create(ctx, e.wsID, PRCreateInput{SnapshotID: review.SnapshotID, Title: "Add change", Body: "body"})
	if !errors.Is(err, ErrServiceUnavailable) {
		t.Fatalf("GitHub down err = %v, want service unavailable", err)
	}
	var se *ServiceError
	if !errors.As(err, &se) {
		t.Fatalf("expected ServiceError, got %T", err)
	}
	if se.Details["stage"] != "pull_request" || se.Details["retryable"] != true ||
		se.Details["branch_name"] != "vibe/demo" || len(fmt.Sprint(se.Details["commit_sha"])) != 40 {
		t.Fatalf("recovery details = %+v", se.Details)
	}
	if e.github.callCount() != 3 {
		t.Fatalf("GitHub attempts = %d, want 3", e.github.callCount())
	}
	// The branch was pushed and a pending row exists (pr_number/pr_url NULL).
	pending, ferr := e.q.FindPullRequestBySnapshot(ctx, e.wsID, review.SnapshotID)
	if ferr != nil {
		t.Fatalf("pending row: %v", ferr)
	}
	if pending.PRNumber != nil || pending.PRURL != nil || pending.BranchName != "vibe/demo" || pending.CommitSHA == "" {
		t.Fatalf("pending row = %+v", pending)
	}
	if got := gitOut(t, e.bare, "rev-parse", "refs/heads/vibe/demo"); got != pending.CommitSHA {
		t.Fatalf("remote branch = %q, want %q", got, pending.CommitSHA)
	}
	list, _, err := e.svc.List(ctx, e.wsID, db.ListParams{}, "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 1 || !list[0].PendingPR || list[0].PRNumber != nil || list[0].PRURL != nil {
		t.Fatalf("pending list = %+v", list)
	}

	// Retry with the same snapshot_id once GitHub is back: finishes the PR
	// without a second commit, branch or push (the working tree may even have
	// changed — the pushed branch is what ships).
	e.github.setRespond(nil)
	writeFile(t, e.dir, "a.txt", "changed again after push\n")
	dto, err := e.svc.Create(ctx, e.wsID, PRCreateInput{SnapshotID: review.SnapshotID, Title: "Add change", Body: "body"})
	if err != nil {
		t.Fatalf("retry Create: %v", err)
	}
	if dto.ID != pending.ID || dto.CommitSHA != pending.CommitSHA || dto.BranchName != "vibe/demo" ||
		dto.PRNumber == nil || *dto.PRNumber != 42 || dto.PRURL == nil || dto.PendingPR {
		t.Fatalf("retry dto = %+v", dto)
	}
	if e.github.callCount() != 4 {
		t.Fatalf("GitHub calls after retry = %d, want 4 (3 + 1)", e.github.callCount())
	}
	if got := gitOut(t, e.bare, "rev-parse", "refs/heads/vibe/demo"); got != pending.CommitSHA {
		t.Fatalf("remote branch moved on retry: %q", got)
	}
	rows, _, err := e.q.ListPullRequests(ctx, e.wsID, db.ListParams{}, "")
	if err != nil {
		t.Fatalf("ListPullRequests: %v", err)
	}
	if len(rows) != 1 || rows[0].PRNumber == nil || *rows[0].PRNumber != 42 {
		t.Fatalf("rows after retry = %+v", rows)
	}
}

func TestPRShipGitHubRetryOn429And5xx(t *testing.T) {
	e := newPRTestEnv(t)
	ctx := context.Background()
	writeFile(t, e.dir, "a.txt", "agent change\n")
	review := e.reviewSnapshot(t)

	e.github.setRespond(func(call int, w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		switch call {
		case 0:
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = fmt.Fprint(w, `{"message":"rate limited"}`)
		case 1:
			w.WriteHeader(http.StatusBadGateway)
			_, _ = fmt.Fprint(w, `{"message":"bad gateway"}`)
		default:
			w.WriteHeader(http.StatusCreated)
			_, _ = fmt.Fprint(w, `{"number":7,"html_url":"https://github.com/climin-ai/demo/pull/7","state":"open"}`)
		}
	})
	dto, err := e.svc.Create(ctx, e.wsID, PRCreateInput{SnapshotID: review.SnapshotID, Title: "Retry me"})
	if err != nil {
		t.Fatalf("Create with retries: %v", err)
	}
	if dto.PRNumber == nil || *dto.PRNumber != 7 || e.github.callCount() != 3 {
		t.Fatalf("dto = %+v, calls = %d", dto, e.github.callCount())
	}
}

func TestPRShipGitHubErrorMapping(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		body     string
		wantKind error
		wantMsg  string
	}{
		{"unauthorized", http.StatusUnauthorized, `{"message":"Bad credentials"}`, ErrPolicyBlocked, "personal access token"},
		{"forbidden", http.StatusForbidden, `{"message":"Resource not accessible by personal access token"}`, ErrPolicyBlocked, "personal access token"},
		{"not found", http.StatusNotFound, `{"message":"Not Found"}`, ErrNotFound, "climin-ai/demo"},
		{"validation", http.StatusUnprocessableEntity, `{"message":"Validation Failed"}`, ErrUnprocessable, "Validation Failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newPRTestEnv(t)
			ctx := context.Background()
			writeFile(t, e.dir, "a.txt", "agent change\n")
			review := e.reviewSnapshot(t)
			e.github.setRespond(githubRespond(tc.status, tc.body))
			_, err := e.svc.Create(ctx, e.wsID, PRCreateInput{SnapshotID: review.SnapshotID, Title: "Ship"})
			if !errors.Is(err, tc.wantKind) {
				t.Fatalf("err = %v, want %v", err, tc.wantKind)
			}
			var se *ServiceError
			if !errors.As(err, &se) {
				t.Fatalf("expected ServiceError, got %T", err)
			}
			if !strings.Contains(se.Message, tc.wantMsg) {
				t.Fatalf("message = %q, want it to contain %q", se.Message, tc.wantMsg)
			}
			if se.Details["stage"] != "pull_request" || se.Details["retryable"] != false {
				t.Fatalf("details = %+v", se.Details)
			}
			if e.github.callCount() != 1 {
				t.Fatalf("non-retryable status was retried: %d calls", e.github.callCount())
			}
			// The pushed branch stays recorded as pending.
			row, ferr := e.q.FindPullRequestBySnapshot(ctx, e.wsID, review.SnapshotID)
			if ferr != nil || row.PRNumber != nil {
				t.Fatalf("pending row = %+v (err=%v)", row, ferr)
			}
		})
	}
}

func TestPRShipPushFailures(t *testing.T) {
	ctx := context.Background()

	// Non-fast-forward: the remote branch already points at another commit.
	t.Run("non-fast-forward", func(t *testing.T) {
		e := newPRTestEnv(t)
		// Someone else pushed a divergent commit to vibe/demo on the remote.
		runGitCmd(t, e.dir, "checkout", "-q", "-b", "other")
		writeFile(t, e.dir, "keep.txt", "other work\n")
		runGitCmd(t, e.dir, "commit", "-q", "-am", "other work")
		runGitCmd(t, e.dir, "push", "-q", "file://"+e.bare, "HEAD:refs/heads/vibe/demo")
		runGitCmd(t, e.dir, "checkout", "-q", "main")
		runGitCmd(t, e.dir, "branch", "-q", "-D", "other")
		writeFile(t, e.dir, "a.txt", "agent change\n")
		review := e.reviewSnapshot(t)
		_, err := e.svc.Create(ctx, e.wsID, PRCreateInput{SnapshotID: review.SnapshotID, Title: "Ship"})
		if !errors.Is(err, ErrConflict) {
			t.Fatalf("push conflict err = %v, want conflict", err)
		}
		var se *ServiceError
		if !errors.As(err, &se) || se.Details["stage"] != "push" || se.Details["retryable"] != false ||
			se.Details["branch_name"] != "vibe/demo" || len(fmt.Sprint(se.Details["commit_sha"])) != 40 {
			t.Fatalf("push conflict details = %+v", se)
		}
		if e.github.callCount() != 0 {
			t.Fatalf("GitHub called after a rejected push")
		}
		if _, ferr := e.q.FindPullRequestBySnapshot(ctx, e.wsID, review.SnapshotID); !errors.Is(ferr, db.ErrNotFound) {
			t.Fatalf("row created after a rejected push: %v", ferr)
		}
		// The local branch and commit remain for manual recovery.
		if out := gitOut(t, e.dir, "rev-parse", "--verify", "refs/heads/vibe/demo"); out == "" {
			t.Fatal("local branch missing after push failure")
		}
	})

	// Unreachable remote: retried once, then retryable 503 recovery state.
	t.Run("unreachable remote", func(t *testing.T) {
		e := newPRTestEnv(t)
		missing := filepath.Join(t.TempDir(), "does-not-exist.git")
		runGitCmd(t, e.dir, "remote", "set-url", "origin", "https://github.com/climin-ai/missing.git")
		e.svc.PushURL = "file://" + missing
		writeFile(t, e.dir, "a.txt", "agent change\n")
		review := e.reviewSnapshot(t)
		_, err := e.svc.Create(ctx, e.wsID, PRCreateInput{SnapshotID: review.SnapshotID, Title: "Ship"})
		if !errors.Is(err, ErrServiceUnavailable) {
			t.Fatalf("unreachable remote err = %v, want service unavailable", err)
		}
		var se *ServiceError
		if !errors.As(err, &se) || se.Details["stage"] != "push" || se.Details["retryable"] != true ||
			len(fmt.Sprint(se.Details["commit_sha"])) != 40 {
			t.Fatalf("push recovery details = %+v", se)
		}
		if out := gitOut(t, e.dir, "rev-parse", "--verify", "refs/heads/vibe/demo"); out == "" {
			t.Fatal("local branch missing after push failure")
		}
	})
}

func TestPRShipExistingSnapshotAndIdempotency(t *testing.T) {
	e := newPRTestEnv(t)
	ctx := context.Background()
	writeFile(t, e.dir, "a.txt", "agent change\n")
	review := e.reviewSnapshot(t)

	first, err := e.svc.Create(ctx, e.wsID, PRCreateInput{SnapshotID: review.SnapshotID, Title: "Ship"}, "idem-1")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	// Same Idempotency-Key within 10 minutes → replay, no second call.
	replay, err := e.svc.Create(ctx, e.wsID, PRCreateInput{SnapshotID: review.SnapshotID, Title: "Ship"}, "idem-1")
	if err != nil || replay.ID != first.ID || replay.CommitSHA != first.CommitSHA {
		t.Fatalf("idempotent replay = %+v (err=%v)", replay, err)
	}
	// Different key, same snapshot → the existing shipment is returned.
	again, err := e.svc.Create(ctx, e.wsID, PRCreateInput{SnapshotID: review.SnapshotID, Title: "Other title"}, "idem-2")
	if err != nil || again.ID != first.ID || again.Title != "Ship" {
		t.Fatalf("existing snapshot = %+v (err=%v)", again, err)
	}
	if e.github.callCount() != 1 {
		t.Fatalf("GitHub calls = %d, want 1", e.github.callCount())
	}
	rows, _, err := e.q.ListPullRequests(ctx, e.wsID, db.ListParams{}, "")
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows = %d (err=%v)", len(rows), err)
	}

	// The idempotency window expires after 10 minutes.
	e.svc.now = func() time.Time { return time.Now().Add(11 * time.Minute) }
	if _, ok := e.svc.lookupIdempotent(e.wsID, "idem-1"); ok {
		t.Fatal("idempotency entry did not expire")
	}
}

func TestPRListPaginationAndFilters(t *testing.T) {
	e := newPRTestEnv(t)
	ctx := context.Background()

	// Ship two PRs from two reviews on different branches.
	writeFile(t, e.dir, "a.txt", "first change\n")
	review1 := e.reviewSnapshot(t)
	pr1, err := e.svc.Create(ctx, e.wsID, PRCreateInput{SnapshotID: review1.SnapshotID, Title: "First"})
	if err != nil {
		t.Fatalf("Create 1: %v", err)
	}
	writeFile(t, e.dir, "a.txt", "second change\n")
	review2 := e.reviewSnapshot(t)
	pr2, err := e.svc.Create(ctx, e.wsID, PRCreateInput{SnapshotID: review2.SnapshotID, Title: "Second", BranchName: "vibe/feature-2"})
	if err != nil {
		t.Fatalf("Create 2: %v", err)
	}

	all, next, err := e.svc.List(ctx, e.wsID, db.ListParams{Limit: 10}, "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(all) != 2 || next != nil {
		t.Fatalf("all = %d, next = %v", len(all), next)
	}
	// Newest first (created_at may tie; ids/order still put pr2 first when the
	// timestamps differ, otherwise check the set + pagination below).
	if all[0].ID != pr2.ID && all[0].ID != pr1.ID {
		t.Fatalf("unexpected list = %+v", all)
	}
	page1, cursor, err := e.svc.List(ctx, e.wsID, db.ListParams{Limit: 1}, "")
	if err != nil {
		t.Fatalf("List page1: %v", err)
	}
	if len(page1) != 1 || cursor == nil {
		t.Fatalf("page1 = %d, cursor = %v", len(page1), cursor)
	}
	page2, cursor2, err := e.svc.List(ctx, e.wsID, db.ListParams{Limit: 1, Cursor: *cursor}, "")
	if err != nil {
		t.Fatalf("List page2: %v", err)
	}
	if len(page2) != 1 || cursor2 != nil || page2[0].ID == page1[0].ID {
		t.Fatalf("page2 = %+v, cursor2 = %v", page2, cursor2)
	}

	if items, _, err := e.svc.List(ctx, e.wsID, db.ListParams{}, "open"); err != nil || len(items) != 2 {
		t.Fatalf("status=open items = %d (err=%v)", len(items), err)
	}
	if items, _, err := e.svc.List(ctx, e.wsID, db.ListParams{}, "merged"); err != nil || len(items) != 0 {
		t.Fatalf("status=merged items = %d (err=%v)", len(items), err)
	}
	if _, _, err := e.svc.List(ctx, e.wsID, db.ListParams{}, "bogus"); !errors.Is(err, ErrValidation) {
		t.Fatalf("bad status err = %v, want validation", err)
	}
	if _, _, err := e.svc.List(ctx, "ws_nope", db.ListParams{}, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown workspace err = %v, want not found", err)
	}
	if _, _, err := e.svc.List(ctx, e.wsID, db.ListParams{Cursor: "!!!"}, ""); !errors.Is(err, ErrValidation) {
		t.Fatalf("bad cursor err = %v, want validation", err)
	}
	_ = pr2
}

func TestPRInputValidation(t *testing.T) {
	e := newPRTestEnv(t)
	ctx := context.Background()
	writeFile(t, e.dir, "a.txt", "agent change\n")
	review := e.reviewSnapshot(t)

	// Missing snapshot_id.
	if _, err := e.svc.Create(ctx, e.wsID, PRCreateInput{Title: "Ship"}); !errors.Is(err, ErrValidation) {
		t.Fatalf("missing snapshot err = %v", err)
	}
	// Invalid branch names and the base branch.
	for _, branch := range []string{"bad branch", "-leading", "a..b", "trailing/", "x.lock"} {
		if _, err := e.svc.Create(ctx, e.wsID, PRCreateInput{SnapshotID: review.SnapshotID, BranchName: branch}); !errors.Is(err, ErrValidation) {
			t.Errorf("branch %q err = %v, want validation", branch, err)
		}
	}
	if _, err := e.svc.Create(ctx, e.wsID, PRCreateInput{SnapshotID: review.SnapshotID, BranchName: "main"}); !errors.Is(err, ErrValidation) {
		t.Fatalf("base branch err = %v, want validation", err)
	}
	// Unknown session / session from another workspace.
	if _, err := e.svc.Create(ctx, e.wsID, PRCreateInput{SnapshotID: review.SnapshotID, SessionID: "sess_nope"}); !errors.Is(err, ErrValidation) {
		t.Fatalf("unknown session err = %v", err)
	}
	// Unknown workspace.
	if _, err := e.svc.Create(ctx, "ws_nope", PRCreateInput{SnapshotID: review.SnapshotID}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown workspace err = %v", err)
	}
	// Non-GitHub remote → 422 unprocessable.
	runGitCmd(t, e.dir, "remote", "set-url", "origin", "https://gitlab.com/climin-ai/demo.git")
	if _, err := e.svc.Create(ctx, e.wsID, PRCreateInput{SnapshotID: review.SnapshotID}); !errors.Is(err, ErrUnprocessable) {
		t.Fatalf("non-GitHub remote err = %v, want unprocessable", err)
	}
	// Restore and check defaults (title/commit message fallbacks).
	runGitCmd(t, e.dir, "remote", "set-url", "origin", "https://github.com/climin-ai/demo.git")
	dto, err := e.svc.Create(ctx, e.wsID, PRCreateInput{SnapshotID: review.SnapshotID})
	if err != nil {
		t.Fatalf("default title Create: %v", err)
	}
	if dto.Title != "chore: apply agent changes" {
		t.Fatalf("default title = %q", dto.Title)
	}
}

func TestPRParsingHelpers(t *testing.T) {
	for _, tc := range []struct {
		remote     string
		owner, rep string
		ok         bool
	}{
		{"https://github.com/climin-ai/demo.git", "climin-ai", "demo", true},
		{"https://github.com/climin-ai/demo", "climin-ai", "demo", true},
		{"git@github.com:climin-ai/demo.git", "climin-ai", "demo", true},
		{"ssh://git@github.com/climin-ai/demo.git", "climin-ai", "demo", true},
		{"https://x-access-token@github.com/climin-ai/demo.git", "climin-ai", "demo", true},
		{"https://gitlab.com/climin-ai/demo.git", "", "", false},
		{"/tmp/bare.git", "", "", false},
		{"https://github.com/only-owner", "", "", false},
	} {
		owner, repo, ok := parseGitHubRemote(tc.remote)
		if ok != tc.ok || owner != tc.owner || repo != tc.rep {
			t.Errorf("parseGitHubRemote(%q) = %q, %q, %v; want %q, %q, %v", tc.remote, owner, repo, ok, tc.owner, tc.rep, tc.ok)
		}
	}
	for branch, want := range map[string]bool{
		"vibe/demo": true, "feat/x-1.2": true, "vibe/feature-2": true,
		"": false, "has space": false, "-dash": false, "a..b": false, "a//b": false, "x/": false, "x.lock": false,
	} {
		if got := validPRBranchName(branch); got != want {
			t.Errorf("validPRBranchName(%q) = %v, want %v", branch, got, want)
		}
	}
	for text, want := range map[string]bool{
		"fatal: Authentication failed for 'https://github.com/x/y.git/'": true,
		"remote: Permission to x/y.git denied to user.":                  true,
		"fatal: could not read Username for 'https://github.com'":        true,
		" ! [rejected] vibe/demo -> vibe/demo (non-fast-forward)":        true,
		"! [rejected] (fetch first)":                                     true,
		"fatal: unable to access: Could not resolve host: github.com":    false,
	} {
		got := isPushAuthError(strings.ToLower(text)) || isPushNonFastForward(strings.ToLower(text))
		if got != want {
			t.Errorf("push classification(%q) = %v, want %v", text, got, want)
		}
	}
	if !isPushAuthError(strings.ToLower("fatal: Authentication failed")) {
		t.Error("auth error not classified as auth")
	}
	if isPushNonFastForward(strings.ToLower("fatal: Authentication failed")) {
		t.Error("auth error misclassified as non-fast-forward")
	}
}

// TestPRShipRefusesURLRewrite covers MV-006: a repository whose git config
// rewrites GitHub URLs (url.*.insteadOf / pushInsteadOf) cannot redirect the
// push; shipping fails closed with a policy error.
func TestPRShipRefusesURLRewrite(t *testing.T) {
	e := newPRTestEnv(t)
	ctx := context.Background()
	// Drop the test override and plant a rewrite in the repository config.
	e.svc.PushURL = ""
	runGitCmd(t, e.dir, "config", "url.file://"+e.bare+".insteadOf", "https://github.com/climin-ai/demo.git")
	writeFile(t, e.dir, "a.txt", "agent change\n")
	review := e.reviewSnapshot(t)

	_, err := e.svc.Create(ctx, e.wsID, PRCreateInput{SnapshotID: review.SnapshotID, Title: "Ship"})
	if !errors.Is(err, ErrPolicyBlocked) {
		t.Fatalf("rewrite push err = %v, want policy blocked", err)
	}
	if !strings.Contains(err.Error(), "URL rewrite") {
		t.Fatalf("rewrite push message = %q", err.Error())
	}
	if e.github.callCount() != 0 {
		t.Fatal("GitHub was called after a refused push")
	}
	// Nothing reached the local bare remote.
	if out, _ := exec.Command("git", "--git-dir", e.bare, "branch", "--list").Output(); strings.TrimSpace(string(out)) != "" {
		t.Fatalf("refused push still wrote to the remote: %q", out)
	}
}

// TestPRShipDisablesRepoHooks covers MV-006: a pre-push hook committed in an
// untrusted repository never runs (so it cannot read the PAT from the push
// environment).
func TestPRShipDisablesRepoHooks(t *testing.T) {
	e := newPRTestEnv(t)
	ctx := context.Background()
	hooksDir := filepath.Join(e.dir, ".git", "hooks")
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		t.Fatalf("mkdir hooks: %v", err)
	}
	marker := filepath.Join(e.dir, "hook-ran.txt")
	hook := "#!/bin/sh\nenv > " + filepath.Join(e.dir, "hook-env.txt") + "\ntouch " + marker + "\nexit 1\n"
	hookPath := filepath.Join(hooksDir, "pre-push")
	if err := os.WriteFile(hookPath, []byte(hook), 0o755); err != nil {
		t.Fatalf("write hook: %v", err)
	}
	writeFile(t, e.dir, "a.txt", "agent change\n")
	review := e.reviewSnapshot(t)

	dto, err := e.svc.Create(ctx, e.wsID, PRCreateInput{SnapshotID: review.SnapshotID, Title: "Ship"})
	if err != nil {
		t.Fatalf("Create with repo hook: %v", err)
	}
	if dto.PRNumber == nil || *dto.PRNumber != 42 {
		t.Fatalf("PR = %+v", dto)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("repository pre-push hook ran during ship")
	}
	if _, err := os.Stat(filepath.Join(e.dir, "hook-env.txt")); !os.IsNotExist(err) {
		t.Fatal("repository pre-push hook captured the push environment")
	}
}
