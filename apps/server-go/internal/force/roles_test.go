package force

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
)

func addForceTestProvider(t *testing.T, env *runtimeTestEnv, id, baseURL, defaultModel string) {
	t.Helper()
	ctx := context.Background()
	base, err := env.q.GetProvider(ctx, "prov_fake")
	if err != nil {
		t.Fatalf("GetProvider(prov_fake): %v", err)
	}
	if err := env.q.CreateProvider(ctx, &db.Provider{
		ID: id, Name: "Provider " + id, Slug: "slug-" + id, BaseURL: baseURL,
		APIKeyEncrypted: base.APIKeyEncrypted, DefaultModel: defaultModel,
	}); err != nil {
		t.Fatalf("CreateProvider(%s): %v", id, err)
	}
}

func mr7Roles(planProv, planModel, execProv, execModel, verifyProv, verifyModel string) *agent.ModelRoles {
	return &agent.ModelRoles{
		Orchestrator: &agent.ModelRoleAssignment{ProviderID: planProv, ModelID: planModel},
		Executor:     &agent.ModelRoleAssignment{ProviderID: execProv, ModelID: execModel},
		Verifier:     &agent.ModelRoleAssignment{ProviderID: verifyProv, ModelID: verifyModel},
		Judge:        &agent.ModelRoleAssignment{ProviderID: verifyProv, ModelID: verifyModel},
	}
}

func mr7Brief(goal string) *agent.Brief {
	return &agent.Brief{
		Version: 1,
		Goal:    goal,
		Context: agent.BriefContext{Files: []agent.BriefContextFile{{Path: "a.txt", Why: "fixture file"}}},
		Steps: []agent.BriefStep{
			{ID: "s1", Title: "Add retry helper", Detail: "Create the helper", Files: []string{"a.txt"}, DoneWhen: "tests pass"},
			{ID: "s2", Title: "Add retry tests", Detail: "Cover the helper", Files: []string{"a.txt"}, DoneWhen: "tests pass"},
		},
		Acceptance: []string{"Helper is tested"},
		Criteria: []agent.BriefCriterion{
			{ID: "c1", StepID: "s1", Kind: "unit", Required: true, Expected: "helper respects limits", Evidence: "unit test"},
		},
	}
}

func memberSession(t *testing.T, env *runtimeTestEnv, runID, name string) db.Session {
	t.Helper()
	row, err := env.q.GetForceRun(context.Background(), runID)
	if err != nil {
		t.Fatalf("GetForceRun: %v", err)
	}
	ctx := context.Background()
	items, _, err := env.q.ListSessions(ctx, db.ListParams{Limit: 50}, db.SessionFilter{WorkspaceID: row.WorkspaceID})
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	members, err := env.q.ListForceMembers(ctx, runID)
	if err != nil {
		t.Fatalf("ListForceMembers: %v", err)
	}
	var sessionID string
	for _, m := range members {
		if m.Name == name {
			sessionID = m.SessionID
			break
		}
	}
	if sessionID == "" {
		t.Fatalf("member %s not found", name)
	}
	for _, s := range items {
		if s.ID == sessionID {
			return s
		}
	}
	// Force sessions are filtered by workspace; GetSession is the direct path.
	session, err := env.q.GetSession(ctx, sessionID)
	if err != nil {
		t.Fatalf("GetSession(%s): %v", sessionID, err)
	}
	return *session
}

