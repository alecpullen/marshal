package bridge

// A durable restart drain that waited forever on a project owner with no child.
//
// On a real host a drain was requested to a staged pair. An agent turn and an
// admitted operation finished within minutes, and the third blocker never moved:
// "project <root>: installing its drain gate", for twenty minutes, with no
// process for that project at all. A project child is started on first attach and
// stopped after its last session closes, so its owner stays registered after the
// process is gone, and nothing ever proved it gone: the fleet read "no child" as
// a child that was recycling, asked nobody, and left the owner at `installing`.
// Withdrawing the drain stuck the same way, and only a forced restart got out.
//
// An owner whose child is not running holds no work and admits none, so it is
// accounted for the way a sealed one is. A child that starts later is still gated
// through the ordinary start path.

import (
	"io"
	"sync"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// childlessFixture is a drain fixture whose project children can be stopped the
// way the idle linger stops them, and killed the way a crash that cannot be
// respawned leaves them.
type childlessFixture struct {
	*drainOwnerFixture
	mu sync.Mutex
	// arming is the root whose child is being started, and fires the linger each
	// root's child armed, which a test runs when it wants the idle stop.
	arming string
	fires  map[string]func()
}

func newChildlessFixture(t *testing.T) *childlessFixture {
	t.Helper()
	x := &childlessFixture{drainOwnerFixture: newDrainOwnerFixture(t), fires: map[string]func(){}}
	// The linger is captured rather than timed, so a test stops an idle child at
	// the moment it chooses.
	x.f.afterFunc = func(_ time.Duration, fn func()) func() {
		x.mu.Lock()
		defer x.mu.Unlock()
		x.fires[x.arming] = fn
		return func() {}
	}
	return x
}

// start brings one project's child up, as the first attach does, and answers its
// root.
func (x *childlessFixture) start(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	x.startAt(t, root)
	return root
}

// startAt starts the child for a given root.
func (x *childlessFixture) startAt(t *testing.T, root string) {
	t.Helper()
	x.mu.Lock()
	x.arming = root
	x.mu.Unlock()
	if _, err := x.f.projectChildFor(ctlContext(t), root); err != nil {
		t.Fatalf("start a project child: %v", err)
	}
}

// idleStop is the linger firing for root's child: no session is tracked, so the
// child is stopped and forgotten.
func (x *childlessFixture) idleStop(t *testing.T, root string) {
	t.Helper()
	x.mu.Lock()
	fire := x.fires[root]
	x.mu.Unlock()
	if fire == nil {
		t.Fatalf("no linger was armed for %s", root)
	}
	fire()
	if child := x.f.drainChildFor(drainOwnerProject(root)); child != nil {
		t.Fatalf("the idle stop left a child for %s", root)
	}
}

// flakyTransport is a fake agent that cannot be started a second time, so a crash
// leaves a Child whose supervisor gave up: the Child is still there, and there is
// no process behind it.
type flakyTransport struct {
	*fakeAgent
	mu    sync.Mutex
	opens int
}

func (f *flakyTransport) Open() (io.WriteCloser, io.ReadCloser, io.ReadCloser, error) {
	f.mu.Lock()
	f.opens++
	n := f.opens
	f.mu.Unlock()
	if n > 1 {
		return nil, nil, nil, io.ErrClosedPipe
	}
	return f.fakeAgent.Open()
}

// crashForGood starts a project's child on a transport that cannot be respawned,
// kills it, and waits for the supervisor to give up.
func (x *childlessFixture) crashForGood(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	fa, gate := x.newFake()
	_ = gate
	x.f.newProjectChild = func(root, socket string) (*Child, error) {
		fa.mu.Lock()
		fa.results["session/files"] = map[string]any{"root": root, "entries": []any{}}
		fa.mu.Unlock()
		return &Child{Transport: &flakyTransport{fakeAgent: fa}}, nil
	}
	x.startAt(t, root)
	pc, err := x.f.projectChildFor(ctlContext(t), root)
	if err != nil {
		t.Fatalf("resolve the project child: %v", err)
	}
	fa.die()
	waitFor(t, 5*time.Second, "the child's supervisor to give up", func() bool { return pc.child.ended() })
	return root
}

// TestDrainDoesNotWaitOnAProjectWhoseChildHasStopped is the stuck drain: the
// project's child stopped idle, and its owner was left installing for good.
func TestDrainDoesNotWaitOnAProjectWhoseChildHasStopped(t *testing.T) {
	for _, tc := range []struct {
		name string
		// stopAfterRequest says whether the child stops after the drain was
		// requested, and before its gate was installed, rather than before.
		stopAfterRequest bool
	}{
		{"the child stopped before the request", false},
		{"the child stopped after the request, before its gate was installed", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newChildlessFixture(t)
			root := x.start(t)
			owner := drainOwnerProject(root)
			// A second project whose child is alive: it answers its own gate, and
			// is the owner the decision still has to be made over.
			liveRoot := x.start(t)

			if !tc.stopAfterRequest {
				x.idleStop(t, root)
			}
			opID := startDrain(t, x.drainOwnerFixture)
			if tc.stopAfterRequest {
				x.idleStop(t, root)
			}

			x.f.InstallDrainGates(ctlContext(t))
			st := x.c.Status()
			if st.Phase != contract.DrainPhaseDraining {
				t.Fatalf("phase = %q with blockers %v, want %q: an owner with no child holds no work",
					st.Phase, blockerIDs(drainBlockers(st)), contract.DrainPhaseDraining)
			}
			if b, ok := drainBlockers(st)[owner]; ok {
				t.Fatalf("the owner with no child still blocks: %+v", b)
			}
			if gate := drainMemberGate(x.f.drainOwners(), drainOwnerProject(liveRoot)); gate != drainGateSealed {
				t.Fatalf("the live owner's gate = %q, want %q", gate, drainGateSealed)
			}
			// The decision itself commits: everything was accounted for.
			if _, err := x.c.TryActivate(drainOwnerInstance, opID, "target-1"); err != nil {
				t.Fatalf("activation was refused over an owner with no child: %v", err)
			}
		})
	}
}

