package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
)

// factoryOwnsState reports whether an item in this state holds anything the
// factory must keep alive: a worker, a branch, a lane. A discarded item never
// ran, so it owns nothing.
func factoryOwnsState(state string) bool {
	return state != "draft" && state != "closed" && state != "stopped" && state != "discarded"
}

// factoryBranchOwned reports whether the item's branch is one the factory made
// for it, which is what every ownership check reads before a checkout is driven.
// The branch an item is created on is always its own. So is the one a new_pr
// delivery choice moved the work to (factoryDeliveryBranch), but only while
// the item stands on the branch its delivery record names: a record naming
// another branch makes none of them the item's own.
func factoryBranchOwned(i FactoryItem) bool {
	if i.Branch == "marshal/factory/"+i.ID {
		return true
	}
	d := i.Delivery
	return d != nil && d.Choice == "new_pr" && d.Branch != "" && i.Branch == d.Branch
}
func factoryItemOwnsAgent(i FactoryItem, agentID string) bool {
	for _, w := range i.Workers {
		if w.AgentID == agentID {
			return true
		}
	}
	for _, e := range i.Effects {
		if e.Worker != nil && e.Worker.AgentID == agentID {
			return true
		}
	}
	return false
}
func factoryItemOwnsBranch(i FactoryItem, repoID, branch string) bool {
	return i.RepoID != "" && i.RepoID == repoID && i.Branch != "" && i.Branch == branch
}
func (c *FactoryController) OwnsAgent(agentID string) (string, bool) {
	if c == nil || c.store == nil {
		return "", false
	}
	for _, i := range c.store.List() {
		if factoryItemOwnsAgent(i, agentID) {
			return i.ID, factoryOwnsState(i.State)
		}
	}
	return "", false
}
func (c *FactoryController) OwnsBranch(repoID, branch string) bool {
	if c == nil || c.store == nil {
		return false
	}
	for _, i := range c.store.List() {
		if factoryOwnsState(i.State) && factoryItemOwnsBranch(i, repoID, branch) {
			return true
		}
	}
	return false
}

// The token is an unexported context value; wire clients cannot supply it.
type factoryOwnershipKey struct{}

func factoryInternalContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, factoryOwnershipKey{}, true)
}
func (f *Fleet) checkFactoryAction(agentID, action string) error {
	return f.checkFactoryActionContext(context.Background(), agentID, action)
}
func (f *Fleet) checkFactoryActionContext(ctx context.Context, agentID, action string) error {
	if ctx.Value(factoryOwnershipKey{}) == true {
		return nil
	}
	if f.factory != nil {
		if id, active := f.factory.OwnsAgent(agentID); active {
			return fmt.Errorf("%w: agent %s belongs to factory item %s; %s is controlled by the factory", ErrFactoryConflict, agentID, id, action)
		}
	}
	if a, ok := f.ws.Agent(agentID); ok && a.FactoryItemID != "" {
		// A missing controller or unknown journal state must fail closed.
		if f.factory == nil {
			return fmt.Errorf("%w: factory ownership unavailable for agent %s", ErrFactoryConflict, agentID)
		}
		if _, active := f.factory.OwnsAgent(agentID); active {
			return fmt.Errorf("%w: factory worker %s", ErrFactoryConflict, agentID)
		}
	}
	return nil
}

// factoryControlsAgent reports whether a's factory item still controls it:
// the item lists it as a worker and has not closed or stopped. Until then the
// item alone starts the worker and alone retires its checkout. A factory agent
// whose ownership cannot be read is treated as controlled, so a missing
// controller fails closed, as checkFactoryActionContext does.
func (f *Fleet) factoryControlsAgent(a Agent) bool {
	if a.FactoryItemID == "" {
		return false
	}
	if f.factory == nil {
		return true
	}
	_, active := f.factory.OwnsAgent(a.ID)
	return active
}
func (f *Fleet) factoryOwnsBranch(repoID, branch string) bool {
	return f.factory != nil && f.factory.OwnsBranch(repoID, branch)
}

