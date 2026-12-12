package acp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"marshal/internal/db"
)

// cachedDB holds an open database handle and the time it was opened so
// that perCwdLister can detect staleness and re-open. refs counts the queries
// running on it: a handle that goes stale while one is in flight is retired
// and closed only when the last of them releases it, never under a running
// query.
type cachedDB struct {
	cwd    string
	db     *db.DB
	opened time.Time
	refs   int
	dead   bool
	closed bool
}

// perCwdLister implements SessionLister by caching per-cwd database
// handles with a TTL. ListSessions never creates the database; it
// returns an empty result if the file does not exist. DeleteSession is
// the only path that creates the directory and opens the DB.
type perCwdLister struct {
	mu    sync.Mutex
	cache map[string]*cachedDB
	ttl   time.Duration
}

func newPerCwdLister() *perCwdLister {
	return &perCwdLister{
		cache: make(map[string]*cachedDB),
		ttl:   30 * time.Second,
	}
}

// acquire returns the cached handle for cwd with one reference held, opening
// the database when there is no handle within the TTL. Every call must be
// paired with release.
//
// The whole check/open/store runs under l.mu. Opens are rare (TTL-cached),
// and the single lock removes both hazards of the old two-mutex scheme:
// the self-deadlock on TTL expiry (re-locking a held entry mutex) and the
// unsynchronized read of a handle another goroutine could be closing.
func (l *perCwdLister) acquire(cwd string) (*cachedDB, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if entry, ok := l.cache[cwd]; ok {
		if time.Since(entry.opened) < l.ttl {
			entry.refs++
			return entry, nil
		}
		// Stale: retire it now, close it when its queries are done. Closing it
		// here would pull the handle out from under a ListSessions that already
		// holds it.
		entry.dead = true
		delete(l.cache, cwd)
		l.closeIfIdleLocked(entry)
	}

	path := db.Path(cwd)
	d, err := db.Open(path)
	if err != nil {
		return nil, err
	}
	if err := d.Migrate(); err != nil {
		_ = d.Close()
		return nil, err
	}
	entry := &cachedDB{cwd: cwd, db: d, opened: time.Now(), refs: 1}
	l.cache[cwd] = entry
	return entry, nil
}

// release drops one reference on a handle acquire returned, closing a retired
// one once nothing is using it any more.
func (l *perCwdLister) release(entry *cachedDB) {
	if entry == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	entry.refs--
	l.closeIfIdleLocked(entry)
}

// closeIfIdleLocked closes a retired handle whose last reference is gone. A
// handle with a query still running is left open: release closes it when that
// query finishes. Callers hold l.mu.
func (l *perCwdLister) closeIfIdleLocked(entry *cachedDB) {
	if entry == nil || entry.refs > 0 || !entry.dead || entry.closed {
		return
	}
	entry.closed = true
	_ = entry.db.Close()
}

// ListSessions returns an empty list without opening or creating the
// database if the per-cwd database file does not exist. Otherwise it
// uses the cached (or freshly opened) handle.
func (l *perCwdLister) ListSessions(ctx context.Context, cwd, cursor string, limit int) ([]db.SessionEntry, string, error) {
	path := db.Path(cwd)
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return nil, "", nil // empty list, no error
	}
	d, err := l.acquire(cwd)
	if err != nil {
		return nil, "", err
	}
	defer l.release(d)
	return d.db.ListSessions(ctx, cwd, cursor, limit)
}

// DeleteSession creates the directory if necessary, opens (or reuses)
// the cached database handle, and deletes the session.
func (l *perCwdLister) DeleteSession(ctx context.Context, cwd, sessionID string) (bool, error) {
	path := db.Path(cwd)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	d, err := l.acquire(cwd)
	if err != nil {
		return false, err
	}
	defer l.release(d)
	return d.db.DeleteSession(ctx, sessionID)
}

// Close closes all cached database handles and clears the cache. It is
// idempotent: calling Close with an already-empty cache returns nil. A handle
// a query is still running on is retired here and closed by that query's
// release, so Close never pulls a descriptor out from under a running query.
func (l *perCwdLister) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	var errs []error
	for cwd, entry := range l.cache {
		entry.dead = true
		delete(l.cache, cwd)
		if entry.refs > 0 || entry.closed {
			continue
		}
		entry.closed = true
		if err := entry.db.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close db for %s: %w", cwd, err))
		}
	}
	return errors.Join(errs...)
}
