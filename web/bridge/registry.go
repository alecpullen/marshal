package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"marshal/web/bridge/contract"
)

// ErrGone is returned by ResolvePermission and ResolveQuestion when the
// pending entry no longer exists (late or duplicate response). The HTTP
// layer maps it to 410 Gone.
var ErrGone = errors.New("bridge: pending request already resolved or expired")

// ErrUnknownSession is returned by session-scoped methods for ids the
// Registry does not track. The HTTP layer maps it to 404.
var ErrUnknownSession = errors.New("bridge: unknown session")

// ErrUnsupported indicates the agent lacks the ACP method behind a feature
// ("stack", "stack_node", "last_request", …). The HTTP layer maps it to 501
// Not Implemented with the body {"error": "<feature>_unsupported"}.
type ErrUnsupported struct{ Feature string }

func (e ErrUnsupported) Error() string { return e.Feature + "_unsupported" }

// isMethodNotFound reports whether err is a JSON-RPC "method not found".
func isMethodNotFound(err error) bool {
	var rpc *rpcError
	return errors.As(err, &rpc) && rpc.Code == -32601
}

// Decision is contract.Decision; it maps 1:1 onto the ACP
// session/request_permission result, and ModeAccess rides along untouched.
type Decision = contract.Decision

// Answer is contract.Answer; the JSON contract, not a shared Go type, is what
// binds web/ to the agent.
type Answer = contract.Answer

// Answers is contract.Answers; Declined maps to the ACP {declined:true}
// result, otherwise one entry per question, in order.
type Answers = contract.Answers

// registryChange is what changed in a tracked session (decision 1).
type registryChange int

const (
	changeTracked     registryChange = iota // a new session is tracked
	changeDropped                           // a session is no longer tracked
	changeViewers                           // a viewer attached or detached
	changeTurnStarted                       // the bridge's own turn or a followed run began
	changeTurnEnded                         // either ended, or a restart interrupted it
	changePending                           // a request was parked or cleared
)

// sessionInfo tracks one active session's bridge-side state.
type sessionInfo struct {
	// Cwd is the agent's view, because it is re-sent on delete and
	// resume rather than only recorded.
	Cwd AgentPath `json:"cwd"`
	// additional are the extra project roots the session was opened or
	// resumed with, re-sent on a restart's resume so a coordinator
	// conversation or a thread keeps the directories it may read.
	additional []string
	// Busy is true while a turn is in flight (prompt sent, no turn end
	// observed). A child restart marks it interrupted (Busy=false).
	Busy bool `json:"busy"`
	// busySince is when Busy last became true, zero when it is false. It is
	// what lets a factory read tell a cached "running" that has not changed
	// for longer than a bound from one that just started: a stale one is
	// confirmed with the agent itself before anything is decided from it.
	busySince time.Time
	// gen is bumped on each cancel so a permission/question request that
	// registers after a cancel can detect that it belongs to the
	// cancelled turn (see awaitPermission/awaitQuestion). Not serialized.
	gen uint64
	// accepting is true only while a prompt turn is active. Requests that
	// arrive after cancellation and before the next prompt are stale.
	accepting bool
	// ctx is cancelled (via cancel) when the session is cancelled or
	// deleted, draining any pending permission/question waits for it.
	// cancelSession replaces it with a fresh context afterwards so a
	// cancel does not poison later turns' permission/question requests.
	// Not serialized.
	ctx    context.Context
	cancel context.CancelFunc
	// viewers is how many clients are attached to the session through
	// the relay. Not serialized: summaries reports it explicitly.
	viewers int
	// lastActive is when the session last carried a relayed frame or was
	// tracked, and is what summaries sorts by. Not serialized.
	lastActive time.Time
	// lastTurnEnd is when a turn the registry saw last ended, zero before
	// one does. The idle sweep reads it beside lastActive, so a session lives
	// its whole timeout after a long turn. Not serialized.
	lastTurnEnd time.Time
	// fleet is true for a fleet agent's session (P4 D10). It keeps a project
	// child running, but the idle sweep, the daemon's listing, an attach and
	// the client-trust mark all leave it alone. Not serialized.
	fleet bool
	// followAsked is true once this bridge has asked the agent to follow the
	// session (session/follow), whatever the reply: a restart's resume asks
	// again, so a follow that failed on a spawn's dying request context is
	// retried rather than lost for the session's life (P5 F5, plan 4c). Not
	// serialized.
	followAsked bool
	// ownTurn is true while the bridge's own prompt is in flight, so a
	// followed run's end cannot hide it. Not serialized.
	ownTurn bool
	// followedRun is the followed run in flight; "" for none. Not
	// serialized.
	followedRun string
	// ocrWorker is the trusted OCR worker binding a factory reviewer
	// session serves (factory OCR D2), re-sent on resume after a reconnect
	// or restart. Nil for every other session. Serialized by r.mu.
	ocrWorker *factoryOCRWorkerBinding
	// policy is the mode a factory worker's session is restored in, re-sent on
	// every load and resume (see sessionPolicy). Nil for every other session.
	// Serialized by r.mu.
	policy *sessionPolicy
}

// DaemonSession is contract.DaemonSession; see that declaration.
type DaemonSession = contract.DaemonSession

// Registry tracks active sessions and brokers the child-initiated
// permission and question requests to the HTTP layer.
type Registry struct {
	child *Child

	// OnEvent, if set, is invoked with bridge-originated events for a
	// session (e.g. "bridge_restarted"). Task 3's event bus consumes it.
	OnEvent func(sessionId string, payload any)

	// OnPrompt, if set, is called with the session id each time a prompt
	// is sent. The fleet uses it to arm a workspace's agent timeout.
	OnPrompt func(sessionID string)

	// OnChange, if set, is called after a tracked session changes, outside
	// the registry's locks.
	OnChange func(sessionID string, change registryChange)

	// turnObserver, guarded by mu, is called after a tracked session's turn
	// starts or ends, with the session's id and whether it is now busy. It runs
	// with the registry's lock released, so it may read the registry and the
	// coordinator store (priority routing R7).
	turnObserver func(sessionID string, busy bool)

	// testHookBeforeRegister, when non-nil, is invoked between a pending
	// request's generation capture and its registration. Tests use it to
	// force a cancel in the late-registration race window.
	testHookBeforeRegister func()

	// RootCwd is the default working directory for the HTTP load
	// endpoint when the request body omits cwd. The binary wiring
	// (cmd/webbridge --cwd-root) sets it; empty means load requires an
	// explicit cwd in the request body.
	RootCwd string

	// ClientTrust marks every session/new and session/resume this registry
	// sends, a restart's resumes included, so the child lets the session's
	// marshal client answer the trust question (P4 D8). A project child's
	// registry sets it; the fleet's and the control agent's do not.
	ClientTrust bool

	mu       sync.Mutex
	sessions map[string]*sessionInfo
	// reattaching is true while resumeAll is learning what a reattached agent
	// kept running. An ask that arrives then is not stale: it is the agent
	// re-asking one it held across the hangup, so it is parked and reported
	// rather than denied (fast restart, R2 decision 1 and 4). Guarded by mu.
	reattaching bool
	// restoring holds the sessions a runtime is about to restore, and
	// restoreUntil bounds how long their asks may be parked. A socket-served
	// agent re-sends a held ask the moment the new connection attaches, which
	// is before session/load has tracked the session it names, so the parking
	// rule cannot require the session to be tracked — only that a restore is
	// in progress for it (fast restart, R2 decision 1). Guarded by mu.
	restoring    map[string]bool
	restoreUntil time.Time
	// restoreAny parks an ask for any session while a runtime that cannot name
	// its sessions reattaches. A project child's sessions belong to whichever
	// client attaches, so the child knows no ids to hand beginRestore; its
	// agent still re-sends a held ask the moment its socket attaches, naming a
	// session this registry has not tracked yet. Bounded by restoreUntil like
	// restoring (fast restart, R2 decision 1). Guarded by mu.
	restoreAny bool
	// followWarned holds the sessions an agent's missing session/follow was
	// logged for, so an older agent is reported once rather than at every
	// spawn and restore (P5 F5, plan 4c). Guarded by mu.
	followWarned map[string]bool

	// Parked requests are keyed by the issuing session and the id the agent
	// gave: the id alone is not unique (a skill gate's "skillgate-<skill>"
	// and a model's call ids repeat across agents), so a bare id could land
	// an answer on another agent's request.
	permMu      sync.Mutex
	permissions map[requestKey]chan Decision
	// permParams holds each parked permission's payload as received, so a
	// listing can report it verbatim. Guarded by permMu, and reset wherever
	// permissions is.
	permParams map[requestKey]json.RawMessage
	// permAt is when each parked permission was first seen. Guarded by
	// permMu, and reset wherever permissions is.
	permAt map[requestKey]time.Time

	quesMu    sync.Mutex
	questions map[requestKey]chan Answers
	// quesParams holds each parked question's payload as received. Guarded
	// by quesMu, and reset wherever questions is.
	quesParams map[requestKey]json.RawMessage
	// quesAt is when each parked question was first seen. Guarded by
	// quesMu, and reset wherever questions is.
	quesAt map[requestKey]time.Time

	// steerMu guards the Send now receipts this registry observed: the newest
	// receipt per session and request, bounded by
	// revisionSteeringReceiptLimit. A receipt is evidence for its own request
	// and nothing else, so the map is keyed by both.
	steerMu      sync.Mutex
	steerReceipt map[string]map[string]RevisionSteeringReceipt
	steerOrder   map[string][]string
}

// NewRegistry wires a Registry onto a started Child, installing the
// OnRequest, OnNotification and OnRestart hooks.
func NewRegistry(child *Child) *Registry {
	r := &Registry{
		child:        child,
		sessions:     make(map[string]*sessionInfo),
		followWarned: make(map[string]bool),
		permissions:  make(map[requestKey]chan Decision),
		permParams:   make(map[requestKey]json.RawMessage),
		permAt:       make(map[requestKey]time.Time),
		questions:    make(map[requestKey]chan Answers),
		quesParams:   make(map[requestKey]json.RawMessage),
		quesAt:       make(map[requestKey]time.Time),
	}
	child.OnRequest = r.handleChildRequest
	// Followed runs are reported as session/update notifications, so the
	// registry takes its place first in the chain (Attach and the fleet's
	// classifier chain onto whatever is installed here).
	prevNotify := child.OnNotification
	child.OnNotification = func(method string, params json.RawMessage) {
		if prevNotify != nil {
			prevNotify(method, params)
		}
		if method == "session/update" {
			r.observeFollowedRun(params)
			r.observeTurnEnd(params)
			// A Send now receipt is evidence only where it was observed, so it
			// is captured here rather than inferred later from an idle session.
			r.observeSteeringReceiptUpdate(params)
		}
	}
	prevOnRestart := child.OnRestart
	child.OnRestart = func() {
		if prevOnRestart != nil {
			prevOnRestart()
		}
		// resumeAll blocks on child.Request; run it off the
		// supervision goroutine so a stalled resume cannot wedge
		// restarts or Stop.
		go r.resumeAll()
	}
	return r
}

