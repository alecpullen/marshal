package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"marshal/internal/agent"
	"marshal/internal/agent/swarm"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/contextpack"
	"marshal/internal/credentials"
	"marshal/internal/db"
	"marshal/internal/extagent"
	"marshal/internal/filetrack"
	"marshal/internal/hooks"
	"marshal/internal/imagepayload"
	"marshal/internal/interaction"
	"marshal/internal/llm/embedding"
	"marshal/internal/llm/pricing"
	"marshal/internal/llm/provider"
	"marshal/internal/llm/provider/modelcache"
	"marshal/internal/llm/provider/oauthworker"
	"marshal/internal/llm/routing"
	"marshal/internal/llm/schema"
	"marshal/internal/lsp"
	"marshal/internal/oauth"
	"marshal/internal/pathutil"
	"marshal/internal/pipeline"
	"marshal/internal/pubsub"
	"marshal/internal/repo"
	"marshal/internal/rollover"
	"marshal/internal/sandbox"
	"marshal/internal/sddauthor"
	"marshal/internal/skills"
	"marshal/internal/snapshot"
	"marshal/internal/subagentwork"
	"marshal/internal/tools/desktop"
	"marshal/internal/tools/desktop/browser"
	"marshal/internal/tools/mcp"
	"marshal/internal/tools/native"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
	"marshal/internal/trust"
	"marshal/internal/watch"
	"marshal/internal/worker"
	"marshal/internal/worktree"
)

// errWatchSampleNotApproved is the typed non-approved result a background
// watch sample returns. A watch never opens an unsolicited approval prompt:
// the next sample that is not currently Allow reports through the watch's
// existing error handling instead.
var errWatchSampleNotApproved = errors.New("watch command sample requires interaction approval")

// watchSampleAttempt captures one command watch sample as a fresh logical
// invocation. The caller re-reads the current workspace before building it, so
// the next sample always reflects the owner's current root.
func watchSampleAttempt(command, dir string) policy.CommandAttempt {
	return policy.CommandAttempt{
		InvocationID: fmt.Sprintf("watch-sample-%d", time.Now().UnixNano()),
		ToolName:     "shell.run",
		Input:        policy.ShellInput{Command: command, Dir: dir, WorkspaceRoot: dir},
	}
}

// authorizeWatchSample evaluates one captured sample against the live owner
// authority and admits exactly that attempt. Only DecisionAllow is admitted;
// Confirm, missing capability and Deny return the typed non-approved error, so
// a background watch never becomes an unsolicited approval prompt.
func authorizeWatchSample(ctx context.Context, az *policy.Authorizer, attempt policy.CommandAttempt) (*policy.Admission, error) {
	call := policy.Call{InvocationID: attempt.InvocationID, ToolName: attempt.ToolName, Shell: &attempt.Input}
	proof, evaluation, err := az.Evaluate(ctx, call)
	if err != nil {
		return nil, err
	}
	if evaluation.Decision != policy.DecisionAllow {
		return nil, fmt.Errorf("%w: %s", errWatchSampleNotApproved, evaluation.Decision)
	}
	admission, err := az.BeginCommand(policy.WithAuthorization(ctx, proof), attempt)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errWatchSampleNotApproved, err)
	}
	return admission, nil
}

type configLoader func(config.LoadOptions) (config.Config, error)

// must asserts raw to T, panicking with a descriptive message on mismatch.
// A nil raw yields the zero T. It replaces per-type assert-and-panic blocks.
func must[T any](raw any) T {
	if raw == nil {
		var zero T
		return zero
	}
	v, ok := raw.(T)
	if !ok {
		panic(fmt.Sprintf("runtime: unexpected type %T", raw))
	}
	return v
}

type options struct {
	now                    func() time.Time
	configWithLayersLoader func(config.LoadOptions) (config.Config, config.Layers, error)
	trustResolver          trust.Resolver
	// deferTrustPrompt moves the folder-trust question into the TUI (the
	// interactive path). sessionTrusted carries an inline session-trust
	// answer across the reload loop.
	//
	// clientTrust is WithClientTrust's answer: the session's marshal client
	// answers the trust question, and a trust applies in place (P4 D8). It
	// wins over trustResolver.
	deferTrustPrompt  bool
	sessionTrusted    bool
	clientTrust       bool
	workingDir        string
	homeDir           string
	sessionID         string
	existingSessionID string
	additionalDirs    []string
	shutdownHook      func(ctx context.Context, state *session.State, database *db.DB)
	workers           []worker.Worker
	configReloader    func(config.Config) error
	sessionRouting    config.SessionRouting
	// subagentSettings is the resolved child-settings snapshot a client
	// supplied at session creation, nil when it supplied none. It binds to
	// this runtime's session only and is never written to a config file.
	subagentSettings *session.SubagentSettings
	// hosts is the process's project-host registry (WithHosts). Nil gives the
	// runtime a private one.
	hosts *Hosts
	// authResolver is the credential/OAuth dependency the runtime hands to
	// every credential-backed consumer it builds: provider construction, the
	// OAuth refresh workers and the MCP managers. authResolverSet records an
	// explicit injection (including an explicitly nil one) so an omitted
	// option can select the production default without masking a caller's
	// nil — which is rejected rather than silently swapping in the real
	// OS keychain.
	authResolver    provider.AuthResolver
	authResolverSet bool
	// coordinatorRole composes this runtime as Marshal's coordinator
	// conversation: the coordination-only tool set replaces the standard one
	// and the runner carries the coordinator role (coordinator.go). It is set
	// only by WithCoordinatorRole, so the TUI and every project session are
	// unaffected.
	coordinatorRole bool
	// threadRole composes this runtime as a Marshal thread: the planning
	// role's tools and prompt replace the standard ones (planning.go). It is
	// set only by WithThreadRole.
	threadRole bool
	// externalAgent is the external agent the new session's turns run on
	// (WithExternalAgent); "" is Marshal's own. It binds a new session only:
	// a resumed session keeps the agent its binding names.
	externalAgent string
	// externalAgentOptions are the first choice of the agent's model and
	// effort for a new session on an external agent
	// (WithExternalAgentOptions): option id to value.
	externalAgentOptions map[string]string
	// externalAgentProject is the project root an external agent's new session
	// works for (WithExternalAgentProject). Honored only when externalAgent
	// names one.
	externalAgentProject string
	// externalDial starts an external agent's process. Nil is
	// extagent.StartProcess; tests supply a scripted agent over a pipe.
	externalDial extagent.Dial
}

type Option func(*options)

// ErrInvalidSessionRouting is returned (wrapped) by StartRuntime when the
// routing given to WithSessionRouting names an unknown profile, role or
// preset.
var ErrInvalidSessionRouting = errors.New("invalid session routing")

// ErrAuthResolverRequired is returned by StartRuntime when a caller injects
// an explicitly nil provider.AuthResolver. An omitted option means "use the
// production default"; an explicit nil is a bug in the caller, and treating
// it as "default" would silently point an isolated runtime at the real OS
// keychain.
var ErrAuthResolverRequired = errors.New("app: WithAuthResolver requires a non-nil auth resolver")

// WithAuthResolver pins the credential/OAuth dependency the runtime uses for
// every credential-backed construction: provider building (including Codex
// OAuth engines), the per-provider token-refresh workers, and the MCP
// managers' OAuth token stores. Production omits it, which selects
// provider.DefaultAuthResolver(); tests inject an isolated resolver so no
// part of startup or rebuild can reach the developer's real keychain.
//
// Passing an explicitly nil resolver is rejected at StartRuntime rather than
// quietly falling back to the production default.
func WithAuthResolver(auth provider.AuthResolver) Option {
	return func(opts *options) {
		opts.authResolver = auth
		opts.authResolverSet = true
	}
}

// resolveAuthResolver picks the effective resolver for one runtime. An
// omitted option selects the production default; an explicitly injected
// (therefore nil) resolver is an error.
func resolveAuthResolver(opts options) (provider.AuthResolver, error) {
	if !opts.authResolverSet {
		return provider.DefaultAuthResolver(), nil
	}
	if opts.authResolver == nil {
		return nil, ErrAuthResolverRequired
	}
	return opts.authResolver, nil
}

// ErrInvalidSubagentSettings is returned (wrapped) by StartRuntime when the
// child-settings snapshot given to WithSubagentSettings cannot be enforced.
var ErrInvalidSubagentSettings = errors.New("invalid subagent settings")

// WithSubagentSettings binds a resolved child-settings snapshot to the
// runtime's session. It applies for the life of the session, including across
// config reloads, and to that session only: it is never written to a config
// file and never reaches another session. A snapshot supplied here is
// enforced, not clamped, so an invalid cap fails StartRuntime. The TUI path
// never sets it.
func WithSubagentSettings(settings session.SubagentSettings) Option {
	return func(opts *options) {
		snapshot := settings
		opts.subagentSettings = &snapshot
	}
}

// WithSessionRole names the role the session's own turns run as, so they use
// that role's binding whatever task class a turn falls in (see
// config.SessionRouting.Role). It composes with WithSessionRouting in either
// order.
func WithSessionRole(role routing.AgentRole) Option {
	return func(opts *options) {
		opts.sessionRouting.Role = role
	}
}

// WithSessionModelRouting gives the runtime's session its own model and
// optional initial thinking effort: model is a canonical "<provider>/<model>"
// reference that replaces models.default for this session's turns, and
// thinking ("off", "low", "medium", "high", …; "" for none) sets the effort
// the session starts at. Both survive a config reload. Neither needs a preset
// or an override entry to exist.
//
// It sets those two fields only, so it composes with WithSessionRole and
// WithSessionRouting in either order — unlike them it never replaces the
// whole routing. A session that also names a legacy profile or per-role
// override through WithSessionRouting resolves through the profile chain
// instead, and model is not applied: the profile is the more specific
// transitional request, and honouring the model as well would flip the router
// into direct-model mode and drop the role overrides (see
// config.Config.RoutingConfig).
func WithSessionModelRouting(model, thinking string) Option {
	return func(opts *options) {
		opts.sessionRouting.Model = model
		opts.sessionRouting.Thinking = thinking
	}
}

func WithNow(now func() time.Time) Option {
	return func(opts *options) {
		opts.now = now
	}
}

func WithConfigLoader(loader configLoader) Option {
	return func(opts *options) {
		if loader == nil {
			return
		}
		opts.configWithLayersLoader = func(lo config.LoadOptions) (config.Config, config.Layers, error) {
			cfg, err := loader(lo)
			if err != nil {
				return config.Config{}, config.Layers{}, err
			}
			layers := config.Layers{Default: cfg, User: cfg, Merged: cfg}
			return cfg, layers, nil
		}
	}
}

func WithTrustResolver(r trust.Resolver) Option {
	return func(opts *options) {
		opts.trustResolver = r
	}
}

// WithClientTrust makes the session's marshal client answer the folder-trust
// question (P4 D8): the runtime evaluates trust as embedded mode does, its
// service deps carry the prompt, and a trust applies in place. It wins over
// WithTrustResolver.
//
// Never pass it to an embedding. Embedded mode restarts the process for a
// trust and sets its own prompt, but it does not clear ServiceDeps' ApplyTrust,
// so an embedding that took this option would apply in place instead of
// re-prompting on the next start. Only the daemon's child sessions set it.
func WithClientTrust() Option {
	return func(opts *options) {
		opts.clientTrust = true
	}
}

// withDeferTrustPrompt enables the inline trust flow in tests; Run sets it
// unconditionally in production.
func withDeferTrustPrompt() Option {
	return func(opts *options) { opts.deferTrustPrompt = true }
}

// WithWorkingDir overrides the working directory used for .marshal, the
// database, and config loading. The default is the process's current
// working directory. Intended for tests and headless transports (e.g. ACP)
// that bootstrap from a caller-supplied project path.
func WithWorkingDir(dir string) Option {
	return func(opts *options) {
		opts.workingDir = dir
	}
}

// WithShutdownHook registers a callback invoked during TUI exit after the
// runtime has quiesced and the session is marked ended, but before the
// runtime closes. Tests use it to observe the shutdown window.
func WithShutdownHook(hook func(ctx context.Context, state *session.State, database *db.DB)) Option {
	return func(opts *options) {
		opts.shutdownHook = hook
	}
}

// WithWorker registers a background worker started shutdown-aware by launch.Run.
// Primarily a test seam; production wiring constructs the index watcher.
func WithWorker(w worker.Worker) Option {
	return func(o *options) { o.workers = append(o.workers, w) }
}

// startWorker launches a worker goroutine bound to ctx, tracked by wg.
func startWorker(ctx context.Context, wg *sync.WaitGroup, w worker.Worker, log *slog.Logger) {
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := w.Run(ctx); err != nil {
			log.Warn("worker exited", "worker", w.Name(), "err", err)
		}
	}()
}

// indexEventCompleted is published on a project host's report broker after
// every successful index pass (startup scan or watcher rerun).
const indexEventCompleted = "index.completed"

// WithHomeDir overrides the home directory used to resolve the user config
// and data directories. When empty, the process's real home directory is
// used. Intended for tests so config loads (and the project→user hoist) do
// not touch the developer's real user config.
func WithHomeDir(dir string) Option {
	return func(opts *options) {
		opts.homeDir = dir
	}
}

// WithSessionID pins the session identifier used when the runtime creates a
// new database session. When empty, StartRuntime generates a sess_<unixnano>
// id. Useful for headless transports that want a stable id derived from
// the client (e.g. ACP session id).
func WithSessionID(id string) Option {
	return func(opts *options) {
		opts.sessionID = id
	}
}

// WithExistingSession loads an existing agent session instead of creating a
// new one. The runtime will open the database, locate the project by the
// working directory, verify that the session belongs to that project, load
// the persisted transcript, and abort startup if the state reports a
// LoadError. WithExistingSession is mutually exclusive with WithSessionID.
func WithExistingSession(id string) Option {
	return func(opts *options) {
		opts.existingSessionID = id
	}
}

func WithAdditionalDirectories(dirs []string) Option {
	return func(opts *options) {
		if len(dirs) == 0 {
			return
		}
		opts.additionalDirs = append(opts.additionalDirs, dirs...)
	}
}

func logPath(workingDir string) string {
	return filepath.Join(workingDir, ".marshal", "marshal.log")
}

type routedProviderResolver struct {
	router    *routing.StaticRouter
	cfg       config.Config
	dataDir   string
	mu        *sync.Mutex // guards providers; swarm may resolve roles from concurrent paths
	providers map[string]provider.Provider
	sessionID string
	// auth is the credential/OAuth dependency every provider this resolver
	// builds must use. It is never nil: the runtime resolves the default
	// once at its construction boundary (see resolveAuthResolver) and every
	// copy below carries the same value forward, so no rebuild can fall back
	// to the process-wide default after an isolated startup.
	auth provider.AuthResolver
	// vision is what every runner built from this resolver needs to carry
	// images (see visionWiring). nil in construction-only fixtures; the root
	// runtime sets it once its image store and override registry exist, and
	// the copies below carry it forward.
	vision *visionWiring
	// budgets is the operator-controlled profile-to-slot mapping the daemon
	// passed to this runtime (factory provider pools design, task 2): a capped
	// profile's providers hold request slots in its shared lease directory.
	// Nil leaves every profile uncapped.
	budgets map[string]provider.RequestBudget
	// turnRole is the role Resolve answers for, whatever the task class, for a
	// conversation with a model slot of its own. Empty routes by task class.
	turnRole routing.AgentRole
}

// dbMemoryProvider adapts stored project memories for context-pack
// injection, excluding memories that have been marked stale.
type dbMemoryProvider struct {
	db *db.DB
	// workspace is $MARSHAL_WORKSPACE, read once at construction, so
	// workspace-scoped memories reach agents the bridge spawned into one.
	workspace string
}

func newDBMemoryProvider(database *db.DB) *dbMemoryProvider {
	return &dbMemoryProvider{db: database, workspace: os.Getenv("MARSHAL_WORKSPACE")}
}

// newRoutedProviderResolver builds the resolver for one runtime generation.
//
// auth is the runtime's selected credential/OAuth dependency. The runtime
// paths always pass one explicitly (see resolveAuthResolver). The parameter is
// variadic only so call sites outside this change — test fixtures that predate
// injection — keep compiling: an omitted resolver selects
// unmappedAuthResolver, which fails every credential entry point rather than
// falling back to the production OS keychain.
func newRoutedProviderResolver(cfg config.Config, dataDir string, auth ...provider.AuthResolver) *routedProviderResolver {
	return &routedProviderResolver{
		router:    routing.NewStaticRouter(cfg.RoutingConfig()),
		cfg:       cfg,
		dataDir:   dataDir,
		mu:        &sync.Mutex{},
		providers: make(map[string]provider.Provider),
		sessionID: "",
		auth:      effectiveAuthResolver(firstAuthResolver(auth)),
		budgets:   providerBudgetsFromEnv(),
	}
}

// providerBudgetsFromEnv reads the profile-to-slot mapping the daemon passed to
// this runtime. A mapping that cannot be parsed names no budgets: the daemon
// that wrote it refused anything it could not enforce, so this is a damaged
// environment rather than an operator setting to guess at, and the runtime
// starts uncapped instead of refusing to serve any session.
func providerBudgetsFromEnv() map[string]provider.RequestBudget {
	budgets, err := provider.RequestBudgetsFromEnv()
	if err != nil {
		return nil
	}
	return budgets
}

// firstAuthResolver returns the explicitly supplied resolver, or nil when the
// caller omitted one.
func firstAuthResolver(auth []provider.AuthResolver) provider.AuthResolver {
	if len(auth) == 0 {
		return nil
	}
	return auth[0]
}

// effectiveAuthResolver returns auth when one was selected, and a
// fail-closed resolver otherwise. It never substitutes the production
// default: a code path that forgot to thread the resolver must fail loudly
// before it can open the developer's real credential store.
func effectiveAuthResolver(auth provider.AuthResolver) provider.AuthResolver {
	if auth != nil {
		return auth
	}
	return unmappedAuthResolver{}
}

// unmappedAuthResolver is the credential dependency used when no resolver was
// selected. Every entry point refuses, naming what it refused to do, so a
// missed injection surfaces as a provider/MCP failure in the test that
// provoked it instead of reaching the real OS keychain.
type unmappedAuthResolver struct{}

func (unmappedAuthResolver) OpenStore(service string) (credentials.Store, error) {
	return nil, fmt.Errorf("app: no auth resolver was selected; refusing to open the OS credential store for %q", service)
}

func (unmappedAuthResolver) CodexOAuthEngine(name string) (*oauth.Engine, error) {
	return nil, fmt.Errorf("app: no auth resolver was selected; refusing to build the production OAuth engine for %q", name)
}

// withSessionID returns a copy of the resolver that stamps the given stable
// conversation ID onto every OpenAI-compatible provider it builds, as
// x-opencode-session (required by OpenCode Zen for routing/caching). The
// provider cache is shared with the original resolver so the copy can serve
// the same conversation.
func (r *routedProviderResolver) withSessionID(sessionID string) *routedProviderResolver {
	if r.sessionID == sessionID {
		return r
	}
	router := routing.NewStaticRouter(r.cfg.RoutingConfig())
	// Vision facts belong to the runtime, not to the session ID: a copy that
	// dropped them would fall back to the name heuristic and attempt images
	// the original had already ruled out for this model.
	router.Vision = r.router.Vision
	return &routedProviderResolver{
		router:    router,
		cfg:       r.cfg,
		dataDir:   r.dataDir,
		mu:        r.mu,
		providers: r.providers,
		sessionID: sessionID,
		auth:      r.auth,
		vision:    r.vision,
		budgets:   r.budgets,
		turnRole:  r.turnRole,
	}
}

// withTurnRole returns a copy of the resolver whose Resolve answers for role
// whatever the task's class, sharing the provider cache. An empty role returns
// the resolver unchanged. ResolveRole and ResolveTurnModel are not affected.
func (r *routedProviderResolver) withTurnRole(role routing.AgentRole) *routedProviderResolver {
	if role == "" || r.turnRole == role {
		return r
	}
	return &routedProviderResolver{
		router:    r.router,
		cfg:       r.cfg,
		dataDir:   r.dataDir,
		mu:        r.mu,
		providers: r.providers, // shared cache
		sessionID: r.sessionID,
		auth:      r.auth,
		vision:    r.vision,
		budgets:   r.budgets,
		turnRole:  role,
	}
}

// withRoleOverrides returns a new resolver that resolves roles through a
// routing config with the given per-run overrides applied. The provider
// cache is shared with the original resolver so providers are not rebuilt
// per run. The original resolver is not mutated.
//
// WithRunRoleOverride rather than WithRoleOverride: a loaded config is in
// direct-model mode, where the profile binding an override writes is never
// read, so the override has to reach the slots (see the castlist confirmation
// and the pipeline dispatch, which both come through here). It records a
// per-role pin, so this loop is order-independent: two roles that share a
// slot each keep their own model instead of racing for it.
func (r *routedProviderResolver) withRoleOverrides(overrides map[routing.AgentRole]string) *routedProviderResolver {
	if len(overrides) == 0 {
		return r
	}
	rc := r.cfg.RoutingConfig()
	for role, preset := range overrides {
		rc = rc.WithRunRoleOverride(role, preset)
	}
	router := routing.NewStaticRouter(rc)
	// A per-run role override changes which model is used, never whether
	// images may reach the wire: keep the parent's learned vision facts.
	router.Vision = r.router.Vision
	return &routedProviderResolver{
		router:    router,
		cfg:       r.cfg,
		dataDir:   r.dataDir,
		providers: r.providers, // shared cache
		mu:        r.mu,        // shared mutex (pointer)
		sessionID: r.sessionID,
		auth:      r.auth,
		vision:    r.vision,
		budgets:   r.budgets,
		turnRole:  r.turnRole,
	}
}

