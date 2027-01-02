package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"marshal/web/bridge/contract"
)

// maxBodyBytes bounds inbound request bodies. Prompt and steer text dominate;
// the bound is also above the largest plan capture's body, a plan and a spec at
// their per-document limits.
const maxBodyBytes = 2 << 20

// maxPromptBodyBytes bounds a prompt body. A prompt may carry attached text
// files, which the client bounds at 1 MiB of decoded text in all. JSON
// escaping can enlarge that text several times over — a control byte becomes
// `\u0000` — so the prompt route's bound has to be well above both the
// attachment limit and maxBodyBytes: a payload the client was told was valid
// must not be refused here for the size the wire gave it.
const maxPromptBodyBytes = 8 << 20

// StartupBarrier holds requests and background work that could interfere with
// a daemon's recovery until its channel closes. Pass it as a NewServer option;
// without one, startup is immediate as it always was.
type StartupBarrier <-chan struct{}

// noCoordinatorWorker is a NewServer option that keeps the home worker from
// starting. A caller that drives the watch's and the coordinator's own passes
// one at a time — a test fixture — does not want a goroutine passing beside
// it, writing what the test is itself writing. Production passes start
// themselves, as they always did.
type noCoordinatorWorker struct{}

// maxAuditTail caps how many audit records a single feed request may
// return. The UI polls every few seconds; a bounded tail keeps the
// response small and the log readable.
const maxAuditTail = 200

// Server exposes the Registry and EventLog over HTTP: a JSON REST API
// under /api plus the SSE event stream. It holds no token: the listener it
// serves on is reached by the user who started it, and what arrives there
// was authenticated by the operator's proxy (webguard.go).
type Server struct {
	fleet *Fleet
	mux   *http.ServeMux
	reg   *Registry
	log   *EventLog
	// publicURLBase is the externally reachable base URL, used to build
	// absolute links (e.g. the operator-approval URL an MCP spawn
	// returns). Empty falls back to the listen address.
	publicURLBase string
	// startupBarrier, when set, holds requests and supervisor passes that could
	// interfere with recovery until it closes. A nil barrier means immediate
	// startup, as every caller before Factory recovery had.
	startupBarrier StartupBarrier
	// noCoordinatorWorker, set by the NewServer option of the same name, keeps
	// the home worker from starting: a server a test drives pass by pass runs
	// none of its own behind it.
	noCoordinatorWorker bool
	// streamShutdown, when set, ends event streams when it is canceled. It is
	// configured once before serving; nil leaves streams on their request
	// context alone.
	streamShutdown context.Context
	// previewPort is the port of the separate preview listener, 0 until
	// the host has started one (see SetPreviewPort).
	previewPort atomic.Int32
	// previewAddr is the preview listener's bound address (host:port), nil
	// until the host has started one. GET /api/daemon reports it (see
	// SetPreviewAddr).
	previewAddr atomic.Pointer[string]
	// previewURL, when set, is the public origin issued preview links
	// name in place of the request's host and the preview port (see
	// SetPreviewURL).
	previewURL string
	// daemonInfo, when set, is what GET /api/daemon answers. Nil on a
	// server that is not a daemon, which answers 404 (decision 8).
	daemonInfo *DaemonInfo
	// studioDir is the directory the Studio is served from, and
	// studioLooked the candidates that were searched for it, in order.
	// An empty studioDir answers the no-files page naming studioLooked
	// (SetStudioDir, one-daemon D12).
	studioDir    string
	studioLooked []string
	// studioTags remembers the content tag of each unhashed Studio file the
	// server has read, keyed by file and version. Its zero value is ready.
	studioTags studioTags
	// trustOwner enables the browser owner action that settles a project's
	// trust on the network listener (SetTrustOwnerAction, plan 6 task 1). It
	// is off by default: the action writes the host's trust store, so only a
	// listener behind a proxy that authenticates the browser should serve it.
	// The local socket always serves it.
	trustOwner bool
	// webIdentity is how this daemon names the person behind the operator's
	// proxy ([daemon] web_identity_header and friends, who-did-what D1, D2). It
	// is set once before serving (SetWebIdentity), it is the web listener's
	// alone, and it holds the proxy's secret, which is never reported.
	webIdentity WebIdentity
	// studioDrainControl is this destination's own opt-in
	// ([daemon] studio_drain_control) to the Studio's durable-restart actions
	// (SetStudioDrainControl, drain_studio.go's two routes). It is host-owned
	// configuration: it comes from the destination's config, never from a
	// project's and never from a forwarded header, and it is off by default.
	studioDrainControl bool
	// refresh, when set, is the daemon's refresh helper, reported per
	// request by GET /api/daemon (see SetRefreshHelper).
	refresh *Helper
	// hostsMu guards hosts, the last report the tunnel helper made
	// (daemonhosts.go).
	hostsMu sync.Mutex
	// hosts is the tunnel helper's last report, sorted by name and never
	// nil once reported: GET /api/daemon answers it.
	hosts []DaemonHost
	// identities is the instance identity each host alias has answered, as
	// this daemon pinned it in its private state (hostidentity.go). It is nil
	// on a server that keeps no state directory, and no host is then
	// confirmed: every host keeps the scoped local operations it always had.
	identities *hostIdentities
	// instanceOnce guards the one load of this daemon's own instance
	// identity, and instanceID/instanceErr hold its outcome (daemoninfo.go).
	instanceOnce sync.Once
	instanceID   string
	instanceErr  error
	// fleetCmd runs a host edit on this machine (hostedit.go). Nil runs the
	// fleet's own marshal binary.
	fleetCmd fleetCommand
	// hostsEdits is one fleet.toml edit at a time: adding and removing a host
	// both write the one file, so they never overlap (one-daemon D15).
	hostsEdits sync.Mutex
	// hostTransports is one HTTP transport per host socket path: a forward to
	// a host dials its tunnel socket through the transport built for it, and
	// keeps it, so a stream keeps its connection (hostforward.go).
	hostTransports sync.Map
	// relaysMu guards both relay tables below (previewrelay.go). A forward
	// records a link a host issued, and a request on this daemon's preview
	// listener reads it back.
	relaysMu sync.Mutex
	// relaysByToken is the forwarded previews this daemon may relay, by the
	// token the link carries.
	relaysByToken map[string]previewRelay
	// relaysByAgent is the same table keyed by agent ID and port, "<id>/<port>",
	// for a link whose credential is a ?t= or a cookie.
	relaysByAgent map[string]previewRelay
	// installsMu guards acceptedInstalls (externalagents.go).
	installsMu sync.Mutex
	// acceptedInstalls is each registry install this bridge forwarded and has
	// not yet seen end, by the entry's id: the audit of an install is written
	// when the status route first sees it done, never when the child merely
	// accepted it.
	acceptedInstalls map[string]acceptedInstall
	// factoryAuth is the one factory policy lock: grant management, client
	// deletion, project removal, delegation settings and the authorization
	// guarding a durable factory mutation all take it. It is created with the
	// server, over the workspace it reads, so every route that can change
	// authority or act under it shares one mutex.
	factoryAuth *factoryMCPAuthorizer
	// factory is the same factory service the Studio routes serve, kept here
	// so the MCP tools compose the identical instance. It is nil when this
	// server was built without one, and a factory tool then answers
	// unavailable instead of taking an unauthorised path.
	factory FactoryAPI
	// marshalEnroll is the record of live built-in enrollments: one binding per
	// enrolled session, in memory only, so a restart ends every one of them
	// (marshal_enrollment.go).
	marshalEnroll *marshalEnrollments
	// marshalIssueMu serializes issuing an enrollment credential with the sweep
	// that follows it (marshal_enrollment.go): one issuance at a time, through
	// its own sweep, so a record written but not yet bound, or a record
	// re-issued under an ID a sweep already collected as dead, is never removed
	// by a concurrent sweep.
	marshalIssueMu sync.Mutex
	// coordinator is Marshal's own host-local destination: the durable tasks and
	// the attention read over them (coordinator.go). It is nil on a server with
	// no fleet state directory, and its routes then answer unavailable.
	coordinator *coordinatorService
	// marshalSlotProvider is the provider of the marshal model slot as last
	// read from the host's configuration, or nil before the first read
	// (priority routing R7).
	marshalSlotProvider atomic.Pointer[string]
	// marshalTurnProvider is the provider the always-on Marshal thread is
	// running a turn on now, or "" when it runs none or its provider is not
	// known. The factory lane seam reads only this atomic.
	marshalTurnProvider atomic.Pointer[string]
	// marshalSlotMu guards the model configuration read's pacing: readAt is
	// when the last read finished, reading is true while one is in flight.
	marshalSlotMu      sync.Mutex
	marshalSlotReadAt  time.Time
	marshalSlotReading bool
	// threads is the daemon's threads: the durable store and the delivery pass
	// over it (threads.go). It is nil on a server with no fleet state
	// directory, and its routes then answer unavailable.
	threads *threadService
	// issuePlanMemo is the in-memory memory of the issue-planning pass: the
	// reason a read of an issue failed and when it may be tried again, and the
	// forge's issue lists as last read (issue_plans.go).
	issuePlanMemo issuePlanMemo
	// coordinatorPeers is the daemon-to-daemon assignment interface: the grants
	// this daemon issued, the receipts it holds for assignments an origin owns,
	// and the credentials it holds as an origin (coordinator_peer.go). Its routes
	// are served on the socket handler alone, so neither the network listener nor
	// the browser forwarding surface can reach them.
	coordinatorPeers *coordinatorPeerService
	// projectsDir is [daemon] projects_dir, where a project the Studio makes
	// is put by name; empty is ~/projects (newproject.go).
	projectsDir string
	// creations is the projects the Studio asked this host to make.
	creations *projectCreations
	// receipts is the durable record of ordinary sends admitted under their
	// request IDs (receipts.go): what a prompt or a steer became, written
	// before the send is acknowledged or dispatched. It is memory-only on a
	// server with no fleet state directory, and such a server advertises no
	// receipt capability.
	receipts *sendReceipts
	// operatorState is the operator's own state on this daemon — the ordinary
	// composer drafts they were typing, the asks they dismissed and where they
	// were working last (operator_state.go) — so a second device reaching this
	// daemon sees the same text. Nil on a server with no fleet state
	// directory, whose routes then answer unavailable.
	operatorState *operatorStateStore
	// occurrences is the occurrence ledger (occurrences.go): the exact pending
	// decision, delivered once to each destination with no Studio open, and
	// kept across a restart. It is nil on a server with no fleet state
	// directory, and the notifier then keeps the delta-derived needs_you event
	// it always sent.
	occurrences *occurrenceLedger
	// receiptsOnce guards the one creation of receipts on a server NewServer
	// did not build — a hand-built one in a test seam (receiptStore).
	receiptsOnce sync.Once
}

// NewServer builds a server over a *Fleet or a *Registry. For a fleet, the
// first string after it is the public URL. For a registry, the *EventLog
// comes first and the public URL second. A FactoryAPI anywhere in args is
// the factory.
func NewServer(target any, args ...any) *Server {
	var fleet *Fleet
	var reg *Registry
	var log *EventLog
	var publicURLBase string
	if f, ok := target.(*Fleet); ok {
		fleet = f
		if len(args) > 0 {
			publicURLBase, _ = args[0].(string)
		}
	} else if r, ok := target.(*Registry); ok {
		reg = r
		if len(args) > 0 {
			log, _ = args[0].(*EventLog)
		}
		if len(args) > 1 {
			publicURLBase, _ = args[1].(string)
		}
	}
	if fleet != nil && publicURLBase != "" {
		fleet.SetPublicURLBase(publicURLBase)
	}
	var startup StartupBarrier
	var noWorker bool
	for _, arg := range args {
		if barrier, ok := arg.(StartupBarrier); ok {
			startup = barrier
			break
		}
	}
	for _, arg := range args {
		if _, ok := arg.(noCoordinatorWorker); ok {
			noWorker = true
			break
		}
	}
	var ws *Workspace
	if fleet != nil {
		ws = fleet.ws
	}
	s := &Server{fleet: fleet, reg: reg, log: log, publicURLBase: publicURLBase, mux: http.NewServeMux(),
		startupBarrier:      startup,
		noCoordinatorWorker: noWorker,
		factoryAuth:         newFactoryMCPAuthorizer(ws),
		marshalEnroll:       newMarshalEnrollments(),
		creations:           newProjectCreations(),
		relaysByToken:       make(map[string]previewRelay),
		relaysByAgent:       make(map[string]previewRelay),
		// Ordinary sends are recorded beside the fleet's other private state
		// (receipts.go). A bridge with no state directory keeps them in memory
		// for its own lifetime and advertises no receipt capability, because it
		// cannot answer for a send across a restart.
		receipts: newSendReceipts(sendReceiptsDir(fleet))}
	// The identity this daemon confirms for each host it reaches is private
	// state beside the coordinator's: a bridge with no state directory keeps
	// none, and then no host is confirmed and every one keeps the scoped local
	// operations it always had (hostidentity.go).
	if fleet != nil && fleet.stateDir != "" {
		s.identities = newHostIdentities(filepath.Join(fleet.stateDir, hostIdentitySubpath))
	}
	// A record enrollment minted is only usable while its binding lives in this
	// process's memory, so every prefixed record found at startup is dead.
	if fleet != nil {
		s.sweepMarshalClients(time.Now())
	}
	s.routes()
	// The operator's own state — ordinary composer drafts, dismissals and recent
	// destinations — is private state beside the coordinator's, and exists when
	// this server has the fleet's state directory to keep it in
	// (operator_state.go, plan 3 task 2).
	s.operatorStateSetup(fleet)
	// The factory is the server's before anything that reads it runs: the
	// home worker below starts a goroutine whose first pass reads s.factory,
	// so it is assigned and its routes are set first. A server without a
	// factory in its options keeps none, as before.
	for _, arg := range args {
		if factory, ok := arg.(FactoryAPI); ok {
			s.factory = factory
			s.factoryRoutes(factory)
			s.factoryWorkerProgressRoute(factory)
			s.factoryItemOverviewRoute(factory)
			s.factoryWorkerTranscriptRoute()
			// Working drafts live beside the factory journal, in a store of
			// their own. Only a factory API with a fleet state directory can
			// host one; anything else keeps its routes as they were.
			s.workingDraftSetup(factory)
		}
	}
	if fleet != nil {
		// The occurrence ledger (occurrences.go, plan 5 task 3) watches this
		// daemon's own inbox and every enrolled host's with no Studio attached,
		// and delivers each pending decision once per destination. It needs the
		// same private state directory; without one, the notifier keeps sending
		// the delta-derived needs_you event it always sent. It is the fleet
		// notifier's, before anything can emit a delta for the notifier to
		// consider.
		s.occurrenceSetup(fleet)
		// Marshal's own destination is host-local state: it exists when this
		// server has the fleet's state directory to keep it in. Its worker
		// starts here, so everything its first pass reads stands ready.
		// Threads live beside it in the same state directory and are set up
		// first, so the worker's first pass already finds them.
		s.threadSetup(fleet)
		s.coordinatorSetup(fleet)
	}
	return s
}

// SetStreamShutdown installs the context whose cancellation ends local and
// forwarded event streams. Call it once before serving; a nil context leaves
// streams governed by their requests alone.
func (s *Server) SetStreamShutdown(ctx context.Context) {
	s.streamShutdown = ctx
}

// publicURL builds an absolute URL from the configured public URL or
// falls back to the listen address.
func (s *Server) publicURL(path string) string {
	base := s.publicURLBase
	if base == "" {
		base = "http://localhost:7700"
	}
	return strings.TrimRight(base, "/") + path
}

