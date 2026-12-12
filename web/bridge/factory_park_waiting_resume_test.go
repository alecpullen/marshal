package bridge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// stoppedAfterResumeItem constructs a stored item whose implementer just
// resumed after a review park and stopped on decisionKind (`no_progress`,
// `not_converging`, or `exhausted`), with the implementer worker still live.
func stoppedAfterResumeItem(t *testing.T, s *FactoryStore, decisionKind string, now time.Time) (FactoryItem, FactoryPR, FactoryCI) {
	t.Helper()
	req := factoryReq()
	req.RequestID = "req-" + decisionKind
	req.Config.TargetBranch = "main"
	req.Config.MaxRounds = 3
	created, err := s.Create(req, now.Add(-3*time.Hour))
	if err != nil {
		t.Fatalf("create %s: %v", decisionKind, err)
	}

	var pr FactoryPR
	var ci FactoryCI
	item, err := s.Update(created.ID, "shape-"+decisionKind, created.Version, json.RawMessage(`{"shape":"`+decisionKind+`"}`), func(dst *FactoryItem) error {
		branch := "marshal/factory/" + created.ID
		w := FactoryWorker{AgentID: "impl-1", SessionID: "sess-1", Role: "implementer", SpawnEffectID: "spawn-1"}
		a := FactoryApproval{
			Revision:   1,
			Plan:       req.Plan,
			Spec:       req.Spec,
			PlanHash:   FactoryPlanHash(req.Plan, req.Spec),
			Config:     req.Config,
			ApprovedAt: now.Add(-3 * time.Hour),
		}
		dst.Approvals = []FactoryApproval{a}
		dst.State = "needs_input"
		dst.Branch = branch
		dst.BaseSHA = "base"
		dst.Workers = []FactoryWorker{w}

		finding := ReviewFinding{Title: "the API is still broken", Severity: "blocking", Path: "api.go"}
		switch decisionKind {
		case "no_progress":
			dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5, At: now.Add(-3 * time.Hour)}}
			ci = FactoryCI{HeadSHA: "head-2", Complete: true}
			pr = FactoryPR{Number: 1, HeadRef: branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "head-2", BaseSHA: "base"}
			dst.Rounds = []FactoryRound{
				{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1", TreeSHA: "same-tree", StartedAt: now.Add(-2 * time.Hour), FinishedAt: now.Add(-90 * time.Minute),
					Review: &FactoryReport{Outcome: "complete", HeadSHA: "head-1", BaseSHA: "base", InputsAccessible: true, Findings: []ReviewFinding{finding}}},
				{Number: 2, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-2", TreeSHA: "same-tree", StartedAt: now.Add(-90 * time.Minute), FinishedAt: now.Add(-time.Hour),
					Review: &FactoryReport{Outcome: "complete", HeadSHA: "head-2", BaseSHA: "base", InputsAccessible: true, Findings: []ReviewFinding{finding}},
					CI:     &ci},
			}
		case "not_converging":
			dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5, At: now.Add(-3 * time.Hour)}}
			ci = FactoryCI{HeadSHA: "head-3", Complete: true}
			pr = FactoryPR{Number: 1, HeadRef: branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "head-3", BaseSHA: "base"}
			dst.Rounds = []FactoryRound{
				{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1", TreeSHA: "tree-1", StartedAt: now.Add(-150 * time.Minute), FinishedAt: now.Add(-120 * time.Minute),
					Review: &FactoryReport{Outcome: "complete", HeadSHA: "head-1", BaseSHA: "base", InputsAccessible: true, Findings: []ReviewFinding{finding}}},
				{Number: 2, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-2", TreeSHA: "tree-2", StartedAt: now.Add(-120 * time.Minute), FinishedAt: now.Add(-90 * time.Minute),
					Review: &FactoryReport{Outcome: "complete", HeadSHA: "head-2", BaseSHA: "base", InputsAccessible: true, Findings: []ReviewFinding{finding}}},
				{Number: 3, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-3", TreeSHA: "tree-3", StartedAt: now.Add(-90 * time.Minute), FinishedAt: now.Add(-time.Hour),
					Review: &FactoryReport{Outcome: "complete", HeadSHA: "head-3", BaseSHA: "base", InputsAccessible: true, Findings: []ReviewFinding{finding}},
					CI:     &ci},
			}
		case "exhausted":
			dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 2, At: now.Add(-3 * time.Hour)}}
			ci = FactoryCI{HeadSHA: "head-2", Complete: true}
			pr = FactoryPR{Number: 1, HeadRef: branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "head-2", BaseSHA: "base"}
			dst.Rounds = []FactoryRound{
				{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1", TreeSHA: "tree-1", StartedAt: now.Add(-2 * time.Hour), FinishedAt: now.Add(-90 * time.Minute),
					Review: &FactoryReport{Outcome: "complete", HeadSHA: "head-1", BaseSHA: "base", InputsAccessible: true, Findings: []ReviewFinding{finding, finding}}},
				{Number: 2, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-2", TreeSHA: "tree-2", StartedAt: now.Add(-90 * time.Minute), FinishedAt: now.Add(-time.Hour),
					Review: &FactoryReport{Outcome: "complete", HeadSHA: "head-2", BaseSHA: "base", InputsAccessible: true, Findings: []ReviewFinding{finding}},
					CI:     &ci},
			}
		default:
			t.Fatalf("unexpected decision kind %q", decisionKind)
		}

		dst.PRs = []FactoryPR{pr}
		dst.Effects = []FactoryEffect{
			{ID: "spawn-1", Kind: "spawn", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "spawn-1", Confirmed: true, Worker: &w}},
			{ID: "resume-1", Kind: "resume", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &w, Outcome: &FactoryOutcome{EffectID: "resume-1", Confirmed: true}},
		}
		dst.Decision = &FactoryDecision{
			ID:        "decision-1",
			Kind:      decisionKind,
			Reason:    "stopped on " + decisionKind,
			CreatedAt: now.Add(-time.Minute),
		}
		return nil
	}, now)
	if err != nil {
		t.Fatalf("shape %s: %v", decisionKind, err)
	}
	return item, pr, ci
}

