package oauthworker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// LeaseFile is the lock file, in the data dir, held by the one process that
// refreshes OAuth tokens. One holder at a time keeps the TUI, a fleet agent
// and a webbridge child from refreshing the same token concurrently.
const LeaseFile = "oauth-refresh.lock"

// TryLease tries to take the refresh lease in dataDir without blocking.
//
// held is false, with a nil error, when another holder has it. Any other
// failure (the file cannot be opened, or the platform has no lock binding) is
// returned as err, and the caller decides whether to refresh without the
// lease. release is non-nil only when held is true; it is safe to call more
// than once.
func TryLease(dataDir string) (release func(), held bool, err error) {
	// A first run may have no data dir yet; the lease goes in one either way.
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, false, fmt.Errorf("create oauth lease dir: %w", err)
	}
	f, err := os.OpenFile(filepath.Join(dataDir, LeaseFile), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, fmt.Errorf("open oauth lease: %w", err)
	}
	ok, err := tryFlock(f)
	if err != nil {
		_ = f.Close()
		return nil, false, fmt.Errorf("lock oauth lease: %w", err)
	}
	if !ok {
		_ = f.Close()
		return nil, false, nil
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			_ = releaseFlock(f)
			_ = f.Close()
		})
	}, true, nil
}

// renewalPoll is how often HoldRenewal tries the lock while another process
// holds it.
const renewalPoll = 50 * time.Millisecond

// HoldRenewal waits for the lock on one sign-in's renewal, a file in dir named
// for key, and returns its release. It is not the refresh lease: that one is
// held for a process's whole life. On a platform with no lock binding it is an
// error at once.
//
// The lock file is named for the first 16 hex digits of the key's sha256, so
// no entry name is on disk and two sign-ins never share a lock. The release is
// safe to call more than once.
func HoldRenewal(ctx context.Context, dir, key string) (release func(), err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create oauth renewal dir: %w", err)
	}
	sum := sha256.Sum256([]byte(key))
	name := "oauth-renew-" + hex.EncodeToString(sum[:])[:16] + ".lock"
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open oauth renewal lock: %w", err)
	}
	for {
		ok, lockErr := tryFlock(f)
		if lockErr != nil {
			_ = f.Close()
			return nil, fmt.Errorf("lock oauth renewal: %w", lockErr)
		}
		if ok {
			break
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, ctx.Err()
		case <-time.After(renewalPoll):
		}
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			_ = releaseFlock(f)
			_ = f.Close()
		})
	}, nil
}
