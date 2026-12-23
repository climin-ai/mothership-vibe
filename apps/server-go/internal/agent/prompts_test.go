package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPromptSplitStaticIsIdenticalAcrossTurns(t *testing.T) {
	t1 := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	t2 := time.Date(2027, 1, 2, 18, 30, 0, 0, time.UTC)
	tools := []string{"list_files", "read_file", "search_code"}

	staticA, dynamicA := BuildSystemPrompt(PromptOptions{
		WorkspacePath: "/home/u/project-a", WorkspaceName: "project-a", IsGitRepo: true, Branch: "main",
		Mode: "build", PermissionMode: "folder_jail", ToolNames: tools, AgentsMD: "Follow the style guide.", Now: t1,
	})
	staticB, dynamicB := BuildSystemPrompt(PromptOptions{
		WorkspacePath: "/home/u/project-b", WorkspaceName: "project-b", IsGitRepo: true, Branch: "feature/x",
		Mode: "build", PermissionMode: "folder_jail", ToolNames: tools, AgentsMD: "Different instructions.", Now: t2,
	})

	if staticA != staticB {
		t.Fatalf("static part must be identical across turns/workspaces\nA:\n%s\nB:\n%s", staticA, staticB)
	}
	if dynamicA == dynamicB {
		t.Fatal("dynamic part should differ between workspaces/dates")
	}
	// Static prefix must not leak per-turn data.
	for _, leak := range []string{"/home/u/project-a", "project-a", "2026-12-19", "feature/x", "Follow the style guide"} {
		if strings.Contains(staticA, leak) {
			t.Errorf("static part contains per-turn data %q", leak)
		}
	}
	// Dynamic part carries the per-turn data.
	for _, want := range []string{"/home/u/project-a", "project-a", "Git branch: main", "2026-12-19 09:00", "Mode: build", "folder_jail", "Follow the style guide"} {
		if !strings.Contains(dynamicA, want) {
			t.Errorf("dynamic part missing %q\n%s", want, dynamicA)
		}
	}
	// Combined prompt starts with the static prefix (prompt-cache friendly).
	combined := CombinedSystemPrompt(staticA, dynamicA)
	if !strings.HasPrefix(combined, strings.TrimRight(staticA, "\n")) {
		t.Fatal("combined prompt must start with the static part")
	}
	_ = dynamicB
}

func TestPromptListsToolsAndChatMode(t *testing.T) {
	static, dynamic := BuildSystemPrompt(PromptOptions{
		Mode: "build", ToolNames: []string{"list_files", "read_file", "search_code"},
		WorkspacePath: "/w", Branch: "main", IsGitRepo: true,
	})
	for _, tool := range []string{"list_files", "read_file", "search_code"} {
		if !strings.Contains(static, "- "+tool+":") {
			t.Errorf("static prompt missing tool %q", tool)
		}
	}
	if !strings.Contains(static, ".env") || !strings.Contains(static, "Never read or write .git/") {
		t.Errorf("static prompt missing protection rules:\n%s", static)
	}
	_ = dynamic

	chatStatic, chatDynamic := BuildSystemPrompt(PromptOptions{Mode: "chat", ToolNames: []string{"web_fetch"}})
	if !strings.Contains(chatStatic, "Mode: Chat") || !strings.Contains(chatStatic, "web_fetch") || !strings.Contains(chatStatic, "no repository workspace") {
		t.Fatalf("chat static prompt = %s", chatStatic)
	}
	if strings.Contains(chatDynamic, "Workspace path") || strings.Contains(chatDynamic, "Git branch") ||
		strings.Contains(chatDynamic, "Permission mode") || strings.Contains(chatDynamic, "Mode:") {
		t.Fatalf("chat dynamic prompt must not include workspace/permission/mode data:\n%s", chatDynamic)
	}
	// Chat Mode is not the coding prompt: no workspace jail or edit rules.
	for _, unwanted := range []string{"Work only inside the workspace folder", "Inspect before editing", "Never read or write .git/", "Mode guidance"} {
		if strings.Contains(chatStatic, unwanted) {
			t.Errorf("chat static prompt must not contain coding rule %q:\n%s", unwanted, chatStatic)
		}
	}
	for _, want := range []string{"Chat Mode", "Never claim to have read", "Code Mode", "- web_fetch:"} {
		if !strings.Contains(chatStatic, want) {
			t.Errorf("chat static prompt missing %q:\n%s", want, chatStatic)
		}
	}
}