// TestDrainDoesNotWaitOnAProjectChildThatCrashedForGood is the other way a
// registered owner has no process: the child exited and could not be respawned, so
// the fleet still holds the Child and asking it can only fail.
func TestDrainDoesNotWaitOnAProjectChildThatCrashedForGood(t *testing.T) {
	x := newChildlessFixture(t)
	root := x.crashForGood(t)
	opID := startDrain(t, x.drainOwnerFixture)

	x.f.InstallDrainGates(ctlContext(t))
	st := x.c.Status()
	if st.Phase != contract.DrainPhaseDraining {
		t.Fatalf("phase = %q with blockers %v, want %q", st.Phase, blockerIDs(drainBlockers(st)), contract.DrainPhaseDraining)
	}
	if b, ok := drainBlockers(st)[drainOwnerProject(root)]; ok {
		t.Fatalf("the owner whose child crashed for good still blocks: %+v", b)
	}
	if _, err := x.c.TryActivate(drainOwnerInstance, opID, "target-1"); err != nil {
		t.Fatalf("activation was refused over an owner whose child is gone: %v", err)
	}
}

// TestDrainWithdrawalSettlesOverAProjectWithoutAChild is the withdrawal half: the
// child is gone, so nothing can acknowledge a thaw, and the operation reads "the
// gate has not thawed yet" for as long as the daemon lives.
func TestDrainWithdrawalSettlesOverAProjectWithoutAChild(t *testing.T) {
	settle := func(t *testing.T, x *childlessFixture, root string) {
		t.Helper()
		opID := startDrain(t, x.drainOwnerFixture)
		x.f.InstallDrainGates(ctlContext(t))
		if _, err := x.c.Withdraw(drainOwnerInstance, opID); err != nil {
			t.Fatalf("withdraw: %v", err)
		}
		x.f.ThawDrainGates(ctlContext(t))
		st := x.c.Status()
		if st.Phase != contract.DrainPhaseWithdrawn {
			t.Fatalf("phase = %q with blockers %+v, want %q", st.Phase, st.Blockers, contract.DrainPhaseWithdrawn)
		}
		if x.f.drainOwners().busy() {
			t.Fatal("admission is still shut after the withdrawal settled")
		}
	}

	t.Run("its child stopped idle", func(t *testing.T) {
		x := newChildlessFixture(t)
		root := x.start(t)
		x.idleStop(t, root)
		settle(t, x, root)
	})
	t.Run("its child crashed for good", func(t *testing.T) {
		x := newChildlessFixture(t)
		settle(t, x, x.crashForGood(t))
	})
	t.Run("its child was sealed and stopped afterwards", func(t *testing.T) {
		x := newChildlessFixture(t)
		root := x.start(t)
		opID := startDrain(t, x.drainOwnerFixture)
		x.f.InstallDrainGates(ctlContext(t))
		x.idleStop(t, root)
		if _, err := x.c.Withdraw(drainOwnerInstance, opID); err != nil {
			t.Fatalf("withdraw: %v", err)
		}
		x.f.ThawDrainGates(ctlContext(t))
		if st := x.c.Status(); st.Phase != contract.DrainPhaseWithdrawn {
			t.Fatalf("phase = %q with blockers %+v, want %q", st.Phase, st.Blockers, contract.DrainPhaseWithdrawn)
		}
	})
}

