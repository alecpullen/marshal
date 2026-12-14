package bridge

// A restart is visible, and it is measured (R8).
//
// The record keeps when the operation was requested, when it activated, and the
// blocker that held it longest; the status document reports them, so
// `marshal daemon status --json` can say how long a deploy took and why. Without
// it every claim about a faster restart is a guess.

import (
	"testing"
	"time"

	"marshal/web/bridge/drainstate"
)

// timedCoordinator is a coordinator whose clock the test moves, so a hold's
// duration is something the test states rather than waits for.
func timedCoordinator(t *testing.T, j drainJournal, clock *time.Time) *drainCoordinator {
	t.Helper()
	c, err := newDrainCoordinator(drainCoordinatorConfig{
		Journal:    j,
		InstanceID: drainTestInstance,
		BootID:     "boot-1",
		Now:        func() time.Time { return *clock },
		NewID:      drainTestIDs(),
	})
	if err != nil {
		t.Fatalf("newDrainCoordinator: %v", err)
	}
	return c
}

// heldOwner registers one owner that reports gate, and returns the
// acknowledgement that ends its hold later.
func heldOwner(t *testing.T, c *drainCoordinator, opID, owner, name, process string, gate drainGate, running int) drainOwnerAck {
	t.Helper()
	gen, _, err := c.RegisterOwner(drainTestInstance, owner, name, process)
	if err != nil {
		t.Fatalf("register %s: %v", owner, err)
	}
	ack := drainOwnerAck{DrainID: opID, Owner: owner, Generation: gen, Process: process, Gate: gate, Running: running}
	if _, err := c.AcknowledgeOwner(drainTestInstance, ack); err != nil {
		t.Fatalf("record %s's gate: %v", owner, err)
	}
	return ack
}

// TestDrainRecordsActivationAndLongestBlocker: the activating commit is the
// moment the wait ended, and the longest hold is the blocker that held it —
// whichever ends last, not the one still holding at the commit.
func TestDrainRecordsActivationAndLongestBlocker(t *testing.T) {
	j := newDrainTestJournal(drainTestInstance)
	requested := time.Unix(1700000000, 0).UTC()
	clock := requested
	c := timedCoordinator(t, j, &clock)

	st, err := c.Start(drainTestInstance, drainTestPair("target-1"), drainRunningPair, 0)
	if err != nil {
		t.Fatalf("start the drain: %v", err)
	}
	opID := st.OperationID

	// Two turns, both holding from the request. The shorter one ends first, and
	// the longer one is what the record has to report.
	first := heldOwner(t, c, opID, "project:/w", "worker child", "boot-1/e1", drainGateWaiting, 1)
	second := heldOwner(t, c, opID, "agent:other", "other child", "boot-1/e2", drainGateWaiting, 1)
	if _, err := c.SealOwners(drainTestInstance); err != nil {
		t.Fatalf("seal the owner set: %v", err)
	}

	clock = clock.Add(20 * time.Second)
	second.Gate, second.Running = drainGateSealed, 0
	if _, err := c.AcknowledgeOwner(drainTestInstance, second); err != nil {
		t.Fatalf("end the shorter turn: %v", err)
	}
	if b := c.Status().LongestBlocker; b == nil || b.Name != "other child" || b.Seconds != 20 {
		t.Fatalf("longest hold after the shorter turn ended = %+v, want other child for 20s", b)
	}

	clock = clock.Add(70 * time.Second)
	first.Gate, first.Running = drainGateSealed, 0
	if _, err := c.AcknowledgeOwner(drainTestInstance, first); err != nil {
		t.Fatalf("end the longer turn: %v", err)
	}
	if _, err := c.TryActivate(drainTestInstance, opID, "target-1"); err != nil {
		t.Fatalf("activate: %v", err)
	}

	rec := j.record()
	if want := requested.Add(90 * time.Second); !rec.ActivatedAt.Equal(want) {
		t.Fatalf("activated at %s, want %s: the wait ended when activation committed", rec.ActivatedAt, want)
	}
	if !rec.RequestedAt.Equal(requested) {
		t.Fatalf("requested at %s, want %s", rec.RequestedAt, requested)
	}
	if b := rec.LongestBlocker; b == nil || b.Kind != drainBlockerOwner || b.Name != "worker child" || b.Seconds != 90 {
		t.Fatalf("longest blocker = %+v, want the owner that held for 90s", b)
	}
	if rec.Phase != drainstate.PhaseActivating {
		t.Fatalf("phase = %q, want %q", rec.Phase, drainstate.PhaseActivating)
	}
}

