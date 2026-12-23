package services

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/secrets"
)

// DefaultGitHubAPIBase is the GitHub REST base URL (tests point the service at
// an httptest fake via PRService.GitHubAPIBase).
const DefaultGitHubAPIBase = "https://api.github.com"

const (
	// PRIdempotencyWindow is how long an Idempotency-Key replays its result.
	PRIdempotencyWindow = 10 * time.Minute
	// prPushTimeout bounds one `git push` (docs/INTEGRATIONS.md §2.3).
	prPushTimeout = 60 * time.Second
	// prGitHubRetries is the total number of attempts for the GitHub REST call
	// (initial try + 2 retries on 429/5xx/network errors).
	prGitHubRetries = 3
	// prRetryBase is the default exponential-backoff base for GitHub retries.
	prRetryBase = 250 * time.Millisecond
)

// PRCreateInput is the body of POST /workspaces/{id}/pr (docs/API.md §5.9).
// Both the documented shape (`title`, `body`) and the web client shape
// (`branch_name`, `commit_message`, `pr_title`, `pr_body`) are accepted.
type PRCreateInput struct {
	SnapshotID    string `json:"snapshot_id"`
	Title         string `json:"title"`
	Body          string `json:"body"`
	SessionID     string `json:"session_id"`
	BranchName    string `json:"branch_name"`
	CommitMessage string `json:"commit_message"`
	PRTitle       string `json:"pr_title"`
	PRBody        string `json:"pr_body"`
	// VB-5: typed confirmation needed to override a high-severity secret
	// block ("ship anyway").
	OverrideConfirmation string `json:"override_confirmation"`
}

// PRDTO is the 201 body of POST /workspaces/{id}/pr and one row of
// GET /workspaces/{id}/prs (docs/API.md §5.9–5.10). PRNumber/PRURL are nil
// while a pushed branch is still waiting for its pull request (pending_pr).
type PRDTO struct {
	ID          string  `json:"id"`
	WorkspaceID string  `json:"workspace_id"`
	SessionID   *string `json:"session_id"`
	BranchName  string  `json:"branch_name"`
	CommitSHA   string  `json:"commit_sha"`
	PRNumber    *int    `json:"pr_number"`
	PRURL       *string `json:"pr_url"`
	SnapshotID  *string `json:"snapshot_id"`
	Title       string  `json:"title"`
	Status      string  `json:"status"`
	PendingPR   bool    `json:"pending_pr,omitempty"`
	CreatedAt   string  `json:"created_at"`
}

// PRService ships a reviewed snapshot: revalidate the review, commit exactly
// the reviewed tree on a `vibe/<slug>` (or caller-chosen) branch, push with the
// workspace PAT (injected only into the push subprocess), open a GitHub pull
// request and record the result in `pull_requests` (docs/API.md §5.9–5.10,
// docs/INTEGRATIONS.md §2.2–2.3, PRD.md Flow 3).
type PRService struct {
	q         *db.Queries
	secrets   *secrets.Store
	snapshots *SnapshotService

	// Safety is the VB-5 ship-review gate; when set, high-severity secrets
	// found in the reviewed diff block commit unless overridden with the
	// typed confirmation phrase.
	Safety *SafetyService
	// GitHubAPIBase overrides the GitHub REST base URL (tests).
	GitHubAPIBase string
	// PushURL overrides the git push target (tests and live smoke runs point
	// it at a local bare repository). When empty, the push target is the
	// canonical https://github.com/<owner>/<repo>.git URL derived from the
	// validated origin remote — never the symbolic `origin` alias, which could
	// be redirected by remote.origin.pushurl or url.*.insteadOf rewrites.
	PushURL string
	// RetryBase overrides the GitHub retry backoff base (tests).
	RetryBase time.Duration
	// PushTimeout overrides the git push timeout (tests).
	PushTimeout time.Duration

	client *http.Client
	// mu serializes ship operations so one snapshot cannot be shipped twice
	// concurrently.
	mu sync.Mutex
	// idemMu guards the in-memory Idempotency-Key replay cache.
	idemMu sync.Mutex
	idem   map[string]prIdempotencyEntry
	now    func() time.Time
}

