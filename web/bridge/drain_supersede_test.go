package bridge

// A newer staged build takes over a waiting drain (R7).
//
// Before this, a second build staged while a drain waited put the operation at
// target_changed until somebody withdrew and asked again: two drains, two thaws,
// and a factory that stalled in between. Merging three fixes in a row cost three
// waits. A supersede replaces the pair the waiting operation targets in one
// durable commit, with every gate closed across it.

import (
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"marshal/web/bridge/contract"
	"marshal/web/bridge/drainstate"
)

// supersedeCoordinator builds a coordinator whose staged catalog is verify, so a
// test can say which pair the instance can launch.
func supersedeCoordinator(t *testing.T, j drainJournal, verify func(drainstate.Pair) error) *drainCoordinator {
	t.Helper()
	c, err := newDrainCoordinator(drainCoordinatorConfig{
		Journal:      j,
		InstanceID:   drainTestInstance,
		BootID:       "boot-1",
		Now:          func() time.Time { return time.Unix(1700000000, 0).UTC() },
		NewID:        drainTestIDs(),
		VerifyTarget: verify,
	})
	if err != nil {
		t.Fatalf("newDrainCoordinator: %v", err)
	}
	return c
}

// drainWithOneOwner starts the drain, registers one owner that reports gate with
// running work, and seals the owner set. It returns the operation's identity and
// the acknowledgement, so a test can end the owner's work later.
func drainWithOneOwner(t *testing.T, c *drainCoordinator, gate drainGate, running int) (string, drainOwnerAck) {
	t.Helper()
	st, err := c.Start(drainTestInstance, drainTestPair("target-1"), drainRunningPair, 0)
	if err != nil {
		t.Fatalf("start the drain: %v", err)
	}
	const owner, process = "project:/w", "boot-1/e1"
	gen, _, err := c.RegisterOwner(drainTestInstance, owner, "worker child", process)
	if err != nil {
		t.Fatalf("register the owner: %v", err)
	}
	ack := drainOwnerAck{DrainID: st.OperationID, Owner: owner, Generation: gen, Process: process, Gate: gate, Running: running}
	if _, err := c.AcknowledgeOwner(drainTestInstance, ack); err != nil {
		t.Fatalf("record the owner's gate: %v", err)
	}
	if _, err := c.SealOwners(drainTestInstance); err != nil {
		t.Fatalf("seal the owner set: %v", err)
	}
	return st.OperationID, ack
}

// TestSupersedeKeepsGatesClosedAndAcknowledgementsValid: the operation keeps its
// identity, its waiting blockers and the answers its owners already gave. Nothing
// thaws and nothing is asked again, which is what makes the retarget invisible to
// running work.
func TestSupersedeKeepsGatesClosedAndAcknowledgementsValid(t *testing.T) {
	j := newDrainTestJournal(drainTestInstance)
	c := supersedeCoordinator(t, j, nil)
	opID, ack := drainWithOneOwner(t, c, drainGateWaiting, 1)

	before := j.record().Revision
	st, err := c.Supersede(drainTestInstance, opID, drainTestPair("target-2"))
	if err != nil {
		t.Fatalf("supersede the drain: %v", err)
	}
	if got := j.record().Revision; got != before+1 {
		t.Fatalf("the supersede wrote revision %d, want exactly one past %d", got, before)
	}
	if st.OperationID != opID {
		t.Fatalf("the supersede created operation %q, want the waiting one %q", st.OperationID, opID)
	}
	if st.Target == nil || st.Target.ID != "target-2" {
		t.Fatalf("status target = %+v, want target-2", st.Target)
	}
	if st.Phase != contract.DrainPhaseDraining {
		t.Fatalf("the superseded drain is %q, want draining", st.Phase)
	}
	if b := drainBlockers(st)[ack.Owner]; b.Running != 1 {
		t.Fatalf("the supersede changed the owner's work: %+v", b)
	}

	// The acknowledgement given before the supersede is still current: it is the
	// same generation, from the same process, for the same operation.
	if _, err := c.AcknowledgeOwner(drainTestInstance, ack); err != nil {
		t.Fatalf("an acknowledgement stopped being valid across a supersede: %v", err)
	}
	if _, err := c.TryActivate(drainTestInstance, opID, "target-2"); !errors.Is(err, ErrDrainNotReady) {
		t.Fatalf("activation while the superseded drain waits = %v, want ErrDrainNotReady", err)
	}

	// And once the turn ends, the same acknowledgement path activates the new
	// target: the gate never opened in between.
	ack.Gate, ack.Running = drainGateSealed, 0
	if _, err := c.AcknowledgeOwner(drainTestInstance, ack); err != nil {
		t.Fatalf("the sealed acknowledgement was refused after a supersede: %v", err)
	}
	if _, err := c.TryActivate(drainTestInstance, opID, "target-2"); err != nil {
		t.Fatalf("activation of the superseded target: %v", err)
	}
}

