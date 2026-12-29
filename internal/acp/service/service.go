// Package service is the agent side of the client seam (P3 R1): it
// implements acpclient.Host and acpclient.Session over a runtime's state
// and the functions its Deps carry. acp's handlers call it, and embedded mode
// serves it over an in-memory pipe (P3 plan 8).
//
// It must not import internal/app or internal/acp: app builds its Deps
// and returns its types, and acp imports app.
package service

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"

	"marshal/internal/acpclient"
	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/commands"
	"marshal/internal/imagepayload"
	"marshal/internal/interaction"
	"marshal/internal/llm/provider"
	"marshal/internal/llm/schema"
	"marshal/internal/preferences"
	"marshal/internal/pubsub"
	"marshal/internal/repo/gitinfo"
	"marshal/internal/skilldraft"
	"marshal/internal/skills"
	"marshal/internal/tools/native"
	"marshal/internal/trust"
	"marshal/internal/viewmodel"
	"marshal/internal/watch"
	"marshal/internal/worktree"
)

// Deps is what the adapter serves. Each P2 plan adds its group's
// dependencies (C4).
type Deps struct {
	State *session.State
	// Context bounds the session's event subscriptions. Nil means
	// context.Background().
	Context context.Context
	// The runtime's brokers. A nil broker is not subscribed.
	Jobs      *pubsub.Broker[native.JobEvent]
	Watches   *pubsub.Broker[watch.Event]
	Steering  *pubsub.Broker[session.SteeringEvent]
	Workspace *pubsub.Broker[session.WorkspaceEvent]
	Subagents *pubsub.Broker[session.SubagentEvent]
	// GitInfo reads the git info for a directory. Nil means gitinfo.Read.
	GitInfo func(dir string) gitinfo.Info
	// ProjectID is the project's database ID, for the sheet's turn metrics
	// and repo counts. The database itself is the state's.
	ProjectID int64
	// ReferenceFinder answers Callers. Nil means no callers lookups.
	ReferenceFinder ReferenceFinder

	// AccessRequest and ResolveAccess are the runtime's access seam:
	// AccessRequest returns the typed access request waiting for a decision,
	// settling one that asks for nothing, and ResolveAccess validates and
	// settles a choice. Without both, ReconcileAccess settles every typed
	// access request as failed instead of presenting it.
	AccessRequest func() (session.AccessRequest, bool)
	ResolveAccess func(session.AccessChoice) (session.AccessResult, error)

	// Work is the runtime's work service. Nil means the session serves no
	// work: Work reports false, and the work calls fail.
	Work viewmodel.WorkService

	// SetInteraction and SetEffort are the runtime's interaction and effort
	// setters. Each reads the runtime's current state, so the same Deps keep
	// working after a swap. Without one, the matching Session call fails.
	SetInteraction func(interaction.Patch) (interaction.State, error)
	SetEffort      func(level string) (applies string, err error)

	// Runner returns the runtime's current agent runner, or nil while the
	// provider is not built. A nil func means the session never has one.
	Runner func() Runner
	// Review, RunAgent, Suggest and VerifyProposal are the runtime's calls.
	// Each reads the runtime's current state, so the same Deps keep working
	// after a swap. Without one, the matching Session call fails.
	Review         func(ctx context.Context, params acpwire.ReviewParams) error
	RunAgent       func(ctx context.Context, params acpwire.AgentRunParams) error
	Suggest        func(ctx context.Context, lastMessage string) (string, error)
	VerifyProposal func(ctx context.Context) (acpwire.VerifyCommands, error)
	// Reflect is the runtime's tool-free one-shot provider call: one
	// schema.ChatRequest through the session's configured model and provider.
	// Nil means the session has no configured model: Reflect refuses with
	// CodeNoRunner without a model call.
	Reflect func(ctx context.Context, req schema.ChatRequest) (schema.ChatMessage, error)
	// LearnDraft is the runtime's tool-free one-shot provider call for
	// /learn's drafting pass. Nil means the session cannot draft: Learn
	// reports the manual path and makes no model call.
	LearnDraft func(ctx context.Context, req schema.ChatRequest) (schema.ChatMessage, error)
	// LearnLearner returns the bounded read-only repository view a /learn
	// run inspects. Nil means no repository evidence is gathered.
	LearnLearner func() skilldraft.SkillLearner

	// Suggestions is the project suggestion ledger. Nil means the session
	// uses its state's project database, which satisfies SuggestionStore.
	// With neither, every suggestion call refuses with CodeNoDatabase.
	Suggestions SuggestionStore
	// SuggestionLessons converts a reviewed suggestion into a host
	// preference. Nil means New assigns the session itself, which satisfies
	// SuggestionLessonSource.
	SuggestionLessons SuggestionLessonSource
	// Preferences is the host-local preference ledger. Nil means the session
	// has no ledger: every preference call refuses with CodeNoDatabase, while
	// /reflect and project lessons keep working.
	Preferences preferences.Ledger
	// PreferenceInference reports whether /reflect asks the configured model
	// for one possible personal preference. Nil means true, the documented
	// default.
	PreferenceInference func() bool

	// Swarm, NewPlanRun, PlanPreflight and AuthorPlan are the runtime's
	// pipeline calls. Each reads the runtime's current orchestrator or
	// factory, so the same Deps keep working after a swap and a reload.
	// Without one, the matching Session call refuses with CodeNoRunner.
	Swarm         func(ctx context.Context, params acpwire.SwarmParams) error
	NewPlanRun    func(params acpwire.SDDParams) (PlanRun, error)
	PlanPreflight func(ctx context.Context, params acpwire.PlanPreflightParams) (acpwire.PlanPreflight, error)
	AuthorPlan    func(ctx context.Context, params acpwire.AuthorPlanParams) (acpwire.AuthoredPlan, error)

	// End is the runtime's end service. Without it the session has no work to
	// warn about: ActiveWork is empty, AcceptEnd accepts, WaitForEnd settles
	// at once, and RunExitAnalysis refuses with CodeNoRunner.
	End EndService
	// Commands is the runtime's slash-command registry. Without it the session
	// lists no commands and runs none.
	Commands *commands.Registry
	// NewSession creates a session in the runtime and returns its state.
	// Without it, Host.NewSession fails.
	NewSession func(name string) (*session.State, error)
	// TrustPrompt is the directory whose trust decision is pending, "" when
	// none is.
	TrustPrompt string
	// DecideTrust records the user's trust decision, as Run's trustDecide
	// does. Without it, DecideTrust fails.
	DecideTrust func(trust.Decision)
	// ApplyTrust applies a trust decision to the running session in place (a
	// daemon session, P4 D8): it records a permanent trust, marks the session
	// trusted and reloads its config with the project layer. Nil means a trust
	// takes effect through the app's restart, which DecideTrust asks for
	// (embedded mode).
	ApplyTrust func(ctx context.Context, decision trust.Decision) error
	// ProjectTrust reports the session's project trust from the engine: the
	// effective decision, the revision a review is of, and the files it covers
	// (plan 6 task 1). It is built from the runtime's own working directory and
	// configured data directory, so no caller can point it at a checkout the
	// session is not attached to. Nil means the session serves no project
	// trust, and ProjectTrust answers errNoProjectTrust.
	ProjectTrust func(ctx context.Context) (acpwire.TrustStatus, error)
	// AcceptProjectTrust records a permanent trust bound to reviewed, or a
	// decline, and applies a permanent trust to the running session in place
	// through the same reload path ApplyTrust uses. A reviewed revision that
	// no longer matches comes back with Changed and no error. Nil means the
	// session serves no project trust.
	AcceptProjectTrust func(ctx context.Context, reviewed string, decision trust.Decision) (acpwire.TrustAcceptResult, error)
	// ManageHooks is the runtime's one hook management dispatch (§8). Nil
	// means the session serves no hook management.
	ManageHooks func(ctx context.Context, req acpwire.HooksRequest) (acpwire.HooksReply, error)
	// TrustHooks lists the project's executable hooks for the trust prompt,
	// even before folder trust. An error reports unavailable without granting
	// anything.
	TrustHooks func() ([]acpwire.HookInfo, error)
	// ApplyTrustWithHooks applies a trust decision together with the explicit
	// hook selections shown beside it. The legacy ApplyTrust serves requests
	// that carry no selections.
	ApplyTrustWithHooks func(ctx context.Context, decision trust.Decision, selections []acpwire.HookSelection) error
	// AcceptWithHooks records a permanent trust or decline together with its
	// explicit hook selections; the legacy AcceptProjectTrust serves requests
	// that carry none.
	AcceptWithHooks func(ctx context.Context, reviewed string, decision trust.Decision, selections []acpwire.HookSelection) (acpwire.TrustAcceptResult, error)
	// Tools reads the runtime's current tool names; false while the runtime
	// has no runner or no registry. Nil means the session has no tools.
	Tools func() ([]string, bool)
	// ExternalAgent names the external agent the runtime's current session
	// runs on; "" is Marshal's own agent, and nil means it cannot say.
	ExternalAgent func() string
	// AgentOptions reports the options of whichever engine runs the session,
	// each with the person's choice as its current value: the external
	// agent's model and effort, or Marshal's own session model and effort.
	// Nil reports an empty list.
	AgentOptions func() []acpwire.AgentOption
	// SetAgentOption records a choice of one of those options. Nil refuses.
	SetAgentOption func(id, value string) ([]acpwire.AgentOption, error)
	// SkillIndex reads the runtime's skill index, the one LoadSkill checks
	// against. Nil, or a nil index, means the session has none.
	SkillIndex func() *skills.Index

	// MarshalAccess, SaveMarshalAccess and SelectMarshalInstance are the
	// session's Studio access surface: the connection its enrollment reached
	// and the built-in access it holds. Without them the session reports the
	// association it can verify for itself and refuses writes — the policy is
	// served by the Studio bridge, and a session that cannot reach one says so
	// rather than inventing authority. Nil never blocks ordinary agent work.
	MarshalAccess         func() (acpwire.MarshalAccessView, error)
	SaveMarshalAccess     func(acpwire.SaveMarshalAccessParams) (acpwire.MarshalAccessView, error)
	SelectMarshalInstance func(acpwire.SelectMarshalInstanceParams) (acpwire.MarshalAccessView, error)

	// Auth is the runtime's credential and OAuth dependency: every provider
	// client and sign-in the adapter builds uses it. Nil means
	// provider.DefaultAuthResolver(), the substitution tui.New used to make.
	Auth provider.AuthResolver
	// ModelCacheDir is the data directory of the model cache and of the
	// clients the probes build, and where preset setup reads the models.dev
	// catalog and the provenance sidecar. Empty means no cache: ListModels
	// finds nothing, and the other cache calls do nothing.
	ModelCacheDir string
	// UsageStore holds the readings providers reported on their own responses.
	// Nil means provider.ResponseUsage, the process's store.
	UsageStore *provider.UsageStore
	// UsagePoller polls the providers that publish plan usage (Ollama Cloud
	// and ChatGPT). Nil means the host's own, which holds each provider to one
	// request a minute and resolves a sign-in through the session's resolver.
	// A caller's own poller brings its own resolver.
	UsagePoller *provider.UsagePoller

	// ReloadConfig is the runtime's config reloader: it rebuilds the runtime
	// from cfg. Nil means the session has no reload path: ReloadConfig and
	// ReconnectMCP report false and change nothing.
	ReloadConfig func(cfg config.Config) error
	// ReloadLayers re-reads the config layers from disk. False means the read
	// failed, and the session keeps the layers it has. Nil means a write
	// refreshes no layers.
	ReloadLayers func() (config.Layers, bool)
	// TrustRefresh advances the permanent-trust record's config hash for dir
	// after a project save. Nil means no hash is refreshed.
	TrustRefresh func(dir string)
	// ConfigWritten is told the path of every user or project config write
	// this session makes, after it succeeds (decision 3). Nil tells no one.
	ConfigWritten func(path string)
	// PendingRestart is the child's pending restart; nil, or a nil answer,
	// means none.
	PendingRestart func() *acpwire.PendingRestart
	// HomeDir is the home directory the user config is found under. Empty
	// means os.UserHomeDir().
	HomeDir string
	// UserConfigPath is the user config file. Empty means
	// config.UserConfigPath of the home directory.
	UserConfigPath string
	// FileIndex reads the repository's indexed file paths. Nil means the
	// session has no index: FileIndex returns none.
	FileIndex func() ([]string, error)
	// Git runs Diff. Nil means worktree.CLIGitOps{}.
	Git worktree.GitOps

	// Images is the payload store. Nil means the session serves no
	// images: session/images_put refuses and a prompt attaching any fails.
	Images *imagepayload.Store
}