type prIdempotencyEntry struct {
	dto PRDTO
	at  time.Time
}

// NewPRService wires the PR shipper.
func NewPRService(q *db.Queries, secretStore *secrets.Store, snapshots *SnapshotService) *PRService {
	return &PRService{
		q:             q,
		secrets:       secretStore,
		snapshots:     snapshots,
		GitHubAPIBase: DefaultGitHubAPIBase,
		RetryBase:     prRetryBase,
		PushTimeout:   prPushTimeout,
		client:        &http.Client{Timeout: 30 * time.Second, CheckRedirect: agent.NoRedirect},
		idem:          make(map[string]prIdempotencyEntry),
		now:           time.Now,
	}
}

func toPRDTO(p *db.PullRequestRecord) PRDTO {
	return PRDTO{
		ID:          p.ID,
		WorkspaceID: p.WorkspaceID,
		SessionID:   p.SessionID,
		BranchName:  p.BranchName,
		CommitSHA:   p.CommitSHA,
		PRNumber:    p.PRNumber,
		PRURL:       p.PRURL,
		SnapshotID:  p.SnapshotID,
		Title:       p.Title,
		Status:      p.Status,
		PendingPR:   p.PRNumber == nil,
		CreatedAt:   p.CreatedAt,
	}
}

// Create ships the reviewed snapshot (POST /workspaces/{id}/pr).
//
// Order: validate + revalidate the snapshot → commit the reviewed tree on the
// branch (HEAD/index/worktree untouched) → push with the PAT → insert the
// pending `pull_requests` row (pr_number/pr_url NULL) → open the GitHub PR →
// update the row. Retrying with the same snapshot_id finishes a pending PR
// without creating a second commit or branch; a snapshot that already has a PR
// returns that row. An Idempotency-Key header replays the result for 10 min.
func (s *PRService) Create(ctx context.Context, workspaceID string, in PRCreateInput, idempotencyKeys ...string) (*PRDTO, error) {
	idempotencyKey := ""
	if len(idempotencyKeys) > 0 {
		idempotencyKey = idempotencyKeys[0]
	}
	snapshotID := strings.TrimSpace(in.SnapshotID)
	if snapshotID == "" {
		return nil, validationErr("snapshot_id is required")
	}
	ws, err := s.q.GetWorkspace(ctx, workspaceID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Workspace not found")
		}
		return nil, err
	}
	if cached, ok := s.lookupIdempotent(workspaceID, idempotencyKey); ok {
		return cached, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	// A shipment for this exact reviewed snapshot may already exist: return it
	// when complete, or finish the pending PR when the push had succeeded but
	// the GitHub call failed.
	existing, ferr := s.q.FindPullRequestBySnapshot(ctx, workspaceID, snapshotID)
	if ferr != nil && !errors.Is(ferr, db.ErrNotFound) {
		return nil, ferr
	}
	var pending *db.PullRequestRecord
	if ferr == nil {
		if existing.PRNumber != nil {
			// Already shipped. Only replay when the review is still current: a
			// snapshot from before a later edit is stale and must 409.
			current, derr := s.snapshots.Diff(ctx, workspaceID, DiffOptions{})
			if derr != nil {
				return nil, derr
			}
			if current.SnapshotID != snapshotID {
				return nil, serviceErrDetails(ErrConflict, map[string]any{"stage": "validate", "retryable": false},
					"The files changed since this review. Refresh the review and try again.")
			}
			dto := toPRDTO(existing)
			s.rememberIdempotent(workspaceID, idempotencyKey, dto)
			return &dto, nil
		}
		pending = existing
	}

	// The GitHub REST call always needs the workspace PAT (decrypted from the
	// keyring master key; never logged or returned).
	if ws.GithubPATEncrypted == nil || strings.TrimSpace(*ws.GithubPATEncrypted) == "" {
		return nil, serviceErrDetails(ErrPolicyBlocked, map[string]any{"stage": "validate", "retryable": false},
			"This workspace has no GitHub access token. Add one in Settings → Workspaces before shipping.")
	}
	if s.secrets == nil || !s.secrets.Available() {
		return nil, serviceErrDetails(ErrServiceUnavailable, map[string]any{"stage": "validate", "retryable": false},
			"Keyring unavailable — the GitHub access token cannot be read")
	}
	pat, derr := s.secrets.Decrypt(*ws.GithubPATEncrypted)
	if derr != nil {
		return nil, serviceErrDetails(ErrServiceUnavailable, map[string]any{"stage": "validate", "retryable": false},
			"Stored GitHub access token could not be decrypted")
	}

	repoRoot, rerr := s.snapshots.repoRoot(ctx, ws.LocalPath)
	if rerr != nil {
		return nil, rerr
	}
	// Read the raw configured URL (git config, not `remote get-url`, which
	// expands url.<base>.insteadOf rewrites).
	remoteOut, _, gerr := s.snapshots.git(ctx, repoRoot, nil, "config", "--get", "remote.origin.url")
	if gerr != nil || strings.TrimSpace(remoteOut) == "" {
		return nil, unprocessableErr("Workspace has no origin remote")
	}
	owner, repo, ok := parseGitHubRemote(remoteOut)
	if !ok {
		return nil, unprocessableErr("Workspace remote is not a GitHub repository (%s)", strings.TrimSpace(remoteOut))
	}
	baseBranch := strings.TrimSpace(ws.DefaultBranch)
	if baseBranch == "" {
		baseBranch = "main"
	}

	var branchName, commitSHA, title, body string
	var row *db.PullRequestRecord
	if pending != nil {
		// The branch was pushed on an earlier attempt; finish the PR only.
		branchName = pending.BranchName
		commitSHA = pending.CommitSHA
		title = pending.Title
		body = strings.TrimSpace(firstNonEmpty(in.Body, in.PRBody))
		row = pending
	} else {
		// --- Revalidate the reviewed snapshot against the working tree --------
		review, baseTree, targetTree, rverr := s.snapshots.reviewWithTrees(ctx, workspaceID, DiffOptions{})
		if rverr != nil {
			return nil, rverr
		}
		validateDetails := map[string]any{"stage": "validate", "retryable": false}
		if review.SnapshotID != snapshotID {
			return nil, serviceErrDetails(ErrConflict, validateDetails,
				"The files changed since this review. Refresh the review and try again.")
		}
		if review.Truncated {
			return nil, serviceErrDetails(ErrConflict, validateDetails,
				"This review is too large to ship. Remove some changes and refresh.")
		}
		// Protected files (.env*, .git, hooks.json, …) never ship: they are
		// filtered out of the review diff, so they would otherwise bypass both
		// the visible change list and the secret scan.
		protectedPaths, perr := changedProtectedTreePaths(ctx, s.snapshots, repoRoot, baseTree, targetTree)
		if perr != nil {
			return nil, serviceErrDetails(ErrInternal, validateDetails,
				"Could not verify the reviewed files: %s", perr.Error())
		}
		if len(protectedPaths) > 0 {
			details := map[string]any{
				"stage":     "safety_review",
				"blocked":   true,
				"retryable": false,
				"reason":    "protected_path",
				"protected": protectedPaths,
			}
			return nil, serviceErrDetails(ErrPolicyBlocked, details,
				"This change includes a protected file (%s), which cannot be shipped. Remove it from the changes and add it to .gitignore, then try again.", protectedPaths[0])
		}
		if review.Clean {
			return nil, serviceErrDetails(ErrConflict, validateDetails, "There are no changes to ship.")
		}
		if review.Head == "" {
			return nil, unprocessableErr("The repository has no commits yet; make an initial commit before opening a pull request.")
		}
		if head := s.snapshots.head(ctx, repoRoot); head != review.Head {
			return nil, serviceErrDetails(ErrConflict, validateDetails,
				"HEAD has moved since this review. Refresh the review and try again.")
		}

		// --- VB-5 safety gate (Go decides the block) --------------------------
		if s.Safety != nil {
			if serr := s.Safety.checkForShip(ctx, workspaceID, repoRoot, review, baseTree, targetTree, in.OverrideConfirmation); serr != nil {
				return nil, serr
			}
		}

		var sessionID *string
		if id := strings.TrimSpace(in.SessionID); id != "" {
			sess, serr := s.q.GetSession(ctx, id)
			if serr != nil {
				if errors.Is(serr, db.ErrNotFound) {
					return nil, validationErr("session_id not found")
				}
				return nil, serr
			}
			if sess.WorkspaceID == nil || *sess.WorkspaceID != workspaceID {
				return nil, validationErr("session_id does not belong to this workspace")
			}
			sessionID = &id
		}

		title = strings.TrimSpace(firstNonEmpty(in.Title, in.PRTitle))
		commitMessage := strings.TrimSpace(in.CommitMessage)
		body = strings.TrimSpace(firstNonEmpty(in.Body, in.PRBody))
		if title == "" && commitMessage == "" {
			// VB-7 Save and share: derive the plain message from the latest
			// VB-1 summary instead of asking the user for commit copy.
			derivedTitle, derivedBody, derivedCommit := s.plainShipCopy(ctx, workspaceID, sessionID, ws.Name)
			title = derivedTitle
			commitMessage = derivedCommit
			if body == "" {
				body = derivedBody
			}
		}
		if commitMessage == "" {
			commitMessage = title
		}
		if commitMessage == "" {
			commitMessage = "chore: apply agent changes"
		}
		if title == "" {
			title = commitMessage
		}
		branchName = strings.TrimSpace(in.BranchName)
		if branchName == "" {
			branchName = defaultPRBranch(ws)
		}
		if !validPRBranchName(branchName) {
			return nil, validationErr("branch_name is not a valid git branch name")
		}
		if branchName == baseBranch {
			return nil, validationErr("branch_name must differ from the base branch %q", baseBranch)
		}

		// --- Commit the reviewed tree only (HEAD/index/worktree untouched) ----
		var cerr error
		commitSHA, cerr = s.commitReviewedTree(ctx, repoRoot, targetTree, commitMessage, review.Head)
		if cerr != nil {
			return nil, serviceErrDetails(ErrInternal, map[string]any{"stage": "commit", "retryable": false},
				"Could not create the commit for the reviewed snapshot: %s", cerr.Error())
		}
		if _, _, uerr := s.snapshots.git(ctx, repoRoot, nil, "update-ref", "refs/heads/"+branchName, commitSHA); uerr != nil {
			return nil, serviceErrDetails(ErrInternal, map[string]any{"stage": "commit", "retryable": false},
				"Could not create branch %s: %s", branchName, uerr.Error())
		}

		// --- Push (PAT injected only into the push subprocess env) ------------
		pushURL := s.pushTarget(owner, repo)
		if rerr := s.ensureNoURLRewrite(ctx, repoRoot); rerr != nil {
			return nil, rerr
		}
		if perr := s.pushWithRetry(ctx, repoRoot, branchName, commitSHA, pushURL, pat); perr != nil {
			return nil, perr
		}

		// --- Record the pending shipment (pr_number/pr_url NULL) --------------
		row = &db.PullRequestRecord{
			WorkspaceID: workspaceID,
			SessionID:   sessionID,
			BranchName:  branchName,
			CommitSHA:   commitSHA,
			SnapshotID:  &snapshotID,
			Title:       title,
			Status:      "open",
			CreatedAt:   nowStamp(),
		}
		if err := s.q.CreatePullRequest(ctx, row); err != nil {
			return nil, serviceErrDetails(ErrInternal, map[string]any{
				"stage": "record", "branch_name": branchName, "commit_sha": commitSHA, "retryable": true,
			}, "The branch was pushed, but the pull request record could not be saved. Retry to finish it.")
		}
	}

	// --- Open the pull request on GitHub --------------------------------------
	number, prURL, gerr := s.createGitHubPR(ctx, pat, owner, repo, title, body, branchName, baseBranch, commitSHA)
	if gerr != nil {
		// The pending row stays (pr_number/pr_url NULL) so a retry with the same
		// snapshot_id completes the PR without committing or pushing again.
		return nil, gerr
	}
	if uerr := s.q.UpdatePullRequestResult(ctx, row.ID, number, prURL, "open"); uerr != nil {
		return nil, serviceErrDetails(ErrInternal, map[string]any{
			"stage": "record", "branch_name": branchName, "commit_sha": commitSHA, "pr_url": prURL, "retryable": true,
		}, "The pull request was created, but its record could not be updated. Retry to finish it.")
	}
	row.PRNumber = &number
	row.PRURL = &prURL
	row.Status = "open"
	dto := toPRDTO(row)
	s.rememberIdempotent(workspaceID, idempotencyKey, dto)
	return &dto, nil
}

