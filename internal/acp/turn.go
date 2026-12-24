package acp

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"marshal/internal/acp/service"
	"marshal/internal/acpwire"
	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/extagent"
	"marshal/internal/interaction"
	"marshal/internal/llm/routing"
	"marshal/internal/oauth"
	"marshal/internal/pipeline"
	"marshal/internal/pubsub"
	"marshal/internal/repo/changedfiles"
	"marshal/internal/repo/gitinfo"
	"marshal/internal/strutil"
	"marshal/internal/tools/registry"
	"marshal/internal/viewmodel"
	"marshal/internal/watch"
)

// PromptTurnParams is the JSON-RPC body for session/prompt.
type PromptTurnParams struct {
	SessionID string         `json:"sessionId"`
	Prompt    []ContentBlock `json:"prompt"`
	// Driver is the trusted Factory dispatch attribution a supervising
	// connection (the bridge or an owning marshal client) may carry on
	// session/prompt. A viewer's input carrying metadata is refused.
	Driver *acpwire.UsageDriver `json:"driver,omitempty"`
	// TurnRoute is the route this one turn runs on, carried by a supervising
	// connection for a Factory turn admitted on one route of an approved
	// provider pool: it replaces the session's own route for this turn only,
	// so the session keeps its identity (factory provider pools design). A
	// viewer's prompt carrying one is refused.
	TurnRoute *acpwire.TurnRouting `json:"turnRoute,omitempty"`
}

// PromptTurnResult is the JSON-RPC result for session/prompt.
type PromptTurnResult struct {
	StopReason string `json:"stopReason"`
}

// SwarmStartParams is the JSON-RPC body for session/swarm_start.
type SwarmStartParams struct {
	SessionID string `json:"sessionId"`
	Goal      string `json:"goal"`
}

// SwarmCastEntry is one role in the SwarmTurnResult's post-run cast list.
type SwarmCastEntry struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

// SwarmTurnResult is the JSON-RPC result for session/swarm_start.
type SwarmTurnResult struct {
	StopReason string           `json:"stopReason"`
	Cast       []SwarmCastEntry `json:"cast,omitempty"`
}

// RunnerFunc is the per-turn execution surface. Decoupling the turn
// manager from *agent.Runner keeps the ACP package free of the
// provider/tool/registry/policy dependency chain and lets unit tests stub
// turns in a few lines.
type RunnerFunc func(ctx context.Context, prompt string) error

// AgentRunner is the swarm/SDD execution surface. Its method set matches
// app.PipelineRunner structurally, so *swarm.Orchestrator and
// PipelineFactory-built runners (both sourced from app.Runtime) satisfy it
// without internal/acp importing internal/app — the same decoupling
// RunnerFunc already gives regular turns.
type AgentRunner interface {
	Run(ctx context.Context, goal string) error
	SetForceClass(class string)
	AnswerGate(answer string)
}

// TurnRuntime is the per-session slice of state the turn manager needs.
type TurnRuntime struct {
	SessionID string
	BeginWork func(context.Context) (context.Context, func(), error)
	Run       RunnerFunc
	Events    *pubsub.Broker[session.Event]
	// SetInteraction applies one validated interaction patch and returns the
	// committed tuple. It is the only interaction mutation the transport
	// performs: the runtime validates, commits and projects the patch, so ACP
	// makes no policy decision and calls no runner setter. Nil means the
	// runtime does not support interaction changes, so a request fails closed.
	SetInteraction func(interaction.Patch) (interaction.State, error)
	// InteractionState reads the session's committed interaction tuple. The
	// second result is false when the runtime cannot report one, which fails a
	// read closed rather than inventing a state.
	InteractionState func() (interaction.State, bool)
	// SetEffort applies a session-level reasoning-effort override (an empty
	// level clears it) and reports when it takes effect. Nil means the
	// runtime does not support effort changes.
	SetEffort func(level string) (string, error)
	// ApplyTurnRoute routes the turn about to run on one canonical model
	// reference and effort, and returns the release that puts the session's
	// own route back. Nil means the runtime cannot route a turn on its own
	// route, so a turn that names one fails closed.
	ApplyTurnRoute func(route acpwire.TurnRouting) (func(), error)
	// AccessRequest returns the typed capability request waiting for a
	// decision, if any. Nil means the runtime cannot present one.
	AccessRequest func() (session.AccessRequest, bool)
	// ResolveAccess validates and settles a capability choice, applying it
	// before the waiting tool is acknowledged. Nil means the runtime cannot
	// apply one, so a request fails closed.
	ResolveAccess func(session.AccessChoice) (session.AccessResult, error)
	// Steer enqueues a mid-turn steering message, consumed by the runner
	// at its next loop-top. Nil means the runtime does not support steering.
	Steer func(text string)
	// SteeringSnapshot reads the session's live Send now snapshot (active
	// turn, supported controller, current operation, pending count). Nil
	// means the runtime cannot report one, so Send now fails closed.
	SteeringSnapshot func() session.SteeringSnapshot
	// SendNow accepts one Send now request through the session's own service
	// and returns its accepted receipt. Nil means the runtime does not
	// support Send now.
	SendNow func(session.SendNowRequest) (session.SteeringReceipt, error)
	// State is the session's shared state, needed for reading swarm/SDD
	// progress and gate status. Never nil for a runtime built by
	// SessionManager; tests may still construct a TurnRuntime with a nil
	// State when they don't exercise a path that reads it.
	State *session.State
	// SwarmRunner runs a swarm turn for a goal. Nil when swarm is unavailable.
	SwarmRunner AgentRunner
	// PipelineFactory builds a plan-execution runner for one plan path. The
	// overrides map carries per-run role→preset overrides from the castlist;
	// nil when no overrides are set. Nil when plan execution is unavailable.
	PipelineFactory func(planPath string, overrides map[routing.AgentRole]string) AgentRunner
	// WatchResumeEnabled reads the config gate at wake time. Nil-safe:
	// a runtime that doesn't supply it never resumes (tests). Set by the
	// host's Lookup closure from rt.State.Config.Watch.ResumeEnabled (the
	// same live source the TUI wake reads).
	WatchResumeEnabled func() bool
	// WatchResumeGatePending reports whether a human gate is pending
	// (SDD). Nil means never gated.
	WatchResumeGatePending func() bool
	// DB and ProjectID locate the session's turn_metrics rows for the
	// telemetry usage section. A nil DB omits it.
	DB        *db.DB
	ProjectID int64
}

// Lookup returns the runtime registered for an ACP session id.
type Lookup func(sessionID string) (*TurnRuntime, bool)

// NotifyFunc is the JSON-RPC notification sink.
type NotifyFunc func(method string, params any) error

// TurnManagerConfig wires a TurnManager to external dependencies.
type TurnManagerConfig struct {
	Lookup Lookup
	// Reads resolves a session for the transcript reads (session/stack,
	// session/stack_node and the idle loop): its state and events, whether or
	// not its runner is built. Nil means Lookup.
	Reads     Lookup
	Notify    NotifyFunc
	Perms     PermissionClient
	Questions QuestionClient
	// Marshal reports whether the connection's client declared the marshal
	// capability. Nil reports false.
	Marshal func() bool
	// Viewer reports whether this connection serves a viewer (a screen
	// attached to a session) rather than the supervising client. A viewer's
	// prompt carrying driver metadata is refused.
	Viewer bool
	// Service resolves a session's service, for the follower and for a
	// cancel that reaches a followed run. Nil disables both.
	Service func(sessionID string) (*service.Session, bool)
	// Drain is the process's admission gate, so a wake this manager delivers
	// runs under the reservation its watch issued rather than as independent
	// work (durable restart, plan 2 task 3). Nil disables that: an embedded
	// session with no owner keeps ordinary admission.
	Drain *drainGate
	// Turns is the host's record of the turns it is running and of the last
	// one each session finished. It outlives every connection, so session/turn
	// answers on any of them and a cancel arriving on the next connection still
	// reaches a turn that outlived the one that started it (fast restart, R2).
	// Nil gives the manager a ledger of its own, which is what a test or an
	// embedded session wants.
	Turns *turnLedger
	// Origin is the connection this manager was built for, and ConnOwner
	// reports the one the host serves now. A turn that ends when they differ
	// ended with its prompt's answer already lost, so its end is announced as a
	// session/update instead. Both nil means never announce.
	Origin    *Server
	ConnOwner func() *Server
}

// Turn-stop causes. An explicit cancellation is a request to stop the
// conversation work the turn still owns, and the cause string is the evidence a
// stopped execution and a postmortem report explain it with — so it is fixed
// here rather than composed per call site.
const (
	// cancelCause is what session/cancel records: this turn specifically.
	cancelCause = "turn stop requested"
	// cancelAndWaitCause is what CancelAndWait records. Its only production
	// caller is the session lifecycle (close, close-all, and the
	// load/resume/delete replacement path), and the runtime's own
	// end-of-conversation stop records the same words.
	cancelAndWaitCause = "conversation ended"
)

// activeTurn tracks a single in-flight turn for one session. At most one
// activeTurn may exist per session ID; the slot is reserved atomically
// when PromptTurn starts and deleted when the Turn completes.
type activeTurn struct {
	cancel          context.CancelFunc
	done            chan struct{}
	clientCancelled atomic.Bool
	settled         atomic.Bool // runner finished; slot remains reserved through cleanup

	// id is the turn slot's opaque identity, independent of the session's
	// own steering turn id. An active-but-unsupported controller reports this
	// as its turnId so a client can tell it apart from nothing at all without
	// ever receiving a control token it could steer.
	id string

	// state is the session whose stop group this turn registers. It is
	// captured before the slot is published so an explicit cancel can still
	// reach the command service after the runtime has been detached from the
	// session manager, which is exactly what close and replacement do: they
	// detach first, then cancel.
	state *session.State
	// turnID is the turn's identity for the whole of its life: the session's
	// own stop-group identity when it has one, the slot's otherwise. It is what
	// session/turn reports before and after the reconnect (fast restart, R2).
	turnID string
	// stopGroup is the turn's registered stop group, published once the turn
	// actually starts. Nil until then (and forever when the runtime has no
	// state), which is how a cancel tells "nothing to target yet" apart from
	// "target this turn".
	stopGroup atomic.Pointer[session.TurnStopToken]
}

// TurnManager dispatches session/prompt and session/cancel. At most one
// prompt may run per session; different sessions may run concurrently.
type TurnManager struct {
	lookup Lookup
	// reads resolves a session for the transcript reads, whether or not its
	// runner is built. It is lookup unless the config gave another (P3 R4).
	reads   Lookup
	notify  NotifyFunc
	perms   PermissionClient
	bridge  *PermissionBridge
	qbridge *QuestionBridge
	// marshal reports whether the connection's client declared the marshal
	// capability; it selects the stack flush cadence. Nil reports false.
	marshal func() bool
	// viewer marks a viewer connection, whose prompt may not carry driver
	// metadata. The supervising connection's prompt may.
	viewer bool
	// drain is the process's admission gate, so a wake this manager delivers
	// runs under the reservation its watch issued (durable restart, plan 2 task
	// 3). Nil is an embedded session with no owner: its work keeps ordinary
	// admission.
	drain *drainGate

	activeTurnsMu sync.Mutex
	activeTurns   map[string]*activeTurn

	// pipelineRunnersMu guards pipelineRunners, tracking the in-flight SDD
	// runner (and the plan path it was built for) per session so
	// SDDAnswer can resume the same instance a human gate paused.
	pipelineRunnersMu sync.Mutex
	pipelineRunners   map[string]*sddRun

	// baseRefsMu guards baseRefs, the per-session fixed diff base for
	// session_telemetry's changed-files section — computed once on first
	// use and cached, mirroring the TUI's railBaseRef (fixed at
	// construction, not recomputed against current HEAD on every refresh,
	// since SDD/swarm runs make commits mid-session).
	baseRefsMu sync.Mutex
	baseRefs   map[string]string

	// stacksMu guards per-session stack projectors (foundation spec §5).
	stacksMu sync.Mutex
	stacks   map[string]*stackProjector

	// busyMu guards clientBusy, the busy flag each connection's client set per
	// session: the flag every stack of that session is projected with for this
	// connection, in place of the agent's own rule (P3 R4).
	busyMu     sync.Mutex
	clientBusy map[string]bool
	// busySet records the sessions whose flag a client actually sent, which
	// "projected with false" cannot express.
	busySet map[string]bool

	// fences holds the live fences of this connection's event forwarders, by
	// session. The response barrier asks them to confirm that the updates
	// their events produced are written before a call returns (P3 R2).
	fences fenceSet

	// runMu guards the run-detail state behind session/run and run_progress:
	// which sessions a client watches, the hash of the last detail sent, and
	// the last non-empty swarm progress (the live copy is cleared at run end).
	// usageMu guards usageHW, the per-session high-water mark of turn_metrics
	// IDs already sent as telemetry usage rows.
	usageMu sync.Mutex
	usageHW map[string]int64

	runMu     sync.Mutex
	runActive map[string]bool
	runHashes map[string]uint64
	lastSwarm map[string]session.SwarmProgress

	// childMu guards childApprovals, the per-session child-only approval
	// collectors. Each lives for the captured runtime's lifetime — not a
	// single turn's — so a pipeline/background child approval stays
	// answerable after the parent's turn ends.
	childMu        sync.Mutex
	childApprovals map[string]*childApprovals

	// followMu guards followers, the per-session run followers this
	// connection started (P5): each reports its session's service runs to
	// this connection, started before their first event and ended after
	// their last.
	followMu  sync.Mutex
	followers map[string]*runFollower
	// service resolves a session's service, for the follower and for a
	// cancel that reaches a followed run. Nil disables both.
	service func(sessionID string) (*service.Session, bool)

	// cancelTimeout overrides cancelWait for testing; zero means use the
	// default const. Access is safe without a mutex because it is set
	// only during construction and read only in CancelAndWait.
	cancelTimeout time.Duration

	// turns records each session's running turn and its last finished one. It
	// is the host's when the config supplied one, so a turn that outlived its
	// connection is found from the next one (fast restart, R2), and the
	// manager's own otherwise. Never nil.
	turns *turnLedger
	// origin is the connection this manager was built for; connOwner reports
	// the one the host serves now. A turn that ends after its connection was
	// replaced announces its end through the new one (R2).
	origin    *Server
	connOwner func() *Server
}

