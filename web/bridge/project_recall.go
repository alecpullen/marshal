package bridge

// project_recall.go is Studio's project-scoped Recall (ML-08): a literal
// phrase search over one registered project's stored history and an exact
// inspection of one turn, both served by the project's own child without
// selecting, starting or resuming a session.
//
// The scope in every answer and every page cursor binds the receiving host's
// identity and its registered project root. It is a consistency check, not an
// authorization: the child still checks membership on every read.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"marshal/web/bridge/contract"
)

const (
	projectRecallPath        = "/api/projects/recall"
	projectRecallContextPath = "/api/projects/recall/context"
	// projectRecallCursorVersion is the envelope format's version. A cursor
	// written by another version is refused rather than guessed at.
	projectRecallCursorVersion = 1
	// projectRecallScopeSep separates the host identity from the canonical
	// project root inside a scope; neither contains it.
	projectRecallScopeSep = "\x00"
	// projectRecallSourceCode is the agent's coded refusal for an exact source
	// that no longer resolves in the receiving project.
	projectRecallSourceCode = "recall_source_unavailable"
)

// errProjectRecallAccessDenied is a refused scope: an unregistered project, a
// reference from another host or project, or a page cursor from another scope.
var errProjectRecallAccessDenied = errors.New("project recall access denied")

// errProjectRecallCursor is a malformed, empty or mismatched page cursor.
var errProjectRecallCursor = errors.New("project recall cursor is invalid")

// projectRecallRequest is the POST /api/projects/recall body: the selected
// project, one literal phrase and an optional scoped page cursor.
type projectRecallRequest struct {
	Project string `json:"project"`
	Query   string `json:"query"`
	Cursor  string `json:"cursor,omitempty"`
}

// projectRecallContextRequest is the POST /api/projects/recall/context body:
// the selected project, the exact ref and an optional expansion edge.
type projectRecallContextRequest struct {
	Project  string              `json:"project"`
	Ref      contract.RecallRef  `json:"ref"`
	Edge     *contract.RecallRef `json:"edge,omitempty"`
	LoadMore string              `json:"loadMore,omitempty"`
}

// projectRecallCursor is the opaque envelope a project search's NextCursor
// carries: the scope, the exact trimmed phrase and the upstream cursor. A page
// request belongs to its original project, host and query.
type projectRecallCursor struct {
	Version int    `json:"v"`
	Scope   string `json:"s"`
	Query   string `json:"q"`
	Cursor  string `json:"c"`
}

// projectRecallScope is the receiving host identity and the registered project
// root. The host identity is this daemon's own instance identity, never a
// label the client supplied.
func (s *Server) projectRecallScope(root string) string {
	return s.instanceIdentity() + projectRecallScopeSep + root
}

// projectRecallScopeRoot checks that root is a registered project and returns
// it as the bridge registered it: the canonical identity the scope names.
func (s *Server) projectRecallScopeRoot(root string) (string, error) {
	if s.fleet == nil || s.fleet.ws == nil {
		return "", errProjectRecallAccessDenied
	}
	for _, p := range s.fleet.ws.Projects() {
		if p == root {
			return p, nil
		}
	}
	return "", errProjectRecallAccessDenied
}

// encodeProjectRecallCursor wraps the upstream cursor in the scope and phrase
// it belongs to.
func encodeProjectRecallCursor(scope, phrase, upstream string) (string, error) {
	raw, err := json.Marshal(projectRecallCursor{
		Version: projectRecallCursorVersion,
		Scope:   scope,
		Query:   phrase,
		Cursor:  upstream,
	})
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// decodeProjectRecallCursor unwraps a page cursor, refusing malformed, empty or
// mismatched tuples before any read is dispatched.
func decodeProjectRecallCursor(encoded, scope, phrase string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return "", errProjectRecallCursor
	}
	var c projectRecallCursor
	if err := json.Unmarshal(raw, &c); err != nil || c.Version != projectRecallCursorVersion || c.Cursor == "" {
		return "", errProjectRecallCursor
	}
	if c.Scope != scope {
		return "", errProjectRecallAccessDenied
	}
	if c.Query != phrase {
		return "", errProjectRecallCursor
	}
	return c.Cursor, nil
}

// projectRead calls a driver-only read on the registered project's child. It
// returns an error without starting or resuming a conversation on failure.
func (f *Fleet) projectRead(ctx context.Context, root, method string, params any) (json.RawMessage, error) {
	if err := f.registeredProject(root); err != nil {
		return nil, errProjectRecallAccessDenied
	}
	pc, err := f.projectChildFor(ctx, root)
	if err != nil {
		return nil, err
	}
	pc.mu.Lock()
	child := pc.child
	pc.mu.Unlock()
	if child == nil {
		return nil, fmt.Errorf("bridge: the project child for %s is not running", root)
	}
	raw, err := child.Request(ctx, method, params)
	if err != nil {
		if isMethodNotFound(err) {
			return nil, ErrUnsupported{Feature: "project_recall"}
		}
		return nil, err
	}
	return raw, nil
}

