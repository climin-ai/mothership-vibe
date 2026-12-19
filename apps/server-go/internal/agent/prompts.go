package agent

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// DefaultMaxAgentsMDBytes bounds the AGENTS.md injection.
const DefaultMaxAgentsMDBytes = 8 * 1024

// PromptOptions are the inputs to the system prompt builder.
type PromptOptions struct {
	WorkspacePath  string
	WorkspaceName  string
	IsGitRepo      bool
	Branch         string
	Mode           string // build | plan | next | ask | chat
	PermissionMode string // folder_jail | read_only | extended_path | full_disk
	ToolNames      []string
	AgentsMD       string
	Now            time.Time
}

// BuildSystemPrompt returns (staticPart, dynamicPart).
//
// The static part is identical across turns for the same mode/tools, so it
// forms a stable prefix that providers can prompt-cache. Everything that
// changes per turn (date, cwd, branch, permission, AGENTS.md) goes into the
// dynamic part appended after it.
func BuildSystemPrompt(opts PromptOptions) (string, string) {
	var static strings.Builder
	mode := strings.ToLower(strings.TrimSpace(opts.Mode))

	if mode == "chat" {
		// Chat Mode: no repository, no coding rules, no workspace data. Only
		// web_fetch is available and it requires an explicit public http(s) URL.
		static.WriteString("You are Mothership Vibe in Chat Mode, a helpful assistant running locally on the user's Linux desktop.\n\n")
		static.WriteString("Mode: Chat. There is no repository workspace. Only web_fetch is available and it requires an explicit http(s) URL; private, loopback and metadata addresses are refused. You cannot read local files, search code or run commands.\n\n")
		static.WriteString("Guidelines:\n")
		static.WriteString("- Answer the user's question directly and concisely.\n")
		static.WriteString("- Use Markdown when it helps readability.\n")
		static.WriteString("- Never claim to have read, edited or executed anything you did not.\n")
		static.WriteString("- If the user asks about local files or wants edits, explain that Chat Mode has no workspace and suggest opening a folder in Code Mode.\n")
		if len(opts.ToolNames) > 0 {
			static.WriteString("\nAvailable tools:\n")
			for _, name := range opts.ToolNames {
				static.WriteString("- " + name + ": " + toolSummary(name) + "\n")
			}
		}
		var chatDynamic strings.Builder
		now := opts.Now
		if now.IsZero() {
			now = time.Now()
		}
		chatDynamic.WriteString("Environment:\n")
		chatDynamic.WriteString("- Current time (UTC): " + now.UTC().Format("2006-01-02 15:04") + "\n")
		return static.String(), chatDynamic.String()
	}

	static.WriteString("You are Mothership Vibe, an AI coding agent running locally on the user's Linux desktop.\n\n")
	static.WriteString("Rules:\n")
	static.WriteString("- Work only inside the workspace folder. Tool paths are relative to the workspace root; absolute paths and \"..\" escapes are refused.\n")
	static.WriteString("- Never read or write .git/ or .env* files (.env.example and .env.sample are allowed).\n")
	static.WriteString("- Inspect before editing: use the tools rather than guessing file contents.\n")
	static.WriteString("- Prefer small, focused changes; explain what you changed and what you verified.\n")

	static.WriteString("\nMode guidance:\n")
	static.WriteString("- build: you may read, search, edit and run commands subject to the permission policy.\n")
	static.WriteString("- plan: investigate and propose a plan; avoid making changes unless the user asks.\n")
	static.WriteString("- next: execute the next unchecked slice from PLAN.md; keep changes scoped to that slice.\n")
	static.WriteString("- ask: answer questions about the codebase; avoid making changes.\n")

	if len(opts.ToolNames) > 0 {
		static.WriteString("\nAvailable tools:\n")
		for _, name := range opts.ToolNames {
			static.WriteString("- " + name + ": " + toolSummary(name) + "\n")
		}
	}

	var dynamic strings.Builder
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	dynamic.WriteString("Environment:\n")
	dynamic.WriteString("- Current time (UTC): " + now.UTC().Format("2006-01-02 15:04") + "\n")
	if opts.WorkspacePath != "" {
		dynamic.WriteString("- Workspace path: " + opts.WorkspacePath + "\n")
	}
	if opts.WorkspaceName != "" {
		dynamic.WriteString("- Workspace name: " + opts.WorkspaceName + "\n")
	}
	if opts.IsGitRepo {
		branch := opts.Branch
		if branch == "" {
			branch = "main"
		}
		dynamic.WriteString("- Git branch: " + branch + "\n")
	}
	dynamic.WriteString("- Mode: " + mode + "\n")
	if opts.PermissionMode != "" {
		dynamic.WriteString("- Permission mode: " + opts.PermissionMode + "\n")
	}
	if md := strings.TrimSpace(opts.AgentsMD); md != "" {
		dynamic.WriteString("\nAGENTS.md (workspace instructions):\n")
		dynamic.WriteString(md)
		dynamic.WriteString("\n")
	}
	return static.String(), dynamic.String()
}

// CombinedSystemPrompt joins the static and dynamic parts into one system
// message (static prefix first for prompt caching).
func CombinedSystemPrompt(staticPart, dynamicPart string) string {
	return strings.TrimRight(staticPart, "\n") + "\n\n" + dynamicPart
}

