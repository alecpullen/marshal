package acp

// The registry's five methods (plan 3, task 6): a client browses, installs,
// follows, cancels, updates and rolls back. Each test reaches a fake registry
// and a fake installer, so nothing is dialed, downloaded or unpacked.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/agentregistry"
	"marshal/internal/app/config"
	"marshal/web/bridge/contract"
)

const (
	registrySHA  = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	registryArch = "https://cdn.example.test/agent.tar.gz"
	registryPlat = "linux-x86_64"
)

// fakeAgentRegistry is the registry's cache and its one fetch: what is cached,
// what a fetch would bring, and how often each was asked. Nothing here is a
// network call.
type fakeAgentRegistry struct {
	mu        sync.Mutex
	cached    agentregistry.Registry
	have      bool
	fetched   agentregistry.Registry
	fetchErr  error
	fetchCall int
}

func (f *fakeAgentRegistry) Cached() (agentregistry.Registry, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cached, f.have, nil
}

func (f *fakeAgentRegistry) Fetch(ctx context.Context) (agentregistry.Registry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fetchCall++
	if f.fetchErr != nil {
		return agentregistry.Registry{}, f.fetchErr
	}
	f.cached, f.have = f.fetched, true
	return f.fetched, nil
}

func (f *fakeAgentRegistry) fetches() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fetchCall
}

// fakeAgentInstaller is the installed set under one directory: what a version
// is, which command belongs to it, and what became of it. Install answers a
// record without a download or an archive.
type fakeAgentInstaller struct {
	mu       sync.Mutex
	dir      string
	records  map[string][]agentregistry.Record // by id, newest install first
	changed  map[string]bool                   // "id@version" whose program changed
	removed  []string                          // "id@version", in the order removed
	pruned   []string                          // the keep a prune was given
	installs []agentregistry.Request
	install  func(m *fakeAgentInstaller, req agentregistry.Request, t agentregistry.Target, progress func(agentregistry.Progress)) (agentregistry.Record, string, error)
}

func newFakeAgentInstaller(t *testing.T) *fakeAgentInstaller {
	t.Helper()
	return &fakeAgentInstaller{
		dir:     filepath.Join(t.TempDir(), "agents"),
		records: map[string][]agentregistry.Record{},
		changed: map[string]bool{},
	}
}

// add puts a version on the machine as if an install had made it: the record,
// and the program it names, so a test's entry is one the machine can find.
func (f *fakeAgentInstaller) add(id, version string) agentregistry.Record {
	f.mu.Lock()
	defer f.mu.Unlock()
	rec := agentregistry.Record{
		ID: id, Version: version, Archive: registryArch, SHA256: registrySHA,
		Cmd: "bin/" + id, CmdSHA256: "unpacked-" + version,
		InstalledAt: time.Unix(1_700_000_000, 0),
	}
	f.records[id] = append([]agentregistry.Record{rec}, f.records[id]...)
	program := filepath.Join(f.dir, id, version, filepath.FromSlash(rec.Cmd))
	if err := os.MkdirAll(filepath.Dir(program), 0o755); err == nil {
		_ = os.WriteFile(program, []byte("#!/bin/sh\n"), 0o755)
	}
	return rec
}

// command is where an installed version's program is.
func (f *fakeAgentInstaller) command(rec agentregistry.Record) string {
	return filepath.Join(f.dir, rec.ID, rec.Version, filepath.FromSlash(rec.Cmd))
}

func (f *fakeAgentInstaller) Install(ctx context.Context, req agentregistry.Request, target agentregistry.Target, progress func(agentregistry.Progress)) (agentregistry.Record, string, error) {
	f.mu.Lock()
	f.installs = append(f.installs, req)
	hook := f.install
	f.mu.Unlock()
	progress(agentregistry.Progress{ID: req.ID, Version: req.Version, State: agentregistry.StateDownloading, Received: 1, Total: 2})
	if hook != nil {
		return hook(f, req, target, progress)
	}
	rec := f.add(req.ID, req.Version)
	progress(agentregistry.Progress{ID: req.ID, Version: req.Version, State: agentregistry.StateDone, Received: 2, Total: 2})
	return rec, filepath.Join(f.dir, req.ID, req.Version), nil
}

func (f *fakeAgentInstaller) Installed(command string) (agentregistry.Record, string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, records := range f.records {
		for _, rec := range records {
			root := filepath.Join(f.dir, rec.ID, rec.Version)
			if filepath.Join(root, filepath.FromSlash(rec.Cmd)) == filepath.Clean(command) {
				return rec, root, true
			}
		}
	}
	return agentregistry.Record{}, "", false
}

