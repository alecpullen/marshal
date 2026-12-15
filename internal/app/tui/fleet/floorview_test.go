package fleet

// The Floor layout's screen tests (Floor plan 2, task 3): golden-text frames at
// the wide, narrow and minimum widths for each grouping, an empty factory and a
// host with no factory, and key tests for F, g, the cursor across group headers
// and zoom.

import (
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"marshal/internal/acpclient"
	"marshal/web/bridge/contract"
)

// floorGolden is one Floor frame: its size, its grouping, and the scene it pins.
type floorGolden struct {
	name          string
	width, height int
	grouping      floorGrouping
	// empty renders a loaded factory with no items in it.
	empty bool
	// absent renders a host that has no factory at all.
	absent bool
	// down renders the scene with the connection down.
	down bool
	// timeline renders the Floor's Timeline view instead of its list, and
	// timeline holds the spans the bridge journalled for the scene's items.
	timeline bool
	// selectItem, when set, is the item the frame selects before it is drawn.
	selectItem string
	// spans is how many times the frame presses → before it is drawn, walking
	// the timeline's second cursor over the selected item's spans.
	spans int
	// workers opens the workers section with w (plan 4 task 1).
	workers bool
	// parked opens the section's parked group with p.
	parked bool
	// health shows the factory's health in the right panel with h (plan 4
	// task 2).
	health bool
	// colour renders with the terminal's palette instead of NO_COLOR, so a test
	// can pin a tint the text goldens cannot carry.
	colour bool
}

// floorGoldens is the three widths the plan asks for — wide, narrow and the
// minimum — for each of the three groupings, then the two degenerate factories.
// The workers section is pinned closed in all of them, and opened, opened with
// parked sessions and asked for the health panel at the wide and narrow widths
// (plan 4 task 3).
func floorGoldens() []floorGolden {
	frames := []floorGolden{
		{name: "floor-140x40", width: 140, height: 40},
		{name: "floor-100x30", width: 100, height: 30},
		{name: "floor-80x24", width: 80, height: 24},
	}
	groupings := []floorGrouping{groupWaitingOn, groupProgramme, groupStage}
	var out []floorGolden
	for _, frame := range frames {
		for _, grouping := range groupings {
			sc := frame
			sc.grouping = grouping
			if grouping != groupWaitingOn {
				sc.name = sc.name + "-" + grouping.String()
			}
			out = append(out, sc)
		}
	}
	out = append(out,
		floorGolden{name: "floor-100x30-empty", width: 100, height: 30, empty: true},
		floorGolden{name: "floor-100x30-absent", width: 100, height: 30, absent: true},
		floorGolden{name: "floor-100x30-down", width: 100, height: 30, down: true},
	)
	for _, size := range [][2]int{{140, 40}, {100, 30}, {80, 24}} {
		width, height := size[0], size[1]
		base := "floor-" + strconv.Itoa(width) + "x" + strconv.Itoa(height)
		out = append(out,
			floorGolden{name: base + "-workers", width: width, height: height, workers: true},
			floorGolden{name: base + "-parked", width: width, height: height, workers: true, parked: true},
			floorGolden{name: base + "-health", width: width, height: height, health: true},
		)
	}
	return out
}

