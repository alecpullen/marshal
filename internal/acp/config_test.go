package acp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/llm/provider/modelcache"
	"marshal/internal/llm/schema"
)

// newConfigTestManager builds a manager over a temp home, exercising the real
// load path (nil load) but never the production probe: NewConfigManager's
// default probe constructs a real provider and asks it for its model list, so
// a fixture provider pointed at a localhost endpoint would reach whatever the
// developer happens to have listening there. Tests install their own probe.
func newConfigTestManager(t *testing.T) *ConfigManager {
	t.Helper()
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home+"/xdg")
	m := NewConfigManager(home, nil, nil)
	m.probe = func(context.Context, string, config.ProviderConfig) ([]schema.ModelInfo, error) {
		return nil, errors.New("test-owned probe: no endpoint fixture was installed")
	}
	return m
}

func cfgCall(t *testing.T, fn func(context.Context, json.RawMessage) (any, error), params string) any {
	t.Helper()
	v, err := fn(context.Background(), json.RawMessage(params))
	if err != nil {
		t.Fatalf("call %s: %v", params, err)
	}
	return v
}

func cfgErr(t *testing.T, fn func(context.Context, json.RawMessage) (any, error), params string) error {
	t.Helper()
	_, err := fn(context.Background(), json.RawMessage(params))
	if err == nil {
		t.Fatalf("call %s: want error", params)
	}
	return err
}

func cfgGet(t *testing.T, m *ConfigManager) ConfigGetResult {
	t.Helper()
	return cfgCall(t, m.Get, `{}`).(ConfigGetResult)
}

func seedProviderAndPreset(t *testing.T, m *ConfigManager) {
	t.Helper()
	cfgCall(t, m.SetProviders, `{"providers":{"local":{"type":"ollama","baseUrl":"http://localhost:11434","toolCalling":true}}}`)
	cfgCall(t, m.SetPresets, `{"presets":{"local/qwen":{"provider":"local","model":"qwen","contextWindow":32000}}}`)
}

// TestSetPresetsKeepsExplicitLimitsWhenWireOmitsThem pins the web-UI save
// path: limits are omitempty on the wire, so a client that leaves a limit
// blank sends 0, and that must not zero-fill an explicit preset value.
func TestSetPresetsKeepsExplicitLimitsWhenWireOmitsThem(t *testing.T) {
	m := newConfigTestManager(t)
	seedProviderAndPreset(t, m)
	cfgCall(t, m.SetPresets, `{"presets":{"local/qwen":{"provider":"local","model":"qwen","contextWindow":1000000,"maxOutputTokens":128000}}}`)

	// Re-save with the limit fields omitted (wire value 0).
	cfgCall(t, m.SetPresets, `{"presets":{"local/qwen":{"provider":"local","model":"qwen"}}}`)
	if pr := cfgGet(t, m).Presets["local/qwen"]; pr.ContextWindow != 1000000 || pr.MaxOutputTokens != 128000 {
		t.Fatalf("omitted wire limits zero-filled the preset: %+v", pr)
	}

	// An explicit non-zero wire value still applies.
	cfgCall(t, m.SetPresets, `{"presets":{"local/qwen":{"provider":"local","model":"qwen","contextWindow":2000000}}}`)
	if pr := cfgGet(t, m).Presets["local/qwen"]; pr.ContextWindow != 2000000 || pr.MaxOutputTokens != 128000 {
		t.Fatalf("explicit wire limit not applied: %+v", pr)
	}
}

func TestConfigGetSetRoundTrip(t *testing.T) {
	m := newConfigTestManager(t)
	seedProviderAndPreset(t, m)
	res := cfgGet(t, m)
	pv, ok := res.Providers["local"]
	if !ok || pv.BaseURL != "http://localhost:11434" || !pv.ToolCalling || pv.KeySource != "none" || pv.HasKey {
		t.Fatalf("provider = %+v", pv)
	}
	if pr := res.Presets["local/qwen"]; pr.Model != "qwen" || pr.ContextWindow != 32000 {
		t.Fatalf("preset = %+v", pr)
	}
	if len(res.Roles) == 0 || res.Roles[0] != "router" {
		t.Fatalf("roles = %v", res.Roles)
	}

	// A partial entry keeps the fields it leaves out.
	cfgCall(t, m.SetProviders, `{"providers":{"local":{"keepAlive":"10m"}}}`)
	pv = cfgGet(t, m).Providers["local"]
	if pv.KeepAlive != "10m" || pv.BaseURL != "http://localhost:11434" || pv.Type != "ollama" {
		t.Fatalf("after partial set = %+v", pv)
	}
	// null deletes.
	cfgCall(t, m.SetProviders, `{"providers":{"local":null}}`)
	if _, ok := cfgGet(t, m).Providers["local"]; ok {
		t.Fatal("provider not deleted")
	}
}

