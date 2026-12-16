package tui

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"marshal/internal/acp/service"
	"marshal/internal/acpclient"
	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/app/tui/mcpauth"
	"marshal/internal/app/tui/steerpanel"
)

// TestAcceptEndErrorDoesNotDeadlockActiveWorkModal: a refused end must leave
// the flow where a decision is still possible. Leaving the stage at
// endStopping made Esc and "Keep Marshal open" no-ops, and the next Ctrl+C
// settled — and quit — without an accepted end.
func TestAcceptEndErrorDoesNotDeadlockActiveWorkModal(t *testing.T) {
	// The refusal comes from the session stub, not from a cancelled context.
	// The call is on the wire before the caller notices the cancellation, so a
	// cancelled context still lets the test agent accept the end: the select in
	// the RPC picks whichever case is ready, and a loaded runner schedules the
	// reply first. That made this test fail only under parallel load. A stub
	// that always refuses is the deterministic version.
	stub := &stubSession{onAcceptEnd: func(acpwire.EndAcceptParams) (acpwire.EndDecision, error) {
		return acpwire.EndDecision{}, errors.New("the runtime refused the end")
	}}
	m := testModelStub(t, seamState(t, unnamedSessionID), stub)
	m.resize(80, 24)
	m.refreshViewport()

	// The warning is up: the failure must return to the question.
	m.endWarning = mcpauth.NewPanel("warning", mcpauth.NewDisplay())
	m.endStage = endAwaitingDecision
	m.acceptEnd(nil)
	if m.endStage != endAwaitingDecision {
		t.Fatalf("endStage = %v, want endAwaitingDecision after a refused end", m.endStage)
	}

	// No warning: there is nothing to ask, so the flow must be idle again.
	m.endWarning = nil
	m.endStage = endStopping
	m.acceptEnd(nil)
	if m.endStage != endIdle {
		t.Fatalf("endStage = %v, want endIdle after a refused end with no warning", m.endStage)
	}
}

// TestBeginEndOverSteeringComposerRestoresCleanlyOnDecline: the warning takes
// the dock from the steering composer. The model's composer handle must be
// cleared while the warning owns the dock and restored when the user declines,
// so the draft is reachable again.
func TestBeginEndOverSteeringComposerRestoresCleanlyOnDecline(t *testing.T) {
	m := newTestModel(t)
	composer := steerpanel.New(m.sess.ID(), "turn-1")
	m.steeringComposer = composer
	m.dock.SwapRetained(composer)
	m.endStage = endAwaitingDecision

	m.displaceForEndWarning()
	if m.steeringComposer != nil {
		t.Fatal("the composer handle survived the warning taking the dock")
	}
	if m.endDisplacedComposer != composer {
		t.Fatal("the displaced composer was not remembered")
	}

	// A panel opened over the warning while the user was deciding.
	m.dock.SwapRetained(mcpauth.NewPanel("other", mcpauth.NewDisplay()))

	updated, _ := m.declineEnd()
	m = asModel(t, updated)
	if m.steeringComposer != composer {
		t.Fatal("declining did not restore the composer handle")
	}
	if m.dock.Panel() != composer {
		t.Fatal("declining did not put the composer back in the dock")
	}
}

// TestEmptyQuestionRequestDoesNotPanic: a QuestionRequest with no questions
// has no form to build, and huh panics on one. The model must settle instead.
func TestEmptyQuestionRequestDoesNotPanic(t *testing.T) {
	qm := newQuestionModel(acpwire.QuestionRequest{Key: "empty"}, 80)
	if qm.form != nil {
		t.Fatal("an empty request built a form")
	}
	if !qm.IsDone() {
		t.Fatal("an empty request must be settled, not waiting for input")
	}
	if cmd := qm.Init(); cmd != nil {
		t.Fatalf("an empty request started a form command: %T", cmd())
	}
	if _, cmd := qm.Update(tea.KeyPressMsg{Code: 'x', Text: "x"}); cmd != nil {
		t.Fatal("an empty request reacted to a keypress")
	}
	_ = qm.View()
}

// TestCachedBrowseInvalidatesInFlightStackNode: when the answers are already
// cached the browse applies at once. It must still supersede a gather in
// flight, or that older answer lands afterwards and overwrites what the cached
// action applied.
func TestCachedBrowseInvalidatesInFlightStackNode(t *testing.T) {
	m := newTestModel(t)
	m.browseSeq, m.browseApplied, m.browsePending = 7, 3, "fetching"

	applied := false
	if cmd := m.queueBrowse("now", nil, func(*Model) tea.Cmd { applied = true; return nil }); cmd != nil {
		t.Fatal("a cached browse must apply without queuing a call")
	}
	if !applied {
		t.Fatal("the cached path did not apply the action")
	}
	if m.browseSeq != 8 || m.browseApplied != 8 {
		t.Fatalf("sequence = %d applied = %d, want both 8", m.browseSeq, m.browseApplied)
	}
	if m.browsePending != "" {
		t.Fatalf("the pending indicator survived a cached apply: %q", m.browsePending)
	}
}

