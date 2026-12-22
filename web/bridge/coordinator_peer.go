package bridge

// coordinator_peer.go is the transport of the daemon-to-daemon assignment
// interface: the narrow set of routes one daemon calls on another, and the
// client that calls them.
//
// The routes are served on the daemon's own socket handler and nowhere else.
// That is deliberate, and it is the whole of the boundary:
//
//   - the network listener — the browser's surface behind the operator's proxy —
//     does not register them, so it answers 404;
//   - the browser forwarding surface (/api/hosts/<name>/…) refuses them, because
//     socketOnly names the prefix, so a forwarded request can never reach a
//     host's peer interface;
//   - a containerized agent's viewer is an ACP relay whose method list is
//     contract.ContainerViewerMethods, which names no such operation, so no
//     container reaches them either.
//
// A tunnel terminates at the daemon's socket, so the socket is exactly where an
// origin's request arrives — and where the destination's owner is the caller.
//
// The credential travels in contract.CoordinatorPeerTokenHeader, never in a URL:
// a link carries addresses, and an address that carries a credential ends up in
// a log, a history and a screenshot.
//
// The factory family sits beside the assignment family under the same prefix
// (coordinator_peer_factory.go, coordinator_peer_factory_bundle.go):
//
//   - one route per factoryHost operation, under
//     contract.CoordinatorPeerFactoryPrefix, so the same boundary holds: the
//     network listener answers 404, the browser forwarding surface refuses
//     the prefix and no container viewer may call it;
//   - the authority is the grant's FactoryWorker, independent of the three
//     assignment authorities (Web bridge's coordinator_grants.go);
//   - each request is keyed by (origin, item, effect) and fingerprinted, and
//     its receipt is written before the operation has any side effect, in a
//     store beside the peer store (coordinator_peer_factory_store.go);
//     "observe" is read-only and keyless, and so are the other reads and the
//     controls idempotent under their own identity; "reattach" and
//     "settle-lost" are serialized by their item and ignore a state that
//     already satisfies them;
//   - a bundle uploaded to the host's mirror and a worker's result
//     downloaded from it are two streamed routes with the host's bundleLimit
//     and a time bound scaled to it, rather than the ten-second call bound;
//     both bound the header line while it is read and close the bundle on
//     every exit;
//   - a revocation sweep is scoped by the grant's project, and a host's
//     refusal keeps its classification so a full host's receipt says
//     no_slot.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"marshal/web/bridge/contract"
)

const (
	// coordinatorPeerPrefix is the family's path prefix on the daemon's socket.
	// It is also what socketOnly refuses on the forwarding surface.
	coordinatorPeerPrefix = "/api/coordinator/peers/"
	// coordinatorPeerHelloPath is the family's own advertisement: the instance
	// that serves it and what it can be asked for. An origin reads it before it
	// submits, so a destination that predates the interface is an unavailable
	// target rather than a refusal to interpret (federation plan 4, task 4).
	coordinatorPeerHelloPath = coordinatorPeerPrefix + "hello"
	// The peer operations. One assignment at a time, keyed by the origin, the
	// origin's task and the origin's assignment.
	coordinatorPeerAssignmentsPath = coordinatorPeerPrefix + "assignments"
	coordinatorPeerGrantsPath      = coordinatorPeerPrefix + "grants"
	coordinatorPeerCredentialsPath = coordinatorPeerPrefix + "credentials"
	// coordinatorPeerTimeout bounds one peer call. A destination that does not
	// answer is reported as unreachable; task 4's reconciliation is what resumes
	// the dispatch, so this call never waits for a tunnel to heal.
	coordinatorPeerTimeout = 10 * time.Second
	// coordinatorPeerBodyLimit bounds a peer answer this build will read.
	coordinatorPeerBodyLimit = 1 << 20
	// coordinatorPeerFactoryRoutePrefix is the factory family's prefix on the
	// daemon's socket, under the assignment interface's own: the two together
	// are what socketOnly refuses on the browser's forwarding surface.
	coordinatorPeerFactoryRoutePrefix = coordinatorPeerPrefix + "factory/"
)

