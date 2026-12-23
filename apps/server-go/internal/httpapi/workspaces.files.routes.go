package httpapi

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

// The inspector Files panel (docs/API.md §5.6/§5.7): a flat, depth-limited
// listing the web collapses into a tree, and a capped read-only preview. Both
// live inside the same jail as the agent's own list_files / read_file tools —
// ignored segments (.git, node_modules), protected paths (.env*, hooks.json),
// no symbolic-link escapes, binary files refused.

const (
	workspaceFilesMaxDepth   = 5
	workspaceFilesMaxEntries = 10_000
	workspaceFileMaxLines    = 500
	workspaceFileMaxBytes    = 50_000
	workspaceFileScanBytes   = 2_000_000
)

type workspaceFilesEntry struct {
	Path      string `json:"path"`
	Type      string `json:"type"` // "file" | "dir"
	GitStatus string `json:"git_status"`
}

// getWorkspaceFilesRow loads the workspace for a Files-panel request and
// returns its local folder.
func getWorkspaceFilesRow(w http.ResponseWriter, ctx context.Context, deps Deps, id string) (string, bool) {
	svc, ok := workspaceServiceOr503(w, deps)
	if !ok {
		return "", false
	}
	dto, err := svc.Get(ctx, id)
	if err != nil {
		writeServiceError(w, err)
		return "", false
	}
	if strings.TrimSpace(dto.LocalPath) == "" {
		writeError(w, http.StatusUnprocessableEntity, CodeUnprocessable, "Workspace has no local folder", nil)
		return "", false
	}
	return dto.LocalPath, true
}

// workspaceGitStatuses maps workspace-relative paths to a simple status word
// (modified / added / deleted / renamed / untracked) from `git status
// --porcelain`. Clean files get "". Best effort: a folder that is not a repo
// (or a broken one) just yields no statuses.
func workspaceGitStatuses(ctx context.Context, root string) map[string]string {
	statuses := map[string]string{}
	statusOut, _, err := services.RunGit(ctx, "git", root, services.DefaultGitTimeout, nil, "status", "--porcelain")
	if err != nil {
		return statuses
	}
	for _, line := range strings.Split(strings.TrimRight(statusOut, "\n"), "\n") {
		if len(line) < 4 {
			continue
		}
		code, path := strings.TrimSpace(line[:2]), strings.TrimSpace(line[3:])
		if path == "" {
			continue
		}
		status := "modified"
		switch {
		case code == "??":
			status = "untracked"
		case strings.HasPrefix(code, "A"):
			status = "added"
		case strings.HasPrefix(code, "D"):
			status = "deleted"
		case strings.HasPrefix(code, "R"):
			status = "renamed"
		}
		statuses[path] = status
	}
	return statuses
}

// workspaceGitListedFiles lists every visible file path (workspace-relative)
// through git itself: tracked files plus untracked-but-not-ignored ones, so
// .gitignore rules hold. gitOK is false for a folder that is not a working
// repo — the caller falls back to a raw walk.
func workspaceGitListedFiles(ctx context.Context, root string) ([]string, bool) {
	out, _, err := services.RunGit(ctx, "git", root, services.DefaultGitTimeout, nil,
		"ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return nil, false
	}
	split := strings.Split(strings.TrimRight(out, "\x00"), "\x00")
	paths := make([]string, 0, len(split))
	for _, path := range split {
		if path = strings.TrimSpace(path); path != "" {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	return paths, true
}

// GET /api/v1/workspaces/{id}/files (docs/API.md §5.6). `path` scopes to a
// subdirectory (relative, default root); `max_depth` (web) / `depth` (docs)
// defaults to 5 and is capped at 5.
func workspaceFilesHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		ctx := r.Context()
		root, ok := getWorkspaceFilesRow(w, ctx, deps, id)
		if !ok {
			return
		}

		query := r.URL.Query()
		relPath := strings.TrimSpace(query.Get("path"))
		depth := workspaceFilesMaxDepth
		for _, key := range []string{"max_depth", "depth"} {
			if raw := query.Get(key); raw != "" {
				parsed, err := strconv.Atoi(raw)
				if err != nil || parsed < 1 {
					writeError(w, http.StatusBadRequest, CodeValidationError, "max_depth must be a positive integer", nil)
					return
				}
				depth = parsed
			}
		}
		if depth > workspaceFilesMaxDepth {
			depth = workspaceFilesMaxDepth
		}

		base, baseRel := root, ""
		if relPath != "" && relPath != "." {
			resolved, err := tools.ResolvePath(root, relPath)
			if err != nil {
				writeError(w, http.StatusForbidden, CodeSandboxViolation, "Path escapes the workspace", nil)
				return
			}
			info, err := os.Stat(resolved)
			if err != nil || !info.IsDir() {
				writeError(w, http.StatusNotFound, CodeNotFound, "Folder not found", nil)
				return
			}
			base = resolved
			baseRel = strings.TrimSuffix(relPath, "/")
		}

		statuses := workspaceGitStatuses(ctx, root)

		// A git repo lists tracked + untracked-but-not-ignored files through
		// git itself (so .gitignore rules hold: no *.log, no build outputs);
		// a non-git folder falls back to a raw walk. Both skip protected
		// paths (.env*, hooks.json, …).
		var files []workspaceFilesEntry
		truncated := false
		paths, gitOK := workspaceGitListedFiles(ctx, root)
		if gitOK {
			seen := map[string]bool{}
			for _, path := range paths {
				if baseRel != "" {
					if !strings.HasPrefix(path, baseRel+"/") {
						continue
					}
					path = path[len(baseRel)+1:]
				}
				if tools.ContainsProtectedSegment(path) {
					continue
				}
				if len(files)+len(seen) >= workspaceFilesMaxEntries {
					truncated = true
					break
				}
				// Dir entries for every ancestor above the file, within depth.
				segments := strings.Split(path, "/")
				for i := 1; i < len(segments); i++ {
					dirRel := strings.Join(segments[:i], "/")
					if i <= depth && !seen[dirRel] {
						seen[dirRel] = true
						files = append(files, workspaceFilesEntry{Path: dirRel, Type: "dir", GitStatus: statuses[dirRel]})
					}
				}
				fileDepth := len(segments)
				if fileDepth <= depth && !seen[path] {
					seen[path] = true
					files = append(files, workspaceFilesEntry{Path: path, Type: "file", GitStatus: statuses[path]})
				}
			}
		} else {
			var walk func(current, rel string, currentDepth int)
			files = make([]workspaceFilesEntry, 0, 128)
			walk = func(current, rel string, currentDepth int) {
				if truncated {
					return
				}
				children, err := os.ReadDir(current)
				if err != nil {
					return
				}
				sort.Slice(children, func(i, j int) bool { return children[i].Name() < children[j].Name() })
				for _, child := range children {
					name := child.Name()
					if tools.IsIgnoredSegment(name) || tools.IsProtectedSegment(name) {
						continue
					}
					if len(files) >= workspaceFilesMaxEntries {
						truncated = true
						return
					}
					childRel := name
					if rel != "" {
						childRel = rel + "/" + name
					}
					if child.IsDir() {
						files = append(files, workspaceFilesEntry{Path: childRel, Type: "dir", GitStatus: statuses[childRel]})
						if currentDepth < depth {
							walk(filepath.Join(current, name), childRel, currentDepth+1)
						}
					} else {
						files = append(files, workspaceFilesEntry{Path: childRel, Type: "file", GitStatus: statuses[childRel]})
					}
				}
			}
			walk(base, baseRel, 1)
		}

		writeJSON(w, http.StatusOK, map[string]any{"workspace_id": id, "files": files})
	}
}

