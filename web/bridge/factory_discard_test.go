package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// jsonCommand is the journal payload a test's direct store update carries. Its
// content is what a replay hashes, so naming the step keeps two updates in one
// test from hashing the same bytes.
func jsonCommand(t *testing.T, step string) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"step": step})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// discardFixture opens one journal with a controller whose clock the test
// controls, so a discard's event carries a time the test can read back.
func discardFixture(t *testing.T) (*FactoryStore, *FactoryController, time.Time) {
	t.Helper()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	return s, NewFactoryController(s, &loopEffects{store: s}, func() time.Time { return now }), now
}

// discardDraft discards one draft through the controller's command path, which
// is the path the Studio's command route and the MCP tool both take.
func discardDraft(t *testing.T, c *FactoryController, id, requestID, reason string) (FactoryItem, error) {
	t.Helper()
	current, err := c.store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return c.Command(context.Background(), id, FactoryCommand{
		RequestID: requestID, Kind: "discard", ExpectedVersion: current.Version, Reason: reason,
	})
}

// TestDiscardEndsADraft proves the outcome the whole specification is about: a
// draft becomes `discarded`, keeps its plan and spec readable, leaves the
// queue's rank behind, and journals the reason with the discard it describes.
func TestDiscardEndsADraft(t *testing.T) {
	s, c, now := discardFixture(t)
	draft := queueDraft(t, s, "wrong split", now)

	discarded, err := discardDraft(t, c, draft.ID, "discard-1", "the split was wrong")
	if err != nil {
		t.Fatalf("discard: %v", err)
	}
	if discarded.State != "discarded" {
		t.Fatalf("state is %q, want discarded", discarded.State)
	}
	if discarded.Rank != "" {
		t.Fatalf("a discarded item kept rank %q", discarded.Rank)
	}
	if discarded.Draft.Plan != draft.Draft.Plan || discarded.Draft.Spec != draft.Draft.Spec {
		t.Fatal("the discard rewrote the plan or the spec the draft held")
	}
	last := discarded.History[len(discarded.History)-1]
	if last.Kind != "discarded" || last.Message != "the split was wrong" {
		t.Fatalf("the discard journalled %q %q", last.Kind, last.Message)
	}
	if !last.At.Equal(now) {
		t.Fatalf("the discard was journalled at %v, want %v", last.At, now)
	}

	// A discard with no reason still journals the event, with the default text.
	second := queueDraft(t, s, "another", now)
	quiet, err := discardDraft(t, c, second.ID, "discard-2", "")
	if err != nil {
		t.Fatalf("discard without a reason: %v", err)
	}
	if last := quiet.History[len(quiet.History)-1]; last.Kind != "discarded" || last.Message != "draft discarded" {
		t.Fatalf("a quiet discard journalled %q %q", last.Kind, last.Message)
	}

	// A reason over the limit is refused as input, and the draft is untouched.
	long := strings.Repeat("x", factoryDiscardReasonLimit+1)
	if _, err := discardDraft(t, c, second.ID, "discard-3", long); !errors.Is(err, errFactoryInput) {
		t.Fatalf("an over-long reason was not refused as input: %v", err)
	}
}

// TestDiscardRefusesEveryStateButDraft proves the state rule names the state it
// found, so a client can tell a queued draft an agent is about to run from one
// that already finished.
func TestDiscardRefusesEveryStateButDraft(t *testing.T) {
	s, c, now := discardFixture(t)
	for _, state := range []string{"queued", "implementing", "ready", "stopped", "closed"} {
		t.Run(state, func(t *testing.T) {
			draft := queueDraft(t, s, "item in "+state, now)
			moved, err := s.Update(draft.ID, "to-"+state, draft.Version, jsonCommand(t, state), func(dst *FactoryItem) error {
				dst.State = state
				return nil
			}, now)
			if err != nil {
				t.Fatalf("move to %s: %v", state, err)
			}
			_, err = c.Command(context.Background(), moved.ID, FactoryCommand{
				RequestID: "discard-" + state, Kind: "discard", ExpectedVersion: moved.Version,
			})
			if !errors.Is(err, ErrFactoryConflict) {
				t.Fatalf("discarding a %s item answered %v", state, err)
			}
			if !strings.Contains(err.Error(), "the item is "+state+", and only a draft can be discarded") {
				t.Fatalf("the refusal is %q, which does not name the state", err)
			}
			after, err := s.Get(moved.ID)
			if err != nil {
				t.Fatal(err)
			}
			if after.State != state {
				t.Fatalf("a refused discard moved the item to %q", after.State)
			}
		})
	}
}

