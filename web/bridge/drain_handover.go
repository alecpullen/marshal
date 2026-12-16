package bridge

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"

	"marshal/web/bridge/contract"
	"marshal/web/bridge/drainstate"
)

// The fleet's answer to "which agents are running, and what can a new daemon
// drive?" (fast restart, R3).
//
// The drain coordinator decides the kind of a waiting operation — hand-over or
// full drain — and it decides it under its own lock. Calling back into the fleet
// from there would be the lock order that deadlocks (d.mu then the coordinator
// is the documented order, never the reverse), so the fleet publishes what the
// decision needs as a snapshot this file rebuilds, and the coordinator reads it
// without taking any fleet lock.
//
// The snapshot is deliberately conservative in one direction only: an agent it
// cannot describe — one whose record cannot be read, one with no control level,
// one that is not socket-served — appears in it with what is known, so the
// decision names it in a full drain's reason instead of forgetting it. An empty
// snapshot means no agent is running, which is the one case with nothing to
// carry.

// recordedKind is the kind the committed record carries, which is what a start
// that inherited an activation reads: the live plan is a statement about the
// agents running now, and a process that has not yet met them cannot answer it.
// The record is the operation's own account of how it ended.
func (c *drainCoordinator) recordedKind() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.held {
		return ""
	}
	return c.rec.Kind
}

// liveKind is how the operation in flight would end right now, under the agents
// running at this moment, or "" when no operation is in flight.
//
// It is the live plan and not the recorded one, because the two answer different
// questions: the record is how a settled operation ended, and this is whether the
// work running now will be carried or waited for. The restart paths read it to
// decide which holds are the bridge's own — a re-exec ends those — and which
// belong to an agent that keeps running (fast restart, R3).
func (c *drainCoordinator) liveKind() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.held {
		return ""
	}
	return c.planLocked(c.rec.Target).Kind
}

// noteHandoverActivation marks a process that started into an activation a
// hand-over committed, so admission stays shut until the gates it carried are
// open again (fast restart, R3, Decision 4).
//
// It reads the record, not a caller's claim and not the live plan: only a settled
// `active` operation whose recorded kind is a hand-over carried agents across the
// re-exec. A full drain stopped every agent and started new ones, so its gates
// were never closed, and a start with no operation at all has nothing to reopen.
func (f *Fleet) noteHandoverActivation() {
	d := f.drainOwners()
	if d == nil {
		return
	}
	st := d.c.Status()
	if st.Phase == contract.DrainPhaseActive && d.c.recordedKind() == drainstate.KindHandover {
		d.opening.Store(true)
	}
}

// OpenHandoverGates asks every agent this process reattached to open the gate the
// previous daemon closed on it, for the operation the record names as active, and
// releases admission once it has.
//
// It is the second half of the hand-over (R3, Decision 4): the agents were left
// running with their gates shut, so nothing new may be admitted into them until
// they are open. It runs after the reattach passes have found the agents — an
// owner with no process yet is reported, and its sessions restore through the
// ordinary recovery path — and before the fleet's own admission opens.
//
// It answers the owners it opened and the ones it could not. An unreattachable
// agent is reported rather than waited for: its record is swept, its sessions
// recover the way any lost agent's do, and holding admission shut for a process
// that is gone would be a daemon that never admits anything again.
func (f *Fleet) OpenHandoverGates(ctx context.Context) (opened, unreachable []string) {
	d := f.drainOwners()
	if d == nil {
		return nil, nil
	}
	if !d.opening.Load() {
		return nil, nil
	}
	id := d.operationID()
	if id != "" {
		for _, owner := range d.ownerIDs() {
			child := f.drainChildFor(owner)
			if child == nil {
				unreachable = append(unreachable, owner)
				continue
			}
			if err := d.openGate(ctx, owner, child, id); err != nil {
				slog.Default().Warn("webbridge: a carried agent did not reopen its gate", "owner", owner, "err", err)
				unreachable = append(unreachable, owner)
				continue
			}
			opened = append(opened, owner)
		}
	}
	// The fence lifts before the release below, and it lifts whatever happened
	// above: holding admission shut for a process that is gone would be a daemon
	// that never admits anything again, and the sessions of an agent that could
	// not be reached recover through the ordinary path.
	d.opening.Store(false)
	// What the drain deferred is released now, through the dispatcher that
	// refused it. It could not happen during recovery — the startup release runs
	// while this fence is up, and a hand-over's admission is shut until the gates
	// are open — so this is the pass that resumes it, exactly as a withdrawal's
	// release resumes what it held (fast restart, R3).
	if !d.busy() {
		f.releaseHeldIntake(context.WithoutCancel(ctx))
	}
	return opened, unreachable
}

