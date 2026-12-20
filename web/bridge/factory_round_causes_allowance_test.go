package bridge

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// TestFactoryRoundRecordsItsCauses proves design D1's first half: a round keeps
// the causes it was opened for, from the same derivation its prompt is built
// from, so the journal says why every round exists.
func TestFactoryRoundRecordsItsCauses(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)

	t.Run("a first round is the work itself", func(t *testing.T) {
		i := loopItem()
		i.State = "implementing"
		e := factoryNext(&i, "implement", "implementer", 1, now)
		_ = e
		if len(i.Rounds) != 1 {
			t.Fatalf("rounds = %+v, want the one the implement opened", i.Rounds)
		}
		if got := i.Rounds[0].Causes; len(got) != 1 || got[0] != contract.FactoryRoundCauseFirst {
			t.Fatalf("causes = %v, want exactly %q", got, contract.FactoryRoundCauseFirst)
		}
	})

	t.Run("a repair round names the findings it answers", func(t *testing.T) {
		i := loopItem()
		i.State = "repairing"
		i.Rounds = []FactoryRound{{
			Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", TreeSHA: "tree",
			Review: &FactoryReport{Outcome: "complete", HeadSHA: "head", Findings: []ReviewFinding{
				{Title: "the gate is broken", Severity: "blocking", Path: "web/bridge/factory_gate.go", Line: 7},
			}},
			CI: &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				{Key: FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 1}, Conclusion: "failure", LogTail: "compile failed"},
			}},
		}}
		i.Effects = []FactoryEffect{{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1}}
		e := factoryNext(&i, "implement", "implementer", 2, now)
		_ = e
		got := i.Rounds[len(i.Rounds)-1].Causes
		for _, want := range []string{contract.FactoryRoundCauseCI, contract.FactoryRoundCauseReview} {
			if !factoryCausesContain(got, want) {
				t.Fatalf("causes = %v, want it to name %q", got, want)
			}
		}
	})
}

// TestFactoryRoundRecordsEveryCauseItHas is design D1's several-causes case: a
// round that answers a conflict and a hand-back at once records both, and a
// merge it also owes is named beside them.
func TestFactoryRoundRecordsEveryCauseItHas(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	// owedConflictItem keeps the resume effect that names the target the owed
	// merge stands on, so the round's own evidence stays in the journal.
	i := owedConflictItem("0123abcd")
	i.State = "repairing"
	i.Rounds[0].ApprovalRevision = 1
	i.Rounds[0].Implementation = &FactoryReport{Outcome: "partial", Summary: "half the plan", Remaining: []string{"the second half"}}

	e := factoryNext(&i, "implement", "implementer", 2, now)
	_ = e
	got := i.Rounds[len(i.Rounds)-1].Causes
	for _, want := range []string{contract.FactoryRoundCauseConflict, contract.FactoryRoundCauseContinuation} {
		if !factoryCausesContain(got, want) {
			t.Fatalf("causes = %v, want it to name %q", got, want)
		}
	}
}

// TestFactoryOnlyRepairsSpendTheAllowance proves design D1's other half: the
// allowance pays for repairs, and a round whose only causes are a merge, a
// question or a resume is free.
func TestFactoryOnlyRepairsSpendTheAllowance(t *testing.T) {
	for _, tc := range []struct {
		name   string
		causes []string
		spends bool
	}{
		{"first", []string{contract.FactoryRoundCauseFirst}, true},
		{"ci", []string{contract.FactoryRoundCauseCI}, true},
		{"review", []string{contract.FactoryRoundCauseReview}, true},
		{"continuation", []string{contract.FactoryRoundCauseContinuation}, true},
		{"conflict", []string{contract.FactoryRoundCauseConflict}, false},
		{"question", []string{contract.FactoryRoundCauseQuestion}, false},
		{"resume", []string{contract.FactoryRoundCauseResume}, false},
		{"conflict and question", []string{contract.FactoryRoundCauseConflict, contract.FactoryRoundCauseQuestion}, false},
		// A repair rides with whatever else the round owes, so any repair cause
		// makes the round spend.
		{"conflict and review", []string{contract.FactoryRoundCauseConflict, contract.FactoryRoundCauseReview}, true},
		// A round journalled before causes existed has none, and counts as it
		// always did.
		{"no causes", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := factoryRoundSpends(tc.causes); got != tc.spends {
				t.Fatalf("factoryRoundSpends(%v) = %v, want %v", tc.causes, got, tc.spends)
			}
		})
	}
}

