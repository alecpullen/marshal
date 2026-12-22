// Package recall renders the Recall panel: a query field, the result list, the
// inspection view and the selection. It renders only and reaches history through
// the acpclient.Session seam.
package recall

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"marshal/internal/acpclient"
	"marshal/internal/acpwire"
	"marshal/internal/app/tui/chrome"
	"marshal/internal/app/tui/dock"
	"marshal/internal/app/tui/layout"
	"marshal/internal/app/tui/settings"
	"marshal/internal/app/tui/textfield"
	"marshal/internal/app/tui/theme"
)

// wrapBreakpoints mirrors the main TUI's wrapping points: the tui package
// imports this one, so the breakpoints cannot be shared.
const wrapBreakpoints = "/-:"

type mode int

const (
	modeQuery mode = iota
	modeResults
	modeInspect
)

// searchMsg carries one page of search results back to the panel.
type searchMsg struct {
	gen    int
	query  string
	result acpwire.RecallResult
	err    error
}

// contextMsg carries one inspection or load-more result back to the panel.
type contextMsg struct {
	gen      int
	loadMore string
	result   acpwire.RecallContext
	err      error
}

// quoteMsg carries one quote result back to the panel.
type quoteMsg struct {
	gen    int
	result acpwire.RecallQuoteResult
	err    error
}

// Model is the Recall panel: a query field, the result list, the inspection
// view and the selection. It reaches history only through the acpclient.Session
// seam and never reads SQLite or the search index.
type Model struct {
	sess  acpclient.Session
	apply func(text string) error
	draft func() string

	query textfield.Model

	gen         int
	mode        mode
	loading     bool
	searched    bool
	hits        []acpwire.RecallHit
	cursor      string
	total       int
	unavailable []string
	errMsg      string
	picked      int

	selected   []acpwire.RecallRef
	inspecting *acpwire.RecallContext
	inspectAt  int
	quoteErr   string
}

var _ dock.Panel = (*Model)(nil)

// OwnsMsg claims this panel's async result messages so the dock host delivers
// them. Without it the model cannot name these unexported types and drops them.
func (m *Model) OwnsMsg(msg tea.Msg) bool {
	switch msg.(type) {
	case searchMsg, contextMsg, quoteMsg:
		return true
	}
	return false
}

// New builds the panel for one session. apply writes the unsent composer and
// reports the error it returned, if any; draft returns the current unsent
// composer text, which a quote appends to rather than replaces.
func New(sess acpclient.Session, apply func(text string) error, draft func() string) *Model {
	m := &Model{sess: sess, apply: apply, draft: draft}
	m.query = textfield.New()
	m.query.SetVirtualCursor(true)
	m.query.Focus()
	return m
}

// SetSession binds the panel to a session. The same session keeps every piece
// of view state (query, page, inspection, selection); a different session
// resets it.
func (m *Model) SetSession(sess acpclient.Session) {
	same := m.sess != nil && sess != nil && m.sess.ID() == sess.ID()
	m.sess = sess
	if same {
		return
	}
	m.reset()
}

func (m *Model) reset() {
	m.gen++
	m.query.SetValue("")
	m.query.Focus()
	m.mode = modeQuery
	m.loading = false
	m.searched = false
	m.hits = nil
	m.cursor = ""
	m.total = 0
	m.unavailable = nil
	m.errMsg = ""
	m.picked = 0
	m.selected = nil
	m.inspecting = nil
	m.inspectAt = 0
	m.quoteErr = ""
}

func (m *Model) Init() tea.Cmd { return nil }

func (m *Model) Sizing() dock.Sizing { return dock.Docked }

