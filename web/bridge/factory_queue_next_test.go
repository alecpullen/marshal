package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// queueNextIDs names the claim order's items, so a failure says what the queue
// answered.
func queueNextIDs(status FactoryQueueStatus) []string {
	ids := make([]string, 0, len(status.Next))
	for _, next := range status.Next {
		ids = append(ids, next.ItemID)
	}
	return ids
}

// equalIDs reports whether two id lists name the same items in the same order.
func equalIDs(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for n := range got {
		if got[n] != want[n] {
			return false
		}
	}
	return true
}

// queueEntryFor is the queue's entry for id, failing the test when the queue
// leaves the item out.
func queueEntryFor(t *testing.T, status FactoryQueueStatus, id string) FactoryQueueEntry {
	t.Helper()
	for _, entry := range status.Items {
		if entry.ItemID == id {
			return entry
		}
	}
	t.Fatalf("the queue does not list %s", id)
	return FactoryQueueEntry{}
}

// setQueuePriority gives one item a priority tier through the command the
// Studio sends.
func setQueuePriority(t *testing.T, c *FactoryController, s *FactoryStore, id, tier string) {
	t.Helper()
	cur, err := s.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	cmd := setPriorityCommand("priority-"+id, tier, "")
	cmd.ExpectedVersion = cur.Version
	if _, err := c.Command(context.Background(), id, cmd); err != nil {
		t.Fatalf("set priority %s: %v", tier, err)
	}
}

// TestFactoryQueueNextOrdersByTierThenStarted pins the claim order's comparison
// to the scheduler's own (factoryLaneBefore, lane priority design D3): the
// better effective priority first, then a started item before a fresh one, then
// the queue's own order.
func TestFactoryQueueNextOrdersByTierThenStarted(t *testing.T) {
	t.Run("a started item ahead of a fresh one in its tier", func(t *testing.T) {
		r := newLaneRig(t, 1)
		r.holder("holder")
		fresh := queueItem(t, r.c, r.s, "fresh", r.clock.advance(time.Minute))
		started := r.started("started")
		r.f.observation = finishedChecks(r.clock.at)
		r.tick()

		status := r.c.Queue()
		if got, want := queueNextIDs(status), []string{started.ID, fresh.ID}; !equalIDs(got, want) {
			t.Fatalf("next = %v, want the started item %s before the fresh one %s", got, started.ID, fresh.ID)
		}
		wantStep := []string{"spawn_reviewer", "spawn_implementer"}
		wantStarted := []bool{true, false}
		for n, next := range status.Next {
			if next.Step != wantStep[n] {
				t.Fatalf("next[%d] step = %q, want %q", n, next.Step, wantStep[n])
			}
			if next.Started != wantStarted[n] {
				t.Fatalf("next[%d] started = %v, want %v", n, next.Started, wantStarted[n])
			}
			if next.EffectivePriority != factoryNormalPriority {
				t.Fatalf("next[%d] effective priority = %q, want normal", n, next.EffectivePriority)
			}
		}
	})

	t.Run("a higher tier before both", func(t *testing.T) {
		r := newLaneRig(t, 1)
		r.holder("holder")
		fresh := queueItem(t, r.c, r.s, "fresh", r.clock.advance(time.Minute))
		started := r.started("started")
		urgent := queueItem(t, r.c, r.s, "urgent", r.clock.advance(time.Minute))
		setQueuePriority(t, r.c, r.s, urgent.ID, "urgent")
		r.f.observation = finishedChecks(r.clock.at)
		r.tick()

		status := r.c.Queue()
		want := []string{urgent.ID, started.ID, fresh.ID}
		if got := queueNextIDs(status); !equalIDs(got, want) {
			t.Fatalf("next = %v, want the urgent item, then the started one, then the fresh one: %v", got, want)
		}
		if status.Next[0].EffectivePriority != "urgent" {
			t.Fatalf("the urgent item's next entry is %q, want urgent", status.Next[0].EffectivePriority)
		}
		if status.Next[1].EffectivePriority != factoryNormalPriority || status.Next[2].EffectivePriority != factoryNormalPriority {
			t.Fatalf("the normal items' entries = %+v, want normal", status.Next[1:])
		}
	})
}

