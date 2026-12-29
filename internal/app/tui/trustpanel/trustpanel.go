// Package trustpanel asks the folder-trust question inside the TUI. It is
// modal: the dock routes all key input to it while it is open. Declining
// closes the panel and the session proceeds with the phase-1 config;
// trusting quits the program so the app can reinitialise with the project
// config in force. Trusting quits only when the prompt was not in place: an
// in-place panel (a daemon session, P4 D8) sends its choice to the model,
// which makes the call and lets the running program carry on.
package trustpanel

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"marshal/internal/acpwire"
	"marshal/internal/app/tui/chrome"
	"marshal/internal/app/tui/dock"
	"marshal/internal/app/tui/theme"
)

// ClosedMsg asks the host to close the panel (decline path).
type ClosedMsg struct{}

// DecidedMsg asks the host to send the decision the user chose and close the
// panel. Only an in-place panel sends it. Answer carries the same decision
// together with the explicit hook selections shown on the screen.
type DecidedMsg struct {
	Dir      string
	Decision acpwire.TrustDecision
	Answer   acpwire.TrustDecideParams
}

var decisions = []acpwire.TrustDecision{
	acpwire.TrustPermanent,
	acpwire.TrustSession,
	acpwire.TrustDecline,
}

var labels = []string{
	"Trust permanently (saved for this path)",
	"Trust this session only",
	"Don't trust (user + default config only)",
}

// Focus areas inside the panel.
const (
	focusChoices = iota
	focusMaster
	focusDetails
	focusHooks
)

// Panel is the modal trust question.
type Panel struct {
	workingDir string
	// decide is called synchronously with the complete answer. Nil means an
	// in-place panel that reports DecidedMsg instead.
	decide  func(acpwire.TrustDecideParams)
	cursor  int
	inPlace bool

	// hooks are the project's executable hooks awaiting review on this screen.
	hooks        []acpwire.HookInfo
	hookEnabled  bool
	selected     []bool
	detailsOpen  bool
	detailScroll int

	focus      int
	hookCursor int
}

var _ dock.Panel = (*Panel)(nil)

// New builds the panel with no executable hooks to review. decide is invoked
// synchronously on every terminal choice (keys 1-3, Enter, or Esc) before the
// returned command runs.
func New(workingDir string, decide func(acpwire.TrustDecision)) *Panel {
	return NewWithHooks(acpwire.TrustPromptResult{Dir: workingDir}, func(p acpwire.TrustDecideParams) {
		if decide != nil {
			decide(p.Decision)
		}
	})
}

// NewInPlace builds the panel for a prompt the agent applies in place: a
// choice calls nothing and sends DecidedMsg, so the program keeps running.
func NewInPlace(workingDir string) *Panel {
	return NewWithHooks(acpwire.TrustPromptResult{Dir: workingDir}, nil)
}

// NewWithHooks builds the panel over the trust prompt, including the project's
// executable hooks. A non-nil decide callback receives one immutable answer;
// a nil callback builds an in-place panel that reports the same answer through
// DecidedMsg.
func NewWithHooks(prompt acpwire.TrustPromptResult, decide func(acpwire.TrustDecideParams)) *Panel {
	p := &Panel{
		workingDir: prompt.Dir,
		decide:     decide,
		inPlace:    decide == nil,
	}
	for _, h := range prompt.Hooks {
		if h.Source == "builtin" {
			continue
		}
		// An unavailable discovery answer has no command to approve; keep it
		// out of the selection list when it names no hook.
		if h.ID == "" && h.Fingerprint == "" && h.State != "unavailable" {
			continue
		}
		p.hooks = append(p.hooks, h)
	}
	p.selected = make([]bool, len(p.hooks))
	return p
}

// selectable reports whether a displayed hook can carry a fingerprint-bound
// selection.
func (p *Panel) selectable(i int) bool {
	if i < 0 || i >= len(p.hooks) {
		return false
	}
	h := p.hooks[i]
	return h.Source != "" && h.ID != "" && h.Fingerprint != ""
}

func (p *Panel) hasCommands() bool {
	for i := range p.hooks {
		if p.selectable(i) {
			return true
		}
	}
	return false
}

// selectionsFor builds the immutable selection list for decision. A declining
// answer carries none; a trusting answer carries every displayed fingerprint,
// approved for selected hooks and declined for the rest, so a permanent
// decline survives a restart.
func (p *Panel) selectionsFor(d acpwire.TrustDecision) []acpwire.HookSelection {
	if d == acpwire.TrustDecline || len(p.hooks) == 0 {
		return nil
	}
	out := make([]acpwire.HookSelection, 0, len(p.hooks))
	for i, h := range p.hooks {
		if !p.selectable(i) {
			continue
		}
		decision := "decline"
		if p.hookEnabled && p.selected[i] {
			decision = "approve"
		}
		out = append(out, acpwire.HookSelection{
			Source:      h.Source,
			ID:          h.ID,
			Fingerprint: h.Fingerprint,
			Decision:    decision,
		})
	}
	return out
}

