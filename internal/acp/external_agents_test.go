package acp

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

	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/extagent"
	"marshal/internal/trust"
	"marshal/web/bridge/contract"
)

// fakeAgentSecrets is a key store that never opens a keychain. forbid makes
// every call a test failure, which is how a test proves a path opened nothing.
type fakeAgentSecrets struct {
	t      *testing.T
	forbid bool

	mu      sync.Mutex
	values  map[string]string // "agent:NAME" -> value
	deleted []string          // "agent:NAME"
	onSet   func(agent, name string)
}

func newFakeAgentSecrets(t *testing.T) *fakeAgentSecrets {
	return &fakeAgentSecrets{t: t, values: map[string]string{}}
}

func (f *fakeAgentSecrets) callsAllowed(method string) bool {
	if f.forbid {
		f.t.Errorf("%s was called; this path must not touch the key store", method)
		return false
	}
	return true
}

func (f *fakeAgentSecrets) Values(agent string, names []string) ([]string, error) {
	if !f.callsAllowed("Values") {
		return nil, errors.New("the key store was not to be opened")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(names))
	for _, name := range names {
		value, ok := f.values[agent+":"+name]
		if !ok {
			return nil, errors.New(name + " is not set")
		}
		out = append(out, name+"="+value)
	}
	return out, nil
}

func (f *fakeAgentSecrets) Set(agent, name, value string) error {
	if !f.callsAllowed("Set") {
		return errors.New("the key store was not to be opened")
	}
	if f.onSet != nil {
		f.onSet(agent, name)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.values[agent+":"+name] = value
	return nil
}

func (f *fakeAgentSecrets) Delete(agent, name string) error {
	if !f.callsAllowed("Delete") {
		return errors.New("the key store was not to be opened")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, agent+":"+name)
	delete(f.values, agent+":"+name)
	return nil
}

func (f *fakeAgentSecrets) deletedNames() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := append([]string{}, f.deleted...)
	sort.Strings(out)
	return out
}

// newExternalAgentsManager builds a manager over a temp home whose
// machine-facing dependencies are fixtures: no keychain, no PATH lookup, no
// program started, and the allow-list in a temp data directory.
func newExternalAgentsManager(t *testing.T) (*ConfigManager, *fakeAgentSecrets) {
	t.Helper()
	m := newConfigTestManager(t)
	secrets := newFakeAgentSecrets(t)
	m.secrets = secrets
	m.detect = func() []extagent.Detected { return nil }
	m.probeAgent = func(context.Context, string, config.ExternalAgentConfig, []string) (extagent.ProbeResult, error) {
		return extagent.ProbeResult{}, errors.New("no probe fixture was installed")
	}
	m.projects = trust.NewAgentProjects(filepath.Join(t.TempDir(), "marshal-data"))
	return m, secrets
}

// seedExternalAgents writes agents straight into the user config, so a test can
// arrange what a client cannot write: Env and a stored secret's name.
func seedExternalAgents(t *testing.T, m *ConfigManager, agents map[string]config.ExternalAgentConfig) {
	t.Helper()
	if err := config.SaveUserConfigExternalAgents(m.path(), agents); err != nil {
		t.Fatalf("seed external agents: %v", err)
	}
}

// loadedAgents is the user config's [external_agents] as the manager reads it.
func loadedAgents(t *testing.T, m *ConfigManager) map[string]config.ExternalAgentConfig {
	t.Helper()
	cfg, err := m.load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	return cfg.ExternalAgents
}

// TestExternalAgentsListsNamesNotValues pins the seam's rule: a list names the
// variables an entry sets, and never carries one of their values.
func TestExternalAgentsListsNamesNotValues(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{
		"gemini": {
			Command: "gemini", Args: []string{"--acp"},
			Env:     map[string]string{"TOKEN": "s3cret-value"},
			EnvPass: []string{"SOMETHING"},
			Secrets: []string{"GEMINI_API_KEY"},
		},
	})

	res := cfgCall(t, m.ExternalAgents, `{}`).(externalAgentsResult)
	view, ok := res.Agents["gemini"]
	if !ok {
		t.Fatalf("agents = %v, want gemini", res.Agents)
	}
	if len(view.EnvNames) != 1 || view.EnvNames[0] != "TOKEN" {
		t.Fatalf("envNames = %v, want [TOKEN]", view.EnvNames)
	}
	if len(view.Secrets) != 1 || view.Secrets[0] != "GEMINI_API_KEY" {
		t.Fatalf("secrets = %v, want [GEMINI_API_KEY]", view.Secrets)
	}
	encoded, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal the list: %v", err)
	}
	if strings.Contains(string(encoded), "s3cret-value") {
		t.Fatalf("the list carries a value: %s", encoded)
	}
}

