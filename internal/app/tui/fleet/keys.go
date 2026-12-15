package fleet

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"marshal/web/bridge/contract"
)

// handleKey applies one key press. While the filter input is open it owns the
// printable keys, so a letter typed into the filter never acts on the screen.
func (m Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	// A refusal's sentence stays in the status line until the next key (Floor
	// plan 3, task 2): the person reads the bridge's words, then gets on with
	// it.
	if m.status.sticky {
		m.status = statusLine{}
	}
	// ctrl+c quits from everywhere, the filter input included.
	if msg.String() == "ctrl+c" {
		return m, m.quit()
	}
	// The help overlay covers the screen, so it takes every key while it is
	// open: ?, esc and q close it, and nothing it hides — a modal, an approval,
	// a cursor move — acts behind it.
	if m.help {
		switch msg.String() {
		case "?", "esc", "q":
			m.help = false
		}
		return m, nil
	}
	if m.filtering {
		if msg.Code == tea.KeyTab {
			// Tab leaves the filter, keeping its text, and moves the focus
			// on: the panel keys answer again.
			m.filtering = false
			m.cycleFocus(msg.Mod.Contains(tea.ModShift))
			return m, nil
		}
		return m.handleFilterKey(msg)
	}

	// An open modal takes every key while it is open (decision 5).
	if m.modal != nil {
		return m.modal.update(m, msg)
	}
	// The Floor's answer input owns every key while it is open, so a typed
	// answer can carry any letter (Floor plan 3, task 2).
	if m.answerFor.item != "" {
		return m.floorAnswerKey(msg)
	}
	// An open approval answers y and n, and esc closes it (decision 4).
	// Everything else falls through to the screen. The prompt is drawn only
	// for the selected agent, so it answers only while its agent is selected.
	if m.answer != "" && m.answer == m.selected {
		if next, cmd, handled := m.answerKey(msg); handled {
			return next, cmd
		}
	}

	if msg.Code == tea.KeyTab {
		m.cycleFocus(msg.Mod.Contains(tea.ModShift))
		return m, nil
	}

	// The cursor keys move whichever of the two list panels has focus, or the
	// Diff tab's file while the right panel has focus.
	switch msg.Code {
	case tea.KeyDown:
		m.moveCursor(1)
		return m, tea.Batch(m.syncDiff(), m.syncFloorDetail())
	case tea.KeyUp:
		m.moveCursor(-1)
		return m, tea.Batch(m.syncDiff(), m.syncFloorDetail())
	case tea.KeyLeft:
		// ← and → walk the timeline's second cursor: the spans of the selected
		// item, which the status line reads out (Floor D5). The list has no
		// second cursor, so the keys do nothing there.
		if m.layout == layoutFloor && m.view == floorViewTimeline {
			m.moveFloorSpan(-1)
		}
		return m, nil
	case tea.KeyRight:
		if m.layout == layoutFloor && m.view == floorViewTimeline {
			m.moveFloorSpan(1)
		}
		return m, nil
	case tea.KeyEnter:
		// ⏎ settles an intake item in Needs you (decision 8); on any other
		// row it opens that row. The filter has already taken its own Enter
		// above, so this one never types.
		if m.layout == layoutFloor {
			// ⏎ on a worker in the open section opens its session, as the
			// Agents panel's ⏎ does (plan 4 task 1); on a row of the list it
			// opens the item in the detail panel (Floor design D1, D5).
			if m.focus == focusWorkers && m.workersOpen {
				return m.openWorker()
			}
			// The Floor's row opens its item in the detail panel; the item's
			// own actions are on the number keys there (Floor design D1, D5,
			// plan 3).
			if _, ok := m.selectedFloorRow(); ok {
				// The item's own detail is what the list's ⏎ opens, so the
				// health panel yields its place to it.
				m.healthOpen = false
				m.focus = focusRight
				return m, m.syncFloorDetail()
			}
			return m, nil
		}
		if m.focus == focusNeedsYou {
			if _, ok := m.intakeItem(); ok {
				return m.openIntake()
			}
		}
		return m.openRow()
	case tea.KeyEsc:
		m.zoom = false
		return m, nil
	}

	switch msg.String() {
	case "q":
		return m, m.quit()
	case "F":
		return m, m.toggleLayout()
	case "g":
		// g cycles the Floor's grouping: Waiting on, Programme, Stage (D4).
		// The timeline is grouped by programme whatever the grouping is, so g
		// acts only on the list: in the timeline it would change nothing on
		// screen and re-group the list behind it.
		if m.layout == layoutFloor && m.view == floorViewList {
			m.setGrouping(m.grouping.next())
		}
	case "t":
		// t switches the Floor's left column between its attention list and the
		// timeline (Floor D5). The agents layout has no timeline.
		if m.layout == layoutFloor {
			m.toggleView()
		}
	case "w":
		// w opens and closes the Floor's workers section (plan 4 task 1).
		if m.layout == layoutFloor {
			m.toggleWorkers()
		}
	case "p":
		// p opens and closes the parked group inside the open section.
		if m.layout == layoutFloor {
			m.toggleParkedWorkers()
		}
	case "h":
		// h shows the factory's health in the right panel (plan 4 task 2).
		if m.layout == layoutFloor {
			m.toggleHealth()
		}
	case "a":
		return m.openSelected()
	case "n":
		return m.openSpawn()
	case "x":
		return m.cancelSelected()
	case "f":
		return m.openFinish()
	case "v":
		return m.verifySelected()
	case "j":
		m.moveCursor(1)
		return m, tea.Batch(m.syncDiff(), m.syncFloorDetail())
	case "k":
		m.moveCursor(-1)
		return m, tea.Batch(m.syncDiff(), m.syncFloorDetail())
	case "J":
		// The diff scrolls a row at a time while its tab is shown.
		if m.layout == layoutAgents && m.focus == focusRight && m.tab == diffTab {
			m.scrollDiff(1)
		}
	case "K":
		if m.layout == layoutAgents && m.focus == focusRight && m.tab == diffTab {
			m.scrollDiff(-1)
		}
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		// In the Floor layout the right panel has no tabs, so the number keys
		// mean the ask's actions there (Floor plan 3, task 2).
		if m.layout == layoutFloor {
			return m.floorActionKey(int(msg.String()[0] - '0'))
		}
		switch msg.String() {
		case "1":
			m.tab = 1
		case "2":
			m.tab = diffTab
		case "3":
			m.tab = 3
		}
	case "z":
		m.zoom = !m.zoom
	case "/":
		// The filter is the Agents panel's, so it starts there — and only in
		// the agents layout. The Floor does not draw that panel, so a filter
		// opened on it would swallow every printable key and narrow a list
		// nobody can see.
		if m.layout == layoutAgents {
			m.focus = focusAgents
			m.filtering = true
		}
	case "r":
		// The Diff tab's reads are retried by hand: a read that failed clears
		// what it asked for, and this issues it again. Retrying on every state
		// tick would hammer a bridge that is failing.
		if m.layout == layoutAgents && m.focus == focusRight && m.tab == diffTab {
			m.diff.agent = ""
			m.diff.path = ""
		}
	case "?":
		m.help = !m.help
	}
	// The Diff tab follows the keys: a move to another agent reads its files,
	// and a move between files reads the one under the cursor. Every other key
	// leaves nothing to read.
	cmd := m.syncDiff()
	return m, cmd
}

