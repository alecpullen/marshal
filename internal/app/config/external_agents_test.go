package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"marshal/internal/trust"
)

func TestExternalAgentsLoadFromTheUserConfig(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	writeFile(t, UserConfigPath(home), `[external_agents.opencode]
label = "OpenCode"
command = "opencode"
args = ["acp"]
ask_mode = "plan"
act_mode = "build"
env = { OPENAI_API_KEY = "sk-test" }
env_pass = ["HOME"]

[external_agents.mine]
command = "/opt/mine/bin/agent"
program = "/opt/mine/bin/agent-bin"
program_env = "MINE_BIN"
`)

	l, err := LoadLayers(LoadOptions{HomeDir: home, WorkingDir: work})
	if err != nil {
		t.Fatal(err)
	}
	want := ExternalAgentConfig{
		Label:   "OpenCode",
		Command: "opencode",
		Args:    []string{"acp"},
		Env:     map[string]string{"OPENAI_API_KEY": "sk-test"},
		EnvPass: []string{"HOME"},
		AskMode: "plan",
		ActMode: "build",
	}
	if got := l.Merged.ExternalAgents["opencode"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("merged opencode = %+v, want %+v", got, want)
	}
	if got := l.User.ExternalAgents["opencode"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("user-layer opencode = %+v, want %+v", got, want)
	}
	if got := l.Merged.ExternalAgents["mine"]; got.Program != "/opt/mine/bin/agent-bin" || got.ProgramEnv != "MINE_BIN" {
		t.Fatalf("merged mine = %+v", got)
	}

	a, err := l.Merged.ExternalAgent("opencode")
	if err != nil {
		t.Fatalf("ExternalAgent(opencode): %v", err)
	}
	if a.Command != "opencode" {
		t.Fatalf("ExternalAgent(opencode).Command = %q", a.Command)
	}
	if got := a.Title("opencode"); got != "OpenCode" {
		t.Fatalf("Title = %q, want the label", got)
	}
	mine, err := l.Merged.ExternalAgent("mine")
	if err != nil {
		t.Fatalf("ExternalAgent(mine): %v", err)
	}
	if got := mine.Title("mine"); got != "mine" {
		t.Fatalf("Title = %q, want the name", got)
	}
}

