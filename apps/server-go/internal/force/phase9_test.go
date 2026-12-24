package force

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/policy"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

func TestForcePhase9VerifiesJudgesAndBuildsPassingReport(t *testing.T) {
	if _, err := exec.LookPath("pnpm"); err != nil {
		t.Skip("pnpm not installed")
	}
	llm := newForceFakeLLM(t)
	llm.mu.Lock()
	llm.judgeFn = func(msgs []agent.Message) []string {
		return llm.textFrames(`{"summary":"Both criteria verified.","findings":[`+
			`{"criterion_id":"c-one","status":"met","finding":"one works","evidence_refs":["c-one:unit:1"]},`+
			`{"criterion_id":"c-two","status":"met","finding":"two works","evidence_refs":["c-two:unit:2"]}]}`, 15)
	}
	llm.mu.Unlock()
	env := newRuntimeTestEnv(t, llm.baseURL())
	commitVerificationFixture(t, env.repo)
	addForceTestProvider(t, env, "prov_plan", llm.baseURL(), "plan-model")
	addForceTestProvider(t, env, "prov_exec", llm.baseURL(), "exec-model")
	addForceTestProvider(t, env, "prov_verify", llm.baseURL(), "verify-model")
	ctx := context.Background()
	shellOn, sandboxOff := true, tools.SandboxModeOff
	if _, err := env.settings.Patch(ctx, services.SettingsPatch{ShellEnabled: &shellOn, SandboxMode: &sandboxOff}); err != nil {
		t.Fatalf("enable shell setting: %v", err)
	}
	registry := tools.NewRegistryWithOptions(tools.Options{ShellEnabled: true, SandboxMode: tools.SandboxModeOff})
	reports := services.NewReportsService(env.q, services.NewSnapshotService(env.q))
	env.rt.deps.Registry = registry
	env.rt.deps.Orchestrator = agent.NewOrchestrator(agent.NewOpenAIClient(), registry)
	env.rt.deps.Policy = policy.Config{ShellEnabled: true}
	env.rt.deps.Reports = reports

	roles := mr7Roles("prov_plan", "plan-model", "prov_exec", "exec-model", "prov_verify", "verify-model")
	dto, err := env.rt.Start(ctx, LaunchInput{
		WorkspaceID: "ws_1", Goal: "Deliver verified report", WorkerCount: 1,
		ProviderID: "prov_exec", ModelID: "exec-model",
		ModelRoles: agent.NewModelRolesOption(roles),
		Brief:      forceReportBrief(t),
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
	report, err := env.rt.LatestReport(ctx, dto.ID)
	if err != nil {
		t.Fatalf("LatestReport: %v", err)
	}
	if report.Status != services.ReportStatusPassed || report.Evidence == nil || report.Evaluation == nil ||
		report.Evidence.Status != agent.VerificationStatusPassed ||
		report.Evaluation.Verdict != agent.EvaluationVerdictVerified ||
		len(report.Criteria) != 2 || len(report.MissingChecks) != 0 ||
		report.Criteria[0].Status != agent.FindingStatusMet || report.Criteria[1].Status != agent.FindingStatusMet ||
		report.CaptainVerdict != "pass" {
		t.Fatalf("report = %+v", report)
	}
	if report.Corrections.Used != 0 || report.Corrections.Remaining != 2 || report.Corrections.Limit != 2 {
		t.Fatalf("corrections = %+v", report.Corrections)
	}
	if !strings.Contains(report.CandidateDiff, "private-1.txt") {
		t.Fatalf("candidate diff missing private branch changes: %q", report.CandidateDiff)
	}
	// No implicit Apply.
	if out := runGit(t, env.repo, "status", "--porcelain"); strings.TrimSpace(out) != "" {
		t.Fatalf("main tree changed without Apply: %q", out)
	}
}

func TestForceFallbackConfigCarriesResolvedContextMetadata(t *testing.T) {
	llm := newForceFakeLLM(t)
	env := newRuntimeTestEnv(t, llm.baseURL())
	ctx := context.Background()
	base, err := env.q.GetProvider(ctx, "prov_fake")
	if err != nil {
		t.Fatalf("GetProvider: %v", err)
	}
	var modelsSeen string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		modelsSeen = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"small-model","context_length":200000},{"id":"big-model","context_length":1000000,"supports_vision":true}]}`))
	}))
	defer srv.Close()
	if err := env.q.CreateProvider(ctx, &db.Provider{
		ID: "prov_meta", Name: "Meta Provider", Slug: "meta-provider", BaseURL: srv.URL + "/v1",
		APIKeyEncrypted: base.APIKeyEncrypted, DefaultModel: "small-model",
	}); err != nil {
		t.Fatalf("CreateProvider: %v", err)
	}
	env.rt.deps.Providers = services.NewProviderService(env.q, env.rt.deps.Secrets, srv.Client())
	small, err := env.rt.resolveRankModel(ctx, &agent.ModelRoleAssignment{ProviderID: "prov_meta", ModelID: "small-model"}, agent.ModelRoleExecutor)
	if err != nil {
		t.Fatalf("resolve source model: %v", err)
	}
	fallback := env.rt.resolveOptionalFallbackModel(ctx, &agent.ModelRoleAssignment{ProviderID: "prov_meta", ModelID: "big-model"})
	if fallback == nil {
		t.Fatal("fallback model not resolved")
	}
	if small.contextLength != 200000 || fallback.contextLength != 1000000 || !fallback.supportsVision {
		t.Fatalf("metadata small=%+v fallback=%+v", small, *fallback)
	}
	rr := &runtimeRun{r: env.rt, plan: &runPlan{fallbackModel: fallback}}
	cfg := rr.fallbackConfigFor(small)
	if cfg == nil || cfg.SourceContextLength != 200000 || cfg.Destination.ContextLength != 1000000 || !cfg.Destination.SupportsVision {
		t.Fatalf("fallback config = %+v", cfg)
	}
	if !strings.HasSuffix(modelsSeen, "/models") {
		t.Fatalf("model catalog path = %q", modelsSeen)
	}
}

func TestForcePhase9CorrectionDispatchesToPrivateAndPasses(t *testing.T) {
	if _, err := exec.LookPath("pnpm"); err != nil {
		t.Skip("pnpm not installed")
	}
	llm := newForceFakeLLM(t)
	var judgeCalls atomic.Int32
	llm.mu.Lock()
	llm.judgeFn = func(msgs []agent.Message) []string {
		n := judgeCalls.Add(1)
		status := "not_met"
		if n > 1 {
			status = "met"
		}
		text := `{"summary":"assessment","findings":[` +
			`{"criterion_id":"c1","status":"` + status + `","finding":"` + status + `","evidence_refs":["c1:unit:1"]}]}`
		return llm.textFrames(text, 12)
	}
	llm.workerFn = func(_ string, msgs []agent.Message) []string {
		last := msgs[len(msgs)-1]
		if last.Role == "user" && strings.Contains(last.Content, "Correction round") {
			return llm.toolCallFrames("write_file", `{"path":"fixed.txt","content":"fixed\n"}`, 8)
		}
		if last.Role == "tool" {
			return llm.textFrames("correction wrote fixed.txt", 8)
		}
		return llm.textFrames("initial work", 8)
	}
	llm.mu.Unlock()
	env := newRuntimeTestEnv(t, llm.baseURL())
	writeRepoFile(t, env.repo, "package.json", `{"name":"correction-fixture","scripts":{"test":"sh check.sh"}}`)
	writeRepoFile(t, env.repo, "check.sh", "if [ -f fixed.txt ]; then echo fixed; exit 0; fi\necho missing; exit 1\n")
	runGit(t, env.repo, "add", "-A")
	runGit(t, env.repo, "commit", "-q", "-m", "correction fixture")
	addForceTestProvider(t, env, "prov_plan", llm.baseURL(), "plan-model")
	addForceTestProvider(t, env, "prov_exec", llm.baseURL(), "exec-model")
	addForceTestProvider(t, env, "prov_verify", llm.baseURL(), "verify-model")
	ctx := context.Background()
	shellOn, sandboxOff := true, tools.SandboxModeOff
	if _, err := env.settings.Patch(ctx, services.SettingsPatch{ShellEnabled: &shellOn, SandboxMode: &sandboxOff}); err != nil {
		t.Fatalf("enable shell setting: %v", err)
	}
	registry := tools.NewRegistryWithOptions(tools.Options{ShellEnabled: true, SandboxMode: tools.SandboxModeOff})
	reports := services.NewReportsService(env.q, services.NewSnapshotService(env.q))
	env.rt.deps.Registry = registry
	env.rt.deps.Orchestrator = agent.NewOrchestrator(agent.NewOpenAIClient(), registry)
	env.rt.deps.Policy = policy.Config{ShellEnabled: true}
	env.rt.deps.Reports = reports
	roles := mr7Roles("prov_plan", "plan-model", "prov_exec", "exec-model", "prov_verify", "verify-model")
	dto, err := env.rt.Start(ctx, LaunchInput{
		WorkspaceID: "ws_1", Goal: "Deliver corrected report", WorkerCount: 1,
		ProviderID: "prov_exec", ModelID: "exec-model",
		ModelRoles: agent.NewModelRolesOption(roles),
		Brief:      verificationBriefForCheck(t, "regression", "unit"),
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitRun(t, env, dto.ID)
	report, err := env.rt.LatestReport(ctx, dto.ID)
	if err != nil {
		t.Fatalf("LatestReport: %v", err)
	}
	if report.Status != services.ReportStatusPassed || report.Evaluation == nil ||
		report.Evaluation.Verdict != agent.EvaluationVerdictVerified ||
		report.Corrections.Used != 1 || report.Corrections.Remaining != 1 ||
		len(report.Corrections.Events) != 2 ||
		report.Corrections.Events[0].Status != agent.CorrectionStatusDispatched ||
		report.Corrections.Events[1].Status != agent.CorrectionStatusVerified {
		t.Fatalf("report = %+v", report)
	}
	if judgeCalls.Load() != 2 {
		t.Fatalf("judge calls = %d, want 2", judgeCalls.Load())
	}
	if out := runGit(t, env.repo, "status", "--porcelain"); strings.TrimSpace(out) != "" {
		t.Fatalf("main tree changed without Apply: %q", out)
	}
}
