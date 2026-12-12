package bridge

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// indexEntry is the index entry one request is held by, read under the store's
// lock. Reading it is how a test names the record a request wrote without
// going through the store's answer.
func indexEntry(t *testing.T, s *FactoryStore, request string) factoryRequestEntry {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.requests[request]
	if !ok {
		t.Fatalf("request %q is not in the index", request)
	}
	return entry
}

// journalLine is one journal record as the file holds it: a payload for a
// single-request draft item and its checksum, newline included.
func journalLine(t *testing.T, request, itemID, hash string, sequence, version uint64) []byte {
	t.Helper()
	req := factoryReq()
	req.RequestID = request
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	item := FactoryItem{ID: itemID, Title: req.Title, State: "draft", Version: version, Draft: req, CreatedAt: now, UpdatedAt: now}
	payload, e := json.Marshal(factoryPayload{Format: 1, Sequence: sequence, RequestID: request, ItemID: itemID, CommandHash: hash, Item: item})
	if e != nil {
		t.Fatal(e)
	}
	line, e := json.Marshal(factoryRecord{Payload: payload, Checksum: factoryDigest(payload)})
	if e != nil {
		t.Fatal(e)
	}
	return append(line, '\n')
}

// TestRequestIndexHoldsNoItemCopies pins the entry's shape: a request costs a
// few scalars, never a copy of the item it produced. This is the whole point of
// the index — strix held 7,656 full item copies — so a field added here that
// carries an item is a regression, not a detail.
func TestRequestIndexHoldsNoItemCopies(t *testing.T) {
	want := []struct {
		name string
		kind reflect.Kind
	}{
		{"ItemID", reflect.String},
		{"CommandHash", reflect.String},
		{"Version", reflect.Uint64},
		{"Offset", reflect.Int64},
		{"Length", reflect.Int64},
	}
	entry := reflect.TypeOf(factoryRequestEntry{})
	if entry.NumField() != len(want) {
		t.Fatalf("factoryRequestEntry has %d fields, want %d: %v", entry.NumField(), len(want), entry)
	}
	for n, w := range want {
		field := entry.Field(n)
		if field.Name != w.name || field.Type.Kind() != w.kind {
			t.Fatalf("field %d is %s %s, want %s %s", n, field.Name, field.Type, w.name, w.kind)
		}
		if strings.Contains(field.Type.String(), "FactoryItem") {
			t.Fatalf("field %s holds an item: %s", field.Name, field.Type)
		}
	}
	// The map holds one entry per request and nothing beside it, so what the
	// store keeps per request is the entry and no item.
	if got := reflect.TypeOf(FactoryStore{}.requests).Elem(); got != entry {
		t.Fatalf("requests holds %s, want %s", got, entry)
	}
}