// rolloverRunnerAdapter wraps a native.CommandRunner so it satisfies
// rollover.CommandRunner. The two interfaces are structurally identical in
// spirit but use different request/result types because internal/rollover
// must not import internal/tools/native (see filesstate.go for the import
// cycle rationale). Only the fields FilesState actually uses are mapped;
// any io.Writer / callback fields on native.CommandRequest are dropped here
// because FilesState never sets them.
type rolloverRunnerAdapter struct {
	inner native.CommandRunner
}

func newRolloverRunnerAdapter(inner native.CommandRunner) *rolloverRunnerAdapter {
	return &rolloverRunnerAdapter{inner: inner}
}

func (a *rolloverRunnerAdapter) Run(ctx context.Context, req rollover.CommandRequest) (rollover.CommandResult, error) {
	res, err := a.inner.Run(ctx, native.CommandRequest{
		Command: req.Command,
		Dir:     req.Dir,
		Timeout: req.Timeout,
	})
	return rollover.CommandResult{
		Stdout:   res.Stdout,
		ExitCode: res.ExitCode,
	}, err
}

func (r *routedProviderResolver) Resolve(class string) (routing.Route, provider.Provider, error) {
	var (
		route routing.Route
		err   error
	)
	if r.turnRole != "" {
		route, err = r.router.ResolveRole(r.turnRole)
	} else {
		route, err = r.router.Resolve(class)
	}
	if err != nil {
		return routing.Route{}, nil, err
	}
	p, err := r.providerFor(route)
	if err != nil {
		return routing.Route{}, nil, err
	}
	return route, p, nil
}

// ResolveTurnModel resolves one canonical "<provider>/<model>" reference and
// effort for a role, in place of the session's route slots: a Factory worker
// turn admitted on one route of an approved provider pool runs on that route
// while the session keeps its own (factory provider pools design).
func (r *routedProviderResolver) ResolveTurnModel(model, thinking string, role routing.AgentRole) (routing.Route, provider.Provider, error) {
	turn := r.withTurnModel(model, thinking)
	route, err := turn.router.ResolveExplicitModel(model, role)
	if err != nil {
		return routing.Route{}, nil, err
	}
	p, err := turn.providerFor(route)
	if err != nil {
		return routing.Route{}, nil, err
	}
	return route, p, nil
}

// withTurnModel returns a copy of the resolver whose routes start their
// thinking at the given effort, sharing the provider cache with the original
// resolver. It is WithSessionModelRouting's rule for one turn rather than for
// the session's life.
func (r *routedProviderResolver) withTurnModel(model, thinking string) *routedProviderResolver {
	rc := r.cfg.RoutingConfig()
	rc.DefaultModel = model
	rc.SessionThinking = thinking
	router := routing.NewStaticRouter(rc)
	// A turn's route changes which model is used, never whether images may
	// reach the wire: keep the session's learned vision facts.
	router.Vision = r.router.Vision
	return &routedProviderResolver{
		router:    router,
		cfg:       r.cfg,
		dataDir:   r.dataDir,
		providers: r.providers, // shared cache
		mu:        r.mu,        // shared mutex (pointer)
		sessionID: r.sessionID,
		auth:      r.auth,
		vision:    r.vision,
		budgets:   r.budgets,
		turnRole:  r.turnRole,
	}
}

// ResolveRole is Resolve for an explicit swarm role instead of a task class.
func (r *routedProviderResolver) ResolveRole(role routing.AgentRole) (routing.Route, provider.Provider, error) {
	route, err := r.router.ResolveRole(role)
	if err != nil {
		return routing.Route{}, nil, err
	}
	p, err := r.providerFor(route)
	if err != nil {
		return routing.Route{}, nil, err
	}
	return route, p, nil
}

func (r *routedProviderResolver) providerFor(route routing.Route) (provider.Provider, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if existing, ok := r.providers[route.Preset.Provider]; ok {
		return existing, nil
	}
	providerConfig, ok := r.cfg.Providers[route.Preset.Provider]
	if !ok {
		return nil, fmt.Errorf("routing provider %q is not configured", route.Preset.Provider)
	}
	// The runtime's selected resolver, never the process-wide default: the
	// Codex OAuth engine a provider holds must come from the same resolver the
	// refresh worker and the MCP managers use, so a test runtime cannot reach
	// the developer's keychain and two runtimes cannot share tokens.
	p, err := provider.NewFromConfigWithBudgets(route.Preset.Provider, providerConfig, r.dataDir, r.cfg.Agent.ThinkingBudgetMargin, r.sessionID, effectiveAuthResolver(r.auth), r.budgets)
	if err != nil {
		return nil, err
	}
	r.providers[route.Preset.Provider] = p
	return p, nil
}

// Memories returns the curated notes visible to this project: confirmed
// project memories, then workspace and global memories (promoted by a
// person, see db.GetScopedMemories). Tentative project memories — what an
// agent learned on its own — and stale memories are never injected.
func (p *dbMemoryProvider) Memories(projectID int64) ([]contextpack.MemoryNote, error) {
	memories, err := p.db.GetScopedMemories(projectID, p.workspace)
	if err != nil {
		return nil, err
	}
	notes := make([]contextpack.MemoryNote, 0, len(memories))
	for _, m := range memories {
		if m.Confidence == db.MemoryConfidenceStale {
			continue
		}
		curated := m.Confidence == db.MemoryConfidenceConfirmed ||
			m.Scope == db.MemoryScopeWorkspace || m.Scope == db.MemoryScopeGlobal
		if !curated {
			continue
		}
		notes = append(notes, contextpack.MemoryNote{Kind: m.Kind, Content: m.Content, Confidence: m.Confidence, UpdatedAt: m.UpdatedAt})
	}
	return notes, nil
}

// metricsRecorder returns a MetricsObserver that persists each turn's
// metrics. Failures are logged and swallowed: telemetry must never break a
// turn.
func metricsRecorder(database *db.DB, projectID int64, sessionID string, logger *slog.Logger) func(agent.TurnMetrics) {
	return func(m agent.TurnMetrics) {
		_, err := database.InsertTurnMetrics(db.TurnMetricsRow{
			ProjectID:       projectID,
			SessionID:       sessionID,
			StartedAt:       m.StartedAt,
			DurationMs:      m.DurationMs,
			Class:           m.Class,
			Role:            m.Role,
			Provider:        m.Provider,
			Model:           m.Model,
			Goal:            m.Goal,
			Iterations:      m.Iterations,
			ToolCalls:       m.ToolCalls,
			ToolErrors:      m.ToolErrors,
			CacheHits:       m.CacheHits,
			ParseFailures:   m.ParseFailures,
			ParseFailKind:   m.ParseFailKind,
			ParseFailSample: m.ParseFailSample,
			ParseRepairs:    m.ParseRepairs,
			HardStalls:      m.HardStalls,
			// Failure-ladder telemetry: how far the identical-failed-call
			// escalation got, and the longest failed streak behind it.
			FailedRepeatStreak:      m.FailedRepeatStreak,
			HighestFailedRepeatTier: m.HighestFailedRepeatTier,
			IntentNudges:            m.IntentNudges,
			ProgressNudges:          m.ProgressNudges,
			ReasoningReplayedChars:  m.ReasoningReplayedChars,
			ReasoningTrimmed:        m.ReasoningTrimmed,
			Outcome:                 m.Outcome,
			SalvageReason:           m.SalvageReason,
			PromptTokens:            m.PromptTokens,
			CompletionTokens:        m.CompletionTokens,
			ReasoningTokens:         m.ReasoningTokens,
			CacheReadTokens:         m.CacheReadTokens,
			CacheWriteTokens:        m.CacheWriteTokens,
			EstimatedCostCents:      m.EstimatedCostCents,
			EstimatedCostMicroUSD:   m.EstimatedCostMicroUSD,
			QuotaUsedPercent:        quotaUsedPercent(m.Quota),
			QuotaResetAfterSecs:     quotaResetAfterSecs(m.Quota),
			QuotaPlanType:           quotaPlanType(m.Quota),
			DriverItemID:            m.Driver.ItemID,
			DriverApprovalRevision:  m.Driver.ApprovalRevision,
			DriverEffectID:          m.Driver.EffectID,
			DriverPhase:             m.Driver.Phase,
			Requests:                m.Requests,
			RequestsKnown:           m.RequestsKnown,
			UsageGaps:               m.UsageGaps,
			Priced:                  m.Priced,
		})
		if err != nil && logger != nil {
			logger.Warn("failed to persist turn metrics", "error", err)
		}
	}
}

// quotaUsedPercent, quotaResetAfterSecs, and quotaPlanType flatten a quota
// reading for persistence. A nil reading (the common case — most providers
// report no quota) yields zero values.
func quotaUsedPercent(q *schema.QuotaInfo) int {
	if q == nil {
		return 0
	}
	return q.PrimaryUsedPercent
}

func quotaResetAfterSecs(q *schema.QuotaInfo) int {
	if q == nil {
		return 0
	}
	return q.PrimaryResetAfterSecs
}

func quotaPlanType(q *schema.QuotaInfo) string {
	if q == nil {
		return ""
	}
	return q.PlanType
}

// rolloverPolicyFromConfig translates a config.RolloverConfig into a
// rollover.Policy. An empty or "auto" policy string defaults to
// context_percent mode. Unknown policy strings are passed through unchanged.
func rolloverPolicyFromConfig(cfg config.RolloverConfig) rollover.Policy {
	pol := rollover.Policy{
		ContextPercent: cfg.ContextPercentThreshold,
		TurnCount:      cfg.TurnCountThreshold,
	}
	if cfg.Policy == "" || cfg.Policy == "auto" {
		pol.Mode = "context_percent"
		return pol
	}
	pol.Mode = cfg.Policy
	return pol
}

// minimalDigestProvider implements rollover.DigestProvider by returning a
// minimal placeholder digest. It is used as a safe fallback when no LLM-based
// digest provider is configured, ensuring Controller.Digest is never nil.
type minimalDigestProvider struct{}

func (minimalDigestProvider) Digest(_ context.Context, h rollover.GenerationHandle) (string, string, error) {
	return rollover.MinimalDigest(h.Seq), rollover.SourceMinimal, nil
}

// NewRolloverController creates a rollover.Controller from config. When
// rollover is not effectively enabled for the model's window (see
// RolloverConfig.EffectiveEnabled), it returns nil, nil (no generation rows
// are created). A nil database also yields nil, nil: the controller
// archives generations to the DB and cannot function without one.
// modelContextWindow is the model's full context window in tokens; when >0,
// the controller uses it for context_percent calculations instead of the
// per-turn compaction budget.
// digestProvider is the DigestProvider to use; when nil, minimalDigestProvider
// is used as a safe fallback. usageCounter, when non-nil, is passed to
// ResolveCounter so the "usage" counter can observe provider-reported tokens.
func NewRolloverController(sessionID string, cfg config.RolloverConfig, database *db.DB, localOnly bool, modelContextWindow int, digestProvider rollover.DigestProvider, usageCounter *rollover.UsageCounter) (*rollover.Controller, error) {
	if !cfg.EffectiveEnabled(localOnly, modelContextWindow) || database == nil {
		return nil, nil
	}
	pol := rolloverPolicyFromConfig(cfg)
	counter := rollover.ResolveCounter(cfg.TokenCounter, usageCounter)
	digest := digestProvider
	if digest == nil {
		digest = minimalDigestProvider{}
	}
	ctrl := &rollover.Controller{
		SessionID:          sessionID,
		Store:              database,
		Counter:            counter,
		Digest:             digest,
		Policy:             pol,
		BlobThreshold:      cfg.BlobThresholdBytes,
		ModelContextWindow: modelContextWindow,
		Now:                time.Now,
		NewID:              func() string { return uuid.New().String() },
	}
	return ctrl, nil
}

// conversationCommandService is the command supervisor ONE conversation owns,
// from admission through settlement, plus the two things a rebuild may update
// on it: the committed launch generation and the live LSP rescan seam.
//
// Ownership is the point. The service is created once per conversation (see
// newConversationCommandService) and every later build — a config reload, a
// child registry, a pipeline dispatch — borrows it. That is what keeps handles,
// ids, the count callback, the job broker and the exit sink stable across a
// reload: a rebuild changes FUTURE launches (its launch defaults) and never
// repoints or closes the supervisor itself.
type conversationCommandService struct {
	manager *native.JobManager
	// generation is the launch generation currently committed to the service.
	// It is bumped only by a successful commit, so a failed candidate build
	// leaves the previous generation in force.
	generation int

	// workspaceMu guards workspaces, the conversation's one owned-workspace
	// service. It is created on the owner build and borrowed by every later
	// one, so a config reload reuses the records, the running children and the
	// service rather than mistaking itself for a process restart.
	workspaceMu sync.Mutex
	workspaces  *subagentwork.Service
	// workspaceStore is the durable record store the service writes through. It
	// is kept here so a restart reconciliation reads exactly the records the
	// dispatcher will use.
	workspaceStore subagentwork.Store

	mu sync.Mutex
	// lsp is the live language-server rescan seam. A completion resolves it at
	// settlement time (not at installation), so a job that finishes after a
	// reload re-syncs through the generation that is live now rather than the
	// one that admitted it.
	lsp native.LSPSync
	// lspRoot reports the workspace root that seam currently serves, so a
	// completion only rescans when the command ran in that same workspace. Nil
	// when no seam is installed or the caller cannot name one.
	lspRoot func() string
}

// nextGeneration is the generation a build should commit. It is read from the
// SERVICE, not from a caller's counter: a service that was adopted from an
// already-live manager (a Runtime assembled before the service existed, a
// fixture that owns a manager directly) reports the generation it actually has,
// so a rebuild never re-commits a generation number an already-admitted
// execution is using.
func (s *conversationCommandService) nextGeneration() int {
	if s == nil {
		return 1
	}
	if s.manager != nil {
		if gen := s.manager.Generation(); gen >= 0 {
			return gen + 1
		}
	}
	return s.generation + 1
}

// setLiveLSP records the rescan seam of the generation that just became live,
// together with the reader for the workspace root that seam actually serves.
func (s *conversationCommandService) setLiveLSP(sync native.LSPSync, root func() string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.lsp = sync
	s.lspRoot = root
	s.mu.Unlock()
}

// rescanLSP announces files a settled command changed on disk.
//
// It is root-specific: the rescan reaches the live language server only when the
// command ran in the workspace that server actually serves. A child dispatched
// into its own checkout runs its commands there, and those commands changed a
// tree the parent's server holds no documents for — rescanning it would re-sync
// whichever root the parent selected last instead of the one that changed, and
// would hand a child's completion to a lease that is not the child's. A nil seam
// (no language server configured, or none live yet) is a no-op.
func (s *conversationCommandService) rescanLSP(dir string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	sync := s.lsp
	root := s.lspRoot
	s.mu.Unlock()
	if sync == nil {
		return
	}
	// An unknown root or an unknown command directory proves nothing, so the
	// rescan proceeds: suppressing a legitimate re-sync is worse than one
	// wasted no-op scan.
	if root != nil {
		if served := root(); served != "" && dir != "" && !sameWorkspaceDir(served, dir) {
			return
		}
	}
	sync.Rescan()
}

// sameWorkspaceDir reports whether two spellings name the same directory,
// resolving symlinks so a root compared literally still matches the path a
// command captured through it.
func sameWorkspaceDir(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	resolvedA, errA := filepath.EvalSymlinks(a)
	resolvedB, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && resolvedA == resolvedB
}

// newConversationCommandService creates the conversation's command service and
// installs everything that belongs to its owner: the parent's running-count
// callback, the F19 job broker and the exit sink that makes a detached
// completion durable.
//
// These are installed HERE and nowhere else. A rebuild must not re-install them
// — a child registry or a reload that repointed them would leave the parent's
// evidence and its stop target aimed at a toolset that is being replaced.
func newConversationCommandService(ctx context.Context, cfg config.Config, state *session.State, jobBroker *pubsub.Broker[native.JobEvent]) *conversationCommandService {
	svc := &conversationCommandService{generation: 1}
	svc.manager = native.NewCommandService(ctx, commandLaunchPolicy(cfg, state, 1, nil, nil))
	if state != nil {
		svc.manager.SetOnChange(state.SetRunningJobsCount)
		// The conversation's service is the target an explicit turn stop
		// reaches: the session owns it, so Ctrl+C (or /stop, or a cancelled
		// review/pipeline/SDD turn) can mark that turn's attached commands
		// stopping BEFORE the agent's own waits are cancelled. Installing it
		// once, at owner construction, is what keeps a child registry or a
		// reload from silently replacing the stop target.
		state.SetTurnStopService(svc.manager)
		// The conversation end gate's admission seam. Every command this service
		// admits registers with the session's work membership atomically with its
		// admission decision, so an accepted end can see it (and refuse a launch
		// after the freeze) at the one place every ordinary command passes
		// through. Installed here, at owner construction, and deliberately not
		// re-installed by a rebuild.
		svc.manager.SetWorkAdmission(state)
	}
	if jobBroker != nil {
		svc.manager.SetBroker(jobBroker)
	}
	svc.manager.SetOnExit(func(info native.JobInfo, ran time.Duration, output string) error {
		exit := session.JobExitFromExecution(info.Execution(), info.Command, output, ran, info.ExitCode)
		err := state.AddJobExit(exit)
		// The rescan follows the files the command changed on disk, which
		// happened whether or not the outcome was stored, so it is not gated on
		// the durable write. It resolves the LIVE handle, so a command admitted
		// before a reload still re-syncs through the generation running now —
		// and it names the directory the command actually ran in, so a child's
		// completion does not re-sync the parent's workspace.
		svc.rescanLSP(info.Dir)
		if err != nil {
			// Surface the failure and leave the record pending: it is already in
			// the transcript in memory, and the manager retries the durable write.
			state.Logger().Error("job exit was not persisted", "error", err, "job", info.ID, "execution", info.ExecutionID)
			return err
		}
		return nil
	})
	return svc
}

// commandLaunchPolicy renders one generation's launch defaults from config.
// Only the defaults belong here: an execution admitted under the previous
// generation keeps the runner, cwd, output policy and wait it captured, so
// committing this policy re-times and re-limits nothing that is already running.
func commandLaunchPolicy(cfg config.Config, state *session.State, generation int, runner native.CommandRunner, resources []io.Closer) native.LaunchPolicy {
	policy := native.LaunchPolicy{
		Generation:     generation,
		Runner:         runner,
		MaxJobs:        cfg.Tools.Shell.MaxBackgroundJobs,
		Retention:      cfg.Tools.Shell.BackgroundRetention,
		MaxOutputBytes: cfg.Tools.Shell.MaxOutputBytes,
		Resources:      resources,
	}
	if state != nil {
		policy.DirFunc = func() string { return state.Workspace().ActiveRoot }
	}
	return policy
}

// commitLaunchPolicy atomically installs policy as the service's defaults for
// future launches. It is called only after a candidate generation has been
// fully built and validated, so a failed candidate never mutates the service.
func (s *conversationCommandService) commitLaunchPolicy(policy native.LaunchPolicy, liveLSP native.LSPSync, lspRoot func() string) {
	if s == nil || s.manager == nil {
		return
	}
	s.manager.CommitLaunchPolicy(policy)
	s.generation = policy.Generation
	s.setLiveLSP(liveLSP, lspRoot)
}

// buildAgentRunner is the test-facing form: children serialize on a private
// lock. Production uses buildAgentRunnerWithLock so the parent runner and
// every agent.run child share the runtime's stable WriteLock across config
// reloads. (Keeping this wrapper avoids churning the ~25 test call sites.)
//
// An auth fixture passes its resolver as the trailing argument; every other
// fixture omits it and therefore fails closed (see newRoutedProviderResolver)
// instead of reaching the real OS keychain.
func buildAgentRunner(ctx context.Context, cfg config.Config, state *session.State, database *db.DB, projectID int64, skillIndex *skills.Index, dataDir string, additionalDirs []string, jobBroker *pubsub.Broker[native.JobEvent], configReloader func(config.Config) error, homeDir string, auth ...provider.AuthResolver) (*agent.Runner, *registry.Registry, *swarm.Orchestrator, *mcp.Manager, *snapshot.Rooted, *native.JobManager, func(), agent.SubagentRunnerFactory, *lsp.Handle, func(planPath string, overrides map[routing.AgentRole]string) PipelineRunner, sddauthor.Factory, SwarmOverrideFactory, error) {
	// The watch manager is owned by the runtime (via buildAgentRunnerWithLock);
	// this wrapper discards it so the ~25 test call sites that use
	// buildAgentRunner directly do not need to change. The LSP handle is the
	// runtime's too: the wrapper wires the tools to an empty one and returns
	// it.
	lspHandle := lsp.NewHandle(nil, nil, state.Logger())
	runner, reg, swarmRunner, mcpMgr, snapSvc, commandService, _, desktopCloser, subagentFactory, pipelineFactory, planAuthorFactory, swarmOverrideFactory, err := buildAgentRunnerWithLock(ctx, cfg, state, database, projectID, skillIndex, dataDir, nil, additionalDirs, jobBroker, nil, nil, configReloader, homeDir, &swarm.WriteLock{}, nil, lspHandle, nil, nil, nil, auth...)
	var jobMgr *native.JobManager
	if commandService != nil {
		jobMgr = commandService.manager
	}
	return runner, reg, swarmRunner, mcpMgr, snapSvc, jobMgr, desktopCloser, subagentFactory, lspHandle, pipelineFactory, planAuthorFactory, swarmOverrideFactory, err
}

