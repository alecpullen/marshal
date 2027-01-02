package bridge

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"marshal/web/bridge/contract"
)

var ErrUnknownProject = errors.New("bridge: unknown project")

// ErrUnregisteredRepo is returned by a remote-source spawn whose git
// source is not a registered repo — either an unknown repo id, or a raw
// URL from an origin (MCP, issue) that policy requires to name a
// registered repo.
var ErrUnregisteredRepo = errors.New("bridge: repo is not registered")

// ErrUnknownAgent is returned by agent-scoped methods for ids the Fleet
// does not track. The HTTP layer maps it to 404.
var ErrUnknownAgent = errors.New("bridge: unknown agent")

// ErrNoAgentSlot is a spawn that gave up waiting for a concurrency slot. It
// fails before the agent's record or ownership is persisted and removes the
// tree it made, so nothing it started survives: the spawn did not happen.
var ErrNoAgentSlot = errors.New("wait for an agent slot")

// ErrFactoryNoSlot is a factory spawn or resume that found every agent slot
// taken and did not wait for one. A scheduling pass must never wait: it
// dispatches its effects synchronously, and the workers it started earlier in
// the same pass stay idle until it sends their prompts, so the slot a blocked
// pass waits for is one nothing will release (factory reliability finding 2).
//
// Nothing started, so nothing was persisted and no tree is left behind: the
// step is a wait a later pass retries, never an uncertain outcome.
var ErrFactoryNoSlot = errors.New("no agent slot free")

// ErrUnknownPending is returned for an intake submission id the workspace
// does not hold — already approved, denied, or expired. The HTTP layer
// maps it to 404.
var ErrUnknownPending = errors.New("bridge: unknown pending submission")

// spawnSlotTimeout bounds how long Spawn waits for a free concurrency
// slot. Agents beyond the limit wait rather than being rejected, but the
// wait must end: an HTTP caller has no deadline of its own, so an
// unbounded wait is indistinguishable from a hung bridge.
const spawnSlotTimeout = 2 * time.Minute

// projectCloseTimeout bounds the session/close a released agent's project
// child is asked for (P4 D10 decision 5). A close that fails must not hold up
// the release: the session is forgotten and the child is left to linger.
const projectCloseTimeout = 30 * time.Second

// Agent lifecycle states, reported to the fleet UI.
const (
	AgentQueued           = "queued"
	AgentProvisioning     = "provisioning"
	AgentRunning          = "running"
	AgentAwaitingApproval = "awaiting-approval"
	AgentParked           = "parked"
	AgentDone             = "done"
	AgentFailed           = "failed"
)

// Limits bounds the fleet's resource usage. Zero values mean "default"
// or "unlimited" depending on the field.
type Limits struct {
	MaxConcurrent int
	MaxDiskMB     int64
	MaxCloneMB    int64
}

// agentRuntime is one agent: its own container, its own JSON-RPC child,
// its own registry and event log. Two agents on the same project share
// nothing.
type agentRuntime struct {
	id      string // bridge-minted, names the container
	root    string // project root
	profile RuntimeProfile

	child *Child
	reg   *Registry
	log   *EventLog

	viewerSocket string // the child's viewer socket: an own child's, or a container's host-side one; "" for a project child

	// sessionID is the ACP session inside this agent, assigned by the
	// agent itself once session/new returns. Empty until then.
	sessionID string

	// timeoutStop cancels the workspace deadline, when one is armed.
	timeoutMu   sync.Mutex
	timeoutStop func()

	// sourceKind is "local" or "git"; stopAgent uses it to decide whether
	// the agent's prepared working tree must be removed.
	sourceKind string

	// containerized is true when the agent runs in a container whose
	// filesystem view differs from the bridge's. agentPath uses it to
	// decide whether translation is needed.
	containerized bool

	// versionWarning is set when the agent's initialize handshake reported
	// a version that differs from the bridge's buildVersion. It is a
	// warning only — the spawn is never refused on skew.
	versionWarning bool

	// agentVersion is the version the agent's handshake reported (decision
	// 4), kept beside versionWarning so the warning can name it.
	agentVersion string

	// caps are the capability names the agent advertised in initialize.
	// Set once during startRuntime, before the runtime is published.
	caps map[string]bool

	// project is the project child the agent's session runs on; nil for an
	// agent with a child of its own (P4 D10).
	project *projectChild

	spawnErr error
}

// ProjectStatus is contract.ProjectStatus; see that declaration.
type ProjectStatus = contract.ProjectStatus

type Fleet struct {
	factory    *FactoryController
	ws         *Workspace
	marshalBin string
	agentEnv   map[string]string
	fleetLog   *EventLog
	live       *liveState

	// gates holds each agent's latest verify result, in memory only: after a
	// bridge restart the gate reads "not run".
	gatesMu sync.Mutex
	gates   map[string]gateRecord

	// relayMu guards relays, the live attach relays by the registry whose
	// viewer count they hold, so a child's restart announcement reaches
	// exactly that child's viewers (decision 3). An entry goes when its last
	// relay does.
	relayMu sync.Mutex
	relays  map[*Registry]map[*relay]struct{}

	// buildVersion is the bridge's own version, the same value daemonVersion
	// reports: the release stamp, else the source build's dev+<commit>
	// (bridge.SourceBuild's rule).
	buildVersion string

	// agentTransport is how a host agent and a project child are run: "socket"
	// (the default, and what an empty value means) serves ACP on a unix socket
	// of its own so the agent outlives the daemon; "pipe" keeps the stdio pipes
	// of before (fast restart, R1 decision 9). Containerized agents ignore it.
	// It is set before the first child is built and read only from there.
	agentTransport string

	// closeDetaches marks this fleet's close as a re-exec or an activation
	// rather than a stop: agents and project children that can outlive this
	// process are detached instead of ended (fast restart, R1 decision 6).
	closeDetaches atomic.Bool

	// runner executes container-runtime commands for derived-image builds.
	// Nil means the real runner (exec.Command); tests inject a fake so the
	// derive path is exercisable without a daemon.
	runner commandRunner
	// userConfigDir is the host directory bound read-only as container
	// agents' config home ("" keeps the state subpath). Set through
	// SetConfigHome.
	userConfigDir string
	// requireRootless makes a fleet on Linux use only a rootless container
	// runtime: a rootful one is refused. Set by SetConfigHome.
	requireRootless bool
	// rootless answers whether the detected runtime is rootless. Nil means
	// probeRuntime's answer; tests inject one.
	rootless func() bool
	// projectEnv resolves a project's environment for its child (P4 D7).
	// Nil means children inherit the bridge's environment. Set through
	// SetProjectEnv before anything starts.
	projectEnv *ProjectEnv
	// probe answers the container runtime for this fleet. Nil means
	// detectedRuntime, the process-wide probe; tests inject one to see
	// whether the fleet asked.
	probe func() (path, name string, ok bool)
	// streamer starts long-lived runtime processes (terminals). Nil means
	// the real starter; tests inject a fake.
	streamer streamStarter
	// forgeBuild builds a repository's forge client. Nil means ForgeFor over
	// the shared HTTP client; tests inject one to serve a forge whose
	// capability report they choose.
	forgeBuild func(Repo, *http.Client) (Forge, error)

	// workerTmpSweepOnce starts the sweep that reclaims factory worker
	// temp space (factory-worker-tmp, R3). It runs once however many times
	// start-up recovery is called, so an hourly ticker is never doubled.
	workerTmpSweepOnce sync.Once

	// workerTmpRoot holds the workers' temp roots when they are short: the
	// private folder under /var/tmp UseShortWorkerTmp opened. Empty means
	// <stateDir>/tmp, as before.
	workerTmpRoot string

	// previews holds the live preview tokens, created on first use.
	previewOnce sync.Once
	previews    *previewStore
	// previewForward replaces the real forwarder; tests set it.
	previewForward func(w http.ResponseWriter, r *http.Request, agentID string, port int, rest string)

	// holdCall replaces the session/hold request; tests set it.
	holdCall func(ctx context.Context, agentID string, on bool) error
	// releaseRetry overrides the waits between hand-back retries (tests).
	releaseRetry []time.Duration
	// slotWait bounds how long Spawn waits for a free concurrency slot.
	// Zero means spawnSlotTimeout; tests shorten it.
	slotWait time.Duration

	// term holds open terminals, created on first use.
	termOnce sync.Once
	term     *terminalState

	// git runs hardened git subprocesses for remote sources (mirroring,
	// worktree prep). Nil when git was not found at startup; local-path
	// spawns still work, git-sourced spawns fail with a clear error.
	git *gitRunner
	// unpushedMu guards unpushed, the commit count each worker checkout was
	// last counted at. A status read is made for every item on every poll and
	// the count is a git walk, so it is kept keyed on the two heads it was
	// taken between (fast statuses spec D3).
	unpushedMu sync.Mutex
	unpushed   map[string]factoryUnpushed
	// creds resolves credential references for registered repos.
	creds *CredentialStore
	// secrets holds secret values. Never nil after NewFleet: the
	// read-only env backend is the default until SetSecrets is called.
	secrets SecretProvider
	// caMu guards cas, the per-workspace certificate authorities.
	caMu sync.Mutex
	cas  map[string]*caCache
	// retiredCAs holds rotated-out CA generations still used by running
	// agents, by workspace then serial.
	retiredCAs map[string]map[string]*caCache
	// egress is the proxy host; nil until StartEgress succeeds, in which
	// case agents spawn exactly as before.
	egressMu     sync.Mutex
	egressWanted bool
	egressErr    error
	egress       *egressHost
	// netlog holds connection records and their aggregates.
	netlog *NetLog
	// workspaceEgress, when set, supplies a workspace name and its egress
	// spec for an agent. Nil means every agent gets the default: open,
	// nothing injected.
	workspaceEgress func(ctx context.Context, a Agent) (string, EgressSpec, error)
	// egressRuntime overrides runtime detection for the egress proxy
	// (tests): it returns the runtime name, or false for process mode.
	egressRuntime func() (string, bool)
	// addToWorkspace applies the add-to-workspace decision; set when the
	// workspace template store exists. Nil answers 501.
	addToWorkspace AddToWorkspaceFunc
	// providerHosts overrides how provider hosts are found (tests).
	providerHosts func(ctx context.Context) map[string]string
	// blockedSeen de-duplicates network_block deltas per (agent, host).
	blockedMu   sync.Mutex
	blockedSeen map[string]time.Time
	// blockedPending holds blocks no decision has answered yet.
	blockedPending map[string]networkBlockDelta
	// claimMu guards spawnClaimLocks, one lock per first-send claim key.
	// The claim, the check for the agent it names and the spawn are one
	// serialized step (SpawnClaimed), so two callers of one request resolve
	// it in order instead of both finding no agent yet and spawning the
	// claimed identity a second time beside the first.
	claimMu         sync.Mutex
	spawnClaimLocks map[string]*sync.Mutex
	// stateDir is where git mirrors and agent working trees live, and the
	// host directory every state mount binds under.
	stateDir string
	// planDays is the ledger of what each provider's week or month used by day.
	planDays *planDays
	// coordinator is the server's coordinator service, set when its store
	// opens. It lets a project child's root be recognised as a coordinator
	// task's own working directory before the child is built (D1). Atomic
	// because a restarted daemon's new server replaces it.
	coordinator atomic.Pointer[coordinatorService]
	// threads is the server's thread service, set when its store opens. It
	// lets a thread's working directory be recognised before its child is
	// built, the same way coordinator does. Atomic because a restarted
	// daemon's new server replaces it.
	threads atomic.Pointer[threadService]
	// workingDrafts is the durable store of incomplete manual factory
	// handoffs. The factory routes open it beside stateDir and Close
	// releases it; nil when this fleet has no factory API.
	workingDrafts *WorkingDraftStore
	// backlog is the project backlog's journal and backlogFollow is the
	// reconciler that keeps a started entry with its work. backlogSetup sets
	// both once the store opens, which may be after the factory controller is
	// already running, so both are guarded here and read by the item observer
	// on the controller's goroutines.
	backlogMu     sync.Mutex
	backlog       *BacklogStore
	backlogFollow *backlogReconciler
	// backlogCheck is the background check of review notes: its daily call
	// log, failure backoff and project turn. The seams are nil in production
	// and set by tests.
	backlogCheckState      backlogCheckRunState
	backlogCheckTick       time.Duration
	backlogCheckPoll       time.Duration
	backlogCheckTimeout    time.Duration
	backlogCheckAnswerCall func(ctx context.Context, params backlogCheckCall) (string, error)
	// audit is the security-relevant action log. Nil in tests that do
	// not opt in; auditf tolerates that.
	audit *AuditLog
	// limits bounds concurrency and disk usage. Zero values mean
	// "default" (4 concurrent) or "unlimited" (no disk/clone cap).
	limits Limits

	// ctl is the lazily started control agent (see control.go).
	ctl *controlRuntime
	// planUsage keeps the newest subscription-plan reading per provider that
	// this host's agents have reported (see planusage.go).
	planUsage planUsageHolder
	// usage is the monthly spend ledger; budgets enforce caps over it.
	usage   *UsageLog
	budgets *budgetState
	// clock is the time source for budget days and usage windows. Nil
	// means time.Now.
	clock func() time.Time
	// recipes stores recipes; runDone holds one-shot run-completion hooks
	// registered by RunRecipe, keyed by agent id.
	recipes   *RecipeStore
	runDoneMu sync.Mutex
	runDone   map[string]func(error)
	// notify delivers webhooks for fleet events; publicURLBase builds their links.
	notify        *notifier
	notifyMu      sync.Mutex
	publicURLBase string
	// statusRate limits the public status pages per client IP.
	statusRate statusLimiter
	// sched tracks scheduler ticks and runs in flight.
	sched schedulerState
	// auto holds the forge automations' in-flight set and test seams.
	auto autoState
	// reroutes holds automatic rebindings so they can be undone.
	reroutes rerouteLog
	// routingMu serialises read-modify-write of the routing section: a
	// reroute, an undo and the models routes all replace profiles wholesale,
	// so interleaving them would drop an edit.
	routingMu sync.Mutex
	// lib remembers which control session staged each library install.
	lib libraryState
	// newControl builds the control agent's Child. Nil means production
	// behaviour; tests inject a fake transport here.
	newControl func() (*Child, error)

	// newProjectChild builds a project's Child. Nil means a local process
	// running marshalBin. Tests inject a fake transport here.
	newProjectChild func(root, socket string) (*Child, error)
	// projMu guards projects, the lazily started project children, keyed
	// by their cleaned root.
	projMu   sync.Mutex
	projects map[string]*projectChild

	// listMu guards the listing cache (sessions.go): each root's first page
	// of stored sessions, its error, and when it was read, plus the map from
	// every session id a listing named to the root that named it (P7 D10).
	// It is taken alone and never held across a child request, so it nests
	// with neither c.mu nor projMu.
	listMu       sync.Mutex
	listings     map[string]listingEntry
	sessionRoots map[string]string
	// listNow is the listing cache's clock; nil is time.Now. listTimeout
	// bounds each session/list; zero is listTimeoutDefault. Tests shorten
	// both.
	listNow     func() time.Time
	listTimeout time.Duration

	// readTranscript reads a stored session's transcript as a session/stack
	// snapshot from dir's project database, for a factory worker that has no
	// running agent. Nil runs `marshal transcript`; tests inject a fake.
	readTranscript func(ctx context.Context, dir, sessionID string) ([]byte, error)

	// newRuntime builds the Child for an agent. Tests inject a fake
	// transport here; production returns a container-backed Child.
	newRuntime func(a Agent) (*Child, error)

	// slots bounds concurrent agent spawns.
	slots *slots

	// rec is the start-up recovery's queue and the state it reports per
	// record (F02). It outlives the call that starts it, so the listeners can
	// answer while a restore is still running.
	rec recoveryQueue
	// lifecycleMu guards lifecycles: one coordination entry per agent id,
	// which serializes an explicit Pause, Resume or retirement against the
	// start-up recovery of that same agent. Exactly one owner drives a given
	// worker.
	lifecycleMu sync.Mutex
	lifecycles  map[string]*lifecycleEntry
	// lifecycleWait bounds how long an explicit lifecycle write waits for a
	// recovery attempt in flight. Zero means lifecycleWaitDefault; tests
	// shorten it.
	lifecycleWait time.Duration

	// drain is the fleet's account of the live work owners it registers with
	// the instance's drain coordinator (durable restart, plan 3 task 1). Nil
	// until SetDrainCoordinator installs one, and nil is what keeps every
	// admission point inert: a build with no restart flow behaves exactly as
	// it did before. It is an atomic rather than a mu-guarded field so the
	// admission points can read it while holding a child's own lock, which is
	// where a spawn is admitted.
	drain atomic.Pointer[fleetDrain]
	// drainWatchOnce starts the sweep that re-reads the staged build under a
	// waiting operation. It runs once however many times a start installs its
	// coordinator, because a second install adopts the same account rather than
	// replacing it (InstallDrainCoordinator).
	drainWatchOnce sync.Once
	// drainDiscovering is true from the moment a start begins finding the work
	// owners it inherited until it has found them all. A recorded drain is not
	// driven to activation meanwhile: an owner set that is still being found is
	// not a complete one, however quiet it looks (BeginDrainDiscovery).
	drainDiscovering atomic.Bool
	// ownExe is ownPath for readers that must not wait for a sweep: a drain
	// request names the generation this daemon runs from while a sweep may hold
	// sweepMu through a build check.
	ownExe atomic.Pointer[string]
	// drainAgentSnapshot is the live agents the hand-over decision reads (fast
	// restart, R3), published as a snapshot so the coordinator can read it under
	// its own lock without calling back into the fleet — the lock order that
	// would deadlock. refreshDrainAgents rebuilds it wherever the set can have
	// changed; every path that decides the kind refreshes first.
	drainAgentSnapshot atomic.Pointer[[]drainAgentFact]

	// intakeMu guards intakeStore, the journal of work the drain gate deferred
	// (plan 3 task 2). It is a pointer rather than a value so a fleet that never
	// holds anything never opens the file, and so the store's own lock is never
	// taken inside another fleet lock.
	intakeMu    sync.Mutex
	intakeStore *intakeHoldStore

	mu           sync.Mutex
	runtimes     map[string]*agentRuntime // keyed by agent id
	sessionAgent map[string]string        // ACP session id -> agent id
	orphans      map[string][]string
	reconciled   map[string]bool

	// done is closed by Close to signal background goroutines (the
	// poller) to stop.
	done chan struct{}
	// bg tracks the loops that write in the state directory, which Close stops
	// and waits for (fleet_background.go).
	bg fleetBackground
	// closeOnce guards Close against a double-close panic on done.
	closeOnce sync.Once

	// inboxWake wakes the inbox loop; one buffered signal.
	inboxWake chan struct{}
	// inboxDelay and inboxEvery are the loop's settle delay and tick:
	// 250ms and 1s; tests shorten them.
	inboxDelay, inboxEvery time.Duration
	// inboxSent is the encoding of the last inbox delta sent (loop only).
	inboxSent []byte
	// inboxMu guards the intervals above and inboxRan, which tests shorten
	// and count without restarting the loop.
	inboxMu sync.Mutex
	// inboxRan counts the loop's recomputes; tests read it through
	// inboxRecomputes.
	inboxRan int64
	// inboxStopped is closed when the loop returns; tests wait on it.
	inboxStopped chan struct{}

	// rateLimits tracks per-repo "not before" times for backoff.
	rateMu     sync.Mutex
	rateLimits map[string]time.Time

	// diskCache memoises measureDisk(stateDir) so the fleet UI can show
	// disk usage without walking multi-gigabyte mirrors on every poll.
	// diskCacheOK reports whether the cache is populated; it is cleared
	// by invalidateDisk after any prune or tree removal.
	diskCache   diskUsage
	diskCacheMu sync.Mutex
	diskCacheOK bool
	// diskLast is the newest measurement ever taken, kept across
	// invalidations so a reader that must not wait (GET /api/disk) can show
	// it while diskRefreshing re-measures in the background. diskHaveLast
	// says whether there is one yet; diskGen counts invalidations, so a
	// background walk that an invalidation overtook does not mark its result
	// current. All are guarded by diskCacheMu.
	diskLast       diskUsage
	diskHaveLast   bool
	diskRefreshing bool
	diskGen        uint64
	// measure is the walk diskUsage runs; nil means measureDisk. Tests set it
	// on their own fleet to hold a walk open.
	measure func(stateDir string) (diskUsage, error)

	// provMu guards provisioning. It is a leaf lock by design: Prune
	// copies the map under it and lets go before walking, and the
	// begin/end helpers take it alone, so nothing ever waits on another
	// lock while holding it. The one nesting that exists is Prune's
	// pruneMu -> provMu, which is why provMu must stay a leaf — taking
	// pruneMu or f.mu under it would close a cycle.
	provMu sync.Mutex
	// provisioning tracks spawns that have state on disk but no
	// persisted record yet: agent id -> the mirror the spawn's source
	// resolves to. Prune treats every entry as live, so the tree and
	// mirror a spawn is still building cannot be reclaimed — not by a
	// concurrent request, and not by the spawn's own enforceDisk prune.
	// The map is never persisted: it dies with the process, so a bridge
	// crash mid-spawn leaves the half-prepared tree for the next prune
	// to reclaim as an orphan, which is the only sane recovery for
	// state nothing references.
	provisioning map[string]string

	// templates is the Studio workspace template store; wsParses caches
	// control-agent parses of workspace sources.
	templates *TemplateStore
	wsParses  *wsParseCache
	// buildLog carries workspace build output, keyed build:<name>:<n>.
	buildLog *EventLog
	builds   *buildLimiter
	pools    *poolManager
	// wsExtras holds the mounts and environment computed for an agent
	// that is spawning, so its container config reuses the resolution the
	// spawn already did. Keyed by agent id; cleared once the runtime starts.
	wsMu     sync.Mutex
	wsExtras map[string]wsExtras
	// afterFunc schedules a deadline; tests replace it. Nil is time.AfterFunc.
	afterFunc func(d time.Duration, fn func()) (stop func())

	// relayFrameCap is the largest frame a relay forwards; zero means
	// maxFrameBytes. A field rather than the package variable so a test can
	// lower it without writing state a neighbouring test's relay pumps are
	// still reading.
	relayFrameCap int

	// lingerDur is how long a project child with no tracked session lives on;
	// zero means projectLinger. A field for the same reason as relayFrameCap:
	// a relay's own goroutine reads it while the test that started the relay
	// is already cleaning up.
	lingerDur time.Duration

	// idleTimeout is how long a project session with no viewer and no run
	// lives on (P4 D7a); zero never ends one. SetIdleSessionTimeout sets it
	// before serving.
	idleTimeout time.Duration

	// checkBuild runs a new binary's --version; tests replace it. Nil runs
	// the binary.
	checkBuild func(ctx context.Context, bin string) (version string, err error)
	// sweepMu keeps one restart sweep at a time, and guards the bridge's own
	// restart state below except where noted.
	sweepMu sync.Mutex
	// rollMu keeps one agent roll at a time per host (fast restart, R4
	// decision 4): a resume costs a full prompt, so a burst after a deploy
	// would spend the prompt cache of every worker together. It is taken with
	// TryLock by the roll loop, so a second sweep that arrives while one is in
	// flight returns rather than queueing behind it.
	rollMu sync.Mutex
	// rollFailedMu guards rollFailed, which remembers each agent whose roll
	// stopped its old process and then failed to start again (fast restart, R4
	// decision 3). The record and the runtime are both gone by then, so
	// staleAgents no longer sees the agent: this map is what retries it on the
	// next sweep and what the daemon's status reports until it is back.
	rollFailedMu sync.Mutex
	rollFailed   map[string]rollFailure

	// ownPath is the daemon's own executable, recorded by SetOwnBinary; empty
	// until then, which is what leaves the restart route answering 501
	// (decision 7).
	ownPath string
	// ownInfo is ownPath's identity at SetOwnBinary, so a replaced build is
	// told apart from the one this process is running.
	ownInfo os.FileInfo
	// ownRefused is the replacement whose --version check failed: restarting
	// would execute it, so nothing restarts until the file changes.
	ownRefused os.FileInfo
	// ownRestartMu guards ownRestartState, which GET /api/daemon reads
	// without holding sweepMu.
	ownRestartMu    sync.Mutex
	ownRestartState *DaemonRestart
	// selfRestart carries the decision to re-execute; buffered one, so the
	// fleet never blocks on a main that is not listening.
	selfRestart chan SelfRestart
	// selfFired is true once this process has decided to restart: at most one
	// decision per process (decision 3). selfVersion is the build it restarts
	// on, so a second ask answers the same version.
	selfFired   bool
	selfVersion string

	// pruneMu serializes prune callers against each other: the HTTP
	// prune endpoint and the spawn-path enforceDisk prune both call
	// Prune, and a removeTree racing itself on an already-vanished
	// directory surfaces as a spurious walk error. No caller holds
	// f.mu when it reaches Prune today; if one ever must, acquire
	// f.mu BEFORE pruneMu and never the reverse — nothing in Prune's
	// body takes f.mu, and nothing may while holding pruneMu. Prune
	// snapshots provisioning under provMu while already holding
	// pruneMu; provMu is a leaf, so that is the only order it is ever
	// taken in.
	pruneMu sync.Mutex

	// backfillAgentsOnce and backfillFactoryOnce run the pull request record
	// backfill once per source: the agents when polling starts, the factory
	// items when the controller is wired. The factory's runs from
	// SetFactoryController alone, so a poller that starts before the controller
	// is wired cannot spend it on a nil controller.
	//
	// SetFactoryController must be called before StartPoller starts the pull
	// request observer: `factory` is written once, there, and read by the
	// observer goroutine without a lock. cmd/webbridge wires the recovered
	// controller in openRecoveredFactory, before fleet.StartPoller.
	backfillAgentsOnce  sync.Once
	backfillFactoryOnce sync.Once
}

