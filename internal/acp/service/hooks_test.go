package service

import (
	"context"
	"errors"
	"testing"

	"marshal/internal/acpwire"
	"marshal/internal/trust"
)

func TestHookTrustSelection(t *testing.T) {
	dir := t.TempDir()
	hooks := []acpwire.HookInfo{
		{Source: "project", ID: "fmt", Fingerprint: "fp-fmt"},
		{Source: "project", ID: "check", Fingerprint: "fp-check"},
	}
	var applied []trust.Decision
	var gotSelections [][]acpwire.HookSelection
	host, sess := New(Deps{
		State:       trustState(t),
		TrustPrompt: dir,
		TrustHooks:  func() ([]acpwire.HookInfo, error) { return hooks, nil },
		ApplyTrustWithHooks: func(_ context.Context, d trust.Decision, sels []acpwire.HookSelection) error {
			applied = append(applied, d)
			gotSelections = append(gotSelections, append([]acpwire.HookSelection(nil), sels...))
			return nil
		},
	})
	t.Cleanup(sess.Release)

	// Hooks are listed with the trust prompt even before folder trust.
	prompt := host.TrustPrompt()
	if len(prompt.Hooks) != 2 || prompt.Hooks[0].Fingerprint != "fp-fmt" {
		t.Fatalf("TrustPrompt hooks = %+v", prompt.Hooks)
	}

	// A stale script fingerprint rejects the whole batch and records nothing.
	err := host.DecideTrustWithHooks(context.Background(), dir, acpwire.TrustPermanent, []acpwire.HookSelection{
		{Source: "project", ID: "fmt", Fingerprint: "fp-old", Decision: "approve"},
	})
	if err == nil {
		t.Fatal("stale selection accepted")
	}
	if len(applied) != 0 {
		t.Fatalf("stale selection recorded %v", applied)
	}

	// A permanent subset persists only the displayed choice; the omitted hook
	// is never granted implicitly.
	err = host.DecideTrustWithHooks(context.Background(), dir, acpwire.TrustPermanent, []acpwire.HookSelection{
		{Source: "project", ID: "fmt", Fingerprint: "fp-fmt", Decision: "approve"},
	})
	if err != nil {
		t.Fatalf("DecideTrustWithHooks: %v", err)
	}
	if len(applied) != 1 || applied[0] != trust.DecisionTrustPermanent {
		t.Fatalf("applied = %v", applied)
	}
	if len(gotSelections[0]) != 1 || gotSelections[0][0].ID != "fmt" {
		t.Fatalf("selections = %+v, want only fmt", gotSelections[0])
	}

	// The prompt was already settled by the permanent trust, so a second
	// answer succeeds without effect.
	err = host.DecideTrustWithHooks(context.Background(), dir, acpwire.TrustSession, []acpwire.HookSelection{
		{Source: "project", ID: "check", Fingerprint: "fp-check", Decision: "decline"},
	})
	if err != nil {
		t.Fatalf("second answer after settled prompt: %v", err)
	}
	if len(applied) != 1 {
		t.Fatalf("second answer applied again: %v", applied)
	}

	// A fresh host forwards a session-only decision with its selection and
	// settles the prompt; the session answer's lifetime belongs to the
	// session, not to this service's disk.
	var sessionApplied []trust.Decision
	host2, sess2 := New(Deps{
		State:       trustState(t),
		TrustPrompt: dir,
		TrustHooks:  func() ([]acpwire.HookInfo, error) { return hooks, nil },
		ApplyTrustWithHooks: func(_ context.Context, d trust.Decision, sels []acpwire.HookSelection) error {
			sessionApplied = append(sessionApplied, d)
			if len(sels) != 2 || sels[1].Decision != "decline" {
				t.Fatalf("session selections = %+v", sels)
			}
			return nil
		},
	})
	t.Cleanup(sess2.Release)
	if err := host2.DecideTrustWithHooks(context.Background(), dir, acpwire.TrustSession, []acpwire.HookSelection{
		{Source: "project", ID: "fmt", Fingerprint: "fp-fmt", Decision: "approve"},
		{Source: "project", ID: "check", Fingerprint: "fp-check", Decision: "decline"},
	}); err != nil {
		t.Fatalf("session trust: %v", err)
	}
	if len(sessionApplied) != 1 || sessionApplied[0] != trust.DecisionTrustSession {
		t.Fatalf("session applied = %v", sessionApplied)
	}

	// Discovery failure reports unavailable without granting anything.
	failHost, failSess := New(Deps{
		State:       trustState(t),
		TrustPrompt: dir,
		TrustHooks:  func() ([]acpwire.HookInfo, error) { return nil, errors.New("unreadable") },
	})
	t.Cleanup(failSess.Release)
	unavailable := failHost.TrustPrompt()
	if len(unavailable.Hooks) != 1 || unavailable.Hooks[0].State != "unavailable" || unavailable.Hooks[0].Effective {
		t.Fatalf("unavailable prompt = %+v", unavailable.Hooks)
	}
}