// TestFactoryAllowanceStopsAtTheSixthRepair proves the new count: five repair
// rounds and any number of free ones stop exhausted at the sixth repair and
// not earlier, and a journal written before causes existed still counts every
// round it holds.
func TestFactoryAllowanceStopsAtTheSixthRepair(t *testing.T) {
	base := func(rounds []FactoryRound) FactoryItem {
		i := loopItem()
		i.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		i.Rounds = rounds
		i.State = "repairing"
		return i
	}
	repair := func(n int) FactoryRound {
		return FactoryRound{Number: n, ApprovalRevision: 1, Causes: []string{contract.FactoryRoundCauseReview}}
	}
	free := func(n int, cause string) FactoryRound {
		return FactoryRound{Number: n, ApprovalRevision: 1, Causes: []string{cause}}
	}

	t.Run("five repairs and free rounds stop at the sixth repair", func(t *testing.T) {
		i := base([]FactoryRound{
			{Number: 1, ApprovalRevision: 1, Causes: []string{contract.FactoryRoundCauseFirst}},
			repair(2), free(3, contract.FactoryRoundCauseConflict),
			repair(4), free(5, contract.FactoryRoundCauseQuestion),
			repair(6), repair(7), free(8, contract.FactoryRoundCauseResume),
			repair(9),
		})
		if got := factoryRepairRounds(i); got != 6 {
			t.Fatalf("repair rounds = %d, want 6", got)
		}
		if !factoryRoundOpensRepair(i, 10, len(i.Effects)) {
			t.Fatal("the round this pass would open is not a repair, so the test proves nothing")
		}
		if factoryRepairRounds(i)+1 <= factoryAllowance(i) {
			t.Fatal("the sixth repair did not exceed the allowance")
		}
	})

	t.Run("four repairs and any number of free rounds do not", func(t *testing.T) {
		i := base([]FactoryRound{
			{Number: 1, ApprovalRevision: 1, Causes: []string{contract.FactoryRoundCauseFirst}},
			free(2, contract.FactoryRoundCauseConflict),
			repair(3), free(4, contract.FactoryRoundCauseQuestion),
			repair(5), free(6, contract.FactoryRoundCauseConflict),
			repair(7), free(8, contract.FactoryRoundCauseResume),
		})
		if got := factoryRepairRounds(i); got != 4 {
			t.Fatalf("repair rounds = %d, want 4", got)
		}
		if factoryRepairRounds(i)+1 > factoryAllowance(i) {
			t.Fatal("a fifth repair was counted as beyond five allowed")
		}
	})

	t.Run("a journal with no causes counts every round", func(t *testing.T) {
		i := base([]FactoryRound{
			{Number: 1}, {Number: 2}, {Number: 3}, {Number: 4}, {Number: 5},
		})
		if got := factoryRepairRounds(i); got != 5 {
			t.Fatalf("repair rounds = %d, want all five counted as today", got)
		}
	})
}

// TestFactoryNextRoundAndRetryAgreeOnTheCount proves the status helpers count
// the way the derivation does: a free round is admitted after the allowance is
// spent, and a repair is the one that asks for a grant.
func TestFactoryNextRoundAndRetryAgreeOnTheCount(t *testing.T) {
	i := loopItem()
	i.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
	i.Rounds = []FactoryRound{
		{Number: 1, ApprovalRevision: 1, Causes: []string{contract.FactoryRoundCauseFirst}},
		{Number: 2, ApprovalRevision: 1, Causes: []string{contract.FactoryRoundCauseReview}},
		{Number: 3, ApprovalRevision: 1, Causes: []string{contract.FactoryRoundCauseReview}},
		{Number: 4, ApprovalRevision: 1, Causes: []string{contract.FactoryRoundCauseConflict}},
		{Number: 5, ApprovalRevision: 1, Causes: []string{contract.FactoryRoundCauseReview}},
	}
	if got := factoryRepairRounds(i); got != 4 {
		t.Fatalf("repair rounds = %d, want 4", got)
	}
	// Round 6 is a repair beyond the four spent against five allowed only once
	// the count reaches five, so a fifth repair is still allowed.
	if factoryRetryNeedsRounds(i, "implement") {
		t.Fatal("a repair within the allowance asked for a grant")
	}
	spent := i
	spent.Rounds = append(spent.Rounds, FactoryRound{Number: 6, ApprovalRevision: 1, Causes: []string{contract.FactoryRoundCauseReview}})
	if !factoryRetryNeedsRounds(spent, "implement") {
		t.Fatal("the sixth repair did not ask for a grant")
	}
	// A merge alone never asks, however many rounds the journal holds.
	free := spent
	free.Rounds = append(free.Rounds, FactoryRound{Number: 7, ApprovalRevision: 1, Causes: []string{contract.FactoryRoundCauseConflict}})
	if got := factoryNextRound(free, "implement"); got != 8 {
		t.Fatalf("next round = %d, want the round number 8", got)
	}
}