// List returns a workspace's PR history newest first (GET /workspaces/{id}/prs).
func (s *PRService) List(ctx context.Context, workspaceID string, params db.ListParams, status string) ([]PRDTO, *string, error) {
	if _, err := s.q.GetWorkspace(ctx, workspaceID); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, nil, notFoundErr("Workspace not found")
		}
		return nil, nil, err
	}
	status = strings.TrimSpace(status)
	switch status {
	case "", "open", "merged", "closed":
	default:
		return nil, nil, validationErr("status must be open, merged or closed")
	}
	items, next, err := s.q.ListPullRequests(ctx, workspaceID, params, status)
	if err != nil {
		if errors.Is(err, db.ErrInvalidCursor) {
			return nil, nil, validationErr("Invalid cursor")
		}
		return nil, nil, err
	}
	out := make([]PRDTO, 0, len(items))
	for i := range items {
		out = append(out, toPRDTO(&items[i]))
	}
	return out, next, nil
}

// ---------------------------------------------------------------------------
// Git: commit the reviewed tree, push with the PAT
// ---------------------------------------------------------------------------

// commitReviewedTree creates a commit object for the reviewed tree with HEAD
// as its parent. It never touches the working tree or the index. Repository
// hooks and fsmonitor are disabled so an untrusted .git/config or hook script
// cannot run during the operation.
func (s *PRService) commitReviewedTree(ctx context.Context, repoRoot, tree, message, parent string) (string, error) {
	hardening := []string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false"}
	out, stderr, err := s.snapshots.git(ctx, repoRoot, nil,
		append(append([]string{}, hardening...), "commit-tree", tree, "-p", parent, "-m", message)...)
	if err != nil && missingGitIdentity(stderr+" "+err.Error()) {
		out, stderr, err = s.snapshots.git(ctx, repoRoot, nil,
			append(append([]string{}, hardening...),
				"-c", "user.name="+snapshotIdentityName,
				"-c", "user.email="+snapshotIdentityEmail,
				"commit-tree", tree, "-p", parent, "-m", message)...)
	}
	if err != nil {
		msg := strings.TrimSpace(stderr)
		if msg == "" {
			msg = err.Error()
		}
		return "", errors.New(firstLine(msg))
	}
	return strings.TrimSpace(out), nil
}

