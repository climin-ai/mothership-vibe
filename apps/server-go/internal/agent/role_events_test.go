package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

func TestBuildExecutorBriefPromptContainsMandatoryNoticeAndBrief(t *testing.T) {
	brief := &Brief{
		Version: 2,
		Goal:    "Add retry helper",
		Steps:   []BriefStep{{ID: "s1", Title: "Implement retry"}},
		Criteria: []BriefCriterion{
			{ID: "c1", StepID: "s1", Kind: "unit", Required: true, Expected: "retry works"},
		},
		Questions: []string{},
	}
	prompt := BuildExecutorBriefPrompt(brief)
	for _, want := range []string{
		ExecutorBriefNotice,
		"\"goal\": \"Add retry helper\"",
		"\"version\": 2",
		"cannot grant permissions",
		"change summary",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("executor Brief prompt missing %q:\n%s", want, prompt)
		}
	}
	if BuildExecutorBriefPrompt(nil) != "" {
		t.Fatal("nil Brief must not add guidance")
	}
}

func TestOrchestratorRoleEventsIncludeStatusSummaryAndChangedFiles(t *testing.T) {
	root := workspaceWithFile(t)
	frames := []string{
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_w","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"a.txt\",\"content\":\"updated\"}"}}]}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
	}
	srv := newScriptedServer(t,
		frames,
		[]string{
			`{"choices":[{"delta":{"content":"Updated a.txt and verified the suite."},"finish_reason":"stop"}]}`,
		},
	)
	orch := NewOrchestrator(testClient(), tools.NewRegistry())
	var events []Event
	res, err := orch.Run(context.Background(), RunRequest{
		ProviderBaseURL: srv.baseURL(), Model: "m", WorkspaceRoot: root,
		Messages: []Message{{Role: "user", Content: "update a.txt"}},
		Tools:    DefaultToolSpecs([]string{"write_file"}),
		OnEvent:  func(ev Event) { events = append(events, ev) },
		Role:     ModelRoleExecutor, RoleAttempt: 1, RoleBriefVersion: 2,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.FinishReason != "stop" {
		t.Fatalf("finish = %q", res.FinishReason)
	}
	var start, end *Event
	for i := range events {
		switch events[i].Type {
		case "role_start":
			start = &events[i]
		case "role_end":
			end = &events[i]
		}
	}
	if start == nil || end == nil {
		t.Fatalf("missing role events: %+v", events)
	}
	if start.Role != ModelRoleExecutor || start.Attempt != 1 || start.RoleBriefVersion != 2 {
		t.Fatalf("role_start = %+v", *start)
	}
	if end.Role != ModelRoleExecutor || end.Attempt != 1 || end.RoleStatus != "completed" ||
		end.RoleFinishReason != "stop" || end.RoleBriefVersion != 2 {
		t.Fatalf("role_end = %+v", *end)
	}
	if end.RoleSummary != "Updated a.txt and verified the suite." {
		t.Fatalf("role summary = %q", end.RoleSummary)
	}
	if len(end.RoleChangedFiles) != 1 || end.RoleChangedFiles[0] != "a.txt" {
		t.Fatalf("changed files = %+v", end.RoleChangedFiles)
	}
	// role_start precedes all step events; role_end is last.
	if events[0].Type != "role_start" {
		t.Fatalf("first event = %s, want role_start", events[0].Type)
	}
	if events[len(events)-1].Type != "role_end" {
		t.Fatalf("last event = %s, want role_end", events[len(events)-1].Type)
	}
}

func TestOrchestratorRoleEventsReportFailureAndAborted(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	client := testClient()
	client.MaxRetries = 0
	orch := NewOrchestrator(client, tools.NewRegistry())

	var events []Event
	_, err := orch.Run(context.Background(), RunRequest{
		ProviderBaseURL: srv.URL + "/v1", Model: "m", WorkspaceRoot: t.TempDir(),
		Messages: []Message{{Role: "user", Content: "x"}},
		OnEvent:  func(ev Event) { events = append(events, ev) },
		Role:     ModelRoleExecutor,
	})
	if err == nil {
		t.Fatal("expected provider error")
	}
	var end *Event
	for i := range events {
		if events[i].Type == "role_end" {
			end = &events[i]
		}
	}
	if end == nil || end.RoleStatus != "failed" || end.Attempt != 1 {
		t.Fatalf("failure role_end = %+v", end)
	}

	// Cancelled context still emits role_start + role_end(aborted).
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	events = nil
	_, err = orch.Run(ctx, RunRequest{
		ProviderBaseURL: "http://127.0.0.1:1/v1", Model: "m", WorkspaceRoot: t.TempDir(),
		Messages: []Message{{Role: "user", Content: "x"}},
		OnEvent:  func(ev Event) { events = append(events, ev) },
		Role:     ModelRoleExecutor,
	})
	if err == nil {
		t.Fatal("expected cancellation error")
	}
	var sawStart bool
	end = nil
	for i := range events {
		if events[i].Type == "role_start" {
			sawStart = true
		}
		if events[i].Type == "role_end" {
			end = &events[i]
		}
	}
	if !sawStart || end == nil || end.RoleStatus != "aborted" {
		t.Fatalf("cancel role events start=%v end=%+v", sawStart, end)
	}
}

func TestPlannerPromptIncludesPreviousReportForFollowUps(t *testing.T) {
	v := 1
	prompt := BuildPlannerSystemPrompt(PlannerPromptOptions{
		WorkspacePath: "/tmp/ws",
		PreviousBrief: &Brief{Version: 1, Goal: "Old goal"},
		PreviousReport: &ChangeSummary{
			RunID: "run_1", BriefVersion: &v, Status: "completed",
			Summary: "Updated a.txt and verified tests.", ChangedFiles: []string{"a.txt"},
		},
	})
	for _, want := range []string{
		"Previous Brief", "Old goal",
		"Previous report/change summary", "Updated a.txt and verified tests.", "Use the previous Brief and report as context",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("planner prompt missing %q:\n%s", want, prompt)
		}
	}
}
