package bridge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// restartCasualtyEffects is a scripted adapter that names the daemon boot it
// dispatches under, so an item can be shaped as one a restart left mid-step and
// the recovery pass can be run against it end to end.
type restartCasualtyEffects struct {
	store       *FactoryStore
	observation FactoryObservation
	boot        string
	executed    []string
}

func (f *restartCasualtyEffects) FactoryBootID() string { return f.boot }

func (f *restartCasualtyEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	return f.observation, nil
}

func (f *restartCasualtyEffects) Execute(_ context.Context, _ FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	f.executed = append(f.executed, e.Kind)
	return FactoryOutcome{EffectID: e.ID, Confirmed: true}, nil
}

// restartCasualtyItem is an item a daemon restart left mid-step: its newest
// effect was dispatched by the boot named and is now uncertain, the recovery
// pass has asked the person what happened, and the worker's runtime is what
// the caller's observation says it is.
func restartCasualtyItem(t *testing.T, s *FactoryStore, request, boot, kind string) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID = request
	req.Config.TargetBranch = "main"
	created, err := s.Create(req, time.Now())
	if err != nil {
		t.Fatalf("create %s: %v", request, err)
	}
	item, err := s.Update(created.ID, request+"-in-flight", created.Version, json.RawMessage(`{"inFlight":true}`), func(dst *FactoryItem) error {
		a := FactoryApproval{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: time.Now()}
		w := FactoryWorker{AgentID: "implementer", SessionID: "session", Role: "implementer", SpawnEffectID: "spawn"}
		dst.Approvals = []FactoryApproval{a}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.State = "recovering"
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.Workers = []FactoryWorker{w}
		// A round the cut-off turn opened and never finished: dropping it is
		// what "no allowance is spent" means.
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", ImplementEffectID: kind + "-1"}}
		dst.Effects = []FactoryEffect{
			{ID: "spawn", Kind: "spawn", Status: "completed", WorkerRole: "implementer", Outcome: &FactoryOutcome{EffectID: "spawn", Confirmed: true, Worker: &w}},
			{ID: "seed", Kind: "seed", Status: "completed", WorkerRole: "implementer"},
			{ID: kind + "-1", Kind: kind, Status: "uncertain", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, Worker: &w,
				ExpectedBase: "base", ExpectedHead: "head", BootID: boot, CreatedAt: time.Now()},
		}
		dst.Decision = &FactoryDecision{ID: "decision-1", Kind: "recovery", Reason: kind + " outcome or worker ownership unconfirmed", CreatedAt: time.Now()}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatalf("shape %s: %v", request, err)
	}
	return item
}