func missingGitIdentity(text string) bool {
	lower := strings.ToLower(text)
	return strings.Contains(lower, "author identity unknown") ||
		strings.Contains(lower, "please tell me who you are") ||
		strings.Contains(lower, "unable to auto-detect email address") ||
		strings.Contains(lower, "empty ident name")
}

// pushEnv returns the scrubbed git environment for the push subprocess. When a
// PAT is present it is injected as a one-shot HTTP Authorization header for
// github.com through GIT_CONFIG_* environment variables — never in argv, never
// written to config, never persisted.
func (s *PRService) pushEnv(pat string) []string {
	env := snapshotGitEnv("GIT_ASKPASS=/bin/false")
	if pat == "" {
		return env
	}
	auth := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + pat))
	return append(env,
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=http.https://github.com/.extraHeader",
		"GIT_CONFIG_VALUE_0=Authorization: Basic "+auth,
	)
}

// pushTarget returns the git URL to push the branch to: the canonical
// https://github.com/<owner>/<repo>.git URL derived from the validated remote,
// unless an explicit override is configured (tests / live smoke runs).
func (s *PRService) pushTarget(owner, repo string) string {
	if override := strings.TrimSpace(s.PushURL); override != "" {
		return override
	}
	return "https://github.com/" + owner + "/" + repo + ".git"
}