// factoryNormalPriority is the canonical normal tier, as the contract names it.
const factoryNormalPriority = "normal"

// TestFactoryQueueNextLeavesBlockedItemsOut: an item another gate holds back is
// not a claimant for a freed lane. It stays in the queue's entries with the
// reason it waits, exactly as before.
func TestFactoryQueueNextLeavesBlockedItemsOut(t *testing.T) {
	cases := []struct {
		name    string
		build   func(t *testing.T) (FactoryQueueStatus, string)
		waiting string
	}{
		{
			name: "a fresh item with an unmet need",
			build: func(t *testing.T) (FactoryQueueStatus, string) {
				r := newLaneRig(t, 1)
				r.holder("holder")
				need := queueDraft(t, r.s, "need", r.clock.advance(time.Minute))
				item := queueItem(t, r.c, r.s, "needs-it", r.clock.advance(time.Minute))
				if _, err := factoryEdgesOf(t, r.c, r.s, item.ID, "edges-"+item.ID, []string{need.ID}, nil); err != nil {
					t.Fatal(err)
				}
				r.tick()
				return r.c.Queue(), item.ID
			},
			waiting: "need",
		},
		{
			name: "a fresh item not alongside a partner holding a lane",
			build: func(t *testing.T) (FactoryQueueStatus, string) {
				r := newLaneRig(t, 1)
				holder := r.holder("holder")
				item := queueItem(t, r.c, r.s, "beside-holder", r.clock.advance(time.Minute))
				r.notAlongside(item.ID, holder.ID)
				r.tick()
				return r.c.Queue(), item.ID
			},
			waiting: "not_alongside",
		},
		{
			name: "a fresh item whose provider is paused",
			build: func(t *testing.T) (FactoryQueueStatus, string) {
				r := newLaneRig(t, 1)
				r.holder("holder")
				item := queueItem(t, r.c, r.s, "provider-held", r.clock.advance(time.Minute))
				r.c.pauseProvider(item.ID, &FactoryProviderLimitedError{Provider: "ollama-cloud", Cause: errors.New("HTTP 429")})
				r.tick()
				return r.c.Queue(), item.ID
			},
			waiting: "provider",
		},
		{
			name: "a fresh item below the disk floor",
			build: func(t *testing.T) (FactoryQueueStatus, string) {
				r := newDiskRig(t, 1<<30, 100<<30)
				item := queueItem(t, r.c, r.s, "short", r.clock.advance(time.Minute))
				r.tick()
				return r.c.Queue(), item.ID
			},
			waiting: "disk",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, id := tc.build(t)
			entry := queueEntryFor(t, status, id)
			if entry.Waiting != tc.waiting {
				t.Fatalf("entry waiting = %q, want %q", entry.Waiting, tc.waiting)
			}
			for _, next := range status.Next {
				if next.ItemID == id {
					t.Fatalf("next lists %s although it waits for %s: %+v", id, tc.waiting, status.Next)
				}
			}
		})
	}
}

// TestFactoryQueueNextLeavesRunningAndPersonWaitsOut: an item holding a lane
// (through a live worker, or a prepared lane effect) is not waiting for one,
// and an item waiting on the person is not the scheduler's to start.
func TestFactoryQueueNextLeavesRunningAndPersonWaitsOut(t *testing.T) {
	r := newLaneRig(t, 2)
	live := r.holder("live")
	person := queueItem(t, r.c, r.s, "person", r.clock.advance(time.Minute))
	cur := r.get(person.ID)
	if _, err := r.s.Update(person.ID, "ask", cur.Version, json.RawMessage(`{"ask":true}`), func(dst *FactoryItem) error {
		dst.State = "needs_input"
		factoryDecision(dst, "question", "which way?", r.clock.at)
		return nil
	}, r.clock.advance(time.Second)); err != nil {
		t.Fatal(err)
	}
	r.tick()
	// A prepared spawn holds its lane from the moment it is prepared, so it is
	// not waiting for one either.
	prepared := scheduleFixture(t, r.c, r.s, "prepared", r.clock.advance(time.Minute), func(dst *FactoryItem) {
		dst.State = "preparing"
		dst.Effects = []FactoryEffect{{ID: "spawn-prepared", Kind: "spawn", Status: "prepared", WorkerRole: "implementer", CreatedAt: r.clock.at}}
	})

	status := r.c.Queue()
	if status.Held != 2 {
		t.Fatalf("held = %d, want the live worker and the prepared spawn", status.Held)
	}
	if status.Free != 0 {
		t.Fatalf("free = %d, want no lane free behind the two holders", status.Free)
	}
	if len(status.Next) != 0 {
		t.Fatalf("next = %+v, want nothing claiming a lane", status.Next)
	}
	for _, id := range []string{live.ID, prepared.ID, person.ID} {
		if queueEntryFor(t, status, id).Lane && id != prepared.ID && id != live.ID {
			t.Fatalf("%s is reported on a lane", id)
		}
	}
	if got := queueEntryFor(t, status, person.ID).Waiting; got != "person" {
		t.Fatalf("the person wait = %q, want person", got)
	}
}

