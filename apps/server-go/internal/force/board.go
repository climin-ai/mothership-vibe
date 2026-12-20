package force

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/services"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/tools"
)

const (
	// UserAgent is the board author name for messages sent by the user (API §9.5).
	UserAgent = "user"
	// AllMentions is the @all mention target.
	AllMentions = "all"

	// MaxBoardTextChars caps one board message (matches the Force tool cap).
	MaxBoardTextChars = 4000
	// DefaultBoardReadLimit is the default board page size.
	DefaultBoardReadLimit = 50
	// MaxBoardReadLimit is the largest board page.
	MaxBoardReadLimit = 500

	// MaxTaskTitleChars, MaxTaskDescriptionChars and MaxTaskSummaryChars bound tasks.
	MaxTaskTitleChars       = 200
	MaxTaskDescriptionChars = 4000
	MaxTaskSummaryChars     = 4000

	// DefaultWaitTimeout is how long force_wait blocks by default.
	DefaultWaitTimeout = 30 * time.Second
	// MaxWaitTimeout is the longest force_wait may block.
	MaxWaitTimeout = 300 * time.Second
)

// WaitMode is a force_wait wake condition (PRD §5.1 D3).
type WaitMode string

const (
	// WaitMentions wakes when a message mentions the waiting member or @all.
	WaitMentions WaitMode = "MENTIONS"
	// WaitAnything wakes on any new message from another agent.
	WaitAnything WaitMode = "ANYTHING"
	// WaitWorking wakes when another member is (or becomes) working.
	WaitWorking WaitMode = "WORKING"
)

// Wake reasons returned by Wait.
const (
	WakeMentions = "MENTIONS"
	WakeAnything = "ANYTHING"
	WakeWorking  = "WORKING"
	WakeStopped  = "STOPPED"
	WakeTimeout  = "TIMEOUT"
)

// mentionPattern matches @name tokens that are not part of an email address or
// identifier. The captured name is 1–32 characters of [A-Za-z0-9-].
var mentionPattern = regexp.MustCompile(`(?:^|[^A-Za-z0-9_.-])@([A-Za-z0-9][A-Za-z0-9-]{0,31})`)

// Member is one roster entry mirrored to members.json (PRD §5.1 D3).
type Member struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	Role         string  `json:"role"`
	Status       string  `json:"status"`
	SessionID    string  `json:"session_id,omitempty"`
	BranchName   *string `json:"branch_name"`
	WorktreePath *string `json:"worktree_path"`
	UpdatedAt    string  `json:"updated_at"`
}

// boardLine is one line of board.jsonl (PRD §5.1 D3: {seq, agent, text, time}
// plus the id, channel and mentions the DB row carries).
type boardLine struct {
	Seq      int      `json:"seq"`
	ID       string   `json:"id"`
	Agent    string   `json:"agent"`
	Channel  string   `json:"channel"`
	Mentions []string `json:"mentions"`
	Text     string   `json:"text"`
	Time     string   `json:"time"`
}

// PostInput is one board message.
type PostInput struct {
	RunID   string
	Agent   string // a member name, or "user"
	Channel string // "" → DEFAULT; ALL | DEFAULT | TOPIC
	Text    string
	// Mentions are optional explicit mentions; @name / @all tokens in Text are
	// parsed automatically and merged with them.
	Mentions []string
}

// ReadFilter narrows Read. Channel "" or "ALL" means every channel.
type ReadFilter struct {
	Channel  string
	Agent    string
	SinceSeq int
	Limit    int
}

// WaitResult is what Wait woke on.
type WaitResult struct {
	// Wake is MENTIONS, ANYTHING, WORKING, STOPPED or TIMEOUT.
	Wake    string
	Entry   *db.ForceBoardEntry
	Members []db.ForceMember
}

// TaskInput creates a Force task.
type TaskInput struct {
	RunID       string
	Title       string
	Description string
}

