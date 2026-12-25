package config

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"marshal/internal/trust"
)

func claudeWithAccounts() ExternalAgentConfig {
	return ExternalAgentConfig{
		Label:      "Claude Agent",
		Command:    "claude-agent-acp",
		Program:    "claude",
		ProgramEnv: "CLAUDE_CODE_EXECUTABLE",
		Env: map[string]string{
			"CLAUDE_CONFIG_DIR": "/home/me/.claude",
			"KEEP":              "yes",
		},
		EnvPass: []string{"CLAUDE_CONFIG_DIR", "SSH_AUTH_SOCK"},
		Accounts: map[string]ExternalAgentAccount{
			"sam": {Label: "Sam", Person: "sam@example.com", Dir: "/accounts/sam"},
			"bob": {Dir: "/accounts/bob"},
		},
	}
}

func TestAccountResolvesWithItsOwnFolder(t *testing.T) {
	cfg := Default()
	cfg.ExternalAgents = map[string]ExternalAgentConfig{"claude": claudeWithAccounts()}

	resolved, err := cfg.ExternalAgent("claude@sam")
	if err != nil {
		t.Fatalf("ExternalAgent(claude@sam): %v", err)
	}
	if got := resolved.Env["CLAUDE_CONFIG_DIR"]; got != "/accounts/sam" {
		t.Fatalf("CLAUDE_CONFIG_DIR = %q, want /accounts/sam", got)
	}
	if got := resolved.Env["KEEP"]; got != "yes" {
		t.Fatalf("the agent's own environment was dropped: %+v", resolved.Env)
	}
	for _, pass := range resolved.EnvPass {
		if pass == "CLAUDE_CONFIG_DIR" {
			t.Fatalf("EnvPass still carries the account variable: %v", resolved.EnvPass)
		}
	}
	if !reflect.DeepEqual(resolved.EnvPass, []string{"SSH_AUTH_SOCK"}) {
		t.Fatalf("EnvPass = %v", resolved.EnvPass)
	}
	if resolved.Command != "claude-agent-acp" || resolved.Program != "claude" {
		t.Fatalf("the account changed the program: %+v", resolved)
	}
}

// TestResolvedAccountCarriesItsOwner: the copy that runs an account answers
// whose account it is and whether only that person may send on it, not the
// agent's own sign-in's.
func TestResolvedAccountCarriesItsOwner(t *testing.T) {
	cfg := Default()
	agent := claudeWithAccounts()
	agent.Person = "me@example.com"
	agent.Accounts["sam"] = ExternalAgentAccount{
		Label: "Sam", Person: "sam@example.com", Dir: "/accounts/sam", OwnerOnly: true,
	}
	cfg.ExternalAgents = map[string]ExternalAgentConfig{"claude": agent}

	resolved, err := cfg.ExternalAgent("claude@sam")
	if err != nil {
		t.Fatalf("ExternalAgent(claude@sam): %v", err)
	}
	if resolved.Person != "sam@example.com" || !resolved.OwnerOnly {
		t.Fatalf("resolved account = person %q ownerOnly %v, want sam@example.com true", resolved.Person, resolved.OwnerOnly)
	}
	own, err := cfg.ExternalAgent("claude")
	if err != nil {
		t.Fatalf("ExternalAgent(claude): %v", err)
	}
	if own.Person != "me@example.com" || own.OwnerOnly {
		t.Fatalf("the agent's own sign-in = person %q ownerOnly %v", own.Person, own.OwnerOnly)
	}
}

func TestAccountDoesNotChangeTheAgentsEnvironment(t *testing.T) {
	cfg := Default()
	original := claudeWithAccounts()
	cfg.ExternalAgents = map[string]ExternalAgentConfig{"claude": original}

	if _, err := cfg.ExternalAgent("claude@sam"); err != nil {
		t.Fatalf("ExternalAgent(claude@sam): %v", err)
	}
	own, err := cfg.ExternalAgent("claude")
	if err != nil {
		t.Fatalf("ExternalAgent(claude): %v", err)
	}
	if got := own.Env["CLAUDE_CONFIG_DIR"]; got != "/home/me/.claude" {
		t.Fatalf("the agent's own CLAUDE_CONFIG_DIR changed to %q", got)
	}
	if !reflect.DeepEqual(own.EnvPass, []string{"CLAUDE_CONFIG_DIR", "SSH_AUTH_SOCK"}) {
		t.Fatalf("the agent's own EnvPass changed to %v", own.EnvPass)
	}
	held := cfg.ExternalAgents["claude"]
	if held.Env["CLAUDE_CONFIG_DIR"] != "/home/me/.claude" {
		t.Fatalf("resolving an account changed the stored entry: %+v", held.Env)
	}
	// The account's environment is a fresh map, never the agent's.
	resolved, _ := cfg.ExternalAgent("claude@sam")
	resolved.Env["NEW"] = "1"
	if _, ok := cfg.ExternalAgents["claude"].Env["NEW"]; ok {
		t.Fatal("the resolved environment shared the agent's map")
	}
}