// urlRewriteConfig matches url.<base>.insteadOf / url.<base>.pushInsteadOf
// entries: repository config can use them to redirect a push to an unintended
// host while the remote URL still looks like github.com.
var urlRewriteConfig = regexp.MustCompile(`(?i)^url\..*\.(insteadof|pushinsteadof)\b`)

// ensureNoURLRewrite refuses to push when any git config scope defines a URL
// rewrite rule. With the canonical URL as the push target, a rewrite is the
// only way left for an untrusted repository's .git/config to redirect the
// push elsewhere, so it is rejected instead of silently honored.
func (s *PRService) ensureNoURLRewrite(ctx context.Context, repoRoot string) error {
	if strings.TrimSpace(s.PushURL) != "" {
		return nil
	}
	out, _, err := s.snapshots.git(ctx, repoRoot, nil,
		"config", "--get-regexp", `^url\..*\.(insteadof|pushinsteadof)$`)
	if err != nil || strings.TrimSpace(out) == "" {
		// Exit 1 with no output means no rewrite rules are configured.
		return nil
	}
	for _, line := range strings.Split(out, "\n") {
		if urlRewriteConfig.MatchString(strings.TrimSpace(line)) {
			return serviceErrDetails(ErrPolicyBlocked, map[string]any{"stage": "push", "retryable": false},
				"Git config defines a URL rewrite (url.*.insteadOf/pushInsteadOf) that would redirect the push away from GitHub. Remove it to ship a pull request.")
		}
	}
	return nil
}

