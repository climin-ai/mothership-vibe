package force

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

type boardTestEnv struct {
	board   *BoardService
	q       *db.Queries
	dataDir string
	runID   string
}

func newBoardTestEnv(t *testing.T) *boardTestEnv {
	t.Helper()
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
	if err := q.CreateWorkspace(ctx, &db.Workspace{ID: "ws_1", Name: "app", Slug: "app", LocalPath: "/home/u/app"}); err != nil {
		t.Fatalf("workspace: %v", err)
	}
	if err := q.CreateForceRun(ctx, &db.ForceRun{ID: "fr_1", WorkspaceID: "ws_1", Title: "Docs", Goal: "Fix docs"}); err != nil {
		t.Fatalf("force run: %v", err)
	}
	for _, m := range []struct {
		id, session, name, role string
	}{
		{"fm_c", "sess_c", "major", "major"},
		{"fm_cap", "sess_cap", "captain", "captain"},
		{"fm_w1", "sess_w1", "private-1", "private"},
		{"fm_w2", "sess_w2", "private-2", "private"},
	} {
		sess := &db.Session{
			ID: m.session, WorkspaceID: strPtr("ws_1"), Kind: "force", ForceRunID: strPtr("fr_1"),
			ForceRole: strPtr(m.role), ModelID: "m", Mode: "force",
		}
		if m.role == "private" {
			sess.BranchName = strPtr("vibe/force-fr_1/" + m.name)
			sess.WorktreePath = strPtr("/data/force/fr_1/worktrees/" + m.name)
		}
		if err := q.CreateSession(ctx, sess); err != nil {
			t.Fatalf("session %s: %v", m.session, err)
		}
		member := &db.ForceMember{ID: m.id, ForceRunID: "fr_1", SessionID: m.session, Name: m.name, Role: m.role}
		if m.role == "private" {
			member.BranchName = strPtr("vibe/force-fr_1/" + m.name)
			member.WorktreePath = strPtr("/data/force/fr_1/worktrees/" + m.name)
		}
		if err := q.CreateForceMember(ctx, member); err != nil {
			t.Fatalf("member %s: %v", m.id, err)
		}
	}
	dataDir := filepath.Join(t.TempDir(), "data")
	return &boardTestEnv{board: NewBoardService(q, dataDir), q: q, dataDir: dataDir, runID: "fr_1"}
}

func serviceKind(t *testing.T, err error) error {
	t.Helper()
	var svcErr *services.ServiceError
	if !errors.As(err, &svcErr) {
		t.Fatalf("error %v is not a *services.ServiceError", err)
	}
	return svcErr.Kind
}

func readBoardFile(t *testing.T, path string) []boardLine {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	lines := make([]boardLine, 0)
	for _, text := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if text == "" {
			continue
		}
		var line boardLine
		if err := json.Unmarshal([]byte(text), &line); err != nil {
			t.Fatalf("board.jsonl line %q: %v", text, err)
		}
		lines = append(lines, line)
	}
	return lines
}

func TestParseMentions(t *testing.T) {
	known := []string{"major", "private-1", "private-2"}
	cases := []struct {
		text string
		want []string
	}{
		{"@major please review", []string{"major"}},
		{"done, @private-1 and @private-2", []string{"private-1", "private-2"}},
		{"ping @all: standup", []string{"all"}},
		{"email me at foo@private-1.com", []string{}},
		{"@unknown and @private-1", []string{"private-1"}},
		{"@private-1 @private-1 @ALL", []string{"private-1", "all"}},
		{"(@major)", []string{"major"}},
		{"no mentions here", []string{}},
		{"@private-1x is not private-1", []string{}},
	}
	for _, tc := range cases {
		got := ParseMentions(tc.text, known)
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Fatalf("ParseMentions(%q) = %v, want %v", tc.text, got, tc.want)
		}
	}
}

