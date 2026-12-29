package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/app/session"
	"marshal/internal/contextpack"
	"marshal/internal/db"
	"marshal/internal/hooks"
	"marshal/internal/interaction"
	"marshal/internal/llm/pricing"
	"marshal/internal/llm/provider"
	"marshal/internal/llm/provider/modelcache"
	"marshal/internal/llm/routing"
	"marshal/internal/llm/schema"
	"marshal/internal/skills"
	"marshal/internal/strutil"
	"marshal/internal/tools/patch"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

const (
	// DefaultMaxToolIterations is 0: no tool ceiling unless the user sets
	// agent.max_tool_iterations. turnBudget treats base <= 0 as unlimited;
	// the overhead ceiling (maxOverheadTurns) and the progressTracker loop
	// detector remain the guardrails.
	DefaultMaxToolIterations    = 0
	DefaultMaxRetries           = 2
	DefaultMaxParallelActions   = 4
	DefaultMaxTurnContextTokens = 60000
	finalizePressureThreshold   = 2
	finalizePressureMessage     = "You are near the tool budget. Unless one specific missing fact is required, produce a final answer now using the results you already have."
	maxConsecutiveParseFailures = 3

	// LocalDefaultMaxToolIterations is the tool ceiling applied per turn
	// when the route is local (preset local_only) and the user has not set
	// agent.max_tool_iterations. An aimless local model is pure wall time —
	// observed live: 26 distinct tool calls over 7+ minutes without
	// converging — and neither the overhead cap nor the loop detector
	// catches it, because every call looks like real work. Remote routes
	// keep the unlimited default: powerful models self-limit, and long
	// autonomous runs are the point of configuring them.
	LocalDefaultMaxToolIterations = 25
	groundingNudgeMessage         = "You have not made any tool calls this turn, but this task requires code changes or commands. If the work is already done from an earlier turn, verify it now with a tool call (for example, re-read the changed file or re-run the test command) before declaring completion. Otherwise, use the appropriate tool to make the change now."
	// intentNudgeMessage is sent once per turn when a short "I'll do X next"
	// reply arrives with no tool call (see looksLikeIntentOnly).
	intentNudgeMessage       = "You said what you would do next but did not call a tool. Call the tool now, or give your final answer."
	verificationNudgeMessage = "You made changes this session (last change: %s %s) but have not verified them. Run test.run — or the project's test/build command via shell.run — before finishing. If verification is genuinely impossible (no test suite, docs-only change), say so in your final answer."
	// emptyModelResponsePlaceholder stands in for a truly empty model
	// response when recording the assistant's turn in the conversation.
	// Some providers reject the next request outright if any assistant
	// message has empty content, so the literal empty string must never be
	// sent back verbatim.
	emptyModelResponsePlaceholder = "(empty response)"
)

var ErrMaxIterationsExceeded = errors.New("agent: exceeded max tool iterations without a final answer")

var ErrModelOutputMalformed = errors.New("agent: model output could not be parsed after consecutive attempts")

// defaultIdleTimeout is how long a request may go without any streamed
// bytes before it is treated as a stalled connection. Any delta — content,
// reasoning, or tool-call — resets it, so a model that is thinking hard is
// working, not stalled. Five minutes accommodates slow first-token latency
// on loaded providers while still bounding a genuinely silent request.
const defaultIdleTimeout = 5 * time.Minute

// defaultRequestCeiling bounds a single request's total wall-clock time,
// regardless of activity. It is the backstop for a model that streams
// forever without finishing: a request that has not completed in fifteen
// minutes is stuck, not slow.
const defaultRequestCeiling = 15 * time.Minute

// isLengthFinish reports whether the provider cut the response off at the
// output-token limit ("length" for OpenAI-compatible providers, "max_tokens"
// for Anthropic-style ones). Tool calls in such a response may carry
// silently truncated arguments and must not be executed (pi's guard).
func isLengthFinish(reason string) bool {
	return reason == "length" || reason == "max_tokens"
}

// actionCarriesToolWork reports whether a parsed action would execute a
// tool: a direct call, a patch, or a parallel batch. Answers and questions
// carry no executable payload, so a truncated answer that still parsed is
// complete JSON and safe to accept (the native path likewise only guards
// when tool calls exist).
func actionCarriesToolWork(action ModelAction) bool {
	return action.Type == ActionToolCall || action.Type == ActionPatch || len(action.Actions) > 0
}

// lastWireAssistantMessage returns the content of the newest assistant message
// already on the turn's wire transcript, or "" when it holds none. It is what a
// salvaged partial is compared with: a partial that repeats the last assistant
// message with no tool call adds nothing and is not progress.
func lastWireAssistantMessage(messages []schema.ChatMessage) string {
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if m.Role != schema.RoleAssistant {
			continue
		}
		if content := strings.TrimSpace(m.Content); content != "" {
			return content
		}
	}
	return ""
}

// actionToolNames names the tools an action would have run, for the
// truncation refusal message. A batch names every entry; JSON-mode
// providers need no per-call replies.
func actionToolNames(action ModelAction) []string {
	if len(action.Actions) > 0 {
		names := make([]string, 0, len(action.Actions))
		for _, a := range action.Actions {
			names = append(names, a.Tool)
		}
		return names
	}
	return []string{action.Tool}
}

// normalizeArgs returns a canonical JSON representation of a tool's
// arguments so that {"b":1,"a":2} and {"a":2,"b":1} share the same
// cache key. Empty arguments normalise to {}.
func normalizeArgs(args json.RawMessage) ([]byte, error) {
	if len(args) == 0 || string(args) == "null" {
		return []byte("{}"), nil
	}
	var m map[string]interface{}
	if err := json.Unmarshal(args, &m); err != nil {
		return nil, err
	}
	return json.Marshal(m)
}

type RouteResolver interface {
	Resolve(class string) (routing.Route, provider.Provider, error)
}

// TurnRouteResolver is a RouteResolver that can route one turn on an explicit
// canonical model reference and effort: a Factory worker turn admitted on one
// route of an approved provider pool runs on that route while the session
// keeps its own (factory provider pools design).
type TurnRouteResolver interface {
	ResolveTurnModel(model, thinking string, role routing.AgentRole) (routing.Route, provider.Provider, error)
}

// Snapshotter tracks and restores shadow-git snapshots of the working tree.
// Aliased to session.Snapshotter so the TUI/commands and the runner share
// one definition without either package importing internal/snapshot.
type Snapshotter = session.Snapshotter

// SnapshotRecorder persists snapshot metadata to durable storage.
type SnapshotRecorder interface {
	SaveSnapshot(sessionID string, turnIndex int, hash string, files []string, at time.Time) (int64, error)
}

// WriteGate serialises tools with potential workspace effects across concurrently
// running Runners. The swarm sets one shared gate on every role runner so
// that "only one agent may write files at a time" (docs/07 swarm safety)
// holds even if a future orchestration mode overlaps role turns.
type WriteGate interface {
	// Acquire blocks until the gate is free and returns its release func.
	Acquire() (release func())
}

// ContextWriteGate is the cancelable form of WriteGate. A gate that implements
// it lets a waiting tool admission wake when user steering interrupts the
// operation it belongs to, instead of blocking until whatever holds the token
// finishes. The legacy Acquire is still honoured for gates that do not: those
// calls stay waiting-safe, since a fake gate in a test cannot honestly report
// that it stopped waiting.
type ContextWriteGate interface {
	// AcquireContext blocks until the gate is free or ctx ends. A canceled
	// acquisition returns a nil release and ctx's error, and must not consume
	// the token.
	AcquireContext(ctx context.Context) (release func(), err error)
}

// WatchTransferrer re-parents a subagent's once watches to the parent and
// stops its repeat watches when the subagent ends. It is a small interface
// so the runner can reach the watch manager without importing internal/watch
// directly. The real reason for the leaf watchctx package (and this
// interface) is a TEST-only cycle: internal/tools/native's test package
// imports internal/agent, and internal/watch imports internal/tools/native,
// so internal/agent importing internal/watch would pull the agent package
// into the native test build and create a cycle. app.go wires the concrete
// manager.
type WatchTransferrer interface {
	// TransferFromSubagent re-parents the owner's once watches to the
	// parent (owner "") and stops its repeat watches.
	TransferFromSubagent(owner string)
}

// HookRunner executes user-configured pre_tool_use and turn_end lifecycle
// hooks. The interface is declared package-local so unit tests can supply a
// fake without depending on internal/hooks. A nil HookRunner on a Runner
// disables hook execution entirely.
type HookRunner interface {
	RunPreToolUse(ctx context.Context, input hooks.PreToolUseInput) (hooks.Output, error)
	RunTurnEnd(ctx context.Context, input hooks.TurnEndInput) (hooks.Output, error)
}

// MemoryProvider supplies durable project memories for injection into the
// context pack at the start of each turn. It returns contextpack.MemoryNote
// so that internal/agent does not depend on the storage layer behind it.
type MemoryProvider interface {
	Memories(projectID int64) ([]contextpack.MemoryNote, error)
}

// PreferenceProvider supplies the local host's active personal preferences for
// one turn's prompt snapshot. It is called once per turn boundary.
type PreferenceProvider interface {
	Preferences(ctx context.Context) ([]contextpack.PreferenceNote, error)
}

// Runner drives one agent turn end to end: classify -> (optionally plan) ->
// loop { call the model, parse its action, execute or answer } -> summarise.
// It is the only thing in Marshal that calls Provider.Chat, Registry.Lookup,
// and PolicyEngine.Evaluate together — everything else (TUI, tools,
// registry, policy) stays decoupled and is exercised independently by
// Milestones C-G's own tests.
//
// Concurrency contract:
//
//   - A *Runner is NOT safe for concurrent calls to Run() / RunTask() on
//     the same instance. Callers (TUI, swarm orchestrator) must serialise
//     RunTask invocations.
//
//   - A *Runner IS safe for sequential re-use: after one RunTask returns,
//     the next call starts from a clean per-turn state. Fields that persist
//     across calls (Provider, Registry, Policy, State, Model, RouteResolver,
//     Now, MaxToolIterations, MaxRetries, MaxTurnContextTokens, IdleTimeout,
//     RequestCeiling, ReconnectMaxWait, ResponseFormat (seed), NativeTools,
//     MaxParallelActions, MaxToolResultChars,
//     ForceClass, SkillIndex, Role, WriteGate, UsageObserver,
//     MetricsObserver, Snapshotter, SnapshotRecorder, HookRunner, TitleManager,
//     RunTaskFunc, PlanFirst, HistoryBudgetTokens, MemoryProvider, ProjectID,
//     fileIndexCache) are initialised once; resolveRoute may lower
//     MaxTurnContextTokens (never raise it) when the route-resolved model's
//     context window is smaller than the configured value — the configured
//     value is a ceiling, and a reduction persists into later RunTask
//     calls. The seed persists across RunTask calls.
//
//   - Per-turn state (tracker, stats, route, pressureMessageSent,
//     consecutiveParseFailures, consecutiveEmpty, turnFinishReason,
//     contextPackMsgIndex) is reset at the top of RunTask and never shared
//     across calls.
//
//   - tracker, stats, and ForceClass have dedicated mutexes for their
//     accessor methods (withStats, trackerMu, forceClassMu). All other
//     field reads and writes are not synchronised — hence the
//     single-caller-at-a-time rule.
type UsageObserver func(usage schema.TokenUsage)

// QuotaObserver receives subscription quota state from a provider that
// reports it. Separate from UsageObserver because quota is provider-specific
// (only OAuth-backed providers emit it) and consumers that care about token
// accounting do not necessarily care about subscription windows.
type QuotaObserver func(quota schema.QuotaInfo)

