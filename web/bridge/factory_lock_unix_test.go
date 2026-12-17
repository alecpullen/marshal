//go:build linux || darwin

package bridge

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestFactoryStoreReopensOverADeadOwnersLockFile proves a store left locked by
// a process that is gone reopens. Recovering what a crash interrupted is this
// store's reason to exist, and refusing to start would silently disable that
// recovery until somebody deleted a file from the state directory by hand. The
// kernel released the flock when that process exited, so the next opener takes
// the effect over from the dead owner's lock, and one log line names the
// takeover to the operator.
func TestFactoryStoreReopensOverADeadOwnersLockFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "factory")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	lockPath := filepath.Join(dir, "owner.lock")
	note := factoryLockContent(exitedProcessPID(t), []byte(strings.Repeat("a", 32)))
	if err := os.WriteFile(lockPath, []byte(note), 0600); err != nil {
		t.Fatal(err)
	}

	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatalf("open over a dead owner's lock file: %v", err)
	}
	if _, err := s.Create(factoryReq(), time.Now()); err != nil {
		t.Fatalf("create after reopening: %v", err)
	}
	if got := logs.String(); strings.Count(got, "took over the factory store lock") != 1 {
		t.Fatalf("the takeover was not logged once: %s", got)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if lockHeld(t, lockPath) {
		t.Fatal("close left the lock held")
	}
	if info, err := os.Stat(lockPath); err != nil || info.Size() != 0 {
		t.Fatal("close did not empty the lock file's note")
	}
}
