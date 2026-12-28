package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"sync"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/llm/provider"
	"marshal/internal/llm/provider/modelcache"
	"marshal/internal/llm/routing"
	"marshal/internal/llm/schema"
)

// configProbeTimeout bounds config/probe_provider.
const configProbeTimeout = 15 * time.Second

// ModelEntry is one model returned by config/probe_provider.
type ModelEntry struct {
	ID            string `json:"id"`
	ContextWindow int    `json:"contextWindow,omitempty"`
}

// ConfigManager serves the config/* methods: the control agent reads and
// writes the user-global config (providers, presets, routing, budgets).
// Saved config applies to agents and sessions started afterwards.
type ConfigManager struct {
	home string
	load func() (config.Config, error)
	// probe asks a provider for its models. It returns schema.ModelInfo so a
	// successful probe can be written to the discovery cache whole, thinking
	// levels included; ConfigProbeResult narrows it for the wire.
	probe func(ctx context.Context, name string, pc config.ProviderConfig) ([]schema.ModelInfo, error)
	// agentDeps is what the external-agent methods reach for the machine: the
	// key store, the lookup, the test and D5's allow-list. Each is injectable
	// the way load is, so a test never opens a keychain or starts a program.
	agentDeps
	// wrote is told the user config's path after every save succeeds, so a
	// project child hears about its own writes (decision 3). Nil when the host
	// keeps no record.
	wrote func(path string)

	// signIns runs the subscription sign-ins this process was asked for.
	signIns *signIns

	mu sync.Mutex // serialises read-modify-write cycles on the config file
}

// NewConfigManager builds a manager over the user config under home. A nil
// load reads the user config (defaults plus the user file, no project layer);
// a nil probe asks the provider for its model list.
func NewConfigManager(home string, load func() (config.Config, error), probe func(context.Context, string, config.ProviderConfig) ([]schema.ModelInfo, error)) *ConfigManager {
	m := &ConfigManager{home: home, load: load, probe: probe}
	if m.load == nil {
		m.load = func() (config.Config, error) {
			l, err := config.LoadLayers(config.LoadOptions{HomeDir: home, SkipProjectConfig: true, WorkingDir: home})
			if err != nil {
				return config.Config{}, err
			}
			return l.Merged, nil
		}
	}
	m.agentDeps = newAgentDeps(home, m.load)
	m.signIns = newSignIns(m)
	if m.probe == nil {
		m.probe = func(ctx context.Context, name string, pc config.ProviderConfig) ([]schema.ModelInfo, error) {
			p, err := provider.NewFromConfig(name, pc, config.DataDir(home), 0)
			if err != nil {
				return nil, err
			}
			return p.Models(ctx)
		}
	}
	return m
}

func (m *ConfigManager) path() string { return config.UserConfigPath(m.home) }

// reportWrite tells the child's record which file the manager just wrote, after
// the save succeeded (decision 3). A manager the host gave no record to reports
// nothing.
func (m *ConfigManager) reportWrite() {
	if m.wrote == nil {
		return
	}
	m.wrote(m.path())
}

// providerWire is a provider as clients see it. APIKey is never part of it.
type providerWire struct {
	Type              string `json:"type"`
	BaseURL           string `json:"baseUrl"`
	APIKeyEnv         string `json:"apiKeyEnv,omitempty"`
	ToolCalling       bool   `json:"toolCalling"`
	Template          string `json:"template,omitempty"`
	Auth              string `json:"auth,omitempty"`
	KeepAlive         string `json:"keepAlive,omitempty"`
	ThinkingBudget    int    `json:"thinkingBudget,omitempty"`
	ReasoningSummary  bool   `json:"reasoningSummary,omitempty"`
	ReasoningField    string `json:"reasoningField,omitempty"`
	StructuredOutput  bool   `json:"structuredOutput,omitempty"`
	TemperatureLocked bool   `json:"temperatureLocked,omitempty"`
	// Headers are the provider's operator-configured static request headers.
	// Header values are write-only: they never appear in a read view, whose
	// JSON exposes only HeaderNames. The Go field is kept so Go callers can
	// inspect the view directly.
	Headers map[string]string `json:"-"`
}

