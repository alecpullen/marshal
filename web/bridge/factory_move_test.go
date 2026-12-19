package bridge

import (
	"context"
	"errors"
	"testing"
	"time"
)

// movedItemDraft creates and approves an item ready to be moved between
// rounds: placed on the local host, its latest round published, its worker
// parked and its last step completed.
func movedItemDraft(t *testing.T, r *hostLaneRig, name string, root string, workerRunning bool) FactoryItem {
	t.Helper()
	item := r.approve(r.draft(name, root, factoryHostAny, nil, true, ""))
	item = r.shape(item.ID, "published-"+name, func(dst *FactoryItem) {
		dst.State = "checking"
		dst.Placement = &FactoryPlacement{InstanceID: "local-inst", Name: "local", At: r.clock.at}
		dst.Rounds = []FactoryRound{{
			Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "published-head",
			StartedAt: r.clock.at, FinishedAt: r.clock.at,
		}}
		dst.Workers = []FactoryWorker{{
			AgentID: "implementer-" + name, SessionID: "session-" + name,
			Role: "implementer", SpawnEffectID: "spawn-" + name, Host: "local", Parked: !workerRunning,
		}}
		dst.Effects = []FactoryEffect{{
			ID: "stack-" + name, Kind: "stack", Status: "completed",
			WorkerRole: "implementer", Round: 0, ApprovalRevision: 1,
			Outcome: &FactoryOutcome{EffectID: "stack-" + name, Confirmed: true, BaseSHA: "base"},
		}}
	})
	return item
}

// TestMoveRefusedWhileAWorkerRuns is task 4's admission rule: a move is
// refused while a worker is running (multi-host factory design H5,
// decision 5). The placement, the history and the old host stay as they were.
func TestMoveRefusedWhileAWorkerRuns(t *testing.T) {
	r := newHostLaneRig(t, map[string]int{"local": 4, "box": 4})
	root := t.TempDir()
	r.report("local", 4, []string{root}, nil, "local-inst")
	r.report("box", 4, []string{root}, nil, "box-inst")
	r.refresh()

	item := movedItemDraft(t, r, "running", root, true)
	_, err := r.c.Command(context.Background(), item.ID, FactoryCommand{
		RequestID: "move-running", Kind: "move", ExpectedVersion: item.Version,
		Move: &FactoryMoveCommand{Host: "box"},
	})
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("move while a worker runs answered %v, want ErrFactoryConflict", err)
	}
	got := r.get(item.ID)
	if got.Placement == nil || got.Placement.Name != "local" {
		t.Fatalf("the refused move changed the placement: %+v", got.Placement)
	}
	for _, ev := range got.History {
		if ev.Kind == "move" {
			t.Fatalf("the refused move was journalled: %+v", ev)
		}
	}
	for _, call := range r.hosts["local"].calls {
		if call == "Release" {
			t.Fatalf("the refused move asked the old host to release: %v", r.hosts["local"].calls)
		}
	}
}

// TestMovedItemStartsFreshFromItsPublishedHead is task 4's move: admitted
// between rounds when the latest round is published and no worker runs, it
// records the new placement, asks the old host to release, and the next spawn
// on the new host starts fresh from the published head (multi-host factory
// design H5, decision 5).
func TestMovedItemStartsFreshFromItsPublishedHead(t *testing.T) {
	r := newHostLaneRig(t, map[string]int{"local": 4, "box": 4})
	root := t.TempDir()
	r.report("local", 4, []string{root}, nil, "local-inst")
	r.report("box", 4, []string{root}, nil, "box-inst")
	r.refresh()

	item := movedItemDraft(t, r, "moving", root, false)
	// The item's fixture advanced the clock past the capacity cadence, so the
	// home reads its hosts' reports fresh before the move.
	r.refresh()
	moved, err := r.c.Command(context.Background(), item.ID, FactoryCommand{
		RequestID: "move-moving", Kind: "move", ExpectedVersion: item.Version,
		Move: &FactoryMoveCommand{Host: "box"},
	})
	if err != nil {
		t.Fatalf("move: %v", err)
	}
	if moved.Placement == nil || moved.Placement.Name != "box" || moved.Placement.InstanceID != "box-inst" {
		t.Fatalf("placement after move = %+v, want box (box-inst)", moved.Placement)
	}
	if len(moved.Workers) != 0 {
		t.Fatalf("the move kept the old host's workers: %+v", moved.Workers)
	}
	if host := factoryItemHost(moved); host != "box" {
		t.Fatalf("the moved item's effects run on %q, want box", host)
	}
	movedEvent := false
	for _, ev := range moved.History {
		if ev.Kind == "move" {
			movedEvent = true
		}
	}
	if !movedEvent {
		t.Fatalf("the move was not journalled in the history: %+v", moved.History)
	}
	released := false
	for _, call := range r.hosts["local"].calls {
		if call == "Release" {
			released = true
		}
	}
	if !released {
		t.Fatalf("the old host was not asked to release: %v", r.hosts["local"].calls)
	}

	// The next spawn on the new host starts fresh from the published head.
	r.refresh()
	r.tick()
	got := r.get(item.ID)
	var spawn *FactoryEffect
	for n := range got.Effects {
		if got.Effects[n].Kind == "resume" {
			t.Fatalf("the moved item resumed an old worker: %+v", got.Effects)
		}
		if got.Effects[n].Kind == "spawn" {
			spawn = &got.Effects[n]
		}
	}
	if spawn == nil {
		t.Fatalf("the moved item prepared no spawn on its new host: %+v", got.Effects)
	}
	if spawn.ExpectedHead != "published-head" {
		t.Fatalf("the spawn's expected head = %q, want the published head %q", spawn.ExpectedHead, "published-head")
	}
	if spawn.Worker != nil {
		t.Fatalf("the spawn reuses an old worker: %+v", spawn.Worker)
	}
	if host := factoryItemHost(got); host != "box" {
		t.Fatalf("the spawn's host = %q, want box", host)
	}
	if got.Placement == nil || got.Placement.Name != "box" {
		t.Fatalf("the moved item's placement = %+v, want box", got.Placement)
	}
	if wait := r.queueEntryOf(item.ID).Waiting; wait == factoryWaitHost {
		t.Fatalf("the moved item still reports waiting on no eligible host")
	}
	_ = time.Second
}
