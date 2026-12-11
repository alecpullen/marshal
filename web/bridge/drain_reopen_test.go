package bridge

// A worker session started while the daemon was being switched used to stay
// closed to new work after the switch.
//
// The daemon being replaced handed the worker's process the operation's gate
// while draining. A process that outlives that daemon — a containerized worker is
// the case — kept the gate, and once the operation settled nothing asked it to
// open again: every prompt to the worker was refused with daemon_draining while
// the daemon's own admission was open. A child the new daemon reaches has to be
// opened with the daemon (docs/daemon/durable-restart-drain.md, "Durability and
// failed activation").

import (
	"testing"

	"marshal/web/bridge/contract"
)

// gateState is the gate the fake process is answering with.
func (g *drainGateFake) gateState() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.gate
}

// thawRequests is how many withdrawals the fleet asked this process for.
func (g *drainGateFake) thawRequests() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.thaws
}

// TestAWorkerSessionFromASwitchOpensWithTheDaemon is the switch's aftermath: the
// operation settled at `active`, the worker's process still carries the gate the
// previous daemon installed, and attaching it opens that gate without fencing it
// again.
func TestAWorkerSessionFromASwitchOpensWithTheDaemon(t *testing.T) {
	x := newDrainOwnerFixture(t)
	// `active` is what a committed activation leaves on disk: the operation
	// outlives the drain it describes, so the daemon that inherits it installs
	// nothing on the children it reaches.
	x.f.SetDrainCoordinator(settledDrainCoordinator(t, string(contract.DrainPhaseActive)))
	ctx := ctlContext(t)

	agent := Agent{ID: "worker-5", Project: t.TempDir(), SourceKind: "git"}
	if _, err := x.f.startRuntime(ctx, agent); err != nil {
		t.Fatalf("start the worker whose session was started during the switch: %v", err)
	}
	gate := x.gate(agent.ID)
	if gate == nil {
		t.Fatal("the worker's process was not registered")
	}
	// The fake process starts on the gate the old daemon left (`drained`), so a
	// gate that is open here was opened by this daemon, not by the fixture.
	if got := gate.installRequests(); got != 0 {
		t.Fatalf("the settled operation was installed on the new daemon's child %d times, want none", got)
	}
	if got := gate.thawRequests(); got != 1 {
		t.Fatalf("the fleet asked the process to open %d times, want once", got)
	}
	if got := gate.gateState(); got != "open" {
		t.Fatalf("the worker's gate is %q after the switch, want it open", got)
	}
}

// TestAWorkerSessionThatWasNeverGatedIsLeftOpen is the same path for a process
// that never held a gate: the withdrawal is harmless, and the owner is not
// reported as still installing.
func TestAWorkerSessionThatWasNeverGatedIsLeftOpen(t *testing.T) {
	x := newDrainOwnerFixture(t)
	x.f.SetDrainCoordinator(settledDrainCoordinator(t, string(contract.DrainPhaseActive)))
	ctx := ctlContext(t)

	agent := Agent{ID: "worker-6", Project: t.TempDir(), SourceKind: "git"}
	if _, err := x.f.startRuntime(ctx, agent); err != nil {
		t.Fatalf("start the worker: %v", err)
	}
	gate := x.gate(agent.ID)
	if gate == nil {
		t.Fatal("the worker's process was not registered")
	}
	if got := gate.gateState(); got != "open" {
		t.Fatalf("the worker's gate is %q, want it open", got)
	}
	if got := x.f.drainOwners().recordedGate(drainOwnerAgent(agent.ID)); got != drainGateThawed {
		t.Fatalf("the fleet records gate %q for an open process, want %q", got, drainGateThawed)
	}
}

// recordedGate is the gate the fleet's account holds for one owner.
func (d *fleetDrain) recordedGate(owner string) drainGate {
	d.mu.Lock()
	defer d.mu.Unlock()
	if o := d.owners[owner]; o != nil {
		return o.gate
	}
	return ""
}
