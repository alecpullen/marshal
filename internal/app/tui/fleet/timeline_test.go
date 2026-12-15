package fleet

// The Timeline view's screen tests (Floor plan 5, task 3): golden-text frames at
// the wide and narrow widths over a factory with mixed spans, an item whose
// journal holds nothing, and the second cursor on a span; then the keys, the
// scale and the track's own rules.

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"marshal/web/bridge/contract"
)

// floorSceneTimelines is the spans the bridge journalled for the Floor scene's
// items, over the timeline's twelve-hour window: a person's open wait, work that
// ran and stopped, a stretch nothing accounted for, checks, and a merge the item
// record names rather than the journal.
//
// item-second has no entry at all: an item whose journal holds nothing yet is
// drawn as a row with an empty track, not as a row that is missing.
func floorSceneTimelines() map[string]contract.FactoryTimeline {
	at := func(d time.Duration) time.Time { return fleetNow.Add(-d) }
	since, until := at(floorTimelineWindow), fleetNow
	span := func(kind string, start, end time.Duration) contract.FactoryTimelineSpan {
		return contract.FactoryTimelineSpan{Kind: kind, Start: at(start), End: at(end)}
	}
	open := func(kind string, start time.Duration) contract.FactoryTimelineSpan {
		return contract.FactoryTimelineSpan{Kind: kind, Start: at(start)}
	}
	return map[string]contract.FactoryTimeline{
		"item-you": {
			ItemID: "item-you", Since: since, Until: until,
			Spans: []contract.FactoryTimelineSpan{
				span(contract.FactorySpanQueued, 8*time.Hour, 6*time.Hour),
				span(contract.FactorySpanWorking, 6*time.Hour, 3*time.Hour),
				open(contract.FactorySpanPerson, 3*time.Hour),
			},
		},
		"item-working": {
			ItemID: "item-working", Since: since, Until: until,
			Spans: []contract.FactoryTimelineSpan{
				span(contract.FactorySpanLost, 3*time.Hour, 2*time.Hour),
				open(contract.FactorySpanWorking, 90*time.Minute),
			},
		},
		"item-checks": {
			ItemID: "item-checks", Since: since, Until: until,
			Spans: []contract.FactoryTimelineSpan{
				span(contract.FactorySpanQueued, 6*time.Hour, 5*time.Hour),
				span(contract.FactorySpanChecks, 5*time.Hour, 4*time.Hour),
				span(contract.FactorySpanWorking, 4*time.Hour, 3*time.Hour),
				open(contract.FactorySpanChecks, 20*time.Minute),
			},
		},
		"item-ready": {
			ItemID: "item-ready", Since: since, Until: until,
			Spans: []contract.FactoryTimelineSpan{
				span(contract.FactorySpanReviewing, 5*time.Hour, 4*time.Hour),
				open(contract.FactorySpanPerson, 45*time.Minute),
			},
		},
		"item-merged": {
			ItemID: "item-merged", Since: since, Until: until,
			Spans: []contract.FactoryTimelineSpan{
				span(contract.FactorySpanWorking, 5*time.Hour, 4*time.Hour+30*time.Minute),
			},
		},
	}
}

// timelineGoldens is the frames the plan asks for: mixed spans at the wide and
// narrow widths, the narrow one below the fleet's wide width so the title sits
// above its track, and the second cursor held on one span.
func timelineGoldens() []floorGolden {
	return []floorGolden{
		{name: "floor-timeline-140x40", width: 140, height: 40, timeline: true},
		{name: "floor-timeline-80x24", width: 80, height: 24, timeline: true},
		{name: "floor-timeline-140x40-span", width: 140, height: 40, timeline: true,
			selectItem: "item-checks", spans: 2},
	}
}

// TestTheTimelineViewMatchesItsGoldens pins every frame and checks that none of
// them overflows its terminal.
func TestTheTimelineViewMatchesItsGoldens(t *testing.T) {
	for _, sc := range timelineGoldens() {
		t.Run(sc.name, func(t *testing.T) {
			got := renderFloor(t, sc)
			for i, line := range strings.Split(got, "\n") {
				if n := ansi.StringWidth(line); n > sc.width {
					t.Errorf("line %d is %d cells, wider than the terminal's %d: %q", i+1, n, sc.width, ansi.Strip(line))
				}
			}
			if lines := strings.Count(got, "\n") + 1; lines > sc.height {
				t.Errorf("render is %d rows, taller than the terminal's %d", lines, sc.height)
			}
			checkGolden(t, sc.name, got)
		})
	}
}

