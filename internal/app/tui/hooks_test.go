package tui

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"marshal/internal/acp/service"
	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/commands"
	"marshal/internal/trust"
)

func tKey(key string) tea.KeyPressMsg {
	switch key {
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "shift+tab":
		return tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	default:
		r := []rune(key)[0]
		return tea.KeyPressMsg{Code: r, Text: key}
	}
}

// hooksRecorder is a fake session/hooks dispatcher that records every request
// and answers with reply.
type hooksRecorder struct {
	mu    sync.Mutex
	reqs  []acpwire.HooksRequest
	reply func(acpwire.HooksRequest) acpwire.HooksReply
}

func (r *hooksRecorder) manage(_ context.Context, req acpwire.HooksRequest) (acpwire.HooksReply, error) {
	r.mu.Lock()
	r.reqs = append(r.reqs, req)
	r.mu.Unlock()
	if r.reply != nil {
		return r.reply(req), nil
	}
	return acpwire.HooksReply{Revision: "rev1", Visibility: "normal", Enabled: true, MaxContinuations: 1}, nil
}

func (r *hooksRecorder) requests() []acpwire.HooksRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]acpwire.HooksRequest(nil), r.reqs...)
}

func hookSampleItems() []acpwire.HookInfo {
	timeout := 5000
	return []acpwire.HookInfo{
		{Source: "project", ID: "lint", State: "needs_approval", Reason: "pending approval", Fingerprint: "fp-lint", Approval: "pending", CanRun: true, CanWrite: true,
			Definition: acpwire.HookDefinition{ID: "lint", Event: "turn_end", Command: "./lint.sh", TimeoutMS: &timeout, DataAccess: "summary", OnError: "warn"}},
		{Source: "builtin", ID: "verification-reminder", State: "enabled", Fingerprint: "fp-native", Approval: "native", CanRun: true, CanWrite: false,
			Definition: acpwire.HookDefinition{ID: "verification-reminder", Event: "turn_end"}},
		{Source: "global", ID: "fmt", State: "enabled", Fingerprint: "fp-fmt", Approval: "approved", CanRun: true, CanWrite: true,
			Definition: acpwire.HookDefinition{ID: "fmt", Event: "post_tool_use", Command: "gofmt -w .", TimeoutMS: &timeout}},
		{Source: "project", ID: "format", State: "enabled", Fingerprint: "fp-format", Approval: "approved", CanRun: true, CanWrite: true,
			Definition: acpwire.HookDefinition{ID: "format", Event: "post_tool_use", Command: "./format.sh", TimeoutMS: &timeout}},
	}
}

func newHooksTestModel(t *testing.T, rec *hooksRecorder) Model {
	t.Helper()
	return newTestModelDeps(t, func(d *service.Deps) { d.ManageHooks = rec.manage })
}

func openHooksPanel(t *testing.T, m Model) Model {
	t.Helper()
	mm, cmd := m.dispatchCommand("/hooks")
	m = asModel(t, mm)
	return settleCalls(t, m, cmd)
}

func hookSendKey(t *testing.T, m Model, key string) (Model, tea.Cmd) {
	t.Helper()
	mm, cmd := m.Update(tKey(key))
	return asModel(t, mm), cmd
}