// BoardService owns the shared Force board: the append-only board.jsonl log,
// the members.json roster mirror, the force_board / force_tasks rows and the
// force_wait wake-up registry. The database is the queryable copy; the files
// are mirrors under <VIBE_DATA_DIR>/force/<run_id>/ (docs/DATABASE.md §2.13).
type BoardService struct {
	q       *db.Queries
	dataDir string
	// mu serializes seq assignment, the force_board insert and the board.jsonl
	// append so file order always matches seq order.
	mu sync.Mutex
	// waitMu guards waiters (never held while doing DB or file I/O).
	waitMu  sync.Mutex
	waiters map[string]map[*waiter]struct{}
	// hookMu guards the live-event hooks (called outside every board lock).
	hookMu   sync.RWMutex
	postHook func(runID string, entry db.ForceBoardEntry)
	taskHook func(runID string, task db.ForceTask)
}

// Compile-time check: the board service is the production ForceBoardHost.
var _ tools.ForceBoardHost = (*BoardService)(nil)

// NewBoardService wires the board for the given database and VIBE_DATA_DIR.
func NewBoardService(q *db.Queries, dataDir string) *BoardService {
	return &BoardService{
		q:       q,
		dataDir: dataDir,
		waiters: make(map[string]map[*waiter]struct{}),
	}
}

// SetPostHook registers a callback invoked after every board entry is stored
// (the Force runtime forwards it as a live "board" event). The callback runs
// outside every board lock and may be called from multiple goroutines.
func (s *BoardService) SetPostHook(fn func(runID string, entry db.ForceBoardEntry)) {
	s.hookMu.Lock()
	s.postHook = fn
	s.hookMu.Unlock()
}

// SetTaskHook registers a callback invoked after a task is created, claimed or
// completed (the Force runtime forwards it as a live "task" event).
func (s *BoardService) SetTaskHook(fn func(runID string, task db.ForceTask)) {
	s.hookMu.Lock()
	s.taskHook = fn
	s.hookMu.Unlock()
}

func (s *BoardService) firePost(runID string, entry db.ForceBoardEntry) {
	s.hookMu.RLock()
	fn := s.postHook
	s.hookMu.RUnlock()
	if fn != nil {
		fn(runID, entry)
	}
}

func (s *BoardService) fireTask(runID string, task db.ForceTask) {
	s.hookMu.RLock()
	fn := s.taskHook
	s.hookMu.RUnlock()
	if fn != nil {
		fn(runID, task)
	}
}

// BoardPath returns <VIBE_DATA_DIR>/force/<run_id>/board.jsonl.
func (s *BoardService) BoardPath(runID string) string {
	return filepath.Join(s.RunDir(runID), "board.jsonl")
}

// MembersPath returns <VIBE_DATA_DIR>/force/<run_id>/members.json.
func (s *BoardService) MembersPath(runID string) string {
	return filepath.Join(s.RunDir(runID), "members.json")
}

// RunDir returns <VIBE_DATA_DIR>/force/<run_id>.
func (s *BoardService) RunDir(runID string) string {
	return filepath.Join(s.dataDir, "force", runID)
}

// ------------------------------------------------------------------ mentions