func (f *fakeAgentInstaller) Versions(id string) ([]agentregistry.Record, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]agentregistry.Record{}, f.records[id]...), nil
}

func (f *fakeAgentInstaller) Changed(rec agentregistry.Record) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.changed[rec.ID+"@"+rec.Version], nil
}

func (f *fakeAgentInstaller) Remove(id, version string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removed = append(f.removed, id+"@"+version)
	var kept []agentregistry.Record
	for _, rec := range f.records[id] {
		if rec.Version != version {
			kept = append(kept, rec)
		}
	}
	f.records[id] = kept
	return nil
}

func (f *fakeAgentInstaller) Prune(id, keep string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pruned = append(f.pruned, id+"@"+keep)
	kept := map[string]bool{keep: true}
	for _, rec := range f.records[id] {
		if rec.Version != keep {
			kept[rec.Version] = true
			break
		}
	}
	var left []agentregistry.Record
	for _, rec := range f.records[id] {
		if kept[rec.Version] {
			left = append(left, rec)
			continue
		}
		f.removed = append(f.removed, rec.ID+"@"+rec.Version)
	}
	f.records[id] = left
	return nil
}

func (f *fakeAgentInstaller) removedVersions() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.removed...)
}

func (f *fakeAgentInstaller) prunedKeep() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.pruned...)
}

func (f *fakeAgentInstaller) installCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.installs)
}

// newRegistryManager is a manager whose registry and installs are fixtures: a
// temp home and config, no network, no archive.
func newRegistryManager(t *testing.T) (*ConfigManager, *fakeAgentRegistry, *fakeAgentInstaller) {
	t.Helper()
	m, _ := newExternalAgentsManager(t)
	registry := &fakeAgentRegistry{}
	installer := newFakeAgentInstaller(t)
	m.registry = registry
	m.installer = installer
	m.platforms = func() []string { return []string{registryPlat} }
	m.agentsDir = installer.dir
	return m, registry, installer
}

// registryEntry is one registry entry this machine has a build for.
func registryEntry(id, name, version string, env map[string]string) agentregistry.Entry {
	return agentregistry.Entry{
		ID: id, Name: name, Version: version,
		Description: "an agent", Authors: []string{"its authors"},
		Repository: "https://example.test/" + id, License: "MIT",
		LicenseURL: "https://example.test/" + id + "/license",
		Binary: map[string]agentregistry.Target{
			registryPlat: {
				Archive: registryArch,
				Cmd:     "bin/" + id,
				Args:    []string{"acp"},
				Env:     env,
				SHA256:  registrySHA,
			},
		},
	}
}

// installParams is the confirmation a person was shown for an entry.
func installParams(t *testing.T, entry agentregistry.Entry) string {
	t.Helper()
	target, availability := agentregistry.Available(entry, []string{registryPlat})
	if availability != agentregistry.Installable {
		t.Fatalf("%s is %s, not installable", entry.ID, availability)
	}
	encoded, err := json.Marshal(AgentInstallRequest{
		ID: entry.ID, Version: entry.Version, Archive: target.Archive, SHA256: target.SHA256,
	})
	if err != nil {
		t.Fatalf("marshal install params: %v", err)
	}
	return string(encoded)
}