type Runner struct {
	Provider provider.Provider
	Registry *registry.Registry
	Policy   *policy.PolicyEngine
	// Authorizer binds the policy engine to this runner's live interaction
	// authority. Every dispatch evaluates through it, so a cached result, a
	// hook rewrite or an edited approval is re-checked against the authority
	// that is live now rather than the one that was live when the call was
	// queued. Constructed from Policy and State in NewRunner and copied by
	// CopyFrom; nil only for a bare struct literal, which fails closed.
	Authorizer         *policy.Authorizer
	State              *session.State
	Model              string
	RouteResolver      RouteResolver
	MemoryProvider     MemoryProvider
	PreferenceProvider PreferenceProvider
	ProjectID          int64
	Now                func() time.Time
	// SnapshotCaptureDeadline bounds one pre-write snapshot capture. Zero uses
	// snapshotCaptureDeadline; tests inject a short bound and a fake snapshotter
	// so the timeout is exercised without spending five real seconds.
	SnapshotCaptureDeadline time.Duration
	// SnapshotColdCaptureDeadline bounds the pre-write capture of a workspace
	// that has no snapshot yet. Zero uses snapshotColdCaptureDeadline.
	SnapshotColdCaptureDeadline time.Duration
	// Sleep backs the reconnect wait loop's backoff. Nil means a ctx-aware
	// time.Sleep; tests substitute an instant (or clock-advancing) fake so
	// reconnect behaviour can be exercised without real waiting.
	Sleep func(ctx context.Context, d time.Duration) error
	// CapacityMaxWait is the total time a model call waits out a provider's
	// capacity, overload or rate-limit answer before it gives up. Zero uses
	// DefaultCapacityMaxWait; a negative value turns the wait off, so such an
	// answer is retried like any other failure.
	CapacityMaxWait      time.Duration
	MaxToolIterations    int
	MaxRetries           int
	MaxTurnContextTokens int
	// TemperatureOverride, when non-nil, wins over the resolved route's
	// preset temperature for every turn of this runner (set for named
	// custom agents and ad-hoc agent.run children).
	TemperatureOverride *float64
	// ThinkingOverride, when non-empty, wins over the resolved route's
	// preset thinking/reasoning-effort setting.
	ThinkingOverride string

	// temperatureLockedWarned records providers whose temperature-locked
	// drop has already been warned about, so the warning fires once per
	// provider per runner instead of on every turn. Guarded by
	// temperatureLockedMu; the nil zero value is safe (NewRunner needs no
	// change) and a fresh session re-warns once, which matches the
	// one-time-warning intent without cross-session package state.
	temperatureLockedWarned map[string]bool
	temperatureLockedMu     sync.Mutex
	// thinkingLoopCounts records confirmed mid-stream thinking-loop aborts
	// per provider|model, so a model that loops repeatedly gets exactly one
	// escalation warning per runner lifetime. Guarded by thinkingLoopMu; the
	// nil zero value is safe (NewRunner needs no change) and nothing is ever
	// persisted, so a fresh session starts counting from zero.
	thinkingLoopCounts map[string]int
	thinkingLoopMu     sync.Mutex
	// lastToolImages is the image list of the most recent tool result this
	// run produced. A parent hoists them onto the child's report, so a
	// subagent that took a screenshot shows it to the parent without
	// replaying the child's whole transcript.
	lastToolImages []schema.ImageRef
	// toolImagesMu guards lastToolImages. A run handles one turn at a time,
	// but a single step's read-only tools execute concurrently
	// (executeActions phase 2), so two image-bearing results can be recorded
	// at once. The parent takes them only after the child's turn settled.
	toolImagesMu sync.Mutex
	// IdleTimeout bounds how long a request may go without any streamed
	// bytes before it is treated as a stalled connection. Any delta —
	// content, reasoning, or tool-call — resets it. Zero uses
	// defaultIdleTimeout.
	IdleTimeout time.Duration
	// RequestCeiling bounds a single request's total wall-clock time,
	// regardless of activity. It is the backstop for a model that streams
	// forever without finishing. Zero uses defaultRequestCeiling.
	RequestCeiling time.Duration
	// ReconnectMaxWait bounds the total time waitForConnectivity will
	// spend resending a dropped chat request before failing the turn.
	// Zero uses defaultReconnectMaxWait.
	ReconnectMaxWait   time.Duration
	ResponseFormat     *schema.ResponseFormat
	NativeTools        bool
	MaxParallelActions int
	MaxToolResultChars int
	ForceClass         string // if set, overrides Classify() in Run()
	SkillIndex         *skills.Index

	// Pricing holds the resolved per-token-category rates for the active
	// model, used by emitMetrics to compute EstimatedCostCents. Set by
	// app.go from the resolved route preset via pricing.Lookup. Zero value
	// means local/unpriced (cost = 0).
	Pricing pricing.ModelPricing
	// PricingKnown reports whether the configured model has a stated price
	// (pricing.Known), so an all-zero Pricing is reported as unpriced rather
	// than as free. Set beside Pricing.
	PricingKnown bool

	// SuppressParseRepairFeedback silences the note that tells the model its
	// envelope was repaired. Repairs still happen and are still counted —
	// only the per-incident feedback message is dropped, for users who want
	// the tokens back. Set from agent.parse_repair_feedback = false.
	SuppressParseRepairFeedback bool

	// VerificationGate is the global fallback for the verification nudge
	// (agent.verification_gate). A per-preset verification_gate overrides
	// it per turn; the per-turn effective value is computed after
	// resolveRoute and consulted at the two gate sites. Default false:
	// the gate is opt-in.
	VerificationGate bool

	// ModelProbe reports the provider's own cached limits for a model.
	// Nil means "no probe available" — resolution falls back to Marshal's
	// documented defaults, and nothing clamps.
	ModelProbe func(provider, model string) ModelProbe

	// VisionOverrides is the shared record of which provider/model pairs
	// refused image input. The router reads it to take images off a route;
	// this runner writes it when a rejection is observed. Both sides hold
	// the same registry, loaded once where the runtime is built, and its
	// lock is what lets a background child resolve a route while this
	// runner learns a rejection.
	VisionOverrides *modelcache.Registry
	// SaveVisionOverrides persists VisionOverrides after a learned
	// rejection. Nil (tests, headless paths) means "learn without saving".
	SaveVisionOverrides func(modelcache.CapabilityOverrides) error
	// ProviderConfigHash fingerprints a provider's configuration for the
	// rejection record. Nil records "": a repointed endpoint then keeps
	// the learned rejection, which is the harmless direction.
	ProviderConfigHash func(providerName string) string
	// ImageSource resolves the refs this runner puts on the wire. Nil means
	// this runner cannot carry images: encoders fail loudly on a ref rather
	// than silently sending text only. The runtime's payload store satisfies
	// it, and the request gate also asks it which refs still exist.
	ImageSource schema.ImageSource

	// clampNoticeKey identifies the clamp currently bannered, so a changed
	// route or a different clamp re-notices while an unchanged clamp does not
	// re-stamp the notice on every turn. Empty means no clamp banner is owed.
	clampNoticeKey string

	// PlanFirst enables the legacy pre-loop planning round-trip. Default
	// false: planning happens inside the loop like every mainstream agent
	// (crush/kimi/opencode/pi), saving a model call and avoiding a pinned
	// plan that mid-turn compaction can orphan.
	PlanFirst bool

	// HistoryBudgetTokens caps replayed prior-turn history (0 = default).
	HistoryBudgetTokens int

	// Role selects the system-prompt role addendum. Zero value behaves as
	// RoleGeneral, so existing single-agent construction is unchanged.
	// Swarm sub-runners set this to planner/repo_scout/implementer/reviewer.
	Role AgentRole

	// ActorLabel names this runner in step owner labels ("reviewer #1",
	// "implementer", a custom agent's name). Empty for the orchestrator,
	// which has no owner label; a prettified role name is used when a role
	// is set but no label was given.
	ActorLabel string

	// NarrationPrompt adds milestone narration guidance to the native-tools
	// system prompt. IntentNudge re-prompts once per turn
	// when a short forward-intent sentence arrives with no tool call.
	NarrationPrompt bool
	IntentNudge     bool

	// curStep is the step opened for the model response in flight, and
	// curModel/curProvider the route it used. Written only by the run loop
	// between model calls; tool workers only read them.
	curStep     session.StepID
	curModel    string
	curProvider string

	// SystemPromptAddendum, when non-empty, is appended to the system
	// prompt after the role addendum. Set by custom-agent runner
	// construction (roleRunnerSpec.newRunner) when a custom agent is
	// bound to the role.
	SystemPromptAddendum string

	// WriteGate serialises non-read-only tool execution. When nil, no
	// serialisation is performed (default single-agent behaviour).
	WriteGate WriteGate

	// WatchTransferrer, when set, is invoked when a subagent finishes or is
	// killed so its once watches re-parent to the parent and its repeat
	// watches stop. Wired in app.go to the watch manager. Nil disables
	// ownership transfer (tests, or no watch manager).
	WatchTransferrer WatchTransferrer

	// CacheInvalidator, when non-nil, runs after every non-read-only tool
	// completes, in addition to clearing this runner's own session tool
	// cache. agent.run children wire it to the PARENT session's
	// ClearToolCache: execute.go only sees its own state's writes, so a
	// background child's edits would otherwise leave the parent serving
	// cached pre-write reads.
	CacheInvalidator func()

	// ExecutionControl, when set, is the conversation's command service seam:
	// the runner registers an operation stop group before its turn dispatches
	// any provider or tool work, so an explicit turn stop has a precise target
	// (the commands still attached to this turn) instead of only a cancelled
	// context. Nil disables registration; the turn then stops only its own
	// waits, exactly as before this feature.
	ExecutionControl ExecutionControl

	// stopGroup is the stop group the current turn's tool calls belong to, and
	// ownStopGroup records whether THIS runner created it (direct use with no
	// parent registration) so ordinary cleanup clears only its own. Both are
	// per-turn state, written by RunTask on its single goroutine and read by
	// tool execution on the same turn.
	stopGroup    *session.TurnStopToken
	ownStopGroup bool

	UsageObserver UsageObserver

	// QuotaObserver, when set, receives subscription quota state after each
	// chatOnce whose provider reported it (OAuth-backed providers). Nil
	// disables recording; providers that report no quota never call it.
	QuotaObserver QuotaObserver

	// CalibrationObserver, when set, receives the wire messages and the
	// provider-reported prompt-token count after each chatOnce that reports
	// usage. Used by the rollover calibration harness to record paired
	// estimator-vs-provider observations. Nil disables recording.
	CalibrationObserver func(wire []schema.ChatMessage, promptTokens int)

	// MetricsObserver, when set, receives one TurnMetrics per RunTask,
	// emitted on every exit path (answer, salvage, failure). Nil disables
	// collection output; counter bookkeeping still runs.
	MetricsObserver func(TurnMetrics)

	// CompactionObserver, when set, is invoked after each successful
	// compaction/rollover rebuild of the wire history. No production caller
	// sets it since the knowledge pass was removed. Nil disables.
	CompactionObserver func()

	Snapshotter      Snapshotter
	SnapshotRecorder SnapshotRecorder

	// snapshotWarnings deduplicates the user-visible "no rollback snapshot"
	// warnings this runner emits (see snapshot_warning.go). It is unexported
	// on purpose: it is internal bookkeeping, not part of the construction
	// contract, and a Runner assembled as a bare struct literal still warns
	// — it simply cannot suppress, which is the safe direction to fail in.
	// An in-place config reload keeps this state (CopyFrom does not touch it),
	// so a reload does not re-warn about a condition the user already knows
	// about.
	snapshotWarnings *SnapshotWarningState

	// HookRunner, when set, runs pre_tool_use and turn_end lifecycle hooks
	// against every tool call. The interface is kept package-local so tests
	// can substitute a fake without depending on internal/hooks internals.
	// nil disables hook execution.
	HookRunner HookRunner

	// HookEngine, when set, builds a fresh authority-bound registry engine for
	// each lifecycle evaluation. When it fails, the legacy HookRunner is never
	// used as a fallback. Nil keeps the legacy path.
	HookEngine HookEngine
	// hookState is the per-turn continuation budget state. hookMu guards it,
	// the recorded activity and the resolved continuation limit.
	hookMu       sync.Mutex
	hookState    hooks.State
	hookActivity []hooks.Activity
	hookLimit    int
	// hookNotes carries harness feedback (diffs, warnings) produced during one
	// tool call's hook evaluation. It is drained into that call's result.
	hookNotesMu sync.Mutex
	hookNotes   []string
	// hookWriteSeq counts hook-observed workspace writes in this turn.
	hookWriteSeq uint64
	// hookBaseline is the turn's rollback baseline hash used around hook
	// commands. It is captured lazily once per turn and never overwritten.
	hookBaselineMu sync.Mutex
	hookBaseline   string
	// hookExecMu serializes external hook command launches (and their
	// workspace scans) for this runner so concurrent evaluations never
	// attribute one hook's writes to another entry.
	hookExecMu sync.Mutex
	// RecordHookWrite writes hook-observed paths into the session's file
	// ledger with the hook actor. root is the runner's active workspace root
	// the paths are relative to. Nil leaves file tracking untouched.
	RecordHookWrite func(root string, paths []string)
	// pendingProposal holds the draft a blocked completion kept for retry or
	// recovery, with its report, state and input. Guarded by hookMu.
	pendingProposal *proposal
	// hookTurnID and hookTurnUserMsgID anchor the current turn's hook records
	// to the originating user message. hookTurnRevision is the last committed
	// revision of that turn's record. Guarded by hookMu.
	hookTurnID        string
	hookTurnUserMsgID int64
	hookTurnRevision  int64
	// hookRecoverMu serializes a blocked retry for this runner; a concurrent
	// retry answers busy. hookStoreMu serializes checkpoint writes.
	hookRecoverMu sync.Mutex
	hookStoreMu   sync.Mutex

	// TitleManager, when set, is invoked at the start of every user turn to
	// generate the initial title or re-title when the user explicitly starts
	// a new task. The call is armed at turn start and issued once the main
	// request is in flight; it is bounded by the turn at the join, and its
	// failures never block the turn.
	TitleManager TitleManager

	// titleArm holds this turn's title call until the first stream event proves
	// the main request is in flight. Swapped to nil by dispatchOffPathTitle.
	titleArm atomic.Pointer[offPathTitleArm]

	// offPath is this turn's background-work group. Written once at turn start on
	// the turn's own goroutine and read only from it; the goroutine keeps its own
	// reference.
	offPath *offPathGroup

	// Classifier, when set, is consulted once per Run when keyword
	// classification falls through to ClassQuestion. Intended as a cheap
	// one-shot router-role call (NewModelClassifier). Errors and unrecognized
	// answers leave the keyword class in place. Nil disables it.
	Classifier func(ctx context.Context, goal string) (TaskClass, error)

	// tokenRatio scales estimateTokens toward provider-reported prompt
	// tokens. 0 means unset (raw estimates). See calibration.go.
	// Written by notePromptTokens and read by calibratedEstimate on the
	// single Run/RunTask goroutine; never touched from parallel tool
	// execution, so it needs no lock (and is deliberately not part of
	// CopyFrom).
	tokenRatio float64

	// semTracker tracks tool-referenced paths for mid-turn semantic
	// re-queries (AI-10). Per-RunTask; nil outside Run. Guarded by its own
	// mutex because read-only tools mutate it from parallel goroutines.
	semTracker *semanticRequeryTracker

	// RunTaskFunc overrides RunTask for testing (see the named type below).
	RunTaskFunc RunTaskFunc

	forceClassMu   sync.Mutex
	promptAccessMu sync.Mutex
	// reloadMu guards the reloadable configuration adopted by CopyFrom and
	// InstallReload. A turn holds it for reading from RunTaskWithImages entry to
	// its return, so a config reload writes those fields only between turns and
	// never while a turn or its parallel tool goroutines are reading them. It is
	// an RWMutex rather than a snapshot because the reads are spread across
	// execute.go/chat.go/finalize.go, which the turn reaches through the same
	// runner value.
	//
	// Nothing may wait for the write side while holding a lock a turn needs in
	// order to finish. A turn can block for an access decision, and the resolver
	// for that decision takes runtime locks, so a reload that waited here while
	// holding them would deadlock with the prompt still on screen. Reloads
	// therefore install through InstallReload, which adopts the rebuilt fields
	// at a turn boundary and never waits for the turn.
	reloadMu sync.RWMutex
	// reloadApplyMu serialises an install. It is never held across a turn:
	// applyPendingReload takes reloadMu by TryLock only.
	reloadApplyMu sync.Mutex
	// reloadPendingMu guards the install waiting for the turn in flight to end:
	// the adoption itself, the generation it will archive into, and the
	// retirement signals its callers hold.
	//
	// reloadLanded holds one channel per install that has not been adopted yet,
	// closed together when an adoption lands. A superseded install is closed with
	// its replacement rather than left waiting: the newer configuration is built
	// from the newer config and carries the whole field set, so nothing ever
	// adopts the superseded one, and a caller waiting on it would wait for a
	// boundary that no longer changes anything.
	reloadPendingMu  sync.Mutex
	reloadPending    func()
	reloadPendingGen string
	reloadLanded     []chan struct{}
	promptAccess     interaction.State
	approvalMu       sync.Mutex
	tracker          *progressTracker
	trackerMu        sync.Mutex
	// evidence is this turn's ordered verification ledger. It is reset at the
	// start of each user turn and never shared with a sibling runner; evidenceMu
	// guards the pointer so a turn reset and a tool worker cannot race.
	evidenceMu sync.Mutex
	evidence   *turnEvidence
	stats      *turnStats
	statsMu    sync.Mutex
	// progressChanged records that a tool result in the current step changed a
	// file or moved a todo to completed (progress_nudge.go). Tool calls in one
	// step may run in parallel, so it is guarded by progressMu.
	progressMu      sync.Mutex
	progressChanged bool

	// steeringOutcomeMu guards steeringOutcomes, the per-operation ledger of
	// what the user's steering actually settled while a tool batch ran. It is
	// keyed by the COMPLETE OperationRef, so two sessions (or two turns) that
	// happen to share an operation ID can never merge their outcomes, and it is
	// per-turn state — deliberately not part of CopyFrom, which must not carry
	// one turn's interrupted-call evidence into the next.
	steeringOutcomeMu sync.Mutex
	steeringOutcomes  map[session.OperationRef][]session.SteeringOutcome

	// todoClock measures how long the todo list has gone unmaintained and
	// todoNudged records that this list version has already been nudged about
	// it. Both are per-turn state, reset by startTodoClock (todonudge.go).
	//
	// Guarded by todoMu, not by trackerMu: read-only tool calls run in
	// parallel, so the nudge and the todo.write reset are both reached from
	// several goroutines at once, none of which holds trackerMu at the
	// point they run.
	todoMu     sync.Mutex
	todoClock  session.TodoClock
	todoNudged bool
	// finishReasonMu guards turnFinishReason, which is written by RunTask
	// (the model-response writer) and read by logToolCall from parallel tool
	// execution goroutines.
	finishReasonMu sync.Mutex

	// turnBudget is set by RunTask to point to its local budget so that
	// executeNativeAskUser / executeNativeQuestionAsk can charge a native
	// ask round-trip against it (mirroring the envelope path's
	// budget.overhead++ in ActionAskUser / ActionQuestionAsk). An ask
	// round-trip is overhead, not work: it must not eat the tool budget,
	// but it still needs a ceiling so ask→decline→ask cannot loop forever.
	// Nil outside of RunTask.
	turnBudget *turnBudget

	// invalidArgsThisRound counts tool calls rejected for schema violations
	// during the current executeNativeToolCalls pass. Guarded by trackerMu.
	invalidArgsThisRound int

	// DigestModel is the model name to use for LLM-based digest generation
	// during rollover. When empty, the runner's primary Model is used.
	DigestModel string

	// Rollover manages context-window archival and cross-turn generation
	// rollover. When nil, all rollover operations are no-ops.
	Rollover *Rollover
	// liveRollover mirrors Rollover for readers outside a turn that must not take
	// reloadMu. GenerationIsInUse answers which generation the conversation
	// archives into now, and a failing reload asks it while already holding the
	// runtime gates a turn needs: taking the read side there would wait for the
	// turn, and a turn can be blocked on the approval those gates are holding up.
	// The pointer is published atomically instead; the controller behind it is
	// internally synchronized, so Current and Progress stay consistent.
	liveRollover atomic.Pointer[Rollover]

	// CloseRolloverOnDone, when true, tells RunTask to close the rollover
	// controller after the task finishes. Used for ephemeral child-session
	// runners (SDD pipeline roles) so their generation rows get an end timestamp.
	CloseRolloverOnDone bool

	// turnFinishReason is the provider finish reason of the most recent model
	// response this turn, stamped onto every audit event by logToolCall. It is
	// per-turn state: reset at the top of RunTask, never shared across calls.
	// Kept on the Runner rather than threaded through the execution call chain
	// because the tool executor is several frames below where the reason is
	// known. Guarded by finishReasonMu for concurrent access from tool
	// execution goroutines.
	turnFinishReason string
	// EnableSteering opts this runner into Send now. An enabled runner whose
	// turn is eligible opens the steering turn at entry, and every model call
	// and tool batch beneath it runs as an interruptible operation. Off by
	// default: the control is only meaningful for a conversation the runtime
	// has installed an interruption handler on, and a runner used directly (a
	// test, an embedded caller) has none — registering controls there would
	// advertise an interruption nothing can serve. Opting in is necessary but
	// not sufficient; the role/depth predicate in RunTask stays authoritative,
	// so an enabled runner later used as a child still registers nothing.
	EnableSteering bool
	// steeringTurnID is the eligible turn this runner's model calls and tool
	// batches belong to, empty when steering is not in play. It is set by the
	// turn entry point that opened the eligible turn and read by every
	// operation scope below it (see withModelOperation). Per-runner state,
	// deliberately NOT copied by CopyFrom: a reload must not repoint an
	// in-flight invocation at the rebuilt runner's empty field.
	steeringTurnID string

	// turnRequestOptions carries the resolved max-token and context-window
	// limits for the current turn, derived from the resolved route. Per-turn
	// state: populated after resolveRoute in RunTask, reset before the turn
	// returns, never shared across calls. Not part of CopyFrom.
	turnRequestOptions turnRequestOptions
	// contextPackMsgIndex tracks the position of the single context-pack
	// message in the current turn's wire transcript. -1 means no context-pack
	// message is currently tracked. Reset at the start of each RunTask.
	contextPackMsgIndex int
	// packFrozenForTurn records that this turn's context-pack message has
	// already been rendered onto the wire. A steering message can pin a file
	// mid-turn; the pin updates the pack (PinFiles) for the NEXT turn, but
	// re-rendering the message now would rewrite bytes the provider has already
	// cached and cost the whole prefix on every later step. While this is set
	// the rendered message is left untouched and the pinned file's content rides
	// the steering message itself (steeredFileBlocks). Cleared whenever the wire
	// is legitimately rebuilt, because those paths reset contextPackMsgIndex.
	packFrozenForTurn bool
	// packFrozenAbsent records that the frozen prefix carries NO context-pack
	// message, because the pack was empty (or rendered empty) when the turn's
	// first request went out. The freeze must cover that case as well: a pin
	// arriving mid-turn makes the pack non-empty, and inserting a message for it
	// at index 1 would shift every byte the provider already cached — the same
	// rewrite the freeze exists to prevent, and it would also deliver the pinned
	// content twice (the steering message already carries it). Cleared with the
	// freeze on every wire rebuild.
	packFrozenAbsent bool
	// toolChoiceNoneOff records providers that cannot honour tool_choice
	// "none": they rejected it, or the model called a tool anyway.
	// Tools-disabled calls to them omit the tool definitions for the rest
	// of this runner's life. See chatWithRetryNoNativeTools.
	toolChoiceMu      sync.Mutex
	toolChoiceNoneOff map[string]bool
	// discoveredModels is the model-discovery snapshot the agent roster
	// renders from, read once per runner (one session). See agentRoster.
	rosterMu         sync.Mutex
	discoveredModels map[string][]schema.ModelInfo
	// turnToolResultChars is the tool-result character cap derived from
	// this turn's context threshold. Per-turn state: reset at the top of
	// RunTask. 0 means "not derived yet"; toolResultChars falls back to
	// the package default.
	turnToolResultChars int
	// emittedSkills tracks which active skills already have their body on
	// the current turn's wire transcript, so appendSkillBodies stays
	// idempotent across loop iterations. Per-turn state: reset at the top
	// of RunTask and whenever the wire is rebuilt from scratch.
	emittedSkills map[string]bool
	// fileIndexCache memoises the per-project file index across RunTask
	// calls and across steering-message drains. Auto-invalidates when the
	// projectID changes (see fileIndexCache.get).
	fileIndexCache fileIndexCache
}

// RunTaskFunc, if non-nil, overrides RunTask for testing. It returns a
// canned Task without calling the provider. Used by the SDD orchestrator
// tests to inject scripted responses.
type RunTaskFunc func(ctx context.Context, prompt string) (*Task, error)

