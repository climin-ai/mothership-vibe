package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type listFilesTool struct{}

type listFilesArgs struct {
	Path     string `json:"path"`
	MaxDepth int    `json:"maxDepth"`
}

func (t *listFilesTool) Name() string { return "list_files" }

// Execute lists a directory tree under the workspace root: depth-limited,
// ignoring .git/ and node_modules/ and hiding protected paths (.env*).
func (t *listFilesTool) Execute(_ context.Context, root string, rawArgs json.RawMessage) ToolResult {
	var args listFilesArgs
	if err := decodeArgs(rawArgs, &args); err != nil {
		return errorResult(err.Error())
	}
	maxDepth := args.MaxDepth
	if maxDepth == 0 {
		maxDepth = 3
	}
	if maxDepth < 1 || maxDepth > ListFilesMaxDepth {
		return errorResult(fmt.Sprintf("invalid arguments: maxDepth must be between 1 and %d", ListFilesMaxDepth))
	}

	dir, err := ResolvePath(root, args.Path)
	if err != nil {
		return sandboxErrorResult(err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		return errorResult("path does not exist")
	}
	if !info.IsDir() {
		return errorResult("path is not a directory")
	}

	var lines []string
	entries := 0
	truncated := false

	var walk func(current string, depth int, prefix string) bool
	walk = func(current string, depth int, prefix string) bool {
		children, err := os.ReadDir(current)
		if err != nil {
			return true
		}
		sort.Slice(children, func(i, j int) bool { return children[i].Name() < children[j].Name() })
		for _, child := range children {
			name := child.Name()
			if IsIgnoredSegment(name) || IsProtectedSegment(name) {
				continue
			}
			if entries >= ListFilesMaxEntries {
				truncated = true
				return false
			}
			entries++
			rel := name
			if prefix != "" {
				rel = prefix + "/" + name
			}
			isDir := child.IsDir()
			if isDir {
				lines = append(lines, rel+"/")
				if depth < maxDepth {
					if !walk(filepath.Join(current, name), depth+1, rel) {
						return false
					}
				}
			} else {
				lines = append(lines, rel)
			}
		}
		return true
	}
	walk(dir, 1, "")

	return ToolResult{
		OK:        true,
		Output:    strings.Join(lines, "\n"),
		Truncated: truncated,
	}
}
