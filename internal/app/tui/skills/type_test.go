package skills

import (
	"context"
	"strings"
	"testing"

	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/tui/settings"
)

// typeStubSvc is a scripted Service for the type-editor tests.
type typeStubSvc struct {
	entries []acpwire.SkillEntry
}

func (s *typeStubSvc) Config() config.Config        { return config.Default() }
func (s *typeStubSvc) Status() acpwire.SessionStatus { return acpwire.SessionStatus{} }
func (s *typeStubSvc) Skills(context.Context) ([]acpwire.SkillEntry, error) {
	return s.entries, nil
}
func (s *typeStubSvc) LoadSkill(context.Context, string, string) (string, error)     { return "", nil }
func (s *typeStubSvc) InstallSkill(context.Context, string, string) (string, error)  { return "", nil }
func (s *typeStubSvc) RemoveSkill(context.Context, string, string) error             { return nil }
func (s *typeStubSvc) SetSkillAutoload(context.Context, string, bool) error           { return nil }
func (s *typeStubSvc) SetSkillPreferShared(context.Context, string, bool) error        { return nil }
func (s *typeStubSvc) SetSkillGate(context.Context, bool) error                        { return nil }
func (s *typeStubSvc) ClearSkillGateDecision(context.Context, string) error            { return nil }
func (s *typeStubSvc) SetSkillType(context.Context, acpwire.SkillTypeParams) (acpwire.SkillTypeResult, error) {
	return acpwire.SkillTypeResult{Type: "checklist", TypeLabel: "Checklist", CanUndo: true}, nil
}
func (s *typeStubSvc) UndoSkillType(context.Context, acpwire.SkillTypeParams) (acpwire.SkillTypeResult, error) {
	return acpwire.SkillTypeResult{Type: "workflow", TypeLabel: "Workflow"}, nil
}

func typeFieldByID(t *testing.T, fields []*settings.Field, id string) *settings.Field {
	t.Helper()
	for _, f := range fields {
		if settings.FieldID(f) == id {
			return f
		}
	}
	t.Fatalf("no field %q", id)
	return nil
}

func TestSkillsPanelTypeFilterShowsMatchingTypes(t *testing.T) {
	svc := &typeStubSvc{entries: []acpwire.SkillEntry{
		{Scope: "global", Source: "typed.md", Name: "typed", Type: "troubleshooting", TypeLabel: "Troubleshooting", Effective: true},
		{Scope: "global", Source: "plain.md", Name: "plain", Effective: true},
	}}
	p := NewPanel(svc, true)
	p.list.Refresh()
	rows := settings.FieldListRows(p.list)
	typeFieldByID(t, rows, "filter.type")
	typedRow := typeFieldByID(t, rows, skillRowID("global", "typed.md"))
	if !strings.Contains(typedRow.Summary(), "Troubleshooting") {
		t.Errorf("row summary = %q, want the type label", typedRow.Summary())
	}
	typeFieldByID(t, rows, skillRowID("global", "plain.md"))

	p.typeFilter = "troubleshooting"
	p.list.Refresh()
	rows = settings.FieldListRows(p.list)
	typeFieldByID(t, rows, skillRowID("global", "typed.md"))
	for _, f := range rows {
		if settings.FieldID(f) == skillRowID("global", "plain.md") {
			t.Error("an untyped skill is shown under the troubleshooting filter")
		}
	}

	p.typeFilter = "uncategorized"
	p.list.Refresh()
	rows = settings.FieldListRows(p.list)
	typeFieldByID(t, rows, skillRowID("global", "plain.md"))
	for _, f := range rows {
		if settings.FieldID(f) == skillRowID("global", "typed.md") {
			t.Error("a troubleshooting skill is shown under the uncategorized filter")
		}
	}
}

func TestSkillsPanelTypeEditorAndReadOnlyCopies(t *testing.T) {
	entries := []acpwire.SkillEntry{
		{Scope: "builtin", Source: "brainstorming", Name: "brainstorming", Type: "workflow", TypeLabel: "Workflow"},
		{Scope: "shared", Source: "shared.md", Name: "shared", TypeLabel: "Uncategorized"},
		{Scope: "global", Source: "glob.md", Name: "glob", TypeLabel: "Uncategorized"},
		{Scope: "project", Source: "proj.md", Name: "proj", TypeLabel: "Uncategorized"},
	}
	p := NewPanel(&typeStubSvc{entries: entries}, true)
	for _, s := range entries {
		fields := settings.FieldListRows(settings.FrameList(p.detailFrame(s)))
		readOnly := false
		for _, f := range fields {
			if settings.FieldID(f) == "detail.settype" && (s.Scope == "builtin" || s.Scope == "shared") {
				t.Errorf("%s/%s offers a type selector, want a read-only explanation", s.Scope, s.Source)
			}
			if strings.Contains(settings.FieldDesc(f), "read-only") {
				readOnly = true
			}
		}
		managed := s.Scope == "global" || s.Scope == "project"
		if managed && readOnly {
			t.Errorf("%s/%s says read-only, want a type selector", s.Scope, s.Source)
		}
		if !managed && !readOnly {
			t.Errorf("%s/%s has neither a selector nor a read-only explanation", s.Scope, s.Source)
		}
		if managed {
			sel := typeFieldByID(t, fields, "detail.settype")
			if settings.FieldDesc(sel) == "" {
				t.Error("type selector has no tooltip")
			}
		}
	}

	// An untrusted project copy says why instead of offering the selector.
	untrusted := NewPanel(&typeStubSvc{}, false)
	fields := settings.FieldListRows(settings.FrameList(untrusted.detailFrame(entries[3])))
	found := false
	for _, f := range fields {
		if strings.Contains(settings.FieldDesc(f), "trusted folder") {
			found = true
		}
	}
	if !found {
		t.Error("untrusted project copy has no explanation")
	}

	// The undo action appears only while the session reported an undo.
	p.typeUndo[removalIdentity(entries[2])] = true
	fields = settings.FieldListRows(settings.FrameList(p.detailFrame(entries[2])))
	undo := typeFieldByID(t, fields, "action.undotype")
	if settings.FieldDesc(undo) == "" {
		t.Error("undo action has no tooltip")
	}
}
