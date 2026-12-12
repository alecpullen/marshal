package bridge

// These tests are the bridge half of task 4: coordination, reconciliation and
// stopping with every browser closed.
//
// They are written against the cases the plan names, each as a real daemon pair
// rather than a mock: a reply cut after a remote accepted the work, a home that
// restarts while an assignment is still dispatching, a destination that is
// disconnected when a person stops the task, and a destination that predates the
// assignment interface. What is asserted every time is the same claim: one
// worker and one result, however the answer was lost.
//
// Nothing here reaches a model provider, a container runtime or a real
// keychain: each fixture is a whole bridge with fake ACP children, and the
// tunnel is one unix socket.

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// proxyAction is what an intercepting socket does with one request.
type proxyAction int

const (
	// proxyPass hands the destination's answer back unchanged.
	proxyPass proxyAction = iota
	// proxyDrop lets the destination act and then loses the answer, which is
	// what a dropped HTTP response is: the work happened and the caller never
	// heard so.
	proxyDrop
	// proxyOlderDaemon answers the coordinator peer family as a daemon that
	// predates it would — 404 — and forwards everything else, including the
	// daemon info and work references an origin needs to resolve a host.
	proxyOlderDaemon
)

// proxySocket serves one destination's socket handler through a listener a test
// can interfere with, which is how a tunnel behaves when it is live, when it
// answers and then loses the reply, and when it reaches something older.
func proxySocket(t *testing.T, dest *Server, intercept func(r *http.Request) proxyAction) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "peer-proxy")
	if err != nil {
		t.Fatalf("make socket dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "daemon.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("listen on %s: %v", socket, err)
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		action := proxyPass
		if intercept != nil {
			action = intercept(r)
		}
		if action == proxyOlderDaemon && coordinatorPeerPath(r.URL.Path) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
			return
		}
		// The request reaches the destination first, so an intercepted call has
		// had its effect before the answer is lost.
		rec := httptest.NewRecorder()
		dest.SocketHandler().ServeHTTP(rec, r)
		if action == proxyDrop {
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, herr := hj.Hijack(); herr == nil {
					_ = conn.Close()
					return
				}
			}
			return
		}
		for name, values := range rec.Header() {
			for _, value := range values {
				w.Header().Add(name, value)
			}
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())
	})
	served := &http.Server{Handler: handler}
	go func() { _ = served.Serve(ln) }()
	t.Cleanup(func() { _ = served.Close() })
	return socket
}

// reachSocket enrolls one host alias pointed at an arbitrary socket, and checks
// the instance the destination answered was pinned.
func (fx *coordinatorPeerFixture) reachSocket(t *testing.T, alias, socket string) {
	t.Helper()
	rec := doSocketReq(t, fx.srv, http.MethodPut, daemonHostsPath, contract.DaemonHostsReport{
		Hosts: []contract.DaemonHost{{Name: alias, SSH: alias, State: contract.HostLive, Socket: socket}},
	}, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("report host %s: %d %s", alias, rec.Code, rec.Body)
	}
}

// reportHostState re-reports one alias in another state: a tunnel that goes away
// and comes back is what the tunnel helper reports.
func (fx *coordinatorPeerFixture) reportHostState(t *testing.T, alias, socket string, state contract.HostState) {
	t.Helper()
	rec := doSocketReq(t, fx.srv, http.MethodPut, daemonHostsPath, contract.DaemonHostsReport{
		Hosts: []contract.DaemonHost{{Name: alias, SSH: alias, State: state, Socket: socket}},
	}, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("report host %s as %s: %d %s", alias, state, rec.Code, rec.Body)
	}
}