// GET /api/v1/workspaces/{id}/file (docs/API.md §5.7) — read-only preview,
// capped at 500 lines / 50 KB (`truncated`), binary refused.
func workspaceFileHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		root, ok := getWorkspaceFilesRow(w, r.Context(), deps, id)
		if !ok {
			return
		}

		relPath := strings.TrimSpace(r.URL.Query().Get("path"))
		if relPath == "" {
			writeError(w, http.StatusBadRequest, CodeValidationError, "path is required", nil)
			return
		}
		// Protected paths (.env*, hooks.json, .gitconfig, .git/…) are never
		// readable — the same jail as the agent's read_file tool. They answer
		// 404, indistinguishable from any other hidden file.
		if tools.ContainsProtectedSegment(relPath) {
			writeError(w, http.StatusNotFound, CodeNotFound, "File not found", nil)
			return
		}
		startLine := 1
		endLine := 0
		if raw := r.URL.Query().Get("start_line"); raw != "" {
			parsed, err := strconv.Atoi(raw)
			if err != nil || parsed < 1 {
				writeError(w, http.StatusBadRequest, CodeValidationError, "start_line must be a positive integer", nil)
				return
			}
			startLine = parsed
		}
		if raw := r.URL.Query().Get("end_line"); raw != "" {
			parsed, err := strconv.Atoi(raw)
			if err != nil || parsed < startLine {
				writeError(w, http.StatusBadRequest, CodeValidationError, "end_line must be a line number after start_line", nil)
				return
			}
			endLine = parsed
		}

		path, err := tools.ResolvePath(root, relPath)
		if err != nil {
			writeError(w, http.StatusForbidden, CodeSandboxViolation, "Path escapes the workspace", nil)
			return
		}
		info, err := os.Stat(path)
		if err != nil || info.IsDir() || !info.Mode().IsRegular() {
			writeError(w, http.StatusNotFound, CodeNotFound, "File not found", nil)
			return
		}

		f, err := os.Open(path)
		if err != nil {
			writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not read the file", nil)
			return
		}
		defer f.Close()
		raw, err := io.ReadAll(io.LimitReader(f, workspaceFileScanBytes+1))
		if err != nil {
			writeError(w, http.StatusInternalServerError, CodeInternalError, "Could not read the file", nil)
			return
		}
		tooBig := len(raw) > workspaceFileScanBytes
		scan := raw
		if tooBig {
			scan = raw[:workspaceFileScanBytes]
		}
		for _, b := range scan {
			if b == 0 {
				writeError(w, http.StatusUnprocessableEntity, CodeUnprocessable, "File appears to be binary", nil)
				return
			}
		}

		allLines := strings.Split(strings.TrimRight(string(scan), "\n"), "\n")
		if tooBig {
			// Bigger than the scan budget: the line count is a floor.
			allLines = append(allLines, "…")
		}
		totalLines := len(allLines)

		end := endLine
		if end < startLine || end > startLine+workspaceFileMaxLines-1 {
			end = startLine + workspaceFileMaxLines - 1
		}
		if startLine > totalLines {
			allLines = nil
		} else if end < totalLines {
			allLines = allLines[startLine-1 : end]
		} else {
			allLines = allLines[startLine-1:]
		}
		content := strings.Join(allLines, "\n")
		truncated := startLine+len(allLines)-1 < totalLines && (endLine == 0 || end < totalLines)
		if len(content) > workspaceFileMaxBytes {
			content = content[:workspaceFileMaxBytes]
			truncated = true
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"workspace_id": id, "path": relPath, "content": content,
			"start_line": startLine, "end_line": startLine + len(allLines) - 1,
			"truncated": truncated, "total_lines": totalLines,
		})
	}
}
