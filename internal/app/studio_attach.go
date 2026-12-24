package app

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"marshal/internal/app/session"
	"marshal/internal/daemon"
	"marshal/internal/tools/mcp"
	"marshal/internal/tools/registry"
)

// studioAttachBackoff is how long each retry waits after the previous attempt
// failed. It is a package variable, in the style of marshalEnrollTimeout, so a
// test can run the schedule immediately.
//
// Three retries after the build's one attempt: worst case roughly 7.5 s of
// waiting, all of it off the session's start. Each attempt is separately bounded
// by marshalEnrollTimeout, and an attempt that finds a daemon which was merely
// slow to start connects and stops the schedule.
var studioAttachBackoff = []time.Duration{500 * time.Millisecond, 2 * time.Second, 5 * time.Second}

// startStudioAttach starts this session's bounded background attach, if its
// build-time enrollment failed in a way another attempt could fix.
//
// It runs off the session's start: the build already made its one attempt, and
// everything here only ever adds tools later, so nothing can hold up a turn or
// fail a session. The worker is owned by the Runtime rather than by
// internal/worker — that registry holds long-lived duties bound to shutdown,
// and this is per-session work with a bounded schedule and a join at close.
//
// The worker derives from workCtx, and the closer appended here stops it, so
// Close cannot leave it running. Quiesce stops the same pair through
// stopStudioAttach, so a quiesced runtime has none either.
//
// A rebuild is the third owner: it replaces the registry and the manager this
// worker holds and closes the old manager, so it stops the worker before that
// close and arms a new one against the live pair (stopStudioAttach, and the two
// reload paths' own call to startStudioAttach).
func (rt *Runtime) startStudioAttach(cred *marshalStudioCredential, mgr *mcp.Manager, reg *registry.Registry, state *session.State) {
	if rt == nil || cred == nil || mgr == nil || reg == nil || state == nil {
		return
	}
	if !cred.willRetry() {
		return
	}
	ctx, cancel := context.WithCancel(rt.workCtx)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		rt.runStudioAttach(ctx, cred, mgr, reg, state)
	}()
	rt.mu.Lock()
	rt.studioAttachCancel, rt.studioAttachJoin = cancel, wg.Wait
	rt.mu.Unlock()
	rt.resourceClosers = append(rt.resourceClosers, rt.stopStudioAttach)
}

// stopStudioAttach cancels this session's background Studio attach worker and
// waits for it to finish. It is idempotent, and a worker stopped here writes
// nothing more: no attach, no notice.
//
// The join runs outside rt.mu, because the worker's own status recording takes
// that lock. Stopping is also what orders a rebuild against a close: the worker
// appends to the manager's client list during an attach, the manager keeps no
// lock of its own, and Close walks that same list — so the join must land before
// the old manager is closed.
func (rt *Runtime) stopStudioAttach() {
	if rt == nil {
		return
	}
	rt.mu.Lock()
	cancel, join := rt.studioAttachCancel, rt.studioAttachJoin
	rt.studioAttachCancel, rt.studioAttachJoin = nil, nil
	rt.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if join != nil {
		join()
	}
}