// ReferenceFinder resolves what references a symbol. ok is false when no
// language server is ready for the file's language. lsp.SymbolQuery
// satisfies it.
type ReferenceFinder interface {
	References(ctx context.Context, filePath string, line, col int) ([]string, bool)
}

// Host is the in-process transport: it owns the current session and hands out
// a new one on a swap.
type Host struct {
	mu      sync.Mutex
	deps    Deps
	current *Session
	// trustSettled records that a trust was applied in place; the prompt then
	// answers no directory.
	trustSettled bool
	// trustMu serializes in-place applies, so one answer wins.
	trustMu sync.Mutex
	// usageStore and usagePoll answer ProviderUsage: the readings providers
	// reported on their responses, and the poller for the ones that publish a
	// reading. Both are the process's memory, not the conversation's, so they
	// survive a session swap.
	usageStore *provider.UsageStore
	usagePoll  *provider.UsagePoller
	// agentUsage holds each configured external agent's newest plan reading.
	agentUsage *agentUsages
}

// Session is one conversation over a session.State.
type Session struct {
	state   *session.State
	gitInfo func(dir string) gitinfo.Info
	closed  atomic.Bool

	// projectID is the project's database ID, for the sheet's turn metrics
	// and repo counts.
	projectID int64
	// suggestions is Deps.Suggestions: the project suggestion ledger. Nil
	// falls back to the state's own project database.
	suggestions SuggestionStore
	// suggestionLessons is the conversion seam a host preference ledger
	// consumes: Deps.SuggestionLessons, or this session when the runtime
	// supplied none.
	suggestionLessons SuggestionLessonSource
	// preferences is Deps.Preferences: the host-local preference ledger.
	// Nil means the session has no ledger.
	preferences preferences.Ledger
	// preferenceInference is Deps.PreferenceInference: nil means true.
	preferenceInference func() bool
	// headSHA reads a directory's HEAD. Replaceable so the package's tests
	// can move the workspace mid-read.
	headSHA func(dir string) string

	// refs answers Callers. Nil means no callers lookups.
	refs ReferenceFinder

	// tools reads the runtime's current tool names. Nil means the session has
	// no tools.
	tools func() ([]string, bool)

	// externalAgent names the external agent the runtime's current session runs
	// on; "" is Marshal's own, and nil means it cannot say.
	externalAgent func() string
	// agentOptions and setAgentOption are the running engine's options and
	// the way to choose one: the external agent's, or Marshal's own session
	// model and effort.
	agentOptions   func() []acpwire.AgentOption
	setAgentOption func(id, value string) ([]acpwire.AgentOption, error)

	// skillIndex is Deps.SkillIndex. skillListing is the last Skills listing,
	// by source and source name; pluginScans holds the staged plugin scans by
	// token, and pluginSeq numbers them. All three of the last are guarded by
	// mu. skillsWriteMu serializes the read-modify-write of the saved skill
	// preferences — skills.autoload and skills.prefer_shared — so two writes in
	// flight cannot lose one another's key.
	skillIndex    func() *skills.Index
	skillListing  map[string]skills.ScopedSkill
	pluginScans   map[string]*pluginScan
	pluginSeq     uint64
	skillsWriteMu sync.Mutex
	// skillTypeUndo remembers the type ML-04 replaced for each managed
	// copy, by (scope, source), for a type undo. Guarded by mu; it is
	// session-owned memory and is not persisted across restart.
	skillTypeUndo map[string]skillTypeUndo
	// learnDraft and learnLearner are Deps.LearnDraft and
	// Deps.LearnLearner: the session's tool-free drafting call and its
	// bounded read-only repository view. learnLearner is guarded by
	// skillsWriteMu, the learned evidence source the type-undo map's
	// neighbour.
	learnDraft   func(ctx context.Context, req schema.ChatRequest) (schema.ChatMessage, error)
	learnLearner func() skilldraft.SkillLearner

	// marshalAccess, saveMarshalAccess and selectMarshalInstance are
	// Deps.MarshalAccess and its writes. Without them the session reports the
	// Studio association it can verify for itself and refuses a write.
	marshalAccess         func() (acpwire.MarshalAccessView, error)
	saveMarshalAccess     func(acpwire.SaveMarshalAccessParams) (acpwire.MarshalAccessView, error)
	selectMarshalInstance func(acpwire.SelectMarshalInstanceParams) (acpwire.MarshalAccessView, error)

	// accessRequest and resolveAccess are the runtime's access seam. Without
	// both, ReconcileAccess settles every typed access request as failed
	// instead of presenting it.
	accessRequest func() (session.AccessRequest, bool)
	resolveAccess func(session.AccessChoice) (session.AccessResult, error)

	// work is Deps.Work. workSnap is the newest work snapshot the session
	// kept, and workConv the conversation its seed bound. workSnap and
	// workConv are guarded by mu.
	work     viewmodel.WorkService
	workSnap acpwire.WorkSnapshot
	workConv string

	// setInteraction and setEffort are the runtime's setters. Nil means the
	// matching call fails.
	setInteraction func(interaction.Patch) (interaction.State, error)
	setEffort      func(string) (string, error)

	// manageHooks is Deps.ManageHooks: the runtime's hook management dispatch.
	manageHooks func(context.Context, acpwire.HooksRequest) (acpwire.HooksReply, error)

	// runner, review, runAgent, suggest and verifyProposal are the runtime's
	// calls. Nil means the matching call fails.
	runner         func() Runner
	review         func(context.Context, acpwire.ReviewParams) error
	runAgent       func(context.Context, acpwire.AgentRunParams) error
	suggest        func(context.Context, string) (string, error)
	verifyProposal func(context.Context) (acpwire.VerifyCommands, error)
	reflect        func(context.Context, schema.ChatRequest) (schema.ChatMessage, error)
	swarm          func(context.Context, acpwire.SwarmParams) error
	newPlanRun     func(acpwire.SDDParams) (PlanRun, error)
	planPreflight  func(context.Context, acpwire.PlanPreflightParams) (acpwire.PlanPreflight, error)
	authorPlan     func(context.Context, acpwire.AuthorPlanParams) (acpwire.AuthoredPlan, error)
	// end is the runtime's end service. Nil means the session has no work to
	// warn about.
	end EndService
	// paused is the plan run its human gate paused, nil when none. It is
	// guarded by mu.
	paused PlanRun
	// turn is the run in flight, nil when none. It is guarded by mu.
	turn *turnSlot
	// lastRun is the last finished run, nil until one finishes. It is guarded
	// by mu, and set in the same critical section that releases turn, so a
	// status read never shows neither or both (P4 D4).
	lastRun *acpwire.RunResult

	// cmds is the runtime's slash-command registry. Nil means the session
	// lists no commands and runs none.
	cmds *commands.Registry
	// auth is the runtime's credential and OAuth dependency: Deps.Auth, or
	// provider.DefaultAuthResolver() when the caller supplied none. Never nil.
	auth provider.AuthResolver
	// reloadConfig, reloadLayers, trustRefresh, homeDir and userConfigFile are
	// the runtime's config-write dependencies: Deps.ReloadConfig,
	// Deps.ReloadLayers, Deps.TrustRefresh, Deps.HomeDir and
	// Deps.UserConfigPath.
	reloadConfig   func(cfg config.Config) error
	reloadLayers   func() (config.Layers, bool)
	trustRefresh   func(dir string)
	homeDir        string
	userConfigFile string
	// configWritten and pendingRestart are Deps.ConfigWritten and
	// Deps.PendingRestart: the child's record of its own writes and its
	// pending restart (decision 3).
	configWritten  func(path string)
	pendingRestart func() *acpwire.PendingRestart
	// modelCacheDir is Deps.ModelCacheDir, for preset setup's catalog and
	// provenance sidecar.
	modelCacheDir string
	// fileIndex is Deps.FileIndex, and git is Deps.Git or
	// worktree.CLIGitOps{}, never nil.
	fileIndex func() ([]string, error)
	git       worktree.GitOps
	// images is Deps.Images. Nil means the session serves no images: an
	// upload or a prompt attaching one is refused.
	images *imagepayload.Store
	// actions holds the row actions of the most recent results that minted
	// any, by ID; actionResults lists each such result's IDs, oldest first;
	// actionSeq numbers them. All three are guarded by mu.
	actions       map[string]func(*session.State) commands.Result
	actionResults [][]string
	actionSeq     uint64

	// ctx bounds the event subscriptions; cancel releases them.
	ctx    context.Context
	cancel context.CancelFunc

	// mu guards the signal channel, the values the event loop keeps and the
	// sheet cache.
	mu            sync.Mutex
	changed       chan struct{}
	changedClosed bool
	receipts      map[string]session.SteeringReceipt
	resume        *acpwire.WatchResume
	resumeSeq     uint64
	sheet         sheetCache
	// localKeys holds the minted key of each open unregistered prompt, by the
	// prompt's pointer; localSeq numbers them. Both are guarded by mu.
	localKeys map[any]string
	localSeq  uint64

	// stackMu guards the projection memos below. It is separate from mu so a
	// stack read never waits on the event loop's values or the sheet cache.
	stackMu sync.Mutex
	// mainMemo remembers the session's own transcript's last projection.
	mainMemo viewmodel.WireMemo
	// subMemo remembers the last drilled subagent's projection, and subMemoID
	// names the subagent it serves. The TUI reads one subagent at a time, so a
	// read of another one resets it.
	subMemo   viewmodel.WireMemo
	subMemoID int64
}

