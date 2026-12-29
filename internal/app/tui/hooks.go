package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"marshal/internal/acpwire"
	"marshal/internal/app/tui/dock"
)

// openHooks opens a fresh hooks management panel and asks the session for
// req (list by default). The panel starts on the list page; an inspect reply
// opens the detail page once it arrives.
func (m *Model) openHooks(req acpwire.HooksRequest) tea.Cmd {
	p := newHooksPanel()
	m.dock.Open(p)
	if req.Action == "" {
		req.Action = "list"
	}
	return p.start(req)
}

// requestHooks queues the panel's management call off the Update goroutine.
// It captures the session, request, panel and serial so a late reply from a
// replaced session or a closed panel is ignored.
func (m *Model) requestHooks(msg hooksRequestMsg) tea.Cmd {
	p := msg.panel
	if p == nil {
		return nil
	}
	sess := m.sess
	sessionID := sess.ID()
	serial := p.pendingSeq
	req := msg.req
	m.enqueueCall(func(mm *Model) callRun {
		return func(ctx context.Context) callOutcome {
			reply, err := sess.Hooks(ctx, req)
			return func(mm *Model) tea.Cmd {
				if mm.sess.ID() != sessionID {
					return nil
				}
				if mm.dock.Panel() != dock.Panel(p) {
					return nil
				}
				if p.pendingSeq != serial {
					return nil
				}
				return mm.applyHooksReply(p, serial, req, reply, err)
			}
		}
	})
	return nil
}

// applyHooksReply folds a reply into the panel, mirrors the global visibility
// and the non-modal pending review notice from session state, and refreshes
// the transcript.
func (m *Model) applyHooksReply(p *hooksPanel, serial int, req acpwire.HooksRequest, reply acpwire.HooksReply, err error) tea.Cmd {
	cmd := p.applyReply(serial, req, reply, err)
	if err == nil && reply.ErrorCode == "" {
		if reply.Visibility != "" {
			m.hookVisibility = reply.Visibility
		}
		// The pending-group notice is driven by the authoritative list reply
		// only: one note per changed set, cleared when the list empties.
		if req.Action == "list" {
			m.updateHookPending(reply.Items)
		}
	}
	m.refreshViewport()
	return cmd
}

// updateHookPending notes one non-modal link for a changed pending review set.
// The same set never notes twice; a changed set notes once again.
func (m *Model) updateHookPending(items []acpwire.HookInfo) {
	var keys, names []string
	for _, it := range items {
		if it.State == "needs_approval" || it.State == "changed" {
			keys = append(keys, it.Source+":"+it.ID+"@"+it.Fingerprint+"@"+it.State)
			names = append(names, it.Source+":"+it.ID)
		}
	}
	sig := strings.Join(keys, ",")
	if sig == "" {
		m.hookPendingSet = ""
		return
	}
	if sig == m.hookPendingSet {
		return
	}
	m.hookPendingSet = sig
	m.note(fmt.Sprintf("Hooks need review (%d): %s — open /hooks to review", len(names), strings.Join(names, ", ")))
}

// hookTurnExpanded reports whether the hook block of turnID is expanded.
func (m *Model) hookTurnExpanded(turnID string) bool {
	if m.hookExpanded == nil {
		return false
	}
	return m.hookExpanded[turnID]
}

// toggleHookTurn flips the expansion of one turn's hook block.
func (m *Model) toggleHookTurn(turnID string) {
	if turnID == "" {
		return
	}
	if m.hookExpanded == nil {
		m.hookExpanded = map[string]bool{}
	}
	m.hookExpanded[turnID] = !m.hookExpanded[turnID]
	m.invalidateTranscript()
}

// hookActivityKept applies the visibility preference to one activity record:
// minimal keeps warnings, enforcement and interventions; normal adds
// successful automation but suppresses silent native passes; detailed keeps
// everything.
func hookActivityKept(a acpwire.HookActivity, visibility string) bool {
	silent := !a.Intervention && (a.Category == "" || a.Category == "pass" || a.Category == "ok" ||
		a.Category == "silent" || a.Category == "allow")
	switch visibility {
	case "detailed":
		return true
	case "minimal":
		return !silent
	default:
		if silent && a.Source == "builtin" {
			return false
		}
		return true
	}
}

