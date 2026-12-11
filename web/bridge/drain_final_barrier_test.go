package bridge

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"marshal/web/bridge/contract"
	"marshal/web/bridge/drainstate"
)

// finalBarrierFixture is the daemon the final barrier decides for, in the shape
// the design describes: the instance's coordinator installed, two project roots
// with a turn in flight, the fleet's own records of those agents idle, and a
// webbridge build on disk a passive sweep would restart.
//
// The two views are deliberately not the same. A fleet count of idle agents, or
// a project/state that has gone quiet, is exactly what the old check read as "no
// work"; the coordinator's owners are what actually hold the restart.
type finalBarrierFixture struct {
	*drainOwnerFixture
	// t is the fixture's test, so its helpers can fail the test they belong to
	// rather than taking one as an argument everywhere.
	t     *testing.T
	roots []string
	// owned is the agent spawned on each root, in root order.
	owned []string
	// bin is the daemon's own executable, recorded so a replacement is a build
	// a passive sweep restarts into (decision 3).
	bin string
}

// newFinalBarrierFixture builds the fixture with one idle fleet record on each of
// two project roots.
func newFinalBarrierFixture(t *testing.T) *finalBarrierFixture {
	t.Helper()
	x := &finalBarrierFixture{drainOwnerFixture: newDrainOwnerFixture(t)}
	x.bin = p6Script(t, p6Dir(t), "webbridge", "#!/bin/sh\necho webbridge test-old\n")
	if err := x.f.SetOwnBinary(x.bin); err != nil {
		t.Fatalf("SetOwnBinary: %v", err)
	}
	x.f.checkBuild = func(context.Context, string) (string, error) { return "test-new", nil }
	for i := 0; i < 2; i++ {
		root := t.TempDir()
		id, err := x.f.Spawn(ctlContext(t), root, SpawnOptions{Name: "worker"})
		if err != nil {
			t.Fatalf("spawn the worker on %s: %v", root, err)
		}
		x.roots = append(x.roots, filepath.Clean(root))
		x.owned = append(x.owned, id)
	}
	return x
}

// projectState sets what one root's child answers project/state, which is the
// fleet's own, incomplete view of the work on it.
func (x *finalBarrierFixture) projectState(agentID string, busy, stale []string) {
	fa := x.fake(agentID)
	if fa == nil {
		x.t.Fatalf("no project child serves agent %s", agentID)
	}
	state := map[string]any{"version": "v1"}
	if len(busy) > 0 {
		state["busy"] = busy
	}
	if len(stale) > 0 {
		state["stale"] = stale
	}
	fa.mu.Lock()
	fa.results["project/state"] = state
	fa.mu.Unlock()
}

// gate sets what the owner's process reports about its drain gate: the
// coordinator's view of the work.
func (x *finalBarrierFixture) gate(agentID, gate string, running int) {
	g := x.drainOwnerFixture.gate(agentID)
	if g == nil {
		x.t.Fatalf("no drain gate serves agent %s", agentID)
	}
	g.set(gate, running)
}

// busy makes one root hold a turn in both views.
func (x *finalBarrierFixture) busy(agentID, line string) {
	x.projectState(agentID, []string{line}, nil)
	x.gate(agentID, "draining", 1)
}

// idle makes one root quiet in both views.
func (x *finalBarrierFixture) idle(agentID string) {
	x.projectState(agentID, nil, nil)
	x.gate(agentID, "drained", 0)
}

// startDrain records an explicit request and installs its gates, which is what
// seals the owner set: an owner set the fleet has not declared complete is
// never an empty one (SealOwners).
func (x *finalBarrierFixture) startDrain(t *testing.T, pair drainstate.Pair) string {
	t.Helper()
	st, err := x.c.Start(drainOwnerInstance, pair, drainRunningPair, 0)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if asked := x.f.InstallDrainGates(ctlContext(t)); len(asked) != len(x.roots) {
		t.Fatalf("the drain asked %d owners for their gate, want %d: %v", len(asked), len(x.roots), asked)
	}
	return st.OperationID
}

