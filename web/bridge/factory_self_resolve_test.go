package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func initTestGitRepo(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-b", "main")
	run("config", "user.email", "test@example.com")
	run("config", "user.name", "Test")
	run("commit", "--allow-empty", "-m", "init")
	return dir, run("rev-parse", "HEAD")
}

// transientReportEffects is an effects adapter whose worker turns fail with a
// transient report synthesis failure, and whose parks and resumes succeed.
type transientReportEffects struct {
	mu      sync.Mutex
	failure error
	ran     []FactoryEffect
	obs     FactoryObservation
}

func (f *transientReportEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	return f.obs, nil
}

func (f *transientReportEffects) Execute(_ context.Context, _ FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ran = append(f.ran, e)
	out := FactoryOutcome{EffectID: e.ID, Confirmed: true}
	switch e.Kind {
	case "implement", "describe", "review":
		if f.failure != nil {
			return FactoryOutcome{EffectID: e.ID}, f.failure
		}
		return out, nil
	case "park", "resume":
		out.Worker = e.Worker
		return out, nil
	}
	return FactoryOutcome{EffectID: e.ID}, ErrFactoryRefused
}

func (f *transientReportEffects) executed() []FactoryEffect {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]FactoryEffect(nil), f.ran...)
}

// transientReportCause is the error a finished worker turn's report synthesis
// fails with when its stream is cut: the shape the factory received, wrapped
// uncertain by Core 1's classification.
func transientReportCause() error {
	return fmt.Errorf("%w: report synthesis: the answer stream ended without a completion signal (9760 bytes received)", ErrFactoryUncertain)
}

// transientReportItem journals a started item whose newest effect is a prepared
// round-1 implement, preceded by attempts finished implement turns of the same
// round whose reports could not be read for a transient reason.
func transientReportItem(t *testing.T, s *FactoryStore, request string, attempts int, now time.Time) FactoryItem {
	t.Helper()
	item := stalledItem(t, s, request, now)
	step := item.Effects[1]
	if _, err := s.Update(item.ID, "attempts", item.Version, json.RawMessage(`{"attempts":true}`), func(dst *FactoryItem) error {
		effects := []FactoryEffect{item.Effects[0]}
		for n := 1; n <= attempts; n++ {
			failed := step
			failed.ID = fmt.Sprintf("%s-try-%d", step.ID, n)
			failed.Status = "completed"
			failed.Outcome = &FactoryOutcome{EffectID: failed.ID, Error: transientReportCause().Error()}
			effects = append(effects, failed)
		}
		dst.Effects = append(effects, step)
		return nil
	}, now); err != nil {
		t.Fatal(err)
	}
	return getItem(t, s, item.ID)
}

