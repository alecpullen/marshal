// web/bridge/factory_first_round_after_restack_test.go — a stacked item is
// seeded, published and given its draft pull request on its need's branch
// before any round exists. A restack and a park on such an item leave the
// journal with no round, and the next derivation is the implementer's first
// round on the restacked base, not an error; and every instant the controller
// journals is UTC whatever zone its clock reads in.
package bridge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

const restackedBase = "new-main"

// stackedBeforeAnyRound is a stacked item whose need merged: seeded, published
// and given a draft pull request on the need's branch, retargeted to main and
// restacked onto restackedBase, all before its first implementation round. The
// caller adds the park the chain under test ends in.
func stackedBeforeAnyRound() (FactoryItem, time.Time) {
	published := time.Date(2026, 12, 12, 3, 0, 0, 0, time.UTC)
	i := loopItem()
	i.State = "checking"
	i.BaseSHA = restackedBase
	i.Stack = &FactoryStack{BaseBranch: "main", Kind: factoryStackTarget, State: factoryStackStacked, Needs: []FactoryStackNeed{{ItemID: "need", Merged: true}}}
	i.Workers = []FactoryWorker{{AgentID: "agent", SessionID: "session", Role: "implementer", SpawnEffectID: "spawn", Parked: true}}
	i.PRs = []FactoryPR{{Number: 1, NodeID: "node", HeadRef: i.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "restacked-head", BaseSHA: restackedBase}}
	i.Rounds = nil
	i.History = []FactoryEvent{{At: published, Kind: "pr_retargeted", Message: "pull request #1 moved from need to main"}}
	return i, published
}

func restackedEffect(id string) FactoryEffect {
	return FactoryEffect{ID: id, Kind: "restack", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1,
		Outcome: &FactoryOutcome{EffectID: id, Confirmed: true, BaseSHA: restackedBase, HeadSHA: "restacked-head", TreeSHA: "restacked-tree"}}
}

func doneEffect(id, kind string) FactoryEffect {
	return FactoryEffect{ID: id, Kind: kind, Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1,
		Outcome: &FactoryOutcome{EffectID: id, Confirmed: true, HeadSHA: "published-head", TreeSHA: "published-tree"}}
}

// seedChainThenRestackThenPark is seed → publish → create_pr → restack → park.
func seedChainThenRestackThenPark() (FactoryItem, time.Time) {
	i, now := stackedBeforeAnyRound()
	i.Effects = []FactoryEffect{
		doneEffect("seed", "seed"),
		doneEffect("publish", "publish"),
		{ID: "create_pr", Kind: "create_pr", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "create_pr", Confirmed: true, PR: &i.PRs[0]}},
		restackedEffect("restack"),
		{ID: "park", Kind: "park", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &i.Workers[0]},
	}
	i.Stage = "park"
	return i, now
}

// parkedForRestackThenRestackedThenPark is park(resumeTo restack) → resume →
// restack → park(resumeTo empty).
func parkedForRestackThenRestackedThenPark() (FactoryItem, time.Time) {
	i, now := stackedBeforeAnyRound()
	i.Effects = []FactoryEffect{
		doneEffect("seed", "seed"),
		doneEffect("publish", "publish"),
		{ID: "create_pr", Kind: "create_pr", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "create_pr", Confirmed: true, PR: &i.PRs[0]}},
		{ID: "park-wait", Kind: "park", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, ResumeTo: "restack", Worker: &i.Workers[0]},
		{ID: "resume", Kind: "resume", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &i.Workers[0]},
		restackedEffect("restack"),
		{ID: "park", Kind: "park", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &i.Workers[0]},
	}
	i.Stage = "park"
	return i, now
}

func noRoundObservation(i FactoryItem) FactoryObservation {
	pr := i.PRs[len(i.PRs)-1]
	return FactoryObservation{
		RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true,
		HeadSHA: pr.HeadSHA, RemoteHead: pr.HeadSHA, BaseSHA: i.BaseSHA, TargetHead: restackedBase,
		PR: &pr,
	}
}

