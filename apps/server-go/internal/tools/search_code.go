package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type searchCodeTool struct {
	timeout time.Duration
}

type searchCodeArgs struct {
	Query string `json:"query"`
	Path  string `json:"path"`
}

func newSearchCodeTool(timeout time.Duration) *searchCodeTool {
	if timeout <= 0 {
		timeout = SearchCodeTimeoutSec * time.Second
	}
	return &searchCodeTool{timeout: timeout}
}

func (t *searchCodeTool) Name() string { return "search_code" }

// Execute runs ripgrep inside the workspace jail: 5 s timeout, 50 matches max,
// protected files (.env*) and ignored dirs (.git, node_modules) excluded.
func (t *searchCodeTool) Execute(ctx context.Context, root string, rawArgs json.RawMessage) ToolResult {
	var args searchCodeArgs
	if err := decodeArgs(rawArgs, &args); err != nil {
		return errorResult(err.Error())
	}
	query := strings.TrimSpace(args.Query)
	if query == "" {
		return errorResult("invalid arguments: query is required")
	}

	canonRoot, err := CanonicalRoot(root)
	if err != nil {
		return sandboxErrorResult(err)
	}
	target, err := ResolvePath(canonRoot, args.Path)
	if err != nil {
		return sandboxErrorResult(err)
	}
	if _, err := os.Stat(target); err != nil {
		return errorResult("path does not exist")
	}

	rgPath, err := exec.LookPath("rg")
	if err != nil {
		return errorResult("ripgrep (rg) is not installed or not on PATH")
	}

	relTarget, err := filepath.Rel(canonRoot, target)
	if err != nil {
		return sandboxErrorResult(err)
	}
	if relTarget == "." {
		relTarget = "."
	}

	rgArgs := []string{
		"--line-number", "--no-heading", "--color", "never", "--with-filename",
		"--glob", "!**/.git/**",
		"--glob", "!**/node_modules/**",
		"--glob", "!**/.env",
		"--glob", "!**/.env.*",
		"--glob", "!**/.env.example",
		"--glob", "!**/.env.sample",
		"--",
		query,
		relTarget,
	}

	runCtx, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, rgPath, rgArgs...)
	cmd.Dir = canonRoot
	// Scrubbed allowlist env: no VIBE_* variables, secrets, or
	// RIPGREP_CONFIG_PATH (a user rc file could re-enable hidden globs).
	cmd.Env = ScrubbedEnv()
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	if runCtx.Err() == context.DeadlineExceeded {
		return ToolResult{OK: false, Output: fmt.Sprintf("search timed out after %s", t.timeout), Truncated: true}
	}
	if ctx.Err() != nil {
		return ToolResult{OK: false, Output: "search cancelled"}
	}
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			switch exitErr.ExitCode() {
			case 1:
				// No matches: a valid empty result.
				return ToolResult{OK: true, Output: ""}
			default:
				msg := strings.TrimSpace(stderr.String())
				if msg == "" {
					msg = runErr.Error()
				}
				return errorResult(fmt.Sprintf("search failed: %s", msg))
			}
		}
		return errorResult(fmt.Sprintf("search failed: %v", runErr))
	}

	lines := strings.Split(strings.TrimRight(stdout.String(), "\n"), "\n")
	// rg prints "./src/x.ts" when the target is "."; normalize to "src/x.ts".
	for i, line := range lines {
		lines[i] = strings.TrimPrefix(line, "./")
	}
	truncated := false
	if len(lines) > SearchCodeMaxMatches {
		lines = lines[:SearchCodeMaxMatches]
		truncated = true
	}
	return ToolResult{OK: true, Output: strings.Join(lines, "\n"), Truncated: truncated}
}
