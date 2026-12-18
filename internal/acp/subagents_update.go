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
	list := service.SubagentsOf(f.rt.State.Subagents())
	f.subagentsMu.Lock()
	// A session that has never reported a child sends nothing at all: nil is
	// "not reported" and an empty list is "reported none", and a client that
	// reads the first as the second would drop cards it never had. Once a
	// list has been sent, an empty one is a report — the last child was
	// released — and it goes out so the row can drop it.
	if len(list) == 0 && !f.subagentsSent {
		f.subagentsMu.Unlock()
		return
	}
	update := subagentsUpdate(list)
	encoded, err := json.Marshal(update)
	if err != nil {
		f.subagentsMu.Unlock()
		return
	}
	if f.subagentsSent && bytes.Equal(encoded, f.lastSubagents) {
		f.subagentsMu.Unlock()
		return
	}
	f.lastSubagents, f.subagentsSent = encoded, true
	f.subagentsMu.Unlock()
	// The band's child roster is part of the parent stack, so an actual
	// change to the summary marks the parent stack dirty here, outside the
	// list lock: the next flush sends the new roster through the existing
	// dirty path. A repeated summary is not a change and marks nothing.
	f.m.markStackDirty(f.sessionID)
	if err := f.m.notify("session/update", SessionUpdateParams{
		SessionID: f.sessionID,
		Update:    update,
	}); err != nil {
		slog.Default().Warn("acp: subagents notify failed", "session", f.sessionID, "err", err)
	}
}
