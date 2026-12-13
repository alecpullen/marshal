package rpc

import (
	"context"
	"time"

	"marshal/internal/acpwire"
)

// stackCallTimeout bounds the calls Stack makes on a read: the busy flip and a
// first fetch.
const stackCallTimeout = 5 * time.Second

// sheetEntry is one mirrored sheet and the bookkeeping that keeps concurrent
// readers and writers honest. gen is bumped by every write — a completed fetch,
// a refresh, a pushed update — so a response the agent computed before a newer
// write never overwrites it. ready is closed when the entry's initial fetch
// finishes, so a second reader waits for that fetch instead of reading an entry
// that holds nothing yet. failed marks a fetch that ended without leaving an
// entry behind, which is what the reader that waited on it asks again for.
type sheetEntry struct {
	sheet  acpwire.SessionSheet
	gen    uint64
	ready  chan struct{}
	failed bool
}

// Stack is the transcript the TUI renders: the session's own when subagentID
// is 0, or that of a subagent. busy says a turn is running, which the agent
// uses for the live beat; it is sent only when it differs from the flag last
// sent, so the first read of a tree is the only one that blocks on a fetch.
//
// A read the agent refuses answers an empty snapshot carrying the subagent ID:
// an ID that names no child reads as empty, and the next read asks again.
func (s *Session) Stack(subagentID int64, busy bool) acpwire.StackSnapshot {
	empty := acpwire.StackSnapshot{SessionID: s.id, SubagentID: subagentID}

	ctx, cancel := context.WithTimeout(context.Background(), stackCallTimeout)
	defer cancel()

	s.mu.Lock()
	flip := !s.busySent || s.busy != busy
	if flip {
		// Claim the flip. A later claim owns the record, so this reader's
		// result cannot overwrite a newer flag with an older one.
		s.busyGen++
	}
	gen := s.busyGen
	s.mu.Unlock()
	if flip {
		params := acpwire.StackBusyParams{SessionID: s.id, Busy: busy}
		if err := s.conn.Call(ctx, acpwire.MethodStackBusy, params, nil); err == nil {
			// Only a delivered flag is recorded: a failed flip leaves the old
			// record, so the next read tries again.
			s.mu.Lock()
			if s.busyGen == gen {
				s.busy = busy
				s.busySent = true
			}
			s.mu.Unlock()
		}
	}

	if s.stacks == nil {
		return empty
	}
	snap, err := s.stacks.Stack(ctx, s.id, subagentID)
	if err != nil {
		// A refused read keeps no entry, so the next read fetches again.
		return empty
	}
	return snap
}

// StackNode is one transcript node's wire form with the detail the projection
// caps or leaves out.
func (s *Session) StackNode(ctx context.Context, nodeID string, subagentID int64) (acpwire.StackNodeResult, error) {
	var result acpwire.StackNodeResult
	params := acpwire.StackNodeParams{SessionID: s.id, NodeID: nodeID, SubagentID: subagentID}
	if err := s.conn.Call(ctx, acpwire.MethodStackNode, params, &result); err != nil {
		return acpwire.StackNodeResult{}, err
	}
	return result, nil
}

// Sync returns once every update the agent has for this session is applied:
// session/sync's response follows them (P3 plan 8). It is not part of
// acpclient.Session.
func (s *Session) Sync(ctx context.Context) error {
	params := acpwire.ControlParams{SessionID: s.id}
	return s.conn.Call(ctx, acpwire.MethodSync, params, nil)
}

// Callers lists what references the symbol a call row changed. It returns nil
// when the agent omits the list, which is what a row that changed no resolved
// symbol reads as.
func (s *Session) Callers(ctx context.Context, nodeID string) ([]string, error) {
	var result acpwire.CallersResult
	params := acpwire.CallersParams{SessionID: s.id, NodeID: nodeID}
	if err := s.conn.Call(ctx, acpwire.MethodCallers, params, &result); err != nil {
		return nil, err
	}
	return result.Refs, nil
}