func NewRunner(p provider.Provider, reg *registry.Registry, pol *policy.PolicyEngine, state *session.State, model string) *Runner {
	r := &Runner{
		Provider:           p,
		Registry:           reg,
		Policy:             pol,
		State:              state,
		Model:              model,
		Now:                time.Now,
		MaxToolIterations:  DefaultMaxToolIterations,
		MaxRetries:         DefaultMaxRetries,
		MaxParallelActions: DefaultMaxParallelActions,
		// 0 means "derive from this turn's context threshold" — see
		// toolResultChars. Same reason as MaxTurnContextTokens above.
		MaxToolResultChars: 0,
		// 0 means "derive from the resolved model window" — see
		// effectiveTurnThreshold. Seeding the default here made every turn
		// look like an explicit user ceiling and left the derivation dead.
		MaxTurnContextTokens: 0,
		tracker:              newProgressTracker(),
		// Pre-allocated so suppression works for every runner built through
		// NewRunner, which is every production construction path.
		snapshotWarnings: NewSnapshotWarningState(),
	}
	// The authorizer is the one place a dispatch asks "may this run now?".
	// It reads the session's live authority, so a mode change, a ceiling or a
	// workspace switch between queueing and launch is visible to the decision
	// instead of being frozen into the engine at construction.
	if state != nil && pol != nil {
		r.Authorizer = policy.NewAuthorizer(pol, state.InteractionAuthority())
	}
	return r
}

// toolResultChars resolves the character cap for a single tool result:
// an explicit user setting wins, then this turn's window-derived value,
// then the package default. Never returns 0 — SummarizeToolResult reads
// 0 as "skip the cap" while spillToolResult reads it as "use the
// default", and the runner must not depend on either reading.
func (r *Runner) toolResultChars() int {
	if r.MaxToolResultChars > 0 {
		return r.MaxToolResultChars
	}
	if r.turnToolResultChars > 0 {
		return r.turnToolResultChars
	}
	return DefaultMaxToolResultChars
}

func (r *Runner) SetForceClass(class string) {
	r.forceClassMu.Lock()
	r.ForceClass = class
	r.forceClassMu.Unlock()
}

func (r *Runner) setTurnFinishReason(reason string) {
	r.finishReasonMu.Lock()
	r.turnFinishReason = reason
	r.finishReasonMu.Unlock()
}

func (r *Runner) getTurnFinishReason() string {
	r.finishReasonMu.Lock()
	defer r.finishReasonMu.Unlock()
	return r.turnFinishReason
}

// AnswerGate satisfies ACP's AgentRunner. The interactive runner has no
// human gates; this is a no-op.
func (r *Runner) AnswerGate(string) {}

// CopyFrom adopts other's reloadable configuration, waiting for the turn in
// flight to finish. It is the direct form, for a caller that is certain it holds
// no lock a turn needs in order to end.
//
// A caller that may run while a turn is in flight — a config reload, which holds
// the runtime gates a turn's access decision needs — uses InstallReload instead.
// Waiting here while holding one of those gates deadlocks against a turn that is
// blocked on an approval the reload itself is preventing.
func (r *Runner) CopyFrom(other *Runner) {
	if other == nil {
		return
	}
	r.reloadMu.Lock()
	defer r.reloadMu.Unlock()
	r.copyReloadable(other)
}

// InstallReload adopts other's reloadable configuration at a turn boundary
// without ever waiting for a turn. When no turn is in flight the fields are
// adopted before it returns; when one is, they are adopted when it ends or when
// the next turn starts, so the turn in flight finishes under one consistent
// configuration and the change applies to the next one.
//
// adopt, when non-nil, runs under the same write lock immediately after the
// field copy, for the caller's re-assertions that the copy itself does not
// carry (the session's force class, the policy engine's config source).
//
// A reload must use this rather than CopyFrom: a turn can sit waiting for an
// access decision, and resolving that decision takes the runtime gates the
// reload holds, so a reload that waited for the turn would deadlock with the
// prompt still on screen.
//
// The returned channel is closed once the install has actually been adopted —
// immediately, when no turn was in flight — and is what a caller retiring the
// resources the previous configuration owned waits on. Those resources include
// the MCP clients the previous registry's tool handlers dial: the turn in flight
// still looks tools up in that registry, so closing them at reload time rather
// than at the boundary fails every such call the turn makes after the reload.
func (r *Runner) InstallReload(other *Runner, adopt func()) <-chan struct{} {
	landed := make(chan struct{})
	if r == nil || other == nil {
		close(landed)
		return landed
	}
	// Capture the generation the waiting install archives into, so a later
	// reload's rollback can tell a candidate it is discarding from a generation
	// the conversation is about to adopt. other is a fresh rebuild that no turn
	// reads, so this read needs no lock of its own.
	genID := ""
	if other.Rollover != nil && other.Rollover.Controller != nil {
		genID, _, _ = other.Rollover.Controller.Current()
	}
	r.reloadApplyMu.Lock()
	defer r.reloadApplyMu.Unlock()
	// A rebuild that arrives before an earlier one was adopted replaces it: the
	// newest configuration is built from the newest config and carries the whole
	// set of fields, so the superseded install loses nothing — and its retirement
	// signal closes with this one, because nothing waits for fields it would have
	// installed.
	r.reloadPendingMu.Lock()
	r.reloadPending = func() {
		r.copyReloadable(other)
		if adopt != nil {
			adopt()
		}
	}
	r.reloadPendingGen = genID
	r.reloadLanded = append(r.reloadLanded, landed)
	r.reloadPendingMu.Unlock()
	r.applyPendingReloadLocked()
	return landed
}

// PendingReloadGeneration reports the generation the configuration waiting to be
// installed will archive into, and "" when no install is waiting.
func (r *Runner) PendingReloadGeneration() string {
	if r == nil {
		return ""
	}
	r.reloadPendingMu.Lock()
	defer r.reloadPendingMu.Unlock()
	return r.reloadPendingGen
}

// GenerationIsInUse reports whether genID names a generation this conversation
// still archives into: the one the runner is live on, or the one a rebuilt
// configuration waiting to be installed will adopt.
//
// A reload that fails after its candidate build opens generation rows has to end
// the ones nobody else will use — and spare the ones they will. A candidate
// shares the live generation when it resumed it, and it shares the waiting
// install's generation when an earlier reload handed that rebuild over: a reload
// that turned rollover on started the row, and a later failing reload is built on
// top of it. Ending that row would leave the conversation archiving into an ended
// generation.
func (r *Runner) GenerationIsInUse(genID string) bool {
	if r == nil || genID == "" {
		return false
	}
	// The live controller through the atomic mirror, never the plain field: a
	// turn boundary assigns Rollover under reloadMu, and this reader is called
	// from a failing reload that cannot take that lock (it holds what a turn
	// needs to finish). See liveRollover.
	if roll := r.liveRollover.Load(); roll != nil && roll.Controller != nil {
		if live, _, _ := roll.Controller.Current(); live == genID {
			return true
		}
	}
	return r.PendingReloadGeneration() == genID
}

// SetRollover publishes the generation store this runner archives into, and the
// session state it reports to. Reload adoption and every build that installs a
// controller go through it so GenerationIsInUse can read the live generation
// without the reload lock; assigning Rollover directly would leave that view
// stale.
func (r *Runner) SetRollover(roll *Rollover) {
	// Stored before the plain assignment: a reader outside the lock then always
	// sees the controller the runner is adopting, never a window with neither
	// pointer reachable.
	r.liveRollover.Store(roll)
	r.Rollover = roll
}

// applyPendingReload adopts a waiting install if no turn holds the runner for
// reading. It is called at turn boundaries, the only points at which the
// reloadable fields may change.
func (r *Runner) applyPendingReload() {
	r.reloadApplyMu.Lock()
	defer r.reloadApplyMu.Unlock()
	r.applyPendingReloadLocked()
}

// applyPendingReloadLocked is applyPendingReload with reloadApplyMu held by the
// caller.
func (r *Runner) applyPendingReloadLocked() {
	// TryLock, never Lock: waiting for the write side is the wait this handoff
	// exists to avoid. A turn that holds the read side adopts the install when it
	// ends, and the next turn adopts it at entry.
	if !r.reloadMu.TryLock() {
		return
	}
	defer r.reloadMu.Unlock()
	r.reloadPendingMu.Lock()
	adopt := r.reloadPending
	landed := r.reloadLanded
	r.reloadPendingMu.Unlock()
	if adopt != nil {
		adopt()
	}
	// Cleared after the adoption, never before. Until the copy has assigned the
	// new controller, the pending generation is the only record of the row this
	// runner is about to archive into, and a failing reload's rollback asks
	// GenerationIsInUse which rows nobody will use. InstallReload publishes under
	// reloadApplyMu, which the caller holds here, so no new install can replace
	// what is being cleared.
	r.reloadPendingMu.Lock()
	r.reloadPending = nil
	r.reloadPendingGen = ""
	r.reloadLanded = nil
	r.reloadPendingMu.Unlock()
	// Signalled after the adoption, never before: a caller retiring what the
	// previous configuration owned waits on these channels, and the whole point
	// is that no turn can still be reading the replaced fields when it closes
	// them.
	for _, ch := range landed {
		close(ch)
	}
}

// copyReloadable assigns the fields CopyFrom and InstallReload adopt. The caller
// holds reloadMu for writing, so neither the turn nor its parallel tool workers
// are reading them.
func (r *Runner) copyReloadable(other *Runner) {
	r.Provider = other.Provider
	r.Registry = other.Registry
	r.Policy = other.Policy
	r.Authorizer = other.Authorizer
	r.State = other.State
	r.Model = other.Model
	r.RouteResolver = other.RouteResolver
	r.MemoryProvider = other.MemoryProvider
	r.PreferenceProvider = other.PreferenceProvider
	r.ProjectID = other.ProjectID
	r.Now = other.Now
	r.Sleep = other.Sleep
	r.CapacityMaxWait = other.CapacityMaxWait
	r.MaxToolIterations = other.MaxToolIterations
	r.MaxRetries = other.MaxRetries
	r.MaxTurnContextTokens = other.MaxTurnContextTokens
	r.IdleTimeout = other.IdleTimeout
	r.RequestCeiling = other.RequestCeiling
	r.ReconnectMaxWait = other.ReconnectMaxWait
	r.ResponseFormat = other.ResponseFormat
	r.NativeTools = other.NativeTools
	r.MaxParallelActions = other.MaxParallelActions
	r.MaxToolResultChars = other.MaxToolResultChars
	// ForceClass is read under its own mutex by an in-flight turn, so it is
	// written under that mutex too rather than as a plain assignment.
	r.forceClassMu.Lock()
	r.ForceClass = other.ForceClass
	r.forceClassMu.Unlock()
	r.SkillIndex = other.SkillIndex
	r.ModelProbe = other.ModelProbe
	r.Role = other.Role
	r.NarrationPrompt = other.NarrationPrompt
	r.IntentNudge = other.IntentNudge
	r.WriteGate = other.WriteGate
	r.WatchTransferrer = other.WatchTransferrer
	r.ExecutionControl = other.ExecutionControl
	r.UsageObserver = other.UsageObserver
	r.QuotaObserver = other.QuotaObserver
	r.CalibrationObserver = other.CalibrationObserver
	r.MetricsObserver = other.MetricsObserver
	r.Snapshotter = other.Snapshotter
	r.SnapshotRecorder = other.SnapshotRecorder
	r.DigestModel = other.DigestModel
	r.Pricing = other.Pricing
	r.PricingKnown = other.PricingKnown
	r.SystemPromptAddendum = other.SystemPromptAddendum
	r.VerificationGate = other.VerificationGate

	// Reload-owned state that a rebuild is expected to reconfigure, and that a
	// turn reads: the rollover controller (so archival and the generation
	// boundary follow the reloaded policy), the learned vision-capability
	// record, the provider fingerprint it is keyed by, the image source the
	// wire's refs resolve through, and the two route overrides.
	//
	// The controller is adopted at the LIVE generation and archive position, not
	// at the position the rebuild captured. A rebuild is built while a turn may
	// still be running, and that turn can archive into the generation or roll it
	// over before this adoption happens; carrying the captured position would
	// restart the archive numbering at a sequence the generation has already
	// used, and generation_turns has no uniqueness to catch it.
	prevTurns, prevNextSeq, carried := 0, 0, false
	if r.Rollover != nil && r.Rollover.Controller != nil {
		prevTurns, prevNextSeq = r.Rollover.Controller.Progress()
		carried = true
	}
	r.SetRollover(other.Rollover)
	if carried && r.Rollover != nil && r.Rollover.Controller != nil && r.Rollover.State != nil {
		if gen := r.Rollover.State.Generation(); gen.ID != "" {
			r.Rollover.Controller.Resume(gen.ID, gen.Seq, gen.SeedDigest, prevTurns, prevNextSeq)
		}
	}
	r.VisionOverrides = other.VisionOverrides
	r.SaveVisionOverrides = other.SaveVisionOverrides
	r.ProviderConfigHash = other.ProviderConfigHash
	r.ImageSource = other.ImageSource
	r.SuppressParseRepairFeedback = other.SuppressParseRepairFeedback
	r.TemperatureOverride = other.TemperatureOverride
	r.ThinkingOverride = other.ThinkingOverride

	// Refresh session-scoped hooks from the rebuilt runner so a config
	// reload picks up routing/role changes. CopyFrom is the only path that
	// mutates a live runner in place (app.reloadAgentRuntime) — without
	// these, reloads keep stale TitleManager/Classifier closures bound to
	// the old route.
	r.HookRunner = other.HookRunner
	r.HookEngine = other.HookEngine
	r.TitleManager = other.TitleManager
	r.Classifier = other.Classifier

	// A reload may repoint the provider, so the per-runner caches keyed to
	// the old one (tool_choice latch, roster model snapshot) start over.
	r.toolChoiceMu.Lock()
	r.toolChoiceNoneOff = nil
	r.toolChoiceMu.Unlock()
	r.rosterMu.Lock()
	r.discoveredModels = nil
	r.rosterMu.Unlock()

	// steeringTurnID is deliberately not copied. A reload rebuilds the runner
	// and CopyFrom folds it back into the live one, which may be mid-call:
	// taking the rebuilt runner's (empty) field would detach an in-flight model
	// call from the turn the user can still steer, and the source has no turn
	// of its own to offer. The destination's live ID is the only correct value.
}

// beginTurnStop registers this turn's explicit-stop group through the injected
// execution-control seam. A parent entry point that already registered the
// operation's group is reused (the runner must not orphan the target a user's
// stop names); with no registration present — a runner used directly, an
// embedded caller, a test — the runner allocates its own so the turn still has
// a stop target. Returns nil when no seam is wired at all.
func (r *Runner) beginTurnStop() (*session.TurnStopToken, string) {
	if r.ExecutionControl == nil {
		return nil, ""
	}
	token, owned := r.ExecutionControl.BeginOperation(r.actorRole())
	if token == nil {
		return nil, ""
	}
	r.stopGroup, r.ownStopGroup = token, owned
	// A stop the service accepted before this registration is reported as the
	// group's pending cause; adopting it here means the turn stops before it
	// does any work. Only a newly allocated group can carry one: a reused
	// parent registration was itself created before the stop landed.
	if owned && token.Stopped() {
		return token, token.StopCause()
	}
	return token, ""
}

// finishTurnStop clears the registration this turn OWNS. It never requests
// execution stop: a turn that ends normally leaves its detached commands
// running, and the stop decision (if any) was already taken by the service.
//
// A turn that reused a parent operation's registration owns nothing and clears
// nothing: the parent is still running, and unregistering its target mid-flight
// would make the user's next keystroke stop the wrong operation.
func (r *Runner) finishTurnStop(token *session.TurnStopToken) {
	owned := r.ownStopGroup
	r.stopGroup, r.ownStopGroup = nil, false
	if !owned || r.ExecutionControl == nil || token == nil {
		return
	}
	r.ExecutionControl.ReleaseOperation(token)
}

// executionOrigin composes the origin a managed command records for one tool
// call: the conversation, the actor that requested it, the turn whose explicit
// stop targets it, and the call's step/tool-call identity. It is stamping the
// origin AFTER approval/hook validation that matters — a call that never
// reaches a handler must not leave an admission record.
func (r *Runner) executionOrigin(stepID session.StepID, toolCallID string) session.ExecutionOrigin {
	conversation := ""
	if r.State != nil {
		conversation = r.State.SessionID()
	}
	turn := ""
	if r.stopGroup != nil {
		turn = r.stopGroup.TurnID()
	}
	step := ""
	if stepID != 0 {
		step = strconv.FormatInt(int64(stepID), 10)
	}
	return session.ExecutionOrigin{
		ConversationID: conversation,
		Actor:          r.actorRole(),
		TurnID:         turn,
		StepID:         step,
		ToolCallID:     toolCallID,
	}
}

func (r *Runner) role() AgentRole {
	if r.Role == "" {
		return RoleGeneral
	}
	return r.Role
}

// conversational reports whether the runner's role talks with a person: it may
// ask, be steered, and keeps the earlier turns' tool ledger.
func (r *Runner) conversational() bool {
	role := r.role()
	return role == RoleGeneral || role == RoleThread
}

// noteToolImages keeps the images of the most recent image-bearing tool
// result. It is called from the one place a registry.ToolResult becomes wire
// messages, so the retained set is exactly what this run surfaced.
func (r *Runner) noteToolImages(refs []schema.ImageRef) {
	if len(refs) == 0 {
		return
	}
	r.toolImagesMu.Lock()
	r.lastToolImages = refs
	r.toolImagesMu.Unlock()
}

// TakeToolImages returns and clears the images of the most recent
// image-bearing tool result. The parent takes them once, when it turns the
// child's completion into a report.
func (r *Runner) TakeToolImages() []schema.ImageRef {
	r.toolImagesMu.Lock()
	defer r.toolImagesMu.Unlock()
	imgs := r.lastToolImages
	r.lastToolImages = nil
	return imgs
}

// Run executes one full agent turn for goal. It records the user's message,
// the assistant's plan (if any), every tool call/result, and the final
// answer directly onto r.State, so the TUI's existing transcript/audit-log/
// approval rendering picks all of it up with no TUI changes.
func (r *Runner) Run(ctx context.Context, goal string) error {
	_, err := r.RunTask(ctx, goal)
	return err
}

