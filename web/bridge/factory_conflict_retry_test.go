package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

// factoryConflictRetryJournal is a journal whose newest effect is dispatched, so
// finishEffect has the one thing it settles: an effect in flight for an item
// whose last recorded step is that effect.
func factoryConflictRetryJournal(t *testing.T, kind string) (*FactoryStore, FactoryItem, FactoryEffect) {
	t.Helper()
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	created, err := s.Create(factoryReq(), now)
	if err != nil {
		t.Fatal(err)
	}
	e := FactoryEffect{ID: "effect-concurrent", Kind: kind, Status: "dispatched", WorkerRole: "implementer", ApprovalRevision: 1}
	item, err := s.Update(created.ID, "dispatch-effect", created.Version, json.RawMessage(`{"dispatch":"effect"}`), func(dst *FactoryItem) error {
		req := factoryReq()
		req.Config.TargetBranch = "main"
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		dst.State = "checking"
		dst.Branch = "marshal/factory/" + dst.ID
		dst.BaseSHA = "base"
		dst.PRs = []FactoryPR{{Number: 1, NodeID: "node", HeadRef: dst.Branch, BaseRef: "main", State: "open", HeadSHA: "head", BaseSHA: "base"}}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", TreeSHA: "tree"}}
		dst.Effects = []FactoryEffect{e}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return s, item, e
}

// conflictSeam is a FactoryEffects whose Execute loses a write as many times as
// the test asks and answers like loopEffects afterwards. settle runs before the
// conflict is returned: it stands in for the writer that moved the record while
// the effect was running.
type conflictSeam struct {
	*loopEffects
	mu        sync.Mutex
	conflicts int
	cause     error
	outcome   FactoryOutcome
	settle    func() error
}

func (f *conflictSeam) Execute(ctx context.Context, i FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	f.mu.Lock()
	lose := f.conflicts > 0
	if lose {
		f.conflicts--
	}
	f.mu.Unlock()
	if !lose {
		if _, err := f.loopEffects.Execute(ctx, i, e); err != nil {
			return FactoryOutcome{}, err
		}
		out := f.outcome
		out.EffectID = e.ID
		return out, nil
	}
	if f.settle != nil {
		if err := f.settle(); err != nil {
			return FactoryOutcome{}, err
		}
	}
	return FactoryOutcome{EffectID: e.ID}, f.cause
}

// TestFactoryConflictDoesNotStopTheItem is the live bug: a transient conflict —
// the item moved on, or a concurrent writer won the write the effect was making
// — reached finishEffect, matched neither the confirmed nor the refused
// classifications, and was journalled as an uncertain effect with a "recovery"
// decision. The Studio rendered that as "The factory lost track of the worker",
// so nine items told a person the factory had lost a worker it never lost.
//
// A conflict is not an unknown outcome: nothing about the work is in doubt, and
// no person has anything to decide. The effect goes back to the state the
// scheduler dispatches from — prepared, the same state a refused-before-it-
// started effect is left in — and the retry is journalled as its own event, so
// the item keeps running instead of sitting dispatched with nothing running
// (which no pass re-advances) until a restart turns it back into the recovery
// decision this test forbids.
func TestFactoryConflictDoesNotStopTheItem(t *testing.T) {
	cases := []struct {
		name   string
		runErr error
	}{
		{name: "bare", runErr: ErrFactoryConflict},
		{name: "wrapped", runErr: fmt.Errorf("%w: the item moved on to version 9", ErrFactoryConflict)},
		{name: "wrapped deep", runErr: fmt.Errorf("update: %w", fmt.Errorf("%w: request id reused", ErrFactoryConflict))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, item, e := factoryConflictRetryJournal(t, "update")
			now := time.Date(2026, 12, 15, 9, 30, 0, 0, time.UTC)
			c := NewFactoryController(s, &loopEffects{store: s}, func() time.Time { return now })
			err := c.finishEffect(context.Background(), item, e, func(context.Context, FactoryItem, FactoryEffect) (FactoryOutcome, error) {
				return FactoryOutcome{EffectID: e.ID}, tc.runErr
			})
			if !errors.Is(err, ErrFactoryConflict) {
				t.Fatalf("a conflict returned %v, want the conflict handed back for a retry", err)
			}
			saved := currentItem(t, s, item.ID)
			if len(saved.Effects) != 1 {
				t.Fatalf("the journal grew an entry for a conflict: %+v", saved.Effects)
			}
			last := saved.Effects[len(saved.Effects)-1]
			if last.Status == "uncertain" {
				t.Fatalf("a transient conflict was recorded as an uncertain outcome: %+v", last)
			}
			if last.Status != "prepared" {
				t.Fatalf("the effect is in %q, and only prepared is dispatched, so nothing would send it again", last.Status)
			}
			if factoryEffectInFlight(saved) {
				t.Fatalf("the item stands with an effect in flight and nothing running it: %+v", saved.Effects)
			}
			if saved.Decision != nil {
				t.Fatalf("a transient conflict asked a person to decide: %+v", saved.Decision)
			}
			if factoryHistoryCount(saved, "recovery") != 0 {
				t.Fatalf("a transient conflict was journalled as a recovery: %+v", saved.History)
			}
			if factoryHistoryCount(saved, "dispatch_conflict_retry") != 1 {
				// The retry is journalled in the item's own history, where a
				// person reads what happened, and it is not a decision.
				t.Fatalf("the retry was not journalled: %+v", saved.History)
			}
			if saved.State == "needs_input" {
				t.Fatalf("a transient conflict stopped the item for a person")
			}
		})
	}
}

// TestFactoryConflictIsRetriedEndToEnd is the half a comment cannot give: the
// conflict is journalled as a retry, and the scheduler's next pass for the same
// item sends the step again and settles it, so the item never stands with a
// dispatched effect and nothing running.
func TestFactoryConflictIsRetriedEndToEnd(t *testing.T) {
	ctx := context.Background()
	s, item, e := factoryConflictRetryJournal(t, "publish")
	now := time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC)
	seam := &conflictSeam{
		loopEffects: &loopEffects{store: s},
		conflicts:   1,
		cause:       fmt.Errorf("%w: the item moved on to version 9", ErrFactoryConflict),
		outcome:     FactoryOutcome{Confirmed: true, HeadSHA: "head-2", TreeSHA: "tree-2"},
	}
	c := NewFactoryController(s, seam, func() time.Time { return now })
	if err := c.finishEffect(ctx, item, e, seam.Execute); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("a conflict returned %v, want the conflict handed back for a retry", err)
	}
	handedBack := currentItem(t, s, item.ID)
	if factoryEffectInFlight(handedBack) {
		t.Fatalf("the effect was left in flight with nothing running it: %+v", handedBack.Effects)
	}
	// The pass a dispatched effect is never visited by: the conflict has to put
	// the item back where the scheduler dispatches from for this to send it.
	if err := c.scheduleItem(ctx, handedBack); err != nil {
		t.Fatalf("the pass after the conflict: %v", err)
	}
	if got := seam.kinds(); len(got) != 1 || got[0] != "publish" {
		t.Fatalf("the pass after the conflict sent %v, want the same step sent again", got)
	}
	saved := currentItem(t, s, item.ID)
	last := saved.Effects[len(saved.Effects)-1]
	if last.Status != "completed" {
		t.Fatalf("the retried step ended as %q, want it settled: %+v", last.Status, last)
	}
	if saved.Decision != nil || factoryHistoryCount(saved, "recovery") != 0 {
		t.Fatalf("the retry asked a person to decide: %+v %+v", saved.Decision, saved.History)
	}
	if factoryHistoryCount(saved, "dispatch_conflict_retry") != 1 {
		t.Fatalf("the retry was not journalled exactly once: %+v", saved.History)
	}
}

