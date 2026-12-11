package settings

import (
	"fmt"
	"sort"

	"marshal/internal/app/config"
	"marshal/internal/app/tui/picker"
	"marshal/internal/app/tui/probe"
	"marshal/internal/llm/routing"
	"marshal/internal/llm/schema"
	"marshal/internal/strutil"
)

const (
	// unsetModelValue clears a slot: an empty slot falls back (fast and
	// reviewer fall back to default), it never means "no model at all" for
	// default itself.
	unsetModelValue = "__unset__"
	// refreshModelsValue re-probes every configured provider.
	refreshModelsValue = "__refresh_models__"
	// noModelsValue is offered only when nothing is known yet, so the picker
	// explains what to do instead of rendering empty.
	noModelsValue = "__no_models__"
)

// probeAllProviders queues a probe for every configured provider not yet
// probed during this browser's lifetime. Remote providers are skipped when
// the privacy gate blocks them.
func probeAllProviders(s *state, force bool) {
	for _, name := range sortedKeys(s.cfg.Providers) {
		pc := s.cfg.Providers[name]
		if !probe.IsLocalhost(pc.BaseURL) && !s.cfg.Privacy.RemoteProvidersAllowed {
			continue
		}
		if force {
			delete(s.probed, name)
		}
		if !s.markProbed(name) {
			continue
		}
		s.queueCmd(s.probeCmd("discover.models."+name, name, pc))
	}
}

// limitDetail renders a discovered model's limits, or "" when unknown —
// never the number 0, which would read as a real cap.
func limitDetail(mi schema.ModelInfo) string {
	switch {
	case mi.ContextWindow == 0:
		return ""
	case mi.MaxOutputTokens == 0:
		return strutil.CompactTokens(mi.ContextWindow) + " ctx"
	default:
		return strutil.CompactTokens(mi.ContextWindow) + " ctx · " + strutil.CompactTokens(mi.MaxOutputTokens) + " out"
	}
}

// modelRefs returns every canonical "<provider>/<model>" reference this
// config knows about — the configured slots, the sparse override keys, and
// the models each provider reported — sorted by provider then model.
func modelRefs(s *state) []string {
	seen := map[string]bool{}
	refs := make([]string, 0, len(s.cfg.Models.Overrides)+3)
	add := func(ref string) {
		if ref == "" || seen[ref] {
			return
		}
		provider, model, ok := routing.ParseModelRef(ref)
		if !ok || provider == "" || model == "" {
			return
		}
		seen[ref] = true
		refs = append(refs, ref)
	}
	add(s.cfg.Models.Default)
	add(s.cfg.Models.Fast)
	add(s.cfg.Models.Reviewer)
	for ref := range s.cfg.Models.Overrides {
		add(ref)
	}
	for _, providerName := range sortedKeys(s.cfg.Providers) {
		for _, mi := range s.discovered[providerName] {
			add(providerName + "/" + mi.ID)
		}
	}
	sort.Slice(refs, func(i, j int) bool {
		pi, mi, _ := routing.ParseModelRef(refs[i])
		pj, mj, _ := routing.ParseModelRef(refs[j])
		if pi != pj {
			return pi < pj
		}
		return mi < mj
	})
	return refs
}

// modelPickerItems builds the picker rows shared by the Models slots, the
// Indexing embedding model and Custom Agents. current marks the reference the
// row already holds; includeUnset adds the clearing row (slots whose empty
// value means "inherit" rather than "off").
func modelPickerItems(s *state, includeUnset bool) []picker.Item {
	probeAllProviders(s, false)
	refs := modelRefs(s)
	items := make([]picker.Item, 0, len(refs)+2)
	for _, ref := range refs {
		provider, model, ok := routing.ParseModelRef(ref)
		if !ok {
			continue
		}
		items = append(items, picker.Item{
			Label:  model,
			Detail: provider,
			Group:  provider,
			Value:  ref,
		})
	}
	if len(refs) == 0 {
		items = append(items, picker.Item{
			Label: "No models known yet — use /connect or /models",
			Badge: "required",
			Value: noModelsValue,
		})
	}
	if includeUnset {
		items = append(items, picker.Item{Label: "(unset)", Value: unsetModelValue, Badge: "clear"})
	}
	items = append(items, picker.Item{Label: "Refresh discovered models", Value: refreshModelsValue, Badge: "refresh"})
	return items
}

