package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/llm/provider"
	"marshal/internal/llm/routing"
	"marshal/internal/llm/schema"
	"marshal/internal/pubsub"
	"marshal/internal/trust"
)

// directModelConfig is a config on the new schema: a flat default slot plus a
// sparse override, with no [models.presets] and no [agent_profiles] at all.
func directModelConfig() config.Config {
	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"ollama": {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1"},
	}
	cfg.Models.Default = "ollama/big"
	cfg.Models.Overrides = map[string]routing.ModelOverride{
		"ollama/big": {ContextWindow: 32768},
	}
	return cfg
}

// TestSessionRoutingDirectModelAndThinkingSurvivesReload pins that a session's
// {model, thinking} routing is preserved across a config reload, and that it
// routes the implementer to the session model rather than the config's default
// slot.
func TestSessionRoutingDirectModelAndThinkingSurvivesReload(t *testing.T) {
	ctx := context.Background()
	initialCfg := nativeToolAgentConfig("test-provider")
	initialCfg.SessionRouting = config.SessionRouting{Model: "test-provider/session-model", Thinking: "high"}

	state := session.New(initialCfg, t.TempDir(), time.Unix(100, 0), session.Persistence{})
	runner, reg, swarmRunner, _, _, jobMgr, _, _, _, _, _, _, err := buildAgentRunner(ctx, initialCfg, state, nil, 0, nil, "", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("initial buildAgentRunner: %v", err)
	}
	t.Cleanup(func() { _ = jobMgr.Shutdown(context.Background()) })

	rt := &Runtime{
		Runner:       runner,
		ToolRegistry: reg,
		SwarmRunner:  swarmRunner,
		JobManager:   jobMgr,
		State:        state,
		workCtx:      ctx,
	}

	// The reloaded config carries no session routing of its own: the runtime
	// must re-apply the session's, model and thinking together.
	reloaded := nativeToolAgentConfig("test-provider")
	if err := reloadAgentRuntime(ctx, reloaded, rt); err != nil {
		t.Fatalf("reloadAgentRuntime: %v", err)
	}
	got := rt.State.ConfigSnapshot().SessionRouting
	if got.Model != "test-provider/session-model" || got.Thinking != "high" {
		t.Fatalf("SessionRouting after reload = %+v, want the session's model and thinking preserved", got)
	}
}

// clearSessionEffort clears the interactive effort override and returns the
// resulting pending level, read from the effort_changed event the runtime
// publishes (the state keeps the override itself, not the last change).
func clearSessionEffort(t *testing.T, rt *Runtime, state *session.State) string {
	t.Helper()
	broker := pubsub.NewBroker[session.Event]()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := broker.Subscribe(ctx)
	state.SetEventBroker(broker)
	if _, err := rt.SetSessionEffort(""); err != nil {
		t.Fatalf("SetSessionEffort(clear): %v", err)
	}
	select {
	case ev := <-ch:
		if ev.Payload.Effort == nil {
			t.Fatalf("event %q carried no effort payload", ev.Type)
		}
		return ev.Payload.Effort.Pending
	case <-time.After(time.Second):
		t.Fatal("no effort_changed event published")
	}
	return ""
}

