package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// TestFactoryRankBetweenSortsBetween holds the rank function to the promise the
// queue rests on: whatever it answers sits strictly between the ranks it was
// given, and it can always answer one more.
func TestFactoryRankBetweenSortsBetween(t *testing.T) {
	// An empty queue: a first rank, with room on both sides of it.
	first := factoryRankBetween("", "")
	if first == "" {
		t.Fatal("the open pair answered no rank")
	}
	if below := factoryRankBetween("", first); !(below < first) {
		t.Fatalf("%q was not answered below the first rank %q", below, first)
	}
	if above := factoryRankBetween(first, ""); !(above > first) {
		t.Fatalf("%q was not answered above the first rank %q", above, first)
	}
	for n := 0; n < 1000; n++ {
		ranks := []string{factoryRankBetween("", "")}
		for m := 0; m < 20; m++ {
			// Every rank the function answers is usable as either end later.
			low := factoryRankBetween("", ranks[0])
			if !(low < ranks[0]) {
				t.Fatalf("below the open low end: %q is not below %q", low, ranks[0])
			}
			high := factoryRankBetween(ranks[len(ranks)-1], "")
			if !(high > ranks[len(ranks)-1]) {
				t.Fatalf("above the open high end: %q is not above %q", high, ranks[len(ranks)-1])
			}
			ranks = append(append([]string{low}, ranks...), high)
		}
	}

	// Ten thousand insertions at one spot: the item goes just above the spot's
	// lower end, so each rank must be above the last one and below the upper end.
	lo, hi := "a", "b"
	for n := 0; n < 10000; n++ {
		next := factoryRankBetween(lo, hi)
		if !(lo < next && next < hi) {
			t.Fatalf("insertion %d: %q is not between %q and %q", n, next, lo, hi)
		}
		lo = next
	}

	// Random pairs, taken from a queue this function built, so every pair is a
	// pair a real move could ask for.
	rng := rand.New(rand.NewSource(7))
	ranks := []string{factoryRankBetween("", "")}
	for n := 0; n < 500; n++ {
		at := rng.Intn(len(ranks) + 1)
		before, after := "", ""
		if at > 0 {
			before = ranks[at-1]
		}
		if at < len(ranks) {
			after = ranks[at]
		}
		answer := factoryRankBetween(before, after)
		if answer == "" || answer <= before || (after != "" && answer >= after) {
			t.Fatalf("between %q and %q answered %q", before, after, answer)
		}
		ranks = append(ranks, "")
		copy(ranks[at+1:], ranks[at:])
		ranks[at] = answer
	}
	for n := 1; n < len(ranks); n++ {
		if ranks[n-1] >= ranks[n] {
			t.Fatalf("the queue this built is out of order at %d: %q then %q", n, ranks[n-1], ranks[n])
		}
	}
}

// TestFactoryRankBetweenNeverEqualsANeighbour proves the answer is strictly
// between and not one of the ranks it was asked about, for both open ends, an
// adjacent pair, and a pair whose common prefix is the whole lower rank.
func TestFactoryRankBetweenNeverEqualsANeighbour(t *testing.T) {
	first := factoryRankBetween("", "")
	pairs := [][2]string{
		{"", ""},
		{"", first},
		{first, ""},
		{"a", "b"},
		{"0", "1"},
		{"a", "ai"},
		{"az", "b"},
		{"z", ""},
		{"", "1"},
	}
	// Pairs grown in opposite directions from the first rank, so the alphabet's
	// edges are reached on both sides.
	before, after := first, first
	for n := 0; n < 12; n++ {
		before = factoryRankBetween("", before)
		after = factoryRankBetween(after, "")
		pairs = append(pairs, [2]string{before, after})
	}
	for _, pair := range pairs {
		before, after := pair[0], pair[1]
		answer := factoryRankBetween(before, after)
		if answer == "" {
			t.Fatalf("between %q and %q answered nothing", before, after)
		}
		if before != "" && answer == before {
			t.Fatalf("between %q and %q answered its lower neighbour", before, after)
		}
		if after != "" && answer == after {
			t.Fatalf("between %q and %q answered its upper neighbour", before, after)
		}
		// No rank this writes ends in the alphabet's smallest digit, which is
		// what leaves room between it and its own prefix next time.
		if answer[len(answer)-1] == factoryRankDigits[0] {
			t.Fatalf("between %q and %q answered %q, which ends in the smallest digit", before, after, answer)
		}
	}
}

// queueDraft creates a draft whose request identity is its own, so several
// drafts can be created in one journal.
func queueDraft(t *testing.T, s *FactoryStore, name string, now time.Time) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID = "create-" + name
	req.Title = name
	draft, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	return draft
}

// queueItem creates and approves one item through the controller's command
// path, which is what ranks it.
func queueItem(t *testing.T, c *FactoryController, s *FactoryStore, name string, now time.Time) FactoryItem {
	t.Helper()
	draft := queueDraft(t, s, name, now)
	approved, err := c.Command(context.Background(), draft.ID, FactoryCommand{RequestID: "approve-" + name, Kind: "approve", ExpectedVersion: draft.Version})
	if err != nil {
		t.Fatalf("approve %s: %v", name, err)
	}
	return approved
}

// queueOrder returns the queue's order as the bridge reads it.
func queueOrder(t *testing.T, s *FactoryStore) []FactoryItem {
	t.Helper()
	items := s.List()
	for a := 1; a < len(items); a++ {
		for b := a; b > 0 && factoryRankLess(items[b], items[b-1]); b-- {
			items[b-1], items[b] = items[b], items[b-1]
		}
	}
	return items
}