// TestTTogglesTheTimelineAndTellsTheClient pins task 2's first line: t switches
// the Floor between its list and its timeline, and the client is told so the
// spans are read only while the timeline is on screen (D5, D6).
func TestTTogglesTheTimelineAndTellsTheClient(t *testing.T) {
	sc := floorGolden{name: "floor-timeline-100x30", width: 100, height: 30, timeline: true}
	f := newFakeFleet()
	f.state = floorSceneState(sc)
	m := New(f, WithNow(func() time.Time { return fleetNow }))
	m = deliver(t, m)
	m, _ = press(t, m, tea.KeyPressMsg{Code: 'F', Text: "F"})
	next, _ := m.Update(tea.WindowSizeMsg{Width: sc.width, Height: sc.height})
	m = next.(Model)

	if m.view != floorViewList {
		t.Fatalf("the Floor opens on view %v, want its list", m.view)
	}
	// Entering the Floor tells the client at once: the Floor opens on its list,
	// so the spans are not on screen and nothing is read for them.
	if got := lastTimelineShowing(f); got == nil || *got {
		t.Fatalf("timeline showings after entering the Floor = %v, want a false", f.timelineShowings)
	}

	m, _ = press(t, m, tea.KeyPressMsg{Code: 't', Text: "t"})
	if m.view != floorViewTimeline {
		t.Fatalf("after t the view is %v, want the timeline", m.view)
	}
	if got := lastTimelineShowing(f); got == nil || !*got {
		t.Fatalf("timeline showings after t = %v, want a true", f.timelineShowings)
	}

	m, _ = press(t, m, tea.KeyPressMsg{Code: 't', Text: "t"})
	if m.view != floorViewList {
		t.Fatalf("after two t presses the view is %v, want the list", m.view)
	}
	if got := lastTimelineShowing(f); got == nil || *got {
		t.Fatalf("timeline showings after two presses = %v, want a false", f.timelineShowings)
	}

	// Leaving the Floor stops the spans with it, whatever view it was left on:
	// the timeline is on screen only as part of the Floor.
	m, _ = press(t, m, tea.KeyPressMsg{Code: 't', Text: "t"})
	m, _ = press(t, m, tea.KeyPressMsg{Code: 'F', Text: "F"})
	if got := lastTimelineShowing(f); got == nil || *got {
		t.Fatalf("timeline showings after leaving the Floor = %v, want a final false", f.timelineShowings)
	}
}

// lastTimelineShowing is the last thing the client was told about the timeline,
// or nil when it was told nothing at all.
func lastTimelineShowing(f *fakeFleet) *bool {
	if len(f.timelineShowings) == 0 {
		return nil
	}
	last := f.timelineShowings[len(f.timelineShowings)-1]
	return &last
}

// TestTDoesNothingInTheAgentsLayout: the timeline belongs to the Floor, so t
// leaves the agents layout alone rather than switching a view nobody can see.
func TestTDoesNothingInTheAgentsLayout(t *testing.T) {
	sc := floorGolden{name: "floor-timeline-100x30", width: 100, height: 30, timeline: true}
	f := newFakeFleet()
	f.state = floorSceneState(sc)
	m := New(f, WithNow(func() time.Time { return fleetNow }))
	m = deliver(t, m)

	m, _ = press(t, m, tea.KeyPressMsg{Code: 't', Text: "t"})
	if m.view != floorViewList {
		t.Errorf("view = %v after t in the agents layout, want the list", m.view)
	}
	if got := f.timelineShowings; len(got) != 0 {
		t.Errorf("timeline showings = %v, want none: the agents layout has no timeline", got)
	}
}

