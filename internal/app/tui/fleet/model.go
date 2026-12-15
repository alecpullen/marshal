// Package fleet is the fleet screen's model (P5 F4): the agents and sessions
// list, the needs-you queue, the Events ring, the key bindings, and the
// transitions the screen reports. It reads the fleet through acpclient.Fleet
// and holds no policy of its own — the client decides what the fleet is, this
// package decides how it moves.
package fleet

import (
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"

	"marshal/internal/acpclient"
	"marshal/internal/app/config"
	"marshal/internal/app/tui/theme"
	"marshal/web/bridge/contract"
)

// The panels tab cycles, in this order.
const (
	focusAgents = iota
	focusNeedsYou
	focusEvents
	focusRight

	focusCount
)

// focusWorkers is the Floor layout's workers section, a panel only while the
// section is open (plan 4 task 1). It sits outside focusCount's cycle because
// the agents layout has no such panel, and its tab order is the Floor's own:
// the list, then the workers, then the right panel.
const focusWorkers = focusCount

// The layouts the screen draws. F switches between them, and the choice is kept
// while the program runs (Floor design D1).
const (
	layoutAgents = iota // the three panels and the agent detail
	layoutFloor         // the factory's attention list and one item's detail
)

// Model is the fleet screen (P5 F4). It is a value: Update returns a new copy,
// and the only shared state is the done gate that releases the wait command
// when the program quits.
type Model struct {
	fleet acpclient.Fleet
	// now is the clock for ages and event times. Tests replace it.
	now func() time.Time
	th  theme.Theme
	cfg config.TUIConfig

	// state is the last state read from the client.
	state acpclient.FleetState
	// events is the Events ring: oldest first, newest last, at most maxEvents
	// lines.
	events []string

	// focus is the panel that has focus, in tab order.
	focus int
	// selected is the selected row's ID — an agent's or a session's — so the
	// selection survives a reorder.
	selected string
	// startSelected is WithSelected's ID until a loaded state lists it: the
	// cursor starts there, once.
	startSelected string
	// notice is WithNotice's line, added to Events when the model starts.
	notice string
	// target is what the program ended to open. Only ⏎ sets it, so the quit
	// keys end with the zero target.
	target Target
	// agentCursor indexes the Agents panel's selectable rows, never a group
	// header. needsCursor indexes the Needs you panel's queue.
	agentCursor int
	needsCursor int
	// tab is the right panel's tab: 1 Activity, 2 Diff, 3 Info.
	tab int
	// diff is the Diff tab's state for the shown agent.
	diff diffView

	zoom      bool
	help      bool
	filter    string
	filtering bool

	// layout is the screen F switches: the agents layout the fleet has always
	// had, or the Floor's attention list (Floor design D1).
	layout int
	// grouping is how the Floor's list groups its items (D4).
	grouping floorGrouping
	// view is which of the Floor's two views the left column draws: the
	// attention list, or each item's last twelve hours (D5).
	view floorView
	// floorSelected is the selected work item's id, so the selection survives a
	// regroup, and floorCursor indexes the list's selectable rows — never a
	// group header.
	floorSelected string
	floorCursor   int
	// spanCursor indexes the selected item's spans in the timeline: the second
	// cursor ← and → walk, which the status line reads out.
	spanCursor int
	// detail is the full record the Floor's item panel draws, read through the
	// seam when the selection or its summary moves, and confirm is the action
	// waiting for its confirmation in the status line (Floor plan 3).
	detail  floorDetail
	confirm floorConfirmation
	// answerFor is the item whose question is being answered in the fleet's
	// input: its id, the decision answered, and the words typed.
	answerFor floorAnswer

	// workersOpen and workersParked are the workers section's folds (plan 4
	// task 1): closed to one summary line by default, and its parked group
	// closed inside it. The choices are kept while the program runs, as the
	// Studio keeps them in its own screen.
	workersOpen   bool
	workersParked bool
	// workerCursor indexes the workers section's selectable rows: the live
	// workers, and the parked ones while their group is open.
	workerCursor int
	// healthOpen shows the factory's health in the right panel instead of the
	// selected item's detail (plan 4 task 2). h toggles it.
	healthOpen bool

	// dimmed is true while the state is not connected: the panels keep the
	// last state, and the rendering dims them.
	dimmed bool

	width, height int

	modal  modal  // nil when no modal is open
	answer string // the agent whose approval is open inline; "" for none
	// answerPendingID is the pending request the inline approval was opened
	// for. An answer is sent by request ID and a parked agent's next request
	// replaces the one the prompt was drawn for, so y and n only go out while
	// the agent is still parked on this one.
	answerPendingID string
	status          statusLine

	// actions numbers the actions dispatched, so a slow answer cannot undo a
	// newer one. It is shared by pointer: Model is a value, and every copy
	// must number from the same count.
	actions *actionTally

	// done releases the wait command when the program quits, so the wait
	// cannot block a program that has stopped reading its messages. It is
	// held by pointer: Model is a value, and every copy shares one release.
	done *quitGate

	// watch is the loop's watch, which every program on the loop observes
	// through. It is nil when the model was built without one: the Events
	// lines are the model's own, and no notification is sent.
	watch *Watch
}