// applyModelPick validates and stores a picked reference in the slot the
// setter writes. A reference whose provider is not configured is rejected:
// picking it would leave routing unable to build a client.
func applyModelPick(s *state, set func(string), v string) error {
	switch v {
	case unsetModelValue:
		set("")
		return nil
	case refreshModelsValue:
		probeAllProviders(s, true)
		return nil
	case noModelsValue:
		return fmt.Errorf("add a provider first with /connect")
	}
	provider, model, ok := routing.ParseModelRef(v)
	if !ok || provider == "" || model == "" {
		return fmt.Errorf("model must be <provider>/<model>")
	}
	if _, configured := s.cfg.Providers[provider]; !configured {
		return fmt.Errorf("provider %q is not configured", provider)
	}
	set(provider + "/" + model)
	return nil
}

// ModelPickerItems exports the shared model rows for the /agents roster, so
// the roster and the settings browser never drift apart.
func ModelPickerItems(s *State, includeUnset bool) []picker.Item {
	return modelPickerItems(s, includeUnset)
}

// ApplyModelPick exports the slot validation the /agents roster writes
// through: a reference whose provider is not configured is rejected.
func ApplyModelPick(s *State, set func(string), v string) error {
	return applyModelPick(s, set, v)
}

// UpdateStateCfg mutates the working config in place. The /agents roster holds
// a *State and writes model slots through it; StateCfg returns a copy, so a
// string field could not be changed through it.
func UpdateStateCfg(s *State, mutate func(*config.Config)) { mutate(&s.cfg) }

// modelsFrame exposes the three flat chat slots. Each is a canonical
// "<provider>/<model>" reference: there is no preset layer between the slot
// and the model, and per-model tuning lives in the sparse overrides /options
// edits.
func modelsFrame(s *state) *frame {
	return newFrame("Models", func() []*field {
		return []*field{
			modelSlotField(s, slotSpec{
				id:       "models.default",
				tomlPath: "models.default",
				title:    "Default model",
				desc:     "every role falls back to this model unless a slot or role overrides it",
				keywords: []string{"model", "default", "base", "primary"},
				get:      func() string { return s.cfg.Models.Default },
				set:      func(v string) { s.cfg.Models.Default = v },
				required: true,
			}),
			modelSlotField(s, slotSpec{
				id:       "models.fast",
				tomlPath: "models.fast",
				title:    "Fast model",
				desc:     "optional · router, title, summarizer and repo scout fall back here, then to default",
				keywords: []string{"model", "fast", "cheap", "small"},
				get:      func() string { return s.cfg.Models.Fast },
				set:      func(v string) { s.cfg.Models.Fast = v },
			}),
			modelSlotField(s, slotSpec{
				id:       "models.reviewer",
				tomlPath: "models.reviewer",
				title:    "Reviewer model",
				desc:     "optional · review and audit roles fall back here, then to default",
				keywords: []string{"model", "review", "audit"},
				get:      func() string { return s.cfg.Models.Reviewer },
				set:      func(v string) { s.cfg.Models.Reviewer = v },
			}),
		}
	})
}

// slotSpec describes one flat model slot so the three rows share one builder.
type slotSpec struct {
	id       string
	tomlPath string
	title    string
	desc     string
	keywords []string
	get      func() string
	set      func(string)
	required bool
}

func modelSlotField(s *state, spec slotSpec) *field {
	f := NewField(spec.id, spec.title, kindPicker)
	f.TomlPath = spec.tomlPath
	f.Desc = spec.desc
	f.Keywords = append([]string{"slot"}, spec.keywords...)
	f.GetStr = spec.get
	f.Del = func() { spec.set("") }
	f.Display = func() (string, string) {
		ref := spec.get()
		if ref == "" {
			if spec.required {
				return "", "required"
			}
			return "", "(unset — falls back)"
		}
		provider, model, ok := routing.ParseModelRef(ref)
		if !ok {
			return ref, "invalid"
		}
		return model, provider
	}
	f.PickOptions = func() []picker.Item {
		items := modelPickerItems(s, true)
		current := spec.get()
		for i := range items {
			if items[i].Value == current {
				items[i].Badge = "● now"
			}
		}
		return items
	}
	SetFieldPickAllowCustom(f, true)
	f.PickOnPick = func(v string) error { return applyModelPick(s, spec.set, v) }
	return f
}
