package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"marshal/internal/acpwire"
	"marshal/internal/agent"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/credentials"
	"marshal/internal/db"
	"marshal/internal/extagent"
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
func (rt *Runtime) newExternalEngine(name string, state *session.State, database *db.DB, sessionID string, runner *agent.Runner) *extagent.Engine {
	var snapshot func(context.Context)
	if runner != nil {
		snapshot = runner.CaptureTurnStart
	}
	dial := rt.externalDial
	if dial == nil {
		dial = extagent.StartProcess
	}
	secrets := rt.agentSecrets()
	return extagent.New(extagent.Deps{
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
		// A trusted project needs no permission (D5); anything else must be on
		// the allow-list, and the answer is read fresh at each turn because
		// `marshal agents allow` is a separate process.
		Allowed: func() (bool, error) {
			if state.Trusted() {
				return true, nil
			}
			return trust.NewAgentProjects(rt.DataDir).Allowed(rt.WorkingDir)
		},
		Snapshot: snapshot,
		Seen:     extagent.NewSeenOptions(filepath.Join(rt.DataDir, "agent-options.json")),
	})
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