func TestHookTrustDeclineAfterSettled(t *testing.T) {
	dir := t.TempDir()
	hooks := []acpwire.HookInfo{
		{Source: "project", ID: "fmt", Fingerprint: "fp-fmt"},
	}
	var calls int
	host, sess := New(Deps{
		State:       trustState(t),
		TrustPrompt: dir,
		TrustHooks:  func() ([]acpwire.HookInfo, error) { return hooks, nil },
		ApplyTrustWithHooks: func(context.Context, trust.Decision, []acpwire.HookSelection) error {
			calls++
			return nil
		},
	})
	t.Cleanup(sess.Release)

	// Settle the prompt with an approval.
	if err := host.DecideTrustWithHooks(context.Background(), dir, acpwire.TrustPermanent, []acpwire.HookSelection{
		{Source: "project", ID: "fmt", Fingerprint: "fp-fmt", Decision: "approve"},
	}); err != nil {
		t.Fatalf("settle: %v", err)
	}
	if calls != 1 {
		t.Fatalf("settle calls = %d, want 1", calls)
	}
	// A late decline from a stale screen, even with a changed fingerprint,
	// succeeds without effect and never reaches the callback.
	if err := host.DecideTrustWithHooks(context.Background(), dir, acpwire.TrustDecline, []acpwire.HookSelection{
		{Source: "project", ID: "fmt", Fingerprint: "fp-old", Decision: "decline"},
	}); err != nil {
		t.Fatalf("late decline after settled: %v", err)
	}
	if calls != 1 {
		t.Fatalf("late decline applied: calls = %d", calls)
	}
}

func TestHookTrustAcceptStaleSelection(t *testing.T) {
	dir := t.TempDir()
	fresh := []acpwire.HookInfo{
		{Source: "project", ID: "fmt", Fingerprint: "fp-new"},
	}
	var accepted int
	host, sess := New(Deps{
		State:      trustState(t),
		TrustHooks: func() ([]acpwire.HookInfo, error) { return fresh, nil },
		ProjectTrust: func(context.Context) (acpwire.TrustStatus, error) {
			return acpwire.TrustStatus{Root: dir, Reviewed: "rev-2"}, nil
		},
		AcceptWithHooks: func(context.Context, string, trust.Decision, []acpwire.HookSelection) (acpwire.TrustAcceptResult, error) {
			accepted++
			return acpwire.TrustAcceptResult{}, nil
		},
	})
	t.Cleanup(sess.Release)

	// A stale fingerprint records nothing and answers Changed with the
	// refreshed folder status and hook list, as the project-child path does.
	res, err := host.AcceptProjectTrustWithHooks(context.Background(), dir, acpwire.TrustPermanent, []acpwire.HookSelection{
		{Source: "project", ID: "fmt", Fingerprint: "fp-old", Decision: "approve"},
	})
	if err != nil {
		t.Fatalf("stale accept = %v", err)
	}
	if accepted != 0 {
		t.Fatalf("stale accept invoked the callback %d times", accepted)
	}
	if !res.Changed {
		t.Fatalf("stale accept Changed = false: %+v", res)
	}
	if res.Status.Reviewed != "rev-2" || len(res.Status.Hooks) != 1 || res.Status.Hooks[0].Fingerprint != "fp-new" {
		t.Fatalf("refreshed status = %+v", res.Status)
	}
}

func TestHooksClosed(t *testing.T) {
	called := false
	host, sess := New(Deps{
		State: trustState(t),
		ManageHooks: func(context.Context, acpwire.HooksRequest) (acpwire.HooksReply, error) {
			called = true
			return acpwire.HooksReply{}, nil
		},
	})
	_ = host
	reply, err := sess.Hooks(context.Background(), acpwire.HooksRequest{Action: "list"})
	if err != nil || !called {
		t.Fatalf("open Hooks = %+v, %v, called=%v", reply, err, called)
	}
	called = false
	sess.Release()
	_, err = sess.Hooks(context.Background(), acpwire.HooksRequest{Action: "list"})
	if err == nil {
		t.Fatal("closed session served hooks")
	}
	if called {
		t.Fatal("closed session ran the management callback")
	}
}