// subagentDefaultsFor derives the ordinary child settings a session reports:
// what agent.run does with no per-session snapshot. The cap comes from the
// configured limit, normalized by the same rule WithSubagentMaxConcurrency
// uses; the model is empty because ordinary children inherit the parent's
// route rather than a worker model. The digest fingerprints the inputs the
// defaults were derived from — the effective cap and the resolved route — so
// a client holding its own resolved snapshot can tell when the ordinary
// defaults changed under it.
func subagentDefaultsFor(cfg config.Config, route routing.Route) session.SubagentDefaults {
	concurrency := session.EffectiveSubagentConcurrency(cfg.Agent.MaxConcurrentSubagents)
	digest := sha256.Sum256([]byte(strings.Join([]string{
		"cap=" + strconv.Itoa(concurrency),
		"preset=" + route.Preset.Ref(),
		"provider=" + route.Preset.Provider,
		"model=" + route.Preset.Model,
		"local_only=" + strconv.FormatBool(route.Preset.LocalOnly),
	}, "\n")))
	return session.SubagentDefaults{
		Settings: session.SubagentSettings{
			Enabled:     true,
			Model:       "", // normal child routing
			Concurrency: concurrency,
		},
		Digest: hex.EncodeToString(digest[:8]),
	}
}

// buildAgentRunnerWithLock is the production form of buildAgentRunner. It
// takes the runtime's stable WriteLock so the parent runner and every
// agent.run child serialize writes on the same gate, and so a config reload
// (which rebuilds the runner and the subagent factory) reuses the same lock
// that in-flight background children from the pre-reload generation already
// hold. It also takes the conversation's command service and the runtime's
// selected auth resolver: the service so a rebuild borrows the one supervisor
// the conversation already owns, and the auth resolver as the LAST parameter
// (variadic so pre-existing non-auth call sites keep compiling and fail closed
// instead of reaching the real keychain).
//
// service is the conversation's command service. A nil service means this call
// is the OWNER construction: it creates the service and installs the parent's
// count callback, job broker and exit sink on it. A non-nil service means this
// call is a REBUILD (a config reload, a replacement session) and only borrows
// it: nothing about the service's ownership, identity or callbacks is touched,
// so an explicit turn stop, a background card and an already-admitted command
// all keep pointing at the one supervisor the rebuild found.
//
// Either way, a successful build commits a new launch GENERATION as the
// service's defaults for future launches. That commit is the last thing the
// function does, so a candidate that fails validation leaves the previous
// generation — and the service — exactly as they were.
//
// lspHandle is the runtime's LSP handle, which the tools, the symbol query
// and the diagnostics checker are wired to. The build never creates or
// starts a language server: the runtime points the handle at the project
// host's pooled servers (Runtime.bindLSP). A nil handle wires no LSP.
func buildAgentRunnerWithLock(ctx context.Context, cfg config.Config, state *session.State, database *db.DB, projectID int64, skillIndex *skills.Index, dataDir string, images *imagepayload.Store, additionalDirs []string, jobBroker *pubsub.Broker[native.JobEvent], watchBroker *pubsub.Broker[watch.Event], watchResumeCell *WatchResumeHook, configReloader func(config.Config) error, homeDir string, writeLock *swarm.WriteLock, service *conversationCommandService, lspHandle *lsp.Handle, studio *marshalStudioCredential, preferenceProvider agent.PreferenceProvider, gate *HookGate, auth ...provider.AuthResolver) (*agent.Runner, *registry.Registry, *swarm.Orchestrator, *mcp.Manager, *snapshot.Rooted, *conversationCommandService, *watch.Manager, func(), agent.SubagentRunnerFactory, func(planPath string, overrides map[routing.AgentRole]string) PipelineRunner, sddauthor.Factory, SwarmOverrideFactory, error) {
	authResolver := effectiveAuthResolver(firstAuthResolver(auth))
	resolver := newRoutedProviderResolver(cfg, dataDir, authResolver).withSessionID(state.SessionID()).withTurnRole(state.TurnRole())
	modelProbe := modelProbeFunc(cfg, dataDir)
	route, resolvedProvider, err := resolver.Resolve("edit")
	if err != nil {
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, err
	}
	// Report the ordinary child settings this session applies with no
	// per-session snapshot, alongside the digest of the config and route
	// inputs they came from. Derived right here because this is where the
	// effective project config and the resolved route meet the runner, so the
	// defaults a client reads are exactly what agent.run does unconfigured.
	// A reload re-derives them; a session's own bound snapshot is untouched.
	state.SetSubagentDefaults(subagentDefaultsFor(cfg, route))

	// Resolve rollover enablement against the route once, up front: when
	// session.rollover.enabled is unset, local routes with small windows
	// default on and everything else stays off (see
	// RolloverConfig.EffectiveEnabled). Normalizing here lets every
	// downstream consumer — the usage counter, the controller — read the
	// plain flag. cfg is a value copy, so this does
	// not leak into the stored config or the /settings view. Skipped without
	// a database: the controller archives generations to the DB, so rollover
	// cannot function (and must not start) without one.
	if !cfg.Session.Rollover.EnabledSet && database != nil {
		window := agent.ResolveModelLimits(route.Preset, modelProbeFor(modelProbe, route.Preset)).Window
		cfg.Session.Rollover.Enabled = cfg.Session.Rollover.EffectiveEnabled(route.Preset.LocalOnly, window)
	}

	reg := registry.New()

	// Milestone Q: construct the sandboxed command runner from the shell
	// config. sandbox.New falls back gracefully (container -> restricted
	// when no runtime is detected), so app startup never hard-fails because
	// of a missing sandbox dependency. A nil sandbox leaves the default
	// non-sandboxed execRunner in place (used by tests).
	sbCfg := sandbox.FromConfig(cfg.Tools.Shell)
	commandRunner, sbErr := sandbox.New(sbCfg, state.Logger())
	if sbErr != nil {
		// Unknown backend string: surface as a startup error rather than
		// silently downgrading — the user should fix their config.
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, fmt.Errorf("build sandbox: %w", sbErr)
	}
	caps := commandRunner.Capabilities()
	state.SetSandboxInfo(session.SandboxInfo{
		Backend:          caps.Backend,
		NetworkIsolation: caps.NetworkIsolation,
	})

	// Record the model discovery cache dir on the session state so the
	// agent roster can enrich itself with fresh probe results (see
	// agent.RenderAgentRosterWithDiscovered). The TUI writes this same
	// cache via /models probing.
	if dataDir != "" {
		state.SetModelCacheDir(dataDir)
	}
	// Record the home directory so in-session layer reloads
	// (config.LoadSessionLayers) can locate the user config layer.
	state.SetHomeDir(homeDir)

	// Milestone Q: the conversation's command service supervises every
	// ordinary command — foreground and background — from admission through
	// settlement. It honours the configured sandbox backend, output limit and
	// concurrency limits, and it is created ONCE per conversation.
	//
	// A rebuild (a config reload, a replacement session, a child registry)
	// borrows the service it is given. It must not create a second one: two
	// supervisors would each hold their own capacity, ids, count callback and
	// settlement map, and an explicit turn stop would reach only the one the
	// registry happened to capture.
	owned := service == nil
	commandService := service
	if commandService == nil {
		commandService = newConversationCommandService(ctx, cfg, state, jobBroker)
	}
	jobManager := commandService.manager
	// Roll back partially-built resources on any later failure. Each
	// resource appends its cleanup as it comes up; the deferred func runs
	// them in reverse order, but only when a failure return set buildErr.
	// This replaces per-branch Close calls that leaked the MCP manager
	// when a registration after mcpMgr.Start failed.
	var buildErr error
	var cleanup []func()
	defer func() {
		if buildErr == nil {
			return
		}
		for i := len(cleanup) - 1; i >= 0; i-- {
			cleanup[i]()
		}
	}()
	if owned {
		cleanup = append(cleanup, func() {
			sc, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			jobManager.Shutdown(sc)
		})
	}

	// The root policy engine and its authorizer are constructed BEFORE any
	// watch starts: a watch sample is an execution, and every sample must be
	// authorized against the current owner tuple, workspace, rules and config.
	pol := policy.NewEngine(&cfg, state.SessionRules())
	if state.Logger() != nil {
		pol.SetLogger(state.Logger())
	}
	pol.WithRegistry(reg)
	pol.SetConfigSource(state.PolicySnapshot)
	rootAuthorizer := policy.NewAuthorizer(pol, state.InteractionAuthority())
	// Populate the caller's fresh hook gate beside the root authorizer. The
	// caller publishes it on the Runtime only after this build succeeds.
	if gate != nil {
		root := trust.Canonicalize(state.WorkingDir)
		gate.Root = root
		gate.RequiredBackend = hookBackendName(cfg)
		gate.Store = trust.NewStore(dataDir)
		gate.State = state
		gate.Backend = commandRunner
		gate.Authorizer = rootAuthorizer
		home := homeDir
		gate.Current = func(native []hooks.Native) (hooks.Catalog, error) {
			return currentHookCatalog(gate, home, native)
		}
	}
	// Every child runner gets its own hook authority and its own file ledger:
	// a child never shares its parent's executor or trust decision.
	trackerAt := func(s *session.State) native.FileTracker {
		if database == nil || s == nil {
			return nil
		}
		return filetrack.New(database.SQLDB(), s.LedgerKey())
	}
	bindChildHooks := func(child *agent.Runner) {
		bindChildRunnerHooks(child, gate, cfg, dataDir, homeDir, trackerAt)
	}

	// Milestone W: construct the watch manager from the sandboxed command
	// runner and the job broker. Command samples run through the same
	// sandboxed runner as background jobs; job watches subscribe to the job
	// event stream; fired reports are pushed to the session's watch-report
	// queue (task 5 refines the formatting). OnEvent publishes watch events
	// to the TUI lane broker.
	watchManager := watch.NewManager(ctx, watch.Deps{
		RunSample: func(c context.Context, command, dir string) (string, int, error) {
			// Each sample is a fresh logical invocation: mode, root, rules and
			// config are re-read here, so a watch admitted under Act cannot
			// keep executing new writes after the owner selects Ask.
			attempt := watchSampleAttempt(command, dir)
			admission, err := authorizeWatchSample(c, rootAuthorizer, attempt)
			if err != nil {
				return "", 0, err
			}
			if commitErr := admission.Commit(); commitErr != nil {
				admission.Release()
				return "", 0, commitErr
			}
			// Release immediately before the direct runner attempt: the
			// decision is bound to this exact sample, and holding the owner's
			// admission gate for the command's whole lifetime would block every
			// other admission in the conversation.
			admission.Release()
			res, err := commandRunner.Run(c, native.CommandRequest{
				Command:        command,
				Dir:            dir,
				MaxOutputBytes: cfg.Tools.Shell.MaxOutputBytes,
			})
			return res.Stdout, res.ExitCode, err
		},
		SubscribeJobs: func(c context.Context) (<-chan pubsub.Event[native.JobEvent], func()) {
			if jobBroker == nil {
				return nil, nil
			}
			// The broker auto-unsubscribes on ctx cancellation; the returned
			// func is a no-op that relies on the watch's context to clean up.
			sub := jobBroker.Subscribe(c, pubsub.WithTerminal[native.JobEvent]())
			return sub, func() {}
		},
		JobLookup: func(id string) (native.JobInfo, bool) {
			info, _, err := jobManager.Output(id, 0)
			return info, err == nil
		},
		DirFn: func() string { return state.Workspace().ActiveRoot },
		OnFire: func(r watch.Report) {
			// Format the report and push it to the in-memory watch-report
			// queue, coalesced by watch ID (a watch that fires repeatedly
			// while idle folds into one pending entry carrying the cumulative
			// FiredCount). The runner persists each drained report as a
			// RoleUser message at the next loop-top — the durable copy that
			// buildHistoryMessages replays across restart. Persisting at drain
			// time (rather than at push) is what bounds the persisted
			// transcript the same way the queue is bounded.
			state.PushWatchReport(r.WatchID, watch.Format(r), r.Name, r.Mode == watch.ModeRepeat, r.Resume)
			// Auto-resume (spec §5): the TUI never binds WatchResume, so this
			// is a no-op there; the ACP host binds it per session in its
			// Lookup closure and starts a server-initiated turn when the
			// session is idle. r.Resume gates: non-resume fires invoke
			// nothing.
			if r.Resume {
				watchResumeCell.Invoke(r)
			}
		},
		OnEvent: func(ev watch.Event) {
			if watchBroker != nil {
				watchBroker.Publish("watch", ev)
			}
		},
		// The durable-result sink: a terminal watch fact is stored in the owning
		// conversation's work view. The session identity is captured here, from
		// the State this build was handed, so the sink never dereferences a later
		// runtime State (a reload, a replacement, or a closed conversation).
		ConversationID: state.SessionID(),
		OnTerminal: func(info watch.Info) error {
			return state.SaveWatchWorkResult(watchWorkResult(state.SessionID(), info))
		},
	})
	// Shut the watch manager down BEFORE the job manager (watches may depend
	// on jobs). The cleanup slice runs in reverse order, so appending the
	// watch cleanup after the job cleanup achieves this.
	cleanup = append(cleanup, func() {
		sc, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		watchManager.Close(sc)
	})

	var fileTracker native.FileTracker
	if database != nil {
		fileTracker = filetrack.New(database.SQLDB(), state.SessionID())
	}

	// One conversation gate serves both halves of the workspace-use protocol:
	// every ordinary parent operation and managed command publishes a shared
	// root-use lease through it, and an owned-child lifecycle mutation takes
	// those same roots exclusively. That is what makes an ordinary write in
	// this process visible to an integration instead of racing it.
	workspaceGate := newSubagentIdleGate(state, writeLock, jobManager, worktree.CLIGitOps{})

	nativeOpts := native.Options{
		WorkspaceRoot:  state.WorkingDir,
		CommandRunner:  commandRunner,
		TestCommand:    cfg.Commands.Test,
		MaxOutputBytes: cfg.Tools.Shell.MaxOutputBytes,
		SessionState:   state,
		// The root runtime is the one transport-attached registration: the TUI
		// and ACP both supply an access resolver, so mode.request may publish a
		// capability request here. Child registrations below deliberately leave
		// this false — a subagent must ask its parent, and the handler and the
		// session both reject depth > 0 as well.
		AccessRequests:    true,
		DB:                database,
		ProjectID:         projectID,
		FileTracker:       fileTracker,
		AgentID:           "main",
		AgentLabel:        "the main agent",
		Config:            cfg,
		JobManager:        jobManager,
		JobBroker:         jobBroker,
		CommandAdmission:  rootAuthorizer.BeginCommand,
		CommandAuthorizer: rootAuthorizer,
		// Setup hooks are admitted by the same live authority an ordinary
		// shell.run is judged against, but through their own seam: the
		// privileged CommandAuthorizer prompt must never be borrowed to admit
		// one.
		SetupAuthorizer: rootAuthorizer,
		// A direct parent operation holds a shared root-use lease for its whole
		// life, so the exclusive lifecycle lease sees it and cannot mutate
		// underneath it. A non-git root acquires nothing.
		WorkspaceUse: workspaceGate.workspaceUse,
		Images:       images,
	}
	if len(additionalDirs) > 0 {
		nativeOpts.AdditionalRoots = additionalDirs
	}
	// Wire the LSP adapters BEFORE RegisterAll so the toolSet and
	// diagnostics checker receive non-nil LSP fields.
	// symbols answers through the language servers and falls back to the
	// symbol index, so it is wired unconditionally; lspHandle may be nil.
	nativeOpts.Symbols = lsp.NewSymbolQuery(lspHandle, database, projectID)
	var lspSync native.LSPSync
	if lspHandle != nil {
		lspSync = lsp.NewSync(lspHandle)
		nativeOpts.LSPSync = lspSync
		nativeOpts.LSPIndex = lsp.NewSymbolAdapter(lspHandle)
	}
	if err := native.RegisterAll(reg, nativeOpts); err != nil {
		buildErr = err
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, err
	}
	skills.RegisterTool(reg, skillIndex, state, skills.SkillsToolOptions{
		HomeDir:    homeDir,
		WorkingDir: state.WorkingDir,
	})

	var mcpMgr *mcp.Manager
	// The session's built-in Studio client, when this session enrolled. It is
	// attached through the same manager as the configured servers, so its tools
	// are discovered from the instance's tools/list and registered like any
	// other — never hand-written here. studioOpts is nil when the session holds
	// no usable enrollment, which leaves the manager exactly as it was.
	studioOpts, studioAttached := studio.mcpOptions(state)
	if len(cfg.MCP.Servers) > 0 || studioAttached || studio.willRetry() {
		// The manager's OAuth token store comes from the runtime's selected
		// resolver, so a remote MCP server's tokens land where the rest of
		// this runtime reads them — and a test runtime never reaches the
		// developer's keychain. authResolver.OpenStore never falls back to
		// credentials.New, so an injected resolver's error stays local and a
		// manager built without one refuses rather than swapping stores.
		mcpMgr = mcp.NewManager(&cfg, mcp.WithManagerLogger(state.Logger()), mcp.WithCredentialFactory(authResolver.OpenStore), mcp.WithImageStore(images))
		// A server that will not start is a per-server failure, not a fatal
		// one: the agent must still run, with the healthy servers' tools and
		// a notice naming what was skipped. Aborting here used to leave the
		// runtime with a nil runner, so one bad MCP entry cost every turn.
		if failures := mcpMgr.Start(ctx); len(failures) > 0 {
			state.SetNotice(session.Notice{
				Category: session.NoticeConfig,
				Severity: session.SeverityWarn,
				Message:  mcpFailureMessage(failures),
				Hint:     "Fix or remove the failing server in /settings → MCP, then apply any settings change to retry.",
				Source:   "mcp",
			})
		}
		cleanup = append(cleanup, func() { _ = mcpMgr.Close() })
		if studioOpts != nil {
			// Unavailable is a status, not a failure: no built-in tools for this
			// session, every other tool intact, and the build continues.
			if err := mcpMgr.AttachMarshalStudio(ctx, *studioOpts); err != nil {
				state.Logger().Warn("marshal studio: built-in tools unavailable", "error", err)
			}
		}
		if err := mcpMgr.RegisterTools(reg); err != nil {
			buildErr = err
			return nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, err
		}
	}
	// Learned vision facts, loaded once for this runtime and shared: the
	// router reads them to take images off a route, the runner writes them
	// when a provider rejects image input. One copy, so a rejection learned
	// this turn is the same fact the next turn's route resolves against.
	visionOverrides := modelcache.NewRegistry(modelcache.CapabilityOverrides{Rejections: map[string]modelcache.Rejection{}})
	if dataDir != "" {
		visionOverrides = modelcache.NewRegistry(modelcache.LoadOverrides(dataDir))
	}
	router := routing.NewStaticRouter(cfg.RoutingConfig())
	// No probe: no model-list vision signal exists yet, so the ladder falls
	// through to the name heuristic and then to attempt.
	router.Vision = routing.VisionFacts{
		Rejected: func(preset routing.ModelSpec) bool {
			pc, ok := cfg.Providers[preset.Provider]
			if !ok {
				return false
			}
			return visionOverrides.VisionRejected(preset.Provider, preset.Model,
				modelcache.HashProvider(pc), modelcache.DefaultCapabilityTTL, time.Now())
		},
	}
	parentPricing := pricing.Lookup(route.Preset.Provider, route.Preset.Model, route.Preset.Pricing, state.Logger())
	// Whether that rate was actually stated. The parent's zero rate alone does
	// not mean "free": a model absent from the built-in table with no
	// [.pricing] override is unpriced (every model of a flat-fee subscription
	// provider, ollama-cloud included), and the subagent cost gate must not
	// read that as a free parent.
	parentPricingKnown := pricing.Known(route.Preset.Provider, route.Preset.Model, route.Preset.Pricing)
	// The conversation's one owned-workspace service and the backend's own
	// linked-worktree capability. Both are instance-scoped wiring: a config
	// reload borrows the same service (and its records) rather than starting a
	// second one, and an absent capability refuses isolated dispatch instead of
	// falling back to shared mode.
	workspaceService := commandService.subagentWorkspaces(database)
	isolatedSupported := native.SupportsLinkedWorktrees(commandRunner)
	// A conversation owner reconciles what a PREVIOUS process left active. A
	// rebuild borrows the live service and its records, so it skips this and
	// never mistakes a config reload for a restart. The gate is passed so the
	// reconciliation takes the same root leases a mutation would; on a target
	// another process holds it observes nothing rather than guessing.
	if owned {
		reconcileRestoredSubagentWorkspaces(ctx, workspaceService,
			commandService.subagentWorkspaceStore(database),
			workspaceGate.lifecycleMutationDeps(commandService), state)
	}
	// The parent-only lifecycle tools. They are registered in the ordinary
	// parent registry — the same one every other runtime tool lands in — and the
	// child scope view excludes them afterwards, so a child never inherits the
	// right to integrate or discard work it did not review. A build with no
	// durable service owns no candidate, so it offers neither tool rather than
	// one that could only refuse.
	if workspaceService != nil {
		lifecycleDeps := workspaceGate.lifecycleMutationDeps(commandService)
		// Each mutation's record is applied to the conversation's own view of
		// its children, so a status read (and the factory's integration check)
		// sees the integration or discard this call settled instead of the
		// evidence the child's last observation left behind.
		if err := reg.Register(agent.NewSubagentIntegrateTool(state.SessionID(), workspaceService, lifecycleDeps, rootAuthorizer,
			agent.WithLifecycleRecordSink(state.ApplySubagentWorkspace))); err != nil {
			buildErr = err
			return nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, fmt.Errorf("register agent.integrate: %w", err)
		}
		if err := reg.Register(agent.NewSubagentDiscardTool(state.SessionID(), workspaceService, lifecycleDeps, rootAuthorizer,
			agent.WithLifecycleRecordSink(state.ApplySubagentWorkspace))); err != nil {
			buildErr = err
			return nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, fmt.Errorf("register agent.discard: %w", err)
		}
	}
	// One write lock shared by the parent runner and every agent.run child:
	// background children outlive the spawning turn, so parent and child
	// writes must serialize on the same gate. The lock is the caller's
	// (buildAgentRunnerWithLock passes the runtime's stable lock so a config
	// reload reuses the same gate in-flight children already hold).
	subagentFactory, subagentResolver := buildSubagentFactoryWithLock(cfg, state, resolvedProvider, reg, pol, route.Preset.Model, router, resolver, database, projectID, parentPricing, parentPricingKnown, writeLock, nativeOpts, watchManager, commandService, preferenceProvider, bindChildHooks)
	if err := reg.Register(agent.NewSubagentTool(
		subagentFactory,
		subagentResolver,
		reg,
		state,
		agent.WithSubagentParentModel(route.Preset.Model, parentPricing),
		agent.WithSubagentParentPricingKnown(parentPricingKnown),
		agent.WithSubagentParentProvider(resolvedProvider.Name()),
		agent.WithSubagentWorkspaceService(workspaceService),
		agent.WithIsolatedWorktreeSupport(isolatedSupported),
	)); err != nil {
		buildErr = err
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, fmt.Errorf("register agent.run: %w", err)
	}
	// agent.await and agent.kill both cover the same two classes of
	// background work: subagents and shell jobs. Both take the job adapter so
	// await can wait on (or peek at) a job and kill can terminate one. await
	// additionally takes the workspace service so a retained task key stays
	// inspectable after its child finished or the process restarted.
	if err := reg.Register(agent.NewSubagentAwaitTool(state,
		agent.WithAwaitJobs(jobAwaitAdapter{m: jobManager}),
		agent.WithAwaitWorkspaces(workspaceService),
	)); err != nil {
		buildErr = err
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, fmt.Errorf("register agent.await: %w", err)
	}
	if err := reg.Register(agent.NewSubagentKillTool(state,
		agent.WithAwaitJobs(jobAwaitAdapter{m: jobManager}),
	)); err != nil {
		buildErr = err
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, fmt.Errorf("register agent.kill: %w", err)
	}
	// agent.steer sends an instruction into a running subagent. Main agent
	// only: SubtaskScopeView excludes it, so a child cannot steer a sibling.
	if err := reg.Register(agent.NewSubagentSteerTool(state)); err != nil {
		buildErr = err
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, fmt.Errorf("register agent.steer: %w", err)
	}
	runner := agent.NewRunner(resolvedProvider, reg, pol, state, route.Preset.Model)
	attachHookWriteTracking(runner, fileTracker)
	runner.WriteGate = writeLock
	// Send now: this is the conversation's ROOT/general runner, the one turn
	// every operation beneath it belongs to, so it is the only runner built
	// here that opts in. The depth/role predicate inside RunTask stays
	// authoritative — a child, SDD or swarm runner never enables the flag, so
	// enabling it on the root cannot make nested work steerable.
	runner.EnableSteering = true
	// The interruption handler is the conversation-owned manager captured BY
	// VALUE here. An OWNER build (a fresh conversation: the startup build, a
	// replacement session) installs it, so the State's handler always names the
	// manager that was built for the same conversation. A rebuild borrows the
	// existing service instead, so it leaves the binding exactly as it was and
	// a reload can never repoint a live turn's handler. Capturing the pointer
	// rather than a closure over runtime.State is what guarantees an old bound
	// handler can never address a replacement conversation's work.
	if owned && jobManager != nil {
		state.SetOperationInterrupt(jobManager.InterruptOperation)
	}
	// The execution-control seam is what gives an explicit turn stop a precise
	// target: the session owns the conversation's command service and the stop
	// registration, so the parent runner and every synthetic worker share the
	// one target a user's stop names.
	runner.ExecutionControl = agent.NewSessionExecutionControl(state)
	// Wire the watch manager as the runner's WatchTransferrer so a
	// subagent's once watches re-parent to the parent and its repeat
	// watches stop when the subagent finishes or is killed.
	runner.WatchTransferrer = watchManager
	repoInstructions, _ := loadRepoInstructions(state.WorkingDir)
	runner.SystemPromptAddendum = composeAddendum(repoInstructions, "")
	runner.SkillIndex = skillIndex
	runner.RouteResolver = resolver
	runner.MemoryProvider = newDBMemoryProvider(database)
	runner.PreferenceProvider = preferenceProvider
	runner.ProjectID = projectID
	recorder := metricsRecorder(database, projectID, state.SessionID(), state.Logger())
	runner.MetricsObserver = recorder
	runner.Pricing = parentPricing
	runner.PricingKnown = parentPricingKnown

	// HashProvider on both sides: the runner's write must match the router's
	// read, or a learned rejection would never expire with a repointed
	// endpoint and never apply to one that did not change.
	providerConfigHash := func(providerName string) string {
		pc, ok := cfg.Providers[providerName]
		if !ok {
			return ""
		}
		return modelcache.HashProvider(pc)
	}
	// One wiring for the root runner and every runner built from the resolver
	// (agent.run children, swarm and pipeline roles, the plan author). The
	// override registry is the one the router above reads: a rejection learned
	// here is what the next turn's route resolution sees, and its lock is what
	// keeps a background child's route read from racing this runner's write.
	// The image store lets the request gate drop a ref whose bytes the store no
	// longer holds, so a transcript replayed after a sweep degrades to text
	// instead of failing every turn at encode time, and lets the encoders
	// resolve a ref a child's image.view just stored.
	vision := &visionWiring{
		images:     images,
		overrides:  visionOverrides,
		configHash: providerConfigHash,
	}
	if dataDir != "" {
		vision.save = func(o modelcache.CapabilityOverrides) error {
			return modelcache.SaveOverrides(dataDir, o)
		}
	}
	resolver.vision = vision
	resolver.applyVision(runner)

	runner.ModelProbe = modelProbe

	// T17: wire UsageCounter so the rollover controller can use
	// provider-reported prompt_tokens as the numerator for context_percent
	// (branch review finding #2). The counter itself is allocated just
	// before the controller below, once the model window is known — the
	// small-window default makes enablement window-dependent. The observer
	// reads the variable at call time, long after allocation.
	var usageCounter *rollover.UsageCounter
	runner.UsageObserver = func(usage schema.TokenUsage) {
		state.SetTurnUsage(usage.PromptTokens + usage.CompletionTokens)
		if usageCounter != nil {
			usageCounter.Observe(usage.PromptTokens)
		}
	}

	// Subscription quota from OAuth-backed providers. Recorded on the
	// session so the footer and /agents can render it; providers that
	// report no quota never call this, so the value stays nil for them.
	runner.QuotaObserver = func(q schema.QuotaInfo) {
		state.SetTurnQuota(&q)
	}

	// Calibration harness: when enabled, record a paired estimator-vs-provider
	// observation for every turn that reports provider usage. The insert is
	// best-effort — telemetry never breaks a turn.
	if cfg.Session.Rollover.Calibration.Enabled {
		estCounter := rollover.EstimatorCounter{}
		prov := route.Preset.Provider
		model := route.Preset.Model
		sid := state.SessionID()
		runner.CalibrationObserver = func(wire []schema.ChatMessage, promptTokens int) {
			est, err := estCounter.CountTokens(context.Background(), wire)
			if err != nil {
				return
			}
			if _, err := database.InsertCalibrationSample(db.CalibrationSample{
				ProjectID:       projectID,
				SessionID:       sid,
				Provider:        prov,
				Model:           model,
				EstimatorTokens: est,
				ProviderTokens:  promptTokens,
				CreatedAt:       time.Now(),
			}); err != nil && state.Logger() != nil {
				state.Logger().Warn("calibration sample insert failed", "error", err)
			}
		}
	}

	// T17: set DigestModel on the runner so DigestChat can use a different
	// model for digest generation than the primary turn model.
	if cfg.Session.Rollover.DigestModel != "" {
		runner.DigestModel = cfg.Session.Rollover.DigestModel
	}

	decoding := resolveActionDecoding(route.Preset.ToolCalling, resolvedProvider.Capabilities(ctx))
	runner.NativeTools = decoding.Native
	runner.ResponseFormat = decoding.ResponseFormat
	// 0 means unlimited (the default); budget.go honors base <= 0 as no
	// ceiling. Pass it through unconditionally so the config can also
	// re-disable a cap after one was set.
	runner.MaxToolIterations = cfg.Agent.MaxToolIterations
	if cfg.Agent.MaxRetries > 0 {
		runner.MaxRetries = cfg.Agent.MaxRetries
	}
	if cfg.Agent.MaxTurnContextTokens > 0 {
		runner.MaxTurnContextTokens = cfg.Agent.MaxTurnContextTokens
	}
	if cfg.Agent.MaxToolResultChars > 0 {
		runner.MaxToolResultChars = cfg.Agent.MaxToolResultChars
	}
	runner.PlanFirst = cfg.Agent.PlanFirst
	runner.NarrationPrompt = cfg.Agent.NarrationPrompt
	runner.IntentNudge = cfg.Agent.IntentNudge
	runner.SuppressParseRepairFeedback = !cfg.Agent.ParseRepairFeedbackEnabled()
	runner.VerificationGate = cfg.Agent.VerificationGateEnabled()
	if cfg.Agent.ReconnectMaxWaitSeconds > 0 {
		runner.ReconnectMaxWait = time.Duration(cfg.Agent.ReconnectMaxWaitSeconds) * time.Second
	}
	if cfg.Agent.IdleTimeoutSeconds > 0 {
		runner.IdleTimeout = time.Duration(cfg.Agent.IdleTimeoutSeconds) * time.Second
	}
	if cfg.Agent.RequestCeilingSeconds > 0 {
		runner.RequestCeiling = time.Duration(cfg.Agent.RequestCeilingSeconds) * time.Second
	}

	// T17: wire rollover controller into the runner when enabled.
	// Pass the model's full context window so context_percent fires against
	// the correct denominator (branch review finding #7).
	// Use LLMSummaryProvider as the primary digest provider, falling back to
	// minimalDigestProvider only when the runner's provider is not available
	// (branch review finding #1).
	modelCtxWindow := agent.ResolveModelLimits(route.Preset, modelProbeFor(modelProbe, route.Preset)).Window
	// Allocate the usage counter (declared above) once enablement can be
	// resolved against the model window.
	if cfg.Session.Rollover.EffectiveEnabled(route.Preset.LocalOnly, modelCtxWindow) && cfg.Session.Rollover.TokenCounter == "usage" {
		usageCounter = rollover.NewUsageCounter()
	}
	var digestProvider rollover.DigestProvider
	switch cfg.Session.Rollover.DigestProvider {
	case "files":
		// Structured digest from on-disk state: zero LLM cost. Uses the
		// same sandboxed CommandRunner as the native git tool so it
		// inherits the workspace's command policy.
		// rollover.FilesState needs its own narrow CommandRunner interface
		// (plain Go types) so internal/rollover can avoid importing
		// internal/tools/native and breaking the import cycle. Wrap the
		// sandboxed native.CommandRunner in a tiny adapter that maps
		// native.CommandRequest/Result to rollover.CommandRequest/Result.
		rolloverRunner := newRolloverRunnerAdapter(commandRunner)
		fileState := rollover.NewFilesState(database.SQLDB(), state.SessionID(), rolloverRunner, state.WorkingDir)
		digestProvider = rollover.NewFilesDigestProvider(fileState)
	case "minimal":
		digestProvider = minimalDigestProvider{}
	default: // "llm_summary" and any unset value
		if runner.Provider != nil {
			digestProvider = rollover.NewLLMSummaryProvider(runner, rollover.SummaryDirective)
		}
	}
	if rolloverCtrl, rerr := NewRolloverController(state.SessionID(), cfg.Session.Rollover, database, route.Preset.LocalOnly, modelCtxWindow, digestProvider, usageCounter); rerr != nil {
		buildErr = rerr
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, fmt.Errorf("new rollover controller: %w", rerr)
	} else if rolloverCtrl != nil {
		runner.SetRollover(&agent.Rollover{
			Controller: rolloverCtrl,
			State:      state,
		})
		// A State that already carries a generation is either a session being
		// resumed or a live session whose runtime is being reloaded. In both
		// cases the generation row exists (or existed) in SQLite and its
		// boundary describes history the user can still see: reopening seq 0
		// would insert a duplicate row and reset the boundary onto the leaf,
		// dropping the whole transcript from the next turn's replay. Attach the
		// rebuilt controller to the generation instead.
		if gen := state.Generation(); gen.ID != "" {
			// Resume carries the live generation forward: no row is inserted
			// and the existing boundary is left untouched. The archive
			// position comes from the generation's stored turns, so a resumed
			// or reloaded controller continues their numbering instead of
			// restarting at 0 onto sequence numbers the row already used. A
			// controller rebuilt for a reload then inherits the live
			// controller's position from CopyFrom, which is more accurate
			// still: it knows the turns the current one has already written.
			nextTurnSeq, seqErr := database.NextArchivedTurnSeq(gen.ID)
			if seqErr != nil {
				// Losing the archive position must not cost the session its
				// history: the transcript and the replay boundary are intact,
				// and only the numbering of future archive rows is affected.
				state.Logger().Warn("rollover: archive position unavailable; resuming from 0",
					"error", seqErr, "generation_id", gen.ID)
				nextTurnSeq = 0
			}
			rolloverCtrl.Resume(gen.ID, gen.Seq, gen.SeedDigest, 0, nextTurnSeq)
		} else {
			// Start generation 0.
			if err := rolloverCtrl.Start(ctx); err != nil {
				buildErr = err
				return nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, fmt.Errorf("rollover start: %w", err)
			}
			// Record generation 0 in session state with an explicit zero
			// boundary. BeginGeneration would record the leaf message id, which
			// is only right for a rollover that just archived everything up to
			// it; here it would hide every message the session already holds (a
			// resumed legacy session, or a reload that newly enabled rollover).
			genID, genSeq, genSeed := rolloverCtrl.Current()
			state.RestoreGeneration(genID, genSeq, genSeed, 0)
		}
	}

	var snapSvc *snapshot.Rooted
	if dataDir != "" && cfg.Snapshots.Enabled {
		snapSvc = snapshot.NewRooted(dataDir, state.WorkingDir,
			func() string { return state.Workspace().ActiveRoot },
			int64(cfg.Snapshots.MaxFileBytes), cfg.Indexing.Ignore, state.Logger(),
			// The ceilings and the user-global reader are installed here so a
			// sweep enforces exactly what a capture admits against. The reader
			// is consulted under the store lock on every decision, so a limit
			// the user lowers takes effect without restarting this process.
			snapshot.WithRootedLimits(snapshotLimits(cfg)),
			snapshot.WithRootedGlobalLimits(snapshotGlobalLimitsReader(homeDir, cfg)))
		state.SetSnapshotter(snapSvc)
		runner.Snapshotter = snapSvc
		// The recorder is wired here so the pre-write hook can record a
		// PUBLISHED capture. It is only ever invoked with a real hash, so a
		// store that declines or skips a capture can never leave a row
		// implying the snapshot exists.
		runner.SnapshotRecorder = database

		// Startup maintenance is NOT run here: this builder also runs for every
		// new/resumed session and config reload, and a sweep blocked each of
		// them. startRuntime runs it once per runtime, in the background (see
		// Runtime.startSnapshotMaintenance).
	}

	state.SetActiveRoute(session.RouteInfo{
		Role:             route.Role,
		Preset:           route.Preset.Ref(),
		Provider:         route.Preset.Provider,
		Model:            route.Preset.Model,
		LocalOnly:        route.Preset.LocalOnly,
		Thinking:         route.Preset.Thinking,
		ReasoningCapable: resolvedProvider.Capabilities(ctx).Reasoning,
		Active:           true,
	})

	// F13 + re-titling: wire the turn-start title manager. The call is
	// sequential (runs before the main request), so it is safe even when the
	// title role resolves to the same provider+model as the active turn
	// route. With no resolvable title route the manager stays nil: sessions
	// remain untitled and /rename still works.
	if cfg.Titling.Enabled {
		if titleRoute, titleProvider, titleErr := resolver.ResolveRole(routing.RoleTitle); titleErr == nil && titleRoute.Preset.Model != "" && titleProvider != nil {
			runner.TitleManager = agent.NewTitleManager(titleProvider, titleRoute.Preset.Model, state, time.Duration(cfg.Titling.TimeoutMs)*time.Millisecond)
		}
	}

	// AI-07: wire the router-role classifier for keyword-miss goals. Unlike
	// the title manager above, this call runs inside the turn, so it must be
	// skipped when the router role resolves to the same provider+model as the
	// active turn route — a single-model local backend cannot interleave two
	// calls. The title manager needs no such skip: its call is sequential and
	// completes before the turn's first request.
	if routerRoute, routerProvider, routerErr := resolver.ResolveRole(routing.RoleRouter); routerErr == nil && routerRoute.Preset.Model != "" {
		if routerRoute.Preset.Provider == route.Preset.Provider && routerRoute.Preset.Model == route.Preset.Model {
			runner.Classifier = nil
		} else if routerProvider != nil {
			runner.Classifier = agent.NewModelClassifier(routerProvider, routerRoute.Preset.Model)
		}
	}
	swarmRunner := buildSwarmRunner(cfg, state, reg, pol, resolver, database, projectID, skillIndex, modelProbe, preferenceProvider, bindChildHooks)
	// swarmOverrideFactory builds a per-run RunnerFactory with role→preset
	// overrides applied to a copy of the routing config. The provider cache
	// is shared with the startup resolver so providers are not rebuilt per
	// run. The TUI calls this when the castlist confirms with overrides,
	// and RestoreRunner undoes the wrap when the run ends.
	swarmOverrideFactory := func(overrides map[routing.AgentRole]string) swarm.RunnerFactory {
		perRunResolver := resolver.withRoleOverrides(overrides)
		spec := roleRunnerSpec{
			cfg:                cfg,
			state:              state,
			pol:                pol,
			resolver:           perRunResolver,
			reg:                reg,
			readOnlyReg:        registry.ReadOnlyView(reg),
			testerReg:          registry.TesterView(reg),
			skillIndex:         skillIndex,
			memory:             newDBMemoryProvider(database),
			preferenceProvider: preferenceProvider,
			projectID:          projectID,
			modelProbe:         modelProbe,
			database:           database,
			writeGate:          &swarm.WriteLock{},
			metricsObserver:    metricsRecorder(database, projectID, state.SessionID(), state.Logger()),
			applyAgentLimits:   true,
			bindHooks:          bindChildHooks,
		}
		return spec.newRunner
	}

	var desktopCloser func()
	if cfg.Desktop.Enabled {
		desktopOpts := desktop.Options{
			Config: cfg.Desktop,
			BackendFactory: func() (browser.BrowserBackend, error) {
				return newDesktopBackend(cfg.Desktop)
			},
			SessionState:  state,
			WorkspaceRoot: state.WorkingDir,
			ImageStore:    images,
		}
		closer, err := desktop.RegisterAll(reg, desktopOpts)
		if err != nil {
			buildErr = err
			return nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, fmt.Errorf("register desktop tools: %w", err)
		}
		desktopCloser = closer
	}

	subagentFactory, _ = buildSubagentFactoryWithLock(cfg, state, resolvedProvider, reg, pol, route.Preset.Model, router, resolver, database, projectID, pricing.Lookup(route.Preset.Provider, route.Preset.Model, route.Preset.Pricing, state.Logger()), pricing.Known(route.Preset.Provider, route.Preset.Model, route.Preset.Pricing), writeLock, nativeOpts, watchManager, commandService, preferenceProvider, bindChildHooks)
	pipelineFactory := func(planPath string, overrides map[routing.AgentRole]string) PipelineRunner {
		controller := buildPipelineController(cfg, state, reg, pol, resolver, database, projectID, skillIndex, commandRunner, planPath, modelProbe, overrides, commandService, preferenceProvider, []*imagepayload.Store{images}, bindChildHooks)
		// A plan the controller cannot build must come back as a true nil
		// interface: callers branch on == nil to report "could not build a
		// runner" instead of running a non-nil interface wrapping nil.
		if controller == nil {
			return nil
		}
		return controller
	}
	planAuthorFactory := buildPlanAuthorFactory(cfg, state, reg, pol, resolver, database, projectID, skillIndex, commandRunner, commandService, images, preferenceProvider, bindChildHooks)

	// The generation is committed last, and only on the success path: every
	// candidate above has been built and validated, so this is the point at
	// which the new defaults become the service's — atomically, for future
	// launches only. A failure returned earlier leaves the service, its
	// callbacks and the previous generation exactly as they were.
	//
	// The seam is committed with the root it serves, so a settled command only
	// rescans the workspace it actually ran in and a child's completion never
	// re-syncs whichever root the parent selected last.
	var lspRoot func() string
	if lspHandle != nil {
		lspRoot = lspHandle.Root
	}
	commandService.commitLaunchPolicy(commandLaunchPolicy(cfg, state, commandService.nextGeneration(), commandRunner, native.ResourcesOf(commandRunner)), lspSync, lspRoot)
	return runner, reg, swarmRunner, mcpMgr, snapSvc, commandService, watchManager, desktopCloser, subagentFactory, pipelineFactory, planAuthorFactory, swarmOverrideFactory, nil
}

