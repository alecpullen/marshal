package bridge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"marshal/web/bridge/contract"
)

// lifecycleWaitDefault bounds how long an explicit lifecycle write waits for
// the start-up recovery of the same agent to settle before answering
// ErrAgentRecovering. A caller with its own deadline waits for the shorter of
// the two. Tests shorten it.
const lifecycleWaitDefault = 2 * time.Second

// recoverySettleTimeout bounds how long Close waits for a recovery attempt in
// flight. A start that will not answer must not hold shutdown open: the fleet
// is going away either way.
const recoverySettleTimeout = 5 * time.Second

// ErrAgentRecovering is what an explicit lifecycle write — Pause, Resume, a
// retirement — gets when the agent's start-up recovery is still driving it and
// did not settle within the wait. Nothing was started, parked or removed, so
// the write can simply be retried once recovery settles.
var ErrAgentRecovering = errors.New("bridge: agent is recovering; retry once it settles")

// RecoveryState is where one retained record stands in the daemon's start-up
// recovery. It is bridge-internal: GET /api/agents does not carry it yet (Plan
// 1.3 owns the additive contract fields and the per-agent reason), so the fleet
// screen learns it through Fleet.Recovery.
//
// The states are the ones an operator has to be able to tell apart: work that
// is waiting for room, work that is being brought back, work the operator
// paused, work that came back, and work recovery could not prove either way
// and therefore left for the operator to resume explicitly.
type RecoveryState string

const (
	// RecoveryNone means the record is not part of a start-up recovery: it is
	// live, absent, factory-owned, or was started by an explicit action.
	RecoveryNone RecoveryState = ""
	// RecoveryWaiting means the record is retained and eligible, and there was
	// no slot for it. It is woken by the next release.
	RecoveryWaiting RecoveryState = "waiting"
	// RecoveryRecovering means an attempt is driving the record right now.
	RecoveryRecovering RecoveryState = "recovering"
	// RecoveryPaused means the operator's persisted intent is paused, so
	// recovery left it alone.
	RecoveryPaused RecoveryState = "paused"
	// RecoveryReady means the attempt brought the record back.
	RecoveryReady RecoveryState = "ready"
	// RecoveryUncertain means the attempt failed. The record, its session id
	// and its checkout survive (F01); the operator resumes it explicitly.
	RecoveryUncertain RecoveryState = "needs-intervention"
)

// errRecoveryNoSlot is drainRecovery's "capacity is exhausted, leave the rest
// queued". It is not a failure: the record keeps its place and the next
// release wakes it.
var errRecoveryNoSlot = errors.New("start-up recovery: no slot is free")

// errRecoveryDraining is drainRecovery's "a drain holds admission, leave the
// rest queued". It is not a failure either: nothing was started, the record
// keeps its place, and the release that reopens admission wakes it.
var errRecoveryDraining = errors.New("start-up recovery: intake is draining")

// lifecycleEntry serializes the operations that drive one agent's runtime: a
// start-up recovery attempt, an explicit Pause, an explicit Resume and a
// retirement. Exactly one owner drives a given worker.
//
// It is deliberately not a lock held across the slow work. The owner marks the
// entry busy for the length of its operation, and an explicit write that finds
// it busy waits a bounded time and then answers ErrAgentRecovering rather than
// blocking until the HTTP client times out.
type lifecycleEntry struct {
	mu   sync.Mutex
	busy bool
	// idle is non-nil while busy and closed when the owner finishes, so a
	// waiter can wait on it without polling.
	idle chan struct{}
}

// try claims the entry, reporting whether it was free.
func (e *lifecycleEntry) try() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.busy {
		return false
	}
	e.busy = true
	e.idle = make(chan struct{})
	return true
}

// wait claims the entry, waiting while another owner holds it until ctx ends or
// the fleet closes.
func (e *lifecycleEntry) wait(ctx context.Context, closed <-chan struct{}) error {
	for {
		e.mu.Lock()
		if !e.busy {
			e.busy = true
			e.idle = make(chan struct{})
			e.mu.Unlock()
			return nil
		}
		idle := e.idle
		e.mu.Unlock()
		select {
		case <-idle:
		case <-ctx.Done():
			return fmt.Errorf("%w: %v", ErrAgentRecovering, ctx.Err())
		case <-closed:
			return fmt.Errorf("%w: the bridge is closing", ErrAgentRecovering)
		}
	}
}