// ParseMentions extracts @name / @all mentions from text, keeping only known
// member names plus "all" (case-insensitive, deduplicated, first-seen order).
func ParseMentions(text string, known []string) []string {
	out := make([]string, 0)
	seen := make(map[string]bool)
	for _, match := range mentionPattern.FindAllStringSubmatch(text, -1) {
		name := strings.ToLower(match[1])
		if seen[name] {
			continue
		}
		if name == AllMentions || containsName(known, name) {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

// resolveMentions merges explicit mentions (validated) with the @name / @all
// tokens parsed from text (lenient: unknown names are ignored).
func resolveMentions(text string, known, explicit []string) ([]string, error) {
	out := make([]string, 0)
	seen := make(map[string]bool)
	add := func(name string) {
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	for _, raw := range explicit {
		name := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "@"))
		name = strings.TrimSpace(name)
		if name == "" {
			return nil, services.ValidationErr("mentions must not contain blank names")
		}
		if name != AllMentions && !containsName(known, name) {
			return nil, services.ValidationErr("unknown mention %q", name)
		}
		add(name)
	}
	for _, name := range ParseMentions(text, known) {
		add(name)
	}
	return out, nil
}

func decodeMentions(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return []string{}
	}
	var mentions []string
	if err := json.Unmarshal([]byte(raw), &mentions); err != nil || mentions == nil {
		return []string{}
	}
	return mentions
}

// ---------------------------------------------------------------------- post

// Post appends one message: it assigns the next monotonic seq for the run,
// inserts the force_board row and appends the JSON line to board.jsonl in the
// same critical section, then wakes matching force_wait waiters.
func (s *BoardService) Post(ctx context.Context, in PostInput) (*db.ForceBoardEntry, error) {
	if err := validateRunID(in.RunID); err != nil {
		return nil, err
	}
	agent := strings.TrimSpace(in.Agent)
	if agent == "" {
		return nil, services.ValidationErr("agent is required")
	}
	text := strings.TrimSpace(in.Text)
	if text == "" {
		return nil, services.ValidationErr("text is required")
	}
	if len([]rune(text)) > MaxBoardTextChars {
		return nil, services.ValidationErr("text must be at most %d characters", MaxBoardTextChars)
	}
	channel := strings.ToUpper(strings.TrimSpace(in.Channel))
	if channel == "" {
		channel = "DEFAULT"
	}
	if !validChannel(channel) {
		return nil, services.ValidationErr("channel must be ALL, DEFAULT or TOPIC")
	}
	members, err := s.q.ListForceMembers(ctx, in.RunID)
	if err != nil {
		return nil, err
	}
	known := memberNames(members)
	if agent != UserAgent && !containsName(known, agent) {
		return nil, services.ValidationErr("unknown board agent %q", agent)
	}
	mentions, err := resolveMentions(text, known, in.Mentions)
	if err != nil {
		return nil, err
	}
	mentionsJSON, err := json.Marshal(mentions)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.q.DB().BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	qtx := s.q.WithTx(tx)
	seq, err := qtx.NextForceBoardSeq(ctx, in.RunID)
	if err != nil {
		return nil, err
	}
	entry := &db.ForceBoardEntry{
		ID:           newForceID("fb"),
		ForceRunID:   in.RunID,
		Seq:          seq,
		Agent:        agent,
		Channel:      channel,
		MentionsJSON: string(mentionsJSON),
		Text:         text,
	}
	if err := qtx.CreateForceBoardEntry(ctx, entry); err != nil {
		return nil, err
	}
	if err := appendBoardLine(s.BoardPath(in.RunID), entry, mentions); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.notifyPost(in.RunID, entry, mentions)
	s.firePost(in.RunID, *entry)
	return entry, nil
}

func appendBoardLine(path string, entry *db.ForceBoardEntry, mentions []string) error {
	if mentions == nil {
		mentions = []string{}
	}
	raw, err := json.Marshal(boardLine{
		Seq:      entry.Seq,
		ID:       entry.ID,
		Agent:    entry.Agent,
		Channel:  entry.Channel,
		Mentions: mentions,
		Text:     entry.Text,
		Time:     entry.CreatedAt,
	})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create board directory: %w", err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open board.jsonl: %w", err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.Write(append(raw, '\n')); err != nil {
		return fmt.Errorf("append board.jsonl: %w", err)
	}
	return f.Sync()
}

// ---------------------------------------------------------------------- read

// Read returns board entries ordered by seq with optional filters.
func (s *BoardService) Read(ctx context.Context, runID string, filter ReadFilter) ([]db.ForceBoardEntry, error) {
	if err := validateRunID(runID); err != nil {
		return nil, err
	}
	channel := strings.ToUpper(strings.TrimSpace(filter.Channel))
	if channel == "ALL" {
		channel = "" // ALL = every channel
	}
	if channel != "" && !validChannel(channel) {
		return nil, services.ValidationErr("channel must be ALL, DEFAULT or TOPIC")
	}
	if filter.SinceSeq < 0 {
		return nil, services.ValidationErr("since_seq must be >= 0")
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = DefaultBoardReadLimit
	}
	if limit > MaxBoardReadLimit {
		limit = MaxBoardReadLimit
	}
	entries, _, err := s.q.ListForceBoardEntries(ctx, runID, db.ForceBoardFilter{
		Channel:  channel,
		Agent:    strings.TrimSpace(filter.Agent),
		SinceSeq: filter.SinceSeq,
	}, db.ListParams{Limit: limit})
	if err != nil {
		return nil, err
	}
	if entries == nil {
		entries = []db.ForceBoardEntry{}
	}
	return entries, nil
}

// ReadPage returns one page of board entries ordered by seq with cursor paging
// (GET /force/{id}/board, docs/API.md §9.9). Channel "" or "ALL" means every
// channel; limit defaults to 100 and must be 1..MaxBoardReadLimit (500).
func (s *BoardService) ReadPage(ctx context.Context, runID string, filter ReadFilter, cursor string) ([]db.ForceBoardEntry, *string, error) {
	if err := validateRunID(runID); err != nil {
		return nil, nil, err
	}
	channel := strings.ToUpper(strings.TrimSpace(filter.Channel))
	if channel == "ALL" {
		channel = ""
	}
	if channel != "" && !validChannel(channel) {
		return nil, nil, services.ValidationErr("channel must be ALL, DEFAULT or TOPIC")
	}
	if filter.SinceSeq < 0 {
		return nil, nil, services.ValidationErr("since_seq must be >= 0")
	}
	limit := filter.Limit
	if limit == 0 {
		limit = 100
	}
	if limit < 1 || limit > MaxBoardReadLimit {
		return nil, nil, services.ValidationErr("limit must be between 1 and %d", MaxBoardReadLimit)
	}
	entries, next, err := s.q.ListForceBoardEntries(ctx, runID, db.ForceBoardFilter{
		Channel:  channel,
		Agent:    strings.TrimSpace(filter.Agent),
		SinceSeq: filter.SinceSeq,
	}, db.ListParams{Limit: limit, Cursor: strings.TrimSpace(cursor)})
	if err != nil {
		if errors.Is(err, db.ErrInvalidCursor) {
			return nil, nil, services.ValidationErr("Invalid cursor")
		}
		return nil, nil, err
	}
	if entries == nil {
		entries = []db.ForceBoardEntry{}
	}
	return entries, next, nil
}

// ---------------------------------------------------------------------- wait

type wakeSignal struct {
	wake  string
	entry *db.ForceBoardEntry
}

type waiter struct {
	member string
	mode   WaitMode
	ch     chan wakeSignal
}

// Wait blocks until the member is woken or ctx/timeout ends.
//
//   - MENTIONS: a board message by another agent mentions the member or @all.
//   - ANYTHING: any board message by another agent.
//   - WORKING: another member is (or becomes) working.
//
// When sinceSeq > 0, events already on the board with seq > sinceSeq are
// checked first so a message posted just before the wait is not missed.
// Own posts never wake the poster.
func (s *BoardService) Wait(ctx context.Context, runID, member string, mode WaitMode, timeout time.Duration, sinceSeq int) (WaitResult, error) {
	if err := validateRunID(runID); err != nil {
		return WaitResult{}, err
	}
	member = strings.TrimSpace(member)
	if member == "" {
		return WaitResult{}, services.ValidationErr("member is required")
	}
	if mode != WaitMentions && mode != WaitAnything && mode != WaitWorking {
		return WaitResult{}, services.ValidationErr("mode must be MENTIONS, ANYTHING or WORKING")
	}
	if sinceSeq < 0 {
		return WaitResult{}, services.ValidationErr("since_seq must be >= 0")
	}
	if timeout <= 0 {
		timeout = DefaultWaitTimeout
	}
	if timeout > MaxWaitTimeout {
		timeout = MaxWaitTimeout
	}
	members, err := s.q.ListForceMembers(ctx, runID)
	if err != nil {
		return WaitResult{}, err
	}
	if !containsName(memberNames(members), member) {
		return WaitResult{}, services.NotFoundErr("member %q is not part of run %s", member, runID)
	}
	if res, ok, err := s.alreadySatisfied(ctx, runID, member, mode, sinceSeq, members); err != nil {
		return WaitResult{}, err
	} else if ok {
		return res, nil
	}

	w := &waiter{member: member, mode: mode, ch: make(chan wakeSignal, 1)}
	s.addWaiter(runID, w)
	defer s.removeWaiter(runID, w)

	// Re-check after registering so a wake-up that raced registration is not lost.
	if res, ok, err := s.alreadySatisfied(ctx, runID, member, mode, sinceSeq, members); err != nil {
		return WaitResult{}, err
	} else if ok {
		return res, nil
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case sig := <-w.ch:
		return WaitResult{Wake: sig.wake, Entry: sig.entry, Members: s.refreshMembers(ctx, runID, members)}, nil
	case <-timer.C:
		return WaitResult{Wake: WakeTimeout, Members: s.refreshMembers(ctx, runID, members)}, nil
	case <-ctx.Done():
		return WaitResult{}, ctx.Err()
	}
}

// alreadySatisfied reports whether the wait condition already holds without
// blocking (another member is working, or — with sinceSeq > 0 — a matching
// message is already on the board).
func (s *BoardService) alreadySatisfied(ctx context.Context, runID, member string, mode WaitMode, sinceSeq int, members []db.ForceMember) (WaitResult, bool, error) {
	if mode == WaitWorking {
		for _, m := range members {
			if m.Name != member && m.Status == "working" {
				return WaitResult{Wake: WakeWorking, Members: members}, true, nil
			}
		}
		return WaitResult{}, false, nil
	}
	if sinceSeq <= 0 {
		return WaitResult{}, false, nil
	}
	entries, _, err := s.q.ListForceBoardEntries(ctx, runID, db.ForceBoardFilter{SinceSeq: sinceSeq}, db.ListParams{Limit: MaxBoardReadLimit})
	if err != nil {
		return WaitResult{}, false, err
	}
	for i := range entries {
		entry := entries[i]
		if entry.Agent == member {
			continue
		}
		switch mode {
		case WaitAnything:
			return WaitResult{Wake: WakeAnything, Entry: &entry, Members: members}, true, nil
		case WaitMentions:
			mentions := decodeMentions(entry.MentionsJSON)
			if containsName(mentions, member) || containsName(mentions, AllMentions) {
				return WaitResult{Wake: WakeMentions, Entry: &entry, Members: members}, true, nil
			}
		}
	}
	return WaitResult{}, false, nil
}

func (s *BoardService) refreshMembers(ctx context.Context, runID string, fallback []db.ForceMember) []db.ForceMember {
	members, err := s.q.ListForceMembers(context.WithoutCancel(ctx), runID)
	if err != nil || members == nil {
		return fallback
	}
	return members
}

func (s *BoardService) addWaiter(runID string, w *waiter) {
	s.waitMu.Lock()
	defer s.waitMu.Unlock()
	set := s.waiters[runID]
	if set == nil {
		set = make(map[*waiter]struct{})
		s.waiters[runID] = set
	}
	set[w] = struct{}{}
}

func (s *BoardService) removeWaiter(runID string, w *waiter) {
	s.waitMu.Lock()
	defer s.waitMu.Unlock()
	set := s.waiters[runID]
	delete(set, w)
	if len(set) == 0 {
		delete(s.waiters, runID)
	}
}

func (s *BoardService) notifyPost(runID string, entry *db.ForceBoardEntry, mentions []string) {
	s.waitMu.Lock()
	targets := make([]*waiter, 0)
	for w := range s.waiters[runID] {
		if w.member == entry.Agent {
			continue // own posts never wake the poster
		}
		switch w.mode {
		case WaitAnything:
			targets = append(targets, w)
		case WaitMentions:
			if containsName(mentions, w.member) || containsName(mentions, AllMentions) {
				targets = append(targets, w)
			}
		}
	}
	s.waitMu.Unlock()
	if len(targets) == 0 {
		return
	}
	snapshot := *entry
	for _, w := range targets {
		select {
		case w.ch <- wakeSignal{wake: string(w.mode), entry: &snapshot}:
		default: // already signalled
		}
	}
}

func (s *BoardService) notifyMemberWorking(runID, memberName string) {
	s.waitMu.Lock()
	targets := make([]*waiter, 0)
	for w := range s.waiters[runID] {
		if w.mode == WaitWorking && w.member != memberName {
			targets = append(targets, w)
		}
	}
	s.waitMu.Unlock()
	for _, w := range targets {
		select {
		case w.ch <- wakeSignal{wake: WakeWorking}:
		default:
		}
	}
}

// CloseRun wakes every waiter of the run with STOPPED (the run finished or was
// stopped). Waiters that register afterwards simply time out.
func (s *BoardService) CloseRun(runID string) {
	s.waitMu.Lock()
	targets := make([]*waiter, 0, len(s.waiters[runID]))
	for w := range s.waiters[runID] {
		targets = append(targets, w)
	}
	s.waitMu.Unlock()
	for _, w := range targets {
		select {
		case w.ch <- wakeSignal{wake: WakeStopped}:
		default:
		}
	}
}

// ------------------------------------------------------------------ members

// SyncMembers writes the members.json roster mirror for a run from force_members
// (atomic: temp file + rename in the run directory).
func (s *BoardService) SyncMembers(ctx context.Context, runID string) error {
	if err := validateRunID(runID); err != nil {
		return err
	}
	members, err := s.q.ListForceMembers(ctx, runID)
	if err != nil {
		return err
	}
	roster := make([]Member, 0, len(members))
	for _, m := range members {
		roster = append(roster, Member{
			ID:           m.ID,
			Name:         m.Name,
			Role:         m.Role,
			Status:       m.Status,
			SessionID:    m.SessionID,
			BranchName:   m.BranchName,
			WorktreePath: m.WorktreePath,
			UpdatedAt:    m.UpdatedAt,
		})
	}
	raw, err := json.MarshalIndent(roster, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	dir := s.RunDir(runID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create run directory: %w", err)
	}
	tmp := filepath.Join(dir, ".members.json.tmp-"+newForceID("tmp"))
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return fmt.Errorf("write members.json: %w", err)
	}
	if err := os.Rename(tmp, s.MembersPath(runID)); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace members.json: %w", err)
	}
	return nil
}