// TestFactoryConflictWhoseEffectAnotherWriterSettledAdvances is the common case:
// the record moved under the run, so the conflict branch finds the effect
// already settled by whoever moved it. There is nothing to retry and nothing to
// decide — it returns cleanly, journals nothing of its own, and the item goes on
// from the record the winner left.
func TestFactoryConflictWhoseEffectAnotherWriterSettledAdvances(t *testing.T) {
	ctx := context.Background()
	s, item, e := factoryConflictRetryJournal(t, "publish")
	now := time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC)
	p := item.PRs[0]
	// The winner's write moves the pull request to the head it published, and
	// the observation is the world after that write.
	p.HeadSHA = "head-2"
	p.Draft = false
	seam := &conflictSeam{
		loopEffects: &loopEffects{store: s, observation: FactoryObservation{PR: &p, BaseSHA: "base", HeadSHA: "head-2"}},
		conflicts:   1,
		cause:       fmt.Errorf("%w: the item moved on to version 9", ErrFactoryConflict),
		outcome:     FactoryOutcome{Confirmed: true, HeadSHA: "head-2", TreeSHA: "tree-2"},
	}
	settled := false
	seam.settle = func() error {
		// Another writer — a completion, a person's command — settles the same
		// effect while this run is in flight.
		current, err := s.Get(item.ID)
		if err != nil {
			return err
		}
		next, err := CompleteFactoryEffect(current, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, HeadSHA: "head-2", TreeSHA: "tree-2"}, now)
		if err != nil {
			return err
		}
		_, err = s.Update(current.ID, "other-writer", current.Version, json.RawMessage(`{"other":"writer"}`), func(dst *FactoryItem) error {
			*dst = next
			dst.Version = current.Version
			return nil
		}, now)
		settled = err == nil
		return err
	}
	c := NewFactoryController(s, seam, func() time.Time { return now })
	if err := c.finishEffect(ctx, item, e, seam.Execute); err != nil {
		t.Fatalf("a conflict whose effect another writer settled returned %v, want a clean return", err)
	}
	saved := currentItem(t, s, item.ID)
	if !settled {
		t.Fatalf("the other writer's write did not land: %+v", saved)
	}
	if factoryEffectInFlight(saved) {
		t.Fatalf("the item stands with an effect in flight and nothing running it: %+v", saved.Effects)
	}
	last := saved.Effects[len(saved.Effects)-1]
	if last.Status != "completed" {
		t.Fatalf("the winner's record was overwritten: %+v", last)
	}
	if saved.Decision != nil {
		t.Fatalf("a conflict that was already settled asked a person to decide: %+v", saved.Decision)
	}
	if factoryHistoryCount(saved, "recovery") != 0 {
		t.Fatalf("a conflict that was already settled was journalled as a recovery: %+v", saved.History)
	}
	if factoryHistoryCount(saved, "dispatch_conflict_retry") != 0 {
		t.Fatalf("the factory journalled a retry for an effect that had already settled: %+v", saved.History)
	}
	// Nothing is in flight, so the scheduler visits the item on its next pass
	// and takes it on from the completed effect.
	before := saved.Version
	if err := c.scheduleItem(ctx, saved); err != nil {
		t.Fatalf("the pass after the settled conflict: %v", err)
	}
	after := currentItem(t, s, item.ID)
	if after.Version == before && factorySameInSubstance(after, saved) {
		t.Logf("items after the pass: %+v", after)
		t.Fatalf("the item made no progress on the pass after the settled conflict: %+v", after)
	}
	if after.State == "needs_input" || after.Decision != nil {
		t.Fatalf("the item stopped for a person after a settled conflict: %+v", after)
	}
}