// TestListingDoesNotOpenTheKeychain pins the promise that makes a list safe to
// draw on every visit: it never asks the user for their password.
func TestListingDoesNotOpenTheKeychain(t *testing.T) {
	m, secrets := newExternalAgentsManager(t)
	secrets.forbid = true
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{
		"gemini": {Command: "gemini", Secrets: []string{"GEMINI_API_KEY"}},
	})

	res := cfgCall(t, m.ExternalAgents, `{}`).(externalAgentsResult)
	if got := res.Agents["gemini"].Secrets; len(got) != 1 || got[0] != "GEMINI_API_KEY" {
		t.Fatalf("secrets = %v, want the stored name", got)
	}
}

// TestASecretIsStoredBeforeItIsNamed pins the order a save follows, so a listed
// name always has a value behind it.
func TestASecretIsStoredBeforeItIsNamed(t *testing.T) {
	m, secrets := newExternalAgentsManager(t)
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{
		"gemini": {Command: "gemini"},
	})
	var namedAtStore bool
	secrets.onSet = func(agent, name string) {
		for _, secret := range loadedAgents(t, m)[agent].Secrets {
			if secret == name {
				namedAtStore = true
			}
		}
	}

	cfgCall(t, m.SetExternalAgentSecret, `{"name":"gemini","variable":"GEMINI_API_KEY","value":"v"}`)

	if namedAtStore {
		t.Fatalf("the name was saved before its value was stored")
	}
	if got := loadedAgents(t, m)["gemini"].Secrets; len(got) != 1 || got[0] != "GEMINI_API_KEY" {
		t.Fatalf("secrets on disk = %v, want [GEMINI_API_KEY]", got)
	}
	if secrets.values["gemini:GEMINI_API_KEY"] != "v" {
		t.Fatalf("stored value = %q, want v", secrets.values["gemini:GEMINI_API_KEY"])
	}
}

// TestRemovingAnAgentDeletesItsSecrets pins the cleanup: an entry that is gone
// takes its keys with it.
func TestRemovingAnAgentDeletesItsSecrets(t *testing.T) {
	m, secrets := newExternalAgentsManager(t)
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{
		"gemini": {Command: "gemini", Secrets: []string{"GEMINI_API_KEY", "OTHER_KEY"}},
	})
	secrets.values["gemini:GEMINI_API_KEY"] = "v"

	cfgCall(t, m.SetExternalAgents, `{"agents":{"gemini":null}}`)

	got := secrets.deletedNames()
	want := []string{"gemini:GEMINI_API_KEY", "gemini:OTHER_KEY"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("deleted = %v, want %v", got, want)
	}
	if _, ok := loadedAgents(t, m)["gemini"]; ok {
		t.Fatalf("gemini is still configured after its removal")
	}
}

// TestClaudesSecretIsRefused pins D8: Claude signs in with the user's own
// program, and Marshal offers it no place to put a secret.
func TestClaudesSecretIsRefused(t *testing.T) {
	m, secrets := newExternalAgentsManager(t)
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{
		"claude": {Command: "claude-agent-acp", Program: "claude", ProgramEnv: "CLAUDE_CODE_EXECUTABLE"},
	})

	err := cfgErr(t, m.SetExternalAgentSecret, `{"name":"claude","variable":"ANTHROPIC_API_KEY","value":"v"}`)
	if !strings.Contains(err.Error(), "signs in with its own program") {
		t.Fatalf("error = %v, want the sign-in refusal", err)
	}
	if len(secrets.values) != 0 {
		t.Fatalf("a value was stored for Claude: %v", secrets.values)
	}
}

// TestAViewerCannotSetASecret pins task 4 step 8: a viewer connection answers
// the lifecycle refusal, and a terminal uses `marshal agents`.
func TestAViewerCannotSetASecret(t *testing.T) {
	h := registeredHandlers(t, true)
	fn, ok := h["config/set_external_agent_secret"]
	if !ok {
		t.Fatalf("config/set_external_agent_secret is not registered on a viewer")
	}
	_, err := fn(context.Background(), json.RawMessage(`{"name":"gemini","variable":"GEMINI_API_KEY","value":"v"}`))
	if err == nil || !strings.Contains(err.Error(), "a viewer connection cannot start or load a session") {
		t.Fatalf("set a secret on a viewer = %v, want the lifecycle refusal", err)
	}
}

