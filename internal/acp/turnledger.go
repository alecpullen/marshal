package acp

import (
	"context"
	"sync"
	"time"
)

// turnLedger is the host's record of the turns it is running and of the last
// turn each session finished. It outlives every connection: a turn that keeps
// running after the connection that sent its prompt closes is found here, so a
// session/cancel on the next connection still reaches it and session/turn
// answers on any connection (fast restart, R2).
//
// A turn's identity is the session's own turn identity — the stop group's
// TurnID, which session/run already reports — so it is stable across a
// reconnect and names the same turn on either side of one.
type turnLedger struct {
	mu      sync.Mutex
	running map[string]*runningTurn
	last    map[string]finishedTurn
}

// runningTurn is one session's in-flight turn.
type runningTurn struct {
	id        string
	startedAt time.Time
	cancel    context.CancelFunc
}

// finishedTurn is the last turn a session finished: what session/turn reports,
// and what the bridge uses to end a turn whose end update it never saw.
type finishedTurn struct {
	id           string
	stopReason   string
	finalMessage string
	stackIndex   int
}

func newTurnLedger() *turnLedger {
	return &turnLedger{
		running: map[string]*runningTurn{},
		last:    map[string]finishedTurn{},
	}
}

// begin records a turn as running and returns its identity.
func (l *turnLedger) begin(sessionID, turnID string, at time.Time, cancel context.CancelFunc) string {
	l.mu.Lock()
	l.running[sessionID] = &runningTurn{id: turnID, startedAt: at, cancel: cancel}
	l.mu.Unlock()
	return turnID
}

// end records that the turn named turnID finished. A turn that is no longer
// the running one (a newer turn already replaced it) is not recorded as the
// last one: the ledger's last entry always describes the turn that just ended.
func (l *turnLedger) end(sessionID, turnID, stopReason, finalMessage string, stackIndex int) {
	l.mu.Lock()
	if r, ok := l.running[sessionID]; ok && r.id == turnID {
		delete(l.running, sessionID)
	}
	l.last[sessionID] = finishedTurn{
		id:           turnID,
		stopReason:   stopReason,
		finalMessage: finalMessage,
		stackIndex:   stackIndex,
	}
	l.mu.Unlock()
}

// turnID reports the identity of the turn a session is running, and whether
// one is.
func (l *turnLedger) turnID(sessionID string) (string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	r, ok := l.running[sessionID]
	if !ok {
		return "", false
	}
	return r.id, true
}

// snapshot reports the session's running turn and its last finished turn.
func (l *turnLedger) snapshot(sessionID string) (running *runningTurn, haveRunning bool, last finishedTurn, haveLast bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	r, ok := l.running[sessionID]
	if ok {
		copied := *r
		running = &copied
	}
	last, haveLast = l.last[sessionID]
	return running, ok, last, haveLast
}

// cancel stops the session's running turn from wherever it is being asked. It
// reports whether there was one to stop.
func (l *turnLedger) cancel(sessionID string) bool {
	l.mu.Lock()
	r, ok := l.running[sessionID]
	l.mu.Unlock()
	if !ok || r.cancel == nil {
		return false
	}
	r.cancel()
	return true
}

// held reports whether the session's turn is paused before its next call.
func (l *turnLedger) forget(sessionID string) {
	l.mu.Lock()
	delete(l.running, sessionID)
	delete(l.last, sessionID)
	l.mu.Unlock()
}

// dropIfRunning clears the running entry for sessionID when it is still the
// turn named turnID. A turn that never reached its finish path — a refused
// admission, a runtime that ended underneath it — must not be left looking
// alive in the read a reconnecting client makes.
func (l *turnLedger) dropIfRunning(sessionID, turnID string) {
	l.mu.Lock()
	if r, ok := l.running[sessionID]; ok && r.id == turnID {
		delete(l.running, sessionID)
	}
	l.mu.Unlock()
}