// mcpFailureMessage renders per-server MCP start failures as one notice
// line. Names and reasons only — never header values.
//
// A server that failed because it needs OAuth gets an actionable sentence
// naming the command that fixes it; every other failure keeps its raw
// reason and the generic "unavailable" wording.
func mcpFailureMessage(failures []mcp.ServerFailure) string {
	parts := make([]string, 0, len(failures))
	allAuth := len(failures) > 0
	for _, f := range failures {
		if errors.Is(f.Err, oauth.ErrAuthSentinel) {
			parts = append(parts, fmt.Sprintf("MCP server '%s' needs OAuth — run /mcp auth %s", f.Name, f.Name))
			continue
		}
		allAuth = false
		parts = append(parts, f.Error())
	}
	// When every failure is an authentication gap, the "unavailable"
	// framing is misleading: the server is configured correctly and only
	// needs the user to authorize it.
	if allAuth {
		return strings.Join(parts, "; ")
	}
	return fmt.Sprintf("%d MCP server(s) unavailable: %s", len(failures), strings.Join(parts, "; "))
}

// modelProbeFor resolves a preset against an optional probe closure, returning
// the zero probe when none is wired.
func modelProbeFor(probe func(provider, model string) agent.ModelProbe, preset routing.ModelSpec) agent.ModelProbe {
	if probe == nil {
		return agent.ModelProbe{}
	}
	return probe(preset.Provider, preset.Model)
}