// TestDrainStillGatesAProjectChildStartedAfterItsOwnerLeft is the rule that makes
// treating an absent child as gone safe: a child that starts during the drain is
// admitted work, and it is accounted for from its first side effect and gated
// before it is exposed.
func TestDrainStillGatesAProjectChildStartedAfterItsOwnerLeft(t *testing.T) {
	x := newChildlessFixture(t)
	root := x.start(t)
	owner := drainOwnerProject(root)
	opID := startDrain(t, x.drainOwnerFixture)
	x.idleStop(t, root)
	x.f.InstallDrainGates(ctlContext(t))
	if st := x.c.Status(); st.Phase != contract.DrainPhaseDraining {
		t.Fatalf("phase = %q, want %q before the child starts again", st.Phase, contract.DrainPhaseDraining)
	}
	if gate := drainMemberGate(x.f.drainOwners(), owner); gate != drainGateExited {
		t.Fatalf("the owner's gate = %q, want %q while its child is gone", gate, drainGateExited)
	}

	// The child starts again, and is held between its admission and its process.
	at, release := x.holdCreation(root)
	started := make(chan error, 1)
	go func() {
		_, err := x.f.projectChildFor(ctlContext(t), root)
		started <- err
	}()
	<-at
	if _, err := x.c.TryActivate(drainOwnerInstance, opID, "target-1"); err == nil {
		t.Fatal("activation was committed while a child was being created for an owner that had left")
	}
	if b, ok := drainBlockers(x.c.Status())[owner]; !ok || !b.Installing {
		t.Fatalf("a child being created is not an installing blocker: %+v", drainBlockers(x.c.Status()))
	}
	// Reading the fleet while the start is in flight must not report it gone
	// again: the reservation says the start has not finished.
	x.f.drainOwnerUnreachable(owner)
	if gate := drainMemberGate(x.f.drainOwners(), owner); gate == drainGateExited {
		t.Fatal("a child that is being created was reported gone")
	}

	release()
	if err := <-started; err != nil {
		t.Fatalf("start the child during the drain: %v", err)
	}
	// Its gate was installed before it was exposed, on the process that serves it.
	gate := x.gateForRoot(root)
	if gate == nil || gate.installRequests() != 1 {
		t.Fatalf("the child started during the drain was asked for its gate %d times, want once", func() int {
			if gate == nil {
				return 0
			}
			return gate.installRequests()
		}())
	}
	if got := drainMemberGate(x.f.drainOwners(), owner); got != drainGateSealed {
		t.Fatalf("the restarted owner's gate = %q, want %q", got, drainGateSealed)
	}
	if _, err := x.c.TryActivate(drainOwnerInstance, opID, "target-1"); err != nil {
		t.Fatalf("activation was refused after the child sealed its gate: %v", err)
	}
}
