package memory

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"marshal/internal/acpwire"
)

// suggestionStub records each suggestion call and returns the scripted results.
type suggestionStub struct {
	list       acpwire.SuggestionsResult
	listErr    error
	approveErr error
	dismissErr error
	undoErr    error
	editErr    error

	approved  []string
	dismissed []string
	undone    []int64
	edited    []string
}

func (s *suggestionStub) source() SuggestionSource {
	return SuggestionSource{
		List: func(ctx context.Context) (acpwire.SuggestionsResult, error) {
			return s.list, s.listErr
		},
		Edit: func(ctx context.Context, id, revision int64, lesson, kind string) (acpwire.SuggestionResult, error) {
			s.edited = append(s.edited, fmt.Sprintf("%d/%d/%s/%s", id, revision, lesson, kind))
			if s.editErr != nil {
				return acpwire.SuggestionResult{}, s.editErr
			}
			return acpwire.SuggestionResult{}, nil
		},
		Approve: func(ctx context.Context, id, revision int64) (acpwire.SuggestionResult, error) {
			s.approved = append(s.approved, fmt.Sprintf("%d/%d", id, revision))
			if s.approveErr != nil {
				return acpwire.SuggestionResult{}, s.approveErr
			}
			return acpwire.SuggestionResult{}, nil
		},
		Dismiss: func(ctx context.Context, id, revision int64) (acpwire.SuggestionResult, error) {
			s.dismissed = append(s.dismissed, fmt.Sprintf("%d/%d", id, revision))
			if s.dismissErr != nil {
				return acpwire.SuggestionResult{}, s.dismissErr
			}
			return acpwire.SuggestionResult{}, nil
		},
		Undo: func(ctx context.Context, id int64) (acpwire.SuggestionResult, error) {
			s.undone = append(s.undone, id)
			if s.undoErr != nil {
				return acpwire.SuggestionResult{}, s.undoErr
			}
			return acpwire.SuggestionResult{}, nil
		},
	}
}

func suggestionEntry(id int64, state, kind, lesson string) acpwire.SuggestionEntry {
	return acpwire.SuggestionEntry{
		ID:              id,
		State:           state,
		Kind:            kind,
		Lesson:          lesson,
		OriginalLesson:  lesson,
		Revision:        1,
		SourceAvailable: true,
	}
}

func keyTab() tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: tea.KeyTab}
}

func keyEnter() tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: tea.KeyEnter}
}

func keyUp() tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: tea.KeyUp}
}

func keyDown() tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: tea.KeyDown}
}

func TestSuggestionLineShowsEveryState(t *testing.T) {
	for _, state := range []string{"pending", "approved", "dismissed", "covered", "undone"} {
		line := SuggestionLine(suggestionEntry(1, state, "fact", "check the package first"), 80)
		if !strings.Contains(line, "check the package first") {
			t.Fatalf("%s line = %q, want the lesson", state, line)
		}
		if !strings.Contains(line, state) {
			t.Fatalf("%s line = %q, want the state", state, line)
		}
		if !strings.Contains(line, "fact") {
			t.Fatalf("%s line = %q, want the kind", state, line)
		}
		if strings.Contains(line, "source unavailable") {
			t.Fatalf("%s line = %q, want no unavailable source", state, line)
		}
	}
	unavailable := suggestionEntry(1, "pending", "fact", "check the package first")
	unavailable.SourceAvailable = false
	line := SuggestionLine(unavailable, 80)
	if !strings.Contains(line, "source unavailable") {
		t.Fatalf("unavailable line = %q, want the unavailable source", line)
	}
}

func TestWithSuggestionsSwitchesModeOnTab(t *testing.T) {
	t.Run("nil source", func(t *testing.T) {
		p := newPanel(listed(1, "fact", "Uses SQLite", time.Unix(100, 0)))
		p.Update(keyTab())
		v := p.View(80, 12)
		if !strings.Contains(v, "Suggestions") || !strings.Contains(v, "unavailable") {
			t.Fatalf("nil source view = %q, want the unavailable line", v)
		}
		p.Update(keyTab())
		v = p.View(80, 12)
		if !strings.Contains(v, "Uses SQLite") {
			t.Fatalf("memory view after tab back = %q, want the memory list", v)
		}
		cmd := p.Update(keyEnter())
		if cmd == nil {
			t.Fatal("enter on the memory list must still emit ShowMsg")
		}
		if _, ok := cmd().(ShowMsg); !ok {
			t.Fatalf("cmd() = %T, want ShowMsg", cmd())
		}
	})
	t.Run("stub source", func(t *testing.T) {
		stub := &suggestionStub{list: acpwire.SuggestionsResult{
			Pending:  []acpwire.SuggestionEntry{suggestionEntry(1, "pending", "fact", "check the package first")},
			Resolved: []acpwire.SuggestionEntry{suggestionEntry(2, "dismissed", "fact", "run the tests twice")},
		}}
		p := newPanel(listed(1, "fact", "Uses SQLite", time.Unix(100, 0))).WithSuggestions(stub.source())
		p.Update(keyTab())
		v := p.View(80, 12)
		if !strings.Contains(v, "Pending (1)") || !strings.Contains(v, "Resolved (1)") {
			t.Fatalf("view = %q, want both group headings", v)
		}
		if !strings.Contains(v, "check the package first") || !strings.Contains(v, "run the tests twice") {
			t.Fatalf("view = %q, want both lessons", v)
		}
	})
}

