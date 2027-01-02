package acp

// This file serves the six config/* methods of external agents (plan 2,
// task 4): a client lists them, writes them, sets an account, tests one,
// allows a project and sets a key. A terminal uses `marshal agents`; the
// Studio reaches these through its bridge. host.go registers every one of
// them for a marshal client, and answers the lifecycle refusal on a viewer
// connection: a browser's session screen is not where the machine's agents
// are configured.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/agentregistry"
	"marshal/internal/app/config"
	"marshal/internal/credentials"
	"marshal/internal/extagent"
	"marshal/internal/trust"
)

// externalAgentHandler is one of this file's five methods, as host.go
// registers it.
type externalAgentHandler struct {
	method  string
	handler Handler
}

// externalAgentHandlers pairs each method with m's handler, in the order they
// are registered. The list a test reads is the list the server serves.
func (m *ConfigManager) externalAgentHandlers() []externalAgentHandler {
	return []externalAgentHandler{
		{"config/external_agents", m.ExternalAgents},
		{"config/set_external_agents", m.SetExternalAgents},
		{"config/set_external_agent_account", m.SetExternalAgentAccount},
		{"config/probe_external_agent", m.ProbeExternalAgent},
		{"config/allow_external_agents", m.AllowExternalAgents},
		{"config/set_external_agent_secret", m.SetExternalAgentSecret},
	}
}

// registerExternalAgents registers the six methods on srv. A viewer
// connection answers the lifecycle refusal instead: a terminal uses
// `marshal agents`, and a viewer is a browser's session screen, which is not
// where the machine's agents are configured (task 4, step 8).
func (m *ConfigManager) registerExternalAgents(srv *Server, viewer bool) {
	refuse := func(context.Context, json.RawMessage) (any, error) {
		return nil, viewerLifecycleRefusal()
	}
	for _, entry := range m.externalAgentHandlers() {
		if viewer {
			srv.Handle(entry.method, refuse)
			continue
		}
		srv.Handle(entry.method, entry.handler)
	}
}

// externalAgentProbeTimeout bounds one test of an agent: 60 seconds, the same
// bound the bridge's route gives it (plan 2, task 6).
const externalAgentProbeTimeout = 60 * time.Second

// externalAgentsResult is config/external_agents' answer.
type externalAgentsResult struct {
	Agents   map[string]externalAgentView `json:"agents"`
	Detected []detectedAgentView          `json:"detected"`
	Projects []string                     `json:"projects"`          // D5's permissions
	Allowed  bool                         `json:"allowed,omitempty"` // root's, when it was given
	KeyStore string                       `json:"keyStore"`          // keychain, or file
}

// externalAgentView is one configured agent as a client sees it. Env is never
// part of it: EnvNames carries the names, and never a value.
type externalAgentView struct {
	Label      string   `json:"label,omitempty"`
	Command    string   `json:"command"`
	Args       []string `json:"args,omitempty"`
	EnvPass    []string `json:"envPass,omitempty"`
	EnvNames   []string `json:"envNames,omitempty"` // names only, sorted
	Secrets    []string `json:"secrets,omitempty"`  // names only, sorted
	Keys       []string `json:"keys,omitempty"`     // the catalog's, for this command
	OwnSignIn  bool     `json:"ownSignIn,omitempty"`
	Program    string   `json:"program,omitempty"`
	ProgramEnv string   `json:"programEnv,omitempty"`
	AskMode    string   `json:"askMode,omitempty"`
	ActMode    string   `json:"actMode,omitempty"`
	Title      string   `json:"title"`
	SignIn     string   `json:"signIn,omitempty"`
	Problem    string   `json:"problem,omitempty"` // why a turn would be refused now
	// Options are what the agent last offered (O6), remembered from its last
	// session or test.
	Options []acpwire.AgentOption `json:"options,omitempty"`
	// Version and Changed are an installed agent's: the version Marshal put
	// there, and whether its program is no longer the one it unpacked (plan 3,
	// task 6).
	Version string `json:"version,omitempty"`
	Changed bool   `json:"changed,omitempty"`
	// Plans says this agent can run a thread, and PlansProblem is why not.
	Plans        bool   `json:"plans"`
	PlansProblem string `json:"plansProblem,omitempty"`
	// AccountOf is the agent this entry is another account of. Such an entry
	// is listed as "<agent>@<account>" and is not edited as an agent.
	AccountOf string `json:"accountOf,omitempty"`
	// Person is the login of the person whose sign-in it is, when known.
	Person string `json:"person,omitempty"`
	// OwnerOnly says only Person may send messages on this sign-in.
	OwnerOnly bool `json:"ownerOnly,omitempty"`
	// Personal says only its owner should use it, by its maker's terms.
	Personal bool `json:"personal,omitempty"`
}

