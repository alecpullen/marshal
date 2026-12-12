package agent

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"marshal/internal/app/session"
)

// offPathTitleArm is one turn's title call waiting for the turn's first
// provider stream event. It is armed once at turn start and consumed once by
// dispatchOffPathTitle, so every later event, retry and step of the turn is a
// no-op rather than a second call.
type offPathTitleArm struct {
	goal string
	// mgr, state and now are read at arm time on the turn's own goroutine and
	// captured here. They are never re-read from the Runner when the call is
	// issued or sampled: a mid-turn config reload (reloadAgentRuntime ->
	// CopyFrom) rewrites those fields with no synchronisation, including to nil
	// when titling is disabled or its route does not resolve, and the goroutine
	// must not observe a nil interface, sample into the wrong session, or race
	// the write.
	mgr   TitleManager
	state *session.State
	now   func() time.Time
	// ctx is the TURN's context, not the provider attempt's: an attempt is
	// cancelled when its stream ends, and the title must outlive that until the
	// turn joins it. It is also what cancels the title on an interrupt or a
	// shutdown.
	ctx context.Context
}

// offPathGroup owns one turn's background title work. The turn joins it before
// RunTask returns, so a title cannot outlive the turn, and the turn itself is
// joined by the session's work gate before the conversation closes.
type offPathGroup struct {
	grace time.Duration

	mu     sync.Mutex
	closed bool
	cancel context.CancelFunc
	wg     sync.WaitGroup

	// graceExpired records that closeAndWait cancelled the call because the
	// grace ran out. The call's context is cancelled by the join's timer and by
	// an interrupt alike, so the group is the only place that can tell a title
	// the turn stopped waiting for (a timeout) from one the user stopped
	// (cancelled). Set under mu before cancel; read atomically after the call
	// returns.
	graceExpired atomic.Bool
}

// expired reports whether the join grace, rather than the turn's own context,
// cancelled the call.
func (g *offPathGroup) expired() bool { return g.graceExpired.Load() }

func newOffPathGroup(grace time.Duration) *offPathGroup {
	if grace <= 0 {
		grace = titleCallTimeout
	}
	return &offPathGroup{grace: grace}
}

// goRun starts fn unless the group is closed, in which case nothing runs and
// the caller keeps its own cancel. cancel stops fn and is used when the grace
// expires.
func (g *offPathGroup) goRun(cancel context.CancelFunc, fn func()) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return false
	}
	g.cancel = cancel
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		fn()
	}()
	return true
}

// closeAndWait refuses new work, gives the running call up to grace to finish,
// then cancels it and waits for its goroutine to return. Waiting is not
// optional: the goroutine writes session state, and the conversation must not
// close under it.
func (g *offPathGroup) closeAndWait() {
	g.mu.Lock()
	g.closed = true
	grace, cancel := g.grace, g.cancel
	g.mu.Unlock()

	done := make(chan struct{})
	go func() {
		g.wg.Wait()
		close(done)
	}()
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-done:
		return
	case <-timer.C:
	}
	if cancel != nil {
		// Recorded before the cancel so a call that returns because of it can
		// report a timeout rather than a cancellation nobody asked for.
		g.graceExpired.Store(true)
		cancel()
	}
	<-done
}

// armOffPathTitle records the turn's title call without making it. The caller
// measures it in the "title" phase span, which now costs no I/O.
func (r *Runner) armOffPathTitle(ctx context.Context, goal string) {
	r.titleArm.Store(nil)
	mgr := r.TitleManager
	if mgr == nil || r.State == nil || r.State.SubagentDepth() != 0 {
		return
	}
	// The state and clock are captured here too: the goroutine that records the
	// sample must not read Runner.State or Runner.Now, which a mid-turn reload
	// (CopyFrom) rewrites from another goroutine.
	now := r.Now
	if now == nil {
		now = time.Now
	}
	r.titleArm.Store(&offPathTitleArm{goal: goal, mgr: mgr, state: r.State, now: now, ctx: ctx})
}

// titleGrace is the time the turn gives the title after the answer completes.
// It is a join grace, not a call deadline: a call-time deadline would expire
// while the request is queued behind a single-backend main request.
func (r *Runner) titleGrace() time.Duration {
	if r.TitleManager == nil {
		return titleCallTimeout
	}
	if d := r.TitleManager.TitleTimeout(); d > 0 {
		return d
	}
	return titleCallTimeout
}

// dispatchOffPathTitle issues the turn's title call once the main request is
// provably in flight. It is called from the first provider stream event of the
// turn; the latch makes every later call a no-op.
func (r *Runner) dispatchOffPathTitle() {
	arm := r.titleArm.Swap(nil)
	if arm == nil {
		return
	}
	group := r.offPath
	if group == nil {
		return
	}
	ctx, cancel := context.WithCancel(arm.ctx)
	started := arm.now()
	if !group.goRun(cancel, func() {
		outcome := arm.mgr.OnUserTurn(ctx, arm.goal)
		recordOffPathTitle(arm.state, arm.now, started, outcome, group.expired())
	}) {
		cancel()
	}
}

// recordOffPathTitle stores the sample and logs it. Info when it was slow or did
// not apply, Debug otherwise: the same rule the preflight line uses, so a
// healthy turn stays quiet.
//
// It is a plain function rather than a Runner method on purpose: it runs on the
// title goroutine, so every value it uses — the session, the clock, the start
// time, the grace-expiry bit — is passed in from the turn that armed the call
// instead of being read from the Runner, whose fields a reload rewrites without
// synchronisation.
//
// graceExpired maps the join grace's cancellation to TitleTimeout. The title's
// context is cancelled both by an interrupt and by the grace running out, and
// the manager sees the same context.Canceled either way; the group's flag is
// the only thing that tells a title the turn stopped waiting for from one the
// user stopped. An outcome that completed anyway (applied, or kept without a
// call) is never rewritten.
func recordOffPathTitle(state *session.State, now func() time.Time, started time.Time, outcome TitleOutcome, graceExpired bool) {
	if state == nil {
		return
	}
	if graceExpired && (outcome == TitleCancelled || outcome == TitleError) {
		outcome = TitleTimeout
	}
	d := now().Sub(started)
	state.RecordOffPathTiming("title", d.Milliseconds(), string(outcome))
	msg := "title off-path"
	if d >= preflightWarnThreshold || outcome != TitleApplied {
		state.Logger().Info(msg, "duration_ms", d.Milliseconds(), "outcome", string(outcome))
		return
	}
	state.Logger().Debug(msg, "duration_ms", d.Milliseconds(), "outcome", string(outcome))
}