// modal is one open modal: the question, the spawn form or the intake
// prompt. Each takes the keys while it is open.
type modal interface {
	update(m Model, msg tea.KeyPressMsg) (Model, tea.Cmd)
	view(m Model, width, height int) string
}

// statusLine is the footer's message: an action's failure, or a refusal
// while down, shown until until. sticky says the message outlives statusFor and
// stays until the next key, which is what a command's refusal does (Floor plan
// 3, task 2).
type statusLine struct {
	text   string
	until  time.Time
	sticky bool
}

// actionDoneMsg is one action's answer.
type actionDoneMsg struct {
	what string // the Events line's verb: "answer", "spawn", "cancel", …
	name string // the agent's or submission's name
	err  error
	// selectID is the row to select once it appears; "" for none.
	selectID string
	warning  string
	// seq is the action's number, from nextActionSeq; 0 for a message no
	// action dispatched.
	seq uint64
}

// actionTally numbers the actions dispatched since the screen opened.
type actionTally struct {
	seq atomic.Uint64
}

// next hands out the next action's number.
func (t *actionTally) next() uint64 { return t.seq.Add(1) }

// current is the last number handed out.
func (t *actionTally) current() uint64 { return t.seq.Load() }

// nextActionSeq numbers one action at the moment it is dispatched.
func (m Model) nextActionSeq() uint64 {
	if m.actions == nil {
		return 0
	}
	return m.actions.next()
}

// staleAction reports whether a newer action was dispatched after this one:
// its answer no longer describes the screen.
func (m Model) staleAction(seq uint64) bool {
	return seq != 0 && m.actions != nil && seq < m.actions.current()
}

// quitGate releases the wait command when the program quits. The close is
// guarded, so a second quit key cannot panic on an already-closed channel.
type quitGate struct {
	once sync.Once
	ch   chan struct{}
}

// newQuitGate is a gate that has not been released.
func newQuitGate() *quitGate { return &quitGate{ch: make(chan struct{})} }

// release closes the gate, once.
func (g *quitGate) release() { g.once.Do(func() { close(g.ch) }) }

// Target is what the fleet program ended to open (P5 F5). The zero value
// means quit.
type Target struct {
	AgentID   string // an agent's session, through the agent attach
	AgentName string
	Root      string // the project: an agent's, or a daemon session's child
	SessionID string // a daemon session, through the project attach; "" for an agent
}

// Option configures a Model.
type Option func(*Model)

// WithTUIConfig sets the configuration the model resolves its theme from.
func WithTUIConfig(cfg config.TUIConfig) Option {
	return func(m *Model) { m.cfg = cfg }
}

// WithNow sets the clock used for ages and event times.
func WithNow(now func() time.Time) Option {
	return func(m *Model) {
		if now != nil {
			m.now = now
		}
	}
}

// WithSelected starts the cursor on the row with this ID — an agent's, or a
// daemon session's — as soon as a loaded state lists it.
func WithSelected(id string) Option {
	return func(m *Model) { m.startSelected = id }
}

// WithNotice adds a line to the Events ring when the model starts: the loop
// says why the fleet screen came back. It is not a transition, so the baseline
// rule does not apply to it.
func WithNotice(line string) Option {
	return func(m *Model) { m.notice = line }
}

// WithWatch gives the fleet model the loop's watch.
func WithWatch(w *Watch) Option {
	return func(m *Model) { m.watch = w }
}

