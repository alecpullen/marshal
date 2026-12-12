package bridge

import (
	"context"
	"encoding/json"
	"errors"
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