func TestConfigAPIKeyNeverReturnedOrAccepted(t *testing.T) {
	m := newConfigTestManager(t)
	seedProviderAndPreset(t, m)
	err := cfgErr(t, m.SetProviders, `{"providers":{"local":{"apiKey":"sk-secret"}}}`)
	var rpc *jsonRPCError
	if !errors.As(err, &rpc) || rpc.Code != invalidParams {
		t.Fatalf("err = %v", err)
	}
	cfgErr(t, m.SetProviders, `{"providers":{"local":{"api_key":"sk-secret"}}}`)

	cfgCall(t, m.SetProviderKey, `{"name":"local","key":"sk-secret"}`)
	res := cfgGet(t, m)
	data, _ := json.Marshal(res)
	if strings.Contains(string(data), "sk-secret") || strings.Contains(strings.ToLower(string(data)), `"apikey"`) {
		t.Fatalf("key leaked: %s", data)
	}
	if pv := res.Providers["local"]; !pv.HasKey || pv.KeySource != "config" {
		t.Fatalf("provider = %+v", pv)
	}
	cfgErr(t, m.SetProviderKey, `{"name":"missing","key":"k"}`)
	// Saving other fields keeps the stored key.
	cfgCall(t, m.SetProviders, `{"providers":{"local":{"keepAlive":"5m"}}}`)
	if pv := cfgGet(t, m).Providers["local"]; !pv.HasKey || pv.KeySource != "config" {
		t.Fatalf("key lost: %+v", pv)
	}
}

func TestConfigKeySourceEnv(t *testing.T) {
	m := newConfigTestManager(t)
	t.Setenv("MARSHAL_TEST_KEY", "abc")
	cfgCall(t, m.SetProviders, `{"providers":{"remote":{"type":"openai_compatible","baseUrl":"https://example.com/v1","apiKeyEnv":"MARSHAL_TEST_KEY"}}}`)
	if pv := cfgGet(t, m).Providers["remote"]; !pv.HasKey || pv.KeySource != "env" {
		t.Fatalf("provider = %+v", pv)
	}
	t.Setenv("MARSHAL_TEST_KEY", "")
	if pv := cfgGet(t, m).Providers["remote"]; pv.HasKey || pv.KeySource != "none" {
		t.Fatalf("provider = %+v", pv)
	}
}

func TestConfigPresetNeedsProvider(t *testing.T) {
	m := newConfigTestManager(t)
	cfgErr(t, m.SetPresets, `{"presets":{"x/y":{"provider":"x","model":"y"}}}`)
}

func TestConfigRouting(t *testing.T) {
	m := newConfigTestManager(t)
	seedProviderAndPreset(t, m)
	cfgErr(t, m.SetRouting, `{"profiles":{"p":{"implementer":{"preset":"nope"}}}}`)
	cfgErr(t, m.SetRouting, `{"profiles":{"p":{"bogus":{"preset":"local/qwen"}}}}`)
	cfgErr(t, m.SetRouting, `{"profiles":{"p":{"implementer":{"preset":"local/qwen"}}},"defaultProfile":"other"}`)

	cfgCall(t, m.SetRouting, `{"profiles":{"p":{"implementer":{"preset":"local/qwen"},"reviewer":{"preset":"local/qwen"}}},"defaultProfile":"p","activePreset":"local/qwen"}`)
	res := cfgGet(t, m)
	if res.DefaultProfile != "p" || res.ActivePreset != "local/qwen" || res.Profiles["p"]["reviewer"].Preset != "local/qwen" {
		t.Fatalf("routing = %+v", res)
	}
	// Providers and presets survive a routing save.
	if _, ok := res.Providers["local"]; !ok || res.Presets["local/qwen"].Model != "qwen" {
		t.Fatalf("lost data: %+v", res)
	}
}

func TestConfigBudgets(t *testing.T) {
	m := newConfigTestManager(t)
	cfgErr(t, m.SetBudgets, `{"budgets":{"dailyUsd":1,"perAgentUsd":0,"onDailyCap":"pause","onAgentCap":"warn"}}`)
	cfgErr(t, m.SetBudgets, `{"budgets":{"dailyUsd":-1,"perAgentUsd":0,"onDailyCap":"warn","onAgentCap":"warn"}}`)
	cfgCall(t, m.SetBudgets, `{"budgets":{"dailyUsd":25,"perAgentUsd":5,"onDailyCap":"block","onAgentCap":"pause"}}`)
	b := cfgGet(t, m).Budgets
	if b.DailyUSD != 25 || b.PerAgentUSD != 5 || b.OnDailyCap != "block" || b.OnAgentCap != "pause" {
		t.Fatalf("budgets = %+v", b)
	}
}

