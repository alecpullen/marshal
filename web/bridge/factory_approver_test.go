package bridge

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"marshal/web/bridge/contract"
)

func agentRouteJSON(agent string, options map[string]string) json.RawMessage {
	obj := map[string]any{"agent": agent}
	if len(options) > 0 {
		obj["options"] = options
	}
	raw, err := json.Marshal(obj)
	if err != nil {
		panic(err)
	}
	return raw
}

func approverAccountEntry(title, person string) map[string]any {
	return map[string]any{
		"command": "claude-agent-acp", "title": title, "person": person,
		"plans": true, "askMode": "ask",
	}
}

func newApproverAccountFixture(t *testing.T, ps ProjectSettings) *factoryDefaultsFixture {
	t.Helper()
	f := newFactoryDefaultsFixture(t)
	f.agent.results["config/get"] = factoryPoolModelConfig()
	f.srv.SetWebIdentity(WebIdentity{Network: "unix", Header: "X-Auth-User"})
	f.putSettings(t, f.root, ps)
	f.agent.results["config/external_agents"] = externalAgentsAnswer(true, map[string]any{
		"claude":     approverAccountEntry("Claude Agent", "other@example.com"),
		"claude@sam": approverAccountEntry("Claude Agent (Sam)", "sam@example.com"),
		"claude@bob": approverAccountEntry("Claude Agent (bob)", "bob@example.com"),
	})
	return f
}

func (f *factoryDefaultsFixture) agentDraft(t *testing.T, requestID string, implementer, reviewer, followUp json.RawMessage) FactoryItem {
	t.Helper()
	req := f.handoff(requestID, f.root)
	req.Config.TargetBranch = "main"
	req.Config.ImplementerRouting = implementer
	req.Config.ReviewerRouting = reviewer
	req.Config.FollowUpReviewerRouting = followUp
	return f.created(t, req)
}

func routeAgentOf(t *testing.T, route json.RawMessage) (string, map[string]string) {
	t.Helper()
	parsed, ok := factoryAgentRouteOf(route)
	if !ok {
		t.Fatalf("route %s does not name an agent", route)
	}
	return parsed.Agent, parsed.Options
}

func TestApprovedWorkUsesTheApproversAccount(t *testing.T) {
	f := newApproverAccountFixture(t, ProjectSettings{AgentAccount: contract.AgentAccountApprover})
	item := f.agentDraft(t, "create-1",
		agentRouteJSON("claude@bob", map[string]string{"model": "haiku"}),
		agentRouteJSON("claude", map[string]string{"model": "sonnet"}),
		agentRouteJSON("claude@bob", map[string]string{"effort": "low"}))
	approved, err := approveAs(t, f, item, "sam@example.com", "approve-sam")
	if err != nil {
		t.Fatalf("approve as sam: %v", err)
	}
	conf := approved.Approvals[0].Config
	for _, tc := range []struct {
		name   string
		route  json.RawMessage
		option string
		value  string
	}{
		{"implementer", conf.ImplementerRouting, "model", "haiku"},
		{"reviewer", conf.ReviewerRouting, "model", "sonnet"},
		{"follow-up reviewer", conf.FollowUpReviewerRouting, "effort", "low"},
	} {
		agent, options := routeAgentOf(t, tc.route)
		if agent != "claude@sam" {
			t.Errorf("%s agent = %q, want claude@sam", tc.name, agent)
		}
		if options[tc.option] != tc.value {
			t.Errorf("%s options = %v, want %s=%s kept", tc.name, options, tc.option, tc.value)
		}
	}
}

func TestTheApproversNamedAccountIsKept(t *testing.T) {
	f := newApproverAccountFixture(t, ProjectSettings{AgentAccount: contract.AgentAccountApprover})
	f.agent.results["config/external_agents"] = externalAgentsAnswer(true, map[string]any{
		"claude":      approverAccountEntry("Claude Agent", "other@example.com"),
		"claude@anna": approverAccountEntry("Claude Agent (anna)", "sam@example.com"),
		"claude@sam":  approverAccountEntry("Claude Agent (Sam)", "sam@example.com"),
		"claude@bob":  approverAccountEntry("Claude Agent (bob)", "bob@example.com"),
	})
	item := f.agentDraft(t, "create-1",
		agentRouteJSON("claude@sam", nil),
		json.RawMessage(`{"model":"test/model"}`),
		nil)
	approved, err := approveAs(t, f, item, "sam@example.com", "approve-sam")
	if err != nil {
		t.Fatalf("approve as sam: %v", err)
	}
	agent, _ := routeAgentOf(t, approved.Approvals[0].Config.ImplementerRouting)
	if agent != "claude@sam" {
		t.Fatalf("agent = %q, want the named claude@sam kept over anna", agent)
	}
}

