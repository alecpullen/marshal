package bridge

// The factory plans around a provider's plan (subscription usage design U6,
// plan 4): a limit a turn hit pauses the provider until the window the reading
// names resets, and a window at or above the host's threshold holds the next
// worker turn before it is sent.

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// reading is one subscription window as a provider reports it: `used` is the
// fraction spent, and `resetsIn` is how far the reset is from now.
func reading(provider, label string, used float64, resetsIn time.Duration, now time.Time) contract.ProviderUsage {
	return contract.ProviderUsage{
		Provider: provider,
		Windows: []contract.UsageWindow{{
			Label:   label,
			Used:    used,
			ResetAt: now.Add(resetsIn).UTC().Format(time.RFC3339),
		}},
		ObservedAt: now.UTC().Format(time.RFC3339),
	}
}

// planUsageStub is a host's plan-usage holder a test states: what each provider
// reports, whether the reading is fresh, and how many times it was asked for a
// new one.
type planUsageStub struct {
	mu        sync.Mutex
	readings  map[string]contract.ProviderUsage
	fresh     map[string]bool
	refreshed int
}

func newPlanUsageStub(readings ...contract.ProviderUsage) *planUsageStub {
	s := &planUsageStub{readings: map[string]contract.ProviderUsage{}, fresh: map[string]bool{}}
	for _, r := range readings {
		s.readings[r.Provider] = r
		s.fresh[r.Provider] = true
	}
	return s
}

// stale marks a provider's reading as too old to act on.
func (s *planUsageStub) stale(provider string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fresh[provider] = false
}

// set replaces a provider's reading, as a newer poll would.
func (s *planUsageStub) set(r contract.ProviderUsage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.readings[r.Provider] = r
	s.fresh[r.Provider] = true
}

// get answers the reading the stub holds for a provider.
func (s *planUsageStub) get(provider string) contract.ProviderUsage {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readings[provider]
}

// seam is the stub as the controller sees it.
func (s *planUsageStub) seam() factoryPlanUsage {
	return factoryPlanUsage{
		reading: func(provider string) (contract.ProviderUsage, bool) {
			s.mu.Lock()
			defer s.mu.Unlock()
			r, ok := s.readings[provider]
			return r, ok && s.fresh[provider]
		},
		list: func() contract.ProviderUsageAnswer {
			s.mu.Lock()
			defer s.mu.Unlock()
			out := contract.ProviderUsageAnswer{}
			for _, r := range s.readings {
				out.Providers = append(out.Providers, r)
			}
			return out
		},
		refresh: func(context.Context) {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.refreshed++
		},
	}
}

func (s *planUsageStub) refreshes() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.refreshed
}

// runningTurnEffects is an effects double whose implement turn stays in flight
// until the test releases it, so a pass that runs while the turn is running is
// observed against a turn that has not ended.
type runningTurnEffects struct {
	entered chan struct{}
	release chan struct{}
}

func newRunningTurnEffects() *runningTurnEffects {
	return &runningTurnEffects{entered: make(chan struct{}, 4), release: make(chan struct{})}
}

func (f *runningTurnEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	return FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}, nil
}

func (f *runningTurnEffects) Execute(ctx context.Context, item FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	out := FactoryOutcome{EffectID: e.ID, Confirmed: true}
	switch e.Kind {
	case "spawn":
		out.Worker = &FactoryWorker{AgentID: "worker-" + item.ID, SessionID: "session-" + item.ID, Role: e.WorkerRole, SpawnEffectID: e.ID}
		return out, nil
	case "implement", "review":
		f.entered <- struct{}{}
		select {
		case <-f.release:
		case <-ctx.Done():
			return FactoryOutcome{EffectID: e.ID}, ctx.Err()
		}
		return out, nil
	}
	return out, nil
}

