package bridge

// project_friction.go is Studio's project-scoped harness friction review
// (ML-09): an on-demand summary of two fixed signals from saved postmortems
// and an exact example read, both served by the project's own child without
// selecting, starting or resuming a session.
//
// The scope in every returned example ref binds the receiving host's identity
// and its registered project root. It is a consistency check, not an
// authorization: the child still checks membership and report ownership on
// every read.

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"marshal/web/bridge/contract"
)

const (
	projectFrictionPath        = "/api/projects/friction"
	projectFrictionExamplePath = "/api/projects/friction/example"
	// projectFrictionMethod is the agent method the review proxies; the
	// example shares its failure mapping.
	frictionMethodReview  = "project/friction"
	frictionMethodExample = "project/friction_example"
)

// projectFrictionRequest is the POST /api/projects/friction body: the selected
// project.
type projectFrictionRequest struct {
	Project string `json:"project"`
}

// projectFrictionRefRequest is the HTTP selector on its way in: every field is
// required, so the index is a pointer to reject an omitted one rather than
// silently serving entry 0.
type projectFrictionRefRequest struct {
	SessionID string `json:"sessionId"`
	Revision  string `json:"revision"`
	Signal    string `json:"signal"`
	Index     *int   `json:"index"`
	Scope     string `json:"scope"`
}

// projectFrictionExampleRequest is the POST /api/projects/friction/example
// body: the selected project and the exact saved report entry selector.
type projectFrictionExampleRequest struct {
	Project string                    `json:"project"`
	Ref     projectFrictionRefRequest `json:"ref"`
}

// projectFriction proxies an on-demand review of the selected project.
func (s *Server) projectFriction(w http.ResponseWriter, r *http.Request) {
	if s.fleet == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not a daemon"})
		return
	}
	raw, err := readBoundedBody(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body: " + err.Error()})
		return
	}
	var body projectFrictionRequest
	if err := decodeInto(raw, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body: " + err.Error()})
		return
	}
	if strings.TrimSpace(body.Project) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "project is required"})
		return
	}
	root, err := s.projectRecallScopeRoot(body.Project)
	if err != nil {
		writeProjectFrictionError(w, err)
		return
	}
	scope := s.projectRecallScope(root)
	result, err := s.fleet.projectRead(r.Context(), root, frictionMethodReview, map[string]any{})
	if err != nil {
		writeProjectFrictionError(w, err)
		return
	}
	var resp contract.FrictionReview
	if err := json.Unmarshal(result, &resp); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{
			"error": "project friction review failed",
			"code":  "retryable",
		})
		return
	}
	// Scope every returned example ref so a selector cannot cross hosts or
	// projects; the child ignores it on the way back in.
	for i := range resp.Buckets {
		for j := range resp.Buckets[i].Examples {
			resp.Buckets[i].Examples[j].Scope = scope
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// projectFrictionExample validates scope then proxies an example read or
// refuses it. A confirmed miss relays {"available": false} with no text.
func (s *Server) projectFrictionExample(w http.ResponseWriter, r *http.Request) {
	if s.fleet == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not a daemon"})
		return
	}
	raw, err := readBoundedBody(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body: " + err.Error()})
		return
	}
	var body projectFrictionExampleRequest
	if err := decodeInto(raw, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body: " + err.Error()})
		return
	}
	if strings.TrimSpace(body.Project) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "project is required"})
		return
	}
	root, err := s.projectRecallScopeRoot(body.Project)
	if err != nil {
		writeProjectFrictionError(w, err)
		return
	}
	scope := s.projectRecallScope(root)
	if body.Ref.Scope != scope {
		writeProjectFrictionError(w, errProjectRecallAccessDenied)
		return
	}
	in := body.Ref
	if in.SessionID == "" || in.Revision == "" || in.Index == nil || *in.Index < 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ref requires sessionId, revision and a non-negative index"})
		return
	}
	if in.Signal != contract.FrictionSignalParseFailure && in.Signal != contract.FrictionSignalOutputLimit {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported friction signal"})
		return
	}
	// The scope belongs to the bridge's HTTP surface and is never sent to the
	// child.
	ref := contract.FrictionRef{
		SessionID: in.SessionID,
		Revision:  in.Revision,
		Signal:    in.Signal,
		Index:     *in.Index,
	}
	result, err := s.fleet.projectRead(r.Context(), root, frictionMethodExample, map[string]any{"ref": ref})
	if err != nil {
		writeProjectFrictionError(w, err)
		return
	}
	var resp contract.FrictionExcerpt
	if err := json.Unmarshal(result, &resp); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{
			"error": "project friction example read failed",
			"code":  "retryable",
		})
		return
	}
	// Only typed, allowlisted fields cross the boundary; an unavailable answer
	// carries nothing else.
	if !resp.Available {
		resp = contract.FrictionExcerpt{}
	}
	writeJSON(w, http.StatusOK, resp)
}

// writeProjectFrictionError maps friction failures: a refused scope or foreign
// ref is access denied, an unsupported child is unavailable capability, and
// any other upstream read failure is retryable without echoing internal
// paths or report text.
func writeProjectFrictionError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errProjectRecallAccessDenied):
		writeJSON(w, http.StatusForbidden, map[string]string{
			"error": "project friction is not available for this project or reference",
			"code":  "access_denied",
		})
		return
	case errors.Is(err, errProjectRecallCursor):
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "invalid request",
			"code":  "invalid_request",
		})
		return
	}
	var child *childError
	if errors.As(err, &child) {
		if code, _, ok := child.refusal(); ok && code == projectRecallSourceCode {
			writeJSON(w, http.StatusNotFound, map[string]string{
				"error": "source unavailable",
				"code":  "source_unavailable",
			})
			return
		}
	}
	var unsupported ErrUnsupported
	if errors.As(err, &unsupported) {
		writeJSON(w, http.StatusNotImplemented, map[string]string{
			"error": "project friction is not supported by this host",
			"code":  "unavailable",
		})
		return
	}
	var rpc *rpcError
	if errors.As(err, &rpc) && rpc.Code == rpcInvalidParams {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "invalid friction request",
			"code":  "invalid_request",
		})
		return
	}
	writeJSON(w, http.StatusBadGateway, map[string]string{
		"error": "project friction read failed",
		"code":  "retryable",
	})
}
