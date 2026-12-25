package bridge

import (
	"bufio"
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"strings"
)

// Every state-changing request the daemon answers leaves one record of who,
// what, when, from where and with what outcome (docs/who-did-what/design.md
// D4). This file is the record's three edges — the socket, the web listener and
// /mcp. The record and the store are audit.go; the read is audit_http.go.

// mcpPath is the endpoint whose calls are recorded one per tool, not one per
// request: its envelope carries the tool's name, so a record made at the edge
// would name the endpoint and nothing else.
const mcpPath = "/mcp"

// requestRecorder is one request's audit line, written once after the response
// status is known. It holds no body: a prompt, an answer, a plan or a secret
// passes through the request this recorder watches and none of it is kept.
type requestRecorder struct {
	s       *Server
	r       *http.Request
	surface string
	// status is the code written, 0 until something writes one.
	status int
	// reason is a refusal's reason, cut to a sentence.
	reason string
	// kind is the factory command's kind, and requestID the caller's own
	// request id, when the handler that read them passed them on.
	kind      string
	requestID string
	// tool and client are the /mcp call this record was made for.
	tool   string
	client string
	// actor is who the surface itself named, where the edge could not: an MCP
	// call is attributed to the client whose token authenticated it, never to
	// the owner whose socket happened to carry the request (D3).
	actor Actor
	// changes are the fields a settings handler found different, and their
	// new values when the field is on the allowlist (D8).
	changes []AuditChange
	done    bool
}

// requestRecorderKey is how a handler finds the recorder watching its request,
// so it can add the one fact the edge cannot see — a factory command's kind.
type requestRecorderKey struct{}

// auditRecordsMethod reports whether a method can change state. A read is never
// recorded (D4): the log is of what changed.
func auditRecordsMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return true
}

// beginRequest starts a record for r on surface, or returns nil when there is
// nothing to record: a read, a bridge with no audit log, or /mcp, which records
// each tool call instead.
func (s *Server) beginRequest(surface string, r *http.Request) *requestRecorder {
	if !auditRecordsMethod(r.Method) {
		return nil
	}
	if s.auditLog() == nil {
		return nil
	}
	if r.URL.Path == mcpPath {
		return nil
	}
	return &requestRecorder{s: s, r: r, surface: surface}
}

// refuse records that this request was refused, and why: a refused change is
// part of the audit (D4).
func (rec *requestRecorder) refuse(status int, reason string) {
	if rec == nil {
		return
	}
	rec.status = status
	rec.reason = auditOneSentence(reason)
}

// noteRefusal records a refusal's reason without its status, which the writer
// already captured: a JSON-RPC tool answer is an HTTP 200 carrying an error.
func (rec *requestRecorder) noteRefusal(reason string) {
	if rec == nil || rec.reason != "" {
		return
	}
	rec.reason = auditOneSentence(reason)
}

// auditOneSentence cuts a reason to one line of reasonable length. A reason is
// the operator's or the policy's own sentence, never a body.
func auditOneSentence(reason string) string {
	reason = strings.TrimSpace(reason)
	if i := strings.IndexAny(reason, "\r\n"); i >= 0 {
		reason = strings.TrimSpace(reason[:i])
	}
	const max = 200
	if len(reason) > max {
		reason = strings.TrimSpace(reason[:max]) + "…"
	}
	return reason
}

// wrap makes w report the status it was answered with, so the record can say
// what the outcome was. The returned writer is still a Hijacker and a Flusher
// when w was: an upgraded stream and an event feed are not this log's to break.
func (rec *requestRecorder) wrap(w http.ResponseWriter) http.ResponseWriter {
	if rec == nil {
		return w
	}
	return &auditWriter{ResponseWriter: w, rec: rec}
}

// auditWriter is the response writer a recorded request is answered through.
type auditWriter struct {
	http.ResponseWriter
	rec *requestRecorder
}