// recordInterruptMarker documents where an interrupted (Esc-cancelled) turn
// stopped. It drains any remaining queued steering (undelivered user
// feedback), builds ONE RoleUser message containing the goal, last status,
// tools completed this turn, and each undelivered steering message, persists
// it via the same RoleUser persistence path subagent reports use (so it
// replays across restarts via buildHistoryMessages), and sets a one-line
// human summary for the user's transcript. Cancellation never salvages
// partial model text — that stays discarded by the caller.
func (r *Runner) recordInterruptMarker(task *Task, goal string, cause error) {
	var b strings.Builder
	fmt.Fprintf(&b, "[turn interrupted] Goal: %s\n", goal)
	status := "unknown"
	if act := r.State.Activity(); act.Label != "" {
		status = act.Label
	}
	fmt.Fprintf(&b, "Status when interrupted: %s\n", status)
	if tools := r.State.TakeToolAuditForInterrupt(); tools != "" {
		fmt.Fprintf(&b, "Tools completed this turn: %s\n", tools)
	} else {
		fmt.Fprintf(&b, "Tools completed this turn: none recorded\n")
	}
	for _, msg := range r.State.DrainSteeringForInterrupt() {
		fmt.Fprintf(&b, "Undelivered user feedback: %s\n", msg)
	}
	b.WriteString("The current request continues from this state.")
	r.State.AddMessage(session.RoleUser, b.String(), session.ContentTypeSubagentReport)
	r.State.SetInterruptedTurnNote(fmt.Sprintf("Turn interrupted (%v). The next turn continues from this state.", cause))
}

// failTurn fails the task, first recording an interrupt marker when the turn
// is being cancelled (Esc). Cancellation never salvages partial model text —
// res.Text stays discarded — but the marker documents where the turn stopped
// so the next turn's model and the user know exactly what happened.
func (r *Runner) failTurn(task *Task, err error) error {
	if errors.Is(err, context.Canceled) {
		r.recordInterruptMarker(task, task.Goal, err)
	}
	return r.fail(task, err)
}

// steeringCheckpoint is the single place a running turn admits user steering.
// It waits out an explicit hold on the real turn context, stages everything the
// user has queued plus the notes the settled operations produced, and appends
// each as a user message AFTER the tool results already on the wire — the model
// must see what actually happened before it sees the user's reaction to it.
//
// It is deliberately not a turn boundary: no goal is republished, no budget is
// reset, no turn index is incremented and no full-turn interrupt marker is
// emitted. What it also does NOT do is persist: an accepted entry reaches the
// transcript only when a model request actually carries it (Task 8's
// commitSteeringSubmission), so a request that never reaches the provider
// cannot leave the transcript claiming the model saw text it never received.
//
// The bool reports whether genuine USER steering arrived. The caller uses it to
// stand down the doom-loop stall finalize — an interruption note produced by the
// runtime is not a user intervention, and must not read as one.
func (r *Runner) steeringCheckpoint(ctx context.Context, messages []schema.ChatMessage) ([]schema.ChatMessage, bool, error) {
	if r.State == nil {
		return messages, false, nil
	}
	if r.steeringTurnID == "" {
		// No eligible turn, so there is nothing to stage: this is the legacy
		// mid-turn drain. Steering typed into a runner with no Send now control —
		// a direct caller, a child, an embedded test — still reaches the model
		// exactly as it always has, and is persisted here as it always was.
		if err := r.State.WaitUnheld(ctx); err != nil {
			return messages, false, err
		}
		steeringArrived := false
		var pins []contextpack.FileSnippet
		for _, msg := range r.State.DrainSteering() {
			msgPins := extractPinnedFiles(msg, r, r.ProjectID)
			pins = append(pins, msgPins...)
			enveloped := steeringEnvelope(msg)
			r.State.AddMessage(session.RoleUser, enveloped, session.ContentTypeSteering)
			messages = append(messages, schema.ChatMessage{Role: schema.RoleUser, Content: enveloped + steeredFileBlocks(msgPins)})
			steeringArrived = true
		}
		if len(pins) > 0 {
			r.State.UpdateContextPack(func(pack contextpack.Pack) contextpack.Pack {
				return contextpack.PinFiles(pack, pins)
			})
		}
		return messages, steeringArrived, nil
	}
	if err := r.State.WaitUnheld(ctx); err != nil {
		return messages, false, err
	}
	batch, err := r.State.StageSteering(r.steeringTurnID)
	if err != nil {
		// The turn closed under us — a full-turn stop, a replacement. There is
		// no longer anything to deliver into, and EndSteeringTurn has already
		// retained the text for the next turn, so the loop simply continues.
		return messages, false, nil
	}
	var pins []contextpack.FileSnippet
	for _, note := range batch.Notes {
		messages = append(messages, schema.ChatMessage{Role: schema.RoleUser, Content: note.Text})
	}
	steeringArrived := false
	for _, msg := range batch.Messages {
		// @file pins come from the RAW text, so the user's "@path" keeps
		// working. The enveloped form is what the model reads AND what
		// commitSteeringSubmission persists, so restart replay matches the wire
		// byte-for-byte. The pinned files' CONTENT rides this same message: the
		// context-pack message is frozen for the turn (see packFrozenForTurn), so
		// a pin that only updated the pack would never reach this turn's model.
		msgPins := extractPinnedFiles(msg.Text, r, r.ProjectID)
		pins = append(pins, msgPins...)
		messages = append(messages, schema.ChatMessage{Role: schema.RoleUser, Content: steeringEnvelope(msg.Text) + steeredFileBlocks(msgPins)})
		steeringArrived = true
	}
	if len(pins) > 0 {
		r.State.UpdateContextPack(func(pack contextpack.Pack) contextpack.Pack {
			return contextpack.PinFiles(pack, pins)
		})
	}
	return messages, steeringArrived, nil
}

// steeredFileBlocks renders the files a steering message pinned (`@path`) so
// their content can ride the steering message itself. Mid-turn the context-pack
// message is frozen (see Runner.packFrozenForTurn): rewriting it to insert a pin
// would change bytes the provider has already cached and cost the whole prefix
// for every later step. The pin still updates the pack, so the NEXT turn's
// prefix carries it; this keeps the current turn's model just as informed.
func steeredFileBlocks(snippets []contextpack.FileSnippet) string {
	if len(snippets) == 0 {
		return ""
	}
	var b strings.Builder
	for _, s := range snippets {
		label := s.Path
		if s.StartLine > 0 {
			label = fmt.Sprintf("%s:%d-%d", s.Path, s.StartLine, s.EndLine)
		}
		fmt.Fprintf(&b, "\n\n[file %s]\n%s", label, strings.TrimRight(s.Content, "\n"))
	}
	return b.String()
}

// withToolOperation runs one tool dispatch batch — the native calls, one
// envelope tool_call, or one patched call — under the turn's tool operation, so
// an interruption stops exactly the commands this batch launched rather than
// whichever one the keystroke happened to catch. Every call in the batch
// derives from the same context, so the batch shares one operation identity.
//
// The batch is ALWAYS joined. An operation left open would refuse the next one
// and strand the user's steering at the checkpoint, and its evidence would leak
// into a later batch. FinishSteeringOperation merges the interruption worker's
// real terminal results over the runner's own recorded evidence; the complete
// set is what a receipt reports.
func (r *Runner) withToolOperation(ctx context.Context, run func(context.Context) ([]schema.ChatMessage, error)) ([]schema.ChatMessage, error) {
	opCtx, finish := r.withToolOperationScope(ctx)
	defer finish()
	return run(opCtx)
}

// withToolOperationScope opens the turn's tool operation for one dispatch and
// returns the derived context plus an idempotent finish. Callers whose result
// is not a message batch — the envelope ask_user/question.ask waits — use this
// directly; withToolOperation is the message-returning convenience wrapper.
//
// The operation is ALWAYS joined. An operation left open would refuse the next
// one and strand the user's steering at the checkpoint, and its evidence would
// leak into a later batch.
func (r *Runner) withToolOperationScope(ctx context.Context) (context.Context, func()) {
	if r.steeringTurnID == "" || r.State == nil {
		return ctx, func() {}
	}
	if ref, ok := session.OperationFromContext(ctx); ok && ref.TurnID == r.steeringTurnID {
		return ctx, func() {}
	}
	opCtx, ref, err := r.State.BeginSteeringOperation(ctx, r.steeringTurnID, session.OperationTools)
	if err != nil {
		// Bookkeeping must never fail the work. A batch that cannot open an
		// operation runs exactly as it did before steering existed, merely
		// uninterruptible — which is precisely the case of an accepted message
		// waiting to be delivered: this batch is what delivers it.
		r.State.Logger().Debug("tool batch ran without a steering operation", "error", err)
		return ctx, func() {}
	}
	return opCtx, func() {
		r.State.FinishSteeringOperation(ref, r.takeSteeringOutcomes(ref))
	}
}

// withSetupOperation runs one short, optional piece of turn-start work under a
// setup scope, so an interruption during titling, classification or the
// turn-start capture stops that call rather than the entire turn. It never
// fails the turn: every caller has a fallback (the current title, the local
// classification), and initialization must continue exactly once either way —
// no goal is republished and the turn index is not advanced twice.
func (r *Runner) withSetupOperation(ctx context.Context, run func(context.Context)) {
	if r.steeringTurnID == "" || r.State == nil {
		run(ctx)
		return
	}
	if ref, ok := session.OperationFromContext(ctx); ok && ref.TurnID == r.steeringTurnID {
		run(ctx)
		return
	}
	opCtx, ref, err := r.State.BeginSteeringOperation(ctx, r.steeringTurnID, session.OperationSetup)
	if err != nil {
		// Pending immediate steering, or a closing turn: the optional work is
		// skipped in favour of delivering the user's text. Running it unscoped
		// would make it uninterruptible, which is worse than not running it.
		r.State.Logger().Debug("optional setup work skipped for steering", "error", err)
		return
	}
	defer r.State.FinishSteeringOperation(ref, r.takeSteeringOutcomes(ref))
	run(opCtx)
}

// resetForSteering undoes the provisional completion a refused publication
// would have carried. Without it the continued turn would keep reporting a
// status, summary or salvage reason for an answer it never published — and a
// later, genuinely published answer would inherit the stale flags.
func resetForSteering(task *Task) {
	task.Status = TaskStatusExecuting
	task.Summary = ""
	task.SalvagedReason = ""
}

// commitSteeringFinal publishes a final answer only while the turn can still
// admit it. With no eligible turn the publication is exactly what it always
// was. With one, TryFinishSteeringTurn is the atomic final-admission check, and
// it fails when accepted steering is still owed to the model — so a stale answer
// is never published over text the user is waiting to see delivered.
//
// The caller owns what a refusal means (reset the provisional status, then
// continue through the checkpoint); this helper only reports it, and runs the
// publication outside every state lock.
func (r *Runner) commitSteeringFinal(publish func()) bool {
	if r.steeringTurnID == "" || r.State == nil {
		publish()
		return true
	}
	if !r.State.TryFinishSteeringTurn(r.steeringTurnID) {
		return false
	}
	publish()
	return true
}

// RunTask is Run plus access to the finished Task, so orchestrators (the
// swarm) can read a role's final summary and status without re-parsing
// the session transcript.
func (r *Runner) RunTask(ctx context.Context, goal string) (*Task, error) {
	return r.RunTaskWithImages(ctx, goal, nil)
}

// RunWithImages is Run for a goal that carries images. They ride the goal
// message, so the turn that sends them and the turn that replays them read
// the same way.
func (r *Runner) RunWithImages(ctx context.Context, goal string, images []schema.ImageRef) error {
	_, err := r.RunTaskWithImages(ctx, goal, images)
	return err
}

