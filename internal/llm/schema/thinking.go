package schema

import "strings"

// catalogThinkingOptions is the reviewed per-model fallback for models whose
// provider reports no thinking metadata. Entries are keyed by the model name
// without its vendor prefix, so "deepseek/deepseek-v4.1-flash" and
// "deepseek-v4.1-flash" both resolve. It is never provider-wide: an unrelated
// model on the same provider resolves to nil.
var catalogThinkingOptions = map[string]ThinkingOptions{
	"deepseek-v4.1-flash": {Levels: []string{"none", "low", "high", "max"}, Mode: "effort"},
}

// resolveCatalogThinkingOptions looks up one model's built-in controls, or
// returns nil when the catalog does not know the model.
func resolveCatalogThinkingOptions(model string) *ThinkingOptions {
	name := model
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	options, ok := catalogThinkingOptions[name]
	if !ok {
		return nil
	}
	return CloneThinkingOptions(&options)
}

// ResolveThinkingOptions keeps capability policy out of the rendering layer.
// Explicit configuration wins; discovery wins over conservative fallbacks;
// the per-model catalog wins over a provider-wide fallback. nil means unknown,
// and an empty Levels list means known unsupported.
func ResolveThinkingOptions(providerType, model string, override *ThinkingOptions, models []ModelInfo) *ThinkingOptions {
	if override != nil {
		return CloneThinkingOptions(override)
	}
	for _, info := range models {
		if info.ID == model && info.Thinking != nil {
			return CloneThinkingOptions(info.Thinking)
		}
	}
	if catalog := resolveCatalogThinkingOptions(model); catalog != nil {
		return catalog
	}
	// The Codex transport always uses OpenAI's effort control. Without catalog
	// metadata, only offer the established three levels, never guess off support.
	if providerType == "openai_codex" {
		return &ThinkingOptions{Levels: []string{"low", "medium", "high"}, Mode: "effort"}
	}
	return nil
}

// CloneThinkingOptions copies options, dropping "", "default" and repeated
// levels. It returns nil for nil.
func CloneThinkingOptions(options *ThinkingOptions) *ThinkingOptions {
	if options == nil {
		return nil
	}
	copy := *options
	copy.Levels = nil
	seen := map[string]bool{"": true, "default": true}
	for _, level := range options.Levels {
		if !seen[level] {
			copy.Levels = append(copy.Levels, level)
			seen[level] = true
		}
	}
	return &copy
}

// PreserveThinkingOptions retains cached metadata when a model's enrichment
// fails. Explicit empty controls are authoritative and are never replaced.
func PreserveThinkingOptions(models, cached []ModelInfo) []ModelInfo {
	out := append([]ModelInfo(nil), models...)
	for i := range out {
		if out[i].Thinking != nil {
			continue
		}
		for _, previous := range cached {
			if previous.ID == out[i].ID && previous.Thinking != nil {
				out[i].Thinking = CloneThinkingOptions(previous.Thinking)
				break
			}
		}
	}
	return out
}
