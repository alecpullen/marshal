package tui

import (
	"strings"
	"testing"

	"marshal/internal/acpclient"
	"marshal/internal/acpwire"
)

// hookStackSession overrides Stack for a transcript fixture.
type hookStackSession struct {
	acpclient.Session
	snap acpwire.StackSnapshot
}

func (s *hookStackSession) Stack(int64, bool) acpwire.StackSnapshot { return s.snap }
func (s *hookStackSession) Unwrap() acpclient.Session               { return s.Session }

func hookTurnSnapshot(turn acpwire.WireNode) acpwire.StackSnapshot {
	turn.Kind = acpwire.KindTurn
	if turn.ID == "" {
		turn.ID = "turn:1"
	}
	return acpwire.StackSnapshot{
		Roots: []string{turn.ID},
		Nodes: []acpwire.WireNode{turn},
	}
}

func hookFixtureTurn() acpwire.WireNode {
	exit := 1
	return acpwire.WireNode{
		ID: "turn:1",
		HookEvidence: &acpwire.HookEvidence{
			Summary: "failed", Freshness: "stale", ChangesKnown: true,
			Checks: []acpwire.HookCheck{
				{Tool: "shell.run", DisplayCommand: "go test ./x", Outcome: "failed", Step: 2, ExitCode: &exit},
				{Tool: "shell.run", DisplayCommand: "go vet ./...", Outcome: "passed", Step: 4, Superseded: true},
			},
			ChangesSince: []string{"a.go"},
		},
		HookActivity: []acpwire.HookActivity{
			{ID: "verification-reminder", Source: "builtin", Event: "turn_end", Category: "pass", Step: 4},
			{ID: "fmt", Source: "global", Event: "post_tool_use", Category: "pass", Step: 3},
			{ID: "lint", Source: "project", Event: "turn_end", Category: "warn", Reason: "reminder", Intervention: true, Step: 5},
		},
	}
}

func TestHooksEvidence(t *testing.T) {
	m := newTestModel(t)
	snap := hookTurnSnapshot(hookFixtureTurn())
	m.sess = &hookStackSession{Session: m.sess, snap: snap}
	m.invalidateTranscript()
	m.refreshViewport()
	turn := m.wire["turn:1"]
	if turn == nil {
		t.Fatal("turn node missing from wire index")
	}
	// Collapsed: stale failure stays visible, later superseded pass hidden.
	m.hookVisibility = ""
	m.invalidateTranscript()
	m.refreshViewport()
	collapsed := strings.Join(m.contentLines, "\n")
	for _, want := range []string{"Checks failed", "stale", "go test ./x", "Changes since check: a.go", "intervention"} {
		if !strings.Contains(collapsed, want) {
			t.Fatalf("collapsed evidence missing %q:\n%s", want, collapsed)
		}
	}
	if strings.Contains(collapsed, "go vet ./...") {
		t.Fatalf("superseded pass should hide when collapsed:\n%s", collapsed)
	}

	// Expanded shows history including supersession and automation.
	m.toggleHookTurn("turn:1")
	m.refreshViewport()
	expanded := strings.Join(m.contentLines, "\n")
	for _, want := range []string{"go vet ./...", "superseded", "global:fmt"} {
		if !strings.Contains(expanded, want) {
			t.Fatalf("expanded evidence missing %q:\n%s", want, expanded)
		}
	}

	// Visibility modes: minimal hides successful automation, normal keeps
	// non-native automation but suppresses silent native passes, detailed
	// keeps everything.
	m.hookVisibility = "minimal"
	m.invalidateTranscript()
	m.refreshViewport()
	minimal := strings.Join(m.contentLines, "\n")
	if strings.Contains(minimal, "global:fmt") {
		t.Fatalf("minimal should hide successful automation:\n%s", minimal)
	}
	if !strings.Contains(minimal, "project:lint") {
		t.Fatalf("minimal should keep interventions:\n%s", minimal)
	}
	if strings.Contains(minimal, "builtin:verification-reminder") {
		t.Fatalf("minimal should hide silent native pass:\n%s", minimal)
	}
	m.hookVisibility = "normal"
	m.invalidateTranscript()
	m.refreshViewport()
	normal := strings.Join(m.contentLines, "\n")
	if !strings.Contains(normal, "global:fmt") {
		t.Fatalf("normal should keep successful automation:\n%s", normal)
	}
	if strings.Contains(normal, "builtin:verification-reminder") {
		t.Fatalf("normal should suppress silent native pass:\n%s", normal)
	}
	m.hookVisibility = "detailed"
	m.invalidateTranscript()
	m.refreshViewport()
	detailed := strings.Join(m.contentLines, "\n")
	if !strings.Contains(detailed, "builtin:verification-reminder") {
		t.Fatalf("detailed should keep silent native pass:\n%s", detailed)
	}
}

