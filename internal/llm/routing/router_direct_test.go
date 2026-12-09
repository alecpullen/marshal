package routing

import (
	"errors"
	"testing"

	"marshal/internal/llm/schema"
)

func TestParseModelRef(t *testing.T) {
	ok := []struct {
		ref      string
		provider string
		model    string
	}{
		{"ollama-cloud/deepseek-v4.1-flash", "ollama-cloud", "deepseek-v4.1-flash"},
		// A model ID may itself contain a slash: only the first one splits.
		{"openrouter/moonshotai/kimi-k2-instruct", "openrouter", "moonshotai/kimi-k2-instruct"},
		{"ollama/qwen3:8b", "ollama", "qwen3:8b"},
	}
	for _, c := range ok {
		provider, model, parsed := ParseModelRef(c.ref)
		if !parsed {
			t.Fatalf("ParseModelRef(%q) = not ok, want ok", c.ref)
		}
		if provider != c.provider || model != c.model {
			t.Fatalf("ParseModelRef(%q) = %q/%q, want %q/%q", c.ref, provider, model, c.provider, c.model)
		}
	}
	for _, ref := range []string{"", "noslash", "/model", "provider/", "bad provider/model"} {
		if provider, model, parsed := ParseModelRef(ref); parsed {
			t.Fatalf("ParseModelRef(%q) = %q/%q ok, want not ok", ref, provider, model)
		}
	}
}

// directRouter is a local provider plus a remote one, with no presets and no
// profiles: everything resolves from the flat slots.
func directRouter(cfg Config) *StaticRouter {
	base := Config{
		DefaultProfile: "local_balanced",
		ProviderBaseURLs: map[string]string{
			"ollama":    "http://localhost:11434/v1",
			"anthropic": "https://api.anthropic.com",
		},
		ContextBudgets: map[AgentRole]ContextBudget{
			RoleImplementer: {MaxRepoContextTokens: 48000},
		},
	}
	if cfg.ProviderBaseURLs != nil {
		base.ProviderBaseURLs = cfg.ProviderBaseURLs
	}
	base.DefaultModel = cfg.DefaultModel
	base.FastModel = cfg.FastModel
	base.ReviewerModel = cfg.ReviewerModel
	base.EmbeddingModel = cfg.EmbeddingModel
	base.SessionThinking = cfg.SessionThinking
	base.Overrides = cfg.Overrides
	base.RemoteAllowed = cfg.RemoteAllowed
	return NewStaticRouter(base)
}

func TestDirectSlotResolution(t *testing.T) {
	r := directRouter(Config{
		DefaultModel:  "ollama/big",
		FastModel:     "ollama/small",
		ReviewerModel: "ollama/critic",
	})

	for _, role := range []AgentRole{RoleTitle, RoleRepoScout, RoleRouter, RoleSummarizer} {
		route, err := r.ResolveRole(role)
		if err != nil {
			t.Fatalf("ResolveRole(%s): %v", role, err)
		}
		if route.Preset.Model != "small" {
			t.Fatalf("%s model = %q, want small (fast slot)", role, route.Preset.Model)
		}
	}
	for _, role := range []AgentRole{RoleReviewer, RoleSDDReviewer, RoleSecurityReviewer, RoleSDDBranchReviewer} {
		route, err := r.ResolveRole(role)
		if err != nil {
			t.Fatalf("ResolveRole(%s): %v", role, err)
		}
		if route.Preset.Model != "critic" {
			t.Fatalf("%s model = %q, want critic (reviewer slot)", role, route.Preset.Model)
		}
	}
	for _, role := range []AgentRole{RoleImplementer, RolePlanner, RoleTester, RoleSubtask, RoleSubtask, RoleKnowledge} {
		route, err := r.ResolveRole(role)
		if err != nil {
			t.Fatalf("ResolveRole(%s): %v", role, err)
		}
		if route.Preset.Model != "big" {
			t.Fatalf("%s model = %q, want big (default slot)", role, route.Preset.Model)
		}
	}

	// Fast and reviewer fall back to the default slot when unset.
	fallback := directRouter(Config{DefaultModel: "ollama/big"})
	for _, role := range []AgentRole{RoleTitle, RoleReviewer} {
		route, err := fallback.ResolveRole(role)
		if err != nil {
			t.Fatalf("ResolveRole(%s): %v", role, err)
		}
		if route.Preset.Model != "big" {
			t.Fatalf("%s model = %q, want big (default fallback)", role, route.Preset.Model)
		}
	}

	// No default slot: nothing to fall back to.
	empty := directRouter(Config{FastModel: "ollama/small"})
	if _, err := empty.ResolveRole(RoleImplementer); !errors.Is(err, ErrNoModelConfigured) {
		t.Fatalf("want ErrNoModelConfigured, got %v", err)
	}
}

