package services

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

// DiffPreviewCapBytes is the 250 KB unified-diff preview cap (docs/API.md
// §5.8, PRD.md §5.1 H1).
const DiffPreviewCapBytes = 250 * 1024

// DiffOptions selects what GET /workspaces/{id}/diff compares.
type DiffOptions struct {
	// Staged diffs the index against HEAD (ignored when TurnSnapshotID is set).
	Staged bool
	// TurnSnapshotID diffs the working tree since that pre-turn snapshot.
	TurnSnapshotID string
}

// DiffLine is one line inside a unified-diff hunk.
type DiffLine struct {
	Kind string `json:"kind"` // add | del | context
	Text string `json:"text"`
}

// DiffHunk is one unified-diff hunk.
type DiffHunk struct {
	Header string     `json:"header"`
	Lines  []DiffLine `json:"lines"`
}

// DiffFile is one changed file in the diff review payload.
type DiffFile struct {
	Path      string     `json:"path"`
	Status    string     `json:"status"` // added | modified | deleted
	Additions int        `json:"additions"`
	Deletions int        `json:"deletions"`
	Collapsed bool       `json:"collapsed"`
	Hunks     []DiffHunk `json:"hunks,omitempty"`
}

// DiffResult is the 200 body of GET /workspaces/{id}/diff (docs/API.md §5.8).
type DiffResult struct {
	WorkspaceID    string     `json:"workspace_id"`
	SnapshotID     string     `json:"snapshot_id"`
	Head           string     `json:"head"`
	Branch         string     `json:"branch"`
	Clean          bool       `json:"clean"`
	Truncated      bool       `json:"truncated"`
	Bytes          int        `json:"bytes"`
	Files          []DiffFile `json:"files"`
	CollapsedFiles []DiffFile `json:"collapsed_files"`
	TurnSnapshotID string     `json:"turn_snapshot_id,omitempty"`
}

// ---------------------------------------------------------------------------
// Diff
// ---------------------------------------------------------------------------

// Diff computes the snapshot-bound review diff (docs/API.md §5.8): the working
// tree against HEAD, the index against HEAD (`staged`), or the working tree
// since a turn snapshot (`turn_snapshot_id`). Lockfiles are collapsed (counted,
// hunks omitted) and the unified diff is capped at 250 KB.
func (s *SnapshotService) Diff(ctx context.Context, workspaceID string, opts DiffOptions) (*DiffResult, error) {
	res, _, _, err := s.reviewWithTrees(ctx, workspaceID, opts)
	return res, err
}

// reviewWithTrees is Diff plus the exact git trees it compared (baseTree =
// HEAD / turn snapshot / empty tree, targetTree = the reviewed working-tree or
// index tree). The PR shipper uses targetTree to commit exactly what was
// reviewed.
func (s *SnapshotService) reviewWithTrees(ctx context.Context, workspaceID string, opts DiffOptions) (*DiffResult, string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reviewWithTreesLocked(ctx, workspaceID, opts)
}