// sddRun is one session's in-flight (possibly gated) SDD run.
type sddRun struct {
	runner   AgentRunner
	planPath string
}

func NewTurnManager(cfg TurnManagerConfig) *TurnManager {
	if cfg.Lookup == nil {
		panic("acp: TurnManagerConfig.Lookup is required")
	}
	if cfg.Notify == nil {
		panic("acp: TurnManagerConfig.Notify is required")
	}
	tm := &TurnManager{
		lookup:          cfg.Lookup,
		reads:           cfg.Reads,
		notify:          cfg.Notify,
		perms:           cfg.Perms,
		marshal:         cfg.Marshal,
		viewer:          cfg.Viewer,
		activeTurns:     map[string]*activeTurn{},
		pipelineRunners: map[string]*sddRun{},
		baseRefs:        map[string]string{},
		stacks:          map[string]*stackProjector{},
		usageHW:         map[string]int64{},
		runActive:       map[string]bool{},
		runHashes:       map[string]uint64{},
		lastSwarm:       map[string]session.SwarmProgress{},
		childApprovals:  map[string]*childApprovals{},
		followers:       map[string]*runFollower{},
		service:         cfg.Service,
		clientBusy:      map[string]bool{},
		busySet:         map[string]bool{},
		drain:           cfg.Drain,
		turns:           cfg.Turns,
		origin:          cfg.Origin,
		connOwner:       cfg.ConnOwner,
	}
	if tm.turns == nil {
		// A manager built without the host's ledger still answers session/turn
		// and still lets its own cancel reach its own turn: a test and an
		// embedded session get the same surface without a host to share it with.
		tm.turns = newTurnLedger()
	}
	if cfg.Perms != nil {
		tm.bridge = NewPermissionBridge(cfg.Perms)
	}
	if cfg.Questions != nil {
		tm.qbridge = NewQuestionBridge(cfg.Questions)
	}
	return tm
}

// isMarshal reports whether the connection's client declared the marshal
// capability. A marshal client's requests are the request mirror's (P3 R5).
func (m *TurnManager) isMarshal() bool {
	return m.marshal != nil && m.marshal()
}

// fenceSession waits until every forwarder for sessionID has written the
// updates for the events published before it was asked (P3 R2). A session with
// no forwarder returns at once.
func (m *TurnManager) fenceSession(ctx context.Context, sessionID string) {
	m.fences.wait(ctx, sessionID)
}

// messageUpdate projects a session.Message into a session/update body.
// User messages become user_message_chunk; assistant and system messages
// become agent_message_chunk. The content is always {type:"text", text:…}.
//
// A salvaged message (e.g. one flagged "unverified" because the model never
// made a tool call despite being asked to — see the grounding check in
// agent.Runner.RunTask) is marked with a leading bracketed note, the same
// signal the TUI renders as a "salvaged" badge (transcript.go:
// renderFinalAnswer). ACP has no separate metadata channel for this in v1,
// so folding it into the plain text is the only way an ACP client sees it
// at all — without this, a fabricated-but-flagged answer and a genuine one
// are wire-identical to any ACP client.
func messageUpdate(msg session.Message) map[string]any {
	kind := "user_message_chunk"
	if msg.Role == session.RoleAssistant || msg.Role == session.RoleSystem {
		kind = "agent_message_chunk"
	}
	text := msg.Content
	if msg.Salvaged {
		note := "salvaged"
		if msg.SalvageReason != "" {
			note += " · " + msg.SalvageReason
		}
		text = "[" + note + "] " + text
	}
	return map[string]any{
		"kind": kind,
		"content": map[string]any{
			"type": "text",
			"text": text,
		},
	}
}

// turnProjection carries per-turn state used to project session events into
// wire updates: the accumulated thinking text (for deltas) and the most
// recent active tool call (for correlating tool_call_update with tool_call).
type turnProjection struct {
	lastThinking string
	lastToolID   string
	lastToolName string
	// announced maps tool-call IDs already sent as running to the args sent, so the
	// re-publish that follows one of several concurrent calls ending does
	// not announce a still-running call a second time.
	announced map[string]string
}

// toolTextCap bounds args/output text in tool_call wire events.
const toolTextCap = 4096

// capToolText truncates s to toolTextCap runes with a visible suffix.
// Rune-aware so multi-byte UTF-8 sequences are never split.
func capToolText(s string) string {
	if len([]rune(s)) <= toolTextCap {
		return s
	}
	return strutil.Truncate(s, toolTextCap, false) + "… (truncated)"
}

// eventToSessionUpdate projects a session event into a session/update
// envelope body. Returns (nil, false) for internal events that should not
// be forwarded. Thinking updates compute the delta from the previous value;
// tool_call/tool_call_update come from active-tool and audit events. The
// caller's projection is updated in place.
func eventToSessionUpdate(ev pubsub.Event[session.Event], proj *turnProjection) (map[string]any, bool) {
	switch ev.Type {
	case session.EventMessageAdded:
		if ev.Payload.Message != nil {
			// Skill bodies are model context, not user-facing text;
			// forwarding them would dump the full skill file into the
			// client's transcript. The compact ContentTypeSkill tag
			// still goes through as the visible trace of the load.
			if ev.Payload.Message.ContentType == session.ContentTypeSkillBody {
				return nil, false
			}
			return messageUpdate(*ev.Payload.Message), true
		}
	case session.EventThinkingChanged:
		if ev.Payload.Thinking != nil {
			reasoning := ev.Payload.Thinking.Reasoning
			delta := reasoning
			if proj.lastThinking != "" && strings.HasPrefix(reasoning, proj.lastThinking) {
				delta = reasoning[len(proj.lastThinking):]
			}
			proj.lastThinking = reasoning
			if delta != "" {
				return map[string]any{
					"kind": "agent_thought_chunk",
					"content": map[string]any{
						"type": "text",
						"text": delta,
					},
				}, true
			}
			return nil, false
		}
	case session.EventActiveToolChanged:
		if ev.Payload.ActiveTool != nil {
			atc := ev.Payload.ActiveTool
			// The runner's real call ID pairs a running call with its result
			// exactly, including for concurrent calls. The name+time guess is
			// only for sources that carry no ID.
			id := atc.ToolCallID
			if id == "" {
				id = fmt.Sprintf("%s-%d", atc.Name, atc.StartedAt.UnixNano())
			} else {
				id = scopedToolCallID(atc.StepID, id)
			}
			proj.lastToolID = id
			proj.lastToolName = atc.Name
			if proj.announced == nil {
				proj.announced = map[string]string{}
			}
			// Re-send only when the args changed: an agent.await countdown is
			// a deliberate update under the same ID, a repeated publish is not.
			if prev, seen := proj.announced[id]; seen && prev == atc.Args {
				return nil, false
			}
			proj.announced[id] = atc.Args
			return map[string]any{
				"kind":       "tool_call",
				"toolCallId": id,
				"toolName":   atc.Name,
				"args":       capToolText(atc.Args),
				"status":     "running",
			}, true
		}
	case session.EventAuditAdded:
		if ev.Payload.Audit != nil {
			ae := ev.Payload.Audit
			status := "done"
			if ae.Error != "" {
				status = "error"
			}
			id := ae.ToolCallID
			if id != "" {
				id = scopedToolCallID(ae.StepID, id)
			}
			if id == "" {
				id = proj.lastToolID
				if id == "" || ae.ToolName != proj.lastToolName {
					id = fmt.Sprintf("%s-%d", ae.ToolName, ae.Timestamp.UnixNano())
				}
			}
			// The call is finished; some providers reuse IDs like call_0, so a
			// later call under the same ID must announce itself again.
			delete(proj.announced, id)
			output := ae.ResultContent
			if output == "" {
				output = ae.ResultSummary
			}
			if status == "error" && output == "" {
				output = ae.Error
			}
			return map[string]any{
				"kind":       "tool_call_update",
				"toolCallId": id,
				"status":     status,
				"output":     capToolText(output),
			}, true
		}
	case session.EventEffortChanged:
		if ev.Payload.Effort == nil {
			return nil, false
		}
		return map[string]any{
			"kind":        "effort_changed",
			"effort":      ev.Payload.Effort.Effective,
			"pending":     ev.Payload.Effort.Pending,
			"appliesFrom": ev.Payload.Effort.AppliesFrom,
		}, true
	case session.EventHoldChanged:
		return map[string]any{"kind": "hold", "held": ev.Payload.Held}, true
	case session.EventSteeringState:
		// Additive: a client that predates Send now ignores the new kind. The
		// snapshot is already a deep copy; the wire projection copies it again
		// so a subscriber's mutation cannot reach the event.
		if ev.Payload.Steering != nil {
			return steeringStateUpdate(*ev.Payload.Steering), true
		}
	case session.EventSteeringReceipt:
		// Additive, and the final delivery/undelivered receipt is published
		// through this same path before the turn's event stream closes: the
		// turn loop drains buffered events after the runner returns and before
		// finishTurn, so a client always observes the settled status.
		if ev.Payload.SteeringReceipt != nil {
			return steeringReceiptUpdate(*ev.Payload.SteeringReceipt), true
		}
	case session.EventPendingSkillGateChanged:
		// The gate reaches the client through the permission request
		// bridge, not as a transcript update.
		return nil, false
	}
	return nil, false
}

// steeringStateUpdate builds the additive session/update body for one snapshot.
// It carries the same fields as acpwire.SteeringState, flattened under the
// update's own "kind" so a client reads them without a nested object.
func steeringStateUpdate(snap session.SteeringSnapshot) map[string]any {
	w := viewmodel.SteeringStateOf(snap)
	update := map[string]any{
		"kind":         "steering_state",
		"version":      w.Version,
		"turnId":       w.TurnID,
		"active":       w.Active,
		"supported":    w.Supported,
		"held":         w.Held,
		"pendingCount": w.PendingCount,
	}
	if w.OperationID != "" {
		update["operationId"] = w.OperationID
	}
	if w.OperationKind != "" {
		update["operationKind"] = w.OperationKind
	}
	return update
}

// steeringReceiptUpdate builds the additive session/update body for one receipt.
func steeringReceiptUpdate(rec session.SteeringReceipt) map[string]any {
	w := viewmodel.SteeringReceiptOf(rec)
	update := map[string]any{
		"kind":      "steering_receipt",
		"version":   w.Version,
		"requestId": w.RequestID,
		"turnId":    w.TurnID,
		"status":    w.Status,
	}
	if w.OperationID != "" {
		update["operationId"] = w.OperationID
	}
	if len(w.Outcomes) > 0 {
		update["outcomes"] = w.Outcomes
	}
	return update
}

