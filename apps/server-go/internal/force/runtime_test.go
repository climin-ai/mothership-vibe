package force

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/policy"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/secrets"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

// ------------------------------------------------------------------ fake LLM

var workerNamePattern = regexp.MustCompile(`You are (private-\d+), a private in a Force run`)

// forceFakeLLM is a stateful OpenAI-compatible fake: the major answers
// planning/summary prompts, each private advances its task lifecycle based on
// the tool results already in its conversation (robust to concurrency), and
// the captain runs branch_diff → verify_report → final text.
type forceFakeLLM struct {
	mu               sync.Mutex
	planText         string
	summary          string
	coordinatorUsage int
	workerUsage      int
	captainUsage     int
	// blockAfter: when >= 0, requests with index >= blockAfter hang until the
	// client cancels (Stop / wall-clock tests). 0 blocks every call.
	blockAfter int
	// failFrom/failStatus: when failStatus > 0, requests with index >= failFrom
	// answer that HTTP status with a quota-shaped error body instead of
	// streaming (provider-limit tests).
	failFrom   int
	failStatus int
	// workerFn overrides the private response frames (doom-loop / turn-cap tests).
	workerFn func(worker string, msgs []agent.Message) []string
	// captainFn overrides the captain response frames.
	captainFn func(msgs []agent.Message) []string
	// judgeFn overrides the independent Judge response frames.
	judgeFn func(msgs []agent.Message) []string
	// modelsSeen records the request model for every call (MR-7 rank routing).
	modelsSeen []string

	entered     chan struct{}
	enteredOnce sync.Once
	callSeq     int
	idSeq       atomic.Uint64
	srv         *httptest.Server
}

func newForceFakeLLM(t *testing.T) *forceFakeLLM {
	t.Helper()
	f := &forceFakeLLM{
		planText:         `[{"title":"Add retry helper","description":"Create retry.go in the worktree"},{"title":"Add retry tests","description":"Cover the retry helper with tests"}]`,
		summary:          "Summary: both tasks completed. Review worker branches before applying.",
		coordinatorUsage: 20,
		workerUsage:      30,
		captainUsage:     20,
		blockAfter:       -1,
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *forceFakeLLM) baseURL() string { return f.srv.URL + "/v1" }

func (f *forceFakeLLM) setBlockAfter(n int) {
	f.mu.Lock()
	f.blockAfter = n
	f.mu.Unlock()
}

func (f *forceFakeLLM) setFailFrom(from, status int) {
	f.mu.Lock()
	f.failFrom = from
	f.failStatus = status
	f.mu.Unlock()
}

func (f *forceFakeLLM) serve(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Messages []agent.Message `json:"messages"`
		Model    string          `json:"model"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	f.mu.Lock()
	idx := f.callSeq
	f.callSeq++
	blockAfter := f.blockAfter
	failFrom, failStatus := f.failFrom, f.failStatus
	f.modelsSeen = append(f.modelsSeen, req.Model)
	f.mu.Unlock()
	if failStatus > 0 && idx >= failFrom {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(failStatus)
		fmt.Fprint(w, `{"error":{"message":"usage limit reached: your plan includes 2,000,000 tokens per 5-hour window"}}`)
		return
	}
	if blockAfter >= 0 && idx >= blockAfter {
		f.enteredOnce.Do(func() {
			if f.entered != nil {
				close(f.entered)
			}
		})
		select {
		case <-r.Context().Done():
			return
		case <-time.After(10 * time.Second):
			return
		}
	}
	frames := f.respond(req.Messages)
	w.Header().Set("Content-Type", "text/event-stream")
	fl, _ := w.(http.Flusher)
	for _, frame := range frames {
		fmt.Fprintf(w, "data: %s\n\n", frame)
		if fl != nil {
			fl.Flush()
		}
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
}

func (f *forceFakeLLM) respond(msgs []agent.Message) []string {
	system := ""
	if len(msgs) > 0 && msgs[0].Role == "system" {
		system = msgs[0].Content
	}
	if strings.Contains(system, "You are the major of a Force run") {
		text := f.summary
		if strings.Contains(lastUserContent(msgs), "Reply with ONLY a JSON array") {
			text = f.planText
		}
		return f.textFrames(text, f.coordinatorUsage)
	}
	if strings.Contains(system, "You are captain, the verifier in a Force run") {
		if f.captainFn != nil {
			return f.captainFn(msgs)
		}
		return f.defaultCaptainFrames(msgs)
	}
	if strings.Contains(system, "independent, read-only Judge") {
		if f.judgeFn != nil {
			return f.judgeFn(msgs)
		}
		return f.textFrames("{}", 10)
	}
	worker := "private-1"
	if m := workerNamePattern.FindStringSubmatch(system); len(m) == 2 {
		worker = m[1]
	}
	if f.workerFn != nil {
		return f.workerFn(worker, msgs)
	}
	return f.defaultWorkerFrames(worker, msgs)
}

// defaultCaptainFrames drives the captain through branch_diff → verify_report → report.
func (f *forceFakeLLM) defaultCaptainFrames(msgs []agent.Message) []string {
	last := msgs[len(msgs)-1]
	if last.Role == "user" {
		return f.toolCallFrames("branch_diff", `{}`, f.captainUsage)
	}
	if last.Role != "tool" {
		return f.textFrames("VERDICT: PASS — all private branches verified.", f.captainUsage)
	}
	switch lastToolName(msgs, last.ToolCallID) {
	case "branch_diff":
		return f.toolCallFrames("verify_report", `{"verdict":"pass","summary":"Both private branches verified."}`, f.captainUsage)
	case "verify_report":
		return f.textFrames("VERDICT: PASS — all private branches verified.", f.captainUsage)
	default:
		return f.textFrames("VERDICT: PASS — all private branches verified.", f.captainUsage)
	}
}

func lastUserContent(msgs []agent.Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "user" {
			return msgs[i].Content
		}
	}
	return ""
}

func lastToolName(msgs []agent.Message, callID string) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		for _, tc := range msgs[i].ToolCalls {
			if tc.ID == callID {
				return tc.Function.Name
			}
		}
	}
	return ""
}

func claimedTaskID(msgs []agent.Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "tool" && strings.HasPrefix(msgs[i].Content, "claimed task ") {
			rest := strings.TrimPrefix(msgs[i].Content, "claimed task ")
			if idx := strings.Index(rest, ":"); idx > 0 {
				return rest[:idx]
			}
			return rest
		}
	}
	return ""
}

// defaultWorkerFrames drives one worker through claim → write → post → complete → summary.
func (f *forceFakeLLM) defaultWorkerFrames(worker string, msgs []agent.Message) []string {
	last := msgs[len(msgs)-1]
	if last.Role == "user" {
		return f.toolCallFrames("task_claim", `{}`, f.workerUsage)
	}
	if last.Role != "tool" {
		return f.textFrames(worker+" done.", f.workerUsage)
	}
	switch lastToolName(msgs, last.ToolCallID) {
	case "task_claim":
		if !strings.HasPrefix(last.Content, "claimed task ") {
			return f.textFrames("No tasks available for "+worker+".", f.workerUsage)
		}
		return f.toolCallFrames("write_file", fmt.Sprintf(`{"path":%q,"content":%q}`, worker+".txt", "work by "+worker), f.workerUsage)
	case "write_file":
		if !strings.HasPrefix(last.Content, "Created ") && !strings.HasPrefix(last.Content, "Updated ") {
			return f.textFrames(worker+" could not write.", f.workerUsage)
		}
		return f.toolCallFrames("board_post", fmt.Sprintf(`{"text":"@major %s wrote %s.txt"}`, worker, worker), f.workerUsage)
	case "board_post":
		taskID := claimedTaskID(msgs)
		return f.toolCallFrames("task_complete", fmt.Sprintf(`{"task_id":%q,"summary":%q}`, taskID, worker+" finished "+taskID), f.workerUsage)
	default:
		return f.textFrames(worker+" done.", f.workerUsage)
	}
}

func (f *forceFakeLLM) textFrames(text string, usage int) []string {
	b, _ := json.Marshal(text)
	return []string{
		`{"choices":[{"delta":{"content":` + string(b) + `}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		f.usageFrame(usage),
	}
}

func (f *forceFakeLLM) toolCallFrames(name, args string, usage int) []string {
	id := fmt.Sprintf("call_%d", f.idSeq.Add(1))
	argJSON, _ := json.Marshal(args)
	return []string{
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"` + id + `","type":"function","function":{"name":"` + name + `","arguments":` + string(argJSON) + `}}]}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		f.usageFrame(usage),
	}
}

