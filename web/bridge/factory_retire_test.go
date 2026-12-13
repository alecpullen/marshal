package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// retireRig is a fleet holding one parked factory worker with a real checkout,
// the item that owns it, and a controller whose clock the test moves.
type retireRig struct {
	t     *testing.T
	f     *Fleet
	s     *FactoryStore
	c     *FactoryController
	clock *scheduleClock
	item  FactoryItem
	agent string
	tree  string
}

// newRetireRig builds the rig and closes the item at the clock's first instant,
// which is the closure the checkout grace is measured from.
func newRetireRig(t *testing.T) *retireRig {
	t.Helper()
	f, agent, tree, s, item := parkedGitFactoryWorker(t)
	clock := &scheduleClock{at: time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)}
	// The project a retired worker's transcript is read from. It is the item's
	// own record, and the checkout being reclaimed never held it.
	project := t.TempDir()
	closed, err := s.Update(item.ID, "close", item.Version, json.RawMessage(`{"kind":"close"}`), func(dst *FactoryItem) error {
		dst.State = "closed"
		dst.ProjectRoot = project
		dst.History = append(dst.History, FactoryEvent{At: clock.at, Kind: "pr_closed", Message: "external PR closed"})
		return nil
	}, clock.at)
	if err != nil {
		t.Fatalf("close the item: %v", err)
	}
	c := NewFactoryController(s, NewFactoryEffects(f), clock.now)
	t.Cleanup(func() { _ = c.Quiesce() })
	c.admitAfterRecovery()
	f.SetFactoryController(c)
	return &retireRig{t: t, f: f, s: s, c: c, clock: clock, item: closed, agent: agent, tree: tree}
}

func (r *retireRig) tick() {
	r.t.Helper()
	if err := r.c.tick(context.Background()); err != nil {
		r.t.Fatalf("tick: %v", err)
	}
}

func (r *retireRig) get() FactoryItem {
	r.t.Helper()
	i, err := r.s.Get(r.item.ID)
	if err != nil {
		r.t.Fatalf("read the item: %v", err)
	}
	return i
}

// retireEffects names the retirement attempts the journal records.
func (r *retireRig) retireEffects() []FactoryEffect {
	var out []FactoryEffect
	for _, e := range r.get().Effects {
		if e.Kind == factoryRetireKind {
			out = append(out, e)
		}
	}
	return out
}

// TestClosedItemRetiresItsWorkersAfterTheGrace is the whole of decision 1: a
// closed item keeps its worker's checkout for the host's grace and then gives it
// back, record and tree together.
func TestClosedItemRetiresItsWorkersAfterTheGrace(t *testing.T) {
	r := newRetireRig(t)

	// Inside the grace the checkout is still there: a person may still want to
	// look at what the item left behind.
	r.clock.advance(time.Hour)
	r.tick()
	if _, err := os.Stat(r.tree); err != nil {
		t.Fatalf("the checkout was reclaimed inside the grace: %v", err)
	}
	if n := len(r.retireEffects()); n != 0 {
		t.Fatalf("journalled %d retirement(s) inside the grace, want none", n)
	}

	// Past the grace it is reclaimed.
	r.clock.advance(factoryDefaultCheckoutGrace)
	r.tick()
	if _, err := os.Stat(r.tree); !os.IsNotExist(err) {
		t.Fatalf("the checkout survived the grace: %v", err)
	}
	if _, ok := r.f.ws.Agent(r.agent); ok {
		t.Fatal("the retired worker's record survived its retirement")
	}
	effects := r.retireEffects()
	if len(effects) != 1 || effects[0].Status != "completed" {
		t.Fatalf("retirement effects = %+v, want one completed", effects)
	}
	// The item is still closed and asks nothing of a person: a retirement is
	// housekeeping, not a step of the run.
	item := r.get()
	if item.State != "closed" || item.Decision != nil {
		t.Fatalf("the item became %s (decision %+v) after its retirement", item.State, item.Decision)
	}
	// The worker stays in the journal: its entry is what names the session the
	// Studio reads the transcript from.
	if len(item.Workers) != 1 || item.Workers[0].AgentID != r.agent {
		t.Fatalf("workers = %+v, want the retired worker kept as history", item.Workers)
	}
}

