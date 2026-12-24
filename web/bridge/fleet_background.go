package bridge

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// fleetCloseWait bounds how long Close waits for the loops it stopped.
const fleetCloseWait = 5 * time.Second

// fleetBackground tracks the loops that write in the state directory: Close
// stops them and waits for them, and for the notifier's deliveries in flight,
// so nothing lands in that directory after Close returns.
type fleetBackground struct {
	mu     sync.Mutex
	closed bool
	wg     sync.WaitGroup
	ctx    context.Context
	cancel context.CancelFunc
}

// goBackground runs one loop that writes in the state directory. run gets a
// context that ends when the fleet closes, and Close waits for it to return.
// After Close it does nothing.
func (f *Fleet) goBackground(run func(ctx context.Context)) {
	_ = f.tryGoBackground(run)
}

// tryGoBackground is goBackground answering whether the loop was started.
func (f *Fleet) tryGoBackground(run func(ctx context.Context)) bool {
	if f == nil || run == nil {
		return false
	}
	st := &f.bg
	st.mu.Lock()
	if st.closed {
		st.mu.Unlock()
		return false
	}
	if st.ctx == nil {
		st.ctx, st.cancel = context.WithCancel(context.Background())
	}
	ctx := st.ctx
	st.wg.Add(1)
	st.mu.Unlock()
	go func() {
		defer st.wg.Done()
		run(ctx)
	}()
	return true
}

// backgroundContext returns the context the fleet's background loops run on,
// which ends when the fleet closes. Nil means the fleet has already closed: no
// new background work can start.
func (f *Fleet) backgroundContext() context.Context {
	if f == nil {
		return nil
	}
	st := &f.bg
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.closed {
		return nil
	}
	if st.ctx == nil {
		st.ctx, st.cancel = context.WithCancel(context.Background())
	}
	return st.ctx
}

// waitBackground waits for every loop goBackground started and then for the
// notifier's deliveries in flight, for at most limit. It answers false when the
// time runs out.
func (f *Fleet) waitBackground(limit time.Duration) bool {
	if f == nil {
		return true
	}
	st := &f.bg
	st.mu.Lock()
	st.closed = true
	cancel := st.cancel
	st.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	done := make(chan struct{})
	go func() {
		st.wg.Wait()
		if f.notify != nil {
			f.notify.wait()
		}
		close(done)
	}()
	if limit <= 0 {
		<-done
		return true
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
	}
}

// closeBackground is Close's last step: stop and join the writers, warning
// rather than blocking a stop forever when one of them is stuck.
func (f *Fleet) closeBackground() {
	if !f.waitBackground(fleetCloseWait) {
		slog.Default().Warn("webbridge: background writers did not stop in time",
			"limit", fleetCloseWait)
	}
}
