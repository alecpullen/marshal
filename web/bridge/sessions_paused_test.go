package bridge

// This file pins what a session read may and may not start. Opening a
// transcript is a read: it must not bring up an agent the operator paused, or
// one start-up recovery is still driving.

import (
	"errors"
	"testing"
)

// TestRuntimeForSessionDoesNotWakePausedAgent: a paused record has no runtime
// on purpose, and a session read must refuse to start one. The refusal is the
// lifecycle action's own "does not apply here" answer, so a client reports the
// state it is in rather than a gateway fault.
func TestRuntimeForSessionDoesNotWakePausedAgent(t *testing.T) {
	rec := retainedRecord("a1")
	rec.SessionID = "sess_1"
	rec.DesiredLifecycle = DesiredPaused
	f, spawned := lifecycleFleet(t, 2, rec)

	if _, err := f.RuntimeForSession("a1"); !errors.Is(err, ErrLifecycleNotApplicable) {
		t.Fatalf("RuntimeForSession(paused) = %v, want ErrLifecycleNotApplicable", err)
	}
	if _, err := f.runtimeForAgent("a1"); err == nil {
		t.Fatal("the read started a runtime for a paused agent")
	}
	if loads := spawned.calls("session/load"); len(loads) != 0 {
		t.Fatalf("the read loaded the paused agent's session: %v", loads)
	}
	// The record is untouched: its intent is still the operator's, and it is
	// not carrying a failure the read invented.
	if got := intentOf(t, f, "a1"); got != DesiredPaused {
		t.Fatalf("intent = %q after the refused read, want %q", got, DesiredPaused)
	}
}

// TestRuntimeForSessionDoesNotStartARecoveringAgent: a record recovery owns —
// waiting for capacity, being attempted, or left for the operator after a failed
// attempt — is not a read's to start. The answer is retryable, because the same
// read succeeds once the attempt settles.
func TestRuntimeForSessionDoesNotStartARecoveringAgent(t *testing.T) {
	for _, state := range []RecoveryState{RecoveryWaiting, RecoveryRecovering, RecoveryUncertain} {
		t.Run(string(state), func(t *testing.T) {
			rec := retainedRecord("a1")
			rec.SessionID = "sess_1"
			f, spawned := lifecycleFleet(t, 2, rec)
			f.setRecovery("a1", state)

			if _, err := f.RuntimeForSession("a1"); !errors.Is(err, ErrAgentRecovering) {
				t.Fatalf("RuntimeForSession(%s) = %v, want ErrAgentRecovering", state, err)
			}
			if _, err := f.runtimeForAgent("a1"); err == nil {
				t.Fatal("the read started a runtime behind the recovery that owns it")
			}
			if loads := spawned.calls("session/load"); len(loads) != 0 {
				t.Fatalf("the read loaded the recovering agent's session: %v", loads)
			}
			if got := f.Recovery("a1"); got != state {
				t.Fatalf("recovery state = %q after the refused read, want %q", got, state)
			}
		})
	}
}
