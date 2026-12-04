package acp

// This file serves the five config/* methods of the ACP registry (plan 3,
// task 6): a person browses the registry on this machine, installs one entry
// as a configured agent, follows and cancels the install, and goes back to a
// previous version. host.go registers every one of them for a marshal client,
// and answers the lifecycle refusal on a viewer connection, as plan 2's are.
//
// Nothing here reaches the network unless the call says fetch, and nothing is
// installed that the caller was not shown: a request carries the version, the
// address and the checksum of one entry of the cache, and a registry that has
// moved on since is refused rather than trusted (design D1, D2).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"marshal/internal/acpwire"
	"marshal/internal/agentregistry"
	"marshal/internal/app/config"
	"marshal/internal/extagent"
)

// RegistryState is a listed agent's availability, and what Marshal already has
// of it: agentregistry.Availability's values, plus the two below.
type RegistryState string

const (
	RegistryInstalled RegistryState = "installed"
	RegistryUpdate    RegistryState = "update"
)

// The codes the two refusals carry in their error's data, so a client branches
// on them instead of on prose (plan 3, task 7).
const (
	codeRegistryChanged = "registry_changed"
	codeInstallRunning  = "install_running"
)

// The states an install reports are agentregistry's own; the answer names them
// so a caller reads one vocabulary.
const (
	stateInstallDone = agentregistry.StateDone
)

// RegistryAgent is one entry of the registry as a client sees it. Its fields
// and JSON names are contract.RegistryAgent's (plan 3, task 7), declared here
// because internal/acp is on the agent side of ACP and does not import web/;
// the contract mirrors this type.
type RegistryAgent struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Version     string        `json:"version"`
	Description string        `json:"description,omitempty"`
	Authors     []string      `json:"authors,omitempty"`
	Repository  string        `json:"repository,omitempty"`
	License     string        `json:"license,omitempty"`
	LicenseURL  string        `json:"licenseUrl,omitempty"`
	Platforms   []string      `json:"platforms,omitempty"` // the builds it has
	State       RegistryState `json:"state"`
	Archive     string        `json:"archive,omitempty"`
	SHA256      string        `json:"sha256,omitempty"`
	Command     string        `json:"command,omitempty"`   // by_hand: what to run
	Installed   string        `json:"installed,omitempty"` // the version in use
	Previous    string        `json:"previous,omitempty"`  // the one to go back to
	Agent       string        `json:"agent,omitempty"`     // the configured entry's name
}

// AgentRegistry is config/agent_registry's answer. Agents is empty and
// FetchedAt zero until a person has fetched it.
type AgentRegistry struct {
	Source    string          `json:"source"`
	FetchedAt int64           `json:"fetchedAt,omitempty"` // Unix milliseconds
	Platform  string          `json:"platform"`
	Agents    []RegistryAgent `json:"agents"`
	Skipped   int             `json:"skipped,omitempty"`
	Install   *AgentInstall   `json:"install,omitempty"` // the running one, or the last
}

// AgentInstallRequest is config/install_external_agent's params: the one thing
// a person confirmed.
type AgentInstallRequest struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Archive string `json:"archive"`
	SHA256  string `json:"sha256"`
}

// AgentInstall is one install as a client follows it: the running one, or the
// last one this process ran.
type AgentInstall struct {
	ID       string `json:"id"`
	Version  string `json:"version"`
	State    string `json:"state"`
	Received int64  `json:"received"`
	Total    int64  `json:"total,omitempty"`
	Agent    string `json:"agent,omitempty"` // the entry it made or changed
	Error    string `json:"error,omitempty"`
}

// AgentRollback is config/rollback_external_agent's params.
type AgentRollback struct {
	Agent string `json:"agent"`
}

// agentRegistryHandlers pairs each registry method with m's handler, in the
// order they are registered. The list a test reads is the list the server
// serves.
func (m *ConfigManager) agentRegistryHandlers() []externalAgentHandler {
	return []externalAgentHandler{
		{"config/agent_registry", m.AgentRegistryList},
		{"config/install_external_agent", m.InstallExternalAgent},
		{"config/agent_install", m.AgentInstallStatus},
		{"config/cancel_agent_install", m.CancelAgentInstall},
		{"config/rollback_external_agent", m.RollbackExternalAgent},
	}
}

