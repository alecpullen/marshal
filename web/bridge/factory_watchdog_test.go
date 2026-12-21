package bridge

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// These tests pin the factory pass watchdog: every step of a pass is named so a
// stuck-pass warning says where it stopped, and a slow step is logged.

// A step names itself as the pass's work while it runs.
func TestPassStepNamesWork(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := NewFactoryController(s, &loopEffects{store: s}, newResilienceClock().now)
	c.passWatchAfter = func(time.Duration) <-chan time.Time { return make(chan time.Time) }
	end := c.beginPass()
	defer end()

	var work string
	if err := c.passStep("x", func() error {
		work = c.Health().PassWork
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if work != "step x" {
		t.Fatalf("passWork = %q inside the step, want %q", work, "step x")
	}
}

// A step that takes longer than factoryPassSlowStep is logged with its name.
func TestPassStepLogsSlow(t *testing.T) {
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
	c.passWatchAfter = func(time.Duration) <-chan time.Time { return make(chan time.Time) }
	end := c.beginPass()
	defer end()

	if err := c.passStep("x", func() error {
		clock.advance(factoryPassSlowStep + time.Second)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	logged := sink.String()
	if !strings.Contains(logged, "factory pass step was slow") {
		t.Fatalf("a slow step was not logged:\n%s", logged)
	}
	if !strings.Contains(logged, "step=x") {
		t.Fatalf("the slow step is not named:\n%s", logged)
	}
}

// A pass blocked inside a named step says which step in its stuck warning.
func TestStuckWarningNamesStep(t *testing.T) {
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
	wake := make(chan time.Time, 4)
	c.passWatchAfter = func(time.Duration) <-chan time.Time { return wake }

	end := c.beginPass()
	defer end()
	release := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = c.passStep("deliverAuthorizedRevisions", func() error {
			<-release
			return nil
		})
	}()
	eventually(t, "the step to be named", func() bool {
		return c.Health().PassWork == "step deliverAuthorizedRevisions"
	})
	clock.advance(factoryPassStuckAfter + time.Minute)
	wake <- clock.now()
	eventually(t, "the stuck pass to be logged", func() bool {
		return strings.Contains(sink.String(), "still running")
	})
	logged := sink.String()
	if !strings.Contains(logged, `doing="step deliverAuthorizedRevisions"`) {
		t.Fatalf("the warning does not name the step:\n%s", logged)
	}
	close(release)
	<-done
}

// A stack dump prunes older dumps to factoryStuckDumpKeep and keeps the newest.
func TestWriteStuckDumpPrunes(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 21, 15, 24, 53, 0, time.UTC)
	var newest string
	for i := 0; i < factoryStuckDumpKeep+2; i++ {
		path, err := writeStuckDump(dir, base.Add(time.Duration(i)*time.Second))
		if err != nil {
			t.Fatalf("writeStuckDump: %v", err)
		}
		newest = path
	}
	entries, err := filepath.Glob(filepath.Join(dir, "*.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != factoryStuckDumpKeep {
		t.Fatalf("%d dumps remain, want %d", len(entries), factoryStuckDumpKeep)
	}
	want := base.Add(time.Duration(factoryStuckDumpKeep+1) * time.Second)
	if filepath.Base(newest) != want.Format("20060102T150405Z")+".txt" {
		t.Fatalf("newest dump is %s, want the newest kept", newest)
	}
	if _, err := os.Stat(newest); err != nil {
		t.Fatalf("the newest dump was pruned: %v", err)
	}
	for i := 0; i < 2; i++ {
		name := filepath.Join(dir, base.Add(time.Duration(i)*time.Second).Format("20060102T150405Z")+".txt")
		if _, err := os.Stat(name); !os.IsNotExist(err) {
			t.Fatalf("%s should have been pruned", name)
		}
	}
}

// A stuck pass writes one dump, and health names it.
func TestStuckPassWritesOneDump(t *testing.T) {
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
	wake := make(chan time.Time, 4)
	c.passWatchAfter = func(time.Duration) <-chan time.Time { return wake }

	end := c.beginPass()
	defer end()
	clock.advance(factoryPassStuckAfter + time.Minute)
	wake <- clock.now()
	eventually(t, "the stuck pass to be logged", func() bool {
		return strings.Contains(sink.String(), "still running")
	})
	wake <- clock.now()
	time.Sleep(20 * time.Millisecond)

	entries, err := filepath.Glob(filepath.Join(c.stuckDir, "*.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("%d dumps written, want one", len(entries))
	}
	if got := c.Health().StuckDump; got != entries[0] {
		t.Fatalf("health stuck dump = %q, want %q", got, entries[0])
	}
}

// A pass stuck for fifteen minutes asks for a forced restart, not at ten.
func TestStuckPassRequestsRestartAt15m(t *testing.T) {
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
	wake := make(chan time.Time, 4)
	c.passWatchAfter = func(time.Duration) <-chan time.Time { return wake }
	reasons := make(chan string, 2)
	c.SetSelfRestart(func(r string) { reasons <- r })

	end := c.beginPass()
	defer end()
	clock.advance(10 * time.Minute)
	wake <- clock.now()
	eventually(t, "the pass to be warned about", func() bool {
		return strings.Contains(sink.String(), "still running")
	})
	eventually(t, "the pass to finish its check", func() bool {
		return factoryLockedRead(&c.healthMu, func() bool { return c.health.passWarnedAt.Equal(clock.now()) })
	})
	select {
	case r := <-reasons:
		t.Fatalf("a restart was asked at 10m: %s", r)
	default:
	}

	clock.advance(5 * time.Minute)
	wake <- clock.now()
	select {
	case r := <-reasons:
		if !strings.Contains(r, "stuck for 15m") {
			t.Fatalf("restart reason = %q, want the stuck pass's 15m", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no restart was asked at 15m")
	}
}

// Past two self-restarts an hour, nothing restarts and health says stuck.
func TestRestartCapReportsStuck(t *testing.T) {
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
	wake := make(chan time.Time, 4)
	c.passWatchAfter = func(time.Duration) <-chan time.Time { return wake }
	reasons := make(chan string, 2)
	c.SetSelfRestart(func(r string) { reasons <- r })
	now := clock.now()
	path := filepath.Join(c.stuckDir, "restarts.json")
	if err := saveRestartLedger(path, factoryRestartLedger{At: []time.Time{now.Add(-30 * time.Minute), now.Add(-10 * time.Minute)}}); err != nil {
		t.Fatal(err)
	}

	end := c.beginPass()
	defer end()
	clock.advance(factoryPassRestartAfter)
	wake <- clock.now()
	eventually(t, "the scheduler to be reported stuck", func() bool {
		return c.Health().Scheduler == factorySchedulerStuck
	})
	h := c.Health()
	if !strings.Contains(h.LastError, h.StuckDump) {
		t.Fatalf("last error %q does not name the dump %q", h.LastError, h.StuckDump)
	}
	select {
	case r := <-reasons:
		t.Fatalf("a restart was asked past the cap: %s", r)
	case <-time.After(20 * time.Millisecond):
	}
}

// The restart ledger survives a reload and counts only the last hour.
func TestRestartLedgerSurvivesReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "restarts.json")
	now := time.Date(2026, 12, 21, 15, 24, 53, 0, time.UTC)
	l := factoryRestartLedger{At: []time.Time{now.Add(-2 * time.Hour), now.Add(-30 * time.Minute), now.Add(-10 * time.Minute)}}
	if err := saveRestartLedger(path, l); err != nil {
		t.Fatal(err)
	}
	loaded := loadRestartLedger(path)
	if got := loaded.within(now, time.Hour); got != 2 {
		t.Fatalf("within = %d after reload, want 2", got)
	}
}

// A ledger that cannot be written never restarts the bridge.
func TestLedgerWriteFailureDoesNotRestart(t *testing.T) {
	sink := &syncBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(sink, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	blocked := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(blocked, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	clock := newResilienceClock()
	c := NewFactoryController(s, &loopEffects{store: s}, clock.now)
	c.stuckDir = blocked
	wake := make(chan time.Time, 4)
	c.passWatchAfter = func(time.Duration) <-chan time.Time { return wake }
	called := make(chan string, 2)
	c.SetSelfRestart(func(r string) { called <- r })

	end := c.beginPass()
	defer end()
	clock.advance(factoryPassRestartAfter)
	wake <- clock.now()
	eventually(t, "the scheduler to be reported stuck", func() bool {
		return c.Health().Scheduler == factorySchedulerStuck
	})
	select {
	case r := <-called:
		t.Fatalf("a restart was asked when the ledger could not be written: %s", r)
	case <-time.After(20 * time.Millisecond):
	}
}

// Without a self-restart seam the watchdog only dumps and reports.
func TestNoSelfRestartSeamOnlyReports(t *testing.T) {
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
	wake := make(chan time.Time, 4)
	c.passWatchAfter = func(time.Duration) <-chan time.Time { return wake }
	ledgerPath := filepath.Join(c.stuckDir, "restarts.json")

	for pass := 1; pass <= factoryPassRestartCap; pass++ {
		end := c.beginPass()
		clock.advance(factoryPassRestartAfter)
		wake <- clock.now()
		eventually(t, "the pass to record its restart", func() bool {
			return len(loadRestartLedger(ledgerPath).At) == pass
		})
		eventually(t, "the pass to finish its check", func() bool {
			return factoryLockedRead(&c.healthMu, func() bool { return c.health.restartAsked })
		})
		if h := c.Health(); h.Scheduler == factorySchedulerStuck {
			t.Fatalf("pass %d reported stuck before the cap", pass)
		}
		end()
	}
	end := c.beginPass()
	defer end()
	clock.advance(factoryPassRestartAfter)
	wake <- clock.now()
	eventually(t, "the scheduler to be reported stuck", func() bool {
		return c.Health().Scheduler == factorySchedulerStuck
	})
	if got := len(loadRestartLedger(ledgerPath).At); got != factoryPassRestartCap {
		t.Fatalf("%d restarts recorded past the cap, want %d", got, factoryPassRestartCap)
	}
}

// A watcher whose pass already returned must not restart the next pass or mark
// it as already restarted.
func TestStaleWatcherDoesNotRestartTheNextPass(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	clock := newResilienceClock()
	c := NewFactoryController(s, &loopEffects{store: s}, clock.now)
	c.passWatchAfter = func(time.Duration) <-chan time.Time { return make(chan time.Time) }
	reasons := make(chan string, 2)
	c.SetSelfRestart(func(r string) { reasons <- r })

	endFirst := c.beginPass()
	firstStart := factoryLockedRead(&c.healthMu, func() time.Time { return c.health.passStartedAt })
	endFirst()
	// The next pass begins at a later time than the one that returned.
	clock.advance(time.Minute)

	end := c.beginPass()
	defer end()
	clock.advance(factoryPassRestartAfter)

	c.restartStuckPass(firstStart)

	if factoryLockedRead(&c.healthMu, func() bool { return c.health.restartAsked }) {
		t.Fatal("a stale watcher marked the next pass as already restarted")
	}
	if got := len(loadRestartLedger(filepath.Join(c.stuckDir, "restarts.json")).At); got != 0 {
		t.Fatalf("a stale watcher recorded %d restarts, want 0", got)
	}
	select {
	case r := <-reasons:
		t.Fatalf("a stale watcher asked for a restart: %s", r)
	case <-time.After(20 * time.Millisecond):
	}
}