// TestFactoryImplementerParkWithNoRoundStartsTheFirstRound is the live stall:
// "factory: no round for review", raised on every pass for a stacked item whose
// restack and park came before any round. The parked implementer resumes, and
// its first round stands on the base the restack recorded.
func TestFactoryImplementerParkWithNoRoundStartsTheFirstRound(t *testing.T) {
	chains := map[string]func() (FactoryItem, time.Time){
		"seed publish create_pr restack park":       seedChainThenRestackThenPark,
		"park resume restack park with no resumeTo": parkedForRestackThenRestackedThenPark,
	}
	for name, build := range chains {
		t.Run(name, func(t *testing.T) {
			i, published := build()
			now := published.Add(time.Hour)
			obs := noRoundObservation(i)
			if len(i.Rounds) != 0 {
				t.Fatalf("fixture has %d rounds", len(i.Rounds))
			}

			// The implementer is parked, so the first step is the resume that
			// reloads its session, exactly as for any step in its checkout.
			got, e, err := AdvanceFactory(i, obs, now)
			if err != nil {
				t.Fatalf("derivation failed: %v", err)
			}
			if e == nil || e.Kind != "resume" || e.WorkerRole != "implementer" {
				t.Fatalf("derived %+v (decision %+v), want the resume of the parked implementer", e, got.Decision)
			}
			if len(got.Rounds) != 0 {
				t.Fatalf("the resume started a round: %+v", got.Rounds)
			}
			got = completeEffect(t, got, e, now)
			got.Workers[0].Parked = false

			got, e, err = AdvanceFactory(got, obs, now)
			if err != nil {
				t.Fatalf("derivation after the resume failed: %v", err)
			}
			if e == nil || e.Kind != "implement" || e.WorkerRole != "implementer" || e.Round != 1 {
				t.Fatalf("derived %+v (decision %+v), want implement round 1", e, got.Decision)
			}
			if e.ExpectedBase != restackedBase {
				t.Fatalf("the first round expects base %q, want the restacked base %q", e.ExpectedBase, restackedBase)
			}
			if len(got.Rounds) != 1 || got.Rounds[0].Number != 1 || got.Rounds[0].BaseSHA != restackedBase {
				t.Fatalf("rounds are %+v, want round 1 standing on %s", got.Rounds, restackedBase)
			}
			if got.State != "implementing" {
				t.Fatalf("state is %q, want implementing", got.State)
			}
		})
	}
}

