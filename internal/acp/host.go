package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"marshal/internal/acp/service"
	"marshal/internal/acpwire"
	"marshal/internal/app"
	"marshal/internal/app/session"
	"marshal/internal/credentials"
	"marshal/internal/db"
	"marshal/internal/interaction"
	"marshal/internal/llm/routing"
	"marshal/internal/pubsub"
	"marshal/internal/trust"
	"marshal/internal/viewmodel"
	"marshal/internal/watch"
)

// AgentVersion is the release version of the marshal binary, stamped at
// build time via -ldflags -X and reported in the initialize handshake's
// agentInfo so a bridge can detect skew on derived/custom images. It is
// set by cmd/marshal at startup; empty when built from source.
var AgentVersion = ""

// notifySink forwards JSON-RPC notifications to whichever connection is
// currently attached. When no connection is attached (fn is nil),
// notifications are dropped silently. This lets the agentHost outlive a
// dropped connection: sessions keep running and emitting notifications,
// which are simply discarded until a new connection attaches.
type notifySink struct {
	mu sync.RWMutex
	fn func(method string, params any) error
}

// Set attaches fn as the current notification sink.
func (s *notifySink) Set(fn func(method string, params any) error) {
	s.mu.Lock()
	s.fn = fn
	s.mu.Unlock()
}

// Clear detaches the current notification sink, dropping notifications.
func (s *notifySink) Clear() {
	s.mu.Lock()
	s.fn = nil
	s.mu.Unlock()
}

// Notify forwards a notification to the attached sink, or drops it when
// detached. It matches the NotifyFunc signature.
func (s *notifySink) Notify(method string, params any) error {
	s.mu.RLock()
	fn := s.fn
	s.mu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn(method, params)
}

// agentHost owns the session manager and can survive a dropped
// connection. It binds the manager to a notifySink rather than to a
// specific Server, so a new connection can attach and receive
// notifications while sessions continue running.
//
// The TurnManager is constructed per-connection in registerHandlers
// because its Perms and Questions clients are bound to the connection's
// Server (they send outbound JSON-RPC requests to the connected client).
type agentHost struct {
	manager  *SessionManager
	sink     *notifySink
	log      *slog.Logger
	shutdown time.Duration

	// cancellersMu guards cancellers, the append-only chain of
	// per-connection turn cancellers (follow-ups doc item #5).
	// SetTurnCanceller used to be overwritten by each connection, so a
	// turn that outlived its connection's waitHandlers timeout became
	// uncancellable through the manager. The manager's canceller is now
	// registered once in newAgentHost and fans out to every connection
	// canceller ever registered — including connections whose turns
	// outlived them, which is the point.
	cancellersMu sync.Mutex
	cancellers   []TurnCanceller

	holds *projectHolds // nil when runConfig.hold is nil

	// viewers counts each session's marshal viewers (decision 1): a connection
	// that subscribes to the session's status adds one, and its cleanup takes
	// it back. A session with one is on someone's screen, so a wake resumes
	// nothing by itself.
	viewers *marshalViewers

	// restrictViewers puts the container allowlist on every viewer this host
	// serves (decision 4): set from runConfig for a listener beside a
	// container's --listen.
	restrictViewers bool

	// drain is this process's one admission gate (durable restart, plan 2 task
	// 1): built with the host, before any listener is ready, and shared by
	// every connection and session it serves, so a fence installed through the
	// supervising connection is in force on a viewer attached a moment later.
	drain *drainGate

	// record is what this child started from, nil when it is not a project
	// child (decision 1). It answers project/state and feeds every session's
	// pending restart.
	record *startRecord

	// projectRoot and dataDir are what this child answers project/trust and
	// project/trust_accept from (plan 6 task 1): the project root it was
	// started in, and the data directory its trust store lives in. An empty
	// projectRoot serves neither.
	projectRoot string
	dataDir     string

	// token is the identity token this process was started with, empty for a
	// process the bridge does not reattach to (fast restart, R1). It is what
	// agent/identity answers with, and what a daemon compares with its record
	// before it trusts a reattached connection.
	token string

	// turns is the host's record of the turns it is running and the last turn
	// each session finished. It outlives every connection, so a turn still
	// running after its connection closed is found — by session/turn, and by a
	// session/cancel that arrives on the next connection (fast restart, R2).
	turns *turnLedger

	// asks, when set, carries outbound permission and question asks across
	// connections. Only a listening agent has one: a stdio agent's connection is
	// its life, so an ask it cannot answer fails with it, as it always has.
	asks *askHub

	// listening is true for a host that serves successive connections. Such a
	// host lets a turn outlive the connection that sent its prompt, which is
	// what R2 is about; a stdio agent keeps the connection as its life.
	listening bool

	// conn is the control connection the host is serving now, nil between
	// connections. A turn that outlived the connection that sent its prompt
	// compares itself with it to decide whether its end needs announcing
	// (fast restart, R2).
	conn atomic.Pointer[Server]

	// ocr is the driver-only OCR review seam: profile inspection and one
	// review bound to a live reviewer session. It lives on the host, so a
	// session's spawn binding survives reconnects.
	ocr *ocrHost
}

// newAgentHost constructs the session manager and turn manager in
// dependency order, bound to the host's notifySink rather than to any
// particular connection. Handler registration happens per-connection in
// registerHandlers.
func newAgentHost(cfg runConfig) (*agentHost, error) {
	if cfg.shutdown <= 0 {
		cfg.shutdown = connectionShutdownTimeout
	}
	if cfg.startRuntime == nil {
		return nil, fmt.Errorf("acp: startRuntime is not configured")
	}

	log := cfg.logger
	if log == nil {
		log = slog.Default()
	}

	sink := &notifySink{}

	manager := NewSessionManager(SessionManagerConfig{
		StartRuntime:   cfg.startRuntime,
		CloseRuntime:   cfg.closeRuntime,
		Lister:         cfg.lister,
		Notify:         sink.Notify,
		ConfigWritten:  recordWrote(cfg.record),
		PendingRestart: recordPending(cfg.record),
		// A host that serves successive connections owns its sessions: a load
		// for one it is already serving adopts the live runtime rather than
		// replacing it (fast restart, R2).
		Listening: cfg.listening,
	}, WithSessionManagerLogger(log))

	h := &agentHost{
		manager:  manager,
		sink:     sink,
		log:      log,
		shutdown: cfg.shutdown,

		viewers:         newMarshalViewers(),
		drain:           newDrainGate(),
		restrictViewers: cfg.restrictViewers,
		record:          cfg.record,
		projectRoot:     cfg.projectRoot,
		dataDir:         cfg.dataDir,
		token:           cfg.agentToken,
		turns:           newTurnLedger(),
		listening:       cfg.listening,
	}
	if cfg.listening {
		// A host that serves successive connections is the one whose turns and
		// asks outlive a connection (fast restart, R2). A stdio agent's single
		// connection is its life, so it keeps neither.
		h.asks = newAskHub()
	}
	if cfg.resumeDetached {
		// A host that serves viewers has no connection bound to a session's
		// turns, so each session's service binds its own wake (decision 2):
		// the binding is made where the service is built, so it follows every
		// session this host builds.
		manager.detachedResume = func(rt *app.Runtime, sessionID string, sess *service.Session) {
			bindDetachedResume(rt, sess, sessionID, h.viewers, h.drain)
		}
	}
	if cfg.hold != nil {
		h.holds = &projectHolds{hold: cfg.hold, held: map[string]func(){}}
	}
	// The OCR review seam is built here, at the host composition seam, so its
	// injected dependencies and the session spawn bindings outlive a
	// connection.
	h.ocr = newOCRHost(cfg, manager)
	// Register the manager's canceller exactly once: it fans out to
	// every live connection's TurnManager (see addTurnCanceller).
	manager.SetTurnCanceller(h.chainedCancel)
	return h, nil
}

