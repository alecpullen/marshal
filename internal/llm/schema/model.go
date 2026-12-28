package schema

// ModelInfo describes a model as reported by a provider's model-listing
// endpoint. Most OpenAI-compatible /v1/models endpoints (Ollama, LM Studio)
// return only id/owned_by, so ContextWindow and MaxOutputTokens are optional
// and are filled in from external limit tables when available. Zero values
// mean "unknown"; callers should fall back to built-in defaults or user config.
type ModelInfo struct {
	ID      string
	OwnedBy string
	// Name is what the provider calls the model for a reader, "" when it says
	// nothing beside the ID.
	Name string
	// Build is the provider's own name for the exact release the ID serves now,
	// "deepseek/deepseek-v4.1-flash-1214". "" when it does not say.
	Build           string
	ContextWindow   int // 0 when unknown
	MaxOutputTokens int // 0 when unknown
	// ProviderReported marks ContextWindow/MaxOutputTokens as coming from the
	// provider's own model metadata rather than a default or an enrichment
	// pass. Most /models endpoints report no limits at all, so their values
	// stay zero and the preset defaults apply; those must never clamp an
	// explicit preset. Only provider-reported limits may.
	ProviderReported bool
	// Fallback marks a model that came from a provider's built-in static list
	// rather than from its catalog or its cache. Such a list is a guess about
	// what the endpoint serves, so it must never be persisted as a discovery:
	// writing it to the model cache would present the guess as a fresh catalog
	// and keep it alive across launches. HasFallback is the check.
	Fallback bool
	// ToolCalling reports whether the model supports tool/function calling,
	// when some source reports it. nil means no source reported it.
	ToolCalling *bool
	// Thinking is nil when the provider does not describe its controls.
	Thinking *ThinkingOptions
}

// HasFallback reports whether any model in models came from a provider's static
// fallback list rather than its catalog or cache. A list containing one is not
// a discovery and must not be cached as one.
func HasFallback(models []ModelInfo) bool {
	for _, m := range models {
		if m.Fallback {
			return true
		}
	}
	return false
}

// ThinkingOptions describes model-specific controls. Levels are wire values,
// except on/off for boolean controls. An empty list means no selectable control.
type ThinkingOptions struct {
	Levels  []string `toml:"levels" json:"levels"`
	Default string   `toml:"default,omitempty" json:"default,omitempty"`
	// Mode is effort, toggle, budget, or adaptive.
	Mode string `toml:"mode,omitempty" json:"mode,omitempty"`
}