func TestAnApproverWithNoAccountIsRefused(t *testing.T) {
	f := newApproverAccountFixture(t, ProjectSettings{AgentAccount: contract.AgentAccountApprover})
	item := f.agentDraft(t, "create-1",
		agentRouteJSON("claude@sam", nil),
		json.RawMessage(`{"model":"test/model"}`),
		nil)
	_, err := approveAs(t, f, item, "eve@example.com", "approve-eve")
	if err == nil || !strings.Contains(err.Error(), "this project uses the approver's own Claude Agent, and eve@example.com has none here") {
		t.Fatalf("approval as bob = %v, want the no-account refusal", err)
	}
	if refusal, ok := factoryRefusalOf(err); !ok || refusal.Field != "config.implementerRouting" {
		t.Fatalf("refusal = %+v, want the implementerRouting field", refusal)
	}
}

func TestAnUnknownApproverIsRefused(t *testing.T) {
	f := newApproverAccountFixture(t, ProjectSettings{AgentAccount: contract.AgentAccountApprover})
	item := f.agentDraft(t, "create-1",
		agentRouteJSON("claude@sam", nil),
		json.RawMessage(`{"model":"test/model"}`),
		nil)
	api := f.api.(*factoryAPI)
	ctx := WithActor(actorCtx("bob@example.com"), Actor{Kind: ActorClient, Name: "c1"})
	_, err := api.Command(ctx, item.ID, FactoryCommand{
		RequestID: "approve-client", Kind: "approve", ExpectedVersion: item.Version,
		SettingsVersion: f.settingsVersion(t),
	})
	if err == nil || !strings.Contains(err.Error(), "this project uses the approver's own Claude Agent, and Marshal cannot tell who is approving") {
		t.Fatalf("approval as a non-person = %v, want the unknown-approver refusal", err)
	}
}

func TestTheApproversSignedOutAccountIsRefused(t *testing.T) {
	f := newApproverAccountFixture(t, ProjectSettings{AgentAccount: contract.AgentAccountApprover})
	agents := map[string]any{
		"claude":     approverAccountEntry("Claude Agent", "other@example.com"),
		"claude@sam": approverAccountEntry("Claude Agent (Sam)", "sam@example.com"),
		"claude@bob": approverAccountEntry("Claude Agent (bob)", "bob@example.com"),
	}
	sam := agents["claude@sam"].(map[string]any)
	sam["problem"] = "Claude Agent (Sam) has not signed in yet"
	f.agent.results["config/external_agents"] = externalAgentsAnswer(true, agents)
	item := f.agentDraft(t, "create-1",
		agentRouteJSON("claude", nil),
		json.RawMessage(`{"model":"test/model"}`),
		nil)
	_, err := approveAs(t, f, item, "sam@example.com", "approve-sam")
	if err == nil || !strings.Contains(err.Error(), "has not signed in yet") {
		t.Fatalf("approval on a signed-out account = %v, want the sign-in refusal", err)
	}
}

func TestTheOwnerSocketKeepsTheNamedAccount(t *testing.T) {
	f := newApproverAccountFixture(t, ProjectSettings{AgentAccount: contract.AgentAccountApprover})
	item := f.agentDraft(t, "create-1",
		agentRouteJSON("claude@bob", nil),
		json.RawMessage(`{"model":"test/model"}`),
		nil)
	approved, err := approveAs(t, f, item, "", "approve-owner")
	if err != nil {
		t.Fatalf("approve as the owner: %v", err)
	}
	agent, _ := routeAgentOf(t, approved.Approvals[0].Config.ImplementerRouting)
	if agent != "claude@bob" {
		t.Fatalf("agent = %q, want claude@bob kept for the owner socket", agent)
	}
}

func TestAModelRouteIsNotMoved(t *testing.T) {
	f := newApproverAccountFixture(t, ProjectSettings{AgentAccount: contract.AgentAccountApprover})
	item := f.agentDraft(t, "create-1",
		json.RawMessage(`{"model":"test/model"}`),
		json.RawMessage(`{"model":"test/model"}`),
		nil)
	approved, err := approveAs(t, f, item, "sam@example.com", "approve-sam")
	if err != nil {
		t.Fatalf("approve as sam: %v", err)
	}
	if got := strings.TrimSpace(string(approved.Approvals[0].Config.ImplementerRouting)); got != `{"model":"test/model"}` {
		t.Fatalf("implementer route = %s, want the model route unchanged", got)
	}
	if got := strings.TrimSpace(string(approved.Approvals[0].Config.ReviewerRouting)); got != `{"model":"test/model"}` {
		t.Fatalf("reviewer route = %s, want the model route unchanged", got)
	}
}

