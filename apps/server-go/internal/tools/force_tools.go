package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Force tool limits (PRD §5.1 D3/D4).
const (
	// ForceBoardTextMaxChars caps one board message.
	ForceBoardTextMaxChars = 4000
	// ForceBoardReadDefaultLimit is the default number of entries board_read returns.
	ForceBoardReadDefaultLimit = 50
	// ForceBoardReadMaxLimit is the largest page board_read accepts.
	ForceBoardReadMaxLimit = 200
	// ForceBoardReadMaxBytes caps the board_read output sent to the model.
	ForceBoardReadMaxBytes = 50 * 1024
	// ForceWaitDefaultTimeout is how long force_wait blocks when timeout_seconds is omitted.
	ForceWaitDefaultTimeout = 30 * time.Second
	// ForceWaitMaxTimeout is the longest force_wait may block.
	ForceWaitMaxTimeout = 300 * time.Second
	// ForceTaskSummaryMaxChars caps a task_complete summary.
	ForceTaskSummaryMaxChars = 4000
)

// ForceWaitModes are the force_wait wake conditions (PRD §5.1 D3).
var ForceWaitModes = []string{"MENTIONS", "ANYTHING", "WORKING"}

// ForceVerdicts are the verify_report verdicts the captain may record.
var ForceVerdicts = []string{"pass", "fail"}

// ErrNoOpenTasks is returned by a ForceBoardHost when task_claim finds no open
// task to claim.
var ErrNoOpenTasks = errors.New("no open tasks")

// ForceBoardEntry is one board message as the Force tools see it.
type ForceBoardEntry struct {
	ID        string   `json:"id"`
	Seq       int      `json:"seq"`
	Agent     string   `json:"agent"`
	Channel   string   `json:"channel"`
	Mentions  []string `json:"mentions"`
	Text      string   `json:"text"`
	CreatedAt string   `json:"created_at"`
}

// ForceBoardFilter narrows board_read.
type ForceBoardFilter struct {
	// Channel is "" or "ALL" for every channel, or "DEFAULT"/"TOPIC".
	Channel  string
	Agent    string
	SinceSeq int
	Limit    int
}

// ForceMemberInfo is one roster entry returned by force_wait.
type ForceMemberInfo struct {
	Name   string `json:"name"`
	Role   string `json:"role"`
	Status string `json:"status"`
}

// ForceWaitResult is what force_wait woke on.
type ForceWaitResult struct {
	// Wake is MENTIONS, ANYTHING, WORKING, STOPPED or TIMEOUT.
	Wake    string            `json:"wake"`
	Entry   *ForceBoardEntry  `json:"entry,omitempty"`
	Members []ForceMemberInfo `json:"members,omitempty"`
}

// ForceTask is one Force task as the task tools see it.
type ForceTask struct {
	ID                string `json:"id"`
	Title             string `json:"title"`
	Description       string `json:"description"`
	Status            string `json:"status"`
	ClaimedByMemberID string `json:"claimed_by_member_id,omitempty"`
	ResultSummary     string `json:"result_summary,omitempty"`
}

// ForceBoardHost is the Force board surface the Force tools call. The
// internal/force BoardService implements it; tests use an in-memory fake.
//
// It lives here (consumer side) because internal/services imports
// internal/tools, so internal/tools cannot import internal/force.
type ForceBoardHost interface {
	PostBoard(ctx context.Context, runID, agent, channel, text string, mentions []string) (ForceBoardEntry, error)
	ReadBoard(ctx context.Context, runID string, filter ForceBoardFilter) ([]ForceBoardEntry, error)
	WaitBoard(ctx context.Context, runID, member, mode string, timeout time.Duration, sinceSeq int) (ForceWaitResult, error)
	ClaimTask(ctx context.Context, runID, member, taskID string) (ForceTask, error)
	CompleteTask(ctx context.Context, runID, member, taskID, status, summary string) (ForceTask, error)
}

