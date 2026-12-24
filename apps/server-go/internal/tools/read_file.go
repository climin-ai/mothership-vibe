package tools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
)

type readFileTool struct{}

type readFileArgs struct {
	Path      string `json:"path"`
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine"`
}

func (t *readFileTool) Name() string { return "read_file" }

// Execute reads a file inside the workspace jail with line numbers, capped at
// 500 lines / 50 KB (whichever is hit first), and reports truncation.
func (t *readFileTool) Execute(_ context.Context, root string, rawArgs json.RawMessage) ToolResult {
	var args readFileArgs
	if err := decodeArgs(rawArgs, &args); err != nil {
		return errorResult(err.Error())
	}
	if strings.TrimSpace(args.Path) == "" {
		return errorResult("invalid arguments: path is required")
	}
	if args.StartLine < 0 || args.EndLine < 0 {
		return errorResult("invalid arguments: startLine/endLine must be >= 1")
	}
	if args.StartLine > 0 && args.EndLine > 0 && args.EndLine < args.StartLine {
		return errorResult("invalid arguments: endLine must be greater than or equal to startLine")
	}

	path, err := ResolvePath(root, args.Path)
	if err != nil {
		return sandboxErrorResult(err)
	}
	// O_NOFOLLOW|O_NONBLOCK closes the TOCTOU gap between ResolvePath and open
	// and keeps a FIFO in the workspace from blocking the run goroutine; the
	// descriptor must be a regular file.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return sandboxErrorResult(fmt.Errorf("%w: symbolic links cannot be read through", ErrSandboxViolation))
		}
		if errors.Is(err, os.ErrNotExist) {
			return errorResult("file does not exist")
		}
		return errorResult(fmt.Sprintf("cannot open file: %v", err))
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return errorResult(fmt.Sprintf("cannot open file: %v", err))
	}
	if info.IsDir() {
		return errorResult("path is a directory, not a file")
	}
	if !info.Mode().IsRegular() {
		return errorResult("path is not a regular file")
	}

	// Binary guard: NUL byte in the first 8 KB.
	head := make([]byte, 8192)
	n, _ := f.Read(head)
	if bytes.IndexByte(head[:n], 0) >= 0 {
		return errorResult("file appears to be binary")
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return errorResult(fmt.Sprintf("cannot read file: %v", err))
	}

	start := args.StartLine
	if start < 1 {
		start = 1
	}
	// explicitEnd: the caller asked for a specific range; reaching it is not
	// "truncation" — truncation only means a cap cut the output.
	explicitEnd := args.EndLine > 0 && args.EndLine >= start
	end := args.EndLine
	if !explicitEnd || end > start+ReadFileMaxLines-1 {
		end = start + ReadFileMaxLines - 1
	}
	maxLines := ReadFileMaxLines
	if explicitEnd {
		maxLines = args.EndLine - start + 1
		if maxLines > ReadFileMaxLines {
			maxLines = ReadFileMaxLines
		}
	}

	reader := bufio.NewReaderSize(f, 64*1024)
	var out strings.Builder
	bytesUsed := 0
	linesUsed := 0
	lineNo := 0
	truncated := false

	for {
		line, _, tooLong, readErr := readBoundedFileLine(reader, ReadFileMaxBytes+32)
		if len(line) == 0 && readErr == io.EOF {
			break
		}
		lineNo++
		if lineNo >= start && lineNo <= end && linesUsed < maxLines {
			trimmed := strings.TrimRight(string(line), "\r\n")
			formatted := fmt.Sprintf("%6d\t%s", lineNo, trimmed)
			need := len(formatted) + 1
			if bytesUsed+need > ReadFileMaxBytes || tooLong {
				// Partial line: fit what remains, then stop.
				remaining := ReadFileMaxBytes - bytesUsed
				if remaining > 0 && linesUsed == 0 {
					if len(formatted) > remaining {
						formatted = formatted[:remaining]
					}
					out.WriteString(formatted)
					linesUsed++
				}
				truncated = true
				break
			}
			if out.Len() > 0 {
				out.WriteByte('\n')
			}
			out.WriteString(formatted)
			bytesUsed += need
			linesUsed++
		}
		if lineNo > end || linesUsed >= maxLines {
			// Only a cap-driven stop with more data left counts as truncation.
			if !explicitEnd && readErr != io.EOF {
				if _, peekErr := reader.Peek(1); peekErr == nil {
					truncated = true
				}
			}
			break
		}
		if readErr != nil {
			break
		}
	}

	return ToolResult{OK: true, Output: out.String(), Truncated: truncated}
}

// readBoundedFileLine reads one line without ever retaining more than max
// bytes. Excess bytes are discarded until the newline so a very long generated
// line cannot allocate its full size.
func readBoundedFileLine(r *bufio.Reader, max int) ([]byte, bool, bool, error) {
	var out []byte
	tooLong := false
	for {
		frag, err := r.ReadSlice('\n')
		if len(frag) > 0 {
			if len(out) < max {
				n := max - len(out)
				if len(frag) < n {
					n = len(frag)
				}
				out = append(out, frag[:n]...)
				if n < len(frag) {
					tooLong = true
				}
			} else {
				tooLong = true
			}
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err == nil {
			return out, true, tooLong, nil
		}
		if errors.Is(err, io.EOF) {
			return out, false, tooLong, io.EOF
		}
		return out, false, tooLong, err
	}
}
