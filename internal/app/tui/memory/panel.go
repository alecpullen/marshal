package memory

import (
	"context"
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"marshal/internal/acpclient"
	"marshal/internal/acpwire"
	"marshal/internal/app/tui/chrome"
	"marshal/internal/app/tui/dock"
	"marshal/internal/app/tui/fuzzy"
	"marshal/internal/app/tui/layout"
	"marshal/internal/app/tui/textfield"
	"marshal/internal/app/tui/theme"
)

// panelMode is which list the docked browser shows: project memories, or the
// project suggestions to review.
type panelMode int

const (
	modeMemory panelMode = iota
	modeSuggestions
	modePreferences
)

// BrowserPanel is the docked memory browser. It presents a filterable list of
// project memories and emits ShowMsg, DeletedMsg, and ClosedMsg; its Suggestions
// mode (tab) presents pending suggestions and resolved history and emits
// SuggestionActionMsg.
type BrowserPanel struct {
	all         []acpwire.MemoryEntry
	del         func(id int64) error
	filter      textfield.Model
	matches     []int
	cursor      int
	deleteArmed bool
	loadErr     error

	mode         panelMode
	sugg         SuggestionSource
	suggPending  []acpwire.SuggestionEntry
	suggResolved []acpwire.SuggestionEntry
	suggCursor   int
	suggErr      error
	suggArmed    bool
	suggEditing  bool
	suggKindIdx  int

	prefs           PreferenceSource
	prefEntries     []acpwire.PreferenceEntry
	prefCursor      int
	prefErr         error
	prefUnavailable string
	prefArmed       bool
	suggestionID    int64
}

var _ dock.Panel = (*BrowserPanel)(nil)

// NewPanel creates a docked memory browser over one project's memories. It
// does not read them: the caller lists them through the session and hands them
// in, with the error that listing returned (nil when it succeeded). A nil del
// cannot delete anything, and reports "no database" for a confirmed delete,
// as a nil database did.
func NewPanel(entries []acpwire.MemoryEntry, loadErr error, del func(id int64) error, prefs ...PreferenceSource) *BrowserPanel {
	filter := textfield.New()
	filter.SetVirtualCursor(true)
	filter.Focus()

	p := &BrowserPanel{
		all:     entries,
		del:     del,
		filter:  filter,
		loadErr: loadErr,
	}
	if len(prefs) > 0 {
		p.prefs = prefs[0]
	}
	p.refilter()
	return p
}

// FilterValue returns the current filter text.
func (p *BrowserPanel) FilterValue() string { return p.filter.Value() }

// Update handles filtering, cursor movement, selection, and delete gestures.
func (p *BrowserPanel) Update(msg tea.Msg) tea.Cmd {
	switch k := msg.(type) {
	case tea.KeyPressMsg:
		if p.mode == modeSuggestions {
			return p.updateSuggestions(k)
		}
		if p.mode == modePreferences {
			return p.updatePreferences(k)
		}
		switch k.String() {
		case "esc":
			return func() tea.Msg { return ClosedMsg{} }
		case "tab":
			if p.prefs.List != nil {
				if res, err := p.prefs.List(); err == nil {
					p.prefEntries = res.Entries
					p.prefUnavailable = res.Unavailable
					p.prefErr = nil
					p.mode = modePreferences
					p.prefArmed = false
					p.prefCursor = 0
					return func() tea.Msg { return PreferenceTabMsg{} }
				} else if !acpclient.IsCode(err, acpwire.CodeNoDatabase) {
					p.prefEntries = nil
					p.prefUnavailable = ""
					p.prefErr = err
					p.mode = modePreferences
					return func() tea.Msg { return PreferenceTabMsg{} }
				} else if !p.hasSuggestions() {
					p.prefEntries = nil
					p.prefUnavailable = "preferences unavailable: no host-local preference ledger"
					p.prefErr = nil
					p.mode = modePreferences
					p.prefArmed = false
					p.prefCursor = 0
					return func() tea.Msg { return PreferenceTabMsg{} }
				}
			}
			return p.enterSuggestions()
		case "enter":
			if p.cursor < len(p.matches) {
				entry := p.all[p.matches[p.cursor]]
				return func() tea.Msg { return ShowMsg{Entry: entry} }
			}
			return nil
		case "up":
			p.moveCursor(-1)
			return nil
		case "down":
			p.moveCursor(1)
			return nil
		}

		if k.String() == "ctrl+d" {
			if p.deleteArmed {
				return p.deleteSelected()
			}
			p.deleteArmed = true
			return nil
		}

		var cmd tea.Cmd
		p.filter, cmd = p.filter.Update(k)
		p.refilter()
		p.cursor = 0
		p.deleteArmed = false
		return cmd

	case tea.PasteMsg:
		var cmd tea.Cmd
		p.filter, cmd = p.filter.Update(k)
		p.refilter()
		p.cursor = 0
		p.deleteArmed = false
		return cmd
	}

	return nil
}