// registerAgentRegistry registers the five methods on srv. A viewer connection
// answers the lifecycle refusal instead, as plan 2's methods do: a browser's
// session screen is not where the machine's agents are installed from.
func (m *ConfigManager) registerAgentRegistry(srv *Server, viewer bool) {
	registerAgentHandlers(srv, viewer, m.agentRegistryHandlers())
}

// registerAgentHandlers registers each method on srv, or the lifecycle refusal
// for each on a viewer connection.
func registerAgentHandlers(srv *Server, viewer bool, handlers []externalAgentHandler) {
	refuse := func(context.Context, json.RawMessage) (any, error) {
		return nil, viewerLifecycleRefusal()
	}
	for _, entry := range handlers {
		if viewer {
			srv.Handle(entry.method, refuse)
			continue
		}
		srv.Handle(entry.method, entry.handler)
	}
}

// AgentRegistryList handles config/agent_registry with an optional
// {fetch: true}. Without it the cache answers and no request is made: browsing
// is what fetches, and opening a screen is not browsing (design D1).
//
// A failed fetch is an error and leaves the cache as it was, so the answer a
// person saw is still there to look at.
func (m *ConfigManager) AgentRegistryList(ctx context.Context, params json.RawMessage) (any, error) {
	var p struct {
		Fetch bool `json:"fetch"`
	}
	if err := decodeParams(params, &p, "config/agent_registry"); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	var (
		reg  agentregistry.Registry
		have bool
	)
	if p.Fetch {
		fetched, err := m.registry.Fetch(ctx)
		if err != nil {
			return nil, serverErrorf("fetch the agent registry: %v", err)
		}
		reg, have = fetched, true
	} else {
		cached, ok, err := m.registry.Cached()
		if err != nil {
			return nil, serverErrorf("read the agent registry: %v", err)
		}
		reg, have = cached, ok
	}
	cfg, err := m.load()
	if err != nil {
		return nil, serverErrorf("load config: %v", err)
	}
	platforms := m.platforms()
	answer := AgentRegistry{
		Source:  agentregistry.URL,
		Agents:  []RegistryAgent{},
		Install: m.installs.current(),
	}
	if len(platforms) > 0 {
		answer.Platform = platforms[0]
	}
	if have {
		answer.FetchedAt = reg.FetchedAt.UnixMilli()
		for _, entry := range reg.Agents {
			answer.Agents = append(answer.Agents, m.registryAgent(cfg, entry, platforms))
		}
	}
	return answer, nil
}

// registryAgent is one registry entry as this machine has it: what can be
// installed here, and what Marshal already has of it.
func (m *ConfigManager) registryAgent(cfg config.Config, entry agentregistry.Entry, platforms []string) RegistryAgent {
	target, availability := agentregistry.Available(entry, platforms)
	agent := RegistryAgent{
		ID: entry.ID, Name: entry.Name, Version: entry.Version,
		Description: entry.Description, Authors: entry.Authors,
		Repository: entry.Repository, License: entry.License, LicenseURL: entry.LicenseURL,
		Platforms: binaryPlatforms(entry),
		State:     RegistryState(availability),
		Archive:   target.Archive, SHA256: target.SHA256,
	}
	if availability == agentregistry.ByHand {
		agent.Command = agentregistry.ByHandCommand(entry)
	}
	name, rec, ok := m.installedFor(cfg, entry.ID)
	if !ok {
		return agent
	}
	agent.Agent = name
	agent.Installed = rec.Version
	if rec.Version == entry.Version {
		agent.State = RegistryInstalled
	} else {
		agent.State = RegistryUpdate
	}
	if previous, ok := m.previousVersion(rec); ok {
		agent.Previous = previous.Version
	}
	return agent
}

// installedFor answers the configured entry whose command is an installed
// version of id, and that version. The first name in sorted order wins, so the
// answer never depends on map iteration.
func (m *ConfigManager) installedFor(cfg config.Config, id string) (string, agentregistry.Record, bool) {
	for _, name := range m.installedEntryNames(cfg, id) {
		rec, _, ok := m.installer.Installed(cfg.ExternalAgents[name].Command)
		if ok && rec.ID == id {
			return name, rec, true
		}
	}
	return "", agentregistry.Record{}, false
}

