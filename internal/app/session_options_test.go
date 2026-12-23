package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/llm/routing"
	"marshal/internal/llm/schema"
	"marshal/internal/trust"
)

// sessionOptionsRuntime builds a Runtime over local and remote providers whose
// models advertise effort controls, so options and choices validate against the
// same catalog a session's own routing does.
func sessionOptionsRuntime(t *testing.T) (*Runtime, *session.State) {
	t.Helper()
	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"p":      {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1", APIKey: "test"},
		"q":      {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1", APIKey: "test"},
		"remote": {Type: "openai_compatible", BaseURL: "https://remote.example/v1", APIKey: "test"},
	}
	cfg.Privacy.RemoteProvidersAllowed = false
	cfg.Models.Default = "p/m"
	cfg.Models.Overrides = map[string]routing.ModelOverride{
		"p/m":       {Thinking: "high", ThinkingOptions: &schema.ThinkingOptions{Levels: []string{"low", "medium", "high"}}},
		"q/ml":      {ThinkingOptions: &schema.ThinkingOptions{Levels: []string{"low", "high"}}},
		"q/m2":      {ThinkingOptions: &schema.ThinkingOptions{Levels: []string{"medium"}}},
		"remote/rm": {},
	}
	cfg.Indexing.EmbeddingModel = "p/nomic-embed-text"
	state := session.New(cfg, t.TempDir(), time.Unix(100, 0), session.Persistence{})
	state.SetActiveRoute(session.RouteInfo{Active: true, Preset: "p/m", Provider: "p", Model: "m",
		Thinking: "high", ReasoningCapable: true})
	rt := &Runtime{Config: cfg, State: state, DataDir: t.TempDir()}
	return rt, state
}

func optionByID(options []acpwire.AgentOption, id string) (acpwire.AgentOption, bool) {
	for _, option := range options {
		if option.ID == id {
			return option, true
		}
	}
	return acpwire.AgentOption{}, false
}

func optionValues(option acpwire.AgentOption) []string {
	out := make([]string, 0, len(option.Values))
	for _, value := range option.Values {
		out = append(out, value.Value)
	}
	return out
}

func TestSessionOptionsListsModelsAndEffort(t *testing.T) {
	rt, _ := sessionOptionsRuntime(t)
	options := rt.SessionOptions()
	if len(options) != 2 {
		t.Fatalf("SessionOptions = %+v, want a model and an effort option", options)
	}
	model, ok := optionByID(options, "model")
	if !ok || model.Category != "model" {
		t.Fatalf("model option = %+v, want category model", model)
	}
	if model.Current != "p/m" {
		t.Fatalf("model current = %q, want the active route's p/m", model.Current)
	}
	// p/m is the default and the active route; q/m2 and q/ml are overrides
	// sorted by provider then model. The forbidden remote provider and the
	// embedding model are left out.
	if got, want := strings.Join(optionValues(model), ","), "p/m,q/m2,q/ml"; got != want {
		t.Fatalf("model values = %s, want %s", got, want)
	}
	for _, value := range model.Values {
		if value.Value == "p/m" && (value.Name != "m" || value.Description != "p") {
			t.Fatalf("p/m value = %+v, want name m and description p", value)
		}
	}
	effort, ok := optionByID(options, "effort")
	if !ok || effort.Category != "thought_level" {
		t.Fatalf("effort option = %+v, want category thought_level", effort)
	}
	if effort.Current != "high" {
		t.Fatalf("effort current = %q, want the active route's high", effort.Current)
	}
	if got, want := strings.Join(optionValues(effort), ","), ",low,medium,high"; got != want {
		t.Fatalf("effort values = %s, want %s", got, want)
	}
	if effort.Values[0].Name != "Default" {
		t.Fatalf("the empty effort's name = %q, want Default", effort.Values[0].Name)
	}
}

func TestSessionOptionsRefusesWhatItDoesNotOffer(t *testing.T) {
	rt, state := sessionOptionsRuntime(t)
	refused := func(id, value, want string) {
		t.Helper()
		_, err := rt.SetSessionOption(id, value)
		if err == nil {
			t.Fatalf("%s = %q: want it refused", id, value)
		}
		var refusal *session.OptionRefusal
		if !errors.As(err, &refusal) {
			t.Fatalf("%s = %q = %T %v, want *session.OptionRefusal", id, value, err, err)
		}
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("%s = %q = %q, want it to name %q", id, value, err.Error(), want)
		}
	}
	refused("model", "remote/rm", "remote")
	refused("model", "p/ghost", "not offered")
	refused("effort", "max", "not offered")
	refused("temperature", "hot", "temperature")
	if got := state.RouteChoice(); got != (session.RouteChoice{}) {
		t.Fatalf("a refused choice changed the session's route choice to %+v", got)
	}
}

