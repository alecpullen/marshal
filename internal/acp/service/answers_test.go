package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/internal/acpclient"
	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
)

// registerApproval publishes one ordinary approval and returns its key and the
// channel its decision arrives on.
func registerApproval(t *testing.T, state *session.State, call *session.PendingToolCall) (session.PromptKey, chan session.UserApprovalDecision) {
	t.Helper()
	ch := approvalChan()
	call.ResponseChan = ch
	key, err := state.RegisterApproval(context.Background(), call)
	if err != nil {
		t.Fatalf("RegisterApproval: %v", err)
	}
	return key, ch
}

// approvalDecision reads one decision off a settled approval's channel.
func approvalDecision(t *testing.T, ch chan session.UserApprovalDecision) session.UserApprovalDecision {
	t.Helper()
	select {
	case d := <-ch:
		return d
	case <-time.After(5 * time.Second):
		t.Fatal("the approval was never settled; the tool would block forever")
		return session.UserApprovalDecision{}
	}
}

// TestAnswerApprovalCarriesTheEdit pins that a once answer's edited command
// reaches the handler.
func TestAnswerApprovalCarriesTheEdit(t *testing.T) {
	state := newState(t, "s1")
	_, sess := New(Deps{State: state})
	key, ch := registerApproval(t, state, &session.PendingToolCall{
		ID:      "call-1",
		Name:    "shell.run",
		Command: "go test ./...",
		Risk:    "command",
	})

	const edited = "go test ./internal/..."
	if err := sess.AnswerApproval(context.Background(), key.ID, acpwire.ApprovalAnswer{
		Decision: acpwire.ApprovalOnce,
		Edited:   edited,
	}); err != nil {
		t.Fatalf("AnswerApproval: %v", err)
	}
	got := approvalDecision(t, ch)
	if !got.Approved || got.Edited != edited {
		t.Errorf("delivered decision = %+v, want an approval carrying %q", got, edited)
	}
}

// TestAStandingAnswerToAForcedApprovalDenies pins decision 5: neither session
// nor always may stand for a prompt that only an exact decision answers.
func TestAStandingAnswerToAForcedApprovalDenies(t *testing.T) {
	for _, decision := range []acpwire.ApprovalDecision{acpwire.ApprovalSession, acpwire.ApprovalAlways} {
		t.Run(string(decision), func(t *testing.T) {
			state := newState(t, "s1")
			_, sess := New(Deps{State: state})
			key, ch := registerApproval(t, state, &session.PendingToolCall{
				ID:                   "call-1",
				Name:                 "shell.run",
				Command:              "git push",
				ExactCommandApproval: true,
			})

			if err := sess.AnswerApproval(context.Background(), key.ID, acpwire.ApprovalAnswer{Decision: decision}); err != nil {
				t.Fatalf("AnswerApproval: %v", err)
			}
			if got := approvalDecision(t, ch); got.Approved {
				t.Errorf("delivered decision = %+v, want a deny", got)
			}
			if rules := state.SessionRules(); len(rules) != 0 {
				t.Errorf("SessionRules() = %v, want none added by a forced deny", rules)
			}
			path := filepath.Join(sess.userConfigDir(), "config.toml")
			if data, err := os.ReadFile(path); err == nil && strings.Contains(string(data), "git push") {
				t.Errorf("the user config at %s carries a rule for a forced deny:\n%s", path, data)
			}
		})
	}
}

// TestASessionAnswerAddsASessionRule pins the session answer: it approves and
// records the command for the rest of the session.
func TestASessionAnswerAddsASessionRule(t *testing.T) {
	state := newState(t, "s1")
	_, sess := New(Deps{State: state})
	key, ch := registerApproval(t, state, &session.PendingToolCall{
		ID:      "call-1",
		Name:    "shell.run",
		Command: "go build ./...",
		Risk:    "command",
	})

	if err := sess.AnswerApproval(context.Background(), key.ID, acpwire.ApprovalAnswer{Decision: acpwire.ApprovalSession}); err != nil {
		t.Fatalf("AnswerApproval: %v", err)
	}
	if got := approvalDecision(t, ch); !got.Approved {
		t.Errorf("delivered decision = %+v, want an approval", got)
	}
	if got := state.SessionRules(); len(got) != 1 || got[0] != "go build ./..." {
		t.Errorf("SessionRules() = %v, want the answered command", got)
	}
}

