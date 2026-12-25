package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

// softStartParent shapes an item as a parent parked on the person whose delivery
// pull request publishes head, or publishes none when head is empty.
func softStartParent(t *testing.T, f *stackFixture, item FactoryItem, head string) FactoryItem {
	t.Helper()
	saved, err := f.store.Update(item.ID, "soft-parent-"+item.ID, item.Version, json.RawMessage(`{"softParent":true}`), func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{ID: "decision-" + dst.ID, Kind: "worker_failed", Reason: "the worker failed"}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: f.base, HeadSHA: "round-head"}}
		dst.PRs = []FactoryPR{{Number: 1, NodeID: "node-" + dst.ID, HeadRef: dst.Branch, BaseRef: "main", HeadSHA: head, BaseSHA: f.base, State: "open", Draft: true}}
		return nil
	}, f.now)
	if err != nil {
		t.Fatalf("shape soft-start parent %s: %v", item.Title, err)
	}
	return saved
}

// softStartActions answers the actions the status route serves for one item.
func softStartActions(t *testing.T, f *stackFixture, itemID string) []string {
	t.Helper()
	api := &factoryAPI{store: f.store, controller: f.ctrl}
	status, ok := api.Statuses(context.Background()).Statuses[itemID]
	if !ok {
		t.Fatalf("the status route serves no status for %s", itemID)
	}
	return status.Actions
}

// TestSoftStartBranchesFromPublishedNeedHead proves soft_start stacks a queued
// item on its blocking need's published pull request head, keeps the need edge,
// and lets the item spawn on that head while the need is still unmerged.
func TestSoftStartBranchesFromPublishedNeedHead(t *testing.T) {
	f := newStackFixture(t)
	need := f.queue("need")
	dependent := f.queue("dependent", need.ID)
	needHead := f.branch(need, "docs/need.md", "the need\n")
	need = softStartParent(t, f, need, needHead)

	if actions := softStartActions(t, f, dependent.ID); !factoryActionOffered(actions, "soft_start") {
		t.Fatalf("a queued item blocked on a published need head offers %v, want soft_start", actions)
	}
	started, err := f.ctrl.Command(context.Background(), dependent.ID, FactoryCommand{
		Kind: "soft_start", RequestID: "soft-start-" + dependent.ID, ExpectedVersion: dependent.Version,
	})
	if err != nil {
		t.Fatalf("soft_start: %v", err)
	}
	if !historyHas(started, "soft_started") {
		t.Fatalf("soft_start journalled no soft_started event: %+v", started.History)
	}
	if len(started.Needs) != 1 || started.Needs[0] != need.ID {
		t.Fatalf("soft_start dropped the need edge: needs = %v, want [%s]", started.Needs, need.ID)
	}
	if started.Stack == nil {
		t.Fatal("soft_start journalled no stack base")
	}
	if started.Stack.Kind != factoryStackNeed || started.Stack.BaseBranch != need.Branch || started.Stack.State != factoryStackStacked {
		t.Fatalf("stack = %+v, want a stacked need on %s", started.Stack, need.Branch)
	}
	if len(started.Stack.Needs) != 1 || started.Stack.Needs[0].ItemID != need.ID || started.Stack.Needs[0].HeadSHA != needHead || started.Stack.Needs[0].Merged {
		t.Fatalf("stack needs = %+v, want %s at %s", started.Stack.Needs, need.ID, needHead)
	}
	if started.BaseSHA != needHead {
		t.Fatalf("base sha = %q, want the need's published head %q", started.BaseSHA, needHead)
	}

	spawned := f.schedule(started)
	if len(spawned.Effects) == 0 || spawned.Effects[0].Kind != "spawn" {
		t.Fatalf("the soft-started item derived %+v, want a spawn", spawned.Effects)
	}
	if spawned.Effects[0].ExpectedBase != needHead {
		t.Fatalf("the spawn expects base %q, want the need's published head %q", spawned.Effects[0].ExpectedBase, needHead)
	}
}