// TestSessionOptionEffortDuringATurnForAChosenModel: a model chosen mid-turn
// changes the model the effort menu describes, so an effort that model offers
// is recorded for it instead of being validated against the running route.
func TestSessionOptionEffortDuringATurnForAChosenModel(t *testing.T) {
	rt, state := sessionOptionsRuntime(t)
	state.SetTurnRoute(session.RouteInfo{Provider: "p", Model: "m", Thinking: "high"})
	before := state.ActiveRoute()
	if _, err := rt.SetSessionOption("model", "q/ml"); err != nil {
		t.Fatalf("SetSessionOption(model q/ml): %v", err)
	}
	// q/ml offers low; the running p/m offers low, medium and high, so a
	// level only the running route offers must still be the chosen model's.
	if _, err := rt.SetSessionOption("effort", "low"); err != nil {
		t.Fatalf("SetSessionOption(effort low) for the chosen model: %v", err)
	}
	if got := state.RouteChoice(); got.Model != "q/ml" || got.Thinking != "low" {
		t.Fatalf("choice = %+v, want q/ml at low", got)
	}
	if got := state.ActiveRoute(); got != before {
		t.Fatalf("active route during the turn = %+v, want the running %+v", got, before)
	}
	if got := state.EffortOverride(); got != (session.EffortOverride{}) {
		t.Fatalf("effort override during the turn = %+v, want none for the running model", got)
	}
}

func TestSessionOptionEffortKeptOrDroppedOnModelChange(t *testing.T) {
	rt, state := sessionOptionsRuntime(t)
	if _, err := rt.SetSessionOption("model", "p/m"); err != nil {
		t.Fatalf("SetSessionOption(model p/m): %v", err)
	}
	if _, err := rt.SetSessionOption("effort", "high"); err != nil {
		t.Fatalf("SetSessionOption(effort high): %v", err)
	}
	if got := state.RouteChoice(); got.Model != "p/m" || got.Thinking != "high" {
		t.Fatalf("choice = %+v, want p/m at high", got)
	}
	// q/ml offers high: the chosen effort is kept.
	if _, err := rt.SetSessionOption("model", "q/ml"); err != nil {
		t.Fatalf("SetSessionOption(model q/ml): %v", err)
	}
	if got := state.RouteChoice(); got.Model != "q/ml" || got.Thinking != "high" {
		t.Fatalf("choice after changing to q/ml = %+v, want q/ml at high", got)
	}
	if got := state.ActiveRoute(); got.Provider != "q" || got.Model != "ml" || got.Thinking != "high" {
		t.Fatalf("active route = %+v, want q/ml at high", got)
	}
	// q/m2 offers only medium: the effort returns to the new model's default.
	if _, err := rt.SetSessionOption("model", "q/m2"); err != nil {
		t.Fatalf("SetSessionOption(model q/m2): %v", err)
	}
	if got := state.RouteChoice(); got.Model != "q/m2" || got.Thinking != "" {
		t.Fatalf("choice after changing to q/m2 = %+v, want q/m2 at the model default", got)
	}
	options := rt.SessionOptions()
	effort, ok := optionByID(options, "effort")
	if !ok || effort.Current != "" {
		t.Fatalf("effort option after the drop = %+v, want the Default value", effort)
	}
}

func TestSessionOptionModelDuringATurnLeavesTheRunningRoute(t *testing.T) {
	rt, state := sessionOptionsRuntime(t)
	state.SetTurnRoute(session.RouteInfo{Provider: "p", Model: "m", Thinking: "high"})
	before := state.ActiveRoute()
	if _, err := rt.SetSessionOption("model", "q/ml"); err != nil {
		t.Fatalf("SetSessionOption(model q/ml): %v", err)
	}
	if got := state.ActiveRoute(); got != before {
		t.Fatalf("active route during a turn = %+v, want the running %+v", got, before)
	}
	if got := state.RouteChoice(); got.Model != "q/ml" {
		t.Fatalf("choice = %+v, want q/ml recorded for the next turn", got)
	}
	state.ClearTurnRoute()
	if _, err := rt.SetSessionOption("model", "q/m2"); err != nil {
		t.Fatalf("SetSessionOption(model q/m2): %v", err)
	}
	if got := state.ActiveRoute(); got.Model != "m2" || got.Provider != "q" {
		t.Fatalf("active route between turns = %+v, want q/m2 at once", got)
	}
}

// sessionOptionsProject writes a working directory and a user config with
// local providers and two chat models, so a real runtime can be started,
// reloaded and restored.
func sessionOptionsProject(t *testing.T) (dir, home string) {
	t.Helper()
	dir = t.TempDir()
	home = t.TempDir()
	cfgDir := filepath.Join(home, ".config", "marshal")
	if err := os.MkdirAll(cfgDir, 0755); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}
	const content = `[providers.p]
type = "openai_compatible"
base_url = "http://localhost:11434/v1"
api_key = "test"

[providers.q]
type = "openai_compatible"
base_url = "http://localhost:11434/v1"
api_key = "test"

[models]
default = "p/m"

[models.overrides."q/ml"]
thinking_options = { levels = ["low", "high"] }
`
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte(content), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return dir, home
}

