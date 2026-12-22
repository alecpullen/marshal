package memory

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"marshal/internal/acpwire"
	"marshal/internal/app/tui/chrome"
	"marshal/internal/app/tui/layout"
	"marshal/internal/app/tui/theme"
)

// SuggestionSource is what the browser's Suggestions mode calls on the session
// seam. A nil List means the mode is unavailable.
type SuggestionSource struct {
	List    func(ctx context.Context) (acpwire.SuggestionsResult, error)
	Edit    func(ctx context.Context, id, revision int64, lesson, kind string) (acpwire.SuggestionResult, error)
	Approve func(ctx context.Context, id, revision int64) (acpwire.SuggestionResult, error)
	Dismiss func(ctx context.Context, id, revision int64) (acpwire.SuggestionResult, error)
	Undo    func(ctx context.Context, id int64) (acpwire.SuggestionResult, error)
}

// WithSuggestions attaches src to the browser and returns it, so NewPanel keeps
// its signature.
func (p *BrowserPanel) WithSuggestions(src SuggestionSource) *BrowserPanel {
	p.sugg = src
	return p
}

// suggestionKinds are the kinds a reviewer may choose, in cycling order. They
// match the wire's SuggestionKinds; the TUI never imports the database.
var suggestionKinds = []string{"fact", "architecture", "decision"}

// Suggestion states the wire names. They match the database's; the TUI never
// imports the database.
const (
	suggestionPending  = "pending"
	suggestionApproved = "approved"
)

// SuggestionLine renders one suggestion row inside width columns through
// chrome.Row, as the memory rows are: the state, the kind, the lesson's first
// line, and a muted source line naming "source unavailable" when
// SourceAvailable is false. A resolved row names its state and no action.
func SuggestionLine(e acpwire.SuggestionEntry, width int) string {
	return suggestionRow(e, chrome.BlankMarker, width)
}

func suggestionRow(e acpwire.SuggestionEntry, marker string, width int) string {
	title := memoryTitle(e.Lesson)
	detail := e.State + " · " + e.Kind
	badge := ""
	if !e.SourceAvailable {
		badge = theme.MutedStyle().Render("source unavailable")
	}
	return chrome.Row(marker, title, detail, badge, width)
}

// suggestionDetail lists the selected suggestion's provenance, so a person can
// read the cited turns and rationale before deciding.
func suggestionDetail(e acpwire.SuggestionEntry) string {
	var parts []string
	for _, src := range e.Sources {
		for _, c := range src.Citations {
			state := "missing"
			if c.Accessible {
				state = "available"
			}
			parts = append(parts, strings.TrimSpace(src.SessionID+" "+src.Generation+" "+c.Turn)+" ("+state+")")
		}
		if src.Rationale != "" {
			parts = append(parts, src.Rationale)
		}
	}
	if len(parts) == 0 {
		return "no cited turns"
	}
	return strings.Join(parts, " · ")
}

func kindIndex(kind string) int {
	for i, k := range suggestionKinds {
		if k == kind {
			return i
		}
	}
	return 0
}

func (p *BrowserPanel) currentKind() string {
	n := len(suggestionKinds)
	if n == 0 {
		return "fact"
	}
	idx := p.suggKindIdx % n
	if idx < 0 {
		idx += n
	}
	return suggestionKinds[idx]
}

func (p *BrowserPanel) cycleKind() {
	n := len(suggestionKinds)
	if n == 0 {
		return
	}
	p.suggKindIdx = (p.suggKindIdx + 1) % n
}

// suggestionEntries returns the pending rows then the resolved rows.
func (p *BrowserPanel) suggestionEntries() []acpwire.SuggestionEntry {
	out := make([]acpwire.SuggestionEntry, 0, len(p.suggPending)+len(p.suggResolved))
	out = append(out, p.suggPending...)
	out = append(out, p.suggResolved...)
	return out
}

func (p *BrowserPanel) selectedSuggestion() (acpwire.SuggestionEntry, bool) {
	entries := p.suggestionEntries()
	if p.suggCursor < 0 || p.suggCursor >= len(entries) {
		return acpwire.SuggestionEntry{}, false
	}
	return entries[p.suggCursor], true
}

// loadSuggestions reloads the lists through the session seam. A failure keeps
// the shown list and sets suggErr.
func (p *BrowserPanel) loadSuggestions() {
	if p.sugg.List == nil {
		p.suggErr = fmt.Errorf("suggestions are unavailable")
		return
	}
	res, err := p.sugg.List(context.Background())
	if err != nil {
		p.suggErr = err
		return
	}
	p.suggPending = res.Pending
	p.suggResolved = res.Resolved
	p.suggErr = nil
	if entries := p.suggestionEntries(); p.suggCursor >= len(entries) {
		p.suggCursor = max(len(entries)-1, 0)
	}
	p.syncKind()
}

func (p *BrowserPanel) syncKind() {
	if e, ok := p.selectedSuggestion(); ok && e.State == suggestionPending {
		p.suggKindIdx = kindIndex(e.Kind)
	}
}

