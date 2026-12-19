package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

type writeFileTool struct{}

type writeFileArgs struct {
	Path    string  `json:"path"`
	Content *string `json:"content"`
}

func (t *writeFileTool) Name() string { return "write_file" }

// writeTarget is the validated destination of a write_file call.
type writeTarget struct {
	path    string
	existed bool
	isDir   bool
}

// Execute writes a file inside the workspace jail (PRD.md §5.1 C2).
//
// Safety contract:
//   - the path is jailed to the workspace root: absolute paths, `..` escapes
//     and symlink escapes are refused;
//   - `.git` and `.env*` segments are refused (.env.example / .env.sample are
//     allowed, matching the read tools);
//   - the parent directory must already exist — a write never creates a tree
//     that was not reviewed;
//   - symlinks, hard links and special files are never written through. A new
//     file is created with O_CREAT|O_EXCL|O_NOFOLLOW, so an entry planted
//     between validation and open fails with EEXIST instead of being followed;
//   - an existing regular file is opened without O_TRUNC, re-verified on the
//     open handle (regular, single link, same device+inode as lstat) and only
//     then truncated and written.
func (t *writeFileTool) Execute(_ context.Context, root string, rawArgs json.RawMessage) ToolResult {
	var args writeFileArgs
	if err := decodeArgs(rawArgs, &args); err != nil {
		return errorResult(err.Error())
	}
	if strings.TrimSpace(args.Path) == "" {
		return errorResult("invalid arguments: path is required")
	}
	if args.Content == nil {
		return errorResult("invalid arguments: content is required")
	}
	data := []byte(*args.Content)

	canonRoot, err := CanonicalRoot(root)
	if err != nil {
		return sandboxErrorResult(err)
	}
	target, err := resolveWritePath(canonRoot, args.Path)
	if err != nil {
		return sandboxErrorResult(err)
	}
	if target.isDir {
		return errorResult(fmt.Sprintf("Path is a directory, not a file: %s", args.Path))
	}

	var writeErr error
	if target.existed {
		writeErr = overwriteContained(target.path, data)
	} else {
		writeErr = createContained(target.path, data)
	}
	if writeErr != nil {
		if errors.Is(writeErr, ErrSandboxViolation) || errors.Is(writeErr, ErrProtectedPath) {
			return sandboxErrorResult(writeErr)
		}
		// Keep OS error details (paths, errno) out of the model's context.
		return errorResult(fmt.Sprintf("Unable to write file: %s", args.Path))
	}

	rel, relErr := filepath.Rel(canonRoot, target.path)
	if relErr != nil {
		rel = args.Path
	}
	verb := "Created"
	if target.existed {
		verb = "Updated"
	}
	return ToolResult{
		OK:     true,
		Output: fmt.Sprintf("%s %s (%d bytes)", verb, filepath.ToSlash(rel), len(data)),
	}
}