// sessionParams mirrors internal/acp sessionParams: cwd plus optional
// sessionId, used by session/new, session/load, session/resume and
// session/delete. mcpServers is required by the agent's lifecycle
// validation as an explicit empty array on session/new, session/load
// and session/resume; it is omitted on session/delete, whose validation
// does not require it.
type sessionParams struct {
	Cwd         AgentPath          `json:"cwd"`
	SessionID   string             `json:"sessionId,omitempty"`
	MCPServers  *[]json.RawMessage `json:"mcpServers,omitempty"`
	ClientTrust bool               `json:"clientTrust,omitempty"`
	// AdditionalDirectories are the extra project roots a session may read
	// beside its working directory. A coordinator conversation is given the
	// roots of its task's scoped projects (D4); every other session names
	// none.
	AdditionalDirectories []string `json:"additionalDirectories,omitempty"`
	// Routing is the session's model routing, forwarded as it was approved.
	// session/load applies it in place of the one the session recorded.
	Routing json.RawMessage `json:"routing,omitempty"`
	// OCRWorker is the trusted control metadata a factory reviewer session
	// binds for the driver-only session/ocr_review call (factory OCR D2).
	// It is re-sent on load and resume so a restored reviewer keeps the
	// binding its spawn gave it; nil omits it for every other session.
	OCRWorker *factoryOCRWorkerBinding `json:"ocrWorker,omitempty"`
	// Policy is the mode a factory worker's session is restored in, re-sent on
	// load and resume because the agent keeps no mode with a stored session.
	// Nil omits it for every other session.
	Policy *sessionPolicy `json:"policy,omitempty"`
	// ExternalAgent runs the session's turns on a named external agent, and
	// ExternalAgentOptions are its first model and effort choices. A thread
	// sends both on session/new only: a resume keeps the agent the session
	// was made with.
	ExternalAgent        string            `json:"externalAgent,omitempty"`
	ExternalAgentOptions map[string]string `json:"externalAgentOptions,omitempty"`
}

// sessionPolicy is the mode a session starts or is restored in. A nil field is
// left out, and the agent's own default stands for it.
type sessionPolicy struct {
	Mode   string `json:"mode,omitempty"`
	Auto   *bool  `json:"auto,omitempty"`
	Verify *bool  `json:"verify,omitempty"`
}

// clonePolicy copies a session policy, answering nil for nil, so a caller
// keeps no alias to the pointers it holds.
func clonePolicy(p *sessionPolicy) *sessionPolicy {
	if p == nil {
		return nil
	}
	out := sessionPolicy{Mode: p.Mode}
	if p.Auto != nil {
		v := *p.Auto
		out.Auto = &v
	}
	if p.Verify != nil {
		v := *p.Verify
		out.Verify = &v
	}
	return &out
}

// New creates a session (session/new), or resumes an existing one when
// sessionId is non-empty. Returns the active session id.
func (r *Registry) New(ctx context.Context, cwd AgentPath, sessionId string) (string, error) {
	return r.NewWithAdditionalDirectories(ctx, cwd, sessionId, nil)
}

// NewWithAdditionalDirectories is New with the additional directories the
// session may read beside its working directory: the roots of a coordinator
// task's scoped projects (D4).
func (r *Registry) NewWithAdditionalDirectories(ctx context.Context, cwd AgentPath, sessionId string, additional []string) (string, error) {
	res, err := r.child.Request(ctx, "session/new", sessionParams{Cwd: cwd, SessionID: sessionId, MCPServers: &[]json.RawMessage{}, AdditionalDirectories: additional, ClientTrust: r.ClientTrust})
	if err != nil {
		return "", err
	}
	if err := r.decodeTrackedNew(res, cwd, additional); err != nil {
		return "", err
	}
	// The id is the only field New answers with.
	var out struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		return "", fmt.Errorf("bridge: decode session/new result: %w", err)
	}
	return out.SessionID, nil
}

// NewThread opens a new session on a thread's child with the external agent
// and its first options. Only session/new carries them; a resume keeps the
// agent the session was made with.
func (r *Registry) NewThread(ctx context.Context, cwd AgentPath, additional []string, agent string, options map[string]string) (string, error) {
	res, err := r.child.Request(ctx, "session/new", sessionParams{
		Cwd:                   cwd,
		MCPServers:            &[]json.RawMessage{},
		AdditionalDirectories: additional,
		ClientTrust:           r.ClientTrust,
		ExternalAgent:         agent,
		ExternalAgentOptions:  options,
	})
	if err != nil {
		return "", err
	}
	if err := r.decodeTrackedNew(res, cwd, additional); err != nil {
		return "", err
	}
	var out struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		return "", fmt.Errorf("bridge: decode session/new result: %w", err)
	}
	return out.SessionID, nil
}

// decodeTrackedNew reads a session/new answer, tracks the session and records
// the additional directories it was opened with.
func (r *Registry) decodeTrackedNew(res json.RawMessage, cwd AgentPath, additional []string) error {
	var out struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		return fmt.Errorf("bridge: decode session/new result: %w", err)
	}
	if out.SessionID == "" {
		return errors.New("bridge: session/new returned empty sessionId")
	}
	r.track(out.SessionID, cwd)
	r.setAdditionalDirectories(out.SessionID, additional)
	return nil
}

// setAdditionalDirectories records the extra roots a session was opened or
// resumed with, so a restart's resume sends them again.
func (r *Registry) setAdditionalDirectories(id string, additional []string) {
	r.mu.Lock()
	if info, ok := r.sessions[id]; ok {
		if len(additional) == 0 {
			info.additional = nil
		} else {
			info.additional = append([]string(nil), additional...)
		}
	}
	r.mu.Unlock()
}

// Load attaches to an existing session (session/load) and starts
// tracking it.
//
// It does not send ClientTrust, unlike New, Resume and resumeAll: its callers
// restore sessions on registries that carry no mark. A fleet agent's restore
// uses LoadFleet, which is Load tracked as the fleet's; do not call Load for
// one. Do not call either on a project child's registry for a client's
// session while the mark is registry-wide — a child session loaded that way
// answers no trust question and fails closed.
func (r *Registry) Load(ctx context.Context, cwd AgentPath, id string) error {
	return r.LoadRouted(ctx, cwd, id, nil)
}

// LoadRouted is Load that also names the session's routing, which the agent
// applies in place of the one it recorded for the session. A nil or null route
// names none.
func (r *Registry) LoadRouted(ctx context.Context, cwd AgentPath, id string, route json.RawMessage) error {
	return r.LoadRoutedOCR(ctx, cwd, id, route, nil, nil)
}

// LoadRoutedOCR is LoadRouted that also carries the trusted OCR worker
// binding a reviewer session keeps across restore and resume (factory OCR D2),
// and the policy the session is restored in (nil for none).
func (r *Registry) LoadRoutedOCR(ctx context.Context, cwd AgentPath, id string, route json.RawMessage, worker *factoryOCRWorkerBinding, policy *sessionPolicy) error {
	if _, err := r.child.Request(ctx, "session/load", sessionParams{Cwd: cwd, SessionID: id, MCPServers: &[]json.RawMessage{}, Routing: factoryUnsetRoute(route), OCRWorker: cloneOCRWorker(worker), Policy: clonePolicy(policy)}); err != nil {
		return err
	}
	r.track(id, cwd)
	r.setOCRWorker(id, worker)
	r.setPolicy(id, policy)
	r.pickupTurnAfterLoad(id)
	return nil
}

// pickupTurnAfterLoad adopts a turn the agent kept running for a session a
// client has just loaded on a reattached runtime (fast restart, R2 decision 4).
// A project child's sessions are named by whoever attaches, so this is the
// first moment the bridge can ask what the agent is doing for one of them. A
// restore that already owns the pickup (restoreSession's beginRestore) skips
// it, so the turn is reported once.
func (r *Registry) pickupTurnAfterLoad(id string) {
	if !r.child.SocketReattached() {
		return
	}
	r.mu.Lock()
	restoring := r.restoring[id]
	r.mu.Unlock()
	if restoring {
		return
	}
	// The read runs on a lifetime of its own: an attach must not wait on it.
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), restorePickupWait)
		defer cancel()
		r.resumeTurn(ctx, id)
	}()
}

// LoadFleet is Load for a fleet agent's session: session/load without the
// mark, then tracked as the fleet's.
func (r *Registry) LoadFleet(ctx context.Context, cwd AgentPath, id string) error {
	return r.LoadFleetRouted(ctx, cwd, id, nil)
}

// LoadFleetRouted is LoadFleet that also names the session's routing, as
// LoadRouted does.
func (r *Registry) LoadFleetRouted(ctx context.Context, cwd AgentPath, id string, route json.RawMessage) error {
	return r.LoadFleetRoutedOCR(ctx, cwd, id, route, nil, nil)
}

// LoadFleetRoutedOCR is LoadFleetRouted that also carries the trusted OCR
// worker binding a reviewer session keeps across restore and resume, and the
// policy the session is restored in (nil for none).
func (r *Registry) LoadFleetRoutedOCR(ctx context.Context, cwd AgentPath, id string, route json.RawMessage, worker *factoryOCRWorkerBinding, policy *sessionPolicy) error {
	if _, err := r.child.Request(ctx, "session/load", sessionParams{Cwd: cwd, SessionID: id, MCPServers: &[]json.RawMessage{}, Routing: factoryUnsetRoute(route), OCRWorker: cloneOCRWorker(worker), Policy: clonePolicy(policy)}); err != nil {
		return err
	}
	r.TrackFleet(id, cwd)
	r.setOCRWorker(id, worker)
	r.setPolicy(id, policy)
	r.pickupTurnAfterLoad(id)
	return nil
}

// setOCRWorker records the trusted OCR worker binding a tracked session
// serves, so resumeAll re-sends it when a reconnect or restart resumes the
// session. Nil clears it.
func (r *Registry) setOCRWorker(id string, worker *factoryOCRWorkerBinding) {
	if id == "" {
		return
	}
	copied := cloneOCRWorker(worker)
	r.mu.Lock()
	if info, ok := r.sessions[id]; ok {
		info.ocrWorker = copied
	}
	r.mu.Unlock()
}

// setPolicy records the policy a tracked session is restored in, so resumeAll
// re-sends it when a restart resumes the session. Nil clears it.
func (r *Registry) setPolicy(id string, policy *sessionPolicy) {
	if id == "" {
		return
	}
	copied := clonePolicy(policy)
	r.mu.Lock()
	if info, ok := r.sessions[id]; ok {
		info.policy = copied
	}
	r.mu.Unlock()
}

// cloneOCRWorker copies a trusted OCR worker binding, answering nil for an
// absent or incomplete one.
func cloneOCRWorker(worker *factoryOCRWorkerBinding) *factoryOCRWorkerBinding {
	if worker == nil || worker.Project == "" || worker.Worker == "" {
		return nil
	}
	copied := *worker
	return &copied
}

