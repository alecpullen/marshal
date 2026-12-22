package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The delivery choice: what a continued run does once the completion merged its
// delivery pull request (contract.FactoryDeliveryChoice). The run ends
// (finish), continues on a new branch in a new pull request (new_pr), or hands
// its work over to a new draft (hand_over). These tests reach the decision
// through the completion's own run fixtures (factory_completion_run_test.go)
// and answer it through the controller's command path, the way the Studio and
// factory_act do.

// deliveryTarget is the head the forge reports for the target branch in these
// tests: not the base the merged round stands on, so a round derived on it is
// told apart from the merged one.
const deliveryTarget = "target-head"

// mergedObservation is the observation of an item whose delivery pull request
// merged: the forge's answer the closure pass reads.
func mergedObservation(now time.Time) FactoryObservation {
	merged := reviewedPR(12)
	merged.State = "merged"
	return FactoryObservation{RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, ObservedAt: now, PR: &merged}
}

// deliveryController is a controller over s whose forge answers from forge,
// whose observation is pinned, and whose target branch head reads as
// deliveryTarget.
func deliveryController(s *FactoryStore, forge *batchForge, obs FactoryObservation, now time.Time) (*FactoryController, *runEffects) {
	target := deliveryTarget
	c, effects := runController(s, forge, obs, func() time.Time { return now })
	effects.target = &target
	return c, effects
}

// deliveryRun reaches the delivery decision a continued run stops on: a
// completion the person authorized to merge the delivery pull request — and
// whose record shows Merge only, not Complete and merge — merged it, the effect
// in flight settled, and the controller parked the implementer while it waits
// for the person. A Complete and merge would have finished the run instead
// (factoryClosureModeOf). The merged round and the initial grant are journalled
// the way a run that implemented, published and merged once leaves them.
func deliveryRun(t *testing.T, now time.Time) (*FactoryStore, *FactoryController, *runEffects, FactoryItem) {
	t.Helper()
	s, item := runJournal(t, now, 12)
	// The store's clock is the fixture's, so the items this run closes are not
	// archived against the wall clock when a test lists them (spec D2).
	s.now = func() time.Time { return now }
	item = seedMergedRound(t, s, item, now)
	item = seedBatch(t, s, item, FactoryMergeBatch{
		ID: "batch-run", RequestID: "merge-run", State: "complete", RunChoice: "continue",
		Steps: []FactoryMergeStep{seedStep(12, "confirmed", "merged")},
	})
	forge := &batchForge{prs: map[int]FactoryPR{12: reviewedPR(12)}}
	c, effects := deliveryController(s, forge, mergedObservation(now), now)
	runTick(t, c)
	settleRunEffect(t, s, item.ID, now)
	runTick(t, c)
	c.active.Wait()
	decided := currentItem(t, s, item.ID)
	if decided.State != "needs_input" || decided.Decision == nil || decided.Decision.Kind != "delivery_decision" {
		t.Fatalf("the continued run did not reach the delivery decision: %s %+v", decided.State, decided.Decision)
	}
	if len(decided.Workers) != 1 || !decided.Workers[0].Parked {
		t.Fatalf("the continued run did not park its implementer while it waits: %+v", decided.Workers)
	}
	return s, c, effects, decided
}

// seedMergedRound journals the round the merged delivery pull request was
// published from, and the initial grant an approval makes, so the item reads
// like a run that has implemented, published and merged once.
func seedMergedRound(t *testing.T, s *FactoryStore, item FactoryItem, now time.Time) FactoryItem {
	t.Helper()
	saved, err := s.Update(item.ID, "seed-round", item.Version, json.RawMessage(`{"round":true}`), func(dst *FactoryItem) error {
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: dst.Effects[0].ID, BaseSHA: "base", HeadSHA: "head-12", TreeSHA: "tree-12", StartedAt: now}}
		dst.Grants = []FactoryGrant{{ID: "initial", Reason: "initial approval", AdditionalRounds: 5, At: now}}
		return nil
	}, now)
	if err != nil {
		t.Fatalf("seed round: %v", err)
	}
	return saved
}

// updateItem journals one change a test needs to an item.
func updateItem(t *testing.T, s *FactoryStore, item FactoryItem, tag string, mutate func(*FactoryItem) error, now time.Time) FactoryItem {
	t.Helper()
	saved, err := s.Update(item.ID, tag, item.Version, json.RawMessage(`{"test":true}`), mutate, now)
	if err != nil {
		t.Fatalf("%s: %v", tag, err)
	}
	return saved
}

// deliveryCommand is the command a surface sends to answer the delivery
// decision with one choice.
func deliveryCommand(requestID string, item FactoryItem, choice, brief string) FactoryCommand {
	return FactoryCommand{
		RequestID: requestID, Kind: "delivery_choice", ExpectedVersion: item.Version,
		DecisionID: item.Decision.ID, Delivery: &FactoryDeliveryChoice{Choice: choice, Brief: brief},
	}
}

// historyOf answers the event of one kind the item journalled last, if any.
func historyOf(i FactoryItem, kind string) (FactoryEvent, bool) {
	for n := len(i.History) - 1; n >= 0; n-- {
		if i.History[n].Kind == kind {
			return i.History[n], true
		}
	}
	return FactoryEvent{}, false
}

// landStep derives the item's next step the way the scheduler does, journals
// it as the item's effect completed with the outcome a worker or forge would
// report, and applies mutate the way the completion of that kind would, so the
// next derivation sees a settled step. It answers the kind derived.
func landStep(t *testing.T, s *FactoryStore, item FactoryItem, now time.Time, outcome func(FactoryEffect) FactoryOutcome, mutate func(*FactoryItem)) (FactoryItem, string) {
	t.Helper()
	return landStepObserved(t, s, item, FactoryObservation{}, now, outcome, mutate)
}

// landStepObserved is landStep driven by the observation the test names, which
// is how the production effects see an item (factory_effects.go Observe): its
// newest recorded pull request, read back by number, whatever branch the item
// stands on now.
func landStepObserved(t *testing.T, s *FactoryStore, item FactoryItem, observed FactoryObservation, now time.Time, outcome func(FactoryEffect) FactoryOutcome, mutate func(*FactoryItem)) (FactoryItem, string) {
	t.Helper()
	next, e, err := AdvanceFactory(item, observed, now)
	if err != nil || e == nil {
		t.Fatalf("nothing was derived after the %s step: %v %v", item.Effects[len(item.Effects)-1].Kind, e, err)
	}
	saved, err := s.Update(item.ID, "land-"+e.ID, item.Version, json.RawMessage(`{"land":true}`), func(dst *FactoryItem) error {
		*dst = next
		dst.Version = item.Version
		last := &dst.Effects[len(dst.Effects)-1]
		last.Status = "completed"
		o := outcome(*last)
		last.Outcome = &o
		if mutate != nil {
			mutate(dst)
		}
		return nil
	}, now)
	if err != nil {
		t.Fatalf("land %s: %v", e.Kind, err)
	}
	return saved, e.Kind
}