// TestSupersedeFromTargetChanged: a second build that appeared under a waiting
// operation is exactly what a supersede is for. The hold becomes a waiting
// operation again, in the phase its owners are in, and the hold's reason is gone.
func TestSupersedeFromTargetChanged(t *testing.T) {
	j := newDrainTestJournal(drainTestInstance)
	var different atomic.Bool
	verify := func(drainstate.Pair) error {
		if different.Load() {
			return fmt.Errorf("%w: test: another build appeared at the installed path", drainstate.ErrTargetChanged)
		}
		return nil
	}
	c := supersedeCoordinator(t, j, verify)
	opID, _ := drainWithOneOwner(t, c, drainGateSealed, 0)

	different.Store(true)
	if _, err := c.ObserveTarget(drainTestInstance); !errors.Is(err, ErrDrainTargetChanged) {
		t.Fatalf("holding a changed target = %v, want ErrDrainTargetChanged", err)
	}
	if got := c.Status().Phase; got != contract.DrainPhaseTargetChanged {
		t.Fatalf("the drain is %q, want %q after the build changed", got, contract.DrainPhaseTargetChanged)
	}

	different.Store(false)
	st, err := c.Supersede(drainTestInstance, opID, drainTestPair("target-2"))
	if err != nil {
		t.Fatalf("supersede a held drain: %v", err)
	}
	if st.Phase != contract.DrainPhaseDraining {
		t.Fatalf("a superseded hold returned to %q, want draining", st.Phase)
	}
	if rec := j.record(); rec.Error != "" {
		t.Fatalf("the hold's reason survived the supersede: %q", rec.Error)
	}
	if _, err := c.TryActivate(drainTestInstance, opID, "target-2"); err != nil {
		t.Fatalf("the superseded target does not activate: %v", err)
	}
}

// TestSupersedeOfAnActivatingDrainIsRefused: once activation has committed there
// is nothing left to retarget, and a settled operation is not the daemon's to
// reopen. Both are refusals that name what won, never a silent success.
func TestSupersedeOfAnActivatingDrainIsRefused(t *testing.T) {
	t.Run("activating", func(t *testing.T) {
		j := newDrainTestJournal(drainTestInstance)
		c := supersedeCoordinator(t, j, nil)
		opID, _ := drainWithOneOwner(t, c, drainGateSealed, 0)
		if _, err := c.TryActivate(drainTestInstance, opID, "target-1"); err != nil {
			t.Fatalf("activate: %v", err)
		}
		if _, err := c.Supersede(drainTestInstance, opID, drainTestPair("target-2")); !errors.Is(err, ErrDrainActivating) {
			t.Fatalf("superseding an activating drain = %v, want ErrDrainActivating", err)
		}
		if got := j.record().Target.ID; got != "target-1" {
			t.Fatalf("a refused supersede replaced the target with %q", got)
		}
	})

	t.Run("settled", func(t *testing.T) {
		// A committed activation is the daemon that is running now: there is
		// nothing to retarget, and the refusal says the activation is under way.
		active := settledDrainCoordinator(t, drainstate.PhaseActive)
		if _, err := active.Supersede(drainOwnerInstance, "drain-settled", drainTestPair("target-2")); !errors.Is(err, ErrDrainActivating) {
			t.Fatalf("superseding a committed activation = %v, want ErrDrainActivating", err)
		}
		// An operation that settled another way is gone, not under way.
		withdrawn := settledDrainCoordinator(t, drainstate.PhaseWithdrawn)
		if _, err := withdrawn.Supersede(drainOwnerInstance, "drain-settled", drainTestPair("target-2")); !errors.Is(err, ErrDrainGone) {
			t.Fatalf("superseding a withdrawn drain = %v, want ErrDrainGone", err)
		}
	})
}

// TestSupersedeValidatesTheNewPair: a supersede is not a way to name a build the
// instance did not stage. A pair with no identity and a pair this instance cannot
// launch are both refused, and the record keeps the pair it had.
func TestSupersedeValidatesTheNewPair(t *testing.T) {
	j := newDrainTestJournal(drainTestInstance)
	c := supersedeCoordinator(t, j, func(p drainstate.Pair) error {
		if p.ID != "target-2" {
			return fmt.Errorf("%w: %q is not the staged pair", drainstate.ErrTargetChanged, p.ID)
		}
		return nil
	})
	opID, _ := drainWithOneOwner(t, c, drainGateWaiting, 1)

	if _, err := c.Supersede(drainTestInstance, opID, drainstate.Pair{}); err == nil {
		t.Fatal("a supersede with no target pair was accepted")
	}
	if _, err := c.Supersede(drainTestInstance, opID, drainTestPair("target-3")); !errors.Is(err, ErrDrainTargetChanged) {
		t.Fatalf("superseding to a pair the instance cannot launch = %v, want ErrDrainTargetChanged", err)
	}
	if got := j.record().Target.ID; got != "target-1" {
		t.Fatalf("a refused supersede replaced the target with %q", got)
	}
	if _, err := c.Supersede(drainTestInstance, opID, drainTestPair("target-2")); err != nil {
		t.Fatalf("supersede to the staged pair: %v", err)
	}
	if got := j.record().Target.ID; got != "target-2" {
		t.Fatalf("committed target = %q, want target-2", got)
	}
}

// TestSupersedeSurvivesADaemonRestart: the retarget is a durable transition, so
// the process that comes up waits for the pair the operator last asked for and
// resumes the same operation.
func TestSupersedeSurvivesADaemonRestart(t *testing.T) {
	j := newDrainTestJournal(drainTestInstance)
	c := supersedeCoordinator(t, j, nil)
	opID, _ := drainWithOneOwner(t, c, drainGateWaiting, 1)
	if _, err := c.Supersede(drainTestInstance, opID, drainTestPair("target-2")); err != nil {
		t.Fatalf("supersede: %v", err)
	}

	restarted := supersedeCoordinator(t, j, nil)
	st := restarted.Status()
	if st.OperationID != opID {
		t.Fatalf("the restarted daemon resumed operation %q, want %q", st.OperationID, opID)
	}
	if st.Target == nil || st.Target.ID != "target-2" {
		t.Fatalf("target after the restart = %+v, want target-2", st.Target)
	}
	if st.Phase != contract.DrainPhaseDraining {
		t.Fatalf("phase after the restart = %q, want draining", st.Phase)
	}
}