// waitForInstall blocks until the install this manager started has ended, and
// answers what it ended as.
func waitForInstall(t *testing.T, m *ConfigManager) AgentInstall {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		v, err := m.AgentInstallStatus(context.Background(), nil)
		if err != nil {
			t.Fatalf("config/agent_install: %v", err)
		}
		if install, ok := v.(*AgentInstall); ok && install != nil {
			switch install.State {
			case agentregistry.StateDone, agentregistry.StateFailed, agentregistry.StateCancelled:
				return *install
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("the install did not end")
	return AgentInstall{}
}

// registryRefusalCode answers the code a refusal carries in its error's data.
func registryRefusalCode(t *testing.T, err error) string {
	t.Helper()
	var rpcErr *jsonRPCError
	if !errors.As(err, &rpcErr) {
		t.Fatalf("err = %T (%v), want a jsonRPCError", err, err)
	}
	var coded acpwire.Error
	if err := json.Unmarshal(rpcErr.Data, &coded); err != nil {
		t.Fatalf("decode the refusal's data: %v", err)
	}
	return string(coded.Code)
}

// TestBrowsingDoesNotFetch pins D1: the cache answers a list, and no request is
// made until a person asks for one.
func TestBrowsingDoesNotFetch(t *testing.T) {
	m, registry, _ := newRegistryManager(t)
	entry := registryEntry("opencode", "OpenCode", "1.2.0", nil)
	registry.have = true
	registry.cached = agentregistry.Registry{
		Version: "1.0.0", FetchedAt: time.UnixMilli(1_700_000_000_000),
		Agents: []agentregistry.Entry{entry},
	}

	res, ok := cfgCall(t, m.AgentRegistryList, `{}`).(AgentRegistry)
	if !ok {
		t.Fatalf("config/agent_registry answered %T", res)
	}
	if got := registry.fetches(); got != 0 {
		t.Fatalf("browsing fetched %d times, want none", got)
	}
	if res.FetchedAt != 1_700_000_000_000 {
		t.Fatalf("fetchedAt = %d, want the cache's", res.FetchedAt)
	}
	if res.Platform != registryPlat {
		t.Fatalf("platform = %q, want %q", res.Platform, registryPlat)
	}
	if len(res.Agents) != 1 {
		t.Fatalf("agents = %v, want the one entry", res.Agents)
	}
	agent := res.Agents[0]
	if agent.ID != entry.ID || agent.State != RegistryState(agentregistry.Installable) {
		t.Fatalf("agent = %+v, want the installable entry", agent)
	}
	if agent.Archive != registryArch || agent.SHA256 != registrySHA {
		t.Fatalf("agent = %+v, want the address and the checksum it would install", agent)
	}

	// An empty cache is an empty list, not an error: nothing has been fetched.
	empty, _, _ := newRegistryManager(t)
	res, ok = cfgCall(t, empty.AgentRegistryList, `{}`).(AgentRegistry)
	if !ok {
		t.Fatalf("config/agent_registry answered %T", res)
	}
	if len(res.Agents) != 0 || res.FetchedAt != 0 {
		t.Fatalf("answer = %+v, want no agents and no fetch time", res)
	}
	if empty.registry.(*fakeAgentRegistry).fetches() != 0 {
		t.Fatalf("an empty list fetched the registry")
	}
}

// TestAFetchIsAsked pins the one thing that fetches, and that a failed fetch is
// an error that leaves the cache as it was.
func TestAFetchIsAsked(t *testing.T) {
	m, registry, _ := newRegistryManager(t)
	entry := registryEntry("opencode", "OpenCode", "1.2.0", nil)
	registry.fetched = agentregistry.Registry{
		Version: "1.0.0", FetchedAt: time.UnixMilli(1_700_000_000_000),
		Agents: []agentregistry.Entry{entry},
	}

	res, _ := cfgCall(t, m.AgentRegistryList, `{"fetch":true}`).(AgentRegistry)
	if got := registry.fetches(); got != 1 {
		t.Fatalf("fetch asked %d times, want once", got)
	}
	if len(res.Agents) != 1 || res.Agents[0].ID != "opencode" {
		t.Fatalf("answer = %+v, want the fetched entry", res)
	}

	// A failed fetch is an error, and what was shown is still there.
	registry.fetchErr = errors.New("the network is down")
	if _, err := m.AgentRegistryList(context.Background(), json.RawMessage(`{"fetch":true}`)); err == nil ||
		!strings.Contains(err.Error(), "the network is down") {
		t.Fatalf("failed fetch = %v, want its error", err)
	}
	cached, _ := cfgCall(t, m.AgentRegistryList, `{}`).(AgentRegistry)
	if len(cached.Agents) != 1 {
		t.Fatalf("after a failed fetch agents = %v, want the cache kept", cached.Agents)
	}
	if cached.FetchedAt != 1_700_000_000_000 {
		t.Fatalf("after a failed fetch fetchedAt = %d, want the cache's", cached.FetchedAt)
	}
}

// TestInstallMakesAnEntry pins a new agent: an ordinary entry named from the
// registry's label, with the absolute command, the target's args and env, and
// the modes the catalog knows.
func TestInstallMakesAnEntry(t *testing.T) {
	m, registry, installer := newRegistryManager(t)
	entry := registryEntry("opencode", "OpenCode", "1.2.0", map[string]string{"MUSE_EXPERIMENTAL_ACP": "1"})
	registry.have = true
	registry.cached = agentregistry.Registry{Agents: []agentregistry.Entry{entry}}

	first, _ := cfgCall(t, m.InstallExternalAgent, installParams(t, entry)).(AgentInstall)
	if first.State != agentregistry.StateDownloading {
		t.Fatalf("the call answered %q, want its first progress", first.State)
	}
	done := waitForInstall(t, m)
	if done.State != agentregistry.StateDone {
		t.Fatalf("install ended %+v, want done", done)
	}
	if done.Agent != "opencode" {
		t.Fatalf("install made %q, want the entry named opencode", done.Agent)
	}

	agents := loadedAgents(t, m)
	agent, ok := agents["opencode"]
	if !ok {
		t.Fatalf("agents = %v, want one named opencode", agents)
	}
	if agent.Label != "OpenCode" {
		t.Fatalf("label = %q, want the registry's name", agent.Label)
	}
	wantCommand := filepath.Join(installer.dir, "opencode", "1.2.0", "bin", "opencode")
	if agent.Command != wantCommand {
		t.Fatalf("command = %q, want %q", agent.Command, wantCommand)
	}
	if !filepath.IsAbs(agent.Command) {
		t.Fatalf("command = %q, want an absolute path", agent.Command)
	}
	if len(agent.Args) != 1 || agent.Args[0] != "acp" {
		t.Fatalf("args = %v, want the registry's", agent.Args)
	}
	if agent.Env["MUSE_EXPERIMENTAL_ACP"] != "1" {
		t.Fatalf("env = %v, want the registry's", agent.Env)
	}
	if agent.AskMode != "plan" || agent.ActMode != "build" {
		t.Fatalf("modes = %q/%q, want the catalog's for OpenCode", agent.AskMode, agent.ActMode)
	}
}

// TestInstallNeedsWhatWasShown is step 3.1: a request that no longer describes
// the entry is refused, and nothing is downloaded to make it fit.
func TestInstallNeedsWhatWasShown(t *testing.T) {
	entry := registryEntry("opencode", "OpenCode", "1.2.0", nil)
	for _, tc := range []struct {
		name  string
		apply func(*AgentInstallRequest)
	}{
		{"version", func(r *AgentInstallRequest) { r.Version = "1.1.0" }},
		{"address", func(r *AgentInstallRequest) { r.Archive = "https://cdn.example.test/other.tar.gz" }},
		{"checksum", func(r *AgentInstallRequest) { r.SHA256 = strings.Repeat("f", 64) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, registry, installer := newRegistryManager(t)
			registry.have = true
			registry.cached = agentregistry.Registry{Agents: []agentregistry.Entry{entry}}
			var request AgentInstallRequest
			if err := json.Unmarshal([]byte(installParams(t, entry)), &request); err != nil {
				t.Fatalf("decode install params: %v", err)
			}
			tc.apply(&request)
			encoded, err := json.Marshal(request)
			if err != nil {
				t.Fatalf("marshal install params: %v", err)
			}
			_, err = m.InstallExternalAgent(context.Background(), encoded)
			if code := registryRefusalCode(t, err); code != codeRegistryChanged {
				t.Fatalf("a changed %s = %q, want %q", tc.name, code, codeRegistryChanged)
			}
			if installer.installCount() != 0 {
				t.Fatalf("a changed %s still installed", tc.name)
			}
			if agents := loadedAgents(t, m); len(agents) != 0 {
				t.Fatalf("a changed %s wrote %v, want nothing", tc.name, agents)
			}
		})
	}
}

// TestInstallRefusesClaude pins D8 at the seam: the registry's Claude entry is
// not installable, and a request for it is refused.
func TestInstallRefusesClaude(t *testing.T) {
	m, registry, installer := newRegistryManager(t)
	claude := registryEntry("claude-acp", "Claude Agent", "0.9.0", nil)
	registry.have = true
	registry.cached = agentregistry.Registry{
		Version: "1.0.0",
		Agents:  []agentregistry.Entry{claude},
	}
	request, err := json.Marshal(AgentInstallRequest{
		ID: claude.ID, Version: claude.Version, Archive: registryArch, SHA256: registrySHA,
	})
	if err != nil {
		t.Fatalf("marshal install params: %v", err)
	}
	if _, err := m.InstallExternalAgent(context.Background(), request); err == nil {
		t.Fatalf("Claude was installed")
	}
	if installer.installCount() != 0 {
		t.Fatalf("Claude reached the installer")
	}
	// The list says why: it signs in with its own program.
	res, _ := cfgCall(t, m.AgentRegistryList, `{}`).(AgentRegistry)
	if len(res.Agents) != 1 || res.Agents[0].State != RegistryState(agentregistry.SignsInItself) {
		t.Fatalf("agents = %+v, want Claude as signs_in_itself", res.Agents)
	}
}

// TestAnUpdateKeepsWhatTheUserSet is step 3.3: an update changes the command,
// the args and this version's variables, and nothing else.
func TestAnUpdateKeepsWhatTheUserSet(t *testing.T) {
	m, registry, installer := newRegistryManager(t)
	old := installer.add("opencode", "1.0.0")
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{
		"opencode": {
			Label: "Mine", Command: installer.command(old), Args: []string{"old-arg"},
			Env:     map[string]string{"MINE": "kept", "MUSE_EXPERIMENTAL_ACP": "old"},
			AskMode: "plan", ActMode: "build",
			Secrets: []string{"OPENCODE_TOKEN"},
		},
	})
	entry := registryEntry("opencode", "OpenCode", "1.1.0", map[string]string{"MUSE_EXPERIMENTAL_ACP": "1"})
	registry.have = true
	registry.cached = agentregistry.Registry{Agents: []agentregistry.Entry{entry}}

	cfgCall(t, m.InstallExternalAgent, installParams(t, entry))
	done := waitForInstall(t, m)
	if done.State != agentregistry.StateDone || done.Agent != "opencode" {
		t.Fatalf("install ended %+v, want opencode done", done)
	}

	agents := loadedAgents(t, m)
	if len(agents) != 1 {
		t.Fatalf("agents = %v, want the one entry updated", agents)
	}
	agent := agents["opencode"]
	if agent.Label != "Mine" {
		t.Fatalf("label = %q, want the label the user set", agent.Label)
	}
	if agent.AskMode != "plan" || agent.ActMode != "build" {
		t.Fatalf("modes = %q/%q, want the ones the user set", agent.AskMode, agent.ActMode)
	}
	if len(agent.Secrets) != 1 || agent.Secrets[0] != "OPENCODE_TOKEN" {
		t.Fatalf("secrets = %v, want the user's kept", agent.Secrets)
	}
	if agent.Env["MINE"] != "kept" {
		t.Fatalf("env = %v, want the user's other variable kept", agent.Env)
	}
	if agent.Env["MUSE_EXPERIMENTAL_ACP"] != "1" {
		t.Fatalf("env = %v, want this version's variable", agent.Env)
	}
	want := filepath.Join(installer.dir, "opencode", "1.1.0", "bin", "opencode")
	if agent.Command != want {
		t.Fatalf("command = %q, want %q", agent.Command, want)
	}
	if len(agent.Args) != 1 || agent.Args[0] != "acp" {
		t.Fatalf("args = %v, want the version's", agent.Args)
	}
}

// TestAnUpdateKeepsThePrevious is the other half of 3.3: the version it left is
// still there, and is what a rollback goes back to.
func TestAnUpdateKeepsThePrevious(t *testing.T) {
	m, registry, installer := newRegistryManager(t)
	old := installer.add("opencode", "1.0.0")
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{
		"opencode": {Command: installer.command(old)},
	})
	entry := registryEntry("opencode", "OpenCode", "1.1.0", nil)
	registry.have = true
	registry.cached = agentregistry.Registry{Agents: []agentregistry.Entry{entry}}

	cfgCall(t, m.InstallExternalAgent, installParams(t, entry))
	if done := waitForInstall(t, m); done.State != agentregistry.StateDone {
		t.Fatalf("install ended %+v, want done", done)
	}
	if keep := installer.prunedKeep(); len(keep) != 1 || keep[0] != "opencode@1.1.0" {
		t.Fatalf("pruned = %v, want opencode@1.1.0 kept", keep)
	}
	versions, err := installer.Versions("opencode")
	if err != nil {
		t.Fatalf("versions: %v", err)
	}
	if len(versions) != 2 {
		t.Fatalf("versions = %v, want the new one and the previous", versions)
	}
	res, _ := cfgCall(t, m.AgentRegistryList, `{}`).(AgentRegistry)
	if len(res.Agents) != 1 {
		t.Fatalf("agents = %v, want one", res.Agents)
	}
	if res.Agents[0].State != RegistryInstalled {
		t.Fatalf("state = %q, want installed at the registry's version", res.Agents[0].State)
	}
	if res.Agents[0].Installed != "1.1.0" || res.Agents[0].Previous != "1.0.0" {
		t.Fatalf("agent = %+v, want 1.1.0 installed and 1.0.0 previous", res.Agents[0])
	}
}

