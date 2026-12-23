package bridge

// A Factory effect the worker's process refuses because a restart drain closed
// its gate never started, and the factory must say so.
//
// On a live factory an implement turn derived for a conflict repair was sent to
// the implementer while a drain was installing its gates. The process answered
// the typed daemon_draining before it admitted the turn, and the controller
// journalled the effect uncertain and raised a recovery decision a person could
// not clear: a retry refuses an uncertain effect, a check finds no outcome to
// read, and the attestation that the worker stopped is refused while its runtime
// is live, which it was, idle, because it never saw the turn.

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// drainRefusalFrame is the error object a draining process answers a prompt with
// on the wire: JSON-RPC server error -32000 whose data is the whole typed
// refusal (acpwire.DrainRefusalError), exactly as internal/acp sends it.
const drainRefusalFrame = `{"code":-32000,"message":"server error: the process is draining: new work is refused until the drain is withdrawn",` +
	`"data":{"code":"daemon_draining","message":"the process is draining: new work is refused until the drain is withdrawn","data":{"drainId":"drain-1","retryable":true}}}`

// refusalWorld is one Factory item with a live implementer whose child answers
// the prompt it is sent, the controller over the production effects, and the
// journal in between.
type refusalWorld struct {
	t       *testing.T
	store   *FactoryStore
	dw      *delegatedWorkers
	control *FactoryController
	item    FactoryItem
}

// newRefusalWorld journals an item whose newest effect is a prepared round-1
// implement bound to a live worker, and builds the controller over a fleet that
// holds the worker's runtime.
func newRefusalWorld(t *testing.T) *refusalWorld {
	t.Helper()
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatalf("open the factory journal: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	created, err := store.Create(factoryReq(), time.Now())
	if err != nil {
		t.Fatalf("create the item: %v", err)
	}
	dw := newDelegatedWorkers(t, created.ID, "s1")
	w := dw.workers[0]
	req := factoryReq()
	req.Config.TargetBranch = "main"
	item, err := store.Update(created.ID, "shape", created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: time.Now()}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.Workers = []FactoryWorker{w}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "implement-1", BaseSHA: "base"}}
		dst.Effects = []FactoryEffect{
			{ID: "spawn", Kind: "spawn", Status: "completed", WorkerRole: "implementer", Outcome: &FactoryOutcome{EffectID: "spawn", Confirmed: true, Worker: &w}},
			{ID: "implement-1", Kind: "implement", Status: "prepared", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, ExpectedBase: "base", Worker: &w, CreatedAt: time.Now().UTC()},
		}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatalf("shape the item: %v", err)
	}
	dw.item = item
	return &refusalWorld{t: t, store: store, dw: dw, control: NewFactoryController(store, NewFactoryEffects(dw.fleet), time.Now), item: item}
}

// refuse makes the worker's process answer every prompt with the drain's typed
// refusal, or, with false, accept it.
func (w *refusalWorld) refuse(on bool) {
	tr := w.dw.transports[0]
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if !on {
		tr.rawErrs = nil
		return
	}
	tr.rawErrs = map[string]json.RawMessage{"session/prompt": json.RawMessage(drainRefusalFrame)}
}

