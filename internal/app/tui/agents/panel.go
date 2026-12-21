// Package agents renders the /agents roster panel: a resolved cast table
// for the routing roles + custom agents + swarm/SDD budgets, edited in
// place via the settings field/picker machinery.
package agents

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"marshal/internal/acpclient"
	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/tui/chrome"
	"marshal/internal/app/tui/dock"
	"marshal/internal/app/tui/fuzzy"
	"marshal/internal/app/tui/glyph"
	"marshal/internal/app/tui/layout"
	"marshal/internal/app/tui/picker"
	"marshal/internal/app/tui/settings"
	"marshal/internal/app/tui/textfield"
	"marshal/internal/app/tui/theme"
	"marshal/internal/interaction"
	"marshal/internal/llm/routing"
	"marshal/internal/strutil"
)

// createAgentPromptMsg asks the panel to open the name-entry overlay for
// custom-agent creation.
type createAgentPromptMsg struct{}

// DispatchFn starts an agent run for `agentName` with `goal`. nil disables Run-now.
type DispatchFn func(agentName, goal string) tea.Cmd

// Panel is the docked /agents roster. It owns a settings.State (so it
// reuses the field/picker/persistence machinery) and a flat FieldList
// built from the resolved cast.
type Panel struct {
	state       *settings.State
	sess        acpclient.Session
	filter      textfield.Model
	list        *settings.FieldList
	dispatch    DispatchFn
	showLegend  bool               // ? toggles the glyph legend overlay
	pendingPick func(string) error // stored from a picker push, consumed by PickedMsg

	// pickerActive tracks whether a picker overlay is open.
	pickerActive bool
	pickerModel  *picker.Model

	// stack holds drilled frames (custom agent editor, swarm/SDD budgets)
	// above the roster root list.
	stack []*settings.Frame

	// deleteArmed tracks the two-press delete confirm inside a custom
	// agent's edit frame.
	deleteArmed bool

	// usage is the active provider's newest plan usage reading, when there
	// is one. A nil reading hides the footer's usage line entirely.
	usage *acpwire.ProviderUsage
	// now is the clock the footer's countdowns are drawn from. Nil means
	// time.Now, and the tests set it rather than sleeping.
	now func() time.Time

	// saveBlocked records why project config writes are currently blocked
	// (empty clears it). While it is set the panel keeps the user's edits in
	// the working config and reports the reason instead of writing a file
	// the trust decision refuses.
	saveBlocked string
}

// SetSaveBlocked records why project config writes are currently blocked, or
// clears the block with an empty reason. It mirrors
// settings.BrowserPanel.SetSaveBlocked so both surfaces obey the same trust
// decision.
func (p *Panel) SetSaveBlocked(reason string) { p.saveBlocked = reason }

// SetUsage supplies the active provider's newest plan usage reading. A nil
// value hides the footer's usage line, which is the normal case for a
// provider that reports no plan.
func (p *Panel) SetUsage(u *acpwire.ProviderUsage) { p.usage = u }

var _ dock.Panel = (*Panel)(nil)

// NewRosterPanel builds the roster panel pre-filtered by `arg` (a role
// or agent name). dispatch is used for Run-now (may be nil).
func NewRosterPanel(cfg config.Config, sess acpclient.Session, arg string, dispatch DispatchFn) *Panel {
	st := settings.NewState(cfg)
	f := textfield.New()
	f.SetVirtualCursor(true)
	f.Focus()
	f.SetValue(arg)
	f.CursorEnd()
	p := &Panel{state: st, sess: sess, filter: f, dispatch: dispatch}
	p.list = settings.NewFieldList(p.matchedFields)
	return p
}

// FilterValue returns the current filter text.
func (p *Panel) FilterValue() string { return p.filter.Value() }

// RunNow is the Run-now action for the named agent: the dispatch's command, or
// nil without a dispatch. The Run-now field's action calls it.
func (p *Panel) RunNow(agentName string) tea.Cmd {
	if p.dispatch == nil {
		return nil
	}
	return p.dispatch(agentName, "")
}

// activeList returns the list keys should go to: the top drilled frame's
// list, or the roster root.
func (p *Panel) activeList() *settings.FieldList {
	if len(p.stack) > 0 {
		return settings.FrameList(p.stack[len(p.stack)-1])
	}
	return p.list
}