// TestDeliveryChoiceFinishClosesTheRun covers the finish choice: the run ends
// where the merged pull request left it, the worker stays parked and nothing
// is cancelled, a step prepared but never sent is completed as finished, and
// the closure pass appends nothing on the ticks that follow.
func TestDeliveryChoiceFinishClosesTheRun(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, c, effects, item := deliveryRun(t, now)
	// A step the controller prepared before the person answered is completed
	// as finished, the way a closure completes one as closed.
	item = updateItem(t, s, item, "prepared-step", func(dst *FactoryItem) error {
		dst.Effects = append(dst.Effects, FactoryEffect{ID: dst.ID + "-prepared", Kind: "park", Status: "prepared", WorkerRole: "implementer", CreatedAt: now})
		return nil
	}, now)
	closed, err := c.Command(context.Background(), item.ID, deliveryCommand("delivery-finish", item, "finish", "the work landed"))
	if err != nil {
		t.Fatalf("finish: %v", err)
	}
	if closed.State != "closed" || closed.Decision != nil {
		t.Fatalf("finish left the run %s with decision %+v", closed.State, closed.Decision)
	}
	if closed.Delivery == nil || closed.Delivery.Choice != "finish" || closed.Delivery.Brief != "the work landed" || !closed.Delivery.At.Equal(now) || closed.Delivery.Branch != "" {
		t.Fatalf("finish recorded %+v", closed.Delivery)
	}
	if _, ok := historyOf(closed, "delivery_finished"); !ok {
		t.Fatalf("finish journalled no delivery_finished event: %+v", closed.History)
	}
	if _, ok := historyOf(closed, "pr_closed"); ok {
		t.Fatalf("finish journalled an external closure: %+v", closed.History)
	}
	for _, e := range closed.Effects {
		if e.ID != item.ID+"-prepared" {
			continue
		}
		if e.Status != "completed" || e.Outcome == nil || !e.Outcome.Confirmed || e.Outcome.Error != "finished before dispatch" {
			t.Fatalf("the prepared step was not finished before dispatch: %+v", e)
		}
	}
	if len(effects.cancels) != 0 {
		t.Fatalf("finish cancelled the worker: %v", effects.cancels)
	}
	// The closure pass has nothing left to ask or to record: several ticks
	// append no journal entry.
	for n := 0; n < 3; n++ {
		runTick(t, c)
		if got := currentItem(t, s, item.ID); got.Version != closed.Version {
			t.Fatalf("tick %d journalled after a settled finish: version %d, want %d; %+v", n, got.Version, closed.Version, got.History)
		}
	}
}

// TestDeliveryChoiceFinishParksThenCloses covers a finish while the
// implementer is un-parked, as a worker still finishing a turn would be: the
// item stops so the stop pass parks the worker, then settles closed because
// the delivery pull request merged.
func TestDeliveryChoiceFinishParksThenCloses(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, c, _, item := deliveryRun(t, now)
	item = updateItem(t, s, item, "unpark", func(dst *FactoryItem) error {
		dst.Workers[0].Parked = false
		return nil
	}, now)
	stopping, err := c.Command(context.Background(), item.ID, deliveryCommand("delivery-finish-unparked", item, "finish", ""))
	if err != nil {
		t.Fatalf("finish: %v", err)
	}
	if stopping.State != "stopping" {
		t.Fatalf("a finish with an un-parked worker left the run %s, want stopping", stopping.State)
	}
	runTick(t, c)
	c.active.Wait()
	parked := currentItem(t, s, item.ID)
	if len(parked.Workers) != 1 || !parked.Workers[0].Parked {
		t.Fatalf("the stop pass did not park the worker: %+v", parked.Workers)
	}
	runTick(t, c)
	settled := currentItem(t, s, item.ID)
	if settled.State != "closed" {
		t.Fatalf("the stop pass settled the run %s, want closed because the pull request merged", settled.State)
	}
}