// MemberStatusChanged refreshes members.json and wakes WORKING waiters when a
// member starts working. Call it after updating force_members in the DB.
func (s *BoardService) MemberStatusChanged(ctx context.Context, runID, memberName, status string) error {
	if err := s.SyncMembers(ctx, runID); err != nil {
		return err
	}
	if status == "working" {
		s.notifyMemberWorking(runID, memberName)
	}
	return nil
}

// -------------------------------------------------------------------- tasks

// CreateTask inserts a new open task for the run.
func (s *BoardService) CreateTask(ctx context.Context, in TaskInput) (*db.ForceTask, error) {
	if err := validateRunID(in.RunID); err != nil {
		return nil, err
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return nil, services.ValidationErr("title is required")
	}
	if len([]rune(title)) > MaxTaskTitleChars {
		return nil, services.ValidationErr("title must be at most %d characters", MaxTaskTitleChars)
	}
	description := strings.TrimSpace(in.Description)
	if len([]rune(description)) > MaxTaskDescriptionChars {
		return nil, services.ValidationErr("description must be at most %d characters", MaxTaskDescriptionChars)
	}
	task := &db.ForceTask{
		ID:          newForceID("ft"),
		ForceRunID:  in.RunID,
		Title:       title,
		Description: description,
		Status:      "open",
	}
	if err := s.q.CreateForceTask(ctx, task); err != nil {
		return nil, err
	}
	s.fireTask(in.RunID, *task)
	return task, nil
}