// pushFrame drills into f.
func (p *Panel) pushFrame(f *settings.Frame) {
	p.stack = append(p.stack, f)
}

// matchedFields builds the flat field list for the roster.
func (p *Panel) matchedFields() []*settings.Field {
	query := strings.TrimSpace(p.filter.Value())
	cfg := settings.StateCfg(p.state)

	var fields []*settings.Field

	// Model slots section: the flat chat slots every role falls back through.
	slotHeader := settings.NewField("header.model_slots", "Model Slots", settings.KindHeader)
	fields = append(fields, slotHeader)
	fields = append(fields, p.modelSlotField("roster.models.default", "Default model",
		"every role falls back to this model · <provider>/<model>",
		func() string { return cfg.Models.Default },
		func(v string) { settings.UpdateStateCfg(p.state, func(c *config.Config) { c.Models.Default = v }) }))
	fields = append(fields, p.modelSlotField("roster.models.fast", "Fast model",
		"optional · router, title, summarizer and repo scout fall back here, then to default",
		func() string { return cfg.Models.Fast },
		func(v string) { settings.UpdateStateCfg(p.state, func(c *config.Config) { c.Models.Fast = v }) }))
	fields = append(fields, p.modelSlotField("roster.models.reviewer", "Reviewer model",
		"optional · review and audit roles fall back here, then to default",
		func() string { return cfg.Models.Reviewer },
		func(v string) { settings.UpdateStateCfg(p.state, func(c *config.Config) { c.Models.Reviewer = v }) }))

	// Custom Agents section header.
	caHeader := settings.NewField("header.custom_agents", "Custom Agents", settings.KindHeader)
	fields = append(fields, caHeader)

	caNames := sortedKeys(cfg.CustomAgents)
	for _, name := range caNames {
		ca := cfg.CustomAgents[name]
		caField := settings.NewField("roster.custom_agent."+name, name, settings.KindDrill)
		model := ca.Model
		settings.SetFieldDesc(caField, "custom agent: "+model+" · "+string(settings.FieldID(caField)))
		settings.SetFieldSummary(caField, func() string {
			if model == "" {
				return "custom agent"
			}
			return model
		})
		settings.SetFieldBuild(caField, func() *settings.Frame {
			return p.customAgentFrame(name)
		})
		fields = append(fields, caField)
	}

	// "＋ New custom agent" action row.
	newField := settings.NewField("roster.custom_agents.new", "＋ New custom agent", settings.KindAction)
	settings.SetFieldDesc(newField, "create a custom agent: name it, then pick the model it layers on")
	settings.SetFieldActLabel(newField, func() string { return "↵ create" })
	settings.SetFieldAct(newField, func() tea.Cmd {
		return func() tea.Msg { return createAgentPromptMsg{} }
	})
	fields = append(fields, newField)

	// Run budgets section header.
	budgetHeader := settings.NewField("header.run_budgets", "Run Budgets", settings.KindHeader)
	fields = append(fields, budgetHeader)

	swarmField := settings.NewField("roster.swarm_budget", "Swarm", settings.KindDrill)
	settings.SetFieldDesc(swarmField, "swarm orchestrator budget limits")
	settings.SetFieldSummary(swarmField, func() string { return "budget" })
	settings.SetFieldBuild(swarmField, func() *settings.Frame { return settings.SwarmFrame(p.state) })
	fields = append(fields, swarmField)

	sddField := settings.NewField("roster.sdd_budget", "SDD", settings.KindDrill)
	settings.SetFieldDesc(sddField, "SDD orchestrator budget limits")
	settings.SetFieldSummary(sddField, func() string { return "budget" })
	settings.SetFieldBuild(sddField, func() *settings.Frame { return settings.SDDFrame(p.state) })
	fields = append(fields, sddField)

	// Filter by query if non-empty. A section header survives only when a
	// matching row follows it: a divider over an empty section is noise, and
	// with a filter applied most sections lose every row.
	if query != "" {
		var kept []*settings.Field
		var pending *settings.Field // the header awaiting a matching row
		for _, f := range fields {
			if f.Kind == settings.KindHeader {
				pending = f
				continue
			}
			haystack := settings.FieldID(f) + " " + settings.FieldTitle(f) + " " + settings.FieldDesc(f)
			if len(fuzzy.Rank(query, []string{haystack})) == 0 {
				continue
			}
			if pending != nil {
				kept = append(kept, pending)
				pending = nil
			}
			kept = append(kept, f)
		}
		fields = kept
	}

	return fields
}

