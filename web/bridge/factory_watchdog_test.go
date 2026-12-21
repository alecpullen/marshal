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