// end releases the entry and wakes its waiters.
func (e *lifecycleEntry) end() {
	e.mu.Lock()
	e.busy = false
	if e.idle != nil {
		close(e.idle)
		e.idle = nil
	}
	e.mu.Unlock()
}

// recoveryQueue is the start-up restoration's own bookkeeping: the records it
// has not attempted yet, in record order, and what it has to say about each.
//
// The queue exists so a fleet with more retained records than slots still comes
// up: the excess is reported as waiting rather than blocking start-up, and the
// next slot release admits the next eligible record. Each record is attempted
// at most once per daemon start ("reattach provably-live work once"); a failed
// attempt leaves the record for the operator, which is F01's rule.
type recoveryQueue struct {
	mu    sync.Mutex
	state map[string]RecoveryState
	// reason is the daemon's own words for each state: a failed attempt's
	// error, why a pause outranks recovery, or that no slot was free. It is
	// what the operator acts on, so the agent view carries it as it is.
	reason map[string]string
	queue  []string
	// ctx is the queue's own context: recovery started by one daemon start
	// outlives that call, so it is detached from the caller's deadline and
	// cancelled by Close. stop is its cancel function.
	ctx  context.Context
	stop context.CancelFunc
	once sync.Once
	wg   sync.WaitGroup
	// workers tracks the drain's attempts, so shutdown can wait a bounded time
	// for one in flight. Adds are refused once closed, under mu, so no Add can
	// race a Wait.
	workers sync.WaitGroup
	closed  bool
	// admitted is closed once the records have been queue-assigned and
	// capacity reconciled against the workers that are already running. New
	// starts wait for it, so nothing is admitted ahead of the retained work.
	admitted  chan struct{}
	admitOnce sync.Once
	// wake carries one pending "a slot was released" signal.
	wake chan struct{}
	// deferred records that a drain kept this queue from being admitted, so the
	// release that reopens admission wakes it exactly once instead of leaving
	// the records to the next daemon start.
	deferred bool
}

// markRecoveryDeferred records that a drain deferred the whole pass. It is set
// where the gate is read, so a queue that was never deferred is never woken by
// a release that resumed something else.
func (f *Fleet) markRecoveryDeferred() {
	f.rec.mu.Lock()
	f.rec.deferred = true
	f.rec.mu.Unlock()
}

// takeRecoveryDeferred reports whether a drain deferred the queue, clearing the
// mark so one deferral is one wake.
func (f *Fleet) takeRecoveryDeferred() bool {
	f.rec.mu.Lock()
	defer f.rec.mu.Unlock()
	deferred := f.rec.deferred
	f.rec.deferred = false
	return deferred
}

// admitRecovery records that the retained records have been reconciled against
// capacity, so scheduled work and pins may start.
func (f *Fleet) admitRecovery() {
	f.rec.admitOnce.Do(func() {
		f.rec.mu.Lock()
		ch := f.rec.admitted
		f.rec.mu.Unlock()
		if ch != nil {
			close(ch)
		}
	})
}

// RecoveryAdmitted is closed once start-up recovery has reconciled every
// retained record against capacity. A caller that admits new work — the
// scheduler, pinned children, a poller — waits for it so a restore is never
// raced by a fresh start.
func (f *Fleet) RecoveryAdmitted() <-chan struct{} {
	f.rec.mu.Lock()
	defer f.rec.mu.Unlock()
	if f.rec.admitted != nil {
		return f.rec.admitted
	}
	// Recovery has not started: there is nothing to reconcile, so admission is
	// immediate. A closed channel of its own answers every caller.
	closed := make(chan struct{})
	close(closed)
	return closed
}

// addWorker registers a drain attempt, reporting false once shutdown has begun
// so no attempt starts behind Close.
func (f *Fleet) addRecoveryWorker() bool {
	f.rec.mu.Lock()
	defer f.rec.mu.Unlock()
	if f.rec.closed {
		return false
	}
	f.rec.workers.Add(1)
	return true
}

func (f *Fleet) doneRecoveryWorker() { f.rec.workers.Done() }