func (f *forceFakeLLM) usageFrame(usage int) string {
	in := usage / 2
	return fmt.Sprintf(`{"choices":[],"usage":{"prompt_tokens":%d,"completion_tokens":%d}}`, in, usage-in)
}

// -------------------------------------------------------------- test env

type collectedEvent struct {
	RunID string
	Type  string
	Data  any
}

type eventCollector struct {
	mu     sync.Mutex
	events []collectedEvent
}

func (c *eventCollector) add(runID string, ev RunEvent) {
	c.mu.Lock()
	c.events = append(c.events, collectedEvent{RunID: runID, Type: ev.Type, Data: ev.Data})
	c.mu.Unlock()
}

func (c *eventCollector) snapshot() []collectedEvent {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]collectedEvent(nil), c.events...)
}

type runtimeTestEnv struct {
	rt        *Runtime
	q         *db.Queries
	board     *BoardService
	worktrees *WorktreeManager
	repo      string
	settings  *services.SettingsService
	events    *eventCollector
	dataDir   string
}

func newRuntimeTestEnv(t *testing.T, llmBaseURL string) *runtimeTestEnv {
	t.Helper()
	repo := initWorktreeRepo(t)
	conn, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.Run(context.Background(), conn, db.Migrations); err != nil {
		t.Fatalf("db.Run: %v", err)
	}
	q := db.NewQueries(conn)
	ctx := context.Background()
	store, err := secrets.NewStore(strings.Repeat("ab", secrets.KeySize), "2026-12-19T09:50:00.000Z")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	enc, err := store.Encrypt("fake-key")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if err := q.CreateProvider(ctx, &db.Provider{
		ID: "prov_fake", Name: "Fake LLM", Slug: "fake-llm", BaseURL: llmBaseURL,
		APIKeyEncrypted: &enc, DefaultModel: "fake-model",
	}); err != nil {
		t.Fatalf("provider: %v", err)
	}
	// The seeded Climin provider is the default; make the fake provider default.
	if err := q.ClearDefaultProvider(ctx); err != nil {
		t.Fatalf("clear default provider: %v", err)
	}
	fakeProv, err := q.GetProvider(ctx, "prov_fake")
	if err != nil {
		t.Fatalf("get provider: %v", err)
	}
	fakeProv.IsDefault = true
	if err := q.UpdateProvider(ctx, fakeProv); err != nil {
		t.Fatalf("set default provider: %v", err)
	}
	if err := q.CreateWorkspace(ctx, &db.Workspace{
		ID: "ws_1", Name: "app", Slug: "app", LocalPath: repo, DefaultBranch: "main",
		IsGitRepo: true, DefaultPermissionMode: "folder_jail",
	}); err != nil {
		t.Fatalf("workspace: %v", err)
	}
	settings, err := services.NewSettingsService(ctx, q, services.Settings{
		ShellEnabled: false, ShellTimeoutSeconds: 60, SandboxMode: "off",
		ForceMaxWorkers: 8, ForceDefaultWorkers: 3, ForceWallClockSeconds: 1800,
		DefaultProviderID: "prov_fake",
	}, nil)
	if err != nil {
		t.Fatalf("settings: %v", err)
	}
	dataDir := filepath.Join(t.TempDir(), "data")
	registry := tools.NewRegistryWithOptions(tools.Options{ShellEnabled: false})
	orch := agent.NewOrchestrator(agent.NewOpenAIClient(), registry)
	board := NewBoardService(q, dataDir)
	worktrees := NewWorktreeManager(dataDir)
	events := &eventCollector{}
	rt := NewRuntime(RuntimeDeps{
		Queries: q, Board: board, Worktrees: worktrees, Orchestrator: orch, Secrets: store,
		Settings: settings, Policy: policy.Config{ShellEnabled: false}, Registry: registry,
		OnEvent: events.add,
	})
	t.Cleanup(rt.Shutdown)
	return &runtimeTestEnv{rt: rt, q: q, board: board, worktrees: worktrees, repo: repo, settings: settings, events: events, dataDir: dataDir}
}

func waitRun(t *testing.T, env *runtimeTestEnv, runID string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := env.rt.Wait(ctx, runID); err != nil {
		t.Fatalf("Wait(%s): %v", runID, err)
	}
}

func memberByName(t *testing.T, dto *RunDTO, name string) MemberDTO {
	t.Helper()
	for _, m := range dto.Members {
		if m.Name == name {
			return m
		}
	}
	t.Fatalf("member %s not found in %+v", name, dto.Members)
	return MemberDTO{}
}

// ------------------------------------------------------------------- tests