// gitPush runs `git push` to the canonical push URL in its own process group
// (timeout/cancel kills the whole tree). Repository hooks and fsmonitor are
// disabled on the command line so a hook script in an untrusted repository
// cannot run (and read the PAT) during the push.
func (s *PRService) gitPush(ctx context.Context, repoRoot, branch, pushURL, pat string) (string, error) {
	timeout := s.PushTimeout
	if timeout <= 0 {
		timeout = prPushTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.Command(s.snapshots.gitBinary,
		"-c", "core.hooksPath=/dev/null",
		"-c", "core.fsmonitor=false",
		"push", "--porcelain", pushURL,
		"refs/heads/"+branch+":refs/heads/"+branch)
	cmd.Dir = repoRoot
	cmd.Env = s.pushEnv(pat)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return out.String(), err
	case <-runCtx.Done():
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
		if ctx.Err() != nil {
			return out.String(), errors.New("git push cancelled")
		}
		return out.String(), errors.New("git push timed out")
	}
}

// pushWithRetry pushes the branch, retrying once on a transient failure, and
// maps failures to the recovery error contract (details: stage "push",
// branch_name, commit_sha, retryable).
func (s *PRService) pushWithRetry(ctx context.Context, repoRoot, branch, commitSHA, pushURL, pat string) error {
	details := func(retryable bool) map[string]any {
		return map[string]any{"stage": "push", "branch_name": branch, "commit_sha": commitSHA, "retryable": retryable}
	}
	for attempt := 0; attempt < 2; attempt++ {
		output, err := s.gitPush(ctx, repoRoot, branch, pushURL, pat)
		if err == nil {
			return nil
		}
		text := output + " " + err.Error()
		lower := strings.ToLower(text)
		switch {
		case isPushAuthError(lower):
			return serviceErrDetails(ErrPolicyBlocked, details(false),
				"GitHub rejected the push — check the workspace personal access token.")
		case isPushNonFastForward(lower):
			return serviceErrDetails(ErrConflict, details(false),
				"The remote branch %s already points at a different commit. Review and ship on a new branch.", branch)
		case ctx.Err() != nil:
			return serviceErrDetails(ErrServiceUnavailable, details(true),
				"Pushing %s was interrupted. The branch and commit are still saved; retry when ready.", branch)
		}
		// Transient failure: retry once, then surface the retryable recovery state.
	}
	return serviceErrDetails(ErrServiceUnavailable, details(true),
		"Could not push %s to the remote. The branch and commit are still saved; retry when GitHub is reachable.", branch)
}