func TestLoadAgentsMDBounded(t *testing.T) {
	root := t.TempDir()
	if got := LoadAgentsMD(root, 0); got != "" {
		t.Fatalf("missing AGENTS.md = %q, want empty", got)
	}
	small := "# Rules\nUse tabs.\n"
	_ = os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte(small), 0o644)
	if got := LoadAgentsMD(root, 0); got != small {
		t.Fatalf("small AGENTS.md = %q", got)
	}
	big := strings.Repeat("a", DefaultMaxAgentsMDBytes+500)
	_ = os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte(big), 0o644)
	got := LoadAgentsMD(root, 0)
	if !strings.HasSuffix(got, "[AGENTS.md truncated]") {
		t.Fatal("large AGENTS.md must be truncated with a marker")
	}
	if len(got) > DefaultMaxAgentsMDBytes+64 {
		t.Fatalf("bounded AGENTS.md length = %d", len(got))
	}
}

// TestLoadAgentsMDRefusesSymlinkAndSpecialFile covers MV-003: a repository
// cannot point AGENTS.md outside the workspace (symlink exfiltration) or at a
// FIFO.
func TestLoadAgentsMDRefusesSymlinkAndSpecialFile(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "host-secret.txt")
	if err := os.WriteFile(outside, []byte("HOST_SECRET=do-not-leak"), 0o600); err != nil {
		t.Fatalf("write secret: %v", err)
	}
	root := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "AGENTS.md")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if got := LoadAgentsMD(root, 0); got != "" {
		t.Fatalf("symlinked AGENTS.md leaked content: %q", got)
	}
	// A regular file in the same workspace still loads.
	_ = os.Remove(filepath.Join(root, "AGENTS.md"))
	_ = os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("rules"), 0o644)
	if got := LoadAgentsMD(root, 0); got != "rules" {
		t.Fatalf("regular AGENTS.md = %q, want rules", got)
	}
}

func TestDefaultToolSpecs(t *testing.T) {
	specs := DefaultToolSpecs([]string{"list_files", "read_file", "write_file", "search_code", "run_command", "git_diff", "web_fetch"})
	if len(specs) != 7 {
		t.Fatalf("specs = %d", len(specs))
	}
	byName := map[string]ToolSpec{}
	for _, s := range specs {
		byName[s.Function.Name] = s
		if s.Type != "function" || s.Function.Description == "" {
			t.Fatalf("spec %+v incomplete", s)
		}
	}
	read := byName["read_file"].Function.Parameters
	req, _ := read["required"].([]string)
	if len(req) != 1 || req[0] != "path" {
		t.Fatalf("read_file required = %v", read["required"])
	}
	if _, ok := byName["list_files"].Function.Parameters["required"]; ok {
		t.Fatal("list_files should have no required args")
	}
	search := byName["search_code"].Function.Parameters
	req, _ = search["required"].([]string)
	if len(req) != 1 || req[0] != "query" {
		t.Fatalf("search_code required = %v", search["required"])
	}
	write := byName["write_file"].Function.Parameters
	req, _ = write["required"].([]string)
	if len(req) != 2 || req[0] != "path" || req[1] != "content" {
		t.Fatalf("write_file required = %v", write["required"])
	}
	props, _ := write["properties"].(map[string]any)
	if _, ok := props["path"]; !ok {
		t.Fatalf("write_file properties = %v", write["properties"])
	}
	if _, ok := props["content"]; !ok {
		t.Fatalf("write_file properties = %v", write["properties"])
	}
	diff := byName["git_diff"].Function.Parameters
	if _, ok := diff["required"]; ok {
		t.Fatal("git_diff should have no required args")
	}
	diffProps, _ := diff["properties"].(map[string]any)
	if _, ok := diffProps["staged"]; !ok {
		t.Fatalf("git_diff properties = %v", diff["properties"])
	}
	run := byName["run_command"].Function.Parameters
	req, _ = run["required"].([]string)
	if len(req) != 1 || req[0] != "command" {
		t.Fatalf("run_command required = %v", run["required"])
	}
	runProps, _ := run["properties"].(map[string]any)
	if _, ok := runProps["cwd"]; !ok {
		t.Fatalf("run_command properties = %v", run["properties"])
	}
	fetch := byName["web_fetch"].Function.Parameters
	req, _ = fetch["required"].([]string)
	if len(req) != 1 || req[0] != "url" {
		t.Fatalf("web_fetch required = %v", fetch["required"])
	}
	fetchProps, _ := fetch["properties"].(map[string]any)
	if _, ok := fetchProps["url"]; !ok {
		t.Fatalf("web_fetch properties = %v", fetch["properties"])
	}
}