func (p *BrowserPanel) moveSuggestionCursor(delta int) {
	p.suggArmed = false
	entries := p.suggestionEntries()
	if len(entries) == 0 {
		return
	}
	p.suggCursor += delta
	if p.suggCursor < 0 {
		p.suggCursor = 0
	}
	if p.suggCursor >= len(entries) {
		p.suggCursor = len(entries) - 1
	}
	p.syncKind()
}

// enterSuggestions switches to the Suggestions mode and loads the lists.
func (p *BrowserPanel) enterSuggestions() tea.Cmd {
	p.mode = modeSuggestions
	p.suggArmed = false
	p.suggEditing = false
	p.suggCursor = 0
	p.loadSuggestions()
	return nil
}

// updateSuggestions handles one keypress in the Suggestions mode.
func (p *BrowserPanel) updateSuggestions(k tea.KeyPressMsg) tea.Cmd {
	if p.suggEditing {
		switch k.String() {
		case "enter":
			return p.commitEdit()
		case "esc":
			p.suggEditing = false
			return nil
		case "k":
			p.cycleKind()
			return nil
		}
		var cmd tea.Cmd
		p.filter, cmd = p.filter.Update(k)
		return cmd
	}
	switch k.String() {
	case "esc":
		return func() tea.Msg { return ClosedMsg{} }
	case "tab":
		return p.cycleView()
	case "up":
		p.moveSuggestionCursor(-1)
		return nil
	case "down":
		p.moveSuggestionCursor(1)
		return nil
	case "enter":
		return p.approveSuggestion()
	case "e":
		return p.beginEditSuggestion()
	case "k":
		p.cycleKind()
		return nil
	case "u":
		return p.undoSuggestion()
	case "ctrl+d":
		if p.suggArmed {
			return p.dismissSuggestion()
		}
		p.suggArmed = true
		return nil
	case "o":
		if e, ok := p.selectedSuggestion(); ok {
			title := memoryTitle(e.Lesson)
			return func() tea.Msg { return SuggestionActionMsg{Action: "source", Text: title} }
		}
	case "c":
		return p.convertSuggestion()
	}
	return nil
}

func (p *BrowserPanel) approveSuggestion() tea.Cmd {
	e, ok := p.selectedSuggestion()
	if !ok || e.State != suggestionPending {
		return nil
	}
	p.suggArmed = false
	title := memoryTitle(e.Lesson)
	if !e.SourceAvailable {
		p.suggErr = fmt.Errorf("source unavailable")
		return nil
	}
	if p.sugg.Approve == nil {
		err := fmt.Errorf("no session")
		p.suggErr = err
		return func() tea.Msg { return SuggestionActionMsg{Action: "approve", Text: title, Err: err} }
	}
	if _, err := p.sugg.Approve(context.Background(), e.ID, e.Revision); err != nil {
		p.suggErr = err
		return func() tea.Msg { return SuggestionActionMsg{Action: "approve", Text: title, Err: err} }
	}
	p.loadSuggestions()
	return func() tea.Msg { return SuggestionActionMsg{Action: "approve", Text: title} }
}

func (p *BrowserPanel) dismissSuggestion() tea.Cmd {
	p.suggArmed = false
	e, ok := p.selectedSuggestion()
	if !ok || e.State != suggestionPending {
		return nil
	}
	title := memoryTitle(e.Lesson)
	if p.sugg.Dismiss == nil {
		err := fmt.Errorf("no session")
		p.suggErr = err
		return func() tea.Msg { return SuggestionActionMsg{Action: "dismiss", Text: title, Err: err} }
	}
	if _, err := p.sugg.Dismiss(context.Background(), e.ID, e.Revision); err != nil {
		p.suggErr = err
		return func() tea.Msg { return SuggestionActionMsg{Action: "dismiss", Text: title, Err: err} }
	}
	p.loadSuggestions()
	return func() tea.Msg { return SuggestionActionMsg{Action: "dismiss", Text: title} }
}

func (p *BrowserPanel) undoSuggestion() tea.Cmd {
	e, ok := p.selectedSuggestion()
	if !ok || e.State != suggestionApproved {
		return nil
	}
	p.suggArmed = false
	title := memoryTitle(e.Lesson)
	if p.sugg.Undo == nil {
		err := fmt.Errorf("no session")
		p.suggErr = err
		return func() tea.Msg { return SuggestionActionMsg{Action: "undo", Text: title, Err: err} }
	}
	if _, err := p.sugg.Undo(context.Background(), e.ID); err != nil {
		p.suggErr = err
		return func() tea.Msg { return SuggestionActionMsg{Action: "undo", Text: title, Err: err} }
	}
	p.loadSuggestions()
	return func() tea.Msg { return SuggestionActionMsg{Action: "undo", Text: title} }
}