// factoryRestoreRoute is the routing a factory worker's saved session is
// loaded with: the route its item's latest approval froze for the worker's
// role, with the role named. It is empty for an agent that is not a factory
// worker, and for one whose item or approval cannot be read: the session then
// restores under the routing the agent recorded for it.
//
// Sending it on every restore, rather than relying on the recorded routing
// alone, is what brings a session started before routing was recorded onto its
// approved route, and keeps a restored worker on the approval in force.
func (f *Fleet) factoryRestoreRoute(a Agent) json.RawMessage {
	if a.FactoryItemID == "" || f.factory == nil || f.factory.store == nil {
		return nil
	}
	item, err := f.factory.store.Get(a.FactoryItemID)
	if err != nil || len(item.Approvals) == 0 {
		return nil
	}
	approval := item.Approvals[len(item.Approvals)-1]
	route := factoryApprovedRoute(approval.Config, a.FactoryRole)
	if a.FactoryRole == "reviewer" {
		route = factoryReviewerRouteFor(item, approval.Revision, 0, approval.Config)
	}
	return factoryWorkerRoute(route, a.FactoryRole)
}

// factorySessionPolicy is the starting policy of a factory worker's session, as
// session/new, session/load and session/resume take it: what the approval's
// config gives the role. A reviewer runs in Ask with the build-and-test grant;
// an implementer runs in Act, with Auto as approved, and carries no verify key.
func factorySessionPolicy(conf FactoryConfig, role string) *sessionPolicy {
	if role == "reviewer" {
		ask, auto, verify := "ask", false, true
		return &sessionPolicy{Mode: ask, Auto: &auto, Verify: &verify}
	}
	act, auto := "act", conf.ImplementerAuto
	return &sessionPolicy{Mode: act, Auto: &auto}
}

// factoryRestorePolicy is the policy a factory worker's saved session is loaded
// with: its item's latest approval, for the worker's role. It is nil for an
// agent that is not a factory worker, and for one whose item or approval cannot
// be read.
func (f *Fleet) factoryRestorePolicy(a Agent) *sessionPolicy {
	if a.FactoryItemID == "" || (a.FactoryRole != "implementer" && a.FactoryRole != "reviewer") || f.factory == nil || f.factory.store == nil {
		return nil
	}
	item, err := f.factory.store.Get(a.FactoryItemID)
	if err != nil || len(item.Approvals) == 0 {
		return nil
	}
	_, onSeat := factoryWorkerSeat(item, &FactoryWorker{SpawnEffectID: a.FactorySpawnEffectID})
	return factoryOnSeatPolicy(factorySessionPolicy(item.Approvals[len(item.Approvals)-1].Config, a.FactoryRole), a.FactoryRole, onSeat)
}

// factoryOnSeatPolicy is the policy of a worker whose seat is a pooled agent
// (onSeat from factoryWorkerSeat). An implementer there runs with Auto on
// whatever the item says, as its spawn does (provider lists L11): an agent
// without Auto stops at its first command. A reviewer keeps its own policy.
func factoryOnSeatPolicy(policy *sessionPolicy, role string, onSeat bool) *sessionPolicy {
	if !onSeat || role != "implementer" {
		return policy
	}
	on := true
	policy.Auto = &on
	return policy
}