// ServeHTTP implements http.Handler: it is the web listener's handler.
// Non-API paths are served by the Studio's files (index.html fallback for
// client-side routing); /api paths go through the mux so method mismatches
// still produce 405. It has no bearer check — what arrives here came through
// the operator's proxy, which authenticated the caller (webguard.go) — and
// the socket-only routes are absent because they are not on the mux (D10,
// D13).
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Who asked, where the listener can be told: the operator's proxy names the
	// signed-in person in a header, and only a listener the header can be
	// trusted on reads it (webidentity.go, D1-D3). The headers are stripped
	// before any route sees them.
	//
	// It runs before the audit recorder below so that the request the recorder
	// commits is the one carrying the actor: a refusal recorded afterwards still
	// says who tried.
	r = s.withWebActor(r)
	// Every change that arrives here leaves one record of who made it, when,
	// and how it turned out (audit_requests.go, who-did-what D4). The record is
	// written after the response, so it can say what the outcome was; a read
	// leaves none, and neither does /mcp, which records per tool call.
	rec := s.beginRequest(AuditSurfaceWeb, r)
	if rec != nil {
		defer rec.commit()
		w = rec.wrap(w)
	}
	r = withRequestRecorder(r, rec)
	// What arrives here came through the operator's proxy, which authenticated
	// the browser but says nothing about who asked: a request addressed to
	// another host, one another site's page made, and an /api/ body that is
	// not JSON are refused before any route sees them (webguard.go, D13). A
	// refused change is still a change that was attempted, so it is recorded
	// with its reason.
	if status, reason, ok := s.webGuard(r); !ok {
		rec.refuse(status, reason)
		writeJSON(w, status, map[string]string{"error": reason})
		return
	}
	if !s.startupAdmits(r, false) {
		rec.refuse(http.StatusServiceUnavailable, "the daemon is recovering Factory work")
		writeStartupRecovery(w)
		return
	}
	// The web listener gzips the API's JSON for a client that asks (apigzip.go);
	// the socket's route below does not.
	s.route(gzipAPI(s.mux), w, r)
}

// startupRecoveryBody is the one answer a gated operation gets. The bridge
// owns neither the retry nor the phrase: both are the startup contract the
// Studio and the daemon use to tell a recovery hold from a failed request.
const startupRecoveryBody = `{"code":"daemon_recovering","error":"the daemon is recovering Factory work; try again shortly"}`

// recovering reports whether a startup barrier is still holding work. The read
// is nonblocking: a closed barrier is always open, and no request waits on a
// channel that will only close once recovery has finished.
func (s *Server) recovering() bool {
	if s.startupBarrier == nil {
		return false
	}
	select {
	case <-s.startupBarrier:
		return false
	default:
		return true
	}
}

// writeStartupRecovery answers a held operation with the startup 503. Retry is
// one second because recovery is a bounded phase, not a backoff a caller
// should stretch.
func writeStartupRecovery(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Retry-After", "1")
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = io.WriteString(w, startupRecoveryBody)
}

// startupAdmits reports whether r may reach a handler while startup recovery
// holds the bridge. Only local reads that cannot change or dispatch Factory
// work are admitted: the Studio itself, its assets and its old /next links,
// and the small status set a browser needs while it waits. The tunnel helper's
// report is the one socket write admitted so its status can be published.
func (s *Server) startupAdmits(r *http.Request, socket bool) bool {
	if !s.recovering() {
		return true
	}
	path := r.URL.Path
	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	if read {
		switch path {
		case "/api/daemon", "/api/agents", "/api/projects", "/api/inbox", hostsPath,
			"/api/factory/items", "/api/factory/health":
			return true
		}
		// Everything outside /api/ is the Studio's own surface: assets,
		// the SPA fallback and the retired /next redirect. These prefixes
		// carry their own credentials and are not Studio files; /mcp is its
		// own authenticated surface. None may take the fallback while held.
		if path != "/api" && path != "/mcp" && !strings.HasPrefix(path, "/api/") &&
			!strings.HasPrefix(path, statusPrefix) && !strings.HasPrefix(path, hooksPrefix) &&
			!strings.HasPrefix(path, previewPrefix) {
			return true
		}
	}
	return socket && r.Method == http.MethodPut && path == daemonHostsPath
}

// socketOnly reports whether path is a route only the socket serves: the
// project attach, the agent attach, pin, restart, the hosts report and
// enrollment. A request a host forwards from the network crosses to a tunnel
// socket, and these stay the owner's own operations there too (D10).
func socketOnly(path string) bool {
	// The daemon-to-daemon assignment interface is the owner's own: a tunnel
	// terminates at the socket it arrives on, and a request a browser forwarded
	// from the network is not the owner (federation plan 4, task 3).
	if coordinatorPeerPath(path) {
		return true
	}
	_, _, ok := matchSocketRoute(path)
	return ok
}

// The Studio's durable-restart actions (plan 5 task 2): the same two mutations
// the socket's drain routes serve, offered to a browser at the destination that
// opted in ([daemon] studio_drain_control), with the same bodies and the same
// answer document. The socket's own drain routes stay its owner's — socketOnly
// above keeps them off the network listener and out of a forward — so a browser
// never reaches the peer-only pair, and the peer never reaches these.
const (
	daemonUpdateStartPath    = "/api/daemon/update/start"
	daemonUpdateWithdrawPath = "/api/daemon/update/withdraw"
	daemonUpdateYieldPath    = "/api/daemon/update/yield"
)

// SetStudioDrainControl records this destination's opt-in to the Studio's
// durable-restart actions.
//
// It is the destination's own [daemon] studio_drain_control, read by the daemon
// that would have to do the work: a request forwarded over a peer's tunnel is
// decided here, by this daemon's configuration, and never by the caller's
// headers or by a project's settings. Off is the default, and a destination
// that has not opted in answers both routes as routes it does not have.
func (s *Server) SetStudioDrainControl(on bool) {
	s.studioDrainControl = on
}

// studioDrainOffered reports whether this destination serves the Studio's
// durable-restart actions: the operator's own opt-in and a durable restart it
// could really finish (a coordinator, a readable store and the managed
// launcher). It is what the capability advertises, so a browser is never
// offered an action the daemon would refuse.
func (s *Server) studioDrainOffered() bool {
	return s.studioDrainControl && s.durableRestartDrain()
}

// studioDrainAbsent is the answer of a destination that has not opted in. The
// routes are not there for a browser, and the answer says which setting puts
// them there rather than leaving an operator with a bare 404.
func studioDrainAbsent(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotFound, map[string]string{
		"error": "starting or withdrawing a durable restart from Studio is not offered by this daemon: " +
			"set [daemon] studio_drain_control = true in its user config and reinstall it " +
			"(marshal daemon install); the socket keeps serving `marshal daemon restart --drain`",
		"setting": "studio_drain_control",
	})
}

// studioStartDrain serves POST /api/daemon/update/start, and
// studioWithdrawDrain serves POST /api/daemon/update/withdraw: the socket's two
// drain mutations, offered to a browser.
//
// Each admits only the fields its route documents — the identity it acts for
// and the pair or the operation it names — and then hands the request to the
// socket route itself, so the two surfaces answer one document and one set of
// codes and cannot drift apart. The stricter reading decides what is
// admissible, never how the mutation behaves: a path, a force option, a binary
// or an upload is a body this route does not know, and is refused before the
// coordinator is asked.
func (s *Server) studioStartDrain(w http.ResponseWriter, r *http.Request) {
	if !s.studioDrainOffered() {
		studioDrainAbsent(w)
		return
	}
	var req daemonDrainStartRequest
	if !studioDrainBody(w, r, &req) {
		return
	}
	s.startDrain(w, r)
}

// studioWithdrawDrain is the withdrawal half of the pair (see
// studioStartDrain).
func (s *Server) studioWithdrawDrain(w http.ResponseWriter, r *http.Request) {
	if !s.studioDrainOffered() {
		studioDrainAbsent(w)
		return
	}
	var req daemonDrainWithdrawRequest
	if !studioDrainBody(w, r, &req) {
		return
	}
	s.withdrawDrain(w, r)
}

// studioYieldDrain is the Studio's *Pause running work now* (R5): the socket's
// yield mutation, offered to a browser on the same host-level opt-in as the
// start and the withdrawal.
//
// It takes only the instance and the operation, and it is never the default: the
// operator asks for it, and the durable-restart screens offer it only while a
// full drain is waiting on Factory turns.
func (s *Server) studioYieldDrain(w http.ResponseWriter, r *http.Request) {
	if !s.studioDrainOffered() {
		studioDrainAbsent(w)
		return
	}
	var req daemonDrainYieldRequest
	if !studioDrainBody(w, r, &req) {
		return
	}
	s.yieldDrain(w, r)
}

// studioDrainBody reads one Studio drain mutation's body once, checks it
// against the documented fields, and leaves it readable for the socket route
// that performs the mutation.
//
// The socket route tolerates a body it does not recognise; a browser's route
// does not, because a field it does not document is a request to do something
// this surface does not do.
func studioDrainBody(w http.ResponseWriter, r *http.Request, into any) bool {
	defer r.Body.Close()
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "read the request body: " + err.Error()})
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "a Studio restart action carries the instance it acts for and the pair or the operation " +
				"it names, and nothing else: " + err.Error(),
		})
		return false
	}
	if dec.More() {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "a Studio restart action's body is one JSON object",
		})
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	return true
}

// SocketHandler is the server's handler for the local socket: ServeHTTP's
// routing plus the routes only the socket serves. /mcp keeps its own
// per-client auth, so it reaches the bare mux either way.
//
// The project attach and the pin route exist only here: the network
// listener never opens a project's child and never changes what the daemon
// keeps running, because they are not on the mux (P4 D3, D9).
func (s *Server) SocketHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The socket's caller is the owner: the kernel's peer check says so,
		// and nothing on this listener reads the proxy's identity headers
		// (webidentity.go, D3).
		r = r.WithContext(WithActor(r.Context(), Actor{Kind: ActorOwner}))
		// A change on the socket leaves one record, attributed to the owner
		// (audit_requests.go, who-did-what D4). The socket's own routes are not
		// on the mux, so the record names them by path.
		rec := s.beginRequest(AuditSurfaceSocket, r)
		if rec != nil {
			defer rec.commit()
			w = rec.wrap(w)
		}
		r = withRequestRecorder(r, rec)
		// The owner-visible routes are the ones most able to change what
		// recovery is rebuilding, so the check precedes every direct handler
		// as well as the shared mux.
		if !s.startupAdmits(r, true) {
			rec.refuse(http.StatusServiceUnavailable, "the daemon is recovering Factory work")
			writeStartupRecovery(w)
			return
		}
		// The socket's own routes (attach, pin, restart, the drain mutations,
		// the hosts report and enrollment) are dispatched from socketRoutes,
		// which routeFor and the fragments walk read too (socket_routes.go).
		if s.dispatchSocketRoute(w, r) {
			return
		}
		if coordinatorPeerPath(r.URL.Path) {
			// The daemon-to-daemon assignment interface is the socket's own:
			// a tunnel terminates here, the network listener answers it 404,
			// and the browser forwarding surface refuses it (coordinator_peer.go,
			// federation plan 4, task 3).
			s.serveCoordinatorPeer(w, r)
			return
		}
		if r.URL.Path == trustOwnerPath {
			// A project's trust, and the owner action that settles it: the
			// socket's caller is the owner, so this is served unconditionally.
			// The mux arm is the network listener's, gated on provisioning
			// having enabled it; a socket client must not meet that gate.
			s.trustOwnerRoute(w, r)
			return
		}
		s.route(s.mux, w, r)
	})
}

// route is ServeHTTP's routing with api in place of the mux: the web
// listener passes the bare mux, and the local socket passes it too, after
// the routes only a socket serves.
func (s *Server) route(api http.Handler, w http.ResponseWriter, r *http.Request) {
	// /mcp joins /api/ on the mux side. It is not under /api/ because it
	// authenticates per client rather than as the listener, but it must
	// still reach the mux rather than the SPA fallback.
	// Previews are served from their own origin (PreviewHandler), never
	// from this one: an app the agent runs must not share storage with the
	// UI.
	if strings.HasPrefix(r.URL.Path, statusPrefix) {
		s.statusPublic(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, hooksPrefix) {
		s.hooksPublic(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, previewPrefix) {
		http.NotFound(w, r)
		return
	}
	if isNextPath(r.URL.Path) {
		// The retired prefix: the Flutter Studio holds `/` now, so an old
		// /next/ link moves to the place it names (F8 cutover).
		nextRedirect(w, r)
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/mcp" {
		// Everything else that is not the API is the Flutter Studio, at the
		// root. It is served from the directory the daemon found, read on
		// each request, or from the no-files page when it found none.
		s.studioHandler().ServeHTTP(w, r)
		return
	}
	// An API path the mux would clean (an empty, . or .. segment) is refused
	// here rather than redirected. A browser reads a redirect it did not ask
	// for as the operator's proxy signing it out, so a malformed path built
	// from an id would otherwise look like a sign-out that no reload clears.
	// The escaped path is the one the mux cleans: an escaped slash is part of
	// one segment there, and a route answers it as an unknown id.
	if escaped := r.URL.EscapedPath(); !apiPathIsClean(escaped) {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": fmt.Sprintf("malformed path %q: it has an empty, . or .. segment", escaped),
			"code":  "malformed_path",
		})
		return
	}
	api.ServeHTTP(w, r)
}

