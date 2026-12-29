package tui

import (
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"marshal/internal/acpclient"
	"marshal/internal/acpwire"
)

// handleKeypress routes the global hotkeys and the Enter-submit flow.
// Input is always focused; approval/question pending states are routed by
// Update before this runs. It returns handled=false when the key should
// fall through to the input textarea (e.g. "?" with text present, arrow
// keys with no completion popup, Tab while an approval/question is
// pending).
func (m *Model) handleKeypress(msg tea.KeyPressMsg) (tea.Model, tea.Cmd, bool) {
	// Browse mode owns its keys; the ones it declines (Ctrl chords) continue
	// down the normal path below.
	if m.browsing {
		if mm, cmd, handled := m.handleBrowseKey(msg); handled {
			return mm, cmd, true
		}
		if !m.browsing {
			// An unbound printable key left browse mode; it is typed next.
			return *m, nil, false
		}
	}

	// A focused hook block owns left/right/enter/esc for its actions.
	if mm, cmd, handled := m.handleHookFocusKey(msg); handled {
		return mm, cmd, true
	}

	// readlineShortcutAvailable reports whether a key that shadows standard
	// readline/textarea bindings should be handled globally right now. When
	// the input has text or the user is editing a command, those keys fall
	// through to the textarea so shell muscle memory (Ctrl+U clears the
	// prompt, End goes to line-end, etc.) keeps working.
	readlineShortcutAvailable := func() bool {
		return m.input.Value() == "" && !m.editingApproval()
	}
	// Any key other than a second Ctrl+R disarms a pending rollback, so the
	// armed state can never outlive the keystroke that set it.
	if m.rollbackArmed && msg.String() != "ctrl+r" {
		m.rollbackArmed = false
	}

	// Suggestion accept/dismiss keys are routed before the textarea sees
	// them, following the existing priority-routing pattern. Right accepts
	// only at end-of-input; Tab accepts only when the completion popup is
	// closed (popup priority wins); Esc dismisses whether busy or idle.
	if m.suggestion != "" && !m.suggestionDismissed {
		switch msg.String() {
		case "right":
			if m.cursorAtEndOfInput() {
				m.acceptSuggestion()
				return *m, nil, true
			}
		case "tab":
			if m.activeCompletionPopup() == nil && m.cursorAtEndOfInput() {
				m.acceptSuggestion()
				return *m, nil, true
			}
		case "esc":
			m.suggestionDismissed = true
			m.refreshViewport()
			return *m, nil, true
		}
	}

	switch msg.String() {
	case "?":
		// ? on an empty textarea prints the help cheatsheet to the
		// transcript, same as typing /help. With input already present
		// (or mid approval/question/skill-gate/command-edit), ? falls
		// through to the trailing m.input.Update(msg) below and is typed
		// literally.
		p := m.sess.Pending()
		if m.input.Value() == "" && !m.editingApproval() && p.Question == nil && len(p.Approvals) == 0 && p.SkillGate == nil && p.Sudo == nil {
			mm, cmd := m.dispatchCommand("/help")
			return mm, cmd, true
		}
		return *m, nil, false
	case "esc":
		// Esc only closes things; it never cancels a turn (Ctrl+C, twice,
		// does). Dismiss the active completion popup first.
		if m.activeCompletionPopup() != nil {
			m.activeCompletionPopup().dismiss()
			m.completionSuppressed = true
			return *m, nil, true
		}
		// A text selection is the last thing the user made: Esc clears it
		// and does nothing else.
		if m.sel != nil {
			m.clearSelection()
			return *m, nil, true
		}
		// While drilled into a subagent, Esc pops back to the parent
		// transcript. Ctrl+X while drilled into a running subagent stops
		// that subagent; Ctrl+C (twice) stops the whole turn.
		if m.popDrill() {
			m.refreshViewport()
			return *m, nil, true
		}
		// Dismiss the notice banner, busy or idle: it is the most recent
		// thing asking for attention.
		if m.sess.Status().Notice != nil {
			_ = m.sess.DismissNotice(m.ctx)
			m.refreshViewport()
			return *m, nil, true
		}
		m.resetHistoryNav()
		// Nothing else wanted the key: Esc starts browsing the transcript.
		// It never cancels a turn, busy or idle.
		m.enterBrowse()
		return *m, nil, true
	case "alt+h":
		// Focus the newest turn's hook block so its retry, view and manage
		// actions are reachable without a mouse.
		if !m.focusLatestHookBlock() {
			m.note("No hook activity in this transcript yet.")
			m.refreshViewport()
		}
		return *m, nil, true
	case "ctrl+o":
		m.openSettingsBrowser("")
		return *m, nil, true
	case "ctrl+f":
		if !readlineShortcutAvailable() {
			return *m, nil, false
		}
		// Drill into the subagent the user selected — the row or tray card
		// under the browse cursor, else the card they expanded — and fall back
		// to the most recently registered running one, so inspecting live work
		// never needs a mouse. Esc pops back.
		if m.drillIntoSelectedSubagent() {
			m.refreshViewport()
			return *m, nil, true
		}
		return *m, nil, false
	case "ctrl+p":
		if !readlineShortcutAvailable() {
			return *m, nil, false
		}
		cmd := m.openModels()
		m.refreshViewport()
		return *m, cmd, true
	case "ctrl+k":
		if !readlineShortcutAvailable() {
			return *m, nil, false
		}
		if m.openMemory(true) {
			m.refreshViewport()
		}
		return *m, nil, true
	case "ctrl+g":
		m.toggleExpandAll()
		word := "off"
		if m.expandAll {
			word = "on"
		}
		cmd := m.setFlash("Expand all: " + word)
		m.invalidateTranscript()
		m.refreshViewport()
		return *m, cmd, true
	case "ctrl+s":
		if !readlineShortcutAvailable() {
			return *m, nil, false
		}
		// Capture is the user's explicit statement about who owns the mouse:
		// View keeps MouseModeNone whenever [tui].mouse_capture is false, so a
		// session override here would announce a handover the TUI never makes.
		// Say where the setting lives instead of pressing a dead key.
		if !m.sess.Config().TUI.MouseCapture {
			m.note("Mouse capture is off in the config ([tui].mouse_capture = false), so the terminal owns the mouse. Set it to true and restart to capture it here.")
			m.refreshViewport()
			return *m, nil, true
		}
		// Release the mouse to the terminal (or take it back) for the
		// session. Capture and native click-drag selection cannot coexist —
		// the terminal delivers events to one or the other — so copying a
		// block of output previously meant editing [tui].mouse_capture and
		// restarting, or knowing the terminal's override modifier.
		m.mouseReleased = !m.mouseReleased
		// The handover drops any selection and pending press outright:
		// the side that just lost the mouse never delivers the release
		// that would end them, and the refresh below revalidates a
		// selection only when the notice changes the content signature.
		m.clearSelection()
		verb := "released to the terminal — click-drag to select, keys to scroll (PgUp/PgDn/Ctrl+U/Ctrl+D/End)"
		if !m.mouseReleased {
			verb = "captured — wheel scrolls, drag selects and copies"
		}
		m.note("Mouse " + verb + ". Ctrl+S to toggle.")
		m.refreshViewport()
		return *m, nil, true
	case "ctrl+b":
		if !readlineShortcutAvailable() {
			return *m, nil, false
		}
		m.openSessionSheet()
		return *m, nil, true
	case "ctrl+v":
		// Attach a clipboard image to the draft. The clipboard read and the
		// upload run off the Update goroutine; only the chip and its ref
		// land here, and a failure is a notice rather than a silent no-op.
		// Any other surface owning the input keeps the key for itself.
		if m.surfaceOwnsInput() {
			return *m, nil, false
		}
		m.pasteImage()
		return *m, nil, true
	case "ctrl+r":
		if m.sess.Status().HasBackup {
			// Arm on the first press, revert on the second. Ctrl+R is
			// reverse-i-search in every readline shell, so it gets pressed
			// reflexively; without this it silently rewrote the working tree
			// on a single keystroke. Every other destructive surface here
			// (tool approval, skill/plugin removal) confirms first.
			if !m.rollbackArmed {
				m.rollbackArmed = true
				m.note("Press Ctrl+R again to revert the last patch, or any other key to cancel.")
				m.refreshViewport()
				return *m, nil, true
			}
			m.rollbackArmed = false
			// The adapter restores the backup and logs the audit row, failed or
			// not. The error is ignored here because the row carries it, exactly
			// as the transcript did before.
			_ = m.sess.Rollback(m.ctx)
			m.refreshViewport()
		}
		return *m, nil, true
	case "pgup", "pgdown":
		var vpCmd tea.Cmd
		m.viewport, vpCmd = m.viewport.Update(msg)
		if msg.String() == "pgup" {
			m.viewportFollow = false
		}
		if msg.String() == "pgdown" && m.viewport.AtBottom() {
			m.viewportFollow = true
		}
		return *m, vpCmd, true
	case "ctrl+u":
		if !readlineShortcutAvailable() {
			return *m, nil, false
		}
		m.viewport.HalfPageUp()
		m.viewportFollow = false
		return *m, nil, true
	case "ctrl+d":
		if !readlineShortcutAvailable() {
			return *m, nil, false
		}
		m.viewport.HalfPageDown()
		if m.viewport.AtBottom() {
			m.viewportFollow = true
		}
		return *m, nil, true
	case "end":
		if !readlineShortcutAvailable() {
			return *m, nil, false
		}
		m.viewport.GotoBottom()
		m.viewportFollow = true
		return *m, nil, true
	case "up":
		// Completion popups keep precedence over drill exit and prompt
		// history.
		if p := m.activeCompletionPopup(); p != nil {
			p.moveUp()
			return *m, nil, true
		}
		// While drilled into a subagent, up arrow pops back to the
		// parent transcript — matching ESC and the breadcrumb hint.
		if m.popDrill() {
			m.refreshViewport()
			return *m, nil, true
		}
		if m.recallOlder() {
			return *m, nil, true
		}
		return *m, nil, false
	case "down":
		if p := m.activeCompletionPopup(); p != nil {
			p.moveDown()
			return *m, nil, true
		}
		if m.recallNewer() {
			return *m, nil, true
		}
		return *m, nil, false
	case "tab":
		if m.acceptCompletion() {
			return *m, nil, true
		}
		p := m.sess.Pending()
		if len(p.Approvals) > 0 || p.Question != nil || p.Sudo != nil {
			return *m, nil, false
		}
		m.cycleMode(true)
		return *m, nil, true
	case "shift+tab":
		if m.activeCompletionPopup() != nil {
			return *m, nil, true
		}
		p := m.sess.Pending()
		if len(p.Approvals) > 0 || p.Question != nil || p.Sudo != nil {
			return *m, nil, false
		}
		m.cycleMode(false)
		return *m, nil, true
	case "alt+m":
		m.cycleModel(true)
		return *m, nil, true
	case "alt+e":
		m.cycleEffort()
		return *m, nil, true
	case "alt+r":
		// Send anyway: a prompt refused because the route cannot see images
		// goes out once more, with the override recorded, carrying the same
		// text and the same refs. The key is armed for one prompt only, and
		// an edited composer is a different draft.
		d := m.visionDraft
		if d == nil || !d.armed || !m.visionDraftIntact(d) {
			m.visionDraft = nil
			return *m, nil, true
		}
		if err := m.sess.ForceVision(m.ctx, d.provider, d.model); err != nil {
			m.note("Could not record the vision override: " + err.Error())
			m.refreshViewport()
			return *m, nil, true
		}
		m.visionDraft = nil
		m.resetInput()
		m.images = nil
		m.updateViewportHeight()
		m.viewportFollow = true
		return *m, m.submitLine(d.text, d.images), true
	case "alt+shift+m":
		m.cycleModel(false)
		return *m, nil, true
	case "ctrl+x":
		switch m.ctrlXAction() {
		case ctrlXStopAgent:
			// The user is drilled into a subagent the snapshot says is
			// running, so Ctrl+X stops that specific child instead of
			// touching the steering queue. Esc still pops the drill;
			// Ctrl+C (twice) stops the whole turn.
			//
			// The view stack holds a snapshot: the child can finish or lose
			// its cancel handle before this request arrives. A refused stop is
			// consumed and leaves the queue untouched — it must never fall
			// through to clearing a different target, nor claim a stop that
			// did not happen.
			top := m.viewStack[len(m.viewStack)-1]
			if m.sess.CancelSubagent(m.ctx, top.ID) {
				m.refreshViewport()
				return *m, nil, true
			}
			return *m, m.setFlash("Agent could not be stopped; queue unchanged"), true
		case ctrlXClearQueue:
			// F16 R3: clear the steering queue while the agent is
			// working. Out-of-band so /clear semantics don't collide.
			// An accepted, undelivered Send now request keeps its covered entry:
			// Ctrl+X clears ordinary queued text, it cannot revoke a request the
			// runtime already accepted.
			m.sess.ClearSteering(m.ctx)
			m.refreshViewport()
			return *m, nil, true
		}
		return *m, nil, false
	case "enter":
		// F18: if a popup is visible, accept the selection. Commands
		// and setting values submit immediately (single Enter = accept
		// + run); file paths and setting keys accept only so the user
		// can keep composing (Enter = accept, then type more). Esc
		// dismisses without accepting.
		if p := m.activeCompletionPopup(); p != nil {
			shouldSubmit := m.completionShouldSubmit(p)
			if m.acceptCompletion() {
				if !shouldSubmit {
					return *m, nil, true
				}
				// Fall through: the popup accepted a command or
				// setting value, and the input now holds a
				// submittable command.
			}
		}
		value := strings.TrimSpace(m.input.Value())
		if len(m.pastes) > 0 {
			value = m.expandPastes(value)
		}
		// The image chips describe the draft, not the message: their refs are
		// carried beside the text, so the chip text comes out of the line.
		images := append([]acpwire.PromptImage(nil), m.images...)
		line := value
		if len(images) > 0 {
			value = stripImageChips(value)
		}
		if value != "" {
			m.recordPrompt(value)
		}
		m.resetHistoryNav()
		// F16 R2 follow-up turn: when the agent has finished and the
		// user presses Enter with no new input, pop the oldest queued
		// steering message and submit it as the next turn. This must
		// happen BEFORE the empty-input short-circuit so a blank
		// prompt still drains the queue. A draft holding only an image
		// is not blank: its refs are the turn.
		if value == "" && len(images) == 0 && !m.busy {
			if followUp, ok := m.popOldestSteering(); ok {
				value = followUp
				line = followUp
			} else {
				return *m, nil, true
			}
		}
		if value == "" && len(images) == 0 {
			return *m, nil, true
		}
		// The draft is what a vision refusal gives back and what send-anyway
		// resends. A new prompt replaces it, so an armed override never
		// carries another prompt's text.
		m.visionDraft = &visionDraft{line: line, text: value, images: images}
		m.resetInput()
		m.images = nil
		m.completionSuppressed = false
		m.lastInputForPopups = ""
		m.cmdArgMode = false
		m.cmdArgPrefix = ""
		// A finished run's collapsed summary belongs to that run; the
		// next user turn clears it, same as the all-done todo summary.
		m.clearFinishedRun()
		m.dismissCompletionPopups()
		m.updateViewportHeight()
		m.viewportFollow = true

		if strings.HasPrefix(value, "/") && len(images) == 0 {
			mm, cmd := m.dispatchCommand(value)
			return mm, cmd, true
		}

		if !m.callsIdle() {
			// A prompt submitted while the queue holds anything waits behind
			// it (P3 R6). When it reaches the head it does what Enter would
			// have done then, because the calls ahead may swap the session or
			// leave the agent busy.
			line := value
			attached := images
			m.enqueueStep(func(mm *Model) tea.Cmd { return mm.submitLine(line, attached) })
			return *m, nil, true
		}
		return *m, m.submitLine(value, images), true
	}
	return *m, nil, false
}