// installedEntryNames are the configured entries whose command is an installed
// version of id, in sorted order.
func (m *ConfigManager) installedEntryNames(cfg config.Config, id string) []string {
	names := make([]string, 0, len(cfg.ExternalAgents))
	for name := range cfg.ExternalAgents {
		names = append(names, name)
	}
	sort.Strings(names)
	installed := make([]string, 0, 1)
	for _, name := range names {
		if rec, _, ok := m.installer.Installed(cfg.ExternalAgents[name].Command); ok && rec.ID == id {
			installed = append(installed, name)
		}
	}
	return installed
}

// previousVersion is the newest other version of the same agent that is still
// there: the one a rollback goes back to.
func (m *ConfigManager) previousVersion(rec agentregistry.Record) (agentregistry.Record, bool) {
	versions, err := m.installer.Versions(rec.ID)
	if err != nil {
		return agentregistry.Record{}, false
	}
	for _, version := range versions {
		if version.Version != rec.Version {
			return version, true
		}
	}
	return agentregistry.Record{}, false
}

// versionInstalled reports whether this version is already on the machine.
func (m *ConfigManager) versionInstalled(id, version string) bool {
	versions, err := m.installer.Versions(id)
	if err != nil {
		return false
	}
	for _, rec := range versions {
		if rec.Version == version {
			return true
		}
	}
	return false
}

// InstallExternalAgent handles config/install_external_agent: one confirmed
// entry, downloaded and unpacked on a context of this process's own, and
// written into the config as an ordinary entry when it is done.
//
// The call answers the install's first progress and returns; the download
// continues without it, and config/agent_install reports it until it ends. A
// child that ends loses the install: the next process shows none, and the next
// install clears the stage it left.
func (m *ConfigManager) InstallExternalAgent(ctx context.Context, params json.RawMessage) (any, error) {
	var p AgentInstallRequest
	if err := decodeParams(params, &p, "config/install_external_agent"); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	if p.ID == "" || p.Version == "" {
		return nil, invalidParamsError("config/install_external_agent requires id and version")
	}
	entry, target, err := m.confirmedInstall(p)
	if err != nil {
		return nil, err
	}
	request := agentregistry.Request{ID: p.ID, Version: p.Version, Archive: target.Archive, SHA256: target.SHA256}
	// Whether this version was here before decides what a failed config write
	// removes: a version this install made, and never one it found.
	existed := m.versionInstalled(request.ID, request.Version)
	procCtx, cancel := context.WithCancel(context.Background())
	ended, err := m.installs.begin(cancel)
	if err != nil {
		cancel()
		return nil, installRunning()
	}
	first := make(chan AgentInstall, 1)
	go func() {
		defer cancel()
		rec, root, err := m.installer.Install(procCtx, request, target, func(progress agentregistry.Progress) {
			// The config is written before done is reported: a client that
			// reads done reloads the agents and finds the entry there.
			if progress.State == stateInstallDone {
				return
			}
			install := installOf(progress)
			m.installs.report(install)
			select {
			case first <- install:
			default:
			}
		})
		if err != nil {
			m.installs.finish(err)
			return
		}
		name, err := m.committed(rec, root, entry, target)
		if err != nil {
			if !existed {
				if removeErr := m.installer.Remove(rec.ID, rec.Version); removeErr != nil {
					slog.Warn("acp: an install whose config write failed was not removed",
						"id", rec.ID, "version", rec.Version, "error", removeErr)
				}
			}
			m.installs.failed(err)
			m.installs.finish(err)
			return
		}
		m.installs.done(name)
		m.installs.finish(nil)
	}()
	install := <-first
	if install.State == agentregistry.StateFailed || install.State == agentregistry.StateCancelled {
		// A refusal from the machine's own lock is ErrBusy, not a failed
		// install this process ran: another process is installing.
		<-ended
		if errors.Is(m.installs.terminal(), agentregistry.ErrBusy) {
			m.installs.abandon()
			return nil, installRunning()
		}
	}
	return install, nil
}