// TestFactoryUncertainFailureStillStopsTheItem guards the fix against
// over-reaching: a failure whose outcome really is unknown — the bridge cannot
// tell whether the work landed — still stops the item as it did before, with an
// uncertain effect and the recovery decision a person answers.
func TestFactoryUncertainFailureStillStopsTheItem(t *testing.T) {
	cases := []struct {
		name string
		kind string
	}{
		{name: "update", kind: "update"},
		{name: "publish", kind: "publish"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, item, e := factoryConflictRetryJournal(t, tc.kind)
			now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
			c := NewFactoryController(s, &loopEffects{store: s}, func() time.Time { return now })
			runErr := fmt.Errorf("%w: %s: the push may have landed", ErrFactoryUncertain, tc.kind)
			if err := c.finishEffect(context.Background(), item, e, func(context.Context, FactoryItem, FactoryEffect) (FactoryOutcome, error) {
				return FactoryOutcome{EffectID: e.ID}, runErr
			}); err != nil {
				t.Fatalf("an uncertain outcome returned %v, want it journalled", err)
			}
			saved := currentItem(t, s, item.ID)
			last := saved.Effects[len(saved.Effects)-1]
			if last.Status != "uncertain" {
				t.Fatalf("an unknown outcome was recorded as %q, want uncertain: %+v", last.Status, last)
			}
			if saved.Decision == nil || saved.Decision.Kind != "recovery" {
				t.Fatalf("an unknown outcome asked no recovery decision: %+v", saved.Decision)
			}
			if saved.Decision.Reason != runErr.Error() {
				t.Fatalf("the decision says %q, want the failure's own words %q", saved.Decision.Reason, runErr.Error())
			}
			if saved.State != "needs_input" {
				t.Fatalf("an unknown outcome left the item in %q, want it stopped for a person", saved.State)
			}
		})
	}
}

