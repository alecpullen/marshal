package fleet

// The factory's health as the right panel draws it (Floor design D1, plan 4
// task 2): the scheduler's state, its last pass and how long ago that was, the
// host's lanes, a paused forge, and then the Studio's own rows for whatever is
// wrong. h shows and hides it; the status line's health line turns to the
// warning colour while there is a row to read.

import (
	"marshal/web/bridge/contract"
)

// panelFloorHealth draws the factory's own health in the right panel: an
// overview in key/value lines, then the Studio's sentences for the troubles its
// health block reports (factoryHealthRows).
func (m Model) panelFloorHealth(outer, h int) string {
	focused := m.focus == focusRight
	f := m.state.Factory
	switch {
	case f.Absent:
		return m.frame("Health", "", []string{m.plain("this host has no factory")}, outer, h, focused)
	case !f.Loaded:
		return m.frame("Health", "", []string{m.connecting()}, outer, h, focused)
	}

	inner := max(outer-4, 1)
	body := []string{
		m.kvCell("scheduler", m.schedulerCell(f.Health)),
		m.kv("last pass", floorLastPassWords(f.Health, m.now())),
	}
	if f.Queue != nil {
		body = append(body, m.kv("lanes", floorLanesWords(f.Queue)))
	}
	if f.Health == nil {
		// An absent answer is not health: an older bridge serves no health route,
		// and saying so is not saying the factory is well or unwell. The sentence
		// fits the right panel at its narrowest width.
		body = append(body, "", m.plain("this host reports no health"))
	}
	for _, row := range floorHealthRows(m.state.Server, f.Health, m.now()) {
		body = append(body, "", m.plain(row.Name))
		for _, ln := range wrapText(row.Description, inner) {
			body = append(body, m.plain(ln))
		}
		if row.Value != "" {
			body = append(body, m.mutedCell(row.Value))
		}
	}
	return m.frame("Health", "", body, outer, h, focused)
}

// schedulerCell is the scheduler's state in its colour: the warning colour for a
// stopped factory, and the plain one otherwise.
func (m Model) schedulerCell(health *contract.FactoryHealth) string {
	word := floorSchedulerWord(health)
	if health != nil && health.Scheduler == "stopped" {
		return m.warn(word)
	}
	return m.plain(word)
}

// floorHealthWarns reports whether the factory would show a warning: the
// Studio's health block draws a row exactly for trouble, so a row is what turns
// the status line's health line to the warning colour.
func (m Model) floorHealthWarns() bool {
	f := m.state.Factory
	if f.Absent || !f.Loaded {
		return false
	}
	return len(floorHealthRows(m.state.Server, f.Health, m.now())) > 0
}