func (m *Model) hookVisibilityOrNormal() string {
	if m.hookVisibility == "" {
		return "normal"
	}
	return m.hookVisibility
}

// renderHookBlock renders one turn's hook summary, activity and blocked
// checkpoint with the model's visibility preference and expansion state.
func (m *Model) renderHookBlock(turn *acpwire.WireNode, width int) string {
	if turn == nil {
		return ""
	}
	vis := m.hookVisibilityOrNormal()
	filtered := *turn
	if vis != "detailed" {
		var acts []acpwire.HookActivity
		for _, a := range turn.HookActivity {
			if hookActivityKept(a, vis) {
				acts = append(acts, a)
			}
		}
		filtered.HookActivity = acts
	}
	out := renderHookTurn(&filtered, m.hookTurnExpanded(turn.ID), width)
	if out != "" && m.hookRetryPending[turn.ID] {
		out += "\nRetry check pending…"
	}
	if out == "" || m.hookFocusTurn != turn.ID {
		return out
	}
	return out + "\nFocus: " + m.hookFocusActionLabel(turn) + "  (←→ action · ↵ run · esc leave)"
}

// renderHookTurn renders one turn's hook projection. An absent projection
// renders nothing. The draft appears only when expanded and is marked as not
// accepted.
func renderHookTurn(turn *acpwire.WireNode, expanded bool, width int) string {
	if turn == nil || (turn.HookEvidence == nil && len(turn.HookActivity) == 0 && turn.BlockedCompletion == nil) {
		return ""
	}
	w := max(width-4, 24)
	var lines []string
	add := func(s string) {
		for _, row := range strings.Split(wrapText(s, w), "\n") {
			lines = append(lines, row)
		}
	}
	marker := "▸"
	if expanded {
		marker = "▾"
	}
	ev := turn.HookEvidence
	acts := turn.HookActivity
	interventions := 0
	for _, a := range acts {
		if a.Intervention {
			interventions++
		}
	}
	if ev != nil {
		line := fmt.Sprintf("%s %s · %d check(s) · %d intervention(s)", marker, hookEvidenceWord(ev.Summary), len(ev.Checks), interventions)
		if ev.Freshness != "" && ev.Freshness != "fresh" {
			line += " · " + ev.Freshness
		}
		add(line)
		showChecks := expanded || ev.Summary == "failed" || ev.Summary == "unverified" || ev.Freshness == "stale" || ev.Freshness == "unknown"
		if showChecks {
			// Outstanding failures stay visible even when the checks are
			// stale; the history order is the agent's.
			for _, c := range ev.Checks {
				if c.Superseded && !expanded {
					continue
				}
				outcome := c.Outcome
				if outcome == "" {
					outcome = "incomplete"
				}
				cmd := c.DisplayCommand
				if cmd == "" {
					cmd = c.Identity
				}
				if cmd == "" {
					cmd = c.Tool
				}
				if cmd == "" {
					cmd = "check"
				}
				det := fmt.Sprintf("  · %s: %s", outcome, cmd)
				if c.Step > 0 {
					det += fmt.Sprintf(" · step %d", c.Step)
				} else {
					det += " · step unknown"
				}
				if c.Superseded {
					det += " · superseded"
				}
				if c.ExitCode != nil {
					det += fmt.Sprintf(" · exit %d", *c.ExitCode)
				}
				if c.DurationMS != nil {
					det += fmt.Sprintf(" · %dms", *c.DurationMS)
				}
				if c.Directory != "" {
					det += " · " + c.Directory
				}
				if len(c.Paths) > 0 {
					det += " · paths: " + strings.Join(c.Paths, ", ")
				} else if c.PathsKnown {
					det += " · paths: (known, none)"
				}
				add(det)
			}
			if len(ev.ChangesSince) > 0 {
				add("Changes since check: " + strings.Join(ev.ChangesSince, ", "))
			} else if !ev.ChangesKnown && ev.Summary != "not_applicable" {
				add("Changes since check: unknown")
			}
		}
	}
	if ev == nil && len(acts) > 0 {
		add(fmt.Sprintf("%s Hook activity · %d intervention(s)", marker, interventions))
	}
	if ev == nil || expanded || interventions > 0 || ev.Summary == "failed" {
		for _, a := range acts {
			if !a.Intervention && !expanded && ev != nil {
				continue
			}
			if !a.Intervention && !expanded && ev == nil {
				continue
			}
			line := fmt.Sprintf("  · %s:%s · %s · %s", a.Source, a.ID, a.Event, nonEmpty(a.Category, "ok"))
			if a.Intervention {
				line += " · intervention"
			}
			if a.Step > 0 {
				line += fmt.Sprintf(" · step %d", a.Step)
			}
			if a.DurationMS > 0 {
				line += fmt.Sprintf(" · %dms", a.DurationMS)
			}
			if a.Limit > 0 {
				line += fmt.Sprintf(" · budget %d/%d", a.Used, a.Limit)
			}
			if a.Reason != "" {
				line += " · " + a.Reason
			}
			add(line)
		}
	}
	if b := turn.BlockedCompletion; b != nil {
		cause := nonEmpty(b.Cause, "completion blocked")
		line := "Blocked: " + cause
		if b.ChangesKnown {
			line += " · changes kept"
			if len(b.PreservedChanges) > 0 {
				line += " · " + strings.Join(b.PreservedChanges, ", ")
			}
		} else {
			line += " · changes unknown"
		}
		if b.Freshness != "" && b.Freshness != "fresh" {
			line += " · " + b.Freshness
		}
		add(line)
		if len(b.Failed) > 0 {
			var ids []string
			for _, f := range b.Failed {
				ids = append(ids, f.Source+":"+f.ID)
			}
			add("Hooks: " + strings.Join(ids, ", "))
		}
		if !b.CanRetry {
			add("Retry check is unavailable until the block settles")
		}
		if b.Draft != "" {
			if expanded {
				add("▾ Draft (not accepted, expandable only):")
				for _, row := range strings.Split(b.Draft, "\n") {
					add("    " + row)
				}
			} else {
				add("▸ Draft")
			}
		}
		add("Retry check   View hook   Manage hooks")
	}
	return strings.Join(lines, "\n")
}