// detectedAgentView is one known agent as this machine has it.
type detectedAgentView struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Command    string   `json:"command"`
	Args       []string `json:"args,omitempty"`
	Program    string   `json:"program,omitempty"`
	ProgramEnv string   `json:"programEnv,omitempty"`
	AskMode    string   `json:"askMode,omitempty"`
	ActMode    string   `json:"actMode,omitempty"`
	SignIn     string   `json:"signIn,omitempty"`
	Keys       []string `json:"keys,omitempty"`
	OwnSignIn  bool     `json:"ownSignIn,omitempty"`
	Docs       string   `json:"docs,omitempty"`
	// Personal says only its owner should use it, by its maker's terms.
	Personal  bool     `json:"personal,omitempty"`
	Installed bool     `json:"installed"`
	Missing   []string `json:"missing,omitempty"` // the programs that are not
}

// externalAgentWrite is one agent as config/set_external_agents and
// config/probe_external_agent take it: the fields a client may set. Env and
// Secrets are not among them — a value never crosses the seam, and a secret is
// set through its own method.
type externalAgentWrite struct {
	Label      string   `json:"label"`
	Command    string   `json:"command"`
	Args       []string `json:"args"`
	EnvPass    []string `json:"envPass"`
	Program    string   `json:"program"`
	ProgramEnv string   `json:"programEnv"`
	AskMode    string   `json:"askMode"`
	ActMode    string   `json:"actMode"`
}

// externalAgentWriteKeys are the keys config/set_external_agents refuses: the
// read-only facts of a view, and the two fields only their own methods write.
var externalAgentWriteKeys = []string{"env", "secrets", "title", "envNames", "keys", "ownSignIn", "signIn", "problem", "version", "changed", "options", "plans", "plansProblem", "personal"}

// externalAgentToWrite is one configured entry as a write.
func externalAgentToWrite(a config.ExternalAgentConfig) externalAgentWrite {
	return externalAgentWrite{
		Label: a.Label, Command: a.Command, Args: a.Args, EnvPass: a.EnvPass,
		Program: a.Program, ProgramEnv: a.ProgramEnv, AskMode: a.AskMode, ActMode: a.ActMode,
	}
}

// applyTo overlays w onto a, keeping everything the write does not model: the
// entry's Env and its secret names.
func (w externalAgentWrite) applyTo(a config.ExternalAgentConfig) config.ExternalAgentConfig {
	a.Label, a.Command, a.Args, a.EnvPass = w.Label, w.Command, w.Args, w.EnvPass
	a.Program, a.ProgramEnv, a.AskMode, a.ActMode = w.Program, w.ProgramEnv, w.AskMode, w.ActMode
	return a
}

// agentProbeMode is one mode a test found, as the agent names it.
type agentProbeMode struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// agentProbeAnswer is config/probe_external_agent's answer. Its fields and
// JSON names are contract.AgentProbe's (plan 2, task 6), declared here because
// internal/acp is on the agent side of ACP and does not import web/; the
// contract mirrors this type.
type agentProbeAnswer struct {
	Name        string           `json:"name,omitempty"`
	Version     string           `json:"version,omitempty"`
	ProgramPath string           `json:"programPath,omitempty"`
	LoadSession bool             `json:"loadSession"`
	Modes       []agentProbeMode `json:"modes"`
	NeedsSignIn bool             `json:"needsSignIn"`
	MissingEnv  []string         `json:"missingEnv,omitempty"`
	Error       string           `json:"error,omitempty"`
}

// agentProbe maps a test's result onto its answer. Modes is always a list, so
// a client can draw "no modes" without special-casing null.
func agentProbe(result extagent.ProbeResult) agentProbeAnswer {
	answer := agentProbeAnswer{
		Name: result.Name, Version: result.Version, ProgramPath: result.ProgramPath,
		LoadSession: result.LoadSession, NeedsSignIn: result.NeedsSignIn,
		MissingEnv: result.MissingEnv, Error: result.Error,
		Modes: make([]agentProbeMode, 0, len(result.Modes)),
	}
	for _, mode := range result.Modes {
		answer.Modes = append(answer.Modes, agentProbeMode{ID: mode.ID, Name: mode.Name})
	}
	return answer
}

// agentSecretStore is the key store the external-agent methods write through.
// *extagent.Secrets is the production one; a test injects a fake so no
// keychain is ever opened.
type agentSecretStore interface {
	Values(agent string, names []string) ([]string, error)
	Set(agent, name, value string) error
	Delete(agent, name string) error
}

// agentDeps is what the methods of this file reach for the machine outside the
// config file. Each is injectable the way ConfigManager.load is, so a test
// replaces it with a fixture instead of touching a keychain, a PATH or a
// program.
type agentDeps struct {
	secrets agentSecretStore
	detect  func() []extagent.Detected
	// probeAgent starts an agent and reports what it found. secrets are the
	// NAME=value entries its stored keys supply.
	probeAgent func(ctx context.Context, name string, cfg config.ExternalAgentConfig, secrets []string) (extagent.ProbeResult, error)
	projects   *trust.AgentProjects
	// probeMu shows one test at a time: a second answers that another is
	// running.
	probeMu sync.Mutex

	// The ACP registry (plan 3): what it lists, where an installed version
	// lives, and this machine's platform names. Each is injectable so no test
	// reaches the network or unpacks an archive.
	registry  agentRegistryClient
	installer agentRegistryInstaller
	platforms func() []string
	// agentsDir is <data dir>/agents, where the cache and the installs live.
	agentsDir string
	// seen remembers the options each configured agent last offered (O6).
	seen *extagent.SeenOptions
	// installs is the install this process is running, or the last one it
	// ran.
	installs agentInstalls
}