// TestAnUnregisteredApprovalIsAnsweredOnItsChannel pins the fallback a legacy
// fixture keeps: no registry key, its own channel, and an emptied slot.
func TestAnUnregisteredApprovalIsAnsweredOnItsChannel(t *testing.T) {
	state := newState(t, "s1")
	_, sess := New(Deps{State: state})

	ch := approvalChan()
	state.SetPendingApproval(&session.PendingToolCall{
		ID:           "call-1",
		Name:         "shell.run",
		Command:      "go test ./...",
		Risk:         "command",
		ResponseChan: ch,
	})
	approvals := sess.Pending().Approvals
	if len(approvals) != 1 {
		t.Fatalf("Pending().Approvals = %+v, want the one call", approvals)
	}

	if err := sess.AnswerApproval(context.Background(), approvals[0].Key, acpwire.ApprovalAnswer{Decision: acpwire.ApprovalOnce}); err != nil {
		t.Fatalf("AnswerApproval: %v", err)
	}
	if got := approvalDecision(t, ch); !got.Approved {
		t.Errorf("delivered decision = %+v, want an approval", got)
	}
	if got := state.PendingApproval(); got != nil {
		t.Errorf("PendingApproval() = %+v after the answer, want the slot empty", got)
	}
}

// TestAnAccessApprovalIsNotAnsweredAsAnApproval pins that a typed access
// request borrows the approval slot but settles only through AnswerAccess.
func TestAnAccessApprovalIsNotAnsweredAsAnApproval(t *testing.T) {
	state := newState(t, "s1")
	_, sess := New(Deps{State: state})
	if _, waiting, err := state.RegisterAccess(context.Background(), &session.PendingToolCall{
		ID:           "call-1",
		Name:         "mode.request",
		ResponseChan: approvalChan(),
	}, session.AccessIntent{System: true, Reason: "read outside"}); err != nil || !waiting {
		t.Fatalf("RegisterAccess = (%v, %v), want a published request", waiting, err)
	}
	approvals := sess.Pending().Approvals
	if len(approvals) != 1 {
		t.Fatalf("Pending().Approvals = %+v, want the access request", approvals)
	}

	if err := sess.AnswerApproval(context.Background(), approvals[0].Key, acpwire.ApprovalAnswer{Decision: acpwire.ApprovalOnce}); err == nil {
		t.Fatal("AnswerApproval settled a typed access request")
	}
	if _, ok := state.AccessRequest(); !ok {
		t.Error("the access request left the slot; AnswerApproval settled it")
	}
}

// TestAnAlwaysAnswerSavesAndAppliesTheRule pins the always answer: the rule is
// saved to the user config and applied to the session's.
func TestAnAlwaysAnswerSavesAndAppliesTheRule(t *testing.T) {
	state := newState(t, "s1")
	_, sess := New(Deps{State: state})
	call := &session.PendingToolCall{
		ID:      "call-1",
		Name:    "shell.run",
		Command: "go test ./...",
		Risk:    "command",
	}
	key, ch := registerApproval(t, state, call)

	if err := sess.AnswerApproval(context.Background(), key.ID, acpwire.ApprovalAnswer{Decision: acpwire.ApprovalAlways}); err != nil {
		t.Fatalf("AnswerApproval: %v", err)
	}
	if got := approvalDecision(t, ch); !got.Approved {
		t.Errorf("delivered decision = %+v, want an approval", got)
	}

	pattern := "go test ./..."
	path := filepath.Join(sess.userConfigDir(), "config.toml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the saved user config at %s: %v", path, err)
	}
	if !strings.Contains(string(data), pattern) {
		t.Errorf("the saved user config does not carry the pattern %q:\n%s", pattern, data)
	}

	var found bool
	for _, rule := range state.Config.Permissions.Rules {
		if rule.Permission == "shell" && rule.Pattern == pattern && rule.Action == "allow" {
			found = true
		}
	}
	if !found {
		t.Errorf("state.Config.Permissions.Rules = %+v, want a shell allow rule for %q",
			state.Config.Permissions.Rules, pattern)
	}
}