func TestHooksTrustForward(t *testing.T) {
	state := session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{SessionID: unnamedSessionID})
	reg := commands.New()
	_ = commands.RegisterAll(reg, nil)
	hooks := hookSampleItems()
	hooks = []acpwire.HookInfo{hooks[0], {
		Source: "project", ID: "guard", State: "needs_approval", Fingerprint: "fp-guard", Approval: "pending",
		CanRun: true, CanWrite: true,
		Definition: acpwire.HookDefinition{ID: "guard", Event: "pre_tool_use", Command: "./guard.sh"},
	}}
	var (
		mu        sync.Mutex
		gotDec    trust.Decision
		gotSels   []acpwire.HookSelection
		callCount int
	)
	deps := service.Deps{
		State:       state,
		Commands:    reg,
		TrustPrompt: "/work",
		TrustHooks:  func() ([]acpwire.HookInfo, error) { return hooks, nil },
		ApplyTrust:  func(context.Context, trust.Decision) error { return nil },
		ApplyTrustWithHooks: func(_ context.Context, d trust.Decision, sels []acpwire.HookSelection) error {
			mu.Lock()
			callCount++
			gotDec = d
			gotSels = append([]acpwire.HookSelection(nil), sels...)
			mu.Unlock()
			return nil
		},
	}
	m := testModelWith(t, deps, WithHomeDir(t.TempDir()), WithWorkingDir("/work"))
	if !m.dock.IsOpen() {
		t.Fatal("trust panel should open at startup")
	}
	// Select one hook: Tab to master, space selects all, open details, Tab to
	// hooks, space clears the first.
	for _, key := range []string{"tab", "space", "tab", "enter", "tab", "space"} {
		mm, _ := m.Update(tKey(key))
		m = asModel(t, mm)
	}
	mm, cmd := m.Update(tKey("2")) // session-only trust
	m = asModel(t, mm)
	if cmd == nil {
		t.Fatal("trust choice produced no command")
	}
	msg := cmd()
	mm, next := m.Update(msg)
	m = asModel(t, mm)
	m = settleCalls(t, m, next)

	mu.Lock()
	defer mu.Unlock()
	if callCount != 1 {
		t.Fatalf("ApplyTrustWithHooks calls = %d, want 1", callCount)
	}
	if gotDec != trust.DecisionTrustSession {
		t.Fatalf("decision = %v, want session", gotDec)
	}
	if len(gotSels) != 2 {
		t.Fatalf("selections = %+v, want two", gotSels)
	}
	byID := map[string]acpwire.HookSelection{}
	for _, s := range gotSels {
		byID[s.ID] = s
	}
	if byID["lint"].Decision != "decline" || byID["lint"].Fingerprint != "fp-lint" {
		t.Fatalf("lint selection = %+v", byID["lint"])
	}
	if byID["guard"].Decision != "approve" || byID["guard"].Fingerprint != "fp-guard" {
		t.Fatalf("guard selection = %+v", byID["guard"])
	}
}

func TestHooksBrowse(t *testing.T) {
	rec := &hooksRecorder{}
	rec.reply = func(req acpwire.HooksRequest) acpwire.HooksReply {
		items := hookSampleItems()
		if req.Action == "inspect" {
			for _, it := range items {
				if it.Source == req.Source && it.ID == req.ID {
					return acpwire.HooksReply{Revision: "rev1", Items: []acpwire.HookInfo{it}}
				}
			}
		}
		return acpwire.HooksReply{Revision: "rev1", Visibility: "normal", Enabled: true, MaxContinuations: 1, Items: items}
	}
	m := newHooksTestModel(t, rec)
	m = openHooksPanel(t, m)
	p, ok := m.dock.Panel().(*hooksPanel)
	if !ok {
		t.Fatalf("dock panel = %T, want hooksPanel", m.dock.Panel())
	}
	view := p.View(100, 32)
	order := []string{"[Review]", "[Built-in]", "[Global]", "[Project]"}
	last := -1
	for _, group := range order {
		idx := strings.Index(view, group)
		if idx < 0 {
			t.Fatalf("view missing %s:\n%s", group, view)
		}
		if idx <= last {
			t.Fatalf("group %s out of order:\n%s", group, view)
		}
		last = idx
	}
	// Restricted action on a built-in hook: edit unavailable.
	p.openDetail(hookSampleItems()[1])
	detailView := p.View(100, 32)
	if !strings.Contains(detailView, "Edit (unavailable") {
		t.Fatalf("built-in edit should be unavailable:\n%s", detailView)
	}
	// Narrow dock shows the detail, then Esc restores the list.
	narrow := p.View(40, 14)
	if !strings.Contains(narrow, "Hooks · detail") {
		t.Fatalf("narrow detail missing title:\n%s", narrow)
	}
	mm, _ := m.Update(tKey("esc"))
	m = asModel(t, mm)
	if p.page() != hooksPageList {
		t.Fatalf("page after Esc = %s, want list", p.page())
	}
	narrowList := p.View(40, 14)
	if strings.Contains(narrowList, "Hooks · detail") {
		t.Fatalf("narrow view did not restore list:\n%s", narrowList)
	}
}