// prompts is how many turns the worker's process has been sent.
func (w *refusalWorld) prompts() int {
	tr := w.dw.transports[0]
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

func (w *refusalWorld) get() FactoryItem {
	w.t.Helper()
	item, err := w.store.Get(w.item.ID)
	if err != nil {
		w.t.Fatalf("read the item: %v", err)
	}
	return item
}

func (w *refusalWorld) last() FactoryEffect {
	item := w.get()
	return item.Effects[len(item.Effects)-1]
}

// dispatchAndSettle dispatches the newest effect and waits until the turn has
// been sent and the effect has left "dispatched".
func (w *refusalWorld) dispatchAndSettle(want string) FactoryItem {
	w.t.Helper()
	item := w.get()
	before := w.prompts()
	if err := w.control.dispatch(context.Background(), item, item.Effects[len(item.Effects)-1]); err != nil {
		w.t.Fatalf("dispatch: %v", err)
	}
	waitFor(w.t, 5*time.Second, "the turn to reach the worker's process", func() bool { return w.prompts() > before })
	waitFor(w.t, 5*time.Second, "the effect to leave dispatched", func() bool { return w.last().Status != "dispatched" })
	if got := w.last().Status; got != want {
		w.t.Fatalf("effect is %q, want %q (item %+v)", got, want, w.get())
	}
	return w.get()
}

// TestDrainRefusedDispatchIsNotUncertain: a turn the worker's process refused
// with the drain's typed refusal never started. The effect goes back to
// prepared, nothing is asked of a person, no round is spent, and the same effect
// is sent again once the process admits turns.
func TestDrainRefusedDispatchIsNotUncertain(t *testing.T) {
	w := newRefusalWorld(t)
	w.refuse(true)

	item := w.dispatchAndSettle("prepared")
	if item.Decision != nil {
		t.Fatalf("a refused dispatch raised a decision for a person: %+v", item.Decision)
	}
	if item.State != "implementing" {
		t.Fatalf("a refused dispatch moved the item to %q", item.State)
	}
	if len(item.Effects) != 2 || len(item.Rounds) != 1 {
		t.Fatalf("a refused dispatch spent a step: %d effects, %d rounds", len(item.Effects), len(item.Rounds))
	}
	refused := false
	for _, ev := range item.History {
		if ev.Kind == "dispatch_refused" && ev.EffectID == "implement-1" {
			refused = true
		}
		if ev.Kind == "recovery" {
			t.Fatalf("a refused dispatch journalled a recovery event: %+v", ev)
		}
	}
	if !refused {
		t.Fatalf("the refusal is not in the history: %+v", item.History)
	}

	// The drain ends: the process admits the turn, and the scheduler's next
	// dispatch of the same prepared effect reaches it.
	w.refuse(false)
	w.dispatchAndSettle("completed")
	if got := w.prompts(); got != 2 {
		t.Fatalf("the worker was sent %d turns, want the refused one and the re-dispatch", got)
	}
}

// TestDrainRefusedContinuationIsSentAgain: a delegated turn's continuation the
// process refused is a prepared continuation again, not an uncertain one.
func TestDrainRefusedContinuationIsSentAgain(t *testing.T) {
	w := newRefusalWorld(t)
	item := w.get()
	d := FactoryDelegatedTurn{EffectID: "implement-1", WorkerID: w.dw.workers[0].AgentID, SessionID: "s1", ParentTurnID: "turn:1", ChildIDs: []int64{7}, State: factoryDelegatedDispatched, ContinuationID: "cont-1"}
	if _, err := w.store.Update(item.ID, "delegate", item.Version, json.RawMessage(`{"delegate":true}`), func(dst *FactoryItem) error {
		last := &dst.Effects[len(dst.Effects)-1]
		last.Status = "dispatched"
		last.Delegated = &d
		return nil
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	w.control.mu.Lock()
	err := w.control.settleNotStarted(w.get(), w.last(), ErrFactoryNotStarted)
	w.control.mu.Unlock()
	if err != nil {
		t.Fatalf("settle: %v", err)
	}
	got := w.last()
	if got.Status != "dispatched" || got.Delegated == nil || got.Delegated.State != factoryDelegatedPrepared || got.Delegated.ContinuationID != "cont-1" {
		t.Fatalf("a refused continuation is %s/%+v, want the same continuation prepared", got.Status, got.Delegated)
	}
	if w.get().Decision != nil {
		t.Fatal("a refused continuation raised a decision")
	}
}

// cancelBeforePromptEffects is a worker-turn adapter whose Execute never sends
// a prompt: it waits for its context to end, as a step cancelled by a daemon
// restart before its prompt was sent does, and reports ErrFactoryNotStarted.
type cancelBeforePromptEffects struct {
	FactoryEffects
	entered chan struct{}
}

func (f *cancelBeforePromptEffects) Execute(ctx context.Context, _ FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	select {
	case f.entered <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return FactoryOutcome{EffectID: e.ID}, fmt.Errorf("%w: %v", ErrFactoryNotStarted, ctx.Err())
}

// TestCancelledBeforePromptIsSentAgain: a worker turn cancelled before its
// prompt was sent was not started. The same step goes back to prepared — even
// while the controller is closing — with no decision, no round spent, and
// nothing made uncertain, so the next daemon sends it again.
func TestCancelledBeforePromptIsSentAgain(t *testing.T) {
	t.Run("the signal arrives first", func(t *testing.T) {
		w := newRefusalWorld(t)
		before := w.get()
		effects := &cancelBeforePromptEffects{FactoryEffects: NewFactoryEffects(w.dw.fleet), entered: make(chan struct{}, 1)}
		control := NewFactoryController(w.store, effects, time.Now)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		if err := control.dispatch(ctx, before, before.Effects[len(before.Effects)-1]); err != nil {
			t.Fatalf("dispatch: %v", err)
		}
		select {
		case <-effects.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("the effect never started")
		}
		cancel()
		waitFor(t, 5*time.Second, "the cancelled step to be put back", func() bool { return w.last().Status != "dispatched" })
		item := w.get()
		if got := item.Effects[len(item.Effects)-1].Status; got != "prepared" {
			t.Fatalf("a step cancelled before its prompt is %q, want prepared", got)
		}
		if item.Decision != nil {
			t.Fatalf("a step cancelled before its prompt raised a decision: %+v", item.Decision)
		}
		if item.State != before.State || len(item.Rounds) != len(before.Rounds) || len(item.Effects) != len(before.Effects) {
			t.Fatalf("a step cancelled before its prompt spent a step: state %q, %d rounds, %d effects", item.State, len(item.Rounds), len(item.Effects))
		}
		refused := false
		for _, ev := range item.History {
			if ev.Kind == "dispatch_refused" && ev.EffectID == "implement-1" {
				refused = true
			}
		}
		if !refused {
			t.Fatalf("the cancellation is not in the history: %+v", item.History)
		}
	})

	t.Run("cancelled after admission before the prompt", func(t *testing.T) {
		w := newRefusalWorld(t)
		before := w.get()
		effects := &cancelBeforePromptEffects{FactoryEffects: NewFactoryEffects(w.dw.fleet), entered: make(chan struct{}, 1)}
		control := NewFactoryController(w.store, effects, time.Now)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		control.afterAdmission = func(context.Context) { cancel() }
		if err := control.dispatch(ctx, before, before.Effects[len(before.Effects)-1]); err != nil {
			t.Fatalf("dispatch: %v", err)
		}
		waitFor(t, 5*time.Second, "the cancelled step to be put back", func() bool { return w.last().Status != "dispatched" })
		item := w.get()
		if got := item.Effects[len(item.Effects)-1].Status; got != "prepared" {
			t.Fatalf("a step cancelled after admission is %q, want prepared", got)
		}
		if item.Decision != nil {
			t.Fatalf("a step cancelled after admission raised a decision: %+v", item.Decision)
		}
		for _, ev := range item.History {
			if ev.Kind == "shutdown_uncertain" || ev.Kind == "recovery" {
				t.Fatalf("a step cancelled after admission journalled %q: %+v", ev.Kind, ev)
			}
		}
		select {
		case <-effects.entered:
			t.Fatal("the adapter ran after the cancellation")
		default:
		}
	})

	t.Run("the controller is closing", func(t *testing.T) {
		w := newRefusalWorld(t)
		effects := &cancelBeforePromptEffects{FactoryEffects: NewFactoryEffects(w.dw.fleet), entered: make(chan struct{}, 1)}
		control := NewFactoryController(w.store, effects, time.Now)
		item := w.get()
		if err := control.dispatch(context.Background(), item, item.Effects[len(item.Effects)-1]); err != nil {
			t.Fatalf("dispatch: %v", err)
		}
		select {
		case <-effects.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("the effect never started")
		}
		if err := control.Quiesce(); err != nil {
			t.Fatalf("quiesce: %v", err)
		}
		got := w.get()
		if last := got.Effects[len(got.Effects)-1]; last.Status != "prepared" {
			t.Fatalf("a step cancelled by shutdown is %q, want prepared", last.Status)
		}
		if got.Decision != nil {
			t.Fatalf("shutdown raised a decision for a step cancelled before its prompt: %+v", got.Decision)
		}
		for _, ev := range got.History {
			if ev.Kind == "shutdown_uncertain" || ev.Kind == "recovery" {
				t.Fatalf("shutdown journalled %q for a step cancelled before its prompt: %+v", ev.Kind, ev)
			}
		}
	})
}

// TestUncertainWorkerTurnStillRaisesRecovery: a prompt that fails any other way
// may have been admitted — the process died mid-turn — so the outcome really is
// unknown and the factory asks, as it always did.
func TestUncertainWorkerTurnStillRaisesRecovery(t *testing.T) {
	t.Run("a turn that failed after it may have started", func(t *testing.T) {
		w := newRefusalWorld(t)
		// The child answers the turn with a plain server error: no typed refusal.
		tr := w.dw.transports[0]
		tr.mu.Lock()
		tr.rawErrs = map[string]json.RawMessage{"session/prompt": json.RawMessage(`{"code":-32000,"message":"server error: the process exited"}`)}
		tr.mu.Unlock()

		item := w.dispatchAndSettle("uncertain")
		if item.Decision == nil || item.Decision.Kind != "recovery" || !strings.Contains(item.Decision.Reason, "the process exited") {
			t.Fatalf("an uncertain turn left decision %+v, want a recovery decision", item.Decision)
		}
	})

	t.Run("a recovery event that only resembles the refusal", func(t *testing.T) {
		w := newRefusalWorld(t)
		item := w.get()
		now := time.Now().UTC()
		if _, err := w.store.Update(item.ID, "uncertain", item.Version, json.RawMessage(`{"uncertain":true}`), func(dst *FactoryItem) error {
			dst.Effects[len(dst.Effects)-1].Status = "uncertain"
			factoryDecision(dst, "recovery", "factory effect outcome uncertain: the process is draining: some other sentence", now)
			return nil
		}, now); err != nil {
			t.Fatal(err)
		}
		w.control.admitAfterRecovery()
		saved := w.get()
		if _, err := w.control.Command(context.Background(), saved.ID, FactoryCommand{RequestID: "check", ExpectedVersion: saved.Version, Kind: "reconcile", Reason: "Continue"}); err != nil {
			t.Fatalf("reconcile: %v", err)
		}
		if got := w.last().Status; got != "uncertain" {
			t.Fatalf("an effect that does not carry the refusal was settled as %q", got)
		}
		if d := w.get().Decision; d == nil || d.Kind != "recovery" {
			t.Fatalf("decision = %+v, want the recovery question to stand", d)
		}
	})
}

// wedgeEffects is the adapter an item wedged on a drain refusal meets after the
// drain: the implementer's runtime is live and idle, and a dispatched turn is
// counted.
type wedgeEffects struct {
	mu    sync.Mutex
	ran   []FactoryEffect
	alive string
}

func (f *wedgeEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	return FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, LiveRuntimes: []string{f.alive}}, nil
}

func (f *wedgeEffects) Execute(_ context.Context, _ FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	f.mu.Lock()
	f.ran = append(f.ran, e)
	f.mu.Unlock()
	return FactoryOutcome{EffectID: e.ID}, ErrFactoryRefused
}

func (f *wedgeEffects) executed() []FactoryEffect {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]FactoryEffect(nil), f.ran...)
}

// wedgedItem journals what the live factory held: round 1 published, a restack
// that conflicted, and a round-2 conflict-repair implement journalled uncertain
// with the drain's refusal as the reason of a recovery decision. checked also
// replays the operator's Check again, which replaced the decision's sentence and
// left the original event in the history.
func wedgedItem(t *testing.T, s *FactoryStore, checked bool) (FactoryItem, FactoryWorker) {
	t.Helper()
	req := factoryReq()
	req.Config.TargetBranch = "main"
	created, err := s.Create(req, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	w := FactoryWorker{AgentID: "2f744f9d92fbb10f", SessionID: "session", Role: "implementer", SpawnEffectID: "spawn"}
	published := time.Date(2026, 12, 12, 7, 24, 19, 0, time.UTC)
	derived := time.Date(2026, 12, 12, 7, 25, 3, 0, time.UTC)
	item, err := s.Update(created.ID, "wedge", created.Version, json.RawMessage(`{"wedge":true}`), func(dst *FactoryItem) error {
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: published}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.Workers = []FactoryWorker{w}
		dst.Rounds = []FactoryRound{
			{Number: 1, ApprovalRevision: 1, ImplementEffectID: "implement-1", BaseSHA: "base"},
			{Number: 2, ApprovalRevision: 1, ImplementEffectID: "implement-2", BaseSHA: "newbase"},
		}
		dst.Effects = []FactoryEffect{
			{ID: "spawn", Kind: "spawn", Status: "completed", WorkerRole: "implementer", Outcome: &FactoryOutcome{EffectID: "spawn", Confirmed: true, Worker: &w}},
			{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, Worker: &w, CreatedAt: published, Outcome: &FactoryOutcome{EffectID: "implement-1", Confirmed: true}},
			{ID: "implement-2", Kind: "implement", Status: "uncertain", WorkerRole: "implementer", Round: 2, ApprovalRevision: 1, ExpectedBase: "newbase", Worker: &w, CreatedAt: derived},
		}
		dst.History = append(dst.History, FactoryEvent{At: derived.Add(time.Second), Kind: "recovery", Message: "factory effect outcome uncertain: " + factoryDrainRefusedWire})
		factoryDecision(dst, "recovery", "factory effect outcome uncertain: "+factoryDrainRefusedWire, derived.Add(time.Second))
		if checked {
			factoryDecision(dst, "recovery", "implement outcome or worker ownership unconfirmed; attestation refused: a runtime is still live for "+w.AgentID, derived.Add(time.Hour))
			dst.State = "recovering"
		}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return item, w
}

// TestWedgedDrainRefusalRecoversOnAPlainCheck: an item already journalled
// uncertain on the drain's refusal is settled by the operator's ordinary Check
// again — no attestation, no new round, the live worker untouched — and the same
// round-2 implement is what the scheduler dispatches next.
func TestWedgedDrainRefusalRecoversOnAPlainCheck(t *testing.T) {
	for _, checked := range []bool{false, true} {
		for _, kind := range []string{"recover", "reconcile"} {
			name := kind
			if checked {
				name += " after an earlier check replaced the decision"
			}
			t.Run(name, func(t *testing.T) {
				s, err := OpenFactoryStore(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				defer s.Close()
				item, w := wedgedItem(t, s, checked)
				fx := &wedgeEffects{alive: w.AgentID}
				c := NewFactoryController(s, fx, time.Now)
				c.admitAfterRecovery()
				rounds, effects := len(item.Rounds), len(item.Effects)

				// The refusals the item was stuck behind.
				if _, err := c.Command(context.Background(), item.ID, FactoryCommand{RequestID: "retry-1", ExpectedVersion: item.Version, Kind: "retry", DecisionID: item.Decision.ID, Reason: "again"}); err == nil {
					t.Fatal("retry was accepted on the wedged item, which the factory refuses")
				}

				// The Studio's Check again.
				cmd := FactoryCommand{RequestID: "check-1", ExpectedVersion: item.Version, Kind: kind, Reason: "Continue"}
				got, err := c.Command(context.Background(), item.ID, cmd)
				if err != nil {
					t.Fatalf("%s: %v", kind, err)
				}
				last := got.Effects[len(got.Effects)-1]
				if last.ID != "implement-2" || last.Status != "prepared" {
					t.Fatalf("the implement is %s/%s, want implement-2 prepared", last.ID, last.Status)
				}
				if got.Decision != nil {
					t.Fatalf("a decision still waits for a person: %+v", got.Decision)
				}
				if got.State != "repairing" {
					t.Fatalf("the item is %q, want repairing (a round-2 implement)", got.State)
				}
				if len(got.Rounds) != rounds || len(got.Effects) != effects {
					t.Fatalf("settling spent a step: %d rounds, %d effects (was %d, %d)", len(got.Rounds), len(got.Effects), rounds, effects)
				}
				if len(got.Workers) != 1 || got.Workers[0].Parked || got.Workers[0].AgentID != w.AgentID {
					t.Fatalf("the live worker was touched: %+v", got.Workers)
				}
				for _, ev := range got.History {
					if ev.Kind == "operator_attestation" {
						t.Fatalf("an attestation was recorded: %+v", ev)
					}
				}

				// The scheduler sends it.
				if err := c.tick(context.Background()); err != nil {
					t.Fatal(err)
				}
				waitFor(t, 5*time.Second, "the settled implement to be dispatched", func() bool { return len(fx.executed()) > 0 })
				if ran := fx.executed()[0]; ran.ID != "implement-2" || ran.Round != 2 {
					t.Fatalf("dispatched %+v, want the round-2 implement", ran)
				}
			})
		}
	}
}

// TestWedgedDrainRefusalSettlesOnRestart: start-up recovery reconciles every
// unfinished item without an operator, so a daemon restart clears the same item.
func TestWedgedDrainRefusalSettlesOnRestart(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item, w := wedgedItem(t, s, false)
	c := NewFactoryController(s, &wedgeEffects{alive: w.AgentID}, time.Now)
	if err := c.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if last := got.Effects[len(got.Effects)-1]; last.Status != "prepared" || got.Decision != nil {
		t.Fatalf("recovery left %s with decision %+v", last.Status, got.Decision)
	}
}

// TestSchedulerHoldsDispatchWhileDraining: the scheduler dispatches nothing new
// while a drain is installing its gates or draining, and the hold is not a failed
// pass. The effect stays prepared in the journal, and the first pass after the
// drain is withdrawn sends it.
func TestSchedulerHoldsDispatchWhileDraining(t *testing.T) {
	x := newDrainEffectsFixture(t)
	ctx, cancel := context.WithCancel(ctlContext(t))
	defer cancel()
	effects := newBlockedFactoryEffects(x.f)
	defer func() {
		select {
		case <-effects.release:
		default:
			close(effects.release)
		}
	}()
	controller := NewFactoryController(x.store, effects, time.Now)
	controller.admitAfterRecovery()

	item := x.item(t, "implementing", FactoryEffect{ID: "op1", Kind: "implement", Status: "prepared", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, ExpectedBase: "base"})
	opID := x.start(t)

	go func() { _ = controller.Run(ctx) }()

	// passes waits for the loop to finish n further good passes.
	passAfter := time.Time{}
	pass := func(what string) {
		t.Helper()
		controller.Wake()
		waitFor(t, 5*time.Second, what, func() bool {
			h := controller.Health()
			return h.LastPassAt.After(passAfter)
		})
		passAfter = controller.Health().LastPassAt
		if h := controller.Health(); h.Failures != 0 || h.LastError != "" {
			t.Fatalf("the hold was counted as a failed pass: %+v", h)
		}
	}

	t.Run("while the gates install", func(t *testing.T) {
		if phase := x.c.Status().Phase; phase != "installing" {
			t.Fatalf("drain phase = %q, want installing", phase)
		}
		pass("a pass while installing")
		pass("a second pass while installing")
		effects.neverEntered(t, "a dispatch while the drain installs its gates")
		if got := x.lastEffect(t, item.ID); got.Status != "prepared" {
			t.Fatalf("effect is %q, want it held prepared", got.Status)
		}
		if blockers := x.blockers(); len(blockers) != 0 {
			t.Fatalf("the hold took a reservation: %+v", blockers)
		}
	})

	t.Run("while it drains", func(t *testing.T) {
		x.f.InstallDrainGates(ctx)
		if phase := x.c.Status().Phase; phase != "draining" {
			t.Fatalf("drain phase = %q, want draining", phase)
		}
		pass("a pass while draining")
		effects.neverEntered(t, "a dispatch while the drain is draining")
		if got := x.lastEffect(t, item.ID); got.Status != "prepared" {
			t.Fatalf("effect is %q, want it held prepared", got.Status)
		}
	})

	t.Run("once it is withdrawn", func(t *testing.T) {
		x.withdraw(t, opID)
		pass("a pass after the withdrawal")
		select {
		case e := <-effects.entered:
			if e.ID != "op1" {
				t.Fatalf("dispatched %s, want the held op1", e.ID)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the held effect was never dispatched after the drain was withdrawn")
		}
	})
}