// TestDiscardRefusesAnApprovedItem pins spec 1 D2's second rule. A draft with
// an approval cannot exist today; the rule is stated so a later "return to
// draft" cannot open a hole, and the item is built by hand to reach it.
func TestDiscardRefusesAnApprovedItem(t *testing.T) {
	s, c, now := discardFixture(t)
	draft := queueDraft(t, s, "approved once", now)
	approved, err := s.Update(draft.ID, "approve-by-hand", draft.Version, jsonCommand(t, "approval"), func(dst *FactoryItem) error {
		dst.State = "draft"
		dst.Approvals = append(dst.Approvals, FactoryApproval{
			Revision:   1,
			Plan:       dst.Draft.Plan,
			Spec:       dst.Draft.Spec,
			PlanHash:   factoryApprovalHash(dst.Draft.Plan, dst.Draft.Spec, dst.Draft.EditSnapshot),
			Config:     dst.Draft.Config,
			ApprovedAt: now,
		})
		return nil
	}, now)
	if err != nil {
		t.Fatalf("build an approved draft: %v", err)
	}
	_, err = c.Command(context.Background(), approved.ID, FactoryCommand{
		RequestID: "discard-approved", Kind: "discard", ExpectedVersion: approved.Version,
	})
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("discarding an approved draft answered %v", err)
	}
	if !strings.Contains(err.Error(), "approved work is stopped, not discarded") {
		t.Fatalf("the refusal is %q", err)
	}
}

// TestDiscardRefusesADraftAnotherItemNeeds proves a draft that a live item
// names in its edges is refused, and that the refusal names the dependent: a
// discard that left it pointing at nothing would stop the dependent with a
// confusing reason the moment it was approved.
func TestDiscardRefusesADraftAnotherItemNeeds(t *testing.T) {
	s, c, now := discardFixture(t)
	need := queueDraft(t, s, "the plan that changes", now)
	dependent := queueDraft(t, s, "the plan that follows", now)
	if _, err := factoryEdgesOf(t, c, s, dependent.ID, "dependent-needs", []string{need.ID}, nil); err != nil {
		t.Fatalf("set the need: %v", err)
	}

	_, err := discardDraft(t, c, need.ID, "discard-needed", "")
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("a needed draft was discarded: %v", err)
	}
	if !strings.Contains(err.Error(), dependent.Title) || !strings.Contains(err.Error(), dependent.ID) {
		t.Fatalf("the refusal %q does not name the dependent", err)
	}
	if !strings.Contains(err.Error(), "discard it in the same request or drop the edge first") {
		t.Fatalf("the refusal %q does not say what to do", err)
	}
	after, err := s.Get(need.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.State != "draft" {
		t.Fatalf("a refused discard moved the item to %q", after.State)
	}

	// A not-alongside edge blocks a discard the same way, and names the item.
	partner := queueDraft(t, s, "the plan beside it", now)
	if _, err := factoryEdgesOf(t, c, s, partner.ID, "partner-alongside", nil, []string{need.ID}); err != nil {
		t.Fatalf("set the not-alongside edge: %v", err)
	}
	if _, err := discardDraft(t, c, need.ID, "discard-beside", ""); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("a draft another item is not alongside was discarded: %v", err)
	}
}