// apiPathIsClean reports whether p is already in the form the mux cleans paths
// to, a trailing slash allowed.
func apiPathIsClean(p string) bool {
	clean := path.Clean(p)
	if strings.HasSuffix(p, "/") && clean != "/" {
		clean += "/"
	}
	return clean == p
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /api/daemon", s.daemon)
	// The Studio's durable-restart actions (plan 5 task 2): the same two
	// mutations the socket's drain routes serve, on the mux so both listeners
	// carry them and a forward reaches the destination that decided them. Each
	// checks its own destination's opt-in before it reads a body
	// (SetStudioDrainControl).
	s.mux.HandleFunc("POST "+daemonUpdateStartPath, s.studioStartDrain)
	s.mux.HandleFunc("POST "+daemonUpdateWithdrawPath, s.studioWithdrawDrain)
	// *Pause running work now* (R5) is the third Studio action on the same
	// destination opt-in, so it takes the same route family and the same body
	// rule: the instance and the operation, and nothing else.
	s.mux.HandleFunc("POST "+daemonUpdateYieldPath, s.studioYieldDrain)
	// The hosts this daemon keeps a tunnel to (one-daemon D10): the list the
	// tunnel helper last reported, and the forward to each host's socket. Both
	// are /api/ routes, so both listeners serve them.
	s.mux.HandleFunc("GET "+hostsPath, s.listHosts)
	// Adding and removing a host run the CLI on this machine, which owns the
	// fleet.toml write (one-daemon D15, plan 7). The name pattern is one
	// segment, so a longer path is still the forward below.
	s.mux.HandleFunc("POST "+hostsPath, s.addHost)
	s.mux.HandleFunc("DELETE "+hostForwardPrefix+"{name}", s.removeHost)
	// Accepting a replacement daemon at an existing alias is its own explicit
	// operation (federation plan 4, task 1): nothing else moves a pin.
	s.hostIdentityRoutes()
	s.mux.Handle(hostForwardPrefix, http.HandlerFunc(s.hostForward))
	s.mux.HandleFunc("GET /api/config", s.config)
	s.mux.HandleFunc("GET /api/projects", s.listProjects)
	// A project's trust, and the owner action that settles it (plan 6 task
	// 1). The network listener serves them only when provisioning enabled the
	// owner action explicitly (SetTrustOwnerAction); the local socket always
	// does, because the caller there is already the owner.
	s.mux.HandleFunc("GET "+trustOwnerPath, s.gatedTrustOwner)
	s.mux.HandleFunc("POST "+trustOwnerPath, s.gatedTrustOwner)
	// A project's image upload: the ref it answers is what a prompt attaches.
	s.mux.HandleFunc("POST /api/projects/images", s.uploadImage)
	// Studio's project-scoped Recall (ML-08): a literal search and an exact
	// turn inspection over the selected project's stored history, served by
	// its own child without selecting or starting a conversation.
	s.mux.HandleFunc("POST "+projectRecallPath, s.projectRecall)
	s.mux.HandleFunc("POST "+projectRecallContextPath, s.projectRecallContext)
	// Studio's project-level harness friction review (ML-09): an on-demand
	// summary and an exact example read over the selected project's reports.
	s.mux.HandleFunc("POST "+projectFrictionPath, s.projectFriction)
	s.mux.HandleFunc("POST "+projectFrictionExamplePath, s.projectFrictionExample)
	s.mux.HandleFunc("POST /api/projects", s.addProject)
	s.mux.HandleFunc("GET /api/projects/removal", s.projectRemoval)
	s.mux.HandleFunc("DELETE /api/projects", s.removeProject)
	// Making a project from the Studio: blank, cloned or a folder already on
	// the host (docs/studio-flutter/new-project.md).
	s.newProjectRoutes()
	s.mux.HandleFunc("GET /api/agents", s.listAgents)
	// Hook management (§8): one session's management service, addressed to its
	// owning session (an agent alias or a session id). Owner-sensitive actions
	// are gated like the project trust owner action.
	s.mux.HandleFunc("POST /api/agents/{id}/hooks", s.agentHooks)
	s.mux.HandleFunc("GET /api/inbox", s.inbox)
	// Who is asking, and whether this listener can believe the answer
	// (who-did-what D1, D2). It is caller-scoped: the name it reports is the
	// caller's own, which is what lets the Studio say who you are signed in as
	// while the shared daemon document names nobody.
	s.mux.HandleFunc("GET /api/identity", s.identity)
	s.mux.HandleFunc("POST /api/agents", s.spawnAgent)
	s.mux.HandleFunc("GET /api/agents/{id}/diff", s.agentDiff)
	s.mux.HandleFunc("GET /api/agents/{id}/files", s.agentFiles)
	s.mux.HandleFunc("GET /api/agents/{id}/file", s.agentFile)
	s.mux.HandleFunc("GET /api/agents/{id}/commit-draft", s.agentCommitDraft)
	s.mux.HandleFunc("POST /api/agents/{id}/verify", s.agentVerify)
	s.mux.HandleFunc("GET /api/agents/{id}/gate", s.agentGate)
	s.mux.HandleFunc("GET /api/agents/{id}/review/comments", s.listReviewComments)
	s.mux.HandleFunc("POST /api/agents/{id}/review/comments", s.addReviewComment)
	s.mux.HandleFunc("POST /api/agents/{id}/review/comments/{cid}/resolve", s.resolveReviewComment)
	s.mux.HandleFunc("GET /api/prompts/recent", s.recentPrompts)
	s.mux.HandleFunc("POST /api/agents/{id}/preview/{port}", s.issuePreview)
	s.mux.HandleFunc("POST /api/agents/{id}/terminal", s.terminalOpen)
	s.mux.HandleFunc("GET /api/agents/{id}/terminal/{tid}/events", s.terminalEvents)
	s.mux.HandleFunc("POST /api/agents/{id}/terminal/{tid}/input", s.terminalInput)
	s.mux.HandleFunc("POST /api/agents/{id}/terminal/{tid}/resize", s.terminalResize)
	s.mux.HandleFunc("POST /api/agents/{id}/terminal/{tid}/release", s.terminalRelease)
	s.mux.HandleFunc("DELETE /api/agents/{id}/terminal/{tid}", s.terminalClose)
	// The person's hold beside the terminals' (agent control, decision 6).
	s.mux.HandleFunc("POST /api/agents/{id}/hold", s.holdAgent)
	s.mux.HandleFunc("POST /api/agents/{id}/merge", s.agentMerge)
	s.mux.HandleFunc("POST /api/agents/{id}/discard", s.agentDiscard)
	s.mux.HandleFunc("POST /api/agents/{id}/exit", s.agentExit)
	// The operator's explicit lifecycle control over a retained record (plan
	// 1.3's gap): pause parks it and keeps the record, resume restores the
	// same record, its session and its checkout. Both answer the agent as GET
	// /api/agents reports it, and both are ordinary /api/ routes, so the
	// socket, the web listener and a host forward all carry them.
	s.mux.HandleFunc("POST /api/agents/{id}/pause", s.agentPause)
	s.mux.HandleFunc("POST /api/agents/{id}/resume", s.agentResume)
	s.mux.HandleFunc("GET /api/agents/{id}/patch", s.agentPatch)
	// A planning thread's plan, frozen for the factory's review
	// (external-agents plan 5): the capture reads the thread's own worktree,
	// and a handoff drafts through the factory service this server serves. The
	// factory is installed after the route table is built, so the service reads
	// it from a source when a handoff runs.
	// A server with no fleet has no agents and no state directory to keep a
	// snapshot in, so it keeps answering 404 for these paths.
	if s.fleet != nil {
		plans := newPlanSnapshots(s.fleet, s.fleet.stateDir)
		plans.factorySource = func() FactoryAPI { return s.factory }
		plans.routes(s.mux)
	}
	s.mux.HandleFunc("GET /api/sessions", s.listSessions)
	// The index is a literal segment, so it is more specific than
	// GET /api/sessions/{id}/… and can never shadow a session id.
	s.mux.HandleFunc("GET /api/sessions/all", s.serveSessionIndex)
	s.mux.HandleFunc("POST /api/sessions", s.newSession)
	s.mux.HandleFunc("POST /api/sessions/{id}/load", s.loadSession)
	s.mux.HandleFunc("DELETE /api/sessions/{id}", s.deleteSession)
	s.mux.HandleFunc("POST /api/sessions/{id}/prompt", s.prompt)
	// A session's slash commands, relayed from the agent (composer plan 1):
	// the list a client's menu offers, and one command's run. A command is
	// refused while a turn runs, the same as in the terminal.
	s.mux.HandleFunc("GET /api/sessions/{id}/commands", s.sessionCommands)
	s.mux.HandleFunc("POST /api/sessions/{id}/commands/{name}", s.sessionCommandRun)
	s.mux.HandleFunc("POST /api/sessions/{id}/cancel", s.cancel)
	s.mux.HandleFunc("POST /api/sessions/{id}/steer", s.steer)
	// The receipt of one admitted send, scoped to its session and its
	// operation (receipts.go): a caller that lost an answer reconciles by
	// reading, so asking what became of a send never makes another.
	s.admissionRoutes()
	// The child controls: one live child of the named session, addressed by
	// the child ID its session reports. Steering and cancellation reach the
	// owning ACP session only; cancel reuses session/subagent_cancel.
	s.mux.HandleFunc("POST /api/sessions/{id}/subagents/{subagentId}/steer", s.steerSubagent)
	s.mux.HandleFunc("POST /api/sessions/{id}/subagents/{subagentId}/cancel", s.cancelSubagent)
	s.mux.HandleFunc("POST /api/sessions/{id}/mode", s.setMode)
	s.mux.HandleFunc("GET /api/sessions/{id}/agent-options", s.agentOptions)
	s.mux.HandleFunc("POST /api/sessions/{id}/agent-options", s.setAgentOption)
	s.mux.HandleFunc("GET /api/sessions/{id}/access", s.getAccess)
	s.mux.HandleFunc("PATCH /api/sessions/{id}/access", s.patchAccess)
	s.mux.HandleFunc("GET /api/sessions/{id}/stack", s.sessionStack)
	s.mux.HandleFunc("GET /api/sessions/{id}/saved", s.sessionSaved)
	// Recall (ML-05): a literal phrase search over the active project's live
	// and archived history, its source inspection, and the cited quote into the
	// unsent draft. The agent composes every answer; the bridge relays it.
	s.mux.HandleFunc("GET /api/sessions/{id}/recall", s.sessionRecall)
	s.mux.HandleFunc("POST /api/sessions/{id}/recall/context", s.sessionRecallContext)
	s.mux.HandleFunc("POST /api/sessions/{id}/recall/quote", s.sessionRecallQuote)
	s.mux.HandleFunc("GET /api/sessions/{id}/nodes/{nodeId}", s.sessionNode)
	s.mux.HandleFunc("GET /api/sessions/{id}/last-request", s.sessionLastRequest)
	s.mux.HandleFunc("GET /api/sessions/{id}/roster", s.sessionRoster)
	s.mux.HandleFunc("GET /api/sessions/{id}/step-diffs", s.sessionStepDiffs)
	s.libraryRoutes()
	s.recipeRoutes()
	s.scheduleRoutes()
	s.notificationRoutes()
	// Web Push device subscriptions (webpush.go): the same notifications
	// section's other channel, registered beside it.
	s.pushRoutes()
	s.statusLinkRoutes()
	s.automationRoutes()
	s.modelsRoutes()
	s.externalAgentRoutes()
	s.budgetRoutes()
	s.watchRoutes()
	s.workspaceRoutes()
	s.projectSettingsRoutes()
	s.mux.HandleFunc("GET /api/runs", s.listRuns)
	s.mux.HandleFunc("GET /api/runs/{agentId}", s.getRun)
	s.mux.HandleFunc("POST /api/runs", s.startRun)
	s.mux.HandleFunc("POST /api/runs/{agentId}/answer", s.answerRun)
	s.mux.HandleFunc("POST /api/permissions/{toolCallId}", s.resolvePermission)
	s.mux.HandleFunc("POST /api/questions/{questionId}", s.resolveQuestion)
	s.mux.HandleFunc("GET /api/clients", s.listClients)
	s.mux.HandleFunc("POST /api/clients", s.createClient)
	s.mux.HandleFunc("DELETE /api/clients/{id}", s.deleteClient)
	// Factory grants are a Studio management surface. They hang off /api/, so
	// /mcp — which authenticates per client and is not under /api/ — can never
	// reach them: an MCP client cannot change its own authority.
	s.mux.HandleFunc("GET /api/clients/{clientId}/factory-grants/{projectId}", s.getFactoryGrant)
	s.mux.HandleFunc("PUT /api/clients/{clientId}/factory-grants/{projectId}", s.putFactoryGrant)
	// The built-in session's own access is the same kind of management
	// surface: it hangs off /api/, so /mcp can never reach it and a session's
	// model-facing tools cannot widen their own authority. Reads and writes
	// are versioned, and a field reset to unset restores inheritance.
	s.marshalAccessRoutes()
	s.mux.HandleFunc("GET /api/pending", s.listPending)
	s.mux.HandleFunc("POST /api/pending/{id}/approve", s.approvePending)
	s.mux.HandleFunc("POST /api/pending/{id}/deny", s.denyPending)
	s.mux.HandleFunc("GET /api/repos/{id}/issues", s.listRepoIssues)
	s.mux.HandleFunc("POST /api/repos/{id}/issues/{number}/spawn", s.spawnFromIssue)
	s.mux.HandleFunc("GET /api/disk", s.diskStatus)
	s.mux.HandleFunc("POST /api/prune", s.pruneDisk)
	s.mux.HandleFunc("GET /api/audit", s.auditPage)
	// The security events the Studio's Overview has always shown, newest first
	// and capped: what the daemon itself decided (a spawn refused, a gate
	// overridden, a secret replaced). It moved off /api/audit when that route
	// became the whole log, filtered and paged (who-did-what D4, D5).
	s.mux.HandleFunc("GET /api/audit/events", s.listAudit)
	s.mux.HandleFunc("POST /api/workspaces/{name}/ca/rotate", s.rotateWorkspaceCA)
	s.mux.HandleFunc("POST /api/workspaces/{name}/shell", s.workspaceShellOpen)
	s.mux.HandleFunc("GET /api/workspaces/{name}/shell/{tid}/events", s.workspaceShellEvents)
	s.mux.HandleFunc("POST /api/workspaces/{name}/shell/{tid}/input", s.workspaceShellInput)
	s.mux.HandleFunc("POST /api/workspaces/{name}/shell/{tid}/resize", s.workspaceShellResize)
	s.mux.HandleFunc("DELETE /api/workspaces/{name}/shell/{tid}", s.workspaceShellClose)
	s.mux.HandleFunc("GET /api/credentials", s.listCredentials)
	s.mux.HandleFunc("POST /api/credentials", s.putCredential)
	s.mux.HandleFunc("DELETE /api/credentials/{id}", s.deleteCredential)
	s.mux.HandleFunc("GET /api/repos", s.listRepos)
	s.mux.HandleFunc("POST /api/repos", s.registerRepo)
	s.mux.HandleFunc("DELETE /api/repos/{id}", s.removeRepo)
	// The pull requests the bridge opened, and the one index of their checks.
	s.mux.HandleFunc("GET /api/pulls", s.listPulls)
	s.mux.HandleFunc("GET /api/pulls/{id}", s.getPull)
	s.mux.HandleFunc("POST /api/pulls/{id}/fix", s.fixPull)
	s.mux.HandleFunc("POST /api/pulls/{id}/fix/stop", s.stopPullFix)
	s.mux.HandleFunc("GET /api/network", s.networkView)
	s.mux.HandleFunc("GET /api/network/pending", s.networkPending)
	s.mux.HandleFunc("POST /api/network/decisions", s.networkDecision)
	s.mux.HandleFunc("GET /api/secrets/status", s.secretsStatus)
	s.mux.HandleFunc("GET /api/secrets", s.listSecrets)
	s.mux.HandleFunc("PUT /api/secrets/{ref...}", s.putSecret)
	s.mux.HandleFunc("DELETE /api/secrets/{ref...}", s.deleteSecret)
	s.discoveryRoutes()
	s.forgeReportsRoutes()
	s.previewRoutes()
	if s.fleet != nil {
		s.mux.HandleFunc("GET /api/events", func(w http.ResponseWriter, r *http.Request) {
			r, cleanup := s.streamRequest(r)
			defer cleanup()
			s.serveEvents(w, r)
		})
	} else {
		s.mux.HandleFunc("GET /api/events", func(w http.ResponseWriter, r *http.Request) {
			r, cleanup := s.streamRequest(r)
			defer cleanup()
			s.log.ServeSSE(w, r)
		})
	}

	// Deliberately NOT under /api/: this endpoint authenticates per
	// client rather than as the listener. See authenticateMCP — it must
	// reject on its own.
	s.mux.HandleFunc("POST /mcp", s.mcpHandler)
}

