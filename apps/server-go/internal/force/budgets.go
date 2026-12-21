package force

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

// Stop reasons recorded on force_runs.error_code for stopped runs and passed
// to runControl.stop.
const (
	StopStopped          = "STOPPED"
	StopWallClockTimeout = "WALL_CLOCK_TIMEOUT"
	StopTokenCeiling     = "TOKEN_CEILING"
	StopProviderLimit    = "PROVIDER_LIMIT"
	StopDoomLoop         = "DOOM_LOOP"
	StopTurnCap          = "TURN_CAP"
)

// Budget errors returned by AllowWorkerTurn / AllowCoordinatorTurn / Check.
var (
	// ErrTurnCap is returned when a member has used its allowed turns.
	ErrTurnCap = errors.New("turn cap reached")
	// ErrTokenCeiling is returned once the run's token ceiling has been hit.
	ErrTokenCeiling = errors.New("token ceiling reached")
	// ErrWallClock is returned once the run's wall-clock timeout has passed.
	ErrWallClock = errors.New("wall-clock timeout reached")
)

// BudgetWarningRatio is the share of token_ceiling at which the soft warning is
// emitted when a positive token ceiling is explicitly supplied. The Force
// runtime currently passes 0 (unlimited) and relies on provider account limits
// (PROVIDER_LIMIT).
const BudgetWarningRatio = 0.8

// MaxCoordinatorTurns bounds the coordinator's own turns (planning + summary).
const MaxCoordinatorTurns = 4

// BudgetEvent is one budget notification (docs/API.md §9.4 event: budget).
type BudgetEvent struct {
	Member       string  `json:"member,omitempty"`
	TokensUsed   int     `json:"tokens_used"`
	TokenCeiling int     `json:"token_ceiling"`
	CostUSD      float64 `json:"cost_usd"`
	Warning      bool    `json:"warning"`
	Exceeded     bool    `json:"exceeded,omitempty"`
}

// Budgets enforces one Force run's shared budgets: the per-worker turn cap, the
// major turn cap, the wall-clock timeout and an optional token ceiling
// (unlimited when <= 0, which is the Force runtime default; when > 0, soft
// warning at 80% and hard stop at 100%). It is safe for concurrent use by all
// members of a run.
type Budgets struct {
	mu                sync.Mutex
	maxTurnsPerWorker int
	wallClock         time.Duration
	tokenCeiling      int
	startedAt         time.Time
	turns             map[string]int
	coordinatorTurns  int
	maxCoordTurns     int
	tokensUsed        int
	costUSD           float64
	warned            bool
	exceeded          bool
	onEvent           func(BudgetEvent)
}

// NewBudgets creates the budget tracker for one run. Non-positive turn/wall
// clock values fall back to the documented defaults (20 turns per worker,
// 1800 s wall clock). A token ceiling <= 0 means UNLIMITED — Force runs are
// not token-limited by the app; the provider's own account limits govern, and
// those surface as PROVIDER_LIMIT stop reasons. onEvent (optional) receives
// the warning and exceeded events.
func NewBudgets(maxTurnsPerWorker, wallClockSeconds, tokenCeiling int, onEvent func(BudgetEvent)) *Budgets {
	if maxTurnsPerWorker <= 0 {
		maxTurnsPerWorker = DefaultMaxTurnsPerWorker
	}
	if wallClockSeconds <= 0 {
		wallClockSeconds = 1800
	}
	return &Budgets{
		maxTurnsPerWorker: maxTurnsPerWorker,
		wallClock:         time.Duration(wallClockSeconds) * time.Second,
		tokenCeiling:      tokenCeiling,
		startedAt:         time.Now(),
		turns:             make(map[string]int),
		maxCoordTurns:     MaxCoordinatorTurns,
		onEvent:           onEvent,
	}
}

// AllowWorkerTurn reserves one turn for a worker. It fails with ErrTurnCap
// when the worker has used max_turns_per_worker turns, ErrWallClock when the
// wall-clock timeout has passed and ErrTokenCeiling once the ceiling was hit.
func (b *Budgets) AllowWorkerTurn(member string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.exceeded {
		return ErrTokenCeiling
	}
	if b.wallClockExpiredLocked() {
		return ErrWallClock
	}
	if b.turns[member] >= b.maxTurnsPerWorker {
		return ErrTurnCap
	}
	b.turns[member]++
	return nil
}

// AllowCoordinatorTurn reserves one of the coordinator's own turns (planning
// and the final summary). The major is not bounded by
// max_turns_per_worker, but the wall clock and token ceiling still apply.
func (b *Budgets) AllowCoordinatorTurn() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.exceeded {
		return ErrTokenCeiling
	}
	if b.wallClockExpiredLocked() {
		return ErrWallClock
	}
	if b.coordinatorTurns >= b.maxCoordTurns {
		return ErrTurnCap
	}
	b.coordinatorTurns++
	return nil
}

func (b *Budgets) wallClockExpiredLocked() bool {
	return time.Since(b.startedAt) >= b.wallClock
}