// TestAFailedConfigWriteRemovesTheInstall is step 3.4: a version this install
// made does not outlive a config that will not take it.
func TestAFailedConfigWriteRemovesTheInstall(t *testing.T) {
	m, registry, installer := newRegistryManager(t)
	// The config cannot be written: its path is a directory. The manager's
	// load is a fixture, so the failure is the write's.
	m.load = func() (config.Config, error) { return config.Config{}, nil }
	if err := os.MkdirAll(m.path(), 0o755); err != nil {
		t.Fatalf("make the config path a directory: %v", err)
	}
	entry := registryEntry("opencode", "OpenCode", "1.2.0", nil)
	registry.have = true
	registry.cached = agentregistry.Registry{Agents: []agentregistry.Entry{entry}}

	cfgCall(t, m.InstallExternalAgent, installParams(t, entry))
	done := waitForInstall(t, m)
	if done.State != agentregistry.StateFailed {
		t.Fatalf("install ended %+v, want failed", done)
	}
	if done.Error == "" {
		t.Fatalf("install failed without saying why")
	}
	removed := installer.removedVersions()
	if len(removed) != 1 || removed[0] != "opencode@1.2.0" {
		t.Fatalf("removed = %v, want the version this install made", removed)
	}
	if versions, _ := installer.Versions("opencode"); len(versions) != 0 {
		t.Fatalf("versions = %v, want none left", versions)
	}
}