// TestFactoryParkWaitingRecordsResumeToForRoundStops proves parkWaiting
// records ResumeTo: "implement" (never "") when an item stops with
// no_progress, exhausted, or not_converging while its implementer is live, and
// that retrying with rounds resumes the implementer into the next implement
// round instead of spawning a reviewer.
func TestFactoryParkWaitingRecordsResumeToForRoundStops(t *testing.T) {
	for _, kind := range []string{"no_progress", "not_converging", "exhausted"} {
		t.Run(kind, func(t *testing.T) {
			now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
			s, err := OpenFactoryStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()

			item, pr, ci := stoppedAfterResumeItem(t, s, kind, now)
			wantNextRound := len(item.Rounds) + 1

			// Even if the controller clock equals the round's FinishedAt,
			// factoryResumeTo must simulate the retry grant after FinishedAt
			// and derive "implement".
			finished := item.Rounds[len(item.Rounds)-1].FinishedAt
			if got := factoryResumeTo(item, finished); got != "implement" {
				t.Fatalf("factoryResumeTo at FinishedAt = %q, want %q", got, "implement")
			}

			f := &waitingParkEffects{
				store: s,
				observation: FactoryObservation{
					BaseSHA:         "base",
					PR:              &pr,
					CI:              &ci,
					RuntimeKnown:    true,
					TurnIdle:        true,
					ActiveWorkKnown: true,
					WorkIdle:        true,
				},
			}
			gate := newEffectGate()
			f.gates = map[string]*effectGate{"implement": gate}
			defer close(gate.release)

			clock := now
			c := NewFactoryController(s, f, func() time.Time { return clock })
			c.admitAfterRecovery()

			// Tick 1: parkWaiting parks the live implementer and records ResumeTo: "implement".
			if err := c.tick(context.Background()); err != nil {
				t.Fatal(err)
			}
			parked, err := s.Get(item.ID)
			if err != nil {
				t.Fatal(err)
			}
			last := parked.Effects[len(parked.Effects)-1]
			if last.Kind != "park" || last.Status != "completed" {
				t.Fatalf("last effect = %+v, want completed park", last)
			}
			if last.ResumeTo != "implement" {
				t.Fatalf("park.ResumeTo = %q, want %q", last.ResumeTo, "implement")
			}
			if len(parked.Workers) != 1 || !parked.Workers[0].Parked {
				t.Fatalf("implementer was not parked: %+v", parked.Workers)
			}
			if got := factoryResumeTo(parked, clock); got != "resume" {
				t.Fatalf("factoryResumeTo(parked) = %q, want %q", got, "resume")
			}
			api := &factoryAPI{store: s, controller: c}
			st := api.Statuses(context.Background()).Statuses[item.ID]
			if st.Next != "resume" {
				t.Fatalf("status.Next = %q, want %q", st.Next, "resume")
			}

			// Retry with +1 round, then advance: must derive resume -> implement (never spawn reviewer).
			clock = clock.Add(time.Minute)
			retried, err := c.Command(context.Background(), item.ID, FactoryCommand{
				RequestID:        "retry-1",
				ExpectedVersion:  parked.Version,
				Kind:             "retry",
				DecisionID:       parked.Decision.ID,
				Reason:           "grant another round",
				AdditionalRounds: 1,
			})
			if err != nil {
				t.Fatalf("retry command: %v", err)
			}
			if retried.Decision != nil {
				t.Fatalf("retry left decision in place: %+v", retried.Decision)
			}

			for pass := 0; pass < 2; pass++ {
				clock = clock.Add(time.Second)
				if err := c.tick(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			gate.awaitEntered(t, 1, "the resumed implement round")

			if got, want := f.kinds(), []string{"park", "resume", "implement"}; strings.Join(got, ",") != strings.Join(want, ",") {
				t.Fatalf("executed effects = %v, want %v", got, want)
			}
			resumed, err := s.Get(item.ID)
			if err != nil {
				t.Fatal(err)
			}
			last = resumed.Effects[len(resumed.Effects)-1]
			if last.Kind != "implement" || last.Round != wantNextRound {
				t.Fatalf("final derived effect = %+v, want implement round %d", last, wantNextRound)
			}
		})
	}
}

// legacyF39D55Item builds the already-stuck journal shape from F39D55:
// implementer was parked by parkWaiting with ResumeTo: "" after a complete
// round 4 review and passed CI, with a parked_waiting history event and a
// no_progress decision.
func legacyF39D55Item(t *testing.T, s *FactoryStore, findings []ReviewFinding, now time.Time) (FactoryItem, FactoryPR, FactoryCI) {
	t.Helper()
	req := factoryReq()
	req.RequestID = "req-legacy"
	req.Config.TargetBranch = "main"
	req.Config.MaxRounds = 5
	created, err := s.Create(req, now.Add(-5*time.Hour))
	if err != nil {
		t.Fatal(err)
	}

	var pr FactoryPR
	var ci FactoryCI
	item, err := s.Update(created.ID, "shape-legacy", created.Version, json.RawMessage(`{"legacy":"F39D55"}`), func(dst *FactoryItem) error {
		branch := "marshal/factory/" + created.ID
		w := FactoryWorker{AgentID: "impl-1", SessionID: "sess-1", Role: "implementer", SpawnEffectID: "spawn-1", Parked: true}
		dst.Approvals = []FactoryApproval{{
			Revision:   1,
			Plan:       req.Plan,
			Spec:       req.Spec,
			PlanHash:   FactoryPlanHash(req.Plan, req.Spec),
			Config:     req.Config,
			ApprovedAt: now.Add(-5 * time.Hour),
		}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5, At: now.Add(-5 * time.Hour)}}
		dst.State = "needs_input"
		dst.Branch = branch
		dst.BaseSHA = "base"
		dst.Workers = []FactoryWorker{w}
		ci = FactoryCI{HeadSHA: "head-4", Complete: true}
		pr = FactoryPR{Number: 42, HeadRef: branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "head-4", BaseSHA: "base"}
		dst.PRs = []FactoryPR{pr}
		dst.Rounds = []FactoryRound{
			{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1", TreeSHA: "tree-1", StartedAt: now.Add(-4 * time.Hour), FinishedAt: now.Add(-210 * time.Minute)},
			{Number: 2, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-2", TreeSHA: "tree-2", StartedAt: now.Add(-210 * time.Minute), FinishedAt: now.Add(-150 * time.Minute)},
			{Number: 3, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-3", TreeSHA: "same-tree", StartedAt: now.Add(-150 * time.Minute), FinishedAt: now.Add(-90 * time.Minute),
				Review: &FactoryReport{Outcome: "complete", HeadSHA: "head-3", BaseSHA: "base", InputsAccessible: true, Findings: findings}},
			{Number: 4, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-4", TreeSHA: "same-tree", StartedAt: now.Add(-90 * time.Minute), FinishedAt: now.Add(-30 * time.Minute),
				Review: &FactoryReport{Outcome: "complete", HeadSHA: "head-4", BaseSHA: "base", InputsAccessible: true, Findings: findings},
				CI:     &ci},
		}
		dst.Effects = []FactoryEffect{
			{ID: "spawn-1", Kind: "spawn", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "spawn-1", Confirmed: true, Worker: &w}},
			{ID: "resume-1", Kind: "resume", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &w, Outcome: &FactoryOutcome{EffectID: "resume-1", Confirmed: true}},
			{ID: "park-1", Kind: "park", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &w, ResumeTo: "", Outcome: &FactoryOutcome{EffectID: "park-1", Confirmed: true}},
		}
		dst.History = []FactoryEvent{
			{At: now.Add(-10 * time.Minute), Kind: "no_progress", Message: "repair did not change the tracked tree"},
			{At: now.Add(-5 * time.Minute), Kind: "parked_waiting", EffectID: "park-1", Message: ""},
		}
		dst.Decision = &FactoryDecision{
			ID:        "decision-1",
			Kind:      "no_progress",
			Reason:    "repair did not change the tracked tree",
			CreatedAt: now.Add(-10 * time.Minute),
		}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return item, pr, ci
}

// TestFactoryLegacyParkedWaitingWithoutResumeToRetriesToImplement proves an
// already-stuck journal on disk (F39D55 shape: last = park (implementer,
// ResumeTo: "") with parked_waiting, round 4 reviewed and CI passed,
// no_progress decision):
//   - never reports "spawn" from factoryResumeTo;
//   - rejects a zero-round retry and, on a +1 round retry, derives resume
//     implementer -> implement round 5 (never spawn reviewer).
func TestFactoryLegacyParkedWaitingWithoutResumeToRetriesToImplement(t *testing.T) {
	now := time.Date(2026, 12, 12, 11, 0, 0, 0, time.UTC)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	blocking := []ReviewFinding{{Title: "missing validation", Severity: "blocking", Path: "handler.go"}}
	item, pr, ci := legacyF39D55Item(t, s, blocking, now)

	if got := factoryResumeTo(item, now); got == "spawn" || got != "resume" {
		t.Fatalf("factoryResumeTo(legacy) = %q, want %q (never spawn)", got, "resume")
	}

	f := &waitingParkEffects{
		store: s,
		observation: FactoryObservation{
			BaseSHA:         "base",
			PR:              &pr,
			CI:              &ci,
			RuntimeKnown:    true,
			TurnIdle:        true,
			ActiveWorkKnown: true,
			WorkIdle:        true,
		},
	}
	gate := newEffectGate()
	f.gates = map[string]*effectGate{"implement": gate}
	defer close(gate.release)

	clock := now
	c := NewFactoryController(s, f, func() time.Time { return clock })
	c.admitAfterRecovery()

	api := &factoryAPI{store: s, controller: c}
	st := api.Statuses(context.Background()).Statuses[item.ID]
	if st.Next != "resume" || !st.RetryNeedsRounds {
		t.Fatalf("status = %+v, want Next=resume RetryNeedsRounds=true", st)
	}

	// Zero-round retry must be refused on no_progress.
	if _, err := c.Command(context.Background(), item.ID, FactoryCommand{
		RequestID:       "retry-0",
		ExpectedVersion: item.Version,
		Kind:            "retry",
		DecisionID:      "decision-1",
		Reason:          "no rounds granted",
	}); err == nil {
		t.Fatal("zero-round retry on legacy no_progress item was accepted, want refusal")
	}

	// Retry with +1 round: must derive resume implementer -> implement round 5.
	retried, err := c.Command(context.Background(), item.ID, FactoryCommand{
		RequestID:        "retry-1",
		ExpectedVersion:  item.Version,
		Kind:             "retry",
		DecisionID:       "decision-1",
		Reason:           "try a different fix",
		AdditionalRounds: 1,
	})
	if err != nil {
		t.Fatalf("retry command: %v", err)
	}
	if retried.Decision != nil {
		t.Fatalf("decision survived retry: %+v", retried.Decision)
	}

	for pass := 0; pass < 2; pass++ {
		clock = clock.Add(time.Second)
		if err := c.tick(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	gate.awaitEntered(t, 1, "round 5 implement after legacy parked_waiting retry")

	if got, want := f.kinds(), []string{"resume", "implement"}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("executed effects = %v, want %v", got, want)
	}
	resumed, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := resumed.Effects[len(resumed.Effects)-1]
	if last.Kind != "implement" || last.Round != 5 {
		t.Fatalf("final derived effect = %+v, want implement round 5", last)
	}
}

// TestFactoryLegacyParkedWaitingWithoutResumeToAcceptsToSetReady proves that
// clicking "Accept and mark ready" on an already-stuck F39D55-shaped item with
// non-blocking (should-fix) findings transitions directly to set_ready rather
// than spawning another reviewer.
func TestFactoryLegacyParkedWaitingWithoutResumeToAcceptsToSetReady(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	nonBlocking := []ReviewFinding{{Title: "narrow the helper", Severity: "should-fix", Path: "helper.go"}}
	item, pr, ci := legacyF39D55Item(t, s, nonBlocking, now)

	f := &waitingParkEffects{
		store: s,
		observation: FactoryObservation{
			BaseSHA:         "base",
			PR:              &pr,
			CI:              &ci,
			RuntimeKnown:    true,
			TurnIdle:        true,
			ActiveWorkKnown: true,
			WorkIdle:        true,
		},
	}
	c := NewFactoryController(s, f, func() time.Time { return now })
	c.admitAfterRecovery()

	accepted, err := c.Command(context.Background(), item.ID, FactoryCommand{
		RequestID:       "accept-1",
		ExpectedVersion: item.Version,
		Kind:            "accept",
		DecisionID:      "decision-1",
		Reason:          "ship with the known should-fix finding",
	})
	if err != nil {
		t.Fatalf("accept command: %v", err)
	}
	if accepted.Decision != nil || accepted.Rounds[3].Acceptance == nil {
		t.Fatalf("acceptance did not settle decision or record acceptance: %+v", accepted)
	}

	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, want := f.kinds(), []string{"set_ready"}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("executed effects = %v, want %v", got, want)
	}
	after, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := after.Effects[len(after.Effects)-1]
	if last.Kind != "set_ready" || last.WorkerRole != "" {
		t.Fatalf("derived effect = %+v, want set_ready", last)
	}
}
