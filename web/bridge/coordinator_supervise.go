package bridge

// coordinator_supervise.go is the home's independent worker: the part of a
// coordinated task that keeps going when every browser has closed.
//
// A task belongs to one daemon, and its work runs on the daemons that own the
// projects it was dispatched to. Between those two facts sits a gap the browser
// cannot fill: a dispatch whose answer was lost, a destination that went away
// mid-stop, a home process that restarted while an assignment was still
// dispatching. A person closing the laptop must not decide any of them.
//
// So the home runs one worker of its own, beside the coordinator store and
// independent of any request. Each pass reads durable state and does three
// things, in this order:
//
//   - it observes what every unresolved assignment now is, from the evidence the
//     daemon that owns it holds;
//   - it resumes a remote assignment that is still dispatching under the key it
//     was submitted with, which is what turns a lost reply into one outcome
//     instead of a second worker;
//   - it retries the stop of a task left stopping, so a destination that was
//     disconnected when the person pressed Stop settles when it comes back.
//
// Every step is idempotent and every step is durable before it is reported, so a
// restarted worker begins from the record rather than from what it last said.
// The worker announces what it learned on the fleet stream, which is how a
// screen that reconnected later cannot disagree with what the stream said.

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

const (
	// coordinatorWorkerInterval is how often the home re-reads durable state.
	// The pass is cheap when nothing is unresolved — it reads the store and
	// makes no call — so the interval is set by how quickly a person expects a
	// reconnected destination to settle, not by cost.
	coordinatorWorkerInterval = 20 * time.Second
	// coordinatorDestinationFreshness is how much newer an observation must be
	// before it is worth a disk write. A destination that answers every pass
	// with the same receipt is evidence that has not changed; recording the
	// same fact every twenty seconds would make each pass a write and would not
	// tell a screen anything it did not already have.
	coordinatorDestinationFreshness = 30 * time.Second
)

// coordinatorWorker is the home's independently supervised pass over durable
// state. It is a plain goroutine owned by the fleet, like the poller: web/bridge
// cannot import internal/worker, and the fleet's done channel is what stops it.
type coordinatorWorker struct {
	srv  *Server
	wake chan struct{}
	// observe is the worker's pass. It is a field so a test can count passes
	// while the barrier holds the worker; production always uses the
	// supervisor below.
	observe func(context.Context)
}

// coordinatorStartWorker starts the home worker for a daemon that keeps its
// coordinator state on disk.
//
// It runs one pass immediately, so a daemon that restarted with an assignment
// still dispatching resumes it at start-up rather than at the first tick, and
// one more on every signal the server sends when a host turns live.
func (s *Server) coordinatorStartWorker(fleet *Fleet) {
	if fleet == nil || fleet.done == nil || s.coordinator == nil {
		return
	}
	// The worker is also the thread worker: threads live in their own store
	// and must still deliver when the coordinator store cannot be opened.
	hasThreads := s.threads != nil && s.threads.store != nil
	if s.coordinator.store == nil && !hasThreads {
		return
	}
	// A server driven pass by pass — the option says who — starts none: its
	// goroutine would run its pass beside its driver's, and a pass written
	// beside its driver loses what either side just wrote.
	if s.noCoordinatorWorker {
		return
	}
	worker := &coordinatorWorker{
		srv:     s,
		wake:    make(chan struct{}, 1),
		observe: s.coordinatorSuperviseOnce,
	}
	s.coordinator.mu.Lock()
	s.coordinator.worker = worker
	s.coordinator.mu.Unlock()
	fleet.goBackground(worker.run)
}

// coordinatorWake asks the home worker for one immediate pass.
//
// It is called where a tunnel recovers: a destination that turns live is
// exactly the moment a task left stopping, or an assignment left dispatching,
// can be settled, so the pass should not wait for its next tick.
func (s *Server) coordinatorWake() {
	if s == nil || s.coordinator == nil {
		return
	}
	s.coordinator.mu.Lock()
	worker := s.coordinator.worker
	s.coordinator.mu.Unlock()
	if worker != nil {
		worker.wakeUp()
	}
}

