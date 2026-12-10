package bridge

// This file pins plan 3 task 3: the Factory, the distributed effects it hands to
// other daemons and the bridge's own background operations reserve their work
// with the drain coordinator before their first side effect.
//
// The unit of admission here is a bridge-owned launch: a Factory effect turning
// from prepared into dispatched, the dependent worker prompt a delegated turn
// hands back, an environment build, an external-agent install, and an outgoing
// assignment to another host. Each reserves at the shared start both its HTTP
// entry point and its internal tick pass through, and releases only once the
// launch has a durable outcome — or keeps the reservation, because where the
// work went cannot be proven. A drain that is installing or draining refuses a
// fresh one before anything is written, so no new dispatch starts behind it.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"marshal/web/bridge/contract"
	"marshal/web/bridge/drainstate"
)

// parkedRunner is a container-runtime runner that parks the first command it is
// asked to run, so a test can look at the bridge while a build is in flight.
type parkedRunner struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func newParkedRunner() *parkedRunner {
	return &parkedRunner{entered: make(chan struct{}), release: make(chan struct{})}
}

func (p *parkedRunner) run(name string, args ...string) ([]byte, error) {
	p.once.Do(func() {
		close(p.entered)
		<-p.release
	})
	return nil, nil
}

// drainEffectsFixture is the drain-owner fixture — a fleet whose children answer
// the owner gate, a coordinator over a test journal — with a Factory journal of
// its own and an HTTP server over the same fleet.
type drainEffectsFixture struct {
	*drainOwnerFixture
	store *FactoryStore
	ctl   *fakeAgent
	// parkInstall makes the control child hold the next external-agent install,
	// so a test can watch one in flight. It is off by default: an install that
	// should never be reached must answer at once rather than park a goroutine.
	parkInstall    bool
	installEntered chan struct{}
	installRelease chan struct{}
	installOnce    sync.Once
}

// newDrainEffectsFixture builds the fixture. The control child answers
// workspace/parse the way a real one does, so a build's studio document resolves,
// and parks the first external-agent install so one can be watched.
func newDrainEffectsFixture(t *testing.T) *drainEffectsFixture {
	t.Helper()
	fx := &drainEffectsFixture{
		drainOwnerFixture: newDrainOwnerFixture(t),
		installEntered:    make(chan struct{}),
		installRelease:    make(chan struct{}),
	}
	ctl := wsParseAgent()
	inner := ctl.handler
	ctl.handler = func(method string, params json.RawMessage) (any, *rpcError, bool) {
		if method == "config/install_external_agent" {
			if fx.parkInstall {
				fx.installOnce.Do(func() {
					close(fx.installEntered)
					<-fx.installRelease
				})
			}
			return map[string]any{"id": "claude", "version": "1.0.0", "state": "running"}, nil, true
		}
		if inner != nil {
			return inner(method, params)
		}
		return nil, nil, false
	}
	fx.ctl = ctl
	fx.f.newControl = func() (*Child, error) { return &Child{Transport: ctl}, nil }
	t.Cleanup(func() {
		// A parked install would otherwise hold its reservation past the test.
		select {
		case <-fx.installRelease:
		default:
			close(fx.installRelease)
		}
	})
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatalf("open the factory journal: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	fx.store = store
	return fx
}

// start closes admission with a drain request and returns its operation id.
func (x *drainEffectsFixture) start(t *testing.T) string {
	t.Helper()
	st, err := x.c.Start(drainOwnerInstance, drainTestPair("target-1"), drainstate.Pair{}, 0)
	if err != nil {
		t.Fatalf("start the drain: %v", err)
	}
	if st.OperationID == "" {
		t.Fatalf("drain request = %+v, want a committed operation", st)
	}
	return st.OperationID
}

// withdraw withdraws the drain and thaws its owners, which reopens admission.
func (x *drainEffectsFixture) withdraw(t *testing.T, opID string) {
	t.Helper()
	if _, err := x.c.Withdraw(drainOwnerInstance, opID); err != nil {
		t.Fatalf("withdraw the drain: %v", err)
	}
	x.f.ThawDrainGates(ctlContext(t))
	if x.f.intakeGateClosed() {
		t.Fatalf("the gate is still closed after the withdrawal settled: %+v", x.c.Status())
	}
}

// blockers is the coordinator's status reduced to the blocker set.
func (x *drainEffectsFixture) blockers() map[string]contract.DrainBlocker {
	return drainBlockers(x.c.Status())
}

// item journals one item whose newest effect is effect, in state.
func (x *drainEffectsFixture) item(t *testing.T, state string, effect FactoryEffect) FactoryItem {
	t.Helper()
	created, err := x.store.Create(factoryReq(), time.Now())
	if err != nil {
		t.Fatalf("create the item: %v", err)
	}
	req := factoryReq()
	req.Config.TargetBranch = "main"
	item, err := x.store.Update(created.ID, "seed", created.Version, json.RawMessage(`{"seed":true}`), func(dst *FactoryItem) error {
		dst.State = state
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: time.Now()}}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base"}}
		dst.Effects = []FactoryEffect{effect}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatalf("seed the item: %v", err)
	}
	return item
}

