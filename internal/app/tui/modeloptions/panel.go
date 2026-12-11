package modeloptions

import (
	"fmt"
	"strconv"

	tea "charm.land/bubbletea/v2"

	"marshal/internal/app/config"
	"marshal/internal/app/tui/chrome"
	"marshal/internal/app/tui/dock"
	"marshal/internal/app/tui/layout"
	"marshal/internal/app/tui/listpanel"
	"marshal/internal/app/tui/theme"
	"marshal/internal/llm/routing"
	"marshal/internal/llm/schema"
)

// ChangedMsg is emitted when the panel commits a new value. The included
// Config is a copy of the original with the active model's override mutated;
// the receiver decides whether to persist and reload it.
type ChangedMsg struct {
	Config config.Config
	// ModelKey is the canonical "<provider>/<model>" the edit belongs to.
	ModelKey string
	FieldID  string
	OldValue string
	NewValue string
}

// ClosedMsg is emitted when the user closes the panel at its root.
type ClosedMsg struct{}

// descriptor describes a single editable row in the panel. Exactly one
// kind-group of get/set closures is set: int (context/max-output), enum
// (tool calling, vision, thinking, verification gate), or scalar (temperature).
type descriptor struct {
	id          string
	title       string
	description string

	// int kind
	getInt func(routing.ModelOverride) int
	setInt func(*routing.ModelOverride, int)

	// enum kind
	enumOpts []string
	getStr   func(routing.ModelOverride) string
	setStr   func(*routing.ModelOverride, string)

	// scalar kind: a free-form numeric value (temperature). The setter
	// validates and applies; an error leaves the override untouched.
	getScalar func(routing.ModelOverride) string
	setScalar func(*routing.ModelOverride, string) error
}

// Panel is a focused, docked editor for one model's sparse override:
// [models.overrides."<provider>/<model>"]. It owns a private copy of the
// config and emits ChangedMsg with a fresh candidate copy whenever a value
// commits. An override that returns to its zero value is pruned from the
// candidate, so editing every row back to "automatic" leaves no entry behind.
type Panel struct {
	cfg      config.Config
	modelKey string
	fields   *listpanel.FieldList

	reasoningSupported    bool
	changed               bool
	thinkingOptions       *schema.ThinkingOptions
	optionsRefreshPending bool
}

var _ dock.Panel = (*Panel)(nil)

// New creates a model-options panel for the canonical "<provider>/<model>"
// key in the provided config. Changes mutate an internal copy of cfg; callers
// receive a fresh copy in ChangedMsg.Config. reasoningSupported controls
// whether the "Thinking effort" row appears. Options are resolved by the
// provider layer; unknown controls offer provider default and retain any
// saved value.
func New(cfg config.Config, modelKey string, reasoningSupported bool, options ...*schema.ThinkingOptions) *Panel {
	cfg = cloneConfig(cfg)
	p := &Panel{
		cfg:                cfg,
		modelKey:           modelKey,
		reasoningSupported: reasoningSupported,
	}
	if len(options) > 0 {
		p.thinkingOptions = options[0]
	}
	p.fields = listpanel.NewFieldList(p.buildFields)
	return p
}

// override returns the edited model's current override, zero when absent.
func (p *Panel) override() routing.ModelOverride {
	return p.cfg.Models.Overrides[p.modelKey]
}

// editOverride applies change to a copy of the override and stores it back,
// pruning the entry when nothing is left set. An error from change leaves the
// config untouched.
func (p *Panel) editOverride(change func(*routing.ModelOverride) error) error {
	ov := p.override()
	if err := change(&ov); err != nil {
		return err
	}
	if p.cfg.Models.Overrides == nil {
		p.cfg.Models.Overrides = map[string]routing.ModelOverride{}
	}
	if ov.IsZero() {
		delete(p.cfg.Models.Overrides, p.modelKey)
	} else {
		p.cfg.Models.Overrides[p.modelKey] = ov
	}
	p.changed = true
	return nil
}