func (p *BrowserPanel) moveCursor(delta int) {
	p.deleteArmed = false
	if len(p.matches) == 0 {
		return
	}
	p.cursor += delta
	if p.cursor < 0 {
		p.cursor = 0
	}
	if p.cursor >= len(p.matches) {
		p.cursor = len(p.matches) - 1
	}
}

func (p *BrowserPanel) deleteSelected() tea.Cmd {
	p.deleteArmed = false
	if p.cursor >= len(p.matches) {
		return nil
	}
	idx := p.matches[p.cursor]
	mem := p.all[idx]
	title := memoryTitle(mem.Content)

	if p.del == nil {
		return func() tea.Msg { return DeletedMsg{Title: title, Err: fmt.Errorf("no database")} }
	}
	if err := p.del(mem.ID); err != nil {
		return func() tea.Msg { return DeletedMsg{Title: title, Err: err} }
	}

	p.all = append(p.all[:idx], p.all[idx+1:]...)
	p.refilter()
	if p.cursor >= len(p.matches) {
		p.cursor = max(len(p.matches)-1, 0)
	}
	return func() tea.Msg { return DeletedMsg{Title: title} }
}

func (p *BrowserPanel) refilter() {
	hay := make([]string, len(p.all))
	for i, m := range p.all {
		hay[i] = m.Content + " " + m.Kind
	}
	p.matches = fuzzy.Rank(p.filter.Value(), hay)
	if p.cursor >= len(p.matches) {
		p.cursor = max(len(p.matches)-1, 0)
	}
}

// Sizing keeps the memory browser docked under the default height cap.
func (p *BrowserPanel) Sizing() dock.Sizing { return dock.Docked }

// View renders the browser inside the dock height budget.
func (p *BrowserPanel) View(width, maxHeight int) string {
	if p.mode == modeSuggestions {
		return p.viewSuggestions(width, maxHeight)
	}
	if p.mode == modePreferences {
		return p.viewPreferences(width, maxHeight)
	}
	pw := layout.PanelWidth(width)
	inner := pw - 3

	if maxHeight < 3 {
		return theme.MutedStyle().Render("Memory")
	}

	p.syncFilterStyles()
	p.filter.SetWidth(max(inner-2, 1))

	var rows []string
	focusLine := 0
	for pos, idx := range p.matches {
		mem := p.all[idx]
		marker := chrome.BlankMarker
		if pos == p.cursor {
			marker = chrome.SelectionMarker
			focusLine = len(rows)
		}
		title := memoryTitle(mem.Content)
		age := formatAge(acpwire.Time(mem.CreatedAt)) + " · " + mem.Kind
		if pos == p.cursor {
			line := chrome.Row(marker, title, age, "", inner)
			rows = append(rows, chrome.SelectionStyle().Width(inner).Render(line))
			continue
		}
		rows = append(rows, chrome.Row(marker, title, theme.MutedStyle().Render(age), "", inner))
	}
	if len(p.matches) == 0 && p.loadErr == nil {
		rows = append(rows, theme.MutedStyle().Render("  no matches"))
	}

	listH := maxHeight - 3
	if listH < 1 {
		listH = 1
	}
	body := chrome.ClipLines(rows, focusLine, listH, theme.Current())

	content := "/ " + p.filter.View() + "\n" + body
	if p.deleteArmed {
		content += "\n" + theme.MutedStyle().Render("press ctrl+d again to confirm delete · esc cancel")
	}
	if p.loadErr != nil {
		content += "\n" + theme.MutedStyle().Render("load failed: "+p.loadErr.Error())
	}
	ph := min(lipgloss.Height(content)+1, maxHeight)
	return chrome.PanelWithHints("Memory", "⏎ show · ctrl+d delete · esc close", content, pw, ph, true, theme.Current())
}