// floorSceneItems is the factory the Floor frames are drawn over: an item for
// each group, a programme of two, and one merged today.
func floorSceneItems() []contract.FactoryItemSummary {
	at := func(d time.Duration) time.Time { return fleetNow.Add(-d) }
	item := func(id, title, state, stage string) contract.FactoryItemSummary {
		return contract.FactoryItemSummary{
			ID:          id,
			Title:       title,
			State:       state,
			Stage:       stage,
			RepoID:      "repo-1",
			ProjectRoot: "/repo/marshal",
			HostID:      "local",
			CreatedAt:   at(48 * time.Hour),
			ApprovedAt:  at(30 * time.Hour),
			UpdatedAt:   at(2 * time.Hour),
		}
	}
	you := item("item-you", "Draft the queue view", "draft", "plan")
	you.Decision = &contract.FactoryDecision{
		ID:        "dec-1",
		Kind:      "question",
		Question:  "Ship the plan?",
		EffectID:  "effect-1",
		CreatedAt: at(3 * time.Hour),
	}
	you.Submission = &contract.FactorySubmissionRef{ID: "sub-1", Title: "The queue spec", Position: 1, Size: 2}
	you.Rank = "a1"
	// A planner parked on the draft: its item waits on the person, so the parked
	// group lists it first.
	you.Workers = []contract.FactoryWorker{{
		AgentID: "w-planner", Role: "planner", SpawnEffectID: "effect-1",
		SessionID: "sess-plan", Parked: true,
	}}

	second := item("item-second", "Build the queue view", "queued", "plan")
	second.Needs = []string{"item-you"}
	second.Submission = &contract.FactorySubmissionRef{ID: "sub-1", Title: "The queue spec", Position: 2, Size: 2}
	second.Rank = "a2"
	second.ApprovedAt = at(29 * time.Hour)
	second.Workers = []contract.FactoryWorker{{
		AgentID: "w-impl-2", Role: "implementer", SpawnEffectID: "effect-2",
		SessionID: "sess-impl-2", Parked: true,
	}}

	working := item("item-working", "Land the queue view", "implementing", "implement")
	working.Rank = "a3"
	// The implementer running on it: an order's worker, timed from its spawn
	// effect, which is what the workers section draws (plan 4 task 1).
	working.Workers = []contract.FactoryWorker{{
		AgentID: "w-implement", Role: "implementer", SpawnEffectID: "effect-work",
		SessionID: "sess-work",
	}}
	working.Effects = []contract.FactoryEffect{{
		ID: "effect-work", Kind: "spawn", Status: "dispatched",
		WorkerRole: "implementer", CreatedAt: at(2*time.Hour + 15*time.Minute),
	}}

	checks := item("item-checks", "Wait on CI", "checking", "checks")
	checks.Rank = "a4"
	// A reviewer whose turn ended while the item still reads as checking: the
	// section shows it idle, because the agent's own status is the truth about
	// whether it runs.
	checks.Workers = []contract.FactoryWorker{{
		AgentID: "w-reviewer", Role: "reviewer", SpawnEffectID: "effect-check",
		SessionID: "sess-check",
	}}
	checks.Effects = []contract.FactoryEffect{{
		ID: "effect-check", Kind: "spawn", Status: "dispatched",
		WorkerRole: "reviewer", CreatedAt: at(20 * time.Minute),
	}}

	ready := item("item-ready", "Merge the queue view", "ready", "ready")
	ready.Rank = "a5"
	ready.PRs = []contract.FactoryPR{{
		Number:  412,
		URL:     "https://forge.test/o/r/pull/412",
		NodeID:  "node-412",
		HeadRef: "factory/item-ready",
		BaseRef: "main",
		HeadSHA: "head-412",
		BaseSHA: "base-1",
		State:   "open",
	}}

	merged := item("item-merged", "Ship the queue view", "ready", "ready")
	merged.Rank = "a6"
	merged.PRs = []contract.FactoryPR{{
		Number:  411,
		URL:     "https://forge.test/o/r/pull/411",
		NodeID:  "node-411",
		HeadRef: "factory/item-merged",
		BaseRef: "main",
		HeadSHA: "head-411",
		BaseSHA: "base-1",
		State:   "merged",
	}}
	merged.Completion = &contract.FactoryCompletion{
		Status: "complete",
		Records: []contract.FactoryCompletionRecord{{
			ID: "rec-1", At: at(4 * time.Hour), Actor: "you", Goal: "ship it", Criteria: "",
		}},
	}
	return []contract.FactoryItemSummary{you, second, working, checks, ready, merged}
}