// TestStatusReportsDrainTiming: `marshal daemon status --json` reports the
// timing from the record, including after a restart, and it reports the targets
// a supersede replaced.
func TestStatusReportsDrainTiming(t *testing.T) {
	t.Run("activation and the longest hold", func(t *testing.T) {
		j := newDrainTestJournal(drainTestInstance)
		start := time.Unix(1700000000, 0).UTC()
		clock := start
		c := timedCoordinator(t, j, &clock)

		st, err := c.Start(drainTestInstance, drainTestPair("target-1"), drainRunningPair, 0)
		if err != nil {
			t.Fatalf("start the drain: %v", err)
		}
		ack := heldOwner(t, c, st.OperationID, "project:/w", "worker child", "boot-1/e1", drainGateWaiting, 1)
		if _, err := c.SealOwners(drainTestInstance); err != nil {
			t.Fatalf("seal the owner set: %v", err)
		}
		clock = clock.Add(30 * time.Second)
		ack.Gate, ack.Running = drainGateSealed, 0
		if _, err := c.AcknowledgeOwner(drainTestInstance, ack); err != nil {
			t.Fatalf("end the turn: %v", err)
		}
		if _, err := c.TryActivate(drainTestInstance, st.OperationID, "target-1"); err != nil {
			t.Fatalf("activate: %v", err)
		}

		status := c.Status()
		if want := start.Add(30 * time.Second).UnixMilli(); status.ActivatedAt != want {
			t.Fatalf("status activatedAt = %d, want %d", status.ActivatedAt, want)
		}
		if b := status.LongestBlocker; b == nil || b.Kind != drainBlockerOwner || b.Name != "worker child" || b.Seconds != 30 {
			t.Fatalf("status longestBlocker = %+v, want the owner for 30s", b)
		}

		// The measurement is in the record, so the process that comes up reports
		// what the one before it measured.
		restarted := timedCoordinator(t, j, &clock)
		after := restarted.Status()
		if after.ActivatedAt != status.ActivatedAt {
			t.Fatalf("activatedAt after the restart = %d, want %d", after.ActivatedAt, status.ActivatedAt)
		}
		if b := after.LongestBlocker; b == nil || b.Name != "worker child" || b.Seconds != 30 {
			t.Fatalf("longestBlocker after the restart = %+v, want the owner for 30s", b)
		}
	})

	t.Run("the targets a supersede replaced", func(t *testing.T) {
		j := newDrainTestJournal(drainTestInstance)
		clock := time.Unix(1700000000, 0).UTC()
		c := timedCoordinator(t, j, &clock)

		st, err := c.Start(drainTestInstance, drainTestPair("target-1"), drainRunningPair, 0)
		if err != nil {
			t.Fatalf("start the drain: %v", err)
		}
		heldOwner(t, c, st.OperationID, "project:/w", "worker child", "boot-1/e1", drainGateWaiting, 1)
		if _, err := c.SealOwners(drainTestInstance); err != nil {
			t.Fatalf("seal the owner set: %v", err)
		}
		for _, pair := range []string{"target-2", "target-3"} {
			if _, err := c.Supersede(drainTestInstance, st.OperationID, drainTestPair(pair)); err != nil {
				t.Fatalf("supersede with %s: %v", pair, err)
			}
		}

		status := c.Status()
		want := []string{"target-1", "target-2"}
		if len(status.SupersededFrom) != len(want) {
			t.Fatalf("supersededFrom = %v, want %v", status.SupersededFrom, want)
		}
		for i := range want {
			if status.SupersededFrom[i] != want[i] {
				t.Fatalf("supersededFrom = %v, want %v", status.SupersededFrom, want)
			}
		}
		if status.Target == nil || status.Target.ID != "target-3" {
			t.Fatalf("target = %+v, want target-3", status.Target)
		}
		if got := j.record().SupersededFrom; len(got) != len(want) {
			t.Fatalf("the record's supersededFrom = %v, want %v", got, want)
		}
	})
}