// WithSuggestion records the ML-02 suggestion a conversion action applies to.
func (p *BrowserPanel) WithSuggestion(id int64) *BrowserPanel {
	p.suggestionID = id
	return p
}

// enterPreferences switches to the Preferences mode and loads the ledger's
// records.
func (p *BrowserPanel) enterPreferences() tea.Cmd {
	p.mode = modePreferences
	p.prefArmed = false
	p.prefCursor = 0
	p.loadPreferences()
	return func() tea.Msg { return PreferenceTabMsg{} }
}

func (p *BrowserPanel) loadPreferences() {
	if p.prefs.List == nil {
		p.prefEntries = nil
		p.prefUnavailable = "preferences are unavailable"
		p.prefErr = nil
		return
	}
	res, err := p.prefs.List()
	if err != nil {
		p.prefEntries = nil
		p.prefUnavailable = ""
		if acpclient.IsCode(err, acpwire.CodeNoDatabase) {
			p.prefUnavailable = "preferences unavailable: no host-local preference ledger"
			p.prefErr = nil
		} else {
			p.prefErr = err
		}
		return
	}
	p.prefEntries = res.Entries
	p.prefUnavailable = res.Unavailable
	p.prefErr = nil
	if p.prefCursor >= len(p.prefEntries) {
		p.prefCursor = max(len(p.prefEntries)-1, 0)
	}
}

func (p *BrowserPanel) movePreferenceCursor(delta int) {
	p.prefArmed = false
	if len(p.prefEntries) == 0 {
		return
	}
	p.prefCursor += delta
	if p.prefCursor < 0 {
		p.prefCursor = 0
	}
	if p.prefCursor >= len(p.prefEntries) {
		p.prefCursor = len(p.prefEntries) - 1
	}
}

func (p *BrowserPanel) selectedPreference() (acpwire.PreferenceEntry, bool) {
	if p.prefCursor < 0 || p.prefCursor >= len(p.prefEntries) {
		return acpwire.PreferenceEntry{}, false
	}
	return p.prefEntries[p.prefCursor], true
}

func (p *BrowserPanel) updatePreferences(k tea.KeyPressMsg) tea.Cmd {
	switch k.String() {
	case "esc":
		return func() tea.Msg { return ClosedMsg{} }
	case "tab":
		p.mode = modeMemory
		p.prefArmed = false
		return nil
	case "up":
		p.movePreferenceCursor(-1)
		return nil
	case "down":
		p.movePreferenceCursor(1)
		return nil
	case "enter":
		entry, ok := p.selectedPreference()
		if !ok {
			return nil
		}
		switch entry.State {
		case "pending":
			if p.prefs.Approve == nil {
				return nil
			}
			res, err := p.prefs.Approve(entry.ID, entry.Revision, entry.Text)
			return p.afterPreferenceAction("approve", entry.ID, res, err)
		case "active":
			if p.prefs.Edit == nil {
				return nil
			}
			draft := strings.TrimSpace(p.filter.Value())
			if draft == "" {
				draft = entry.Text
			}
			res, err := p.prefs.Edit(entry.ID, entry.Revision, draft)
			return p.afterPreferenceAction("edit", entry.ID, res, err)
		}
		return nil
	case "d":
		entry, ok := p.selectedPreference()
		if !ok || entry.State != "pending" || p.prefs.Dismiss == nil {
			return nil
		}
		res, err := p.prefs.Dismiss(entry.ID, entry.Revision)
		return p.afterPreferenceAction("dismiss", entry.ID, res, err)
	case "c":
		if p.suggestionID == 0 || p.prefs.Convert == nil {
			return nil
		}
		res, err := p.prefs.Convert(p.suggestionID)
		return p.afterPreferenceAction("convert", "", res, err)
	}
	if k.String() == "ctrl+d" {
		entry, ok := p.selectedPreference()
		if !ok || entry.State != "active" || p.prefs.Forget == nil {
			return nil
		}
		if !p.prefArmed {
			p.prefArmed = true
			return nil
		}
		p.prefArmed = false
		res, err := p.prefs.Forget(entry.ID, entry.Revision)
		return p.afterPreferenceAction("forget", entry.ID, res, err)
	}
	return nil
}