// awaitTurn waits for the implement turn to reach the double, so a test fails
// rather than hangs when it never runs.
func (f *runningTurnEffects) awaitTurn(t *testing.T) {
	t.Helper()
	select {
	case <-f.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the implement turn never reached the worker")
	}
}
func resetOf(t *testing.T, usage contract.ProviderUsage) time.Time {
	t.Helper()
	if len(usage.Windows) == 0 {
		t.Fatal("the reading names no window")
	}
	at, err := time.Parse(time.RFC3339, usage.Windows[0].ResetAt)
	if err != nil {
		t.Fatalf("the reading's reset %q: %v", usage.Windows[0].ResetAt, err)
	}
	return at
}

// TestProviderPauseEndsAtThePlanReset is decision 1: a pause that starts while
// the provider's plan says which window is full and when it resets ends a
// minute after that reset, not at the guessed backoff; with no reading, or a
// stale one, it keeps the backoff.
func TestProviderPauseEndsAtThePlanReset(t *testing.T) {
	clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
	limit := &FactoryProviderLimitedError{Provider: "ollama-cloud", Cause: errors.New("HTTP 429")}
	full := newPlanUsageStub(reading("ollama-cloud", "5 hours", 1, 40*time.Minute, clock.at))
	c := NewFactoryController(nil, nil, clock.now)
	c.SetPlanUsage(full.seam())
	until := c.pauseProvider("item", limit)
	if got := until.Sub(clock.now()); got != 41*time.Minute {
		t.Fatalf("a full window resetting in 40 minutes paused %s, want 41", got)
	}

	// No reading at all: the pause is the guessed backoff it always was.
	bare := NewFactoryController(nil, nil, clock.now)
	bare.SetPlanUsage(newPlanUsageStub().seam())
	if got := bare.pauseProvider("item", limit).Sub(clock.now()); got != factoryProviderPauseMin {
		t.Fatalf("a provider with no reading paused %s, want the %s backoff", got, factoryProviderPauseMin)
	}

	// A reading too old to act on changes nothing (decision 5).
	stale := newPlanUsageStub(reading("ollama-cloud", "5 hours", 1, 40*time.Minute, clock.at))
	stale.stale("ollama-cloud")
	aged := NewFactoryController(nil, nil, clock.now)
	aged.SetPlanUsage(stale.seam())
	if got := aged.pauseProvider("item", limit).Sub(clock.now()); got != factoryProviderPauseMin {
		t.Fatalf("a stale reading paused %s, want the %s backoff", got, factoryProviderPauseMin)
	}

	// A window whose reset has already passed says nothing about now: the pause
	// keeps its backoff rather than lifting at once.
	passed := NewFactoryController(nil, nil, clock.now)
	passed.SetPlanUsage(newPlanUsageStub(reading("ollama-cloud", "5 hours", 1, -time.Minute, clock.at)).seam())
	if got := passed.pauseProvider("item", limit).Sub(clock.now()); got != factoryProviderPauseMin {
		t.Fatalf("a window that already reset paused %s, want the %s backoff", got, factoryProviderPauseMin)
	}
}

// holdRig is a host with one lane, a clock the test moves, and a plan-usage
// holder the test states.
type holdRig struct {
	t     *testing.T
	s     *FactoryStore
	c     *FactoryController
	clock *safeClock
	usage *planUsageStub
}

func newHoldRig(t *testing.T, lanes int) *holdRig {
	t.Helper()
	return newHoldRigWith(t, lanes, &providerEffects{obs: FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}})
}

// newHoldRigWith is a rig whose effects are the test's own, for the cases that
// need a turn to stay in flight while a pass runs.
func newHoldRigWith(t *testing.T, lanes int, effects FactoryEffects) *holdRig {
	t.Helper()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: lanes}, ""); err != nil {
		t.Fatalf("lanes: %v", err)
	}
	clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
	usage := newPlanUsageStub()
	c := NewFactoryController(s, effects, clock.now)
	t.Cleanup(func() { _ = c.Quiesce() })
	c.SetPlanUsage(usage.seam())
	c.admitAfterRecovery()
	return &holdRig{t: t, s: s, c: c, clock: clock, usage: usage}
}

func (r *holdRig) tick() {
	r.t.Helper()
	if err := r.c.tick(context.Background()); err != nil {
		r.t.Fatalf("tick: %v", err)
	}
}