// AddUsage adds a delta of tokens and cost to the run totals. It reports
// whether this delta crossed the 80% soft-warning line (warn) or reached the
// 100% hard-stop ceiling (exceeded), and emits the matching BudgetEvent.
// Without a ceiling it only tracks totals and never reports warn/exceeded.
func (b *Budgets) AddUsage(member string, tokens int, costUSD float64) (warn, exceeded bool) {
	if tokens < 0 {
		tokens = 0
	}
	if costUSD < 0 {
		costUSD = 0
	}
	b.mu.Lock()
	b.tokensUsed += tokens
	b.costUSD += costUSD
	used := b.tokensUsed
	var event *BudgetEvent
	if b.tokenCeiling <= 0 {
		// Unlimited: track totals only.
		b.mu.Unlock()
		return false, false
	}
	if !b.exceeded && used >= b.tokenCeiling {
		b.exceeded = true
		b.warned = true
		exceeded = true
		event = &BudgetEvent{
			Member:       member,
			TokensUsed:   used,
			TokenCeiling: b.tokenCeiling,
			CostUSD:      b.costUSD,
			Exceeded:     true,
		}
	} else if !b.warned && float64(used) >= BudgetWarningRatio*float64(b.tokenCeiling) {
		b.warned = true
		warn = true
		event = &BudgetEvent{
			Member:       member,
			TokensUsed:   used,
			TokenCeiling: b.tokenCeiling,
			CostUSD:      b.costUSD,
			Warning:      true,
		}
	}
	hook := b.onEvent
	b.mu.Unlock()
	if event != nil && hook != nil {
		hook(*event)
	}
	return warn, exceeded
}

// Exceeded reports whether the token ceiling has been hit.
func (b *Budgets) Exceeded() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.exceeded
}

// Check reports the first blocking budget condition: the token ceiling, then
// the wall clock. Nil means the run may continue.
func (b *Budgets) Check() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.exceeded {
		return ErrTokenCeiling
	}
	if b.wallClockExpiredLocked() {
		return ErrWallClock
	}
	return nil
}

// Deadline returns when the wall-clock timeout runs out.
func (b *Budgets) Deadline() time.Time {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.startedAt.Add(b.wallClock)
}

// TurnsUsed returns how many turns member has used (0 for the major).
func (b *Budgets) TurnsUsed(member string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.turns[member]
}

// CoordinatorTurnsUsed returns how many coordinator turns have been used.
func (b *Budgets) CoordinatorTurnsUsed() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.coordinatorTurns
}

// Snapshot returns the current totals.
func (b *Budgets) Snapshot() BudgetEvent {
	b.mu.Lock()
	defer b.mu.Unlock()
	return BudgetEvent{
		TokensUsed:   b.tokensUsed,
		TokenCeiling: b.tokenCeiling,
		CostUSD:      b.costUSD,
		Warning:      b.warned,
		Exceeded:     b.exceeded,
	}
}

// DoomLoopBreaker is the per-agent doom-loop breaker. Consecutive identical
// failing tool calls are blocked (Blocked: "doom_loop") once they reach the
// threshold; when the agent repeats the identical call again after it was
// blocked, the breaker trips and the agent is stopped (PRD §5.1 D6).
type DoomLoopBreaker struct {
	// Threshold is the number of consecutive identical failures that get
	// blocked (default 3).
	Threshold int
	mu        sync.Mutex
	lastSig   string
	failures  int
	blocked   int
}

// NewDoomLoopBreaker returns a breaker with the given threshold (<= 0 uses the
// policy default of 3).
func NewDoomLoopBreaker(threshold int) *DoomLoopBreaker {
	if threshold <= 0 {
		threshold = 3
	}
	return &DoomLoopBreaker{Threshold: threshold}
}

func doomSig(tool, args string) string { return tool + "\x00" + args }

// BeforeCall is consulted before a tool call executes. blocked is true when
// the identical call already failed Threshold times; tripped is true when the
// agent issued the identical call again after it was already blocked.
func (b *DoomLoopBreaker) BeforeCall(tool, args string) (blocked bool, reason string, tripped bool) {
	sig := doomSig(tool, args)
	b.mu.Lock()
	defer b.mu.Unlock()
	if sig != b.lastSig {
		// A different call starts a fresh streak.
		b.failures = 0
		b.blocked = 0
	}
	if b.failures < b.Threshold {
		return false, "", false
	}
	b.blocked++
	if b.blocked >= 2 {
		return true, fmt.Sprintf("doom loop: %s keeps failing with identical arguments (%d times) — stopping this agent", tool, b.failures), true
	}
	return true, fmt.Sprintf("doom loop: %s failed %d times with identical arguments — change the approach or ask the major", tool, b.failures), false
}

// AfterCall records the outcome of a tool call.
func (b *DoomLoopBreaker) AfterCall(tool, args string, ok bool) {
	sig := doomSig(tool, args)
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case sig != b.lastSig:
		b.lastSig = sig
		b.blocked = 0
		if ok {
			b.failures = 0
		} else {
			b.failures = 1
		}
	case ok:
		b.failures = 0
		b.blocked = 0
	default:
		b.failures++
	}
}

// Failures returns the current consecutive-failure count (tests/diagnostics).
func (b *DoomLoopBreaker) Failures() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.failures
}
