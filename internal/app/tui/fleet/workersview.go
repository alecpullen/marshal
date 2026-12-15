package fleet

// The Floor's workers section and health panel as they are drawn (Floor design
// D1, D5; plan 4). The section sits under the attention list and is one summary
// line until it is opened with w; opened, it lists the running workers, then the
// lanes of the host's queue, then the parked sessions folded into a count that p
// opens. Its facts and its order come from workers.go, which is the Studio's
// rack model ported to Go.

import (
	"fmt"
	"strconv"
	"strings"

	"marshal/internal/app/tui/chrome"
	"marshal/internal/app/tui/glyph"
)

const (
	// floorWorkerRoleCells, floorWorkerIDCells and floorWorkerRanCells are a
	// worker row's fixed columns: the role at "Implementer"'s width, the item's
	// short id, and the trailing column at the widest it draws — "23h 45m" for a
	// running worker, "Needs you" for a parked one. Every row's summary line
	// lines up down the list.
	floorWorkerRoleCells = 11
	floorWorkerIDCells   = 8
	floorWorkerRanCells  = 9
)

// floorWorkerLineKind is what one line of the open section draws.
type floorWorkerLineKind int

const (
	floorWorkerLineWorker        floorWorkerLineKind = iota // a live worker, selectable
	floorWorkerLineLanesLabel                               // the lanes' heading
	floorWorkerLineLane                                     // one lane of the host's queue
	floorWorkerLineParkedHeading                            // the parked group's folding heading
	floorWorkerLineParkedRow                                // a parked worker, selectable
	floorWorkerLineEmpty                                    // "No active workers"
)

// floorWorkerLine is one display line of the workers section, as floorLine is
// one of the attention list's: its kind, and the slot it draws. row is its index
// among the section's selectable rows, or -1 where the cursor cannot land; count
// is the parked group's size, for its heading.
type floorWorkerLine struct {
	kind  floorWorkerLineKind
	row   int
	count int
	slot  floorRackSlot
}

// rackSlots is the workers section's slots as the last state has them: the
// Floor's own orders, the fleet's agents, the host's queue and the clock. The
// agents the factory's items hold are its workers; what they do not hold is the
// fleet's own, which the section lists beside them while it runs or waits.
func (m Model) rackSlots() []floorRackSlot {
	claimed := make(map[string]bool)
	for _, item := range m.state.Factory.Items {
		for _, worker := range item.Workers {
			if worker.AgentID != "" {
				claimed[worker.AgentID] = true
			}
		}
	}
	return floorRackSlots(m.state.Server, m.floorOrderList(), m.state.Agents, claimed, m.state.Factory.Queue, m.now())
}

// workerLines builds the section's display lines and its selectable rows: the
// running workers first, then the lanes, then the parked group — whose rows are
// selectable only while it is open (D1).
func (m Model) workerLines() (lines []floorWorkerLine, rows []floorRackSlot) {
	var live, lanes, parked []floorRackSlot
	for _, slot := range m.rackSlots() {
		switch {
		case slot.Lane:
			lanes = append(lanes, slot)
		case slot.Parked:
			parked = append(parked, slot)
		default:
			live = append(live, slot)
		}
	}
	if len(live) == 0 {
		lines = append(lines, floorWorkerLine{kind: floorWorkerLineEmpty, row: -1})
	}
	for _, slot := range live {
		lines = append(lines, floorWorkerLine{kind: floorWorkerLineWorker, row: len(rows), slot: slot})
		rows = append(rows, slot)
	}
	if len(lanes) > 0 {
		lines = append(lines, floorWorkerLine{kind: floorWorkerLineLanesLabel, row: -1})
		for _, slot := range lanes {
			lines = append(lines, floorWorkerLine{kind: floorWorkerLineLane, row: -1, slot: slot})
		}
	}
	if len(parked) > 0 {
		lines = append(lines, floorWorkerLine{kind: floorWorkerLineParkedHeading, row: -1, count: len(parked)})
		if m.workersParked {
			for _, slot := range parked {
				lines = append(lines, floorWorkerLine{kind: floorWorkerLineParkedRow, row: len(rows), slot: slot})
				rows = append(rows, slot)
			}
		}
	}
	return lines, rows
}

// workerCursorIndex is the index of the row the section's cursor is on, clamped
// to the rows there are.
func (m Model) workerCursorIndex() int {
	_, rows := m.workerLines()
	if len(rows) == 0 {
		return 0
	}
	return clamp(m.workerCursor, 0, len(rows)-1)
}

// selectedWorker is the worker row the section's cursor is on, and whether there
// is one.
func (m Model) selectedWorker() (floorRackSlot, bool) {
	_, rows := m.workerLines()
	if len(rows) == 0 {
		return floorRackSlot{}, false
	}
	return rows[m.workerCursorIndex()], true
}

