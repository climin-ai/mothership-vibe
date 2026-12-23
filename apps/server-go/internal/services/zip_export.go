package services

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

// WorkspaceZipExport is a downloadable archive of a workspace's tracked files
// (POST /workspaces/{id}/export/zip, docs/API.md §5.19).
type WorkspaceZipExport struct {
	Filename    string
	ContentType string
	Body        []byte
}

// ExportZip archives the workspace repository's tracked files using
// `git ls-files -z` (so untracked/ignored files never enter the archive) and
// Go's archive/zip. `.git` segments, every `.env*` file, symlinks and
// non-regular files are excluded; files that resolve outside the repository
// are skipped.
func (s *SnapshotService) ExportZip(ctx context.Context, workspaceID string) (*WorkspaceZipExport, error) {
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
	out, _, err := s.git(ctx, repoRoot, nil, "ls-files", "-z")
	if err != nil {
		return nil, unprocessableErr("Tracked files could not be listed: %s", err.Error())
	}
	names := strings.Split(strings.TrimRight(out, "\x00"), "\x00")
	sort.Strings(names)

	realRoot, err := filepath.EvalSymlinks(repoRoot)
	if err != nil {
		realRoot = repoRoot
	}
	realRoot = filepath.Clean(realRoot)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range names {
		rel := strings.TrimSpace(filepath.ToSlash(name))
		if rel == "" || strings.HasPrefix(rel, "/") || rel == ".." || strings.HasPrefix(rel, "../") {
			continue
		}
		segs := strings.Split(rel, "/")
		excluded := false
		for _, seg := range segs {
			lower := strings.ToLower(seg)
			if lower == ".git" || strings.HasPrefix(lower, ".env") {
				excluded = true
				break
			}
		}
		if excluded {
			continue
		}
		full := filepath.Join(repoRoot, filepath.FromSlash(rel))
		info, statErr := os.Lstat(full)
		if statErr != nil || !info.Mode().IsRegular() {
			continue
		}
		realFull, evalErr := filepath.EvalSymlinks(full)
		if evalErr != nil {
			continue
		}
		realFull = filepath.Clean(realFull)
		if !pathWithin(realRoot, realFull) {
			continue
		}
		data, readErr := os.ReadFile(realFull)
		if readErr != nil {
			continue
		}
		header, herr := zip.FileInfoHeader(info)
		if herr != nil {
			continue
		}
		header.Name = rel
		header.Method = zip.Deflate
		w, werr := zw.CreateHeader(header)
		if werr != nil {
			return nil, werr
		}
		if _, werr := w.Write(data); werr != nil {
			return nil, werr
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	filename := strings.TrimSpace(ws.Slug)
	if filename == "" {
		filename = "workspace"
	}
	return &WorkspaceZipExport{
		Filename:    filename + ".zip",
		ContentType: "application/zip",
		Body:        buf.Bytes(),
	}, nil
}

func pathWithin(root, candidate string) bool {
	if candidate == root {
		return true
	}
	return strings.HasPrefix(candidate, root+string(os.PathSeparator))
}
