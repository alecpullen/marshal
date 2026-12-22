package bridge

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// compactItemsJSON is the store's items as sorted JSON, so two stores' states
// can be compared without depending on map order or on offsets.
func compactItemsJSON(t *testing.T, s *FactoryStore) []byte {
	t.Helper()
	all := s.List()
	parts := make([][]byte, 0, len(all))
	for _, item := range all {
		b, e := json.Marshal(item)
		if e != nil {
			t.Fatal(e)
		}
		parts = append(parts, b)
	}
	sort.Slice(parts, func(a, b int) bool { return bytes.Compare(parts[a], parts[b]) < 0 })
	return bytes.Join(parts, []byte("\n"))
}

// compactJournalPayloads decodes every record of the journal the store opens.
func compactJournalPayloads(t *testing.T, dir string) []factoryPayload {
	t.Helper()
	raw, e := os.ReadFile(filepath.Join(dir, "journal.jsonl"))
	if e != nil {
		t.Fatal(e)
	}
	var out []factoryPayload
	for _, line := range bytes.Split(bytes.TrimSuffix(raw, []byte("\n")), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var r factoryRecord
		if e := json.Unmarshal(line, &r); e != nil {
			t.Fatalf("record: %v", e)
		}
		var p factoryPayload
		if e := json.Unmarshal(r.Payload, &p); e != nil {
			t.Fatalf("payload: %v", e)
		}
		out = append(out, p)
	}
	return out
}

// compactWrite replaces the journal with exactly the records given.
func compactWrite(t *testing.T, dir string, records ...factoryPayload) {
	t.Helper()
	var buf []byte
	for _, p := range records {
		line, e := factoryEncodeRecord(p)
		if e != nil {
			t.Fatal(e)
		}
		buf = append(buf, line...)
	}
	if e := os.WriteFile(filepath.Join(dir, "journal.jsonl"), buf, 0600); e != nil {
		t.Fatal(e)
	}
}