// RunTaskWithImages is RunTask for a goal that carries images. A route that
// may not take them is refused before the first model call.
func (r *Runner) RunTaskWithImages(ctx context.Context, goal string, images []schema.ImageRef) (*Task, error) {
	// Early return for test injection: when RunTaskFunc is set, bypass the
	// full provider loop and return the canned result directly. Must be
	// before the defer so a nil State on the test runner does not panic.
	if r.RunTaskFunc != nil {
		return r.RunTaskFunc(ctx, goal)
	}
	// Adopt a configuration a reload handed over while this runner was busy: the
	// previous turn ended without the write side being free, or an install
	// arrived between turns.
	r.applyPendingReload()
	// Hold the reload lock for reading for the whole turn. Every reloadable
	// field this turn reads — here, in chat.go, in execute.go, in finalize.go
	// and from the parallel tool goroutines — is written only by the reload
	// install, which takes this lock for writing, so a config reload applies at
	// the turn boundary instead of racing the turn in flight. The alternative (a
	// turn-start snapshot read through every access site) cannot cover the
	// execution path without rewriting those files.
	r.reloadMu.RLock()
	defer func() {
		// Release before adopting a waiting install: it takes the write side,
		// and this turn is the boundary it was waiting for. A turn that starts
		// while the install runs adopts it at its own entry instead.
		r.reloadMu.RUnlock()
		r.applyPendingReload()
	}()
	// Start before any startup work or cancellation exit. Emission is the
	// outermost defer so elapsed time includes this turn's cleanup as well.
	startedAt := r.Now()
	// Measure the preflight phase by phase. Everything between here and the
	// first provider request runs with no transcript row, so without this a
	// slow turn is indistinguishable from a slow model. Phases are reported
	// on TurnMetrics and, past the warn threshold, logged.
	phases := newPhaseClock(r.Now, startedAt)
	task := NewTask(goal, startedAt)
	// Trusted dispatch attribution carried on the turn's context: the item,
	// approval revision, effect and phase a Factory dispatch names. A manual
	// turn has none, so it stays unattributed.
	driver, _ := acpwire.UsageDriverFromContext(ctx)
	r.statsMu.Lock()
	r.stats = &turnStats{m: TurnMetrics{
		StartedAt: startedAt,
		Goal:      strutil.Truncate(goal, 200, false),
		Role:      string(r.role()),
		Driver:    driver,
		// This runner observes every provider send at the chat boundary, so a
		// turn that makes no request is a known zero rather than unknown.
		RequestsKnown: true,
	}}
	r.statsMu.Unlock()
	defer func() { r.emitMetrics(task) }()

	// Send now: an enabled root/general conversation opens the one eligible
	// turn every operation beneath it belongs to. The predicate is deliberately
	// narrower than the flag — a child, SDD or swarm runner never registers
	// parent control, and reusing an inherited operation would let an outer
	// turn's requests steer this nested one. Registering before other operation
	// cleanup keeps the turn eligible for the whole of its own
	// cleanup (the interruption a final answer races must still be able to land)
	// and is closed exactly once, after operation cleanup has run.
	phases.begin("register")
	if r.EnableSteering && r.conversational() && r.State != nil && r.State.SubagentDepth() == 0 {
		if _, inherited := session.OperationFromContext(ctx); !inherited {
			if turnID, err := r.State.BeginSteeringTurn(ctx); err == nil {
				r.steeringTurnID = turnID
				defer func() {
					r.steeringTurnID = ""
					r.State.EndSteeringTurn(turnID, "turn complete")
				}()
			} else {
				// A second eligible turn, or a quiescing session, is not a
				// reason to fail the work: this turn simply runs unsteerable,
				// exactly as it did before the feature existed.
				r.State.Logger().Debug("send now unavailable for this turn", "error", err)
			}
		}
	}

	defer r.State.SetActivity(session.Activity{Kind: session.ActivityIdle})
	defer r.endOpenStep()
	// I-2: clear the subagent report queue at turn end. A child that
	// finishes after the final loop-top drain pushes its report to the
	// queue AND persists it as a RoleUser message. Without this clear,
	// the next turn would double-deliver: once from the queue drain and
	// once from buildHistoryMessages replaying the persisted message.
	// Discarding the queue here is safe because the persisted message is
	// the durable copy.
	defer r.State.ClearSubagentReports()
	// The same reasoning applies to the watch report queue: a watch that
	// fires after the final loop-top drain pushes its report to the queue.
	// Without clearing, the next turn would deliver it again (the queue is
	// drained at every loop-top). Unlike subagent reports (which persist at
	// push), a watch report's durable copy is written at drain time, so a
	// report discarded here would also be lost from the persisted
	// transcript. Instead of discarding, drain-and-persist the residuals:
	// each still-pending watch becomes one RoleUser watch_report message,
	// exactly as it would have been at the next drain. This keeps the
	// persisted copy bounded at one message per watch per drain/clear while
	// preserving late fires as replayable messages (see watch_reports.go).
	defer func() {
		// A residual whose entry says resume is exactly the
		// fire-in-the-final-answer-window case (spec §3): the report was
		// pushed after the final loop-top drain, the model never saw it,
		// and the turn is ending. Persist it like any residual, then arm
		// the one-shot resume latch so the runtime's idle boundary wakes
		// the session. Loop-top drains never arm the latch — the model saw
		// those reports in-turn, so there is nothing to resume into. One
		// producer, replace-on-write: two resume residuals in one
		// turn-end produce one wake; both reports persist.
		for _, rep := range r.State.DrainWatchReports() {
			r.State.AddMessage(session.RoleUser, rep.Text, session.ContentTypeWatchReport)
			if rep.Resume {
				r.State.SetWatchResume(rep.Name, rep.Repeat)
			}
		}
	}()

	priorTranscript := r.State.Messages()

	// The turn's class and route are resolved BEFORE the prompt is published.
	// An image-bearing goal that the resolved route may not take is refused at
	// this point, so the refused user message — and its images — never enter the
	// transcript where every later turn would replay them. Route resolution is
	// configuration and capability work only (no model call), so nothing slow
	// runs ahead of the prompt's publication.
	//
	// The register phase is closed here rather than after the stop-group
	// registration below: the phase recorder measures one span at a time, and a
	// span opened while another is open is a no-op — leaving classify and route
	// unmeasured. The later end() is a no-op once a phase is already closed.
	phases.end()
	r.forceClassMu.Lock()
	fc := r.ForceClass
	r.forceClassMu.Unlock()
	if fc != "" {
		task.Class = TaskClass(fc)
	} else {
		phases.span("classify", func() {
			task.Class = Classify(goal)
			if task.Class == ClassQuestion && r.Classifier != nil {
				// The classifier is optional old-intent work. Running it under a
				// setup scope means an interruption cancels the classification
				// rather than the turn; the local Classify result stands when it
				// cannot answer, so initialization continues exactly once.
				var class TaskClass
				r.withSetupOperation(ctx, func(setupCtx context.Context) {
					if c, err := r.Classifier(setupCtx, goal); err == nil {
						class = c
					}
				})
				switch class {
				case ClassEdit, ClassCommand, ClassQuestion:
					task.Class = class
				}
			}
		})
	}
	phases.begin("route")
	turnProvider, turnModel, route := r.resolveRoute(ctx, task)
	phases.end()
	// A turn with no provider at all cannot make a single call: report it here,
	// explicitly, instead of dereferencing nil in the capability and name reads
	// below (which panicked out of the run loop rather than failing the turn).
	if turnProvider == nil {
		return nil, r.fail(task, errors.New("no model provider is configured for this turn: connect a provider or select a model, then retry"))
	}
	// Images are refused here, where the route is known, not in the client:
	// the client has no router, and the refusal must name the model.
	if len(images) > 0 {
		if refusal := r.visionRefusal(route); refusal != nil {
			return nil, refusal
		}
	}

	// Publish the prompt before any model-backed startup work so the TUI
	// can show it while title generation is still running. Keep the history
	// snapshot above this insertion to avoid replaying the goal twice.
	r.State.AddMessageWithImages(session.RoleUser, goal, session.ContentTypePlain, images)
	// Register this turn's stop group before ANY work that can block. Title
	// generation, provider resolution and the classify call can each sit for a
	// long time, and a user who stops the turn during any of them must have a
	// target. The actor is stamped here — the runner knows its role, the
	// session knows the conversation, and both ride the origin of every command
	// the turn launches. A parent entry point (TUI turn, review, SDD, pipeline)
	// registers first, and this call reuses that registration rather than
	// replacing it, so the stop the user's keystroke names stays the one the
	// running turn actually owns.
	stopGroup, stopPendingCause := r.beginTurnStop()
	if stopGroup != nil {
		defer r.finishTurnStop(stopGroup)
	}
	phases.end()
	// A stop accepted before this registration is adopted now: the turn was
	// stopped while it was still starting, so it does no work at all.
	if stopPendingCause != "" {
		return task, r.failTurn(task, context.Canceled)
	}
	// One group owns this turn's off-path title work. The deferred join is what
	// guarantees a title cannot outlive the turn, and the cleared latch keeps a
	// later call from firing a stale goal.
	offPath := newOffPathGroup(r.titleGrace())
	r.offPath = offPath
	defer func() {
		r.offPath = nil
		r.titleArm.Store(nil)
		offPath.closeAndWait()
	}()
	// Turn-start titling is armed, not run: the call is issued once the main
	// request is in flight (dispatchOffPathTitle, from the first provider
	// stream event) and joined before this turn returns. Arming costs no I/O;
	// the span stays so the preflight log keeps its shape.
	if r.TitleManager != nil && r.State.SubagentDepth() == 0 {
		phases.span("title", func() {
			r.armOffPathTitle(ctx, goal)
		})
	}
	// If the previous turn was interrupted (Esc), surface a one-line note in
	// the user's transcript so they know where things stopped. The model
	// gets its full orientation from the persisted RoleUser interrupt marker
	// (replayed by buildHistoryMessages), not from this system note.
	if note := r.State.TakeInterruptedTurnNote(); note != "" {
		r.State.AddMessage(session.RoleSystem, note, session.ContentTypePlain)
	}
	r.State.IncrementTurnIndex()
	// Turn-start capture. It records no session DB row (the pre-write hook is
	// where rows have always been written, and it carries the changed files);
	// what it guarantees is that a skipped or failed capture at the top of the
	// turn is VISIBLE rather than only logged. Continuation is unchanged.
	r.withSetupOperation(ctx, func(setupCtx context.Context) {
		phases.span("snapshot", func() {
			r.snapshotCapture(setupCtx, SnapshotPhaseTurnStart, nil)
		})
	})

	r.trackerMu.Lock()
	r.tracker = newProgressTracker()
	r.trackerMu.Unlock()

	// The evidence ledger is per user turn: a fresh goal starts a fresh
	// ordered record. Compaction and retry loops never reach this line.
	r.resetTurnEvidence()
	r.resetHookTurn()
	// The hook turn anchor is the user prompt just published above; resetHookTurn
	// cleared any previous turn's identity, so capture the new one now.
	r.setHookTurnAnchor()

	// The stale-todo clock starts with the turn, so a list carried in from an
	// earlier session is judged from now rather than from when it was written.
	r.startTodoClock()

	// Per-turn reset: there is no tracked context-pack message yet, no pack
	// message has been sent (so nothing is frozen), and no skill body has been
	// written to this turn's wire.
	r.contextPackMsgIndex = -1
	r.packFrozenForTurn = false
	r.packFrozenAbsent = false
	r.emittedSkills = nil
	// Tick ages at turn start, before the first prompt build. A skill loaded
	// mid-turn via skill.load is activated after the tick, so it emits at
	// age 0 on this turn and gets BodyFullTurns full turns. An autoloaded
	// skill is already active before the tick, so it ticks to age 1 before
	// its first emit — effectively getting BodyFullTurns−1 full turns. This
	// off-by-one is intentional: the tick models "one turn has elapsed since
	// the body was last sent," and autoloaded skills were sent in a prior
	// turn's wire.
	r.State.TickSkillBodyAges()
	r.turnToolResultChars = 0

	if route.MaxOutput > 0 {
		r.turnRequestOptions.maxTokens = intPtr(route.MaxOutput)
	} else {
		r.turnRequestOptions.maxTokens = nil
	}
	if route.Window > 0 {
		r.turnRequestOptions.contextWindow = intPtr(route.Window)
	} else {
		r.turnRequestOptions.contextWindow = nil
	}
	r.turnRequestOptions.thinking = route.Preset.Thinking
	r.turnRequestOptions.thinkingOptions = route.Preset.ThinkingOptions
	if target, ok := r.sessionEffortTarget(route.Preset.Thinking, route.Preset.Provider, route.Preset.Model); ok {
		r.turnRequestOptions.thinking = target
	} else if o := r.State.EffortOverride(); o.Level != "" && r.ThinkingOverride == "" {
		r.State.SetEffortOverride(session.EffortOverride{})
		r.State.AddMessage(session.RoleSystem, fmt.Sprintf("Effort override %q was for %s and no longer applies to %s.", o.Level, o.Model, route.Preset.Model), session.ContentTypePlain)
	}
	if r.ThinkingOverride != "" {
		r.turnRequestOptions.thinking = r.ThinkingOverride
	}
	r.State.SetTurnRoute(session.RouteInfo{
		Role: route.Role, Preset: route.Preset.Ref(),
		Provider: route.Preset.Provider, Model: route.Preset.Model, LocalOnly: route.Preset.LocalOnly,
		Thinking: r.turnRequestOptions.thinking, ReasoningCapable: turnProvider.Capabilities(ctx).Reasoning, Active: true,
	})
	r.turnRequestOptions.temperature = route.Preset.Temperature
	if r.TemperatureOverride != nil {
		r.turnRequestOptions.temperature = r.TemperatureOverride
	}
	// An explicit vision = "on" (or this session's send-anyway answer for the
	// same model) makes the provider's own refusal the answer: the
	// retry-without-images path is what would hide the override. The pre-turn
	// refusal above honours both, so the retry must too.
	r.beginTurnVision(route)
	defer func() {
		r.turnRequestOptions = turnRequestOptions{}
		r.semTracker = nil
		r.State.ClearTurnRoute()
	}()
	r.withStats(func(s *turnStats) {
		s.m.Provider = turnProvider.Name()
		s.m.Model = turnModel
	})
	// D1: derive a per-turn compaction threshold from the resolved route's
	// window. Carried as a local so the threshold tracks the model actually
	// in use, never poisoned across turns by a smaller model's window.
	turnThreshold, _, turnThresholdCollapsed := r.effectiveTurnThreshold(route.Window, route.MaxOutput, r.MaxTurnContextTokens)
	budgetSource := thresholdSource(route.Window, r.MaxTurnContextTokens, turnThresholdCollapsed)
	r.State.SetTurnBudget(route.Window, turnThreshold, budgetSource)
	r.State.Logger().Info("turn context budget",
		"window", route.Window,
		"threshold", turnThreshold,
		"source", budgetSource)
	r.turnToolResultChars = deriveToolResultChars(turnThreshold)
	r.semTracker = newSemanticRequeryTracker()
	phases.begin("memories")
	r.mergeMemories(route.ContextBudget.MaxRepoContextTokens)
	phases.end()
	phases.begin("preferences")
	r.State.SetPreferenceSnapshotError(r.mergePreferences(route.ContextBudget.MaxRepoContextTokens))
	phases.end()
	phases.begin("semantic")
	r.mergeSemantic(ctx, goal, r.ProjectID, route.ContextBudget.MaxRepoContextTokens)
	phases.end()
	phases.begin("todos")
	r.mergeTodos(route.ContextBudget.MaxRepoContextTokens)
	phases.end()

	effectiveRF := r.ResponseFormat

	// F18: extract @file references from the goal and pin them into the
	// context pack before it is appended to the model messages. Unknown
	// paths and unreadable files are silently skipped (see
	// extractPinnedFiles); the TUI only inserts the literal "@path" text.
	phases.begin("pins")
	if pinned := extractPinnedFiles(goal, r, r.ProjectID); len(pinned) > 0 {
		r.State.UpdateContextPack(func(pack contextpack.Pack) contextpack.Pack {
			return contextpack.PinFiles(pack, pinned)
		})
	}
	phases.end()

	r.pinPromptAccess()
	messages := []schema.ChatMessage{r.systemPromptMessage()}
	messages = r.setContextPackMessage(messages, r.State.ContextPack())
	// From here the pack message is part of the turn's stable prefix: it is
	// sent with the first request and must stay byte-identical for the rest of
	// the turn. Pins a steering message adds apply to the next turn's prefix.
	// A pack that rendered no message at all (empty pack) freezes its ABSENCE
	// instead: inserting one later would shift the same bytes.
	r.packFrozenForTurn = true
	r.packFrozenAbsent = r.contextPackMsgIndex < 0
	messages = r.appendSkillBodies(messages)
	phases.begin("history")
	if r.conversational() {
		// Task 4/A2: load the cross-turn ledger. Best-effort — a DB
		// error here falls back to the legacy placeholder rather than
		// failing the turn.
		var ledger map[int64][]db.ToolAuditEntry
		if r.State != nil && r.State.DB() != nil && r.State.SessionID() != "" {
			if got, err := r.State.DB().LoadAllTurnToolAudit(r.State.SessionID()); err == nil {
				ledger = got
			} else {
				r.State.Logger().Warn("load turn tool audit for history failed", "error", err)
			}
		}
		// Task 5/B: adaptive history budget. r.HistoryBudgetTokens is
		// the user's explicit override (or 0); the rest is derived
		// from the resolved model window via historyBudget.
		budget := historyBudget(route.Window, r.HistoryBudgetTokens)
		messages = append(messages, buildHistoryMessages(priorTranscript, budget, r.State.Generation(), ledger, route.Preset.ReasoningHistory)...)
	}
	phases.end()
	markCacheAnchor(messages)
	// Each turn rebuilds the wire from scratch (system prompt, context pack,
	// skills, replayed history, goal), so a cursor carried over from the
	// previous turn points into the middle of THIS turn's wire — or past its
	// end, where flushArchive silently archives nothing and every message the
	// turn produces is lost to the transcript. Restart it at the first message
	// this turn actually adds: everything up to here was already archived by
	// the turn that produced it, so resuming at that index archives exactly
	// this turn's output and never a duplicate of replayed history.
	if r.Rollover != nil {
		r.Rollover.Cursor = len(messages)
	}
	messages = append(messages, schema.ChatMessage{Role: schema.RoleUser, Content: goal})

	// The prompt is complete: freeze the preflight breakdown here, the last
	// point where the turn's elapsed time is all preparation rather than the
	// model. A gap between the sum of the phases and prompt_ready_ms is time
	// no span covered, so an unattributed pause stays visible instead of
	// being folded into whichever phase happened to run next.
	readyMs := phases.promptReadyMs()
	breakdown := phases.String()
	r.withStats(func(s *turnStats) {
		s.m.PromptReadyMs = readyMs
		s.m.Phases = phases.phases()
	})
	// Hand the measurement to the session's bounded collector. The postmortem
	// reads it back at session end, so the breakdown survives without a
	// per-phase database row per turn.
	if r.State != nil {
		r.State.RecordPreflightTiming(readyMs, phases.sessionTimings())
	}
	if readyMs >= preflightWarnThreshold.Milliseconds() {
		r.State.Logger().Info("turn preflight", "prompt_ready_ms", readyMs, "phases", breakdown)
	} else {
		r.State.Logger().Debug("turn preflight", "prompt_ready_ms", readyMs, "phases", breakdown)
	}

	// T12: end-of-turn flushArchive and maybeRollover so cross-turn rollover
	// actually fires. The defer captures the final value of messages at return
	// time. Both methods are no-ops when Rollover is nil. Errors are logged
	// (not silently discarded) since defers cannot return values.
	defer func() {
		if r.Rollover != nil {
			if _, err := r.Rollover.flushArchive(ctx, messages); err != nil {
				r.State.Logger().Warn("end-of-turn flush archive failed", "error", err)
			}
			// One completed user turn, however many wire messages it produced.
			// The turn-count policy reads this counter, so charging it per
			// archived message made a single tool-heavy turn look like dozens.
			if r.Rollover.Controller != nil {
				r.Rollover.Controller.EndTurn()
			}
			if _, err := r.Rollover.maybeRollover(ctx, messages, turnThreshold); err != nil {
				r.State.Logger().Warn("end-of-turn maybe rollover failed", "error", err)
			}
			if r.CloseRolloverOnDone && r.Rollover.Controller != nil {
				if err := r.Rollover.Controller.Close(ctx); err != nil {
					r.State.Logger().Warn("rollover controller close failed", "error", err)
				}
			}
		}
	}()

	if r.PlanFirst && task.Class != ClassQuestion {
		task.Status = TaskStatusPlanning
		planMessages := append(append([]schema.ChatMessage{}, messages...), BuildPlanningPrompt(goal))
		// The planning slice is append-only, so steering that lands while the
		// plan is being written extends it IN PLACE and planning is retried with
		// those messages — no second goal, no republished prompt. The appended
		// tail is carried into the main wire once, below, so the model holds one
		// copy of the user's text rather than the plan and the request each
		// keeping their own.
		var planRes chatResult
		var steeringTail []schema.ChatMessage
		for {
			var perr error
			planRes, perr = r.chatWithRetryNoNativeTools(ctx, turnProvider, turnModel, planMessages, effectiveRF)
			if perr == nil {
				break
			}
			if !errors.Is(perr, session.ErrSendNow) {
				return task, r.failTurn(task, perr)
			}
			before := len(planMessages)
			staged, _, cerr := r.steeringCheckpoint(ctx, planMessages)
			if cerr != nil {
				return task, r.failTurn(task, cerr)
			}
			planMessages = staged
			steeringTail = append(steeringTail, planMessages[before:]...)
		}
		planText := planRes.Text
		task.Plan = splitPlanLines(planText)
		r.State.SetPlan(task.Plan)
		if current := r.State.ContextPack(); !current.IsEmpty() {
			maxTokens := current.TokenUsage.MaxTokens
			if route.ContextBudget.MaxRepoContextTokens > 0 {
				maxTokens = route.ContextBudget.MaxRepoContextTokens
			}
			r.State.UpdateContextPack(func(pack contextpack.Pack) contextpack.Pack {
				return contextpack.RefreshPlanWithBudget(pack, task.Plan, maxTokens, r.Now)
			})
			updatedPack := r.State.ContextPack()
			// The planning refresh rebuilds the whole wire, so the pack message
			// is re-decided here; freeze it again once it is rendered. Without
			// the reset, a turn whose pack was empty at turn start would keep
			// its ABSENT freeze and drop the plan the rebuild just added.
			r.resetContextPackWire()
			r.emittedSkills = nil
			messages = []schema.ChatMessage{r.systemPromptMessage()}
			messages = r.setContextPackMessage(messages, updatedPack)
			r.freezeContextPackMessage()
			messages = r.appendSkillBodies(messages)
			if r.conversational() {
				var ledger map[int64][]db.ToolAuditEntry
				if r.State != nil && r.State.DB() != nil && r.State.SessionID() != "" {
					if got, err := r.State.DB().LoadAllTurnToolAudit(r.State.SessionID()); err == nil {
						ledger = got
					} else {
						r.State.Logger().Warn("load turn tool audit for history failed", "error", err)
					}
				}
				budget := historyBudget(route.Window, r.HistoryBudgetTokens)
				messages = append(messages, buildHistoryMessages(priorTranscript, budget, r.State.Generation(), ledger, route.Preset.ReasoningHistory)...)
			}
			markCacheAnchor(messages)
			messages = append(messages, schema.ChatMessage{Role: schema.RoleUser, Content: goal})
		}
		// The steering the planning retry already carried is appended to the
		// main wire once here. It is NOT persisted again: the planning request
		// it rode on submitted it, so the transcript already holds exactly one
		// copy of the user's text.
		messages = append(messages, steeringTail...)
		r.State.AddMessage(session.RoleAssistant, planText, session.ContentTypePlan)
		messages = append(messages, schema.ChatMessage{Role: schema.RoleAssistant, Content: "Plan:\n" + planText})
	}

	task.Status = TaskStatusExecuting
	lastRenderedSkills := r.State.ActiveSkills()
	lastRenderedLoadedTools := r.State.LoadedToolNames()
	pressureMessageSent := false
	// overflowRetried bounds context-overflow recovery to one compaction and
	// one retry per turn, so a provider that rejects even a compacted prompt
	// cannot loop.
	overflowRetried := false
	producedValidAction := false
	consecutiveParseFailures := 0
	// pendingRepairNote carries a "your envelope was malformed but I fixed
	// it" message, appended after the assistant turn so the model reads it
	// before its next response. Zero value means nothing to report.
	var pendingRepairNote *schema.ChatMessage
	consecutiveEmpty := 0
	r.setTurnFinishReason("")

	toolCallCountThisTurn := 0
	groundingNudgeSent := false
	intentNudgeSent := false
	brokenMarkupNudges := 0
	verificationNudgeSent := false
	gateOn := r.verificationGateOn(route)
	progress := r.startProgressNudge()
	budget := newTurnBudget(r.effectiveMaxToolIterations(route), task.Class, len(task.Plan))
	r.turnBudget = budget
	defer func() { r.turnBudget = nil }()
	countIterations := func() { r.withStats(func(s *turnStats) { s.m.Iterations = budget.total() }) }
	// chargeRejectedAction accounts one model turn whose parsed action was
	// refused before anything ran — an unsupported action type, an ask the
	// runner may not use, an actions[] batch that failed validation. Nothing
	// executed, so the turn is charged to overhead in addition to the work
	// charge the loop made when the envelope parsed: the iteration count must
	// keep advancing (a violation that cost nothing is a violation the loop can
	// repeat forever) and the overhead cap is what ends the repetition.
	//
	// This is the envelope path's only bound on a remote route (maxTools == 0).
	// Charging nothing meant every refusal was free, and a model that kept
	// emitting the same refused action looped forever.
	chargeRejectedAction := func(reason string) {
		budget.overhead++
		consecutiveParseFailures++
		r.withStats(func(s *turnStats) { s.m.ParseFailures++ })
		countIterations()
		r.trackerMu.Lock()
		r.tracker.recordIdle(reason)
		r.trackerMu.Unlock()
	}
	effortDeferredNotice := ""
	turnEndContinued := false
	// runTurnEnd runs the turn-end hook once. assistantText is the model's own
	// last message when it is NOT already on the wire (native mode appends it
	// only now); the continuation must follow it, or the model reads a user
	// message answering something it never said. Envelope mode passes "" because
	// its raw assistant turn is already on the wire.
	runTurnEnd := func(messages []schema.ChatMessage, task *Task, assistantText string, reasoning *schema.Reasoning) ([]schema.ChatMessage, bool, error) {
		if r.HookRunner == nil || turnEndContinued {
			return messages, false, nil
		}
		out, err := r.HookRunner.RunTurnEnd(ctx, hooks.TurnEndInput{
			Event:     hooks.EventTurnEnd,
			SessionID: r.State.SessionID(),
			TurnIndex: r.State.TurnIndex(),
			WorkDir:   r.State.WorkingDir,
		})
		if err != nil {
			return messages, false, err
		}
		if out.Continue && strings.TrimSpace(out.Message) != "" {
			turnEndContinued = true
			msg := strings.TrimSpace(out.Message)
			if strings.TrimSpace(assistantText) != "" {
				messages = append(messages, schema.ChatMessage{
					Role:      schema.RoleAssistant,
					Content:   finalizeAssistantContent(assistantText),
					Reasoning: reasoning,
				})
			}
			r.State.AddMessage(session.RoleUser, msg, session.ContentTypePlain)
			messages = append(messages, schema.ChatMessage{Role: schema.RoleUser, Content: msg})
			task.Status = TaskStatusExecuting
			// The completion was withdrawn: a summary left on the task would
			// describe an answer this turn no longer ends with.
			task.Summary = ""
			return messages, true, nil
		}
		return messages, false, nil
	}
	var exhaustionReason finalizeReason
	for {
		// The task's real size is usually only known once the model has
		// written a todo list, which happens a few iterations in — plan_first
		// is off by default, so len(task.Plan) is normally 0 at loop entry.
		budget.grantSteps(len(r.State.Todos()))
		if reason := budget.exhaustionReason(); reason != "" {
			exhaustionReason = reason
			r.State.Logger().Debug("turn budget exhausted",
				"reason", reason,
				"tools", budget.tools,
				"max_tools", budget.maxTools,
				"overhead", budget.overhead)
			break
		}
		r.State.SetToolBudget(session.ToolBudget{Used: budget.tools, Max: budget.maxTools})

		// F16 → Send now: admit user steering at the one checkpoint inside the
		// turn. It waits out an explicit hold, stages everything the user has
		// queued plus the notes the settled operations produced, and appends
		// them after the existing tool results. It runs before the
		// context-pressure/summarize check so steering is part of the live
		// context rather than getting compacted away. steeringArrived also
		// guards the doom-loop stall finalize below — if the user just
		// intervened, the loop is no longer auto-iterating.
		steeringArrived := false
		// The mid-turn effort override for this route lands at the loop top,
		// ahead of the provider call this step is about to make; the steering
		// checkpoint below then stages anything the user queued, in the same
		// turn, after the tool results already on the wire.
		r.applySessionEffortAtStep(route.Preset.Thinking, route.Preset.Provider, route.Preset.Model, budget.total()+1, &effortDeferredNotice)
		var checkpointErr error
		messages, steeringArrived, checkpointErr = r.steeringCheckpoint(ctx, messages)
		if checkpointErr != nil {
			return task, r.failTurn(task, checkpointErr)
		}
		// Drain background subagent completion reports alongside steering.
		// These are machine-generated (never user-typed), so they do not
		// count as a user intervention for the doom-loop guard, but they
		// must reach the model wire the same way: injected as user messages
		// at the next loop-top. They live in a separate queue so a
		// turn-cancel (ClearSteering) cannot drop them.
		for _, msg := range r.State.DrainSubagentReports() {
			messages = append(messages, schema.ChatMessage{Role: schema.RoleUser, Content: msg})
		}
		// Drain background watch completion reports alongside subagent
		// reports. These are machine-generated (never user-typed), so they
		// do not count as a user intervention for the doom-loop guard, but
		// they must reach the model wire the same way: injected as user
		// messages at the next loop-top. They live in a separate queue so a
		// turn-cancel (ClearSteering) cannot drop them. The strings are
		// already fully formatted by the push site (watch.Format). Each
		// drained report is also persisted as a RoleUser message here — the
		// durable copy that buildHistoryMessages replays across restart.
		// Persisting at drain time (not at push) is what bounds the
		// persisted transcript: a watch that fires repeatedly while idle
		// coalesces into one pending entry, so one drain persists one
		// message per watch.
		for _, rep := range r.State.DrainWatchReports() {
			r.State.AddMessage(session.RoleUser, rep.Text, session.ContentTypeWatchReport)
			messages = append(messages, schema.ChatMessage{Role: schema.RoleUser, Content: rep.Text})
		}

		if !pressureMessageSent && budget.remainingTools() <= finalizePressureThreshold {
			messages = append(messages, schema.ChatMessage{Role: schema.RoleSystem, Content: finalizePressureMessage})
			r.State.AddMessage(session.RoleSystem, finalizePressureMessage, session.ContentTypePlain)
			pressureMessageSent = true
		}

		currentSkills := r.State.ActiveSkills()
		currentLoadedTools := r.State.LoadedToolNames()
		if skillsChanged(lastRenderedSkills, currentSkills) || loadedToolsChanged(lastRenderedLoadedTools, currentLoadedTools) {
			messages[0] = r.systemPromptMessage()
			lastRenderedSkills = currentSkills
			lastRenderedLoadedTools = currentLoadedTools
		}

		r.mergeTodos(route.ContextBudget.MaxRepoContextTokens)
		r.maybeRequerySemantic(ctx, goal, r.semanticSource(r.ProjectID), route.ContextBudget.MaxRepoContextTokens)
		messages = r.setContextPackMessage(messages, r.State.ContextPack())
		// Deliver the body of any skill loaded since the last iteration.
		messages = r.appendSkillBodies(messages)

		if turnThreshold > 0 && r.calibratedEstimate(r.withWorkingState(messages)) > turnThreshold {
			over := func(m []schema.ChatMessage) bool {
				return r.calibratedEstimate(r.withWorkingState(m)) > turnThreshold
			}
			if trimmedMsgs, n := trimReplayedReasoning(messages, over); n > 0 {
				messages = trimmedMsgs
				r.withStats(func(s *turnStats) { s.m.ReasoningTrimmed += n })
			}
			if over(messages) {
				// D2: prune superseded tool outputs first. Most overflows are
				// 2-3 huge tool results, especially re-reads of the same
				// file. Pruning before summarizing is cheaper, preserves the
				// most recent copy, and often drops us back below the
				// threshold without needing the LLM at all.
				//
				// Images are shed in the same step and on the same terms.
				// shedImages is a no-op under budget, so gating the pair on
				// the prune count would skip the one overflow it is the only
				// remedy for: an images-only wire has no stale output to
				// prune.
				shrunkMsgs, pruned, shed := shrinkOverflowWire(messages, turnThreshold)
				if pruned > 0 || shed > 0 {
					messages = shrunkMsgs
				}
				if r.calibratedEstimate(r.withWorkingState(messages)) <= turnThreshold {
					r.State.Logger().Info("context pruning recovered window", "pruned_outputs", pruned, "shed_images", shed)
					// Pruning drops context to stay under the budget. Say so:
					// dropped context that leaves no trace reads to the user
					// as the model losing track.
					if notice := overflowDropNotice(pruned, shed, "to stay within the context budget"); notice != "" {
						r.State.AddMessage(session.RoleSystem, notice, session.ContentTypeCompaction)
					}
					continue
				}

				// T13: unified intra-turn compaction — rollover when enabled,
				// fall back to summarizeAndContinue when disabled.
				beforeMsgs, beforeTokens := len(messages), r.calibratedEstimate(messages)
				if fresh, cerr := rolloverAndContinue(ctx, r, turnProvider, turnModel, messages, goal, turnThreshold, effectiveRF); cerr == nil {
					// Recorded after the call: rolloverAndContinue is what
					// advances the generation, so Generation().Seq is only
					// correct once it has returned.
					r.State.RecordCompaction(session.CompactionInfo{
						MessagesBefore: beforeMsgs,
						MessagesAfter:  len(fresh),
						TokensBefore:   beforeTokens,
						TokensAfter:    r.calibratedEstimate(fresh),
						Generation:     r.State.Generation().Seq,
					})
					messages = fresh
					r.resetTokenRatio()
					if r.CompactionObserver != nil {
						r.CompactionObserver()
					}
					pressureMessageSent = false // the fresh transcript may legitimately approach the budget again
				} else {
					r.State.AddMessage(session.RoleSystem, fmt.Sprintf("Context window exceeded and compaction failed: %s. The turn is being terminated to prevent transcript corruption.", cerr), session.ContentTypePlain)
					return task, r.failTurn(task, fmt.Errorf("context overflow and compaction failed: %w", cerr))
				}
			}
		}

		// One model response is one step. The plan_first planning call and
		// the finalize/stall calls are not steps.
		r.beginStep(turnModel, turnProvider.Name())
		res, err := r.chatWithRetry(ctx, turnProvider, turnModel, messages, effectiveRF)
		r.setTurnFinishReason(res.FinishReason)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return task, r.failTurn(task, err)
			}
			err = classifyContextOverflow(err)
			if errors.Is(err, errContextOverflow) && strings.TrimSpace(res.Text) == "" {
				var compactErr error
				// Prune first: compaction resends the transcript, so an
				// oversize wire must shrink before summarisation can succeed.
				shrunkMsgs, pruned, shed := shrinkOverflowWire(messages, turnThreshold)
				if pruned > 0 || shed > 0 {
					messages = shrunkMsgs
				}
				if r.calibratedEstimate(r.withWorkingState(messages)) <= turnThreshold {
					// The hard prune is already past the overflow gate, so
					// shedding applies whether or not anything was pruned: an
					// images-only overflow has no stale output to drop.
					if notice := overflowDropNotice(pruned, shed, "after the provider rejected the prompt as too long"); notice != "" {
						r.State.AddMessage(session.RoleSystem, notice, session.ContentTypeCompaction)
						continue
					}
				}
				if !overflowRetried {
					overflowRetried = true
					beforeMsgs, beforeTokens := len(messages), r.calibratedEstimate(messages)
					fresh, cerr := rolloverAndContinue(ctx, r, turnProvider, turnModel, messages, goal, turnThreshold, effectiveRF)
					if cerr == nil {
						r.State.RecordCompaction(session.CompactionInfo{
							MessagesBefore: beforeMsgs,
							MessagesAfter:  len(fresh),
							TokensBefore:   beforeTokens,
							TokensAfter:    r.calibratedEstimate(fresh),
							Generation:     r.State.Generation().Seq,
						})
						messages = fresh
						r.resetTokenRatio()
						if r.CompactionObserver != nil {
							r.CompactionObserver()
						}
						pressureMessageSent = false
						continue
					}
					// The user's stop outranks the overflow: it explains why
					// the turn ended, and retrying a cancelled recovery would
					// ignore their keystroke.
					if errors.Is(cerr, context.Canceled) {
						return task, r.failTurn(task, cerr)
					}
					// Keep the compaction failure so the final message says
					// why recovery could not run. The overflow remains the
					// wrapped error; the compaction reason is explanatory.
					compactErr = cerr
				}
				msg := fmt.Sprintf(
					"model %s rejected the prompt as too long (window in use: %d, compaction threshold: %d). Raise agent.max_turn_context_tokens or lower the preset's context_window",
					turnModel, route.Window, turnThreshold)
				if compactErr != nil {
					msg += fmt.Sprintf("; compaction also failed: %v", compactErr)
				}
				return task, r.failTurn(task, fmt.Errorf("%s: %w", msg, err))
			}
			if errors.Is(err, errStreamInterrupted) {
				// The provider never announced completion. The partial text is
				// real output the user paid for, so it is preserved — but it is
				// not an answer, and it must not continue the turn the way a
				// salvaged mid-stream error does. Returning here also keeps it
				// out of the parse repair and prose-tool-call salvagers below,
				// so a truncated tool call can never be executed.
				if strings.TrimSpace(res.Text) != "" {
					r.State.AddMessageSalvaged(session.RoleAssistant, res.Text,
						session.ContentTypeMarkdown, string(reasonInterrupted))
				}
				return task, r.failTurn(task, fmt.Errorf(
					"the provider's response was interrupted before it finished: %w", err))
			}
			// A stream that failed part-way may still have delivered a usable
			// response — a malformed SSE chunk aborts the stream without
			// invalidating the deltas already received. Salvage it and let the
			// normal path below judge it: if it parses, the turn continues; if
			// it does not, the parse-failure ladder handles it. Failing here
			// instead threw away work the model had already done.
			//
			// Cancellation is never salvaged (handled above). A
			// deadline-exhausted stream (sleep/wake, reconnect cap reached)
			// IS salvage-eligible: the partial text is real model output
			// the user paid for, so only user-initiated cancellation
			// discards it.
			if strings.TrimSpace(res.Text) == "" {
				return task, r.failTurn(task, err)
			}
			// A stream the provider cut off is salvage-eligible once per
			// turn, and only when the partial adds something: a second
			// salvage, or one with no tool call that repeats the last
			// assistant message already in the transcript, is not progress.
			// The dead stream is not continued on narration that adds
			// nothing: the turn fails with the transport error instead.
			salvaged := 0
			r.withStats(func(s *turnStats) { salvaged = s.m.StreamRecoveries })
			if salvaged > 0 || (len(res.ToolCalls) == 0 && strings.TrimSpace(res.Text) == lastWireAssistantMessage(messages)) {
				// The partial text is real output the user paid for, so it is
				// preserved before the turn fails, exactly as the interrupted
				// branch above preserves it: with one salvage per turn, this
				// second stalled partial would otherwise vanish.
				if strings.TrimSpace(res.Text) != "" {
					r.State.AddMessageSalvaged(session.RoleAssistant, res.Text,
						session.ContentTypeMarkdown, string(reasonInterrupted))
				}
				return task, r.failTurn(task, err)
			}
			r.withStats(func(s *turnStats) { s.m.StreamRecoveries++ })
			r.State.Logger().Warn("recovered from a mid-turn provider error",
				"error", err, "salvaged_bytes", len(res.Text))
			message := fmt.Sprintf("Recovered from a provider stream error mid-turn (%v); continuing with the response received so far.", err)
			if errors.Is(err, errContextOverflow) {
				// The ladder keeps the largest partial from an earlier
				// attempt. A later attempt rejecting the prompt as too long
				// must not throw that work away.
				message = fmt.Sprintf("Recovered the partial response received before the provider rejected a later attempt as too long (%v); continuing with it.", err)
			}
			r.State.AddMessage(session.RoleSystem, message, session.ContentTypePlain)
		}
		raw := res.Text

		if r.NativeTools {
			// Weak local models sometimes emit their tool call as prose JSON
			// in the text channel instead of as a structured call. Salvage it
			// before the text is treated as a final answer — executing the
			// intended call is strictly better than showing the user raw JSON.
			// Skipped on a length-truncated response: its arguments may be
			// incomplete, and the truncation guard below already handles it.
			if len(res.ToolCalls) == 0 && !isLengthFinish(res.FinishReason) {
				if calls, ok := r.salvageTextToolCalls(res.Text); ok {
					names := make([]string, 0, len(calls))
					for _, c := range calls {
						names = append(names, c.Name)
					}
					r.State.Logger().Info("salvaged prose-emitted tool call(s)",
						"tools", names, "raw", truncateForLog(res.Text))
					r.withStats(func(s *turnStats) { s.m.ParseRepairs++ })
					res.ToolCalls = calls
				}
			}
			// Every native tool call needs a unique ID before it reaches the
			// wire. The results are keyed by it, and a provider that pairs
			// assistant tool_calls with tool messages rejects a request whose
			// IDs are missing or duplicated — some OpenAI-compatible backends
			// omit the field entirely.
			r.assignNativeCallIDs(res.ToolCalls)
			if len(res.ToolCalls) == 0 {
				if strings.TrimSpace(res.Text) == "" {
					// Empty response: the model went silent. Charge it to the
					// overhead budget so a silent model cannot loop forever,
					// but without spending a slot of the work budget on a turn
					// that did nothing. Record an idle entry so the stall
					// detector can see sustained silence, and short-circuit to
					// finalize after a couple of consecutive empties rather
					// than re-prompting indefinitely.
					budget.overhead++
					countIterations()
					consecutiveEmpty++
					r.trackerMu.Lock()
					r.tracker.recordIdle(res.FinishReason)
					r.trackerMu.Unlock()
					messages = append(messages, schema.ChatMessage{Role: schema.RoleSystem, Content: "Call a tool or give a final answer."})
					if consecutiveEmpty >= 2 {
						res, ferr := r.finalize(ctx, turnProvider, turnModel, messages, task, reasonEmpty, effectiveRF)
						if ferr == nil {
							return res, nil
						}
						if errors.Is(ferr, session.ErrSendNow) {
							// Accepted steering is owed a delivery; go back
							// through the checkpoint instead of ending the turn.
							continue
						}
						// finalize failed: that failure IS the turn's ending, so
						// it is reported through failTurn (status and notice)
						// rather than returned as a bare error.
						return res, r.failTurn(task, ferr)
					}
					var finalized *Task
					messages, finalized, err = r.checkStall(ctx, turnProvider, turnModel, messages, task, effectiveRF, steeringArrived)
					if finalized != nil {
						return finalized, err
					}
					continue
				}
				// A message that is nothing but damaged tool-call markup is
				// not an answer: the provider sent the call as text and it
				// was too broken to salvage. Ask for it again, bounded, and
				// never guess the call from the damage.
				if isBrokenToolMarkup(res.Text) && !isLengthFinish(res.FinishReason) && brokenMarkupNudges < maxBrokenToolMarkupNudges {
					brokenMarkupNudges++
					budget.overhead++
					countIterations()
					r.State.Logger().Warn("model sent damaged tool-call markup as text; asking for the call again",
						"raw", truncateForLog(res.Text))
					r.State.AddMessage(session.RoleSystem, brokenToolMarkupMessage, session.ContentTypePlain)
					r.noteReplayedReasoning(res.Reasoning)
					messages = append(messages, schema.ChatMessage{Role: schema.RoleAssistant, Content: res.Text, Reasoning: res.Reasoning})
					messages = append(messages, schema.ChatMessage{Role: schema.RoleSystem, Content: brokenToolMarkupMessage})
					continue
				}
				if toolCallCountThisTurn == 0 && task.Class != ClassQuestion && !groundingNudgeSent {
					groundingNudgeSent = true
					budget.overhead++
					countIterations()
					r.State.AddMessage(session.RoleSystem, groundingNudgeMessage, session.ContentTypePlain)
					messages = append(messages, schema.ChatMessage{Role: schema.RoleSystem, Content: groundingNudgeMessage})
					continue
				}
				// Intent-only final: with the narration prompt on, some models
				// obey "say what you are about to do" and then stop, emitting
				// only that sentence and no tool call. A short forward-intent
				// reply after tool work is far likelier to be that than a real
				// answer, so ask once. A model that really was finished just
				// repeats its answer, which is accepted below.
				if r.IntentNudge && !intentNudgeSent && toolCallCountThisTurn > 0 && looksLikeIntentOnly(res.Text) {
					intentNudgeSent = true
					budget.overhead++
					countIterations()
					r.withStats(func(s *turnStats) { s.m.IntentNudges++ })
					// Show what the model said: without it the nudge appears
					// in the transcript with nothing before it.
					r.State.AddNarration(r.curStep, strings.TrimSpace(res.Text))
					r.State.AddMessage(session.RoleSystem, intentNudgeMessage, session.ContentTypePlain)
					r.noteReplayedReasoning(res.Reasoning)
					messages = append(messages, schema.ChatMessage{Role: schema.RoleAssistant, Content: res.Text, Reasoning: res.Reasoning})
					messages = append(messages, schema.ChatMessage{Role: schema.RoleSystem, Content: intentNudgeMessage})
					continue
				}
				if r.HookEngine != nil {
					next, outcome, cerr := r.runCompletion(ctx, messages, task, res.Text, res.Text, res.Reasoning)
					if cerr != nil {
						if errors.Is(cerr, ErrCompletionBlocked) {
							return task, cerr
						}
						return task, r.failTurn(task, cerr)
					}
					if outcome == completionContinue {
						messages = next
						continue
					}
					task.Summary = res.Text
					task.Status = TaskStatusCompleted
				} else {
					// Verification gate: a turn that changed something should have
					// verified those changes before finishing. One nudge per turn;
					// a repeat final is accepted normally below. Opt-in: skipped
					// entirely unless enabled globally or for this preset.
					needsVerification := false
					var lastMutation callEntry
					if gateOn {
						lastMutation, needsVerification = r.unverifiedMutation()
					}
					if needsVerification && !verificationNudgeSent {
						verificationNudgeSent = true
						budget.overhead++
						countIterations()
						msg := fmt.Sprintf(verificationNudgeMessage, lastMutation.name, SummarizeToolArgs(lastMutation.name, json.RawMessage(lastMutation.args)))
						r.State.AddMessage(session.RoleSystem, msg, session.ContentTypePlain)
						messages = append(messages, schema.ChatMessage{Role: schema.RoleSystem, Content: msg})
						continue
					}
					task.Summary = res.Text
					task.Status = TaskStatusCompleted
					if next, continued, err := runTurnEnd(messages, task, res.Text, res.Reasoning); err != nil {
						return task, r.failTurn(task, err)
					} else if continued {
						messages = next
						continue
					}
				}
				if toolCallCountThisTurn == 0 && task.Class != ClassQuestion {
					// Zero-tool-call grounding: already nudged once and still
					// no tool call — accept the answer (retrying further only
					// produced a MORE confident, not a more honest, response
					// in testing) but flag it as unverified rather than a
					// trusted completion, and exclude it from future history
					// replay (see buildHistoryMessages).
					task.SalvagedReason = string(reasonUnverified)
					if !r.commitSteeringFinal(func() {
						r.State.AddMessageSalvaged(session.RoleAssistant, res.Text, session.ContentTypeMarkdown, string(reasonUnverified))
					}) {
						// Accepted steering outran this answer, so this is not
						// the turn's ending. Undo the provisional completion and
						// go back through the checkpoint to deliver the user's
						// text inside the same turn.
						resetForSteering(task)
						continue
					}
					return task, nil
				}
				// needsVerification may still be true here: the model was
				// nudged once and declined. Accept as a normal completion —
				// the nudge is the whole enforcement; salvaging the final
				// punished models that used the nudge's own escape hatch and
				// added transcript noise without changing behavior.
				if !r.commitSteeringFinal(func() {
					r.State.AddMessageFinalWithUsage(session.RoleAssistant, res.Text, session.ContentTypeMarkdown, toolCallCountThisTurn, r.turnUsageLine())
				}) {
					resetForSteering(task)
					continue
				}
				return task, nil
			}

			if isLengthFinish(res.FinishReason) {
				// The response was truncated before its tool calls were
				// usable, so nothing ran: overhead, not work.
				budget.overhead++
				countIterations()
				// Reasoning from a truncated step is not replayed.
				messages = append(messages, schema.ChatMessage{Role: schema.RoleAssistant, Content: res.Text, ToolCalls: res.ToolCalls})
				for _, call := range res.ToolCalls {
					messages = append(messages, schema.ChatMessage{
						Role:       schema.RoleTool,
						ToolCallID: call.ID,
						Content:    fmt.Sprintf("Tool call %s was not executed: the response hit the output token limit, so its arguments may be truncated. Re-issue the call with complete arguments.", call.Name),
					})
				}
				continue
			}

			budget.tools++
			consecutiveEmpty = 0
			countIterations()

			// Log thinking BEFORE AddMessage, which clears inProgress.
			if inProgress := r.State.InProgress(); !inProgress.StartedAt.IsZero() && inProgress.Reasoning != "" {
				r.State.LogThinking(session.ThinkingEntry{
					Text:      inProgress.Reasoning,
					Duration:  time.Since(inProgress.StartedAt),
					StartedAt: inProgress.StartedAt,
					StepID:    r.curStep,
				})
			}

			// The model's own narration of what it is about to do. It
			// already arrives here alongside the tool calls and, until now,
			// went only into the model's message history — so the user saw
			// the agent's final answer and never a word of what it did on
			// the way there.
			//
			// Stored NON-final deliberately: buildHistoryMessages replays
			// assistant messages only when Final && !Salvaged, so this
			// renders and persists without re-entering the model's context,
			// where the identical text is already present on the very next
			// line.
			if narration := strings.TrimSpace(res.Text); narration != "" {
				r.State.AddNarration(r.curStep, narration)
			}

			r.noteReplayedReasoning(res.Reasoning)
			messages = append(messages, schema.ChatMessage{Role: schema.RoleAssistant, Content: res.Text, ToolCalls: res.ToolCalls, Reasoning: res.Reasoning})
			producedValidAction = true
			toolCallCountThisTurn += len(res.ToolCalls)

			r.resetProgressChange()
			resultMsgs, execErr := r.withToolOperation(ctx, func(opCtx context.Context) ([]schema.ChatMessage, error) {
				return r.executeNativeToolCalls(opCtx, res.ToolCalls)
			})
			if execErr != nil {
				return task, r.failTurn(task, execErr)
			}
			// Every call this turn was rejected before running: nothing was
			// accomplished, so the turn is overhead, not work.
			if invalidArgs := r.invalidArgsCount(); invalidArgs > 0 && invalidArgs == len(res.ToolCalls) {
				budget.reclassifyAsOverhead()
				countIterations()
			}
			messages = append(messages, resultMsgs...)
			messages = r.appendProgressNudge(messages, progress)
			// The turn was stopped while the batch was running. The remaining
			// calls were settled without being launched, and nothing else this
			// turn produces has a reader: exit here with the stop cause rather
			// than starting a model request on a dead context (and rather than
			// letting a cancelled call be mistaken for a compaction trigger).
			if cerr := ctx.Err(); cerr != nil && !steeringStopped(ctx, cerr) {
				return task, r.failTurn(task, cerr)
			}
			var finalized *Task
			messages, finalized, err = r.checkStall(ctx, turnProvider, turnModel, messages, task, effectiveRF, steeringArrived)
			if finalized != nil {
				return finalized, err
			}
			continue
		}

		action, repairs, parseErr := ParseActionRepairing(raw, r.knownTool)
		if parseErr == nil && len(repairs) > 0 {
			r.withStats(func(s *turnStats) { s.m.ParseRepairs += len(repairs) })
			r.State.Logger().Info("repaired model action envelope",
				"repairs", repairs,
				"raw", truncateForLog(raw),
			)
			// Fed back by default so the model corrects itself next turn
			// rather than leaning on the repair forever. Users on a tight
			// token budget can silence it (agent.parse_repair_feedback).
			if !r.SuppressParseRepairFeedback {
				pendingRepairNote = BuildRepairNoticeMessage(repairs)
			}
		}
		if parseErr != nil {
			consecutiveParseFailures++
			// Logged, not just counted: a parse failure that escalates to a
			// failed turn is otherwise undiagnosable after the fact — the
			// malformed output is gone and only a ParseFailures tally remains.
			r.State.Logger().Warn("model output did not parse as an action",
				"error", parseErr,
				"consecutive", consecutiveParseFailures,
				"raw", truncateForLog(raw),
			)
			// Some providers (Kimi's kimi-for-coding, confirmed live) reject
			// the very next request with HTTP 400 "message ... with role
			// 'assistant' must not be empty" if any assistant message has
			// empty content. An extended-thinking model can return an empty
			// res.Text (all output goes to the reasoning channel), which
			// fails ParseAction — never append that empty string verbatim.
			assistantContent := raw
			if strings.TrimSpace(assistantContent) == "" {
				assistantContent = emptyModelResponsePlaceholder
			}
			r.noteReplayedReasoning(res.Reasoning)
			messages = append(messages, schema.ChatMessage{Role: schema.RoleAssistant, Content: assistantContent, Reasoning: res.Reasoning})
			messages = append(messages, BuildCorrectionMessage(parseErr))
			r.withStats(func(s *turnStats) { s.noteParseFailure("envelope", raw) })
			if consecutiveParseFailures == 2 {
				repairMsg := BuildRepairMessage()
				messages = append(messages, repairMsg)
				r.State.AddMessage(session.RoleSystem, repairMsg.Content, session.ContentTypePlain)
				if turnProvider.Capabilities(ctx).JSONMode && r.ResponseFormat == nil {
					effectiveRF = &schema.ResponseFormat{Type: "json_object"}
				}
			}
			if consecutiveParseFailures >= maxConsecutiveParseFailures {
				break
			}
			continue
		}
		if isLengthFinish(res.FinishReason) && actionCarriesToolWork(action) {
			// The response hit the output-token limit, so the action's
			// arguments may be silently truncated even though the envelope
			// still parsed — a payload can be cut exactly at a JSON
			// boundary. Refuse it, mirroring the native-path guard above.
			// Nothing ran, so this is overhead; it also counts as a parse
			// failure so a model stuck at the limit trips the ladder
			// instead of looping. Refuse before producedValidAction is set:
			// a turn that only produced truncated actions did no valid work.
			budget.overhead++
			countIterations()
			consecutiveParseFailures++
			r.withStats(func(s *turnStats) { s.noteParseFailure("truncated_args", raw) })
			assistantContent := raw
			if strings.TrimSpace(assistantContent) == "" {
				assistantContent = emptyModelResponsePlaceholder
			}
			// Reasoning from a truncated step is not replayed.
			messages = append(messages, schema.ChatMessage{Role: schema.RoleAssistant, Content: assistantContent})
			messages = append(messages, BuildTruncationMessage(actionToolNames(action)))
			// Same consecutive-parse-failure ladder as the parseErr branch above.
			if consecutiveParseFailures >= maxConsecutiveParseFailures {
				break
			}
			continue
		}
		consecutiveParseFailures = 0
		consecutiveEmpty = 0
		budget.tools++
		countIterations()
		r.noteReplayedReasoning(res.Reasoning)
		messages = append(messages, schema.ChatMessage{Role: schema.RoleAssistant, Content: raw, Reasoning: res.Reasoning})
		if pendingRepairNote != nil {
			messages = append(messages, *pendingRepairNote)
			pendingRepairNote = nil
		}
		producedValidAction = true

		if inProgress := r.State.InProgress(); !inProgress.StartedAt.IsZero() && inProgress.Reasoning != "" && action.Type != ActionAnswer && action.Type != ActionFinal {
			r.State.LogThinking(session.ThinkingEntry{
				Text:      inProgress.Reasoning,
				Duration:  time.Since(inProgress.StartedAt),
				StartedAt: inProgress.StartedAt,
				StepID:    r.curStep,
			})
		}

		// Envelope mode requires a rationale on every action, and until now
		// the runner discarded it. When the response carries tool work or
		// asks the user something, it is the step's narration. On final and
		// answer actions it is not shown: the content is the message.
		//
		// A batch is narrated only once it has passed validation: a rejected
		// batch executes nothing, and its rationale would leave a narrated
		// step that did nothing.
		narrate := func() {
			if rationale := strings.TrimSpace(action.Rationale); rationale != "" && actionNarrates(action) {
				r.State.AddNarration(r.curStep, rationale)
			}
		}

		if len(action.Actions) > 0 {
			if err := r.allReadOnly(action.Actions); err != nil {
				// F-SEC-11: the violation is a parse failure for budget
				// purposes. Without this, a model that keeps emitting
				// non-read-only actions loops forever. Nothing executed, so
				// it is charged to overhead rather than work.
				chargeRejectedAction("actions array rejected: not all read-only")
				messages = append(messages, BuildCorrectionMessage(err))
				if consecutiveParseFailures >= maxConsecutiveParseFailures {
					break
				}
				continue
			}
			narrate()
			r.assignEnvelopeCallIDs(action.Actions)
			r.resetProgressChange()
			resultMsgs, execErr := r.withToolOperation(ctx, func(opCtx context.Context) ([]schema.ChatMessage, error) {
				return r.executeActions(opCtx, action.Actions)
			})
			if execErr != nil {
				return task, r.failTurn(task, execErr)
			}
			toolCallCountThisTurn += len(action.Actions)
			messages = append(messages, resultMsgs...)
			messages = r.appendProgressNudge(messages, progress)
			// Same rule as the native batch above: a turn stopped during the
			// batch ends here instead of issuing another model request.
			if cerr := ctx.Err(); cerr != nil && !steeringStopped(ctx, cerr) {
				return task, r.failTurn(task, cerr)
			}
			var finalized *Task
			messages, finalized, err = r.checkStall(ctx, turnProvider, turnModel, messages, task, effectiveRF, steeringArrived)
			if finalized != nil {
				return finalized, err
			}
			continue
		}

		narrate()
		switch action.Type {
		case ActionAnswer, ActionFinal:
			// Grounding, same rule as the native path: a non-question task
			// that made no tool calls at all gets one nudge.
			if toolCallCountThisTurn == 0 && task.Class != ClassQuestion && !groundingNudgeSent {
				groundingNudgeSent = true
				budget.overhead++
				countIterations()
				r.State.AddMessage(session.RoleSystem, groundingNudgeMessage, session.ContentTypePlain)
				messages = append(messages, schema.ChatMessage{Role: schema.RoleSystem, Content: groundingNudgeMessage})
				continue
			}
			if r.HookEngine != nil {
				// The raw envelope turn is already on the wire above; only the
				// proposal decision runs here.
				next, outcome, cerr := r.runCompletion(ctx, messages, task, action.Content, "", nil)
				if cerr != nil {
					if errors.Is(cerr, ErrCompletionBlocked) {
						return task, cerr
					}
					return task, r.failTurn(task, cerr)
				}
				if outcome == completionContinue {
					messages = next
					continue
				}
				task.Summary = action.Content
				task.Status = TaskStatusCompleted
			} else {
				// Verification gate, same rule as the native path. Opt-in: skipped
				// entirely unless enabled globally or for this preset.
				needsVerification := false
				var lastMutation callEntry
				if gateOn {
					lastMutation, needsVerification = r.unverifiedMutation()
				}
				if needsVerification && !verificationNudgeSent {
					verificationNudgeSent = true
					budget.overhead++
					countIterations()
					msg := fmt.Sprintf(verificationNudgeMessage, lastMutation.name, SummarizeToolArgs(lastMutation.name, json.RawMessage(lastMutation.args)))
					r.State.AddMessage(session.RoleSystem, msg, session.ContentTypePlain)
					messages = append(messages, schema.ChatMessage{Role: schema.RoleSystem, Content: msg})
					continue
				}
				task.Summary = action.Content
				task.Status = TaskStatusCompleted
				// The raw envelope turn is already on the wire above, so the
				// continuation needs no extra assistant message.
				if next, continued, err := runTurnEnd(messages, task, "", nil); err != nil {
					return task, r.failTurn(task, err)
				} else if continued {
					messages = next
					continue
				}
			}
			if toolCallCountThisTurn == 0 && task.Class != ClassQuestion {
				// Zero-tool-call grounding only; an unverified-after-nudge
				// final is accepted normally, same as the native path.
				task.SalvagedReason = string(reasonUnverified)
				if !r.commitSteeringFinal(func() {
					r.State.AddMessageSalvaged(session.RoleAssistant, action.Content, session.ContentTypeMarkdown, string(reasonUnverified))
				}) {
					resetForSteering(task)
					continue
				}
				return task, nil
			}
			if !r.commitSteeringFinal(func() {
				r.State.AddMessageFinalWithUsage(session.RoleAssistant, action.Content, session.ContentTypeMarkdown, toolCallCountThisTurn, r.turnUsageLine())
			}) {
				// Accepted steering outran this answer; deliver it in this same
				// turn rather than publishing an answer the user has already
				// moved past.
				resetForSteering(task)
				continue
			}
			return task, nil
		case ActionToolCall, ActionPatch:
			toolCallCountThisTurn++
			if action.ToolCallID == "" {
				action.ToolCallID = r.envelopeCallID(0)
			}
			r.resetProgressChange()
			resultMsgs, err := r.withToolOperation(ctx, func(opCtx context.Context) ([]schema.ChatMessage, error) {
				return r.executeToolCall(opCtx, action)
			})
			if err != nil {
				return task, r.failTurn(task, err)
			}
			messages = append(messages, resultMsgs...)
			messages = r.appendProgressNudge(messages, progress)
			var finalized *Task
			messages, finalized, err = r.checkStall(ctx, turnProvider, turnModel, messages, task, effectiveRF, steeringArrived)
			if finalized != nil {
				return finalized, err
			}
		case ActionAskUser:
			if !r.conversational() {
				chargeRejectedAction("ask_user rejected: role")
				messages = append(messages, BuildCorrectionMessage(fmt.Errorf("ask_user is not available for the %s role; proceed with your best judgment or report findings", r.role())))
				if consecutiveParseFailures >= maxConsecutiveParseFailures {
					break
				}
				continue
			}
			if r.State != nil && r.State.InteractionState().Auto {
				chargeRejectedAction("ask_user rejected: auto mode")
				messages = append(messages, BuildCorrectionMessage(fmt.Errorf("ask_user is not available in auto mode; proceed with your best judgment and state the assumption you made")))
				if consecutiveParseFailures >= maxConsecutiveParseFailures {
					break
				}
				continue
			}
			opCtx, finish := r.withToolOperationScope(ctx)
			answer, waitErr := r.requestAnswer(opCtx, action.Content)
			finish()
			if waitErr != nil {
				if errors.Is(waitErr, interaction.ErrQuestionsDisabled) {
					messages = append(messages, BuildCorrectionMessage(waitErr))
					continue
				}
				// A canceled question is settled here rather than failing the
				// turn: the steering signal must reach the checkpoint, which
				// delivers the user's text in this same turn.
				if steeringStopped(ctx, waitErr) {
					messages = append(messages, schema.ChatMessage{Role: schema.RoleUser, Content: "The question was canceled: user steering interrupted the operation before it was answered. No answer was given; do not assume one."})
					continue
				}
				return task, r.failTurn(task, waitErr)
			}
			// An ask_user round-trip consumes an overhead turn: a model that
			// re-asks the same (or a declined) question would otherwise loop
			// ask→decline→ask without any budget ever decreasing. It is
			// charged to overhead rather than work so a genuinely useful
			// clarification does not cost the task a slot of real work. A
			// declined answer is non-progress and is recorded as idle so the
			// stall detector sees a repeated ask as churn too.
			budget.overhead++
			countIterations()
			if strings.TrimSpace(answer) == "" {
				consecutiveEmpty++
				r.trackerMu.Lock()
				r.tracker.recordIdle("ask_user declined")
				r.trackerMu.Unlock()
				messages = append(messages, schema.ChatMessage{Role: schema.RoleUser, Content: "The user declined to answer. Proceed with your best judgment and state the assumption you made."})
				var finalized *Task
				messages, finalized, err = r.checkStall(ctx, turnProvider, turnModel, messages, task, effectiveRF, steeringArrived)
				if finalized != nil {
					return finalized, err
				}
			} else {
				consecutiveEmpty = 0
				messages = append(messages, schema.ChatMessage{Role: schema.RoleUser, Content: "User answered: " + answer})
			}
		case ActionQuestionAsk:
			if !r.conversational() {
				chargeRejectedAction("question.ask rejected: role")
				messages = append(messages, BuildCorrectionMessage(fmt.Errorf("question.ask is not available for the %s role; proceed with your best judgment or report findings", r.role())))
				if consecutiveParseFailures >= maxConsecutiveParseFailures {
					break
				}
				continue
			}
			if r.State != nil && r.State.InteractionState().Auto {
				chargeRejectedAction("question.ask rejected: auto mode")
				messages = append(messages, BuildCorrectionMessage(fmt.Errorf("question.ask is not available in auto mode; proceed with your best judgment and state the assumption you made")))
				if consecutiveParseFailures >= maxConsecutiveParseFailures {
					break
				}
				continue
			}
			if len(action.Questions) == 0 {
				chargeRejectedAction("question.ask rejected: empty questions")
				messages = append(messages, BuildCorrectionMessage(fmt.Errorf("question.ask requires a non-empty questions array")))
				if consecutiveParseFailures >= maxConsecutiveParseFailures {
					break
				}
				continue
			}
			opCtx, finish := r.withToolOperationScope(ctx)
			answers, waitErr := r.requestQuestions(opCtx, action.Questions)
			finish()
			if waitErr != nil {
				if errors.Is(waitErr, interaction.ErrQuestionsDisabled) {
					messages = append(messages, BuildCorrectionMessage(waitErr))
					continue
				}
				// Same rule as ask_user: a canceled question round-trip is
				// settled, not turned into a failed turn, so the checkpoint can
				// deliver the steering that canceled it.
				if steeringStopped(ctx, waitErr) {
					messages = append(messages, schema.ChatMessage{Role: schema.RoleUser, Content: "The questions were canceled: user steering interrupted the operation before they were answered. No answers were given; do not assume any."})
					continue
				}
				return task, r.failTurn(task, waitErr)
			}
			budget.overhead++
			countIterations()
			allUnanswered := true
			for _, a := range answers {
				if a.Answer != session.AnswerUnanswered {
					allUnanswered = false
					break
				}
			}
			if allUnanswered {
				consecutiveEmpty++
				r.trackerMu.Lock()
				r.tracker.recordIdle("question.ask declined")
				r.trackerMu.Unlock()
				messages = append(messages, schema.ChatMessage{Role: schema.RoleUser, Content: "The user declined to answer every question. Proceed with your best judgment and state the assumptions you made."})
				var finalized *Task
				messages, finalized, err = r.checkStall(ctx, turnProvider, turnModel, messages, task, effectiveRF, steeringArrived)
				if finalized != nil {
					return finalized, err
				}
			} else {
				consecutiveEmpty = 0
				parts := make([]string, 0, len(answers))
				for _, a := range answers {
					parts = append(parts, fmt.Sprintf("%q: %q", a.Question, a.Answer))
				}
				messages = append(messages, schema.ChatMessage{Role: schema.RoleUser, Content: "User answers: " + strings.Join(parts, ", ")})
			}
		default:
			chargeRejectedAction("unsupported action type " + string(action.Type))
			messages = append(messages, BuildCorrectionMessage(fmt.Errorf("unsupported action type %q", action.Type)))
			if consecutiveParseFailures >= maxConsecutiveParseFailures {
				break
			}
		}
	}

	if consecutiveParseFailures >= maxConsecutiveParseFailures {
		if producedValidAction {
			res, ferr := r.finalize(ctx, turnProvider, turnModel, messages, task, reasonMalformed, effectiveRF)
			if ferr == nil {
				return res, nil
			}
			if errors.Is(ferr, session.ErrSendNow) {
				// Accepted steering still owes the model a delivery this answer
				// never saw. The turn loop is already past its last checkpoint,
				// so surface the signal rather than publishing a stale answer:
				// the turn's steering is retained for the next one.
				return res, ferr
			}
			// A finalize that failed on its own account ends the turn through
			// failTurn, so the failure carries a status and a notice instead of
			// silently becoming ErrModelOutputMalformed.
			return res, r.failTurn(task, ferr)
		}
		task.Status = TaskStatusFailed
		r.State.AddMessage(session.RoleSystem, "Agent stopped: model output could not be parsed after consecutive attempts.", session.ContentTypePlain)
		return task, ErrModelOutputMalformed
	}

	if producedValidAction {
		if exhaustionReason == "" {
			exhaustionReason = reasonExhausted
		}
		res, ferr := r.finalize(ctx, turnProvider, turnModel, messages, task, exhaustionReason, effectiveRF)
		if ferr == nil {
			return res, nil
		}
		if errors.Is(ferr, session.ErrSendNow) {
			// Same as above: the hard limit ended the turn, so the request the
			// user steered cannot be afforded. The undelivered text is retained
			// by the turn's close, and the stale answer is not published.
			return res, ferr
		}
		// finalize's own failure is the turn's failure: report it through
		// failTurn so it is not swallowed by the exhaustion branch below.
		return res, r.failTurn(task, ferr)
	}
	task.Status = TaskStatusFailed
	if exhaustionReason == reasonOverhead {
		r.State.AddMessage(session.RoleSystem, fmt.Sprintf("Agent stopped: hit the overhead turn cap (%d turns with no tool progress).", maxOverheadTurns), session.ContentTypePlain)
	} else {
		r.State.AddMessage(session.RoleSystem, "Agent stopped: exceeded max tool iterations without a final answer.", session.ContentTypePlain)
	}
	return task, ErrMaxIterationsExceeded
}