func toolSummary(name string) string {
	switch name {
	case "list_files":
		return "list a directory tree inside the workspace (depth-limited)."
	case "read_file":
		return "read a file inside the workspace with line numbers (capped at 500 lines / 50 KB)."
	case "search_code":
		return "search code with ripgrep (5 s timeout, at most 50 matches)."
	case "write_file":
		return "write a file inside the workspace (.git and .env* are blocked)."
	case "git_diff":
		return "show the workspace git diff (read-only, 50 KB cap)."
	case "run_command":
		return "run a shell command in the workspace (denylist, timeout and output caps apply; disabled by default)."
	case "web_fetch":
		return "fetch a public http(s) URL as plain text (SSRF-guarded, 50 KB cap)."
	default:
		return "workspace tool."
	}
}

// LoadAgentsMD reads <root>/AGENTS.md, bounded to maxBytes (default 8 KB).
// Returns "" when the file is missing or unreadable.
func LoadAgentsMD(root string, maxBytes int) string {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxAgentsMDBytes
	}
	data, err := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	if err != nil {
		return ""
	}
	if len(data) > maxBytes {
		return string(data[:maxBytes]) + "\n…[AGENTS.md truncated]"
	}
	return string(data)
}

// DefaultToolSpecs returns function-calling schemas for the named tools.
func DefaultToolSpecs(names []string) []ToolSpec {
	var specs []ToolSpec
	for _, name := range names {
		switch name {
		case "list_files":
			specs = append(specs, ToolSpec{Type: "function", Function: FunctionSpec{
				Name:        "list_files",
				Description: "List a directory tree inside the workspace. Ignores .git and node_modules and hides .env* files.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path":     map[string]any{"type": "string", "description": "Directory relative to the workspace root (default: root)."},
						"maxDepth": map[string]any{"type": "integer", "minimum": 1, "maximum": 10, "description": "Maximum depth (default 3)."},
					},
					"additionalProperties": false,
				},
			}})
		case "read_file":
			specs = append(specs, ToolSpec{Type: "function", Function: FunctionSpec{
				Name:        "read_file",
				Description: "Read a file inside the workspace with line numbers. Capped at 500 lines / 50 KB.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path":      map[string]any{"type": "string", "description": "File path relative to the workspace root."},
						"startLine": map[string]any{"type": "integer", "minimum": 1, "description": "First line to return (1-based)."},
						"endLine":   map[string]any{"type": "integer", "minimum": 1, "description": "Last line to return (inclusive)."},
					},
					"required":             []string{"path"},
					"additionalProperties": false,
				},
			}})
		case "search_code":
			specs = append(specs, ToolSpec{Type: "function", Function: FunctionSpec{
				Name:        "search_code",
				Description: "Search code with ripgrep. Returns path:line:text matches (max 50, 5 s timeout).",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"query": map[string]any{"type": "string", "description": "ripgrep pattern to search for."},
						"path":  map[string]any{"type": "string", "description": "Directory or file relative to the workspace root (default: root)."},
					},
					"required":             []string{"query"},
					"additionalProperties": false,
				},
			}})
		case "write_file":
			specs = append(specs, ToolSpec{Type: "function", Function: FunctionSpec{
				Name:        "write_file",
				Description: "Write a file inside the workspace (creates or replaces it). The parent directory must exist. .git and .env* are blocked.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path":    map[string]any{"type": "string", "description": "File path relative to the workspace root."},
						"content": map[string]any{"type": "string", "description": "Full file content to write."},
					},
					"required":             []string{"path", "content"},
					"additionalProperties": false,
				},
			}})
		case "git_diff":
			specs = append(specs, ToolSpec{Type: "function", Function: FunctionSpec{
				Name:        "git_diff",
				Description: "Show the workspace git diff against HEAD (read-only, 50 KB cap). Set staged to diff the index instead of the working tree.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"staged": map[string]any{"type": "boolean", "description": "Show the staged (index) diff instead of the working tree."},
					},
					"additionalProperties": false,
				},
			}})
		case "run_command":
			specs = append(specs, ToolSpec{Type: "function", Function: FunctionSpec{
				Name:        "run_command",
				Description: "Run a shell command in the workspace with sh -c. Denylist, timeout and 20 KB output cap apply; disabled by default.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"command": map[string]any{"type": "string", "description": "Shell command to run."},
						"cwd":     map[string]any{"type": "string", "description": "Working directory relative to the workspace root (default: root)."},
					},
					"required":             []string{"command"},
					"additionalProperties": false,
				},
			}})
		case "web_fetch":
			specs = append(specs, ToolSpec{Type: "function", Function: FunctionSpec{
				Name:        "web_fetch",
				Description: "Fetch a public http(s) URL as plain text. Private, loopback and metadata addresses are blocked; 10 s timeout, 50 KB output cap.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"url": map[string]any{"type": "string", "description": "Public http:// or https:// URL (standard ports only)."},
					},
					"required":             []string{"url"},
					"additionalProperties": false,
				},
			}})
		default:
			specs = append(specs, ToolSpec{Type: "function", Function: FunctionSpec{
				Name:        name,
				Description: toolSummary(name),
				Parameters:  map[string]any{"type": "object", "properties": map[string]any{}},
			}})
		}
	}
	return specs
}
