package index

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

type Watcher struct {
	root     string
	debounce time.Duration
	run      func(ctx context.Context) error
	log      *slog.Logger
	// ready, when set, is called synchronously once the watch set is installed
	// and immediately before the event loop starts. Tests use it as a
	// deterministic readiness signal instead of sleeping. Production leaves it
	// nil, and a nil hook does nothing.
	ready func()
	// events, when set, replaces the fsnotify event channel Run selects on.
	// Tests use it to close the channel and exercise the shutdown drain
	// without depending on an inotify instance failing. Production leaves it
	// nil and Run uses fsw.Events.
	events <-chan fsnotify.Event
	wg     sync.WaitGroup
}

func NewWatcher(root string, debounce time.Duration, run func(ctx context.Context) error, log *slog.Logger) *Watcher {
	if debounce <= 0 {
		debounce = time.Second
	}
	if log == nil {
		log = slog.Default()
	}
	return &Watcher{root: root, debounce: debounce, run: run, log: log}
}

func (w *Watcher) Name() string { return "index-watcher" }

func (w *Watcher) Run(ctx context.Context) error {
	// Drain in-flight indexing passes on every return path. Run can leave the
	// event loop three ways — cancellation, a closed fsw.Events channel, a
	// closed fsw.Errors channel — and the latter two return while a pass
	// started moments earlier may still be writing to SQLite. Returning
	// without joining it hands the caller a "watcher stopped" signal that is
	// not true yet.
	defer w.wg.Wait()

	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer fsw.Close()
	w.addRecursive(fsw, w.root)
	if w.ready != nil {
		w.ready()
	}

	timer := time.NewTimer(w.debounce)
	timer.Stop()
	dirty := false
	running := false
	rerun := false
	// finished is buffered with capacity 1. It is safe because the
	// single-run invariant holds: at most one run is in-flight at a
	// time, guarded by the running flag. The fire closure is the only
	// sender, and the select loop is the only receiver. If a future
	// change violates this invariant, the defensive select below
	// prevents a deadlock.
	finished := make(chan struct{}, 1)

	// events is the channel the loop selects on: production reads fsnotify's,
	// a test may substitute its own so it can close it and prove Run drains an
	// in-flight pass before returning.
	events := (<-chan fsnotify.Event)(fsw.Events)
	if w.events != nil {
		events = w.events
	}

	fire := func() {
		running = true
		dirty = false
		w.wg.Add(1)
		go func() {
			defer w.wg.Done()
			if err := w.run(ctx); err != nil {
				w.log.Warn("index watcher pass failed", "err", err)
			}
			select {
			case finished <- struct{}{}:
			default:
				// Channel is full (invariant violated); drop the
				// signal to avoid blocking. The running flag
				// remains true until the next loop iteration reads
				// the buffered signal.
			}
		}()
	}

	for {
		select {
		case <-ctx.Done():
			w.wg.Wait()
			return nil
		case ev, ok := <-events:
			if !ok {
				return nil
			}
			if w.ignored(ev.Name) {
				continue
			}
			if ev.Op&fsnotify.Create != 0 {
				if info, err := os.Stat(ev.Name); err == nil && info.IsDir() {
					w.addRecursive(fsw, ev.Name)
				}
			}
			dirty = true
			timer.Reset(w.debounce)
		case <-timer.C:
			if !dirty {
				continue
			}
			if running {
				rerun = true
				continue
			}
			fire()
		case <-finished:
			running = false
			if rerun || dirty {
				rerun = false
				fire()
			}
		case err, ok := <-fsw.Errors:
			if !ok {
				return nil
			}
			w.log.Warn("index watcher fsnotify error", "err", err)
		}
	}
}

func (w *Watcher) addRecursive(fsw *fsnotify.Watcher, dir string) {
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		if w.ignored(path) {
			return filepath.SkipDir
		}
		if err := fsw.Add(path); err != nil {
			w.log.Debug("index watcher could not watch dir", "dir", path, "err", err)
		}
		return nil
	})
}

func (w *Watcher) ignored(path string) bool {
	base := filepath.Base(path)
	return base == ".git" || strings.Contains(path, string(filepath.Separator)+".git"+string(filepath.Separator)) ||
		base == "node_modules" || base == ".marshal"
}
