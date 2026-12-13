package listpanel

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

// TestFieldListGKeyHeaderOnlyInBounds: a list whose rows are all section
// headers has no row for g to land on. The cursor must stay inside the slice
// rather than running past its end, where every later row lookup faults.
func TestFieldListGKeyHeaderOnlyInBounds(t *testing.T) {
	fl := NewFieldList(func() []*Field {
		return []*Field{
			{ID: "h.a", Title: "Model Slots", Kind: KindHeader},
			{ID: "h.b", Title: "Run Budgets", Kind: KindHeader},
		}
	})
	fl.SetSize(40, 10)
	fl.Refresh()

	fl.Update(kp("g"))
	if fl.cursor < 0 || fl.cursor >= len(fl.rows) {
		t.Fatalf("g left the cursor at %d with %d rows", fl.cursor, len(fl.rows))
	}
	// The surviving frame still renders and still accepts navigation.
	_ = FieldListView(fl)
	fl.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	_ = fl.CursorRow()

	fl.Update(kp("G"))
	if fl.cursor < 0 || fl.cursor >= len(fl.rows) {
		t.Fatalf("G left the cursor at %d with %d rows", fl.cursor, len(fl.rows))
	}
}

// TestFieldListShiftReorderSetsCommitted: a reorder changes the persisted
// order, so it must report itself as a commit. Callers persist on that flag;
// without it the move was applied in memory and never written.
func TestFieldListShiftReorderSetsCommitted(t *testing.T) {
	moved := []string{}
	fl := NewFieldList(func() []*Field {
		return []*Field{{
			ID: "x.a", Title: "A", Kind: KindScalar,
			GetStr: func() string { return "a" }, SetStr: func(string) error { return nil },
			MoveUp:   func() { moved = append(moved, "up") },
			MoveDown: func() { moved = append(moved, "down") },
		}}
	})
	fl.SetSize(40, 10)
	fl.Refresh()

	for _, k := range []tea.KeyPressMsg{{Text: "shift+up"}, {Text: "shift+down"}} {
		before := len(moved)
		fl.Update(k)
		if len(moved) == before {
			t.Fatalf("%q did not run the row's reorder", k.Text)
		}
		if !fl.Committed() {
			t.Fatalf("%q did not mark the reorder committed", k.Text)
		}
	}
}
