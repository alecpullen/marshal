package bridge

import (
	"strings"
	"testing"
	"time"
)

// reviewedCheckingItem is an item in checking whose newest round is reviewed
// and green, with its delivery pull request open and still marked ready: the
// state the three items of 14–15 December were left in when their work went
// back to them with no draft.
func reviewedCheckingItem() (FactoryItem, time.Time) {
	i, published := readyDeliveryItem(5)
	i.State = "checking"
	i.Effects[len(i.Effects)-1] = FactoryEffect{ID: "park-reviewer", Kind: "park", WorkerRole: "reviewer", Status: "completed", ApprovalRevision: 1}
	i.Workers = append(i.Workers, FactoryWorker{AgentID: "reviewer", SessionID: "session-reviewer", Role: "reviewer", SpawnEffectID: "spawn-reviewer", Parked: true})
	return i, published
}

// TestReadyEvidenceWaitingOnADraftRecoversByItself proves an item already in
// the stuck state recovers with no person: its round is reviewed and green and
// its pull request is the factory's own at the round's head over the factory's
// base, so the one thing the ready step still waits for is the draft. The draft
// is derived, and the next pass reads the pull request ready again.
func TestReadyEvidenceWaitingOnADraftRecoversByItself(t *testing.T) {
	i, published := reviewedCheckingItem()
	now := published.Add(3 * time.Hour)
	obs := readyConflictObservation(i, "clean", "target")

	got, e, err := AdvanceFactory(i, obs, now)
	if err != nil || e == nil || e.Kind != "set_draft" {
		t.Fatalf("a reviewed, green item whose pull request is not a draft derived %+v (decision %+v) err=%v, want the draft", e, got.Decision, err)
	}
	if step := draftForWorkStep(t, got, e.ID); step != "set_ready" {
		t.Fatalf("the draft precedes %q, want the ready step", step)
	}
	if got.Decision != nil || got.State == "ready" {
		t.Fatalf("state=%s decision=%+v, want the draft in flight and no decision", got.State, got.Decision)
	}
	// the draft completes: the pull request is a draft and the ready step is
	// the next pass's step.
	got = draftIsDone(t, got, e, now)
	got, e, err = AdvanceFactory(got, readyConflictObservation(got, "clean", "target"), now)
	if err != nil || e == nil || e.Kind != "set_ready" {
		t.Fatalf("after the draft derived %+v (decision %+v) err=%v, want the ready step", e, got.Decision, err)
	}
}

// TestReadyEvidenceWhoseHeadIsNotTheJournalsStillConflicts proves the recovery
// does not adopt a head: a pull request the journal does not record at the
// round's head is the ownership conflict it always was, and no draft is
// derived for it.
func TestReadyEvidenceWhoseHeadIsNotTheJournalsStillConflicts(t *testing.T) {
	i, published := reviewedCheckingItem()
	now := published.Add(3 * time.Hour)
	obs := readyConflictObservation(i, "clean", "target")
	moved := *obs.PR
	moved.HeadSHA = "somebody-elses-head"
	obs.PR = &moved
	i = pastForgePatience(i, now)

	got, e, err := AdvanceFactory(i, obs, now)
	if err != nil || e != nil || got.Decision == nil || got.Decision.Kind != "conflict" {
		t.Fatalf("a head that is not the journal's derived %+v decision=%+v err=%v, want the ownership conflict", e, got.Decision, err)
	}
	if factoryHistoryHas(got, factoryEventDraftForWork) {
		t.Fatalf("a changed head was drafted for: %+v", got.History)
	}
	if !strings.Contains(got.Decision.Reason, "ownership") && !strings.Contains(got.Decision.Reason, "changed") {
		t.Fatalf("the conflict does not name the change: %q", got.Decision.Reason)
	}
}
