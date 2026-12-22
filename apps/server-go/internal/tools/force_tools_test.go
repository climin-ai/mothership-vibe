package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

type fakeForceHost struct {
	postRunID, postAgent, postChannel, postText string
	postMentions                                []string
	postResult                                  ForceBoardEntry
	postErr                                     error

	readRunID  string
	readFilter ForceBoardFilter
	readResult []ForceBoardEntry
	readErr    error

	waitRunID, waitMember, waitMode string
	waitTimeout                     time.Duration
	waitSinceSeq                    int
	waitResult                      ForceWaitResult
	waitErr                         error

	claimRunID, claimMember, claimTaskID string
	claimResult                          ForceTask
	claimErr                             error

	completeRunID, completeMember, completeTaskID, completeStatus, completeSummary string
	completeResult                                                                 ForceTask
	completeErr                                                                    error
}

func (f *fakeForceHost) PostBoard(_ context.Context, runID, agent, channel, text string, mentions []string) (ForceBoardEntry, error) {
	f.postRunID, f.postAgent, f.postChannel, f.postText, f.postMentions = runID, agent, channel, text, mentions
	if f.postErr != nil {
		return ForceBoardEntry{}, f.postErr
	}
	if f.postResult.ID == "" {
		return ForceBoardEntry{ID: "fb_1", Seq: 1, Agent: agent, Channel: "DEFAULT", Text: text, Mentions: mentions}, nil
	}
	return f.postResult, nil
}

func (f *fakeForceHost) ReadBoard(_ context.Context, runID string, filter ForceBoardFilter) ([]ForceBoardEntry, error) {
	f.readRunID, f.readFilter = runID, filter
	return f.readResult, f.readErr
}

func (f *fakeForceHost) WaitBoard(_ context.Context, runID, member, mode string, timeout time.Duration, sinceSeq int) (ForceWaitResult, error) {
	f.waitRunID, f.waitMember, f.waitMode, f.waitTimeout, f.waitSinceSeq = runID, member, mode, timeout, sinceSeq
	return f.waitResult, f.waitErr
}

func (f *fakeForceHost) ClaimTask(_ context.Context, runID, member, taskID string) (ForceTask, error) {
	f.claimRunID, f.claimMember, f.claimTaskID = runID, member, taskID
	return f.claimResult, f.claimErr
}

func (f *fakeForceHost) CompleteTask(_ context.Context, runID, member, taskID, status, summary string) (ForceTask, error) {
	f.completeRunID, f.completeMember, f.completeTaskID, f.completeStatus, f.completeSummary = runID, member, taskID, status, summary
	return f.completeResult, f.completeErr
}

func newForceRegistry(t *testing.T, host ForceBoardHost, opts ForceToolOptions) *Registry {
	t.Helper()
	r := NewRegistry()
	if err := RegisterForceTools(r, host, "fr_1", "worker-1", opts); err != nil {
		t.Fatalf("RegisterForceTools: %v", err)
	}
	return r
}

func TestRegisterForceToolsValidationAndOrder(t *testing.T) {
	host := &fakeForceHost{}
	if err := RegisterForceTools(nil, host, "fr_1", "worker-1", ForceToolOptions{}); err == nil {
		t.Fatal("nil registry must error")
	}
	r := NewRegistry()
	if err := RegisterForceTools(r, nil, "fr_1", "worker-1", ForceToolOptions{}); err == nil {
		t.Fatal("nil host must error")
	}
	for _, tc := range []struct{ runID, member string }{{"", "worker-1"}, {"fr_1", ""}, {"  ", "worker-1"}} {
		if err := RegisterForceTools(r, host, tc.runID, tc.member, ForceToolOptions{}); err == nil {
			t.Fatalf("runID=%q member=%q must error", tc.runID, tc.member)
		}
	}
	fresh := NewRegistry()
	if err := RegisterForceTools(fresh, host, "fr_1", "worker-1", ForceToolOptions{}); err != nil {
		t.Fatalf("RegisterForceTools: %v", err)
	}
	want := []string{"board_post", "board_read", "force_wait", "task_claim", "task_complete"}
	names := fresh.Names()
	// The 7 locked tools + ask_user (8) come first, then the five Force tools.
	if len(names) != 8+len(want) {
		t.Fatalf("names = %v, want 8 (7 locked + ask_user) + %v", names, want)
	}
	for i := range want {
		if names[8+i] != want[i] {
			t.Fatalf("names = %v, want trailing %v", names, want)
		}
	}
	// Registering again replaces in place (no duplicate names).
	if err := RegisterForceTools(fresh, host, "fr_2", "worker-2", ForceToolOptions{}); err != nil {
		t.Fatalf("re-register: %v", err)
	}
	if got := fresh.Names(); len(got) != 8+len(want) {
		t.Fatalf("names after re-register = %v", got)
	}
	// The original locked seven tools are untouched.
	base := NewRegistry()
	for _, name := range want {
		if _, ok := base.Get(name); ok {
			t.Fatalf("base registry must not include Force tool %s", name)
		}
	}
}