// TestDeliveryChoiceNewPRStartsAFreshRound covers the new_pr choice: the work
// continues on a new branch off the target's head, in a new round, on a fresh
// worker; the retained implementer is never driven again; the fresh path seeds
// the new branch and opens a pull request of its own; the brief reaches the
// implementer's prompt for that round alone; and the closure pass, seeing the
// merged pull request again, asks nothing more.
func TestDeliveryChoiceNewPRStartsAFreshRound(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, c, effects, item := deliveryRun(t, now)
	brief := "Add retries to the client"
	continued, err := c.Command(context.Background(), item.ID, deliveryCommand("delivery-new-pr", item, "new_pr", brief))
	if err != nil {
		t.Fatalf("new_pr: %v", err)
	}
	if continued.Decision != nil || continued.Delivery == nil || continued.Delivery.Choice != "new_pr" || continued.Delivery.Brief != brief || !continued.Delivery.At.Equal(now) {
		t.Fatalf("new_pr recorded %+v with decision %+v", continued.Delivery, continued.Decision)
	}
	branch := "marshal/factory/" + item.ID + "-r2"
	if continued.Branch != branch || continued.Delivery.Branch != branch {
		t.Fatalf("new_pr moved the work to %q (recorded %q), want %q", continued.Branch, continued.Delivery.Branch, branch)
	}
	if continued.BaseSHA != deliveryTarget {
		t.Fatalf("new_pr left the item's base at %q, want the target head %q", continued.BaseSHA, deliveryTarget)
	}
	// The round the choice started: on the target head, not yet implemented.
	if len(continued.Rounds) != 2 {
		t.Fatalf("new_pr left %d rounds, want the merged one and the one it started", len(continued.Rounds))
	}
	started := continued.Rounds[1]
	if started.Number != 2 || started.BaseSHA != deliveryTarget || started.ImplementEffectID != "" || started.HeadSHA != "" || !started.StartedAt.Equal(now) || started.ApprovalRevision != 1 {
		t.Fatalf("the round the choice started = %+v", started)
	}
	// The fresh worker is the next step, and it resumes nobody: the retained
	// implementer is parked on the merged branch and is never driven again.
	last := continued.Effects[len(continued.Effects)-1]
	if last.Kind != "spawn" || last.Status != "prepared" || last.Worker != nil || last.WorkerRole != "implementer" || last.ExpectedBase != deliveryTarget || continued.State != "preparing" {
		t.Fatalf("the step after the choice = %+v, state %s", last, continued.State)
	}
	event, ok := historyOf(continued, "delivery_continued_new_pr")
	if !ok || event.EffectID != last.ID || !strings.Contains(event.Message, brief) || !strings.Contains(event.Message, branch) {
		t.Fatalf("the choice journalled %+v", event)
	}
	if _, e, err := AdvanceFactory(continued, FactoryObservation{}, now); err != nil || e != nil {
		t.Fatalf("the scheduler derived %v while the fresh worker was not yet made: %v", e, err)
	}
	// The scheduler sends the spawn, and nothing on the retained implementer.
	before := len(effects.kinds())
	runTick(t, c)
	c.active.Wait()
	kinds := effects.kinds()
	if len(kinds) != before+1 || kinds[before] != "spawn" {
		t.Fatalf("the scheduler sent %v after the choice, want exactly one spawn", kinds[before:])
	}
	landed := currentItem(t, s, item.ID)
	if len(landed.Workers) != 2 || landed.Workers[0].AgentID != item.ID+"-implementer" || !landed.Workers[0].Parked || landed.Workers[1].AgentID != "worker" || landed.Workers[1].Role != "implementer" {
		t.Fatalf("the fresh worker did not land beside the parked one: %+v", landed.Workers)
	}
	if w := factoryWorker(landed, "implementer"); w == nil || w.AgentID != "worker" {
		t.Fatalf("the implementer the factory would drive = %+v, want the fresh worker", w)
	}
	// The merged pull request observed again is a closure already recorded:
	// the pass asks nothing and appends nothing.
	merged := mergedObservation(now)
	if !factoryClosureRecorded(landed, *merged.PR) {
		t.Fatalf("a settled choice was not recorded as the closure")
	}
	quiet, _, err := AdvanceFactory(landed, merged, now)
	if err != nil || quiet.Decision != nil || len(quiet.History) != len(landed.History) {
		t.Fatalf("the closure pass asked again: decision %+v, history %+v, err %v", quiet.Decision, quiet.History, err)
	}
	// The fresh path: the new branch is seeded (the merged pull request is not
	// on it), the seed is published, a pull request of its own is opened, and
	// the implement runs in the round the choice started.
	seeded, kind := landStep(t, s, landed, now, func(e FactoryEffect) FactoryOutcome {
		return FactoryOutcome{EffectID: e.ID, Confirmed: true, HeadSHA: "seed-head", TreeSHA: "seed-tree"}
	}, nil)
	if kind != "seed" {
		t.Fatalf("after the fresh worker the scheduler derived %s, want the seed of the new branch", kind)
	}
	published, kind := landStep(t, s, seeded, now, func(e FactoryEffect) FactoryOutcome {
		return FactoryOutcome{EffectID: e.ID, Confirmed: true, HeadSHA: "seed-head", TreeSHA: "seed-tree"}
	}, func(dst *FactoryItem) {
		dst.Rounds[len(dst.Rounds)-1].HeadSHA = "seed-head"
		dst.Rounds[len(dst.Rounds)-1].TreeSHA = "seed-tree"
	})
	if kind != "publish" {
		t.Fatalf("after the seed the scheduler derived %s, want the publish", kind)
	}
	newPR := reviewedPR(13)
	newPR.HeadRef, newPR.BaseSHA, newPR.Draft = branch, deliveryTarget, true
	opened, kind := landStep(t, s, published, now, func(e FactoryEffect) FactoryOutcome {
		return FactoryOutcome{EffectID: e.ID, Confirmed: true, PR: &newPR}
	}, func(dst *FactoryItem) {
		dst.PRs = append(dst.PRs, newPR)
	})
	if kind != "create_pr" {
		t.Fatalf("after the publish the scheduler derived %s, want a pull request of the new branch's own", kind)
	}
	if len(opened.PRs) != 2 || opened.PRs[0].Number != 12 || opened.PRs[0].State != "merged" || opened.PRs[1].Number != 13 {
		t.Fatalf("the pull requests after create_pr = %+v, want the merged one kept and the new one appended", opened.PRs)
	}
	if factoryPRMatches(opened, reviewedPR(12)) || !factoryPRMatches(opened, newPR) {
		t.Fatalf("ownership did not follow the branch: the merged pull request matches=%v, the new one matches=%v", factoryPRMatches(opened, reviewedPR(12)), factoryPRMatches(opened, newPR))
	}
	associated := factoryCopy(opened)
	factoryAssociateDelivery(&associated, merged, now)
	if !reflect.DeepEqual(associated, opened) {
		t.Fatalf("the merged pull request observed again was re-associated: %+v", associated.PRs)
	}
	next, implement, err := AdvanceFactory(opened, FactoryObservation{}, now)
	if err != nil || implement == nil || implement.Kind != "implement" {
		t.Fatalf("after the new pull request the scheduler derived %v, want the implement: %v", implement, err)
	}
	if implement.Round != 2 || implement.Worker == nil || implement.Worker.AgentID != "worker" || implement.ExpectedBase != deliveryTarget {
		t.Fatalf("the implement of the round the choice started = %+v", implement)
	}
	if len(next.Rounds) != 2 || next.Rounds[1].ImplementEffectID != implement.ID {
		t.Fatalf("the implement %s did not take the round the choice started: %+v", implement.ID, next.Rounds)
	}
	if !factoryBranchOwned(next) {
		t.Fatalf("the branch the choice moved the work to is not one the factory owns")
	}
	// The brief reaches the implementer's prompt for that round alone.
	prompt, err := BuildFactoryPrompt(next, *implement)
	if err != nil || !strings.Contains(prompt, brief) {
		t.Fatalf("the implementer's prompt for the round the choice started does not carry the brief: %v", err)
	}
	later := factoryCopy(next)
	later.Rounds = append(later.Rounds, FactoryRound{Number: 3, ApprovalRevision: 1, BaseSHA: "seed-head", StartedAt: now})
	laterEffect := *implement
	laterEffect.ID, laterEffect.Round = "later-implement", 3
	later.Effects = append(later.Effects, laterEffect)
	if laterPrompt, err := BuildFactoryPrompt(later, laterEffect); err != nil || strings.Contains(laterPrompt, brief) {
		t.Fatalf("a later round was shown the brief again: %v", err)
	}
	plain := factoryCopy(next)
	plain.Delivery = nil
	if plainPrompt, err := BuildFactoryPrompt(plain, *implement); err != nil || strings.Contains(plainPrompt, brief) {
		t.Fatalf("an item that made no choice had its prompt changed: %v", err)
	}
}