func TestSuggestionsModeApprovesDismissesAndUndoes(t *testing.T) {
	stub := &suggestionStub{list: acpwire.SuggestionsResult{
		Pending:  []acpwire.SuggestionEntry{suggestionEntry(1, "pending", "fact", "check the package first")},
		Resolved: []acpwire.SuggestionEntry{suggestionEntry(2, "approved", "fact", "run the tests twice")},
	}}
	p := newPanel().WithSuggestions(stub.source())
	p.Update(keyTab())

	cmd := p.Update(keyEnter())
	if cmd == nil {
		t.Fatal("enter on a pending row must emit SuggestionActionMsg")
	}
	msg, ok := cmd().(SuggestionActionMsg)
	if !ok || msg.Action != "approve" || msg.Err != nil {
		t.Fatalf("approve msg = %+v, want an approve receipt", msg)
	}
	if len(stub.approved) != 1 || stub.approved[0] != "1/1" {
		t.Fatalf("approved = %v, want 1/1", stub.approved)
	}

	p.Update(keyDown())
	cmd = p.Update(keyRune('u'))
	if cmd == nil {
		t.Fatal("u on an approved row must emit SuggestionActionMsg")
	}
	msg, ok = cmd().(SuggestionActionMsg)
	if !ok || msg.Action != "undo" || msg.Err != nil {
		t.Fatalf("undo msg = %+v, want an undo receipt", msg)
	}
	if len(stub.undone) != 1 || stub.undone[0] != 2 {
		t.Fatalf("undone = %v, want [2]", stub.undone)
	}

	p.Update(keyUp())
	if cmd := p.Update(keyCtrlD()); cmd != nil {
		t.Fatal("first ctrl+d must only arm the confirm")
	}
	cmd = p.Update(keyCtrlD())
	if cmd == nil {
		t.Fatal("second ctrl+d must emit SuggestionActionMsg")
	}
	msg, ok = cmd().(SuggestionActionMsg)
	if !ok || msg.Action != "dismiss" || msg.Err != nil {
		t.Fatalf("dismiss msg = %+v, want a dismiss receipt", msg)
	}
	if len(stub.dismissed) != 1 || stub.dismissed[0] != "1/1" {
		t.Fatalf("dismissed = %v, want 1/1", stub.dismissed)
	}
}

func TestSuggestionsModeRefusesApprovalForAnUnavailableSource(t *testing.T) {
	entry := suggestionEntry(1, "pending", "fact", "check the package first")
	entry.SourceAvailable = false
	stub := &suggestionStub{list: acpwire.SuggestionsResult{Pending: []acpwire.SuggestionEntry{entry}}}
	p := newPanel().WithSuggestions(stub.source())
	p.Update(keyTab())

	if cmd := p.Update(keyEnter()); cmd != nil {
		t.Fatalf("enter on an unavailable row returned %T, want nil", cmd())
	}
	if len(stub.approved) != 0 {
		t.Fatalf("the approve stub was called: %v", stub.approved)
	}
	v := p.View(80, 12)
	if !strings.Contains(v, "source unavailable") {
		t.Fatalf("view = %q, want the unavailable evidence footer", v)
	}
	p.Update(keyCtrlD())
	cmd := p.Update(keyCtrlD())
	if cmd == nil {
		t.Fatal("dismiss must still work for an unavailable source")
	}
	if len(stub.dismissed) != 1 || stub.dismissed[0] != "1/1" {
		t.Fatalf("dismissed = %v, want 1/1", stub.dismissed)
	}
}

func TestSuggestionsModeEditUsesTheFilterAndKeepsTheOriginal(t *testing.T) {
	entry := suggestionEntry(3, "pending", "fact", "original wording")
	stub := &suggestionStub{list: acpwire.SuggestionsResult{Pending: []acpwire.SuggestionEntry{entry}}}
	p := newPanel().WithSuggestions(stub.source())
	p.Update(keyTab())

	p.Update(keyRune('e'))
	if got := p.FilterValue(); got != "original wording" {
		t.Fatalf("filter value = %q, want the entry's current lesson", got)
	}
	p.filter.SetValue("edited wording")
	p.Update(keyRune('k')) // fact -> architecture
	cmd := p.Update(keyEnter())
	if cmd == nil {
		t.Fatal("enter while editing must emit SuggestionActionMsg")
	}
	msg, ok := cmd().(SuggestionActionMsg)
	if !ok || msg.Action != "edit" || msg.Err != nil {
		t.Fatalf("edit msg = %+v, want an edit receipt", msg)
	}
	if len(stub.edited) != 1 || stub.edited[0] != "3/1/edited wording/architecture" {
		t.Fatalf("edited = %v, want 3/1/edited wording/architecture", stub.edited)
	}
	if len(p.suggPending) != 1 || p.suggPending[0].OriginalLesson != "original wording" {
		t.Fatalf("original lesson changed: %+v", p.suggPending)
	}
}

func TestSuggestionsModeFailureLeavesTheListShown(t *testing.T) {
	boom := errors.New("ledger down")
	stub := &suggestionStub{
		list:       acpwire.SuggestionsResult{Pending: []acpwire.SuggestionEntry{suggestionEntry(1, "pending", "fact", "check the package first")}},
		approveErr: boom,
	}
	p := newPanel().WithSuggestions(stub.source())
	p.Update(keyTab())

	cmd := p.Update(keyEnter())
	if cmd == nil {
		t.Fatal("a failed approve must still emit SuggestionActionMsg")
	}
	msg, ok := cmd().(SuggestionActionMsg)
	if !ok || msg.Err != boom {
		t.Fatalf("approve msg = %+v, want the failure", msg)
	}
	v := p.View(80, 12)
	if !strings.Contains(v, "check the package first") {
		t.Fatalf("view = %q, want the shown row kept", v)
	}
	if !strings.Contains(v, "ledger down") {
		t.Fatalf("view = %q, want the failure footer", v)
	}
}