// TestFactoryFreeResumesAreBounded proves design D2's bound: a round resumed
// three times without publishing anything raises the item's repeated-failure
// decision instead of being resumed again.
func TestFactoryFreeResumesAreBounded(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	interrupted := func(id string) FactoryEffect {
		return FactoryEffect{ID: id, Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
			Outcome: &FactoryOutcome{EffectID: id, Error: "the worker's process died mid-turn: " + id, Confirmed: true}}
	}

	t.Run("two resumes are allowed", func(t *testing.T) {
		i := loopItem()
		i.State = "repairing"
		i.Workers = []FactoryWorker{{AgentID: "impl", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn"}}
		i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "op1", BaseSHA: "base"}}
		i.Effects = []FactoryEffect{interrupted("op1"), interrupted("op2"), interrupted("op3")}
		next, e, err := AdvanceFactory(i, FactoryObservation{}, now)
		if err != nil || e == nil || e.Kind != "implement" || e.Round != 1 {
			t.Fatalf("derived %+v (decision %+v) err=%v, want the resumed implement of round 1", e, next.Decision, err)
		}
		if next.Decision != nil {
			t.Fatalf("two resumes raised %+v", next.Decision)
		}
	})

	t.Run("three resumes ask the person", func(t *testing.T) {
		i := loopItem()
		i.State = "repairing"
		i.Workers = []FactoryWorker{{AgentID: "impl", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn"}}
		i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "op1", BaseSHA: "base"}}
		i.Effects = []FactoryEffect{interrupted("op1"), interrupted("op2"), interrupted("op3"), interrupted("op4")}
		next, e, err := AdvanceFactory(i, FactoryObservation{}, now)
		if err != nil {
			t.Fatal(err)
		}
		if e != nil {
			t.Fatalf("a third resume was dispatched: %+v", e)
		}
		if next.Decision == nil || next.Decision.Kind != factoryDecisionRepeatedFailure {
			t.Fatalf("decision = %+v, want the item's repeated-failure decision", next.Decision)
		}
		if !strings.Contains(next.Decision.Reason, "resumed 3 times") {
			t.Fatalf("the decision does not say what the round kept doing: %q", next.Decision.Reason)
		}
		if len(next.Rounds) != 1 {
			t.Fatalf("the stop opened a round of its own: %+v", next.Rounds)
		}
	})
}

// TestFactoryConfirmedStopRetrySpendsNothing proves design D2's recovery case:
// the decision a confirmed stop raises no longer claims the retry needs an
// allowance, and the retry it offers continues the round the stopped worker held.
func TestFactoryConfirmedStopRetrySpendsNothing(t *testing.T) {
	if strings.Contains(strings.ToLower(factoryWorkerStoppedReason), "allowance") {
		t.Fatalf("the confirmed stop still asks for an allowance: %q", factoryWorkerStoppedReason)
	}
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	i := loopItem()
	i.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 1}}
	i.State = "needs_input"
	i.Workers = []FactoryWorker{{AgentID: "impl", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn", Parked: true}}
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "op1", BaseSHA: "base"}}
	i.Effects = []FactoryEffect{
		{ID: "op1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
			Outcome: &FactoryOutcome{EffectID: "op1", Error: "operator attested previous worker stopped: impl; the process was taken", Confirmed: false}},
	}
	i.Decision = &FactoryDecision{ID: "decision-1", Kind: "worker_failed", Reason: factoryWorkerStoppedReason}
	if factoryRetryNeedsRounds(i, "implement") {
		t.Fatal("the retry of a confirmed stop asked for an allowance it does not spend")
	}
	next, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if e != nil || next.Decision == nil || next.Decision.Kind != "worker_failed" {
		t.Fatalf("derived %+v decision=%+v, want the item still stopped for the person", e, next.Decision)
	}
}