// maybeFinalizeOnStall handles a hard stall. For the interactive general
// role it asks the user how to proceed (opencode's doom-loop permission
// pattern): a non-empty answer is returned as guidance for the caller to
// append as a user message, and repeat counts are reset so the loop gets a
// fresh start. An empty answer, or any non-general (swarm) role, falls back
// to finalize, which produces a flagged salvaged summary.
func (r *Runner) maybeFinalizeOnStall(ctx context.Context, p provider.Provider, model string, messages []schema.ChatMessage, task *Task, responseFormat *schema.ResponseFormat) (finalized bool, res *Task, err error, guidance string) {
	r.trackerMu.Lock()
	a := r.tracker.assess()
	name, args, _ := r.tracker.lastCall()
	repeatFailure := r.tracker.failedRepeatStallActive()
	r.trackerMu.Unlock()

	if a != assessHardStall {
		return false, task, nil, ""
	}
	r.withStats(func(s *turnStats) { s.m.HardStalls++ })

	if r.conversational() && !r.State.InteractionState().Auto {
		question := fmt.Sprintf(
			"I appear to be stuck: I have repeated %s with args %s without making progress. Reply with guidance on how to proceed, or send an empty reply to stop and get a summary of progress so far.",
			name, args,
		)
		// The stall question is a tool operation like any other: scoping it
		// means an interruption cancels the prompt rather than the whole turn,
		// and the evidence lands on the same operation a receipt reports.
		opCtx, finish := r.withToolOperationScope(ctx)
		answer, waitErr := r.requestAnswer(opCtx, question)
		finish()
		if waitErr != nil && !errors.Is(waitErr, interaction.ErrQuestionsDisabled) {
			if steeringStopped(ctx, waitErr) {
				// The user interrupted the stall prompt. That is not the turn's
				// ending and not a failure: it is the fresh start the prompt was
				// offering. Reset the repeat counts and return "not finalized" so
				// the caller goes back through its steering checkpoint and
				// delivers the user's own text instead.
				r.trackerMu.Lock()
				r.tracker.resetCounts()
				r.trackerMu.Unlock()
				return false, task, nil, ""
			}
			return true, task, r.failTurn(task, waitErr), ""
		}
		if strings.TrimSpace(answer) != "" {
			r.trackerMu.Lock()
			r.tracker.resetCounts()
			r.trackerMu.Unlock()
			r.State.AddMessage(session.RoleUser, answer, session.ContentTypePlain)
			return false, task, nil, "User guidance: " + answer
		}
	}

	// An identical call that kept FAILING is a distinct failure mode from a
	// repeated successful call: label the salvage so the two are
	// distinguishable in metrics and postmortems.
	reason := reasonStalled
	if repeatFailure {
		reason = reasonRepeatFailure
	}
	res, ferr := r.finalize(ctx, p, model, messages, task, reason, responseFormat)
	if ferr != nil && !errors.Is(ferr, session.ErrSendNow) {
		// A finalize that failed on its own account is the turn's failure, not
		// an ending: report it through failTurn so the task status and the
		// user-facing notice describe what actually happened.
		return true, res, r.failTurn(task, ferr), ""
	}
	return true, res, ferr, ""
}