func TestBoardPostTool(t *testing.T) {
	host := &fakeForceHost{}
	r := newForceRegistry(t, host, ForceToolOptions{})

	res := r.Execute(context.Background(), "board_post", "", json.RawMessage(`{"text":"  @coordinator hello  ","channel":"topic","mentions":["worker-2"]}`))
	if !res.OK {
		t.Fatalf("board_post = %+v", res)
	}
	if host.postRunID != "fr_1" || host.postAgent != "worker-1" || host.postChannel != "TOPIC" || host.postText != "@coordinator hello" {
		t.Fatalf("host args = %+v", host)
	}
	if len(host.postMentions) != 1 || host.postMentions[0] != "worker-2" {
		t.Fatalf("mentions = %v", host.postMentions)
	}
	if res.Output != "posted #1 [DEFAULT] worker-1: @coordinator hello (mentions: @worker-2)" {
		t.Fatalf("output = %q", res.Output)
	}

	// Without mentions there is no mentions suffix.
	host.postResult = ForceBoardEntry{ID: "fb_2", Seq: 2, Agent: "worker-1", Channel: "ALL", Text: "hi"}
	res = r.Execute(context.Background(), "board_post", "", json.RawMessage(`{"text":"hi","channel":"ALL"}`))
	if !res.OK || res.Output != "posted #2 [ALL] worker-1: hi" {
		t.Fatalf("board_post 2 = %+v", res)
	}

	bad := []struct{ name, args string }{
		{"missing text", `{}`},
		{"blank text", `{"text":"   "}`},
		{"too long", `{"text":"` + strings.Repeat("x", ForceBoardTextMaxChars+1) + `"}`},
		{"bad channel", `{"text":"hi","channel":"SIDEBAR"}`},
		{"unknown field", `{"text":"hi","extra":1}`},
		{"bad json", `{"text":`},
	}
	for _, tc := range bad {
		if res := r.Execute(context.Background(), "board_post", "", json.RawMessage(tc.args)); res.OK {
			t.Fatalf("%s: expected error result, got %+v", tc.name, res)
		}
	}
	host.postErr = errors.New("board unavailable")
	if res := r.Execute(context.Background(), "board_post", "", json.RawMessage(`{"text":"hi"}`)); res.OK || res.Output != "board unavailable" {
		t.Fatalf("host error = %+v", res)
	}
}

