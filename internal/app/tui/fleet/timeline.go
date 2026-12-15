package fleet

// The Floor's Timeline view (Floor design D5, D8): each item's last twelve hours
// as a track of spans, grouped by programme, beside the item's own detail. `t`
// switches the Floor's left column between this and the attention list; the
// right column and the footer are the Floor's own.
//
// It is a port of the Studio's `app/lib/src/ui/floor/floor_timeline.dart` and
// the `TimeTrack` component it draws with: the same span kinds, the same
// colours by kind, the same twelve-hour window and the same programme groups.
// Like every other Floor screen it draws what the bridge served and infers no
// span from the gap between two timestamps (design D2): a stretch the journal
// does not account for is a gap, which is what "lost" means.

import (
	"image/color"
	"sort"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"marshal/internal/app/tui/chrome"
	"marshal/web/bridge/contract"
)

// floorView is which of the Floor's two views the left column draws.
type floorView int

const (
	floorViewList     floorView = iota // the attention list, in its grouping (D4)
	floorViewTimeline                  // each item's last twelve hours (D5)
)

const (
	// floorTimelineWindow is the window every row's track is drawn over, and
	// the twelve hours the bridge answers when no window is asked for: as the
	// Studio's Timeline opens.
	floorTimelineWindow = 12 * time.Hour
	// floorScaleStep is how often the axis is labelled: every three hours.
	floorScaleStep = 3 * time.Hour

	// floorTrackTitleMin and floorTrackTitleMax bound the title's column beside
	// a track, so the track keeps the larger share of a narrow panel and the
	// title does not run away with a wide one.
	floorTrackTitleMin = 12
	floorTrackTitleMax = 28
)

// The cells a track is drawn from. A span's kind is its colour; the glyph says
// how far the work got, so the track still reads with no colour at all: a filled
// block for a stretch that ended, a lighter block for one still running at the
// axis's right edge, a dotted block for work nothing has started, and a diamond
// for the moment an item merged.
const (
	floorTrackFill    = "█"
	floorTrackRunning = "▒"
	floorTrackQueued  = "░"
	floorTrackMerged  = "◆"
	floorTrackGap     = " "
)

// floorSpanMerged is the Studio's own span kind for the moment an item merged.
// The bridge's journal derives the six kinds of time an item spends; a merge is
// a moment in the item's record rather than a stretch of its journal, so both
// clients add it themselves.
const floorSpanMerged = "merged"

// floorTimeSpan is one stretch of an item's time as its row draws it.
type floorTimeSpan struct {
	Kind  string    // a contract.FactorySpan* kind, or floorSpanMerged
	Start time.Time // when the stretch began
	// End is when it ended, and is zero while the stretch is open: an open span
	// runs to the axis's right edge. A merged span is a moment, so its End is
	// its Start.
	End time.Time
}

// floorTimelineAxis is the window every track and the axis share: the twelve
// hours before now. A track never scrolls sideways, so this is the only control
// over the time scale (D8).
func (m Model) floorTimelineAxis() (since, until time.Time) {
	until = m.now()
	return until.Add(-floorTimelineWindow), until
}

// floorTimelineGroups is the Timeline view's rows: the same items the attention
// list holds, grouped by programme whatever the list's own grouping is, as the
// Studio's Timeline groups them (D5).
//
// Every item the list holds gets a row, as the plan's "one row per item" says,
// and an item whose journal holds nothing inside the window draws an empty
// track rather than going missing. The Studio's Timeline instead drops a row it
// merged before the window's start (floor-attention D8); the divergence is
// deliberate, and the tests pin it.
func (m Model) floorTimelineGroups() []floorListGroup {
	return floorListGroups(m.floorOrderList(), m.state.Factory.Statuses, groupProgramme, m.now())
}

// floorViewLines is the Floor's display list and its selectable rows as the
// view on screen builds them: the attention list in its grouping, or the
// timeline's rows by programme. The cursor indexes this view's rows, so a switch
// of view holds the selected item by id and moves the cursor to it.
func (m Model) floorViewLines() (lines []floorLine, rows []floorRow) {
	groups := m.floorGroups()
	if m.view == floorViewTimeline {
		groups = m.floorTimelineGroups()
	}
	return floorLinesOf(groups)
}

// floorLinesOf turns groups into the display list: each group's heading, then
// its rows, with the cursor indexing the rows alone so it never stops on a
// heading.
func floorLinesOf(groups []floorListGroup) (lines []floorLine, rows []floorRow) {
	for _, group := range groups {
		if len(group.Rows) == 0 {
			continue
		}
		lines = append(lines, floorLine{header: true, text: group.Title, count: group.Count(), row: -1})
		for _, row := range group.Rows {
			lines = append(lines, floorLine{row: len(rows)})
			rows = append(rows, row)
		}
	}
	return lines, rows
}

