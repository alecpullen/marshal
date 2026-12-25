package bridge

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// TestAccountRoutesReachTheAgent: PUT and DELETE on an account forward the
// method the child serves, with the account's name and fields, and record the
// account they changed.
func TestAccountRoutesReachTheAgent(t *testing.T) {
	s, f, agent := libraryServer(t)

	rec := doReq(t, s, http.MethodPut, "/api/external-agents/claude/accounts/sam",
		map[string]any{"label": "Sam", "person": "sam@example.com"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("put account: %d %s", rec.Code, rec.Body.String())
	}
	sent := sentParams(t, agent, "config/set_external_agent_account")
	if len(sent) != 1 || sent[0]["name"] != "claude" || sent[0]["account"] != "sam" ||
		sent[0]["label"] != "Sam" || sent[0]["person"] != "sam@example.com" || sent[0]["remove"] != false {
		t.Fatalf("set account params = %v", sent)
	}
	if e := findEvent(auditTail(t, f), AuditExternalAgentAccountSet); e == nil || e.Detail != "claude@sam" {
		t.Fatalf("set account audit = %+v", e)
	}

	rec = doReq(t, s, http.MethodDelete, "/api/external-agents/claude/accounts/sam", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete account: %d %s", rec.Code, rec.Body.String())
	}
	sent = sentParams(t, agent, "config/set_external_agent_account")
	if len(sent) != 2 || sent[1]["name"] != "claude" || sent[1]["account"] != "sam" || sent[1]["remove"] != true {
		t.Fatalf("remove account params = %v", sent)
	}
	if e := findEvent(auditTail(t, f), AuditExternalAgentAccountRemoved); e == nil || e.Detail != "claude@sam" {
		t.Fatalf("remove account audit = %+v", e)
	}
}

// TestAccountPutForwardsOnlyTheFieldsSent: a body that names only a label is
// not padded with an empty person, which would wipe the stored one.
func TestAccountPutForwardsOnlyTheFieldsSent(t *testing.T) {
	s, _, agent := libraryServer(t)

	rec := doReq(t, s, http.MethodPut, "/api/external-agents/claude/accounts/sam",
		map[string]any{"label": "Sam"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("put label: %d %s", rec.Code, rec.Body.String())
	}
	sent := sentParams(t, agent, "config/set_external_agent_account")
	if len(sent) != 1 {
		t.Fatalf("set account calls = %v", sent)
	}
	if sent[0]["label"] != "Sam" {
		t.Errorf("label = %v, want Sam", sent[0]["label"])
	}
	if _, ok := sent[0]["person"]; ok {
		t.Errorf("a label-only put sent person = %v", sent[0]["person"])
	}

	rec = doReq(t, s, http.MethodPut, "/api/external-agents/claude/accounts/sam",
		map[string]any{"person": "sam@example.com"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("put person: %d %s", rec.Code, rec.Body.String())
	}
	sent = sentParams(t, agent, "config/set_external_agent_account")
	if len(sent) != 2 || sent[1]["person"] != "sam@example.com" {
		t.Fatalf("person put params = %v", sent)
	}
	if _, ok := sent[1]["label"]; ok {
		t.Errorf("a person-only put sent label = %v", sent[1]["label"])
	}
}

// TestFactoryItemRunsOnItsAccount: a work item whose route names claude@sam
// starts its worker on that account.
func TestFactoryItemRunsOnItsAccount(t *testing.T) {
	answer := externalAgentsAnswer(true, map[string]any{
		"claude":     claudeEntry(),
		"claude@sam": claudeEntry(),
	})
	fx := newAgentWorkerFixture(t, answer)
	it := fx.item("item-1", agentApproval(t, fx.factorySubagentWorkerFixture,
		`{"agent":"claude@sam","options":{"model":"haiku"}}`))

	worker, err := fx.f.SpawnFactoryWorker(context.Background(), it, "implementer", "spawn-1")
	if err != nil {
		t.Fatalf("spawn on an account route: %v", err)
	}
	params := sentSessionNewParams(t, fx.factorySubagentWorkerFixture, worker.AgentID)
	if params["externalAgent"] != "claude@sam" {
		t.Fatalf("session/new externalAgent = %v, want claude@sam", params["externalAgent"])
	}
	a, ok := fx.f.ws.Agent(worker.AgentID)
	if !ok {
		t.Fatalf("agent %s was not recorded", worker.AgentID)
	}
	if a.ExternalAgent != "claude@sam" {
		t.Fatalf("agent record external agent = %q, want claude@sam", a.ExternalAgent)
	}
}

// TestThreadStartsOnAnAccount: a planning thread whose runner names
// claude@sam opens its session on that account.
func TestThreadStartsOnAnAccount(t *testing.T) {
	fx := newThreadFixture(t)
	fx.ctl.results["config/external_agents"] = map[string]any{
		"agents": map[string]any{
			"claude":     map[string]any{"command": "claude-agent-acp", "title": "Claude Code", "plans": true},
			"claude@sam": map[string]any{"command": "claude-agent-acp", "title": "Claude Agent (Sam)", "plans": true},
		},
		"detected": []any{},
		"projects": []any{},
		"allowed":  true,
		"keyStore": "keychain",
	}
	fx.f.newProjectChild = func(root, socket string) (*Child, error) {
		fake := newFakeProjectChild(socket)
		fake.caps = map[string]any{"externalAgents": map[string]any{}}
		fx.mu.Lock()
		fx.children[filepath.Clean(root)] = fake
		fx.mu.Unlock()
		return &Child{Transport: fake, Dir: root}, nil
	}

	body := contract.ThreadCreateRequest{
		ProjectID: fx.projectA,
		Runner:    "claude@sam",
		Message:   contract.PromptRequest{RequestID: "req-account", Text: "plan it"},
	}
	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads", body, nil)
	if resp.Code != http.StatusCreated {
		t.Fatalf("POST /api/threads = %d %s", resp.Code, resp.Body.String())
	}
	var created contract.Thread
	decodeBody(t, resp, &created)
	rec, err := fx.store().Get(created.ID)
	if err != nil {
		t.Fatalf("get thread: %v", err)
	}
	_, _, workDir := deliverThread(t, fx, rec)
	child := fx.child(workDir)
	news := child.calls("session/new")
	if len(news) != 1 {
		t.Fatalf("session/new was called %d times, want 1", len(news))
	}
	params := paramsOf(t, news[0])
	if params["externalAgent"] != "claude@sam" {
		t.Fatalf("session/new externalAgent = %v, want claude@sam", params["externalAgent"])
	}
}

// TestRecoveryKeepsTheAccount: a fresh resume of a worker whose approved route
// named an account starts on that same account.
func TestRecoveryKeepsTheAccount(t *testing.T) {
	answer := externalAgentsAnswer(true, map[string]any{
		"claude":     claudeEntry(),
		"claude@sam": claudeEntry(),
	})
	fx := newAgentWorkerFixture(t, answer)
	it := fx.item("i-1", agentApproval(t, fx.factorySubagentWorkerFixture,
		`{"agent":"claude@sam","options":{"model":"haiku"}}`))
	project := fx.clone(t)
	mustGit(t, project, "checkout", "-b", it.Branch)
	previous := fx.recoverableWorkerAt(t, it, "implementer", project, FactoryWorker{})

	worker, err := fx.f.ResumeFactoryWorkerFresh(context.Background(), it, previous)
	if err != nil {
		t.Fatalf("fresh resume: %v", err)
	}
	params := sentSessionNewParams(t, fx.factorySubagentWorkerFixture, previous.AgentID)
	if params["externalAgent"] != "claude@sam" {
		t.Fatalf("session/new externalAgent = %v, want claude@sam", params["externalAgent"])
	}
	a, ok := fx.f.ws.Agent(worker.AgentID)
	if !ok {
		t.Fatalf("agent %s was not recorded", worker.AgentID)
	}
	if a.ExternalAgent != "claude@sam" {
		t.Fatalf("agent record external agent = %q, want claude@sam", a.ExternalAgent)
	}
}

// TestAnAccountsLimitPausesOnlyIt: a limit on claude@sam pauses that account,
// and holds neither claude's own work nor another account's.
func TestAnAccountsLimitPausesOnlyIt(t *testing.T) {
	clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
	c := NewFactoryController(nil, nil, clock.now)
	reset := clock.at.Add(3 * time.Hour)

	limited := factoryProviderLimitOf(agentLimitChildError("claude@sam", "", reset))
	if limited == nil {
		t.Fatal("an account's agentLimit was not classified")
	}
	if limited.Provider != "agent:claude@sam" {
		t.Fatalf("classified provider = %q, want agent:claude@sam", limited.Provider)
	}
	c.pauseProvider("source", limited)

	if provider, until, waiting := c.providerWait(agentRoutedItem("account", "claude@sam", "")); !waiting ||
		provider != "agent:claude@sam" || !until.Equal(reset.Add(time.Minute)) {
		t.Fatalf("queued account item waits=%v provider=%q until=%s, want agent:claude@sam until %s",
			waiting, provider, until, reset.Add(time.Minute))
	}
	if _, _, waiting := c.providerWait(agentRoutedItem("own", "claude", "")); waiting {
		t.Fatal("the agent's own work is held by its account's limit")
	}
	if _, _, waiting := c.providerWait(agentRoutedItem("other", "claude@bob", "")); waiting {
		t.Fatal("another account's work is held by claude@sam's limit")
	}
	if provider, _, waiting := c.providerWait(agentRoutedItem("account-opus", "claude@sam", "opus")); !waiting ||
		provider != "agent:claude@sam" {
		t.Fatalf("an account's whole-account pause did not hold its model: waits=%v provider=%q", waiting, provider)
	}
}

// TestOwnerRouteForwardsOnlyTheFieldsSent: the owner route sends the agent's
// name with an empty account and only the fields the caller sent, and the
// account route forwards ownerOnly when it was sent and not when it was not.
func TestOwnerRouteForwardsOnlyTheFieldsSent(t *testing.T) {
	s, f, agent := libraryServer(t)
	s.SetWebIdentity(WebIdentity{Network: "unix", Header: "X-Auth-User"})

	rec := doReq(t, s, http.MethodPut, "/api/external-agents/claude/owner",
		map[string]any{"person": "sam@example.com"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("put owner: %d %s", rec.Code, rec.Body.String())
	}
	sent := sentParams(t, agent, "config/set_external_agent_account")
	if len(sent) != 1 || sent[0]["name"] != "claude" || sent[0]["account"] != "" ||
		sent[0]["person"] != "sam@example.com" || sent[0]["remove"] != false {
		t.Fatalf("owner params = %v", sent)
	}
	if _, ok := sent[0]["ownerOnly"]; ok {
		t.Errorf("a person-only owner put sent ownerOnly = %v", sent[0]["ownerOnly"])
	}
	if e := findEvent(auditTail(t, f), AuditExternalAgentAccountSet); e == nil || e.Detail != "claude" {
		t.Fatalf("owner audit = %+v", e)
	}

	rec = doReq(t, s, http.MethodPut, "/api/external-agents/claude/owner",
		map[string]any{"ownerOnly": true}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("put owner limit: %d %s", rec.Code, rec.Body.String())
	}
	sent = sentParams(t, agent, "config/set_external_agent_account")
	if len(sent) != 2 || sent[1]["ownerOnly"] != true {
		t.Fatalf("owner limit params = %v", sent)
	}
	if _, ok := sent[1]["person"]; ok {
		t.Errorf("an owner-only put sent person = %v", sent[1]["person"])
	}

	rec = doReq(t, s, http.MethodPut, "/api/external-agents/claude/accounts/sam",
		map[string]any{"ownerOnly": true}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("put account limit: %d %s", rec.Code, rec.Body.String())
	}
	sent = sentParams(t, agent, "config/set_external_agent_account")
	if len(sent) != 3 || sent[2]["ownerOnly"] != true {
		t.Fatalf("account limit params = %v", sent)
	}
	rec = doReq(t, s, http.MethodPut, "/api/external-agents/claude/accounts/sam",
		map[string]any{"label": "Sam"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("put label: %d %s", rec.Code, rec.Body.String())
	}
	sent = sentParams(t, agent, "config/set_external_agent_account")
	if len(sent) != 4 {
		t.Fatalf("set account calls = %v", sent)
	}
	if _, ok := sent[3]["ownerOnly"]; ok {
		t.Errorf("a label-only put sent ownerOnly = %v", sent[3]["ownerOnly"])
	}
}

// TestOwnerOnlyNeedsATrustedIdentity: where this listener cannot tell who is
// asking, no sign-in can be limited to its owner.
func TestOwnerOnlyNeedsATrustedIdentity(t *testing.T) {
	s, _, agent := libraryServer(t)

	for _, tc := range []struct{ path string }{
		{"/api/external-agents/claude/owner"},
		{"/api/external-agents/claude/accounts/sam"},
	} {
		rec := doReq(t, s, http.MethodPut, tc.path, map[string]any{"ownerOnly": true}, nil)
		if rec.Code != http.StatusConflict {
			t.Fatalf("PUT %s ownerOnly = %d %s, want 409", tc.path, rec.Code, rec.Body.String())
		}
		var body struct {
			Error string `json:"error"`
		}
		decodeBody(t, rec, &body)
		if !strings.Contains(body.Error, "Marshal cannot tell who is asking here, so nobody could send messages: ") {
			t.Fatalf("PUT %s refusal = %q", tc.path, body.Error)
		}
	}
	if calls := agent.calls("config/set_external_agent_account"); len(calls) != 0 {
		t.Fatalf("an untrusted ownerOnly write reached the child: %v", calls)
	}
	// Clearing the limit is allowed anywhere.
	rec := doReq(t, s, http.MethodPut, "/api/external-agents/claude/owner",
		map[string]any{"ownerOnly": false}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("clearing the limit = %d %s", rec.Code, rec.Body.String())
	}
}