func TestDirectResolveRoleIfBound(t *testing.T) {
	defaultOnly := directRouter(Config{DefaultModel: "ollama/big"})
	if _, ok := defaultOnly.ResolveRoleIfBound(RoleReviewer); ok {
		t.Fatal("reviewer must not count as bound when only the default slot is set")
	}
	if _, ok := defaultOnly.ResolveRoleIfBound(RoleTitle); ok {
		t.Fatal("title must not count as bound when only the default slot is set")
	}
	if route, ok := defaultOnly.ResolveRoleIfBound(RoleImplementer); !ok || route.Preset.Model != "big" {
		t.Fatalf("implementer should be bound to the default slot, ok=%v route=%+v", ok, route)
	}

	withSlots := directRouter(Config{
		DefaultModel:  "ollama/big",
		FastModel:     "ollama/small",
		ReviewerModel: "ollama/critic",
	})
	if route, ok := withSlots.ResolveRoleIfBound(RoleReviewer); !ok || route.Preset.Model != "critic" {
		t.Fatalf("reviewer should be bound to the reviewer slot, ok=%v", ok)
	}
	if route, ok := withSlots.ResolveRoleIfBound(RoleTitle); !ok || route.Preset.Model != "small" {
		t.Fatalf("title should be bound to the fast slot, ok=%v", ok)
	}
	if _, ok := withSlots.ResolveRoleIfBound(RolePlanner); ok {
		t.Fatal("planner has no dedicated slot and must not count as bound")
	}
}

func TestDirectLocalOnlyDerivedFromProviderURL(t *testing.T) {
	local := directRouter(Config{DefaultModel: "ollama/any"})
	route, err := local.ResolveRole(RoleImplementer)
	if err != nil {
		t.Fatalf("ResolveRole: %v", err)
	}
	if !route.Preset.LocalOnly {
		t.Fatal("localhost provider must yield LocalOnly = true")
	}
	if route.Preset.ContextWindow != DefaultLocalContextWindow || route.Preset.MaxOutputTokens != DefaultLocalMaxOutputTokens {
		t.Fatalf("local limits = %d/%d, want %d/%d", route.Preset.ContextWindow, route.Preset.MaxOutputTokens,
			DefaultLocalContextWindow, DefaultLocalMaxOutputTokens)
	}

	remote := directRouter(Config{DefaultModel: "anthropic/claude", RemoteAllowed: true})
	route, err = remote.ResolveRole(RoleImplementer)
	if err != nil {
		t.Fatalf("ResolveRole: %v", err)
	}
	if route.Preset.LocalOnly {
		t.Fatal("remote provider must yield LocalOnly = false")
	}
	if route.Preset.ContextWindow != DefaultRemoteContextWindow || route.Preset.MaxOutputTokens != DefaultRemoteMaxOutputTokens {
		t.Fatalf("remote limits = %d/%d, want %d/%d", route.Preset.ContextWindow, route.Preset.MaxOutputTokens,
			DefaultRemoteContextWindow, DefaultRemoteMaxOutputTokens)
	}

	// The same remote model is refused while remote providers are not allowed.
	blocked := directRouter(Config{DefaultModel: "anthropic/claude"})
	if _, err := blocked.ResolveRole(RoleImplementer); !errors.Is(err, ErrRemoteProviderBlocked) {
		t.Fatalf("want ErrRemoteProviderBlocked, got %v", err)
	}
}