func (r *holdRig) get(id string) FactoryItem {
	r.t.Helper()
	item, err := r.s.Get(id)
	if err != nil {
		r.t.Fatalf("read %s: %v", id, err)
	}
	return item
}

// queuedTo creates and approves an item whose implementer route names model, so
// its first worker turn is on that provider.
func (r *holdRig) queuedTo(name, model string) FactoryItem {
	r.t.Helper()
	req := factoryReq()
	req.RequestID = "create-" + name
	req.Title = name
	req.Config.TargetBranch = "main"
	req.Config.ImplementerRouting = factoryModelRouting(model, "")
	draft, err := r.s.Create(req, r.clock.now())
	if err != nil {
		r.t.Fatalf("create %s: %v", name, err)
	}
	r.clock.advance(time.Second)
	approved, err := r.c.Command(context.Background(), draft.ID, FactoryCommand{RequestID: "approve-" + name, Kind: "approve", ExpectedVersion: draft.Version})
	if err != nil {
		r.t.Fatalf("approve %s: %v", name, err)
	}
	return approved
}

// runningTo journals a started item whose newest effect is a prepared round-1
// implement on model's provider: the turn the scheduler would send next.
func (r *holdRig) runningTo(name, model string) FactoryItem {
	r.t.Helper()
	req := factoryReq()
	req.RequestID = name
	req.Title = name
	req.Config.TargetBranch = "main"
	req.Config.ImplementerRouting = factoryModelRouting(model, "")
	created, err := r.s.Create(req, r.clock.now())
	if err != nil {
		r.t.Fatal(err)
	}
	w := FactoryWorker{AgentID: "implementer-" + name, SessionID: "session-" + name, Role: "implementer", SpawnEffectID: created.ID + "-1"}
	item, err := r.s.Update(created.ID, "shape", created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.ApprovedAt = r.clock.now()
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: r.clock.now()}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.Workers = []FactoryWorker{w}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: created.ID + "-2", BaseSHA: "base", StartedAt: r.clock.now()}}
		dst.Effects = []FactoryEffect{
			{ID: created.ID + "-1", Kind: "spawn", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, CreatedAt: r.clock.now(), Outcome: &FactoryOutcome{EffectID: created.ID + "-1", Confirmed: true, Worker: &w}},
			{ID: created.ID + "-2", Kind: "implement", Status: "prepared", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, ExpectedBase: "base", Worker: &w, CreatedAt: r.clock.now()},
		}
		return nil
	}, r.clock.now())
	if err != nil {
		r.t.Fatal(err)
	}
	return item
}

// spawnPrepared journals a queued item whose newest effect is a prepared spawn
// and whose worker is not started: the state a lane effect sits in when a drain
// refused its reservation, when a dispatch was interrupted, or when the lane
// recheck failed after the step gate passed, and the state the next pass
// dispatches from.
func (r *holdRig) spawnPrepared(name, model string) FactoryItem {
	r.t.Helper()
	req := factoryReq()
	req.RequestID = "create-" + name
	req.Title = name
	req.Config.TargetBranch = "main"
	req.Config.ImplementerRouting = factoryModelRouting(model, "")
	created, err := r.s.Create(req, r.clock.now())
	if err != nil {
		r.t.Fatalf("create %s: %v", name, err)
	}
	item, err := r.s.Update(created.ID, "shape", created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "queued"
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.ApprovedAt = r.clock.now()
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: r.clock.now()}}
		dst.Effects = []FactoryEffect{{
			ID: created.ID + "-1", Kind: "spawn", Status: "prepared", WorkerRole: "implementer",
			ApprovalRevision: 1, CreatedAt: r.clock.now(),
		}}
		return nil
	}, r.clock.now())
	if err != nil {
		r.t.Fatal(err)
	}
	return item
}

// spawned reports whether the item has journalled a spawn.
func spawned(i FactoryItem) bool {
	for _, e := range i.Effects {
		if e.Kind == "spawn" {
			return true
		}
	}
	return false
}