// peerArrangement sets up the ordinary two-daemon arrangement: a grant, a
// credential and a task scoped to one project on the destination.
func peerArrangement(t *testing.T) (origin, dest *coordinatorPeerFixture, task contract.CoordinatorTask, target contract.CoordinatorAssignTarget) {
	t.Helper()
	origin = newCoordinatorPeerFixture(t)
	dest = newCoordinatorPeerFixture(t)
	origin.reach(t, "box", dest)
	_, token := dest.issueGrant(t, origin.instanceID(), dest.projectA, contract.CoordinatorPeerGrantRequest{CreateWorker: true})
	origin.recordCredential(t, dest.instanceID(), dest.projectA, token)
	task = origin.createScopedTask("req-peer", contract.CoordinatorScopeEntry{Host: dest.instanceID(), ProjectID: dest.projectA})
	target = contract.CoordinatorAssignTarget{Host: dest.instanceID(), ProjectID: dest.projectA, Instruction: "Fix the parser"}
	return origin, dest, task, target
}

// sourcedScopedTask opens one task whose source is a live thread in the origin's
// project A and whose scope names the given destinations: the arrangement a stop
// reports back into a thread from.
func (fx *assignmentFixture) sourcedScopedTask(requestID, sourceThread string, scope ...contract.CoordinatorScopeEntry) contract.CoordinatorTask {
	fx.t.Helper()
	svc, err := fx.srv.coordinatorAvailable()
	if err != nil {
		fx.t.Fatal(err)
	}
	task, _, err := svc.store.Create(contract.CoordinatorCreateRequest{
		RequestID: requestID,
		Title:     "Coordinate " + requestID,
		Source:    &contract.CoordinatorThreadRef{ProjectID: fx.projectA, Kind: "agent", ID: sourceThread},
		Scope:     scope,
	})
	if err != nil {
		fx.t.Fatalf("create sourced scoped task: %v", err)
	}
	return task
}

// TestCoordinatorLostReplyAfterRemoteAcceptReconcilesToOneWorker is the plan's
// first integration case: the destination accepts the assignment and the answer
// is cut, the home restarts, and reconciling by the existing key finds the work
// that was already there instead of starting a second worker.
func TestCoordinatorLostReplyAfterRemoteAcceptReconcilesToOneWorker(t *testing.T) {
	origin := newCoordinatorPeerFixture(t)
	dest := newCoordinatorPeerFixture(t)
	// The tunnel carries the request to the destination and then loses the
	// answer to the submission, which is what a dropped HTTP response is.
	socket := proxySocket(t, dest.srv, func(r *http.Request) proxyAction {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/assignments") {
			return proxyDrop
		}
		return proxyPass
	})
	origin.reachSocket(t, "box", socket)
	_, token := dest.issueGrant(t, origin.instanceID(), dest.projectA, contract.CoordinatorPeerGrantRequest{CreateWorker: true})
	origin.recordCredential(t, dest.instanceID(), dest.projectA, token)
	task := origin.createScopedTask("req-cut", contract.CoordinatorScopeEntry{Host: dest.instanceID(), ProjectID: dest.projectA})
	target := contract.CoordinatorAssignTarget{Host: dest.instanceID(), ProjectID: dest.projectA, Instruction: "Fix the parser"}

	out := origin.dispatch(task, contract.CoordinatorAssignRequest{
		RequestID: "dispatch-cut", Targets: []contract.CoordinatorAssignTarget{target},
	})
	got := out.Assignments[0]
	// The submit's answer was cut, so this home holds no confirmation of its own.
	// The observation that follows the attempt can still have seen the
	// destination's worker: the destination starts it as soon as it accepts, and
	// whether that has happened by the time this home looks is the destination's
	// scheduling, not this assignment's outcome. So the state is dispatching
	// (unconfirmed) or running (seen) — never failed, which is what a lost answer
	// must not become.
	if got.Failure != "" || (got.State != contract.CoordinatorAssignmentDispatching && got.State != contract.CoordinatorAssignmentRunning) {
		t.Fatalf("an assignment whose answer was cut = %s (%s/%s), want dispatching or running without a failure", got.State, got.Failure, got.Reason)
	}
	// The work exists at the destination even though this home never heard so.
	if workers := dest.agentsIn(dest.rootA); len(workers) != 1 {
		t.Fatalf("the destination holds %d workers after the cut reply, want 1", len(workers))
	}

	// The home restarts, and the tunnel comes back: the daemon resumes from the
	// durable intent, not from a request a browser made.
	restarted := origin.restart()
	origin.srv = restarted
	origin.reach(t, "box", dest)
	restarted.coordinatorSuperviseOnce(context.Background())

	list := origin.assignments(task)
	if len(list) != 1 {
		t.Fatalf("the restarted home holds %d assignments, want 1: %+v", len(list), list)
	}
	if list[0].State != contract.CoordinatorAssignmentRunning {
		t.Fatalf("after reconciling the assignment reads %s (%s/%s), want running", list[0].State, list[0].Failure, list[0].Reason)
	}
	// One worker, not two: reconciliation by the existing key found the work the
	// destination already had.
	workers := dest.agentsIn(dest.rootA)
	if len(workers) != 1 {
		t.Fatalf("reconciling a cut reply left %d workers at the destination, want 1", len(workers))
	}
	if list[0].Worker == nil || list[0].Worker.AgentID != workers[0].ID {
		t.Fatalf("the reconciled assignment names %+v, want the destination's worker %s", list[0].Worker, workers[0].ID)
	}
	// And one result: the task's delivery is one record under its stable event id.
	svc, err := restarted.coordinatorAvailable()
	if err != nil {
		t.Fatal(err)
	}
	delivery, held, err := svc.store.Delivery(task.ID)
	if err != nil {
		t.Fatalf("read the delivered result: %v", err)
	}
	if held && delivery.EventID != coordinatorDeliveryID(task.ID) {
		t.Fatalf("the delivered result carries event %q, want the task's stable one", delivery.EventID)
	}
}