// openRow ends the program with the selected row's target, so the loop can
// attach to it. A row with nothing to open — an intake item, which ⏎ settles
// instead, or no selection — leaves the screen running.
func (m Model) openRow() (tea.Model, tea.Cmd) {
	_, rows := m.agentLines()
	target := m.openTarget(rows)
	if target == (Target{}) {
		return m, nil
	}
	m.target = target
	return m, m.quit()
}

// cancelSelected stops the selected agent's turn (decision 7), with no
// confirmation, as the web UI's stop has none. Only a running agent has a turn
// to stop: anywhere else x does nothing.
func (m Model) cancelSelected() (tea.Model, tea.Cmd) {
	row, ok := m.selectedRow()
	if !ok || row.session {
		return m, nil
	}
	a, ok := m.agentByID(row.id)
	if !ok || a.Status != contract.AgentRunning {
		return m, nil
	}
	if m.refusedWhileDown() {
		return m, nil
	}
	return m, m.cancelCmd(a)
}

// cancelCmd stops the agent's turn in a command, bounded by actionTimeout.
func (m Model) cancelCmd(a contract.AgentStatus) tea.Cmd {
	f, id, name := m.fleet, a.ID, agentName(a)
	seq := m.nextActionSeq()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		return actionDoneMsg{what: "cancel", name: name, err: f.Cancel(ctx, id), seq: seq}
	}
}

