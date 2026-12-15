// web/bridge/factory_restack_off_base_test.go — a restack whose branch does not
// stand on the base the journal replays from, and the merge that owes.
package bridge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// moveJournalOntoBase records the dependent as standing on base without its
// branch having followed: what a conflicted restack and a repair that never
// merged leave behind. The round, the item and its pull request all name base,
// so the restack the next boundary derives replays from a commit the checkout
// does not descend from.
func (f *restackFixture) moveJournalOntoBase(base string) {
	f.t.Helper()
	saved, err := f.store.Update(f.dep.ID, "off-base", f.dep.Version, json.RawMessage(`{"offBase":true}`), func(dst *FactoryItem) error {
		dst.BaseSHA = base
		dst.Rounds[len(dst.Rounds)-1].BaseSHA = base
		dst.PRs[len(dst.PRs)-1].BaseSHA = base
		return nil
	}, f.now)
	if err != nil {
		f.t.Fatal(err)
	}
	f.dep = saved
}

// TestFactoryRestackOffItsBaseThatConflictsGoesToTheImplementer is the live
// loop: the journal's base is a commit the branch never merged, so the restack
// refused on that precondition, which was journalled uncertain, then "not run",
// and the person's retry derived the same restack again. The merge of the base
// into the branch conflicts, which is the implementer's to resolve, so the
// restack settles definitely as the conflict it is.
func TestFactoryRestackOffItsBaseThatConflictsGoesToTheImplementer(t *testing.T) {
	f := newRestackFixture(t)
	// The need moves the very line the dependent changed.
	newHead := f.repairNeed(func() { setLine(t, f.work, "line 10", "line 10 need") })
	f.moveJournalOntoBase(newHead)

	item := f.restacked()
	last := f.lastEffect(item)
	if last.Kind != "restack" || last.Status != "completed" || last.Outcome == nil || last.Outcome.BaseSHA != newHead || !last.Outcome.Confirmed {
		t.Fatalf("the restack is %+v, want a definite conflict naming %s", last, newHead)
	}
	if !strings.Contains(last.Outcome.Error, "f.txt") {
		t.Fatalf("the conflict does not name the file: %q", last.Outcome.Error)
	}
	if item.Decision != nil {
		t.Fatalf("a conflict raised a decision: %+v", item.Decision)
	}
	if !factoryHistoryHas(item, "restack_conflict") {
		t.Fatalf("no restack_conflict event: %+v", item.History)
	}
	for _, ev := range item.History {
		if ev.Kind == "recovery" {
			t.Fatalf("the restack was journalled uncertain: %+v", ev)
		}
	}
	if got := f.pushed(item.Branch); got != f.depAt {
		t.Fatalf("the restack published %q, want the remote left at %q", got, f.depAt)
	}

	item = f.schedule()
	e := f.lastEffect(item)
	if e.Kind != "implement" || e.WorkerRole != "implementer" {
		t.Fatalf("the conflicted restack derived %+v (decision %+v), want the implementer's repair", e, item.Decision)
	}
	prompt, err := BuildFactoryPrompt(item, e)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{newHead, "conflicts in", "f.txt", "git merge " + newHead, "never rebase", "never force-push"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the repair's prompt lacks %q:\n%s", want, prompt)
		}
	}
}

// A branch off its recorded base whose merge with the new base is clean has no
// conflict to name, and is still the implementer's merge rather than a restack
// that cannot run.
func TestFactoryRestackOffItsBaseThatMergesCleanlyGoesToTheImplementer(t *testing.T) {
	f := newRestackFixture(t)
	// A line the dependent did not touch, so the merge needs no resolution.
	newHead := f.repairNeed(func() { setLine(t, f.work, "line 18", "line 18 need") })
	f.moveJournalOntoBase(newHead)

	item := f.restacked()
	last := f.lastEffect(item)
	if last.Status != "completed" || last.Outcome == nil || last.Outcome.BaseSHA != newHead || !last.Outcome.Confirmed || last.Outcome.Error == "" {
		t.Fatalf("the restack is %+v, want a definite outcome naming %s", last, newHead)
	}
	if item.Decision != nil {
		t.Fatalf("a restack that could not replay raised a decision: %+v", item.Decision)
	}
	item = f.schedule()
	e := f.lastEffect(item)
	if e.Kind != "implement" {
		t.Fatalf("derived %+v (decision %+v), want the implementer's merge", e, item.Decision)
	}
	prompt, err := BuildFactoryPrompt(item, e)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "git merge "+newHead) {
		t.Errorf("the prompt lacks the merge instruction:\n%s", prompt)
	}
}

// offBaseRefusal is the journalled text of the restack's refusal on its base.
const offBaseRefusal = "factory effect outcome uncertain: restack: factory: " + factoryRestackNotOnBase + " 9fde6fbce7fb"