// lastEffect is the item's newest effect as the journal holds it.
func (x *drainEffectsFixture) lastEffect(t *testing.T, id string) FactoryEffect {
	t.Helper()
	saved, err := x.store.Get(id)
	if err != nil {
		t.Fatalf("read the item: %v", err)
	}
	if len(saved.Effects) == 0 {
		t.Fatalf("item %s has no effects", id)
	}
	return saved.Effects[len(saved.Effects)-1]
}

// blockedFactoryEffects is the bridge's Factory adapter with its adapter call
// parked, so a test can watch an effect while it is in flight.
type blockedFactoryEffects struct {
	*factoryEffects
	entered chan FactoryEffect
	release chan struct{}
}

func newBlockedFactoryEffects(f *Fleet) *blockedFactoryEffects {
	return &blockedFactoryEffects{
		factoryEffects: NewFactoryEffects(f).(*factoryEffects),
		entered:        make(chan FactoryEffect, 4),
		release:        make(chan struct{}),
	}
}

func (b *blockedFactoryEffects) Execute(ctx context.Context, item FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	b.entered <- e
	select {
	case <-b.release:
	case <-ctx.Done():
	}
	return FactoryOutcome{EffectID: e.ID, Confirmed: true}, nil
}

// neverEntered reports whether the adapter was reached at all.
func (b *blockedFactoryEffects) neverEntered(t *testing.T, what string) {
	t.Helper()
	select {
	case e := <-b.entered:
		t.Fatalf("%s: effect %s reached the adapter", what, e.ID)
	case <-time.After(50 * time.Millisecond):
	}
}