// cancels counts every cancellation any of the fixture's processes were sent.
// A drain never ends work to get its way.
func (x *finalBarrierFixture) cancels() int {
	x.drainOwnerFixture.mu.Lock()
	fakes := make([]*fakeAgent, 0, len(x.gates))
	for fa := range x.gates {
		fakes = append(fakes, fa)
	}
	x.drainOwnerFixture.mu.Unlock()
	n := 0
	for _, fa := range fakes {
		for _, method := range []string{"session/cancel", "session/close", "session/discard"} {
			n += fakeCalls(fa, method)
		}
	}
	return n
}

// reservations is how much admitted work the coordinator still holds.
func (x *finalBarrierFixture) reservations() int {
	x.c.mu.Lock()
	defer x.c.mu.Unlock()
	return len(x.c.reservations)
}

// generations is the number of processes one root's child has run.
func (x *finalBarrierFixture) generations(root string) int {
	x.drainOwnerFixture.mu.Lock()
	fa := x.byRoot[filepath.Clean(root)]
	x.drainOwnerFixture.mu.Unlock()
	if fa == nil {
		x.t.Fatalf("no child was built for %s", root)
	}
	return fa.generations()
}

// awaitProgress reads one line from a restart request, bounded so a request that
// never answers fails rather than hangs.
func awaitProgress(t *testing.T, lines <-chan DaemonRestartProgress) DaemonRestartProgress {
	t.Helper()
	select {
	case line := <-lines:
		return line
	case <-time.After(10 * time.Second):
		t.Fatal("the restart request answered nothing")
		return DaemonRestartProgress{}
	}
}