func (f *Fleet) SetFactoryController(c *FactoryController) {
	f.factory = c
	if c == nil {
		return
	}
	c.SetPullRecorder(f.recordFactoryPull)
	// The backlog's entries follow the items they started: an item that
	// completes, closes or stops corrects the entry that began it
	// (backlog_reconcile.go).
	c.SetItemObserver(f.observeFactoryItem)
	// The factory plans around its providers' subscription plans: the holder is
	// this fleet's, so it is wired here, and the controller only ever asks it
	// (factory_provider_usage.go, subscription usage plan 4).
	c.SetPlanUsage(factoryPlanUsage{
		reading: f.PlanUsageReading,
		list: func() contract.ProviderUsageAnswer {
			return f.planUsage.list(f.now())
		},
		refresh: f.RefreshPlanUsage,
		day: func(provider, model string) (contract.ProviderDay, bool) {
			if f.planDays == nil {
				return contract.ProviderDay{}, false
			}
			return f.planDays.day(provider, model, f.now())
		},
	})
	// The requests now in flight on a capped profile are read from the shared
	// slot lease state, so a health read reports them rather than inferring
	// them from turns (factory provider pools design).
	c.SetProviderSlotProbe(func(profile string, slots int) (int, bool) {
		return f.providerProfileInFlight(profile, slots)
	})
	// A worker parked on a request only a person answers is a wait on the
	// person, which the queue reads from the fleet (factory_worker_ask.go).
	c.SetWorkerAsk(f.factoryWorkerAsk)
	// A request the factory itself answers — a reviewer's mode request, a child
	// on a model its approval does not allow — is read and refused here rather
	// than parked on a person (factory_worker_request.go).
	c.SetWorkerRequest(f.factoryWorkerRequest, f.factoryRefuseWorkerRequest)
	// A stuck pass asks the fleet for a forced restart of the running build,
	// which is the path `marshal daemon restart --now` takes (factory pass
	// watchdog, design D4). A fleet with no own binary only dumps and reports.
	if f.hasOwnBinary() {
		c.SetSelfRestart(func(r string) { go f.forceSelfRestart(r) })
	}
	// The factory's items may already carry pull requests from before the
	// bridge kept records; they are added here rather than from the poller's
	// start, which may already have run with no controller to ask.
	f.backfillFactoryOnce.Do(f.backfillFactoryPulls)
}

// setBacklog installs the project backlog and the reconciler its started
// entries follow. backlogSetup calls it once the store is open; the start-up
// pass that follows is what repairs a change no bridge was running for.
func (f *Fleet) setBacklog(store *BacklogStore, follow *backlogReconciler) {
	f.backlogMu.Lock()
	defer f.backlogMu.Unlock()
	f.backlog, f.backlogFollow = store, follow
}

// followBacklog is the reconciler this fleet follows started entries with, or
// nil when its backlog never opened.
func (f *Fleet) followBacklog() *backlogReconciler {
	f.backlogMu.Lock()
	defer f.backlogMu.Unlock()
	return f.backlogFollow
}

// backlogStore is the project backlog this fleet opened, or nil when it never
// opened. The MCP backlog tools reach the store here, exactly as the Studio's
// routes reach the one backlogSetup handed them, so both surfaces write one
// journal.
func (f *Fleet) backlogStore() *BacklogStore {
	if f == nil {
		return nil
	}
	f.backlogMu.Lock()
	defer f.backlogMu.Unlock()
	return f.backlog
}

// observeFactoryItem is the controller's item observer: an item changed, so the
// backlog entries that started from it are compared with it again
// (backlog_reconcile.go). It is called on the controller's goroutines, so it
// touches nothing but the backlog's own stores.
func (f *Fleet) observeFactoryItem(item FactoryItem) {
	if follow := f.followBacklog(); follow != nil {
		follow.Observe(item)
	}
}

// backlogItem answers one factory item by id for the reconciler: a started
// entry's record names the item it became. A fleet with no controller knows no
// items.
func (f *Fleet) backlogItem(id string) (FactoryItem, bool) {
	if f == nil || f.factory == nil {
		return FactoryItem{}, false
	}
	return f.factory.Item(id)
}

// NewFleet builds a fleet whose state lives under stateDir on the host.
func NewFleet(ws *Workspace, marshalBin string, agentEnv map[string]string, stateDir string, limits Limits, buildVersion string) *Fleet {
	if stateDir == "" {
		stateDir = filepath.Dir(ws.path)
	}
	maxConcurrent := limits.MaxConcurrent
	if maxConcurrent <= 0 {
		maxConcurrent = 4
	}
	f := &Fleet{
		ws: ws, marshalBin: marshalBin, agentEnv: agentEnv,
		buildVersion: buildVersion,
		fleetLog:     newBootEventLog(), live: newLiveState(),
		runtimes:     make(map[string]*agentRuntime),
		sessionAgent: make(map[string]string),
		orphans:      make(map[string][]string), reconciled: make(map[string]bool),
		slots:        newSlots(maxConcurrent),
		lifecycles:   make(map[string]*lifecycleEntry),
		rec:          recoveryQueue{admitted: make(chan struct{})},
		stateDir:     stateDir,
		planDays:     openPlanDays(stateDir, time.Local),
		audit:        NewAuditLog(stateDir),
		limits:       limits,
		done:         make(chan struct{}),
		inboxWake:    make(chan struct{}, 1),
		inboxDelay:   inboxSettleDelay,
		inboxEvery:   inboxTick,
		inboxStopped: make(chan struct{}),
		rateLimits:   make(map[string]time.Time),
		provisioning: make(map[string]string),
		ctl:          newControlRuntime(),
		usage:        NewUsageLog(stateDir),
		templates:    NewTemplateStore(stateDir),
		wsParses:     newWSParseCache(),
		buildLog:     NewEventLog(),
		builds:       newBuildLimiter(),
		wsExtras:     make(map[string]wsExtras),
		recipes:      NewRecipeStore(stateDir),
	}
	f.pools = newPoolManager(f)
	f.notify = newNotifier(f)
	f.budgets = newBudgetState(f)
	// The inbox loop starts once the fleet is fully built: its first
	// recompute emits a delta, which goes through the notifier.
	if f.done != nil {
		go f.runInbox()
	}
	// Remote sources need git and (later) credentials. Absent git is not
	// fatal at startup: local-path spawns still work, and a git-sourced
	// spawn reports a clear error via Spawn.
	if g, err := newGitRunner(); err == nil {
		f.git = g
	}
	f.netlog = NewNetLog(stateDir)
	// The records and sockets of agents that died with the process image that
	// ran them are removed once, here: a key this image never opens would
	// otherwise keep its record for good, and spec R1 promises the sweep
	// (fast restart, R1). An agent that is still running keeps its record,
	// because the new image reattaches to it when it opens that key.
	sweepAgentRecords(stateDir)
	f.blockedSeen = make(map[string]time.Time)
	f.blockedPending = make(map[string]networkBlockDelta)
	f.spawnClaimLocks = make(map[string]*sync.Mutex)
	f.creds = NewCredentialStore(ws.Credentials())
	f.secrets = NewEnvProvider()
	f.creds.SetProvider(f.secrets)
	f.workspaceEgress = f.agentWorkspaceEgress
	f.addToWorkspace = f.addAgentHostToWorkspace
	f.logLegacyPlannerTrees()
	f.newRuntime = func(a Agent) (*Child, error) {
		// A workspace is what makes a container: only an agent that has one
		// runs in a container and is wired to egress. Every other agent is
		// a host process.
		if a.Workspace == nil {
			child := &Child{MarshalBin: marshalBin, Owner: "agent " + a.ID}
			if a.FactoryItemID != "" && f.stateDir != "" {
				// A factory worker builds in a temp root of its own under
				// the state directory: it would otherwise share the system
				// temp dir with every other process, and nothing would
				// reclaim what a killed build left there
				// (factory-worker-tmp, R1).
				dir := f.workerTmpDir(a.ID)
				if err := os.MkdirAll(dir, 0o700); err != nil {
					return nil, fmt.Errorf("bridge: create worker temp dir: %w", err)
				}
				child.Env = f.factoryWorkerEnv(dir)
				// The child's own working directory is the checkout it
				// serves: the acp server trusts its working directory and
				// TMPDIR, and TMPDIR is now the worker's temp root, so
				// without this the session's cwd — the item's checkout —
				// is outside every trusted root and the session is refused.
				child.Dir = a.Project
			}
			// A host agent is socket-served unless the fleet is set to pipes
			// (fast restart, R1): its control channel is a socket of its own
			// under the state directory, so a re-executed daemon reattaches to
			// the process instead of starting a new one.
			child.Socket = f.socketOptions(a.ID)
			// The own child serves viewers on a socket of its own, beside
			// the project children's (decision 1). The directory is created
			// before anything listens on it, as buildProjectChild does. A
			// fleet with no state root has nowhere to put one and starts no
			// viewers.
			if f.stateDir != "" {
				socket := agentViewerSocketPath(f.stateDir, a.ID)
				if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
					return nil, fmt.Errorf("bridge: create agent viewer socket dir: %w", err)
				}
				child.Args = []string{"--viewers", "unix://" + socket}
			}
			return child, nil
		}
		// The proxy wiring is prepared up front: a refusal (credential
		// injection that cannot work) must stop the spawn.
		pctx, pcancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer pcancel()
		wiring, _, err := f.egressPrepare(pctx, a)
		if err != nil {
			return nil, err
		}
		runtime, name, ok := f.containerRuntime()
		if !ok {
			return nil, f.needsRuntime()
		}
		cfg, err := f.containerConfigWith(a, runtime, name, wiring)
		if err != nil {
			return nil, err
		}
		// The container is told where to serve viewers through its
		// environment (buildRunArgs, decision 3), and the host side of that
		// socket sits beside the control socket's (decision 6).
		tr := newContainerTransport(cfg)
		return &Child{Transport: tr, Containerized: true, ViewerSocket: tr.viewerSocketPath(), Owner: "agent " + a.ID}, nil
	}
	return f
}

// withEnv returns base overlaid with extra, without modifying base.
func withEnv(base, extra map[string]string) map[string]string {
	if len(extra) == 0 {
		return base
	}
	out := make(map[string]string, len(base)+len(extra))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

// containerConfigFor is the container shape for an agent: derived names
// unless the agent carries overrides (a pooled container), the profile's
// image and caps, and a workspace's extra mounts and environment.
func (f *Fleet) containerConfigFor(a Agent, runtime, runtimeName string) (ContainerConfig, error) {
	return f.containerConfigWith(a, runtime, runtimeName, egressWiring{})
}

// containerConfigWith is containerConfigFor plus the egress proxy's
// environment, network and volumes for the agent.
func (f *Fleet) containerConfigWith(a Agent, runtime, runtimeName string, wiring egressWiring) (ContainerConfig, error) {
	cfg := ContainerConfig{
		Runtime:       runtime,
		RuntimeName:   runtimeName,
		Image:         a.Profile.Image,
		Name:          containerNameFor(a.ID),
		WorkspaceDir:  a.Project,
		SocketDir:     socketDirFor(f.stateDir, a.ID),
		StateDir:      f.stateDir,
		WorkSubpath:   "work/" + a.ID,
		SocketSubpath: "sockets/" + a.ID,
		CPUs:          a.Profile.CPUs,
		MemoryMB:      a.Profile.MemoryMB,
		Env:           withEnv(f.agentEnv, wiring.Env),
		Network:       wiring.Network,
		ExtraVolumes:  wiring.Volumes,
		// Every agent shares one config home (read-only) and one data
		// home, so memories and usage outlive any single container.
		HomeConfigSubpath: homeConfigSubpath,
		HomeDataSubpath:   homeDataSubpath,
		HomeConfigDir:     f.userConfigDir,
	}
	if a.ContainerName != "" {
		cfg.Name = a.ContainerName
	}
	if a.WorkSubpath != "" {
		cfg.WorkSubpath = a.WorkSubpath
	}
	if a.SocketSubpath != "" {
		cfg.SocketSubpath = a.SocketSubpath
		cfg.SocketDir = filepath.Join(f.stateDir, a.SocketSubpath)
	}
	f.ensureHomes()
	// A LocalPath agent works on the host checkout itself, so its
	// workspace is a bind mount of that path. Git-sourced agents use a
	// state subpath instead.
	if a.SourceKind == "local" {
		cfg.LocalMount = a.Project
	}
	if a.Workspace != nil {
		mounts, env, err := f.workspaceRuntimeExtras(a)
		if err != nil {
			return cfg, err
		}
		cfg.ExtraMounts, cfg.ExtraEnv = mounts, env
	}
	// A capped provider profile's lease files live in the daemon's private
	// state on the host. A workspace container sees the lease root on a
	// dedicated read-only mount and gets the mapping rewritten to the path it
	// sees, so its workers lock the same files as host processes.
	if raw, err := f.providerBudgetEnv(true); err != nil {
		return cfg, err
	} else if raw != "" {
		extra := make(map[string]string, len(cfg.ExtraEnv)+1)
		for k, v := range cfg.ExtraEnv {
			extra[k] = v
		}
		extra[providerBudgetsEnv] = raw
		cfg.ExtraEnv = extra
		cfg.ExtraMounts = append(append([]string(nil), cfg.ExtraMounts...),
			stateMount(f.stateDir, containerProviderSlotsDir, providerSlotsSubpath, true)...)
	}
	return cfg, nil
}

// Subpaths of the state directory that hold the shared homes.
const (
	homeConfigSubpath = "home/config"
	homeDataSubpath   = "home/data"
)

// ensureHomes creates the shared home directories under the state dir, so a
// bind of them never starts with a missing source.
func (f *Fleet) ensureHomes() {
	for _, sub := range []string{homeConfigSubpath, homeDataSubpath} {
		if err := os.MkdirAll(filepath.Join(f.stateDir, sub), 0o700); err != nil {
			slog.Default().Warn("webbridge: create shared home failed", "dir", sub, "err", err)
		}
	}
}

func (f *Fleet) FleetLog() *EventLog { return f.fleetLog }

// now is the fleet's clock, injectable for day-boundary tests.
func (f *Fleet) now() time.Time {
	if f.clock != nil {
		return f.clock().UTC()
	}
	return time.Now().UTC()
}

// auditf appends a record, and never propagates a failure to the caller.
// SetSecrets installs the secret backend. It is a setter, not a NewFleet
// parameter, to keep that signature stable; call it before serving.
func (f *Fleet) SetSecrets(p SecretProvider) {
	if p == nil {
		p = NewEnvProvider()
	}
	f.secrets = p
	f.creds.SetProvider(p)
}

func (f *Fleet) auditf(e AuditEvent) {
	if f.audit == nil {
		return
	}
	if err := f.audit.Append(e); err != nil {
		slog.Default().Warn("webbridge: audit append failed", "event", e.Event, "err", err)
	}
}

// enforceDisk refuses a new spawn when the state directory is over
// budget, after first reclaiming anything unreferenced.
//
// The order matters: prune, re-measure, then refuse. Refusing without
// pruning would strand an operator whose disk is full of mirrors nothing
// uses any more.
func (f *Fleet) enforceDisk() error {
	if f.limits.MaxDiskMB <= 0 {
		return nil
	}
	budget := f.limits.MaxDiskMB << 20
	if f.diskUsage().Total <= budget {
		return nil
	}
	if _, err := f.Prune(); err != nil {
		return fmt.Errorf("reclaim disk: %w", err)
	}
	if used := f.diskUsage().Total; used > budget {
		return fmt.Errorf("state directory is %d MB, over the %d MB budget; "+
			"raise --max-disk-mb or remove finished agents",
			used>>20, f.limits.MaxDiskMB)
	}
	return nil
}

// beginProvisioning marks a spawn as in-flight: its mirror and working
// tree exist on disk before its record does, and a concurrent Prune —
// including the spawn's own enforceDisk prune — must treat both as
// live until the record lands.
func (f *Fleet) beginProvisioning(id, mirror string) {
	f.provMu.Lock()
	f.provisioning[id] = mirror
	f.provMu.Unlock()
}

// endProvisioning drops a spawn's in-flight marker. Spawn clears it
// from a single defer, so every early return and every panic is
// covered. The defer runs after PutAgent, so the record protects the
// agent before the marker stops; the reverse order would reopen the
// very window the marker exists to close.
func (f *Fleet) endProvisioning(id string) {
	f.provMu.Lock()
	delete(f.provisioning, id)
	f.provMu.Unlock()
}

// provisioningSnapshot copies the in-flight set. Prune consults the
// copy rather than the map so it never holds provMu across a walk: a
// spawn registering before the snapshot is protected for the whole
// prune. The copy is not enough on its own — a spawn that registers
// after it still creates its tree before the walk reaches that
// directory — so Prune asks isProvisioning again per entry, at the
// moment it deletes.
func (f *Fleet) provisioningSnapshot() map[string]string {
	f.provMu.Lock()
	defer f.provMu.Unlock()
	out := make(map[string]string, len(f.provisioning))
	for id, mirror := range f.provisioning {
		out[id] = mirror
	}
	return out
}

// isProvisioning reports whether a spawn is still in flight, asked per
// directory at the moment Prune deletes it: the snapshot a prune walks
// with was taken before the walk, and a walk over a real state
// directory (mirrors first, then work trees) can outlive a spawn that
// started after it. provMu is a leaf lock, so this nests under pruneMu
// without adding an order.
func (f *Fleet) isProvisioning(id string) bool {
	f.provMu.Lock()
	defer f.provMu.Unlock()
	_, ok := f.provisioning[id]
	return ok
}

// isProvisioningMirror reports whether a mirror belongs to a spawn still
// in flight, for the same reason isProvisioning re-asks about a tree:
// a spawn cloning its mirror mid-walk has state no snapshot explains.
func (f *Fleet) isProvisioningMirror(dir string) bool {
	f.provMu.Lock()
	defer f.provMu.Unlock()
	for _, mirror := range f.provisioning {
		if mirror == dir {
			return true
		}
	}
	return false
}

// newAgentID mints the bridge-side identifier for an agent. It is
// generated before the agent starts, because a container must be named
// before it runs — so it cannot be the ACP session id, which only
// exists once session/new has returned.
func newAgentID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("bridge: generate agent id: " + err.Error())
	}
	return hex.EncodeToString(b[:])
}

// clientByID returns a registered MCP client by id.
func (f *Fleet) clientByID(id string) (MCPClient, bool) {
	return f.ws.Client(id)
}

// Clients returns all registered MCP clients.
func (f *Fleet) Clients() []MCPClient {
	return f.ws.Clients()
}

// spawnFromRequest maps an intake SpawnRequest onto SpawnOptions and
// calls the existing Fleet.Spawn.
func (f *Fleet) spawnFromRequest(ctx context.Context, req SpawnRequest) (string, error) {
	id, _, err := f.spawnFromRequestClaimed(ctx, req, "")
	return id, err
}

// spawnFromRequestClaimed is spawnFromRequest under the durable first-send claim
// of the key the submission was admitted as, and reports whether its first turn
// still has to be delivered.
//
// The claim is what makes a replay resolve to the agent an earlier attempt
// started instead of starting a second one: the key is recorded with the held
// intake entry and does not change across a restart, so a release that died
// between spawning and settling its record resumes that same agent
// (docs/daemon/durable-restart-drain.md, "Work that gets to finish"). An empty
// request id is the caller that named no key, which starts the agent it is
// asked for exactly as before.
func (f *Fleet) spawnFromRequestClaimed(ctx context.Context, req SpawnRequest, requestID string) (string, bool, error) {
	opts := SpawnOptions{
		Name:   req.Title,
		Mode:   req.Mode,
		Auto:   req.Auto,
		Verify: req.Verify,
		Prompt: req.Prompt,
		Origin: req.Origin,
		RepoID: req.RepoID,
		Ref:    req.Ref,
	}
	id, deliver, err := f.SpawnClaimed(ctx, "", opts, requestID)
	if err != nil {
		return "", false, err
	}
	// Record the submitting client and issue origin on the agent so
	// per-client scoping and PR-to-issue linking work.
	if req.ClientID != "" || req.IssueNumber != 0 || req.IssueURL != "" {
		if a, ok := f.ws.Agent(id); ok {
			a.ClientID = req.ClientID
			a.IssueNumber = req.IssueNumber
			a.IssueURL = req.IssueURL
			if err := f.ws.PutAgent(a); err != nil {
				return id, false, fmt.Errorf("persist client id on agent: %w", err)
			}
		}
	}
	return id, deliver, nil
}

// runtimeProbe is the memoised result of looking for a container runtime.
type runtimeProbe struct {
	path     string // absolute path, pinned at detect time
	name     string // "docker" or "podman", for user-facing messages
	ok       bool
	rootless bool // whether the runtime runs rootless
}

// probeRuntime resolves the container runtime once per process.
var probeRuntime = sync.OnceValue(func() runtimeProbe {
	for _, candidate := range []string{"docker", "podman"} {
		abs, err := exec.LookPath(candidate)
		if err != nil {
			continue
		}
		format := "{{json .SecurityOptions}}"
		if candidate == "podman" {
			format = "{{.Host.Security.Rootless}}"
		}
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		out, err := exec.CommandContext(ctx, abs, "info", "--format", format).Output()
		cancel()
		if err == nil {
			return runtimeProbe{path: abs, name: candidate, ok: true, rootless: rootlessFromInfo(candidate, out)}
		}
	}
	return runtimeProbe{}
})

// rootlessFromInfo reads whether the runtime named name ("docker" or
// "podman") is rootless from the output of its info command, as
// probeRuntime runs it.
func rootlessFromInfo(name string, out []byte) bool {
	switch name {
	case "docker":
		return strings.Contains(string(out), "rootless")
	case "podman":
		return strings.TrimSpace(string(out)) == "true"
	}
	return false
}

// detectedRuntime reports the container runtime's absolute path, its
// name, and whether one is usable at all.
func detectedRuntime() (path, name string, ok bool) {
	p := probeRuntime()
	return p.path, p.name, p.ok
}

// SetConfigHome binds userConfigDir read-only as container agents' config
// home ("" keeps the state subpath), and on Linux requires a rootless
// container runtime. Call it before anything starts.
func (f *Fleet) SetConfigHome(userConfigDir string) {
	f.userConfigDir = userConfigDir
	f.requireRootless = runtime.GOOS == "linux"
}

// SetProjectEnv makes project children start with their project's
// environment (P4 D7). Without it they inherit the bridge's.
func (f *Fleet) SetProjectEnv(p *ProjectEnv) { f.projectEnv = p }

// containerRuntime is the fleet's container runtime: none when a host-state
// fleet on Linux needs a rootless runtime and this one is not; otherwise the
// probe's answer.
func (f *Fleet) containerRuntime() (path, name string, ok bool) {
	if f.probe != nil {
		path, name, ok = f.probe()
	} else {
		path, name, ok = detectedRuntime()
	}
	if !ok {
		return "", "", false
	}
	if f.requireRootless && !f.runtimeIsRootless() {
		return "", "", false
	}
	return path, name, true
}

// runtimeIsRootless is whether the runtime the probe finds is rootless: the
// injected answer when a test set one, else the process-wide probe's. A test
// that injects probe must inject this too, or the answer comes from the real
// runtime on this machine.
func (f *Fleet) runtimeIsRootless() bool {
	if f.rootless != nil {
		return f.rootless()
	}
	return probeRuntime().rootless
}

// needsRuntime is the error a container-only operation returns when
// containerRuntime answers none: ErrWorkspaceNeedsRuntime, wrapped with
// the reason when a runtime was found and refused.
func (f *Fleet) needsRuntime() error {
	if f.requireRootless {
		var name string
		var ok bool
		if f.probe != nil {
			_, name, ok = f.probe()
		} else {
			_, name, ok = detectedRuntime()
		}
		if ok && !f.runtimeIsRootless() {
			return fmt.Errorf("%w: %s runs as root, and a daemon on the host needs a rootless runtime on Linux (rootless Docker or Podman)",
				ErrWorkspaceNeedsRuntime, name)
		}
	}
	return ErrWorkspaceNeedsRuntime
}

// socketDirFor is the per-agent ACP socket directory.
//
// It lives under the state root like every other piece of agent state.
// It previously used os.TempDir(), which a containerized bridge cannot
// share with a sibling container: a bind-mount source resolves against
// the daemon's view, not the bridge's.
func socketDirFor(stateDir, agentID string) string {
	return filepath.Join(stateDir, "sockets", agentID)
}

// runtimeForAgent returns the live runtime for an agent id.
//
// The spawn error is read in the same critical section as the lookup: a
// concurrent start publishes the runtime before it fills in spawnErr, so a read
// outside the lock is a data race and can report a failed start as healthy.
func (f *Fleet) runtimeForAgent(id string) (*agentRuntime, error) {
	f.mu.Lock()
	rt, ok := f.runtimes[id]
	var spawnErr error
	if ok {
		spawnErr = rt.spawnErr
	}
	f.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("%w: agent %s", ErrUnknownAgent, id)
	}
	if spawnErr != nil {
		return nil, spawnErr
	}
	return rt, nil
}

// attachTargetFor returns the project child and session an agent's session runs
// on, read in one critical section (P5 F5).
//
// The runtime lookup and the read of its fields must not be two critical
// sections: a Pause between them deletes the runtime, and the attach would then
// dial a child the fleet has just released. The spawn error is kept separate
// from the unknown-agent error so the caller can tell "paused" from "failed to
// start" as runtimeForAgent does.
func (f *Fleet) attachTargetFor(id string) (*projectChild, string, error) {
	f.mu.Lock()
	rt, ok := f.runtimes[id]
	var pc *projectChild
	var sessionID string
	var spawnErr error
	if ok {
		pc, sessionID, spawnErr = rt.project, rt.sessionID, rt.spawnErr
	}
	f.mu.Unlock()
	if !ok {
		return nil, "", fmt.Errorf("%w: agent %s", ErrUnknownAgent, id)
	}
	if spawnErr != nil {
		return nil, "", spawnErr
	}
	return pc, sessionID, nil
}

// runtimeForRoot returns any live runtime for a project root. With
// per-agent runtimes there may be several; callers that need a specific
// agent should use runtimeForAgent.
func (f *Fleet) runtimeForRoot(root string) (*agentRuntime, error) {
	f.mu.Lock()
	var rt *agentRuntime
	var spawnErr error
	for _, candidate := range f.runtimes {
		if candidate.root == root {
			rt, spawnErr = candidate, candidate.spawnErr
			break
		}
	}
	f.mu.Unlock()
	if rt == nil {
		return nil, fmt.Errorf("%w: project %s", ErrUnknownProject, root)
	}
	if spawnErr != nil {
		return nil, spawnErr
	}
	return rt, nil
}

