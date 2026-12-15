package bridge

import "path/filepath"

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

// drainAgentFacts is the snapshot the coordinator reads. It is nil before the
// first refresh, which reads as "no agents running": a daemon that has started
// nothing has nothing a hand-over could fail to carry.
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
