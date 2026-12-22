package rpc

import (
	"context"
	"testing"

	"marshal/internal/acpwire"
)

func TestSuggestionsSendsTheListFrame(t *testing.T) {
	host, a := dialScripted(t, DialOptions{})
	session := attachScripted(t, host, a, "s1", acpwire.SessionStatus{WorkingDir: "B"})

	out := make(chan acpwire.SuggestionsResult, 1)
	errs := make(chan error, 1)
	go func() {
		res, err := session.Suggestions(context.Background())
		if err != nil {
			errs <- err
			return
		}
		out <- res
	}()

	req := nextMethod(t, a, acpwire.MethodSuggestionList)
	var params acpwire.ControlParams
	decodeParams(t, req, &params)
	if params != (acpwire.ControlParams{SessionID: "s1"}) {
		t.Fatalf("params = %+v, want session s1", params)
	}
	want := acpwire.SuggestionsResult{
		Pending: []acpwire.SuggestionEntry{{ID: 1, State: "pending", Lesson: "check it", Kind: "fact", Revision: 1}},
	}
	a.answer(t, req, want)
	select {
	case err := <-errs:
		t.Fatalf("Suggestions: %v", err)
	case res := <-out:
		if len(res.Pending) != 1 || res.Pending[0].ID != 1 || res.Pending[0].Lesson != "check it" {
			t.Fatalf("result = %+v, want the answered entry", res)
		}
	}
}

func TestApproveSuggestionSendsIDAndRevision(t *testing.T) {
	host, a := dialScripted(t, DialOptions{})
	session := attachScripted(t, host, a, "s1", acpwire.SessionStatus{WorkingDir: "B"})

	out := make(chan acpwire.SuggestionResult, 1)
	errs := make(chan error, 1)
	go func() {
		res, err := session.ApproveSuggestion(context.Background(), 7, 2)
		if err != nil {
			errs <- err
			return
		}
		out <- res
	}()

	req := nextMethod(t, a, acpwire.MethodSuggestionApprove)
	var params acpwire.SuggestionDecisionParams
	decodeParams(t, req, &params)
	if params != (acpwire.SuggestionDecisionParams{SessionID: "s1", ID: 7, Revision: 2}) {
		t.Fatalf("params = %+v, want id 7 at revision 2", params)
	}
	want := acpwire.SuggestionResult{Entry: acpwire.SuggestionEntry{ID: 7, State: "approved", Revision: 3}}
	a.answer(t, req, want)
	select {
	case err := <-errs:
		t.Fatalf("ApproveSuggestion: %v", err)
	case res := <-out:
		if res.Entry.ID != 7 || res.Entry.State != "approved" {
			t.Fatalf("result = %+v, want the committed entry", res.Entry)
		}
	}
}

func TestUndoSuggestionSendsOnlyTheID(t *testing.T) {
	host, a := dialScripted(t, DialOptions{})
	session := attachScripted(t, host, a, "s1", acpwire.SessionStatus{WorkingDir: "B"})

	out := make(chan acpwire.SuggestionResult, 1)
	errs := make(chan error, 1)
	go func() {
		res, err := session.UndoSuggestion(context.Background(), 9)
		if err != nil {
			errs <- err
			return
		}
		out <- res
	}()

	req := nextMethod(t, a, acpwire.MethodSuggestionUndo)
	var params acpwire.SuggestionUndoParams
	decodeParams(t, req, &params)
	if params != (acpwire.SuggestionUndoParams{SessionID: "s1", ID: 9}) {
		t.Fatalf("params = %+v, want only id 9", params)
	}
	want := acpwire.SuggestionResult{Entry: acpwire.SuggestionEntry{ID: 9, State: "undone", Revision: 4}}
	a.answer(t, req, want)
	select {
	case err := <-errs:
		t.Fatalf("UndoSuggestion: %v", err)
	case res := <-out:
		if res.Entry.ID != 9 || res.Entry.State != "undone" {
			t.Fatalf("result = %+v, want the undone entry", res.Entry)
		}
	}
}