// TestExternalAgentsReportsAProblem pins why a turn would be refused now,
// without starting anything to find out.
func TestExternalAgentsReportsAProblem(t *testing.T) {
	found := filepath.Join(t.TempDir(), "a-real-program")
	if err := os.WriteFile(found, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write a stand-in program: %v", err)
	}
	cases := []struct {
		name   string
		agent  config.ExternalAgentConfig
		substr string
	}{
		{
			name:   "refused",
			agent:  config.ExternalAgentConfig{Command: "./relative"},
			substr: "must be a name or an absolute path",
		},
		{
			name:   "command",
			agent:  config.ExternalAgentConfig{Command: "marshal-test-no-such-command"},
			substr: "was not found: marshal-test-no-such-command",
		},
		{
			name: "program",
			agent: config.ExternalAgentConfig{
				Command: found, Program: "marshal-test-no-such-program", ProgramEnv: "TEST_PROGRAM",
			},
			substr: "needs the marshal-test-no-such-program program",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, _ := newExternalAgentsManager(t)
			seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{c.name: c.agent})
			res := cfgCall(t, m.ExternalAgents, `{}`).(externalAgentsResult)
			if got := res.Agents[c.name].Problem; !strings.Contains(got, c.substr) {
				t.Fatalf("problem = %q, want it to contain %q", got, c.substr)
			}
		})
	}
}

// TestDetectedLeavesOutWhatIsConfigured pins the list's dedup: an agent already
// configured is not offered again as something to add.
func TestDetectedLeavesOutWhatIsConfigured(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{
		"mine": {Command: "gemini", Args: []string{"--acp"}},
	})
	m.detect = func() []extagent.Detected {
		return []extagent.Detected{
			{Known: extagent.Known{ID: "gemini", Title: "Gemini CLI", Command: "gemini"}},
			{Known: extagent.Known{ID: "codex", Title: "Codex", Command: "codex-acp"}},
		}
	}

	res := cfgCall(t, m.ExternalAgents, `{}`).(externalAgentsResult)
	if len(res.Detected) != 1 || res.Detected[0].ID != "codex" {
		t.Fatalf("detected = %v, want only codex", res.Detected)
	}
}

// TestSetExternalAgentsMergesAndDeletes pins the merge rule: a present entry
// overwrites only the fields it names, and a null removes.
func TestSetExternalAgentsMergesAndDeletes(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	cfgCall(t, m.SetExternalAgents, `{"agents":{"gemini":{"command":"gemini","args":["--acp"],"askMode":"plan"},"codex":{"command":"codex-acp"}}}`)
	cfgCall(t, m.SetExternalAgents, `{"agents":{"gemini":{"askMode":"default"},"codex":null}}`)

	agents := loadedAgents(t, m)
	if _, ok := agents["codex"]; ok {
		t.Fatalf("codex survived its removal: %v", agents)
	}
	gemini := agents["gemini"]
	if gemini.Command != "gemini" || len(gemini.Args) != 1 || gemini.Args[0] != "--acp" {
		t.Fatalf("gemini lost fields the write did not name: %+v", gemini)
	}
	if gemini.AskMode != "default" {
		t.Fatalf("askMode = %q, want default", gemini.AskMode)
	}
}

// TestSetExternalAgentsRefusesEnv pins that a value cannot reach the config
// through a save: only config/set_external_agent_secret writes one.
func TestSetExternalAgentsRefusesEnv(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	err := cfgErr(t, m.SetExternalAgents, `{"agents":{"x":{"command":"sh","env":{"A":"b"}}}}`)
	if !strings.Contains(err.Error(), "env is not accepted here") {
		t.Fatalf("error = %v, want the env refusal", err)
	}
	if _, ok := loadedAgents(t, m)["x"]; ok {
		t.Fatalf("a refused entry was saved")
	}
}