// reattachFactoryWorker brings an exact persisted, unparked factory worker back
// after a daemon restart. A containerized worker is reattached only to an
// already running container. A host worker whose socket-served agent is still
// running is reattached to that process the same way, so the turn it kept is
// kept. A host worker whose agent is gone kept no turn: when no effect of the
// item is in flight, its saved session is restored on a fresh runtime the way a
// parked resume restores it (see restoreHostFactoryWorker), and otherwise the
// item keeps the recovery decision.
func (f *Fleet) reattachFactoryWorker(ctx context.Context, item FactoryItem, w FactoryWorker) error {
	if w.Parked {
		return nil
	}
	itemID := item.ID
	a, ok := f.ws.Agent(w.AgentID)
	if !ok || a.FactoryItemID != itemID || a.FactoryRole != w.Role || a.FactorySpawnEffectID != w.SpawnEffectID || a.SessionID == "" || a.SessionID != w.SessionID {
		return ErrFactoryConflict
	}
	if _, err := f.runtimeForAgent(w.AgentID); err == nil {
		return nil
	}
	if a.FactoryParked {
		// The agent record says the worker was given back, which is what the
		// stop of a worker's runtime writes before the item's own journal
		// records the park. A parked worker has no runtime by design: bringing
		// one back here would undo the stop the person asked for, and the
		// attestation that follows it would be refused again for the runtime it
		// had just seen go.
		return nil
	}
	child, err := f.newRuntime(a)
	if err != nil || child == nil {
		return ErrFactoryUncertain
	}
	if !child.Containerized && !f.hostWorkerReattachable(child) {
		// No record names a live process, so there is nothing to reconnect to: a
		// host worker's saved session is restored on a fresh runtime the way a
		// parked resume restores it, unless something was in flight. Anything
		// that is not reattachable keeps today's rule, where a host worker's
		// process died with the daemon.
		if !factoryHostWorkerRestorable(item) {
			return ErrFactoryUncertain
		}
		err := f.restoreHostFactoryWorker(ctx, item, a)
		if err != nil {
			slog.Default().Warn("webbridge: factory host worker not restored after restart; its item keeps the recovery decision",
				"agent", a.ID, "item", itemID, "err", err)
		}
		return err
	}
	if child.Containerized {
		// A containerized worker is reattached only to an already running
		// container. A host worker is proved live by its record above, so it
		// has no container to look for.
		transport, ok := child.Transport.(*containerTransport)
		if !ok {
			return ErrFactoryUncertain
		}
		names, err := transport.listAgentContainers()
		if err != nil {
			return err
		}
		found := false
		for _, name := range names {
			if name == transport.cfg.Name {
				found = true
			}
		}
		if !found {
			return ErrFactoryUncertain
		}
	}
	// The agent is still running — a recorded process answers its token, or the
	// container is up — so the runtime below reattaches to it instead of
	// starting a duplicate (fast restart, R1).
	if err := f.slots.acquire(ctx); err != nil {
		return err
	}
	rt, err := f.startRuntime(ctx, a)
	if err != nil {
		f.releaseAgent(a.ID, false)
		if rt == nil {
			// A refused admission published no runtime for releaseAgent to free
			// the slot through, so the slot this reattach took is returned here.
			f.slots.release()
		}
		return err
	}
	if !child.Containerized && rt != nil && rt.project == nil && rt.child != nil && !rt.child.SocketReattached() {
		// The pre-check said a live process was recorded, but this runtime is a
		// fresh process with no session: the agent died in the gap and the
		// record only looked alive. Loading the saved session into a new process
		// would claim an outcome for whatever turn the dead agent was running —
		// exactly what the recovery decision exists to settle.
		//
		// An agent whose session lives on its project's shared child has no
		// socket-served child of its own to judge: the child either kept the
		// sessions or it is gone, and that is the project child's own reattach.
		if !factoryHostWorkerRestorable(item) {
			f.discardFailedFactoryRuntime(a.ID, rt)
			return ErrFactoryUncertain
		}
	}
	if err := f.restoreSession(ctx, rt, a); err != nil {
		f.releaseAgent(a.ID, false)
		return err
	}
	return nil
}

// hostWorkerReattachable reports whether a host worker's agent may still be
// running on its own control socket, so reattachFactoryWorker can try to
// reconnect to it rather than restore its saved session on a new process (fast
// restart, R1).
//
// This is a hint, not the proof. It reads the record and asks whether its
// process exists, which a zombie the previous image never reaped passes; and it
// must not dial, because a key this image already serves — a project child it
// started — answers one connection at a time and would make a live agent look
// gone. The proof is the reattach itself: after the runtime starts,
// reattachFactoryWorker asks the child whether it reattached
// (Child.SocketReattached) and applies the old decision when it did not. A
// worker on pipes has no record at all, so it answers false here.
func (f *Fleet) hostWorkerReattachable(child *Child) bool {
	if child == nil || !f.socketServed() || child.Socket == nil {
		return false
	}
	rec, err := readAgentRecord(agentRecordPath(child.Socket.StateDir, child.Socket.Key))
	if err != nil {
		return false
	}
	return processAlive(rec.PID)
}

