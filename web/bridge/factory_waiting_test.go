package bridge

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// waitingFixture is a controller over one journal, built the way the status
// route's own tests build theirs, with the clock pinned so a waiting time is
// the fixture's rather than the wall clock's.
type waitingFixture struct {
	store *FactoryStore
	c     *FactoryController
	fixed time.Time
}

func newWaitingFixture(t *testing.T) *waitingFixture {
	t.Helper()
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	fixed := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	c := NewFactoryController(store, nil, func() time.Time { return fixed })
	return &waitingFixture{store: store, c: c, fixed: fixed}
}

// waitingOf asks the controller who holds one item and asserts nothing about
// the item: it is the one call every case below makes.
func (x *waitingFixture) waitingOf(t *testing.T, id string) (string, time.Time) {
	t.Helper()
	i, ok := x.c.Item(id)
	if !ok {
		t.Fatalf("item %s is not in the journal", id)
	}
	return x.c.factoryWaitingOn(i, x.fixed)
}

// TestWaitingOnPersonSinceTheDecision proves an item holding a decision waits on
// the person since the decision was written: that is the moment the item stopped
// and the answer became the next move.
func TestWaitingOnPersonSinceTheDecision(t *testing.T) {
	x := newWaitingFixture(t)
	asked := time.Date(2026, 12, 12, 8, 30, 0, 0, time.UTC)
	i := statusItem(t, x.store, "person", func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{ID: "decision-" + dst.ID, Kind: "question", Question: "which branch?", CreatedAt: asked}
		return nil
	})
	on, since := x.waitingOf(t, i.ID)
	if on != contract.FactoryWaitingPerson {
		t.Fatalf("waitingOn = %q, want %q", on, contract.FactoryWaitingPerson)
	}
	if !since.Equal(asked) {
		t.Fatalf("waitingSince = %s, want the decision's %s", since, asked)
	}
}

// TestWaitingOnWorkerWhileAnEffectRuns proves a dispatched implement puts the
// next move with the worker, from the moment the effect was dispatched.
func TestWaitingOnWorkerWhileAnEffectRuns(t *testing.T) {
	x := newWaitingFixture(t)
	dispatched := time.Date(2026, 12, 12, 8, 45, 0, 0, time.UTC)
	i := statusItem(t, x.store, "worker", func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Effects = []FactoryEffect{{
			ID: "effect-spawn", Kind: "spawn", Status: "completed", WorkerRole: "implementer", CreatedAt: dispatched,
		}, {
			ID: "effect-implement", Kind: "implement", Status: "dispatched", WorkerRole: "implementer", Round: 1, CreatedAt: dispatched,
		}}
		return nil
	})
	on, since := x.waitingOf(t, i.ID)
	if on != contract.FactoryWaitingWorker {
		t.Fatalf("waitingOn = %q, want %q", on, contract.FactoryWaitingWorker)
	}
	if !since.Equal(dispatched) {
		t.Fatalf("waitingSince = %s, want the effect's %s", since, dispatched)
	}
}

// TestWaitingOnChecksWhileCheckingWithoutALane proves an item checking its
// published pull request with no worker and no lane waits on its checks, dated
// to the last effect that completed: the moment the work it is checking was
// handed to the forge.
func TestWaitingOnChecksWhileCheckingWithoutALane(t *testing.T) {
	x := newWaitingFixture(t)
	completed := time.Date(2026, 12, 12, 8, 40, 0, 0, time.UTC)
	i := statusItem(t, x.store, "checks", func(dst *FactoryItem) error {
		dst.State = "checking"
		dst.ApprovedAt = time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
		dst.Effects = []FactoryEffect{{
			ID: "effect-publish", Kind: "publish", Status: "completed", WorkerRole: "implementer", CreatedAt: completed,
		}}
		dst.History = []FactoryEvent{{At: completed, Kind: "effect_completed", EffectID: "effect-publish", Message: "publish"}}
		return nil
	})
	on, since := x.waitingOf(t, i.ID)
	if on != contract.FactoryWaitingChecks {
		t.Fatalf("waitingOn = %q, want %q", on, contract.FactoryWaitingChecks)
	}
	if !since.Equal(completed) {
		t.Fatalf("waitingSince = %s, want the last completed effect's %s", since, completed)
	}
}