// TestReusedRequestIDForAnotherCommandIsRefused checks that a request id reused
// for another command or another item is refused from the index alone: the
// entry names the item and the command hash, so refusing never reads a record.
func TestReusedRequestIDForAnotherCommandIsRefused(t *testing.T) {
	s, e := OpenFactoryStore(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	now := time.Now().UTC()
	a, e := s.Create(factoryReqNamed("r1", "one"), now)
	if e != nil {
		t.Fatal(e)
	}
	// Another create under the same request id is another command.
	if _, e := s.Create(factoryReqNamed("r1", "two"), now); !errors.Is(e, ErrFactoryConflict) {
		t.Fatalf("reused request id for another create: %v", e)
	}
	// A mutation under the create's request id is another command too.
	if _, e := s.Update(a.ID, "r1", 1, json.RawMessage(`{"kind":"stop"}`), func(i *FactoryItem) error {
		i.State = "stopped"
		return nil
	}, now); !errors.Is(e, ErrFactoryConflict) {
		t.Fatalf("reused request id for a mutation: %v", e)
	}
	// And a request id is bound to the item it named, not just to its command:
	// the same hash asked for by another item is a conflict as well.
	entry := indexEntry(t, s, "r1")
	if _, ok, e := s.replayRequest("r1", "another-item", entry.CommandHash); !ok || !errors.Is(e, ErrFactoryConflict) {
		t.Fatalf("reused request id for another item: ok=%v err=%v", ok, e)
	}
	// The item the request created still takes new requests by new ids.
	if _, e := s.Update(a.ID, "r2", 1, json.RawMessage(`{"kind":"stop"}`), func(i *FactoryItem) error {
		i.State = "stopped"
		return nil
	}, now); e != nil {
		t.Fatal(e)
	}
}

// TestDuplicateRequestInTheJournalIsStillCorrupt checks that the journal's own
// rule survives the index: one request id, one record. Two records for one
// request id remain corruption at open, not a last-writer-wins index.
func TestDuplicateRequestInTheJournalIsStillCorrupt(t *testing.T) {
	dir := t.TempDir()
	journal := append(
		journalLine(t, "dup", "a", "hash-a", 1, 1),
		journalLine(t, "dup", "b", "hash-b", 2, 1)...,
	)
	if e := os.WriteFile(filepath.Join(dir, "journal.jsonl"), journal, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := OpenFactoryStore(dir); !errors.Is(e, ErrFactoryCorrupt) {
		t.Fatalf("a duplicate request id opened: %v", e)
	}
}

// TestRetriedRequestReturnsTheItemItProduced checks that a retry reads the
// record it wrote and answers that item, not the item's later state — before a
// reopen and after one, since the index is rebuilt from the journal at open.
func TestRetriedRequestReturnsTheItemItProduced(t *testing.T) {
	dir := t.TempDir()
	s, e := OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	a, e := s.Create(factoryReqNamed("create", "one"), now)
	if e != nil {
		t.Fatal(e)
	}
	first := json.RawMessage(`{"kind":"note","n":1}`)
	b, e := s.Update(a.ID, "u1", 1, first, func(i *FactoryItem) error { i.Title = "two"; return nil }, now)
	if e != nil {
		t.Fatal(e)
	}
	second := json.RawMessage(`{"kind":"note","n":2}`)
	c, e := s.Update(a.ID, "u2", 2, second, func(i *FactoryItem) error { i.Title = "three"; return nil }, now)
	if e != nil {
		t.Fatal(e)
	}
	retry := func(s *FactoryStore) FactoryItem {
		t.Helper()
		got, e := s.Update(a.ID, "u1", 1, first, nil, now)
		if e != nil {
			t.Fatalf("retry of u1: %v", e)
		}
		return got
	}
	got := retry(s)
	if got.Version != b.Version || got.Title != "two" {
		t.Fatalf("a retry answered version %d %q, want version %d %q", got.Version, got.Title, b.Version, b.Title)
	}
	// The answer is read from the journal, not handed out of the store's own
	// state, so it is a copy: changing it changes nothing the store holds.
	got.Title = "changed"
	if again := retry(s); again.Title != "two" {
		t.Fatalf("a retry's answer aliased the store: %q", again.Title)
	}
	live, e := s.Get(a.ID)
	if e != nil || live.Version != c.Version || live.Title != "three" {
		t.Fatalf("the live item moved: %v %d %q", e, live.Version, live.Title)
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	if s, e = OpenFactoryStore(dir); e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if got := retry(s); got.Version != b.Version || got.Title != "two" {
		t.Fatalf("after reopen a retry answered version %d %q, want version %d %q", got.Version, got.Title, b.Version, b.Title)
	}
}

// TestItemForRequestReadsItsRecord checks the association a durable intent is
// reconciled by: it answers the item the request produced, from that request's
// record, and no item for a request the index does not know.
func TestItemForRequestReadsItsRecord(t *testing.T) {
	s, e := OpenFactoryStore(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	now := time.Now().UTC()
	a, e := s.Create(factoryReqNamed("create", "one"), now)
	if e != nil {
		t.Fatal(e)
	}
	first := json.RawMessage(`{"kind":"note","n":1}`)
	b, e := s.Update(a.ID, "u1", 1, first, func(i *FactoryItem) error { i.Title = "two"; return nil }, now)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := s.Update(a.ID, "u2", 2, json.RawMessage(`{"kind":"note","n":2}`), func(i *FactoryItem) error { i.Title = "three"; return nil }, now); e != nil {
		t.Fatal(e)
	}
	got, ok := s.ItemForRequest("u1")
	if !ok || got.ID != a.ID || got.Version != b.Version || got.Title != "two" {
		t.Fatalf("ItemForRequest(u1) = %+v, %v; want version %d %q", got, ok, b.Version, b.Title)
	}
	// The answer is the record's item, copied: the store's own state is untouched
	// by a caller that changes what it was given.
	got.Title = "changed"
	if live, e := s.Get(a.ID); e != nil || live.Title != "three" {
		t.Fatalf("the live item moved: %v %q", e, live.Title)
	}
	for _, request := range []string{"", "   ", "never-used"} {
		if _, ok := s.ItemForRequest(request); ok {
			t.Fatalf("ItemForRequest(%q) answered an item", request)
		}
	}
}

// TestCorruptRecordAtAnIndexedOffsetIsReported checks that the index's promise
// is kept: a record the index names but that cannot be read back is the store's
// corruption error, the same error a bad record at open is. A conflict is still
// decided from the index alone, so it is refused without reaching the record.
func TestCorruptRecordAtAnIndexedOffsetIsReported(t *testing.T) {
	dir := t.TempDir()
	s, e := OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	a, e := s.Create(factoryReqNamed("create", "one"), time.Now().UTC())
	if e != nil {
		t.Fatal(e)
	}
	entry := indexEntry(t, s, "create")
	// The store keeps its record where the index says; damage begins inside the
	// payload JSON, so the record still parses as a record and fails its checksum.
	f, e := os.OpenFile(filepath.Join(dir, "journal.jsonl"), os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := f.WriteAt([]byte("XXXXXXXX"), entry.Offset+10); e != nil {
		t.Fatal(e)
	}
	if e := f.Close(); e != nil {
		t.Fatal(e)
	}
	if _, _, e := s.replayRequest("create", "", entry.CommandHash); !errors.Is(e, ErrFactoryCorrupt) {
		t.Fatalf("a retry of a damaged record answered: %v", e)
	}
	// No read, so no corruption: the entry alone settles a conflict.
	if _, ok, e := s.replayRequest("create", "another-item", entry.CommandHash); !ok || !errors.Is(e, ErrFactoryConflict) {
		t.Fatalf("a conflict reached the record: ok=%v err=%v", ok, e)
	}
	if _, ok := s.ItemForRequest("create"); ok {
		t.Fatal("a damaged record answered an item")
	}
	// The store's live state is the items it holds, so it answers those as before:
	// one request's record being unreadable does not take the journal away.
	if got, e := s.Get(a.ID); e != nil || got.Version != a.Version {
		t.Fatalf("the live item went away with the record: %v %+v", e, got)
	}
}