func (m *Model) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case searchMsg:
		if msg.gen != m.gen {
			return nil
		}
		m.loading = false
		m.searched = true
		m.mode = modeResults
		if msg.err != nil {
			m.errMsg = msg.err.Error()
			m.hits = nil
			m.unavailable = nil
			m.total = 0
			return nil
		}
		m.errMsg = ""
		m.hits = msg.result.Hits
		m.cursor = msg.result.NextCursor
		m.total = msg.result.Total
		m.unavailable = msg.result.Unavailable
		m.picked = 0
		return nil
	case contextMsg:
		if msg.gen != m.gen {
			return nil
		}
		if msg.err != nil {
			m.errMsg = msg.err.Error()
			return nil
		}
		m.errMsg = ""
		if m.inspecting == nil || msg.loadMore == "" {
			ctx := msg.result
			m.inspecting = &ctx
			m.mode = modeInspect
			m.inspectAt = matchedIndex(ctx.Turns)
			return nil
		}
		if msg.loadMore == "before" {
			m.inspecting.Turns = append(append([]acpwire.RecallTurn{}, msg.result.Turns...), m.inspecting.Turns...)
			m.inspectAt += len(msg.result.Turns)
		} else {
			m.inspecting.Turns = append(m.inspecting.Turns, msg.result.Turns...)
		}
		m.inspecting.MoreBefore = msg.result.MoreBefore
		m.inspecting.MoreAfter = msg.result.MoreAfter
		return nil
	case quoteMsg:
		if msg.gen != m.gen {
			return nil
		}
		if msg.err != nil {
			m.quoteErr = msg.err.Error()
			return nil
		}
		m.quoteErr = ""
		if m.apply != nil {
			if err := m.apply(msg.result.Text); err != nil {
				m.quoteErr = err.Error()
			}
		}
		return nil
	case tea.KeyPressMsg:
		return m.updateKey(msg)
	case tea.PasteMsg:
		if m.mode == modeQuery {
			var cmd tea.Cmd
			m.query, cmd = m.query.Update(msg)
			return cmd
		}
		return nil
	}
	if m.mode == modeQuery {
		var cmd tea.Cmd
		m.query, cmd = m.query.Update(msg)
		return cmd
	}
	return nil
}

func (m *Model) updateKey(k tea.KeyPressMsg) tea.Cmd {
	switch m.mode {
	case modeInspect:
		return m.updateInspectKey(k)
	case modeResults:
		switch k.String() {
		case "esc":
			m.mode = modeQuery
			m.query.Focus()
			return nil
		case "enter":
			return m.openInspect()
		case "up":
			if m.picked > 0 {
				m.picked--
			}
			return nil
		case "down":
			if m.picked < len(m.hits)-1 {
				m.picked++
			}
			return nil
		case "space":
			if m.picked < len(m.hits) {
				m.toggle(m.hits[m.picked].Ref)
			}
			return nil
		case "ctrl+q":
			return m.quote()
		case "pgdown":
			return m.nextPage()
		}
		return nil
	}
	// modeQuery: Enter searches, Esc closes the panel.
	switch k.String() {
	case "esc":
		return func() tea.Msg { return settings.BrowserClosedMsg{} }
	case "enter":
		phrase := strings.TrimSpace(m.query.Value())
		if phrase == "" || m.sess == nil {
			return nil
		}
		return m.startSearch(phrase, "")
	}
	var cmd tea.Cmd
	m.query, cmd = m.query.Update(k)
	return cmd
}

func (m *Model) updateInspectKey(k tea.KeyPressMsg) tea.Cmd {
	if m.inspecting == nil {
		return nil
	}
	switch k.String() {
	case "esc":
		m.inspecting = nil
		m.mode = modeResults
		m.inspectAt = 0
		return nil
	case "up":
		if m.inspectAt > 0 {
			m.inspectAt--
		}
		return nil
	case "down":
		if m.inspectAt < len(m.inspecting.Turns)-1 {
			m.inspectAt++
		}
		return nil
	case "space":
		if m.inspectAt >= 0 && m.inspectAt < len(m.inspecting.Turns) {
			m.toggle(m.inspecting.Turns[m.inspectAt].Ref)
		}
		return nil
	case "ctrl+q":
		return m.quote()
	case "pgup":
		return m.loadMore("before")
	case "pgdown":
		return m.loadMore("after")
	}
	return nil
}

func (m *Model) startSearch(phrase, cursor string) tea.Cmd {
	if m.sess == nil {
		return nil
	}
	m.gen++
	gen := m.gen
	m.loading = true
	m.errMsg = ""
	m.quoteErr = ""
	m.inspecting = nil
	m.mode = modeQuery
	sess := m.sess
	return func() tea.Msg {
		res, err := sess.Recall(context.Background(), phrase, cursor)
		return searchMsg{gen: gen, query: phrase, result: res, err: err}
	}
}