var (
	_ acpclient.Host    = (*Host)(nil)
	_ acpclient.Session = (*Session)(nil)
)

// errSessionClosed is what a session a swap replaced answers with (spec C4).
var errSessionClosed = &acpwire.Error{
	Code:    acpwire.CodeSessionClosed,
	Message: "inproc: the session was replaced",
}

// New builds the host and the session over d.State.
func New(d Deps) (*Host, *Session) {
	sess := withSuggestionLessons(withExternalAgent(withRecord(newSession(d), d), d), d)
	h := &Host{deps: d, current: sess}
	h.usageStore = d.UsageStore
	if h.usageStore == nil {
		h.usageStore = provider.ResponseUsage
	}
	h.usagePoll = d.UsagePoller
	if h.usagePoll == nil {
		h.usagePoll = &provider.UsagePoller{Auth: h.AuthResolver()}
	}
	h.agentUsage = newAgentUsages(func() string {
		if st := h.currentState(); st != nil {
			return st.WorkingDir
		}
		return ""
	})
	return h, sess
}

// withRecord gives sess the child's record dependencies (decision 3): the
// config write it reports and the pending restart its status carries. They are
// applied here rather than in newSession so every construction path keeps them.
func withRecord(sess *Session, d Deps) *Session {
	sess.configWritten = d.ConfigWritten
	sess.pendingRestart = d.PendingRestart
	return sess
}

