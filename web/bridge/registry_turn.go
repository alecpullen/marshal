package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// The turn a session is running, and the last one it finished. These mirror
// internal/acpwire's session/turn result; web/ is standard-library only and may
// not import the agent's own types, so the shape is restated here.

// TurnRunning is the turn a session is running.
type TurnRunning struct {
	TurnID    string `json:"turnId"`
	StartedAt int64  `json:"startedAt,omitempty"`
	Held      bool   `json:"held,omitempty"`
}

// TurnLast is the turn a session finished last.
type TurnLast struct {
	TurnID       string `json:"turnId"`
	StopReason   string `json:"stopReason,omitempty"`
	FinalMessage string `json:"finalMessage,omitempty"`
	StackIndex   int    `json:"stackIndex,omitempty"`
}

// TurnState is session/turn's result: either part may be absent.
type TurnState struct {
	Running *TurnRunning `json:"running,omitempty"`
	Last    *TurnLast    `json:"last,omitempty"`
}

// Turn reads the turn a session is running and the last one it finished
// (session/turn). It answers on any connection, so a bridge that has just
// reattached to an agent can learn what the agent kept doing while nothing was
// attached (fast restart, R2).
func (r *Registry) Turn(ctx context.Context, id string) (TurnState, error) {
	raw, err := r.call(ctx, id, "session/turn", "turn", nil)
	if err != nil {
		return TurnState{}, err
	}
	var out TurnState
	if err := json.Unmarshal(raw, &out); err != nil {
		return TurnState{}, fmt.Errorf("bridge: decode session/turn result: %w", err)
	}
	return out, nil
}

