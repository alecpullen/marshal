package bridge

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// These tests pin finding 2 of the factory reliability review: a pass that
// never returns must be visible as a pass in progress and how long it has run.
// On 14 December a pass sat blocked for twenty minutes, health kept reporting
// the last good pass — zero after a restart — and the host looked exactly like
// one that had not finished its first pass yet.

// A pass that is running is named with the time it started, and the start is
// cleared and the good pass recorded when it finishes.
func TestFactoryHealthReportsAPassInProgress(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	clock := newResilienceClock()
	f := &loopEffects{store: s, observation: FactoryObservation{BaseSHA: "base"}}
	c := NewFactoryController(s, f, clock.now)
	defer c.Quiesce()
	// The loop is woken rather than timed out, so the test decides when a pass
	// may run and the clock it reads.
	c.after = func(time.Duration) <-chan time.Time { return make(chan time.Time) }
	queueItem(t, c, s, "alpha", clock.now())

	// The pass is held inside its first effect, which is the state the pass
	// was in on 14 December when it never returned.
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	c.beforeExecute = func() {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
	}
	c.admitAfterRecovery()

	started := clock.now()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the first pass never reached its effect")
	}

	h := c.Health()
	if h.Scheduler != factorySchedulerRunning {
		t.Fatalf("scheduler = %q while a pass runs, want %q", h.Scheduler, factorySchedulerRunning)
	}
	if h.PassStartedAt == nil {
		t.Fatal("a running pass is not reported at all")
	}
	if !h.PassStartedAt.Equal(started) {
		t.Fatalf("pass started at %s, want %s", *h.PassStartedAt, started)
	}
	if !h.LastPassAt.IsZero() {
		t.Fatalf("a pass that has not finished reported a good pass at %s", h.LastPassAt)
	}

	// The pass finishes later, so a second pass's start could not be mistaken
	// for the one that was blocked.
	clock.advance(20 * time.Minute)
	close(release)
	eventually(t, "the pass to finish", func() bool { return !c.Health().LastPassAt.IsZero() })

	h = c.Health()
	if !h.LastPassAt.Equal(clock.now()) {
		t.Fatalf("last good pass = %s, want the clock's %s", h.LastPassAt, clock.now())
	}
	// The blocked pass's start is gone: either no pass runs, or the one that
	// does began after the good pass it followed.
	if h.PassStartedAt != nil && !h.PassStartedAt.After(started) {
		t.Fatalf("the blocked pass is still reported in progress, started %s", *h.PassStartedAt)
	}
}

// A pass that stays blocked logs, names what it was doing, and says so again
// only after the repeat interval.
func TestFactoryHealthWarnsWhenAPassStaysStuck(t *testing.T) {
	sink := &syncBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(sink, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	clock := newResilienceClock()
	c := NewFactoryController(s, &loopEffects{store: s}, clock.now)
	// The watchdog's own wait is what the test drives; no pass runs here, so
	// the run loop never reads the after seam.
	wake := make(chan time.Time, 4)
	c.passWatchAfter = func(time.Duration) <-chan time.Time { return wake }

	end := c.beginPass()
	defer end()
	c.notePassWork("item alpha")
	clock.advance(factoryPassStuckAfter + time.Minute)
	wake <- clock.now()
	eventually(t, "the stuck pass to be logged", func() bool {
		return strings.Contains(sink.String(), "still running")
	})
	logged := sink.String()
	if !strings.Contains(logged, "item alpha") {
		t.Fatalf("the warning does not say what the pass was doing:\n%s", logged)
	}

	// A second look inside the repeat interval says nothing more.
	wake <- clock.now()
	time.Sleep(20 * time.Millisecond)
	if again := strings.Count(sink.String(), "still running"); again != 1 {
		t.Fatalf("the warning repeated inside the repeat interval: %d", again)
	}

	// Past the repeat interval it says so again, so a pass stuck overnight is
	// still in the log at the end of it.
	clock.advance(factoryPassStuckRepeat)
	wake <- clock.now()
	eventually(t, "the warning to repeat", func() bool {
		return strings.Count(sink.String(), "still running") == 2
	})
}

// The warning never fires for a pass that finishes inside the threshold.
func TestFactoryHealthDoesNotWarnAboutANormalPass(t *testing.T) {
	sink := &syncBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(sink, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	clock := newResilienceClock()
	c := NewFactoryController(s, &loopEffects{store: s}, clock.now)
	wake := make(chan time.Time, 1)
	c.passWatchAfter = func(time.Duration) <-chan time.Time { return wake }

	end := c.beginPass()
	clock.advance(time.Second)
	wake <- clock.now()
	time.Sleep(20 * time.Millisecond)
	end()
	if logged := sink.String(); strings.Contains(logged, "still running") {
		t.Fatalf("a pass inside the threshold was reported stuck:\n%s", logged)
	}
}

// A controller with no pass running says nothing about one, so a client can
// tell "no pass has run yet" from "a pass is running".
func TestFactoryHealthWithoutAPassReportsNoStart(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := NewFactoryController(s, &loopEffects{store: s}, newResilienceClock().now)
	if h := c.Health(); h.PassStartedAt != nil {
		t.Fatalf("a controller with no pass running reported one started at %s", *h.PassStartedAt)
	}
}