// nextPage loads the next page of results from the page cursor the last search
// returned, appending to the hits the user already has.
func (m *Model) nextPage() tea.Cmd {
	if m.cursor == "" || m.sess == nil {
		return nil
	}
	phrase := strings.TrimSpace(m.query.Value())
	if phrase == "" {
		return nil
	}
	m.gen++
	gen := m.gen
	cursor := m.cursor
	page := append([]acpwire.RecallHit(nil), m.hits...)
	m.loading = true
	sess := m.sess
	return func() tea.Msg {
		res, err := sess.Recall(context.Background(), phrase, cursor)
		if err != nil {
			return searchMsg{gen: gen, query: phrase, err: err}
		}
		res.Hits = append(page, res.Hits...)
		return searchMsg{gen: gen, query: phrase, result: res}
	}
}

func (m *Model) openInspect() tea.Cmd {
	if m.sess == nil || m.picked < 0 || m.picked >= len(m.hits) {
		return nil
	}
	ref := m.hits[m.picked].Ref
	m.gen++
	gen := m.gen
	m.errMsg = ""
	m.quoteErr = ""
	sess := m.sess
	return func() tea.Msg {
		res, err := sess.RecallContext(context.Background(), ref, "")
		return contextMsg{gen: gen, result: res, err: err}
	}
}

func (m *Model) loadMore(side string) tea.Cmd {
	if m.sess == nil || m.inspecting == nil {
		return nil
	}
	if side == "before" && !m.inspecting.MoreBefore {
		return nil
	}
	if side == "after" && !m.inspecting.MoreAfter {
		return nil
	}
	ref := m.inspecting.Ref
	m.gen++
	gen := m.gen
	m.errMsg = ""
	sess := m.sess
	return func() tea.Msg {
		res, err := sess.RecallContext(context.Background(), ref, side)
		return contextMsg{gen: gen, loadMore: side, result: res, err: err}
	}
}

func (m *Model) quote() tea.Cmd {
	if m.sess == nil || len(m.selected) == 0 {
		return nil
	}
	refs := append([]acpwire.RecallRef(nil), m.selected...)
	// The current unsent draft is read now, before the call returns: the quote
	// appends to it rather than replacing it.
	existing := ""
	if m.draft != nil {
		existing = m.draft()
	}
	m.gen++
	gen := m.gen
	m.quoteErr = ""
	sess := m.sess
	return func() tea.Msg {
		res, err := sess.RecallQuote(context.Background(), refs, existing)
		return quoteMsg{gen: gen, result: res, err: err}
	}
}

func (m *Model) toggle(ref acpwire.RecallRef) {
	for i, r := range m.selected {
		if sameRef(r, ref) {
			m.selected = append(m.selected[:i], m.selected[i+1:]...)
			return
		}
	}
	m.selected = append(m.selected, ref)
}

func (m *Model) isSelected(ref acpwire.RecallRef) bool {
	for _, r := range m.selected {
		if sameRef(r, ref) {
			return true
		}
	}
	return false
}

func sameRef(a, b acpwire.RecallRef) bool {
	return a.SessionID == b.SessionID &&
		a.GenerationID == b.GenerationID &&
		a.GenerationSeq == b.GenerationSeq &&
		a.TurnSeq == b.TurnSeq &&
		a.MessageID == b.MessageID &&
		a.Role == b.Role &&
		a.Live == b.Live
}

func matchedIndex(turns []acpwire.RecallTurn) int {
	for i, t := range turns {
		if t.Matched {
			return i
		}
	}
	return 0
}

// View renders the panel.
func (m *Model) View(width, maxHeight int) string {
	if maxHeight < 4 {
		return ""
	}
	pw := layout.PanelWidth(width)
	inner := max(pw-3, 1)
	m.query.SetWidth(max(inner-2, 1))
	lines := m.lines(inner)
	content := "/ " + m.query.View() + "\n" + strings.Join(lines, "\n")
	return chrome.PanelWithHints("Recall", m.hints(), content, pw, min(lipgloss.Height(content)+1, maxHeight), true, theme.Current())
}

func (m *Model) hints() string {
	switch m.mode {
	case modeInspect:
		return "↑↓ move · space select · PgUp/PgDn more · ctrl+q quote · esc back"
	case modeResults:
		return "↑↓ move · ↵ inspect · space select · ctrl+q quote · esc search"
	}
	return "type a phrase · ↵ search · esc close"
}