// onProjectChild reports whether a runs on its project's child (P4 D10
// decision 2): a plain local agent of this daemon. A git agent's tree is
// deleted with the agent, and a workspace is what makes a container, so each
// of those keeps a child of its own.
func (f *Fleet) onProjectChild(a Agent) bool {
	if a.Project == "" || a.Workspace != nil {
		return false
	}
	return a.SourceKind != "git"
}

// projectRuntime is startRuntime for an agent whose session runs on its
// project's child (P4 D10).
//
// The child is resolved first, so a project whose child cannot start is
// recorded as a failed runtime with its error, exactly as a child of an
// agent's own that cannot be built is. Nothing is attached and nothing is
// started: the project child has its own event log and classifier, and the
// agent has no workspace to arm a timeout for.
func (f *Fleet) projectRuntime(ctx context.Context, a Agent) (*agentRuntime, error) {
	fail := func(err error) (*agentRuntime, error) {
		rt := &agentRuntime{id: a.ID, root: a.Project, spawnErr: err}
		f.mu.Lock()
		f.runtimes[a.ID] = rt
		f.mu.Unlock()
		return rt, err
	}
	pc, err := f.projectChildFor(ctx, a.Project)
	if err != nil {
		if errors.Is(err, ErrIntakeDraining) {
			// A refused admission built nothing and published nothing, and the same
			// start succeeds once the account can reserve again. Recording it as a
			// failed runtime would report a start that never happened.
			return nil, err
		}
		return fail(err)
	}
	pc.mu.Lock()
	child, reg, log := pc.child, pc.reg, pc.log
	version := pc.version
	caps := make(map[string]bool, len(pc.caps))
	for k := range pc.caps {
		caps[k] = true
	}
	pc.mu.Unlock()
	if child == nil || reg == nil {
		return fail(fmt.Errorf("bridge: project child for %s is not running", pc.root))
	}

	rt := &agentRuntime{id: a.ID, root: a.Project, profile: a.Profile,
		child: child, reg: reg, log: log, sourceKind: a.SourceKind,
		project: pc, caps: caps, agentVersion: version}
	// The child's version is the rule checkAgentVersion applies to a child of
	// an agent's own: a mismatch is a warning, never a refusal.
	if versionSkew(version, f.buildVersion) {
		rt.versionWarning = true
		slog.Default().Warn("webbridge: agent version differs from bridge",
			"agent", a.ID, "agentVersion", version, "bridgeVersion", f.buildVersion)
	}
	f.mu.Lock()
	f.runtimes[a.ID] = rt
	f.mu.Unlock()
	return rt, nil
}

// startRuntime builds and starts one agent's runtime. The caller owns
// persisting the Agent record. ctx bounds the initialize handshake.
func (f *Fleet) startRuntime(ctx context.Context, a Agent) (*agentRuntime, error) {
	if f.onProjectChild(a) {
		return f.projectRuntime(ctx, a)
	}
	// A child of the agent's own is a work owner of its own: the placeholder is
	// registered and the reservation taken before the process exists, so a spawn
	// that wins admission while a drain is installing is still counted, and one
	// paused before registration is a blocker rather than an invisible side
	// effect (design, "Closing the last race").
	//
	// A reservation the account cannot record refuses the start before anything is
	// built: a child no drain can see is work a restart would tear down, so the
	// caller answers the same retryable refusal a closed gate produces.
	drain := f.drainOwners()
	owner := drainOwnerAgent(a.ID)
	res, beginErr := drain.begin(owner, "agent "+a.ID)
	if beginErr != nil {
		slog.Default().Warn("webbridge: a child admission could not be reserved, so it is refused",
			"agent", a.ID, "owner", owner, "err", beginErr)
		return nil, drain.refusal(intakeSurfaceChild)
	}
	defer drain.finish(res)
	child, err := f.newRuntime(a)
	if err != nil {
		// Build a runtime that records the spawn error so ProjectStatus can report it.
		rt := &agentRuntime{id: a.ID, root: a.Project, spawnErr: err}
		f.mu.Lock()
		f.runtimes[a.ID] = rt
		f.mu.Unlock()
		// No process was ever created, so the owner is proven gone rather than
		// left blocking on a spawn that will never finish.
		drain.exit(owner)
		return rt, err
	}
	reg := NewRegistry(child)
	reg.RootCwd = a.Project
	log := newBootEventLog()
	Attach(log, child, reg)

	rt := &agentRuntime{id: a.ID, root: a.Project, profile: a.Profile,
		child: child, reg: reg, log: log, sourceKind: a.SourceKind,
		containerized: child.Containerized}
	// A host process's child serves viewers on a socket of its own: the bridge
	// clears a stale one before the child starts and keeps the path so
	// releaseAgent can remove it with the child (decision 1). A container's
	// child names the host side of the socket the container serves (decision
	// 6): nothing is removed here, because the transport's start clears it
	// before the container runs and the agent removes its own again when it
	// binds. A project child carries its own.
	if child.Containerized {
		rt.viewerSocket = child.ViewerSocket
	} else if f.stateDir != "" {
		rt.viewerSocket = agentViewerSocketPath(f.stateDir, a.ID)
		if err := os.Remove(rt.viewerSocket); err != nil && !os.IsNotExist(err) {
			slog.Default().Warn("webbridge: remove stale agent viewer socket failed",
				"agent", a.ID, "path", rt.viewerSocket, "err", err)
		}
	}
	f.armWorkspaceTimeout(rt, a)
	f.attachClassifier(rt)

	// A runtime that restores a saved session may reattach to an agent that
	// kept working across the daemon's swap. Its hub re-asks a held approval as
	// soon as the connection attaches — inside Start, below — so the window has
	// to be open before it, not when the session is loaded afterwards (fast
	// restart, R2 decision 1).
	reg.beginRestore(a.SessionID)

	if err := child.Start(); err != nil {
		rt.spawnErr = fmt.Errorf("start agent %s for %s: %w (stderr: %s)",
			a.ID, a.Project, err, child.StderrLog())
		// No agent attached, so nothing can re-ask: close the window rather
		// than leave an id parked for a restore that will not happen.
		reg.finishRestore()
		if f.egress != nil {
			f.egress.remove(a.ID)
		}
		// The process never came up, so the owner is proven gone rather than
		// left blocking on a child nothing supervises.
		drain.exit(owner)
	} else {
		if child.Containerized {
			f.egressAttached(a)
		}
		// The process exists now: its generation is what the coordinator binds,
		// and every respawn bumps it again, so an acknowledgement the previous
		// process gave is never carried into the new one.
		drain.bind(owner, "agent "+a.ID, child.Generation())
		restarted := child.OnRestart
		child.OnRestart = func() {
			drain.bind(owner, "agent "+a.ID, child.Generation())
			drain.install(context.Background(), owner, child, reg)
			// The hold was the old process's own state, so the replacement is
			// unheld: a person's hold lasts until they resume it or the agent's
			// child restarts (agent control, decision 6).
			f.forgetHold(a.ID)
			if restarted != nil {
				restarted()
			}
		}
		// Handshake: learn the agent's own version so a stale derived or
		// custom image can be flagged. A mismatch is a warning, never a
		// refusal — refusing would turn a nuisance into an outage.
		f.checkAgentVersion(ctx, rt)
		// The gate is installed before the runtime is published, so nothing can
		// submit work to this owner before the coordinator knows about it.
		drain.install(ctx, owner, child, reg)
	}

	f.mu.Lock()
	f.runtimes[a.ID] = rt
	f.mu.Unlock()
	return rt, rt.spawnErr
}

// checkAgentVersion calls initialize on a freshly started child, compares
// the reported agentInfo.version against the bridge's buildVersion, and
// records a warning on the runtime when they differ. It never refuses the
// spawn: a failed or unparseable handshake is logged and ignored.
func (f *Fleet) checkAgentVersion(ctx context.Context, rt *agentRuntime) {
	raw, err := rt.child.Request(ctx, "initialize", map[string]any{"protocolVersion": 1})
	if err != nil {
		slog.Default().Warn("webbridge: initialize handshake failed",
			"agent", rt.id, "err", err)
		return
	}
	var res struct {
		AgentInfo struct {
			Version string `json:"version"`
		} `json:"agentInfo"`
		AgentCapabilities   map[string]json.RawMessage `json:"agentCapabilities"`
		SessionCapabilities map[string]json.RawMessage `json:"sessionCapabilities"`
	}
	if uerr := json.Unmarshal(raw, &res); uerr != nil {
		slog.Default().Warn("webbridge: decode initialize handshake failed",
			"agent", rt.id, "err", uerr)
		return
	}
	rt.caps = make(map[string]bool, len(res.AgentCapabilities)+len(res.SessionCapabilities))
	for k := range res.AgentCapabilities {
		rt.caps[k] = true
	}
	for k := range res.SessionCapabilities {
		rt.caps[k] = true
	}
	rt.agentVersion = res.AgentInfo.Version
	if versionSkew(res.AgentInfo.Version, f.buildVersion) {
		rt.versionWarning = true
		slog.Default().Warn("webbridge: agent version differs from bridge",
			"agent", rt.id, "agentVersion", res.AgentInfo.Version, "bridgeVersion", f.buildVersion)
	}
}

// versionSkew is checkAgentVersion's rule: both versions real and different.
// An empty or plain "dev" value on either side means a source build that named
// no commit, so there is nothing to compare; two dev+<commit> builds carry
// commits, and different ones are skew.
func versionSkew(agentVersion, bridgeVersion string) bool {
	if agentVersion == "" || agentVersion == "dev" ||
		bridgeVersion == "" || bridgeVersion == "dev" {
		return false
	}
	return agentVersion != bridgeVersion
}

func (f *Fleet) liveRuntimeForSession(sessionID string) (*agentRuntime, error) {
	f.mu.Lock()
	agentID, ok := f.sessionAgent[sessionID]
	rt := f.runtimes[agentID]
	var spawnErr error
	if rt != nil {
		spawnErr = rt.spawnErr
	}
	f.mu.Unlock()
	if !ok || rt == nil {
		return nil, ErrUnknownSession
	}
	if spawnErr != nil {
		return nil, spawnErr
	}
	return rt, nil
}

// liveSessionRuntime resolves a session or agent id to a runtime that is
// already live, and never starts one. A caller that is disposing of an agent
// uses this rather than RuntimeForSession: a retirement must not bring a worker
// up just to throw it away, and must not race the recovery that was about to
// attempt it.
func (f *Fleet) liveSessionRuntime(id string) (*agentRuntime, error) {
	if rt, err := f.liveRuntimeForSession(id); err == nil {
		return rt, nil
	} else if !errors.Is(err, ErrUnknownSession) {
		return nil, err
	}
	return f.runtimeForAgent(id)
}

// lazyStartWait bounds how long a read route's lazy start waits for the agent's
// coordination entry, a slot, and the start itself. A caller that is only
// opening a transcript must answer rather than block on a busy agent.
const lazyStartWait = 30 * time.Second

// lazyStartRefusal is why RuntimeForSession must not start a persisted agent
// from a read route, or nil when it may.
//
// Two owners outrank a read: the operator's persisted pause, and start-up
// recovery. A paused record has no runtime on purpose, and a record recovery is
// waiting on, uncertain about, or driving right now belongs to that attempt —
// starting it here would run a worker behind its own lifecycle, and the start's
// failure path would then park the record recovery was about to restore.
func (f *Fleet) lazyStartRefusal(a Agent) error {
	if a.DesiredLifecycle == DesiredPaused {
		return fmt.Errorf("%w: agent %s is paused", ErrLifecycleNotApplicable, a.ID)
	}
	switch f.Recovery(a.ID) {
	case RecoveryWaiting, RecoveryRecovering, RecoveryUncertain:
		return fmt.Errorf("%w: agent %s is in start-up recovery", ErrAgentRecovering, a.ID)
	}
	return nil
}