// confirmedInstall finds the request's entry in the cached registry and checks
// that it is the one the caller was shown: the same version, the same address
// and the same checksum, and one that is installable on this machine. Anything
// else is ErrChanged: the cache is not read afresh to make the request fit.
func (m *ConfigManager) confirmedInstall(p AgentInstallRequest) (agentregistry.Entry, agentregistry.Target, error) {
	cached, ok, err := m.registry.Cached()
	if err != nil {
		return agentregistry.Entry{}, agentregistry.Target{}, serverErrorf("read the agent registry: %v", err)
	}
	if !ok {
		return agentregistry.Entry{}, agentregistry.Target{}, registryChanged()
	}
	var entry agentregistry.Entry
	for _, listed := range cached.Agents {
		if listed.ID == p.ID {
			entry, ok = listed, true
			break
		}
	}
	if !ok || entry.Version != p.Version {
		return agentregistry.Entry{}, agentregistry.Target{}, registryChanged()
	}
	target, availability := agentregistry.Available(entry, m.platforms())
	if availability != agentregistry.Installable {
		return agentregistry.Entry{}, agentregistry.Target{}, registryChanged()
	}
	if target.Archive != p.Archive || !strings.EqualFold(target.SHA256, p.SHA256) {
		return agentregistry.Entry{}, agentregistry.Target{}, registryChanged()
	}
	// The registry's reader already drops a target whose environment Marshal
	// may not carry; this is the check on what was asked for, made before
	// anything is downloaded, so an entry can never set the path an agent is
	// found on.
	if refused := disallowedEnv(target); refused != "" {
		return agentregistry.Entry{}, agentregistry.Target{},
			invalidParamsError("the registry sets %s for %s, which Marshal does not let an agent's entry carry", refused, entry.ID)
	}
	return entry, target, nil
}

// committed writes a finished install into the config
// (config.SaveUserConfigExternalAgents), and answers the entry's name.
//
// A new agent is an ordinary entry: an entry named as plan 2 names a custom
// one, with the registry's name as its label, the absolute command, the
// target's args and env, and the catalog's modes when a catalog entry is this
// agent. An update changes only the command, the args and the names this
// version's env sets; a label, modes, secrets and other variables the user set
// are kept, and the version it replaced is pruned.
func (m *ConfigManager) committed(rec agentregistry.Record, root string, entry agentregistry.Entry, target agentregistry.Target) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg, err := m.load()
	if err != nil {
		return "", fmt.Errorf("load config: %w", err)
	}
	command := filepath.Join(root, filepath.FromSlash(rec.Cmd))
	next := make(map[string]config.ExternalAgentConfig, len(cfg.ExternalAgents)+1)
	for name, agent := range cfg.ExternalAgents {
		next[name] = agent
	}
	name, _, updating := m.installedFor(cfg, rec.ID)
	if updating {
		agent := next[name]
		agent.Command = command
		agent.Args = append([]string{}, target.Args...)
		env := make(map[string]string, len(agent.Env)+len(target.Env))
		for variable, value := range agent.Env {
			env[variable] = value
		}
		// A name the entry keeps a secret for is the user's: the registry's
		// literal must not take its place, and a name set twice is a config
		// Marshal refuses rather than one it silently resolves.
		secrets := make(map[string]bool, len(agent.Secrets))
		for _, variable := range agent.Secrets {
			secrets[variable] = true
		}
		for variable, value := range target.Env {
			if secrets[variable] {
				continue
			}
			env[variable] = value
		}
		if len(env) == 0 {
			env = nil
		}
		agent.Env = env
		next[name] = agent
	} else {
		name = freeAgentName(cfg.ExternalAgents, entry.Name)
		agent := config.ExternalAgentConfig{
			Label:   entry.Name,
			Command: command,
			Args:    append([]string{}, target.Args...),
			Env:     copyEnv(target.Env),
		}
		if known, ok := catalogForRegistryID(entry.ID); ok {
			agent.AskMode, agent.ActMode = known.AskMode, known.ActMode
		}
		next[name] = agent
	}
	validate := cfg
	validate.ExternalAgents = next
	if _, err := validate.ExternalAgent(name); err != nil {
		return "", err
	}
	if err := config.SaveUserConfigExternalAgents(m.path(), next); err != nil {
		return "", fmt.Errorf("save external agents: %w", err)
	}
	m.reportWrite()
	// Pruning is only safe when no other entry's command is in a version it
	// would remove: two entries may share one install, and an older version a
	// second entry is pinned to is not this update's to delete.
	if updating && m.pruneLeavesOthers(next, rec.ID, rec.Version) {
		if err := m.installer.Prune(rec.ID, rec.Version); err != nil {
			slog.Warn("acp: an installed agent's older versions were not pruned",
				"id", rec.ID, "version", rec.Version, "error", err)
		}
	}
	return name, nil
}