// modelProbeFunc returns a lookup over the provider's own cached /models
// probe, so the runner can clamp a preset that claims more than the provider
// serves. It reads the same discovered.json that /models populates; a
// missing, stale, or hash-invalidated entry reports OK=false and nothing
// clamps. Nil when dataDir is empty.
//
// Only entries whose limits the provider itself reported are usable. Most
// /models endpoints return no limits, so their ModelInfo.ContextWindow stays
// zero and the preset's default pair applies. An enrichment pass must not
// fabricate a provider report: a stale cross-provider guess must never
// override an explicit preset, or a user who sets a 1M window would silently
// drop to whichever figure the guess happened to produce.
func modelProbeFunc(cfg config.Config, dataDir string) func(provider, model string) agent.ModelProbe {
	if dataDir == "" {
		return nil
	}
	// discovered.json changes only when /models runs. Re-reading and
	// unmarshalling it on every turn is unnecessary; cache the parsed form
	// and refresh only when the file's mtime or size moves. The mutex covers
	// concurrent swarm role runners.
	var (
		mu         sync.Mutex
		cached     modelcache.Cache
		cachedMod  time.Time
		cachedSize int64
		loaded     bool
	)
	load := func() modelcache.Cache {
		mu.Lock()
		defer mu.Unlock()
		info, err := os.Stat(modelcache.Path(dataDir))
		if err != nil {
			loaded = false
			return modelcache.Load(dataDir)
		}
		if loaded && info.ModTime().Equal(cachedMod) && info.Size() == cachedSize {
			return cached
		}
		cached = modelcache.Load(dataDir)
		cachedMod, cachedSize, loaded = info.ModTime(), info.Size(), true
		return cached
	}
	return func(providerName, modelID string) agent.ModelProbe {
		pc, ok := cfg.Providers[providerName]
		if !ok {
			return agent.ModelProbe{}
		}
		models, ok := load().Lookup(providerName, pc, modelcache.DefaultTTL, time.Now())
		if !ok {
			return agent.ModelProbe{}
		}
		for _, m := range models {
			if m.ID != modelID {
				continue
			}
			if !m.ProviderReported || (m.ContextWindow == 0 && m.MaxOutputTokens == 0) {
				return agent.ModelProbe{}
			}
			return agent.ModelProbe{Window: m.ContextWindow, MaxOutput: m.MaxOutputTokens, OK: true}
		}
		return agent.ModelProbe{}
	}
}

// roleRunnerSpec holds the dependencies shared by the swarm and SDD
// role-runner factories. The final three fields are the intentional
// differences between the two orchestrators; everything else is shared.
type roleRunnerSpec struct {
	cfg                config.Config
	state              *session.State
	pol                *policy.PolicyEngine
	resolver           *routedProviderResolver
	reg                *registry.Registry
	readOnlyReg        *registry.Registry
	testerReg          *registry.Registry // nil for SDD: ScopeTester falls back to reg
	skillIndex         *skills.Index
	memory             *dbMemoryProvider
	preferenceProvider agent.PreferenceProvider
	projectID          int64
	modelProbe         func(provider, model string) agent.ModelProbe
	database           *db.DB // nil-safe: only used for pipeline child rollover (Task 7)

	writeGate        agent.WriteGate         // swarm only; nil for SDD
	metricsObserver  func(agent.TurnMetrics) // swarm only; nil for SDD
	applyAgentLimits bool                    // swarm copies retries/ctx tokens/plan-first
	childSession     bool                    // SDD pipeline: each role runner gets a fresh child session
	bindHooks        func(*agent.Runner)     // per-child hook authority and write accounting
}

// narrowAgentCeiling applies a custom agent's optional Mode/Auto restrictions
// to an existing ceiling. They can only narrow: an explicit Mode=Ask removes
// Act, and Auto=false removes Auto; nothing here grants authority.
func narrowAgentCeiling(c interaction.Ceiling, ca *routing.CustomAgent) interaction.Ceiling {
	if ca == nil {
		return c
	}
	if ca.Mode != nil && *ca.Mode == interaction.ModeAsk {
		c.Act = false
	}
	if ca.Auto != nil && !*ca.Auto {
		c.Auto = false
	}
	if !c.Act {
		c.Auto = false
	}
	return c
}

// pipelineRoleCeiling is the immutable ceiling for a pipeline actor. Read-only
// roles cannot act at all; artifact writers may write only their artifact, not
// run Auto shell work; implementer/fixer roles inherit the owner's Act/Auto.
// No pipeline child carries an explicit System request.
func pipelineRoleCeiling(scope swarm.RegistryScope, ca *routing.CustomAgent) interaction.Ceiling {
	c := interaction.Ceiling{Act: true, Auto: true}
	switch scope {
	case swarm.ScopeReadOnly:
		c = interaction.Ceiling{}
	case swarm.ScopeArtifactWriter:
		c = interaction.Ceiling{Act: true}
	}
	return narrowAgentCeiling(c, ca)
}

// newRunner builds one role runner. It satisfies swarm.RunnerFactory (and,
// by alias, pipeline.RunnerFactory).
func (s roleRunnerSpec) newRunner(role agent.AgentRole, scope swarm.RegistryScope) (*agent.Runner, error) {
	route, p, err := s.resolver.ResolveRole(role)
	if err != nil {
		return nil, err
	}
	toolReg := s.reg
	switch scope {
	case swarm.ScopeReadOnly:
		toolReg = s.readOnlyReg
	case swarm.ScopeTester:
		if s.testerReg != nil {
			toolReg = s.testerReg
		}
	}
	// Unattended pipeline children evaluate under an auto-approving policy
	// clone, so a network tool's Confirm would be silently allowed with no
	// user watching. The pipeline registry factory strips them too and
	// replaces this registry on the production path; this covers the legacy
	// dispatch that has no RegistryFactory wired.
	if s.childSession {
		toolReg = registry.WithoutNetwork(toolReg)
	}
	// Pipeline role runners stream into a fresh child session so their turn
	// and tool noise stays out of the orchestrator transcript; the parent
	// shows a drillable summary card instead. Depth is parent+1 so any
	// nested subagent attempt is rejected by the child's own depth guard.
	runnerState := s.state
	pol := s.pol
	if s.childSession {
		runnerState = session.New(s.state.Config, s.state.WorkingDir, time.Now(), session.Persistence{}, session.WithDepth(s.state.SubagentDepth()+1), session.WithSubagentMaxConcurrency(s.state.Config.Agent.MaxConcurrentSubagents), session.WithInteractionOwner(s.state, pipelineRoleCeiling(scope, route.CustomAgent)))
		runnerState.ShareHookSession(s.state)
		// A role child shares the conversation's file ledger; it has no
		// session ID of its own.
		runnerState.SetLedgerKey(s.state.SessionID())
		// Pipeline children share the owner's live policy config and rules, but
		// their authority is the bounded actor view above. No forced Auto: an
		// owner who is not in Act/Auto simply cannot run the dispatch.
		pol = s.pol.Clone()
		pol.SetConfigSource(runnerState.PolicySnapshot)
	}
	r := agent.NewRunner(p, toolReg, pol, runnerState, route.Preset.Model)
	if s.bindHooks != nil {
		s.bindHooks(r)
	}
	r.Role = role
	// Images: a role worker's image.view stores into the conversation's store,
	// and its request must resolve the ref from there.
	s.resolver.applyVision(r)
	// Synchronous role workers (pipeline implementer/reviewer, swarm roles)
	// inherit the parent operation's stop group: a user stopping the running
	// turn must reach the commands this worker launched, and those commands
	// belong to the same conversation operation. NewSyntheticExecutionControl
	// falls back to a self-allocated group when no parent registration exists.
	r.ExecutionControl = agent.NewSyntheticExecutionControl(s.state)
	// AI-03: without a RouteResolver, resolveRoute returns a zero route and
	// role runners compact against the 60000-token fallback regardless of
	// their model's real window, ignore per-role context budgets, and get no
	// semantic retrieval. The static resolver replays the already-resolved
	// role route — the same pattern subagent children use (app.go:1287).
	r.RouteResolver = &staticRouteResolver{route: route, provider: p}
	r.ModelProbe = s.modelProbe
	r.WriteGate = s.writeGate
	r.SkillIndex = s.skillIndex
	r.MemoryProvider = s.memory
	r.PreferenceProvider = s.preferenceProvider
	r.ProjectID = s.projectID
	r.MetricsObserver = s.metricsObserver
	if s.cfg.Agent.ReconnectMaxWaitSeconds > 0 {
		r.ReconnectMaxWait = time.Duration(s.cfg.Agent.ReconnectMaxWaitSeconds) * time.Second
	}
	if s.cfg.Agent.IdleTimeoutSeconds > 0 {
		r.IdleTimeout = time.Duration(s.cfg.Agent.IdleTimeoutSeconds) * time.Second
	}
	if s.cfg.Agent.RequestCeilingSeconds > 0 {
		r.RequestCeiling = time.Duration(s.cfg.Agent.RequestCeilingSeconds) * time.Second
	}
	// Role prompts embed the shared plan, so skip the per-turn
	// classify/plan pass (class "question" bypasses planning).
	r.SetForceClass("question")
	decoding := resolveActionDecoding(route.Preset.ToolCalling, p.Capabilities(context.Background()))
	r.NativeTools = decoding.Native
	r.ResponseFormat = decoding.ResponseFormat
	if cap := roleToolIterations(s.cfg, role); cap > 0 {
		r.MaxToolIterations = cap
	}
	if s.applyAgentLimits {
		if s.cfg.Agent.MaxRetries > 0 {
			r.MaxRetries = s.cfg.Agent.MaxRetries
		}
		if s.cfg.Agent.MaxTurnContextTokens > 0 {
			r.MaxTurnContextTokens = s.cfg.Agent.MaxTurnContextTokens
		}
		if s.cfg.Agent.MaxToolResultChars > 0 {
			r.MaxToolResultChars = s.cfg.Agent.MaxToolResultChars
		}
		r.PlanFirst = s.cfg.Agent.PlanFirst
	}
	// Global verification-gate fallback: pipeline/swarm role runners get the
	// same [agent] verification_gate default as the parent runner; a preset
	// override still wins per-route (Runner.verificationGateOn).
	r.VerificationGate = s.cfg.Agent.VerificationGateEnabled()
	r.NarrationPrompt = s.cfg.Agent.NarrationPrompt
	r.IntentNudge = s.cfg.Agent.IntentNudge
	r.Pricing = pricing.Lookup(route.Preset.Provider, route.Preset.Model, route.Preset.Pricing, s.state.Logger()) // closes role-runner pricing gap
	r.PricingKnown = pricing.Known(route.Preset.Provider, route.Preset.Model, route.Preset.Pricing)
	// AI-03: per-runner rollover for pipeline (child-session) runners only.
	// Each child gets a minted session ID with its own agent_sessions row
	// (session_generations has a real FK — migrations.go:179-188), so the
	// controller is the sole writer for its ID. Swarm runners share the
	// parent session state and run concurrently; per-runner controllers
	// there would interleave generation rows and race archive cursors, so
	// they keep the summarize-and-continue fallback (now correctly sized
	// via the RouteResolver above). Digests use minimalDigestProvider:
	// ephemeral subagent generations are not worth an LLM call.
	if s.childSession && s.database != nil {
		window := agent.ResolveModelLimits(route.Preset, modelProbeFor(s.modelProbe, route.Preset)).Window
		if s.cfg.Session.Rollover.EffectiveEnabled(route.Preset.LocalOnly, window) {
			childSessionID := "sess_sub_" + uuid.New().String()
			if err := s.database.CreateSession(childSessionID, s.projectID, "sdd:"+string(role), time.Now()); err != nil {
				if l := s.state.Logger(); l != nil {
					l.Warn("pipeline child session insert failed; rollover disabled", "role", role, "error", err)
				}
			} else {
				ctrl, cerr := NewRolloverController(childSessionID, s.cfg.Session.Rollover, s.database, route.Preset.LocalOnly, window, minimalDigestProvider{}, nil)
				switch {
				case cerr != nil:
					if l := s.state.Logger(); l != nil {
						l.Warn("pipeline rollover controller failed; continuing without rollover", "role", role, "error", cerr)
					}
				case ctrl == nil:
					// Rollover disabled between the check above and construction.
				default:
					if serr := ctrl.Start(context.Background()); serr != nil {
						if l := s.state.Logger(); l != nil {
							l.Warn("pipeline rollover start failed; continuing without rollover", "role", role, "error", serr)
						}
					} else {
						r.SetRollover(&agent.Rollover{Controller: ctrl, State: runnerState})
						r.CloseRolloverOnDone = true
					}
				}
			}
		}
	}
	repoInstructions, _ := loadRepoInstructions(s.state.WorkingDir)
	var customAddendum string
	if route.CustomAgent != nil {
		ca := route.CustomAgent
		r.ActorLabel = ca.Name
		customAddendum = ca.SystemPrompt
		if len(ca.ToolDenylist) > 0 {
			r.Registry = agent.DenylistView(r.Registry, ca.ToolDenylist)
		}
		if ca.MaxIterations > 0 {
			r.MaxToolIterations = ca.MaxIterations
		}
	}
	// A route that cannot carry images must not offer the tool that produces
	// them: the model would spend a call only to be refused at the prompt
	// boundary. Placed beside the custom-agent denylist so the two compose —
	// whichever runs last, the tool is gone.
	if !route.Vision {
		r.Registry = agent.DenylistView(r.Registry, []string{"image.view"})
	}
	r.SystemPromptAddendum = composeAddendum(repoInstructions, customAddendum)
	return r, nil
}

// buildSwarmRunner wires the Milestone O swarm: every role runner shares
// the session state, policy engine, and one WriteLock; read-only roles get
// the filtered registry view; each role's provider/model comes from the
// routing profile via ResolveRole (falling back to the implementer preset
// for unconfigured roles).
func buildSwarmRunner(cfg config.Config, state *session.State, reg *registry.Registry, pol *policy.PolicyEngine, resolver *routedProviderResolver, database *db.DB, projectID int64, skillIndex *skills.Index, modelProbe func(provider, model string) agent.ModelProbe, preferenceProvider agent.PreferenceProvider, bindHooks ...func(*agent.Runner)) *swarm.Orchestrator {
	spec := roleRunnerSpec{
		cfg:                cfg,
		state:              state,
		pol:                pol,
		resolver:           resolver,
		reg:                reg,
		readOnlyReg:        registry.ReadOnlyView(reg),
		testerReg:          registry.TesterView(reg),
		skillIndex:         skillIndex,
		memory:             newDBMemoryProvider(database),
		preferenceProvider: preferenceProvider,
		projectID:          projectID,
		modelProbe:         modelProbe,
		database:           database,

		writeGate:        &swarm.WriteLock{},
		metricsObserver:  metricsRecorder(database, projectID, state.SessionID(), state.Logger()),
		applyAgentLimits: true,
	}
	if len(bindHooks) > 0 {
		spec.bindHooks = bindHooks[0]
	}
	o := swarm.New(state, spec.newRunner)
	o.MaxFixRounds = cfg.Swarm.Budget.MaxFixRounds
	o.MaxTotalTokens = cfg.Swarm.Budget.MaxTotalTokens
	return o
}

// pipelineRegistryView re-applies the restrictions that come from a role's
// route onto the dispatcher's scope-aware registry.
//
// The registry factory is scope-aware but role-blind, so the dispatcher
// replaces the runner's registry with its result. That would silently undo
// what newRunner applied from the route: a custom agent's tool_denylist and
// the image.view denial for a model that cannot see images.
//
// resolve is the run's own resolver, invoked here rather than handing the
// caller's route in, so a config changed between the runner being built and
// the dispatch landing is still honoured.
func pipelineRegistryView(resolve func(routing.AgentRole) (routing.Route, provider.Provider, error), role agent.AgentRole, childReg *registry.Registry) *registry.Registry {
	route, _, rerr := resolve(role)
	if rerr != nil {
		// The runner was built from this same resolver a moment ago, so a
		// failure here is a config that changed underneath the dispatch. The
		// custom agent's denylist is unknowable now, but fail closed on the
		// one restriction that does not depend on the route: a model that can
		// see images only loses image.view for this dispatch, while letting
		// one that cannot keep it is the worse error.
		return agent.DenylistView(childReg, []string{"image.view"})
	}
	if ca := route.CustomAgent; ca != nil && len(ca.ToolDenylist) > 0 {
		childReg = agent.DenylistView(childReg, ca.ToolDenylist)
	}
	if !route.Vision {
		childReg = agent.DenylistView(childReg, []string{"image.view"})
	}
	return childReg
}

// buildPipelineController wires a plan-execution controller for one plan.
// It is built per run, not at startup: the controller is bound to a single
// plan file.
func buildPipelineController(cfg config.Config, state *session.State, reg *registry.Registry, pol *policy.PolicyEngine, resolver *routedProviderResolver, database *db.DB, projectID int64, skillIndex *skills.Index, commandRunner native.CommandRunner, planPath string, modelProbe func(provider, model string) agent.ModelProbe, overrides map[routing.AgentRole]string, commandService *conversationCommandService, preferenceProvider agent.PreferenceProvider, images []*imagepayload.Store, bindHooks ...func(*agent.Runner)) *pipeline.ControllerAdapter {
	// Apply per-run role overrides to a copy of the routing config. The
	// provider cache is shared with the startup resolver so providers are
	// not rebuilt per run. Overrides are never written to disk.
	perRunResolver := resolver.withRoleOverrides(overrides)
	spec := roleRunnerSpec{
		cfg:                cfg,
		state:              state,
		pol:                pol,
		resolver:           perRunResolver,
		reg:                reg,
		readOnlyReg:        registry.ReadOnlyView(reg),
		skillIndex:         skillIndex,
		memory:             newDBMemoryProvider(database),
		preferenceProvider: preferenceProvider,
		projectID:          projectID,
		modelProbe:         modelProbe,
		database:           database,

		childSession: true,
	}
	if len(bindHooks) > 0 {
		spec.bindHooks = bindHooks[0]
	}
	factory := func(role agent.AgentRole, scope swarm.RegistryScope) (*agent.Runner, error) {
		return spec.newRunner(role, scope)
	}

	var adapter *pipeline.ControllerAdapter
	c, err := pipeline.NewController(pipeline.ControllerOpts{
		PlanPath: planPath,
		RepoRoot: state.WorkingDir,
		Git:      worktree.CLIGitOps{},
		Dispatch: pipeline.Dispatcher{
			Factory: factory,
			State:   state,
			OnTokens: func(n int) {
				if adapter == nil {
					return
				}
				ctl := adapter.Controller()
				// UsageTokens is owned and incremented by the controller's
				// chained OnTokens closure; read the updated value here.
				state.UpdateSDDTokens(ctl.UsageTokens, cfg.SDD.MaxTotalTokens)
			},
			RegistryFactory: makePipelineRegistryFactory(cfg, state, pol, commandRunner, resolver, database, projectID, skillIndex, reg, commandService, images...),
			// The registry factory is scope-aware but role-blind, so the
			// restrictions that come from the role's route are re-applied
			// here. Without this, assigning the factory's registry to the
			// runner drops a custom agent's tool_denylist and the image.view
			// denial for a model that cannot see images — both are applied in
			// newRunner, which the dispatcher's registry assignment undoes.
			RegistryView: func(role agent.AgentRole, _ swarm.RegistryScope, childReg *registry.Registry) *registry.Registry {
				return pipelineRegistryView(perRunResolver.ResolveRole, role, childReg)
			},
		},
		Verifier: pipeline.DefaultVerifier(
			state.WorkingDir,
			cfg.SDD.Verify.Build,
			cfg.SDD.Verify.Test,
			time.Duration(cfg.SDD.VerifyTimeoutMS)*time.Millisecond,
		),
		MaxFixRounds:       cfg.SDD.MaxFixRounds,
		MaxDispatchRetries: cfg.SDD.DispatchRetries,
		AutoEscalate:       cfg.Agent.Auto,
		MaxTokensCfg:       cfg.SDD.MaxTotalTokens,
		Setup:              cfg.Worktree,
	})
	if err != nil {
		state.Logger().Warn("pipeline: controller construction failed", "error", err)
		state.AddMessage(session.RoleSystem, fmt.Sprintf("Cannot start plan run: %v", err), session.ContentTypePlain)
		return nil
	}
	c.RunStore = pipeline.NewRunStore(c.Paths)
	adapter = pipeline.NewControllerAdapter(c, state)
	return adapter
}