func TestPostAssignsMonotonicSeqAndMirrorsToFile(t *testing.T) {
	env := newBoardTestEnv(t)
	ctx := context.Background()

	first, err := env.board.Post(ctx, PostInput{RunID: env.runID, Agent: "private-1", Text: "starting on the retry client"})
	if err != nil {
		t.Fatalf("Post: %v", err)
	}
	if first.Seq != 1 || first.Channel != "DEFAULT" || first.MentionsJSON != "[]" || !strings.HasPrefix(first.ID, "fb_") {
		t.Fatalf("first entry = %+v", first)
	}
	second, err := env.board.Post(ctx, PostInput{
		RunID: env.runID, Agent: "major", Channel: "TOPIC", Text: "@private-1 focus on the timeout first",
	})
	if err != nil {
		t.Fatalf("Post 2: %v", err)
	}
	if second.Seq != 2 || second.Channel != "TOPIC" || second.MentionsJSON != `["private-1"]` {
		t.Fatalf("second entry = %+v", second)
	}
	third, err := env.board.Post(ctx, PostInput{
		RunID: env.runID, Agent: UserAgent, Channel: "ALL", Text: "status check", Mentions: []string{"@major", "private-2"},
	})
	if err != nil {
		t.Fatalf("Post 3: %v", err)
	}
	if third.Seq != 3 || third.Agent != "user" || third.MentionsJSON != `["major","private-2"]` {
		t.Fatalf("third entry = %+v", third)
	}

	// The board.jsonl log mirrors every post in seq order.
	lines := readBoardFile(t, env.board.BoardPath(env.runID))
	if len(lines) != 3 {
		t.Fatalf("board.jsonl lines = %d, want 3", len(lines))
	}
	for i, line := range lines {
		if line.Seq != i+1 || line.ID == "" || line.Time == "" {
			t.Fatalf("line[%d] = %+v", i, line)
		}
	}
	if lines[0].Agent != "private-1" || lines[0].Channel != "DEFAULT" || lines[0].Text != "starting on the retry client" || len(lines[0].Mentions) != 0 {
		t.Fatalf("line[0] = %+v", lines[0])
	}
	if lines[1].Channel != "TOPIC" || len(lines[1].Mentions) != 1 || lines[1].Mentions[0] != "private-1" {
		t.Fatalf("line[1] = %+v", lines[1])
	}
	if lines[2].Agent != "user" || lines[2].Channel != "ALL" || len(lines[2].Mentions) != 2 {
		t.Fatalf("line[2] = %+v", lines[2])
	}

	// The DB rows are the queryable copy and match the file.
	entries, err := env.board.Read(ctx, env.runID, ReadFilter{})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if len(entries) != 3 || entries[0].Seq != 1 || entries[2].Seq != 3 || entries[2].MentionsJSON != `["major","private-2"]` {
		t.Fatalf("db entries = %+v", entries)
	}
	// File permissions stay private.
	info, err := os.Stat(env.board.BoardPath(env.runID))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("board.jsonl mode = %v, %v", info, err)
	}
}

func TestPostValidatesInput(t *testing.T) {
	env := newBoardTestEnv(t)
	ctx := context.Background()
	bad := []struct {
		name string
		in   PostInput
	}{
		{"blank text", PostInput{RunID: env.runID, Agent: "private-1", Text: "  "}},
		{"text too long", PostInput{RunID: env.runID, Agent: "private-1", Text: strings.Repeat("x", MaxBoardTextChars+1)}},
		{"bad channel", PostInput{RunID: env.runID, Agent: "private-1", Channel: "SIDEBAR", Text: "hi"}},
		{"blank agent", PostInput{RunID: env.runID, Agent: " ", Text: "hi"}},
		{"unknown agent", PostInput{RunID: env.runID, Agent: "private-9", Text: "hi"}},
		{"unknown explicit mention", PostInput{RunID: env.runID, Agent: "private-1", Text: "hi", Mentions: []string{"@private-9"}}},
		{"blank explicit mention", PostInput{RunID: env.runID, Agent: "private-1", Text: "hi", Mentions: []string{" "}}},
		{"bad run id", PostInput{RunID: "../x", Agent: "private-1", Text: "hi"}},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			_, err := env.board.Post(ctx, tc.in)
			if err == nil {
				t.Fatal("expected an error")
			}
			if kind := serviceKind(t, err); kind != services.ErrValidation {
				t.Fatalf("kind = %v, want ErrValidation", kind)
			}
		})
	}
	// Nothing was written by the rejected posts.
	if entries, _ := env.board.Read(ctx, env.runID, ReadFilter{}); len(entries) != 0 {
		t.Fatalf("rejected posts created rows: %+v", entries)
	}
	if _, err := os.Stat(env.board.BoardPath(env.runID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("board.jsonl exists after rejected posts: %v", err)
	}
}

func TestPostConcurrentSeqMonotonic(t *testing.T) {
	env := newBoardTestEnv(t)
	ctx := context.Background()
	const n = 24
	var wg sync.WaitGroup
	results := make([]*db.ForceBoardEntry, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			agent := "private-1"
			if i%2 == 1 {
				agent = "private-2"
			}
			results[i], errs[i] = env.board.Post(ctx, PostInput{
				RunID: env.runID, Agent: agent, Text: "concurrent message",
			})
		}(i)
	}
	wg.Wait()
	seen := make(map[int]bool)
	for i, err := range errs {
		if err != nil {
			t.Fatalf("post %d: %v", i, err)
		}
		if seen[results[i].Seq] {
			t.Fatalf("duplicate seq %d", results[i].Seq)
		}
		seen[results[i].Seq] = true
	}
	for seq := 1; seq <= n; seq++ {
		if !seen[seq] {
			t.Fatalf("seq %d missing from %v", seq, seen)
		}
	}
	// The file has exactly one line per seq, in seq order.
	lines := readBoardFile(t, env.board.BoardPath(env.runID))
	if len(lines) != n {
		t.Fatalf("board.jsonl lines = %d, want %d", len(lines), n)
	}
	for i, line := range lines {
		if line.Seq != i+1 {
			t.Fatalf("line %d has seq %d (file order must match seq order)", i, line.Seq)
		}
	}
}