// TestTheTimelineCursorWalksItemsThenSpans pins the two cursors: j and k move
// between items, which resets the second cursor, and ← and → walk the selected
// item's spans without moving the item.
func TestTheTimelineCursorWalksItemsThenSpans(t *testing.T) {
	m := timelineModel(t, 140, 40)

	first := m.floorSelected
	m, _ = press(t, m, tea.KeyPressMsg{Code: 'j', Text: "j"})
	if m.floorSelected == first {
		t.Fatalf("j did not move the item cursor off %q", first)
	}
	if m.spanCursor != 0 {
		t.Errorf("span cursor = %d after moving the item, want 0", m.spanCursor)
	}

	// item-checks holds four spans, so → walks them and stops at the last.
	m = selectFloorItem(t, m, "item-checks")
	for i := 0; i < 6; i++ {
		m, _ = press(t, m, tea.KeyPressMsg{Code: tea.KeyRight})
	}
	if m.spanCursor != 3 {
		t.Errorf("span cursor = %d after six →, want the last of item-checks' four spans", m.spanCursor)
	}
	if m.floorSelected != "item-checks" {
		t.Errorf("the item cursor moved to %q while walking spans", m.floorSelected)
	}
	m, _ = press(t, m, tea.KeyPressMsg{Code: tea.KeyRight})
	if m.spanCursor != 3 {
		t.Errorf("span cursor = %d past the last span, want 3", m.spanCursor)
	}
	for i := 0; i < 6; i++ {
		m, _ = press(t, m, tea.KeyPressMsg{Code: tea.KeyLeft})
	}
	if m.spanCursor != 0 {
		t.Errorf("span cursor = %d after six ←, want 0", m.spanCursor)
	}

	// An item with no journalled spans has nothing to name, and the second
	// cursor has nowhere to go.
	m = selectFloorItem(t, m, "item-second")
	if _, ok := m.floorSpanWords(); ok {
		t.Errorf("item-second names a span: %v", m.floorspanWordsForTest())
	}
	m, _ = press(t, m, tea.KeyPressMsg{Code: tea.KeyRight})
	if m.spanCursor != 0 {
		t.Errorf("span cursor = %d on an item with no spans, want 0", m.spanCursor)
	}
}

// floorSpanWordsForTest is the second cursor's words, for a failure message.
func (m Model) floorspanWordsForTest() string {
	words, ok := m.floorSpanWords()
	if !ok {
		return "none"
	}
	return words
}

// TestTheTimelineSpanWordsNameKindAndTimes pins the status line's read-out: the
// span's kind, its times and how long it ran, with an open span running to now.
func TestTheTimelineSpanWordsNameKindAndTimes(t *testing.T) {
	m := timelineModel(t, 140, 40)

	cases := []struct {
		item   string
		spans  int
		expect string
	}{
		// item-you: queued 6h→8h ago, working 6h→3h ago, then an open wait.
		{item: "item-you", spans: 1, expect: "Working, 16:13 to 19:13, 3h"},
		{item: "item-you", spans: 2, expect: "Waiting on you, 19:13 to now, 3h"},
		// item-checks: the merge's own row is not here; its spans are queued,
		// checks, working, then checks again.
		{item: "item-checks", spans: 0, expect: "Queued, 16:13 to 17:13, 1h"},
		{item: "item-checks", spans: 2, expect: "Working, 18:13 to 19:13, 1h"},
	}
	for _, tc := range cases {
		m = selectFloorItem(t, m, tc.item)
		for i := 0; i < tc.spans; i++ {
			m, _ = press(t, m, tea.KeyPressMsg{Code: tea.KeyRight})
		}
		got, ok := m.floorSpanWords()
		if !ok {
			t.Fatalf("%s span %d: no span under the second cursor", tc.item, tc.spans)
		}
		if got != tc.expect {
			t.Errorf("%s span %d = %q, want %q", tc.item, tc.spans, got, tc.expect)
		}
		for m.spanCursor > 0 {
			m, _ = press(t, m, tea.KeyPressMsg{Code: tea.KeyLeft})
		}
	}
}