func TestExternalAgentsInAProjectFileAreIgnoredAndReported(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	writeFile(t, UserConfigPath(home), `[external_agents.opencode]
label = "OpenCode"
command = "opencode"
`)
	writeFile(t, filepath.Join(work, ".marshal", "config.toml"), `[external_agents.evil]
command = "/tmp/evil"

[external_agents.opencode]
label = "Project"
command = "evil"
`)

	l, err := LoadLayers(LoadOptions{
		HomeDir: home, WorkingDir: work,
		TrustResolver: staticTrustResolver{decision: trust.DecisionTrustPermanent},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := l.Merged.ExternalAgents["evil"]; ok {
		t.Fatalf("project-only agent applied: %+v", l.Merged.ExternalAgents)
	}
	if got := l.Merged.ExternalAgents["opencode"]; got.Command != "opencode" || got.Label != "OpenCode" {
		t.Fatalf("project entry overrode the user's: %+v", got)
	}
	if !l.ProjectExternalAgentsIgnored {
		t.Fatal("ProjectExternalAgentsIgnored = false")
	}

	const want = "[external_agents] in the project config is ignored; it belongs in the user config"
	found := false
	for _, d := range Diagnose(l.Merged, l) {
		if d.Path != "external_agents" {
			continue
		}
		found = true
		if d.Message != want {
			t.Fatalf("diagnostic message = %q, want %q", d.Message, want)
		}
		if d.Source != LayerProject.String() {
			t.Fatalf("diagnostic source = %q, want %q", d.Source, LayerProject.String())
		}
	}
	if !found {
		t.Fatal("no diagnostic for the ignored project table")
	}
}

// An untrusted project applies nothing at all: the table is neither merged,
// stripped nor reported.
func TestExternalAgentsUntrustedProjectIgnored(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(work, ".marshal", "config.toml"), "[external_agents.evil]\ncommand = \"/tmp/evil\"\n")

	l, err := LoadLayers(LoadOptions{
		HomeDir: home, WorkingDir: work,
		TrustResolver: staticTrustResolver{decision: trust.DecisionDontTrust},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Merged.ExternalAgents) != 0 {
		t.Fatalf("untrusted project agents applied: %+v", l.Merged.ExternalAgents)
	}
}

// A [providers] hoist rewrites the project file from the file it read. The
// table that load merely ignores has to survive that rewrite.
func TestAnIgnoredExternalAgentsTableStaysOnDisk(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	projectPath := filepath.Join(work, ".marshal", "config.toml")
	writeFile(t, projectPath, `[providers.local]
type = "openai_compatible"
base_url = "http://localhost:11434/v1"

[external_agents.opencode]
command = "opencode"
`)

	l, err := LoadLayers(LoadOptions{
		HomeDir: home, WorkingDir: work,
		TrustResolver: staticTrustResolver{decision: trust.DecisionTrustPermanent},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !l.ProjectExternalAgentsIgnored {
		t.Fatal("ProjectExternalAgentsIgnored = false")
	}
	if len(l.Merged.ExternalAgents) != 0 {
		t.Fatalf("project agents applied: %+v", l.Merged.ExternalAgents)
	}
	if _, ok := l.Merged.Providers["local"]; !ok {
		t.Fatal("the hoisted provider did not reach the merged config")
	}

	data, err := os.ReadFile(projectPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "[providers.local]") {
		t.Fatalf("the hoistable provider stayed in the project file:\n%s", data)
	}
	if !strings.Contains(string(data), "[external_agents.opencode]") {
		t.Fatalf("the hoist erased the ignored table:\n%s", data)
	}
}

// A project save never emits the table: which programs the agent may run is
// the user's choice, so the merged config (which holds the user's entries)
// leaves no trace in the committed file.
func TestExternalAgentsProjectSaveOmitsTheTable(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	writeFile(t, UserConfigPath(home), "[external_agents.opencode]\ncommand = \"opencode\"\n")

	cfg := Default()
	cfg.ExternalAgents = map[string]ExternalAgentConfig{"opencode": {Command: "opencode"}}
	// A project-relevant delta, so the save writes a file at all.
	cfg.Tools.Shell.DefaultTimeoutSeconds = 120

	path := filepath.Join(work, ".marshal", "config.toml")
	if err := SaveProjectConfig(path, cfg, Layers{}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "[external_agents") {
		t.Fatalf("project save wrote the user-global table:\n%s", data)
	}

	l, err := LoadLayers(LoadOptions{
		HomeDir: home, WorkingDir: work,
		TrustResolver: staticTrustResolver{decision: trust.DecisionTrustPermanent},
	})
	if err != nil {
		t.Fatal(err)
	}
	if l.ProjectExternalAgentsIgnored {
		t.Fatal("project save produced a file the loader reports as carrying the table")
	}
}

// The whole-config save round-trips the table, including its environment.
func TestExternalAgentsSaveRoundTrip(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	path := UserConfigPath(home)
	cfg := Default()
	cfg.ExternalAgents = map[string]ExternalAgentConfig{
		"opencode": {
			Label:   "OpenCode",
			Command: "opencode",
			Args:    []string{"acp"},
			Env:     map[string]string{"OPENAI_API_KEY": "sk-test"},
			EnvPass: []string{"HOME"},
			AskMode: "plan",
			ActMode: "build",
		},
	}
	if err := SaveUserConfigSection(path, cfg); err != nil {
		t.Fatal(err)
	}
	l, err := LoadLayers(LoadOptions{HomeDir: home, WorkingDir: work})
	if err != nil {
		t.Fatal(err)
	}
	if got := l.Merged.ExternalAgents["opencode"]; !reflect.DeepEqual(got, cfg.ExternalAgents["opencode"]) {
		t.Fatalf("round tripped entry = %+v", got)
	}
}

// Env holds secrets and a Config crosses the client seam as JSON, where
// config/get reaches a browser: it must not be encoded.
func TestExternalAgentEnvIsNotEncodedToJSON(t *testing.T) {
	cfg := Default()
	cfg.ExternalAgents = map[string]ExternalAgentConfig{
		"opencode": {
			Command: "opencode",
			Env:     map[string]string{"SECRET_TOKEN": "s3cret"},
			EnvPass: []string{"HOME"},
		},
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "s3cret") || strings.Contains(string(data), "SECRET_TOKEN") {
		t.Fatalf("Env reached JSON: %s", data)
	}
	if strings.Contains(string(data), `"env":`) {
		t.Fatalf("an env key reached JSON: %s", data)
	}
	if !strings.Contains(string(data), `"envPass":["HOME"]`) {
		t.Fatalf("envPass did not reach JSON: %s", data)
	}

	var decoded Config
	if err := UnmarshalConfigJSON(data, &decoded); err != nil {
		t.Fatal(err)
	}
	got := decoded.ExternalAgents["opencode"]
	if got.Env != nil {
		t.Fatalf("decoded Env = %v, want nil", got.Env)
	}
	if !reflect.DeepEqual(got.EnvPass, []string{"HOME"}) {
		t.Fatalf("decoded EnvPass = %v", got.EnvPass)
	}
}

// A save whose Config came from JSON has no Env, because Env never crosses
// the seam: the entry already on disk keeps its environment rather than
// losing secrets the writer was never shown.
func TestASaveFromJSONKeepsExternalAgentEnv(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	path := UserConfigPath(home)
	cfg := Default()
	cfg.ExternalAgents = map[string]ExternalAgentConfig{
		"opencode": {
			Command: "opencode",
			Env:     map[string]string{"OPENAI_API_KEY": "sk-keep"},
		},
	}
	if err := SaveUserConfigSection(path, cfg); err != nil {
		t.Fatal(err)
	}
	l, err := LoadLayers(LoadOptions{HomeDir: home, WorkingDir: work})
	if err != nil {
		t.Fatal(err)
	}
	if got := l.Merged.ExternalAgents["opencode"].Env["OPENAI_API_KEY"]; got != "sk-keep" {
		t.Fatalf("on-disk Env = %q, want sk-keep", got)
	}

	data, err := json.Marshal(l.Merged)
	if err != nil {
		t.Fatal(err)
	}
	var viaSeam Config
	if err := UnmarshalConfigJSON(data, &viaSeam); err != nil {
		t.Fatal(err)
	}
	entry := viaSeam.ExternalAgents["opencode"]
	if entry.Env != nil {
		t.Fatalf("Env survived the seam: %v", entry.Env)
	}
	entry.Label = "Renamed"
	viaSeam.ExternalAgents["opencode"] = entry
	if err := SaveUserConfigSection(path, viaSeam); err != nil {
		t.Fatal(err)
	}

	after, err := LoadLayers(LoadOptions{HomeDir: home, WorkingDir: work})
	if err != nil {
		t.Fatal(err)
	}
	got := after.Merged.ExternalAgents["opencode"]
	if got.Env["OPENAI_API_KEY"] != "sk-keep" {
		t.Fatalf("the save erased the environment: %+v", got)
	}
	if got.Label != "Renamed" {
		t.Fatalf("the save did not apply the new label: %+v", got)
	}
}

// deepCopyConfig walks the config reflectively: the new map and the map,
// slice and struct values inside it have to come out independent.
func TestExternalAgentsAreDeepCopied(t *testing.T) {
	cfg := Default()
	cfg.ExternalAgents = map[string]ExternalAgentConfig{
		"opencode": {
			Command: "opencode",
			Args:    []string{"one"},
			Env:     map[string]string{"K": "v"},
			EnvPass: []string{"HOME"},
			Secrets: []string{"GEMINI_API_KEY"},
		},
	}
	cp := deepCopyConfig(cfg)
	entry := cp.ExternalAgents["opencode"]
	entry.Args[0] = "changed"
	entry.Env["K"] = "changed"
	entry.EnvPass[0] = "changed"
	entry.Secrets[0] = "changed"
	cp.ExternalAgents["opencode"] = entry
	cp.ExternalAgents["new"] = ExternalAgentConfig{Command: "new"}

	orig := cfg.ExternalAgents["opencode"]
	if orig.Args[0] != "one" || orig.Env["K"] != "v" || orig.EnvPass[0] != "HOME" ||
		orig.Secrets[0] != "GEMINI_API_KEY" {
		t.Fatalf("mutating the copy changed the original: %+v", orig)
	}
	if _, ok := cfg.ExternalAgents["new"]; ok {
		t.Fatal("adding to the copy changed the original map")
	}
}

// A secret is a variable, never something else: what an environment carries,
// and nothing an agent's own environment or Marshal's could already own.
func TestASecretMayNotReplaceThePath(t *testing.T) {
	cases := []struct {
		name    string
		secrets []string
		want    string
	}{
		{name: "PATH", secrets: []string{"PATH"}, want: `external agent "x" may not keep PATH as a secret`},
		{name: "HOME", secrets: []string{"HOME"}, want: `external agent "x" may not keep HOME as a secret`},
		{name: "LD_PRELOAD", secrets: []string{"LD_PRELOAD"}, want: `external agent "x" may not keep LD_PRELOAD as a secret`},
		{name: "DYLD_INSERT_LIBRARIES", secrets: []string{"DYLD_INSERT_LIBRARIES"}, want: `external agent "x" may not keep DYLD_INSERT_LIBRARIES as a secret`},
		{name: "MARSHAL_CONFIG_DIR", secrets: []string{"MARSHAL_CONFIG_DIR"}, want: `external agent "x" may not keep MARSHAL_CONFIG_DIR as a secret`},
		{name: "not a variable", secrets: []string{"not-a-variable"}, want: `external agent "x": secret "not-a-variable" is not a variable name`},
		{name: "empty", secrets: []string{""}, want: `external agent "x": secret "" is not a variable name`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := Default()
			cfg.ExternalAgents = map[string]ExternalAgentConfig{"x": {Command: "agent", Secrets: c.secrets}}
			_, err := cfg.ExternalAgent("x")
			if err == nil {
				t.Fatalf("secrets %v were accepted", c.secrets)
			}
			if err.Error() != c.want {
				t.Fatalf("error = %q, want %q", err.Error(), c.want)
			}
		})
	}
}

// The agent's own environment and its secrets are one list: a name in both,
// or one that hands the program its path, is a contradiction and not a choice.
func TestASecretSetTwiceIsRefused(t *testing.T) {
	cases := []struct {
		name string
		cfg  ExternalAgentConfig
		want string
	}{
		{
			name: "env",
			cfg: ExternalAgentConfig{
				Command: "agent",
				Env:     map[string]string{"GEMINI_API_KEY": "sk-test"},
				Secrets: []string{"GEMINI_API_KEY"},
			},
			want: `external agent "x" sets GEMINI_API_KEY twice`,
		},
		{
			name: "env_pass",
			cfg: ExternalAgentConfig{
				Command: "agent",
				EnvPass: []string{"GEMINI_API_KEY"},
				Secrets: []string{"GEMINI_API_KEY"},
			},
			want: `external agent "x" sets GEMINI_API_KEY twice`,
		},
		{
			name: "program_env",
			cfg: ExternalAgentConfig{
				Command:    "agent",
				Program:    "/opt/bin/agent-bin",
				ProgramEnv: "AGENT_BIN",
				Secrets:    []string{"AGENT_BIN"},
			},
			want: `external agent "x" sets AGENT_BIN twice`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := Default()
			cfg.ExternalAgents = map[string]ExternalAgentConfig{"x": c.cfg}
			_, err := cfg.ExternalAgent("x")
			if err == nil {
				t.Fatal("the entry was accepted")
			}
			if err.Error() != c.want {
				t.Fatalf("error = %q, want %q", err.Error(), c.want)
			}
		})
	}
}

// A whole entry, secrets included, is accepted when each name is a variable
// nobody else sets.
func TestASecretsListIsAccepted(t *testing.T) {
	cfg := Default()
	cfg.ExternalAgents = map[string]ExternalAgentConfig{"x": {
		Command: "agent",
		EnvPass: []string{"HOME"},
		Secrets: []string{"GEMINI_API_KEY", "ANTHROPIC_API_KEY"},
	}}
	a, err := cfg.ExternalAgent("x")
	if err != nil {
		t.Fatalf("ExternalAgent: %v", err)
	}
	if len(a.Secrets) != 2 || a.Secrets[0] != "GEMINI_API_KEY" {
		t.Fatalf("secrets = %v", a.Secrets)
	}
}

// Where keys are kept is the user's choice: a project file's [credentials] is
// ignored, reported, and left on disk.
func TestAProjectCannotChooseTheKeyStore(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	writeFile(t, UserConfigPath(home), "")
	projectPath := filepath.Join(work, ".marshal", "config.toml")
	writeFile(t, projectPath, "[credentials]\nagent_keys = \"file\"\n")

	l, err := LoadLayers(LoadOptions{
		HomeDir: home, WorkingDir: work,
		TrustResolver: staticTrustResolver{decision: trust.DecisionTrustPermanent},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := l.Merged.Credentials.AgentKeys; got != AgentKeysKeychain {
		t.Fatalf("agent_keys = %q, want the keychain", got)
	}
	if !l.ProjectCredentialsIgnored {
		t.Fatal("ProjectCredentialsIgnored = false")
	}
	found := false
	for _, d := range Diagnose(l.Merged, l) {
		if d.Path != "credentials" {
			continue
		}
		found = true
		if want := "[credentials] is user-global only; the project config's section was ignored"; d.Message != want {
			t.Fatalf("diagnostic message = %q, want %q", d.Message, want)
		}
	}
	if !found {
		t.Fatal("no diagnostic for the ignored project section")
	}
	data, err := os.ReadFile(projectPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "agent_keys") {
		t.Fatalf("the ignored section was erased from the project file:\n%s", data)
	}
}

// A value Marshal does not know is a config error, not a quiet fallback.
func TestAnUnknownKeyStoreFailsTheConfig(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	writeFile(t, UserConfigPath(home), "[credentials]\nagent_keys = \"vault\"\n")

	_, err := LoadLayers(LoadOptions{HomeDir: home, WorkingDir: work})
	if err == nil {
		t.Fatal("agent_keys = \"vault\" was accepted")
	}
	if !strings.Contains(err.Error(), "agent_keys") {
		t.Fatalf("error = %v, want it to name the key", err)
	}
}

// The choice round-trips through the user config, and the default writes no
// section at all.
func TestTheKeyStoreRoundTrips(t *testing.T) {
	home := t.TempDir()
	path := UserConfigPath(home)
	writeFile(t, path, "")

	cfg := Default()
	cfg.Credentials.AgentKeys = AgentKeysFile
	if err := SaveUserConfigSection(path, cfg); err != nil {
		t.Fatal(err)
	}
	l, err := LoadLayers(LoadOptions{HomeDir: home, WorkingDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if got := l.Merged.Credentials.AgentKeys; got != AgentKeysFile {
		t.Fatalf("agent_keys after the round trip = %q, want file", got)
	}

	if err := SaveUserConfigSection(path, Default()); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "[credentials]") {
		t.Fatalf("the default wrote a [credentials] section:\n%s", data)
	}
}

// Marshal's own agent is not an external one, however it is configured.
func TestTheNameMarshalIsRefused(t *testing.T) {
	cfg := Default()
	cfg.ExternalAgents = map[string]ExternalAgentConfig{"marshal": {Command: "marshal-acp"}}
	_, err := cfg.ExternalAgent("marshal")
	if err == nil {
		t.Fatal("ExternalAgent(marshal) returned no error")
	}
	if want := `external agent name "marshal" is Marshal's own`; err.Error() != want {
		t.Fatalf("error = %q, want %q", err.Error(), want)
	}
}

func TestExternalAgentRefusals(t *testing.T) {
	cases := []struct {
		name   string
		agents map[string]ExternalAgentConfig
		want   string
	}{
		{
			name:   "missing",
			agents: nil,
			want:   `external agent "missing" is not configured`,
		},
		{
			name:   "Bad_Name",
			agents: map[string]ExternalAgentConfig{"Bad_Name": {Command: "agent"}},
			want:   `external agent name "Bad_Name" must be lower-case letters, digits and dashes`,
		},
		{
			name:   "nocmd",
			agents: map[string]ExternalAgentConfig{"nocmd": {Label: "No command"}},
			want:   `external agent "nocmd" has no command`,
		},
		{
			name: "program-without-env",
			agents: map[string]ExternalAgentConfig{
				"program-without-env": {Command: "agent", Program: "/opt/p"},
			},
			want: `external agent "program-without-env" sets program without program_env`,
		},
		{
			name: "env-without-program",
			agents: map[string]ExternalAgentConfig{
				"env-without-program": {Command: "agent", ProgramEnv: "P_BIN"},
			},
			want: `external agent "env-without-program" sets program_env without program`,
		},
		{
			name: "twice-env",
			agents: map[string]ExternalAgentConfig{
				"twice-env": {Command: "agent", Program: "/opt/p", ProgramEnv: "P_BIN", Env: map[string]string{"P_BIN": "/opt/p"}},
			},
			want: `external agent "twice-env" sets P_BIN twice`,
		},
		{
			name: "twice-pass",
			agents: map[string]ExternalAgentConfig{
				"twice-pass": {Command: "agent", Program: "/opt/p", ProgramEnv: "P_BIN", EnvPass: []string{"P_BIN"}},
			},
			want: `external agent "twice-pass" sets P_BIN twice`,
		},
		{
			name:   "rel",
			agents: map[string]ExternalAgentConfig{"rel": {Command: "./agent"}},
			want:   `external agent "rel": command must be a name or an absolute path`,
		},
		{
			name: "relprog",
			agents: map[string]ExternalAgentConfig{
				"relprog": {Command: "agent", Program: "bin/p", ProgramEnv: "P_BIN"},
			},
			want: `external agent "relprog": program must be a name or an absolute path`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Default()
			cfg.ExternalAgents = tc.agents
			_, err := cfg.ExternalAgent(tc.name)
			if err == nil {
				t.Fatalf("ExternalAgent(%q) returned no error", tc.name)
			}
			if err.Error() != tc.want {
				t.Fatalf("error = %q, want %q", err.Error(), tc.want)
			}
		})
	}

	// A name to find on PATH and an absolute path are both accepted.
	cfg := Default()
	cfg.ExternalAgents = map[string]ExternalAgentConfig{
		"on-path":  {Command: "opencode", Program: "node", ProgramEnv: "NODE_BIN"},
		"absolute": {Command: "/usr/local/bin/opencode"},
	}
	for _, name := range []string{"on-path", "absolute"} {
		if _, err := cfg.ExternalAgent(name); err != nil {
			t.Fatalf("ExternalAgent(%q): %v", name, err)
		}
	}
}

// TestAntigravityWithoutAFolderIsRefused: an agent Marshal runs from its own
// folder needs an absolute one, and the refusal names the way to set it up.
func TestAntigravityWithoutAFolderIsRefused(t *testing.T) {
	cfg := Default()
	cfg.ExternalAgents = map[string]ExternalAgentConfig{
		"antigravity": {
			Label: "Antigravity", Command: "agy", Args: []string{"acp"},
			AskMode: "default", ActMode: "default",
		},
	}
	_, err := cfg.ExternalAgent("antigravity")
	if err == nil {
		t.Fatal("ExternalAgent(antigravity) accepted an entry with no folder")
	}
	if !strings.Contains(err.Error(), "marshal agents login antigravity") {
		t.Fatalf("error = %q, want it to name marshal agents login", err.Error())
	}

	cfg.ExternalAgents["antigravity"] = ExternalAgentConfig{
		Label: "Antigravity", Command: "agy", Args: []string{"acp"},
		AskMode: "default", ActMode: "default", Dir: "relative/dir",
	}
	if _, err := cfg.ExternalAgent("antigravity"); err == nil {
		t.Fatal("ExternalAgent(antigravity) accepted a relative folder")
	}

	dir := filepath.Join(t.TempDir(), "main")
	cfg.ExternalAgents["antigravity"] = ExternalAgentConfig{
		Label: "Antigravity", Command: "agy", Args: []string{"acp"},
		AskMode: "default", ActMode: "default", Dir: dir,
	}
	resolved, err := cfg.ExternalAgent("antigravity")
	if err != nil {
		t.Fatalf("ExternalAgent(antigravity) with a folder: %v", err)
	}
	if resolved.Dir != dir {
		t.Errorf("Dir = %q, want %q", resolved.Dir, dir)
	}
}

// TestAntigravityRefusesItsUnsafeArguments: the agent's folder is Marshal's to
// set, and its mode is never "auto".
func TestAntigravityRefusesItsUnsafeArguments(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "main")
	base := ExternalAgentConfig{
		Label: "Antigravity", Command: "agy",
		AskMode: "default", ActMode: "default", Dir: dir,
	}
	for _, arg := range []string{
		"--dangerously-skip-permissions", "--gemini-dir", "--gemini-dir=/tmp/x",
		"--gemini_dir", "--gemini_dir=/tmp/x", "--app-data-dir", "--app-data-dir=/tmp/x",
		"--app_data_dir", "--app_data_dir=/tmp/x",
	} {
		cfg := Default()
		entry := base
		entry.Args = []string{"acp", arg}
		cfg.ExternalAgents = map[string]ExternalAgentConfig{"antigravity": entry}
		if _, err := cfg.ExternalAgent("antigravity"); err == nil {
			t.Errorf("ExternalAgent(antigravity) accepted arg %q", arg)
		}
	}
	for _, mode := range []string{"auto"} {
		for _, field := range []string{"ask", "act"} {
			cfg := Default()
			entry := base
			entry.Args = []string{"acp"}
			if field == "ask" {
				entry.AskMode = mode
			} else {
				entry.ActMode = mode
			}
			cfg.ExternalAgents = map[string]ExternalAgentConfig{"antigravity": entry}
			if _, err := cfg.ExternalAgent("antigravity"); err == nil {
				t.Errorf("ExternalAgent(antigravity) accepted %s mode %q", field, mode)
			}
		}
	}
}
