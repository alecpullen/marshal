package acp

import (
	"context"
	"log/slog"
	"sync"

	"marshal/internal/acp/service"
	"marshal/internal/acpwire"
	"marshal/internal/app"
	"marshal/internal/app/session"
	"marshal/internal/watch"
)

// marshalViewers counts each session's marshal viewers (decision 1): the
// connections on a viewers host that have a marshal client subscribed to the
// session's status. A session with one is on someone's screen, so a wake
// resumes nothing by itself — the screen does.
type marshalViewers struct {
	mu     sync.Mutex
	counts map[string]int
}

// newMarshalViewers returns an empty counter.
func newMarshalViewers() *marshalViewers {
	return &marshalViewers{counts: map[string]int{}}
}

// add counts one more viewer of sessionID and returns its release. The release
// is idempotent, so a connection's cleanup and its forwarder's own end may both
// call it, in either order; a nil counter counts nothing.
func (v *marshalViewers) add(sessionID string) (release func()) {
	if v == nil {
		return func() {}
	}
	v.mu.Lock()
	v.counts[sessionID]++
	v.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			v.mu.Lock()
			defer v.mu.Unlock()
			if n := v.counts[sessionID]; n > 1 {
				v.counts[sessionID] = n - 1
				return
			}
			delete(v.counts, sessionID)
		})
	}
}

// any reports whether sessionID has a marshal viewer.
func (v *marshalViewers) any(sessionID string) bool {
	if v == nil {
		return false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.counts[sessionID] > 0
}

// bindDetachedResume binds rt's watch-resume hook to a resume through svc
// (decisions 2, 3). A host that serves viewers has no connection of its own
// bound to the session's turns — a viewer only reads — so the wake is the
// session's own: the hook runs the screen's own call, svc.Prompt with the
// watch's name and whether it repeats, on a goroutine so the watch's goroutine
// never waits for a turn.
//
// It does nothing when the config gate is off, an SDD gate is pending, a run is
// in flight, or the session has a marshal viewer: the second of those is the
// screen's to answer, and the last means the screen resumes the watch itself,
// exactly as bindWatchResume leaves a marshal connection's hook alone.
//
// A non-marshal connection's later binding replaces it, as bindWatchResume
// already does: the cell is replace-on-write.
func bindDetachedResume(rt *app.Runtime, svc *service.Session, sessionID string, viewers *marshalViewers, drain *drainGate) {
	if rt == nil || rt.WatchResume == nil || svc == nil {
		return
	}
	rt.WatchResume.Set(func(r watch.Report) {
		if !r.Resume || rt.State == nil {
			return
		}
		if !rt.State.ConfigSnapshot().Watch.ResumeEnabled {
			return
		}
		if rt.State.SDDGate().Question != "" {
			return
		}
		// A run in flight drains its own reports at the turn's loop top, and a
		// second run would be refused anyway.
		if svc.Status().Run != nil {
			return
		}
		// A marshal viewer is the session's screen: it takes the latch and
		// sends the prompt itself.
		if viewers.any(sessionID) {
			return
		}
		// Record the wake if this fire raced the connection's own forwarder, then
		// claim it: the run this resume starts must continue the admission the
		// watch issued (plan 2 task 3), or a drain would report itself empty while
		// the turn it never counted runs.
		drain.watchEvent(sessionID, r.WatchID, r.Name, true, r.Mode == watch.ModeRepeat, false)
		wake := drain.consumeWake(sessionID, r.Name)
		// Another handler already delivers this fire, or the gate has not admitted
		// it: starting a second run would double-deliver one fire. A watch the
		// owner does not hold is no claim at all, and ordinary admission applies.
		if wake == nil && (drain.closed() || drain.armedWatch(sessionID, r.Name)) {
			return
		}
		go func() {
			// The watch's goroutine must not wait for a turn: the prompt runs
			// the session's turn, on the session's own goroutine.
			ctx := context.Background()
			if wake != nil {
				ctx = session.WithWorkReservation(ctx, wake)
			}
			_, err := svc.Prompt(ctx, acpwire.PromptParams{
				WatchResume: &acpwire.WatchResume{Name: r.Name, Repeat: r.Mode == watch.ModeRepeat},
			})
			drain.settleWake(wake)
			// A refused resume — the turn busy, the runner not built yet, the
			// session closing — leaves the report in the session's queue and
			// starts nothing, so say it: a wake that did nothing otherwise
			// looks exactly like one that ran (review A2).
			if err != nil {
				slog.Default().Warn("acp: a detached wake did not resume the session",
					"session", sessionID, "watch", r.Name, "err", err)
			}
		}()
	})
}