// checkStall runs the hard-stall finalize/nudge check for one loop branch.
// When steeringArrived is true the check is skipped (the user just
// intervened, so the loop is no longer auto-iterating). A non-nil finalized
// result means the caller must return it with err.
func (r *Runner) checkStall(ctx context.Context, p provider.Provider, model string, messages []schema.ChatMessage, task *Task, rf *schema.ResponseFormat, steeringArrived bool) ([]schema.ChatMessage, *Task, error) {
	if steeringArrived {
		return messages, nil, nil
	}
	finalized, res, ferr, nudge := r.maybeFinalizeOnStall(ctx, p, model, messages, task, rf)
	if finalized {
		if errors.Is(ferr, session.ErrSendNow) {
			// The finalize refused to publish because accepted steering was
			// still owed to the model. That is not this turn's ending, so
			// report "not finalized": the caller's loop goes back through its
			// checkpoint, delivers the user's text, and keeps running the same
			// turn. Reporting the completion instead would end the turn on an
			// answer the user has already moved past.
			return messages, nil, nil
		}
		return messages, res, ferr
	}
	if nudge != "" {
		messages = append(messages, schema.ChatMessage{Role: schema.RoleUser, Content: nudge})
	}
	return messages, nil, nil
}

func skillsChanged(prev, curr []string) bool {
	return !stringSetsEqual(prev, curr)
}