// TestDiscardedJournalReplays proves a discarded item survives a restart: the
// journal accepts the new state, and the discard event and its reason come back
// with it.
func TestDiscardedJournalReplays(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	c := NewFactoryController(s, &loopEffects{store: s}, func() time.Time { return now })
	draft := queueDraft(t, s, "replayed discard", now)
	discarded, err := discardDraft(t, c, draft.ID, "discard-replay", "kept for the record")
	if err != nil {
		t.Fatalf("discard: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatalf("a journal holding a discarded item did not replay: %v", err)
	}
	defer reopened.Close()
	back, err := reopened.Get(discarded.ID)
	if err != nil {
		t.Fatal(err)
	}
	if back.State != "discarded" {
		t.Fatalf("the replayed item is %q, want discarded", back.State)
	}
	last := back.History[len(back.History)-1]
	if last.Kind != "discarded" || last.Message != "kept for the record" {
		t.Fatalf("the replayed discard journalled %q %q", last.Kind, last.Message)
	}
}

// TestRankRefusesADiscardedItem proves the queue never places a discarded item:
// it cannot be moved, and nothing can be moved beside it, because it holds no
// rank and is not in the queue.
func TestRankRefusesADiscardedItem(t *testing.T) {
	s, c, now := discardFixture(t)
	alpha := queueItem(t, c, s, "alpha", now)
	gone := queueDraft(t, s, "gone", now)
	if _, err := discardDraft(t, c, gone.ID, "discard-gone", ""); err != nil {
		t.Fatalf("discard: %v", err)
	}

	_, err := c.Command(context.Background(), gone.ID, FactoryCommand{
		RequestID: "rank-discarded", Kind: "rank", ExpectedVersion: 2,
		Queue: &FactoryQueueCommand{Before: alpha.ID},
	})
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("a discarded item was ranked: %v", err)
	}
	if !strings.Contains(err.Error(), "was discarded and is not in the queue") {
		t.Fatalf("the refusal is %q", err)
	}

	_, err = c.Command(context.Background(), alpha.ID, FactoryCommand{
		RequestID: "rank-beside-discarded", Kind: "rank", ExpectedVersion: alpha.Version,
		Queue: &FactoryQueueCommand{After: gone.ID},
	})
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("an item was ranked beside a discarded one: %v", err)
	}
	if !strings.Contains(err.Error(), "was discarded and is not in the queue") {
		t.Fatalf("the refusal is %q", err)
	}
}

// TestEdgeToADiscardedItemIsRefused proves a new edge to a discarded item is
// refused: the work it names will never happen, so a dependent on it would wait
// for ever.
func TestEdgeToADiscardedItemIsRefused(t *testing.T) {
	s, c, now := discardFixture(t)
	gone := queueDraft(t, s, "gone", now)
	other := queueDraft(t, s, "other", now)
	if _, err := discardDraft(t, c, gone.ID, "discard-gone", ""); err != nil {
		t.Fatalf("discard: %v", err)
	}

	for _, set := range []struct {
		name         string
		needs        []string
		notAlongside []string
	}{
		{"need", []string{gone.ID}, nil},
		{"not-alongside", nil, []string{gone.ID}},
	} {
		_, err := factoryEdgesOf(t, c, s, other.ID, "edges-"+set.name, set.needs, set.notAlongside)
		if !errors.Is(err, ErrFactoryConflict) {
			t.Fatalf("a %s edge to a discarded item was accepted: %v", set.name, err)
		}
		if !strings.Contains(err.Error(), "item "+gone.ID+" was discarded") {
			t.Fatalf("the refusal is %q", err)
		}
	}
}

// TestQueueLeavesOutDiscardedItems proves the scheduler and the queue surface
// never see a discarded item: it owns nothing, so it is not in the queue at all.
func TestQueueLeavesOutDiscardedItems(t *testing.T) {
	s, c, now := discardFixture(t)
	kept := queueItem(t, c, s, "kept", now)

	// A draft that holds a rank is the case worth pinning: an item that was in
	// the queue and then discarded must not be drawn from the rank it left.
	draft := queueDraft(t, s, "gone", now)
	ranked, err := s.Update(draft.ID, "rank-by-hand", draft.Version, jsonCommand(t, "rank"), func(dst *FactoryItem) error {
		dst.Rank = "a5"
		return nil
	}, now)
	if err != nil {
		t.Fatalf("give the draft a rank: %v", err)
	}
	discarded, err := discardDraft(t, c, ranked.ID, "discard-ranked", "")
	if err != nil {
		t.Fatalf("discard: %v", err)
	}
	if discarded.Rank != "" {
		t.Fatalf("the discard kept rank %q", discarded.Rank)
	}
	for _, entry := range c.Queue().Items {
		if entry.ItemID == ranked.ID {
			t.Fatal("the queue lists a discarded item")
		}
	}
	if len(c.Queue().Items) != 1 || c.Queue().Items[0].ItemID != kept.ID {
		t.Fatalf("the queue holds %v, want only %s", c.Queue().Items, kept.ID)
	}
}

// discardRequest names a set of items in one request, each at its stored
// version, which is what a caller that read them all sends.
func discardRequest(t *testing.T, s *FactoryStore, requestID string, ids ...string) FactoryDiscardRequest {
	t.Helper()
	req := FactoryDiscardRequest{RequestID: requestID}
	for _, id := range ids {
		item, err := s.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		req.Items = append(req.Items, FactoryDiscardItem{ID: id, ExpectedVersion: item.Version})
	}
	return req
}

