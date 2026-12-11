package modeloptions

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"marshal/internal/app/config"
	"marshal/internal/llm/routing"
)

const (
	activeKey = "ollama/qwen2.5-coder:7b"
	otherKey  = "ollama/llama3"
)

func testConfig() config.Config {
	return config.Config{
		Models: config.ModelsConfig{
			Overrides: map[string]routing.ModelOverride{
				activeKey: {
					ContextWindow:   32000,
					MaxOutputTokens: 2048,
				},
				otherKey: {
					ContextWindow:   8192,
					MaxOutputTokens: 1024,
				},
			},
		},
	}
}

func TestPanelShowsActiveModelFields(t *testing.T) {
	cfg := testConfig()
	p := New(cfg, activeKey, true)
	view := p.View(80, 12)
	if !strings.Contains(view, activeKey) {
		t.Fatalf("view missing model key:\n%s", view)
	}
	if !strings.Contains(view, "Context window") {
		t.Fatalf("view missing context window row:\n%s", view)
	}
	if !strings.Contains(view, "Max output tokens") {
		t.Fatalf("view missing max output row:\n%s", view)
	}
}

func TestPanelOpensWithoutAnExistingOverride(t *testing.T) {
	cfg := testConfig()
	delete(cfg.Models.Overrides, activeKey)
	p := New(cfg, activeKey, true)
	// Every row reads as unset; editing one creates the entry.
	p.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	p.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	for _, r := range "64000" {
		p.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	cmd := p.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected a command from committing the edit")
	}
	msg := cmd().(ChangedMsg)
	if got := msg.Config.Models.Overrides[activeKey].ContextWindow; got != 64000 {
		t.Fatalf("committed context window = %d, want 64000", got)
	}
}

func TestPanelEmitsCopiedCandidateOnCommit(t *testing.T) {
	cfg := testConfig()
	original := cfg.Models.Overrides[activeKey].ContextWindow
	p := New(cfg, activeKey, true)

	// Navigate to context row (cursor starts at row 0).
	p.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !p.fields.Editing() {
		t.Fatal("expected editing mode")
	}
	// Clear pre-populated value and type 64000 while editing.
	p.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	for _, r := range "64000" {
		p.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	cmd := p.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected a command from committing the edit")
	}
	msg := cmd().(ChangedMsg)
	if msg.ModelKey != activeKey {
		t.Fatalf("ModelKey = %q, want %q", msg.ModelKey, activeKey)
	}
	if msg.Config.Models.Overrides[activeKey].ContextWindow != 64000 {
		t.Fatalf("committed context window = %d, want 64000", msg.Config.Models.Overrides[activeKey].ContextWindow)
	}
	if cfg.Models.Overrides[activeKey].ContextWindow != original {
		t.Fatalf("original config was mutated: got %d, want %d", cfg.Models.Overrides[activeKey].ContextWindow, original)
	}
	if msg.Config.Models.Overrides[otherKey].ContextWindow != 8192 {
		t.Fatalf("other override was mutated: got %d, want 8192", msg.Config.Models.Overrides[otherKey].ContextWindow)
	}
}