// modelSlotField builds one flat-slot picker row. The value written is a
// canonical "<provider>/<model>" reference, validated against the configured
// providers by the shared settings helper.
func (p *Panel) modelSlotField(id, title, desc string, get func() string, set func(string)) *settings.Field {
	f := settings.NewField(id, title, settings.KindPicker)
	settings.SetFieldDesc(f, desc)
	settings.SetFieldGetStr(f, get)
	settings.SetFieldDel(f, func() { set("") })
	settings.SetFieldPickOptions(f, func() []picker.Item {
		items := settings.ModelPickerItems(p.state, true)
		current := get()
		for i := range items {
			if items[i].Value == current {
				items[i].Badge = "● now"
			}
		}
		return items
	})
	settings.SetFieldPickAllowCustom(f, true)
	settings.SetFieldPickOnPick(f, func(v string) error {
		return settings.ApplyModelPick(p.state, set, v)
	})
	return f
}

// ValidateToolDenylist checks that every name in the list is one of the
// tools the session reports. A nil session, or a session whose provider is
// not built yet, knows no tools, so the first name fails as unverifiable.
func (p *Panel) ValidateToolDenylist(names []string) error {
	var tools []string
	known := false
	if p.sess != nil {
		tools, known = p.sess.Tools()
	}
	if !known {
		if len(names) == 0 {
			return nil
		}
		return fmt.Errorf("unknown tool: %q (no registry available)", names[0])
	}
	for _, name := range names {
		if !slices.Contains(tools, name) {
			return fmt.Errorf("unknown tool: %q", name)
		}
	}
	return nil
}