// restartCasualtyPass runs the recovery pass once over an item a restart left
// mid-step, with the adapter naming the boot that runs now.
func restartCasualtyPass(t *testing.T, request, kind, boot string) FactoryItem {
	t.Helper()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	item := restartCasualtyItem(t, s, request, "boot-1", kind)
	f := &restartCasualtyEffects{store: s, boot: boot, observation: FactoryObservation{AbsentWorkers: []string{"implementer"}}}
	c := NewFactoryController(s, f, time.Now)
	c.admitAfterRecovery()
	if err := c.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// TestFactoryRestartRunsTheReviewAgain: a review changes nothing, so the
// factory's own recovery is simply to run it again for the same head. No
// decision is raised and no round is used.
func TestFactoryRestartRunsTheReviewAgain(t *testing.T) {
	got := restartCasualtyPass(t, "review-rerun", "review", "boot-2")
	if got.Decision != nil {
		t.Fatalf("the review re-run still asks the person: %+v", got.Decision)
	}
	last := got.Effects[len(got.Effects)-1]
	if last.Kind != "review" || last.Status != "prepared" || last.ExpectedHead != "head" {
		t.Fatalf("the review was not prepared again for the same head: %+v", last)
	}
	if got.State != "reviewing" {
		t.Fatalf("state = %q, want the review's own step", got.State)
	}
	assertRestartRecoveryJournal(t, got, last.ID, "boot-2")
}

// TestFactoryRestartAttestsTheImplementer: an implementer's turn is not re-run
// blind. The factory records the worker stopped — the counterpart of a person's
// attestation — under its own journal kind, parks the worker so its saved
// session resumes in the same checkout, drops the round the restart cut off,
// and raises no worker_failed decision and no allowance.
func TestFactoryRestartAttestsTheImplementer(t *testing.T) {
	got := restartCasualtyPass(t, "implement-attest", "implement", "boot-2")
	if got.Decision != nil {
		t.Fatalf("the factory attested the stop and still asked the person: %+v", got.Decision)
	}
	last := got.Effects[len(got.Effects)-1]
	if last.Kind != "implement" || last.Status != "completed" || last.Outcome == nil {
		t.Fatalf("the cut-off implement effect was left %s/%s", last.Kind, last.Status)
	}
	if !strings.HasPrefix(last.Outcome.Error, factoryRestartAttestation) || !strings.Contains(last.Outcome.Error, "implementer") || !strings.Contains(last.Outcome.Error, "boot-2") {
		t.Fatalf("the attestation does not name the worker and the boot: %q", last.Outcome.Error)
	}
	if last.Outcome.Confirmed {
		t.Fatal("a factory attestation claims the turn's outcome was confirmed")
	}
	if !got.Workers[0].Parked {
		t.Fatalf("the worker was not parked for its fresh resume: %+v", got.Workers)
	}
	if len(got.Rounds) != 0 {
		t.Fatalf("the cut-off round was counted: %+v", got.Rounds)
	}
	if got.State != "implementing" {
		t.Fatalf("state = %q, want the implement step the worker resumes into", got.State)
	}
	assertRestartRecoveryJournal(t, got, last.ID, "boot-2")
}

// TestFactoryRestartResumesTheCutOffImplementer: the turn the factory resumes
// into is told its previous turn was cut off, so it continues from the checkout
// instead of diagnosing a failure no review found.
func TestFactoryRestartResumesTheCutOffImplementer(t *testing.T) {
	attested := restartCasualtyPass(t, "implement-prompt", "implement", "boot-2")
	// The derivation that follows resumes the parked worker and derives the
	// implement turn again; that turn is the one the prompt is built for.
	w := attested.Workers[0]
	next := attested
	next.Effects = append(append([]FactoryEffect(nil), attested.Effects...),
		FactoryEffect{ID: "resume-1", Kind: "resume", Status: "completed", WorkerRole: "implementer", Worker: &w},
	)
	step := FactoryEffect{ID: "implement-2", Kind: "implement", Status: "prepared", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
		Worker: &w, ExpectedBase: "base", ExpectedHead: "head"}

	agentID, ok := factoryRestartCutOffWorker(next, step)
	if !ok || agentID != "implementer" {
		t.Fatalf("the turn after the attestation was not recognised as the cut-off one's continuation: %q %v", agentID, ok)
	}
	prompt, err := BuildFactoryPrompt(next, step)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "cut off by a daemon restart") {
		t.Fatalf("the resumed implementer is not told its turn was cut off:\n%s", prompt)
	}
	// A round that finished is not a cut-off turn, so the next round's prompt
	// says nothing about a restart.
	finished := factoryCopy(attested)
	finished.Effects = []FactoryEffect{
		{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, Worker: &w,
			Outcome: &FactoryOutcome{EffectID: "implement-1", Confirmed: true, HeadSHA: "head"}},
	}
	finishedStep := FactoryEffect{ID: "implement-2", Kind: "implement", Status: "prepared", WorkerRole: "implementer", Round: 2, ApprovalRevision: 1,
		Worker: &w, ExpectedBase: "base", ExpectedHead: "head"}
	if _, ok := factoryRestartCutOffWorker(finished, finishedStep); ok {
		t.Fatal("an ordinary round was read as a restart's casualty")
	}
}

// TestFactoryRestartReconcilesTheForgeEffectOnce: a publish, push or merge only
// reads the forge, so its recovery is one reconcile — the effect is prepared
// again and settles from what the forge holds, with no decision.
func TestFactoryRestartReconcilesTheForgeEffectOnce(t *testing.T) {
	for _, kind := range []string{"publish", "create_pr", "set_ready", "set_draft", "update"} {
		t.Run(kind, func(t *testing.T) {
			got := restartCasualtyPass(t, "forge-"+kind, kind, "boot-2")
			if got.Decision != nil {
				t.Fatalf("the %s reconcile still asks the person: %+v", kind, got.Decision)
			}
			last := got.Effects[len(got.Effects)-1]
			if last.Kind != kind || last.Status != "prepared" {
				t.Fatalf("the %s was left %s, want it prepared again", kind, last.Status)
			}
			// The item goes back to the state its own step runs in, which is
			// the same one a recovery of that kind would have restored.
			if want := factoryStateAfterRecovery(last); got.State != want {
				t.Fatalf("state = %q, want %q for the %s step", got.State, want, kind)
			}
			assertRestartRecoveryJournal(t, got, last.ID, "boot-2")
		})
	}
}

