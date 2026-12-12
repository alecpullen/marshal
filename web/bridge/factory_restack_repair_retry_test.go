package bridge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// repairPendingItem is the live item 12a2c194: a stacked item whose round 1 is
// published, whose restack onto new main conflicted, and whose repair implement
// turn was refused before it ran, which raised worker_failed. The worker is
// parked, as the park the decision handed back left it.
func repairPendingItem(t *testing.T) (FactoryItem, time.Time) {
	t.Helper()
	i, published := stackedOnMergedNeed()
	now := published.Add(time.Hour)
	obs := waitingObservation(i, "conflicting", "new-main")

	got, e := advanceUnparked(t, i, obs, now)
	if e == nil || e.Kind != "restack" {
		t.Fatalf("a conflicting stacked PR derived %+v, want a restack", e)
	}
	got, err := CompleteFactoryEffect(got, e.ID, restackConflictOutcome(e, "new-main"), now)
	if err != nil {
		t.Fatal(err)
	}
	got, e = advanceUnparked(t, got, waitingObservation(got, "conflicting", "new-main"), now)
	if e == nil || e.Kind != "implement" || e.ExpectedBase != "new-main" {
		t.Fatalf("the conflicted restack derived %+v, want the repair implement", e)
	}
	// The turn was refused before it ran (the implementer's runtime did not
	// survive a restart): the effect failed and the item asks a person.
	got, err = CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, Error: "unknown agent"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision == nil || got.Decision.Kind != "worker_failed" {
		t.Fatalf("the refused repair raised %+v, want worker_failed", got.Decision)
	}
	return got, now
}

// parkAsWaiting journals the park parkWaiting writes for a decision, naming the
// step the item continues into.
func parkAsWaiting(t *testing.T, i FactoryItem, now time.Time) FactoryItem {
	t.Helper()
	w := factoryWorker(i, "implementer")
	if w == nil {
		t.Fatal("no implementer")
	}
	next := factoryCopy(i)
	e := factoryNext(&next, "park", "implementer", 0, now)
	next.Effects[len(next.Effects)-1].ResumeTo = factoryResumeTo(i, now)
	next.Effects[len(next.Effects)-1].Status = "completed"
	next.Effects[len(next.Effects)-1].Outcome = &FactoryOutcome{EffectID: e.ID, Confirmed: true}
	for n := range next.Workers {
		if next.Workers[n].Role == "implementer" {
			next.Workers[n].Parked = true
		}
	}
	next.History = append(next.History, FactoryEvent{At: now, Kind: "parked_waiting", EffectID: e.ID, Message: next.Effects[len(next.Effects)-1].ResumeTo})
	return next
}

// TestFactoryRetryAfterConflictingRestackRepairsTheConflict: a zero-round retry
// of the refused repair continues into the repair implement, never a restack of
// a branch that was never rebased.
func TestFactoryRetryAfterConflictingRestackRepairsTheConflict(t *testing.T) {
	got, now := repairPendingItem(t)
	got = parkAsWaiting(t, got, now)
	if err := factoryApplyCommand(&got, FactoryCommand{RequestID: "retry-1", Kind: "retry", DecisionID: got.Decision.ID, Reason: "retry"}, now); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"new-main", "newer-main", ""} {
		obs := waitingObservation(got, "conflicting", target)
		next, e := advanceUnparked(t, got, obs, now)
		if e == nil || e.Kind != "implement" {
			t.Fatalf("target %q: the retry derived %+v (decision %+v), want the repair implement", target, e, next.Decision)
		}
		if e.ExpectedBase != "new-main" {
			t.Fatalf("target %q: the repair stands on %q, want new-main", target, e.ExpectedBase)
		}
		if next.Stack.State == factoryStackRestacking {
			t.Fatalf("target %q: the stack was marked restacking while the repair is owed", target)
		}
	}
}

