package bridge

import (
	"net/http"
	"strings"

	"marshal/web/bridge/contract"
)

// The always-on Marshal's routes, before the always-on Marshal
// (docs/marshal-always-on).
//
// The Studio's Marshal page ships ahead of its backend, so the daemon it talks
// to serves these five routes and says plainly that it cannot do the work yet.
// Each checks the shape of its request and answers 501: nothing is stored,
// nothing is started and nothing is read. Plans MA-1 to MA-3 replace each
// handler with the real one: MA-1 the home, MA-2 the watch, the answer and the
// drop, and MA-3 the pause.

// marshalUnavailable is what every one of them says.
const marshalUnavailable = "This daemon can't run Marshal yet."

// marshalHomeRoutes registers them on the /api mux, beside the coordinator
// routes and under the same listener and principal rules.
func (s *Server) marshalHomeRoutes() {
	s.mux.HandleFunc("GET /api/marshal/home", s.marshalNotYet)
	s.mux.HandleFunc("GET /api/marshal/watch", s.marshalNotYet)
	s.mux.HandleFunc("POST /api/marshal/decisions/{id}/answer", s.marshalAnswerNotYet)
	s.mux.HandleFunc("POST /api/marshal/watching", s.marshalWatchingNotYet)
	s.mux.HandleFunc("POST /api/marshal/commitments/{id}/drop", s.marshalNotYet)
}

// marshalNotYet answers a route whose request carries no body.
func (s *Server) marshalNotYet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusNotImplemented, map[string]string{"error": marshalUnavailable})
}

// marshalAnswerNotYet refuses an answer that names no option, as the real route
// will, and otherwise says the decision cannot be answered here.
func (s *Server) marshalAnswerNotYet(w http.ResponseWriter, r *http.Request) {
	var body contract.MarshalAnswerRequest
	if !decodeStrictJSON(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.OptionID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "optionId is required"})
		return
	}
	s.marshalNotYet(w, r)
}

// marshalWatchingNotYet reads the pause it was asked for and does not keep it.
func (s *Server) marshalWatchingNotYet(w http.ResponseWriter, r *http.Request) {
	var body contract.MarshalWatchingRequest
	if !decodeStrictJSON(w, r, &body) {
		return
	}
	s.marshalNotYet(w, r)
}