// writeJSON encodes v with a status code.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeErr maps bridge errors onto status codes: unknown session →
// 404, stale permission/question resolve → 410, unsupported stack →
// 501, a command the session will not run → 404 or 400 with its own words,
// a write to an agent whose recovery is still running → 503 with
// Retry-After, a start the drain refused → 503 with Retry-After and the
// daemon_draining code, anything else from the child → 502.
func writeErr(w http.ResponseWriter, err error) {
	var child *childError
	if errors.As(err, &child) {
		if code, message, ok := child.refusal(); ok && code == "no_database" {
			writeJSON(w, http.StatusConflict, map[string]string{"error": message})
			return
		}
	}
	var unsupported ErrUnsupported
	var rpc *rpcError
	var budget ErrBudget
	var setup ErrSetupFailed
	var merge ErrWorkspaceMerge
	var running pullFixRunning
	var owned ErrSessionOwned
	var spawnAgent ErrSpawnAgent
	var sessionRequired ErrSessionRequired
	var refused ErrCommandRefused
	var accountOwner ErrAccountOwner
	switch {
	case errors.As(err, &accountOwner):
		writeJSON(w, http.StatusForbidden, map[string]string{
			"error": accountOwner.Error(), "code": "account_owner",
		})
	case errors.As(err, &sessionRequired):
		// Two parked requests carry the id, and answering either would be a
		// guess: the caller names the session (the sessionId query
		// parameter) it read the request from.
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": err.Error(), "code": "session_required", "sessions": sessionRequired.Sessions,
		})
	case errors.As(err, &spawnAgent):
		// A refusal about the agent, decided before anything was created. The
		// code is what a client branches on: a missing permission is a
		// question it can ask, and the rest are failures with the bridge's
		// words.
		writeJSON(w, http.StatusConflict, map[string]string{"error": spawnAgent.Message, "code": spawnAgent.Code})
	case errors.Is(err, ErrAgentRecovering):
		// Nothing was started, parked or removed: the agent's start-up
		// recovery is still driving it, and the same write succeeds once it
		// settles. It is a retryable conflict rather than a gateway fault, so
		// a client retries the write instead of reporting the daemon broken
		// (plan 1.2's gap, closed by 1.3's operator contract).
		w.Header().Set("Retry-After", "2")
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error": err.Error(), "code": "agent_recovering",
		})
	case errors.Is(err, ErrIntakeDraining):
		// A drain refused the start, or the account behind an open gate could
		// not record it: either way nothing was started, published or
		// persisted, and the same request succeeds once the drain settles. It
		// is retryable unavailability, not a gateway fault, so the caller keeps
		// its draft — hence the retry delay and the code, which is what an
		// owner answers the same decision with on the wire
		// (acpwire.CodeDraining; web/ may not import it, so intake.go repeats
		// the string).
		w.Header().Set("Retry-After", "5")
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error": err.Error(), "code": intakeCodeDraining,
		})
	case errors.Is(err, ErrSpawnRequestConflict):
		// A definite rejection: the ID already named different work, and
		// nothing was spawned, so the caller may edit the draft and retry. The
		// code lets a client tell this apart from an unknown outcome — one
		// whose spawn may exist — without parsing prose.
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error(), "code": "spawn_request_conflict"})
	case errors.Is(err, ErrFactoryConflict):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrLifecycleNotApplicable):
		// The action does not apply to this agent's state: nothing was written
		// and nothing was started, parked or removed. The bridge's own words
		// say which state, so the client shows them as they are (plan 1.3's
		// control). A still-recovering agent is not this: it answers 503 with
		// a Retry-After below, because the same write does succeed later.
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case errors.As(err, &running):
		// The refusal names the fix that is already running.
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "fixId": running.ID})
	case errors.Is(err, ErrPullFixNotFailing), errors.Is(err, ErrInvalidPullFixMode):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrUnknownRecipe), errors.Is(err, ErrUnknownSchedule), errors.Is(err, ErrUnknownPull):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrInvalidRecipe), errors.Is(err, ErrRecipeBuiltin), errors.Is(err, errInvalidSchedule):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrRecipeExists):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrTemplateNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrTemplateName), errors.Is(err, ErrTemplatePool), errors.Is(err, ErrWorkspaceMountTarget):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrTemplateExists), errors.Is(err, ErrTemplateInUse), errors.Is(err, ErrBuildBusy), errors.Is(err, ErrTemplateNoDraft), errors.Is(err, ErrAgentNoWorkspace), errors.Is(err, ErrDraftChanged):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrWorkspaceNotBuilt):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error(), "code": "workspace_not_built"})
	case errors.Is(err, ErrUntrustedRepoTemplate):
		writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrWorkspaceInvalid), errors.As(err, &merge):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
	case errors.As(err, &setup):
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error(), "code": "setup_failed", "output": setup.Output})
	case errors.Is(err, ErrPreviewPortNotDeclared):
		writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrTooManyTerminals):
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrUnknownTerminal):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
	case errors.Is(err, errTerminalInput):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrUnknownReroute):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
	case errors.Is(err, errRerouteConflict):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case errors.As(err, &budget):
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "budget_exceeded", "scope": budget.Scope})
	case errors.Is(err, ErrUnknownSession):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
	case errors.As(err, &owned):
		// The session exists but belongs to the bridge — an agent's or the
		// control agent's — so opening it is a conflict with its owner, not a
		// missing session (P7 D5).
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrCoordinatorUnavailable):
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error(), "code": "unavailable"})
	case errors.Is(err, ErrGone):
		writeJSON(w, http.StatusGone, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrUnknownAgent):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrUnknownRepo), errors.Is(err, ErrUnregisteredRepo):
		// The caller named a repo the bridge does not know. That is a
		// 404, not a gateway fault.
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrUnknownPending):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrUnknownReviewComment):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
	case errors.Is(err, errScopeMismatch):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case errors.Is(err, errInvalidRun), errors.Is(err, errInvalidLibrary), errors.Is(err, errInvalidProjectSettings):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	case errors.Is(err, errInvalidReview):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrOutsideWorkspace):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrPromptLink), errors.Is(err, ErrPromptLinkDots):
		// A mentioned file the bridge will not turn into a link: the caller's
		// own path was wrong, so it is told what a link must be rather than
		// that the agent failed.
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	case errors.As(err, &refused):
		// A command the session will not run through session/command: a name it
		// does not hold, a prompt command whose body is the turn, or one only
		// the terminal runs. The session's own sentence says which and what to
		// do instead, so the caller reads that rather than
		// "commands_unsupported", which would say the bridge lacks the feature.
		// An unknown name is a 404 — the thing it named is not there — and the
		// rest are the caller's own call to correct, so a 400.
		body := map[string]string{"error": refused.Message, "code": "command_refused"}
		if refused.Reason != "" {
			body["reason"] = refused.Reason
		}
		status := http.StatusBadRequest
		if refused.Reason == commandRefusedUnknown {
			status = http.StatusNotFound
		}
		writeJSON(w, status, body)
	case errors.Is(err, ErrWorkspaceNeedsRuntime):
		// The bridge has no container runtime: a limitation of how it
		// was started (a host-only daemon), not a gateway fault.
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": err.Error()})
	case errors.As(err, &unsupported):
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": unsupported.Error()})
	case errors.As(err, &rpc) && rpc.Code == rpcInvalidParams:
		// The agent refused the input itself (a bad scope, an unknown
		// provider), which is the caller's mistake, not a gateway fault.
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": rpc.Message})
	default:
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
	}
}

// decodeJSON reads a size-limited JSON body into v: oversize bodies
// and trailing data after the first value are rejected. Returns false
// (and writes 400) on failure.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err := dec.Decode(v); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body: " + err.Error()})
		return false
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "body must contain a single JSON value"})
		return false
	}
	return true
}

// decodeStrictJSON is decodeJSON for a body whose every field is known: an
// unknown field is a typo, and dropping it silently is worse than refusing it.
func decodeStrictJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body: " + err.Error()})
		return false
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "body must contain a single JSON value"})
		return false
	}
	return true
}

// config exposes read-only bridge configuration needed by the SPA.
func (s *Server) config(w http.ResponseWriter, r *http.Request) {
	if s.fleet == nil {
		writeJSON(w, http.StatusOK, map[string]string{"cwdRoot": s.reg.RootCwd})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"projects": s.fleet.ProjectStatus()})
}

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.projectsWithFactoryIDs())
}

// projectsWithFactoryIDs is the project list with each entry's derived ids
// attached: its stable factory project ID (what a grant is keyed by and what
// an MCP client may name) and the registered repo its work comes from (what
// `GET /api/repos/{id}/issues` is keyed by). Every other field is exactly
// what the fleet reported.
func (s *Server) projectsWithFactoryIDs() []contract.ProjectStatus {
	statuses := s.fleet.ProjectStatus()
	for i := range statuses {
		if id, ok := s.fleet.ws.ProjectID(statuses[i].Root); ok {
			statuses[i].ID = id
			statuses[i].MCPProjectID = id
		}
		statuses[i].RepoID = s.fleet.projectRepoID(statuses[i].Root)
	}
	return statuses
}