// TestFactoryContinuingRoundRecordsItsCause proves that design D1's record is
// kept for the very shapes D2 creates: a question the person answered and an
// implement a restart, a recovery or a confirmed stop interrupted continue the
// round they are already in, so nothing is appended for them — the round's
// causes are re-derived and merged in when the continuing turn is journalled,
// or the journal never says the two causes this plan exists to record.
func TestFactoryContinuingRoundRecordsItsCause(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)

	t.Run("an answered question", func(t *testing.T) {
		i := loopItem()
		i.State = "needs_input"
		i.Workers = []FactoryWorker{{AgentID: "impl", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn"}}
		i.Rounds = []FactoryRound{{Number: 2, ApprovalRevision: 1, ImplementEffectID: "op1", BaseSHA: "base",
			Causes: []string{contract.FactoryRoundCauseReview}}}
		i.Effects = []FactoryEffect{{ID: "op1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 2, ApprovalRevision: 1,
			Outcome: &FactoryOutcome{EffectID: "op1", Report: &FactoryReport{Outcome: "needs_input", Question: "which layout?"}}}}
		i.History = []FactoryEvent{{At: now, Kind: factoryAnswerKind, EffectID: "op1", Message: "the first one"}}
		next, e, err := AdvanceFactory(i, FactoryObservation{}, now)
		if err != nil || e == nil || e.Kind != "implement" || e.Round != 2 {
			t.Fatalf("derived %+v err=%v, want the answered question's own round", e, err)
		}
		if len(next.Rounds) != 1 {
			t.Fatalf("the answer opened a round: %+v", next.Rounds)
		}
		got := next.Rounds[0].Causes
		for _, want := range []string{contract.FactoryRoundCauseQuestion, contract.FactoryRoundCauseReview} {
			if !factoryCausesContain(got, want) {
				t.Fatalf("causes = %v, want it to name %q and keep what the round already had", got, want)
			}
		}
	})

	t.Run("an interrupted implement", func(t *testing.T) {
		i := loopItem()
		i.State = "repairing"
		i.Workers = []FactoryWorker{{AgentID: "impl", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn"}}
		i.Rounds = []FactoryRound{{Number: 2, ApprovalRevision: 1, ImplementEffectID: "op1", BaseSHA: "base",
			Causes: []string{contract.FactoryRoundCauseCI}}}
		i.Effects = []FactoryEffect{{ID: "op1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 2, ApprovalRevision: 1,
			Outcome: &FactoryOutcome{EffectID: "op1", Error: "the worker's process died mid-turn", Confirmed: true}}}
		next, e, err := AdvanceFactory(i, FactoryObservation{}, now)
		if err != nil || e == nil || e.Kind != "implement" || e.Round != 2 {
			t.Fatalf("derived %+v err=%v, want the interrupted turn's own round", e, err)
		}
		if len(next.Rounds) != 1 {
			t.Fatalf("the interruption opened a round: %+v", next.Rounds)
		}
		got := next.Rounds[0].Causes
		for _, want := range []string{contract.FactoryRoundCauseResume, contract.FactoryRoundCauseCI} {
			if !factoryCausesContain(got, want) {
				t.Fatalf("causes = %v, want it to name %q and keep what the round already had", got, want)
			}
		}
	})

	t.Run("the first round keeps first and gains the question", func(t *testing.T) {
		i := loopItem()
		i.State = "needs_input"
		i.Workers = []FactoryWorker{{AgentID: "impl", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn"}}
		i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "op1", BaseSHA: "base",
			Causes: []string{contract.FactoryRoundCauseFirst}}}
		i.Effects = []FactoryEffect{{ID: "op1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
			Outcome: &FactoryOutcome{EffectID: "op1", Report: &FactoryReport{Outcome: "needs_input", Question: "which layout?"}}}}
		i.History = []FactoryEvent{{At: now, Kind: factoryAnswerKind, EffectID: "op1", Message: "the first one"}}
		next, e, err := AdvanceFactory(i, FactoryObservation{}, now)
		if err != nil || e == nil || e.Round != 1 {
			t.Fatalf("derived %+v err=%v, want the first round's own turn", e, err)
		}
		got := next.Rounds[0].Causes
		for _, want := range []string{contract.FactoryRoundCauseFirst, contract.FactoryRoundCauseQuestion} {
			if !factoryCausesContain(got, want) {
				t.Fatalf("causes = %v, want it to name %q as well as %q", got, want, contract.FactoryRoundCauseFirst)
			}
		}
	})

	t.Run("a first implementation still names only first", func(t *testing.T) {
		i := loopItem()
		i.State = "implementing"
		factoryNext(&i, "implement", "implementer", 1, now)
		if got := i.Rounds[0].Causes; len(got) != 1 || got[0] != contract.FactoryRoundCauseFirst {
			t.Fatalf("causes = %v, want exactly %q", got, contract.FactoryRoundCauseFirst)
		}
	})

	t.Run("a pre-push repair keeps the round's opening causes", func(t *testing.T) {
		// A round that published and is then sent back for a failed pre-push
		// check answers evidence that round already holds. Re-deriving its causes
		// would charge that round for the round before it, so the recorded cause
		// stands.
		i := loopItem()
		i.State = "checking"
		i.Workers = []FactoryWorker{{AgentID: "impl", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn"}}
		i.Rounds = []FactoryRound{
			{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1", TreeSHA: "tree",
				Causes: []string{contract.FactoryRoundCauseFirst},
				Review: &FactoryReport{Outcome: "complete", HeadSHA: "head-1", Findings: []ReviewFinding{
					{Title: "the gate is broken", Severity: "blocking", Path: "web/bridge/factory_gate.go", Line: 7},
				}},
				CI: &FactoryCI{HeadSHA: "head-1", Complete: true, Checks: []FactoryCheck{
					{Key: FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 1}, Conclusion: "failure", LogTail: "compile failed"},
				}}},
			{Number: 2, ApprovalRevision: 1, ImplementEffectID: "op2", BaseSHA: "base", HeadSHA: "head-2",
				Causes: []string{contract.FactoryRoundCauseConflict}},
		}
		i.Effects = []FactoryEffect{
			{ID: "op1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
				Outcome: &FactoryOutcome{EffectID: "op1", Report: &FactoryReport{Outcome: "complete"}}},
			{ID: "op2", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 2, ApprovalRevision: 1,
				Outcome: &FactoryOutcome{EffectID: "op2", Report: &FactoryReport{Outcome: "complete"}}},
		}
		i = prepushFailedPublish(i, "publish-2")
		next, e, err := AdvanceFactory(i, FactoryObservation{}, now)
		if err != nil || e == nil || e.Kind != "implement" {
			t.Fatalf("derived %+v err=%v, want the pre-push repair", e, err)
		}
		if got := next.Rounds[len(next.Rounds)-1].Causes; len(got) != 1 || got[0] != contract.FactoryRoundCauseConflict {
			t.Fatalf("causes = %v, want the round's own %q and nothing the round before it owed", got, contract.FactoryRoundCauseConflict)
		}
	})
}

// TestFactoryRequestRepairGrantsOnRepairsNotRounds proves the request-repair
// path counts the way the derivation does: a person asking for a repair of an
// item whose repairs are not spent is not quietly handed another round because
// merges, questions and resumes filled the journal (design D1).
func TestFactoryRequestRepairGrantsOnRepairsNotRounds(t *testing.T) {
	now := time.Now().UTC()
	itemWith := func(t *testing.T, rounds []FactoryRound) (FactoryItem, *FactoryController) {
		t.Helper()
		store, err := OpenFactoryStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		created, err := store.Create(factoryReq(), now)
		if err != nil {
			t.Fatal(err)
		}
		item, err := store.Update(created.ID, "rounds", created.Version, json.RawMessage(`{"rounds":true}`), func(i *FactoryItem) error {
			i.State = "repairing"
			i.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
			i.Rounds = rounds
			return nil
		}, now)
		if err != nil {
			t.Fatal(err)
		}
		return item, NewFactoryController(store, nil, func() time.Time { return now })
	}
	free := func(n int, cause string) FactoryRound {
		return FactoryRound{Number: n, ApprovalRevision: 1, Causes: []string{cause}}
	}

	t.Run("repairs left, merges spent", func(t *testing.T) {
		item, c := itemWith(t, []FactoryRound{
			{Number: 1, ApprovalRevision: 1, Causes: []string{contract.FactoryRoundCauseFirst}},
			{Number: 2, ApprovalRevision: 1, Causes: []string{contract.FactoryRoundCauseReview}},
			free(3, contract.FactoryRoundCauseConflict),
			free(4, contract.FactoryRoundCauseConflict),
			free(5, contract.FactoryRoundCauseConflict),
		})
		saved, granted, err := c.RequestRepair(item.ID, "req-1", "the person asked for a repair")
		if err != nil {
			t.Fatal(err)
		}
		if granted {
			t.Fatalf("requesting a repair granted a round the item's repairs did not need: %+v", saved.Grants)
		}
		if n := len(saved.Grants); n != 2 {
			t.Fatalf("grants = %d, want the initial one and the 0-round reason grant", n)
		}
		if g := saved.Grants[1]; g.ID != "req-1" || g.AdditionalRounds != 0 || g.Reason != "the person asked for a repair" {
			t.Fatalf("the reason grant = %+v, want a 0-round grant carrying the person's reason", g)
		}
	})

	t.Run("repairs spent", func(t *testing.T) {
		item, c := itemWith(t, []FactoryRound{
			{Number: 1, ApprovalRevision: 1, Causes: []string{contract.FactoryRoundCauseFirst}},
			{Number: 2, ApprovalRevision: 1, Causes: []string{contract.FactoryRoundCauseReview}},
			{Number: 3, ApprovalRevision: 1, Causes: []string{contract.FactoryRoundCauseReview}},
			{Number: 4, ApprovalRevision: 1, Causes: []string{contract.FactoryRoundCauseReview}},
			{Number: 5, ApprovalRevision: 1, Causes: []string{contract.FactoryRoundCauseReview}},
			free(6, contract.FactoryRoundCauseConflict),
		})
		saved, granted, err := c.RequestRepair(item.ID, "req-2", "the person asked for a repair")
		if err != nil {
			t.Fatal(err)
		}
		if !granted {
			t.Fatalf("a repair beyond the five allowed was not granted: %+v", saved.Grants)
		}
	})
}

// TestFactoryRetryRoundsNeededCountsRepairs proves the grant a simulated retry
// asks for is counted from the repairs: a journal padded with merges, questions
// and resumes asks for the one repair it needs, not for the raw difference.
func TestFactoryRetryRoundsNeededCountsRepairs(t *testing.T) {
	i := loopItem()
	i.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
	i.Rounds = []FactoryRound{
		{Number: 1, ApprovalRevision: 1, Causes: []string{contract.FactoryRoundCauseFirst}},
		{Number: 2, ApprovalRevision: 1, Causes: []string{contract.FactoryRoundCauseReview}},
		{Number: 3, ApprovalRevision: 1, Causes: []string{contract.FactoryRoundCauseConflict}},
		{Number: 4, ApprovalRevision: 1, Causes: []string{contract.FactoryRoundCauseQuestion}},
		{Number: 5, ApprovalRevision: 1, Causes: []string{contract.FactoryRoundCauseResume}},
		{Number: 6, ApprovalRevision: 1, Causes: []string{contract.FactoryRoundCauseCI}},
	}
	// Three rounds of the six spend, so a retry needs the one repair past the
	// five allowed. Counting rounds would ask for two.
	if got := factoryRetryRoundsNeeded(i); got != 1 {
		t.Fatalf("a retry needs %d rounds, want 1", got)
	}
}

// factoryCausesContain reports whether a round's recorded causes name want.
func factoryCausesContain(causes []string, want string) bool {
	for _, c := range causes {
		if c == want {
			return true
		}
	}
	return false
}
