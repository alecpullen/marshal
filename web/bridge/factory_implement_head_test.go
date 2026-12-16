package bridge

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// twoLiveWorkers is an item whose implementer has just resumed beside a
// reviewer that is not parked yet: the shape a repair round has, because a
// reviewer is parked only once its review's round is finished. The implementer's
// checkout stands at one commit and the reviewer's at another.
func twoLiveWorkers(t *testing.T) (*Fleet, FactoryItem, string, string) {
	t.Helper()
	f, ws := observerFixture(t)
	if f.git == nil {
		t.Skip("git is unavailable")
	}
	checkout := func(msg string) (string, string) {
		dir := filepath.Join(t.TempDir(), "checkout")
		gitText(t, "", "init", "-q", dir)
		gitText(t, dir, "config", "user.email", "test@example.com")
		gitText(t, dir, "config", "user.name", "Test")
		gitText(t, dir, "commit", "-q", "--allow-empty", "-m", msg)
		return dir, gitText(t, dir, "rev-parse", "HEAD")
	}
	implDir, implHead := checkout("the implementer's merge")
	reviewDir, reviewHead := checkout("the reviewed head")
	if implHead == reviewHead {
		t.Fatal("the fixture's checkouts stand at one commit")
	}
	impl := FactoryWorker{AgentID: "a-impl", SessionID: "s-impl", Role: "implementer", SpawnEffectID: "spawn-1"}
	review := FactoryWorker{AgentID: "a-review", SessionID: "s-review", Role: "reviewer", SpawnEffectID: "spawn-2"}
	for _, w := range []struct {
		worker FactoryWorker
		dir    string
	}{{impl, implDir}, {review, reviewDir}} {
		if err := ws.PutAgent(Agent{ID: w.worker.AgentID, Project: w.dir, SessionID: w.worker.SessionID, OwnerID: DefaultOwnerID, Origin: OriginUI,
			FactoryItemID: "i-1", FactoryRole: w.worker.Role, FactorySpawnEffectID: w.worker.SpawnEffectID}); err != nil {
			t.Fatal(err)
		}
	}
	// The reviewer is listed after the implementer, as it is spawned after it.
	return f, FactoryItem{ID: "i-1", Workers: []FactoryWorker{impl, review}}, implHead, reviewHead
}

// TestFactoryObserveReadsTheImplementersCheckoutBesideALiveReviewer pins the
// root cause of item 51258dec: with the reviewer still live, the observation
// carried the reviewer's reviewed head, so a repair's implement outcome
// recorded the head the repair started from and its publish was held for ever.
func TestFactoryObserveReadsTheImplementersCheckoutBesideALiveReviewer(t *testing.T) {
	f, item, implHead, reviewHead := twoLiveWorkers(t)
	obs, err := newFactoryWorkers(f).Observe(context.Background(), item)
	if err != nil {
		t.Fatal(err)
	}
	if obs.HeadSHA == reviewHead {
		t.Fatalf("the observation read the reviewer's checkout %s, not the implementer's", reviewHead)
	}
	if obs.HeadSHA != implHead || obs.TreeSHA != gitText(t, f.ws.mustAgentProject(t, "a-impl"), "rev-parse", "HEAD^{tree}") {
		t.Fatalf("observed %s/%s, want the implementer's %s", obs.HeadSHA, obs.TreeSHA, implHead)
	}
	// With the implementer parked the reviewer's checkout is still what a
	// review reads.
	a, _ := f.ws.Agent("a-impl")
	a.FactoryParked = true
	if err := f.ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	obs, err = newFactoryWorkers(f).Observe(context.Background(), item)
	if err != nil || obs.HeadSHA != reviewHead {
		t.Fatalf("a review's observation read %q (%v), want %s", obs.HeadSHA, err, reviewHead)
	}
}

func (w *Workspace) mustAgentProject(t *testing.T, id string) string {
	t.Helper()
	a, ok := w.Agent(id)
	if !ok {
		t.Fatalf("no agent %s", id)
	}
	return a.Project
}