// convertSuggestion proposes the selected ML-02 suggestion as a separate pending
// preference proposal, with no model call, and opens Preferences so the new
// proposal is the one shown. The suggestion itself is left unchanged.
func (p *BrowserPanel) convertSuggestion() tea.Cmd {
	e, ok := p.selectedSuggestion()
	if !ok || e.State != suggestionPending {
		return nil
	}
	p.suggArmed = false
	title := memoryTitle(e.Lesson)
	if p.prefs.Convert == nil {
		err := fmt.Errorf("no session")
		p.suggErr = err
		return func() tea.Msg { return SuggestionActionMsg{Action: "convert", Text: title, Err: err} }
	}
	res, err := p.prefs.Convert(e.ID)
	if err != nil {
		p.suggErr = err
		return func() tea.Msg { return SuggestionActionMsg{Action: "convert", Text: title, Err: err} }
	}
	p.mode = modePreferences
	p.prefArmed = false
	p.prefEditing = false
	p.prefCreating = false
	p.loadPreferences()
	for i, entry := range p.prefEntries {
		if entry.ID == res.Entry.ID {
			p.prefCursor = i
			break
		}
	}
	return func() tea.Msg {
		return PreferenceActionMsg{Action: "convert", ID: res.Entry.ID, Revision: res.Entry.Revision, Text: res.Entry.Text}
	}
}

// beginEditSuggestion starts editing a pending suggestion: the browser's filter
// becomes the lesson input, holding the current lesson, and focus moves to it.
func (p *BrowserPanel) beginEditSuggestion() tea.Cmd {
	e, ok := p.selectedSuggestion()
	if !ok || e.State != suggestionPending {
		return nil
	}
	p.suggArmed = false
	p.suggEditing = true
	p.suggKindIdx = kindIndex(e.Kind)
	p.filter.SetValue(e.Lesson)
	p.filter.Focus()
	return nil
}

// commitEdit applies the filter's text and the selected kind to the pending
// suggestion. The original lesson is never changed.
func (p *BrowserPanel) commitEdit() tea.Cmd {
	p.suggEditing = false
	e, ok := p.selectedSuggestion()
	if !ok {
		return nil
	}
	lesson := p.filter.Value()
	kind := p.currentKind()
	title := memoryTitle(lesson)
	if p.sugg.Edit == nil {
		err := fmt.Errorf("no session")
		p.suggErr = err
		return func() tea.Msg { return SuggestionActionMsg{Action: "edit", Text: title, Err: err} }
	}
	if _, err := p.sugg.Edit(context.Background(), e.ID, e.Revision, lesson, kind); err != nil {
		p.suggErr = err
		return func() tea.Msg { return SuggestionActionMsg{Action: "edit", Text: title, Err: err} }
	}
	p.loadSuggestions()
	return func() tea.Msg { return SuggestionActionMsg{Action: "edit", Text: title} }
}

// viewSuggestions renders the Suggestions mode: pending rows first under their
// heading, then the resolved history, the unavailable line when a load failed,
// and the empty line when both groups are empty.
func (p *BrowserPanel) viewSuggestions(width, maxHeight int) string {
	pw := layout.PanelWidth(width)
	inner := pw - 3

	if maxHeight < 3 {
		return theme.MutedStyle().Render("Suggestions")
	}

	var rows []string
	focusLine := 0
	appendGroup := func(heading string, entries []acpwire.SuggestionEntry, offset int) {
		if len(entries) == 0 {
			return
		}
		rows = append(rows, theme.MutedStyle().Render(heading))
		for i, e := range entries {
			pos := offset + i
			marker := chrome.BlankMarker
			if pos == p.suggCursor {
				marker = chrome.SelectionMarker
				focusLine = len(rows)
			}
			line := suggestionRow(e, marker, inner)
			if pos == p.suggCursor {
				rows = append(rows, chrome.SelectionStyle().Width(inner).Render(line))
				continue
			}
			rows = append(rows, line)
		}
	}
	appendGroup(fmt.Sprintf("Pending (%d)", len(p.suggPending)), p.suggPending, 0)
	appendGroup(fmt.Sprintf("Resolved (%d)", len(p.suggResolved)), p.suggResolved, len(p.suggPending))
	if len(p.suggPending) == 0 && len(p.suggResolved) == 0 && p.suggErr == nil {
		rows = append(rows, theme.MutedStyle().Render("  nothing to review"))
	}
	if e, ok := p.selectedSuggestion(); ok {
		rows = append(rows, theme.MutedStyle().Render("  "+suggestionDetail(e)))
	}

	listH := maxHeight - 3
	if listH < 1 {
		listH = 1
	}
	body := chrome.ClipLines(rows, focusLine, listH, theme.Current())

	var content string
	if p.suggEditing {
		p.syncFilterStyles()
		p.filter.SetWidth(max(inner-2, 1))
		content = "/ " + p.filter.View() + " · " + p.currentKind() + "\n" + body
	} else {
		content = "kind " + p.currentKind() + "\n" + body
	}
	if p.suggErr != nil {
		content += "\n" + theme.MutedStyle().Render(p.suggErr.Error())
	}
	ph := min(lipgloss.Height(content)+1, maxHeight)
	return chrome.PanelWithHints("Suggestions",
		"⏎ approve · e edit · k kind · ctrl+d dismiss · u undo · c convert · tab next · esc close",
		content, pw, ph, true, theme.Current())
}
