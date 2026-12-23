package agent

import (
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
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
	// SessionKind picks the profile flavour (chat | code | vibe, VB-0); the
	// vibe kind adds the plain-language summary block (VB-1) to the dynamic
	// part so the static prefix keeps its prompt-cache hits.
	SessionKind string
	// AskLevel controls ask_user aggressiveness: ask_a_lot | balanced | autonomous (VB-11).
	AskLevel string
	// QuestionCap is the per-run ask_user limit (default 5).
	QuestionCap int
	// DecisionsLog is the formatted session decisions summary injected dynamically (VB-11).
	DecisionsLog string
	// Explain adds the VB-9 beginner explanation contract (short, plain
	// words, one everyday analogy, offer a deeper version). The chat route
	// forces read-only permissions for explain turns.
	Explain bool
	Now     time.Time
}

// vibeSummaryMarker is the fixed line the model ends a Vibe turn with so Go
// can lift the summary into a data-summary chunk (VB-1). Missing block = the
// normal message stands (graceful fallback).
const vibeSummaryMarker = "--- summary ---"

// BuildSystemPrompt returns (staticPart, dynamicPart).
//
// The static part is identical across turns for the same mode/tools, so it
// forms a stable prefix that providers can prompt-cache. Everything that
// changes per turn (date, cwd, branch, permission, AGENTS.md, vibe summary
// instructions) goes into the dynamic part appended after it.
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
		if opts.Explain {
			chatDynamic.WriteString("\n" + explainPromptGuidance(false))
		}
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
		hasAskUser := false
		for _, name := range opts.ToolNames {
			if name == "ask_user" {
				hasAskUser = true
			}
			static.WriteString("- " + name + ": " + toolSummary(name) + "\n")
		}
		if hasAskUser {
			static.WriteString(`
You may ask the user questions with the ask_user tool.
Ask instead of guessing when: you are making an assumption that changes the result;
instructions, files or docs conflict; there are several valid approaches with different
outcomes; a choice is hard to undo; or required information is missing.
Before asking, check the repository and earlier answers. Do not ask what you can find out yourself.
Ask all related questions in one call (maximum 4).
Give 2 to 4 distinct options, each with a one-line trade-off.
Put your recommended option first and add "(Recommended)" to its label.
Never ask for passwords, API keys or other secrets.
Do not ask the same thing twice. Use the decisions log.
`)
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
	if level := strings.ToLower(strings.TrimSpace(opts.AskLevel)); level != "" {
		switch level {
		case "ask_a_lot":
			dynamic.WriteString("- Question level: Ask a lot — ask before making any assumption or choosing between approaches, including in Plan mode.\n")
		case "balanced":
			dynamic.WriteString("- Question level: Balanced — ask only for choices that change the result or are hard to undo.\n")
		case "autonomous":
			dynamic.WriteString("- Question level: Autonomous — decide with the recommended option and state what you chose.\n")
		}
		if opts.QuestionCap > 0 {
			dynamic.WriteString("- Maximum ask_user calls this run: " + strconv.Itoa(opts.QuestionCap) + "\n")
		}
	}
	if strings.EqualFold(strings.TrimSpace(opts.SessionKind), "vibe") && !opts.Explain {
		dynamic.WriteString("- In Vibe mode, phrase ask_user questions and options in plain words without jargon.\n")
		// VB-4: new-idea interview and the /next PLAN.md format (the agent
		// writes PLAN.md in the build turn after plan approval).
		dynamic.WriteString(`
New idea interview (vibe.md VB-4): when the user shares an idea to build, interview them first with ask_user — up to five short multiple-choice questions in total (batch at most four per ask_user call), covering who it is for, what it must do, and any look or style in mind. Use plain words, quick-reply options and put your recommended option first. After the answers, propose the structured plan block; keep every slice small enough for roughly one to two hours of work.

PLAN.md format (the /next format — use it when writing PLAN.md after the plan is approved):
# <short plan title>
## Phase 1 — <phase name>
- [ ] **<short slice title>** · Deps: —
  - Build: <what to build, in plain words>
  - Files: <files likely to change>
  - Verify: ` + "`" + `<one runnable check command>` + "`" + `
Keep top-level checkboxes at column 0 in build order, with indented Build, Files and Verify lines under every slice.
`)
		// VB-1: the plain-language summary contract — dynamic, so the static
		// prefix stays cacheable. The marker line is what Go looks for when
		// lifting the summary into the data-summary chunk.
		dynamic.WriteString(`
End-of-turn summary (required): in the user's words, no jargon. End your reply with exactly this block:

` + vibeSummaryMarker + `
changed: <what you did, one line>
why: <why it mattered to their request>
check: <one thing they can look at to see it worked>
`)
		if mode == "plan" {
			// VB-2: a plan-mode turn proposes the structured plan Go validates
			// (goal + steps with files and risks) before the user approves it.
			dynamic.WriteString(`
This turn proposes a plan. End your reply with exactly this block (valid JSON, one line or pretty-printed):

` + PlanMarker + `
{"goal": "<what the plan achieves>", "steps": [{"id": "s1", "title": "<short title>", "detail": "<what happens>", "files": ["path/in/project"], "risk": "low|medium|high"}], "assumptions": ["<anything you assumed>"], "questions": ["<anything you need answered>"]}
`)
		}
	}
	if opts.Explain {
		vibe := strings.EqualFold(strings.TrimSpace(opts.SessionKind), "vibe")
		dynamic.WriteString("\n" + explainPromptGuidance(vibe))
	}
	if dl := strings.TrimSpace(opts.DecisionsLog); dl != "" {
		dynamic.WriteString("\n" + dl + "\n")
	}
	if md := strings.TrimSpace(opts.AgentsMD); md != "" {
		dynamic.WriteString("\nAGENTS.md (workspace instructions):\n")
		dynamic.WriteString(md)
		dynamic.WriteString("\n")
	}
	return static.String(), dynamic.String()
}