// TestProviderLimitHoldsTheNextTurn is decisions 2, 3 and 5: a fresh reading at
// or above the host's threshold holds the item's next worker turn, the item
// holds no lane, and another item on another provider takes the free lane.
func TestProviderLimitHoldsTheNextTurn(t *testing.T) {
	r := newHoldRig(t, 1)
	full := reading("ollama-cloud", "week", 0.96, 40*time.Minute, r.clock.at)
	r.usage.set(full)
	held := r.queuedTo("held", "ollama-cloud/glm-4.6")
	other := r.queuedTo("other", "anthropic/claude")

	r.tick()
	r.tick()

	if got := r.get(held.ID); spawned(got) {
		t.Fatalf("the item on the full provider spawned: %+v", got.Effects)
	}
	if factoryHoldsLane(r.get(held.ID)) {
		t.Fatal("the held item holds a lane")
	}
	hold, ok := r.c.providerLimitWait(r.get(held.ID))
	if !ok || hold.provider != "ollama-cloud" {
		t.Fatalf("the held item's hold is %+v/%v, want ollama-cloud", hold, ok)
	}
	if want := resetOf(t, full); !hold.until.Equal(want) {
		t.Fatalf("the hold lasts until %s, want the window's reset %s", hold.until, want)
	}
	if !spawned(r.get(other.ID)) {
		t.Fatal("the item on another provider did not take the free lane")
	}

	// The status served beside the journal says the same thing (decision 7).
	h := r.c.Health()
	if len(h.ProviderHolds) != 1 || h.ProviderHolds[0].Provider != "ollama-cloud" {
		t.Fatalf("health lists holds %+v, want ollama-cloud", h.ProviderHolds)
	}
	if want := resetOf(t, full); !h.ProviderHolds[0].Until.Equal(want) {
		t.Fatalf("health resumes the hold at %s, want the window's reset %s", h.ProviderHolds[0].Until, want)
	}
}

// TestProviderLimitHoldLiftsAtTheReset is decision 2's second clause: the item
// starts once the window it waits on has reset.
func TestProviderLimitHoldLiftsAtTheReset(t *testing.T) {
	r := newHoldRig(t, 2)
	r.usage.set(reading("ollama-cloud", "week", 0.96, 40*time.Minute, r.clock.at))
	held := r.queuedTo("held", "ollama-cloud/glm-4.6")
	r.tick()
	if spawned(r.get(held.ID)) {
		t.Fatal("the item spawned while its provider's window was full")
	}

	r.clock.advance(41 * time.Minute)
	r.tick()
	if !spawned(r.get(held.ID)) {
		t.Fatalf("the item did not start after the reset: %+v", r.get(held.ID).Effects)
	}
}

// TestProviderLimitHoldLiftsOnANewerReading is decision 2's other release: a
// newer reading below the threshold lets the item start without waiting for the
// reset.
func TestProviderLimitHoldLiftsOnANewerReading(t *testing.T) {
	r := newHoldRig(t, 2)
	r.usage.set(reading("ollama-cloud", "week", 0.96, 40*time.Minute, r.clock.at))
	held := r.queuedTo("held", "ollama-cloud/glm-4.6")
	r.tick()
	if spawned(r.get(held.ID)) {
		t.Fatal("the item spawned while its provider's window was full")
	}

	r.usage.set(reading("ollama-cloud", "week", 0.50, 40*time.Minute, r.clock.at))
	r.tick()
	if !spawned(r.get(held.ID)) {
		t.Fatalf("the item did not start after the reading dropped: %+v", r.get(held.ID).Effects)
	}
}