// New builds the fleet screen over f. It resolves the theme from the TUI config
// (decision 13) and publishes it, so the shared chrome helpers paint with it,
// exactly as the session screen's loadTheme does.
func New(f acpclient.Fleet, opts ...Option) Model {
	m := &Model{
		fleet:   f,
		now:     time.Now,
		cfg:     config.Default().TUI,
		tab:     1,
		dimmed:  true,
		done:    newQuitGate(),
		actions: &actionTally{},
	}
	for _, opt := range opts {
		opt(m)
	}
	// Seed the state from the client, so the screen can name the bridge it is
	// waiting for before the first read lands. The client's state carries the
	// server's name from the moment it is built.
	if f != nil {
		m.state = f.State()
	}
	m.dimmed = m.state.Conn != acpclient.FleetConnected
	m.th = theme.LoadWithConfig(m.cfg.Theme, m.cfg.Mode, theme.ParseDepth(m.cfg.Depth), theme.PaletteOverrides(m.cfg.Palette))
	theme.Reload(m.th)
	// The notice is the loop's line, not a transition: it goes in before the
	// first read can add one of its own.
	if m.notice != "" {
		m.addEvent(m.notice)
	}
	return *m
}

// Open is the target the program ended to open: the row ⏎ chose. The zero
// target means the program ended without opening anything.
func (m Model) Open() Target { return m.target }

// Selected is the selected row's ID: an agent's or a daemon session's.
func (m Model) Selected() string { return m.selected }

// Theme is the theme the model resolved from its TUI config.
func (m Model) Theme() theme.Theme { return m.th }

// changedMsg reports that the client's state may have changed.
type changedMsg struct{}

// tickMsg refreshes the ages once a second.
type tickMsg struct{}

// Init waits on the client's change signal and starts the one-second tick the
// ages need.
func (m Model) Init() tea.Cmd {
	return tea.Batch(m.waitForChange(), tickCmd())
}

// waitForChange waits for the client's change signal. It gives up as soon as
// the program quits, so it never leaks a goroutine past the program's life.
// A closed client ends the wait too: there is nothing more to read. A model
// built without a client — the zero Model, or one whose client was never
// wired — has nothing to wait on and returns at once rather than dereferencing
// it.
func (m Model) waitForChange() tea.Cmd {
	if m.fleet == nil {
		return nil
	}
	f, done := m.fleet, m.done
	return func() tea.Msg {
		select {
		case <-done.ch:
			return nil
		case _, open := <-f.Changed():
			if !open {
				// The client is closed: its signal will never fire again.
				return nil
			}
			return changedMsg{}
		}
	}
}

// quit ends the program: it releases the wait command, so no goroutine is
// left blocked on the client's signal, and then quits.
func (m Model) quit() tea.Cmd {
	return func() tea.Msg {
		m.done.release()
		return tea.QuitMsg{}
	}
}

// tickCmd is the one-second tick that refreshes the ages.
func tickCmd() tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return tickMsg{} })
}

// Update handles the client's changes, the tick, the terminal size and the
// keys.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	case changedMsg:
		bell := m.applyState()
		// The wait is armed beside the Diff tab's reads: a state can change
		// the agent the tab shows, or its changed-files count. The Floor's item
		// is read in full when its summary moved (Floor plan 3).
		read := tea.Batch(m.syncDiff(), m.syncFloorDetail())
		return m, tea.Batch(m.waitForChange(), bell, read)
	case tickMsg:
		return m, tickCmd()
	case diffReadMsg:
		return m.handleDiffRead(msg)
	case floorItemMsg:
		return m.floorItemDone(msg)
	case floorCommandDoneMsg:
		return m.floorCommandDone(msg)
	case actionDoneMsg:
		m.actionDone(msg)
		return m, nil
	case finishDraftMsg:
		return m.handleFinishDraft(msg)
	case finishDoneMsg:
		return m.handleFinishDone(msg)
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

// applyState reads the client's state, reports what changed since the last
// read, and re-arms the selection over the new rows. It returns the bell
// command when the loop's watch passed a notification: the Events lines are
// the model's own, the notification is the watch's (decisions 4–6).
func (m *Model) applyState() tea.Cmd {
	prev, next := m.state, m.fleet.State()
	m.addConnectionEvents(prev, next)
	for _, t := range transitions(prev, next) {
		m.addEvent(transitionText(t))
	}
	m.state = next
	m.dimmed = next.Conn != acpclient.FleetConnected
	m.reconcile()
	return m.ring(next)
}

// ring hands the state just read to the loop's watch and rings the bell once
// for what it passed. The state the model is seeded with is not observed: the
// watch outlives a program, and a program that has just started must compare
// against what the program before it read (decision 3).
func (m Model) ring(state acpclient.FleetState) tea.Cmd {
	if m.watch == nil {
		return nil
	}
	if len(m.watch.Observe(state)) == 0 {
		return nil
	}
	return tea.Raw(bell)
}