func TestHooksBlocked(t *testing.T) {
	rec := &hooksRecorder{}
	rec.reply = func(req acpwire.HooksRequest) acpwire.HooksReply {
		if req.Action == "retry" {
			return acpwire.HooksReply{Revision: "rev1", ErrorCode: "execution", Reason: "still failing"}
		}
		return acpwire.HooksReply{Revision: "rev1", Items: hookSampleItems()}
	}
	turn := acpwire.WireNode{
		ID: "turn:1",
		BlockedCompletion: &acpwire.BlockedCompletion{
			TurnID: "turn:1", Cause: "lint failed", Draft: "SECRET DRAFT", Freshness: "fresh",
			PreservedChanges: []string{"a.go"}, ChangesKnown: true, CanRetry: true,
			Failed: []acpwire.HookSelection{{Source: "project", ID: "lint"}},
		},
	}
	m := newHooksTestModel(t, rec)
	var notes []string
	base := &hookStackSession{Session: m.sess, snap: hookTurnSnapshot(turn)}
	m.sess = &stubSession{Session: base, onAddNote: func(n acpwire.Note) { notes = append(notes, n.Text) }}
	m.invalidateTranscript()
	m.refreshViewport()

	// Reconnect: a fresh model with no expansion state restores the draft
	// collapsed and never shows it as accepted.
	fresh := newHooksTestModel(t, rec)
	fresh.sess = &hookStackSession{Session: fresh.sess, snap: hookTurnSnapshot(turn)}
	fresh.invalidateTranscript()
	fresh.refreshViewport()
	got := strings.Join(fresh.contentLines, "\n")
	for _, want := range []string{"Blocked: lint failed", "changes kept", "a.go", "▸ Draft", "Retry check", "View hook", "Manage hooks"} {
		if !strings.Contains(got, want) {
			t.Fatalf("blocked view missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "SECRET DRAFT") {
		t.Fatalf("draft should start collapsed after reconnect:\n%s", got)
	}

	// Focus the block and press Enter twice while the retry is pending: one
	// request goes out.
	mm, _ := m.Update(tKey("alt+h"))
	m = asModel(t, mm)
	if m.hookFocusTurn != "turn:1" {
		t.Fatalf("focus = %q, want turn:1", m.hookFocusTurn)
	}
	mm, cmd1 := m.Update(tKey("enter"))
	m = asModel(t, mm)
	mm, cmd2 := m.Update(tKey("enter"))
	m = asModel(t, mm)
	m = settleCalls(t, m, cmd1, cmd2)

	retries := 0
	for _, r := range rec.requests() {
		if r.Action == "retry" {
			retries++
			if r.TurnID != "turn:1" {
				t.Fatalf("retry turn = %q, want turn:1", r.TurnID)
			}
		}
	}
	if retries != 1 {
		t.Fatalf("retry requests = %d, want exactly 1", retries)
	}
	// Still blocked on error: the draft and its evidence stay, and the note
	// says why.
	after := strings.Join(m.contentLines, "\n")
	if !strings.Contains(after, "Blocked: lint failed") || !strings.Contains(after, "▸ Draft") {
		t.Fatalf("blocked state lost after failed retry:\n%s", after)
	}
	joined := strings.Join(notes, "\n")
	if !strings.Contains(joined, "still failing") {
		t.Fatalf("failed retry should explain why: %s", joined)
	}

	// A block that cannot retry sends nothing and says why.
	noRetry := acpwire.WireNode{
		ID: "turn:7",
		BlockedCompletion: &acpwire.BlockedCompletion{
			TurnID: "turn:7", Cause: "lint failed", CanRetry: false,
			Failed: []acpwire.HookSelection{{Source: "project", ID: "lint"}},
		},
	}
	rec2 := &hooksRecorder{}
	m2 := newHooksTestModel(t, rec2)
	m2.sess = &hookStackSession{Session: m2.sess, snap: hookTurnSnapshot(noRetry)}
	m2.invalidateTranscript()
	m2.refreshViewport()
	m2.hookFocusTurn = "turn:7"
	mm, cmd := m2.Update(tKey("enter"))
	m2 = asModel(t, mm)
	m2 = settleCalls(t, m2, cmd)
	for _, r := range rec2.requests() {
		if r.Action == "retry" {
			t.Fatalf("CanRetry=false sent a retry: %+v", r)
		}
	}
}

// TestHooksSessionReset pins that replacing the session drops hook focus,
// expansion, retry flags and the mirrored visibility, and that the pending
// notice is driven by the authoritative list reply only.
func TestHooksSessionReset(t *testing.T) {
	m := newTestModel(t)
	m.hookFocusTurn = "turn:1"
	m.hookFocusAction = 2
	m.hookExpanded = map[string]bool{"turn:1": true}
	m.hookPendingSet = "project:lint@fp@needs_approval"
	m.hookRetryPending = map[string]bool{"turn:1": true}
	m.hookVisibility = "detailed"
	m.applyNewSession("", 0, m.sess, nil)
	if m.hookFocusTurn != "" || m.hookFocusAction != 0 || m.hookExpanded != nil ||
		m.hookPendingSet != "" || m.hookRetryPending != nil {
		t.Fatalf("hook state survived session replacement: focus=%q action=%d expanded=%v pending=%q retry=%v",
			m.hookFocusTurn, m.hookFocusAction, m.hookExpanded, m.hookPendingSet, m.hookRetryPending)
	}
	if m.hookVisibility != "detailed" {
		t.Fatalf("user-global visibility was reset by a session replacement: %q", m.hookVisibility)
	}

	// Pending notice: only a list reply updates the set; an inspect reply
	// carrying one unrelated hook neither clears nor re-notes it.
	var notes []string
	m2 := newTestModel(t)
	m2.sess = &stubSession{Session: m2.sess, onAddNote: func(n acpwire.Note) { notes = append(notes, n.Text) }}
	p := newHooksPanel()
	list := acpwire.HooksReply{Revision: "rev1", Items: []acpwire.HookInfo{
		{Source: "project", ID: "lint", State: "needs_approval", Fingerprint: "fp"},
	}}
	m2.applyHooksReply(p, 0, acpwire.HooksRequest{Action: "list"}, list, nil)
	sig := m2.hookPendingSet
	if sig == "" {
		t.Fatal("list reply with a pending hook set no pending notice")
	}
	notesBefore := len(notes)
	m2.applyHooksReply(p, 0, acpwire.HooksRequest{Action: "inspect"},
		acpwire.HooksReply{Revision: "rev1", Items: []acpwire.HookInfo{{
			Source: "builtin", ID: "verification-reminder", State: "enabled", Fingerprint: "native",
		}}}, nil)
	if m2.hookPendingSet != sig {
		t.Fatalf("inspect reply changed the pending set: %q -> %q", sig, m2.hookPendingSet)
	}
	m2.applyHooksReply(p, 0, acpwire.HooksRequest{Action: "list"}, list, nil)
	if len(notes) != notesBefore {
		t.Fatal("the same pending set noted twice")
	}
	m2.applyHooksReply(p, 0, acpwire.HooksRequest{Action: "list"}, acpwire.HooksReply{Revision: "rev2"}, nil)
	if m2.hookPendingSet != "" {
		t.Fatalf("empty list reply did not clear the pending set: %q", m2.hookPendingSet)
	}
}
