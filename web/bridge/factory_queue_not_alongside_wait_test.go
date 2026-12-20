package bridge

import (
	"encoding/json"
	"testing"
	"time"
)

// notAlongsideWaitRig is a two-lane factory and one queued item named peer, so
// a not-alongside partner in a wait-only state can be joined to it without the
// lane count being the gate.
func notAlongsideWaitRig(t *testing.T) (*laneRig, FactoryItem) {
	t.Helper()
	r := newLaneRig(t, 2)
	peer := queueItem(t, r.c, r.s, "peer", r.clock.advance(time.Minute))
	return r, peer
}

// notAlongsideWaitMutate reshapes an item through the store, the way a journal
// holds it after a state change.
func notAlongsideWaitMutate(t *testing.T, r *laneRig, id, requestID string, change func(*FactoryItem)) FactoryItem {
	t.Helper()
	cur := r.get(id)
	saved, err := r.s.Update(id, requestID, cur.Version, json.RawMessage(`{"change":true}`), func(dst *FactoryItem) error {
		change(dst)
		return nil
	}, r.clock.advance(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// assertNotAlongsideReleased proves a holder in a wait-only state does not hold
// its not-alongside lane: the peer joined to it is neither reported as waiting
// for it nor left out of the queue's claim order.
func assertNotAlongsideReleased(t *testing.T, r *laneRig, peer, holder FactoryItem) {
	t.Helper()
	if factoryHoldsNotAlongsideLane(holder) {
		t.Fatalf("holder in state %q holds its not-alongside lane, want released", holder.State)
	}
	if got := r.c.factoryNotAlongsideLaneHeld(peer.ID); got != "" {
		t.Fatalf("not-alongside holder = %q, want none", got)
	}
	q := r.c.newQueueContext()
	if got := q.notAlongsideLaneHeld(peer.ID); got != "" {
		t.Fatalf("queue's not-alongside holder = %q, want none", got)
	}
	if on := q.notAlongsideBlocked(peer); len(on) != 0 {
		t.Fatalf("queue blocks peer on not-alongside %v, want none", on)
	}
	entry := r.queueEntryOf(peer.ID)
	if entry.Waiting == "not_alongside" || len(entry.On) != 0 {
		t.Fatalf("queue entry = %+v, want no not-alongside wait", entry)
	}
	status := r.c.Queue()
	for _, next := range status.Next {
		if next.ItemID == peer.ID {
			return
		}
	}
	t.Fatalf("peer is not in the queue's claim order: %+v", status.Next)
}

// assertNotAlongsideHeld proves a partner that holds its not-alongside lane
// blocks the peer joined to it, naming the holder it waits for.
func assertNotAlongsideHeld(t *testing.T, r *laneRig, peer, holder FactoryItem) {
	t.Helper()
	if !factoryHoldsNotAlongsideLane(holder) {
		t.Fatalf("holder in state %q does not hold its not-alongside lane, want held", holder.State)
	}
	if got := r.c.factoryNotAlongsideLaneHeld(peer.ID); got != holder.ID {
		t.Fatalf("not-alongside holder = %q, want %s", got, holder.ID)
	}
	q := r.c.newQueueContext()
	if got := q.notAlongsideLaneHeld(peer.ID); got != holder.ID {
		t.Fatalf("queue's not-alongside holder = %q, want %s", got, holder.ID)
	}
	if on := q.notAlongsideBlocked(peer); len(on) != 1 || on[0] != holder.ID {
		t.Fatalf("not-alongside blocked on %v, want [%s]", on, holder.ID)
	}
	entry := r.queueEntryOf(peer.ID)
	if entry.Waiting != "not_alongside" || len(entry.On) != 1 || entry.On[0] != holder.ID {
		t.Fatalf("queue entry = %+v, want not_alongside on %s", entry, holder.ID)
	}
	status := r.c.Queue()
	for _, next := range status.Next {
		if next.ItemID == peer.ID {
			t.Fatalf("peer is in the queue's claim order although %s holds its not-alongside lane", holder.ID)
		}
	}
}

// TestNotAlongsideReleasedDuringChecking: an item waiting on its checks holds no
// not-alongside lane, so the peer joined to it is not gated on it.
func TestNotAlongsideReleasedDuringChecking(t *testing.T) {
	r, peer := notAlongsideWaitRig(t)
	holder := scheduleFixture(t, r.c, r.s, "checking-holder", r.clock.advance(time.Minute), scheduleLiveImplementer)
	r.notAlongside(peer.ID, holder.ID)
	assertNotAlongsideReleased(t, r, peer, holder)
}

// TestNotAlongsideReleasedDuringReady: an item at ready holds no not-alongside
// lane, even with a live worker, so the peer joined to it is not gated on it.
func TestNotAlongsideReleasedDuringReady(t *testing.T) {
	r, peer := notAlongsideWaitRig(t)
	holder := scheduleFixture(t, r.c, r.s, "ready-holder", r.clock.advance(time.Minute), func(dst *FactoryItem) {
		dst.State = "ready"
		dst.Stage = "create_pr"
		dst.Workers = []FactoryWorker{{AgentID: "implementer-" + dst.ID, SessionID: "session-" + dst.ID, Role: "implementer"}}
		dst.Effects = []FactoryEffect{{ID: "set-ready-" + dst.ID, Kind: "set_ready", Status: "completed"}}
	})
	r.notAlongside(holder.ID, peer.ID)
	assertNotAlongsideReleased(t, r, peer, holder)
}

// TestNotAlongsideReleasedDuringNeedsInput: an item waiting for the person
// holds no not-alongside lane, even with a live worker.
func TestNotAlongsideReleasedDuringNeedsInput(t *testing.T) {
	r, peer := notAlongsideWaitRig(t)
	holder := scheduleFixture(t, r.c, r.s, "needs-input-holder", r.clock.advance(time.Minute), func(dst *FactoryItem) {
		dst.Workers = []FactoryWorker{{AgentID: "implementer-" + dst.ID, SessionID: "session-" + dst.ID, Role: "implementer"}}
		dst.Effects = []FactoryEffect{{ID: "implement-" + dst.ID, Kind: "implement", Status: "completed", WorkerRole: "implementer"}}
		factoryDecision(dst, "question", "which branch?", r.clock.at)
	})
	r.notAlongside(peer.ID, holder.ID)
	assertNotAlongsideReleased(t, r, peer, holder)
}

// TestNotAlongsideHeldWhileImplementingOrRepairing: an item actively mutating
// or executing a worker turn holds its not-alongside lane, even with no live
// worker.
func TestNotAlongsideHeldWhileImplementingOrRepairing(t *testing.T) {
	for _, state := range []string{"implementing", "repairing"} {
		t.Run(state, func(t *testing.T) {
			r, peer := notAlongsideWaitRig(t)
			holder := scheduleFixture(t, r.c, r.s, state+"-holder", r.clock.advance(time.Minute), func(dst *FactoryItem) {
				dst.State = state
				dst.Workers = []FactoryWorker{{AgentID: "implementer-" + dst.ID, SessionID: "session-" + dst.ID, Role: "implementer", Parked: true}}
				dst.Effects = []FactoryEffect{{ID: "spawn-" + dst.ID, Kind: "spawn", Status: "completed", WorkerRole: "implementer"}}
			})
			r.notAlongside(peer.ID, holder.ID)
			assertNotAlongsideHeld(t, r, peer, holder)
		})
	}
}

// TestNotAlongsideHeldWhileMutatingEffectInFlight: a mutating effect in
// prepared, dispatched or uncertain status holds the not-alongside lane even in a
// wait-only state.
func TestNotAlongsideHeldWhileMutatingEffectInFlight(t *testing.T) {
	for _, kind := range []string{"spawn", "resume", "seed", "implement", "restack", "publish", "review", "describe"} {
		for _, status := range []string{"prepared", "dispatched", "uncertain"} {
			t.Run(kind+"/"+status, func(t *testing.T) {
				r, peer := notAlongsideWaitRig(t)
				holder := scheduleFixture(t, r.c, r.s, "effect-holder", r.clock.advance(time.Minute), func(dst *FactoryItem) {
					dst.State = "checking"
					dst.Workers = []FactoryWorker{{AgentID: "implementer-" + dst.ID, SessionID: "session-" + dst.ID, Role: "implementer", Parked: true}}
					dst.Effects = []FactoryEffect{{ID: kind + "-" + dst.ID, Kind: kind, Status: status, WorkerRole: "implementer"}}
				})
				r.notAlongside(peer.ID, holder.ID)
				assertNotAlongsideHeld(t, r, peer, holder)
			})
		}
	}
}

// TestNotAlongsideSymmetricWhenPeerReentersRepairing: a not-alongside edge
// blocks both directions, whichever side it is written on, when the peer reenters
// repairing while the other item waits.
func TestNotAlongsideSymmetricWhenPeerReentersRepairing(t *testing.T) {
	for _, tc := range []struct {
		name string
		edge func(r *laneRig, waiting, peer FactoryItem)
	}{
		{"edge on the waiting item", func(r *laneRig, waiting, peer FactoryItem) { r.notAlongside(waiting.ID, peer.ID) }},
		{"edge on the repairing peer", func(r *laneRig, waiting, peer FactoryItem) { r.notAlongside(peer.ID, waiting.ID) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newLaneRig(t, 2)
			waiting := queueItem(t, r.c, r.s, "waiting", r.clock.advance(time.Minute))
			peer := r.started("peer")
			tc.edge(r, waiting, peer)
			// The peer is checking, so it holds no not-alongside lane yet.
			assertNotAlongsideReleased(t, r, waiting, peer)

			repaired := notAlongsideWaitMutate(t, r, peer.ID, "reenter-repairing", func(dst *FactoryItem) {
				dst.State = "repairing"
			})
			assertNotAlongsideHeld(t, r, waiting, repaired)
		})
	}
}
