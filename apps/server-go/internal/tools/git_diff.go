package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode/utf8"
)

type gitDiffTool struct {
	timeout time.Duration
}

type gitDiffArgs struct {
	Staged bool `json:"staged"`
}

func newGitDiffTool(timeout time.Duration) *gitDiffTool {
	if timeout <= 0 {
		timeout = GitDiffTimeoutSec * time.Second
	}
	return &gitDiffTool{timeout: timeout}
}

func (t *gitDiffTool) Name() string { return "git_diff" }

// Execute returns the workspace diff against HEAD (working tree, or the index
// when `staged` is true). It is strictly read-only (PRD.md §5.1 C2):
//
//   - no external diff drivers or textconv programs (--no-ext-diff --no-textconv),
//     no pager, fsmonitor disabled, optional locks off, and GIT_DIR/GIT_WORK_TREE
//     style variables scrubbed from the inherited environment;
//   - changed paths are filtered through the same protected-path rules as the
//     file tools, so `.git/` and `.env*` changes never reach the model;
//   - output is capped at 50 KB; a cut diff is flagged `truncated` and ends
//     with a note telling the model to inspect files with read_file.
func (t *gitDiffTool) Execute(ctx context.Context, root string, rawArgs json.RawMessage) ToolResult {
	var args gitDiffArgs
	if len(bytes.TrimSpace(rawArgs)) > 0 {
		if err := decodeArgs(rawArgs, &args); err != nil {
			return errorResult(err.Error())
		}
	}
	canonRoot, err := CanonicalRoot(root)
	if err != nil {
		return sandboxErrorResult(err)
	}
	gitPath, err := exec.LookPath("git")
	if err != nil {
		return errorResult("git is not installed or not on PATH")
	}

	runCtx, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()

	base := []string{
		"--no-pager",
		"diff",
		"--no-color",
		"--no-ext-diff",
		"--no-textconv",
		// When the workspace is a subdirectory of a larger repository, show
		// only changes inside it and report paths relative to the workspace.
		"--relative",
	}
	if args.Staged {
		base = append(base, "--cached")
	}

	namesArgs := append(append([]string{}, base...), "--name-only", "-z")
	namesOut, stderr, runErr := runGit(runCtx, gitPath, canonRoot, namesArgs)
	if runErr != nil {
		return t.gitFailure(runCtx, ctx, stderr, runErr)
	}

	safePaths := make([]string, 0)
	for _, name := range strings.Split(namesOut, "\x00") {
		if name == "" || !isDiffSafePath(name) {
			continue
		}
		safePaths = append(safePaths, name)
	}
	if len(safePaths) == 0 {
		return ToolResult{OK: true, Output: "Working tree clean — no changes against HEAD"}
	}

	diffArgs := append(append([]string{}, base...), "--")
	diffArgs = append(diffArgs, safePaths...)
	stdout, stderr, runErr := runGit(runCtx, gitPath, canonRoot, diffArgs)
	if runErr != nil {
		return t.gitFailure(runCtx, ctx, stderr, runErr)
	}
	if strings.TrimSpace(stdout) == "" {
		return ToolResult{OK: true, Output: "Working tree clean — no changes against HEAD"}
	}
	if len(stdout) <= GitDiffMaxBytes {
		return ToolResult{OK: true, Output: stdout}
	}
	clipped := clipUTF8(stdout, GitDiffMaxBytes)
	return ToolResult{
		OK:        true,
		Truncated: true,
		Output:    clipped + "\n[diff truncated at 50 KB — inspect specific files with read_file]",
	}
}

func (t *gitDiffTool) gitFailure(runCtx, ctx context.Context, stderr string, runErr error) ToolResult {
	if runCtx.Err() == context.DeadlineExceeded {
		return errorResult(fmt.Sprintf("git diff timed out after %s", t.timeout))
	}
	if ctx.Err() != nil {
		return errorResult("git diff cancelled")
	}
	msg := strings.TrimSpace(stderr)
	lower := strings.ToLower(msg)
	if strings.Contains(lower, "not a git repository") {
		return errorResult("not a git repository")
	}
	if msg == "" {
		msg = runErr.Error()
	}
	// Collapse multi-line git errors to a single line for the tool result.
	return errorResult("git diff failed: " + strings.Join(strings.Fields(msg), " "))
}

// isDiffSafePath rejects absolute paths, `..` segments and protected segments
// (.git/, .env* — .env.example / .env.sample stay visible, like the file tools).
func isDiffSafePath(name string) bool {
	if strings.HasPrefix(name, "/") || strings.ContainsRune(name, 0) {
		return false
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == ".." {
			return false
		}
	}
	return !ContainsProtectedSegment(name)
}

// clipUTF8 cuts s to at most max bytes without splitting a UTF-8 rune.
func clipUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > max-utf8.UTFMax && cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// runGit runs git in dir with repository hooks/fsmonitor disabled and an
// environment scrubbed of repository-redirecting and interactive variables. It
// returns stdout, stderr and the run error.
func gitArgs(args []string) []string {
	hardening := []string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false"}
	out := make([]string, 0, len(hardening)+len(args))
	out = append(out, hardening...)
	return append(out, args...)
}

func runGit(ctx context.Context, gitPath, dir string, args []string) (string, string, error) {
	cmd := exec.CommandContext(ctx, gitPath, gitArgs(args)...)
	cmd.Dir = dir
	cmd.Env = gitEnv()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

// gitEnv keeps the user's git identity/config env but drops variables that
// could point git at another repository, install an external diff program, or
// prompt/paginate.
func gitEnv() []string {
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
	env := make([]string, 0, len(os.Environ())+4)
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if blocked[key] {
			continue
		}
		env = append(env, entry)
	}
	return append(env,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_PAGER=cat",
		"GIT_EXTERNAL_DIFF=",
		"GIT_OPTIONAL_LOCKS=0",
	)
}