// TestFactoryQueueReportsFreeLanes: Free is the lanes the host runs less the
// lanes an item holds now, and never below zero.
func TestFactoryQueueReportsFreeLanes(t *testing.T) {
	r := newLaneRig(t, 2)
	if got := r.c.Queue().Free; got != 2 {
		t.Fatalf("free with nothing running = %d, want 2", got)
	}
	r.holder("one")
	if got := r.c.Queue().Free; got != 1 {
		t.Fatalf("free behind one holder = %d, want 1", got)
	}
	// A journal holding more lanes than the host runs reports none free, never
	// a negative count.
	r2 := newLaneRig(t, 1)
	r2.holder("a")
	r2.holder("b")
	status := r2.c.Queue()
	if status.Held < 2 || status.Lanes != 1 {
		t.Fatalf("lanes = %d, held = %d, want one lane and two holders", status.Lanes, status.Held)
	}
	if status.Free != 0 {
		t.Fatalf("free behind more holders than lanes = %d, want 0", status.Free)
	}
}

// TestFactoryQueueNextMatchesTheOrderTheSchedulerHandsLanesOut drives a pass
// with one lane freed and checks that the item the scheduler started is the
// claim order's first: the route cannot promise an order the scheduler does
// not keep.
func TestFactoryQueueNextMatchesTheOrderTheSchedulerHandsLanesOut(t *testing.T) {
	t.Run("a started item before a fresh one in its tier", func(t *testing.T) {
		r := newLaneRig(t, 1)
		holder := r.holder("holder")
		fresh := queueItem(t, r.c, r.s, "fresh", r.clock.advance(time.Minute))
		started := r.started("started")
		r.f.observation = finishedChecks(r.clock.at)
		r.tick()

		status := r.c.Queue()
		if len(status.Next) == 0 || status.Next[0].ItemID != started.ID {
			t.Fatalf("next = %+v, want the started item %s first", status.Next, started.ID)
		}
		r.release(holder.ID)
		r.tick()
		if !r.reviewerSpawned(started.ID) {
			t.Fatalf("the scheduler did not start the item next named first: %+v", r.get(started.ID).Effects)
		}
		if r.holdsLive(fresh.ID) {
			t.Fatal("the fresh item took the lane next named for the started item")
		}
	})

	t.Run("a higher tier before both", func(t *testing.T) {
		r := newLaneRig(t, 1)
		holder := r.holder("holder")
		started := r.started("started")
		urgent := queueItem(t, r.c, r.s, "urgent", r.clock.advance(time.Minute))
		setQueuePriority(t, r.c, r.s, urgent.ID, "urgent")
		r.f.observation = finishedChecks(r.clock.at)
		r.tick()

		status := r.c.Queue()
		if len(status.Next) == 0 || status.Next[0].ItemID != urgent.ID {
			t.Fatalf("next = %+v, want the urgent item %s first", status.Next, urgent.ID)
		}
		r.release(holder.ID)
		r.tick()
		if !r.holdsLive(urgent.ID) {
			t.Fatalf("the scheduler did not start the item next named first: %+v", r.get(urgent.ID))
		}
		if r.reviewerSpawned(started.ID) {
			t.Fatal("the started item took the lane ahead of the urgent one")
		}
	})
}