// TestCoordinatorRestartResumesObservationFromDurableState pins the recovery
// cursor: a restarted home reads where its last pass got to, and a destination
// record written before the restart is still there.
func TestCoordinatorRestartResumesObservationFromDurableState(t *testing.T) {
	origin, dest, task, target := peerArrangement(t)
	out := origin.dispatch(task, contract.CoordinatorAssignRequest{
		RequestID: "dispatch-observed", Targets: []contract.CoordinatorAssignTarget{target},
	})
	if out.Assignments[0].State != contract.CoordinatorAssignmentRunning {
		t.Fatalf("the dispatch = %s (%s/%s), want running", out.Assignments[0].State, out.Assignments[0].Failure, out.Assignments[0].Reason)
	}

	svc, err := origin.srv.coordinatorAvailable()
	if err != nil {
		t.Fatal(err)
	}
	before, held, err := svc.store.Destination(dest.instanceID())
	if err != nil || !held {
		t.Fatalf("the destination state was not recorded: held=%v err=%v", held, err)
	}
	if before.Cursor == "" {
		t.Fatal("the destination record names no recovery cursor")
	}
	if before.LastObservedRevision == 0 {
		t.Fatal("the destination record observed no result revision")
	}

	restarted := origin.restart()
	origin.srv = restarted
	after, held, err := restarted.coordinator.store.Destination(dest.instanceID())
	if err != nil || !held {
		t.Fatalf("the restarted home lost the destination record: held=%v err=%v", held, err)
	}
	if after.Cursor != before.Cursor || after.LastObservedRevision != before.LastObservedRevision {
		t.Fatalf("the restarted home resumed from %+v, want %+v", after, before)
	}

	// A pass over the restarted home learns nothing new and starts nothing.
	restarted.coordinatorSuperviseOnce(context.Background())
	if workers := dest.agentsIn(dest.rootA); len(workers) != 1 {
		t.Fatalf("a pass after the restart left %d workers, want the one it had", len(workers))
	}
	if list := origin.assignments(task); len(list) != 1 || list[0].State != contract.CoordinatorAssignmentRunning {
		t.Fatalf("the restarted home reads %+v, want the one running assignment", list)
	}
}