// TestAnAlwaysAnswerFallsBackToASessionRule pins the always answer whose save
// fails: the session rule is the fallback and the config gains nothing.
func TestAnAlwaysAnswerFallsBackToASessionRule(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("UserHomeDir: %v", err)
	}
	// A regular file where the config directory belongs makes every save fail.
	cfgDir := filepath.Join(home, ".config", "marshal")
	if err := os.RemoveAll(cfgDir); err != nil {
		t.Fatalf("clear the config dir: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(cfgDir), 0o755); err != nil {
		t.Fatalf("create the config parent: %v", err)
	}
	if err := os.WriteFile(cfgDir, []byte("not a directory"), 0o644); err != nil {
		t.Fatalf("block the config dir: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(cfgDir) })

	state := newState(t, "s1")
	_, sess := New(Deps{State: state})
	before := len(state.Config.Permissions.Rules)
	key, ch := registerApproval(t, state, &session.PendingToolCall{
		ID:      "call-1",
		Name:    "shell.run",
		Command: "go test ./...",
		Risk:    "command",
	})

	if err := sess.AnswerApproval(context.Background(), key.ID, acpwire.ApprovalAnswer{Decision: acpwire.ApprovalAlways}); err != nil {
		t.Fatalf("AnswerApproval: %v", err)
	}
	if got := approvalDecision(t, ch); !got.Approved {
		t.Errorf("delivered decision = %+v, want an approval", got)
	}
	if got := state.SessionRules(); len(got) != 1 || got[0] != "go test ./..." {
		t.Errorf("SessionRules() = %v, want the answered command", got)
	}
	if got := len(state.Config.Permissions.Rules); got != before {
		t.Errorf("state.Config.Permissions.Rules grew from %d to %d rules after a failed save", before, got)
	}
}

// TestSessionAnswerGrantsCaptureForSession pins the session answer on a
// command-less tool: the grant lands as a session permission rule, while a
// shell call still records its command rule.
func TestSessionAnswerGrantsCaptureForSession(t *testing.T) {
	state := newState(t, "s1")
	_, sess := New(Deps{State: state})
	key, ch := registerApproval(t, state, &session.PendingToolCall{
		ID:   "call-1",
		Name: "image.capture",
		Args: `{"target":"active_window"}`,
	})

	if err := sess.AnswerApproval(context.Background(), key.ID, acpwire.ApprovalAnswer{Decision: acpwire.ApprovalSession}); err != nil {
		t.Fatalf("AnswerApproval: %v", err)
	}
	if got := approvalDecision(t, ch); !got.Approved {
		t.Errorf("delivered decision = %+v, want an approval", got)
	}
	want := session.PermissionGrant{Permission: "image.capture", Pattern: "active_window"}
	if got := state.SessionPermissionRules(); len(got) != 1 || got[0] != want {
		t.Errorf("SessionPermissionRules() = %+v, want [%+v]", got, want)
	}
	if got := state.SessionRules(); len(got) != 0 {
		t.Errorf("SessionRules() = %v, want none for a command-less tool", got)
	}

	shellKey, shellCh := registerApproval(t, state, &session.PendingToolCall{
		ID:      "call-2",
		Name:    "shell.run",
		Command: "go build ./...",
	})
	if err := sess.AnswerApproval(context.Background(), shellKey.ID, acpwire.ApprovalAnswer{Decision: acpwire.ApprovalSession}); err != nil {
		t.Fatalf("AnswerApproval: %v", err)
	}
	if got := approvalDecision(t, shellCh); !got.Approved {
		t.Errorf("delivered decision = %+v, want an approval", got)
	}
	if got := state.SessionRules(); len(got) != 1 || got[0] != "go build ./..." {
		t.Errorf("SessionRules() = %v, want the answered command", got)
	}
}

// TestSessionAnswerGrantsProductionShapedCapture pins the call production
// builds: requestApproval fills Command with the tool's own name when the tool
// supplies none, so a grant routed on an empty Command would file the tool name
// as a shell rule and cover nothing.
func TestSessionAnswerGrantsProductionShapedCapture(t *testing.T) {
	state := newState(t, "s1")
	_, sess := New(Deps{State: state})
	key, ch := registerApproval(t, state, &session.PendingToolCall{
		ID:      "call-1",
		Name:    "image.capture",
		Command: "image.capture",
		Args:    `{"target":"screen"}`,
	})

	if err := sess.AnswerApproval(context.Background(), key.ID, acpwire.ApprovalAnswer{Decision: acpwire.ApprovalSession}); err != nil {
		t.Fatalf("AnswerApproval: %v", err)
	}
	if got := approvalDecision(t, ch); !got.Approved {
		t.Errorf("delivered decision = %+v, want an approval", got)
	}
	want := session.PermissionGrant{Permission: "image.capture", Pattern: "screen"}
	if got := state.SessionPermissionRules(); len(got) != 1 || got[0] != want {
		t.Errorf("SessionPermissionRules() = %+v, want [%+v]", got, want)
	}
	if got := state.SessionRules(); len(got) != 0 {
		t.Errorf("SessionRules() = %v, want none: a non-shell call is no command rule", got)
	}
}

// TestAlwaysAnswerFallbackGrantsSessionPermission pins the always answer whose
// save fails on a command-less tool: the fallback is a session permission
// grant, not an empty session command rule.
func TestAlwaysAnswerFallbackGrantsSessionPermission(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("UserHomeDir: %v", err)
	}
	// A regular file where the config directory belongs makes every save fail.
	cfgDir := filepath.Join(home, ".config", "marshal")
	if err := os.RemoveAll(cfgDir); err != nil {
		t.Fatalf("clear the config dir: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(cfgDir), 0o755); err != nil {
		t.Fatalf("create the config parent: %v", err)
	}
	if err := os.WriteFile(cfgDir, []byte("not a directory"), 0o644); err != nil {
		t.Fatalf("block the config dir: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(cfgDir) })

	state := newState(t, "s1")
	_, sess := New(Deps{State: state})
	key, ch := registerApproval(t, state, &session.PendingToolCall{
		ID:   "call-1",
		Name: "image.capture",
		Args: `{"target":"active_window"}`,
	})

	if err := sess.AnswerApproval(context.Background(), key.ID, acpwire.ApprovalAnswer{Decision: acpwire.ApprovalAlways}); err != nil {
		t.Fatalf("AnswerApproval: %v", err)
	}
	if got := approvalDecision(t, ch); !got.Approved {
		t.Errorf("delivered decision = %+v, want an approval", got)
	}
	want := session.PermissionGrant{Permission: "image.capture", Pattern: "active_window"}
	if got := state.SessionPermissionRules(); len(got) != 1 || got[0] != want {
		t.Errorf("SessionPermissionRules() = %+v, want the fallback grant [%+v]", got, want)
	}
	if got := state.SessionRules(); len(got) != 0 {
		t.Errorf("SessionRules() = %v, want none: the fallback must not append an empty command", got)
	}
}

// TestAnswerSkillGateRefusesAnUnknownChoice keeps the service's vocabulary
// check: a choice the wire does not carry settles nothing.
func TestAnswerSkillGateRefusesAnUnknownChoice(t *testing.T) {
	state := newState(t, "s1")
	_, sess := New(Deps{State: state})
	key, err := state.RegisterSkillGate(context.Background(), &session.PendingSkillGate{
		Skill:        "tdd",
		ResponseChan: make(chan session.SkillGateChoice, 1),
	})
	if err != nil {
		t.Fatalf("RegisterSkillGate: %v", err)
	}
	if err := sess.AnswerSkillGate(context.Background(), key.ID, acpwire.SkillGateChoice("maybe")); err == nil {
		t.Fatal("AnswerSkillGate accepted an unknown choice")
	}
	if sess.Pending().SkillGate == nil {
		t.Error("the gate settled on an unknown choice, want it still pending")
	}
}

// TestAnswerSudoHandsThePasswordOver pins that the handler receives the very
// slice the person answered with.
func TestAnswerSudoHandsThePasswordOver(t *testing.T) {
	state := newState(t, "s1")
	_, sess := New(Deps{State: state})
	ch := make(chan session.SudoAuthDecision, 1)
	key, err := state.RegisterSudoAuth(context.Background(), &session.PendingSudoAuth{
		Command:      "apt install jq",
		Reason:       "needs root",
		ResponseChan: ch,
	})
	if err != nil {
		t.Fatalf("RegisterSudoAuth: %v", err)
	}

	password := []byte("hunter2")
	if err := sess.AnswerSudo(context.Background(), key.ID, acpwire.SudoAnswer{OK: true, Password: password}); err != nil {
		t.Fatalf("AnswerSudo: %v", err)
	}
	select {
	case got := <-ch:
		if !got.OK {
			t.Fatalf("delivered decision = %+v, want OK", got)
		}
		if len(got.Password) == 0 || &got.Password[0] != &password[0] {
			t.Errorf("delivered password %q is not the slice the person answered with", got.Password)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the sudo prompt was never answered; the tool would block forever")
	}

	if err := sess.AnswerSudo(context.Background(), key.ID, acpwire.SudoAnswer{OK: false}); !acpclient.IsCode(err, acpwire.CodeRequestSettled) {
		t.Errorf("second AnswerSudo = %v, want a request-settled code", err)
	}
}

// TestASudoPasswordIsInNoRead pins T7: the password appears in no read, in no
// log, and in no base64 encoding of either.
func TestASudoPasswordIsInNoRead(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	state := newState(t, "s1")
	_, sess := New(Deps{State: state})
	ch := make(chan session.SudoAuthDecision, 1)
	key, err := state.RegisterSudoAuth(context.Background(), &session.PendingSudoAuth{
		Command:      "apt install jq",
		Reason:       "needs root",
		ResponseChan: ch,
	})
	if err != nil {
		t.Fatalf("RegisterSudoAuth: %v", err)
	}
	if err := sess.AnswerSudo(context.Background(), key.ID, acpwire.SudoAnswer{OK: true, Password: []byte("hunter2")}); err != nil {
		t.Fatalf("AnswerSudo: %v", err)
	}
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("the sudo prompt was never answered")
	}

	statusJSON, err := json.Marshal(sess.Status())
	if err != nil {
		t.Fatalf("marshal Status: %v", err)
	}
	pendingJSON, err := json.Marshal(sess.Pending())
	if err != nil {
		t.Fatalf("marshal Pending: %v", err)
	}
	secrets := []string{"hunter2", base64.StdEncoding.EncodeToString([]byte("hunter2"))}
	reads := map[string]string{
		"Status()":  string(statusJSON),
		"Pending()": string(pendingJSON),
		"the logs":  buf.String(),
	}
	for where, read := range reads {
		for _, secret := range secrets {
			if strings.Contains(read, secret) {
				t.Errorf("%s carries the password %q: %s", where, secret, read)
			}
		}
	}
}

// TestReconcileAccessReadsTheRuntime pins that the request comes from the
// runtime's seam, in the wire form Pending reports.
func TestReconcileAccessReadsTheRuntime(t *testing.T) {
	state := newState(t, "s1")
	calls := 0
	_, sess := New(Deps{
		State: state,
		AccessRequest: func() (session.AccessRequest, bool) {
			calls++
			return state.AccessRequest()
		},
		ResolveAccess: func(session.AccessChoice) (session.AccessResult, error) {
			return session.AccessResult{}, nil
		},
	})
	req, waiting, err := state.RegisterAccess(context.Background(), &session.PendingToolCall{
		ID:           "call-1",
		Name:         "mode.request",
		ResponseChan: approvalChan(),
	}, session.AccessIntent{System: true, Reason: "read outside"})
	if err != nil || !waiting {
		t.Fatalf("RegisterAccess = (%v, %v), want a published request", waiting, err)
	}

	got, ok := sess.ReconcileAccess(context.Background())
	if !ok {
		t.Fatal("ReconcileAccess reported no request, want the registered one")
	}
	if got.RequestID != req.RequestID {
		t.Errorf("RequestID = %q, want %q", got.RequestID, req.RequestID)
	}
	if got.SessionID != state.SessionID() {
		t.Errorf("SessionID = %q, want %q", got.SessionID, state.SessionID())
	}
	if got.Reason != req.Reason || !got.MissingSystem || got.MissingEditing {
		t.Errorf("reconciled request = %+v, want the registered request's reason and flags", got)
	}
	if calls != 1 {
		t.Errorf("the runtime's getter was called %d times, want once", calls)
	}
}

// TestReconcileAccessSkipsAnotherSessionsRequest pins that a request another
// session owns is neither presented nor settled.
func TestReconcileAccessSkipsAnotherSessionsRequest(t *testing.T) {
	state := newState(t, "s1")
	_, sess := New(Deps{
		State: state,
		AccessRequest: func() (session.AccessRequest, bool) {
			req, ok := state.AccessRequest()
			req.SessionID = "other"
			return req, ok
		},
		ResolveAccess: func(session.AccessChoice) (session.AccessResult, error) {
			return session.AccessResult{}, nil
		},
	})
	if _, waiting, err := state.RegisterAccess(context.Background(), &session.PendingToolCall{
		ID:           "call-1",
		Name:         "mode.request",
		ResponseChan: approvalChan(),
	}, session.AccessIntent{System: true, Reason: "read outside"}); err != nil || !waiting {
		t.Fatalf("RegisterAccess = (%v, %v), want a published request", waiting, err)
	}

	if _, ok := sess.ReconcileAccess(context.Background()); ok {
		t.Error("ReconcileAccess presented a request another session owns")
	}
	if _, ok := state.AccessRequest(); !ok {
		t.Error("the request left the slot; ReconcileAccess settled another session's request")
	}
}

// TestReconcileAccessNeedsBothCallbacks pins the fail-closed rule: without the
// whole seam, ReconcileAccess settles the request as failed rather than
// presenting one nobody can answer.
func TestReconcileAccessNeedsBothCallbacks(t *testing.T) {
	for _, tc := range []struct {
		name          string
		accessRequest func() (session.AccessRequest, bool)
		resolveAccess func(session.AccessChoice) (session.AccessResult, error)
	}{
		{name: "no callbacks"},
		{name: "getter only", accessRequest: func() (session.AccessRequest, bool) {
			return session.AccessRequest{}, false
		}},
		{name: "resolver only", resolveAccess: func(session.AccessChoice) (session.AccessResult, error) {
			return session.AccessResult{}, nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := newState(t, "s1")
			_, sess := New(Deps{State: state, AccessRequest: tc.accessRequest, ResolveAccess: tc.resolveAccess})
			call := &session.PendingToolCall{
				ID:           "call-1",
				Name:         "mode.request",
				ResponseChan: approvalChan(),
			}
			if _, waiting, err := state.RegisterAccess(context.Background(), call,
				session.AccessIntent{System: true, Reason: "read outside"}); err != nil || !waiting {
				t.Fatalf("RegisterAccess = (%v, %v), want a published request", waiting, err)
			}

			if _, ok := sess.ReconcileAccess(context.Background()); ok {
				t.Error("a session without the whole seam presented a request")
			}
			select {
			case d := <-call.ResponseChan:
				if d.Approved {
					t.Fatalf("delivered decision = %+v, want a failure", d)
				}
				if d.Access == nil || d.Access.Status != session.AccessFailed {
					t.Fatalf("delivered result = %+v, want a typed failure", d.Access)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the request was never settled; the tool would block forever")
			}
		})
	}
}

// TestAnswerAccessResolvesThroughTheRuntime pins the answer's round trip: the
// choice reaches the runtime converted, and the result comes back in wire form.
// TestAnswerAccessWithoutAResolverFailsClosed pins that an answer the session
// cannot resolve settles the request as failed and reports why.
func TestAnswerAccessWithoutAResolverFailsClosed(t *testing.T) {
	state := newState(t, "s1")
	_, sess := New(Deps{State: state})
	call := &session.PendingToolCall{
		ID:           "call-1",
		Name:         "mode.request",
		ResponseChan: approvalChan(),
	}
	req, waiting, err := state.RegisterAccess(context.Background(), call,
		session.AccessIntent{System: true, Reason: "read outside"})
	if err != nil || !waiting {
		t.Fatalf("RegisterAccess = (%v, %v), want a published request", waiting, err)
	}

	if _, err := sess.AnswerAccess(context.Background(), acpwire.AccessChoice{
		RequestID: req.RequestID,
		SessionID: req.SessionID,
		Approved:  true,
	}); err == nil {
		t.Fatal("AnswerAccess without a resolver reported success")
	}
	select {
	case d := <-call.ResponseChan:
		if d.Approved {
			t.Fatalf("delivered decision = %+v, want a failure", d)
		}
		if d.Access == nil || d.Access.Status != session.AccessFailed {
			t.Fatalf("delivered result = %+v, want a typed failure", d.Access)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the request was never settled; the tool would block forever")
	}
}

// TestRollbackRestoresAndLogs pins the two rollback paths: the restore and its
// audit row, whether the restore succeeded or failed.
// TestAClosedSessionAnswersNothing pins the closed-session check every answer
// call makes before anything else.
func TestAClosedSessionAnswersNothing(t *testing.T) {
	state := newState(t, "s1")
	host, old := New(Deps{State: state})
	key, err := state.RegisterApproval(context.Background(), &session.PendingToolCall{
		ID:           "call-1",
		Name:         "shell.run",
		Command:      "go test ./...",
		Risk:         "command",
		ResponseChan: approvalChan(),
	})
	if err != nil {
		t.Fatalf("RegisterApproval: %v", err)
	}

	host.swap(newState(t, "s2"))

	ctx := context.Background()
	for _, tc := range []struct {
		name string
		call func() error
	}{
		{name: "AnswerApproval", call: func() error {
			return old.AnswerApproval(ctx, key.ID, acpwire.ApprovalAnswer{Decision: acpwire.ApprovalOnce})
		}},
		{name: "AnswerQuestion", call: func() error {
			return old.AnswerQuestion(ctx, key.ID, []acpwire.Answer{{Question: "q", Answer: "a"}})
		}},
		{name: "AnswerSkillGate", call: func() error {
			return old.AnswerSkillGate(ctx, key.ID, acpwire.SkillGateAllowOnce)
		}},
		{name: "AnswerSudo", call: func() error {
			return old.AnswerSudo(ctx, key.ID, acpwire.SudoAnswer{OK: true})
		}},
		{name: "AnswerAccess", call: func() error {
			_, err := old.AnswerAccess(ctx, acpwire.AccessChoice{RequestID: "r1", SessionID: "s1"})
			return err
		}},
		{name: "Rollback", call: func() error {
			return old.Rollback(ctx)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.call(); !acpclient.IsCode(err, acpwire.CodeSessionClosed) {
				t.Errorf("%s on a closed session = %v, want a session-closed code", tc.name, err)
			}
		})
	}
	if _, ok := old.ReconcileAccess(ctx); ok {
		t.Error("a closed session reconciled an access request")
	}
	if state.PendingApproval() == nil {
		t.Error("the closed session's approval left the state; an answer settled it")
	}
}

// TestAlwaysRuleRespectsUserConfigPathAndClonesRulesSlice pins both halves of
// the always answer: the rule is saved to the user config the runtime was
// given (Deps.UserConfigPath), not to a path the process happens to compute,
// and it is appended to a clone of the snapshot's rules so the array the live
// config shares is never written through.
func TestAlwaysRuleRespectsUserConfigPathAndClonesRulesSlice(t *testing.T) {
	state := newState(t, "s1")
	home := t.TempDir()
	userConfig := filepath.Join(t.TempDir(), "elsewhere", "config.toml")
	_, sess := New(Deps{State: state, HomeDir: home, UserConfigPath: userConfig})

	// A live rules slice with room to grow is what makes an in-place append
	// visible: a snapshot shares its backing array with the state's config.
	cfg := state.ConfigSnapshot()
	rules := make([]config.PermissionRule, 0, 4)
	rules = append(rules, config.PermissionRule{Permission: "shell", Pattern: "git status", Action: "allow"})
	cfg.Permissions.Rules = rules
	if _, err := state.RebaseInteractionConfig(cfg); err != nil {
		t.Fatalf("RebaseInteractionConfig: %v", err)
	}
	held := state.ConfigSnapshot().Permissions.Rules

	apply := sess.alwaysRule(&session.PendingToolCall{
		ID:      "call-1",
		Name:    "shell.run",
		Command: "go test ./...",
		Risk:    "command",
	})
	if err := apply(); err != nil {
		t.Fatalf("alwaysRule: %v", err)
	}

	// The rule was saved where the runtime reads the user config.
	data, err := os.ReadFile(userConfig)
	if err != nil {
		t.Fatalf("read the user config at %s: %v", userConfig, err)
	}
	if !strings.Contains(string(data), "go test ./...") {
		t.Errorf("the saved user config at %s does not carry the rule:\n%s", userConfig, data)
	}
	if _, err := os.Stat(filepath.Join(home, ".config", "marshal", "config.toml")); err == nil {
		t.Error("the rule was written under the home, not the runtime's user config path")
	}

	// The state carries the rule...
	applied := state.ConfigSnapshot().Permissions.Rules
	if len(applied) != 2 {
		t.Fatalf("the state has %d permission rules, want the seeded one plus the answer: %+v", len(applied), applied)
	}
	if last := applied[len(applied)-1]; last.Pattern != "go test ./..." || last.Action != "allow" {
		t.Errorf("the applied rule is %+v, want the answered command allowed", last)
	}
	// ...and the snapshot taken before the answer still holds what it held. An
	// append into the shared array would leave the new rule one past its length.
	if len(held) == cap(held) {
		t.Fatal("the seeded slice has no spare capacity, so an in-place append would not show")
	}
	if grew := held[:len(held)+1]; grew[len(held)].Pattern == "go test ./..." {
		t.Error("the new rule was appended into the array the snapshot shares, not a clone")
	}
}