// agentRegistryClient is the part of *agentregistry.Client the methods use: the
// cache, and one fetch a person asked for.
type agentRegistryClient interface {
	Cached() (agentregistry.Registry, bool, error)
	Fetch(ctx context.Context) (agentregistry.Registry, error)
}

// agentRegistryInstaller is the part of *agentregistry.Installer the methods
// use: one install, and what became of the versions under its directory.
type agentRegistryInstaller interface {
	Install(ctx context.Context, req agentregistry.Request, t agentregistry.Target, progress func(agentregistry.Progress)) (agentregistry.Record, string, error)
	Installed(command string) (agentregistry.Record, string, bool)
	Versions(id string) ([]agentregistry.Record, error)
	Changed(rec agentregistry.Record) (bool, error)
	Remove(id, version string) error
	Prune(id, keep string) error
}

// newAgentDeps wires the production answer to each dependency: the key store
// the user chose (the keychain, or the private file), this machine's PATH, a
// real start in a temporary directory, and the allow-list beside the trust
// store in this machine's data directory.
func newAgentDeps(home string, load func() (config.Config, error)) agentDeps {
	// The registry's cache and the installed versions share one directory:
	// <data dir>/agents, with the cache beside <id>/<version>/.
	agentsDir := filepath.Join(config.DataDir(home), "agents")
	return agentDeps{
		secrets: extagent.NewSecrets(func() (credentials.Store, error) {
			cfg, err := load()
			if err == nil && cfg.Credentials.AgentKeys == config.AgentKeysFile {
				return extagent.FileStore(filepath.Join(config.DataDir(home), "agent-keys.json")), nil
			}
			return credentials.New("marshal")
		}),
		detect: func() []extagent.Detected { return extagent.Detect(exec.LookPath) },
		probeAgent: func(ctx context.Context, name string, cfg config.ExternalAgentConfig, secrets []string) (extagent.ProbeResult, error) {
			return extagent.Probe(ctx, name, cfg, secrets, extagent.StartProcess)
		},
		projects:  trust.NewAgentProjects(config.DataDir(home)),
		registry:  agentregistry.NewClient(agentsDir, nil, nil),
		installer: agentregistry.NewInstaller(agentsDir, nil, agentregistry.DefaultLimits(), nil),
		platforms: agentregistry.Platforms,
		agentsDir: agentsDir,
		seen:      extagent.NewSeenOptions(filepath.Join(config.DataDir(home), "agent-options.json")),
	}
}

// ExternalAgents handles config/external_agents with an optional {root}: the
// configured agents by name, the known agents this machine has, D5's
// permissions, and the root's own when it was given.
//
// Nothing is started and no key is read to answer it: a list never asks the
// user for their password.
func (m *ConfigManager) ExternalAgents(ctx context.Context, params json.RawMessage) (any, error) {
	var p struct {
		Root string `json:"root"`
	}
	if err := decodeParams(params, &p, "config/external_agents"); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	cfg, err := m.load()
	if err != nil {
		return nil, serverErrorf("load config: %v", err)
	}
	keyStore := cfg.Credentials.AgentKeys
	if keyStore == "" {
		keyStore = config.AgentKeysKeychain
	}
	res := externalAgentsResult{
		Agents:   make(map[string]externalAgentView, len(cfg.ExternalAgents)),
		Detected: m.detectedAgentViews(cfg),
		Projects: []string{},
		KeyStore: keyStore,
	}
	for name, agent := range cfg.ExternalAgents {
		res.Agents[name] = m.externalAgentView(cfg, name, agent)
		accounts := make([]string, 0, len(agent.Accounts))
		for account := range agent.Accounts {
			accounts = append(accounts, account)
		}
		sort.Strings(accounts)
		for _, account := range accounts {
			full := name + "@" + account
			resolved, err := cfg.ExternalAgent(full)
			view := m.externalAgentView(cfg, full, agent)
			if err == nil {
				view = m.externalAgentView(cfg, full, resolved)
			}
			view.AccountOf = name
			view.Person = agent.Accounts[account].Person
			view.OwnerOnly = agent.Accounts[account].OwnerOnly
			res.Agents[full] = view
		}
	}
	projects, err := m.projects.List()
	if err != nil {
		return nil, serverErrorf("read allowed projects: %v", err)
	}
	if projects != nil {
		res.Projects = projects
	}
	if p.Root != "" {
		if !filepath.IsAbs(p.Root) {
			return nil, invalidParamsError("root must be an absolute path: %s", p.Root)
		}
		allowed, err := m.projectAllowed(p.Root)
		if err != nil {
			return nil, serverErrorf("read the project's permission: %v", err)
		}
		res.Allowed = allowed
	}
	return res, nil
}

