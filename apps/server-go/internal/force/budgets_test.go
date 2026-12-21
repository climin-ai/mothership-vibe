package force

import (
	"errors"
	"testing"
	"time"
)

func TestBudgetsTurnCaps(t *testing.T) {
	b := NewBudgets(2, 60, 1000, nil)
	for i := 0; i < 2; i++ {
		if err := b.AllowWorkerTurn("worker-1"); err != nil {
			t.Fatalf("turn %d: %v", i+1, err)
		}
	}
	if err := b.AllowWorkerTurn("worker-1"); !errors.Is(err, ErrTurnCap) {
		t.Fatalf("third worker-1 turn = %v, want ErrTurnCap", err)
	}
	// Each worker has its own turn budget.
	if err := b.AllowWorkerTurn("worker-2"); err != nil {
		t.Fatalf("worker-2 first turn: %v", err)
	}
	if b.TurnsUsed("worker-1") != 2 || b.TurnsUsed("worker-2") != 1 {
		t.Fatalf("turns = %d/%d", b.TurnsUsed("worker-1"), b.TurnsUsed("worker-2"))
	}

	// The coordinator is bounded by its own cap (MaxCoordinatorTurns).
	for i := 0; i < MaxCoordinatorTurns; i++ {
		if err := b.AllowCoordinatorTurn(); err != nil {
			t.Fatalf("coordinator turn %d: %v", i+1, err)
		}
	}
	if err := b.AllowCoordinatorTurn(); !errors.Is(err, ErrTurnCap) {
		t.Fatalf("coordinator over cap = %v, want ErrTurnCap", err)
	}
	if b.CoordinatorTurnsUsed() != MaxCoordinatorTurns {
		t.Fatalf("coordinator turns = %d", b.CoordinatorTurnsUsed())
	}
}

func TestBudgetsWarningAt80AndHardStopAt100(t *testing.T) {
	var events []BudgetEvent
	b := NewBudgets(20, 60, 1000, func(ev BudgetEvent) { events = append(events, ev) })

	if warn, exceeded := b.AddUsage("worker-1", 700, 0.1); warn || exceeded {
		t.Fatalf("700 tokens: warn=%v exceeded=%v", warn, exceeded)
	}
	if warn, exceeded := b.AddUsage("worker-1", 99, 0.1); warn || exceeded {
		t.Fatalf("799 tokens: warn=%v exceeded=%v", warn, exceeded)
	}
	// 800 = 80% → soft warning, emitted once.
	if warn, exceeded := b.AddUsage("worker-1", 1, 0.1); !warn || exceeded {
		t.Fatalf("800 tokens: warn=%v exceeded=%v", warn, exceeded)
	}
	if len(events) != 1 || !events[0].Warning || events[0].Exceeded || events[0].TokensUsed != 800 || events[0].TokenCeiling != 1000 || events[0].Member != "worker-1" {
		t.Fatalf("warning event = %+v", events)
	}
	// Crossing the warning again does not re-emit.
	if warn, exceeded := b.AddUsage("worker-2", 100, 0.1); warn || exceeded {
		t.Fatalf("900 tokens: warn=%v exceeded=%v", warn, exceeded)
	}
	if len(events) != 1 {
		t.Fatalf("events after 900 tokens = %+v", events)
	}
	// 1000 = 100% → hard stop, emitted once.
	if warn, exceeded := b.AddUsage("worker-2", 100, 0.2); warn || !exceeded {
		t.Fatalf("1000 tokens: warn=%v exceeded=%v", warn, exceeded)
	}
	if len(events) != 2 || !events[1].Exceeded || events[1].TokensUsed != 1000 {
		t.Fatalf("exceeded event = %+v", events)
	}
	if !b.Exceeded() || !errors.Is(b.Check(), ErrTokenCeiling) {
		t.Fatalf("Exceeded=%v Check=%v", b.Exceeded(), b.Check())
	}
	if err := b.AllowWorkerTurn("worker-3"); !errors.Is(err, ErrTokenCeiling) {
		t.Fatalf("AllowWorkerTurn after ceiling = %v", err)
	}
	if err := b.AllowCoordinatorTurn(); !errors.Is(err, ErrTokenCeiling) {
		t.Fatalf("AllowCoordinatorTurn after ceiling = %v", err)
	}
	// Further usage does not emit more events.
	if warn, exceeded := b.AddUsage("worker-1", 500, 0); warn || exceeded {
		t.Fatalf("post-ceiling usage: warn=%v exceeded=%v", warn, exceeded)
	}
	if len(events) != 2 {
		t.Fatalf("events after post-ceiling usage = %+v", events)
	}
	snap := b.Snapshot()
	if snap.TokensUsed != 1500 || snap.TokenCeiling != 1000 || !snap.Exceeded || !snap.Warning || snap.CostUSD < 0.59 || snap.CostUSD > 0.61 {
		t.Fatalf("snapshot = %+v", snap)
	}
}

func TestBudgetsJumpStraightPastCeiling(t *testing.T) {
	var events []BudgetEvent
	b := NewBudgets(20, 60, 1000, func(ev BudgetEvent) { events = append(events, ev) })
	warn, exceeded := b.AddUsage("worker-1", 1200, 0)
	if warn || !exceeded {
		t.Fatalf("jump: warn=%v exceeded=%v", warn, exceeded)
	}
	if len(events) != 1 || !events[0].Exceeded || events[0].Warning {
		t.Fatalf("events = %+v", events)
	}
}