// addTurnCanceller appends c to the connection canceller chain. It is
// deliberately append-only with no removal: an orphaned turn (a turn
// still running after its connection's bounded waitHandlers timeout
// expired) lives in its connection's TurnManager, and releasing that
// connection's chain entry would strand it — the exact bug this chain
// exists to fix. Entries are cheap to retain: CancelAndWait on a
// TurnManager with no active turn for the session is a nil-returning
// map lookup, and the chain grows only when a new connection attaches
// (the listen loop serves connections one at a time, and the stdio
// path serves exactly one).
func (h *agentHost) addTurnCanceller(c TurnCanceller) {
	h.cancellersMu.Lock()
	h.cancellers = append(h.cancellers, c)
	h.cancellersMu.Unlock()
}

// chainedCancel is the host-level canceller registered once with the
// SessionManager. It fans a cancel request out to every live
// connection's TurnManager in registration order and joins their
// errors. A connection's canceller reports "no active turn" as nil
// (CancelAndWait semantics), so cancelling through the chain reaches
// whichever connection's TurnManager owns the session's active turn.
func (h *agentHost) chainedCancel(ctx context.Context, sessionID string) error {
	h.cancellersMu.Lock()
	chain := append([]TurnCanceller(nil), h.cancellers...)
	h.cancellersMu.Unlock()

	var errs []error
	for _, c := range chain {
		if c == nil {
			continue
		}
		errs = append(errs, c(ctx, sessionID))
	}
	return errors.Join(errs...)
}

// newTurnManagerFor constructs the TurnManager for a connection, capturing
// the session manager in its Lookup closure. notify is the host-level sink
// so notifications survive connection changes. perms and questions are the
// per-connection clients that send outbound JSON-RPC requests to the
// connected client. marshal reports whether that client declared the marshal
// capability, which selects the stack flush cadence.
func newTurnManagerFor(manager *SessionManager, log *slog.Logger, notify NotifyFunc, perms PermissionClient, questions QuestionClient, alive *atomic.Bool, marshal func() bool, viewer bool, drain *drainGate, turns *turnLedger, origin *Server, connOwner func() *Server) *TurnManager {
	// tm is pre-declared so the Lookup closure below can capture it before
	// the construction call returns: the closure only runs after
	// construction completes, so the capture is safe.
	var tm *TurnManager
	tm = NewTurnManager(TurnManagerConfig{
		Viewer: viewer,
		Drain:  drain,
		// turns is the host's ledger, not this connection's. It is what makes
		// session/turn answer for a turn the agent kept running after the
		// connection that sent its prompt closed, and what lets a cancel on a
		// later connection reach that turn (fast restart, R2). Leaving it out
		// gives every connection a ledger of its own, so the connection that
		// reattaches reads a record nothing ever wrote to.
		Turns: turns,
		Lookup: func(sessionID string) (*TurnRuntime, bool) {
			rt, ok := manager.Get(sessionID)
			if !ok || rt == nil {
				return nil, false
			}
			// TurnRunner answers the engine that runs an external session's
			// turns, so a session with no provider still has a turn runner: a
			// nil one is a provider that is not built.
			runner := rt.TurnRunner()
			if runner == nil {
				reason := "agent runner not built"
				if rt.State != nil {
					// Only surface provider-originated notices as the
					// rejection reason; an internal notice (e.g. a
					// command-registration bug) is not a runner problem.
					if n, ok := rt.State.Notice(); ok && n.Category == session.NoticeProvider {
						reason = n.Message
					}
				}
				log.Warn("acp: session has no runner; rejecting prompt",
					"session", sessionID, "reason", reason)
				return nil, false
			}
			var run RunnerFunc
			run = runner.Run
			evBroker, _ := rt.EventBroker.(*pubsub.Broker[session.Event])

			// Box rt.SwarmRunner (a concrete *swarm.Orchestrator) into the
			// AgentRunner interface only when non-nil — assigning a nil
			// concrete pointer directly would produce a non-nil interface
			// wrapping nil, which SwarmStart's `== nil` check would miss.
			var swarmRunner AgentRunner
			if rt.SwarmRunner != nil {
				swarmRunner = rt.SwarmRunner
			}
			var pipelineFactory func(planPath string, overrides map[routing.AgentRole]string) AgentRunner
			if rt.PipelineFactory != nil {
				pipelineFactory = func(planPath string, overrides map[routing.AgentRole]string) AgentRunner {
					return rt.PipelineFactory(planPath, overrides)
				}
			}

			// Auto-resume seams (spec §5): the gate read is live from the
			// runtime's config; the SDD-gate check mirrors the TUI's
			// never-wake-over-an-open-panel rule.
			usageDB, _ := rt.DB.(*db.DB)
			crt := &TurnRuntime{
				DB:        usageDB,
				ProjectID: rt.ProjectID,
				SessionID: sessionID,
				BeginWork: rt.BeginWork,
				Run:       run,
				Events:    evBroker,
				// The runtime owns interaction validation and the session
				// override, so the manual RPC path goes through the same
				// operation the TUI uses rather than mutating the runner
				// directly. Both seams are bound once, here.
				SetInteraction: rt.SetInteraction,
				InteractionState: func() (interaction.State, bool) {
					if rt.State == nil {
						return interaction.State{}, false
					}
					return rt.State.InteractionState(), true
				},
				SetEffort: rt.SetSessionEffort,
				ApplyTurnRoute: func(r acpwire.TurnRouting) (func(), error) {
					return rt.SetSessionTurnRoute(r.Model, r.Thinking)
				},
				AccessRequest:    rt.AccessRequest,
				ResolveAccess:    rt.ResolveAccess,
				Steer:            rt.State.PushSteering,
				SteeringSnapshot: rt.State.SteeringSnapshot,
				SendNow:          rt.State.SubmitSendNow,
				State:            rt.State,
				SwarmRunner:      swarmRunner,
				PipelineFactory:  pipelineFactory,
			}
			crt.WatchResumeEnabled = func() bool {
				return rt.State != nil && rt.State.ConfigSnapshot().Watch.ResumeEnabled
			}
			crt.WatchResumeGatePending = func() bool { return rt.State != nil && rt.State.SDDGate().Question != "" }
			// Start the session-lifetime child approval collector now, before
			// this runtime can launch a pipeline/background child: a child can
			// outlive the turn that started it, so its approval must stay
			// answerable after that turn ends. Idempotent per captured runtime.
			tm.ensureChildApprovals(sessionID, crt)
			if rt.WatchResume != nil {
				bindWatchResume(rt.WatchResume, tm, sessionID, alive, marshal)
			}
			return crt, true
		},
		// Reads serves the transcript reads for a session whose runner was
		// never built: it checks nothing but the state, so session/stack and
		// session/stack_node answer for a session that has a transcript and no
		// agent (P3 R4).
		Reads: func(sessionID string) (*TurnRuntime, bool) {
			rt, ok := manager.Get(sessionID)
			if !ok || rt == nil || rt.State == nil {
				return nil, false
			}
			evBroker, _ := rt.EventBroker.(*pubsub.Broker[session.Event])
			return &TurnRuntime{
				SessionID: sessionID,
				State:     rt.State,
				Events:    evBroker,
			}, true
		},
		Notify:    notify,
		Perms:     perms,
		Questions: questions,
		Marshal:   marshal,
		// The follower reports the session's service runs to a viewer, and a
		// cancel with no turn of its own stops the run it follows (P5).
		Service: manager.Service,
	})
	return tm
}