// TestDeliveryChoiceNewPRProgressesUnderTheMergedObservation covers the fresh
// path under the observation the production effects make (factory_effects.go
// Observe): the item's newest recorded pull request, read back by number,
// which for a new_pr item is the merged pull request on the branch the work
// left. The journal already holds that closure and the choice answered it, so
// the derivation must not stop on it: the seed is derived once the spawn lands,
// the seed is published, a pull request is opened for the new branch, the
// awaited round takes its implement, and the item leaves preparing.
func TestDeliveryChoiceNewPRProgressesUnderTheMergedObservation(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, c, _, item := deliveryRun(t, now)
	continued, err := c.Command(context.Background(), item.ID, deliveryCommand("delivery-new-pr-observed", item, "new_pr", "Add retries to the client"))
	if err != nil {
		t.Fatalf("new_pr: %v", err)
	}
	branch := continued.Branch
	runTick(t, c)
	c.active.Wait()
	landed := currentItem(t, s, item.ID)
	// The journal still records the old pull request, merged, on the branch
	// the work left: what the production effects read back by number.
	if landed.State != "preparing" || len(landed.PRs) != 1 || landed.PRs[0].State != "merged" || landed.PRs[0].HeadRef == landed.Branch {
		t.Fatalf("the landed spawn left the item %s with pull requests %+v, want the merged one on the old branch", landed.State, landed.PRs)
	}
	observed := mergedObservation(now)
	if observed.PR.Number != landed.PRs[0].Number || observed.PR.State != "merged" {
		t.Fatalf("the observation reports %+v, want the journal's pull request #%d merged", observed.PR, landed.PRs[0].Number)
	}
	next, seed, err := AdvanceFactory(landed, observed, now)
	if err != nil || seed == nil || seed.Kind != "seed" {
		t.Fatalf("under the merged observation the scheduler derived %v (state %s, decision %+v, err %v), want the seed of the new branch", seed, next.State, next.Decision, err)
	}
	seeded, kind := landStepObserved(t, s, landed, observed, now, func(e FactoryEffect) FactoryOutcome {
		return FactoryOutcome{EffectID: e.ID, Confirmed: true, HeadSHA: "seed-head", TreeSHA: "seed-tree"}
	}, nil)
	if kind != "seed" {
		t.Fatalf("after the fresh worker the scheduler derived %s, want the seed", kind)
	}
	published, kind := landStepObserved(t, s, seeded, observed, now, func(e FactoryEffect) FactoryOutcome {
		return FactoryOutcome{EffectID: e.ID, Confirmed: true, HeadSHA: "seed-head", TreeSHA: "seed-tree"}
	}, func(dst *FactoryItem) {
		dst.Rounds[len(dst.Rounds)-1].HeadSHA = "seed-head"
		dst.Rounds[len(dst.Rounds)-1].TreeSHA = "seed-tree"
	})
	if kind != "publish" {
		t.Fatalf("after the seed the scheduler derived %s, want the publish", kind)
	}
	newPR := reviewedPR(13)
	newPR.HeadRef, newPR.BaseSHA, newPR.Draft = branch, deliveryTarget, true
	opened, kind := landStepObserved(t, s, published, observed, now, func(e FactoryEffect) FactoryOutcome {
		return FactoryOutcome{EffectID: e.ID, Confirmed: true, PR: &newPR}
	}, func(dst *FactoryItem) {
		dst.PRs = append(dst.PRs, newPR)
	})
	if kind != "create_pr" {
		t.Fatalf("after the publish the scheduler derived %s, want a pull request of the new branch's own", kind)
	}
	// From here the production effects read the new pull request back.
	fresh := mergedObservation(now)
	open := newPR
	fresh.PR = &open
	last, implement, err := AdvanceFactory(opened, fresh, now)
	if err != nil || implement == nil || implement.Kind != "implement" {
		t.Fatalf("after the new pull request the scheduler derived %v (state %s, decision %+v, err %v), want the implement", implement, last.State, last.Decision, err)
	}
	if implement.Round != 2 || implement.Worker == nil || implement.Worker.AgentID != "worker" || last.Rounds[1].ImplementEffectID != implement.ID {
		t.Fatalf("the implement = %+v, rounds %+v: want the awaited round taken by the fresh worker", implement, last.Rounds)
	}
	if last.State == "preparing" {
		t.Fatalf("the item stayed in preparing with the implement %s prepared", implement.ID)
	}
}

// TestDeliveryChoiceSecondMergeAsksAgain covers the continued run's own pull
// request merging: a completion merged it and the person chose to carry the
// run on again, so the run is asked afresh what it does next, exactly as the
// first merge asked it, and is never derived against a pull request that has
// merged. The question survives an effect in flight when the merge is first
// seen, as the first merge's does, and the second choice is applied as the
// first was.
func TestDeliveryChoiceSecondMergeAsksAgain(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, c, _, item := deliveryRun(t, now)
	continued, err := c.Command(context.Background(), item.ID, deliveryCommand("delivery-new-pr-twice", item, "new_pr", "Add retries to the client"))
	if err != nil {
		t.Fatalf("new_pr: %v", err)
	}
	branch := continued.Branch
	runTick(t, c)
	c.active.Wait()
	landed := currentItem(t, s, item.ID)
	observed := mergedObservation(now)
	seeded, kind := landStepObserved(t, s, landed, observed, now, func(e FactoryEffect) FactoryOutcome {
		return FactoryOutcome{EffectID: e.ID, Confirmed: true, HeadSHA: "seed-head", TreeSHA: "seed-tree"}
	}, nil)
	if kind != "seed" {
		t.Fatalf("after the fresh worker the scheduler derived %s, want the seed", kind)
	}
	published, kind := landStepObserved(t, s, seeded, observed, now, func(e FactoryEffect) FactoryOutcome {
		return FactoryOutcome{EffectID: e.ID, Confirmed: true, HeadSHA: "seed-head", TreeSHA: "seed-tree"}
	}, func(dst *FactoryItem) {
		dst.Rounds[len(dst.Rounds)-1].HeadSHA = "seed-head"
		dst.Rounds[len(dst.Rounds)-1].TreeSHA = "seed-tree"
	})
	if kind != "publish" {
		t.Fatalf("after the seed the scheduler derived %s, want the publish", kind)
	}
	newPR := reviewedPR(13)
	newPR.HeadRef, newPR.BaseSHA, newPR.Draft = branch, deliveryTarget, true
	opened, kind := landStepObserved(t, s, published, observed, now, func(e FactoryEffect) FactoryOutcome {
		return FactoryOutcome{EffectID: e.ID, Confirmed: true, PR: &newPR}
	}, func(dst *FactoryItem) {
		dst.PRs = append(dst.PRs, newPR)
	})
	if kind != "create_pr" {
		t.Fatalf("after the publish the scheduler derived %s, want a pull request of the new branch's own", kind)
	}
	// The new pull request is reviewed, and a completion that merges only — the
	// person kept the run and did not complete the item — leaves the run going
	// and asks what it does next.
	opened = seedBatch(t, s, opened, FactoryMergeBatch{
		ID: "batch-again", RequestID: "merge-again", State: "complete", RunChoice: "continue",
		Steps: []FactoryMergeStep{seedStep(13, "confirmed", "merged")},
	})
	merged := newPR
	merged.State = "merged"
	observedAgain := mergedObservation(now)
	observedAgain.PR = &merged
	// An effect still in flight when the merge is first seen: the merge is
	// journalled and the question waits for the effect to settle, exactly as the
	// first merge's does, and is asked once it has.
	inFlight := factoryCopy(opened)
	inFlight.Effects = append(inFlight.Effects, FactoryEffect{ID: opened.ID + "-in-flight", Kind: "park", Status: "dispatched", WorkerRole: "implementer", CreatedAt: now})
	waiting, e, err := AdvanceFactory(inFlight, observedAgain, now)
	if err != nil || e != nil || waiting.Decision != nil || waiting.PRs[len(waiting.PRs)-1].State != "merged" {
		t.Fatalf("with an effect in flight the scheduler derived %v and left decision %+v, pull requests %+v (err %v), want the merge journalled and nothing asked yet", e, waiting.Decision, waiting.PRs, err)
	}
	settled := factoryCopy(waiting)
	settled.Effects[len(settled.Effects)-1].Status = "completed"
	asked, e, err := AdvanceFactory(settled, observedAgain, now)
	if err != nil || e != nil || asked.Decision == nil || asked.Decision.Kind != "delivery_decision" {
		t.Fatalf("once the effect settled the scheduler derived %v and left decision %+v (state %s, err %v), want the delivery question asked again", e, asked.Decision, asked.State, err)
	}
	// Through the controller: the closure pass journals the merge and stops the
	// run on the question.
	forge := &batchForge{prs: map[int]FactoryPR{12: reviewedPR(12), 13: newPR}}
	c2, _ := deliveryController(s, forge, observedAgain, now)
	runTick(t, c2)
	c2.active.Wait()
	stopped := currentItem(t, s, item.ID)
	if stopped.State != "needs_input" || stopped.Decision == nil || stopped.Decision.Kind != "delivery_decision" || stopped.PRs[len(stopped.PRs)-1].State != "merged" {
		t.Fatalf("the second merge left the run %s with decision %+v and pull requests %+v, want it stopped on a fresh delivery decision", stopped.State, stopped.Decision, stopped.PRs)
	}
	if event, ok := historyOf(stopped, "delivery_merge_continued"); !ok || !strings.Contains(event.Message, "#13") {
		t.Fatalf("the second merge journalled %+v, want the continued merge of pull request #13", event)
	}
	// The second choice is applied as the first was.
	again, err := c2.Command(context.Background(), item.ID, deliveryCommand("delivery-new-pr-again", stopped, "new_pr", "Once more, with retries"))
	if err != nil {
		t.Fatalf("the second new_pr: %v", err)
	}
	r3 := "marshal/factory/" + item.ID + "-r3"
	if again.Decision != nil || again.Delivery == nil || again.Delivery.Choice != "new_pr" || again.Delivery.Brief != "Once more, with retries" || again.Delivery.Branch != r3 || again.Branch != r3 || again.BaseSHA != deliveryTarget {
		t.Fatalf("the second new_pr left the run on %q (base %q) with record %+v and decision %+v, want the work on %q off %q", again.Branch, again.BaseSHA, again.Delivery, again.Decision, r3, deliveryTarget)
	}
	if len(again.Rounds) != 3 || again.Rounds[2].Number != 3 || again.Rounds[2].ImplementEffectID != "" || again.Rounds[2].BaseSHA != deliveryTarget {
		t.Fatalf("the second new_pr left rounds %+v, want the merged round, the first new round and a third awaiting its implement", again.Rounds)
	}
	last := again.Effects[len(again.Effects)-1]
	if last.Kind != "spawn" || last.Status != "prepared" || last.Worker != nil || last.WorkerRole != "implementer" || last.ExpectedBase != deliveryTarget || again.State != "preparing" {
		t.Fatalf("the step after the second choice = %+v, state %s", last, again.State)
	}
}