// scopedToolCallID makes a provider's call ID unique across the session. Some
// providers number each response's calls from zero (ollama-0, ollama-1, …), so
// a bare ID would let a later step's first call replace an earlier card in the
// client. The step is the scope: IDs are unique within one response.
func scopedToolCallID(step int64, id string) string {
	if step == 0 {
		return id
	}
	return fmt.Sprintf("s%d:%s", step, id)
}

// HasActiveTurn reports whether sessionID currently has an in-flight
// prompt turn. Used by CommandManager to reject session/command while a
// turn is running, the same way the TUI disables command dispatch while
// the agent is busy.
func (m *TurnManager) HasActiveTurn(sessionID string) bool {
	m.activeTurnsMu.Lock()
	defer m.activeTurnsMu.Unlock()
	_, ok := m.activeTurns[sessionID]
	return ok
}

// PromptTurn drives a single agent turn for the named session. It looks
// up the runtime, normalises the prompt, and delegates to runTurn.
//
// If a turn is already running for the same session, the duplicate is
// rejected with a serverError (-32000) and the first turn is unaffected.
func (m *TurnManager) PromptTurn(ctx context.Context, params json.RawMessage) (any, error) {
	var p PromptTurnParams
	if len(params) > 0 {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, fmt.Errorf("acp: parse session/prompt params: %w", err)
		}
	}
	if p.SessionID == "" {
		return nil, fmt.Errorf("acp: session/prompt requires sessionId")
	}
	// The supervising connection may attribute its turn to Factory work; a
	// viewer's prompt carrying metadata is refused rather than silently charged
	// to an effect. The trusted metadata travels on the turn's context so the
	// runner's metrics row carries it (a manual prompt carries none).
	if p.Driver != nil && !p.Driver.IsZero() {
		if m.viewer {
			return nil, invalidParamsError("driver metadata is not accepted from a viewer")
		}
		ctx = acpwire.WithUsageDriver(ctx, *p.Driver)
	}

	// Normalise content blocks into a flat prompt string.
	prompt, err := normalizePrompt(p.Prompt)
	if err != nil {
		return nil, err
	}

	rt, ok := m.lookup(p.SessionID)
	if !ok {
		return nil, fmt.Errorf("acp: unknown session: %s", p.SessionID)
	}

	// A turn a provider pool admitted on its own route runs on that route
	// while the session keeps its own: the route is applied for this turn
	// only, resolved at the boundary, and cleared when the turn settles
	// (factory provider pools design). A viewer cannot name one.
	if p.TurnRoute != nil && p.TurnRoute.Model != "" {
		if m.viewer {
			return nil, invalidParamsError("turn routing is not accepted from a viewer")
		}
		if rt.ApplyTurnRoute == nil {
			return nil, invalidParamsError("this session cannot run a turn on its own route")
		}
		release, err := rt.ApplyTurnRoute(*p.TurnRoute)
		if err != nil {
			return nil, invalidParamsError("%v", err)
		}
		defer release()
	}

	return m.runTurn(ctx, p.SessionID, rt, rt.Run, prompt, resultOrError)
}

// turnActive reports whether sessionID currently has an in-flight turn.
func (m *TurnManager) turnActive(sessionID string) bool {
	m.activeTurnsMu.Lock()
	defer m.activeTurnsMu.Unlock()
	_, active := m.activeTurns[sessionID]
	return active
}

// SwarmStart handles session/swarm_start. Like session/prompt, this call is
// synchronous and blocks until the run finishes or is cancelled via
// session/cancel from another in-flight request; Cast reflects the final
// role roster read from session state after the run completes, not a live
// preflight snapshot.
func (m *TurnManager) SwarmStart(ctx context.Context, params json.RawMessage) (any, error) {
	var p SwarmStartParams
	if len(params) > 0 {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, fmt.Errorf("acp: parse session/swarm_start params: %w", err)
		}
	}
	if p.SessionID == "" {
		return nil, fmt.Errorf("acp: session/swarm_start requires sessionId")
	}
	if strings.TrimSpace(p.Goal) == "" {
		return nil, invalidParamsError("session/swarm_start requires a non-empty goal")
	}

	rt, ok := m.lookup(p.SessionID)
	if !ok {
		return nil, fmt.Errorf("acp: unknown session: %s", p.SessionID)
	}
	if rt.SwarmRunner == nil {
		return nil, serverErrorf("session %s does not support swarm runs", p.SessionID)
	}

	res, err := m.runTurn(ctx, p.SessionID, rt, RunnerFunc(rt.SwarmRunner.Run), p.Goal, resultOrError)
	if err != nil {
		return nil, err
	}
	ptr := res.(PromptTurnResult)
	result := SwarmTurnResult{StopReason: ptr.StopReason}
	if rt.State != nil {
		for _, r := range rt.State.SwarmProgress().Roles {
			result.Cast = append(result.Cast, SwarmCastEntry{Name: r.Name, Status: string(r.Status)})
		}
	}
	return result, nil
}

// forwarderOptions is what differs between the forwarders runTurn and the
// follower build.
type forwarderOptions struct {
	// failed is called when a bridge call fails for a reason other than
	// the prompt's own settlement. runTurn cancels its turn; the follower
	// logs.
	failed func()
	// followed marks the follower's forwarder: no prompt is ever answered
	// for lack of a bridge (decision 5).
	followed bool
}

// turnForwarder is runTurn's forward closure as a value both runTurn and the
// follower build (decision 4). It holds what the closure captured: the
// manager, the session, the runtime the prompts' RPCs derive their contexts
// from, the forwarder's own context, the turn's projection, the options that
// differ between its two builders, and the three once-per-identity guards.
type turnForwarder struct {
	m         *TurnManager
	sessionID string
	rt        *TurnRuntime
	// ctx is the forwarder's context: runTurn's turn context, which parents
	// each prompt's outbound RPC and the access resolution.
	ctx  context.Context
	proj *turnProjection
	opts forwarderOptions

	// turnAnswered guards the pending-question send so the unanswered
	// answer is delivered at most once per question identity (F-BUG-51).
	turnAnswered sync.Map

	// turnGateAnswered guards the skill-gate permission request so a
	// duplicate pending publish cannot double-request the client (same
	// identity pattern as turnAnswered).
	turnGateAnswered sync.Map

	// accessAsked guards the typed capability requests so a duplicate pending
	// publish cannot ask the client twice for one request. Keyed by the
	// request's own opaque ID, which the session mints per request — a
	// provider call ID is reused across steps and would collide.
	accessAsked sync.Map

	// todosMu guards lastTodos and todosSent: the summary last sent to the
	// client, and whether one was sent at all. The first transcript change of a
	// turn sends the summary even when the list did not move, because a client
	// that joined mid-session has not seen it.
	todosMu   sync.Mutex
	lastTodos todoSummary
	todosSent bool

	// lastRoute is the route last sent to the client, and routeSent whether
	// any was; guarded by todosMu. A route is sent when it first resolves and
	// whenever it changes — a resume can come back on another route.
	lastRoute routeSummary
	routeSent bool

	// subagentsMu guards lastSubagents (the encoded "subagents" update last
	// sent) and subagentsSent. The encoding is compared rather than the list
	// because the whole list travels, so a change to any child — a start, a
	// headline, a finish — is what makes the encoding differ.
	subagentsMu   sync.Mutex
	lastSubagents []byte
	subagentsSent bool
}

// sendRoute sends the session's route as a "route" session/update when it
// differs from the one last sent. A session that has resolved no route sends
// nothing: an unknown model is left out, never guessed.
func (f *turnForwarder) sendRoute() {
	if f.rt == nil || f.rt.State == nil {
		return
	}
	now := routeOf(f.rt.State)
	if now.model == "" {
		return
	}
	f.todosMu.Lock()
	if f.routeSent && now == f.lastRoute {
		f.todosMu.Unlock()
		return
	}
	f.lastRoute, f.routeSent = now, true
	f.todosMu.Unlock()
	update := now.wire()
	update["kind"] = "route"
	if err := f.m.notify("session/update", SessionUpdateParams{SessionID: f.sessionID, Update: update}); err != nil {
		slog.Default().Warn("acp: route notify failed", "session", f.sessionID, "err", err)
	}
}

// sendTodos sends the session's todo summary when it differs from the one last
// sent, as a "todos" session/update. A todo.write publishes a transcript
// change, so that is the event it follows; reading the list from the state
// rather than the event keeps it the list as it stands.
func (f *turnForwarder) sendTodos(ev pubsub.Event[session.Event]) {
	if ev.Type != session.EventTranscriptChanged || f.rt == nil || f.rt.State == nil {
		return
	}
	now := summarizeTodos(f.rt.State.Todos())
	f.todosMu.Lock()
	if f.todosSent && now == f.lastTodos {
		f.todosMu.Unlock()
		return
	}
	f.lastTodos, f.todosSent = now, true
	f.todosMu.Unlock()
	if err := f.m.notify("session/update", SessionUpdateParams{
		SessionID: f.sessionID,
		Update:    todosUpdate(now),
	}); err != nil {
		slog.Default().Warn("acp: todos notify failed", "session", f.sessionID, "err", err)
	}
}

// newTurnForwarder builds the forwarder for one turn (runTurn) or one followed
// run (the follower). The projection is the forwarder's own: nothing else
// reads or writes the per-turn projection state.
func (m *TurnManager) newTurnForwarder(ctx context.Context, sessionID string, rt *TurnRuntime, opts forwarderOptions) *turnForwarder {
	return &turnForwarder{
		m:         m,
		sessionID: sessionID,
		rt:        rt,
		ctx:       ctx,
		proj:      &turnProjection{},
		opts:      opts,
	}
}

// fail reports a failure its builder treats as fatal to forwarding: runTurn
// cancels the turn and its subscription, the follower logs.
func (f *turnForwarder) fail() {
	if f.opts.failed != nil {
		f.opts.failed()
	}
}