// floorSceneStatuses is what the bridge derived for each item: who has its next
// move, and since when.
func floorSceneStatuses() map[string]contract.FactoryItemStatus {
	at := func(d time.Duration) time.Time { return fleetNow.Add(-d) }
	since := func(d time.Duration) contract.FactoryItemStatus {
		return contract.FactoryItemStatus{WaitingSince: at(d), ObservedAt: fleetNow}
	}
	status := map[string]contract.FactoryItemStatus{
		"item-you":     since(3 * time.Hour),
		"item-second":  since(2 * time.Hour),
		"item-working": since(90 * time.Minute),
		"item-checks":  since(20 * time.Minute),
		"item-ready":   since(45 * time.Minute),
		"item-merged":  since(4 * time.Hour),
	}
	for _, id := range []string{"item-you", "item-ready", "item-merged"} {
		s := status[id]
		s.WaitingOn = contract.FactoryWaitingPerson
		status[id] = s
	}
	for id, waiting := range map[string]string{
		"item-working": contract.FactoryWaitingWorker,
		"item-checks":  contract.FactoryWaitingChecks,
		"item-second":  contract.FactoryWaitingNeed,
	} {
		s := status[id]
		s.WaitingOn = waiting
		status[id] = s
	}
	merged := status["item-merged"]
	merged.WaitingOn = contract.FactoryWaitingNone
	status["item-merged"] = merged
	return status
}

// floorSceneWorkerAgents is what the fleet reports of the scene's factory
// workers: the implementer that is running, the reviewer that went idle, and the
// two parked workers.
func floorSceneWorkerAgents() []contract.AgentStatus {
	at := func(d time.Duration) time.Time { return fleetNow.Add(-d) }
	return []contract.AgentStatus{
		{
			ID:        "w-implement",
			Project:   "/repo/marshal",
			Title:     "Land the queue view",
			Status:    contract.AgentRunning,
			Activity:  "go test ./internal/...",
			UpdatedAt: at(time.Minute),
		},
		{
			ID:        "w-reviewer",
			Project:   "/repo/marshal",
			Title:     "Wait on CI",
			Status:    contract.AgentIdle,
			Activity:  "gh pr checks",
			UpdatedAt: at(2 * time.Minute),
		},
		{
			ID:        "w-planner",
			Project:   "/repo/marshal",
			Title:     "Draft the queue view",
			Status:    contract.AgentIdle,
			UpdatedAt: at(3 * time.Hour),
		},
		{
			ID:        "w-impl-2",
			Project:   "/repo/marshal",
			Title:     "Build the queue view",
			Status:    contract.AgentIdle,
			UpdatedAt: at(2 * time.Hour),
		},
	}
}

// floorSceneHealth is the factory's own health as the health frame pins it: a
// running scheduler whose pass has not returned, two failed passes, a paused
// forge and two items it cannot read.
func floorSceneHealth() *contract.FactoryHealth {
	at := func(d time.Duration) time.Time { return fleetNow.Add(-d) }
	future := fleetNow.Add(25 * time.Minute)
	started := at(30 * time.Minute)
	return &contract.FactoryHealth{
		Scheduler:      "running",
		LastPassAt:     at(8 * time.Minute),
		PassStartedAt:  &started,
		Failures:       2,
		LastError:      "github: secondary rate limit",
		LastErrorAt:    at(9 * time.Minute),
		ForgePausedTil: future,
		FailingItems:   2,
	}
}