// runStudioAttach is the worker: one bounded schedule, one outcome.
//
// Each attempt re-runs enrollment through the same cell the build used, so the
// status the session reports tracks the retry and a later attempt never presents
// a credential minted by an earlier, now-stale answer. A cancelled worker writes
// nothing at all: no attach, no notice.
func (rt *Runtime) runStudioAttach(ctx context.Context, cred *marshalStudioCredential, mgr *mcp.Manager, reg *registry.Registry, state *session.State) {
	log := state.Logger()
	attempts := 0
	for _, delay := range studioAttachBackoff {
		if !studioAttachWait(ctx, delay) {
			return
		}
		attempts++
		started := time.Now()
		enrollment, retryable := enrollMarshalStudio(cred.homeDir, cred.projectRoot, cred.sessionID, cred.external)
		cred.record(enrollment, retryable)
		if ctx.Err() != nil {
			// Cancelled while the attempt was in flight: record what it learned
			// (the cell reflects reality) but neither attach nor notify.
			return
		}
		status := enrollment.Status
		// State, count and duration only: never the token, the socket's user
		// part or a project id (design D8).
		log.Info("marshal studio attach attempt",
			"attempt", attempts,
			"state", enrollmentState(status.State),
			"duration_ms", time.Since(started).Milliseconds(),
		)
		if status.State == daemon.MarshalStateConnected && enrollment.Token != "" {
			if opts, ok := cred.mcpOptions(state); ok {
				// A failed attach consumes the attempt rather than ending the
				// worker: the next attempt re-enrolls, so a credential that went
				// stale between the answer and the handshake cannot wedge it.
				//
				// The error itself is not logged: a transport failure is a
				// *url.Error over the daemon socket and carries its path, which
				// design D8 keeps out of the log. The state and the count are
				// the whole record of a failed attempt.
				if err := rt.attachStudio(ctx, mgr, reg, *opts); err != nil {
					log.Warn("marshal studio attach failed",
						"attempt", attempts,
						"state", enrollmentState(status.State),
					)
					continue
				}
				log.Info("marshal studio attach", "outcome", "attached", "tools", studioToolCount(reg))
				return
			}
		}
		if !retryable {
			// A decision — unsupported, ambiguous, or an answer waiting cannot
			// change — is not retried.
			log.Info("marshal studio attach", "outcome", "stopped",
				"reason", enrollmentState(status.State), "attempts", attempts)
			return
		}
	}
	if ctx.Err() != nil {
		return
	}
	status := cred.status()
	if !cred.connected() {
		rt.noticeStudioAttachGaveUp(state, cred, status)
	}
	log.Info("marshal studio attach", "outcome", "gave_up",
		"reason", enrollmentState(status.State), "attempts", attempts)
}

// attachStudio connects the built-in client and registers what it advertises.
//
// The registry is never held across the handshake: AttachMarshalStudio talks to
// the daemon, and RegisterTools is the only thing that touches the registry —
// taking its own lock per tool. RegisterTools reports a duplicate or otherwise
// unusable tool by logging and skipping it and returns nil, so a partial
// registration from an earlier attempt is not an error here.
func (rt *Runtime) attachStudio(ctx context.Context, mgr *mcp.Manager, reg *registry.Registry, opts mcp.MarshalStudioOptions) error {
	if err := mgr.AttachMarshalStudio(ctx, opts); err != nil {
		return err
	}
	if rt != nil && rt.conversation == conversationThread {
		// A thread's registry is its planning view: a late attach may add the
		// Studio's own tools and nothing from a user-configured server.
		return mgr.RegisterBuiltinStudioTools(reg)
	}
	return mgr.RegisterTools(reg)
}

// studioAttachWait waits out one backoff step, reporting whether the worker may
// go on. A zero delay (as tests use) still honours cancellation.
func studioAttachWait(ctx context.Context, delay time.Duration) bool {
	if err := ctx.Err(); err != nil {
		return false
	}
	if delay <= 0 {
		return true
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// studioToolCount is how many built-in tools the registry holds, for the one
// outcome log line. The count names no tool.
func studioToolCount(reg *registry.Registry) int {
	if reg == nil {
		return 0
	}
	prefix := "mcp." + mcp.MarshalStudioServerName + "."
	n := 0
	for _, tool := range reg.List() {
		if strings.HasPrefix(tool.Name, prefix) {
			n++
		}
	}
	return n
}

// noticeStudioAttachGaveUp posts the one notice a session whose retries were
// exhausted gets.
//
// It is posted only when the daemon's socket exists. A machine that runs no
// daemon is the ordinary embedded case: the user never asked for a Studio, and
// a warning about one would be noise on every plain session. There, the log line
// is the whole record (design D4).
func (rt *Runtime) noticeStudioAttachGaveUp(state *session.State, cred *marshalStudioCredential, status daemon.MarshalStatus) {
	if state == nil || cred == nil {
		return
	}
	if _, err := os.Stat(daemon.PathsFor(cred.homeDir).Socket); err != nil {
		// No daemon is installed here: this is an ordinary local session and
		// it never asked for a Studio. Stay silent; the log line is enough.
		return
	}
	state.SetNotice(session.Notice{
		Category: session.NoticeConfig,
		Severity: session.SeverityWarn,
		Message:  marshalStudioAttachMessage(status),
		Hint:     "The Studio was not reachable when this session started. Run `marshal daemon status`, then restart the session.",
		Source:   "mcp",
	})
}

// marshalStudioAttachMessage names the state the retries reached in words and
// nothing else — no token, no path, no project id.
func marshalStudioAttachMessage(status daemon.MarshalStatus) string {
	return fmt.Sprintf("Built-in Studio tools are unavailable: this session's enrollment is %s.",
		enrollmentState(status.State))
}