// submitLine is what Enter does with a line that is not a command: it steers
// a busy turn, echoes the line when no agent is ready, and otherwise starts a
// prompt carrying that line's images. A prompt that waited behind the call
// queue runs this when it reaches the head, so it acts on the model the queued
// calls left (P3 R6).
func (m *Model) submitLine(line string, images []acpwire.PromptImage) tea.Cmd {
	if m.busy {
		// F16: turn is running — enqueue as a steering message
		// instead of dropping the input. Steering carries text only, so an
		// attached image cannot ride it; say so rather than losing it in
		// silence.
		if len(images) > 0 {
			m.note("Images cannot be steered; the running turn got the text only.")
		}
		if err := m.sess.Steer(m.ctx, line); acpclient.IsCode(err, acpwire.CodeSkillUnavailable) {
			// Nothing was steered: the agent side refuses before the push,
			// so the draft comes back and the note names the refusal.
			m.restoreSkillDraft(err)
			m.refreshViewport()
			return nil
		}
		m.refreshViewport()
		return nil
	}
	if !m.sess.Status().AgentReady {
		// The echo is the user's own line, so a failed write must be
		// logged rather than dropping what they typed in silence.
		if err := m.sess.AddNote(m.ctx, acpwire.Note{Text: line, ContentType: acpwire.ContentTypePlain, Role: acpwire.RoleUser}); err != nil {
			m.log().Warn("user echo dropped", "error", err)
		}
		m.refreshViewport()
		return nil
	}
	_, cmd := m.startPromptImages(line, false, images)
	return cmd
}