func TestConfigProbeProvider(t *testing.T) {
	m := newConfigTestManager(t)
	seedProviderAndPreset(t, m)
	var gotName string
	m.probe = func(ctx context.Context, name string, pc config.ProviderConfig) ([]schema.ModelInfo, error) {
		gotName = name
		if pc.BaseURL == "http://bad" {
			return nil, errors.New("connection refused")
		}
		return []schema.ModelInfo{{ID: "qwen", ContextWindow: 32000}}, nil
	}
	res := cfgCall(t, m.ProbeProvider, `{"name":"local"}`).(ConfigProbeResult)
	if gotName != "local" || len(res.Models) != 1 || res.Models[0].ID != "qwen" || res.Error != "" {
		t.Fatalf("probe = %+v (%s)", res, gotName)
	}
	res = cfgCall(t, m.ProbeProvider, `{"config":{"type":"ollama","baseUrl":"http://bad"}}`).(ConfigProbeResult)
	if res.Error != "connection refused" || res.Models == nil || len(res.Models) != 0 {
		t.Fatalf("failing probe = %+v", res)
	}
	cfgErr(t, m.ProbeProvider, `{"name":"missing"}`)
	cfgErr(t, m.ProbeProvider, `{}`)
}

// TestConfigGetIncludesSlotsOverridesAndDiscoveredCache pins the direct-model
// document: config/get answers the flat slots, the sparse override table and
// each provider's cached model list without a network call. The cache entry is
// served past its TTL on purpose — a picker shows a stale list rather than an
// empty one — and its thinking levels come from the same resolver the effort
// gate uses.
func TestConfigGetIncludesSlotsOverridesAndDiscoveredCache(t *testing.T) {
	t.Setenv("MARSHAL_DATA_DIR", t.TempDir())
	m := newConfigTestManager(t)
	seedProviderAndPreset(t, m)

	cfgCall(t, m.SetRouting, `{"default":"local/qwen","fast":"local/qwen"}`)
	cfgCall(t, m.SetOverrides, `{"overrides":{"local/qwen":{"thinking":"high","contextWindow":64000}}}`)

	pc := config.ProviderConfig{Type: "ollama", BaseURL: "http://localhost:11434"}
	cache := modelcache.Load(config.DataDir(m.home))
	cache.Providers["local"] = modelcache.Entry{
		ConfigHash: modelcache.HashProvider(pc),
		Models: []schema.ModelInfo{{
			ID:              "qwen",
			ContextWindow:   32000,
			MaxOutputTokens: 4096,
			Thinking:        &schema.ThinkingOptions{Levels: []string{"low", "high"}, Mode: "effort"},
		}},
		// Past the TTL: the entry still answers a picker.
		FetchedAt: time.Now().Add(-72 * time.Hour),
	}
	if err := modelcache.Save(config.DataDir(m.home), cache); err != nil {
		t.Fatalf("seed model cache: %v", err)
	}

	res := cfgGet(t, m)
	if res.Models.Default != "local/qwen" || res.Models.Fast != "local/qwen" || res.Models.Reviewer != "" {
		t.Fatalf("slots = %+v", res.Models)
	}
	ov := res.Overrides["local/qwen"]
	if ov.Thinking != "high" || ov.ContextWindow != 64000 {
		t.Fatalf("override = %+v", ov)
	}
	found := res.Discovered["local"]
	if len(found) != 1 || found[0].ID != "qwen" || found[0].ContextWindow != 32000 || found[0].MaxOutputTokens != 4096 {
		t.Fatalf("discovered = %+v", found)
	}
	if got := found[0].ThinkingLevels; len(got) != 2 || got[0] != "low" || got[1] != "high" {
		t.Fatalf("thinking levels = %v", got)
	}
}