// withExternalAgent gives sess the runtime's external agent, which its status
// names. Like withRecord it is applied here, not in newSession, so every
// construction path keeps it.
func withExternalAgent(sess *Session, d Deps) *Session {
	sess.externalAgent = d.ExternalAgent
	sess.agentOptions = d.AgentOptions
	sess.setAgentOption = d.SetAgentOption
	return sess
}

// swap closes the current session and returns a new one over state. It is the
// host's own swap path: NewSession is what callers use, and it reaches this
// after the runtime has created the state.
//
// The close is deliberately minimal — it marks the session closed, cancels its
// run and its change signal — because the runtime has already quiesced and shut
// the replaced state down before it builds the new one. Deps.NewSession must
// keep that promise: a factory that leaves the old state alive would leave the
// swapped-out session's pending requests open.
func (h *Host) swap(state *session.State) *Session {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.current != nil {
		h.current.close()
	}
	d := h.deps
	d.State = state
	sess := withSuggestionLessons(withExternalAgent(withRecord(newSession(d), d), d), d)
	h.current = sess
	return sess
}

// withSuggestionLessons gives sess the conversion seam ML-03 consumes: the
// runtime's SuggestionLessons, or the session itself when none was supplied.
// Like withRecord it is applied in every construction path, not newSession.
func withSuggestionLessons(sess *Session, d Deps) *Session {
	if d.SuggestionLessons == nil {
		d.SuggestionLessons = sess
	}
	sess.suggestionLessons = d.SuggestionLessons
	return sess
}