func hookEvidenceWord(summary string) string {
	switch summary {
	case "passed":
		return "Checks passed"
	case "failed":
		return "Checks failed"
	case "unverified":
		return "Checks unverified"
	case "not_applicable":
		return "Checks not applicable"
	case "unavailable":
		return "Checks unavailable"
	case "", "unknown":
		return "Checks unknown"
	}
	return "Checks " + safeText(summary)
}

// hookTurnActions returns the selectable actions for one turn's hook block.
func hookTurnActions(turn *acpwire.WireNode) []string {
	if turn == nil {
		return nil
	}
	if turn.BlockedCompletion != nil {
		return []string{"Retry check", "View hook", "Manage hooks", "Expand"}
	}
	if turn.HookEvidence != nil || len(turn.HookActivity) > 0 {
		return []string{"Expand", "Manage hooks"}
	}
	return nil
}

func (m *Model) hookFocusActionLabel(turn *acpwire.WireNode) string {
	actions := hookTurnActions(turn)
	if len(actions) == 0 {
		return ""
	}
	idx := m.hookFocusAction % len(actions)
	return actions[idx]
}

// handleHookFocusKey routes keys for a focused hook block through Update.
func (m *Model) handleHookFocusKey(msg tea.Msg) (tea.Model, tea.Cmd, bool) {
	if m.hookFocusTurn == "" {
		return *m, nil, false
	}
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return *m, nil, false
	}
	// Typing in the composer leaves the focus alone: the block only owns keys
	// while the input is empty.
	if m.input.Value() != "" {
		return *m, nil, false
	}
	// An active suggestion ghost owns tab and right first.
	if m.suggestion != "" && !m.suggestionDismissed {
		switch k.String() {
		case "tab", "right":
			return *m, nil, false
		}
	}
	turn := m.wire[m.hookFocusTurn]
	if turn == nil {
		m.hookFocusTurn = ""
		return *m, nil, false
	}
	actions := hookTurnActions(turn)
	if len(actions) == 0 {
		m.hookFocusTurn = ""
		return *m, nil, false
	}
	switch k.String() {
	case "esc":
		m.hookFocusTurn = ""
		m.refreshViewport()
		return *m, nil, true
	case "left", "shift+tab":
		m.hookFocusAction = (m.hookFocusAction - 1 + len(actions)) % len(actions)
		m.refreshViewport()
		return *m, nil, true
	case "right", "tab":
		m.hookFocusAction = (m.hookFocusAction + 1) % len(actions)
		m.refreshViewport()
		return *m, nil, true
	case "enter":
		cmd := m.runHookAction(turn, actions[m.hookFocusAction%len(actions)])
		m.refreshViewport()
		return *m, cmd, true
	}
	return *m, nil, false
}

