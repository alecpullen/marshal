package tui

import (
	"errors"
	"os"
	"strings"
	"testing"

	"marshal/internal/acp/service"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/app/tui/modeloptions"
	"marshal/internal/app/tui/picker"
	"marshal/internal/llm/routing"
	"marshal/internal/llm/schema"
)

// coderKey is the canonical model reference the options tests edit.
const coderKey = "ollama/qwen2.5-coder:7b"

// setCoderRoute points the session's active route at coderKey so /options and
// the thinking-options lookups resolve a provider and model.
func setCoderRoute(m Model) {
	stateOf(m).SetActiveRoute(session.RouteInfo{
		Role: routing.RoleImplementer, Profile: "p", Provider: "ollama", Model: "qwen2.5-coder:7b", Active: true,
	})
}

func coderOverrides(window, maxOutput int) map[string]routing.ModelOverride {
	return map[string]routing.ModelOverride{
		coderKey: {ContextWindow: window, MaxOutputTokens: maxOutput},
	}
}

func TestOptionsIdleChangePersistsAndReloads(t *testing.T) {
	reloads := 0
	m, workDir, homeDir := newModelForConfigTest(t, func(d *service.Deps) {
		d.ReloadConfig = func(cfg config.Config) error {
			reloads++
			d.State.Config = cfg
			return nil
		}
	})
	setCoderRoute(m)
	stateOf(m).Config.Models.Overrides = coderOverrides(32000, 2048)

	m2, settle := m.Update(modeloptions.ChangedMsg{
		Config: config.Config{
			Models: config.ModelsConfig{
				Overrides: coderOverrides(64000, 4096),
			},
		},
		ModelKey: coderKey,
		FieldID:  "context_window",
		OldValue: "32000",
		NewValue: "64000",
	})
	m = asModel(t, m2)

	// The reload runs from the call queue, so the override lands when its
	// result is handled.
	m = settleCalls(t, m, settle)
	if reloads != 1 {
		t.Fatalf("the runtime reload ran %d times, want 1", reloads)
	}
	if m.pendingModelOptions != nil {
		t.Fatal("pending state should be nil after idle commit")
	}
	if stateOf(m).Config.Models.Overrides[coderKey].ContextWindow != 64000 {
		t.Fatalf("live override context window = %d, want 64000", stateOf(m).Config.Models.Overrides[coderKey].ContextWindow)
	}
	// Overrides are user-global: the new value lands in the user config and
	// never in the project file.
	data, err := os.ReadFile(config.UserConfigPath(homeDir))
	if err != nil {
		t.Fatalf("read user config: %v", err)
	}
	if !strings.Contains(string(data), "64000") {
		t.Fatalf("saved user config missing new value:\n%s", string(data))
	}
	if data, err := os.ReadFile(config.ProjectConfigPath(workDir)); err == nil && strings.Contains(string(data), "64000") {
		t.Fatalf("override value leaked into project config:\n%s", string(data))
	}
}

func TestOptionsBusyChangeSavesWithoutReloading(t *testing.T) {
	reloads := 0
	m, workDir, homeDir := newModelForConfigTest(t, func(d *service.Deps) {
		d.ReloadConfig = func(config.Config) error { reloads++; return nil }
	})
	m.busy = true
	setCoderRoute(m)
	stateOf(m).Config.Models.Overrides = coderOverrides(32000, 2048)

	m2, _ := m.Update(modeloptions.ChangedMsg{
		Config: config.Config{
			Models: config.ModelsConfig{
				Overrides: coderOverrides(64000, 4096),
			},
		},
		ModelKey: coderKey,
		FieldID:  "context_window",
		OldValue: "32000",
		NewValue: "64000",
	})
	m = asModel(t, m2)

	if reloads != 0 {
		t.Fatalf("the runtime reload ran %d times while busy, want 0", reloads)
	}
	if stateOf(m).Config.Models.Overrides[coderKey].ContextWindow != 32000 {
		t.Fatalf("live override changed while busy: got %d, want 32000", stateOf(m).Config.Models.Overrides[coderKey].ContextWindow)
	}
	if m.pendingModelOptions == nil {
		msgs := stateOf(m).Messages()
		last := ""
		if len(msgs) > 0 {
			last = msgs[len(msgs)-1].Content
		}
		t.Fatalf("expected pending candidate after busy commit; last system message: %q", last)
	}
	data, err := os.ReadFile(config.UserConfigPath(homeDir))
	if err != nil {
		t.Fatalf("read user config: %v", err)
	}
	if !strings.Contains(string(data), "64000") {
		t.Fatalf("saved user config missing candidate value:\n%s", string(data))
	}
	if data, err := os.ReadFile(config.ProjectConfigPath(workDir)); err == nil && strings.Contains(string(data), "64000") {
		t.Fatalf("override value leaked into project config:\n%s", string(data))
	}
}