// factoryHostWorkerRestorable reports whether an item's unparked host worker can
// be brought back by restoring its saved session: nothing was in flight when
// the runtime was lost, so no turn outcome is claimed by restoring it. An
// effect that is dispatched or uncertain may have been a turn that was running,
// and its outcome is the recovery decision's to settle. An effect an operator
// attested as stopped, and the fresh resume that follows it, name a worker whose
// saved session must not be reloaded: the fresh resume refuses a live runtime.
func factoryHostWorkerRestorable(item FactoryItem) bool {
	if len(item.Effects) == 0 || factoryLastAttested(item) {
		return false
	}
	last := item.Effects[len(item.Effects)-1]
	if factoryEffectInFlight(item) {
		// A publish runs in the bridge. A completed implementation receipt
		// accounts for the worker's own turn, so reloading its session leaves
		// the publication outcome to Git and the journal.
		return last.Kind == "publish" && factoryPublishCandidate(item, last) != nil
	}
	return last.Status == "completed" || last.Status == "prepared" && last.Kind != "resume"
}

// restoreHostFactoryWorker starts a runtime for a host worker that lost its
// process with the daemon and reloads the saved session, so the observation can
// confirm it idle. It claims no outcome: it is refused while any effect is in
// flight, and a failed start or load stops only the compute it started and
// keeps the owned checkout (factoryControlsAgent), leaving the item to the
// existing recovery decision. A slot is taken without waiting, because this
// runs before the daemon serves.
func (f *Fleet) restoreHostFactoryWorker(ctx context.Context, item FactoryItem, a Agent) error {
	if !factoryHostWorkerRestorable(item) {
		return ErrFactoryUncertain
	}
	release, err := f.beginLifecycle(ctx, a.ID)
	if err != nil {
		return err
	}
	defer release()
	if _, err := f.runtimeForAgent(a.ID); err == nil {
		return nil
	}
	if cur, ok := f.ws.Agent(a.ID); !ok || cur.FactoryParked || cur.SessionID != a.SessionID {
		return ErrFactoryConflict
	}
	if !f.slots.tryAcquire() {
		return fmt.Errorf("%w: no agent slot to restore factory worker %s", ErrFactoryUncertain, a.ID)
	}
	rt, err := f.startRuntime(ctx, a)
	if err != nil {
		f.discardFailedFactoryRuntime(a.ID, rt)
		return err
	}
	if err := f.restoreSession(ctx, rt, a); err != nil {
		if stopErr := f.stopFactoryRuntimeForRetry(rt, a); stopErr != nil {
			return fmt.Errorf("%w; runtime stop unconfirmed: %v", err, stopErr)
		}
		return err
	}
	return nil
}

// discardFailedFactoryRuntime drops the runtime a failed start left behind and
// gives back its slot. The checkout is not touched.
func (f *Fleet) discardFailedFactoryRuntime(id string, rt *agentRuntime) {
	f.mu.Lock()
	dropped := rt != nil && f.runtimes[id] == rt
	if dropped {
		delete(f.runtimes, id)
	}
	f.mu.Unlock()
	if rt != nil && rt.child != nil {
		rt.child.Stop()
	}
	if dropped {
		// The child is stopped, so the owner holds nothing: the drain account is
		// told rather than left to wait on a process the fleet has already
		// ended. Without this a discarded worker parks its owner at
		// "installing", and the operation it belongs to can neither activate nor
		// settle a withdrawal (docs/daemon/durable-restart-drain.md, "Closing the
		// last race").
		f.drainOwnerProcessGone(id)
	}
	if f.egress != nil {
		f.egress.remove(id)
	}
	f.slots.release()
}