func (s *Server) addProject(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Root string `json:"root"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := ValidateProjectRoot(body.Root); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := projectAddRefusal(body.Root); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.fleet.ws.AddProject(body.Root); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.projectListsChanged()
	s.fleet.emit(contract.ProjectAddedDelta{Kind: contract.DeltaProjectAdded, Project: body.Root})
	writeJSON(w, http.StatusOK, s.fleet.ProjectStatus())
}

// projectAddRefusal reports why root cannot become a project, or nil when it
// can. Marshal runs a project from the top of a git checkout, so a plain
// directory is refused when it is added rather than offered by the composer
// and failing at its first spawn. Removal is deliberately not gated: a root
// registered before this rule existed must still be removable.
func projectAddRefusal(root string) error {
	if isGitProjectRoot(root) {
		return nil
	}
	return fmt.Errorf("project root %q is not a git repository: Marshal runs projects from the top of a git checkout", root)
}

func (s *Server) removeProject(w http.ResponseWriter, r *http.Request) {
	var body contract.RemoveProjectRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Root == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "root is required"})
		return
	}
	// The removal runs on the spelling the project was registered with, so
	// the analysis, the stop and the removal itself all match the same root.
	root := s.listedProjectRoot(body.Root)
	// The removal is worked out before anything is stopped: unfinished work
	// blocks it and changes nothing (remove-project R3), and the offered
	// repositories are the ones this removal may disconnect (R9).
	removal, err := s.projectRemovalFor(root)
	if err != nil {
		writeErr(w, err)
		return
	}
	if len(removal.OpenItems) > 0 {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   fmt.Sprintf("%d unfinished work item(s) block removing the project", len(removal.OpenItems)),
			"code":    "open_work",
			"removal": removal,
		})
		return
	}
	if err := s.fleet.StopProject(root); err != nil {
		writeErr(w, err)
		return
	}
	for _, a := range s.fleet.ws.Agents() {
		if a.Project == root {
			s.fleet.dropGate(a.ID)
		}
	}
	// Removal drops the project's identity and every grant naming it in one
	// save, so it takes the policy lock: an authorization either sees the
	// project or does not, and never sees it after its grants are gone.
	if err := s.factoryAuth.withPolicy(func() error { return s.fleet.ws.RemoveProject(root) }); err != nil {
		writeErr(w, err)
		return
	}
	if body.Disconnect {
		s.projectDisconnectAfterRemoval(removal)
	}
	s.projectListsChanged()
	s.fleet.emit(contract.ProjectRemovedDelta{Kind: contract.DeltaProjectRemoved, Project: root})
	writeJSON(w, http.StatusOK, s.fleet.ProjectStatus())
}

func (s *Server) listAgents(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.fleet.Snapshot())
}

// inbox answers the fleet's inbox: the four agent groups and the needs-you
// queue, computed fresh on every request (P5 F2). A bridge built over a
// registry rather than a fleet has no inbox, so the route answers exactly
// what the mux answers for a path it does not know.
func (s *Server) inbox(w http.ResponseWriter, r *http.Request) {
	if s.fleet == nil {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, http.StatusOK, s.fleet.Inbox())
}

// ValidateProjectRoot checks that root is an absolute path under one of the
// bridge's trusted roots. It is exported for CLI startup validation.
func ValidateProjectRoot(root string) error {
	if !filepath.IsAbs(root) {
		return fmt.Errorf("project root %q must be an absolute path", root)
	}
	resolved := resolveProjectRoot(root)
	bases := []string{}
	if home, err := os.UserHomeDir(); err == nil {
		if p, err := filepath.EvalSymlinks(home); err == nil {
			bases = append(bases, p)
		}
	}
	tmp := os.Getenv("TMPDIR")
	if tmp == "" {
		tmp = "/tmp"
	}
	if p, err := filepath.EvalSymlinks(tmp); err == nil {
		bases = append(bases, p)
	}
	if wd, err := os.Getwd(); err == nil {
		// A service manager can start the bridge in "/", where the working
		// directory is the filesystem root. Trusting it would make every
		// absolute path a "trusted root", silently disabling this allowlist;
		// the root itself is never a project, so it is not a base.
		if wd != string(filepath.Separator) && filepath.Dir(wd) != wd {
			if p, err := filepath.EvalSymlinks(wd); err == nil {
				bases = append(bases, p)
			}
		}
	}
	for _, base := range bases {
		rel, err := filepath.Rel(base, resolved)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil
		}
	}
	return fmt.Errorf("project root %q is outside the trusted-roots allow-list (your home directory, %s, or the bridge's working directory)", root, tmp)
}

// resolveProjectRoot answers the real path of root, resolving the nearest
// existing ancestor when root itself is not there yet. A blank project and a
// clone both name a folder that does not exist when the request arrives, and
// the bases they are checked against are resolved: comparing an unresolved
// candidate against a resolved base refuses a new project under any symlinked
// base — macOS /tmp is /private/tmp, TMPDIR usually sits under the symlinked
// /var, and a home directory can be a symlink of its own.
//
// The components below the ancestor are cleaned before they are rejoined, so a
// candidate written as <base>/missing/../../elsewhere is resolved as the path
// it lexically is and the allowlist decides there; a ".." that survives the
// cleaning is never rejoined. If no ancestor resolves at all, the cleaned path
// is answered as it was written, which can only refuse (never widen) the
// allowlist.
func resolveProjectRoot(root string) string {
	cleaned := filepath.Clean(root)
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return resolved
	}
	dir, remainder := cleaned, ""
	for {
		parent := filepath.Dir(dir)
		if parent == dir {
			// Reached the filesystem root without finding anything that
			// resolves; keep the path as it was written.
			return cleaned
		}
		remainder = filepath.Join(filepath.Base(dir), remainder)
		dir = parent
		resolved, err := filepath.EvalSymlinks(dir)
		if err != nil {
			continue
		}
		return filepath.Join(resolved, remainder)
	}
}

func (s *Server) spawnAgent(w http.ResponseWriter, r *http.Request) {
	var body contract.SpawnRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := ValidateProjectRoot(body.Project); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if !validSpawnRequestID(body.RequestID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "requestId must be 1-128 printable characters with no spaces or control characters",
			"code":  "invalid_request_id",
		})
		return
	}
	// A planning thread is a start with plan: it asks for a plan and changes
	// nothing until the person says so (external-agents plan 5). Its refusals
	// are answered before any default is merged in, so an explicit mode is the
	// person's own and never the project's.
	if body.Plan {
		if strings.TrimSpace(body.Prompt) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "A plan needs something to plan."})
			return
		}
		if body.Mode != "" && !strings.EqualFold(strings.TrimSpace(body.Mode), "ask") {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "A planning thread starts in Ask."})
			return
		}
	}
	// A request that leaves a field out takes the project's default.
	defaults := s.fleet.ws.ProjectSettingsFor(body.Project)
	isolated := defaults.Isolated != nil && *defaults.Isolated
	if body.Isolated != nil {
		isolated = *body.Isolated
	}
	if body.Mode == "" {
		body.Mode = defaults.Mode
	}
	if body.Auto == nil {
		body.Auto = defaults.Auto
	}
	if body.Plan {
		// A plan starts in Ask with Auto off whatever the project's defaults
		// are, and in its own worktree when the project can have one. The
		// request settles isolation only when it names one.
		body.Mode, body.Auto = "ask", boolPtr(false)
		if body.Isolated == nil {
			isolated = isolationSupport(body.Project) == "available"
		}
	}
	if len(body.Routing) == 0 || string(body.Routing) == "null" {
		body.Routing = defaults.Routing
	}
	if body.Workspace == "" {
		body.Workspace = defaults.Workspace
	}
	body.Agent = spawnAgentChoice(body.Agent, defaults.Agent)
	// Agent options belong to an external agent's session only: Marshal's own
	// agent has none, so naming them for it is the caller's mistake.
	if len(body.AgentOptions) > 0 && (body.Agent == "" || body.Agent == contract.MarshalAgent) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "agentOptions is only for a start on an external agent"})
		return
	}
	// The agent is checked before the claim, so a refusal claims nothing: the
	// same request id starts the agent once the permission it was missing is
	// given. A replay of a request that already claimed an agent resolves
	// without the check, because the agent it started exists whatever the
	// permission says now.
	agentTitle := ""
	if _, claimed := s.fleet.ws.SpawnClaim(spawnRequestScope(OriginUI, body.Project), body.RequestID); body.RequestID == "" || !claimed {
		title, err := s.fleet.checkSpawnAgent(r.Context(), body.Project, body.Agent, body.Workspace)
		if err != nil {
			writeErr(w, err)
			return
		}
		// The first prompt is a message on that account like any later one, so
		// its owner is asked here too (T8). A start with no prompt sends nothing.
		if strings.TrimSpace(body.Prompt) != "" {
			if err := s.fleet.checkAccountOwner(r.Context(), body.Agent, requestActor(r.Context())); err != nil {
				writeErr(w, err)
				return
			}
		}
		agentTitle = title
	}
	// The claim is taken before the spawn has any side effect, so a retried
	// first send resolves to the agent the original request started instead of
	// starting a second one (agent-first Studio, task 3). A request with no
	// ID takes the path every caller had before it.
	id, deliver, err := s.fleet.SpawnClaimed(r.Context(), body.Project, SpawnOptions{
		Name: body.Name, Mode: body.Mode, Auto: body.Auto, Verify: body.Verify, Isolated: isolated, Branch: body.Branch, BaseRef: body.BaseRef,
		Routing: body.Routing, Workspace: body.Workspace, Prompt: body.Prompt, Planning: body.Plan,
		Agent: body.Agent, AgentTitle: agentTitle, AgentOptions: body.AgentOptions,
	}, body.RequestID)
	if id == "" {
		writeErr(w, err)
		return
	}
	if deliver && body.Prompt != "" {
		// The agent is titled by what the person typed; a planning thread is
		// asked for a plan.
		first := body.Prompt
		if body.Plan {
			first = planningPrompt(body.Prompt)
		}
		if rt, e := s.fleet.RuntimeForSession(id); e == nil {
			go func() {
				if e := rt.reg.Prompt(context.Background(), rt.sessionID, first); e != nil {
					slog.Default().Warn("webbridge: first prompt failed", "agent", id, "err", e)
				}
			}()
		}
	}
	resp := contract.SpawnResult{AgentID: id}
	if err != nil {
		resp.Warning = err.Error()
	}
	writeJSON(w, http.StatusCreated, resp)
}

// validSpawnRequestID bounds a caller's idempotency key. It is stored, echoed
// in refusals and compared, so it is printable, space-free and short enough
// that a hostile caller cannot use it to grow the store without limit. It is
// otherwise opaque: the bridge never parses it.
func validSpawnRequestID(id string) bool {
	if id == "" {
		return true
	}
	if len(id) > 128 {
		return false
	}
	for _, c := range id {
		if c <= ' ' || c > '~' {
			return false
		}
	}
	return true
}

func (s *Server) agentDiff(w http.ResponseWriter, r *http.Request) {
	raw, err := s.fleet.Diff(r.Context(), r.PathValue("id"), r.URL.Query().Get("path"))
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (s *Server) agentFiles(w http.ResponseWriter, r *http.Request) {
	raw, err := s.fleet.Files(r.Context(), r.PathValue("id"), r.URL.Query().Get("path"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeRaw(w, raw)
}

func (s *Server) agentFile(w http.ResponseWriter, r *http.Request) {
	raw, err := s.fleet.File(r.Context(), r.PathValue("id"), r.URL.Query().Get("path"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeRaw(w, raw)
}

func (s *Server) agentCommitDraft(w http.ResponseWriter, r *http.Request) {
	raw, err := s.fleet.CommitDraft(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeRaw(w, raw)
}

// agentVerify runs the verify gate now and returns the stored record.
func (s *Server) agentVerify(w http.ResponseWriter, r *http.Request) {
	rec, err := s.fleet.RunGate(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

// agentGate returns the stored verify record, or 204 when none has run.
func (s *Server) agentGate(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.fleet.Gate(r.PathValue("id"))
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

// holdAgent sets the person's hold on one agent (agent control, decision 6).
//
// The hold lives beside each terminal's, and the combined answer is what the
// agent is sent: a person's hold is not released by a terminal that stops
// typing, and a terminal's is not released by a person who resumes. An agent
// whose session has no session/hold answers 501 with the sentence its screen
// shows.
func (s *Server) holdAgent(w http.ResponseWriter, r *http.Request) {
	var body contract.HoldRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	if s.fleet == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{
			"error": "This agent cannot be held.",
		})
		return
	}
	held, by, err := s.fleet.SetPersonHold(s.fleet.agentIDOf(r.PathValue("id")), body.On)
	if err != nil {
		var unsupported ErrUnsupported
		if errors.As(err, &unsupported) {
			writeJSON(w, http.StatusNotImplemented, map[string]string{
				"error": "This agent cannot be held.",
			})
			return
		}
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"held": held, "by": by})
}

func (s *Server) agentMerge(w http.ResponseWriter, r *http.Request) {
	var body contract.MergeRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	raw, err := s.fleet.Merge(r.Context(), r.PathValue("id"), body.CommitMessage)
	if err != nil {
		writeErr(w, err)
		return
	}
	// A refusal carries a reason and merged:false. Map it to 409 so the UI
	// branches on a code rather than parsing prose.
	var probe struct {
		Merged bool   `json:"merged"`
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal(raw, &probe)
	status := http.StatusOK
	if !probe.Merged && probe.Reason != "" {
		status = http.StatusConflict
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func (s *Server) agentDiscard(w http.ResponseWriter, r *http.Request) {
	if err := s.fleet.Discard(r.Context(), r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, contract.ActionStatus{Status: "discarded"})
}

// agentPause and agentResume are the operator's explicit lifecycle control
// over a retained record: the action plan 1.3's agent view advertises, which
// nothing could send until now.
//
// They call Fleet.Pause and Fleet.Resume — the same lifecycle the fleet's own
// recovery uses, never a second implementation — and answer the agent exactly
// as GET /api/agents reports it, so a client replaces its row instead of
// guessing what the action did. The lifecycle's own write already persisted
// the operator's intent, so a 202 means the intent is on disk and the runtime
// follows it.
//
// The status codes are the honest ones: 202 accepted, 409 when the action does
// not apply to this agent's state (in the bridge's own words, nothing
// written), 404 for an unknown agent, and 503 with a Retry-After while the
// agent's start-up recovery is still driving it.
func (s *Server) agentPause(w http.ResponseWriter, r *http.Request) {
	s.agentLifecycle(w, r, true)
}

func (s *Server) agentResume(w http.ResponseWriter, r *http.Request) {
	s.agentLifecycle(w, r, false)
}

// agentLifecycle applies one explicit pause or resume and answers the agent's
// row. The two routes differ only in which lifecycle operation they ask for:
// the answers, the refusals and the retryable conflict are the same, because
// they are the same operation on one record.
func (s *Server) agentLifecycle(w http.ResponseWriter, r *http.Request, pause bool) {
	id := r.PathValue("id")
	if err := s.fleet.lifecycleConflict(id, pause); err != nil {
		writeErr(w, err)
		return
	}
	var err error
	if pause {
		err = s.fleet.Pause(id)
	} else {
		err = s.fleet.Resume(r.Context(), id)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	status, ok := s.fleet.AgentStatusOf(id)
	if !ok {
		// Retired between the action and the read: the action applied, and the
		// record it applied to is gone. The fleet's own answer for a record it
		// does not hold is the honest one.
		writeErr(w, fmt.Errorf("%w: agent %s", ErrUnknownAgent, id))
		return
	}
	writeJSON(w, http.StatusAccepted, status)
}

func (s *Server) agentExit(w http.ResponseWriter, r *http.Request) {
	var body contract.ExitRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	res, err := s.fleet.Exit(r.Context(), r.PathValue("id"), ExitOptions{
		CommitMessage: body.CommitMessage,
		Override:      body.Override,
		NoPR:          body.NoPR,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) agentPatch(w http.ResponseWriter, r *http.Request) {
	patch, err := s.fleet.Patch(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/x-patch")
	w.Header().Set("Content-Disposition", `attachment; filename="marshal-`+r.PathValue("id")+`.patch"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(patch)
}

func (s *Server) serveEvents(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("stream") == "fleet" {
		s.fleet.FleetLog().ServeSSEKey(w, r, fleetStreamKey)
		return
	}
	id := r.URL.Query().Get("sessionId")
	if id == "" {
		http.Error(w, "bridge: sessionId or stream=fleet is required", http.StatusBadRequest)
		return
	}
	log, err := s.fleet.LogForSession(id)
	if err != nil {
		writeErr(w, err)
		return
	}
	// The stream is keyed by the session the id resolves to, as every other
	// per-session route addresses it: an agent id and its ACP session id name
	// one session, and events are appended under the latter, so a subscriber
	// that named the agent would otherwise sit on an empty key forever while
	// its session's stack, roster and asks all answered.
	key := id
	if rs, err := s.fleet.ResolveSession(id); err == nil {
		key = rs.SessionID
	}
	log.ServeSSEKey(w, r, key)
}

// registryForSession resolves an id to the owning Registry, its event log, and
// the ACP session id to address registry calls with. A fleet resolves it
// through ResolveSession, the one rule, so every per-session route — an
// agent's session and a terminal's client session on its project child alike —
// reaches the same runtime (P7 D2). In the non-fleet path the id is already the
// session id.
func (s *Server) registryForSession(id string) (*Registry, *EventLog, string, error) {
	if s.fleet != nil {
		rs, err := s.fleet.ResolveSession(id)
		if err != nil {
			return nil, nil, "", err
		}
		return rs.Reg, rs.Log, rs.SessionID, nil
	}
	return s.reg, s.log, id, nil
}

func (s *Server) registryForRoot(root string) (*Registry, *EventLog, error) {
	if s.fleet != nil {
		rt, err := s.fleet.runtimeForRoot(root)
		if err != nil {
			return nil, nil, err
		}
		return rt.reg, rt.log, nil
	}
	return s.reg, s.log, nil
}

func (s *Server) listSessions(w http.ResponseWriter, r *http.Request) {
	cwd := r.URL.Query().Get("cwd")
	if cwd == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "cwd query parameter is required"})
		return
	}
	params := map[string]string{"cwd": cwd}
	if cursor := r.URL.Query().Get("cursor"); cursor != "" {
		params["cursor"] = cursor
	}
	var reg *Registry
	var child *Child
	if s.fleet != nil {
		rt, err := s.fleet.runtimeForRoot(cwd)
		if err != nil {
			// No live agent is rooted at this project. That is the common
			// case for a project the bridge manages but has not used yet,
			// and the Sessions panel lists every project from
			// /api/projects, so fall back to the control agent's own
			// session for the root rather than failing the request.
			if !errors.Is(err, ErrUnknownProject) {
				writeErr(w, err)
				return
			}
			// The control child is asked directly. Building a Registry
			// over it would install that Registry's hooks on a child the
			// bridge already owns.
			child, err = s.fleet.controlChild(r.Context())
			if err != nil {
				writeErr(w, err)
				return
			}
		} else {
			agentCwd, err := rt.agentPath(cwd)
			if err != nil {
				writeErr(w, err)
				return
			}
			params["cwd"] = string(agentCwd)
			reg = rt.reg
		}
	} else {
		reg = s.reg
	}
	if child == nil {
		child = reg.child
	}
	res, err := child.Request(r.Context(), "session/list", params)
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(res)
}