// TestFactoryRestartRecoversDescribeAndPark: a describe turn changes nothing
// and parking is idempotent, so a restart casualty of either kind is prepared
// again for the same head, with no recovery decision and under the single
// recovery bound.
func TestFactoryRestartRecoversDescribeAndPark(t *testing.T) {
	for _, kind := range []string{"describe", "park"} {
		t.Run(kind, func(t *testing.T) {
			got := restartCasualtyPass(t, "restart-"+kind, kind, "boot-2")
			if got.Decision != nil {
				t.Fatalf("the %s recovery still asks the person: %+v", kind, got.Decision)
			}
			last := got.Effects[len(got.Effects)-1]
			if last.Kind != kind || last.Status != "prepared" {
				t.Fatalf("the %s was left %s, want it prepared again", kind, last.Status)
			}
			if want := factoryStateAfterRecovery(last); got.State != want {
				t.Fatalf("state = %q, want %q for the %s step", got.State, want, kind)
			}
			assertRestartRecoveryJournal(t, got, last.ID, "boot-2")

			// Recovered once already and uncertain again: the person decides.
			s, err := OpenFactoryStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { s.Close() })
			item := restartCasualtyItem(t, s, "bound-"+kind, "boot-1", kind)
			item, err = s.Update(item.ID, "already-recovered", item.Version, json.RawMessage(`{"recovered":true}`), func(dst *FactoryItem) error {
				dst.History = append(dst.History, FactoryEvent{At: time.Now(), Kind: factoryRestartRecoveryKind, EffectID: kind + "-1",
					Message: "a restart left the " + kind + " in flight (boot boot-2)"})
				return nil
			}, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			f := &restartCasualtyEffects{store: s, boot: "boot-3", observation: FactoryObservation{AbsentWorkers: []string{"implementer"}}}
			c := NewFactoryController(s, f, time.Now)
			c.admitAfterRecovery()
			if err := c.Recover(context.Background()); err != nil {
				t.Fatal(err)
			}
			bound, err := s.Get(item.ID)
			if err != nil {
				t.Fatal(err)
			}
			if bound.Decision == nil || bound.Decision.Kind != "recovery" {
				t.Fatalf("the %s was recovered a second time without a person: %+v", kind, bound.Decision)
			}
		})
	}
}