// marshalOr serves one method two ways: forMarshal for a client that declared
// the marshal capability, which reaches the session's service (P3 R1, R9), and
// other for every other client, unchanged. A nil other answers such a client
// with method-not-found.
func marshalOr(marshal func() bool, forMarshal, other Handler) Handler {
	return func(ctx context.Context, params json.RawMessage) (any, error) {
		if marshal != nil && marshal() {
			return forMarshal(ctx, params)
		}
		if other == nil {
			return nil, &jsonRPCError{Code: methodNotFound, Message: "method not found"}
		}
		return other(ctx, params)
	}
}

// bindWatchResume points the runtime's watch-resume hook at this connection's
// turn manager, unless the client declared the marshal capability: a marshal
// client resumes a watch itself, with TakeWatchResume and a Prompt that names
// the watch, so a bound hook would resume it twice (P3 plan 6b).
func bindWatchResume(hook *app.WatchResumeHook, tm *TurnManager, sessionID string, alive *atomic.Bool, marshal func() bool) {
	if marshal != nil && marshal() {
		// A marshal client resumes a watch itself (P3 plan 6b decision 3): its
		// TUI reads Status().WatchResume, takes the latch and sends the prompt.
		return
	}
	// Idempotent: a later Lookup on this connection re-sets the cell with an
	// equivalent fn, and a fresh connection's first Lookup re-binds with its
	// own alive flag, so the binding always follows the most recent live
	// connection. The hook must return promptly (OnFire runs on the watch
	// goroutine); ResumeIfIdle is non-blocking — it spawns the turn goroutine
	// itself. The Lookup closure must NOT defer anything and needs no
	// once-guard: Set is replace-on-write.
	hook.Set(func(r watch.Report) {
		if !alive.Load() || !r.Resume {
			return
		}
		// Record the fire as the wake the delivery runs before claiming it: the
		// gate learns of a fire from this hook and from the connection's watch
		// forwarder, and either may arrive first. Recording here makes the claim
		// in ResumeIfIdle reliable rather than dependent on that ordering, so the
		// run this hook starts continues the watch's own admission (plan 2 task
		// 3) instead of being unaccounted work a drain would report itself empty
		// over.
		tm.drain.watchEvent(sessionID, r.WatchID, r.Name, true, r.Mode == watch.ModeRepeat, false)
		tm.ResumeIfIdle(sessionID, r.Name, r.Mode == watch.ModeRepeat)
	})
}

// sessionFencer is a manager whose forwarders serve the response barrier
// (P3 R2).
type sessionFencer interface {
	fenceSession(ctx context.Context, sessionID string)
}

// responseBarrier is the host's barrier: it fences each manager's forwarders
// for the session, in the order given, skipping a nil one, so a marshal
// client's call returns only after the updates it caused are written (P3 R2).
// A fence whose forwarder has gone answers at once.
func responseBarrier(fencers ...sessionFencer) func(ctx context.Context, sessionID string) {
	return func(ctx context.Context, sessionID string) {
		for _, f := range fencers {
			if f != nil {
				f.fenceSession(ctx, sessionID)
			}
		}
	}
}

// recordWrote is the session manager's ConfigWritten for rec: the record's own
// write, or nil when the child keeps no record (decision 3).
func recordWrote(rec *startRecord) func(path string) {
	if rec == nil {
		return nil
	}
	return rec.wrote
}

// recordPending is the session manager's PendingRestart for rec: the record's
// remembered answer, or nil when the child keeps no record (decision 4).
func recordPending(rec *startRecord) func() *acpwire.PendingRestart {
	if rec == nil {
		return nil
	}
	return rec.pending
}

// projectState answers project/state on the bridge's connection (B3): the
// reasons this child is stale, what keeps it busy, and its version. It keeps
// the answer, so every session's status shows it as its pending restart
// (decision 4); nothing hashes a file until the bridge asks again.
func (h *agentHost) projectState(ctx context.Context, params json.RawMessage) (any, error) {
	stale := h.record.stale()
	busy := h.busy()
	h.record.remember(stale, busy)
	return acpwire.ProjectState{Stale: stale, Busy: busy, Version: AgentVersion}, nil
}

// projectNote serves project/note: its text becomes a harness notice in every
// live session (decision 7), and the answer is how many sessions it reached.
// Every caller is the daemon telling sessions about a restart.
func (h *agentHost) projectNote(ctx context.Context, params json.RawMessage) (any, error) {
	var p acpwire.ProjectNoteParams
	if err := decodeParams(params, &p, acpwire.MethodProjectNote); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	n := 0
	for _, rt := range h.liveRuntimes() {
		sess, ok := h.manager.Service(rt.SessionID)
		if !ok || sess == nil {
			continue
		}
		if err := sess.AddNote(ctx, acpwire.Note{Text: p.Text, ContentType: acpwire.ContentTypeHarnessNotice}); err != nil {
			continue
		}
		n++
	}
	return n, nil
}

// projectTrust answers project/trust on the project child's own connection
// (plan 6 task 1): the effective trust of the project this child was started
// for, the revision an operator would be reviewing, and the files it covers.
//
// It names no path: the project is the child's working directory and the store
// is in the data directory the child was started with, so the answer is the
// engine's own decision for this checkout and no caller can redirect it.
func (h *agentHost) projectTrust(ctx context.Context, params json.RawMessage) (any, error) {
	return app.ProjectHookTrustAt(h.projectRoot, h.dataDir)
}

