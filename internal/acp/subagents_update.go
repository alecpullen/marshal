package acp

import (
	"bytes"
	"encoding/json"
	"log/slog"

	"marshal/internal/acp/service"
	"marshal/internal/acpwire"
)

// subagentsUpdate is the "subagents" session/update: the session's children as
// the status projects them, sent whole whenever the list changes.
//
// It is the neighbours' shape ("todos", "route"): a small additive summary of
// the session pushed on the turn's existing update path, so a client that is
// not reading the session's status still follows it. It is also the only
// carrier of the list for a client that did not declare the marshal
// capability, because the session_status push that carries the same list is
// marshal-only (P3 R9) and such a client never receives it.
//
// The whole list travels every time: lists are short, and a whole list cannot
// drift the way a patch can. An empty list is sent as an empty array, which is
// a client's evidence that the session reported "no children" rather than "not
// reported" — the two are different, and a row must not keep a stale child
// because the wire could not tell it apart.
func subagentsUpdate(list []acpwire.Subagent) map[string]any {
	if list == nil {
		list = []acpwire.Subagent{}
	}
	return map[string]any{"kind": "subagents", "subagents": list}
}

// sendSubagents sends the session's children as a "subagents" session/update
// when they differ from the list last sent. It is called from the turn's event
// path and its flush ticker, because a child can start, change its headline or
// finish without publishing a parent transcript event of its own.
func (f *turnForwarder) sendSubagents() {
	if f.rt == nil || f.rt.State == nil {
		return
	}
	update := subagentsUpdate(service.SubagentsOf(f.rt.State.Subagents()))
	encoded, err := json.Marshal(update)
	if err != nil {
		return
	}
	f.subagentsMu.Lock()
	if f.subagentsSent && bytes.Equal(encoded, f.lastSubagents) {
		f.subagentsMu.Unlock()
		return
	}
	f.lastSubagents, f.subagentsSent = encoded, true
	f.subagentsMu.Unlock()
	if err := f.m.notify("session/update", SessionUpdateParams{
		SessionID: f.sessionID,
		Update:    update,
	}); err != nil {
		slog.Default().Warn("acp: subagents notify failed", "session", f.sessionID, "err", err)
	}
}