// startRecovery prepares the queue and starts its pump. The first call wins;
// later ones see the queue already running.
func (f *Fleet) startRecovery(ctx context.Context) {
	f.rec.once.Do(func() {
		qctx, stop := context.WithCancel(context.WithoutCancel(ctx))
		f.rec.mu.Lock()
		f.rec.ctx, f.rec.stop = qctx, stop
		if f.rec.state == nil {
			f.rec.state = make(map[string]RecoveryState)
		}
		if f.rec.wake == nil {
			f.rec.wake = make(chan struct{}, 1)
		}
		if f.rec.admitted == nil {
			f.rec.admitted = make(chan struct{})
		}
		f.rec.mu.Unlock()
		// A released slot admits the next queued record, so work beyond
		// capacity is woken by the release rather than waiting for the next
		// daemon restart.
		f.slots.setOnRelease(f.wakeRecovery)
		f.rec.wg.Add(1)
		go f.recoveryPump(qctx)
		// Work a drain deferred is released once this generation has
		// reconciled its retained records, so a replay never races the restore
		// of the same work and never starts before the queue has its places
		// (plan 3 task 2). A drain still in flight keeps the gate shut, so the
		// release is a no-op until it settles.
		f.rec.wg.Add(1)
		go func() {
			defer f.rec.wg.Done()
			select {
			case <-f.RecoveryAdmitted():
			case <-qctx.Done():
				return
			}
			f.releaseHeldIntake(qctx)
		}()
	})
}

// recoveryContext is the queue's own context: recovery outlives the call that
// started it, so this is not the caller's deadline. It is cancelled by Close.
func (f *Fleet) recoveryContext() context.Context {
	f.rec.mu.Lock()
	defer f.rec.mu.Unlock()
	if f.rec.ctx != nil {
		return f.rec.ctx
	}
	return context.Background()
}

// stopRecovery ends the queue's pump and waits a bounded time for an attempt in
// flight. A restore that will not answer must not hold shutdown open: the fleet
// is going away either way.
func (f *Fleet) stopRecovery() {
	f.rec.mu.Lock()
	stop := f.rec.stop
	// Closed under the same lock addWorker takes, so no attempt can register
	// behind shutdown and be left driving a worker this Close detaches.
	f.rec.closed = true
	f.rec.mu.Unlock()
	if stop == nil {
		return
	}
	stop()
	done := make(chan struct{})
	go func() {
		f.rec.wg.Wait()
		f.rec.workers.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(recoverySettleTimeout):
		slog.Default().Warn("webbridge: a start-up recovery attempt did not settle before shutdown")
	}
	// Work still queued is dropped: its records survive on disk for the next
	// start, and the pump is gone so nothing will pick it up here.
	f.rec.mu.Lock()
	f.rec.queue = nil
	f.rec.mu.Unlock()
}

// recoveryPump admits a queued record whenever a slot is released, until the
// fleet closes. It is what makes a released slot wake the next eligible record
// instead of leaving it waiting for the next daemon restart.
func (f *Fleet) recoveryPump(ctx context.Context) {
	defer f.rec.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case <-f.done:
			return
		case <-f.rec.wake:
			f.drainRecovery(ctx)
		}
	}
}

// wakeRecovery records that capacity may have changed. It must not block: it
// runs on a slot release.
func (f *Fleet) wakeRecovery() {
	select {
	case f.rec.wake <- struct{}{}:
	default:
	}
}

// agentLifecycle returns the agent's coordination entry, creating it on first
// use. The map is keyed by agent id because the operations it serializes are
// per agent.
func (f *Fleet) agentLifecycle(id string) *lifecycleEntry {
	f.lifecycleMu.Lock()
	defer f.lifecycleMu.Unlock()
	if f.lifecycles == nil {
		f.lifecycles = make(map[string]*lifecycleEntry)
	}
	e := f.lifecycles[id]
	if e == nil {
		e = &lifecycleEntry{}
		f.lifecycles[id] = e
	}
	return e
}

// beginLifecycle takes the agent's coordination entry for an explicit write.
// It waits a bounded time for a recovery attempt in flight: a caller that has
// no deadline of its own still gets an answer, and a caller that does waits for
// the shorter of the two.
func (f *Fleet) beginLifecycle(ctx context.Context, id string) (func(), error) {
	wait := f.lifecycleWait
	if wait <= 0 {
		wait = lifecycleWaitDefault
	}
	waitCtx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	e := f.agentLifecycle(id)
	if err := e.wait(waitCtx, f.done); err != nil {
		return nil, err
	}
	return e.end, nil
}