// TestFactoryRetryAfterConflictingRestackIsTheSameRepairRound: the retried
// repair is the round the refused one opened, on the base the conflicting
// restack named, spending nothing, and its prompt still carries the conflict.
func TestFactoryRetryAfterConflictingRestackIsTheSameRepairRound(t *testing.T) {
	got, now := repairPendingItem(t)
	rounds := len(got.Rounds)
	got = parkAsWaiting(t, got, now)
	if err := factoryApplyCommand(&got, FactoryCommand{RequestID: "retry-1", Kind: "retry", DecisionID: got.Decision.ID, Reason: "retry"}, now); err != nil {
		t.Fatal(err)
	}
	next, e := advanceUnparked(t, got, waitingObservation(got, "conflicting", "newer-main"), now)
	if e == nil || e.Kind != "implement" {
		t.Fatalf("derived %+v (decision %+v), want the repair implement", e, next.Decision)
	}
	if len(next.Rounds) != rounds || e.Round != rounds {
		t.Fatalf("the retried repair is round %d of %d rounds, want it to take the refused round's place (%d rounds)", e.Round, len(next.Rounds), rounds)
	}
	if next.Rounds[len(next.Rounds)-1].BaseSHA != "new-main" {
		t.Fatalf("the round stands on %q, want new-main", next.Rounds[len(next.Rounds)-1].BaseSHA)
	}
	prompt, err := BuildFactoryPrompt(next, *e)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"new-main", "app/floor.dart", "git merge new-main"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("the retried turn's prompt lacks %q:\n%s", want, prompt)
		}
	}
}

// TestFactoryRepairOwedAcrossARefusedTurnWithoutARetry: the derivation right
// after the refusal, before any park, is the repair again and never a restack.
func TestFactoryRepairOwedAcrossARefusedTurnWithoutARetry(t *testing.T) {
	got, now := repairPendingItem(t)
	got.Decision = nil
	got.State = "repairing"
	for _, target := range []string{"new-main", "newer-main", ""} {
		next, e := advanceUnparked(t, got, waitingObservation(got, "conflicting", target), now)
		if e == nil || e.Kind != "implement" {
			t.Fatalf("target %q: derived %+v (decision %+v), want the repair implement", target, e, next.Decision)
		}
	}
}

// TestFactoryRestackIsDueAgainOncePublishedRepair: the repair owed is paid by a
// publish. After it the branch stands on the base and a base that moves again is
// restacked as before.
func TestFactoryRestackIsDueAgainOncePublishedRepair(t *testing.T) {
	i, published := stackedOnMergedNeed()
	now := published.Add(time.Hour)
	got, e := advanceUnparked(t, i, waitingObservation(i, "conflicting", "new-main"), now)
	if e == nil || e.Kind != "restack" {
		t.Fatalf("derived %+v, want a restack", e)
	}
	got, err := CompleteFactoryEffect(got, e.ID, restackConflictOutcome(e, "new-main"), now)
	if err != nil {
		t.Fatal(err)
	}
	got, e = advanceUnparked(t, got, waitingObservation(got, "conflicting", "new-main"), now)
	if e == nil || e.Kind != "implement" {
		t.Fatalf("derived %+v, want the repair implement", e)
	}
	got, err = CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, HeadSHA: "head2", TreeSHA: "tree2", Report: &FactoryReport{OperationID: e.ID, Outcome: "complete", Summary: "resolved"}}, now)
	if err != nil {
		t.Fatal(err)
	}
	got = parkedAfterPublish(t, got, now)
	if factoryRestackRepairPending(got) != nil {
		t.Fatal("a published repair is still owed")
	}
	obs := waitingObservation(got, "conflicting", "newest-main")
	obs.PR.HeadSHA = got.Rounds[len(got.Rounds)-1].HeadSHA
	if _, e := advanceUnparked(t, got, obs, now); e == nil || e.Kind != "restack" {
		t.Fatalf("a base that moved after the repair derived %+v, want a restack", e)
	}
}