func TestReadFilters(t *testing.T) {
	env := newBoardTestEnv(t)
	ctx := context.Background()
	posts := []PostInput{
		{RunID: env.runID, Agent: "private-1", Channel: "DEFAULT", Text: "d1"},
		{RunID: env.runID, Agent: "private-2", Channel: "TOPIC", Text: "t2"},
		{RunID: env.runID, Agent: "major", Channel: "ALL", Text: "a3"},
		{RunID: env.runID, Agent: "private-1", Channel: "DEFAULT", Text: "d4"},
	}
	for _, in := range posts {
		if _, err := env.board.Post(ctx, in); err != nil {
			t.Fatalf("post: %v", err)
		}
	}
	seqs := func(entries []db.ForceBoardEntry) []int {
		out := make([]int, 0, len(entries))
		for _, e := range entries {
			out = append(out, e.Seq)
		}
		return out
	}
	cases := []struct {
		name   string
		filter ReadFilter
		want   []int
	}{
		{"all (empty)", ReadFilter{}, []int{1, 2, 3, 4}},
		{"all (ALL)", ReadFilter{Channel: "ALL"}, []int{1, 2, 3, 4}},
		{"default only", ReadFilter{Channel: "DEFAULT"}, []int{1, 4}},
		{"topic only", ReadFilter{Channel: "TOPIC"}, []int{2}},
		{"agent", ReadFilter{Agent: "private-1"}, []int{1, 4}},
		{"since_seq", ReadFilter{SinceSeq: 2}, []int{3, 4}},
		{"channel + since_seq", ReadFilter{Channel: "DEFAULT", SinceSeq: 1}, []int{4}},
		{"limit", ReadFilter{Limit: 2}, []int{1, 2}},
		{"limit + since_seq", ReadFilter{SinceSeq: 1, Limit: 2}, []int{2, 3}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			entries, err := env.board.Read(ctx, env.runID, tc.filter)
			if err != nil {
				t.Fatalf("Read: %v", err)
			}
			got := seqs(entries)
			if len(got) != len(tc.want) {
				t.Fatalf("seqs = %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("seqs = %v, want %v", got, tc.want)
				}
			}
		})
	}
	// Invalid filters.
	if _, err := env.board.Read(ctx, env.runID, ReadFilter{Channel: "SIDEBAR"}); serviceKind(t, err) != services.ErrValidation {
		t.Fatalf("bad channel err = %v", err)
	}
	if _, err := env.board.Read(ctx, env.runID, ReadFilter{SinceSeq: -1}); serviceKind(t, err) != services.ErrValidation {
		t.Fatalf("negative since_seq err = %v", err)
	}
	if _, err := env.board.Read(ctx, "../x", ReadFilter{}); serviceKind(t, err) != services.ErrValidation {
		t.Fatalf("bad run id err = %v", err)
	}
	// Empty board returns an empty slice, not nil.
	if entries, err := env.board.Read(ctx, "fr_empty", ReadFilter{}); err != nil || entries == nil || len(entries) != 0 {
		t.Fatalf("empty board Read = %#v, %v", entries, err)
	}
}