// externalAgentView is one configured agent as the list reports it.
func (m *ConfigManager) externalAgentView(cfg config.Config, name string, agent config.ExternalAgentConfig) externalAgentView {
	view := externalAgentView{
		Label: agent.Label, Command: agent.Command, Args: agent.Args, EnvPass: agent.EnvPass,
		EnvNames: sortedAgentEnvNames(agent.Env), Secrets: sortedAgentStrings(agent.Secrets),
		Program: agent.Program, ProgramEnv: agent.ProgramEnv,
		AskMode: agent.AskMode, ActMode: agent.ActMode,
		Title:     agent.Title(name),
		Person:    agent.Person,
		OwnerOnly: agent.OwnerOnly,
	}
	// The catalog fills in what only it knows for a command it names: the keys
	// Marshal may hold, whether the agent signs in with its own program, and
	// the program to run. Anything else is its own command.
	known, knownOK := extagent.CatalogFor(agent.Command)
	if knownOK {
		view.Keys = known.Keys
		view.OwnSignIn = known.OwnSignIn
		view.SignIn = known.SignIn
		view.Personal = known.Personal
	} else {
		view.SignIn = agent.Command
	}
	view.Problem = agentProblem(cfg, name, agent)
	if m.seen != nil {
		view.Options = m.seen.Get(name, agent.Command, agent.Args)
	}
	// An installed agent's version, and whether its program is still the one
	// Marshal unpacked. Everything else was never checked by anyone.
	if rec, changed := m.agentChanged(agent.Command); rec.ID != "" {
		view.Version, view.Changed = rec.Version, changed
	}
	view.Plans, view.PlansProblem = agentPlans(known, knownOK, view.Problem, view.Version)
	return view
}

// agentPlans answers whether an agent can run a thread, and if not, why: the
// problem it already has, a catalog entry whose limits were never proved, or an
// installed version older than the one the limits were proved on.
func agentPlans(known extagent.Known, knownOK bool, problem, version string) (bool, string) {
	if problem != "" {
		return false, problem
	}
	if !knownOK || known.Limits == "" {
		return false, "Marshal has not tested planning with this agent yet."
	}
	if version != "" && !extagent.VersionAtLeast(version, known.LimitsFrom) {
		return false, fmt.Sprintf("Update it: planning needs version %s or later.", known.LimitsFrom)
	}
	return true, ""
}

// agentProblem answers why a turn on this entry would be refused now: the
// resolver's own refusal first, then a command this machine does not have, then
// a program it needs. Nothing is started to find it.
func agentProblem(cfg config.Config, name string, agent config.ExternalAgentConfig) string {
	if _, err := cfg.ExternalAgent(name); err != nil {
		return err.Error()
	}
	if _, err := exec.LookPath(agent.Command); err != nil {
		return fmt.Sprintf("%s was not found: %s", agent.Title(name), agent.Command)
	}
	if _, err := extagent.ResolveProgram(agent, agent.Title(name)); err != nil {
		return err.Error()
	}
	return ""
}

// detectedAgentViews lists the known agents this machine has, leaving out each
// one whose command a configured entry already uses: it is listed as
// configured, not as something to add.
func (m *ConfigManager) detectedAgentViews(cfg config.Config) []detectedAgentView {
	configured := make(map[string]bool, len(cfg.ExternalAgents))
	for _, agent := range cfg.ExternalAgents {
		configured[filepath.Base(agent.Command)] = true
	}
	views := []detectedAgentView{}
	for _, known := range m.detect() {
		if configured[known.Command] {
			continue
		}
		view := detectedAgentView{
			ID: known.ID, Title: known.Title, Command: known.Command, Args: known.Args,
			Program: known.Program, ProgramEnv: known.ProgramEnv,
			AskMode: known.AskMode, ActMode: known.ActMode,
			SignIn: known.SignIn, Keys: known.Keys, OwnSignIn: known.OwnSignIn,
			Docs:      known.Docs,
			Personal:  known.Personal,
			Installed: known.CommandPath != "" && (known.Program == "" || known.ProgramPath != ""),
		}
		if known.CommandPath == "" {
			view.Missing = append(view.Missing, known.Command)
		}
		if known.Program != "" && known.ProgramPath == "" {
			view.Missing = append(view.Missing, known.Program)
		}
		views = append(views, view)
	}
	return views
}

// projectAllowed answers D5's rule for root: the user's permission for this
// project, or a trusted project config.
func (m *ConfigManager) projectAllowed(root string) (bool, error) {
	allowed, err := m.projects.Allowed(root)
	if err != nil || allowed {
		return allowed, err
	}
	decision, _, err := trust.Evaluate(trust.NewStore(config.DataDir(m.home)), root)
	if err != nil {
		return false, err
	}
	return decision == trust.DecisionTrustPermanent || decision == trust.DecisionTrustSession, nil
}