// TestCoordinatorStopWhileDestinationDisconnectedSettlesOnReconnect is the
// plan's second integration case: a stop that lands while the owning host is
// unreachable leaves the task stopping — pending, never stopped — and the pass
// after the tunnel returns settles it with exactly one result.
func TestCoordinatorStopWhileDestinationDisconnectedSettlesOnReconnect(t *testing.T) {
	origin, dest, _, target := peerArrangement(t)
	// The task reports back into a thread on the origin, so its stop leaves a
	// result a person can read after the reconnect.
	sourceID, err := origin.f.Spawn(context.Background(), origin.rootA, SpawnOptions{Prompt: "the thread that hands work off"})
	if err != nil {
		t.Fatalf("spawn the source thread: %v", err)
	}
	task := origin.sourcedScopedTask("req-stop",
		sourceID, contract.CoordinatorScopeEntry{Host: dest.instanceID(), ProjectID: dest.projectA})
	out := origin.dispatch(task, contract.CoordinatorAssignRequest{
		RequestID: "dispatch-stop", Targets: []contract.CoordinatorAssignTarget{target},
	})
	if out.Assignments[0].State != contract.CoordinatorAssignmentRunning {
		t.Fatalf("the dispatch = %s (%s/%s), want running", out.Assignments[0].State, out.Assignments[0].Failure, out.Assignments[0].Reason)
	}
	workerID := out.Assignments[0].Worker.AgentID
	worker := dest.agentFor(workerID)

	// The destination's tunnel goes away, and the person stops the task.
	origin.reportHostState(t, "box", dest.socket, contract.HostDown)
	stopping := origin.stop(task)
	if stopping.Task.Status != contract.CoordinatorTaskStopping {
		t.Fatalf("a stop while the destination is disconnected left the task %s, want stopping", stopping.Task.Status)
	}
	if len(stopping.Assignments) != 1 || stopping.Assignments[0].State != contract.CoordinatorAssignmentRunning {
		t.Fatalf("the unconfirmed stop answered %+v, want the assignment still standing", stopping.Assignments)
	}
	if cancels := len(worker.calls("session/cancel")); cancels != 0 {
		t.Fatalf("an unconfirmed stop cancelled the remote worker %d times", cancels)
	}
	// The summary says stopping, not stopped, so a screen cannot claim an
	// outcome the owning host never confirmed.
	svc, err := origin.srv.coordinatorAvailable()
	if err != nil {
		t.Fatal(err)
	}
	delivered, held, derr := svc.store.Delivery(task.ID)
	if derr != nil {
		t.Fatal(derr)
	}
	if !held || !strings.Contains(delivered.Text, "stopping this task") {
		t.Fatalf("the unconfirmed stop delivered %q, want it to say stopping", delivered.Text)
	}

	// The tunnel returns; the home's pass retries the stop, the destination
	// settles its own worker, and the task stops.
	origin.reach(t, "box", dest)
	origin.srv.coordinatorSuperviseOnce(context.Background())
	settled, err := origin.srv.coordinator.store.Get(task.ID)
	if err != nil {
		t.Fatalf("read the task after the reconnect: %v", err)
	}
	if settled.Status != contract.CoordinatorTaskStopped {
		t.Fatalf("the task reads %s after the reconnect, want stopped", settled.Status)
	}
	waitForCancel(t, worker)
	if workers := dest.agentsIn(dest.rootA); len(workers) != 1 {
		t.Fatalf("settling the stop left %d workers, want the one it cancelled", len(workers))
	}
	list := origin.assignments(task)
	if len(list) != 1 || list[0].State != contract.CoordinatorAssignmentStopped {
		t.Fatalf("after the reconnect the assignment reads %+v, want stopped", list)
	}
	// One result, and it says the task stopped now.
	final, held, err := origin.srv.coordinator.store.Delivery(task.ID)
	if err != nil || !held {
		t.Fatalf("the settled stop delivered nothing: held=%v err=%v", held, err)
	}
	if final.EventID != coordinatorDeliveryID(task.ID) {
		t.Fatalf("the settled stop posted event %q, want the task's stable one", final.EventID)
	}
	if !strings.Contains(final.Text, "this task stopped") {
		t.Fatalf("the settled stop delivered %q, want it to say stopped", final.Text)
	}
	// A second pass changes nothing: the stop has one outcome.
	origin.srv.coordinatorSuperviseOnce(context.Background())
	if cancels := len(worker.calls("session/cancel")); cancels != 1 {
		t.Fatalf("the worker was cancelled %d times across the stop and the passes, want 1", cancels)
	}
}