// reviewWithTreesLocked is reviewWithTrees with s.mu already held.
func (s *SnapshotService) reviewWithTreesLocked(ctx context.Context, workspaceID string, opts DiffOptions) (*DiffResult, string, string, error) {
	ws, err := s.q.GetWorkspace(ctx, workspaceID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, "", "", notFoundErr("Workspace not found")
		}
		return nil, "", "", err
	}

	repoRoot, err := s.repoRoot(ctx, ws.LocalPath)
	if err != nil {
		return nil, "", "", err
	}
	head := s.head(ctx, repoRoot)

	var baseTree, targetTree string
	turnSnapshotID := ""
	if id := strings.TrimSpace(opts.TurnSnapshotID); id != "" {
		snap, serr := s.q.GetTurnSnapshot(ctx, id)
		if serr != nil {
			if errors.Is(serr, db.ErrNotFound) {
				return nil, "", "", notFoundErr("Turn snapshot not found")
			}
			return nil, "", "", serr
		}
		if snap.WorkspaceID != workspaceID {
			return nil, "", "", conflictErr("Turn snapshot does not belong to this workspace")
		}
		out, _, gerr := s.git(ctx, repoRoot, nil, "rev-parse", snap.SnapshotRef+"^{tree}")
		if gerr != nil {
			return nil, "", "", conflictErr("Snapshot objects are missing from the repository")
		}
		baseTree = strings.TrimSpace(out)
		turnSnapshotID = snap.ID
	} else {
		if head == "" {
			baseTree, err = s.emptyTree(ctx, repoRoot)
			if err != nil {
				return nil, "", "", err
			}
		} else {
			out, _, gerr := s.git(ctx, repoRoot, nil, "rev-parse", head+"^{tree}")
			if gerr != nil {
				return nil, "", "", gerr
			}
			baseTree = strings.TrimSpace(out)
		}
	}

	if turnSnapshotID == "" && opts.Staged {
		out, _, gerr := s.git(ctx, repoRoot, nil, "write-tree")
		if gerr != nil {
			return nil, "", "", unprocessableErr("Index could not be read: %s", gerr.Error())
		}
		targetTree = strings.TrimSpace(out)
	} else {
		targetTree, err = s.workTreeTree(ctx, repoRoot)
		if err != nil {
			return nil, "", "", unprocessableErr("Working tree could not be inspected: %s", err.Error())
		}
	}

	raw, totalBytes, _, err := s.gitCapped(ctx, repoRoot, DiffPreviewCapBytes, "diff",
		"--no-color", "--no-ext-diff", "--no-textconv", "--no-renames", baseTree, targetTree)
	if err != nil {
		return nil, "", "", err
	}
	truncated := totalBytes > DiffPreviewCapBytes
	if truncated {
		// Drop the partial last line so the parser only sees complete lines.
		if idx := bytes.LastIndexByte(raw, '\n'); idx >= 0 {
			raw = raw[:idx+1]
		}
	}
	files, collapsed := parseUnifiedDiff(string(raw))
	if files == nil {
		files = []DiffFile{}
	}
	if collapsed == nil {
		collapsed = []DiffFile{}
	}

	lsTree, _, err := s.git(ctx, repoRoot, nil, "ls-tree", "-r", "-z", targetTree)
	if err != nil {
		return nil, "", "", err
	}
	snapshotID := computeSnapshotID(ws.ID, head, baseTree, targetTree, lsTree)

	branch := ""
	if out, _, berr := s.git(ctx, repoRoot, nil, "symbolic-ref", "--short", "HEAD"); berr == nil {
		branch = strings.TrimSpace(out)
	}
	if branch == "" {
		branch = ws.DefaultBranch
	}

	return &DiffResult{
		WorkspaceID:    ws.ID,
		SnapshotID:     snapshotID,
		Head:           head,
		Branch:         branch,
		Clean:          len(files) == 0 && len(collapsed) == 0,
		Truncated:      truncated,
		Bytes:          totalBytes,
		Files:          files,
		CollapsedFiles: collapsed,
		TurnSnapshotID: turnSnapshotID,
	}, baseTree, targetTree, nil
}

// DiffRefs computes the review-shaped diff between two commits or refs in the
// workspace repository (same payload as Diff; used by the Force per-worker
// diffs, docs/API.md §9.11). Lockfiles are collapsed, protected paths are
// filtered and the unified diff is capped at DiffPreviewCapBytes.
func (s *SnapshotService) DiffRefs(ctx context.Context, workspaceID, baseRef, targetRef string) (*DiffResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ws, err := s.q.GetWorkspace(ctx, workspaceID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Workspace not found")
		}
		return nil, err
	}
	repoRoot, err := s.repoRoot(ctx, ws.LocalPath)
	if err != nil {
		return nil, err
	}
	baseOut, _, err := s.git(ctx, repoRoot, nil, "rev-parse", "--verify", baseRef+"^{tree}")
	if err != nil {
		return nil, conflictErr("Base commit %s could not be read: %s", baseRef, err.Error())
	}
	targetOut, _, err := s.git(ctx, repoRoot, nil, "rev-parse", "--verify", targetRef+"^{tree}")
	if err != nil {
		return nil, conflictErr("Commit %s could not be read: %s", targetRef, err.Error())
	}
	baseTree, targetTree := strings.TrimSpace(baseOut), strings.TrimSpace(targetOut)
	raw, totalBytes, _, err := s.gitCapped(ctx, repoRoot, DiffPreviewCapBytes, "diff",
		"--no-color", "--no-ext-diff", "--no-textconv", "--no-renames", baseTree, targetTree)
	if err != nil {
		return nil, err
	}
	truncated := totalBytes > DiffPreviewCapBytes
	if truncated {
		if idx := bytes.LastIndexByte(raw, '\n'); idx >= 0 {
			raw = raw[:idx+1]
		}
	}
	files, collapsed := parseUnifiedDiff(string(raw))
	if files == nil {
		files = []DiffFile{}
	}
	if collapsed == nil {
		collapsed = []DiffFile{}
	}
	lsTree, _, err := s.git(ctx, repoRoot, nil, "ls-tree", "-r", "-z", targetTree)
	if err != nil {
		return nil, err
	}
	head := s.head(ctx, repoRoot)
	branch := ""
	if out, _, berr := s.git(ctx, repoRoot, nil, "symbolic-ref", "--short", "HEAD"); berr == nil {
		branch = strings.TrimSpace(out)
	}
	if branch == "" {
		branch = ws.DefaultBranch
	}
	return &DiffResult{
		WorkspaceID:    ws.ID,
		SnapshotID:     computeSnapshotID(ws.ID, baseRef, baseTree, targetTree, lsTree),
		Head:           head,
		Branch:         branch,
		Clean:          len(files) == 0 && len(collapsed) == 0,
		Truncated:      truncated,
		Bytes:          totalBytes,
		Files:          files,
		CollapsedFiles: collapsed,
	}, nil
}