// TestFactoryTransientReportRetryAdvancesToResume: a finished turn whose report
// could not be read for a transient reason is retried automatically — the worker
// is parked into the same step and the derivation resumes it — instead of asking
// a person for work that is already committed.
func TestFactoryTransientReportRetryAdvancesToResume(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	clock := &safeClock{at: time.Date(2026, 12, 20, 8, 16, 0, 0, time.UTC)}
	fx := &transientReportEffects{
		failure: transientReportCause(),
		obs:     FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true},
	}
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()
	item := transientReportItem(t, s, "report", 0, clock.now())
	c.admitAfterRecovery()

	first := item.Effects[1]
	if err := c.dispatch(context.Background(), item, first); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "the transient report failure to settle", func() bool {
		return getItem(t, s, item.ID).Effects[1].Status != "dispatched"
	})
	got := getItem(t, s, item.ID)
	if got.Decision != nil || got.State == "needs_input" {
		t.Fatalf("a transient report failure asked a person: decision %+v, state %q", got.Decision, got.State)
	}
	if len(got.Rounds) != 1 {
		t.Fatalf("the automatic report retry charged %d rounds, want the one round", len(got.Rounds))
	}
	last := got.Effects[len(got.Effects)-1]
	if last.Kind != "park" || last.ResumeTo != "implement" {
		t.Fatalf("the retry journalled %s with resumeTo %q, want the park that resumes into the implement step", last.Kind, last.ResumeTo)
	}
	if msg, ok := factoryEventMessage(got, factoryReportRetryEvent); !ok || !strings.Contains(msg, "report synthesis") {
		t.Fatalf("the report retry is not journalled with its cause: %q (found %v)", msg, ok)
	}
	// The park runs, and the derivation that follows resumes the parked
	// worker into the same step: that is the next step a person's own retry
	// would have derived, so the retry is the existing one.
	if err := c.dispatch(context.Background(), got, last); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "the park to complete", func() bool {
		cur := getItem(t, s, item.ID)
		return cur.Effects[len(cur.Effects)-1].Status == "completed"
	})
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "the resume on the parked worker", func() bool {
		cur := getItem(t, s, item.ID)
		for _, e := range cur.Effects {
			if e.Kind == "resume" {
				return true
			}
		}
		return false
	})
	resumed := getItem(t, s, item.ID)
	if resumed.Decision != nil {
		t.Fatalf("the automatic report retry left decision %+v, want none", resumed.Decision)
	}
	ran := fx.executed()
	lastRan := ran[len(ran)-1]
	if lastRan.Kind != "resume" || lastRan.Worker == nil || lastRan.Worker.AgentID != item.Workers[0].AgentID {
		t.Fatalf("the last step run is %s, want the resume of the item's own worker", lastRan.Kind)
	}
}

// TestFactoryTransientReportRetryStopsAtTheCap: past the bounded automatic
// retry budget the item parks with a decision whose reason names how many
// automatic attempts were made, and no further retry is journalled.
func TestFactoryTransientReportRetryStopsAtTheCap(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	clock := &safeClock{at: time.Date(2026, 12, 20, 8, 16, 0, 0, time.UTC)}
	fx := &transientReportEffects{
		failure: transientReportCause(),
		obs:     FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true},
	}
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()
	item := transientReportItem(t, s, "report-cap", factoryTransientReportRetries, clock.now())
	c.admitAfterRecovery()

	step := item.Effects[len(item.Effects)-1]
	if err := c.dispatch(context.Background(), item, step); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "the spent budget to raise a decision", func() bool {
		cur := getItem(t, s, item.ID)
		return cur.Decision != nil || cur.Effects[len(cur.Effects)-1].Status != "dispatched"
	})
	got := getItem(t, s, item.ID)
	if got.Decision == nil {
		t.Fatal("past the automatic retry budget the item asked nobody")
	}
	if !strings.Contains(got.Decision.Reason, fmt.Sprintf("%d time(s)", factoryTransientReportRetries)) {
		t.Fatalf("the decision reason %q does not name how many automatic attempts were made", got.Decision.Reason)
	}
	if last := got.Effects[len(got.Effects)-1]; last.Kind == "park" {
		t.Fatalf("past the budget the item journalled another retry: %+v", last)
	}
	if _, ok := factoryEventMessage(got, factoryReportRetryEvent); ok {
		t.Fatal("past the budget another automatic report retry was journalled")
	}
}

// TestFactorySemanticReportRejectionParksImmediately: a report the controller
// itself rejected is never retried automatically, and the worker is not parked
// into another turn for it.
func TestFactorySemanticReportRejectionParksImmediately(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	clock := &safeClock{at: time.Date(2026, 12, 20, 8, 16, 0, 0, time.UTC)}
	semantic := fmt.Errorf("%w: %w", ErrFactoryInvalidResult, errors.New(`outcome "incomplete" requires a non-empty "reason"`))
	fx := &transientReportEffects{
		failure: semantic,
		obs:     FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true},
	}
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()
	item := transientReportItem(t, s, "report-semantic", 0, clock.now())
	c.admitAfterRecovery()

	if err := c.dispatch(context.Background(), item, item.Effects[1]); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "the semantic rejection to raise a decision", func() bool {
		cur := getItem(t, s, item.ID)
		return cur.Decision != nil || cur.Effects[1].Status != "dispatched"
	})
	got := getItem(t, s, item.ID)
	if got.Decision == nil || got.Decision.Kind != "worker_failed" {
		t.Fatalf("a semantic rejection raised decision %+v, want worker_failed", got.Decision)
	}
	if cause := factoryStopCause(got); cause != factoryCauseReportRejected {
		t.Fatalf("stop cause = %q, want %q", cause, factoryCauseReportRejected)
	}
	if last := got.Effects[len(got.Effects)-1]; last.Kind == "park" {
		t.Fatalf("a semantic rejection parked the worker into another turn: %+v", last)
	}
	if _, ok := factoryEventMessage(got, factoryReportRetryEvent); ok {
		t.Fatal("a semantic rejection journalled an automatic report retry")
	}
}

