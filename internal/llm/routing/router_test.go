package routing

import (
	"errors"
	"strings"
	"testing"
)

// testRouter is a local Ollama provider with default and fast slots plus an
// implementer context budget. Nothing is pre-registered: every slot is a bare
// "<provider>/<model>" reference.
func testRouter() *StaticRouter {
	return NewStaticRouter(Config{
		ProviderBaseURLs: map[string]string{"ollama": "http://localhost:11434/v1"},
		DefaultModel:     "ollama/qwen2.5-coder:14b",
		FastModel:        "ollama/qwen2.5-coder:7b",
		ContextBudgets: map[AgentRole]ContextBudget{
			RoleImplementer: {MaxRepoContextTokens: 48000},
		},
	})
}

func TestResolveQuestionUsesFastSlot(t *testing.T) {
	route, err := testRouter().Resolve("question")
	if err != nil {
		t.Fatalf("Resolve returned error: %v", err)
	}
	if route.Role != RoleRepoScout {
		t.Fatalf("Role = %q, want %q", route.Role, RoleRepoScout)
	}
	if route.Preset.Model != "qwen2.5-coder:7b" {
		t.Fatalf("Preset = %#v, want the fast slot's qwen2.5-coder:7b", route.Preset)
	}
}

func TestResolveEditUsesImplementerAndBudget(t *testing.T) {
	route, err := testRouter().Resolve("edit")
	if err != nil {
		t.Fatalf("Resolve returned error: %v", err)
	}
	if route.Role != RoleImplementer {
		t.Fatalf("Role = %q, want %q", route.Role, RoleImplementer)
	}
	if route.ContextBudget.MaxRepoContextTokens != 48000 {
		t.Fatalf("ContextBudget = %#v", route.ContextBudget)
	}
	if route.Preset.Model != "qwen2.5-coder:14b" {
		t.Fatalf("Preset = %#v, want the default slot's qwen2.5-coder:14b", route.Preset)
	}
}

func TestResolveKnowledgeUsesDefaultSlot(t *testing.T) {
	route, err := testRouter().Resolve("knowledge")
	if err != nil {
		t.Fatalf("Resolve returned error: %v", err)
	}
	if route.Role != RoleKnowledge {
		t.Fatalf("Role = %q, want %q", route.Role, RoleKnowledge)
	}
	if route.Preset.Model != "qwen2.5-coder:14b" {
		t.Fatalf("Preset = %#v, want the default slot", route.Preset)
	}
}

// TestResolveWithNothingConfiguredReportsNoModel covers the first-run state: no
// slot is set, so there is no model to route to. The message is shown verbatim
// at startup, so it must point somewhere.
func TestResolveWithNothingConfiguredReportsNoModel(t *testing.T) {
	_, err := NewStaticRouter(Config{}).Resolve("question")
	if !errors.Is(err, ErrNoModelConfigured) {
		t.Fatalf("err = %v, want ErrNoModelConfigured", err)
	}
	if !strings.Contains(err.Error(), "/connect") {
		t.Fatalf("error should direct the user to /connect, got %q", err)
	}
}

func TestResolveExplicitModelValidPair(t *testing.T) {
	route, err := testRouter().ResolveExplicitModel("ollama/qwen2.5-coder:7b", RoleSubtask)
	if err != nil {
		t.Fatalf("ResolveExplicitModel: %v", err)
	}
	if route.Preset.Provider != "ollama" || route.Preset.Model != "qwen2.5-coder:7b" {
		t.Fatalf("route preset = %s/%s, want ollama/qwen2.5-coder:7b", route.Preset.Provider, route.Preset.Model)
	}
	if route.Preset.Ref() != "ollama/qwen2.5-coder:7b" {
		t.Fatalf("route.Preset.Ref() = %q", route.Preset.Ref())
	}
	if route.Role != RoleSubtask {
		t.Fatalf("route.Role = %q, want subtask", route.Role)
	}
}

