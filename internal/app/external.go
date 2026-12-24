package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"marshal/internal/acpwire"
	"marshal/internal/agent"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/credentials"
	"marshal/internal/db"
	"marshal/internal/extagent"
	"marshal/internal/tools/registry"
	"marshal/internal/toolserver"
	"marshal/internal/trust"
)

// ErrInvalidExternalAgent is wrapped by StartRuntime when the named agent is
// not configured or not usable.
var ErrInvalidExternalAgent = errors.New("invalid external agent")

// WithExternalAgent runs the new session's turns on the named external agent.
//
// The agent must be configured as [external_agents.<name>] in the user config,
// and the project must be trusted or allowed with `marshal agents allow`. It
// binds a new session only: a resumed session keeps the agent it was created
// with, so its history can be read even when that agent has since been
// removed.
func WithExternalAgent(name string) Option {
	return func(opts *options) {
		opts.externalAgent = name
	}
}

// WithExternalAgentOptions stores the first choices of a new session's agent
// options: option id to value, kept with the session's binding. It applies
// only when the session starts on an external agent.
func WithExternalAgentOptions(chosen map[string]string) Option {
	copied := make(map[string]string, len(chosen))
	for k, v := range chosen {
		copied[k] = v
	}
	return func(opts *options) {
		opts.externalAgentOptions = copied
	}
}

// WithExternalAgentProject names the project a new session on an external
// agent works for. The agent may run in the session's checkout when it may run
// in that project. It is stored with the session, so a resume keeps it. The
// permission covers only the factory checkout the bridge recorded for that
// project; any other directory claiming the project is refused.
func WithExternalAgentProject(root string) Option {
	return func(opts *options) {
		opts.externalAgentProject = root
	}
}

// externalProjectAllowed reports whether external agents may run in root: it is
// on the allow-list or permanently trusted.
func (rt *Runtime) externalProjectAllowed(root string) (bool, error) {
	allowed, err := trust.NewAgentProjects(rt.DataDir).Allowed(root)
	if err != nil {
		return false, err
	}
	if allowed {
		return true, nil
	}
	store := trust.NewStore(config.DataDir(rt.HomeDir))
	decision, _, err := trust.Evaluate(store, root)
	if err != nil {
		return false, err
	}
	return decision == trust.DecisionTrustPermanent, nil
}

// agentProjectNote is the bridge's record of which project it cut a factory
// worker's checkout for, written beside the checkout. The format is the
// bridge's (web/bridge/agent_project.go).
type agentProjectNote struct {
	Checkout string `json:"checkout"`
	Project  string `json:"project"`
}

// externalCheckoutBelongsTo reports whether checkout is the factory worker
// checkout the bridge recorded as working for project. A worker works in a
// checkout under the daemon's state directory, which nobody trusts or allows by
// name (D5); the bridge pairs it with the project it was cut for, and the
// permission is that project's. A session cannot borrow a project's permission
// for a directory the bridge did not cut for it: an arbitrary ACP client naming
// a trusted project for some other untrusted directory is refused instead.
func (rt *Runtime) externalCheckoutBelongsTo(checkout, project string) bool {
	checkout = filepath.Clean(checkout)
	project = filepath.Clean(project)
	work := filepath.Join(config.DaemonDir(rt.HomeDir), "state", "work")
	if filepath.Dir(checkout) != work {
		return false
	}
	body, err := os.ReadFile(checkout + ".project")
	if err != nil {
		return false
	}
	var note agentProjectNote
	if err := json.Unmarshal(body, &note); err != nil {
		return false
	}
	return filepath.Clean(note.Checkout) == checkout && filepath.Clean(note.Project) == project
}

// WithExternalAgentDial replaces the process an external agent is started
// with. It is the seam for a scripted agent, like WithProgramRunner: a test
// hands over an agent that answers over a pipe rather than one started as a
// program.
func WithExternalAgentDial(dial extagent.Dial) Option {
	return func(opts *options) {
		opts.externalDial = dial
	}
}

// ExternalAgentOptions reports the options the session's external agent
// offers, each with the person's choice as its current value. A session on
// Marshal's own agent, or one without an engine yet, answers an empty list.
func (rt *Runtime) ExternalAgentOptions() []acpwire.AgentOption {
	rt.mu.Lock()
	engine := rt.External
	rt.mu.Unlock()
	if engine == nil {
		return []acpwire.AgentOption{}
	}
	options := engine.Options()
	if options == nil {
		options = []acpwire.AgentOption{}
	}
	return options
}