// ForceToolOptions tunes the Force tool bindings.
type ForceToolOptions struct {
	// WaitTimeout is the default force_wait timeout when the model omits
	// timeout_seconds (default ForceWaitDefaultTimeout, capped at ForceWaitMaxTimeout).
	WaitTimeout time.Duration
}

// RegisterForceTools registers board_post, board_read, force_wait, task_claim
// and task_complete bound to one Force run and member (the calling agent's
// board handle). The Force runtime (P5.4) calls this on a per-member registry.
func RegisterForceTools(r *Registry, host ForceBoardHost, runID, member string, opts ForceToolOptions) error {
	if r == nil {
		return errors.New("tools: nil registry")
	}
	if host == nil {
		return errors.New("tools: nil Force board host")
	}
	runID = strings.TrimSpace(runID)
	member = strings.TrimSpace(member)
	if runID == "" || member == "" {
		return errors.New("tools: Force tools need a run id and member name")
	}
	waitTimeout := opts.WaitTimeout
	if waitTimeout <= 0 {
		waitTimeout = ForceWaitDefaultTimeout
	}
	if waitTimeout > ForceWaitMaxTimeout {
		waitTimeout = ForceWaitMaxTimeout
	}
	r.Register(&boardPostTool{host: host, runID: runID, member: member})
	r.Register(&boardReadTool{host: host, runID: runID})
	r.Register(&forceWaitTool{host: host, runID: runID, member: member, waitTimeout: waitTimeout})
	r.Register(&taskClaimTool{host: host, runID: runID, member: member})
	r.Register(&taskCompleteTool{host: host, runID: runID, member: member})
	return nil
}

// CaptainToolOptions tunes the captain (verifier) tool bindings.
type CaptainToolOptions struct {
	// BranchDiff returns the review text for one private (member name, e.g.
	// "private-1") or every private when member is empty.
	BranchDiff func(ctx context.Context, member string) (string, error)
	// Report records the captain's verdict on the run and posts the pass/fail
	// report to the board (mentioning the major).
	Report func(ctx context.Context, verdict, summary string) (string, error)
}

// RegisterCaptainTools registers the captain's (verifier's) Force tools:
// board_post, board_read, branch_diff and verify_report bound to one Force
// run and the captain member. The captain never claims or completes tasks.
func RegisterCaptainTools(r *Registry, host ForceBoardHost, runID, member string, opts CaptainToolOptions) error {
	if r == nil {
		return errors.New("tools: nil registry")
	}
	if host == nil {
		return errors.New("tools: nil Force board host")
	}
	runID = strings.TrimSpace(runID)
	member = strings.TrimSpace(member)
	if runID == "" || member == "" {
		return errors.New("tools: Force tools need a run id and member name")
	}
	r.Register(&boardPostTool{host: host, runID: runID, member: member})
	r.Register(&boardReadTool{host: host, runID: runID})
	r.Register(&branchDiffTool{branchDiff: opts.BranchDiff})
	r.Register(&verifyReportTool{report: opts.Report})
	return nil
}

// ------------------------------------------------------------------ board_post

type boardPostArgs struct {
	Text     string   `json:"text"`
	Channel  string   `json:"channel"`
	Mentions []string `json:"mentions"`
}

type boardPostTool struct {
	host   ForceBoardHost
	runID  string
	member string
}

func (t *boardPostTool) Name() string { return "board_post" }