// TestCoordinatorRemoteWithoutTheInterfaceIsUnavailableWhileSiblingsProceed
// pins the capability rule: a destination that does not serve the assignment
// interface is one unavailable target, its eligible sibling still dispatches,
// and the task's own record says which is which.
func TestCoordinatorRemoteWithoutTheInterfaceIsUnavailableWhileSiblingsProceed(t *testing.T) {
	origin := newCoordinatorPeerFixture(t)
	dest := newCoordinatorPeerFixture(t)
	// A daemon that predates the interface answers its own daemon info and the
	// work references, and nothing under the peer family.
	socket := proxySocket(t, dest.srv, func(r *http.Request) proxyAction {
		return proxyOlderDaemon
	})
	origin.reachSocket(t, "box", socket)
	_, token := dest.issueGrant(t, origin.instanceID(), dest.projectA, contract.CoordinatorPeerGrantRequest{CreateWorker: true})
	origin.recordCredential(t, dest.instanceID(), dest.projectA, token)
	fx := origin.assignmentFixture
	fx.grant(fx.projectA, standing())

	task := origin.createScopedTask("req-old",
		contract.CoordinatorScopeEntry{Host: dest.instanceID(), ProjectID: dest.projectA},
		contract.CoordinatorScopeEntry{ProjectID: fx.projectA},
	)
	out := origin.dispatch(task, contract.CoordinatorAssignRequest{
		RequestID: "dispatch-old",
		Targets: []contract.CoordinatorAssignTarget{
			{Host: dest.instanceID(), ProjectID: dest.projectA, Instruction: "Fix the remote parser"},
			{ProjectID: fx.projectA, Instruction: "Fix the local parser"},
		},
	})
	if len(out.Assignments) != 2 {
		t.Fatalf("the dispatch answered %d assignments, want one per target", len(out.Assignments))
	}
	byProject := map[string]contract.CoordinatorAssignment{}
	for _, a := range out.Assignments {
		byProject[a.ProjectID] = a
	}
	remote := byProject[dest.projectA]
	if remote.State != contract.CoordinatorAssignmentFailed || remote.Failure != contract.CoordinatorFailureUnavailable {
		t.Fatalf("a destination that does not serve the interface = %s (%s/%s), want failed unavailable",
			remote.State, remote.Failure, remote.Reason)
	}
	if !strings.Contains(remote.Reason, "does not serve coordinated assignments") {
		t.Fatalf("the unavailable target says %q, want it to name the missing interface", remote.Reason)
	}
	if workers := dest.agentsIn(dest.rootA); len(workers) != 0 {
		t.Fatalf("an unavailable destination started %d workers", len(workers))
	}
	local := byProject[fx.projectA]
	if local.State != contract.CoordinatorAssignmentRunning {
		t.Fatalf("the eligible sibling = %s (%s/%s), want running", local.State, local.Failure, local.Reason)
	}
	if workers := origin.agentsIn(origin.rootA); len(workers) != 1 {
		t.Fatalf("the eligible sibling started %d workers, want 1", len(workers))
	}

	// The destination record says why it could not be used, so a screen shows
	// an unavailable host rather than a quiet one. Two probes write it — the
	// submit that found no interface, and the receipt read that follows — and
	// which one lands last is their scheduling, so either message is evidence of
	// the same unusable destination. What must not happen is a quiet record.
	rec, held, err := origin.srv.coordinator.store.Destination(dest.instanceID())
	if err != nil || !held {
		t.Fatalf("the unavailable destination left no record: held=%v err=%v", held, err)
	}
	if rec.LastError == "" {
		t.Fatal("the destination record says nothing, want why the host is unusable")
	}
	if !strings.Contains(rec.LastError, "does not serve coordinated assignments") &&
		!strings.Contains(rec.LastError, "refused the receipt read") {
		t.Fatalf("the destination record says %q, want the missing interface or the refused receipt read", rec.LastError)
	}
}

