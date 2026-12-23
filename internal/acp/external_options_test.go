package acp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"marshal/internal/acp/service"
	"marshal/internal/acpclient/rpc"
	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/extagent/extagenttest"
)

func optionsModelAndEffort() []extagenttest.Option {
	return []extagenttest.Option{
		{
			ID: "model", Category: "model", Name: "Model", Current: "opus",
			Values: []extagenttest.OptionValue{
				{Value: "opus", Name: "Opus"},
				{Value: "sonnet", Name: "Sonnet"},
				{Value: "haiku", Name: "Haiku"},
			},
		},
		{
			ID: "thought_level", Category: "thought_level", Name: "Effort", Current: "high",
			Values: []extagenttest.OptionValue{
				{Value: "low", Name: "Low"},
				{Value: "high", Name: "High"},
			},
		},
	}
}

// TestAgentOptionsRouteNamesTheAgentsModelAndEffort: a session on an external
// agent names no model before the agent runs, then the agent's model and
// effort, in status and in the route update.
func TestAgentOptionsRouteNamesTheAgentsModelAndEffort(t *testing.T) {
	p := newExternalProject(t)
	p.agent.Options = optionsModelAndEffort()
	h := p.serve(t, true)

	res := h.newSession(t, externalSession())
	// Before the agent has run: Marshal's active route (none here) is never
	// named for the external session.
	if got := h.status(t, res.SessionID).ActiveRoute.Model; got != "" {
		t.Fatalf("before the agent runs the status names %q", got)
	}

	h.prompt(t, res.SessionID, "go")
	status := h.status(t, res.SessionID)
	if status.ActiveRoute.Model != "Opus" || status.ActiveRoute.Thinking != "High" {
		t.Fatalf("status route = %+v, want Opus at High", status.ActiveRoute)
	}
	if status.TurnRoute == nil || status.TurnRoute.Model != "Opus" || status.TurnRoute.Thinking != "High" {
		t.Fatalf("status turn route = %+v, want Opus at High", status.TurnRoute)
	}
	params := h.waitFrame(t, "session/update", `"model":"Opus"`)
	if !strings.Contains(string(params), `"thinking":"High"`) {
		t.Fatalf("the frame naming Opus does not carry High: %s", params)
	}
}

// TestRouteOfNamesTheExternalModelAndEffort: a session marked as an external
// agent's names the agent's model and effort in its route summary, and never
// Marshal's active route; before the agent has said, it names nothing.
func TestRouteOfNamesTheExternalModelAndEffort(t *testing.T) {
	state := session.New(config.Default(), "/tmp", time.Now(), session.Persistence{})
	state.SetActiveRoute(session.RouteInfo{Preset: "p", Provider: "p", Model: "deepseek"})

	state.SetExternalRoute("", "")
	if got := routeOf(state); got != (routeSummary{}) {
		t.Fatalf("an unsettled external route reported %+v", got)
	}

	state.SetExternalRoute("Opus", "High")
	got := routeOf(state)
	if got.model != "Opus" || got.effort != "High" {
		t.Fatalf("routeOf = %+v, want Opus at High", got)
	}
	wire := got.wire()
	if wire["model"] != "Opus" || wire["effort"] != "High" {
		t.Fatalf("route wire = %+v", wire)
	}
	if _, has := wire["provider"]; has {
		t.Fatalf("the external route named a provider: %+v", wire)
	}

	// Marshal's own session is unchanged.
	own := session.New(config.Default(), "/tmp", time.Now(), session.Persistence{})
	own.SetActiveRoute(session.RouteInfo{Preset: "p", Provider: "p", Model: "deepseek", Thinking: "low"})
	if got := routeOf(own); got.model != "deepseek" || got.effort != "" || got.provider != "p" {
		t.Fatalf("a Marshal session reported %+v", got)
	}
	if _, has := routeOf(own).wire()["effort"]; has {
		t.Fatal("a Marshal session's route carries an agent effort")
	}
}

// TestAgentOptionsMethodsOnAnExternalSession: a session on an external agent
// reports its options, takes a choice, and the chosen model reaches the agent
// before its first prompt.
func TestAgentOptionsMethodsOnAnExternalSession(t *testing.T) {
	p := newExternalProject(t)
	p.agent.Options = optionsModelAndEffort()
	h := p.serve(t, true)

	res := h.newSession(t, map[string]any{
		"externalAgent":        externalAgentName,
		"externalAgentOptions": map[string]string{"model": "sonnet"},
	})

	// The first turn starts the agent, which then reports its options and
	// applies the model chosen at session/new.
	h.prompt(t, res.SessionID, "go")
	var options acpwire.AgentOptions
	h.call(t, acpwire.MethodAgentOptions, map[string]any{"sessionId": res.SessionID}, &options)
	if len(options.Options) != 2 || options.Options[0].ID != "model" || options.Options[1].ID != "thought_level" {
		t.Fatalf("agent options = %+v, want model then effort", options.Options)
	}
	if options.Options[0].Current != "sonnet" {
		t.Fatalf("the model current = %q, want the chosen sonnet", options.Options[0].Current)
	}
	modelSet := func(value string) bool {
		for _, raw := range agentCalls(p.agent, "session/set_config_option") {
			var call struct {
				ConfigID string `json:"configId"`
				Value    string `json:"value"`
			}
			_ = json.Unmarshal(raw, &call)
			if call.ConfigID == "model" && call.Value == value {
				return true
			}
		}
		return false
	}
	if !modelSet("sonnet") {
		t.Fatal("the agent was never set to the model chosen at session/new")
	}

	var changed acpwire.AgentOptions
	h.call(t, acpwire.MethodSetAgentOption, map[string]any{
		"sessionId": res.SessionID, "id": "model", "value": "haiku",
	}, &changed)
	if changed.Options[0].Current != "haiku" {
		t.Fatalf("the model current after the change = %q, want haiku", changed.Options[0].Current)
	}

	h.prompt(t, res.SessionID, "next")
	if !modelSet("haiku") {
		t.Fatal("the agent was never set to haiku before the next prompt")
	}
}

