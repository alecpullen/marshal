package learn

import (
	"context"
	"strings"
	"testing"

	"marshal/internal/acpwire"
	"marshal/internal/app/tui/settings"
)

// typeStubService is a scripted Service for the panel tests.
type typeStubService struct {
	manualCalls int
}

func (s *typeStubService) LearnManual(context.Context, acpwire.LearnManualParams) (acpwire.SkillDraft, error) {
	s.manualCalls++
	return acpwire.SkillDraft{ID: 9, Kind: "new", Status: "pending"}, nil
}
func (s *typeStubService) EditLearnDraft(context.Context, acpwire.SkillDraftEditParams) (acpwire.SkillDraft, error) {
	return acpwire.SkillDraft{}, nil
}
func (s *typeStubService) ApplyLearnDraft(context.Context, acpwire.SkillDraftApplyParams) (acpwire.SkillDraft, error) {
	return acpwire.SkillDraft{}, nil
}
func (s *typeStubService) DismissLearnDraft(context.Context, acpwire.SkillDraftResolveParams) (acpwire.SkillDraft, error) {
	return acpwire.SkillDraft{}, nil
}
func (s *typeStubService) RevertLearnDraft(context.Context, acpwire.SkillDraftResolveParams) (acpwire.SkillDraft, error) {
	return acpwire.SkillDraft{}, nil
}

func learnFieldByID(t *testing.T, fields []*settings.Field, id string) *settings.Field {
	t.Helper()
	for _, f := range fields {
		if settings.FieldID(f) == id {
			return f
		}
	}
	t.Fatalf("no field %q", id)
	return nil
}

// pendingDraft is one pending draft citing a turn and a stale file.
func pendingDraft() acpwire.SkillDraft {
	return acpwire.SkillDraft{
		ID: 1, Revision: 2, Status: "pending", Kind: "new",
		Type: "troubleshooting", TypeLabel: "Troubleshooting",
		Purpose: "Fix a build", Rationale: "the turn showed it",
		Turns:       []acpwire.SkillDraftCitation{{Ref: "T1", Text: "the turn text", Available: true}},
		Files:       []acpwire.SkillDraftCitation{{Path: "internal/build.go", StartLine: 1, EndLine: 3, Text: "package build", Stale: true}},
		Content:     "+++\nname = \"fix-build\"\n+++\n\nBody.\n",
		TargetScope: "project", TargetSource: "fix-build.md",
		TargetPath: "/repo/.marshal/skills/fix-build.md",
		Shadowing:  "builtin copy brainstorming currently wins",
		Stale:      true, StaleReason: "internal/build.go changed since it was captured",
	}
}

func TestLearnPanelShowsPendingDraftAndTooltips(t *testing.T) {
	res := acpwire.LearnResult{
		Drafts:   []acpwire.SkillDraft{pendingDraft()},
		Searches: 2, Files: 1, Bytes: 128,
	}
	p := NewPanel(&typeStubService{}, res)
	fields := settings.FieldListRows(p.ActiveList())
	row := learnFieldByID(t, fields, "draft.1")
	if !strings.Contains(settings.FieldTitle(row), "Troubleshooting") {
		t.Errorf("draft row title = %q, want the type label", settings.FieldTitle(row))
	}
	if settings.FieldDesc(row) == "" {
		t.Error("draft row has no tooltip")
	}
	for _, f := range fields {
		if settings.FieldDesc(f) == "" {
			t.Errorf("field %q has no tooltip", settings.FieldID(f))
		}
	}

	detail := p.detailFrame(res.Drafts[0])
	detailFields := settings.FieldListRows(settings.FrameList(detail))
	// A stale source, an unavailable turn and the shadowing preview are shown.
	if f := learnFieldByID(t, detailFields, "draft.stale"); settings.FieldGetStr(f) == "" {
		t.Error("stale warning is empty")
	}
	if f := learnFieldByID(t, detailFields, "draft.file.0"); !strings.Contains(settings.FieldGetStr(f), "stale") {
		t.Errorf("stale file text = %q, want a stale warning", settings.FieldGetStr(f))
	}
	if f := learnFieldByID(t, detailFields, "draft.shadowing"); settings.FieldGetStr(f) == "" {
		t.Error("shadowing preview is empty")
	}
	// The pending draft offers edit, apply, dismiss.
	for _, id := range []string{"action.edit", "action.apply", "action.dismiss"} {
		f := learnFieldByID(t, detailFields, id)
		if settings.FieldDesc(f) == "" {
			t.Errorf("%s has no tooltip", id)
		}
	}
}

func TestLearnPanelShowsUnavailableSourceAndError(t *testing.T) {
	d := pendingDraft()
	d.Turns = []acpwire.SkillDraftCitation{{Ref: "T1", Text: "gone", Available: false}}
	d.Error = "the content no longer parses"
	d.Status = "pending"
	res := acpwire.LearnResult{Drafts: []acpwire.SkillDraft{d}}
	p := NewPanel(&typeStubService{}, res)
	detailFields := settings.FieldListRows(settings.FrameList(p.detailFrame(d)))
	if f := learnFieldByID(t, detailFields, "draft.turn.0"); settings.FieldGetStr(f) != "source unavailable" {
		t.Errorf("unavailable turn = %q", settings.FieldGetStr(f))
	}
	if f := learnFieldByID(t, detailFields, "draft.error"); !strings.Contains(settings.FieldGetStr(f), "no longer parses") {
		t.Errorf("error text = %q", settings.FieldGetStr(f))
	}
}

func TestLearnPanelShowsEmptyAndManualStates(t *testing.T) {
	p := NewPanel(&typeStubService{}, acpwire.LearnResult{})
	fields := settings.FieldListRows(p.ActiveList())
	empty := learnFieldByID(t, fields, "learn.empty")
	if !strings.Contains(settings.FieldDesc(empty), "No project skill drafts") {
		t.Errorf("empty text = %q", settings.FieldDesc(empty))
	}

	svc := &typeStubService{}
	p = NewPanel(svc, acpwire.LearnResult{Manual: true})
	fields = settings.FieldListRows(p.ActiveList())
	learnFieldByID(t, fields, "manual.template")
	learnFieldByID(t, fields, "manual.target")
	if svc.manualCalls != 0 {
		t.Fatalf("panel made %d model calls", svc.manualCalls)
	}

	res := acpwire.LearnResult{RetrievalFailed: `search "build": boom`, Manual: true}
	p = NewPanel(&typeStubService{}, res)
	fields = settings.FieldListRows(p.ActiveList())
	if f := learnFieldByID(t, fields, "learn.retrieval"); !strings.Contains(settings.FieldDesc(f), "search") {
		t.Errorf("retrieval failure text = %q", settings.FieldDesc(f))
	}
}
