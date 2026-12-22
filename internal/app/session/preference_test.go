package session

import (
	"errors"
	"testing"
	"time"

	"marshal/internal/app/config"
)

func TestPreferenceSnapshotErrorRoundTrips(t *testing.T) {
	state := New(config.Default(), t.TempDir(), time.Unix(100, 0), Persistence{})
	if err := state.PreferenceSnapshotError(); err != nil {
		t.Fatalf("initial PreferenceSnapshotError = %v, want nil", err)
	}
	boom := errors.New("ledger unavailable")
	state.SetPreferenceSnapshotError(boom)
	if got := state.PreferenceSnapshotError(); got != boom {
		t.Fatalf("PreferenceSnapshotError = %v, want %v", got, boom)
	}
	state.SetPreferenceSnapshotError(nil)
	if got := state.PreferenceSnapshotError(); got != nil {
		t.Fatalf("cleared PreferenceSnapshotError = %v, want nil", got)
	}
}