// wakeUp signals one immediate pass. It never blocks: a signal while a pass is
// already pending adds nothing, because the pending pass will read the state
// the signal was about.
func (w *coordinatorWorker) wakeUp() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// startupBarrierOpens reports whether the barrier opened before the worker's
// fleet closed. Both channels can become ready together when recovery and
// shutdown race, so the barrier case must re-check done before a pass starts.
func startupBarrierOpens(barrier, done <-chan struct{}) bool {
	select {
	case <-done:
		return false
	default:
	}
	select {
	case <-barrier:
		select {
		case <-done:
			return false
		default:
			return true
		}
	case <-done:
		return false
	}
}

// run is the loop: one pass at start-up, one on every wake, and one on each
// tick, which is the backstop for anything no signal reported. ctx is the
// fleet's background context, which ends when the fleet closes.
func (w *coordinatorWorker) run(ctx context.Context) {
	done := ctx.Done()
	// A daemon recovering Factory work must not resume durable assignments
	// before that recovery has admitted work. The wake channel is buffered, so
	// a host report that arrives while held is queued for the first pass after
	// the barrier opens.
	if barrier := w.srv.startupBarrier; barrier != nil && !startupBarrierOpens(barrier, done) {
		return
	}
	observe := func() {
		passCtx, cancel := context.WithTimeout(ctx, 3*coordinatorWorkerInterval)
		defer cancel()
		pass := w.observe
		if pass == nil {
			pass = w.srv.coordinatorSuperviseOnce
		}
		pass(passCtx)
	}
	observe()
	ticker := time.NewTicker(coordinatorWorkerInterval)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-w.wake:
			observe()
		case <-ticker.C:
			observe()
		}
	}
}

// coordinatorSuperviseOnce is one pass over durable state: observation first,
// then the resumptions that observation makes safe.
//
// It is exported to this package only so a test can drive a pass without waiting
// for a tick; the daemon itself reaches it through the worker.
func (s *Server) coordinatorSuperviseOnce(ctx context.Context) {
	svc, err := s.coordinatorAvailable()
	if err != nil {
		// The coordinator store may be unreadable while threads are not:
		// still deliver their waiting messages.
		s.threadPass(ctx)
		s.threadFollowPass(ctx, s.coordinatorNow())
		s.issuePlanPass(ctx)
		return
	}
	// The primary conversation's agent is ensured first: at start-up, after the
	// start-up barrier, and whenever a pass finds it not running (D1). A task
	// no pass has made primary has no agent to start.
	s.coordinatorAgentPass(ctx)
	// Threads deliver their waiting messages on the same pass (T35): each
	// open thread with a message waiting starts its agent when needed and
	// hands the message over once.
	s.threadPass(ctx)
	s.threadFollowPass(ctx, s.coordinatorNow())
	s.issuePlanPass(ctx)
	// A decision whose facts have moved is settled here rather than left with
	// buttons that no longer mean anything (D14): the pass re-reads the basis of
	// every open one, which costs the factory a read and no model a turn.
	s.coordinatorSupersedeLapsedDecisions()
	// The watch runs every pass too (MA-3, D5): what the factory did since
	// the watcher last read it, held in watch.json until an update says it.
	//
	// A pass in a ctx already cancelled is left to the worker's next pass.
	if ctx.Err() == nil {
		s.coordinatorWatchPass(s.coordinatorNow())
		s.marshalLanePass()
	}
	tasks, err := svc.store.List()
	if err != nil {
		slog.Default().Warn("webbridge: coordinator worker cannot read its store", "err", err)
		return
	}
	for _, task := range tasks {
		if ctx.Err() != nil {
			return
		}
		switch task.Status {
		case contract.CoordinatorTaskOpen:
			s.coordinatorSuperviseOpenTask(ctx, task)
		case contract.CoordinatorTaskStopping:
			s.coordinatorSuperviseStoppingTask(ctx, task)
		}
	}
}

