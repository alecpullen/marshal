//go:build linux || darwin || freebsd || openbsd || dragonfly || netbsd || solaris

package bridge

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// TestProviderProfileInFlightReadsTheSlotLeases pins the live count: the
// requests a capped profile holds now are read from the shared slot lease
// state, a slot another holder has is counted, and the probe leaves no lease
// of its own. An uncapped profile reports no count.
func TestProviderProfileInFlightReadsTheSlotLeases(t *testing.T) {
	dir := t.TempDir()
	f := &Fleet{stateDir: dir}
	slots := filepath.Join(dir, providerSlotsSubpath, providerSlotDirName("alpha"))
	if err := ensureProviderSlotDir(slots, 2); err != nil {
		t.Fatal(err)
	}
	if held, ok := f.providerProfileInFlight("alpha", 2); !ok || held != 0 {
		t.Fatalf("held = %d (%v), want none held", held, ok)
	}
	lease, err := os.OpenFile(filepath.Join(slots, "slot-0.lock"), os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	if err := syscall.Flock(int(lease.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatalf("take slot 0: %v", err)
	}
	if held, ok := f.providerProfileInFlight("alpha", 2); !ok || held != 1 {
		t.Fatalf("held = %d (%v), want one request in flight", held, ok)
	}
	// The probe took and released nothing: the slot is still the holder's.
	held, ok := f.providerProfileInFlight("alpha", 2)
	if !ok || held != 1 {
		t.Fatalf("a second read saw %d (%v), want the same one in flight", held, ok)
	}
	// A profile the host does not cap reports no count at all.
	if _, ok := f.providerProfileInFlight("alpha", 0); ok {
		t.Fatal("an uncapped profile reported a count")
	}
	if _, ok := f.providerProfileInFlight("beta", 2); ok {
		t.Fatal("a profile with no lease directory reported a count")
	}
}