func (f *Fleet) RuntimeForSession(id string) (*agentRuntime, error) {
	// Try as a session id first.
	if rt, err := f.liveRuntimeForSession(id); err == nil {
		return rt, nil
	} else if !errors.Is(err, ErrUnknownSession) {
		return nil, err
	}
	// Try as an agent id.
	if rt, err := f.runtimeForAgent(id); err == nil {
		return rt, nil
	}
	// Fall back to persisted agent.
	a, ok := f.ws.Agent(id)
	if !ok || a.Project == "" {
		return nil, ErrUnknownSession
	}
	// A factory worker runs when its item says so: Resume after a park,
	// ResumeFactoryWorkerFresh or reattachFactoryWorker after a restart. A
	// session read — the Studio opening its transcript — that started one here
	// would run a parked worker behind its item, and a start that failed would
	// retire it below. That retirement removed a parked implementer's checkout.
	if f.factoryControlsAgent(a) {
		return nil, fmt.Errorf("%w: factory worker %s is not running; its work item starts it", ErrFactoryConflict, a.ID)
	}
	if err := f.lazyStartRefusal(a); err != nil {
		return nil, err
	}
	// The lazy start is an owner of this agent's lifecycle: it serializes with
	// start-up recovery, an explicit Pause or Resume, and a retirement, so a
	// read route and one of those never drive one worker at once. The wait is
	// bounded, because a read must answer rather than block on a busy agent.
	startCtx, cancelStart := context.WithTimeout(context.Background(), lazyStartWait)
	defer cancelStart()
	release, err := f.beginLifecycle(startCtx, a.ID)
	if err != nil {
		return nil, err
	}
	defer release()
	// Re-read under the entry: another caller may have started this agent while
	// this one waited, and it may have been paused or retired since the record
	// above was read.
	if rt, err := f.runtimeForAgent(a.ID); err == nil {
		return rt, nil
	}
	cur, curOK := f.ws.Agent(a.ID)
	if !curOK || cur.Project == "" {
		return nil, ErrUnknownSession
	}
	a = cur
	if err := f.lazyStartRefusal(a); err != nil {
		return nil, err
	}
	// The agent was persisted but has no live runtime — start one.
	if err := f.slots.acquire(startCtx); err != nil {
		return nil, fmt.Errorf("wait for an agent slot: %w", err)
	}
	rt, err := f.startRuntime(startCtx, a)
	if err != nil {
		// A failed restoration is not a retirement: the Factory owns its own
		// worker lifecycles, and every other agent keeps its record, its
		// session and its checkout for the next attempt.
		if a.FactoryItemID != "" {
			f.stopAgent(a.ID) // removes the failed runtime and releases the slot
			if rt == nil {
				// A refused admission published no runtime for stopAgent to release
				// through, so the slot this attempt took is returned here.
				f.slots.release()
			}
		} else if rerr := f.abandonRecovery(a.ID); rerr != nil {
			return nil, fmt.Errorf("%w; runtime stop unconfirmed: %v", err, rerr)
		}
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := f.restoreSession(ctx, rt, a); err != nil {
		if a.FactoryItemID != "" {
			f.stopAgent(a.ID)
		} else if rerr := f.abandonRecovery(a.ID); rerr != nil {
			return nil, fmt.Errorf("%w; runtime stop unconfirmed: %v", err, rerr)
		}
		return nil, err
	}
	return rt, nil
}

// LogForSession is the log a session's events are read from: the one rule
// resolves it, so a terminal's client session streams from its project child
// and an agent's from its own runtime (P7 D2).
func (f *Fleet) LogForSession(id string) (*EventLog, error) {
	rs, err := f.ResolveSession(id)
	if err != nil {
		return nil, err
	}
	return rs.Log, nil
}

// requestRegistries is every registry an answer can land on, each once: the
// agents' runtimes and the project children's. A fleet agent that runs on its
// project's child shares that child's registry, and counting it twice would
// make one request look like two.
func (f *Fleet) requestRegistries() []*Registry {
	f.mu.Lock()
	rts := make([]*agentRuntime, 0, len(f.runtimes))
	for _, rt := range f.runtimes {
		rts = append(rts, rt)
	}
	f.mu.Unlock()
	seen := make(map[*Registry]bool)
	var out []*Registry
	add := func(reg *Registry) {
		if reg != nil && !seen[reg] {
			seen[reg] = true
			out = append(out, reg)
		}
	}
	for _, rt := range rts {
		add(rt.reg)
	}
	// A terminal's session lives on its project's child, not on an agent's
	// runtime, and the Studio answers it through the same route (P7 D2).
	for _, pc := range f.projectChildSnapshot() {
		pc.mu.Lock()
		reg := pc.reg
		pc.mu.Unlock()
		add(reg)
	}
	return out
}

// ResolvePermission answers the approval that sessionID's agent parked under
// id. The id alone is not unique across agents, so an empty sessionID (an old
// client) resolves only when exactly one parked approval anywhere has the id;
// several answer ErrSessionRequired rather than a guess.
func (f *Fleet) ResolvePermission(sessionID, id string, d Decision) error {
	var matches []parkedMatch
	for _, reg := range f.requestRegistries() {
		matches = append(matches, reg.permissionMatches(sessionID, id)...)
	}
	m, err := pickMatch("permission", id, matches)
	if err != nil {
		return err
	}
	return m.reg.resolvePermissionKey(m.key, d)
}

// ResolveQuestion answers a parked question the way ResolvePermission answers
// an approval.
func (f *Fleet) ResolveQuestion(sessionID, id string, a Answers) error {
	var matches []parkedMatch
	for _, reg := range f.requestRegistries() {
		matches = append(matches, reg.questionMatches(sessionID, id)...)
	}
	m, err := pickMatch("question", id, matches)
	if err != nil {
		return err
	}
	return m.reg.resolveQuestionKey(m.key, a)
}

func (f *Fleet) RegistryForSession(id string) (*Registry, error) {
	rt, err := f.RuntimeForSession(id)
	if err != nil {
		return nil, err
	}
	return rt.reg, nil
}

// SpawnOptions describes a new agent. Isolated puts it in a git worktree;
// Branch and BaseRef are forwarded to ACP's isolation object and may be
// empty, in which case marshal derives them.
//
// RepoID, URL and Ref select a remote source: a registered repo id, a
// raw URL (UI-only, read-only), and an optional git ref to check out.
type SpawnOptions struct {
	Name string
	Mode string
	// Auto is the requested Auto modifier for the starting tuple. Nil means
	// the spawn did not name one, which lets a lower layer supply it; an
	// explicit false is a real value and is sent as one.
	Auto *bool
	// Verify is the requested build-and-test grant beside the starting
	// tuple. Nil means the spawn did not name one; an explicit false is a
	// real value and is sent as one. It never changes the mode and never
	// grants editing.
	Verify   *bool
	Prompt   string
	Isolated bool
	// Planning starts a planning thread: the agent plans Prompt in Ask and
	// changes nothing until the person says so (external-agents plan 5).
	// Planning is recorded on the agent, and reported by Snapshot.
	Planning bool
	Branch   string
	BaseRef  string
	Profile  RuntimeProfile
	RepoID   string
	URL      string
	Ref      string
	Origin   string
	// Routing selects per-session model routing, forwarded verbatim as
	// session/new's routing parameter.
	Routing json.RawMessage
	// Subagents, when set, is the resolved child-settings snapshot the new
	// session binds, forwarded as session/new's subagentSettings. Only a
	// factory worker's spawn sets it, and its children are pinned to it: the
	// session refuses a child on any other model (design D7). Nil sends
	// nothing, so a spawn that resolved no snapshot keeps the runtime's own
	// defaults and its frame stays byte-for-byte what it always was.
	Subagents *FactorySubagentSettings
	// OCRWorker is the trusted control metadata a factory reviewer session
	// binds for the driver-only session/ocr_review call (factory OCR D2). Nil
	// sends nothing, so an ordinary spawn keeps the frame it always sent.
	OCRWorker *factoryOCRWorkerBinding
	// Workspace is a workspace reference (see ParseWSRef). Empty falls back
	// to the project's default, then to the profile and devcontainer.
	Workspace string
	// ID, when set, is the agent ID the spawn must use instead of minting
	// one. A first-send claim settles its agent ID before any side effect
	// (agent-first Studio, task 3), so a retry that finds a claim whose spawn
	// never completed resumes under the same identity rather than starting a
	// second agent.
	ID string
	// RequestID is the caller's first-send key this spawn is resolving. It is
	// recorded on the agent so the request can be resolved from the agent
	// record itself. Empty for every spawn that named none.
	RequestID string
	// CoordinatorTaskID and CoordinatorAssignmentID bind the agent to the
	// coordinated assignment that dispatched it (agent-first Studio, task 6).
	// They are persisted on the agent so a dispatch whose response was lost, or
	// one that resumes after a restart, is reconciled from the worker's own
	// record rather than by spawning a second one. Both empty for every spawn no
	// coordinated task asked for.
	CoordinatorTaskID       string
	CoordinatorAssignmentID string
	// Agent and AgentTitle name the external agent this start runs on, and
	// the title it had when the start was checked (docs/external-agents).
	// A person's own start sets them: POST /api/agents, after it has resolved
	// the request's choice over the project's default and refused what cannot
	// run. A factory implementer whose approved route names an agent sets them
	// too, after the same check; no project default ever does. Every other
	// spawn — a recipe, an intake submission, a run, a reviewer, a coordinated
	// assignment — leaves both empty and runs on Marshal's own agent, whatever
	// the project's default says, because an automation is not a person
	// choosing where its work happens.
	Agent      string
	AgentTitle string
	// AgentOptions is the first choice of the external agent's options (option
	// id to value). Read only when Agent names one.
	AgentOptions map[string]string
	// AgentProject is the project root an external agent's session works for
	// when its working directory is a checkout of it: the session may run the
	// agent when that project may. Read only when Agent names one.
	AgentProject string
	// NoSlotWait claims the concurrency slot without waiting for one, and
	// refuses with ErrFactoryNoSlot when every slot is taken. Only the
	// factory sets it: a scheduling pass has nobody to wait for, because the
	// workers it started in the same pass are idle until it sends their
	// prompts. Every other spawn waits as it always has.
	NoSlotWait bool
}

// gitSource is the resolved remote source for a spawn, or a local path.
type gitSource struct {
	kind     string // "local" | "git"
	ref      string // repo id, or the raw URL
	url      string
	gitRef   string
	credRef  string
	readOnly bool
}

// resolveSource decides what a spawn works on. A local path is the
// default; a registered repo (RepoID) or raw URL (URL, UI-only) selects
// a git remote. An unregistered or policy-rejected source returns
// ErrUnregisteredRepo.
func (f *Fleet) resolveSource(opts SpawnOptions, origin string) (gitSource, error) {
	switch {
	case opts.RepoID != "":
		r, ok := f.ws.Repo(opts.RepoID)
		if !ok {
			return gitSource{}, fmt.Errorf("%w: %s", ErrUnregisteredRepo, opts.RepoID)
		}
		ref := opts.Ref
		if ref == "" {
			ref = r.Branch
		}
		return gitSource{kind: "git", ref: opts.RepoID, url: r.URL,
			gitRef: ref, credRef: r.CredRef}, nil

	case opts.URL != "":
		if origin != OriginUI {
			return gitSource{}, fmt.Errorf("%w: %s spawns must name a registered repo",
				ErrUnregisteredRepo, origin)
		}
		return gitSource{kind: "git", ref: opts.URL, url: opts.URL,
			gitRef: opts.Ref, readOnly: true}, nil

	default:
		return gitSource{kind: "local"}, nil
	}
}

func (f *Fleet) Spawn(ctx context.Context, root string, opts SpawnOptions) (string, error) {
	return f.spawn(ctx, root, opts, nil)
}

// spawnRequestDigest is the canonical identity of one first-send payload.
//
// Two requests that name the same ID and the same payload are the same ask,
// whatever order their routing keys arrived in; a different payload under one
// ID is a conflict, because the ID would then mean two things.
func spawnRequestDigest(root string, opts SpawnOptions) string {
	payload, err := json.Marshal(struct {
		Project      string            `json:"project"`
		Name         string            `json:"name,omitempty"`
		Mode         string            `json:"mode,omitempty"`
		Auto         *bool             `json:"auto,omitempty"`
		Verify       *bool             `json:"verify,omitempty"`
		Prompt       string            `json:"prompt,omitempty"`
		Planning     bool              `json:"planning,omitempty"`
		Isolated     bool              `json:"isolated,omitempty"`
		Branch       string            `json:"branch,omitempty"`
		BaseRef      string            `json:"baseRef,omitempty"`
		Routing      json.RawMessage   `json:"routing,omitempty"`
		Workspace    string            `json:"workspace,omitempty"`
		Agent        string            `json:"agent,omitempty"`
		AgentOptions map[string]string `json:"agentOptions,omitempty"`
	}{root, opts.Name, opts.Mode, opts.Auto, opts.Verify, opts.Prompt, opts.Planning, opts.Isolated, opts.Branch, opts.BaseRef, opts.Routing, opts.Workspace, opts.Agent, opts.AgentOptions})
	if err != nil {
		return ""
	}
	if canonical, cerr := factoryCanonical(payload); cerr == nil {
		payload = canonical
	}
	return factoryDigest(payload)
}

// SpawnClaimed starts the agent one first-send request resolves to, at most
// once (agent-first Studio, task 3).
//
// The request is claimed durably, under its caller/project scope, before the
// spawn has any side effect; the claim settles the agent ID. A retry therefore
// finds the agent the original request started — across a lost answer, a
// second press, and a daemon restart — and a spawn that died before recording
// its agent resumes under the same identity. The same ID with a different
// payload is ErrSpawnRequestConflict, and a request with no ID takes the path
// every caller had before: it spawns.
//
// The second result is whether the first prompt still has to be dispatched to
// the agent. It is true for the request that started (or resumed) the agent
// and for one that resolves an agent whose first turn never went out; it is
// false for a replay of a request that already delivered. The claim records
// the dispatch before it happens, so a retry cannot send the same first
// message twice.
//
// The claim, the check for the agent it names and the spawn are one serialized
// step per claim key: a second caller of the same request waits for the first
// to finish — the first is often still spawning, so both would otherwise find
// no agent yet and spawn the claimed identity a second time beside it — and
// then finds the agent it started.
func (f *Fleet) SpawnClaimed(ctx context.Context, root string, opts SpawnOptions, requestID string) (string, bool, error) {
	if requestID == "" {
		id, err := f.spawn(ctx, root, opts, nil)
		return id, id != "" && opts.Prompt != "", err
	}
	origin := opts.Origin
	if origin == "" {
		origin = OriginUI
	}
	scope := spawnRequestScope(origin, root)
	digest := spawnRequestDigest(root, opts)
	// The serialized step: nothing a second caller could race is touched
	// before this lock is held.
	release := f.lockSpawnClaim(scope, requestID)
	defer release()
	claim, created, err := f.ws.ClaimSpawnRequest(scope, requestID, digest, newAgentID())
	if err != nil {
		return "", false, err
	}
	opts.ID, opts.RequestID = claim.AgentID, requestID
	if !created {
		if _, ok := f.ws.Agent(claim.AgentID); ok {
			if claim.Prompted {
				// The whole request already ran: the caller binds its thread.
				return claim.AgentID, false, nil
			}
			// The agent exists but its first turn never went out, which is
			// what a daemon that died between the spawn and the dispatch
			// leaves. Deliver it now, once.
			if merr := f.ws.MarkSpawnClaimPrompted(scope, requestID); merr != nil {
				return "", false, merr
			}
			return claim.AgentID, opts.Prompt != "", nil
		}
		// The claim's agent is not recorded: the earlier attempt died before
		// (or while) writing it. Resume under the identity the claim fixed,
		// so even a partially created spawn yields one agent.
	}
	id, spawnErr := f.spawn(ctx, root, opts, nil)
	if id == "" {
		// A definite rejection: nothing was started, so the ID is free again
		// and the caller may edit the draft and retry.
		_ = f.ws.ReleaseSpawnClaim(scope, requestID)
		return "", false, spawnErr
	}
	if merr := f.ws.MarkSpawnClaimPrompted(scope, requestID); merr != nil {
		return id, false, fmt.Errorf("agent created but recording its request failed: %w", merr)
	}
	return id, opts.Prompt != "", spawnErr
}

// lockSpawnClaim returns the release of one first-send claim's lock, creating
// it on first ask. Entries are kept for the process lifetime: the claims are
// a bounded, durable set — one per request id that ever resolved to an agent
// — and dropping a lock a waiter still holds would let a second spawn of a
// claimed identity run beside the first.
func (f *Fleet) lockSpawnClaim(scope, requestID string) func() {
	key := spawnClaimKey(scope, requestID)
	f.claimMu.Lock()
	lock, ok := f.spawnClaimLocks[key]
	if !ok {
		lock = &sync.Mutex{}
		f.spawnClaimLocks[key] = lock
	}
	f.claimMu.Unlock()
	lock.Lock()
	return lock.Unlock
}

type factorySpawnTag struct {
	itemID, role, effectID string
	native                 bool
	branch                 string
	// origin is the home's instance identity, when another daemon's factory
	// runs this worker on this host.
	origin string
}

// agentTitleOrName names the agent a stored spawn runs on. A resumed spawn
// (a replay that had to start the agent again) carries no title, and the name
// is still what a fleet row and a thread header can show.
func agentTitleOrName(title, name string) string {
	if title != "" {
		return title
	}
	return name
}

func (f *Fleet) spawn(ctx context.Context, root string, opts SpawnOptions, tag *factorySpawnTag) (string, error) {
	// The daily cap gates every way an agent can start: the UI, an issue,
	// an approved intake submission and MCP all come through here. There is
	// no agent yet, so only the daily cap can apply.
	if err := f.budgetGate(""); err != nil {
		return "", err
	}
	origin := opts.Origin
	if origin == "" {
		origin = OriginUI
	}
	// Canonicalize the requested starting tuple before any resource is
	// acquired: an unreadable spelling must fail the request rather than
	// leave a half-configured agent behind.
	mode, auto, _, merr := canonicalModeTuple(opts.Mode, opts.Auto)
	if merr != nil {
		return "", fmt.Errorf("bridge: %w", merr)
	}
	opts.Mode, opts.Auto = mode, auto
	src, err := f.resolveSource(opts, origin)
	if err != nil {
		return "", err
	}

	// A first-send claim settled the agent's identity before this spawn, so a
	// resumption after a crash reuses it rather than minting a second one.
	agentID := opts.ID
	if agentID == "" {
		agentID = newAgentID()
	}
	a := Agent{
		ID:             agentID,
		Name:           opts.Name,
		Mode:           opts.Mode,
		Prompt:         opts.Prompt,
		Planning:       opts.Planning,
		CreatedAt:      time.Now().UTC(),
		OwnerID:        DefaultOwnerID,
		Origin:         origin,
		SpawnRequestID: opts.RequestID,
		// The assignment identity is written with the agent itself: a dispatch
		// that lost this response, or one that resumes after a restart, finds
		// its worker here instead of starting a second one.
		CoordinatorTaskID:       opts.CoordinatorTaskID,
		CoordinatorAssignmentID: opts.CoordinatorAssignmentID,
		// The agent this session runs on, and the title its entry had when the
		// start was checked: the fleet and a listing name it from here, so the
		// record keeps what the entry may no longer say.
		ExternalAgent:      opts.Agent,
		ExternalAgentTitle: agentTitleOrName(opts.AgentTitle, opts.Agent),
	}
	if tag != nil {
		a.FactoryItemID, a.FactoryRole, a.FactorySpawnEffectID = tag.itemID, tag.role, tag.effectID
		a.FactoryOrigin = tag.origin
	}
	a.SourceKind = src.kind
	a.SourceRef = src.ref
	a.ReadOnly = src.readOnly
	// The trusted OCR worker binding is persisted with the agent so a
	// restored, resumed or freshly recovered reviewer re-establishes it on
	// its agent host (factory OCR D2).
	a.OCRWorker = cloneOCRWorker(opts.OCRWorker)

	t0 := time.Now()

	// A workspace (explicit, or the project's default) replaces the
	// profile's image and caps, and adds mounts, policy and a setup step.
	// It must be built: running an agent on a stale or missing image is
	// worse than refusing. A Studio reference resolves now, before any
	// state exists; a repo reference needs the checkout and resolves once
	// workDir is known.
	wsRefText := opts.Workspace
	if wsRefText == "" && (tag == nil || !tag.native) {
		wsRefText = f.ws.ProjectSettingsFor(root).Workspace
	}
	var wsRef WSRef
	var wsRes *Resolved
	var wsImage string
	resolveWorkspace := func(templateRoot, trustRoot string) error {
		res, err := f.ResolveWorkspaceIn(ctx, wsRef, templateRoot, trustRoot)
		if err != nil {
			return err
		}
		// A workspace policy that names a mode the ask/act model cannot read
		// must fail the spawn, not be forwarded verbatim as a starting grant.
		if _, _, _, perr := canonicalModeTuple(res.Doc.Policy.Mode, res.Doc.Policy.Auto); perr != nil {
			return fmt.Errorf("workspace %s: %w", res.Name, perr)
		}
		img, err := f.builtImage(res)
		if err == nil && f.repoOverlayAddsImageLayers(ctx, res) {
			err = fmt.Errorf("%w: repo:%s adds toolchains or packages, which are image layers; add them to %s and rebuild", ErrWorkspaceNotBuilt, res.Name, res.ImageName)
		}
		if err != nil {
			return err
		}
		wsRes, wsImage = &res, img
		return nil
	}
	if wsRefText != "" {
		var err error
		if wsRef, err = ParseWSRef(wsRefText); err != nil {
			return "", err
		}
		if wsRef.Source == "studio" {
			if err := resolveWorkspace("", ""); err != nil {
				return "", err
			}
		}
	}
	// A git-sourced spawn on a Studio workspace takes a warm container
	// when the template keeps a pool and one is idle.
	var pooled *poolEntry

	// The workspace directory is the local path for local spawns, or a
	// freshly prepared git working tree for remote sources.
	workDir := root
	if src.kind == "git" {
		if f.git == nil {
			return "", fmt.Errorf("bridge: git is required for remote sources but was not found at startup")
		}
		cred, err := f.creds.Resolve(ctx, DefaultOwnerID, src.credRef)
		if err != nil {
			return "", fmt.Errorf("resolve credential for %s: %w", src.ref, err)
		}
		// Fast-path pre-check: ask the forge for the repo size and refuse
		// before spending bandwidth on a repo the clone cap would reject
		// anyway. This is not the control — the clone monitor below is —
		// so a failed forge lookup (no forge, no PAT, API error) degrades
		// to proceeding with the clone, which has its own monitor.
		if f.limits.MaxCloneMB > 0 {
			if repo, ok := f.ws.Repo(src.ref); ok {
				cap := f.limits.MaxCloneMB << 20
				if forge, fcred, ferr := f.forgeFor(ctx, repo); ferr == nil {
					if size, serr := forge.RepoSize(ctx, repo, fcred); serr == nil && size > cap {
						return "", fmt.Errorf("repo %s is %d MB, over the %d MB clone cap",
							repo.ID, size>>20, f.limits.MaxCloneMB)
					}
				}
			}
		}
		// Register the spawn as in-flight before anything touches the
		// state directory. The mirror is derived exactly as Prune
		// derives it from a persisted record, so it is protected from
		// the first byte of EnsureMirrorCapped and the working tree
		// from PrepareTree onward — the whole span in which state
		// exists that no record yet explains. One defer clears the
		// marker on every exit from Spawn, panic included.
		f.beginProvisioning(a.ID, f.mirrorDirForSource(src.ref))
		defer f.endProvisioning(a.ID)
		mirror, err := f.git.EnsureMirrorCapped(ctx, f.stateDir, src.url, cred, f.limits.MaxCloneMB<<20)
		if err != nil {
			return "", err
		}
		// A raw-URL spawn may name no ref. Fall back to the mirror's HEAD
		// so TargetBranch (the base for S2b's patch export) is never
		// empty, and record the ref actually used.
		if src.gitRef == "" {
			head, err := f.git.mirrorHead(mirror)
			if err != nil {
				return "", err
			}
			src.gitRef = head
		}
		a.TargetBranch = src.gitRef
		if tag == nil && wsRes != nil && wsRes.Source == "studio" {
			if e, ok := f.pools.take(wsRes.ImageName, wsRes.ImageVersion); ok {
				pooled = &e
			}
		}
		if pooled != nil {
			workDir, err = f.git.PrepareTreeIn(filepath.Join(f.stateDir, pooled.workSubpath), mirror, src.url, src.gitRef)
			if err != nil {
				f.pools.discard(*pooled)
				f.pools.fillAsync(pooled.name, pooled.version)
				return "", err
			}
			a.ContainerName, a.WorkSubpath, a.SocketSubpath = pooled.container, pooled.workSubpath, pooled.socketSubpath
			f.pools.fillAsync(pooled.name, pooled.version)
		} else {
			workDir, err = f.git.PrepareTree(f.stateDir, a.ID, mirror, src.url, src.gitRef)
			if err != nil {
				return "", err
			}
			if tag != nil && tag.branch != "" {
				if err := f.git.attachFactoryBranch(ctx, workDir, tag.branch, src.gitRef); err != nil {
					_ = f.git.RemoveTree(f.stateDir, a.ID)
					return "", err
				}
			}
		}
	} else {
		if err := f.ws.AddProject(root); err != nil {
			return "", err
		}
	}
	a.Project = workDir

	cleanTree := func() {
		if pooled != nil {
			f.pools.discard(*pooled)
			return
		}
		if src.kind == "git" && f.git != nil {
			_ = f.git.RemoveTree(f.stateDir, a.ID)
		}
	}
	if wsRefText != "" && wsRes == nil {
		trustRoot := workDir
		if src.kind == "git" {
			trustRoot = f.ws.ProjectRootByRepo(src.ref)
		}
		if err := resolveWorkspace(workDir, trustRoot); err != nil {
			cleanTree()
			return "", err
		}
	}

	// Resolve the runtime profile now that workDir is known, so a
	// git-sourced repo with a .devcontainer/devcontainer.json is
	// honoured. For local spawns workDir == root.
	profile, _ := ResolveProfile(workDir, opts.Profile, f.buildVersion)
	a.Profile = profile
	if wsRes != nil {
		a.Workspace = &AgentWorkspace{Name: wsRes.Name, Version: wsRes.Version, Source: contract.WorkspaceSource(wsRes.Source), Timeout: wsRes.Doc.Resources.Timeout}
		a.Profile.Image = wsImage
		applyResources(&a.Profile, wsRes.Doc.Resources)
	}

	// Enforce the disk budget before acquiring a slot: refusing a new
	// spawn is the control, not stopping an existing agent.
	if err := f.enforceDisk(); err != nil {
		cleanTree()
		return "", err
	}

	// A workspace's mounts and environment are rendered once here, held
	// for the container config, and used for the one-shot setup step.
	if wsRes != nil {
		_, rtName, ok := f.runtimeInfo()
		if !ok {
			cleanTree()
			return "", f.needsRuntime()
		}
		ex, err := f.buildWorkspaceExtras(ctx, a, wsRes.Doc, wsRes.ImageName)
		if err != nil {
			cleanTree()
			return "", err
		}
		f.wsMu.Lock()
		f.wsExtras[a.ID] = ex
		f.wsMu.Unlock()
		defer func() {
			f.wsMu.Lock()
			delete(f.wsExtras, a.ID)
			f.wsMu.Unlock()
		}()
		if run := wsRes.Doc.Setup.Run; run != "" {
			rtPath, _, _ := f.runtimeInfo()
			// The setup container reaches the network under the workspace's own
			// policy, through the same proxy wiring the agent will get: a setup
			// script that installs packages must not be the one unrestricted
			// step in an otherwise restricted workspace.
			setupWiring, setupCleanup, _, werr := f.egressSetupWiring(ctx, a)
			if werr != nil {
				cleanTree()
				return "", werr
			}
			cfg, err := f.containerConfigWith(a, rtPath, rtName, setupWiring)
			if err == nil {
				err = f.runWorkspaceSetup(ctx, cfg, run)
			}
			setupCleanup()
			if err != nil {
				cleanTree()
				return "", err
			}
		}
	}

	// Bound the wait for a slot. Agents beyond the limit wait rather than
	// being rejected, but an HTTP caller has no deadline of its own, so
	// an unbounded wait here is indistinguishable from a hung bridge.
	// A factory spawn does not wait at all: the pass that dispatches it is the
	// only thing that could give a slot back, and it is stopped here while it
	// waits (ErrFactoryNoSlot).
	if opts.NoSlotWait {
		if !f.slots.tryAcquire() {
			cleanTree()
			return "", fmt.Errorf("%w: all %d are in use", ErrFactoryNoSlot, f.slots.limit)
		}
	} else {
		slotWait := f.slotWait
		if slotWait <= 0 {
			slotWait = spawnSlotTimeout
		}
		slotCtx, cancelSlot := context.WithTimeout(ctx, slotWait)
		defer cancelSlot()
		if err := f.slots.acquire(slotCtx); err != nil {
			cleanTree()
			return "", fmt.Errorf("%w: all %d are in use after %s: %v", ErrNoAgentSlot, f.slots.limit, slotWait, err)
		}
	}
	if tag != nil {
		// Persist ownership before any runtime can begin work.
		if err := f.ws.PutAgent(a); err != nil {
			f.slots.release()
			cleanTree()
			return "", fmt.Errorf("persist factory worker: %w", err)
		}
	}

	rt, err := f.startRuntime(ctx, a)
	if err != nil {
		// startRuntime stores the failed runtime in f.runtimes so
		// ProjectStatus can report the error. For local spawns we
		// preserve that behaviour (release the slot, leave the
		// runtime). For git spawns the tree must be cleaned up, and
		// the failed runtime is not worth keeping.
		if src.kind == "git" {
			f.stopAgent(a.ID)
			if rt == nil {
				// A refused admission published no runtime for stopAgent to release
				// through, so the slot this spawn took is returned here.
				f.slots.release()
			}
		} else {
			f.slots.release()
		}
		return "", err
	}

	// A cold project (not running when the bridge started) is reconciled the
	// first time it is used, so its orphan worktrees are reported even though
	// startup reconciliation never saw it.
	f.reconcileOnce(ctx, workDir)

	// Translate the bridge-view workspace root into the agent's view
	// before sending it as cwd. The agent sees /work, not the bridge's
	// host path; sending the bridge's path produces "invalid params"
	// because the agent's trusted-roots validation rejects it.
	agentCwd, aerr := rt.agentPath(workDir)
	if aerr != nil {
		f.stopAgent(a.ID)
		return "", fmt.Errorf("resolve cwd for agent %s: %w", a.ID, aerr)
	}
	params := map[string]any{"cwd": agentCwd, "mcpServers": []any{}, "name": opts.Name}
	// A git-sourced agent already works in a throwaway checkout of the
	// mirror at the target ref, so isolation would add nothing. It would
	// also fail: the checkout is at a raw ref, which is a detached HEAD,
	// and the agent refuses to isolate one because there is no branch to
	// merge back into. The exit path pushes from a.Project, so the
	// session's active root must stay the tree itself.
	if opts.Isolated && src.kind != "git" {
		iso := map[string]any{}
		if opts.Branch != "" {
			iso["branch"] = opts.Branch
		}
		if opts.BaseRef != "" {
			iso["baseRef"] = opts.BaseRef
		}
		params["isolation"] = iso
	}
	// An external agent runs the session's turns on its own program, which the
	// child must be able to start; a child that does not advertise the
	// capability would silently run Marshal's own agent instead of the one the
	// person chose, so the spawn is refused before the session exists.
	if opts.Agent != "" && !rt.caps["externalAgents"] {
		f.stopAgent(a.ID)
		return "", ErrSpawnAgent{Code: contract.SpawnAgentUnsupported,
			Message: "This daemon's marshal cannot run external agents yet."}
	}
	// Routing is Marshal's own model selection, and an external agent answers
	// with its own model: sending one would be an instruction nothing reads.
	if len(opts.Routing) > 0 && string(opts.Routing) != "null" && opts.Agent == "" {
		params["routing"] = opts.Routing
	}
	if opts.Agent != "" {
		params["externalAgent"] = opts.Agent
		if len(opts.AgentOptions) > 0 {
			params["externalAgentOptions"] = opts.AgentOptions
		}
		if opts.AgentProject != "" {
			// Record which project this checkout was cut for before the session
			// asks to run on its permission: internal/app honors the claim only
			// for the pairing written here.
			if err := recordAgentProject(f.stateDir, a.ID, workDir, opts.AgentProject); err != nil {
				f.stopAgent(a.ID)
				return "", err
			}
			params["externalAgentProject"] = opts.AgentProject
		}
	}
	// The resolved child-settings snapshot, when the caller has one, binds to
	// this session alone. Sending nothing is not the same as sending zeros:
	// an absent key is what every spawn sent before this field existed.
	if opts.Subagents != nil {
		params["subagentSettings"] = pinFactorySessionSubagents(*opts.Subagents)
	}
	if opts.OCRWorker != nil {
		params["ocrWorker"] = map[string]any{
			"project": opts.OCRWorker.Project,
			"worker":  opts.OCRWorker.Worker,
		}
	}
	// One combined starting policy goes to session/new. The requested tuple
	// (which the caller already merged over the project's defaults) wins over
	// the workspace's: a requested mode replaces the pair rather than
	// inheriting Auto from a lower layer, exactly as a mode patch resets Auto.
	startMode, startAuto := opts.Mode, opts.Auto
	if startMode == "" && wsRes != nil {
		startMode = wsRes.Doc.Policy.Mode
		if startAuto == nil {
			startAuto = wsRes.Doc.Policy.Auto
		}
	}
	// The merged pair is validated and canonicalized once, before it is sent
	// as the session's single starting policy. A combination the ask/act model
	// cannot represent fails the spawn rather than being sent half-applied.
	if startMode != "" || startAuto != nil {
		m, a2, _, cerr := canonicalModeTuple(startMode, startAuto)
		if cerr != nil {
			f.stopAgent(a.ID)
			return "", fmt.Errorf("bridge: starting policy: %w", cerr)
		}
		startMode, startAuto = m, a2
	}
	policy := map[string]any{}
	if startMode != "" {
		policy["mode"] = startMode
	}
	if startAuto != nil {
		policy["auto"] = *startAuto
	}
	// Verify travels beside the tuple as Auto does, with one difference: no
	// lower layer supplies it. Auto has the workspace policy to inherit from,
	// while verify has only the request that names it, so an absent value is
	// simply off and an explicit false is a real request rather than omission.
	if opts.Verify != nil {
		policy["verify"] = *opts.Verify
	}
	if wsRes != nil && len(wsRes.Doc.Policy.Allow) > 0 {
		policy["allow"] = wsRes.Doc.Policy.Allow
	}
	if len(policy) > 0 {
		params["policy"] = policy
	}
	raw, err := rt.child.Request(ctx, "session/new", params)
	if err != nil {
		f.stopAgent(a.ID)
		return "", err
	}
	var out struct {
		SessionID string `json:"sessionId"`
		Workspace *struct {
			ActiveRoot   string `json:"activeRoot"`
			Branch       string `json:"branch"`
			BaseSHA      string `json:"baseSha"`
			TargetBranch string `json:"targetBranch"`
		} `json:"workspace"`
		// The agent reports the full tuple it committed for the new session.
		Mode           string `json:"mode"`
		Auto           *bool  `json:"auto"`
		SystemAccess   bool   `json:"system_access"`
		AccessRevision uint64 `json:"access_revision"`
	}
	if uerr := json.Unmarshal(raw, &out); uerr != nil || out.SessionID == "" {
		f.stopAgent(a.ID)
		return "", fmt.Errorf("bridge: decode session/new result: %v", uerr)
	}

	f.mu.Lock()
	rt.sessionID = out.SessionID
	f.sessionAgent[out.SessionID] = a.ID
	f.mu.Unlock()
	if wsRes != nil && wsRes.ImageName != "" {
		f.pools.recordStart(wsRes.ImageName, pooled != nil, time.Since(t0))
	}

	// Persist the session id with the agent record so a later reattach
	// can restore the mapping. Must be set before the copy below.
	a.SessionID = out.SessionID

	// TrackFleet, not track: on a child of the agent's own the flag changes
	// nothing, and on a project child it is what tells the fleet's session
	// from a client's (P4 D10 decision 1).
	rt.reg.TrackFleet(out.SessionID, agentCwd)
	rt.reg.setOCRWorker(out.SessionID, a.OCRWorker)
	rt.reg.setPolicy(out.SessionID, f.factoryRestorePolicy(a))
	// The agent reports this session's runs from other connections from here
	// on (P5 F5, plan 4c). An older agent without the method is left as it
	// was: following never fails a spawn.
	f.followAgentSession(ctx, rt, out.SessionID)
	agent := a // copy the resolved agent
	if out.Workspace != nil {
		agent.Isolated = true
		agent.Branch = out.Workspace.Branch
		agent.TargetBranch = out.Workspace.TargetBranch
		// Where the worktree is and what it started from are the agent's own
		// report, so the root is translated into the bridge's view: a
		// container names its workspace at /work, and a path outside it is
		// answered unchanged. tree() is what refuses the latter.
		if out.Workspace.ActiveRoot != "" {
			root, rerr := rt.bridgePath(out.Workspace.ActiveRoot)
			if rerr != nil {
				f.stopAgent(a.ID)
				return "", fmt.Errorf("bridge: resolve agent %s worktree: %w", a.ID, rerr)
			}
			agent.Root = root
		}
		agent.BaseSHA = out.Workspace.BaseSHA
	}
	// Record the tuple the agent actually committed. The bridge sends one
	// combined policy with session/new and never follows it with an implicit
	// set_mode, so the agent's answer is the only authoritative source; a
	// response that omits it falls back to what was requested. Only starting
	// metadata is stored — System and the access revision are live grants and
	// are never persisted here.
	agent.Mode, agent.Auto = startMode, startAuto
	if out.Mode != "" {
		agent.Mode, agent.Auto = out.Mode, out.Auto
	}
	if err := f.ws.PutAgent(agent); err != nil {
		// The runtime, the concurrency slot and the workspace this spawn took
		// belong to a record that was never written, so nothing else would ever
		// release them: the agent would run on with no one to answer to.
		f.stopAgent(a.ID)
		return a.ID, fmt.Errorf("agent created but recording it failed: %w", err)
	}
	f.auditf(AuditEvent{Event: AuditSpawn, OwnerID: a.OwnerID, AgentID: a.ID, Origin: origin})
	return a.ID, nil
}

// Diff, Merge and Discard are thin ACP pass-throughs. The bridge holds no
// git knowledge; every operation happens inside marshal.
// sessionIDFor returns the ACP session id for a live runtime, reading
// under f.mu so it is safe to call concurrently with Spawn or
// restoreSession mutating the field.
func (f *Fleet) sessionIDFor(rt *agentRuntime) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return rt.sessionID
}

func (f *Fleet) Diff(ctx context.Context, id, path string) (json.RawMessage, error) {
	rt, err := f.RuntimeForSession(id)
	if err != nil {
		return nil, err
	}
	params := map[string]any{"sessionId": f.sessionIDFor(rt)}
	if path != "" {
		params["path"] = path
	}
	// A git-sourced agent works in a plain checkout, not a worktree, so its
	// session records no diff base. The bridge does: it checked the tree out
	// at the agent's target ref — the same base patch export uses — so name
	// it here. Without it there is nothing to diff against.
	if a, ok := f.ws.Agent(id); ok && a.SourceKind == "git" && a.TargetBranch != "" {
		params["base"] = a.TargetBranch
	}
	return rt.child.Request(ctx, "session/diff", params)
}

func (f *Fleet) Merge(ctx context.Context, id, commitMessage string) (json.RawMessage, error) {
	if err := f.checkFactoryActionContext(ctx, id, "merge"); err != nil {
		return nil, err
	}
	rt, err := f.RuntimeForSession(id)
	if err != nil {
		return nil, err
	}
	a, ok := f.ws.Agent(id)
	if !ok || a.TargetBranch == "" {
		return nil, fmt.Errorf("bridge: agent %s has no recorded merge target", id)
	}
	params := map[string]any{"sessionId": f.sessionIDFor(rt), "targetBranch": a.TargetBranch}
	if commitMessage != "" {
		params["commitMessage"] = commitMessage
	}
	out, err := rt.child.Request(ctx, "session/merge", params)
	if err != nil {
		return nil, err
	}
	// A successful merge returns the session to the project root and removes
	// the worktree/branch. Clear the agent's persisted isolation state so
	// /api/agents stops reporting it as isolated. A refusal (dirty, conflicts,
	// target moved) leaves the agent isolated, so only clear on merged==true.
	var res struct {
		Merged bool `json:"merged"`
	}
	if jerr := json.Unmarshal(out, &res); jerr == nil && res.Merged {
		if a, ok := f.ws.Agent(id); ok {
			a.Isolated, a.Branch, a.TargetBranch = false, "", ""
			a.Root, a.BaseSHA = "", ""
			if perr := f.ws.PutAgent(a); perr != nil {
				return nil, fmt.Errorf("agent merged but recording it failed: %w", perr)
			}
		}
	}
	return out, nil
}

