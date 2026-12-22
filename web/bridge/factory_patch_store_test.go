package bridge

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"testing"
	"time"
)

// patchTestRecord is one journal line's payload format and bytes.
type patchTestRecord struct {
	format  uint64
	payload json.RawMessage
}

// patchTestRecords decodes every record of the journal the store opens, keeping
// each payload's raw bytes so a test can measure and inspect it.
func patchTestRecords(t *testing.T, dir string) []patchTestRecord {
	t.Helper()
	raw, e := os.ReadFile(filepath.Join(dir, "journal.jsonl"))
	if e != nil {
		t.Fatal(e)
	}
	var out []patchTestRecord
	for _, line := range bytes.Split(bytes.TrimSuffix(raw, []byte("\n")), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var r factoryRecord
		if e := json.Unmarshal(line, &r); e != nil {
			t.Fatalf("record: %v", e)
		}
		var head struct {
			Format uint64 `json:"format"`
		}
		if e := json.Unmarshal(r.Payload, &head); e != nil {
			t.Fatalf("payload format: %v", e)
		}
		out = append(out, patchTestRecord{format: head.Format, payload: r.Payload})
	}
	return out
}

// patchTestAppendRecord appends one pre-encoded record line to the journal.
func patchTestAppendRecord(t *testing.T, dir string, p any) {
	t.Helper()
	line, e := factoryEncodePayload(p)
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

// patchTestFingerprint lists the store's items as sorted canonical JSON with
// the identities a create draws at random cleared, so two journals running the
// same script compare equal.
func patchTestFingerprint(t *testing.T, s *FactoryStore) []byte {
	t.Helper()
	all := s.List()
	parts := make([][]byte, 0, len(all))
	for _, item := range all {
		item.ID, item.Branch = "", ""
		b, e := json.Marshal(item)
		if e != nil {
			t.Fatal(e)
		}
		parts = append(parts, b)
	}
	sort.Slice(parts, func(a, b int) bool { return bytes.Compare(parts[a], parts[b]) < 0 })
	return bytes.Join(parts, []byte("\n"))
}

func patchTestFind(t *testing.T, s *FactoryStore, title string) FactoryItem {
	t.Helper()
	for _, i := range s.List() {
		if i.Title == title {
			return i
		}
	}
	t.Fatalf("no item titled %q", title)
	return FactoryItem{}
}

func TestAppendWritesPatchForSmallChange(t *testing.T) {
	dir := t.TempDir()
	s, e := OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	a, e := s.Create(factoryReqNamed("create", "one"), now)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := s.Update(a.ID, "note", 1, json.RawMessage(`{"kind":"note"}`), func(i *FactoryItem) error {
		i.History = append(i.History, FactoryEvent{Sequence: 2, At: now, Kind: "note", Message: "a note"})
		return nil
	}, now); e != nil {
		t.Fatal(e)
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	records := patchTestRecords(t, dir)
	if len(records) != 2 {
		t.Fatalf("journal holds %d records, want 2", len(records))
	}
	last := records[len(records)-1]
	if last.format != factoryFormatPatch {
		t.Fatalf("the record of a small change is format %d, want the patch format %d", last.format, factoryFormatPatch)
	}
	if len(last.payload) >= 10<<10 {
		t.Fatalf("the patch record is %d bytes, want under 10 KB", len(last.payload))
	}
}

func TestAppendWritesFullAfterChainLimit(t *testing.T) {
	dir := t.TempDir()
	s, e := OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	a, e := s.Create(factoryReqNamed("create", "one"), now)
	if e != nil {
		t.Fatal(e)
	}
	for n := 1; n <= factoryPatchChain+1; n++ {
		version := uint64(n)
		if _, e := s.Update(a.ID, fmt.Sprintf("u%d", n), version, json.RawMessage(fmt.Sprintf(`{"n":%d}`, n)), func(i *FactoryItem) error {
			i.Title = fmt.Sprintf("changed %d", n)
			return nil
		}, now); e != nil {
			t.Fatalf("update %d: %v", n, e)
		}
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	records := patchTestRecords(t, dir)
	if len(records) != 2+factoryPatchChain {
		t.Fatalf("journal holds %d records, want the create, %d patches and one full record", len(records), factoryPatchChain)
	}
	for n := 1; n <= factoryPatchChain; n++ {
		if records[n].format != factoryFormatPatch {
			t.Fatalf("record %d is format %d, want the patch format", n, records[n].format)
		}
	}
	if last := records[len(records)-1]; last.format != factoryFormatOrdinary {
		t.Fatalf("the record after %d patches is format %d, want the full format %d", factoryPatchChain, last.format, factoryFormatOrdinary)
	}
}

func TestAppendWritesFullForLargeChange(t *testing.T) {
	dir := t.TempDir()
	s, e := OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	a, e := s.Create(factoryReqNamed("create", "one"), now)
	if e != nil {
		t.Fatal(e)
	}
	message := string(bytes.Repeat([]byte("x"), 8000))
	if _, e := s.Update(a.ID, "large", 1, json.RawMessage(`{"kind":"large"}`), func(i *FactoryItem) error {
		i.History = append(i.History, FactoryEvent{Sequence: 2, At: now, Kind: "note", Message: message})
		return nil
	}, now); e != nil {
		t.Fatal(e)
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	records := patchTestRecords(t, dir)
	if len(records) != 2 {
		t.Fatalf("journal holds %d records, want 2", len(records))
	}
	if last := records[len(records)-1]; last.format != factoryFormatOrdinary {
		t.Fatalf("the record of a large change is format %d, want the full format %d", last.format, factoryFormatOrdinary)
	}
}

// patchReplayPhase1 creates two items; it is written under either switch.
func patchReplayPhase1(t *testing.T, s *FactoryStore, now time.Time) {
	t.Helper()
	if _, e := s.Create(factoryReqNamed("create-a", "item a"), now); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Create(factoryReqNamed("create-b", "item b"), now); e != nil {
		t.Fatal(e)
	}
}

// patchReplayPhase2 makes a mix of small and large changes.
func patchReplayPhase2(t *testing.T, s *FactoryStore, now time.Time) {
	t.Helper()
	a := patchTestFind(t, s, "item a")
	b := patchTestFind(t, s, "item b")
	if _, e := s.Update(a.ID, "a-title", a.Version, json.RawMessage(`{"kind":"title"}`), func(i *FactoryItem) error {
		i.Title = "item a changed"
		return nil
	}, now); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Update(a.ID, "a-note", a.Version+1, json.RawMessage(`{"kind":"note"}`), func(i *FactoryItem) error {
		i.History = append(i.History, FactoryEvent{Sequence: 2, At: now, Kind: "note", Message: "a note"})
		return nil
	}, now); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Update(b.ID, "b-large", b.Version, json.RawMessage(`{"kind":"large"}`), func(i *FactoryItem) error {
		i.History = append(i.History, FactoryEvent{Sequence: 2, At: now, Kind: "note", Message: string(bytes.Repeat([]byte("x"), 6000))})
		return nil
	}, now); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Update(b.ID, "b-note", b.Version+1, json.RawMessage(`{"kind":"note"}`), func(i *FactoryItem) error {
		i.History = append(i.History, FactoryEvent{Sequence: 3, At: now, Kind: "note", Message: "b note"})
		return nil
	}, now); e != nil {
		t.Fatal(e)
	}
}

// patchReplayPhase3 makes a few more small changes.
func patchReplayPhase3(t *testing.T, s *FactoryStore, now time.Time) {
	t.Helper()
	a := patchTestFind(t, s, "item a changed")
	b := patchTestFind(t, s, "item b")
	if _, e := s.Update(a.ID, "a-title-2", a.Version, json.RawMessage(`{"kind":"title"}`), func(i *FactoryItem) error {
		i.Title = "item a twice"
		return nil
	}, now); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Update(b.ID, "b-title", b.Version, json.RawMessage(`{"kind":"title"}`), func(i *FactoryItem) error {
		i.Title = "item b changed"
		return nil
	}, now); e != nil {
		t.Fatal(e)
	}
}

// patchReplayAll runs the whole script in a journal whose appends use one
// switch throughout, compacts it, and appends one more change.
func patchReplayAll(t *testing.T, dir string, now time.Time, mode string) []byte {
	t.Helper()
	t.Setenv("MARSHAL_FACTORY_PATCH", mode)
	t.Setenv("MARSHAL_FACTORY_COMPACT", "never")
	for _, phase := range []func(*testing.T, *FactoryStore, time.Time){patchReplayPhase1, patchReplayPhase2, patchReplayPhase3} {
		s, e := OpenFactoryStore(dir)
		if e != nil {
			t.Fatal(e)
		}
		phase(t, s, now)
		if e := s.Close(); e != nil {
			t.Fatal(e)
		}
	}
	t.Setenv("MARSHAL_FACTORY_COMPACT", "always")
	s, e := OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	item := patchTestFind(t, s, "item a twice")
	if _, e := s.Update(item.ID, "after-compact", item.Version, json.RawMessage(`{"kind":"after"}`), func(i *FactoryItem) error {
		i.Title = "after compaction"
		return nil
	}, now); e != nil {
		t.Fatal(e)
	}
	fingerprint := patchTestFingerprint(t, s)
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	return fingerprint
}

// TestReplayMixedFormats builds a journal with appends under never, default
// and never, plus a compaction, and checks it replays to the same items as a
// journal written with patches off.
func TestReplayMixedFormats(t *testing.T) {
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	neverDir := t.TempDir()
	want := patchReplayAll(t, neverDir, now, "never")

	// The default switch writes a mix of format 1 and format 3 records.
	mixedDir := t.TempDir()
	t.Setenv("MARSHAL_FACTORY_PATCH", "")
	t.Setenv("MARSHAL_FACTORY_COMPACT", "never")
	for _, phase := range []func(*testing.T, *FactoryStore, time.Time){patchReplayPhase1, patchReplayPhase2, patchReplayPhase3} {
		s, e := OpenFactoryStore(mixedDir)
		if e != nil {
			t.Fatal(e)
		}
		phase(t, s, now)
		if e := s.Close(); e != nil {
			t.Fatal(e)
		}
	}
	formats := map[uint64]bool{}
	for _, r := range patchTestRecords(t, mixedDir) {
		formats[r.format] = true
	}
	if !formats[factoryFormatOrdinary] || !formats[factoryFormatPatch] {
		t.Fatalf("the journal holds formats %v, want both the full and the patch formats", formats)
	}
	t.Setenv("MARSHAL_FACTORY_COMPACT", "always")
	s, e := OpenFactoryStore(mixedDir)
	if e != nil {
		t.Fatalf("reopening the mixed journal with compaction: %v", e)
	}
	item := patchTestFind(t, s, "item a twice")
	if _, e := s.Update(item.ID, "after-compact", item.Version, json.RawMessage(`{"kind":"after"}`), func(i *FactoryItem) error {
		i.Title = "after compaction"
		return nil
	}, now); e != nil {
		t.Fatal(e)
	}
	got := patchTestFingerprint(t, s)
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(want, got) {
		t.Fatalf("mixed formats replayed differently:\nwant %s\ngot  %s", want, got)
	}
	for _, mode := range []string{"never", ""} {
		t.Setenv("MARSHAL_FACTORY_PATCH", mode)
		t.Setenv("MARSHAL_FACTORY_COMPACT", "never")
		s, e := OpenFactoryStore(mixedDir)
		if e != nil {
			t.Fatalf("reopening with patch=%q: %v", mode, e)
		}
		replayed := patchTestFingerprint(t, s)
		if e := s.Close(); e != nil {
			t.Fatal(e)
		}
		if !bytes.Equal(got, replayed) {
			t.Fatalf("replay with patch=%q differs:\nwant %s\ngot  %s", mode, got, replayed)
		}
	}
}

func TestPatchRequestReplayAnswersCurrent(t *testing.T) {
	dir := t.TempDir()
	s, e := OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	a, e := s.Create(factoryReqNamed("create", "one"), now)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := s.Update(a.ID, "u1", 1, json.RawMessage(`{"kind":"u1"}`), func(i *FactoryItem) error {
		i.Title = "first"
		return nil
	}, now); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Update(a.ID, "u2", 2, json.RawMessage(`{"kind":"u2"}`), func(i *FactoryItem) error {
		i.Title = "second"
		return nil
	}, now); e != nil {
		t.Fatal(e)
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	records := patchTestRecords(t, dir)
	if len(records) != 3 || records[1].format != factoryFormatPatch {
		t.Fatalf("the first update's record is format %d, want the patch format", records[1].format)
	}

	s, e = OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	called := false
	got, e := s.Update(a.ID, "u1", 1, json.RawMessage(`{"kind":"u1"}`), func(*FactoryItem) error {
		called = true
		return nil
	}, now)
	if e != nil {
		t.Fatalf("retrying the patched request: %v", e)
	}
	if called {
		t.Fatal("the retry ran the mutation again")
	}
	if got.Version != 3 || got.Title != "second" {
		t.Fatalf("the retry answered version %d %q, want the item at its current version 3", got.Version, got.Title)
	}
	if i, ok := s.ItemForRequest("u1"); !ok || i.Version != 3 {
		t.Fatalf("ItemForRequest(u1) = %+v, %v, want version 3", i, ok)
	}
}

func TestCorruptPatchRefused(t *testing.T) {
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name    string
		itemID  func(string) string
		version func(uint64) uint64
	}{
		{"wrong version", func(id string) string { return id }, func(v uint64) uint64 { return v + 2 }},
		{"missing item", func(string) string { return "missing" }, func(uint64) uint64 { return 1 }},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			s, e := OpenFactoryStore(dir)
			if e != nil {
				t.Fatal(e)
			}
			a, e := s.Create(factoryReqNamed("create", "one"), now)
			if e != nil {
				t.Fatal(e)
			}
			updated, e := s.Update(a.ID, "note", 1, json.RawMessage(`{"kind":"note"}`), func(i *FactoryItem) error {
				i.Title = "changed"
				return nil
			}, now)
			if e != nil {
				t.Fatal(e)
			}
			if e := s.Close(); e != nil {
				t.Fatal(e)
			}
			records := patchTestRecords(t, dir)
			if len(records) != 2 || records[1].format != factoryFormatPatch {
				t.Fatalf("the journal holds %d records, want a create and a patch", len(records))
			}
			patchTestAppendRecord(t, dir, factoryPatchPayload{
				Format:      factoryFormatPatch,
				Sequence:    uint64(len(records)) + 1,
				RequestID:   "forged",
				ItemID:      c.itemID(a.ID),
				CommandHash: "forged",
				Version:     c.version(updated.Version),
				Patch:       json.RawMessage(`{"title":"forged"}`),
			})
			if _, e := OpenFactoryStore(dir); !errors.Is(e, ErrFactoryCorrupt) {
				t.Fatalf("opening with a corrupt patch = %v, want ErrFactoryCorrupt", e)
			}
		})
	}
	// A malformed patch operator is corrupt too.
	dir := t.TempDir()
	s, e := OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	a, e := s.Create(factoryReqNamed("create", "one"), now)
	if e != nil {
		t.Fatal(e)
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	patchTestAppendRecord(t, dir, factoryPatchPayload{
		Format:      factoryFormatPatch,
		Sequence:    2,
		RequestID:   "forged",
		ItemID:      a.ID,
		CommandHash: "forged",
		Version:     2,
		Patch:       json.RawMessage(`{"$unknown":true}`),
	})
	if _, e := OpenFactoryStore(dir); !errors.Is(e, ErrFactoryCorrupt) {
		t.Fatalf("opening with a malformed patch = %v, want ErrFactoryCorrupt", e)
	}
}

// patchShrinkScript makes 1,000 appends on 10 items, each adding a history
// event and a completed effect, so items grow steadily under both switches.
func patchShrinkScript(t *testing.T, s *FactoryStore, now time.Time) {
	t.Helper()
	ids := make([]string, 0, 10)
	for n := 0; n < 10; n++ {
		a, e := s.Create(factoryReqNamed(fmt.Sprintf("create-%d", n), fmt.Sprintf("item %d", n)), now)
		if e != nil {
			t.Fatal(e)
		}
		ids = append(ids, a.ID)
	}
	versions := make([]uint64, len(ids))
	for n := range versions {
		versions[n] = 1
	}
	for n := 0; n < 1000; n++ {
		k := n % len(ids)
		versions[k]++
		if _, e := s.Update(ids[k], "req-"+strconv.Itoa(n), versions[k]-1, json.RawMessage(fmt.Sprintf(`{"n":%d}`, n)), func(i *FactoryItem) error {
			i.History = append(i.History, FactoryEvent{Sequence: versions[k], At: now, Kind: "note", Message: "note " + strconv.Itoa(n)})
			i.Effects = append(i.Effects, FactoryEffect{ID: "effect-" + strconv.Itoa(n), Kind: "implement", Status: "completed", Round: 1, CreatedAt: now})
			return nil
		}, now); e != nil {
			t.Fatalf("append %d: %v", n, e)
		}
	}
}

func TestJournalShrinks(t *testing.T) {
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	write := func(mode string) int64 {
		dir := t.TempDir()
		t.Setenv("MARSHAL_FACTORY_PATCH", mode)
		t.Setenv("MARSHAL_FACTORY_COMPACT", "never")
		s, e := OpenFactoryStore(dir)
		if e != nil {
			t.Fatal(e)
		}
		patchShrinkScript(t, s, now)
		if e := s.Close(); e != nil {
			t.Fatal(e)
		}
		info, e := os.Stat(filepath.Join(dir, "journal.jsonl"))
		if e != nil {
			t.Fatal(e)
		}
		return info.Size()
	}
	full := write("never")
	patched := write("")
	if patched*10 > full {
		t.Fatalf("the patched journal is %d bytes and the full one %d, want at least 10x smaller", patched, full)
	}
}