// TestSetExternalAgentsKeepsEnvOnDisk pins the save's rule: an entry already on
// disk keeps its Env when the one given has none.
func TestSetExternalAgentsKeepsEnvOnDisk(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{
		"gemini": {Command: "gemini", Env: map[string]string{"A": "b"}},
	})
	cfgCall(t, m.SetExternalAgents, `{"agents":{"gemini":{"label":"Renamed"}}}`)

	gemini := loadedAgents(t, m)["gemini"]
	if gemini.Label != "Renamed" {
		t.Fatalf("label = %q, want Renamed", gemini.Label)
	}
	if gemini.Env["A"] != "b" {
		t.Fatalf("env = %v, want A=b kept", gemini.Env)
	}

	// The save path itself keeps it, for a caller that hands the section over
	// without ever having seen the file.
	if err := config.SaveUserConfigExternalAgents(m.path(), map[string]config.ExternalAgentConfig{
		"gemini": {Command: "gemini", Label: "Again"},
	}); err != nil {
		t.Fatalf("save without env: %v", err)
	}
	if gemini := loadedAgents(t, m)["gemini"]; gemini.Env["A"] != "b" || gemini.Label != "Again" {
		t.Fatalf("the direct save lost the entry's env: %+v", gemini)
	}
}

// TestOneBadEntrySavesNone pins the all-or-nothing rule of a multi-entry write.
func TestOneBadEntrySavesNone(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	err := cfgErr(t, m.SetExternalAgents, `{"agents":{"good":{"command":"sh"},"bad":{}}}`)
	if !strings.Contains(err.Error(), "has no command") {
		t.Fatalf("error = %v, want the missing-command refusal", err)
	}
	if agents := loadedAgents(t, m); len(agents) != 0 {
		t.Fatalf("entries were saved beside a bad one: %v", agents)
	}
}

// TestProbeUsesTheStoredEnv pins that a test of an edit is a test of what would
// run: the config given whole has the stored entry's Env, which never crosses
// the seam.
func TestProbeUsesTheStoredEnv(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{
		"gemini": {Command: "gemini", Args: []string{"--acp"}, Env: map[string]string{"FOO": "bar"}},
	})
	var seen config.ExternalAgentConfig
	m.probeAgent = func(_ context.Context, name string, cfg config.ExternalAgentConfig, _ []string) (extagent.ProbeResult, error) {
		seen = cfg
		return extagent.ProbeResult{Name: "gemini-acp"}, nil
	}

	answer := cfgCall(t, m.ProbeExternalAgent, `{"config":{"command":"gemini","args":["--acp"],"askMode":"plan"}}`).(agentProbeAnswer)
	if answer.Name != "gemini-acp" {
		t.Fatalf("name = %q, want gemini-acp", answer.Name)
	}
	if seen.Env["FOO"] != "bar" {
		t.Fatalf("env = %v, want the stored FOO=bar", seen.Env)
	}
	if seen.AskMode != "plan" {
		t.Fatalf("askMode = %q, want the given plan", seen.AskMode)
	}

	// The same answer by name.
	cfgCall(t, m.ProbeExternalAgent, `{"name":"gemini"}`)
	if seen.Env["FOO"] != "bar" {
		t.Fatalf("env by name = %v, want the stored FOO=bar", seen.Env)
	}
}

// TestASecondProbeIsRefused pins that one test runs at a time.
func TestASecondProbeIsRefused(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{
		"gemini": {Command: "gemini"},
	})
	inside := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	m.probeAgent = func(context.Context, string, config.ExternalAgentConfig, []string) (extagent.ProbeResult, error) {
		close(inside)
		<-release
		return extagent.ProbeResult{Name: "first"}, nil
	}
	go func() {
		defer close(done)
		_, _ = m.ProbeExternalAgent(context.Background(), json.RawMessage(`{"name":"gemini"}`))
	}()
	<-inside

	second := cfgCall(t, m.ProbeExternalAgent, `{"name":"gemini"}`).(agentProbeAnswer)
	if second.Error != "another test is running" {
		t.Fatalf("second test = %+v, want the busy answer", second)
	}
	close(release)
	<-done
}

// TestAllowAndRevokeAProject pins D5's permission: it is given and taken back
// for one root, and the list reports it.
func TestAllowAndRevokeAProject(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	root := t.TempDir()

	cfgCall(t, m.AllowExternalAgents, `{"root":"`+root+`","allowed":true}`)
	res := cfgCall(t, m.ExternalAgents, `{"root":"`+root+`"}`).(externalAgentsResult)
	if !res.Allowed {
		t.Fatalf("allowed = false after it was given")
	}
	if len(res.Projects) != 1 || res.Projects[0] != trust.Canonicalize(root) {
		t.Fatalf("projects = %v, want [%s]", res.Projects, trust.Canonicalize(root))
	}

	cfgCall(t, m.AllowExternalAgents, `{"root":"`+root+`","allowed":false}`)
	res = cfgCall(t, m.ExternalAgents, `{"root":"`+root+`"}`).(externalAgentsResult)
	if res.Allowed {
		t.Fatalf("allowed = true after it was taken back")
	}
	if len(res.Projects) != 0 {
		t.Fatalf("projects = %v, want none", res.Projects)
	}

	// A relative root is invalid params: the caller gives the project's root.
	if err := cfgErr(t, m.AllowExternalAgents, `{"root":"relative/path","allowed":true}`); !strings.Contains(err.Error(), "root must be an absolute path") {
		t.Fatalf("relative root = %v, want invalid params", err)
	}
}