// customAgentFrame builds a drill frame for editing a custom agent.
func (p *Panel) customAgentFrame(name string) *settings.Frame {
	return settings.NewFrame(name, func() []*settings.Field {
		cfg := settings.StateCfg(p.state)
		ca := cfg.CustomAgents[name]

		modelField := settings.NewField("roster.ca."+name+".model", "Model", settings.KindPicker)
		settings.SetFieldDesc(modelField, "model for this custom agent · <provider>/<model>")
		settings.SetFieldGetStr(modelField, func() string {
			return cfg.CustomAgents[name].Model
		})
		settings.SetFieldPickOptions(modelField, func() []picker.Item {
			return settings.ModelPickerItems(p.state, true)
		})
		settings.SetFieldPickAllowCustom(modelField, true)
		settings.SetFieldPickOnPick(modelField, func(v string) error {
			return settings.ApplyModelPick(p.state, func(ref string) {
				settings.UpdateStateCfg(p.state, func(c *config.Config) {
					ca2 := c.CustomAgents[name]
					ca2.Model = ref
					c.CustomAgents[name] = ca2
				})
			}, v)
		})

		promptField := settings.NewField("roster.ca."+name+".system_prompt", "System prompt", settings.KindScalar)
		settings.SetFieldDesc(promptField, "custom system prompt addendum")
		settings.SetFieldGetStr(promptField, func() string { return ca.SystemPrompt })
		settings.SetFieldSetStr(promptField, func(v string) error {
			ca2 := cfg.CustomAgents[name]
			ca2.SystemPrompt = v
			cfg.CustomAgents[name] = ca2
			return nil
		})

		// Tool denylist: comma-separated list validated against the registry.
		denylistField := settings.NewField("roster.ca."+name+".tool_denylist", "Tool denylist", settings.KindScalar)
		settings.SetFieldDesc(denylistField, "comma-separated tool names to deny (validated against live registry)")
		settings.SetFieldGetStr(denylistField, func() string {
			return strings.Join(ca.ToolDenylist, ", ")
		})
		settings.SetFieldSetStr(denylistField, func(v string) error {
			var names []string
			if v != "" {
				for _, part := range strings.Split(v, ",") {
					trimmed := strings.TrimSpace(part)
					if trimmed != "" {
						names = append(names, trimmed)
					}
				}
			}
			if err := p.ValidateToolDenylist(names); err != nil {
				return err
			}
			ca2 := cfg.CustomAgents[name]
			ca2.ToolDenylist = names
			cfg.CustomAgents[name] = ca2
			return nil
		})

		// Optional interaction mode: nil inherits the parent's mode.
		modeField := settings.NewField("roster.ca."+name+".mode", "Mode", settings.KindEnum)
		settings.SetFieldDesc(modeField, "optional interaction mode; inherit uses the parent mode")
		settings.SetFieldGetStr(modeField, func() string {
			cur := settings.StateCfg(p.state).CustomAgents[name]
			if cur.Mode == nil {
				return "inherit"
			}
			return string(*cur.Mode)
		})
		settings.SetFieldOptions(modeField, func() []string { return []string{"inherit", "ask", "act"} })
		settings.SetFieldSetStr(modeField, func(v string) error {
			cfg := settings.StateCfg(p.state)
			ca2 := cfg.CustomAgents[name]
			switch v {
			case "inherit":
				ca2.Mode = nil
			case "ask":
				m := interaction.ModeAsk
				ca2.Mode = &m
				if ca2.Auto != nil && *ca2.Auto {
					off := false
					ca2.Auto = &off
				}
			case "act":
				m := interaction.ModeAct
				ca2.Mode = &m
			default:
				return fmt.Errorf("mode must be inherit, ask, or act")
			}
			cfg.CustomAgents[name] = ca2
			return nil
		})

		// Optional Auto modifier: nil inherits; explicit false is preserved.
		autoField := settings.NewField("roster.ca."+name+".auto", "Auto", settings.KindEnum)
		settings.SetFieldDesc(autoField, "optional Auto modifier; inherit uses the parent value")
		settings.SetFieldGetStr(autoField, func() string {
			cur := settings.StateCfg(p.state).CustomAgents[name]
			if cur.Auto == nil {
				return "inherit"
			}
			if *cur.Auto {
				return "on"
			}
			return "off"
		})
		settings.SetFieldOptions(autoField, func() []string { return []string{"inherit", "on", "off"} })
		settings.SetFieldSetStr(autoField, func(v string) error {
			cfg := settings.StateCfg(p.state)
			ca2 := cfg.CustomAgents[name]
			switch v {
			case "inherit":
				ca2.Auto = nil
			case "on":
				on := true
				ca2.Auto = &on
				if ca2.Mode == nil {
					m := interaction.ModeAct
					ca2.Mode = &m
				}
			case "off":
				off := false
				ca2.Auto = &off
			default:
				return fmt.Errorf("auto must be inherit, on, or off")
			}
			cfg.CustomAgents[name] = ca2
			return nil
		})

		iterField := settings.NewField("roster.ca."+name+".max_iterations", "Max iterations", settings.KindScalar)
		settings.SetFieldDesc(iterField, "max tool iterations (0 = inherit)")
		settings.SetFieldGetStr(iterField, func() string {
			if ca.MaxIterations == 0 {
				return "0 (inherit)"
			}
			return fmt.Sprintf("%d", ca.MaxIterations)
		})
		settings.SetFieldSetStr(iterField, func(v string) error {
			n := 0
			if _, err := fmt.Sscanf(v, "%d", &n); err != nil {
				return fmt.Errorf("must be a number")
			}
			ca2 := cfg.CustomAgents[name]
			ca2.MaxIterations = n
			cfg.CustomAgents[name] = ca2
			return nil
		})

		// Context budget: max_repo_context_tokens.
		ctxField := settings.NewField("roster.ca."+name+".context", "Context (max repo tokens)", settings.KindScalar)
		settings.SetFieldDesc(ctxField, "max repo context tokens (0 = inherit from role)")
		settings.SetFieldGetStr(ctxField, func() string {
			if ca.Context.MaxRepoContextTokens == 0 {
				return "0 (inherit)"
			}
			return strconv.Itoa(ca.Context.MaxRepoContextTokens)
		})
		settings.SetFieldSetStr(ctxField, func(v string) error {
			n := 0
			if _, err := fmt.Sscanf(v, "%d", &n); err != nil {
				return fmt.Errorf("must be a number")
			}
			ca2 := cfg.CustomAgents[name]
			ca2.Context.MaxRepoContextTokens = n
			cfg.CustomAgents[name] = ca2
			return nil
		})

		// Run-now action: asks the live model to run the custom agent, which
		// owns starting the run and showing it.
		runField := settings.NewField("roster.ca."+name+".run", "Run now", settings.KindAction)
		settings.SetFieldDesc(runField, "run this custom agent")
		settings.SetFieldAct(runField, func() tea.Cmd {
			return p.RunNow(name)
		})

		fields := []*settings.Field{
			modelField,
			promptField,
			denylistField,
			modeField,
			autoField,
			iterField,
			ctxField,
			runField,
		}

		delField := settings.NewField("roster.ca."+name+".delete", "Delete this agent", settings.KindAction)
		settings.SetFieldDesc(delField, "remove the custom agent — first press arms, second confirms")
		settings.SetFieldActLabel(delField, func() string {
			if p.deleteArmed {
				return "↵ confirm delete"
			}
			return "↵ delete"
		})
		settings.SetFieldDisarm(delField, func() { p.deleteArmed = false })
		settings.SetFieldAct(delField, func() tea.Cmd {
			if !p.deleteArmed {
				p.deleteArmed = true
				return nil
			}
			p.deleteArmed = false
			cfg := settings.StateCfg(p.state)
			delete(cfg.CustomAgents, name)
			p.stack = p.stack[:0] // the frame being viewed no longer exists
			settings.FieldListRefresh(p.list)
			return p.persistNow()
		})
		fields = append(fields, delField)

		return fields
	})
}