// Update handles the choice keys. All other input is swallowed.
func (p *Panel) Update(msg tea.Msg) tea.Cmd {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return nil
	}
	choose := func(d acpwire.TrustDecision) tea.Cmd {
		// Snapshot the complete answer once: the same bytes go to the callback
		// or to the model, and later input cannot change them.
		answer := acpwire.TrustDecideParams{
			Dir:            p.workingDir,
			Decision:       d,
			HookSelections: p.selectionsFor(d),
		}
		if p.inPlace {
			// The model makes the call off the Update goroutine: a config
			// reload over the relay can take seconds (P4 D8, decision 7).
			msg := DecidedMsg{Dir: p.workingDir, Decision: d, Answer: answer}
			return func() tea.Msg { return msg }
		}
		if p.decide != nil {
			p.decide(answer)
		}
		if d == acpwire.TrustDecline {
			return func() tea.Msg { return ClosedMsg{} }
		}
		return tea.Quit
	}

	key := k.String()
	// Numeric and Esc outcomes stay available from every focus area.
	switch key {
	case "1":
		return choose(acpwire.TrustPermanent)
	case "2":
		return choose(acpwire.TrustSession)
	case "3", "esc":
		return choose(acpwire.TrustDecline)
	}

	if len(p.hooks) == 0 {
		return p.updateChoices(key, choose)
	}

	switch key {
	case "tab":
		p.advanceFocus(1)
		return nil
	case "shift+tab":
		p.advanceFocus(-1)
		return nil
	}
	switch p.focus {
	case focusMaster:
		switch key {
		case " ", "space":
			p.hookEnabled = !p.hookEnabled
			for i := range p.selected {
				p.selected[i] = p.hookEnabled && p.selectable(i)
			}
		case "enter":
			p.detailsOpen = !p.detailsOpen
		case "down", "j":
			p.scrollDetails(1)
		case "up", "k":
			p.scrollDetails(-1)
		}
	case focusDetails:
		switch key {
		case " ", "space", "enter":
			p.detailsOpen = !p.detailsOpen
			if !p.detailsOpen {
				p.focus = focusMaster
			}
		case "down", "j":
			p.scrollDetails(1)
		case "up", "k":
			p.scrollDetails(-1)
		}
	case focusHooks:
		switch key {
		case "up", "k":
			if p.hookCursor > 0 {
				p.hookCursor--
			}
		case "down", "j":
			if p.hookCursor < len(p.hooks)-1 {
				p.hookCursor++
			}
		case " ", "space", "enter":
			if p.hookCursor >= 0 && p.hookCursor < len(p.hooks) && p.selectable(p.hookCursor) {
				if !p.hookEnabled {
					p.hookEnabled = true
				}
				p.selected[p.hookCursor] = !p.selected[p.hookCursor]
			}
		}
	default:
		return p.updateChoices(key, choose)
	}
	return nil
}

func (p *Panel) updateChoices(key string, choose func(acpwire.TrustDecision) tea.Cmd) tea.Cmd {
	switch key {
	case "up", "k":
		if p.cursor > 0 {
			p.cursor--
		}
	case "down", "j":
		if p.cursor < len(decisions)-1 {
			p.cursor++
		}
	case "enter":
		return choose(decisions[p.cursor])
	}
	return nil
}

func (p *Panel) scrollDetails(delta int) {
	rows := len(p.hooks) * 3
	if rows < 1 {
		rows = 1
	}
	p.detailScroll += delta
	if p.detailScroll < 0 {
		p.detailScroll = 0
	}
	if p.detailScroll > rows-1 {
		p.detailScroll = rows - 1
	}
}

func (p *Panel) advanceFocus(delta int) {
	order := []int{focusChoices, focusMaster, focusDetails}
	if p.detailsOpen {
		order = append(order, focusHooks)
	}
	idx := 0
	for i, f := range order {
		if f == p.focus {
			idx = i
			break
		}
	}
	idx = (idx + delta + len(order)) % len(order)
	p.focus = order[idx]
	if p.focus == focusHooks && p.hookCursor >= len(p.hooks) {
		p.hookCursor = 0
	}
}

// Sizing keeps the prompt docked under the default height cap.
func (p *Panel) Sizing() dock.Sizing { return dock.Docked }