func TestTheDraftKeepsItsAccount(t *testing.T) {
	f := newApproverAccountFixture(t, ProjectSettings{AgentAccount: contract.AgentAccountApprover})
	item := f.agentDraft(t, "create-1",
		agentRouteJSON("claude@bob", nil),
		json.RawMessage(`{"model":"test/model"}`),
		nil)
	approved, err := approveAs(t, f, item, "sam@example.com", "approve-sam")
	if err != nil {
		t.Fatalf("approve as sam: %v", err)
	}
	stored, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	agent, _ := routeAgentOf(t, stored.Draft.Config.ImplementerRouting)
	if agent != "claude@bob" {
		t.Fatalf("draft agent = %q, want claude@bob kept in the draft", agent)
	}
	found := false
	for _, ev := range approved.History {
		if ev.Kind == "approve" {
			found = true
			if ev.Message != "draft approved and queued, on the approver's own account" {
				t.Fatalf("approve event message = %q", ev.Message)
			}
		}
	}
	if !found {
		t.Fatal("the approval wrote no approve event")
	}
}

func TestAHandChosenRouteKeepsItsAccount(t *testing.T) {
	f := newApproverAccountFixture(t, ProjectSettings{AgentAccount: contract.AgentAccountApprover})
	item := f.agentDraft(t, "create-1",
		agentRouteJSON("claude@sam", nil),
		json.RawMessage(`{"model":"test/model"}`),
		nil)
	approved, err := approveAs(t, f, item, "sam@example.com", "approve-sam")
	if err != nil {
		t.Fatalf("approve as sam: %v", err)
	}
	api := f.api.(*factoryAPI)
	changed, err := api.Command(actorCtx("sam@example.com"), approved.ID, FactoryCommand{
		RequestID: "set-route-bob", Kind: "set_route", ExpectedVersion: approved.Version,
		ImplementerRouting: agentRouteJSON("claude@bob", nil),
	})
	if err != nil {
		t.Fatalf("set_route = %v", err)
	}
	agent, _ := routeAgentOf(t, changed.Approvals[len(changed.Approvals)-1].Config.ImplementerRouting)
	if agent != "claude@bob" {
		t.Fatalf("hand-chosen agent = %q, want claude@bob kept", agent)
	}
}

func TestAgentAccountIsValidated(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	rec := doReq(t, f.srv, http.MethodPut, "/api/projects/settings?root="+f.root,
		ProjectSettings{AgentAccount: "someone"}, f.headers())
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("put bad agentAccount = %d %s, want 400", rec.Code, rec.Body.String())
	}
	var body map[string]string
	decodeBody(t, rec, &body)
	if !strings.Contains(body["error"], "agentAccount must be approver or empty") {
		t.Fatalf("refusal = %v, want the agentAccount message", body)
	}
}

func TestWithoutTheSettingNothingMoves(t *testing.T) {
	f := newApproverAccountFixture(t, ProjectSettings{})
	item := f.agentDraft(t, "create-1",
		agentRouteJSON("claude@bob", map[string]string{"model": "haiku"}),
		json.RawMessage(`{"model":"test/model"}`),
		nil)
	approved, err := approveAs(t, f, item, "sam@example.com", "approve-sam")
	if err != nil {
		t.Fatalf("approve as sam: %v", err)
	}
	agent, options := routeAgentOf(t, approved.Approvals[0].Config.ImplementerRouting)
	if agent != "claude@bob" || options["model"] != "haiku" {
		t.Fatalf("implementer route = %s %v, want the named account unchanged", agent, options)
	}
	for _, ev := range approved.History {
		if ev.Kind == "approve" && ev.Message != "draft approved and queued" {
			t.Fatalf("approve event message = %q, want the plain message", ev.Message)
		}
	}
}

func TestAnMCPApprovalUsesTheApproversAccount(t *testing.T) {
	f := newApproverAccountFixture(t, ProjectSettings{AgentAccount: contract.AgentAccountApprover})
	item := f.agentDraft(t, "create-1",
		agentRouteJSON("claude@bob", nil),
		json.RawMessage(`{"model":"test/model"}`),
		nil)
	api := f.api.(*factoryAPI)
	approved, err := api.CommandAuthorized(actorCtx("sam@example.com"), item.ID, FactoryCommand{
		RequestID: "mcp-approve-1", Kind: "approve", ExpectedVersion: item.Version,
	}, factoryPrincipal{
		ClientID: "c1", Action: "factory.approve_and_queue",
		Actor: Actor{Kind: ActorPerson, Name: "sam@example.com"},
	})
	if err != nil {
		t.Fatalf("CommandAuthorized approve: %v", err)
	}
	agent, _ := routeAgentOf(t, approved.Approvals[0].Config.ImplementerRouting)
	if agent != "claude@sam" {
		t.Fatalf("MCP-approved agent = %q, want claude@sam", agent)
	}
}