// forward dispatches one session event to the connection.
func (f *turnForwarder) forward(ev pubsub.Event[session.Event]) {
	// A child actor's approval is collected by the session-lifetime
	// child collector, not by this turn: the root turn must not answer a
	// request it does not own, and the tagged event carries no root
	// payload to project.
	if ev.Payload.ApprovalSource != nil {
		return
	}
	f.m.markStackDirty(f.sessionID)
	f.sendTodos(ev)
	f.sendRoute()
	f.sendSubagents()
	update, hasUpdate := eventToSessionUpdate(ev, f.proj)
	if hasUpdate {
		if notifyErr := f.m.notify("session/update", SessionUpdateParams{
			SessionID: f.sessionID,
			Update:    update,
		}); notifyErr != nil {
			// Treat notify error as fatal.
			f.fail()
		}
	}

	// A marshal client's requests are the request mirror's (P3 R5): the
	// mirror shows the request, and nothing here may answer it, deny it
	// or fail it.
	if f.m.isMarshal() {
		return
	}

	// Drive pending approvals through the permission bridge
	// in a goroutine so the forwarder never blocks on the
	// bridge (F-CON-54).
	if ev.Type == session.EventPendingApprovalChanged &&
		ev.Payload.PendingApproval != nil {
		pa := ev.Payload.PendingApproval
		// A typed capability request takes the runtime resolution path
		// instead of the ordinary bridge: the runtime validates and
		// applies the grant, and only the session's own settlement helper
		// may acknowledge it. This is checked before the bridge-nil branch
		// because a typed request is never answered by delivering an
		// ordinary decision on the event copy.
		if pa.Access != nil {
			requestID := pa.Access.RequestID
			if _, loaded := f.accessAsked.LoadOrStore(requestID, true); !loaded {
				go func() {
					if err := f.m.resolveAccessRequest(f.ctx, f.sessionID, f.rt, requestID, pa.ID); err != nil {
						// A transport/client failure is fatal to the turn,
						// exactly as an ordinary bridge failure is.
						f.fail()
					}
				}()
			}
		} else if f.m.bridge == nil {
			if f.opts.followed {
				// A follower never answers for the viewer: a missing bridge
				// leaves the approval waiting for whoever owns it.
				slog.Default().Warn("acp: followed approval has no permission bridge; left unanswered",
					"session", f.sessionID, "approval", pa.ID)
			} else {
				// F-SEC-13: without a bridge, the runner is blocked on
				// ResponseChan. Send a deny so the runner unblocks and the
				// turn proceeds. Log so operators can see the misconfig.
				pa.Respond(session.UserApprovalDecision{Approved: false})
				slog.Default().Warn("acp: pending approval arrived but no permission bridge; denied",
					"session", f.sessionID, "approval", pa.ID)
			}
		} else {
			go func() {
				// The outbound RPC runs under a context that also stops when
				// the prompt's owning operation is interrupted or the session
				// settles the prompt itself, so either ends this one request
				// without cancelling the turn or leaking the goroutine until a
				// late client answer.
				original := promptContextFor(f.rt, pa.Key)
				settled := promptSettledFor(f.rt, pa.Key)
				rpcCtx, cleanup := promptRPCContext(f.ctx, original, settled)
				defer cleanup()
				decision, err := f.m.bridge.Request(rpcCtx, f.sessionID, pa)
				if err != nil {
					if settledElsewhere(settled) {
						// The session settled this request itself (an answer
						// from another viewer, a cancellation or a steering
						// interruption). Nothing is left to fail here; the
						// turn continues.
						return
					}
					if steeringEndedPrompt(f.rt, pa.Key, original, err) {
						// Steering ended this RPC; the session already settled
						// the canonical request. The turn continues.
						return
					}
					f.fail()
					return
				}
				_ = decision
			}()
		}
	}

	// Drive pending questions through the question bridge in a
	// goroutine so the forwarder never blocks on the client (mirrors
	// the permission bridge, F-CON-54). Without a bridge, preserve the
	// pre-extension behavior: auto-answer Unanswered. The turn-scoped
	// sync.Map guards against duplicate delivery when the event
	// re-fires (F-BUG-51).
	if ev.Type == session.EventPendingQuestionChanged &&
		ev.Payload.PendingQuestion != nil {
		pending := ev.Payload.PendingQuestion
		if _, loaded := f.turnAnswered.LoadOrStore(promptGuardKey(pending.Key, pending.ResponseChan), true); loaded {
			return
		}
		if f.m.qbridge == nil {
			if f.opts.followed {
				// A follower never answers for the viewer: leave the question
				// pending for whoever owns it.
				slog.Default().Warn("acp: followed question has no question bridge; left unanswered",
					"session", f.sessionID)
			} else {
				pending.Respond(session.UnansweredAnswers(pending.Questions))
			}
		} else {
			go func() {
				// No wall-clock question timeout: the wait ends on client
				// disconnect / session shutdown (turnCtx cancellation), on a
				// steering cancellation of the owning operation, on the
				// session's own settlement of the question, or on a bridge
				// error, which still answers Unanswered.
				original := promptContextFor(f.rt, pending.Key)
				settled := promptSettledFor(f.rt, pending.Key)
				rpcCtx, cleanup := promptRPCContext(f.ctx, original, settled)
				defer cleanup()
				if err := f.m.qbridge.Ask(rpcCtx, f.sessionID, pending); err != nil {
					if settledElsewhere(settled) {
						// The session settled this question itself, so its
						// answer is already the canonical one; never overwrite
						// it with a fabricated Unanswered.
						return
					}
					if steeringEndedPrompt(f.rt, pending.Key, original, err) {
						// A canceled question must never be answered with a
						// fabricated Unanswered: the session's canonical
						// settlement already reported the interruption.
						return
					}
					if f.opts.followed {
						// A follower leaves the question unanswered and reports
						// the failure; answering here would forge an answer
						// the viewer never gave.
						slog.Default().Warn("acp: followed question bridge failed; left unanswered",
							"session", f.sessionID, "err", err)
						f.fail()
						return
					}
					slog.Default().Warn("acp: question bridge failed; answering Unanswered",
						"session", f.sessionID, "err", err)
					pending.Respond(session.UnansweredAnswers(pending.Questions))
				}
			}()
		}
	}

	// Drive skill-gate prompts through the permission bridge in a
	// goroutine so the forwarder never blocks on the bridge (mirrors
	// the approval/question bridges, F-CON-54). ACP clients see an
	// approve/deny pair: approve = allow once, deny = sticky deny.
	if ev.Type == session.EventPendingSkillGateChanged &&
		ev.Payload.PendingSkillGate != nil {
		sg := ev.Payload.PendingSkillGate
		if _, loaded := f.turnGateAnswered.LoadOrStore(promptGuardKey(sg.Key, sg.ResponseChan), true); loaded {
			return
		}
		if f.m.bridge == nil {
			if f.opts.followed {
				// A follower never answers for the viewer: leave the gate
				// pending for whoever owns it.
				slog.Default().Warn("acp: followed skill gate has no permission bridge; left unanswered",
					"session", f.sessionID, "skill", sg.Skill)
			} else {
				// Without a bridge the runner is blocked on ResponseChan.
				// Deny so the turn proceeds; log the misconfig (F-SEC-13).
				sg.Respond(session.SkillGateDeny)
				slog.Default().Warn("acp: skill gate prompt arrived but no permission bridge; denied",
					"session", f.sessionID, "skill", sg.Skill)
			}
		} else {
			go func() {
				original := promptContextFor(f.rt, sg.Key)
				settled := promptSettledFor(f.rt, sg.Key)
				rpcCtx, cleanup := promptRPCContext(f.ctx, original, settled)
				defer cleanup()
				if _, err := f.m.bridge.RequestSkillGate(rpcCtx, f.sessionID, sg); err != nil {
					if settledElsewhere(settled) {
						// The session settled the gate itself; nothing is
						// left to fail here, and the turn continues.
						return
					}
					if steeringEndedPrompt(f.rt, sg.Key, original, err) {
						// A canceled gate must not be recorded as a sticky
						// denial. The session's canonical settlement already
						// reported the interruption; the turn continues.
						return
					}
					if f.opts.followed {
						// A follower leaves the gate pending and reports the
						// failure rather than recording a decision.
						slog.Default().Warn("acp: followed skill gate bridge failed; left unanswered",
							"session", f.sessionID, "skill", sg.Skill, "err", err)
					}
					f.fail()
				}
			}()
		}
	}
}

// runTurn reserves the per-session active-turn slot, runs run(turnCtx, arg)
// to completion while forwarding session events as session/update
// notifications, and resolves the result via resultOf once run finishes
// (or the turn is cancelled). Shared by PromptTurn, SwarmStart, SDDStart,
// and SDDAnswer — the only things that differ between them are which
// RunnerFunc executes, what argument it receives, and how a terminal error
// maps to a wire result.
//
// If a turn is already running for sessionID, the duplicate is rejected
// with a serverError (-32000) and the first turn is unaffected.
func (m *TurnManager) runTurn(
	ctx context.Context,
	sessionID string,
	rt *TurnRuntime,
	run RunnerFunc,
	arg string,
	resultOf func(runErr error, slot *activeTurn) (any, error),
) (any, error) {
	// Create a slot context before making the slot visible so that
	// CancelAndWait never observes a slot without a cancel function.
	slotCtx, slotCancel := context.WithCancel(ctx)
	var slotState *session.State
	if rt != nil {
		// Captured now, not read through the runtime later: close and
		// replacement detach the runtime from the session manager first and
		// cancel second, so a cancel that looked the runtime up would find
		// nothing to stop the turn's commands with.
		slotState = rt.State
	}
	slot := &activeTurn{
		cancel: slotCancel,
		done:   make(chan struct{}),
		state:  slotState,
		id:     rand.Text(),
	}

	// Reserve the per-session slot.
	m.activeTurnsMu.Lock()
	if _, exists := m.activeTurns[sessionID]; exists {
		m.activeTurnsMu.Unlock()
		slotCancel()
		return nil, serverErrorf("session %s already has an active turn", sessionID)
	}
	m.activeTurns[sessionID] = slot
	m.activeTurnsMu.Unlock()

	// The session's one run slot is claimed at admission (P4 D2): the
	// service's run path holds the same claim, so a session runs one run at a
	// time whichever connection started it. A runtime with no state has no
	// slot to share, and is served exactly as before.
	var releaseRun func()
	if slotState != nil {
		var claimed bool
		releaseRun, claimed = slotState.ClaimRun()
		if !claimed {
			m.activeTurnsMu.Lock()
			if m.activeTurns[sessionID] == slot {
				delete(m.activeTurns, sessionID)
			}
			m.activeTurnsMu.Unlock()
			slotCancel()
			return nil, serverErrorf("session %s already has an active turn", sessionID)
		}
	}

	// Cleanup: cancel slot, remove from map, close done channel.
	//
	// This is ordinary slot cleanup, not an explicit stop: the turn's stop
	// group is unregistered (only its own token, so a newer operation's
	// registration survives) and nothing is stopped. A command that outlived
	// the wait that launched it is conversation-owned and keeps running, and a
	// turn that ends normally must not turn its completion into a stop.
	defer func() {
		slotCancel()
		m.activeTurnsMu.Lock()
		if m.activeTurns[sessionID] == slot {
			delete(m.activeTurns, sessionID)
		}
		m.activeTurnsMu.Unlock()
		if token := slot.stopGroup.Load(); token != nil && slotState != nil {
			slotState.EndTurnStop(token)
		}
		// The claim is released after the slot is deleted and before done
		// closes, so the post-turn watch-resume waiter below finds the
		// session's run slot free (P4 D2).
		if releaseRun != nil {
			releaseRun()
			releaseRun = nil
		}
		close(slot.done)
	}()

	// Post-turn auto-resume (spec §5): a resume fire that landed after
	// this turn's final loop-top drain armed the session latch. The
	// turn-end residual drain already persisted the report; the latch
	// still says "wake when idle". This waiter fires when the cleanup
	// defer releases the slot (close(slot.done) runs AFTER the slot is
	// deleted from the map), then checks the latch and starts the
	// follow-on turn while the session is genuinely idle. In-function
	// post-release checks are impossible: the defers run after finishTurn
	// computes its return value.
	go func() {
		<-slot.done
		if rt.State == nil {
			return
		}
		if name, repeat, ok := rt.State.TakeWatchResume(); ok {
			m.ResumeIfIdle(sessionID, name, repeat)
		}
	}()

	// Register runtime work. If the session is quiescing, return
	// requestCancelled without starting the runner.
	turnCtx, finish, err := rt.BeginWork(slotCtx)
	if err != nil {
		return nil, &jsonRPCError{Code: requestCancelled, Message: err.Error()}
	}
	defer finish()

	subCtx, subCancel := context.WithCancel(turnCtx)
	defer subCancel()
	sub := rt.Events.Subscribe(subCtx, pubsub.WithTerminal[session.Event]())

	// This forwarder serves a fence for exactly as long as its loop runs: any
	// caller can then confirm that the updates for the events published before
	// it asked are written (P3 R2). The deferred close runs after the return
	// value is computed, so a fence asked during the final drain waits until
	// finishTurn has written everything.
	turnFence := newFence()
	m.fences.add(sessionID, turnFence)
	defer func() {
		m.fences.remove(sessionID, turnFence)
		turnFence.close()
	}()

	// Register the turn's stop group now that the turn actually starts —
	// after admission succeeded, before any work is dispatched. A stop that
	// arrives while the turn is still starting must have a target, and the
	// token is the single group an explicit cancel reaches. Registering it
	// here (rather than at slot reservation) keeps a rejected duplicate turn
	// from unregistering the running turn's group.
	//
	// The actor is empty: an ACP turn is the conversation's own work, and the
	// turn identity supplies the rest.
	if slotState != nil {
		if token, pending := slotState.BeginTurnStop(""); token != nil {
			slot.stopGroup.Store(token)
			if pending != "" {
				// A stop landed before this registration existed and named
				// this operation. BeginTurnStop already adopted it, so report
				// the same decision a late cancel reports and end the turn
				// instead of doing work the client already stopped.
				slot.clientCancelled.Store(true)
				slotCancel()
				subCancel()
			}
		}
	}

	// The turn's identity for its whole life, and the record a reconnecting
	// client reads before it can be told anything: whoever asks next finds the
	// same turn under the same id (fast restart, R2). The session's own stop
	// group names it when the session has state; otherwise the slot's own id is
	// all there is, and it is just as stable for the turn's life.
	slot.turnID = slot.id
	if token := slot.stopGroup.Load(); token != nil && token.TurnID() != "" {
		slot.turnID = token.TurnID()
	}
	m.recordTurnBegin(sessionID, slot.turnID, time.Now(), func() { m.cancelTurn(slot) })

	runErr := make(chan error, 1)
	go func() {
		runErr <- run(turnCtx, arg)
	}()

	// forward dispatches one session event to the connection, both from the
	// main loop and from the post-run drain. The forwarder is the closure
	// that used to live here, built as a value so the follower can share it:
	// a failed notify, a failed bridge call or a failed access resolution
	// cancels the turn and its subscription, as those paths always did.
	fwd := m.newTurnForwarder(turnCtx, sessionID, rt, forwarderOptions{
		failed: func() {
			slotCancel()
			subCancel()
		},
	})
	forward := fwd.forward

	// serveFence answers one fence request: it forwards the events already
	// buffered in the subscription — the ones published before the caller
	// asked — then flushes the stacks this turn dirtied, as the ticker does,
	// and answers.
	serveFence := func(answer chan struct{}) {
	buffered:
		for n := len(sub); n > 0; n-- {
			select {
			case ev, ok := <-sub:
				if !ok {
					sub = nil
					break buffered
				}
				forward(ev)
			case <-turnCtx.Done():
				break buffered
			}
		}
		if rt.State != nil {
			m.flushDirtyStack(sessionID, rt.State)
		}
		close(answer)
	}

	flushInterval, _ := m.stackIntervals()
	flush := time.NewTicker(flushInterval)
	defer flush.Stop()
	forwarding := true
	var runErrVal error
	for forwarding {
		select {
		case <-flush.C:
			if rt.State != nil {
				m.flushDirtyStack(sessionID, rt.State)
			}
			// A child that starts, changes its headline or finishes need not
			// publish a parent transcript event, so the ticker is what carries
			// its list to a client that is not reading the session's status.
			fwd.sendSubagents()
		case answer := <-turnFence.requests():
			serveFence(answer)
		case <-turnCtx.Done():
			// Turn cancelled (client cancel or parent shutdown).
			subCancel()
			err = <-runErr
			runErrVal = err
			forwarding = false
		case err = <-runErr:
			forwarding = false
			runErrVal = err
		case ev, ok := <-sub:
			if !ok {
				sub = nil
				continue
			}
			forward(ev)
			// If forwarding encountered a fatal error, cancel the
			// turn and wait for the runner.
			if turnCtx.Err() != nil {
				subCancel()
				err = <-runErr
				runErrVal = err
				forwarding = false
			}
		}
	}

	// Drain remaining buffered events from the terminal subscription.
	for {
		select {
		case ev, ok := <-sub:
			if !ok {
				return m.finishTurn(sessionID, rt, runErrVal, slot, resultOf)
			}
			forward(ev)
		default:
			return m.finishTurn(sessionID, rt, runErrVal, slot, resultOf)
		}
	}
}