// pruneLeavesOthers reports whether an update may prune id: it may when no
// configured entry's command is in another version of the same agent. Which
// versions a prune keeps is the installer's own rule, so a second entry on
// this id means nothing is pruned rather than a guess at what would survive.
func (m *ConfigManager) pruneLeavesOthers(agents map[string]config.ExternalAgentConfig, id, keep string) bool {
	for _, agent := range agents {
		rec, _, ok := m.installer.Installed(agent.Command)
		if !ok || rec.ID != id || rec.Version == keep {
			continue
		}
		return false
	}
	return true
}

// AgentInstallStatus handles config/agent_install: the running install, or the
// last one this process ran, or null.
func (m *ConfigManager) AgentInstallStatus(ctx context.Context, params json.RawMessage) (any, error) {
	if err := decodeParams(params, &struct{}{}, "config/agent_install"); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	// A nil *AgentInstall is written as the JSON null a client expects; a nil
	// any would omit the result field entirely.
	return m.installs.current(), nil
}

// CancelAgentInstall handles config/cancel_agent_install: the running install
// ends where it is, reporting cancelled, and its download is deleted.
//
// With nothing running here there is nothing to cancel — the lock another
// process holds is the machine's, not this one's — and that is the coded
// refusal, so a client reads the status instead of taking an empty answer as
// a stop that happened.
func (m *ConfigManager) CancelAgentInstall(ctx context.Context, params json.RawMessage) (any, error) {
	if err := decodeParams(params, &struct{}{}, "config/cancel_agent_install"); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	if !m.installs.stop() {
		return nil, installRunning()
	}
	return map[string]any{}, nil
}