// A worker that is not parked goes straight into the first round.
func TestFactoryLiveImplementerParkWithNoRoundImplementsAtOnce(t *testing.T) {
	i, published := seedChainThenRestackThenPark()
	i.Workers[0].Parked = false
	got, e, err := AdvanceFactory(i, noRoundObservation(i), published.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "implement" || e.Round != 1 || e.ExpectedBase != restackedBase {
		t.Fatalf("derived %+v (decision %+v), want implement round 1 on %s", e, got.Decision, restackedBase)
	}
}

// TestReviewerSpawnsWhileCIIsWaiting: a park after a real published round
// starts the reviewer on the pushed head at once, while that head's checks are
// still running, instead of leaving the item in checking until they finish
// (design C3, decision 1). The first-round rule is only for an item that has no
// round.
func TestReviewerSpawnsWhileCIIsWaiting(t *testing.T) {
	i, published := parkedDeliveryItem(3600)
	now := published.Add(time.Minute)
	got, e, err := AdvanceFactory(i, waitingObservation(i, "clean", ""), now)
	if err != nil {
		t.Fatalf("derivation failed: %v", err)
	}
	if e == nil || e.Kind != "spawn" || e.WorkerRole != "reviewer" {
		t.Fatalf("a published round waiting for checks derived %+v, want the reviewer started on its head", e)
	}
	if e.ExpectedHead != "head" {
		t.Fatalf("the reviewer was started on %q, want the head the round published", e.ExpectedHead)
	}
	if got.Decision != nil || len(got.Rounds) != 1 {
		t.Fatalf("item has decision %+v and %d rounds, want the reviewer starting on round 1", got.Decision, len(got.Rounds))
	}
}

// The journal is the whole input: an item already in this state on a running
// factory recovers on the next controller pass with no command.
func TestFactoryControllerRecoversAStalledNoRoundParkOnItsOwn(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := waitingItem(t, s, "no-round-park")
	saved, err := s.Update(item.ID, "stall", item.Version, json.RawMessage(`{"stall":true}`), func(dst *FactoryItem) error {
		stalled, _ := seedChainThenRestackThenPark()
		dst.Decision = nil
		dst.State = "checking"
		dst.Stage = "park"
		dst.BaseSHA = restackedBase
		dst.Stack = stalled.Stack
		dst.Rounds = nil
		dst.Workers = []FactoryWorker{{AgentID: "implementer", SessionID: "session", Role: "implementer", SpawnEffectID: "spawn", Parked: true}}
		dst.PRs = []FactoryPR{{Number: 1, NodeID: "node", HeadRef: dst.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "restacked-head", BaseSHA: restackedBase}}
		dst.Effects = stalled.Effects
		for n := range dst.Effects {
			if dst.Effects[n].Worker != nil {
				w := dst.Workers[0]
				dst.Effects[n].Worker = &w
			}
		}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	f := &waitingParkEffects{store: s, observation: FactoryObservation{BaseSHA: restackedBase, RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}}
	gate := newEffectGate()
	f.gates = map[string]*effectGate{"implement": gate}
	defer close(gate.release)
	c := NewFactoryController(s, f, time.Now)
	c.admitAfterRecovery()
	for pass := 0; pass < 2; pass++ {
		if err := c.tick(context.Background()); err != nil {
			t.Fatalf("pass %d: %v", pass, err)
		}
	}
	gate.awaitEntered(t, 1, "the first round")
	if got, want := f.kinds(), []string{"resume", "implement"}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("the stalled item ran %v, want %v", got, want)
	}
	after, err := s.Get(saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Rounds) != 1 || after.Rounds[0].BaseSHA != restackedBase {
		t.Fatalf("rounds are %+v, want round 1 on %s", after.Rounds, restackedBase)
	}
}

// aedt is the zone a bridge in Sydney journals in when it forgets to convert.
var aedt = time.FixedZone("AEDT", 11*3600)

func assertJournalIsUTC(t *testing.T, i FactoryItem, kinds ...string) {
	t.Helper()
	want := map[string]bool{}
	for _, k := range kinds {
		want[k] = false
	}
	for _, ev := range i.History {
		if _, off := ev.At.Zone(); off != 0 {
			t.Errorf("event %s is stamped %s, want UTC", ev.Kind, ev.At.Format(time.RFC3339))
		}
		if _, ok := want[ev.Kind]; ok {
			want[ev.Kind] = true
		}
	}
	for k, seen := range want {
		if !seen {
			t.Errorf("no %s event in the history %+v", k, i.History)
		}
	}
	for _, e := range i.Effects {
		if _, off := e.CreatedAt.Zone(); off != 0 {
			t.Errorf("effect %s (%s) is stamped %s, want UTC", e.ID, e.Kind, e.CreatedAt.Format(time.RFC3339))
		}
	}
}

// TestFactoryParkAndResumeEventsAreJournalledInUTC: the park of a waiting item
// and the resume that ends the wait took the controller's clock as it was, so a
// bridge in a local zone wrote parked_waiting and resumed_after_waiting beside
// neighbours stamped Z.
func TestFactoryParkAndResumeEventsAreJournalledInUTC(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := waitingItem(t, s, "utc")
	f := &waitingParkEffects{store: s, observation: FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}}
	c := NewFactoryController(s, f, func() time.Time { return time.Date(2026, 12, 12, 14, 52, 41, 0, aedt) })
	c.admitAfterRecovery()
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	parked, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	retried, err := c.Command(context.Background(), item.ID, FactoryCommand{
		RequestID: "retry-1", ExpectedVersion: parked.Version, Kind: "retry",
		DecisionID: "decision-1", Reason: "publish what is there", AdditionalRounds: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = retried
	for pass := 0; pass < 2; pass++ {
		if err := c.tick(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	after, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	var parkedAt time.Time
	for _, ev := range after.History {
		if ev.Kind == "parked_waiting" {
			parkedAt = ev.At
		}
	}
	if want := time.Date(2026, 12, 12, 3, 52, 41, 0, time.UTC); !parkedAt.Equal(want) {
		t.Fatalf("parked_waiting is at %s, want the same instant as %s", parkedAt, want)
	}
	assertJournalIsUTC(t, after, "parked_waiting", "resumed_after_waiting")
}

// TestFactoryRetargetEventIsJournalledInUTC: pr_retargeted was written with the
// controller's clock as it came.
func TestFactoryRetargetEventIsJournalledInUTC(t *testing.T) {
	forge := &retargetForge{}
	f, effects := newRetargetFixture(t, forge)
	landNeedInMain(t, f, "merge")
	needMergedIntoMain(t, f)
	f.ctrl = NewFactoryController(f.store, effects, func() time.Time { return f.now.In(aedt) })
	f.ctrl.admitAfterRecovery()
	t.Cleanup(func() { _ = f.ctrl.Quiesce() })

	f.retarget(t)
	item := currentItem(t, f.store, f.dep.ID)
	ev := lastEvent(item, "pr_retargeted")
	if ev.Kind == "" {
		t.Fatalf("no pr_retargeted event in %+v", item.History)
	}
	if _, off := ev.At.Zone(); off != 0 || !ev.At.Equal(f.now) {
		t.Fatalf("pr_retargeted is stamped %s, want %s", ev.At.Format(time.RFC3339), f.now.Format(time.RFC3339))
	}
}
