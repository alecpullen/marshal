package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// TestFactoryConflictDoesNotStopTheItem is the live bug: a transient conflict —
// the item moved on, or a concurrent writer won the write the effect was making
// — reached finishEffect, matched neither the confirmed nor the refused
// classifications, and was journalled as an uncertain effect with a "recovery"
// decision. The Studio renders that as "The factory lost track of the worker",
// so nine items told a person the factory had lost a worker it never lost.
//
// A conflict is not an unknown outcome: nothing about the work is in doubt, and
// no person has anything to decide. It goes back to the caller, which retries
// it on a later pass exactly as every other conflict in the controller is
// retried, and the effect keeps the dispatch it was given.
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
			if last.Status != "dispatched" {
				t.Fatalf("the effect left the state it was dispatched in: %q", last.Status)
			}
			if saved.Decision != nil {
				t.Fatalf("a transient conflict asked a person to decide: %+v", saved.Decision)
			}
			if factoryHistoryCount(saved, "recovery") != 0 {
				t.Fatalf("a transient conflict was journalled as a recovery: %+v", saved.History)
			}
			if saved.State == "needs_input" {
				t.Fatalf("a transient conflict stopped the item for a person")
			}
		})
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