// Execute posts a message to the shared Force board as the bound member.
func (t *boardPostTool) Execute(ctx context.Context, _ string, rawArgs json.RawMessage) ToolResult {
	var args boardPostArgs
	if err := decodeArgs(rawArgs, &args); err != nil {
		return errorResult(err.Error())
	}
	text := strings.TrimSpace(args.Text)
	if text == "" {
		return errorResult("invalid arguments: text is required")
	}
	if len([]rune(text)) > ForceBoardTextMaxChars {
		return errorResult(fmt.Sprintf("invalid arguments: text must be at most %d characters", ForceBoardTextMaxChars))
	}
	channel := strings.ToUpper(strings.TrimSpace(args.Channel))
	if channel != "" && channel != "ALL" && channel != "DEFAULT" && channel != "TOPIC" {
		return errorResult("invalid arguments: channel must be ALL, DEFAULT or TOPIC")
	}
	entry, err := t.host.PostBoard(ctx, t.runID, t.member, channel, text, args.Mentions)
	if err != nil {
		return errorResult(err.Error())
	}
	out := fmt.Sprintf("posted #%d [%s] %s: %s", entry.Seq, entry.Channel, entry.Agent, entry.Text)
	if len(entry.Mentions) > 0 {
		out += " (mentions: @" + strings.Join(entry.Mentions, ", @") + ")"
	}
	return ToolResult{OK: true, Output: out}
}

// ------------------------------------------------------------------ board_read

type boardReadArgs struct {
	SinceSeq int    `json:"since_seq"`
	Channel  string `json:"channel"`
	Agent    string `json:"agent"`
	Limit    int    `json:"limit"`
}

type boardReadTool struct {
	host  ForceBoardHost
	runID string
}

func (t *boardReadTool) Name() string { return "board_read" }

// Execute returns board entries ordered by seq (optionally filtered).
func (t *boardReadTool) Execute(ctx context.Context, _ string, rawArgs json.RawMessage) ToolResult {
	var args boardReadArgs
	if err := decodeArgs(rawArgs, &args); err != nil {
		return errorResult(err.Error())
	}
	if args.SinceSeq < 0 {
		return errorResult("invalid arguments: since_seq must be >= 0")
	}
	channel := strings.ToUpper(strings.TrimSpace(args.Channel))
	if channel != "" && channel != "ALL" && channel != "DEFAULT" && channel != "TOPIC" {
		return errorResult("invalid arguments: channel must be ALL, DEFAULT or TOPIC")
	}
	limit := args.Limit
	if limit == 0 {
		limit = ForceBoardReadDefaultLimit
	}
	if limit < 1 || limit > ForceBoardReadMaxLimit {
		return errorResult(fmt.Sprintf("invalid arguments: limit must be between 1 and %d", ForceBoardReadMaxLimit))
	}
	entries, err := t.host.ReadBoard(ctx, t.runID, ForceBoardFilter{
		Channel:  channel,
		Agent:    strings.TrimSpace(args.Agent),
		SinceSeq: args.SinceSeq,
		Limit:    limit,
	})
	if err != nil {
		return errorResult(err.Error())
	}
	if len(entries) == 0 {
		return ToolResult{OK: true, Output: "(no board messages)"}
	}
	var b strings.Builder
	truncated := false
	for i, e := range entries {
		line := fmt.Sprintf("#%d [%s] %s: %s", e.Seq, e.Channel, e.Agent, e.Text)
		if i > 0 {
			line = "\n" + line
		}
		if b.Len()+len(line) > ForceBoardReadMaxBytes {
			b.WriteString("\n…[truncated]")
			truncated = true
			break
		}
		b.WriteString(line)
	}
	return ToolResult{OK: true, Output: b.String(), Truncated: truncated}
}

// ------------------------------------------------------------------ force_wait