func (p *Panel) buildFields() []*listpanel.Field {
	ds := p.descriptors()
	fields := make([]*listpanel.Field, len(ds))
	for i, d := range ds {
		d := d
		switch {
		case d.setInt != nil:
			fields[i] = listpanel.ScalarField(d.id, d.title,
				func() string { return strconv.Itoa(d.getInt(p.override())) },
				func(s string) error {
					v, err := strconv.Atoi(s)
					if err != nil {
						return fmt.Errorf("must be a number")
					}
					if v < 0 {
						return fmt.Errorf("must be 0 or positive")
					}
					return p.editOverride(func(ov *routing.ModelOverride) error {
						d.setInt(ov, v)
						return nil
					})
				},
			)
			fields[i].Desc = d.description
			fields[i].Display = func() (string, string) {
				v := d.getInt(p.override())
				if v == 0 {
					return "automatic", ""
				}
				return strconv.Itoa(v), ""
			}
		case d.setScalar != nil:
			fields[i] = listpanel.ScalarField(d.id, d.title,
				func() string { return d.getScalar(p.override()) },
				func(s string) error {
					return p.editOverride(func(ov *routing.ModelOverride) error {
						return d.setScalar(ov, s)
					})
				},
			)
			fields[i].Desc = d.description
			fields[i].Display = func() (string, string) {
				v := d.getScalar(p.override())
				if v == "" {
					return "automatic", ""
				}
				return v, ""
			}
		case d.setStr != nil:
			fields[i] = listpanel.EnumField(d.id, d.title, d.enumOpts,
				func() string { return d.getStr(p.override()) },
				func(v string) {
					_ = p.editOverride(func(ov *routing.ModelOverride) error {
						d.setStr(ov, v)
						return nil
					})
				},
			)
			fields[i].Desc = d.description
		}
	}
	return fields
}

func (p *Panel) descriptors() []descriptor {
	ds := []descriptor{
		{
			id:          "context_window",
			title:       "Context window",
			description: "Maximum context size in tokens; 0 uses automatic resolution.",
			getInt:      func(m routing.ModelOverride) int { return m.ContextWindow },
			setInt:      func(m *routing.ModelOverride, v int) { m.ContextWindow = v },
		},
		{
			id:          "max_output_tokens",
			title:       "Max output tokens",
			description: "Maximum output tokens per turn; 0 uses automatic resolution.",
			getInt:      func(m routing.ModelOverride) int { return m.MaxOutputTokens },
			setInt:      func(m *routing.ModelOverride, v int) { m.MaxOutputTokens = v },
		},
		{
			id:          "tool_calling",
			title:       "Tool calling",
			description: "How this model pair handles tool calls.",
			enumOpts:    []string{"default", "native", "simulated", "none"},
			getStr:      func(m routing.ModelOverride) string { return orDefault(m.ToolCalling) },
			setStr:      func(m *routing.ModelOverride, v string) { m.ToolCalling = clearDefault(v) },
		},
		{
			id:          "vision",
			title:       "Vision",
			description: "Whether this model pair accepts images.",
			enumOpts:    []string{"default", routing.VisionOn, routing.VisionOff},
			getStr:      func(m routing.ModelOverride) string { return orDefault(m.Vision) },
			setStr:      func(m *routing.ModelOverride, v string) { m.Vision = clearDefault(v) },
		},
		{
			id:          "temperature",
			title:       "Temperature",
			description: "Sampling temperature; automatic keeps the provider or preset figure.",
			getScalar: func(m routing.ModelOverride) string {
				if m.Temperature == nil {
					return ""
				}
				return strconv.FormatFloat(*m.Temperature, 'g', -1, 64)
			},
			setScalar: func(m *routing.ModelOverride, s string) error {
				if s == "" || s == "default" {
					m.Temperature = nil
					return nil
				}
				v, err := strconv.ParseFloat(s, 64)
				if err != nil {
					return fmt.Errorf("must be a number")
				}
				if v < 0 {
					return fmt.Errorf("must be 0 or positive")
				}
				m.Temperature = &v
				return nil
			},
		},
		{
			id:          "verification_gate",
			title:       "Verification gate",
			description: "Override the global verification gate for this model pair.",
			enumOpts:    []string{"default", "on", "off"},
			getStr: func(m routing.ModelOverride) string {
				if m.VerificationGate == nil {
					return "default"
				}
				if *m.VerificationGate {
					return "on"
				}
				return "off"
			},
			setStr: func(m *routing.ModelOverride, v string) {
				switch v {
				case "on":
					on := true
					m.VerificationGate = &on
				case "off":
					off := false
					m.VerificationGate = &off
				default:
					m.VerificationGate = nil
				}
			},
		},
	}
	if p.reasoningSupported {
		opts := []string{"default"}
		description := "Supported thinking controls are unknown; provider default sends no override."
		if p.thinkingOptions != nil {
			opts = append(opts, p.thinkingOptions.Levels...)
			description = "Model-specific thinking control; default uses the provider default."
			if p.thinkingOptions.Default != "" {
				description += " Reported default: " + p.thinkingOptions.Default + "."
			}
		}
		current := p.override().Thinking
		found := current == "" || current == "default"
		for _, option := range opts {
			found = found || option == current
		}
		if !found {
			opts = append(opts, current)
			description += " Saved value is unverified for this model."
		}
		ds = append(ds, descriptor{
			id:          "thinking",
			title:       "Thinking effort",
			description: description,
			enumOpts:    opts,
			getStr: func(m routing.ModelOverride) string {
				if m.Thinking == "" {
					return "default"
				}
				return m.Thinking
			},
			setStr: func(m *routing.ModelOverride, v string) {
				if v == "default" {
					v = ""
				}
				m.Thinking = v
			},
		})
	}
	return ds
}

