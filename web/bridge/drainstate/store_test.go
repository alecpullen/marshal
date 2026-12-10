package drainstate

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// storeTime is the fixed clock every record in this test carries. The store
// never reads the clock itself: a transition's timestamps are the caller's,
// which is what makes a durable record reproducible in a test.
var storeTime = time.Date(2026, 12, 10, 9, 30, 0, 0, time.UTC)

func seedRecord(instance, phase string) Record {
	return Record{
		InstanceID:   instance,
		RequestID:    "req-1",
		SourceBootID: "boot-1",
		Target:       Pair{ID: "pair-new", Version: "1.4.0", Digest: "sha256:d1", HostDigest: "sha256:d2"},
		Previous:     Pair{ID: "pair-old", Version: "1.3.0", Digest: "sha256:d3", HostDigest: "sha256:d4"},
		RequestedAt:  storeTime,
		UpdatedAt:    storeTime,
		Phase:        phase,
	}
}

// recordDiff lists the fields on which got and want disagree, so a failed
// round trip names the field instead of printing two structs.
func recordDiff(got, want Record) []string {
	var bad []string
	note := func(field string, g, w any) {
		if fmt.Sprint(g) != fmt.Sprint(w) {
			bad = append(bad, fmt.Sprintf("%s: got %v, want %v", field, g, w))
		}
	}
	note("schema", got.Schema, want.Schema)
	note("revision", got.Revision, want.Revision)
	note("instance", got.InstanceID, want.InstanceID)
	note("request", got.RequestID, want.RequestID)
	note("predecessor", got.PredecessorID, want.PredecessorID)
	note("boot", got.SourceBootID, want.SourceBootID)
	note("target", got.Target, want.Target)
	note("previous", got.Previous, want.Previous)
	note("phase", got.Phase, want.Phase)
	note("launchAttempt", got.LaunchAttempt, want.LaunchAttempt)
	note("suppressedTarget", got.SuppressedTarget, want.SuppressedTarget)
	note("error", got.Error, want.Error)
	// A reloaded record's Location is not the one the caller built it with, so
	// timestamps are compared as instants.
	if !got.RequestedAt.Equal(want.RequestedAt) {
		bad = append(bad, fmt.Sprintf("requestedAt: got %s, want %s", got.RequestedAt, want.RequestedAt))
	}
	if !got.UpdatedAt.Equal(want.UpdatedAt) {
		bad = append(bad, fmt.Sprintf("updatedAt: got %s, want %s", got.UpdatedAt, want.UpdatedAt))
	}
	return bad
}

func mustLoad(t *testing.T, s *Store) Record {
	t.Helper()
	rec, err := s.Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	return rec
}

func mustSave(t *testing.T, s *Store, previous uint64, rec Record) {
	t.Helper()
	if err := s.CompareAndSave(previous, rec); err != nil {
		t.Fatalf("save revision %d: %v", previous+1, err)
	}
}

// assertNoTemp fails when a refused write left its scratch file behind.
func assertNoTemp(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("refused write left %s behind", e.Name())
		}
	}
}

