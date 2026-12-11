package settings

import (
	"testing"

	"marshal/internal/app/config"
	"marshal/internal/llm/schema"
)

// modelsTestState builds a state with two configured providers and one
// discovered model per provider, so slot pickers have rows to offer.
func modelsTestState() *state {
	s := newState(config.Default())
	s.cfg.Providers = map[string]config.ProviderConfig{
		"ollama":    {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1"},
		"anthropic": {Type: "openai_compatible", BaseURL: "https://api.anthropic.com/v1"},
	}
	s.discovered = map[string][]schema.ModelInfo{
		"ollama":    {{ID: "qwen2.5-coder:7b"}},
		"anthropic": {{ID: "sonnet-5"}},
	}
	return s
}

// TestModelsFrameSetsAndClearsSlots pins that each flat slot is a direct
// "<provider>/<model>" picker and that the clearing row empties it again.
func TestModelsFrameSetsAndClearsSlots(t *testing.T) {
	s := modelsTestState()
	f := modelsFrame(s)

	rows := map[string]*field{}
	for _, r := range f.List.Rows() {
		rows[r.ID] = r
	}
	for _, id := range []string{"models.default", "models.fast", "models.reviewer"} {
		if rows[id] == nil {
			t.Fatalf("Models frame missing row %q", id)
		}
	}

	def := rows["models.default"]
	if err := def.PickOnPick("ollama/qwen2.5-coder:7b"); err != nil {
		t.Fatalf("pick default: %v", err)
	}
	if got := s.cfg.Models.Default; got != "ollama/qwen2.5-coder:7b" {
		t.Fatalf("models.default = %q, want ollama/qwen2.5-coder:7b", got)
	}

	fast := rows["models.fast"]
	if err := fast.PickOnPick("anthropic/sonnet-5"); err != nil {
		t.Fatalf("pick fast: %v", err)
	}
	if got := s.cfg.Models.Fast; got != "anthropic/sonnet-5" {
		t.Fatalf("models.fast = %q, want anthropic/sonnet-5", got)
	}

	rev := rows["models.reviewer"]
	if err := rev.PickOnPick("anthropic/sonnet-5"); err != nil {
		t.Fatalf("pick reviewer: %v", err)
	}
	if got := s.cfg.Models.Reviewer; got != "anthropic/sonnet-5" {
		t.Fatalf("models.reviewer = %q, want anthropic/sonnet-5", got)
	}

	// The clearing row empties a slot again.
	if err := rev.PickOnPick(unsetModelValue); err != nil {
		t.Fatalf("clear reviewer: %v", err)
	}
	if got := s.cfg.Models.Reviewer; got != "" {
		t.Fatalf("models.reviewer after clear = %q, want empty", got)
	}
}

// TestModelsFrameRejectsUnknownProvider pins that a reference whose provider
// is not configured is refused: routing could not build a client for it.
func TestModelsFrameRejectsUnknownProvider(t *testing.T) {
	s := modelsTestState()
	f := modelsFrame(s)

	var def *field
	for _, r := range f.List.Rows() {
		if r.ID == "models.default" {
			def = r
		}
	}
	if def == nil {
		t.Fatal("Models frame missing the models.default row")
	}

	if err := def.PickOnPick("not-a-provider/some-model"); err == nil {
		t.Fatal("picking a model on an unconfigured provider must be rejected")
	}
	if got := s.cfg.Models.Default; got != "" {
		t.Fatalf("models.default changed to %q after a rejected pick", got)
	}
	// A malformed reference is refused too.
	if err := def.PickOnPick("no-slash"); err == nil {
		t.Fatal("a reference without provider/model must be rejected")
	}
}
