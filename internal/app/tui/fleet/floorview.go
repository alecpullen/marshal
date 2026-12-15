package fleet

// The Floor layout (Floor design D1, D5): the factory's attention list on the
// left, the selected item's detail on the right, and the health line in the
// status line. F switches the fleet screen between this and the agents layout;
// g cycles how the list is grouped.
//
// The rows are drawn from the rules in floor.go, which are held to the Studio's
// by the shared cases in testdata/floor-groups. Nothing here decides anything
// the bridge or the Studio's model decides (design D2).

import (
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"marshal/internal/acpclient"
	"marshal/internal/app/tui/chrome"
	"marshal/internal/app/tui/glyph"
)

const (
	// floorStripCells is the stage strip's width: one cell per stage (D5).
	floorStripCells = 5

	// floorForCells and floorActionCells are the wait and action columns, fixed
	// at the widest they draw — "1h 30m" and "⏎ Review plans" — so every row's
	// strip, Now, For and key hint line up down the list.
	floorForCells    = 6
	floorActionCells = 14

	// The Floor's detail panel is bounded at every width, because it carries the
	// item's title and its Now line and nothing else until plan 3 fills it. The
	// list is what the person reads, so it takes the larger share.
	floorDetailMin = 24
	floorDetailMax = 44
	floorListMin   = 40
)

// floorColumnWidths splits the terminal between the Floor's list and its detail
// panel. The two columns share their boundary, as the agents layout's do.
func (m Model) floorColumnWidths() (left, right int) {
	right = clamp(m.width*34/100, floorDetailMin, floorDetailMax)
	if m.width-right < floorListMin {
		right = m.width - floorListMin
	}
	right = clamp(right, 1, m.width-1)
	return m.width - right, right
}

// floorScreen draws the Floor layout: the list or the timeline, the selected
// item's detail and the footer, which carries the factory's health line and, in
// the timeline, the span under its second cursor.
func (m Model) floorScreen() string {
	avail := m.height - footerRows
	left, right := m.floorColumnWidths()
	panel := m.panelFloorList(left, avail)
	if m.view == floorViewTimeline {
		panel = m.panelFloorTimeline(left, avail)
	}
	detail := m.panelFloorDetail(right, avail)

	body := joinColumns(splitLines(panel), left, splitLines(detail), right)
	lines := fitScreen(body, m.width, avail)
	lines = append(lines, m.footer(nil))
	return strings.Join(fitScreen(lines, m.width, m.height), "\n")
}

// floorListFocused reports whether the Floor's list is the focused panel. The
// Floor has two panels, so anything that is not the detail panel is the list.
func (m Model) floorListFocused() bool { return m.focus != focusRight }

// panelFloorList draws the Floor's attention list: a header per group, carrying
// its count, and one row per item — two rows below the fleet's wide width (D5).
// The cursor indexes the rows alone, so it never stops on a header, as the
// Agents panel's does not.
func (m Model) panelFloorList(outer, h int) string {
	focused := m.floorListFocused()
	f := m.state.Factory
	hints := m.grouping.title()
	switch {
	case f.Absent:
		// A host with no factory says so here, in the list, and not as an error:
		// an older daemon simply has no factory to show.
		return m.frame("Floor", "", []string{m.plain("this host has no factory")}, outer, h, focused)
	case !f.Loaded:
		return m.frame("Floor", hints, []string{m.connecting()}, outer, h, focused)
	}

	lines, rows := m.floorLines()
	if len(rows) == 0 {
		return m.frame("Floor", hints, []string{m.plain("nothing on the floor")}, outer, h, focused)
	}

	inner := max(outer-4, 1)
	body := make([]string, 0, len(lines)*2)
	focusLine := 0
	for _, ln := range lines {
		if ln.header {
			body = append(body, m.floorHeaderLine(ln.text, ln.count, inner))
			continue
		}
		if ln.row < 0 || ln.row >= len(rows) {
			continue
		}
		row := rows[ln.row]
		selected := row.Order.Item.ID == m.floorSelected
		if selected {
			focusLine = len(body)
		}
		body = append(body, m.floorRowLines(row, inner, selected)...)
	}
	if room := max(h-2, 0); room > 0 && len(body) > room {
		body = splitLines(chrome.ClipLines(body, focusLine, room, m.th))
	}
	return m.frame("Floor", hints, body, outer, h, focused)
}

// floorHeaderLine is one group's heading and its count, muting as every other
// unselectable line does.
func (m Model) floorHeaderLine(text string, count, inner int) string {
	label := text
	if count > 0 {
		label = text + " (" + strconv.Itoa(count) + ")"
	}
	return padTo(m.plain(cut(label, inner)), inner)
}