func TestHooksEdit(t *testing.T) {
	rec := &hooksRecorder{}
	rec.reply = func(req acpwire.HooksRequest) acpwire.HooksReply {
		if req.Action == "toggle" {
			return acpwire.HooksReply{Revision: "rev1", Items: hookSampleItems()}
		}
		return acpwire.HooksReply{Revision: "rev1", Visibility: "normal", Items: hookSampleItems()}
	}
	m := newHooksTestModel(t, rec)
	m = openHooksPanel(t, m)
	p := m.dock.Panel().(*hooksPanel)
	// Tab into the list, open the new form with n.
	mm, _ := m.Update(tKey("tab"))
	m = asModel(t, mm)
	mm, _ = m.Update(tKey("n"))
	m = asModel(t, mm)
	if p.page() != hooksPageForm {
		t.Fatalf("page = %s, want form", p.page())
	}
	if p.form.values["dataAccess"] != "summary" {
		t.Fatalf("new form access = %q, want summary default", p.form.values["dataAccess"])
	}
	// Invalid input stops save: empty ID. Move from Scope to the Save action
	// and Enter.
	mm, _ = m.Update(tKey("shift+tab")) // Cancel
	m = asModel(t, mm)
	mm, _ = m.Update(tKey("shift+tab")) // Save
	m = asModel(t, mm)
	mm, cmd := m.Update(tKey("enter"))
	m = asModel(t, mm)
	if cmd != nil {
		t.Fatal("invalid save should send nothing")
	}
	if p.form == nil || p.form.values["formError"] == "" {
		t.Fatal("invalid save should record a form error and keep the edits")
	}
	for _, req := range rec.requests() {
		if req.Action == "save" {
			t.Fatalf("invalid form sent save: %+v", req)
		}
	}
	// Toggle from the list never approves (Esc restored the list focus).
	mm, _ = m.Update(tKey("esc"))
	m = asModel(t, mm)
	m, _ = hookSendKey(t, m, "down")
	m, cmd = hookSendKey(t, m, "space")
	m = settleCalls(t, m, cmd)
	var toggled *acpwire.HooksRequest
	for _, req := range rec.requests() {
		if req.Action == "toggle" {
			r := req
			toggled = &r
		}
	}
	if toggled == nil {
		t.Fatal("space on a list row should send a toggle")
	}
	if len(toggled.HookSelections) != 0 {
		t.Fatalf("toggle must never approve: %+v", toggled.HookSelections)
	}
}

func TestHooksReview(t *testing.T) {
	items := []acpwire.HookInfo{
		{Source: "project", ID: "lint", State: "changed", Fingerprint: "fp-lint", Approval: "changed",
			Definition: acpwire.HookDefinition{ID: "lint", Event: "turn_end", Command: "./lint.sh"}},
		{Source: "project", ID: "guard", State: "needs_approval", Fingerprint: "fp-guard", Approval: "pending",
			Definition: acpwire.HookDefinition{ID: "guard", Event: "pre_tool_use", Command: "./guard.sh"}},
	}
	rec := &hooksRecorder{}
	rec.reply = func(req acpwire.HooksRequest) acpwire.HooksReply {
		if req.Action == "review" {
			return acpwire.HooksReply{Revision: "rev2"}
		}
		return acpwire.HooksReply{Revision: "rev1", Visibility: "normal", Items: items}
	}
	m := newHooksTestModel(t, rec)
	m = openHooksPanel(t, m)
	mm, _ := m.Update(tKey("tab"))
	m = asModel(t, mm)
	mm, _ = m.Update(tKey("r"))
	m = asModel(t, mm)
	p := m.dock.Panel().(*hooksPanel)
	if p.page() != hooksPageReview {
		t.Fatalf("page = %s, want review", p.page())
	}
	mm, cmd := m.Update(tKey("D")) // bulk decline
	m = asModel(t, mm)
	m = settleCalls(t, m, cmd)
	var review *acpwire.HooksRequest
	for _, req := range rec.requests() {
		if req.Action == "review" {
			r := req
			review = &r
		}
	}
	if review == nil {
		t.Fatal("bulk decline sent no review request")
	}
	if review.Revision != "rev1" {
		t.Fatalf("review revision = %q, want rev1", review.Revision)
	}
	if len(review.HookSelections) != 2 {
		t.Fatalf("bulk decline selections = %+v", review.HookSelections)
	}
	byID := map[string]acpwire.HookSelection{}
	for _, s := range review.HookSelections {
		byID[s.ID] = s
	}
	if byID["lint"].Decision != "decline" || byID["lint"].Fingerprint != "fp-lint" {
		t.Fatalf("lint selection = %+v", byID["lint"])
	}
	if byID["guard"].Decision != "decline" || byID["guard"].Fingerprint != "fp-guard" {
		t.Fatalf("guard selection = %+v", byID["guard"])
	}
}