func (f *Fleet) Discard(ctx context.Context, id string) error {
	if err := f.checkFactoryActionContext(ctx, id, "discard"); err != nil {
		return err
	}
	// A retirement is the operator's explicit disposal, so it serializes with
	// the start-up recovery of the same agent: a retire racing a queued restore
	// either wins before the attempt starts or waits for it to settle, and never
	// lets the two drive one worker at once.
	release, err := f.beginLifecycle(ctx, id)
	if err != nil {
		return err
	}
	defer release()
	f.dequeueRecovery(id)
	f.setRecovery(id, RecoveryNone)

	// Only a runtime that is already live is asked to discard its work. A
	// record waiting for a slot — or one whose start failed — has nothing
	// running, so it is retired as the record and checkout it is rather than
	// started for the privilege of being thrown away. That is also what makes a
	// retire racing a queued restore safe: the retire wins, and recovery never
	// brings the agent up behind it.
	rt, err := f.liveSessionRuntime(id)
	if err != nil {
		// The runtime could not be resolved: the session is gone, or
		// reattaching to it failed. Discard is the operator's "throw this
		// work away", so retire the record anyway rather than leaving an
		// agent that can never be removed — and, with it, a concurrency
		// slot that is never released.
		if _, ok := f.ws.Agent(id); ok {
			f.stopAgent(id)
			return f.ws.RemoveAgent(id)
		}
		return err
	}
	// A git-sourced agent's whole workspace is the throwaway checkout the
	// bridge made for it, not a worktree on a branch, so session/discard has
	// nothing to remove and refuses it. Retiring the agent removes the
	// checkout and drops the record, which is what discarding its work means
	// here. Its target ref is on the forge, so nothing is lost.
	if a, ok := f.ws.Agent(id); ok && a.SourceKind == "git" {
		f.stopAgent(id)
		return f.ws.RemoveAgent(a.ID)
	}
	if _, rerr := rt.child.Request(ctx, "session/discard", map[string]any{"sessionId": f.sessionIDFor(rt)}); rerr != nil {
		// The child can refuse for reasons that do not mean the agent
		// should survive: the session is gone (a bridge restart, or a
		// session closed out from under it) or it is no longer isolated
		// (it was merged, or the worktree was already removed). Discard
		// is the operator's "throw this work away", so retire the agent
		// anyway.
		//
		// Leaving the record behind is not harmless: releaseAgent is the
		// only caller of slots.release, so an agent that cannot be
		// retired leaks its concurrency slot. Enough of them fill the
		// pool and Spawn blocks forever waiting for a slot that will
		// never come.
		f.stopAgent(id)
		return f.ws.RemoveAgent(id)
	}
	a, ok := f.ws.Agent(id)
	if ok {
		a.Isolated, a.Branch, a.TargetBranch = false, "", ""
		a.Root, a.BaseSHA = "", ""
		return f.ws.PutAgent(a)
	}
	return nil
}

func (f *Fleet) ProjectStatus() []ProjectStatus {
	roots := f.ws.Projects()
	f.mu.Lock()
	runtimeErrors := make(map[string]error, len(f.runtimes))
	for _, rt := range f.runtimes {
		if rt.spawnErr != nil {
			runtimeErrors[rt.root] = rt.spawnErr
		}
	}
	// A worktree reconciliation can replace these lists while a Studio read is
	// building its response. Copy the map and each slice under the same lock as
	// the runtime errors, then read only the copy after unlocking.
	orphans := make(map[string][]string, len(f.orphans))
	for root, list := range f.orphans {
		orphans[root] = append([]string(nil), list...)
	}
	f.mu.Unlock()
	seen := make(map[string]bool)
	out := make([]ProjectStatus, 0, len(roots)+len(runtimeErrors))
	add := func(root string) {
		// A root that is not a git checkout is not a project Marshal can run,
		// so it is never offered — the composer must not list a target every
		// spawn refuses. Older workspaces still carry such roots (a TUI
		// session attached from a plain directory registered one), and they
		// drop out of the list here rather than earning an unusable entry.
		if seen[root] || !isGitProjectRoot(root) {
			return
		}
		seen[root] = true
		st := ProjectStatus{
			Root: root, Available: true, Trust: contract.TrustState(projectTrust(root)),
			Isolation: isolationSupport(root), OrphanWorktrees: orphans[root],
		}
		if spawnErr := runtimeErrors[root]; spawnErr != nil {
			st.Available = false
			st.Error = spawnErr.Error()
		}
		out = append(out, st)
	}
	for _, root := range roots {
		add(root)
	}
	for root := range runtimeErrors {
		add(root)
	}
	return out
}

// isGitProjectRoot reports whether root is the top of a git checkout: a
// repository (a .git directory) or a linked worktree (a .git file pointing
// into one). Pure file I/O — the bridge performs no git operations, and a
// project is only ever a checkout's top-level directory, never a
// subdirectory of one.
func isGitProjectRoot(root string) bool {
	_, err := os.Stat(filepath.Join(root, ".git"))
	return err == nil
}

// isolationSupport reports whether a project can host isolated agents, or
// why not. Deliberately cheap: a .git entry plus git on PATH. It does not
// shell out to git — the bridge performs no git operations.
func isolationSupport(root string) string {
	if _, err := exec.LookPath("git"); err != nil {
		return "git is not installed on the bridge host"
	}
	if !isGitProjectRoot(root) {
		return "not a git repository"
	}
	return "available"
}

// reconcileOnce asks a project to prune stale git metadata and report
// worktrees no agent claims, recording the result on ProjectStatus. It runs
// at most once per project per bridge lifetime, so a cold project is
// reconciled the first time it is used without re-pruning on every spawn.
func (f *Fleet) reconcileOnce(ctx context.Context, root string) {
	f.mu.Lock()
	if f.reconciled[root] {
		f.mu.Unlock()
		return
	}
	f.reconciled[root] = true
	f.mu.Unlock()

	// Find any live runtime for this project root.
	f.mu.Lock()
	var rt *agentRuntime
	for _, candidate := range f.runtimes {
		if candidate.root == root {
			rt = candidate
			break
		}
	}
	f.mu.Unlock()
	if rt == nil {
		return
	}
	cwd, cerr := rt.agentPath(root)
	if cerr != nil {
		slog.Default().Warn("webbridge: skip worktree prune", "project", root, "err", cerr)
		return
	}
	raw, rerr := rt.child.Request(ctx, "session/worktree_prune", map[string]any{"cwd": cwd})
	if rerr != nil {
		slog.Default().Warn("webbridge: worktree prune failed", "project", root, "err", rerr)
		return
	}
	var out struct {
		Unknown []string `json:"unknown"`
	}
	if json.Unmarshal(raw, &out) != nil {
		return
	}
	// The agent reports orphan worktrees in its own namespace (/work/...).
	// Reverse-translate each back to the bridge's view so the operator,
	// who sees the bridge's filesystem, gets usable paths.
	translated := make([]string, 0, len(out.Unknown))
	for _, p := range out.Unknown {
		bp, berr := rt.bridgePath(p)
		if berr != nil {
			translated = append(translated, p) // fall back to agent view
		} else {
			translated = append(translated, bp)
		}
	}
	f.mu.Lock()
	f.orphans[root] = translated
	f.mu.Unlock()
}

// ReconcileWorktrees asks each live project to prune stale git metadata and
// report worktrees no agent claims, recording the result on ProjectStatus.
//
// Only projects whose child is already up are asked: bringing every project
// up at startup just to prune would defeat lazy spawning. Cold projects are
// reconciled the first time they are used (see reconcileOnce).
func (f *Fleet) ReconcileWorktrees(ctx context.Context) {
	f.mu.Lock()
	roots := make(map[string]bool)
	for _, rt := range f.runtimes {
		if rt.spawnErr == nil {
			roots[rt.root] = true
		}
	}
	f.mu.Unlock()

	for root := range roots {
		f.reconcileOnce(ctx, root)
	}
}

const fleetStreamKey = "fleet"

// agentOf names the agent a session belongs to; ok is false for a session
// that is no agent's.
type agentOf func(sessionID string) (agentID string, ok bool)

// agentForSession is the fleet's session map as an agentOf.
func (f *Fleet) agentForSession(sessionID string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id, ok := f.sessionAgent[sessionID]
	return id, ok
}

// agentOwning is the agent whose session sessionID is: a record naming it,
// live or paused, or the classifier's live map (decision 2). An empty session
// id owns nothing.
func (f *Fleet) agentOwning(sessionID string) (Agent, bool) {
	if sessionID == "" {
		return Agent{}, false
	}
	if id, ok := f.agentForSession(sessionID); ok {
		if a, ok := f.ws.Agent(id); ok {
			return a, true
		}
		// A mapped session whose record is gone still names an agent: the id
		// is what the sentence needs.
		return Agent{ID: id, SessionID: sessionID}, true
	}
	for _, a := range f.ws.Agents() {
		if a.SessionID == sessionID {
			return a, true
		}
	}
	return Agent{}, false
}

// FactoryWorkItemSession reports whether id names a session a factory work
// item decides the model of: a worker's session, named by its session id or by
// its agent id.
func (f *Fleet) FactoryWorkItemSession(id string) bool {
	if f == nil || id == "" {
		return false
	}
	if a, ok := f.agentOwning(id); ok && a.FactoryItemID != "" {
		return true
	}
	if a, ok := f.ws.Agent(id); ok && a.FactoryItemID != "" {
		return true
	}
	return false
}

// agentDisplayName is an agent as a sentence names it: its Name, else its ID.
func agentDisplayName(a Agent) string {
	if a.Name != "" {
		return a.Name
	}
	return a.ID
}

// titleRunes is how many runes of its spawn prompt a Title keeps.
const titleRunes = 80

// agentTitle is AgentStatus.Title for a spawn prompt: its first non-blank
// line, runs of whitespace collapsed to one space, cut to titleRunes runes
// with an ellipsis marking the cut. A prompt with no words has no title, so an
// agent spawned without one carries an empty Title rather than a line of
// blanks.
func agentTitle(prompt string) string {
	line := ""
	for _, l := range strings.Split(prompt, "\n") {
		if f := strings.Fields(l); len(f) > 0 {
			line = strings.Join(f, " ")
			break
		}
	}
	if line == "" {
		return ""
	}
	// Counted in runes, not bytes: a prompt in Japanese is cut after 80
	// characters, never in the middle of one.
	if r := []rune(line); len(r) > titleRunes {
		return string(r[:titleRunes]) + "…"
	}
	return line
}

// finishFromFleet is the refusal's sentence (decision 3), shared by the relay
// and the session screen.
//
// The session screen keeps its own copy (internal/app/tui/model.go), because
// web/ is standard library only and the TUI cannot import it. Both suites pin
// the sentence, so the two copies must change together.
func finishFromFleet(a Agent) string {
	return "This is agent " + agentDisplayName(a) + "'s session: finish it from the fleet screen."
}

// statusStaleAfter is how long a cached "running" status may stand unchanged
// before the factory confirms it with the agent itself (stale-worker status,
// decision 2). It is a var so a test can shrink it.
var statusStaleAfter = 30 * time.Second

// workerRunning answers whether worker and sessionID have a turn running now,
// instead of only what the fleet last cached. A cached "idle" is trusted at
// once. A cached "running" that last changed within statusStaleAfter is
// trusted too: a turn that just started or just reported is still making
// progress. A cached "running" unchanged for longer than that is confirmed with
// the agent itself: session/turn is asked, and the process the agent's socket
// record names must be alive. An agent that answers no running turn, or whose
// recorded process is gone, is treated as idle or stopped, and the fleet's
// record is corrected (Registry.correctIdle): the session stops being counted
// as running, so no factory path or drain is held by a status the agent
// contradicts.
func (f *Fleet) workerRunning(ctx context.Context, rt *agentRuntime, sessionID string) bool {
	if rt == nil || rt.reg == nil {
		return false
	}
	info, ok := rt.reg.lookup(sessionID)
	if !ok || !info.Busy {
		return false
	}
	if info.busySince.IsZero() || time.Since(info.busySince) < statusStaleAfter {
		return true
	}
	if !f.agentProcessAlive(rt.id) {
		rt.reg.correctIdle(sessionID)
		return false
	}
	state, err := rt.reg.Turn(ctx, sessionID)
	if err != nil {
		// An error is not an answer that no turn is running — a transport
		// hiccup, a timeout, or an older agent that does not know
		// session/turn. The cached running status stands (decision 2):
		// only the agent's own answer, or its process being gone, corrects
		// the record.
		return true
	}
	if state.Running == nil {
		rt.reg.correctIdle(sessionID)
		return false
	}
	// The agent confirmed the turn runs: refresh the stamp so a long turn
	// is asked again once per stale interval, not on every observation.
	rt.reg.noteRunning(sessionID)
	return true
}

// agentProcessAlive reports whether the process named by agentID's socket
// record is alive now. An agent with no record (a containerized agent, or one
// on a fleet with no state directory) cannot be asked here and answers true:
// only a recorded process that is gone is evidence the agent exited.
func (f *Fleet) agentProcessAlive(agentID string) bool {
	if f == nil || f.stateDir == "" || agentID == "" {
		return true
	}
	rec, err := readAgentRecord(agentRecordPath(f.stateDir, agentID))
	if err != nil {
		return true
	}
	return processAlive(rec.PID)
}

// agentProcessID is the process the agent's socket record names, zero when
// there is none: an agent the bridge did not start on a socket (a containerized
// agent, or a fleet with no state directory) has no process of its own to show.
func (f *Fleet) agentProcessID(agentID string) int {
	if f == nil || f.stateDir == "" || agentID == "" {
		return 0
	}
	rec, err := readAgentRecord(agentRecordPath(f.stateDir, agentID))
	if err != nil {
		return 0
	}
	return rec.PID
}

// installClassifier chains the fleet's classifier onto child's notifications
// and reg's events, keying each delta by agentOf's answer. It must run before
// child starts, as Attach must: the hook fields are read unsynchronized by the
// child's read loop.
func (f *Fleet) installClassifier(child *Child, reg *Registry, agentOf agentOf) {
	prev := child.OnNotification
	child.OnNotification = func(method string, params json.RawMessage) {
		if prev != nil {
			prev(method, params)
		}
		if d, ok := classifyNotification(method, params); ok {
			// The live state and fleet log are keyed by agent id, but
			// notifications carry the ACP session id. A child with one
			// session answers its runtime's id for every session; a project
			// child answers from the fleet's session map.
			agentID, known := agentOf(d.SessionID)
			if !known {
				return
			}
			d.SessionID = agentID
			if d.Kind == "run" || d.Kind == "watch" {
				d.AgentID = agentID
			}
			if d.Kind == "run" {
				d.At = f.now().UnixMilli()
			}
			if d.Kind == "telemetry" && len(d.usage) > 0 {
				// Off the read goroutine: the budget check may need the
				// control agent, and a notification callback must not block.
				go f.recordUsage(agentID, d.usage)
			}
			f.live.apply(d)
			f.emit(d)
		}
	}

	// Permission and question requests are child-initiated REQUESTS, so
	// they never pass through OnNotification. Registry.emitEvent is the
	// only place they surface, so chain onto OnEvent (installed by Attach,
	// which runs first) to learn what an agent is parked on.
	prevEvent := reg.OnEvent
	reg.OnEvent = func(sessionID string, payload any) {
		if prevEvent != nil {
			prevEvent(sessionID, payload)
		}
		if p, ok := classifyRegistryEvent(payload); ok {
			agentID, known := agentOf(sessionID)
			if !known {
				return
			}
			f.live.observePending(agentID, p)
			f.emit(fleetDelta{FleetDelta: contract.FleetDelta{
				Kind: "pending", SessionID: agentID, PendingKind: contract.PendingKind(p.kind),
			}})
		}
	}
}

// attachClassifier is installClassifier for a runtime whose child owns exactly
// one session: every session it sees is the runtime's.
func (f *Fleet) attachClassifier(rt *agentRuntime) {
	f.installClassifier(rt.child, rt.reg, func(string) (string, bool) { return rt.id, true })
}

func (f *Fleet) Snapshot() []AgentStatus {
	out := make([]AgentStatus, 0)
	for _, a := range f.ws.Agents() {
		live := f.live.get(a.ID)
		st := AgentStatus{
			ID: a.ID, Project: a.Project, Name: a.Name, Title: agentTitle(a.Prompt),
			OwnerID: a.OwnerID, Origin: a.Origin, ClientID: a.ClientID,
			Status: "idle", Activity: live.activity, ContextPct: live.contextPct,
			ChangedFiles: live.changedFiles, Interrupted: a.Interrupted,
			StepsDone: live.stepsDone,
			TodosDone: live.todosDone, TodosTotal: live.todosTotal, TodoCurrent: live.todoCurrent,
			Model: live.model, Provider: live.provider, Preset: live.preset, Effort: live.effort,
			// The session's children, as it last reported them. Nil is
			// "not reported" and an empty list is "reported none", so a
			// client only clears the children it showed on the second.
			Subagents: live.subagents,
			Isolated:  a.Isolated, Branch: a.Branch, UpdatedAt: live.updatedAt,
			SourceKind: a.SourceKind, ReadOnly: a.ReadOnly,
			TargetBranch: a.TargetBranch, PRUrl: a.PRUrl,
			GateOverride: a.GateOverride, Workspace: a.Workspace,
			// The title the agent's entry had when its start was checked, so
			// the fleet names what the person chose even after the entry is
			// gone.
			ExternalAgent: a.ExternalAgentTitle,
			// A planning thread is reported as one for the life of the agent:
			// the person can switch it to Act, but it was started to plan.
			Planning: a.Planning,
		}
		st.Held = f.agentHeld(a.ID)
		// Where this record stands in a start-up recovery, when it is part of
		// one: the state, the daemon's reason, the checkout that survived, what
		// is known about the lost turn, and the operation available now (F02).
		st.Recovery = f.RecoveryView(a)
		if !a.PushedAt.IsZero() {
			st.PushedAt = &a.PushedAt
		}
		// Access is reported only when the agent has told the bridge what it
		// actually holds. A nil Access is the honest answer for an agent that
		// has not reported yet, or whose read failed: the persisted starting
		// mode is history, not a grant, so it is never promoted into one.
		if live.access != nil {
			access := *live.access
			st.Access = &access
		}
		if a.CreatedAt.After(st.UpdatedAt) {
			st.UpdatedAt = a.CreatedAt
		}
		if rt, err := f.runtimeForAgent(a.ID); err == nil {
			// The process that serves the agent, so an operator reading the
			// fleet list from outside can tell whether it runs (stale-worker
			// status, decision 4). A containerized agent has none recorded.
			st.ProcessID = f.agentProcessID(a.ID)
			// The version warning is a sentence, not a flag (decision 5):
			// it names both versions, so the screen shows it as it is.
			if rt.versionWarning {
				st.VersionWarning = fmt.Sprintf("agent runs marshal %s; the daemon is %s",
					rt.agentVersion, f.buildVersion)
			}
			sid := f.sessionIDFor(rt)
			// Registry.Pending is the authority on whether anything is
			// still outstanding, and PendingRequest on which request it is.
			// A resolved request therefore stops being advertised even
			// though its payload is still cached — and an approval the
			// cache remembers from before a restart is obsolete, so a client
			// is never handed an id that can only answer 410 (F02).
			pending := rt.reg.Pending(sid)
			if pending != "" {
				if req, ok := rt.reg.PendingRequest(sid); ok {
					// live.pending supplies only what the registry cannot:
					// the park time of an ask the bridge watched arrive.
					if live.pending != nil && live.pending.id == req.ID {
						if req.Params == nil {
							req.Params = live.pending.params
						}
						if !live.pending.at.IsZero() {
							req.At = live.pending.at.UnixMilli()
						}
					}
					st.Pending = &req
				}
			}
			switch pending {
			case "approval":
				st.Status = "awaiting-approval"
			case "question":
				st.Status = "awaiting-question"
			default:
				if info, ok := rt.reg.lookup(sid); ok && info.Busy {
					st.Status = "running"
				}
			}
		} else if !errors.Is(err, ErrUnknownAgent) {
			st.Status = "error"
		}
		out = append(out, st)
	}
	return out
}

// releaseAgent drops an agent's runtime bookkeeping and frees its slot.
// destroy selects retirement — stop the agent, remove a git-sourced
// tree — over parking, which detaches and leaves the workspace intact
// so Resume can restart against it.
func (f *Fleet) releaseAgent(id string, destroy bool) {
	f.closeTerminals(id)
	f.clearUnreleased(id)
	if destroy {
		f.dropPreviewTokens(id)
	}
	f.mu.Lock()
	rt := f.runtimes[id]
	delete(f.runtimes, id)
	if rt != nil && rt.sessionID != "" {
		delete(f.sessionAgent, rt.sessionID)
	}
	f.mu.Unlock()
	// The drain account is told this owner holds nothing only when the fleet can
	// prove it: a process this call stops, or one that never existed. A detached
	// container is not that — it keeps running under its own name — so it stays
	// the unreachable owner it is rather than being reported gone
	// (docs/daemon/durable-restart-drain.md, "Closing the last race").
	//
	// Without this an owner whose runtime the fleet dropped is parked at
	// "installing" for good, because nothing is left to ask and no answer is
	// ever coming: the operation it belongs to can neither activate nor settle a
	// withdrawal.
	gone := false
	switch {
	case rt == nil:
		// No runtime at all: the fleet supervises no process for this owner.
		gone = true
	case rt.project != nil:
		// An agent on its project's shared child: the child keeps serving, and
		// the owner is the project, which is very much alive.
		gone = false
	case rt.child == nil || destroy:
		gone = true
	}
	if gone {
		defer f.drainOwnerProcessGone(id)
	}
	if rt == nil {
		if destroy {
			// A record whose runtime is already gone still owns the checkout
			// the bridge made for it. Discard is the operator throwing the work
			// away, and this is the only place a git-sourced tree is removed; a
			// retirement that never starts the worker it is retiring still has
			// to take the tree with it. A factory item's stays until its item
			// retires it.
			f.removeDiscardedCheckout(id)
		}
		return
	}
	rt.stopTimeout()
	// An agent on its project's child leaves the child serving its other
	// sessions: its session is closed and the linger is rearmed for a child
	// with nothing left on it. The child is never stopped or detached, and
	// there is no tree to remove, because the agent's source is local
	// (P4 D10 decision 5).
	if rt.project != nil {
		f.releaseProjectAgent(rt)
		f.slots.release()
		return
	}
	// A runtime whose transport could not be built carries no child: a
	// reattach to a container that is gone leaves exactly that. There is
	// nothing to detach or stop, so skip both rather than dereference nil —
	// this runs on the start-up path, where a panic takes the whole control
	// plane down with it.
	if rt.child != nil {
		if !destroy {
			rt.child.Detach()
			f.slots.release()
			return
		}
	} else if !destroy {
		f.slots.release()
		return
	}
	if f.egress != nil {
		f.egress.remove(id)
	}
	// Stop the child first so it is no longer writing to the
	// bind-mounted workspace, then remove the git-sourced tree.
	if rt.child != nil {
		rt.child.Stop()
	}
	// The viewer socket goes with the child that served it (decision 1). A
	// detached child returned above and keeps its own.
	if rt.viewerSocket != "" {
		if err := os.Remove(rt.viewerSocket); err != nil && !os.IsNotExist(err) {
			slog.Default().Warn("webbridge: remove agent viewer socket failed",
				"agent", id, "path", rt.viewerSocket, "err", err)
		}
	}
	// A factory worker's temp root goes with the runtime that built in it
	// (factory-worker-tmp, R2): the child is stopped above, so nothing builds
	// there any more. A worker whose record is gone removes it anyway,
	// because nothing will start it again, and a detached child returned
	// above and keeps the root it is still building in.
	if a, ok := f.ws.Agent(id); !ok || a.FactoryItemID != "" {
		f.removeWorkerTmp(id)
	}
	// A factory worker's checkout is its item's until the item retires it: a
	// parked worker resumes against it. Stopping the worker here — a failed
	// start, a failed restore — stops its compute and keeps the tree.
	if a, ok := f.ws.Agent(id); ok && f.factoryControlsAgent(a) {
		slog.Default().Warn("webbridge: kept a factory worker's checkout; its work item has not retired it",
			"agent", id, "item", a.FactoryItemID)
		f.slots.release()
		return
	}
	// A pooled agent's tree lives in its pool directory, not work/<id>.
	if poolRoot := filepath.Join(f.stateDir, "pool") + string(filepath.Separator); strings.HasPrefix(rt.root, poolRoot) {
		_ = os.RemoveAll(filepath.Dir(rt.root))
	}
	if rt.sourceKind == "git" && f.git != nil {
		if err := f.git.RemoveTree(f.stateDir, id); err != nil {
			slog.Default().Warn("webbridge: remove agent workspace failed",
				"agent", id, "err", err)
		}
	}
	f.slots.release()
}

// stopAgent retires an agent: it stops the child and removes a
// git-sourced working tree — except a factory worker's, which stays until
// its item retires it (factoryControlsAgent). It is the operator's explicit
// discards — Discard, a deleted project, a spawn whose request failed — and
// never the cleanup of a restoration that failed. That is abandonRecovery.
func (f *Fleet) stopAgent(id string) { f.releaseAgent(id, true) }

// removeDiscardedCheckout removes the git-sourced checkout of an agent whose
// runtime is already gone — the case releaseAgent returns on before it can
// reach its tree. It is a retirement, so it follows the same rule as the rest
// of one: a factory worker's tree is its item's until the item retires it.
//
// Without this, an agent discarded after its child had already stopped kept its
// checkout for good: nothing else removes a git-sourced tree, so the work a
// person threw away stayed on disk (and, on a factory worker whose item has
// since closed, stayed with nobody left to retire it).
func (f *Fleet) removeDiscardedCheckout(id string) {
	a, ok := f.ws.Agent(id)
	if !ok || a.SourceKind != "git" || f.git == nil {
		return
	}
	if f.factoryControlsAgent(a) {
		slog.Default().Warn("webbridge: kept a factory worker's checkout; its work item has not retired it",
			"agent", id, "item", a.FactoryItemID)
		return
	}
	if err := f.git.RemoveTree(f.stateDir, id); err != nil {
		slog.Default().Warn("webbridge: remove agent workspace failed",
			"agent", id, "err", err)
	}
}