// floorRowLines renders one item's row: one line at the fleet's wide width, two
// below it (D5). Both forms carry the title, the five-cell stage strip, Now, For
// and the key hint for the row's action.
func (m Model) floorRowLines(row floorRow, inner int, selected bool) []string {
	title := floorTitleOf(row.Order)
	strip := m.floorStrip(row.Order.Stage)

	forLabel := row.ForLabel
	if forLabel == "" {
		forLabel = "–"
	}
	forLabel = cut(forLabel, floorForCells)
	// The wait is the person's own when the group says so, and it is drawn in
	// the warning colour then: the Studio's rows do the same, so a wait that is
	// an answer reads differently from one that is not.
	forCell := padLeft(m.mutedCell(forLabel), floorForCells)
	if row.Group == floorWaitYou {
		forCell = padLeft(m.warn(forLabel), floorForCells)
	}

	action := ""
	if row.Action != "" {
		action = "⏎ " + row.Action
	}
	actionCell := padTo(chrome.TertiaryStyle().Render(cut(action, floorActionCells)), floorActionCells)

	if m.width >= wideWidth {
		titleW, nowW := floorWideWidths(inner)
		segs := []string{
			padTo(m.plain(cut(title, titleW)), titleW), " ",
			strip, " ",
			padTo(m.plain(cut(row.NowLine, nowW)), nowW), " ",
			forCell, " ",
			actionCell,
		}
		return []string{padTo(m.joinSelection(segs, selected), inner)}
	}

	// Two rows below the fleet's wide width: the title beside its wait, then the
	// strip, what the item is doing and the key that opens it.
	titleW := max(inner-floorForCells-1, 1)
	head := []string{padTo(m.plain(cut(title, titleW)), titleW), " ", forCell}
	nowW := max(inner-2-floorStripCells-1-floorActionCells-1, 1)
	tail := []string{"  ", strip, " ", padTo(m.plain(cut(row.NowLine, nowW)), nowW), " ", actionCell}
	return []string{
		padTo(m.joinSelection(head, selected), inner),
		padTo(m.joinSelection(tail, selected), inner),
	}
}

// floorWideWidths splits a wide row's inner width between its title and its Now
// line: what is left once the stage strip, the wait and the action's key hint
// have their fixed cells.
func floorWideWidths(inner int) (titleW, nowW int) {
	slack := inner - floorStripCells - floorForCells - floorActionCells - 4
	if slack < 2 {
		slack = 2
	}
	titleW = max(slack*45/100, 1)
	nowW = max(slack-titleW, 1)
	return titleW, nowW
}

// floorStrip draws the five-cell stage strip: the stages the item has reached in
// the accent colour, the ones it has not muted.
func (m Model) floorStrip(stage floorStage) string {
	reached := int(stage) + 1
	var b strings.Builder
	for i := 0; i < floorStripCells; i++ {
		if i < reached {
			b.WriteString(m.accentCell(glyph.ProgressFull))
			continue
		}
		b.WriteString(m.mutedCell(glyph.ProgressEmpty))
	}
	return b.String()
}

// accentCell is one glyph in the accent colour, muted like every other value
// while the fleet is disconnected.
func (m Model) accentCell(g string) string {
	if m.dimmed {
		return m.mutedCell(g)
	}
	return lipgloss.NewStyle().Foreground(m.th.AccentSecondary).Render(g)
}

// panelFloorDetail draws the right panel: the selected item's title and its Now
// line, until plan 3 fills it with the item's own detail and actions.
func (m Model) panelFloorDetail(outer, h int) string {
	focused := m.focus == focusRight
	f := m.state.Factory
	switch {
	case f.Absent:
		return m.frame("Item", "", []string{m.plain("this host has no factory")}, outer, h, focused)
	case !f.Loaded:
		return m.frame("Item", "", []string{m.connecting()}, outer, h, focused)
	}
	row, ok := m.selectedFloorRow()
	if !ok {
		return m.frame("Item", "", []string{m.plain("no item selected")}, outer, h, focused)
	}
	inner := max(outer-4, 1)
	body := make([]string, 0, 6)
	for _, ln := range wrapText(floorTitleOf(row.Order), inner) {
		body = append(body, m.plain(ln))
	}
	body = append(body, "")
	// The Now line, in the right panel's key/value shape so it reads like every
	// other detail panel's values.
	width := max(inner-labelWidth, 8)
	for i, ln := range wrapText(row.NowLine, width) {
		if i == 0 {
			body = append(body, m.kv("now", ln))
			continue
		}
		body = append(body, m.plain(strings.Repeat(" ", labelWidth)+ln))
	}
	return m.frame("Item", "", body, outer, h, focused)
}

