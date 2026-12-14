package watch

import (
	"context"
	"fmt"
	"time"

	"marshal/internal/pubsub"
	"marshal/internal/tools/native"
)

// sourceSampler dispatches to the real per-source sampler based on the
// watch's kind. It is the production sampler wired in NewManager.
type sourceSampler struct {
	deps Deps
}

func (s sourceSampler) Sample(ctx context.Context, w *watch) (Sample, error) {
	switch w.kind {
	case KindCommand:
		return s.sampleCommand(ctx, w)
	case KindFile:
		return s.sampleFile(ctx, w)
	case KindJob:
		return s.sampleJob(ctx, w)
	default:
		return Sample{}, fmt.Errorf("unknown watch kind %q", w.kind)
	}
}

// runWatch dispatches to the source-specific loop.
func (m *Manager) runWatch(w *watch) {
	defer m.wg.Done()
	if w.kind == KindJob {
		m.runJobWatch(w)
		return
	}
	m.runPollWatch(w)
}

// runPollWatch is the interval-poll loop for command/file sources. It samples
// on a ticker at the clamped interval.
func (m *Manager) runPollWatch(w *watch) {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-m.managerCtx.Done():
			return
		case <-w.ctx.Done():
			return
		case <-ticker.C:
			m.sampleOnce(w)
		}
	}
}

// runJobWatch is the event-driven loop for job sources. It subscribes to the
// job event stream FIRST, then does one synchronous state check (so a job
// already finished at registration fires deterministically), then fires when
// the watched job reaches a terminal state.
//
// The order matters: a job that reaches a terminal state between the check and
// the subscription would be invisible to both — the check saw it running, and
// the event was published before there was a subscriber. Subscribing first
// buffers that transition on the channel, so the loop's first receive delivers
// it. Subscribing also before the no-subscription early return keeps the two
// paths shaped the same for a caller that wires nothing.
func (m *Manager) runJobWatch(w *watch) {
	var ch <-chan pubsub.Event[native.JobEvent]
	if m.deps.SubscribeJobs != nil {
		var unsubscribe func()
		ch, unsubscribe = m.deps.SubscribeJobs(w.ctx)
		if unsubscribe != nil {
			defer unsubscribe()
		}
	}

	// Synchronous initial check: if the job is already terminal, fire
	// immediately and exit.
	if m.checkJobTerminal(w) {
		return
	}
	if ch == nil {
		// No subscription configured; just wait for shutdown (mirrors the
		// task-1 behavior so a bare job watch is inert, not erroring).
		select {
		case <-m.managerCtx.Done():
		case <-w.ctx.Done():
		}
		return
	}
	for {
		select {
		case <-m.managerCtx.Done():
			return
		case <-w.ctx.Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			if m.checkJobTerminalFromEvent(w, ev) {
				return
			}
		}
	}
}
