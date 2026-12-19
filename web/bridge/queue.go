package bridge

import (
	"context"
	"sync"
)

// slots bounds how many agents run at once. Agents beyond the limit wait
// rather than being rejected: the operator asked for the work, and CPU
// and memory caps mean an unbounded fleet oversubscribes the host.
//
// A waiter here is memory only, and it is never a durable record of admitted
// work: nothing in this pool survives the process, so a start that a drain has
// to defer is refused at its admission point (intakeAdmission) before a slot is
// taken. A caller that acquires first and waits for a slot leaves work the
// daemon cannot account for, which is why the drain gate is always in front of
// the acquire rather than beside it.
//
// A zero limit means unbounded.
type slots struct {
	limit int

	mu      sync.Mutex
	running int
	waiting int
	// free is signalled once per release. It is buffered to the limit so
	// a release never blocks on an absent waiter.
	free chan struct{}
	// onRelease runs after a slot is returned, outside every lock. The
	// fleet uses it to admit the next record a start-up recovery has queued,
	// so a released slot wakes the next eligible record instead of leaving it
	// waiting for the next daemon restart. It must not block.
	onRelease func()
}

func newSlots(limit int) *slots {
	s := &slots{limit: limit}
	if limit > 0 {
		s.free = make(chan struct{}, limit)
	}
	return s
}

// acquire takes a slot, blocking until one is free or ctx is done.
func (s *slots) acquire(ctx context.Context) error {
	if s.limit <= 0 {
		s.mu.Lock()
		s.running++
		s.mu.Unlock()
		return nil
	}

	for {
		s.mu.Lock()
		if s.running < s.limit {
			s.running++
			s.mu.Unlock()
			return nil
		}
		s.waiting++
		s.mu.Unlock()

		select {
		case <-s.free:
			s.mu.Lock()
			s.waiting--
			s.mu.Unlock()
			// Loop rather than taking the slot directly: another waiter
			// may have won the race, and re-checking under the mutex is
			// what keeps running from exceeding limit.
		case <-ctx.Done():
			s.mu.Lock()
			s.waiting--
			s.mu.Unlock()
			return ctx.Err()
		}
	}
}

// tryAcquire takes a slot if one is free and reports whether it did, without
// waiting. Start-up recovery uses it so records beyond capacity are reported
// as waiting rather than blocking the daemon before it can serve.
func (s *slots) tryAcquire() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.limit > 0 && s.running >= s.limit {
		return false
	}
	s.running++
	return true
}

// setOnRelease installs the callback release runs once it has returned a slot.
// It is installed once, before recovery queues anything.
func (s *slots) setOnRelease(fn func()) {
	s.mu.Lock()
	s.onRelease = fn
	s.mu.Unlock()
}

// adoptRunning raises the running count to cover workers that are already
// running, so capacity is reconciled against them before a new start is
// admitted. It never lowers the count: a release that happened while the
// caller was counting must not be forgotten.
func (s *slots) adoptRunning(n int) {
	if n <= 0 {
		return
	}
	s.mu.Lock()
	if s.running < n {
		s.running = n
	}
	s.mu.Unlock()
}

// available reports how many slots could be taken right now. An unbounded pool
// reports one: it always has room, and a caller only needs "more than none".
func (s *slots) available() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.limit <= 0 {
		return 1
	}
	if free := s.limit - s.running; free > 0 {
		return free
	}
	return 0
}

// capacity reports the host's slot limit and how many slots are free now, for
// the factory's capacity report (multi-host factory design H5, decision 1). An
// unbounded pool reports a limit of zero and one free slot, exactly as
// available answers: it always has room.
func (s *slots) capacity() (limit, free int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.limit <= 0 {
		return 0, 1
	}
	free = s.limit - s.running
	if free < 0 {
		free = 0
	}
	return s.limit, free
}

// release returns a slot and wakes one waiter.
func (s *slots) release() {
	s.mu.Lock()
	released := false
	if s.running > 0 {
		s.running--
		released = true
	}
	waiting := s.waiting
	notify := s.onRelease
	s.mu.Unlock()

	if s.free != nil && waiting > 0 {
		select {
		case s.free <- struct{}{}:
		default:
		}
	}
	// A release that freed nothing is not capacity: a double release must not
	// wake a queued recovery into a slot that was never taken.
	if released && notify != nil {
		notify()
	}
}

// stats reports the current running and waiting counts, for the fleet UI.
func (s *slots) stats() (running, waiting int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running, s.waiting
}
