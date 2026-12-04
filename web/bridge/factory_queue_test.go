package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand"
	"testing"
	"time"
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