// waitForWaiters blocks until the run has at least n registered waiters so a
// test's post cannot race the waiter's registration.
func waitForWaiters(t *testing.T, board *BoardService, runID string, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		board.waitMu.Lock()
		count := len(board.waiters[runID])
		board.waitMu.Unlock()
		if count >= n {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("waiter did not register within 2s")
}

// startWait runs Wait in a goroutine, waits until the waiter is registered and
// returns a channel with the result.
func startWait(t *testing.T, ctx context.Context, board *BoardService, member string, mode WaitMode, timeout time.Duration, sinceSeq int) <-chan WaitResult {
	t.Helper()
	ch := make(chan WaitResult, 1)
	go func() {
		res, _ := board.Wait(ctx, "fr_1", member, mode, timeout, sinceSeq)
		ch <- res
	}()
	waitForWaiters(t, board, "fr_1", 1)
	return ch
}

func assertBlocked(t *testing.T, ch <-chan WaitResult, why string) {
	t.Helper()
	select {
	case res := <-ch:
		t.Fatalf("waiter woke unexpectedly (%s): %+v", why, res)
	case <-time.After(60 * time.Millisecond):
	}
}

func waitResult(t *testing.T, ch <-chan WaitResult) WaitResult {
	t.Helper()
	select {
	case res := <-ch:
		return res
	case <-time.After(2 * time.Second):
		t.Fatal("waiter did not wake in time")
		return WaitResult{}
	}
}

func TestWaitMentionsWakesOnMentionAndAll(t *testing.T) {
	env := newBoardTestEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// private-1 waits for MENTIONS.
	ch := startWait(t, ctx, env.board, "private-1", WaitMentions, 5*time.Second, 0)
	// A message without a mention does not wake it.
	if _, err := env.board.Post(ctx, PostInput{RunID: env.runID, Agent: "major", Text: "general update"}); err != nil {
		t.Fatalf("post: %v", err)
	}
	assertBlocked(t, ch, "message without mention")
	// A mention of another member does not wake it either.
	if _, err := env.board.Post(ctx, PostInput{RunID: env.runID, Agent: "major", Text: "@private-2 please check"}); err != nil {
		t.Fatalf("post: %v", err)
	}
	assertBlocked(t, ch, "mention of another member")
	// A mention of private-1 wakes it with the triggering entry.
	wakeEntry, err := env.board.Post(ctx, PostInput{RunID: env.runID, Agent: "private-2", Text: "@private-1 can you review the retry client?"})
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	res := waitResult(t, ch)
	if res.Wake != WakeMentions || res.Entry == nil || res.Entry.Seq != wakeEntry.Seq || res.Entry.Agent != "private-2" {
		t.Fatalf("wait result = %+v", res)
	}
	if len(res.Members) != 4 {
		t.Fatalf("members = %+v", res.Members)
	}

	// @all wakes a MENTIONS waiter.
	ch = startWait(t, ctx, env.board, "private-2", WaitMentions, 5*time.Second, 0)
	if _, err := env.board.Post(ctx, PostInput{RunID: env.runID, Agent: "major", Text: "@all standup in 5"}); err != nil {
		t.Fatalf("post: %v", err)
	}
	res = waitResult(t, ch)
	if res.Wake != WakeMentions || res.Entry == nil || !strings.Contains(res.Entry.Text, "@all") {
		t.Fatalf("@all wait result = %+v", res)
	}

	// Own posts never wake the poster, even when they mention themselves.
	ch = startWait(t, ctx, env.board, "private-1", WaitMentions, 5*time.Second, 0)
	if _, err := env.board.Post(ctx, PostInput{RunID: env.runID, Agent: "private-1", Text: "@private-1 note to self"}); err != nil {
		t.Fatalf("post: %v", err)
	}
	assertBlocked(t, ch, "own mention")
	if _, err := env.board.Post(ctx, PostInput{RunID: env.runID, Agent: "major", Text: "@private-1 ping"}); err != nil {
		t.Fatalf("post: %v", err)
	}
	if res = waitResult(t, ch); res.Wake != WakeMentions {
		t.Fatalf("wake after own mention = %+v", res)
	}
}

func TestWaitAnythingWakesOnAnyOtherPost(t *testing.T) {
	env := newBoardTestEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ch := startWait(t, ctx, env.board, "private-2", WaitAnything, 5*time.Second, 0)
	// Own post does not wake.
	if _, err := env.board.Post(ctx, PostInput{RunID: env.runID, Agent: "private-2", Text: "my own note"}); err != nil {
		t.Fatalf("post: %v", err)
	}
	assertBlocked(t, ch, "own post")
	entry, err := env.board.Post(ctx, PostInput{RunID: env.runID, Agent: "private-1", Text: "no mention here"})
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	res := waitResult(t, ch)
	if res.Wake != WakeAnything || res.Entry == nil || res.Entry.Seq != entry.Seq {
		t.Fatalf("wait result = %+v", res)
	}
}

func TestWaitWorkingWakesOnAnotherMemberWorking(t *testing.T) {
	env := newBoardTestEnv(t)
	ctx := context.Background()

	// Nobody is working: private-1 blocks.
	ch := startWait(t, ctx, env.board, "private-1", WaitWorking, 5*time.Second, 0)
	assertBlocked(t, ch, "nobody working")

	// private-1 changing its own status does not wake its own WORKING wait.
	m1, _ := env.q.GetForceMember(ctx, "fm_w1")
	m1.Status = "working"
	if err := env.q.UpdateForceMember(ctx, m1); err != nil {
		t.Fatalf("update member: %v", err)
	}
	if err := env.board.MemberStatusChanged(ctx, env.runID, "private-1", "working"); err != nil {
		t.Fatalf("MemberStatusChanged: %v", err)
	}
	assertBlocked(t, ch, "own status working")

	// Another member becoming working wakes the waiter.
	m2, _ := env.q.GetForceMember(ctx, "fm_w2")
	m2.Status = "working"
	if err := env.q.UpdateForceMember(ctx, m2); err != nil {
		t.Fatalf("update member: %v", err)
	}
	if err := env.board.MemberStatusChanged(ctx, env.runID, "private-2", "working"); err != nil {
		t.Fatalf("MemberStatusChanged: %v", err)
	}
	res := waitResult(t, ch)
	if res.Wake != WakeWorking {
		t.Fatalf("wait result = %+v", res)
	}
	statuses := make(map[string]string)
	for _, m := range res.Members {
		statuses[m.Name] = m.Status
	}
	if statuses["private-2"] != "working" {
		t.Fatalf("members in result = %+v", res.Members)
	}

	// A member already working satisfies WORKING immediately.
	start := time.Now()
	immediate, err := env.board.Wait(ctx, env.runID, "major", WaitWorking, 5*time.Second, 0)
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if immediate.Wake != WakeWorking || time.Since(start) > time.Second {
		t.Fatalf("immediate WORKING = %+v after %s", immediate, time.Since(start))
	}
}

func TestWaitSinceSeqChecksExistingEntries(t *testing.T) {
	env := newBoardTestEnv(t)
	ctx := context.Background()
	if _, err := env.board.Post(ctx, PostInput{RunID: env.runID, Agent: "major", Text: "@private-1 first"}); err != nil {
		t.Fatalf("post: %v", err)
	}
	second, err := env.board.Post(ctx, PostInput{RunID: env.runID, Agent: "major", Text: "@private-1 second"})
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	// A mention after since_seq=1 is already on the board: wake immediately.
	res, err := env.board.Wait(ctx, env.runID, "private-1", WaitMentions, 5*time.Second, 1)
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if res.Wake != WakeMentions || res.Entry == nil || res.Entry.Seq != second.Seq {
		t.Fatalf("since_seq result = %+v", res)
	}
	// Own messages after since_seq do not satisfy ANYTHING.
	if _, err := env.board.Post(ctx, PostInput{RunID: env.runID, Agent: "private-2", Text: "mine"}); err != nil {
		t.Fatalf("post: %v", err)
	}
	res, err = env.board.Wait(ctx, env.runID, "private-2", WaitAnything, 80*time.Millisecond, 2)
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if res.Wake != WakeTimeout {
		t.Fatalf("own-only since_seq = %+v, want TIMEOUT", res)
	}
}

func TestWaitTimeoutStopCancelAndValidation(t *testing.T) {
	env := newBoardTestEnv(t)
	ctx := context.Background()

	// Timeout returns TIMEOUT with the roster.
	res, err := env.board.Wait(ctx, env.runID, "private-1", WaitMentions, 60*time.Millisecond, 0)
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if res.Wake != WakeTimeout || len(res.Members) != 4 || res.Entry != nil {
		t.Fatalf("timeout result = %+v", res)
	}

	// CloseRun wakes waiters with STOPPED.
	ch := startWait(t, ctx, env.board, "private-1", WaitAnything, 5*time.Second, 0)
	assertBlocked(t, ch, "before CloseRun")
	env.board.CloseRun(env.runID)
	if res := waitResult(t, ch); res.Wake != WakeStopped {
		t.Fatalf("CloseRun wake = %+v", res)
	}

	// Cancelling the context aborts the wait.
	cancelCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		_, err := env.board.Wait(cancelCtx, env.runID, "private-1", WaitAnything, 5*time.Second, 0)
		done <- err
	}()
	waitForWaiters(t, env.board, env.runID, 1)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled wait err = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled wait did not return")
	}

	// Validation.
	if _, err := env.board.Wait(ctx, env.runID, "private-9", WaitMentions, time.Second, 0); serviceKind(t, err) != services.ErrNotFound {
		t.Fatalf("unknown member err = %v", err)
	}
	if _, err := env.board.Wait(ctx, env.runID, "private-1", "SOMETIMES", time.Second, 0); serviceKind(t, err) != services.ErrValidation {
		t.Fatalf("bad mode err = %v", err)
	}
	if _, err := env.board.Wait(ctx, env.runID, "", WaitMentions, time.Second, 0); serviceKind(t, err) != services.ErrValidation {
		t.Fatalf("blank member err = %v", err)
	}
	if _, err := env.board.Wait(ctx, env.runID, "private-1", WaitMentions, time.Second, -1); serviceKind(t, err) != services.ErrValidation {
		t.Fatalf("negative since_seq err = %v", err)
	}
}