// abandonRecovery releases the runtime a failed restoration built, without
// retiring the agent it was restoring. A restoration that fails is not a
// retirement (F01): the record, its session id and its checkout survive, so
// the next attempt — the operator's Resume, or the next restart's
// ReattachAll — restores the same tree with the same session. Unpublished
// work in that tree is why: the checkout was made when the agent spawned and
// nobody has pushed what is in it.
//
// Ownership decides what goes. The failed attempt owns the child it started,
// so that child is joined (stopConfirmed waits for it to exit) and its viewer
// socket and egress entry go with it. It owns nothing else: a project's
// shared child keeps serving its other sessions and is only rearmed for its
// linger, while a pooled or recorded checkout belongs to the record and is
// left exactly as it is. An attempt whose compute will not confirm its exit
// keeps its runtime and its slot for reconciliation — freeing a slot beside a
// process that may still be writing to the checkout is how a fleet
// oversubscribes itself — and reports that rather than pretending the agent
// is parked.
func (f *Fleet) abandonRecovery(id string) error {
	f.closeTerminals(id)
	f.clearUnreleased(id)
	// Read outside f.mu: the workspace has its own lock, and the runtime
	// bookkeeping below is taken in one section of its own.
	persistedSession := ""
	if a, ok := f.ws.Agent(id); ok {
		persistedSession = a.SessionID
	}
	f.mu.Lock()
	rt := f.runtimes[id]
	f.mu.Unlock()
	if rt == nil {
		// The attempt published nothing to release, but it did take a slot.
		f.slots.release()
		return nil
	}
	rt.stopTimeout()

	// A project's child is shared with that project's other sessions, the
	// TUI's among them: it is never stopped or detached here, and a failed
	// load has already unmapped the session it did not take.
	if rt.project != nil {
		f.forgetRuntime(id, rt, persistedSession)
		f.rearmLinger(rt.project)
		f.slots.release()
		return nil
	}

	if rt.child != nil {
		switch {
		case rt.spawnErr == nil:
			// The child started, so this attempt owns it: join it rather than
			// leave a second process on the checkout. A child that will not
			// confirm its exit is retained for reconciliation.
			if err := rt.child.stopConfirmed(); err != nil {
				return f.retainFailedRecovery(id, rt, fmt.Errorf("the failed attempt's runtime will not confirm its exit: %w", err))
			}
			if c, ok := rt.child.Transport.(*containerTransport); ok {
				names, err := c.listAgentContainers()
				if err != nil {
					return f.retainFailedRecovery(id, rt, fmt.Errorf("the failed attempt's container is not confirmable: %w", err))
				}
				for _, name := range names {
					if name == c.cfg.Name {
						return f.retainFailedRecovery(id, rt, fmt.Errorf("the failed attempt's container %s is still running", name))
					}
				}
			}
		default:
			// The child never started: a transport that could not be built
			// carries none, and Start leaves a fresh Child in its pre-Start
			// state, where Stop is the no-op that releases nothing.
			rt.child.Stop()
		}
	}

	if f.egress != nil {
		f.egress.remove(id)
	}
	// The attempt's own viewer socket goes with the child it served. A
	// container's host-side path is named by the child, so it goes too.
	if rt.viewerSocket != "" {
		if err := os.Remove(rt.viewerSocket); err != nil && !os.IsNotExist(err) {
			slog.Default().Warn("webbridge: remove a failed attempt's viewer socket failed",
				"agent", id, "path", rt.viewerSocket, "err", err)
		}
	}
	f.forgetRuntime(id, rt, persistedSession)
	f.slots.release()
	return nil
}

// retainFailedRecovery keeps a failed attempt's runtime — bookkeeping and slot
// both — when its compute would not confirm it had stopped, and marks it so
// nothing reads it as live. The agent stays restorable: what reconciliation
// needs is the runtime it cannot yet prove gone, not a freed slot beside it.
func (f *Fleet) retainFailedRecovery(id string, rt *agentRuntime, cause error) error {
	err := fmt.Errorf("bridge: agent %s: %w", id, cause)
	f.mu.Lock()
	if f.runtimes[id] == rt {
		rt.spawnErr = err
	}
	f.mu.Unlock()
	return err
}

// forgetRuntime drops one agent's runtime bookkeeping, if the published
// runtime is still the one the caller holds, along with any session mapping
// the attempt or an older runtime left for it. persistedSession is the record's
// own session id, read by the caller because the workspace has its own lock.
func (f *Fleet) forgetRuntime(id string, rt *agentRuntime, persistedSession string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	dropped := f.runtimes[id] == rt
	if dropped {
		delete(f.runtimes, id)
	}
	for _, sid := range []string{rt.sessionID, persistedSession} {
		if sid != "" && f.sessionAgent[sid] == id {
			delete(f.sessionAgent, sid)
		}
	}
	if dropped && rt.project == nil {
		// A failed attempt's own child was joined (or never started) before its
		// bookkeeping went, so the owner holds nothing: the drain account is told
		// rather than left to ask a process that is already gone.
		f.drainOwnerProcessGone(id)
	}
}

// releaseProjectAgent closes a released agent's session on its project's child
// and then rearms the linger for a child with nothing left on it. A close that
// fails is logged and the session forgotten, so a dead session never keeps the
// child from lingering (P4 D10 decision 5). The child itself is never stopped
// or detached here: its other sessions, the TUI's among them, are still on it.
func (f *Fleet) releaseProjectAgent(rt *agentRuntime) {
	if sid := f.sessionIDFor(rt); sid != "" {
		ctx, cancel := context.WithTimeout(context.Background(), projectCloseTimeout)
		defer cancel()
		if err := rt.reg.Close(ctx, sid); err != nil {
			slog.Default().Warn("webbridge: close a released agent's session",
				"agent", rt.id, "session", sid, "err", err)
			rt.reg.forget(sid)
		}
	}
	f.rearmLinger(rt.project)
}

// followAgentSession asks the agent to report sessionID's runs from other
// connections (P5 F5, plan 4c). An older agent answers method-not-found,
// which Registry.Follow logs once per session. Any other failure is logged
// here: following is an observation, and it never fails a spawn or a restore.
func (f *Fleet) followAgentSession(ctx context.Context, rt *agentRuntime, sessionID string) {
	if err := rt.reg.Follow(ctx, sessionID); err != nil && !errors.Is(err, ErrUnsupported{Feature: "follow"}) {
		slog.Default().Warn("webbridge: follow an agent's session failed",
			"agent", rt.id, "session", sessionID, "err", err)
	}
}

// restoreSession reattaches the bridge to the ACP session already
// running inside a reattached container. An agent with no persisted
// session id (a pre-v2 record) is left addressable by agent id only.
func (f *Fleet) restoreSession(ctx context.Context, rt *agentRuntime, a Agent) error {
	// The restore window startRuntime opened closes here, whichever way the
	// load went: the session the agent kept a turn on is asked for it, and an
	// ask still parked for a session that never came back is denied rather
	// than left waiting (fast restart, R2 decisions 1 and 4).
	defer rt.reg.finishRestore()
	if a.SessionID == "" {
		return nil
	}
	cwd, cerr := rt.agentPath(a.Project)
	if cerr != nil {
		return fmt.Errorf("resolve cwd for agent %s: %w", a.ID, cerr)
	}
	ocrWorker := f.factoryOCRWorkerBindingForAgent(a)
	if rt.project != nil {
		// The session is mapped before it is loaded, so the load's replay
		// reaches the live state under the agent's id (P4 D10 decision 4). A
		// load that fails unmaps it again.
		f.mu.Lock()
		rt.sessionID = a.SessionID
		f.sessionAgent[a.SessionID] = a.ID
		f.mu.Unlock()
		if err := rt.reg.LoadFleetRoutedOCR(ctx, cwd, a.SessionID, f.factoryRestoreRoute(a), ocrWorker, f.factoryRestorePolicy(a)); err != nil {
			f.mu.Lock()
			delete(f.sessionAgent, a.SessionID)
			rt.sessionID = ""
			f.mu.Unlock()
			return fmt.Errorf("restore session %s for agent %s: %w", a.SessionID, a.ID, err)
		}
		// The restored session is a fleet agent's, so it is followed again:
		// this child never heard the follow the last one did (P5 4c).
		f.followAgentSession(ctx, rt, a.SessionID)
	} else {
		if err := rt.reg.LoadRoutedOCR(ctx, cwd, a.SessionID, f.factoryRestoreRoute(a), ocrWorker, f.factoryRestorePolicy(a)); err != nil {
			return fmt.Errorf("restore session %s for agent %s: %w", a.SessionID, a.ID, err)
		}
		f.mu.Lock()
		rt.sessionID = a.SessionID
		f.sessionAgent[a.SessionID] = a.ID
		f.mu.Unlock()
		// A child of the agent's own carries this session alone, and it is
		// the fleet's too (P5 4c).
		f.followAgentSession(ctx, rt, a.SessionID)
	}
	// The agent's runtime came back, so the record's "interrupted at
	// shutdown" marker no longer describes it: the process runs again, and a
	// recovery read must not keep reporting its last turn as interrupted.
	if a.Interrupted {
		a.Interrupted = false
		if err := f.ws.PutAgent(a); err != nil {
			slog.Default().Warn("webbridge: clear the interrupted marker of the restored agent",
				"agent", a.ID, "err", err)
		}
	}
	// A reattached session reports no mode_changed for the state it already
	// holds, so ask for it before the fleet claims any privileges. A failed
	// or unsupported read leaves the state unavailable: the persisted
	// starting mode is history, not a grant, and is never promoted into one.
	if st, err := rt.reg.AccessState(ctx, a.SessionID); err == nil {
		f.live.setAccess(rt.id, a.SessionID, st)
	}
	// Children likewise: a reattached session sends no "subagents" update for
	// the children it already had, so its first status read is what fills the
	// list and a reloaded Studio shows them without waiting for a change.
	if list, ok := f.readSubagents(ctx, rt, a.SessionID); ok {
		f.live.setSubagents(rt.id, list)
	}
	return nil
}

// readSubagents reads one session's child list from its own status. It is the
// reattach path: nothing pushes the children a reattached session already had,
// so the list is read once rather than waited for. A session the bridge cannot
// ask, or one that does not project its children, reports not-known rather
// than an empty list — the two are different, and only the second may clear
// what a row shows.
func (f *Fleet) readSubagents(ctx context.Context, rt *agentRuntime, sessionID string) ([]contract.WorkerSubagent, bool) {
	if rt == nil || rt.child == nil || sessionID == "" {
		return nil, false
	}
	raw, err := rt.child.Request(ctx, "session/status", map[string]any{"sessionId": sessionID})
	if err != nil {
		return nil, false
	}
	var status struct {
		Subagents json.RawMessage `json:"subagents"`
	}
	if json.Unmarshal(raw, &status) != nil || len(status.Subagents) == 0 {
		return nil, false
	}
	return workerSubagentsOf(status.Subagents)
}

// ReattachAll reconnects to every retained ordinary agent that start-up
// recovery may bring back, and waits for the attempts. It is what a caller that
// has nothing to serve yet wants — a test, or a client of the package — while
// the daemon itself uses StartRecovery and RecoverQueued so its listeners can
// answer first.
//
// Errors are collected rather than returned on the first failure — one
// unreachable agent must not prevent the rest from reattaching.
func (f *Fleet) ReattachAll(ctx context.Context) []error {
	f.StartRecovery(ctx)
	return f.RecoverQueued()
}

// StartRecovery prepares start-up recovery without waiting for it: it starts
// the queue, reconciles the retained records against capacity, gives each one
// its place, and signals admission. The restores themselves are RecoverQueued's
// work, so a caller can put its listeners up and answer requests while a
// restore is still in flight.
//
// The record order is the workspace's own, so the queue is deterministic and a
// test can say which record is waiting.
func (f *Fleet) StartRecovery(ctx context.Context) {
	f.startRecovery(ctx)
	// Worker temp space is reclaimed now and hourly from here: the sweep runs
	// once per daemon however many times recovery is asked for
	// (factory-worker-tmp, R3).
	f.startWorkerTmpSweep(ctx)

	var queued []string
	live := 0
	for _, a := range f.ws.Agents() {
		if a.FactoryItemID != "" {
			// The Factory owns its workers' recovery; it is not ours to
			// attempt, and counting it here would double-claim its slot.
			continue
		}
		if a.DesiredLifecycle == DesiredPaused {
			// An explicit pause outranks recovery. The intent is read, never
			// inferred, so a record written before the field existed is not
			// mistaken for a paused one.
			f.setRecoveryReason(a.ID, RecoveryPaused, "paused by an explicit request, so recovery left it alone")
			continue
		}
		if _, err := f.runtimeForAgent(a.ID); err == nil {
			// Already live: it holds its slot already, so it is reconciled
			// against capacity below rather than counted twice.
			live++
			f.setRecoveryReason(a.ID, RecoveryReady, "it was still running, so recovery reattached it")
			continue
		}
		queued = append(queued, a.ID)
	}
	// Reconcile what is already running against capacity before admitting a
	// single new start: a runtime that survived a restart has a worker on the
	// host whether or not this call has seen it yet.
	f.reconcileCapacity(live)
	f.enqueueRecovery(queued...)
	// Every retained record now has its place and capacity is reconciled, so
	// scheduled work, pins and the poller may be admitted. This is signalled
	// before the attempts below, which are what may block: a caller waiting to
	// start new work waits for the reconciliation, not for the restores.
	f.admitRecovery()
}

// RecoverQueued makes the queued attempts, bounded by capacity, and reports the
// failures it saw. A record beyond capacity keeps its place and is woken by the
// next release rather than blocking anything.
func (f *Fleet) RecoverQueued() []error {
	errs := f.drainRecovery(f.recoveryContext())
	f.failInterruptedBuilds()
	f.pools.adopt()
	return errs
}

// reconcileCapacity raises the slot count to cover the workers that are
// already running, so the pool is not handed out twice. A count that already
// covers them is left alone: a release may have freed a slot while this call
// was walking the records, and lowering the count would forget that.
func (f *Fleet) reconcileCapacity(live int) {
	if live <= 0 {
		return
	}
	f.slots.adoptRunning(live)
}

// Pause parks an agent: the runtime is released and its slot freed, but the
// workspace is left intact so Resume can restart against it. Retiring an agent
// is stopAgent, not Pause.
//
// The operator's intent is persisted before the runtime follows it, so a failed
// write leaves the agent running exactly as the record still says. The write is
// the acknowledgement: a caller either sees the error with the runtime intact,
// or a paused record with no runtime.
func (f *Fleet) Pause(id string) error {
	release, err := f.beginLifecycle(context.Background(), id)
	if err != nil {
		return err
	}
	defer release()

	a, ok := f.ws.Agent(id)
	if !ok {
		return fmt.Errorf("%w: agent %s", ErrUnknownAgent, id)
	}
	// The Factory owns a worker's lifecycle, including whether it is parked.
	if a.FactoryItemID == "" {
		if err := f.ws.SetDesiredLifecycle(id, DesiredPaused); err != nil {
			return fmt.Errorf("persist paused intent for agent %s: %w", id, err)
		}
	}
	// A queued restore has nothing running to park, and its record must not be
	// started by the next release.
	f.dequeueRecovery(id)
	f.setRecovery(id, RecoveryPaused)
	// Only a runtime that actually started is released. A record with nothing
	// running — waiting for a slot, or left by a failed start whose slot was
	// already given back — has nothing to park: the persisted intent alone is
	// the pause, and a second Pause is a no-op that reports success.
	if _, err := f.runtimeForAgent(id); err != nil {
		return nil
	}
	f.releaseAgent(id, false)
	return nil
}

// Resume restarts a paused agent against its existing workspace.
//
// The intent is persisted before the runtime starts, so a failed start reverts
// it: the pair the operator can see is either "running" with a runtime, or the
// intent they had before with none — never a record that claims to be running
// with nothing behind it.
func (f *Fleet) Resume(ctx context.Context, id string) error {
	return f.resume(ctx, id, true)
}

// ResumeFactoryWorker restarts a parked factory worker without waiting for an
// agent slot, answering ErrFactoryNoSlot when every slot is taken.
//
// It is the factory's own entry: a scheduling pass that waited for a slot would
// wait for work it had itself started and not yet prompted, so the step it wants
// a slot for would never run (factory reliability finding 2). The step is left
// prepared and a later pass retries it. An operator's Resume is unchanged: it
// waits.
func (f *Fleet) ResumeFactoryWorker(ctx context.Context, id string) error {
	return f.resume(ctx, id, false)
}

// resume is the one restart path, with the slot claim the caller asked for: a
// wait for one, or a refusal when none is free.
func (f *Fleet) resume(ctx context.Context, id string, waitForSlot bool) error {
	release, err := f.beginLifecycle(ctx, id)
	if err != nil {
		return err
	}
	defer release()

	a, ok := f.ws.Agent(id)
	if !ok {
		return fmt.Errorf("%w: agent %s", ErrUnknownAgent, id)
	}
	if _, err := f.runtimeForAgent(id); err == nil {
		if a.FactoryItemID != "" && a.FactoryParked {
			return fmt.Errorf("factory: parked worker has a live or uncertain runtime; cannot resume")
		}
		// Already running: the intent is what it is, and recording it keeps a
		// restart honest about a record whose marker predates this field.
		if a.FactoryItemID == "" && a.DesiredLifecycle != DesiredRunning {
			if err := f.ws.SetDesiredLifecycle(id, DesiredRunning); err != nil {
				return fmt.Errorf("persist running intent for agent %s: %w", id, err)
			}
		}
		return nil
	}
	// The operator is resuming it explicitly, so it leaves the recovery queue:
	// two owners must not start the same agent.
	f.dequeueRecovery(id)
	f.setRecovery(id, RecoveryNone)

	previous := a.DesiredLifecycle
	if a.FactoryItemID == "" {
		if err := f.ws.SetDesiredLifecycle(id, DesiredRunning); err != nil {
			return fmt.Errorf("persist running intent for agent %s: %w", id, err)
		}
	}
	// revert records the intent the record had before this attempt, so a
	// failure leaves intent and runtime agreeing.
	revert := func() {
		if a.FactoryItemID != "" || previous == DesiredRunning {
			return
		}
		if err := f.ws.SetDesiredLifecycle(id, previous); err != nil {
			slog.Default().Error("webbridge: revert a failed resume's intent",
				"agent", id, "err", err)
		}
	}
	if waitForSlot {
		if err := f.slots.acquire(ctx); err != nil {
			revert()
			return fmt.Errorf("wait for an agent slot: %w", err)
		}
	} else if !f.slots.tryAcquire() {
		// The factory's own resume: nothing started, so the item's step stays
		// prepared and a later pass retries it (ErrFactoryNoSlot).
		revert()
		return fmt.Errorf("%w: all %d are in use", ErrFactoryNoSlot, f.slots.limit)
	}
	rt, err := f.startRuntime(ctx, a)
	if err != nil {
		// The Factory owns its workers' lifecycle, so its failed resume keeps
		// the runtime it built for reconciliation. Every other agent's failed
		// restoration releases the runtime and keeps the record, the session
		// and the checkout, so a second Resume restores that same tree.
		if a.FactoryItemID != "" {
			f.slots.release()
			return err
		}
		revert()
		if rerr := f.abandonRecovery(id); rerr != nil {
			return fmt.Errorf("%w; runtime stop unconfirmed: %v", err, rerr)
		}
		return err
	}
	if err := f.restoreSession(ctx, rt, a); err != nil {
		if a.FactoryItemID == "" {
			revert()
			if rerr := f.abandonRecovery(id); rerr != nil {
				return fmt.Errorf("%w; runtime stop unconfirmed: %v", err, rerr)
			}
		} else if stopErr := f.stopFactoryRuntimeForRetry(rt, a); stopErr != nil {
			return fmt.Errorf("restore saved factory session: %w; runtime stop unconfirmed: %v", err, stopErr)
		}
		return err
	}
	if a.FactoryItemID != "" {
		a.FactoryParked = false
		if err := f.ws.PutAgent(a); err != nil {
			return fmt.Errorf("persist resumed factory worker: %w", err)
		}
	}
	f.setRecovery(id, RecoveryNone)
	return nil
}

func (f *Fleet) StopProject(root string) error {
	for _, a := range f.ws.Agents() {
		if a.Project == root {
			if a.FactoryItemID != "" {
				return fmt.Errorf("%w: remove factory worker %s through its work item before deleting project", ErrFactoryConflict, a.ID)
			}
			if err := f.checkFactoryAction(a.ID, "delete project"); err != nil {
				return err
			}
		}
	}
	f.mu.Lock()
	var toStop []string
	var removed []string
	for id, rt := range f.runtimes {
		if rt.root == root {
			toStop = append(toStop, id)
			if rt.sessionID != "" {
				removed = append(removed, rt.sessionID)
			}
		}
	}
	f.mu.Unlock()
	for _, id := range toStop {
		f.stopAgent(id)
	}
	f.live.removeProject(removed)
	return nil
}

// ---- drain ownership (durable restart, plan 3 task 1) ----

// drainInstallMethod is the owner-control method that asks a process to enter a
// drain, as internal/acpwire spells it. It is a literal because everything under
// web/ is standard-library only and so may not import the agent's package; the
// agent side pins the name, and this is what goes on the wire.
const drainInstallMethod = "daemon/drain_install"

// drainThawMethod is the owner-control method that withdraws the drain a
// process was asked to enter (acpwire.MethodDrainThaw).
const drainThawMethod = "daemon/drain_thaw"

// drainStateMethod is the owner-control method that reads a process's gate, and
// the drain ID it holds.
const drainStateMethod = "daemon/drain_state"

// drainThawReply is what daemon/drain_thaw answers with (acpwire.DrainThawResult):
// the gate state after the attempt, nested under "state", and whether this call
// withdrew the drain it named. It is a local shape because everything under
// web/ is standard-library only and so may not import the agent's package.
type drainThawReply struct {
	State struct {
		Gate string `json:"gate"`
	} `json:"state"`
	Thawed bool `json:"thawed"`
}

// parseDrainThawReply reads a daemon/drain_thaw reply. An answer this build
// cannot name is reported as an error, never as an open gate: the caller must
// not mistake a refusal — or a reply shaped by something else — for a thaw.
func parseDrainThawReply(raw json.RawMessage) (drainThawReply, error) {
	var res drainThawReply
	if err := json.Unmarshal(raw, &res); err != nil {
		return res, err
	}
	return res, nil
}

// drainGateOpen is the gate state the agent reports for a withdrawn drain
// (acpwire.DrainGateOpen).
const drainGateOpen = "open"

// drainInstallTimeout bounds one gate request to an owner. It is short on
// purpose: an owner that cannot answer must show up as a blocker rather than
// stall the fleet's start path.
var drainInstallTimeout = 5 * time.Second

// drainOwnerProjectPrefix and drainOwnerAgentPrefix name the two kinds of live
// work owner the fleet registers with the coordinator. A shared project child is
// one owner however many agents run on it, which is what keeps an idle shared
// child counted once.
const (
	drainOwnerProjectPrefix = "project:"
	drainOwnerAgentPrefix   = "agent:"
)

// drainOwnerProject and drainOwnerAgent name the live work owners the fleet
// registers with the coordinator.
func drainOwnerProject(root string) string { return drainOwnerProjectPrefix + filepath.Clean(root) }

func drainOwnerAgent(id string) string { return drainOwnerAgentPrefix + id }

// drainProcess names one owner's process generation: the daemon boot that
// supervises it and, once it exists, the child epoch it is running. Epoch 0 is
// the placeholder a spawn registers before its process exists, so the work it is
// admitted for is accounted for from the first side effect.
func drainProcess(bootID string, epoch uint64) string {
	if epoch == 0 {
		return bootID + "/pending"
	}
	return fmt.Sprintf("%s/e%d", bootID, epoch)
}

// drainMember is one owner as the fleet last knew it: the process generation it
// is bound to, what it last answered about its gate, and the work the fleet
// itself knows is open on it.
type drainMember struct {
	name       string
	process    string
	generation uint64
	// gate and detail are what the coordinator is told, which is the reported
	// gate while the fleet holds nothing of its own; reportGate and
	// reportDetail are what the owner last said, so the fleet's own holds can
	// be lifted again without inventing an answer.
	gate         drainGate
	detail       string
	reportGate   drainGate
	reportDetail string
	running      int
	waiting      int
	needsPerson  int
	work         *contract.WorkRef
	// terminals is every terminal the fleet holds open on this owner. A
	// terminal is work outside the child's own session membership, so it is
	// counted until the terminal closes.
	terminals map[string]struct{}
	// reservations are the fleet's own reservations for this owner that the
	// owner has not accounted for yet: a spawn, a recovery or a transfer that
	// has not reached it.
	reservations map[string]struct{}
	// unsupported is set when the owner's process answered the gate request
	// with "no such method". It finishes its work and leaves through its
	// ordinary lifecycle; nothing evicts it to obtain an acknowledgement.
	unsupported bool
	// carried is true when this owner's process is one a hand-over moves rather
	// than ends: a socket-served agent, or a container, whose control channel
	// outlives the daemon (fast restart, R3). What it reports is then carried
	// over rather than waited for — unless the fleet itself holds something on
	// it, which is the bridge's own work and would be ended by the re-exec.
	carried bool
	// gone is set once the fleet has proven the owner's process exited. A
	// verified exit accounts for the owner's work the way a seal does.
	gone bool
}

// fleetDrain is the fleet's account of the live work owners it has registered
// with the drain coordinator, and the only place the fleet talks to it.
//
// It is the fleet's side of the design's "Closing the last race": the
// coordinator decides whether a restart may begin, and this is what tells it
// which of the fleet's owners hold work. Every method is safe on a nil
// *fleetDrain, which is what keeps a build with no coordinator installed
// behaving exactly as it did before: no registration, no reservation, no
// refusal.
//
// Locks: d.mu guards membership, and the coordinator's own lock is taken inside
// it. Nothing that calls into the fleet runs under the coordinator's lock, so
// the order is always d.mu then the coordinator's.
type fleetDrain struct {
	mu     sync.Mutex
	c      *drainCoordinator
	inst   string
	bootID string
	owners map[string]*drainMember
	// closing is set once this process has decided to restart: admission stays
	// shut from that decision until the process is replaced, whatever phase the
	// durable record then settles at.
	closing atomic.Bool
	// opening is set when this process started into an activation a hand-over
	// committed (fast restart, R3). Admission stays shut until every agent the
	// previous daemon carried has had its gate opened for the operation the record
	// names as active: a prompt delivered to an agent still holding a closed gate
	// is refused with daemon_draining, so the new daemon must not admit anything
	// before it has finished reopening what it carried.
	opening atomic.Bool
}