// orDefault renders an unset string override as the "default" enum row.
func orDefault(v string) string {
	if v == "" {
		return "default"
	}
	return v
}

// clearDefault maps the "default" enum row back to an unset override.
func clearDefault(v string) string {
	if v == "default" {
		return ""
	}
	return v
}

// Config returns the panel's current working config copy.
func (p *Panel) Config() config.Config { return cloneConfig(p.cfg) }

// ModelKey returns the edited canonical "<provider>/<model>" key.
func (p *Panel) ModelKey() string { return p.modelKey }

// Update handles keypresses and forwards them to the field list.
func (p *Panel) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		if msg.Code == tea.KeyEscape && !p.fields.Editing() {
			return func() tea.Msg { return ClosedMsg{} }
		}
	case tea.PasteMsg:
		// FieldList handles paste-to-open only when the active row is
		// editable, so forward unconditionally.
	}

	// Committed describes one Update call, not a transition between calls.
	// Consecutive enum cycles and toggles must each emit their own save.
	oldOverride := p.override()
	cmd := p.fields.Update(msg)
	defer func() {
		if p.optionsRefreshPending && !p.fields.Editing() {
			p.rebuildFields()
			p.optionsRefreshPending = false
		}
	}()
	if p.fields.Committed() && p.changed {
		p.changed = false
		row := p.fields.CursorRow()
		if row != nil {
			newOverride := p.override()
			ds := p.descriptors()
			for _, d := range ds {
				if d.id == row.ID {
					oldVal := d.valueString(oldOverride)
					newVal := d.valueString(newOverride)
					return tea.Batch(cmd, func() tea.Msg {
						return ChangedMsg{
							Config:   cloneConfig(p.cfg),
							ModelKey: p.modelKey,
							FieldID:  d.id,
							OldValue: oldVal,
							NewValue: newVal,
						}
					})
				}
			}
		}
	}
	return cmd
}

// valueString renders a descriptor's current value as a display string for
// the ChangedMsg receipt.
func (d descriptor) valueString(ov routing.ModelOverride) string {
	switch {
	case d.setInt != nil:
		v := d.getInt(ov)
		if v == 0 {
			return "automatic"
		}
		return strconv.Itoa(v)
	case d.setScalar != nil:
		v := d.getScalar(ov)
		if v == "" {
			return "automatic"
		}
		return v
	case d.setStr != nil:
		return d.getStr(ov)
	}
	return ""
}

// View renders the panel inside the dock's dimensions.
func (p *Panel) View(width, maxHeight int) string {
	pw := layout.PanelWidth(width)
	p.fields.SetSize(pw-3, max(maxHeight-2, 1))
	th := theme.Current()
	title := fmt.Sprintf("Options: %s", p.modelKey)
	return chrome.PanelWithHints(title, "↵ edit · Esc close", p.fields.View(), pw, maxHeight, true, th)
}

// Sizing reports that the panel wants a docked portion of the frame.
func (p *Panel) Sizing() dock.Sizing { return dock.Docked }

func cloneConfig(cfg config.Config) config.Config {
	if cfg.Models.Overrides == nil {
		cfg.Models.Overrides = map[string]routing.ModelOverride{}
		return cfg
	}
	overrides := make(map[string]routing.ModelOverride, len(cfg.Models.Overrides))
	for k, v := range cfg.Models.Overrides {
		overrides[k] = v
	}
	cfg.Models.Overrides = overrides
	return cfg
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// SetThinkingOptions updates asynchronously discovered controls without losing
// unsaved configuration or interrupting a field edit.
func (p *Panel) SetThinkingOptions(options *schema.ThinkingOptions) {
	p.thinkingOptions = options
	p.reasoningSupported = options == nil || len(options.Levels) > 0 || p.override().Thinking != ""
	p.optionsRefreshPending = true
	if !p.fields.Editing() {
		p.rebuildFields()
		p.optionsRefreshPending = false
	}
}

func (p *Panel) rebuildFields() {
	cursor := p.fields.Cursor()
	p.fields = listpanel.NewFieldList(p.buildFields)
	p.fields.SetCursor(cursor)
}
