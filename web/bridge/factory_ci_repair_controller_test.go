package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func directCIRepairCheck(t *testing.T) FactoryCheck {
	t.Helper()
	return FactoryCheck{
		Key: conflictCheck, ID: "run-1", SHA: "head", Status: "completed",
		Conclusion: "failure", URL: "https://github.com/acme/proj/actions/runs/1",
		LogTail: factoryCIFixture(t, "plain_failure.log"),
	}
}

// directCIRepairItem is an implementer parked after publishing round one whose
// required check failed with a clear named Go test failure. The check's
// confirmation is not owed: the forge could not re-run it, which the round
// records as a skipped re-run, so the failure is confirmed as the item's own.
func directCIRepairItem(t *testing.T) (FactoryItem, time.Time) {
	t.Helper()
	i, published := parkedDeliveryItem(60)
	r := &i.Rounds[0]
	r.CI = &FactoryCI{HeadSHA: r.HeadSHA, Complete: true, Checks: []FactoryCheck{directCIRepairCheck(t)}}
	r.Reruns = []FactoryCheckRerun{{Key: conflictCheck, FailedID: "run-1", Skipped: true}}
	return i, published
}

func directCIRepairObservation(t *testing.T, i FactoryItem) FactoryObservation {
	t.Helper()
	obs := waitingObservation(i, "clean", "")
	obs.CI = &FactoryCI{HeadSHA: i.Rounds[len(i.Rounds)-1].HeadSHA, Complete: true, Checks: []FactoryCheck{directCIRepairCheck(t)}}
	return obs
}