// tryBeginLifecycle claims the agent's coordination entry without waiting, for
// the start-up recovery's own attempt: a record another owner is already
// driving needs no second attempt.
func (f *Fleet) tryBeginLifecycle(id string) (func(), bool) {
	e := f.agentLifecycle(id)
	if !e.try() {
		return nil, false
	}
	return e.end, true
}

// setRecovery records what start-up recovery has to say about one record. A
// state set without a reason clears the one it had, so a reason never outlives
// the state it described.
func (f *Fleet) setRecovery(id string, state RecoveryState) {
	f.setRecoveryReason(id, state, "")
}

// setRecoveryReason records a record's state and the daemon's own words for
// it, atomically: the two are read together by the agent view, and a reader
// must never see a state with the reason of the one before it.
func (f *Fleet) setRecoveryReason(id string, state RecoveryState, reason string) {
	f.rec.mu.Lock()
	defer f.rec.mu.Unlock()
	if f.rec.state == nil {
		f.rec.state = make(map[string]RecoveryState)
	}
	if f.rec.reason == nil {
		f.rec.reason = make(map[string]string)
	}
	if state == RecoveryNone {
		delete(f.rec.state, id)
		delete(f.rec.reason, id)
		return
	}
	f.rec.state[id] = state
	if reason == "" {
		delete(f.rec.reason, id)
		return
	}
	f.rec.reason[id] = reason
}

// RecoveryReason is why one record is in the state Recovery reports. It is the
// daemon's own words, and empty when it has nothing to add.
func (f *Fleet) RecoveryReason(id string) string {
	f.rec.mu.Lock()
	defer f.rec.mu.Unlock()
	return f.rec.reason[id]
}

// Recovery reports where one retained record stands in the start-up recovery.
// A record the workspace no longer holds answers RecoveryNone, so a retired
// agent never reports a state it no longer has.
func (f *Fleet) Recovery(id string) RecoveryState {
	if _, ok := f.ws.Agent(id); !ok {
		return RecoveryNone
	}
	f.rec.mu.Lock()
	defer f.rec.mu.Unlock()
	return f.rec.state[id]
}

// RecoveryQueue reports the records waiting for a slot, in the order they will
// be attempted. It is the fleet screen's read of "excess records report
// waiting" until Plan 1.3 carries the state on the wire.
func (f *Fleet) RecoveryQueue() []string {
	f.rec.mu.Lock()
	defer f.rec.mu.Unlock()
	return append([]string(nil), f.rec.queue...)
}

// RecoveryView is where one agent stands in the start-up recovery, as
// GET /api/agents reports it: nil when the agent is not part of one, which is
// every live agent, every Factory worker and every retired record.
//
// The block is what the operator acts on, so it carries the four facts a
// surface needs and nothing it would have to infer: the state, the daemon's
// reason, the checkout whose files survived (F01), what is known about the
// lost turn, and the one operation available now.
func (f *Fleet) RecoveryView(a Agent) *contract.AgentRecovery {
	state := f.Recovery(a.ID)
	if state == RecoveryNone {
		return nil
	}
	return &contract.AgentRecovery{
		State:    contract.RecoveryState(state),
		Reason:   f.RecoveryReason(a.ID),
		Checkout: f.retainedCheckout(a),
		LastTurn: lostTurn(a),
		Action:   recoveryAction(state),
	}
}

// ErrLifecycleNotApplicable is what an explicit pause or resume answers when
// the operation does not apply to the agent's state. Nothing was written and
// nothing was started, parked or removed, so it is a definite refusal: the
// bridge's own words say why, and another attempt changes nothing until the
// agent's state does.
var ErrLifecycleNotApplicable = errors.New("bridge: the lifecycle action does not apply to this agent")