// track registers a session with a fresh cancel context so pending
// permission/question waits can be drained on cancel/delete/disconnect.
//
// A session already tracked is updated, not replaced: two attaches resolving
// one stored id can both reach here, and the record's viewer count, generation
// and cancel context belong to the live session rather than to the newer
// resolve. Replacing it would strand a viewer and leak the old context.
func (r *Registry) track(id string, cwd AgentPath) {
	r.trackAs(id, cwd, false)
}

// TrackFleet tracks id as a fleet agent's session.
//
// The mark goes in with the record, in one hold: the attach refusal's IsFleet
// and the project child's log hook (tracksClient) must never see a fleet
// session as a client's, not even between two lock sections.
func (r *Registry) TrackFleet(id string, cwd AgentPath) {
	r.trackAs(id, cwd, true)
}

// trackAs is track with the fleet mark decided by the caller. A fleet mark set
// by an earlier call is never cleared: one record is one session, and a later
// client-path track of it must not make it attachable.
func (r *Registry) trackAs(id string, cwd AgentPath, fleet bool) {
	r.mu.Lock()
	if info, ok := r.sessions[id]; ok {
		info.Cwd = cwd
		info.lastActive = time.Now()
		if fleet {
			info.fleet = true
		}
		r.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.sessions[id] = &sessionInfo{
		Cwd:        cwd,
		ctx:        ctx,
		cancel:     cancel,
		accepting:  true,
		lastActive: time.Now(),
		fleet:      fleet,
	}
	r.mu.Unlock()
	r.changed(id, changeTracked)
}

// IsFleet reports whether id is tracked as a fleet agent's session.
func (r *Registry) IsFleet(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	info, ok := r.sessions[id]
	return ok && info.fleet
}

// tracksClient reports whether id is tracked and is not the fleet's: a
// client's session, whose events a project child does not log.
func (r *Registry) tracksClient(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	info, ok := r.sessions[id]
	return ok && !info.fleet
}

// Resume resumes a stored session (session/resume, which replays nothing)
// and tracks it.
func (r *Registry) Resume(ctx context.Context, cwd AgentPath, id string) error {
	return r.ResumeWithAdditionalDirectories(ctx, cwd, id, nil)
}

// ResumeWithAdditionalDirectories is Resume with the additional directories
// the session may read beside its working directory, so a restarted
// coordinator conversation keeps its task's scoped project roots (D4).
func (r *Registry) ResumeWithAdditionalDirectories(ctx context.Context, cwd AgentPath, id string, additional []string) error {
	if _, err := r.child.Request(ctx, "session/resume", sessionParams{Cwd: cwd, SessionID: id, MCPServers: &[]json.RawMessage{}, AdditionalDirectories: additional, ClientTrust: r.ClientTrust}); err != nil {
		return err
	}
	r.track(id, cwd)
	r.setAdditionalDirectories(id, additional)
	return nil
}

// Close closes a session's runtime through the registry's own connection
// (session/close), then drains its waits and untracks it. Unlike Delete it
// ends the agent-side runtime, not just the stored record.
func (r *Registry) Close(ctx context.Context, id string) error {
	info, ok := r.lookup(id)
	if !ok {
		return ErrUnknownSession
	}
	return r.closeTracked(ctx, id, info.Cwd)
}

// closeTracked is Close's body: it ends the session's agent-side runtime,
// drains its waits and untracks it. The caller has already resolved the
// session and its directory.
func (r *Registry) closeTracked(ctx context.Context, id string, cwd AgentPath) error {
	if _, err := r.child.Request(ctx, "session/close", sessionParams{Cwd: cwd, SessionID: id}); err != nil {
		return err
	}
	r.cancelSession(id)
	r.mu.Lock()
	r.dropSessionLocked(id)
	r.mu.Unlock()
	r.changed(id, changeDropped)
	return nil
}

// forget untracks id and drains its waits without asking the child, for a
// session whose close failed.
func (r *Registry) forget(id string) {
	r.cancelSession(id)
	r.mu.Lock()
	r.dropSessionLocked(id)
	r.mu.Unlock()
	r.changed(id, changeDropped)
}

// dropSessionLocked removes id's record and the follow log kept for it, so
// followWarned tracks live sessions only. The caller holds mu.
func (r *Registry) dropSessionLocked(id string) {
	delete(r.sessions, id)
	delete(r.followWarned, id)
}

// idleAt reports whether the session could be closed as idle at cutoff: a
// client's session with no viewer and no turn in flight, whose last activity
// and last turn are both at or before cutoff. A turn parked on a question or
// an approval is still in flight. The registry's own mark is what says so: a
// prompt the bridge sends is not a run in the agent's session/status. The
// caller holds the registry's mu.
func (info *sessionInfo) idleAt(cutoff time.Time) bool {
	return !info.fleet && info.viewers == 0 && !info.Busy &&
		!info.lastActive.After(cutoff) && !info.lastTurnEnd.After(cutoff)
}

// idleCandidates lists the tracked sessions that are idle at cutoff (idleAt).
func (r *Registry) idleCandidates(cutoff time.Time) []string {
	r.mu.Lock()
	out := make([]string, 0, len(r.sessions))
	for id, info := range r.sessions {
		if !info.idleAt(cutoff) {
			continue
		}
		out = append(out, id)
	}
	r.mu.Unlock()
	// A stable order, so a sweep logs and closes in the same order twice.
	sort.Strings(out)
	return out
}

// closeIfIdle closes id as Close does when, under the registry's lock, it
// is still idle at cutoff (idleAt). It reports whether it closed the session.
func (r *Registry) closeIfIdle(ctx context.Context, id string, cutoff time.Time) (bool, error) {
	r.mu.Lock()
	info, ok := r.sessions[id]
	if !ok || !info.idleAt(cutoff) {
		r.mu.Unlock()
		return false, nil
	}
	cwd := info.Cwd
	r.mu.Unlock()
	if err := r.closeTracked(ctx, id, cwd); err != nil {
		return false, err
	}
	return true, nil
}

// rename moves a tracked session to its replacement's ID, keeping its
// state: the entry is the same record, so its directory, busy flag,
// generation, cancel context and viewer count all come along. It reports
// false when the old ID is not tracked or the new one already is.
func (r *Registry) rename(oldID, newID string) bool {
	if oldID == "" || newID == "" || oldID == newID {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	info, ok := r.sessions[oldID]
	if !ok {
		return false
	}
	if _, taken := r.sessions[newID]; taken {
		return false
	}
	delete(r.sessions, oldID)
	r.sessions[newID] = info
	// The record is the same session, so its follow log comes with it: a
	// rename must not make an older agent's missing method be reported twice.
	if warned := r.followWarned[oldID]; warned {
		r.followWarned[newID] = true
		delete(r.followWarned, oldID)
	}
	return true
}

// attachViewer counts a viewer on a tracked session; false when untracked.
func (r *Registry) attachViewer(id string) bool {
	r.mu.Lock()
	info, ok := r.sessions[id]
	if !ok {
		r.mu.Unlock()
		return false
	}
	info.viewers++
	r.mu.Unlock()
	r.changed(id, changeViewers)
	return true
}

// detachViewer uncounts a viewer.
func (r *Registry) detachViewer(id string) {
	moved := false
	r.mu.Lock()
	if info, ok := r.sessions[id]; ok && info.viewers > 0 {
		info.viewers--
		moved = true
	}
	r.mu.Unlock()
	if moved {
		r.changed(id, changeViewers)
	}
}

// touch records that the session was active now.
func (r *Registry) touch(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if info, ok := r.sessions[id]; ok {
		info.lastActive = time.Now()
	}
}

// lastActivity is the moment of the newest activity across the sessions this
// registry tracks, or the zero time when it tracks none. It is when the agent
// last did anything the bridge saw, which is what the roll's longest-idle
// order compares (fast restart, R4 decision 4).
func (r *Registry) lastActivity() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	var newest time.Time
	for _, info := range r.sessions {
		if info.lastActive.After(newest) {
			newest = info.lastActive
		}
	}
	return newest
}

// quietSince reports whether no session has a viewer, or none was active
// after cutoff (decision 3). It is the per-child quiet rule a restart waits
// for: a session nobody watches, however recently it ran, is not a reason to
// keep a child busy.
func (r *Registry) quietSince(cutoff time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	watched := false
	for _, info := range r.sessions {
		if info.viewers > 0 {
			watched = true
			break
		}
	}
	if !watched {
		return true
	}
	for _, info := range r.sessions {
		if info.lastActive.After(cutoff) {
			return false
		}
	}
	return true
}

// summaries lists the tracked sessions, most recently active first. Ties
// break by ID so the order is stable across calls. A fleet agent's session
// is left out: it is not a client's session a daemon listing offers (P4 D10).
func (r *Registry) summaries() []DaemonSession {
	r.mu.Lock()
	out := make([]DaemonSession, 0, len(r.sessions))
	for id, info := range r.sessions {
		if info.fleet {
			continue
		}
		out = append(out, DaemonSession{
			ID:         id,
			Viewers:    info.viewers,
			LastActive: info.lastActive.UnixMilli(),
		})
	}
	r.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].LastActive != out[j].LastActive {
			return out[i].LastActive > out[j].LastActive
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// clientSession is one tracked client session, as the index reads it.
type clientSession struct {
	ID         string
	Viewers    int
	Busy       bool
	LastActive time.Time
}

// clientSessions lists the tracked sessions that are not the fleet's.
func (r *Registry) clientSessions() []clientSession {
	r.mu.Lock()
	out := make([]clientSession, 0, len(r.sessions))
	for id, info := range r.sessions {
		if info.fleet {
			continue
		}
		out = append(out, clientSession{
			ID:         id,
			Viewers:    info.viewers,
			Busy:       info.Busy,
			LastActive: info.lastActive,
		})
	}
	r.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if !out[i].LastActive.Equal(out[j].LastActive) {
			return out[i].LastActive.After(out[j].LastActive)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// count is the number of tracked sessions.
func (r *Registry) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.sessions)
}

// Delete removes the session record (session/delete) and stops tracking
// it, draining any pending waits for it.
func (r *Registry) Delete(ctx context.Context, id string) error {
	info, ok := r.lookup(id)
	if !ok {
		return ErrUnknownSession
	}
	if _, err := r.child.Request(ctx, "session/delete", sessionParams{Cwd: info.Cwd, SessionID: id}); err != nil {
		return err
	}
	r.cancelSession(id)
	r.mu.Lock()
	r.dropSessionLocked(id)
	r.mu.Unlock()
	r.changed(id, changeDropped)
	return nil
}

// Prompt starts a turn (session/prompt) with a single text block. The
// ACP session/prompt request blocks until the turn completes, so the
// caller (the HTTP layer) invokes it on its own goroutine. Busy is set
// before dispatch and cleared when the turn ends, however it ends; a
// bridge-side turn_end event carries the stop reason, since ACP
// signals turn completion only via this request's response.
type PromptResult struct {
	StopReason string `json:"stopReason"`
}

func (r *Registry) Prompt(ctx context.Context, id, text string) error {
	_, err := r.PromptResult(ctx, id, text)
	return err
}

func (r *Registry) PromptResult(ctx context.Context, id, text string) (PromptResult, error) {
	return r.PromptRequest(ctx, id, contract.PromptRequest{Text: text})
}

// PromptRequest starts a turn from a full request: the text, the text files
// the person attached, and the files they mentioned. PromptResult is the
// text-only form of it, so the callers that only send text — factory workers,
// intake, recipes, MCP tools — are unchanged.
//
// An ordinary ACP client sends one text block. The blocks after it are ACP's
// own content types: an attachment is a text block carrying the file, and a
// mention is a resource_link the agent writes into the prompt as a line and
// never dereferences — the model opens the file with its own tools. The link's
// file: URI is made from the session's own working directory, so a
// containerized agent is given a path it can open; a path that is absolute or
// climbs out with ".." is refused here, before anything is sent.
func (r *Registry) PromptRequest(ctx context.Context, id string, req contract.PromptRequest) (PromptResult, error) {
	info, ok := r.lookup(id)
	if !ok {
		return PromptResult{}, ErrUnknownSession
	}
	blocks, err := promptBlocks(info.Cwd, req)
	if err != nil {
		return PromptResult{}, err
	}
	h, err := r.StartPromptBlocks(ctx, id, blocks)
	if err != nil {
		return PromptResult{}, err
	}
	return h.Wait(ctx)
}

// ErrPromptLink reports a mentioned file the bridge will not send: a path that
// is absolute, or one that climbs out of the session's directory.
var ErrPromptLink = errors.New("bridge: a mentioned file must be a relative path inside the session's directory")

// ErrPromptLinkDots reports a mentioned file whose own name holds two dots in a
// row. The session refuses such a link regardless (internal/acp/protocol.go's
// validateResourceLinkScheme), so the bridge must refuse it too — but the words
// above would be wrong about it: the path is inside the session's directory,
// its name is what cannot be sent.
var ErrPromptLinkDots = errors.New(`bridge: a mentioned file cannot have ".." in its name`)

// promptBlocks is one prompt as ACP content blocks: the text, then one text
// block per attachment, then one resource_link per mentioned file.
func promptBlocks(cwd AgentPath, req contract.PromptRequest) ([]map[string]any, error) {
	blocks := make([]map[string]any, 0, 1+len(req.Attachments)+len(req.Links))
	blocks = append(blocks, map[string]any{"type": "text", "text": req.Text})
	for _, f := range req.Attachments {
		blocks = append(blocks, map[string]any{"type": "text", "text": attachmentText(f)})
	}
	for _, link := range req.Links {
		rel, err := sessionRelative(link.Path)
		if err != nil {
			return nil, err
		}
		blocks = append(blocks, map[string]any{
			"type": "resource_link",
			"name": path.Base(rel),
			// The session's own directory anchors the URI, so a containerized
			// agent is given a path inside the filesystem it can see. The URL
			// is built rather than concatenated: an ordinary file name may hold
			// a space, a "#", a "?" or a "%", and each would otherwise change
			// the URI's meaning (commands_test.go's
			// TestPromptEscapesReservedNamesInALink).
			"uri": fileURI(string(cwd), rel),
		})
	}
	return blocks, nil
}

// CheckPrompt reports whether req can be sent to this session, without sending
// it. The HTTP layer asks before it acknowledges a prompt, so a bad link is a
// 400 rather than a turn that fails after the caller was told it started.
func (r *Registry) CheckPrompt(id string, req contract.PromptRequest) error {
	info, ok := r.lookup(id)
	if !ok {
		return ErrUnknownSession
	}
	_, err := promptBlocks(info.Cwd, req)
	return err
}

// sessionRelative cleans one mentioned path and refuses the ones with no
// representation inside the session's directory.
//
// ".." is refused as a substring, not merely as a segment, and before the path
// is cleaned. Both halves are the agent's rule: the clean turns "a/../b" into
// "b", so a segment check afterwards would accept a path that climbs out and
// back in; and the agent refuses any file: URI whose path contains ".."
// (internal/acp/protocol.go's validateResourceLinkScheme), so a name such as
// "file..txt" that got past this check would be a prompt the bridge
// acknowledged and the session then failed, losing the person's message with
// no error shown. A refusal here is a 400 they can read.
//
// A name that merely holds the two dots is told so (ErrPromptLinkDots): the
// path is inside the session's directory, and ErrPromptLink's words would send
// the person looking in the wrong place.
func sessionRelative(p string) (string, error) {
	if p == "" || strings.HasPrefix(p, "/") {
		return "", ErrPromptLink
	}
	if strings.Contains(p, "..") {
		return "", ErrPromptLinkDots
	}
	clean := path.Clean(p)
	if clean == "." {
		return "", ErrPromptLink
	}
	return clean, nil
}

// fileURI is one mentioned file's URI: its path inside the session's directory,
// percent-encoded so a name with a space, "#", "?" or "%" keeps its meaning.
func fileURI(cwd, rel string) string {
	u := url.URL{Scheme: "file", Path: path.Join(cwd, rel)}
	return u.String()
}

// attachmentText is one attached file as the text block that carries it: the
// name it was attached under, then its contents in a fence.
func attachmentText(f contract.PromptFile) string {
	return "Attached file " + f.Name + ":\n```\n" + f.Text + "\n```\n"
}

// Commands lists the session's slash commands (session/command_list), leaving
// out the ones only a terminal can run: an interactive command has no headless
// implementation, so offering it to a client outside the TUI offers a command
// that cannot be run.
func (r *Registry) Commands(ctx context.Context, id string) (contract.CommandList, error) {
	raw, err := r.call(ctx, id, "session/command_list", "commands", nil)
	if err != nil {
		return contract.CommandList{}, err
	}
	var out contract.CommandList
	if err := json.Unmarshal(raw, &out); err != nil {
		return contract.CommandList{}, fmt.Errorf("bridge: decode session/command_list result: %w", err)
	}
	kept := make([]contract.CommandInfo, 0, len(out.Commands))
	for _, c := range out.Commands {
		// Kind is the authority, not TUIOnly: a command the agent runs headless
		// itself reports "headless" even though its registry entry is TUIOnly.
		if c.Kind == commandKindTUIOnly {
			continue
		}
		kept = append(kept, c)
	}
	return contract.CommandList{Commands: kept}, nil
}

// commandKindTUIOnly is acpwire.CommandKindTUIOnly's value, repeated because
// everything under web/ is standard-library only and so may not import it.
const commandKindTUIOnly = "tui_only"

// rpcCommandRefused is the code a session answers when it will not run a
// command through session/command (internal/acp's commandRefused), repeated for
// the same reason. It is deliberately not -32601: an agent with no
// session/command at all and a command that cannot run over ACP are different
// answers, and the first is what ErrUnsupported means.
const rpcCommandRefused = -32004

// Why a command was refused, as the session puts it in the refusal's data
// (internal/acp's CommandRefused* constants).
const (
	commandRefusedUnknown = "unknown"
	commandRefusedPrompt  = "prompt"
	commandRefusedTUIOnly = "tui_only"
)

// ErrCommandRefused reports a command the session will not run through
// session/command: one its registry does not hold, a prompt command whose body
// is the turn, or a command whose only implementation is the terminal's. The
// session's own sentence travels with it, so the caller reads why instead of
// being told the bridge lacks the feature.
type ErrCommandRefused struct {
	// Message is the session's sentence, safe to show as it stands.
	Message string
	// Reason is "unknown", "prompt" or "tui_only"; empty when the session named
	// none, which a caller treats as a plain refusal.
	Reason string
}

func (e ErrCommandRefused) Error() string { return e.Message }

// commandRefusalOf reads a session/command refusal out of err, if that is what
// it is. The reason rides in the error's data, so the HTTP layer picks a status
// without reading the sentence.
func commandRefusalOf(err error) (ErrCommandRefused, bool) {
	var rpc *rpcError
	if !errors.As(err, &rpc) || rpc.Code != rpcCommandRefused {
		return ErrCommandRefused{}, false
	}
	refused := ErrCommandRefused{Message: rpc.Message}
	// Only a frame the real child decoded carries data; an rpcError on its own
	// still names the refusal, with no reason for the caller to read.
	var coded *childError
	if errors.As(err, &coded) && coded.Code == rpcCommandRefused {
		var data struct {
			Reason string `json:"reason"`
		}
		if json.Unmarshal(coded.Data, &data) == nil {
			refused.Reason = data.Reason
		}
	}
	return refused, true
}

// ErrCommandBusy reports a command sent while the session already has a turn
// in flight. The HTTP layer answers 409 with commandBusyMessage.
var ErrCommandBusy = errors.New("bridge: the session already has an active turn")

// commandBusyMessage is what a caller reads when it has to wait: the same
// instruction the terminal gives at the same moment.
const commandBusyMessage = "Wait for the turn to finish."

// RunCommand runs one of the session's commands (session/command) with the
// words that followed its name, and answers its output.
func (r *Registry) RunCommand(ctx context.Context, id, name string, args []string) (contract.CommandResult, error) {
	if _, ok := r.lookup(id); !ok {
		return contract.CommandResult{}, ErrUnknownSession
	}
	params := map[string]any{"sessionId": id, "name": name}
	if len(args) > 0 {
		params["args"] = args
	}
	raw, err := r.child.Request(ctx, "session/command", params)
	if err != nil {
		// A refusal of the command itself — a name the session does not hold, a
		// prompt command, a terminal-only one — is the session's answer about
		// the command, not about the bridge, so its own sentence is what the
		// caller reads. A genuine method-not-found is the other thing: an agent
		// with no session/command at all, which is the feature being absent.
		if refused, ok := commandRefusalOf(err); ok {
			return contract.CommandResult{}, refused
		}
		if isMethodNotFound(err) {
			return contract.CommandResult{}, ErrUnsupported{Feature: "commands"}
		}
		// The agent refuses a command while a turn runs with a server error
		// whose sentence says so; the caller is told to wait rather than that
		// the bridge failed. The phrase is the one the agent writes
		// (internal/acp's session/command), and it is qualified by "already":
		// "has no active turn" is a different session's answer about a steer,
		// and matching it here would call an idle session busy.
		var rpc *rpcError
		if errors.As(err, &rpc) && rpc.Code == rpcServerError && strings.Contains(rpc.Message, "already has an active turn") {
			return contract.CommandResult{}, ErrCommandBusy
		}
		return contract.CommandResult{}, err
	}
	var out contract.CommandResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return contract.CommandResult{}, fmt.Errorf("bridge: decode session/command result: %w", err)
	}
	return out, nil
}

// Cancel interrupts the in-flight turn (session/cancel notification)
// and drains any pending permission/question waits for the session.
func (r *Registry) Cancel(ctx context.Context, id string) error {
	if _, ok := r.lookup(id); !ok {
		return ErrUnknownSession
	}
	r.cancelSession(id)
	return r.child.Notify("session/cancel", map[string]string{"sessionId": id})
}

// Steer redirects the in-flight turn (session/steer).
func (r *Registry) Steer(ctx context.Context, id, text string) error {
	if _, ok := r.lookup(id); !ok {
		return ErrUnknownSession
	}
	_, err := r.child.Request(ctx, "session/steer", map[string]string{"sessionId": id, "text": text})
	return err
}

// SetMode switches the session's permission mode (session/set_mode). It is
// the legacy single-field form of SetAccess: the mode is forwarded as an
// atomic patch and the committed state is discarded.
func (r *Registry) SetMode(ctx context.Context, id, mode string) error {
	_, err := r.SetAccess(ctx, id, AccessPatch{Mode: &mode})
	return err
}

// SetAccess applies one atomic access patch (session/set_mode) and returns the
// full committed state the agent reports. Every present field is forwarded,
// including an explicit false: a revocation is a real patch value, not an
// omission. The bridge makes no policy decision here — the runtime validates
// and applies the whole patch before acknowledging it.
func (r *Registry) SetAccess(ctx context.Context, id string, patch AccessPatch) (AccessState, error) {
	if _, ok := r.lookup(id); !ok {
		return AccessState{}, ErrUnknownSession
	}
	params := map[string]any{"sessionId": id}
	if patch.Mode != nil {
		params["mode"] = *patch.Mode
	}
	if patch.Auto != nil {
		params["auto"] = *patch.Auto
	}
	if patch.System != nil {
		params["system_access"] = *patch.System
	}
	res, err := r.child.Request(ctx, "session/set_mode", params)
	if err != nil {
		return AccessState{}, err
	}
	return decodeAccessState(res)
}

// AccessState reads the session's committed access state
// (session/access_state). It is the authoritative bootstrap a client uses
// instead of inferring privileges from defaults or a transcript.
func (r *Registry) AccessState(ctx context.Context, id string) (AccessState, error) {
	res, err := r.call(ctx, id, "session/access_state", "access_state", nil)
	if err != nil {
		return AccessState{}, err
	}
	return decodeAccessState(res)
}

// AgentOptions reads the session's external agent options
// (session/agent_options). Options is never nil.
func (r *Registry) AgentOptions(ctx context.Context, id string) (contract.AgentOptions, error) {
	res, err := r.call(ctx, id, "session/agent_options", "agent_options", nil)
	if err != nil {
		return contract.AgentOptions{}, err
	}
	var out contract.AgentOptions
	if err := json.Unmarshal(res, &out); err != nil {
		return contract.AgentOptions{}, fmt.Errorf("bridge: decode agent options: %w", err)
	}
	if out.Options == nil {
		out.Options = []contract.AgentOption{}
	}
	return out, nil
}

// SetAgentOption chooses one of the session's external agent options
// (session/set_agent_option) and answers the options with the choice made.
func (r *Registry) SetAgentOption(ctx context.Context, id, optionID, value string) (contract.AgentOptions, error) {
	res, err := r.call(ctx, id, "session/set_agent_option", "agent_options", map[string]any{"id": optionID, "value": value})
	if err != nil {
		return contract.AgentOptions{}, err
	}
	var out contract.AgentOptions
	if err := json.Unmarshal(res, &out); err != nil {
		return contract.AgentOptions{}, fmt.Errorf("bridge: decode agent options: %w", err)
	}
	if out.Options == nil {
		out.Options = []contract.AgentOption{}
	}
	return out, nil
}

// call sends one session-scoped request to the agent and returns the raw
// result. A method-not-found reply becomes ErrUnsupported{feature}.
func (r *Registry) call(ctx context.Context, id, method, feature string, params map[string]any) (json.RawMessage, error) {
	return r.callWithProgress(ctx, id, method, feature, params, nil)
}

// callWithProgress is call with a handler for each $/progress value the agent
// sends for this request.
func (r *Registry) callWithProgress(ctx context.Context, id, method, feature string, params map[string]any, progress func(json.RawMessage)) (json.RawMessage, error) {
	if _, ok := r.lookup(id); !ok {
		return nil, ErrUnknownSession
	}
	if params == nil {
		params = map[string]any{}
	}
	params["sessionId"] = id
	result, err := r.child.RequestWithProgress(ctx, method, params, progress)
	if isMethodNotFound(err) {
		return nil, ErrUnsupported{Feature: feature}
	}
	return result, err
}

// Follow asks the agent to report id's runs from other connections
// (P5 F5, plan 4c). An agent without the method is left as it was: it answers
// method-not-found, which becomes ErrUnsupported{Feature: "follow"} and is
// logged once per session. Follow changes no status by itself; a followed
// run's own update is what marks the session busy.
func (r *Registry) Follow(ctx context.Context, id string) error {
	// The request is recorded before the reply, so a follow the agent never
	// confirmed, a transient context cancellation at spawn included, is asked
	// again after a restart instead of leaving the session unfollowed for its
	// life.
	r.mu.Lock()
	if info, ok := r.sessions[id]; ok {
		info.followAsked = true
	}
	r.mu.Unlock()
	if _, err := r.call(ctx, id, "session/follow", "follow", nil); err != nil {
		if errors.Is(err, ErrUnsupported{Feature: "follow"}) {
			r.warnFollowUnsupported(id)
		}
		return err
	}
	return nil
}

// warnFollowUnsupported logs an older agent's missing session/follow once per
// session: a spawn and every later restore would otherwise repeat it.
func (r *Registry) warnFollowUnsupported(id string) {
	r.mu.Lock()
	if r.followWarned == nil {
		r.followWarned = make(map[string]bool)
	}
	warned := r.followWarned[id]
	r.followWarned[id] = true
	r.mu.Unlock()
	if !warned {
		slog.Default().Info("webbridge: the agent does not report a followed session's runs",
			"session", id)
	}
}

// followedRunUpdate is the update a follower sends for a run on another
// connection (P5 F5, plan 4c). The bridge holds no shared Go type with the
// agent, so the wire shape is decoded here.
type followedRunUpdate struct {
	Kind    string `json:"kind"`              // "followed_run"
	State   string `json:"state"`             // "started" or "ended"
	RunID   string `json:"runId"`             //
	RunKind string `json:"runKind,omitempty"` // on "started"
	Outcome string `json:"outcome,omitempty"` // on "ended"
	Error   string `json:"error,omitempty"`   // a failed run's message
}

// observeFollowedRun applies one followed_run update. It runs on the child's
// read goroutine, so it lands before any request read after it: a permission
// request from the followed run is brokered, not denied.
func (r *Registry) observeFollowedRun(params json.RawMessage) {
	var p struct {
		SessionID string            `json:"sessionId"`
		Update    followedRunUpdate `json:"update"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.Update.Kind != "followed_run" {
		return
	}
	r.mu.Lock()
	info, ok := r.sessions[p.SessionID]
	if !ok {
		// An untracked session is not the bridge's to report.
		r.mu.Unlock()
		return
	}
	switch p.Update.State {
	case "started":
		if p.Update.RunID == "" {
			// A start with no id can never be matched by an end: recording it
			// would leave the session busy for good.
			r.mu.Unlock()
			return
		}
		info.followedRun = p.Update.RunID
		info.Busy = true
		info.busySince = time.Now()
		info.accepting = true
		r.mu.Unlock()
		r.changed(p.SessionID, changeTurnStarted)
	case "ended":
		if p.Update.RunID == "" || info.followedRun != p.Update.RunID {
			// Another run's end (or one already reported): nothing to clear.
			r.mu.Unlock()
			return
		}
		info.followedRun = ""
		if !info.ownTurn {
			// The bridge's own prompt ends its own turn; a late end must not
			// hide it.
			info.Busy = false
			info.busySince = time.Time{}
			info.accepting = false
			info.lastTurnEnd = time.Now()
		}
		r.mu.Unlock()
		r.changed(p.SessionID, changeTurnEnded)
		r.emitEvent(p.SessionID, followedRunTurnEnd(p.Update))
	default:
		r.mu.Unlock()
	}
}

// followedRunTurnEnd is decision 9's mapping to a bridge-side turn_end:
// done and gated end the turn, cancelled is a cancelled stop, and a failed
// run carries its message as the event's error, exactly as Prompt does on a
// failed request.
func followedRunTurnEnd(u followedRunUpdate) map[string]any {
	switch u.Outcome {
	case "cancelled":
		return map[string]any{"type": "turn_end", "stopReason": "cancelled"}
	case "failed":
		return map[string]any{"type": "turn_end", "error": u.Error}
	default: // "done", "gated"
		return map[string]any{"type": "turn_end", "stopReason": "end_turn"}
	}
}

// Stack proxies the agent's session/stack snapshot without decoding it. A
// non-zero subagentID selects that subagent's own transcript.
func (r *Registry) Stack(ctx context.Context, id string, subagentID int64) (json.RawMessage, error) {
	params := map[string]any{}
	if subagentID != 0 {
		params["subagentId"] = subagentID
	}
	return r.call(ctx, id, "session/stack", "stack", params)
}

// Recall proxies session/recall: the active project's live and archived turns
// matching one literal phrase, with the corpus warning and the next cursor.
func (r *Registry) Recall(ctx context.Context, id, query, cursor string) (json.RawMessage, error) {
	params := map[string]any{"query": query}
	if cursor != "" {
		params["cursor"] = cursor
	}
	return r.call(ctx, id, "session/recall", "recall", params)
}

// RecallContext proxies session/recall_context: the matching turn and its
// eligible neighbours, or the next five on the requested side.
func (r *Registry) RecallContext(ctx context.Context, id string, body json.RawMessage) (json.RawMessage, error) {
	var req contract.RecallContextRequest
	if len(body) > 0 {
		if err := json.Unmarshal(body, &req); err != nil {
			return nil, fmt.Errorf("recall_context params: %w", err)
		}
	}
	params := map[string]any{"ref": req.Ref}
	if req.LoadMore != "" {
		params["loadMore"] = req.LoadMore
	}
	return r.call(ctx, id, "session/recall_context", "recall_context", params)
}

// RecallQuote proxies session/recall_quote: the selected turns appended with
// citations to the client's unsent draft, capped by the agent.
func (r *Registry) RecallQuote(ctx context.Context, id string, body json.RawMessage) (json.RawMessage, error) {
	var req contract.RecallQuoteRequest
	if len(body) > 0 {
		if err := json.Unmarshal(body, &req); err != nil {
			return nil, fmt.Errorf("recall_quote params: %w", err)
		}
	}
	params := map[string]any{"refs": req.Refs, "existingDraft": req.ExistingDraft}
	return r.call(ctx, id, "session/recall_quote", "recall_quote", params)
}

// Hooks proxies session/hooks: the owning session's hook management service.
// The request travels as the one typed body the agent's management seam takes;
// nothing but that request is read from the caller.
func (r *Registry) Hooks(ctx context.Context, id string, req contract.HooksRequest) (json.RawMessage, error) {
	return r.call(ctx, id, "session/hooks", "hooks", map[string]any{"request": req})
}

// StackNode proxies session/stack_node: one node's wire form and full detail.
func (r *Registry) StackNode(ctx context.Context, id, nodeID string, subagentID int64) (json.RawMessage, error) {
	params := map[string]any{"nodeId": nodeID}
	if subagentID != 0 {
		params["subagentId"] = subagentID
	}
	return r.call(ctx, id, "session/stack_node", "stack_node", params)
}

// Roster proxies session/agents_roster: every role's live model binding.
func (r *Registry) Roster(ctx context.Context, id string) (json.RawMessage, error) {
	return r.call(ctx, id, "session/agents_roster", "roster", nil)
}

// Run proxies session/run: the SDD or swarm run detail.
func (r *Registry) Run(ctx context.Context, id string) (json.RawMessage, error) {
	return r.call(ctx, id, "session/run", "run", nil)
}

// LastRequest proxies session/last_request.
func (r *Registry) LastRequest(ctx context.Context, id string) (json.RawMessage, error) {
	return r.call(ctx, id, "session/last_request", "last_request", nil)
}

// StepDiffs proxies session/step_diffs.
func (r *Registry) StepDiffs(ctx context.Context, id string) (json.RawMessage, error) {
	return r.call(ctx, id, "session/step_diffs", "step_diffs", nil)
}

// Sessions returns a snapshot of tracked sessions for the event bus and
// HTTP layer.
func (r *Registry) Sessions() map[string]sessionInfo {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]sessionInfo, len(r.sessions))
	for id, info := range r.sessions {
		out[id] = *info
	}
	return out
}

// Pending reports whether a session is parked on an approval or question.
// Approval takes precedence if both are outstanding.
func (r *Registry) Pending(sessionID string) string {
	if sessionID == "" {
		return ""
	}
	r.permMu.Lock()
	for key := range r.permissions {
		if key.Session == sessionID {
			r.permMu.Unlock()
			return "approval"
		}
	}
	r.permMu.Unlock()

	r.quesMu.Lock()
	defer r.quesMu.Unlock()
	for key := range r.questions {
		if key.Session == sessionID {
			return "question"
		}
	}
	return ""
}

// PendingRequest is the request id's session is parked on, with its payload;
// an approval wins over a question, as Pending's does. A session holding
// several (a skill gate and a model's consent, say) reports the one parked
// longest, so the answer is the same on every read and each one surfaces in
// turn as the person answers.
func (r *Registry) PendingRequest(sessionID string) (contract.PendingRequest, bool) {
	if sessionID == "" {
		return contract.PendingRequest{}, false
	}
	r.permMu.Lock()
	if key, ok := oldestKey(r.permissions, r.permAt, sessionID); ok {
		out := contract.PendingRequest{
			Kind:      contract.PendingApproval,
			ID:        key.ID,
			SessionID: key.Session,
			Params:    r.permParams[key],
		}
		if at := r.permAt[key]; !at.IsZero() {
			out.At = at.UnixMilli()
		}
		r.permMu.Unlock()
		return out, true
	}
	r.permMu.Unlock()

	r.quesMu.Lock()
	defer r.quesMu.Unlock()
	if key, ok := oldestKey(r.questions, r.quesAt, sessionID); ok {
		out := contract.PendingRequest{
			Kind:      contract.PendingQuestion,
			ID:        key.ID,
			SessionID: key.Session,
			Params:    r.quesParams[key],
		}
		if at := r.quesAt[key]; !at.IsZero() {
			out.At = at.UnixMilli()
		}
		return out, true
	}
	return contract.PendingRequest{}, false
}

// ParkedRequests is every approval and question parked on this registry's
// sessions, oldest first. The drain reads it to tell work waiting on a person
// from work that is running.
func (r *Registry) ParkedRequests() []contract.PendingRequest {
	var out []contract.PendingRequest
	r.permMu.Lock()
	for key, params := range r.permParams {
		req := contract.PendingRequest{Kind: contract.PendingApproval, ID: key.ID, SessionID: key.Session, Params: params}
		if at := r.permAt[key]; !at.IsZero() {
			req.At = at.UnixMilli()
		}
		out = append(out, req)
	}
	r.permMu.Unlock()
	r.quesMu.Lock()
	for key, params := range r.quesParams {
		req := contract.PendingRequest{Kind: contract.PendingQuestion, ID: key.ID, SessionID: key.Session, Params: params}
		if at := r.quesAt[key]; !at.IsZero() {
			req.At = at.UnixMilli()
		}
		out = append(out, req)
	}
	r.quesMu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].At != out[j].At {
			return out[i].At < out[j].At
		}
		if out[i].SessionID != out[j].SessionID {
			return out[i].SessionID < out[j].SessionID
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// oldestKey is the session's parked request that has waited longest, ties
// broken by id so the choice never depends on map order.
func oldestKey[V any](parked map[requestKey]V, at map[requestKey]time.Time, sessionID string) (requestKey, bool) {
	var best requestKey
	found := false
	for key := range parked {
		if key.Session != sessionID {
			continue
		}
		if !found || at[key].Before(at[best]) || (at[key].Equal(at[best]) && key.ID < best.ID) {
			best, found = key, true
		}
	}
	return best, found
}

// requestKey names one parked request: the session that issued it and the id
// the agent gave it.
type requestKey struct {
	Session string
	ID      string
}

// ErrSessionRequired is returned when an answer names a request by its id
// alone and more than one parked request carries that id. Guessing would put
// the answer on another agent's request, so the caller must name the session.
// The HTTP layer maps it to 409 with the code "session_required".
type ErrSessionRequired struct {
	// Kind is "permission" or "question".
	Kind string
	ID   string
	// Sessions are the sessions holding a request with this id, sorted.
	Sessions []string
}

func (e ErrSessionRequired) Error() string {
	return fmt.Sprintf("bridge: %s %q is parked on %d sessions (%s): the session is required to say which to answer",
		e.Kind, e.ID, len(e.Sessions), strings.Join(e.Sessions, ", "))
}

// parkedMatch is one registry's match for an answer: the request's exact
// key, so the answer lands on it and on nothing else.
type parkedMatch struct {
	reg *Registry
	key requestKey
}

// permissionMatches lists the parked approvals an answer could mean: those
// with this id, and with this session when one is named.
func (r *Registry) permissionMatches(sessionID, id string) []parkedMatch {
	r.permMu.Lock()
	defer r.permMu.Unlock()
	return matchesIn(r, r.permissions, sessionID, id)
}

// questionMatches is permissionMatches for questions.
func (r *Registry) questionMatches(sessionID, id string) []parkedMatch {
	r.quesMu.Lock()
	defer r.quesMu.Unlock()
	return matchesIn(r, r.questions, sessionID, id)
}

func matchesIn[V any](r *Registry, parked map[requestKey]V, sessionID, id string) []parkedMatch {
	var out []parkedMatch
	for key := range parked {
		if key.ID == id && (sessionID == "" || key.Session == sessionID) {
			out = append(out, parkedMatch{reg: r, key: key})
		}
	}
	return out
}

// pickMatch chooses the one request an answer means: none is ErrGone, one is
// the answer's target, and several are ErrSessionRequired.
func pickMatch(kind, id string, matches []parkedMatch) (parkedMatch, error) {
	switch len(matches) {
	case 0:
		return parkedMatch{}, ErrGone
	case 1:
		return matches[0], nil
	}
	sessions := make([]string, 0, len(matches))
	for _, m := range matches {
		sessions = append(sessions, m.key.Session)
	}
	sort.Strings(sessions)
	return parkedMatch{}, ErrSessionRequired{Kind: kind, ID: id, Sessions: sessions}
}

// ResolvePermission delivers the HTTP layer's decision to a pending
// session/request_permission. An empty sessionID names the request by its id
// alone, which resolves only when exactly one parked request has that id;
// several answer ErrSessionRequired. Late or duplicate resolves return
// ErrGone.
func (r *Registry) ResolvePermission(sessionID, toolCallID string, d Decision) error {
	m, err := pickMatch("permission", toolCallID, r.permissionMatches(sessionID, toolCallID))
	if err != nil {
		return err
	}
	return m.reg.resolvePermissionKey(m.key, d)
}

// resolvePermissionKey answers exactly the request key names.
func (r *Registry) resolvePermissionKey(key requestKey, d Decision) error {
	r.permMu.Lock()
	ch, ok := r.permissions[key]
	if ok {
		delete(r.permissions, key)
		delete(r.permParams, key)
		delete(r.permAt, key)
	}
	r.permMu.Unlock()
	if !ok {
		return ErrGone
	}
	ch <- d
	return nil
}

// ResolveQuestion delivers the HTTP layer's answers to a pending
// session/request_question, naming the request as ResolvePermission does.
// Late or duplicate resolves return ErrGone.
func (r *Registry) ResolveQuestion(sessionID, questionID string, a Answers) error {
	m, err := pickMatch("question", questionID, r.questionMatches(sessionID, questionID))
	if err != nil {
		return err
	}
	return m.reg.resolveQuestionKey(m.key, a)
}

// resolveQuestionKey answers exactly the request key names.
func (r *Registry) resolveQuestionKey(key requestKey, a Answers) error {
	r.quesMu.Lock()
	ch, ok := r.questions[key]
	if ok {
		delete(r.questions, key)
		delete(r.quesParams, key)
		delete(r.quesAt, key)
	}
	r.quesMu.Unlock()
	if !ok {
		return ErrGone
	}
	ch <- a
	return nil
}

// handleChildRequest is installed as the Child's OnRequest. It brokers
// permission and question requests to the HTTP layer; unknown methods
// get a JSON-RPC method-not-found error.
func (r *Registry) handleChildRequest(ctx context.Context, method string, params json.RawMessage) (any, error) {
	switch method {
	case "session/request_permission":
		return r.awaitPermission(ctx, params)
	case "session/request_question":
		return r.awaitQuestion(ctx, params)
	default:
		return nil, fmt.Errorf("bridge: unsupported child request %q", method)
	}
}

func (r *Registry) awaitPermission(ctx context.Context, params json.RawMessage) (any, error) {
	var req struct {
		SessionID  string `json:"sessionId"`
		ToolCallID string `json:"toolCallId"`
	}
	if err := json.Unmarshal(params, &req); err != nil || req.ToolCallID == "" {
		return map[string]any{"approved": false}, nil
	}
	// A permission must be keyed to a tracked session with a non-empty
	// id; otherwise it could never be drained by session cancellation
	// and would wait forever. Reject malformed requests immediately.
	if !r.sessionTakesAsks(req.SessionID) {
		return map[string]any{"approved": false}, nil
	}
	// Capture the session's generation before registering so a request
	// that arrives from a turn already being cancelled can be detected
	// as stale after registration (see the re-check below).
	gen := r.sessionGen(req.SessionID)
	if r.testHookBeforeRegister != nil {
		r.testHookBeforeRegister()
	}
	ch := make(chan Decision, 1)
	r.permMu.Lock()
	// A request the child has already superseded is dead on arrival: its
	// cancel func has fired, so nothing can answer it, and registering it
	// would clobber the live request that replaced it under the same key.
	// Checked under the lock so an older request can never register after
	// a newer one: the child cancels a superseded request before it spawns
	// the handler for its successor, so once the successor holds this lock
	// the older handler can only ever see a cancelled context.
	if ctx.Err() != nil {
		r.permMu.Unlock()
		return nil, errRequestCancelled
	}
	key := requestKey{Session: req.SessionID, ID: req.ToolCallID}
	r.permissions[key] = ch
	r.permParams[key] = params
	r.permAt[key] = time.Now().UTC()
	r.permMu.Unlock()
	r.changed(req.SessionID, changePending)
	// Clean up the pending entry on every exit path (resolve, session
	// cancel/delete, subscriber disconnect, child restart) so a waiter
	// that returns via the session context cannot leak its map entry.
	defer func() {
		r.permMu.Lock()
		// Only this wait's own entry: a later request with the same key
		// (a repeat park) has replaced it, and is not this wait's to drop.
		if r.permissions[key] == ch {
			delete(r.permissions, key)
			delete(r.permParams, key)
			delete(r.permAt, key)
		}
		r.permMu.Unlock()
		r.changed(req.SessionID, changePending)
	}()
	// Late-registration guard: if the session was cancelled between the
	// generation capture above and this registration, the drain already
	// ran and this request would otherwise wait forever on the fresh
	// context. Detect the bumped generation and deny immediately.
	//
	// A restore's window parks an ask for a session session/load has not
	// tracked yet, so the guard asks sessionParksAsk rather than whether the
	// session is tracked and accepting: the agent re-asks a held approval on
	// attach, which is before the load (fast restart, R2 decision 1).
	if currentGen, accepting := r.sessionState(req.SessionID); currentGen != gen || (!accepting && !r.sessionParksAsk(req.SessionID)) {
		return map[string]any{"approved": false}, nil
	}
	r.emitEvent(req.SessionID, map[string]any{"type": "permission_request", "toolCallId": req.ToolCallID, "params": params})

	// Wait ends when the HTTP layer resolves the permission, when the
	// issuing session is cancelled/deleted or its SSE subscriber
	// disconnects (drainSession), when clearPending drains it on child
	// restart — all with a deny — or when the child cancels the request
	// itself, which answers -32800. Browsers can still explicitly deny.
	//
	// No wall-clock timeout: a user reading and deciding is not a hung
	// request, and denying after N seconds punishes them for thinking.
	// This matches the TUI runner and ACP, which also wait forever.
	select {
	case d := <-ch:
		// The ordinary decision keeps its exact wire shape (approved plus
		// the optional edited command); the typed capability choice rides
		// alongside it, untouched, so the agent can validate and apply it.
		out := map[string]any{"approved": d.Approved, "edited": d.Edited}
		if d.ModeAccess != nil {
			out["modeAccess"] = d.ModeAccess
		}
		return out, nil
	case <-ctx.Done():
		// The child cancelled this request with $/cancel_request. The
		// deferred cleanup above already dropped the pending entry, so
		// Pending stops reporting it and a later ResolvePermission
		// answers ErrGone.
		return nil, errRequestCancelled
	case <-r.sessionCtx(req.SessionID).Done():
		return map[string]any{"approved": false}, nil
	}
}

func (r *Registry) awaitQuestion(ctx context.Context, params json.RawMessage) (any, error) {
	var req struct {
		QuestionID string `json:"questionId"`
		SessionID  string `json:"sessionId"`
	}
	if err := json.Unmarshal(params, &req); err != nil || req.QuestionID == "" {
		return map[string]any{"declined": true}, nil
	}
	// A question must be keyed to a tracked session with a non-empty id;
	// otherwise it could never be drained by session cancellation and
	// would wait forever. Reject malformed requests immediately.
	if !r.sessionTakesAsks(req.SessionID) {
		return map[string]any{"declined": true}, nil
	}
	// Capture the session's generation before registering so a request
	// that arrives from a turn already being cancelled can be detected
	// as stale after registration (see the re-check below).
	gen := r.sessionGen(req.SessionID)
	if r.testHookBeforeRegister != nil {
		r.testHookBeforeRegister()
	}
	ch := make(chan Answers, 1)
	r.quesMu.Lock()
	// The same guard as awaitPermission: a question whose cancel func has
	// already fired cannot be answered, and registering it would clobber
	// the live request that superseded it.
	if ctx.Err() != nil {
		r.quesMu.Unlock()
		return nil, errRequestCancelled
	}
	key := requestKey{Session: req.SessionID, ID: req.QuestionID}
	r.questions[key] = ch
	r.quesParams[key] = params
	r.quesAt[key] = time.Now().UTC()
	r.quesMu.Unlock()
	r.changed(req.SessionID, changePending)
	// Clean up the pending entry on every exit path (resolve, session
	// cancel/delete, subscriber disconnect, child restart) so a waiter
	// that returns via the session context cannot leak its map entry.
	defer func() {
		r.quesMu.Lock()
		if r.questions[key] == ch {
			delete(r.questions, key)
			delete(r.quesParams, key)
			delete(r.quesAt, key)
		}
		r.quesMu.Unlock()
		r.changed(req.SessionID, changePending)
	}()
	// Late-registration guard: if the session was cancelled between the
	// generation capture above and this registration, the drain already
	// ran and this request would otherwise wait forever on the fresh
	// context. Detect the bumped generation and decline immediately. A
	// restore's window parks an ask for a session not yet tracked, as the
	// permission guard's sessionParksAsk does (fast restart, R2 decision 1).
	if currentGen, accepting := r.sessionState(req.SessionID); currentGen != gen || (!accepting && !r.sessionParksAsk(req.SessionID)) {
		return map[string]any{"declined": true}, nil
	}
	r.emitEvent(req.SessionID, map[string]any{"type": "question_request", "questionId": req.QuestionID, "params": params})

	// Wait ends when the HTTP layer answers, when the issuing session is
	// cancelled/deleted or its SSE subscriber disconnects (drainSession),
	// when clearPending drains it on child restart — all with a decline —
	// or when the child cancels the request itself, which answers -32800.
	// Browsers can still explicitly decline.
	//
	// No wall-clock timeout: a user reading and deciding is not a hung
	// request, and declining after N seconds punishes them for thinking.
	// This matches the TUI runner and ACP, which also wait forever.
	select {
	case a := <-ch:
		if a.Declined {
			return map[string]any{"declined": true}, nil
		}
		return map[string]any{"answers": a.Answers}, nil
	case <-ctx.Done():
		// The child cancelled this request with $/cancel_request. The
		// deferred cleanup above already dropped the pending entry, so
		// Pending stops reporting it and a later ResolveQuestion answers
		// ErrGone.
		return nil, errRequestCancelled
	case <-r.sessionCtx(req.SessionID).Done():
		return map[string]any{"declined": true}, nil
	}
}

// sessionTracked reports whether id is a non-empty, tracked session.
func (r *Registry) sessionTracked(id string) bool {
	if id == "" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.sessions[id]
	return ok
}

// sessionGen returns the session's current generation, or 0 when the
// session is not tracked. cancelSession bumps the generation so a
// request registering after a cancel can detect that it belongs to a
// cancelled turn.
func (r *Registry) sessionGen(id string) uint64 {
	gen, _ := r.sessionState(id)
	return gen
}

func (r *Registry) sessionState(id string) (uint64, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if info, ok := r.sessions[id]; ok {
		return info.gen, info.accepting
	}
	return 0, false
}

func (r *Registry) sessionAccepting(id string) bool {
	_, accepting := r.sessionState(id)
	return accepting
}

// sessionTakesAsks reports whether an ask for this session is parked rather
// than refused. It is accepting while a turn runs, and it also takes asks while
// the registry is reattaching: an agent re-sends the ask it held across the
// hangup before resumeTurns has marked the turn running again (fast restart,
// R2 decision 1).
func (r *Registry) sessionTakesAsks(id string) bool {
	_, accepting := r.sessionState(id)
	if accepting {
		return true
	}
	return r.sessionParksAsk(id)
}

// sessionParksAsk reports whether an ask for this session is parked rather
// than refused while none of its turns is accepting one. Two situations do it:
// a reattach is in progress (resumeAll, or a runtime restore that has learned
// the session id but not yet loaded it), and the agent re-sends what it held.
//
// A restore names its session before session/load tracks it, so the session
// need not be tracked yet; restoreUntil bounds the window so a restore that
// never completes cannot park asks forever.
func (r *Registry) sessionParksAsk(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if time.Now().Before(r.restoreUntil) {
		if r.restoreAny {
			return true
		}
		if r.restoring[id] {
			return true
		}
	}
	if !r.reattaching {
		return false
	}
	_, ok := r.sessions[id]
	return ok
}

// beginAnyRestore opens the parking window for a runtime that cannot name the
// sessions its agent will re-ask about: a project child serves whichever client
// attaches, so it has no ids to hand beginRestore. The window is bounded by the
// same restoreUntil, and endAnyRestore closes it early when the generation
// turned out not to be a reattach at all (fast restart, R2 decision 1).
func (r *Registry) beginAnyRestore() {
	r.mu.Lock()
	r.restoreAny = true
	if until := time.Now().Add(restoreWindow); until.After(r.restoreUntil) {
		r.restoreUntil = until
	}
	r.mu.Unlock()
}

// endAnyRestore closes the window beginAnyRestore opened.
func (r *Registry) endAnyRestore() {
	r.mu.Lock()
	r.restoreAny = false
	r.mu.Unlock()
}

// beginRestore opens the window in which the asks a runtime's agent re-sends
// are parked rather than denied. It runs before the child starts: the agent's
// hub asks the next connection for a held approval as soon as its socket
// attaches, which is well before session/load has tracked the session that
// approval names (fast restart, R2 decision 1).
//
// finishRestore closes it. Until then the id is parked even while untracked,
// because a listening agent answers a reattached client immediately.
func (r *Registry) beginRestore(id string) {
	if id == "" {
		return
	}
	r.mu.Lock()
	if r.restoring == nil {
		r.restoring = make(map[string]bool, 1)
	}
	r.restoring[id] = true
	if until := time.Now().Add(restoreWindow); until.After(r.restoreUntil) {
		r.restoreUntil = until
	}
	r.mu.Unlock()
}

// finishRestore closes the window beginRestore opened and learns what the agent
// kept doing: every session the restore expected is asked for its turn, so a
// turn that outlived the daemon is counted again (fast restart, R2 decision 4).
//
// An ask still parked for a session the restore never tracked names work
// nothing can answer for, so it is drained with a denial rather than left
// waiting for a turn that no longer exists.
//
// It runs on a lifetime of its own: a restore that already failed has usually
// cancelled its caller's context, and the pickup must still be attempted for
// the sessions that did come back.
func (r *Registry) finishRestore() {
	r.mu.Lock()
	ids := make([]string, 0, len(r.restoring))
	for id := range r.restoring {
		ids = append(ids, id)
	}
	r.restoring = nil
	r.restoreUntil = time.Time{}
	r.mu.Unlock()
	if len(ids) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), restorePickupWait)
	defer cancel()
	for _, id := range ids {
		if r.tracked(id) {
			r.resumeTurn(ctx, id)
			continue
		}
		r.drainSession(id)
	}
}

// tracked reports whether id is a session this registry follows.
func (r *Registry) tracked(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.sessions[id]
	return ok
}

// sessionReattaching reports whether the registry is reattaching this session.
func (r *Registry) sessionReattaching(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.reattaching {
		return false
	}
	_, ok := r.sessions[id]
	return ok
}

func (r *Registry) beginTurn(id string) {
	r.mu.Lock()
	info, ok := r.sessions[id]
	if ok {
		info.accepting = true
		info.Busy = true
		info.busySince = time.Now()
		info.ownTurn = true
	}
	r.mu.Unlock()
	if ok {
		r.changed(id, changeTurnStarted)
	}
}

func (r *Registry) endTurn(id string) {
	r.mu.Lock()
	info, ok := r.sessions[id]
	if ok {
		info.ownTurn = false
		// A followed run still in flight keeps the session busy: the bridge's
		// own prompt is over, not the run it is reporting. The two cannot
		// overlap today, but leaving the fields set is what makes that safe.
		if info.followedRun == "" {
			info.accepting = false
			info.Busy = false
			info.busySince = time.Time{}
			info.lastTurnEnd = time.Now()
		}
	}
	r.mu.Unlock()
	if ok {
		r.changed(id, changeTurnEnded)
	}
}

// sessionCtx returns the cancel-scoped context for a session, or a
// background context when the session is not tracked. Pending waits
// select on it so a session cancel/delete or subscriber disconnect
// drains them. The await paths guarantee the session is tracked before
// reaching the select, so the background fallback is defensive only.
func (r *Registry) sessionCtx(id string) context.Context {
	r.mu.Lock()
	defer r.mu.Unlock()
	if info, ok := r.sessions[id]; ok && info.ctx != nil {
		return info.ctx
	}
	return context.Background()
}

// cancelSession cancels the session's pending-wait context, bumps its
// generation, and drains its pending permission/question waits with
// deny/decline.
func (r *Registry) cancelSession(id string) {
	r.mu.Lock()
	if info, ok := r.sessions[id]; ok && info.cancel != nil {
		info.accepting = false
		info.cancel()
		// Bump the generation so a request from the cancelled turn that
		// registers after the drain below can detect it is stale (see the
		// late-registration guard in awaitPermission/awaitQuestion).
		info.gen++
		// Replace the cancelled context so a later turn's permission or
		// question requests for this session are not immediately denied.
		// Pending waits registered before the cancel already hold the old
		// (cancelled) ctx and are drained via drainSession below.
		info.ctx, info.cancel = context.WithCancel(context.Background())
	}
	r.mu.Unlock()
	r.drainSession(id)
}

// DrainSession drains the pending permission/question waits belonging to
// a session with deny/decline. It is invoked on session cancel/delete and
// wired to the event log's OnUnsubscribe so an SSE client disconnect for
// a session also unblocks its pending waits instead of leaking them. The
// event log only fires OnUnsubscribe when the last subscriber for the
// session disconnects, so a duplicate tab or reconnect does not deny
// pending requests for still-connected clients.
func (r *Registry) DrainSession(id string) {
	r.drainSession(id)
}

// drainSession unblocks every pending permission/question wait whose
// issuing session is id, with deny/decline, and removes the entries.
func (r *Registry) drainSession(id string) {
	r.permMu.Lock()
	for key, ch := range r.permissions {
		if key.Session == id {
			ch <- Decision{Approved: false}
			delete(r.permissions, key)
			delete(r.permParams, key)
			delete(r.permAt, key)
		}
	}
	r.permMu.Unlock()

	r.quesMu.Lock()
	for key, ch := range r.questions {
		if key.Session == id {
			ch <- Answers{Declined: true}
			delete(r.questions, key)
			delete(r.quesParams, key)
			delete(r.quesAt, key)
		}
	}
	r.quesMu.Unlock()
}

// resumeAll runs on child restart: fail any pending permission/question
// waits (their request ids died with the old generation), resume every
// tracked session, mark in-flight turns interrupted, and emit
// bridge_restarted.
func (r *Registry) resumeAll() {
	// An ask the agent held across the hangup is re-sent as soon as the new
	// connection attaches, which is before the session is known to be running
	// a turn again. Parking it rather than denying it is what makes the
	// approval outlive the reconnect (fast restart, R2 decision 1).
	//
	// The window opens before clearPending: OnRestart runs once the connection
	// is already live, so a re-ask can land in between, and clearing first
	// would deny the very ask this path exists to keep.
	r.mu.Lock()
	r.reattaching = true
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.reattaching = false
		r.mu.Unlock()
	}()
	r.clearPending()
	r.clearRevisionReceipts()

	r.mu.Lock()
	ids := make([]string, 0, len(r.sessions))
	cwds := make(map[string]AgentPath, len(r.sessions))
	fleets := make(map[string]bool, len(r.sessions))
	followAsked := make(map[string]bool, len(r.sessions))
	workers := make(map[string]*factoryOCRWorkerBinding, len(r.sessions))
	policies := make(map[string]*sessionPolicy, len(r.sessions))
	additionals := make(map[string][]string, len(r.sessions))
	for id, info := range r.sessions {
		ids = append(ids, id)
		cwds[id] = info.Cwd
		fleets[id] = info.fleet
		followAsked[id] = info.followAsked
		workers[id] = info.ocrWorker
		policies[id] = clonePolicy(info.policy)
		additionals[id] = append([]string(nil), info.additional...)
		// Both kinds of turn in flight were interrupted by the restart.
		info.Busy = false
		info.busySince = time.Time{}
		info.ownTurn = false
		info.followedRun = ""
	}
	r.mu.Unlock()
	// Every turn the restart interrupted is reported once the lock is
	// released.
	for _, id := range ids {
		r.changed(id, changeTurnEnded)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, id := range ids {
		// The mark is per session (P4 D10 decision 1): a client's session
		// keeps the registry-wide one, a fleet agent's omits it.
		trust := r.ClientTrust && !fleets[id]
		_, _ = r.child.Request(ctx, "session/resume", sessionParams{Cwd: cwds[id], SessionID: id, MCPServers: &[]json.RawMessage{}, ClientTrust: trust, OCRWorker: workers[id], Policy: policies[id], AdditionalDirectories: additionals[id]})
		if followAsked[id] {
			// The follow lived in the process that just died: ask the
			// replacement for the same reports (P5 F5, plan 4c). A failure is
			// logged, never fatal to the resume.
			if err := r.Follow(ctx, id); err != nil && !errors.Is(err, ErrUnsupported{Feature: "follow"}) {
				slog.Default().Warn("webbridge: follow a session's runs after a restart",
					"session", id, "err", err)
			}
		}
		r.emitEvent(id, map[string]any{"type": "bridge_restarted"})
	}
	// A listening agent keeps a turn running across the hangup. Ask each
	// session whether it still has one, so the work the restart handed over is
	// counted until its turn-end update arrives (fast restart, R2 decision 4).
	r.resumeTurns(ctx)
}

// clearPending drains both pending maps, unblocking every waiter with
// deny/decline. Used on child restart: the old generation's request ids
// are gone, so waiting (or resolving) against them is meaningless.
func (r *Registry) clearPending() {
	r.permMu.Lock()
	for key, ch := range r.permissions {
		ch <- Decision{Approved: false}
		delete(r.permissions, key)
	}
	r.permParams = make(map[requestKey]json.RawMessage)
	r.permAt = make(map[requestKey]time.Time)
	r.permMu.Unlock()

	r.quesMu.Lock()
	for key, ch := range r.questions {
		ch <- Answers{Declined: true}
		delete(r.questions, key)
	}
	r.quesParams = make(map[requestKey]json.RawMessage)
	r.quesAt = make(map[requestKey]time.Time)
	r.quesMu.Unlock()
}

func (r *Registry) lookup(id string) (*sessionInfo, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	info, ok := r.sessions[id]
	if !ok {
		return nil, false
	}
	// Callers read this after releasing mu, while turn and viewer state may
	// change. Keep those reads on an immutable snapshot of the entry.
	snapshot := *info
	return &snapshot, true
}

func (r *Registry) setBusy(id string, busy bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if info, ok := r.sessions[id]; ok {
		info.Busy = busy
		if busy {
			info.busySince = time.Now()
		} else {
			info.busySince = time.Time{}
		}
	}
}

// noteRunning refreshes the cached running status's timestamp after the
// agent itself confirmed the turn is still running (stale-worker status,
// decision 2). The confirmation is fresh evidence, so the record is trusted
// for another stale interval instead of being asked on every observation.
func (r *Registry) noteRunning(id string) {
	r.mu.Lock()
	if info, ok := r.sessions[id]; ok && info.Busy {
		info.busySince = time.Now()
	}
	r.mu.Unlock()
}

// correctIdle records that the agent itself says no turn is running for id,
// when the fleet's cached status still said it was: the busy flag is cleared
// so a stale "running" the agent contradicted stops holding the factory's
// paths (stale-worker status, decision 2).
func (r *Registry) correctIdle(id string) {
	r.mu.Lock()
	info, ok := r.sessions[id]
	changed := ok && info.Busy
	if changed {
		info.Busy = false
		info.busySince = time.Time{}
		if !info.ownTurn {
			info.accepting = false
		}
	}
	r.mu.Unlock()
	if changed {
		r.changed(id, changeTurnEnded)
	}
}

func (r *Registry) emitEvent(sessionId string, payload any) {
	if r.OnEvent != nil {
		r.OnEvent(sessionId, payload)
	}
}

// changed reports a tracked session's change. It is always called with the
// registry's locks released, so OnChange may read the registry.
func (r *Registry) changed(sessionID string, change registryChange) {
	if r.OnChange != nil {
		r.OnChange(sessionID, change)
	}
	if change == changeTurnStarted || change == changeTurnEnded {
		r.notifyTurnObserver(sessionID)
	}
}

// SetTurnObserver installs the hook called after a tracked session's turn
// starts or ends. The first observer installed is kept; a later call is a no-op.
func (r *Registry) SetTurnObserver(fn func(sessionID string, busy bool)) {
	r.mu.Lock()
	if r.turnObserver == nil {
		r.turnObserver = fn
	}
	r.mu.Unlock()
}

// notifyTurnObserver reports one turn boundary to the turn observer, reading
// the session's busy state under mu and calling the observer without it.
func (r *Registry) notifyTurnObserver(sessionID string) {
	r.mu.Lock()
	fn := r.turnObserver
	busy := false
	if info, ok := r.sessions[sessionID]; ok {
		busy = info.Busy
	}
	r.mu.Unlock()
	if fn != nil {
		fn(sessionID, busy)
	}
}