// resolveAuthorPlansDir joins the working directory with the plans
// directory relative path and canonicalizes the result via repo.Canonical.
// If the plans directory does not yet exist, repo.Canonical walks up to
// the nearest existing ancestor, so non-existent plans directories
// canonicalize into the same namespace as the repository root.
//
// Security note: a symlinked plans_dir that points outside the repository
// resolves into a different directory and is rejected by sddplans.DraftPath
// at authoring time.
func resolveAuthorPlansDir(workingDir, plansDirRel string) string {
	return repo.Canonical(filepath.Join(workingDir, plansDirRel))
}

// buildPlanAuthorFactory returns a factory that builds a scoped SDD
// plan-authoring runner for one request. The child may inspect the
// repository and write exactly one plan artifact; it cannot modify source
// files, run commands, spawn agents, or ask the user.
func buildPlanAuthorFactory(cfg config.Config, state *session.State, reg *registry.Registry, pol *policy.PolicyEngine, resolver *routedProviderResolver, database *db.DB, projectID int64, skillIndex *skills.Index, commandRunner native.CommandRunner, commandService *conversationCommandService, images *imagepayload.Store, preferenceProvider agent.PreferenceProvider, bindHooks ...func(*agent.Runner)) sddauthor.Factory {
	repoInstructionsForPlanAuthor, _ := loadRepoInstructions(state.WorkingDir)
	return func(req sddauthor.Request) (*sddauthor.Runner, error) {
		route, p, err := resolver.ResolveRole(routing.RoleSDDPlanAuthor)
		if err != nil {
			return nil, err
		}
		// A fresh child session keeps the authoring turn's tool noise out of
		// the parent transcript. Depth is parent+1 so any nested subagent
		// attempt is rejected by the child's own depth guard.
		childState := session.New(cfg, state.WorkingDir, time.Now(), session.Persistence{}, session.WithDepth(state.SubagentDepth()+1), session.WithSubagentMaxConcurrency(cfg.Agent.MaxConcurrentSubagents), session.WithInteractionOwner(state, interaction.Ceiling{Act: true}))
		childState.ShareHookSession(state)
		// The plan author shares the conversation's file ledger; it has no
		// session ID of its own.
		childState.SetLedgerKey(state.SessionID())
		childPol := pol.Clone()
		childPol.SetConfigSource(childState.PolicySnapshot)

		// A fresh native registry rooted at the working directory, with @plan
		// aliasing the resolved plans directory so the child can write the
		// plan artifact without exposing absolute paths and so a symlinked
		// plans_dir cannot trick the child into writing outside the repo.
		childReg := registry.New()
		plansDir := resolveAuthorPlansDir(state.WorkingDir, cfg.SDD.PlansDir)
		// No-command path: the authoring child never runs an ordinary command
		// — PlanWriterView strips the command tools below — so it is given no
		// command service at all. A dispatch that somehow reached shell.run
		// therefore fails with a clear owner error instead of supervising a
		// command into a registry the conversation does not own.
		nativeOpts := native.Options{
			WorkspaceRoot:  state.WorkingDir,
			CommandRunner:  commandRunner,
			MaxOutputBytes: cfg.Tools.Shell.MaxOutputBytes,
			SessionState:   childState,
			Config:         cfg,
			AgentID:        newWorkerActorID("plan-author"),
			AgentLabel:     "the plan author",
			NamedRoots:     map[string]string{"@plan": plansDir},
			Images:         images,
		}
		// The plan-author's own engine reads the owner's live config/rules and
		// is bounded by the artifact-only ceiling above. Its command tools are
		// stripped by PlanWriterView, but wiring admission keeps the contract
		// explicit: there is no unadmitted execution path.
		childPol.WithRegistry(childReg)
		planAuthorizer := policy.NewAuthorizer(childPol, childState.InteractionAuthority())
		nativeOpts.CommandAdmission = planAuthorizer.BeginCommand
		nativeOpts.CommandAuthorizer = planAuthorizer
		nativeOpts.SetupAuthorizer = planAuthorizer
		if err := native.RegisterAll(childReg, nativeOpts); err != nil {
			return nil, fmt.Errorf("plan author registry: register: %w", err)
		}
		// Restrict the child to read-only tools plus the exact candidate plan
		// artifact. No skills.register, question, agent.run, or command tools.
		allowed := []string{"@plan/" + filepath.Base(req.PlanPath)}
		childReg = registry.PlanWriterView(childReg, "@plan", allowed)

		// Load the built-in authoring skill quietly into the child context.
		if err := skills.LoadSkillIntoSessionQuiet(skillIndex, childState, "marshal-sdd-plan-authoring"); err != nil {
			return nil, fmt.Errorf("plan author skill: %w", err)
		}

		childRunner := agent.NewRunner(p, childReg, childPol, childState, route.Preset.Model)
		if len(bindHooks) > 0 && bindHooks[0] != nil {
			bindHooks[0](childRunner)
		}
		childRunner.Role = agent.RoleSDDPlanAuthor
		resolver.applyVision(childRunner)
		childRunner.ActorLabel = "plan author"
		// The plan author runs synchronously inside the parent's SDD operation,
		// so it inherits that operation's stop group: a user stopping the turn
		// reaches the author's commands too.
		childRunner.ExecutionControl = agent.NewSyntheticExecutionControl(state)
		childRunner.NarrationPrompt = cfg.Agent.NarrationPrompt
		childRunner.IntentNudge = cfg.Agent.IntentNudge
		childRunner.SkillIndex = skillIndex
		childRunner.MemoryProvider = newDBMemoryProvider(database)
		childRunner.PreferenceProvider = preferenceProvider
		childRunner.ProjectID = projectID
		if cfg.Agent.ReconnectMaxWaitSeconds > 0 {
			childRunner.ReconnectMaxWait = time.Duration(cfg.Agent.ReconnectMaxWaitSeconds) * time.Second
		}
		if cfg.Agent.IdleTimeoutSeconds > 0 {
			childRunner.IdleTimeout = time.Duration(cfg.Agent.IdleTimeoutSeconds) * time.Second
		}
		if cfg.Agent.RequestCeilingSeconds > 0 {
			childRunner.RequestCeiling = time.Duration(cfg.Agent.RequestCeilingSeconds) * time.Second
		}
		childRunner.VerificationGate = cfg.Agent.VerificationGateEnabled()
		childRunner.SetForceClass("question")
		decoding := resolveActionDecoding(route.Preset.ToolCalling, p.Capabilities(context.Background()))
		childRunner.NativeTools = decoding.Native
		childRunner.ResponseFormat = decoding.ResponseFormat
		if cap := roleToolIterations(cfg, agent.RoleSDDPlanAuthor); cap > 0 {
			childRunner.MaxToolIterations = cap
		}
		childRunner.Pricing = pricing.Lookup(route.Preset.Provider, route.Preset.Model, route.Preset.Pricing, state.Logger())
		childRunner.PricingKnown = pricing.Known(route.Preset.Provider, route.Preset.Model, route.Preset.Pricing)
		childRunner.SystemPromptAddendum = repoInstructionsForPlanAuthor
		author := sddauthor.NewRunner(childRunner)
		author.Auto = func() bool { return state.InteractionState().Auto }
		return author, nil
	}
}

// makePipelineRegistryFactory returns a RegistryFactory that builds a fresh
// tool registry bound to a per-dispatch execution context. The dispatcher
// passes the runner's own child session so stateful tools (todo.write)
// land where the drill-down card renders; the native toolset still closes
// over the per-dispatch worktree root and artifact aliases.
// The returned registry is then filtered by scope.
//
// ScopeFallback narrows file.write_patch to the controller-supplied
// allowlist (set on Dispatcher.FallbackAllowedFiles immediately before
// each fallback dispatch) so the marshal.agent fallback cannot modify
// parts of the worktree outside its declared scope.
//
// commandService is the conversation's command service, borrowed — never
// created here. A pipeline worker runs inside the conversation that dispatched
// it, so its commands belong to the same supervisor: one capacity, one count
// callback, one exit sink and one stop target. Its output stays child-local
// because SessionState is the runner's own child state.
func makePipelineRegistryFactory(cfg config.Config, state *session.State, pol *policy.PolicyEngine, commandRunner native.CommandRunner, resolver *routedProviderResolver, database *db.DB, projectID int64, skillIndex *skills.Index, parentReg *registry.Registry, commandService *conversationCommandService, images ...*imagepayload.Store) pipeline.RegistryFactory {
	// The image store is variadic for the same reason buildSubagentFactory
	// keeps its wrapper: a pipeline worker runs inside the conversation that
	// dispatched it, so it borrows that conversation's store, while the test
	// call sites that build a registry-only factory pass nothing and get a
	// toolset with no image tools.
	var imageStore *imagepayload.Store
	if len(images) > 0 {
		imageStore = images[0]
	}
	return func(ctx pipeline.ExecutionContext, scope pipeline.RegistryScope, childState *session.State) (*registry.Registry, error) {
		childReg := registry.New()
		var jobManager *native.JobManager
		if commandService != nil {
			jobManager = commandService.manager
		}
		nativeOpts := native.Options{
			WorkspaceRoot:  ctx.WorkspaceRoot,
			CommandRunner:  commandRunner,
			MaxOutputBytes: cfg.Tools.Shell.MaxOutputBytes,
			SessionState:   childState,
			Config:         cfg,
			AgentID:        newWorkerActorID("pipeline"),
			AgentLabel:     "a pipeline worker",
			JobManager:     jobManager,
			// A dispatch's commands belong to THIS dispatch's worktree, not to
			// whatever the session's active root happens to be later. Capturing
			// it here — per registry, read at admission — is what stops a
			// sibling dispatch or a workspace change from redirecting a command
			// that already started.
			CommandDir: ctx.WorkspaceRoot,
			NamedRoots: ctx.NamedRoots(),
			Images:     imageStore,
		}
		// The child's engine reads the captured owner's live config/rules and
		// checks risk against THIS registry, so a scope-filtered tool is
		// evaluated as the child will actually dispatch it. The authorizer is
		// bound to the child actor, not the root.
		if childState != nil && pol != nil {
			childPol := pol.Clone()
			childPol.SetConfigSource(childState.PolicySnapshot)
			childPol.WithRegistry(childReg)
			childAuthorizer := policy.NewAuthorizer(childPol, childState.InteractionAuthority())
			nativeOpts.CommandAdmission = childAuthorizer.BeginCommand
			nativeOpts.CommandAuthorizer = childAuthorizer
			nativeOpts.SetupAuthorizer = childAuthorizer
		}
		// When the pipeline runs in a worktree (WorkspaceRoot != RepoRoot),
		// expose the project root so workers can read files outside the
		// worktree (e.g. ../docs/architecture.md) without the path escaping
		// every allowed root. It is a READ reference: a dispatch's writes
		// belong to its own worktree, never to the checkout it was branched
		// from.
		if ctx.WorkspaceRoot != ctx.RepoRoot {
			nativeOpts.PathGrants = append(nativeOpts.PathGrants, pathutil.RootGrant{Path: ctx.RepoRoot, Read: true})
		}
		if err := native.RegisterAll(childReg, nativeOpts); err != nil {
			return nil, fmt.Errorf("pipeline registry factory: register: %w", err)
		}
		skills.RegisterTool(childReg, skillIndex, childState, skills.SkillsToolOptions{
			HomeDir: state.HomeDir(),
			// Project scope must resolve to the real repository, not the
			// per-dispatch worktree: the worktree is gitignored and removed
			// by workspace.finish, so a skill installed there would vanish.
			WorkingDir: ctx.RepoRoot,
		})
		switch scope {
		case pipeline.ScopeReadOnly:
			return pipelineChildView(registry.ReadOnlyView(childReg)), nil
		case pipeline.ScopeArtifactWriter:
			return pipelineChildView(registry.ArtifactWriterView(childReg, ctx.ArtifactAlias)), nil
		case pipeline.ScopeFallback:
			allowed := currentFallbackAllowedFiles(state)
			if len(allowed) == 0 {
				return nil, fmt.Errorf("pipeline registry factory: fallback scope requires a non-empty allowlist")
			}
			return pipelineChildView(registry.FallbackWriterView(childReg, allowed)), nil
		default:
			// ScopeFull is the implementer/fixer: the only pipeline scope
			// that keeps write and shell tools. It must still lose network
			// tools — pipeline role runners are built with childSession:
			// true, so their policy clone auto-approves a web Confirm with
			// no user watching, and web.fetch bypasses the shell sandbox's
			// network isolation.
			return pipelineChildView(registry.WithoutNetwork(childReg)), nil
		}
	}
}

// pipelineChildDeniedTools are the parent-session surfaces no unattended
// pipeline child may reach, whatever its scope view kept.
//
//   - question.ask: nobody is watching to answer it, so the dispatch stalls
//     until the child's own timeout instead of reporting what it needs.
//   - mode.request: a child must not widen its own authority mid-run.
//   - workspace.worktree / workspace.finish: the controller owns the
//     worktree and the branch; a child that opens or merges one escapes the
//     dispatch's isolation and commits where the run cannot account for it.
//   - tools.select: re-exposing a deferred tool would undo the scope view
//     that removed it — a read-only reviewer could hand itself a shell.
//   - shell.sudo: root in a process with no human present to confirm it.
var pipelineChildDeniedTools = []string{
	"question.ask",
	"mode.request",
	"workspace.worktree",
	"workspace.finish",
	"tools.select",
	"shell.sudo",
}

// pipelineChildView applies the unattended-child denylist to a scope view.
// Every scope returns through it so a future scope cannot forget the list.
func pipelineChildView(view *registry.Registry) *registry.Registry {
	return agent.DenylistView(view, pipelineChildDeniedTools)
}

// currentFallbackAllowedFiles returns the controller's pending fallback
// allowlist, if any. The controller stashes it on the session via
// session.SetSDDFallbackAllowedFiles immediately before each fallback
// dispatch and clears it after; the pipeline registry factory reads it
// back here so FallbackWriterView can narrow file.write_patch to the
// declared paths.
func currentFallbackAllowedFiles(state *session.State) []string {
	if state == nil {
		return nil
	}
	return state.SDDFallbackAllowedFiles()
}

// roleToolIterations returns the per-role tool-iteration cap, falling back
// to the agent-wide cap when no role-specific value is configured.
func roleToolIterations(cfg config.Config, role agent.AgentRole) int {
	if n, ok := cfg.Swarm.Budget.ToolIters[string(role)]; ok && n > 0 {
		return n
	}
	return cfg.Agent.MaxToolIterations
}

// buildSubagentFactory is the test-facing form: children serialize on a
// private lock. Production uses buildSubagentFactoryWithLock so the parent
// runner and every agent.run child share one gate. (Keeping this wrapper
// avoids churning the ~25 test call sites.)
//
// It passes no command service: the wrapper's empty base options already mean
// children fall back to a filtered view of the parent registry (no native
// command tools of their own), and those tests never execute a tool.
func buildSubagentFactory(cfg config.Config, parentState *session.State, parentProvider provider.Provider, parentReg *registry.Registry, pol *policy.PolicyEngine, defaultModel string, router *routing.StaticRouter, resolver *routedProviderResolver, database *db.DB, projectID int64, parentPricing pricing.ModelPricing) (agent.SubagentRunnerFactory, agent.SubagentModelResolver) {
	return buildSubagentFactoryWithLock(cfg, parentState, parentProvider, parentReg, pol, defaultModel, router, resolver, database, projectID, parentPricing, false, &swarm.WriteLock{}, native.Options{}, nil, nil, nil)
}

// buildSubagentFactoryWithLock returns a closure that constructs a fresh
// child Runner for an agent.run invocation. The closure captures the
// parent's provider, policy engine, and base registry; per call it spins up
// a new session.State (so the child's transcript does not pollute the
// parent's message log), a filtered registry view (read-only + network, no
// nested agent.run), and binds RoleSubtask so the system prompt enforces
// the appropriate scope. The child session's depth is parent+1 so its own
// depth guard rejects any attempt to spawn nested subagents.
//
// When the request names a custom agent, the factory resolves it via the
// router and applies its overrides (system prompt, tool denylist, max
// iterations). An explicit model in the request replaces only the resolved
// preset's provider/model; all other overrides are retained. A role in the
// request resolves through the active profile's explicit binding for that
// role, falling back to the default model when the role is unbound. Both
// named-agent and ad-hoc paths wire Pricing, UsageObserver, and MetricsObserver
// so subagent token usage and cost are visible to the parent session.
//
// writeLock is the shared swarm.WriteLock every child runner serializes its
// writes on. Production passes the parent runner's own gate so parent and
// background children (which outlive the spawning turn) serialize together.
//
// commandService is the conversation's command service, borrowed — never
// created here. A child's shell commands belong to the conversation that
// spawned it, so they are counted, settled and stopped through the same
// supervisor as the parent's; its output stays child-local because the child
// registry is bound to the child's own SessionState. A nil service (the test
// wrapper, or a scope with no command tools) simply leaves the child with no
// command owner, and a dispatch through one fails clearly instead of
// supervising commands into a registry nothing owns.
// builtinSubagentRole reports the built-in role a name stands for.
//
// It is what lets agent.run treat a role name passed in its `agent` parameter as
// the role request it plainly is, instead of refusing the whole call with
// "custom agent not found". Only roles a child runner can actually be built for
// are recognised; routing-only roles (router, summarizer, title, embedding) are
// deliberately absent, because none of them is a dispatchable agent.
func builtinSubagentRole(name string) (agent.AgentRole, bool) {
	switch role := agent.AgentRole(strings.ToLower(strings.TrimSpace(name))); role {
	case agent.RoleGeneral, agent.RoleSubtask, agent.RoleReviewer, agent.RolePlanner,
		agent.RoleImplementer, agent.RoleTester, agent.RoleRepoScout:
		return role, true
	case "scout":
		// The short spelling models reach for; RoleRepoScout is the role it
		// names.
		return agent.RoleRepoScout, true
	}
	return "", false
}

// builtinRoleForAgentParam reports the built-in role an agent.run call's `agent`
// parameter stands for, and only when the call did not also name a role: an
// explicit `role` is the caller's own answer, so the two are never mixed.
func builtinRoleForAgentParam(req agent.SubagentRequest) (agent.AgentRole, bool) {
	if strings.TrimSpace(req.Agent) == "" || strings.TrimSpace(string(req.Role)) != "" {
		return "", false
	}
	return builtinSubagentRole(req.Agent)
}

