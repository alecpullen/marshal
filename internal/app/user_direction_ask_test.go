package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/app/session"
)

// The confirmation a person reads (factory-manager design D5, decision 6).
//
// requestMarshalUserDirectionApproval shows one refused operation on the
// session's ordinary approval surface. The bridge words the operation — the
// action and the items by title — and that sentence is the reason the person
// reads; a bridge that words none leaves the reason this has always shown.

// awaitPendingApproval waits for the ask the approval call raises, and answers
// the call by cancelling it: the test only reads what the person would see.
func awaitPendingApproval(t *testing.T, state *session.State, cancel context.CancelFunc, done <-chan bool) *session.PendingToolCall {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if pending := state.PendingApproval(); pending != nil {
			cancel()
			<-done
			return pending
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	t.Fatal("the session was never asked to confirm the operation")
	return nil
}

// askFor runs the approval call and answers it with a cancelled context, so the
// test observes the ask without approving anything.
func askFor(t *testing.T, action, target, summary string) *session.PendingToolCall {
	t.Helper()
	state := session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool, 1)
	go func() {
		done <- requestMarshalUserDirectionApproval(ctx, state, action, target, summary)
	}()
	return awaitPendingApproval(t, state, cancel, done)
}

func TestUserDirectionAskShowsTheSummary(t *testing.T) {
	summary := "Retry *Floor attention 3* with 2 more rounds"
	pending := askFor(t, "factory_act", "the-arguments", summary)
	if pending.Reason != summary {
		t.Fatalf("the ask's reason = %q, want the bridge's summary %q", pending.Reason, summary)
	}
	// The arguments stay beneath it: the summary says what the operation does,
	// and the exact operation is still visible to whoever reads the panel.
	if pending.Args != "the-arguments" {
		t.Fatalf("the ask's arguments = %q, want them kept", pending.Args)
	}
	if !strings.Contains(pending.Name, "factory_act") || !strings.Contains(pending.Name, "marshal") {
		t.Fatalf("the ask names the operation %q", pending.Name)
	}
}

func TestUserDirectionAskWithoutSummaryIsUnchanged(t *testing.T) {
	pending := askFor(t, "factory_approve_and_queue", "the-arguments", "")
	// An endpoint older than the summary words nothing, and the sentence this
	// has always shown stands in.
	if want := "Marshal Studio asks you to direct this factory operation."; pending.Reason != want {
		t.Fatalf("the ask's reason = %q, want %q", pending.Reason, want)
	}
	if pending.Args != "the-arguments" {
		t.Fatalf("the ask's arguments = %q, want them kept", pending.Args)
	}
}