// ListTasks returns the run's tasks in creation order.
func (s *BoardService) ListTasks(ctx context.Context, runID string) ([]db.ForceTask, error) {
	if err := validateRunID(runID); err != nil {
		return nil, err
	}
	tasks, err := s.q.ListForceTasks(ctx, runID)
	if err != nil {
		return nil, err
	}
	if tasks == nil {
		tasks = []db.ForceTask{}
	}
	return tasks, nil
}

// ClaimTask claims taskID for the member, or the oldest open task when taskID
// is empty. A task can be claimed once: a second claim returns a 409 conflict;
// when nothing is open it returns tools.ErrNoOpenTasks.
func (s *BoardService) ClaimTask(ctx context.Context, runID, member, taskID string) (tools.ForceTask, error) {
	if err := validateRunID(runID); err != nil {
		return tools.ForceTask{}, err
	}
	m, err := s.memberByName(ctx, runID, member)
	if err != nil {
		return tools.ForceTask{}, err
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		// Claim the oldest open task. Concurrent workers race for the same
		// oldest row; the loser moves on to the next open task instead of
		// failing, so two workers claiming at once still get distinct tasks.
		tasks, err := s.q.ListForceTasks(ctx, runID)
		if err != nil {
			return tools.ForceTask{}, err
		}
		for _, task := range tasks {
			if task.Status != "open" {
				continue
			}
			claimed, cerr := s.q.ClaimForceTask(ctx, task.ID, m.ID)
			if cerr == nil {
				s.fireTask(runID, *claimed)
				return toToolsTask(claimed), nil
			}
			if errors.Is(cerr, db.ErrConflict) || errors.Is(cerr, db.ErrNotFound) {
				continue // another worker claimed it first
			}
			return tools.ForceTask{}, cerr
		}
		return tools.ForceTask{}, tools.ErrNoOpenTasks
	}
	task, err := s.q.GetForceTask(ctx, taskID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return tools.ForceTask{}, services.NotFoundErr("task %s not found", taskID)
		}
		return tools.ForceTask{}, err
	}
	if task.ForceRunID != runID {
		return tools.ForceTask{}, services.NotFoundErr("task %s not found in this run", taskID)
	}
	claimed, err := s.q.ClaimForceTask(ctx, taskID, m.ID)
	if err != nil {
		switch {
		case errors.Is(err, db.ErrConflict):
			return tools.ForceTask{}, services.ConflictErr("task %s is already claimed or finished", taskID)
		case errors.Is(err, db.ErrNotFound):
			return tools.ForceTask{}, services.NotFoundErr("task %s not found", taskID)
		default:
			return tools.ForceTask{}, err
		}
	}
	s.fireTask(runID, *claimed)
	return toToolsTask(claimed), nil
}