// stuckOffBaseItem is the live item as it stood: a conflicted restack whose
// repair published (so nothing is owed), and a later restack that refused on its
// base and is journalled uncertain with a recovery decision.
func stuckOffBaseItem(t *testing.T, s *FactoryStore) (FactoryItem, FactoryWorker) {
	t.Helper()
	item, w := wedgedRestackItem(t, s, true)
	got, err := s.Update(item.ID, "stuck", item.Version, json.RawMessage(`{"stuck":true}`), func(dst *FactoryItem) error {
		dst.PRs[len(dst.PRs)-1].HeadSHA = "head2"
		dst.Decision = nil
		dst.History = dst.History[:len(dst.History)-1]
		dst.History = append(dst.History, FactoryEvent{At: dst.Effects[len(dst.Effects)-1].CreatedAt.Add(time.Second), Kind: "recovery", Message: offBaseRefusal})
		factoryDecision(dst, "recovery", offBaseRefusal, dst.Effects[len(dst.Effects)-1].CreatedAt.Add(time.Second))
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return got, w
}

func recoverOffBase(t *testing.T, observe func(FactoryItem) FactoryObservation) (FactoryItem, FactoryItem) {
	t.Helper()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	item, _ := stuckOffBaseItem(t, s)
	c := NewFactoryController(s, &recoveryEffects{observation: observe(item)}, time.Now)
	if err := c.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	return item, got
}

// TestFactoryRecoverySettlesAnOffBaseRestackIntoTheConflictRepair: an item
// already holding the uncertain restack, with a clean checkout on its own branch
// at the recorded head, is given the merge to make instead of a worker_failed
// that a retry would only repeat.
func TestFactoryRecoverySettlesAnOffBaseRestackIntoTheConflictRepair(t *testing.T) {
	_, got := recoverOffBase(t, func(i FactoryItem) FactoryObservation {
		return FactoryObservation{HeadSHA: "head2", TreeSHA: "tree2", Branch: i.Branch}
	})

	last := got.Effects[len(got.Effects)-1]
	if last.ID != "restack-2" || last.Status != "completed" || last.Outcome == nil || !last.Outcome.Confirmed || last.Outcome.BaseSHA != "new-main" || last.Outcome.Error == "" {
		t.Fatalf("the refused restack is %+v outcome %+v, want the definite conflict naming new-main", last, last.Outcome)
	}
	if got.Decision != nil {
		t.Fatalf("a decision still waits for a person: %+v", got.Decision)
	}
	if factoryHistoryHas(got, "restack_not_run") {
		t.Fatal("the restack was settled as one that did not run")
	}
	if !factoryHistoryHas(got, "restack_conflict") {
		t.Fatalf("the conflict was not journalled: %+v", got.History)
	}
	if factoryRestackRepairPending(got) == nil {
		t.Fatal("the merge the branch owes is not pending")
	}

	// What the controller derives next is the implementer's merge, never the
	// restack again.
	now := time.Now()
	next, e, err := advanceFactory(emptyJournalView, got, movedBaseObservation(got), now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "implement" || e.WorkerRole != "implementer" {
		t.Fatalf("derived %+v (decision %+v), want the implementer's repair", e, next.Decision)
	}
	prompt, err := BuildFactoryPrompt(next, *e)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"git merge new-main", "never rebase"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the repair's prompt lacks %q:\n%s", want, prompt)
		}
	}
}

// A restack that genuinely could not run still behaves as it did: a checkout
// that is dirty, or on another branch, is the precondition refusing, so it is
// settled as not run and the person retries it, never given the base to merge.
// And an observation that does not prove the checkout is where the refusal left
// it settles nothing.
func TestFactoryRecoveryLeavesAnOffBaseRestackItCannotProve(t *testing.T) {
	cases := map[string]struct {
		observe func(FactoryItem) FactoryObservation
		settled bool
	}{
		"head moved": {func(i FactoryItem) FactoryObservation {
			return FactoryObservation{HeadSHA: "rebased", TreeSHA: "tree", Branch: i.Branch}
		}, false},
		"rebase underway": {func(i FactoryItem) FactoryObservation {
			return FactoryObservation{HeadSHA: "head2", TreeSHA: "tree", Branch: i.Branch, InProgress: true, Dirty: true}
		}, false},
		"observation lost": {func(FactoryItem) FactoryObservation { return FactoryObservation{Error: "boom"} }, false},
		"dirty": {func(i FactoryItem) FactoryObservation {
			return FactoryObservation{HeadSHA: "head2", TreeSHA: "tree", Branch: i.Branch, Dirty: true}
		}, true},
		"another branch": {func(FactoryItem) FactoryObservation {
			return FactoryObservation{HeadSHA: "head2", TreeSHA: "tree", Branch: "scratch"}
		}, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, got := recoverOffBase(t, tc.observe)
			last := got.Effects[len(got.Effects)-1]
			if !tc.settled {
				if last.Status != "uncertain" {
					t.Fatalf("the restack was settled without proof: %+v", last)
				}
				return
			}
			if last.Status != "completed" || last.Outcome == nil || last.Outcome.BaseSHA != "" || !strings.Contains(last.Outcome.Error, "restack did not run") {
				t.Fatalf("the restack that could not run is %+v (outcome %+v), want it settled as not run", last, last.Outcome)
			}
			if got.Decision == nil || got.Decision.Kind != "worker_failed" || !factoryHistoryHas(got, "restack_not_run") {
				t.Fatalf("the settle is not the not-run failure: %+v", got.Decision)
			}
		})
	}
}