// coordinatorSuperviseOpenTask resumes one open task's unresolved remote work
// and records what observation learned.
//
// A local assignment is observed and never resumed here: the intake queue and
// the worker's own record already reconcile it, and starting local work without
// a person asking is not the home worker's job. A remote one is resumed, because
// a submission sent over a tunnel has an answer that can be lost, and the key it
// was sent under is what makes the resumption the same submission.
func (s *Server) coordinatorSuperviseOpenTask(ctx context.Context, task contract.CoordinatorTask) {
	svc, err := s.coordinatorAvailable()
	if err != nil {
		return
	}
	records, err := svc.store.Assignments(task.ID)
	if err != nil {
		return
	}
	for _, rec := range records {
		if ctx.Err() != nil {
			return
		}
		if !s.coordinatorAssignmentRemote(rec.Assignment) {
			continue
		}
		if rec.Assignment.State != contract.CoordinatorAssignmentDispatching {
			continue
		}
		// Resuming a remote assignment is a launch, and coordinatorSubmitRemote
		// reserves it at the shared start every other outgoing assignment passes
		// through. So an internal tick cannot start work behind a fence: a fenced
		// resume answers "not sent" and leaves the record dispatching for the first
		// pass after admission reopens.
		if _, rerr := s.coordinatorReconcileAssignment(ctx, task, rec, coordinatorTargetOfRecord(rec), true); rerr != nil {
			slog.Default().Warn("webbridge: coordinator worker could not resume an assignment",
				"task", task.ID, "assignment", rec.Assignment.ID, "err", rerr)
		}
	}
	// The read reconciles every assignment — local and remote — announces what
	// changed and refreshes the source thread's summary. A pass that learned
	// nothing costs no write and emits no event.
	if _, err := s.coordinatorTaskAssignments(ctx, task); err != nil {
		slog.Default().Warn("webbridge: coordinator worker could not observe a task", "task", task.ID, "err", err)
	}
}

// coordinatorSuperviseStoppingTask retries the stop of a task left stopping
// because a destination did not confirm it.
//
// The task's own record is the intent: nothing here re-decides the scope, and a
// task whose assignments are all settled is not touched at all. The stop is
// idempotent on the destination's side, so a retry that arrives after the first
// one took answers the receipt the first one wrote.
func (s *Server) coordinatorSuperviseStoppingTask(ctx context.Context, task contract.CoordinatorTask) {
	svc, err := s.coordinatorAvailable()
	if err != nil {
		return
	}
	records, err := svc.store.Assignments(task.ID)
	if err != nil {
		return
	}
	unsettled := false
	for _, rec := range records {
		// A local assignment is resumed exactly as a remote one is: this daemon
		// owns the worker, but the stop is still owed it, and a task left
		// stopping because a host worker never confirmed it would otherwise stay
		// stopping for good.
		if !coordinatorAssignmentSettled(rec.Assignment) {
			unsettled = true
			break
		}
	}
	if !unsettled {
		return
	}
	if _, err := s.coordinatorStopTask(ctx, task); err != nil {
		slog.Default().Warn("webbridge: coordinator worker could not resume a stop", "task", task.ID, "err", err)
	}
}

// coordinatorAssignmentSettled reports whether one assignment has an outcome the
// stop no longer has to wait for.
//
// A linked thread is settled for this purpose: the task did not start it, and
// stopping the task leaves it running under its own Stop. A failure or an
// expiry is settled too — the stop never rewrites an outcome that already
// happened.
func coordinatorAssignmentSettled(a contract.CoordinatorAssignment) bool {
	switch a.State {
	case contract.CoordinatorAssignmentStopped,
		contract.CoordinatorAssignmentFailed,
		contract.CoordinatorAssignmentExpired,
		contract.CoordinatorAssignmentLinked:
		return true
	}
	return false
}