// CompleteTask marks a task claimed by the member as done or failed with an
// optional summary.
func (s *BoardService) CompleteTask(ctx context.Context, runID, member, taskID, status, summary string) (tools.ForceTask, error) {
	if err := validateRunID(runID); err != nil {
		return tools.ForceTask{}, err
	}
	m, err := s.memberByName(ctx, runID, member)
	if err != nil {
		return tools.ForceTask{}, err
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return tools.ForceTask{}, services.ValidationErr("task_id is required")
	}
	status = strings.ToLower(strings.TrimSpace(status))
	if status == "" {
		status = "done"
	}
	if status != "done" && status != "failed" {
		return tools.ForceTask{}, services.ValidationErr("status must be done or failed")
	}
	summary = strings.TrimSpace(summary)
	if len([]rune(summary)) > MaxTaskSummaryChars {
		return tools.ForceTask{}, services.ValidationErr("summary must be at most %d characters", MaxTaskSummaryChars)
	}
	task, err := s.q.GetForceTask(ctx, taskID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return tools.ForceTask{}, services.NotFoundErr("task %s not found", taskID)
		}
		return tools.ForceTask{}, err
	}
	if task.ForceRunID != runID {
		return tools.ForceTask{}, services.NotFoundErr("task %s not found in this run", taskID)
	}
	var summaryPtr *string
	if summary != "" {
		summaryPtr = &summary
	}
	if err := s.q.CompleteForceTask(ctx, taskID, m.ID, status, summaryPtr); err != nil {
		switch {
		case errors.Is(err, db.ErrConflict):
			return tools.ForceTask{}, services.ConflictErr("task %s is not claimed by %s", taskID, member)
		case errors.Is(err, db.ErrNotFound):
			return tools.ForceTask{}, services.NotFoundErr("task %s not found", taskID)
		default:
			return tools.ForceTask{}, err
		}
	}
	updated, err := s.q.GetForceTask(ctx, taskID)
	if err != nil {
		return tools.ForceTask{}, err
	}
	s.fireTask(runID, *updated)
	return toToolsTask(updated), nil
}