// TestCoordinatorAttentionLabelsAnUnreachableHostAndNeverClears pins the read's
// honesty: a remote target contributes its owning host and the last evidence
// this home holds for it, and a disconnected host can never be part of an
// all-clear.
func TestCoordinatorAttentionLabelsAnUnreachableHostAndNeverClears(t *testing.T) {
	origin, dest, task, target := peerArrangement(t)
	origin.dispatch(task, contract.CoordinatorAssignRequest{
		RequestID: "dispatch-attention", Targets: []contract.CoordinatorAssignTarget{target},
	})

	// The destination's tunnel goes away, and time passes.
	origin.reportHostState(t, "box", dest.socket, contract.HostDown)
	fx := origin.assignmentFixture
	fx.now = fx.now.Add(2 * time.Hour)
	origin.srv.fleet.clock = func() time.Time { return fx.now }

	attention := origin.srv.coordinatorAttention(task)
	var remote *contract.CoordinatorSource
	for i := range attention.Sources {
		if attention.Sources[i].ProjectID == dest.projectA {
			remote = &attention.Sources[i]
		}
	}
	if remote == nil {
		t.Fatalf("the remote target contributed no source: %+v", attention.Sources)
	}
	if remote.State != contract.CoordinatorSourceRemote {
		t.Fatalf("the remote source reads %s, want remote", remote.State)
	}
	if remote.Host != dest.instanceID() {
		t.Fatalf("the remote source names host %q, want the destination %s", remote.Host, dest.instanceID())
	}
	if remote.ObservedAt == 0 {
		t.Fatal("the remote source carries no last evidence")
	}
	if !strings.Contains(remote.Reason, "decisions for this project stay on that host") {
		t.Fatalf("the remote source says %q, want it to keep the decision with its owner", remote.Reason)
	}
	if attention.AllClear {
		t.Fatal("a disconnected destination produced an all-clear")
	}
	if !attention.Partial {
		t.Fatal("a read with a remote target was not reported as partial")
	}
	// Nothing from a remote project is presented as this host's decision.
	for _, entry := range attention.Entries {
		if entry.Source.ProjectID == dest.projectA {
			t.Fatalf("a remote project contributed the decision %+v", entry)
		}
	}
}

// TestCoordinatorSuperviseStoppingTaskResumesUnsettledLocalAssignment covers a
// task left stopping because an assignment on this daemon never confirmed it.
//
// The supervisor used to resume only remote destinations, so a task whose own
// host worker never answered stayed stopping for good: nothing retried the
// cancellation and no surface could move the task on.
func TestCoordinatorSuperviseStoppingTaskResumesUnsettledLocalAssignment(t *testing.T) {
	fx := newAssignmentFixture(t)
	fx.grant(fx.projectA, standing())
	task := fx.createTask("supervise-stop", fx.projectA)
	dispatched := fx.dispatch(task, contract.CoordinatorAssignRequest{
		RequestID: "supervise-stop-a",
		Targets:   []contract.CoordinatorAssignTarget{{ProjectID: fx.projectA, Instruction: "Fix the redirect bug"}},
	})
	if len(dispatched.Assignments) != 1 {
		t.Fatalf("dispatch answered %d assignments, want 1", len(dispatched.Assignments))
	}
	assignment := dispatched.Assignments[0]
	svc, err := fx.srv.coordinatorAvailable()
	if err != nil {
		t.Fatal(err)
	}
	// The stop was written down and its cancellation never confirmed, which is
	// the state a host worker that did not answer leaves behind.
	if _, _, err := svc.store.SetTaskStatus(task.ID, contract.CoordinatorTaskStopping); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.store.UpdateAssignment(task.ID, assignment.ID, func(r *coordinatorAssignmentRecord) bool {
		r.Assignment.State = contract.CoordinatorAssignmentDispatching
		r.Assignment.Failure, r.Assignment.Reason = "", ""
		return true
	}); err != nil {
		t.Fatal(err)
	}

	fx.srv.coordinatorSuperviseStoppingTask(context.Background(), task)

	current, err := svc.store.Get(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Status != contract.CoordinatorTaskStopped {
		t.Fatalf("the local stop was never resumed: the task is %s", current.Status)
	}
	if settled := fx.only(task); !coordinatorAssignmentSettled(settled) {
		t.Fatalf("the assignment was left %s after the resumed stop", settled.State)
	}
}