// createCustomAgent validates the name, writes the agent (layering on no
// preset yet — the freshly opened edit frame's Preset picker is the next
// gesture), and drills into the new agent's edit frame. Persistence is
// handled by the caller's picker-commit path (PickedMsg → persistNow).
func (p *Panel) createCustomAgent(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("name cannot be empty")
	}
	cfg := settings.StateCfg(p.state)
	if _, exists := cfg.CustomAgents[name]; exists {
		return fmt.Errorf("a custom agent named %q already exists", name)
	}
	// Write through the state: StateCfg returns a copy, so assigning into a
	// nil map on it faults (or, once allocated, leaves the state untouched).
	settings.SetStateCustomAgent(p.state, name, routing.CustomAgent{Name: name})
	p.pushFrame(p.customAgentFrame(name))
	return nil
}

// Update handles messages for the roster panel.
func (p *Panel) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case createAgentPromptMsg:
		p.pendingPick = func(name string) error {
			return p.createCustomAgent(name)
		}
		p.pickerModel = picker.New("New custom agent", "type a name · ↵ confirm · esc cancel", nil)
		p.pickerModel.SetAllowCustom(true)
		p.pickerActive = true
		return nil
	case picker.PickedMsg:
		if p.pendingPick != nil {
			if err := p.pendingPick(msg.Value); err != nil {
				// Validation rejected the value — keep the picker open so the
				// user can fix their input. The error text is rendered by the
				// picker overlay (clears on the next keypress) and no persist
				// has happened, so nothing to roll back.
				if p.pickerModel != nil {
					p.pickerModel.SetError(err.Error())
				}
				return nil
			}
			p.pendingPick = nil
		}
		p.pickerActive = false
		p.pickerModel = nil
		// A successful picker commit is a commit gesture — persist immediately.
		return p.persistNow()
	case picker.CancelledMsg:
		p.pendingPick = nil
		p.pickerActive = false
		p.pickerModel = nil
		return nil
	case tea.KeyPressMsg:
		// When a picker overlay is active, forward all key events to it.
		if p.pickerActive && p.pickerModel != nil {
			return p.pickerModel.Update(msg)
		}
		// An active field edit, enum picker or collection-add prompt owns the
		// keyboard: Escape cancels just that edit instead of leaving the frame,
		// and "?" is typed into the field instead of toggling the legend
		// underneath it. No setter runs on a cancellation, so a cancelled edit
		// never commits or persists.
		if p.activeList().Editing() {
			return p.maybePersist(settings.FieldListUpdate(p.activeList(), msg))
		}
		switch msg.String() {
		case "esc":
			if len(p.stack) > 0 {
				p.deleteArmed = false
				p.stack = p.stack[:len(p.stack)-1]
				settings.FieldListRefresh(p.activeList())
				return nil
			}
			return func() tea.Msg { return settings.BrowserClosedMsg{} }
		case "?":
			p.showLegend = !p.showLegend
			return nil
		case "up", "down":
			cmd := settings.FieldListUpdate(p.activeList(), msg)
			return p.maybePersist(cmd)
		case "enter":
			l := p.activeList()
			cmd := settings.FieldListUpdate(l, msg)
			if f := settings.FieldListTakePushRequest(l); f != nil {
				p.pushFrame(f)
			}
			if pr := settings.FieldListTakePushPicker(l); pr != nil {
				p.pendingPick = pr.OnPick
				p.pickerModel = picker.New(pr.Title, pr.Footer, pr.Items)
				if pr.AllowCustom {
					p.pickerModel.SetAllowCustom(true)
				}
				p.pickerActive = true
			}
			return p.maybePersist(cmd)
		default:
			l := p.activeList()
			// While drilled (or mid-edit), non-nav keys belong to the frame
			// list — scalar edits, enum cycles, action keys. At the roster
			// root they type into the filter as before.
			if len(p.stack) > 0 || l.Editing() {
				cmd := settings.FieldListUpdate(l, msg)
				return p.maybePersist(cmd)
			}
			var cmd tea.Cmd
			p.filter, cmd = p.filter.Update(msg)
			settings.FieldListRefresh(p.list)
			return cmd
		}
	case tea.PasteMsg:
		// Paste follows focus: the picker overlay first (it filters its own
		// choices), then the drilled frame or the field being edited, and only
		// then the roster filter. The same input never reaches two of them.
		if p.pickerActive && p.pickerModel != nil {
			return p.pickerModel.Update(msg)
		}
		l := p.activeList()
		if len(p.stack) > 0 || l.Editing() {
			return p.maybePersist(settings.FieldListUpdate(l, msg))
		}
		var cmd tea.Cmd
		p.filter, cmd = p.filter.Update(msg)
		settings.FieldListRefresh(p.list)
		return cmd
	default:
		cmd := settings.FieldListUpdate(p.list, msg)
		return p.maybePersist(cmd)
	}
}