// TestProviderLimitNeverStopsARunningTurn is decision 4: a reading stops the
// next turn from starting, never the one that is running.
func TestProviderLimitNeverStopsARunningTurn(t *testing.T) {
	effects := newRunningTurnEffects()
	defer close(effects.release)
	r := newHoldRigWith(t, 2, effects)
	r.usage.set(reading("ollama-cloud", "week", 0.10, 40*time.Minute, r.clock.at))
	running := r.runningTo("running", "ollama-cloud/glm-4.6")
	r.tick()
	effects.awaitTurn(t)

	// The turn is running and the provider's window fills under it.
	r.usage.set(reading("ollama-cloud", "week", 0.99, 40*time.Minute, r.clock.at))
	r.tick()
	r.tick()

	got := r.get(running.ID)
	last := got.Effects[len(got.Effects)-1]
	if last.Status != "dispatched" {
		t.Fatalf("the running turn is %s, want it left dispatched", last.Status)
	}
	if got.Decision != nil {
		t.Fatalf("a reading raised a decision for a person: %+v", got.Decision)
	}
}

// TestProviderLimitHoldOffAtOneHundred is decision 3: a threshold of 100 turns
// the hold off, whatever the reading says.
func TestProviderLimitHoldOffAtOneHundred(t *testing.T) {
	r := newHoldRig(t, 2)
	if _, _, err := r.s.PutHostSettings(FactoryHostSettings{Lanes: 2, ProviderLimitPercent: 100}, ""); err != nil {
		t.Fatal(err)
	}
	r.usage.set(reading("ollama-cloud", "week", 1, 40*time.Minute, r.clock.at))
	item := r.queuedTo("full", "ollama-cloud/glm-4.6")
	if hold, ok := r.c.providerLimitWait(r.get(item.ID)); ok {
		t.Fatalf("a threshold of 100 held the item: %+v", hold)
	}
	r.tick()
	r.tick()
	if !spawned(r.get(item.ID)) {
		t.Fatalf("the item did not start with the hold off: %+v", r.get(item.ID).Effects)
	}
}

// TestProviderLimitHoldNeedsAReading is decision 5: with no reading at all the
// factory starts turns exactly as it did before this design.
func TestProviderLimitHoldNeedsAReading(t *testing.T) {
	r := newHoldRig(t, 2)
	item := r.queuedTo("unread", "ollama-cloud/glm-4.6")
	if hold, ok := r.c.providerLimitWait(r.get(item.ID)); ok {
		t.Fatalf("a provider with no reading held the item: %+v", hold)
	}
	r.tick()
	r.tick()
	if !spawned(r.get(item.ID)) {
		t.Fatalf("the item did not start with no reading: %+v", r.get(item.ID).Effects)
	}

	// A stale reading is the same answer as none (decision 5).
	stale := newHoldRig(t, 2)
	stale.usage.set(reading("ollama-cloud", "week", 1, 40*time.Minute, stale.clock.at))
	stale.usage.stale("ollama-cloud")
	aged := stale.queuedTo("aged", "ollama-cloud/glm-4.6")
	if hold, ok := stale.c.providerLimitWait(stale.get(aged.ID)); ok {
		t.Fatalf("a stale reading held the item: %+v", hold)
	}
}

// TestProviderLimitThresholdIsAHostSetting is decision 3: the threshold comes
// from the host's settings, and 95 is what a host that never set one runs.
func TestProviderLimitThresholdIsAHostSetting(t *testing.T) {
	r := newHoldRig(t, 2)
	if got := r.c.factoryProviderLimitPercent(); got != 95 {
		t.Fatalf("a host that never set a threshold runs %d, want the default 95", got)
	}
	if _, _, err := r.s.PutHostSettings(FactoryHostSettings{Lanes: 2, ProviderLimitPercent: 60}, ""); err != nil {
		t.Fatal(err)
	}
	if got := r.c.factoryProviderLimitPercent(); got != 60 {
		t.Fatalf("the host's threshold is %d, want the 60 it set", got)
	}
	// 80% is below a threshold of 90 and above the default of 95 neither way:
	// the host's own number decides.
	if _, _, err := r.s.PutHostSettings(FactoryHostSettings{Lanes: 2, ProviderLimitPercent: 90}, ""); err != nil {
		t.Fatal(err)
	}
	r.usage.set(reading("ollama-cloud", "week", 0.88, 40*time.Minute, r.clock.at))
	item := r.queuedTo("eighty-eight", "ollama-cloud/glm-4.6")
	if _, ok := r.c.providerLimitWait(r.get(item.ID)); ok {
		t.Fatal("a window at 88% held a turn at a threshold of 90")
	}

	// A stored threshold outside 50..100 is refused where it is written.
	if _, _, err := r.s.PutHostSettings(FactoryHostSettings{Lanes: 2, ProviderLimitPercent: 20}, ""); err == nil {
		t.Fatal("a threshold of 20 was stored")
	}
}