func buildSubagentFactoryWithLock(cfg config.Config, parentState *session.State, parentProvider provider.Provider, parentReg *registry.Registry, pol *policy.PolicyEngine, defaultModel string, router *routing.StaticRouter, resolver *routedProviderResolver, database *db.DB, projectID int64, parentPricing pricing.ModelPricing, parentPricingKnown bool, writeLock *swarm.WriteLock, baseNativeOpts native.Options, watchTransferrer agent.WatchTransferrer, commandService *conversationCommandService, preferenceProvider agent.PreferenceProvider, bindHooks ...func(*agent.Runner)) (agent.SubagentRunnerFactory, agent.SubagentModelResolver) {
	// A child tool ceiling is opt-in. An unset value, like an explicit zero,
	// leaves the child unlimited. Negative values are treated as unset.
	subtaskIters := cfg.Agent.SubtaskIterations
	if !parentState.Layers().SubtaskIterationsSet || subtaskIters < 0 {
		subtaskIters = 0
	}
	metricsObserver := metricsRecorder(database, projectID, parentState.SessionID(), parentState.Logger())
	repoInstructionsForSubagent, _ := loadRepoInstructions(parentState.WorkingDir)

	// Model resolver for the consent gate — mirrors the factory's model
	// resolution without building a runner. Used by agent.run's handler to
	// preview the child's model so it can ask the user for consent when the
	// child's model has different cost implications than the parent's.
	modelResolver := agent.SubagentModelResolver(func(req agent.SubagentRequest) (agent.SubagentModelPreview, error) {
		model := defaultModel
		providerName := ""
		if parentProvider != nil {
			providerName = parentProvider.Name()
		}
		if req.Model != "" {
			if router == nil {
				return agent.SubagentModelPreview{}, fmt.Errorf("explicit model %q requested but no router configured", req.Model)
			}
			eroute, err := router.ResolveExplicitModel(req.Model, agent.RoleSubtask)
			if err != nil {
				return agent.SubagentModelPreview{}, fmt.Errorf("agent.run: %w", err)
			}
			return agent.SubagentModelPreview{
				Model:        eroute.Preset.Model,
				Provider:     eroute.Preset.Provider,
				Pricing:      pricing.Lookup(eroute.Preset.Provider, eroute.Preset.Model, eroute.Preset.Pricing, parentState.Logger()),
				PricingKnown: pricing.Known(eroute.Preset.Provider, eroute.Preset.Model, eroute.Preset.Pricing),
			}, nil
		}
		if req.Role != "" && req.Agent == "" && router != nil {
			if route, ok := router.ResolveRoleIfBound(routing.AgentRole(req.Role)); ok {
				return agent.SubagentModelPreview{
					Model:        route.Preset.Model,
					Provider:     route.Preset.Provider,
					Pricing:      pricing.Lookup(route.Preset.Provider, route.Preset.Model, route.Preset.Pricing, parentState.Logger()),
					PricingKnown: pricing.Known(route.Preset.Provider, route.Preset.Model, route.Preset.Pricing),
				}, nil
			}
		}
		if req.Agent != "" && router != nil {
			roleName, builtinRoleMatches := builtinRoleForAgentParam(req)
			route, err := router.ResolveCustomAgent(req.Agent, agent.RoleSubtask)
			switch {
			case err == nil:
				if req.Model == "" {
					return agent.SubagentModelPreview{
						Model:        route.Preset.Model,
						Provider:     route.Preset.Provider,
						Pricing:      pricing.Lookup(route.Preset.Provider, route.Preset.Model, route.Preset.Pricing, parentState.Logger()),
						PricingKnown: pricing.Known(route.Preset.Provider, route.Preset.Model, route.Preset.Pricing),
					}, nil
				}
			case builtinRoleMatches:
				// A built-in role name in `agent` is a role request, not a typo:
				// preview the model the role is bound to, and fall through to
				// the default preview when the role is unbound (exactly as an
				// explicit `role` does).
				if req.Model == "" {
					if roleRoute, bound := router.ResolveRoleIfBound(roleName); bound {
						return agent.SubagentModelPreview{
							Model:        roleRoute.Preset.Model,
							Provider:     roleRoute.Preset.Provider,
							Pricing:      pricing.Lookup(roleRoute.Preset.Provider, roleRoute.Preset.Model, roleRoute.Preset.Pricing, parentState.Logger()),
							PricingKnown: pricing.Known(roleRoute.Preset.Provider, roleRoute.Preset.Model, roleRoute.Preset.Pricing),
						}, nil
					}
				}
			default:
				return agent.SubagentModelPreview{}, fmt.Errorf("agent.run: %w", err)
			}
		}
		// No explicit model, bound role or named agent: the child uses the
		// parent's own route, so its price is the parent's — knownness included.
		// Leaving it unknown would be wrong for an operator who stated a rate,
		// and reading zero as free would be wrong for everyone else.
		return agent.SubagentModelPreview{Model: model, Provider: providerName, Pricing: parentPricing, PricingKnown: parentPricingKnown}, nil
	})

	return func(req agent.SubagentRequest) (*agent.Runner, *session.State, error) {
		// A named custom agent may narrow the child's immutable ceiling. Its
		// Mode/Auto are restrictions only; the live owner tuple still decides.
		childCeiling := interaction.Ceiling{Act: true, Auto: true, System: true}
		if parentState.InteractionState().Mode == interaction.ModeAsk {
			// A child spawned under Ask (e.g. a shared-workspace read-only
			// delegation) must stay read-only for its lifetime and never
			// escalate to Act even if the parent later switches modes.
			childCeiling.Act = false
			childCeiling.Auto = false
		}
		if req.Agent != "" && router != nil {
			if route, err := router.ResolveCustomAgent(req.Agent, agent.RoleSubtask); err == nil {
				childCeiling = narrowAgentCeiling(childCeiling, route.CustomAgent)
			}
		}
		childState := session.New(parentState.Config, parentState.WorkingDir, time.Now(), session.Persistence{}, session.WithDepth(parentState.SubagentDepth()+1), session.WithSubagentMaxConcurrency(parentState.Config.Agent.MaxConcurrentSubagents), session.WithInteractionOwner(parentState, childCeiling))
		childState.ShareHookSession(parentState)
		// Hook-observed writes belong to the same ledger namespace this
		// child's own tools use: the conversation's ledger for a shared
		// child, the per-task namespace for an isolated one.
		if req.Binding.Mode == subagentwork.ModeIsolated {
			childState.SetLedgerKey(subagentLedgerNamespace(parentState, req))
		} else {
			childState.SetLedgerKey(parentState.SessionID())
		}
		// Seed the child with the parent's session context. Layer-aware
		// project saves (config.SaveProjectConfig) compare against
		// state.Layers(): a child without the snapshot silently regresses to
		// write-everything, and config writes from the TUI reach children
		// through the shared ConfigReloader — so a subagent could bake
		// user-global values into the committable .marshal/config.toml.
		childState.SetLayers(parentState.Layers())
		childState.SetHomeDir(parentState.HomeDir())
		childState.SetTrusted(parentState.Trusted())
		// System access needs an explicit request from this child, and the
		// live owner must also currently hold it; the actor authority
		// intersects the two. Capture only this child's request here — never a
		// one-time snapshot of the parent's grant.
		childState.SetSystemAccess(req.System)
		// The child needs its own native toolset, not a filtered view of the
		// parent's. SubtaskScopeView re-registers the parent's existing Tool
		// values, whose handlers close over the parent's toolSet — so a
		// filtered view still writes into the parent's session state. That is
		// how a child's shell output ended up streaming into the parent's
		// in-flight agent.await row.
		//
		// The test wrapper passes an empty baseNativeOpts (no WorkspaceRoot),
		// so we fall back to the old SubtaskScopeView view there — those tests
		// only inspect model/pricing/iterations and never execute a tool.
		var roReg *registry.Registry
		childPol := pol
		if baseNativeOpts.WorkspaceRoot != "" {
			childOpts := baseNativeOpts
			// The child writes into the conversation's file ledger, so it names
			// itself as the writer: a stale-file error can then say "last
			// written by a subagent", which is what tells the orchestrator to
			// serialise instead of guessing.
			childOpts.AgentID = req.ActorID
			if childOpts.AgentID == "" {
				// Never let an unidentified child collapse into its label: two
				// same-label agents would then exempt each other's writes.
				childOpts.AgentID = newWorkerActorID("subagent")
			}
			childOpts.AgentLabel = req.ActorLabel
			// A child's commands belong to the conversation that spawned it,
			// so the child borrows the conversation's command service rather
			// than owning one. Its output stays child-local (SessionState is
			// the child's), while the running count and the durable exit sink
			// stay parent-owned (both were installed at owner construction).
			// A nil service — the test wrapper, a fixture without an owner —
			// leaves the child with no command owner, and a shell dispatch
			// through it fails clearly instead of supervising commands into a
			// registry nothing owns.
			childOpts.JobManager = commandServiceManager(commandService)
			// A subagent must not be able to run privileged commands: its
			// prompt would have no transport to render it, so the call would
			// hang until turn cancellation. Today that is enforced only by
			// the child's SecretPromptCapable defaulting to false — a fragile
			// gate, since any future change that propagates the flag to child
			// states would silently hand children a working shell.sudo. Clear
			// the authorizer here so the documented gate is the real one.
			childOpts.CommandAuthorizer = nil
			// Bind the child's whole tool surface to the workspace its
			// dispatcher recorded BEFORE anything reads its authority: the
			// authority snapshot carries the workspace root. This is what
			// stops a child from following a parent that later rebinds, and
			// what gives the child its own undo slot, ledger and command
			// directory.
			boundOpts, bindErr := bindSubagentWorkspace(parentState, childState, req, childOpts)
			if bindErr != nil {
				return nil, nil, bindErr
			}
			childOpts = boundOpts
			childReg := registry.New()
			// The child's engine reads the captured owner's live config/rules,
			// evaluates against the child registry, and admits through the
			// child actor rather than the root. A construction-only caller may
			// pass no engine; the child then has no policy surface, which is
			// enough for registry-shape tests and fails closed at dispatch.
			if pol != nil {
				childPol = pol.Clone()
				childPol.SetConfigSource(childState.PolicySnapshot)
				childAuthorizer := policy.NewAuthorizer(childPol, childState.InteractionAuthority())
				childOpts.CommandAdmission = childAuthorizer.BeginCommand
				childOpts.SetupAuthorizer = childAuthorizer
			}
			if err := native.RegisterAll(childReg, childOpts); err != nil {
				return nil, nil, fmt.Errorf("agent.run: child registry: %w", err)
			}
			// Copy non-native tools (MCP, skills, desktop) from the parent's
			// scoped registry so the child still sees them. Inherit skips a
			// name the child already holds, so a child's own registration
			// always wins; a copied session-bound MCP tool keeps this
			// session's identity and authority in the child.
			if err := childReg.Inherit(agent.SubtaskScopeView(parentReg)); err != nil {
				return nil, nil, fmt.Errorf("agent.run: inherit session tools: %w", err)
			}
			// Apply the ONE scope view to the FULLY assembled registry, so the
			// exclusions hold for native registration and inherited tools
			// alike: the child's own native registration would otherwise
			// re-add mode.request, tools.select, the workspace lifecycle pair
			// and privileged execution after the parent's view filtered them.
			// The list lives in SubtaskScopeView; this call site must not keep
			// a second copy of it.
			roReg = agent.SubtaskScopeView(childReg)
			// Point the child policy at the registry it will actually dispatch
			// through, not the unfiltered one it was assembled from.
			if childPol != nil && pol != nil {
				childPol.WithRegistry(roReg)
			}
		} else {
			roReg = agent.SubtaskScopeView(parentReg)
		}
		role := agent.RoleSubtask
		model := defaultModel
		childProvider := parentProvider
		var addendum string
		var pricingRates pricing.ModelPricing
		pricingRatesKnown := parentPricingKnown
		iters := subtaskIters
		// Ad-hoc sampling overrides from the agent.run call win over the
		// named agent's own config (explicit override > preset > role default).
		var tempOverride *float64
		var thinkOverride string
		if req.Temperature != nil {
			tempOverride = req.Temperature
		}
		if req.Thinking != "" {
			thinkOverride = req.Thinking
		}
		// An explicit provider/model pair resolves first so invalid pairs
		// fail clearly before any execution, and so a named agent can replace
		// only its preset provider/model while keeping its other overrides.
		var targetRoute routing.Route
		if req.Model != "" {
			if router == nil {
				return nil, nil, fmt.Errorf("agent.run: explicit model %q requested but no router configured", req.Model)
			}
			eroute, err := router.ResolveExplicitModel(req.Model, agent.RoleSubtask)
			if err != nil {
				return nil, nil, fmt.Errorf("agent.run: %w", err)
			}
			model = eroute.Preset.Model
			pricingRates = pricing.Lookup(eroute.Preset.Provider, eroute.Preset.Model, eroute.Preset.Pricing, parentState.Logger())
			pricingRatesKnown = pricing.Known(eroute.Preset.Provider, eroute.Preset.Model, eroute.Preset.Pricing)
			targetRoute = eroute
		}
		// Role pinning: applies only when no explicit model/agent was requested,
		// and only when the role is explicitly bound in the profile. Unbound or
		// inherited bindings keep the default model (today's behavior).
		if req.Role != "" && req.Model == "" && req.Agent == "" && router != nil {
			if route, ok := router.ResolveRoleIfBound(routing.AgentRole(req.Role)); ok {
				model = route.Preset.Model
				pricingRates = pricing.Lookup(route.Preset.Provider, route.Preset.Model, route.Preset.Pricing, parentState.Logger())
				pricingRatesKnown = pricing.Known(route.Preset.Provider, route.Preset.Model, route.Preset.Pricing)
				targetRoute = route
			}
		}
		if req.Agent != "" && router != nil {
			roleName, builtinRoleMatches := builtinRoleForAgentParam(req)
			route, err := router.ResolveCustomAgent(req.Agent, agent.RoleSubtask)
			switch {
			case err == nil:
				if req.Model == "" {
					model = route.Preset.Model
					pricingRates = pricing.Lookup(route.Preset.Provider, route.Preset.Model, route.Preset.Pricing, parentState.Logger())
					pricingRatesKnown = pricing.Known(route.Preset.Provider, route.Preset.Model, route.Preset.Pricing)
					targetRoute = route
				}
				if route.CustomAgent != nil {
					ca := route.CustomAgent
					addendum = ca.SystemPrompt
					if len(ca.ToolDenylist) > 0 {
						roReg = agent.DenylistView(roReg, ca.ToolDenylist)
					}
					if ca.MaxIterationsUnlimited {
						iters = 0 // unlimited, matching DefaultMaxToolIterations semantics
					} else if ca.MaxIterations > 0 {
						iters = ca.MaxIterations
					}
					if tempOverride == nil {
						tempOverride = ca.Temperature
					}
					if thinkOverride == "" {
						thinkOverride = ca.Thinking
					}
				}
			case builtinRoleMatches:
				// `agent` naming a built-in role is treated exactly as if it
				// had been passed in `role`: the role's bound model applies, and
				// there is no custom-agent override set to apply. Failing the
				// whole dispatch here was the bug — a model asking for
				// "reviewer" or "general" is naming a role, not a missing agent.
				if req.Model == "" {
					if roleRoute, bound := router.ResolveRoleIfBound(roleName); bound {
						model = roleRoute.Preset.Model
						pricingRates = pricing.Lookup(roleRoute.Preset.Provider, roleRoute.Preset.Model, roleRoute.Preset.Pricing, parentState.Logger())
						pricingRatesKnown = pricing.Known(roleRoute.Preset.Provider, roleRoute.Preset.Model, roleRoute.Preset.Pricing)
						targetRoute = roleRoute
					}
				}
			default:
				return nil, nil, fmt.Errorf("agent.run: %w", err)
			}
		}
		if targetRoute.Preset.Provider != "" && (parentProvider == nil || targetRoute.Preset.Provider != parentProvider.Name()) {
			// In tests resolver may be nil; keep the parent provider so
			// unit tests that only inspect model/pricing still work.
			if resolver != nil {
				p, err := resolver.providerFor(targetRoute)
				if err != nil {
					return nil, nil, fmt.Errorf("agent.run: model %q: %w", model, err)
				}
				childProvider = p
			}
		}
		// Resolve action decoding from the child's route preset and the
		// child provider's capabilities — matching roleRunnerSpec.newRunner.
		// Hardcoding NativeTools=true sent tool definitions to providers
		// that ignored them, leaving the model unable to call tools.
		toolCalling := "native"
		if targetRoute.Preset.ToolCalling != "" {
			toolCalling = targetRoute.Preset.ToolCalling
		}
		// A nil provider (unit tests that only inspect model/pricing) has no
		// capabilities to probe; default to native tool-calling, the old
		// behavior, so those tests keep working.
		var caps schema.ProviderCapabilities
		if childProvider != nil {
			caps = childProvider.Capabilities(context.Background())
		}
		decoding := resolveActionDecoding(toolCalling, caps)
		// Rebind todo.write to the child's own session: a subagent's task
		// list must not overwrite the parent's visible list.
		if err := roReg.Replace(native.TodoWriteTool(childState)); err != nil {
			parentState.Logger().Warn("subagent: todo rebind failed; child shares parent todos", "error", err)
		}
		child := agent.NewRunner(childProvider, roReg, childPol, childState, model)
		if len(bindHooks) > 0 && bindHooks[0] != nil {
			bindHooks[0](child)
		}
		child.Role = role
		child.PreferenceProvider = preferenceProvider
		// Without this the child's image.view stores an image its own request
		// then cannot resolve: the encoder fails with ErrVisionUnsupported
		// before anything is sent.
		resolver.applyVision(child)
		// A child on an explicitly resolved route that cannot carry images
		// must not be offered the tool that produces them, as a role runner
		// is not. A child on the default model has no route here; its own
		// request gate drops tool-result images when its resolved route is
		// vision-off.
		if targetRoute.Preset.Ref() != "" && !targetRoute.Vision {
			child.Registry = agent.DenylistView(child.Registry, []string{"image.view"})
		}
		child.NarrationPrompt = cfg.Agent.NarrationPrompt
		child.IntentNudge = cfg.Agent.IntentNudge
		if req.Agent != "" {
			child.ActorLabel = req.Agent
		}
		child.MaxToolIterations = iters
		child.TemperatureOverride = tempOverride
		child.ThinkingOverride = thinkOverride
		// Global verification-gate fallback, matching the parent runner's
		// wiring; a preset override still wins per-route via the child's
		// RouteResolver (Runner.verificationGateOn).
		child.VerificationGate = cfg.Agent.VerificationGateEnabled()
		child.NativeTools = decoding.Native
		child.ResponseFormat = decoding.ResponseFormat
		// Set a route resolver so the child's RunTask can derive the
		// correct context window and max output from the resolved route.
		// Without this, resolveRoute returns an empty Route with
		// Window=0, causing premature context truncation.
		if targetRoute.Preset.Ref() != "" {
			// Explicit model or named agent: use a static resolver that
			// always returns the already-resolved target route.
			child.RouteResolver = &staticRouteResolver{route: targetRoute, provider: childProvider}
		} else if resolver != nil {
			// Default model: reuse the parent's resolver so the child
			// gets the same context window as the parent.
			child.RouteResolver = resolver
		}
		child.SystemPromptAddendum = composeAddendum(repoInstructionsForSubagent, addendum)
		child.Pricing = pricingRates
		child.PricingKnown = pricingRatesKnown
		child.MetricsObserver = metricsObserver
		child.WriteGate = writeLock
		// Wire the watch manager onto the child runner so its completion
		// goroutine can re-parent the child's once watches and stop its
		// repeat watches when the subagent ends.
		child.WatchTransferrer = watchTransferrer
		// A synthetic child (agent.run) owns its own stop group, but it shares
		// the parent's session and command service, so its commands still
		// arbitrate at one boundary. newSubagentFactory's caller replaces this
		// with the child's dedicated group once the view id exists.
		child.ExecutionControl = agent.NewSyntheticExecutionControl(parentState)
		// C-1: wire the snapshot service onto the child runner so its
		// pre-write snapshots are recorded against the child's own session
		// ID. Without this, a background child can clobber files with no
		// rollback coverage — the parent's dispatch-time snapshot records
		// changedFilesForTool("agent.run", ...) which is always empty.
		//
		// The view is bound to the child's recorded root, not the parent's
		// live one: a child that kept the mutable parent pointer would
		// snapshot and restore whichever checkout the parent rebinds to next.
		if snap := parentState.Snapshotter(); snap != nil {
			child.Snapshotter = bindSubagentSnapshotter(snap, req.Binding.Root)
			child.SnapshotRecorder = database
		}
		// A background child's writes must drop the parent's cached reads;
		// the child's own ClearToolCache only covers its own session.
		child.CacheInvalidator = parentState.ClearToolCache
		// Record child usage on the child's own session state (visible in
		// the drilled-in view). It must NOT fold into the parent's
		// turn-usage counter: the status bar shows that counter as live
		// parent-turn context use, and folding made it inflate past the
		// window and snap back. Session-level rollups come from
		// turn_metrics, which MetricsObserver already feeds.
		child.UsageObserver = func(usage schema.TokenUsage) {
			childState.SetTurnUsage(usage.PromptTokens + usage.CompletionTokens)
		}
		return child, childState, nil
	}, modelResolver
}

// staticRouteResolver implements agent.RouteResolver, always returning the
// same pre-resolved route. Used by subagent children that were dispatched
// with an explicit model or named agent so their RunTask derives the
// correct context window without re-resolving through the profile.
type staticRouteResolver struct {
	route    routing.Route
	provider provider.Provider
}

func (s *staticRouteResolver) Resolve(string) (routing.Route, provider.Provider, error) {
	return s.route, s.provider, nil
}

type actionDecodingConfig struct {
	Native         bool
	ResponseFormat *schema.ResponseFormat
}

// resolveActionDecoding builds the opt-in decoding mode for a model preset.
// It never fails construction: unsupported preferences degrade to the next
// provider-supported mode.
//
// An unset preference ("") falls back to whatever the provider advertises:
// when caps.ToolCalling is true the runner uses native tool-calling, otherwise
// it degrades to the JSON-envelope path (json_schema → json_object → nil),
// matching the "native" preference's fallback. "none" explicitly opts out of
// tool-calling entirely (text-only, no envelope).
func resolveActionDecoding(toolCalling string, caps schema.ProviderCapabilities) actionDecodingConfig {
	switch toolCalling {
	case "native", "":
		if caps.ToolCalling {
			return actionDecodingConfig{Native: true}
		}
		return actionDecodingConfig{ResponseFormat: fallbackResponseFormat(caps)}
	case "json_schema":
		return actionDecodingConfig{ResponseFormat: fallbackResponseFormat(caps)}
	case "none":
		return actionDecodingConfig{}
	}
	return actionDecodingConfig{}
}

func fallbackResponseFormat(caps schema.ProviderCapabilities) *schema.ResponseFormat {
	if caps.StructuredOutput {
		return agent.ActionEnvelopeResponseFormat()
	}
	if caps.JSONMode {
		return &schema.ResponseFormat{Type: "json_object"}
	}
	return nil
}

// buildOAuthWorkers returns one token-refresh worker per provider entry that
// authenticates with OAuth. Both the worker and the provider backend get their
// engine from the same auth resolver, so a proactive refresh and an inline
// chat-time refresh serialize on the same mutex rather than racing: the
// resolver's per-name engine cache is what guarantees the two hold the exact
// same *oauth.Engine (see provider.AuthResolver).
//
// A provider whose engine cannot be built (no OS keychain, or a resolver that
// refuses) is skipped with a warning: the provider itself will report the same
// problem when used, and a missing keychain must not prevent the rest of the
// app from starting.
func buildOAuthWorkers(cfg config.Config, logger *slog.Logger, auth ...provider.AuthResolver) []worker.Worker {
	authResolver := effectiveAuthResolver(firstAuthResolver(auth))
	var out []worker.Worker
	for name, pc := range cfg.Providers {
		if pc.Auth != "oauth" || pc.Type != "openai_codex" {
			continue
		}
		engine, err := authResolver.CodexOAuthEngine(name)
		if err != nil {
			logger.Warn("oauth refresh worker not started", "provider", name, "err", err)
			continue
		}
		out = append(out, &oauthworker.Worker{
			Engine:   engine,
			Provider: name,
			Logger:   logger,
		})
	}
	return out
}