// resolveAccessRequest collects a decision for one typed capability request
// and hands it to the runtime resolver. It is the ACP twin of the TUI's access
// panel: the transport gathers the choice, the runtime validates and applies
// it, and only the session's own settlement path acknowledges the waiting
// tool. Nothing here writes to the pending call's channel.
//
// It returns an error only for a transport/client failure, which the caller
// treats as fatal to the turn, matching the ordinary bridge's behavior. A
// request the runtime refuses is already settled non-approved, so it returns
// nil: the tool has its answer.
func (m *TurnManager) resolveAccessRequest(ctx context.Context, sessionID string, rt *TurnRuntime, requestID, toolCallID string) error {
	if rt == nil || rt.State == nil {
		// Without state there is nothing to settle, so the caller must cancel
		// the turn: the tool's own context is the only thing that can unblock
		// it, and returning nil would leave it waiting.
		return errors.New("acp: access request has no session state")
	}
	if m.bridge == nil || rt.ResolveAccess == nil {
		// Nothing can answer or apply it. Settle this exact request as a
		// failure so the tool unblocks rather than waiting forever; never
		// synthesize a grant.
		rt.State.CancelAccess(requestID, session.AccessFailed, "access resolver unavailable")
		return nil
	}
	for {
		// Read the request fresh on every iteration: the permission tuple can
		// move while the client is deciding, and the choice must be judged
		// against what is true now. The runtime's own reader is preferred —
		// it is the access seam the host binds, and it settles a request that
		// was satisfied while the client was deciding. State is the fallback
		// for a runtime that supplied no reader.
		readRequest := rt.AccessRequest
		if readRequest == nil {
			readRequest = rt.State.AccessRequest
		}
		request, pending := readRequest()
		if !pending || request.RequestID != requestID || request.SessionID != sessionID {
			// Settled, canceled or replaced. Nothing of ours is left to
			// answer, and a newer request is not ours to touch.
			return nil
		}
		if !request.MissingEditing && !request.MissingSystem {
			// Satisfied while the client was deciding — a manual mode change,
			// or a grant from elsewhere. Settle it as already-available
			// without asking again: no setter runs and no grant is announced.
			_, _ = rt.ResolveAccess(session.AccessChoice{
				RequestID: request.RequestID,
				SessionID: request.SessionID,
				Current:   request.Current,
				Approved:  true,
			})
			return nil
		}
		// The outbound RPC also stops when the prompt's own operation is
		// interrupted, so a steering cancellation ends this collection
		// without cancelling the turn. The mirror record is looked up by its
		// opaque request id, which is this request's key.
		accessKey := session.PromptKey{ID: requestID}
		original := promptContextFor(rt, accessKey)
		settled := promptSettledFor(rt, accessKey)
		rpcCtx, cleanup := promptRPCContext(ctx, original, settled)
		choice, err := m.bridge.CollectAccess(rpcCtx, sessionID, toolCallID, request)
		cleanup()
		if err != nil {
			if settledElsewhere(settled) {
				// The request settled while the client was deciding, so there
				// is nothing left to fail.
				return nil
			}
			if steeringEndedPrompt(rt, accessKey, original, err) {
				// The operation's own interruption settled this request through
				// the canonical resolver; the turn continues.
				return nil
			}
			// A request that settled or was replaced while the client was
			// deciding is no longer ours to fail.
			if req, still := readRequest(); !still || req.RequestID != requestID {
				return nil
			}
			// A real client or transport failure, including an invalid typed
			// identity. Cancel this exact request so the tool unblocks, then
			// report the failure so the turn cancels.
			rt.State.CancelAccess(requestID, session.AccessFailed, err.Error())
			return err
		}
		result, err := rt.ResolveAccess(choice)
		if err != nil {
			// The runtime already settled the request non-approved (an
			// expired or invalid choice). There is nothing to announce and
			// nothing to retry.
			return nil
		}
		switch result.Status {
		case session.AccessRefresh:
			// The tuple moved under the client's answer. Ask again against
			// fresh state rather than replaying the stale choice.
			continue
		case session.AccessGranted:
			// Only a grant is announced, and it carries the full state the
			// runtime actually committed.
			committed := interactionStateFromAccess(result.Effective)
			_ = m.notify("session/update", SessionUpdateParams{
				SessionID: sessionID,
				Update: map[string]any{
					"kind":            "mode_changed",
					"mode":            committed.Mode,
					"auto":            committed.Auto,
					"system_access":   committed.System,
					"verify":          committed.Verify,
					"access_revision": committed.Revision,
				},
			})
			return nil
		default:
			// Denied, already-available, canceled, failed or expired: the
			// tool has its answer and no capability moved.
			return nil
		}
	}
}

// ResumeIfIdle starts a server-initiated auto-resume turn for sessionID
// when the session is idle: no active turn slot, the config gate is on,
// and no human gate is pending. It is the ACP twin of the TUI's
// handleWatchMsg wake. Called from two sites: the Runtime.WatchResume
// hook (idle fire; spawned in a goroutine because OnFire runs on the
// watch goroutine) and the post-turn latch check (final-window fire).
// Occupied or guarded → return; the running turn's loop-top drain or the
// turn-end latch handles the report.
//
// The wake's reservation travels with the turn (durable restart, plan 2 task 3):
// a resume is the delivery of a fire the process already admitted through the
// watch that issued it, so the run continues that admission instead of being new
// work a closed gate would refuse. A wake the owner never issued — an embedded
// session, or one whose watch was armed before this process — carries no
// reservation, and the turn is registered exactly as it always was.
func (m *TurnManager) ResumeIfIdle(sessionID string, name string, repeat bool) {
	rt, ok := m.lookup(sessionID)
	if !ok || rt == nil || rt.Run == nil || rt.State == nil {
		return
	}
	if rt.WatchResumeEnabled != nil && !rt.WatchResumeEnabled() {
		return
	}
	if rt.WatchResumeGatePending != nil && rt.WatchResumeGatePending() {
		return
	}
	m.activeTurnsMu.Lock()
	if _, exists := m.activeTurns[sessionID]; exists {
		m.activeTurnsMu.Unlock()
		return
	}
	m.activeTurnsMu.Unlock()
	// Reserve the slot via runTurn itself — its atomic reservation is the
	// single serialization point; a race with a concurrent client prompt is
	// decided by runTurn's duplicate rejection (loser returns, no side
	// effects). Build the wrapper goal (quote from rt.State's last
	// assistant message) and start the turn in a goroutine so the caller
	// (the watch goroutine) never blocks on RPC.
	lastAssistant := lastAssistantText(rt.State)
	goal := watch.ResumeGoal(name, lastAssistant, repeat)
	// Claim the wake atomically so exactly one delivery runs this fire. Losing
	// the claim to another handler means this turn must not start a second run
	// for the same fire; no wake at all means the owner issued none (an armed
	// watch this process does not hold), and ordinary admission applies.
	//
	// The fire is recorded first: this path is reached from the hook (which
	// records it itself) and from the post-turn latch, where the connection's
	// watch forwarder may not have processed the event yet. Recording here is
	// idempotent, so whichever arrives first mints the one wake.
	m.drain.watchEvent(sessionID, "", name, true, repeat, false)
	wake := m.drain.consumeWake(sessionID, name)
	if wake == nil && m.drain.armedWatch(sessionID, name) {
		return
	}
	go func() {
		ctx := context.Background()
		if wake != nil {
			ctx = session.WithWorkReservation(ctx, wake)
		}
		// A client prompt arriving mid-resume-turn is rejected by the
		// existing one-turn-per-session rule, same as any duplicate.
		_, _ = m.runTurn(ctx, sessionID, rt, rt.Run, goal, resultOrError)
		m.drain.settleWake(wake)
	}()
}

// lastAssistantText returns the last RoleAssistant message content in
// state, or "" (same backward-scan pattern as the TUI's helper).
func lastAssistantText(state *session.State) string {
	if state == nil {
		return ""
	}
	msgs := state.Messages()
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == session.RoleAssistant {
			return msgs[i].Content
		}
	}
	return ""
}

// resultOrError maps the finished-turn state to a return value.
func resultOrError(runErr error, slot *activeTurn) (any, error) {
	if slot.clientCancelled.Load() {
		return PromptTurnResult{StopReason: "cancelled"}, nil
	}
	if runErr != nil {
		// An OAuth provider with no usable login is recoverable: the
		// session is fine, the user just has to authenticate. ACP has no
		// login flow in v1, so the message names the one place that does
		// — the TUI — rather than leaving the client to guess.
		var authErr *oauth.ErrAuthRequired
		if errors.As(runErr, &authErr) {
			name := authErr.ServerName
			if name == "" {
				name = "a configured provider"
			}
			return nil, serverErrorf("provider %s requires OAuth login — run marshal in TUI mode and use /connect", name)
		}
		// Turn failures (provider errors, malformed model output) are
		// server-generated, so they are safe to expose per F-SEC-37 —
		// without this the client gets an opaque -32603 "internal error"
		// and the actual cause exists only in the server's stderr log.
		var limit *extagent.LimitError
		if errors.As(runErr, &limit) {
			// An external agent's account or service refused the turn for
			// now: the failure keeps its sentence, and carries the structured
			// limit so a supervising client can pause the agent by its own
			// data rather than by its wording.
			if data, err := json.Marshal(struct {
				AgentLimit acpwire.AgentLimit `json:"agentLimit"`
			}{limit.Limit}); err == nil {
				return nil, &jsonRPCError{Code: serverError, Message: fmt.Sprintf("turn failed: %v", runErr), Data: data}
			}
		}
		return nil, serverErrorf("turn failed: %v", runErr)
	}
	return PromptTurnResult{StopReason: "end_turn"}, nil
}

// SDDStartParams is the JSON-RPC body for session/sdd_start.
type SDDStartParams struct {
	SessionID string `json:"sessionId"`
	PlanPath  string `json:"planPath"`
}

