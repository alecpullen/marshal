package agent

import (
	"context"
	"sync"
	"time"
)

// offPathTitleArm is one turn's title call waiting for the turn's first
// provider stream event. It is armed once at turn start and consumed once by
// dispatchOffPathTitle, so every later event, retry and step of the turn is a
// no-op rather than a second call.
type offPathTitleArm struct {
	goal string
	// mgr is the manager read at arm time on the turn's own goroutine. It is
	// captured rather than read from the Runner when the call is issued,
	// because a mid-turn config reload (reloadAgentRuntime -> CopyFrom) can
	// rewrite the field, including to nil when titling is disabled or its
	// route does not resolve, and the goroutine must not observe a nil
	// interface or race the write.
	mgr TitleManager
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
}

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
	r.titleArm.Store(&offPathTitleArm{goal: goal, mgr: mgr, ctx: ctx})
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
	started := r.Now()
	if !group.goRun(cancel, func() {
		outcome := arm.mgr.OnUserTurn(ctx, arm.goal)
		r.recordOffPathTitle(started, outcome)
	}) {
		cancel()
	}
}

// recordOffPathTitle stores the sample and logs it. Info when it was slow or did
// not apply, Debug otherwise: the same rule the preflight line uses, so a
// healthy turn stays quiet.
func (r *Runner) recordOffPathTitle(started time.Time, outcome TitleOutcome) {
	if r.State == nil {
		return
	}
	d := r.Now().Sub(started)
	r.State.RecordOffPathTiming("title", d.Milliseconds(), string(outcome))
	msg := "title off-path"
	if d >= preflightWarnThreshold || outcome != TitleApplied {
		r.State.Logger().Info(msg, "duration_ms", d.Milliseconds(), "outcome", string(outcome))
		return
	}
	r.State.Logger().Debug(msg, "duration_ms", d.Milliseconds(), "outcome", string(outcome))
}
