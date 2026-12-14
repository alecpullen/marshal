package acp

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"marshal/internal/acpwire"
)

// Turn handles session/turn: the turn a session is running and the last one it
// finished. It is a read, so it answers on any connection — the same surface
// session/stack is — and it is what a reconnecting daemon asks to learn what
// the agent kept doing while nothing was attached (fast restart, R2).
func (m *TurnManager) Turn(ctx context.Context, params json.RawMessage) (any, error) {
	var p acpwire.ControlParams
	if err := decodeParams(params, &p, acpwire.MethodTurn); err != nil {
		return nil, err
	}
	if p.SessionID == "" {
		return nil, invalidParamsError("session/turn requires sessionId")
	}
	res := acpwire.TurnReadResult{}
	running, haveRunning, last, haveLast := m.turns.snapshot(p.SessionID)
	if haveRunning {
		out := &acpwire.TurnRunning{TurnID: running.id}
		if !running.startedAt.IsZero() {
			out.StartedAt = running.startedAt.UnixMilli()
		}
		// Held is the session's own pause state: it says the turn will stop
		// before its next tool or model call, which is what a reconnecting
		// client needs to know about work it is now watching.
		if rt, ok := m.readLookup()(p.SessionID); ok && rt.State != nil {
			out.Held = rt.State.Held()
		}
		res.Running = out
	}
	if haveLast {
		res.Last = &acpwire.TurnLast{
			TurnID:       last.id,
			StopReason:   last.stopReason,
			FinalMessage: last.finalMessage,
			StackIndex:   last.stackIndex,
		}
	}
	return res, nil
}

// recordTurnBegin records the turn as running in the host's ledger, under the
// identity it keeps for its whole life. The cancel it records is the turn
// slot's own, so a session/cancel that arrives on a later connection can still
// stop the work (fast restart, R2).
func (m *TurnManager) recordTurnBegin(sessionID, turnID string, at time.Time, cancel context.CancelFunc) {
	if turnID == "" {
		return
	}
	m.turns.begin(sessionID, turnID, at, cancel)
}

// recordTurnEnd records what the turn did before it finished, and announces
// its end to the connection the host is serving when that is not the one the
// prompt came from. The prompt's response went to a connection that closed, so
// the announcement is how a client that reattached learns the turn is over.
func (m *TurnManager) recordTurnEnd(sessionID, turnID, stopReason string, rt *TurnRuntime) {
	if turnID == "" {
		return
	}
	stackIndex := 0
	final := ""
	if rt != nil && rt.State != nil {
		final = lastAssistantText(rt.State)
		if _, _, tree, err := m.treeFor(sessionID, 0); err == nil && len(tree) > 0 {
			stackIndex = len(tree) - 1
		}
	}
	m.turns.end(sessionID, turnID, stopReason, final, stackIndex)

	if m.origin == nil || m.connOwner == nil || m.origin == m.connOwner() {
		return
	}
	// The connection that sent this prompt is gone and another is attached:
	// tell it the turn ended. The sink drops the notification when nothing is
	// attached at all, which is the honest answer — the client rebuilds from
	// session/turn when it comes back.
	if err := m.notify("session/update", SessionUpdateParams{
		SessionID: sessionID,
		Update: acpwire.TurnEndUpdate{
			Kind:       acpwire.UpdateTurnEnd,
			TurnID:     turnID,
			StopReason: stopReason,
		}.SessionUpdate(),
	}); err != nil {
		slog.Default().Warn("acp: turn end announcement failed", "session", sessionID, "err", err)
	}
}