// TestDiscardManyIsAllOrNothing proves one request ends every draft it names,
// and that a request with one blocked item writes nothing for any of them: the
// refusal names the item that blocked it, so a caller knows which one to drop
// or include.
func TestDiscardManyIsAllOrNothing(t *testing.T) {
	s, c, now := discardFixture(t)
	first := queueDraft(t, s, "first", now)
	second := queueDraft(t, s, "second", now)
	needed := queueDraft(t, s, "needed", now)
	dependent := queueDraft(t, s, "dependent", now)
	if _, err := factoryEdgesOf(t, c, s, dependent.ID, "dependent-needs", []string{needed.ID}, nil); err != nil {
		t.Fatalf("set the need: %v", err)
	}

	// The set includes a draft a live item outside it still names, so the whole
	// request is refused and neither of the other two is written.
	_, err := s.Discard(discardRequest(t, s, "discard-blocked", first.ID, needed.ID, second.ID), nil, now)
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("a request with a needed draft answered %v", err)
	}
	if !strings.Contains(err.Error(), dependent.Title) {
		t.Fatalf("the refusal %q does not name the dependent", err)
	}
	for _, item := range []FactoryItem{first, second, needed} {
		after, getErr := s.Get(item.ID)
		if getErr != nil {
			t.Fatal(getErr)
		}
		if after.State != "draft" {
			t.Fatalf("%q is %q after a refused request, not a draft", after.Title, after.State)
		}
	}

	// Dropping the blocked draft leaves a request that writes both of its own.
	items, err := s.Discard(discardRequest(t, s, "discard-clean", first.ID, second.ID), nil, now)
	if err != nil {
		t.Fatalf("discard two: %v", err)
	}
	if len(items) != 2 || items[0].ID != first.ID || items[1].ID != second.ID {
		t.Fatalf("the request answered %v, not its own two items in order", items)
	}
	for _, item := range items {
		if item.State != "discarded" {
			t.Fatalf("%q is %q, not discarded", item.Title, item.State)
		}
	}
}

// TestDiscardManyTakesAChainTogether proves edges inside one request block
// nothing: a feature's plans that need each other go in one call.
func TestDiscardManyTakesAChainTogether(t *testing.T) {
	s, c, now := discardFixture(t)
	alpha := queueDraft(t, s, "alpha", now)
	beta := queueDraft(t, s, "beta", now)
	gamma := queueDraft(t, s, "gamma", now)
	if _, err := factoryEdgesOf(t, c, s, beta.ID, "beta-needs-alpha", []string{alpha.ID}, nil); err != nil {
		t.Fatalf("beta needs alpha: %v", err)
	}
	if _, err := factoryEdgesOf(t, c, s, gamma.ID, "gamma-needs-beta", []string{beta.ID}, nil); err != nil {
		t.Fatalf("gamma needs beta: %v", err)
	}

	// One item alone is refused: the chain blocks it.
	if _, err := s.Discard(discardRequest(t, s, "discard-alpha-alone", alpha.ID), nil, now); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("a draft in a chain was discarded alone: %v", err)
	}

	items, err := s.Discard(discardRequest(t, s, "discard-chain", alpha.ID, beta.ID, gamma.ID), nil, now)
	if err != nil {
		t.Fatalf("discard the chain: %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("the request answered %d items for a chain of 3", len(items))
	}
	for _, item := range items {
		if item.State != "discarded" {
			t.Fatalf("%q is %q, not discarded", item.Title, item.State)
		}
	}
}

// TestDiscardManyReplays proves a repeat of one request answers the same items
// and writes nothing: the request id is the identity of the whole call.
func TestDiscardManyReplays(t *testing.T) {
	s, _, now := discardFixture(t)
	first := queueDraft(t, s, "first", now)
	second := queueDraft(t, s, "second", now)
	req := discardRequest(t, s, "discard-replay", first.ID, second.ID)

	written, err := s.Discard(req, nil, now)
	if err != nil {
		t.Fatalf("discard: %v", err)
	}
	again, err := s.Discard(req, nil, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("the repeat was refused: %v", err)
	}
	if len(again) != len(written) {
		t.Fatalf("the repeat answered %d items, want %d", len(again), len(written))
	}
	for at := range written {
		if again[at].ID != written[at].ID || again[at].Version != written[at].Version {
			t.Fatalf("the repeat rewrote item %d: %s v%d, was %s v%d", at, again[at].ID, again[at].Version, written[at].ID, written[at].Version)
		}
	}

	// A different call under the same request id is refused, and the items it
	// names stay as they were.
	third := queueDraft(t, s, "third", now)
	different := FactoryDiscardRequest{
		RequestID: req.RequestID,
		Items:     []FactoryDiscardItem{{ID: third.ID, ExpectedVersion: third.Version}},
	}
	if _, err := s.Discard(different, nil, now); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("a different call under one request id answered %v", err)
	}
	if after, err := s.Get(third.ID); err != nil || after.State != "draft" {
		t.Fatalf("the refused call discarded %q: %v", third.State, err)
	}
}