// TestFactoryRestackNotRunMessageSaysWhatWasObserved: the settle names the
// checkout as it was seen. A dirty checkout is called dirty; a clean one, whose
// restack stopped for another reason, is never called "not clean".
func TestFactoryRestackNotRunMessageSaysWhatWasObserved(t *testing.T) {
	built := stuckRestackItem()
	head := built.PRs[len(built.PRs)-1].HeadSHA

	dirty := recoverStuckRestack(t, FactoryObservation{HeadSHA: head, TreeSHA: "tree", Dirty: true, Branch: built.Branch})
	msg := dirty.Effects[len(dirty.Effects)-1].Outcome.Error
	for _, want := range []string{"restack did not run", "not clean", "uncommitted", built.Branch, "recorded"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the dirty-checkout message lacks %q: %q", want, msg)
		}
	}

	clean := recoverStuckRestack(t, FactoryObservation{HeadSHA: head, TreeSHA: "tree", Branch: built.Branch})
	msg = clean.Effects[len(clean.Effects)-1].Outcome.Error
	if strings.Contains(msg, "not clean") || strings.Contains(msg, "uncommitted") {
		t.Errorf("a clean checkout was described as dirty: %q", msg)
	}
	for _, want := range []string{"restack did not run", "clean", built.Branch, "recorded"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the clean-checkout message lacks %q: %q", want, msg)
		}
	}
	if clean.Decision == nil || clean.Decision.Reason != msg && !strings.Contains(clean.Decision.Reason, msg) {
		t.Errorf("the decision does not carry the message: %+v", clean.Decision)
	}
}

// TestFactoryRetryOfAnOffBaseRestackNotRunConflictsDefinitely: an item that
// already holds the restack settled as "not run", with the worker_failed the
// person was handed, needs no journal edit. The retry runs the restack again,
// and the restack now answers with the conflict instead of the same refusal.
func TestFactoryRetryOfAnOffBaseRestackNotRunConflictsDefinitely(t *testing.T) {
	f := newRestackFixture(t)
	newHead := f.repairNeed(func() { setLine(t, f.work, "line 10", "line 10 need") })
	f.moveJournalOntoBase(newHead)

	const msg = "the restack did not run: the checkout was not clean on the item's own branch, and it still stands at the head the journal recorded"
	stuck, err := f.store.Update(f.dep.ID, "stuck", f.dep.Version, json.RawMessage(`{"stuck":true}`), func(dst *FactoryItem) error {
		w := dst.Workers[0]
		dst.Effects = append(dst.Effects, FactoryEffect{ID: "restack-old", Kind: "restack", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &w, ExpectedBase: newHead, CreatedAt: f.now,
			Outcome: &FactoryOutcome{EffectID: "restack-old", Error: msg, Confirmed: true}})
		dst.Stage = "restack"
		dst.State = "needs_input"
		dst.History = append(dst.History, FactoryEvent{At: f.now, Kind: "restack_not_run", EffectID: "restack-old", Message: msg})
		factoryDecision(dst, "worker_failed", msg, f.now)
		return nil
	}, f.now)
	if err != nil {
		t.Fatal(err)
	}
	f.dep = stuck
	retried, err := f.ctrl.Command(context.Background(), stuck.ID, FactoryCommand{RequestID: "retry-1", ExpectedVersion: stuck.Version, Kind: "retry", DecisionID: stuck.Decision.ID, Reason: "again"})
	if err != nil {
		t.Fatal(err)
	}
	f.dep = retried

	item := f.scheduledUntil()
	last := f.lastEffect(item)
	if item.Decision != nil {
		t.Fatalf("the retry stopped for the person again: %+v", item.Decision)
	}
	if last.Kind != "implement" && !(last.Kind == "restack" && last.Outcome != nil && last.Outcome.BaseSHA == newHead) {
		t.Fatalf("the retry ended at %+v, want the conflict or the implementer's merge", last)
	}
	if !factoryHistoryHas(item, "restack_conflict") {
		t.Fatalf("the retried restack did not conflict definitely: %+v", item.History)
	}
}
