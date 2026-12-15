package acp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"marshal/internal/db"
)

func TestPerCwdListerRealDB(t *testing.T) {
	root := t.TempDir()
	absCwd, err := filepath.Abs(root)
	if err != nil {
		t.Fatalf("abs: %v", err)
	}

	// Seed a real per-cwd DB exactly as StartRuntime would.
	if err := os.MkdirAll(filepath.Join(absCwd, ".marshal"), 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	d, err := db.Open(filepath.Join(absCwd, ".marshal", "marshal.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := d.Migrate(); err != nil {
		_ = d.Close()
		t.Fatalf("migrate: %v", err)
	}
	pid, err := d.GetOrCreateProject(absCwd, "project")
	if err != nil {
		_ = d.Close()
		t.Fatalf("project: %v", err)
	}
	t0 := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	if err := d.CreateSession("sess_alpha", pid, "Alpha", t0.Add(time.Hour)); err != nil {
		_ = d.Close()
		t.Fatalf("create: %v", err)
	}
	if _, err := d.SaveMessage("sess_alpha", "user", "hi", "plain", t0.Add(2*time.Hour), "", 0, false, 0); err != nil {
		_ = d.Close()
		t.Fatalf("save: %v", err)
	}
	if err := d.Close(); err != nil {
		t.Fatalf("seed close: %v", err)
	}

	// The lister must open, list, and close per call.
	l := newPerCwdLister()
	got, next, err := l.ListSessions(context.Background(), absCwd, "", 0)
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if next != "" {
		t.Fatalf("nextCursor = %q, want empty", next)
	}
	if len(got) != 1 || got[0].SessionID != "sess_alpha" {
		t.Fatalf("got = %+v", got)
	}
	if got[0].Cwd != absCwd {
		t.Fatalf("cwd = %q", got[0].Cwd)
	}
	if got[0].Title != "Alpha" {
		t.Fatalf("title = %q", got[0].Title)
	}
	if got[0].MessageCount != 1 {
		t.Fatalf("messageCount = %d", got[0].MessageCount)
	}
}

func TestPerCwdListerDeleteSession(t *testing.T) {
	root := t.TempDir()
	absCwd, err := filepath.Abs(root)
	if err != nil {
		t.Fatalf("abs: %v", err)
	}

	// Seed a real per-cwd DB with a session to delete.
	if err := os.MkdirAll(filepath.Join(absCwd, ".marshal"), 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	d, err := db.Open(filepath.Join(absCwd, ".marshal", "marshal.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := d.Migrate(); err != nil {
		_ = d.Close()
		t.Fatalf("migrate: %v", err)
	}
	pid, err := d.GetOrCreateProject(absCwd, "project")
	if err != nil {
		_ = d.Close()
		t.Fatalf("project: %v", err)
	}
	t0 := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	if err := d.CreateSession("sess_lister_delete", pid, "Delete Me", t0.Add(time.Hour)); err != nil {
		_ = d.Close()
		t.Fatalf("create: %v", err)
	}
	if err := d.Close(); err != nil {
		t.Fatalf("seed close: %v", err)
	}

	l := newPerCwdLister()
	existed, err := l.DeleteSession(context.Background(), absCwd, "sess_lister_delete")
	if err != nil {
		t.Fatalf("DeleteSession (first call): %v", err)
	}
	if !existed {
		t.Fatal("existed=false, want true")
	}

	// Second call must be idempotent (no error, existed=false).
	existed, err = l.DeleteSession(context.Background(), absCwd, "sess_lister_delete")
	if err != nil {
		t.Fatalf("DeleteSession (second call): %v", err)
	}
	if existed {
		t.Fatal("existed=true, want false (idempotent)")
	}
}

// TestListSessionsDoesNotCreateDatabase reproduces F-POL-63: a list
// request against a non-existent project dir must NOT create the
// database file.
func TestPerCwdListerCloseClosesAllCachedDBs(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, ".marshal"), 0o755); err != nil {
		t.Fatal(err)
	}
	l := newPerCwdLister()
	// Open a DB to populate the cache.
	d, err := l.acquire(tmp)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	l.release(d)

	// Close should close all cached DBs and clear the cache.
	if err := l.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// The cache should now be empty — acquiring again returns a fresh handle.
	d2, err := l.acquire(tmp)
	if err != nil {
		t.Fatalf("acquire after Close: %v", err)
	}
	defer l.release(d2)
	if d.db == d2.db {
		t.Fatal("expected a fresh *db.DB after Close, got the same (closed) handle")
	}
	_ = l.Close()
}

func TestListSessionsDoesNotCreateDatabase(t *testing.T) {
	tmp := t.TempDir()
	l := newPerCwdLister()
	_, _, err := l.ListSessions(context.Background(), tmp, "", 10)
	if err != nil {
		t.Fatalf("ListSessions error: %v", err)
	}
	dbPath := filepath.Join(tmp, ".marshal", "marshal.db")
	if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
		t.Errorf("ListSessions created %q (should not)", dbPath)
	}
}

// TestListSessionsCachesDatabase reproduces F-POL-66: two consecutive
// list requests share the same DB handle. It runs against a real seeded
// database so the returned session proves the cached handle is usable.
func TestListSessionsCachesDatabase(t *testing.T) {
	root := t.TempDir()
	absCwd, err := filepath.Abs(root)
	if err != nil {
		t.Fatalf("abs: %v", err)
	}

	// Seed a real per-cwd DB exactly as StartRuntime would.
	if err := os.MkdirAll(filepath.Join(absCwd, ".marshal"), 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	d, err := db.Open(filepath.Join(absCwd, ".marshal", "marshal.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := d.Migrate(); err != nil {
		_ = d.Close()
		t.Fatalf("migrate: %v", err)
	}
	pid, err := d.GetOrCreateProject(absCwd, "project")
	if err != nil {
		_ = d.Close()
		t.Fatalf("project: %v", err)
	}
	t0 := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	if err := d.CreateSession("sess_alpha", pid, "Alpha", t0.Add(time.Hour)); err != nil {
		_ = d.Close()
		t.Fatalf("create: %v", err)
	}
	if err := d.Close(); err != nil {
		t.Fatalf("seed close: %v", err)
	}

	l := newPerCwdLister()
	t.Cleanup(func() { _ = l.Close() })

	// First call opens and caches the DB.
	got, _, err := l.ListSessions(context.Background(), absCwd, "", 10)
	if err != nil {
		t.Fatalf("first ListSessions: %v", err)
	}
	if len(got) != 1 || got[0].SessionID != "sess_alpha" {
		t.Fatalf("first list got = %+v, want the seeded sess_alpha", got)
	}

	l.mu.Lock()
	first := l.cache[absCwd]
	l.mu.Unlock()
	if first == nil || first.db == nil {
		t.Fatal("first ListSessions did not cache a DB handle")
	}

	// Second call must reuse the cached handle and return the session.
	got, _, err = l.ListSessions(context.Background(), absCwd, "", 10)
	if err != nil {
		t.Fatalf("second ListSessions: %v", err)
	}
	if len(got) != 1 || got[0].SessionID != "sess_alpha" {
		t.Fatalf("second list got = %+v, want the seeded sess_alpha", got)
	}

	l.mu.Lock()
	second := l.cache[absCwd]
	l.mu.Unlock()
	if second == nil || second.db == nil {
		t.Fatal("second ListSessions did not leave a DB handle cached")
	}
	if second.db != first.db {
		t.Fatal("second ListSessions opened a new DB handle, want the cached one")
	}
}

func TestPerCwdListerFreshCwdReturnsEmpty(t *testing.T) {
	root := t.TempDir()
	absCwd, err := filepath.Abs(root)
	if err != nil {
		t.Fatalf("abs: %v", err)
	}
	// No .marshal directory — fresh cwd with no prior sessions.
	l := newPerCwdLister()
	got, next, err := l.ListSessions(context.Background(), absCwd, "", 0)
	if err != nil {
		t.Fatalf("ListSessions on fresh cwd: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("got %d sessions, want 0: %+v", len(got), got)
	}
	if next != "" {
		t.Fatalf("nextCursor = %q, want empty", next)
	}
}

// TestPerCwdListerTTLExpiryReopens exercises the stale-entry path. Pre-fix
// this deadlocked: getOrOpen re-locked a mutex the same goroutine already
// held via defer.
func TestPerCwdListerTTLExpiryReopens(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, ".marshal"), 0o755); err != nil {
		t.Fatal(err)
	}
	l := newPerCwdLister()
	l.ttl = 20 * time.Millisecond

	d1, err := l.acquire(tmp)
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	l.release(d1)
	time.Sleep(40 * time.Millisecond)
	d2, err := l.acquire(tmp)
	if err != nil {
		t.Fatalf("second acquire after TTL: %v", err)
	}
	defer l.release(d2)
	if d1.db == d2.db {
		t.Fatal("expected a fresh *db.DB after TTL expiry, got the stale cached handle")
	}
}

// TestPerCwdListerConcurrentGetOrOpen hammers acquire from many goroutines
// with an instantly-expiring TTL to force the close/reopen path. Run with
// -race: pre-fix the double-check loser read existing.db lock-free.
func TestPerCwdListerConcurrentGetOrOpen(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, ".marshal"), 0o755); err != nil {
		t.Fatal(err)
	}
	l := newPerCwdLister()
	l.ttl = time.Nanosecond // every call takes the stale/reopen path

	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d, err := l.acquire(tmp)
			if err != nil {
				errs <- err
				return
			}
			if d == nil || d.db == nil {
				errs <- errors.New("acquire returned nil db")
				return
			}
			l.release(d)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent acquire: %v", err)
	}
}