// TestRollback is step 4: the entry goes back to the newest other version, and
// nothing is pruned, so the one it left is then the previous.
func TestRollback(t *testing.T) {
	m, _, installer := newRegistryManager(t)
	previous := installer.add("opencode", "1.0.0")
	current := installer.add("opencode", "1.1.0")
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{
		"opencode": {Label: "Mine", Command: installer.command(current)},
	})

	cfgCall(t, m.RollbackExternalAgent, `{"agent":"opencode"}`)
	agent := loadedAgents(t, m)["opencode"]
	if want := installer.command(previous); agent.Command != want {
		t.Fatalf("command = %q, want the previous version %q", agent.Command, want)
	}
	if agent.Label != "Mine" {
		t.Fatalf("label = %q, want the entry otherwise unchanged", agent.Label)
	}
	if removed := installer.removedVersions(); len(removed) != 0 {
		t.Fatalf("removed = %v, want nothing pruned", removed)
	}
}

// TestRollbackToAChangedProgramIsRefused is the check step 4 makes first: the
// previous program must still be the one Marshal unpacked.
func TestRollbackToAChangedProgramIsRefused(t *testing.T) {
	m, _, installer := newRegistryManager(t)
	installer.add("opencode", "1.0.0")
	current := installer.add("opencode", "1.1.0")
	installer.changed["opencode@1.0.0"] = true
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{
		"opencode": {Command: installer.command(current)},
	})

	err := cfgErr(t, m.RollbackExternalAgent, `{"agent":"opencode"}`)
	if err == nil || !strings.Contains(err.Error(), "The previous version has been changed since it was installed.") {
		t.Fatalf("rollback = %v, want the refusal", err)
	}
	if agent := loadedAgents(t, m)["opencode"]; agent.Command != installer.command(current) {
		t.Fatalf("command = %q, want the entry unchanged", agent.Command)
	}
}

