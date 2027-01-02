package bridge

import (
	"context"
	"strings"
	"testing"
	"time"
)

// These tests pin what the factory says about its own health (legibility spec
// D8): the scheduler's state and its last pass, the forge's pause, and the run
// of items that cannot be read. Nothing here is per item: that is the status
// route's business.

// A controller that has never run is waiting, not stopped: start-up recovery
// has not admitted it yet, which is short and is shown elsewhere.
func TestFactoryHealthIsWaitingBeforeRun(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := NewFactoryController(s, &loopEffects{store: s}, time.Now)
	h := c.Health()
	if h.Scheduler != factorySchedulerWaiting {
		t.Fatalf("scheduler = %q, want %q", h.Scheduler, factorySchedulerWaiting)
	}
	if h.Failures != 0 || !h.LastPassAt.IsZero() || h.LastError != "" {
		t.Fatalf("a scheduler that never ran reports passes: %+v", h)
	}
	if !h.ForgePausedTil.IsZero() || h.FailingItems != 0 {
		t.Fatalf("a scheduler that never ran reports forge trouble: %+v", h)
	}
}

// A pass that fails is recorded and waited out, never the end of Run: the
// health read says so, and says stopped only once Run itself returns.
func TestFactoryHealthRecordsAFailedTick(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	f := &loopEffects{store: s, observation: FactoryObservation{}}
	c := NewFactoryController(s, f, time.Now)
	c.after = func(time.Duration) <-chan time.Time { return time.After(time.Millisecond) }
	c.admitAfterRecovery()

	// An item whose journal cannot be advanced: every pass that reaches it
	// fails, which is the scheduler unwell rather than one item's news.
	resilienceItem(t, s, "bad", func(dst *FactoryItem) {
		dst.Effects = []FactoryEffect{{ID: "odd", Kind: "never-heard-of-it", Status: "completed"}}
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()

	deadline := time.Now().Add(5 * time.Second)
	for {
		if c.Health().Failures >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a failing pass was never recorded")
		}
		time.Sleep(2 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return on cancel")
	}

	h := c.Health()
	if h.Failures < 1 {
		t.Fatalf("failures = %d after a failing pass", h.Failures)
	}
	if strings.TrimSpace(h.LastError) == "" {
		t.Fatal("a failed pass recorded no error")
	}
	if h.LastErrorAt.IsZero() {
		t.Fatal("a failed pass recorded no time")
	}
	if h.Scheduler != factorySchedulerStopped {
		t.Fatalf("scheduler = %q after Run returned, want %q", h.Scheduler, factorySchedulerStopped)
	}
}

// A rate limit the forge imposes is reported as a pause, and only while it is
// still on: a client shows what is true now.
func TestFactoryHealthReportsAForgePause(t *testing.T) {
	x := newResilienceFixture(t, nil)
	x.f.setScript(failFor(rateLimitedError(x.clock.now().Add(20 * time.Minute))))
	resilienceItem(t, x.s, "plan-a", nil)
	x.tick(t)

	h := x.c.Health()
	if h.ForgePausedTil.IsZero() {
		t.Fatal("the rate limit was not reported as a pause")
	}
	if !h.ForgePausedTil.After(x.clock.now()) {
		t.Fatalf("the pause is at %s, not in the future", h.ForgePausedTil)
	}
	x.c.obsMu.Lock()
	pause := x.c.obs.pauseUntil
	x.c.obsMu.Unlock()
	if !h.ForgePausedTil.Equal(pause) {
		t.Fatalf("pause served as %s, recorded as %s", h.ForgePausedTil, pause)
	}

	// Past the reset the pause has lifted, and health says nothing of it: a
	// time in the past would read to a client as a pause still on.
	x.clock.advance(21 * time.Minute)
	if got := x.c.Health(); !got.ForgePausedTil.IsZero() {
		t.Fatalf("a lifted pause is still served: %s", got.ForgePausedTil)
	}
}

func TestFactoryHealthReportsARefusedToken(t *testing.T) {
	x := newResilienceFixture(t, failFor(unauthorizedError()))
	i := resilienceItem(t, x.s, "plan", nil)
	first := x.clock.now()
	x.tick(t)

	h := x.c.Health()
	if len(h.TokenRefusals) != 1 {
		t.Fatalf("token refusals = %+v, want one", h.TokenRefusals)
	}
	got := h.TokenRefusals[0]
	if got.RepoID != i.RepoID || got.Forge != x.c.forgeDisplayName(i) || !got.Since.Equal(first) {
		t.Fatalf("refusal served as %+v, want repo %s, forge %q, since %s", got, i.RepoID, x.c.forgeDisplayName(i), first)
	}

	// A good read ends the refusal and health says nothing of it.
	x.f.setScript(func(_ int, it FactoryItem) (FactoryObservation, error) { return resilienceGoodObservation(it), nil })
	x.clock.advance(factoryTokenRecheckEvery)
	x.tick(t)
	if got := x.c.Health(); len(got.TokenRefusals) != 0 {
		t.Fatalf("a refused token is still served after a good read: %+v", got.TokenRefusals)
	}
}