// runHookAction performs one hook-block action. Retry sends exactly one
// retry for the blocked turn and is disabled while one is pending; it never
// accepts the draft locally.
func (m *Model) runHookAction(turn *acpwire.WireNode, action string) tea.Cmd {
	switch action {
	case "Expand":
		m.toggleHookTurn(turn.ID)
		return nil
	case "Manage hooks":
		return m.openHooks(acpwire.HooksRequest{Action: "list"})
	case "View hook":
		if turn.BlockedCompletion != nil && len(turn.BlockedCompletion.Failed) > 0 {
			f := turn.BlockedCompletion.Failed[0]
			return m.openHooks(acpwire.HooksRequest{Action: "inspect", Source: f.Source, ID: f.ID})
		}
		return m.openHooks(acpwire.HooksRequest{Action: "list"})
	case "Retry check":
		b := turn.BlockedCompletion
		if b == nil || !b.CanRetry {
			m.note("Retry check is unavailable until the block settles.")
			m.refreshViewport()
			return nil
		}
		if m.hookRetryPending == nil {
			m.hookRetryPending = map[string]bool{}
		}
		if m.hookRetryPending[turn.ID] {
			return nil
		}
		m.hookRetryPending[turn.ID] = true
		m.invalidateTranscript()
		sess := m.sess
		sessionID := sess.ID()
		turnID := b.TurnID
		if turnID == "" {
			turnID = turn.ID
		}
		m.enqueueCall(func(mm *Model) callRun {
			return func(ctx context.Context) callOutcome {
				reply, err := sess.Hooks(ctx, acpwire.HooksRequest{Action: "retry", TurnID: turnID})
				return func(mm *Model) tea.Cmd {
					// Clear the in-flight flag before the session guard so a
					// replacement session cannot inherit a wedged retry.
					delete(mm.hookRetryPending, turn.ID)
					if mm.sess.ID() != sessionID {
						return nil
					}
					switch {
					case err != nil:
						mm.note("Retry check failed: " + safeText(err.Error()))
					case reply.ErrorCode != "":
						// Still blocked (or changed/unavailable): keep the
						// draft and its evidence and say why.
						msg := safeText(reply.Reason)
						if msg == "" {
							msg = reply.ErrorCode
						}
						mm.note("Retry check: " + msg)
					case reply.BlockedCompletion != nil && reply.BlockedCompletion.TurnID != "":
						mm.note("Retry check did not accept the draft: " + nonEmpty(safeText(reply.BlockedCompletion.Cause), "still blocked"))
					default:
						mm.note("Retry check passed: the completion was accepted.")
					}
					mm.invalidateTranscript()
					mm.refreshViewport()
					return nil
				}
			}
		})
		return nil
	}
	return nil
}

// focusLatestHookBlock focuses the newest turn carrying a hook projection.
func (m *Model) focusLatestHookBlock() bool {
	snap := m.sess.Stack(m.drilledSheetID(), m.busy)
	nodes := make(map[string]*acpwire.WireNode, len(snap.Nodes))
	for i := range snap.Nodes {
		nodes[snap.Nodes[i].ID] = &snap.Nodes[i]
	}
	for i := len(snap.Roots) - 1; i >= 0; i-- {
		turn := nodes[snap.Roots[i]]
		if turn != nil && (turn.BlockedCompletion != nil || turn.HookEvidence != nil || len(turn.HookActivity) > 0) {
			m.hookFocusTurn = turn.ID
			m.hookFocusAction = 0
			m.refreshViewport()
			return true
		}
	}
	return false
}

// hookTurnSignature is a stable hash input for a turn's hook projection, so
// a projection change rerenders even when the turn's node version did not move.
func hookTurnSignature(turn *acpwire.WireNode) string {
	if turn == nil {
		return ""
	}
	b, _ := json.Marshal(struct {
		E *acpwire.HookEvidence
		A []acpwire.HookActivity
		B *acpwire.BlockedCompletion
	}{turn.HookEvidence, turn.HookActivity, turn.BlockedCompletion})
	return string(b)
}

func nonEmpty(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}