func (m *Model) lines(inner int) []string {
	th := theme.Current()
	muted := theme.MutedStyle()
	warn := lipgloss.NewStyle().Foreground(th.StatusWarning)
	fail := lipgloss.NewStyle().Foreground(th.StatusError)
	var out []string
	switch {
	case m.loading:
		out = append(out, muted.Render("Searching…"))
	case m.errMsg != "":
		out = append(out, fail.Render("Recall unavailable: "+m.errMsg))
	case m.mode == modeInspect && m.inspecting != nil:
		out = append(out, m.inspectLines(inner)...)
	case m.searched:
		out = append(out, m.resultLines(inner)...)
	default:
		out = append(out, muted.Render("Search this project's recent and archived conversation."))
	}
	if m.quoteErr != "" {
		out = append(out, fail.Render("Quote failed: "+m.quoteErr))
	}
	_ = warn
	return out
}

func (m *Model) resultLines(inner int) []string {
	var out []string
	if len(m.unavailable) > 0 {
		out = append(out, lipgloss.NewStyle().
			Foreground(theme.Current().StatusWarning).
			Render("Partial results — unavailable: "+strings.Join(m.unavailable, ", ")))
	}
	if len(m.hits) == 0 {
		if len(m.unavailable) == 0 {
			out = append(out, theme.MutedStyle().
				Render("No matches in the active project's live transcripts and archived generations."))
		}
		return out
	}
	for i, h := range m.hits {
		marker := chrome.BlankMarker
		if i == m.picked {
			marker = chrome.SelectionMarker
		}
		sel := "  "
		if m.isSelected(h.Ref) {
			sel = "✓ "
		}
		text := snippetText(h.Snippet)
		for j, wl := range strings.Split(ansi.Wrap(text, max(inner-len(marker)-len(sel), 1), wrapBreakpoints), "\n") {
			if j == 0 {
				out = append(out, marker+sel+wl)
			} else {
				out = append(out, strings.Repeat(" ", len(marker)+len(sel))+wl)
			}
		}
		meta := theme.MutedStyle().Render(strings.Repeat(" ", len(marker)+len(sel)) + hitMeta(h.Ref))
		out = append(out, meta)
	}
	if m.cursor != "" {
		out = append(out, theme.MutedStyle().Render("↓ more results (PgDn)"))
	}
	return out
}

func (m *Model) inspectLines(inner int) []string {
	ctx := m.inspecting
	var out []string
	if ctx.MoreBefore {
		out = append(out, theme.MutedStyle().Render("↑ load more before (PgUp)"))
	}
	matched := matchedIndex(ctx.Turns)
	for i, t := range ctx.Turns {
		label := "after"
		if i == matched {
			label = "match"
		} else if i < matched {
			label = "before"
		}
		marker := chrome.BlankMarker
		if i == m.inspectAt {
			marker = chrome.SelectionMarker
		}
		sel := "  "
		if m.isSelected(t.Ref) {
			sel = "✓ "
		}
		out = append(out, marker+sel+label+" · "+theme.MutedStyle().Render(hitMeta(t.Ref)))
		content := t.Content
		if strings.TrimSpace(content) == "" {
			content = "(empty)"
		}
		for _, wl := range strings.Split(ansi.Wrap(content, max(inner-len(marker)-len(sel), 1), wrapBreakpoints), "\n") {
			out = append(out, strings.Repeat(" ", len(marker)+len(sel))+wl)
		}
		out = append(out, "")
	}
	if ctx.MoreAfter {
		out = append(out, theme.MutedStyle().Render("↓ load more after (PgDn)"))
	}
	return out
}

func snippetText(s acpwire.RecallSnippet) string {
	var b strings.Builder
	if s.OmittedBefore {
		b.WriteString("… ")
	}
	b.WriteString(s.Before)
	b.WriteString(lipgloss.NewStyle().Foreground(theme.Current().AccentPrimary).Bold(true).Render(s.Match))
	b.WriteString(s.After)
	if s.OmittedAfter {
		b.WriteString(" …")
	}
	return b.String()
}

func hitMeta(ref acpwire.RecallRef) string {
	date := ref.CreatedAt
	if t, err := time.Parse(time.RFC3339, ref.CreatedAt); err == nil {
		date = t.Format("2006-01-02")
	}
	parts := []string{ref.Role, "session " + ref.SessionID}
	if date != "" {
		parts = append(parts, date)
	}
	if ref.Live {
		parts = append(parts, fmt.Sprintf("live turn %d", ref.MessageID))
	} else {
		parts = append(parts, fmt.Sprintf("generation %d", ref.GenerationSeq), fmt.Sprintf("turn %d", ref.TurnSeq))
	}
	return strings.Join(parts, " · ")
}