// TestProviderLimitAsksForAReadingWhileATurnRuns is decision 6: while a worker
// turn runs, the factory asks the holder for a fresh reading so a hold sees the
// window climb.
func TestProviderLimitAsksForAReadingWhileATurnRuns(t *testing.T) {
	effects := newRunningTurnEffects()
	defer close(effects.release)
	r := newHoldRigWith(t, 2, effects)
	r.usage.set(reading("ollama-cloud", "week", 0.10, 40*time.Minute, r.clock.at))
	r.runningTo("running", "ollama-cloud/glm-4.6")
	// The turn is dispatched by the first pass; the second sees it in flight.
	r.tick()
	effects.awaitTurn(t)
	r.tick()
	waitFor(t, 5*time.Second, "the run to ask for a reading", func() bool {
		return r.usage.refreshes() > 0
	})

	// An item with nothing running is not a reason to spend a provider's quota.
	idle := r.queuedTo("idle", "ollama-cloud/glm-4.6")
	before := r.usage.refreshes()
	r.c.askPlanUsage(context.Background(), []FactoryItem{r.get(idle.ID)})
	if r.usage.refreshes() != before {
		t.Fatalf("an item with no running turn asked for %d readings", r.usage.refreshes()-before)
	}
}

// TestProviderLimitHoldsAPreparedStep is decisions 2 and 4 for a lane effect
// that is already prepared: a spawn derived while the reading was low, and
// dispatched on a later pass with the window full, would take a lane and start a
// worker whose first turn then waits. It is held instead — no worker, no turn —
// and dispatched once the reading drops, the same way a paused provider holds it.
func TestProviderLimitHoldsAPreparedStep(t *testing.T) {
	r := newHoldRig(t, 1)
	full := reading("ollama-cloud", "week", 0.96, 40*time.Minute, r.clock.at)
	r.usage.set(full)
	item := r.spawnPrepared("prepared", "ollama-cloud/glm-4.6")

	heldSpawn := func(got FactoryItem) bool {
		last := got.Effects[len(got.Effects)-1]
		return last.Kind == "spawn" && last.Status == "prepared" && len(got.Workers) == 0
	}
	if !heldSpawn(r.get(item.ID)) {
		t.Fatalf("the prepared spawn did not start prepared: %+v", r.get(item.ID).Effects)
	}

	r.tick()
	if got := r.get(item.ID); !heldSpawn(got) {
		t.Fatalf("the pass dispatched the prepared spawn onto a full provider: status %s, %d workers", got.Effects[len(got.Effects)-1].Status, len(got.Workers))
	}
	hold, ok := r.c.providerLimitWait(r.get(item.ID))
	if !ok || hold.provider != "ollama-cloud" || hold.step != "spawn" {
		t.Fatalf("the prepared spawn's hold is %+v/%v, want ollama-cloud's spawn", hold, ok)
	}

	// A newer reading below the threshold dispatches the step it held.
	r.usage.set(reading("ollama-cloud", "week", 0.50, 40*time.Minute, r.clock.at))
	r.tick()
	if got := r.get(item.ID); len(got.Workers) == 0 {
		t.Fatalf("the held spawn was not dispatched after the reading dropped: %+v", got.Effects)
	}
}

// TestProviderPauseHoldsAPreparedSpawn is the same guard for the provider pause:
// a prepared spawn on a paused provider stays prepared rather than starting a
// worker to wait, which is what the pre-existing pause check did for a turn.
func TestProviderPauseHoldsAPreparedSpawn(t *testing.T) {
	r := newHoldRig(t, 1)
	item := r.spawnPrepared("paused", "ollama-cloud/glm-4.6")
	r.c.pauseProvider("other", &FactoryProviderLimitedError{Provider: "ollama-cloud", Cause: errors.New("HTTP 429")})

	r.tick()
	got := r.get(item.ID)
	if last := got.Effects[len(got.Effects)-1]; last.Status != "prepared" || len(got.Workers) != 0 {
		t.Fatalf("the pass started a spawn on a paused provider: status %s, %d workers", last.Status, len(got.Workers))
	}
}