// projectRecall proxies a literal project search; invalid scope or page fails.
func (s *Server) projectRecall(w http.ResponseWriter, r *http.Request) {
	if s.fleet == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not a daemon"})
		return
	}
	raw, err := readBoundedBody(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body: " + err.Error()})
		return
	}
	var body projectRecallRequest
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
		writeProjectRecallError(w, err)
		return
	}
	phrase := strings.TrimSpace(body.Query)
	if phrase == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "query is required"})
		return
	}
	scope := s.projectRecallScope(root)
	upstreamCursor := ""
	if body.Cursor != "" {
		upstreamCursor, err = decodeProjectRecallCursor(body.Cursor, scope, phrase)
		if err != nil {
			writeProjectRecallError(w, err)
			return
		}
	}
	params := map[string]any{"query": phrase}
	if upstreamCursor != "" {
		params["cursor"] = upstreamCursor
	}
	result, err := s.fleet.projectRead(r.Context(), root, "project/recall", params)
	if err != nil {
		writeProjectRecallError(w, err)
		return
	}
	var resp contract.RecallResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "bridge: decode project recall: " + err.Error(), "code": "retryable"})
		return
	}
	for i := range resp.Hits {
		resp.Hits[i].Ref.Scope = scope
	}
	if resp.NextCursor != "" {
		wrapped, err := encodeProjectRecallCursor(scope, phrase, resp.NextCursor)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "bridge: encode recall cursor"})
			return
		}
		resp.NextCursor = wrapped
	}
	writeJSON(w, http.StatusOK, resp)
}

// projectRecallContext proxies a project inspection; unavailable sends no text.
func (s *Server) projectRecallContext(w http.ResponseWriter, r *http.Request) {
	if s.fleet == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not a daemon"})
		return
	}
	raw, err := readBoundedBody(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body: " + err.Error()})
		return
	}
	var body projectRecallContextRequest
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
		writeProjectRecallError(w, err)
		return
	}
	scope := s.projectRecallScope(root)
	if body.Ref.Scope != scope {
		writeProjectRecallError(w, errProjectRecallAccessDenied)
		return
	}
	switch body.LoadMore {
	case "":
		if body.Edge != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "an edge is only accepted with loadMore before or after"})
			return
		}
	case "before", "after":
		if body.Edge == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "loadMore requires an edge"})
			return
		}
		if body.Edge.Scope != scope {
			writeProjectRecallError(w, errProjectRecallAccessDenied)
			return
		}
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "loadMore must be before or after"})
		return
	}
	params := map[string]any{"ref": unscopedRecallRef(body.Ref)}
	if body.Edge != nil {
		params["edge"] = unscopedRecallRef(*body.Edge)
		params["loadMore"] = body.LoadMore
	}
	result, err := s.fleet.projectRead(r.Context(), root, "project/recall_context", params)
	if err != nil {
		writeProjectRecallError(w, err)
		return
	}
	var resp contract.RecallContextResponse
	if err := json.Unmarshal(result, &resp); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "bridge: decode project recall context: " + err.Error(), "code": "retryable"})
		return
	}
	resp.Ref.Scope = scope
	for i := range resp.Turns {
		resp.Turns[i].Ref.Scope = scope
	}
	writeJSON(w, http.StatusOK, resp)
}

// unscopedRecallRef is the ref as the agent knows it: the scope belongs to the
// bridge's HTTP surface and is never sent to the child.
func unscopedRecallRef(ref contract.RecallRef) contract.RecallRef {
	ref.Scope = ""
	return ref
}

// writeProjectRecallError maps the project recall failures: a refused scope or
// foreign ref is access denied, a missing or cross-project exact source is
// Source unavailable, an unsupported child is unavailable capability, and any
// other upstream read failure is retryable.
func writeProjectRecallError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errProjectRecallAccessDenied):
		writeJSON(w, http.StatusForbidden, map[string]string{
			"error": "project recall is not available for this project or reference",
			"code":  "access_denied",
		})
		return
	case errors.Is(err, errProjectRecallCursor):
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": err.Error(),
			"code":  "invalid_cursor",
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
			"error": unsupported.Error(),
			"code":  "unavailable",
		})
		return
	}
	var rpc *rpcError
	if errors.As(err, &rpc) && rpc.Code == rpcInvalidParams {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": rpc.Message})
		return
	}
	writeJSON(w, http.StatusBadGateway, map[string]string{
		"error": err.Error(),
		"code":  "retryable",
	})
}
