// web/bridge/factory_collect_transient_test.go — a restart-collected turn whose
// report synthesis was cut off is collected again, a bounded number of times.
package bridge

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// transientCollectCause is the error a collection returns when the turn was read
// but its report's answer stream was cut off: the journal of the stuck item
// e0220df1 carries exactly this text.
func transientCollectCause() error {
	return fmt.Errorf("%w: jsonrpc error -32000: server error: report synthesis: report synthesis: the answer stream ended without a completion signal (0 bytes received)", ErrFactoryUncertain)
}

func collectTurnCalls(h *recordingFactoryHost) int {
	n := 0
	for _, call := range h.calls {
		if call == "CollectTurn" {
			n++
		}
	}
	return n
}

// failCollection journals one failed collection of the item's newest effect,
// putting the effect back in flight first when an earlier failure left it
// uncertain, the way collectWorkerEffect does before it collects again.
func failCollection(t *testing.T, s *FactoryStore, c *FactoryController, id string, cause error) FactoryItem {
	t.Helper()
	item, err := s.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	e := item.Effects[len(item.Effects)-1]
	if e.Status == "uncertain" {
		if item, err = c.collectTurn(item, e); err != nil {
			t.Fatal(err)
		}
		e = item.Effects[len(item.Effects)-1]
	}
	c.applyCollected(item, e, FactoryOutcome{}, cause)
	got, err := s.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// TestCollectFailedOnTransientReportIsCollectedAgain: the e0220df1 / 667a59b2
// shape. The collection's report synthesis was cut off, so the effect is
// uncertain behind a recovery decision; the next reconcile collects the same
// turn again and its outcome completes the step and clears the decision.
func TestCollectFailedOnTransientReportIsCollectedAgain(t *testing.T) {
	s, c, host, item, _ := noReportFixture(t)
	got := failCollection(t, s, c, item.ID, transientCollectCause())
	last := got.Effects[len(got.Effects)-1]
	if last.Status != "uncertain" || got.Decision == nil || got.Decision.Kind != "recovery" {
		t.Fatalf("after the failed collection: effect %q, decision %+v; want uncertain behind a recovery decision", last.Status, got.Decision)
	}
	if !factoryCollectRetryable(got, last) {
		t.Fatal("factoryCollectRetryable = false for a cut-off report stream")
	}

	if _, handled := c.collectWorkerEffect(got, last); !handled {
		t.Fatal("the recovery pass did not take the effect")
	}
	awaitCollector(t, c, last.ID)
	if n := collectTurnCalls(host); n != 1 {
		t.Fatalf("CollectTurn called %d times, want 1: %v", n, host.calls)
	}
	done, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	final := done.Effects[len(done.Effects)-1]
	if final.ID != last.ID || final.Status != "completed" {
		t.Fatalf("effect = %+v, want %s completed", final, last.ID)
	}
	if done.Decision != nil {
		t.Fatalf("decision = %+v, want it cleared by the collected outcome", done.Decision)
	}
	if done.State == "needs_input" || done.State == "recovering" {
		t.Fatalf("state = %q, want the factory's own", done.State)
	}
	if !factoryHistoryHas(done, "collected") {
		t.Fatalf("no collected event: %+v", done.History)
	}
}

// TestCollectRetryStopsAtTheCap: a report that keeps failing is collected again
// factoryCollectRetries times, then the latch holds and the person's recovery
// decision stands.
func TestCollectRetryStopsAtTheCap(t *testing.T) {
	s, c, host, item, _ := noReportFixture(t)
	var got FactoryItem
	for n := 0; n <= factoryCollectRetries; n++ {
		got = failCollection(t, s, c, item.ID, transientCollectCause())
	}
	last := got.Effects[len(got.Effects)-1]
	if last.Status != "uncertain" || got.Decision == nil || got.Decision.Kind != "recovery" {
		t.Fatalf("effect %q, decision %+v; want uncertain behind a recovery decision", last.Status, got.Decision)
	}
	if factoryCollectRetryable(got, last) {
		t.Fatalf("factoryCollectRetryable = true after %d failed collections", factoryCollectRetries+1)
	}
	if _, handled := c.collectWorkerEffect(got, last); !handled {
		t.Fatal("the latched collection was not treated as handled")
	}
	if n := collectTurnCalls(host); n != 0 {
		t.Fatalf("the turn was collected again past the cap: %v", host.calls)
	}
}

// TestCollectRetryIgnoresOtherDecisions: a person's own question is never
// replaced by a collection retry.
func TestCollectRetryIgnoresOtherDecisions(t *testing.T) {
	s, c, _, item, _ := noReportFixture(t)
	got := failCollection(t, s, c, item.ID, transientCollectCause())
	got.Decision.Kind = "worker_failed"
	if factoryCollectRetryable(got, got.Effects[len(got.Effects)-1]) {
		t.Fatal("factoryCollectRetryable = true under a worker_failed decision")
	}
}

// TestCollectFailedOnSynthesisTimeoutIsRetryable: the 9ee1a5ef shape. The
// bridge's synthesis call timed out before the host answered, so the journal
// carries a bare uncertain deadline; that is collected again too.
func TestCollectFailedOnSynthesisTimeoutIsRetryable(t *testing.T) {
	s, c, _, item, _ := noReportFixture(t)
	got := failCollection(t, s, c, item.ID, fmt.Errorf("%w: context deadline exceeded", ErrFactoryUncertain))
	if !factoryCollectRetryable(got, got.Effects[len(got.Effects)-1]) {
		t.Fatal("factoryCollectRetryable = false for a synthesis call that timed out")
	}
}

// TestCollectFailedOnLostTurnIsNotRetryable: a turn the session no longer names
// is not an uncertain outcome, so the latch holds.
func TestCollectFailedOnLostTurnIsNotRetryable(t *testing.T) {
	s, c, _, item, _ := noReportFixture(t)
	got := failCollection(t, s, c, item.ID, fmt.Errorf("factory: the recorded turn is no longer the session's"))
	if factoryCollectRetryable(got, got.Effects[len(got.Effects)-1]) {
		t.Fatal("factoryCollectRetryable = true for a turn the session no longer names")
	}
}

// TestCollectFailedOnUnreadReportIsCollectedAgain: a collection whose report no
// approved model could write is retried by Check again, the same way a cut-off
// report stream is, and the failure code keeps it retryable without parsing
// the event's prose.
func TestCollectFailedOnUnreadReportIsCollectedAgain(t *testing.T) {
	s, c, host, item, _ := noReportFixture(t)
	cause := &factoryReportUnreadError{
		Role:  "implementer",
		Tried: []factoryReportTry{{Model: "ollama-cloud/glm-5.4", Limited: true}},
		Err:   errors.New(`jsonrpc error -32000: server error: report synthesis: report synthesis: provider "ollama-cloud" returned HTTP 429: account body`),
	}
	got := failCollection(t, s, c, item.ID, cause)
	last := got.Effects[len(got.Effects)-1]
	if last.Status != "uncertain" || got.Decision == nil || got.Decision.Kind != "recovery" {
		t.Fatalf("after the failed collection: effect %q, decision %+v; want uncertain behind a recovery decision", last.Status, got.Decision)
	}
	if last.FailureCode != factoryFailureReportUnwritable {
		t.Fatalf("failure code = %q, want %q", last.FailureCode, factoryFailureReportUnwritable)
	}
	if msg, ok := factoryEventMessage(got, "turn_collecting_failed"); !ok {
		t.Fatalf("no turn_collecting_failed event: %+v", got.History)
	} else if !strings.Contains(msg, "no model could write its report") || strings.Contains(msg, "account body") {
		t.Fatalf("turn_collecting_failed = %q, want the plain sentence and no provider body", msg)
	}
	if !factoryCollectRetryable(got, last) {
		t.Fatal("factoryCollectRetryable = false for an unwritten report")
	}
	if _, handled := c.collectWorkerEffect(got, last); !handled {
		t.Fatal("the recovery pass did not take the effect")
	}
	awaitCollector(t, c, last.ID)
	if n := collectTurnCalls(host); n != 1 {
		t.Fatalf("CollectTurn called %d times, want 1: %v", n, host.calls)
	}
	done, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if final := done.Effects[len(done.Effects)-1]; final.ID != last.ID || final.Status != "completed" {
		t.Fatalf("effect = %+v, want %s completed", final, last.ID)
	}
}

// TestFactorySynthesizeTimeoutCoversTheHostCeiling: the bridge never cuts a
// synthesis call the host is still allowed to be answering.
func TestFactorySynthesizeTimeoutCoversTheHostCeiling(t *testing.T) {
	if factorySynthesizeTimeout <= factoryHostSynthesizeCeiling {
		t.Fatalf("factorySynthesizeTimeout = %v, want above the host's %v ceiling", factorySynthesizeTimeout, factoryHostSynthesizeCeiling)
	}
}