// TestDiscardManyFinishesAPartialWrite proves the per-item request identity:
// an append that fails part way leaves the items before it discarded, and the
// same request again finishes the rest instead of discarding anything twice.
func TestDiscardManyFinishesAPartialWrite(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 12, 11, 0, 0, 0, time.UTC)
	// The store's clock is the fixture's, so a discarded item is not archived
	// against the wall clock when the test lists it (spec D2).
	s.now = func() time.Time { return now }
	first := queueDraft(t, s, "first", now)
	second := queueDraft(t, s, "second", now)
	req := discardRequest(t, s, "discard-partial", first.ID, second.ID)

	appends := 0
	write := s.write
	s.write = func(b []byte) (int, error) {
		appends++
		if appends >= 2 {
			return 0, os.ErrPermission
		}
		return write(b)
	}
	if _, err := s.Discard(req, nil, now); !errors.Is(err, ErrFactoryUnavailable) {
		t.Fatalf("an interrupted discard answered %v", err)
	}
	if all := s.List(); len(all) != 2 {
		t.Fatalf("the interrupted discard left %d items, not 2", len(all))
	}
	writtenFirst, err := s.Get(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if writtenFirst.State != "discarded" {
		t.Fatalf("the first append did not discard its item: %q", writtenFirst.State)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// The same request again, on the journal the failure left.
	if s, err = OpenFactoryStore(dir); err != nil {
		t.Fatalf("reopen factory store: %v", err)
	}
	defer s.Close()
	s.now = func() time.Time { return now.Add(time.Minute) }
	items, err := s.Discard(req, nil, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("a repeat of an interrupted discard was refused: %v", err)
	}
	if len(items) != 2 || items[0].ID != first.ID || items[1].ID != second.ID {
		t.Fatalf("the repeat answered %v, not the request's own two items", items)
	}
	if items[0].Version != writtenFirst.Version {
		t.Fatalf("the repeat rewrote the first item: v%d, was v%d", items[0].Version, writtenFirst.Version)
	}
	if items[1].State != "discarded" {
		t.Fatalf("the repeat did not finish the second item: %q", items[1].State)
	}
}

// TestDiscardManyRefusesAStaleVersion proves the version a caller read is part
// of the request: an item that moved on refuses the whole call, and the items
// beside it stay as they were.
func TestDiscardManyRefusesAStaleVersion(t *testing.T) {
	s, _, now := discardFixture(t)
	first := queueDraft(t, s, "first", now)
	second := queueDraft(t, s, "second", now)

	// The caller reads the set, then someone edits the second draft.
	req := discardRequest(t, s, "discard-stale", first.ID, second.ID)
	if _, err := s.Update(second.ID, "edit-second", second.Version, jsonCommand(t, "edit"), func(dst *FactoryItem) error {
		dst.Draft.Plan = "a different plan"
		return nil
	}, now); err != nil {
		t.Fatalf("edit the second draft: %v", err)
	}
	if _, err := s.Discard(req, nil, now); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("a stale request answered %v", err)
	} else {
		// The refusal names the item that moved on, so a transport can say
		// which one of several to read again (spec 1 §4.1, D3).
		var named *factoryDiscardItemError
		if !errors.As(err, &named) || named.itemID != second.ID {
			t.Fatalf("the stale refusal %v does not name %s", err, second.ID)
		}
	}
	if after, err := s.Get(first.ID); err != nil || after.State != "draft" {
		t.Fatalf("the stale request discarded the item beside it: %v", err)
	}
	if after, err := s.Get(second.ID); err != nil || after.State != "draft" {
		t.Fatalf("the stale request discarded its own item: %v", err)
	}
}