func TestDefaultToolSpecsForceTools(t *testing.T) {
	names := []string{"board_post", "board_read", "force_wait", "task_claim", "task_complete", "branch_diff", "verify_report"}
	specs := DefaultToolSpecs(names)
	if len(specs) != len(names) {
		t.Fatalf("specs = %d, want %d", len(specs), len(names))
	}
	byName := map[string]ToolSpec{}
	for _, s := range specs {
		byName[s.Function.Name] = s
		if s.Function.Description == "" || strings.Contains(s.Function.Description, "workspace tool") {
			t.Fatalf("spec %s has no Force description: %q", s.Function.Name, s.Function.Description)
		}
	}
	required := map[string][]string{
		"board_post":    {"text"},
		"board_read":    nil,
		"force_wait":    {"mode"},
		"task_claim":    nil,
		"task_complete": {"task_id"},
		"branch_diff":   nil,
		"verify_report": {"verdict", "summary"},
	}
	for name, want := range required {
		params := byName[name].Function.Parameters
		got, _ := params["required"].([]string)
		if len(got) != len(want) {
			t.Fatalf("%s required = %v, want %v", name, params["required"], want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s required = %v, want %v", name, got, want)
			}
		}
		if params["additionalProperties"] != false {
			t.Fatalf("%s must disallow additional properties", name)
		}
	}
	waitProps, _ := byName["force_wait"].Function.Parameters["properties"].(map[string]any)
	mode, _ := waitProps["mode"].(map[string]any)
	if fmt.Sprint(mode["enum"]) != "[MENTIONS ANYTHING WORKING]" {
		t.Fatalf("force_wait mode enum = %v", mode["enum"])
	}
	completeProps, _ := byName["task_complete"].Function.Parameters["properties"].(map[string]any)
	status, _ := completeProps["status"].(map[string]any)
	if fmt.Sprint(status["enum"]) != "[done failed]" {
		t.Fatalf("task_complete status enum = %v", status["enum"])
	}
	postProps, _ := byName["board_post"].Function.Parameters["properties"].(map[string]any)
	channel, _ := postProps["channel"].(map[string]any)
	if fmt.Sprint(channel["enum"]) != "[ALL DEFAULT TOPIC]" {
		t.Fatalf("board_post channel enum = %v", channel["enum"])
	}
	reportProps, _ := byName["verify_report"].Function.Parameters["properties"].(map[string]any)
	verdict, _ := reportProps["verdict"].(map[string]any)
	if fmt.Sprint(verdict["enum"]) != "[pass fail]" {
		t.Fatalf("verify_report verdict enum = %v", verdict["enum"])
	}
	// The system prompt lists the Force tools with their summaries.
	static, _ := BuildSystemPrompt(PromptOptions{Mode: "force", ToolNames: names})
	for _, want := range []string{"board_post: post a message", "force_wait: wait until woken", "task_complete: mark a task", "branch_diff: read the review diff", "verify_report: record your pass/fail verdict"} {
		if !strings.Contains(static, want) {
			t.Fatalf("system prompt missing %q", want)
		}
	}
}

func TestVibePromptIncludesIdeaInterviewAndPlanMdFormat(t *testing.T) {
	_, dynamic := BuildSystemPrompt(PromptOptions{
		Mode: "plan", SessionKind: "vibe", AskLevel: "ask_a_lot", QuestionCap: 5,
		ToolNames: []string{"ask_user", "write_file", "list_files"},
	})
	for _, want := range []string{
		"New idea interview",
		"up to five short multiple-choice questions in total",
		"ask_user",
		"who it is for",
		"PLAN.md format",
		"- [ ] **<short slice title>**",
		"- Build:",
		"- Files:",
		"- Verify:",
		"one to two hours",
	} {
		if !strings.Contains(dynamic, want) {
			t.Errorf("vibe dynamic prompt missing %q:\n%s", want, dynamic)
		}
	}
}