// SharedFilesystem reports whether a path the agent names is also a path on
// this machine. The in-process adapter runs in the same process, so it does.
func (h *Host) SharedFilesystem() bool { return true }

// AuthResolver returns the resolver the adapter builds with: Deps.Auth, or the
// production default when it was nil. Never nil. It exists for app's wiring
// test and goes with the adapter in P3.
func (h *Host) AuthResolver() provider.AuthResolver {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.deps.Auth != nil {
		return h.deps.Auth
	}
	return provider.DefaultAuthResolver()
}

// ID is the session's ID. A closed session keeps answering with its final
// value (C4), which holds because its state never changes.
func (s *Session) ID() string { return s.state.SessionID() }

// State returns the session state this session serves. Tests use it to
// reach the state behind a model, and the TUI cannot: it holds only the wire
// types.
func (s *Session) State() *session.State { return s.state }

// reportConfigWrite tells the child's record about a config write the host made
// in this session, after it succeeded (decision 3). A host with no record tells
// no one.
func (h *Host) reportConfigWrite(path string) {
	if fn := h.clientDeps().ConfigWritten; fn != nil {
		fn(path)
	}
}

// reportConfigWrite tells the child's record about a config write this session
// made, after it succeeded (decision 3). A session with no record tells no one.
func (s *Session) reportConfigWrite(path string) {
	if s.configWritten != nil {
		s.configWritten(path)
	}
}

