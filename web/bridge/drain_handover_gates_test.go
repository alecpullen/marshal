package bridge

import (
	"testing"
	"time"

	"marshal/web/bridge/contract"
	"marshal/web/bridge/drainstate"
)

// The new generation's half of a hand-over (fast restart, R3, Decision 4): the
// agents were left running with their gates shut, so the process that reattaches
// to them opens those gates for the operation it records as active — and it does
// that before it admits anything, because a prompt delivered to an agent still
// holding a closed gate is refused.

// activeHandoverCoordinator is a coordinator over an `active` operation a
// hand-over committed: exactly what the next daemon restores.
func activeHandoverCoordinator(t *testing.T) *drainCoordinator {
	t.Helper()
	j := newDrainTestJournal(drainOwnerInstance)
	if err := j.CompareAndSave(0, drainstate.Record{
		RequestID: "drain-handover",
		Phase:     drainstate.PhaseActive,
		Kind:      drainstate.KindHandover,
		Target:    drainTestPair("pair-active"),
	}); err != nil {
		t.Fatalf("record the hand-over activation: %v", err)
	}
	c, err := newDrainCoordinator(drainCoordinatorConfig{
		Journal:    j,
		InstanceID: drainOwnerInstance,
		BootID:     drainOwnerBootID,
		Now:        func() time.Time { return time.Unix(1700000000, 0).UTC() },
		NewID:      drainTestIDs(),
		Agents: func() []drainAgentFact {
			return []drainAgentFact{socketAgent("worker-a", 1)}
		},
	})
	if err != nil {
		t.Fatalf("newDrainCoordinator: %v", err)
	}
	return c
}

// TestNewGenerationOpensReattachedGatesBeforeAdmission is the ordering Decision 4
// requires: admission stays shut until every agent the hand-over carried has had
// its gate opened for the operation the record names as active.
func TestNewGenerationOpensReattachedGatesBeforeAdmission(t *testing.T) {
	x := newDrainOwnerFixture(t)
	f := x.f
	ctx := ctlContext(t)
	// The process that comes up restores the operation the hand-over activated.
	f.SetDrainCoordinator(activeHandoverCoordinator(t))

	root := t.TempDir()
	if _, err := f.Spawn(ctx, root, SpawnOptions{Name: "worker"}); err != nil {
		t.Fatalf("spawn the agent the hand-over carried: %v", err)
	}
	gate := x.gateForRoot(root)
	if gate == nil {
		t.Fatal("the project child's gate was not created")
	}

	// This start is one that must reopen what it inherited.
	f.noteHandoverActivation()
	if !f.drainOwners().busy() {
		t.Fatal("admission was open before the carried gates were reopened")
	}
	gate.mu.Lock()
	before := gate.thaws
	gate.mu.Unlock()

	opened, unreachable := f.OpenHandoverGates(ctx)
	if len(unreachable) > 0 {
		t.Fatalf("unreachable = %v, want every reattached agent opened", unreachable)
	}
	if len(opened) != 1 {
		t.Fatalf("opened = %v, want the one agent this start reattached to", opened)
	}
	gate.mu.Lock()
	after := gate.thaws
	gate.mu.Unlock()
	if after != before+1 {
		t.Fatalf("the agent was asked to thaw %d times, want one more than the %d it had: its gate must be opened for the active operation", after, before)
	}
	// The record is the daemon's: the owner is reported thawed, so nothing reads
	// as still holding the gate, and admission is open again.
	if got, want := drainMemberGate(f.drainOwners(), drainOwnerProject(root)), drainGateThawed; got != want {
		t.Fatalf("owner gate = %q, want %q", got, want)
	}
	if f.drainOwners().busy() {
		t.Fatal("admission is still shut after every carried gate was opened")
	}
}

// TestRefusedThawIsReportedNotRecordedAsOpened pins the reply check against the
// real daemon/drain_thaw shape (state.gate nested, thawed separate): a process
// that refuses the withdrawal — as it does for a drain ID naming another
// operation — must be reported unreachable, not recorded as opened while it
// keeps refusing every submission.
func TestRefusedThawIsReportedNotRecordedAsOpened(t *testing.T) {
	x := newDrainOwnerFixture(t)
	f := x.f
	ctx := ctlContext(t)
	f.SetDrainCoordinator(activeHandoverCoordinator(t))

	root := t.TempDir()
	if _, err := f.Spawn(ctx, root, SpawnOptions{Name: "worker"}); err != nil {
		t.Fatalf("spawn the agent the hand-over carried: %v", err)
	}
	gate := x.gateForRoot(root)
	if gate == nil {
		t.Fatal("the project child's gate was not created")
	}
	gate.mu.Lock()
	gate.refuseThaw = true
	gate.mu.Unlock()

	f.noteHandoverActivation()
	opened, unreachable := f.OpenHandoverGates(ctx)
	if len(opened) != 0 {
		t.Fatalf("opened = %v, want none: the agent refused the withdrawal", opened)
	}
	if len(unreachable) != 1 || unreachable[0] != drainOwnerProject(root) {
		t.Fatalf("unreachable = %v, want the refusing agent reported", unreachable)
	}
}

// TestUnreattachableAgentIsReportedAndRecovered is the other half: an agent this
// process could not reach is reported, and admission opens anyway. Holding
// admission shut for a process that is gone would be a daemon that never admits
// anything again; its sessions recover through the ordinary path.
func TestUnreattachableAgentIsReportedAndRecovered(t *testing.T) {
	x := newDrainOwnerFixture(t)
	f := x.f
	ctx := ctlContext(t)
	f.SetDrainCoordinator(activeHandoverCoordinator(t))

	root := t.TempDir()
	if _, err := f.Spawn(ctx, root, SpawnOptions{Name: "worker"}); err != nil {
		t.Fatalf("spawn the agent the hand-over carried: %v", err)
	}
	// An owner with no live process: the record outlived the agent it described,
	// which is what a killed container or a swept record leaves behind.
	d := f.drainOwners()
	d.mu.Lock()
	d.memberLocked("owner-vanished", "vanished")
	d.mu.Unlock()

	f.noteHandoverActivation()
	opened, unreachable := f.OpenHandoverGates(ctx)
	if len(opened) != 1 {
		t.Fatalf("opened = %v, want the live agent", opened)
	}
	if len(unreachable) != 1 || unreachable[0] != "owner-vanished" {
		t.Fatalf("unreachable = %v, want the owner with no process reported", unreachable)
	}
	if f.drainOwners().busy() {
		t.Fatal("admission stayed shut because one carried agent could not be reattached")
	}
	// And the operation the hand-over committed is still what the daemon reports:
	// the agent that could not be reached is a recovery case, not a failed swap.
	st := d.c.Status()
	if got, want := st.Phase, contract.DrainPhaseActive; got != want {
		t.Fatalf("phase = %q, want %q", got, want)
	}
}