func TestSyncMembersMirrorAndStatusChange(t *testing.T) {
	env := newBoardTestEnv(t)
	ctx := context.Background()
	if err := env.board.SyncMembers(ctx, env.runID); err != nil {
		t.Fatalf("SyncMembers: %v", err)
	}
	raw, err := os.ReadFile(env.board.MembersPath(env.runID))
	if err != nil {
		t.Fatalf("read members.json: %v", err)
	}
	var roster []Member
	if err := json.Unmarshal(raw, &roster); err != nil {
		t.Fatalf("members.json: %v", err)
	}
	if len(roster) != 4 || roster[0].Name != "major" || roster[1].Name != "captain" || roster[2].Name != "private-1" || roster[3].Name != "private-2" {
		t.Fatalf("roster = %+v", roster)
	}
	if roster[0].Role != "major" || roster[0].BranchName != nil || roster[1].Role != "captain" || roster[1].BranchName != nil || roster[2].Role != "private" ||
		roster[2].BranchName == nil || *roster[2].BranchName != "vibe/force-fr_1/private-1" ||
		roster[2].WorktreePath == nil || roster[0].Status != "idle" || roster[2].SessionID != "sess_w1" {
		t.Fatalf("roster details = %+v", roster)
	}
	info, err := os.Stat(env.board.MembersPath(env.runID))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("members.json mode = %v, %v", info, err)
	}

	// MemberStatusChanged rewrites the mirror and leaves no temp files behind.
	m, _ := env.q.GetForceMember(ctx, "fm_w1")
	m.Status = "working"
	if err := env.q.UpdateForceMember(ctx, m); err != nil {
		t.Fatalf("update member: %v", err)
	}
	if err := env.board.MemberStatusChanged(ctx, env.runID, "private-1", "working"); err != nil {
		t.Fatalf("MemberStatusChanged: %v", err)
	}
	raw, _ = os.ReadFile(env.board.MembersPath(env.runID))
	if err := json.Unmarshal(raw, &roster); err != nil {
		t.Fatalf("members.json: %v", err)
	}
	if roster[2].Status != "working" {
		t.Fatalf("roster[2].Status = %q, want working", roster[2].Status)
	}
	entries, err := os.ReadDir(env.board.RunDir(env.runID))
	if err != nil {
		t.Fatalf("read run dir: %v", err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".members.json.tmp-") {
			t.Fatalf("temp file left behind: %s", entry.Name())
		}
	}
	if err := env.board.SyncMembers(ctx, "../x"); serviceKind(t, err) != services.ErrValidation {
		t.Fatalf("bad run id err = %v", err)
	}
}

