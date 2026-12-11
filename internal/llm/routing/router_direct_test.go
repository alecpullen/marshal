package routing

import (
	"errors"
	"strings"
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
	base.Presets = cfg.Presets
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

// TestDirectSessionThinkingReachesCustomAgentAndExplicitModel: the session's
// initial effort is applied on every path that resolves one model reference,
// not only on the slot path, while an agent's own thinking still wins.
func TestDirectSessionThinkingReachesCustomAgentAndExplicitModel(t *testing.T) {
	r := directRouter(Config{
		DefaultModel:    "ollama/big",
		SessionThinking: "high",
		Overrides: map[string]ModelOverride{
			"ollama/big": {Thinking: "low"},
		},
	})
	r.config.CustomAgents = map[string]CustomAgent{
		// No thinking of its own: it inherits the session's.
		"auditor": {Name: "auditor", Model: "ollama/big"},
		// Its own thinking: it wins.
		"strict": {Name: "strict", Model: "ollama/big", Thinking: "max"},
	}

	slot, err := r.ResolveRole(RoleImplementer)
	if err != nil {
		t.Fatalf("ResolveRole: %v", err)
	}
	explicit, err := r.ResolveExplicitModel("ollama/big", RoleImplementer)
	if err != nil {
		t.Fatalf("ResolveExplicitModel: %v", err)
	}
	agent, err := r.ResolveCustomAgent("auditor", RoleSubtask)
	if err != nil {
		t.Fatalf("ResolveCustomAgent: %v", err)
	}
	for name, route := range map[string]Route{"slot": slot, "explicit": explicit, "custom agent": agent} {
		if route.Preset.Thinking != "high" {
			t.Fatalf("%s thinking = %q, want the session's high (it outranks the override on every path)", name, route.Preset.Thinking)
		}
	}

	strict, err := r.ResolveCustomAgent("strict", RoleSubtask)
	if err != nil {
		t.Fatalf("ResolveCustomAgent(strict): %v", err)
	}
	if strict.Preset.Thinking != "max" {
		t.Fatalf("a custom agent's own thinking = %q, want max", strict.Preset.Thinking)
	}

	// Without a session effort all three paths fall back to the override.
	noSession := directRouter(Config{
		DefaultModel: "ollama/big",
		Overrides:    map[string]ModelOverride{"ollama/big": {Thinking: "low"}},
	})
	noSession.config.CustomAgents = map[string]CustomAgent{"auditor": {Name: "auditor", Model: "ollama/big"}}
	if route, err := noSession.ResolveExplicitModel("ollama/big", RoleImplementer); err != nil || route.Preset.Thinking != "low" {
		t.Fatalf("explicit thinking = %q, err = %v, want the override's low", route.Preset.Thinking, err)
	}
	if route, err := noSession.ResolveCustomAgent("auditor", RoleSubtask); err != nil || route.Preset.Thinking != "low" {
		t.Fatalf("custom agent thinking = %q, err = %v, want the override's low", route.Preset.Thinking, err)
	}
}

// TestDirectOverrideIsAuthoritativeOverLegacyPreset: a transitional file
// carrying both a legacy preset and a sparse [models.overrides] entry resolves
// from the override over synthesized defaults. The override owns that model's
// tuning, so a field it leaves unset means "automatic" — which is the only
// way resetting one field (or deleting the entry) can take effect while the
// preset still exists. Migration derives each override from its preset, so a
// migrated config loses nothing; a hand-written disagreement is reported by
// Diagnose.
func TestDirectOverrideIsAuthoritativeOverLegacyPreset(t *testing.T) {
	temp := 0.3
	preset := ModelPreset{
		Name:            "ollama/big",
		Provider:        "ollama",
		Model:           "big",
		ContextWindow:   32768,
		MaxOutputTokens: 4096,
		ToolCalling:     "native",
		Temperature:     &temp,
	}

	withOverride := directRouter(Config{
		DefaultModel: "ollama/big",
		Presets:      map[string]ModelPreset{"ollama/big": preset},
		Overrides:    map[string]ModelOverride{"ollama/big": {Thinking: "medium"}},
	})
	route, err := withOverride.ResolveRole(RoleImplementer)
	if err != nil {
		t.Fatalf("ResolveRole: %v", err)
	}
	if route.Preset.Thinking != "medium" {
		t.Fatalf("thinking = %q, want the override's medium", route.Preset.Thinking)
	}
	defCtx, defOut := DefaultModelLimits(true)
	if route.Preset.ContextWindow != defCtx || route.Preset.MaxOutputTokens != defOut {
		t.Fatalf("limits = %d/%d, want the synthesized defaults %d/%d: the override entry is authoritative, so the preset's values are not inherited",
			route.Preset.ContextWindow, route.Preset.MaxOutputTokens, defCtx, defOut)
	}
	if route.Preset.ToolCalling != "" {
		t.Fatalf("tool calling = %q, want empty (the override does not set it)", route.Preset.ToolCalling)
	}
	// Locality is derived from the provider URL in every case.
	if !route.Preset.LocalOnly {
		t.Fatal("the local provider must stay LocalOnly")
	}
	// RoleDefaultTemperature applies when the authoritative override sets none:
	// the preset's explicit 0.3 must not leak through.
	got, want := route.Preset.Temperature, RoleDefaultTemperature(RoleImplementer)
	if (got == nil) != (want == nil) || (got != nil && *got != *want) {
		t.Fatalf("temperature = %v, want the role default %v", got, want)
	}

	// Without an override entry the preset is the baseline, as before.
	withoutOverride := directRouter(Config{
		DefaultModel: "ollama/big",
		Presets:      map[string]ModelPreset{"ollama/big": preset},
	})
	route, err = withoutOverride.ResolveRole(RoleImplementer)
	if err != nil {
		t.Fatalf("ResolveRole without override: %v", err)
	}
	if route.Preset.ContextWindow != 32768 || route.Preset.ToolCalling != "native" {
		t.Fatalf("limits/tool calling = %d/%q, want the preset's 32768/native when there is no override entry",
			route.Preset.ContextWindow, route.Preset.ToolCalling)
	}
}

// TestDirectLegacyFallbackDerivesLocality: the legacy preset paths must derive
// LocalOnly whenever the provider is configured, or a stale local_only = true
// in the file would widen the remote gate. A provider with no configured entry
// has no base URL to derive from, so there the stored flag stands — the
// documented exception: such a route has no provider to run on either.
func TestDirectLegacyFallbackDerivesLocality(t *testing.T) {
	t.Run("non-canonical name, configured remote provider", func(t *testing.T) {
		r := directRouter(Config{
			DefaultModel: "fast",
			Presets: map[string]ModelPreset{
				// The stored flag claims local; the provider URL says remote.
				"fast": {Name: "fast", Provider: "anthropic", Model: "claude", LocalOnly: true},
			},
		})
		_, err := r.ResolveRole(RoleImplementer)
		if !errors.Is(err, ErrRemoteProviderBlocked) {
			t.Fatalf("ResolveRole error = %v, want ErrRemoteProviderBlocked from the derived (remote) locality", err)
		}
	})

	t.Run("canonical ref, configured remote provider, stale local flag", func(t *testing.T) {
		r := directRouter(Config{
			DefaultModel: "anthropic/claude",
			Presets: map[string]ModelPreset{
				"anthropic/claude": {Name: "anthropic/claude", Provider: "anthropic", Model: "claude", LocalOnly: true},
			},
		})
		if _, err := r.ResolveRole(RoleImplementer); !errors.Is(err, ErrRemoteProviderBlocked) {
			t.Fatalf("ResolveRole error = %v, want ErrRemoteProviderBlocked: the URL decides, not the stored flag", err)
		}
	})

	t.Run("configured local provider, stale remote flag", func(t *testing.T) {
		r := directRouter(Config{
			DefaultModel: "ollama/big",
			Presets: map[string]ModelPreset{
				"ollama/big": {Name: "ollama/big", Provider: "ollama", Model: "big", LocalOnly: false},
			},
		})
		route, err := r.ResolveRole(RoleImplementer)
		if err != nil {
			t.Fatalf("ResolveRole: %v", err)
		}
		if !route.Preset.LocalOnly {
			t.Fatal("a localhost provider must resolve as LocalOnly whatever the stored flag says")
		}
	})

	t.Run("unconfigured provider keeps the stored description", func(t *testing.T) {
		// No ProviderBaseURLs entry: there is no URL to derive from, so the
		// preset is the only description of the model and is used as it is.
		r := directRouter(Config{
			DefaultModel:     "ollama/big",
			ProviderBaseURLs: map[string]string{},
			Presets: map[string]ModelPreset{
				"gone/model": {Name: "gone/model", Provider: "gone", Model: "model", LocalOnly: true},
			},
			RemoteAllowed: true,
		})
		route, err := r.ResolveExplicitModel("gone/model", RoleImplementer)
		if err != nil {
			t.Fatalf("ResolveExplicitModel: %v", err)
		}
		if route.Preset.Model != "model" {
			t.Fatalf("model = %q, want the stored preset's model", route.Preset.Model)
		}
	})
}

// TestRunRoleOverrideReachesSlots: a per-run override (swarm castlist, pipeline
// dispatch) has to select a model on a loaded config, which is in direct-model
// mode and never reads profile bindings.
func TestRunRoleOverrideReachesSlots(t *testing.T) {
	base := Config{
		DefaultProfile:   "local_balanced",
		ProviderBaseURLs: map[string]string{"ollama": "http://localhost:11434/v1"},
		DefaultModel:     "ollama/big",
	}
	r := NewStaticRouter(base.WithRunRoleOverride(RoleImplementer, "ollama/tuned"))
	route, err := r.ResolveRole(RoleImplementer)
	if err != nil {
		t.Fatalf("ResolveRole: %v", err)
	}
	if route.Preset.Model != "tuned" {
		t.Fatalf("model = %q, want the per-run override's tuned", route.Preset.Model)
	}

	// A reviewer override reaches the reviewer role.
	r = NewStaticRouter(base.WithRunRoleOverride(RoleReviewer, "ollama/critic"))
	route, err = r.ResolveRole(RoleReviewer)
	if err != nil {
		t.Fatalf("ResolveRole(reviewer): %v", err)
	}
	if route.Preset.Model != "critic" {
		t.Fatalf("reviewer model = %q, want the override's critic", route.Preset.Model)
	}
	// A fast-role override reaches the fast role, leaving the implementer alone.
	r = NewStaticRouter(base.WithRunRoleOverride(RoleTitle, "ollama/tiny"))
	if route, err = r.ResolveRole(RoleTitle); err != nil {
		t.Fatalf("ResolveRole(title): %v", err)
	}
	if route.Preset.Model != "tiny" {
		t.Fatalf("title model = %q, want the override's tiny", route.Preset.Model)
	}
	if route, err = r.ResolveRole(RoleImplementer); err != nil {
		t.Fatalf("ResolveRole(implementer): %v", err)
	}
	if route.Preset.Model != "big" {
		t.Fatalf("implementer model = %q, want the untouched default big", route.Preset.Model)
	}

	// A pinned role counts as bound even when its own slot is unset, so a
	// "pin only when explicitly bound" caller (/review) honours the pin.
	pinned := base.WithRunRoleOverride(RoleReviewer, "ollama/critic")
	if route, ok := NewStaticRouter(pinned).ResolveRoleIfBound(RoleReviewer); !ok {
		t.Fatalf("ResolveRoleIfBound(reviewer) = false, want true for a pinned role")
	} else if route.Preset.Model != "critic" {
		t.Fatalf("bound reviewer model = %q, want critic", route.Preset.Model)
	}

	// In profile mode the override must NOT touch a slot: setting one would
	// flip the router into direct-model mode and bypass the profile chain.
	profileMode := Config{
		DefaultProfile:   "p",
		ProviderBaseURLs: map[string]string{"ollama": "http://localhost:11434/v1"},
		Presets: map[string]ModelPreset{
			"ollama/big":   {Provider: "ollama", Model: "big", LocalOnly: true},
			"ollama/tuned": {Provider: "ollama", Model: "tuned", LocalOnly: true},
		},
		Profiles: map[string]AgentProfile{
			"p": {Name: "p", Roles: map[AgentRole]RoleBinding{RoleImplementer: {Preset: "ollama/big"}}},
		},
	}
	overridden := profileMode.WithRunRoleOverride(RoleImplementer, "ollama/tuned")
	if overridden.DefaultModel != "" || len(overridden.RunRoleOverrides) != 0 {
		t.Fatalf("profile mode: DefaultModel = %q, pins = %v, want both empty",
			overridden.DefaultModel, overridden.RunRoleOverrides)
	}
	route, err = NewStaticRouter(overridden).ResolveRole(RoleImplementer)
	if err != nil {
		t.Fatalf("ResolveRole in profile mode: %v", err)
	}
	if route.Preset.Name != "ollama/tuned" {
		t.Fatalf("profile-mode model = %q, want the overridden binding", route.Preset.Name)
	}
}

// TestRunRoleOverridesSameSlotArePerRole: two roles that share a flat slot must
// each keep the model the caller gave them. Landing the overrides on the slot
// instead made the result depend on Go's map iteration order, so the implementer
// could run on the planner's model.
func TestRunRoleOverridesSameSlotArePerRole(t *testing.T) {
	base := Config{
		DefaultProfile:   "local_balanced",
		ProviderBaseURLs: map[string]string{"ollama": "http://localhost:11434/v1"},
		DefaultModel:     "ollama/big",
	}
	overrides := map[AgentRole]string{
		RolePlanner:     "ollama/planner",
		RoleImplementer: "ollama/coder",
		RoleTester:      "ollama/tester",
	}
	// Apply in several orders — the caller iterates a map, so any order is
	// what actually happens at run time.
	for _, order := range [][]AgentRole{
		{RolePlanner, RoleImplementer, RoleTester},
		{RoleTester, RoleImplementer, RolePlanner},
		{RoleImplementer, RoleTester, RolePlanner},
	} {
		rc := base
		for _, role := range order {
			rc = rc.WithRunRoleOverride(role, overrides[role])
		}
		r := NewStaticRouter(rc)
		for _, role := range []AgentRole{RolePlanner, RoleImplementer, RoleTester} {
			route, err := r.ResolveRole(role)
			if err != nil {
				t.Fatalf("order %v: ResolveRole(%s): %v", order, role, err)
			}
			want := strings.TrimPrefix(overrides[role], "ollama/")
			if route.Preset.Model != want {
				t.Fatalf("order %v: %s resolved %q, want its own %q",
					order, role, route.Preset.Model, want)
			}
		}
		// A role nobody overrode keeps its slot.
		route, err := r.ResolveRole(RoleSubtask)
		if err != nil {
			t.Fatalf("order %v: ResolveRole(subtask): %v", order, err)
		}
		if route.Preset.Model != "big" {
			t.Fatalf("order %v: subtask resolved %q, want the slot's big",
				order, route.Preset.Model)
		}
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
