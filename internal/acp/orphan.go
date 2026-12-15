package acp

import (
	"context"
	"time"
)

// orphanPollBounds bound how often the orphan watcher samples, so a test with a
// short window does not wait a second for its first sample, and a long one does
// not spin.
const (
	minOrphanPoll = 10 * time.Millisecond
	maxOrphanPoll = time.Second
)

// watchOrphan calls exit once idle has held for the whole window, then returns.
// Work that arrives resets the window; ctx ends the watch.
//
// "Idle" is the caller's, so this stays a timer and nothing else: the listener
// decides what counts as work.
func watchOrphan(ctx context.Context, window time.Duration, idle func() bool, exit func()) {
	poll := window / 4
	if poll < minOrphanPoll {
		poll = minOrphanPoll
	}
	if poll > maxOrphanPoll {
		poll = maxOrphanPoll
	}
	ticker := time.NewTicker(poll)
	defer ticker.Stop()

	var idleSince time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if !idle() {
			idleSince = time.Time{}
			continue
		}
		if idleSince.IsZero() {
			idleSince = time.Now()
			continue
		}
		if time.Since(idleSince) >= window {
			exit()
			return
		}
	}
}

// orphanIdle reports whether nothing this host serves counts as work: the drain
// gate holds no admitted member, and no session reports a run, subagent, job,
// swarm or armed watch (fast restart, R1 decision 8).
//
// It is the drain membership's own accounting rather than a second notion of
// busy, so the two cannot disagree about whether a process is worth keeping.
func (h *agentHost) orphanIdle() bool {
	if h == nil {
		return true
	}
	if state := h.drain.state(); len(state.Members) > 0 {
		return false
	}
	return len(h.busy()) == 0
}