func newFleetDrain(c *drainCoordinator, instanceID, bootID string) *fleetDrain {
	return &fleetDrain{c: c, inst: instanceID, bootID: bootID, owners: map[string]*drainMember{}}
}

// SetDrainCoordinator installs the instance's drain coordinator, so the fleet's
// process, terminal and viewer lifecycle registers with it. Nil detaches one.
//
// It is set once, before the fleet serves anything. No route exposes the
// coordinator: the restart flow that requests a drain is a later task, and until
// it lands the account below is simply always empty.
func (f *Fleet) SetDrainCoordinator(c *drainCoordinator) {
	var d *fleetDrain
	if c != nil {
		inst, boot := c.identity()
		d = newFleetDrain(c, inst, boot)
	}
	f.drain.Store(d)
}

// drainOwners returns the fleet's drain account, nil when no coordinator is
// installed.
func (f *Fleet) drainOwners() *fleetDrain {
	return f.drain.Load()
}

// drainOwnerForAgent is the owner an agent's work belongs to: its project's
// shared child, or the child it keeps for itself. Empty for an agent with no
// runtime, which every drain method ignores.
func (f *Fleet) drainOwnerForAgent(agentID string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	rt := f.runtimes[agentID]
	if rt == nil {
		return ""
	}
	if rt.project != nil {
		return drainOwnerProject(rt.project.root)
	}
	return drainOwnerAgent(agentID)
}

// memberLocked returns owner's membership, creating it. The caller holds d.mu.
func (d *fleetDrain) memberLocked(owner, name string) *drainMember {
	o := d.owners[owner]
	if o == nil {
		o = &drainMember{
			name:         name,
			gate:         drainGateInstalling,
			reportGate:   drainGateInstalling,
			terminals:    map[string]struct{}{},
			reservations: map[string]struct{}{},
		}
		d.owners[owner] = o
	}
	if name != "" {
		o.name = name
	}
	return o
}

// intakeSurfaceChild is the surface a child's own admission answers with: the
// process the fleet creates before any session exists on it. It is not one of
// the independently submitted surfaces because a child is started on behalf of
// whichever operation asked for it, and the refusal names the start itself.
const intakeSurfaceChild = "child"

