package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// The states a factory worker's transcript read can answer with.
const (
	// transcriptLive: the worker has a running agent. Its transcript is the
	// session read's, the path a live worker has always used; this read never
	// serves it.
	transcriptLive = "live"
	// transcriptParked: the worker has no running agent and the answer is its
	// stored transcript, as of the last write.
	transcriptParked = "parked"
	// transcriptUnavailable: there is no stored transcript this bridge can
	// read for the worker, and Reason says why.
	transcriptUnavailable = "unavailable"
)

// transcriptReadTimeout bounds the one local read a request makes, and
// transcriptReadLimit bounds what it will take from it. A transcript past the
// limit is refused rather than truncated: half a transcript is a wrong one.
const (
	transcriptReadTimeout = 15 * time.Second
	transcriptReadLimit   = 16 << 20
)

// readStoredTranscript runs `marshal transcript <session>` in dir: the stored
// session projected as a session/stack snapshot, read from the project
// database read-only. It starts no agent and writes nothing. It is the
// fleet's default for Fleet.readTranscript.
func (f *Fleet) readStoredTranscript(ctx context.Context, dir, sessionID string) ([]byte, error) {
	if strings.TrimSpace(f.marshalBin) == "" {
		return nil, errors.New("the daemon has no marshal binary to read a stored transcript with")
	}
	ctx, cancel := context.WithTimeout(ctx, transcriptReadTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, f.marshalBin, "transcript", sessionID)
	cmd.Dir = dir
	cmd.Env = os.Environ()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	raw, readErr := io.ReadAll(io.LimitReader(out, transcriptReadLimit+1))
	if len(raw) > transcriptReadLimit {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, errors.New("the stored transcript is too large to read")
	}
	if err := cmd.Wait(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if strings.Contains(msg, "unknown argument") {
			return nil, errors.New("this daemon's marshal cannot read a stored transcript: it predates `marshal transcript`")
		}
		if msg == "" {
			msg = err.Error()
		}
		return nil, errors.New(firstLine(msg))
	}
	if readErr != nil {
		return nil, readErr
	}
	return raw, nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// factoryWorkerForTranscript finds the persisted factory worker named by id,
// an agent id or its session id. The second result is false for an agent that
// is not a factory worker, which keeps the session read it has always had.
func (f *Fleet) factoryWorkerForTranscript(id string) (Agent, bool) {
	if a, ok := f.ws.Agent(id); ok {
		return a, a.FactoryItemID != ""
	}
	for _, a := range f.ws.Agents() {
		if a.SessionID != "" && a.SessionID == id {
			return a, a.FactoryItemID != ""
		}
	}
	// A retired worker's record is gone (factory_retire.go), but its transcript
	// is not: the transcript lives in the project's database, and the journal
	// still names the session and the project it belongs to. Answering from
	// there is what keeps a finished item's history readable after its checkout
	// was reclaimed.
	return f.retiredWorkerForTranscript(id)
}

// retiredWorkerForTranscript answers a worker the journal records and the
// workspace no longer holds, in the shape the transcript read needs: its
// session, and the project whose database holds its history.
//
// It answers only for a worker whose agent record is gone, so a live or parked
// worker is always read through the workspace above, where its own record says
// what it is.
func (f *Fleet) retiredWorkerForTranscript(id string) (Agent, bool) {
	if f.factory == nil || f.factory.store == nil {
		return Agent{}, false
	}
	// A retired worker's item is usually closed, and an item closed more than
	// a day ago is archived and left out of the hot list: read the whole
	// journal so a retired worker's transcript still reads (spec D3).
	for _, item := range f.factory.store.ListAll() {
		for _, w := range item.Workers {
			if w.AgentID != id && (w.SessionID == "" || w.SessionID != id) {
				continue
			}
			if _, held := f.ws.Agent(w.AgentID); held {
				// The record is there after all: the workspace lookup above is
				// the answer, and this one must not stand in for it.
				return Agent{}, false
			}
			if item.ProjectRoot == "" || w.SessionID == "" {
				return Agent{}, false
			}
			return Agent{ID: w.AgentID, SessionID: w.SessionID, Project: item.ProjectRoot, FactoryItemID: item.ID, FactoryRole: w.Role}, true
		}
	}
	return Agent{}, false
}

// FactoryWorkerTranscript reads a factory worker's transcript without a
// runtime: it never starts, resumes, loads or attaches anything, takes no
// agent slot, and leaves a worker's saved session exactly as it was.
//
// A worker with a running agent answers "live", and the caller reads it the way
// it reads any live session. One without answers its stored transcript as of
// the last write, read-only from its project's database. A worker that ran in
// a container is "unavailable" while it is not running: its history is written
// inside the container's own state, and the host has no safe path to it.
func (f *Fleet) FactoryWorkerTranscript(ctx context.Context, id string) (contract.FactoryWorkerTranscript, error) {
	a, ok := f.factoryWorkerForTranscript(id)
	if !ok {
		return contract.FactoryWorkerTranscript{}, ErrUnknownSession
	}
	return f.factoryWorkerTranscriptFor(ctx, a), nil
}

// factoryWorkerTranscriptFor answers FactoryWorkerTranscript for a worker whose
// record is already found: the saved read builds the same answer from the
// agent it resolved, so the factory journal is scanned once.
func (f *Fleet) factoryWorkerTranscriptFor(ctx context.Context, a Agent) contract.FactoryWorkerTranscript {
	out := contract.FactoryWorkerTranscript{AgentID: a.ID}
	unavailable := func(reason string) contract.FactoryWorkerTranscript {
		out.State = transcriptUnavailable
		out.Reason = reason
		return out
	}
	if _, err := f.runtimeForAgent(a.ID); err == nil {
		out.State = transcriptLive
		return out
	}
	if strings.TrimSpace(a.SessionID) == "" {
		return unavailable("the worker has no saved session")
	}
	if a.Workspace != nil {
		return unavailable("the worker ran in a container, and its history stays inside it while it is not running")
	}
	dir := strings.TrimSpace(a.Project)
	if dir == "" {
		return unavailable("the worker records no project to read its history from")
	}
	read := f.readTranscript
	if read == nil {
		read = f.readStoredTranscript
	}
	raw, err := read(ctx, dir, a.SessionID)
	if err != nil {
		return unavailable(firstLine(err.Error()))
	}
	var stack contract.StackSnapshot
	if err := json.Unmarshal(raw, &stack); err != nil || stack.SessionID != a.SessionID {
		return unavailable("the stored transcript could not be understood")
	}
	out.State = transcriptParked
	out.Stack = &stack
	out.ReadAt = f.now().Format(time.RFC3339)
	return out
}

// factoryWorkerTranscriptRoute serves GET /api/factory/workers/{id}/transcript.
// A worker that is not the factory's answers 404, and everything else answers
// 200 with a state: a transcript that cannot be read is a state the Studio
// draws, not an error page.
func (s *Server) factoryWorkerTranscriptRoute() {
	s.mux.HandleFunc("GET /api/factory/workers/{id}/transcript", func(w http.ResponseWriter, r *http.Request) {
		if s.fleet == nil {
			writeJSON(w, http.StatusOK, contract.FactoryWorkerTranscript{State: transcriptUnavailable, Reason: "this bridge has no fleet"})
			return
		}
		res, err := s.fleet.FactoryWorkerTranscript(r.Context(), r.PathValue("id"))
		if err != nil {
			if errors.Is(err, ErrUnknownSession) {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": fmt.Sprintf("no factory worker %q", r.PathValue("id"))})
				return
			}
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})
}