// projectTrustAccept answers project/trust_accept: the owner's permanent trust
// or decline for this project, bound to the revision it reviewed.
//
// A permanent trust is recorded by the engine, which rechecks the reviewed
// revision before and after persisting, and is then put in force in every live
// session of this child through the same reload the terminal prompt uses. A
// revision that changed records nothing and answers Changed with the new
// status, so the caller opens the new review.
func (h *agentHost) projectTrustAccept(ctx context.Context, params json.RawMessage) (any, error) {
	var p acpwire.ProjectTrustAcceptParams
	if err := decodeParams(params, &p, acpwire.MethodProjectTrustAccept); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	result, err := app.AcceptProjectHookTrustAt(h.projectRoot, h.dataDir, p.Fingerprint, trust.Decision(p.Decision), p.HookSelections)
	if err != nil {
		return nil, err
	}
	if result.Changed || result.Status.Trusted == false {
		return result, nil
	}
	for _, rt := range h.liveRuntimes() {
		if err := rt.ReloadTrustedConfig(ctx); err != nil {
			// A session that could not reload keeps its old layers; the
			// recorded trust stands, and the next session reads it.
			h.log.Warn("acp: a session did not reload the newly trusted config", "dir", h.projectRoot, "err", err)
		}
	}
	return result, nil
}

// busy lists what holds the child up (decision 5): one line per item, in each
// session's own fixed order, visiting the sessions in creation order so the
// first line is stable. A session is named by its title, else its ID.
func (h *agentHost) busy() []string {
	var out []string
	for _, rt := range h.liveRuntimes() {
		name := rt.SessionID
		if rt.State != nil {
			if title := rt.State.Title(); title != "" {
				name = title
			}
		}
		if sess, ok := h.manager.Service(rt.SessionID); ok && sess != nil {
			status := sess.Status()
			if status.Run != nil {
				out = append(out, "a run in "+name)
			}
			if anySubagentRunning(status.Subagents) {
				out = append(out, "subagents in "+name)
			}
			if status.RunningJobs > 0 {
				out = append(out, "jobs in "+name)
			}
			if status.Swarm.Active {
				out = append(out, "a swarm in "+name)
			}
			if status.SDD.Active {
				out = append(out, "an SDD run in "+name)
			}
		}
		if wm := rt.CurrentWatchManager(); wm != nil {
			for _, info := range wm.List() {
				if info.State == watch.StateWatching {
					out = append(out, "watch "+info.Name+" in "+name)
				}
			}
		}
	}
	return out
}

// liveRuntimes is every published runtime, in creation order, with no nil
// entry: what project/note tells and what busy reports.
func (h *agentHost) liveRuntimes() []*app.Runtime {
	if h.manager == nil {
		return nil
	}
	all := h.manager.All()
	out := make([]*app.Runtime, 0, len(all))
	for _, rt := range all {
		if rt != nil {
			out = append(out, rt)
		}
	}
	return out
}

// anySubagentRunning reports whether any of the session's subagents is running.
func anySubagentRunning(subagents []acpwire.Subagent) bool {
	for _, sub := range subagents {
		if sub.Status == acpwire.SubagentRunning {
			return true
		}
	}
	return false
}