// TestRetireIsIdempotent is decision 1's other half: an agent already gone is a
// success, and a retirement already recorded is not attempted again.
func TestRetireIsIdempotent(t *testing.T) {
	r := newRetireRig(t)
	r.clock.advance(factoryDefaultCheckoutGrace)
	r.tick()
	worker := r.get().Workers[0]
	if _, ok := r.f.ws.Agent(r.agent); ok {
		t.Fatal("the worker was not retired")
	}

	// The pass again: nothing to do, and nothing new journalled.
	r.tick()
	if n := len(r.retireEffects()); n != 1 {
		t.Fatalf("a second pass journalled %d retirement(s), want the one already there", n)
	}

	// The operation itself, on an agent whose record is gone, is a success: a
	// retirement a restart interrupted finishes on the pass that finds it.
	item := r.get()
	if err := r.f.RetireFactoryWorker(context.Background(), item, worker); err != nil {
		t.Fatalf("retiring an already-gone worker: %v", err)
	}
	if _, err := os.Stat(r.tree); !os.IsNotExist(err) {
		t.Fatalf("a repeated retirement left the checkout: %v", err)
	}
}

// TestRetiredWorkerTranscriptStillReads is finding 5: a transcript lives in the
// project's database rather than in the checkout, so reclaiming the checkout
// must not take the history with it.
func TestRetiredWorkerTranscriptStillReads(t *testing.T) {
	r := newRetireRig(t)
	session := r.get().Workers[0].SessionID
	var readDir, readSession string
	r.f.readTranscript = func(_ context.Context, dir, sessionID string) ([]byte, error) {
		readDir, readSession = dir, sessionID
		return json.Marshal(contract.StackSnapshot{SessionID: sessionID})
	}

	r.clock.advance(factoryDefaultCheckoutGrace)
	r.tick()
	if _, ok := r.f.ws.Agent(r.agent); ok {
		t.Fatal("the worker was not retired, so nothing was proved about its transcript")
	}

	got, err := r.f.FactoryWorkerTranscript(context.Background(), r.agent)
	if err != nil {
		t.Fatalf("reading a retired worker's transcript: %v", err)
	}
	if got.State != transcriptParked {
		t.Fatalf("transcript state = %q (%s), want %q", got.State, got.Reason, transcriptParked)
	}
	if got.Stack == nil || got.Stack.SessionID != session {
		t.Fatalf("transcript stack = %+v, want the worker's session %q", got.Stack, session)
	}
	if readSession != session {
		t.Fatalf("read session %q, want %q", readSession, session)
	}
	if want := r.get().ProjectRoot; readDir != want {
		t.Fatalf("read the transcript from %q, want the item's project %q", readDir, want)
	}
	// The read is the stored one: it started no runtime and resumed nothing.
	if _, err := r.f.runtimeForAgent(r.agent); err == nil {
		t.Fatal("reading a retired worker's transcript started its runtime")
	}
}

// TestStartupRetiresWorkersOfLongClosedItems is decision 3, which is what clears
// a host that kept its finished items' checkouts before this pass existed: an
// item closed longer ago than the grace is retired by the first pass after
// start-up, with nothing journalled to say so beforehand.
func TestStartupRetiresWorkersOfLongClosedItems(t *testing.T) {
	f, agent, tree, s, item := parkedGitFactoryWorker(t)
	// The item closed three days before the controller is built, as every item
	// on a host that has been running a factory does.
	closedAt := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	item, err := s.Update(item.ID, "close", item.Version, json.RawMessage(`{"kind":"close"}`), func(dst *FactoryItem) error {
		dst.State = "closed"
		dst.ProjectRoot = t.TempDir()
		dst.History = append(dst.History, FactoryEvent{At: closedAt, Kind: "pr_closed", Message: "external PR closed"})
		return nil
	}, closedAt)
	if err != nil {
		t.Fatalf("close the item: %v", err)
	}
	if len(item.Effects) != 0 {
		t.Fatalf("the fixture journalled %d effects, want the none this decision is about", len(item.Effects))
	}

	clock := &scheduleClock{at: closedAt.Add(72 * time.Hour)}
	c := NewFactoryController(s, NewFactoryEffects(f), clock.now)
	t.Cleanup(func() { _ = c.Quiesce() })
	c.admitAfterRecovery()
	f.SetFactoryController(c)

	if err := c.tick(context.Background()); err != nil {
		t.Fatalf("the first pass: %v", err)
	}
	if _, err := os.Stat(tree); !os.IsNotExist(err) {
		t.Fatalf("an item closed three days ago kept its checkout: %v", err)
	}
	if _, ok := f.ws.Agent(agent); ok {
		t.Fatal("an item closed three days ago kept its worker's record")
	}
}