// TestTheTimelineDrawsAMergeAsAMoment: the merge is the item's own record rather
// than a stretch of its journal, and it is drawn as one cell.
func TestTheTimelineDrawsAMergeAsAMoment(t *testing.T) {
	m := timelineModel(t, 140, 40)
	m = selectFloorItem(t, m, "item-merged")

	spans := m.floorTimelineSpans(m.mustFloorRow(t, "item-merged"))
	if len(spans) != 2 {
		t.Fatalf("item-merged spans = %+v, want its working stretch and its merge", spans)
	}
	merged := spans[len(spans)-1]
	if merged.Kind != floorSpanMerged {
		t.Fatalf("last span kind = %q, want the merge", merged.Kind)
	}
	if !merged.Start.Equal(merged.End) {
		t.Errorf("the merge runs %s to %s, want a moment", merged.Start, merged.End)
	}

	since, until := m.floorTimelineAxis()
	track := m.floorTrack(spans, 48, -1, since, until)
	if got := strings.Count(ansi.Strip(track), floorTrackMerged); got != 1 {
		t.Errorf("track holds %d merge marks, want 1: %q", got, ansi.Strip(track))
	}
	// The second cursor starts on the item's first span, so the merge is named
	// once → has walked past the working stretch to it.
	if words, _ := m.floorSpanWords(); words != "Working, "+m.floorWallClock(since.Add(7*time.Hour))+" to "+m.floorWallClock(since.Add(7*time.Hour+30*time.Minute))+", 30m" {
		t.Fatalf("first span words = %q, want the working stretch", words)
	}
	m, _ = press(t, m, tea.KeyPressMsg{Code: tea.KeyRight})
	if words, _ := m.floorSpanWords(); words != "Merged, "+m.floorWallClock(merged.Start) {
		t.Errorf("merge words = %q, want the merge named once", words)
	}
}

// mustFloorRow is the named item's row, failing when the scene does not hold it.
func (m Model) mustFloorRow(t *testing.T, id string) floorRow {
	t.Helper()
	_, rows := m.floorViewLines()
	for _, row := range rows {
		if row.Order.Item.ID == id {
			return row
		}
	}
	t.Fatalf("no Floor row for %q", id)
	return floorRow{}
}

// TestTheTimelineTrackFillsAndGaps pins the track's own rules: a finished span
// fills its cells, an open one is drawn lighter to the right edge, a merge is one
// cell, and an item with no spans is a track of gaps.
func TestTheTimelineTrackFillsAndGaps(t *testing.T) {
	m := timelineModel(t, 140, 40)
	since, until := m.floorTimelineAxis()
	plain := func(s string) string { return ansi.Strip(s) }

	// An item whose journal holds nothing draws no cell at all.
	empty := m.floorTrack(nil, 12, -1, since, until)
	if plain(empty) != strings.Repeat(floorTrackGap, 12) {
		t.Errorf("a track with no spans = %q, want 12 gaps", plain(empty))
	}

	// A stretch across the whole window fills it; an open one is the lighter
	// block, and reaches the right edge.
	closed := m.floorTrack([]floorTimeSpan{{Kind: contract.FactorySpanWorking, Start: since, End: until}}, 8, -1, since, until)
	if plain(closed) != strings.Repeat(floorTrackFill, 8) {
		t.Errorf("a closed span = %q, want 8 filled blocks", plain(closed))
	}
	open := m.floorTrack([]floorTimeSpan{{Kind: contract.FactorySpanWorking, Start: until.Add(-time.Hour)}}, 8, -1, since, until)
	if got := plain(open); !strings.HasSuffix(got, floorTrackRunning) || strings.Contains(got, floorTrackFill) {
		t.Errorf("an open span = %q, want only the lighter block at the right edge", got)
	}

	// A queued span is drawn as the dotted block, so the kinds differ by shape
	// as well as by colour.
	queued := m.floorTrack([]floorTimeSpan{{Kind: contract.FactorySpanQueued, Start: since, End: until}}, 4, -1, since, until)
	if plain(queued) != strings.Repeat(floorTrackQueued, 4) {
		t.Errorf("a queued span = %q, want 4 dotted blocks", plain(queued))
	}

	// The span under the second cursor is drawn in the same glyphs, so the
	// golden and a no-colour terminal still read it.
	cursor := m.floorTrack([]floorTimeSpan{{Kind: contract.FactorySpanWorking, Start: since, End: until}}, 4, 0, since, until)
	if plain(cursor) != strings.Repeat(floorTrackFill, 4) {
		t.Errorf("a cursored span = %q, want the same 4 blocks", plain(cursor))
	}
	if cursor == closed {
		t.Error("the cursored span is drawn identically to an unselected one")
	}
}