// toggleView switches the Floor's left column between the attention list and the
// timeline (D5), holding the selected item across the switch, and tells the
// client so each item's spans are read only while the timeline is on screen.
func (m *Model) toggleView() {
	if m.view == floorViewTimeline {
		m.view = floorViewList
	} else {
		m.view = floorViewTimeline
	}
	m.spanCursor = 0
	m.reconcileFloor()
	m.showTimeline()
}

// showTimeline tells the client whether the Timeline view is on screen, so the
// spans are read only while somebody is looking at them (D6).
func (m *Model) showTimeline() {
	if m.fleet == nil {
		return
	}
	m.fleet.ShowTimeline(m.layout == layoutFloor && m.view == floorViewTimeline)
}

// floorTimelineSpans is one row's spans: the stretches the bridge journalled for
// the item, clipped to the axis, and the merge instant the item's own record
// names. They are ordered by start, which is the order the second cursor walks.
func (m Model) floorTimelineSpans(row floorRow) []floorTimeSpan {
	since, until := m.floorTimelineAxis()
	spans := make([]floorTimeSpan, 0, 4)
	for _, span := range m.state.Factory.Timelines[row.Order.Item.ID].Spans {
		if span.Start.IsZero() || span.Start.After(until) {
			continue
		}
		// A stretch that ended before the window began is not on this axis at
		// all; one still open runs to the right edge.
		if !span.End.IsZero() && !span.End.After(since) {
			continue
		}
		spans = append(spans, floorTimeSpan{Kind: span.Kind, Start: span.Start, End: span.End})
	}
	if floorIsMerged(row.Order.Item) {
		// A merge is a moment, and it comes from the item's own record rather
		// than its journal: TimeTrack gives a zero-width span its minimum
		// visible width and paints this one's diamond at its start. An item
		// that has not merged gets no marker — its last activity is not a merge
		// (floorMergedAt falls back to it, so the test is merged-ness, as the
		// Studio's mergedAtOf makes it).
		if at := floorMergedAt(row.Order.Item); !at.IsZero() && !at.Before(since) && !at.After(until) {
			spans = append(spans, floorTimeSpan{Kind: floorSpanMerged, Start: at, End: at})
		}
	}
	sort.SliceStable(spans, func(i, j int) bool { return spans[i].Start.Before(spans[j].Start) })
	return spans
}

// floorSpanCursor is the second cursor's span: the index clamped to the selected
// row's spans, and whether there is one to name.
func (m Model) floorSpanCursor() (floorTimeSpan, bool) {
	row, ok := m.selectedFloorRow()
	if !ok {
		return floorTimeSpan{}, false
	}
	spans := m.floorTimelineSpans(row)
	if len(spans) == 0 {
		return floorTimeSpan{}, false
	}
	return spans[clamp(m.spanCursor, 0, len(spans)-1)], true
}

// moveFloorSpan walks the selected item's spans with the second cursor, which
// the status line reads out. Nothing else on the screen moves.
func (m *Model) moveFloorSpan(delta int) {
	row, ok := m.selectedFloorRow()
	if !ok {
		return
	}
	n := len(m.floorTimelineSpans(row))
	if n == 0 {
		m.spanCursor = 0
		return
	}
	m.spanCursor = clamp(m.spanCursor+delta, 0, n-1)
}

// floorSpanWords is the span under the second cursor in one sentence: its kind,
// when it ran, and for how long — the Studio's span tip, which a terminal has no
// hover for. An open span reads "to now".
func (m Model) floorSpanWords() (string, bool) {
	span, ok := m.floorSpanCursor()
	if !ok {
		return "", false
	}
	if span.Kind == floorSpanMerged {
		at := m.floorWallClock(span.Start)
		return "Merged, " + at, true
	}
	now := m.now()
	end, endLabel := span.End, "now"
	if span.End.IsZero() {
		end = now
	} else if !span.End.After(now) {
		endLabel = m.floorWallClock(span.End)
	} else {
		end = now
	}
	if end.Before(span.Start) {
		end = span.Start
	}
	return floorSpanKindWords(span.Kind) + ", " +
		m.floorWallClock(span.Start) + " to " + endLabel + ", " +
		floorSpanLength(end.Sub(span.Start)), true
}

// floorWallClock is at on the screen's own clock: the zone its now() reads, so a
// frame drawn against a pinned clock is pinned too. Production's clock is the
// local one, which is the wall clock the person reads their spans in.
func (m Model) floorWallClock(at time.Time) string {
	return floorClockLabel(at.In(m.now().Location()))
}