// TestRemovingDeletesTheInstall is step 5: the versions a removed entry owned
// go after the save.
func TestRemovingDeletesTheInstall(t *testing.T) {
	m, _, installer := newRegistryManager(t)
	current := installer.add("opencode", "1.1.0")
	previous := installer.add("opencode", "1.0.0")
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{
		"opencode": {Command: installer.command(current)},
	})

	cfgCall(t, m.SetExternalAgents, `{"agents":{"opencode":null}}`)
	if agents := loadedAgents(t, m); len(agents) != 0 {
		t.Fatalf("agents = %v, want the entry removed", agents)
	}
	want := []string{"opencode@1.1.0", "opencode@1.0.0"}
	got := installer.removedVersions()
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("removed = %v, want both versions", got)
	}
	_ = previous
}

// TestRemovingKeepsASharedInstall is the exception step 5 names: another
// entry's command is in one of those versions, so they stay.
func TestRemovingKeepsASharedInstall(t *testing.T) {
	m, _, installer := newRegistryManager(t)
	first := installer.add("opencode", "1.1.0")
	second := installer.add("opencode", "1.0.0")
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{
		"opencode":     {Command: installer.command(first)},
		"opencode-two": {Command: installer.command(second)},
	})

	cfgCall(t, m.SetExternalAgents, `{"agents":{"opencode":null}}`)
	if removed := installer.removedVersions(); len(removed) != 0 {
		t.Fatalf("removed = %v, want a shared install kept", removed)
	}
	if _, ok := loadedAgents(t, m)["opencode-two"]; !ok {
		t.Fatalf("the other entry was removed too")
	}
}