// layerReloaderFor returns the TUI's layer-reload function: it re-runs
// LoadLayers with the same home/working context as startup and replays the
// session's trust decision through config.LoadSessionLayers, which never
// prompts and never persists. The interactive TerminalResolver must never
// run here: the reloader executes inside the TUI event loop, where its
// stdin prompt would freeze the interface (the TUI owns stdin, and the fd
// is still a terminal in a real launch). The reloader reads the state's
// current answer, so a session that starts untrusted and gains a trust while
// it runs (a daemon session, P4 D8) picks the project layer up on its next
// reload. A session that answered at startup keeps that answer unless a
// client trust replaces it.
func layerReloaderFor(homeDir, workingDir string, trusted func() bool) func() (config.Layers, bool) {
	return func() (config.Layers, bool) {
		t := false
		if trusted != nil {
			t = trusted()
		}
		layers, err := config.LoadSessionLayers(homeDir, workingDir, t)
		if err != nil {
			return config.Layers{}, false
		}
		// Same template-default rebind as the startup loader so an
		// in-session reload can't resurrect a stale false.
		provider.RebindTemplateDefaults(&layers.Merged)
		return layers, true
	}
}

// closeWhenLanded retires a resource a reload replaced, at the point the rebuilt
// configuration has actually been adopted by the live runner.
//
// A turn holds the runner's reload lock for its whole duration, so a rebuilt
// configuration installs at the turn boundary and the turn in flight keeps the
// pointers it started with — including the tool registry, whose MCP handlers dial
// the manager the reload replaced. Closing that manager at reload time would fail
// every MCP call the turn makes for the rest of it, so the close waits for landed,
// the channel Runner.InstallReload closes on adoption.
//
// When no install is pending — there was no live runner, or the rebuild adopted
// synchronously — the close happens before this returns and its error is the
// caller's to report. A deferred close cannot be: it reports through the log once
// it runs, which is the moment the old resource actually goes away.
func closeWhenLanded(label string, landed <-chan struct{}, closeFn func() error) error {
	if closeFn == nil {
		return nil
	}
	if landed == nil || channelClosed(landed) {
		return closeFn()
	}
	go func() {
		<-landed
		if err := closeFn(); err != nil {
			slog.Default().Warn("reload: a replaced resource could not be retired after the install landed",
				"resource", label, "err", err)
		}
	}()
	return nil
}

// channelClosed reports whether ch has already been closed, without blocking.
func channelClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func reloadAgentRuntime(ctx context.Context, cfg config.Config, rt *Runtime) error {
	// A reload mutates the runtime in several phases that are not
	// individually atomic: the dry-run build, the in-place field/pointer
	// swap, and the old-generation cleanup. Serialize the whole operation.
	// The headless /mcp auth completion fires this from a different goroutine
	// than a turn's own config.*.set reload, so without this gate two reloads
	// could interleave.
	rt.reloadMu.Lock()
	defer rt.reloadMu.Unlock()

	// A reload loads config from disk, which knows nothing of the session's
	// own routing; carry it over so the session keeps its profile and
	// overrides.
	if cfg.SessionRouting.Empty() && rt.State != nil {
		cfg.SessionRouting = rt.State.Config.SessionRouting
	}
	// Validate the candidate's configured tuple before the build: a reload that
	// cannot describe a valid starting tuple must change no config, tuple,
	// access source or revision.
	if _, err := cfg.InteractionDefaults(); err != nil {
		if rt.Logger != nil {
			rt.Logger.Warn("reload: invalid interaction defaults; keeping previous config", "error", err)
		}
		return fmt.Errorf("reload: invalid interaction defaults: %w", err)
	}

	// The incoming config is the new *configured* baseline; the mode the
	// session actually runs with may differ, because a manual selection or an
	// approved grant is a session-scoped override that an unrelated reload
	// must not silently revert. Build from the effective mode so the rebuilt
	// policy engine agrees with what the session reports, and keep the
	// configured value for the baseline update below.
	effectiveCfg := cfg
	if rt.State != nil {
		st, err := rt.State.InteractionForConfig(cfg)
		if err != nil {
			return fmt.Errorf("reload: interaction state unavailable: %w", err)
		}
		effectiveCfg.Agent.Mode = st.Mode
		effectiveCfg.Agent.Auto = st.Auto
	}

	db := must[*db.DB](rt.DB)
	jb := must[*pubsub.Broker[native.JobEvent]](rt.JobBroker)
	// Reuse the runtime's stable WriteLock: in-flight background children
	// from the pre-reload generation hold it, so the rebuilt parent and
	// subagent factory must serialize on the same gate.
	lock := rt.WriteLock
	if lock == nil {
		lock = &swarm.WriteLock{}
	}
	// Borrow the conversation's command service. A reload changes FUTURE
	// launches only: the candidate build validates first and the new launch
	// generation is committed last, so a failed candidate leaves the service,
	// its callbacks and the previous generation untouched — and the service is
	// never closed here. A reload that shut the old manager down would kill
	// still-running commands and orphan every handle the transcript, the TUI
	// lane and agent.await already hold.
	service := rt.CommandService
	if service == nil && rt.JobManager != nil {
		// A Runtime assembled without the service field (test fixtures from
		// before the service existed) still owns a manager. Adopt it rather
		// than minting a second supervisor: that keeps the handles and
		// callbacks the fixture already holds, which is exactly the
		// ownership rule production follows.
		service = &conversationCommandService{manager: rt.JobManager, generation: 1}
		rt.CommandService = service
	}
	// The build uses effectiveCfg, not cfg: a session mode override must
	// survive the reload, so the rebuilt policy engine has to agree with what
	// the session reports.
	newHookGate := &HookGate{}
	newRunner, newReg, newSwarmRunner, newMCP, newSnap, newJobMgr, newWatchMgr, newDesktopCloser, newSubagentFactory, newPipelineFactory, newPlanAuthorFactory, newSwarmOverrideFactory, err := buildAgentRunnerWithLock(rt.workCtx, effectiveCfg, rt.State, db, rt.ProjectID, rt.SkillIndex, rt.DataDir, rt.Images, rt.additionalDirs, jb, must[*pubsub.Broker[watch.Event]](rt.WatchBroker), rt.WatchResume, rt.ConfigReloader, rt.HomeDir, lock, service, rt.LSPManager, rt.marshalStudio, preferenceProviderFor(rt.preferencesLedger), newHookGate, rt.AuthResolver)
	if err == nil {
		newReg, err = composeConversation(rt.conversation, planningProjects(rt.additionalDirs), effectiveCfg, newRunner, newReg)
		if err != nil {
			err = errors.Join(err, closeCandidateRunner(newRunner, rt.Runner, newMCP, newWatchMgr, newDesktopCloser))
		}
	}
	if err != nil {
		// A failed dry run leaves the configured baseline, the override, the
		// system flag and the existing runner exactly as they were.
		slog.Default().Warn("reload: dry-run build failed; keeping previous config",
			"err", err)
		rt.State.AddMessage(session.RoleSystem,
			"Config reload failed; keeping previous settings.",
			session.ContentTypePlain)
		return err
	}

	// Capture old values for cleanup under the pointer mutex.
	rt.mu.Lock()
	// Config validated — install it under both the reload gate (one writer
	// at a time) and the pointer mutex. The session rebases against the
	// configured value: an unchanged configured mode keeps the session
	// override, an explicit change to it clears the override, and the system
	// flag survives either way.
	if _, err := rt.State.RebaseInteractionConfig(cfg); err != nil {
		rt.mu.Unlock()
		// The candidate did not become live. Its private resources can be
		// closed; the borrowed conversation command service must survive.
		if newMCP != nil {
			err = errors.Join(err, newMCP.Close())
		}
		if newWatchMgr != nil {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			err = errors.Join(err, newWatchMgr.Close(cleanupCtx))
			cancel()
		}
		// The rebuilt controller is a private resource of the discarded
		// candidate. Close only when it opened its own generation: a controller
		// that RESUMED a generation shares that row with whoever keeps archiving
		// into it, and ending it here would close a generation the conversation
		// still uses.
		//
		// Two owners can be archiving into it. One is the live runner. The other is
		// a rebuilt configuration an EARLIER reload handed over and this one is
		// replacing before it landed: that install is still waiting for the turn to
		// end, and its controller may hold the very generation this candidate
		// resumed (a reload that turned rollover on started the row, and this
		// failing reload was built on top of it). GenerationIsInUse knows both, so
		// the row a waiting install is about to adopt is spared.
		if newRunner != nil && newRunner.Rollover != nil && newRunner.Rollover.Controller != nil {
			if genID, _, _ := newRunner.Rollover.Controller.Current(); !rt.Runner.GenerationIsInUse(genID) {
				err = errors.Join(err, newRunner.Rollover.Close(context.Background()))
			}
		}
		if newDesktopCloser != nil {
			newDesktopCloser()
		}
		return err
	}
	// Runtime.Config stays the configured baseline, never the effective mode:
	// it is what a later reload and a new session start from.
	rt.Config = cfg
	// Publish the freshly built hook gate only after the reload succeeded.
	rt.HookGate = newHookGate
	oldMCP := rt.MCPManager
	oldWatchMgr := rt.WatchManager
	oldDesktopCloser := rt.DesktopCloser

	// Wire the hook runner onto the rebuilt runner *before* it is adopted or
	// copied from. Doing it only in the adoption branch meant a reload of a
	// live session (the common case) carried the old runner's HookRunner over
	// via CopyFrom — or a nil one — so hooks added, removed or retargeted by a
	// config reload never took effect until a restart.
	if rt.State.Trusted() && len(cfg.Hooks.Entries) > 0 {
		newRunner.HookRunner = hooks.NewRunnerFromConfig(cfg.Hooks)
	}
	rt.configureHooks(newRunner, hooksReleased)
	// Copy in-place fields. When the startup provider build failed there is
	// no live runner to mutate — adopt the rebuilt one wholesale (mirroring
	// the startRuntime hook wiring) so the session can recover via /connect
	// or /settings without a restart.
	adopted := rt.Runner == nil
	if adopted {
		rt.Runner = newRunner
	}
	liveRunner := rt.Runner
	// The re-assertions below run WITH the copy, under the lock that published
	// it: they correct a field the copy carries (ForceClass) and re-point state
	// the rebuilt engine does not carry (its policy config source). The adopted
	// branch (no live runner to copy from) runs them inside this critical
	// section; the in-place branch hands the same closure to InstallReload,
	// which runs it under the runner's reload write lock.
	adopt := func() {
		// The live runner keeps the runtime's snapshot-warning suppression
		// state, whether it was mutated in place or adopted wholesale: a reload
		// must not re-warn the user about a snapshot condition they have already
		// been told about, and a capture that succeeds later must still clear the
		// state that suppressed it. This one is a plain unlocked write, which is
		// why the adopted branch's placement inside rt.mu matters: the runner it
		// publishes is readable the moment the pointer mutex drops.
		if rt.SnapshotWarnings != nil {
			liveRunner.SetSnapshotWarningState(rt.SnapshotWarnings)
		}
		// The rebuilt policy engine was constructed from the effective mode, but
		// the copy may carry over the pre-reload engine's state; re-assert the
		// session's effective access pair so the runner and the session agree
		// after the swap. This is presentation of already-decided state, not a
		// new grant: it applies the mode the session already reports.
		effective := rt.State.AccessState()
		liveRunner.SetForceClass(forceClassForMode(effective.Mode))
		if liveRunner.Policy != nil {
			// Point the installed engine at the owner's live policy snapshot:
			// config, session rules and the access revision come from one owner
			// transaction, so a later grant or reload cannot leave the engine
			// evaluating an old config under a new revision.
			liveRunner.Policy.SetConfigSource(rt.State.PolicySnapshot)
		}
	}
	if rt.SwarmRunner == nil {
		rt.SwarmRunner = newSwarmRunner
	} else if newSwarmRunner != nil {
		*rt.SwarmRunner = *newSwarmRunner
	}
	if newPipelineFactory != nil {
		rt.PipelineFactory = newPipelineFactory
	}
	if newSwarmOverrideFactory != nil {
		rt.SwarmOverrideFactory = newSwarmOverrideFactory
	}
	if newPlanAuthorFactory != nil {
		rt.PlanAuthorFactory = newPlanAuthorFactory
	}

	// Swap reload-owned pointers.
	rt.ToolRegistry = newReg
	if newMCP != nil {
		rt.MCPManager = newMCP
	} else {
		rt.MCPManager = nil
	}
	if newSnap != nil {
		rt.Snapshot = newSnap
	} else {
		rt.Snapshot = nil
	}
	rt.JobManager = newJobMgr.manager
	rt.CommandService = newJobMgr
	rt.WatchManager = newWatchMgr
	rt.DesktopCloser = newDesktopCloser
	rt.CustomAgentFactory = newSubagentFactory
	if adopted && liveRunner != nil {
		// There was no live runner to hand the rebuild to: it IS the runner now,
		// so the runtime-owned re-assertions are applied here, inside the pointer
		// critical section that published it. Applying them after the unlock (as
		// the handed-over branch does, under the runner's own write lock) would
		// let a turn that picked the new runner up race the unlocked
		// snapshot-warning write.
		adopt()
	}
	rt.mu.Unlock()

	// Install the rebuilt configuration on the live runner OUTSIDE the pointer
	// mutex, and WITHOUT waiting for an in-flight turn.
	//
	// A turn holds the runner's reload lock for reading for its whole duration, so
	// a copy that waited for it would hold rt.reloadMu — which this whole reload
	// holds — for the length of a turn. That is not merely slow: a turn waiting
	// for an access decision is released by a resolver that takes rt.reloadMu
	// (Runtime.AccessRequest, Runtime.ResolveAccess), so the reload would wait for
	// a turn that is waiting for the reload, with the prompt still on screen and
	// no way out but cancelling the turn. InstallReload adopts the rebuilt fields
	// at the turn boundary instead: the turn in flight finishes under one
	// consistent configuration and the reload returns immediately.
	// reloadLanded is closed by the runner once the rebuilt configuration has
	// actually been adopted. It gates retiring the resources the previous
	// configuration owned, which a turn in flight may still be using.
	var reloadLanded <-chan struct{}
	if !adopted && liveRunner != nil {
		reloadLanded = liveRunner.InstallReload(newRunner, adopt)
	}

	// Cleanup old resources outside the lock.
	var cleanupErr error
	// The Studio attach worker still holds the registry and manager this reload
	// just replaced. Stopping it here — cancel and join — is what retires that
	// target before the old manager closes below: an attach in flight appends to
	// the manager's client list, which carries no lock of its own, while Close
	// walks the same list. Left running, the retry would also have registered
	// the recovered tools into a registry no turn reads, leaving the live
	// session connected and tool-less — the state this worker exists to remove.
	// A worker is armed against the live pair once the old generation is gone.
	rt.stopStudioAttach()
	if oldMCP != nil {
		// Check that the old interface holds a non-nil concrete pointer.
		//
		// The manager is retired only once the rebuilt configuration has landed.
		// Its clients are what the pre-reload registry's MCP tool handlers dial,
		// and a turn in flight still holds that registry — the rebuild installs at
		// the turn boundary — so closing it here would fail every MCP call the turn
		// makes after the reload. When no turn is in flight the install has already
		// landed and this closes the manager before returning.
		if err := closeWhenLanded("MCP manager", reloadLanded, oldMCP.Close); err != nil {
			cleanupErr = errors.Join(cleanupErr, err)
		}
	}
	// The command service is deliberately NOT shut down here. A reload is not
	// the end of the conversation: its commands keep running under the same
	// supervisor, which is what lets a foreground wait hand off and an
	// agent.await keep resolving the same handle across the reload. The
	// runtime's own Close (after Quiesce) is the only place the service ends.
	if oldWatchMgr != nil {
		sc, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		closeErr := oldWatchMgr.Close(sc)
		// Cancelled as soon as Close returns: the rest of this reload (LSP
		// rebind, route resolution) does not need the timeout, and deferring it
		// would keep the timer alive for the remainder of the function.
		cancel()
		if closeErr != nil {
			cleanupErr = errors.Join(cleanupErr, closeErr)
		}
		// Reconcile the joined manager's terminal snapshot into durable history
		// before its pointer is dropped, so no settled registration is lost.
		if err := oldWatchMgr.RetryTerminalSaves(); err != nil {
			cleanupErr = errors.Join(cleanupErr, err)
		}
	}
	// Bind the replacement watch manager to the projection only after the old
	// one has been joined and reconciled. The replacement mints its own epoch,
	// so a reused numeric registration ID is never mistaken for one of the old
	// conversation's: those results stay history under their own epoch.
	if wc := rt.currentWork(); wc != nil {
		wc.rebindWatchManager(rt.WatchManager)
	}
	if oldDesktopCloser != nil {
		oldDesktopCloser()
	}
	// The retry belongs to the live generation now: the rebuild above made its
	// own enrollment attempt, and this is the registry and manager its turns
	// read. willRetry() is false when that attempt connected (or reached a
	// decision), so this arms nothing then.
	rt.startStudioAttach(rt.marshalStudio, newMCP, newReg, rt.State)
	// The server set may have changed: re-point the LSP handle (the pool
	// keeps the running manager when it did not), and give the host the new
	// config for its index passes.
	rt.bindLSP(cfg, rt.State.Workspace().ActiveRoot)
	rt.Host.noteConfig(cfg)

	// Update the active route so the status bar reflects the new model
	// immediately, without waiting for the next turn to call resolveRoute.
	// This mirrors the startup wiring in buildAgentRunner, and reuses the
	// runtime's selected auth resolver: this throwaway resolver has its own
	// provider cache but must not reach a different credential backend. The
	// runtime's own resolver (whose engine and store caches survive the
	// reload) is deliberately untouched here — rebuilds never clear it.
	resolver := newRoutedProviderResolver(cfg, rt.DataDir, rt.AuthResolver).withSessionID(rt.State.SessionID()).withTurnRole(rt.State.TurnRole())
	// A chosen model or effort outranks the session's own route, so an
	// unrelated settings change does not show the default again.
	choice := rt.State.RouteChoice()
	var route routing.Route
	var rp provider.Provider
	var rErr error
	switch {
	case choice.Model != "":
		route, rp, rErr = resolver.ResolveTurnModel(choice.Model, choice.Thinking, routing.RoleImplementer)
	case choice.Thinking != "":
		var base routing.Route
		base, rp, rErr = resolver.Resolve("edit")
		if rErr == nil {
			route, rp, rErr = resolver.ResolveTurnModel(base.Preset.Ref(), choice.Thinking, routing.RoleImplementer)
		}
	default:
		route, rp, rErr = resolver.Resolve("edit")
	}
	if rErr == nil {
		rt.State.SetActiveRoute(session.RouteInfo{
			Role:             route.Role,
			Preset:           route.Preset.Ref(),
			Provider:         route.Preset.Provider,
			Model:            route.Preset.Model,
			LocalOnly:        route.Preset.LocalOnly,
			Thinking:         route.Preset.Thinking,
			ReasoningCapable: rp != nil && rp.Capabilities(ctx).Reasoning,
			Active:           true,
		})
	}

	return cleanupErr
}

// loadFileIndexPaths fetches the repo's known file paths for the
// completion popup. Returns nil on any error (no DB, no rows, query
// failure) so callers can treat absence as "skip the eager seed".
// resolveEmbedderFromConfig constructs an embedding.Embedder from the
// routing config, or returns nil when no embedding preset is configured.
// This mirrors the native tool set's resolveEmbedder closure.
func resolveEmbedderFromConfig(cfg config.Config) embedding.Embedder {
	router := routing.NewStaticRouter(cfg.RoutingConfig())
	route, err := router.ResolveEmbedding()
	if err != nil {
		return nil
	}
	pc, ok := cfg.Providers[route.Preset.Provider]
	if !ok {
		return nil
	}
	e, err := embedding.NewFromConfig(route.Preset.Provider, pc, route.Preset.Model)
	if err != nil {
		return nil
	}
	return e
}

func loadFileIndexPaths(database *db.DB, projectID int64) ([]string, error) {
	if database == nil || projectID == 0 {
		return nil, fmt.Errorf("no database or project id")
	}
	index, err := database.GetFileIndex(projectID, 0)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(index))
	for _, f := range index {
		paths = append(paths, f.Path)
	}
	return paths, nil
}

func newDesktopBackend(cfg config.DesktopConfig) (browser.BrowserBackend, error) {
	timeout := cfg.DefaultTimeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	switch cfg.Mode {
	case "attach":
		return browser.NewAttachBackend(cfg.CDPURL, timeout)
	case "standalone", "":
		return browser.NewStandaloneBackend(cfg.Headless, timeout)
	default:
		return nil, fmt.Errorf("unknown desktop mode %q", cfg.Mode)
	}
}

// ── LSP helpers ────────────────────────────────────────────────────────

// lspEnabled returns true when the LSP config is not explicitly disabled.
func lspEnabled(cfg config.LSPConfig) bool {
	return cfg.Enabled == nil || *cfg.Enabled
}

// toServerSpecs converts the config's LSPServerConfig map to the lsp.ServerSpec
// map used by DetectServers.
func toServerSpecs(cfgServers map[string]config.LSPServerConfig) map[string]lsp.ServerSpec {
	out := make(map[string]lsp.ServerSpec, len(cfgServers))
	for lang, s := range cfgServers {
		out[lang] = lsp.ServerSpec{Command: s.Command, Args: s.Args}
	}
	return out
}

// disabledLangs returns the set of languages that are explicitly disabled in
// the LSP server config.
func disabledLangs(cfgServers map[string]config.LSPServerConfig) map[string]bool {
	out := make(map[string]bool, len(cfgServers))
	for lang, s := range cfgServers {
		if s.Disabled {
			out[lang] = true
		}
	}
	return out
}

// workerActorSeq mints the per-registry actor identities pipeline workers
// write under. IDs only need to be unique within the process/conversation,
// because the write ledger they name is session-scoped.
var workerActorSeq atomic.Int64

// newWorkerActorID returns a fresh actor ID for a pipeline worker registry,
// unique for the life of the process.
func newWorkerActorID(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, workerActorSeq.Add(1))
}