func (w *auditWriter) WriteHeader(code int) {
	if w.rec.status == 0 {
		w.rec.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *auditWriter) Write(b []byte) (int, error) {
	if w.rec.status == 0 {
		w.rec.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *auditWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *auditWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if hj, ok := w.ResponseWriter.(http.Hijacker); ok {
		return hj.Hijack()
	}
	return nil, nil, http.ErrNotSupported
}

// noteRefusal is reached by writeRPCStatus, which answers a tool refusal with a
// JSON-RPC error on an HTTP 200: the record says what the refusal was.
func (w *auditWriter) noteRefusal(reason string) { w.rec.noteRefusal(reason) }

// commit writes the record. It is called once, when the response is complete.
func (rec *requestRecorder) commit() {
	if rec == nil || rec.done {
		return
	}
	rec.done = true
	log := rec.s.auditLog()
	if log == nil {
		return
	}
	status := rec.status
	if status == 0 {
		status = http.StatusOK
	}
	route, ids := rec.s.routeFor(rec.r)
	actor, _ := ActorFrom(rec.r.Context())
	if strings.TrimSpace(rec.actor.Kind) != "" {
		// The surface knew better than the transport it arrived on: /mcp's
		// caller is the client its token names, not the owner of the socket the
		// request came in on (D3).
		actor = rec.actor
	}
	err := log.AppendRecord(AuditRecord{
		Actor:     actor,
		Surface:   rec.surface,
		Method:    rec.r.Method,
		Route:     route,
		IDs:       ids,
		Project:   recordProject(ids, rec.r),
		Item:      recordItem(ids, route),
		Tool:      rec.tool,
		Client:    rec.client,
		Kind:      rec.kind,
		Status:    status,
		Reason:    rec.reason,
		RequestID: rec.requestID,
		// The fragment is looked up here rather than by each handler, so no
		// handler has to remember it (D7).
		Summary: auditFragmentFor(route, rec.kind, rec.tool),
		Changes: rec.changes,
	})
	if err != nil {
		// The request was already answered. A log that cannot be written is
		// reported through the daemon's health (audit.go's Failure), never by
		// failing the change it was describing.
		slog.Default().Warn("bridge: audit record not written", "surface", rec.surface, "route", route, "err", err)
	}
}

// routeFor answers the route's template and the ids it named on this request
// (D4). It asks the mux each surface dispatches through: the shared mux, the
// coordinator peer mux (coordinator_peer.go), and the socket's own table
// (socket_routes.go), so a record carries the template of the route that
// actually served it. A route none of them knows is recorded by its path, which
// is the only name it has.
func (s *Server) routeFor(r *http.Request) (string, map[string]string) {
	if route, ids, ok := routeForMux(s.mux, r); ok {
		return route, ids
	}
	if s.coordinatorPeers != nil {
		if route, ids, ok := routeForMux(s.coordinatorPeers.mux, r); ok {
			return route, ids
		}
	}
	if route, ids, ok := matchSocketRoute(r.URL.Path); ok {
		return r.Method + " " + route.path, ids
	}
	return r.Method + " " + r.URL.Path, nil
}

// routeForMux resolves r's route template on mux, if mux serves it.
func routeForMux(mux *http.ServeMux, r *http.Request) (string, map[string]string, bool) {
	if mux == nil {
		return "", nil, false
	}
	_, pattern := mux.Handler(r)
	template := routeTemplate(pattern)
	if template == "" {
		return "", nil, false
	}
	return r.Method + " " + template, routeIDs(template, r.URL.Path), true
}

// routeTemplate is a mux pattern's path, without the method it may carry.
func routeTemplate(pattern string) string {
	if pattern == "" {
		return ""
	}
	if method, rest, ok := strings.Cut(pattern, " "); ok && !strings.HasPrefix(method, "/") {
		return rest
	}
	return pattern
}

// routeIDs pairs a template's parameters with the segments they matched. A
// pattern that consumes several segments (`{ref...}`) yields nothing here: its
// segments do not line up one for one, and an id guessed from the wrong
// position would be worse than none.
func routeIDs(template, path string) map[string]string {
	tsegs := strings.Split(strings.Trim(template, "/"), "/")
	psegs := strings.Split(strings.Trim(path, "/"), "/")
	if len(tsegs) != len(psegs) {
		return nil
	}
	var ids map[string]string
	for i, seg := range tsegs {
		if !strings.HasPrefix(seg, "{") || !strings.HasSuffix(seg, "}") || strings.Contains(seg, "...") {
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(seg, "{"), "}")
		if name == "" || psegs[i] == "" {
			continue
		}
		if ids == nil {
			ids = make(map[string]string, 2)
		}
		ids[name] = psegs[i]
	}
	return ids
}

// recordProject is the project a record names, when it names one: the id a
// route carried under a project-shaped parameter, or one the request asked
// about in its query.
func recordProject(ids map[string]string, r *http.Request) string {
	for _, key := range []string{"projectId", "project", "projectRoot", "root"} {
		if v := ids[key]; v != "" {
			return v
		}
	}
	if r == nil {
		return ""
	}
	q := r.URL.Query()
	for _, key := range []string{"projectId", "project", "projectRoot"} {
		if v := strings.TrimSpace(q.Get(key)); v != "" {
			return v
		}
	}
	return ""
}

// recordItem is the work item a record names, when it names one: the id a
// factory item route carried, or an item-shaped parameter of another route.
func recordItem(ids map[string]string, route string) string {
	for _, key := range []string{"itemId", "item"} {
		if v := ids[key]; v != "" {
			return v
		}
	}
	// The factory's item routes name the item `id`: POST
	// /api/factory/items/{id}/commands. The route is what tells it from an
	// agent's or a client's id.
	if strings.Contains(route, "/items/") {
		if v := ids["id"]; v != "" {
			return v
		}
	}
	return ""
}

// noteRequestDetail is how a handler adds the one fact the edge cannot see: a
// factory command's kind and the caller's request id, both read from a body
// that handler had already decoded. Neither is kept anywhere else.
func noteRequestDetail(r *http.Request, kind, requestID string) {
	rec, _ := r.Context().Value(requestRecorderKey{}).(*requestRecorder)
	if rec == nil {
		return
	}
	if kind != "" {
		rec.kind = auditOneSentence(kind)
	}
	if requestID != "" {
		rec.requestID = auditOneSentence(requestID)
	}
}

// noteRequestChanges is how a settings handler passes the fields its write
// changed (D8), after comparing the stored settings with the requested ones.
// A field whose value did not change is not passed. A field not on the route's
// allowlist is named with no value of its own.
func noteRequestChanges(r *http.Request, changes []AuditChange) {
	rec, _ := r.Context().Value(requestRecorderKey{}).(*requestRecorder)
	if rec == nil || len(changes) == 0 {
		return
	}
	rec.changes = changes
}

// withRequestRecorder puts rec on r's context, so a handler can note what only
// it knows.
func withRequestRecorder(r *http.Request, rec *requestRecorder) *http.Request {
	if rec == nil {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), requestRecorderKey{}, rec))
}