// TestDrainFinalBarrier holds every safe restart to one decision: the
// coordinator's, taken over a complete owner set with nothing admitted but
// unaccounted for (docs/daemon/durable-restart-drain.md, "Closing the last
// race"). A drain is durable, it never cancels work, a passive sweep acts on
// nothing it does not own, and an explicit force request is recorded as an
// override rather than as a drain that ran to completion.
func TestDrainFinalBarrier(t *testing.T) {
	// A replaced webbridge build and a replacement marshal build are the two
	// paths a sweep acts on.
	replaceOwn := func(t *testing.T, x *finalBarrierFixture) {
		t.Helper()
		replaceOwnBinary(t, x.bin, "#!/bin/sh\necho webbridge test-new, a longer build\n")
	}

	t.Run("two busy roots decide once", func(t *testing.T) {
		shortRestartInterval(t)
		x := newFinalBarrierFixture(t)
		f, c := x.f, x.c
		ctx := ctlContext(t)
		for _, id := range x.owned {
			x.busy(id, "a run in s-1")
		}

		opID := x.startDrain(t, drainTestPair("target-1"))
		// Installing every gate and declaring the owner set complete is what
		// lets the operation leave `installing`: activation over an owner set
		// nobody sealed is refused, because silence is not an empty world.
		if st := c.Status(); st.Phase != contract.DrainPhaseDraining {
			t.Fatalf("phase after the gates were installed = %q, want %q", st.Phase, contract.DrainPhaseDraining)
		}
		if _, err := c.TryActivate(drainOwnerInstance, opID, "target-1"); !errors.Is(err, ErrDrainNotReady) {
			t.Fatalf("activation while both roots are busy = %v, want ErrDrainNotReady", err)
		}

		// A restart asked for over the socket waits for the operation, and says
		// which work holds it.
		reqCtx, stop := context.WithCancel(ctx)
		defer stop()
		lines := make(chan DaemonRestartProgress, 8)
		go func() {
			_ = f.requestRestart(reqCtx, false, func(line DaemonRestartProgress) {
				select {
				case lines <- line:
				default:
				}
			})
		}()
		waiting := awaitProgress(t, lines)
		if waiting.Restarting || waiting.Error != "" {
			t.Fatalf("the request answered %+v, want a waiting line", waiting)
		}
		if len(waiting.WaitingFor) == 0 {
			t.Fatal("the waiting line names nothing holding the restart")
		}
		noSelfRestart(t, f)

		// Both turns finish. The children are idle in the fleet's own view and
		// in the coordinator's alike, so the next attempt may take the decision.
		for _, id := range x.owned {
			x.idle(id)
		}

		sr := awaitSelfRestart(t, f)
		if sr.DrainID != opID || sr.Target != "target-1" {
			t.Fatalf("SelfRestart = %+v, want the decision for %s on target-1", sr, opID)
		}
		noSelfRestart(t, f)

		// Zero cancellations: the drain let the work finish.
		if n := x.cancels(); n != 0 {
			t.Fatalf("%d cancellations were sent during the drain, want none", n)
		}
		// Zero unowned work after the final check: every owner sealed, nothing
		// reserved, and one committed decision.
		st := c.Status()
		if st.Phase != contract.DrainPhaseActivating {
			t.Fatalf("phase after the decision = %q, want %q", st.Phase, contract.DrainPhaseActivating)
		}
		if len(st.Blockers) != 0 {
			t.Fatalf("blockers after the decision = %+v, want none", st.Blockers)
		}
		if n := x.reservations(); n != 0 {
			t.Fatalf("%d admission reservations outlived the decision", n)
		}
	})

	t.Run("a force restart is recorded as an override", func(t *testing.T) {
		shortRestartInterval(t)
		x := newFinalBarrierFixture(t)
		f, c := x.f, x.c
		for _, id := range x.owned {
			x.busy(id, "a run in s-1")
		}
		opID := x.startDrain(t, drainTestPair("target-1"))

		lines := make(chan DaemonRestartProgress, 4)
		if err := f.requestRestart(ctlContext(t), true, func(line DaemonRestartProgress) {
			select {
			case lines <- line:
			default:
			}
		}); err != nil {
			t.Fatalf("force restart: %v", err)
		}
		if line := awaitProgress(t, lines); !line.Restarting {
			t.Fatalf("the force request answered %+v, want a restart", line)
		}
		sr := awaitSelfRestart(t, f)
		if sr.DrainID != "" || sr.Target != "" {
			t.Fatalf("a forced restart handed a drain decision to the main loop: %+v", sr)
		}
		// The durable outcome says a person overrode the drain; it does not read
		// as a drain that settled.
		st := c.Status()
		if st.OperationID != opID {
			t.Fatalf("the overridden operation = %q, want %q", st.OperationID, opID)
		}
		if st.Phase != contract.DrainPhaseOverridden {
			t.Fatalf("durable phase after a forced restart = %q, want %q", st.Phase, contract.DrainPhaseOverridden)
		}
		// Admission stays shut through the shutdown that follows.
		if !f.drainOwners().busy() {
			t.Fatal("admission reopened between the force decision and the shutdown")
		}
		if n := x.cancels(); n != 0 {
			t.Fatalf("%d cancellations were sent by the forced restart, want none", n)
		}
	})

	t.Run("a withdrawal suppresses the passive restart for its build", func(t *testing.T) {
		x := newFinalBarrierFixture(t)
		f, c := x.f, x.c
		ctx := ctlContext(t)
		replaceOwn(t, x)
		// The build on disk is the target the operation asks for, so the version
		// the passive sweep detects is the one the withdrawn operation names.
		pair := drainstate.Pair{ID: "target-1", Version: "test-new",
			Digest: "sha256:bridge-target-1", HostDigest: "sha256:host-target-1"}
		opID := x.startDrain(t, pair)

		// The fleet's own view is idle while the owners still hold the turn: a
		// passive sweep must neither recycle a child nor restart on that view.
		for _, id := range x.owned {
			x.projectState(id, nil, []string{"a new marshal build"})
			x.gate(id, "draining", 1)
		}
		f.SweepRestarts(ctx, time.Now())
		noSelfRestart(t, f)
		for _, root := range x.roots {
			if gen := x.generations(root); gen != 1 {
				t.Fatalf("the sweep recycled the child of %s a drain owns: generation %d", root, gen)
			}
		}

		// The operator withdraws instead, and every owner thaws.
		if _, err := c.Withdraw(drainOwnerInstance, opID); err != nil {
			t.Fatalf("Withdraw: %v", err)
		}
		f.ThawDrainGates(ctx)
		if st := c.Status(); st.Phase != contract.DrainPhaseWithdrawn {
			t.Fatalf("phase after the withdrawal settled = %q, want %q", st.Phase, contract.DrainPhaseWithdrawn)
		}

		// The build the withdrawn operation named stays suppressed: a passive
		// sweep does not pick it up.
		f.SweepRestarts(ctx, time.Now())
		noSelfRestart(t, f)

		// A different build is the other way to lift the suppression, and it is
		// the plain restart the daemon always performed.
		replaceOwnBinary(t, x.bin, "#!/bin/sh\necho webbridge other-new, a different build\n")
		f.checkBuild = func(context.Context, string) (string, error) { return "other-new", nil }
		f.SweepRestarts(ctx, time.Now())
		sr := awaitSelfRestart(t, f)
		if sr.DrainID != "" || sr.Target != "" {
			t.Fatalf("a passive restart claimed a drain decision: %+v", sr)
		}
	})

	t.Run("a drain suppresses the passive recycle of a stale child", func(t *testing.T) {
		x := newFinalBarrierFixture(t)
		f := x.f
		ctx := ctlContext(t)
		stale := x.owned[0]
		x.projectState(stale, nil, []string{"a new marshal build"})
		x.gate(stale, "drained", 0)
		x.busy(x.owned[1], "a run in s-1")
		x.startDrain(t, drainTestPair("target-1"))

		// A viewer is admitted to the stale child while the sweep runs: an
		// admission to existing work is served straight through.
		admitted := make(chan error, 1)
		go func() {
			pc, err := f.projectChildFor(ctx, x.roots[0])
			if err != nil {
				admitted <- err
				return
			}
			if pc.child == nil {
				admitted <- errors.New("the admitted child has no process")
				return
			}
			admitted <- nil
		}()
		f.SweepRestarts(ctx, time.Now())
		if err := <-admitted; err != nil {
			t.Fatalf("a viewer admission during the drain: %v", err)
		}
		if gen := x.generations(x.roots[0]); gen != 1 {
			t.Fatalf("the sweep recycled a child a drain owns: generation %d", gen)
		}
		if n := x.cancels(); n != 0 {
			t.Fatalf("%d cancellations were sent by the sweep, want none", n)
		}
	})

	t.Run("a continuation after an empty acknowledgement holds activation", func(t *testing.T) {
		x := newFinalBarrierFixture(t)
		f, c := x.f, x.c
		for _, id := range x.owned {
			x.idle(id)
		}
		opID := x.startDrain(t, drainTestPair("target-1"))
		if st := c.Status(); len(st.Blockers) != 0 {
			t.Fatalf("blockers with both roots idle = %+v, want none", st.Blockers)
		}

		// The destination reported itself empty a moment ago; a continuation is
		// in flight to it, so its empty answer no longer stands.
		d := f.drainOwners()
		res, err := d.transferReserved(drainOwnerProject(x.roots[0]), drainOwnerProject(x.roots[1]), "project")
		if err != nil {
			t.Fatalf("reserving the continuation: %v", err)
		}
		if res == nil {
			t.Fatal("the continuation was admitted without a reservation")
		}
		if decision := f.restartBarrier(ctlContext(t), false, "v-target-1"); decision.Committed || len(decision.Waiting) == 0 {
			t.Fatalf("the barrier decided %+v with a continuation in flight, want it held", decision)
		}

		// The destination registers the work, so the parent releases the
		// continuation and the decision is taken once.
		d.finish(res)
		decision := f.restartBarrier(ctlContext(t), false, "v-target-1")
		if !decision.Committed {
			t.Fatalf("the barrier after the continuation landed = %+v, want a committed decision", decision)
		}
		if decision.DrainID != opID || decision.Target != "target-1" {
			t.Fatalf("the decision = %+v, want %s on target-1", decision, opID)
		}
		if n := x.reservations(); n != 0 {
			t.Fatalf("%d reservations were left behind", n)
		}
	})

	t.Run("the legacy wait stays connection-scoped", func(t *testing.T) {
		shortRestartInterval(t)
		x := newFinalBarrierFixture(t)
		f := x.f
		for _, id := range x.owned {
			x.busy(id, "a run in s-1")
		}

		// No drain operation is recorded: this is the plain restart, and its wait
		// belongs to the requesting connection.
		reqCtx, stop := context.WithCancel(ctlContext(t))
		lines := make(chan DaemonRestartProgress, 8)
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = f.requestRestart(reqCtx, false, func(line DaemonRestartProgress) {
				select {
				case lines <- line:
				default:
				}
			})
		}()
		if line := awaitProgress(t, lines); line.Restarting || len(line.WaitingFor) == 0 {
			t.Fatalf("the request answered %+v, want a waiting line", line)
		}
		// The client goes away; nothing restarts, and no operation was recorded
		// behind its back.
		stop()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("the request outlived its connection")
		}
		noSelfRestart(t, f)
		if st := x.c.Status(); st.OperationID != "" {
			t.Fatalf("a legacy request recorded a drain operation: %+v", st)
		}
	})

	t.Run("an explicit request ignores a quiet viewer", func(t *testing.T) {
		shortRestartInterval(t)
		x := newFinalBarrierFixture(t)
		f := x.f
		ctx := ctlContext(t)

		// Someone is watching the first root, and was active a moment ago: a
		// passive restart would wait for a quiet moment. An explicit drain never
		// does.
		pc, err := f.projectChildFor(ctx, x.roots[0])
		if err != nil {
			t.Fatalf("projectChildFor: %v", err)
		}
		agent, ok := f.ws.Agent(x.owned[0])
		if !ok {
			t.Fatalf("agent %s was not recorded", x.owned[0])
		}
		sid := agent.SessionID
		if sid == "" || !pc.reg.attachViewer(sid) {
			t.Fatal("the session was not tracked, so nothing would be watching")
		}
		pc.reg.touch(sid)
		for _, id := range x.owned {
			x.idle(id)
		}
		opID := x.startDrain(t, drainTestPair("target-1"))

		lines := make(chan DaemonRestartProgress, 8)
		go func() {
			_ = f.requestRestart(ctx, false, func(line DaemonRestartProgress) {
				select {
				case lines <- line:
				default:
				}
			})
		}()
		sr := awaitSelfRestart(t, f)
		if sr.DrainID != opID || sr.Target != "target-1" {
			t.Fatalf("SelfRestart = %+v, want the decision for %s", sr, opID)
		}
	})
}

