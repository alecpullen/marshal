package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"marshal/web/bridge/contract"
)

// The states a saved transcript's read answers with.
const (
	savedLive        = "live"
	savedStored      = "saved"
	savedUnavailable = "unavailable"
)

// SavedTranscript reads the stored transcript of id, a session id or an agent
// id. threadDir answers the work directory of the thread whose session id is,
// and false when there is none; nil means the caller has no threads. It never
// starts, resumes, loads or attaches anything. ErrUnknownSession is an id
// nothing on this daemon names, and the control agent's own sessions.
func (f *Fleet) SavedTranscript(ctx context.Context, id string, threadDir func(sessionID string) (string, bool)) (contract.SavedTranscript, error) {
	out := contract.SavedTranscript{SessionID: id}
	unavailable := func(reason string) (contract.SavedTranscript, error) {
		out.State = savedUnavailable
		out.Reason = reason
		return out, nil
	}
	live := func(sessionID string) (contract.SavedTranscript, error) {
		// A session that has not been opened yet has no id of its own to
		// name: the answer is for the id the caller asked about.
		if strings.TrimSpace(sessionID) == "" {
			sessionID = id
		}
		return contract.SavedTranscript{SessionID: sessionID, State: savedLive}, nil
	}

	// A factory worker keeps its transcript beside the work item, and the
	// factory's own read already never starts it.
	if a, ok := f.factoryWorkerForTranscript(id); ok {
		wt := f.factoryWorkerTranscriptFor(ctx, a)
		out.SessionID = a.SessionID
		if out.SessionID == "" {
			out.SessionID = id
		}
		switch wt.State {
		case transcriptLive:
			return live(a.SessionID)
		case transcriptParked:
			out.State = savedStored
			out.Stack = wt.Stack
			return out, nil
		default:
			return unavailable(wt.Reason)
		}
	}

	// A retained agent that is not a factory worker: its record names the
	// project and session to read from, without starting a runtime.
	for _, a := range f.ws.Agents() {
		if a.ID != id && (a.SessionID == "" || a.SessionID != id) {
			continue
		}
		if _, err := f.runtimeForAgent(a.ID); err == nil {
			return live(a.SessionID)
		}
		if a.Workspace != nil {
			return unavailable("the agent ran in a container, and its history stays inside it while it is not running")
		}
		dir := strings.TrimSpace(a.Project)
		if dir == "" || strings.TrimSpace(a.SessionID) == "" {
			return unavailable("the agent has no saved session")
		}
		return f.readSavedTranscript(ctx, dir, a.SessionID)
	}

	if f.clientSessionLive(id) {
		return live(id)
	}

	dir := ""
	if threadDir != nil {
		if d, ok := threadDir(id); ok {
			dir = d
		}
	}
	if dir == "" {
		if _, owned := f.ownedSessions()[id]; owned {
			return contract.SavedTranscript{}, ErrUnknownSession
		}
		root, err := f.rootOfSessionStored(ctx, id)
		if err != nil {
			return contract.SavedTranscript{}, err
		}
		dir = root
	}
	return f.readSavedTranscript(ctx, dir, id)
}

// readSavedTranscript reads the stored transcript of sessionID from dir.
func (f *Fleet) readSavedTranscript(ctx context.Context, dir, sessionID string) (contract.SavedTranscript, error) {
	out := contract.SavedTranscript{SessionID: sessionID}
	unavailable := func(reason string) (contract.SavedTranscript, error) {
		out.State = savedUnavailable
		out.Reason = reason
		return out, nil
	}
	read := f.readTranscript
	if read == nil {
		read = f.readStoredTranscript
	}
	raw, err := read(ctx, dir, sessionID)
	if err != nil {
		return unavailable(firstLine(err.Error()))
	}
	var stack contract.StackSnapshot
	if err := json.Unmarshal(raw, &stack); err != nil || stack.SessionID != sessionID {
		return unavailable("the stored transcript could not be understood")
	}
	out.State = savedStored
	out.Stack = &stack
	return out, nil
}

// clientSessionLive reports whether a running project or thread child tracks id
// as a client's session. It reads each child under its own lock and starts none.
func (f *Fleet) clientSessionLive(id string) bool {
	for _, pc := range f.projectChildrenInRootOrder() {
		pc.mu.Lock()
		reg := pc.reg
		pc.mu.Unlock()
		if reg != nil && reg.tracksClient(id) {
			return true
		}
	}
	return false
}

// threadSessionDir is the work directory of the thread whose session is id.
func (s *Server) threadSessionDir(id string) (string, bool) {
	svc, err := s.threadAvailable()
	if err != nil {
		return "", false
	}
	for _, rec := range svc.store.List() {
		if rec.SessionID != id {
			continue
		}
		return svc.store.WorkDir(rec.ID), true
	}
	return "", false
}

// sessionSaved serves GET /api/sessions/{id}/saved: 404 for an unknown session,
// and 200 with a state for everything else.
func (s *Server) sessionSaved(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.fleet == nil {
		writeJSON(w, http.StatusOK, contract.SavedTranscript{SessionID: id, State: savedUnavailable, Reason: "this bridge has no fleet"})
		return
	}
	res, err := s.fleet.SavedTranscript(r.Context(), id, s.threadSessionDir)
	if err != nil {
		if errors.Is(err, ErrUnknownSession) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": fmt.Sprintf("no session %q", id)})
			return
		}
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