func TestHooksSample(t *testing.T) {
	items := hookSampleItems()
	rec := &hooksRecorder{}
	rec.reply = func(req acpwire.HooksRequest) acpwire.HooksReply {
		switch req.Action {
		case "preview":
			return acpwire.HooksReply{Revision: "rev1", Result: &acpwire.HookResult{Matched: true, Filters: []string{"event", "tool"}, Category: "preview"}}
		case "test":
			exit := 1
			dur := 12
			return acpwire.HooksReply{Revision: "rev1", ErrorCode: "execution", Reason: "exit 1", Result: &acpwire.HookResult{Matched: true, DurationMS: &dur, ExitCode: &exit, Category: "error"}}
		}
		return acpwire.HooksReply{Revision: "rev1", Visibility: "normal", Items: items}
	}
	m := newHooksTestModel(t, rec)
	m = openHooksPanel(t, m)
	p := m.dock.Panel().(*hooksPanel)
	p.openDetail(items[0])
	// Preview sends preview only.
	p.openSample(items[0], "preview")
	var cmd tea.Cmd
	for i, a := range p.actions {
		if a.key == "preview" {
			_ = i
		}
	}
	// Drive the sample page directly through the panel's own Update.
	cmd = p.Update(tKey("enter")) // action 0 -> focus text
	_ = cmd
	p.sample.action = 1
	cmd = p.Update(tKey("enter"))
	m = settleCalls(t, m, cmd)
	reqs := rec.requests()
	preview := false
	for _, r := range reqs {
		if r.Action == "preview" {
			preview = true
			if r.EventJSON == "" || r.Source != "project" || r.ID != "lint" {
				t.Fatalf("preview request lost identity/sample: %+v", r)
			}
		}
		if r.Action == "test" {
			t.Fatalf("preview panel executed test: %+v", r)
		}
	}
	if !preview {
		t.Fatal("preview sent no preview request")
	}
	// Test is separate behind confirmation; cancelling executes nothing.
	p.openSample(items[0], "test")
	p.sample.action = 2
	_ = p.Update(tKey("enter")) // arm confirmation
	if !p.sample.confirm {
		t.Fatal("test should require confirmation")
	}
	_ = p.Update(tKey("esc")) // cancel
	for _, r := range rec.requests() {
		if r.Action == "test" {
			t.Fatalf("cancelled test executed: %+v", r)
		}
	}
	// Confirmed test runs once and shows duration, exit and execution error.
	p.openSample(items[0], "test")
	p.sample.action = 2
	_ = p.Update(tKey("enter"))
	cmd = p.Update(tKey("enter"))
	m = settleCalls(t, m, cmd)
	tests := 0
	for _, r := range rec.requests() {
		if r.Action == "test" {
			tests++
		}
	}
	if tests != 1 {
		t.Fatalf("confirmed test requests = %d, want 1", tests)
	}
	view := p.View(100, 32)
	for _, want := range []string{"12ms", "exit 1", "Execution error"} {
		if !strings.Contains(view, want) {
			t.Fatalf("sample view missing %q:\n%s", want, view)
		}
	}
}

func TestHooksLateReply(t *testing.T) {
	rec := &hooksRecorder{}
	rec.reply = func(acpwire.HooksRequest) acpwire.HooksReply {
		return acpwire.HooksReply{Revision: "rev1", Items: hookSampleItems()}
	}
	m := newHooksTestModel(t, rec)
	mm, cmd := m.dispatchCommand("/hooks")
	m = asModel(t, mm)
	if cmd == nil {
		t.Fatal("/hooks produced no request")
	}
	p := m.dock.Panel().(*hooksPanel)
	msg := cmd() // hooksRequestMsg, not dispatched yet
	m.dock.CloseNow()
	mm, next := m.Update(msg)
	m = asModel(t, mm)
	m = settleCalls(t, m, next)
	if len(p.items) != 0 {
		t.Fatalf("a closed panel applied a late reply: %+v", p.items)
	}
}