// openGate asks one reattached agent to withdraw the operation the record names,
// and records that its gate is open again.
func (d *fleetDrain) openGate(ctx context.Context, owner string, child *Child, id string) error {
	sctx, cancel := context.WithTimeout(ctx, drainInstallTimeout)
	defer cancel()
	raw, err := child.Request(sctx, drainThawMethod, map[string]any{"drainId": id})
	if err != nil {
		return err
	}
	res, err := parseDrainThawReply(raw)
	if err != nil {
		return fmt.Errorf("bridge: the agent's thaw reply cannot be read: %w", err)
	}
	if !res.Thawed || res.State.Gate != drainGateOpen {
		return fmt.Errorf("bridge: the agent did not open its gate (gate %q, thawed %t)", res.State.Gate, res.Thawed)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	o := d.memberLocked(owner, owner)
	o.gate, o.reportGate = drainGateThawed, drainGateThawed
	o.detail, o.reportDetail = "", ""
	d.ackLocked(owner, o)
	return nil
}

func (f *Fleet) drainAgentFacts() []drainAgentFact {
	if f == nil {
		return nil
	}
	if snapshot := f.drainAgentSnapshot.Load(); snapshot != nil {
		return *snapshot
	}
	return nil
}

// refreshDrainAgents rebuilds the snapshot from the processes running now.
//
// It is called wherever the set can have changed — an install pass, a drain
// request, a status read — rather than from every agent start and stop, because
// the answer is only ever needed at a decision and the decision is what asks.
// Nothing waits on it: a stale snapshot can only make the drain more cautious
// (a missing agent is not carried, a present one is), and every path that
// decides refreshes first.
func (f *Fleet) refreshDrainAgents() {
	if f == nil {
		return
	}
	facts := f.liveDrainAgents()
	f.drainAgentSnapshot.Store(&facts)
}

// liveDrainAgents is the running agents and project children, one fact each.
func (f *Fleet) liveDrainAgents() []drainAgentFact {
	var out []drainAgentFact

	f.mu.Lock()
	type running struct {
		id    string
		child *Child
	}
	running_ := make([]running, 0, len(f.runtimes))
	for id, rt := range f.runtimes {
		if rt == nil || rt.child == nil || rt.child.ended() {
			continue
		}
		running_ = append(running_, running{id: id, child: rt.child})
	}
	f.mu.Unlock()
	for _, r := range running_ {
		out = append(out, f.drainAgentFactFor(f.drainAgentName(r.id), r.child))
	}

	for _, pc := range f.projectChildSnapshot() {
		pc.mu.Lock()
		child, ready := pc.child, pc.ready
		pc.mu.Unlock()
		if child == nil || !ready || child.ended() {
			continue
		}
		out = append(out, f.drainAgentFactFor(projectDisplayName(pc.root), child))
	}
	return out
}

// drainAgentName is how one fleet agent is named in a full drain's reason: the
// name its record carries, else its identity. Never a path.
func (f *Fleet) drainAgentName(id string) string {
	if f.ws != nil {
		if a, ok := f.ws.Agent(id); ok && a.Name != "" {
			return a.Name
		}
	}
	return id
}

// projectDisplayName is how one project child is named in a full drain's reason:
// the last element of its root, which a reader recognizes, never the whole path.
func projectDisplayName(root string) string {
	if name := filepath.Base(filepath.Clean(root)); name != "" && name != "." && name != string(filepath.Separator) {
		return name
	}
	return root
}

// drainAgentFactFor describes one running child for the hand-over decision.
//
// Socket-served means the next daemon can reconnect to the process: a host
// agent or project child on its own control socket, or a containerized agent,
// whose control channel already outlives a bridge restart. Anything else is the
// pipe fallback, which the re-exec closes — so a hand-over would end the very
// work it exists to preserve, and the drain is full.
//
// The control level is what the agent's build reported when it was recorded. A
// containerized agent's build is the image's, which the host does not probe, so
// it reports none and the drain is full; a host agent reports the level its
// daemon started it with, refreshed from agent/identity when it is reattached.
func (f *Fleet) drainAgentFactFor(name string, child *Child) drainAgentFact {
	fact := drainAgentFact{Name: name}
	switch {
	case child == nil:
		return fact
	case child.Socket != nil:
		fact.SocketServed = true
		if rec, err := readAgentRecord(agentRecordPath(f.stateDir, child.Socket.Key)); err == nil {
			fact.ControlLevel = rec.ControlLevel
		}
	case child.Containerized:
		// It survives, but its build is the image's and its control level is not
		// recorded on this host: named in the reason rather than assumed.
		fact.SocketServed = true
	}
	return fact
}