// seedDirectCIRepairItem journals an item's state into a fresh store while
// keeping the store's own identity and version fields.
func seedDirectCIRepairItem(t *testing.T, s *FactoryStore, prepared FactoryItem, now time.Time) FactoryItem {
	t.Helper()
	created, err := s.Create(factoryReq(), now)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s.Update(created.ID, "seed", created.Version, json.RawMessage(`{"seed":true}`), func(dst *FactoryItem) error {
		id, version, createdAt := dst.ID, dst.Version, dst.CreatedAt
		*dst = factoryCopy(prepared)
		dst.ID, dst.Version, dst.CreatedAt = id, version, createdAt
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func directCIRepairHistoryCount(i FactoryItem, kind string) int {
	n := 0
	for _, ev := range i.History {
		if ev.Kind == kind {
			n++
		}
	}
	return n
}

func directCIRepairEffectHasPayload(i FactoryItem, kind string) bool {
	for _, e := range i.Effects {
		if e.Kind == kind && e.DirectCIRepair != nil {
			return true
		}
	}
	return false
}

// TestFactoryDirectCIRepairRoute pins D2: a clear failed Check lets the parked
// implementer repair before a reviewer is spawned, at most once per approval,
// with every uncertain or stale case falling back to the existing path.
func TestFactoryDirectCIRepairRoute(t *testing.T) {
	t.Run("eligible evidence derives implementer resume then round-two implement", func(t *testing.T) {
		i, published := directCIRepairItem(t)
		obs := directCIRepairObservation(t, i)
		now := published.Add(time.Minute)

		got, e, err := AdvanceFactory(i, obs, now)
		if err != nil || e == nil {
			t.Fatalf("derive resume: e=%+v err=%v", e, err)
		}
		if e.Kind != "resume" || e.WorkerRole != "implementer" {
			t.Fatalf("eligible failed CI derived %+v, want an implementer resume", e)
		}
		p := e.DirectCIRepair
		if p == nil || p.SourceRound != 1 || p.ApprovalRevision != 1 || p.SourceHead != "head" || len(p.Checks) != 1 {
			t.Fatalf("resume payload = %+v", p)
		}
		c := p.Checks[0]
		if c.Key != conflictCheck || c.RunID != "run-1" || c.URL != "https://github.com/acme/proj/actions/runs/1" {
			t.Fatalf("payload check = %+v", c)
		}
		if len(c.Pairs) != 1 || c.Pairs[0].Package != "github.com/acme/proj/pkg" || c.Pairs[0].Test != "TestSomething" {
			t.Fatalf("payload pairs = %+v", c.Pairs)
		}
		if len(got.Rounds) != 1 {
			t.Fatalf("the dedicated repair resume opened a round: %+v", got.Rounds)
		}
		last := got.Effects[len(got.Effects)-1]
		if last.ID != e.ID || last.DirectCIRepair == nil {
			t.Fatalf("journalled resume = %+v", last)
		}
		for _, eff := range got.Effects {
			if eff.Kind == "review" || (eff.Kind == "spawn" && eff.WorkerRole == "reviewer") {
				t.Fatalf("a reviewer was commissioned for a clear failed check: %+v", eff)
			}
		}

		n, err := CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true}, now)
		if err != nil {
			t.Fatal(err)
		}
		impl, e2, err := AdvanceFactory(n, obs, now.Add(time.Second))
		if err != nil || e2 == nil {
			t.Fatalf("derive implement: e=%+v err=%v", e2, err)
		}
		if e2.Kind != "implement" || e2.WorkerRole != "implementer" || e2.Round != 2 || e2.ApprovalRevision != 1 {
			t.Fatalf("continuation derived %+v, want a round-two implement", e2)
		}
		if e2.DirectCIRepair == nil || !factoryDirectCIRepairMatches(p, e2.DirectCIRepair) {
			t.Fatalf("implement payload = %+v, want the routed evidence", e2.DirectCIRepair)
		}
		if len(impl.Rounds) != 2 || impl.Rounds[1].Number != 2 || impl.Rounds[1].ApprovalRevision != 1 || impl.Rounds[1].ImplementEffectID != e2.ID || impl.Rounds[1].BaseSHA != "base" {
			t.Fatalf("round two = %+v", impl.Rounds)
		}
		if impl.State != "repairing" {
			t.Fatalf("state after direct repair preparation = %q", impl.State)
		}
		if n := directCIRepairHistoryCount(impl, "direct_ci_repair"); n != 1 {
			t.Fatalf("direct_ci_repair history entries = %d, want 1", n)
		}
		for _, ev := range impl.History {
			if ev.Kind != "direct_ci_repair" {
				continue
			}
			if ev.EffectID != e2.ID || !strings.Contains(ev.Message, "round 1") || !strings.Contains(ev.Message, "build") || !strings.Contains(ev.Message, "reviewer skipped") {
				t.Fatalf("direct repair history = %+v", ev)
			}
		}
	})

	t.Run("exhaustion before launch", func(t *testing.T) {
		i, published := directCIRepairItem(t)
		obs := directCIRepairObservation(t, i)
		now := published.Add(time.Minute)
		i.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 1, At: published}}
		got, e, err := AdvanceFactory(i, obs, now)
		if err != nil || e != nil {
			t.Fatalf("exhausted allowance derived %+v err=%v", e, err)
		}
		if got.Decision == nil || got.Decision.Kind != "exhausted" {
			t.Fatalf("decision = %+v, want exhausted", got.Decision)
		}
		if directCIRepairEffectHasPayload(got, "implement") || directCIRepairEffectHasPayload(got, "resume") {
			t.Fatalf("an exhausted item minted a direct repair: %+v", got.Effects)
		}
	})

	t.Run("changed approval", func(t *testing.T) {
		i, published := directCIRepairItem(t)
		obs := directCIRepairObservation(t, i)
		now := published.Add(time.Minute)
		a2 := i.Approvals[0]
		a2.Revision = 2
		a2.Plan = a2.Plan + "\nUpdated plan."
		a2.PlanHash = FactoryPlanHash(a2.Plan, a2.Spec)
		i.Approvals = append(i.Approvals, a2)
		got, e, err := AdvanceFactory(i, obs, now)
		if err != nil || e == nil {
			t.Fatalf("stale approval: e=%+v err=%v", e, err)
		}
		if e.Kind != "spawn" || e.WorkerRole != "reviewer" || e.DirectCIRepair != nil {
			t.Fatalf("stale approval derived %+v, want the existing reviewer path", e)
		}
		if directCIRepairEffectHasPayload(got, "implement") || directCIRepairEffectHasPayload(got, "resume") {
			t.Fatalf("stale approval minted a direct repair: %+v", got.Effects)
		}
	})

	t.Run("changed PR head", func(t *testing.T) {
		i, published := directCIRepairItem(t)
		obs := directCIRepairObservation(t, i)
		now := published.Add(time.Minute)
		pr := *obs.PR
		pr.HeadSHA = "moved-head"
		obs.PR = &pr
		i = pastForgePatience(i, now)
		got, _, err := AdvanceFactory(i, obs, now)
		if err != nil {
			t.Fatal(err)
		}
		if got.Decision == nil || got.Decision.Kind != "conflict" {
			t.Fatalf("a moved PR head was not the existing conflict: %+v", got.Decision)
		}
		if directCIRepairEffectHasPayload(got, "implement") || directCIRepairEffectHasPayload(got, "resume") {
			t.Fatalf("a moved PR head minted a direct repair: %+v", got.Effects)
		}
	})

	t.Run("changed PR base", func(t *testing.T) {
		i, published := directCIRepairItem(t)
		obs := directCIRepairObservation(t, i)
		now := published.Add(time.Minute)
		pr := *obs.PR
		pr.BaseSHA = "other-base"
		obs.PR = &pr
		got, _, err := AdvanceFactory(i, obs, now)
		if err != nil {
			t.Fatal(err)
		}
		if got.Decision == nil || got.Decision.Kind != "conflict" {
			t.Fatalf("a changed PR base was not the existing conflict: %+v", got.Decision)
		}
		if directCIRepairEffectHasPayload(got, "implement") || directCIRepairEffectHasPayload(got, "resume") {
			t.Fatalf("a changed PR base minted a direct repair: %+v", got.Effects)
		}
	})

	t.Run("carried review", func(t *testing.T) {
		i, published := directCIRepairItem(t)
		obs := directCIRepairObservation(t, i)
		now := published.Add(time.Minute)
		i.Rounds[0].Review = &FactoryReport{Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head", Findings: []ReviewFinding{}}
		i.Rounds[0].CarriedReviewFrom = "older-head"
		got, e, err := AdvanceFactory(i, obs, now)
		if err != nil || e == nil {
			t.Fatalf("carried review: e=%+v err=%v", e, err)
		}
		if e.Kind != "spawn" || e.WorkerRole != "reviewer" || e.DirectCIRepair != nil {
			t.Fatalf("carried review derived %+v, want the existing reviewer path", e)
		}
		if directCIRepairEffectHasPayload(got, "implement") || directCIRepairEffectHasPayload(got, "resume") {
			t.Fatalf("a carried review minted a direct repair: %+v", got.Effects)
		}
	})

	t.Run("missing or older observation", func(t *testing.T) {
		i, published := directCIRepairItem(t)
		now := published.Add(time.Minute)
		missing := waitingObservation(i, "clean", "")
		older := directCIRepairObservation(t, i)
		older.CI = &FactoryCI{HeadSHA: "older-head", Complete: true, Checks: []FactoryCheck{directCIRepairCheck(t)}}
		for name, obs := range map[string]FactoryObservation{"missing": missing, "older": older} {
			got, e, err := AdvanceFactory(i, obs, now)
			if err != nil || e == nil {
				t.Fatalf("%s observation: e=%+v err=%v", name, e, err)
			}
			if e.Kind != "spawn" || e.WorkerRole != "reviewer" || e.DirectCIRepair != nil {
				t.Fatalf("%s observation derived %+v, want the existing reviewer path", name, e)
			}
			if directCIRepairEffectHasPayload(got, "implement") || directCIRepairEffectHasPayload(got, "resume") {
				t.Fatalf("%s observation minted a direct repair: %+v", name, got.Effects)
			}
		}
	})

	t.Run("CI rerun after resume returns to the park boundary then routes afresh", func(t *testing.T) {
		i, published := directCIRepairItem(t)
		obs := directCIRepairObservation(t, i)
		now := published.Add(time.Minute)
		got, e, err := AdvanceFactory(i, obs, now)
		if err != nil || e == nil || e.Kind != "resume" || e.DirectCIRepair == nil {
			t.Fatalf("resume: e=%+v err=%v", e, err)
		}
		n, err := CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true}, now)
		if err != nil {
			t.Fatal(err)
		}
		rerun := obs
		recheck := directCIRepairCheck(t)
		recheck.ID = "run-2"
		rerun.CI = &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{recheck}}
		back, e2, err := AdvanceFactory(n, rerun, now.Add(time.Second))
		if err != nil || e2 == nil {
			t.Fatalf("rerun: e=%+v err=%v", e2, err)
		}
		if e2.Kind != "park" || e2.WorkerRole != "implementer" || e2.DirectCIRepair != nil {
			t.Fatalf("a rerun after resume derived %+v, want the park boundary", e2)
		}
		parked, err := CompleteFactoryEffect(back, e2.ID, FactoryOutcome{EffectID: e2.ID, Confirmed: true}, now.Add(2*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		fresh, e3, err := AdvanceFactory(parked, rerun, now.Add(3*time.Second))
		if err != nil || e3 == nil {
			t.Fatalf("fresh routing: e=%+v err=%v", e3, err)
		}
		if e3.Kind != "resume" || e3.DirectCIRepair == nil || len(e3.DirectCIRepair.Checks) != 1 || e3.DirectCIRepair.Checks[0].RunID != "run-2" {
			t.Fatalf("fresh routing decision = %+v", e3)
		}
		if len(fresh.Rounds) != 1 || directCIRepairHistoryCount(fresh, "direct_ci_repair") != 0 {
			t.Fatalf("a rerun consumed the shortcut early: rounds=%d history=%+v", len(fresh.Rounds), fresh.History)
		}
	})

	t.Run("paused lane derives nothing", func(t *testing.T) {
		i, published := directCIRepairItem(t)
		obs := directCIRepairObservation(t, i)
		now := published.Add(time.Minute)
		got, e, err := advanceFactoryGated(nil, i, obs, now, func(kind, role string) bool { return kind != "resume" }, nil)
		if err != nil {
			t.Fatal(err)
		}
		if e != nil {
			t.Fatalf("a paused lane derived %+v", e)
		}
		if len(got.Effects) != len(i.Effects) {
			t.Fatalf("a paused lane journalled effects: %+v", got.Effects)
		}
	})

	t.Run("worker replacement", func(t *testing.T) {
		i, published := directCIRepairItem(t)
		obs := directCIRepairObservation(t, i)
		now := published.Add(time.Minute)
		i.Workers = []FactoryWorker{{AgentID: "agent2", SessionID: "session2", Role: "implementer", SpawnEffectID: "spawn2", Parked: false}}
		got, e, err := AdvanceFactory(i, obs, now)
		if err != nil || e == nil {
			t.Fatalf("replaced worker: e=%+v err=%v", e, err)
		}
		if e.Kind != "implement" || e.WorkerRole != "implementer" || e.Round != 2 {
			t.Fatalf("replaced worker derived %+v, want the direct implement", e)
		}
		if e.Worker == nil || e.Worker.AgentID != "agent2" {
			t.Fatalf("direct implement worker = %+v", e.Worker)
		}
		if e.DirectCIRepair == nil || directCIRepairHistoryCount(got, "direct_ci_repair") != 1 {
			t.Fatalf("replaced worker lost the evidence: %+v history=%+v", e.DirectCIRepair, got.History)
		}
	})

	t.Run("only one direct implement is consumed per approval", func(t *testing.T) {
		i, published := directCIRepairItem(t)
		obs := directCIRepairObservation(t, i)
		now := published.Add(time.Minute)
		got, e, err := AdvanceFactory(i, obs, now)
		if err != nil || e == nil || e.Kind != "resume" || e.DirectCIRepair == nil {
			t.Fatalf("resume: e=%+v err=%v", e, err)
		}
		n, err := CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true}, now)
		if err != nil {
			t.Fatal(err)
		}
		impl, e2, err := AdvanceFactory(n, obs, now.Add(time.Second))
		if err != nil || e2 == nil || e2.Kind != "implement" || e2.DirectCIRepair == nil {
			t.Fatalf("implement: e=%+v err=%v", e2, err)
		}
		// Round two publishes a new head, which fails CI again.
		done, err := CompleteFactoryEffect(impl, e2.ID, FactoryOutcome{
			EffectID: e2.ID, Confirmed: true, HeadSHA: "head2", TreeSHA: "tree",
			Report: &FactoryReport{OperationID: e2.ID, Outcome: "complete", BaseSHA: "base", HeadSHA: "head2", InputsAccessible: true, Findings: []ReviewFinding{}},
		}, now.Add(2*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		done = factoryCopy(done)
		done.Rounds[1].HeadSHA = "head2"
		done.PRs[0].HeadSHA = "head2"
		done.Workers[0].Parked = true
		done.Effects = append(done.Effects,
			FactoryEffect{ID: "publish2", Kind: "publish", Status: "completed", WorkerRole: "implementer", Round: 2, ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "publish2", Confirmed: true, HeadSHA: "head2", TreeSHA: "tree"}},
			FactoryEffect{ID: "park2", Kind: "park", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &done.Workers[0]},
		)
		nextObs := waitingObservation(done, "clean", "")
		check2 := directCIRepairCheck(t)
		check2.ID = "run-3"
		check2.SHA = "head2"
		nextObs.CI = &FactoryCI{HeadSHA: "head2", Complete: true, Checks: []FactoryCheck{check2}}
		after, e3, err := AdvanceFactory(done, nextObs, now.Add(3*time.Second))
		if err != nil || e3 == nil {
			t.Fatalf("second failure: e=%+v err=%v", e3, err)
		}
		if e3.Kind != "spawn" || e3.WorkerRole != "reviewer" || e3.DirectCIRepair != nil {
			t.Fatalf("a second failed head derived %+v, want the existing reviewer path", e3)
		}
		if directCIRepairHistoryCount(after, "direct_ci_repair") != 1 {
			t.Fatalf("a second direct repair was journalled: %+v", after.History)
		}
	})

	t.Run("restart after prepare replays and dispatches without another shortcut", func(t *testing.T) {
		i, published := directCIRepairItem(t)
		obs := directCIRepairObservation(t, i)
		now := published.Add(time.Minute)
		got, e, err := AdvanceFactory(i, obs, now)
		if err != nil || e == nil || e.Kind != "resume" {
			t.Fatalf("resume: e=%+v err=%v", e, err)
		}
		n, err := CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true}, now)
		if err != nil {
			t.Fatal(err)
		}
		prepared, e2, err := AdvanceFactory(n, obs, now.Add(time.Second))
		if err != nil || e2 == nil || e2.Kind != "implement" || e2.DirectCIRepair == nil {
			t.Fatalf("implement: e=%+v err=%v", e2, err)
		}
		// The journal persists the prepared effect and replays it unchanged.
		s, err := OpenFactoryStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		saved := seedDirectCIRepairItem(t, s, prepared, now)
		if len(saved.Effects) == 0 {
			t.Fatal("prepared implement was not journalled")
		}
		last := saved.Effects[len(saved.Effects)-1]
		if last.Kind != "implement" || last.Status != "prepared" || last.DirectCIRepair == nil {
			t.Fatalf("replayed effect = %+v", last)
		}
		if !factoryDirectCIRepairConsumed(saved, 1) {
			t.Fatal("the replayed prepared implement did not count toward the one shortcut")
		}
		if !factoryDirectCIRepairRevalidated(saved, last, obs, saved.Approvals[0].Config) {
			t.Fatal("the replayed payload no longer revalidates")
		}
		// A tick after a restart dispatches the prepared implement once, without
		// deriving another shortcut or a reviewer.
		eff := &directCIEffects{loopEffects: loopEffects{store: s, observation: obs}}
		c := NewFactoryController(s, eff, func() time.Time { return now.Add(2 * time.Second) })
		c.admitAfterRecovery()
		if err := c.tick(context.Background()); err != nil {
			t.Fatal(err)
		}
		// The implement turn runs in its own goroutine, so wait for it to be
		// dispatched and settled before reading what it did.
		deadline := time.Now().Add(5 * time.Second)
		var kinds []string
		for {
			kinds = eff.seenKinds()
			if len(kinds) > 0 || time.Now().After(deadline) {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if len(kinds) != 1 || kinds[0] != "implement" {
			t.Fatalf("after restart dispatched %v, want one implement", kinds)
		}
		for time.Now().Before(deadline) {
			got, err := s.Get(saved.ID)
			if err == nil && len(got.Effects) > 0 && got.Effects[len(got.Effects)-1].Status != "dispatched" {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
	})

	t.Run("dispatch revalidation withdraws stale evidence and reroutes afresh", func(t *testing.T) {
		i, published := directCIRepairItem(t)
		obs := directCIRepairObservation(t, i)
		now := published.Add(time.Minute)
		got, e, err := AdvanceFactory(i, obs, now)
		if err != nil || e == nil || e.Kind != "resume" {
			t.Fatalf("resume: e=%+v err=%v", e, err)
		}
		n, err := CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true}, now)
		if err != nil {
			t.Fatal(err)
		}
		prepared, e2, err := AdvanceFactory(n, obs, now.Add(time.Second))
		if err != nil || e2 == nil || e2.Kind != "implement" || e2.DirectCIRepair == nil {
			t.Fatalf("implement: e=%+v err=%v", e2, err)
		}
		s, err := OpenFactoryStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		saved := seedDirectCIRepairItem(t, s, prepared, now)
		rerun := obs
		recheck := directCIRepairCheck(t)
		recheck.ID = "run-2"
		rerun.CI = &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{recheck}}
		eff := &directCIEffects{loopEffects: loopEffects{store: s, observation: rerun}}
		c := NewFactoryController(s, eff, func() time.Time { return now.Add(2 * time.Second) })
		c.admitAfterRecovery()
		if err := c.tick(context.Background()); err != nil {
			t.Fatal(err)
		}
		kinds := eff.seenKinds()
		if len(kinds) != 1 || kinds[0] != "park" {
			t.Fatalf("a stale prepared repair dispatched %v, want a park boundary", kinds)
		}
		after, err := s.Get(saved.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !factoryHistoryHas(after, "direct_ci_repair_withdrawn") {
			t.Fatalf("withdrawal was not journalled: %+v", after.History)
		}
		if len(after.Rounds) != 1 {
			t.Fatalf("the withdrawn implement left its empty round: %+v", after.Rounds)
		}
		// The first pass after the park boundary routes afresh on the new run.
		if err := c.tick(context.Background()); err != nil {
			t.Fatal(err)
		}
		after, err = s.Get(saved.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(after.Effects) == 0 {
			t.Fatal("no effect journalled after the park boundary")
		}
		fresh := after.Effects[len(after.Effects)-1]
		if fresh.Kind != "resume" || fresh.DirectCIRepair == nil || len(fresh.DirectCIRepair.Checks) != 1 || fresh.DirectCIRepair.Checks[0].RunID != "run-2" {
			t.Fatalf("fresh routing after withdrawal = %+v", fresh)
		}
	})

	t.Run("unreadable observation at dispatch keeps the prepared repair waiting", func(t *testing.T) {
		i, published := directCIRepairItem(t)
		obs := directCIRepairObservation(t, i)
		now := published.Add(time.Minute)
		got, e, err := AdvanceFactory(i, obs, now)
		if err != nil || e == nil || e.Kind != "resume" {
			t.Fatalf("resume: e=%+v err=%v", e, err)
		}
		n, err := CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true}, now)
		if err != nil {
			t.Fatal(err)
		}
		prepared, e2, err := AdvanceFactory(n, obs, now.Add(time.Second))
		if err != nil || e2 == nil || e2.Kind != "implement" || e2.DirectCIRepair == nil {
			t.Fatalf("implement: e=%+v err=%v", e2, err)
		}
		s, err := OpenFactoryStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		saved := seedDirectCIRepairItem(t, s, prepared, now)
		// The dispatch tick cannot read the forge: nothing is dispatched and the
		// prepared repair is neither withdrawn nor re-derived on evidence the
		// forge did not give.
		failed := &directCIEffects{loopEffects: loopEffects{store: s, observation: obs, observeErr: errors.New("forge unavailable")}}
		c := NewFactoryController(s, failed, func() time.Time { return now.Add(2 * time.Second) })
		c.admitAfterRecovery()
		if err := c.tick(context.Background()); err != nil {
			t.Fatal(err)
		}
		if kinds := failed.seenKinds(); len(kinds) != 0 {
			t.Fatalf("an unreadable observation dispatched %v, want nothing", kinds)
		}
		after, err := s.Get(saved.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(after.Effects) != len(saved.Effects) {
			t.Fatalf("an unreadable observation changed the effects: %+v", after.Effects)
		}
		last := after.Effects[len(after.Effects)-1]
		if last.Kind != "implement" || last.Status != "prepared" || last.DirectCIRepair == nil {
			t.Fatalf("prepared repair after an unreadable dispatch tick = %+v", last)
		}
		if factoryHistoryHas(after, "direct_ci_repair_withdrawn") {
			t.Fatalf("an unreadable observation withdrew the repair: %+v", after.History)
		}
		// Once the forge answers again the same prepared repair dispatches once.
		ok := &directCIEffects{loopEffects: loopEffects{store: s, observation: obs}}
		c2 := NewFactoryController(s, ok, func() time.Time { return now.Add(3 * time.Second) })
		c2.admitAfterRecovery()
		if err := c2.tick(context.Background()); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(5 * time.Second)
		var kinds []string
		for {
			kinds = ok.seenKinds()
			if len(kinds) > 0 || time.Now().After(deadline) {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if len(kinds) != 1 || kinds[0] != "implement" {
			t.Fatalf("after the forge recovered dispatched %v, want one implement", kinds)
		}
	})
}

// directCIEffects is the scripted effect runner these tests use: it records
// each dispatched kind and completes it with a valid outcome so the controller
// keeps advancing.
type directCIEffects struct {
	loopEffects
	execMu sync.Mutex
	kinds  []string
}

func (f *directCIEffects) Execute(_ context.Context, i FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	f.execMu.Lock()
	f.kinds = append(f.kinds, e.Kind)
	f.execMu.Unlock()
	out := FactoryOutcome{EffectID: e.ID, Confirmed: true}
	switch e.Kind {
	case "implement":
		head := ""
		if e.DirectCIRepair != nil {
			head = e.DirectCIRepair.SourceHead
		} else if len(i.Rounds) > 0 {
			head = i.Rounds[len(i.Rounds)-1].HeadSHA
		}
		out.HeadSHA, out.TreeSHA = head, "tree"
		out.Report = &FactoryReport{OperationID: e.ID, Outcome: "complete", BaseSHA: e.ExpectedBase, HeadSHA: head, InputsAccessible: true, Findings: []ReviewFinding{}}
	case "review":
		head := ""
		if len(i.Rounds) > 0 {
			head = i.Rounds[len(i.Rounds)-1].HeadSHA
		}
		out.HeadSHA = head
		out.Report = &FactoryReport{OperationID: e.ID, Outcome: "complete", BaseSHA: e.ExpectedBase, HeadSHA: head, InputsAccessible: true, Findings: []ReviewFinding{}}
	}
	return out, nil
}

func (f *directCIEffects) seenKinds() []string {
	f.execMu.Lock()
	defer f.execMu.Unlock()
	return append([]string(nil), f.kinds...)
}

// TestFactoryDirectCIRepairReplay proves the new optional field keeps legacy
// effect bytes exactly as they were and that a stored payload replays while an
// out-of-bounds one is refused.
func TestFactoryDirectCIRepairReplay(t *testing.T) {
	t.Run("legacy effect omits the field", func(t *testing.T) {
		e := FactoryEffect{ID: "e1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1}
		raw, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "directCiRepair") {
			t.Fatalf("an effect without a payload wrote the field: %s", raw)
		}
		legacy := `{"outcome":null,"id":"e1","kind":"implement","status":"completed","workerRole":"implementer","round":1,"approvalRevision":1,"worker":null,"expectedHead":"","expectedBase":"","createdAt":"0001-01-01T00:00:00Z"}`
		var got FactoryEffect
		if err := json.Unmarshal([]byte(legacy), &got); err != nil {
			t.Fatal(err)
		}
		again, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if string(again) != legacy {
			t.Fatalf("legacy effect replayed as %s", again)
		}
	})

	t.Run("payload survives the journal", func(t *testing.T) {
		item, _ := directCIRepairItem(t)
		item.Effects = append(item.Effects, FactoryEffect{
			ID: "repair", Kind: "implement", Status: "prepared", WorkerRole: "implementer", Round: 2,
			ApprovalRevision: 1, DirectCIRepair: &FactoryDirectCIRepair{
				SourceRound: 1, ApprovalRevision: 1, SourceHead: "head",
				Checks: []FactoryDirectCIRepairCheck{{
					Key: conflictCheck, RunID: "run-1", URL: "https://github.com/acme/proj/actions/runs/1",
					Pairs: []FactoryDirectCIRepairPair{{Package: "github.com/acme/proj/pkg", Test: "TestSomething"}},
				}},
			},
		})
		dir := t.TempDir()
		s, err := OpenFactoryStore(dir)
		if err != nil {
			t.Fatal(err)
		}
		saved := seedDirectCIRepairItem(t, s, item, time.Now())
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		replayed, err := OpenFactoryStore(dir)
		if err != nil {
			t.Fatalf("journal did not replay the payload: %v", err)
		}
		defer replayed.Close()
		again, err := replayed.Get(saved.ID)
		if err != nil {
			t.Fatal(err)
		}
		last := again.Effects[len(again.Effects)-1]
		p := last.DirectCIRepair
		if p == nil || p.SourceRound != 1 || p.ApprovalRevision != 1 || p.SourceHead != "head" || len(p.Checks) != 1 || p.Checks[0].RunID != "run-1" || len(p.Checks[0].Pairs) != 1 {
			t.Fatalf("replayed payload = %+v", p)
		}
	})

	t.Run("out-of-bounds payloads are refused", func(t *testing.T) {
		valid := FactoryDirectCIRepair{
			SourceRound: 1, ApprovalRevision: 1, SourceHead: "head",
			Checks: []FactoryDirectCIRepairCheck{{
				Key: conflictCheck, RunID: "run-1",
				Pairs: []FactoryDirectCIRepairPair{{Package: "github.com/acme/proj/pkg", Test: "TestSomething"}},
			}},
		}
		if err := validateFactoryDirectCIRepair(valid); err != nil {
			t.Fatalf("valid payload refused: %v", err)
		}
		cases := map[string]func(p *FactoryDirectCIRepair){
			"no round":     func(p *FactoryDirectCIRepair) { p.SourceRound = 0 },
			"no approval":  func(p *FactoryDirectCIRepair) { p.ApprovalRevision = 0 },
			"no head":      func(p *FactoryDirectCIRepair) { p.SourceHead = "" },
			"no checks":    func(p *FactoryDirectCIRepair) { p.Checks = nil },
			"bad key kind": func(p *FactoryDirectCIRepair) { p.Checks[0].Key.Kind = "commit_status" },
			"bad app id":   func(p *FactoryDirectCIRepair) { p.Checks[0].Key.AppID = 0 },
			"no run id":    func(p *FactoryDirectCIRepair) { p.Checks[0].RunID = "" },
			"long url":     func(p *FactoryDirectCIRepair) { p.Checks[0].URL = "https://" + strings.Repeat("a", 600) },
			"no pairs":     func(p *FactoryDirectCIRepair) { p.Checks[0].Pairs = nil },
			"bad test":     func(p *FactoryDirectCIRepair) { p.Checks[0].Pairs[0].Test = "TestSomething; rm -rf /" },
			"bad package":  func(p *FactoryDirectCIRepair) { p.Checks[0].Pairs[0].Package = "" },
			"too many pairs": func(p *FactoryDirectCIRepair) {
				for n := 0; n < factoryCIRepairMaxPairsPerCheck+1; n++ {
					p.Checks[0].Pairs = append(p.Checks[0].Pairs, FactoryDirectCIRepairPair{Package: "github.com/acme/proj/pkg", Test: "TestSomething"})
				}
			},
		}
		for name, mutate := range cases {
			p := factoryCopy(valid)
			mutate(&p)
			if err := validateFactoryDirectCIRepair(p); err == nil {
				t.Fatalf("%s payload was accepted", name)
			}
		}
	})
}

// TestFactoryDirectCIRepairThenReview drives the scripted sequence D2 and D3
// describe: a published candidate whose clear Go test failure goes straight to
// the implementer, one repair, a republish, passing CI and the normal review on
// the successor. The reviewer is invoked zero times on the broken head and once
// on the passing head, and readiness needs the completed review.
func TestFactoryDirectCIRepairThenReview(t *testing.T) {
	i, published := directCIRepairItem(t)
	now := published.Add(time.Minute)
	at := func(seconds int) time.Time { return now.Add(time.Duration(seconds) * time.Second) }
	obsFor := func(head, runID, conclusion, log string) FactoryObservation {
		obs := waitingObservation(i, "clean", "")
		pr := *obs.PR
		pr.HeadSHA, pr.BaseSHA = head, "base"
		obs.PR = &pr
		obs.HeadSHA, obs.RemoteHead, obs.BaseSHA = head, head, "base"
		obs.CI = &FactoryCI{HeadSHA: head, Complete: true, Checks: []FactoryCheck{{
			Key: conflictCheck, ID: runID, SHA: head, Status: "completed", Conclusion: conclusion, LogTail: log,
		}}}
		return obs
	}
	broken := obsFor("head", "run-1", "failure", factoryCIFixture(t, "plain_failure.log"))
	passing := obsFor("head2", "run-2", "success", "")

	reviewerSpawns, reviewCalls, setReady := 0, 0, 0
	derive := func(item FactoryItem, obs FactoryObservation, when time.Time) (FactoryItem, *FactoryEffect) {
		t.Helper()
		got, e, err := AdvanceFactory(item, obs, when)
		if err != nil {
			t.Fatal(err)
		}
		if e != nil {
			switch {
			case e.Kind == "spawn" && e.WorkerRole == "reviewer":
				reviewerSpawns++
			case e.Kind == "review":
				reviewCalls++
			case e.Kind == "set_ready":
				setReady++
			}
		}
		return got, e
	}
	complete := func(item FactoryItem, e *FactoryEffect, out FactoryOutcome, when time.Time) FactoryItem {
		t.Helper()
		out.EffectID = e.ID
		out.Confirmed = true
		next, err := CompleteFactoryEffect(item, e.ID, out, when)
		if err != nil {
			t.Fatalf("complete %s/%s: %v", e.Kind, e.ID, err)
		}
		return next
	}

	// The broken head routes straight to the parked implementer, with no review.
	step1, e1 := derive(i, broken, at(1))
	if e1 == nil || e1.Kind != "resume" || e1.DirectCIRepair == nil {
		t.Fatalf("broken head derived %+v, want the direct repair resume", e1)
	}
	if reviewerSpawns != 0 || reviewCalls != 0 {
		t.Fatalf("the broken head called a reviewer: spawns=%d reviews=%d", reviewerSpawns, reviewCalls)
	}
	step2, e2 := derive(complete(step1, e1, FactoryOutcome{}, at(2)), broken, at(3))
	if e2 == nil || e2.Kind != "implement" || e2.Round != 2 || e2.DirectCIRepair == nil {
		t.Fatalf("direct repair implement = %+v", e2)
	}
	if reviewerSpawns != 0 || reviewCalls != 0 {
		t.Fatalf("the repair call used a reviewer: spawns=%d reviews=%d", reviewerSpawns, reviewCalls)
	}
	step3 := complete(step2, e2, FactoryOutcome{
		HeadSHA: "head2", TreeSHA: "tree",
		Report: &FactoryReport{OperationID: e2.ID, Outcome: "complete", BaseSHA: "base", HeadSHA: "head2", InputsAccessible: true, Findings: []ReviewFinding{}},
	}, at(4))
	step4, e3 := derive(step3, broken, at(5))
	if e3 == nil || e3.Kind != "publish" {
		t.Fatalf("repair publish = %+v", e3)
	}
	step5 := complete(step4, e3, FactoryOutcome{HeadSHA: "head2", TreeSHA: "tree"}, at(6))
	step6, e4 := derive(step5, passing, at(7))
	if e4 == nil || e4.Kind != "park" || e4.WorkerRole != "implementer" {
		t.Fatalf("post-repair park = %+v", e4)
	}
	step7 := complete(step6, e4, FactoryOutcome{}, at(8))
	if setReady != 0 {
		t.Fatalf("the item derived readiness before any review")
	}

	// The passing head is reviewed: exactly one reviewer spawn and one review.
	step8, e5 := derive(step7, passing, at(9))
	if e5 == nil || e5.Kind != "spawn" || e5.WorkerRole != "reviewer" || e5.DirectCIRepair != nil {
		t.Fatalf("passing head derived %+v, want the reviewer spawn", e5)
	}
	if reviewerSpawns != 1 || reviewCalls != 0 {
		t.Fatalf("passing head reviewer counts: spawns=%d reviews=%d, want 1/0", reviewerSpawns, reviewCalls)
	}
	reviewer := FactoryWorker{AgentID: "reviewer-1", SessionID: "rsession", Role: "reviewer", SpawnEffectID: e5.ID}
	step9 := complete(step8, e5, FactoryOutcome{Worker: &reviewer}, at(10))
	step10, e6 := derive(step9, passing, at(11))
	if e6 == nil || e6.Kind != "review" || e6.WorkerRole != "reviewer" || e6.DirectCIRepair != nil {
		t.Fatalf("review step = %+v", e6)
	}
	if reviewerSpawns != 1 || reviewCalls != 1 {
		t.Fatalf("passing head reviewer counts: spawns=%d reviews=%d, want 1/1", reviewerSpawns, reviewCalls)
	}
	if setReady != 0 || step10.State == "ready" {
		t.Fatalf("readiness was derived before the review completed: step=%+v state=%s", e6, step10.State)
	}
	step11 := complete(step10, e6, FactoryOutcome{
		Report: &FactoryReport{OperationID: e6.ID, Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head2", Findings: []ReviewFinding{}},
	}, at(12))
	step12, e7 := derive(step11, passing, at(13))
	if e7 == nil || e7.Kind != "park" || e7.WorkerRole != "reviewer" {
		t.Fatalf("review park = %+v", e7)
	}
	step13 := complete(step12, e7, FactoryOutcome{}, at(14))
	step14, e8 := derive(step13, passing, at(15))
	if e8 == nil || e8.Kind != "set_ready" {
		t.Fatalf("after the completed review and passed CI derived %+v, want readiness", e8)
	}
	pr := step14.PRs[len(step14.PRs)-1]
	pr.Draft = false
	final := complete(step14, e8, FactoryOutcome{PR: &pr}, at(16))
	if final.State != "ready" {
		t.Fatalf("state after readiness = %q, want ready", final.State)
	}
	if reviewerSpawns != 1 || reviewCalls != 1 {
		t.Fatalf("the sequence called the reviewer more than once: spawns=%d reviews=%d", reviewerSpawns, reviewCalls)
	}

	t.Run("unsupported failure keeps the existing failed-CI review branch", func(t *testing.T) {
		item, pub := parkedDeliveryItem(60)
		check := factoryCICheck(conflictCheck, "run-1", "head", "completed", "failure", factoryCIFixture(t, "build_failure.log"))
		item.Rounds[0].CI = &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{check}}
		obs := waitingObservation(item, "clean", "")
		obs.CI = &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{check}}
		got, e, err := AdvanceFactory(item, obs, pub.Add(time.Minute))
		if err != nil || e == nil {
			t.Fatalf("unsupported failure: e=%+v err=%v", e, err)
		}
		if e.Kind != "spawn" || e.WorkerRole != "reviewer" || e.DirectCIRepair != nil {
			t.Fatalf("unsupported failure derived %+v, want the existing reviewer path", e)
		}
		if got.Decision != nil {
			t.Fatalf("unsupported failure raised a decision: %+v", got.Decision)
		}
	})
}