// SetExternalAgents handles config/set_external_agents. A null entry is
// removed, and a present one overwrites only the fields it names. Every entry
// is checked the way a turn would check it before anything is written, so one
// bad entry saves none; a removed entry's keys are deleted after the save.
func (m *ConfigManager) SetExternalAgents(ctx context.Context, params json.RawMessage) (any, error) {
	var p struct {
		Agents map[string]json.RawMessage `json:"agents"`
		// Owners names, for entries this write adds, the person they are
		// limited to with the limit on.
		Owners map[string]string `json:"owners"`
	}
	if err := decodeParams(params, &p, "config/set_external_agents"); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	if p.Agents == nil {
		return nil, invalidParamsError("config/set_external_agents requires agents")
	}
	// An account is listed as its own entry ("claude@sam"), and an older
	// Studio sends back every entry it was given: leave the accounts out.
	for name := range p.Agents {
		if strings.Contains(name, "@") {
			delete(p.Agents, name)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg, err := m.load()
	if err != nil {
		return nil, serverErrorf("load config: %v", err)
	}
	updated, deleted, err := mergeEntries(p.Agents,
		func(name string) (externalAgentWrite, bool) {
			agent, ok := cfg.ExternalAgents[name]
			return externalAgentToWrite(agent), ok
		},
		func() externalAgentWrite { return externalAgentWrite{} },
		externalAgentWriteKeys...)
	if err != nil {
		return nil, err
	}
	next := make(map[string]config.ExternalAgentConfig, len(cfg.ExternalAgents)+len(updated))
	for name, agent := range cfg.ExternalAgents {
		next[name] = agent
	}
	for _, name := range deleted {
		delete(next, name)
	}
	for name, write := range updated {
		next[name] = write.applyTo(next[name])
	}
	// A new entry whose owner is named is limited to that person from the
	// moment it is added; an entry that was not a personal agent and now is
	// (its command became the personal agent's) is limited the same way. An
	// entry already a personal agent keeps its ownership, because its owner
	// may have turned the limit off.
	for name := range updated {
		owner := strings.TrimSpace(p.Owners[name])
		if owner == "" {
			continue
		}
		agent := next[name]
		known, ok := extagent.CatalogFor(agent.Command)
		if !ok || !known.Personal {
			continue
		}
		if existing, existed := cfg.ExternalAgents[name]; existed {
			if was, wasOK := extagent.CatalogFor(existing.Command); wasOK && was.Personal {
				continue
			}
		}
		agent.Person = owner
		agent.OwnerOnly = true
		next[name] = agent
	}
	// An agent that runs from a folder of its own is given its main folder
	// here; a client cannot choose it. One already saved keeps its folder.
	made := map[string]bool{}
	for name, agent := range next {
		if !config.ExternalAgentOwnFolder(agent) || agent.Dir != "" {
			continue
		}
		agent.Dir = config.ExternalAgentAccountPath(m.home, name, config.ExternalAgentMainAccount)
		next[name] = agent
		made[name] = true
	}
	// One bad entry saves none: every entry the write names is checked before
	// the save, against the whole section it would leave behind.
	validate := cfg
	validate.ExternalAgents = next
	names := make([]string, 0, len(updated))
	for name := range updated {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if _, err := validate.ExternalAgent(name); err != nil {
			return nil, invalidParamsError("%v", err)
		}
	}
	for name := range made {
		dir := next[name].Dir
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, serverErrorf("make the agent's folder: %v", err)
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			return nil, serverErrorf("make the agent's folder private: %v", err)
		}
	}
	if err := config.SaveUserConfigExternalAgents(m.path(), next); err != nil {
		return nil, invalidParamsError("save external agents: %v", err)
	}
	m.reportWrite()
	// A removed entry's keys go after the save: the config no longer names
	// them, so nothing can use them. One that cannot be deleted is logged by
	// name, never by value.
	for _, name := range deleted {
		for _, variable := range cfg.ExternalAgents[name].Secrets {
			if err := m.secrets.Delete(name, variable); err != nil {
				slog.Warn("acp: an external agent's secret could not be deleted",
					"agent", name, "variable", variable, "error", err)
			}
		}
	}
	// What Marshal installed for a removed entry goes after the save too,
	// unless another entry's command is in one of those versions. A running
	// process keeps the files it has open either way.
	for _, name := range deleted {
		m.removeInstall(cfg.ExternalAgents[name].Command, next)
		if m.seen != nil {
			if err := m.seen.Remove(name); err != nil {
				slog.Warn("acp: an external agent's remembered options could not be removed", "agent", name, "error", err)
			}
		}
	}
	return map[string]any{}, nil
}

// SetExternalAgentAccount handles config/set_external_agent_account: one
// account of an agent, added or changed, or removed with remove. A new
// account's folder is made private; removing one keeps the folder because it
// holds a person's sign-in and conversations.
func (m *ConfigManager) SetExternalAgentAccount(ctx context.Context, params json.RawMessage) (any, error) {
	var p struct {
		Name      string  `json:"name"`
		Account   string  `json:"account"`
		Label     *string `json:"label"`
		Person    *string `json:"person"`
		OwnerOnly *bool   `json:"ownerOnly"`
		Remove    bool    `json:"remove"`
	}
	if err := decodeParams(params, &p, "config/set_external_agent_account"); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	if p.Name == "" {
		return nil, invalidParamsError("config/set_external_agent_account requires name")
	}
	if p.Account == "" {
		if p.Label != nil || p.Remove {
			return nil, invalidParamsError("the agent's own sign-in has no label and cannot be removed")
		}
	} else if !config.ValidExternalAgentName(p.Account) {
		return nil, invalidParamsError("account name %q must be lower-case letters, digits and dashes", p.Account)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg, err := m.load()
	if err != nil {
		return nil, serverErrorf("load config: %v", err)
	}
	if _, ok := cfg.ExternalAgents[p.Name]; !ok {
		if strings.Contains(p.Name, "@") {
			return nil, invalidParamsError("external agent %q names an account; address the agent itself for its own sign-in", p.Name)
		}
		return nil, invalidParamsError("external agent %q is not configured", p.Name)
	}
	if _, err := cfg.ExternalAgent(p.Name); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	held := cfg.ExternalAgents[p.Name]
	next := make(map[string]config.ExternalAgentConfig, len(cfg.ExternalAgents))
	for name, entry := range cfg.ExternalAgents {
		next[name] = entry
	}
	if p.Account == "" {
		if p.Person != nil {
			held.Person = *p.Person
		}
		if p.OwnerOnly != nil {
			held.OwnerOnly = *p.OwnerOnly
		}
		next[p.Name] = held
		validate := cfg
		validate.ExternalAgents = next
		if _, err := validate.ExternalAgent(p.Name); err != nil {
			return nil, invalidParamsError("%v", err)
		}
		if err := config.SaveUserConfigExternalAgents(m.path(), next); err != nil {
			return nil, invalidParamsError("save external agents: %v", err)
		}
		m.reportWrite()
		return map[string]any{}, nil
	}
	if config.ExternalAgentOwnFolder(held) && p.Account == config.ExternalAgentMainAccount && !p.Remove {
		return nil, invalidParamsError("account name %q is the agent's own sign-in", p.Account)
	}
	if config.ExternalAgentAccountDir(held) == "" && !config.ExternalAgentOwnFolder(held) {
		return nil, invalidParamsError("external agent %q has no account sign-in folder", p.Name)
	}
	accounts := make(map[string]config.ExternalAgentAccount, len(held.Accounts)+1)
	for name, account := range held.Accounts {
		accounts[name] = account
	}
	account, exists := accounts[p.Account]
	if p.Remove {
		if !exists {
			return nil, invalidParamsError("external agent %q has no account %q", p.Name, p.Account)
		}
		delete(accounts, p.Account)
		held.Accounts = accounts
		next[p.Name] = held
		if err := config.SaveUserConfigExternalAgents(m.path(), next); err != nil {
			return nil, invalidParamsError("save external agents: %v", err)
		}
		m.reportWrite()
		return map[string]any{"dir": account.Dir}, nil
	}
	if !exists {
		account.Dir = config.ExternalAgentAccountPath(m.home, p.Name, p.Account)
		if err := os.MkdirAll(account.Dir, 0o700); err != nil {
			return nil, serverErrorf("make the account's folder: %v", err)
		}
		if err := os.Chmod(account.Dir, 0o700); err != nil {
			return nil, serverErrorf("make the account's folder private: %v", err)
		}
	}
	if p.Label != nil {
		account.Label = *p.Label
	}
	if p.Person != nil {
		account.Person = *p.Person
	}
	if p.OwnerOnly != nil {
		account.OwnerOnly = *p.OwnerOnly
	}
	accounts[p.Account] = account
	held.Accounts = accounts
	next[p.Name] = held
	validate := cfg
	validate.ExternalAgents = next
	if _, err := validate.ExternalAgent(p.Name + "@" + p.Account); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	if err := config.SaveUserConfigExternalAgents(m.path(), next); err != nil {
		return nil, invalidParamsError("save external agents: %v", err)
	}
	m.reportWrite()
	return map[string]any{"dir": account.Dir}, nil
}

// ProbeExternalAgent handles config/probe_external_agent with {name} or
// {config}, never both: a configured agent, or one given whole so an unsaved
// edit can be tested. One test runs at a time.
func (m *ConfigManager) ProbeExternalAgent(ctx context.Context, params json.RawMessage) (any, error) {
	var p struct {
		Name   string              `json:"name"`
		Config *externalAgentWrite `json:"config"`
	}
	if err := decodeParams(params, &p, "config/probe_external_agent"); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	if p.Name != "" && p.Config != nil {
		return nil, invalidParamsError("config/probe_external_agent takes name or config, not both")
	}
	if p.Name == "" && p.Config == nil {
		return nil, invalidParamsError("config/probe_external_agent requires name or config")
	}
	if !m.probeMu.TryLock() {
		return agentProbe(extagent.ProbeResult{Error: "another test is running"}), nil
	}
	defer m.probeMu.Unlock()
	cfg, err := m.load()
	if err != nil {
		return nil, serverErrorf("load config: %v", err)
	}
	var (
		name  string
		agent config.ExternalAgentConfig
	)
	if p.Config != nil {
		name, agent = probeEntryFromConfig(cfg, *p.Config)
	} else {
		name = p.Name
		if agent, err = cfg.ExternalAgent(name); err != nil {
			return nil, invalidParamsError("%v", err)
		}
	}
	if config.ExternalAgentOwnFolder(agent) && agent.Dir == "" {
		// An agent not added yet has no folder on disk: test it in the main
		// folder that adding it would give it.
		folderName := name
		if folderName == "" {
			if known, ok := extagent.CatalogFor(agent.Command); ok {
				folderName = known.ID
			}
		}
		if folderName != "" {
			agent.Dir = config.ExternalAgentAccountPath(m.home, folderName, config.ExternalAgentMainAccount)
		}
	}
	var values []string
	if len(agent.Secrets) > 0 && name != "" && extagent.TakesSecrets(agent) {
		// A key that cannot be read is the agent's answer, not a protocol
		// error: the test reports it in the agent's place.
		if values, err = m.secrets.Values(name, agent.Secrets); err != nil {
			return agentProbe(extagent.ProbeResult{Error: err.Error()}), nil
		}
	}
	pctx, cancel := context.WithTimeout(ctx, externalAgentProbeTimeout)
	defer cancel()
	result, err := m.probeAgent(pctx, name, agent, values)
	if err != nil {
		return agentProbe(extagent.ProbeResult{Error: err.Error()}), nil
	}
	if p.Name != "" && len(result.Options) > 0 && m.seen != nil {
		if err := m.seen.Set(p.Name, agent.Command, agent.Args, result.Options); err != nil {
			slog.Warn("acp: an external agent's options could not be remembered", "agent", p.Name, "error", err)
		}
	}
	answer := agentProbe(result)
	if answer.NeedsSignIn {
		if hint := agentSignInHint(name, agent); hint != "" {
			if answer.Error == "" {
				answer.Error = hint
			} else {
				answer.Error = strings.TrimSuffix(strings.TrimSpace(answer.Error), ".") + ". " + hint
			}
		}
	}
	// A program Marshal installed and someone has since changed is said first,
	// and the agent is still run: several agents update themselves, and a test
	// is how a person finds out whether the change left it working.
	if _, changed := m.agentChanged(agent.Command); changed {
		answer.Error = changedProgramLine + answer.Error
	}
	return answer, nil
}

// changedProgramLine is what a test says first about an installed program that
// is no longer the one Marshal unpacked.
const changedProgramLine = "This program has changed since Marshal installed it.\n"

// agentSignInHint is the command that signs an agent from a folder of its own
// in, as a test of it tells the person.
func agentSignInHint(name string, agent config.ExternalAgentConfig) string {
	if !config.ExternalAgentOwnFolder(agent) {
		return ""
	}
	agentName, account := config.SplitExternalAgent(name)
	if agentName == "" {
		if known, ok := extagent.CatalogFor(agent.Command); ok {
			agentName = known.ID
		}
	}
	if agentName == "" {
		return ""
	}
	hint := "Sign in with: marshal agents login " + agentName
	if account != "" {
		hint += " " + account
	}
	return hint
}

// probeEntryFromConfig is the entry a config given whole would run: the given
// fields over the configured entry that runs the same command, when there is
// one. Its Env and secret names never cross the client seam, so this is what
// makes a test of an edit a test of what would run.
func probeEntryFromConfig(cfg config.Config, write externalAgentWrite) (string, config.ExternalAgentConfig) {
	name := storedAgentName(cfg, write.Command)
	return name, write.applyTo(cfg.ExternalAgents[name])
}

// storedAgentName answers the configured entry that runs command, by the base
// name of each entry's command, or "" when none does. The first in sorted
// order wins, so the answer does not depend on map iteration.
func storedAgentName(cfg config.Config, command string) string {
	base := filepath.Base(command)
	names := make([]string, 0, len(cfg.ExternalAgents))
	for name := range cfg.ExternalAgents {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if filepath.Base(cfg.ExternalAgents[name].Command) == base {
			return name
		}
	}
	return ""
}

// AllowExternalAgents handles config/allow_external_agents: D5's permission for
// one project. It resolves nothing — the caller gives the project's root.
func (m *ConfigManager) AllowExternalAgents(ctx context.Context, params json.RawMessage) (any, error) {
	var p struct {
		Root    string `json:"root"`
		Allowed bool   `json:"allowed"`
	}
	if err := decodeParams(params, &p, "config/allow_external_agents"); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	if p.Root == "" || !filepath.IsAbs(p.Root) {
		return nil, invalidParamsError("root must be an absolute path: %s", p.Root)
	}
	info, err := os.Stat(p.Root)
	if err != nil || !info.IsDir() {
		return nil, invalidParamsError("root is not a directory: %s", p.Root)
	}
	if p.Allowed {
		err = m.projects.Allow(p.Root)
	} else {
		err = m.projects.Revoke(p.Root)
	}
	if err != nil {
		return nil, serverErrorf("save the project's permission: %v", err)
	}
	return map[string]any{}, nil
}

// SetExternalAgentSecret handles config/set_external_agent_secret: one
// variable's value, or its removal when the value is "". A name is added to
// the config only after its value is stored, so a listed name always has one.
func (m *ConfigManager) SetExternalAgentSecret(ctx context.Context, params json.RawMessage) (any, error) {
	var p struct {
		Name     string `json:"name"`
		Variable string `json:"variable"`
		Value    string `json:"value"`
	}
	if err := decodeParams(params, &p, "config/set_external_agent_secret"); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	if p.Name == "" || p.Variable == "" {
		return nil, invalidParamsError("config/set_external_agent_secret requires name and variable")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg, err := m.load()
	if err != nil {
		return nil, serverErrorf("load config: %v", err)
	}
	agent, err := cfg.ExternalAgent(p.Name)
	if err != nil {
		return nil, invalidParamsError("%v", err)
	}
	if !extagent.TakesSecrets(agent) {
		return nil, invalidParamsError("%s signs in with its own program, and takes no secret from Marshal", agent.Title(p.Name))
	}
	// The variable is checked by the same rules a saved name is: as a variable
	// name, twice-named with env, env_pass or program_env, and reserved.
	candidate := cfg
	candidate.ExternalAgents = make(map[string]config.ExternalAgentConfig, len(cfg.ExternalAgents))
	for name, entry := range cfg.ExternalAgents {
		candidate.ExternalAgents[name] = entry
	}
	if !namesVariable(agent.Secrets, p.Variable) {
		agent.Secrets = append(append([]string{}, agent.Secrets...), p.Variable)
	}
	candidate.ExternalAgents[p.Name] = agent
	if _, err := candidate.ExternalAgent(p.Name); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	if p.Value != "" {
		if err := m.secrets.Set(p.Name, p.Variable, p.Value); err != nil {
			return nil, serverErrorf("%v", err)
		}
		next := withAgentSecret(p.Name, cfg, agent, p.Variable, true)
		if err := config.SaveUserConfigExternalAgents(m.path(), next); err != nil {
			// The value is stored before the name, so a failed save would leave
			// a key nothing names: take it back.
			if delErr := m.secrets.Delete(p.Name, p.Variable); delErr != nil {
				slog.Warn("external agent: could not remove a secret after a failed save",
					"agent", p.Name, "variable", p.Variable, "error", delErr)
			}
			return nil, invalidParamsError("save external agents: %v", err)
		}
		m.reportWrite()
		return map[string]any{}, nil
	}
	next := withAgentSecret(p.Name, cfg, agent, p.Variable, false)
	if err := config.SaveUserConfigExternalAgents(m.path(), next); err != nil {
		return nil, invalidParamsError("save external agents: %v", err)
	}
	m.reportWrite()
	// The name is gone from the config first, so nothing can read a value that
	// is about to disappear. A value that cannot be deleted is logged by name.
	if err := m.secrets.Delete(p.Name, p.Variable); err != nil {
		slog.Warn("acp: an external agent's secret could not be deleted",
			"agent", p.Name, "variable", p.Variable, "error", err)
	}
	return map[string]any{}, nil
}

// withAgentSecret is cfg's agent table with one variable named (add) or no
// longer named (!add) for the entry of name.
func withAgentSecret(name string, cfg config.Config, agent config.ExternalAgentConfig, variable string, add bool) map[string]config.ExternalAgentConfig {
	next := make(map[string]config.ExternalAgentConfig, len(cfg.ExternalAgents))
	for entryName, entry := range cfg.ExternalAgents {
		next[entryName] = entry
	}
	names := make([]string, 0, len(agent.Secrets))
	for _, secret := range agent.Secrets {
		if secret != variable {
			names = append(names, secret)
		}
	}
	if add {
		names = append(names, variable)
	}
	agent.Secrets = names
	next[name] = agent
	return next
}

// sortedAgentEnvNames answers an Env's names, sorted: never a value.
func sortedAgentEnvNames(env map[string]string) []string {
	if len(env) == 0 {
		return nil
	}
	names := make([]string, 0, len(env))
	for name := range env {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// sortedAgentStrings answers a copy of names, sorted.
func sortedAgentStrings(names []string) []string {
	if len(names) == 0 {
		return nil
	}
	out := append([]string{}, names...)
	sort.Strings(out)
	return out
}

// namesVariable reports whether names holds value.
func namesVariable(names []string, value string) bool {
	for _, name := range names {
		if name == value {
			return true
		}
	}
	return false
}