func TestBoardReadTool(t *testing.T) {
	host := &fakeForceHost{
		readResult: []ForceBoardEntry{
			{ID: "fb_1", Seq: 1, Agent: "coordinator", Channel: "DEFAULT", Text: "kick off"},
			{ID: "fb_2", Seq: 2, Agent: "worker-2", Channel: "TOPIC", Text: "done with task 1"},
		},
	}
	r := newForceRegistry(t, host, ForceToolOptions{})

	res := r.Execute(context.Background(), "board_read", "", json.RawMessage(`{}`))
	if !res.OK || res.Truncated {
		t.Fatalf("board_read = %+v", res)
	}
	if host.readRunID != "fr_1" || host.readFilter != (ForceBoardFilter{Limit: ForceBoardReadDefaultLimit}) {
		t.Fatalf("host read args = %q %+v", host.readRunID, host.readFilter)
	}
	want := "#1 [DEFAULT] coordinator: kick off\n#2 [TOPIC] worker-2: done with task 1"
	if res.Output != want {
		t.Fatalf("output = %q, want %q", res.Output, want)
	}

	res = r.Execute(context.Background(), "board_read", "", json.RawMessage(`{"since_seq":2,"channel":"all","agent":" worker-2 ","limit":5}`))
	if !res.OK {
		t.Fatalf("board_read filtered = %+v", res)
	}
	if host.readFilter != (ForceBoardFilter{Channel: "ALL", Agent: "worker-2", SinceSeq: 2, Limit: 5}) {
		t.Fatalf("filter = %+v", host.readFilter)
	}

	// Empty board.
	host.readResult = nil
	res = r.Execute(context.Background(), "board_read", "", json.RawMessage(`{}`))
	if !res.OK || res.Output != "(no board messages)" {
		t.Fatalf("empty board_read = %+v", res)
	}

	// Large boards are capped at ForceBoardReadMaxBytes and flagged truncated.
	big := make([]ForceBoardEntry, 0, 30)
	for i := 1; i <= 30; i++ {
		big = append(big, ForceBoardEntry{ID: fmt.Sprintf("fb_%d", i), Seq: i, Agent: "worker-1", Channel: "DEFAULT", Text: strings.Repeat("x", 2000)})
	}
	host.readResult = big
	res = r.Execute(context.Background(), "board_read", "", json.RawMessage(`{"limit":200}`))
	if !res.OK || !res.Truncated || !strings.HasSuffix(res.Output, "\n…[truncated]") || len(res.Output) > ForceBoardReadMaxBytes+len("\n…[truncated]") {
		t.Fatalf("truncated board_read: ok=%v truncated=%v len=%d", res.OK, res.Truncated, len(res.Output))
	}

	bad := []struct{ name, args string }{
		{"bad channel", `{"channel":"SIDEBAR"}`},
		{"negative since_seq", `{"since_seq":-1}`},
		{"limit too high", `{"limit":201}`},
		{"limit negative", `{"limit":-1}`},
		{"unknown field", `{"foo":1}`},
	}
	for _, tc := range bad {
		if res := r.Execute(context.Background(), "board_read", "", json.RawMessage(tc.args)); res.OK {
			t.Fatalf("%s: expected error result, got %+v", tc.name, res)
		}
	}
	host.readErr = errors.New("db down")
	if res := r.Execute(context.Background(), "board_read", "", json.RawMessage(`{}`)); res.OK || res.Output != "db down" {
		t.Fatalf("host error = %+v", res)
	}
}