// TestWaitingOnNeedForANotAlongsidePartner proves the queue's not-alongside
// reason reads as need: the item waits for another item, not for a person or a
// worker.
func TestWaitingOnNotAlongsideForAPartner(t *testing.T) {
	x := newWaitingFixture(t)
	// The partner holds a lane, which is exactly what keeps the queued item
	// waiting: not-alongside refuses to dispatch beside it.
	partner := statusItem(t, x.store, "partner", func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Workers = []FactoryWorker{{AgentID: "agent-partner", Role: "implementer"}}
		return nil
	})
	approved := time.Date(2026, 12, 12, 8, 15, 0, 0, time.UTC)
	queued := statusItem(t, x.store, "queued", func(dst *FactoryItem) error {
		dst.State = "queued"
		dst.ApprovedAt = approved
		dst.NotAlongside = []string{partner.ID}
		return nil
	})
	on, since := x.waitingOf(t, queued.ID)
	if on != contract.FactoryWaitingNotAlongside {
		t.Fatalf("waitingOn = %q, want %q", on, contract.FactoryWaitingNotAlongside)
	}
	if !since.Equal(approved) {
		t.Fatalf("waitingSince = %s, want the item's approval %s", since, approved)
	}
}

// TestStatusNotAlongsideNamesPartner proves an item status held only by a
// not-alongside edge says not_alongside and names the partner it waits for
// (design D3).
func TestStatusNotAlongsideNamesPartner(t *testing.T) {
	x := newWaitingFixture(t)
	partner := statusItem(t, x.store, "partner", func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Workers = []FactoryWorker{{AgentID: "agent-partner", Role: "implementer"}}
		return nil
	})
	queued := statusItem(t, x.store, "queued", func(dst *FactoryItem) error {
		dst.State = "queued"
		dst.ApprovedAt = time.Date(2026, 12, 12, 8, 15, 0, 0, time.UTC)
		dst.NotAlongside = []string{partner.ID}
		return nil
	})
	api := &factoryAPI{store: x.store, controller: x.c}
	st, err := api.Status(context.Background(), queued.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.WaitingOn != contract.FactoryWaitingNotAlongside {
		t.Fatalf("waitingOn = %q, want %q", st.WaitingOn, contract.FactoryWaitingNotAlongside)
	}
	if len(st.WaitingItems) != 1 || st.WaitingItems[0] != partner.ID {
		t.Fatalf("waitingItems = %v, want [%s]", st.WaitingItems, partner.ID)
	}
}

// TestStatusNeedNamesNeeds proves an item status waiting on a need says need
// and names the items it waits for (design D3).
func TestStatusNeedNamesNeeds(t *testing.T) {
	x := newWaitingFixture(t)
	base := statusItem(t, x.store, "base", func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{ID: "decision-" + dst.ID, Kind: "question", CreatedAt: time.Date(2026, 12, 12, 8, 30, 0, 0, time.UTC)}
		return nil
	})
	queued := statusItem(t, x.store, "queued", func(dst *FactoryItem) error {
		dst.State = "queued"
		dst.ApprovedAt = time.Date(2026, 12, 12, 8, 15, 0, 0, time.UTC)
		dst.Needs = []string{base.ID}
		return nil
	})
	api := &factoryAPI{store: x.store, controller: x.c}
	st, err := api.Status(context.Background(), queued.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.WaitingOn != contract.FactoryWaitingNeed {
		t.Fatalf("waitingOn = %q, want %q", st.WaitingOn, contract.FactoryWaitingNeed)
	}
	if len(st.WaitingItems) != 1 || st.WaitingItems[0] != base.ID {
		t.Fatalf("waitingItems = %v, want [%s]", st.WaitingItems, base.ID)
	}
}

// TestWaitingOnForgeWhileObservationsFail proves an item the forge cannot be
// read for waits on the forge, dated to when the run of failures began: it is
// the forge, not the worker, that has the next move.
func TestWaitingOnForgeWhileObservationsFail(t *testing.T) {
	x := newWaitingFixture(t)
	i := statusItem(t, x.store, "forge", func(dst *FactoryItem) error {
		dst.State = "checking"
		return nil
	})
	failing := time.Date(2026, 12, 12, 8, 20, 0, 0, time.UTC)
	x.c.obsMu.Lock()
	x.c.obs.failing = map[string]*factoryObserveFailing{i.ID: {since: failing, count: 1}}
	x.c.obsMu.Unlock()

	on, since := x.waitingOf(t, i.ID)
	if on != contract.FactoryWaitingForge {
		t.Fatalf("waitingOn = %q, want %q", on, contract.FactoryWaitingForge)
	}
	if !since.Equal(failing) {
		t.Fatalf("waitingSince = %s, want the failure's %s", since, failing)
	}
}