// TestAViewerCannotAllow pins task 4 step 8 for the permission: a viewer cannot
// give it, so no browser's session screen widens what an agent may do.
func TestAViewerCannotAllow(t *testing.T) {
	h := registeredHandlers(t, true)
	for _, method := range []string{"config/allow_external_agents", "config/set_external_agents", "config/probe_external_agent", "config/external_agents"} {
		fn, ok := h[method]
		if !ok {
			t.Fatalf("%s is not registered on a viewer", method)
		}
		_, err := fn(context.Background(), json.RawMessage(`{"root":"/tmp","allowed":true}`))
		if err == nil || !strings.Contains(err.Error(), "a viewer connection cannot start or load a session") {
			t.Fatalf("%s on a viewer = %v, want the lifecycle refusal", method, err)
		}
	}
}

// TestNoExternalAgentMethodIsAContainers pins that none of the five is on a
// containerized agent's viewer allowlist: they name programs on the host.
func TestNoExternalAgentMethodIsAContainers(t *testing.T) {
	allowed := make(map[string]bool, len(contract.ContainerViewerMethods))
	for _, method := range contract.ContainerViewerMethods {
		allowed[method] = true
	}
	m, _ := newExternalAgentsManager(t)
	for _, entry := range m.externalAgentHandlers() {
		if allowed[entry.method] {
			t.Fatalf("%s is on contract.ContainerViewerMethods", entry.method)
		}
	}
}

// TestAProbeRemembersTheAgentsOptions: a test of a named entry fills its
// remembered options, config/external_agents reports them, and removing the
// entry removes them.
func TestAProbeRemembersTheAgentsOptions(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{
		"claude": {Command: "claude", Args: []string{"--acp"}},
	})
	m.probeAgent = func(context.Context, string, config.ExternalAgentConfig, []string) (extagent.ProbeResult, error) {
		return extagent.ProbeResult{
			Name: "claude",
			Options: []acpwire.AgentOption{
				{ID: "model", Category: "model", Name: "Model", Values: []acpwire.AgentOptionValue{
					{Value: "opus", Name: "Opus", Description: "Most capable"},
				}},
			},
		}, nil
	}

	cfgCall(t, m.ProbeExternalAgent, `{"name":"claude"}`)
	answer := cfgCall(t, m.ExternalAgents, `{}`).(externalAgentsResult)
	view := answer.Agents["claude"]
	if len(view.Options) != 1 || view.Options[0].ID != "model" {
		t.Fatalf("entry options = %+v, want the remembered model", view.Options)
	}
	if view.Options[0].Values[0].Description != "Most capable" {
		t.Errorf("the remembered description was lost: %+v", view.Options[0].Values)
	}

	// A different command hides them.
	cfgCall(t, m.SetExternalAgents, `{"agents":{"claude":{"command":"claude-next"}}}`)
	answer = cfgCall(t, m.ExternalAgents, `{}`).(externalAgentsResult)
	if opts := answer.Agents["claude"].Options; len(opts) != 0 {
		t.Fatalf("a changed command still reported %+v", opts)
	}
	// Changing it back brings the record back, since the stored command
	// matches again, and removing the entry removes it.
	cfgCall(t, m.SetExternalAgents, `{"agents":{"claude":{"command":"claude"}}}`)
	answer = cfgCall(t, m.ExternalAgents, `{}`).(externalAgentsResult)
	if len(answer.Agents["claude"].Options) != 1 {
		t.Fatalf("the record did not come back: %+v", answer.Agents["claude"].Options)
	}
	cfgCall(t, m.SetExternalAgents, `{"agents":{"claude":null}}`)
	if got := m.seen.Get("claude", "claude", []string{"--acp"}); len(got) != 0 {
		t.Fatalf("a removed entry kept its remembered options: %+v", got)
	}
	// A write may not set options back.
	if err := cfgErr(t, m.SetExternalAgents, `{"agents":{"claude":{"command":"claude","options":[]}}}`); err == nil {
		t.Fatal("a write setting options was accepted")
	}
}