// RollbackExternalAgent handles config/rollback_external_agent: the entry goes
// back to the newest other installed version, after its program is checked.
//
// Nothing is pruned, so the version it left is then the one to go back to. A
// previous program that is no longer the one Marshal unpacked is refused: it
// will not be run on the strength of a check that no longer holds.
func (m *ConfigManager) RollbackExternalAgent(ctx context.Context, params json.RawMessage) (any, error) {
	var p AgentRollback
	if err := decodeParams(params, &p, "config/rollback_external_agent"); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	if p.Agent == "" {
		return nil, invalidParamsError("config/rollback_external_agent requires agent")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg, err := m.load()
	if err != nil {
		return nil, serverErrorf("load config: %v", err)
	}
	agent, err := cfg.ExternalAgent(p.Agent)
	if err != nil {
		return nil, invalidParamsError("%v", err)
	}
	title := agent.Title(p.Agent)
	rec, _, ok := m.installer.Installed(agent.Command)
	if !ok {
		return nil, invalidParamsError("%s was not installed by Marshal, so there is no version to go back to", title)
	}
	previous, ok := m.previousVersion(rec)
	if !ok {
		return nil, invalidParamsError("%s has no earlier version to go back to", title)
	}
	changed, err := m.installer.Changed(previous)
	if err != nil {
		return nil, serverErrorf("%v", err)
	}
	if changed {
		return nil, invalidParamsError("The previous version has been changed since it was installed.")
	}
	agent.Command = m.versionCommand(previous)
	next := make(map[string]config.ExternalAgentConfig, len(cfg.ExternalAgents))
	for name, entry := range cfg.ExternalAgents {
		next[name] = entry
	}
	next[p.Agent] = agent
	validate := cfg
	validate.ExternalAgents = next
	if _, err := validate.ExternalAgent(p.Agent); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	if err := config.SaveUserConfigExternalAgents(m.path(), next); err != nil {
		return nil, invalidParamsError("save external agents: %v", err)
	}
	m.reportWrite()
	return map[string]any{}, nil
}

// versionCommand is an installed version's program as a config entry names it:
// the absolute path of the file the record says was unpacked.
func (m *ConfigManager) versionCommand(rec agentregistry.Record) string {
	return filepath.Join(m.agentsDir, rec.ID, rec.Version, filepath.FromSlash(rec.Cmd))
}

// removeInstall deletes the versions a removed entry owned, unless another
// entry's command is in one of them: two entries may share one install, and a
// running process keeps the files it has open either way.
func (m *ConfigManager) removeInstall(command string, remaining map[string]config.ExternalAgentConfig) {
	rec, _, ok := m.installer.Installed(command)
	if !ok {
		return
	}
	for _, agent := range remaining {
		if other, _, ok := m.installer.Installed(agent.Command); ok && other.ID == rec.ID {
			return
		}
	}
	versions, err := m.installer.Versions(rec.ID)
	if err != nil {
		slog.Warn("acp: a removed agent's installed versions could not be read", "id", rec.ID, "error", err)
		return
	}
	for _, version := range versions {
		if err := m.installer.Remove(rec.ID, version.Version); err != nil {
			slog.Warn("acp: a removed agent's installed version was not deleted",
				"id", rec.ID, "version", version.Version, "error", err)
		}
	}
}

// agentChanged reports whether an entry's command is an installed version whose
// program is no longer the one Marshal unpacked. A command Marshal did not
// install is not changed; it was never checked.
func (m *ConfigManager) agentChanged(command string) (agentregistry.Record, bool) {
	rec, _, ok := m.installer.Installed(command)
	if !ok {
		return agentregistry.Record{}, false
	}
	changed, err := m.installer.Changed(rec)
	if err != nil {
		slog.Warn("acp: an installed agent's program could not be checked", "id", rec.ID, "error", err)
		return rec, false
	}
	return rec, changed
}

// installOf maps an install's progress onto the answer a client follows.
func installOf(progress agentregistry.Progress) AgentInstall {
	return AgentInstall{
		ID: progress.ID, Version: progress.Version, State: progress.State,
		Received: progress.Received, Total: progress.Total, Error: progress.Error,
	}
}

// registryChanged is the refusal of a request that no longer matches what was
// shown: the registry has been fetched since, and nothing is installed from a
// confirmation that no longer describes the entry.
func registryChanged() error {
	return registryRefusal(codeRegistryChanged,
		"The registry changed since it was shown. Look again before installing.")
}

// installRunning is the refusal of a second install: one runs at a time on a
// machine, here or in another process.
func installRunning() error {
	return registryRefusal(codeInstallRunning,
		"Another agent is being installed on this machine.")
}

// registryRefusal is a refusal a client branches on. Its code travels in the
// JSON-RPC error's data as an acpwire.Error does, so no client parses the
// sentence (plan 3, task 7).
func registryRefusal(code, message string) error {
	var data json.RawMessage
	if encoded, err := json.Marshal(acpwire.Error{Code: acpwire.ErrorCode(code), Message: message}); err == nil {
		data = encoded
	}
	return &jsonRPCError{Code: invalidParams, Message: message, Data: data}
}

// disallowedEnv answers the first variable of a target's environment an
// agent's entry may not carry, or "". The rule is plan 2's for a secret's name
// (internal/app/config keeps it unexported, and the registry's reader mirrors
// it); a variable that decides how a program is loaded or where Marshal is
// could change what runs rather than how it runs.
func disallowedEnv(target agentregistry.Target) string {
	names := make([]string, 0, len(target.Env))
	for name := range target.Env {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if !envNameAllowed(name) {
			return name
		}
	}
	return ""
}

// envName is a variable an environment can carry.
var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// envNameAllowed reports whether an entry may set a variable of this name.
func envNameAllowed(name string) bool {
	if !envName.MatchString(name) {
		return false
	}
	if name == "PATH" || name == "HOME" {
		return false
	}
	return !strings.HasPrefix(name, "LD_") && !strings.HasPrefix(name, "DYLD_") &&
		!strings.HasPrefix(name, "MARSHAL_")
}

// copyEnv answers a copy of env: the config's own map is never the registry's.
func copyEnv(env map[string]string) map[string]string {
	if len(env) == 0 {
		return nil
	}
	out := make(map[string]string, len(env))
	for name, value := range env {
		out[name] = value
	}
	return out
}

// binaryPlatforms is the platforms an entry publishes a build for, sorted. A
// sheet shows them for an entry this machine has no build of, so "none for
// your machine" is not the same question as "none at all".
func binaryPlatforms(entry agentregistry.Entry) []string {
	if len(entry.Binary) == 0 {
		return nil
	}
	names := make([]string, 0, len(entry.Binary))
	for name := range entry.Binary {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// catalogForRegistryID answers the catalog entry that is a registry entry, if
// one is: an installed agent takes its modes from what Marshal already knows
// about it.
func catalogForRegistryID(id string) (extagent.Known, bool) {
	for _, known := range extagent.Catalog() {
		for _, registryID := range known.RegistryIDs {
			if registryID == id {
				return known, true
			}
		}
	}
	return extagent.Known{}, false
}

// freeAgentName is a name for a new entry made from the registry's name: plan
// 2's rule for a custom agent, which the Studio's model also keeps — lower
// cased, every other character a dash, trimmed, at most 32, with `-2`, `-3`
// and so on when the name is taken. Marshal's own name is not an agent's.
func freeAgentName(taken map[string]config.ExternalAgentConfig, label string) string {
	base := agentNameFrom(label)
	used := func(name string) bool {
		if name == "marshal" {
			return true
		}
		_, ok := taken[name]
		return ok
	}
	if !used(base) {
		return base
	}
	for copy := 2; ; copy++ {
		suffix := fmt.Sprintf("-%d", copy)
		cut := base
		if len(cut)+len(suffix) > 32 {
			cut = base[:32-len(suffix)]
		}
		name := cut + suffix
		if !used(name) {
			return name
		}
	}
}

// agentNameFrom is a label as a config entry's name: lower-cased, every other
// character a dash, trimmed, and at most 32 characters.
func agentNameFrom(label string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(label) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			continue
		}
		b.WriteByte('-')
	}
	name := strings.Trim(b.String(), "-")
	if len(name) > 32 {
		name = strings.TrimRight(name[:32], "-")
	}
	if name == "" {
		return "agent"
	}
	return name
}

// agentInstalls is the installs this process ran: at most one running, and the
// last one it reported. A child that ends loses it with the process, which is
// what "the next config/agent_registry shows none" is.
type agentInstalls struct {
	mu      sync.Mutex
	running bool
	cancel  context.CancelFunc
	latest  *AgentInstall // the newest report: the running one's, or the last one's
	before  *AgentInstall // what latest was before a run this call began
	ended   chan struct{} // closed when the running install returns
	err     error         // the running install's terminal error
}

// begin reserves the one install this process runs and answers the channel that
// is closed when it ends. ErrBusy says one is already running here.
func (s *agentInstalls) begin(cancel context.CancelFunc) (<-chan struct{}, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return nil, agentregistry.ErrBusy
	}
	s.running, s.cancel, s.err = true, cancel, nil
	s.before, s.ended = s.latest, make(chan struct{})
	return s.ended, nil
}

