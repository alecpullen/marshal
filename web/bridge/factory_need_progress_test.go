package bridge

// An item whose need goes back into progress after the Factory moved it onto the
// target branch: the dependent must wait for the need and rebuild on it, not stop
// and ask the person.
//
// Direct models 5 did the other thing. Its need merged, the Factory retargeted the
// dependent onto main and restacked it there, and then the need went back into
// progress — its own branch no longer only in main. The dependent's pull request
// then conflicted with main, the restack boundary could not name a base from a
// need that was not ready, and that refusal was raised as `need_conflict`: a
// question with no answer for the person, about a base the Factory derives
// itself (spec §4.3, §4.4).

import (
	"strings"
	"testing"
)

// TestFactoryNeedBackInProgressRebuildsOnIt is that loop, end to end: no
// question while the need works, and a rebuild on the need's new head once it is
// ready again.
func TestFactoryNeedBackInProgressRebuildsOnIt(t *testing.T) {
	forge := &retargetForge{}
	f, _ := newRetargetFixture(t, forge)
	target := landNeedInMain(t, f, "merge")
	needMergedIntoMain(t, f)
	f.effects.observedBase = target

	// The Factory moves the dependent onto main, as it does for a merged need.
	f.retarget(t)
	item := f.restacked()
	if item.Stack == nil || item.Stack.Kind != factoryStackTarget || item.Stack.BaseBranch != "main" {
		t.Fatalf("the stack after the merge is %+v, want the target branch", item.Stack)
	}
	if item.BaseSHA != target {
		t.Fatalf("the dependent stands on %q, want the merge %q", factorySeedShortSHA(item.BaseSHA), factorySeedShortSHA(target))
	}

	// The need goes back into progress. Its work is no longer only in main, and
	// the dependent's pull request now conflicts with the base it stands on.
	needNotReady(t, f)
	f.effects.mergeable = "conflicting"
	f.dep = item
	waiting := f.schedule()
	if waiting.Decision != nil {
		t.Fatalf("a need back in progress raised %+v, want a wait", waiting.Decision)
	}
	if waiting.State == "ready" {
		t.Fatalf("the dependent is ready on a main that no longer holds its need: %+v", waiting)
	}
	for _, e := range waiting.Effects {
		if e.Kind == "restack" && e.Status != "completed" {
			t.Fatalf("a restack was derived for a need that is not ready: %+v", waiting.Effects)
		}
	}
	// Waiting is not a decision's business either: nothing names a conflict of
	// needs, because there are no two needs to reconcile.
	for _, ev := range waiting.History {
		if ev.Kind == "needs_pending" && !strings.Contains(ev.Message, f.need.ID) {
			t.Fatalf("the wait names %q, want the need %s", ev.Message, f.need.ID)
		}
	}

	// The need is ready again on a new head: the dependent's pull request moves
	// back onto the need's branch, and the restack rebuilds the work on that head.
	f.effects.mergeable = ""
	head := f.repairNeed(func() { setLine(t, f.work, "line 3", "line 3 need again") })
	f.retarget(t)
	if item := currentItem(t, f.store, f.dep.ID); item.Stack == nil || item.Stack.BaseBranch != f.need.Branch {
		t.Fatalf("the retarget left the stack at %+v, want the need's branch %s", item.Stack, f.need.Branch)
	}
	var rebuilt FactoryItem
	for n := 0; n < 10; n++ {
		rebuilt = f.schedule()
		if rebuilt.Decision != nil || rebuilt.BaseSHA == head {
			break
		}
	}
	if rebuilt.Decision != nil {
		t.Fatalf("the rebuilt dependent raised %+v", rebuilt.Decision)
	}
	if rebuilt.Stack == nil || rebuilt.Stack.Kind != factoryStackNeed || rebuilt.Stack.BaseBranch != f.need.Branch {
		t.Fatalf("the stack is %+v, want the need's branch %s", rebuilt.Stack, f.need.Branch)
	}
	if moved := forge.moved(); len(moved) == 0 || moved[len(moved)-1].Number != 2 || moved[len(moved)-1].Base != f.need.Branch {
		t.Fatalf("the forge was asked for %+v, want pull request 2 back onto %s", moved, f.need.Branch)
	}
	if rebuilt.BaseSHA != head {
		t.Fatalf("the dependent stands on %q, want the need's new head %q", factorySeedShortSHA(rebuilt.BaseSHA), factorySeedShortSHA(head))
	}
	if len(rebuilt.Stack.Needs) != 1 || rebuilt.Stack.Needs[0].HeadSHA != head || rebuilt.Stack.Needs[0].Merged {
		t.Fatalf("the stack records %+v, want the need on %s", rebuilt.Stack.Needs, factorySeedShortSHA(head))
	}
}