// TestExternalAgentsSayWhetherTheyPlan: the list says which agents can run a
// thread, and why the others cannot.
func TestExternalAgentsSayWhetherTheyPlan(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	bin := t.TempDir()
	for _, name := range []string{"claude-agent-acp", "codex-acp", "mystery"} {
		path := filepath.Join(bin, name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	installer := newFakeAgentInstaller(t)
	m.installer = installer
	old := installer.add("claude-agent-acp", "0.119.1")
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{
		"claude":  {Command: "claude-agent-acp"},
		"codex":   {Command: "codex-acp"},
		"mystery": {Command: "mystery"},
		"old":     {Command: installer.command(old)},
		"gone":    {Command: "claude-agent-acp-gone"},
	})

	res := cfgCall(t, m.ExternalAgents, `{}`).(externalAgentsResult)
	if v := res.Agents["claude"]; !v.Plans || v.PlansProblem != "" {
		t.Fatalf("claude plans = %v, problem = %q; want true and no problem", v.Plans, v.PlansProblem)
	}
	if v := res.Agents["codex"]; v.Plans || v.PlansProblem != "Marshal has not tested planning with this agent yet." {
		t.Fatalf("codex plans = %v, problem = %q", v.Plans, v.PlansProblem)
	}
	if v := res.Agents["mystery"]; v.Plans || v.PlansProblem != "Marshal has not tested planning with this agent yet." {
		t.Fatalf("mystery plans = %v, problem = %q", v.Plans, v.PlansProblem)
	}
	if v := res.Agents["old"]; v.Plans || v.PlansProblem != "Update it: planning needs version 0.119.2 or later." {
		t.Fatalf("old plans = %v, problem = %q", v.Plans, v.PlansProblem)
	}
	if v := res.Agents["gone"]; v.Plans || !strings.Contains(v.PlansProblem, "was not found") {
		t.Fatalf("gone plans = %v, problem = %q", v.Plans, v.PlansProblem)
	}
}

// TestAddingAntigravityGivesItAFolder: an agent Marshal runs from a folder of
// its own is given its main folder, private, when it is added.
func TestAddingAntigravityGivesItAFolder(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	cfgCall(t, m.SetExternalAgents, `{"agents":{"antigravity":{"label":"Antigravity","command":"agy","args":["acp"],"askMode":"default","actMode":"default"}}}`)

	agent := loadedAgents(t, m)["antigravity"]
	want := config.ExternalAgentAccountPath(m.home, "antigravity", config.ExternalAgentMainAccount)
	if agent.Dir != want {
		t.Fatalf("Dir = %q, want %q", agent.Dir, want)
	}
	info, err := os.Stat(want)
	if err != nil {
		t.Fatalf("stat the folder: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Errorf("folder mode = %o, want 700", perm)
	}

	// Removing the entry leaves its folder behind.
	cfgCall(t, m.SetExternalAgents, `{"agents":{"antigravity":null}}`)
	if _, err := os.Stat(want); err != nil {
		t.Fatalf("removing the entry removed its folder: %v", err)
	}
}

// TestAClientCannotChooseTheFolder: a dir a client sends is ignored; Marshal's
// own path is the folder.
func TestAClientCannotChooseTheFolder(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	chosen := filepath.Join(t.TempDir(), "chosen")
	cfgCall(t, m.SetExternalAgents,
		`{"agents":{"antigravity":{"command":"agy","args":["acp"],"askMode":"default","actMode":"default","dir":"`+chosen+`"}}}`)

	agent := loadedAgents(t, m)["antigravity"]
	want := config.ExternalAgentAccountPath(m.home, "antigravity", config.ExternalAgentMainAccount)
	if agent.Dir != want {
		t.Fatalf("Dir = %q, want Marshal's %q", agent.Dir, want)
	}
	if _, err := os.Stat(chosen); err == nil {
		t.Fatalf("the client's folder %q was made", chosen)
	}
}

// TestMainIsNotAnAccountName: an added account of an agent with a folder of
// its own may not take the main folder's name.
func TestMainIsNotAnAccountName(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	cfgCall(t, m.SetExternalAgents, `{"agents":{"antigravity":{"command":"agy","args":["acp"],"askMode":"default","actMode":"default"}}}`)

	err := cfgErr(t, m.SetExternalAgentAccount, `{"name":"antigravity","account":"main"}`)
	if !strings.Contains(err.Error(), "own sign-in") {
		t.Fatalf("error = %v, want it to say main is the agent's own sign-in", err)
	}

	// Another name works, and its folder is the account's own.
	cfgCall(t, m.SetExternalAgentAccount, `{"name":"antigravity","account":"sam","label":"Sam"}`)
	held := loadedAgents(t, m)["antigravity"]
	account, ok := held.Accounts["sam"]
	if !ok {
		t.Fatalf("accounts = %v, want sam", held.Accounts)
	}
	if want := config.ExternalAgentAccountPath(m.home, "antigravity", "sam"); account.Dir != want {
		t.Fatalf("account Dir = %q, want %q", account.Dir, want)
	}
}

// TestProbeOfAnUnsavedAntigravityUsesMainFolder: a test of an agent not added
// yet uses the main folder adding it would give it, so the folder is ready.
func TestProbeOfAnUnsavedAntigravityUsesMainFolder(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	var got config.ExternalAgentConfig
	m.probeAgent = func(_ context.Context, _ string, agent config.ExternalAgentConfig, _ []string) (extagent.ProbeResult, error) {
		got = agent
		return extagent.ProbeResult{Name: "Antigravity"}, nil
	}

	cfgCall(t, m.ProbeExternalAgent, `{"config":{"label":"Antigravity","command":"agy","args":["acp"],"askMode":"default","actMode":"default"}}`)
	want := config.ExternalAgentAccountPath(m.home, "antigravity", config.ExternalAgentMainAccount)
	if got.Dir != want {
		t.Fatalf("probed Dir = %q, want Marshal's main folder %q", got.Dir, want)
	}
}

// TestProbeNamesTheSignInCommand: a test of an agent that needs its sign-in
// says the command that signs it in.
func TestProbeNamesTheSignInCommand(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	dir := config.ExternalAgentAccountPath(m.home, "antigravity", config.ExternalAgentMainAccount)
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{
		"antigravity": {
			Label: "Antigravity", Command: "agy", Args: []string{"acp"},
			AskMode: "default", ActMode: "default", Dir: dir,
		},
	})
	m.probeAgent = func(context.Context, string, config.ExternalAgentConfig, []string) (extagent.ProbeResult, error) {
		return extagent.ProbeResult{NeedsSignIn: true, Error: "Authentication required"}, nil
	}

	answer := cfgCall(t, m.ProbeExternalAgent, `{"name":"antigravity"}`).(agentProbeAnswer)
	if !answer.NeedsSignIn {
		t.Fatalf("the probe did not report the sign-in: %q", answer.Error)
	}
	if !strings.Contains(answer.Error, "Authentication required") {
		t.Errorf("error = %q, want the agent's own words", answer.Error)
	}
	if !strings.Contains(answer.Error, "Sign in with: marshal agents login antigravity") {
		t.Errorf("error = %q, want the sign-in command named", answer.Error)
	}
}

// TestPersonalAgentsAreReported: Antigravity is personal by its maker's terms
// and Claude Agent is not, in both the detected and the configured views.
func TestPersonalAgentsAreReported(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	m.detect = func() []extagent.Detected {
		return extagent.Detect(func(string) (string, error) { return "", os.ErrNotExist })
	}
	res := cfgCall(t, m.ExternalAgents, `{}`).(externalAgentsResult)
	foundAntigravity := false
	for _, detected := range res.Detected {
		if detected.ID == "antigravity" {
			foundAntigravity = true
			if !detected.Personal {
				t.Error("detected antigravity is not personal")
			}
		}
		if detected.ID == "claude" && detected.Personal {
			t.Error("detected claude is personal")
		}
	}
	if !foundAntigravity {
		t.Fatal("antigravity was not detected")
	}

	cfgCall(t, m.SetExternalAgents, `{"agents":{"antigravity":{"command":"agy","args":["acp"],"askMode":"default","actMode":"default"},"claude":{"command":"claude-agent-acp"}}}`)
	res = cfgCall(t, m.ExternalAgents, `{}`).(externalAgentsResult)
	if !res.Agents["antigravity"].Personal {
		t.Error("configured antigravity is not personal")
	}
	if res.Agents["claude"].Personal {
		t.Error("configured claude is personal")
	}
}

// TestAddingAPersonalAgentLimitsItToWhoAddedIt: a write that names an owner for
// a new entry saves that person with the limit on, in the same write.
func TestAddingAPersonalAgentLimitsItToWhoAddedIt(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	cfgCall(t, m.SetExternalAgents, `{"agents":{"antigravity":{"command":"agy","args":["acp"],"askMode":"default","actMode":"default"}},"owners":{"antigravity":"sam@example.com"}}`)

	agent := loadedAgents(t, m)["antigravity"]
	if agent.Person != "sam@example.com" || !agent.OwnerOnly {
		t.Fatalf("antigravity = person %q ownerOnly %v, want sam@example.com and limited", agent.Person, agent.OwnerOnly)
	}
	res := cfgCall(t, m.ExternalAgents, `{}`).(externalAgentsResult)
	if view := res.Agents["antigravity"]; view.Person != "sam@example.com" || !view.OwnerOnly {
		t.Errorf("view = person %q ownerOnly %v, want the owner limit reported", view.Person, view.OwnerOnly)
	}

	// Its owner may turn the limit off, as for any agent.
	cfgCall(t, m.SetExternalAgentAccount, `{"name":"antigravity","ownerOnly":false}`)
	agent = loadedAgents(t, m)["antigravity"]
	if agent.Person != "sam@example.com" || agent.OwnerOnly {
		t.Fatalf("after turning it off: person %q ownerOnly %v", agent.Person, agent.OwnerOnly)
	}
}

// TestAddingItWithNobodyKnownHasNoLimit: without an owner named, a new entry is
// added without the limit.
func TestAddingItWithNobodyKnownHasNoLimit(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	cfgCall(t, m.SetExternalAgents, `{"agents":{"antigravity":{"command":"agy","args":["acp"],"askMode":"default","actMode":"default"}}}`)
	agent := loadedAgents(t, m)["antigravity"]
	if agent.Person != "" || agent.OwnerOnly {
		t.Fatalf("antigravity = person %q ownerOnly %v, want no limit", agent.Person, agent.OwnerOnly)
	}
}

// TestClaudeAgentIsStillOpen: an existing personal entry keeps its owner and is
// not rewritten by a later write, and Claude is not personal at all.
func TestClaudeAgentIsStillOpen(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	if _, ok := func() (extagent.Known, bool) {
		return extagent.CatalogFor("claude-agent-acp")
	}(); !ok {
		t.Fatal("claude-agent-acp is not in the catalog")
	}
	known, _ := extagent.CatalogFor("claude-agent-acp")
	if known.Personal {
		t.Fatal("Claude Agent is marked personal")
	}
	cfgCall(t, m.SetExternalAgents, `{"agents":{"claude":{"command":"claude-agent-acp"}}}`)
	agent := loadedAgents(t, m)["claude"]
	if agent.Person != "" || agent.OwnerOnly {
		t.Fatalf("claude = person %q ownerOnly %v, want it open", agent.Person, agent.OwnerOnly)
	}
}

// TestEditingACommandToAPersonalAgentLimitsIt: an existing entry whose command
// becomes the personal agent's is limited to the person who asked, and an
// entry already personal keeps the ownership its owner last set (including a
// limit turned off).
func TestEditingACommandToAPersonalAgentLimitsIt(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	cfgCall(t, m.SetExternalAgents, `{"agents":{"mine":{"command":"codex-acp","args":["acp"],"askMode":"default","actMode":"default"}}}`)
	if agent := loadedAgents(t, m)["mine"]; agent.OwnerOnly {
		t.Fatalf("a non-personal entry was limited: %+v", agent)
	}
	cfgCall(t, m.SetExternalAgents, `{"agents":{"mine":{"command":"agy","args":["acp"],"askMode":"default","actMode":"default"}},"owners":{"mine":"sam@example.com"}}`)
	agent := loadedAgents(t, m)["mine"]
	if agent.Person != "sam@example.com" || !agent.OwnerOnly {
		t.Fatalf("edited entry = person %q ownerOnly %v, want sam@example.com and limited", agent.Person, agent.OwnerOnly)
	}

	// Its owner turns the limit off, and a later edit of an already-personal
	// entry does not turn it back on.
	cfgCall(t, m.SetExternalAgentAccount, `{"name":"mine","ownerOnly":false}`)
	cfgCall(t, m.SetExternalAgents, `{"agents":{"mine":{"command":"agy","args":["acp","--verbose"],"askMode":"default","actMode":"default"}},"owners":{"mine":"other@example.com"}}`)
	agent = loadedAgents(t, m)["mine"]
	if agent.Person != "sam@example.com" || agent.OwnerOnly {
		t.Fatalf("after edit: person %q ownerOnly %v, want sam@example.com with the limit still off", agent.Person, agent.OwnerOnly)
	}
}
