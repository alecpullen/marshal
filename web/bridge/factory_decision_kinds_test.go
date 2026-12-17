package bridge

import (
	"strings"
	"testing"
	"time"
)

// dispatchedReadyItem is an item whose ready step has been dispatched: the pull
// request is a draft, the round's checks and review have passed, and the step that
// clears the draft is in flight.
func dispatchedReadyItem(t *testing.T) (FactoryItem, *FactoryEffect) {
	t.Helper()
	i, published := parkedDeliveryItem(60)
	i.State = "checking"
	e := factoryNext(&i, "set_ready", "", 0, published.Add(time.Hour))
	i.Effects[len(i.Effects)-1].Status = "dispatched"
	return i, e
}

// TestFactoryRefusalsAreRaisedUnderTheirOwnKind keeps `conflict` meaning ownership
// (design D2): a ready step that refused before dispatch for any other cause says
// what it was, with its own message, and only a pull request whose identity, branch,
// base or head moved outside factory ownership is raised as a conflict.
func TestFactoryRefusalsAreRaisedUnderTheirOwnKind(t *testing.T) {
	for name, tc := range map[string]struct {
		stopReason string
		want       string
	}{
		"a round with nothing to describe it": {stopReason: "", want: "ready_refused"},
		"a pull request that is not there":    {stopReason: "", want: "ready_refused"},
		"a changed head":                      {stopReason: factoryStopOwnershipChanged, want: "conflict"},
	} {
		i, e := dispatchedReadyItem(t)
		reason := "factory effect refused before dispatch: the round carries nothing to describe the pull request with"
		done, err := CompleteFactoryEffect(i, e.ID, FactoryOutcome{
			EffectID: e.ID, Error: reason, StopReason: tc.stopReason, Confirmed: true,
		}, i.UpdatedAt.Add(time.Hour))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if done.Decision == nil || done.Decision.Kind != tc.want {
			t.Fatalf("%s: decision = %+v, want %s", name, done.Decision, tc.want)
		}
		if !strings.Contains(done.Decision.Reason, "nothing to describe") {
			t.Fatalf("%s: the decision lost the refusal's own message: %q", name, done.Decision.Reason)
		}
	}
}

// TestFactoryWritesTheNarrationARoundDidNot is design D2's repair of the one refusal
// the factory can answer itself: a round that recorded no narration is described from
// its own report, so the ready step goes on instead of stopping the item for words
// nobody wrote — and the body says where its words came from.
func TestFactoryWritesTheNarrationARoundDidNot(t *testing.T) {
	round := FactoryRound{
		Number: 2, BaseSHA: "base", HeadSHA: "head",
		Implementation: &FactoryReport{
			OperationID: "implement", Outcome: "complete", InputsAccessible: true,
			Summary: "accepted a retarget the forge made onto the target branch",
		},
		CI: passedCI("head"),
	}
	body, err := composeFactoryPRBody([]FactoryRound{round}, nil, "head")
	if err != nil {
		t.Fatalf("a round with no narration was refused: %v", err)
	}
	if !strings.Contains(body, "accepted a retarget the forge made") {
		t.Fatalf("the body does not carry the round's report:\n%s", body)
	}
	if !strings.Contains(body, "written from the round's report") {
		t.Fatalf("the body does not say where its words came from:\n%s", body)
	}
	if !strings.Contains(body, "## Issue") || !strings.Contains(body, "## Verification") {
		t.Fatalf("the body is missing the sections a reader expects:\n%s", body)
	}

	// A round with no report at all is still described: the strongest form of no
	// narration is now a description that says so, not a refusal.
	empty, err := composeFactoryPRBody([]FactoryRound{{Number: 3, BaseSHA: "base", HeadSHA: "head"}}, nil, "head")
	if err != nil {
		t.Fatalf("a round with no report was refused: %v", err)
	}
	if !strings.Contains(empty, "Round 3") {
		t.Fatalf("the body does not name the round it describes:\n%s", empty)
	}
}