// explainPromptGuidance is the VB-9 explanation contract shared by every
// session kind; Vibe adds the shared glossary words explicitly.
func explainPromptGuidance(vibe bool) string {
	var b strings.Builder
	b.WriteString("Explanation mode (vibe.md VB-9): explain for a beginner in short, plain words. ")
	b.WriteString("Start with what it does and why it matters, give one everyday analogy, and at the end offer a deeper explanation if the user wants one. ")
	b.WriteString("Do not change files or run commands. Avoid jargon; if a technical term is unavoidable, explain it in a few words.\n")
	if vibe {
		b.WriteString("In Vibe mode never leave jargon unexplained — the shared glossary words commit, branch, dependency, port, build, sandbox, checkpoint, diff and shell are available as tooltips, and anything else technical needs a plain phrase next to it.\n")
	}
	return b.String()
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
	case "ask_user":
		return "pause and ask the user 1–4 multiple-choice questions (2–4 options each, recommended first)."
	case "board_post":
		return "post a message to the shared Force board (@name / @all mentions; channels ALL, DEFAULT, TOPIC)."
	case "board_read":
		return "read the shared Force board (optional since_seq, channel, agent and limit filters)."
	case "force_wait":
		return "wait until woken: MENTIONS (you or @all are mentioned), ANYTHING (any new message) or WORKING (another member is working)."
	case "task_claim":
		return "claim a Force task: a specific task_id or the oldest open task."
	case "task_complete":
		return "mark a task you claimed as done or failed, with an optional summary."
	case "branch_diff":
		return "read the review diff of one private branch (or every private branch) — read-only."
	case "verify_report":
		return "record your pass/fail verdict and post the verification report to the board."
	default:
		return "workspace tool."
	}
}