// SetExternalAgentOption records a choice of one of the session's external
// agent's options, which the next prompt applies.
func (rt *Runtime) SetExternalAgentOption(id, value string) ([]acpwire.AgentOption, error) {
	rt.mu.Lock()
	engine := rt.External
	rt.mu.Unlock()
	if engine == nil {
		return nil, &session.OptionRefusal{Message: "This session does not run on an external agent."}
	}
	return engine.SetOption(id, value)
}

// ExternalAgent names the agent the runtime's current session runs on; "" is
// Marshal's own.
func (rt *Runtime) ExternalAgent() string {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.externalAgent
}

// externalAgentTitle is how a list names the agent the session runs on: its
// configured label, or its name when it has none. An agent that has since been
// removed is still named by the name the binding holds.
func (rt *Runtime) externalAgentTitle() string {
	rt.mu.Lock()
	name := rt.externalAgent
	cfg := rt.Config
	rt.mu.Unlock()
	if name == "" {
		return ""
	}
	if agent, err := cfg.ExternalAgent(name); err == nil {
		return agent.Title(name)
	}
	return name
}

// newExternalEngine builds the engine that runs one session's turns on the
// named agent. rt.Config is read under rt.mu at each turn, and the allow-list
// at each turn, so a reload and an `marshal agents allow` are both seen without
// a restart.
func (rt *Runtime) newExternalEngine(name string, state *session.State, database *db.DB, projectID int64, sessionID string, runner *agent.Runner) *extagent.Engine {
	var snapshot func(context.Context)
	if runner != nil {
		snapshot = runner.CaptureTurnStart
	}
	dial := rt.externalDial
	if dial == nil {
		dial = extagent.StartProcess
	}
	secrets := rt.agentSecrets()
	var allowed func() (bool, error)
	if rt.conversation == conversationThread {
		projects := planningProjects(rt.additionalDirs)
		roots := make([]string, 0, len(projects))
		for _, project := range projects {
			roots = append(roots, project.Root)
		}
		// A thread asks about each of its projects' roots instead of its
		// working folder: every one must be trusted or allowed.
		allowed = func() (bool, error) {
			return rt.threadAllowed(name, roots)
		}
	} else {
		// A trusted project needs no permission (D5); anything else must be on
		// the allow-list, and the answer is read fresh at each turn because
		// `marshal agents allow` is a separate process. A session that works
		// for a project it is a checkout of asks about that project instead.
		allowed = func() (bool, error) {
			if state.Trusted() {
				return true, nil
			}
			onList, err := trust.NewAgentProjects(rt.DataDir).Allowed(rt.WorkingDir)
			if err != nil {
				return false, err
			}
			if onList {
				return true, nil
			}
			rt.mu.Lock()
			project := rt.externalAgentProject
			rt.mu.Unlock()
			if project == "" {
				return false, nil
			}
			permitted, err := rt.externalProjectAllowed(project)
			if err != nil {
				return false, err
			}
			if !permitted {
				return false, threadProjectDenied{title: rt.externalAgentTitle(), root: project}
			}
			// The project's permission covers the checkout the bridge cut for
			// it, and only that checkout: a session naming a project it is not
			// the checkout of is not allowed to run the agent anywhere.
			if !rt.externalCheckoutBelongsTo(rt.WorkingDir, project) {
				return false, nil
			}
			return true, nil
		}
	}
	deps := extagent.Deps{
		Name:  name,
		State: state,
		Resolve: func() (config.ExternalAgentConfig, error) {
			rt.mu.Lock()
			cfg := rt.Config
			rt.mu.Unlock()
			return cfg.ExternalAgent(name)
		},
		Store:  externalStore{database: database, sessionID: sessionID},
		Dial:   dial,
		Logger: rt.Logger,
		// A secret is read when a process is started, from the store the user
		// chose, and reaches nothing but that process's environment.
		Secrets: func(names []string) ([]string, error) {
			return secrets.Values(name, names)
		},
		Allowed:  allowed,
		Snapshot: snapshot,
		Seen:     extagent.NewSeenOptions(filepath.Join(rt.DataDir, "agent-options.json")),
		Report:   externalUsageRecorder(database, projectID, sessionID, name, rt.Logger),
	}
	if rt.conversation == conversationThread {
		// A thread's session always carries limits. A tool server that could not
		// start leaves an engine that refuses its turns with the reason rather
		// than one that runs without limits.
		limits, srv, limitErr := rt.threadLimits(planningProjects(rt.additionalDirs))
		deps.Limits = limits
		switch {
		case limitErr != nil:
			deps.Dial = extagent.FailingDial(limitErr)
		case srv == nil:
			deps.Dial = extagent.FailingDial(errors.New(rt.threadServerFailure()))
		default:
			// Arm the wait before the process opens its session: the agent
			// lists the tools while the session is being made.
			deps.Dial = extagent.BeforeDial(deps.Dial, srv.Expect)
		}
	} else if tools := rt.externalTools; tools != nil {
		// An ordinary session keeps its agent's own tools and is given
		// Marshal's server beside them. The server is never nil: one that
		// could not start still takes the name.
		deps.Server = tools.server()
		// Arm the wait before the process opens its session: the agent lists
		// the tools while the session is being made.
		deps.Dial = extagent.BeforeDial(deps.Dial, tools.expect)
	}
	return extagent.New(deps)
}

