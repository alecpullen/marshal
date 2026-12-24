package fleet

// The workers section and the health panel (Floor plan 4, task 3): the keys that
// open them — w, p and h — ⏎ on a worker, the section's order and its summary
// facts, and the factory's health in the Studio's words.

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"marshal/internal/app/tui/theme"
	"marshal/web/bridge/contract"
)

// workersScene is the Floor frame with the workers section open, at the wide
// width, on the fixed clock.
func workersScene(t *testing.T) Model {
	t.Helper()
	return floorModel(t, floorGolden{name: "floor-100x30", width: 100, height: 30, workers: true})
}

// TestWOpensAndClosesTheWorkersSection pins plan 4 task 1: w opens the section,
// a second w closes it to the one summary line, and the choice is kept while the
// program runs — a state change does not fold it again.
func TestWOpensAndClosesTheWorkersSection(t *testing.T) {
	m := workersScene(t)
	if !m.workersOpen {
		t.Fatal("w left the workers section closed")
	}
	body := ansi.Strip(m.View().Content)
	if !strings.Contains(body, "Workers") {
		t.Errorf("the open section is not drawn:\n%s", body)
	}
	if !strings.Contains(body, "Implementer") {
		t.Errorf("the open section lists no worker:\n%s", body)
	}

	// A state change keeps the section as the person left it.
	m = deliver(t, m)
	if !m.workersOpen {
		t.Error("a state change closed the workers section")
	}

	m, _ = press(t, m, tea.KeyPressMsg{Code: 'w', Text: "w"})
	if m.workersOpen {
		t.Fatal("a second w left the workers section open")
	}
	closed := ansi.Strip(m.View().Content)
	if strings.Contains(closed, "╭─ Workers") {
		t.Errorf("the closed section is still a panel:\n%s", closed)
	}
	if !strings.Contains(closed, "Workers") {
		t.Errorf("the closed section draws no summary line:\n%s", closed)
	}
}

// TestTheClosedSectionCarriesTheSummaryFacts pins the collapsed line: the
// Studio's summary facts, most urgent first, with a count of zero left out.
func TestTheClosedSectionCarriesTheSummaryFacts(t *testing.T) {
	m := floorModel(t, floorGolden{name: "floor-100x30", width: 100, height: 30})
	line := ansi.Strip(m.floorWorkersSummary())
	for _, want := range []string{"Workers", "1 of 2 lanes busy", "1 needs you", "2 running", "1 idle", "2 parked"} {
		if !strings.Contains(line, want) {
			t.Errorf("the summary line %q does not say %q", line, want)
		}
	}
	if strings.Contains(line, "0 ") {
		t.Errorf("the summary line counts a zero: %q", line)
	}

	// A factory with nothing live has nothing to count, so it says so rather than
	// drawing a line of zeroes. The Floor's own sessions are counted too, so the
	// scene's are cleared to leave the rack empty.
	empty := floorModel(t, floorGolden{name: "floor-100x30-empty", width: 100, height: 30, empty: true})
	empty.state.Agents = nil
	if got := ansi.Strip(empty.floorWorkersSummary()); !strings.Contains(got, "none running") {
		t.Errorf("an empty factory's summary = %q, want it to say nothing runs", got)
	}
}

