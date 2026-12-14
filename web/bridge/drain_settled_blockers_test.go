package bridge

// A settled operation reports no owner holds — but the work admitted after it is
// still work, and it is still reported.
//
// A live daemon reported 76 blockers for an operation that had settled at
// `active`, with `running` equal to the recorded target and the status's own
// words saying "Nothing.": 75 owners the new incarnation re-registered after the
// activation, each listed as still installing its admission gate, plus one
// admission reservation. Nothing advances a gate once the phase is settled — the
// fleet takes no acknowledgement for a settled record — so those 75 were holds
// that could never resolve, and the operator surface claimed work the daemon did
// not have. That is where the owner half stops: an owner hold under a settled
// record is a phantom.
//
// The reservation half is not. Admission reopens once the phase settles
// (busy() is false), so a reservation visible under a settled record is work
// admitted *after* that operation finished — a child being created, a workspace
// build, an external-agent install, a peer send. Hiding it makes "no blockers" a
// lie for as long as the record is held, which for a settled `failed` is
// indefinitely. The old report read the reservation's DrainID tag as "this work
// belongs to the finished operation"; the tag names the record that was in
// flight, not the operation the work belongs to.
//
// The rules these tests hold in place: a settled phase projects no owner hold, it
// still projects every outstanding admission, an admission taken under a settled
// record is not tagged with it, and re-registering an owner under one leaves its
// gate open rather than at `installing`. None of them is a licence to weaken an
// unsettled phase, which is what the owner blocker list exists for.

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

// TestASettledDrainReportsTheWorkAdmittedAfterIt is the live report minus its
// phantom half: the operation settled, the new process re-registered every owner
// it found, and one admission was outstanding. The owners are not holds; the
// admission is, and it is reported.
func TestASettledDrainReportsTheWorkAdmittedAfterIt(t *testing.T) {
	owners := []string{"project:/work", "project:/other", "agent:own"}
	for _, phase := range settledPhases {
		t.Run(phase, func(t *testing.T) {
			c := coordinatorInPhase(t, phase)
			// The incarnation that starts after the operation settled registers
			// the owners it discovers, exactly as the fleet's bind does.
			for _, owner := range owners {
				if _, _, err := c.RegisterOwner(drainOwnerInstance, owner, owner+" name", "boot/"+owner); err != nil {
					t.Fatalf("RegisterOwner(%s): %v", owner, err)
				}
			}
			// A child being created under the settled record: admitted after the
			// operation finished, and still work this daemon has to report.
			res, _, err := c.ReserveRoot(drainOwnerInstance, "intake/factory:item-1/effect-26")
			if err != nil {
				t.Fatalf("ReserveRoot: %v", err)
			}

			st := c.Status()
			if st.Phase != contract.DrainPhase(phase) {
				t.Fatalf("phase = %q, want %q", st.Phase, phase)
			}
			if len(st.Blockers) != 1 {
				t.Fatalf("a settled %s operation with one outstanding admission reports %d blocker(s): %+v",
					phase, len(st.Blockers), st.Blockers)
			}
			b := st.Blockers[0]
			if b.Owner != res.ID {
				t.Fatalf("blocker = %+v, want the admission reservation %q", b, res.ID)
			}
			if b.Waiting != 1 || b.Running != 0 || b.Installing {
				t.Fatalf("the admission blocker = %+v, want one waiting admission and nothing else", b)
			}
			for _, owner := range owners {
				if _, ok := drainBlockers(st)[owner]; ok {
					t.Fatalf("the re-registered owner %q is reported as a hold under a settled %s operation: %+v",
						owner, phase, st.Blockers)
				}
			}
		})
	}
}