// reconcile holds the selection by ID across a rebuilt row list. A selection
// that is still there follows its ID; one that has gone keeps the cursor's
// index, clamped to the list.
func (m *Model) reconcile() {
	_, rows := m.agentLines()
	m.restoreStart(rows)
	switch {
	case len(rows) == 0:
		m.agentCursor = 0
		m.selected = ""
	default:
		if idx, ok := rowIndex(rows, m.selected); ok {
			m.agentCursor = idx
		} else {
			m.agentCursor = clamp(m.agentCursor, 0, len(rows)-1)
			m.selected = rows[m.agentCursor].id
		}
	}
	if n := len(m.state.Inbox.Queue); n == 0 {
		m.needsCursor = 0
	} else {
		m.needsCursor = clamp(m.needsCursor, 0, n-1)
	}
	m.reconcileFloor()
	m.reconcileWorkers()
	m.reconcileAnswer()
}

// floorOrderList is the Floor's attention list as the state and grouping say:
// every open item, and the ones that merged today (Floor D1), with each item's
// derived stage, thread status and one-line summary.
func (m Model) floorOrderList() []floorOrder {
	f := m.state.Factory
	now := m.now()
	items := make([]contract.FactoryItemSummary, 0, len(f.Items))
	for _, item := range f.Items {
		// The list shows today's merges and nothing else that has ended: a
		// finished item has no next move to report (Floor D1).
		if floorHistoricalItem(item) && !floorMergedToday(item, now) {
			continue
		}
		items = append(items, item)
	}
	return floorOrders(m.state.Server, items, f.Statuses, f.Queue)
}

// floorGroups is the Floor's list as the current grouping groups it.
func (m Model) floorGroups() []floorListGroup {
	return floorListGroups(m.floorOrderList(), m.state.Factory.Statuses, m.grouping, m.now())
}

// floorLine is one display line of the Floor's list: a group header, or a row.
// floorCursor indexes the selectable rows, so it never lands on a header.
type floorLine struct {
	header bool
	text   string
	count  int
	row    int
}

// floorLines builds the Floor's display list and its selectable rows: the
// groups in order, each preceded by a header carrying its count. It is the
// attention list's own view of the rows; floorViewLines adds the timeline's.
func (m Model) floorLines() (lines []floorLine, rows []floorRow) {
	return floorLinesOf(m.floorGroups())
}

// reconcileFloor holds the Floor's selection by item id across a regroup. A
// selection that is still there follows its id; one that has gone keeps the
// cursor's index, clamped to the list.
func (m *Model) reconcileFloor() {
	_, rows := m.floorViewLines()
	switch {
	case len(rows) == 0:
		m.floorCursor = 0
		m.floorSelected = ""
		m.spanCursor = 0
	default:
		idx, ok := floorRowIndex(rows, m.floorSelected)
		if !ok {
			idx = clamp(m.floorCursor, 0, len(rows)-1)
			m.floorSelected = rows[idx].Order.Item.ID
		}
		m.floorCursor = idx
		m.spanCursor = clamp(m.spanCursor, 0, max(len(m.floorTimelineSpans(rows[idx]))-1, 0))
	}
}

// moveFloor moves the Floor's cursor over its selectable rows — never onto a
// group header — and selects the row it lands on. The timeline's span cursor
// follows the row it belongs to, so it starts at the new row's first span.
func (m *Model) moveFloor(delta int) {
	_, rows := m.floorViewLines()
	if len(rows) == 0 {
		return
	}
	m.floorCursor = clamp(m.floorCursor+delta, 0, len(rows)-1)
	m.floorSelected = rows[m.floorCursor].Order.Item.ID
	m.spanCursor = 0
	// An armed confirmation belongs to the item it was armed on, not to the one
	// the cursor has moved to.
	m.confirm = floorConfirmation{}
}

// toggleWorkers opens and closes the workers section (plan 4 task 1). The
// choice is kept while the program runs. Closing it gives the focus back to the
// list, and folds the parked group with it: a closed section keeps no open
// group.
func (m *Model) toggleWorkers() {
	m.workersOpen = !m.workersOpen
	if m.workersOpen {
		return
	}
	m.workersParked = false
	m.workerCursor = 0
	if m.focus == focusWorkers {
		m.focus = focusAgents
	}
}