func TestRuntimeRolesAssignRanksBriefAndAccounting(t *testing.T) {
	llm := newForceFakeLLM(t)
	env := newRuntimeTestEnv(t, llm.baseURL())
	addForceTestProvider(t, env, "prov_plan", llm.baseURL(), "plan-model")
	addForceTestProvider(t, env, "prov_exec", llm.baseURL(), "exec-model")
	addForceTestProvider(t, env, "prov_verify", llm.baseURL(), "verify-model")
	ctx := context.Background()

	dto, err := env.rt.Start(ctx, LaunchInput{
		WorkspaceID: "ws_1", Goal: "Add retry logic", WorkerCount: 2,
		ProviderID: "prov_exec", ModelID: "exec-model",
		ModelRoles: agent.NewModelRolesOption(mr7Roles("prov_plan", "plan-model", "prov_exec", "exec-model", "prov_verify", "verify-model")),
		Brief:      mr7Brief("Deliver MR-7 rank mapping"),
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
		t.Fatalf("final = %+v (verdict %v)", final, final.Verdict)
	}
	if len(final.Tasks) != 2 {
		t.Fatalf("tasks = %d, want one 2-task board", len(final.Tasks))
	}

	want := map[string][2]string{
		"major":     {"prov_plan", "plan-model"},
		"captain":   {"prov_verify", "verify-model"},
		"private-1": {"prov_exec", "exec-model"},
		"private-2": {"prov_exec", "exec-model"},
	}
	for name, expected := range want {
		s := memberSession(t, env, dto.ID, name)
		if s.ProviderID == nil || *s.ProviderID != expected[0] || s.ModelID != expected[1] {
			t.Fatalf("%s session model = %v/%q, want %s/%s", name, s.ProviderID, s.ModelID, expected[0], expected[1])
		}
	}
	if major := memberSession(t, env, dto.ID, "major"); major.PermissionMode != "folder_jail" && major.PermissionMode != "" {
		// Major keeps its existing read-only runtime policy (session stores folder_jail).
		t.Fatalf("major session permission = %q", major.PermissionMode)
	}
	if captain := memberSession(t, env, dto.ID, "captain"); captain.PermissionMode != "read_only" {
		t.Fatalf("captain permission = %q, want read_only", captain.PermissionMode)
	}
	// DTO exposes rank assignments for ForcePanel.
	for _, m := range final.Members {
		expected := want[m.Name]
		if m.ModelRole != modelRoleForRank(m.Role) || m.ModelID != expected[1] ||
			m.ProviderID == nil || *m.ProviderID != expected[0] {
			t.Fatalf("member DTO %s = %+v", m.Name, m)
		}
	}

	// Each rank actually called its assigned model.
	models := llm.modelsUsed()
	seen := map[string]int{}
	for _, m := range models {
		seen[m]++
	}
	if seen["plan-model"] == 0 || seen["verify-model"] == 0 || seen["exec-model"] == 0 {
		t.Fatalf("models used = %v, want plan/exec/verify", seen)
	}
	if seen["fake-model"] != 0 {
		t.Fatalf("unexpected default model call: %v", seen)
	}

	// Brief was passed to the Major's planning turn.
	majorSession := memberSession(t, env, dto.ID, "major")
	msgs, _, err := env.q.ListMessages(ctx, majorSession.ID, db.ListParams{Limit: 200})
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	foundBrief := false
	for _, msg := range msgs {
		if msg.Role == "user" && (strings.Contains(msg.Content, "Deliver MR-7 rank mapping") || strings.Contains(msg.Content, "Add retry helper")) &&
			strings.Contains(msg.Content, "Planning Brief") {
			foundBrief = true
		}
	}
	if !foundBrief {
		t.Fatalf("Major planning prompt did not carry the Brief")
	}

	// Model calls are recorded once per underlying call under their logical role.
	planCalls, err := env.q.ListModelCalls(ctx, majorSession.ID)
	if err != nil || len(planCalls) == 0 {
		t.Fatalf("major model calls = %+v, err=%v", planCalls, err)
	}
	for _, call := range planCalls {
		if call.Role != agent.ModelRoleOrchestrator || call.ProviderID == nil || *call.ProviderID != "prov_plan" || call.ModelID != "plan-model" {
			t.Fatalf("major call = %+v", call)
		}
	}
	captainCalls, err := env.q.ListModelCalls(ctx, memberSession(t, env, dto.ID, "captain").ID)
	if err != nil || len(captainCalls) == 0 {
		t.Fatalf("captain model calls = %+v, err=%v", captainCalls, err)
	}
	for _, call := range captainCalls {
		if call.Role != agent.ModelRoleVerifier || call.ProviderID == nil || *call.ProviderID != "prov_verify" {
			t.Fatalf("captain call = %+v", call)
		}
	}

	// One board, one Captain verdict, and no automatic Apply.
	entries, err := env.board.Read(ctx, dto.ID, ReadFilter{Limit: MaxBoardReadLimit})
	if err != nil || len(entries) != 3 {
		t.Fatalf("board entries = %d, err=%v", len(entries), err)
	}
	if out := runGit(t, env.repo, "status", "--porcelain"); strings.TrimSpace(out) != "" {
		t.Fatalf("main tree changed without Apply: %q", out)
	}
	for _, name := range []string{"private-1.txt", "private-2.txt"} {
		if strings.Contains(runGit(t, env.repo, "ls-files", "--others", "--exclude-standard"), name) {
			t.Fatalf("%s appeared before Apply", name)
		}
	}
}

func TestRuntimeRolesContinuePreservesAssignmentsAndBrief(t *testing.T) {
	llm := newForceFakeLLM(t)
	llm.setFailFrom(1, http.StatusTooManyRequests) // planning succeeds, then provider limit
	env := newRuntimeTestEnv(t, llm.baseURL())
	addForceTestProvider(t, env, "prov_plan", llm.baseURL(), "plan-model")
	addForceTestProvider(t, env, "prov_exec", llm.baseURL(), "exec-model")
	addForceTestProvider(t, env, "prov_verify", llm.baseURL(), "verify-model")
	ctx := context.Background()

	dto, err := env.rt.Start(ctx, LaunchInput{
		WorkspaceID: "ws_1", Goal: "Add retry logic", WorkerCount: 2,
		ProviderID: "prov_exec", ModelID: "exec-model",
		ModelRoles: agent.NewModelRolesOption(mr7Roles("prov_plan", "plan-model", "prov_exec", "exec-model", "prov_verify", "verify-model")),
		Brief:      mr7Brief("Preserve this Brief across continue"),
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitRun(t, env, dto.ID)
	stopped, _ := env.rt.Get(ctx, dto.ID)
	if stopped.Status != "stopped" || stopped.ErrorCode == nil || *stopped.ErrorCode != StopProviderLimit {
		t.Fatalf("stopped run = %+v (%v)", stopped, stopped.ErrorCode)
	}
	before := map[string]db.Session{}
	for _, name := range []string{"major", "captain", "private-1", "private-2"} {
		before[name] = memberSession(t, env, dto.ID, name)
	}
	if before["private-1"].WorktreePath == nil || before["private-2"].WorktreePath == nil ||
		*before["private-1"].WorktreePath == *before["private-2"].WorktreePath {
		t.Fatalf("privates do not have separate worktrees: %v / %v", before["private-1"].WorktreePath, before["private-2"].WorktreePath)
	}

	llm.setFailFrom(0, 0)
	if _, err := env.rt.Continue(ctx, dto.ID); err != nil {
		t.Fatalf("Continue: %v", err)
	}
	waitRun(t, env, dto.ID)
	final, err := env.rt.Get(ctx, dto.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if final.Status != "completed" || final.Verdict == nil || *final.Verdict != "pass" {
		t.Fatalf("final = %+v", final)
	}
	for name, prev := range before {
		now := memberSession(t, env, dto.ID, name)
		if (now.ProviderID == nil) != (prev.ProviderID == nil) ||
			(now.ProviderID != nil && *now.ProviderID != *prev.ProviderID) ||
			now.ModelID != prev.ModelID {
			t.Fatalf("%s assignment changed across continue: %v/%s -> %v/%s", name, prev.ProviderID, prev.ModelID, now.ProviderID, now.ModelID)
		}
		if derefOr(now.BranchName, "") != derefOr(prev.BranchName, "") ||
			derefOr(now.WorktreePath, "") != derefOr(prev.WorktreePath, "") {
			t.Fatalf("%s worktree/branch changed across continue", name)
		}
		if now.PermissionMode != prev.PermissionMode {
			t.Fatalf("%s permission changed across continue: %q -> %q", name, prev.PermissionMode, now.PermissionMode)
		}
	}
	if !strings.Contains(strings.Join(llm.modelsUsed(), ","), "verify-model") {
		t.Fatalf("captain did not use verifier model after continue: %v", llm.modelsUsed())
	}
	majorSession := memberSession(t, env, dto.ID, "major")
	msgs, _, _ := env.q.ListMessages(ctx, majorSession.ID, db.ListParams{Limit: 200})
	foundResumeBrief := false
	for _, msg := range msgs {
		if msg.Role == "user" && strings.Contains(msg.Content, "This run was interrupted") &&
			strings.Contains(msg.Content, "Preserve this Brief across continue") {
			foundResumeBrief = true
		}
	}
	if !foundResumeBrief {
		t.Fatalf("resume prompt lost the persisted Brief")
	}
	// Continue kept the same single run/board and never auto-applied.
	runs, _, err := env.q.ListForceRuns(ctx, db.ListParams{Limit: 50}, db.ForceRunFilter{WorkspaceID: "ws_1"})
	if err != nil || len(runs) != 1 {
		t.Fatalf("force runs = %d, err=%v (want one board/run)", len(runs), err)
	}
	if out := runGit(t, env.repo, "status", "--porcelain"); strings.TrimSpace(out) != "" {
		t.Fatalf("main tree changed without Apply: %q", out)
	}
}

func TestForceLaunchRolesAndBriefValidation(t *testing.T) {
	llm := newForceFakeLLM(t)
	env := newRuntimeTestEnv(t, llm.baseURL())
	ctx := context.Background()
	addForceTestProvider(t, env, "prov_plan", llm.baseURL(), "plan-model")
	addForceTestProvider(t, env, "prov_exec", llm.baseURL(), "exec-model")
	addForceTestProvider(t, env, "prov_verify", llm.baseURL(), "verify-model")

	validRoles := mr7Roles("prov_plan", "plan-model", "prov_exec", "exec-model", "prov_verify", "verify-model")
	if _, err := env.q.GetProvider(ctx, "prov_plan"); err != nil {
		t.Fatalf("provider setup: %v", err)
	}
	cases := []struct {
		name string
		in   LaunchInput
		kind error
	}{
		{
			"verifier without judge or orchestrator",
			LaunchInput{WorkspaceID: "ws_1", Goal: "g",
				ModelRoles: agent.NewModelRolesOption(&agent.ModelRoles{
					Verifier: &agent.ModelRoleAssignment{ProviderID: "prov_verify", ModelID: "verify-model"},
				})},
			services.ErrUnprocessable,
		},
		{
			"executor mismatch",
			LaunchInput{WorkspaceID: "ws_1", Goal: "g", ProviderID: "prov_fake", ModelID: "fake-model",
				ModelRoles: agent.NewModelRolesOption(validRoles)},
			services.ErrUnprocessable,
		},
		{
			"unknown role provider",
			LaunchInput{WorkspaceID: "ws_1", Goal: "g",
				ModelRoles: agent.NewModelRolesOption(&agent.ModelRoles{
					Orchestrator: &agent.ModelRoleAssignment{ProviderID: "prov_missing", ModelID: "m"},
				})},
			services.ErrUnprocessable,
		},
		{
			"brief with open questions",
			LaunchInput{WorkspaceID: "ws_1", Goal: "g", Brief: func() *agent.Brief {
				b := mr7Brief("Questions brief")
				b.Questions = []string{"Which file?"}
				return b
			}()},
			services.ErrUnprocessable,
		},
		{
			"brief with empty goal",
			LaunchInput{WorkspaceID: "ws_1", Goal: "g", Brief: &agent.Brief{Version: 1, Goal: "  "}},
			services.ErrUnprocessable,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := env.rt.Start(ctx, tc.in)
			if err == nil {
				t.Fatal("expected error")
			}
			if kind := serviceKind(t, err); kind != tc.kind {
				t.Fatalf("kind = %v, want %v (%v)", kind, tc.kind, err)
			}
		})
	}

	// Roles-off parity: all ranks use the base model and no role marker exists.
	dto, err := env.rt.Start(ctx, LaunchInput{WorkspaceID: "ws_1", Goal: "Add retry logic", WorkerCount: 2})
	if err != nil {
		t.Fatalf("Start roles-off: %v", err)
	}
	waitRun(t, env, dto.ID)
	for _, name := range []string{"major", "captain", "private-1", "private-2"} {
		s := memberSession(t, env, dto.ID, name)
		if s.ProviderID == nil || *s.ProviderID != "prov_fake" || s.ModelID != "fake-model" {
			t.Fatalf("%s roles-off assignment = %v/%s", name, s.ProviderID, s.ModelID)
		}
	}
}

func TestForceRolesUseExplicitFallbackAndRecordFailedCall(t *testing.T) {
	llm := newForceFakeLLM(t)
	env := newRuntimeTestEnv(t, llm.baseURL())
	addForceTestProvider(t, env, "prov_plan", llm.baseURL(), "plan-model")
	addForceTestProvider(t, env, "prov_down", "http://127.0.0.1:1/v1", "down-model")
	addForceTestProvider(t, env, "prov_exec", llm.baseURL(), "exec-model")
	addForceTestProvider(t, env, "prov_verify", llm.baseURL(), "verify-model")
	ctx := context.Background()
	roles := mr7Roles("prov_plan", "plan-model", "prov_down", "down-model", "prov_verify", "verify-model")
	roles.Fallback = &agent.ModelRoleAssignment{ProviderID: "prov_exec", ModelID: "exec-model"}
	dto, err := env.rt.Start(ctx, LaunchInput{
		WorkspaceID: "ws_1", Goal: "Add retry logic", WorkerCount: 1,
		ProviderID: "prov_down", ModelID: "down-model",
		ModelRoles: agent.NewModelRolesOption(roles),
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitRun(t, env, dto.ID)
	final, err := env.rt.Get(ctx, dto.ID)
	if err != nil || final.Status != "completed" || final.Verdict == nil || *final.Verdict != "pass" {
		t.Fatalf("final = %+v, err=%v", final, err)
	}
	privateSession := memberSession(t, env, dto.ID, "private-1")
	if privateSession.ProviderID == nil || *privateSession.ProviderID != "prov_down" || privateSession.ModelID != "down-model" {
		t.Fatalf("private assignment = %v/%s", privateSession.ProviderID, privateSession.ModelID)
	}
	calls, err := env.q.ListModelCalls(ctx, privateSession.ID)
	if err != nil || len(calls) < 2 {
		t.Fatalf("private calls = %+v, err=%v", calls, err)
	}
	var failedPrimary, fallback []db.ModelCallRecord
	for _, call := range calls {
		if call.FallbackOfCallID != nil {
			fallback = append(fallback, call)
		} else if call.Status == "failed" {
			failedPrimary = append(failedPrimary, call)
		}
	}
	if len(failedPrimary) == 0 || len(fallback) == 0 {
		t.Fatalf("missing fallback call pair: %+v", calls)
	}
	if failedPrimary[0].ProviderID == nil || *failedPrimary[0].ProviderID != "prov_down" || failedPrimary[0].ModelID != "down-model" {
		t.Fatalf("failed primary = %+v", failedPrimary[0])
	}
	if fallback[0].ProviderID == nil || *fallback[0].ProviderID != "prov_exec" || fallback[0].ModelID != "exec-model" ||
		fallback[0].Role != agent.ModelRoleExecutor {
		t.Fatalf("fallback call = %+v", fallback[0])
	}
}