// TestWaitingOnNoneOnceClosed proves an item the factory no longer owns waits on
// nobody, and says so with a zero time rather than a stale moment.
func TestWaitingOnNoneOnceClosed(t *testing.T) {
	x := newWaitingFixture(t)
	i := statusItem(t, x.store, "closed", func(dst *FactoryItem) error {
		dst.State = "closed"
		dst.ApprovedAt = time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
		return nil
	})
	on, since := x.waitingOf(t, i.ID)
	if on != contract.FactoryWaitingNone {
		t.Fatalf("waitingOn = %q, want %q", on, contract.FactoryWaitingNone)
	}
	if !since.IsZero() {
		t.Fatalf("waitingSince = %s, want the zero time", since)
	}
}

// TestStatusesCarryWaitingOn proves the statuses route serves who each item
// waits on: every item carries a non-empty waitingOn, from the closed
// vocabulary, however little else the route can derive about it.
func TestStatusesCarryWaitingOn(t *testing.T) {
	x := newWaitingFixture(t)
	statusItem(t, x.store, "closed", func(dst *FactoryItem) error {
		dst.State = "closed"
		return nil
	})
	statusItem(t, x.store, "asked", func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{ID: "decision-" + dst.ID, Kind: "question", CreatedAt: time.Date(2026, 12, 12, 8, 30, 0, 0, time.UTC)}
		return nil
	})
	statusItem(t, x.store, "checking", func(dst *FactoryItem) error {
		dst.State = "checking"
		return nil
	})

	fleet := NewFleet(NewWorkspace(t.TempDir()), "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(fleet.Close)
	srv := NewServer(fleet)
	srv.factoryRoutes(NewFactoryAPI(x.store, x.c, fleet))

	resp := doReq(t, srv, http.MethodGet, "/api/factory/statuses", nil, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("statuses answered %d %s", resp.Code, resp.Body.String())
	}
	var got FactoryStatuses
	if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode statuses: %v\n%s", err, resp.Body.String())
	}
	if len(got.Statuses) != 3 {
		t.Fatalf("statuses = %d entries, want one per item: %+v", len(got.Statuses), got.Statuses)
	}
	vocabulary := map[string]bool{
		contract.FactoryWaitingPerson: true, contract.FactoryWaitingWorker: true,
		contract.FactoryWaitingChecks: true, contract.FactoryWaitingForge: true,
		contract.FactoryWaitingNeed: true, contract.FactoryWaitingNotAlongside: true,
		contract.FactoryWaitingLane: true, contract.FactoryWaitingNone: true,
	}
	for id, st := range got.Statuses {
		if st.WaitingOn == "" {
			t.Fatalf("item %s carries no waitingOn: %+v", id, st)
		}
		if !vocabulary[st.WaitingOn] {
			t.Fatalf("item %s waits on %q, which is not in the vocabulary", id, st.WaitingOn)
		}
	}
	// The route serves the controller's answer, not one of its own: the asked
	// item is the person's, dated to its decision.
	var askedID string
	for id, st := range got.Statuses {
		if st.WaitingOn == contract.FactoryWaitingPerson {
			askedID = id
			if st.WaitingSince.IsZero() {
				t.Fatalf("item %s waits on a person with no waitingSince", id)
			}
		}
	}
	if askedID == "" {
		t.Fatalf("no item waited on the person it has a decision for: %+v", got.Statuses)
	}
}

