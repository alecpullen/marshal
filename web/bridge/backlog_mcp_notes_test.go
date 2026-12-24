package bridge

import (
	"testing"
)

// backlogToolTitles reads the titles a factory_backlog_list result answered.
func backlogToolTitles(t *testing.T, value map[string]any) []string {
	t.Helper()
	raw, ok := value["entries"].([]any)
	if !ok {
		t.Fatalf("the result carries no entries: %v", value)
	}
	out := make([]string, 0, len(raw))
	for _, each := range raw {
		entry, ok := each.(map[string]any)
		if !ok {
			t.Fatalf("an entry is not an object: %v", each)
		}
		title, _ := entry["title"].(string)
		out = append(out, title)
	}
	return out
}

// backlogToolNotes reads the open review note count a result carries.
func backlogToolNotes(t *testing.T, value map[string]any) float64 {
	t.Helper()
	n, ok := value["notes"].(float64)
	if !ok {
		t.Fatalf("the result carries no notes count: %v", value)
	}
	return n
}

func TestBacklogToolListsWrittenEntries(t *testing.T) {
	f := newMCPFactoryToolFixture(t, backlogGrant())
	factoryToolOK(t, f.srv, f.token, factoryToolBacklogAdd, backlogAddBody(f.projectID, "tool-written-1", "Ship it"))
	if _, err := f.fleet.backlogStore().Create(BacklogEntryCreate{
		RequestID: "tool-note-1", ProjectRoot: f.root, Title: "A review note",
		Notes: backlogNoteBody("", "web/bridge/x.go:1", "nit"),
	}, BacklogSource{Kind: backlogSourceFactory}); err != nil {
		t.Fatalf("add note: %v", err)
	}

	// The default list is the backlog someone wrote; the open review notes are
	// counted so a caller knows they exist.
	listed := factoryToolOK(t, f.srv, f.token, factoryToolBacklogList, map[string]any{"projectId": f.projectID})
	backlogTestWantTitles(t, backlogToolTitles(t, listed), []string{"Ship it"})
	if got := backlogToolNotes(t, listed); got != 1 {
		t.Fatalf("notes count = %v, want 1 open review note", got)
	}

	// An explicit kind=written is the same list.
	asked := factoryToolOK(t, f.srv, f.token, factoryToolBacklogList, map[string]any{"projectId": f.projectID, "kind": "written"})
	backlogTestWantTitles(t, backlogToolTitles(t, asked), []string{"Ship it"})

	// A kind outside written and notes is refused as invalid input.
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolBacklogList, map[string]any{
		"projectId": f.projectID, "kind": "everything",
	}); code != factoryCodeInvalidInput {
		t.Fatalf("unknown kind = %q, want %q", code, factoryCodeInvalidInput)
	}
}

func TestBacklogToolListsNotesWhenAsked(t *testing.T) {
	f := newMCPFactoryToolFixture(t, backlogGrant())
	factoryToolOK(t, f.srv, f.token, factoryToolBacklogAdd, backlogAddBody(f.projectID, "tool-written-1", "Ship it"))
	note, err := f.fleet.backlogStore().Create(BacklogEntryCreate{
		RequestID: "tool-note-1", ProjectRoot: f.root, Title: "A review note",
		Notes: backlogNoteBody("", "web/bridge/x.go:1", "nit"),
	}, BacklogSource{Kind: backlogSourceFactory})
	if err != nil {
		t.Fatalf("add note: %v", err)
	}

	listed := factoryToolOK(t, f.srv, f.token, factoryToolBacklogList, map[string]any{
		"projectId": f.projectID, "kind": "notes",
	})
	backlogTestWantTitles(t, backlogToolTitles(t, listed), []string{note.Title})
	if got := backlogToolNotes(t, listed); got != 1 {
		t.Fatalf("notes count = %v, want 1 open review note", got)
	}

	// A dropped note still lists under kind=notes, but no longer counts as open.
	if _, err := f.fleet.backlogStore().Update(note.ID, BacklogEntryUpdate{
		RequestID: "tool-note-drop", ExpectedVersion: note.Version, State: backlogDropped,
	}); err != nil {
		t.Fatalf("drop the note: %v", err)
	}
	after := factoryToolOK(t, f.srv, f.token, factoryToolBacklogList, map[string]any{
		"projectId": f.projectID, "kind": "notes",
	})
	backlogTestWantTitles(t, backlogToolTitles(t, after), []string{note.Title})
	if got := backlogToolNotes(t, after); got != 0 {
		t.Fatalf("notes count after the drop = %v, want 0 open review notes", got)
	}
}