// TestConfigSetOverridesAddUpdateDelete pins config/set_overrides: a valid
// <provider>/<model> key persists the sparse tuning, a later write replaces
// the fields it carries, and a null or zero-value entry deletes the key.
func TestConfigSetOverridesAddUpdateDelete(t *testing.T) {
	t.Setenv("MARSHAL_DATA_DIR", t.TempDir())
	m := newConfigTestManager(t)
	seedProviderAndPreset(t, m)

	// Unknown providers and malformed references are refused before any write.
	cfgErr(t, m.SetOverrides, `{"overrides":{"missing/model":{"thinking":"high"}}}`)
	cfgErr(t, m.SetOverrides, `{"overrides":{"noslash":{"thinking":"high"}}}`)
	cfgErr(t, m.SetOverrides, `{}`)

	// local/other has no preset, so the entry under test is the only source of
	// its override: load-time migration derives overrides from presets, and a
	// preset-backed key would come back after a delete.
	cfgCall(t, m.SetOverrides, `{"overrides":{"local/other":{"thinking":"high","temperature":0.2}}}`)
	ov := cfgGet(t, m).Overrides["local/other"]
	if ov.Thinking != "high" || ov.Temperature == nil || *ov.Temperature != 0.2 {
		t.Fatalf("added override = %+v", ov)
	}

	// A later write replaces what the wire carries: thinking is cleared here
	// because the entry states the model's whole tuning.
	cfgCall(t, m.SetOverrides, `{"overrides":{"local/other":{"maxOutputTokens":8192}}}`)
	ov = cfgGet(t, m).Overrides["local/other"]
	if ov.MaxOutputTokens != 8192 || ov.Thinking != "" || ov.Temperature != nil {
		t.Fatalf("updated override = %+v", ov)
	}

	// null deletes.
	cfgCall(t, m.SetOverrides, `{"overrides":{"local/other":null}}`)
	if _, ok := cfgGet(t, m).Overrides["local/other"]; ok {
		t.Fatal("override not deleted by null")
	}

	// A zero-value entry deletes too, so a reset leaves no empty key behind.
	cfgCall(t, m.SetOverrides, `{"overrides":{"local/other":{"thinking":"low"}}}`)
	cfgCall(t, m.SetOverrides, `{"overrides":{"local/other":{}}}`)
	if _, ok := cfgGet(t, m).Overrides["local/other"]; ok {
		t.Fatal("override not deleted by a zero entry")
	}
}

// TestConfigSetRoutingDirectSlots pins config/set_routing's direct surface: a
// flat slot must name a configured provider, an empty one clears an optional
// slot, and the value survives a reload.
func TestConfigSetRoutingDirectSlots(t *testing.T) {
	t.Setenv("MARSHAL_DATA_DIR", t.TempDir())
	m := newConfigTestManager(t)
	seedProviderAndPreset(t, m)

	cfgErr(t, m.SetRouting, `{"default":"missing/model"}`)
	cfgErr(t, m.SetRouting, `{"fast":"noslash"}`)

	cfgCall(t, m.SetRouting, `{"default":"local/qwen","fast":"local/qwen","reviewer":"local/qwen","embedding":"local/qwen"}`)
	slots := cfgGet(t, m).Models
	if slots.Default != "local/qwen" || slots.Fast != "local/qwen" ||
		slots.Reviewer != "local/qwen" || slots.Embedding != "local/qwen" {
		t.Fatalf("slots = %+v", slots)
	}
	// The general section save must not have dropped providers or presets.
	res := cfgGet(t, m)
	if _, ok := res.Providers["local"]; !ok || res.Presets["local/qwen"].Model != "qwen" {
		t.Fatalf("lost data: %+v", res)
	}

	// The optional slots clear; default is left as it is.
	cfgCall(t, m.SetRouting, `{"fast":"","reviewer":"","embedding":""}`)
	slots = cfgGet(t, m).Models
	if slots.Fast != "" || slots.Reviewer != "" || slots.Embedding != "" || slots.Default != "local/qwen" {
		t.Fatalf("cleared slots = %+v", slots)
	}
}

// TestConfigProbeProviderPopulatesModelCache pins that a successful probe
// writes the discovered models to the cache, so the very next config/get
// answers them without waiting for another probe.
func TestConfigProbeProviderPopulatesModelCache(t *testing.T) {
	t.Setenv("MARSHAL_DATA_DIR", t.TempDir())
	m := newConfigTestManager(t)
	seedProviderAndPreset(t, m)
	if found := cfgGet(t, m).Discovered["local"]; len(found) != 0 {
		t.Fatalf("discovered before the probe = %+v", found)
	}

	m.probe = func(ctx context.Context, name string, pc config.ProviderConfig) ([]schema.ModelInfo, error) {
		return []schema.ModelInfo{{
			ID:              "qwen",
			ContextWindow:   32000,
			MaxOutputTokens: 4096,
			Thinking:        &schema.ThinkingOptions{Levels: []string{"low", "high"}, Mode: "effort"},
		}}, nil
	}
	res := cfgCall(t, m.ProbeProvider, `{"name":"local"}`).(ConfigProbeResult)
	if len(res.Models) != 1 || res.Models[0].ID != "qwen" {
		t.Fatalf("probe = %+v", res)
	}

	found := cfgGet(t, m).Discovered["local"]
	if len(found) != 1 || found[0].ID != "qwen" || found[0].ContextWindow != 32000 {
		t.Fatalf("discovered after the probe = %+v", found)
	}
	if got := found[0].ThinkingLevels; len(got) != 2 || got[1] != "high" {
		t.Fatalf("thinking levels = %v", got)
	}
}
