package db

import (
	"errors"
	"testing"
	"time"
)

// draftDB opens and migrates a fresh in-memory database with two sessions
// for draft tests.
func draftDB(t *testing.T) *DB {
	t.Helper()
	d, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return d
}

func draftSession(t *testing.T, d *DB, sid string) {
	t.Helper()
	pid, err := d.GetOrCreateProject("/tmp/proj-"+sid, "proj-"+sid)
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	t0 := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	if err := d.CreateSession(sid, pid, sid, t0); err != nil {
		t.Fatalf("CreateSession %s: %v", sid, err)
	}
}

func TestListSkillDraftsOldestFirstAndSessionScoped(t *testing.T) {
	d := draftDB(t)
	draftSession(t, d, "s1")
	draftSession(t, d, "s2")

	first, err := d.SaveSkillDraft("s1", "pending", `{"n":1}`)
	if err != nil {
		t.Fatalf("SaveSkillDraft first: %v", err)
	}
	if first.Revision != 1 {
		t.Fatalf("first revision = %d, want 1", first.Revision)
	}
	second, err := d.SaveSkillDraft("s1", "pending", `{"n":2}`)
	if err != nil {
		t.Fatalf("SaveSkillDraft second: %v", err)
	}
	if _, err := d.SaveSkillDraft("s2", "pending", `{"n":"other"}`); err != nil {
		t.Fatalf("SaveSkillDraft other session: %v", err)
	}

	list, err := d.ListSkillDrafts("s1")
	if err != nil {
		t.Fatalf("ListSkillDrafts: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("len(ListSkillDrafts(s1)) = %d, want 2", len(list))
	}
	if list[0].ID != first.ID || list[1].ID != second.ID {
		t.Fatalf("draft order = [%d %d], want [%d %d] oldest first", list[0].ID, list[1].ID, first.ID, second.ID)
	}
	for _, row := range list {
		if row.SessionID != "s1" {
			t.Fatalf("row for %s leaked into s1's listing", row.SessionID)
		}
	}
}

func TestUpdateSkillDraftChecksTheRevision(t *testing.T) {
	d := draftDB(t)
	draftSession(t, d, "s1")
	saved, err := d.SaveSkillDraft("s1", "pending", `{"n":1}`)
	if err != nil {
		t.Fatalf("SaveSkillDraft: %v", err)
	}

	updated, err := d.UpdateSkillDraft(saved.ID, 1, "applied", `{"n":"edited"}`)
	if err != nil {
		t.Fatalf("UpdateSkillDraft: %v", err)
	}
	if updated.Revision != 2 || updated.Status != "applied" || updated.Body != `{"n":"edited"}` {
		t.Fatalf("updated row = %+v, want revision 2 applied with the edited body", updated)
	}

	// A stale revision is refused and changes nothing.
	if _, err := d.UpdateSkillDraft(saved.ID, 1, "dismissed", `{"n":"stale"}`); !errors.Is(err, ErrStaleRevision) {
		t.Fatalf("UpdateSkillDraft with a stale revision = %v, want ErrStaleRevision", err)
	}
	list, err := d.ListSkillDrafts("s1")
	if err != nil {
		t.Fatalf("ListSkillDrafts: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("len = %d, want 1", len(list))
	}
	if list[0].Revision != 2 || list[0].Status != "applied" || list[0].Body != `{"n":"edited"}` {
		t.Fatalf("stale update changed the stored row: %+v", list[0])
	}
}