// providerWrite is one provider as config/set_providers takes it: the same
// record plus the static request headers. Header values are write-only and
// never part of a view.
type providerWrite struct {
	providerWire
	Headers map[string]string `json:"headers,omitempty"`
}

// providerView is providerWire plus the read-only facts. Header names are
// safe to expose; header values are write-only and never part of a view.
type providerView struct {
	providerWire
	HeaderNames []string `json:"headerNames,omitempty"`
	HasKey      bool     `json:"hasKey"`
	KeySource   string   `json:"keySource"` // "config", "env" or "none"
}

func providerToWire(pc config.ProviderConfig) providerWire {
	return providerWire{
		Type: pc.Type, BaseURL: pc.BaseURL, APIKeyEnv: pc.APIKeyEnv,
		ToolCalling: pc.ToolCalling, Template: pc.Template, Auth: pc.Auth,
		KeepAlive: pc.KeepAlive, ThinkingBudget: pc.ThinkingBudget,
		ReasoningSummary: pc.ReasoningSummary, ReasoningField: pc.ReasoningField,
		StructuredOutput:  pc.StructuredOutput,
		TemperatureLocked: pc.TemperatureLocked,
		Headers:           pc.Headers,
	}
}

func providerToWrite(pc config.ProviderConfig) providerWrite {
	return providerWrite{providerWire: providerToWire(pc), Headers: pc.Headers}
}

// headerNamesOf lists a provider's configured header names, sorted. The
// values are deliberately absent: they are write-only.
func headerNamesOf(headers map[string]string) []string {
	if len(headers) == 0 {
		return nil
	}
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func providerToView(pc config.ProviderConfig) providerView {
	src := keySourceOf(pc)
	return providerView{
		providerWire: providerToWire(pc),
		HeaderNames:  headerNamesOf(pc.Headers),
		HasKey:       src != "none",
		KeySource:    src,
	}
}

// UnmarshalJSON overlays one set_providers entry onto w: every field the
// entry names overwrites w's, and an explicit headers object replaces the
// stored map (an empty one clears it) while an omitted headers keeps w's
// map. Go's plain map unmarshal reuses the existing map, which would
// silently keep headers a client asked to clear.
func (w *providerWrite) UnmarshalJSON(data []byte) error {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		return err
	}
	type wireAlias providerWrite
	alias := wireAlias(*w)
	if _, present := keys["headers"]; present {
		// Detach the stored map before decoding: the explicit object is
		// the whole map, and decoding into the stored one would merge.
		alias.Headers = nil
	}
	if err := json.Unmarshal(data, &alias); err != nil {
		return err
	}
	*w = providerWrite(alias)
	return nil
}

// providerWrite.applyTo overlays the write onto pc, keeping pc's credentials,
// its headers when the wire omits them, and any field the wire does not model.
func (w providerWrite) applyTo(pc config.ProviderConfig) config.ProviderConfig {
	pc = w.providerWire.applyTo(pc)
	if w.Headers != nil {
		pc.Headers = w.Headers
	}
	return pc
}

// applyTo overlays w onto pc, keeping pc's credentials and any field the
// wire does not model.
func (w providerWire) applyTo(pc config.ProviderConfig) config.ProviderConfig {
	pc.Type, pc.BaseURL, pc.APIKeyEnv = w.Type, w.BaseURL, w.APIKeyEnv
	pc.ToolCalling, pc.Template, pc.Auth = w.ToolCalling, w.Template, w.Auth
	pc.KeepAlive, pc.ThinkingBudget = w.KeepAlive, w.ThinkingBudget
	pc.ReasoningSummary, pc.StructuredOutput = w.ReasoningSummary, w.StructuredOutput
	pc.ReasoningField = w.ReasoningField
	pc.TemperatureLocked = w.TemperatureLocked
	pc.Headers = w.Headers
	return pc
}