// TestStaleVerifyProposeMsgIgnoredForNewRun: a proposal is bound to the
// pre-flight that asked for it. Applied blindly, a late result decorates the
// gate of whatever pre-flight is open now.
func TestStaleVerifyProposeMsgIgnoredForNewRun(t *testing.T) {
	m := newTestModel(t)
	m.verifyGen = 2
	m.pendingRun = &pendingAgentRun{goal: "plan.md", kind: "sdd"}

	updated, _ := m.Update(verifyProposeMsg{build: "stale build", test: "stale test", gen: 1})
	m = asModel(t, updated)
	if m.pendingRun == nil {
		t.Fatal("the pending run was dropped")
	}
	if m.pendingRun.verifyBuild != "" || m.pendingRun.verifyTest != "" {
		t.Fatalf("a stale proposal was applied: %q / %q", m.pendingRun.verifyBuild, m.pendingRun.verifyTest)
	}

	// The current generation still lands.
	updated, _ = m.Update(verifyProposeMsg{build: "go build ./...", test: "go test ./...", gen: 2})
	m = asModel(t, updated)
	if m.pendingRun.verifyBuild != "go build ./..." {
		t.Fatalf("the current proposal was dropped: %q", m.pendingRun.verifyBuild)
	}
}

// TestDedentPiecesUnicodeWhitespacePreservesUTF8: a whitespace-only row is
// excluded from the common-indent measurement but still stripped. Slicing its
// bytes with an ASCII-space count cuts a multi-byte space in half.
func TestDedentPiecesUnicodeWhitespacePreservesUTF8(t *testing.T) {
	pieces := []copyPiece{
		{text: "    alpha", dedent: true},
		{text: "    beta", dedent: true},
		// Ideographic spaces: excluded from the common indent (blank line),
		// still subject to the strip. Their first rune is three bytes.
		{text: "\u3000\u3000", dedent: true},
	}
	dedentPieces(pieces)

	for _, p := range pieces {
		if !utf8.ValidString(p.text) {
			t.Fatalf("dedent produced invalid UTF-8: %q", p.text)
		}
	}
	if pieces[0].text != "alpha" || pieces[1].text != "beta" {
		t.Fatalf("ASCII indentation was not stripped: %q / %q", pieces[0].text, pieces[1].text)
	}
	if pieces[2].text != "\u3000\u3000" {
		t.Fatalf("a Unicode-indented row was sliced: %q", pieces[2].text)
	}
}

// TestSudoAuthModelClearedAndResetWhenPendingEnds: a typed password must not
// outlive the request it was entered for, and a settled prompt must not stay
// up.
func TestSudoAuthModelClearedAndResetWhenPendingEnds(t *testing.T) {
	m := newTestModel(t)
	sm := newSudoAuthModel(acpwire.SudoRequest{Key: "sudo-1", Command: "apt upgrade"}, 80)
	sm.input.SetValue("hunter2")
	m.sudoAuthModel = sm

	m.clearSudoAuthModel()
	if m.sudoAuthModel != nil {
		t.Fatal("the privileged prompt survived the request")
	}
	if got := sm.input.Value(); got != "" {
		t.Fatalf("the typed password outlived the prompt: %q", got)
	}
}

// TestAttachImageCharLimitIncludesLeadingSpace: the separating space is
// inserted with the chip, so it counts against the limit. Checking before
// adding it let an attachment overflow the composer by one cell.
func TestAttachImageCharLimitIncludesLeadingSpace(t *testing.T) {
	m := newTestModel(t)
	m.input.SetValue("abc")
	img := acpwire.PromptImage{Width: 10, Height: 10, Bytes: 2048, Label: "shot"}
	chip := m.imageChip(img, 1)
	runes := len([]rune(chip))

	// Room for the chip but not for the space before it.
	m.input.CharLimit = m.input.Length() + runes
	m.attachImage(img)
	if len(m.images) != 0 {
		t.Fatal("the attachment overflowed the input limit")
	}
	if got := m.input.Value(); got != "abc" {
		t.Fatalf("a refused attachment changed the input: %q", got)
	}

	// One more cell of room: now it fits, space included.
	m.input.CharLimit = m.input.Length() + runes + 1
	m.attachImage(img)
	if len(m.images) != 1 {
		t.Fatal("the attachment was refused despite room for it")
	}
	if got := m.input.Value(); !strings.HasPrefix(got, "abc ") {
		t.Fatalf("the chip was inserted without its separating space: %q", got)
	}
}

// recordingPlanSession forwards everything to the session it wraps and records
// the exact plan path a run was started with.
type recordingPlanSession struct {
	acpclient.Session
	paths chan string
}

func (s *recordingPlanSession) PlanPreflight(_ context.Context, p acpwire.PlanPreflightParams) (acpwire.PlanPreflight, error) {
	s.paths <- p.PlanPath
	return acpwire.PlanPreflight{}, nil
}

// TestSDDPlanPickerPathWithApostropheAndNewName: the picker hands its path
// straight to the plan runner. Round-tripping it through "/sdd <path>" re-split
// it, so an apostrophe or a directory named "new" changed the plan.
func TestSDDPlanPickerPathWithApostropheAndNewName(t *testing.T) {
	home := t.TempDir()
	state := session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{SessionID: unnamedSessionID})
	m := testModelWith(t, service.Deps{
		State:    state,
		Commands: setupCmdReg(t),
		Runner:   runnerOf(&fakeAgentRunner{called: make(chan string, 8)}),
		Auth:     newMemAuth(),
		HomeDir:  home,
	}, WithHomeDir(home), WithOpenBrowser(func(string) error { return nil }))
	m.resize(80, 24)

	rec := &recordingPlanSession{Session: m.sess, paths: make(chan string, 1)}
	m.sess = rec

	dir := state.WorkingDir
	writeTestPlan(t, dir, "new's plan.md", 2)
	path := filepath.Join(dir, ".marshal", "plans", "new's plan.md")

	updated, settle := m.startSDDPlan(path, "")
	m = asModel(t, updated)
	_ = settleCalls(t, m, settle)

	select {
	case got := <-rec.paths:
		if got != path {
			t.Fatalf("plan path reached the runner as %q, want %q verbatim", got, path)
		}
	default:
		t.Fatal("the plan pre-flight never ran")
	}
}
