package bridge

import (
	"net/http"

	"marshal/web/bridge/contract"
)

// The always-on Marshal's routes (docs/marshal-always-on).
//
// The Studio's Marshal page shipped ahead of its backend, and MA-1 brought the
// home up out of the stubs, MA-2 the watch, the drop and the answer, and MA-3
// the pause: the route the person's page reaches to tell the watch to hold
// its updates.

// marshalHomeRoutes registers them on the /api mux, beside the coordinator
// routes and under the same listener and principal rules.
func (s *Server) marshalHomeRoutes() {
	s.mux.HandleFunc("GET /api/marshal/watch", s.marshalWatch)
	s.mux.HandleFunc("GET /api/marshal/stories", s.marshalStories)
	s.mux.HandleFunc("POST /api/marshal/decisions/{id}/answer", s.marshalAnswerDecision)
	s.mux.HandleFunc("POST /api/marshal/watching", s.marshalWatching)
	s.mux.HandleFunc("POST /api/marshal/commitments/{id}/drop", s.marshalDropCommitment)
}

// marshalWatching answers POST /api/marshal/watching (D9): the person pauses
// or resumes the watch from the Studio's page. A pause records itself and
// still records changes; they are delivered on resume under the ordinary
// rules, so a pause is the watch's own quiet, not a loss.
//
// It is the person's act, like an answer or a drop, and not an MCP tool: the
// watcher keeps watching for the bridge, and this one route says whether the
// conversation may speak.
func (s *Server) marshalWatching(w http.ResponseWriter, r *http.Request) {
	var body contract.MarshalWatchingRequest
	if !decodeStrictJSON(w, r, &body) {
		return
	}
	store, err := s.marshalWatchAvailable()
	if err != nil {
		writeMarshalWatchError(w, err)
		return
	}
	if err := store.WatcherPause(body.Paused); err != nil {
		writeMarshalWatchError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, store.Snapshot().Watching)
}
