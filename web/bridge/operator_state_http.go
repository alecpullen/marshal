package bridge

// operator_state_http.go is the HTTP surface over the operator-state store
// (operator_state.go): one read the Studio opens with, and the three versioned
// writes behind it.
//
// The routes sit on the /api mux like every other bridge route, so the existing
// bearer authentication covers them and there is no second auth path to get
// wrong. They are registered from NewServer with one call, so http.go names
// nothing here beyond that call.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"

	"marshal/web/bridge/contract"
)

// operatorStateSetup opens the operator-state store under the daemon's private
// state directory and registers its routes. A server with no state directory
// keeps none, and its routes answer unavailable rather than pretending a save
// happened: what this store holds is the operator's own unsent words.
func (s *Server) operatorStateSetup(fleet *Fleet) {
	if fleet == nil || fleet.stateDir == "" {
		s.operatorStateRoutes(nil)
		return
	}
	store, err := openOperatorStateStore(filepath.Join(fleet.stateDir, operatorStateSubpath), nil)
	if err != nil {
		// The routes stay registered and answer 503: a client that cannot read
		// the operator's drafts must be told so, not handed an empty state that
		// looks like "nothing was typed anywhere".
		s.operatorStateRoutes(nil)
		return
	}
	s.operatorState = store
	s.operatorStateRoutes(store)
}

// operatorStateRoutes registers the operator-state routes. store is nil when it
// could not be opened, which every handler reports as unavailable.
func (s *Server) operatorStateRoutes(store *operatorStateStore) {
	s.mux.HandleFunc("GET /api/operator/state", func(w http.ResponseWriter, r *http.Request) {
		s.operatorStateRead(w, r, store)
	})
	s.mux.HandleFunc("PUT /api/operator/drafts", func(w http.ResponseWriter, r *http.Request) {
		s.operatorDraftSave(w, r, store)
	})
	s.mux.HandleFunc("DELETE /api/operator/drafts", func(w http.ResponseWriter, r *http.Request) {
		s.operatorDraftDelete(w, r, store)
	})
	s.mux.HandleFunc("PUT /api/operator/dismissals", func(w http.ResponseWriter, r *http.Request) {
		s.operatorDismiss(w, r, store)
	})
	s.mux.HandleFunc("PUT /api/operator/destinations", func(w http.ResponseWriter, r *http.Request) {
		s.operatorDestination(w, r, store)
	})
}

// operatorDecode reads one request body strictly: unknown fields and trailing
// JSON are refused, so a client with a newer shape is told rather than silently
// dropping what it sent.
func operatorDecode(w http.ResponseWriter, r *http.Request, dst any) bool {
	raw, err := readBoundedBody(r)
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{
			"error": "operator state body exceeds the bridge's limit",
			"code":  "too_large",
		})
		return false
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": fmt.Sprintf("malformed JSON: %v", err),
			"code":  "invalid_input",
		})
		return false
	}
	// The doc comment above promises this; without it a second JSON value was
	// accepted and dropped, which is exactly the silent loss it describes.
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "body must contain a single JSON value",
			"code":  "invalid_input",
		})
		return false
	}
	return true
}

// operatorDaemon resolves which daemon's operator state a route is about.
//
// The caller names it when it knows the label it reaches this host by, because
// one Studio opens several daemons and a draft saved through a forwarded host
// must stay with that host's work. A caller that names none — the ordinary
// case, one browser reaching the daemon that served it — is answered by this
// daemon's own stable identity, so a draft keyed before a client learned to
// send a label is still found after it does.
func (s *Server) operatorDaemon(raw string) string {
	if daemon := strings.TrimSpace(raw); daemon != "" {
		return daemon
	}
	if id := s.instanceIdentity(); id != "" {
		return id
	}
	// A bridge that keeps no state directory has no identity and also keeps no
	// operator state; naming this constant keeps the routes' answers shaped the
	// same rather than empty in a way a client would have to special-case.
	return "local"
}

// operatorStateRead answers everything this daemon keeps for one operator.
func (s *Server) operatorStateRead(w http.ResponseWriter, r *http.Request, store *operatorStateStore) {
	daemon := s.operatorDaemon(r.URL.Query().Get("daemon"))
	if store == nil {
		writeOperatorError(w, errOperatorUnavailable, nil, nil)
		return
	}
	writeJSON(w, http.StatusOK, store.snapshot(daemon))
}