// View renders the question.
func (p *Panel) View(width, maxHeight int) string {
	if maxHeight < 3 {
		return ""
	}
	pw := min(max(width-2, 30), width)
	th := theme.Current()
	if len(p.hooks) == 0 {
		// Old view unchanged for projects without executable hooks.
		var b strings.Builder
		fmt.Fprintf(&b, "This project (%s) has a .marshal/config.toml.\n", p.workingDir)
		b.WriteString("It can change policy rules, commands, and model selection.\n\n")
		for i, label := range labels {
			marker := "  "
			style := lipgloss.NewStyle().Foreground(th.FGDefault)
			if i == p.cursor {
				marker = "▸ "
				style = style.Bold(true)
			}
			fmt.Fprintf(&b, "%s%s\n", marker, style.Render(fmt.Sprintf("%d) %s", i+1, label)))
		}
		return chrome.PanelWithHints("Trust this project?", "↑↓ choose · ↵ confirm · esc decline",
			strings.TrimRight(b.String(), "\n"), pw, min(lipgloss.Height(b.String())+1, maxHeight), true, th)
	}

	var b strings.Builder
	// Header names the count and each command briefly.
	var names []string
	for _, h := range p.hooks {
		label := h.ID
		if label == "" {
			label = "unavailable"
		}
		if h.Definition.Event != "" {
			label += " (" + shortEvent(h.Definition.Event) + ")"
		}
		names = append(names, label)
	}
	header := fmt.Sprintf("Trust %s?", p.workingDir)
	summary := fmt.Sprintf("%d command(s): %s", len(p.hooks), strings.Join(names, ", "))
	b.WriteString(header + "    " + summary + "\n")
	fmt.Fprintf(&b, "This project (%s) has a .marshal/config.toml.\n", p.workingDir)
	b.WriteString("It can change policy rules, commands, and model selection.\n\n")

	// Hooks section before numeric choices.
	master := "[ ]"
	if p.hookEnabled {
		master = "[x]"
	}
	masterStyle := lipgloss.NewStyle().Foreground(th.FGDefault)
	if p.focus == focusMaster {
		masterStyle = masterStyle.Bold(true)
	}
	detailsMark := "▸ Details"
	if p.detailsOpen {
		detailsMark = "▾ Details"
	}
	detailsStyle := lipgloss.NewStyle().Foreground(th.FGDefault)
	if p.focus == focusDetails {
		detailsStyle = detailsStyle.Bold(true)
	}
	fmt.Fprintf(&b, "%s %s    %s\n", master, masterStyle.Render("Enable this project's executable hooks"), detailsStyle.Render(detailsMark))

	if p.detailsOpen {
		b.WriteString(p.renderDetails(th) + "\n")
	}

	b.WriteString("Transitive dependencies are not pinned: review covers the listed commands and their direct scripts, not the imports, interpreters or tools they call.\n\n")

	for i, label := range labels {
		marker := "  "
		style := lipgloss.NewStyle().Foreground(th.FGDefault)
		if p.focus == focusChoices && i == p.cursor {
			marker = "▸ "
			style = style.Bold(true)
		}
		fmt.Fprintf(&b, "%s%s\n", marker, style.Render(fmt.Sprintf("%d) %s", i+1, label)))
	}
	content := strings.TrimRight(b.String(), "\n")
	return chrome.PanelWithHints("Trust this project?", "tab focus · space toggle · ↑↓ choose · esc decline",
		content, pw, min(lipgloss.Height(content)+1, maxHeight), true, th)
}

func (p *Panel) renderDetails(th theme.Theme) string {
	lines := make([]string, 0, len(p.hooks)*4)
	for i, h := range p.hooks {
		box := "[ ]"
		if p.hookEnabled && p.selected[i] {
			box = "[x]"
		}
		rowStyle := lipgloss.NewStyle().Foreground(th.FGDefault)
		if p.focus == focusHooks && i == p.hookCursor {
			rowStyle = rowStyle.Bold(true)
		}
		state := h.State
		if h.Approval != "" {
			state += " · " + h.Approval
		}
		if h.Reason != "" {
			state += " · " + h.Reason
		}
		name := h.Source + ":" + h.ID
		lines = append(lines, rowStyle.Render(fmt.Sprintf("%s %s  (%s)", box, name, state)))
		cmd := h.Definition.Command
		if command := h.Definition.Command; command != "" {
			cmd = command
		}
		if h.ScriptPath != "" {
			if cmd == "" {
				cmd = h.ScriptPath
			} else {
				cmd += " · script " + h.ScriptPath
			}
		}
		access := h.Definition.DataAccess
		if access == "" {
			access = "summary"
		}
		scope := h.Source
		policy := h.Definition.OnError
		if policy == "" {
			policy = "warn"
		}
		timeout := 5000
		if h.Definition.TimeoutMS != nil && *h.Definition.TimeoutMS > 0 {
			timeout = *h.Definition.TimeoutMS
		}
		lines = append(lines, fmt.Sprintf("    event=%s scope=%s access=%s policy=%s timeout=%dms", eventOrAny(h.Definition.Event), scope, access, policy, timeout))
		lines = append(lines, "    command: "+nonEmpty(cmd, "(native)"))
		if h.Definition.Matcher != "" || len(h.Definition.Paths) > 0 {
			lines = append(lines, "    filters: "+nonEmpty(h.Definition.Matcher, "*")+" paths="+nonEmpty(strings.Join(h.Definition.Paths, ","), "(any)"))
		}
	}
	start := p.detailScroll
	if start > len(lines) {
		start = len(lines)
	}
	lines = lines[start:]
	return strings.Join(lines, "\n")
}

func shortEvent(event string) string {
	switch event {
	case "pre_tool_use":
		return "before tool"
	case "turn_end":
		return "completion"
	case "post_tool_use":
		return "after tool"
	case "post_tool_use_failure":
		return "after failed tool"
	}
	return event
}

func eventOrAny(event string) string {
	if event == "" {
		return "(any)"
	}
	return event
}

func nonEmpty(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}