// toggleParkedWorkers opens and closes the parked group inside the section, and
// keeps the cursor on a row that still exists.
func (m *Model) toggleParkedWorkers() {
	if !m.workersOpen {
		return
	}
	m.workersParked = !m.workersParked
	m.reconcileWorkers()
}

// reconcileWorkers clamps the section's cursor to the rows it has: a folded
// parked group takes the cursor off its rows.
func (m *Model) reconcileWorkers() {
	_, rows := m.workerLines()
	if len(rows) == 0 {
		m.workerCursor = 0
		return
	}
	m.workerCursor = clamp(m.workerCursor, 0, len(rows)-1)
}

// moveWorkers moves the workers section's cursor by delta.
func (m *Model) moveWorkers(delta int) {
	_, rows := m.workerLines()
	if len(rows) == 0 {
		return
	}
	m.workerCursor = clamp(m.workerCursor+delta, 0, len(rows)-1)
}

// openWorker is ⏎ on the workers section's cursor: it ends the program with that
// worker's session's target, as the Agents panel's ⏎ does (plan 4 task 1). A row
// with no agent — a lane, which is not selectable, or an empty selection — opens
// nothing.
func (m Model) openWorker() (tea.Model, tea.Cmd) {
	slot, ok := m.selectedWorker()
	if !ok || slot.AgentID == "" {
		return m, nil
	}
	name, root := shortID(slot.AgentID), slot.ProjectRoot
	if a, found := m.agentByID(slot.AgentID); found {
		name = agentName(a)
		if root == "" {
			root = a.Project
		}
	}
	m.target = Target{AgentID: slot.AgentID, AgentName: name, Root: root}
	return m, m.quit()
}

// toggleHealth shows and hides the factory's health in the right panel (plan 4
// task 2).
func (m *Model) toggleHealth() { m.healthOpen = !m.healthOpen }

// floorRowIndex finds an item's row in rows.
func floorRowIndex(rows []floorRow, id string) (int, bool) {
	if id == "" {
		return 0, false
	}
	for i, row := range rows {
		if row.Order.Item.ID == id {
			return i, true
		}
	}
	return 0, false
}

// selectedFloorRow is the Floor's selected row, and whether there is one.
func (m Model) selectedFloorRow() (floorRow, bool) {
	_, rows := m.floorViewLines()
	if idx, ok := floorRowIndex(rows, m.floorSelected); ok {
		return rows[idx], true
	}
	return floorRow{}, false
}

// floorHealthLine is the Floor's one health line: the Studio's attention line
// over the same orders the list draws (factory-legibility D10). A host with no
// factory says so in the list, so it carries no health line at all.
func (m Model) floorHealthLine() string {
	f := m.state.Factory
	if f.Absent || !f.Loaded {
		return ""
	}
	return floorAttentionLine(m.floorOrderList())
}

// floorHistoricalItem reports whether item has ended: closed, stopped or a
// discarded draft. It leaves the current work for history (work_item_model.dart's
// isHistoricalItem).
func floorHistoricalItem(item contract.FactoryItemSummary) bool {
	switch item.State {
	case "closed", "stopped", "discarded":
		return true
	}
	return false
}

// floorMergedToday reports whether item merged on now's own day.
func floorMergedToday(item contract.FactoryItemSummary, now time.Time) bool {
	if !floorIsMerged(item) {
		return false
	}
	return floorIsToday(floorMergedAt(item), now)
}

// reconcileAnswer clears an inline approval whose request is no longer the one
// the prompt was drawn for: the agent is gone, it is no longer parked, or it is
// parked on a different request. The cursor has already moved, so this closes a
// prompt nothing should answer.
func (m *Model) reconcileAnswer() {
	if m.answer == "" {
		return
	}
	a, ok := m.agentByID(m.answer)
	if !ok || a.Pending == nil || a.Pending.ID != m.answerPendingID {
		m.closeAnswer()
	}
}

// restoreStart applies WithSelected: the cursor starts on the row with its ID
// the first time a loaded state lists it, and never again, so a later reorder
// leaves the operator's own move alone.
func (m *Model) restoreStart(rows []agentRow) {
	if m.startSelected == "" {
		return
	}
	idx, ok := rowIndex(rows, m.startSelected)
	if !ok {
		return
	}
	m.agentCursor = idx
	m.selected = rows[idx].id
	m.startSelected = ""
}