// report keeps an install's newest progress for the calls that follow it.
func (s *agentInstalls) report(install AgentInstall) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.latest = &install
}

// done is the end of an install that wrote its entry.
func (s *agentInstalls) done(agent string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.latest == nil {
		s.latest = &AgentInstall{}
	}
	s.latest.State, s.latest.Error, s.latest.Agent = stateInstallDone, "", agent
}

// failed is the end of an install that wrote nothing: the install's own failure
// is reported by the installer, and this is the config write's.
func (s *agentInstalls) failed(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.latest == nil {
		s.latest = &AgentInstall{}
	}
	s.latest.State, s.latest.Error = agentregistry.StateFailed, err.Error()
}

// finish releases the reservation and closes the run's channel. It answers
// nothing: the terminal error is read through terminal. What latest was before
// the run is kept until abandon, so a refused install can put it back.
func (s *agentInstalls) finish(err error) {
	s.mu.Lock()
	s.running, s.cancel, s.err = false, nil, err
	ended := s.ended
	s.mu.Unlock()
	if ended != nil {
		close(ended)
	}
}

// abandon undoes a reservation whose install never began here — another
// process holds the machine's lock — so the last install this process ran is
// still the last one it reports.
func (s *agentInstalls) abandon() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.latest, s.before = s.before, nil
}

// current is the running install, or the last one this process ran, or nil.
func (s *agentInstalls) current() *AgentInstall {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.latest == nil {
		return nil
	}
	latest := *s.latest
	return &latest
}

// terminal is the running install's error, once it has ended.
func (s *agentInstalls) terminal() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// stop ends the running install, and reports whether there was one here to
// end: another process's install holds the machine's lock, not this one's.
func (s *agentInstalls) stop() bool {
	s.mu.Lock()
	cancel := s.cancel
	s.mu.Unlock()
	if cancel == nil {
		return false
	}
	cancel()
	return true
}