func TestForceWaitTool(t *testing.T) {
	host := &fakeForceHost{}
	r := newForceRegistry(t, host, ForceToolOptions{WaitTimeout: 2 * time.Second})

	// Default timeout comes from the options; mode is normalised.
	host.waitResult = ForceWaitResult{Wake: "MENTIONS", Entry: &ForceBoardEntry{ID: "fb_3", Seq: 3, Agent: "coordinator", Channel: "DEFAULT", Text: "@worker-1 ping"}}
	res := r.Execute(context.Background(), "force_wait", "", json.RawMessage(`{"mode":"mentions","since_seq":2}`))
	if !res.OK || res.Output != "woke (MENTIONS): #3 [DEFAULT] coordinator: @worker-1 ping" {
		t.Fatalf("force_wait = %+v", res)
	}
	if host.waitRunID != "fr_1" || host.waitMember != "worker-1" || host.waitMode != "MENTIONS" || host.waitTimeout != 2*time.Second || host.waitSinceSeq != 2 {
		t.Fatalf("host wait args = %+v", host)
	}

	// Explicit timeout_seconds overrides the default.
	host.waitResult = ForceWaitResult{Wake: "ANYTHING", Entry: &ForceBoardEntry{Seq: 4, Agent: "worker-2", Channel: "TOPIC", Text: "new msg"}}
	res = r.Execute(context.Background(), "force_wait", "", json.RawMessage(`{"mode":"ANYTHING","timeout_seconds":7}`))
	if !res.OK || host.waitTimeout != 7*time.Second || res.Output != "woke (ANYTHING): #4 [TOPIC] worker-2: new msg" {
		t.Fatalf("force_wait explicit timeout = %+v (timeout %s)", res, host.waitTimeout)
	}

	// WORKING and TIMEOUT / STOPPED outputs.
	host.waitResult = ForceWaitResult{Wake: "WORKING", Members: []ForceMemberInfo{{Name: "worker-2", Status: "working"}, {Name: "coordinator", Status: "waiting"}}}
	res = r.Execute(context.Background(), "force_wait", "", json.RawMessage(`{"mode":"WORKING"}`))
	if !res.OK || res.Output != "woke (WORKING): worker-2=working, coordinator=waiting" {
		t.Fatalf("WORKING output = %q", res.Output)
	}
	host.waitResult = ForceWaitResult{Wake: "TIMEOUT"}
	res = r.Execute(context.Background(), "force_wait", "", json.RawMessage(`{"mode":"MENTIONS","timeout_seconds":1}`))
	if !res.OK || res.Output != "timed out after 1s waiting for MENTIONS" {
		t.Fatalf("TIMEOUT output = %q", res.Output)
	}
	host.waitResult = ForceWaitResult{Wake: "STOPPED"}
	res = r.Execute(context.Background(), "force_wait", "", json.RawMessage(`{"mode":"ANYTHING"}`))
	if !res.OK || res.Output != "the Force run stopped while waiting" {
		t.Fatalf("STOPPED output = %q", res.Output)
	}

	bad := []struct{ name, args string }{
		{"missing mode", `{}`},
		{"bad mode", `{"mode":"SOMETIMES"}`},
		{"timeout too long", `{"mode":"MENTIONS","timeout_seconds":301}`},
		{"timeout negative", `{"mode":"MENTIONS","timeout_seconds":-1}`},
		{"negative since_seq", `{"mode":"MENTIONS","since_seq":-1}`},
		{"unknown field", `{"mode":"MENTIONS","extra":true}`},
	}
	for _, tc := range bad {
		if res := r.Execute(context.Background(), "force_wait", "", json.RawMessage(tc.args)); res.OK {
			t.Fatalf("%s: expected error result, got %+v", tc.name, res)
		}
	}
	host.waitErr = errors.New("run stopped")
	if res := r.Execute(context.Background(), "force_wait", "", json.RawMessage(`{"mode":"MENTIONS"}`)); res.OK || res.Output != "run stopped" {
		t.Fatalf("host error = %+v", res)
	}
	// A cancelled context reports the cancellation.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if res := r.Execute(ctx, "force_wait", "", json.RawMessage(`{"mode":"MENTIONS"}`)); res.OK || !strings.Contains(res.Output, "cancelled") {
		t.Fatalf("cancelled = %+v", res)
	}
}

func TestForceTaskTools(t *testing.T) {
	host := &fakeForceHost{}
	r := newForceRegistry(t, host, ForceToolOptions{})
	ctx := context.Background()

	// task_claim without task_id claims the oldest open task.
	host.claimResult = ForceTask{ID: "ft_1", Title: "Extract retry client", Description: "Move retry logic", Status: "claimed", ClaimedByMemberID: "fm_w1"}
	res := r.Execute(ctx, "task_claim", "", json.RawMessage(`{}`))
	if !res.OK || res.Output != "claimed task ft_1: Extract retry client\nMove retry logic" {
		t.Fatalf("task_claim = %+v", res)
	}
	if host.claimRunID != "fr_1" || host.claimMember != "worker-1" || host.claimTaskID != "" {
		t.Fatalf("claim args = %+v", host)
	}
	// With task_id, and without a description.
	host.claimResult = ForceTask{ID: "ft_2", Title: "Add tests", Status: "claimed"}
	res = r.Execute(ctx, "task_claim", "", json.RawMessage(`{"task_id":" ft_2 "}`))
	if !res.OK || res.Output != "claimed task ft_2: Add tests" || host.claimTaskID != "ft_2" {
		t.Fatalf("task_claim specific = %+v (id %q)", res, host.claimTaskID)
	}
	// No open tasks and other errors.
	host.claimErr = ErrNoOpenTasks
	if res := r.Execute(ctx, "task_claim", "", json.RawMessage(`{}`)); res.OK || res.Output != "no open tasks to claim" {
		t.Fatalf("no open tasks = %+v", res)
	}
	host.claimErr = errors.New("task ft_1 is already claimed or finished")
	if res := r.Execute(ctx, "task_claim", "", json.RawMessage(`{"task_id":"ft_1"}`)); res.OK || res.Output != "task ft_1 is already claimed or finished" {
		t.Fatalf("claim conflict = %+v", res)
	}
	host.claimErr = nil

	// task_complete: default status done, explicit failed, summary trimmed.
	host.completeResult = ForceTask{ID: "ft_1", Status: "done"}
	res = r.Execute(ctx, "task_complete", "", json.RawMessage(`{"task_id":" ft_1 ","summary":"  done  "}`))
	if !res.OK || res.Output != "task ft_1 marked done" {
		t.Fatalf("task_complete = %+v", res)
	}
	if host.completeRunID != "fr_1" || host.completeMember != "worker-1" || host.completeTaskID != "ft_1" || host.completeStatus != "done" || host.completeSummary != "done" {
		t.Fatalf("complete args = %+v", host)
	}
	host.completeResult = ForceTask{ID: "ft_2", Status: "failed"}
	res = r.Execute(ctx, "task_complete", "", json.RawMessage(`{"task_id":"ft_2","status":"FAILED"}`))
	if !res.OK || res.Output != "task ft_2 marked failed" || host.completeStatus != "failed" {
		t.Fatalf("task_complete failed = %+v (status %q)", res, host.completeStatus)
	}

	bad := []struct{ name, args string }{
		{"task_claim unknown field", `{"foo":1}`},
		{"task_complete missing task_id", `{}`},
		{"task_complete blank task_id", `{"task_id":"  "}`},
		{"task_complete bad status", `{"task_id":"ft_1","status":"blocked"}`},
		{"task_complete summary too long", `{"task_id":"ft_1","summary":"` + strings.Repeat("s", ForceTaskSummaryMaxChars+1) + `"}`},
		{"task_complete unknown field", `{"task_id":"ft_1","extra":1}`},
	}
	for _, tc := range bad {
		if res := r.Execute(ctx, tc.name[:strings.Index(tc.name, " ")], "", json.RawMessage(tc.args)); res.OK {
			t.Fatalf("%s: expected error result, got %+v", tc.name, res)
		}
	}
	host.completeErr = errors.New("task ft_1 is not claimed by worker-1")
	if res := r.Execute(ctx, "task_complete", "", json.RawMessage(`{"task_id":"ft_1"}`)); res.OK || res.Output != "task ft_1 is not claimed by worker-1" {
		t.Fatalf("complete error = %+v", res)
	}
}