// coordinatorPeerService is the bridge's peer half: the durable store and the
// routes over it. A service whose store could not be opened keeps its routes and
// answers unavailable, so a caller sees an unavailable peer rather than a peer
// that quietly holds nothing.
type coordinatorPeerService struct {
	store   *coordinatorPeerStore
	openErr error
	now     func() time.Time
	mux     *http.ServeMux
	// dispatchMu guards dispatchLocks. One lock per owned assignment serializes
	// the attempts to resolve it, so a repeated request racing its original
	// resolves once and the second reads the receipt the first wrote.
	dispatchMu    sync.Mutex
	dispatchLocks map[string]*sync.Mutex
	// factory is the factory family's half: the durable receipts for the
	// host operations a home runs here (coordinator_peer_factory.go).
	factory *coordinatorPeerFactoryService
	// fleet is the daemon's own, which the factory family's operations run
	// on, under its trust, sandbox, workspaces and slot limit.
	fleet *Fleet
}

// lock serializes one owned assignment's resolution and returns the release.
//
// The key is the assignment's key, so two requests for one assignment queue
// behind each other, and two origins that reuse a task and assignment id do not:
// their keys differ, and their work is theirs.
func (svc *coordinatorPeerService) lock(key string) func() {
	svc.dispatchMu.Lock()
	lock, ok := svc.dispatchLocks[key]
	if !ok {
		lock = &sync.Mutex{}
		svc.dispatchLocks[key] = lock
	}
	svc.dispatchMu.Unlock()
	lock.Lock()
	return lock.Unlock
}

// coordinatorPeerSetup opens the peer store beside the daemon's other private
// state and registers the peer routes on it.
//
// It is called from coordinatorSetup, so it exists exactly where the coordinator
// does: a daemon that holds a fleet and a state directory.
func (s *Server) coordinatorPeerSetup(fleet *Fleet) {
	if fleet == nil || fleet.stateDir == "" {
		return
	}
	svc := &coordinatorPeerService{mux: http.NewServeMux(), dispatchLocks: map[string]*sync.Mutex{}, fleet: fleet}
	svc.now = fleet.now
	if svc.now == nil {
		svc.now = time.Now
	}
	store, err := openCoordinatorPeerStore(filepath.Join(fleet.stateDir, coordinatorPeerStateSubpath), svc.now)
	if err != nil {
		// The routes stay: "unavailable" is an answer a caller can act on, and a
		// missing family of routes would look like a daemon that predates them.
		svc.openErr = err
	} else {
		svc.store = store
	}
	// The factory family's receipts are a store beside the peer store: one
	// location per operation, written before its side effect (design H4).
	factory := &coordinatorPeerFactoryService{now: svc.now, fleet: fleet, byKey: map[string]*sync.Mutex{}}
	factoryStore, ferr := openCoordinatorPeerFactoryStore(filepath.Join(fleet.stateDir, coordinatorPeerFactoryStateSubpath), svc.now)
	if ferr != nil {
		factory.openErr = ferr
	} else {
		factory.store = factoryStore
	}
	svc.factory = factory
	s.coordinatorPeerRoutes(svc)
	s.coordinatorPeers = svc
}