// LoadAgentsMD reads <root>/AGENTS.md, bounded to maxBytes (default 8 KB).
// The file is opened with O_NOFOLLOW and verified to be a regular file on the
// open descriptor, so a repository cannot point AGENTS.md at a host file
// outside the workspace (symlink exfiltration) or stall the run with a FIFO.
// Returns "" when the file is missing, not a regular file, or unreadable.
func LoadAgentsMD(root string, maxBytes int) string {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxAgentsMDBytes
	}
	f, err := os.OpenFile(filepath.Join(root, "AGENTS.md"), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(maxBytes)+1))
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
		case "ask_user":
			specs = append(specs, ToolSpec{Type: "function", Function: FunctionSpec{
				Name:        "ask_user",
				Description: "Ask the user 1 to 4 concise multiple-choice questions instead of guessing. Put the recommended option first with '(Recommended)' in its label. Never ask for secrets or API keys.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"questions": map[string]any{
							"type":     "array",
							"minItems": 1,
							"maxItems": 4,
							"items": map[string]any{
								"type": "object",
								"properties": map[string]any{
									"id":          map[string]any{"type": "string", "minLength": 1, "maxLength": 64},
									"header":      map[string]any{"type": "string", "minLength": 1, "maxLength": 12, "description": "Short chip label (max 12 chars)."},
									"question":    map[string]any{"type": "string", "minLength": 1, "maxLength": 1000},
									"multiSelect": map[string]any{"type": "boolean"},
									"options": map[string]any{
										"type":     "array",
										"minItems": 2,
										"maxItems": 4,
										"items": map[string]any{
											"type": "object",
											"properties": map[string]any{
												"label":       map[string]any{"type": "string", "minLength": 1, "maxLength": 120},
												"description": map[string]any{"type": "string", "minLength": 1, "maxLength": 400},
											},
											"required":             []string{"label", "description"},
											"additionalProperties": false,
										},
									},
								},
								"required":             []string{"id", "header", "question", "options", "multiSelect"},
								"additionalProperties": false,
							},
						},
					},
					"required":             []string{"questions"},
					"additionalProperties": false,
				},
			}})
		case "board_post":
			specs = append(specs, ToolSpec{Type: "function", Function: FunctionSpec{
				Name:        "board_post",
				Description: "Post a message to the shared Force board. @name and @all in the text are parsed as mentions.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"text":     map[string]any{"type": "string", "description": "Message text (max 4000 characters)."},
						"channel":  map[string]any{"type": "string", "enum": []string{"ALL", "DEFAULT", "TOPIC"}, "description": "Channel (default DEFAULT)."},
						"mentions": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Extra member names to mention (optional; @name in text also works)."},
					},
					"required":             []string{"text"},
					"additionalProperties": false,
				},
			}})
		case "board_read":
			specs = append(specs, ToolSpec{Type: "function", Function: FunctionSpec{
				Name:        "board_read",
				Description: "Read the shared Force board ordered by sequence number. Channel ALL (default) shows every channel.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"since_seq": map[string]any{"type": "integer", "minimum": 0, "description": "Only messages with seq greater than this."},
						"channel":   map[string]any{"type": "string", "enum": []string{"ALL", "DEFAULT", "TOPIC"}, "description": "Channel filter (ALL = every channel)."},
						"agent":     map[string]any{"type": "string", "description": "Only messages from this author."},
						"limit":     map[string]any{"type": "integer", "minimum": 1, "maximum": 200, "description": "Maximum messages (default 50)."},
					},
					"additionalProperties": false,
				},
			}})
		case "force_wait":
			specs = append(specs, ToolSpec{Type: "function", Function: FunctionSpec{
				Name:        "force_wait",
				Description: "Block until woken: MENTIONS (a message mentions you or @all), ANYTHING (any new message) or WORKING (another member is working).",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"mode":            map[string]any{"type": "string", "enum": []string{"MENTIONS", "ANYTHING", "WORKING"}, "description": "Wake condition."},
						"timeout_seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 300, "description": "Maximum wait in seconds (default 30)."},
						"since_seq":       map[string]any{"type": "integer", "minimum": 0, "description": "Check messages after this seq before blocking."},
					},
					"required":             []string{"mode"},
					"additionalProperties": false,
				},
			}})
		case "task_claim":
			specs = append(specs, ToolSpec{Type: "function", Function: FunctionSpec{
				Name:        "task_claim",
				Description: "Claim a Force task: a specific task_id, or the oldest open task when omitted. A task can be claimed once.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"task_id": map[string]any{"type": "string", "description": "Task ID to claim (optional)."},
					},
					"additionalProperties": false,
				},
			}})
		case "task_complete":
			specs = append(specs, ToolSpec{Type: "function", Function: FunctionSpec{
				Name:        "task_complete",
				Description: "Mark a task you claimed as done (default) or failed, with an optional summary.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"task_id": map[string]any{"type": "string", "description": "Task ID to complete."},
						"status":  map[string]any{"type": "string", "enum": []string{"done", "failed"}, "description": "Outcome (default done)."},
						"summary": map[string]any{"type": "string", "description": "Short result summary (max 4000 characters)."},
					},
					"required":             []string{"task_id"},
					"additionalProperties": false,
				},
			}})
		case "branch_diff":
			specs = append(specs, ToolSpec{Type: "function", Function: FunctionSpec{
				Name:        "branch_diff",
				Description: "Read the review diff (files, stats and hunks) of one private's branch, or of every private branch when member is omitted. Read-only.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"member": map[string]any{"type": "string", "description": "Private member name (e.g. private-1); omit for every private."},
					},
					"additionalProperties": false,
				},
			}})
		case "verify_report":
			specs = append(specs, ToolSpec{Type: "function", Function: FunctionSpec{
				Name:        "verify_report",
				Description: "Record your pass/fail verdict on the run and post the verification report to the shared board (mentions @major).",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"verdict": map[string]any{"type": "string", "enum": []string{"pass", "fail"}, "description": "Verification verdict."},
						"summary": map[string]any{"type": "string", "description": "Concise pass/fail report (max 4000 characters)."},
					},
					"required":             []string{"verdict", "summary"},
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