// directCIPromptCount counts the session/prompt frames a fixture's transport has
// seen, so a checkout-gate refusal can be proven to send no prompt.
func directCIPromptCount(tr *captureTransport) int {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	n := 0
	for _, f := range tr.seen {
		if f.method == "session/prompt" {
			n++
		}
	}
	return n
}

// TestFactoryDirectCIRepairCheckoutGate pins the pre-prompt checkout check
// (direct CI repair D2) through the real worker Execute path: the direct repair
// prompt is sent only onto the clean checkout standing at the source head, and
// drift, uncommitted work or an unreadable checkout is an uncertain completion
// that the existing recovery flow reconciles before any prompt is sent.
func TestFactoryDirectCIRepairCheckoutGate(t *testing.T) {
	directEffect := func(fx *turnFixture, sourceHead string) FactoryEffect {
		e := fx.effect()
		e.DirectCIRepair = &FactoryDirectCIRepair{
			SourceRound: 1, ApprovalRevision: 1, SourceHead: sourceHead,
			Checks: []FactoryDirectCIRepairCheck{{
				Key: conflictCheck, RunID: "run-1",
				Pairs: []FactoryDirectCIRepairPair{{Package: "github.com/acme/proj/pkg", Test: "TestSomething"}},
			}},
		}
		return e
	}

	t.Run("clean checkout at the source head sends the prompt", func(t *testing.T) {
		fx := newTurnFixture(t, "direct-ci-gate-pass")
		head := gitText(t, fx.root, "rev-parse", "HEAD")
		fx.item.Approvals = []FactoryApproval{{Plan: "plan", Spec: "spec"}}
		fx.liveTurn(t, turnStack(t, "turn-0", "the previous turn"), turnStack(t, "turn-1", "the report"))
		out, err := fx.workers().Execute(context.Background(), fx.item, directEffect(fx, head))
		if err != nil {
			t.Fatalf("Execute on a clean checkout at the source head: %v", err)
		}
		if !out.Confirmed {
			t.Fatalf("the direct repair turn did not complete: %+v", out)
		}
		if n := directCIPromptCount(fx.tr); n != 1 {
			t.Fatalf("the direct repair sent %d prompts, want 1", n)
		}
	})

	t.Run("moved checkout head refuses the repair prompt", func(t *testing.T) {
		fx := newTurnFixture(t, "direct-ci-gate-drift")
		head := gitText(t, fx.root, "rev-parse", "HEAD")
		if err := os.WriteFile(filepath.Join(fx.root, "drift.txt"), []byte("drift\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		mustGit(t, fx.root, "add", "-A")
		mustGit(t, fx.root, "commit", "-m", "moved past the failed head")
		fx.item.Approvals = []FactoryApproval{{Plan: "plan", Spec: "spec"}}
		fx.liveTurn(t, turnStack(t, "turn-0", "the previous turn"), turnStack(t, "turn-1", "the report"))
		_, err := fx.workers().Execute(context.Background(), fx.item, directEffect(fx, head))
		if !errors.Is(err, ErrFactoryUncertain) {
			t.Fatalf("moved checkout head: err = %v, want an uncertain completion", err)
		}
		if n := directCIPromptCount(fx.tr); n != 0 {
			t.Fatalf("a moved checkout head sent %d prompts, want 0", n)
		}
	})

	t.Run("dirty checkout refuses the repair prompt", func(t *testing.T) {
		fx := newTurnFixture(t, "direct-ci-gate-dirty")
		head := gitText(t, fx.root, "rev-parse", "HEAD")
		if err := os.WriteFile(filepath.Join(fx.root, "dirty.txt"), []byte("uncommitted\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		fx.item.Approvals = []FactoryApproval{{Plan: "plan", Spec: "spec"}}
		fx.liveTurn(t, turnStack(t, "turn-0", "the previous turn"), turnStack(t, "turn-1", "the report"))
		_, err := fx.workers().Execute(context.Background(), fx.item, directEffect(fx, head))
		if !errors.Is(err, ErrFactoryUncertain) {
			t.Fatalf("dirty checkout: err = %v, want an uncertain completion", err)
		}
		if n := directCIPromptCount(fx.tr); n != 0 {
			t.Fatalf("a dirty checkout sent %d prompts, want 0", n)
		}
	})

	t.Run("unreadable checkout is an uncertain completion", func(t *testing.T) {
		fx := newTurnFixture(t, "direct-ci-gate-git-error")
		head := gitText(t, fx.root, "rev-parse", "HEAD")
		if fx.fleet.git == nil {
			t.Skip("git runner unavailable")
		}
		fx.fleet.git.exec = func(string, []string, ...string) ([]byte, error) {
			return nil, errors.New("git failed")
		}
		fx.item.Approvals = []FactoryApproval{{Plan: "plan", Spec: "spec"}}
		fx.liveTurn(t, turnStack(t, "turn-0", "the previous turn"), turnStack(t, "turn-1", "the report"))
		_, err := fx.workers().Execute(context.Background(), fx.item, directEffect(fx, head))
		if !errors.Is(err, ErrFactoryUncertain) {
			t.Fatalf("unreadable checkout: err = %v, want an uncertain completion", err)
		}
		if n := directCIPromptCount(fx.tr); n != 0 {
			t.Fatalf("an unreadable checkout sent %d prompts, want 0", n)
		}
	})
}

// TestFactoryDirectCIRepairWithdrawResume pins that withdrawing a prepared
// direct-CI repair resume effect returns the item to checking rather than
// leaving it stranded in implementing.
func TestFactoryDirectCIRepairWithdrawResume(t *testing.T) {
	i, published := directCIRepairItem(t)
	obs := directCIRepairObservation(t, i)
	now := published.Add(time.Minute)
	got, e, err := AdvanceFactory(i, obs, now)
	if err != nil || e == nil || e.Kind != "resume" || e.DirectCIRepair == nil {
		t.Fatalf("direct repair resume: e=%+v err=%v", e, err)
	}
	if got.State != "implementing" {
		t.Fatalf("state after preparing the repair resume = %q, want implementing", got.State)
	}
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	saved := seedDirectCIRepairItem(t, s, got, now)
	c := NewFactoryController(s, &directCIEffects{loopEffects: loopEffects{store: s, observation: obs}}, func() time.Time { return now.Add(2 * time.Second) })
	last := saved.Effects[len(saved.Effects)-1]
	after, err := c.withdrawDirectCIRepairEffect(saved, last)
	if err != nil {
		t.Fatal(err)
	}
	if after.State != "checking" {
		t.Fatalf("state after withdrawing the prepared resume = %q, want checking", after.State)
	}
	if len(after.Effects) != len(saved.Effects)-1 {
		t.Fatalf("the withdrawn resume stayed journalled: %+v", after.Effects)
	}
	if !factoryHistoryHas(after, "direct_ci_repair_withdrawn") {
		t.Fatalf("withdrawal was not journalled: %+v", after.History)
	}
}

// TestFactoryDirectCIRepairRouteRevision pins that a route-only approval
// revision after the direct-CI repair resume parks at the park boundary instead
// of spawning an unvalidated round two, and that a failure shared with the
// target branch or a stale failing run defers direct CI repair to the existing
// target-wait and confirmation paths.
func TestFactoryDirectCIRepairRouteRevision(t *testing.T) {
	routeRevision := func(t *testing.T, i *FactoryItem, now time.Time) {
		t.Helper()
		appended, err := factoryAppendRouteOnlyApproval(i, FactoryCommand{
			Kind:               "set_route",
			ImplementerRouting: json.RawMessage(`{"model":"test/other-route"}`),
		}, true, factoryRouteAutoKept, now)
		if err != nil || !appended {
			t.Fatalf("route-only revision: appended=%v err=%v", appended, err)
		}
		if !factoryImplementerRouteChanged(*i) {
			t.Fatal("the route-only revision did not change the implementer route")
		}
	}

	for _, tc := range []struct {
		name       string
		conclusion string
		log        string
	}{
		{name: "CI still failing", conclusion: "failure", log: factoryCIFixture(t, "plain_failure.log")},
		{name: "CI passed", conclusion: "success", log: ""},
	} {
		t.Run("route-only revision after direct-CI resume with "+tc.name, func(t *testing.T) {
			i, published := directCIRepairItem(t)
			obs := directCIRepairObservation(t, i)
			now := published.Add(time.Minute)
			got, e, err := AdvanceFactory(i, obs, now)
			if err != nil || e == nil || e.Kind != "resume" || e.DirectCIRepair == nil {
				t.Fatalf("resume: e=%+v err=%v", e, err)
			}
			n, err := CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true}, now)
			if err != nil {
				t.Fatal(err)
			}
			routeRevision(t, &n, now)
			nextObs := obs
			check := directCIRepairCheck(t)
			check.Conclusion = tc.conclusion
			check.LogTail = tc.log
			nextObs.CI = &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{check}}
			next, e2, err := AdvanceFactory(n, nextObs, now.Add(time.Second))
			if err != nil || e2 == nil {
				t.Fatalf("route-only revision: e=%+v err=%v", e2, err)
			}
			if e2.Kind != "park" || e2.WorkerRole != "implementer" || e2.DirectCIRepair != nil {
				t.Fatalf("a route-only revision after the direct repair resume derived %+v, want the park boundary", e2)
			}
			if len(next.Rounds) != 1 {
				t.Fatalf("a route-only revision opened a round: %+v", next.Rounds)
			}
			if next.Effects[len(next.Effects)-1].Kind != "park" {
				t.Fatalf("a route-only revision derived %+v, want the park boundary", next.Effects[len(next.Effects)-1])
			}
			// Finish the park: the next derivation must either route to the
			// reviewer on a passing head or open a repair validated by the
			// compact payload, never an unvalidated round two.
			parked, err := CompleteFactoryEffect(next, e2.ID, FactoryOutcome{EffectID: e2.ID, Confirmed: true}, now.Add(2*time.Second))
			if err != nil {
				t.Fatal(err)
			}
			afterPark, e3, err := AdvanceFactory(parked, nextObs, now.Add(3*time.Second))
			if err != nil || e3 == nil {
				t.Fatalf("after the park: e=%+v err=%v", e3, err)
			}
			if tc.conclusion == "success" {
				if e3.Kind != "spawn" || e3.WorkerRole != "reviewer" || e3.DirectCIRepair != nil {
					t.Fatalf("a passing head after the route-only revision derived %+v, want the reviewer spawn", e3)
				}
				return
			}
			if e3.Kind != "spawn" || e3.WorkerRole != "implementer" || e3.DirectCIRepair == nil {
				t.Fatalf("a failing head after the route-only revision derived %+v, want a fresh implementer on the new route carrying the compact evidence", e3)
			}
			if directCIRepairEffectHasPayload(afterPark, "implement") && !directCIRepairEffectHasPayload(afterPark, "spawn") {
				t.Fatalf("the fresh implementer spawn carries no direct repair payload: %+v", afterPark.Effects)
			}
			// Completing the fresh spawn opens round two with the compact
			// evidence: the raw failure log never reaches the prompt.
			worker := FactoryWorker{AgentID: "agent2", SessionID: "session2", Role: "implementer", SpawnEffectID: e3.ID, ApprovalRevision: 2}
			spawned, err := CompleteFactoryEffect(afterPark, e3.ID, FactoryOutcome{EffectID: e3.ID, Confirmed: true, Worker: &worker}, now.Add(4*time.Second))
			if err != nil {
				t.Fatal(err)
			}
			repaired, e4, err := AdvanceFactory(spawned, nextObs, now.Add(5*time.Second))
			if err != nil || e4 == nil {
				t.Fatalf("after the fresh spawn: e=%+v err=%v", e4, err)
			}
			if e4.Kind != "implement" || e4.Round != 2 || e4.DirectCIRepair == nil {
				t.Fatalf("after the fresh spawn derived %+v, want a validated round-two implement", e4)
			}
			prompt, perr := BuildFactoryPrompt(repaired, *e4)
			if perr != nil {
				t.Fatalf("build prompt: %v", perr)
			}
			if strings.Contains(prompt, "boom") {
				t.Fatalf("the direct repair prompt leaked the raw CI log:\n%s", prompt)
			}
			if !strings.Contains(prompt, "github.com/acme/proj/pkg") || !strings.Contains(prompt, "TestSomething") {
				t.Fatalf("the direct repair prompt lacks the compact evidence:\n%s", prompt)
			}
		})
	}

	t.Run("a shared target failure waits on the target", func(t *testing.T) {
		i, published := directCIRepairItem(t)
		obs := directCIRepairObservation(t, i)
		now := published.Add(time.Minute)
		obs.TargetChecked = true
		obs.TargetCheckHead = "main-tip"
		obs.TargetFailed = []FactoryCheckKey{conflictCheck}
		got, e, err := AdvanceFactory(i, obs, now)
		if err != nil {
			t.Fatal(err)
		}
		if e != nil {
			t.Fatalf("a shared target failure derived %+v, want a wait on the target", e)
		}
		if got.State != "checking" {
			t.Fatalf("state = %q, want checking", got.State)
		}
		if len(got.Rounds) != 1 || got.Rounds[0].TargetWait == nil {
			t.Fatalf("rounds = %+v, want a target wait on the round", got.Rounds)
		}
		if w := got.Rounds[0].TargetWait; w.TargetHead != "main-tip" || len(w.Checks) != 1 || w.Checks[0] != conflictCheck {
			t.Fatalf("target wait = %+v", *w)
		}
		if directCIRepairEffectHasPayload(got, "implement") || directCIRepairEffectHasPayload(got, "resume") || directCIRepairEffectHasPayload(got, "spawn") {
			t.Fatalf("a shared target failure took direct CI repair: %+v", got.Effects)
		}
	})

	t.Run("a stale failing run does not take direct CI repair", func(t *testing.T) {
		i, published := directCIRepairItem(t)
		// A stale failing run has not been confirmed: no re-run record exists
		// on the round yet, so the stale-base confirmation is owed.
		i.Rounds[0].Reruns = nil
		obs := directCIRepairObservation(t, i)
		now := published.Add(time.Minute)
		check := directCIRepairCheck(t)
		check.RunBase = "old-main"
		obs.CI = &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{check}}
		obs.TargetChecked = true
		obs.TargetCheckHead = "main-tip"
		obs.CheckFreshRunnable = true
		got, e, err := AdvanceFactory(i, obs, now)
		if err != nil || e == nil {
			t.Fatalf("stale failing run: e=%+v err=%v", e, err)
		}
		if e.Kind != "spawn" || e.WorkerRole != "reviewer" || e.DirectCIRepair != nil {
			t.Fatalf("a stale failing run derived %+v, want the existing reviewer path", e)
		}
		if directCIRepairEffectHasPayload(got, "implement") || directCIRepairEffectHasPayload(got, "resume") || directCIRepairEffectHasPayload(got, "spawn") {
			t.Fatalf("a stale failing run took direct CI repair: %+v", got.Effects)
		}
		// The existing confirmation path still asks for the fresh run once the
		// reviewer has read the failed head.
		reviewer := FactoryWorker{AgentID: "reviewer-1", SessionID: "rsession", Role: "reviewer", SpawnEffectID: e.ID}
		step, err := CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, Worker: &reviewer}, now.Add(time.Second))
		if err != nil {
			t.Fatal(err)
		}
		step, review, err := AdvanceFactory(step, obs, now.Add(2*time.Second))
		if err != nil || review == nil || review.Kind != "review" || review.WorkerRole != "reviewer" {
			t.Fatalf("review after the stale failure: e=%+v err=%v", review, err)
		}
		step, err = CompleteFactoryEffect(step, review.ID, FactoryOutcome{EffectID: review.ID, Confirmed: true, Report: &FactoryReport{OperationID: review.ID, Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head", Findings: []ReviewFinding{}}}, now.Add(3*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		step, park, err := AdvanceFactory(step, obs, now.Add(4*time.Second))
		if err != nil || park == nil || park.Kind != "park" || park.WorkerRole != "reviewer" {
			t.Fatalf("reviewer park after the stale failure: e=%+v err=%v", park, err)
		}
		step, err = CompleteFactoryEffect(step, park.ID, FactoryOutcome{EffectID: park.ID, Confirmed: true}, now.Add(5*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		if _, confirm, err := AdvanceFactory(step, obs, now.Add(6*time.Second)); err != nil || confirm == nil || confirm.Kind != "freshrun" {
			t.Fatalf("stale-base confirmation = %+v err=%v, want a freshrun step", confirm, err)
		}
	})

	t.Run("unavailable confirmation does not take direct CI repair", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			runBase string
		}{
			{name: "stale run base", runBase: "old-main"},
			{name: "current run base", runBase: "main-tip"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				i, published := directCIRepairItem(t)
				// The check's confirmation is still owed: no re-run record
				// exists on the round, and the forge offers neither a re-run
				// nor a fresh run, so confirmation is unavailable, which is
				// not "not owed".
				i.Rounds[0].Reruns = nil
				obs := directCIRepairObservation(t, i)
				now := published.Add(time.Minute)
				check := directCIRepairCheck(t)
				check.RunBase = tc.runBase
				obs.CI = &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{check}}
				obs.TargetChecked = true
				obs.TargetCheckHead = "main-tip"
				got, e, err := AdvanceFactory(i, obs, now)
				if err != nil || e == nil {
					t.Fatalf("unavailable confirmation: e=%+v err=%v", e, err)
				}
				if e.Kind != "spawn" || e.WorkerRole != "reviewer" || e.DirectCIRepair != nil {
					t.Fatalf("unavailable confirmation derived %+v, want the existing reviewer path", e)
				}
				if directCIRepairEffectHasPayload(got, "implement") || directCIRepairEffectHasPayload(got, "resume") || directCIRepairEffectHasPayload(got, "spawn") {
					t.Fatalf("unavailable confirmation took direct CI repair: %+v", got.Effects)
				}
			})
		}
	})
}
