package bridge

// This file pins the daemon's own restart request: a request withdrawn by its
// context must not leave a restart reported in GET /api/daemon that nobody is
// waiting for.

import (
	"context"
	"testing"
	"time"
)

// TestRequestRestartClearsOwnRestartStateOnCancel: while the daemon is busy, a
// request publishes itself as the pending restart. When the caller goes away the
// request is withdrawn, and the status it published goes with it.
func TestRequestRestartClearsOwnRestartStateOnCancel(t *testing.T) {
	shortRestartInterval(t)
	h, _ := ownBinaryHarness(t)
	h.fleet.checkBuild = func(ctx context.Context, path string) (string, error) { return "test-new", nil }
	// A busy child holds the restart, so the request stays in its waiting
	// state rather than firing.
	busyChild(t, h, []string{"a prompt is running"})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errs := make(chan error, 1)
	go func() { errs <- h.fleet.requestRestart(ctx, false, func(DaemonRestartProgress) {}) }()

	waitFor(t, 5*time.Second, "the request to publish itself", func() bool {
		st := h.fleet.ownRestart()
		return st != nil && len(st.Reasons) > 0 && st.Reasons[0] == selfRestartRequested
	})

	cancel()
	select {
	case err := <-errs:
		if err == nil {
			t.Fatal("a cancelled request reported success")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the cancelled request never returned")
	}

	if st := h.fleet.ownRestart(); st != nil {
		t.Fatalf("a withdrawn request left %+v reported as the pending restart", st)
	}
}