const wedgedRestackRefusal = "factory effect outcome uncertain: restack: factory: " + factoryRestackNotOnBase + " 96c20d073574"

// wedgedRestackItem journals item 12a2c194 as it stood: round 1 published, a
// restack onto new main that conflicted, the repair turn refused (an empty round
// 2 behind it), and the restack the zero-round retry derived refused on its own
// precondition and journalled uncertain, with a recovery decision nobody can
// clear. repairDone says a repair round completed and published first, which
// leaves nothing owed.
func wedgedRestackItem(t *testing.T, s *FactoryStore, repairDone bool) (FactoryItem, FactoryWorker) {
	t.Helper()
	req := factoryReq()
	req.Config.TargetBranch = "main"
	created, err := s.Create(req, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	w := FactoryWorker{AgentID: "2f744f9d92fbb10f", SessionID: "session", Role: "implementer", SpawnEffectID: "spawn"}
	at := time.Date(2026, 12, 12, 7, 24, 19, 0, time.UTC)
	item, err := s.Update(created.ID, "wedge", created.Version, json.RawMessage(`{"wedge":true}`), func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: at}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "new-main"
		dst.Stack = &FactoryStack{BaseBranch: "main", Kind: factoryStackTarget, State: factoryStackRestacking, Needs: []FactoryStackNeed{{ItemID: "need", Merged: true}}}
		dst.Workers = []FactoryWorker{w}
		dst.PRs = []FactoryPR{{Number: 1, HeadRef: dst.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "head", BaseSHA: "new-main"}}
		dst.Rounds = []FactoryRound{
			{Number: 1, ApprovalRevision: 1, ImplementEffectID: "implement-1", BaseSHA: "old-main", HeadSHA: "head", TreeSHA: "tree"},
			{Number: 2, ApprovalRevision: 1, ImplementEffectID: "implement-2", BaseSHA: "new-main"},
		}
		done := func(id, kind string, out FactoryOutcome) FactoryEffect {
			out.EffectID = id
			out.Confirmed = true
			return FactoryEffect{ID: id, Kind: kind, Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &w, CreatedAt: at, Outcome: &out}
		}
		dst.Effects = []FactoryEffect{
			done("spawn", "spawn", FactoryOutcome{Worker: &w}),
			done("implement-1", "implement", FactoryOutcome{}),
			done("publish-1", "publish", FactoryOutcome{HeadSHA: "head", TreeSHA: "tree"}),
			done("restack-1", "restack", FactoryOutcome{BaseSHA: "new-main", Error: factoryRestackConflictReason("new-main", []string{"web/bridge/mcp_factory_tools.go"})}),
			done("implement-2", "implement", FactoryOutcome{Error: "unknown agent"}),
		}
		dst.Effects[3].ExpectedBase = "old-main"
		dst.Effects[4].Round, dst.Effects[4].ExpectedBase = 2, "new-main"
		if repairDone {
			dst.Rounds[1].HeadSHA, dst.Rounds[1].TreeSHA = "head2", "tree2"
			dst.Effects[4].Outcome = &FactoryOutcome{EffectID: "implement-2", Confirmed: true}
			dst.Effects = append(dst.Effects, done("publish-2", "publish", FactoryOutcome{HeadSHA: "head2", TreeSHA: "tree2"}))
		}
		dst.Effects = append(dst.Effects, FactoryEffect{ID: "restack-2", Kind: "restack", Status: "uncertain", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &w, ExpectedBase: "new-main", CreatedAt: at.Add(time.Hour)})
		dst.History = append(dst.History, FactoryEvent{At: at.Add(time.Hour + time.Second), Kind: "recovery", Message: wedgedRestackRefusal})
		factoryDecision(dst, "recovery", wedgedRestackRefusal, at.Add(time.Hour+time.Second))
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return item, w
}

// TestWedgedRestackRefusalRecoversOnAPlainCheck: an item journalled uncertain on
// the restack's precondition refusal, with a conflict repair still owed, is
// settled by Check again — no attestation, no round — and the repair implement
// is what the scheduler sends next, on the base the conflicting restack named.
func TestWedgedRestackRefusalRecoversOnAPlainCheck(t *testing.T) {
	for _, kind := range []string{"recover", "reconcile"} {
		t.Run(kind, func(t *testing.T) {
			s, err := OpenFactoryStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			item, w := wedgedRestackItem(t, s, false)
			fx := &wedgeEffects{alive: w.AgentID}
			c := NewFactoryController(s, fx, time.Now)
			c.admitAfterRecovery()
			rounds, effects := len(item.Rounds), len(item.Effects)

			if _, err := c.Command(context.Background(), item.ID, FactoryCommand{RequestID: "retry-1", ExpectedVersion: item.Version, Kind: "retry", DecisionID: item.Decision.ID, Reason: "again"}); err == nil {
				t.Fatal("retry was accepted on the wedged item, which the factory refuses")
			}
			got, err := c.Command(context.Background(), item.ID, FactoryCommand{RequestID: "check-1", ExpectedVersion: item.Version, Kind: kind, Reason: "Continue"})
			if err != nil {
				t.Fatalf("%s: %v", kind, err)
			}
			if got.Decision != nil {
				t.Fatalf("a decision still waits for a person: %+v", got.Decision)
			}
			if last := got.Effects[len(got.Effects)-1]; last.ID != "restack-2" || last.Status != "completed" || last.Outcome == nil || last.Outcome.Error == "" {
				t.Fatalf("the refused restack is %+v, want it settled as a failure", last)
			}
			if len(got.Effects) != effects {
				t.Fatalf("settling added an effect: %d (was %d)", len(got.Effects), effects)
			}
			if got.Stack.State == factoryStackRestacking {
				t.Fatal("the stack is still restacking")
			}
			for _, ev := range got.History {
				if ev.Kind == "operator_attestation" {
					t.Fatalf("an attestation was recorded: %+v", ev)
				}
			}

			if err := c.tick(context.Background()); err != nil {
				t.Fatal(err)
			}
			waitFor(t, 5*time.Second, "the repair to be dispatched", func() bool { return len(fx.executed()) > 0 })
			ran := fx.executed()[0]
			if ran.Kind != "implement" || ran.ExpectedBase != "new-main" || ran.Round != rounds {
				t.Fatalf("dispatched %+v, want the repair implement of round %d on new-main", ran, rounds)
			}
			again, err := s.Get(item.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(again.Rounds) != rounds {
				t.Fatalf("the repair spent a round: %d rounds, want %d", len(again.Rounds), rounds)
			}
		})
	}
}

// TestWedgedRestackRefusalSettlesOnRestart: start-up recovery clears the same
// item without an operator.
func TestWedgedRestackRefusalSettlesOnRestart(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item, w := wedgedRestackItem(t, s, false)
	c := NewFactoryController(s, &wedgeEffects{alive: w.AgentID}, time.Now)
	if err := c.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if last := got.Effects[len(got.Effects)-1]; last.Status != "completed" || got.Decision != nil {
		t.Fatalf("recovery left %s with decision %+v", last.Status, got.Decision)
	}
}

// TestRestackRefusalIsOnlySettledWhileARepairIsOwed: the same refusal with the
// repair published first is not this wedge, and stays uncertain for a person.
func TestRestackRefusalIsOnlySettledWhileARepairIsOwed(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item, w := wedgedRestackItem(t, s, true)
	if factoryRestackRefusedOnBase(item, item.Effects[len(item.Effects)-1]) {
		t.Fatal("a refusal after a published repair was read as the wedge")
	}
	c := NewFactoryController(s, &wedgeEffects{alive: w.AgentID}, time.Now)
	if err := c.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if last := got.Effects[len(got.Effects)-1]; last.Status != "uncertain" {
		t.Fatalf("the restack is %s, want it left uncertain", last.Status)
	}
}
