package bridge

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// These tests are the catch-up read (factory-manager design D9): what changed
// since a cursor, which the conversation keeps with its task so "what happened
// while I was away?" needs no re-reading. The two claims that matter are that
// the per-item sequence is a property of the journal rather than of this
// process, and that a cursor answers only what is new — never a re-run of the
// journal a reader has already seen.

// changesOf answers one changes call's item list.
func changesOf(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	raw, err := json.Marshal(out["changes"])
	if err != nil {
		t.Fatal(err)
	}
	var changes []map[string]any
	if err := json.Unmarshal(raw, &changes); err != nil {
		t.Fatal(err)
	}
	return changes
}

// cursorOf is the cursor one changes answer carries.
func cursorOf(t *testing.T, out map[string]any) string {
	t.Helper()
	cursor, _ := out["cursor"].(string)
	if cursor == "" {
		t.Fatalf("a changes answer carries no cursor: %v", out)
	}
	return cursor
}

// TestItemSeqSurvivesReplay pins decision 1's first half: the per-item sequence
// is derived from the journal, so a restarted bridge answers the same changes a
// cursor from before the restart expects.
func TestItemSeqSurvivesReplay(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	first, err := store.Create(factoryReq(), now)
	if err != nil {
		t.Fatal(err)
	}
	second := factoryReq()
	second.RequestID = "create-2"
	secondItem, err := store.Create(second, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	// The first item moves after the second was created, so the journal's order
	// and the items' own ids disagree about what is newest.
	if _, err := store.Update(first.ID, "touch", 1, json.RawMessage(`{"touch":true}`), func(i *FactoryItem) error {
		i.Title = "moved later"
		return nil
	}, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	store.Close()

	replayed, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer replayed.Close()

	// Sequence order is the journal's, so the item created second is reported
	// first: its last write is seq 2 and the first item's is seq 3.
	items, seq, at := replayed.ChangedSince(0)
	if len(items) != 2 {
		t.Fatalf("replay reports %d changed items, want 2", len(items))
	}
	if items[0].ID != secondItem.ID || items[1].ID != first.ID {
		t.Fatalf("replay order = [%s %s], want the journal's [%s %s]",
			items[0].ID, items[1].ID, secondItem.ID, first.ID)
	}
	if seq != 3 {
		t.Fatalf("current sequence after replay = %d, want 3", seq)
	}
	if !at.Equal(now.Add(2 * time.Minute)) {
		t.Fatalf("cursor time = %s, want the last record's %s", at, now.Add(2*time.Minute))
	}

	// A cursor at the second record reports only the item that moved after it.
	items, _, _ = replayed.ChangedSince(2)
	if len(items) != 1 || items[0].ID != first.ID {
		t.Fatalf("changed since seq 2 = %+v, want only the item that moved after it", items)
	}
}

// TestChangesFirstCallEstablishesACursor is decision 3's no-cursor case: a first
// call answers no changes and a cursor, so the point to read from is the one the
// conversation starts at rather than the whole journal.
func TestChangesFirstCallEstablishesACursor(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	f.seedItem(t, "changes-first", nil)

	out := factoryToolOK(t, f.srv, f.token, factoryToolChanges, map[string]any{"projectId": f.projectID})
	if changes := changesOf(t, out); len(changes) != 0 {
		t.Fatalf("a first call answered %d changes, want none: %v", len(changes), changes)
	}
	cursor := cursorOf(t, out)
	seq, _, err := factoryCursorDecode(cursor)
	if err != nil {
		t.Fatalf("the answer's cursor does not decode: %v", err)
	}
	if seq != f.store.seq {
		t.Fatalf("first cursor names seq %d, want the journal's %d", seq, f.store.seq)
	}
}

// TestChangesSinceACursor is the ordinary case: an item that moved after the
// cursor is reported with what it is now, and one that did not is left out.
func TestChangesSinceACursor(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	moved := f.seedItem(t, "changes-moved", nil)
	f.seedItem(t, "changes-still", nil)

	first := factoryToolOK(t, f.srv, f.token, factoryToolChanges, map[string]any{"projectId": f.projectID})
	cursor := cursorOf(t, first)

	if _, err := f.store.Update(moved.ID, "changes-moved-2", moved.Version,
		json.RawMessage(`{"retry":true}`), func(dst *FactoryItem) error {
			dst.State = "needs_input"
			dst.History = append(dst.History, FactoryEvent{
				At: time.Now().UTC().Add(time.Second), Kind: "retry", Message: "retried",
			})
			return nil
		}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}

	out := factoryToolOK(t, f.srv, f.token, factoryToolChanges, map[string]any{
		"projectId": f.projectID, "cursor": cursor,
	})
	changes := changesOf(t, out)
	if len(changes) != 1 {
		t.Fatalf("one item moved and %d changes were reported: %v", len(changes), changes)
	}
	change := changes[0]
	if change["itemId"] != moved.ID {
		t.Fatalf("change names %v, want %s", change["itemId"], moved.ID)
	}
	if change["state"] != "needs_input" {
		t.Fatalf("change state = %v, want the item's state now", change["state"])
	}
	if link, _ := change["link"].(string); !strings.Contains(link, moved.ID) {
		t.Fatalf("change link = %q, want one that opens the item", link)
	}
	next := cursorOf(t, out)
	if next == cursor {
		t.Fatal("the answer's cursor did not advance")
	}
}

// TestChangesCarryOnlyNewerHistory pins decision 3's third bullet: the entries a
// change carries are the ones the cursor had not seen, so a catch-up does not
// replay history the reader has already read.
func TestChangesCarryOnlyNewerHistory(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	old := time.Now().UTC().Add(-time.Hour)
	item := f.seedItem(t, "changes-history", func(dst *FactoryItem) error {
		dst.History = append(dst.History, FactoryEvent{At: old, Kind: "old", Message: "long before the cursor"})
		return nil
	})

	cursor := cursorOf(t, factoryToolOK(t, f.srv, f.token, factoryToolChanges, map[string]any{"projectId": f.projectID}))

	fresh := time.Now().UTC().Add(time.Second)
	if _, err := f.store.Update(item.ID, "changes-history-2", item.Version,
		json.RawMessage(`{"touch":true}`), func(dst *FactoryItem) error {
			dst.History = append(dst.History, FactoryEvent{At: fresh, Kind: "fresh", Message: "after the cursor"})
			return nil
		}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}

	out := factoryToolOK(t, f.srv, f.token, factoryToolChanges, map[string]any{
		"projectId": f.projectID, "cursor": cursor,
	})
	changes := changesOf(t, out)
	if len(changes) != 1 {
		t.Fatalf("changes = %v, want the one item that moved", changes)
	}
	entries, _ := changes[0]["entries"].([]any)
	if len(entries) != 1 {
		t.Fatalf("change carries %d entries, want only the one the cursor had not seen: %v", len(entries), entries)
	}
	entry, _ := entries[0].(map[string]any)
	if entry["kind"] != "fresh" {
		t.Fatalf("entry kind = %v, want the entry written after the cursor", entry["kind"])
	}
}

// TestChangesOtherProjectIsLeftOut is the scope claim: a changes answer is one
// project's, exactly as factory_status's list is, so another project's work
// never appears in it.
func TestChangesOtherProjectIsLeftOut(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	mine := f.seedItem(t, "changes-mine", nil)

	// The cursor is taken before anything moves, so both items below are new to
	// it and only the project's own one may be reported.
	cursor := cursorOf(t, factoryToolOK(t, f.srv, f.token, factoryToolChanges, map[string]any{"projectId": f.projectID}))

	if _, err := f.store.Update(mine.ID, "changes-mine-2", mine.Version,
		json.RawMessage(`{"touch":true}`), func(dst *FactoryItem) error {
			dst.Title = "this project's work"
			return nil
		}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	other := factoryReq()
	other.RequestID = "changes-other"
	other.Title = "another project's work"
	other.Config.ProjectRoot = t.TempDir()
	theirs, err := f.store.Create(other, time.Now().UTC())
	if err != nil {
		t.Fatalf("create another project's item: %v", err)
	}

	out := factoryToolOK(t, f.srv, f.token, factoryToolChanges, map[string]any{
		"projectId": f.projectID, "cursor": cursor,
	})
	changes := changesOf(t, out)
	if len(changes) != 1 || changes[0]["itemId"] != mine.ID {
		t.Fatalf("changes = %v, want only this project's %s and never %s", changes, mine.ID, theirs.ID)
	}
}

// TestCursorIsOpaqueAndRoundTrips pins decision 2: the cursor is opaque base64 of
// a sequence and a time, so a client cannot read a meaning into it, one this
// bridge did not write is refused, and one it did write round-trips.
func TestCursorIsOpaqueAndRoundTrips(t *testing.T) {
	at := time.Date(2026, 12, 12, 9, 30, 0, 0, time.UTC)
	cursor := factoryCursorEncode(42, at)
	if cursor == "" {
		t.Fatal("a cursor over a sequence was not encoded")
	}
	if cursor == "42" || strings.Contains(cursor, `"seq"`) {
		t.Fatalf("the cursor reads as its own fields: %q", cursor)
	}
	seq, got, err := factoryCursorDecode(cursor)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if seq != 42 || !got.Equal(at) {
		t.Fatalf("round trip = (%d, %s), want (42, %s)", seq, got, at)
	}

	// No cursor is the first call, not an error.
	if seq, _, err := factoryCursorDecode(""); err != nil || seq != 0 {
		t.Fatalf("empty cursor = (%d, %v), want the first call's zero and no error", seq, err)
	}
	// A cursor this bridge did not write is refused rather than read as a miss.
	// A cursor naming no sequence is one of them: every real journal is past
	// sequence zero by the time it has anything to report.
	zero := base64.RawURLEncoding.EncodeToString([]byte(`{"seq":0,"at":"2026-12-12T09:30:00Z"}`))
	for _, bad := range []string{"not-a-cursor", "NDI=", zero} {
		if _, _, err := factoryCursorDecode(bad); err == nil {
			t.Fatalf("cursor %q was accepted", bad)
		}
	}

	// The tool reports a refused cursor as an invalid request, not as an empty
	// catch-up: a caller that sent one meant to resume from it.
	f := newMCPFactoryToolFixture(t, fullGrant())
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolChanges, map[string]any{
		"projectId": f.projectID, "cursor": "not-a-cursor",
	}); code != factoryCodeInvalidInput {
		t.Fatalf("a bad cursor answered %q, want %q", code, factoryCodeInvalidInput)
	}
}