func keySourceOf(pc config.ProviderConfig) string {
	switch {
	case pc.APIKey != "":
		return "config"
	case pc.APIKeyEnv != "" && os.Getenv(pc.APIKeyEnv) != "":
		return "env"
	}
	return "none"
}

// modelOverrideWire is one sparse per-model override as clients see it,
// keyed by canonical "<provider>/<model>". Every field is optional; a zero
// entry deletes the key. ThinkingOptions and Pricing are deliberately absent:
// they are not editable from a client, and SetOverrides preserves them.
type modelOverrideWire struct {
	ContextWindow    int      `json:"contextWindow,omitempty"`
	MaxOutputTokens  int      `json:"maxOutputTokens,omitempty"`
	ToolCalling      string   `json:"toolCalling,omitempty"`
	Vision           string   `json:"vision,omitempty"`
	Thinking         string   `json:"thinking,omitempty"`
	ReasoningHistory string   `json:"reasoningHistory,omitempty"`
	Temperature      *float64 `json:"temperature,omitempty"`
	VerificationGate *bool    `json:"verificationGate,omitempty"`
}

func overrideToWire(o routing.ModelOverride) modelOverrideWire {
	return modelOverrideWire{
		ContextWindow:    o.ContextWindow,
		MaxOutputTokens:  o.MaxOutputTokens,
		ToolCalling:      o.ToolCalling,
		Vision:           o.Vision,
		Thinking:         o.Thinking,
		ReasoningHistory: o.ReasoningHistory,
		Temperature:      o.Temperature,
		VerificationGate: o.VerificationGate,
	}
}

// applyTo writes the wire's fields onto o and keeps o's ThinkingOptions and
// Pricing, which the wire cannot carry: an edit from a client must not drop a
// tuning those fields hold.
func (w modelOverrideWire) applyTo(o routing.ModelOverride) routing.ModelOverride {
	o.ContextWindow = w.ContextWindow
	o.MaxOutputTokens = w.MaxOutputTokens
	o.ToolCalling = w.ToolCalling
	o.Vision = w.Vision
	o.Thinking = w.Thinking
	o.ReasoningHistory = w.ReasoningHistory
	o.Temperature = w.Temperature
	o.VerificationGate = w.VerificationGate
	return o
}

// modelSlotsWire is the flat slot view: the chat slots and the embedding
// model, each a canonical "<provider>/<model>" or empty.
type modelSlotsWire struct {
	Default   string `json:"default,omitempty"`
	Fast      string `json:"fast,omitempty"`
	Reviewer  string `json:"reviewer,omitempty"`
	Marshal   string `json:"marshal,omitempty"`
	Thread    string `json:"thread,omitempty"`
	Embedding string `json:"embedding,omitempty"`
}

// discoveredModelWire is one model a provider reported, with the thinking
// levels Marshal would offer it. ThinkingLevels is absent when nothing is
// known about the model's controls.
type discoveredModelWire struct {
	ID              string   `json:"id"`
	Name            string   `json:"name,omitempty"`
	Build           string   `json:"build,omitempty"`
	ContextWindow   int      `json:"contextWindow,omitempty"`
	MaxOutputTokens int      `json:"maxOutputTokens,omitempty"`
	ThinkingLevels  []string `json:"thinkingLevels,omitempty"`
}

type budgetsWire struct {
	DailyUSD    float64 `json:"dailyUsd"`
	PerAgentUSD float64 `json:"perAgentUsd"`
	OnDailyCap  string  `json:"onDailyCap"`
	OnAgentCap  string  `json:"onAgentCap"`
}