// externalUsageRecorder returns the reporter that stores each turn's usage in
// the turn_metrics ledger, charged to the session's project and the factory
// step the turn ran for. The cost is left unpriced, and a failure is logged
// and swallowed: telemetry must never break a turn. With no database there is
// no reporter.
func externalUsageRecorder(database *db.DB, projectID int64, sessionID, agent string, logger *slog.Logger) func(extagent.TurnReport) {
	if database == nil {
		return nil
	}
	provider := "agent:" + agent
	return func(r extagent.TurnReport) {
		gaps := 0
		if !r.Known {
			gaps = 1
		}
		_, err := database.InsertTurnMetrics(db.TurnMetricsRow{
			ProjectID:              projectID,
			SessionID:              sessionID,
			StartedAt:              r.StartedAt,
			DurationMs:             r.Duration.Milliseconds(),
			Provider:               provider,
			Model:                  r.Model,
			Outcome:                r.Outcome,
			PromptTokens:           r.PromptTokens,
			CompletionTokens:       r.CompletionTokens,
			CacheReadTokens:        r.CacheReadTokens,
			CacheWriteTokens:       r.CacheWriteTokens,
			DriverItemID:           r.Driver.ItemID,
			DriverApprovalRevision: r.Driver.ApprovalRevision,
			DriverEffectID:         r.Driver.EffectID,
			DriverPhase:            r.Driver.Phase,
			UsageGaps:              gaps,
		})
		if err != nil && logger != nil {
			logger.Warn("failed to persist turn metrics", "error", err)
		}
	}
}

// startThreadToolServer starts the one MCP tool server a thread's external
// agent reaches Marshal's tools over, over the runtime's current registry. It
// fails closed: an error is kept so the engine refuses turns with the reason.
func (rt *Runtime) startThreadToolServer() {
	dir, err := os.MkdirTemp("", "marshal-thread-")
	if err != nil {
		rt.toolServerErr = fmt.Errorf("Marshal's thread tools could not start: %v", err)
		return
	}
	path := filepath.Join(dir, "tools.sock")
	srv, err := toolserver.Listen(path, func() *registry.Registry {
		rt.mu.Lock()
		reg := rt.ToolRegistry
		rt.mu.Unlock()
		return reg
	}, rt.Logger)
	if err != nil {
		_ = os.RemoveAll(dir)
		rt.toolServerErr = fmt.Errorf("Marshal's thread tools could not start: %v", err)
		return
	}
	rt.toolServer = srv
	rt.toolServerDir = dir
}

// threadServerFailure is why the thread tool server is not running.
func (rt *Runtime) threadServerFailure() string {
	if rt.toolServerErr != nil {
		return rt.toolServerErr.Error()
	}
	return "Marshal's thread tools are not running."
}

// threadLimits is what a thread's external agent session is held to: the
// planning role's instructions, and the running marshal binary relaying stdio
// to the thread's tool socket.
func (rt *Runtime) threadLimits(projects []PlanningProject) (*extagent.Limits, *toolserver.Server, error) {
	instructions := planningPrompt(projects)
	executable, exeErr := os.Executable()
	if exeErr != nil {
		// The one MCP server the limited agent is given must be the running
		// binary, never a PATH guess; fail closed instead.
		return &extagent.Limits{Instructions: instructions}, nil, fmt.Errorf("Marshal's thread tools could not start: %v", exeErr)
	}
	args := []string{"mcp"}
	if rt.toolServer != nil {
		args = append(args, "--thread-socket", rt.toolServer.Path())
	}
	limits := &extagent.Limits{
		Instructions: instructions,
		Command:      executable,
		Args:         args,
	}
	if rt.toolServer == nil {
		reason := rt.threadServerFailure()
		limits.Connected = func(context.Context) error { return errors.New(reason) }
		return limits, nil, nil
	}
	srv := rt.toolServer
	limits.Connected = srv.Connected
	return limits, srv, nil
}