// coordinatorTargetOfRecord rebuilds the dispatch target one stored assignment
// was minted for.
//
// Resuming an assignment is resuming its instruction: the identity is the
// record's, so nothing here can change what was asked, and the direction flag
// travels with the record rather than from a caller.
func coordinatorTargetOfRecord(rec coordinatorAssignmentRecord) contract.CoordinatorAssignTarget {
	target := contract.CoordinatorAssignTarget{
		Host:        rec.Assignment.Host,
		ProjectID:   rec.Assignment.ProjectID,
		Instruction: rec.Assignment.Instruction,
		Steer:       rec.Steer,
	}
	if rec.Assignment.Thread != nil {
		target.ThreadID = rec.Assignment.Thread.ID
	}
	return target
}

// coordinatorRecordDestination writes what one observation learned about the
// destination that answered — or refused — and reports the record it left.
//
// It is the durable half of "keep a per-destination last observed revision and a
// recovery cursor": the revision is how far this home has read, the cursor names
// the assignment it last reconciled, and the last error is why the next pass has
// nothing newer to show.
func (s *Server) coordinatorRecordDestination(host string, receipt *contract.CoordinatorPeerReceipt, assignmentID string, failure string) {
	host = strings.TrimSpace(host)
	if host == "" {
		return
	}
	svc, err := s.coordinatorAvailable()
	if err != nil {
		return
	}
	now := s.coordinatorNow()
	if _, err := svc.store.PutDestination(host, func(r *coordinatorDestinationRecord) bool {
		changed := false
		if failure != "" {
			if r.LastError != failure {
				r.LastError = failure
				changed = true
			}
			r.Attempts++
			changed = true
			return changed
		}
		if receipt != nil && receipt.ResultRevision > r.LastObservedRevision {
			r.LastObservedRevision = receipt.ResultRevision
			changed = true
		}
		if id := strings.TrimSpace(assignmentID); id != "" && r.Cursor != id {
			r.Cursor = id
			changed = true
		}
		// The observation time is evidence of its own, but writing it every
		// pass would make a quiet destination a write: it advances only when
		// something else did, or when the evidence would otherwise look older
		// than the freshness window allows.
		if changed || r.ObservedAt.IsZero() || now.Sub(r.ObservedAt) > coordinatorDestinationFreshness {
			r.ObservedAt = now
			changed = true
		}
		if r.LastError != "" {
			r.LastError = ""
			changed = true
		}
		if r.Attempts != 0 {
			r.Attempts = 0
			changed = true
		}
		if !r.UnconfirmedAt.IsZero() {
			r.UnconfirmedAt = time.Time{}
			changed = true
		}
		return changed
	}); err != nil {
		slog.Default().Warn("webbridge: coordinator destination state not recorded", "host", host, "err", err)
	}
}

// coordinatorRecordDestinationUnconfirmed records that a stop could not be
// confirmed at one destination, which is what keeps a stopping task's evidence
// honest: the stop is pending because that host did not answer.
func (s *Server) coordinatorRecordDestinationUnconfirmed(host string, reason string) {
	host = strings.TrimSpace(host)
	if host == "" {
		return
	}
	svc, err := s.coordinatorAvailable()
	if err != nil {
		return
	}
	now := s.coordinatorNow()
	if _, err := svc.store.PutDestination(host, func(r *coordinatorDestinationRecord) bool {
		changed := !r.UnconfirmedAt.Equal(now)
		r.UnconfirmedAt = now
		if reason != "" && r.LastError != reason {
			r.LastError = reason
			changed = true
		}
		return changed
	}); err != nil {
		slog.Default().Warn("webbridge: coordinator destination stop state not recorded", "host", host, "err", err)
	}
}

// coordinatorDestinationEvidence is the last evidence this home holds for one
// destination: when it was observed, and why it has not answered since.
//
// It is what an attention read labels an unreachable host with. An empty record
// means this home has never heard from that daemon, which is a different answer
// from "it answered an hour ago" and is reported as one.
func (s *Server) coordinatorDestinationEvidence(host string) (coordinatorDestinationRecord, bool) {
	svc, err := s.coordinatorAvailable()
	if err != nil {
		return coordinatorDestinationRecord{}, false
	}
	rec, held, err := svc.store.Destination(host)
	if err != nil {
		return coordinatorDestinationRecord{}, false
	}
	return rec, held
}
