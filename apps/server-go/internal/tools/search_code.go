package tools

import (
	"bufio"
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
		"--line-number", "--no-heading", "--color", "never", "--with-filename", "--null",
		"--glob", "!**/.git/**",
		"--glob", "!**/node_modules/**",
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
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return errorResult(fmt.Sprintf("search failed: %v", err))
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return errorResult(fmt.Sprintf("search failed: %v", err))
	}

	lines := make([]string, 0, SearchCodeMaxMatches+1)
	truncated := false
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	var scanErr error
	for scanner.Scan() {
		line, ok := searchResultLine(scanner.Text())
		if !ok {
			continue
		}
		if len(lines) >= SearchCodeMaxMatches {
			truncated = true
			cancel()
			break
		}
		lines = append(lines, line)
	}
	if err := scanner.Err(); err != nil && !truncated {
		scanErr = err
		cancel()
	}
	runErr := cmd.Wait()
	if ctx.Err() != nil {
		return ToolResult{OK: false, Output: "search cancelled"}
	}
	if runCtx.Err() == context.DeadlineExceeded {
		return ToolResult{OK: false, Output: fmt.Sprintf("search timed out after %s", t.timeout), Truncated: true}
	}
	if scanErr != nil {
		return errorResult(fmt.Sprintf("search failed: %v", scanErr))
	}
	if truncated {
		return ToolResult{OK: true, Output: strings.Join(lines, "\n"), Truncated: true}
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
	return ToolResult{OK: true, Output: strings.Join(lines, "\n")}
}

// searchResultLine parses one `rg --null` result, drops protected paths and
// normalizes a leading "./" to the workspace-relative path callers expect.
func searchResultLine(raw string) (string, bool) {
	line := strings.TrimRight(raw, "\r\n")
	sep := strings.IndexByte(line, 0)
	if sep < 0 {
		sep = strings.IndexByte(line, ':')
	}
	if sep <= 0 || sep >= len(line)-1 {
		return "", false
	}
	path := strings.TrimPrefix(line[:sep], "./")
	if path == "" || ContainsProtectedSegment(path) {
		return "", false
	}
	return path + ":" + line[sep+1:], true
}