// TestDeliveryChoiceNewPRRefusesAnUnreadableTarget proves the new round's base
// is read from the forge before the journal's mutation, and that a target head
// the forge cannot report refuses the choice before anything is written.
func TestDeliveryChoiceNewPRRefusesAnUnreadableTarget(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, _, _, item := deliveryRun(t, now)
	forge := &batchForge{prs: map[int]FactoryPR{12: reviewedPR(12)}}
	// A forge that reports no head for the target.
	blank := ""
	c, effects := runController(s, forge, mergedObservation(now), func() time.Time { return now })
	effects.target = &blank
	if _, err := c.Command(context.Background(), item.ID, deliveryCommand("delivery-new-pr-blank", item, "new_pr", "")); !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "target") {
		t.Fatalf("a target with no head: %v, want a conflict naming the target", err)
	}
	// An effects double with no way to read the target at all.
	bare := NewFactoryController(s, &loopEffects{store: s, observation: mergedObservation(now)}, func() time.Time { return now })
	bare.admitAfterRecovery()
	if _, err := bare.Command(context.Background(), item.ID, deliveryCommand("delivery-new-pr-absent", item, "new_pr", "")); !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "target") {
		t.Fatalf("a target that cannot be read: %v, want a conflict naming the target", err)
	}
	if got := currentItem(t, s, item.ID); got.Version != item.Version || got.Decision == nil || got.Branch != item.Branch {
		t.Fatalf("a refused new_pr changed the item: version %d, decision %+v, branch %q", got.Version, got.Decision, got.Branch)
	}
}

// TestDeliveryChoiceHandOverCreatesTheDraft covers the hand_over choice: this
// run ends exactly as a finish ends it, and a new draft starts from its work
// with the brief as its plan, the last approved spec and configuration, and
// the repository the work lives in.
func TestDeliveryChoiceHandOverCreatesTheDraft(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, c, _, item := deliveryRun(t, now)
	brief := "Add retries to the client\n\nRetry idempotent reads with backoff."
	closed, err := c.Command(context.Background(), item.ID, deliveryCommand("delivery-hand-over", item, "hand_over", brief))
	if err != nil {
		t.Fatalf("hand_over: %v", err)
	}
	if closed.State != "closed" || closed.Decision != nil || closed.Delivery == nil || closed.Delivery.Choice != "hand_over" || closed.Delivery.Brief != brief || closed.Delivery.Branch != "" {
		t.Fatalf("hand_over left the run %s with decision %+v and record %+v", closed.State, closed.Decision, closed.Delivery)
	}
	event, ok := historyOf(closed, "delivery_handed_over")
	if !ok {
		t.Fatalf("hand_over journalled no delivery_handed_over event: %+v", closed.History)
	}
	items := s.List()
	var draft *FactoryItem
	for n := range items {
		if items[n].ID != closed.ID {
			draft = &items[n]
		}
	}
	if draft == nil || len(items) != 2 {
		t.Fatalf("hand_over left %d items, want the closed run and one draft", len(items))
	}
	if !strings.Contains(event.Message, draft.ID) {
		t.Fatalf("the event %q does not name the draft %s", event.Message, draft.ID)
	}
	approval := item.Approvals[len(item.Approvals)-1]
	if draft.State != "draft" || draft.Title != "Add retries to the client" || draft.Draft.Plan != brief || draft.Draft.Spec != approval.Spec {
		t.Fatalf("the draft = %s %q plan %q spec %q", draft.State, draft.Title, draft.Draft.Plan, draft.Draft.Spec)
	}
	want := FactoryCreate{RequestID: "want", Title: "want", Plan: "want", Config: approval.Config}
	if err := factoryNormalize(&want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(draft.Draft.Config, want.Config) {
		t.Fatalf("the draft's config = %+v, want the last approval's %+v", draft.Draft.Config, want.Config)
	}
	if draft.ProjectRoot != item.ProjectRoot || draft.RepoID != item.RepoID || draft.HostID != item.HostID {
		t.Fatalf("the draft's project %q repo %q host %q, want %q %q %q", draft.ProjectRoot, draft.RepoID, draft.HostID, item.ProjectRoot, item.RepoID, item.HostID)
	}
	if draft.Branch != "marshal/factory/"+draft.ID || draft.Version != 1 || draft.Delivery != nil || len(draft.Approvals) != 0 || len(draft.Effects) != 0 || draft.BaseSHA != "" {
		t.Fatalf("the draft is not shaped as a create shapes one: %+v", draft)
	}
}

// TestDeliveryChoiceHandOverWithoutABrief covers a hand_over whose brief is
// empty: the draft is titled after the run it follows and carries a plan that
// says the person will fill it in before approving.
func TestDeliveryChoiceHandOverWithoutABrief(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, c, _, item := deliveryRun(t, now)
	if _, err := c.Command(context.Background(), item.ID, deliveryCommand("delivery-hand-over-briefless", item, "hand_over", "")); err != nil {
		t.Fatalf("hand_over: %v", err)
	}
	items := s.List()
	var draft *FactoryItem
	for n := range items {
		if items[n].State == "draft" {
			draft = &items[n]
		}
	}
	if draft == nil {
		t.Fatalf("no draft was created: %+v", items)
	}
	if draft.Title != "Follow-up to "+item.Title {
		t.Fatalf("the draft's title = %q, want %q", draft.Title, "Follow-up to "+item.Title)
	}
	plan := strings.ToLower(draft.Draft.Plan)
	if !strings.Contains(plan, "fill") || !strings.Contains(plan, "approv") {
		t.Fatalf("the draft's plan = %q, want one that says the person fills it in before approving", draft.Draft.Plan)
	}
}

// TestDeliveryChoiceHandOverFailureBetweenAppends proves the close and the
// draft are two journal appends, and what a failure between them leaves: the
// run closed, no draft, and the event naming the draft's id — so a repeat of
// the same command lands the draft the event already named and never a second
// one.
func TestDeliveryChoiceHandOverFailureBetweenAppends(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, c, _, item := deliveryRun(t, now)
	cmd := deliveryCommand("delivery-hand-over-retry", item, "hand_over", "Add retries")
	c.beforeHandOverCreate = func() error { return errors.New("disk full") }
	if _, err := c.Command(context.Background(), item.ID, cmd); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("a failed draft create answered %v, want the failure", err)
	}
	closed := currentItem(t, s, item.ID)
	if closed.State != "closed" || closed.Decision != nil {
		t.Fatalf("the closed run = %s %+v", closed.State, closed.Decision)
	}
	if items := s.List(); len(items) != 1 {
		t.Fatalf("a failed create left %d items, want the closed run alone", len(items))
	}
	event, ok := historyOf(closed, "delivery_handed_over")
	if !ok {
		t.Fatalf("the close journalled no hand-over event: %+v", closed.History)
	}
	// The repeat replays the close and lands the draft the event named.
	c.beforeHandOverCreate = nil
	if _, err := c.Command(context.Background(), item.ID, cmd); err != nil {
		t.Fatalf("the repeat: %v", err)
	}
	items := s.List()
	if len(items) != 2 {
		t.Fatalf("the repeat left %d items, want the closed run and the draft", len(items))
	}
	var draft *FactoryItem
	for n := range items {
		if items[n].State == "draft" {
			draft = &items[n]
		}
	}
	if draft == nil || !strings.Contains(event.Message, draft.ID) {
		t.Fatalf("the repeat landed draft %+v, want the one the event %q named", draft, event.Message)
	}
	if _, err := c.Command(context.Background(), item.ID, cmd); err != nil || len(s.List()) != 2 {
		t.Fatalf("a second repeat answered %v with %d items, want the same two", err, len(s.List()))
	}
}