// TestRestartBarrierNeverCancelsWork is the invariant behind the fixture's zero
// count: the decision path is read-only over the fleet, and neither the barrier
// nor a withheld decision ends a session or a turn.
func TestRestartBarrierNeverCancelsWork(t *testing.T) {
	x := newFinalBarrierFixture(t)
	f := x.f
	for _, id := range x.owned {
		x.busy(id, "a run in s-1")
	}
	opID := x.startDrain(t, drainTestPair("target-1"))

	decision := f.restartBarrier(ctlContext(t), false, "v-target-1")
	if decision.Committed || decision.Legacy {
		t.Fatalf("the barrier decided %+v for a busy fleet, want it held", decision)
	}
	if st := x.c.Status(); st.OperationID != opID || st.Phase != contract.DrainPhaseDraining {
		t.Fatalf("the barrier changed the operation: %+v", st)
	}
	if n := x.cancels(); n != 0 {
		t.Fatalf("%d cancellations were sent by a withheld decision, want none", n)
	}
}

// TestRestartDecisionsAreSerialized fails the fixture's "one decision" claim
// from the other side: a second attempt over a committed activation is refused
// with the state the first one committed, never a second outcome.
func TestRestartDecisionsAreSerialized(t *testing.T) {
	x := newFinalBarrierFixture(t)
	f, c := x.f, x.c
	for _, id := range x.owned {
		x.idle(id)
	}
	opID := x.startDrain(t, drainTestPair("target-1"))

	first := f.restartBarrier(ctlContext(t), false, "v-target-1")
	if !first.Committed || first.DrainID != opID {
		t.Fatalf("the first decision = %+v, want %s committed", first, opID)
	}
	second := f.restartBarrier(ctlContext(t), false, "v-target-1")
	if second.Committed {
		t.Fatalf("a second decision was taken: %+v", second)
	}
	if _, err := c.TryActivate(drainOwnerInstance, opID, "target-1"); !errors.Is(err, ErrDrainActivating) {
		t.Fatalf("a repeated activation = %v, want ErrDrainActivating", err)
	}
	if n := x.reservations(); n != 0 {
		t.Fatalf("%d reservations were left behind", n)
	}
}