// TestDiscardManyRefusesMoreThan32 proves one request names at most the
// submission limit, so a discard and a submission are bounded the same way.
func TestDiscardManyRefusesMoreThan32(t *testing.T) {
	s, _, now := discardFixture(t)
	req := FactoryDiscardRequest{RequestID: "discard-many"}
	for n := 0; n <= factorySubmissionMaxPlans; n++ {
		req.Items = append(req.Items, FactoryDiscardItem{ID: fmt.Sprintf("item-%d", n), ExpectedVersion: 1})
	}
	if _, err := s.Discard(req, nil, now); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("a request naming %d items answered %v", len(req.Items), err)
	} else if !strings.Contains(err.Error(), "at most") {
		t.Fatalf("the refusal is %q, which does not say the limit", err)
	}
}

// discardReader is the transport-free service the reader tests read through: the
// same *factoryAPI the items route and the MCP list are served from.
func discardReader(s *FactoryStore, c *FactoryController) *factoryAPI {
	return &factoryAPI{store: s, controller: c}
}

// TestListLeavesOutDiscardedItems proves the list a client reads by default is
// the live work: a discarded draft was thrown away, so it is in neither the
// list nor the Studio's Floor, and ListAll is the one reader that returns it.
func TestListLeavesOutDiscardedItems(t *testing.T) {
	s, c, now := discardFixture(t)
	kept := queueDraft(t, s, "kept", now)
	gone := queueDraft(t, s, "gone", now)
	if _, err := discardDraft(t, c, gone.ID, "discard-gone", ""); err != nil {
		t.Fatalf("discard: %v", err)
	}
	api := discardReader(s, c)

	listed := api.List()
	if len(listed) != 1 || listed[0].ID != kept.ID {
		t.Fatalf("the list holds %v, want only %s", listed, kept.ID)
	}
	all := api.ListAll()
	if len(all) != 2 {
		t.Fatalf("the include-discarded list holds %d items, want 2", len(all))
	}
	if all[0].State == "discarded" && all[1].State == "discarded" {
		t.Fatal("the include-discarded list holds no live item")
	}
}

// TestGetReturnsADiscardedItem proves a discarded item stays readable by its id,
// with the discard in its history: a link, a bookmark or a request-id replay
// still resolves, and it reads as discarded rather than as a live draft.
func TestGetReturnsADiscardedItem(t *testing.T) {
	s, c, now := discardFixture(t)
	gone := queueDraft(t, s, "gone", now)
	discarded, err := discardDraft(t, c, gone.ID, "discard-gone", "wrong plan")
	if err != nil {
		t.Fatalf("discard: %v", err)
	}
	api := discardReader(s, c)

	got, err := api.Get(discarded.ID)
	if err != nil {
		t.Fatalf("get a discarded item: %v", err)
	}
	if got.State != "discarded" {
		t.Fatalf("the item reads %q, want discarded", got.State)
	}
	last := got.History[len(got.History)-1]
	if last.Kind != "discarded" || last.Message != "wrong plan" {
		t.Fatalf("the item's history ends %q %q", last.Kind, last.Message)
	}
	if _, err := api.Get("no-such-item"); !errors.Is(err, ErrFactoryNotFound) {
		t.Fatalf("an unknown id answered %v", err)
	}
}

// TestStatusesLeaveOutDiscardedItems proves the status map describes live work
// only: a discarded draft ran nothing, so it has no status to report.
func TestStatusesLeaveOutDiscardedItems(t *testing.T) {
	s, c, now := discardFixture(t)
	kept := queueItem(t, c, s, "kept", now)
	gone := queueDraft(t, s, "gone", now)
	if _, err := discardDraft(t, c, gone.ID, "discard-gone", ""); err != nil {
		t.Fatalf("discard: %v", err)
	}
	api := discardReader(s, c)

	statuses := api.Statuses(context.Background())
	if _, ok := statuses.Statuses[gone.ID]; ok {
		t.Fatal("a discarded item has a status line")
	}
	if _, ok := statuses.Statuses[kept.ID]; !ok {
		t.Fatal("a live item lost its status line")
	}
}