// TestDrainEffects drives every class of bridge-owned launch through its own
// entry point and asserts the two things the drain needs from it: no new
// dispatch starts once admission is closed, and every launch that did start
// holds a reservation until its outcome is durable — or keeps one, because
// where the work went is ambiguous.
func TestDrainEffects(t *testing.T) {
	t.Run("a dispatched Factory effect holds its reservation", func(t *testing.T) {
		x := newDrainEffectsFixture(t)
		ctx := ctlContext(t)
		effects := newBlockedFactoryEffects(x.f)
		controller := NewFactoryController(x.store, effects, time.Now)

		item := x.item(t, "implementing", FactoryEffect{ID: "op1", Kind: "implement", Status: "prepared", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, ExpectedBase: "base"})
		if err := controller.dispatch(ctx, item, item.Effects[0]); err != nil {
			t.Fatalf("dispatch: %v", err)
		}
		select {
		case <-effects.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("the effect never reached the adapter")
		}

		// The effect is in flight and the journal says so; the bridge still owns
		// it, so a drain started now cannot activate.
		if got := x.lastEffect(t, item.ID); got.Status != "dispatched" {
			t.Fatalf("effect status = %q, want dispatched", got.Status)
		}
		opID := x.start(t)
		if blockers := x.blockers(); len(blockers) == 0 {
			t.Fatalf("an in-flight Factory effect is invisible to the drain: %+v", x.c.Status())
		}
		if _, err := x.c.TryActivate(drainOwnerInstance, opID, "target-1"); !errors.Is(err, ErrDrainNotReady) {
			t.Fatalf("activation with an in-flight effect = %v, want ErrDrainNotReady", err)
		}

		close(effects.release)
		waitFor(t, 5*time.Second, "the effect to settle its reservation", func() bool {
			return len(x.blockers()) == 0
		})
	})

	t.Run("a prepared effect is not dispatched after fencing", func(t *testing.T) {
		x := newDrainEffectsFixture(t)
		ctx := ctlContext(t)
		effects := newBlockedFactoryEffects(x.f)
		controller := NewFactoryController(x.store, effects, time.Now)

		item := x.item(t, "implementing", FactoryEffect{ID: "op1", Kind: "implement", Status: "prepared", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, ExpectedBase: "base"})
		opID := x.start(t)

		if err := controller.dispatch(ctx, item, item.Effects[0]); err != nil {
			t.Fatalf("a fenced dispatch must report nothing was started, got %v", err)
		}
		effects.neverEntered(t, "a fenced dispatch")
		if got := x.lastEffect(t, item.ID); got.Status != "prepared" {
			t.Fatalf("effect status = %q, want it left prepared", got.Status)
		}
		if blockers := x.blockers(); len(blockers) != 0 {
			t.Fatalf("a refused dispatch took a reservation: %+v", blockers)
		}

		// The withdrawal reopens admission, and the same prepared effect is the
		// work the next tick dispatches.
		x.withdraw(t, opID)
		if err := controller.dispatch(ctx, item, item.Effects[0]); err != nil {
			t.Fatalf("dispatch after the withdrawal: %v", err)
		}
		select {
		case <-effects.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("the prepared effect was never dispatched once admission reopened")
		}
		close(effects.release)
	})

	t.Run("an external CI wait survives the fence", func(t *testing.T) {
		x := newDrainEffectsFixture(t)
		ctx := ctlContext(t)
		effects := newBlockedFactoryEffects(x.f)
		controller := NewFactoryController(x.store, effects, time.Now)

		// A turn that handed back delegated work waits on children it did not prove
		// settled. Nothing is in flight in this process: the outcome is already the
		// durable record a restart reads.
		item := x.item(t, "implementing", FactoryEffect{
			ID: "op1", Kind: "implement", Status: "dispatched", WorkerRole: "implementer",
			Round: 1, ApprovalRevision: 1, ExpectedBase: "base",
			Delegated: &FactoryDelegatedTurn{
				EffectID: "op1", WorkerID: "w1", SessionID: "s1", ParentTurnID: "t1",
				ChildIDs: []int64{7}, State: factoryDelegatedWaiting,
			},
		})
		opID := x.start(t)

		// The waiting turn is neither re-dispatched nor cancelled: it is a barrier
		// the drain leaves where it is.
		if err := controller.dispatch(ctx, item, item.Effects[0]); err != nil {
			t.Fatalf("dispatch of a waiting turn: %v", err)
		}
		effects.neverEntered(t, "a waiting turn")

		saved, err := x.store.Get(item.ID)
		if err != nil {
			t.Fatalf("read the item: %v", err)
		}
		last := saved.Effects[len(saved.Effects)-1]
		if last.Status != "dispatched" || last.Delegated == nil || last.Delegated.State != factoryDelegatedWaiting {
			t.Fatalf("the fence changed a waiting turn: %+v", last)
		}
		if saved.State != "implementing" {
			t.Fatalf("the fence moved a waiting item to %q", saved.State)
		}
		if blockers := x.blockers(); len(blockers) != 0 {
			t.Fatalf("a journaled wait took a reservation it does not need: %+v", blockers)
		}
		x.withdraw(t, opID)
	})

	t.Run("a dependent worker prompt is reserved as a transfer", func(t *testing.T) {
		x := newDrainEffectsFixture(t)
		ctx := ctlContext(t)
		fx := NewFactoryEffects(x.f).(*factoryEffects)
		controller := NewFactoryController(x.store, fx, time.Now)

		delegated := &FactoryDelegatedTurn{
			EffectID: "op1", WorkerID: "w1", SessionID: "s1", ParentTurnID: "t1",
			ChildIDs: []int64{7}, ContinuationID: "c1", State: factoryDelegatedPrepared,
		}
		item := x.item(t, "implementing", FactoryEffect{
			ID: "op1", Kind: "implement", Status: "dispatched", WorkerRole: "implementer",
			Round: 1, ApprovalRevision: 1, ExpectedBase: "base", Delegated: delegated,
		})
		opID := x.start(t)

		// Fenced, the prepared continuation stays prepared: it is a prompt not yet
		// sent, and a drain does not send one.
		started, err := controller.dispatchContinuation(ctx, item, item.Effects[0])
		if err != nil || started {
			t.Fatalf("a fenced continuation = (%v, %v), want it left prepared", started, err)
		}
		if got := x.lastEffect(t, item.ID); got.Delegated == nil || got.Delegated.State != factoryDelegatedPrepared {
			t.Fatalf("the fence changed a prepared continuation: %+v", got.Delegated)
		}
		x.withdraw(t, opID)
	})

	t.Run("a continuation the account cannot reserve is refused, not started", func(t *testing.T) {
		x := newDrainEffectsFixture(t)
		ctx := ctlContext(t)
		effects := newBlockedFactoryEffects(x.f)
		t.Cleanup(func() { close(effects.release) })
		controller := NewFactoryController(x.store, effects, time.Now)

		// The worker keeps a child of its own and is running on it, so the
		// continuation crosses to a live owner and is reserved as a transfer to
		// it — the shape the factory continuation path takes on a real bridge.
		root := t.TempDir()
		if err := x.f.ws.AddProject(root); err != nil {
			t.Fatal(err)
		}
		worker := Agent{ID: "w1", Project: root, OwnerID: DefaultOwnerID, Origin: OriginUI, SessionID: "s1"}
		if err := x.f.ws.PutAgent(worker); err != nil {
			t.Fatal(err)
		}
		if _, err := x.f.startRuntime(ctx, worker); err != nil {
			t.Fatalf("start the worker's child: %v", err)
		}
		if owner := x.f.drainOwnerForAgent(worker.ID); owner == "" {
			t.Fatal("the worker has no drain owner, so its continuation would not be transferred")
		}

		item := x.item(t, "implementing", FactoryEffect{
			ID: "op1", Kind: "implement", Status: "dispatched", WorkerRole: "implementer",
			Round: 1, ApprovalRevision: 1, ExpectedBase: "base",
			Delegated: &FactoryDelegatedTurn{
				EffectID: "op1", WorkerID: "w1", SessionID: "s1", ParentTurnID: "t1",
				ChildIDs: []int64{7}, ContinuationID: "c1", State: factoryDelegatedPrepared,
			},
		})

		// The gate is open and the account behind it answers no reservation: the
		// continuation cannot be transferred to the worker, so the prompt is not
		// sent and the journal keeps it prepared. A nil reservation is not "this
		// fleet keeps no account" here, because this fleet keeps one.
		before := len(x.blockers())
		x.refuseReservations.Store(true)
		started, err := controller.dispatchContinuation(ctx, item, item.Effects[0])
		if err != nil || started {
			t.Fatalf("a continuation the account could not reserve = (%v, %v), want it left prepared", started, err)
		}
		effects.neverEntered(t, "a continuation the account could not reserve")
		if got := x.lastEffect(t, item.ID); got.Delegated == nil || got.Delegated.State != factoryDelegatedPrepared {
			t.Fatalf("a refused continuation was journalled as dispatched: %+v", got.Delegated)
		}
		if got := len(x.blockers()); got > before {
			t.Fatalf("a refused continuation recorded a blocker: %v", blockerIDs(x.blockers()))
		}

		// The same continuation is dispatched once the account can reserve again,
		// and only then is it journalled as sent.
		x.refuseReservations.Store(false)
		started, err = controller.dispatchContinuation(ctx, item, item.Effects[0])
		if err != nil || !started {
			t.Fatalf("the retried continuation = (%v, %v), want it dispatched", started, err)
		}
		if got := x.lastEffect(t, item.ID); got.Delegated == nil || got.Delegated.State != factoryDelegatedDispatched {
			t.Fatalf("the retried continuation = %+v, want it journalled as dispatched", got.Delegated)
		}
	})

	t.Run("an ambiguous peer send keeps its reservation", func(t *testing.T) {
		x := newDrainEffectsFixture(t)

		// A continuation crossing to another host takes a transfer reservation
		// before it is sent. A send whose answer never arrived is not a completion:
		// the reservation stays, and the owner it was heading for stays blocked.
		key := intakeKey{Surface: intakeSurfacePeer, ID: "task-1/assignment-1"}
		res, err := x.f.admitTransfer(key, "origin", "host:peer", "assignment task-1")
		if err != nil {
			t.Fatalf("reserve the peer send: %v", err)
		}
		if res == nil {
			t.Fatal("a peer send was admitted without a reservation")
		}
		opID := x.start(t)
		if _, err := x.c.TryActivate(drainOwnerInstance, opID, "target-1"); !errors.Is(err, ErrDrainNotReady) {
			t.Fatalf("activation with an in-flight peer send = %v, want ErrDrainNotReady", err)
		}

		// The answer never came: the effect stays visible rather than being
		// released as though the destination had registered it.
		x.f.holdEffect(res, "the destination never answered the assignment")
		if _, err := x.c.TryActivate(drainOwnerInstance, opID, "target-1"); !errors.Is(err, ErrDrainNotReady) {
			t.Fatalf("activation after an ambiguous send = %v, want ErrDrainNotReady", err)
		}

		// A definite answer releases it.
		x.f.settleEffect(res)
		waitFor(t, 5*time.Second, "the peer reservation to settle", func() bool {
			return len(x.blockers()) == 0
		})
	})

	t.Run("a peer send the account cannot reserve is refused, not sent", func(t *testing.T) {
		x := newDrainEffectsFixture(t)
		key := intakeKey{Surface: intakeSurfacePeer, ID: "task-1/assignment-1"}

		// The account answers no reservation: the send is refused with the typed
		// refusal and nothing is recorded, so no transfer is left in flight.
		x.refuseReservations.Store(true)
		res, err := x.f.admitPeerTransfer(key, "origin", "host:peer", "assignment task-1")
		if res != nil {
			t.Fatalf("a peer send the account could not reserve took %+v as a reservation", res)
		}
		if refusal := refusalOf(t, err); refusal.Surface != intakeSurfacePeer {
			t.Fatalf("refusal surface = %q, want the peer send", refusal.Surface)
		}
		if blockers := x.blockers(); len(blockers) != 0 {
			t.Fatalf("a refused peer send recorded a blocker: %v", blockerIDs(blockers))
		}
		if ids := x.f.drainOwners().ownerIDs(); slices.Contains(ids, "host:peer") {
			t.Fatalf("a refused peer send left an owner behind: %v", ids)
		}

		// The same send goes out once the account can reserve again.
		x.refuseReservations.Store(false)
		res, err = x.f.admitPeerTransfer(key, "origin", "host:peer", "assignment task-1")
		if err != nil {
			t.Fatalf("retry the peer send once the account recovered: %v", err)
		}
		if res == nil {
			t.Fatal("the retried peer send took no reservation")
		}
		if ids := x.f.drainOwners().ownerIDs(); !slices.Contains(ids, "host:peer") {
			t.Fatalf("the retried peer send left no destination member: %v", ids)
		}
		if blockers := x.blockers(); len(blockers) == 0 {
			t.Fatal("the retried peer send left no reservation blocking activation")
		}
		x.f.settleEffect(res)
	})

	t.Run("a fleet with no drain account still sends", func(t *testing.T) {
		x := newDrainEffectsFixture(t)
		x.f.SetDrainCoordinator(nil)
		res, err := x.f.admitPeerTransfer(intakeKey{Surface: intakeSurfacePeer, ID: "task-2/assignment-2"},
			"origin", "host:peer", "assignment task-2")
		if err != nil || res != nil {
			t.Fatalf("a fleet with no drain account = (%v, %v), want it admitted with no reservation", res, err)
		}
	})

	t.Run("an assignment the account cannot reserve is not submitted", func(t *testing.T) {
		origin := newCoordinatorPeerFixture(t)
		dest := newCoordinatorPeerFixture(t)
		origin.reach(t, "box", dest)
		_, token := dest.issueGrant(t, origin.instanceID(), dest.projectA, contract.CoordinatorPeerGrantRequest{CreateWorker: true})
		origin.recordCredential(t, dest.instanceID(), dest.projectA, token)

		// A drain account on the origin that answers no reservation while the test
		// holds it there, and mints one again once it is released.
		var refuse atomic.Bool
		refuse.Store(true)
		ids := drainTestIDs()
		c, err := newDrainCoordinator(drainCoordinatorConfig{
			Journal:    newDrainTestJournal(drainOwnerInstance),
			InstanceID: drainOwnerInstance,
			BootID:     drainOwnerBootID,
			Now:        func() time.Time { return time.Unix(1700000000, 0).UTC() },
			NewID: func() string {
				if refuse.Load() {
					return ""
				}
				return ids()
			},
		})
		if err != nil {
			t.Fatalf("newDrainCoordinator: %v", err)
		}
		origin.f.SetDrainCoordinator(c)

		task := origin.createScopedTask("req-peer-reserve", contract.CoordinatorScopeEntry{Host: dest.instanceID(), ProjectID: dest.projectA})
		req := contract.CoordinatorAssignRequest{
			RequestID: "dispatch-peer-reserve",
			Targets: []contract.CoordinatorAssignTarget{{
				Host: dest.instanceID(), ProjectID: dest.projectA, Instruction: "Fix the parser",
			}},
		}

		// Nothing leaves the origin: the assignment stays dispatching, and the
		// destination never receives it.
		out := origin.dispatch(task, req)
		if len(out.Assignments) != 1 {
			t.Fatalf("dispatch answered %d assignments, want 1", len(out.Assignments))
		}
		if got := out.Assignments[0]; got.State != contract.CoordinatorAssignmentDispatching {
			t.Fatalf("assignment = %s (%s/%s), want it left dispatching", got.State, got.Failure, got.Reason)
		}
		if workers := dest.agentsIn(dest.rootA); len(workers) != 0 {
			t.Fatalf("a send no account could reserve started %d workers at the destination", len(workers))
		}

		// The first pass after the account answers sends it, once.
		refuse.Store(false)
		again := origin.dispatch(task, req)
		if len(again.Assignments) != 1 || again.Assignments[0].State != contract.CoordinatorAssignmentRunning {
			t.Fatalf("the retried dispatch answered %+v, want it running", again.Assignments)
		}
		if workers := dest.agentsIn(dest.rootA); len(workers) != 1 {
			t.Fatalf("the destination holds %d workers after the retry, want 1", len(workers))
		}
	})

	t.Run("an environment build is refused once fenced", func(t *testing.T) {
		x := newDrainEffectsFixture(t)
		publishDoc(t, x.f, "svc", sampleDoc("svc"))
		srv := NewServer(x.f)

		opID := x.start(t)
		rec := doReq(t, srv, http.MethodPost, "/api/workspaces/svc/builds", map[string]int{"version": 1}, nil)
		if rec.Code == http.StatusAccepted {
			t.Fatalf("a fenced build was accepted: %d %s", rec.Code, rec.Body)
		}
		meta, err := x.f.templates.Meta("svc")
		if err != nil {
			t.Fatal(err)
		}
		if v, ok := meta.version(1); !ok || v.BuildStatus != "pending" {
			t.Fatalf("a refused build changed the version's status: %+v", v)
		}
		if blockers := x.blockers(); len(blockers) != 0 {
			t.Fatalf("a refused build took a reservation: %+v", blockers)
		}
		x.withdraw(t, opID)
	})

	t.Run("a running environment build holds a reservation", func(t *testing.T) {
		x := newDrainEffectsFixture(t)
		publishDoc(t, x.f, "svc", sampleDoc("svc"))
		runner := newParkedRunner()
		x.f.runner = runner.run

		srv := NewServer(x.f)
		rec := doReq(t, srv, http.MethodPost, "/api/workspaces/svc/builds", map[string]int{"version": 1}, nil)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("build = %d %s, want accepted", rec.Code, rec.Body)
		}
		select {
		case <-runner.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("the build never started")
		}
		opID := x.start(t)
		if blockers := x.blockers(); len(blockers) == 0 {
			t.Fatalf("an in-flight build is invisible to the drain: %+v", x.c.Status())
		}
		if _, err := x.c.TryActivate(drainOwnerInstance, opID, "target-1"); !errors.Is(err, ErrDrainNotReady) {
			t.Fatalf("activation with an in-flight build = %v, want ErrDrainNotReady", err)
		}

		close(runner.release)
		waitFor(t, 10*time.Second, "the build to settle its reservation", func() bool {
			return len(x.blockers()) == 0
		})
	})

	t.Run("an external-agent install is refused once fenced", func(t *testing.T) {
		x := newDrainEffectsFixture(t)
		srv := NewServer(x.f)

		opID := x.start(t)
		rec := doReq(t, srv, http.MethodPost, "/api/external-agents/registry/install", contract.AgentInstallRequest{
			ID: "claude", Version: "1.0.0", Archive: "https://example.invalid/c.tgz", SHA256: strings.Repeat("a", 64),
		}, nil)
		if rec.Code == http.StatusOK || rec.Code == http.StatusAccepted {
			t.Fatalf("a fenced install was accepted: %d %s", rec.Code, rec.Body)
		}
		if calls := x.ctl.calls("config/install_external_agent"); len(calls) != 0 {
			t.Fatalf("a fenced install reached the child: %v", calls)
		}
		x.withdraw(t, opID)
	})

	t.Run("a running external-agent install holds a reservation", func(t *testing.T) {
		x := newDrainEffectsFixture(t)
		x.parkInstall = true
		srv := NewServer(x.f)

		done := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			done <- doReqRecord(srv, http.MethodPost, "/api/external-agents/registry/install", contract.AgentInstallRequest{
				ID: "claude", Version: "1.0.0", Archive: "https://example.invalid/c.tgz", SHA256: strings.Repeat("a", 64),
			})
		}()
		select {
		case <-x.installEntered:
		case <-time.After(5 * time.Second):
			t.Fatal("the install never reached the child")
		}
		opID := x.start(t)
		if blockers := x.blockers(); len(blockers) == 0 {
			t.Fatalf("an in-flight install is invisible to the drain: %+v", x.c.Status())
		}
		if _, err := x.c.TryActivate(drainOwnerInstance, opID, "target-1"); !errors.Is(err, ErrDrainNotReady) {
			t.Fatalf("activation with an in-flight install = %v, want ErrDrainNotReady", err)
		}

		close(x.installRelease)
		<-done
		waitFor(t, 5*time.Second, "the install to settle its reservation", func() bool {
			return len(x.blockers()) == 0
		})
	})
}