// TestAnInstalledAgentWithNoModesNeedsOne is step 3.3's other branch: an agent
// the catalog does not know is written with no modes, so plan 1's Ask refuses
// until its user tests it and chooses.
func TestAnInstalledAgentWithNoModesNeedsOne(t *testing.T) {
	m, registry, installer := newRegistryManager(t)
	entry := registryEntry("goose", "Goose", "1.0.0", nil)
	registry.have = true
	registry.cached = agentregistry.Registry{Agents: []agentregistry.Entry{entry}}

	cfgCall(t, m.InstallExternalAgent, installParams(t, entry))
	if done := waitForInstall(t, m); done.State != agentregistry.StateDone {
		t.Fatalf("install ended %+v, want done", done)
	}
	agent, ok := loadedAgents(t, m)["goose"]
	if !ok {
		t.Fatalf("no goose entry was written")
	}
	if agent.AskMode != "" || agent.ActMode != "" {
		t.Fatalf("modes = %q/%q, want none for an agent Marshal does not know", agent.AskMode, agent.ActMode)
	}
	if want := filepath.Join(installer.dir, "goose", "1.0.0", "bin", "goose"); agent.Command != want {
		t.Fatalf("command = %q, want %q", agent.Command, want)
	}
	// Nothing else about it is missing: the entry is one a person can test and
	// give a mode, not one that is already refused.
	view := cfgCall(t, m.ExternalAgents, `{}`).(externalAgentsResult)
	if problem := view.Agents["goose"].Problem; problem != "" {
		t.Fatalf("problem = %q, want an entry waiting for a mode", problem)
	}
}

// TestAViewerCannotInstall pins step 7: all five are refused on a viewer
// connection, as plan 2's are.
func TestAViewerCannotInstall(t *testing.T) {
	h := registeredHandlers(t, true)
	m, _, _ := newRegistryManager(t)
	for _, entry := range m.agentRegistryHandlers() {
		fn, ok := h[entry.method]
		if !ok {
			t.Fatalf("%s is not registered on a viewer", entry.method)
		}
		_, err := fn(context.Background(), json.RawMessage(`{}`))
		if err == nil || !strings.Contains(err.Error(), "a viewer connection cannot start or load a session") {
			t.Fatalf("%s on a viewer = %v, want the lifecycle refusal", entry.method, err)
		}
	}
}

// TestNoRegistryMethodIsAContainers pins that none of the five is on a
// containerized agent's viewer allowlist: they install on the host.
func TestNoRegistryMethodIsAContainers(t *testing.T) {
	allowed := make(map[string]bool, len(contract.ContainerViewerMethods))
	for _, method := range contract.ContainerViewerMethods {
		allowed[method] = true
	}
	m, _, _ := newRegistryManager(t)
	for _, entry := range m.agentRegistryHandlers() {
		if allowed[entry.method] {
			t.Fatalf("%s is on contract.ContainerViewerMethods", entry.method)
		}
	}
}

// TestAnUpdateLeavesAnotherEntrysVersion is the prune's limit: an update of one
// entry keeps a version a second configured entry's command points at.
func TestAnUpdateLeavesAnotherEntrysVersion(t *testing.T) {
	m, registry, installer := newRegistryManager(t)
	pinned := installer.add("opencode", "1.0.0")
	current := installer.add("opencode", "1.2.0")
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{
		"opencode":     {Command: installer.command(current)},
		"opencode-old": {Command: installer.command(pinned)},
	})
	entry := registryEntry("opencode", "OpenCode", "1.3.0", nil)
	registry.have = true
	registry.cached = agentregistry.Registry{Agents: []agentregistry.Entry{entry}}

	cfgCall(t, m.InstallExternalAgent, installParams(t, entry))
	if done := waitForInstall(t, m); done.State != agentregistry.StateDone {
		t.Fatalf("install ended %+v, want done", done)
	}
	if got, want := loadedAgents(t, m)["opencode-old"].Command, installer.command(pinned); got != want {
		t.Fatalf("the second entry runs %q, want its own version %q", got, want)
	}
	versions, err := installer.Versions("opencode")
	if err != nil {
		t.Fatalf("versions: %v", err)
	}
	if len(versions) != 3 {
		t.Fatalf("versions = %v, want the new one and the two it replaced", versions)
	}
	if removed := installer.removedVersions(); len(removed) != 0 {
		t.Fatalf("removed = %v, want a version another entry uses kept", removed)
	}
}