// compactAppend adds one record to the journal.
func compactAppend(t *testing.T, dir string, p factoryPayload) {
	t.Helper()
	line, e := factoryEncodeRecord(p)
	if e != nil {
		t.Fatal(e)
	}
	f, e := os.OpenFile(filepath.Join(dir, "journal.jsonl"), os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := f.Write(line); e != nil {
		t.Fatal(e)
	}
	if e := f.Close(); e != nil {
		t.Fatal(e)
	}
}

// compactKept lists the previous journals a compaction has kept.
func compactKept(t *testing.T, dir string) []string {
	t.Helper()
	entries, e := os.ReadDir(dir)
	if e != nil {
		t.Fatal(e)
	}
	var kept []string
	for _, entry := range entries {
		name := entry.Name()
		if name == "journal.jsonl" || !strings.HasPrefix(name, "journal.") || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		kept = append(kept, name)
	}
	sort.Strings(kept)
	return kept
}

// compactGrow writes versions updates to one item, each a new request.
func compactGrow(t *testing.T, s *FactoryStore, prefix, id string, versions int, now time.Time) FactoryItem {
	t.Helper()
	cur, e := s.Get(id)
	if e != nil {
		t.Fatal(e)
	}
	for n := 0; n < versions; n++ {
		step := cur.Version
		cur, e = s.Update(id, prefix+"-"+strconv.FormatUint(step, 10), cur.Version,
			json.RawMessage(`{"step":`+strconv.FormatUint(step, 10)+`}`),
			func(i *FactoryItem) error {
				i.Title = "grown " + strconv.FormatUint(step, 10)
				return nil
			}, now)
		if e != nil {
			t.Fatalf("update %d: %v", step, e)
		}
	}
	return cur
}

// compactFixture opens a journal with one item grown to a handful of versions.
func compactFixture(t *testing.T) (dir string, item FactoryItem, now time.Time) {
	t.Helper()
	dir = t.TempDir()
	now = time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	s, e := OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	item, e = s.Create(factoryReqNamed("create", "one"), now)
	if e != nil {
		t.Fatal(e)
	}
	item = compactGrow(t, s, "grow", item.ID, 4, now)
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	return dir, item, now
}

// TestCompactedJournalReplaysToTheSameItems is the format's whole promise: the
// rewritten journal describes exactly the items and requests the old one did.
func TestCompactedJournalReplaysToTheSameItems(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	s, e := OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	a, e := s.Create(factoryReqNamed("create-a", "a"), now)
	if e != nil {
		t.Fatal(e)
	}
	b, e := s.Create(factoryReqNamed("create-b", "b"), now)
	if e != nil {
		t.Fatal(e)
	}
	a = compactGrow(t, s, "a", a.ID, 3, now)
	b, e = s.Update(b.ID, "b-1", 1, json.RawMessage(`{"kind":"note"}`), func(i *FactoryItem) error {
		i.Title = "b moved"
		return nil
	}, now)
	if e != nil {
		t.Fatal(e)
	}
	beforeItems := compactItemsJSON(t, s)
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}

	t.Setenv("MARSHAL_FACTORY_COMPACT", "always")
	s, e = OpenFactoryStore(dir)
	if e != nil {
		t.Fatalf("reopening with compaction: %v", e)
	}
	// The journal is a format 2 preamble: one base, then snapshots, then the
	// index, and no ordinary record yet.
	records := compactJournalPayloads(t, dir)
	if len(records) < 4 || records[0].Format != factoryFormatCompacted || records[0].Kind != factoryKindBase || records[0].Base == nil {
		t.Fatalf("the journal does not start with a base: %+v", records[0])
	}
	snapshots, indexes := 0, 0
	for n, p := range records {
		if p.Format != factoryFormatCompacted {
			t.Fatalf("record %d is format %d after compaction", n, p.Format)
		}
		switch p.Kind {
		case factoryKindSnapshot:
			snapshots++
		case factoryKindIndex:
			indexes++
		}
	}
	if snapshots != 2 || indexes == 0 {
		t.Fatalf("the compacted journal holds %d snapshots and %d index records, want 2 and at least 1", snapshots, indexes)
	}
	if got := compactItemsJSON(t, s); !bytes.Equal(beforeItems, got) {
		t.Fatalf("compaction changed the items:\nbefore %s\nafter  %s", beforeItems, got)
	}
	// Request identities survive: both a request whose record is gone and the
	// item it named are still answered.
	if got, ok := s.ItemForRequest("a-1"); !ok || got.ID != a.ID {
		t.Fatalf("ItemForRequest(a-1) = %+v, %v", got, ok)
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}

	// Reopening reads the compacted file alone: the kept journal is not read.
	s, e = OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if got := compactItemsJSON(t, s); !bytes.Equal(beforeItems, got) {
		t.Fatalf("replaying the compacted journal changed the items:\nbefore %s\nafter  %s", beforeItems, got)
	}
}

// TestSnapshotAfterAnOrdinaryRecordIsCorrupt checks that a format 2 record is
// only legal in the preamble: once an ordinary record has been read, a
// snapshot is corruption rather than a late item.
func TestSnapshotAfterAnOrdinaryRecordIsCorrupt(t *testing.T) {
	dir, item, _ := compactFixture(t)
	compactAppend(t, dir, factoryPayload{
		Format: factoryFormatCompacted, Kind: factoryKindSnapshot,
		ItemID: item.ID, Item: item,
	})
	if _, e := OpenFactoryStore(dir); !errors.Is(e, ErrFactoryCorrupt) {
		t.Fatalf("a snapshot after an ordinary record opened: %v", e)
	}
}

// TestOrdinaryRecordAfterASnapshotMustBeTheNextVersion checks that the journal's
// version rule holds across a snapshot: the first ordinary record for an item
// must be its next version.
func TestOrdinaryRecordAfterASnapshotMustBeTheNextVersion(t *testing.T) {
	dir, item, now := compactFixture(t)
	snapshot := item
	snapshot.Version = 5
	next := item
	next.Version = 7
	base := factoryPayload{
		Format: factoryFormatCompacted, Kind: factoryKindBase,
		Base: &factoryCompactBase{WrittenAt: now},
	}
	snap := factoryPayload{Format: factoryFormatCompacted, Kind: factoryKindSnapshot, ItemID: item.ID, Item: snapshot}
	ordinary := factoryPayload{Format: factoryFormatOrdinary, Sequence: 1, RequestID: "after", ItemID: item.ID, CommandHash: "hash", Item: next}
	compactWrite(t, dir, base, snap, ordinary)
	if _, e := OpenFactoryStore(dir); !errors.Is(e, ErrFactoryCorrupt) {
		t.Fatalf("a record at version 7 after a version 5 snapshot opened: %v", e)
	}
	// The version one above the snapshot's is the one the rule allows.
	next.Version = 6
	ordinary.Item = next
	compactWrite(t, dir, base, snap, ordinary)
	s, e := OpenFactoryStore(dir)
	if e != nil {
		t.Fatalf("a record at version 6 after a version 5 snapshot: %v", e)
	}
	defer s.Close()
	if got, e := s.Get(item.ID); e != nil || got.Version != 6 {
		t.Fatalf("the item after the ordinary record: %v %d", e, got.Version)
	}
}