func (p *BrowserPanel) afterPreferenceAction(action, id string, res acpwire.PreferenceMutationResult, err error) tea.Cmd {
	if err != nil {
		p.prefErr = err
		return func() tea.Msg { return PreferenceActionMsg{Action: action, ID: id, Err: err} }
	}
	p.prefErr = nil
	p.loadPreferences()
	return func() tea.Msg {
		return PreferenceActionMsg{Action: action, ID: res.Entry.ID, Revision: res.Entry.Revision, Text: res.Entry.Text}
	}
}

func (p *BrowserPanel) viewPreferences(width, maxHeight int) string {
	pw := layout.PanelWidth(width)
	inner := pw - 3
	if maxHeight < 3 {
		return theme.MutedStyle().Render("Preferences")
	}
	var rows []string
	focusLine := 0
	groups := []struct {
		phase string
		title string
	}{
		{"pending", "Pending proposals"},
		{"active", "Active preferences"},
		{"resolved", "Resolved history"},
	}
	for _, g := range groups {
		var members []acpwire.PreferenceEntry
		for _, e := range p.prefEntries {
			if Phase(e) == g.phase {
				members = append(members, e)
			}
		}
		if len(members) == 0 {
			continue
		}
		rows = append(rows, theme.MutedStyle().Render(g.title))
		for _, e := range members {
			marker := chrome.BlankMarker
			if len(rows) >= 0 && e.ID == p.selectedID() {
				marker = chrome.SelectionMarker
				focusLine = len(rows)
			}
			line := preferenceRow(e, marker, inner)
			if marker == chrome.SelectionMarker {
				line = chrome.SelectionStyle().Width(inner).Render(line)
			}
			rows = append(rows, line)
		}
	}
	if len(p.prefEntries) == 0 && p.prefErr == nil && p.prefUnavailable == "" {
		rows = append(rows, theme.MutedStyle().Render("  no host-local preferences"))
	}
	listH := maxHeight - 3
	if listH < 1 {
		listH = 1
	}
	body := chrome.ClipLines(rows, focusLine, listH, theme.Current())
	content := body
	if p.prefUnavailable != "" {
		content += "\n" + theme.MutedStyle().Render(p.prefUnavailable)
	}
	if p.prefErr != nil {
		content += "\n" + theme.MutedStyle().Render("load failed: "+p.prefErr.Error())
	}
	if p.prefArmed {
		content += "\n" + theme.MutedStyle().Render("press ctrl+d again to confirm forget · esc cancel")
	}
	ph := min(lipgloss.Height(content)+1, maxHeight)
	return chrome.PanelWithHints("Preferences", "⏎ approve/edit · d dismiss · ctrl+d forget · c convert · tab memory · esc close", content, pw, ph, true, theme.Current())
}

func (p *BrowserPanel) hasSuggestions() bool {
	if p.sugg.List == nil {
		return false
	}
	res, err := p.sugg.List(context.Background())
	return err == nil && (len(res.Pending) > 0 || len(res.Resolved) > 0)
}

func (p *BrowserPanel) selectedID() string {
	if e, ok := p.selectedPreference(); ok {
		return e.ID
	}
	return ""
}

func (p *BrowserPanel) syncFilterStyles() {
	if !theme.IsMonochrome() {
		return
	}
	empty := lipgloss.NewStyle()
	p.filter.SetVirtualCursor(false)
	p.filter.SetStyles(textinput.Styles{
		Focused: textinput.StyleState{
			Text:        empty,
			Placeholder: empty,
			Suggestion:  empty,
			Prompt:      empty,
		},
		Blurred: textinput.StyleState{
			Text:        empty,
			Placeholder: empty,
			Suggestion:  empty,
			Prompt:      empty,
		},
		Cursor: textinput.CursorStyle{
			Color: lipgloss.NoColor{},
		},
	})
}
