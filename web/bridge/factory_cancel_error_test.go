package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

// errCancelUnknownAgent is the failure the fleet answered when the item's worker
// was already gone: the cancellation was asked for and the destination did not
// know the agent it named.
var errCancelUnknownAgent = errors.New("runtime unavailable: bridge: unknown agent")

// cancelRefusingEffects is the controller's effects double for a cancellation
// the destination does not acknowledge: every item observes the one merged
// delivery pull request the test built, and every cancel fails the way strix's
// did after the pull request merged and the pass went on to cancel its workers.
type cancelRefusingEffects struct {
	*loopEffects
	mu       sync.Mutex
	canceled []string
}

func (f *cancelRefusingEffects) Cancel(_ context.Context, item FactoryItem) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.canceled = append(f.canceled, item.ID)
	return errCancelUnknownAgent
}

func (f *cancelRefusingEffects) cancels() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.canceled...)
}

// stoppingAfterMerge journals one item whose delivery pull request merged while
// a worker is still live: the closure pass records the merge and leaves the
// item stopping, which is the state whose cancellation failed on strix.
func stoppingAfterMerge(t *testing.T, s *FactoryStore, now time.Time, requestID string) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID, req.Title = requestID, "stopping after merge"
	req.Config.TargetBranch = "main"
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s.Update(created.ID, requestID+"-checking", created.Version, json.RawMessage(`{"checking":true}`), func(dst *FactoryItem) error {
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		dst.State = "checking"
		dst.Branch = "marshal/factory/" + created.ID
		dst.PRs = []FactoryPR{{Number: 1, NodeID: "node", HeadRef: dst.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "head", BaseSHA: "base"}}
		dst.Effects = []FactoryEffect{{ID: "park", Kind: "park", WorkerRole: "implementer", Status: "completed"}}
		// The person recorded the completion, so the merge has nothing left for
		// them to decide: the closure closes the run rather than asking, and the
		// worker that is not parked leaves the item stopping.
		dst.Completion = &FactoryCompletion{Status: "complete"}
		dst.Workers = []FactoryWorker{{AgentID: created.ID + "-implementer", SessionID: "session", Role: "implementer"}}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// TestAFailedCancelDoesNotWedgeThePass covers the pass whose cancellation of a
// stopping item's worker failed after the delivery pull request merged.
//
// A cancellation the item's destination did not acknowledge is that item's
// trouble: it is journalled against the item, the cancel's own error is the one
// logged, the stop settles from the next observation, and the rest of the
// factory is still visited. The pass returns — on `main` it never did: the
// journalling overwrote the cancel's error with its own nil result, the log
// call panicked on that nil error while holding obsMu, and the deferred
// clean-up of the pass blocked on the same lock for as long as the process
// lived.
func TestAFailedCancelDoesNotWedgeThePass(t *testing.T) {
	now := time.Date(2026, 12, 17, 7, 38, 15, 0, time.UTC)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	first := stoppingAfterMerge(t, s, now, "merge-1")
	next := stoppingAfterMerge(t, s, now, "merge-2")
	merged := first.PRs[0]
	merged.State = "merged"
	effects := &cancelRefusingEffects{loopEffects: &loopEffects{
		store:       s,
		observation: FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, ObservedAt: now, PR: &merged},
	}}
	c := NewFactoryController(s, effects, func() time.Time { return now })
	c.admitAfterRecovery()

	// The pass runs on its own so a pass that never returns fails the test
	// instead of hanging it.
	done := make(chan error, 1)
	go func() { done <- c.tick(context.Background()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the pass reported the item's cancellation as its own: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the pass never returned after a cancel failed: the factory is wedged")
	}

	// Every stopping item was cancelled once and its failure journalled against
	// it: the item beside the one whose cancel failed was still visited.
	// The store lists by id rather than by creation, so the two are counted as
	// a set.
	if got := effects.cancels(); len(got) != 2 ||
		!((got[0] == first.ID && got[1] == next.ID) || (got[0] == next.ID && got[1] == first.ID)) {
		t.Fatalf("cancellations = %v, want one for %s and one for %s", got, first.ID, next.ID)
	}
	for _, id := range []string{first.ID, next.ID} {
		saved := currentItem(t, s, id)
		message, ok := factoryEventMessage(saved, "cancel_uncertain")
		if !ok || !strings.Contains(message, errCancelUnknownAgent.Error()) {
			t.Fatalf("item %s cancel failure = %q/%v, want the cancel's own error journalled", id, message, ok)
		}
		if saved.State != "stopping" {
			t.Fatalf("item %s state = %s, want the stop to settle from the next observation", id, saved.State)
		}
	}
	// The lock the log call held is free: a health read is one of the readers
	// that waited behind it for five and a half hours.
	health := make(chan FactoryHealth, 1)
	go func() { health <- c.Health() }()
	select {
	case <-health:
	case <-time.After(10 * time.Second):
		t.Fatal("a health read blocked on the observation lock the cancelled pass held")
	}
}

// panicOnceEffects makes the first observation panic — a defect inside a pass —
// and counts every observation, so a test can see the panic end that pass and
// the next one read the factory again.
type panicOnceEffects struct {
	*loopEffects
	mu       sync.Mutex
	panicked bool
	observes int
}

func (f *panicOnceEffects) Observe(ctx context.Context, i FactoryItem) (FactoryObservation, error) {
	f.mu.Lock()
	f.observes++
	doPanic := !f.panicked
	f.panicked = true
	f.mu.Unlock()
	if doPanic {
		panic("a defect inside the pass")
	}
	return f.loopEffects.Observe(ctx, i)
}

func (f *panicOnceEffects) observed() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.observes
}

// TestAPanickingPassDoesNotFreezeTheFactory covers a panic raised inside a
// pass over the host's items.
//
// The panic ends that pass and not the factory: it is logged with the stack of
// the goroutine that panicked, it counts as the pass's failure in health, the
// pass is no longer reported as in progress, and the next pass starts on the
// loop's own schedule. Nothing restarts Run, so a pass left panicking would
// freeze every item for as long as the daemon lived.
func TestAPanickingPassDoesNotFreezeTheFactory(t *testing.T) {
	sink := &syncBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(sink, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	clock := newResilienceClock()
	item := stoppingAfterMerge(t, s, clock.now(), "panic-1")
	merged := item.PRs[0]
	merged.State = "merged"
	effects := &panicOnceEffects{loopEffects: &loopEffects{
		store:       s,
		observation: FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, ObservedAt: clock.now(), PR: &merged},
	}}
	c := NewFactoryController(s, effects, clock.now)
	// The loop is woken rather than timed out, so the test decides when the
	// next pass may run.
	c.after = func(time.Duration) <-chan time.Time { return make(chan time.Time) }
	defer c.Quiesce()
	c.admitAfterRecovery()
	// Admitting wakes the loop, and that wake would run the next pass at once:
	// the test takes it back, so the count of the panicking pass can be read
	// before the pass behind it succeeds.
	select {
	case <-c.wake:
	default:
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()

	// The first pass panics inside its tick, and the loop counts it as the
	// pass's failure rather than dying on it.
	eventually(t, "the panicking pass to be counted as a failure", func() bool {
		h := c.Health()
		return h.Failures == 1 && strings.Contains(h.LastError, "a defect inside the pass")
	})
	h := c.Health()
	if h.Scheduler != factorySchedulerRunning {
		t.Fatalf("scheduler = %q after a panicking pass, want %q", h.Scheduler, factorySchedulerRunning)
	}
	if h.LastErrorAt.IsZero() {
		t.Fatal("the panicking pass was counted with no failure time")
	}
	if h.PassStartedAt != nil {
		t.Fatalf("the panicked pass is still reported in progress, started %s", *h.PassStartedAt)
	}
	logged := sink.String()
	for _, want := range []string{"factory pass panicked", "a defect inside the pass", "goroutine "} {
		if !strings.Contains(logged, want) {
			t.Fatalf("the panic was not logged with its stack, missing %q:\n%s", want, logged)
		}
	}

	// The next pass starts on the loop's own schedule: it reads the factory
	// again, and it is a good pass.
	observes := effects.observed()
	c.Wake()
	eventually(t, "the next pass to read the factory", func() bool { return effects.observed() > observes })
	eventually(t, "the next pass to finish well", func() bool {
		h := c.Health()
		return h.Failures == 0 && !h.LastPassAt.IsZero()
	})
	select {
	case err := <-done:
		t.Fatalf("the run loop returned after a panicked pass: %v", err)
	default:
	}
	// The item it was holding is scheduled by that next pass: the pass that
	// panicked journalled nothing before it unwound, so the merge is the next
	// pass's to journal.
	saved := currentItem(t, s, item.ID)
	if len(saved.PRs) == 0 || saved.PRs[0].State != "merged" {
		t.Fatalf("item pull request = %+v after the next pass, want the merge journalled", saved.PRs)
	}
}

// TestAStuckPassIsShownInHealth covers the pass that stays blocked past a pass
// should take.
//
// The warning about it also marks the health block: a failure counted, when,
// and in words that say the pass has not returned, so a Studio reading health
// shows the scheduler is stuck rather than running. The pass record keeps
// saying when it began, which is what the Studio's own stuck row reads.
func TestAStuckPassIsShownInHealth(t *testing.T) {
	sink := &syncBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(sink, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	clock := newResilienceClock()
	c := NewFactoryController(s, &loopEffects{store: s}, clock.now)
	// The watchdog's own wait is what the test drives; no pass runs here, so
	// the run loop never reads the after seam.
	wake := make(chan time.Time, 4)
	c.passWatchAfter = func(time.Duration) <-chan time.Time { return wake }

	end := c.beginPass()
	defer end()
	started := clock.now()
	c.notePassWork("item alpha")
	clock.advance(factoryPassStuckAfter + time.Minute)
	wake <- clock.now()
	eventually(t, "the stuck pass to be logged", func() bool {
		return strings.Contains(sink.String(), "still running")
	})

	h := c.Health()
	if h.Failures < 1 {
		t.Fatalf("health failures = %d while a pass is stuck, want one counted", h.Failures)
	}
	if !h.LastErrorAt.Equal(clock.now()) {
		t.Fatalf("health last error at = %s, want the warning's %s", h.LastErrorAt, clock.now())
	}
	if !strings.Contains(h.LastError, "has not returned") {
		t.Fatalf("health last error = %q, want it to say the pass has not returned", h.LastError)
	}
	if h.PassStartedAt == nil || !h.PassStartedAt.Equal(started) {
		t.Fatalf("health pass started at = %v, want the stuck pass's %s", h.PassStartedAt, started)
	}
}

// TestLogItemErrorIgnoresNilAndReleasesTheLock covers the log call that panicked
// on the nil error the journalling left behind.
//
// A nil error is nothing to log: it is ignored rather than read, and the
// observation lock is free both before and after — the lock is what the panic
// held while the pass's own clean-up, every health read and every item status
// blocked on it. A real failure is still recorded once per distinct message and
// held back while it repeats.
func TestLogItemErrorIgnoresNilAndReleasesTheLock(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 17, 7, 38, 15, 0, time.UTC)
	c := NewFactoryController(s, &loopEffects{store: s}, func() time.Time { return now })

	c.logItemError("item-1", nil)
	if !c.obsMu.TryLock() {
		t.Fatal("a log call with a nil error left obsMu held")
	}
	c.obsMu.Unlock()
	if _, ok := c.obs.logged["item-1"]; ok {
		t.Fatal("a nil error was recorded as the item's failure")
	}

	// A real failure is recorded, and the same message again inside the quiet
	// window is not recorded a second time.
	c.logItemError("item-1", errCancelUnknownAgent)
	if _, ok := c.obs.logged["item-1"]; !ok {
		t.Fatal("the item's failure was not recorded")
	}
	if !c.obsMu.TryLock() {
		t.Fatal("a log call with a real error left obsMu held")
	}
	c.obsMu.Unlock()
	c.obs.logged["item-1"] = factoryLoggedError{message: errCancelUnknownAgent.Error(), at: now}
	c.logItemError("item-1", errCancelUnknownAgent)
	if got := c.obs.logged["item-1"].at; !got.Equal(now) {
		t.Fatalf("a repeated failure was recorded again at %v, want the first record kept", got)
	}
}
