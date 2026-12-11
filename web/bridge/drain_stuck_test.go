package bridge

// The ways a durable restart drain was left stuck on a real host, each held in
// place by a test that fails without its fix.
//
// The host ran a managed daemon from <state>/gen/<pair>/webbridge. An operator
// staged a newer pair from a scratch directory the deploy helper removed on
// exit and asked for a drain, then went away. The drain was held at
// target_changed within seconds (the scratch directory was gone), the running
// generation had been pruned, nothing re-evaluated a drain whose requester had
// left, and a status with no blockers said "work named below" with nothing
// below.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
	"marshal/web/bridge/drainstate"
)

// stuckDrain is a daemon laid out the way a managed deployment leaves it: the
// instance's state with the generation the daemon runs and the pair a drain
// waits to install, both staged for real, and the coordinator installed the way
// a start installs it, so the target is re-read from the catalog.
type stuckDrain struct {
	t        *testing.T
	f        *Fleet
	stateDir string
	running  drainstate.Target
	target   drainstate.Target
	// build is the directory the target was staged from.
	build string
	op    string
}

func newStuckDrain(t *testing.T) *stuckDrain {
	t.Helper()
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	ws := NewWorkspace(filepath.Join(dir, "fleet.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatalf("load workspace: %v", err)
	}
	f := NewFleet(ws, "unused", nil, stateDir, Limits{}, "v0.0.0-test")
	t.Cleanup(f.Close)

	x := &stuckDrain{t: t, f: f, stateDir: stateDir}
	x.running, _ = stageTestPair(t, stateDir, "running")
	if err := f.InstallDrainCoordinator("boot-stuck"); err != nil {
		t.Fatalf("install the coordinator: %v", err)
	}
	// The daemon was launched from its generation's own copy, as a managed
	// launcher starts it.
	if err := f.SetOwnBinary(x.running.Bridge.Path); err != nil {
		t.Fatalf("SetOwnBinary: %v", err)
	}
	x.target, x.build = stageTestPair(t, stateDir, "target")
	return x
}

// start records the request for the staged target, as `restart --drain` does,
// and installs the gates, which seals the (empty) owner set.
func (x *stuckDrain) start() contract.DrainStatus {
	x.t.Helper()
	d := x.f.drainOwners()
	st, err := d.c.Start(d.inst, x.target.Pair, x.running.Pair, 0)
	if err != nil {
		x.t.Fatalf("Start: %v", err)
	}
	x.op = st.OperationID
	x.f.InstallDrainGates(ctlContext(x.t))
	return d.c.Status()
}

func (x *stuckDrain) status() contract.DrainStatus {
	return x.f.drainOwners().c.Status()
}

// sweep is one tick of the restart sweep, which is what a daemon with nobody
// connected runs.
func (x *stuckDrain) sweep() {
	x.t.Helper()
	x.f.SweepRestarts(ctlContext(x.t), time.Now())
}

// restarted answers the restart decision the sweep delivered, if it delivered one.
func (x *stuckDrain) restarted() (SelfRestart, bool) {
	x.t.Helper()
	select {
	case sr := <-x.f.SelfRestarts():
		return sr, true
	case <-time.After(200 * time.Millisecond):
		return SelfRestart{}, false
	}
}

// TestDrainSurvivesItsScratchBuildDirectory is the first stuck drain: the build
// directory a pair was staged from was a scratch directory removed when the
// deploy helper exited, and the target watch held the drain at target_changed
// for "a different build" that never appeared.
func TestDrainSurvivesItsScratchBuildDirectory(t *testing.T) {
	x := newStuckDrain(t)
	st := x.start()
	if st.Phase != contract.DrainPhaseDraining {
		t.Fatalf("phase after the request = %q, want %q", st.Phase, contract.DrainPhaseDraining)
	}

	// The deploy helper exits and removes its scratch directory.
	if err := os.RemoveAll(x.build); err != nil {
		t.Fatalf("remove the scratch build directory: %v", err)
	}
	// The watch re-reads the staged build under a waiting operation.
	x.f.checkDrainTarget()
	if got := x.status(); got.Phase != contract.DrainPhaseDraining {
		t.Fatalf("phase after the scratch directory was removed = %q, want %q: a source that is gone is not a different build",
			got.Phase, contract.DrainPhaseDraining)
	}

	// A different build that really does appear there still holds the drain.
	if err := os.MkdirAll(x.build, 0o700); err != nil {
		t.Fatalf("recreate the build directory: %v", err)
	}
	for _, name := range []string{drainstate.ArtifactMarshal, drainstate.ArtifactWebbridge} {
		path := filepath.Join(x.build, name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho \""+name+" 9.9.9\"\n# another build\n"), 0o755); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	x.f.checkDrainTarget()
	if got := x.status(); got.Phase != contract.DrainPhaseTargetChanged {
		t.Fatalf("phase after another build appeared where the pair was staged from = %q, want %q",
			got.Phase, contract.DrainPhaseTargetChanged)
	}
}

// TestDrainActivatesWithNobodyConnected is the third stuck drain: a recorded
// drain whose requester has gone is driven to activation by the daemon itself.
// A managed update never changes the file at the daemon's own path, so the
// sweep's replaced-binary check had nothing to notice, and a request that waits
// on a connection was the only other way to the barrier.
func TestDrainActivatesWithNobodyConnected(t *testing.T) {
	t.Run("the sweep activates a drain with every owner sealed", func(t *testing.T) {
		x := newStuckDrain(t)
		x.start()

		x.sweep()
		sr, ok := x.restarted()
		if !ok {
			t.Fatalf("the sweep decided nothing for a drain with nothing to wait for; status = %+v", x.status())
		}
		if sr.DrainID != x.op || sr.Target != x.target.ID {
			t.Fatalf("the decision names drain %q and pair %q, want %q and %q", sr.DrainID, sr.Target, x.op, x.target.ID)
		}
		if got := x.status(); got.Phase != contract.DrainPhaseActivating {
			t.Fatalf("phase after the decision = %q, want %q", got.Phase, contract.DrainPhaseActivating)
		}
	})

	t.Run("the daemon's own executable is not what is checked", func(t *testing.T) {
		x := newStuckDrain(t)
		var checked []string
		x.f.checkBuild = func(_ context.Context, bin string) (string, error) {
			checked = append(checked, bin)
			return "9.9.9", nil
		}
		x.start()
		// The generation the daemon runs from is gone, as a prune left it. A
		// managed activation never executes it.
		if err := os.RemoveAll(x.running.Dir); err != nil {
			t.Fatalf("remove the running generation: %v", err)
		}

		x.sweep()
		if _, ok := x.restarted(); !ok {
			t.Fatalf("a drain was not activated because the running generation's file is gone; status = %+v", x.status())
		}
		if len(checked) != 1 || checked[0] != x.target.Bridge.Path {
			t.Fatalf("the build check ran %q, want only the staged pair's own copy %q", checked, x.target.Bridge.Path)
		}
	})

	t.Run("an owner that has not sealed holds it", func(t *testing.T) {
		x := newStuckDrain(t)
		d := x.f.drainOwners()
		// An owner the coordinator knows and the fleet has no process for.
		if _, _, err := d.c.RegisterOwner(d.inst, "project:/work", "work", "boot-stuck/e1"); err != nil {
			t.Fatalf("RegisterOwner: %v", err)
		}
		x.start()

		x.sweep()
		if _, ok := x.restarted(); ok {
			t.Fatal("the sweep activated a drain over an owner that never sealed its gate")
		}
		if got := x.status(); got.Phase == contract.DrainPhaseActivating || len(got.Blockers) == 0 {
			t.Fatalf("status = %+v, want the drain still waiting on the owner", got)
		}
	})

	t.Run("it waits while the start is still finding its owners", func(t *testing.T) {
		x := newStuckDrain(t)
		x.start()
		x.f.BeginDrainDiscovery()
		x.sweep()
		if _, ok := x.restarted(); ok {
			t.Fatal("the sweep decided over an owner set that was still being found")
		}
		x.f.EndDrainDiscovery()
		x.sweep()
		if _, ok := x.restarted(); !ok {
			t.Fatalf("the sweep did not decide once discovery finished; status = %+v", x.status())
		}
	})

	t.Run("a drain a build check cannot start is refused, not retried into the ground", func(t *testing.T) {
		x := newStuckDrain(t)
		x.f.checkBuild = func(context.Context, string) (string, error) {
			return "", os.ErrPermission
		}
		x.start()
		x.sweep()
		if _, ok := x.restarted(); ok {
			t.Fatal("a staged copy that cannot start was handed to the launcher")
		}
		if got := x.status(); got.Phase == contract.DrainPhaseActivating {
			t.Fatalf("phase = %q after the staged copy failed its build check", got.Phase)
		}
		if r := x.f.ownRestart(); r == nil || r.Refused == "" {
			t.Fatalf("the daemon's pending restart = %+v, want it to say the staged build was refused", r)
		}
	})
}

// TestDrainStatusNamesWhatHoldsIt is the second half of the third stuck drain:
// "finish or stop the work named below", over an empty list, tells an operator
// nothing. With no blocker listed, the status names the actual condition.
func TestDrainStatusNamesWhatHoldsIt(t *testing.T) {
	x := newDrainSocketFixture(t)
	d := x.f.drainOwners()

	st, err := d.c.Start(x.instance, x.pair.Pair, drainstate.Pair{}, 0)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if st.Phase != contract.DrainPhaseInstalling {
		t.Fatalf("phase = %q, want %q", st.Phase, contract.DrainPhaseInstalling)
	}

	t.Run("an owner set nobody has sealed", func(t *testing.T) {
		got := x.srv.drainStatusOf(d)
		if len(got.Blockers) != 0 {
			t.Fatalf("blockers = %+v, want none: this is the empty-list case", got.Blockers)
		}
		if strings.Contains(got.Reason, "named below") || strings.Contains(got.Action, "named below") {
			t.Fatalf("status points at work named below, with nothing below: reason %q, action %q", got.Reason, got.Action)
		}
		if !strings.Contains(got.Reason, "not finished finding") {
			t.Fatalf("reason = %q, want it to say the owner set is not sealed", got.Reason)
		}
	})

	t.Run("a sealed set that nobody has evaluated", func(t *testing.T) {
		x.f.InstallDrainGates(ctlContext(t))
		got := x.srv.drainStatusOf(d)
		if got.Phase != contract.DrainPhaseDraining || len(got.Blockers) != 0 {
			t.Fatalf("status = %+v, want draining with no blocker", got)
		}
		if strings.Contains(got.Reason, "named below") || strings.Contains(got.Action, "named below") {
			t.Fatalf("status points at work named below, with nothing below: reason %q, action %q", got.Reason, got.Action)
		}
		if !strings.Contains(got.Reason, "ready") || !strings.Contains(got.Reason, "restart sweep") {
			t.Fatalf("reason = %q, want it to say the drain is ready and waits for the sweep", got.Reason)
		}
	})

	t.Run("work that is listed keeps the usual words", func(t *testing.T) {
		_, _, err := d.c.RegisterOwner(x.instance, "project:/busy", "busy", "boot/e1")
		if err != nil {
			t.Fatalf("RegisterOwner: %v", err)
		}
		got := x.srv.drainStatusOf(d)
		if len(got.Blockers) == 0 || !strings.Contains(got.Action, "named below") {
			t.Fatalf("status = %+v, want the blocker listed and the usual words", got)
		}
	})

	t.Run("the barrier's own refusal says why, not only that", func(t *testing.T) {
		j := newDrainTestJournal(drainTestInstance)
		c := newTestDrainCoordinator(t, j)
		start, err := c.Start(drainTestInstance, drainTestPair("pair-1"), drainRunningPair, 0)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		after, err := c.TryActivate(drainTestInstance, start.OperationID, "pair-1")
		lines := drainNotReadyWaiting(after, err)
		if len(lines) != 1 || !strings.Contains(lines[0], "owner discovery has not finished") || strings.HasPrefix(lines[0], "bridge:") {
			t.Fatalf("the barrier reports %q over an empty blocker list, want the coordinator's reason without its prefix", lines)
		}
		// With blockers listed, they are what is reported.
		after.Blockers = []contract.DrainBlocker{{Owner: "o", Name: "alpha", Detail: "a turn is running"}}
		if lines := drainNotReadyWaiting(after, err); len(lines) != 1 || lines[0] != "alpha: a turn is running" {
			t.Fatalf("the barrier reports %q with a blocker listed, want the blocker", lines)
		}
	})
}
