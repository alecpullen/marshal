package bridge

import (
	"strings"
	"testing"
	"time"
)

// prepushFailedPublish appends to the journal the publish a failed pre-push
// check stopped: nothing was pushed, and the controller completes the publish
// all the same so the implementer answers the check in the round it is already
// in (design C4). The completion is journalled with the publish's own kind, so
// it reads like the completion of a push that landed.
func prepushFailedPublish(i FactoryItem, id string) FactoryItem {
	i.Effects = append(i.Effects, FactoryEffect{ID: id, Kind: "publish", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1,
		Outcome: &FactoryOutcome{EffectID: id, StopReason: factoryPrePushFailed, Confirmed: true}})
	i.History = append(i.History,
		FactoryEvent{Kind: "prepush_failed", EffectID: id, Message: "the pre-push check check.sh failed; nothing was pushed (1 in a row)"},
		FactoryEvent{Kind: "effect_completed", EffectID: id, Message: "publish"},
	)
	return i
}

// TestFactoryPrePushFailureLeavesTheConflictOwed is the debt a push that never
// happened must not pay: the merge the repair made is still in the checkout, the
// pull request still conflicts, and the next round is still the round the
// conflict asked for. A completion the pre-push check stopped is not the merge
// landing.
func TestFactoryPrePushFailureLeavesTheConflictOwed(t *testing.T) {
	i := prepushFailedPublish(owedConflictItem("0123abcd"), "publish-2")

	target, ok := factoryConflictRepairTarget(i)
	if !ok || target != "0123abcd" {
		t.Fatalf("a publish that pushed nothing answered the conflict: target=%q ok=%v", target, ok)
	}

	// The guard reads the same derivation, so the round that owes the merge has
	// a cause it can state and is sent rather than answered with
	// nothing_to_repair.
	if causes := factoryRoundCausesOf(i, 2, len(i.Effects)-1); causes.Conflict != "0123abcd" || !causes.any() {
		t.Fatalf("the round that owes the merge has no cause: %+v", causes)
	}

	// The round the implementer's next turn opens still names the merge, because
	// the merge is still owed.
	e := factoryNext(&i, "implement", "implementer", 2, time.Now())
	prompt, err := BuildFactoryPrompt(i, *e)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"conflicts with", "git merge 0123abcd"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("the prompt lost the merge a failed push never made (%q):\n%s", want, prompt)
		}
	}
}

// TestFactoryLandedPublishAnswersTheConflict is the other side of it: a publish
// that did push answers the conflict, so the reader is not simply ignoring every
// completion.
func TestFactoryLandedPublishAnswersTheConflict(t *testing.T) {
	i := owedConflictItem("0123abcd")
	i.Effects = append(i.Effects, FactoryEffect{ID: "publish-2", Kind: "publish", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1,
		Outcome: &FactoryOutcome{EffectID: "publish-2", Confirmed: true, HeadSHA: "merged", TreeSHA: "tree"}})
	i.History = append(i.History, FactoryEvent{Kind: "effect_completed", EffectID: "publish-2", Message: "publish"})

	if target, ok := factoryConflictRepairTarget(i); ok {
		t.Fatalf("a landed publish left the conflict owed: target=%q", target)
	}
}

// TestFactoryPrePushFailureLeavesTheRestackConflictOwed is the same debt on the
// restack path: a rebase git could not replay is answered by the merge the
// implementer publishes, never by a push the pre-push check stopped.
func TestFactoryPrePushFailureLeavesTheRestackConflictOwed(t *testing.T) {
	i := prepushFailedPublish(loopItem(), "publish-1")
	i.Effects = append([]FactoryEffect{{ID: "restack-1", Kind: "restack", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
		Outcome: &FactoryOutcome{EffectID: "restack-1", Confirmed: true, BaseSHA: "new-main", Error: factoryRestackConflictReason("new-main", []string{"app/floor.dart"})}}}, i.Effects...)

	owed := factoryRestackRepairBefore(i, len(i.Effects))
	if owed == nil || owed.ID != "restack-1" {
		t.Fatalf("a publish that pushed nothing answered the restack conflict: %+v", owed)
	}

	// The implementer answers the check and publishes again, which is a publish
	// of its own: the head that carries the merge reaches the remote, and the
	// restack repair is answered.
	landed := i
	landed.Effects = append(landed.Effects, FactoryEffect{ID: "publish-2", Kind: "publish", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1,
		Outcome: &FactoryOutcome{EffectID: "publish-2", Confirmed: true, HeadSHA: "merged", TreeSHA: "tree"}})
	landed.History = append(landed.History, FactoryEvent{Kind: "effect_completed", EffectID: "publish-2", Message: "publish"})
	if owed := factoryRestackRepairBefore(landed, len(landed.Effects)); owed != nil {
		t.Fatalf("a landed publish left the restack conflict owed: %+v", owed)
	}
}