type forceWaitArgs struct {
	Mode           string `json:"mode"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	SinceSeq       int    `json:"since_seq"`
}

type forceWaitTool struct {
	host        ForceBoardHost
	runID       string
	member      string
	waitTimeout time.Duration
}

func (t *forceWaitTool) Name() string { return "force_wait" }

// Execute blocks until the bound member is woken (MENTIONS / ANYTHING /
// WORKING), the run stops, the timeout elapses or the turn is cancelled.
func (t *forceWaitTool) Execute(ctx context.Context, _ string, rawArgs json.RawMessage) ToolResult {
	var args forceWaitArgs
	if err := decodeArgs(rawArgs, &args); err != nil {
		return errorResult(err.Error())
	}
	mode := strings.ToUpper(strings.TrimSpace(args.Mode))
	if mode == "" {
		return errorResult("invalid arguments: mode is required (MENTIONS, ANYTHING or WORKING)")
	}
	if mode != "MENTIONS" && mode != "ANYTHING" && mode != "WORKING" {
		return errorResult("invalid arguments: mode must be MENTIONS, ANYTHING or WORKING")
	}
	if args.SinceSeq < 0 {
		return errorResult("invalid arguments: since_seq must be >= 0")
	}
	timeout := t.waitTimeout
	if args.TimeoutSeconds != 0 {
		if args.TimeoutSeconds < 0 || time.Duration(args.TimeoutSeconds)*time.Second > ForceWaitMaxTimeout {
			return errorResult(fmt.Sprintf("invalid arguments: timeout_seconds must be between 1 and %d", int(ForceWaitMaxTimeout/time.Second)))
		}
		timeout = time.Duration(args.TimeoutSeconds) * time.Second
	}
	res, err := t.host.WaitBoard(ctx, t.runID, t.member, mode, timeout, args.SinceSeq)
	if err != nil {
		if ctx.Err() != nil {
			return errorResult("force_wait cancelled: " + ctx.Err().Error())
		}
		return errorResult(err.Error())
	}
	switch res.Wake {
	case "MENTIONS", "ANYTHING":
		if res.Entry != nil {
			e := res.Entry
			return ToolResult{OK: true, Output: fmt.Sprintf("woke (%s): #%d [%s] %s: %s", res.Wake, e.Seq, e.Channel, e.Agent, e.Text)}
		}
		return ToolResult{OK: true, Output: "woke (" + res.Wake + ")"}
	case "WORKING":
		parts := make([]string, 0, len(res.Members))
		for _, m := range res.Members {
			parts = append(parts, m.Name+"="+m.Status)
		}
		out := "woke (WORKING)"
		if len(parts) > 0 {
			out += ": " + strings.Join(parts, ", ")
		}
		return ToolResult{OK: true, Output: out}
	case "TIMEOUT":
		return ToolResult{OK: true, Output: fmt.Sprintf("timed out after %s waiting for %s", timeout, mode)}
	case "STOPPED":
		return ToolResult{OK: true, Output: "the Force run stopped while waiting"}
	default:
		return ToolResult{OK: true, Output: "woke (" + res.Wake + ")"}
	}
}

// ------------------------------------------------------------------ task_claim

type taskClaimArgs struct {
	TaskID string `json:"task_id"`
}

type taskClaimTool struct {
	host   ForceBoardHost
	runID  string
	member string
}

func (t *taskClaimTool) Name() string { return "task_claim" }

// Execute claims a specific task, or the oldest open task when task_id is omitted.
func (t *taskClaimTool) Execute(ctx context.Context, _ string, rawArgs json.RawMessage) ToolResult {
	var args taskClaimArgs
	if err := decodeArgs(rawArgs, &args); err != nil {
		return errorResult(err.Error())
	}
	task, err := t.host.ClaimTask(ctx, t.runID, t.member, strings.TrimSpace(args.TaskID))
	if err != nil {
		if errors.Is(err, ErrNoOpenTasks) {
			return errorResult("no open tasks to claim")
		}
		return errorResult(err.Error())
	}
	out := "claimed task " + task.ID + ": " + task.Title
	if desc := strings.TrimSpace(task.Description); desc != "" {
		out += "\n" + desc
	}
	return ToolResult{OK: true, Output: out}
}

// --------------------------------------------------------------- task_complete

type taskCompleteArgs struct {
	TaskID  string `json:"task_id"`
	Status  string `json:"status"`
	Summary string `json:"summary"`
}

type taskCompleteTool struct {
	host   ForceBoardHost
	runID  string
	member string
}

func (t *taskCompleteTool) Name() string { return "task_complete" }

// Execute marks a task the bound member claimed as done (default) or failed.
func (t *taskCompleteTool) Execute(ctx context.Context, _ string, rawArgs json.RawMessage) ToolResult {
	var args taskCompleteArgs
	if err := decodeArgs(rawArgs, &args); err != nil {
		return errorResult(err.Error())
	}
	taskID := strings.TrimSpace(args.TaskID)
	if taskID == "" {
		return errorResult("invalid arguments: task_id is required")
	}
	status := strings.ToLower(strings.TrimSpace(args.Status))
	if status == "" {
		status = "done"
	}
	if status != "done" && status != "failed" {
		return errorResult("invalid arguments: status must be done or failed")
	}
	summary := strings.TrimSpace(args.Summary)
	if len([]rune(summary)) > ForceTaskSummaryMaxChars {
		return errorResult(fmt.Sprintf("invalid arguments: summary must be at most %d characters", ForceTaskSummaryMaxChars))
	}
	task, err := t.host.CompleteTask(ctx, t.runID, t.member, taskID, status, summary)
	if err != nil {
		return errorResult(err.Error())
	}
	return ToolResult{OK: true, Output: "task " + task.ID + " marked " + task.Status}
}

// ------------------------------------------------------------------ branch_diff

type branchDiffArgs struct {
	Member string `json:"member"`
}

type branchDiffTool struct {
	branchDiff func(ctx context.Context, member string) (string, error)
}

func (t *branchDiffTool) Name() string { return "branch_diff" }

// Execute returns the read-only review diff of one private branch, or of
// every private branch when member is omitted.
func (t *branchDiffTool) Execute(ctx context.Context, _ string, rawArgs json.RawMessage) ToolResult {
	var args branchDiffArgs
	if err := decodeArgs(rawArgs, &args); err != nil {
		return errorResult(err.Error())
	}
	if t.branchDiff == nil {
		return errorResult("branch_diff is not available")
	}
	out, err := t.branchDiff(ctx, strings.TrimSpace(args.Member))
	if err != nil {
		return errorResult(err.Error())
	}
	if strings.TrimSpace(out) == "" {
		out = "(no changes in private branches)"
	}
	return ToolResult{OK: true, Output: out}
}

// ------------------------------------------------------------------ verify_report

type verifyReportArgs struct {
	Verdict string `json:"verdict"`
	Summary string `json:"summary"`
}

type verifyReportTool struct {
	report func(ctx context.Context, verdict, summary string) (string, error)
}

func (t *verifyReportTool) Name() string { return "verify_report" }

// Execute records the captain's pass/fail verdict and posts the report to the
// board.
func (t *verifyReportTool) Execute(ctx context.Context, _ string, rawArgs json.RawMessage) ToolResult {
	var args verifyReportArgs
	if err := decodeArgs(rawArgs, &args); err != nil {
		return errorResult(err.Error())
	}
	verdict := strings.ToLower(strings.TrimSpace(args.Verdict))
	if verdict != "pass" && verdict != "fail" {
		return errorResult("invalid arguments: verdict must be pass or fail")
	}
	summary := strings.TrimSpace(args.Summary)
	if summary == "" {
		return errorResult("invalid arguments: summary is required")
	}
	if len([]rune(summary)) > ForceTaskSummaryMaxChars {
		return errorResult(fmt.Sprintf("invalid arguments: summary must be at most %d characters", ForceTaskSummaryMaxChars))
	}
	if t.report == nil {
		return errorResult("verify_report is not available")
	}
	out, err := t.report(ctx, verdict, summary)
	if err != nil {
		return errorResult(err.Error())
	}
	return ToolResult{OK: true, Output: out}
}