// loadedToolsChanged reports whether the set of deferred tools opted into
// via tools.select differs between two snapshots. The system prompt renders
// loaded tools as available (and drops them from the "not loaded"
// announcement), so a change here requires rebuilding the prompt text to
// stay accurate — especially in JSON/envelope mode where that text is the
// agent's only view of its tool set.
func loadedToolsChanged(prev, curr []string) bool {
	return !stringSetsEqual(prev, curr)
}

func stringSetsEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	set := make(map[string]bool, len(a))
	for _, s := range a {
		set[s] = true
	}
	for _, s := range b {
		if !set[s] {
			return false
		}
	}
	return true
}

// Chat calls the runner's provider with the given messages and returns
// a single ChatMessage response. It satisfies the rollover.chatModel interface
// used by LLMSummaryProvider for digest generation.
//
// Chat bypasses chatOnceAttempt, so these side-call requests carry no
// working-state tail. That is acceptable: the digest only summarises the
// given messages, and the next loop request gets the tail as usual.
func (r *Runner) Chat(ctx context.Context, messages []schema.ChatMessage) (schema.ChatMessage, error) {
	model := r.Model
	if r.DigestModel != "" {
		model = r.DigestModel
	}
	events, err := r.Provider.Chat(ctx, schema.ChatRequest{
		Model:    model,
		Messages: messages,
		Stream:   false,
	})
	if err != nil {
		return schema.ChatMessage{}, err
	}
	var resp schema.ChatMessage
	for event := range events {
		switch event.Type {
		case schema.ChatEventDelta:
			resp.Content += event.Delta
		case schema.ChatEventError:
			return schema.ChatMessage{}, event.Err
		case schema.ChatEventInterrupted:
			// A truncated digest request must fail loudly rather than be
			// cached as a partial summary.
			if event.Err != nil {
				return schema.ChatMessage{}, event.Err
			}
			return schema.ChatMessage{}, errStreamInterrupted
		case schema.ChatEventDone:
			resp.Content += event.Delta
		}
	}
	return resp, nil
}

// ChatOnce makes one tool-free provider call: one schema.ChatRequest to the
// runner's provider with r.Model, Stream false, Tools nil and MaxTokens from
// req, returning the assembled assistant text. It adds no routing slot and no
// agent tool dispatch.
func (r *Runner) ChatOnce(ctx context.Context, req schema.ChatRequest) (schema.ChatMessage, error) {
	events, err := r.Provider.Chat(ctx, schema.ChatRequest{
		Model:          r.Model,
		Messages:       req.Messages,
		Stream:         false,
		MaxTokens:      req.MaxTokens,
		ResponseFormat: req.ResponseFormat,
		Tools:          nil,
	})
	if err != nil {
		return schema.ChatMessage{}, err
	}
	var resp schema.ChatMessage
	for event := range events {
		switch event.Type {
		case schema.ChatEventDelta:
			resp.Content += event.Delta
		case schema.ChatEventError:
			return schema.ChatMessage{}, event.Err
		case schema.ChatEventInterrupted:
			if event.Err != nil {
				return schema.ChatMessage{}, event.Err
			}
			return schema.ChatMessage{}, errStreamInterrupted
		case schema.ChatEventDone:
			resp.Content += event.Delta
			// Surface complete native tool calls so the caller can reject a
			// tool-call reply as a whole (Reflect does): dropping them
			// would make a tool call look like an empty answer.
			resp.ToolCalls = append(resp.ToolCalls, event.ToolCalls...)
		}
	}
	return resp, nil
}

func changedFilesForTool(toolName string, argsMap map[string]interface{}) []string {
	if toolName == "file.write" {
		if path, ok := argsMap["path"].(string); ok && path != "" {
			return []string{path}
		}
		return nil
	}
	patches, ok := patch.FromToolArgs(toolName, argsMap)
	if !ok {
		return nil
	}
	files := make([]string, 0, len(patches))
	for _, p := range patches {
		files = append(files, p.Path)
	}
	return files
}

// referencedPathsForTool returns the workspace paths a tool call reads or
// writes — the trigger signal for mid-turn semantic re-queries (AI-10).
// Reads add file.read; writes reuse changedFilesForTool.
func referencedPathsForTool(toolName string, argsMap map[string]interface{}) []string {
	switch toolName {
	case "file.read":
		if path, ok := argsMap["path"].(string); ok && path != "" {
			return []string{path}
		}
		return nil
	}
	return changedFilesForTool(toolName, argsMap)
}

// unverifiedMutation exposes the tracker's verification-gate scan under the
// runner's tracker mutex.
func (r *Runner) unverifiedMutation() (callEntry, bool) {
	r.trackerMu.Lock()
	defer r.trackerMu.Unlock()
	return r.tracker.unverifiedMutation()
}

// verificationGateOn resolves the per-turn gate toggle: an explicit
// per-preset verification_gate wins; otherwise the global
// agent.verification_gate fallback applies. Default off.
func (r *Runner) verificationGateOn(route routing.Route) bool {
	if route.Preset.VerificationGate != nil {
		return *route.Preset.VerificationGate
	}
	return r.VerificationGate
}