func TestResolveExplicitModelSynthesizesDefaults(t *testing.T) {
	// A model the provider list has never heard of still resolves: the spec is
	// synthesized from the provider's base URL and Marshal's default limits.
	route, err := testRouter().ResolveExplicitModel("ollama/does-not-exist", RoleSubtask)
	if err != nil {
		t.Fatalf("ResolveExplicitModel: %v", err)
	}
	if route.Preset.Model != "does-not-exist" {
		t.Fatalf("model = %q, want does-not-exist (synthesized)", route.Preset.Model)
	}
	if !route.Preset.LocalOnly {
		t.Fatal("a localhost provider must resolve as LocalOnly")
	}
}

func TestResolveExplicitModelUnknownProviderRejects(t *testing.T) {
	// A provider with no configured base URL is rejected rather than silently
	// synthesized: there is nowhere to send the request.
	_, err := testRouter().ResolveExplicitModel("nonexistent/foo", RoleSubtask)
	if !errors.Is(err, ErrUnknownProvider) {
		t.Fatalf("want ErrUnknownProvider, got %v", err)
	}
}

func TestResolveExplicitModelMalformedPair(t *testing.T) {
	for _, pair := range []string{"ollama", "/model", "ollama/", "/", ""} {
		if _, err := testRouter().ResolveExplicitModel(pair, RoleSubtask); err == nil {
			t.Fatalf("expected error for malformed pair %q", pair)
		}
	}
}

func TestResolveExplicitModelRemoteBlocked(t *testing.T) {
	r := NewStaticRouter(Config{
		ProviderBaseURLs: map[string]string{"openrouter": "https://openrouter.ai/api/v1"},
	})
	_, err := r.ResolveExplicitModel("openrouter/anthropic/claude-sonnet-4", RoleSubtask)
	if !errors.Is(err, ErrRemoteProviderBlocked) {
		t.Fatalf("error should wrap ErrRemoteProviderBlocked, got: %v", err)
	}
}

func TestRemoteProviderBlockedWhenNotAllowed(t *testing.T) {
	r := NewStaticRouter(Config{
		RemoteAllowed:    false,
		ProviderBaseURLs: map[string]string{"openai": "https://api.openai.com/v1"},
		DefaultModel:     "openai/gpt-4o",
	})
	if _, err := r.ResolveRole(RoleImplementer); !errors.Is(err, ErrRemoteProviderBlocked) {
		t.Fatalf("expected ErrRemoteProviderBlocked, got %v", err)
	}
}

func TestLocalProviderAllowedWhenRemoteNotAllowed(t *testing.T) {
	route, err := testRouter().ResolveRole(RoleImplementer)
	if err != nil {
		t.Fatalf("ResolveRole error = %v", err)
	}
	if route.Preset.Provider != "ollama" {
		t.Fatalf("wrong provider: %q", route.Preset.Provider)
	}
}

func TestCastResolvesEveryRequestedRole(t *testing.T) {
	router := testRouter()

	t.Run("SwarmCastRoles", func(t *testing.T) {
		entries := router.Cast(SwarmCastRoles)
		if len(entries) != len(SwarmCastRoles) {
			t.Fatalf("got %d entries, want %d", len(entries), len(SwarmCastRoles))
		}
		for i, entry := range entries {
			if entry.Role != SwarmCastRoles[i] {
				t.Errorf("entry[%d].Role = %q, want %q", i, entry.Role, SwarmCastRoles[i])
			}
			if entry.Err != nil {
				t.Errorf("entry[%d] (%s): unexpected error: %v", i, entry.Role, entry.Err)
			}
			if entry.Route.Role == "" {
				t.Errorf("entry[%d] (%s): empty Route", i, entry.Role)
			}
		}
	})

	t.Run("SDDCastRoles", func(t *testing.T) {
		entries := router.Cast(SDDCastRoles)
		if len(entries) != len(SDDCastRoles) {
			t.Fatalf("got %d entries, want %d", len(entries), len(SDDCastRoles))
		}
		for i, entry := range entries {
			if entry.Role != SDDCastRoles[i] {
				t.Errorf("entry[%d].Role = %q, want %q", i, entry.Role, SDDCastRoles[i])
			}
			if entry.Err != nil {
				t.Errorf("entry[%d] (%s): unexpected error: %v", i, entry.Role, entry.Err)
			}
			if entry.Route.Role == "" {
				t.Errorf("entry[%d] (%s): empty Route", i, entry.Role)
			}
		}
	})

	t.Run("never_short_circuits_on_errors", func(t *testing.T) {
		// A router with no slots at all — every role should error, but Cast
		// should still return one entry per role.
		empty := NewStaticRouter(Config{})
		roles := []AgentRole{RolePlanner, RoleImplementer, RoleSDDImplementer}
		entries := empty.Cast(roles)
		if len(entries) != len(roles) {
			t.Fatalf("got %d entries, want %d", len(entries), len(roles))
		}
		for i, entry := range entries {
			if entry.Role != roles[i] {
				t.Errorf("entry[%d].Role = %q, want %q", i, entry.Role, roles[i])
			}
			if entry.Err == nil {
				t.Errorf("entry[%d] (%s): expected error, got nil", i, entry.Role)
			}
		}
	})
}