func TestBudgetsUnlimitedTokens(t *testing.T) {
	var events []BudgetEvent
	// Ceiling 0 = unlimited: usage is tracked but never warns or stops.
	b := NewBudgets(20, 60, 0, func(ev BudgetEvent) { events = append(events, ev) })
	if warn, exceeded := b.AddUsage("worker-1", 5_000_000, 1); warn || exceeded {
		t.Fatalf("5M tokens: warn=%v exceeded=%v", warn, exceeded)
	}
	if b.Exceeded() || b.Check() != nil {
		t.Fatalf("unlimited run blocked: Exceeded=%v Check=%v", b.Exceeded(), b.Check())
	}
	if err := b.AllowWorkerTurn("worker-1"); err != nil {
		t.Fatalf("AllowWorkerTurn with unlimited tokens = %v", err)
	}
	if err := b.AllowCoordinatorTurn(); err != nil {
		t.Fatalf("AllowCoordinatorTurn with unlimited tokens = %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("events = %+v, want none", events)
	}
	snap := b.Snapshot()
	if snap.TokensUsed != 5_000_000 || snap.TokenCeiling != 0 || snap.Exceeded || snap.Warning {
		t.Fatalf("snapshot = %+v", snap)
	}
}

func TestBudgetsWallClockAndDefaults(t *testing.T) {
	b := NewBudgets(0, 0, 0, nil)
	// Defaults: 20 turns per worker, 1800 s wall clock, no token ceiling.
	if b.maxTurnsPerWorker != DefaultMaxTurnsPerWorker || b.tokenCeiling != 0 {
		t.Fatalf("defaults = %d turns, %d ceiling", b.maxTurnsPerWorker, b.tokenCeiling)
	}
	if d := time.Until(b.Deadline()); d < 1790*time.Second || d > 1800*time.Second {
		t.Fatalf("default deadline = %s away", d)
	}
	if err := b.Check(); err != nil {
		t.Fatalf("fresh Check = %v", err)
	}

	// Expire the wall clock.
	b.startedAt = time.Now().Add(-1801 * time.Second)
	if err := b.Check(); !errors.Is(err, ErrWallClock) {
		t.Fatalf("expired Check = %v, want ErrWallClock", err)
	}
	if err := b.AllowWorkerTurn("worker-1"); !errors.Is(err, ErrWallClock) {
		t.Fatalf("expired AllowWorkerTurn = %v", err)
	}
	if err := b.AllowCoordinatorTurn(); !errors.Is(err, ErrWallClock) {
		t.Fatalf("expired AllowCoordinatorTurn = %v", err)
	}
	if !b.Deadline().Before(time.Now()) {
		t.Fatalf("deadline %v should be in the past", b.Deadline())
	}
}

func TestDoomLoopBreaker(t *testing.T) {
	if NewDoomLoopBreaker(0).Threshold != 3 {
		t.Fatal("default threshold must be 3")
	}
	b := NewDoomLoopBreaker(3)

	// Two failures are not enough to block.
	for i := 0; i < 2; i++ {
		if blocked, _, tripped := b.BeforeCall("read_file", `{"path":"nope"}`); blocked || tripped {
			t.Fatalf("call %d blocked=%v tripped=%v", i+1, blocked, tripped)
		}
		b.AfterCall("read_file", `{"path":"nope"}`, false)
	}
	if b.Failures() != 2 {
		t.Fatalf("failures = %d", b.Failures())
	}
	// Third identical failure executes; the fourth is blocked.
	b.AfterCall("read_file", `{"path":"nope"}`, false)
	if b.Failures() != 3 {
		t.Fatalf("failures = %d", b.Failures())
	}
	blocked, reason, tripped := b.BeforeCall("read_file", `{"path":"nope"}`)
	if !blocked || tripped || reason == "" {
		t.Fatalf("first block = %v %q %v", blocked, reason, tripped)
	}
	// The blocked call reports failure; repeating it trips the breaker.
	b.AfterCall("read_file", `{"path":"nope"}`, false)
	blocked, _, tripped = b.BeforeCall("read_file", `{"path":"nope"}`)
	if !blocked || !tripped {
		t.Fatalf("second block = %v tripped=%v", blocked, tripped)
	}

	// A different call resets the block streak.
	if blocked, _, tripped := b.BeforeCall("read_file", `{"path":"other"}`); blocked || tripped {
		t.Fatalf("different args blocked=%v tripped=%v", blocked, tripped)
	}
	b.AfterCall("read_file", `{"path":"other"}`, false)
	if b.Failures() != 1 {
		t.Fatalf("failures after new sig = %d", b.Failures())
	}

	// A success resets the failure streak.
	b.AfterCall("read_file", `{"path":"other"}`, true)
	if b.Failures() != 0 {
		t.Fatalf("failures after success = %d", b.Failures())
	}
	if blocked, _, _ := b.BeforeCall("read_file", `{"path":"other"}`); blocked {
		t.Fatal("success must clear the breaker")
	}
	// A different successful call also resets.
	b.AfterCall("read_file", `{"path":"a"}`, false)
	b.AfterCall("list_files", `{}`, true)
	if b.Failures() != 0 {
		t.Fatalf("failures after other success = %d", b.Failures())
	}
}