// TestWaitingOnPersonForAReadyItemSinceItsSetReady proves a ready item with no
// decision and no worker is the person's move, dated to the completion of its
// newest set_ready effect: the pull request is reviewed and green and only the
// finish ask is left. An earlier set_ready, from before the item was returned
// to draft and readied again, does not date it.
func TestWaitingOnPersonForAReadyItemSinceItsSetReady(t *testing.T) {
	x := newWaitingFixture(t)
	first := time.Date(2026, 12, 12, 7, 0, 0, 0, time.UTC)
	later := time.Date(2026, 12, 12, 8, 10, 0, 0, time.UTC)
	reviewed := time.Date(2026, 12, 12, 8, 20, 0, 0, time.UTC)
	i := statusItem(t, x.store, "ready", func(dst *FactoryItem) error {
		dst.State = "ready"
		dst.ApprovedAt = time.Date(2026, 12, 12, 6, 0, 0, 0, time.UTC)
		dst.Effects = []FactoryEffect{
			{ID: "effect-ready-1", Kind: "set_ready", Status: "completed", CreatedAt: first},
			{ID: "effect-ready-2", Kind: "set_ready", Status: "completed", CreatedAt: later},
			{ID: "effect-review", Kind: "review", Status: "completed", WorkerRole: "reviewer", CreatedAt: reviewed},
		}
		dst.History = []FactoryEvent{
			{At: first, Kind: "effect_completed", EffectID: "effect-ready-1", Message: "set_ready"},
			{At: later, Kind: "effect_completed", EffectID: "effect-ready-2", Message: "set_ready"},
			{At: reviewed, Kind: "effect_completed", EffectID: "effect-review", Message: "review"},
		}
		return nil
	})
	on, since := x.waitingOf(t, i.ID)
	if on != contract.FactoryWaitingPerson {
		t.Fatalf("waitingOn = %q, want %q for a ready item", on, contract.FactoryWaitingPerson)
	}
	if !since.Equal(later) {
		t.Fatalf("waitingSince = %s, want the newest set_ready's %s", since, later)
	}
}

// TestWaitingOnPersonForAReadyItemWithADecisionSinceTheDecision proves a ready
// item that also holds a decision, such as a failed merge, is still the
// person's, and since the decision: the decision is the move.
func TestWaitingOnPersonForAReadyItemWithADecisionSinceTheDecision(t *testing.T) {
	x := newWaitingFixture(t)
	ready := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	asked := time.Date(2026, 12, 12, 8, 50, 0, 0, time.UTC)
	i := statusItem(t, x.store, "ready-decision", func(dst *FactoryItem) error {
		dst.State = "ready"
		dst.Effects = []FactoryEffect{{ID: "effect-ready", Kind: "set_ready", Status: "completed", CreatedAt: ready}}
		dst.History = []FactoryEvent{{At: ready, Kind: "effect_completed", EffectID: "effect-ready", Message: "set_ready"}}
		dst.Decision = &FactoryDecision{ID: "decision-" + dst.ID, Kind: "conflict", Question: "the merge failed", CreatedAt: asked}
		return nil
	})
	on, since := x.waitingOf(t, i.ID)
	if on != contract.FactoryWaitingPerson {
		t.Fatalf("waitingOn = %q, want %q", on, contract.FactoryWaitingPerson)
	}
	if !since.Equal(asked) {
		t.Fatalf("waitingSince = %s, want the decision's %s", since, asked)
	}
}

// TestWaitingOnWorkerForAReadyItemWhoseMergeIsUnderWay proves a ready item the
// person has already completed — its merge batch is authorized and active — is
// no longer the person's move: the factory is merging it. Before, the ready
// rule reported it as waiting on the person, so pressing Complete and merge
// moved the item into Waiting on you.
func TestWaitingOnWorkerForAReadyItemWhoseMergeIsUnderWay(t *testing.T) {
	x := newWaitingFixture(t)
	ready := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	authorized := time.Date(2026, 12, 12, 8, 30, 0, 0, time.UTC)
	i := statusItem(t, x.store, "ready-merging", func(dst *FactoryItem) error {
		dst.State = "ready"
		dst.Effects = []FactoryEffect{{ID: "effect-ready", Kind: "set_ready", Status: "completed", CreatedAt: ready}}
		dst.Completion = &FactoryCompletion{Batch: &FactoryMergeBatch{ID: "batch-1", RequestID: "req-1", State: "active", Steps: []FactoryMergeStep{
			{RepoID: "repo", Number: 1, NodeID: "node-1", HeadSHA: "head", BaseRef: "main", Strategy: "squash", State: "unattempted"},
		}}}
		dst.History = []FactoryEvent{
			{At: ready, Kind: "effect_completed", EffectID: "effect-ready", Message: "set_ready"},
			{At: authorized, Kind: "completion_batch_authorized", Message: "squash merge of #1"},
		}
		return nil
	})
	on, since := x.waitingOf(t, i.ID)
	if on != contract.FactoryWaitingWorker {
		t.Fatalf("waitingOn = %q, want %q for a ready item whose merge is under way", on, contract.FactoryWaitingWorker)
	}
	if !since.Equal(authorized) {
		t.Fatalf("waitingSince = %s, want the authorization's %s", since, authorized)
	}
}