// Status is the session's current status (C5). It reads the state one field at
// a time, as the TUI read them before, so the value is not one atomic
// snapshot. A closed session keeps answering with its final value (C4).
func (s *Session) Status() acpwire.SessionStatus {
	st := s.state
	used, window := st.TurnUsage()
	effort := st.EffortOverride()
	access := st.InteractionState()
	act := st.Activity()
	ws := st.Workspace()
	bi := st.BrowserInfo()
	sb := st.SandboxInfo()
	gate := st.SDDGate()
	// An empty queue encodes as absent under omitempty, so keep it nil rather
	// than the non-nil empty slice SteeringQueue returns.
	queue := st.SteeringQueue()
	if len(queue) == 0 {
		queue = nil
	}
	snap := st.SteeringSnapshot()
	// The run in flight and the last finished run are set and cleared together
	// under mu, so one read sees one run's worth of both (P4 D4).
	s.mu.Lock()
	var run *acpwire.Run
	if s.turn != nil && s.turn.run != nil {
		cp := *s.turn.run
		run = &cp
	}
	var lastRun *acpwire.RunResult
	if s.lastRun != nil {
		cp := *s.lastRun
		lastRun = &cp
	}
	s.mu.Unlock()

	extAgent := s.externalAgentName()
	activeRoute := routeOf(st.ActiveRoute())
	var turnRoute *acpwire.Route
	if r, ok := st.TurnRoute(); ok {
		route := routeOf(r)
		turnRoute = &route
	}
	if extAgent != "" {
		// An external agent's session names the agent's model and effort,
		// and never Marshal's own route.
		if r, ok := st.DisplayRoute(); ok {
			route := routeOf(r)
			activeRoute = route
			turnRoute = &route
		} else {
			activeRoute = acpwire.Route{}
			turnRoute = nil
		}
	}

	status := acpwire.SessionStatus{
		WorkingDir:    st.WorkingDir,
		Title:         st.Title(),
		GenerationSeq: st.Generation().Seq,
		LeafID:        st.LeafID(),
		Branches:      st.Branches(),
		ActiveRoute:   activeRoute,
		TurnUsed:      used,
		TurnWindow:    window,
		Quota:         quotaOf(st.TurnQuota()),
		Effort: acpwire.Effort{
			Level:    effort.Level,
			Provider: effort.Provider,
			Model:    effort.Model,
		},
		Interaction:     interactionOf(access),
		SudoUnlock:      st.SudoUnlockEnabled(),
		Trusted:         st.Trusted(),
		HasBackup:       st.HasBackup(),
		Activity:        activityWire(act),
		SubagentRunning: st.HasRunningSubagent(),
		Run:             run,
		LastRun:         lastRun,
		AgentReady:      s.currentRunner() != nil,
		ExternalAgent:   extAgent,
		Workspace: acpwire.Workspace{
			ProjectRoot:  ws.ProjectRoot,
			ActiveRoot:   ws.ActiveRoot,
			Branch:       ws.Branch,
			BaseSha:      ws.BaseSha,
			TargetBranch: ws.TargetBranch,
		},
		Browser: acpwire.Browser{
			Active:      bi.Active,
			ToolName:    bi.ToolName,
			URL:         bi.URL,
			Title:       bi.Title,
			Mode:        bi.Mode,
			SessionOpen: bi.SessionOpen,
			UpdatedAt:   acpwire.Millis(bi.UpdatedAt),
		},
		Sandbox: acpwire.Sandbox{
			Backend:          sb.Backend,
			NetworkIsolation: sb.NetworkIsolation,
			AllowNetwork:     st.ConfigSnapshot().Tools.Shell.AllowNetwork,
		},
		Steering: acpwire.Steering{
			Queue: queue,
			State: viewmodel.SteeringStateOf(snap),
		},
		RunningJobs: st.RunningJobsCount(),
		Subagents:   subagentsOf(st.Subagents()),
		// Which child controls this session registers: steering and stopping
		// a live child, observing it, and binding per-session child settings
		// at creation. Absent means unsupported, so this one field is what a
		// Studio client reads instead of guessing.
		SubagentControls: acpwire.MarshalSubagentCapabilities(),
		// The ordinary child settings and the digest of the config and route
		// inputs they were derived from, for a client that bound its own
		// snapshot at creation. Nil until the runtime has derived them.
		SubagentDefaults: subagentDefaultsOf(st),
		Swarm:            swarmOf(st.SwarmProgress()),
		SDD:              sddOf(st.SDDProgress()),
		SDDGate: acpwire.SDDGate{
			TaskN:     gate.TaskN,
			Question:  gate.Question,
			TaskTitle: gate.TaskTitle,
			Report:    gate.Report,
		},
		Git: gitOf(s.gitInfo(ws.ActiveRoot)),
		// The count the status line shows. The session refreshes it on turn
		// boundaries and workspace moves, never during render.
		ChangedFiles: s.changedFiles(),
		// The skill load gate: whether it is on, and its sticky decisions.
		// Decisions stay nil when there are none, so an empty gate encodes
		// as absent under omitempty.
		SkillGate: skillGateOf(st),
	}
	status.TurnRoute = turnRoute
	if rec, ok := s.latestReceipt(snap.TurnID); ok {
		receipt := viewmodel.SteeringReceiptOf(rec)
		status.Steering.Receipt = &receipt
	}
	if notice, ok := st.Notice(); ok {
		n := noticeWire(notice)
		status.Notice = &n
	}
	status.WatchResume = s.watchResume()
	// The pending restart the child's last project/state answer left, or nil
	// while it is current (decision 4).
	if s.pendingRestart != nil {
		status.Restart = s.pendingRestart()
	}
	// The two files a config write changes, when the agent can locate them. A
	// home it cannot find leaves the user path empty rather than failing a
	// read that never blocks.
	if path, err := userConfigPath(Deps{HomeDir: s.homeDir, UserConfigPath: s.userConfigFile}); err == nil {
		status.UserConfigPath = path
	}
	if path := s.projectConfigPath(); path != "" {
		status.ProjectConfigPath = path
	}
	return status
}