// cursorAtEndOfInput reports whether the textarea cursor sits at the end of
// the input value (the only position where Right/Tab accept a suggestion).
// It compares the cursor's position within the last line against that line's
// rune count.
func (m *Model) cursorAtEndOfInput() bool {
	value := m.input.Value()
	if value == "" {
		return true
	}
	// Only the end of the last logical line accepts a suggestion.
	if m.input.Line() != m.input.LineCount()-1 {
		return false
	}
	li := m.input.LineInfo()
	lines := strings.Split(value, "\n")
	last := lines[len(lines)-1]
	// StartColumn is the wrapped row's rune offset within the logical line and
	// ColumnOffset is the cursor's rune offset within that row, so their sum is
	// the cursor's position in the line — the same unit as the line's rune
	// count. CharOffset is a display width (a CJK character counts as two) and
	// CharWidth counts the trailing cursor cell, so neither compares correctly
	// with a rune count; a soft-wrapped line still reads as "not at the end",
	// because the cursor then sits before the line's last rune.
	return li.StartColumn+li.ColumnOffset >= utf8.RuneCountInString(last)
}

// acceptSuggestion fills the input with the active suggestion, moves the
// cursor to the end, and clears the suggestion so it behaves like normal
// typed text (editable, Enter submits).
func (m *Model) acceptSuggestion() {
	m.input.SetValue(m.suggestion)
	m.input.CursorEnd()
	m.suggestion = ""
	m.suggestionDismissed = false
	m.refreshViewport()
}

// clearFinishedRun clears a finished run's collapsed summary and its event
// log on the user's next turn, so a second run's events don't append to the
// first run's.
func (m *Model) clearFinishedRun() {
	if m.sess.Status().SDD.Finished {
		m.sess.ClearFinishedRun(m.ctx)
	}
}