// newSession creates (or resumes) a session via Registry.New.
func (s *Server) newSession(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Cwd       string `json:"cwd"`
		SessionID string `json:"sessionId"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Cwd == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "cwd is required"})
		return
	}
	var id string
	var err error
	if s.fleet != nil {
		// This is a spawn origin like any other, so it takes the project's
		// starting tuple: without it a session created here fell back to the
		// engine default and silently ignored the project's choice.
		defaults := s.fleet.ws.ProjectSettingsFor(body.Cwd)
		id, err = s.fleet.Spawn(r.Context(), body.Cwd, SpawnOptions{Mode: defaults.Mode, Auto: defaults.Auto})
	} else {
		id, err = s.reg.New(r.Context(), AgentPath(body.Cwd), body.SessionID)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"sessionId": id})
}

// loadSession attaches to an existing session and returns the retained
// event tail so the SPA can render current state without an SSE
// reconnect. The registry tracks the session under the bridge's
// configured root cwd. A session the child no longer knows surfaces as
// the child's error (502), not 404 — the bridge cannot distinguish a
// child-side "session not found" from a transport failure.
func (s *Server) loadSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Cwd string `json:"cwd"`
	}
	if r.ContentLength != 0 {
		if !decodeJSON(w, r, &body) {
			return
		}
	}
	var reg *Registry
	var log *EventLog
	var sessionID string
	cwd := body.Cwd
	var agentCwd AgentPath
	if s.fleet != nil {
		rs, err := s.fleet.OpenSession(r.Context(), id)
		if err != nil {
			writeErr(w, err)
			return
		}
		reg, log, sessionID = rs.Reg, rs.Log, rs.SessionID
		if rs.Agent == nil {
			// A project session is already open on its child's runtime, and
			// followed there: there is nothing for session/load to do, and the
			// log's tail is the answer the SPA gets (decision 5).
			events := log.Tail(sessionID)
			if events == nil {
				events = []Event{}
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"sessionId": sessionID,
				"events":    events,
			})
			return
		}
		agentCwd, err = rs.Agent.agentPath(cwd)
		if err != nil {
			writeErr(w, err)
			return
		}
	} else {
		if cwd == "" {
			cwd = s.reg.RootCwd
		}
		reg, log, sessionID = s.reg, s.log, id
		agentCwd = AgentPath(cwd)
	}
	if cwd == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "cwd is required (body or configured root)"})
		return
	}
	if err := reg.Load(r.Context(), agentCwd, sessionID); err != nil {
		writeErr(w, err)
		return
	}
	events := log.Tail(sessionID)
	if events == nil {
		events = []Event{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sessionId": sessionID,
		"events":    events,
	})
}

// deleteSession removes the session record.
func (s *Server) deleteSession(w http.ResponseWriter, r *http.Request) {
	reg, _, sessionID, err := s.registryForSession(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := reg.Delete(r.Context(), sessionID); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// prompt starts a turn. Registry.Prompt blocks until the turn
// completes, so it runs on its own goroutine; the HTTP round trip only
// confirms the turn was accepted. Turn output arrives over SSE, and
// the bridge-side turn_end event carries the terminal status.
//
// A caller may name a request ID, and then the send is admitted under it
// before it is acknowledged or dispatched (receipts.go): a retry resolves the
// send that was already made instead of starting a second turn, and two
// callers racing one idle session produce one accepted send. A caller that
// names none is answered exactly as it was before receipts existed.
func (s *Server) prompt(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	reg, _, sessionID, err := s.registryForSession(id)
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := s.checkSessionOwner(r.Context(), id, requestActor(r.Context())); err != nil {
		writeErr(w, err)
		return
	}
	if s.fleet != nil {
		if err := s.fleet.budgetGate(s.fleet.agentIDOf(id)); err != nil {
			writeErr(w, err)
			return
		}
	}
	info, ok := reg.lookup(sessionID)
	if !ok {
		writeErr(w, ErrUnknownSession)
		return
	}
	// The body is read once, before the busy answer is decided: a caller that
	// names a request ID may be retrying a send the bridge already holds, and
	// that is answered from its receipt rather than refused as a second turn.
	// A prompt carries attachments, so it is read with the prompt route's own
	// larger bound rather than the bridge's default one.
	raw, readErr := readBoundedBodyLimit(r, maxPromptBodyBytes)
	var body contract.PromptRequest
	var decodeErr error
	if readErr == nil {
		decodeErr = decodeInto(raw, &body)
	} else {
		decodeErr = readErr
	}
	if decodeErr != nil || body.RequestID == "" {
		// The path every caller had before receipts: the busy conflict is
		// decided before the body is judged, then the text.
		if info.Busy {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "turn already in flight"})
			return
		}
		if decodeErr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body: " + decodeErr.Error()})
			return
		}
		if body.Text == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "text is required"})
			return
		}
		// A mentioned file with no representation inside the session's
		// directory is refused before anything is sent, rather than starting a
		// turn that fails after the caller was told it had begun.
		if err := reg.CheckPrompt(sessionID, body); err != nil {
			writeErr(w, err)
			return
		}
		req := body
		// No receipt carries this send, so the watcher is told the person's
		// word here (D7): a prompt that names no request id is a person's
		// message all the same, and the watcher's own sends always name one.
		s.marshalWatchPersonSpoke(sessionID, "")
		go func() {
			if _, err := reg.PromptRequest(context.Background(), sessionID, req); err != nil {
				slog.Default().Warn("webbridge: prompt turn failed", "session", sessionID, "err", err)
			}
		}()
		writeJSON(w, http.StatusAccepted, map[string]string{"status": "started"})
		return
	}
	if body.Text == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "text is required"})
		return
	}
	if err := reg.CheckPrompt(sessionID, body); err != nil {
		writeErr(w, err)
		return
	}
	admission, err := s.admitPrompt(reg, sessionID, body, requestActor(r.Context()))
	if err != nil {
		writeSendRefusal(w, err, admission.receipt)
		return
	}
	// The person's own word to this session (D7): it is what the watch's
	// quiet rule waits for before it speaks. The watcher's own sends never
	// pass through here, so this hook sees people only.
	if admission.dispatch != nil && !admission.replay {
		s.marshalWatchPersonSpoke(sessionID, body.RequestID)
	}
	// Factory watch keeps its answer to the person's message, so the box shows
	// it without reading the transcript.
	admission.dispatch = s.marshalReplyDispatch(reg, sessionID, body.RequestID, admission.dispatch)
	// A turn blocks until it ends, so the acknowledgement is the admission and
	// the dispatch runs on its own goroutine.
	s.answerSend(w, admission, contract.SendOperationPrompt, true)
}

// sessionCommands serves GET /api/sessions/{id}/commands: the commands a
// client may offer for this session, relayed from the agent with the ones only
// a terminal can run left out (Registry.Commands).
func (s *Server) sessionCommands(w http.ResponseWriter, r *http.Request) {
	reg, _, sessionID, err := s.registryForSession(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	list, err := reg.Commands(r.Context(), sessionID)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// sessionCommandRun serves POST /api/sessions/{id}/commands/{name}: it runs one
// command with the words that followed its name and answers what it produced —
// text, or a panel of rows.
//
// The agent refuses a command while a turn is in flight, which is a 409 with
// the instruction to wait: a client shows that under the composer instead of
// calling the command broken.
func (s *Server) sessionCommandRun(w http.ResponseWriter, r *http.Request) {
	reg, _, sessionID, err := s.registryForSession(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := s.checkSessionOwner(r.Context(), r.PathValue("id"), requestActor(r.Context())); err != nil {
		writeErr(w, err)
		return
	}
	var body contract.CommandRun
	// An empty body is a command with no arguments, which most take.
	if raw, readErr := readBoundedBody(r); readErr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body: " + readErr.Error()})
		return
	} else if len(bytes.TrimSpace(raw)) > 0 {
		if err := decodeInto(raw, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body: " + err.Error()})
			return
		}
	}
	result, err := reg.RunCommand(r.Context(), sessionID, r.PathValue("name"), body.Args)
	if errors.Is(err, ErrCommandBusy) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": commandBusyMessage})
		return
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// cancel interrupts the in-flight turn.
func (s *Server) cancel(w http.ResponseWriter, r *http.Request) {
	reg, _, sessionID, err := s.registryForSession(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := reg.Cancel(r.Context(), sessionID); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "cancelled"})
}

// steer redirects the in-flight turn.
//
// A steer that names a request ID is admitted under it (receipts.go) and
// applied once, so a retry after a lost answer resolves the steer already made
// rather than queuing it twice. A steer claims no turn, which is why it is
// never refused as one: the runtime's own answer decides whether it was
// applied. A steer that names no ID keeps its previous behaviour exactly.
func (s *Server) steer(w http.ResponseWriter, r *http.Request) {
	var body contract.SteerRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Text == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "text is required"})
		return
	}
	reg, _, sessionID, err := s.registryForSession(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := s.checkSessionOwner(r.Context(), r.PathValue("id"), requestActor(r.Context())); err != nil {
		writeErr(w, err)
		return
	}
	if body.RequestID == "" {
		if err := reg.Steer(r.Context(), sessionID, body.Text); err != nil {
			writeErr(w, err)
			return
		}
		s.marshalWatchPersonSpoke(sessionID, body.RequestID)
		writeJSON(w, http.StatusOK, map[string]string{"status": "steered"})
		return
	}
	admission, err := s.admitSteer(reg, sessionID, body, requestActor(r.Context()))
	if err != nil {
		writeSendRefusal(w, err, admission.receipt)
		return
	}
	// The person's own word, as the prompt's hook records it (D7).
	if admission.dispatch != nil && !admission.replay {
		s.marshalWatchPersonSpoke(sessionID, body.RequestID)
	}
	// The queued steer answers when the instruction is enqueued, so the
	// acknowledgement waits for the record: the caller learns whether it was
	// applied, and not only that it was heard.
	s.answerSend(w, admission, contract.SendOperationSteer, false)
}

// The child-control outcomes writeSubagentErr separates, as the response
// body's "code". A caller must be able to tell them apart without parsing a
// sentence: a conflict is a request ID the session already used for something
// else, an unsupported backend registers no such control, an unknown delivery
// names no live child of this session, and a lost connection left the outcome
// unknown — the one case where a retry must carry the same request ID.
const (
	subagentCodeInvalid         = "invalid"
	subagentCodeUnknownSession  = "unknown_session"
	subagentCodeUnknownDelivery = "unknown_delivery"
	subagentCodeConflict        = "conflict"
	subagentCodeRefused         = "refused"
	subagentCodeUnsupported     = "unsupported"
	subagentCodeConnectionLost  = "connection_lost"
)

// rpcServerError is JSON-RPC's server-error code. ACP sends it for a session's
// own refusal, and the bridge may not import internal/acp, so the code is a
// literal here beside method-not-found and invalid-params.
const rpcServerError = -32000

// subagentIDPath reads the route's child ID. A child ID is an int64 on the
// wire and session-local; anything else is the caller's mistake and must not
// reach the agent, where 0 names no child and would answer "unknown" to a typo.
func subagentIDPath(w http.ResponseWriter, r *http.Request) (int64, bool) {
	raw := r.PathValue("subagentId")
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "subagentId must be a positive integer: " + raw,
			"code":  subagentCodeInvalid,
		})
		return 0, false
	}
	return id, true
}

// steerSubagent forwards one user instruction to one live child of the named
// session (session/subagent_steer).
//
// The session is resolved first, which is the authorization step: a child ID
// is session-local, so two sessions that both hold child 1 each reach only
// their own. The route owns the session and child IDs and the body names only
// the request and its text, so a caller cannot address another session's child
// through either field.
//
// The bridge keeps no receipt of its own: the session deduplicates by request
// ID, so a retry after a lost reply is answered from its receipt instead of
// being enqueued twice. Accepted is not consumed, and nothing here upgrades
// one into the other.
func (s *Server) steerSubagent(w http.ResponseWriter, r *http.Request) {
	subagentID, ok := subagentIDPath(w, r)
	if !ok {
		return
	}
	var body contract.SubagentSteerRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.RequestID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "requestId is required", "code": subagentCodeInvalid})
		return
	}
	if strings.TrimSpace(body.Message) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "message is required", "code": subagentCodeInvalid})
		return
	}
	reg, _, sessionID, err := s.registryForSession(r.PathValue("id"))
	if err != nil {
		writeSubagentErr(w, err, "subagent_steer")
		return
	}
	if err := s.checkSessionOwner(r.Context(), r.PathValue("id"), requestActor(r.Context())); err != nil {
		writeErr(w, err)
		return
	}
	res, err := reg.call(r.Context(), sessionID, "session/subagent_steer", "subagent_steer", map[string]any{
		"subagentId": subagentID,
		"requestId":  body.RequestID,
		"message":    body.Message,
	})
	if err != nil {
		writeSubagentErr(w, err, "subagent_steer")
		return
	}
	var out struct {
		RequestID string `json:"requestId"`
		Status    string `json:"status"`
	}
	if err := json.Unmarshal(res, &out); err != nil || out.RequestID == "" || out.Status == "" {
		// The call ended without an acceptance. Whether the child's queue took
		// the instruction is unknown, so this is a lost reply, not a success.
		writeJSON(w, http.StatusBadGateway, map[string]string{
			"error": "bridge: session/subagent_steer returned no acceptance",
			"code":  subagentCodeConnectionLost,
		})
		return
	}
	writeJSON(w, http.StatusOK, contract.SubagentSteerResult{RequestID: body.RequestID, Status: out.Status})
}

// cancelSubagent asks one live child of the named session to stop through the
// existing session/subagent_cancel control: a second route, never a second
// cancellation mechanism. Cancelled is the acknowledgement — the child's
// terminal state arrives as its own completion, so a caller must not read this
// as "stopped".
func (s *Server) cancelSubagent(w http.ResponseWriter, r *http.Request) {
	subagentID, ok := subagentIDPath(w, r)
	if !ok {
		return
	}
	reg, _, sessionID, err := s.registryForSession(r.PathValue("id"))
	if err != nil {
		writeSubagentErr(w, err, "subagent_cancel")
		return
	}
	res, err := reg.call(r.Context(), sessionID, "session/subagent_cancel", "subagent_cancel", map[string]any{
		"subagentId": subagentID,
	})
	if err != nil {
		writeSubagentErr(w, err, "subagent_cancel")
		return
	}
	var out contract.SubagentCancelResult
	if err := json.Unmarshal(res, &out); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{
			"error": "bridge: decode session/subagent_cancel result: " + err.Error(),
			"code":  subagentCodeConnectionLost,
		})
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// writeSubagentErr answers a failed child control with a body whose "code"
// tells the four apart: a conflict (409), an unsupported backend (501), an
// unknown delivery (404) and a lost connection (502). An unknown session is
// 404 before any control is attempted.
func writeSubagentErr(w http.ResponseWriter, err error, feature string) {
	var rpc *rpcError
	var unsupported ErrUnsupported
	switch {
	case errors.Is(err, ErrUnknownSession), errors.Is(err, ErrUnknownAgent):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error(), "code": subagentCodeUnknownSession})
	case errors.As(err, &unsupported):
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": unsupported.Error(), "code": subagentCodeUnsupported})
	case errors.As(err, &rpc) && rpc.Code == rpcInvalidParams:
		// The session refused the input itself.
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": rpc.Message, "code": subagentCodeInvalid})
	case errors.As(err, &rpc) && rpc.Code == rpcServerError:
		// The session refused the request; its sentence says which refusal.
		code := subagentRefusalCode(rpc.Message)
		if code == subagentCodeUnknownDelivery {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": rpc.Message, "code": code})
			return
		}
		writeJSON(w, http.StatusConflict, map[string]string{"error": rpc.Message, "code": code})
	default:
		// No reply at all: the child stopped, the write failed, or the call was
		// cancelled. The request may have been accepted before the connection
		// went, so the outcome is unknown and a retry must reuse its ID.
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error(), "code": subagentCodeConnectionLost})
	}
}

// subagentRefusalCode reads which refusal a session's sentence is. web/ is
// standard library only, so the bridge may not import the session's error
// values or a typed code: the sentences internal/app/session/subagents.go
// writes are the seam, and http_test.go pins each one. A sentence it does not
// recognise stays "refused" rather than being guessed into a conflict a client
// would act on.
func subagentRefusalCode(message string) string {
	switch {
	case strings.Contains(message, "was already used"):
		return subagentCodeConflict
	case strings.Contains(message, "unknown subagent"),
		strings.Contains(message, "has no live session"),
		strings.Contains(message, "no longer running"):
		return subagentCodeUnknownDelivery
	default:
		return subagentCodeRefused
	}
}

// setMode switches the session's permission mode. It is the legacy
// single-field ingress for PATCH /api/sessions/{id}/access: the mode is
// forwarded as an atomic patch and the full committed state is returned.
// New clients use the access routes and never need a dummy mode.
func (s *Server) setMode(w http.ResponseWriter, r *http.Request) {
	var body contract.ModeRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Mode == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "mode is required"})
		return
	}
	reg, _, sessionID, err := s.registryForSession(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	st, err := reg.SetAccess(r.Context(), sessionID, AccessPatch{Mode: &body.Mode})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// factoryWorkItemSession reports whether id names a session a factory work
// item decides the model of: a worker's own session, by session or agent id.
func (s *Server) factoryWorkItemSession(id string) bool {
	return s.fleet != nil && s.fleet.FactoryWorkItemSession(id)
}

// agentOptions reports the options the session's engine offers
// (session/agent_options): the external agent's model and effort, or Marshal's
// own session model and effort. A factory work item's session answers an empty
// list, since its item decides its model.
func (s *Server) agentOptions(w http.ResponseWriter, r *http.Request) {
	if s.factoryWorkItemSession(r.PathValue("id")) {
		writeJSON(w, http.StatusOK, contract.AgentOptions{Options: []contract.AgentOption{}})
		return
	}
	reg, _, sessionID, err := s.registryForSession(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	out, err := reg.AgentOptions(r.Context(), sessionID)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// setAgentOption chooses one of the session's options
// (session/set_agent_option) and answers the options with the choice made. A
// factory work item's session refuses the change: its item decides the model.
// The effort's "Default" value is the empty string, so only a non-effort option
// needs a non-empty value.
func (s *Server) setAgentOption(w http.ResponseWriter, r *http.Request) {
	if s.factoryWorkItemSession(r.PathValue("id")) {
		writeJSON(w, http.StatusConflict, map[string]string{
			"error": "This session belongs to a work item, which decides its model.",
		})
		return
	}
	var body contract.AgentOptionRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.ID == "" || (body.Value == "" && body.ID != "effort") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id and value are required"})
		return
	}
	reg, _, sessionID, err := s.registryForSession(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	out, err := reg.SetAgentOption(r.Context(), sessionID, body.ID, body.Value)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// getAccess reports the session's committed access state
// (session/access_state). It is the authoritative read a client bootstraps
// from instead of inferring privileges from defaults or a transcript.
func (s *Server) getAccess(w http.ResponseWriter, r *http.Request) {
	reg, _, sessionID, err := s.registryForSession(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	st, err := reg.AccessState(r.Context(), sessionID)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// patchAccess applies one atomic access patch (session/set_mode) and returns
// the full committed state. The body is decoded strictly, so a null, unknown,
// wrong-typed or empty patch is rejected here and never forwarded; the bridge
// validates the wire shape only and grants nothing locally.
func (s *Server) patchAccess(w http.ResponseWriter, r *http.Request) {
	var patch AccessPatch
	if !decodeJSON(w, r, &patch) {
		return
	}
	reg, _, sessionID, err := s.registryForSession(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	st, err := reg.SetAccess(r.Context(), sessionID, patch)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// writeRaw writes an agent result as-is.
func writeRaw(w http.ResponseWriter, result json.RawMessage) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(result)
}

// subagentParam reads the optional ?subagent= query value. A bad value
// writes 400 and returns ok=false.
func subagentParam(w http.ResponseWriter, r *http.Request) (int64, bool) {
	raw := r.URL.Query().Get("subagent")
	if raw == "" {
		return 0, true
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id < 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid subagent"})
		return 0, false
	}
	return id, true
}

// sessionStack proxies the session's current stack snapshot.
func (s *Server) sessionStack(w http.ResponseWriter, r *http.Request) {
	sub, ok := subagentParam(w, r)
	if !ok {
		return
	}
	reg, _, sessionID, err := s.registryForSession(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	result, err := reg.Stack(r.Context(), sessionID, sub)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSONConditional(w, r, result)
}

// sessionRecall proxies the session's literal phrase search over the active
// project's live and archived history. An empty or whitespace-only q answers
// 400 without calling the agent.
func (s *Server) sessionRecall(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "q is required"})
		return
	}
	reg, _, sessionID, err := s.registryForSession(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	result, err := reg.Recall(r.Context(), sessionID, q, r.URL.Query().Get("cursor"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeRaw(w, result)
}

// sessionRecallContext proxies session/recall_context: the matched turn and
// its eligible neighbours, or the next five on one side.
func (s *Server) sessionRecallContext(w http.ResponseWriter, r *http.Request) {
	raw, err := readBoundedBody(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body: " + err.Error()})
		return
	}
	var body contract.RecallContextRequest
	if err := decodeInto(raw, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body: " + err.Error()})
		return
	}
	reg, _, sessionID, err := s.registryForSession(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	result, err := reg.RecallContext(r.Context(), sessionID, raw)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeRaw(w, result)
}

// sessionRecallQuote proxies session/recall_quote: the selected turns appended
// with citations to the client's unsent draft. Quoting never sends a message.
func (s *Server) sessionRecallQuote(w http.ResponseWriter, r *http.Request) {
	raw, err := readBoundedBody(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body: " + err.Error()})
		return
	}
	var body contract.RecallQuoteRequest
	if err := decodeInto(raw, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body: " + err.Error()})
		return
	}
	reg, _, sessionID, err := s.registryForSession(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	result, err := reg.RecallQuote(r.Context(), sessionID, raw)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeRaw(w, result)
}

// agentHooks proxies session/hooks: one session's hook management service.
// The agent is addressed by alias or session id, and every action is answered
// by the owning session; the bridge decodes the body so only the typed
// request crosses to the child. Actions that change the host's hooks or
// consent state are owner actions: the socket always serves them, and a
// network listener serves them only when provisioning enabled the owner action
// (trustOwner, as project trust does).
func (s *Server) agentHooks(w http.ResponseWriter, r *http.Request) {
	raw, err := readBoundedBody(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body: " + err.Error()})
		return
	}
	var body contract.HooksRequest
	if err := decodeInto(raw, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body: " + err.Error()})
		return
	}
	if hooksOwnerAction(body.Action) && !s.hooksOwnerAllowed(r) {
		trustOwnerOff(w)
		return
	}
	reg, _, sessionID, err := s.registryForSession(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	result, err := reg.Hooks(r.Context(), sessionID, body)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeRaw(w, result)
}

// hooksOwnerAction reports whether action changes the host's hook
// configuration or consent state, and so needs the owner.
func hooksOwnerAction(action string) bool {
	switch action {
	case "save", "toggle", "review", "test", "retry":
		return true
	}
	return false
}

// hooksOwnerAllowed reports whether r may perform an owner-sensitive hook
// action: the socket's caller is the owner, and a network listener answers
// only when provisioning enabled the owner action, the same gate project trust
// uses.
func (s *Server) hooksOwnerAllowed(r *http.Request) bool {
	if actor, ok := ActorFrom(r.Context()); ok && actor.Kind == ActorOwner {
		return true
	}
	return s.trustOwner
}

// sessionNode proxies one node's full detail.
func (s *Server) sessionNode(w http.ResponseWriter, r *http.Request) {
	sub, ok := subagentParam(w, r)
	if !ok {
		return
	}
	reg, _, sessionID, err := s.registryForSession(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	result, err := reg.StackNode(r.Context(), sessionID, r.PathValue("nodeId"), sub)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeRaw(w, result)
}

// sessionLastRequest proxies the newest model request.
func (s *Server) sessionLastRequest(w http.ResponseWriter, r *http.Request) {
	reg, _, sessionID, err := s.registryForSession(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	result, err := reg.LastRequest(r.Context(), sessionID)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeRaw(w, result)
}

// sessionRoster proxies the roster of live role bindings, for the Runs
// page's roles legend.
func (s *Server) sessionRoster(w http.ResponseWriter, r *http.Request) {
	reg, _, sessionID, err := s.registryForSession(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	result, err := reg.Roster(r.Context(), sessionID)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeRaw(w, result)
}

// sessionStepDiffs proxies the per-step diffs.
func (s *Server) sessionStepDiffs(w http.ResponseWriter, r *http.Request) {
	reg, _, sessionID, err := s.registryForSession(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	result, err := reg.StepDiffs(r.Context(), sessionID)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeRaw(w, result)
}

// resolvePermission delivers the SPA's decision to a pending
// session/request_permission. The session that issued it is the sessionId
// query parameter: it is part of which request the URL names, not of the
// decision, so the Decision body keeps its shape. A client that omits it (an
// older one) is answered only when the id is unambiguous.
func (s *Server) resolvePermission(w http.ResponseWriter, r *http.Request) {
	var body Decision
	if !decodeJSON(w, r, &body) {
		return
	}
	sessionID := r.URL.Query().Get("sessionId")
	var err error
	if s.fleet != nil {
		err = s.fleet.ResolvePermission(sessionID, r.PathValue("toolCallId"), body)
	} else {
		err = s.reg.ResolvePermission(sessionID, r.PathValue("toolCallId"), body)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "resolved"})
}

// resolveQuestion delivers the SPA's answers to a pending
// session/request_question.
func (s *Server) resolveQuestion(w http.ResponseWriter, r *http.Request) {
	var body Answers
	if !decodeJSON(w, r, &body) {
		return
	}
	sessionID := r.URL.Query().Get("sessionId")
	var err error
	if s.fleet != nil {
		err = s.fleet.ResolveQuestion(sessionID, r.PathValue("questionId"), body)
	} else {
		err = s.reg.ResolveQuestion(sessionID, r.PathValue("questionId"), body)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "resolved"})
}

// listClients returns all registered MCP clients, omitting token hashes.
// The hash has no business reaching the UI — it widens the blast radius
// of any XSS.
func (s *Server) listClients(w http.ResponseWriter, r *http.Request) {
	clients := s.fleet.Clients()
	out := make([]map[string]any, 0, len(clients))
	for _, c := range clients {
		out = append(out, map[string]any{
			"id":            c.ID,
			"name":          c.Name,
			"person":        c.Person,
			"autonomous":    c.Autonomous,
			"maxConcurrent": c.MaxConcurrent,
			"maxPerDay":     c.MaxPerDay,
			"allowedRepos":  c.AllowedRepos,
			"ownerId":       c.OwnerID,
			"createdAt":     c.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// createClient mints a new MCP client token, persists only the hash,
// and returns the plaintext once.
func (s *Server) createClient(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name          string   `json:"name"`
		Person        string   `json:"person"`
		Autonomous    bool     `json:"autonomous"`
		MaxConcurrent int      `json:"maxConcurrent"`
		MaxPerDay     int      `json:"maxPerDay"`
		AllowedRepos  []string `json:"allowedRepos"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.Name) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name is required"})
		return
	}
	plain, hash, err := NewClientToken()
	if err != nil {
		writeErr(w, err)
		return
	}
	c := MCPClient{
		ID:            newAgentID(),
		Name:          body.Name,
		Person:        strings.TrimSpace(body.Person),
		TokenHash:     hash,
		Autonomous:    body.Autonomous,
		MaxConcurrent: body.MaxConcurrent,
		MaxPerDay:     body.MaxPerDay,
		AllowedRepos:  body.AllowedRepos,
		OwnerID:       DefaultOwnerID,
		CreatedAt:     time.Now().UTC(),
	}
	if err := s.fleet.ws.PutClient(c); err != nil {
		writeErr(w, err)
		return
	}
	s.fleet.auditf(AuditEvent{Event: AuditClientCreated, OwnerID: c.OwnerID,
		ClientID: c.ID, Detail: c.Name})
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":         c.ID,
		"name":       c.Name,
		"token":      plain,
		"autonomous": c.Autonomous,
	})
}