// ------------------------------------------------------- tools host wrappers

// PostBoard implements tools.ForceBoardHost.
func (s *BoardService) PostBoard(ctx context.Context, runID, agent, channel, text string, mentions []string) (tools.ForceBoardEntry, error) {
	entry, err := s.Post(ctx, PostInput{RunID: runID, Agent: agent, Channel: channel, Text: text, Mentions: mentions})
	if err != nil {
		return tools.ForceBoardEntry{}, err
	}
	return toToolsEntry(*entry), nil
}

// ReadBoard implements tools.ForceBoardHost.
func (s *BoardService) ReadBoard(ctx context.Context, runID string, filter tools.ForceBoardFilter) ([]tools.ForceBoardEntry, error) {
	entries, err := s.Read(ctx, runID, ReadFilter{
		Channel:  filter.Channel,
		Agent:    filter.Agent,
		SinceSeq: filter.SinceSeq,
		Limit:    filter.Limit,
	})
	if err != nil {
		return nil, err
	}
	out := make([]tools.ForceBoardEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, toToolsEntry(e))
	}
	return out, nil
}

// WaitBoard implements tools.ForceBoardHost.
func (s *BoardService) WaitBoard(ctx context.Context, runID, member, mode string, timeout time.Duration, sinceSeq int) (tools.ForceWaitResult, error) {
	res, err := s.Wait(ctx, runID, member, WaitMode(strings.ToUpper(strings.TrimSpace(mode))), timeout, sinceSeq)
	if err != nil {
		return tools.ForceWaitResult{}, err
	}
	out := tools.ForceWaitResult{Wake: res.Wake}
	if res.Entry != nil {
		entry := toToolsEntry(*res.Entry)
		out.Entry = &entry
	}
	for _, m := range res.Members {
		out.Members = append(out.Members, tools.ForceMemberInfo{Name: m.Name, Role: m.Role, Status: m.Status})
	}
	return out, nil
}