// TestDeliveryChoiceRefusals proves every refusal the apply makes, each for its
// own fact. A well-formed command is admitted first, so a refusal below is not
// the unknown kind refusing them all.
func TestDeliveryChoiceRefusals(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	_, _, _, item := deliveryRun(t, now)
	operate := &factoryPrincipal{ClientID: "act-test", ProjectID: item.ProjectRoot, Action: factoryCapabilityOperate, RequestID: "delivery-refusal"}
	probe := factoryCopy(item)
	if err := factoryApplyCommandFrom(&probe, deliveryCommand("delivery-refusal", item, "finish", ""), operate, true, nil, nil, nil, now); err != nil {
		t.Fatalf("a well-formed finish was refused: %v", err)
	}
	for _, tc := range []struct {
		name      string
		item      func(*FactoryItem)
		cmd       func(FactoryCommand) FactoryCommand
		principal func(*factoryPrincipal) *factoryPrincipal
		want      string
	}{
		{"a question is not a delivery decision", func(i *FactoryItem) { i.Decision.Kind = "question" }, func(c FactoryCommand) FactoryCommand { return c }, nil, "delivery decision"},
		{"a stale decision id", nil, func(c FactoryCommand) FactoryCommand { c.DecisionID = "decision-other"; return c }, nil, "no longer"},
		{"no decision at all", func(i *FactoryItem) { i.Decision = nil }, func(c FactoryCommand) FactoryCommand { return c }, nil, "no longer"},
		{"no choice named", nil, func(c FactoryCommand) FactoryCommand { c.Delivery = nil; return c }, nil, "names no choice"},
		{"an unknown choice", nil, func(c FactoryCommand) FactoryCommand { c.Delivery.Choice = "ship_it"; return c }, nil, "ship_it"},
		{"a principal without operate", nil, func(c FactoryCommand) FactoryCommand { return c }, func(p *factoryPrincipal) *factoryPrincipal { p.Action = "approve"; return p }, "not an action"},
	} {
		probe := factoryCopy(item)
		if tc.item != nil {
			tc.item(&probe)
		}
		p := operate
		if tc.principal != nil {
			p = tc.principal(&factoryPrincipal{Action: factoryCapabilityOperate})
		}
		err := factoryApplyCommandFrom(&probe, tc.cmd(deliveryCommand("delivery-refusal", item, "finish", "")), p, true, nil, nil, nil, now)
		if !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: %v, want a conflict naming %q", tc.name, err, tc.want)
		}
	}
}

// TestDeliveryBranchIsOwnedByTheFactory proves the branch a new_pr choice moves
// the work to keeps the shape every ownership check reads, and that only the
// branch the journal recorded as the delivery's is the item's own.
func TestDeliveryBranchIsOwnedByTheFactory(t *testing.T) {
	seeded := FactoryItem{ID: "item-1", Branch: "marshal/factory/item-1"}
	if !factoryBranchOwned(seeded) {
		t.Fatalf("the branch an item was seeded on is not its own")
	}
	moved := seeded
	moved.Branch = "marshal/factory/item-1-r2"
	if factoryBranchOwned(moved) {
		t.Fatalf("a branch nothing recorded is the item's own")
	}
	moved.Delivery = &FactoryDeliveryRecord{Choice: "new_pr", Branch: "marshal/factory/item-1-r2"}
	if !factoryBranchOwned(moved) {
		t.Fatalf("the branch the delivery record names is not the item's own")
	}
	moved.Delivery.Branch = "marshal/factory/someone-else"
	if factoryBranchOwned(moved) {
		t.Fatalf("a delivery record naming another branch made this one the item's")
	}
}