func TestPanelZeroMeansAutomatic(t *testing.T) {
	cfg := testConfig()
	p := New(cfg, activeKey, true)

	p.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	p.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	for _, r := range "0" {
		p.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	p.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if p.cfg.Models.Overrides[activeKey].ContextWindow != 0 {
		t.Fatalf("stored value = %d, want 0", p.cfg.Models.Overrides[activeKey].ContextWindow)
	}
	if !strings.Contains(p.View(80, 12), "automatic") {
		t.Fatalf("rendered value should show automatic:\n%s", p.View(80, 12))
	}
}

// TestPanelPrunesZeroOverride pins the sparse contract: returning every field
// to its automatic value deletes the entry rather than leaving a zero-value
// one in the config file.
func TestPanelPrunesZeroOverride(t *testing.T) {
	cfg := testConfig()
	// A model with exactly one set field.
	cfg.Models.Overrides[activeKey] = routing.ModelOverride{ContextWindow: 32000}
	p := New(cfg, activeKey, true)

	p.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	p.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	for _, r := range "0" {
		p.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	cmd := p.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected a command from committing the edit")
	}
	msg := cmd().(ChangedMsg)
	if _, ok := msg.Config.Models.Overrides[activeKey]; ok {
		t.Fatalf("zero override should be pruned, got %+v", msg.Config.Models.Overrides[activeKey])
	}
	if _, ok := msg.Config.Models.Overrides[otherKey]; !ok {
		t.Fatal("unrelated override must survive the prune")
	}
}

func TestPanelRejectsNegativeValues(t *testing.T) {
	cfg := testConfig()
	p := New(cfg, activeKey, true)

	p.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	p.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	for _, r := range "-1" {
		p.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	cmd := p.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if p.fields.ErrMsg == "" {
		t.Fatal("expected field-list error for negative value")
	}
	if p.cfg.Models.Overrides[activeKey].ContextWindow != 32000 {
		t.Fatalf("stored value changed on rejected input: got %d, want 32000", p.cfg.Models.Overrides[activeKey].ContextWindow)
	}
	if cmd != nil {
		if _, ok := cmd().(ChangedMsg); ok {
			t.Fatal("negative value should not emit ChangedMsg")
		}
	}
}

func TestPanelThinkingDescriptor(t *testing.T) {
	cfg := testConfig()
	p := New(cfg, activeKey, true)

	// Find the thinking descriptor.
	var d *descriptor
	for i := range p.descriptors() {
		if p.descriptors()[i].id == "thinking" {
			d = &p.descriptors()[i]
			break
		}
	}
	if d == nil {
		t.Fatal("thinking descriptor not found")
	}
	if d.getStr(cfg.Models.Overrides[activeKey]) != "default" {
		t.Fatalf("empty Thinking should read as 'default', got %q", d.getStr(cfg.Models.Overrides[activeKey]))
	}

	// Set "high".
	m := cfg.Models.Overrides[activeKey]
	d.setStr(&m, "high")
	if m.Thinking != "high" {
		t.Fatalf("setStr(high) -> Thinking = %q, want high", m.Thinking)
	}
	if d.getStr(m) != "high" {
		t.Fatalf("getStr after high = %q, want high", d.getStr(m))
	}

	// Set "default" maps back to "".
	d.setStr(&m, "default")
	if m.Thinking != "" {
		t.Fatalf("setStr(default) -> Thinking = %q, want empty", m.Thinking)
	}
}

// TestPanelHasNoLocalOnlyRow pins that locality is derived from the provider's
// BaseURL and is therefore not an editable override field.
func TestPanelHasNoLocalOnlyRow(t *testing.T) {
	for _, d := range New(testConfig(), activeKey, true).descriptors() {
		if d.id == "local_only" {
			t.Fatal("local_only must not be an override row: it is derived from the provider")
		}
	}
}

func TestPanelEscClosesAtRoot(t *testing.T) {
	cfg := testConfig()
	p := New(cfg, activeKey, true)
	cmd := p.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if cmd == nil {
		t.Fatal("expected a command from Esc at root")
	}
	if _, ok := cmd().(ClosedMsg); !ok {
		t.Fatalf("expected ClosedMsg, got %T", cmd())
	}
}

func TestPanelHidesThinkingRowWhenReasoningUnsupported(t *testing.T) {
	cfg := testConfig()
	for _, d := range New(cfg, activeKey, false).descriptors() {
		if d.id == "thinking" {
			t.Fatal("thinking row must be hidden when reasoning is known-unsupported")
		}
	}
	found := false
	for _, d := range New(cfg, activeKey, true).descriptors() {
		if d.id == "thinking" {
			found = true
		}
	}
	if !found {
		t.Fatal("thinking row must be visible when support is unknown or confirmed")
	}
}