// SDDGateInfo describes a pending human-gate question raised by a plan
// subagent. Named distinctly from session.SDDGate to avoid colliding with
// that (unexported-field-bearing) type on the wire.
type SDDGateInfo struct {
	TaskN    int    `json:"taskN"`
	Question string `json:"question"`
}

// SDDTurnResult is the JSON-RPC result for session/sdd_start and
// session/sdd_answer.
type SDDTurnResult struct {
	StopReason string       `json:"stopReason"`
	Gate       *SDDGateInfo `json:"gate,omitempty"`
}

// sddResultOf maps a finished (or gated) SDD turn to a wire result. Unlike
// resultOrError, a pipeline.ErrHumanGateRequired terminal error is not an
// error at the wire level — it's a distinct stopReason the client resolves
// via session/sdd_answer.
func sddResultOf(runErr error, slot *activeTurn) (any, error) {
	if slot.clientCancelled.Load() {
		return SDDTurnResult{StopReason: "cancelled"}, nil
	}
	if errors.Is(runErr, pipeline.ErrHumanGateRequired) {
		return SDDTurnResult{StopReason: "gate"}, nil
	}
	if runErr != nil {
		return nil, runErr
	}
	return SDDTurnResult{StopReason: "end_turn"}, nil
}

// finishSDDResult fills in Gate details (sddResultOf can't reach
// rt.State) and retires the stored pipeline runner once the run is no
// longer resumable (anything but a fresh gate). Shared by SDDStart and
// SDDAnswer.
func (m *TurnManager) finishSDDResult(sessionID string, rt *TurnRuntime, res any, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	result := res.(SDDTurnResult)
	if result.StopReason == "gate" {
		if rt.State != nil {
			g := rt.State.SDDGate()
			if g.Question != "" {
				result.Gate = &SDDGateInfo{TaskN: g.TaskN, Question: g.Question}
			}
		}
		return result, nil
	}
	m.pipelineRunnersMu.Lock()
	delete(m.pipelineRunners, sessionID)
	m.pipelineRunnersMu.Unlock()
	return result, nil
}

// TelemetryContext is the "context" section of a session_telemetry
// session/update payload.
type TelemetryContext struct {
	Messages      int `json:"messages"`
	MessageChars  int `json:"messageChars"`
	PackTokens    int `json:"packTokens"`
	PackMaxTokens int `json:"packMaxTokens"`
	PackSections  int `json:"packSections"`
}

func buildTelemetryContext(state *session.State) TelemetryContext {
	msgs := state.Messages()
	var chars int
	for _, msg := range msgs {
		chars += len(msg.Content)
	}
	pack := state.ContextPack()
	return TelemetryContext{
		Messages:      len(msgs),
		MessageChars:  chars,
		PackTokens:    pack.TokenUsage.EstimatedTokens,
		PackMaxTokens: pack.TokenUsage.MaxTokens,
		PackSections:  len(pack.Sections),
	}
}

// TelemetryToolStat is one entry in the "toolStats" section.
type TelemetryToolStat struct {
	Name      string `json:"name"`
	Calls     int    `json:"calls"`
	Errors    int    `json:"errors"`
	SlowestMs int64  `json:"slowestMs"`
}