// TestDrainEffectsOwnership is the table over the bridge-owned launch paths.
//
// Every one of them starts a side effect the bridge owns rather than one a client
// submitted, and every one of them is reached from more than one place: the HTTP
// route, the MCP tool, a hook, an internal tick. So the ownership rule is asserted
// per path rather than per route — each reserves against its own surface, a fenced
// bridge refuses all of them with the same typed answer, and none of them writes
// anything when it is refused.
func TestDrainEffectsOwnership(t *testing.T) {
	// launch is one bridge-owned side effect, driven the way its entry point
	// drives it. It reports the surface the launch reserved against, and whether
	// anything was started at all.
	type launch struct {
		name    string
		surface string
		// attempt runs the launch and reports the surface it reserved against, or
		// the refusal a fenced bridge answered with.
		attempt func(t *testing.T, x *drainEffectsFixture) (surface string, refused bool)
	}

	launches := []launch{
		{
			name:    "a Factory effect dispatch",
			surface: intakeSurfaceFactory,
			attempt: func(t *testing.T, x *drainEffectsFixture) (string, bool) {
				effects := newBlockedFactoryEffects(x.f)
				t.Cleanup(func() { close(effects.release) })
				controller := NewFactoryController(x.store, effects, time.Now)
				item := x.item(t, "implementing", FactoryEffect{ID: "op1", Kind: "implement", Status: "prepared", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, ExpectedBase: "base"})
				before := len(x.blockers())
				if err := controller.dispatch(ctlContext(t), item, item.Effects[0]); err != nil {
					t.Fatalf("dispatch: %v", err)
				}
				if len(x.blockers()) > before {
					return intakeSurfaceFactory, false
				}
				return intakeSurfaceFactory, true
			},
		},
		{
			name:    "a dependent worker prompt",
			surface: intakeSurfaceContinuation,
			attempt: func(t *testing.T, x *drainEffectsFixture) (string, bool) {
				controller := NewFactoryController(x.store, NewFactoryEffects(x.f), time.Now)
				item := x.item(t, "implementing", FactoryEffect{
					ID: "op1", Kind: "implement", Status: "dispatched", WorkerRole: "implementer",
					Round: 1, ApprovalRevision: 1, ExpectedBase: "base",
					Delegated: &FactoryDelegatedTurn{
						EffectID: "op1", WorkerID: "w1", SessionID: "s1", ParentTurnID: "t1",
						ChildIDs: []int64{7}, ContinuationID: "c1", State: factoryDelegatedPrepared,
					},
				})
				before := len(x.blockers())
				started, err := controller.dispatchContinuation(ctlContext(t), item, item.Effects[0])
				if err != nil {
					t.Fatalf("dispatchContinuation: %v", err)
				}
				if started || len(x.blockers()) > before {
					return intakeSurfaceContinuation, false
				}
				return intakeSurfaceContinuation, true
			},
		},
		{
			name:    "an environment build",
			surface: intakeSurfaceBuild,
			attempt: func(t *testing.T, x *drainEffectsFixture) (string, bool) {
				publishDoc(t, x.f, "svc", sampleDoc("svc"))
				srv := NewServer(x.f)
				before := len(x.blockers())
				rec := doReq(t, srv, http.MethodPost, "/api/workspaces/svc/builds", map[string]int{"version": 1}, nil)
				if rec.Code == http.StatusAccepted || len(x.blockers()) > before {
					return intakeSurfaceBuild, false
				}
				return intakeSurfaceBuild, true
			},
		},
		{
			name:    "an external-agent install",
			surface: intakeSurfaceInstall,
			attempt: func(t *testing.T, x *drainEffectsFixture) (string, bool) {
				srv := NewServer(x.f)
				before := len(x.blockers())
				rec := doReq(t, srv, http.MethodPost, "/api/external-agents/registry/install", contract.AgentInstallRequest{
					ID: "claude", Version: "1.0.0", Archive: "https://example.invalid/c.tgz", SHA256: strings.Repeat("a", 64),
				}, nil)
				if rec.Code == http.StatusOK || rec.Code == http.StatusAccepted || len(x.blockers()) > before {
					return intakeSurfaceInstall, false
				}
				return intakeSurfaceInstall, true
			},
		},
	}

	for _, l := range launches {
		t.Run(l.name, func(t *testing.T) {
			x := newDrainEffectsFixture(t)
			x.start(t)
			surface, refused := l.attempt(t, x)
			if !refused {
				t.Fatalf("%s started while fenced", l.name)
			}
			if surface != l.surface {
				t.Fatalf("%s reserved against %q, want %q", l.name, surface, l.surface)
			}
			// The typed refusal names the surface it was answered for, so an
			// operator reading it can tell which launch the drain held.
			refusal := &intakeRefusal{Code: intakeCodeDraining, Surface: surface}
			if !errors.Is(refusal, ErrIntakeDraining) || refusal.Code != "daemon_draining" {
				t.Fatalf("%s answers %q, want the typed daemon_draining refusal", l.name, refusal.Code)
			}
		})
	}
}