// registerHandlers registers every JSON-RPC handler on srv, constructing
// the per-handler managers in the same dependency order as before. The
// managers are wired to this specific connection's server.
//
// It returns a cleanup func that the caller must run when the connection
// ends; serveConn is its sole current caller and defers it. Cleanup releases
// the per-connection work controller, which owns the work-state forwarders
// (Task 22). Keeping it a returned func, rather than a side effect inside
// registerHandlers, makes the connection's ownership of those goroutines
// explicit at the call site.
// registerHandlers registers every handler on srv. notify is where this
// connection's managers send their updates: the host's sink for the stdio,
// --listen and embedding connections, the server's own Notify for a viewer.
// viewer refuses the lifecycle calls a viewer may not make and keeps the
// connection's canceller out of the host's chain (P4 D2).
func (h *agentHost) registerHandlers(srv *Server, alive *atomic.Bool, notify NotifyFunc, viewer bool) func() {
	manager := h.manager
	// A listening agent's asks are held by the host, so a permission or a
	// question pending when the connection closes is asked again on the next
	// one (fast restart, R2). A viewer's asks stay bound to its own connection:
	// a viewer is one screen, and nothing is held for it.
	perms := PermissionClient(&serverPermissionClient{server: srv})
	questions := QuestionClient(&serverQuestionClient{server: srv})
	if h.asks != nil && !viewer {
		perms = &hubPermissionClient{hub: h.asks}
		questions = &hubQuestionClient{hub: h.asks}
	}
	// A turn that outlived its connection announces its end through whichever
	// connection the host serves now; a viewer never announces (R2).
	var origin *Server
	var connOwner func() *Server
	if !viewer {
		origin = srv
		connOwner = func() *Server { return h.conn.Load() }
	}
	turns := newTurnManagerFor(manager, h.log, notify,
		perms, questions, alive, srv.marshalClient, viewer, h.drain, h.turns, origin, connOwner)
	// The control manager serves a marshal client's turns, controls and work on
	// the session's service (P3 plan 6b decision 1). A client without the
	// capability keeps today's handlers, which registerControls routes to.
	controls := NewControlManager(ControlManagerConfig{
		Lookup:  manager.Service,
		Notify:  notify,
		Marshal: srv.marshalClient,
		Viewer:  viewer,
	})

	registerInitialize(srv)
	// The drain gate is the process owner's: its control methods and the
	// capability that names them belong to the supervising connection. A viewer
	// is told of no capability it cannot use, and is refused the methods below
	// (durable restart, plan 2 task 1).
	if !viewer {
		h.registerDrainCapability(srv)
		h.registerDrainControl(srv)
		// The identity handshake is the supervising connection's too: it is
		// the token a reattaching daemon compares with its record, and no
		// viewer is told it (fast restart, R1).
		srv.Handle(MethodAgentIdentity, h.agentIdentity)
	}

	// workspace/* are stateless and need no session, like the control
	// agent's other connection-level methods.
	wsFiles := WorkspaceFiles{}
	srv.Handle("workspace/parse", wsFiles.Parse)
	srv.Handle("workspace/patch", wsFiles.Patch)
	srv.Handle("workspace/format", wsFiles.Format)

	if viewer {
		// A viewer cannot start, load, resume or delete a runtime: the bridge
		// owns sessions' lifecycles (P4 D2). Its session/new serves only a
		// replacement inside an existing runtime, through the same Create.
		srv.Handle("session/new", func(ctx context.Context, params json.RawMessage) (any, error) {
			var p acpwire.NewSessionParams
			if err := json.Unmarshal(params, &p); err != nil || p.Replaces == "" {
				return nil, viewerLifecycleRefusal()
			}
			return manager.Create(ctx, params)
		})
		refuse := func(context.Context, json.RawMessage) (any, error) {
			return nil, viewerLifecycleRefusal()
		}
		srv.Handle("session/load", refuse)
		srv.Handle("session/resume", refuse)
		srv.Handle("session/delete", refuse)
		srv.Handle("project/hold", refuse)
		srv.Handle("project/release", refuse)
		// A viewer is not the project's driver, so it neither asks the child's
		// state nor tells its sessions anything (decision 6).
		srv.Handle(acpwire.MethodProjectState, refuse)
		srv.Handle(acpwire.MethodProjectNote, refuse)
		// A project's trust is its owner's decision: a viewer, which is either
		// the owner's own terminal or a container relay, neither reads nor
		// settles it here (plan 6 task 1).
		srv.Handle(acpwire.MethodProjectTrust, refuse)
		srv.Handle(acpwire.MethodProjectTrustAccept, refuse)
		// Project Recall is the project's driver reading its own stored
		// history; a viewer is not the driver and is refused (ML-08).
		srv.Handle(acpwire.MethodProjectRecall, refuse)
		srv.Handle(acpwire.MethodProjectRecallContext, refuse)
		// Project friction review is likewise the driver's read of its own
		// project; a viewer is refused (ML-09).
		srv.Handle(acpwire.MethodProjectFriction, refuse)
		srv.Handle(acpwire.MethodProjectFrictionExample, refuse)
		// The drain gate belongs to the process's owner: a viewer may neither
		// install, read nor withdraw it (durable restart, plan 2 task 1). A
		// container viewer's allowlist never carries these methods, so its
		// refusal happens before dispatch.
		srv.Handle(acpwire.MethodDrainInstall, refuse)
		srv.Handle(acpwire.MethodDrainState, refuse)
		srv.Handle(acpwire.MethodDrainThaw, refuse)
		// The OCR surface is the bridge's alone: a viewer may neither inspect
		// the user's profiles nor invoke the isolated runner (D2).
		srv.Handle(acpwire.MethodHostOCRProfiles, refuse)
		srv.Handle(acpwire.MethodSessionOCRReview, refuse)
	} else {
		// The session lifecycle wrappers record the trusted project and
		// worker a reviewer session is bound to at spawn, from the control
		// metadata the bridge attaches (D2); an ordinary session carries
		// none.
		srv.Handle("session/new", h.createSession)
		srv.Handle("session/load", h.loadSession)
		srv.Handle("session/resume", h.resumeSession)
		srv.Handle("session/delete", manager.Delete)
		// The driver-only OCR calls: safe profile descriptors and the one
		// review bound to a live reviewer session. Neither is a viewer method
		// (contract.ContainerViewerMethods does not carry them).
		srv.Handle(acpwire.MethodHostOCRProfiles, h.ocr.Profiles)
		srv.Handle(acpwire.MethodSessionOCRReview, h.ocr.Review)
		// Only a --viewers child serves the hold methods, on the bridge's own
		// connection (P4 D9 decision 8).
		if h.holds != nil {
			srv.Handle("project/hold", h.holds.Hold)
			srv.Handle("project/release", h.holds.Release)
		}
		// Only a project child keeps a record, so only it serves the two
		// project requests (decision 1).
		if h.record != nil {
			srv.Handle(acpwire.MethodProjectState, h.projectState)
			srv.Handle(acpwire.MethodProjectNote, h.projectNote)
		}
		// Only a project child knows which project it is, so only it serves
		// the project's trust: the engine's decision for its own root, and the
		// owner action that settles it (plan 6 task 1).
		if h.projectRoot != "" {
			srv.Handle(acpwire.MethodProjectTrust, h.projectTrust)
			srv.Handle(acpwire.MethodProjectTrustAccept, settingsFailureOf(h.projectTrustAccept))
			// Only a project child has a project root, so only it serves
			// project Recall over its own stored history (ML-08).
			srv.Handle(acpwire.MethodProjectRecall, h.projectRecall)
			srv.Handle(acpwire.MethodProjectRecallContext, h.projectRecallContext)
			// And its on-demand harness friction review and example reads (ML-09).
			srv.Handle(acpwire.MethodProjectFriction, h.projectFriction)
			srv.Handle(acpwire.MethodProjectFrictionExample, h.projectFrictionExample)
		}
	}

	srv.Handle("session/access_state", turns.AccessState)
	srv.Handle("session/steering_status", turns.SteeringStatus)
	srv.Handle("session/last_request", turns.LastRequest)
	srv.Handle("session/step_diffs", turns.StepDiffs)
	srv.Handle("session/run", turns.Run)
	// session/turn is a read: the turn a session is running and the last one it
	// finished. It answers on any connection, so a daemon that reattached learns
	// what the agent kept doing while nothing was attached (fast restart, R2).
	srv.Handle(acpwire.MethodTurn, turns.Turn)
	// A viewer follows a session's service runs: the bridge starts them, and
	// this connection only reports them (P5). Follow refuses a marshal client,
	// which reads the same runs from the session's status.
	srv.Handle(methodFollow, turns.Follow)
	srv.HandleNotification("session/cancel", turns.Cancel)

	watches := NewWatchManagerACP(func(sessionID string) (*watch.Manager, *pubsub.Broker[watch.Event], bool) {
		rt, ok := manager.Get(sessionID)
		if !ok || rt == nil {
			return nil, nil, false
		}
		broker, _ := rt.WatchBroker.(*pubsub.Broker[watch.Event])
		return rt.CurrentWatchManager(), broker, true
	}, notify)
	// An armed watch is a member of the process's membership for as long as it
	// is armed, and the wake each fire issues keeps its own place until a
	// delivery runs it (durable restart, plan 2 task 3).
	watches.drain = h.drain
	srv.Handle("session/watch_list", watches.List)
	srv.Handle("session/watch_start", watches.Start)
	srv.Handle("session/watch_stop", watches.Stop)

	// session/work_* resolve a session's runtime as a viewmodel.WorkService
	// straight from the manager. Unlike the prompt lookup above, this does not
	// require an available Runner: a runner-less session can still report and
	// manage shared work over explicit wire DTOs. One controller per connection.
	//
	// Compatibility: this is the connection's opt-in surface for live work. Its
	// first session/work_list or session/work_inspect starts one work_state
	// forwarder per session, cancelled by the returned cleanup when the
	// connection ends. The existing stack, watch and job notifications are
	// unchanged, and an ACP stack request keeps its legacy default projection:
	// a work-aware client renders work_state as the authoritative live surface
	// and ignores the stack band's duplicated entity listings. There is no
	// fleet SPA change here.
	works := NewWorkManagerACP(func(sessionID string) (viewmodel.WorkService, bool) {
		rt, ok := manager.Get(sessionID)
		if !ok || rt == nil {
			return nil, false
		}
		return rt, true
	}, notify)
	srv.Handle("session/work_acknowledge", works.Acknowledge)
	// The control methods: a marshal client's turn runs on the service, and a
	// client without the capability reaches today's handler in others.
	registerControls(srv, controls, map[string]Handler{
		acpwire.MethodPrompt:      turns.PromptTurn,
		acpwire.MethodSteer:       turns.Steer,
		acpwire.MethodSetMode:     turns.SetMode,
		acpwire.MethodSetEffort:   turns.SetEffort,
		acpwire.MethodWorkList:    works.List,
		acpwire.MethodWorkInspect: works.Inspect,
		acpwire.MethodWorkStop:    works.Stop,
		// A marshal client's pipelines are served by the session's service
		// (plan 6c decision 2); every other client keeps ACP's handler, which
		// takes no role overrides, strategy or verify commands.
		acpwire.MethodSwarmStart: turns.SwarmStart,
		acpwire.MethodSDDStart:   turns.SDDStart,
		acpwire.MethodSDDAnswer:  turns.SDDAnswer,
	})

	// Admission to a turn is decided at this process's drain gate before the
	// prompt handler's first side effect, whichever handler serves it — the
	// session's service for a marshal client, the turn manager for any other
	// (durable restart, plan 2 task 1). A submission after the fence is refused
	// with the typed daemon_draining; one admitted before it is in the drain's
	// membership until it finishes.
	h.registerDrainFence(srv, acpwire.MethodPrompt)

	// A marshal client's session call returns only after the updates it caused
	// are written, so a read after the call sees its effect (P3 R2). Install
	// it once every manager whose forwarders carry those updates exists.
	statuses := NewStatusManager(StatusManagerConfig{
		Lookup:  manager.Service,
		Notify:  notify,
		Marshal: srv.marshalClient,
		// A marshal connection subscribing to a session's status is one of its
		// viewers (decision 1): the wake a viewers host holds back for the
		// screen knows when that screen is there.
		Viewers: h.viewers,
		// A title written mid-turn wakes the session's forwarder, so a client
		// already showing the session renames it without a turn boundary. The
		// whole status frame carries the title; the event only makes it prompt.
		Events: func(sessionID string) *pubsub.Broker[session.Event] {
			rt, ok := manager.Get(sessionID)
			if !ok || rt == nil {
				return nil
			}
			broker, _ := rt.EventBroker.(*pubsub.Broker[session.Event])
			return broker
		},
	})
	registerStatus(srv, statuses)

	// The transcript's handlers move together: the stack reads, the sheet a
	// connection subscribes to, and the callers lookup. A sheet update keeps a
	// marshal client's subscription current, so the sheet manager holds this
	// connection's forwarders.
	sheets := NewSheetManager(SheetManagerConfig{
		Lookup:  manager.Service,
		Notify:  notify,
		Marshal: srv.marshalClient,
	})
	// The request manager's forwarders carry pending_requests the same way, so
	// they join the barrier after the sheet manager's.
	requests := NewRequestManager(RequestManagerConfig{
		Lookup:  manager.Service,
		Notify:  notify,
		Marshal: srv.marshalClient,
	})
	registerTranscript(srv, turns, sheets, manager.Service)
	registerRecall(srv, manager.Service)
	registerHooks(srv, manager.Service)
	registerRequests(srv, requests)

	// The settings manager serves the user's and the session's config, the
	// provider and model calls, the sign-ins and the trust prompt. It is built
	// here, before the barrier below, so Task 3's own forwarders join it.
	settings := NewSettingsManager(SettingsManagerConfig{
		Lookup:     manager.Service,
		HostLookup: manager.ServiceHost,
		Notify:     notify,
		Marshal:    srv.marshalClient,
	})
	// The end manager serves a marshal client's end flow, its close and the
	// host's session list over the session's service, and runs one end
	// forwarder per session a marshal client reads (plan 6c decision 7). It is
	// built here, before the barrier below, so its forwarders join it.
	ends := NewEndManager(EndManagerConfig{
		Lookup:     manager.Service,
		HostLookup: manager.ServiceHost,
		Notify:     notify,
		Marshal:    srv.marshalClient,
	})

	srv.SetResponseBarrier(responseBarrier(turns, works, watches, statuses, sheets, requests, settings, controls, ends))

	// A marshal client's close ends the conversation, not the runtime, and its
	// session/list names its current session, whose service host serves it
	// (plan 6c decisions 4, 7). Every other client keeps the session manager's
	// handlers, unchanged.
	registerEnds(srv, ends, map[string]Handler{
		acpwire.MethodSessionClose: manager.CloseSession,
		acpwire.MethodSessionList:  manager.List,
	})

	home, _ := os.UserHomeDir()
	cfgMgr := NewConfigManager(home, nil, nil)
	// A project child hears about its own config writes through the record, so
	// its own settings change never marks it stale (decision 3).
	if h.record != nil {
		cfgMgr.wrote = h.record.wrote
	}
	srv.Handle("config/get", cfgMgr.Get)
	srv.Handle("config/set_providers", cfgMgr.SetProviders)
	srv.Handle("config/create_provider", cfgMgr.CreateProvider)
	srv.Handle("config/set_routing", cfgMgr.SetRouting)
	srv.Handle("config/set_overrides", cfgMgr.SetOverrides)
	srv.Handle("config/set_budgets", cfgMgr.SetBudgets)
	// The external agents a terminal lists, writes, tests and allows. A viewer
	// connection answers the lifecycle refusal for each (task 4, step 8).
	cfgMgr.registerExternalAgents(srv, viewer)
	// Subscription sign-in with a code: start, follow and end one. A viewer is
	// refused it like the external-agent methods.
	cfgMgr.registerSignIn(srv, viewer)
	// The ACP registry it browses, installs from and goes back in (plan 3,
	// task 6). A viewer is refused these as it is the five above: an agent is
	// installed on the machine whose Settings are open, never from a session
	// screen.
	cfgMgr.registerAgentRegistry(srv, viewer)

	// host/synthesize_report turns a factory worker's finished turn into the
	// canonical report (factory report synthesis, plan 1). It is stateless: it
	// resolves a provider from the user-global config and calls one model, so it
	// needs no session, never mutates a worker's transcript or cache-stable
	// prefix, and never wakes a parked worker. A viewer is refused it, exactly
	// as it is refused the lifecycle and config calls above, and the method is
	// deliberately absent from contract.ContainerViewerMethods so a
	// containerized agent's viewer socket cannot carry it either (D4).
	synth := NewSynthesizeReporter(cfgMgr)
	if viewer {
		srv.Handle(acpwire.MethodHostSynthesizeReport, func(context.Context, json.RawMessage) (any, error) {
			return nil, viewerLifecycleRefusal()
		})
	} else {
		srv.Handle(acpwire.MethodHostSynthesizeReport, synth.SynthesizeReport)
	}

	// host/verification_profiles serves the safe descriptors of the
	// user-global verification catalog and what this host can enforce (design
	// D1). Like synthesis it is a driver-only method: a viewer is refused it,
	// and it is absent from contract.ContainerViewerMethods so a containerized
	// agent's viewer socket cannot carry it either.
	verifyProfiles := NewVerificationProfilesReporter(cfgMgr)
	if viewer {
		srv.Handle(acpwire.MethodHostVerificationProfiles, func(context.Context, json.RawMessage) (any, error) {
			return nil, viewerLifecycleRefusal()
		})
	} else {
		srv.Handle(acpwire.MethodHostVerificationProfiles, verifyProfiles.Profiles)
	}

	// session/verification_run runs one approved profile against the exact
	// committed candidate of a bound session (design D1, D2). It is refused to a
	// viewer and to any request that does not name a session this agent owns.
	verifyRun := NewVerificationRunHandler(h.manager, cfgMgr)
	if viewer {
		srv.Handle(acpwire.MethodSessionVerificationRun, func(context.Context, json.RawMessage) (any, error) {
			return nil, viewerLifecycleRefusal()
		})
	} else {
		srv.Handle(acpwire.MethodSessionVerificationRun, verifyRun.Run)
	}

	// A marshal client's config/probe_provider and config/set_provider_key
	// reach the session's service; every other client keeps ConfigManager's
	// handlers unchanged (P3 R9).
	registerSettings(srv, settings, map[string]Handler{
		acpwire.MethodSetProviderKey: cfgMgr.SetProviderKey,
		acpwire.MethodProbeProvider:  cfgMgr.ProbeProvider,
	})

	srv.Handle("session/swarm_status", turns.SwarmStatus)
	srv.Handle("session/sdd_status", turns.SDDStatus)

	cmds := NewCommandManager(CommandManagerConfig{
		Lookup: func(sessionID string) (*CommandRuntime, bool) {
			rt, ok := manager.Get(sessionID)
			if !ok || rt == nil {
				return nil, false
			}
			return commandRuntimeFor(rt), true
		},
		HasActive: turns.HasActiveTurn,
		// This connection's notify: a headless command's mid-flight notice
		// (the /mcp auth authorization URL) reaches the client that asked.
		Notify: notify,
	})
	srv.Handle("session/hold", turns.Hold)

	mem := NewMemoryManager(MemoryManagerConfig{
		Lookup: func(sessionID string) (*MemoryRuntime, bool) {
			rt, ok := manager.Get(sessionID)
			if !ok || rt == nil {
				return nil, false
			}
			dbHandle, _ := rt.DB.(*db.DB)
			return &MemoryRuntime{DB: dbHandle, ProjectID: rt.ProjectID, State: rt.State}, true
		},
	})
	srv.Handle("session/memory_suggestions", mem.MemorySuggestions)
	srv.Handle("session/memory_promote", mem.MemoryPromote)
	srv.Handle("session/memory_confirm", mem.MemoryConfirm)
	srv.Handle("session/memory_set_confidence", mem.MemorySetConfidence)
	srv.Handle("session/agents_roster", mem.AgentsRoster)

	// Worktree setup is resolved per session, not here: the host never holds
	// a loaded config.Config (config is per-cwd, loaded inside app.StartRuntime
	// and carried on session.State), so isolateSession reads
	// State.Config.Worktree at the session/new call site in session.go. Setup
	// stays zero in this wiring.
	wtMgr := NewWorktreeManager(WorktreeManagerConfig{
		Lookup: func(sessionID string) (*WorktreeRuntime, bool) {
			rt, ok := manager.Get(sessionID)
			if !ok || rt == nil {
				return nil, false
			}
			return &WorktreeRuntime{State: rt.State, ProjectRoot: rt.State.Workspace().ProjectRoot}, true
		},
		KnownWorktrees: func(projectRoot string) []string {
			var out []string
			for _, rt := range manager.All() {
				if rt == nil || rt.State == nil {
					continue
				}
				ws := rt.State.Workspace()
				if ws.ProjectRoot == projectRoot && ws.ActiveRoot != ws.ProjectRoot {
					out = append(out, ws.ActiveRoot)
				}
			}
			return out
		},
	})
	srv.Handle("session/merge", wtMgr.Merge)
	srv.Handle("session/discard", wtMgr.Discard)
	srv.Handle("session/worktree_prune", wtMgr.Prune)

	exitMgr := NewExitManager(ExitManagerConfig{
		Lookup: func(sessionID string) (*ExitRuntime, bool) {
			rt, ok := manager.Get(sessionID)
			if !ok || rt == nil {
				return nil, false
			}
			return &ExitRuntime{State: rt.State, Dir: rt.State.Workspace().ActiveRoot}, true
		},
	})
	srv.Handle("session/commit", exitMgr.Commit)
	srv.Handle("session/verify", exitMgr.Verify)
	srv.Handle("session/commit_draft", exitMgr.CommitDraft)

	filesMgr := NewFilesManager(func(sessionID string) (*session.State, bool) {
		rt, ok := manager.Get(sessionID)
		if !ok || rt == nil || rt.State == nil {
			return nil, false
		}
		return rt.State, true
	})
	srv.Handle("session/files", filesMgr.Files)

	skillsMgr := NewSkillsManager(SkillsManagerConfig{
		Lookup: func(sessionID string) (*SkillsRuntime, bool) {
			rt, ok := manager.Get(sessionID)
			if !ok || rt == nil {
				return nil, false
			}
			trusted := rt.State != nil && rt.State.Trusted()
			return &SkillsRuntime{HomeDir: rt.HomeDir, WorkingDir: rt.WorkingDir, State: rt.State, Trusted: trusted}, true
		},
	})
	srv.Handle("session/skills_install_preview", skillsMgr.SkillsInstallPreview)
	srv.Handle("session/skills_install_confirm", skillsMgr.SkillsInstallConfirm)
	srv.Handle("session/skills_install_discard", skillsMgr.SkillsInstallDiscard)

	pluginsMgr := NewPluginsManager(PluginsManagerConfig{
		Lookup: func(sessionID string) (*PluginsRuntime, bool) {
			rt, ok := manager.Get(sessionID)
			if !ok || rt == nil {
				return nil, false
			}
			trusted := rt.State != nil && rt.State.Trusted()
			return &PluginsRuntime{HomeDir: rt.HomeDir, WorkingDir: rt.WorkingDir, Trusted: trusted}, true
		},
	})
	// The browser handlers serve a marshal client's notes, commands, browsers
	// and project reads on the session's service (P3 plan 7b decision 1). The
	// handlers every other client keeps are the managers' own, which
	// registerBrowsers routes to.
	browsers := NewBrowserManager(BrowserManagerConfig{Lookup: manager.Service})
	registerBrowsers(srv, browsers, map[string]Handler{
		acpwire.MethodCommand:               cmds.Command,
		acpwire.MethodCommandList:           cmds.CommandList,
		acpwire.MethodDiff:                  wtMgr.Diff,
		acpwire.MethodFile:                  filesMgr.File,
		acpwire.MethodMemoryList:            mem.MemoryList,
		acpwire.MethodMemoryDelete:          mem.MemoryDelete,
		acpwire.MethodPluginsList:           pluginsMgr.PluginsList,
		acpwire.MethodPluginsInstallScan:    pluginsMgr.PluginsInstallScan,
		acpwire.MethodPluginsInstallConfirm: pluginsMgr.PluginsInstallConfirm,
		acpwire.MethodPluginsInstallDiscard: pluginsMgr.PluginsInstallDiscard,
		acpwire.MethodPluginsRemove:         pluginsMgr.PluginsRemove,
		acpwire.MethodSkillsList:            skillsMgr.SkillsList,
		acpwire.MethodSkillsLoad:            skillsMgr.SkillsLoad,
		acpwire.MethodSkillsRemove:          skillsMgr.SkillsRemove,
	})

	// The suggestion handlers serve a marshal client's project suggestion
	// ledger on the session's service. They are new-only: no older peer
	// serves them, so registerSuggestions gives them no marshalOr branch and
	// no entry in others.
	suggestions := NewSuggestionManager(SuggestionManagerConfig{Lookup: manager.Service})
	registerSuggestions(srv, suggestions)

	// The preference handlers serve a marshal client's host-local preference
	// ledger on the session's service. They are new-only, as the suggestion
	// handlers are: no older peer serves them, so registerPreferences gives
	// them no marshalOr branch and no entry in others.
	prefMgr := NewPreferenceManager(PreferenceManagerConfig{Lookup: manager.Service})
	registerPreferences(srv, prefMgr)

	// session/command runs a slash command, and a command can start independent
	// work of its own. It is registered here, after the fence above ran, so it
	// is fenced by name: a submission after the fence is refused with the typed
	// daemon_draining rather than reaching a handler that starts a run (durable
	// restart, plan 2 task 2).
	h.fenceDrainMethod(srv, acpwire.MethodCommand)
	// session/hooks can retry a blocked completion, which starts agent work
	// of its own once the release gate admits execution: fence it by name too
	// so a retry submitted after a drain cannot start outside the gate.
	h.fenceDrainMethod(srv, acpwire.MethodHooks)

	// Follow-ups doc item #5: this used to overwrite the manager's
	// single canceller on every connection, so a turn that outlived a
	// previous connection's bounded shutdown wait became uncancellable
	// through the manager. The host-level canceller (registered once)
	// fans out to this chain entry instead. A viewer stays out of the
	// chain (P4 D2): its connection is not the project's driver, and its
	// manager is torn down with it.
	if !viewer {
		h.addTurnCanceller(func(ctx context.Context, sessionID string) error {
			err := turns.CancelAndWait(ctx, sessionID)
			skillsMgr.CloseSession(sessionID)
			pluginsMgr.CloseSession(sessionID)
			return err
		})
	}

	// The work controller is per-connection: its forwarders (Task 22) push
	// work_state updates to this connection's sink and must stop with it.
	// The status, sheet, request and settings managers' forwarders push
	// session_status, sheet, pending_requests and session_config the same way.
	// The child approval collectors are per-connection too: they answer
	// through this connection's permission bridge, so they end with it.
	return func() {
		turns.CloseChildApprovals()
		// A run follower reports one session's service runs to this
		// connection, so it ends with it too (P5).
		turns.CloseFollowers()
		works.Close()
		statuses.Close()
		sheets.Close()
		requests.Close()
		settings.Close()
		controls.Close()
		ends.Close()
		if viewer {
			// A viewer's teardown stops its stack loops and run watchers: their
			// idle loops run on context.Background() and would otherwise
			// outlive the connection (P4 D2).
			turns.Close()
		}
	}
}