// floorSpanKindWords names a span's kind in the Studio's own words, including
// the kind a newer bridge added: that time is not work the screen can explain,
// so it reads as lost rather than disappearing.
func floorSpanKindWords(kind string) string {
	switch kind {
	case contract.FactorySpanWorking:
		return "Working"
	case contract.FactorySpanReviewing:
		return "Reviewing"
	case contract.FactorySpanChecks:
		return "Checks"
	case contract.FactorySpanPerson:
		return "Waiting on you"
	case contract.FactorySpanQueued:
		return "Queued"
	case floorSpanMerged:
		return "Merged"
	default:
		return "Lost"
	}
}

// floorSpanLength is how long a span ran: "0m", "45m", "1h 30m". A duration is
// not an age, so a just-started span says "0m" rather than "now".
func floorSpanLength(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "0m"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + "m"
	}
	hours, minutes := int(d.Hours()), int(d.Minutes())%60
	if minutes == 0 {
		return strconv.Itoa(hours) + "h"
	}
	return strconv.Itoa(hours) + "h " + strconv.Itoa(minutes) + "m"
}

// floorSpanColour is a span kind's colour, as the Studio's TimeTrack paints it:
// work is the live accent, a review the neutral data mark, checks and queued
// work the muted greys, a person's wait the warning, lost time the error, and
// the merge the success colour. An unknown kind is drawn as lost, so time the
// bridge can explain and this screen cannot is never invisible.
func (m Model) floorSpanColour(kind string) color.Color {
	switch kind {
	case contract.FactorySpanWorking:
		return m.th.AccentSecondary
	case contract.FactorySpanReviewing:
		return m.th.FGDefault
	case contract.FactorySpanChecks:
		return m.th.FGMuted
	case contract.FactorySpanPerson:
		return m.th.StatusWarning
	case contract.FactorySpanQueued:
		return m.th.BorderMuted
	case floorSpanMerged:
		return m.th.StatusSuccess
	default:
		return m.th.StatusError
	}
}

// floorSpanGlyph is one span's cell: the kind's glyph, and the lighter block a
// span still running is drawn in.
func floorSpanGlyph(kind string, running bool) string {
	switch {
	case kind == floorSpanMerged:
		return floorTrackMerged
	case kind == contract.FactorySpanQueued:
		return floorTrackQueued
	case running:
		return floorTrackRunning
	default:
		return floorTrackFill
	}
}

// floorTrack draws one row's spans across cells, from the axis's left edge to its
// right one. Each span fills the cells its stretch covers, an open span runs to
// the right edge, and the cells no span covers stay a gap — the time nothing
// accounts for.
//
// The span under the second cursor is drawn reversed, so the person can see
// which span the status line is naming.
func (m Model) floorTrack(spans []floorTimeSpan, cells int, selected int, since, until time.Time) string {
	if cells <= 0 {
		return ""
	}
	kinds := make([]string, cells)
	glyphs := make([]string, cells)
	cursors := make([]bool, cells)
	for i := range glyphs {
		glyphs[i] = floorTrackGap
	}
	total := until.Sub(since)
	if total <= 0 {
		return strings.Repeat(floorTrackGap, cells)
	}

	// col is where an instant sits on the axis: the left edge is 0 and the
	// right one is the whole track, so a span that reaches "now" fills it.
	col := func(at time.Time) int {
		return clamp(int(int64(cells)*int64(at.Sub(since))/int64(total)), 0, cells)
	}

	for i, span := range spans {
		start := clamp(col(span.Start), 0, cells-1)
		end := cells
		if !span.End.IsZero() {
			end = clamp(col(span.End), start, cells)
		}
		if end <= start {
			// A moment still gets a cell: a merge the person cannot see is a
			// merge the screen did not report.
			end = start + 1
		}
		glyph := floorSpanGlyph(span.Kind, span.End.IsZero() && span.Kind != floorSpanMerged)
		for c := start; c < end; c++ {
			// A later span wins the cell it overlaps: both clients draw the
			// journal's order, and a step's own cells are what it was doing.
			kinds[c], glyphs[c] = span.Kind, glyph
			cursors[c] = i == selected
		}
	}

	var b strings.Builder
	for i := 0; i < cells; {
		j := i
		for j < cells && kinds[j] == kinds[i] && glyphs[j] == glyphs[i] && cursors[j] == cursors[i] {
			j++
		}
		b.WriteString(m.floorTrackCellStyle(kinds[i], cursors[i]).Render(strings.Repeat(glyphs[i], j-i)))
		i = j
	}
	return b.String()
}

// floorTrackCellStyle is a run of one span's cells, in its kind's colour: muted
// while the fleet is not connected, as every other value is, and reversed while
// it is the span the second cursor names. A gap has no colour of its own.
func (m Model) floorTrackCellStyle(kind string, cursor bool) lipgloss.Style {
	if kind == "" {
		return lipgloss.NewStyle()
	}
	colour := m.th.FGMuted
	if !m.dimmed {
		colour = m.floorSpanColour(kind)
	}
	style := lipgloss.NewStyle().Foreground(colour)
	if cursor {
		style = style.Reverse(true)
	}
	return style
}