// coordinatorPeerRoutes registers the peer operations on the service's own mux.
func (s *Server) coordinatorPeerRoutes(svc *coordinatorPeerService) {
	svc.mux.HandleFunc("GET "+coordinatorPeerHelloPath, s.coordinatorPeerHelloRoute)
	svc.mux.HandleFunc("POST "+coordinatorPeerAssignmentsPath, s.coordinatorPeerSubmitRoute)
	svc.mux.HandleFunc("GET "+coordinatorPeerAssignmentsPath+"/{task}/{assignment}", s.coordinatorPeerObserveRoute)
	svc.mux.HandleFunc("POST "+coordinatorPeerAssignmentsPath+"/{task}/{assignment}/stop", s.coordinatorPeerStopRoute)
	// The grants and the credentials are the owner-managed enrollment path: the
	// destination issues one, and the origin records what it was given. Both are
	// socket-only for the same reason enrollment is.
	svc.mux.HandleFunc("GET "+coordinatorPeerGrantsPath, s.coordinatorPeerGrantListRoute)
	svc.mux.HandleFunc("POST "+coordinatorPeerGrantsPath, s.coordinatorPeerGrantIssueRoute)
	svc.mux.HandleFunc("DELETE "+coordinatorPeerGrantsPath+"/{id}", s.coordinatorPeerGrantRevokeRoute)
	// The factory family: one route per factoryHost operation, under its own
	// prefix inside the peer interface's (coordinator_peer_factory.go). The
	// family's prefix is inside coordinatorPeerPrefix, so socketOnly refuses it
	// on the browser's forwarding surface and no container viewer names it.
	// Each is written out, as every other route here is, so the audit trail's
	// walk reads the pattern a registration names.
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"spawn", s.coordinatorPeerFactoryRoute("spawn"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"observe", s.coordinatorPeerFactoryRoute("observe"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"observe-workers", s.coordinatorPeerFactoryRoute("observe-workers"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"execute-turn", s.coordinatorPeerFactoryRoute("execute-turn"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"continue-turn", s.coordinatorPeerFactoryRoute("continue-turn"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"collect-turn", s.coordinatorPeerFactoryRoute("collect-turn"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"observe-children", s.coordinatorPeerFactoryRoute("observe-children"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"cancel-children", s.coordinatorPeerFactoryRoute("cancel-children"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"pending-question", s.coordinatorPeerFactoryRoute("pending-question"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"answer-question", s.coordinatorPeerFactoryRoute("answer-question"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"continuation-evidence", s.coordinatorPeerFactoryRoute("continuation-evidence"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"park", s.coordinatorPeerFactoryRoute("park"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"resume", s.coordinatorPeerFactoryRoute("resume"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"resume-fresh", s.coordinatorPeerFactoryRoute("resume-fresh"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"stop", s.coordinatorPeerFactoryRoute("stop"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"live-worker-runtimes", s.coordinatorPeerFactoryRoute("live-worker-runtimes"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"cancel", s.coordinatorPeerFactoryRoute("cancel"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"settle-lost", s.coordinatorPeerFactoryRoute("settle-lost"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"reattach", s.coordinatorPeerFactoryRoute("reattach"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"worker-live", s.coordinatorPeerFactoryRoute("worker-live"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"seed", s.coordinatorPeerFactoryRoute("seed"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"commit-session", s.coordinatorPeerFactoryRoute("commit-session"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"checkout-state", s.coordinatorPeerFactoryRoute("checkout-state"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"pre-push", s.coordinatorPeerFactoryRoute("pre-push"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"restack", s.coordinatorPeerFactoryRoute("restack"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"review-carried", s.coordinatorPeerFactoryRoute("review-carried"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"merge-target", s.coordinatorPeerFactoryRoute("merge-target"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"undo-target-merge", s.coordinatorPeerFactoryRoute("undo-target-merge"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"mirror-tips", s.coordinatorPeerFactoryRoute("mirror-tips"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"release", s.coordinatorPeerFactoryRoute("release"))
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"capacity", s.coordinatorPeerFactoryRoute("capacity"))
	// The two streamed bundle transfers are routes of their own, for the same
	// operations: their bodies carry a bundle rather than one JSON answer
	// (coordinator_peer_factory_bundle.go, design H4, decision 3).
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"receive-bundle", s.coordinatorPeerFactoryReceiveBundleRoute)
	svc.mux.HandleFunc("POST "+coordinatorPeerFactoryRoutePrefix+"produce-result", s.coordinatorPeerFactoryProduceResultRoute)
	svc.mux.HandleFunc("GET "+coordinatorPeerCredentialsPath, s.coordinatorPeerCredentialListRoute)
	svc.mux.HandleFunc("POST "+coordinatorPeerCredentialsPath, s.coordinatorPeerCredentialPutRoute)
	svc.mux.HandleFunc("DELETE "+coordinatorPeerCredentialsPath+"/{host}/{project}", s.coordinatorPeerCredentialDeleteRoute)
}

// coordinatorPeerPath reports whether path is one of the peer operations. It is
// what the socket handler dispatches on and what the browser forwarding surface
// refuses, so the two cannot disagree about which routes are a daemon's own.
func coordinatorPeerPath(path string) bool {
	trimmed := strings.TrimSuffix(path, "/")
	return trimmed == strings.TrimSuffix(coordinatorPeerPrefix, "/") ||
		strings.HasPrefix(trimmed, strings.TrimSuffix(coordinatorPeerPrefix, "/")+"/")
}

// serveCoordinatorPeer serves one peer request, or reports the family
// unavailable when this daemon has no state directory to keep grants and
// receipts in.
func (s *Server) serveCoordinatorPeer(w http.ResponseWriter, r *http.Request) {
	if s == nil || s.coordinatorPeers == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "coordinator peers unavailable"})
		return
	}
	s.coordinatorPeers.mux.ServeHTTP(w, r)
}

// coordinatorPeerAvailable reports the peer service and its store, or why it
// cannot answer.
func (s *Server) coordinatorPeerAvailable() (*coordinatorPeerService, error) {
	if s == nil || s.coordinatorPeers == nil || s.coordinatorPeers.openErr != nil || s.coordinatorPeers.store == nil {
		return nil, ErrCoordinatorUnavailable
	}
	return s.coordinatorPeers, nil
}

// coordinatorPeerToken is the credential one peer request presented.
func coordinatorPeerToken(r *http.Request) string {
	if r == nil {
		return ""
	}
	return strings.TrimSpace(r.Header.Get(contract.CoordinatorPeerTokenHeader))
}

// coordinatorPeerHelloRoute answers GET /api/coordinator/peers/hello: this
// daemon names itself and what it can be asked for.
//
// It is the one peer operation that needs no credential, because it grants
// nothing: it is the advertisement an origin reads before it submits, so a
// destination that does not serve the interface — an older daemon, or one
// behind a listener that is not this socket — yields an unavailable target
// rather than a submission nobody can interpret.
func (s *Server) coordinatorPeerHelloRoute(w http.ResponseWriter, r *http.Request) {
	if _, err := s.coordinatorPeerAvailable(); err != nil {
		writeCoordinatorPeerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, contract.CoordinatorPeerHello{
		Host:         s.instanceIdentity(),
		Capabilities: []string{contract.CapabilityCoordinatorPeers},
	})
}

// coordinatorPeerSubmitRoute answers POST /api/coordinator/peers/assignments:
// one origin's request that this daemon own one assignment.
func (s *Server) coordinatorPeerSubmitRoute(w http.ResponseWriter, r *http.Request) {
	if _, err := s.coordinatorPeerAvailable(); err != nil {
		writeCoordinatorPeerError(w, err)
		return
	}
	var req contract.CoordinatorPeerAssignment
	if !decodeStrictJSON(w, r, &req) {
		return
	}
	receipt, err := s.coordinatorPeerSubmit(r.Context(), req, coordinatorPeerToken(r))
	if err != nil {
		writeCoordinatorPeerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, receipt)
}

// coordinatorPeerObserveRoute answers
// GET /api/coordinator/peers/assignments/{task}/{assignment}: the receipt this
// daemon holds for one assignment the presented grant's origin owns.
//
// It is a detail read, so it needs the grant exactly as a submission does:
// revoking a project grant makes the receipts behind it unreadable to the origin
// that could read them a moment before.
func (s *Server) coordinatorPeerObserveRoute(w http.ResponseWriter, r *http.Request) {
	if _, err := s.coordinatorPeerAvailable(); err != nil {
		writeCoordinatorPeerError(w, err)
		return
	}
	receipt, err := s.coordinatorPeerReceipt(r.PathValue("task"), r.PathValue("assignment"), coordinatorPeerToken(r))
	if err != nil {
		writeCoordinatorPeerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, receipt)
}

// coordinatorPeerStopRoute answers
// POST /api/coordinator/peers/assignments/{task}/{assignment}/stop: the
// destination settles one assignment it owns, and answers with the receipt that
// settlement left.
func (s *Server) coordinatorPeerStopRoute(w http.ResponseWriter, r *http.Request) {
	if _, err := s.coordinatorPeerAvailable(); err != nil {
		writeCoordinatorPeerError(w, err)
		return
	}
	var req contract.CoordinatorPeerStop
	if r.ContentLength != 0 && !decodeStrictJSON(w, r, &req) {
		return
	}
	receipt, err := s.coordinatorPeerStop(r.Context(), r.PathValue("task"), r.PathValue("assignment"), coordinatorPeerToken(r), req.Reason)
	if err != nil {
		writeCoordinatorPeerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, receipt)
}

// coordinatorPeerGrantIssueRoute answers POST /api/coordinator/peers/grants: the
// destination's owner binds one origin instance to one project, with the
// authorities that origin may exercise there. The credential is shown once.
func (s *Server) coordinatorPeerGrantIssueRoute(w http.ResponseWriter, r *http.Request) {
	svc, err := s.coordinatorPeerAvailable()
	if err != nil {
		writeCoordinatorPeerError(w, err)
		return
	}
	var req contract.CoordinatorPeerGrantRequest
	if !decodeStrictJSON(w, r, &req) {
		return
	}
	// A grant is bound to a project this daemon minted: an ID it did not mint
	// names no project, and granting authority over nothing would be a row an
	// operator could not act on.
	if strings.TrimSpace(req.ProjectID) != "" && !s.coordinatorPeerNamesProject(req.ProjectID) {
		writeCoordinatorError(w, errCoordinatorUnknownProject)
		return
	}
	grant, token, err := svc.store.IssueGrant(s.instanceIdentity(), req)
	if err != nil {
		writeCoordinatorPeerError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, contract.CoordinatorPeerGrantIssued{Grant: grant, Token: token})
}

// coordinatorPeerGrantListRoute answers GET /api/coordinator/peers/grants: the
// grants this daemon issued, without their credentials.
func (s *Server) coordinatorPeerGrantListRoute(w http.ResponseWriter, r *http.Request) {
	svc, err := s.coordinatorPeerAvailable()
	if err != nil {
		writeCoordinatorPeerError(w, err)
		return
	}
	// A read of the grants is also when checkouts whose grant was revoked
	// and whose grace has passed are released (design H4, decision 6).
	s.coordinatorPeerFactoryReleaseRevoked(r.Context(), svc.now())
	grants, err := svc.store.Grants()
	if err != nil {
		writeCoordinatorPeerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, contract.CoordinatorPeerGrantList{
		Grants:       grants,
		Capabilities: []string{contract.CapabilityCoordinatorPeers},
	})
}

// coordinatorPeerGrantRevokeRoute answers DELETE
// /api/coordinator/peers/grants/{id}: the destination's owner takes an origin's
// authority away. New dispatch and every detail read behind it stop at once.
func (s *Server) coordinatorPeerGrantRevokeRoute(w http.ResponseWriter, r *http.Request) {
	svc, err := s.coordinatorPeerAvailable()
	if err != nil {
		writeCoordinatorPeerError(w, err)
		return
	}
	grant, held, err := svc.store.RevokeGrant(r.PathValue("id"))
	if err != nil {
		writeCoordinatorPeerError(w, err)
		return
	}
	if !held {
		writeCoordinatorPeerError(w, ErrCoordinatorNotFound)
		return
	}
	// Revoking a grant with the FactoryWorker authority stops that origin's
	// running factory workers for the project, and their receipts say revoked
	// (multi-host factory design H4, decision 5).
	if grant.FactoryWorker {
		s.coordinatorPeerFactoryRevoked(r.Context(), grant)
	}
	writeJSON(w, http.StatusOK, grant)
}

// coordinatorPeerCredentialPutRoute answers POST
// /api/coordinator/peers/credentials: this daemon records, privately, the
// credential a destination issued to it for one project.
func (s *Server) coordinatorPeerCredentialPutRoute(w http.ResponseWriter, r *http.Request) {
	svc, err := s.coordinatorPeerAvailable()
	if err != nil {
		writeCoordinatorPeerError(w, err)
		return
	}
	var req contract.CoordinatorPeerCredentialRequest
	if !decodeStrictJSON(w, r, &req) {
		return
	}
	credential, err := svc.store.PutCredential(req.Host, req.ProjectID, req.Token)
	if err != nil {
		writeCoordinatorPeerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, credential)
}

// coordinatorPeerCredentialListRoute answers GET
// /api/coordinator/peers/credentials: what this daemon holds as an origin,
// without the credentials themselves.
func (s *Server) coordinatorPeerCredentialListRoute(w http.ResponseWriter, r *http.Request) {
	svc, err := s.coordinatorPeerAvailable()
	if err != nil {
		writeCoordinatorPeerError(w, err)
		return
	}
	credentials, err := svc.store.Credentials()
	if err != nil {
		writeCoordinatorPeerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, contract.CoordinatorPeerCredentialList{Credentials: credentials})
}

// coordinatorPeerCredentialDeleteRoute answers DELETE
// /api/coordinator/peers/credentials/{host}/{project}: this daemon forgets a
// credential, so a dispatch to that destination and project stops before it is
// sent.
func (s *Server) coordinatorPeerCredentialDeleteRoute(w http.ResponseWriter, r *http.Request) {
	svc, err := s.coordinatorPeerAvailable()
	if err != nil {
		writeCoordinatorPeerError(w, err)
		return
	}
	held, err := svc.store.DeleteCredential(r.PathValue("host"), r.PathValue("project"))
	if err != nil {
		writeCoordinatorPeerError(w, err)
		return
	}
	if !held {
		writeCoordinatorPeerError(w, ErrCoordinatorNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// coordinatorPeerNamesProject reports whether projectID is one this daemon
// minted, which is the only thing a grant may name.
func (s *Server) coordinatorPeerNamesProject(projectID string) bool {
	if s == nil || s.fleet == nil || s.fleet.ws == nil {
		return false
	}
	_, ok := s.fleet.ws.ProjectRootByID(strings.TrimSpace(projectID))
	return ok
}

// coordinatorPeerReady asks one destination whether it serves the assignment
// interface, and returns the reason it does not when it does not.
//
// It is called before a submission rather than after a refusal: a target whose
// daemon predates the interface is reported as unavailable — with that reason —
// while the task's eligible siblings still dispatch. An answer that cannot be
// read at all is an unavailable reason too; the assignment has not been sent, so
// nothing at the destination can be waiting on it.
func (s *Server) coordinatorPeerReady(ctx context.Context, endpoint coordinatorPeerEndpoint, host string) string {
	var hello contract.CoordinatorPeerHello
	status, refusal, err := s.coordinatorPeerCall(ctx, endpoint, http.MethodGet, coordinatorPeerHelloPath, "", nil, &hello)
	switch {
	case err != nil:
		return "the destination did not answer: " + firstNonEmpty(endpoint.Host, host) + " is not reachable"
	case status != http.StatusOK:
		return "the destination does not serve coordinated assignments: " +
			firstNonEmpty(refusal, fmt.Sprintf("status %d", status))
	}
	if hello.Host != "" && hello.Host != strings.TrimSpace(host) {
		return "the host answered for another daemon"
	}
	for _, capability := range hello.Capabilities {
		if capability == contract.CapabilityCoordinatorPeers {
			return ""
		}
	}
	return "the destination does not serve coordinated assignments"
}

// coordinatorPeerEndpoint is where one destination's peer interface answers.
type coordinatorPeerEndpoint struct {
	// Host is the enrolled alias whose tunnel carries the request.
	Host string
	// Socket is this machine's end of that alias's tunnel.
	Socket string
}

// coordinatorPeerEndpointFor resolves the destination instance one qualified
// assignment names to the enrolled host that serves it now.
//
// The resolution is hostidentity's: a work reference names an instance, and the
// answer says whether this daemon serves it, which host verifies it, or why no
// host does. A replacement daemon at an alias is therefore never mistaken for the
// one a grant was issued by, because the alias answers a different instance.
func (s *Server) coordinatorPeerEndpointFor(ctx context.Context, instanceID string) (coordinatorPeerEndpoint, string) {
	if s == nil {
		return coordinatorPeerEndpoint{}, "this daemon reaches no hosts"
	}
	instanceID = strings.TrimSpace(instanceID)
	if instanceID == "" {
		return coordinatorPeerEndpoint{}, "the assignment names no destination"
	}
	target := s.resolveWorkRef(ctx, contract.WorkRef{
		InstanceID: instanceID,
		Kind:       contract.WorkKindTask,
		ID:         "assignments",
	})
	switch target.State {
	case contract.WorkTargetEnrolled, contract.WorkTargetUnverified:
		host, ok := reportedHost(s.reportedHosts(), target.Host)
		if !ok || strings.TrimSpace(host.Socket) == "" {
			return coordinatorPeerEndpoint{}, "the host that serves that instance keeps no socket this daemon reaches"
		}
		if host.State != contract.HostLive {
			return coordinatorPeerEndpoint{}, target.Host + " is " + string(host.State) + ": its last confirmed evidence is all there is"
		}
		return coordinatorPeerEndpoint{Host: host.Name, Socket: host.Socket}, ""
	}
	if target.Reason != "" {
		return coordinatorPeerEndpoint{}, target.Reason
	}
	return coordinatorPeerEndpoint{}, "no host this daemon reaches answers that instance"
}

// coordinatorPeerCall sends one peer request to a destination and reports the
// status it answered, with the decoded answer or the reason it refused.
//
// The request is authenticated by the credential the caller passes, over the
// tunnel to the destination's socket. Nothing else about this daemon is asserted:
// the credential is what the destination checks, and the origin string a body
// carries is only ever compared against it.
func (s *Server) coordinatorPeerCall(ctx context.Context, endpoint coordinatorPeerEndpoint, method, path, token string, body, out any) (int, string, error) {
	ctx, cancel := context.WithTimeout(ctx, coordinatorPeerTimeout)
	defer cancel()
	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return 0, "", err
		}
		reader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://daemon"+path, reader)
	if err != nil {
		return 0, "", err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set(contract.CoordinatorPeerTokenHeader, token)
	}
	client := &http.Client{Transport: s.hostTransport(endpoint.Socket)}
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, coordinatorPeerBodyLimit))
	if err != nil {
		return resp.StatusCode, "", err
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		var refusal struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(data, &refusal) == nil && refusal.Error != "" {
			return resp.StatusCode, refusal.Error, nil
		}
		return resp.StatusCode, strings.TrimSpace(string(data)), nil
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return resp.StatusCode, "", fmt.Errorf("bridge: decode %s answer: %w", path, err)
		}
	}
	return resp.StatusCode, "", nil
}

// writeCoordinatorPeerError maps a peer error onto the status the caller
// distinguishes. A refusal never says which of several checks failed.
func writeCoordinatorPeerError(w http.ResponseWriter, err error) {
	status, code := http.StatusBadRequest, "invalid_input"
	switch {
	case errors.Is(err, errCoordinatorPeerNoGrant):
		status, code = http.StatusForbidden, "not_granted"
	case errors.Is(err, errCoordinatorPeerWrongHost):
		status, code = http.StatusConflict, "wrong_host"
	case errors.Is(err, errCoordinatorPeerNoCredential):
		status, code = http.StatusForbidden, "no_credential"
	case errors.Is(err, ErrCoordinatorNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, ErrCoordinatorConflict):
		status, code = http.StatusConflict, "conflict"
	case errors.Is(err, ErrCoordinatorUnavailable):
		status, code = http.StatusServiceUnavailable, "unavailable"
	case errors.Is(err, ErrCoordinatorTooLarge):
		status, code = http.StatusInsufficientStorage, "store_full"
	case errors.Is(err, errCoordinatorUnknownProject):
		status, code = http.StatusBadRequest, "unknown_project"
	}
	writeJSON(w, status, map[string]string{"error": code})
}