func budgetsToWire(b config.BudgetsConfig) budgetsWire {
	return budgetsWire{b.DailyUSD, b.PerAgentUSD, b.OnDailyCap, b.OnAgentCap}
}

// ConfigGetResult is the config/get result.
type ConfigGetResult struct {
	Providers map[string]providerView `json:"providers"`
	// Models is the flat slot view: default, fast, reviewer, marshal, thread
	// and embedding.
	Models modelSlotsWire `json:"models"`
	// Overrides is the sparse per-model tuning, keyed by
	// "<provider>/<model>". A model with no entry runs on the provider
	// probe, the model catalogue and the locality defaults.
	Overrides map[string]modelOverrideWire `json:"overrides"`
	// Discovered is every configured provider's cached model list, keyed by
	// provider name. An entry outlives its TTL: a picker shows a stale list
	// rather than none.
	Discovered map[string][]discoveredModelWire `json:"discovered"`
	// CustomAgents names the configured custom agents.
	CustomAgents []string    `json:"customAgents"`
	Budgets      budgetsWire `json:"budgets"`
}

// discoveredModels reads the on-disk model cache and returns each configured
// provider's found models. The ConfigHash is checked but the TTL is not: the
// cache is what a picker offers between probes, and an expired list is still
// the best answer available offline. A provider with no entry, or whose entry
// was discovered under a different base URL or key, contributes nothing.
func (m *ConfigManager) discoveredModels(cfg config.Config) map[string][]discoveredModelWire {
	out := map[string][]discoveredModelWire{}
	cache := modelcache.Load(config.DataDir(m.home))
	for name, pc := range cfg.Providers {
		entry, ok := cache.Providers[name]
		if !ok || len(entry.Models) == 0 || entry.ConfigHash != modelcache.HashProvider(pc) {
			continue
		}
		list := make([]discoveredModelWire, 0, len(entry.Models))
		for _, mi := range entry.Models {
			d := discoveredModelWire{
				ID:              mi.ID,
				Name:            mi.Name,
				Build:           mi.Build,
				ContextWindow:   mi.ContextWindow,
				MaxOutputTokens: mi.MaxOutputTokens,
			}
			// Resolve with the model's override, as the daemon does when it
			// validates an effort: a menu built from these levels must offer
			// only what the daemon accepts.
			override := cfg.Models.Overrides[name+"/"+mi.ID].ThinkingOptions
			if opts := schema.ResolveThinkingOptions(pc.Type, mi.ID, override, entry.Models); opts != nil {
				d.ThinkingLevels = opts.Levels
			}
			list = append(list, d)
		}
		out[name] = list
	}
	return out
}

func (m *ConfigManager) snapshot(cfg config.Config) ConfigGetResult {
	res := ConfigGetResult{
		Providers: map[string]providerView{},
		Models: modelSlotsWire{
			Default:   cfg.Models.Default,
			Fast:      cfg.Models.Fast,
			Reviewer:  cfg.Models.Reviewer,
			Marshal:   cfg.Models.Marshal,
			Thread:    cfg.Models.Thread,
			Embedding: cfg.Indexing.EmbeddingModel,
		},
		Overrides:    map[string]modelOverrideWire{},
		Discovered:   m.discoveredModels(cfg),
		CustomAgents: []string{},
		Budgets:      budgetsToWire(cfg.Budgets),
	}
	for name, pc := range cfg.Providers {
		res.Providers[name] = providerToView(pc)
	}
	for ref, o := range cfg.Models.Overrides {
		res.Overrides[ref] = overrideToWire(o)
	}
	for name := range cfg.CustomAgents {
		res.CustomAgents = append(res.CustomAgents, name)
	}
	sort.Strings(res.CustomAgents)
	return res
}

// Get handles config/get.
func (m *ConfigManager) Get(ctx context.Context, params json.RawMessage) (any, error) {
	cfg, err := m.load()
	if err != nil {
		return nil, serverErrorf("load config: %v", err)
	}
	return m.snapshot(cfg), nil
}