// TestReopenedItemStartsFreshAfterRetirement is decision 2. No command reopens a
// closed item today — retry needs a decision and a closure clears it — so the
// guarantee is stated where it will be needed: a run that is running again after
// its checkouts were reclaimed starts a fresh worker from the published head,
// and nothing tries to resume the retired one.
func TestReopenedItemStartsFreshAfterRetirement(t *testing.T) {
	r := newRetireRig(t)
	r.clock.advance(factoryDefaultCheckoutGrace)
	r.tick()
	retired := r.get()
	if factoryWorkerRetired(retired, r.agent) != true {
		t.Fatalf("the worker was not recorded as retired: %+v", retired.Effects)
	}

	// The retired worker is not a worker any more: nothing offers it for a
	// resume, which is what a reopened item would otherwise derive.
	if w := factoryWorker(retired, "implementer"); w != nil {
		t.Fatalf("a retired worker is still offered for %q work: %+v", w.Role, w)
	}

	// A run that is running again derives a fresh spawn from the published
	// head, not a resume of the checkout that is gone.
	running := factoryCopy(retired)
	running.State = "queued"
	next, effect, err := AdvanceFactory(running, FactoryObservation{BaseSHA: "published-head"}, r.clock.now())
	if err != nil {
		t.Fatalf("deriving a reopened item's next step: %v", err)
	}
	if effect == nil || effect.Kind != "spawn" {
		t.Fatalf("reopened item derived %+v, want a spawn", effect)
	}
	if effect.Worker != nil {
		t.Fatalf("the spawn carries worker %+v, want a fresh one", effect.Worker)
	}
	if next.State != "preparing" {
		t.Fatalf("the reopened item is %q, want preparing", next.State)
	}
}

// TestDiscardedItemRetiresItsWorkers covers finding 6: a discarded item stops
// controlling its workers too, so its checkouts are reclaimed on the same terms.
func TestDiscardedItemRetiresItsWorkers(t *testing.T) {
	f, agent, tree, s, item := parkedGitFactoryWorker(t)
	closedAt := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	item, err := s.Update(item.ID, "discard", item.Version, json.RawMessage(`{"kind":"discard"}`), func(dst *FactoryItem) error {
		dst.State = "discarded"
		dst.ProjectRoot = t.TempDir()
		dst.History = append(dst.History, FactoryEvent{At: closedAt, Kind: "discarded", Message: "draft discarded"})
		return nil
	}, closedAt)
	if err != nil {
		t.Fatalf("discard the item: %v", err)
	}
	clock := &scheduleClock{at: closedAt.Add(factoryDefaultCheckoutGrace)}
	c := NewFactoryController(s, NewFactoryEffects(f), clock.now)
	t.Cleanup(func() { _ = c.Quiesce() })
	c.admitAfterRecovery()
	f.SetFactoryController(c)

	if err := c.tick(context.Background()); err != nil {
		t.Fatalf("tick: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tree, ".git")); !os.IsNotExist(err) {
		t.Fatalf("a discarded item kept its checkout: %v", err)
	}
	if _, ok := f.ws.Agent(agent); ok {
		t.Fatal("a discarded item kept its worker's record")
	}
}

// TestRetireRefusesALiveItemsWorker holds the rule releaseAgent applies: an item
// that still controls its worker keeps the checkout, whatever a retirement is
// asked to do.
func TestRetireRefusesALiveItemsWorker(t *testing.T) {
	f, agent, tree, s, item := parkedGitFactoryWorker(t)
	c := NewFactoryController(s, NewFactoryEffects(f), time.Now)
	t.Cleanup(func() { _ = c.Quiesce() })
	f.SetFactoryController(c)

	worker := item.Workers[0]
	err := f.RetireFactoryWorker(context.Background(), item, worker)
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("retiring a live item's worker = %v, want a conflict", err)
	}
	if _, err := os.Stat(filepath.Join(tree, ".git")); err != nil {
		t.Fatalf("a refused retirement took the checkout: %v", err)
	}
	if _, ok := f.ws.Agent(agent); !ok {
		t.Fatal("a refused retirement dropped the worker's record")
	}
}