// TestSetSessionEffortReadsModelOverrideAndSessionThinking pins the thinking
// precedence SetSessionEffort relies on: clearing the interactive effort
// restores the session's own thinking when set, else the sparse model
// override's — never a [models.presets] entry, which need not exist.
func TestSetSessionEffortReadsModelOverrideAndSessionThinking(t *testing.T) {
	levels := []string{"low", "medium", "high"}

	// No session thinking: the model override's thinking is restored.
	cfg := directModelConfig()
	cfg.Models.Overrides = map[string]routing.ModelOverride{
		"ollama/big": {Thinking: "medium", ThinkingOptions: &schema.ThinkingOptions{Levels: levels}},
	}
	state := session.New(cfg, t.TempDir(), time.Unix(100, 0), session.Persistence{})
	state.SetActiveRoute(session.RouteInfo{Active: true, Provider: "ollama", Model: "big", ReasoningCapable: true})
	rt := &Runtime{State: state, DataDir: t.TempDir()}

	if _, err := rt.SetSessionEffort("low"); err != nil {
		t.Fatalf("SetSessionEffort(low): %v", err)
	}
	if got, want := clearSessionEffort(t, rt, state), "medium"; got != want {
		t.Fatalf("cleared pending effort = %q, want the override's %q", got, want)
	}

	// The session's own thinking wins over the model override.
	cfg = directModelConfig()
	cfg.Models.Overrides = map[string]routing.ModelOverride{
		"ollama/big": {Thinking: "medium", ThinkingOptions: &schema.ThinkingOptions{Levels: levels}},
	}
	cfg.SessionRouting = config.SessionRouting{Thinking: "high"}
	state = session.New(cfg, t.TempDir(), time.Unix(100, 0), session.Persistence{})
	state.SetActiveRoute(session.RouteInfo{Active: true, Provider: "ollama", Model: "big", ReasoningCapable: true})
	rt = &Runtime{State: state, DataDir: t.TempDir()}

	if got, want := clearSessionEffort(t, rt, state), "high"; got != want {
		t.Fatalf("cleared pending effort = %q, want the session's %q", got, want)
	}

	// Neither: clearing lands on "", the provider default.
	cfg = directModelConfig()
	state = session.New(cfg, t.TempDir(), time.Unix(100, 0), session.Persistence{})
	state.SetActiveRoute(session.RouteInfo{Active: true, Provider: "ollama", Model: "big", ReasoningCapable: true})
	rt = &Runtime{State: state, DataDir: t.TempDir()}
	if got := clearSessionEffort(t, rt, state); got != "" {
		t.Fatalf("cleared pending effort = %q, want the provider default", got)
	}
}

// TestStoredSessionRoutingCarriesModelAndThinking pins that the record a
// session's routing is kept as carries {model, thinking} alongside the legacy
// profile fields, so a restore re-runs the session on the route it started
// with instead of the host's default slot.
func TestStoredSessionRoutingCarriesModelAndThinking(t *testing.T) {
	want := config.SessionRouting{Model: "ollama/big", Thinking: "high"}
	got := sessionRoutingFromStored(storedSessionRouting(want))
	if got.Model != want.Model || got.Thinking != want.Thinking {
		t.Fatalf("round trip = %+v, want %+v", got, want)
	}

	// The legacy fields still round-trip with them.
	mixed := config.SessionRouting{
		Model:     "ollama/big",
		Thinking:  "low",
		Profile:   "single",
		Role:      routing.RoleReviewer,
		Overrides: map[routing.AgentRole]string{routing.RoleTitle: "ollama/small"},
	}
	got = sessionRoutingFromStored(storedSessionRouting(mixed))
	if got.Model != mixed.Model || got.Thinking != mixed.Thinking ||
		got.Profile != mixed.Profile || got.Role != mixed.Role ||
		got.Overrides[routing.RoleTitle] != "ollama/small" {
		t.Fatalf("round trip = %+v, want %+v", got, mixed)
	}
}