// resolveWritePath validates the destination without following the final
// component. Protected paths are refused before any filesystem lookup so
// `.git/...` and `.env*` stay refused even when the parent does not exist.
func resolveWritePath(canonRoot, rel string) (writeTarget, error) {
	joined, err := cleanRelativePath(canonRoot, rel)
	if err != nil {
		return writeTarget{}, err
	}
	if joined == canonRoot {
		return writeTarget{path: canonRoot, existed: true, isDir: true}, nil
	}

	info, lerr := os.Lstat(joined)
	switch {
	case lerr == nil:
		if info.Mode()&os.ModeSymlink != 0 {
			return writeTarget{}, fmt.Errorf("%w: symbolic links cannot be written through", ErrSandboxViolation)
		}
		if info.IsDir() {
			return writeTarget{path: joined, existed: true, isDir: true}, nil
		}
		if !info.Mode().IsRegular() {
			return writeTarget{}, fmt.Errorf("%w: only regular files can be written", ErrSandboxViolation)
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Nlink != 1 {
			return writeTarget{}, fmt.Errorf("%w: hard-linked files cannot be written", ErrSandboxViolation)
		}
		if err := verifyWriteParent(canonRoot, joined); err != nil {
			return writeTarget{}, err
		}
		return writeTarget{path: joined, existed: true}, nil

	case errors.Is(lerr, fs.ErrNotExist):
		// Target does not exist yet: the parent must already exist and resolve
		// inside the jail (a symlinked parent inside the jail is fine as long
		// as its canonical location is still inside the jail and not protected).
		realParent, perr := filepath.EvalSymlinks(filepath.Dir(joined))
		if perr != nil {
			return writeTarget{}, fmt.Errorf("%w: parent directory does not exist", ErrSandboxViolation)
		}
		realParent = filepath.Clean(realParent)
		if !isInside(canonRoot, realParent) {
			return writeTarget{}, fmt.Errorf("%w: path escapes the workspace", ErrSandboxViolation)
		}
		if r, rerr := filepath.Rel(canonRoot, realParent); rerr == nil && ContainsProtectedSegment(r) {
			return writeTarget{}, fmt.Errorf("%w: %s resolves to a protected path", ErrProtectedPath, rel)
		}
		parentInfo, perr := os.Stat(realParent)
		if perr != nil || !parentInfo.IsDir() {
			return writeTarget{}, fmt.Errorf("%w: parent path is not a directory", ErrSandboxViolation)
		}
		name := filepath.Base(joined)
		if ContainsProtectedSegment(name) {
			return writeTarget{}, fmt.Errorf("%w: %s is a protected path", ErrProtectedPath, rel)
		}
		resolved := filepath.Join(realParent, name)
		if !isInside(canonRoot, resolved) {
			return writeTarget{}, fmt.Errorf("%w: path escapes the workspace", ErrSandboxViolation)
		}
		return writeTarget{path: resolved}, nil

	default:
		return writeTarget{}, fmt.Errorf("cannot access path: %v", lerr)
	}
}

// verifyWriteParent canonicalizes the lexical parent directory and confirms it
// stays inside the jail and does not resolve onto a protected directory (for
// example a symlink `docs -> .git`).
func verifyWriteParent(canonRoot, target string) error {
	realParent, err := filepath.EvalSymlinks(filepath.Dir(target))
	if err != nil {
		return fmt.Errorf("%w: parent directory cannot be resolved", ErrSandboxViolation)
	}
	realParent = filepath.Clean(realParent)
	if !isInside(canonRoot, realParent) {
		return fmt.Errorf("%w: path escapes the workspace", ErrSandboxViolation)
	}
	if r, rerr := filepath.Rel(canonRoot, realParent); rerr == nil && ContainsProtectedSegment(r) {
		return fmt.Errorf("%w: path resolves to a protected path", ErrProtectedPath)
	}
	return nil
}

// overwriteContained replaces an existing regular file. The file is opened
// without O_TRUNC|O_CREAT, re-validated on the open handle, and only then
// truncated, so a race that swapped in a symlink, hard link or different file
// is caught before any content is destroyed.
func overwriteContained(target string, data []byte) error {
	before, err := os.Lstat(target)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return errors.New("destination changed before it could be written")
		}
		return err
	}
	if before.Mode()&os.ModeSymlink != 0 || !before.Mode().IsRegular() {
		return fmt.Errorf("%w: only regular files can be written", ErrSandboxViolation)
	}

	f, err := os.OpenFile(target, os.O_WRONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return fmt.Errorf("%w: symbolic links cannot be written through", ErrSandboxViolation)
		}
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.EISDIR) {
			return errors.New("destination changed before it could be written")
		}
		return err
	}
	opened, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	if !opened.Mode().IsRegular() {
		_ = f.Close()
		return fmt.Errorf("%w: only regular files can be written", ErrSandboxViolation)
	}
	if st, ok := opened.Sys().(*syscall.Stat_t); ok && st.Nlink != 1 {
		_ = f.Close()
		return fmt.Errorf("%w: hard-linked files cannot be written", ErrSandboxViolation)
	}
	if !os.SameFile(before, opened) {
		_ = f.Close()
		return errors.New("destination changed before it could be written")
	}
	if err := f.Truncate(0); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		_ = f.Close()
		return err
	}
	if err := writeAll(f, data); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// createContained creates a brand-new file atomically (O_EXCL|O_NOFOLLOW) and
// writes the content. An existing entry — including a symlink planted after
// validation — fails with EEXIST instead of being followed or overwritten.
func createContained(target string, data []byte) error {
	f, err := os.OpenFile(
		target,
		os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW|syscall.O_NONBLOCK,
		0o666,
	)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return fmt.Errorf("%w: symbolic links cannot be written through", ErrSandboxViolation)
		}
		if errors.Is(err, fs.ErrExist) {
			return errors.New("destination changed before it could be written")
		}
		return err
	}
	opened, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	if !opened.Mode().IsRegular() {
		_ = f.Close()
		return fmt.Errorf("%w: only regular files can be written", ErrSandboxViolation)
	}
	if st, ok := opened.Sys().(*syscall.Stat_t); ok && st.Nlink != 1 {
		_ = f.Close()
		return fmt.Errorf("%w: hard-linked files cannot be written", ErrSandboxViolation)
	}
	if err := writeAll(f, data); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func writeAll(f *os.File, data []byte) error {
	for len(data) > 0 {
		n, err := f.Write(data)
		if err != nil {
			return err
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}