func TestRuntimeTwoWorkersRunBoardFlowAndStatuses(t *testing.T) {
	llm := newForceFakeLLM(t)
	env := newRuntimeTestEnv(t, llm.baseURL())
	ctx := context.Background()

	dto, err := env.rt.Start(ctx, LaunchInput{WorkspaceID: "ws_1", Goal: "Add retry logic to the client", WorkerCount: 2})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	runID := dto.ID
	if !strings.HasPrefix(runID, "fr_") || dto.Status != "planning" || dto.WorkerCount != 2 || len(dto.Members) != 4 {
		t.Fatalf("launch DTO = %+v", dto)
	}
	waitRun(t, env, runID)

	final, err := env.rt.Get(ctx, runID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if final.Status != "completed" || final.ErrorCode != nil || final.StartedAt == nil || final.FinishedAt == nil {
		t.Fatalf("final run = %+v", final)
	}
	if final.Title != "Add retry logic to the client" {
		t.Fatalf("title = %q", final.Title)
	}
	if final.CoordinatorSessionID == nil || !strings.HasPrefix(*final.CoordinatorSessionID, "sess_") {
		t.Fatalf("coordinator session = %v", final.CoordinatorSessionID)
	}

	// Members: major + captain + 2 privates all finished done with recorded usage.
	coord := memberByName(t, final, "major")
	captain := memberByName(t, final, "captain")
	w1 := memberByName(t, final, "private-1")
	w2 := memberByName(t, final, "private-2")
	for _, m := range []MemberDTO{coord, captain, w1, w2} {
		if m.Status != "done" || m.ErrorCode != nil || m.FinishedAt == nil {
			t.Fatalf("member %s = %+v", m.Name, m)
		}
	}
	if coord.Role != "major" || coord.BranchName != nil || coord.WorktreePath != nil || coord.TokensUsed != 40 {
		t.Fatalf("major = %+v", coord)
	}
	if captain.Role != "captain" || captain.BranchName != nil || captain.WorktreePath != nil || captain.TokensUsed != 60 || captain.TurnsUsed != 1 {
		t.Fatalf("captain = %+v", captain)
	}
	for _, m := range []MemberDTO{w1, w2} {
		if m.Role != "private" || m.BranchName == nil || *m.BranchName != "vibe/force-"+runID+"/"+m.Name {
			t.Fatalf("private %s branch = %+v", m.Name, m)
		}
		if m.WorktreePath == nil || *m.WorktreePath != filepath.Join(env.dataDir, "force", runID, "worktrees", m.Name) {
			t.Fatalf("private %s worktree = %+v", m.Name, m)
		}
		if m.TokensUsed != 150 || m.TurnsUsed != 1 {
			t.Fatalf("private %s usage = %d tokens, %d turns", m.Name, m.TokensUsed, m.TurnsUsed)
		}
	}
	if final.TokensUsed != 400 {
		t.Fatalf("run tokens_used = %d, want 400 (40 major + 60 captain + 2×150 privates)", final.TokensUsed)
	}
	if final.Verdict == nil || *final.Verdict != "pass" {
		t.Fatalf("run verdict = %v, want pass", final.Verdict)
	}

	// Tasks: the major's JSON plan became two tasks, both claimed and done.
	if len(final.Tasks) != 2 {
		t.Fatalf("tasks = %+v", final.Tasks)
	}
	claimers := map[string]bool{}
	for _, task := range final.Tasks {
		if task.Status != "done" || task.ClaimedByMemberID == nil || task.ResultSummary == nil || !strings.Contains(*task.ResultSummary, "finished") {
			t.Fatalf("task = %+v", task)
		}
		claimers[*task.ClaimedByMemberID] = true
	}
	if len(claimers) != 2 || !claimers[w1.ID] || !claimers[w2.ID] {
		t.Fatalf("task claimers = %v", claimers)
	}

	// Board: both privates posted, then the captain posted its pass/fail report.
	entries, err := env.board.Read(ctx, runID, ReadFilter{})
	if err != nil {
		t.Fatalf("Read board: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("board entries = %d, want 3", len(entries))
	}
	agents := map[string]bool{}
	for _, e := range entries[:2] {
		agents[e.Agent] = true
		if !strings.Contains(e.Text, "@major") || !strings.Contains(e.Text, "wrote") {
			t.Fatalf("board entry = %+v", e)
		}
		if e.MentionsJSON != `["major"]` {
			t.Fatalf("mentions = %q", e.MentionsJSON)
		}
	}
	if !agents["private-1"] || !agents["private-2"] {
		t.Fatalf("board agents = %v", agents)
	}
	report := entries[2]
	if report.Agent != "captain" || report.Seq != 3 || report.MentionsJSON != `["major"]` ||
		!strings.HasPrefix(report.Text, "VERDICT: PASS — Both private branches verified.") {
		t.Fatalf("captain report = %+v", report)
	}
	lines := readBoardFile(t, env.board.BoardPath(runID))
	if len(lines) != 3 || lines[0].Seq != 1 || lines[1].Seq != 2 || lines[2].Agent != "captain" {
		t.Fatalf("board.jsonl = %+v", lines)
	}
	// members.json mirror shows the final roster.
	raw, err := os.ReadFile(env.board.MembersPath(runID))
	if err != nil {
		t.Fatalf("members.json: %v", err)
	}
	var roster []Member
	if err := json.Unmarshal(raw, &roster); err != nil {
		t.Fatalf("members.json: %v", err)
	}
	if len(roster) != 4 || roster[0].Name != "major" || roster[1].Name != "captain" || roster[0].Status != "done" || roster[1].Status != "done" || roster[2].Status != "done" || roster[3].Status != "done" {
		t.Fatalf("roster = %+v", roster)
	}

	// Privates wrote only inside their own worktrees; the main tree is untouched.
	if _, err := os.Stat(filepath.Join(*w1.WorktreePath, "private-1.txt")); err != nil {
		t.Fatalf("private-1 worktree file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(*w2.WorktreePath, "private-2.txt")); err != nil {
		t.Fatalf("private-2 worktree file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(env.repo, "private-1.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("private-1 wrote into the main tree: %v", err)
	}
	if out := runGit(t, env.repo, "status", "--porcelain"); out != "" {
		t.Fatalf("main tree dirty: %q", out)
	}

	// Runs: major planning + 2 private turns + captain + major summary, all linked.
	runs, _, err := env.q.ListRuns(ctx, coord.SessionID, db.ListParams{})
	if err != nil || len(runs) != 2 {
		t.Fatalf("major runs = %+v, %v", runs, err)
	}
	for _, r := range runs {
		if r.ForceRunID == nil || *r.ForceRunID != runID || r.Status != "completed" {
			t.Fatalf("major run = %+v", r)
		}
	}
	workerRuns, _, _ := env.q.ListRuns(ctx, w1.SessionID, db.ListParams{})
	if len(workerRuns) != 1 || workerRuns[0].ForceRunID == nil || *workerRuns[0].ForceRunID != runID ||
		workerRuns[0].Status != "completed" || workerRuns[0].InputTokens != 75 || workerRuns[0].OutputTokens != 75 {
		t.Fatalf("private-1 runs = %+v", workerRuns)
	}
	// Tool calls were audited on the private run.
	calls, err := env.q.ListToolCalls(ctx, workerRuns[0].ID)
	if err != nil || len(calls) != 4 {
		t.Fatalf("private-1 tool calls = %+v, %v", calls, err)
	}
	names := map[string]bool{}
	for _, c := range calls {
		names[c.ToolName] = true
		if c.Status != "success" || c.ApprovalStatus != "not_required" {
			t.Fatalf("tool call = %+v", c)
		}
	}
	for _, want := range []string{"task_claim", "write_file", "board_post", "task_complete"} {
		if !names[want] {
			t.Fatalf("private-1 tool calls missing %s: %v", want, names)
		}
	}
	// The captain's verification run audited branch_diff + verify_report.
	captainRuns, _, _ := env.q.ListRuns(ctx, captain.SessionID, db.ListParams{})
	if len(captainRuns) != 1 || captainRuns[0].ForceRunID == nil || *captainRuns[0].ForceRunID != runID ||
		captainRuns[0].Status != "completed" || captainRuns[0].InputTokens != 30 || captainRuns[0].OutputTokens != 30 {
		t.Fatalf("captain runs = %+v", captainRuns)
	}
	captainCalls, err := env.q.ListToolCalls(ctx, captainRuns[0].ID)
	if err != nil || len(captainCalls) != 2 {
		t.Fatalf("captain tool calls = %+v, %v", captainCalls, err)
	}
	captainTools := map[string]bool{}
	for _, c := range captainCalls {
		captainTools[c.ToolName] = true
		if c.Status != "success" || c.ApprovalStatus != "not_required" {
			t.Fatalf("captain tool call = %+v", c)
		}
	}
	if !captainTools["branch_diff"] || !captainTools["verify_report"] {
		t.Fatalf("captain tool calls = %v", captainTools)
	}
	var branchDiffCall *db.ToolCallRecord
	for i := range captainCalls {
		if captainCalls[i].ToolName == "branch_diff" {
			branchDiffCall = &captainCalls[i]
			break
		}
	}
	if branchDiffCall == nil || branchDiffCall.OutputPreview == nil ||
		!strings.Contains(*branchDiffCall.OutputPreview, "private-1.txt") ||
		!strings.Contains(*branchDiffCall.OutputPreview, "private-2.txt") {
		t.Fatalf("branch_diff output = %+v", branchDiffCall)
	}

	// Messages: the major transcript has the plan and the summary; the private
	// transcript has the prompt, tool parts and the final text; the captain
	// transcript has its prompt, tool parts and final report.
	coordMsgs, _, _ := env.q.ListMessages(ctx, coord.SessionID, db.ListParams{Limit: 100})
	if len(coordMsgs) != 4 {
		t.Fatalf("major messages = %d, want 4", len(coordMsgs))
	}
	if !strings.Contains(coordMsgs[1].Content, `"Add retry helper"`) || !strings.Contains(coordMsgs[3].Content, "Summary: both tasks completed") {
		t.Fatalf("major messages = %+v", coordMsgs)
	}
	w1Msgs, _, _ := env.q.ListMessages(ctx, w1.SessionID, db.ListParams{Limit: 100})
	if len(w1Msgs) != 6 {
		t.Fatalf("private-1 messages = %d, want 6", len(w1Msgs))
	}
	if w1Msgs[0].Role != "user" || !strings.Contains(w1Msgs[0].Content, "You are private-1") {
		t.Fatalf("private prompt = %+v", w1Msgs[0])
	}
	if w1Msgs[1].Role != "assistant" || w1Msgs[1].PartsJSON == nil || !strings.Contains(*w1Msgs[1].PartsJSON, `"tool-task_claim"`) {
		t.Fatalf("private first assistant message = %+v", w1Msgs[1])
	}
	if w1Msgs[5].Content != "private-1 done." {
		t.Fatalf("private final message = %+v", w1Msgs[5])
	}
	captainMsgs, _, _ := env.q.ListMessages(ctx, captain.SessionID, db.ListParams{Limit: 100})
	if len(captainMsgs) != 4 {
		t.Fatalf("captain messages = %d, want 4", len(captainMsgs))
	}
	if captainMsgs[0].Role != "user" || !strings.Contains(captainMsgs[0].Content, "You are captain in Force run") {
		t.Fatalf("captain prompt = %+v", captainMsgs[0])
	}
	if captainMsgs[1].PartsJSON == nil || !strings.Contains(*captainMsgs[1].PartsJSON, `"tool-branch_diff"`) ||
		captainMsgs[2].PartsJSON == nil || !strings.Contains(*captainMsgs[2].PartsJSON, `"tool-verify_report"`) {
		t.Fatalf("captain tool parts = %+v / %+v", captainMsgs[1], captainMsgs[2])
	}
	if captainMsgs[3].Content != "VERDICT: PASS — all private branches verified." {
		t.Fatalf("captain final message = %+v", captainMsgs[3])
	}

	// Live events: run lifecycle (with the verdict run event), member statuses,
	// board posts and task changes.
	evs := env.events.snapshot()
	var runStatuses []string
	verdictEvents := 0
	boardEvents, taskEvents := 0, 0
	memberDone := map[string]bool{}
	for _, ev := range evs {
		if ev.RunID != runID {
			continue
		}
		switch ev.Type {
		case "run":
			rs := ev.Data.(RunStatusEvent)
			runStatuses = append(runStatuses, rs.Status)
			if rs.Verdict != nil && *rs.Verdict == "pass" {
				verdictEvents++
			}
		case "member":
			m := ev.Data.(MemberEvent)
			if m.Status == "done" {
				memberDone[m.Name] = true
			}
		case "board":
			boardEvents++
		case "task":
			taskEvents++
		}
	}
	if strings.Join(runStatuses, ",") != "planning,running,running,completed" {
		t.Fatalf("run events = %v", runStatuses)
	}
	if verdictEvents != 1 {
		t.Fatalf("verdict run events = %d, want 1", verdictEvents)
	}
	if boardEvents != 3 || taskEvents != 6 {
		t.Fatalf("board events = %d, task events = %d (want 3, 6)", boardEvents, taskEvents)
	}
	if !memberDone["major"] || !memberDone["captain"] || !memberDone["private-1"] || !memberDone["private-2"] {
		t.Fatalf("member done events = %v", memberDone)
	}

	// List returns the run; Get on a missing run is a 404 error.
	list, _, err := env.rt.List(ctx, db.ListParams{}, "ws_1", "completed")
	if err != nil || len(list) != 1 || list[0].ID != runID {
		t.Fatalf("List = %+v, %v", list, err)
	}
	if _, err := env.rt.Get(ctx, "fr_missing"); serviceKind(t, err) != services.ErrNotFound {
		t.Fatalf("Get missing = %v", err)
	}
	// The run is no longer active: Wait/Stop report not-active.
	if err := env.rt.Wait(ctx, runID); serviceKind(t, err) != services.ErrNotFound {
		t.Fatalf("Wait finished = %v", err)
	}
	if env.rt.Stop(runID) {
		t.Fatal("Stop on a finished run must return false")
	}
}

func TestRuntimeProviderLimitStopsTheRun(t *testing.T) {
	llm := newForceFakeLLM(t)
	// Planning succeeds, then every member call hits the provider's limit.
	llm.setFailFrom(1, http.StatusTooManyRequests)
	env := newRuntimeTestEnv(t, llm.baseURL())
	ctx := context.Background()

	dto, err := env.rt.Start(ctx, LaunchInput{WorkspaceID: "ws_1", Goal: "Add retry logic", WorkerCount: 2})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitRun(t, env, dto.ID)

	final, err := env.rt.Get(ctx, dto.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if final.Status != "stopped" || final.ErrorCode == nil || *final.ErrorCode != StopProviderLimit {
		t.Fatalf("run = %+v (error_code %v)", final, final.ErrorCode)
	}
	if final.FinishedAt == nil {
		t.Fatalf("finished_at missing: %+v", final)
	}
	for _, m := range final.Members {
		if m.Status != "stopped" {
			t.Fatalf("member %s status = %q, want stopped", m.Name, m.Status)
		}
	}
	// The tasks from the planning phase still exist for review/continue.
	if len(final.Tasks) != 2 {
		t.Fatalf("tasks = %+v", final.Tasks)
	}
	// The run row recorded the stopped state.
	row, err := env.q.GetForceRun(ctx, dto.ID)
	if err != nil || row.ErrorCode == nil || *row.ErrorCode != StopProviderLimit {
		t.Fatalf("run row = %+v, %v", row, err)
	}
}

func TestRuntimeContinueResumesStoppedRun(t *testing.T) {
	llm := newForceFakeLLM(t)
	// First execution: planning succeeds, then the provider's limit stops the run.
	llm.setFailFrom(1, http.StatusTooManyRequests)
	env := newRuntimeTestEnv(t, llm.baseURL())
	ctx := context.Background()

	dto, err := env.rt.Start(ctx, LaunchInput{WorkspaceID: "ws_1", Goal: "Add retry logic", WorkerCount: 2})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitRun(t, env, dto.ID)
	stopped, err := env.q.GetForceRun(ctx, dto.ID)
	if err != nil || stopped.Status != "stopped" {
		t.Fatalf("stopped run row = %+v, %v", stopped, err)
	}
	stoppedTokens := stopped.TokensUsed

	// The provider recovers (the limit window reset) and the run continues.
	llm.setFailFrom(0, 0)
	resumed, err := env.rt.Continue(ctx, dto.ID)
	if err != nil {
		t.Fatalf("Continue: %v", err)
	}
	// Same run row, members back to working/idle.
	if resumed.ID != dto.ID || resumed.Status != "planning" && resumed.Status != "running" {
		t.Fatalf("resumed = %+v", resumed)
	}
	waitRun(t, env, dto.ID)

	final, err := env.rt.Get(ctx, dto.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if final.Status != "completed" || final.Verdict == nil || *final.Verdict != "pass" {
		t.Fatalf("final run = %+v (verdict %v)", final, final.Verdict)
	}
	if final.ErrorCode != nil {
		t.Fatalf("error_code = %v, want cleared", *final.ErrorCode)
	}
	if final.TokensUsed < stoppedTokens {
		t.Fatalf("tokens_used = %d, want >= %d (usage accumulates)", final.TokensUsed, stoppedTokens)
	}
	for _, m := range final.Members {
		if m.Status != "done" {
			t.Fatalf("member %s status = %q, want done", m.Name, m.Status)
		}
	}
	if len(final.Tasks) != 2 {
		// The resume plan turn may re-create tasks (a real major is told not
		// to); the surviving originals must be done either way.
		doneTitles := map[string]bool{}
		for _, task := range final.Tasks {
			if task.Status == "done" {
				doneTitles[task.Title] = true
			}
		}
		if !doneTitles["Add retry helper"] || !doneTitles["Add retry tests"] {
			t.Fatalf("tasks after continue = %+v", final.Tasks)
		}
	}
	// Continuing a finished run conflicts.
	if _, err := env.rt.Continue(ctx, dto.ID); serviceKind(t, err) != services.ErrConflict {
		t.Fatalf("Continue on a completed run = %v, want ErrConflict", err)
	}
}

func TestRuntimeStopStopsTheRun(t *testing.T) {
	llm := newForceFakeLLM(t)
	llm.entered = make(chan struct{})
	llm.blockAfter = 1 // planning succeeds, then worker calls block
	env := newRuntimeTestEnv(t, llm.baseURL())
	ctx := context.Background()

	dto, err := env.rt.Start(ctx, LaunchInput{WorkspaceID: "ws_1", Goal: "Add retry logic", WorkerCount: 2})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	select {
	case <-llm.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("worker model call never started")
	}
	if !env.rt.Active(dto.ID) {
		t.Fatal("run should be active")
	}
	if !env.rt.Stop(dto.ID) {
		t.Fatal("Stop returned false for an active run")
	}
	waitRun(t, env, dto.ID)

	final, _ := env.rt.Get(ctx, dto.ID)
	if final.Status != "stopped" || final.ErrorCode != nil {
		t.Fatalf("run = %+v", final)
	}
	for _, m := range final.Members {
		if m.Status != "stopped" {
			t.Fatalf("member %s status = %q, want stopped", m.Name, m.Status)
		}
	}
	if env.rt.Active(dto.ID) || env.rt.Stop(dto.ID) {
		t.Fatal("run must not be active after stop")
	}
}

func TestRuntimeWallClockStopsTheRun(t *testing.T) {
	llm := newForceFakeLLM(t)
	llm.entered = make(chan struct{})
	llm.blockAfter = 1
	env := newRuntimeTestEnv(t, llm.baseURL())
	ctx := context.Background()

	start := time.Now()
	dto, err := env.rt.Start(ctx, LaunchInput{WorkspaceID: "ws_1", Goal: "Add retry logic", WorkerCount: 1, WallClockSeconds: 1})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitRun(t, env, dto.ID)
	if elapsed := time.Since(start); elapsed > 6*time.Second {
		t.Fatalf("wall-clock stop took %s", elapsed)
	}
	final, _ := env.rt.Get(ctx, dto.ID)
	if final.Status != "stopped" || final.ErrorCode == nil || *final.ErrorCode != StopWallClockTimeout {
		t.Fatalf("run = %+v", final)
	}
	for _, m := range final.Members {
		if m.Status != "stopped" {
			t.Fatalf("member %s status = %q, want stopped", m.Name, m.Status)
		}
	}
}

func TestRuntimeDoomLoopBreakerStopsWorker(t *testing.T) {
	llm := newForceFakeLLM(t)
	llm.workerFn = func(_ string, _ []agent.Message) []string {
		return llm.toolCallFrames("read_file", `{"path":"missing.txt"}`, llm.workerUsage)
	}
	env := newRuntimeTestEnv(t, llm.baseURL())
	ctx := context.Background()

	dto, err := env.rt.Start(ctx, LaunchInput{WorkspaceID: "ws_1", Goal: "Add retry logic", WorkerCount: 1})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitRun(t, env, dto.ID)

	final, _ := env.rt.Get(ctx, dto.ID)
	worker := memberByName(t, final, "private-1")
	if worker.Status != "failed" || worker.ErrorCode == nil || *worker.ErrorCode != StopDoomLoop {
		t.Fatalf("private = %+v", worker)
	}
	coord := memberByName(t, final, "major")
	if coord.Status != "done" {
		t.Fatalf("major = %+v", coord)
	}
	if captain := memberByName(t, final, "captain"); captain.Status != "done" {
		t.Fatalf("captain = %+v", captain)
	}
	if final.Status != "completed" {
		t.Fatalf("run status = %q, want completed (the private failed, the run finished)", final.Status)
	}
	// The repeated calls were audited: 3 failures, then blocked doom_loop calls.
	runs, _, _ := env.q.ListRuns(ctx, worker.SessionID, db.ListParams{})
	if len(runs) != 1 {
		t.Fatalf("worker runs = %+v", runs)
	}
	calls, _ := env.q.ListToolCalls(ctx, runs[0].ID)
	errorsN, blockedN := 0, 0
	for _, c := range calls {
		if c.Status == "error" {
			errorsN++
		}
		if c.Status == "blocked" && c.OutputPreview != nil && strings.Contains(*c.OutputPreview, "doom loop") {
			blockedN++
		}
	}
	if errorsN != 3 || blockedN != 2 {
		t.Fatalf("tool calls: %d errors, %d doom-loop blocks (calls %+v)", errorsN, blockedN, calls)
	}
}

func TestRuntimeTurnCapStopsWorker(t *testing.T) {
	llm := newForceFakeLLM(t)
	// The worker never stops calling tools, so each turn hits workerMaxSteps and
	// the worker asks for another turn until the cap refuses it.
	llm.workerFn = func(_ string, _ []agent.Message) []string {
		return llm.toolCallFrames("board_read", `{}`, 1)
	}
	env := newRuntimeTestEnv(t, llm.baseURL())
	ctx := context.Background()

	dto, err := env.rt.Start(ctx, LaunchInput{WorkspaceID: "ws_1", Goal: "Add retry logic", WorkerCount: 1, MaxTurnsPerWorker: 1})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitRun(t, env, dto.ID)

	final, _ := env.rt.Get(ctx, dto.ID)
	worker := memberByName(t, final, "private-1")
	if worker.Status != "stopped" || worker.ErrorCode == nil || *worker.ErrorCode != StopTurnCap {
		t.Fatalf("private = %+v", worker)
	}
	if worker.TurnsUsed != 1 {
		t.Fatalf("worker turns = %d, want 1", worker.TurnsUsed)
	}
	if final.Status != "completed" {
		t.Fatalf("run status = %q", final.Status)
	}
}

func TestRuntimeLaunchValidation(t *testing.T) {
	llm := newForceFakeLLM(t)
	env := newRuntimeTestEnv(t, llm.baseURL())
	ctx := context.Background()

	bad := []struct {
		name string
		in   LaunchInput
		kind error
	}{
		{"empty goal", LaunchInput{WorkspaceID: "ws_1", Goal: "  "}, services.ErrValidation},
		{"goal too long", LaunchInput{WorkspaceID: "ws_1", Goal: strings.Repeat("g", MaxGoalChars+1)}, services.ErrValidation},
		{"missing workspace", LaunchInput{Goal: "g"}, services.ErrValidation},
		{"unknown workspace", LaunchInput{WorkspaceID: "ws_missing", Goal: "g"}, services.ErrNotFound},
		{"worker count too high", LaunchInput{WorkspaceID: "ws_1", Goal: "g", WorkerCount: 9}, services.ErrValidation},
		{"worker count negative", LaunchInput{WorkspaceID: "ws_1", Goal: "g", WorkerCount: -1}, services.ErrValidation},
		{"turn cap too high", LaunchInput{WorkspaceID: "ws_1", Goal: "g", MaxTurnsPerWorker: MaxMaxTurnsPerWorker + 1}, services.ErrValidation},
		{"wall clock too high", LaunchInput{WorkspaceID: "ws_1", Goal: "g", WallClockSeconds: MaxWallClockSeconds + 1}, services.ErrValidation},
		{"unknown provider", LaunchInput{WorkspaceID: "ws_1", Goal: "g", ProviderID: "prov_missing"}, services.ErrNotFound},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			_, err := env.rt.Start(ctx, tc.in)
			if err == nil {
				t.Fatal("expected an error")
			}
			if kind := serviceKind(t, err); kind != tc.kind {
				t.Fatalf("kind = %v, want %v (%v)", kind, tc.kind, err)
			}
		})
	}

	// A provider without an API key is rejected (422).
	if err := env.q.CreateProvider(ctx, &db.Provider{
		ID: "prov_nokey", Name: "No Key", Slug: "no-key", BaseURL: llm.baseURL(), DefaultModel: "fake-model",
	}); err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := env.rt.Start(ctx, LaunchInput{WorkspaceID: "ws_1", Goal: "g", ProviderID: "prov_nokey"}); serviceKind(t, err) != services.ErrUnprocessable {
		t.Fatalf("provider without key err = %v", err)
	}

	// A non-git workspace is still 422 — but a DIRTY tree is not: it is
	// captured into a detached temporary-index snapshot commit so HEAD and the
	// user's working tree stay untouched while worker worktrees receive the file.
	plain := t.TempDir()
	if err := env.q.CreateWorkspace(ctx, &db.Workspace{ID: "ws_plain", Name: "plain", Slug: "plain", LocalPath: plain, DefaultBranch: "main"}); err != nil {
		t.Fatalf("workspace: %v", err)
	}
	if _, err := env.rt.Start(ctx, LaunchInput{WorkspaceID: "ws_plain", Goal: "g"}); serviceKind(t, err) != services.ErrUnprocessable {
		t.Fatalf("non-git workspace err = %v", err)
	}
	headBefore := runGit(t, env.repo, "rev-parse", "HEAD")
	writeRepoFile(t, env.repo, "dirty.txt", "uncommitted\n")
	dirtyRun, err := env.rt.Start(ctx, LaunchInput{WorkspaceID: "ws_1", Goal: "checkpoint goal", WorkerCount: 1})
	if err != nil {
		t.Fatalf("Start on a dirty workspace: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(env.repo, "dirty.txt")); statErr != nil {
		t.Fatalf("dirty.txt vanished: %v", statErr)
	}
	if got := runGit(t, env.repo, "rev-parse", "HEAD"); got != headBefore {
		t.Fatalf("user HEAD moved from %s to %s; expected detached snapshot", headBefore, got)
	}
	if out := runGit(t, env.repo, "status", "--porcelain"); !strings.Contains(out, "dirty.txt") {
		t.Fatalf("expected dirty.txt to remain untracked in user workspace: %q", out)
	}
	_ = os.Remove(filepath.Join(env.repo, "dirty.txt"))
	if stopped := env.rt.Stop(dirtyRun.ID); !stopped {
		t.Fatal("Stop reported the checkpoint run was not stopped")
	}
	waitRun(t, env, dirtyRun.ID)

	// One active run per workspace: a second launch is 409 CONFLICT.
	llm.entered = make(chan struct{})
	llm.blockAfter = 1
	first, err := env.rt.Start(ctx, LaunchInput{WorkspaceID: "ws_1", Goal: "g", WorkerCount: 1})
	if err != nil {
		t.Fatalf("Start first: %v", err)
	}
	select {
	case <-llm.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("first run never reached the model")
	}
	if _, err := env.rt.Start(ctx, LaunchInput{WorkspaceID: "ws_1", Goal: "g2", WorkerCount: 1}); serviceKind(t, err) != services.ErrConflict {
		t.Fatalf("second active run err = %v, want ErrConflict", err)
	}
	env.rt.Stop(first.ID)
	waitRun(t, env, first.ID)

	// Worker count defaults to the settings default.
	if _, err := env.settings.Patch(ctx, services.SettingsPatch{ForceDefaultWorkers: intPtr(2)}); err != nil {
		t.Fatalf("settings patch: %v", err)
	}
	llm.mu.Lock()
	llm.blockAfter = -1
	llm.mu.Unlock()
	dto, err := env.rt.Start(ctx, LaunchInput{WorkspaceID: "ws_1", Goal: "Add retry logic"})
	if err != nil {
		t.Fatalf("Start default workers: %v", err)
	}
	if dto.WorkerCount != 2 || len(dto.Members) != 4 {
		t.Fatalf("default worker count = %+v", dto)
	}
	waitRun(t, env, dto.ID)

	// An unconfigured runtime refuses to launch.
	unconfigured := NewRuntime(RuntimeDeps{Queries: env.q, Board: env.board, Worktrees: env.worktrees})
	if _, err := unconfigured.Start(ctx, LaunchInput{WorkspaceID: "ws_1", Goal: "g"}); serviceKind(t, err) != services.ErrUnprocessable {
		t.Fatalf("unconfigured runtime err = %v", err)
	}
}

func intPtr(n int) *int { return &n }

func TestParsePlannedTasksAndRunTitle(t *testing.T) {
	tasks := parsePlannedTasks("Here is the plan:\n```json\n[{\"title\":\" A \",\"description\":\" do a \"},{\"title\":\"\",\"description\":\"skip\"},{\"title\":\"B\"}]\n```", "goal")
	if len(tasks) != 2 || tasks[0].Title != "A" || tasks[0].Description != "do a" || tasks[1].Title != "B" {
		t.Fatalf("tasks = %+v", tasks)
	}
	// No parseable JSON → one task from the goal.
	fallback := parsePlannedTasks("I cannot make JSON", "Fix the build\nwith details")
	if len(fallback) != 1 || fallback[0].Title != "Fix the build" || fallback[0].Description != "Fix the build\nwith details" {
		t.Fatalf("fallback = %+v", fallback)
	}
	// Too many tasks are capped and long fields truncated.
	many := make([]map[string]string, 0, MaxCoordinatorTasks+5)
	for i := 0; i < MaxCoordinatorTasks+5; i++ {
		many = append(many, map[string]string{"title": strings.Repeat("t", MaxTaskTitleChars+10), "description": strings.Repeat("d", MaxTaskDescriptionChars+10)})
	}
	raw, _ := json.Marshal(many)
	capped := parsePlannedTasks(string(raw), "goal")
	if len(capped) != MaxCoordinatorTasks {
		t.Fatalf("capped tasks = %d", len(capped))
	}
	if len([]rune(capped[0].Title)) != MaxTaskTitleChars || len([]rune(capped[0].Description)) != MaxTaskDescriptionChars {
		t.Fatalf("truncation: %d/%d", len([]rune(capped[0].Title)), len([]rune(capped[0].Description)))
	}

	if got := runTitle("  Fix   the\nbuild  "); got != "Fix the" {
		t.Fatalf("runTitle = %q", got)
	}
	if got := runTitle("   \n\t"); got != "Force run" {
		t.Fatalf("runTitle blank = %q", got)
	}
	long := runTitle(strings.Repeat("x", 200))
	if len([]rune(long)) != maxTitleChars || !strings.HasSuffix(long, "…") {
		t.Fatalf("runTitle long = %q (%d)", long, len([]rune(long)))
	}
}

func TestRuntimeCaptainFailVerdictAndSinglePrivateBranchDiff(t *testing.T) {
	llm := newForceFakeLLM(t)
	var diffArgs []string
	llm.captainFn = func(msgs []agent.Message) []string {
		last := msgs[len(msgs)-1]
		if last.Role == "user" {
			return llm.toolCallFrames("branch_diff", `{"member":"private-1"}`, llm.captainUsage)
		}
		switch lastToolName(msgs, last.ToolCallID) {
		case "branch_diff":
			// The single-private diff only mentions private-1.
			if !strings.Contains(last.Content, "private-1.txt") || strings.Contains(last.Content, "private-2.txt") {
				diffArgs = append(diffArgs, last.Content)
			}
			return llm.toolCallFrames("verify_report", `{"verdict":"fail","summary":"private-2.txt is missing the expected content"}`, llm.captainUsage)
		case "verify_report":
			return llm.textFrames("VERDICT: FAIL — private-2 needs another pass.", llm.captainUsage)
		}
		return llm.textFrames("VERDICT: FAIL", llm.captainUsage)
	}
	env := newRuntimeTestEnv(t, llm.baseURL())
	ctx := context.Background()

	dto, err := env.rt.Start(ctx, LaunchInput{WorkspaceID: "ws_1", Goal: "Add retry logic", WorkerCount: 2})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitRun(t, env, dto.ID)

	final, err := env.rt.Get(ctx, dto.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if final.Status != "completed" {
		t.Fatalf("run = %+v", final)
	}
	if final.Verdict == nil || *final.Verdict != "fail" {
		t.Fatalf("verdict = %v, want fail", final.Verdict)
	}
	captain := memberByName(t, final, "captain")
	if captain.Status != "done" || captain.Role != "captain" {
		t.Fatalf("captain = %+v", captain)
	}
	if len(diffArgs) != 0 {
		t.Fatalf("single-private branch_diff output = %q", diffArgs)
	}
	entries, err := env.board.Read(ctx, dto.ID, ReadFilter{})
	if err != nil {
		t.Fatalf("Read board: %v", err)
	}
	report := entries[len(entries)-1]
	if report.Agent != "captain" || report.MentionsJSON != `["major"]` ||
		report.Text != "VERDICT: FAIL — private-2.txt is missing the expected content" {
		t.Fatalf("captain report = %+v", report)
	}
	// The major still consolidates after the captain's fail verdict.
	major := memberByName(t, final, "major")
	if major.Status != "done" {
		t.Fatalf("major = %+v", major)
	}
}

func TestRuntimeCaptainWithoutVerdictLeavesVerdictNull(t *testing.T) {
	llm := newForceFakeLLM(t)
	llm.captainFn = func(_ []agent.Message) []string {
		return llm.textFrames("Could not verify the branches.", llm.captainUsage)
	}
	env := newRuntimeTestEnv(t, llm.baseURL())
	ctx := context.Background()

	dto, err := env.rt.Start(ctx, LaunchInput{WorkspaceID: "ws_1", Goal: "Add retry logic", WorkerCount: 1})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitRun(t, env, dto.ID)

	final, _ := env.rt.Get(ctx, dto.ID)
	if final.Status != "completed" || final.Verdict != nil {
		t.Fatalf("run = %+v, verdict = %v (want completed, nil verdict)", final, final.Verdict)
	}
	if captain := memberByName(t, final, "captain"); captain.Status != "done" {
		t.Fatalf("captain = %+v", captain)
	}
}

func TestRuntimeCaptainFailureIsRecordedNotFatal(t *testing.T) {
	llm := newForceFakeLLM(t)
	// The captain keeps calling read_file on a missing file → doom-loop breaker.
	llm.captainFn = func(_ []agent.Message) []string {
		return llm.toolCallFrames("read_file", `{"path":"missing.txt"}`, llm.captainUsage)
	}
	env := newRuntimeTestEnv(t, llm.baseURL())
	ctx := context.Background()

	dto, err := env.rt.Start(ctx, LaunchInput{WorkspaceID: "ws_1", Goal: "Add retry logic", WorkerCount: 1})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitRun(t, env, dto.ID)

	final, _ := env.rt.Get(ctx, dto.ID)
	if final.Status != "completed" || final.Verdict != nil {
		t.Fatalf("run = %+v (want completed with nil verdict)", final)
	}
	captain := memberByName(t, final, "captain")
	if captain.Status != "failed" || captain.ErrorCode == nil || *captain.ErrorCode != StopDoomLoop {
		t.Fatalf("captain = %+v", captain)
	}
	if major := memberByName(t, final, "major"); major.Status != "done" {
		t.Fatalf("major = %+v", major)
	}
}

func TestRuntimeStopDuringCaptainStopsTheRun(t *testing.T) {
	llm := newForceFakeLLM(t)
	llm.entered = make(chan struct{})
	// Planning + private turns + captain's branch_diff + verify_report succeed;
	// the captain's final call blocks (index 5: major plan 0, private 1-4? no —
	// block on the 7th call so the privates and the captain's first tool calls
	// have already run).
	llm.captainFn = func(msgs []agent.Message) []string {
		last := msgs[len(msgs)-1]
		if last.Role == "user" {
			return llm.toolCallFrames("branch_diff", `{}`, llm.captainUsage)
		}
		if lastToolName(msgs, last.ToolCallID) == "branch_diff" {
			return llm.toolCallFrames("verify_report", `{"verdict":"pass","summary":"ok"}`, llm.captainUsage)
		}
		// Final reply: block until the run is stopped.
		select {
		case <-llm.entered:
		default:
			close(llm.entered)
		}
		time.Sleep(200 * time.Millisecond)
		return llm.textFrames("VERDICT: PASS", llm.captainUsage)
	}
	env := newRuntimeTestEnv(t, llm.baseURL())
	ctx := context.Background()

	dto, err := env.rt.Start(ctx, LaunchInput{WorkspaceID: "ws_1", Goal: "Add retry logic", WorkerCount: 1})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	select {
	case <-llm.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("captain final call never started")
	}
	if !env.rt.Stop(dto.ID) {
		t.Fatal("Stop returned false for an active run")
	}
	waitRun(t, env, dto.ID)

	final, _ := env.rt.Get(ctx, dto.ID)
	if final.Status != "stopped" || final.ErrorCode != nil {
		t.Fatalf("run = %+v", final)
	}
	for _, m := range final.Members {
		if m.Status != "stopped" && m.Status != "done" {
			t.Fatalf("member %s = %q, want stopped or done", m.Name, m.Status)
		}
	}
	if captain := memberByName(t, final, "captain"); captain.Status == "done" {
		t.Fatalf("captain should not finish after Stop: %+v", captain)
	}
}

func (f *forceFakeLLM) modelsUsed() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.modelsSeen...)
}