// openTarget is what ⏎ opens from the current selection, over the rows the view
// already built. An agent row gives its ID, its name and its project root; a
// Sessions row gives its child's root and its session ID; a Needs you agent
// item gives that agent's target. An intake item, and an empty selection, open
// nothing: plan 5 gives intake items approve and deny.
func (m Model) openTarget(rows []agentRow) Target {
	id := m.selected
	if m.focus == focusNeedsYou {
		queue := m.state.Inbox.Queue
		if m.needsCursor < 0 || m.needsCursor >= len(queue) {
			return Target{}
		}
		item := queue[m.needsCursor]
		if item.Kind != contract.InboxItemAgent || item.AgentID == "" {
			return Target{}
		}
		id = item.AgentID
	}
	idx, ok := rowIndex(rows, id)
	if !ok {
		return Target{}
	}
	row := rows[idx]
	if row.session {
		return Target{Root: row.project, SessionID: row.id}
	}
	return Target{AgentID: row.id, AgentName: row.name, Root: row.project}
}

// agentRow is one selectable row in the Agents panel: an agent from a group of
// the inbox, or one of the local daemon's sessions.
type agentRow struct {
	id      string
	name    string
	project string
	session bool
}

// line is one display line of the Agents panel: a group header, or a row.
type line struct {
	header bool
	text   string
	// row is the index into the selectable rows, or -1 on a header. The
	// cursor indexes the selectable rows, so it never lands on a header.
	row int
}

// agentLines builds the Agents panel's display list and its selectable rows.
// The display list is groups in order — needs you, running, ready, earlier —
// each preceded by a header when non-empty, then a Sessions group for every
// session of every child of the local daemon. The selectable rows are the same
// without the headers.
func (m Model) agentLines() (lines []line, rows []agentRow) {
	group := func(header string, ids []string) {
		groupRows := make([]agentRow, 0, len(ids))
		for _, id := range ids {
			a, ok := m.agentByID(id)
			if !ok || !m.agentVisible(a) {
				continue
			}
			groupRows = append(groupRows, agentRow{id: a.ID, name: agentName(a), project: a.Project})
		}
		if len(groupRows) == 0 {
			return
		}
		lines = append(lines, line{header: true, text: header, row: -1})
		for _, r := range groupRows {
			lines = append(lines, line{text: r.name, row: len(rows)})
			rows = append(rows, r)
		}
	}
	group("Needs you", m.state.Inbox.Groups.NeedsYou)
	group("Running", m.state.Inbox.Groups.Running)
	group("Ready", m.state.Inbox.Groups.Ready)
	group("Earlier", m.state.Inbox.Groups.Earlier)

	if m.state.Daemon != nil {
		sessions := make([]agentRow, 0, len(m.state.Daemon.Children))
		for _, child := range m.state.Daemon.Children {
			for _, s := range child.Sessions {
				sessions = append(sessions, agentRow{id: s.ID, name: s.ID, project: child.Root, session: true})
			}
		}
		if len(sessions) > 0 {
			lines = append(lines, line{header: true, text: "Sessions", row: -1})
			for _, r := range sessions {
				lines = append(lines, line{text: r.name, row: len(rows)})
				rows = append(rows, r)
			}
		}
	}
	return lines, rows
}

// agentByID finds an agent in the last state by ID.
func (m Model) agentByID(id string) (contract.AgentStatus, bool) {
	for _, a := range m.state.Agents {
		if a.ID == id {
			return a, true
		}
	}
	return contract.AgentStatus{}, false
}

// agentVisible reports whether an agent survives the Agents filter: a
// case-insensitive substring of its name or its project. Sessions are never
// filtered.
func (m Model) agentVisible(a contract.AgentStatus) bool {
	if m.filter == "" {
		return true
	}
	f := strings.ToLower(m.filter)
	return strings.Contains(strings.ToLower(a.Name), f) || strings.Contains(strings.ToLower(a.Project), f)
}

// agentName is an agent's Name, else the first 8 characters of its ID.
func agentName(a contract.AgentStatus) string {
	if a.Name != "" {
		return a.Name
	}
	return shortID(a.ID)
}

// shortID is the first 8 characters of id. It cuts on a rune, so a
// multi-byte character is never split.
func shortID(id string) string {
	runes := []rune(id)
	if len(runes) > 8 {
		return string(runes[:8])
	}
	return id
}

// rowIndex finds id in rows.
func rowIndex(rows []agentRow, id string) (int, bool) {
	if id == "" {
		return 0, false
	}
	for i, r := range rows {
		if r.id == id {
			return i, true
		}
	}
	return 0, false
}

// clamp confines v to [lo, hi].
func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