func TestTasksClaimOnceAndComplete(t *testing.T) {
	env := newBoardTestEnv(t)
	ctx := context.Background()

	// Create + validation.
	if _, err := env.board.CreateTask(ctx, TaskInput{RunID: env.runID, Title: "  "}); serviceKind(t, err) != services.ErrValidation {
		t.Fatalf("blank title err = %v", err)
	}
	if _, err := env.board.CreateTask(ctx, TaskInput{RunID: env.runID, Title: strings.Repeat("t", MaxTaskTitleChars+1)}); serviceKind(t, err) != services.ErrValidation {
		t.Fatalf("long title err = %v", err)
	}
	if _, err := env.board.CreateTask(ctx, TaskInput{RunID: env.runID, Title: "x", Description: strings.Repeat("d", MaxTaskDescriptionChars+1)}); serviceKind(t, err) != services.ErrValidation {
		t.Fatalf("long description err = %v", err)
	}
	t1, err := env.board.CreateTask(ctx, TaskInput{RunID: env.runID, Title: "Extract retry client", Description: "Move the retry logic into client.go"})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if !strings.HasPrefix(t1.ID, "ft_") || t1.Status != "open" || t1.ForceRunID != env.runID {
		t.Fatalf("task = %+v", t1)
	}
	t2, err := env.board.CreateTask(ctx, TaskInput{RunID: env.runID, Title: "Add retry tests"})
	if err != nil {
		t.Fatalf("CreateTask 2: %v", err)
	}
	tasks, err := env.board.ListTasks(ctx, env.runID)
	if err != nil || len(tasks) != 2 || tasks[0].ID != t1.ID || tasks[1].ID != t2.ID {
		t.Fatalf("ListTasks = %+v, %v", tasks, err)
	}

	// Claim the oldest open task by omitting task_id.
	claimed, err := env.board.ClaimTask(ctx, env.runID, "private-1", "")
	if err != nil {
		t.Fatalf("ClaimTask: %v", err)
	}
	if claimed.ID != t1.ID || claimed.Status != "claimed" || claimed.ClaimedByMemberID != "fm_w1" {
		t.Fatalf("claimed = %+v", claimed)
	}
	// A task is claimable once.
	if _, err := env.board.ClaimTask(ctx, env.runID, "private-2", t1.ID); serviceKind(t, err) != services.ErrConflict {
		t.Fatalf("second claim err = %v, want ErrConflict", err)
	}
	// Claiming a specific open task works.
	claimed2, err := env.board.ClaimTask(ctx, env.runID, "private-2", t2.ID)
	if err != nil || claimed2.ID != t2.ID || claimed2.ClaimedByMemberID != "fm_w2" {
		t.Fatalf("ClaimTask specific = %+v, %v", claimed2, err)
	}
	// No open tasks left.
	if _, err := env.board.ClaimTask(ctx, env.runID, "major", ""); !errors.Is(err, tools.ErrNoOpenTasks) {
		t.Fatalf("no open tasks err = %v, want tools.ErrNoOpenTasks", err)
	}
	// Missing task / task from another run / unknown member.
	if _, err := env.board.ClaimTask(ctx, env.runID, "private-1", "ft_missing"); serviceKind(t, err) != services.ErrNotFound {
		t.Fatalf("missing task err = %v", err)
	}
	if _, err := env.board.ClaimTask(ctx, env.runID, "private-9", ""); serviceKind(t, err) != services.ErrNotFound {
		t.Fatalf("unknown member err = %v", err)
	}
	if err := env.q.CreateForceRun(ctx, &db.ForceRun{ID: "fr_other", WorkspaceID: "ws_1", Title: "Other", Goal: "g"}); err != nil {
		t.Fatalf("other run: %v", err)
	}
	if _, err := env.board.ClaimTask(ctx, "fr_other", "private-1", t1.ID); serviceKind(t, err) != services.ErrNotFound {
		t.Fatalf("cross-run claim err = %v", err)
	}

	// Complete: only the claimer, only valid statuses.
	if _, err := env.board.CompleteTask(ctx, env.runID, "private-2", t1.ID, "done", "not mine"); serviceKind(t, err) != services.ErrConflict {
		t.Fatalf("non-claimer complete err = %v", err)
	}
	if _, err := env.board.CompleteTask(ctx, env.runID, "private-1", t1.ID, "blocked", ""); serviceKind(t, err) != services.ErrValidation {
		t.Fatalf("bad status err = %v", err)
	}
	if _, err := env.board.CompleteTask(ctx, env.runID, "private-1", "", "done", ""); serviceKind(t, err) != services.ErrValidation {
		t.Fatalf("blank task_id err = %v", err)
	}
	if _, err := env.board.CompleteTask(ctx, env.runID, "private-1", "ft_missing", "done", ""); serviceKind(t, err) != services.ErrNotFound {
		t.Fatalf("missing task err = %v", err)
	}
	done, err := env.board.CompleteTask(ctx, env.runID, "private-1", t1.ID, "", "Extracted client.go; tests pass")
	if err != nil {
		t.Fatalf("CompleteTask: %v", err)
	}
	if done.Status != "done" || done.ResultSummary != "Extracted client.go; tests pass" {
		t.Fatalf("completed task = %+v", done)
	}
	failed, err := env.board.CompleteTask(ctx, env.runID, "private-2", t2.ID, "failed", "flaky fixture")
	if err != nil || failed.Status != "failed" || failed.ResultSummary != "flaky fixture" {
		t.Fatalf("failed task = %+v, %v", failed, err)
	}
	// A finished task cannot be completed again or re-claimed.
	if _, err := env.board.CompleteTask(ctx, env.runID, "private-1", t1.ID, "done", ""); serviceKind(t, err) != services.ErrConflict {
		t.Fatalf("re-complete err = %v", err)
	}
	if _, err := env.board.ClaimTask(ctx, env.runID, "private-1", t1.ID); serviceKind(t, err) != services.ErrConflict {
		t.Fatalf("re-claim err = %v", err)
	}
	// The DB reflects the final state.
	stored, err := env.q.GetForceTask(ctx, t1.ID)
	if err != nil || stored.Status != "done" || stored.ResultSummary == nil || *stored.ResultSummary != "Extracted client.go; tests pass" {
		t.Fatalf("stored task = %+v, %v", stored, err)
	}
}