// floorFooter is the Floor layout's status line: the bridge and its connection,
// the factory's health line, the layout's keys, and the global hints.
//
// The health line answers "what needs me?" (factory-legibility D10), so it keeps
// its cells: when the keys and the health line cannot both fit, the keys yield —
// they are repeated in the help overlay, and the health line is not.
func (m Model) floorFooter() string {
	muted := lipgloss.NewStyle().Foreground(m.th.FGMuted)
	head := muted.Render(m.state.Server) + " " + m.connectionDot()
	if m.state.Conn != acpclient.FleetConnected && m.state.ConnErr != "" {
		head += " " + muted.Render(m.state.ConnErr)
	}
	health := m.floorHealthLine()

	// The g hint names what g does — the grouping it goes to — not the one on
	// screen, which the list's own header already carries. t names the view it
	// switches to, for the same reason.
	var keys string
	if m.view == floorViewTimeline {
		keys = "j/k item  ←/→ span  t list  F agents"
	} else {
		keys = "j/k move  g " + m.grouping.next().title() + "  t timeline  F agents"
	}
	if _, ok := m.selectedFloorRow(); ok {
		keys += "  ⏎ open"
	}
	// The span under the timeline's second cursor keeps its own cells: it is
	// what the person asked for by pressing ← or →, and it is repeated nowhere
	// else, while the keys are repeated in the help overlay.
	spanWords := ""
	if m.view == floorViewTimeline {
		if words, ok := m.floorSpanWords(); ok {
			spanWords = words
		}
	}
	hints := chrome.TertiaryStyle().Render("?help q quit")
	if status := m.statusText(); status != "" {
		// An action's failure keeps the hints' place, as it does in the agents
		// layout.
		hints = chrome.TertiaryStyle().Render(status)
		keys = ""
	}

	left := head
	if health != "" {
		left = head + "  " + muted.Render(health)
	}
	// fitsMiddle reports whether the footer can hold left, the middle and the
	// hints together: the health line keeps its cells before either of the
	// middle's own parts does (factory-legibility D10).
	fitsMiddle := func(middle string) bool {
		return ansi.StringWidth(left)+ansi.StringWidth(middle)+ansi.StringWidth(hints)+2 <= m.width
	}

	middle := ""
	// The span under the timeline's second cursor is what the person asked for
	// by pressing ← or →, and it is repeated nowhere else, while the keys are
	// repeated in the help overlay. So the span's words keep their cells before
	// the keys do: both where both fit, the span alone where only one does.
	if spanWords != "" {
		middle = "  " + chrome.TertiaryStyle().Render(spanWords)
		if keys != "" {
			if both := "  " + chrome.TertiaryStyle().Render(spanWords+"  "+keys); fitsMiddle(both) {
				middle = both
			}
		}
	} else if keys != "" {
		middle = "  " + chrome.TertiaryStyle().Render(keys)
	}
	if middle != "" && !fitsMiddle(middle) {
		middle = ""
	}
	room := m.width - ansi.StringWidth(middle) - ansi.StringWidth(hints) - 2
	if room < 1 && m.statusText() != "" {
		return padTo(cut(hints, m.width), m.width)
	}
	left = cut(left, max(room, 1))
	gap := m.width - ansi.StringWidth(left) - ansi.StringWidth(middle) - ansi.StringWidth(hints)
	line := left + middle + strings.Repeat(" ", max(gap, 1)) + hints
	return padTo(cut(line, m.width), m.width)
}

// connectionDot is the footer's connection glyph, in its colour: connected, down
// or still connecting.
func (m Model) connectionDot() string {
	dot, col := glyph.Waiting, m.th.StatusWarning
	switch m.state.Conn {
	case acpclient.FleetConnected:
		dot, col = glyph.Live, m.th.StatusSuccess
	case acpclient.FleetDown:
		dot, col = glyph.Error, m.th.StatusError
	}
	return lipgloss.NewStyle().Foreground(col).Render(dot)
}

// toggleLayout switches between the agents layout and the Floor (Floor D1). The
// choice is kept while the program runs, and the client is told so the factory
// is polled quickly only while the Floor is on screen (D6).
func (m *Model) toggleLayout() tea.Cmd {
	if m.layout == layoutFloor {
		m.layout = layoutAgents
		if m.focus != focusRight {
			m.focus = focusAgents
		}
	} else {
		m.layout = layoutFloor
		m.focus = focusAgents
		// An inline approval belongs to the agents layout's Activity tab; the
		// Floor has no place to answer it.
		m.closeAnswer()
		m.reconcileFloor()
	}
	if m.fleet != nil {
		m.fleet.ShowFloor(m.layout == layoutFloor)
		// Leaving the Floor stops the timeline's reads with it: the view is on
		// screen only as part of the Floor (D5, D6).
		m.showTimeline()
	}
	return nil
}

// setGrouping changes how the Floor's list is grouped and holds the selection
// across it.
func (m *Model) setGrouping(grouping floorGrouping) {
	m.grouping = grouping
	m.reconcileFloor()
}
