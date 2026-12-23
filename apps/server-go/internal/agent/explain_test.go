package agent

import (
	"strings"
	"testing"
)

func TestExplainPromptGuidanceVibeAndCode(t *testing.T) {
	static, dynamic := BuildSystemPrompt(PromptOptions{
		Mode:        "build",
		SessionKind: "vibe",
		Explain:     true,
	})
	combined := CombinedSystemPrompt(static, dynamic)
	for _, want := range []string{
		"Explanation mode (vibe.md VB-9)",
		"beginner",
		"short, plain words",
		"everyday analogy",
		"offer a deeper explanation",
		"never leave jargon unexplained",
		"commit, branch, dependency, port, build, sandbox, checkpoint, diff and shell",
		"Do not change files or run commands.",
	} {
		if !strings.Contains(combined, want) {
			t.Fatalf("vibe explain prompt missing %q:\n%s", want, combined)
		}
	}
	for _, unwanted := range []string{"--- summary ---", "--- plan ---", "New idea interview"} {
		if strings.Contains(combined, unwanted) {
			t.Fatalf("vibe explain prompt should not contain %q:\n%s", unwanted, combined)
		}
	}

	// Chat Mode also gets the explanation contract in its dynamic prompt.
	chatStatic, chatDynamic := BuildSystemPrompt(PromptOptions{Mode: "chat", SessionKind: "chat", Explain: true})
	chat := CombinedSystemPrompt(chatStatic, chatDynamic)
	if !strings.Contains(chat, "Explanation mode (vibe.md VB-9)") || !strings.Contains(chat, "everyday analogy") {
		t.Fatalf("chat explain prompt missing guidance:\n%s", chat)
	}

	// A normal Vibe turn keeps the summary contract and does not include explain mode.
	normalStatic, normalDynamic := BuildSystemPrompt(PromptOptions{Mode: "build", SessionKind: "vibe"})
	normal := CombinedSystemPrompt(normalStatic, normalDynamic)
	if strings.Contains(normal, "Explanation mode (vibe.md VB-9)") {
		t.Fatalf("normal Vibe prompt should not include explanation mode")
	}
	if !strings.Contains(normal, "--- summary ---") {
		t.Fatalf("normal Vibe prompt lost the summary contract")
	}
}
