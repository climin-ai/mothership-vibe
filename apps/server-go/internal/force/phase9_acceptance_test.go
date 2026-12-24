package force

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/policy"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

func hasCorrectionPrompt(msgs []agent.Message) bool {
	for _, m := range msgs {
		if m.Role == "user" && strings.Contains(m.Content, "Correction round") {
			return true
		}
	}
	return false
}

func TestPhase9AcceptanceForceTwoPrivatesFallbackCorrectionReviewAndLesson(t *testing.T) {
	if _, err := exec.LookPath("pnpm"); err != nil {
		t.Skip("pnpm not installed")
	}
	llm := newForceFakeLLM(t)
	var judgeCalls atomic.Int32
	lessonJSON := `{"useful":true,"root_cause":"The combined candidate lacked the fix file.","proven_fix":"Write fixed.txt in the owning private branch.","prevention_rule":"Verify the combined candidate after each correction.","evidence_refs":["c1:unit:1"]}`
	llm.mu.Lock()
	llm.judgeFn = func(msgs []agent.Message) []string {
		n := judgeCalls.Add(1)
		status := "not_met"
		if n > 1 {
			status = "met"
		}
		text := `{"summary":"combined candidate assessment","findings":[` +
			`{"criterion_id":"c1","status":"` + status + `","finding":"` + status + `","evidence_refs":["c1:unit:1"]}]}`
		return llm.textFrames(text, 12)
	}
	llm.workerFn = func(worker string, msgs []agent.Message) []string {
		if len(msgs) == 0 {
			return llm.textFrames("{}", 0)
		}
		if strings.Contains(msgs[0].Content, "read-only Memory") {
			return llm.textFrames(lessonJSON, 14)
		}
		last := msgs[len(msgs)-1]
		if worker == "private-1" && last.Role == "user" && strings.Contains(last.Content, "Correction round") {
			return llm.toolCallFrames("write_file", `{"path":"fixed.txt","content":"fixed\n"}`, 8)
		}
		if worker == "private-1" && last.Role == "tool" && hasCorrectionPrompt(msgs) {
			return llm.textFrames("correction wrote fixed.txt", 8)
		}
		return llm.defaultWorkerFrames(worker, msgs)
	}
	llm.mu.Unlock()

	env := newRuntimeTestEnv(t, llm.baseURL())
	writeRepoFile(t, env.repo, "package.json", `{"name":"phase9-force","scripts":{"test":"sh check.sh"}}`)
	writeRepoFile(t, env.repo, "check.sh", "if [ -f private-1.txt ] && [ -f private-2.txt ] && [ -f fixed.txt ]; then echo verified; exit 0; fi\necho missing; exit 1\n")
	runGit(t, env.repo, "add", "-A")
	runGit(t, env.repo, "commit", "-q", "-m", "phase 9 acceptance fixture")
	headBefore := runGit(t, env.repo, "rev-parse", "HEAD")

	// Two opted-in providers: an available provider for planning/verification/
	// judging/memory/fallback and an unavailable executor endpoint whose calls
	// visibly fall back.
	addForceTestProvider(t, env, "prov_a", llm.baseURL(), "a-model")
	addForceTestProvider(t, env, "prov_b", "http://127.0.0.1:1/v1", "b-model")
	ctx := context.Background()
	shellOn, sandboxOff := true, tools.SandboxModeOff
	if _, err := env.settings.Patch(ctx, services.SettingsPatch{ShellEnabled: &shellOn, SandboxMode: &sandboxOff}); err != nil {
		t.Fatalf("enable shell setting: %v", err)
	}
	registry := tools.NewRegistryWithOptions(tools.Options{ShellEnabled: true, SandboxMode: tools.SandboxModeOff})
	orch := agent.NewOrchestrator(agent.NewOpenAIClient(), registry)
	receiver := agent.NewMemoryLessonReceiver()
	reports := services.NewReportsService(env.q, services.NewSnapshotService(env.q))
	reports.ConfigureLessons(services.LessonRuntime{
		Orchestrator: orch, Secrets: env.rt.deps.Secrets, Receiver: receiver,
	})
	env.rt.deps.Registry = registry
	env.rt.deps.Orchestrator = orch
	env.rt.deps.Policy = policy.Config{ShellEnabled: true}
	env.rt.deps.Reports = reports

	roles := mr7Roles("prov_a", "a-model", "prov_b", "b-model", "prov_a", "a-model")
	roles.Fallback = &agent.ModelRoleAssignment{ProviderID: "prov_a", ModelID: "a-model"}
	roles.Memory = &agent.ModelRoleAssignment{ProviderID: "prov_a", ModelID: "a-model"}
	dto, err := env.rt.Start(ctx, LaunchInput{
		WorkspaceID: "ws_1", Goal: "Deliver verified combined candidate", WorkerCount: 2,
		ProviderID: "prov_b", ModelID: "b-model",
		ModelRoles: agent.NewModelRolesOption(roles),
		Brief:      verificationBriefForCheck(t, "regression", "unit"),
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitRun(t, env, dto.ID)
	final, err := env.rt.Get(ctx, dto.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if final.Status != "completed" || final.Verdict == nil || *final.Verdict != "pass" {
		t.Fatalf("final = %+v", final)
	}
	for _, name := range []string{"private-1", "private-2"} {
		if member := memberByName(t, final, name); member.Status != "done" {
			t.Fatalf("%s status = %q", name, member.Status)
		}
	}
	report, err := env.rt.LatestReport(ctx, dto.ID)
	if err != nil {
		t.Fatalf("LatestReport: %v", err)
	}
	if report.Status != services.ReportStatusPassed || report.Evaluation == nil ||
		report.Evaluation.Verdict != agent.EvaluationVerdictVerified || report.Evaluation.Attempt != 2 ||
		report.Evidence == nil || report.Evidence.Status != agent.VerificationStatusPassed ||
		report.Corrections.Used != 1 || report.Corrections.Remaining != 1 ||
		len(report.Corrections.Events) != 2 ||
		report.Corrections.Events[0].Status != agent.CorrectionStatusDispatched ||
		report.Corrections.Events[1].Status != agent.CorrectionStatusVerified ||
		judgeCalls.Load() != 2 || report.RunID == "" {
		t.Fatalf("force report = %+v judgeCalls=%d", report, judgeCalls.Load())
	}
	if len(report.Criteria) != 1 || report.Criteria[0].Status != agent.FindingStatusMet ||
		!strings.Contains(report.CandidateDiff, "private-1.txt") ||
		!strings.Contains(report.CandidateDiff, "private-2.txt") ||
		!strings.Contains(report.CandidateDiff, "fixed.txt") {
		t.Fatalf("force criteria/diff = %+v / %q", report.Criteria, report.CandidateDiff)
	}
	var sawFallback bool
	for _, call := range report.FallbackCalls {
		if call.Source != nil && call.Source.ProviderID == "prov_b" &&
			call.Destination.ProviderID == "prov_a" {
			sawFallback = true
		}
	}
	if !sawFallback {
		t.Fatalf("force fallback calls = %+v", report.FallbackCalls)
	}
	// Exact usage: report totals match the recorded rows and every row is once.
	dbCalls, err := env.q.ListModelCallsByForceRun(ctx, dto.ID)
	if err != nil {
		t.Fatalf("ListModelCallsByForceRun: %v", err)
	}
	if len(report.Usage.Calls) != len(dbCalls) || len(dbCalls) == 0 ||
		report.Usage.CostUSD != nil {
		t.Fatalf("usage calls = %+v db=%+v", report.Usage, dbCalls)
	}
	var sumIn, sumOut int
	rolesSeen := map[string]bool{}
	var failedPrimary, completedFallback bool
	for _, call := range report.Usage.Calls {
		sumIn += call.InputTokens
		sumOut += call.OutputTokens
		rolesSeen[call.Role] = true
		if call.CostUSD != nil {
			t.Fatalf("unexpected priced call: %+v", call)
		}
		if call.Status == agent.ModelCallStatusFailed && call.ProviderID == "prov_b" && call.FallbackOfCallID == "" {
			failedPrimary = true
		}
		if call.Status == agent.ModelCallStatusCompleted && call.ProviderID == "prov_a" && call.FallbackOfCallID != "" {
			completedFallback = true
		}
	}
	if sumIn != report.Usage.InputTokens || sumOut != report.Usage.OutputTokens ||
		sumIn == 0 || sumOut == 0 || !failedPrimary || !completedFallback {
		t.Fatalf("usage totals mismatch: report=%+v sum=%d/%d calls=%+v", report.Usage, sumIn, sumOut, report.Usage.Calls)
	}
	for _, role := range []string{agent.ModelRoleOrchestrator, agent.ModelRoleExecutor, agent.ModelRoleVerifier, agent.ModelRoleJudge} {
		if !rolesSeen[role] {
			t.Fatalf("usage missing role %s: %+v", role, report.Usage.Calls)
		}
	}
	// No implicit Apply: the main tree, HEAD and branch files stay untouched.
	if out := runGit(t, env.repo, "status", "--porcelain"); strings.TrimSpace(out) != "" {
		t.Fatalf("main tree changed without Apply: %q", out)
	}
	if head := runGit(t, env.repo, "rev-parse", "HEAD"); head != headBefore {
		t.Fatalf("HEAD moved without Apply: %s -> %s", headBefore, head)
	}
	for _, path := range []string{"private-1.txt", "private-2.txt", "fixed.txt"} {
		if _, err := os.Stat(filepath.Join(env.repo, path)); !os.IsNotExist(err) {
			t.Fatalf("branch file %s applied without Apply: %v", path, err)
		}
	}

	// Human review accepts the report without applying or changing the tree.
	accepted, err := reports.Review(ctx, report.ID, services.ReviewActionAccept, "Reviewed")
	if err != nil || accepted.Review.Status != services.ReviewStatusAccepted {
		t.Fatalf("review = %+v err=%v", accepted, err)
	}
	proposal, err := reports.ProposeLesson(ctx, report.ID)
	if err != nil {
		t.Fatalf("ProposeLesson: %v", err)
	}
	if proposal == nil || proposal.ReportID != report.ID ||
		proposal.RootCause != "The combined candidate lacked the fix file." ||
		len(proposal.EvidenceRefs) != 1 || proposal.EvidenceRefs[0] != "c1:unit:1" ||
		len(receiver.Proposals()) != 1 || receiver.Proposals()[0].ID != proposal.ID {
		t.Fatalf("lesson proposal = %+v receiver=%+v", proposal, receiver.Proposals())
	}
	if out := runGit(t, env.repo, "status", "--porcelain"); strings.TrimSpace(out) != "" {
		t.Fatalf("review/lesson changed main tree: %q", out)
	}
	for _, path := range []string{"private-1.txt", "private-2.txt", "fixed.txt", "MEMORY.md"} {
		if _, err := os.Stat(filepath.Join(env.repo, path)); !os.IsNotExist(err) {
			t.Fatalf("review/lesson wrote %s in main tree: %v", path, err)
		}
	}
	// The memory proposal call is recorded under the same Force run.
	summary, err := services.NewUsageService(env.q).Summary(ctx, "all")
	if err != nil {
		t.Fatalf("Summary: %v", err)
	}
	if summary.Totals.InputTokens != int64(report.Usage.InputTokens)+7 ||
		summary.Totals.OutputTokens != int64(report.Usage.OutputTokens)+7 ||
		summary.Totals.CostUSD != nil {
		t.Fatalf("usage totals = %+v report=%+v", summary.Totals, report.Usage)
	}
	var memoryRole bool
	for _, role := range summary.ByRole {
		if role.Key == agent.ModelRoleMemory && role.InputTokens == 7 && role.OutputTokens == 7 {
			memoryRole = true
		}
	}
	if !memoryRole {
		t.Fatalf("usage by_role missing memory call: %+v", summary.ByRole)
	}
}