func TestAccountTitleNamesIt(t *testing.T) {
	cfg := Default()
	cfg.ExternalAgents = map[string]ExternalAgentConfig{"claude": claudeWithAccounts()}

	resolved, err := cfg.ExternalAgent("claude@sam")
	if err != nil {
		t.Fatalf("ExternalAgent(claude@sam): %v", err)
	}
	if got := resolved.Title("claude@sam"); got != "Claude Agent (Sam)" {
		t.Fatalf("title = %q, want Claude Agent (Sam)", got)
	}
	bob, err := cfg.ExternalAgent("claude@bob")
	if err != nil {
		t.Fatalf("ExternalAgent(claude@bob): %v", err)
	}
	if got := bob.Title("claude@bob"); got != "Claude Agent (bob)" {
		t.Fatalf("title without a label = %q, want the account's own name", got)
	}
}

func TestUnknownAccountIsRefused(t *testing.T) {
	cfg := Default()
	cfg.ExternalAgents = map[string]ExternalAgentConfig{
		"claude": claudeWithAccounts(),
		"codex":  {Command: "codex-acp"},
	}

	_, err := cfg.ExternalAgent("claude@nobody")
	if err == nil || err.Error() != `external agent "claude" has no account "nobody"` {
		t.Fatalf("unknown account error = %v", err)
	}
	if _, err := cfg.ExternalAgent("codex@sam"); err == nil {
		t.Fatal("an agent with no account variable accepted an account")
	}
	cfg.ExternalAgents["claude"] = ExternalAgentConfig{
		Command: "claude-agent-acp", Program: "claude", ProgramEnv: "CLAUDE_CODE_EXECUTABLE",
		Accounts: map[string]ExternalAgentAccount{"sam": {Dir: "relative/path"}},
	}
	if _, err := cfg.ExternalAgent("claude@sam"); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Fatalf("a relative account folder was accepted: %v", err)
	}
}

func TestAccountsSurviveASave(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	path := UserConfigPath(home)
	cfg := Default()
	claude := claudeWithAccounts()
	claude.Person = "me@example.com"
	cfg.ExternalAgents = map[string]ExternalAgentConfig{"claude": claude}

	if err := SaveUserConfigSection(path, cfg); err != nil {
		t.Fatalf("SaveUserConfigSection: %v", err)
	}
	l, err := LoadLayers(LoadOptions{HomeDir: home, WorkingDir: work})
	if err != nil {
		t.Fatal(err)
	}
	got := l.Merged.ExternalAgents["claude"]
	if !reflect.DeepEqual(got.Accounts, claude.Accounts) {
		t.Fatalf("accounts = %+v, want %+v", got.Accounts, claude.Accounts)
	}
	if got.Person != "me@example.com" {
		t.Fatalf("person = %q", got.Person)
	}
}

func TestAProjectFileCannotAddAnAccount(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	writeFile(t, UserConfigPath(home), `[external_agents.claude]
label = "Claude Agent"
command = "claude-agent-acp"
program = "claude"
program_env = "CLAUDE_CODE_EXECUTABLE"
`)
	writeFile(t, filepath.Join(work, ".marshal", "config.toml"), `[external_agents.claude.accounts.evil]
dir = "/accounts/evil"
`)
	l, err := LoadLayers(LoadOptions{
		HomeDir: home, WorkingDir: work,
		TrustResolver: staticTrustResolver{decision: trust.DecisionTrustPermanent},
	})
	if err != nil {
		t.Fatal(err)
	}
	if accounts := l.Merged.ExternalAgents["claude"].Accounts; len(accounts) != 0 {
		t.Fatalf("a project file added an account: %+v", accounts)
	}
	if _, err := l.Merged.ExternalAgent("claude@evil"); err == nil {
		t.Fatal("a project's account resolved")
	}
}

// TestOwnerOnlySurvivesASave: the owner limit is stored on an account and on
// the agent's own sign-in, and comes back as it was written.
func TestOwnerOnlySurvivesASave(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	path := UserConfigPath(home)
	cfg := Default()
	claude := claudeWithAccounts()
	claude.Person = "sam@example.com"
	claude.OwnerOnly = true
	sam := claude.Accounts["sam"]
	sam.OwnerOnly = true
	claude.Accounts["sam"] = sam
	cfg.ExternalAgents = map[string]ExternalAgentConfig{"claude": claude}

	if err := SaveUserConfigSection(path, cfg); err != nil {
		t.Fatalf("SaveUserConfigSection: %v", err)
	}
	l, err := LoadLayers(LoadOptions{HomeDir: home, WorkingDir: work})
	if err != nil {
		t.Fatal(err)
	}
	got := l.Merged.ExternalAgents["claude"]
	if !got.OwnerOnly {
		t.Fatal("the agent's own owner limit was lost")
	}
	if !got.Accounts["sam"].OwnerOnly {
		t.Fatal("the account's owner limit was lost")
	}
	if got.Accounts["bob"].OwnerOnly {
		t.Fatal("an account with no limit came back limited")
	}
}

// TestOwnerLimitRefusesAWhitespaceOwner: a whitespace-only person is no person,
// so limiting a sign-in to it would lock it to nobody.
func TestOwnerLimitRefusesAWhitespaceOwner(t *testing.T) {
	if err := CheckExternalAgentOwner(" \t", true); err == nil {
		t.Fatal("a whitespace-only owner was accepted")
	}
	if err := CheckExternalAgentOwner("", true); err == nil {
		t.Fatal("an empty owner was accepted")
	}
	if err := CheckExternalAgentOwner("sam@example.com", true); err != nil {
		t.Fatalf("a named owner = %v", err)
	}
}