func isPushAuthError(lower string) bool {
	for _, needle := range []string{
		"authentication failed",
		"could not read username",
		"could not read password",
		"invalid username or password",
		"terminal prompts disabled",
		"permission to ",
		"permission denied",
		"returned error: 401",
		"returned error: 403",
		"403 forbidden",
		"401 unauthorized",
		"support for password authentication was removed",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

func isPushNonFastForward(lower string) bool {
	for _, needle := range []string{
		"non-fast-forward",
		"fetch first",
		"updates were rejected because the remote contains work",
		"updates were rejected because the tip of your current branch is behind",
		"stale info",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// GitHub REST
// ---------------------------------------------------------------------------

func (s *PRService) githubBase() string {
	if strings.TrimSpace(s.GitHubAPIBase) == "" {
		return DefaultGitHubAPIBase
	}
	return s.GitHubAPIBase
}

func (s *PRService) retryBase() time.Duration {
	if s.RetryBase > 0 {
		return s.RetryBase
	}
	return prRetryBase
}

func (s *PRService) httpClient() *http.Client {
	if s.client != nil {
		return s.client
	}
	return &http.Client{Timeout: 30 * time.Second, CheckRedirect: agent.NoRedirect}
}

// createGitHubPR opens the pull request via GitHub REST
// (POST /repos/{owner}/{repo}/pulls), retrying 429/5xx/network errors up to
// prGitHubRetries attempts with backoff (honoring Retry-After).
func (s *PRService) createGitHubPR(ctx context.Context, pat, owner, repo, title, body, head, base, commitSHA string) (int, string, error) {
	details := func(retryable bool) map[string]any {
		return map[string]any{"stage": "pull_request", "branch_name": head, "commit_sha": commitSHA, "retryable": retryable}
	}
	endpoint := strings.TrimRight(s.githubBase(), "/") + "/repos/" +
		url.PathEscape(owner) + "/" + url.PathEscape(repo) + "/pulls"
	payload, _ := json.Marshal(map[string]string{"title": title, "body": body, "head": head, "base": base})

	for attempt := 0; attempt < prGitHubRetries; attempt++ {
		req, rerr := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if rerr != nil {
			return 0, "", serviceErrDetails(ErrServiceUnavailable, details(true), "Could not build the GitHub request.")
		}
		req.Header.Set("Authorization", "Bearer "+pat)
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "mothership-vibe")

		resp, derr := s.httpClient().Do(req)
		if derr != nil {
			if errors.Is(derr, agent.ErrProviderRedirect) {
				return 0, "", serviceErrDetails(ErrPolicyBlocked, details(false),
					"GitHub redirected the request; redirects are not allowed.")
			}
			if ctx.Err() != nil {
				return 0, "", serviceErrDetails(ErrServiceUnavailable, details(true),
					"Creating the pull request was cancelled. The branch is still pushed; retry to finish it.")
			}
			if attempt < prGitHubRetries-1 {
				s.sleepRetry(ctx, 0, attempt)
				continue
			}
			return 0, "", serviceErrDetails(ErrServiceUnavailable, details(true),
				"The branch was pushed, but GitHub could not be reached. Retry to finish the pull request.")
		}
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()
		var parsed struct {
			Number  int    `json:"number"`
			HTMLURL string `json:"html_url"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(respBody, &parsed)
		ghMessage := strings.TrimSpace(parsed.Message)

		switch {
		case resp.StatusCode == http.StatusCreated || resp.StatusCode == http.StatusOK:
			if parsed.Number <= 0 || parsed.HTMLURL == "" {
				return 0, "", serviceErrDetails(ErrServiceUnavailable, details(true),
					"GitHub returned an unexpected pull request response. Retry to finish the pull request.")
			}
			return parsed.Number, parsed.HTMLURL, nil
		case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
			return 0, "", serviceErrDetails(ErrPolicyBlocked, details(false),
				"GitHub rejected the pull request — check the workspace personal access token permissions.")
		case resp.StatusCode == http.StatusNotFound:
			return 0, "", serviceErrDetails(ErrNotFound, details(false),
				"GitHub repository %s/%s was not found (check the workspace remote URL).", owner, repo)
		case resp.StatusCode == http.StatusUnprocessableEntity:
			if ghMessage == "" {
				ghMessage = "validation failed"
			}
			return 0, "", serviceErrDetails(ErrUnprocessable, details(false),
				"GitHub rejected the pull request: %s", ghMessage)
		case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
			if attempt < prGitHubRetries-1 {
				s.sleepRetry(ctx, parseRetryAfter(resp.Header.Get("Retry-After")), attempt)
				continue
			}
			return 0, "", serviceErrDetails(ErrServiceUnavailable, details(true),
				"The branch was pushed, but GitHub is unavailable (HTTP %d). Retry to finish the pull request.", resp.StatusCode)
		default:
			if ghMessage == "" {
				ghMessage = http.StatusText(resp.StatusCode)
			}
			return 0, "", serviceErrDetails(ErrUnprocessable, details(false),
				"GitHub returned HTTP %d: %s", resp.StatusCode, ghMessage)
		}
	}
	return 0, "", serviceErrDetails(ErrServiceUnavailable, details(true),
		"The branch was pushed, but GitHub could not create the pull request. Retry to finish it.")
}

func (s *PRService) sleepRetry(ctx context.Context, retryAfter time.Duration, attempt int) {
	delay := retryAfter
	if delay <= 0 {
		delay = s.retryBase() << attempt
	}
	if delay > 30*time.Second {
		delay = 30 * time.Second
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

func parseRetryAfter(value string) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if secs, err := strconv.Atoi(value); err == nil && secs >= 0 {
		return time.Duration(secs) * time.Second
	}
	return 0
}

// ---------------------------------------------------------------------------
// Remote parsing, branch naming, idempotency
// ---------------------------------------------------------------------------

// parseGitHubRemote extracts (owner, repo) from a GitHub remote URL:
// https://github.com/owner/repo(.git), git@github.com:owner/repo(.git) or
// ssh://git@github.com/owner/repo(.git).
func parseGitHubRemote(remote string) (owner, repo string, ok bool) {
	remote = strings.TrimSpace(remote)
	var path string
	switch {
	case strings.HasPrefix(remote, "git@github.com:"):
		path = strings.TrimPrefix(remote, "git@github.com:")
	case strings.Contains(remote, "://"):
		u, err := url.Parse(remote)
		if err != nil || !strings.EqualFold(u.Hostname(), "github.com") {
			return "", "", false
		}
		path = strings.TrimPrefix(u.Path, "/")
	default:
		return "", "", false
	}
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	parts := strings.Split(path, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

var prBranchPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)

// validPRBranchName accepts conservative git branch names (no spaces, no
// leading '-', no '..', '//', '@{', trailing '/', '.' or '.lock').
func validPRBranchName(name string) bool {
	if len(name) == 0 || len(name) > 120 || !prBranchPattern.MatchString(name) {
		return false
	}
	if strings.Contains(name, "..") || strings.Contains(name, "//") || strings.Contains(name, "@{") {
		return false
	}
	if strings.HasSuffix(name, "/") || strings.HasSuffix(name, ".") || strings.HasSuffix(name, ".lock") {
		return false
	}
	return true
}

// defaultPRBranch is the documented `vibe/<slug>` branch name.
func defaultPRBranch(ws *db.Workspace) string {
	slug := strings.TrimSpace(ws.Slug)
	if slug == "" {
		slug = "changes"
	}
	return "vibe/" + slug
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func (s *PRService) idemKey(workspaceID, key string) string {
	return workspaceID + "\x00" + key
}

func (s *PRService) lookupIdempotent(workspaceID, key string) (*PRDTO, bool) {
	if strings.TrimSpace(key) == "" {
		return nil, false
	}
	s.idemMu.Lock()
	defer s.idemMu.Unlock()
	entry, ok := s.idem[s.idemKey(workspaceID, key)]
	if !ok {
		return nil, false
	}
	if s.now().Sub(entry.at) > PRIdempotencyWindow {
		delete(s.idem, s.idemKey(workspaceID, key))
		return nil, false
	}
	dto := entry.dto
	return &dto, true
}

func (s *PRService) rememberIdempotent(workspaceID, key string, dto PRDTO) {
	if strings.TrimSpace(key) == "" {
		return
	}
	s.idemMu.Lock()
	defer s.idemMu.Unlock()
	s.idem[s.idemKey(workspaceID, key)] = prIdempotencyEntry{dto: dto, at: s.now()}
}