func TestVerifyReviewerCheckoutHeadRefusesStaleCheckout(t *testing.T) {
	dir, head := initTestGitRepo(t)
	f, w, _, _ := parkedFixture(t, json.RawMessage(`{}`), nil)
	a, ok := f.ws.Agent(w.AgentID)
	if !ok {
		t.Fatal("missing fixture agent")
	}
	a.Project = dir
	if err := f.ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	workers := newFactoryWorkers(f)

	// Matching HEAD passes.
	if err := workers.verifyReviewerCheckoutHead(context.Background(), FactoryEffect{Kind: "review", ExpectedHead: head}, w); err != nil {
		t.Fatalf("matching head refused: %v", err)
	}

	// Stale HEAD returns *factoryReviewCheckoutChangedError (wrapping ErrFactoryInvalidResult).
	err := workers.verifyReviewerCheckoutHead(context.Background(), FactoryEffect{Kind: "review", ExpectedHead: "0000000000000000000000000000000000000000"}, w)
	var changed *factoryReviewCheckoutChangedError
	if !errors.As(err, &changed) || !errors.Is(err, ErrFactoryInvalidResult) {
		t.Fatalf("stale head err = %v, want *factoryReviewCheckoutChangedError wrapping ErrFactoryInvalidResult", err)
	}
	if changed.Head != head {
		t.Fatalf("changed.Head = %q, want %q", changed.Head, head)
	}

	// Unreadable/non-git dir defers to post-turn Observe instead of refusing.
	a.Project = t.TempDir()
	if err := f.ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	if err := workers.verifyReviewerCheckoutHead(context.Background(), FactoryEffect{Kind: "review", ExpectedHead: head}, w); err != nil {
		t.Fatalf("non-git dir should defer to Observe, got %v", err)
	}
}

func TestParkFactoryWorkerIdempotentWhenAlreadyParked(t *testing.T) {
	f, w, _, _ := parkedFixture(t, json.RawMessage(`{}`), nil)
	if err := f.ParkFactoryWorker(context.Background(), w); err != nil {
		t.Fatalf("first park failed: %v", err)
	}
	// Second park on the same already-parked worker with no live runtime succeeds.
	if err := f.ParkFactoryWorker(context.Background(), w); err != nil {
		t.Fatalf("idempotent second park failed: %v", err)
	}
	// Mismatched ownership still fails even when parked.
	wrong := w
	wrong.SessionID = "other-session"
	if err := f.ParkFactoryWorker(context.Background(), wrong); err == nil {
		t.Fatal("mismatched session on parked worker should fail")
	}
	// A live runtime unexpectedly attached to an already-parked worker still fails.
	fLive, wLive, _, _ := parkedFixture(t, json.RawMessage(`{}`), nil)
	aLive, ok := fLive.ws.Agent(wLive.AgentID)
	if !ok {
		t.Fatal("missing fixture agent")
	}
	aLive.FactoryParked = true
	if err := fLive.ws.PutAgent(aLive); err != nil {
		t.Fatal(err)
	}
	if err := fLive.ParkFactoryWorker(context.Background(), wLive); err == nil {
		t.Fatal("parked worker with live runtime should fail")
	}
}
