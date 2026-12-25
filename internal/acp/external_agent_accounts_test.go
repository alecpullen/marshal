package acp

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"marshal/internal/app/config"
)

func claudeAccountAgent() config.ExternalAgentConfig {
	return config.ExternalAgentConfig{
		Label: "Claude Agent", Command: "claude-agent-acp",
		Program: "claude", ProgramEnv: "CLAUDE_CODE_EXECUTABLE",
	}
}

func TestAccountAddMakesAPrivateFolder(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{"claude": claudeAccountAgent()})

	answer := cfgCall(t, m.SetExternalAgentAccount,
		`{"name":"claude","account":"sam","label":"Sam","person":"sam@example.com"}`).(map[string]any)
	dir, _ := answer["dir"].(string)
	want := config.ExternalAgentAccountPath(m.home, "claude", "sam")
	if dir != want {
		t.Fatalf("dir = %q, want %q", dir, want)
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		t.Fatalf("the account folder was not made: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Errorf("the account folder mode = %o, want 700", perm)
	}
	account := loadedAgents(t, m)["claude"].Accounts["sam"]
	if account.Label != "Sam" || account.Person != "sam@example.com" || account.Dir != dir {
		t.Fatalf("stored account = %+v", account)
	}
}

// TestAccountUpdateKeepsFieldsItWasNotGiven: an update sends only the fields
// it changes, so a label rename keeps the account's person.
func TestAccountUpdateKeepsFieldsItWasNotGiven(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{"claude": claudeAccountAgent()})
	cfgCall(t, m.SetExternalAgentAccount,
		`{"name":"claude","account":"sam","label":"Sam","person":"sam@example.com"}`)

	cfgCall(t, m.SetExternalAgentAccount, `{"name":"claude","account":"sam","label":"Samuel"}`)
	account := loadedAgents(t, m)["claude"].Accounts["sam"]
	if account.Label != "Samuel" {
		t.Errorf("label = %q, want Samuel", account.Label)
	}
	if account.Person != "sam@example.com" {
		t.Errorf("person = %q, want sam@example.com kept", account.Person)
	}

	cfgCall(t, m.SetExternalAgentAccount, `{"name":"claude","account":"sam","person":"samuel@example.com"}`)
	account = loadedAgents(t, m)["claude"].Accounts["sam"]
	if account.Label != "Samuel" || account.Person != "samuel@example.com" {
		t.Errorf("account after a person-only update = %+v", account)
	}
}

func TestAccountRemoveKeepsTheFolder(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{"claude": claudeAccountAgent()})
	cfgCall(t, m.SetExternalAgentAccount, `{"name":"claude","account":"sam","label":"Sam"}`)
	dir := config.ExternalAgentAccountPath(m.home, "claude", "sam")

	answer := cfgCall(t, m.SetExternalAgentAccount, `{"name":"claude","account":"sam","remove":true}`).(map[string]any)
	if got, _ := answer["dir"].(string); got != dir {
		t.Fatalf("removed account dir = %q, want %q", got, dir)
	}
	if _, ok := loadedAgents(t, m)["claude"].Accounts["sam"]; ok {
		t.Fatal("the account was not removed from the config")
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatalf("removing the account deleted its folder: %v", err)
	}
}

func TestAccountsAreListedAfterTheirAgent(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	claude := claudeAccountAgent()
	claude.Person = "me@example.com"
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{"claude": claude})
	cfgCall(t, m.SetExternalAgentAccount,
		`{"name":"claude","account":"sam","label":"Sam","person":"sam@example.com"}`)

	res := cfgCall(t, m.ExternalAgents, `{}`).(externalAgentsResult)
	base, ok := res.Agents["claude"]
	if !ok {
		t.Fatalf("agents = %v, want claude", res.Agents)
	}
	if base.Person != "me@example.com" {
		t.Errorf("the agent's own person = %q", base.Person)
	}
	account, ok := res.Agents["claude@sam"]
	if !ok {
		t.Fatalf("agents = %v, want claude@sam", res.Agents)
	}
	if account.AccountOf != "claude" {
		t.Errorf("accountOf = %q, want claude", account.AccountOf)
	}
	if account.Person != "sam@example.com" {
		t.Errorf("person = %q, want sam@example.com", account.Person)
	}
	if account.Title != "Claude Agent (Sam)" {
		t.Errorf("title = %q, want Claude Agent (Sam)", account.Title)
	}
}

func TestSettingAgentsKeepsTheirAccounts(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{"claude": claudeAccountAgent()})
	cfgCall(t, m.SetExternalAgentAccount, `{"name":"claude","account":"sam","label":"Sam"}`)
	dir := loadedAgents(t, m)["claude"].Accounts["sam"].Dir

	cfgCall(t, m.SetExternalAgents, `{"agents":{"claude":{"label":"Renamed","command":"claude-agent-acp"}}}`)
	got := loadedAgents(t, m)["claude"]
	if got.Label != "Renamed" {
		t.Fatalf("label = %q, want Renamed", got.Label)
	}
	account, ok := got.Accounts["sam"]
	if !ok || account.Dir != dir || account.Label != "Sam" {
		t.Fatalf("accounts = %+v, want sam kept at %s", got.Accounts, dir)
	}
}

func TestSettingAgentsIgnoresAccountEntries(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{"claude": claudeAccountAgent()})
	cfgCall(t, m.SetExternalAgentAccount, `{"name":"claude","account":"sam","label":"Sam"}`)

	cfgCall(t, m.SetExternalAgents, `{"agents":{
		"claude@sam":{"label":"Changed"},
		"claude":{"label":"Renamed","command":"claude-agent-acp"}
	}}`)
	agents := loadedAgents(t, m)
	if _, ok := agents["claude@sam"]; ok {
		t.Fatalf("an account name became a top-level entry: %+v", agents)
	}
	if got := agents["claude"].Label; got != "Renamed" {
		t.Errorf("claude label = %q, want Renamed", got)
	}
	if got := agents["claude"].Accounts["sam"].Label; got != "Sam" {
		t.Errorf("the account was changed by an agent write: %q", got)
	}
}