// handleFilterKey applies one key press while the Agents filter input is open:
// printable characters extend the filter, backspace shortens it, enter keeps it
// and leaves the input, and esc clears it and leaves the input.
func (m Model) handleFilterKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.Code {
	case tea.KeyEnter:
		m.filtering = false
		return m, nil
	case tea.KeyEsc:
		m.filter = ""
		m.filtering = false
		m.reconcile()
		return m, nil
	case tea.KeyBackspace:
		if m.filter != "" {
			runes := []rune(m.filter)
			m.filter = string(runes[:len(runes)-1])
			m.reconcile()
		}
		return m, nil
	}
	if msg.Text != "" {
		m.filter += msg.Text
		m.reconcile()
	}
	return m, nil
}

// cycleFocus moves the focus to the next panel, or to the previous one when
// shift is held. The Floor layout cycles its own panels — the list, the workers
// section while it is open, and the right panel (Floor design D1; plan 4 task
// 1) — so a closed section takes no step.
func (m *Model) cycleFocus(back bool) {
	if m.layout == layoutFloor {
		next := []int{focusAgents}
		if m.workersOpen {
			next = append(next, focusWorkers)
		}
		next = append(next, focusRight)
		at := 0
		for i, panel := range next {
			if panel == m.focus {
				at = i
			}
		}
		if back {
			at = (at + len(next) - 1) % len(next)
		} else {
			at = (at + 1) % len(next)
		}
		m.focus = next[at]
		return
	}
	if back {
		m.focus = (m.focus + focusCount - 1) % focusCount
	} else {
		m.focus = (m.focus + 1) % focusCount
	}
}

// moveCursor moves the focused panel's cursor by delta: a list panel's row, or
// the Diff tab's file while the right panel has focus. Moving in Needs you
// selects that item's agent, so the right panel follows it. In the Floor layout
// it moves the attention list's cursor — which never lands on a group header —
// or the workers section's, while that section has the focus.
func (m *Model) moveCursor(delta int) {
	if m.layout == layoutFloor {
		switch m.focus {
		case focusRight:
		case focusWorkers:
			m.moveWorkers(delta)
		default:
			m.moveFloor(delta)
		}
		return
	}
	switch m.focus {
	case focusAgents:
		m.moveAgents(delta)
	case focusNeedsYou:
		m.moveNeedsYou(delta)
	case focusRight:
		// The right panel's only list is the Diff tab's files. Its read
		// follows the cursor, from the key handler's syncDiff.
		if m.tab != diffTab || len(m.diff.files) == 0 {
			return
		}
		m.diff.cursor = clamp(m.diff.cursor+delta, 0, len(m.diff.files)-1)
	}
}

// moveAgents moves the Agents panel's cursor over its selectable rows — never
// onto a group header — and selects the row it lands on.
func (m *Model) moveAgents(delta int) {
	_, rows := m.agentLines()
	if len(rows) == 0 {
		return
	}
	m.agentCursor = clamp(m.agentCursor+delta, 0, len(rows)-1)
	m.selected = rows[m.agentCursor].id
	m.closeStaleAnswer()
}

// closeStaleAnswer drops an inline approval once the selection has left its
// agent: the prompt is drawn only for the selected agent, so nothing may
// answer it after the cursor moves on.
func (m *Model) closeStaleAnswer() {
	if m.answer != "" && m.answer != m.selected {
		m.closeAnswer()
	}
}

// moveNeedsYou moves the Needs you panel's cursor over the queue and selects
// the agent of the item it lands on. An intake item names no agent, so the
// selection stays where it was.
func (m *Model) moveNeedsYou(delta int) {
	queue := m.state.Inbox.Queue
	if len(queue) == 0 {
		return
	}
	m.needsCursor = clamp(m.needsCursor+delta, 0, len(queue)-1)
	item := queue[m.needsCursor]
	if item.Kind != contract.InboxItemAgent || item.AgentID == "" {
		return
	}
	m.selected = item.AgentID
	// Keep the Agents panel on the same row, since the selection is by ID.
	if _, rows := m.agentLines(); len(rows) > 0 {
		if idx, ok := rowIndex(rows, item.AgentID); ok {
			m.agentCursor = idx
		}
	}
	m.closeStaleAnswer()
}
