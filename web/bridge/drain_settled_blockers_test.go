package bridge

// A settled operation has nothing to drain, so it has nothing to block.
//
// A live daemon reported 76 blockers for an operation that had settled at
// `active`, with `running` equal to the recorded target and the status's own
// words saying "Nothing.": 75 owners the new incarnation re-registered after the
// activation, each listed as still installing its admission gate, plus one
// admission reservation belonging to that same operation. Nothing advances a
// gate once the phase is settled — the fleet takes no acknowledgement for a
// settled record — so those 75 were holds that could never resolve, and the
// operator surface claimed work the daemon did not have.
//
// The two rules these tests hold in place: a settled phase projects no blockers,
// and re-registering an owner under one leaves its gate open rather than at
// `installing`. Neither is a licence to weaken an unsettled phase, which is what
// the blocker list exists for.

import (
	"testing"
	"time"

	"marshal/web/bridge/contract"
	"marshal/web/bridge/drainstate"
)

// settledPhases is every phase a drain operation can settle at: its outcome, and
// the states a daemon inherits from the process it replaced.
var settledPhases = []string{
	drainstate.PhaseWithdrawn,
	drainstate.PhaseActive,
	drainstate.PhaseFailed,
	drainstate.PhaseOverridden,
}

// unsettledPhases is every phase an operation can still be decided in, which is
// exactly the set whose blockers an operator has to be able to read.
var unsettledPhases = []string{
	drainstate.PhaseInstalling,
	drainstate.PhaseDraining,
	drainstate.PhaseTargetChanged,
	drainstate.PhaseWithdrawing,
	drainstate.PhaseActivating,
}

// coordinatorInPhase builds a coordinator whose journal already holds one
// operation in phase, which is how a start inherits a settled outcome — the
// `active` a committed activation left on disk — or a drain still in flight.
func coordinatorInPhase(t *testing.T, phase string) *drainCoordinator {
	t.Helper()
	j := newDrainTestJournal(drainOwnerInstance)
	if err := j.CompareAndSave(0, drainstate.Record{
		RequestID:    "drain-" + phase,
		Phase:        phase,
		SourceBootID: drainOwnerBootID,
		Target:       drainTestPair("pair-active"),
	}); err != nil {
		t.Fatalf("record the %s operation: %v", phase, err)
	}
	c, err := newDrainCoordinator(drainCoordinatorConfig{
		Journal:    j,
		InstanceID: drainOwnerInstance,
		BootID:     drainOwnerBootID,
		Now:        func() time.Time { return time.Unix(1700000000, 0).UTC() },
		NewID:      drainTestIDs(),
	})
	if err != nil {
		t.Fatalf("newDrainCoordinator: %v", err)
	}
	return c
}

// coordinatorGate is the gate the coordinator holds for one owner, which is what
// a settled record must leave open and an unsettled one must ask for.
func coordinatorGate(c *drainCoordinator, owner string) drainGate {
	c.mu.Lock()
	defer c.mu.Unlock()
	if o := c.owners[owner]; o != nil {
		return o.gate
	}
	return ""
}

// TestSettledDrainReportsNoBlockers is the live report: the operation settled,
// the new process re-registered every owner it found, and one admission
// reservation of the operation was still in the account.
func TestSettledDrainReportsNoBlockers(t *testing.T) {
	for _, phase := range settledPhases {
		t.Run(phase, func(t *testing.T) {
			c := coordinatorInPhase(t, phase)
			// The incarnation that starts after the operation settled registers
			// the owners it discovers, exactly as the fleet's bind does.
			for _, owner := range []string{"project:/work", "project:/other", "agent:own"} {
				if _, _, err := c.RegisterOwner(drainOwnerInstance, owner, owner+" name", "boot/"+owner); err != nil {
					t.Fatalf("RegisterOwner(%s): %v", owner, err)
				}
			}
			// The operation's own admission reservation, of the shape the live
			// daemon still held: work admitted under an operation that is over.
			if _, _, err := c.ReserveRoot(drainOwnerInstance, "intake/factory:item-1/effect-26"); err != nil {
				t.Fatalf("ReserveRoot: %v", err)
			}

			st := c.Status()
			if st.Phase != contract.DrainPhase(phase) {
				t.Fatalf("phase = %q, want %q", st.Phase, phase)
			}
			if len(st.Blockers) != 0 {
				t.Fatalf("a settled %s operation reports %d blocker(s): %+v",
					phase, len(st.Blockers), st.Blockers)
			}
		})
	}
}