// TestFactoryRestartRecoversOnceOnly is design D1's bound, end to end: an effect
// the factory already recovered, and that is uncertain again, is the person's.
func TestFactoryRestartRecoversOnceOnly(t *testing.T) {
	for _, kind := range []string{"review", "implement", "publish"} {
		t.Run(kind, func(t *testing.T) {
			s, err := OpenFactoryStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			item := restartCasualtyItem(t, s, "twice-"+kind, "boot-1", kind)
			// Recovered once already: the earlier pass journalled how, and the
			// effect is uncertain again.
			item, err = s.Update(item.ID, "already-recovered", item.Version, json.RawMessage(`{"recovered":true}`), func(dst *FactoryItem) error {
				dst.History = append(dst.History, FactoryEvent{At: time.Now(), Kind: factoryRestartRecoveryKind, EffectID: kind + "-1",
					Message: "a restart left the " + kind + " in flight (boot boot-2)"})
				return nil
			}, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			f := &restartCasualtyEffects{store: s, boot: "boot-3", observation: FactoryObservation{AbsentWorkers: []string{"implementer"}}}
			c := NewFactoryController(s, f, time.Now)
			c.admitAfterRecovery()

			if err := c.Recover(context.Background()); err != nil {
				t.Fatal(err)
			}
			got, err := s.Get(item.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Decision == nil || got.Decision.Kind != "recovery" {
				t.Fatalf("an effect recovered once before was recovered again without a person: %+v", got.Decision)
			}
			if got.State != "recovering" {
				t.Fatalf("state = %q, want the item waiting on the person", got.State)
			}
		})
	}
}

// assertRestartRecoveryJournal checks the journal says who decided and in which
// boot: the timeline reads the boot out of this entry.
func assertRestartRecoveryJournal(t *testing.T, item FactoryItem, effectID, boot string) {
	t.Helper()
	for _, h := range item.History {
		if h.EffectID != effectID {
			continue
		}
		if h.Kind != factoryAttestationKind && h.Kind != factoryRestartRecoveryKind {
			continue
		}
		if !strings.Contains(h.Message, boot) {
			t.Fatalf("the recovery entry does not name the boot it happened in: %q", h.Message)
		}
		return
	}
	t.Fatalf("no factory recovery entry for effect %s: %+v", effectID, item.History)
}

// TestFactoryRestartLeavesADelegatedTurnToItsContinuation: a turn that handed
// back delegated work is settled against the continuation it journalled, on the
// continuation's own worker — never by attesting the effect's own worker, which
// would name the wrong one and abandon the continuation. The restart proof
// declines such an effect, so the delegated reconciliation runs and asks the
// person exactly as it did before this pass existed.
func TestFactoryRestartLeavesADelegatedTurnToItsContinuation(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := restartCasualtyItem(t, s, "delegated-casualty", "boot-1", "implement")
	item, err = s.Update(item.ID, "delegated", item.Version, json.RawMessage(`{"delegated":true}`), func(dst *FactoryItem) error {
		last := &dst.Effects[len(dst.Effects)-1]
		last.Delegated = &FactoryDelegatedTurn{
			WorkerID: "child-worker", SessionID: "child-session", ParentTurnID: "turn-1",
			ContinuationID: "continuation-1", EffectID: last.ID, ChildIDs: []int64{1},
			State: factoryDelegatedDispatched,
		}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	f := &restartCasualtyEffects{store: s, boot: "boot-2", observation: FactoryObservation{AbsentWorkers: []string{"implementer"}}}
	c := NewFactoryController(s, f, time.Now)
	c.admitAfterRecovery()
	if err := c.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := got.Effects[len(got.Effects)-1]
	for _, h := range got.History {
		if h.Kind == factoryAttestationKind {
			t.Fatalf("the factory attested a delegated turn's worker: %+v", h)
		}
	}
	if last.Status == "completed" {
		t.Fatalf("the delegated turn was settled as a restart casualty: %+v", last)
	}
	// The delegated reconciliation ran, on the journal's own continuation, and
	// raised the decision it always raised.
	if d := last.Delegated; d == nil || d.ContinuationID != "continuation-1" || d.State != factoryDelegatedUncertain {
		t.Fatalf("the journal's continuation was not reconciled: %+v", last.Delegated)
	}
	if got.Decision == nil || got.Decision.Kind != "recovery" {
		t.Fatalf("a delegated casualty no longer asks the person: %+v", got.Decision)
	}
}

// TestFactoryRestartSectionIsOnlyForTheFactorysOwnAttestation: a person's
// attestation settles a worker they confirmed stopped, in a flow that need
// never have involved a restart, so the turn that resumes it is told nothing
// about a daemon restart.
func TestFactoryRestartSectionIsOnlyForTheFactorysOwnAttestation(t *testing.T) {
	attested := restartCasualtyPass(t, "operator-attested-prompt", "implement", "boot-2")
	w := attested.Workers[0]
	next := attested
	next.Effects = append([]FactoryEffect(nil), attested.Effects...)
	// The same shape the factory's attestation leaves, settled by a person
	// instead: the person decided it, and no restart is known to have happened.
	last := &next.Effects[len(next.Effects)-1]
	last.Outcome = &FactoryOutcome{EffectID: last.ID, Confirmed: false,
		Error: factoryOperatorAttestation + "implementer; the person confirmed it stopped"}
	next.Effects = append(next.Effects,
		FactoryEffect{ID: "resume-1", Kind: "resume", Status: "completed", WorkerRole: "implementer", Worker: &w})
	step := FactoryEffect{ID: "implement-2", Kind: "implement", Status: "prepared", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
		Worker: &w, ExpectedBase: "base", ExpectedHead: "head"}

	if agentID, ok := factoryRestartCutOffWorker(next, step); ok {
		t.Fatalf("a person's attestation was read as a restart's: %q", agentID)
	}
	prompt, err := BuildFactoryPrompt(next, step)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(prompt, "cut off by a daemon restart") {
		t.Fatalf("an operator-attested resume is told a restart cut its turn off:\n%s", prompt)
	}
}