// TestSubmissionSizeIsCountedOnRead proves a submission's size is the live
// members, not the length the call had: a discarded member leaves both the
// count and the list, while the stored field keeps what the call wrote so a
// repeat still compares the call's own plans.
func TestSubmissionSizeIsCountedOnRead(t *testing.T) {
	s := submissionStore(t)
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	sub := submissionOf(
		submittedPlan("alpha", "repo", nil, nil),
		submittedPlan("beta", "repo", nil, nil),
		submittedPlan("gamma", "repo", nil, nil),
	)
	sub.Principal = factoryPrincipal{ClientID: "client-1", ProjectID: "project-1", Action: "createDraft", RequestID: "req-1"}
	items, err := s.Submit(sub, now)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	for _, item := range items {
		if item.Submission == nil || item.Submission.Size != 3 {
			t.Fatalf("%q was written with size %+v, want 3", item.Title, item.Submission)
		}
	}
	api := discardReader(s, NewFactoryController(s, nil, nil))

	// The stored record keeps the call's own length: it is what a repeat of the
	// submission compares its plans against.
	stored, err := s.Get(items[1].ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Submission.Size != 3 {
		t.Fatalf("the journal stores size %d, want the call's 3", stored.Submission.Size)
	}

	if _, err := s.Discard(FactoryDiscardRequest{
		RequestID: "discard-member",
		Items:     []FactoryDiscardItem{{ID: items[1].ID, ExpectedVersion: items[1].Version}},
	}, nil, now); err != nil {
		t.Fatalf("discard one member: %v", err)
	}

	live := api.List()
	if len(live) != 2 {
		t.Fatalf("the list holds %d live members, want 2", len(live))
	}
	for _, item := range live {
		if item.Submission == nil || item.Submission.Size != 2 {
			t.Fatalf("%q reads size %+v, want the counted 2", item.Title, item.Submission)
		}
	}
	// The discarded member is still readable by its id, and it reports the same
	// counted size: its own discard is what left the count at two.
	discardedMember, err := api.Get(items[1].ID)
	if err != nil {
		t.Fatalf("get the discarded member: %v", err)
	}
	if discardedMember.Submission == nil || discardedMember.Submission.Size != 2 {
		t.Fatalf("the discarded member reads size %+v, want the counted 2", discardedMember.Submission)
	}
	if discardedMember.Submission.Position != 2 {
		t.Fatalf("the discarded member's position moved to %d; positions are order, not a count", discardedMember.Submission.Position)
	}
}

// TestRepeatedSubmissionStillMatchesAfterADiscard proves a repeated submission
// finds its drafts, discarded or not, and does not write them again: the
// comparison is against the call's own plans, not the grown set.
func TestRepeatedSubmissionStillMatchesAfterADiscard(t *testing.T) {
	s := submissionStore(t)
	now := time.Date(2026, 12, 12, 13, 0, 0, 0, time.UTC)
	// The store's clock is the fixture's, so the discarded plan is not
	// archived against the wall clock when the test lists it (spec D2).
	s.now = func() time.Time { return now }
	sub := submissionOf(
		submittedPlan("alpha", "repo", nil, nil),
		submittedPlan("beta", "repo", nil, nil),
		submittedPlan("gamma", "repo", nil, nil),
	)
	sub.Principal = factoryPrincipal{ClientID: "client-1", ProjectID: "project-1", Action: "createDraft", RequestID: "req-1"}
	items, err := s.Submit(sub, now)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if _, err := s.Discard(FactoryDiscardRequest{
		RequestID: "discard-beta",
		Items:     []FactoryDiscardItem{{ID: items[1].ID, ExpectedVersion: items[1].Version}},
	}, nil, now); err != nil {
		t.Fatalf("discard the middle plan: %v", err)
	}

	again, err := s.Submit(sub, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("a repeat of the submission was refused after a discard: %v", err)
	}
	if len(again) != 3 {
		t.Fatalf("the repeat answered %d items, want 3", len(again))
	}
	if again[1].ID != items[1].ID || again[1].State != "discarded" {
		t.Fatalf("the repeat rewrote the discarded plan: %s %q", again[1].ID, again[1].State)
	}
	if list := s.List(); len(list) != 3 {
		t.Fatalf("the repeat wrote more drafts: %d items", len(list))
	}
}

// TestCreateReplayReturnsTheDiscardedItem pins spec 1 D5: a create whose
// request id made an item that was later discarded returns that item, so a
// client cannot mistake a spent request id for a new draft.
func TestCreateReplayReturnsTheDiscardedItem(t *testing.T) {
	s := submissionStore(t)
	now := time.Date(2026, 12, 12, 14, 0, 0, 0, time.UTC)
	// The store's clock is the fixture's, so the discarded draft is not
	// archived against the wall clock when the test lists it (spec D2).
	s.now = func() time.Time { return now }
	req := factoryReq()
	original, err := s.Create(req, now)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := s.Discard(FactoryDiscardRequest{
		RequestID: "discard-it",
		Items:     []FactoryDiscardItem{{ID: original.ID, ExpectedVersion: original.Version}},
	}, nil, now); err != nil {
		t.Fatalf("discard: %v", err)
	}

	// No fleet: only a replay that runs before resolution can answer, which is
	// exactly the path a retry after a lost response takes.
	api := &factoryAPI{store: s}
	replayed, err := api.Create(req)
	if err != nil {
		t.Fatalf("create replay: %v", err)
	}
	if replayed.ID != original.ID {
		t.Fatalf("the replay made a new item: %s, want %s", replayed.ID, original.ID)
	}
	if replayed.State != "discarded" {
		t.Fatalf("the replay answered %q, so a client cannot see the id was spent", replayed.State)
	}
	if list := s.List(); len(list) != 1 {
		t.Fatalf("the replay wrote another item: %d items", len(list))
	}
}

// TestStopRefusesADiscardedItem pins spec 1 D1's terminal state: a discarded
// draft never ran, so a stop has nothing to stop. Letting one through would
// move the item out of `discarded` and back into every list the discard took it
// out of.
func TestStopRefusesADiscardedItem(t *testing.T) {
	s, c, now := discardFixture(t)
	draft := queueDraft(t, s, "thrown away", now)
	discarded, err := discardDraft(t, c, draft.ID, "discard-for-stop", "")
	if err != nil {
		t.Fatalf("discard: %v", err)
	}
	_, err = c.Command(context.Background(), discarded.ID, FactoryCommand{
		RequestID: "stop-discarded", Kind: "stop", ExpectedVersion: discarded.Version,
	})
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("stopping a discarded item answered %v", err)
	}
	if !strings.Contains(err.Error(), "the item is discarded and has nothing running to stop") {
		t.Fatalf("the refusal is %q, which does not name the state", err)
	}
	after, err := s.Get(discarded.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.State != "discarded" {
		t.Fatalf("a refused stop moved the item to %q", after.State)
	}
}

// TestEdgeCommandsRefuseADiscardedSubject proves the queue commands that act on
// an item refuse one that was discarded: its edges and needs are history, not
// work a command may still rewrite.
func TestEdgeCommandsRefuseADiscardedSubject(t *testing.T) {
	s, c, now := discardFixture(t)
	draft := queueDraft(t, s, "thrown away", now)
	discarded, err := discardDraft(t, c, draft.ID, "discard-for-edges", "")
	if err != nil {
		t.Fatalf("discard: %v", err)
	}
	for _, kind := range []string{"set_edges", "drop_need"} {
		_, err := c.Command(context.Background(), discarded.ID, FactoryCommand{
			RequestID: "after-discard-" + kind, Kind: kind, ExpectedVersion: discarded.Version,
			Queue: &FactoryQueueCommand{ItemID: "another"},
		})
		if !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "discarded") {
			t.Fatalf("%s on a discarded item answered %v", kind, err)
		}
	}
}