// ResumeFactoryWorkerFresh retains the owned checkout but creates a new ACP
// session after a recorded operator attestation. Its effect is journaled by
// the controller before this method is called.
func (f *Fleet) ResumeFactoryWorkerFresh(ctx context.Context, item FactoryItem, previous FactoryWorker) (FactoryWorker, error) {
	a, ok := f.ws.Agent(previous.AgentID)
	if !ok || a.FactoryItemID != item.ID || a.FactoryRole != previous.Role || a.FactorySpawnEffectID != previous.SpawnEffectID || a.SessionID != previous.SessionID || a.Project == "" || len(item.Approvals) == 0 {
		return FactoryWorker{}, ErrFactoryConflict
	}
	if _, err := f.runtimeForAgent(a.ID); err == nil {
		return FactoryWorker{}, ErrFactoryConflict
	}
	if f.git != nil {
		if err := f.confirmRetainedFactoryCheckout(ctx, a.Project, previous.Role, item.Branch); err != nil {
			return FactoryWorker{}, err
		}
	}
	child, err := f.newRuntime(a)
	if err != nil {
		return FactoryWorker{}, err
	}
	if child != nil && child.Containerized {
		transport, ok := child.Transport.(*containerTransport)
		if !ok {
			return FactoryWorker{}, ErrFactoryUncertain
		}
		names, err := transport.listAgentContainers()
		if err != nil {
			return FactoryWorker{}, err
		}
		for _, name := range names {
			if name == transport.cfg.Name {
				return FactoryWorker{}, fmt.Errorf("%w: previous container still running", ErrFactoryConflict)
			}
		}
	}
	// The recreated session must run under the same snapshot the lost one
	// bound: the one this worker's own role's approval froze. The other role's
	// snapshot is not this worker's to apply. A runtime that cannot bind it
	// cannot confirm what the recovered worker is running under, so the worker
	// stays uncertain rather than proceeding on unknown settings.
	approval := item.Approvals[len(item.Approvals)-1]
	subagents := approval.ImplementerSubagents
	var ocrWorker *factoryOCRWorkerBinding
	if previous.Role == "reviewer" {
		subagents = approval.ReviewerSubagents
		// A recovered reviewer is bound to the same trusted OCR worker
		// metadata its spawn bound (factory OCR D2), so session/ocr_review
		// keeps working on the new session.
		ocrWorker = cloneOCRWorker(a.OCRWorker)
		if ocrWorker == nil && approval.Config.OCR != nil && factoryOCRModeActive(approval.Config.OCR.Mode) {
			ocrWorker = &factoryOCRWorkerBinding{
				Project: approval.Config.ProjectRoot,
				Worker:  "reviewer:" + a.FactorySpawnEffectID,
			}
		}
	}
	// A freshly resumed worker whose approved route names an external agent
	// runs on that agent: the same check runs again before a slot is taken, and
	// no subagent snapshot is bound (D4, D7).
	conf := approval.Config
	route := conf.ImplementerRouting
	if previous.Role == "reviewer" {
		route = factoryReviewerRouteFor(item, approval.Revision, 0, conf)
	}
	// An implementer the pool started on an agent resumes on that same agent,
	// and runs with Auto on as its spawn did (provider lists L5, L11).
	seat, onSeat := factoryWorkerSeat(item, &previous)
	if onSeat {
		route = factoryPoolAgentRouting(seat)
	}
	workerAgent, onAgent, err := factoryWorkerAgent(ctx, f, conf, previous.Role, route)
	if err != nil {
		return FactoryWorker{}, err
	}
	var snapshot *FactorySubagentSettings
	if !onAgent && subagents != (FactorySubagentSettings{}) {
		if !f.factorySubagentSettingsSupported(ctx) {
			return FactoryWorker{}, fmt.Errorf("%w: the runtime cannot confirm the approved %s subagent settings", ErrFactoryUncertain, previous.Role)
		}
		snapshot = &subagents
	}
	if !f.slots.tryAcquire() {
		// A factory step claims its slot without waiting: the pass that
		// dispatched it is the only thing that could release one, and it is
		// blocked here while it waits (factory reliability finding 2). Nothing
		// has started yet, so the item's step stays prepared for a later pass.
		return FactoryWorker{}, fmt.Errorf("%w: all %d are in use", ErrFactoryNoSlot, f.slots.limit)
	}
	rt, err := f.startRuntime(ctx, a)
	if err != nil {
		f.releaseAgent(a.ID, false)
		if rt == nil {
			// A refused admission published no runtime for releaseAgent to free
			// the slot through, so the slot this fresh session took is returned
			// here, exactly as fleet.go's start paths do.
			f.slots.release()
		}
		return FactoryWorker{}, err
	}
	// This path creates a new session instead of restoring the recorded one, so
	// it never reaches restoreSession: close the restore window startRuntime
	// opened for the old id rather than leave it parked (fast restart, R2
	// decision 1). The old session is gone, so an ask still parked for it is
	// denied here instead of waiting for a turn nothing will answer.
	defer rt.reg.finishRestore()
	// Past this point the concurrency slot and the runtime are the fresh
	// worker's, and every failure below has to give them back: a session the
	// agent refused, an identity it could not confirm, or an agent record that
	// could not be written would otherwise leave a slot held and a process
	// running for a worker nothing owns. The retained checkout stays the
	// item's, exactly as it does for a worker the fleet stops for a retry.
	//
	// The compute goes back too, not only the bookkeeping. releaseAgent detaches
	// a child rather than ending it, and a detached container keeps running
	// under its own name — which this method refuses to start over ("previous
	// container still running"), so one refused fresh resume would block every
	// later retry of that worker until someone removed its container by hand.
	// The stop is confirmed for the same reason a failed attested resume's is
	// (restoreSession above): the retry reads the container list as its
	// evidence that nothing survived.
	succeeded := false
	defer func() {
		if succeeded {
			return
		}
		if err := f.stopFactoryRuntimeForRetry(rt, a); err != nil {
			if rt == nil || rt.child == nil {
				// Nothing was started, so there is no process to stop: only the
				// slot this resume took has to go back.
				f.releaseAgent(a.ID, false)
				return
			}
			// The stop could not be confirmed. The runtime stays tracked and its
			// slot stays held, because a process that may still be alive is not
			// a slot the factory may hand to anything else; a later stop reaches
			// the runtime through the bookkeeping this leaves in place.
			slog.Default().Warn("webbridge: a refused fresh resume could not stop its runtime",
				"agent", a.ID, "err", err)
		}
	}()
	cwd, err := rt.agentPath(a.Project)
	if err != nil {
		return FactoryWorker{}, err
	}
	// A recovered reviewer is started exactly as a spawned one is: Ask with the
	// build-and-test grant, so a recovered reviewer does not lose verify and
	// start asking the person for Act (design D3). An implementer sends no
	// verify key, as its spawn sends none.
	policy := factoryOnSeatPolicy(factorySessionPolicy(conf, previous.Role), previous.Role, onSeat)
	params := map[string]any{"cwd": cwd, "mcpServers": []any{}, "name": "Factory recovery " + item.ID, "policy": policy}
	agentLabel := factoryRouteAgentLabel(route)
	if route = factoryWorkerRoute(route, previous.Role); len(route) > 0 {
		params["routing"] = route
	}
	if snapshot != nil {
		// A recovered worker runs under exactly what a spawned one does,
		// including the pin: its children may run on the model its approval
		// allows and no other (design D7).
		params["subagentSettings"] = pinFactorySessionSubagents(*snapshot)
	}
	if ocrWorker != nil {
		params["ocrWorker"] = map[string]any{
			"project": ocrWorker.Project,
			"worker":  ocrWorker.Worker,
		}
	}
	if workerAgent != nil {
		// A runtime that does not advertise the capability would silently run
		// Marshal's own agent instead of the one the approval names, as spawn
		// refuses it.
		if !rt.caps["externalAgents"] {
			return FactoryWorker{}, fmt.Errorf("%w: This daemon's marshal cannot run external agents yet.", ErrFactoryUnsupported)
		}
		params["externalAgent"] = workerAgent.Agent
		if len(workerAgent.Options) > 0 {
			params["externalAgentOptions"] = workerAgent.Options
		}
		// The record was written at spawn; rewriting it here keeps a retained
		// checkout paired with its project after a state directory was swept
		// or the worker was recovered on a fresh one.
		if err := recordAgentProject(f.stateDir, a.ID, a.Project, workerAgent.Project); err != nil {
			return FactoryWorker{}, err
		}
		params["externalAgentProject"] = workerAgent.Project
	}
	// The record names the agent the fresh session runs on: the agent's name
	// and title, or both "" for a model route.
	if workerAgent != nil {
		a.ExternalAgent = workerAgent.Agent
		a.ExternalAgentTitle = workerAgent.Title
	} else {
		a.ExternalAgent = ""
		a.ExternalAgentTitle = ""
	}
	raw, err := rt.child.Request(ctx, "session/new", params)
	if err != nil {
		return FactoryWorker{}, err
	}
	var result struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(raw, &result); err != nil || strings.TrimSpace(result.SessionID) == "" || result.SessionID == previous.SessionID {
		return FactoryWorker{}, fmt.Errorf("%w: fresh session identity unconfirmed", ErrFactoryUncertain)
	}
	rt.reg.track(result.SessionID, cwd)
	rt.reg.setOCRWorker(result.SessionID, ocrWorker)
	rt.reg.setPolicy(result.SessionID, policy)
	if previous.Role == "reviewer" {
		a.OCRWorker = cloneOCRWorker(ocrWorker)
	}
	a.SessionID = result.SessionID
	// The worker is running again, as Fleet.Resume records on success: a
	// worker left marked parked here would be skipped by Observe and refused
	// by the next implement prompt's ownership check.
	a.FactoryParked = false
	if err := f.ws.PutAgent(a); err != nil {
		return FactoryWorker{}, fmt.Errorf("%w: persist fresh worker session: %v", ErrFactoryUncertain, err)
	}
	f.mu.Lock()
	rt.sessionID = result.SessionID
	f.sessionAgent[result.SessionID] = a.ID
	delete(f.sessionAgent, previous.SessionID)
	f.mu.Unlock()
	previous.SessionID = result.SessionID
	previous.ApprovalRevision = approval.Revision
	previous.Subagents = subagents
	previous.Host = factoryWorkerHost(previous)
	previous.Agent = agentLabel
	succeeded = true
	return previous, nil
}