// floorSceneState is the fleet state with the Floor's factory in it.
func floorSceneState(sc floorGolden) acpclient.FleetState {
	state := fleetSceneState()
	state.Factory = acpclient.FactoryState{Loaded: true}
	switch {
	case sc.absent:
		state.Factory = acpclient.FactoryState{Absent: true, Loaded: true}
	case sc.empty:
	default:
		state.Agents = append(state.Agents, floorSceneWorkerAgents()...)
		state.Factory.Items = floorSceneItems()
		if sc.health {
			state.Factory.Health = floorSceneHealth()
		}
		state.Factory.Statuses = floorSceneStatuses()
		if sc.timeline {
			// The spans the bridge journalled for the scene's items. A frame
			// that draws the list ignores them; the timeline's frames are what
			// they are for.
			state.Factory.Timelines = floorSceneTimelines()
		}
		state.Factory.Queue = &contract.FactoryQueueStatus{
			Lanes: 2,
			Held:  1,
			Items: []contract.FactoryQueueEntry{
				{ItemID: "item-you", Rank: "a1", Waiting: contract.FactoryWaitingPerson},
				{ItemID: "item-second", Rank: "a2", Waiting: contract.FactoryWaitingNeed, On: []string{"item-you"}},
				{ItemID: "item-working", Rank: "a3", Lane: true},
				{ItemID: "item-checks", Rank: "a4", Waiting: contract.FactoryWaitingChecks},
				{ItemID: "item-ready", Rank: "a5", Waiting: contract.FactoryWaitingPerson},
				{ItemID: "item-merged", Rank: "a6"},
			},
		}
	}
	if sc.down {
		state.Conn = acpclient.FleetDown
		state.ConnErr = "dial tcp 127.0.0.1:7700: connect: connection refused"
	}
	return state
}

// floorSceneHistory is a small journal for the scene's items, oldest first, so
// the panel's History section is drawn from something.
func floorSceneHistory() []contract.FactoryEvent {
	at := func(d time.Duration) time.Time { return fleetNow.Add(-d) }
	return []contract.FactoryEvent{
		{At: at(5 * time.Hour), Kind: "approved", Message: "Approved and queued"},
		{At: at(4 * time.Hour), Kind: "effect_completed", Message: "publish"},
		{At: at(3 * time.Hour), Kind: "checks_passed", Message: "2 checks passed"},
		{At: at(2 * time.Hour), Kind: "ready", Message: "The work is ready"},
	}
}

// floorSceneFullRecords is each scene item in full, as the item panel reads it:
// the summary's own fields plus the plan text and the journal a summary leaves
// out.
func floorSceneFullRecords() map[string]acpclient.FactoryItemView {
	out := make(map[string]acpclient.FactoryItemView)
	for _, item := range floorSceneItems() {
		full := floorItemOfSummary(item)
		full.Draft.Plan = "## Task 1\n\nDraw the queue view.\n\n## Task 2\n\nLand it.\n"
		full.History = floorSceneHistory()
		out[item.ID] = acpclient.FactoryItemView{Item: full}
	}
	return out
}

// floorModel builds the Floor frame's model at its size, on the fixed clock.
func floorModel(t *testing.T, sc floorGolden) Model {
	t.Helper()
	if sc.colour {
		t.Setenv("NO_COLOR", "")
	} else {
		t.Setenv("NO_COLOR", "1")
	}
	t.Setenv("TERM", "xterm-256color")

	f := newFakeFleet()
	f.state = floorSceneState(sc)
	f.factoryItemByID = floorSceneFullRecords()
	m := New(f, WithNow(func() time.Time { return fleetNow }))
	m = deliver(t, m)
	if sc.down {
		// The down transition adds an Events line; the frame pins the Floor, so
		// the ring is left as the scene's own.
		m.events = fleetSceneEvents()
	}
	// F switches to the Floor layout, and g cycles to the frame's grouping.
	m, _ = press(t, m, tea.KeyPressMsg{Code: 'F', Text: "F"})
	for m.grouping != sc.grouping {
		m, _ = press(t, m, tea.KeyPressMsg{Code: 'g', Text: "g"})
	}
	if sc.timeline {
		m, _ = press(t, m, tea.KeyPressMsg{Code: 't', Text: "t"})
	}
	if sc.workers || sc.parked {
		// w opens the workers section and p its parked group (plan 4 task 1).
		m, _ = press(t, m, tea.KeyPressMsg{Code: 'w', Text: "w"})
	}
	if sc.parked {
		m, _ = press(t, m, tea.KeyPressMsg{Code: 'p', Text: "p"})
		// The section takes at most a third of the column, so at the narrow widths
		// the parked rows fall below the fold. The cursor is put on the first of
		// them, which is what scrolls them into view: the frame pins the parked
		// rows themselves, not just the heading that counts them.
		if _, rows := m.workerLines(); len(rows) > 0 {
			for i, row := range rows {
				if row.Parked {
					m.workerCursor = i
					break
				}
			}
		}
	}
	if sc.health {
		// h shows the factory's health in the right panel (plan 4 task 2).
		m, _ = press(t, m, tea.KeyPressMsg{Code: 'h', Text: "h"})
	}
	if sc.selectItem != "" {
		m = selectFloorItem(t, m, sc.selectItem)
	}
	for i := 0; i < sc.spans; i++ {
		m, _ = press(t, m, tea.KeyPressMsg{Code: tea.KeyRight})
	}
	// The item panel reads its record in full, as the program would (plan 3).
	m = readFloorItem(t, m)
	next, _ := m.Update(tea.WindowSizeMsg{Width: sc.width, Height: sc.height})
	return next.(Model)
}