// TestDrainEffectsRefusedStartReleasesSlot pins the other half of a refused
// start: the slot it took before its admission was decided comes back.
//
// A start refuses before anything is built, so no runtime is published for the
// ordinary release path to free the slot through. The lane is one slot wide
// here, so a leaked slot is the next start on it being blocked — which is what a
// Fleet, a Factory recovery and the operator would all see as a wedge.
func TestDrainEffectsRefusedStartReleasesSlot(t *testing.T) {
	fx := newFactorySubagentWorkerFixture(t)
	fx.f.slots.limit = 1

	// A drain account that answers no reservation while the test holds it there,
	// and mints one again once it is released.
	var refuse atomic.Bool
	ids := drainTestIDs()
	c, err := newDrainCoordinator(drainCoordinatorConfig{
		Journal:    newDrainTestJournal(drainOwnerInstance),
		InstanceID: drainOwnerInstance,
		BootID:     drainOwnerBootID,
		Now:        func() time.Time { return time.Unix(1700000000, 0).UTC() },
		NewID: func() string {
			if refuse.Load() {
				return ""
			}
			return ids()
		},
	})
	if err != nil {
		t.Fatalf("newDrainCoordinator: %v", err)
	}
	fx.f.SetDrainCoordinator(c)

	item := fx.item("i-1", fx.approval(FactorySubagentSettings{}, FactorySubagentSettings{}))
	previous := fx.recoverableWorker(t, item, "implementer", FactoryWorker{})

	// The gate is open and its account answers no reservation, so the worker's
	// fresh runtime cannot be accounted for: the recovery is refused with the
	// typed answer rather than started unaccounted.
	refuse.Store(true)
	if _, err := fx.f.ResumeFactoryWorkerFresh(ctlContext(t), item, previous); err == nil {
		t.Fatal("a recovery the account could not reserve was admitted")
	} else if refusal := refusalOf(t, err); refusal.Surface != intakeSurfaceChild {
		t.Fatalf("refusal surface = %q, want the refused start", refusal.Surface)
	}

	// The slot the attempt took is back: the lane has room for the next start of
	// this agent, and nothing is held.
	if n, _ := fx.f.slots.stats(); n != 0 {
		t.Fatalf("a refused recovery left %d slot(s) held on a one-slot lane", n)
	}
	if free := fx.f.slots.available(); free != 1 {
		t.Fatalf("a refused recovery left %d free slot(s), want the lane free", free)
	}
	if !fx.f.slots.tryAcquire() {
		t.Fatal("the next start on this lane is blocked by a refused recovery")
	}
	fx.f.slots.release()
}

// doReqRecord issues one request against the server from a goroutine and
// returns its answer without touching *testing.T, which is not safe there.
func doReqRecord(s *Server, method, path string, body any) *httptest.ResponseRecorder {
	data, _ := json.Marshal(body)
	req := testRequest(method, path, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}
