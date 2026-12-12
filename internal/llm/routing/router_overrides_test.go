package routing

import "testing"

func TestCustomAgentSamplingOverrides(t *testing.T) {
	modelTemp := 0.2
	agentTemp := 0.7
	cfg := Config{
		ProviderBaseURLs: map[string]string{"ollama": "http://localhost:11434"},
		RemoteAllowed:    false,
		DefaultModel:     "ollama/qwen",
		Overrides: map[string]ModelOverride{
			"ollama/qwen": {Temperature: &modelTemp, Thinking: "high"},
		},
		CustomAgents: map[string]CustomAgent{
			"overridden": {Name: "overridden", Model: "ollama/qwen", Temperature: &agentTemp, Thinking: "low"},
			"inherits":   {Name: "inherits", Model: "ollama/qwen"},
		},
	}
	r := NewStaticRouter(cfg)

	// ResolveCustomAgent: explicit overrides win.
	route, err := r.ResolveCustomAgent("overridden", RoleSubtask)
	if err != nil {
		t.Fatalf("ResolveCustomAgent(overridden): %v", err)
	}
	if route.Preset.Temperature == nil || *route.Preset.Temperature != 0.7 {
		t.Fatalf("overridden temperature = %v, want 0.7", route.Preset.Temperature)
	}
	if route.Preset.Thinking != "low" {
		t.Fatalf("overridden thinking = %q, want low", route.Preset.Thinking)
	}

	// ResolveCustomAgent: nil/"" leaves the model's values untouched.
	route, err = r.ResolveCustomAgent("inherits", RoleSubtask)
	if err != nil {
		t.Fatalf("ResolveCustomAgent(inherits): %v", err)
	}
	if route.Preset.Temperature == nil || *route.Preset.Temperature != 0.2 {
		t.Fatalf("inherits temperature = %v, want the override's 0.2", route.Preset.Temperature)
	}
	if route.Preset.Thinking != "high" {
		t.Fatalf("inherits thinking = %q, want high", route.Preset.Thinking)
	}
}