// panelFloorWorkers draws the workers section: one summary line while it is
// closed (D1), and a framed list while it is open — the running workers, the
// lanes and the parked group — scrolling around the cursor.
func (m Model) panelFloorWorkers(outer, h int) string {
	if !m.workersOpen {
		// Closed, the section is the one line the Studio's collapsed rack is:
		// its label and the facts a person reads without opening it.
		lines := []string{padTo(cut(m.floorWorkersSummary(), outer), outer)}
		for len(lines) < max(h, 1) {
			lines = append(lines, padTo("", outer))
		}
		return strings.Join(lines[:max(h, 1)], "\n")
	}
	focused := m.focus == focusWorkers
	f := m.state.Factory
	switch {
	case f.Absent:
		return m.frame("Workers", "", []string{m.plain("this host has no factory")}, outer, h, focused)
	case !f.Loaded:
		return m.frame("Workers", "", []string{m.connecting()}, outer, h, focused)
	}

	lines, rows := m.workerLines()
	inner := max(outer-4, 1)
	cursor := m.workerCursorIndex()
	body := make([]string, 0, len(lines))
	focusLine := 0
	for _, ln := range lines {
		if ln.row >= 0 && ln.row == cursor {
			focusLine = len(body)
		}
		switch ln.kind {
		case floorWorkerLineLanesLabel:
			body = append(body, padTo(m.plain("Lanes"), inner))
		case floorWorkerLineLane:
			body = append(body, m.workerLaneLine(ln.slot, inner))
		case floorWorkerLineParkedHeading:
			body = append(body, padTo(m.workerParkedHeading(ln.count), inner))
		case floorWorkerLineEmpty:
			body = append(body, padTo(m.plain("No active workers"), inner))
		default:
			body = append(body, m.workerRowLine(ln.slot, inner, ln.row >= 0 && ln.row == cursor))
		}
	}
	if room := max(h-2, 0); room > 0 && len(body) > room {
		body = splitLines(chrome.ClipLines(body, focusLine, room, m.th))
	}
	return m.frame("Workers", strconv.Itoa(len(rows)), body, outer, h, focused)
}

// floorWorkersSummary is the closed section's line: its label, and the Studio's
// summary facts — "8 of 8 lanes busy · 5 running · 31 parked" — which are what a
// person reads without opening it.
func (m Model) floorWorkersSummary() string {
	label := m.plain(glyph.DisclosureCollapsed + " Workers")
	f := m.state.Factory
	if f.Absent || !f.Loaded {
		return label
	}
	return label + " " + m.mutedCell("· "+floorSummarizeRack(m.rackSlots()).line())
}

// workerRowLine draws one worker's row: its role, its item's short id, what it
// is doing and how long it has run — or, for a parked worker, the item's title
// and the word that its item waits for the person, as the Studio's parked rows
// say.
func (m Model) workerRowLine(slot floorRackSlot, inner int, selected bool) string {
	role := padTo(m.plain(cut(slot.Role, floorWorkerRoleCells)), floorWorkerRoleCells)

	detail, tail := slot.Summary, m.mutedCell(slot.RanFor)
	if slot.Parked {
		detail = slot.Title
		// A parked worker is resting, so it shows no age; the status's word is
		// drawn only when its item waits on the person.
		tail = m.mutedCell("")
		if slot.ItemNeedsYou {
			tail = m.warn("Needs you")
		}
	}
	// A worker of an item carries its item's short id. One of the fleet's own
	// sessions holds no item, so its row gives the id's cells to what it is
	// doing rather than to a column of blanks.
	detailCells := max(inner-floorWorkerRoleCells-floorWorkerRanCells-2, 1)
	segs := []string{role, " "}
	if slot.ItemID != "" {
		id := padTo(m.plain(cut(shortID(slot.ItemID), floorWorkerIDCells)), floorWorkerIDCells)
		detailCells = max(inner-floorWorkerRoleCells-floorWorkerIDCells-floorWorkerRanCells-3, 1)
		segs = append(segs, id, " ")
	}
	segs = append(segs,
		padTo(m.plain(cut(detail, detailCells)), detailCells), " ",
		padLeft(tail, floorWorkerRanCells),
	)
	return padTo(m.joinSelection(segs, selected), inner)
}

// workerLaneLine draws one lane: its number, and the order that holds it or
// "Free" (the Studio's compact lane chip).
func (m Model) workerLaneLine(slot floorRackSlot, inner int) string {
	code := padTo(m.plain(fmt.Sprintf("L%d", slot.Number)), 3)
	name := m.plain(cut(shortID(slot.ItemID), max(inner-4, 1)))
	if slot.Free {
		name = m.mutedCell("Free")
	}
	return padTo(cut(code+" "+name, inner), inner)
}

// workerParkedHeading is the parked group's heading: how many rows it folds
// away, and the chevron p turns.
func (m Model) workerParkedHeading(parked int) string {
	mark := glyph.DisclosureCollapsed
	if m.workersParked {
		mark = glyph.DisclosureExpanded
	}
	return m.plain(fmt.Sprintf("%s %d parked", mark, parked))
}
