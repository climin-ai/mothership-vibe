// Package tools implements the agent's locked tool surface with the shared
// safety contracts (PRD §5.1 C2, docs/DATABASE.md). Every path is resolved
// inside the workspace root (path-jail), symlinks are canonicalized, and
// protected paths (.git, .env*) are blocked for reads and writes.
package tools

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Hard caps (mirror packages/shared/src/tools.schema.ts TOOL_LIMITS).
const (
	ReadFileMaxLines     = 500
	ReadFileMaxBytes     = 50 * 1024
	SearchCodeTimeoutSec = 5
	SearchCodeMaxMatches = 50
	ListFilesMaxDepth    = 10
	ListFilesMaxEntries  = 2000
	GitDiffMaxBytes      = 50 * 1024
	GitDiffTimeoutSec    = 30
	// run_command: combined stdout+stderr cap, default and hard-ceiling timeout.
	RunCommandMaxOutputBytes = 20 * 1024
	RunCommandDefaultTimeout = 60 * time.Second
	RunCommandMaxTimeout     = 600 * time.Second
	// web_fetch: SSRF-safe read-only fetch limits (mirror TOOL_LIMITS).
	WebFetchTimeout      = 10 * time.Second
	WebFetchMaxRawBytes  = 2 * 1024 * 1024
	WebFetchMaxBytes     = 50 * 1024
	WebFetchMaxRedirects = 5
	WebFetchMaxURLLength = 2048
)

// IgnoredSegments are never traversed or listed.
var IgnoredSegments = []string{".git", "node_modules"}

// ProtectedSegments can never be read or written through the tools.
//   - `.git` (repository metadata, hooks and config) and `.env*` (credentials)
//     are the original protected paths;
//   - `.envrc` (direnv: secrets and arbitrary shell on directory entry),
//     `.gitconfig` (git aliases/hooks/include paths) and `hooks.json`
//     (lifecycle shell commands) are protected for the same reason.
var ProtectedSegments = []string{".git", ".env", ".envrc", ".gitconfig", "hooks.json"}

// EnvTemplateNames stay readable/writable (templates hold no credentials).
var EnvTemplateNames = []string{".env.example", ".env.sample"}

// Sentinel errors mapped to ToolResult.blocked reasons.
var (
	ErrSandboxViolation = errors.New("sandbox_violation")
	ErrProtectedPath    = errors.New("protected_path")
)

// IsProtectedSegment reports whether one path segment is off limits.
// Comparison is case-insensitive so case-insensitive filesystems (FAT, NTFS,
// SMB mounts) cannot bypass the check with `.ENV` or `.GIT`. `.env.example`
// and `.env.sample` are exempt from the `.env` prefix rule.
func IsProtectedSegment(segment string) bool {
	lower := strings.ToLower(segment)
	for _, tpl := range EnvTemplateNames {
		if lower == tpl {
			return false
		}
	}
	for _, p := range ProtectedSegments {
		if lower == p || strings.HasPrefix(lower, p+".") {
			return true
		}
	}
	return false
}

// IsIgnoredSegment reports whether a directory segment is skipped in traversal.
func IsIgnoredSegment(segment string) bool {
	for _, s := range IgnoredSegments {
		if segment == s {
			return true
		}
	}
	return false
}

// ContainsProtectedSegment reports whether any segment of a relative path is
// protected.
func ContainsProtectedSegment(rel string) bool {
	for _, seg := range strings.Split(filepath.ToSlash(rel), "/") {
		if seg == "" || seg == "." {
			continue
		}
		if IsProtectedSegment(seg) {
			return true
		}
	}
	return false
}

// CanonicalRoot resolves the workspace root to its real path.
func CanonicalRoot(root string) (string, error) {
	if strings.TrimSpace(root) == "" {
		return "", fmt.Errorf("%w: empty workspace root", ErrSandboxViolation)
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("%w: workspace root cannot be resolved", ErrSandboxViolation)
	}
	info, err := os.Stat(real)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("%w: workspace root is not a directory", ErrSandboxViolation)
	}
	return filepath.Clean(real), nil
}

// cleanRelativePath validates a tool-supplied relative path lexically and
// joins it under canonRoot (which must already be canonical). Absolute paths,
// NUL bytes, protected segments and `..` escapes are rejected. Symlinks are
// not followed here — callers that read or write decide how to treat them.
func cleanRelativePath(canonRoot, rel string) (string, error) {
	raw := strings.TrimSpace(rel)
	if raw == "" {
		return canonRoot, nil
	}
	raw = filepath.FromSlash(raw)
	if filepath.IsAbs(raw) {
		return "", fmt.Errorf("%w: absolute paths are not allowed", ErrSandboxViolation)
	}
	if strings.ContainsRune(raw, 0) {
		return "", fmt.Errorf("%w: invalid path", ErrSandboxViolation)
	}
	if ContainsProtectedSegment(raw) {
		return "", fmt.Errorf("%w: %s is a protected path", ErrProtectedPath, rel)
	}
	joined := filepath.Join(canonRoot, filepath.Clean(raw))
	if !isInside(canonRoot, joined) {
		return "", fmt.Errorf("%w: path escapes the workspace", ErrSandboxViolation)
	}
	return joined, nil
}

// ResolvePath resolves a tool-supplied relative path inside root.
//
//   - absolute paths are rejected (sandbox violation);
//   - `..` traversal outside root is rejected;
//   - symlinks are canonicalized, and a symlink pointing outside root is
//     rejected;
//   - a protected segment (.git, .env*) is rejected with ErrProtectedPath.
//
// The returned path is canonical when it exists. For a path that does not
// exist yet (future write), the parent directory is canonicalized and the
// final segment appended, so the result is still jail-checked.
func ResolvePath(root, rel string) (string, error) {
	canonRoot, err := CanonicalRoot(root)
	if err != nil {
		return "", err
	}
	joined, err := cleanRelativePath(canonRoot, rel)
	if err != nil {
		return "", err
	}
	if joined == canonRoot {
		return canonRoot, nil
	}

	if real, err := filepath.EvalSymlinks(joined); err == nil {
		real = filepath.Clean(real)
		if !isInside(canonRoot, real) {
			return "", fmt.Errorf("%w: path escapes the workspace through a symlink", ErrSandboxViolation)
		}
		// A symlink may resolve onto a protected file even if its own name is
		// innocuous; check the canonical relative path too.
		if relToRoot, rerr := filepath.Rel(canonRoot, real); rerr == nil && ContainsProtectedSegment(relToRoot) {
			return "", fmt.Errorf("%w: %s resolves to a protected path", ErrProtectedPath, rel)
		}
		return real, nil
	}

	// Target does not exist: resolve the deepest existing ancestor.
	parent := filepath.Dir(joined)
	realParent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return "", fmt.Errorf("%w: parent directory does not exist", ErrSandboxViolation)
	}
	realParent = filepath.Clean(realParent)
	if !isInside(canonRoot, realParent) {
		return "", fmt.Errorf("%w: path escapes the workspace", ErrSandboxViolation)
	}
	resolved := filepath.Join(realParent, filepath.Base(joined))
	if !isInside(canonRoot, resolved) {
		return "", fmt.Errorf("%w: path escapes the workspace", ErrSandboxViolation)
	}
	return resolved, nil
}

// isInside reports whether candidate is root or a descendant of root.
func isInside(root, candidate string) bool {
	if candidate == root {
		return true
	}
	prefix := root
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	return strings.HasPrefix(candidate, prefix)
}
