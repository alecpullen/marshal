package rpc

import (
	"context"
	"testing"

	"marshal/internal/acpwire"
)

func TestPreferencesSendsTheListFrame(t *testing.T) {
	host, a := dialScripted(t, DialOptions{})
	session := attachScripted(t, host, a, "s1", acpwire.SessionStatus{WorkingDir: "B"})

	out := make(chan acpwire.PreferencesResult, 1)
	errs := make(chan error, 1)
	go func() {
		res, err := session.Preferences(context.Background())
		if err != nil {
			errs <- err
			return
		}
		out <- res
	}()

	req := nextMethod(t, a, acpwire.MethodPreferencesList)
	var params acpwire.ControlParams
	decodeParams(t, req, &params)
	if params != (acpwire.ControlParams{SessionID: "s1"}) {
		t.Fatalf("params = %+v, want session s1", params)
	}
	want := acpwire.PreferencesResult{Entries: []acpwire.PreferenceEntry{{
		ID: "p1", State: "pending", Origin: "reflection",
		Text: "Prefer terse answers", Revision: 1,
	}}}
	a.answer(t, req, want)
	select {
	case err := <-errs:
		t.Fatalf("Preferences: %v", err)
	case res := <-out:
		if len(res.Entries) != 1 || res.Entries[0].ID != "p1" || res.Entries[0].Text != "Prefer terse answers" {
			t.Fatalf("result = %+v, want the answered entry", res)
		}
	}
}

func TestApprovePreferenceSendsIDRevisionAndText(t *testing.T) {
	host, a := dialScripted(t, DialOptions{})
	session := attachScripted(t, host, a, "s1", acpwire.SessionStatus{WorkingDir: "B"})

	out := make(chan acpwire.PreferenceMutationResult, 1)
	errs := make(chan error, 1)
	go func() {
		res, err := session.ApprovePreference(context.Background(), "p1", 2, "Prefer terse wording")
		if err != nil {
			errs <- err
			return
		}
		out <- res
	}()

	req := nextMethod(t, a, acpwire.MethodPreferencesApprove)
	var params acpwire.PreferencesApproveParams
	decodeParams(t, req, &params)
	if params != (acpwire.PreferencesApproveParams{SessionID: "s1", ID: "p1", Revision: 2, Text: "Prefer terse wording"}) {
		t.Fatalf("params = %+v, want id p1 at revision 2 with the reviewed text", params)
	}
	want := acpwire.PreferenceMutationResult{
		Entry:   acpwire.PreferenceEntry{ID: "p1", State: "covered", Revision: 3},
		Covered: true,
	}
	a.answer(t, req, want)
	select {
	case err := <-errs:
		t.Fatalf("ApprovePreference: %v", err)
	case res := <-out:
		if !res.Covered || res.Entry.State != "covered" {
			t.Fatalf("result = %+v, want the covered result", res)
		}
	}
}