// Hold pauses (on) or resumes (off) a session's agent before its next tool or
// model call (session/hold). It reports the state the agent recorded.
//
// A held turn is between calls, which is what makes it safe to end there: the
// bridge's restart yield holds a worker turn, waits for session/turn to report
// it held, and only then cancels it (fast restart 5, R5 decision 3).
func (r *Registry) Hold(ctx context.Context, id string, on bool) (bool, error) {
	raw, err := r.call(ctx, id, "session/hold", "hold", map[string]any{"on": on})
	if err != nil {
		return false, err
	}
	var out struct {
		Held bool `json:"held"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &out); err != nil {
			return false, fmt.Errorf("bridge: decode session/hold result: %w", err)
		}
	}
	return out.Held, nil
}

// restoreWindow bounds how long a runtime restore parks the asks its agent
// re-sends. A restore that never completes must not park them forever; it is a
// var so a test can shrink it.
var restoreWindow = 2 * time.Minute

// restorePickupWait bounds the session/turn read a restore makes to learn what
// the agent kept running.
var restorePickupWait = 30 * time.Second

// resumeTurns asks each tracked session for its turn after a (re)attach. A turn
// the agent kept running while the bridge was away is marked busy again, so the
// fleet, the drain and the Studio count it as running work and the agent's
// turn-end update clears it (fast restart, R2 decision 4).
//
// An agent that does not answer session/turn (an older build) reports no turn,
// which is exactly the behaviour it had: the restart interrupted everything.
func (r *Registry) resumeTurns(ctx context.Context) {
	r.mu.Lock()
	ids := make([]string, 0, len(r.sessions))
	for id := range r.sessions {
		ids = append(ids, id)
	}
	r.mu.Unlock()
	for _, id := range ids {
		r.resumeTurn(ctx, id)
	}
}

// confirmTurnWait spaces the confirming read's retries.
var confirmTurnWait = 50 * time.Millisecond

// confirmTurnRetries bounds the confirming read. A read that keeps failing
// proves nothing either way, so the adoption stays in place rather than being
// cleared on a transient error; the retries are what close that window.
var confirmTurnRetries = 4

// resumeTurn is resumeTurns for one session: it asks what the agent is running
// and adopts an answer. It is also the restore path's pickup, where the session
// is tracked by session/load rather than by a restart's resume.
func (r *Registry) resumeTurn(ctx context.Context, id string) {
	state, err := r.Turn(ctx, id)
	if err != nil || state.Running == nil {
		return
	}
	r.adoptTurn(id)
	// The turn can end between the read above and the adoption: its end update
	// then arrives while the session is not busy yet, and is dropped as an end
	// for a turn nothing was counting. Reading again closes that window — a
	// session marked busy for a turn that is already over would never clear.
	//
	// The confirming read is retried, because a failed one leaves the adoption
	// standing with no end update coming, which is the same stuck busy the read
	// exists to prevent. Only a successful read that reports no running turn
	// clears it.
	again, confirmed := r.confirmTurn(ctx, id)
	if confirmed && again.Running == nil {
		r.endAdoptedTurn(id)
		return
	}
	// Name the confirming read's turn when it saw one: between the two reads a
	// turn can end and another begin, and the second read is the one that says
	// what is running now.
	resumed := state.Running
	if confirmed && again.Running != nil {
		resumed = again.Running
	}
	r.emitEvent(id, map[string]any{
		"type":      "turn_resumed",
		"turnId":    resumed.TurnID,
		"startedAt": resumed.StartedAt,
		"held":      resumed.Held,
	})
}

// confirmTurn is resumeTurn's second read, retried while it fails. It reports
// whether any attempt succeeded.
func (r *Registry) confirmTurn(ctx context.Context, id string) (TurnState, bool) {
	for attempt := 0; attempt < confirmTurnRetries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return TurnState{}, false
			case <-time.After(confirmTurnWait):
			}
		}
		again, err := r.Turn(ctx, id)
		if err == nil {
			return again, true
		}
	}
	return TurnState{}, false
}

// endAdoptedTurn clears a turn adoption that the agent no longer reports as
// running, so a turn that ended inside the pickup's own window is not counted
// as work in flight forever (fast restart, R2 decision 4).
func (r *Registry) endAdoptedTurn(id string) {
	r.mu.Lock()
	info, ok := r.sessions[id]
	if ok {
		info.Busy = false
		info.busySince = time.Time{}
		info.accepting = false
	}
	r.mu.Unlock()
	if ok {
		r.changed(id, changeTurnEnded)
	}
}

// adoptTurn marks a session busy for a turn the bridge did not send: one the
// agent kept running across the hangup. It is beginTurn minus ownTurn, so the
// turn's end reaches the session as the agent's turn-end update rather than
// being ignored as the response to a prompt of the bridge's own.
func (r *Registry) adoptTurn(id string) {
	r.mu.Lock()
	info, ok := r.sessions[id]
	if ok {
		info.accepting = true
		info.Busy = true
		info.busySince = time.Now()
	}
	r.mu.Unlock()
	if ok {
		r.changed(id, changeTurnStarted)
	}
}

// observeTurnEnd handles the agent's turn-end update. The agent sends it when a
// turn ends while the connection that sent its prompt is gone, which is the
// only way a reattached bridge learns that the work it picked up is over (fast
// restart, R2 decision 3).
func (r *Registry) observeTurnEnd(params json.RawMessage) {
	var p struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			Kind       string `json:"kind"`
			TurnID     string `json:"turnId"`
			StopReason string `json:"stopReason"`
		} `json:"update"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.Update.Kind != "turn_end" {
		return
	}
	if p.SessionID == "" {
		return
	}
	r.mu.Lock()
	info, ok := r.sessions[p.SessionID]
	if !ok {
		r.mu.Unlock()
		return
	}
	// The bridge's own prompt ends its own turn through PromptResult's response,
	// so an end update for a turn it sent itself must not clear the session early.
	if info.ownTurn || !info.Busy {
		r.mu.Unlock()
		return
	}
	info.Busy = false
	info.busySince = time.Time{}
	info.accepting = false
	r.mu.Unlock()
	r.changed(p.SessionID, changeTurnEnded)
	r.emitEvent(p.SessionID, map[string]any{"type": "turn_end", "turnId": p.Update.TurnID, "stopReason": p.Update.StopReason})
}

// promptHandle is one turn the bridge sent, whose result has not been awaited
// yet. A dispatcher journals the turn it started — the turn ID and the pre-turn
// facts — between admission and the result, which a blocking request cannot do
// (fast restart, R2 decision 5).
type promptHandle struct {
	registry *Registry
	session  string
	done     chan promptOutcome
}

type promptOutcome struct {
	result PromptResult
	err    error
}

// StartPrompt sends session/prompt and returns a handle without waiting for the
// turn to end. Wait consumes its result. It is PromptResult split in two so a
// caller can observe the turn's identity while it runs.
func (r *Registry) StartPrompt(ctx context.Context, id, text string) (*promptHandle, error) {
	return r.StartPromptAttributed(ctx, id, text, nil)
}

// StartPromptAttributed is StartPrompt carrying the trusted Factory dispatch
// attribution for this turn. A nil driver sends the unchanged prompt a manual
// turn has always sent.
func (r *Registry) StartPromptAttributed(ctx context.Context, id, text string, driver *UsageDriver) (*promptHandle, error) {
	return r.startPromptBlocks(ctx, id, []map[string]any{{"type": "text", "text": text}}, driver, nil)
}

// StartPromptRouted is StartPromptAttributed carrying the route this one turn
// runs on, for a Factory worker turn its approved provider pool admitted on a
// route of its own: the turn runs on that route while its session keeps the
// route it recorded (factory provider pools design). A nil route sends the
// unchanged prompt.
func (r *Registry) StartPromptRouted(ctx context.Context, id, text string, driver *UsageDriver, route json.RawMessage) (*promptHandle, error) {
	return r.startPromptBlocks(ctx, id, []map[string]any{{"type": "text", "text": text}}, driver, route)
}

// StartPromptBlocks is StartPrompt for a prompt already built as ACP content
// blocks, so PromptRequest's attachments and mentions take the same
// non-blocking path. The registry still owns admission, the busy mark and the
// turn's end.
func (r *Registry) StartPromptBlocks(ctx context.Context, id string, blocks []map[string]any) (*promptHandle, error) {
	return r.startPromptBlocks(ctx, id, blocks, nil, nil)
}

func (r *Registry) startPromptBlocks(ctx context.Context, id string, blocks []map[string]any, driver *UsageDriver, route json.RawMessage) (*promptHandle, error) {
	if _, ok := r.lookup(id); !ok {
		return nil, ErrUnknownSession
	}
	params := map[string]any{
		"sessionId": id,
		"prompt":    blocks,
	}
	if driver != nil {
		params["driver"] = driver
	}
	if len(route) > 0 {
		params["turnRoute"] = route
	}
	if r.OnPrompt != nil {
		r.OnPrompt(id)
	}
	r.beginTurn(id)
	h := &promptHandle{registry: r, session: id, done: make(chan promptOutcome, 1)}
	go func() {
		res, err := r.child.Request(ctx, "session/prompt", params)
		h.done <- r.finishPrompt(id, res, err)
	}()
	return h, nil
}

// Wait blocks for the turn's result, ending the turn's bridge-side state.
func (h *promptHandle) Wait(ctx context.Context) (PromptResult, error) {
	select {
	case out := <-h.done:
		return out.result, out.err
	case <-ctx.Done():
		return PromptResult{}, ctx.Err()
	}
}

// finishPrompt ends the bridge-side turn and reports its result, exactly as
// PromptResult did inline.
func (r *Registry) finishPrompt(id string, res json.RawMessage, err error) promptOutcome {
	r.endTurn(id)
	if err != nil {
		r.emitEvent(id, map[string]any{"type": "turn_end", "error": err.Error()})
		return promptOutcome{err: err}
	}
	var out PromptResult
	if err := json.Unmarshal(res, &out); err != nil {
		r.emitEvent(id, map[string]any{"type": "turn_end", "error": err.Error()})
		return promptOutcome{err: fmt.Errorf("bridge: decode session/prompt result: %w", err)}
	}
	r.emitEvent(id, map[string]any{"type": "turn_end", "stopReason": out.StopReason})
	return promptOutcome{result: out}
}

// AwaitTurnID polls session/turn until the session reports a running turn, and
// answers its identity. It is what a dispatcher reads immediately after
// admission to name the turn it started. An agent that cannot answer, or a turn
// that never becomes visible, answers "" after the short budget: recording
// nothing is always safe, and a turn whose identity is unknown simply stays
// uncertain after a restart, as every in-flight step does today.
func (h *promptHandle) AwaitTurnID(ctx context.Context, deadline time.Duration) string {
	ctx, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		state, err := h.registry.Turn(ctx, h.sessionID())
		if err == nil && state.Running != nil && state.Running.TurnID != "" {
			return state.Running.TurnID
		}
		var unsupported ErrUnsupported
		if errors.As(err, &unsupported) {
			// An agent built before session/turn cannot name the turn it is
			// running. Recording nothing is safe: the step stays uncertain after
			// a restart, as every in-flight step did before this existed.
			return ""
		}
		select {
		case <-ctx.Done():
			return ""
		case out := <-h.done:
			// The turn already ended: hand its result back to Wait so the
			// dispatcher completes the step the ordinary way.
			h.done <- out
			return ""
		case <-tick.C:
		}
	}
}

// sessionID is the session this handle prompted. It is recorded by StartPrompt.
func (h *promptHandle) sessionID() string { return h.session }