// staleImplementationItem is item 51258dec as its journal held it after the
// bug: the implementer merged the target and committed in its checkout, the
// implement outcome recorded the head the turn started from, and the publish of
// the recorded head was held.
func staleImplementationItem(t *testing.T, r *repairFixture) (FactoryItem, string, string) {
	t.Helper()
	item, started := r.detachedPublish(false, false, "uncertain")
	// The implementer's turn: merge the target into the branch and commit
	// the repair on top of it.
	gitText(t, r.depWork, "checkout", "-B", r.dep.Branch)
	target := r.onNeedBranch(func() { setLine(t, r.work, "line 18", "line 18 target") })
	gitText(t, r.depWork, "fetch", "origin", r.need.Branch)
	gitText(t, r.depWork, "merge", "--no-edit", target)
	setLine(t, r.depWork, "line 20", "line 20 repaired")
	gitText(t, r.depWork, "add", "f.txt")
	gitText(t, r.depWork, "commit", "-m", "the repair after the merge")
	head := gitText(t, r.depWork, "rev-parse", "HEAD")
	if head == started {
		t.Fatal("the fixture's repair did not move the checkout")
	}
	saved, err := r.store.Update(item.ID, "stale", item.Version, json.RawMessage(`{}`), func(i *FactoryItem) error {
		// The turn started from the candidate: the outcome recorded it again.
		i.Rounds[len(i.Rounds)-1].HeadSHA = started
		i.Effects[len(i.Effects)-2].Outcome.HeadSHA = started
		factoryDecision(i, "recovery", errFactoryImplementationHeadDiffers.Error(), r.now)
		i.Decision.EffectID = i.Effects[len(i.Effects)-1].ID
		i.State = "recovering"
		return nil
	}, r.now)
	if err != nil {
		t.Fatal(err)
	}
	return saved, started, head
}

// TestFactoryReconcileAdoptsAnImplementationThatCommittedPastItsRecordedHead is
// the recovery for an item the bug already stranded: the checkout is a clean
// descendant of the recorded head, so reconcile records the real head and
// requeues the publish, which then pushes it.
func TestFactoryReconcileAdoptsAnImplementationThatCommittedPastItsRecordedHead(t *testing.T) {
	ctx := context.Background()
	r := newRepairFixture(t)
	item, started, head := staleImplementationItem(t, r)

	got, err := r.ctrl.Command(ctx, item.ID, FactoryCommand{Kind: "reconcile", RequestID: "reconcile", ExpectedVersion: item.Version})
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil && got.Decision.Kind == "recovery" {
		t.Fatalf("reconcile left the hold: %+v", got.Decision)
	}
	implement := got.Effects[len(got.Effects)-2]
	round := got.Rounds[len(got.Rounds)-1]
	if implement.Outcome.HeadSHA != head || round.HeadSHA != head || round.TreeSHA != gitText(t, r.depWork, "rev-parse", "HEAD^{tree}") {
		t.Fatalf("the implementation records %s and the round %s, want %s (started at %s)", implement.Outcome.HeadSHA, round.HeadSHA, head, started)
	}
	var adopted bool
	for _, h := range got.History {
		adopted = adopted || h.Kind == "implementation_head_adopted"
	}
	if !adopted {
		t.Fatalf("the journal does not say the head was adopted: %+v", got.History)
	}
	got = startScheduled(t, r.ctrl, r.store, got.ID)
	last := factoryLastEffect(got)
	if last.Kind != "publish" || last.Status != "completed" || last.Outcome == nil || last.Outcome.Error != "" || last.Outcome.HeadSHA != head {
		t.Fatalf("the publish did not complete on the adopted head: %+v (decision %+v)", last, got.Decision)
	}
	if r.pushed(got.Branch) != head {
		t.Fatalf("the remote is at %s, want %s", r.pushed(got.Branch), head)
	}
}

// TestFactoryReconcileKeepsTheHoldWhenTheCheckoutIsNotACleanDescendant keeps the
// adoption honest: a checkout that is dirty, or that does not descend from the
// recorded head, is evidence of something other than the implementer's own
// work, and the hold stands.
func TestFactoryReconcileKeepsTheHoldWhenTheCheckoutIsNotACleanDescendant(t *testing.T) {
	for _, tc := range []struct {
		name  string
		alter func(*repairFixture, string, string)
	}{
		{"dirty", func(r *repairFixture, _, _ string) { setLine(r.t, r.depWork, "line 16", "uncommitted") }},
		{"unrelated head", func(r *repairFixture, started, _ string) {
			gitText(r.t, r.depWork, "reset", "--hard", started+"~1")
			setLine(r.t, r.depWork, "line 15", "something else")
			gitText(r.t, r.depWork, "add", "f.txt")
			gitText(r.t, r.depWork, "commit", "-m", "a different history")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			r := newRepairFixture(t)
			item, started, head := staleImplementationItem(t, r)
			tc.alter(r, started, head)
			got, err := r.ctrl.Command(ctx, item.ID, FactoryCommand{Kind: "reconcile", RequestID: "reconcile", ExpectedVersion: item.Version})
			if err != nil {
				t.Fatal(err)
			}
			if got.Decision == nil || got.Decision.Kind != "recovery" || !strings.Contains(got.Decision.Reason, "differs from the recorded implementation") {
				t.Fatalf("the hold was lifted: %+v", got.Decision)
			}
			if got.Effects[len(got.Effects)-2].Outcome.HeadSHA != started {
				t.Fatalf("the recorded implementation was rewritten to %s", got.Effects[len(got.Effects)-2].Outcome.HeadSHA)
			}
		})
	}
}