func TestClaimTaskWithoutIDHandlesConcurrentClaims(t *testing.T) {
	env := newBoardTestEnv(t)
	ctx := context.Background()
	for _, title := range []string{"Task A", "Task B"} {
		if _, err := env.board.CreateTask(ctx, TaskInput{RunID: env.runID, Title: title}); err != nil {
			t.Fatalf("CreateTask: %v", err)
		}
	}
	// private-1 and private-2 claim "the oldest open task" at the same moment:
	// both must get a task, and the two tasks must be distinct.
	type result struct {
		task tools.ForceTask
		err  error
	}
	results := make(chan result, 2)
	start := make(chan struct{})
	for _, member := range []string{"private-1", "private-2"} {
		go func(member string) {
			<-start
			task, err := env.board.ClaimTask(ctx, env.runID, member, "")
			results <- result{task: task, err: err}
		}(member)
	}
	close(start)
	seen := map[string]bool{}
	for i := 0; i < 2; i++ {
		r := <-results
		if r.err != nil {
			t.Fatalf("concurrent claim: %v", r.err)
		}
		seen[r.task.ID] = true
	}
	if len(seen) != 2 {
		t.Fatalf("claims = %v, want two distinct tasks", seen)
	}
	// A third claim finds nothing open.
	if _, err := env.board.ClaimTask(ctx, env.runID, "major", ""); !errors.Is(err, tools.ErrNoOpenTasks) {
		t.Fatalf("third claim err = %v, want tools.ErrNoOpenTasks", err)
	}
}

