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
	"marshal/internal/strutil"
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
		// An answer naming no hook (a discovery failure) has no command to
		// review and no row to toggle; keep it out of the screen entirely.
		if h.ID == "" {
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
	if !p.hasCommands() {
		// Named but unselectable hooks still draw their rows: they carry the
		// reason the hook cannot run. Keep those rows focusable and
		// scrollable even though nothing on them can be toggled.
		switch key {
		case "tab":
			p.advanceFocus(1)
			return nil
		case "shift+tab":
			p.advanceFocus(-1)
			return nil
		}
		if p.focus == focusDetails {
			switch key {
			case "down", "j":
				p.scrollDetails(1)
			case "up", "k":
				p.scrollDetails(-1)
			}
			// Details is not a decision: never let Enter or Space carry a
			// folder-trust choice from this focus area.
			return nil
		}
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
	// View clamps the offset to the rows it builds and stores the clamped
	// value back, so overscrolling cannot wedge the view.
	p.detailScroll += delta
	if p.detailScroll < 0 {
		p.detailScroll = 0
	}
}

func (p *Panel) advanceFocus(delta int) {
	if !p.hasCommands() {
		if p.focus == focusChoices {
			p.focus = focusDetails
		} else {
			p.focus = focusChoices
		}
		return
	}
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
		fmt.Fprintf(&b, "This project (%s) has a .marshal/config.toml.\n", strutil.ShowControls(p.workingDir))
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

	// The numeric choices are the panel's decision and always stay on screen;
	// the hook section above them is windowed to the remaining rows so the
	// focused row is never below the cut.
	choiceLines := make([]string, 0, len(labels))
	for i, label := range labels {
		marker := "  "
		style := lipgloss.NewStyle().Foreground(th.FGDefault)
		if p.focus == focusChoices && i == p.cursor {
			marker = "▸ "
			style = style.Bold(true)
		}
		choiceLines = append(choiceLines, marker+style.Render(fmt.Sprintf("%d) %s", i+1, label)))
	}

	var top []string
	focusLine := -1
	// Header names the count and each command briefly.
	var names []string
	for _, h := range p.hooks {
		label := strutil.ShowControls(h.ID)
		if h.Definition.Event != "" {
			label += " (" + shortEvent(h.Definition.Event) + ")"
		}
		names = append(names, label)
	}
	summary := fmt.Sprintf("%d command(s): %s", len(p.hooks), strings.Join(names, ", "))
	top = append(top, strutil.ShowControls(fmt.Sprintf("Trust %s?", p.workingDir))+"    "+strutil.ShowControls(summary))

	if p.hasCommands() {
		master := "[ ]"
		if p.hookEnabled {
			master = "[x]"
		}
		masterStyle := lipgloss.NewStyle().Foreground(th.FGDefault)
		if p.focus == focusMaster {
			masterStyle = masterStyle.Bold(true)
			focusLine = len(top)
		}
		detailsMark := "▸ Details"
		if p.detailsOpen {
			detailsMark = "▾ Details"
		}
		detailsStyle := lipgloss.NewStyle().Foreground(th.FGDefault)
		if p.focus == focusDetails {
			detailsStyle = detailsStyle.Bold(true)
			focusLine = len(top)
		}
		top = append(top, fmt.Sprintf("%s %s    %s", master, masterStyle.Render("Enable this project's executable hooks"), detailsStyle.Render(detailsMark)))
	} else {
		// Nothing on the section can be toggled, but the rows explain why the
		// hook cannot run; they stay drawn and scrollable under a heading.
		headStyle := lipgloss.NewStyle().Foreground(th.FGDefault)
		if p.focus == focusDetails {
			headStyle = headStyle.Bold(true)
			focusLine = len(top)
		}
		top = append(top, "  "+headStyle.Render("▾ Details"))
	}

	if p.detailsOpen || !p.hasCommands() {
		rows, focused := p.renderDetails(th)
		if p.focus == focusHooks && focused >= 0 && focused < len(rows) {
			focusLine = len(top) + focused
		}
		top = append(top, rows...)
	}

	top = append(top, "")
	for _, row := range strings.Split("Transitive dependencies are not pinned: review covers the listed commands and their direct scripts, not the imports, interpreters or tools they call.", "\n") {
		top = append(top, strutil.Truncate(row, pw-2, true))
	}

	// Content rows PanelWithHints draws with h=maxHeight.
	budget := max(maxHeight-1, 1)
	avail := budget - len(choiceLines)
	if avail < 1 {
		avail = 1
	}
	if len(top) > avail {
		switch {
		case !p.hasCommands(), p.detailsOpen:
			// Pin the question and the heading/control row above the details
			// body and scroll only the body beneath them, so the rows (the
			// reason an unselectable hook cannot run, or the focused hook's
			// command and scope) stay reachable. The heading is the focus
			// marker in the unselectable branch; in the selectable branch a
			// focused hook row is kept inside the window without pinning the
			// user's scroll to it.
			pinned := min(2, avail)
			body := top[pinned:]
			bodyAvail := avail - pinned
			start := 0
			if bodyAvail > 0 && len(body) > bodyAvail {
				start = p.detailScroll
				if p.hasCommands() && p.focus == focusHooks && focusLine >= pinned {
					// Start the window at the focused hook row so its own
					// event/command lines are visible beneath it.
					start = focusLine - pinned
				}
				maxStart := len(body) - bodyAvail
				if start > maxStart {
					start = maxStart
				}
				if start < 0 {
					start = 0
				}
			}
			// Store the clamped offset back so overscrolling cannot wedge
			// the view: one Up after reaching the end moves it again.
			p.detailScroll = start
			windowed := append([]string{}, top[:pinned]...)
			windowed = append(windowed, body[start:min(start+bodyAvail, len(body))]...)
			top = windowed
		default:
			// Details closed: the rows below the control are just the note.
			top = top[:avail]
		}
	} else if p.detailsOpen || !p.hasCommands() {
		p.detailScroll = 0
	}
	lines := append(append([]string{}, top...), choiceLines...)
	if len(lines) > budget {
		lines = lines[:budget]
	}
	hint := "tab focus · space toggle · ↑↓ choose · esc decline"
	if !p.hasCommands() {
		hint = "tab focus · ↑↓ scroll · esc decline"
	}
	content := strings.Join(lines, "\n")
	return chrome.PanelWithHints("Trust this project?", hint,
		content, pw, min(len(lines)+2, maxHeight), true, th)
}

// renderDetails returns every inline hook row and the line index of the
// focused hook row (-1 when no hook row is focused). View windows the rows so
// the focused one is never left above the cut.
func (p *Panel) renderDetails(th theme.Theme) ([]string, int) {
	var lines []string
	focusAt := -1
	for i, h := range p.hooks {
		before := len(lines)
		box := "  "
		if p.selectable(i) {
			box = "[ ]"
			if p.hookEnabled && p.selected[i] {
				box = "[x]"
			}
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
		line := rowStyle.Render(fmt.Sprintf("%s %s  (%s)", box, strutil.ShowControls(name), strutil.ShowControls(state)))
		if p.focus == focusHooks && i == p.hookCursor {
			focusAt = before
		}
		lines = append(lines, line)
		cmd := h.Definition.Command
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
		lines = append(lines, strutil.ShowControls(fmt.Sprintf("    event=%s scope=%s access=%s policy=%s timeout=%dms", eventOrAny(h.Definition.Event), scope, access, policy, timeout)))
		lines = append(lines, "    command: "+strutil.ShowControls(nonEmpty(cmd, "(native)")))
		if h.Definition.Matcher != "" || len(h.Definition.Paths) > 0 {
			lines = append(lines, strutil.ShowControls("    filters: "+nonEmpty(h.Definition.Matcher, "*")+" paths="+nonEmpty(strings.Join(h.Definition.Paths, ","), "(any)")))
		}
	}
	return lines, focusAt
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