// mergeEntries overlays the incoming entries onto existing ones: a null entry
// deletes, a present key overwrites only the fields it names.
func mergeEntries[W any](raw map[string]json.RawMessage, existing func(name string) (W, bool), onNew func() W, rejectKeys ...string) (map[string]W, []string, error) {
	updated := map[string]W{}
	var deleted []string
	for name, entry := range raw {
		if string(entry) == "null" {
			deleted = append(deleted, name)
			continue
		}
		var keys map[string]json.RawMessage
		if err := json.Unmarshal(entry, &keys); err != nil {
			return nil, nil, invalidParamsError("entry %q must be an object or null", name)
		}
		for _, k := range rejectKeys {
			if _, bad := keys[k]; bad {
				return nil, nil, invalidParamsError("entry %q: %s is not accepted here", name, k)
			}
		}
		w, ok := existing(name)
		if !ok {
			w = onNew()
		}
		if err := json.Unmarshal(entry, &w); err != nil {
			return nil, nil, invalidParamsError("entry %q: %v", name, err)
		}
		updated[name] = w
	}
	return updated, deleted, nil
}

// SetProviders handles config/set_providers.
func (m *ConfigManager) SetProviders(ctx context.Context, params json.RawMessage) (any, error) {
	var p struct {
		Providers map[string]json.RawMessage `json:"providers"`
	}
	if err := decodeParams(params, &p, "config/set_providers"); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	if p.Providers == nil {
		return nil, invalidParamsError("config/set_providers requires providers")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg, err := m.load()
	if err != nil {
		return nil, serverErrorf("load config: %v", err)
	}
	updated, deleted, err := mergeEntries(p.Providers,
		func(name string) (providerWrite, bool) {
			pc, ok := cfg.Providers[name]
			return providerToWrite(pc), ok
		},
		func() providerWrite { return providerWrite{} },
		"apiKey", "api_key")
	if err != nil {
		return nil, err
	}
	next := map[string]config.ProviderConfig{}
	for name, pc := range cfg.Providers {
		next[name] = pc
	}
	for _, name := range deleted {
		delete(next, name)
	}
	for name, w := range updated {
		next[name] = w.applyTo(next[name])
	}
	if err := config.SaveUserConfigProviders(m.path(), next); err != nil {
		return nil, invalidParamsError("save providers: %v", err)
	}
	m.reportWrite()
	return map[string]any{}, nil
}

// providerExistsError is the ACP refusal of a create-only write for a name
// that already exists. The message and code travel in the error's data, which
// the bridge branches on; the code is acpwire.CodeProviderExists.
func providerExistsError(name string) error {
	message := fmt.Sprintf("provider %q already exists", name)
	data, err := json.Marshal(acpwire.Error{Code: acpwire.CodeProviderExists, Message: message})
	if err != nil {
		return invalidParamsError("%s", message)
	}
	return &jsonRPCError{Code: invalidParams, Message: message, Data: data}
}

// CreateProvider handles config/create_provider: one create-only write of a
// complete provider profile, credentials and static headers included. A name
// that already exists is a conflict and leaves the existing provider on disk
// as it was. The answer is the sanitized view, which carries no key and no
// header values.
func (m *ConfigManager) CreateProvider(ctx context.Context, params json.RawMessage) (any, error) {
	var p acpwire.CreateProviderParams
	if err := decodeParams(params, &p, acpwire.MethodCreateProvider); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	if p.Name == "" {
		return nil, invalidParamsError("config/create_provider requires name")
	}
	pc := config.ProviderConfig{
		Type: p.Type, BaseURL: p.BaseURL, APIKey: p.APIKey, APIKeyEnv: p.APIKeyEnv,
		Headers: p.Headers, ToolCalling: p.ToolCalling, Template: p.Template,
		Auth: p.Auth, KeepAlive: p.KeepAlive, ThinkingBudget: p.ThinkingBudget,
		ReasoningSummary: p.ReasoningSummary, ReasoningField: p.ReasoningField,
		StructuredOutput: p.StructuredOutput, TemperatureLocked: p.TemperatureLocked,
	}
	// The global provider rules are checked before the write so a bad
	// provider is an invalid-params answer; the create save checks them
	// again inside the lock, which keeps a standalone caller safe too.
	if err := config.ValidateProviderForCreate(p.Name, pc); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	if err := config.ValidateProviderHeaders(pc.Headers); err != nil {
		return nil, invalidParamsError("provider %q: %v", p.Name, err)
	}
	if err := config.SaveUserConfigCreateProvider(m.path(), p.Name, pc); err != nil {
		var exists *config.ProviderExistsError
		if errors.As(err, &exists) {
			return nil, providerExistsError(p.Name)
		}
		return nil, serverErrorf("save provider: %v", err)
	}
	m.reportWrite()
	return map[string]any{"name": p.Name, "provider": providerToView(pc)}, nil
}

// SetProviderKey handles config/set_provider_key.
func (m *ConfigManager) SetProviderKey(ctx context.Context, params json.RawMessage) (any, error) {
	var p struct {
		Name string `json:"name"`
		Key  string `json:"key"`
	}
	if err := decodeParams(params, &p, "config/set_provider_key"); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	if p.Name == "" || p.Key == "" {
		return nil, invalidParamsError("config/set_provider_key requires name and key")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg, err := m.load()
	if err != nil {
		return nil, serverErrorf("load config: %v", err)
	}
	pc, ok := cfg.Providers[p.Name]
	if !ok {
		return nil, invalidParamsError("unknown provider: %s", p.Name)
	}
	pc.APIKey = p.Key
	if err := config.SaveUserConfigProviderAPIKey(m.path(), p.Name, pc); err != nil {
		return nil, serverErrorf("save provider key: %v", err)
	}
	m.reportWrite()
	return map[string]any{}, nil
}

// SetRouting handles config/set_routing. Omitted fields keep their values.
// The direct-model slots (default, fast, reviewer, marshal, thread, embedding)
// are the flat surface: an empty string clears an optional slot, and a
// non-empty one must name a configured provider. The preset-era fields are
// still accepted until M6.
func (m *ConfigManager) SetRouting(ctx context.Context, params json.RawMessage) (any, error) {
	var p struct {
		Default   *string `json:"default"`
		Fast      *string `json:"fast"`
		Reviewer  *string `json:"reviewer"`
		Marshal   *string `json:"marshal"`
		Thread    *string `json:"thread"`
		Embedding *string `json:"embedding"`
	}
	if err := decodeParams(params, &p, "config/set_routing"); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg, err := m.load()
	if err != nil {
		return nil, serverErrorf("load config: %v", err)
	}
	// validateSlot accepts "" (clear) and otherwise demands a canonical
	// reference naming a provider that exists.
	validateSlot := func(slot string, ref string) error {
		if ref == "" {
			return nil
		}
		provider, _, ok := routing.ParseModelRef(ref)
		if !ok {
			return invalidParamsError("%s: invalid model reference %q", slot, ref)
		}
		if _, known := cfg.Providers[provider]; !known {
			return invalidParamsError("%s: unknown provider %q", slot, provider)
		}
		return nil
	}
	slotsChanged := false
	if p.Default != nil {
		if err := validateSlot("default", *p.Default); err != nil {
			return nil, err
		}
		cfg.Models.Default = *p.Default
		slotsChanged = true
	}
	if p.Fast != nil {
		if err := validateSlot("fast", *p.Fast); err != nil {
			return nil, err
		}
		cfg.Models.Fast = *p.Fast
		slotsChanged = true
	}
	if p.Reviewer != nil {
		if err := validateSlot("reviewer", *p.Reviewer); err != nil {
			return nil, err
		}
		cfg.Models.Reviewer = *p.Reviewer
		slotsChanged = true
	}
	if p.Marshal != nil {
		if err := validateSlot("marshal", *p.Marshal); err != nil {
			return nil, err
		}
		cfg.Models.Marshal = *p.Marshal
		slotsChanged = true
	}
	if p.Thread != nil {
		if err := validateSlot("thread", *p.Thread); err != nil {
			return nil, err
		}
		cfg.Models.Thread = *p.Thread
		slotsChanged = true
	}
	if p.Embedding != nil {
		if err := validateSlot("embedding", *p.Embedding); err != nil {
			return nil, err
		}
		cfg.Indexing.EmbeddingModel = *p.Embedding
		slotsChanged = true
	}
	// The slots have their own writer: it owns [models]
	// default/fast/reviewer/marshal/thread,
	// the sparse override table and [indexing] embedding_model, and the
	// general section save deliberately leaves the slots alone. A call that
	// changed both surfaces saves both, the section first so the slot write is
	// the one that lands last.
	if slotsChanged {
		if err := config.SaveUserConfigModels(m.path(), cfg.Models, cfg.Indexing.EmbeddingModel); err != nil {
			return nil, serverErrorf("save routing: %v", err)
		}
	}
	// A body that named none of these fields changed nothing: announcing a
	// config write would wake the watchers and reload listeners for a file
	// that was never touched.
	if slotsChanged {
		m.reportWrite()
	}
	return map[string]any{}, nil
}

// SetOverrides handles config/set_overrides: the sparse per-model tuning
// table. Each key must be a canonical "<provider>/<model>" naming a
// configured provider. A null entry, or one that changes nothing, deletes the
// key; otherwise the entry replaces the fields the wire carries, keeping any
// ThinkingOptions or Pricing already stored.
func (m *ConfigManager) SetOverrides(ctx context.Context, params json.RawMessage) (any, error) {
	var p struct {
		Overrides map[string]*modelOverrideWire `json:"overrides"`
	}
	if err := decodeParams(params, &p, "config/set_overrides"); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	if p.Overrides == nil {
		return nil, invalidParamsError("config/set_overrides requires overrides")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg, err := m.load()
	if err != nil {
		return nil, serverErrorf("load config: %v", err)
	}
	next := map[string]routing.ModelOverride{}
	for ref, o := range cfg.Models.Overrides {
		next[ref] = o
	}
	for ref, w := range p.Overrides {
		provider, _, ok := routing.ParseModelRef(ref)
		if !ok {
			return nil, invalidParamsError("override %q: not a <provider>/<model> reference", ref)
		}
		if _, known := cfg.Providers[provider]; !known {
			return nil, invalidParamsError("override %q: unknown provider %q", ref, provider)
		}
		if w == nil {
			delete(next, ref)
			continue
		}
		merged := w.applyTo(next[ref])
		if merged.IsZero() {
			delete(next, ref)
			continue
		}
		next[ref] = merged
	}
	if err := config.SaveUserConfigModelOverrides(m.path(), next, cfg.Models.Overrides); err != nil {
		return nil, serverErrorf("save model overrides: %v", err)
	}
	m.reportWrite()
	return map[string]any{}, nil
}

// SetBudgets handles config/set_budgets.
func (m *ConfigManager) SetBudgets(ctx context.Context, params json.RawMessage) (any, error) {
	var p struct {
		Budgets *budgetsWire `json:"budgets"`
	}
	if err := decodeParams(params, &p, "config/set_budgets"); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	if p.Budgets == nil {
		return nil, invalidParamsError("config/set_budgets requires budgets")
	}
	b := p.Budgets
	if b.DailyUSD < 0 || b.PerAgentUSD < 0 {
		return nil, invalidParamsError("budget caps must not be negative")
	}
	if b.OnDailyCap != "warn" && b.OnDailyCap != "block" {
		return nil, invalidParamsError("onDailyCap must be warn or block")
	}
	if b.OnAgentCap != "warn" && b.OnAgentCap != "pause" {
		return nil, invalidParamsError("onAgentCap must be warn or pause")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg, err := m.load()
	if err != nil {
		return nil, serverErrorf("load config: %v", err)
	}
	cfg.Budgets = config.BudgetsConfig{DailyUSD: b.DailyUSD, PerAgentUSD: b.PerAgentUSD, OnDailyCap: b.OnDailyCap, OnAgentCap: b.OnAgentCap}
	if err := config.SaveUserConfigSection(m.path(), cfg); err != nil {
		return nil, serverErrorf("save budgets: %v", err)
	}
	m.reportWrite()
	return map[string]any{}, nil
}

// ConfigProbeResult is the config/probe_provider result. A failed probe is a
// result, not a protocol error.
type ConfigProbeResult struct {
	Models []ModelEntry `json:"models"`
	Error  string       `json:"error,omitempty"`
}

// ProbeProvider handles config/probe_provider with {name} or {config}.
func (m *ConfigManager) ProbeProvider(ctx context.Context, params json.RawMessage) (any, error) {
	var p struct {
		Name   string `json:"name"`
		Config *struct {
			providerWire
			APIKey  string            `json:"apiKey"`
			Headers map[string]string `json:"headers,omitempty"`
		} `json:"config"`
	}
	if err := decodeParams(params, &p, "config/probe_provider"); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	var pc config.ProviderConfig
	name := p.Name
	switch {
	case p.Config != nil:
		pc = p.Config.applyTo(config.ProviderConfig{})
		pc.APIKey = p.Config.APIKey
		pc.Headers = p.Config.Headers
		if err := config.ValidateProviderHeaders(pc.Headers); err != nil {
			return nil, invalidParamsError("provider config: %v", err)
		}
		if name == "" {
			name = "probe"
		}
	case p.Name != "":
		cfg, err := m.load()
		if err != nil {
			return nil, serverErrorf("load config: %v", err)
		}
		var ok bool
		if pc, ok = cfg.Providers[p.Name]; !ok {
			return nil, invalidParamsError("unknown provider: %s", p.Name)
		}
	default:
		return nil, invalidParamsError("config/probe_provider requires name or config")
	}
	pctx, cancel := context.WithTimeout(ctx, configProbeTimeout)
	defer cancel()
	models, err := m.probe(pctx, name, pc)
	if err != nil {
		return ConfigProbeResult{Models: []ModelEntry{}, Error: err.Error()}, nil
	}
	// A successful probe is the freshest discovery there is, so the cache is
	// updated here: the next config/get answers the models this call just
	// found without waiting for another probe. An ad-hoc "probe" (the
	// unnamed config variant) has no configured provider to key by, so it
	// writes nothing.
	if name != "probe" {
		m.cacheModels(name, pc, models)
	}
	out := make([]ModelEntry, 0, len(models))
	for _, mi := range models {
		out = append(out, ModelEntry{ID: mi.ID, ContextWindow: mi.ContextWindow})
	}
	return ConfigProbeResult{Models: out}, nil
}

// cacheModels records a probe's result in the on-disk discovery cache. A
// failed write is not a failed probe: the cache is an optimization, and the
// caller already has the models in hand. A list carrying a static fallback is
// not a discovery at all, so it is never cached: writing it would present a
// guess as a fresh catalog and keep it alive across launches.
func (m *ConfigManager) cacheModels(name string, pc config.ProviderConfig, models []schema.ModelInfo) {
	if schema.HasFallback(models) {
		return
	}
	dir := config.DataDir(m.home)
	cache := modelcache.Load(dir)
	cache.Providers[name] = modelcache.Entry{
		ConfigHash: modelcache.HashProvider(pc),
		Models:     models,
		FetchedAt:  time.Now(),
	}
	_ = modelcache.Save(dir, cache)
}