// commandRuntimeFor projects a live runtime onto the per-session slice the
// CommandManager needs.
//
// OpenStore hands the headless /mcp auth flow the store opener the session's
// owning runtime selected (app.Runtime.AuthResolver — the same resolver that
// built the provider, its refresh worker and the MCP managers), so tokens are
// written where the rest of that runtime reads them, and a runtime started
// with an injected resolver never reaches the real OS keychain. A runtime
// built without one (a test/embedded Runtime literal) leaves the field nil and
// the manager's documented fallback applies.
func commandRuntimeFor(rt *app.Runtime) *CommandRuntime {
	crt := &CommandRuntime{
		State:        rt.State,
		Registry:     rt.CommandRegistry,
		ReloadConfig: rt.ConfigReloader,
	}
	if auth := rt.AuthResolver; auth != nil {
		crt.OpenStore = func() (credentials.Store, error) { return auth.OpenStore("marshal") }
	}
	// The headless /learn command runs on the session's service seam, so it
	// sees the same tool-free drafting call and repository view the TUI and
	// Studio do.
	crt.Learn = func(ctx context.Context, params acpwire.LearnParams) (acpwire.LearnResult, error) {
		deps := rt.ServiceDeps(ctx)
		_, sess := service.New(deps)
		return sess.Learn(ctx, params)
	}
	return crt
}