// queueIDs names the items in queue order, so a failure says which item ended
// up where.
func queueIDs(t *testing.T, s *FactoryStore) []string {
	t.Helper()
	out := []string{}
	for _, i := range queueOrder(t, s) {
		out = append(out, i.Title)
	}
	return out
}

func assertOrder(t *testing.T, s *FactoryStore, want ...string) {
	t.Helper()
	got := queueIDs(t, s)
	if len(got) != len(want) {
		t.Fatalf("queue is %v, want %v", got, want)
	}
	for n := range want {
		if got[n] != want[n] {
			t.Fatalf("queue is %v, want %v", got, want)
		}
	}
}

// factoryEdgesOf replaces an item's edges through the controller's command
// path, which is how a client sets them: the version is read first, so a test
// changes one item at a time and each command is applied to what is stored.
func factoryEdgesOf(t *testing.T, c *FactoryController, s *FactoryStore, id, requestID string, needs, notAlongside []string) (FactoryItem, error) {
	t.Helper()
	current, err := s.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return c.Command(context.Background(), id, FactoryCommand{
		RequestID: requestID, Kind: "set_edges", ExpectedVersion: current.Version,
		Queue: &FactoryQueueCommand{Needs: needs, NotAlongside: notAlongside},
	})
}

// queueStartedItem creates and approves one item, then gives it an effect, so a
// test can ask what an item that has started may still change.
func queueStartedItem(t *testing.T, c *FactoryController, s *FactoryStore, name string, now time.Time) FactoryItem {
	t.Helper()
	item := queueItem(t, c, s, name, now)
	started, err := s.Update(item.ID, "start-"+name, item.Version, json.RawMessage(`{"start":true}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Effects = []FactoryEffect{{ID: "op-" + name, Kind: "implement", Status: "prepared", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1}}
		return nil
	}, now)
	if err != nil {
		t.Fatalf("start %s: %v", name, err)
	}
	return started
}

// TestFactoryEdgeRefusesACycle proves a need may not close a loop: a two-cycle
// and a three-cycle are both refused, and the item that was refused keeps the
// edges it had.
func TestFactoryEdgeRefusesACycle(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	c := NewFactoryController(s, &loopEffects{store: s}, func() time.Time { return now })

	alpha := queueDraft(t, s, "alpha", now)
	beta := queueDraft(t, s, "beta", now)
	gamma := queueDraft(t, s, "gamma", now)

	// One edge is fine.
	if _, err := factoryEdgesOf(t, c, s, alpha.ID, "edges-alpha", []string{beta.ID}, nil); err != nil {
		t.Fatal(err)
	}
	// The second half of the pair closes it.
	if _, err := factoryEdgesOf(t, c, s, beta.ID, "edges-beta", []string{alpha.ID}, nil); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("a two-cycle was accepted: %v", err)
	}
	if saved, err := s.Get(beta.ID); err != nil || len(saved.Needs) != 0 {
		t.Fatalf("the refused need was written anyway: %+v %v", saved.Needs, err)
	}

	// A chain, and the edge that closes the three-cycle.
	if _, err := factoryEdgesOf(t, c, s, beta.ID, "edges-beta-gamma", []string{gamma.ID}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := factoryEdgesOf(t, c, s, gamma.ID, "edges-gamma", []string{alpha.ID}, nil); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("a three-cycle was accepted: %v", err)
	}
	if saved, err := s.Get(gamma.ID); err != nil || len(saved.Needs) != 0 {
		t.Fatalf("the refused need was written anyway: %+v %v", saved.Needs, err)
	}
}

// TestFactoryEdgeRefusesAnotherRepository proves an edge stays inside one
// repository: a need cannot be stacked across repositories, and not-alongside
// is about shared resources within one project's factory.
func TestFactoryEdgeRefusesAnotherRepository(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 4, 12, 30, 0, 0, time.UTC)
	c := NewFactoryController(s, &loopEffects{store: s}, func() time.Time { return now })

	mine := queueDraft(t, s, "mine", now)
	req := factoryReq()
	req.RequestID = "create-elsewhere"
	req.Title = "elsewhere"
	req.Config.RepoID = "another-repo"
	elsewhere, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := factoryEdgesOf(t, c, s, mine.ID, "edges-need", []string{elsewhere.ID}, nil); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("a need on another repository was accepted: %v", err)
	}
	if _, err := factoryEdgesOf(t, c, s, mine.ID, "edges-alongside", nil, []string{elsewhere.ID}); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("a not-alongside edge on another repository was accepted: %v", err)
	}
}

// TestFactoryEdgeRefusesItself proves an item cannot be its own neighbour in
// either direction.
func TestFactoryEdgeRefusesItself(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 4, 13, 0, 0, 0, time.UTC)
	c := NewFactoryController(s, &loopEffects{store: s}, func() time.Time { return now })

	item := queueDraft(t, s, "self", now)
	if _, err := factoryEdgesOf(t, c, s, item.ID, "edges-self-need", []string{item.ID}, nil); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("an item needed itself: %v", err)
	}
	if _, err := factoryEdgesOf(t, c, s, item.ID, "edges-self-alongside", nil, []string{item.ID}); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("an item was not alongside itself: %v", err)
	}
}

// TestFactoryEdgeRefusesAnUnknownItem proves a dangling id is refused when the
// edge is made, rather than left to fail later.
func TestFactoryEdgeRefusesAnUnknownItem(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 4, 13, 30, 0, 0, time.UTC)
	c := NewFactoryController(s, &loopEffects{store: s}, func() time.Time { return now })

	item := queueDraft(t, s, "dangling", now)
	if _, err := factoryEdgesOf(t, c, s, item.ID, "edges-unknown-need", []string{"no-such-item"}, nil); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("an unknown need was accepted: %v", err)
	}
	if _, err := factoryEdgesOf(t, c, s, item.ID, "edges-unknown-alongside", nil, []string{"no-such-item"}); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("an unknown not-alongside edge was accepted: %v", err)
	}
}

// TestFactoryDropNeedOnAStartedItemNeedsItsDecision pins decision 19's limit: a
// started item keeps its needs, so drop_need is refused there unless the item's
// own decision names that need — which is how a dependent whose need failed or
// conflicts returns to a started state of its own (factory-polish R3).
func TestFactoryDropNeedOnAStartedItemNeedsItsDecision(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 5, 11, 0, 0, 0, time.UTC)
	c := NewFactoryController(s, &loopEffects{store: s}, func() time.Time { return now })
	need := queueItem(t, c, s, "need", now)
	dependent := needsDependent(t, c, s, "dependent", need.ID, now.Add(time.Minute))
	// Started: the item has an effect of its own, so it is built on its need.
	started, err := s.Update(dependent.ID, "start-dependent", dependent.Version, json.RawMessage(`{"start":true}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Effects = []FactoryEffect{{ID: "op-" + dst.ID, Kind: "implement", Status: "prepared", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1}}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Command(context.Background(), started.ID, FactoryCommand{
		RequestID: "drop-started", Kind: "drop_need", ExpectedVersion: started.Version,
		Queue: &FactoryQueueCommand{ItemID: need.ID},
	}); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("dropping a started item's need with no decision = %v, want a conflict", err)
	}
	current, err := s.Get(started.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(current.Needs) != 1 || current.Needs[0] != need.ID {
		t.Fatalf("the refused drop_need changed the needs: %v", current.Needs)
	}

	// The decision the failed need raised names it, so that drop is allowed and
	// the started item takes the state its last completed effect implies, never
	// `queued` (factory-polish R3).
	asked, err := s.Update(started.ID, "need-failed", current.Version, json.RawMessage(`{"need_failed":true}`), func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{ID: "decision-" + dst.ID, Kind: "need_failed", Reason: "need " + need.ID + " was stopped; drop the need or stop this item to go on", NeedID: need.ID, CreatedAt: now}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	dropped, err := c.Command(context.Background(), asked.ID, FactoryCommand{
		RequestID: "drop-for-decision", Kind: "drop_need", ExpectedVersion: asked.Version,
		Queue: &FactoryQueueCommand{ItemID: need.ID},
	})
	if err != nil {
		t.Fatalf("drop_need for the decision that names the need: %v", err)
	}
	if len(dropped.Needs) != 0 || dropped.Decision != nil || dropped.State != "implementing" {
		t.Fatalf("drop_need left needs %v, decision %+v and state %q, want none, none and implementing", dropped.Needs, dropped.Decision, dropped.State)
	}
}

// TestFactoryDroppedNeedOnAStartedItemKeepsItStarted is factory-polish R3: a
// dropped need on an item that already started leaves it in a started state,
// never `queued` — where the scheduler's queued gate would strand its live
// worker while a remaining need is not failed.
func TestFactoryDroppedNeedOnAStartedItemKeepsItStarted(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	f := &loopEffects{store: s, observation: FactoryObservation{BaseSHA: "base"}}
	c := NewFactoryController(s, f, func() time.Time { return now })
	defer c.Quiesce()
	need := queueItem(t, c, s, "need", now)
	waiting := queueItem(t, c, s, "waiting", now)
	dependent := needsDependent(t, c, s, "dependent", need.ID, now.Add(time.Minute))
	edged, err := factoryEdgesOf(t, c, s, dependent.ID, "edges-dependent-second", []string{need.ID, waiting.ID}, nil)
	if err != nil {
		t.Fatalf("give dependent its second need: %v", err)
	}
	dependent = edged
	// Started: an effect of its own and a live worker that holds its lane.
	started, err := s.Update(dependent.ID, "start-dependent", dependent.Version, json.RawMessage(`{"start":true}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Workers = []FactoryWorker{{AgentID: "agent-" + dst.ID, SessionID: "session-" + dst.ID, Role: "implementer"}}
		dst.Effects = []FactoryEffect{{ID: "op-" + dst.ID, Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1}}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if !factoryHoldsLane(started) {
		t.Fatal("the fixture's live worker does not hold its lane")
	}

	// The failed need raised the decision the person answers with drop_need.
	shapeNeed(t, s, need, "closed", "", now)
	asked, err := s.Update(started.ID, "need-failed", started.Version, json.RawMessage(`{"need_failed":true}`), func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{ID: "decision-" + dst.ID, Kind: "need_failed", Reason: "need " + need.ID + " was closed without a merged delivery PR; drop the need or stop this item to go on", NeedID: need.ID, CreatedAt: now}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	dropped, err := c.Command(context.Background(), asked.ID, FactoryCommand{
		RequestID: "drop-for-decision", Kind: "drop_need", ExpectedVersion: asked.Version,
		Queue: &FactoryQueueCommand{ItemID: need.ID},
	})
	if err != nil {
		t.Fatalf("drop_need for the decision that names the need: %v", err)
	}
	if dropped.State == "queued" {
		t.Fatalf("dropping a need on a started item made it queued: %+v", dropped)
	}
	if dropped.State != "implementing" {
		t.Fatalf("the started item is %q, want the state its last completed effect implies", dropped.State)
	}
	if len(dropped.Needs) != 1 || dropped.Needs[0] != waiting.ID {
		t.Fatalf("the remaining needs are %v, want [%s]", dropped.Needs, waiting.ID)
	}

	// The remaining (waiting, not failed) need does not strand the item: the
	// scheduler derives its next step rather than returning at the queued gate.
	scheduled := startScheduled(t, c, s, dropped.ID)
	if scheduled.State == "queued" {
		t.Fatalf("the started item fell back to queued: %+v", scheduled)
	}
	if len(scheduled.Effects) <= len(dropped.Effects) && factoryHoldsLane(scheduled) {
		t.Fatalf("the remaining need stranded the item: state %q effects %d and a held lane", scheduled.State, len(scheduled.Effects))
	}
}

// TestFactoryQueueNamesAFailedNeed proves the queue reports `need` with the need
// ids even when nothing is still on its way (spec §7.1): a failed need's id is
// never lost from the reason the person reads.
func TestFactoryQueueNamesAFailedNeed(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	c := NewFactoryController(s, &loopEffects{store: s}, func() time.Time { return now })
	need := queueItem(t, c, s, "need", now)
	dependent := needsDependent(t, c, s, "dependent", need.ID, now.Add(time.Minute))
	// The need closed, and no tick has raised its decision yet: the only unmet
	// need is the failed one, and it is the id the queue must name.
	shapeNeed(t, s, need, "closed", "", now)

	status := c.Queue()
	for _, entry := range status.Items {
		if entry.ItemID != dependent.ID {
			continue
		}
		if entry.Waiting != "need" || len(entry.On) != 1 || entry.On[0] != need.ID {
			t.Fatalf("the dependent waits on %q %v, want need naming %s", entry.Waiting, entry.On, need.ID)
		}
		return
	}
	t.Fatalf("the queue does not list %s", dependent.ID)
}

// TestFactoryNeedsCannotChangeOnceStarted proves an item that has started
// keeps the needs its base was decided from, while a not-alongside edge — which
// says nothing about the base — is still refused with it.
func TestFactoryNeedsCannotChangeOnceStarted(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 4, 14, 0, 0, 0, time.UTC)
	c := NewFactoryController(s, &loopEffects{store: s}, func() time.Time { return now })

	started := queueStartedItem(t, c, s, "started", now)
	need := queueDraft(t, s, "need", now.Add(time.Minute))

	if _, err := factoryEdgesOf(t, c, s, started.ID, "edges-late-need", []string{need.ID}, nil); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("a started item moved its needs: %v", err)
	}
	// Restating the needs it already has is not a change, so a surface that
	// sends both lists on every save still succeeds.
	if _, err := factoryEdgesOf(t, c, s, started.ID, "edges-same-needs", started.Needs, nil); err != nil {
		t.Fatalf("restating a started item's needs was refused: %v", err)
	}
}

// TestFactoryNotAlongsideMayChangeWhileRunning proves the edge that only says
// which items never share a lane moves at any time, on a started item too.
func TestFactoryNotAlongsideMayChangeWhileRunning(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 4, 14, 30, 0, 0, time.UTC)
	c := NewFactoryController(s, &loopEffects{store: s}, func() time.Time { return now })

	started := queueStartedItem(t, c, s, "started", now)
	other := queueDraft(t, s, "other", now.Add(time.Minute))

	saved, err := factoryEdgesOf(t, c, s, started.ID, "edges-alongside", nil, []string{other.ID})
	if err != nil {
		t.Fatalf("a running item was refused a not-alongside edge: %v", err)
	}
	if len(saved.NotAlongside) != 1 || saved.NotAlongside[0] != other.ID {
		t.Fatalf("the item's not-alongside edges are %v, want %s", saved.NotAlongside, other.ID)
	}
	// Both lists are replaced by one command, so the same call that leaves the
	// needs alone can drop the edge again.
	saved, err = factoryEdgesOf(t, c, s, started.ID, "edges-clear", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.NotAlongside) != 0 {
		t.Fatalf("the not-alongside edge survived a replacement with none: %v", saved.NotAlongside)
	}
}

// TestFactoryConcurrentEdgesCannotMakeACycle proves the cycle rule holds under
// concurrency: two writers that each add one half of a cycle are checked under
// the store's own lock, so exactly one of them succeeds.
func TestFactoryConcurrentEdgesCannotMakeACycle(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 4, 15, 0, 0, 0, time.UTC)
	c := NewFactoryController(s, &loopEffects{store: s}, func() time.Time { return now })

	alpha := queueDraft(t, s, "alpha", now)
	beta := queueDraft(t, s, "beta", now)

	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, half := range []struct{ self, need, request string }{
		{alpha.ID, beta.ID, "edges-alpha"},
		{beta.ID, alpha.ID, "edges-beta"},
	} {
		wg.Add(1)
		go func(self, need, request string) {
			defer wg.Done()
			<-start
			_, err := factoryEdgesOf(t, c, s, self, request, []string{need}, nil)
			results <- err
		}(half.self, half.need, half.request)
	}
	close(start)
	wg.Wait()
	close(results)

	accepted, refused := 0, 0
	for err := range results {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, ErrFactoryConflict):
			refused++
		default:
			t.Fatalf("a concurrent edge answered %v, want a conflict", err)
		}
	}
	if accepted != 1 || refused != 1 {
		t.Fatalf("%d concurrent halves were accepted and %d refused, want exactly one of each", accepted, refused)
	}
	// The journal holds one edge, and it is the one the accepted half wrote.
	savedAlpha, err := s.Get(alpha.ID)
	if err != nil {
		t.Fatal(err)
	}
	savedBeta, err := s.Get(beta.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(savedAlpha.Needs)+len(savedBeta.Needs) != 1 {
		t.Fatalf("the journal holds %v and %v as needs, want one edge", savedAlpha.Needs, savedBeta.Needs)
	}
}

// TestFactoryApprovalRanksAtTheBottom proves an approval joins the end of the
// queue, and that it does so against the ranks that exist at the time — not
// against the order the items were approved in.
func TestFactoryApprovalRanksAtTheBottom(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	c := NewFactoryController(s, &loopEffects{store: s}, func() time.Time { return now })

	alpha := queueItem(t, c, s, "alpha", now)
	beta := queueItem(t, c, s, "beta", now.Add(time.Minute))
	gamma := queueItem(t, c, s, "gamma", now.Add(2*time.Minute))
	for _, i := range []FactoryItem{alpha, beta, gamma} {
		if i.Rank == "" {
			t.Fatalf("approval of %q left it unranked", i.Title)
		}
	}
	assertOrder(t, s, "alpha", "beta", "gamma")

	// A person moves the first item to the top; the next approval still joins
	// the bottom, below the item that is now last.
	if _, err := c.Command(context.Background(), gamma.ID, FactoryCommand{RequestID: "move-gamma", Kind: "rank", ExpectedVersion: gamma.Version, Queue: &FactoryQueueCommand{Before: alpha.ID}}); err != nil {
		t.Fatal(err)
	}
	assertOrder(t, s, "gamma", "alpha", "beta")
	delta := queueItem(t, c, s, "delta", now.Add(3*time.Minute))
	if delta.Rank == "" {
		t.Fatal("the fourth approval was not ranked")
	}
	assertOrder(t, s, "gamma", "alpha", "beta", "delta")
}

// TestFactoryRankCommandMovesOneItem proves a move rewrites the item that moved
// and no other: only its version and update time change, and only its rank.
func TestFactoryRankCommandMovesOneItem(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	c := NewFactoryController(s, &loopEffects{store: s}, func() time.Time { return now })

	alpha := queueItem(t, c, s, "alpha", now)
	beta := queueItem(t, c, s, "beta", now.Add(time.Minute))
	gamma := queueItem(t, c, s, "gamma", now.Add(2*time.Minute))
	assertOrder(t, s, "alpha", "beta", "gamma")

	before := map[string]FactoryItem{}
	for _, i := range s.List() {
		before[i.ID] = i
	}

	// Before a named neighbour.
	moved, err := c.Command(context.Background(), gamma.ID, FactoryCommand{RequestID: "move-before", Kind: "rank", ExpectedVersion: gamma.Version, Queue: &FactoryQueueCommand{Before: alpha.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if moved.Version != gamma.Version+1 {
		t.Fatalf("the moved item is at version %d, want %d", moved.Version, gamma.Version+1)
	}
	if !moved.ApprovedAt.Equal(gamma.ApprovedAt) {
		t.Fatalf("the move rewrote the approval time: %v, was %v", moved.ApprovedAt, gamma.ApprovedAt)
	}
	assertOrder(t, s, "gamma", "alpha", "beta")
	for _, id := range []string{alpha.ID, beta.ID} {
		after, err := s.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		was := before[id]
		if after.Version != was.Version || !after.UpdatedAt.Equal(was.UpdatedAt) {
			t.Fatalf("%q was rewritten by another item's move: version %d, was %d", after.Title, after.Version, was.Version)
		}
		wasBytes, _ := json.Marshal(was)
		afterBytes, _ := json.Marshal(after)
		if string(wasBytes) != string(afterBytes) {
			t.Fatalf("%q's record changed with another item's move:\n%s\n%s", after.Title, wasBytes, afterBytes)
		}
	}

	// After a named neighbour.
	current, err := s.Get(alpha.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Command(context.Background(), alpha.ID, FactoryCommand{RequestID: "move-after", Kind: "rank", ExpectedVersion: current.Version, Queue: &FactoryQueueCommand{After: beta.ID}}); err != nil {
		t.Fatal(err)
	}
	assertOrder(t, s, "gamma", "beta", "alpha")

	// Neither: the bottom.
	current, err = s.Get(beta.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Command(context.Background(), beta.ID, FactoryCommand{RequestID: "move-bottom", Kind: "rank", ExpectedVersion: current.Version, Queue: &FactoryQueueCommand{}}); err != nil {
		t.Fatal(err)
	}
	assertOrder(t, s, "gamma", "alpha", "beta")

	// A closed item is refused, and so is a neighbour that is closed.
	alphaNow, err := s.Get(alpha.ID)
	if err != nil {
		t.Fatal(err)
	}
	closed, err := s.Update(alpha.ID, "close", alphaNow.Version, json.RawMessage(`{"close":true}`), func(dst *FactoryItem) error {
		dst.State = "closed"
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Command(context.Background(), closed.ID, FactoryCommand{RequestID: "move-closed", Kind: "rank", ExpectedVersion: closed.Version, Queue: &FactoryQueueCommand{}}); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("a closed item was ranked: %v", err)
	}
	gammaNow, err := s.Get(gamma.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Command(context.Background(), gamma.ID, FactoryCommand{RequestID: "move-beside-closed", Kind: "rank", ExpectedVersion: gammaNow.Version, Queue: &FactoryQueueCommand{Before: closed.ID}}); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("a closed item was named as a neighbour: %v", err)
	}
	// Neither is an item the journal does not hold, nor both neighbours at once.
	if _, err := c.Command(context.Background(), gamma.ID, FactoryCommand{RequestID: "move-unknown", Kind: "rank", ExpectedVersion: gammaNow.Version, Queue: &FactoryQueueCommand{After: "no-such-item"}}); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("an unknown neighbour was accepted: %v", err)
	}
	if _, err := c.Command(context.Background(), gamma.ID, FactoryCommand{RequestID: "move-both", Kind: "rank", ExpectedVersion: gammaNow.Version, Queue: &FactoryQueueCommand{Before: beta.ID, After: alpha.ID}}); err == nil {
		t.Fatal("a placement named both neighbours")
	}
}

// TestFactoryRankSurvivesReplay proves the rank rides the journal: a reopened
// store reads the same order back.
func TestFactoryRankSurvivesReplay(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 4, 11, 0, 0, 0, time.UTC)
	c := NewFactoryController(s, &loopEffects{store: s}, func() time.Time { return now })
	alpha := queueItem(t, c, s, "alpha", now)
	beta := queueItem(t, c, s, "beta", now.Add(time.Minute))
	if _, err := c.Command(context.Background(), beta.ID, FactoryCommand{RequestID: "move", Kind: "rank", ExpectedVersion: beta.Version, Queue: &FactoryQueueCommand{Before: alpha.ID}}); err != nil {
		t.Fatal(err)
	}
	assertOrder(t, s, "beta", "alpha")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	assertOrder(t, reopened, "beta", "alpha")
}

// TestFactoryLegacyItemsKeepApprovalOrder proves an item with no rank sorts
// after every ranked one and among themselves by approval time and then id: the
// order a journal written before ranks existed replays in.
func TestFactoryLegacyItemsKeepApprovalOrder(t *testing.T) {
	first := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	second := first.Add(time.Hour)
	items := []FactoryItem{
		{ID: "c", Title: "second-c", State: "queued", ApprovedAt: second},
		{ID: "b", Title: "second-b", State: "queued", ApprovedAt: second},
		{ID: "a", Title: "first", State: "queued", ApprovedAt: first},
		{ID: "r", Title: "ranked", State: "queued", Rank: "9", ApprovedAt: second},
	}
	got := append([]FactoryItem(nil), items...)
	for a := 1; a < len(got); a++ {
		for b := a; b > 0 && factoryRankLess(got[b], got[b-1]); b-- {
			got[b-1], got[b] = got[b], got[b-1]
		}
	}
	want := []string{"ranked", "first", "second-b", "second-c"}
	for n, title := range want {
		if got[n].Title != title {
			t.Fatalf("legacy order is %v at %d, want %v", got[n].Title, n, want)
		}
	}

	// A journal written before ranks existed replays with no rank, and in the
	// order its approval times give.
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	legacy := []FactoryItem{}
	for n, name := range []string{"alpha", "beta", "gamma"} {
		draft := queueDraft(t, s, name, first.Add(time.Duration(n)*time.Minute))
		item, err := s.Update(draft.ID, "approve-"+name, draft.Version, json.RawMessage(`{"kind":"approve"}`), func(dst *FactoryItem) error {
			// Exactly what an approval wrote before ranks existed: no Rank.
			req := factoryReq()
			dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: dst.CreatedAt}}
			dst.State = "queued"
			dst.ApprovedAt = dst.CreatedAt
			return nil
		}, first)
		if err != nil {
			t.Fatal(err)
		}
		if item.Rank != "" {
			t.Fatalf("%q was ranked by an approval that never set one", item.Title)
		}
		legacy = append(legacy, item)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	for _, was := range legacy {
		now, err := reopened.Get(was.ID)
		if err != nil {
			t.Fatal(err)
		}
		if now.Rank != "" {
			t.Fatalf("replay gave %q a rank", now.Title)
		}
	}
	assertOrder(t, reopened, "alpha", "beta", "gamma")
}

// needItem journals one item in a named state, which is the only thing a
// dependent's need is read from.
func needItem(t *testing.T, s *FactoryStore, request, title, state string, now time.Time) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID, req.Title = request, title
	req.Config.TargetBranch = "main"
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s.Update(created.ID, request+"-shape", created.Version, json.RawMessage(`{"need":true}`), func(dst *FactoryItem) error {
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		dst.State = state
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// TestStartedDependentRaisesNeedFailedWhenNeedCloses covers a dependent that
// has already started and loses the ground it stands on: the need it was built
// on closed without merging. The person is asked once, with the failing need
// named structurally, instead of the item sitting in checking forever. A paused
// need is a wait rather than a failure now (factory pause and close D5).
func TestStartedDependentRaisesNeedFailedWhenNeedCloses(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	need := needItem(t, s, "need-create", "the need", "closed", now)
	dependent := needItem(t, s, "dependent-create", "the dependent", "checking", now)
	dependent, err = s.Update(dependent.ID, "dependent-started", dependent.Version, json.RawMessage(`{"started":true}`), func(dst *FactoryItem) error {
		dst.Needs = []string{need.ID}
		dst.Workers = []FactoryWorker{{AgentID: "dep-impl", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn"}}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "op1", BaseSHA: "base"}}
		dst.Effects = []FactoryEffect{{
			ID: "op1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
			Worker: &dst.Workers[0], Outcome: &FactoryOutcome{EffectID: "op1", Confirmed: true, HeadSHA: "head", Report: &FactoryReport{OperationID: "op1", Outcome: "complete"}},
		}}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	f := &loopEffects{store: s, observation: FactoryObservation{
		BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, ObservedAt: now,
	}}
	c := NewFactoryController(s, f, func() time.Time { return now })
	c.admitAfterRecovery()
	runTick(t, c)

	saved := currentItem(t, s, dependent.ID)
	if saved.Decision == nil || saved.Decision.Kind != "need_failed" {
		t.Fatalf("the started dependent asks %+v, want the need it lost raised", saved.Decision)
	}
	if saved.Decision.NeedID != need.ID {
		t.Fatalf("the decision names %q, want %q", saved.Decision.NeedID, need.ID)
	}
	if saved.State != "needs_input" {
		t.Fatalf("the item is %q, want the person to be asked", saved.State)
	}
	// The question is raised once, not rewritten on every pass: the passes that
	// follow park the waiting worker but ask nothing new.
	for pass := 0; pass < 3; pass++ {
		runTick(t, c)
	}
	after := currentItem(t, s, dependent.ID)
	raised := 0
	for _, ev := range after.History {
		if ev.Kind == "need_failed" {
			raised++
		}
	}
	if raised != 1 {
		t.Fatalf("the need was raised %d times, want the one question", raised)
	}
	if after.Decision == nil || after.Decision.NeedID != need.ID {
		t.Fatalf("the question was lost on a later pass: %+v", after.Decision)
	}
}

// priorityQueueItems answers the two readers a queue command takes: one item by
// id, and the whole set as the journal holds it.
func priorityQueueItems(all []FactoryItem) (factoryItemView, factoryItems) {
	view := func(id string) (FactoryItem, bool) {
		for _, i := range all {
			if i.ID == id {
				return i, true
			}
		}
		return FactoryItem{}, false
	}
	return view, func() []FactoryItem { return all }
}

// TestFactoryCrossTierRankUpdatesPriorityAndAvoidsRankCollision proves a move
// beside an item of another tier adopts that tier and computes its rank inside
// it — bisecting past a rank another tier already holds, because a rank string
// is only unique once it has been made so (design D4).
func TestFactoryCrossTierRankUpdatesPriorityAndAvoidsRankCollision(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	low := FactoryItem{ID: "low", Title: "background cleanup", State: "queued", Priority: contract.FactoryPriorityLow, Rank: "1"}
	normal := FactoryItem{ID: "normal", Title: "the feature", State: "queued", Rank: "3"}
	// An urgent item already holds the rank the move would otherwise be given,
	// so the generator has to find another one.
	urgent := FactoryItem{ID: "urgent", Title: "the fix", State: "queued", Priority: contract.FactoryPriorityUrgent, Rank: "2"}
	all := []FactoryItem{low, normal, urgent}
	_, items := priorityQueueItems(all)

	i := normal
	if err := factoryApplyRank(&i, FactoryCommand{Kind: "rank", RequestID: "move", Queue: &FactoryQueueCommand{After: "low"}}, items, nil, now); err != nil {
		t.Fatalf("rank after the low item: %v", err)
	}
	if i.Priority != contract.FactoryPriorityLow {
		t.Fatalf("priority = %q, want the neighbour's tier low", i.Priority)
	}
	if i.Draft.Priority != "" {
		t.Fatalf("a non-draft item's draft was rewritten to %q", i.Draft.Priority)
	}
	if i.Rank == "" || i.Rank == urgent.Rank {
		t.Fatalf("rank = %q, want a fresh rank that is not the one the urgent item holds", i.Rank)
	}
	if i.Rank <= low.Rank {
		t.Fatalf("rank = %q, want it after the neighbour's %q", i.Rank, low.Rank)
	}
	for _, other := range all {
		if other.ID != i.ID && other.Rank == i.Rank {
			t.Fatalf("rank %q collides with %s's", i.Rank, other.ID)
		}
	}
	last := i.History[len(i.History)-1]
	if last.Kind != "priority_changed" || last.Message != "normal -> low" {
		t.Fatalf("history event = %+v, want the tier change recorded", last)
	}

	// A move within the item's own tier leaves its priority alone, and naming
	// neither neighbour puts it at the bottom of that tier rather than of the
	// journal.
	same := FactoryItem{ID: "same", Title: "another low item", State: "queued", Priority: contract.FactoryPriorityLow, Rank: "4"}
	other := FactoryItem{ID: "normal2", State: "queued", Rank: "3"}
	_, items = priorityQueueItems([]FactoryItem{low, same, other})
	moved := same
	if err := factoryApplyRank(&moved, FactoryCommand{Kind: "rank", RequestID: "bottom", Queue: &FactoryQueueCommand{}}, items, nil, now); err != nil {
		t.Fatalf("rank to the bottom of the tier: %v", err)
	}
	if moved.Priority != contract.FactoryPriorityLow {
		t.Fatalf("priority = %q, want it unchanged at low", moved.Priority)
	}
	if len(moved.History) != 0 {
		t.Fatalf("history = %+v, want no event for a move within one tier", moved.History)
	}
	if moved.Rank <= low.Rank {
		t.Fatalf("rank = %q, want the bottom of the low tier, after %q", moved.Rank, low.Rank)
	}
}

// TestFactoryRankBelowInheritedFloorIsRefusedNamingDonor proves a cross-tier
// drag cannot demote an item below the tier a live dependent needs it at, and
// that the refusal names the item the person can act on (design D4).
func TestFactoryRankBelowInheritedFloorIsRefusedNamingDonor(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	dependency := FactoryItem{ID: "dep", Title: "the dependency", State: "queued", Rank: "1"}
	urgent := FactoryItem{ID: "urgent", Title: "the urgent fix", State: "queued", Priority: contract.FactoryPriorityUrgent, Rank: "2", Needs: []string{"dep"}}
	low := FactoryItem{ID: "low", Title: "background cleanup", State: "queued", Priority: contract.FactoryPriorityLow, Rank: "3"}
	_, items := priorityQueueItems([]FactoryItem{dependency, urgent, low})

	i := dependency
	err := factoryApplyRank(&i, FactoryCommand{Kind: "rank", RequestID: "demote", Queue: &FactoryQueueCommand{After: "low"}}, items, nil, now)
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("rank below the inherited floor = %v, want a conflict", err)
	}
	for _, want := range []string{"dep", "urgent", "the urgent fix", "lower urgent's priority or drop its need"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("refusal %q does not name %q", err.Error(), want)
		}
	}
	if i.Priority != "" || i.Rank != "1" {
		t.Fatalf("refused move still moved the item: priority=%q rank=%q", i.Priority, i.Rank)
	}

	// Once the dependent is stopped, the floor is gone and the same move is
	// accepted: inheritance ends the moment its donor does.
	stopped := urgent
	stopped.State = "stopped"
	_, items = priorityQueueItems([]FactoryItem{dependency, stopped, low})
	i = dependency
	if err := factoryApplyRank(&i, FactoryCommand{Kind: "rank", RequestID: "demote-2", Queue: &FactoryQueueCommand{After: "low"}}, items, nil, now); err != nil {
		t.Fatalf("rank below a stopped dependent's floor: %v", err)
	}
	if i.Priority != contract.FactoryPriorityLow {
		t.Fatalf("priority = %q, want low once the dependent stopped", i.Priority)
	}
}

// TestFactoryApprovePlacesItemAtBottomOfItsOwnTier proves a newly approved item
// joins the end of its own priority tier rather than the end of the journal
// (design D4): an urgent item approved now must sort after the urgent items
// already queued, and never after a low item's rank.
func TestFactoryApprovePlacesItemAtBottomOfItsOwnTier(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	normal := FactoryItem{ID: "normal", Title: "queued normal", State: "queued", Rank: "1"}
	urgent := FactoryItem{ID: "urgent", Title: "queued urgent", State: "queued", Priority: contract.FactoryPriorityUrgent, Rank: "2"}
	low := FactoryItem{ID: "low", Title: "queued low", State: "queued", Priority: contract.FactoryPriorityLow, Rank: "9"}
	draft := FactoryItem{
		ID: "draft", Title: "new urgent work", State: "draft",
		Priority: contract.FactoryPriorityUrgent,
		Draft:    FactoryCreate{RequestID: "create-draft", Title: "new urgent work", Plan: "plan", Spec: "spec", Priority: contract.FactoryPriorityUrgent},
	}
	all := []FactoryItem{normal, urgent, low, draft}
	view, items := priorityQueueItems(all)

	i := draft
	if err := factoryApplyCommandFrom(&i, FactoryCommand{Kind: "approve", RequestID: "approve"}, nil, false, nil, view, items, now); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if i.State != "queued" {
		t.Fatalf("state = %q, want queued", i.State)
	}
	if i.Rank <= urgent.Rank {
		t.Fatalf("rank = %q, want it after the urgent tier's last rank %q", i.Rank, urgent.Rank)
	}
	// Rank strings are independent across tiers, so "inside the urgent tier" is
	// a question about the queue's order and not about the two strings: the new
	// item reads ahead of the low item because its tier does.
	eff := factoryEffectivePriorities(append(append([]FactoryItem{}, all...), i))
	if !factoryQueueBefore(i, low, eff) {
		t.Fatalf("the approved urgent item reads after the low item: %q vs %q", i.Rank, low.Rank)
	}
	for _, other := range all {
		if other.ID != i.ID && other.Rank == i.Rank {
			t.Fatalf("rank %q collides with %s's", i.Rank, other.ID)
		}
	}

	// A normal draft still lands at the bottom of normal, which is where every
	// item landed before priorities existed.
	plain := draft
	plain.ID, plain.Priority, plain.Rank = "plain", "", ""
	plain.Draft.Priority = ""
	_, items = priorityQueueItems([]FactoryItem{normal, urgent, low, plain})
	i = plain
	if err := factoryApplyCommandFrom(&i, FactoryCommand{Kind: "approve", RequestID: "approve-plain"}, nil, false, nil, nil, items, now); err != nil {
		t.Fatalf("approve a normal draft: %v", err)
	}
	if i.Rank <= normal.Rank {
		t.Fatalf("rank = %q, want it after the normal tier's last rank %q", i.Rank, normal.Rank)
	}
	eff = factoryEffectivePriorities(append(append([]FactoryItem{}, all...), i))
	if !factoryQueueBefore(i, low, eff) {
		t.Fatalf("the approved normal item reads after the low item: %q vs %q", i.Rank, low.Rank)
	}
}