// TestAgentOptionsRefusals: Marshal's own session answers an empty list and
// refuses a change; an option or value not offered is named; options without
// an external agent are refused by session/new.
func TestAgentOptionsRefusals(t *testing.T) {
	p := newExternalProject(t)
	p.agent.Options = optionsModelAndEffort()
	h := p.serve(t, true)

	own := h.newSession(t, nil)
	var options acpwire.AgentOptions
	h.call(t, acpwire.MethodAgentOptions, map[string]any{"sessionId": own.SessionID}, &options)
	if options.Options == nil || len(options.Options) != 0 {
		t.Fatalf("Marshal's own session options = %+v, want an empty non-nil list", options)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := h.callErr(ctx, acpwire.MethodSetAgentOption, map[string]any{
		"sessionId": own.SessionID, "id": "model", "value": "opus",
	}, nil)
	var coded *rpc.Error
	if !errors.As(err, &coded) || coded.Code != invalidParams {
		t.Fatalf("changing Marshal's own session option = %v, want invalid params", err)
	}
	// The refusal's sentence is the session's own, sent as it stands so the
	// bridge's routes and the Studio can say why (O10, F-SEC-37's safe
	// server-authored message).
	if !strings.Contains(coded.Message, "does not run on an external agent") {
		t.Fatalf("wire refusal = %q, want it to name the reason", coded.Message)
	}
	ownSess, ok := h.host.manager.Service(own.SessionID)
	if !ok {
		t.Fatal("no service for the Marshal session")
	}
	if _, err := ownSess.SetAgentOption("model", "opus"); err == nil ||
		!strings.Contains(err.Error(), "does not run on an external agent") {
		t.Errorf("refusal = %v, want it to say the session does not run on an external agent", err)
	}

	external := h.newSession(t, externalSession())
	err = h.callErr(ctx, acpwire.MethodSetAgentOption, map[string]any{
		"sessionId": external.SessionID, "id": "temperature", "value": "hot",
	}, nil)
	if !errors.As(err, &coded) || coded.Code != invalidParams {
		t.Fatalf("unknown option = %v, want invalid params", err)
	}
	if !strings.Contains(coded.Message, "temperature") {
		t.Fatalf("wire refusal = %q, want it to name the unknown option", coded.Message)
	}
	extSess, ok := h.host.manager.Service(external.SessionID)
	if !ok {
		t.Fatal("no service for the external session")
	}
	// The agent starts on the first prompt, so its offered options are known
	// before a change is validated against them.
	h.prompt(t, external.SessionID, "go")
	if _, err := extSess.SetAgentOption("temperature", "hot"); err == nil || !strings.Contains(err.Error(), "temperature") {
		t.Fatalf("unknown option = %v, want invalid params naming it", err)
	}
	if _, err := extSess.SetAgentOption("model", "giant"); err == nil || !strings.Contains(err.Error(), "giant") {
		t.Fatalf("unknown value = %v, want invalid params naming it", err)
	}

	_, err = h.createSession(t, map[string]any{
		"externalAgentOptions": map[string]string{"model": "opus"},
	})
	if !errors.As(err, &coded) || coded.Code != invalidParams {
		t.Fatalf("options without an external agent = %v, want invalid params", err)
	}
}

// TestBandEvidenceForAnExternalSessionNeverNamesMarshalRoute: with a Marshal
// active route set, an external session's band names no model before the agent
// runs and the agent's model and effort after, never Marshal's provider; a
// Marshal session's band is unchanged.
func TestBandEvidenceForAnExternalSessionNeverNamesMarshalRoute(t *testing.T) {
	state := session.New(config.Default(), "/tmp", time.Now(), session.Persistence{})
	state.SetActiveRoute(session.RouteInfo{Preset: "p", Provider: "p", Model: "deepseek", Thinking: "low"})
	state.SetExternalRoute("", "")
	if ev := service.BandEvidenceOf(state); ev.Model != "" || ev.Provider != "" || ev.Effort != "" {
		t.Fatalf("before the agent runs the band names %+v", ev)
	}
	state.SetExternalRoute("Opus", "High")
	if ev := service.BandEvidenceOf(state); ev.Model != "Opus" || ev.Provider != "" || ev.Effort != "High" {
		t.Fatalf("external band evidence = %+v, want Opus at High with no provider", ev)
	}
	own := session.New(config.Default(), "/tmp", time.Now(), session.Persistence{})
	own.SetActiveRoute(session.RouteInfo{Preset: "p", Provider: "p", Model: "deepseek", Thinking: "low"})
	if ev := service.BandEvidenceOf(own); ev.Model != "deepseek" || ev.Provider != "p" || ev.Effort != "" {
		t.Fatalf("Marshal band evidence = %+v, want deepseek from p with no effort", ev)
	}
}