// TestASettledDrainHidesNoOwnerStillInstalling is the live shape on the path
// that produced it: owners hold gates for an operation, the operation settles
// without any of them answering, and none of them reaches an operator — while
// the admissions, the one the operation was waiting on and the one taken after
// it, both do.
func TestASettledDrainHidesNoOwnerStillInstalling(t *testing.T) {
	c := coordinatorInPhase(t, drainstate.PhaseInstalling)
	owners := []string{"project:/work", "project:/other", "agent:a", "agent:b"}
	for _, owner := range owners {
		if _, _, err := c.RegisterOwner(drainOwnerInstance, owner, owner+" name", "boot/"+owner); err != nil {
			t.Fatalf("RegisterOwner(%s): %v", owner, err)
		}
	}
	// The work the operation was waiting on when the operator forced the restart.
	inFlight, _, err := c.ReserveRoot(drainOwnerInstance, "intake/factory:item-3/effect-1")
	if err != nil {
		t.Fatalf("ReserveRoot: %v", err)
	}
	// A forced restart settles the operation without a single gate closing.
	if _, err := c.override(drainOwnerInstance, "the operator forced the restart"); err != nil {
		t.Fatalf("override: %v", err)
	}
	for _, owner := range owners {
		if gate := coordinatorGate(c, owner); gate != drainGateInstalling {
			t.Fatalf("%q is at %q after the forced restart, want the %q no gate ever left",
				owner, gate, drainGateInstalling)
		}
	}
	// And one admission after the settle, which is the case the old report hid.
	after, _, err := c.ReserveRoot(drainOwnerInstance, "intake/factory:item-3/effect-2")
	if err != nil {
		t.Fatalf("ReserveRoot after the settle: %v", err)
	}

	st := c.Status()
	if st.Phase != contract.DrainPhaseOverridden {
		t.Fatalf("phase = %q, want %q", st.Phase, contract.DrainPhaseOverridden)
	}
	blockers := drainBlockers(st)
	for _, owner := range owners {
		if b, ok := blockers[owner]; ok {
			t.Fatalf("the owner %q, still at %q, is reported under the settled operation: %+v",
				owner, drainGateInstalling, b)
		}
	}
	if b, ok := blockers[inFlight.ID]; !ok || b.Waiting != 1 {
		t.Fatalf("the admission the operation was waiting on is not reported: %v", blockerIDs(blockers))
	}
	if b, ok := blockers[after.ID]; !ok || b.Waiting != 1 {
		t.Fatalf("the admission taken after the settle is not reported: %v", blockerIDs(blockers))
	}
	if len(blockers) != 2 {
		t.Fatalf("report = %v, want exactly the two admissions", blockerIDs(blockers))
	}
}

// TestAdmissionUnderASettledOperationIsNotAttributedToIt is the tagging rule:
// a reservation names the operation in flight only while that operation is
// unsettled, so a settled record never owns work taken after it — and the
// admission it takes is still reported, because no owner line is drawn to carry
// it.
func TestAdmissionUnderASettledOperationIsNotAttributedToIt(t *testing.T) {
	for _, phase := range settledPhases {
		t.Run(phase, func(t *testing.T) {
			c := coordinatorInPhase(t, phase)
			// The owner is registered, which under an unsettled operation would
			// let its own line carry the work. Under a settled one there is no
			// owner line, so the admission has to carry itself.
			const owner = "project:/work"
			if _, _, err := c.RegisterOwner(drainOwnerInstance, owner, "work", "boot/work"); err != nil {
				t.Fatalf("RegisterOwner: %v", err)
			}
			res, _, err := c.ReserveRoot(drainOwnerInstance, owner)
			if err != nil {
				t.Fatalf("ReserveRoot: %v", err)
			}
			if res.DrainID != "" {
				t.Fatalf("an admission under the settled %s operation is tagged %q, want no operation",
					phase, res.DrainID)
			}
			blockers := drainBlockers(c.Status())
			if b, ok := blockers[res.ID]; !ok || b.Waiting != 1 {
				t.Fatalf("the admission is not reported under the settled %s operation: %v",
					phase, blockerIDs(blockers))
			}
			if _, ok := blockers[owner]; ok {
				t.Fatalf("the registered owner %q is reported under the settled %s operation: %v",
					owner, phase, blockerIDs(blockers))
			}
		})
	}
	// And the other side of the rule: while the operation is unsettled the
	// admission does name it, which is what makes the tag mean anything.
	for _, phase := range unsettledPhases {
		t.Run("unsettled/"+phase, func(t *testing.T) {
			c := coordinatorInPhase(t, phase)
			res, st, err := c.ReserveRoot(drainOwnerInstance, "project:/new")
			if err != nil {
				t.Fatalf("ReserveRoot: %v", err)
			}
			if st.OperationID == "" {
				t.Fatalf("the %s operation reports no identity to attribute the admission to", phase)
			}
			if res.DrainID != st.OperationID {
				t.Fatalf("an admission under the unsettled %s operation is tagged %q, want %q",
					phase, res.DrainID, st.OperationID)
			}
			if _, ok := drainBlockers(st)[res.ID]; !ok {
				t.Fatalf("the admission is not reported under the unsettled %s operation", phase)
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
				t.Fatalf("Start after the settled %s operation: %v", phase, err)
			}
			if next.Phase != contract.DrainPhase(drainstate.PhaseInstalling) {
				t.Fatalf("phase of the next request = %q, want %q", next.Phase, drainstate.PhaseInstalling)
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
// child it starts after the switch, and, once each child's admission is
// accounted for, the status that reaches an operator has no blockers in it.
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