// TestTheFleetsOwnSessionsAreListed pins the Studio's rack, which the section
// copies: an agent the factory's items do not hold is a worker of the floor
// while it runs or waits on the person — counted in the summary and drawn in the
// live group with its planning role — and an idle, failed or finished one is not.
func TestTheFleetsOwnSessionsAreListed(t *testing.T) {
	m := workersScene(t)
	_, rows := m.workerLines()
	roles := make(map[string]string, len(rows))
	for _, row := range rows {
		roles[row.AgentID] = row.Role
	}
	for _, id := range []string{"a-needs-you", "b-running"} {
		if got := roles[id]; got != "Agent" {
			t.Errorf("the fleet's own session %s is drawn as %q, want Agent", id, got)
		}
	}
	for _, id := range []string{"c-ready", "d-earlier", "e-error"} {
		if _, listed := roles[id]; listed {
			t.Errorf("the idle or failed session %s is listed as a worker", id)
		}
	}
	// A waiting session leads, as a worker whose item needs the person does.
	slot, ok := m.selectedWorker()
	if !ok || slot.AgentID != "a-needs-you" {
		t.Fatalf("the section's first row is %+v, want the waiting session", slot)
	}
	if slot.ItemID != "" {
		t.Errorf("the fleet's own session is drawn with item %q, want none", slot.ItemID)
	}
	if slot.Summary != "Waiting for you" || slot.RanFor != "2m" {
		t.Errorf("the waiting session's row = %+v, want its status and when it last changed", slot)
	}

	// The role follows the session's own kind, as the Studio's rack labels it.
	planning := workersScene(t)
	for i, a := range planning.state.Agents {
		if a.ID == "b-running" {
			planning.state.Agents[i].Planning = true
		}
	}
	_, rows = planning.workerLines()
	for _, row := range rows {
		if row.AgentID == "b-running" && row.Role != "Planner" {
			t.Errorf("a planning session's role = %q, want Planner", row.Role)
		}
	}

	// ⏎ on it opens its session, with the project the fleet reports for it.
	opened, _ := press(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
	opened, _ = press(t, opened, tea.KeyPressMsg{Code: tea.KeyEnter})
	if target := opened.Open(); target.AgentID != "a-needs-you" || target.Root != "/repo/marshal" {
		t.Errorf("⏎ opened %+v, want the waiting session in its project", target)
	}
}

// TestASessionParkedOnAQuestionNeedsYou pins the rest of the Studio's needs-you
// set (thread_ref.dart's statusOfAgent): a pending request wins over everything,
// and awaiting-question is a waiting state on its own, because the request's
// payload may not have reached this client. Such a session is listed with the
// live workers, counted in the summary's "needs you" and ordered first; and a
// worker whose agent is parked on a question is never drawn as idle.
func TestASessionParkedOnAQuestionNeedsYou(t *testing.T) {
	m := workersScene(t)
	for i, a := range m.state.Agents {
		switch a.ID {
		case "d-earlier":
			// Awaiting a question whose payload this client has not seen.
			m.state.Agents[i].Status = contract.AgentAwaitingQuestion
		case "c-ready":
			// An idle agent with a request parked on it: the request wins.
			m.state.Agents[i].Pending = &contract.PendingRequest{
				Kind: contract.PendingQuestion,
				ID:   "q1",
			}
		}
	}
	_, rows := m.workerLines()
	listed := make(map[string]floorRackSlot, len(rows))
	for _, row := range rows {
		listed[row.AgentID] = row
	}
	for _, id := range []string{"d-earlier", "c-ready"} {
		slot, ok := listed[id]
		if !ok {
			t.Fatalf("the session parked on a request (%s) is not listed as a worker", id)
		}
		if slot.Status != floorNeedsYou {
			t.Errorf("%s is drawn as status %d, want needs you", id, slot.Status)
		}
		if slot.Summary != "Waiting for you" {
			t.Errorf("%s says %q, want it to say what it waits on", id, slot.Summary)
		}
	}
	// Both are counted, and the section leads with one of them: needs you comes
	// first in the Studio's rank.
	if got := floorSummarizeRack(m.rackSlots()).needsYou; got != 3 {
		t.Errorf("the summary counts %d needing you, want the 3 parked sessions", got)
	}
	if first, ok := m.selectedWorker(); !ok || first.Status != floorNeedsYou {
		t.Errorf("the section leads with %+v, want a session that waits on a person", first)
	}

	// A worker whose agent is parked on a question is not corrected to idle: the
	// item's record says it is reviewing, and only an agent that went idle ends
	// a turn.
	asking := workersScene(t)
	for i, a := range asking.state.Agents {
		if a.ID == "w-reviewer" {
			asking.state.Agents[i].Status = contract.AgentAwaitingQuestion
		}
	}
	_, rows = asking.workerLines()
	for _, row := range rows {
		if row.AgentID == "w-reviewer" && row.Status != floorRunning {
			t.Errorf("the reviewer parked on a question is drawn as status %d, want it to keep reviewing", row.Status)
		}
	}
}

// TestPOpensTheParkedGroup pins plan 4 task 1: the parked sessions are folded
// into a count, and p opens them, ordered as the Studio orders them — the
// workers whose item waits on the person first, then the most recently active.
func TestPOpensTheParkedGroup(t *testing.T) {
	m := workersScene(t)
	if m.workersParked {
		t.Fatal("the parked group is open before p")
	}
	lines, rows := m.workerLines()
	if len(rows) != 4 {
		t.Fatalf("the closed parked group leaves %d selectable rows, want the 2 live workers and the fleet's own 2 sessions", len(rows))
	}
	// The group is folded into a count: its heading is in the section's lines even
	// when the open section scrolls past it, and the closed section's summary line
	// says it too — which is all a person reads without opening the section.
	folded := -1
	for _, ln := range lines {
		if ln.kind == floorWorkerLineParkedHeading {
			folded = ln.count
		}
	}
	if folded != 2 {
		t.Errorf("the folded group counts %d, want 2", folded)
	}
	closedBody := ansi.Strip(floorModel(t, floorGolden{name: "floor-140x40", width: 140, height: 40}).View().Content)
	if !strings.Contains(closedBody, "2 parked") {
		t.Errorf("the closed section does not say how many it hides:\n%s", closedBody)
	}

	m, _ = press(t, m, tea.KeyPressMsg{Code: 'p', Text: "p"})
	if !m.workersParked {
		t.Fatal("p did not open the parked group")
	}
	_, rows = m.workerLines()
	if len(rows) != 6 {
		t.Fatalf("the open parked group leaves %d selectable rows, want the 4 live rows and 2 parked", len(rows))
	}
	// The parked rows are ordered by the Studio's rule: the planner parked on an
	// item that waits on the person comes first, then the more recently active
	// implementer.
	if got := rows[4].AgentID; got != "w-planner" {
		t.Errorf("the first parked worker is %q, want the one whose item needs you (w-planner)", got)
	}
	if !rows[4].ItemNeedsYou || rows[4].Summary != floorParkedWords {
		t.Errorf("the parked row = %+v, want it to say it is parked and that its item needs you", rows[4])
	}
	if got := rows[5].AgentID; got != "w-impl-2" {
		t.Errorf("the second parked worker is %q, want w-impl-2", got)
	}

	// p again folds them, and the cursor stays on a row that still exists.
	m, _ = press(t, m, tea.KeyPressMsg{Code: 'p', Text: "p"})
	if m.workersParked {
		t.Fatal("a second p left the parked group open")
	}
	if _, rows := m.workerLines(); m.workerCursor >= len(rows) {
		t.Errorf("the cursor is on row %d of %d after folding the parked group", m.workerCursor, len(rows))
	}

	// p does nothing while the section is closed: there is no group to open.
	closed := floorModel(t, floorGolden{name: "floor-100x30", width: 100, height: 30})
	closed, _ = press(t, closed, tea.KeyPressMsg{Code: 'p', Text: "p"})
	if closed.workersParked {
		t.Error("p opened a parked group in a closed section")
	}
}

// TestHOpensTheHealthPanel pins plan 4 task 2: h shows the factory's health in
// the right panel, and a second h gives the item's detail back.
func TestHOpensTheHealthPanel(t *testing.T) {
	m := floorModel(t, floorGolden{name: "floor-100x30", width: 100, height: 30, health: true})
	if !m.healthOpen {
		t.Fatal("h left the health panel closed")
	}
	body := ansi.Strip(m.View().Content)
	for _, want := range []string{"Health", "scheduler", "Running", "last pass", "lanes", "1 of 2"} {
		if !strings.Contains(body, want) {
			t.Errorf("the health panel does not carry %q:\n%s", want, body)
		}
	}
	// The Studio's own sentences for what is wrong. They wrap to the panel's
	// width, so each is checked by the phrase that fits on one line.
	for _, want := range []string{"The last 2 passes failed", "can't be read", "keeps trying", "slow down"} {
		if !strings.Contains(body, want) {
			t.Errorf("the health panel does not carry the trouble %q:\n%s", want, body)
		}
	}

	m, _ = press(t, m, tea.KeyPressMsg{Code: 'h', Text: "h"})
	if m.healthOpen {
		t.Fatal("a second h left the health panel open")
	}
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "Item") {
		t.Errorf("h did not give the item's detail back:\n%s", got)
	}
	// ⏎ on the list opens the item's detail, so it takes the panel back from the
	// health it replaced.
	m, _ = press(t, m, tea.KeyPressMsg{Code: 'h', Text: "h"})
	m, _ = press(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.healthOpen {
		t.Error("⏎ on the list left the health panel open")
	}
}

// TestAHostWithoutHealthSaysSo pins an absent answer: an older bridge serves no
// health route, and the panel says that rather than drawing a healthy factory.
func TestAHostWithoutHealthSaysSo(t *testing.T) {
	m := floorModel(t, floorGolden{name: "floor-100x30", width: 100, height: 30, health: true})
	m.state.Factory.Health = nil
	body := ansi.Strip(m.View().Content)
	if !strings.Contains(body, "reports no health") {
		t.Errorf("a bridge with no health is not said to have none:\n%s", body)
	}
	if strings.Contains(body, "paused") {
		t.Errorf("a bridge with no health is drawn as unwell:\n%s", body)
	}
	if m.floorHealthWarns() {
		t.Error("a bridge with no health warns")
	}
}

// TestTheHealthLineWarnsOnlyWhenSomethingIsWrong pins plan 4 task 2: the status
// line's health line is drawn in the warning colour exactly when the Studio's
// health block would draw a row.
func TestTheHealthLineWarnsOnlyWhenSomethingIsWrong(t *testing.T) {
	healthy := floorModel(t, floorGolden{name: "floor-100x30", width: 100, height: 30})
	if healthy.floorHealthWarns() {
		t.Error("a factory that reports no trouble warns")
	}
	if health := healthy.floorHealthLine(); health == "" {
		t.Fatal("the healthy Floor has no health line")
	}

	troubled := floorModel(t, floorGolden{name: "floor-100x30", width: 100, height: 30, health: true})
	if !troubled.floorHealthWarns() {
		t.Fatal("a stopped pass, failed passes and a paused forge did not warn")
	}
	lines := strings.Split(troubled.View().Content, "\n")
	footer := ansi.Strip(lines[len(lines)-1])
	if !strings.Contains(footer, troubled.floorHealthLine()) {
		t.Errorf("the status line does not carry the health line %q:\n%s", troubled.floorHealthLine(), footer)
	}
}

// TestAWorkerIsOpenedWithEnter pins plan 4 task 1: ⏎ on a worker opens its
// session, as the Agents panel's ⏎ does, and a row with no agent opens nothing.
func TestAWorkerIsOpenedWithEnter(t *testing.T) {
	m := workersScene(t)
	m, _ = press(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
	if m.focus != focusWorkers {
		t.Fatalf("tab left the focus on panel %d, want the workers section", m.focus)
	}
	// The section leads with what needs the person — here the fleet's own waiting
	// session — so the running implementer is found rather than assumed first.
	_, rows := m.workerLines()
	want := -1
	for i, row := range rows {
		if row.AgentID == "w-implement" {
			want = i
		}
	}
	if want < 0 {
		t.Fatalf("the section lists no implementer: %+v", rows)
	}
	for m.workerCursor < want {
		m, _ = press(t, m, tea.KeyPressMsg{Code: 'j', Text: "j"})
	}
	slot, ok := m.selectedWorker()
	if !ok || slot.AgentID != "w-implement" {
		t.Fatalf("the cursor's row is %+v, want the running implementer", slot)
	}

	opened, cmd := press(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	target := opened.Open()
	if target.AgentID != "w-implement" {
		t.Errorf("⏎ opened agent %q, want w-implement", target.AgentID)
	}
	if target.Root != "/repo/marshal" {
		t.Errorf("⏎ opened %q, want the worker's project", target.Root)
	}
	if target.AgentName == "" {
		t.Error("⏎ opened the worker with no name")
	}
	if target.SessionID != "" {
		t.Errorf("⏎ opened a daemon session %q, want the worker's agent", target.SessionID)
	}
	if cmd == nil {
		t.Fatal("⏎ did not end the program")
	}
	if msg, ok := cmd().(tea.QuitMsg); !ok {
		t.Errorf("⏎ produced %T, want a quit", msg)
	}
}

// TestTheSectionTakesNoFocusWhileClosed pins the tab order: a closed section is
// not a panel, so tab goes from the list to the right panel alone.
func TestTheSectionTakesNoFocusWhileClosed(t *testing.T) {
	m := floorModel(t, floorGolden{name: "floor-100x30", width: 100, height: 30})
	m, _ = press(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
	if m.focus != focusRight {
		t.Fatalf("tab from the list landed on panel %d with the section closed, want the right panel", m.focus)
	}
	m, _ = press(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
	if m.focus != focusAgents {
		t.Fatalf("tab from the right panel landed on %d, want the list", m.focus)
	}

	// Open, it is one: the list, the section, the right panel, and back.
	m, _ = press(t, m, tea.KeyPressMsg{Code: 'w', Text: "w"})
	for _, panel := range []int{focusWorkers, focusRight, focusAgents} {
		m, _ = press(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
		if m.focus != panel {
			t.Fatalf("tab landed on panel %d, want %d", m.focus, panel)
		}
	}
	// A close gives the focus back to the list rather than leaving it on a panel
	// that is no longer drawn.
	m, _ = press(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
	m, _ = press(t, m, tea.KeyPressMsg{Code: 'w', Text: "w"})
	if m.focus == focusWorkers {
		t.Error("closing the section left the focus on it")
	}
}

// TestTheSectionCursorSkipsLanes pins the cursor: it lands on workers alone, so
// ⏎ can never open a lane as though it were an agent.
func TestTheSectionCursorSkipsLanes(t *testing.T) {
	m := workersScene(t)
	// j moves the focused panel, so the section must have the focus for its own
	// cursor to move.
	m, _ = press(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
	if m.focus != focusWorkers {
		t.Fatalf("tab left the focus on panel %d, want the workers section", m.focus)
	}
	_, rows := m.workerLines()
	for i := 0; i < len(rows)+2; i++ {
		m, _ = press(t, m, tea.KeyPressMsg{Code: 'j', Text: "j"})
		slot, ok := m.selectedWorker()
		if !ok {
			t.Fatalf("after %d downs the cursor names no worker", i+1)
		}
		if slot.Lane {
			t.Fatalf("the cursor landed on lane %d", slot.Number)
		}
	}
	if m.workerCursor != len(rows)-1 {
		t.Errorf("the cursor stopped at %d of %d rows", m.workerCursor, len(rows))
	}
}

// TestTheRackOrdersLiveLanesAndParked pins the section's order against the
// Studio's: the live workers first — what needs a person, then what failed, then
// what runs — then the lanes, then the parked workers.
func TestTheRackOrdersLiveLanesAndParked(t *testing.T) {
	at := func(d time.Duration) time.Time { return fleetNow.Add(-d) }
	item := func(id, state string, workers ...contract.FactoryWorker) contract.FactoryItemSummary {
		return contract.FactoryItemSummary{
			ID:          id,
			Title:       id,
			State:       state,
			ProjectRoot: "/repo/marshal",
			UpdatedAt:   at(time.Hour),
			Workers:     workers,
		}
	}
	orders := []floorOrder{
		{Host: "local", Status: floorRunning, Item: item("item-run", "implementing",
			contract.FactoryWorker{AgentID: "agent-run", Role: "implementer"})},
		{Host: "local", Status: floorFailed, Item: item("item-failed", "repairing",
			contract.FactoryWorker{AgentID: "agent-failed", Role: "implementer"})},
		{Host: "local", Status: floorNeedsYou, Item: item("item-you", "draft",
			contract.FactoryWorker{AgentID: "agent-you", Role: "planner"})},
		{Host: "local", Status: floorIdle, Item: item("item-parked", "queued",
			contract.FactoryWorker{AgentID: "agent-parked", Role: "implementer", Parked: true})},
	}
	orders[2].Item.Decision = &contract.FactoryDecision{ID: "d1", Kind: "question", EffectID: "e1"}

	queue := &contract.FactoryQueueStatus{
		Lanes: 2,
		Items: []contract.FactoryQueueEntry{{ItemID: "item-run", Lane: true}},
	}
	slots := floorRackSlots("local", orders, nil, nil, queue, fleetNow)

	var live, lanes, parked []string
	for _, slot := range slots {
		switch {
		case slot.Lane:
			lanes = append(lanes, slot.ItemID)
		case slot.Parked:
			parked = append(parked, slot.AgentID)
		default:
			live = append(live, slot.AgentID)
		}
	}
	if got := strings.Join(live, ","); got != "agent-you,agent-failed,agent-run" {
		t.Errorf("the live workers are %v, want the person's first, then the failure, then the runner", live)
	}
	if len(lanes) != 2 {
		t.Fatalf("the section has %d lanes, want one per lane of the queue", len(lanes))
	}
	if strings.Join(parked, ",") != "agent-parked" {
		t.Errorf("the parked workers are %v, want agent-parked", parked)
	}

	// The summary counts them the way the Studio's does.
	if got := floorSummarizeRack(slots).line(); got != "1 of 2 lanes busy · 1 needs you · 1 failed · 1 running · 1 parked" {
		t.Errorf("the summary line = %q", got)
	}
}

// TestAWorkerTheFleetReportsIdleIsNotRunning pins the Studio's correction: the
// item's record cannot see a turn end, so an agent the fleet reports idle is
// never drawn as running.
func TestAWorkerTheFleetReportsIdleIsNotRunning(t *testing.T) {
	item := contract.FactoryItemSummary{
		ID:    "item-run",
		State: "reviewing",
		Workers: []contract.FactoryWorker{{
			AgentID: "agent-reviewer", Role: "reviewer", SpawnEffectID: "effect-1",
		}},
		Effects: []contract.FactoryEffect{{ID: "effect-1", Status: "dispatched", CreatedAt: fleetNow}},
	}
	order := floorOrder{Host: "local", Item: item, Status: floorRunning}
	idle := contract.AgentStatus{ID: "agent-reviewer", Status: contract.AgentIdle}
	running := contract.AgentStatus{ID: "agent-reviewer", Status: contract.AgentRunning}

	if got := floorWorkerSlotStatus(order, item.Workers[0], &idle); got != floorIdle {
		t.Errorf("a worker whose agent is idle is drawn as %v, want idle", got)
	}
	if got := floorWorkerSlotStatus(order, item.Workers[0], &running); got != floorRunning {
		t.Errorf("a worker whose agent runs is drawn as %v, want running", got)
	}
	// Without the fleet's report the item's own record is all there is.
	if got := floorWorkerSlotStatus(order, item.Workers[0], nil); got != floorRunning {
		t.Errorf("a worker with no agent report is drawn as %v, want the record's running", got)
	}
	// A decision on the worker's own step is the person's.
	order.Item.Decision = &contract.FactoryDecision{ID: "d1", Kind: "question", EffectID: "effect-1"}
	if got := floorWorkerSlotStatus(order, item.Workers[0], &running); got != floorNeedsYou {
		t.Errorf("a worker holding the item's decision is drawn as %v, want needs you", got)
	}
}

// TestTheHealthRowsUseTheStudiosWords pins the Studio's sentences and its
// threshold for a stuck pass, which is the bridge's own.
func TestTheHealthRowsUseTheStudiosWords(t *testing.T) {
	at := func(d time.Duration) time.Time { return fleetNow.Add(-d) }
	started := at(30 * time.Minute)
	health := &contract.FactoryHealth{
		Scheduler:      "stopped",
		PassStartedAt:  &started,
		Failures:       3,
		LastError:      "github: secondary rate limit",
		LastErrorAt:    at(9 * time.Minute),
		ForgePausedTil: fleetNow.Add(25 * time.Minute),
		FailingItems:   1,
	}
	rows := floorHealthRows("strix", health, fleetNow)
	if len(rows) != 5 {
		t.Fatalf("the health rows are %d, want one per trouble (%v)", len(rows), rows)
	}
	if !strings.Contains(rows[0].Description, "The factory has stopped on strix") {
		t.Errorf("the stopped scheduler says %q", rows[0].Description)
	}
	if got := rows[1].Value; got != "30m ago" {
		t.Errorf("the stuck pass's age = %q, want 30m ago", got)
	}
	if !strings.Contains(rows[2].Description, "The last 3 passes failed: github: secondary rate limit") {
		t.Errorf("the failed passes say %q", rows[2].Description)
	}
	if rows[3].Value != "paused" || !strings.Contains(rows[3].Description, "read again at") {
		t.Errorf("the forge pause row = %+v", rows[3])
	}
	if !strings.Contains(rows[4].Description, "1 work item can't be read") {
		t.Errorf("one failing item is pluralised as %q", rows[4].Description)
	}

	// A healthy factory has nothing to say, and neither has a bridge that says
	// nothing about its health.
	if rows := floorHealthRows("strix", &contract.FactoryHealth{Scheduler: "running"}, fleetNow); len(rows) != 0 {
		t.Errorf("a healthy factory reports %v", rows)
	}
	if rows := floorHealthRows("strix", nil, fleetNow); len(rows) != 0 {
		t.Errorf("an absent health report is drawn as trouble: %v", rows)
	}
	// A pass inside the threshold is progress, not a stall, and a pause that has
	// lifted is no pause at all.
	recent := at(time.Minute)
	if rows := floorHealthRows("strix", &contract.FactoryHealth{Scheduler: "running", PassStartedAt: &recent}, fleetNow); len(rows) != 0 {
		t.Errorf("a fresh pass is drawn as stuck: %v", rows)
	}
	lifted := at(time.Minute)
	if rows := floorHealthRows("strix", &contract.FactoryHealth{Scheduler: "running", ForgePausedTil: lifted}, fleetNow); len(rows) != 0 {
		t.Errorf("a lifted forge pause is still drawn: %v", rows)
	}
}

// TestTheHealthRowsCarryPausedProvidersAndARestart pins the Studio's last two
// row kinds: a model provider paused by its own limit, in the provider's words,
// and a new build waiting to load — or refusing to. Either is a warning, so
// either turns the status line's health line, which is the half the plan's
// warning bullet asks for.
func TestTheHealthRowsCarryPausedProvidersAndARestart(t *testing.T) {
	until := fleetNow.Add(90 * time.Minute)
	health := &contract.FactoryHealth{
		Scheduler: "running",
		ProviderPauses: []contract.FactoryProviderPause{
			{Provider: "ollama-cloud", Until: until, Reason: `HTTP 429: {"error":"you have reached your weekly usage limit"}`},
			// A pause that has lifted is no pause at all.
			{Provider: "openai", Until: fleetNow.Add(-time.Minute), Reason: "gone"},
		},
		Restart: &contract.DaemonRestart{WaitingFor: "the studio"},
	}
	rows := floorHealthRows("strix", health, fleetNow)
	if len(rows) != 2 {
		t.Fatalf("the health rows are %d, want the paused provider and the waiting build (%v)", len(rows), rows)
	}
	pause := rows[0]
	if pause.Name != "Ollama Cloud" {
		t.Errorf("the paused provider is named %q, want the display name Ollama Cloud", pause.Name)
	}
	if got := pause.Description; !strings.HasPrefix(got, "Paused until "+floorLocalClockLabel(until, fleetNow)) ||
		!strings.HasSuffix(got, " — you have reached your weekly usage limit") {
		t.Errorf("the paused provider says %q", got)
	}
	if pause.Value != "paused" {
		t.Errorf("the paused provider's value = %q, want paused", pause.Value)
	}
	restart := rows[1]
	if restart.Name != "Daemon" {
		t.Errorf("the waiting build is named %q, want Daemon", restart.Name)
	}
	if want := "A new build is waiting to load (waiting for: the studio). " +
		"Run `marshal daemon restart` on strix to load it now."; restart.Description != want {
		t.Errorf("the waiting build says %q, want %q", restart.Description, want)
	}

	// A build that refused to start says why instead.
	refused := floorHealthRows("strix", &contract.FactoryHealth{
		Scheduler: "running",
		Restart:   &contract.DaemonRestart{Refused: "port 7700 in use"},
	}, fleetNow)
	if len(refused) != 1 || refused[0].Description != "The new build failed to start: port 7700 in use" {
		t.Errorf("a refused build's rows = %v", refused)
	}

	// Either row is what the Studio would warn about, so the status line turns.
	for name, h := range map[string]*contract.FactoryHealth{
		"a paused provider": {Scheduler: "running", ProviderPauses: health.ProviderPauses[:1]},
		"a waiting build":   {Scheduler: "running", Restart: &contract.DaemonRestart{WaitingFor: "the studio"}},
	} {
		m := floorModel(t, floorGolden{name: "floor-100x30", width: 100, height: 30})
		m.state.Factory.Health = h
		if !m.floorHealthWarns() {
			t.Errorf("%s does not warn", name)
		}
	}
	// The panel draws them in the Studio's words.
	m := floorModel(t, floorGolden{name: "floor-100x30", width: 100, height: 30, health: true})
	m.state.Factory.Health = health
	body := ansi.Strip(m.View().Content)
	for _, want := range []string{"Ollama Cloud", "Paused until", "reached your weekly usage", "Daemon", "waiting for: the studio"} {
		if !strings.Contains(body, want) {
			t.Errorf("the health panel does not carry %q:\n%s", want, body)
		}
	}
}

// TestAProvidersLimitIsOneLine pins the Studio's reading of a refusal: the HTTP
// status is dropped, a JSON body is read down to its message, and the rest is
// clipped to a line.
func TestAProvidersLimitIsOneLine(t *testing.T) {
	cases := map[string]string{
		`HTTP 429: {"error":"slow down"}`:              "slow down",
		`{"error":{"message":"weekly limit reached"}}`: "weekly limit reached",
		`{"message":"quota exhausted"}`:                "quota exhausted",
		"HTTP 503: the provider is down\nsecond line":  "the provider is down",
		"not json at all":                              "not json at all",
		"":                                             "",
	}
	for reason, want := range cases {
		if got := floorProviderLimitWords(reason); got != want {
			t.Errorf("floorProviderLimitWords(%q) = %q, want %q", reason, got, want)
		}
	}
	// A long sentence is clipped to one line's worth and ends in an ellipsis.
	long := strings.Repeat("x", 120)
	got := floorProviderLimitWords(long)
	if len([]rune(got)) != 90 || !strings.HasSuffix(got, "…") {
		t.Errorf("a long limit is clipped to %q", got)
	}
	// A provider that names no words is shown as it is.
	if got := floorProviderDisplayName("---"); got != "---" {
		t.Errorf("a provider with no words = %q, want it as it came", got)
	}
	// An external agent's pause name reads as the Studio reads it, with its
	// account and model in parentheses when one is named.
	for provider, want := range map[string]string{
		"agent:claude":          "Claude agent",
		"agent:claude-code":     "Claude Code agent",
		"agent:claude/opus":     "Claude agent (opus)",
		"agent:claude@sam":      "Claude agent (sam)",
		"agent:claude@sam/opus": "Claude agent (sam, opus)",
		"ollama-cloud":          "Ollama Cloud",
	} {
		if got := floorProviderDisplayName(provider); got != want {
			t.Errorf("floorProviderDisplayName(%q) = %q, want %q", provider, got, want)
		}
	}
}

// TestTheWorkersSectionTakesAtMostAThirdOfTheColumn pins the section's height:
// opened, it takes at most a third of the left column and scrolls, so the
// attention list keeps the larger share.
func TestTheWorkersSectionTakesAtMostAThirdOfTheColumn(t *testing.T) {
	m := workersScene(t)
	avail := 30 - footerRows
	list, workers := m.floorLeftHeights(avail)
	if list+workers != avail {
		t.Errorf("the column's heights are %d+%d, want them to fill %d", list, workers, avail)
	}
	if workers > avail/3 {
		t.Errorf("the opened section takes %d of %d rows, more than a third", workers, avail)
	}
	if list <= workers {
		t.Errorf("the list has %d rows beside the section's %d, want the list to keep the larger share", list, workers)
	}

	closed := floorModel(t, floorGolden{name: "floor-100x30", width: 100, height: 30})
	if _, got := closed.floorLeftHeights(avail); got != floorWorkersSummaryRows {
		t.Errorf("the closed section takes %d rows, want its one summary line", got)
	}
}

// TestTheHealthLineIsDrawnInTheWarningColour pins the tint the goldens cannot:
// they carry no escape sequences, so the status line's warning is pinned here
// against the theme's own colour — and only while the Studio's health block has
// a row to show.
func TestTheHealthLineIsDrawnInTheWarningColour(t *testing.T) {
	troubled := floorModel(t, floorGolden{name: "floor-140x40-health", width: 140, height: 40, health: true, colour: true})
	if !troubled.floorHealthWarns() {
		t.Fatal("the scene's troubles do not warn")
	}
	warn := lipgloss.NewStyle().Foreground(theme.Current().StatusWarning).Render(troubled.floorHealthLine())
	if footer := floorFooterLine(troubled); !strings.Contains(footer, warn) {
		t.Errorf("the health line is not drawn in the warning colour:\n%q", footer)
	}

	// A healthy factory's line stays muted, so the colour means something.
	healthy := floorModel(t, floorGolden{name: "floor-140x40", width: 140, height: 40, colour: true})
	if healthy.floorHealthWarns() {
		t.Fatal("a factory that reports no trouble warns")
	}
	muted := lipgloss.NewStyle().Foreground(theme.Current().FGMuted).Render(healthy.floorHealthLine())
	if footer := floorFooterLine(healthy); !strings.Contains(footer, muted) {
		t.Errorf("the healthy health line is not muted:\n%q", footer)
	}
}

// floorFooterLine is the frame's last line: the Floor layout's status line.
func floorFooterLine(m Model) string {
	lines := strings.Split(m.View().Content, "\n")
	return lines[len(lines)-1]
}