// TestProviderLimitHoldNamesTheProviderAndStep is decision 2's reporting: the
// statuses route says which provider holds the step and when it resumes.
func TestProviderLimitHoldNamesTheProviderAndStep(t *testing.T) {
	r := newHoldRig(t, 2)
	r.usage.set(reading("ollama-cloud", "week", 0.96, 40*time.Minute, r.clock.at))
	item := r.queuedTo("held", "ollama-cloud/glm-4.6")
	fleet := NewFleet(NewWorkspace(filepath.Join(r.t.TempDir(), "fleet.json")), "", nil, r.t.TempDir(), Limits{}, "")
	fleet.SetFactoryController(r.c)
	// SetFactoryController wires the fleet's own holder, which holds nothing in
	// this test: the stub is installed after it, as a test's reading must be.
	r.c.SetPlanUsage(r.usage.seam())
	held := fleet.providerHold(r.get(item.ID))
	if held == nil {
		t.Fatal("the item reports no hold")
	}
	if held.Reason != contract.FactoryHoldProviderLimit || held.Provider != "ollama-cloud" || held.Step != "spawn" {
		t.Fatalf("the hold is %+v, want provider_limit on ollama-cloud's spawn", held)
	}
	if want := resetOf(t, r.usage.get("ollama-cloud")); !held.Until.Equal(want) {
		t.Fatalf("the hold resumes at %s, want the window's reset %s", held.Until, want)
	}

	// An item the factory has finished with reports nothing.
	if h := fleet.providerHold(FactoryItem{ID: item.ID, State: "closed"}); h != nil {
		t.Fatalf("a closed item reports the hold %+v", h)
	}
}

// TestProviderHoldIsReportedOnTheItem is decision 2's reporting: the item holds
// no lane, and the status served beside the journal names the provider whose
// window holds it and when that window resets.
func TestProviderHoldIsReportedOnTheItem(t *testing.T) {
	r := newHoldRig(t, 2)
	full := reading("ollama-cloud", "week", 0.96, 40*time.Minute, r.clock.at)
	r.usage.set(full)
	item := r.queuedTo("held", "ollama-cloud/glm-4.6")
	r.tick()

	if factoryHoldsLane(r.get(item.ID)) {
		t.Fatal("the held item holds a lane")
	}
	hold, ok := r.c.providerLimitWait(r.get(item.ID))
	if !ok || hold.provider != "ollama-cloud" || hold.step != "spawn" {
		t.Fatalf("the status hold is %+v/%v, want ollama-cloud's spawn", hold, ok)
	}
	if want := resetOf(t, full); !hold.until.Equal(want) {
		t.Fatalf("the hold resumes at %s, want the window's reset %s", hold.until, want)
	}
	// A hold in words names the window that is full, so a client can say why.
	if got := factoryProviderHoldReason(hold); got != "its week window is 96% used" {
		t.Fatalf("the hold's words are %q", got)
	}
}

// TestProviderLimitReadsTheJournalOnlyWhenThereIsAReader keeps the common case
// free: a host with no reader, or with the hold turned off, never derives the
// step an item continues into just to ask whether a plan would hold it.
func TestProviderLimitReadsTheJournalOnlyWhenThereIsAReader(t *testing.T) {
	bare := NewFactoryController(nil, nil, nil)
	if bare.planHoldPossible() {
		t.Fatal("a controller with no reader says a hold is possible")
	}
	stub := newPlanUsageStub()
	wired := NewFactoryController(nil, nil, nil)
	wired.SetPlanUsage(stub.seam())
	if !wired.planHoldPossible() {
		t.Fatal("a controller with a reader says no hold is possible")
	}
}