func toToolsEntry(e db.ForceBoardEntry) tools.ForceBoardEntry {
	return tools.ForceBoardEntry{
		ID:        e.ID,
		Seq:       e.Seq,
		Agent:     e.Agent,
		Channel:   e.Channel,
		Mentions:  decodeMentions(e.MentionsJSON),
		Text:      e.Text,
		CreatedAt: e.CreatedAt,
	}
}

func toToolsTask(t *db.ForceTask) tools.ForceTask {
	out := tools.ForceTask{
		ID:          t.ID,
		Title:       t.Title,
		Description: t.Description,
		Status:      t.Status,
	}
	if t.ClaimedByMemberID != nil {
		out.ClaimedByMemberID = *t.ClaimedByMemberID
	}
	if t.ResultSummary != nil {
		out.ResultSummary = *t.ResultSummary
	}
	return out
}

// ------------------------------------------------------------------ helpers

func (s *BoardService) memberByName(ctx context.Context, runID, name string) (*db.ForceMember, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, services.ValidationErr("member is required")
	}
	members, err := s.q.ListForceMembers(ctx, runID)
	if err != nil {
		return nil, err
	}
	for i := range members {
		if members[i].Name == name {
			return &members[i], nil
		}
	}
	return nil, services.NotFoundErr("member %q is not part of run %s", name, runID)
}

func memberNames(members []db.ForceMember) []string {
	names := make([]string, 0, len(members))
	for _, m := range members {
		names = append(names, m.Name)
	}
	return names
}

func containsName(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func validChannel(channel string) bool {
	return channel == "ALL" || channel == "DEFAULT" || channel == "TOPIC"
}

func newForceID(prefix string) string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
	}
	return prefix + "_" + hex.EncodeToString(b[:])
}