// Sheet is the mirrored sheet of a subagent ID: no I/O once the session has
// read it. The first read fetches it with session/sheet, which subscribes the
// connection; a fetch the agent refuses leaves no entry, so the next read asks
// again.
//
// A second read while the first fetch is still in flight waits for it rather
// than answering the empty entry the fetch has not filled in yet: two screens
// opening the same sheet at once must not draw an empty one.
func (s *Session) Sheet(subagentID int64) acpwire.SessionSheet {
	// Each pass either answers from the mirror, waits for a fetch already in
	// flight, or starts one. The loop is bounded because only the wait goes
	// round again, and a started fetch always answers.
	for pass := 0; pass < 4; pass++ {
		s.mu.Lock()
		entry, known := s.sheets[subagentID]
		if known && entry.ready != nil {
			// A fetch is in flight. Wait for it, then look again: it may have
			// filled the entry, been replaced, or failed and left none.
			ready := entry.ready
			s.mu.Unlock()
			<-ready
			continue
		}
		if known {
			sheet := entry.sheet
			s.mu.Unlock()
			return sheet
		}

		// This read performs the fetch, and any read that arrives meanwhile
		// waits on ready for it.
		entry = &sheetEntry{ready: make(chan struct{})}
		s.sheets[subagentID] = entry
		startGen := entry.gen
		s.mu.Unlock()

		ctx, cancel := context.WithTimeout(context.Background(), stackCallTimeout)
		var sheet acpwire.SessionSheet
		params := acpwire.SheetParams{SessionID: s.id, SubagentID: subagentID}
		err := s.conn.Call(ctx, acpwire.MethodSheet, params, &sheet)
		cancel()

		s.mu.Lock()
		close(entry.ready)
		entry.ready = nil
		if err != nil {
			// The entry belongs to the response only if nothing newer wrote to
			// it: an update that arrived during the call is what the next read
			// wants, and it stays.
			if s.sheets[subagentID] == entry && entry.gen == startGen {
				entry.failed = true
				delete(s.sheets, subagentID)
				s.mu.Unlock()
				return acpwire.SessionSheet{}
			}
			if current, ok := s.sheets[subagentID]; ok {
				sheet = current.sheet
			}
			s.mu.Unlock()
			return sheet
		}
		if s.sheets[subagentID] == entry {
			// An update or a refresh that landed during the call is newer than
			// the result the agent computed before sending it.
			if entry.gen == startGen {
				entry.sheet = sheet
				entry.gen++
				s.signalLocked()
			}
			sheet = entry.sheet
		}
		s.mu.Unlock()
		return sheet
	}
	// Every pass waited on a fetch that was replaced before it answered. The
	// mirror is still the best answer this read has.
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sheets[subagentID].sheet
}

// RefreshSheet re-reads the sheet values req names, then fires Changed even
// when nothing differed: the TUI's refresh relies on that signal, because it
// has no message of its own to collect.
func (s *Session) RefreshSheet(ctx context.Context, req acpwire.SheetRefresh) error {
	s.mu.Lock()
	entry, ok := s.sheets[0]
	if !ok {
		// A refresh is an explicit fetch, so its entry needs no ready channel:
		// a read that finds it before this returns gets the empty sheet it
		// holds, as it always did.
		entry = &sheetEntry{}
		s.sheets[0] = entry
	}
	startGen := entry.gen
	s.mu.Unlock()

	var sheet acpwire.SessionSheet
	params := acpwire.SheetParams{SessionID: s.id, Refresh: &req}
	if err := s.conn.Call(ctx, acpwire.MethodSheet, params, &sheet); err != nil {
		s.mu.Lock()
		// Only the entry this refresh made is dropped, and only if nothing has
		// written to it since: another refresh or an update owns it now.
		if !ok && s.sheets[0] == entry && entry.gen == startGen {
			delete(s.sheets, 0)
		}
		s.mu.Unlock()
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	// A push, a completed first read or another refresh that landed while this
	// call was in flight is newer than this response, and it wins.
	if s.sheets[0] == entry && entry.gen == startGen {
		entry.sheet = sheet
		entry.gen++
	}
	s.signalLocked()
	return nil
}

// ReleaseSubagent unsubscribes a subagent's transcript and forgets its sheet.
// The main transcript cannot be released, so 0 does nothing.
func (s *Session) ReleaseSubagent(ctx context.Context, subagentID int64) error {
	if subagentID == 0 {
		return nil
	}
	s.mu.Lock()
	delete(s.sheets, subagentID)
	s.mu.Unlock()

	if s.stacks == nil {
		return errStacksUnbound
	}
	return s.stacks.Release(ctx, s.id, subagentID)
}

// applySheet replaces a sheet the session has read with an update's and fires
// Changed. An update for an ID with no entry is dropped: the next read fetches
// it instead.
func (s *Session) applySheet(update acpwire.SheetUpdate) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.sheets[update.SubagentID]
	if !ok {
		return
	}
	entry.sheet = update.Sheet
	// The bump is what makes a read or refresh already in flight keep this
	// update rather than overwrite it with an older result.
	entry.gen++
	s.signalLocked()
}