func TestDirectOverridesAndSessionThinking(t *testing.T) {
	temp := 0.15
	gate := false
	r := directRouter(Config{
		DefaultModel:    "ollama/big",
		SessionThinking: "high",
		Overrides: map[string]ModelOverride{
			"ollama/big": {
				ContextWindow:    32768,
				MaxOutputTokens:  2048,
				Thinking:         "low",
				Temperature:      &temp,
				VerificationGate: &gate,
			},
		},
	})
	route, err := r.ResolveRole(RoleImplementer)
	if err != nil {
		t.Fatalf("ResolveRole: %v", err)
	}
	if route.Preset.ContextWindow != 32768 || route.Preset.MaxOutputTokens != 2048 {
		t.Fatalf("override limits = %d/%d, want 32768/2048", route.Preset.ContextWindow, route.Preset.MaxOutputTokens)
	}
	if route.Preset.Thinking != "high" {
		t.Fatalf("thinking = %q, want the session's high (it beats the override)", route.Preset.Thinking)
	}
	if route.Preset.Temperature == nil || *route.Preset.Temperature != temp {
		t.Fatalf("temperature = %v, want the override's 0.15", route.Preset.Temperature)
	}
	if route.Preset.VerificationGate == nil || *route.Preset.VerificationGate {
		t.Fatal("verification gate override was not applied")
	}

	// Without a session effort the override's thinking applies.
	noSession := directRouter(Config{
		DefaultModel: "ollama/big",
		Overrides:    map[string]ModelOverride{"ollama/big": {Thinking: "low"}},
	})
	route, err = noSession.ResolveRole(RoleImplementer)
	if err != nil {
		t.Fatalf("ResolveRole: %v", err)
	}
	if route.Preset.Thinking != "low" {
		t.Fatalf("thinking = %q, want the override's low", route.Preset.Thinking)
	}

	// A custom agent's thinking wins over everything.
	noSession.config.CustomAgents = map[string]CustomAgent{
		"auditor": {Name: "auditor", Model: "ollama/big", Thinking: "max"},
	}
	agentRoute, err := noSession.ResolveCustomAgent("auditor", RoleSubtask)
	if err != nil {
		t.Fatalf("ResolveCustomAgent: %v", err)
	}
	if agentRoute.Preset.Thinking != "max" {
		t.Fatalf("custom agent thinking = %q, want max", agentRoute.Preset.Thinking)
	}

	// RoleDefaultTemperature applies through both entry points when nothing
	// else set a temperature.
	plain := directRouter(Config{DefaultModel: "ollama/big"})
	if route, _ := plain.ResolveRole(RoleImplementer); route.Preset.Temperature == nil || *route.Preset.Temperature != 0.2 {
		t.Fatalf("implementer temperature = %v, want 0.2", route.Preset.Temperature)
	}
	if route, _ := plain.ResolveRole(RolePlanner); route.Preset.Temperature != nil {
		t.Fatalf("planner temperature = %v, want nil", *route.Preset.Temperature)
	}
	if route, err := plain.ResolveExplicitModel("ollama/big", RoleReviewer); err != nil || route.Preset.Temperature == nil || *route.Preset.Temperature != 0.1 {
		t.Fatalf("explicit reviewer temperature = %v, err = %v, want 0.1", route.Preset.Temperature, err)
	}
}

func TestDirectEmbeddingModel(t *testing.T) {
	r := directRouter(Config{
		DefaultModel:   "ollama/big",
		EmbeddingModel: "ollama/nomic-embed-text",
		Overrides: map[string]ModelOverride{
			"ollama/nomic-embed-text": {ContextWindow: 8192},
		},
	})
	route, err := r.ResolveEmbedding()
	if err != nil {
		t.Fatalf("ResolveEmbedding: %v", err)
	}
	if route.Preset.Model != "nomic-embed-text" || route.Preset.Provider != "ollama" {
		t.Fatalf("embedding model = %s/%s, want ollama/nomic-embed-text", route.Preset.Provider, route.Preset.Model)
	}
	if route.Preset.ContextWindow != 8192 {
		t.Fatalf("embedding context window = %d, want the override's 8192", route.Preset.ContextWindow)
	}

	// No embedding slot and no chat fallback: a chat model cannot embed.
	noEmbedding := directRouter(Config{DefaultModel: "ollama/big"})
	if _, err := noEmbedding.ResolveEmbedding(); !errors.Is(err, ErrEmbeddingNotConfigured) {
		t.Fatalf("want ErrEmbeddingNotConfigured, got %v", err)
	}

	// An unknown provider is an error, not a silent fallback to the chat slot.
	badProvider := directRouter(Config{EmbeddingModel: "ghost/bge"})
	if _, err := badProvider.ResolveEmbedding(); !errors.Is(err, ErrUnknownProvider) {
		t.Fatalf("want ErrUnknownProvider, got %v", err)
	}
}

func TestModelOverrideIsZeroAndApply(t *testing.T) {
	if !(ModelOverride{}).IsZero() {
		t.Fatal("the zero override must report IsZero")
	}
	if (ModelOverride{Thinking: "low"}).IsZero() {
		t.Fatal("an override with thinking is not zero")
	}
	thinking := &schema.ThinkingOptions{Levels: []string{"low", "high"}}
	over := ModelOverride{ThinkingOptions: thinking}
	if over.IsZero() {
		t.Fatal("an override with thinking options is not zero")
	}
	preset := ModelPreset{ContextWindow: 10, LocalOnly: true}
	got := over.Apply(preset)
	if got.ContextWindow != 10 || !got.LocalOnly {
		t.Fatal("an override must not clear fields it does not set")
	}
	if got.ThinkingOptions != thinking {
		t.Fatal("an override must carry its thinking options across")
	}
}