// persistNow saves the working config to disk and emits a ChangedMsg
// unconditionally. Used for picker commits and other explicit gestures.
//
// A blocked project config never reaches the writer: the edit stays in the
// working config, the list carries the reason, and the change is reported as
// blocked so the model can show the same explanation the browser does.
func (p *Panel) persistNow() tea.Cmd {
	cfg := settings.StateCfg(p.state)
	sess := p.sess
	blocked := p.saveBlocked
	if blocked != "" {
		p.activeList().ErrMsg = blocked
		return func() tea.Msg {
			return settings.ChangedMsg{Cfg: cfg, BlockedReason: blocked}
		}
	}
	return func() tea.Msg {
		if sess == nil {
			return settings.ChangedMsg{Cfg: cfg, Receipts: nil}
		}
		saveErr := sess.SaveProjectConfig(context.Background(), cfg)
		return settings.ChangedMsg{Cfg: cfg, Receipts: nil, SaveErr: saveErr}
	}
}

// maybePersist wraps cmd with a persistence check: if the field list committed
// a change, save the config to disk and emit a ChangedMsg so the model can
// apply and reload it.
func (p *Panel) maybePersist(inner tea.Cmd) tea.Cmd {
	if !settings.FieldListCommitted(p.activeList()) {
		return inner
	}
	changed := p.persistNow()
	if inner == nil {
		return changed
	}
	return tea.Batch(inner, changed)
}

// Sizing declares the full-frame budget: the transcript hides while this
// panel is open.
func (p *Panel) Sizing() dock.Sizing { return dock.FullFrame }