// SendNow submits one Send now request: its text goes to the running turn at
// the next safe boundary, interrupting the operation in flight. The receipt is
// in Status before SendNow returns.
//
// Acceptance is a bounded, memory-only call, so ctx is not consulted. A
// refused request comes back unchanged, so the TUI shows the state's text as it
// always has.
func (s *Session) SendNow(ctx context.Context, req acpwire.SendNowRequest) (acpwire.SteeringReceipt, error) {
	if s.closed.Load() {
		return acpwire.SteeringReceipt{}, errSessionClosed
	}
	receipt, err := s.state.SubmitSendNow(session.SendNowRequest{
		SessionID: req.SessionID,
		TurnID:    req.TurnID,
		RequestID: req.RequestID,
		Text:      req.Text,
	})
	if err != nil {
		return acpwire.SteeringReceipt{}, err
	}
	// A swap can land between the check above and the submission. The receipt
	// would then belong to a session that no longer exists, so refuse it rather
	// than keep it and signal a channel that is already closed.
	if s.closed.Load() {
		return acpwire.SteeringReceipt{}, errSessionClosed
	}
	s.absorbReceipt(receipt)
	s.signal()
	return viewmodel.SteeringReceiptOf(receipt), nil
}

// externalAgentName is the external agent the session's turns run on, as the
// runtime names it; "" is Marshal's own.
func (s *Session) externalAgentName() string {
	if s.externalAgent == nil {
		return ""
	}
	return s.externalAgent()
}