// selectFloorItem moves the Floor's cursor to the named item, failing when the
// scene does not hold it: a frame that pins a row must pin the row it says. The
// cursor is walked from the top of the view's own order, so the direction the
// selection happened to start in cannot decide whether the row is reachable.
func selectFloorItem(t *testing.T, m Model, id string) Model {
	t.Helper()
	_, rows := m.floorViewLines()
	for i := 0; i < len(rows); i++ {
		m, _ = press(t, m, tea.KeyPressMsg{Code: 'k', Text: "k"})
	}
	for i := 0; i < len(rows) && m.floorSelected != id; i++ {
		m, _ = press(t, m, tea.KeyPressMsg{Code: 'j', Text: "j"})
	}
	if m.floorSelected != id {
		t.Fatalf("no Floor row for %q: the selection is %q", id, m.floorSelected)
	}
	return m
}

// renderFloor builds the frame twice and fails unless the two renders match, so
// a golden cannot quietly absorb nondeterminism.
func renderFloor(t *testing.T, sc floorGolden) string {
	t.Helper()
	first := floorModel(t, sc).View().Content
	second := floorModel(t, sc).View().Content
	if first != second {
		t.Fatalf("frame %s is not deterministic", sc.name)
	}
	return first
}

// TestTheFloorLayoutMatchesItsGoldens pins every frame and checks that none of
// them overflows its terminal.
func TestTheFloorLayoutMatchesItsGoldens(t *testing.T) {
	for _, sc := range floorGoldens() {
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

// TestFloorSwitchesLayoutsWithF pins D1: F switches between the agents layout
// and the Floor, and the choice is kept while the program runs.
func TestFloorSwitchesLayoutsWithF(t *testing.T) {
	sc := floorGolden{name: "floor-100x30", width: 100, height: 30}
	f := newFakeFleet()
	f.state = floorSceneState(sc)
	m := New(f, WithNow(func() time.Time { return fleetNow }))
	m = deliver(t, m)
	next, _ := m.Update(tea.WindowSizeMsg{Width: sc.width, Height: sc.height})
	m = next.(Model)

	if m.layout != layoutAgents {
		t.Fatalf("the screen starts in layout %d, want the agents layout", m.layout)
	}
	if agents := m.View().Content; !strings.Contains(agents, "Agents") {
		t.Fatalf("the agents layout does not draw its Agents panel:\n%s", ansi.Strip(agents))
	}

	m, _ = press(t, m, tea.KeyPressMsg{Code: 'F', Text: "F"})
	if m.layout != layoutFloor {
		t.Fatalf("F left the screen in layout %d, want the Floor", m.layout)
	}
	floor := m.View().Content
	if strings.Contains(ansi.Strip(floor), "Needs you") {
		t.Errorf("the Floor layout still draws the agents panels:\n%s", ansi.Strip(floor))
	}
	if !strings.Contains(ansi.Strip(floor), "Floor") {
		t.Errorf("the Floor layout does not draw its list:\n%s", ansi.Strip(floor))
	}
	// F tells the client the Floor is on screen, so the factory is polled fast
	// only while somebody is looking at it (D6).
	if len(f.floorShowings) == 0 || !f.floorShowings[len(f.floorShowings)-1] {
		t.Errorf("F did not tell the client the Floor is shown: %v", f.floorShowings)
	}

	m, _ = press(t, m, tea.KeyPressMsg{Code: 'F', Text: "F"})
	if m.layout != layoutAgents {
		t.Fatalf("a second F left the screen in layout %d, want the agents layout", m.layout)
	}
	if f.floorShowings[len(f.floorShowings)-1] {
		t.Errorf("a second F did not tell the client the Floor is hidden: %v", f.floorShowings)
	}
}

// TestGGCyclesTheGrouping pins D4: g cycles Waiting on → Programme → Stage →
// Waiting on, and holds the selection across the regroup.
func TestGGCyclesTheGrouping(t *testing.T) {
	sc := floorGolden{name: "floor-100x30", width: 100, height: 30}
	m := floorModel(t, sc)
	if m.grouping != groupWaitingOn {
		t.Fatalf("the Floor opens on grouping %v, want waitingOn", m.grouping)
	}
	if _, ok := m.selectedFloorRow(); !ok {
		t.Fatal("the Floor has no selected row")
	}
	selected := m.floorSelected

	want := []floorGrouping{groupProgramme, groupStage, groupWaitingOn}
	for _, grouping := range want {
		m, _ = press(t, m, tea.KeyPressMsg{Code: 'g', Text: "g"})
		if m.grouping != grouping {
			t.Fatalf("g left the grouping %v, want %v", m.grouping, grouping)
		}
		if m.floorSelected != selected {
			t.Errorf("g moved the selection from %q to %q", selected, m.floorSelected)
		}
	}
}

// TestTheFloorCursorSkipsGroupHeaders pins D5: the Floor's cursor indexes the
// item rows alone, so j and k never land on a group heading.
func TestTheFloorCursorSkipsGroupHeaders(t *testing.T) {
	sc := floorGolden{name: "floor-100x30", width: 100, height: 30}
	m := floorModel(t, sc)
	lines, rows := m.floorLines()
	if len(rows) < 2 {
		t.Fatalf("the scene has %d rows, want at least 2", len(rows))
	}
	headers := 0
	for _, line := range lines {
		if line.header {
			headers++
		}
	}
	if headers < 2 {
		t.Fatalf("the scene has %d group headers, want at least 2", headers)
	}

	// Down through every row, then back up: the cursor must name a row each
	// time, never a header.
	for i := 0; i < len(rows)+2; i++ {
		m, _ = press(t, m, tea.KeyPressMsg{Code: 'j', Text: "j"})
		if _, ok := m.selectedFloorRow(); !ok {
			t.Fatalf("after %d downs the cursor names no row (selected %q)", i+1, m.floorSelected)
		}
	}
	if m.floorCursor != len(rows)-1 {
		t.Errorf("the cursor stopped at %d of %d rows", m.floorCursor, len(rows))
	}
	for i := 0; i < len(rows)+2; i++ {
		m, _ = press(t, m, tea.KeyPressMsg{Code: 'k', Text: "k"})
		if _, ok := m.selectedFloorRow(); !ok {
			t.Fatalf("after %d ups the cursor names no row (selected %q)", i+1, m.floorSelected)
		}
	}
	if m.floorCursor != 0 {
		t.Errorf("the cursor stopped at %d, want the first row", m.floorCursor)
	}
}

// TestTheFloorZoomsTheFocusedPanel pins D1's zoom: z gives the list or the item
// the whole width above the footer, and esc gives the columns back.
func TestTheFloorZoomsTheFocusedPanel(t *testing.T) {
	sc := floorGolden{name: "floor-100x30", width: 100, height: 30}
	m := floorModel(t, sc)

	list := ansi.Strip(m.View().Content)
	m, _ = press(t, m, tea.KeyPressMsg{Code: 'z', Text: "z"})
	zoomed := ansi.Strip(m.View().Content)
	if zoomed == list {
		t.Error("z changed nothing on the Floor")
	}
	if !strings.Contains(zoomed, "Floor") {
		t.Errorf("the zoomed list is not drawn:\n%s", zoomed)
	}

	m, _ = press(t, m, tea.KeyPressMsg{Code: tea.KeyEsc})
	if got := ansi.Strip(m.View().Content); got != list {
		t.Errorf("esc did not restore the Floor's columns:\n%s", got)
	}

	// The item panel zooms on its own once the detail has the focus.
	m, _ = press(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
	if m.focus != focusRight {
		t.Fatalf("tab left the focus on panel %d, want the item", m.focus)
	}
	m, _ = press(t, m, tea.KeyPressMsg{Code: 'z', Text: "z"})
	item := ansi.Strip(m.View().Content)
	if !strings.Contains(item, "Item") {
		t.Errorf("the zoomed item panel is not drawn:\n%s", item)
	}
}

// TestTheFloorSaysAHostHasNoFactory pins D1: a host with no factory says so in
// the list, not as an error, and carries no health line.
func TestTheFloorSaysAHostHasNoFactory(t *testing.T) {
	sc := floorGolden{name: "floor-100x30-absent", width: 100, height: 30, absent: true}
	m := floorModel(t, sc)
	got := ansi.Strip(m.View().Content)
	if !strings.Contains(got, "this host has no factory") {
		t.Errorf("the absent-factory frame does not say so:\n%s", got)
	}
	if strings.Contains(got, "error") || strings.Contains(got, "Error") {
		t.Errorf("the absent factory is drawn as an error:\n%s", got)
	}
	if health := m.floorHealthLine(); health != "" {
		t.Errorf("an absent factory carries the health line %q", health)
	}
}

// TestTheHealthLineIsInTheStatusLine pins D9: the status line carries the
// Studio's attention line, and an empty factory says nothing is on the floor.
func TestTheHealthLineIsInTheStatusLine(t *testing.T) {
	sc := floorGolden{name: "floor-100x30", width: 100, height: 30}
	m := floorModel(t, sc)
	health := m.floorHealthLine()
	if health == "" {
		t.Fatal("the Floor has no health line")
	}
	footer := ansi.Strip(strings.Split(m.View().Content, "\n")[29])
	if !strings.Contains(footer, health) {
		t.Errorf("the status line does not carry the health line %q:\n%s", health, footer)
	}

	empty := floorModel(t, floorGolden{name: "floor-100x30-empty", width: 100, height: 30, empty: true})
	if got := empty.floorHealthLine(); got != "Nothing on the floor" {
		t.Errorf("an empty factory's health line = %q, want %q", got, "Nothing on the floor")
	}
}

// TestTheFloorListKeepsOnlyOpenWorkAndTodaysMerges pins the attention list's
// membership (D1): every open item, and the ones that merged today. An item
// that ended — closed, stopped, discarded — or merged before today has no next
// move to report, so it draws no row.
func TestTheFloorListKeepsOnlyOpenWorkAndTodaysMerges(t *testing.T) {
	sc := floorGolden{name: "floor-100x30", width: 100, height: 30}
	m := floorModel(t, sc)

	base := contract.FactoryItemSummary{
		RepoID:      "repo-1",
		ProjectRoot: "/repo/marshal",
		HostID:      "local",
		ApprovedAt:  fleetNow.Add(-30 * time.Hour),
	}
	// merged is an item whose pull request merged and whose completion says so
	// at at: the record is the merge's own time.
	merged := func(id, state string, at time.Time) contract.FactoryItemSummary {
		item := base
		item.ID, item.Title, item.State = id, id, state
		item.UpdatedAt = at
		item.PRs = []contract.FactoryPR{{
			Number:  410,
			URL:     "https://forge.test/o/r/pull/410",
			NodeID:  "node-410",
			HeadRef: "factory/" + id,
			BaseRef: "main",
			HeadSHA: "head-410",
			BaseSHA: "base-1",
			State:   "merged",
		}}
		item.Completion = &contract.FactoryCompletion{
			Status:  "complete",
			Records: []contract.FactoryCompletionRecord{{ID: "rec-" + id, At: at, Actor: "you", Goal: "ship it"}},
		}
		return item
	}
	ended := func(id, state string) contract.FactoryItemSummary {
		item := base
		item.ID, item.Title, item.State = id, id, state
		item.UpdatedAt = fleetNow.Add(-48 * time.Hour)
		return item
	}

	m.state.Factory.Items = append(m.state.Factory.Items,
		merged("item-merged-today", "ready", fleetNow.Add(-2*time.Hour)),
		merged("item-merged-yesterday", "ready", fleetNow.Add(-26*time.Hour)),
		ended("item-closed", "closed"),
		ended("item-stopped", "stopped"),
		ended("item-discarded", "discarded"),
		// A closed item that merged today is still today's news.
		merged("item-closed-today", "closed", fleetNow.Add(-time.Hour)),
	)

	_, rows := m.floorLines()
	listed := make(map[string]bool, len(rows))
	for _, row := range rows {
		listed[row.Order.Item.ID] = true
	}
	for _, id := range []string{"item-closed", "item-stopped", "item-discarded", "item-merged-yesterday"} {
		if listed[id] {
			t.Errorf("the Floor lists %s; an item that ended before today has no next move", id)
		}
	}
	for _, id := range []string{"item-merged-today", "item-closed-today"} {
		if !listed[id] {
			t.Errorf("the Floor drops %s; an item that merged today is still today's news", id)
		}
	}
	// An open item from the scene is untouched by the rule.
	if !listed["item-working"] {
		t.Error("the Floor drops an open item")
	}

	// The rule the filter is built on, said plainly.
	if m.now().UTC() != fleetNow {
		t.Fatalf("the list is not on the fixed clock: %v", m.now())
	}
	today := merged("item-today", "ready", fleetNow.Add(-time.Hour))
	if !floorMergedToday(today, fleetNow) {
		t.Error("an item that merged an hour ago is not today's")
	}
	if floorMergedToday(merged("item-yesterday", "ready", fleetNow.Add(-26*time.Hour)), fleetNow) {
		t.Error("an item that merged 26 hours ago is today's")
	}
	if floorMergedToday(today, fleetNow.Add(48*time.Hour)) {
		t.Error("an item merged two days before the clock reads is today's")
	}
	if floorHistoricalItem(today) {
		t.Error("a ready item that merged is history; only closed, stopped and discarded are")
	}
}

// TestTheFloorRowsCarryTheStageStrip pins D5's row: the title, the five-cell
// stage strip, Now, For and the row's key hint.
func TestTheFloorRowsCarryTheStageStrip(t *testing.T) {
	sc := floorGolden{name: "floor-140x40", width: 140, height: 40}
	m := floorModel(t, sc)
	_, rows := m.floorLines()
	if len(rows) == 0 {
		t.Fatal("the Floor has no rows")
	}
	// A row draws its title in the wide row's title cell and clips what does
	// not fit, so the list carries exactly that much of each title.
	inner := max(m.width-4, 1)
	titleW, _ := floorWideWidths(inner)
	body := ansi.Strip(strings.Join(splitLines(m.panelFloorList(m.width, 30)), "\n"))
	for _, row := range rows {
		if want := cut(floorTitleOf(row.Order), titleW); !strings.Contains(body, want) {
			t.Errorf("the list does not carry the row's title %q", want)
		}
	}
	// The strip is five cells, drawn from the progress glyphs.
	strip := ansi.Strip(m.floorStrip(floorStagePlan))
	if got := len([]rune(strip)); got != floorStripCells {
		t.Errorf("the stage strip is %d cells, want %d", got, floorStripCells)
	}
	if strip == ansi.Strip(m.floorStrip(floorStageReady)) {
		t.Error("an item at Plan draws the same strip as one at Ready")
	}
}