// TestStartRuntimeRejectsInvalidSessionModelOrThinking pins that a bad session
// model reference or thinking token is refused at start with
// ErrInvalidSessionRouting, before any session row exists.
func TestStartRuntimeRejectsInvalidSessionModelOrThinking(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".marshal"), 0755); err != nil {
		t.Fatalf("mkdir .marshal: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".marshal", "config.toml"), []byte(`[project]
name = "direct-routing"

[providers.ollama]
type = "openai_compatible"
base_url = "http://localhost:11434/v1"

[models]
default = "ollama/big"
`), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	for _, tc := range []struct {
		name     string
		model    string
		thinking string
	}{
		{"unknown provider", "ghost/model", ""},
		{"malformed reference", "noslash", ""},
		{"whitespace thinking", "", "very high"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			_, err := StartRuntime(ctx,
				WithWorkingDir(dir),
				WithHomeDir(t.TempDir()),
				WithTrustResolver(&fakeTrustResolver{decision: trust.DecisionTrustPermanent}),
				WithSessionModelRouting(tc.model, tc.thinking),
			)
			if err == nil {
				t.Fatalf("StartRuntime accepted %+v", tc)
			}
			if !errors.Is(err, ErrInvalidSessionRouting) {
				t.Fatalf("error = %v, want ErrInvalidSessionRouting", err)
			}
		})
	}
}

// TestModelOverrideFieldFallsBackToLegacyPreset pins that startup validation
// and the interactive effort path read model tuning through one lookup. The
// startup check used to read [models.overrides] alone, so a config whose
// thinking_options still lived in a legacy [models.presets] entry validated
// against nil options — which accept any level — while /effort enforced the
// advertised set on the very next call.
func TestModelOverrideFieldFallsBackToLegacyPreset(t *testing.T) {
	opts := &schema.ThinkingOptions{Levels: []string{"low", "high"}}

	// Tuning carried only by the legacy preset: the lookup must find it.
	cfg := config.Default()
	cfg.Models.Presets = map[string]routing.ModelPreset{
		"ollama/big": {Provider: "ollama", Model: "big", Thinking: "high", ThinkingOptions: opts},
	}
	got := modelOverrideField(cfg, "ollama/big", "ollama/big")
	if got.ThinkingOptions == nil || !provider.ValidEffortLevel(got.ThinkingOptions, "high") {
		t.Fatalf("tuning = %+v, want the legacy preset's thinking_options", got)
	}
	if provider.ValidEffortLevel(got.ThinkingOptions, "max") {
		t.Fatal("the preset's advertised levels should reject an unlisted one")
	}

	// A sparse override wins over the preset for the same model.
	cfg.Models.Overrides = map[string]routing.ModelOverride{
		"ollama/big": {Thinking: "low"},
	}
	got = modelOverrideField(cfg, "ollama/big", "ollama/big")
	if got.Thinking != "low" {
		t.Fatalf("thinking = %q, want the override's low", got.Thinking)
	}

	// Neither: no tuning at all.
	if got := modelOverrideField(config.Default(), "ollama/big", "ollama/big"); !got.IsZero() {
		t.Fatalf("tuning = %+v, want a zero value when nothing configures the model", got)
	}
}

// TestStartRuntimeRejectsUnadvertisedThinking pins the end-to-end behaviour the
// shared lookup serves: a level the target model does not advertise is refused
// at start, not silently ignored until /effort complains.
func TestStartRuntimeRejectsUnadvertisedThinking(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".marshal"), 0755); err != nil {
		t.Fatalf("mkdir .marshal: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".marshal", "config.toml"), []byte(`[project]
name = "advertised-effort"

[providers.ollama]
type = "openai_compatible"
base_url = "http://localhost:11434/v1"

[models]
default = "ollama/big"

[models.presets."ollama/big"]
thinking_options = { levels = ["low", "high"] }
`), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err := StartRuntime(ctx,
		WithWorkingDir(dir),
		WithHomeDir(t.TempDir()),
		WithTrustResolver(&fakeTrustResolver{decision: trust.DecisionTrustPermanent}),
		WithSessionModelRouting("", "max"),
	)
	if err == nil {
		t.Fatal("StartRuntime accepted an effort level the model does not advertise")
	}
	if !errors.Is(err, ErrInvalidSessionRouting) {
		t.Fatalf("error = %v, want ErrInvalidSessionRouting", err)
	}
	if !strings.Contains(err.Error(), "low, high") {
		t.Fatalf("error %q does not list the advertised levels", err)
	}
}

// TestStartRuntimeAcceptsDirectSessionRouting pins the happy path: a canonical
// session model on a configured provider starts without any preset or override
// entry existing.
func TestStartRuntimeAcceptsDirectSessionRouting(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".marshal"), 0755); err != nil {
		t.Fatalf("mkdir .marshal: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".marshal", "config.toml"), []byte(`[project]
name = "direct-routing-ok"

[providers.ollama]
type = "openai_compatible"
base_url = "http://localhost:11434/v1"

[models]
default = "ollama/big"
`), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rt, err := StartRuntime(ctx,
		WithWorkingDir(dir),
		WithHomeDir(t.TempDir()),
		WithTrustResolver(&fakeTrustResolver{decision: trust.DecisionTrustPermanent}),
		WithSessionModelRouting("ollama/qwen3:8b", "high"),
	)
	if err != nil {
		t.Fatalf("StartRuntime: %v", err)
	}
	defer rt.Close(context.Background())
	if got := rt.State.ConfigSnapshot().SessionRouting; got.Model != "ollama/qwen3:8b" || got.Thinking != "high" {
		t.Fatalf("SessionRouting = %+v, want the session's model and thinking", got)
	}
}