// lifecycleConflict reports why an explicit pause or resume does not apply to
// this agent's state, in the bridge's own words, or nil when it does.
//
// It is only the gate in front of Fleet.Pause and Fleet.Resume: the lifecycle
// is theirs, and this says whether sending it here makes sense at all. The
// three refusals are the states a lifecycle write cannot act on:
//
//   - a Factory worker's parking belongs to its Factory item, which owns the
//     worker's whole lifecycle (a pause written here would not survive a
//     restart, because Pause never persists a Factory worker's intent);
//   - a Factory worker parked with a live runtime is the Factory's to settle
//     before anyone resumes it;
//   - a record waiting for a capacity slot is the fleet's to move. Resuming it
//     explicitly would take a slot out of order, and the operator has a wait
//     rather than an action (the contract reports action "wait" for it).
//
// A still-recovering agent is not refused here: Pause and Resume answer it
// 503 with a Retry-After through beginLifecycle, which is the honest answer —
// the same write does succeed once the attempt settles.
func (f *Fleet) lifecycleConflict(id string, pause bool) error {
	a, ok := f.ws.Agent(id)
	if !ok {
		return fmt.Errorf("%w: agent %s", ErrUnknownAgent, id)
	}
	if a.FactoryItemID != "" {
		if pause {
			return fmt.Errorf("%w: agent %s belongs to a Factory item, which owns whether it is parked",
				ErrLifecycleNotApplicable, id)
		}
		if _, err := f.runtimeForAgent(id); err == nil && a.FactoryParked {
			return fmt.Errorf("%w: Factory worker %s is parked with a live or uncertain runtime, and only its Factory item may resume it",
				ErrLifecycleNotApplicable, id)
		}
		return nil
	}
	if !pause && f.Recovery(id) == RecoveryWaiting {
		return fmt.Errorf("%w: agent %s is waiting for a capacity slot, and the fleet admits it when one frees",
			ErrLifecycleNotApplicable, id)
	}
	return nil
}

// AgentStatusOf reports one agent exactly as GET /api/agents reports it, so an
// explicit lifecycle action answers with the row a client already knows how to
// read. It is built by the same Snapshot the fleet list serves, so the two can
// never describe an agent differently.
//
// It reports false for an agent the workspace no longer holds.
func (f *Fleet) AgentStatusOf(id string) (AgentStatus, bool) {
	for _, st := range f.Snapshot() {
		if st.ID == id {
			return st, true
		}
	}
	return AgentStatus{}, false
}

// retainedCheckout is the directory whose files survive whatever happened to
// the agent's runtime: the private tree a git-sourced agent was given, or the
// project itself for a local one, which never had a tree of its own to lose
// (F01).
func (f *Fleet) retainedCheckout(a Agent) string {
	if a.SourceKind != "git" {
		return a.Project
	}
	if a.WorkSubpath != "" {
		return filepath.Join(f.stateDir, a.WorkSubpath)
	}
	return workspaceDirFor(f.stateDir, a.ID)
}

// lostTurn is what the daemon can still say about the turn a restart lost. A
// record marked in flight when the child went away was interrupted; anything
// else is unknown, because a historical "busy" value or a container that is
// still alive cannot prove a model turn finished.
func lostTurn(a Agent) contract.TurnState {
	if a.Interrupted {
		return contract.TurnInterrupted
	}
	return contract.TurnUnknown
}

// recoveryAction is the one operation available to the operator for a record
// in this state. A waiting or recovering record is the fleet's to move, so
// there is nothing to send; a paused or uncertain one is the operator's to
// resume; a restored one needs nothing.
func recoveryAction(state RecoveryState) contract.RecoveryAction {
	switch state {
	case RecoveryPaused, RecoveryUncertain:
		return contract.RecoveryActionResume
	case RecoveryWaiting, RecoveryRecovering:
		return contract.RecoveryActionWait
	default:
		return contract.RecoveryActionNone
	}
}

// RecoverySummary is the fleet-wide half of the recovery picture GET
// /api/daemon reports: the capacity agents are admitted with and how much
// retained work stands in each state. It is nil when there is nothing to
// report, so a daemon that never restarted with work retained does not grow
// the field — and a client must not read its absence as "nothing is
// recovering".
func (f *Fleet) RecoverySummary() *contract.DaemonRecovery {
	f.rec.mu.Lock()
	counts := map[RecoveryState]int{}
	for _, state := range f.rec.state {
		counts[state]++
	}
	queued := append([]string(nil), f.rec.queue...)
	f.rec.mu.Unlock()
	if len(counts) == 0 && len(queued) == 0 {
		return nil
	}
	running, _ := f.slots.stats()
	return &contract.DaemonRecovery{
		Capacity:          f.slots.limit,
		Running:           running,
		Waiting:           len(queued),
		Queued:            queued,
		Recovering:        counts[RecoveryRecovering],
		Paused:            counts[RecoveryPaused],
		Ready:             counts[RecoveryReady],
		NeedsIntervention: counts[RecoveryUncertain],
	}
}