// begin registers a placeholder for an owner whose process does not exist yet
// and takes the reservation that accounts for the work it is about to admit.
//
// The reservation comes first: an unregistered reservation is its own blocker in
// the coordinator's status, so a child being created is visible before it has a
// process, and a start the account cannot record leaves nothing behind. A
// reservation the account cannot take is an error, never a nil reservation: a
// nil one would let a child be built that no drain can see. The reservation is
// released by finish once the owner has the work, and on every path that gives
// up on it.
func (d *fleetDrain) begin(owner, name string) (*drainReservation, error) {
	if d == nil || owner == "" {
		return nil, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	res, _, err := d.c.ReserveRoot(d.inst, owner)
	if err != nil {
		return nil, fmt.Errorf("bridge: reserve %s: %w", owner, err)
	}
	if res.ID == "" {
		return nil, fmt.Errorf("bridge: reserve %s: the account answered no reservation", owner)
	}
	o := d.memberLocked(owner, name)
	o.process = drainProcess(d.bootID, 0)
	o.gate, o.reportGate = drainGateInstalling, drainGateInstalling
	o.detail = "the fleet has admitted work for this owner and its process is not registered yet"
	o.reportDetail = o.detail
	o.gone = false
	o.reservations[res.ID] = struct{}{}
	if gen, _, err := d.c.RegisterOwner(d.inst, owner, o.name, o.process); err == nil {
		o.generation = gen
	} else {
		o.detail = err.Error()
	}
	d.ackLocked(owner, o)
	return &res, nil
}

// intake takes the root reservation that accounts for one independently
// submitted operation before its first side effect (plan 3 task 2).
//
// The reservation names the operation, not a work owner: the owner the work will
// run on may not exist yet — a submission's agent is created by the spawn the
// reservation is guarding — and registering a placeholder for it here would
// outlive the work as a member the fleet never releases. An unregistered
// reservation is its own blocker in the coordinator's status, so activation
// waits for the completion that says the work reached its owner.
//
// A coordinator that cannot record the reservation is an error, never a nil
// reservation: a nil one would read as "this start is accounted for by nobody",
// which is exactly the admitted work a drain would activate over. A fleet with
// no coordinator installed is the one case where a start takes no reservation,
// and it says so at its call sites rather than here.
func (d *fleetDrain) intake(key intakeKey) (*drainReservation, error) {
	if d == nil {
		return nil, errors.New("bridge: this fleet has no drain account to reserve with")
	}
	res, _, err := d.c.ReserveRoot(d.inst, "intake/"+key.String())
	if err != nil {
		return nil, fmt.Errorf("bridge: reserve intake %s: %w", key.String(), err)
	}
	if res.ID == "" {
		return nil, fmt.Errorf("bridge: reserve intake %s: the account answered no reservation", key.String())
	}
	return &res, nil
}

// intakeCarried is intake for work that runs inside a socket-served agent: a
// Factory worker's turn (fast restart, R3). The reservation is taken exactly as
// any other — the work is admitted, and it is released only once its outcome is
// recorded — but it is marked carried, so a hand-over shows it and does not wait
// for it.
func (d *fleetDrain) intakeCarried(key intakeKey) (*drainReservation, error) {
	if d == nil {
		return nil, errors.New("bridge: this fleet has no drain account to reserve with")
	}
	res, _, err := d.c.ReserveCarriedRoot(d.inst, "intake/"+key.String())
	if err != nil {
		return nil, fmt.Errorf("bridge: reserve intake %s: %w", key.String(), err)
	}
	if res.ID == "" {
		return nil, fmt.Errorf("bridge: reserve intake %s: the account answered no reservation", key.String())
	}
	return &res, nil
}

// bind records the generation of the process an owner is now running, after its
// child has started or respawned.
//
// A new generation invalidates the acknowledgement its predecessor gave: a
// reconnected, recycled or respawned process is another epoch of the owner, and
// what the old one said about its gate says nothing about the new one. That is
// why a child that is starting again blocks until it is asked again.
func (d *fleetDrain) bind(owner, name string, epoch uint64) {
	if d == nil || owner == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	o := d.memberLocked(owner, name)
	o.process = drainProcess(d.bootID, epoch)
	o.gone, o.unsupported = false, false
	o.running, o.waiting, o.needsPerson, o.work = 0, 0, 0, nil
	o.gate, o.reportGate = drainGateInstalling, drainGateInstalling
	o.detail = "the owner's process has started and has not installed its gate"
	o.reportDetail = o.detail
	if gen, _, err := d.c.RegisterOwner(d.inst, owner, o.name, o.process); err == nil {
		o.generation = gen
	} else {
		o.detail = err.Error()
	}
	d.ackLocked(owner, o)
	// A process that starts while the operation in flight is being withdrawn was
	// never fenced, so its gate is open. Recording that is what lets the
	// withdrawal settle: left "installing", it waits for an acknowledgement from
	// a gate nothing ever installed, admission stays shut, and a deployment an
	// operator withdrew goes on refusing work
	// (docs/daemon/durable-restart-drain.md, "Durability and failed activation").
	if d.c.Status().Phase == contract.DrainPhaseWithdrawing {
		d.recordOpenGateLocked(owner)
	}
}

// finish releases the reservation a spawn took, once the owner has the work or
// refused it before admitting anything. Completion is idempotent in the
// coordinator, so a path that gives up and one that succeeds both call it.
// carry marks one admission's reservation as work a hand-over moves rather than
// waits for (fast restart, R3, Decision 3): the turn it admits is running inside
// an agent that outlives the daemon, so the next process picks it up instead of
// the drain waiting for it to finish.
//
// It marks and never releases: the reservation still accounts for the work until
// its outcome is recorded, so a full drain waits for it exactly as it did before.
func (d *fleetDrain) carry(res *drainReservation) {
	if d == nil || res == nil {
		return
	}
	if _, err := d.c.CarryReservation(d.inst, res.ID); err != nil {
		slog.Default().Warn("webbridge: a carried admission could not be marked", "reservation", res.ID, "err", err)
	}
}

func (d *fleetDrain) finish(res *drainReservation) {
	if d == nil || res == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if o := d.owners[res.Owner]; o != nil {
		delete(o.reservations, res.ID)
		// The reservation was what held the owner at "waiting": once nothing of
		// the fleet's own is outstanding there, what the process said about its
		// gate is what is left.
		if len(o.reservations) == 0 && len(o.terminals) == 0 {
			o.gate, o.detail = o.reportGate, o.reportDetail
		}
		d.ackLocked(res.Owner, o)
	}
	_, _ = d.c.CompleteReservation(d.inst, res.ID)
}

// transferReserved admits a continuation crossing owners: the live parent holds
// the reservation from before it dispatches, and releases it only once the
// destination has the work or confirmed a refusal before admission. The
// coordinator invalidates the destination's acknowledgement in the same step, so
// a destination that reported empty a moment ago is not counted as empty now.
//
// The account's own failure is visible to the caller, so a send that could not be
// reserved is refused rather than leaving unreserved. A nil reservation with no
// error is the fleet with no coordinator installed, which admits exactly as it
// did before the gate existed.
func (d *fleetDrain) transferReserved(parent, owner, name string) (*drainReservation, error) {
	if d == nil || owner == "" {
		return nil, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	res, _, err := d.c.ReserveTransfer(d.inst, parent, owner)
	if err != nil {
		return nil, fmt.Errorf("bridge: reserve transfer to %s: %w", owner, err)
	}
	if res.ID == "" {
		return nil, fmt.Errorf("bridge: reserve transfer to %s: the account answered no reservation", owner)
	}
	o := d.memberLocked(owner, name)
	o.reservations[res.ID] = struct{}{}
	// An owner that reported itself empty a moment ago is not empty now: the
	// continuation is in flight to it, and the coordinator is told so in the same
	// breath as the reservation.
	o.gate = drainGateWaiting
	o.detail = "a continuation is being transferred to this owner"
	d.ackLocked(owner, o)
	return &res, nil
}

// admitPeerTransfer is the transfer admission for an outgoing assignment: the
// same rule admitTransfer applies, with the account's own failure returned as
// the typed refusal a caller answers by leaving the send unsent.
//
// A fleet with no coordinator installed has no account to reserve with, so the
// send goes out exactly as it did before the gate existed.
func (f *Fleet) admitPeerTransfer(key intakeKey, parent, owner, name string) (*drainReservation, error) {
	d := f.drainOwners()
	if err := d.admissionClosed(key.Surface); err != nil {
		return nil, err
	}
	if d == nil {
		return nil, nil
	}
	res, err := d.transferReserved(parent, owner, name)
	if err != nil {
		slog.Default().Warn("webbridge: a peer transfer could not be reserved, so it is not sent",
			"surface", key.Surface, "key", key.ID, "owner", owner, "err", err)
		return nil, d.refusal(key.Surface)
	}
	return res, nil
}

// ambiguous keeps a transfer reservation it cannot complete: an ambiguous
// transfer stays a blocker until somebody can say where the work went, so it is
// deliberately not a completion.
func (d *fleetDrain) ambiguous(res *drainReservation, detail string) {
	if d == nil || res == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	o := d.owners[res.Owner]
	if o == nil {
		return
	}
	o.gate = drainGateWaiting
	o.detail = detail
	d.ackLocked(res.Owner, o)
}

// terminalOpened counts an open terminal against its owner. A terminal is the
// fleet's own work, outside the child's session membership, so its owner is
// waiting while one is open even if its process reported itself empty.
func (d *fleetDrain) terminalOpened(owner, id string) {
	if d == nil || owner == "" || id == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	o := d.memberLocked(owner, owner)
	if _, ok := o.terminals[id]; ok {
		return
	}
	o.terminals[id] = struct{}{}
	if o.gate != drainGateExited {
		o.gate = drainGateWaiting
	}
	o.detail = "a terminal is open on this owner"
	d.ackLocked(owner, o)
}

// terminalClosed releases one terminal's hold. The last close restores what the
// process last said about its gate: the open terminal was the fleet's own hold,
// not the owner's answer.
func (d *fleetDrain) terminalClosed(owner, id string) {
	if d == nil || owner == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	o := d.owners[owner]
	if o == nil {
		return
	}
	delete(o.terminals, id)
	if len(o.terminals) == 0 {
		o.gate = o.reportGate
		o.detail = o.reportDetail
	}
	d.ackLocked(owner, o)
}

// drainOwnerProcessGone records that the fleet has dropped the process one
// agent's owner had.
//
// An owner whose runtime the fleet removed — a discard, a retirement, a project
// deletion, a restore that gave up — is proven gone: the child is stopped, so
// it holds no work of its own any more, and nothing this process can ask will
// ever answer for it. Recording that is what keeps a drain from waiting on a
// process that no longer exists: an owner with no runtime is unreachable, and an
// unreachable owner that nobody can prove gone parks activation at "installing"
// for good, so the request can neither activate nor be withdrawn and every
// submission answers daemon_draining until the daemon restarts
// (docs/daemon/durable-restart-drain.md, "Closing the last race").
//
// An agent on its project's shared child is not this call's subject: releasing
// the agent leaves the child serving its other sessions, so the owner is the
// project and it is very much alive.
func (f *Fleet) drainOwnerProcessGone(id string) {
	if f == nil || id == "" {
		return
	}
	f.drainOwners().exit(drainOwnerAgent(id))
}

// drainOwnerExited reports whether the fleet can prove it holds no process for
// one owner.
//
// It is the question the gate passes ask before they report an owner as merely
// unreachable: an agent's own child whose runtime the fleet no longer has is
// gone — every path that drops one stops the process first, or never created it
// — and so is one whose runtime was retained only to record that its spawn never
// produced a child. A project owner is proved gone the same way once its shared
// child is absent (projectChildAbsent): the idle linger, a failed start and a
// failed restart all leave an owner registered with no process behind it, and
// only a child that is recycling is excluded, because that process is coming
// back and is asked for its gate when it does.
//
// A start in flight is excluded by the reservation it took: the fleet registers
// an owner before its process exists, and the reservation is released only once
// the runtime is published, so "no runtime" while a reservation is outstanding
// is a spawn that has not finished rather than one that failed.
func (f *Fleet) drainOwnerExited(owner string) bool {
	if f == nil || owner == "" {
		return false
	}
	if f.drainOwners().holdsReservation(owner) {
		return false
	}
	if id, ok := strings.CutPrefix(owner, drainOwnerAgentPrefix); ok {
		f.mu.Lock()
		defer f.mu.Unlock()
		rt := f.runtimes[id]
		return rt == nil || rt.child == nil || rt.child.ended()
	}
	if root, ok := strings.CutPrefix(owner, drainOwnerProjectPrefix); ok {
		return f.projectChildAbsent(root)
	}
	return false
}

// projectChildAbsent reports whether the fleet holds no running process for one
// project's shared child: it was never started, it was stopped (the idle linger,
// a failed start, a failed restart), or its supervisor gave up respawning it.
//
// A child that is recycling is not absent. Its process is on its way back, its
// replacement will be bound and asked for its gate before it is exposed, and
// concluding anything in between would be reading a restart as an exit.
//
// An absent child holds no work and admits none, so for a drain it is accounted
// for the way a sealed one is. The state is read, not remembered: a start that
// begins afterwards registers the owner again and is gated through the same path
// as the first child of a project (begin, bind, install), and one that is already
// in flight is excluded by the reservation the caller checked first.
func (f *Fleet) projectChildAbsent(root string) bool {
	f.projMu.Lock()
	pc := f.projects[filepath.Clean(root)]
	f.projMu.Unlock()
	if pc == nil {
		return true
	}
	pc.mu.Lock()
	child, recycling := pc.child, pc.recycling
	pc.mu.Unlock()
	if recycling != nil {
		return false
	}
	return child == nil || child.ended()
}

// holdsReservation reports whether the fleet has admitted work for one owner
// that has not reached it yet: a spawn or a continuation still in flight.
func (d *fleetDrain) holdsReservation(owner string) bool {
	if d == nil || owner == "" {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	o := d.owners[owner]
	return o != nil && len(o.reservations) > 0
}

// exit records that an owner's process is proven gone. A verified exit accounts
// for the owner's work the way a seal does and satisfies a withdrawal the way a
// thaw does, so an owner that died is never left blocking on silence.
func (d *fleetDrain) exit(owner string) {
	if d == nil || owner == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	o := d.owners[owner]
	if o == nil {
		return
	}
	o.gone = true
	o.gate, o.reportGate = drainGateExited, drainGateExited
	o.detail, o.reportDetail = "", ""
	o.running, o.waiting, o.needsPerson = 0, 0, 0
	o.terminals = map[string]struct{}{}
	d.ackLocked(owner, o)
}

// exitIf is exit for an owner whose absence was read before this call: it only
// records the exit when the owner is still the generation the reader saw and no
// reservation has been taken for it since.
//
// The read of the fleet's processes and this write are not one step, and a start
// can run entirely between them — registering the owner again, installing its
// gate, accounting for work. An exit recorded over that start would report a
// live, gated child as gone, which is the one answer a drain must never be given
// wrongly. A start that interleaves is not lost, because it is what the owner is
// now, and the next pass reads it.
func (d *fleetDrain) exitIf(owner string, generation uint64) {
	if d == nil || owner == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	o := d.owners[owner]
	if o == nil || o.generation != generation || len(o.reservations) > 0 {
		return
	}
	o.gone = true
	o.gate, o.reportGate = drainGateExited, drainGateExited
	o.detail, o.reportDetail = "", ""
	o.running, o.waiting, o.needsPerson = 0, 0, 0
	o.terminals = map[string]struct{}{}
	d.ackLocked(owner, o)
}

// generationOf is the generation the coordinator last gave one owner, 0 when the
// fleet has none registered.
func (d *fleetDrain) generationOf(owner string) uint64 {
	if d == nil {
		return 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if o := d.owners[owner]; o != nil {
		return o.generation
	}
	return 0
}

// install asks one live owner's process to enter the operation in flight and
// records what it answered.
//
// It runs on the fleet's start and recovery paths, before the owner is exposed
// to anything that could submit work to it (a project child's registry, an
// agent's runtime), and again after a respawn: a new process has no gate, so it
// is asked before the fleet hands it work. A process that does not serve the
// gate is reported as an unsupported owner and left alone — replacing it to
// obtain an acknowledgement would violate the drain.
//
// Only an operation that has not settled is installed on a child. A retained
// `active`, `withdrawn`, `overridden` or `failed` record is an operation whose
// gates were opened again, or whose process is gone: the record outlives the
// drain it describes (`active` stays on disk for the life of the deployment), so
// handing its ID to a child started afterwards would close a gate nothing is
// waiting to reopen, and the daemon would admit work its children refuse. The one
// exception is a fleet that has already decided to restart — `closing` — where
// admission stays shut through teardown whatever phase the record settled at.
//
// reg is the owner's registry, the one its sessions park approvals and
// questions on: the report counts work parked there as waiting on a person. It
// is handed in rather than looked up because every caller already holds it, and
// some hold the owner's own lock while they install (a project child's
// handshake runs under pc.mu), so a lookup through the fleet would deadlock.
func (d *fleetDrain) install(ctx context.Context, owner string, child *Child, reg *Registry) {
	if d == nil || owner == "" || child == nil {
		return
	}
	id := d.installID()
	if id == "" {
		// Nothing is installed on a child the fleet reaches now: no operation is
		// in flight, or the one recorded has settled. A child this process
		// started afresh has an open gate, but a process that outlived the daemon
		// which gated it — a containerized worker reattached after a switch, or
		// one a worker session was started in during it — still carries the gate
		// the previous process installed, and nothing else would ever ask it to
		// open. So the recorded operation is withdrawn here; a gate that was
		// already open answers the same way.
		d.reopen(ctx, owner, child)
		return
	}
	sctx, cancel := context.WithTimeout(ctx, drainInstallTimeout)
	defer cancel()
	raw, err := child.Request(sctx, drainInstallMethod, map[string]any{"drainId": id})
	if err != nil {
		d.mu.Lock()
		o := d.memberLocked(owner, owner)
		o.gate, o.reportGate = drainGateInstalling, drainGateInstalling
		if isMethodNotFound(err) {
			o.unsupported = true
			o.detail = "the owner does not serve the drain gate: it finishes its work and leaves through its ordinary lifecycle"
		} else {
			o.detail = "the owner did not install its gate: " + err.Error()
		}
		o.reportDetail = o.detail
		d.ackLocked(owner, o)
		d.mu.Unlock()
		return
	}
	d.record(owner, raw, reg, drainCarriedProcess(child))
}

// drainCarriedProcess reports whether one live child is a process a hand-over
// moves rather than ends (fast restart, R3): a host agent or project child on a
// control socket of its own, or a containerized agent, whose control channel
// outlives the daemon. A pipe-served child is the re-exec's casualty, so what it
// holds is waited for.
func drainCarriedProcess(child *Child) bool {
	if child == nil {
		return false
	}
	return child.Socket != nil || child.Containerized
}

// reopen asks an owner's process to withdraw the operation the daemon this one
// replaced installed on it, so a worker session that was started during a switch
// opens with the daemon that now owns it.
//
// It is the counterpart of install for an owner this process never fenced. A
// process that outlives the daemon which gated it keeps the gate that daemon
// installed — a containerized worker is the case, and a worker session spawned
// during a switch is the one a person notices — and after the operation settles
// nothing else asks it to open. The recorded operation is what it was given, so
// naming it is the withdrawal that opens the gate; a process that never held one
// answers "open" and is recorded that way, and a process that does not serve the
// drain methods is left alone, because no operation is waiting on it.
func (d *fleetDrain) reopen(ctx context.Context, owner string, child *Child) {
	if d == nil || owner == "" || child == nil {
		return
	}
	id := d.operationID()
	if id == "" {
		return
	}
	open, err := d.withdrawChildGate(ctx, child, id)
	if err != nil || !open {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	// The owner's gate is open: recording that is what stops the fleet from
	// reporting a process it just opened as sealed or still installing.
	d.recordOpenGateLocked(owner)
}

// childGateView is what a process answers about its gate, in either shape the
// drain methods use: daemon/drain_state and daemon/drain_install answer the
// state itself, and daemon/drain_thaw answers {state, thawed} around it.
type childGateView struct {
	DrainID string `json:"drainId"`
	Gate    string `json:"gate"`
	State   *struct {
		DrainID string `json:"drainId"`
		Gate    string `json:"gate"`
	} `json:"state"`
}

// parseChildGate reads a gate answer. ok is false for an answer that is not a
// JSON object this build can read at all.
func parseChildGate(raw json.RawMessage) (drainID, gate string, ok bool) {
	var v childGateView
	if json.Unmarshal(raw, &v) != nil {
		return "", "", false
	}
	if v.State != nil {
		return v.State.DrainID, v.State.Gate, true
	}
	return v.DrainID, v.Gate, true
}

// withdrawChildGate opens one process's gate and reports whether it is open.
//
// It first names the operation the coordinator holds, which is the gate this
// daemon (or the one it replaced) closed on the process and what answers in
// every ordinary case. The process opens a gate only for the ID it holds
// (internal/acp/drain.go), so that answer can be "still closed, under another
// ID": a child that outlived several hand-overs keeps the ID of the drain that
// last installed on it, and by the time the operation settles the coordinator
// names a newer one. Nothing else would ever open that gate — the child would
// refuse every prompt with "the process is draining" for the life of the
// process — so the ID it actually holds is read (daemon/drain_state) and
// withdrawn by name.
//
// That is safe because the ID check is not what is relaxed: a thaw still names
// exactly the drain the process holds, so a race with a drain that installs
// meanwhile finds a different ID and changes nothing. What is guarded here is
// the decision to withdraw a drain this instance is not running: it is made only
// when no operation is live (an installing, draining, target_changed or
// activating one, or a fleet that is closing), where every gate is meant to be
// shut. When one is live and the process does not hold its ID, the live
// operation is installed instead, which replaces the stale ID and is the
// answer install would have given.
func (d *fleetDrain) withdrawChildGate(ctx context.Context, child *Child, id string) (bool, error) {
	sctx, cancel := context.WithTimeout(ctx, drainInstallTimeout)
	defer cancel()
	raw, err := child.Request(sctx, drainThawMethod, map[string]any{"drainId": id})
	if err != nil {
		return false, err
	}
	if _, gate, ok := parseChildGate(raw); ok && (gate == "open" || gate == "") {
		return true, nil
	} else if !ok {
		return false, nil
	}
	// The named drain did not open it. Ask what it does hold.
	raw, err = child.Request(sctx, drainStateMethod, struct{}{})
	if err != nil {
		return false, err
	}
	held, gate, ok := parseChildGate(raw)
	if !ok {
		return false, nil
	}
	if gate == "open" || gate == "" {
		return true, nil
	}
	if held == "" || held == id {
		// Closed under the ID that was just named and not opened by it (or
		// under none this build can name): nothing more to try by ID.
		return false, nil
	}
	if d.closing.Load() || gatedDrainPhase(d.c.Status().Phase) {
		// A live operation is not the one the process holds: it enters that one.
		if _, err = child.Request(sctx, drainInstallMethod, map[string]any{"drainId": id}); err != nil {
			return false, err
		}
		return false, nil
	}
	raw, err = child.Request(sctx, drainThawMethod, map[string]any{"drainId": held})
	if err != nil {
		return false, err
	}
	_, gate, ok = parseChildGate(raw)
	return ok && (gate == "open" || gate == ""), nil
}

// record stores one owner's answer about its gate. The counts it reports are
// display only: what the coordinator decides on is the gate, and the fleet adds
// its own holds to it.
func (d *fleetDrain) record(owner string, raw json.RawMessage, reg *Registry, carried bool) {
	if d == nil || owner == "" {
		return
	}
	var st struct {
		DrainID string `json:"drainId"`
		Epoch   uint64 `json:"epoch"`
		Gate    string `json:"gate"`
		Members []struct {
			Kind      string `json:"kind"`
			SessionID string `json:"sessionId"`
		} `json:"members"`
		Blockers []string `json:"blockers"`
		Empty    bool     `json:"empty"`
		Detail   string   `json:"detail"`
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return
	}
	// The parked requests are read before d.mu, from the owner's registry, which
	// takes only its own locks. A nil registry reports none.
	var parked []contract.PendingRequest
	if reg != nil {
		parked = reg.ParkedRequests()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	o := d.memberLocked(owner, owner)
	o.carried = carried
	switch {
	case st.Empty || st.Gate == "drained":
		o.reportGate = drainGateSealed
	case st.Gate == "draining":
		o.reportGate = drainGateWaiting
	default:
		// "open" is not a gate this operation installed, and neither is an
		// answer this build cannot name: both leave the owner installing, which
		// is what holds activation.
		o.reportGate = drainGateInstalling
	}
	// The process reports what it admitted, not the counts an operator reads:
	// every member is one operation it admitted before the fence that has not
	// finished, and a child queues no work of its own, so its own waiting count
	// is zero. The fleet's terminals and reservations add to waiting below.
	o.running, o.waiting = len(st.Members), 0
	o.reportDetail = st.Detail
	if o.reportDetail == "" && len(st.Blockers) > 0 {
		o.reportDetail = strings.Join(st.Blockers, "; ")
	}
	// An operation whose session is parked on an approval or a question is not
	// running: it makes no progress until a person answers, so it is counted
	// as waiting and named, or a drain that waits on a person reads as work
	// still in flight and nobody looks.
	members := make([]drainMemberSession, 0, len(st.Members))
	for _, m := range st.Members {
		members = append(members, drainMemberSession{Kind: m.Kind, SessionID: m.SessionID})
	}
	if n, detail, work := drainWaitingOnPerson(members, parked, d.inst); n > 0 {
		o.running, o.waiting, o.needsPerson = o.running-n, n, n
		if o.running > 0 {
			detail += fmt.Sprintf("; %d still running", o.running)
		}
		o.reportDetail = detail
		o.work = work
	} else {
		o.needsPerson, o.work = 0, nil
	}
	o.gate, o.detail = o.reportGate, o.reportDetail
	if len(o.terminals) > 0 {
		o.gate = drainGateWaiting
		o.detail = "a terminal is open on this owner"
	}
	if len(o.reservations) > 0 {
		o.gate = drainGateWaiting
		o.detail = "the fleet's admitted work has not reached this owner yet"
	}
	d.ackLocked(owner, o)
}

// operationID is the drain the fleet names to an owner, "" when no record is
// held.
//
// It is the recorded operation whatever phase that record is in, because a thaw
// has to name the gate a child closed even after the operation settled: a
// repeated withdrawal asks the child to reopen the gate it was given, and the
// child answers by ID. Whether an operation is one to *install* is a different
// question, and installID answers it.
func (d *fleetDrain) operationID() string {
	if d == nil {
		return ""
	}
	return d.c.Status().OperationID
}

// installID is the operation a child started now must be given, and "" when it
// must start with its gate open.
//
// Only an unsettled operation — one admission is still closed for — is installed
// on a child. A settled record is an operation nobody is waiting on: its gates
// were opened again, or the process they belonged to is gone. `active` is the
// case that matters most, because a committed activation leaves it on disk for
// the life of the deployment: a child started afterwards that was handed that
// operation would close its gate and refuse every prompt while the bridge's own
// admission is open (docs/daemon/durable-restart-drain.md, "Durability and failed
// activation").
//
// The one settled phase that still installs is one the fleet has closed
// admission for itself: `closing` is set the moment this process decides to
// restart, and an activation or a force override keeps every gate shut through
// teardown, whatever the record then settles at ("Closing the last race").
func (d *fleetDrain) installID() string {
	if d == nil {
		return ""
	}
	st := d.c.Status()
	if d.closing.Load() {
		// This process has decided to restart: every gate stays shut through
		// teardown, so a child started in this window enters the operation.
		return st.OperationID
	}
	if gatedDrainPhase(st.Phase) {
		return st.OperationID
	}
	return ""
}

// gatedDrainPhase reports whether an operation in phase closes the gate of a
// process that starts now.
//
// It is unsettledDrainPhase without `withdrawing`, and the difference is the
// whole of a withdrawal's liveness. A child that starts while the operation is
// being withdrawn carries no admitted work — the fence it would have been given
// is the one being opened — so gating it leaves an owner that can never report
// itself thawed, because nothing ever installed the gate it would thaw. The
// withdrawal then waits on an acknowledgement no process can give, admission
// stays shut, and every submission answers daemon_draining after an operator
// withdrew the deployment (docs/daemon/durable-restart-drain.md, "Withdrawal and
// activation commit compete in one serialized transition").
func gatedDrainPhase(phase contract.DrainPhase) bool {
	switch phase {
	case contract.DrainPhaseInstalling, contract.DrainPhaseDraining,
		contract.DrainPhaseTargetChanged, contract.DrainPhaseActivating:
		return true
	}
	return false
}

// unsettledDrainPhase reports whether phase is an operation that has not
// settled, and so one admission stays closed for.
//
// `target_changed` is unsettled: the request is on hold for an explicit retarget
// or withdrawal, so nothing new may start behind it and a child started while it
// holds must keep its gate shut (docs/daemon/durable-restart-drain.md,
// "Durability and failed activation"). `withdrawing` keeps it closed until the
// last owner has thawed, and `activating` through teardown.
func unsettledDrainPhase(phase contract.DrainPhase) bool {
	switch phase {
	case contract.DrainPhaseInstalling, contract.DrainPhaseDraining,
		contract.DrainPhaseTargetChanged, contract.DrainPhaseWithdrawing,
		contract.DrainPhaseActivating:
		return true
	}
	return false
}

// busy reports whether a drain holds the fleet: admission stays closed from the
// request until the operation settles. Ordinary admission is available whenever
// it is false, which is the state every build without a drain request is in.
func (d *fleetDrain) busy() bool {
	if d == nil {
		return false
	}
	// A fleet that has decided to restart keeps admission shut until the
	// process it decided for is gone, whatever phase the record settled at: an
	// activation is `activating`, and a forced restart is `overridden`, which is
	// not a phase admission reopens on. Work admitted in that window is work the
	// shutdown ends (docs/daemon/durable-restart-drain.md, "Closing the last
	// race").
	if d.closing.Load() {
		return true
	}
	// A hand-over's new generation holds admission shut until it has opened the
	// gates it carried: an agent still holding a closed gate refuses the work, and
	// the next daemon must not hand it any until it has reopened them (fast
	// restart, R3).
	if d.opening.Load() {
		return true
	}
	return unsettledDrainPhase(d.c.Status().Phase)
}

// refusesNewWork answers the typed refusal when the owner a submission would run
// on has closed its gate, so a prompt handed to it now would be refused with
// daemon_draining.
//
// It is the check Submit takes after its spawn, and the reason it exists is the
// race the admission alone cannot close: a drain that starts while the agent is
// being spawned installs the gate on the child it created, so the child the
// submission would prompt is fenced by the time the spawn returns. Delivering to
// it anyway is a prompt the owner refuses, and the client would be holding a
// "running" receipt for work that is neither owned nor held
// (docs/daemon/durable-restart-drain.md, "Work that gets to finish").
func (d *fleetDrain) refusesNewWork(owner string) *intakeRefusal {
	if d == nil || owner == "" || !d.busy() {
		return nil
	}
	d.mu.Lock()
	gate := drainGateInstalling
	if o := d.owners[owner]; o != nil {
		// The gate the owner last reported is what its process will enforce;
		// the fleet's own holds are added to it, not substituted for it.
		gate = o.reportGate
		if gate == "" {
			gate = drainGateInstalling
		}
	}
	d.mu.Unlock()
	switch gate {
	case drainGateSealed, drainGateWaiting:
		return d.refusal(intakeSurfaceSubmission)
	}
	// An owner still installing its gate has not fenced anything yet: work that
	// reaches it joins the drain, which is the design's rule for a direct child,
	// and an owner whose process does not serve the gate finishes its work and
	// leaves through its ordinary lifecycle.
	return nil
}

func (d *fleetDrain) close() {
	if d == nil {
		return
	}
	d.closing.Store(true)
}

// ackLocked hands the coordinator this owner's current membership. It is a no-op
// when no operation is in flight, and it says nothing at all for an owner that
// has no generation yet. The caller holds d.mu.
func (d *fleetDrain) ackLocked(owner string, o *drainMember) {
	if o.generation == 0 || o.unsupported && o.detail == "" {
		return
	}
	st := d.c.Status()
	if st.OperationID == "" {
		return
	}
	if !unsettledDrainPhase(st.Phase) {
		return
	}
	waiting := o.waiting + len(o.terminals) + len(o.reservations)
	// An owner whose process is gone is reported exited whatever else the fleet
	// holds: proving it gone is what releases its work.
	gate := o.gate
	if gate == "" {
		gate = drainGateInstalling
	}
	_, _ = d.c.AcknowledgeOwner(d.inst, drainOwnerAck{
		DrainID:     st.OperationID,
		Owner:       owner,
		Generation:  o.generation,
		Process:     o.process,
		Gate:        gate,
		Running:     o.running,
		Waiting:     waiting,
		NeedsPerson: o.needsPerson,
		// Carried over only when everything the owner holds is its own agent's
		// work: a terminal or an unfinished admission is the bridge's own, and a
		// re-exec would end it (fast restart, R3).
		CarriedOver: o.carried && gate == drainGateWaiting &&
			len(o.terminals) == 0 && len(o.reservations) == 0,
		Detail: o.detail,
		Work:   o.work,
	})
}

// isMethodNotFound reports whether err is a JSON-RPC "no such method" answer,
// which is how a process without the drain protocol refuses the gate
// (registry.go owns the check).

// drainChildFor returns the live process serving one owner: a project's shared
// child, or an agent's own. Nil means the fleet has none — the owner is starting,
// recycling, disconnected or gone, which the coordinator reads as a blocker
// until it is reconciled or proven gone.
func (f *Fleet) drainChildFor(owner string) *Child {
	child, _ := f.drainOwnerFor(owner)
	return child
}

// drainOwnerFor is drainChildFor with the owner's registry beside its child,
// read under the same locks, for an install that counts parked requests.
func (f *Fleet) drainOwnerFor(owner string) (*Child, *Registry) {
	if id, ok := strings.CutPrefix(owner, drainOwnerAgentPrefix); ok {
		f.mu.Lock()
		defer f.mu.Unlock()
		if rt := f.runtimes[id]; rt != nil && rt.child != nil && !rt.child.ended() {
			return rt.child, rt.reg
		}
		return nil, nil
	}
	root, ok := strings.CutPrefix(owner, drainOwnerProjectPrefix)
	if !ok {
		return nil, nil
	}
	f.projMu.Lock()
	pc := f.projects[root]
	f.projMu.Unlock()
	if pc == nil {
		return nil, nil
	}
	pc.mu.Lock()
	defer pc.mu.Unlock()
	// A child whose supervisor has finished is a process that is not coming
	// back: asking it can only fail, and a failure is not an answer.
	if pc.child == nil || pc.child.ended() {
		return nil, nil
	}
	return pc.child, pc.reg
}

// InstallDrainGates asks every live owner's process to enter the operation that
// is in flight, and returns the owners it asked.
//
// Installing is idempotent in the owner: repeating an install with the gate's
// current ID changes nothing. An owner whose process is not reachable is not
// skipped silently — it stays a blocker in the coordinator's status, which is
// what keeps a starting, recycling or disconnected owner from being counted as
// drained.
func (f *Fleet) InstallDrainGates(ctx context.Context) []string {
	d := f.drainOwners()
	if d == nil || !d.busy() {
		return nil
	}
	// The kind of the operation is decided over the agents that are running now,
	// and this pass is the one every waiting drain goes through before anything
	// decides it: publishing the facts here is what lets a pipe-served agent
	// started during the wait turn a hand-over into a full drain (fast restart,
	// R3).
	f.refreshDrainAgents()
	var asked []string
	for _, owner := range d.ownerIDs() {
		if child, reg := f.drainOwnerFor(owner); child != nil {
			d.install(ctx, owner, child, reg)
		} else {
			f.drainOwnerUnreachable(owner)
		}
		asked = append(asked, owner)
	}
	// The owner set is complete: every work owner this fleet has is registered
	// and has been asked for its gate, which is what the final decision needs.
	// Sealing here is what turns "no registered owner has failed to seal" from a
	// vacuous truth into an answer about a known set — a coordinator nobody
	// sealed answers ErrDrainNotReady forever, and an activation over a silence
	// of that shape would tear down live work (SealOwners).
	if _, err := d.c.SealOwners(d.inst); err != nil {
		slog.Default().Warn("webbridge: seal the drain owner set", "err", err)
	}
	return asked
}

// ThawDrainGates asks every live owner's process to withdraw the drain it was
// asked to enter, and returns the owners it asked. An owner that does not answer
// stays visible as thawing, so an unresolved thaw remains retryable.
func (f *Fleet) ThawDrainGates(ctx context.Context) []string {
	d := f.drainOwners()
	if d == nil {
		return nil
	}
	var asked []string
	for _, owner := range d.ownerIDs() {
		if child := f.drainChildFor(owner); child != nil {
			d.thaw(ctx, owner, child)
		} else {
			f.drainOwnerUnreachable(owner)
		}
		asked = append(asked, owner)
	}
	// The committed withdrawal settles as soon as nothing is left to thaw, and
	// that is asked of the coordinator rather than assumed from the answers
	// above: an operation with no owner at all has nothing to acknowledge it,
	// and a withdrawal the record already holds is settled idempotently.
	if _, err := d.c.SettleWithdrawal(d.inst); err != nil {
		slog.Default().Warn("webbridge: settle the withdrawn operation", "err", err)
	}
	// A settled withdrawal reopens admission, and everything it deferred is
	// released once through the dispatcher that was refused (plan 3 task 2). An
	// owner that has not thawed yet keeps the gate shut, so the release waits
	// for it rather than assuming the withdrawal landed.
	if !d.busy() {
		f.releaseHeldIntake(context.WithoutCancel(ctx))
	}
	return asked
}

// ReopenSettledDrainGates opens the gate of every live owner once no operation
// holds admission closed, and returns the owners it asked.
//
// install and reopen only run when a child is started, restarted or
// reconnected, and only for the state the record has at that moment. A child
// that survived a hand-over is discovered while the activation is still
// `activating` (the Factory's recovery runs before the report that settles it),
// so it is given the live operation, and the report then commits `active` with
// nothing left to open it: the child refuses every prompt with "the process is
// draining" for the life of the process while admission is open. This is the
// reconcile that follows the settlement, and it is what reopen is for — it
// names the recorded operation and, for a gate that holds another one, reads
// the ID the child holds and withdraws that (withdrawChildGate). It changes
// nothing on an owner whose gate is open, and does nothing while an operation
// is live, where the gates are meant to be shut.
func (f *Fleet) ReopenSettledDrainGates(ctx context.Context) []string {
	d := f.drainOwners()
	if d == nil || d.busy() {
		return nil
	}
	var asked []string
	for _, owner := range d.ownerIDs() {
		child := f.drainChildFor(owner)
		if child == nil {
			continue
		}
		d.reopen(ctx, owner, child)
		asked = append(asked, owner)
	}
	return asked
}

// FinishRestoredWithdrawal settles a withdrawal this process inherited.
//
// A withdrawal commits durably and settles once every owner has thawed, but the
// process that committed it can stop before its last acknowledgement arrives.
// Nothing in the next start asked the owners to open their gates, so the record
// stayed at `withdrawing`, admission stayed shut, and a deployment an operator
// had withdrawn went on answering daemon_draining for work it had already
// agreed to admit (docs/daemon/durable-restart-drain.md, "Withdrawal and
// activation commit compete in one serialized transition").
//
// It runs after owner discovery, so it reaches the children this start found,
// and it does nothing unless the restored record is withdrawing: a drain, an
// activation or a settled outcome is somebody else's decision.
func (f *Fleet) FinishRestoredWithdrawal(ctx context.Context) {
	d := f.drainOwners()
	if d == nil || d.c.Status().Phase != contract.DrainPhaseWithdrawing {
		return
	}
	f.ThawDrainGates(ctx)
}

// drainTargetWatchInterval bounds how long a build that changed under a waiting
// operation goes unreported. It is not a deadline for anything: the same check
// runs at every activation attempt whatever this is, and it is what actually
// refuses the launch.
//
// A drain normally waits minutes rather than hours, and the check is one
// catalog read and two SHA-256 passes over the pair's artifacts, all of it
// already in the page cache. Twenty seconds keeps the report close enough to the
// change that an operator looking at a host sees it, and runs on nothing at all
// while no operation is waiting.
var drainTargetWatchInterval = 20 * time.Second

// startDrainTargetWatch starts the sweep once per fleet, however many times a
// start installs its coordinator (InstallDrainCoordinator is called again by the
// readiness report that closes an activation).
func (f *Fleet) startDrainTargetWatch() {
	if f == nil || f.done == nil {
		return
	}
	f.drainWatchOnce.Do(func() { go f.RunDrainTargetWatch(context.Background()) })
}

// RunDrainTargetWatch re-reads the staged build under a waiting operation until
// ctx ends or the fleet closes, and holds the operation at target_changed when
// the pair it recorded is no longer the pair on disk.
//
// It is the observation half of the design's target-change rule: the record is
// where that state lives, so a build replaced while nobody is asking for an
// activation has to be noticed by the daemon itself rather than by the attempt
// that follows it (docs/daemon/durable-restart-drain.md, "Durability and failed
// activation"). It never retargets and never activates: it only closes the door
// harder, which is a transition an admission decision may always take.
func (f *Fleet) RunDrainTargetWatch(ctx context.Context) {
	ticker := time.NewTicker(drainTargetWatchInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-f.done:
			return
		case <-ticker.C:
			f.checkDrainTarget()
		}
	}
}

// checkDrainTarget asks the coordinator once whether the pair its waiting
// operation recorded is still the pair on disk.
func (f *Fleet) checkDrainTarget() {
	d := f.drainOwners()
	if d == nil {
		return
	}
	if _, err := d.c.ObserveTarget(d.inst); err != nil && !errors.Is(err, ErrDrainTargetChanged) {
		// A hold the journal would not accept is not a hold: the record still
		// says what it said, and the next tick tries again. It is reported here
		// because it is not something an operator's status can show.
		slog.Default().Warn("webbridge: re-read the staged drain target", "err", err)
	}
}

// ownerIDs is every owner the fleet has registered, in a stable order.
func (d *fleetDrain) ownerIDs() []string {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]string, 0, len(d.owners))
	for owner := range d.owners {
		out = append(out, owner)
	}
	sort.Strings(out)
	return out
}

// unreachable records that the fleet has no process for an owner right now, so
// the blocker says which uncertainty holds activation rather than leaving the
// last answer in place.
func (d *fleetDrain) unreachable(owner string) {
	if d == nil || owner == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	o := d.owners[owner]
	if o == nil {
		return
	}
	if o.gone || o.gate == drainGateThawed {
		// An owner already proven gone, or one a withdrawal has already thawed,
		// is not made unresolved by having no process right now. Regressing a
		// thawed owner to "installing" is what left a settled withdrawal unable
		// to settle: nothing asks it to thaw again, so its gate stayed shut and
		// every submission went on answering daemon_draining
		// (docs/daemon/durable-restart-drain.md, "Work that gets to finish").
		return
	}
	if d.c.Status().Phase == contract.DrainPhaseWithdrawing {
		// A process the fleet cannot reach during a withdrawal holds no gate to
		// open: the fence went with the process, or the child starting here was
		// never given one. Recording the gate open is the truthful answer, and
		// it is what keeps a withdrawal from waiting on an acknowledgement from
		// a process that cannot give one.
		d.recordOpenGateLocked(owner)
		return
	}
	o.gate = drainGateInstalling
	o.detail = "the fleet has no reachable process for this owner"
	d.ackLocked(owner, o)
}

// drainOwnerUnreachable reports that the fleet has no process to ask about one
// owner right now, and proves it gone when it can.
//
// The distinction is the whole of a drain's liveness for an owner that leaves:
// "unreachable" is a blocker waiting for a process that may come back, while
// "exited" is an owner whose work is accounted for and which no longer holds
// activation or a withdrawal. A runtime the fleet removed — a discarded agent,
// a retired worker, a failed restore that gave up — is the second, and reporting
// it as the first parked the operation at "installing" for as long as the daemon
// lived.
func (f *Fleet) drainOwnerUnreachable(owner string) {
	d := f.drainOwners()
	if d == nil || owner == "" {
		return
	}
	// The generation is read before the fleet's processes are, so a start that
	// registers the owner again in between is seen by exitIf and not overwritten.
	generation := d.generationOf(owner)
	if f.drainOwnerExited(owner) {
		d.exitIf(owner, generation)
		return
	}
	d.unreachable(owner)
}

// recordOpenGate records that an owner's process carries no gate, which is what
// a withdrawal is waiting to hear from every one of them.
//
// It covers the two owners a withdrawal can never ask directly: a child that
// started while the operation was being withdrawn, so nothing ever fenced it,
// and an owner the fleet has no process for at all. Both hold no admitted work
// and their gates are open, so recording that is the truthful answer rather than
// an admission invented on their behalf — and it is what lets the withdrawal
// settle instead of waiting for an acknowledgement no process can give
// (docs/daemon/durable-restart-drain.md, "Durability and failed activation").
func (d *fleetDrain) recordOpenGate(owner string) {
	if d == nil || owner == "" {
		return
	}
	if d.c.Status().Phase != contract.DrainPhaseWithdrawing {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.recordOpenGateLocked(owner)
}

// recordOpenGateLocked is recordOpenGate for a caller that holds d.mu.
func (d *fleetDrain) recordOpenGateLocked(owner string) {
	o := d.memberLocked(owner, owner)
	o.gate, o.reportGate = drainGateThawed, drainGateThawed
	o.detail, o.reportDetail = "", ""
	d.ackLocked(owner, o)
}

// thaw asks one live owner's process to withdraw the drain and records what it
// answered. An owner that reports its gate open again has thawed; anything else
// — an error, a refusal, an answer this build cannot name — leaves it thawing,
// which keeps the withdrawal visible and retryable.
func (d *fleetDrain) thaw(ctx context.Context, owner string, child *Child) {
	if d == nil || owner == "" || child == nil {
		return
	}
	id := d.operationID()
	if id == "" {
		return
	}
	thawed, err := d.withdrawChildGate(ctx, child, id)
	if err != nil {
		d.mu.Lock()
		if o := d.owners[owner]; o != nil {
			o.gate, o.reportGate = drainGateThawing, drainGateThawing
			o.detail = "the owner has not acknowledged the withdrawal: " + err.Error()
			o.reportDetail = o.detail
			d.ackLocked(owner, o)
		}
		d.mu.Unlock()
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	o := d.owners[owner]
	if o == nil {
		return
	}
	if thawed {
		o.gate, o.reportGate = drainGateThawed, drainGateThawed
		o.detail, o.reportDetail = "", ""
	} else {
		o.gate, o.reportGate = drainGateThawing, drainGateThawing
		o.detail = "the owner has not acknowledged the withdrawal"
		o.reportDetail = o.detail
	}
	d.ackLocked(owner, o)
}

func (f *Fleet) Close() {
	// A re-exec or an activation leaves the agents running for the next image
	// to reattach to; any other exit ends them, as it always has (fast
	// restart, R1 decision 6).
	detach := f.closeDetaches.Load()
	f.closeOnce.Do(func() { close(f.done) })
	// Start-up recovery is stopped first, and waited for a bounded time: an
	// attempt in flight may still be starting a runtime, and it must not be
	// left driving a worker this Close is about to detach. Work still queued
	// is simply dropped — its records survive for the next start.
	f.stopRecovery()
	f.closeAllTerminals()
	f.stopControl()
	f.stopProjectChildren(detach)
	f.stopEgress()
	f.mu.Lock()
	rts := make([]*agentRuntime, 0, len(f.runtimes))
	for _, rt := range f.runtimes {
		rts = append(rts, rt)
	}
	f.runtimes = make(map[string]*agentRuntime)
	f.sessionAgent = make(map[string]string)
	f.mu.Unlock()

	// The working-draft store releases its journal and ownership lock with the
	// bridge; a failed close leaves nothing a caller could still write.
	if f.workingDrafts != nil {
		_ = f.workingDrafts.Close()
	}
	// The backlog's journal and ownership lock go the same way.
	f.backlogMu.Lock()
	backlog := f.backlog
	f.backlogMu.Unlock()
	if backlog != nil {
		_ = backlog.Close()
	}

	// The bridge is going away. On a re-exec or an activation the agents are
	// not: detaching leaves each container running under its name and each
	// socket-served agent serving its own socket, so Open reattaches to it on
	// the next start instead of spawning a duplicate. On a plain stop a
	// socket-served agent is stopped rather than detached — a daemon that is
	// stopping must not leave agents behind — while a container keeps the
	// behaviour it always had (fast restart, R1 decision 6).
	//
	// An agent on a project's child is skipped: stopProjectChildren has
	// already dealt with that child, and it holds no work of the agent's to
	// reattach to (P4 D10).
	var wg sync.WaitGroup
	for _, rt := range rts {
		if rt.project != nil || rt.child == nil {
			continue
		}
		wg.Add(1)
		go func(rt *agentRuntime) {
			defer wg.Done()
			if !detach && rt.child.socketServed() {
				rt.child.Stop()
				return
			}
			rt.child.Detach()
		}(rt)
	}
	wg.Wait()

	// Last, with no lock held: stop the loops that write in the state directory
	// and wait for them and for any delivery still saving its receipt, so
	// nothing lands there after Close returns.
	f.closeBackground()
}

// SetCloseDetaches marks this fleet's close as a re-exec or an activation: the
// agents and project children that can outlive this process are detached
// instead of stopped, so the next daemon image reattaches to them (fast restart,
// R1 decision 6).
//
// It is set by the daemon when it decides to replace its process image, and
// nowhere else: a signal, a plain stop and a failed listener all take the
// stop path, which is what makes a stop still end the agents.
func (f *Fleet) SetCloseDetaches(detach bool) { f.closeDetaches.Store(detach) }