// TestSoftStartRefusesParentWithoutPublishedHead proves soft_start is not
// offered, and is refused, when the blocking need has no published pull request
// head. A round's head is not a published pull request head.
func TestSoftStartRefusesParentWithoutPublishedHead(t *testing.T) {
	f := newStackFixture(t)
	need := f.queue("need")
	dependent := f.queue("dependent", need.ID)
	need = softStartParent(t, f, need, "")

	if actions := softStartActions(t, f, dependent.ID); factoryActionOffered(actions, "soft_start") {
		t.Fatalf("a need without a published head offered %v, want no soft_start", actions)
	}
	_, err := f.ctrl.Command(context.Background(), dependent.ID, FactoryCommand{
		Kind: "soft_start", RequestID: "soft-start-" + dependent.ID, ExpectedVersion: dependent.Version,
	})
	if err == nil || !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("soft_start = %v, want ErrFactoryConflict", err)
	}
	saved, getErr := f.store.Get(dependent.ID)
	if getErr != nil {
		t.Fatal(getErr)
	}
	if saved.Stack != nil || saved.BaseSHA != "" || historyHas(saved, "soft_started") {
		t.Fatalf("the refused soft_start changed the item: stack=%+v base=%q history=%+v", saved.Stack, saved.BaseSHA, saved.History)
	}
}

// TestSoftStartStillBlocksReadyUntilNeedMerges proves the soft-start override
// keeps hard merge-gating: even at a reviewed, green ready boundary the item
// derives no set_ready while its need is unmerged, and goes ready only after the
// need merges.
func TestSoftStartStillBlocksReadyUntilNeedMerges(t *testing.T) {
	f := newStackFixture(t)
	need := f.queue("need")
	dependent := f.queue("dependent", need.ID)
	needHead := f.branch(need, "docs/need.md", "the need\n")
	need = softStartParent(t, f, need, needHead)
	started, err := f.ctrl.Command(context.Background(), dependent.ID, FactoryCommand{
		Kind: "soft_start", RequestID: "soft-start-" + dependent.ID, ExpectedVersion: dependent.Version,
	})
	if err != nil {
		t.Fatalf("soft_start: %v", err)
	}

	// Shape the soft-started item as reviewed and green, at the ready boundary.
	shaped, err := f.store.Update(started.ID, "reviewed-"+started.ID, started.Version, json.RawMessage(`{"reviewed":true}`), func(dst *FactoryItem) error {
		dst.State = "reviewing"
		dst.PRs = []FactoryPR{{Number: 1, NodeID: "node-" + dst.ID, HeadRef: dst.Branch, BaseRef: factoryPRBase(*dst), HeadSHA: "head", BaseSHA: needHead, State: "open", Draft: true}}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: needHead, HeadSHA: "head", CI: &FactoryCI{HeadSHA: "head", Complete: true}, Review: &FactoryReport{Outcome: "complete", InputsAccessible: true, BaseSHA: needHead, HeadSHA: "head", Findings: []ReviewFinding{}}}}
		dst.Effects = []FactoryEffect{{ID: "park", Kind: "park", WorkerRole: "reviewer", Status: "completed"}}
		return nil
	}, f.now)
	if err != nil {
		t.Fatalf("shape the reviewed soft-started item: %v", err)
	}
	p := shaped.PRs[0]
	ci := FactoryCI{HeadSHA: "head", Complete: true}
	next, e, err := advanceFactoryGated(f.ctrl.factoryNeedView(), shaped, FactoryObservation{PR: &p, CI: &ci}, f.now, nil, nil)
	if err != nil {
		t.Fatalf("derive with the need unmerged: %v", err)
	}
	if e != nil && e.Kind == "set_ready" {
		t.Fatalf("soft start derived set_ready while its need is unmerged: %+v", e)
	}
	if next.State == "ready" {
		t.Fatalf("soft start let the item become ready while its need is unmerged: %+v", next)
	}

	// The need merges: the ready gate opens once more.
	need = f.merged(need, needHead)
	f.ctrl.noteItem(need)
	if !factoryReadyNeedsMet(f.ctrl.factoryNeedView(), shaped) {
		t.Fatal("the ready gate stayed closed after the need merged")
	}
}

