package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/tools/registry"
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

// pendingNow waits for the state's pending approval and returns it, leaving it
// pending so the caller answers it.
func pendingNow(t *testing.T, state *session.State) *session.PendingToolCall {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if pending := state.PendingApproval(); pending != nil {
			return pending
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("the session was never asked to confirm the operation")
	return nil
}

// The request's ID is the permission's toolCallId on the wire, and a bridge
// routes an answer by that string alone: two agents' requests that share it
// are one request to it.
func TestUserDirectionAsksGetDistinctIDs(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 3; i++ {
		state := session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{})
		done := make(chan bool, 1)
		go func() {
			done <- requestMarshalUserDirectionApproval(context.Background(), state, "factory_act", "args", "")
		}()
		pending := pendingNow(t, state)
		id := pending.ID
		if pending.Key.ID == "" {
			t.Fatalf("request %d has no prompt key", i)
		}
		if _, err := state.ResolveApproval(pending.Key, session.UserApprovalDecision{Approved: true}, nil); err != nil {
			t.Fatal(err)
		}
		if !<-done {
			t.Fatalf("request %d was not approved", i)
		}
		if !strings.HasPrefix(id, userDirectionIDPrefix) || id == userDirectionIDPrefix {
			t.Fatalf("request %d: ID %q lacks a unique suffix", i, id)
		}
		if seen[id] {
			t.Fatalf("request %d reused ID %q", i, id)
		}
		seen[id] = true
		if !strings.HasPrefix(pending.Name, "mcp.") || !strings.HasSuffix(pending.Name, ".factory_act") {
			t.Fatalf("request %d: name %q", i, pending.Name)
		}
		if pending.Risk != string(registry.RiskWorkspaceWrite) {
			t.Fatalf("request %d: risk %q", i, pending.Risk)
		}
	}
}

// The ACP layer cancels the permission request it sent a bridge when the
// prompt settles, but only for a prompt with a key. A request answered on
// another screen must settle a keyed prompt, or the bridge keeps the ask.
func TestUserDirectionAskIsAKeyedPromptThatSettles(t *testing.T) {
	state := session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{})
	done := make(chan bool, 1)
	go func() {
		done <- requestMarshalUserDirectionApproval(context.Background(), state, "factory_act", "args", "")
	}()
	pending := pendingNow(t, state)
	if pending.Key.ID == "" {
		t.Fatalf("the ask has no prompt key (%+v): nothing tells a bridge it was answered elsewhere", pending.Key)
	}
	settled := state.PromptSettled(pending.Key)
	if settled == nil {
		t.Fatal("the ask's key names no live prompt")
	}
	// A denial, through the key as another screen answers it.
	if _, err := state.ResolveApproval(pending.Key, session.UserApprovalDecision{Approved: false}, nil); err != nil {
		t.Fatal(err)
	}
	if <-done {
		t.Fatal("a denied ask reported approval")
	}
	select {
	case <-settled:
	case <-time.After(time.Second):
		t.Fatal("the prompt did not settle when the ask was answered")
	}
	if state.PendingApproval() != nil {
		t.Fatal("the ask is still the pending approval after it was answered")
	}
}

// A cancelled turn settles the prompt too, and is not an approval.
func TestUserDirectionAskCancelledSettlesThePrompt(t *testing.T) {
	state := session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool, 1)
	go func() { done <- requestMarshalUserDirectionApproval(ctx, state, "factory_act", "args", "") }()
	pending := pendingNow(t, state)
	settled := state.PromptSettled(pending.Key)
	cancel()
	if <-done {
		t.Fatal("a cancelled ask reported approval")
	}
	select {
	case <-settled:
	case <-time.After(time.Second):
		t.Fatal("the prompt did not settle when the ask was cancelled")
	}
	if state.PendingApproval() != nil {
		t.Fatal("the ask is still pending after it was cancelled")
	}
}