// TestFactoryCompletedUpdateIsConfirmed is the producer of the live evidence: a
// successful update returned its outcome unconfirmed, because the "update" case
// of Execute returns before the confirmation every other mechanical effect gets.
// CompleteFactoryEffect refuses an unconfirmed outcome with a bare
// ErrFactoryConflict, so every clean update was journalled as an uncertain
// effect with a "factory conflict" recovery decision — a race recorded as a lost
// worker. The merge ran and was pushed, so the outcome is known.
func TestFactoryCompletedUpdateIsConfirmed(t *testing.T) {
	ctx := context.Background()
	f := newRestackFixture(t)
	item, worker := unstackedDependent(f)

	gitText(t, f.work, "checkout", "main")
	gitText(t, f.work, "merge", "--no-ff", "-m", "merge the need", f.needAt)
	setLine(t, f.work, "line 2", "line 2 main")
	gitText(t, f.work, "commit", "-am", "main moves")
	gitText(t, f.work, "push", "origin", "main")
	mainAt := gitText(t, f.work, "rev-parse", "HEAD")

	e := FactoryEffect{ID: "update-1", Kind: "update", Status: "dispatched", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &worker, ExpectedHead: f.depAt, ExpectedBase: mainAt}
	out, err := f.effects.real.Execute(ctx, item, e)
	if err != nil || out.Error != "" {
		t.Fatalf("update: %v (%s)", err, out.Error)
	}
	if !out.Confirmed {
		t.Fatalf("a completed update returned an unconfirmed outcome: %+v", out)
	}

	// The consequence the live daemon journalled: CompleteFactoryEffect must
	// accept the outcome rather than refusing it as a conflict.
	item.Effects = []FactoryEffect{e}
	next, err := CompleteFactoryEffect(item, e.ID, out, time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("a completed update was refused: %v", err)
	}
	if len(next.Effects) == 0 || next.Effects[len(next.Effects)-1].Status != "completed" {
		t.Fatalf("a completed update did not settle its effect: %+v", next.Effects)
	}
	if next.Decision != nil {
		t.Fatalf("a completed update asked a person to decide: %+v", next.Decision)
	}
	if factoryHistoryCount(next, "recovery") != 0 {
		t.Fatalf("a completed update was journalled as a recovery: %+v", next.History)
	}
}