func TestSessionOptionChoiceSurvivesRestart(t *testing.T) {
	dir, home := sessionOptionsProject(t)
	ctx := context.Background()
	rt, err := StartRuntime(ctx,
		WithWorkingDir(dir),
		WithHomeDir(home),
		WithTrustResolver(&fakeTrustResolver{decision: trust.DecisionTrustPermanent}),
		WithNow(func() time.Time { return time.Unix(100, 0) }),
	)
	if err != nil {
		t.Fatalf("StartRuntime: %v", err)
	}
	if _, err := rt.SetSessionOption("model", "q/ml"); err != nil {
		t.Fatalf("SetSessionOption(model q/ml): %v", err)
	}
	if _, err := rt.SetSessionOption("effort", "low"); err != nil {
		t.Fatalf("SetSessionOption(effort low): %v", err)
	}
	sessionID := rt.SessionID
	if err := rt.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}

	restored, err := StartRuntime(ctx,
		WithWorkingDir(dir),
		WithHomeDir(home),
		WithTrustResolver(&fakeTrustResolver{decision: trust.DecisionTrustPermanent}),
		WithNow(func() time.Time { return time.Unix(200, 0) }),
		WithExistingSession(sessionID),
	)
	if err != nil {
		t.Fatalf("restore StartRuntime: %v", err)
	}
	defer restored.Close(ctx)
	got := restored.State.ConfigSnapshot().SessionRouting
	if got.Model != "q/ml" || got.Thinking != "low" {
		t.Fatalf("restored SessionRouting = %+v, want q/ml at low", got)
	}
	if route := restored.State.ActiveRoute(); route.Provider != "q" || route.Model != "ml" {
		t.Fatalf("restored active route = %+v, want q/ml", route)
	}
	model, ok := optionByID(restored.SessionOptions(), "model")
	if !ok || model.Current != "q/ml" {
		t.Fatalf("restored model option = %+v, want current q/ml", model)
	}
}

func TestSessionOptionChoiceSurvivesReload(t *testing.T) {
	dir, home := sessionOptionsProject(t)
	ctx := context.Background()
	rt, err := StartRuntime(ctx,
		WithWorkingDir(dir),
		WithHomeDir(home),
		WithTrustResolver(&fakeTrustResolver{decision: trust.DecisionTrustPermanent}),
		WithNow(func() time.Time { return time.Unix(100, 0) }),
	)
	if err != nil {
		t.Fatalf("StartRuntime: %v", err)
	}
	defer rt.Close(ctx)
	if _, err := rt.SetSessionOption("model", "q/ml"); err != nil {
		t.Fatalf("SetSessionOption(model q/ml): %v", err)
	}
	reloaded := rt.Config
	reloaded.SessionRouting = config.SessionRouting{}
	if err := reloadAgentRuntime(ctx, reloaded, rt); err != nil {
		t.Fatalf("reloadAgentRuntime: %v", err)
	}
	if route := rt.State.ActiveRoute(); route.Provider != "q" || route.Model != "ml" {
		t.Fatalf("active route after reload = %+v, want the chosen q/ml", route)
	}
	model, ok := optionByID(rt.SessionOptions(), "model")
	if !ok || model.Current != "q/ml" {
		t.Fatalf("model option after reload = %+v, want current q/ml", model)
	}
}

func TestSessionOptionChoiceLeavesAnotherSessionAlone(t *testing.T) {
	dir, home := sessionOptionsProject(t)
	ctx := context.Background()
	rt1, err := StartRuntime(ctx,
		WithWorkingDir(dir),
		WithHomeDir(home),
		WithTrustResolver(&fakeTrustResolver{decision: trust.DecisionTrustPermanent}),
		WithNow(func() time.Time { return time.Unix(100, 0) }),
	)
	if err != nil {
		t.Fatalf("first StartRuntime: %v", err)
	}
	defer rt1.Close(ctx)
	rt2, err := StartRuntime(ctx,
		WithWorkingDir(dir),
		WithHomeDir(home),
		WithTrustResolver(&fakeTrustResolver{decision: trust.DecisionTrustPermanent}),
		WithNow(func() time.Time { return time.Unix(200, 0) }),
	)
	if err != nil {
		t.Fatalf("second StartRuntime: %v", err)
	}
	defer rt2.Close(ctx)
	if _, err := rt1.SetSessionOption("model", "q/ml"); err != nil {
		t.Fatalf("SetSessionOption(model q/ml): %v", err)
	}
	if got := rt2.State.RouteChoice(); got != (session.RouteChoice{}) {
		t.Fatalf("the second session's choice = %+v, want none", got)
	}
	if route := rt2.State.ActiveRoute(); route.Model != "m" {
		t.Fatalf("the second session's active route = %+v, want the default p/m", route)
	}
	model, ok := optionByID(rt2.SessionOptions(), "model")
	if !ok || model.Current != "p/m" {
		t.Fatalf("the second session's model option = %+v, want current p/m", model)
	}
}