// enqueueRecovery appends records to the attempt queue, skipping ones already
// queued.
func (f *Fleet) enqueueRecovery(ids ...string) {
	f.rec.mu.Lock()
	defer f.rec.mu.Unlock()
	have := make(map[string]bool, len(f.rec.queue))
	for _, id := range f.rec.queue {
		have[id] = true
	}
	for _, id := range ids {
		if have[id] {
			continue
		}
		have[id] = true
		f.rec.queue = append(f.rec.queue, id)
		if f.rec.state != nil {
			if _, set := f.rec.state[id]; !set {
				f.rec.state[id] = RecoveryWaiting
			}
		}
	}
}

// dequeueRecovery removes one record from the attempt queue, if it is there.
// An explicit Resume or a retirement calls it so recovery does not attempt work
// another owner has taken.
func (f *Fleet) dequeueRecovery(id string) {
	f.rec.mu.Lock()
	defer f.rec.mu.Unlock()
	for i, queued := range f.rec.queue {
		if queued != id {
			continue
		}
		f.rec.queue = append(f.rec.queue[:i], f.rec.queue[i+1:]...)
		return
	}
}

// nextRecovery pops the head of the attempt queue.
func (f *Fleet) nextRecovery() (string, bool) {
	f.rec.mu.Lock()
	defer f.rec.mu.Unlock()
	if len(f.rec.queue) == 0 {
		return "", false
	}
	id := f.rec.queue[0]
	f.rec.queue = f.rec.queue[1:]
	return id, true
}

// requeueRecovery puts a record back at the head of the attempt queue.
func (f *Fleet) requeueRecovery(id string) {
	f.rec.mu.Lock()
	defer f.rec.mu.Unlock()
	f.rec.queue = append([]string{id}, f.rec.queue...)
	if f.rec.state != nil {
		f.rec.state[id] = RecoveryWaiting
	}
}

// requeueRecoveryForCapacity puts a record back at the head of the attempt
// queue after an attempt found no room, and re-signals capacity when there is
// some.
//
// The re-signal closes a lost wakeup: the release that freed a slot may have
// landed between the attempt's tryAcquire failing and this requeue, and its
// wake then found an empty queue — leaving the record in RecoveryWaiting with
// nobody coming back for it.
func (f *Fleet) requeueRecoveryForCapacity(id string) {
	f.requeueRecovery(id)
	if f.slots.available() > 0 {
		f.wakeRecovery()
	}
}