// TestDeliveryChoiceEndsTheRunWithoutFurtherWork proves what each ending choice
// leaves behind, which is the same for finish and hand_over: the item closed
// with every worker parked and none cancelled, the merged pull request still
// the only one the item holds, no step prepared or dispatched after the
// choice, and nothing journalled or sent on the ticks that follow. The forge
// double panics on a pull request creation, so a new pull request would fail
// the test rather than slip past it.
func TestDeliveryChoiceEndsTheRunWithoutFurtherWork(t *testing.T) {
	for _, choice := range []string{"finish", "hand_over"} {
		t.Run(choice, func(t *testing.T) {
			now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
			s, c, effects, item := deliveryRun(t, now)
			sent := len(effects.kinds())
			closed, err := c.Command(context.Background(), item.ID, deliveryCommand("delivery-end-"+choice, item, choice, ""))
			if err != nil {
				t.Fatalf("%s: %v", choice, err)
			}
			if closed.State != "closed" || closed.Decision != nil || closed.Delivery == nil || closed.Delivery.Choice != choice {
				t.Fatalf("%s left the run %s with decision %+v and record %+v", choice, closed.State, closed.Decision, closed.Delivery)
			}
			for _, w := range closed.Workers {
				if !w.Parked {
					t.Fatalf("%s left a worker running: %+v", choice, closed.Workers)
				}
			}
			if len(closed.PRs) != 1 || closed.PRs[0].Number != 12 || closed.PRs[0].State != "merged" {
				t.Fatalf("%s left the item's pull requests %+v, want the merged one alone", choice, closed.PRs)
			}
			// The choice prepares no step: the effects the run held when it
			// stopped are all it holds after the choice.
			if len(closed.Effects) != len(item.Effects) {
				t.Fatalf("%s left %d effects, want the %d the run stopped with: %+v", choice, len(closed.Effects), len(item.Effects), closed.Effects)
			}
			for n := range item.Effects {
				if closed.Effects[n].ID != item.Effects[n].ID || closed.Effects[n].Status == "prepared" || closed.Effects[n].Status == "dispatched" {
					t.Fatalf("%s left effect %+v after the choice", choice, closed.Effects[n])
				}
			}
			for n := 0; n < 3; n++ {
				runTick(t, c)
				c.active.Wait()
				if got := currentItem(t, s, item.ID); got.Version != closed.Version {
					t.Fatalf("%s: tick %d journalled after the run ended: version %d, want %d; %+v", choice, n, got.Version, closed.Version, got.History)
				}
			}
			if len(effects.kinds()) != sent || len(effects.cancels) != 0 {
				t.Fatalf("%s: the ticks sent %v and cancelled %v, want nothing", choice, effects.kinds()[sent:], effects.cancels)
			}
		})
	}
}