// TestSoftStartQueueContextAgreesWithScheduler proves the queue context
// applies the same soft-start bypass as the scheduler's queued gate: after
// soft_start the item is neither waiting on its unmerged need nor left out of
// the lane claim order, and before it both read the need wait.
func TestSoftStartQueueContextAgreesWithScheduler(t *testing.T) {
	f := newStackFixture(t)
	need := f.queue("need")
	dependent := f.queue("dependent", need.ID)
	needHead := f.branch(need, "docs/need.md", "the need\n")
	need = softStartParent(t, f, need, needHead)

	if reason, _ := f.ctrl.newQueueContext().waiting(dependent); reason != "need" {
		t.Fatalf("before soft_start, waiting = %q, want need", reason)
	}
	if _, ok := f.ctrl.newQueueContext().laneClaimant(dependent); ok {
		t.Fatal("before soft_start, a queued dependent blocked on its need was a lane claimant")
	}

	started, err := f.ctrl.Command(context.Background(), dependent.ID, FactoryCommand{
		Kind: "soft_start", RequestID: "soft-start-" + dependent.ID, ExpectedVersion: dependent.Version,
	})
	if err != nil {
		t.Fatalf("soft_start: %v", err)
	}
	q := f.ctrl.newQueueContext()
	if reason, _ := q.waiting(started); reason == "need" {
		t.Fatalf("after soft_start, waiting = %q, want no need wait", reason)
	}
	if _, ok := q.laneClaimant(started); !ok {
		t.Fatal("after soft_start, the soft-started item is not a lane claimant")
	}
}

// TestSoftStartClearedWhenNeedsChange proves a later set_edges or drop_need
// clears the soft-start override: the bypass, the stack base it recorded and
// the base sha go with the edge the person re-pointed or dropped, and the item
// waits on its needs again.
func TestSoftStartClearedWhenNeedsChange(t *testing.T) {
	t.Run("set_edges", func(t *testing.T) {
		f := newStackFixture(t)
		need := f.queue("need")
		other := f.queue("other")
		dependent := f.queue("dependent", need.ID)
		need = softStartParent(t, f, need, f.branch(need, "docs/need.md", "the need\n"))
		started, err := f.ctrl.Command(context.Background(), dependent.ID, FactoryCommand{
			Kind: "soft_start", RequestID: "soft-start-" + dependent.ID, ExpectedVersion: dependent.Version,
		})
		if err != nil {
			t.Fatalf("soft_start: %v", err)
		}
		repointed, err := factoryEdgesOf(t, f.ctrl, f.store, started.ID, "repoint-need", []string{other.ID}, nil)
		if err != nil {
			t.Fatalf("set_edges: %v", err)
		}
		if factorySoftStarted(repointed) || !historyHas(repointed, "soft_start_cleared") {
			t.Fatalf("set_edges did not clear the soft-start override: %+v", repointed.History)
		}
		if repointed.Stack != nil || repointed.BaseSHA != "" {
			t.Fatalf("set_edges kept the soft-start base: stack=%+v base=%q", repointed.Stack, repointed.BaseSHA)
		}
		q := f.ctrl.newQueueContext()
		if reason, _ := q.waiting(repointed); reason != "need" {
			t.Fatalf("after set_edges, waiting = %q, want need", reason)
		}
		if _, ok := q.laneClaimant(repointed); ok {
			t.Fatal("after set_edges, the item stayed a lane claimant despite its new unmerged need")
		}
	})
	t.Run("drop_need", func(t *testing.T) {
		f := newStackFixture(t)
		need := f.queue("need")
		dependent := f.queue("dependent", need.ID)
		need = softStartParent(t, f, need, f.branch(need, "docs/need.md", "the need\n"))
		started, err := f.ctrl.Command(context.Background(), dependent.ID, FactoryCommand{
			Kind: "soft_start", RequestID: "soft-start-" + dependent.ID, ExpectedVersion: dependent.Version,
		})
		if err != nil {
			t.Fatalf("soft_start: %v", err)
		}
		dropped, err := f.ctrl.Command(context.Background(), started.ID, FactoryCommand{
			Kind: "drop_need", RequestID: "drop-need", ExpectedVersion: started.Version,
			Queue: &FactoryQueueCommand{ItemID: need.ID},
		})
		if err != nil {
			t.Fatalf("drop_need: %v", err)
		}
		if factorySoftStarted(dropped) || !historyHas(dropped, "soft_start_cleared") {
			t.Fatalf("drop_need did not clear the soft-start override: %+v", dropped.History)
		}
		if dropped.Stack != nil || dropped.BaseSHA != "" {
			t.Fatalf("drop_need kept the soft-start base: stack=%+v base=%q", dropped.Stack, dropped.BaseSHA)
		}
		q := f.ctrl.newQueueContext()
		if reason, _ := q.waiting(dropped); reason != "" {
			t.Fatalf("after drop_need, waiting = %q, want no wait", reason)
		}
		if _, ok := q.laneClaimant(dropped); !ok {
			t.Fatal("after drop_need, the item with no needs is not a lane claimant")
		}
	})
}