// TestDiscardRequestNamesNoItemsIsInvalidInput pins the shape rule: a request
// with no items is malformed, like one with no request id, rather than a
// conflict with the journal.
func TestDiscardRequestNamesNoItemsIsInvalidInput(t *testing.T) {
	s, _, now := discardFixture(t)
	if _, err := s.Discard(FactoryDiscardRequest{RequestID: "discard-empty"}, nil, now); !errors.Is(err, errFactoryInput) {
		t.Fatalf("an empty discard answered %v", err)
	}
}

// TestDiscardManyNotifiesTheItemObserver proves the multi-item path reports
// every item it stored to the controller's observer, so the backlog entry a
// discarded draft started reopens at the time of the discard rather than at the
// bridge's next start-up pass (spec 1 D6).
func TestDiscardManyNotifiesTheItemObserver(t *testing.T) {
	s, c, now := discardFixture(t)
	first := queueDraft(t, s, "first", now)
	second := queueDraft(t, s, "second", now)
	var observed []string
	c.SetItemObserver(func(item FactoryItem) { observed = append(observed, item.ID+":"+item.State) })
	api := discardReader(s, c)
	req := discardRequest(t, s, "discard-observe", first.ID, second.ID)
	if _, err := api.DiscardAuthorized(req, factoryPrincipal{
		ClientID: "client-1", ProjectID: "project-1", Action: "factory_discard",
	}); err != nil {
		t.Fatalf("discard: %v", err)
	}
	want := []string{first.ID + ":discarded", second.ID + ":discarded"}
	if len(observed) != len(want) {
		t.Fatalf("the observer saw %v, want %v", observed, want)
	}
	for at := range want {
		if observed[at] != want[at] {
			t.Fatalf("the observer saw %v, want %v", observed, want)
		}
	}
}