// serveConn serves a single connection. It creates a fresh Server, wires
// the host's managers to it, attaches the sink, and serves until the
// connection closes or ctx is cancelled. On return the sink is detached
// so notifications are dropped until the next connection attaches. The
// connection's canceller stays in the host chain: a turn that outlives
// the connection must remain cancellable (follow-ups doc item #5).
func (h *agentHost) serveConn(ctx context.Context, stdin io.Reader, stdout io.Writer) error {
	return h.serveConnWith(ctx, stdin, stdout, nil)
}

// serveConnWith is serveConn with configure applied to the connection's server
// before its handlers are registered; serveConn passes nil.
func (h *agentHost) serveConnWith(ctx context.Context, stdin io.Reader, stdout io.Writer, configure func(*Server)) error {
	opts := []ServerOption{WithLogger(h.log)}
	if h.listening {
		// A turn outlives the connection that sent its prompt: the handler runs
		// on this host's lifetime, so the session keeps working while nothing
		// is attached and the next connection collects the outcome with
		// session/turn (fast restart, R2). A stdio agent's connection is its
		// life, so it keeps today's behaviour.
		opts = append(opts, WithDurableHandlers(ctx, acpwire.MethodPrompt))
	}
	srv := NewServer(stdin, stdout, opts...)
	if configure != nil {
		configure(srv)
	}
	// The host's ask hub sends outbound asks through whichever control
	// connection is attached; a viewer's asks stay on its own connection.
	if h.asks != nil {
		h.asks.attach(srv)
		defer h.asks.detach(srv)
	}
	h.conn.Store(srv)
	defer h.conn.Store(nil)
	// The liveness flag inerting this connection's watch-resume binding on
	// teardown: after the connection dies the flag goes false, so a stale
	// binding on the Runtime cannot start a turn.
	alive := &atomic.Bool{}
	alive.Store(true)
	cleanup := h.registerHandlers(srv, alive, h.sink.Notify, false)
	defer cleanup()
	h.sink.Set(srv.Notify)
	defer h.sink.Clear()
	// A connection's watch-resume binding is gated on this connection's
	// liveness, so its death leaves the hook inert. On a host that serves
	// viewers the session's own binding goes back (review A1), or a driver
	// connection cycle would silence every later detached wake. Declared
	// before the liveness defer, so it runs after it.
	defer h.manager.RebindDetachedResume()
	defer alive.Store(false)
	return srv.Serve(ctx)
}

// close tears down every session with a bounded timeout, then drops every
// project hold the host kept.
func (h *agentHost) close(ctx context.Context) error {
	err := h.manager.CloseAll(ctx)
	if h.holds != nil {
		h.holds.releaseAll()
	}
	return err
}