// AgentOptions answers the options of whichever engine runs the session: the
// external agent's model and effort, or Marshal's own session model and
// effort. Options is never nil.
func (s *Session) AgentOptions() acpwire.AgentOptions {
	if s.agentOptions == nil {
		return acpwire.AgentOptions{Options: []acpwire.AgentOption{}}
	}
	options := s.agentOptions()
	if options == nil {
		options = []acpwire.AgentOption{}
	}
	return acpwire.AgentOptions{Options: options}
}

// SetAgentOption chooses one of the session's options: the external agent's
// when it runs on one, else Marshal's own session model or effort.
func (s *Session) SetAgentOption(id, value string) (acpwire.AgentOptions, error) {
	if s.setAgentOption == nil {
		return acpwire.AgentOptions{}, fmt.Errorf("This session cannot change its model or effort.")
	}
	options, err := s.setAgentOption(id, value)
	if err != nil {
		return acpwire.AgentOptions{}, err
	}
	if options == nil {
		options = []acpwire.AgentOption{}
	}
	return acpwire.AgentOptions{Options: options}, nil
}

// interactionOf copies an interaction state onto the wire. Status uses it
// too, so the two never disagree about which fields cross the seam.
func interactionOf(s interaction.State) acpwire.Interaction {
	return acpwire.Interaction{
		Mode:     string(s.Mode),
		Auto:     s.Auto,
		System:   s.System,
		Revision: s.Revision,
	}
}

// subagentDefaultsOf maps the session's ordinary child settings onto the wire,
// with the digest of the config and route inputs they came from. Nil until the
// runtime has derived them, so a client never reads a zero default as a real
// one.
func subagentDefaultsOf(st *session.State) *acpwire.SubagentDefaults {
	defaults, ok := st.SubagentDefaults()
	if !ok {
		return nil
	}
	return &acpwire.SubagentDefaults{
		Settings: acpwire.SubagentSettings{
			Enabled:     defaults.Settings.Enabled,
			Model:       defaults.Settings.Model,
			Concurrency: defaults.Settings.Concurrency,
		},
		Digest: defaults.Digest,
	}
}

// routeOf copies a session route onto the wire.
func routeOf(r session.RouteInfo) acpwire.Route {
	return acpwire.Route{
		Role:             string(r.Role),
		Profile:          r.Profile,
		Preset:           r.Preset,
		Provider:         r.Provider,
		Model:            r.Model,
		LocalOnly:        r.LocalOnly,
		Thinking:         r.Thinking,
		ReasoningCapable: r.ReasoningCapable,
		Active:           r.Active,
	}
}

// quotaOf copies the provider's quota onto the wire, converting the seconds
// and minutes it reports into milliseconds. A nil quota stays nil.
func quotaOf(q *schema.QuotaInfo) *acpwire.Quota {
	if q == nil {
		return nil
	}
	return &acpwire.Quota{
		PlanType:              q.PlanType,
		PrimaryUsedPercent:    q.PrimaryUsedPercent,
		PrimaryResetAfterMs:   int64(q.PrimaryResetAfterSecs) * 1000,
		PrimaryWindowMs:       int64(q.PrimaryWindowMinutes) * 60000,
		SecondaryUsedPercent:  q.SecondaryUsedPercent,
		SecondaryResetAfterMs: int64(q.SecondaryResetAfterSecs) * 1000,
		SecondaryWindowMs:     int64(q.SecondaryWindowMinutes) * 60000,
	}
}