func TestResolveCustomAgentWithModel(t *testing.T) {
	r := NewStaticRouter(Config{
		ProviderBaseURLs: map[string]string{"ollama": "http://localhost:11434/v1"},
		DefaultModel:     "ollama/qwen",
		CustomAgents: map[string]CustomAgent{
			"my-scout": {Name: "my-scout", Model: "ollama/qwen", SystemPrompt: "be fast"},
		},
	})
	route, err := r.ResolveCustomAgent("my-scout", RoleSubtask)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if route.Preset.Model != "qwen" {
		t.Fatalf("model = %s, want qwen", route.Preset.Model)
	}
	if route.CustomAgent == nil || route.CustomAgent.SystemPrompt != "be fast" {
		t.Fatalf("CustomAgent not attached: %+v", route.CustomAgent)
	}
}

func TestResolveCustomAgentFallsBackToRole(t *testing.T) {
	r := NewStaticRouter(Config{
		ProviderBaseURLs: map[string]string{"ollama": "http://localhost:11434/v1"},
		DefaultModel:     "ollama/qwen",
		CustomAgents: map[string]CustomAgent{
			"my-scout": {Name: "my-scout"},
		},
	})
	route, err := r.ResolveCustomAgent("my-scout", RoleSubtask)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if route.Preset.Model != "qwen" {
		t.Fatalf("fallback model = %s, want qwen (subtask slot)", route.Preset.Model)
	}
	if route.CustomAgent == nil || route.CustomAgent.Name != "my-scout" {
		t.Fatalf("CustomAgent not attached")
	}
}

func TestResolveCustomAgentMissing(t *testing.T) {
	r := NewStaticRouter(Config{CustomAgents: map[string]CustomAgent{}})
	if _, err := r.ResolveCustomAgent("ghost", RoleSubtask); err == nil {
		t.Fatal("want error for missing agent")
	}
}

func TestResolveEmbedding(t *testing.T) {
	cfg := Config{
		ProviderBaseURLs: map[string]string{"ollama": "http://localhost:11434/v1"},
		EmbeddingModel:   "ollama/nomic-embed-text",
	}
	route, err := NewStaticRouter(cfg).ResolveEmbedding()
	if err != nil {
		t.Fatalf("ResolveEmbedding: %v", err)
	}
	if route.Preset.Provider != "ollama" || route.Preset.Model != "nomic-embed-text" {
		t.Fatalf("preset = %+v", route.Preset)
	}
	if route.Role != RoleEmbedding {
		t.Fatalf("role = %q, want embedding", route.Role)
	}
}

func TestResolveEmbeddingNotConfigured(t *testing.T) {
	if _, err := NewStaticRouter(Config{}).ResolveEmbedding(); !errors.Is(err, ErrEmbeddingNotConfigured) {
		t.Fatalf("want ErrEmbeddingNotConfigured, got %v", err)
	}
}

