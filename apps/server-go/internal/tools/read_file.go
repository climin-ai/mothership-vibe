package tools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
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
	info, err := os.Stat(path)
	if err != nil {
		return errorResult("file does not exist")
	}
	if info.IsDir() {
		return errorResult("path is a directory, not a file")
	}

	f, err := os.Open(path)
	if err != nil {
		return errorResult(fmt.Sprintf("cannot open file: %v", err))
	}
	defer f.Close()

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
		line, readErr := reader.ReadString('\n')
		if len(line) > 0 {
			lineNo++
			if lineNo >= start && lineNo <= end && linesUsed < maxLines {
				trimmed := strings.TrimRight(line, "\r\n")
				formatted := fmt.Sprintf("%6d\t%s", lineNo, trimmed)
				need := len(formatted) + 1
				if bytesUsed+need > ReadFileMaxBytes {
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
				if !explicitEnd && readErr == nil {
					if _, peekErr := reader.Peek(1); peekErr == nil {
						truncated = true
					}
				}
				break
			}
		}
		if readErr != nil {
			break
		}
	}

	return ToolResult{OK: true, Output: out.String(), Truncated: truncated}
}