// floorScale is the time scale above the tracks: a tick every three hours, and
// its clock time where the fit allows. Where two labels would collide the later
// one is left out, so a narrow panel still says when the window starts and ends
// rather than overwriting one label with the next.
func (m Model) floorScale(cells int, since, until time.Time) string {
	if cells <= 0 {
		return ""
	}
	line := make([]rune, cells)
	for i := range line {
		line[i] = ' '
	}

	type tick struct {
		col   int
		label string
	}
	var ticks []tick
	window := until.Sub(since)
	for at := since; !at.After(until); at = at.Add(floorScaleStep) {
		col := 0
		if window > 0 {
			col = clamp(int(int64(cells)*int64(at.Sub(since))/int64(window)), 0, cells-1)
		}
		line[col] = '┊'
		ticks = append(ticks, tick{col: col, label: m.floorWallClock(at)})
	}
	// The right edge is "now" rather than a clock time: the last label names
	// where every open span ends.
	if len(ticks) > 0 {
		ticks[len(ticks)-1].label = "now"
	}

	next := 0
	for _, t := range ticks {
		width := len([]rune(t.label))
		start := clamp(t.col-width/2, 0, max(cells-width, 0))
		if start < next {
			continue
		}
		for i, r := range []rune(t.label) {
			if start+i < cells {
				line[start+i] = r
			}
		}
		next = start + width + 1
	}
	return lipgloss.NewStyle().Foreground(m.th.FGMuted).Render(string(line))
}

// panelFloorTimeline draws the Timeline view: the time scale, then each
// programme's rows, one per item — its title cut to fit on the left and its
// track running to the panel's right edge, or below the fleet's wide width with
// the title on a line of its own because a track squeezed beside a title says
// nothing at 80 columns (D5).
func (m Model) panelFloorTimeline(outer, h int) string {
	focused := m.floorListFocused()
	f := m.state.Factory
	switch {
	case f.Absent:
		return m.frame("Timeline", "", []string{m.plain("this host has no factory")}, outer, h, focused)
	case !f.Loaded:
		return m.frame("Timeline", "", []string{m.connecting()}, outer, h, focused)
	}
	if f.Timelines == nil {
		// The spans are read on the first poll after the view opens: a bare
		// axis with no words would ask the person to wait without saying so.
		return m.frame("Timeline", m.floorTimelineHint(), []string{m.connecting()}, outer, h, focused)
	}

	lines, rows := m.floorViewLines()
	inner := max(outer-4, 1)
	if len(rows) == 0 {
		return m.frame("Timeline", m.floorTimelineHint(), []string{m.plain("nothing on the floor")}, outer, h, focused)
	}

	since, until := m.floorTimelineAxis()
	wide := m.width >= wideWidth
	titleCells := 0
	if wide {
		titleCells = clamp(inner*30/100, floorTrackTitleMin, floorTrackTitleMax)
	}
	trackCells := inner
	if wide {
		trackCells = max(inner-titleCells-1, 1)
	}

	body := make([]string, 0, len(lines)*2)
	// The scale sits above the tracks it measures: beside the titles at the
	// fleet's wide width, and across the panel below it, where the tracks run
	// the full width.
	scale := m.floorScale(trackCells, since, until)
	if wide {
		body = append(body, cut(strings.Repeat(" ", titleCells+1)+scale, inner))
	} else {
		body = append(body, padTo(scale, inner))
	}
	body = append(body, "")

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
		spans := m.floorTimelineSpans(row)
		cursor := -1
		if selected {
			cursor = clamp(m.spanCursor, 0, max(len(spans)-1, 0))
			if len(spans) == 0 {
				cursor = -1
			}
		}
		track := m.floorTrack(spans, trackCells, cursor, since, until)
		title := cut(floorTitleOf(row.Order), titleCells)
		if wide {
			head := []string{padTo(m.plain(title), titleCells), " ", track}
			body = append(body, padTo(m.joinSelection(head, selected), inner))
			continue
		}
		// Below the fleet's wide width the title takes a line of its own and
		// the track runs the full width (D5).
		body = append(body, padTo(m.joinSelection([]string{m.plain(cut(floorTitleOf(row.Order), inner))}, selected), inner))
		body = append(body, padTo(m.joinSelection([]string{track}, selected), inner))
	}

	if room := max(h-2, 0); room > 0 && len(body) > room {
		body = splitLines(chrome.ClipLines(body, focusLine, room, m.th))
	}
	return m.frame("Timeline", m.floorTimelineHint(), body, outer, h, focused)
}

// floorTimelineHint is the panel's header hint: the window every track is drawn
// over, which is the one thing the view controls.
func (m Model) floorTimelineHint() string {
	return floorSpanLength(floorTimelineWindow)
}