func TestAViewerCannotSetAnAccount(t *testing.T) {
	h := registeredHandlers(t, true)
	fn, ok := h["config/set_external_agent_account"]
	if !ok {
		t.Fatalf("config/set_external_agent_account is not registered on a viewer")
	}
	_, err := fn(context.Background(), json.RawMessage(`{"name":"claude","account":"sam"}`))
	if err == nil || !strings.Contains(err.Error(), "a viewer connection cannot start or load a session") {
		t.Fatalf("set an account on a viewer = %v, want the lifecycle refusal", err)
	}
}

// TestOwnerOnlyNeedsAPerson: a sign-in cannot be limited to an owner it has
// none of, whether an account or the agent's own; and a person cannot be taken
// away while the limit is on.
func TestOwnerOnlyNeedsAPerson(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{"claude": claudeAccountAgent()})
	cfgCall(t, m.SetExternalAgentAccount,
		`{"name":"claude","account":"sam","person":"sam@example.com","ownerOnly":true}`)
	if !loadedAgents(t, m)["claude"].Accounts["sam"].OwnerOnly {
		t.Fatal("the account's owner limit was not stored")
	}

	for _, call := range []string{
		`{"name":"claude","account":"bob","ownerOnly":true}`,
		`{"name":"claude","account":"bob","person":"   ","ownerOnly":true}`,
		`{"name":"claude","ownerOnly":true}`,
		`{"name":"claude","account":"sam","person":""}`,
	} {
		err := cfgErr(t, m.SetExternalAgentAccount, call)
		if !strings.Contains(err.Error(), "say whose account this is before limiting it to them") {
			t.Fatalf("call %s = %v, want the owner needs a person refusal", call, err)
		}
	}
	// Once the limit is lifted, the person may go.
	cfgCall(t, m.SetExternalAgentAccount, `{"name":"claude","account":"sam","ownerOnly":false}`)
	cfgCall(t, m.SetExternalAgentAccount, `{"name":"claude","account":"sam","person":""}`)
	if got := loadedAgents(t, m)["claude"].Accounts["sam"].Person; got != "" {
		t.Fatalf("person = %q, want cleared", got)
	}
}

// TestOwnSignInTakesAnOwner: an empty account changes whose the agent's own
// sign-in is, and whether only they may send.
func TestOwnSignInTakesAnOwner(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{"claude": claudeAccountAgent()})

	cfgCall(t, m.SetExternalAgentAccount, `{"name":"claude","person":"me@example.com","ownerOnly":true}`)
	got := loadedAgents(t, m)["claude"]
	if got.Person != "me@example.com" || !got.OwnerOnly {
		t.Fatalf("own sign-in = person %q ownerOnly %v", got.Person, got.OwnerOnly)
	}
	res := cfgCall(t, m.ExternalAgents, `{}`).(externalAgentsResult)
	if view := res.Agents["claude"]; view.Person != "me@example.com" || !view.OwnerOnly {
		t.Fatalf("own sign-in view = person %q ownerOnly %v", view.Person, view.OwnerOnly)
	}
	// A field it was not given is left as it was.
	cfgCall(t, m.SetExternalAgentAccount, `{"name":"claude","ownerOnly":false}`)
	got = loadedAgents(t, m)["claude"]
	if got.Person != "me@example.com" || got.OwnerOnly {
		t.Fatalf("after clearing the limit: person %q ownerOnly %v", got.Person, got.OwnerOnly)
	}
}

// TestOwnSignInRefusesAccountQualifiedName: the own sign-in route changes only
// a configured agent's own entry, and never writes an account-qualified name as
// a new top-level entry.
func TestOwnSignInRefusesAccountQualifiedName(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{"claude": claudeAccountAgent()})
	cfgCall(t, m.SetExternalAgentAccount,
		`{"name":"claude","account":"sam","person":"sam@example.com","ownerOnly":true}`)

	for _, call := range []string{
		`{"name":"claude@sam","ownerOnly":false}`,
		`{"name":"claude@sam","person":"bob@example.com"}`,
		`{"name":"claude@sam","account":"bob"}`,
	} {
		if err := cfgErr(t, m.SetExternalAgentAccount, call); err == nil {
			t.Fatalf("call %s was accepted, want a refusal", call)
		}
	}
	agents := loadedAgents(t, m)
	if _, ok := agents["claude@sam"]; ok {
		t.Fatalf("an account-qualified name became a top-level entry: %+v", agents)
	}
	account := agents["claude"].Accounts["sam"]
	if account.Person != "sam@example.com" || !account.OwnerOnly {
		t.Fatalf("the account changed by a refused call: %+v", account)
	}
}

// TestOwnSignInRefusesALabel: the agent's own sign-in has no label and cannot
// be removed.
func TestOwnSignInRefusesALabel(t *testing.T) {
	m, _ := newExternalAgentsManager(t)
	seedExternalAgents(t, m, map[string]config.ExternalAgentConfig{"claude": claudeAccountAgent()})

	for _, call := range []string{
		`{"name":"claude","label":"Mine"}`,
		`{"name":"claude","account":"","label":"Mine"}`,
		`{"name":"claude","remove":true}`,
	} {
		err := cfgErr(t, m.SetExternalAgentAccount, call)
		if !strings.Contains(err.Error(), "the agent's own sign-in has no label and cannot be removed") {
			t.Fatalf("call %s = %v, want the own sign-in refusal", call, err)
		}
	}
}