func TestCaptainTools(t *testing.T) {
	host := &fakeForceHost{}
	if err := RegisterCaptainTools(nil, host, "fr_1", "captain", CaptainToolOptions{}); err == nil {
		t.Fatal("nil registry must error")
	}
	r := NewRegistry()
	if err := RegisterCaptainTools(r, nil, "fr_1", "captain", CaptainToolOptions{}); err == nil {
		t.Fatal("nil host must error")
	}
	for _, tc := range []struct{ runID, member string }{{"", "captain"}, {"fr_1", ""}, {"  ", "captain"}} {
		if err := RegisterCaptainTools(r, host, tc.runID, tc.member, CaptainToolOptions{}); err == nil {
			t.Fatalf("runID=%q member=%q must error", tc.runID, tc.member)
		}
	}

	var diffCalls []string
	var reportCalls [][2]string
	diffErr := error(nil)
	fresh := NewRegistry()
	if err := RegisterCaptainTools(fresh, host, "fr_1", "captain", CaptainToolOptions{
		BranchDiff: func(_ context.Context, member string) (string, error) {
			diffCalls = append(diffCalls, member)
			if diffErr != nil {
				return "", diffErr
			}
			return "private-1 (branch vibe/force-fr_1/private-1): 1 file +1 −0", nil
		},
		Report: func(_ context.Context, verdict, summary string) (string, error) {
			reportCalls = append(reportCalls, [2]string{verdict, summary})
			return "verdict recorded: PASS — posted #1", nil
		},
	}); err != nil {
		t.Fatalf("RegisterCaptainTools: %v", err)
	}
	want := []string{"board_post", "board_read", "branch_diff", "verify_report"}
	names := fresh.Names()
	if len(names) != 8+len(want) {
		t.Fatalf("names = %v, want 8 (7 locked + ask_user) + %v", names, want)
	}
	for i := range want {
		if names[8+i] != want[i] {
			t.Fatalf("names = %v, want trailing %v", names, want)
		}
	}
	for _, absent := range []string{"task_claim", "task_complete", "force_wait"} {
		if _, ok := fresh.Get(absent); ok {
			t.Fatalf("captain registry must not include %s", absent)
		}
	}
	// Re-registering replaces in place.
	rereg := NewRegistry()
	if err := RegisterCaptainTools(rereg, host, "fr_1", "captain", CaptainToolOptions{}); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := RegisterCaptainTools(rereg, host, "fr_2", "captain", CaptainToolOptions{}); err != nil {
		t.Fatalf("re-register: %v", err)
	}
	if got := rereg.Names(); len(got) != 8+len(want) {
		t.Fatalf("names after re-register = %v", got)
	}

	// branch_diff: no member → all privates; member → one; output passes through.
	res := fresh.Execute(context.Background(), "branch_diff", "", json.RawMessage(`{}`))
	if !res.OK || res.Output != "private-1 (branch vibe/force-fr_1/private-1): 1 file +1 −0" {
		t.Fatalf("branch_diff = %+v", res)
	}
	res = fresh.Execute(context.Background(), "branch_diff", "", json.RawMessage(`{"member":" private-2 "}`))
	if !res.OK || len(diffCalls) != 2 || diffCalls[0] != "" || diffCalls[1] != "private-2" {
		t.Fatalf("branch_diff member calls = %v (%+v)", diffCalls, res)
	}
	for _, args := range []string{`{"extra":1}`, `{"member":`} {
		if res := fresh.Execute(context.Background(), "branch_diff", "", json.RawMessage(args)); res.OK {
			t.Fatalf("branch_diff %s: expected error result, got %+v", args, res)
		}
	}
	diffErr = errors.New("unknown private \"private-9\"")
	if res := fresh.Execute(context.Background(), "branch_diff", "", json.RawMessage(`{"member":"private-9"}`)); res.OK || !strings.Contains(res.Output, "unknown private") {
		t.Fatalf("branch_diff error = %+v", res)
	}
	// A nil callback is a clean error result, not a panic.
	noCB := NewRegistry()
	if err := RegisterCaptainTools(noCB, host, "fr_1", "captain", CaptainToolOptions{}); err != nil {
		t.Fatalf("RegisterCaptainTools nil callbacks: %v", err)
	}
	if res := noCB.Execute(context.Background(), "branch_diff", "", json.RawMessage(`{}`)); res.OK || !strings.Contains(res.Output, "not available") {
		t.Fatalf("branch_diff nil callback = %+v", res)
	}
	if res := noCB.Execute(context.Background(), "verify_report", "", json.RawMessage(`{"verdict":"pass","summary":"ok"}`)); res.OK || !strings.Contains(res.Output, "not available") {
		t.Fatalf("verify_report nil callback = %+v", res)
	}

	// verify_report: verdict normalized, summary trimmed, validation errors.
	res = fresh.Execute(context.Background(), "verify_report", "", json.RawMessage(`{"verdict":" PASS ","summary":"  both privates verified  "}`))
	if !res.OK || res.Output != "verdict recorded: PASS — posted #1" {
		t.Fatalf("verify_report = %+v", res)
	}
	if len(reportCalls) != 1 || reportCalls[0] != [2]string{"pass", "both privates verified"} {
		t.Fatalf("report calls = %v", reportCalls)
	}
	res = fresh.Execute(context.Background(), "verify_report", "", json.RawMessage(`{"verdict":"fail","summary":"tests missing"}`))
	if !res.OK || len(reportCalls) != 2 || reportCalls[1] != [2]string{"fail", "tests missing"} {
		t.Fatalf("verify_report fail = %+v (%v)", res, reportCalls)
	}
	bad := []struct{ name, args string }{
		{"missing verdict", `{"summary":"ok"}`},
		{"bad verdict", `{"verdict":"maybe","summary":"ok"}`},
		{"missing summary", `{"verdict":"pass"}`},
		{"blank summary", `{"verdict":"pass","summary":"   "}`},
		{"long summary", `{"verdict":"pass","summary":"` + strings.Repeat("x", ForceTaskSummaryMaxChars+1) + `"}`},
		{"unknown field", `{"verdict":"pass","summary":"ok","extra":1}`},
		{"bad json", `{"verdict":`},
	}
	for _, tc := range bad {
		if res := fresh.Execute(context.Background(), "verify_report", "", json.RawMessage(tc.args)); res.OK {
			t.Fatalf("%s: expected error result, got %+v", tc.name, res)
		}
	}
	if len(reportCalls) != 2 {
		t.Fatalf("invalid verify_report calls must not reach the callback: %v", reportCalls)
	}
}