// confirmRetainedFactoryCheckout confirms the checkout a fresh resume retains
// is still the one the factory owns for this role. It reads the checkout and
// changes nothing.
//
// The branch is the implementer's ownership evidence: its checkout must be on
// the item's branch, and one on another branch, detached or unreadable is not
// the factory's to resume. A reviewer owns no branch. SpawnFactoryWorker cuts
// its checkout at the round's head, a commit, which leaves HEAD detached, and
// nothing moves it afterwards: the review effect refuses a checkout whose head
// moved rather than moving it (factoryWorkers.Execute), and Seed, Publish,
// Restack and MergeTarget are the implementer's alone. A reviewer's checkout is
// therefore confirmed as a readable checkout with a detached HEAD. One put on
// a branch by hand was moved outside factory ownership, and is refused exactly
// as an implementer's off-branch checkout is.
func (f *Fleet) confirmRetainedFactoryCheckout(ctx context.Context, dir, role, branch string) error {
	g := newFactoryGit(f)
	head, err := g.git(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return fmt.Errorf("%w: retained checkout HEAD unreadable: %v", ErrFactoryConflict, err)
	}
	if _, err := g.git(ctx, dir, "rev-parse", "HEAD^{tree}"); err != nil {
		return fmt.Errorf("%w: retained checkout tree unreadable: %v", ErrFactoryConflict, err)
	}
	// A checkout is a working tree as well: the status read fails in a bare
	// repository, which resolves HEAD and its tree but has nothing to resume a
	// worker into. What the tree holds is not judged here; a fresh resume
	// continues the work the retained checkout already carries.
	if _, err := g.git(ctx, dir, "status", "--porcelain", "--untracked-files=all"); err != nil {
		return fmt.Errorf("%w: retained checkout working tree unreadable: %v", ErrFactoryConflict, err)
	}
	// symbolic-ref exits non-zero when HEAD is not a symbolic ref, which a
	// detached HEAD is not; a checkout the three reads above resolved leaves no
	// other reason for it to fail.
	current, branchErr := g.git(ctx, dir, "symbolic-ref", "--quiet", "--short", "HEAD")
	if role == "reviewer" {
		if branchErr == nil {
			return fmt.Errorf("%w: retained reviewer checkout is on branch %s, not detached", ErrFactoryConflict, current)
		}
		return nil
	}
	if branchErr != nil {
		return fmt.Errorf("%w: retained checkout branch unconfirmed: detached at %s, not on %s", ErrFactoryConflict, factorySeedShortSHA(head), branch)
	}
	if current != branch {
		return fmt.Errorf("%w: retained checkout branch unconfirmed: on %s, not %s", ErrFactoryConflict, current, branch)
	}
	return nil
}
