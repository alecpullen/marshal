package bridge

import (
	"testing"
	"time"
)

// pausedMidRoundItem is an item a person paused while its implementer was
// working on round 2: the turn was cancelled, so the round has no head, and the
// stop parked the worker without recording a step to resume into. The resume
// has already cleared the stop.
func pausedMidRoundItem() FactoryItem {
	i := publishedUnreviewedParkItem()
	i.Workers = []FactoryWorker{{AgentID: "agent-1", SessionID: "sess-1", Role: "implementer", SpawnEffectID: "spawn-1", Parked: true, ApprovalRevision: 1}}
	i.Rounds[1].HeadSHA, i.Rounds[1].TreeSHA = "", ""
	i.PRs = []FactoryPR{{Number: 1, State: "open", Draft: true, HeadSHA: "head-1", BaseSHA: "base"}}
	i.Effects = []FactoryEffect{
		{ID: "implement-2", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 2, ApprovalRevision: 1,
			Outcome: &FactoryOutcome{EffectID: "implement-2", Confirmed: true, StopReason: "cancelled", Error: `factory worker turn failed: worker turn ended with "cancelled"`}},
		{ID: "park-2", Kind: "park", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &i.Workers[0],
			Outcome: &FactoryOutcome{EffectID: "park-2", Confirmed: true}},
	}
	i.History = []FactoryEvent{
		{At: time.Now().Add(-3 * time.Minute), Kind: "stop_requested", Message: "the person paused the item"},
		{At: time.Now().Add(-2 * time.Minute), Kind: "stopped", Message: "the item is paused"},
		{At: time.Now().Add(-time.Minute), Kind: "resumed", Message: "the person resumed the item"},
	}
	return i
}

// TestFactoryResumeAfterAPauseMidRoundContinuesTheRound: a pause that cancelled
// the implementer's turn left a round with no head. No check can run on it, so
// the resumed item goes back to its implementer, in the same round, instead of
// waiting in checking for good.
func TestFactoryResumeAfterAPauseMidRoundContinuesTheRound(t *testing.T) {
	now := time.Now()
	obs := FactoryObservation{RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, HeadSHA: "head-1", TreeSHA: "tree-1", BaseSHA: "base", ObservedAt: now}
	next, resume, err := AdvanceFactory(pausedMidRoundItem(), obs, now)
	if err != nil {
		t.Fatal(err)
	}
	if resume == nil || resume.Kind != "resume" || resume.WorkerRole != "implementer" {
		t.Fatalf("derived %+v in state %q (decision %+v), want the implementer resumed", resume, next.State, next.Decision)
	}
	next, err = CompleteFactoryEffect(next, resume.ID, FactoryOutcome{EffectID: resume.ID, Confirmed: true}, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	got, e, err := AdvanceFactory(next, obs, now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "implement" || e.Round != 2 {
		t.Fatalf("derived %+v (decision %+v), want implement in round 2", e, got.Decision)
	}
	if len(got.Rounds) != 2 {
		t.Fatalf("rounds = %d, want the paused round continued", len(got.Rounds))
	}
}
