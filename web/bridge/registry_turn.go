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
		state, err := r.Turn(ctx, id)
		if err != nil {
			continue
		}
		if state.Running == nil {
			continue
		}
		r.adoptTurn(id)
		r.emitEvent(id, map[string]any{
			"type":      "turn_resumed",
			"turnId":    state.Running.TurnID,
			"startedAt": state.Running.StartedAt,
			"held":      state.Running.Held,
		})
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
	if _, ok := r.lookup(id); !ok {
		return nil, ErrUnknownSession
	}
	params := map[string]any{
		"sessionId": id,
		"prompt":    []map[string]string{{"type": "text", "text": text}},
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