// deleteClient removes an MCP client.
func (s *Server) deleteClient(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id is required"})
		return
	}
	// Deleting a client revokes its grants in the same save, and it shares the
	// policy lock with authorization: a mutation either admits under the
	// client that still existed or is denied by its absence.
	if err := s.factoryAuth.withPolicy(func() error { return s.fleet.ws.DeleteClient(id) }); err != nil {
		writeErr(w, err)
		return
	}
	s.fleet.auditf(AuditEvent{Event: AuditClientRevoked, OwnerID: DefaultOwnerID, ClientID: id})
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// listPending returns all pending submissions awaiting confirmation.
func (s *Server) listPending(w http.ResponseWriter, r *http.Request) {
	pending := s.fleet.ws.Pending()
	out := make([]contract.PendingSubmission, 0, len(pending))
	for _, p := range pending {
		out = append(out, pendingSubmission(p))
	}
	writeJSON(w, http.StatusOK, out)
}

// pendingSubmission projects a stored pending spawn onto the wire shape
// GET /api/pending answers. OwnerID is deliberately left unset: today's
// bridge never reports one, and an absent value means the local owner.
func pendingSubmission(p PendingSpawn) contract.PendingSubmission {
	return contract.PendingSubmission{
		ID:        p.ID,
		Origin:    p.Origin,
		ClientID:  p.ClientID,
		Title:     p.Title,
		RepoID:    p.RepoID,
		Ref:       p.Ref,
		Prompt:    p.Prompt,
		Plan:      p.Plan,
		Mode:      p.Mode,
		Auto:      p.Auto,
		CreatedAt: p.CreatedAt,
		ExpiresAt: p.ExpiresAt,
	}
}

// approvePending confirms a submission and starts its agent.
func (s *Server) approvePending(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id is required"})
		return
	}
	// A coordinated assignment's confirmation waits for the assignment's own
	// dispatch lock — the one a stop holds while it withdraws the submission
	// — so an approval can never start a worker the stop had already
	// withdrawn and settled (approveCoordinatorPending).
	agentID, err := s.approveCoordinatorPending(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, contract.ApproveResult{AgentID: agentID, Status: "running"})
}

// denyPending discards a submission without spawning.
func (s *Server) denyPending(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id is required"})
		return
	}
	if err := s.fleet.Deny(id); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, contract.ActionStatus{Status: "denied"})
}

// listRepoIssues returns the open issues for a registered repo.
func (s *Server) listRepoIssues(w http.ResponseWriter, r *http.Request) {
	issues, err := s.fleet.ListRepoIssues(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]contract.RepoIssue, 0, len(issues))
	for _, issue := range issues {
		out = append(out, repoIssueOf(issue))
	}
	writeJSON(w, http.StatusOK, out)
}

// spawnFromIssue turns one issue into a submission.
func (s *Server) spawnFromIssue(w http.ResponseWriter, r *http.Request) {
	number := r.PathValue("number")
	if number == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "issue number is required"})
		return
	}
	var n int
	if _, err := fmt.Sscanf(number, "%d", &n); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "issue number must be an integer"})
		return
	}
	res, err := s.fleet.SubmitIssue(r.Context(), r.PathValue("id"), n)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, res)
}

// listAudit returns the most recent audit records, oldest first. The
// limit is bounded by maxAuditTail so a hostile or buggy client cannot
// force the whole log across the wire.
func (s *Server) listAudit(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > maxAuditTail {
		limit = maxAuditTail
	}
	events, err := s.fleet.audit.Tail(limit)
	if err != nil {
		writeErr(w, err)
		return
	}
	if events == nil {
		events = []AuditEvent{}
	}
	writeJSON(w, http.StatusOK, events)
}

// marshalStateUnauthorized is the state a user-side access surface reports for
// a pair the server will not act on: a session that is not associated with the
// project it named, or a project this instance does not hold. It names neither
// the reason nor which of the two was wrong, so the route is not an oracle for
// which IDs exist.
const marshalStateUnauthorized = "unauthorized"

// MarshalAccessLayer is contract.MarshalAccessLayer: one level's stored access
// and the version a write to it must name.
type MarshalAccessLayer = contract.MarshalAccessLayer

// MarshalAccessView is contract.MarshalAccessView: one session's Studio
// connection and effective access, as the user-side surface reads it and as
// every write answers.
type MarshalAccessView = contract.MarshalAccessView

// priceMarshalAccessView recomputes the effective access from the layers the
// view carries, in the order the authorizer resolves them. A write that
// replaces one layer calls it so the answer describes exactly the value that
// write left behind.
func priceMarshalAccessView(v *MarshalAccessView) {
	layers := []MarshalFactoryAccess{v.Default.Access}
	if v.Override != nil {
		layers = append(layers, v.Override.Access)
	}
	v.Effective = resolveMarshalFactoryAccess(layers...)
}

// marshalAccessRoutes registers the built-in session's user-side access
// surface. Every route hangs off /api/, so /mcp cannot reach one: the model
// a session runs holds no call that widens its own authority.
func (s *Server) marshalAccessRoutes() {
	s.mux.HandleFunc("GET /api/marshal/access", s.getMarshalAccess)
	s.mux.HandleFunc("PUT /api/marshal/access/default", s.putMarshalAccessDefaultRoute)
	s.mux.HandleFunc("PUT /api/marshal/access/override", s.putMarshalAccessOverrideRoute)
	s.mux.HandleFunc("PUT /api/marshal/access/selection", s.putMarshalSelectionRoute)
}