func TestDrainStoreTransitions(t *testing.T) {
	t.Run("reopen", func(t *testing.T) {
		dir := t.TempDir()
		s := New(dir, "inst-a")
		rec := seedRecord("inst-a", PhaseInstalling)
		rec.PredecessorID = "req-0"
		rec.LaunchAttempt = true
		rec.SuppressedTarget = "pair-old"
		mustSave(t, s, 0, rec)

		info, err := os.Stat(s.recordPath())
		if err != nil {
			t.Fatalf("stat record: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("record mode %o, want 600: the record is private daemon state", perm)
		}

		want := rec
		want.Schema, want.Revision = SchemaVersion, 1
		got := mustLoad(t, New(dir, "inst-a"))
		if bad := recordDiff(got, want); len(bad) != 0 {
			t.Fatalf("reopened record disagrees with what was committed: %s", strings.Join(bad, "; "))
		}
	})

	t.Run("one writer per revision", func(t *testing.T) {
		dir := t.TempDir()
		mustSave(t, New(dir, "inst-a"), 0, seedRecord("inst-a", PhaseInstalling))

		const writers = 8
		errs := make([]error, writers)
		ids := make([]string, writers)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := 0; i < writers; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				rec := seedRecord("inst-a", PhaseDraining)
				rec.RequestID = fmt.Sprintf("req-%d", i)
				ids[i] = rec.RequestID
				<-start
				errs[i] = New(dir, "inst-a").CompareAndSave(1, rec)
			}(i)
		}
		close(start)
		wg.Wait()

		won, conflicts := -1, 0
		for i, err := range errs {
			switch {
			case err == nil:
				if won >= 0 {
					t.Fatalf("writers %d and %d both advanced revision 1", won, i)
				}
				won = i
			case errors.Is(err, ErrRevisionConflict):
				conflicts++
			default:
				t.Fatalf("writer %d: unexpected error: %v", i, err)
			}
		}
		if won < 0 {
			t.Fatal("no writer advanced revision 1")
		}
		if conflicts != writers-1 {
			t.Fatalf("%d writers were refused, want %d", conflicts, writers-1)
		}
		got := mustLoad(t, New(dir, "inst-a"))
		if got.Revision != 2 {
			t.Fatalf("revision %d after one committed transition, want 2", got.Revision)
		}
		if got.RequestID != ids[won] {
			t.Fatalf("record carries request %q, want the winner's %q", got.RequestID, ids[won])
		}
	})

	t.Run("file sync failure commits nothing", func(t *testing.T) {
		dir := t.TempDir()
		mustSave(t, New(dir, "inst-a"), 0, seedRecord("inst-a", PhaseInstalling))

		broken := New(dir, "inst-a")
		broken.ops.syncFile = func(*os.File) error { return errors.New("injected file sync failure") }
		err := broken.CompareAndSave(1, seedRecord("inst-a", PhaseDraining))
		if err == nil {
			t.Fatal("a record whose file could not be synced was acknowledged")
		}
		if !strings.Contains(err.Error(), "injected file sync failure") {
			t.Fatalf("error does not name the failure it hit: %v", err)
		}
		if errors.Is(err, ErrIndeterminate) {
			t.Fatalf("a failure before the rename cannot have committed: %v", err)
		}
		got := mustLoad(t, New(dir, "inst-a"))
		if got.Revision != 1 || got.Phase != PhaseInstalling {
			t.Fatalf("record is revision %d phase %q, want the committed revision 1 installing", got.Revision, got.Phase)
		}
		assertNoTemp(t, dir)
	})

	t.Run("rename failure commits nothing", func(t *testing.T) {
		dir := t.TempDir()
		mustSave(t, New(dir, "inst-a"), 0, seedRecord("inst-a", PhaseInstalling))

		broken := New(dir, "inst-a")
		broken.ops.rename = func(string, string) error { return errors.New("injected rename failure") }
		err := broken.CompareAndSave(1, seedRecord("inst-a", PhaseDraining))
		if err == nil {
			t.Fatal("a record whose rename failed was acknowledged")
		}
		if !strings.Contains(err.Error(), "injected rename failure") {
			t.Fatalf("error does not name the failure it hit: %v", err)
		}
		if errors.Is(err, ErrIndeterminate) {
			t.Fatalf("a rename that returned an error did not install the record: %v", err)
		}
		got := mustLoad(t, New(dir, "inst-a"))
		if got.Revision != 1 || got.Phase != PhaseInstalling {
			t.Fatalf("record is revision %d phase %q, want the committed revision 1 installing", got.Revision, got.Phase)
		}
		assertNoTemp(t, dir)
	})

	t.Run("directory sync failure is indeterminate", func(t *testing.T) {
		dir := t.TempDir()
		mustSave(t, New(dir, "inst-a"), 0, seedRecord("inst-a", PhaseInstalling))

		broken := New(dir, "inst-a")
		broken.ops.syncDir = func(string) error { return errors.New("injected directory sync failure") }
		err := broken.CompareAndSave(1, seedRecord("inst-a", PhaseDraining))
		if !errors.Is(err, ErrIndeterminate) {
			t.Fatalf("directory sync failure = %v, want an indeterminate error", err)
		}
		if !strings.Contains(err.Error(), "revision 2") {
			t.Fatalf("indeterminate error does not name the revision to reconcile: %v", err)
		}
		// The rename landed, so the record a reader sees is the complete new
		// one; only its durability is in doubt.
		committed := mustLoad(t, New(dir, "inst-a"))
		if committed.Revision != 2 || committed.Phase != PhaseDraining {
			t.Fatalf("record is revision %d phase %q, want revision 2 draining", committed.Revision, committed.Phase)
		}
		// Reconciling the committed revision lets the next transition proceed.
		mustSave(t, New(dir, "inst-a"), 2, seedRecord("inst-a", PhaseWithdrawing))
	})

	t.Run("truncated journal", func(t *testing.T) {
		dir := t.TempDir()
		s := New(dir, "inst-a")
		mustSave(t, s, 0, seedRecord("inst-a", PhaseInstalling))
		data, err := os.ReadFile(s.recordPath())
		if err != nil {
			t.Fatalf("read record: %v", err)
		}
		if err := os.WriteFile(s.recordPath(), data[:len(data)/2], 0o600); err != nil {
			t.Fatalf("truncate record: %v", err)
		}
		if _, err := New(dir, "inst-a").Load(); !errors.Is(err, ErrRecovery) {
			t.Fatalf("truncated record = %v, want a recovery error", err)
		}
		// A writer must not mistake an unreadable journal for an empty one.
		if err := New(dir, "inst-a").CompareAndSave(1, seedRecord("inst-a", PhaseDraining)); !errors.Is(err, ErrRecovery) {
			t.Fatalf("writing over a truncated record = %v, want a recovery error", err)
		}
	})

	t.Run("unknown schema", func(t *testing.T) {
		dir := t.TempDir()
		s := New(dir, "inst-a")
		body := `{"schema":99,"revision":4,"instanceId":"inst-a","phase":"draining"}`
		if err := os.WriteFile(s.recordPath(), []byte(body), 0o600); err != nil {
			t.Fatalf("write record: %v", err)
		}
		if _, err := New(dir, "inst-a").Load(); !errors.Is(err, ErrRecovery) {
			t.Fatalf("unknown schema = %v, want a recovery error", err)
		}
		if err := New(dir, "inst-a").CompareAndSave(4, seedRecord("inst-a", PhaseActivating)); !errors.Is(err, ErrRecovery) {
			t.Fatalf("writing over an unknown schema = %v, want a recovery error", err)
		}
	})

	t.Run("named instances do not share a record", func(t *testing.T) {
		dir := t.TempDir()
		a, b := New(dir, "inst-a"), New(dir, "inst-b")
		if a.recordPath() == b.recordPath() {
			t.Fatalf("two instances share the record path %s", a.recordPath())
		}
		mustSave(t, a, 0, seedRecord("inst-a", PhaseInstalling))

		other := seedRecord("inst-b", PhaseInstalling)
		other.RequestID = "req-b"
		mustSave(t, b, 0, other)
		next := seedRecord("inst-b", PhaseDraining)
		next.RequestID = "req-b2"
		mustSave(t, b, 1, next)

		gota, gotb := mustLoad(t, New(dir, "inst-a")), mustLoad(t, New(dir, "inst-b"))
		if gota.Revision != 1 || gota.Phase != PhaseInstalling || gota.RequestID != "req-1" {
			t.Fatalf("instance a is revision %d phase %q request %q, want 1 installing req-1", gota.Revision, gota.Phase, gota.RequestID)
		}
		if gotb.Revision != 2 || gotb.Phase != PhaseDraining || gotb.RequestID != "req-b2" {
			t.Fatalf("instance b is revision %d phase %q request %q, want 2 draining req-b2", gotb.Revision, gotb.Phase, gotb.RequestID)
		}

		// One instance's store may not write another instance's record.
		if err := a.CompareAndSave(1, seedRecord("inst-b", PhaseActive)); err == nil {
			t.Fatal("a store wrote another instance's record")
		}
		if got := mustLoad(t, New(dir, "inst-b")); got.Revision != 2 {
			t.Fatalf("instance b moved to revision %d on a foreign write", got.Revision)
		}
	})

	t.Run("only genuine absence is no record", func(t *testing.T) {
		dir := t.TempDir()
		s := New(dir, "inst-a")
		if _, err := s.Load(); !errors.Is(err, ErrNoRecord) {
			t.Fatalf("empty store = %v, want ErrNoRecord", err)
		}
		if err := s.CompareAndSave(1, seedRecord("inst-a", PhaseDraining)); !errors.Is(err, ErrRevisionConflict) {
			t.Fatalf("advancing an absent record = %v, want a conflict", err)
		}
		if _, err := s.Load(); !errors.Is(err, ErrNoRecord) {
			t.Fatalf("a refused advance created a record: %v", err)
		}

		// A path that exists but cannot be read is a recovery error, never the
		// absence of a record.
		blocked := New(t.TempDir(), "inst-a")
		if err := os.MkdirAll(blocked.recordPath(), 0o700); err != nil {
			t.Fatalf("make unreadable record path: %v", err)
		}
		if _, err := blocked.Load(); !errors.Is(err, ErrRecovery) {
			t.Fatalf("unreadable record = %v, want a recovery error", err)
		}
		if err := blocked.CompareAndSave(0, seedRecord("inst-a", PhaseInstalling)); !errors.Is(err, ErrRecovery) {
			t.Fatalf("writing over an unreadable record = %v, want a recovery error", err)
		}

		// An existing record is never clobbered from revision 0, and an empty
		// instance ID is filled in from the store.
		first := seedRecord("", PhaseInstalling)
		mustSave(t, s, 0, first)
		if got := mustLoad(t, New(dir, "inst-a")); got.InstanceID != "inst-a" {
			t.Fatalf("record instance %q, want the store's inst-a", got.InstanceID)
		}
		if err := s.CompareAndSave(0, seedRecord("inst-a", PhaseDraining)); !errors.Is(err, ErrRevisionConflict) {
			t.Fatalf("overwrite from revision 0 = %v, want a conflict", err)
		}
	})

	t.Run("every phase round-trips", func(t *testing.T) {
		dir := t.TempDir()
		s := New(dir, "inst-a")
		phases := []string{
			PhaseInstalling, PhaseDraining, PhaseTargetChanged, PhaseWithdrawing,
			PhaseWithdrawn, PhaseActivating, PhaseActive, PhaseFailed, PhaseOverridden,
		}
		for i, phase := range phases {
			mustSave(t, s, uint64(i), seedRecord("inst-a", phase))
			if got := mustLoad(t, New(dir, "inst-a")); got.Phase != phase {
				t.Fatalf("phase %q loaded as %q", phase, got.Phase)
			}
			if got := mustLoad(t, s); got.Revision != uint64(i+1) {
				t.Fatalf("phase %q at revision %d, want %d", phase, got.Revision, i+1)
			}
		}
	})

	t.Run("unknown phase is refused", func(t *testing.T) {
		dir := t.TempDir()
		s := New(dir, "inst-a")
		if err := s.CompareAndSave(0, seedRecord("inst-a", "retiring")); err == nil {
			t.Fatal("an unknown phase was persisted")
		}
		if _, err := New(dir, "inst-a").Load(); !errors.Is(err, ErrNoRecord) {
			t.Fatalf("a refused phase wrote a record: %v", err)
		}
	})
}

