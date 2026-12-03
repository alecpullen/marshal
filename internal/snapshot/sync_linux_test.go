//go:build linux

package snapshot

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// The Linux writeout is a hint and the barrier is the guarantee: a batch of
// written files goes through writeoutSync and one fullBarrier without error, the
// directory writeout is a no-op the barrier makes up for, and a barrier that
// cannot run fails instead of reporting success.
func TestLinuxBatchedDurabilityPrimitives(t *testing.T) {
	dir := t.TempDir()
	var last string
	for i := 0; i < 50; i++ {
		last = filepath.Join(dir, fmt.Sprintf("obj%02d", i))
		f, err := os.Create(last)
		if err != nil {
			t.Fatalf("create: %v", err)
		}
		if _, err := f.WriteString("content\n"); err != nil {
			t.Fatalf("write: %v", err)
		}
		if err := writeoutSync(f); err != nil {
			t.Fatalf("writeoutSync: %v", err)
		}
		if err := f.Close(); err != nil {
			t.Fatalf("close: %v", err)
		}
	}
	if err := writeoutSyncDir(dir); err != nil {
		t.Fatalf("writeoutSyncDir: %v", err)
	}
	if err := fullBarrier(last); err != nil {
		t.Fatalf("fullBarrier: %v", err)
	}

	if err := fullBarrier(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("a barrier on a path that does not exist reported success")
	}

	closed, err := os.Create(filepath.Join(dir, "closed"))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	closed.Close()
	if err := writeoutSync(closed); err == nil {
		t.Fatal("writeoutSync on a closed file reported success")
	}
}
