package rpc

import (
	"context"
	"reflect"
	"testing"

	"marshal/internal/acpwire"
)

// assertSkillRPC runs one call over a scripted connection: it checks the
// method and the params the client sent (with the session's ID), answers
// with reply and returns the decoded result.
func assertSkillRPC[P, R any](t *testing.T, method string, params P, reply R, call func(*Session) (R, error)) R {
	t.Helper()
	host, a := dialScripted(t, DialOptions{})
	session := attachScripted(t, host, a, "s1", acpwire.SessionStatus{WorkingDir: "B"})

	out := startCall(func() (R, error) { return call(session) })
	req := nextMethod(t, a, method)
	if got := decodeCall[P](t, req); !reflect.DeepEqual(got, params) {
		t.Fatalf("%s params = %+v, want %+v", method, got, params)
	}
	a.answer(t, req, reply)
	got := awaitValue(t, out)
	if got.err != nil {
		t.Fatalf("%s: %v", method, got.err)
	}
	if !reflect.DeepEqual(got.value, reply) {
		t.Fatalf("%s = %+v, want %+v", method, got.value, reply)
	}
	return got.value
}

func TestSkillDraftCallsSendTheirMethodAndSessionID(t *testing.T) {
	ctx := context.Background()
	draft := acpwire.SkillDraft{ID: 1, Revision: 2, Status: "pending", Kind: "new", Type: "troubleshooting", TypeLabel: "Troubleshooting"}
	typesResult := acpwire.SkillTypeResult{Scope: "project", Source: "proj.md", Type: "checklist", TypeLabel: "Checklist", CanUndo: true}

	assertSkillRPC(t, acpwire.MethodLearn,
		acpwire.LearnParams{SessionID: "s1", Topic: "build"},
		acpwire.LearnResult{Drafts: []acpwire.SkillDraft{draft}},
		func(s *Session) (acpwire.LearnResult, error) {
			return s.Learn(ctx, acpwire.LearnParams{Topic: "build"})
		})

	assertSkillRPC(t, acpwire.MethodLearnManual,
		acpwire.LearnManualParams{SessionID: "s1", Template: "workflow"},
		draft,
		func(s *Session) (acpwire.SkillDraft, error) {
			return s.LearnManual(ctx, acpwire.LearnManualParams{Template: "workflow"})
		})

	{
		host, a := dialScripted(t, DialOptions{})
		session := attachScripted(t, host, a, "s1", acpwire.SessionStatus{WorkingDir: "B"})
		out := startCall(func() ([]acpwire.SkillDraft, error) { return session.LearnDrafts(ctx) })
		req := nextMethod(t, a, acpwire.MethodLearnDrafts)
		if got := decodeCall[acpwire.ControlParams](t, req); !reflect.DeepEqual(got, acpwire.ControlParams{SessionID: "s1"}) {
			t.Fatalf("learn_drafts params = %+v, want the session ID", got)
		}
		a.answer(t, req, acpwire.SkillDraftList{Drafts: []acpwire.SkillDraft{draft}})
		got := awaitValue(t, out)
		if got.err != nil {
			t.Fatalf("LearnDrafts: %v", got.err)
		}
		if len(got.value) != 1 || got.value[0].Kind != "new" {
			t.Fatalf("LearnDrafts = %+v, want the one draft", got.value)
		}
	}

	assertSkillRPC(t, acpwire.MethodLearnDraftEdit,
		acpwire.SkillDraftEditParams{SessionID: "s1", ID: 1, Revision: 2, Content: "edited"},
		draft,
		func(s *Session) (acpwire.SkillDraft, error) {
			return s.EditLearnDraft(ctx, acpwire.SkillDraftEditParams{ID: 1, Revision: 2, Content: "edited"})
		})

	assertSkillRPC(t, acpwire.MethodLearnDraftApply,
		acpwire.SkillDraftApplyParams{SessionID: "s1", ID: 1, Revision: 2, Content: "markdown"},
		draft,
		func(s *Session) (acpwire.SkillDraft, error) {
			return s.ApplyLearnDraft(ctx, acpwire.SkillDraftApplyParams{ID: 1, Revision: 2, Content: "markdown"})
		})

	assertSkillRPC(t, acpwire.MethodLearnDraftDismiss,
		acpwire.SkillDraftResolveParams{SessionID: "s1", ID: 1},
		draft,
		func(s *Session) (acpwire.SkillDraft, error) {
			return s.DismissLearnDraft(ctx, acpwire.SkillDraftResolveParams{ID: 1})
		})

	assertSkillRPC(t, acpwire.MethodLearnDraftRevert,
		acpwire.SkillDraftResolveParams{SessionID: "s1", ID: 1},
		draft,
		func(s *Session) (acpwire.SkillDraft, error) {
			return s.RevertLearnDraft(ctx, acpwire.SkillDraftResolveParams{ID: 1})
		})

	params := acpwire.SkillTypeParams{SessionID: "s1", Scope: "project", Source: "proj.md", Type: "checklist"}
	assertSkillRPC(t, acpwire.MethodSkillsSetType, params, typesResult,
		func(s *Session) (acpwire.SkillTypeResult, error) { return s.SetSkillType(ctx, params) })

	assertSkillRPC(t, acpwire.MethodSkillsUndoType, params, typesResult,
		func(s *Session) (acpwire.SkillTypeResult, error) { return s.UndoSkillType(ctx, params) })
}