// TestDeliveryChoiceHandOverReplaysFromTheJournal proves the close and the
// draft are two records the journal replays on its own, with nothing in
// memory to carry across: a store reopened from the same directory holds the
// closed run with its record and the draft under the id the close's event
// named, answers the draft for the create's own request, and a controller
// over the reopened store replays the command without landing a second draft.
func TestDeliveryChoiceHandOverReplaysFromTheJournal(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, c, _, item := deliveryRun(t, now)
	brief := "Add retries to the client"
	cmd := deliveryCommand("delivery-hand-over-reopen", item, "hand_over", brief)
	closed, err := c.Command(context.Background(), item.ID, cmd)
	if err != nil {
		t.Fatalf("hand_over: %v", err)
	}
	event, ok := historyOf(closed, "delivery_handed_over")
	if !ok {
		t.Fatalf("the close journalled no hand-over event: %+v", closed.History)
	}
	dir := s.dir
	if err := s.Close(); err != nil {
		t.Fatalf("closing the journal: %v", err)
	}
	reopened, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatalf("reopening the journal: %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	reopened.now = func() time.Time { return now }
	items := reopened.List()
	if len(items) != 2 {
		t.Fatalf("the reopened journal holds %d items, want the closed run and the draft", len(items))
	}
	var run, draft *FactoryItem
	for n := range items {
		if items[n].ID == closed.ID {
			run = &items[n]
		} else {
			draft = &items[n]
		}
	}
	if run == nil || draft == nil {
		t.Fatalf("the reopened journal holds %+v, want the closed run and the draft", items)
	}
	if run.State != "closed" || run.Delivery == nil || run.Delivery.Choice != "hand_over" || run.Delivery.Brief != brief {
		t.Fatalf("the replayed run = %s with record %+v", run.State, run.Delivery)
	}
	if draft.ID != factoryHandOverID(cmd.RequestID) || !strings.Contains(event.Message, draft.ID) {
		t.Fatalf("the replayed draft %s is not the one the event %q named (%s)", draft.ID, event.Message, factoryHandOverID(cmd.RequestID))
	}
	if draft.State != "draft" || draft.Draft.Plan != brief || draft.Title != brief {
		t.Fatalf("the replayed draft = %s %q plan %q", draft.State, draft.Title, draft.Draft.Plan)
	}
	if got, ok := reopened.ItemForRequest(factoryHandOverRequestID(cmd.RequestID)); !ok || got.ID != draft.ID {
		t.Fatalf("the create's request answers %+v (%v), want the draft %s", got, ok, draft.ID)
	}
	// A controller over the reopened store replays the command: the close
	// replays as the item it closed, and the create as the draft it made.
	forge := &batchForge{prs: map[int]FactoryPR{12: reviewedPR(12)}}
	again, _ := runController(reopened, forge, mergedObservation(now), func() time.Time { return now })
	if got, err := again.Command(context.Background(), closed.ID, cmd); err != nil || got.ID != closed.ID || got.State != "closed" {
		t.Fatalf("the replayed command answered %+v, %v; want the closed run", got, err)
	}
	if items := reopened.List(); len(items) != 2 {
		t.Fatalf("the replayed command left %d items, want the same two", len(items))
	}
}

// questionParked journals an item parked on a decision other than the delivery
// question: its in-flight step settled, a worker of role parked at the item (when
// a role is named), and the decision raised the way the controller raises it.
func questionParked(t *testing.T, s *FactoryStore, item FactoryItem, kind, question, reason, role string, now time.Time) FactoryItem {
	t.Helper()
	saved, err := s.Update(item.ID, "parked-"+kind, item.Version, json.RawMessage(`{"parked":true}`), func(dst *FactoryItem) error {
		for n := range dst.Effects {
			if dst.Effects[n].Status != "completed" {
				dst.Effects[n].Status = "completed"
			}
		}
		if role != "" {
			dst.Workers = []FactoryWorker{{AgentID: dst.ID + "-" + role, SessionID: "session", Role: role, Parked: true}}
		}
		if kind == "question" {
			factoryQuestionDecision(dst, question, reason, now)
		} else {
			factoryDecision(dst, kind, reason, now)
		}
		return nil
	}, now)
	if err != nil {
		t.Fatalf("park on %s: %v", kind, err)
	}
	return saved
}

// mergedRunObservation is the observation of an item whose delivery pull request
// merged while the run is still going: the forge's answer the closure pass reads.
func mergedRunObservation(number int, now time.Time) FactoryObservation {
	merged := reviewedPR(number)
	merged.State = "merged"
	return FactoryObservation{
		RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, ObservedAt: now, PR: &merged,
	}
}

// TestMergeSupersedesReviewQuestion covers the item the Studio redesign round
// was left in: parked on its reviewer's question with nothing running, and then
// its pull request merged on the forge. The question about work on that pull
// request is replaced by the delivery question (design D1, D2), the history
// keeps the reviewer's words with the pull request's number, and nothing else
// is derived.
func TestMergeSupersedesReviewQuestion(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, item := runJournal(t, now, 12)
	question := "How should the visual lane be completed?"
	parked := questionParked(t, s, item, "question", question, "the reviewer asks before finishing the review", "reviewer", now)

	next, e, err := AdvanceFactory(parked, mergedRunObservation(12, now), now)
	if err != nil || e != nil {
		t.Fatalf("a merge over the reviewer's question derived %+v (err %v), want the delivery question alone", e, err)
	}
	if next.State != "needs_input" || next.Decision == nil || next.Decision.Kind != "delivery_decision" {
		t.Fatalf("the merged item = %s %+v, want the delivery question", next.State, next.Decision)
	}
	if len(next.PRs) != 1 || next.PRs[0].State != "merged" {
		t.Fatalf("the merge was not journalled: %+v", next.PRs)
	}
	superseded, ok := historyOf(next, "question_superseded")
	if !ok || superseded.Message != "pull request #12 merged, so this no longer needs an answer: "+question {
		t.Fatalf("the superseded question = %+v, want the reviewer's words with the pull request's number", superseded)
	}
	if !strings.Contains(next.Decision.Reason, "#12") || next.Decision.Question != "" {
		t.Fatalf("the delivery question = %+v, want a reason naming pull request #12", next.Decision)
	}
}

// TestMergeSupersedesRecoveryDecision covers a merge over a recovery hold with
// no uncertain effect left: the hold is about work on the merged pull request,
// so it is superseded too (design D2), and the question a decision with no
// question text keeps is its reason.
func TestMergeSupersedesRecoveryDecision(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, item := runJournal(t, now, 12)
	reason := "the factory cannot confirm whether the implement finished"
	held := questionParked(t, s, item, "recovery", "", reason, "implementer", now)

	next, e, err := AdvanceFactory(held, mergedRunObservation(12, now), now)
	if err != nil || e != nil {
		t.Fatalf("a merge over a recovery hold derived %+v (err %v), want the delivery question alone", e, err)
	}
	if next.State != "needs_input" || next.Decision == nil || next.Decision.Kind != "delivery_decision" {
		t.Fatalf("the merged item = %s %+v, want the delivery question", next.State, next.Decision)
	}
	superseded, ok := historyOf(next, "question_superseded")
	if !ok || superseded.Message != "pull request #12 merged, so this no longer needs an answer: "+reason {
		t.Fatalf("the superseded recovery = %+v, want its reason with the pull request's number", superseded)
	}
}

// TestMergeDuringStepAsksAfterItSettles covers a merge first seen while a
// step is still in flight: the merge is journalled and the question stands,
// exactly as before (design D3), and the supersede waits for the step to
// settle on the pass after it.
func TestMergeDuringStepAsksAfterItSettles(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, item := runJournal(t, now, 12)
	question := "which branch should the fix land on?"
	running, err := s.Update(item.ID, "question-in-flight", item.Version, json.RawMessage(`{"question":true}`), func(dst *FactoryItem) error {
		dst.Workers = []FactoryWorker{{AgentID: dst.ID + "-implementer", SessionID: "session", Role: "implementer", Parked: true}}
		factoryQuestionDecision(dst, question, "the implementer asks mid-turn", now)
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}

	waiting, e, err := AdvanceFactory(running, mergedRunObservation(12, now), now)
	if err != nil || e != nil {
		t.Fatalf("a merge during a running step derived %+v (err %v), want the merge journalled and nothing asked yet", e, err)
	}
	if waiting.Decision == nil || waiting.Decision.Kind != "question" {
		t.Fatalf("the merge replaced the question while its step was in flight: %+v", waiting.Decision)
	}
	if waiting.PRs[len(waiting.PRs)-1].State != "merged" {
		t.Fatalf("the merge was not journalled: %+v", waiting.PRs)
	}
	if _, ok := historyOf(waiting, "question_superseded"); ok {
		t.Fatalf("the question was superseded before its step settled: %+v", waiting.History)
	}

	// The step settles; the next pass supersedes the question it was waiting on.
	settled := factoryCopy(waiting)
	for n := range settled.Effects {
		if settled.Effects[n].Status != "completed" {
			settled.Effects[n].Status = "completed"
		}
	}
	asked, e, err := AdvanceFactory(settled, mergedRunObservation(12, now), now)
	if err != nil || e != nil {
		t.Fatalf("after the step settled the scheduler derived %+v (err %v), want the delivery question alone", e, err)
	}
	if asked.Decision == nil || asked.Decision.Kind != "delivery_decision" {
		t.Fatalf("the merged item = %s %+v, want the delivery question", asked.State, asked.Decision)
	}
	superseded, ok := historyOf(asked, "question_superseded")
	if !ok || superseded.Message != "pull request #12 merged, so this no longer needs an answer: "+question {
		t.Fatalf("the superseded question = %+v, want the worker's words with the pull request's number", superseded)
	}
}

// TestAnsweredDeliveryChoiceIsNotAskedAgain covers the delivery choice the
// person made: the new_pr record names the branch the continued work stands
// on, and the merged pull request on the branch the work left is not asked
// about again. Only the delivery question counts as the merged closure dealt
// with, and the record counts in the same way.
func TestAnsweredDeliveryChoiceIsNotAskedAgain(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	_, c, _, item := deliveryRun(t, now)
	continued, err := c.Command(context.Background(), item.ID, deliveryCommand("delivery-new-pr-answered", item, "new_pr", "Add retries to the client"))
	if err != nil {
		t.Fatalf("new_pr: %v", err)
	}
	if continued.Decision != nil || continued.Delivery == nil || continued.Delivery.Choice != "new_pr" {
		t.Fatalf("the new_pr choice left decision %+v and record %+v", continued.Decision, continued.Delivery)
	}

	// The merged pull request the choice answered is read back: the item is not
	// asked about it again, and the run carries on the branch it moved to.
	next, e, err := AdvanceFactory(continued, mergedRunObservation(12, now), now)
	if err != nil {
		t.Fatal(err)
	}
	if next.Decision != nil {
		t.Fatalf("the answered delivery choice was asked again: %s %+v", next.State, next.Decision)
	}
	if _, ok := historyOf(next, "question_superseded"); ok {
		t.Fatalf("an answered delivery choice was superseded: %+v", next.History)
	}
	if next.Delivery == nil || next.Delivery.Choice != "new_pr" || next.Branch != continued.Branch {
		t.Fatalf("the item left its answered choice: branch %q, record %+v (e %+v)", next.Branch, next.Delivery, e)
	}
}

// TestDeliveryDecisionIsNotSuperseded covers the delivery question itself: a
// merge of the pull request it asked about is never a reason to supersede it,
// and a second derivation changes nothing.
func TestDeliveryDecisionIsNotSuperseded(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	_, _, _, item := deliveryRun(t, now)
	if item.Decision == nil || item.Decision.Kind != "delivery_decision" {
		t.Fatalf("the fixture did not stop on the delivery question: %s %+v", item.State, item.Decision)
	}

	next, e, err := AdvanceFactory(item, mergedRunObservation(12, now), now)
	if err != nil || e != nil {
		t.Fatalf("the delivery question under its own merge derived %+v (err %v), want nothing", e, err)
	}
	if next.Decision == nil || next.Decision.Kind != "delivery_decision" || next.Decision.ID != item.Decision.ID {
		t.Fatalf("the delivery question = %+v, want the one it already asked (%s)", next.Decision, item.Decision.ID)
	}
	if _, ok := historyOf(next, "question_superseded"); ok {
		t.Fatalf("the delivery question was superseded: %+v", next.History)
	}
	if len(next.History) != len(item.History) || len(next.PRs) != len(item.PRs) {
		t.Fatalf("a second pass moved the asked item: history %d→%d, pull requests %d→%d",
			len(item.History), len(next.History), len(item.PRs), len(next.PRs))
	}
}