// drainRecovery attempts queued records with bounded concurrency and reports
// the failures it saw. A record that cannot get a slot keeps its place, so the
// next release wakes it.
//
// Concurrency is bounded by the slot pool: no more attempts run at once than
// there is capacity for, and an attempt that finds the pool full puts its
// record back rather than starting beside it.
func (f *Fleet) drainRecovery(ctx context.Context) []error {
	queued := len(f.RecoveryQueue())
	if queued == 0 {
		return nil
	}
	// A restore is a fresh start, so a drain that has not settled defers the
	// whole pass: every queued record keeps its place and its slot is never
	// taken. The release that reopens admission wakes the queue, so nothing
	// waits for the next daemon start.
	//
	// A hand-over's opening fence is deliberately not that gate. Restoring the
	// records is what reattaches the agents whose gates it is waiting to open, so
	// deferring the pass on the fence the pass exists to lift would be a daemon
	// that never admits anything again (fast restart, R3, Decision 4).
	if f.recoveryGateClosed() {
		f.markRecoveryDeferred()
		return nil
	}
	workers := f.recoveryWorkers(queued)
	if workers <= 0 {
		// Every slot is in use. The queue keeps its order and the next release
		// wakes it, so start-up does not wait for capacity.
		return nil
	}

	var mu sync.Mutex
	var errs []error
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		if !f.addRecoveryWorker() {
			// Shutdown has begun: this attempt is not started behind Close.
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer f.doneRecoveryWorker()
			for {
				if ctx.Err() != nil {
					return
				}
				id, ok := f.nextRecovery()
				if !ok {
					return
				}
				err := f.recoverOne(ctx, id)
				switch {
				case errors.Is(err, errRecoveryNoSlot), errors.Is(err, errRecoveryDraining):
					// The record keeps its place, and the release that freed
					// capacity or reopened admission wakes the queue.
					f.requeueRecoveryForCapacity(id)
					return
				case err != nil:
					mu.Lock()
					errs = append(errs, err)
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()
	return errs
}

// recoveryWorkers bounds how many recovery attempts may run at once: one per
// free slot, and never more than there is work for. An unbounded pool recovers
// as many records as it has.
func (f *Fleet) recoveryWorkers(queued int) int {
	var workers int
	if f.slots.limit <= 0 {
		workers = queued
	} else {
		workers = f.slots.available()
	}
	if workers > queued {
		workers = queued
	}
	return workers
}

// recoverOne makes one at-most-once attempt to bring one retained record back.
//
// It takes the agent's coordination entry first, so an explicit Resume, Pause
// or retirement either finished before the attempt or waits for it. The record
// is re-read under that entry: a retirement or a pause that landed since the
// queue was built is honoured rather than restarted.
func (f *Fleet) recoverOne(ctx context.Context, id string) error {
	release, ok := f.tryBeginLifecycle(id)
	if !ok {
		// Another owner is driving this agent right now. Recovery does not
		// need a second attempt: that owner either brings the record back or
		// leaves it for the operator.
		return nil
	}
	defer release()

	a, ok := f.ws.Agent(id)
	if !ok {
		// Retired while queued. Nothing was started, so nothing is owed.
		f.setRecovery(id, RecoveryNone)
		return nil
	}
	if a.FactoryItemID != "" {
		// The Factory owns its workers' recovery; it is not ours to attempt.
		f.setRecovery(id, RecoveryNone)
		return nil
	}
	if a.DesiredLifecycle == DesiredPaused {
		// An explicit pause: the operator's intent outranks recovery.
		f.setRecoveryReason(id, RecoveryPaused, "paused by an explicit request, so recovery left it alone")
		return nil
	}
	if _, err := f.runtimeForAgent(id); err == nil {
		f.setRecoveryReason(id, RecoveryReady, "it was still running, so recovery reattached it")
		return nil
	}
	// Admission before the slot is taken: a drain that has not settled defers the
	// restore, and the record keeps its place rather than consuming capacity for
	// work that cannot start. An in-memory slot waiter is not a durable record of
	// this work, which is why the gate is here and not at the acquire. A
	// hand-over's opening fence does not defer it: this restore is the reattach
	// that fence is waiting for (fast restart, R3, Decision 4).
	if f.recoveryGateClosed() {
		f.markRecoveryDeferred()
		return errRecoveryDraining
	}
	if !f.slots.tryAcquire() {
		// No room. The record keeps its place in the queue; the next release
		// wakes it.
		return errRecoveryNoSlot
	}
	f.setRecoveryReason(id, RecoveryRecovering, "restoring its session and its retained checkout")
	rt, err := f.startRuntime(ctx, a)
	if err != nil {
		// A restoration that fails is not a retirement (F01): the record, its
		// session and its checkout survive, and the failed attempt's runtime is
		// released exactly once. The operator resumes it explicitly.
		if rerr := f.abandonRecovery(id); rerr != nil {
			err = fmt.Errorf("reattach agent %s: %w; runtime stop unconfirmed: %v", id, err, rerr)
		} else {
			err = fmt.Errorf("reattach agent %s: %w", id, err)
		}
		f.setRecoveryReason(id, RecoveryUncertain, err.Error())
		return err
	}
	if err := f.restoreSession(ctx, rt, a); err != nil {
		if rerr := f.abandonRecovery(id); rerr != nil {
			err = fmt.Errorf("%w; runtime stop unconfirmed: %v", err, rerr)
		}
		f.setRecoveryReason(id, RecoveryUncertain, err.Error())
		return err
	}
	f.setRecoveryReason(id, RecoveryReady, "")
	return nil
}