// TestIndexedRequestIDCannotBeReused checks that the journal's one-request-one-
// record rule survives compacting an index entry: a later ordinary record may
// not take a request id the index already names.
func TestIndexedRequestIDCannotBeReused(t *testing.T) {
	dir, item, now := compactFixture(t)
	snapshot := item
	snapshot.Version = 1
	next := item
	next.Version = 2
	base := factoryPayload{
		Format: factoryFormatCompacted, Kind: factoryKindBase,
		Base: &factoryCompactBase{WrittenAt: now},
	}
	snap := factoryPayload{Format: factoryFormatCompacted, Kind: factoryKindSnapshot, ItemID: item.ID, Item: snapshot}
	index := factoryPayload{
		Format: factoryFormatCompacted, Kind: factoryKindIndex,
		Index: []factoryIndexEntry{{RequestID: "reused", ItemID: item.ID, CommandHash: "hash", Version: 1}},
	}
	ordinary := factoryPayload{Format: factoryFormatOrdinary, Sequence: 1, RequestID: "reused", ItemID: item.ID, CommandHash: "other", Item: next}
	compactWrite(t, dir, base, snap, index, ordinary)
	if _, e := OpenFactoryStore(dir); !errors.Is(e, ErrFactoryCorrupt) {
		t.Fatalf("an indexed request id was reused: %v", e)
	}
}

// TestFormat2RecordWithABadChecksumIsCorrupt checks that every format 2 record
// is checksummed like an ordinary one.
func TestFormat2RecordWithABadChecksumIsCorrupt(t *testing.T) {
	dir := t.TempDir()
	base := factoryPayload{
		Format: factoryFormatCompacted, Kind: factoryKindBase,
		Base: &factoryCompactBase{WrittenAt: time.Now().UTC()},
	}
	line, e := factoryEncodeRecord(base)
	if e != nil {
		t.Fatal(e)
	}
	var rec factoryRecord
	if e := json.Unmarshal(line[:len(line)-1], &rec); e != nil {
		t.Fatal(e)
	}
	rec.Checksum = strings.Repeat("0", 64)
	damaged, e := json.Marshal(rec)
	if e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(dir, "journal.jsonl"), append(damaged, '\n'), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := OpenFactoryStore(dir); !errors.Is(e, ErrFactoryCorrupt) {
		t.Fatalf("a format 2 record with a bad checksum opened: %v", e)
	}
}

// TestJournalOverTheThresholdIsCompactedAtOpen checks the trigger: a journal
// well past its live records is rewritten at open. The floor is lowered because
// a test cannot write the 64 MiB the shipped threshold needs.
func TestJournalOverTheThresholdIsCompactedAtOpen(t *testing.T) {
	// Patches keep each record small, so the fixture that tests the size
	// trigger writes whole records (design D6).
	t.Setenv("MARSHAL_FACTORY_PATCH", "never")
	dir, _, _ := compactFixture(t)
	// The fixture's five records of one item are many times its last record.
	before, e := os.Stat(filepath.Join(dir, "journal.jsonl"))
	if e != nil {
		t.Fatal(e)
	}
	s, e := openFactoryStore(dir, factoryStoreOptions{compactFloor: 1 << 10})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	records := compactJournalPayloads(t, dir)
	if len(records) == 0 || records[0].Kind != factoryKindBase {
		t.Fatalf("the journal was not compacted: first record %+v", records[0])
	}
	after, e := os.Stat(filepath.Join(dir, "journal.jsonl"))
	if e != nil {
		t.Fatal(e)
	}
	if after.Size() >= before.Size() {
		t.Fatalf("compaction left the journal %d bytes, from %d", after.Size(), before.Size())
	}
}

