package trust

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func boolPtr(v bool) *bool { return &v }

func TestHookRecords(t *testing.T) {
	base := t.TempDir()
	store := NewStore(filepath.Join(base, "data"))

	// A symlinked root canonicalizes to the same identity.
	realRoot := filepath.Join(base, "project")
	if err := os.MkdirAll(realRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	linkRoot := filepath.Join(base, "link")
	if err := os.Symlink(realRoot, linkRoot); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	canonical := Canonicalize(realRoot)

	review := &HookReview{Fingerprint: "fp-1", Definition: "cmd", Script: "hook.sh", Digest: "abc", Approved: true}
	decline := &HookReview{Fingerprint: "fp-2", Definition: "cmd2", Approved: false}
	changes := []HookRecord{
		{Key: HookKey{Root: canonical, Source: "project", ID: "a"}, Review: review, Enabled: boolPtr(true)},
		{Key: HookKey{Root: canonical, Source: "global", ID: "a"}, Review: decline},
		{Key: HookKey{Root: canonical, Source: "project", ID: "a2"}, Enabled: boolPtr(false)},
	}
	if err := store.SaveHooks(linkRoot, changes); err != nil {
		t.Fatalf("SaveHooks: %v", err)
	}

	// Reading through either path sees one canonical identity.
	records, err := store.Hooks(linkRoot)
	if err != nil {
		t.Fatalf("Hooks: %v", err)
	}
	if len(records) != 3 {
		t.Fatalf("records = %d, want 3: %+v", len(records), records)
	}
	byKey := map[HookKey]HookRecord{}
	for _, rec := range records {
		byKey[rec.Key] = rec
	}
	got, ok := byKey[HookKey{Root: canonical, Source: "project", ID: "a"}]
	if !ok || got.Review == nil || !got.Review.Approved || got.Review.Fingerprint != "fp-1" {
		t.Fatalf("project:a record = %+v", got)
	}
	if got.Enabled == nil || !*got.Enabled {
		t.Fatalf("project:a enabled = %v", got.Enabled)
	}
	// Sources are independent.
	if got, ok := byKey[HookKey{Root: canonical, Source: "global", ID: "a"}]; !ok || got.Review == nil || got.Review.Approved {
		t.Fatalf("global:a decline not stored: %+v", got)
	}
	// A record with only an override is independent of a review.
	if got, ok := byKey[HookKey{Root: canonical, Source: "project", ID: "a2"}]; !ok || got.Review != nil || got.Enabled == nil || *got.Enabled {
		t.Fatalf("project:a2 override = %+v", got)
	}

	// A mismatched root is rejected.
	if err := store.SaveHooks(realRoot, []HookRecord{{
		Key:    HookKey{Root: filepath.Join(base, "other"), Source: "project", ID: "a"},
		Review: review,
	}}); !errors.Is(err, ErrHookKeyRoot) {
		t.Fatalf("mismatched root error = %v, want ErrHookKeyRoot", err)
	}

	// Nil fields clear only the supplied record's cleared field: a batch
	// replaces complete records. Clearing project:a leaves the others.
	if err := store.SaveHooks(realRoot, []HookRecord{
		{Key: HookKey{Root: canonical, Source: "project", ID: "a"}},
	}); err != nil {
		t.Fatalf("clear: %v", err)
	}
	records, err = store.Hooks(realRoot)
	if err != nil {
		t.Fatalf("Hooks after clear: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("records after clear = %d, want 2", len(records))
	}
	for _, rec := range records {
		if rec.Key.Source == "project" && rec.Key.ID == "a" {
			t.Fatalf("cleared record still present: %+v", rec)
		}
	}

	// Concurrent writers do not lose each other's records.
	var wg sync.WaitGroup
	const writers = 8
	for i := 0; i < writers; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := string(rune('a' + i))
			if err := store.SaveHooks(realRoot, []HookRecord{{
				Key:    HookKey{Root: canonical, Source: "project", ID: "concurrent-" + id},
				Review: &HookReview{Fingerprint: "fp-" + id, Approved: true},
			}}); err != nil {
				t.Errorf("concurrent save: %v", err)
			}
		}()
	}
	wg.Wait()
	records, err = store.Hooks(realRoot)
	if err != nil {
		t.Fatalf("Hooks after concurrent writes: %v", err)
	}
	if len(records) != 2+writers {
		t.Fatalf("records after concurrent writes = %d, want %d", len(records), 2+writers)
	}

	// Private permissions on the store file and its directory.
	info, err := os.Stat(hooksPath(store.DataDir()))
	if err != nil {
		t.Fatalf("stat hooks store: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("hooks store mode = %o, want 600", info.Mode().Perm())
	}
	dirInfo, err := os.Stat(store.DataDir())
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("data dir mode = %o, want 700", dirInfo.Mode().Perm())
	}
}

func TestHookCorrupt(t *testing.T) {
	base := t.TempDir()
	store := NewStore(base)
	path := hooksPath(store.DataDir())
	if err := os.WriteFile(path, []byte(`{"version":1,"records":`), 0o600); err != nil {
		t.Fatal(err)
	}
	root := Canonicalize(base)
	if err := store.SaveHooks(root, []HookRecord{{
		Key:    HookKey{Root: root, Source: "project", ID: "x"},
		Review: &HookReview{Fingerprint: "fp", Approved: true},
	}}); err == nil {
		t.Fatal("SaveHooks overwrote a malformed store")
	}
	if _, err := store.Hooks(root); err == nil {
		t.Fatal("Hooks read a malformed store without error")
	}
	// The corrupt bytes remain untouched.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != `{"version":1,"records":` {
		t.Fatalf("corrupt store was rewritten: %q", data)
	}

	// A newer version is refused rather than overwritten or misread.
	newer := `{"version":2,"records":[]}`
	if err := os.WriteFile(path, []byte(newer), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveHooks(root, []HookRecord{{
		Key:    HookKey{Root: root, Source: "project", ID: "x"},
		Review: &HookReview{Approved: true},
	}}); err == nil {
		t.Fatal("SaveHooks overwrote a newer store")
	}
	if _, err := store.Hooks(root); err == nil {
		t.Fatal("Hooks read a newer store without error")
	}
	data, _ = os.ReadFile(path)
	if string(data) != newer {
		t.Fatalf("newer store was rewritten: %q", data)
	}
}

func TestHookSessionExpiry(t *testing.T) {
	s := NewHookSession()
	key := HookKey{Root: "/repo", Source: "project", ID: "a"}
	review := HookReview{Fingerprint: "fp", Approved: true}
	if err := s.Decide(map[HookKey]HookReview{key: review}); err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if got, ok := s.Lookup(key); !ok || !got.Approved || got.Fingerprint != "fp" {
		t.Fatalf("Lookup = %+v, %v", got, ok)
	}
	s.Close()
	if _, ok := s.Lookup(key); ok {
		t.Fatal("closed session still returns a decision")
	}
	if err := s.Decide(map[HookKey]HookReview{key: review}); !errors.Is(err, ErrHookSessionClosed) {
		t.Fatalf("Decide after close = %v, want ErrHookSessionClosed", err)
	}
}