// TestResolveEmbeddingDoesNotFallBackToAChatSlot: a chat model cannot produce
// vectors, so an empty embedding slot degrades rather than reusing the default
// chat model.
func TestResolveEmbeddingDoesNotFallBackToAChatSlot(t *testing.T) {
	cfg := Config{
		ProviderBaseURLs: map[string]string{"ollama": "http://localhost:11434/v1"},
		DefaultModel:     "ollama/qwen2.5-coder:14b",
	}
	if _, err := NewStaticRouter(cfg).ResolveEmbedding(); !errors.Is(err, ErrEmbeddingNotConfigured) {
		t.Fatalf("want ErrEmbeddingNotConfigured, got %v", err)
	}
}

func TestResolveEmbeddingRemoteBlocked(t *testing.T) {
	cfg := Config{
		RemoteAllowed:    false,
		ProviderBaseURLs: map[string]string{"openai": "https://api.openai.com/v1"},
		EmbeddingModel:   "openai/text-embedding-3-small",
	}
	if _, err := NewStaticRouter(cfg).ResolveEmbedding(); !errors.Is(err, ErrRemoteProviderBlocked) {
		t.Fatalf("want ErrRemoteProviderBlocked, got %v", err)
	}
}

func TestRoleEmbeddingExcludedFromAllRoles(t *testing.T) {
	for _, role := range AllRoles {
		if role == RoleEmbedding {
			t.Fatal("RoleEmbedding must not appear in AllRoles")
		}
	}
}

func TestFastRoleNotInAllRoles(t *testing.T) {
	for _, r := range AllRoles {
		if r == RoleFast {
			t.Fatal("RoleFast must be excluded from AllRoles — nothing dispatches it")
		}
	}
}

func TestAllRolesIncludesSDDProductionRoles(t *testing.T) {
	want := []AgentRole{
		RoleSDDImplementer,
		RoleSDDReviewer,
		RoleSDDBranchReviewer,
	}
	for _, r := range want {
		found := false
		for _, existing := range AllRoles {
			if existing == r {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("AllRoles missing production SDD role %q", r)
		}
	}
}

func TestSDDCastRolesIsFullProductionCast(t *testing.T) {
	want := map[AgentRole]bool{
		RoleSDDImplementer:    true,
		RoleSDDReviewer:       true,
		RoleSDDBranchReviewer: true,
	}
	if len(SDDCastRoles) != len(want) {
		t.Fatalf("SDDCastRoles len = %d, want %d", len(SDDCastRoles), len(want))
	}
	for _, r := range SDDCastRoles {
		if !want[r] {
			t.Fatalf("unexpected role in SDDCastRoles: %q", r)
		}
	}
}

func TestInternalSDDPlanAuthorFallsBackToTheDefaultSlot(t *testing.T) {
	route, err := testRouter().ResolveRole(RoleSDDPlanAuthor)
	if err != nil {
		t.Fatalf("ResolveRole: %v", err)
	}
	if route.Preset.Model != "qwen2.5-coder:14b" {
		t.Fatalf("model = %q, want the default slot", route.Preset.Model)
	}
}

func TestIsCanonicalPresetName(t *testing.T) {
	for _, name := range []string{"ollama/qwen3:8b", "openrouter/moonshotai/kimi-k2-instruct"} {
		if !IsCanonicalPresetName(name) {
			t.Fatalf("IsCanonicalPresetName(%q) = false, want true", name)
		}
	}
	for _, name := range []string{"", "fast", "/model", "ollama/"} {
		if IsCanonicalPresetName(name) {
			t.Fatalf("IsCanonicalPresetName(%q) = true, want false", name)
		}
	}
}

func TestTurnRolesCoversEveryTaskClass(t *testing.T) {
	got := TurnRoles()
	want := []AgentRole{RoleRepoScout, RoleKnowledge, RoleImplementer}
	if len(got) != len(want) {
		t.Fatalf("TurnRoles() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("TurnRoles() = %v, want %v", got, want)
		}
	}
}
