package bridge

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A failed journal append leaves the store unavailable only until the journal
// is shown to be as the last good append left it. These tests inject the one
// failure a full disk makes — nothing written, a partial record, or a whole
// record whose sync fails — and then the same failure with the file altered
// behind the store's back.

func factoryJournal(t *testing.T, dir string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "journal.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func factoryReqNamed(id, title string) FactoryCreate {
	r := factoryReq()
	r.RequestID, r.Title = id, title
	return r
}

// failAppend makes the next append fail as mode says and every later one
// succeed, and returns how many bytes the failure left in the journal.
func failAppend(t *testing.T, s *FactoryStore, dir, mode string) int {
	t.Helper()
	before := len(factoryJournal(t, dir))
	realWrite, realSync := s.file.Write, s.file.Sync
	switch mode {
	case "nothing":
		s.write = func([]byte) (int, error) { return 0, os.ErrPermission }
	case "partial":
		s.write = func(b []byte) (int, error) {
			n, _ := realWrite(b[:len(b)/2])
			return n, errors.New("no space left on device")
		}
	case "unsynced":
		s.sync = func() error { return errors.New("input/output error") }
	default:
		t.Fatalf("unknown mode %q", mode)
	}
	now := time.Now().UTC()
	if _, err := s.Create(factoryReqNamed("second", "second"), now); !errors.Is(err, ErrFactoryUnavailable) {
		t.Fatalf("failed append: %v", err)
	}
	s.write, s.sync = realWrite, realSync
	return len(factoryJournal(t, dir)) - before
}

func TestFactoryStoreRecoversFromAFailedAppend(t *testing.T) {
	for _, mode := range []string{"nothing", "partial", "unsynced"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			s, err := OpenFactoryStore(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			now := time.Now().UTC()
			first, err := s.Create(factoryReqNamed("first", "first"), now)
			if err != nil {
				t.Fatal(err)
			}
			good := len(factoryJournal(t, dir))

			left := failAppend(t, s, dir, mode)
			if mode != "nothing" && left == 0 {
				t.Fatalf("%s left no tail to repair; the test is not testing recovery", mode)
			}
			if len(s.List()) != 1 {
				t.Fatalf("the failed append published an item: %+v", s.List())
			}

			// Space is back: the next write succeeds, from a journal cut back to
			// the last good append.
			second, err := s.Create(factoryReqNamed("second", "second"), now)
			if err != nil {
				t.Fatalf("write after recovery: %v", err)
			}
			if second.Version != 1 || len(s.List()) != 2 {
				t.Fatalf("after recovery: %+v %+v", second, s.List())
			}
			raw := factoryJournal(t, dir)
			if len(raw) <= good || !bytes.Equal(raw[good:][len(raw[good:])-1:], []byte("\n")) {
				t.Fatalf("journal is not whole after recovery: %d bytes, good %d", len(raw), good)
			}
			if bytes.Count(raw, []byte("\n")) != 2 {
				t.Fatalf("journal holds %d records, want 2", bytes.Count(raw, []byte("\n")))
			}

			// And it replays to the same items on reopen.
			want := s.List()
			s.Close()
			again, err := OpenFactoryStore(dir)
			if err != nil {
				t.Fatalf("reopen: %v", err)
			}
			defer again.Close()
			got := again.List()
			if len(got) != 2 || got[0].ID != want[0].ID || got[1].ID != want[1].ID {
				t.Fatalf("replayed %+v, want %+v", got, want)
			}
			if _, err := again.Get(first.ID); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestFactoryStoreStaysUnavailableWhenTheFailureRepeats(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().UTC()
	if _, err := s.Create(factoryReqNamed("first", "first"), now); err != nil {
		t.Fatal(err)
	}
	s.write = func(b []byte) (int, error) { return s.file.Write(b[:len(b)/2]) }
	for i := 0; i < 3; i++ {
		// Every attempt still fails (a short write), and each recovery cuts the
		// tail it left, so the journal never grows past the last good append.
		if _, err := s.Create(factoryReqNamed("second", "second"), now); !errors.Is(err, ErrFactoryUnavailable) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	s.write = s.file.Write
	if _, err := s.Create(factoryReqNamed("second", "second"), now); err != nil {
		t.Fatalf("after the disk recovered: %v", err)
	}
	if n := bytes.Count(factoryJournal(t, dir), []byte("\n")); n != 2 {
		t.Fatalf("journal holds %d records, want 2", n)
	}
}

func TestFactoryStoreStaysUnavailableWhenTheJournalWasAltered(t *testing.T) {
	alter := map[string]func(t *testing.T, dir string, good int){
		"shortened": func(t *testing.T, dir string, good int) {
			if err := os.Truncate(filepath.Join(dir, "journal.jsonl"), int64(good-1)); err != nil {
				t.Fatal(err)
			}
		},
		"foreign bytes": func(t *testing.T, dir string, good int) {
			f, err := os.OpenFile(filepath.Join(dir, "journal.jsonl"), os.O_WRONLY|os.O_APPEND, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if _, err := f.WriteString("not a record the store wrote\n"); err != nil {
				t.Fatal(err)
			}
		},
		"replaced": func(t *testing.T, dir string, good int) {
			path := filepath.Join(dir, "journal.jsonl")
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, raw, 0o600); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, change := range alter {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			s, err := OpenFactoryStore(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			now := time.Now().UTC()
			if _, err := s.Create(factoryReqNamed("first", "first"), now); err != nil {
				t.Fatal(err)
			}
			good := len(factoryJournal(t, dir))
			failAppend(t, s, dir, "partial")
			change(t, dir, good)
			before := factoryJournal(t, dir)

			for i := 0; i < 2; i++ {
				if _, err := s.Create(factoryReqNamed("second", "second"), now); !errors.Is(err, ErrFactoryUnavailable) {
					t.Fatalf("write after an altered journal: %v", err)
				}
			}
			if !bytes.Equal(factoryJournal(t, dir), before) {
				t.Fatal("the store wrote to a journal it could not vouch for")
			}
		})
	}
}

// The record that follows a failed one may be shorter than the tail the failure
// left. Without the cut, the tail's end would survive behind the new record and
// the journal would not replay.
func TestFactoryStoreCutsALongerTailBeforeAShorterRecord(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().UTC()
	if _, err := s.Create(factoryReqNamed("first", "first"), now); err != nil {
		t.Fatal(err)
	}
	good := len(factoryJournal(t, dir))
	s.sync = func() error { return os.ErrDeadlineExceeded }
	long := factoryReqNamed("long", string(bytes.Repeat([]byte("x"), 4000)))
	if _, err := s.Create(long, now); !errors.Is(err, ErrFactoryUnavailable) {
		t.Fatal(err)
	}
	s.sync = s.file.Sync
	if got := len(factoryJournal(t, dir)); got < good+4000 {
		t.Fatalf("the failed record left %d bytes, want a long tail", got-good)
	}

	if _, err := s.Create(factoryReqNamed("short", "s"), now); err != nil {
		t.Fatal(err)
	}
	s.Close()
	again, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatalf("the journal does not replay: %v", err)
	}
	defer again.Close()
	if n := len(again.List()); n != 2 {
		t.Fatalf("replayed %d items, want 2", n)
	}
}