// TestPerCwdListerTTLExpiryDoesNotCloseInFlightQuery: a handle that goes stale
// while a query is running on it is retired, not closed. Closing it at expiry
// would pull the database out from under the query, which then fails with
// "database is closed" instead of answering.
func TestPerCwdListerTTLExpiryDoesNotCloseInFlightQuery(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, ".marshal"), 0o755); err != nil {
		t.Fatal(err)
	}
	l := newPerCwdLister()
	l.ttl = 10 * time.Millisecond

	// The query's own handle, still in flight.
	inFlight, err := l.acquire(tmp)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}

	// Another caller finds it stale and opens a fresh one; the handle above is
	// retired here but must stay open while it is in use.
	time.Sleep(20 * time.Millisecond)
	fresh, err := l.acquire(tmp)
	if err != nil {
		t.Fatalf("acquire after TTL: %v", err)
	}
	if fresh.db == inFlight.db {
		t.Fatal("the expired handle was reused, so nothing exercised the retirement path")
	}
	l.release(fresh)

	// The query that was already running still answers.
	if _, _, err := inFlight.db.ListSessions(context.Background(), tmp, "", 10); err != nil {
		t.Fatalf("the in-flight query failed after the handle expired: %v", err)
	}

	// Releasing it closes the retired handle.
	l.release(inFlight)
	if !inFlight.closed {
		t.Error("the retired handle was not closed once its last query released it")
	}
}