// computeSnapshotID binds a review to the workspace, HEAD, both trees and the
// full target file list (path + content hash), so the same tree yields the same
// id and any file change yields a new one.
func computeSnapshotID(workspaceID, head, baseTree, targetTree, lsTree string) string {
	h := sha256.New()
	for _, part := range []string{workspaceID, head, baseTree, targetTree, lsTree} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return "snap_" + hex.EncodeToString(h.Sum(nil))[:16]
}

// collapsedLockfiles are dependency lockfiles whose diffs are collapsed in the
// review (counted, hunks omitted).
var collapsedLockfiles = map[string]bool{
	"pnpm-lock.yaml":      true,
	"package-lock.json":   true,
	"npm-shrinkwrap.json": true,
	"yarn.lock":           true,
	"bun.lockb":           true,
	"bun.lock":            true,
	"Cargo.lock":          true,
	"go.sum":              true,
	"poetry.lock":         true,
	"uv.lock":             true,
	"Pipfile.lock":        true,
	"Gemfile.lock":        true,
	"composer.lock":       true,
	"flake.lock":          true,
}

// parseUnifiedDiff splits `git diff` output into files/hunks, collapses
// lockfiles into the second return value, and filters protected paths (.git/,
// .env* — same rules as the file tools).
func parseUnifiedDiff(diff string) (files []DiffFile, collapsed []DiffFile) {
	var current *DiffFile
	var currentCollapsed bool
	var hunk *DiffHunk
	var inHunk bool
	flush := func() {
		if current == nil {
			return
		}
		if currentCollapsed {
			collapsed = append(collapsed, *current)
		} else {
			files = append(files, *current)
		}
		current = nil
		currentCollapsed = false
		hunk = nil
		inHunk = false
	}
	for _, line := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "diff --git "):
			flush()
			path := pathFromDiffHeader(line)
			if path == "" || tools.ContainsProtectedSegment(path) {
				current = nil
				continue
			}
			current = &DiffFile{Path: path, Status: "modified"}
			currentCollapsed = collapsedLockfiles[filepath.Base(path)]
			current.Collapsed = currentCollapsed
		case current == nil:
			continue
		case strings.HasPrefix(line, "new file mode "):
			current.Status = "added"
		case strings.HasPrefix(line, "deleted file mode "):
			current.Status = "deleted"
		case strings.HasPrefix(line, "--- "):
			if p := stripDiffPath(strings.TrimPrefix(line, "--- "), "a/"); p != "" && p != "/dev/null" {
				current.Path = p
			}
		case strings.HasPrefix(line, "+++ "):
			if p := stripDiffPath(strings.TrimPrefix(line, "+++ "), "b/"); p != "" && p != "/dev/null" {
				current.Path = p
			}
		case strings.HasPrefix(line, "@@ "):
			inHunk = true
			if currentCollapsed {
				// Collapsed files are counted but their hunks are omitted.
				hunk = nil
				continue
			}
			current.Hunks = append(current.Hunks, DiffHunk{Header: strings.TrimRight(line, "\r")})
			hunk = &current.Hunks[len(current.Hunks)-1]
		case strings.HasPrefix(line, "\\"):
			// "\ No newline at end of file" — metadata, not a line.
		case inHunk && (strings.HasPrefix(line, "+") || strings.HasPrefix(line, "-") || strings.HasPrefix(line, " ")):
			kind := "context"
			text := line
			switch line[0] {
			case '+':
				kind, text = "add", line[1:]
				current.Additions++
			case '-':
				kind, text = "del", line[1:]
				current.Deletions++
			case ' ':
				text = line[1:]
			}
			if hunk != nil {
				hunk.Lines = append(hunk.Lines, DiffLine{Kind: kind, Text: text})
			}
		}
	}
	flush()
	return files, collapsed
}

// pathFromDiffHeader extracts the path from `diff --git a/<p> b/<p>`.
func pathFromDiffHeader(line string) string {
	rest := strings.TrimPrefix(line, "diff --git ")
	if idx := strings.LastIndex(rest, " b/"); idx > 0 {
		return stripDiffPath(rest[:idx], "a/")
	}
	return ""
}

// stripDiffPath removes the a/ or b/ prefix and surrounding quotes from a diff
// path.
func stripDiffPath(raw, prefix string) string {
	p := strings.TrimSpace(strings.TrimRight(raw, "\r"))
	if len(p) >= 2 && p[0] == '"' && p[len(p)-1] == '"' {
		if unquoted, err := strconv.Unquote(p); err == nil {
			p = unquoted
		}
	}
	if p == "/dev/null" {
		return p
	}
	if strings.HasPrefix(p, prefix) {
		p = strings.TrimPrefix(p, prefix)
	}
	if p == "" || strings.HasPrefix(p, "/") {
		return ""
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return ""
		}
	}
	return p
}

// sortedPaths is a small helper used by tests and callers that need a stable
// path ordering.
func sortedPaths(files []DiffFile) []string {
	out := make([]string, 0, len(files))
	for _, f := range files {
		out = append(out, f.Path)
	}
	sort.Strings(out)
	return out
}