// TestDrainStoreLock holds the compare-and-replace lock to the one thing it is for:
// exactly one writer of an instance's record at a time, across the stale break that
// keeps a crashed daemon from locking itself out for good.
func TestDrainStoreLock(t *testing.T) {
	t.Run("release leaves a lock another writer has taken", func(t *testing.T) {
		s := New(t.TempDir(), "inst-a")
		release, err := s.acquire()
		if err != nil {
			t.Fatalf("acquire: %v", err)
		}
		held, err := os.ReadFile(s.lockPath())
		if err != nil {
			t.Fatalf("read the lock this process holds: %v", err)
		}
		token := strings.TrimSpace(string(held))

		// Another writer breaks the lock as stale and takes it: the file now carries
		// that writer's token, and the original holder must not remove it — removing it
		// would admit a third writer beside the second.
		if err := os.Remove(s.lockPath()); err != nil {
			t.Fatalf("break the lock as stale: %v", err)
		}
		if err := os.WriteFile(s.lockPath(), []byte("another-writer\n"), 0o600); err != nil {
			t.Fatalf("take the lock over: %v", err)
		}
		release()
		got, err := os.ReadFile(s.lockPath())
		if err != nil {
			t.Fatalf("the previous holder removed the next holder's lock: %v", err)
		}
		if strings.TrimSpace(string(got)) != "another-writer" {
			t.Fatalf("lock token = %q, want the next holder's", strings.TrimSpace(string(got)))
		}
		// A repeated release with the original token is just as harmless.
		s.release(token)
		if _, err := os.Stat(s.lockPath()); err != nil {
			t.Fatalf("a repeated release removed the next holder's lock: %v", err)
		}
	})

	t.Run("release leaves a lock it cannot read", func(t *testing.T) {
		s := New(t.TempDir(), "inst-a")
		if err := os.WriteFile(s.lockPath(), []byte("mine\n"), 0o600); err != nil {
			t.Fatalf("write the lock: %v", err)
		}
		read := s.ops.readFile
		s.ops.readFile = func(name string) ([]byte, error) {
			if name == s.lockPath() {
				return nil, errors.New("read the lock: input/output error")
			}
			return read(name)
		}
		s.release("mine")
		// The lock may be somebody else's by now, and this holder cannot prove
		// otherwise: it is left for the stale break rather than removed blind.
		if _, err := os.Stat(s.lockPath()); err != nil {
			t.Fatalf("a lock that could not be read was removed: %v", err)
		}
	})

	t.Run("a stale lock is broken and taken", func(t *testing.T) {
		s := New(t.TempDir(), "inst-a")
		if err := os.WriteFile(s.lockPath(), []byte("dead-holder\n"), 0o600); err != nil {
			t.Fatalf("write the abandoned lock: %v", err)
		}
		abandoned := time.Now().Add(-2 * lockStale)
		if err := os.Chtimes(s.lockPath(), abandoned, abandoned); err != nil {
			t.Fatalf("age the abandoned lock: %v", err)
		}
		release, err := s.acquire()
		if err != nil {
			t.Fatalf("acquire did not break a stale lock: %v", err)
		}
		held, err := os.ReadFile(s.lockPath())
		if err != nil {
			t.Fatalf("read the lock after the break: %v", err)
		}
		if strings.TrimSpace(string(held)) == "dead-holder" {
			t.Fatal("the stale lock's token is still there: the lock was not taken")
		}
		release()
		if _, err := os.Stat(s.lockPath()); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("release left its own lock behind: %v", err)
		}
	})
}