func TestOptionsPendingChangeFlushesWhenIdle(t *testing.T) {
	reloads := 0
	m, _, _ := newModelForConfigTest(t, func(d *service.Deps) {
		d.ReloadConfig = func(cfg config.Config) error {
			reloads++
			d.State.Config = cfg
			return nil
		}
	})
	m.busy = true
	setCoderRoute(m)
	stateOf(m).Config.Models.Overrides = coderOverrides(32000, 2048)

	m2, _ := m.Update(modeloptions.ChangedMsg{
		Config: config.Config{
			Models: config.ModelsConfig{
				Overrides: coderOverrides(64000, 4096),
			},
		},
		ModelKey: coderKey,
		FieldID:  "context_window",
		OldValue: "32000",
		NewValue: "64000",
	})
	m = asModel(t, m2)

	m.busy = false
	// The turn-end change is what activates the candidate: a changedMsg lands in
	// handleChanged, which queues the reload. The pump command it also returns
	// blocks until the next signal, so it is dropped rather than run; the reload
	// it queued is settled below.
	m, _ = m.handleChanged(changedMsg{ch: m.sess.Changed()})
	m = settleCalls(t, m)
	if reloads != 1 {
		t.Fatalf("the runtime reload ran %d times on flush, want 1", reloads)
	}
	if m.pendingModelOptions != nil {
		t.Fatal("pending state should be cleared after flush")
	}
	if stateOf(m).Config.Models.Overrides[coderKey].ContextWindow != 64000 {
		t.Fatalf("live override context window = %d, want 64000", stateOf(m).Config.Models.Overrides[coderKey].ContextWindow)
	}
}

func TestOptionsReloadFailureRetainsPendingCandidate(t *testing.T) {
	reloads := 0
	m, _, _ := newModelForConfigTest(t, func(d *service.Deps) {
		d.ReloadConfig = func(config.Config) error {
			reloads++
			return errors.New("reload failed")
		}
	})
	m.busy = true
	setCoderRoute(m)
	stateOf(m).Config.Models.Overrides = coderOverrides(32000, 2048)

	m2, _ := m.Update(modeloptions.ChangedMsg{
		Config: config.Config{
			Models: config.ModelsConfig{
				Overrides: coderOverrides(64000, 4096),
			},
		},
		ModelKey: coderKey,
		FieldID:  "context_window",
		OldValue: "32000",
		NewValue: "64000",
	})
	m = asModel(t, m2)

	m.busy = false
	// The turn-end change is what activates the candidate; handleChanged queues
	// the reload, and its blocking pump command is dropped.
	m, _ = m.handleChanged(changedMsg{ch: m.sess.Changed()})
	m = settleCalls(t, m)
	if reloads != 1 {
		t.Fatalf("the runtime reload ran %d times, want 1", reloads)
	}
	if m.pendingModelOptions == nil {
		t.Fatal("pending candidate should be retained after reload failure")
	}
	if !m.pendingModelOptions.retry {
		t.Fatal("retry flag should be set after reload failure")
	}
	if stateOf(m).Config.Models.Overrides[coderKey].ContextWindow != 32000 {
		t.Fatalf("live override should remain usable: got %d, want 32000", stateOf(m).Config.Models.Overrides[coderKey].ContextWindow)
	}
}

// TestOptionsProviderPickerIncludesEmbeddingSlot covers the provider drill-in
// picker. An indexing.embedding_model that is neither discovered nor
// overridden still has to be reachable from /options, so it is unioned in with
// the flat slots; a model of another provider must never reach the picker.
func TestOptionsProviderPickerIncludesEmbeddingSlot(t *testing.T) {
	m := newTestModel(t)
	stateOf(m).Config.Providers = map[string]config.ProviderConfig{
		"ollama": {Type: "ollama", BaseURL: "http://localhost:11434"},
	}
	stateOf(m).Config.Models.Default = "ollama/qwen2.5-coder:7b"
	stateOf(m).Config.Indexing.EmbeddingModel = "ollama/nomic-embed-text"
	stateOf(m).Config.Models.Overrides = map[string]routing.ModelOverride{
		"ollama/overridden": {ContextWindow: 8192},
	}
	m.discovered = map[string][]schema.ModelInfo{
		"ollama":    {{ID: "llama3.2"}},
		"anthropic": {{ID: "sonnet"}},
	}

	m.openModelOptionsForProvider("ollama")

	if m.pickerCommand != "model-options" {
		t.Fatalf("pickerCommand = %q, want %q", m.pickerCommand, "model-options")
	}
	p, ok := m.dock.Panel().(*picker.Model)
	if !ok {
		t.Fatal("openModelOptionsForProvider should open a picker")
	}
	var got []string
	for _, item := range p.Items() {
		got = append(got, item.Value)
	}
	want := []string{
		"ollama/llama3.2",
		"ollama/nomic-embed-text",
		"ollama/overridden",
		"ollama/qwen2.5-coder:7b",
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("picker items = %v, want %v", got, want)
	}
}