// getMarshalAccess answers GET /api/marshal/access. projectId names the project
// whose defaults to read; sessionId (and optionally workerId) names the
// session whose override and connection state to report. A session with no
// project resolves the project from the server's own associations, reporting
// ambiguous when they name more than one.
func (s *Server) getMarshalAccess(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	view, err := s.marshalAccessView(q.Get("projectId"), q.Get("sessionId"), q.Get("workerId"))
	if err != nil {
		factoryAuthError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// putMarshalAccessDefaultRoute answers PUT /api/marshal/access/default: the
// whole project-default layer plus the version it was edited from.
func (s *Server) putMarshalAccessDefaultRoute(w http.ResponseWriter, r *http.Request) {
	var body contract.PutMarshalAccessDefaultRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := validateMarshalAccessLayer(body.Access); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	surface, err := factoryMergeSurfaceOrStudio(body.Surface)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if strings.TrimSpace(body.Version) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "version is required"})
		return
	}
	wrote, state, err := s.factoryAuth.putMarshalAccessDefault(body.ProjectID, body.Access, body.Version, surface)
	if err != nil {
		factoryAuthError(w, err)
		return
	}
	view, err := s.marshalAccessView(body.ProjectID, "", "")
	if err != nil {
		factoryAuthError(w, err)
		return
	}
	// The layer this write left behind is the one the store reported, not a
	// second read: a racing writer must not make the answer describe its value.
	view.Default = MarshalAccessLayer{Access: state.Access, Version: state.Version}
	priceMarshalAccessView(&view)
	status := http.StatusOK
	if !wrote {
		// The layer moved since the caller read it. The answer carries the
		// value that won, so the editor shows the conflict instead of
		// re-reading blind and discarding what the user typed.
		status = http.StatusConflict
	}
	writeJSON(w, status, view)
}

// putMarshalAccessOverrideRoute answers PUT /api/marshal/access/override: one
// session's (or worker's) override and the version it was edited from. An
// access with every field unset is the reset: it stores a level that inherits
// everything, which is what a revoke means.
func (s *Server) putMarshalAccessOverrideRoute(w http.ResponseWriter, r *http.Request) {
	var body contract.PutMarshalAccessOverrideRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := validateMarshalAccessLayer(body.Access); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	surface, err := factoryMergeSurfaceOrStudio(body.Surface)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if strings.TrimSpace(body.SessionID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "sessionId is required"})
		return
	}
	if strings.TrimSpace(body.Version) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "version is required"})
		return
	}
	wrote, state, err := s.factoryAuth.putMarshalAccessOverride(body.ProjectID, body.SessionID, body.WorkerID, body.Access, body.Version, surface)
	if err != nil {
		factoryAuthError(w, err)
		return
	}
	view, err := s.marshalAccessView(body.ProjectID, body.SessionID, body.WorkerID)
	if err != nil {
		factoryAuthError(w, err)
		return
	}
	view.Override = &MarshalAccessLayer{Access: state.Access, Version: state.Version}
	priceMarshalAccessView(&view)
	status := http.StatusOK
	if !wrote {
		status = http.StatusConflict
	}
	writeJSON(w, status, view)
}

// putMarshalSelectionRoute answers PUT /api/marshal/access/selection: the
// project a person picked for a session whose enrollment was ambiguous. An
// empty projectId clears the choice, which is the reset: the session is
// ambiguous again and the surface says so.
func (s *Server) putMarshalSelectionRoute(w http.ResponseWriter, r *http.Request) {
	var body contract.PutMarshalSelectionRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.SessionID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "sessionId is required"})
		return
	}
	if strings.TrimSpace(body.Version) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "version is required"})
		return
	}
	wrote, state, err := s.putMarshalSelection(body.SessionID, body.ProjectID, body.Version)
	if err != nil {
		factoryAuthError(w, err)
		return
	}
	view, err := s.marshalAccessView(body.ProjectID, body.SessionID, "")
	if err != nil {
		factoryAuthError(w, err)
		return
	}
	view.SelectedProjectID, view.SelectionVersion = state.ProjectID, state.Version
	status := http.StatusOK
	if !wrote {
		status = http.StatusConflict
	}
	writeJSON(w, status, view)
}

// putMarshalSelection stores one session's selected project under the policy
// lock, so a choice cannot land inside an admitted mutation. A project that is
// not one of the session's candidates is refused: a selection answers the
// question the server asked, it does not introduce a project.
func (s *Server) putMarshalSelection(sessionID, projectID, expected string) (bool, marshalFactorySelectionState, error) {
	if s == nil || s.factoryAuth == nil {
		return false, marshalFactorySelectionState{}, fmt.Errorf("%w: no authorizer", ErrFactoryUnavailable)
	}
	if projectID != "" && !s.marshalIsCandidate(sessionID, projectID) {
		return false, marshalFactorySelectionState{}, fmt.Errorf("%w: project is not a candidate for this session", errFactoryGrantInvalid)
	}
	var (
		wrote bool
		state marshalFactorySelectionState
	)
	err := s.factoryAuth.withPolicy(func() error {
		next, current, err := s.factoryAuth.ws.putMarshalSelectionIfMatch(sessionID, projectID, expected)
		wrote, state = next, current
		return err
	})
	if err != nil {
		return false, state, err
	}
	return wrote, state, nil
}

// validateMarshalAccessLayer refuses a layer whose fields no resolution could
// honour. An unset authority is inheritance, so it is not checked; a named one
// must be one of the three, and asking for approval without any authority is a
// contradictory request rather than a stricter one.
func validateMarshalAccessLayer(a MarshalFactoryAccess) error {
	if a.ApprovalAuthority != nil {
		switch *a.ApprovalAuthority {
		case factoryAuthorityNone, factoryAuthorityUserDirected, factoryAuthorityStanding:
		case "":
			return fmt.Errorf("%w: approvalAuthority must be none, user_directed or standing", errFactoryGrantInvalid)
		default:
			return fmt.Errorf("%w: approvalAuthority must be none, user_directed or standing", errFactoryGrantInvalid)
		}
	}
	if a.ApproveAndQueue != nil && *a.ApproveAndQueue && a.ApprovalAuthority != nil && *a.ApprovalAuthority == factoryAuthorityNone {
		return fmt.Errorf("%w: approveAndQueue requires user_directed or standing authority", errFactoryGrantInvalid)
	}
	// The run controls' authority is optional, so a layer written before it
	// existed still validates, and a layer that turns operate on while leaving
	// the authority unset inherits it, exactly as approval does. Only an
	// explicit `none` beside the flag is the contradiction worth refusing: the
	// editors save one field at a time, so a toggle cannot be required to name
	// its authority before it can be stored.
	if a.OperateAuthority != nil {
		switch *a.OperateAuthority {
		case factoryAuthorityNone, factoryAuthorityUserDirected, factoryAuthorityStanding:
		case "":
			return fmt.Errorf("%w: operateAuthority must be none, user_directed or standing", errFactoryGrantInvalid)
		default:
			return fmt.Errorf("%w: operateAuthority must be none, user_directed or standing", errFactoryGrantInvalid)
		}
	}
	if a.Operate != nil && *a.Operate && a.OperateAuthority != nil && *a.OperateAuthority == factoryAuthorityNone {
		return fmt.Errorf("%w: operate requires user_directed or standing authority", errFactoryGrantInvalid)
	}
	// Merging has its own authority, validated exactly as operate's is: a layer
	// written before it existed still validates, an authority a value names
	// must be a known one, and an explicit `none` beside the flag is the one
	// contradiction worth refusing (factory-manager design D6).
	if a.MergeAuthority != nil {
		switch *a.MergeAuthority {
		case factoryAuthorityNone, factoryAuthorityUserDirected, factoryAuthorityStanding:
		default:
			return fmt.Errorf("%w: mergeAuthority must be none, user_directed or standing", errFactoryGrantInvalid)
		}
	}
	if a.Merge != nil && *a.Merge && a.MergeAuthority != nil && *a.MergeAuthority == factoryAuthorityNone {
		return fmt.Errorf("%w: merge requires user_directed or standing authority", errFactoryGrantInvalid)
	}
	return nil
}

// marshalAccessView builds the user-side view of one session's Studio
// connection and effective access.
//
// The connection state is the server's own reading of what it tracks — the
// instance identity it reports and the associations it persisted — never a
// value a request supplies. The policy below it is read from the store whatever
// the state is: a session that is offline, ambiguous or unauthorized still has
// stored defaults, and an operator may still change them.
func (s *Server) marshalAccessView(projectID, sessionID, workerID string) (MarshalAccessView, error) {
	if s == nil || s.fleet == nil || s.fleet.ws == nil {
		return MarshalAccessView{}, fmt.Errorf("%w: no workspace", ErrFactoryUnavailable)
	}
	ws := s.fleet.ws
	view := MarshalAccessView{SessionID: sessionID, WorkerID: workerID}
	instanceID, generation, ok := s.marshalInstance()
	if !ok {
		// Not a daemon instance, or one that names no socket: there is no
		// Studio to be connected to, and inventing an identity would bind
		// nothing. The policy is still readable, so the defaults are below.
		view.State = marshalStateUnsupported
		projectID = s.marshalDefaultProject(projectID)
		s.fillMarshalAccessLayers(&view, projectID)
		return view, nil
	}
	view.InstanceID, view.Generation = instanceID, generation
	view.Candidates = s.marshalCandidateProjects(sessionID)
	if selection, ok := ws.marshalSelection(sessionID); ok {
		view.SelectedProjectID, view.SelectionVersion = selection.ProjectID, selection.Version
	} else {
		view.SelectionVersion = marshalSelectionState(sessionID, "").Version
	}
	resolved, state := s.marshalResolveProject(projectID, sessionID, view.Candidates, view.SelectedProjectID)
	view.State = state
	if resolved == "" {
		// A state that names no project still reads the project the caller
		// named, when it named one: the defaults are the project's setting,
		// not the session's, and an operator may change them while the
		// session is offline, ambiguous or unauthorized.
		if projectID != "" {
			s.fillMarshalAccessLayers(&view, projectID)
		}
		return view, nil
	}
	view.ProjectID = resolved
	// The enrollment's timestamps describe the credential this view's session
	// holds, so they are read by the client id the binding derives rather than
	// stored on the view. Generation is not part of that hash, so it is passed
	// in: times applies live's liveness test, and a record that has expired or
	// belongs to a previous generation is dropped rather than reported. A
	// missing record is the answer "this generation holds no live enrollment".
	if s.marshalEnroll != nil {
		binding := MarshalSessionBinding{
			InstanceID: instanceID,
			ProjectID:  view.ProjectID,
			SessionID:  sessionID,
			WorkerID:   workerID,
			Generation: generation,
		}
		now := time.Now()
		if issued, presented, ok := s.marshalEnroll.times(marshalEnrollmentClientID(binding), generation, now); ok {
			view.CredentialIssuedAt = issued.UTC().Format(time.RFC3339)
			if presented != nil {
				view.CredentialPresentedAt = presented.UTC().Format(time.RFC3339)
			}
		}
	}
	s.fillMarshalAccessLayers(&view, resolved)
	return view, nil
}

// marshalDefaultProject is the project whose defaults a surface reads when the
// server is not a daemon instance and the caller named none: the first
// registered project, which is the only one such a server can hold.
func (s *Server) marshalDefaultProject(projectID string) string {
	if projectID != "" || s == nil || s.fleet == nil || s.fleet.ws == nil {
		return projectID
	}
	projects := s.fleet.ws.Projects()
	if len(projects) == 0 {
		return ""
	}
	if id, ok := s.fleet.ws.ProjectID(projects[0]); ok {
		return id
	}
	return ""
}

// marshalResolveProject picks the project a view is about and the connection
// state that goes with it. An empty result is a state that names no project.
func (s *Server) marshalResolveProject(projectID, sessionID string, candidates []string, selected string) (string, string) {
	named := strings.TrimSpace(projectID)
	if named == "" {
		switch {
		case len(candidates) == 0:
			// The server tracks no project for this session: there is no
			// enrollment to report and none can be made by asking.
			return "", marshalStateUnavailable
		case len(candidates) == 1:
			return candidates[0], marshalStateConnected
		default:
			if selected != "" && slices.Contains(candidates, selected) {
				return selected, marshalStateConnected
			}
			return "", marshalStateAmbiguous
		}
	}
	if s.fleet == nil || s.fleet.ws == nil {
		return "", marshalStateUnavailable
	}
	if _, ok := s.fleet.ws.ProjectRootByID(named); !ok {
		return "", marshalStateUnauthorized
	}
	if len(candidates) == 0 {
		// The server tracks no project for this session, so nothing verifies
		// that it acts on the one the caller named.
		return "", marshalStateUnavailable
	}
	if !slices.Contains(candidates, named) {
		// The session is tracked, and it is not this project's.
		return "", marshalStateUnauthorized
	}
	return named, marshalStateConnected
}

// fillMarshalAccessLayers reads the stored layers for one project (and, when
// the view names a session, that session's override) and resolves them.
func (s *Server) fillMarshalAccessLayers(view *MarshalAccessView, projectID string) {
	if view == nil || s == nil || s.fleet == nil || s.fleet.ws == nil || projectID == "" {
		return
	}
	ws := s.fleet.ws
	if _, ok := ws.ProjectRootByID(projectID); !ok {
		return
	}
	view.ProjectID = projectID
	view.Editable = true
	// An absent default is not an empty one: it reports the zero layer and the
	// stable version of it, so an editor's first write is conditional on
	// exactly what it was shown.
	project := marshalAccessState(projectID, "", "", MarshalFactoryAccess{})
	source := map[string]string{"project": "default"}
	if stored, ok := ws.marshalAccessDefault(projectID); ok {
		project = stored
		source["project"] = "override"
	}
	view.Default = MarshalAccessLayer{Access: project.Access, Version: project.Version}
	view.Override = nil
	if view.SessionID != "" {
		// The version an editor holds is the version of the scope it edits: a
		// worker's panel writes the worker's record, never its session's. What
		// it displays may still be inherited from the session, until the worker
		// has a record of its own.
		view.OverrideVersion = marshalAccessState(projectID, view.SessionID, view.WorkerID, MarshalFactoryAccess{}).Version
		if override, ok := ws.marshalAccessOverride(projectID, view.SessionID, view.WorkerID); ok && marshalLayerApplies(override, view.WorkerID) {
			source["session"] = "override"
			if override.WorkerID == view.WorkerID {
				// This scope's own record, so this is what a save is
				// conditional on.
				view.OverrideVersion = override.Version
			}
			view.Override = &MarshalAccessLayer{Access: override.Access, Version: view.OverrideVersion}
		}
	}
	view.Source = source
	priceMarshalAccessView(view)
}

// marshalLayerApplies reports whether a stored override is the one this view's
// session (or worker) holds. A record that names no worker is the session's
// own; one that names a worker is that worker's, and a sibling worker inherits
// the project default instead.
func marshalLayerApplies(override marshalFactoryAccessState, workerID string) bool {
	return override.WorkerID == "" || override.WorkerID == workerID
}

// marshalCandidateProjects is every project the server's own associations name
// for sessionID, resolved to opaque project IDs and sorted. It replaces the
// request as the source of what a session may be bound to.
func (s *Server) marshalCandidateProjects(sessionID string) []string {
	if sessionID == "" || s == nil || s.fleet == nil || s.fleet.ws == nil {
		return nil
	}
	var out []string
	for _, assoc := range s.marshalAssociations(sessionID) {
		if id, ok := s.fleet.ws.ProjectID(assoc.root); ok && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

// marshalIsCandidate reports whether projectID is one of the session's
// candidates. A session the server does not track has none, so no selection can
// be made for it.
func (s *Server) marshalIsCandidate(sessionID, projectID string) bool {
	return slices.Contains(s.marshalCandidateProjects(sessionID), projectID)
}