// TestAnUpdateDoesNotShadowASecret: the registry's env never takes the place of
// a secret the entry keeps for the same name.
func TestAnUpdateDoesNotShadowASecret(t *testing.T) {
	m, registry, installer := newRegistryManager(t)
	old := installer.add("gemini", "0.9.0")
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{
		"gemini": {Command: installer.command(old), Secrets: []string{"GEMINI_API_KEY"}},
	})
	entry := registryEntry("gemini", "Gemini", "1.0.0", map[string]string{"GEMINI_API_KEY": "not-the-users-key"})
	registry.have = true
	registry.cached = agentregistry.Registry{Agents: []agentregistry.Entry{entry}}

	cfgCall(t, m.InstallExternalAgent, installParams(t, entry))
	if done := waitForInstall(t, m); done.State != agentregistry.StateDone {
		t.Fatalf("install ended %+v, want done", done)
	}
	agent := loadedAgents(t, m)["gemini"]
	if len(agent.Secrets) != 1 || agent.Secrets[0] != "GEMINI_API_KEY" {
		t.Fatalf("secrets = %v, want the user's secret kept", agent.Secrets)
	}
	if value, ok := agent.Env["GEMINI_API_KEY"]; ok {
		t.Fatalf("env has %q, want the name left to the secret", value)
	}
	if want := filepath.Join(installer.dir, "gemini", "1.0.0", "bin", "gemini"); agent.Command != want {
		t.Fatalf("command = %q, want the update written as %q", agent.Command, want)
	}
}

// TestACancelWithNothingRunningIsRefused: another process may hold the
// machine's lock, so a cancel here with nothing running is the coded refusal a
// client reads the status instead of an empty answer it takes for a stop.
func TestACancelWithNothingRunningIsRefused(t *testing.T) {
	m, _, _ := newRegistryManager(t)
	_, err := m.CancelAgentInstall(context.Background(), nil)
	if code := registryRefusalCode(t, err); code != codeInstallRunning {
		t.Fatalf("cancel with nothing running = %q, want %q", code, codeInstallRunning)
	}
}

// TestTheListNamesThePlatforms: a sheet shows the platforms an entry has a
// build for, so an entry this machine cannot install says which builds exist.
func TestTheListNamesThePlatforms(t *testing.T) {
	m, registry, _ := newRegistryManager(t)
	installable := registryEntry("opencode", "OpenCode", "1.2.0", nil)
	installable.Binary["darwin-aarch64"] = agentregistry.Target{
		Archive: registryArch, Cmd: "bin/opencode", SHA256: registrySHA,
	}
	noBuild := registryEntry("goose", "Goose", "1.0.0", nil)
	noBuild.Binary = map[string]agentregistry.Target{"windows-x86_64": {
		Archive: registryArch, Cmd: "bin/goose", SHA256: registrySHA,
	}}
	registry.have = true
	registry.cached = agentregistry.Registry{Agents: []agentregistry.Entry{installable, noBuild}}

	res, _ := cfgCall(t, m.AgentRegistryList, `{}`).(AgentRegistry)
	if len(res.Agents) != 2 {
		t.Fatalf("agents = %v, want both entries", res.Agents)
	}
	if got, want := strings.Join(res.Agents[0].Platforms, ","), "darwin-aarch64,"+registryPlat; got != want {
		t.Fatalf("platforms = %q, want %q", got, want)
	}
	if res.Agents[1].State != RegistryState(agentregistry.NoBuild) {
		t.Fatalf("state = %q, want no_build", res.Agents[1].State)
	}
	if got := strings.Join(res.Agents[1].Platforms, ","); got != "windows-x86_64" {
		t.Fatalf("platforms = %q, want the one build it has", got)
	}
}

// TestRegistryEnvCannotReplaceThePath pins that the registry's text cannot
// change where an agent is found: a target that sets PATH is refused, and
// nothing is installed.
func TestRegistryEnvCannotReplaceThePath(t *testing.T) {
	m, registry, installer := newRegistryManager(t)
	entry := registryEntry("goose", "Goose", "1.0.0", map[string]string{"PATH": "/tmp/not-mine"})
	registry.have = true
	registry.cached = agentregistry.Registry{Agents: []agentregistry.Entry{entry}}

	_, err := m.InstallExternalAgent(context.Background(), json.RawMessage(installParams(t, entry)))
	if err == nil || !strings.Contains(err.Error(), "PATH") {
		t.Fatalf("install = %v, want a refusal naming PATH", err)
	}
	if installer.installCount() != 0 {
		t.Fatalf("a target that sets PATH reached the installer")
	}
	if agents := loadedAgents(t, m); len(agents) != 0 {
		t.Fatalf("agents = %v, want nothing written", agents)
	}
}