// View renders the roster panel.
func (p *Panel) View(width, maxHeight int) string {
	if maxHeight < 2 {
		return ""
	}

	// When a picker overlay is active, render it instead of the roster.
	if p.pickerActive && p.pickerModel != nil {
		return p.pickerModel.View(width, maxHeight)
	}

	panelWidth := layout.PanelWidth(width)
	innerWidth := panelWidth - 3

	twoCol := layout.TwoColumn(innerWidth)
	listWidth := innerWidth
	if twoCol {
		listWidth, _ = layout.SplitPanes(innerWidth)
	}

	title := "Agents"
	l := p.list
	if len(p.stack) > 0 {
		l = p.activeList()
		parts := []string{"Agents"}
		for _, f := range p.stack {
			parts = append(parts, settings.FrameTitle(f))
		}
		title = strings.Join(parts, " › ")
	}
	settings.FieldListSetSize(l, listWidth, max(maxHeight-4, 1))
	settings.FieldListSetDescSuppressed(l, twoCol)
	// Group dividers only in the single-column layout: in two columns the rule
	// would erase the detail pane's text on its row.
	settings.FieldListSetGroupDividers(l, !twoCol)
	body := ""
	if len(p.stack) == 0 {
		body = "/ " + p.filter.View() + "\n"
		if p.showLegend {
			legend := glyph.Brand + " model slot  " + glyph.CustomAgent + " custom agent  ↩ falls back  ⚠ unresolved  ←/→ drill"
			body += lipgloss.NewStyle().Foreground(theme.Current().FGMuted).Render(legend) + "\n"
		}
	} else {
		// Drilled-in frames carry no KindHeader rows of their own — their
		// fields are pickers and scalars — so without this the rows sit
		// directly under the breadcrumb with nothing between them. The
		// panel title above is the full path ("Agents › my-agent"); this
		// names just the active frame.
		//
		// listWidth, not innerWidth: the rule must stop where the list
		// stops rather than running under the two-column detail pane.
		body = chrome.Header(settings.FrameTitle(p.stack[len(p.stack)-1]), "", listWidth) + "\n"
	}
	listView := settings.FieldListView(l)
	if twoCol {
		_, detailWidth := layout.SplitPanes(innerWidth)
		detail := lipgloss.NewStyle().Width(detailWidth).Foreground(theme.Current().FGMuted).
			Render(settings.FieldListCursorDesc(l))
		listView = lipgloss.JoinHorizontal(lipgloss.Top, listView, "  ", detail)
	}
	body += listView
	footer := fmt.Sprintf("%d entries", len(settings.FieldListRows(l)))
	if line := usageLine(p.usage, p.clock()); line != "" {
		footer += " · " + line
	}

	content := body
	panelHeight := min(lipgloss.Height(content)+2, maxHeight)

	var hints string
	if len(p.stack) > 0 {
		hints = "↑↓ select · ↵ edit · Esc back"
	} else {
		hints = "↑↓ select · ↵ open · ? legend · Esc close"
	}
	return chrome.Frame{
		Title:   title,
		Hints:   hints,
		Footer:  footer,
		Closed:  true,
		Focused: true,
	}.Render(content, panelWidth+2, panelHeight, theme.Current())
}

// clock is the panel's clock: the tests' when they set one, time.Now
// otherwise.
func (p *Panel) clock() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

// usageLine renders every window of the active provider's reading for the
// roster footer: "5 hours 61% (4h7m) · week 74% (3d 4h) · month 61% · plus".
// The footer is the one place every window is shown — the status line
// carries the shortest window alone. A reading with no window is "".
func usageLine(u *acpwire.ProviderUsage, now time.Time) string {
	if u == nil || len(u.Windows) == 0 {
		return ""
	}
	parts := make([]string, 0, len(u.Windows))
	for _, w := range u.Windows {
		parts = append(parts, windowLine(w, now))
	}
	line := "⚡ " + strings.Join(parts, " · ")
	if u.Plan != "" {
		line += " " + u.Plan
	}
	return line
}

// windowLine renders one window: "5 hours 61% (4h7m)", with " limited"
// after the percent when the window reported its limit used up, and no
// parenthesised time when it reported no reset.
func windowLine(w acpwire.UsageWindow, now time.Time) string {
	line := fmt.Sprintf("%s %d%%", w.Label, int(math.Round(w.Used*100)))
	if w.Limited != nil && *w.Limited {
		line += " limited"
	}
	if w.ResetAt != "" {
		if reset, err := time.Parse(time.RFC3339, w.ResetAt); err == nil && !reset.IsZero() {
			if left := reset.Sub(now); left > 0 {
				line += " (" + strutil.CompactDuration(left) + ")"
			}
		}
	}
	return line
}

func sortedKeys[T any](m map[string]T) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