// operatorDraftSave writes one ordinary composer draft, conditionally on the
// revision the editor read.
//
// When the text was already posted under a request ID this bridge holds a
// receipt for, the words are not stored: the agent has them, and a second
// durable copy of a sent prompt is exactly what this store must not keep. The
// client learns that from the answer's `sent` flag and clears its local edit.
func (s *Server) operatorDraftSave(w http.ResponseWriter, r *http.Request, store *operatorStateStore) {
	if store == nil {
		writeOperatorError(w, errOperatorUnavailable, nil, nil)
		return
	}
	var body contract.OperatorDraftSaveRequest
	if !operatorDecode(w, r, &body) {
		return
	}
	body.Daemon = s.operatorDaemon(body.Daemon)
	sent := false
	if body.WorkKind == contract.OperatorWorkSession && body.SentRequestID != "" {
		// A prompt and a steer may share a request ID, so both are asked. The
		// receipt is matched by its fingerprint as well: only the exact text
		// the agent already has is kept out of the store. A draft the operator
		// edited after sending is new unsent text, and it is stored.
		// The draft store knows only the text, so it can only prove the send
		// matched when that send carried nothing else: a prompt with mentions
		// or attachments hashes differently and its text stays stored.
		want := sendFingerprint(contract.SendOperationPrompt, contract.PromptRequest{Text: body.Text})
		wantSteer := sendFingerprint(contract.SendOperationSteer, contract.PromptRequest{Text: body.Text})
		for _, op := range []contract.SendOperation{
			contract.SendOperationPrompt,
			contract.SendOperationSteer,
		} {
			rec, ok := s.receiptStore().lookup(body.WorkID, op, body.SentRequestID)
			if !ok {
				continue
			}
			want := want
			if op == contract.SendOperationSteer {
				want = wantSteer
			}
			if rec.Fingerprint == want {
				sent = true
				break
			}
		}
	}
	draft, err := store.saveDraft(body, sent)
	if err != nil {
		var stored *contract.OperatorDraft
		if errors.Is(err, errOperatorConflict) && draft.Revision != 0 {
			stored = &draft
		}
		writeOperatorError(w, err, stored, nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"draft": draft, "sent": sent})
}

// operatorDraftDelete records a tombstone, conditionally on the revision the
// editor read: a clear made against a draft that moved keeps the newer text.
func (s *Server) operatorDraftDelete(w http.ResponseWriter, r *http.Request, store *operatorStateStore) {
	if store == nil {
		writeOperatorError(w, errOperatorUnavailable, nil, nil)
		return
	}
	var body contract.OperatorDraftDeleteRequest
	if !operatorDecode(w, r, &body) {
		return
	}
	body.Daemon = s.operatorDaemon(body.Daemon)
	draft, err := store.deleteDraft(body)
	if err != nil {
		var stored *contract.OperatorDraft
		if errors.Is(err, errOperatorConflict) {
			stored = &draft
		}
		writeOperatorError(w, err, stored, nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"draft": draft})
}

// operatorDismiss records one ask occurrence the operator closed, or undoes one.
func (s *Server) operatorDismiss(w http.ResponseWriter, r *http.Request, store *operatorStateStore) {
	if store == nil {
		writeOperatorError(w, errOperatorUnavailable, nil, nil)
		return
	}
	var body contract.OperatorDismissalSaveRequest
	if !operatorDecode(w, r, &body) {
		return
	}
	body.Daemon = s.operatorDaemon(body.Daemon)
	dismissal, err := store.dismiss(body)
	if err != nil {
		var stored *contract.OperatorDismissal
		if errors.Is(err, errOperatorConflict) {
			stored = &dismissal
		}
		writeOperatorError(w, err, nil, stored)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"dismissal": dismissal})
}

// operatorDestination records where the operator just opened work, and answers
// the bounded list that daemon now holds: what a fresh device offers as
// Continue.
func (s *Server) operatorDestination(w http.ResponseWriter, r *http.Request, store *operatorStateStore) {
	if store == nil {
		writeOperatorError(w, errOperatorUnavailable, nil, nil)
		return
	}
	var body contract.OperatorDestinationSaveRequest
	if !operatorDecode(w, r, &body) {
		return
	}
	body.Daemon = s.operatorDaemon(body.Daemon)
	requestID := strings.TrimSpace(r.URL.Query().Get("requestId"))
	// The destination as it was stored, so the record can name the fields
	// this save changed (who-did-what D8).
	previous, hadPrevious := store.destination(body)
	destinations, err := store.rememberDestination(body, requestID)
	if err != nil {
		writeOperatorError(w, err, nil, nil)
		return
	}
	before := destinationFields(contract.OperatorDestination{})
	if hadPrevious {
		before = destinationFields(previous)
	}
	after := destinationFields(contract.OperatorDestination{
		Kind: body.Kind, ID: body.ID, Project: body.Project, Title: body.Title,
	})
	noteRequestChanges(r, settingsChanges("PUT /api/operator/destinations", before, after))
	writeJSON(w, http.StatusOK, map[string]any{"destinations": destinations})
}

// destinationFields is a destination's fields, by the names a record uses:
// kind, id, project and title. The moment it was saved moves on every write,
// and the daemon is the key it is stored under, so neither is a field.
func destinationFields(d contract.OperatorDestination) map[string]any {
	return map[string]any{
		"kind":    d.Kind,
		"id":      d.ID,
		"project": d.Project,
		"title":   d.Title,
	}
}