// buildToolStats aggregates an audit log by tool name, most-called first
// (ties break alphabetically), the same ordering as the TUI's
// sessionsheet.ToolStats — reimplemented here rather than imported to keep
// internal/acp free of any internal/app/tui/sessionsheet dependency.
func buildToolStats(events []registry.AuditEvent) []TelemetryToolStat {
	idx := map[string]*TelemetryToolStat{}
	for _, e := range events {
		s, ok := idx[e.ToolName]
		if !ok {
			s = &TelemetryToolStat{Name: e.ToolName}
			idx[e.ToolName] = s
		}
		s.Calls++
		if e.Error != "" {
			s.Errors++
		}
		if ms := e.Duration.Milliseconds(); ms > s.SlowestMs {
			s.SlowestMs = ms
		}
	}
	out := make([]TelemetryToolStat, 0, len(idx))
	for _, s := range idx {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Calls != out[j].Calls {
			return out[i].Calls > out[j].Calls
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// TelemetrySessionFooter is the "sessionFooter" section. Unlike the TUI's
// DB-backed SessionSection (cumulative tokens/elapsed across up to 24
// turns), this is built entirely from in-memory session.State — no DB
// dependency was added to TurnRuntime for this. Turns counts completed
// assistant turns; token fields reflect only the most recent turn.
type TelemetrySessionFooter struct {
	Turns                int `json:"turns"`
	LastTurnTokensUsed   int `json:"lastTurnTokensUsed"`
	LastTurnTokensWindow int `json:"lastTurnTokensWindow"`
}

func buildSessionFooter(state *session.State) TelemetrySessionFooter {
	var turns int
	for _, msg := range state.Messages() {
		if msg.Role == session.RoleAssistant && msg.Final {
			turns++
		}
	}
	used, window := state.TurnUsage()
	return TelemetrySessionFooter{
		Turns:                turns,
		LastTurnTokensUsed:   used,
		LastTurnTokensWindow: window,
	}
}

// baseRefFor returns the fixed commit sessionID's changed-files diff is
// computed against, computing and caching it via gitinfo.HeadSHA on first
// use.
func (m *TurnManager) baseRefFor(sessionID, workingDir string) string {
	m.baseRefsMu.Lock()
	defer m.baseRefsMu.Unlock()
	if ref, ok := m.baseRefs[sessionID]; ok {
		return ref
	}
	ref := gitinfo.HeadSHA(workingDir)
	m.baseRefs[sessionID] = ref
	return ref
}

// TelemetryChangedFile is one entry in the "changedFiles" section.
type TelemetryChangedFile struct {
	Path    string `json:"path"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
}

// buildChangedFiles reports the working tree's changed files for telemetry.
// Untracked and binary files report Added and Removed as 0: git gives no line
// counts for them, so the path is listed but "how much" is unknown.
func (m *TurnManager) buildChangedFiles(sessionID string, state *session.State) []TelemetryChangedFile {
	ref := m.baseRefFor(sessionID, state.WorkingDir)
	files := changedfiles.Read(state.WorkingDir, ref)
	out := make([]TelemetryChangedFile, len(files))
	for i, f := range files {
		out[i] = TelemetryChangedFile{Path: f.Path, Added: f.Added, Removed: f.Removed}
	}
	return out
}

// buildTelemetry assembles the full session_telemetry payload. Every
// top-level field is always present (never a nil-marshaling-to-null
// slice), so a client can treat this as a full-replace snapshot.
func (m *TurnManager) buildTelemetry(sessionID string, state *session.State, usageDB *db.DB, projectID int64) map[string]any {
	rules := state.SessionRules()
	if rules == nil {
		rules = []string{}
	}
	perms := state.SessionPermissionRules()
	permissionRules := make([]map[string]any, 0, len(perms))
	for _, g := range perms {
		permissionRules = append(permissionRules, map[string]any{
			"permission": g.Permission,
			"pattern":    g.Pattern,
			"scope":      "session",
		})
	}
	out := map[string]any{
		"kind":            "session_telemetry",
		"context":         buildTelemetryContext(state),
		"changedFiles":    m.buildChangedFiles(sessionID, state),
		"toolStats":       buildToolStats(state.AuditLog()),
		"rules":           rules,
		"permissionRules": permissionRules,
		"sessionFooter":   buildSessionFooter(state),
		"steps":           map[string]any{"done": state.TurnSteps()},
		"todos":           summarizeTodos(state.Todos()).wire(),
	}
	if route := routeOf(state); route.model != "" {
		out["route"] = route.wire()
	}
	if usage := m.newUsageRows(sessionID, usageDB, projectID); usage != nil {
		out["usage"] = usage
	}
	return out
}

// TelemetryUsageRow mirrors one turn_metrics row in the "usage" section.
// CostUSD is EstimatedCostCents / 100: the estimate is in whole US cents.
type TelemetryUsageRow struct {
	ID               int64  `json:"id"`
	StartedAt        int64  `json:"startedAt"` // Unix milliseconds
	DurationMs       int64  `json:"durationMs"`
	Role             string `json:"role"`
	Provider         string `json:"provider"`
	Model            string `json:"model"`
	PromptTokens     int    `json:"promptTokens"`
	CompletionTokens int    `json:"completionTokens"`
	ReasoningTokens  int    `json:"reasoningTokens"`
	CacheReadTokens  int    `json:"cacheReadTokens"`
	CacheWriteTokens int    `json:"cacheWriteTokens"`
	// CostUSD is the whole-cent estimate; it truncates cheap turns to zero.
	CostUSD float64 `json:"costUsd"`
	// CostMicroUSD is the same estimate in millionths of a dollar. Sum this,
	// not CostUSD, for usage and budget totals.
	CostMicroUSD int64 `json:"costMicroUsd"`
	// Optional attribution and coverage. They are absent from an older agent's
	// rows, which is read as unknown rather than as an unattributed known zero.
	ItemID           string `json:"itemId,omitempty"`
	ApprovalRevision uint64 `json:"approvalRevision,omitempty"`
	EffectID         string `json:"effectId,omitempty"`
	Phase            string `json:"phase,omitempty"`
	Outcome          string `json:"outcome,omitempty"`
	Requests         int    `json:"requests,omitempty"`
	RequestsKnown    bool   `json:"requestsKnown,omitempty"`
	UsageGaps        int    `json:"usageGaps,omitempty"`
	Priced           bool   `json:"priced,omitempty"`
}

// usageRowLimit bounds how many recent metrics rows one telemetry reads.
const usageRowLimit = 200

// newUsageRows returns the session's turn_metrics rows written since the
// last call (oldest first) and advances the high-water mark. It returns nil
// when there is no DB, nothing new, or the query fails.
func (m *TurnManager) newUsageRows(sessionID string, usageDB *db.DB, projectID int64) []TelemetryUsageRow {
	if usageDB == nil {
		return nil
	}
	rows, err := usageDB.RecentTurnMetricsForSession(projectID, sessionID, usageRowLimit)
	if err != nil {
		slog.Default().Warn("acp: telemetry usage query failed", "session", sessionID, "err", err)
		return nil
	}
	m.usageMu.Lock()
	defer m.usageMu.Unlock()
	hw := m.usageHW[sessionID]
	var out []TelemetryUsageRow
	for i := len(rows) - 1; i >= 0; i-- { // rows are newest first
		r := rows[i]
		if r.ID <= hw {
			continue
		}
		hw = r.ID
		out = append(out, TelemetryUsageRow{
			ID: r.ID, StartedAt: r.StartedAt.UnixMilli(), DurationMs: r.DurationMs,
			Role: r.Role, Provider: r.Provider, Model: r.Model,
			PromptTokens: r.PromptTokens, CompletionTokens: r.CompletionTokens,
			ReasoningTokens: r.ReasoningTokens, CacheReadTokens: r.CacheReadTokens,
			CacheWriteTokens: r.CacheWriteTokens,
			CostUSD:          float64(r.EstimatedCostCents) / 100,
			CostMicroUSD:     r.EstimatedCostMicroUSD,
			ItemID:           r.DriverItemID,
			ApprovalRevision: r.DriverApprovalRevision,
			EffectID:         r.DriverEffectID,
			Phase:            r.DriverPhase,
			Outcome:          r.Outcome,
			Requests:         r.Requests,
			RequestsKnown:    r.RequestsKnown,
			UsageGaps:        r.UsageGaps,
			Priced:           r.Priced,
		})
	}
	m.usageHW[sessionID] = hw
	return out
}

// finishTurn resolves a turn's result via resultOf, then fires a
// best-effort session_telemetry notification built from rt.State before
// returning. A telemetry notify failure is logged, never surfaced as the
// turn's own error — the turn's result is already decided by the time
// this runs. Fires on every outcome (end_turn, cancelled, and SDD's
// gate) since state may have changed even when a run didn't reach a
// terminal success.
func (m *TurnManager) finishTurn(
	sessionID string,
	rt *TurnRuntime,
	runErrVal error,
	slot *activeTurn,
	resultOf func(runErr error, slot *activeTurn) (any, error),
) (any, error) {
	result, err := resultOf(runErrVal, slot)
	slot.settled.Store(true)
	if rt.State != nil {
		m.flushStack(sessionID, rt.State, false)
		m.sendTelemetry(sessionID, rt)
	}
	// Record what the turn did before its result leaves this connection: a
	// client that reattaches reads it from session/turn, and the connection
	// that replaces this one is told the turn ended when it did not send it
	// (fast restart, R2).
	m.recordTurnEnd(sessionID, slot.turnID, turnStopReason(result), rt)
	return result, err
}

// turnStopReason reads the stop reason out of a finished turn's wire result.
// A result that names none (a follower's, a run that failed before its result
// took shape) reports the empty reason rather than a guess.
func turnStopReason(result any) string {
	switch v := result.(type) {
	case PromptTurnResult:
		return v.StopReason
	case SwarmTurnResult:
		return v.StopReason
	case SDDTurnResult:
		return v.StopReason
	}
	return ""
}

// sendTelemetry sends the session_telemetry notification built from rt's
// state. finishTurn and a followed run's end both fire it, so a client that
// follows a run sees the same settled telemetry a turn's client does. A notify
// failure is logged, never surfaced: the work it describes is already done.
func (m *TurnManager) sendTelemetry(sessionID string, rt *TurnRuntime) {
	if rt == nil || rt.State == nil {
		return
	}
	if notifyErr := m.notify("session/update", SessionUpdateParams{
		SessionID: sessionID,
		Update:    m.buildTelemetry(sessionID, rt.State, rt.DB, rt.ProjectID),
	}); notifyErr != nil {
		slog.Default().Warn("acp: session_telemetry notify failed", "session", sessionID, "err", notifyErr)
	}
	// A telemetry refresh is where the context pack's token usage can move,
	// and that usage is part of the band's evidence. Marking the stack dirty
	// here, never on an idle tick, lets the next dirty flush carry the new
	// tokens; an unchanged flush then sends no repeated patch.
	m.markStackDirty(sessionID)
}

// SDDAnswerParams is the JSON-RPC body for session/sdd_answer.
type SDDAnswerParams struct {
	SessionID string `json:"sessionId"`
	Answer    string `json:"answer"`
}

// SDDAnswer handles session/sdd_answer: it resolves a pending human gate
// raised by SDDStart (or a previous SDDAnswer) and resumes the same
// runner instance on the same plan path, re-entering runTurn — this
// re-reserves the active-turn slot for the duration of the resumed run.
func (m *TurnManager) SDDAnswer(ctx context.Context, params json.RawMessage) (any, error) {
	var p SDDAnswerParams
	if len(params) > 0 {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, fmt.Errorf("acp: parse session/sdd_answer params: %w", err)
		}
	}
	if p.SessionID == "" {
		return nil, fmt.Errorf("acp: session/sdd_answer requires sessionId")
	}
	if strings.TrimSpace(p.Answer) == "" {
		return nil, invalidParamsError("session/sdd_answer requires a non-empty answer")
	}

	rt, ok := m.lookup(p.SessionID)
	if !ok {
		return nil, fmt.Errorf("acp: unknown session: %s", p.SessionID)
	}

	m.pipelineRunnersMu.Lock()
	run, exists := m.pipelineRunners[p.SessionID]
	m.pipelineRunnersMu.Unlock()
	if !exists {
		return nil, serverErrorf("session %s has no plan-execution run waiting on an answer", p.SessionID)
	}

	run.runner.AnswerGate(p.Answer)
	res, err := m.runTurn(ctx, p.SessionID, rt, RunnerFunc(run.runner.Run), run.planPath, sddResultOf)
	return m.finishSDDResult(p.SessionID, rt, res, err)
}

// SDDStart handles session/sdd_start. Like session/prompt, this call is
// synchronous. When the underlying controller raises a human gate, the
// call still returns successfully with StopReason "gate" and the pending
// question — resolve it with session/sdd_answer.
func (m *TurnManager) SDDStart(ctx context.Context, params json.RawMessage) (any, error) {
	var p SDDStartParams
	if len(params) > 0 {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, fmt.Errorf("acp: parse session/sdd_start params: %w", err)
		}
	}
	if p.SessionID == "" {
		return nil, fmt.Errorf("acp: session/sdd_start requires sessionId")
	}
	if strings.TrimSpace(p.PlanPath) == "" {
		return nil, invalidParamsError("session/sdd_start requires a non-empty planPath")
	}

	rt, ok := m.lookup(p.SessionID)
	if !ok {
		return nil, fmt.Errorf("acp: unknown session: %s", p.SessionID)
	}
	if rt.PipelineFactory == nil {
		return nil, serverErrorf("session %s does not support plan execution", p.SessionID)
	}
	runner := rt.PipelineFactory(p.PlanPath, nil)
	if runner == nil {
		return nil, serverErrorf("could not build a runner for plan %q", p.PlanPath)
	}

	m.pipelineRunnersMu.Lock()
	m.pipelineRunners[p.SessionID] = &sddRun{runner: runner, planPath: p.PlanPath}
	m.pipelineRunnersMu.Unlock()

	res, err := m.runTurn(ctx, p.SessionID, rt, RunnerFunc(runner.Run), p.PlanPath, sddResultOf)
	return m.finishSDDResult(p.SessionID, rt, res, err)
}

// SetEffortParams is the JSON-RPC body for session/set_effort. An empty
// Effort clears the session override.
type SetEffortParams struct {
	SessionID string `json:"sessionId"`
	Effort    string `json:"effort"`
}

// SetEffort handles session/set_effort: it applies the requested reasoning
// effort to the session's runtime, which validates the level and broadcasts
// an effort_changed session/update so every attached client stays in sync.
// The response reports when the change takes effect.
func (m *TurnManager) SetEffort(ctx context.Context, params json.RawMessage) (any, error) {
	var p SetEffortParams
	if len(params) > 0 {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, fmt.Errorf("acp: parse session/set_effort params: %w", err)
		}
	}
	if p.SessionID == "" {
		return nil, fmt.Errorf("acp: session/set_effort requires sessionId")
	}
	rt, ok := m.lookup(p.SessionID)
	if !ok {
		return nil, serverErrorf("unknown session: %s", p.SessionID)
	}
	if rt.SetEffort == nil {
		return nil, serverErrorf("session %s does not support effort changes", p.SessionID)
	}
	applies, err := rt.SetEffort(p.Effort)
	if err != nil {
		return nil, invalidParamsError("%v", err)
	}
	return map[string]any{"effort": p.Effort, "appliesFrom": applies}, nil
}

// SteerParams is the JSON-RPC body for session/steer.
type SteerParams struct {
	SessionID string `json:"sessionId"`
	Text      string `json:"text"`
	Delivery  string `json:"delivery,omitempty"`
	TurnID    string `json:"turnId,omitempty"`
	RequestID string `json:"requestId,omitempty"`
}

// Steer handles session/steer. A queued request (delivery omitted or
// "queued") enqueues a steering message for the active turn, exactly as
// before: it requires an active turn and non-empty text. A "now" request
// (Send now) targets one explicit turn and request identity and delegates
// atomic acceptance to the session's own service; there is no fallback to
// queued delivery.
func (m *TurnManager) Steer(ctx context.Context, params json.RawMessage) (any, error) {
	var p SteerParams
	if len(params) > 0 {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, fmt.Errorf("acp: parse session/steer params: %w", err)
		}
	}
	if p.SessionID == "" {
		return nil, fmt.Errorf("acp: session/steer requires sessionId")
	}
	switch p.Delivery {
	case "", "queued":
		return m.queueSteer(p)
	case "now":
		return m.sendNow(p)
	default:
		return nil, invalidParamsError("session/steer: unknown delivery %q: want queued or now", p.Delivery)
	}
}

// queueSteer is the backward-compatible session/steer path: an omitted
// delivery means queued, non-empty text is required, and an idle turn is an
// explicit error rather than a silent enqueue. Its result is unchanged.
func (m *TurnManager) queueSteer(p SteerParams) (any, error) {
	if strings.TrimSpace(p.Text) == "" {
		return nil, invalidParamsError("session/steer requires non-empty text")
	}
	rt, ok := m.lookup(p.SessionID)
	if !ok {
		return nil, serverErrorf("unknown session: %s", p.SessionID)
	}
	if !m.turnActive(p.SessionID) {
		return nil, serverErrorf("session %s has no active turn; send session/prompt instead", p.SessionID)
	}
	if rt.Steer == nil {
		return nil, serverErrorf("session %s does not support steering", p.SessionID)
	}
	rt.Steer(p.Text)
	return map[string]any{}, nil
}

// sendNow is the Send now path: it requires the explicit turn and request
// identity, an active supported turn, and the runtime's own acceptance
// service. Empty text is accepted only when the runtime can flush already
// queued work, which is the runtime's decision to make. Every refusal is an
// explicit JSON-RPC error; nothing is silently queued.
func (m *TurnManager) sendNow(p SteerParams) (any, error) {
	if p.TurnID == "" {
		return nil, invalidParamsError("session/steer delivery=now requires turnId")
	}
	if p.RequestID == "" {
		return nil, invalidParamsError("session/steer delivery=now requires requestId")
	}
	rt, ok := m.lookup(p.SessionID)
	if !ok {
		return nil, serverErrorf("unknown session: %s", p.SessionID)
	}
	if rt.SteeringSnapshot == nil || rt.SendNow == nil {
		return nil, serverErrorf("session %s does not support send now", p.SessionID)
	}
	snap := rt.SteeringSnapshot()
	if !snap.Active {
		return nil, serverErrorf("session %s has no active turn to steer", p.SessionID)
	}
	if !snap.Supported {
		return nil, serverErrorf("session %s does not support send now for this turn", p.SessionID)
	}
	if snap.TurnID != p.TurnID {
		return nil, serverErrorf("session %s: turn %s is stale; the active turn is %s", p.SessionID, p.TurnID, snap.TurnID)
	}
	receipt, err := rt.SendNow(session.SendNowRequest{
		SessionID: p.SessionID,
		TurnID:    p.TurnID,
		RequestID: p.RequestID,
		Text:      p.Text,
	})
	if err != nil {
		// The session refused the request (inactive, closing, unsupported,
		// stale, conflicting or an empty flush). Nothing was queued or stopped.
		return nil, serverErrorf("send now: %v", err)
	}
	return viewmodel.SteeringReceiptOf(receipt), nil
}

// SteeringStatus handles session/steering_status: a poll-style read of the
// session's Send now snapshot, supplying an authoritative turn identity even
// to a client that missed an event. It is safe on an idle session (an inactive
// snapshot) and never leaks a control token: an active turn whose controller
// has no interruption handler reports the ACP slot's opaque id with the
// session's own supported flag (false for an SDD/swarm controller).
func (m *TurnManager) SteeringStatus(ctx context.Context, params json.RawMessage) (any, error) {
	var p sessionIDParams
	if len(params) > 0 {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, fmt.Errorf("acp: parse session/steering_status params: %w", err)
		}
	}
	if p.SessionID == "" {
		return nil, fmt.Errorf("acp: session/steering_status requires sessionId")
	}
	rt, ok := m.lookup(p.SessionID)
	if !ok {
		return nil, fmt.Errorf("acp: unknown session: %s", p.SessionID)
	}
	slot := m.slotFor(p.SessionID)

	// No runtime snapshot: report only what the ACP slot itself knows. A
	// running turn is visible, but without a controller it is unsupported and
	// its identity is the slot's opaque id.
	if rt.SteeringSnapshot == nil {
		if slot == nil {
			return acpwire.SteeringState{}, nil
		}
		return acpwire.SteeringState{TurnID: slot.id, Active: true}, nil
	}

	snap := rt.SteeringSnapshot()
	if snap.Active || slot == nil || snap.Supported {
		// An eligible turn reports its own identity; an idle session reports
		// the inactive snapshot unchanged. A supported runner whose steering
		// turn has not opened yet is reported inactive too: synthesizing an
		// active turn with the slot's opaque id would invite a `now` request
		// that sendNow must then reject, because the session has no active turn
		// to steer.
		return viewmodel.SteeringStateOf(snap), nil
	}
	// A turn is running on this connection but the session has no eligible
	// steering turn: its runner is an SDD/swarm controller. Report it as
	// active, identified by the ACP slot id, never by a session turn id the
	// client could steer.
	wire := viewmodel.SteeringStateOf(snap)
	wire.TurnID = slot.id
	wire.Active = true
	wire.OperationID = ""
	wire.OperationKind = ""
	wire.PendingCount = 0
	return wire, nil
}

// promptGuardKey is the per-turn dedupe identity for a pending prompt event.
// A registered prompt publishes an event copy with no channel, so its canonical
// key is the identity; an unregistered legacy fixture keeps the channel.
func promptGuardKey(key session.PromptKey, ch any) any {
	if key.ID != "" {
		return key
	}
	return ch
}

// promptContextFor returns the owning operation context of a registered prompt
// key, or nil for a legacy unregistered prompt or a runtime without state.
func promptContextFor(rt *TurnRuntime, key session.PromptKey) context.Context {
	if rt == nil || rt.State == nil || key.ID == "" {
		return nil
	}
	return rt.State.PromptContext(key)
}

// promptSettledFor is PromptSettled for rt's state, nil without one.
func promptSettledFor(rt *TurnRuntime, key session.PromptKey) <-chan struct{} {
	if rt == nil || rt.State == nil || key.ID == "" {
		return nil
	}
	return rt.State.PromptSettled(key)
}

// steeringEndedPrompt reports whether err is the cancellation of a prompt RPC
// because the operation that owned the prompt was interrupted by user
// steering. Such an error ends only that one RPC: the session already settled
// the canonical request, and the turn itself continues. A real client or
// transport failure returns false, so the caller keeps full-turn failure
// behavior.
func steeringEndedPrompt(rt *TurnRuntime, key session.PromptKey, original context.Context, err error) bool {
	if rt != nil && rt.State != nil && key.ID != "" {
		if errors.Is(rt.State.PromptCause(key), session.ErrSendNow) {
			return true
		}
	}
	return session.IsSteeringCancellation(original, err)
}

// sessionIDParams is the shared JSON-RPC params body for poll-style status
// methods that only need a sessionId.
type sessionIDParams struct {
	SessionID string `json:"sessionId"`
}

// SwarmRoleInfo mirrors session.SwarmRole for JSON transport.
type SwarmRoleInfo struct {
	Name      string    `json:"name"`
	Status    string    `json:"status"`
	Detail    string    `json:"detail,omitempty"`
	Tokens    int       `json:"tokens"`
	StartedAt time.Time `json:"startedAt,omitempty"`
}

// SwarmStatusResult is the JSON-RPC result for session/swarm_status.
type SwarmStatusResult struct {
	Goal       string          `json:"goal,omitempty"`
	Active     bool            `json:"active"`
	Roles      []SwarmRoleInfo `json:"roles,omitempty"`
	TokensUsed int             `json:"tokensUsed"`
	TokensMax  int             `json:"tokensMax"`
}

// SwarmStatus handles session/swarm_status: a poll-style read of the
// session's current swarm progress. Always safe to call, including before
// any run has started (returns the zero value, Active: false).
func (m *TurnManager) SwarmStatus(ctx context.Context, params json.RawMessage) (any, error) {
	var p sessionIDParams
	if len(params) > 0 {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, fmt.Errorf("acp: parse session/swarm_status params: %w", err)
		}
	}
	if p.SessionID == "" {
		return nil, fmt.Errorf("acp: session/swarm_status requires sessionId")
	}
	rt, ok := m.lookup(p.SessionID)
	if !ok {
		return nil, fmt.Errorf("acp: unknown session: %s", p.SessionID)
	}
	if rt.State == nil {
		return nil, &jsonRPCError{Code: internalError, Message: "session has no state"}
	}
	m.recordSwarm(p.SessionID, rt.State)
	prog := rt.State.SwarmProgress()
	result := SwarmStatusResult{
		Goal:       prog.Goal,
		Active:     prog.Active,
		TokensUsed: prog.TokensUsed,
		TokensMax:  prog.TokensMax,
	}
	for _, r := range prog.Roles {
		result.Roles = append(result.Roles, SwarmRoleInfo{
			Name: r.Name, Status: string(r.Status), Detail: r.Detail,
			Tokens: r.Tokens, StartedAt: r.StartedAt,
		})
	}
	return result, nil
}

// SDDStatusResult is the JSON-RPC result for session/sdd_status.
type SDDStatusResult struct {
	Active       bool         `json:"active"`
	PlanName     string       `json:"planName,omitempty"`
	PlanPath     string       `json:"planPath,omitempty"`
	Branch       string       `json:"branch,omitempty"`
	Tasks        []string     `json:"tasks,omitempty"`
	TotalTasks   int          `json:"totalTasks"`
	DoneTasks    int          `json:"doneTasks"`
	CurrentTask  int          `json:"currentTask"`
	Phase        string       `json:"phase,omitempty"`
	Detail       string       `json:"detail,omitempty"`
	FixRound     int          `json:"fixRound"`
	MaxFixRounds int          `json:"maxFixRounds"`
	TokensUsed   int          `json:"tokensUsed"`
	TokensMax    int          `json:"tokensMax"`
	Finished     bool         `json:"finished"`
	Succeeded    bool         `json:"succeeded"`
	Gate         *SDDGateInfo `json:"gate,omitempty"`
}

// SDDStatus handles session/sdd_status: a poll-style read of the session's
// current plan-execution progress plus any pending gate. Always safe to
// call, including before any run has started.
func (m *TurnManager) SDDStatus(ctx context.Context, params json.RawMessage) (any, error) {
	var p sessionIDParams
	if len(params) > 0 {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, fmt.Errorf("acp: parse session/sdd_status params: %w", err)
		}
	}
	if p.SessionID == "" {
		return nil, fmt.Errorf("acp: session/sdd_status requires sessionId")
	}
	rt, ok := m.lookup(p.SessionID)
	if !ok {
		return nil, fmt.Errorf("acp: unknown session: %s", p.SessionID)
	}
	if rt.State == nil {
		return nil, &jsonRPCError{Code: internalError, Message: "session has no state"}
	}
	prog := rt.State.SDDProgress()
	g := rt.State.SDDGate()
	result := SDDStatusResult{
		Active:       prog.Active,
		PlanName:     prog.PlanName,
		PlanPath:     prog.PlanPath,
		Branch:       prog.Branch,
		Tasks:        prog.Tasks,
		TotalTasks:   prog.TotalTasks,
		DoneTasks:    prog.DoneTasks,
		CurrentTask:  prog.CurrentTask,
		Phase:        prog.Phase,
		Detail:       prog.Detail,
		FixRound:     prog.FixRound,
		MaxFixRounds: prog.MaxFixRounds,
		TokensUsed:   prog.TokensUsed,
		TokensMax:    prog.TokensMax,
		Finished:     prog.Finished,
		Succeeded:    prog.Succeeded,
	}
	if g.Question != "" {
		result.Gate = &SDDGateInfo{TaskN: g.TaskN, Question: g.Question}
	}
	return result, nil
}

// slotFor returns the active turn slot for a session, if any.
func (m *TurnManager) slotFor(sessionID string) *activeTurn {
	m.activeTurnsMu.Lock()
	defer m.activeTurnsMu.Unlock()
	return m.activeTurns[sessionID]
}

// stopTurnWork asks the session's command service to stop this turn's attached
// commands BEFORE the caller cancels the agent's waits and provider calls.
// Order is the contract: service acceptance precedes cancellation, so a
// command still attached to the turn is marked stopping rather than being
// killed out from under a service that never heard about the stop.
//
// A command that already handed off to the background is untouched — the
// service arbitrates that race at its own admission/detachment boundary — and
// an ordinary turn finish never calls this: only an explicit cancel does.
//
// A session with no command service (a fixture, a scoped child) reports
// ErrNoTurnStopService; the caller still cancels its own context, so a turn
// with no commands behaves exactly as before this feature. Every other failure
// is logged, never surfaced: a cancel notification cannot answer with an error,
// and a stop the service refused must still end the wait.
func (m *TurnManager) stopTurnWork(slot *activeTurn, cause string) {
	if slot == nil || slot.state == nil {
		return
	}
	token := slot.stopGroup.Load()
	if token == nil {
		// The turn reserved its slot but has not started, so it registered no
		// group yet. RequestTurnStop retains the request and the registration
		// adopts it, which is what keeps a cancel landing mid-start from being
		// lost.
		_, err := slot.state.RequestTurnStop(cause)
		if err != nil && !errors.Is(err, session.ErrNoTurnStopService) {
			slog.Default().Warn("acp: turn stop was not accepted by the command service", "error", err, "cause", cause)
		}
		return
	}
	// Stop the group directly rather than through RequestTurnStop: the group
	// this turn registered is exactly the target, and a newer operation's
	// registration must not be stopped by a cancel that names this turn.
	if _, err := token.Stop(cause); err != nil && !errors.Is(err, session.ErrNoTurnStopService) {
		slog.Default().Warn("acp: turn stop was not accepted by the command service", "error", err, "cause", cause)
	}
}

// cancelTurn stops a running turn the way session/cancel on its own connection
// does: the turn's attached commands are stopped through the session's service
// first, the turn is marked client-cancelled so its result carries that stop
// reason, and only then is its context cancelled.
//
// It is one function rather than three statements at each site because a cancel
// that reaches a turn from another connection — the reattach case — must do
// exactly what one on the turn's own connection does. Skipping any step there
// left the commands to die by context cascade and the ledger's last entry, and
// the turn-end update built from it, carrying an empty stop reason instead of
// "cancelled" (fast restart, R2 decision 3).
func (m *TurnManager) cancelTurn(slot *activeTurn) {
	if slot == nil {
		return
	}
	m.stopTurnWork(slot, cancelCause)
	slot.clientCancelled.Store(true)
	slot.cancel()
}

// Cancel is the notification handler for session/cancel. It marks the
// active turn for the named session as client-cancelled, stops the commands
// still attached to that turn, cancels its context, and returns immediately
// without waiting for the runner.
//
// Returns nil, nil. The caller dispatches this as a JSON-RPC notification;
// the return value is discarded and no response is sent to the client.
func (m *TurnManager) Cancel(ctx context.Context, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
	}
	if len(params) > 0 {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, fmt.Errorf("acp: parse session/cancel params: %w", err)
		}
	}
	if p.SessionID == "" {
		return nil, fmt.Errorf("acp: session/cancel requires sessionId")
	}

	if slot := m.slotFor(p.SessionID); slot != nil {
		// Service acceptance first, then agent cancellation: a foreground
		// command still attached to this turn is terminated, while a job that
		// already detached keeps running.
		m.cancelTurn(slot)
		return nil, nil
	}

	// With no turn of its own, this connection's cancel reaches the run it
	// follows: the session's service owns that run, so the service stops it
	// with the same cause an explicit cancel always records.
	if f := m.followerFor(p.SessionID); f != nil {
		if svc, following := f.followRun(); following && svc != nil {
			if err := svc.Stop(ctx, cancelCause); err != nil {
				slog.Default().Warn("acp: followed run's stop was not accepted",
					"session", p.SessionID, "error", err, "cause", cancelCause)
			}
		}
	}
	// A turn that outlived the connection that started it lives in the host's
	// ledger, not in this connection's slots. Its cancel is still the session's
	// to ask for, so the ask hub's held permission or question drains with it,
	// exactly as a cancel on its own connection always did (fast restart, R2).
	m.turns.cancel(p.SessionID)
	return nil, nil
}

// cancelWait is the default fallback timeout for CancelAndWait. Tests
// override it per-instance via TurnManager.cancelTimeout.
const cancelWait = 30 * time.Second

// CancelAndWait cancels the active turn for the named session and blocks
// until the runner has fully completed. Returns nil if no turn is active
// (benign double-cancel). The wait is bounded by cancelWait even when the
// caller's context never cancels (F-BUG-50).
//
// Unlike a caller's own context deadline — which ends only the wait — this is
// an explicit session-level stop, so the turn's attached commands are stopped
// before the agent is cancelled. It runs no prompt and consults no UI: every
// caller of this method is a headless lifecycle path (session close,
// close-all, and the load/resume/delete replacement), and a stop that asked a
// question would block a shutdown that has no one to ask.
func (m *TurnManager) CancelAndWait(ctx context.Context, sessionID string) error {
	slot := m.slotFor(sessionID)
	if slot == nil {
		return nil
	}

	m.stopTurnWork(slot, cancelAndWaitCause)
	slot.clientCancelled.Store(true)
	slot.cancel()

	timeout := cancelWait
	if m.cancelTimeout > 0 {
		timeout = m.cancelTimeout
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-slot.done:
		return nil
	case <-timer.C:
		return fmt.Errorf("acp: CancelAndWait timed out after %v waiting for slot %s", timeout, sessionID)
	case <-ctx.Done():
		return ctx.Err()
	}
}