// TestCompactNeededThreshold pins the shipped threshold without writing 64 MiB:
// over 64 MiB and over four times the live records.
func TestCompactNeededThreshold(t *testing.T) {
	const mib = int64(1 << 20)
	if factoryCompactNeeded(64*mib, 1) {
		t.Fatal("a journal at the floor was compacted")
	}
	if !factoryCompactNeeded(64*mib+1, 16*mib) {
		t.Fatal("a journal over the floor and over four times its live records was not compacted")
	}
	if factoryCompactNeeded(64*mib+1, 16*mib+1) {
		t.Fatal("a journal within four times its live records was compacted")
	}
}

// TestSmallJournalIsNotCompacted checks that a journal under the threshold is
// left exactly as it was.
func TestSmallJournalIsNotCompacted(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	s, e := OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := s.Create(factoryReqNamed("create", "one"), now); e != nil {
		t.Fatal(e)
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	before, e := os.ReadFile(filepath.Join(dir, "journal.jsonl"))
	if e != nil {
		t.Fatal(e)
	}
	s, e = OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	after, e := os.ReadFile(filepath.Join(dir, "journal.jsonl"))
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("a small journal was rewritten")
	}
	if kept := compactKept(t, dir); len(kept) != 0 {
		t.Fatalf("a small journal kept %v", kept)
	}
}