// TestUnsettledDrainStillReportsItsBlockers is the other half: while an
// operation is being decided, an owner that has not installed its gate and a
// reservation that has not reached one are exactly what the status has to show.
func TestUnsettledDrainStillReportsItsBlockers(t *testing.T) {
	for _, phase := range unsettledPhases {
		t.Run(phase, func(t *testing.T) {
			c := coordinatorInPhase(t, phase)
			const owner = "project:/busy"
			if _, _, err := c.RegisterOwner(drainOwnerInstance, owner, "busy", "boot/busy"); err != nil {
				t.Fatalf("RegisterOwner: %v", err)
			}
			// A child being created is admitted before its process exists, so it
			// is its own blocker until the work reaches an owner.
			res, _, err := c.ReserveRoot(drainOwnerInstance, "intake/factory:item-2/effect-3")
			if err != nil {
				t.Fatalf("ReserveRoot: %v", err)
			}

			blockers := drainBlockers(c.Status())
			b, ok := blockers[owner]
			if !ok {
				t.Fatalf("the owner that has not installed its gate is not reported under %s: %v",
					phase, blockerIDs(blockers))
			}
			if !b.Installing {
				t.Fatalf("blocker for %q = %+v, want it reported as installing", owner, b)
			}
			if r, ok := blockers[res.ID]; !ok || r.Waiting != 1 {
				t.Fatalf("the outstanding reservation is not reported under %s: %v",
					phase, blockerIDs(blockers))
			}
		})
	}
}

// TestRegisteringUnderASettledRecordLeavesTheGateOpen is the gate lifecycle the
// projection depends on: a process that starts after the operation settled
// installs nothing for it, so its gate is open and a later request is what asks
// it to close again.
func TestRegisteringUnderASettledRecordLeavesTheGateOpen(t *testing.T) {
	for _, phase := range settledPhases {
		t.Run(phase, func(t *testing.T) {
			c := coordinatorInPhase(t, phase)
			const owner = "project:/work"
			if _, _, err := c.RegisterOwner(drainOwnerInstance, owner, "work", "boot/work"); err != nil {
				t.Fatalf("RegisterOwner: %v", err)
			}
			if gate := coordinatorGate(c, owner); gate != drainGateThawed {
				t.Fatalf("gate under a settled %s operation = %q, want %q (open)", phase, gate, drainGateThawed)
			}

			// The next request is what re-arms every owner: a new operation asks
			// the same owner for a gate, and it is a blocker until it answers.
			st := c.Status()
			next, err := c.Start(drainOwnerInstance, drainTestPair("pair-next"), drainRunningPair, st.Revision)
			if err != nil {
				t.Fatalf("Start after the settled %s operation: %v", err, err)
			}
			if next.Phase != contract.DrainPhaseInstalling {
				t.Fatalf("phase of the next request = %q, want %q", next.Phase, contract.DrainPhaseInstalling)
			}
			if gate := coordinatorGate(c, owner); gate != drainGateInstalling {
				t.Fatalf("gate under the next request = %q, want %q", gate, drainGateInstalling)
			}
			if blockers := drainBlockers(c.Status()); len(blockers) != 1 || !blockers[owner].Installing {
				t.Fatalf("the next request reports %v, want the one owner installing its gate",
					blockerIDs(blockers))
			}
		})
	}
}

// TestAFleetReregisteringOwnersUnderASettledDrainReportsNoBlockers is the same
// rule on the path the live daemon took: the fleet's own bind registers each
// child it starts after the switch, and the status that reaches an operator has
// no blockers in it.
func TestAFleetReregisteringOwnersUnderASettledDrainReportsNoBlockers(t *testing.T) {
	x := newDrainOwnerFixture(t)
	c := settledDrainCoordinator(t, string(contract.DrainPhaseActive))
	x.f.SetDrainCoordinator(c)
	ctx := ctlContext(t)

	for _, id := range []string{"worker-1", "worker-2"} {
		if _, err := x.f.startRuntime(ctx, Agent{ID: id, Project: t.TempDir(), SourceKind: "git"}); err != nil {
			t.Fatalf("start the worker whose session outlived the switch: %v", err)
		}
	}

	st := c.Status()
	if st.Phase != contract.DrainPhaseActive {
		t.Fatalf("phase = %q, want %q", st.Phase, contract.DrainPhaseActive)
	}
	if len(st.Blockers) != 0 {
		t.Fatalf("re-registered owners are reported as holds under a settled operation: %+v", st.Blockers)
	}
	for _, id := range []string{"worker-1", "worker-2"} {
		if gate := coordinatorGate(c, drainOwnerAgent(id)); gate == drainGateInstalling {
			t.Fatalf("%s is at %q after the switch, want an open gate", id, gate)
		}
	}
}