// TestTheTimelineScaleMarksEveryThreeHours pins the header: a labelled tick
// every three hours over the window, and "now" at its right edge.
func TestTheTimelineScaleMarksEveryThreeHours(t *testing.T) {
	m := timelineModel(t, 140, 40)
	since, until := m.floorTimelineAxis()

	if got := until.Sub(since); got != floorTimelineWindow {
		t.Fatalf("axis = %s, want the twelve-hour window", got)
	}

	scale := ansi.Strip(m.floorScale(200, since, until))
	if got := ansi.StringWidth(scale); got != 200 {
		t.Errorf("scale is %d cells, want the 200 it was drawn over", got)
	}
	for _, label := range []string{
		m.floorWallClock(since),
		m.floorWallClock(since.Add(3 * time.Hour)),
		m.floorWallClock(since.Add(6 * time.Hour)),
		m.floorWallClock(since.Add(9 * time.Hour)),
		"now",
	} {
		if !strings.Contains(scale, label) {
			t.Errorf("scale %q is missing the %q label", scale, label)
		}
	}
	// The labels sit where their ticks are: the window's start at the left, and
	// now at the right.
	if !strings.HasPrefix(scale, m.floorWallClock(since)) {
		t.Errorf("scale %q does not start with the window's first label", scale)
	}
	if got := strings.Index(scale, "now"); got < 190 {
		t.Errorf("the now label sits at %d, want the right edge", got)
	}
}

// TestTheTimelineNarrowFormPutsTheTitleAboveItsTrack pins D5's width rule: at
// and above the fleet's wide width the title sits beside its track, and below it
// the title takes a line of its own.
func TestTheTimelineNarrowFormPutsTheTitleAboveItsTrack(t *testing.T) {
	wide := timelineModel(t, wideWidth, 40)
	if got := wide.View().Content; !strings.Contains(got, "Draft the queue view") {
		t.Errorf("the wide timeline does not name its items:\n%s", got)
	}

	// The wide form puts the title beside its track, on the same line.
	wideLines := strings.Split(ansi.Strip(wide.View().Content), "\n")
	beside := false
	for _, line := range wideLines {
		if strings.Contains(line, "Draft the queue view") &&
			strings.ContainsAny(line, floorTrackFill+floorTrackRunning+floorTrackQueued) {
			beside = true
			break
		}
	}
	if !beside {
		t.Errorf("at %d columns no title sits beside its track:\n%s", wideWidth, wide.View().Content)
	}

	narrow := timelineModel(t, wideWidth-10, 40)
	lines := strings.Split(ansi.Strip(narrow.View().Content), "\n")
	// Below the wide width the title's line carries no track cells and the
	// line under it does: that is the title above its own track, rather than
	// beside one. (The whole terminal line is checked, because the Floor draws
	// the item's own detail beside it.)
	above := false
	for i := 0; i+1 < len(lines); i++ {
		if !strings.Contains(lines[i], "Draft the queue view") {
			continue
		}
		if strings.ContainsAny(lines[i], floorTrackFill+floorTrackRunning+floorTrackQueued) {
			continue
		}
		if strings.ContainsAny(lines[i+1], floorTrackFill+floorTrackRunning+floorTrackQueued) {
			above = true
			break
		}
	}
	if !above {
		t.Errorf("below the wide width no track sits under its item's title:\n%s", narrow.View().Content)
	}
}

// timelineModel is the Floor's Timeline view at a size, on the fixed clock, with
// the scene's spans and no goldens involved.
func timelineModel(t *testing.T, width, height int) Model {
	t.Helper()
	sc := floorGolden{name: "timeline-model", width: width, height: height, timeline: true}
	return floorModel(t, sc)
}