// TestCompactNeverAndAlways checks the operator's override: never leaves a
// journal that would otherwise be compacted, always rewrites one that would
// not.
func TestCompactNeverAndAlways(t *testing.T) {
	dir, _, _ := compactFixture(t)
	t.Setenv("MARSHAL_FACTORY_COMPACT", "never")
	s, e := openFactoryStore(dir, factoryStoreOptions{compactFloor: 1})
	if e != nil {
		t.Fatal(e)
	}
	if records := compactJournalPayloads(t, dir); records[0].Kind == factoryKindBase {
		t.Fatal("MARSHAL_FACTORY_COMPACT=never compacted the journal")
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	t.Setenv("MARSHAL_FACTORY_COMPACT", "always")
	s, e = OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if records := compactJournalPayloads(t, dir); records[0].Kind != factoryKindBase {
		t.Fatalf("MARSHAL_FACTORY_COMPACT=always did not compact the journal: %+v", records[0])
	}
}

// TestCrashBeforeTheRenameKeepsTheOldJournal fails the rename that puts the
// compacted file in place, and the restore after it, leaving the state a crash
// between them would: the temporary file and the old journal under its kept
// name. The next open promotes the temporary file and the old journal stays for
// an operator.
func TestCrashBeforeTheRenameKeepsTheOldJournal(t *testing.T) {
	dir, item, _ := compactFixture(t)
	t.Setenv("MARSHAL_FACTORY_COMPACT", "always")
	calls := 0
	_, e := openFactoryStore(dir, factoryStoreOptions{rename: func(old, new string) error {
		calls++
		if calls >= 2 {
			return errors.New("injected rename failure")
		}
		return os.Rename(old, new)
	}})
	if e == nil {
		t.Fatal("a swap that could not be completed opened")
	}
	if _, e := os.Stat(filepath.Join(dir, "journal.jsonl")); !os.IsNotExist(e) {
		t.Fatalf("the journal's name still holds something: %v", e)
	}
	if _, e := os.Stat(filepath.Join(dir, "journal.compact.tmp")); e != nil {
		t.Fatalf("the temporary journal is gone: %v", e)
	}
	kept := compactKept(t, dir)
	if len(kept) != 1 {
		t.Fatalf("kept %v, want the one old journal", kept)
	}
	// The old journal is the pre-compaction file: ordinary records, not a base.
	raw, e := os.ReadFile(filepath.Join(dir, kept[0]))
	if e != nil {
		t.Fatal(e)
	}
	var rec factoryRecord
	if e := json.Unmarshal(bytes.SplitN(raw, []byte("\n"), 2)[0], &rec); e != nil {
		t.Fatal(e)
	}
	var p factoryPayload
	if e := json.Unmarshal(rec.Payload, &p); e != nil {
		t.Fatal(e)
	}
	if p.Format != factoryFormatOrdinary {
		t.Fatalf("the kept journal starts with format %d, want the old ordinary one", p.Format)
	}

	t.Setenv("MARSHAL_FACTORY_COMPACT", "never")
	s, e := OpenFactoryStore(dir)
	if e != nil {
		t.Fatalf("recovering from the interrupted swap: %v", e)
	}
	defer s.Close()
	got, e := s.Get(item.ID)
	if e != nil || got.Version != item.Version || got.Title != item.Title {
		t.Fatalf("the recovered store holds %+v, %v; want version %d %q", got, e, item.Version, item.Title)
	}
	if kept := compactKept(t, dir); len(kept) != 1 {
		t.Fatalf("recovery left %v, want the one old journal", kept)
	}
}

// TestLeftoverTemporaryFileIsRemoved checks that a temporary file beside a
// complete journal is debris from a swap that never renamed it into place.
func TestLeftoverTemporaryFileIsRemoved(t *testing.T) {
	dir, item, _ := compactFixture(t)
	if e := os.WriteFile(filepath.Join(dir, "journal.compact.tmp"), []byte("debris\n"), 0600); e != nil {
		t.Fatal(e)
	}
	s, e := OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if _, e := os.Stat(filepath.Join(dir, "journal.compact.tmp")); !os.IsNotExist(e) {
		t.Fatalf("the temporary file survived: %v", e)
	}
	if got, e := s.Get(item.ID); e != nil || got.Version != item.Version {
		t.Fatalf("the store did not serve the journal: %v %+v", e, got)
	}
}

// TestMissingJournalRestoresTheKeptJournal covers the recovery branch a swap cut
// short can leave when the temporary file's directory entry is lost: the
// journal's name is empty and nothing is beside it but the kept journal, which
// goes back in its place. A journal deleted by hand takes the same path, so the
// store serves the newest complete state it wrote rather than starting empty.
func TestMissingJournalRestoresTheKeptJournal(t *testing.T) {
	dir, item, _ := compactFixture(t)
	t.Setenv("MARSHAL_FACTORY_COMPACT", "always")
	s, e := OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	if kept := compactKept(t, dir); len(kept) != 1 {
		t.Fatalf("kept %v, want the one journal the compaction replaced", kept)
	}
	if e := os.Remove(filepath.Join(dir, "journal.jsonl")); e != nil {
		t.Fatal(e)
	}

	t.Setenv("MARSHAL_FACTORY_COMPACT", "never")
	s, e = OpenFactoryStore(dir)
	if e != nil {
		t.Fatalf("restoring the kept journal: %v", e)
	}
	defer s.Close()
	got, e := s.Get(item.ID)
	if e != nil || got.Version != item.Version || got.Title != item.Title {
		t.Fatalf("the restored store holds %+v, %v; want version %d %q", got, e, item.Version, item.Title)
	}
	if _, e := os.Stat(filepath.Join(dir, "journal.jsonl")); e != nil {
		t.Fatalf("the journal's name is still empty: %v", e)
	}
	if kept := compactKept(t, dir); len(kept) != 0 {
		t.Fatalf("kept %v after the restore, want none: it was renamed back", kept)
	}
}

// TestOnlyOnePreviousJournalIsKept checks that each compaction keeps the file
// it replaced and removes the one before, so the directory does not grow a
// journal per swap.
func TestOnlyOnePreviousJournalIsKept(t *testing.T) {
	dir, _, _ := compactFixture(t)
	t.Setenv("MARSHAL_FACTORY_COMPACT", "always")
	for n := 0; n < 2; n++ {
		s, e := OpenFactoryStore(dir)
		if e != nil {
			t.Fatalf("open %d: %v", n, e)
		}
		if kept := compactKept(t, dir); len(kept) != 1 {
			t.Fatalf("after compaction %d the directory kept %v, want one", n, kept)
		}
		if e := s.Close(); e != nil {
			t.Fatal(e)
		}
	}
}

// TestAppendsAfterCompactionReplay checks that a compacted journal takes
// ordinary records again, and that reopening replays them on top of the
// preamble.
func TestAppendsAfterCompactionReplay(t *testing.T) {
	dir, item, now := compactFixture(t)
	t.Setenv("MARSHAL_FACTORY_COMPACT", "always")
	s, e := OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	grown := compactGrow(t, s, "after", item.ID, 2, now)
	created, e := s.Create(factoryReqNamed("after-create", "after"), now)
	if e != nil {
		t.Fatal(e)
	}
	beforeItems := compactItemsJSON(t, s)
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	// With compaction off, the appended records must replay on their own.
	t.Setenv("MARSHAL_FACTORY_COMPACT", "never")
	s, e = OpenFactoryStore(dir)
	if e != nil {
		t.Fatalf("replaying the compacted journal with appends: %v", e)
	}
	defer s.Close()
	if got := compactItemsJSON(t, s); !bytes.Equal(beforeItems, got) {
		t.Fatalf("replay after compaction changed the items:\nbefore %s\nafter  %s", beforeItems, got)
	}
	if got, e := s.Get(grown.ID); e != nil || got.Version != grown.Version {
		t.Fatalf("the grown item: %v %d", e, got.Version)
	}
	if got, e := s.Get(created.ID); e != nil || got.Version != created.Version {
		t.Fatalf("the created item: %v %d", e, got.Version)
	}
}

// TestRetryOfACompactedRequestReturnsTheCurrentItem checks the retry rule after
// compaction: a request whose record is gone answers the item at its current
// version, and says so by the version it carries.
func TestRetryOfACompactedRequestReturnsTheCurrentItem(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	s, e := OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	item, e := s.Create(factoryReqNamed("create", "one"), now)
	if e != nil {
		t.Fatal(e)
	}
	first := json.RawMessage(`{"kind":"note","n":1}`)
	if _, e := s.Update(item.ID, "u1", 1, first, func(i *FactoryItem) error { i.Title = "two"; return nil }, now); e != nil {
		t.Fatal(e)
	}
	current := compactGrow(t, s, "later", item.ID, 2, now)
	if current.Version != 4 {
		t.Fatalf("the item is at version %d, want 4", current.Version)
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	t.Setenv("MARSHAL_FACTORY_COMPACT", "always")
	s, e = OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	got, e := s.Update(item.ID, "u1", 1, first, nil, now)
	if e != nil {
		t.Fatalf("retry of a compacted request: %v", e)
	}
	if got.Version != current.Version || got.Title != current.Title {
		t.Fatalf("the retry answered version %d %q, want the current version %d %q", got.Version, got.Title, current.Version, current.Title)
	}
	if fromItem, ok := s.ItemForRequest("u1"); !ok || fromItem.Version != current.Version {
		t.Fatalf("ItemForRequest(u1) = %+v, %v; want version %d", fromItem, ok, current.Version)
	}
}

// TestCompactedCreateRetryReturnsTheCurrentItem checks the create path, which
// answers a repeat from the index without comparing versions.
func TestCompactedCreateRetryReturnsTheCurrentItem(t *testing.T) {
	dir, item, now := compactFixture(t)
	t.Setenv("MARSHAL_FACTORY_COMPACT", "always")
	s, e := OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	again, e := s.Create(factoryReqNamed("create", "one"), now)
	if e != nil {
		t.Fatalf("retry of a compacted create: %v", e)
	}
	if again.ID != item.ID || again.Version != item.Version || again.Title != item.Title {
		t.Fatalf("the create retry answered %+v, want the current %d %q", again, item.Version, item.Title)
	}
}

// TestCompactedDiscardRetryReturnsTheCurrentItem checks the discard path, whose
// repeat returns the item each request names.
func TestCompactedDiscardRetryReturnsTheCurrentItem(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	s, e := OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	draft := queueDraft(t, s, "one", now)
	req := discardRequest(t, s, "discard-1", draft.ID)
	if _, e := s.Discard(req, nil, now); e != nil {
		t.Fatal(e)
	}
	current := compactGrow(t, s, "later", draft.ID, 1, now)
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	t.Setenv("MARSHAL_FACTORY_COMPACT", "always")
	s, e = OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	again, e := s.Discard(req, nil, now)
	if e != nil {
		t.Fatalf("retry of a compacted discard: %v", e)
	}
	if len(again) != 1 || again[0].ID != current.ID || again[0].Version != current.Version {
		t.Fatalf("the discard retry answered %+v, want the current %d", again, current.Version)
	}
}

// TestCompactedSubmissionRetryReturnsTheCurrentItem checks the submission path,
// which already upgrades a repeat to the item the journal holds now.
func TestCompactedSubmissionRetryReturnsTheCurrentItem(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	s, e := OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	sub := submissionOf(
		submittedPlan("alpha", "repo", nil, nil),
		submittedPlan("beta", "repo", []string{"key:alpha"}, nil),
	)
	first, e := s.Submit(sub, now)
	if e != nil {
		t.Fatal(e)
	}
	// Move the first plan on, so a repeat must answer its current version.
	grown := compactGrow(t, s, "later", first[0].ID, 1, now)
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	t.Setenv("MARSHAL_FACTORY_COMPACT", "always")
	s, e = OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	again, e := s.Submit(sub, now)
	if e != nil {
		t.Fatalf("retry of a compacted submission: %v", e)
	}
	if len(again) != 2 || again[0].ID != grown.ID || again[0].Version != grown.Version {
		t.Fatalf("the submission retry answered %+v, want the current %d", again, grown.Version)
	}
}

// TestLoopShapedJournalCompactsToItsLiveSize builds the journal strix had — one
// item whose history grows with every record, beside many small ones — and
// checks that compaction leaves only the live records and that reopening reads
// the compacted file alone.
func TestLoopShapedJournalCompactsToItsLiveSize(t *testing.T) {
	if testing.Short() {
		t.Skip("a generated journal of 2,000 records")
	}
	const records = 2000
	const step = 8
	const small = 50
	dir := t.TempDir()
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	s, e := OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	loop, e := s.Create(factoryReqNamed("create", "the loop"), now)
	if e != nil {
		t.Fatal(e)
	}
	growth := strings.Repeat("m", step)
	for n := 1; n < records; n++ {
		command := json.RawMessage(`{"kind":"note","n":` + strconv.Itoa(n) + `}`)
		if _, e := s.Update(loop.ID, "u"+strconv.Itoa(n), uint64(n), command, func(i *FactoryItem) error {
			if len(i.History) == 0 {
				i.History = append(i.History, FactoryEvent{Sequence: 1, At: now, Kind: "note"})
			}
			i.History[0].Message += growth
			return nil
		}, now); e != nil {
			t.Fatalf("record %d: %v", n, e)
		}
	}
	for n := 0; n < small; n++ {
		if _, e := s.Create(factoryReqNamed("small-"+strconv.Itoa(n), "small "+strconv.Itoa(n)), now); e != nil {
			t.Fatal(e)
		}
	}
	beforeItems := compactItemsJSON(t, s)
	before, e := os.Stat(filepath.Join(dir, "journal.jsonl"))
	if e != nil {
		t.Fatal(e)
	}
	if before.Size() < 12<<20 {
		t.Fatalf("the journal is %d bytes, too small to be the loop's shape", before.Size())
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}

	t.Setenv("MARSHAL_FACTORY_COMPACT", "always")
	s, e = OpenFactoryStore(dir)
	if e != nil {
		t.Fatalf("compacting the loop-shaped journal: %v", e)
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	after, e := os.Stat(filepath.Join(dir, "journal.jsonl"))
	if e != nil {
		t.Fatal(e)
	}
	// The compacted file is the base, one snapshot per item and the index, not
	// the 2,000 records that were there.
	payloads := compactJournalPayloads(t, dir)
	if payloads[0].Kind != factoryKindBase {
		t.Fatalf("the journal was not compacted: %+v", payloads[0])
	}
	snapshots := 0
	for _, p := range payloads {
		if p.Format == factoryFormatOrdinary {
			t.Fatalf("an ordinary record survived compaction: %+v", p)
		}
		if p.Kind == factoryKindSnapshot {
			snapshots++
		}
	}
	if snapshots != small+1 {
		t.Fatalf("the compacted journal holds %d snapshots, want %d", snapshots, small+1)
	}
	if after.Size() > before.Size()/2 {
		t.Fatalf("compaction left %d of %d bytes", after.Size(), before.Size())
	}
	// Reopening reads the compacted file alone. Remove the kept journal first,
	// so a replay of the old one cannot pass for a replay of the new.
	for _, kept := range compactKept(t, dir) {
		if e := os.Remove(filepath.Join(dir, kept)); e != nil {
			t.Fatal(e)
		}
	}
	t.Setenv("MARSHAL_FACTORY_COMPACT", "never")
	s, e = OpenFactoryStore(dir)
	if e != nil {
		t.Fatalf("reopening the compacted journal alone: %v", e)
	}
	defer s.Close()
	if got := compactItemsJSON(t, s); !bytes.Equal(beforeItems, got) {
		t.Fatalf("the compacted journal does not replay to the live items (%d bytes vs %d)", len(beforeItems), len(got))
	}
}