// beginToolCall starts a record for one /mcp tool call, or returns nil when the
// call changes nothing: a read-only tool and a dry run are not state changes
// (D4).
func (s *Server) beginToolCall(r *http.Request, c MCPClient, name string, args json.RawMessage) *requestRecorder {
	if s.auditLog() == nil {
		return nil
	}
	name = strings.TrimSpace(name)
	if name == "" || !mcpToolChangesState(name) {
		return nil
	}
	if mcpToolIsDryRun(args) {
		return nil
	}
	// Who the call is attributed to (D3): the client its token names, or the
	// built-in session a verified binding names. The socket's owner is only the
	// transport the request arrived on.
	actor := Actor{Kind: ActorClient, Name: c.ID}
	if principal, ok := mcpPrincipalFrom(r); ok && principal.Builtin {
		actor = Actor{Kind: ActorAgent, Name: principal.Binding.SessionID}
	}
	return &requestRecorder{s: s, r: r, surface: AuditSurfaceMCP, tool: name, client: c.ID, actor: actor}
}

// mcpToolReadOnly is the tools whose call changes nothing. Every other tool —
// including one this build has never heard of — is recorded, because the one
// thing an audit log must not do is lose a change to a list that went stale.
//
// The fleet's three reads are status, result and list; the factory's reads are
// the ones whose names say they answer without writing; the coordinator's two
// reads are its attention queue and its assignments.
var mcpToolReadOnly = map[string]bool{
	"status": true,
	"result": true,
	"list":   true,

	"factory_get":              true,
	"factory_list":             true,
	"factory_status":           true,
	"factory_health":           true,
	"factory_review_stats":     true,
	"factory_projects":         true,
	"factory_timeline":         true,
	"factory_transcript":       true,
	"factory_changes":          true,
	"factory_queue":            true,
	"factory_defaults":         true,
	"factory_activity":         true,
	"factory_backlog_list":     true,
	"factory_revision_pending": true,

	coordinatorToolAttention:   true,
	coordinatorToolAssignments: true,

	threadToolDocuments:    true,
	threadToolReadDocument: true,
	threadToolPulls:        true,
}

// mcpToolChangesState reports whether a call of name is a change.
func mcpToolChangesState(name string) bool { return !mcpToolReadOnly[name] }

// mcpToolIsDryRun reports whether the call asked to check itself without
// writing. A dry run records nothing, by the tool's own promise, so the log
// would be wrong to say it changed something.
func mcpToolIsDryRun(args json.RawMessage) bool {
	if len(args) == 0 {
		return false
	}
	var probe struct {
		DryRun *bool `json:"dryRun"`
	}
	if json.Unmarshal(args, &probe) != nil {
		return false
	}
	return probe.DryRun != nil && *probe.DryRun
}