func TestForceToolsThroughRegistry(t *testing.T) {
	env := newBoardTestEnv(t)
	ctx := context.Background()
	registry := tools.NewRegistry()
	if err := tools.RegisterForceTools(registry, env.board, env.runID, "private-1", tools.ForceToolOptions{}); err != nil {
		t.Fatalf("RegisterForceTools: %v", err)
	}
	exec := func(name, args string) tools.ToolResult {
		t.Helper()
		return registry.Execute(ctx, name, "", json.RawMessage(args))
	}

	// board_post → row + board.jsonl, mentions parsed.
	res := exec("board_post", `{"text":"@major starting on the retry client","channel":"DEFAULT"}`)
	if !res.OK || !strings.Contains(res.Output, "posted #1 [DEFAULT] private-1:") || !strings.Contains(res.Output, "@major") {
		t.Fatalf("board_post = %+v", res)
	}
	// board_read sees it.
	res = exec("board_read", `{}`)
	if !res.OK || !strings.Contains(res.Output, "#1 [DEFAULT] private-1: @major starting on the retry client") {
		t.Fatalf("board_read = %+v", res)
	}
	if lines := readBoardFile(t, env.board.BoardPath(env.runID)); len(lines) != 1 || len(lines[0].Mentions) != 1 || lines[0].Mentions[0] != "major" {
		t.Fatalf("board.jsonl = %+v", lines)
	}

	// Tasks through the tools: claim → complete → claim again (no open tasks).
	if _, err := env.board.CreateTask(ctx, TaskInput{RunID: env.runID, Title: "Extract retry client", Description: "Move retry logic"}); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	res = exec("task_claim", `{}`)
	if !res.OK || !strings.Contains(res.Output, "claimed task ft_") || !strings.Contains(res.Output, "Extract retry client") || !strings.Contains(res.Output, "Move retry logic") {
		t.Fatalf("task_claim = %+v", res)
	}
	tasks, _ := env.board.ListTasks(ctx, env.runID)
	taskID := tasks[0].ID
	res = exec("task_complete", `{"task_id":"`+taskID+`","summary":"done"}`)
	if !res.OK || res.Output != "task "+taskID+" marked done" {
		t.Fatalf("task_complete = %+v", res)
	}
	res = exec("task_claim", `{}`)
	if res.OK || !strings.Contains(res.Output, "no open tasks") {
		t.Fatalf("task_claim when empty = %+v", res)
	}

	// force_wait wakes on a mention posted by another member.
	waitDone := make(chan tools.ToolResult, 1)
	go func() { waitDone <- exec("force_wait", `{"mode":"MENTIONS","timeout_seconds":5}`) }()
	waitForWaiters(t, env.board, env.runID, 1)
	if _, err := env.board.Post(ctx, PostInput{RunID: env.runID, Agent: "major", Text: "@private-1 status?"}); err != nil {
		t.Fatalf("post: %v", err)
	}
	select {
	case res = <-waitDone:
		if !res.OK || !strings.Contains(res.Output, "woke (MENTIONS): #2 [DEFAULT] major: @private-1 status?") {
			t.Fatalf("force_wait = %+v", res)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("force_wait did not wake")
	}

	// Bad arguments return error results, never panics.
	for _, tc := range []struct{ name, args string }{
		{"board_post", `{"text":""}`},
		{"board_post", `{"text":"hi","channel":"NOPE"}`},
		{"board_post", `{"text":"hi","extra":1}`},
		{"board_read", `{"channel":"NOPE"}`},
		{"board_read", `{"limit":0.5}`},
		{"force_wait", `{}`},
		{"force_wait", `{"mode":"SOMETIMES"}`},
		{"force_wait", `{"mode":"MENTIONS","timeout_seconds":301}`},
		{"task_claim", `{"unknown":true}`},
		{"task_complete", `{}`},
		{"task_complete", `{"task_id":"ft_x","status":"blocked"}`},
	} {
		if res := exec(tc.name, tc.args); res.OK {
			t.Fatalf("%s %s: expected error result, got %+v", tc.name, tc.args, res)
		}
	}
}