// threadProjectDenied is a thread's project that external agents may not run
// in: the refusal names it, rather than the working folder.
type threadProjectDenied struct{ title, root string }

func (e threadProjectDenied) Error() string { return e.RefusalMessage() }
func (e threadProjectDenied) RefusalMessage() string {
	return fmt.Sprintf("%s may not run in %s yet. Allow it with: marshal agents allow %s", e.title, e.root, e.root)
}

// threadAllowed answers whether external agents may run in every one of a
// thread's projects: each must be trusted or on the allow-list. With several
// projects the refusal names the first one that is not.
func (rt *Runtime) threadAllowed(name string, roots []string) (bool, error) {
	projects := trust.NewAgentProjects(rt.DataDir)
	store := trust.NewStore(config.DataDir(rt.HomeDir))
	rt.mu.Lock()
	cfg := rt.Config
	state := rt.State
	workingDir := rt.WorkingDir
	rt.mu.Unlock()
	title := name
	if agent, err := cfg.ExternalAgent(name); err == nil {
		title = agent.Title(name)
	}
	if len(roots) == 0 {
		// A thread with no registered project still runs in a folder: fail
		// closed unless that folder is trusted or allowed, as an ordinary
		// session does.
		roots = []string{workingDir}
	}
	for _, root := range roots {
		allowed, err := projects.Allowed(root)
		if err != nil {
			return false, err
		}
		if allowed {
			continue
		}
		if state != nil && state.Trusted() && filepath.Clean(root) == filepath.Clean(workingDir) {
			continue
		}
		decision, _, err := trust.Evaluate(store, root)
		if err != nil {
			return false, err
		}
		if decision == trust.DecisionTrustPermanent || decision == trust.DecisionTrustSession {
			continue
		}
		return false, threadProjectDenied{title: title, root: root}
	}
	return true, nil
}

// agentSecrets is where this runtime keeps agents' keys: the injected
// resolver's store, never credentials.New, so a test that injects a resolver
// cannot reach a real keychain — or the file, when the user chose it.
//
// The choice is read when the store is first needed, not here: an engine is
// built while the runtime's lock is held (a new session swaps one in), so
// nothing on this path may take it.
func (rt *Runtime) agentSecrets() *extagent.Secrets {
	return extagent.NewSecrets(func() (credentials.Store, error) {
		rt.mu.Lock()
		keys := rt.Config.Credentials.AgentKeys
		rt.mu.Unlock()
		if keys == config.AgentKeysFile {
			return extagent.FileStore(filepath.Join(rt.DataDir, "agent-keys.json")), nil
		}
		return rt.AuthResolver.OpenStore("marshal")
	})
}

// externalStore is one session's external-agent binding in the runtime's
// database.
type externalStore struct {
	database  *db.DB
	sessionID string
}

// Load reads the session's binding; ok is false when it has none.
func (s externalStore) Load() (db.ExternalAgentSession, bool, error) {
	if s.database == nil {
		return db.ExternalAgentSession{}, false, nil
	}
	return s.database.LoadExternalAgentSession(s.sessionID)
}

// Save writes it.
func (s externalStore) Save(binding db.ExternalAgentSession) error {
	if s.database == nil {
		return fmt.Errorf("external agent: no database")
	}
	return s.database.SaveExternalAgentSession(s.sessionID, binding)
}

// LoadOptions reads the session's chosen agent options; a session with none
// answers an empty map.
func (s externalStore) LoadOptions() (map[string]string, error) {
	if s.database == nil {
		return map[string]string{}, nil
	}
	return s.database.LoadExternalAgentOptions(s.sessionID)
}

// SaveOptions writes them.
func (s externalStore) SaveOptions(options map[string]string) error {
	if s.database == nil {
		return fmt.Errorf("external agent: no database")
	}
	return s.database.SaveExternalAgentOptions(s.sessionID, options)
}

// newExternalBinding is the binding a fresh session starts with: the agent it
// runs on, and no session of that agent's yet.
func newExternalBinding(agent string) db.ExternalAgentSession {
	return db.ExternalAgentSession{Agent: agent}
}
