package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// errInvalidLibrary marks a library request the bridge refuses itself.
// The HTTP layer maps it to 400.
var errInvalidLibrary = errors.New("bridge: invalid library request")

// errScopeMismatch is returned when a staged install is confirmed under a
// different scope or project than it was previewed for. The agent keeps
// staged installs per session, so the token would not be found there.
var errScopeMismatch = errors.New("bridge: staged install belongs to a different scope; preview it again")

// maxStagedTokens bounds the token map. Tokens are short-lived and a
// discarded or confirmed one is forgotten; this only guards a client that
// previews forever and never finishes.
const maxStagedTokens = 256

// libraryState remembers which control-agent session staged each install
// token. The agent scopes staging by session, and the scope directory by
// the session's roots, so preview, confirm and discard must all reach the
// same session.
type libraryState struct {
	mu     sync.Mutex
	staged map[string]string // token -> session id
	order  []string          // tokens, oldest first
}

func (l *libraryState) remember(token, sessionID string) {
	if token == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.staged == nil {
		l.staged = make(map[string]string)
	}
	if _, ok := l.staged[token]; !ok {
		for len(l.order) >= maxStagedTokens {
			delete(l.staged, l.order[0])
			l.order = l.order[1:]
		}
		l.order = append(l.order, token)
	}
	l.staged[token] = sessionID
}

func (l *libraryState) lookup(token string) (string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	sid, ok := l.staged[token]
	return sid, ok
}

func (l *libraryState) forget(token string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.staged, token)
	for i, t := range l.order {
		if t == token {
			l.order = append(l.order[:i], l.order[i+1:]...)
			break
		}
	}
}

// librarySession picks the control-agent session a library operation runs
// on: the control session for global scope, the project's own session for
// project scope. The scope string is also sent to the agent, which
// validates it.
func (f *Fleet) librarySession(ctx context.Context, scope, project string) (string, error) {
	switch scope {
	case "", "global":
		return f.controlSessionID(ctx)
	case "project":
		if project == "" {
			return "", fmt.Errorf("%w: project scope needs a project", errInvalidLibrary)
		}
		return f.projectSession(ctx, project)
	default:
		return "", fmt.Errorf("%w: scope must be %q or %q", errInvalidLibrary, "global", "project")
	}
}

// libraryCall sends one session-scoped method on the library session for
// scope and project.
func (f *Fleet) libraryCall(ctx context.Context, scope, project, method string, params map[string]any) (json.RawMessage, error) {
	sid, err := f.librarySession(ctx, scope, project)
	if err != nil {
		return nil, err
	}
	return f.libraryCallOn(ctx, sid, method, params)
}

func (f *Fleet) libraryCallOn(ctx context.Context, sid, method string, params map[string]any) (json.RawMessage, error) {
	p := make(map[string]any, len(params)+1)
	for k, v := range params {
		p[k] = v
	}
	p["sessionId"] = sid
	return f.controlRequest(ctx, method, p)
}

// filterByScope keeps the entries of raw[key] whose "scope" equals scope.
// A project session lists both scopes, but the page asks for one. A body
// that is not the expected shape passes through untouched.
func filterByScope(raw json.RawMessage, key, scope string) json.RawMessage {
	var body map[string]json.RawMessage
	if json.Unmarshal(raw, &body) != nil {
		return raw
	}
	var entries []json.RawMessage
	if json.Unmarshal(body[key], &entries) != nil {
		return raw
	}
	kept := make([]json.RawMessage, 0, len(entries))
	for _, e := range entries {
		var s struct {
			Scope string `json:"scope"`
		}
		if json.Unmarshal(e, &s) == nil && s.Scope == scope {
			kept = append(kept, e)
		}
	}
	body[key], _ = json.Marshal(kept)
	out, err := json.Marshal(body)
	if err != nil {
		return raw
	}
	return out
}

// libraryScope reads and validates scope and project from the query. A
// bad project root writes 400 and returns ok=false.
func libraryScope(w http.ResponseWriter, scope, project string) (string, string, bool) {
	if scope == "" {
		scope = "global"
	}
	if scope == "project" {
		if err := ValidateProjectRoot(project); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return "", "", false
		}
	}
	return scope, project, true
}

// libraryKind is one installable thing: skills and plugins share a shape
// and differ only in method names and the staging token's field name.
type libraryKind struct {
	name       string // audit and error text: "skill", "plugin"
	listMethod string
	listKey    string
	stageMeth  string // preview / scan
	confirm    string
	discard    string
	remove     string
	tokenField string
	installed  string // audit event names
	removed    string
}

var (
	skillsKind = libraryKind{
		name: "skill", listMethod: "session/skills_list", listKey: "skills",
		stageMeth: "session/skills_install_preview", confirm: "session/skills_install_confirm",
		discard: "session/skills_install_discard", remove: "session/skills_remove",
		tokenField: "stagingToken", installed: AuditSkillInstalled, removed: AuditSkillRemoved,
	}
	pluginsKind = libraryKind{
		name: "plugin", listMethod: "session/plugins_list", listKey: "plugins",
		stageMeth: "session/plugins_install_scan", confirm: "session/plugins_install_confirm",
		discard: "session/plugins_install_discard", remove: "session/plugins_remove",
		tokenField: "scanToken", installed: AuditPluginInstalled, removed: AuditPluginRemoved,
	}
)

func (s *Server) libraryList(k libraryKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, project, ok := libraryScope(w, r.URL.Query().Get("scope"), r.URL.Query().Get("project"))
		if !ok {
			return
		}
		raw, err := s.fleet.libraryCall(r.Context(), scope, project, k.listMethod, map[string]any{"scope": scope})
		if err != nil {
			writeErr(w, err)
			return
		}
		writeRaw(w, filterByScope(raw, k.listKey, scope))
	}
}

// libraryStage previews a skill or scans a plugin. The install is staged
// on the session that will own it, chosen by the optional scope and
// project; global by default.
func (s *Server) libraryStage(k libraryKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Source  string `json:"source"`
			Ref     string `json:"ref"`
			Scope   string `json:"scope"`
			Project string `json:"project"`
		}
		if !decodeJSON(w, r, &body) {
			return
		}
		if body.Source == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "source is required"})
			return
		}
		scope, project, ok := libraryScope(w, body.Scope, body.Project)
		if !ok {
			return
		}
		sid, err := s.fleet.librarySession(r.Context(), scope, project)
		if err != nil {
			writeErr(w, err)
			return
		}
		params := map[string]any{"source": body.Source}
		if body.Ref != "" {
			params["ref"] = body.Ref
		}
		raw, err := s.fleet.libraryCallOn(r.Context(), sid, k.stageMeth, params)
		if err != nil {
			writeErr(w, err)
			return
		}
		var res map[string]json.RawMessage
		if json.Unmarshal(raw, &res) == nil {
			var token string
			_ = json.Unmarshal(res[k.tokenField], &token)
			s.fleet.lib.remember(token, sid)
		}
		writeRaw(w, raw)
	}
}

func (s *Server) libraryConfirm(k libraryKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body := map[string]string{}
		if !decodeJSON(w, r, &body) {
			return
		}
		token := body[k.tokenField]
		if token == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": k.tokenField + " is required"})
			return
		}
		scope, project, ok := libraryScope(w, body["scope"], body["project"])
		if !ok {
			return
		}
		sid, err := s.fleet.librarySession(r.Context(), scope, project)
		if err != nil {
			writeErr(w, err)
			return
		}
		if staged, known := s.fleet.lib.lookup(token); known && staged != sid {
			writeErr(w, errScopeMismatch)
			return
		}
		raw, err := s.fleet.libraryCallOn(r.Context(), sid, k.confirm,
			map[string]any{k.tokenField: token, "scope": scope})
		if err != nil {
			writeErr(w, err)
			return
		}
		s.fleet.lib.forget(token)
		var res struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal(raw, &res)
		s.fleet.auditf(AuditEvent{Event: k.installed, OwnerID: DefaultOwnerID, Detail: res.Name + " (" + scope + ")"})
		writeRaw(w, raw)
	}
}

func (s *Server) libraryDiscard(k libraryKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body := map[string]string{}
		if !decodeJSON(w, r, &body) {
			return
		}
		token := body[k.tokenField]
		if token == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": k.tokenField + " is required"})
			return
		}
		sid, known := s.fleet.lib.lookup(token)
		if !known {
			// Never staged by this bridge (or already forgotten): the
			// control session is where an unscoped preview lands.
			var err error
			if sid, err = s.fleet.controlSessionID(r.Context()); err != nil {
				writeErr(w, err)
				return
			}
		}
		raw, err := s.fleet.libraryCallOn(r.Context(), sid, k.discard, map[string]any{k.tokenField: token})
		if err != nil {
			writeErr(w, err)
			return
		}
		s.fleet.lib.forget(token)
		writeRaw(w, raw)
	}
}

func (s *Server) libraryRemove(k libraryKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, project, ok := libraryScope(w, r.URL.Query().Get("scope"), r.URL.Query().Get("project"))
		if !ok {
			return
		}
		name := r.PathValue("name")
		raw, err := s.fleet.libraryCall(r.Context(), scope, project, k.remove,
			map[string]any{"name": name, "scope": scope})
		if err != nil {
			writeErr(w, err)
			return
		}
		s.fleet.auditf(AuditEvent{Event: k.removed, OwnerID: DefaultOwnerID, Detail: name + " (" + scope + ")"})
		writeRaw(w, raw)
	}
}

// memoryProject validates the required ?project= of a memory route.
func memoryProject(w http.ResponseWriter, r *http.Request) (string, bool) {
	project := r.URL.Query().Get("project")
	if err := ValidateProjectRoot(project); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return "", false
	}
	return project, true
}

func memoryID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "memory id must be a non-zero integer"})
		return 0, false
	}
	return id, true
}

func (s *Server) memoryList(w http.ResponseWriter, r *http.Request) {
	project, ok := memoryProject(w, r)
	if !ok {
		return
	}
	// The scope filter (project, workspace, global) is validated by the
	// agent, which answers an unknown one with invalid params.
	var params map[string]any
	if scope := r.URL.Query().Get("scope"); scope != "" {
		params = map[string]any{"scope": scope}
	}
	raw, err := s.fleet.libraryCall(r.Context(), "project", project, "session/memory_list", params)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeRaw(w, raw)
}

func (s *Server) memoryDelete(w http.ResponseWriter, r *http.Request) {
	project, ok := memoryProject(w, r)
	if !ok {
		return
	}
	id, ok := memoryID(w, r)
	if !ok {
		return
	}
	raw, err := s.fleet.libraryCall(r.Context(), "project", project, "session/memory_delete", map[string]any{"id": id})
	if err != nil {
		writeErr(w, err)
		return
	}
	s.fleet.auditf(AuditEvent{Event: AuditMemoryDeleted, OwnerID: DefaultOwnerID, Detail: strconv.FormatInt(id, 10)})
	writeRaw(w, raw)
}

func (s *Server) memorySetConfidence(w http.ResponseWriter, r *http.Request) {
	project, ok := memoryProject(w, r)
	if !ok {
		return
	}
	id, ok := memoryID(w, r)
	if !ok {
		return
	}
	var body struct {
		Confidence string `json:"confidence"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Confidence == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "confidence is required"})
		return
	}
	raw, err := s.fleet.libraryCall(r.Context(), "project", project, "session/memory_set_confidence",
		map[string]any{"id": id, "confidence": body.Confidence})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeRaw(w, raw)
}

// memorySuggestions lists project memories another project holds too, with
// the scope each could be promoted to.
func (s *Server) memorySuggestions(w http.ResponseWriter, r *http.Request) {
	project, ok := memoryProject(w, r)
	if !ok {
		return
	}
	raw, err := s.fleet.libraryCall(r.Context(), "project", project, "session/memory_suggestions", nil)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeRaw(w, raw)
}

// memoryPromote moves a memory to a wider scope.
func (s *Server) memoryPromote(w http.ResponseWriter, r *http.Request) {
	project, ok := memoryProject(w, r)
	if !ok {
		return
	}
	id, ok := memoryID(w, r)
	if !ok {
		return
	}
	var body struct {
		Scope    string `json:"scope"`
		ScopeKey string `json:"scopeKey"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Scope == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "scope is required"})
		return
	}
	params := map[string]any{"id": id, "scope": body.Scope}
	if body.ScopeKey != "" {
		params["scopeKey"] = body.ScopeKey
	}
	raw, err := s.fleet.libraryCall(r.Context(), "project", project, "session/memory_promote", params)
	if err != nil {
		writeErr(w, err)
		return
	}
	s.fleet.auditf(AuditEvent{Event: AuditMemoryPromoted, OwnerID: DefaultOwnerID,
		Detail: strconv.FormatInt(id, 10) + " -> " + body.Scope})
	writeRaw(w, raw)
}

// suggestionID validates the {id} of a suggestion route.
func suggestionID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "suggestion id must be a non-zero integer"})
		return 0, false
	}
	return id, true
}

// suggestionList lists the project's suggestions: pending first, then resolved
// history. No audit event is written for a read.
func (s *Server) suggestionList(w http.ResponseWriter, r *http.Request) {
	project, ok := memoryProject(w, r)
	if !ok {
		return
	}
	raw, err := s.fleet.libraryCall(r.Context(), "project", project, "session/suggestion_list", nil)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeRaw(w, raw)
}

// suggestionEdit changes a pending suggestion's lesson and kind at its revision.
func (s *Server) suggestionEdit(w http.ResponseWriter, r *http.Request) {
	project, ok := memoryProject(w, r)
	if !ok {
		return
	}
	id, ok := suggestionID(w, r)
	if !ok {
		return
	}
	var body struct {
		Revision int64  `json:"revision"`
		Lesson   string `json:"lesson"`
		Kind     string `json:"kind"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	raw, err := s.fleet.libraryCall(r.Context(), "project", project, "session/suggestion_edit", map[string]any{
		"id": id, "revision": body.Revision, "lesson": body.Lesson, "kind": body.Kind,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	s.fleet.auditf(AuditEvent{Event: AuditSuggestionEdited, OwnerID: DefaultOwnerID, Detail: strconv.FormatInt(id, 10)})
	writeRaw(w, raw)
}

// suggestionApprove applies a pending suggestion to project memory at its
// revision.
func (s *Server) suggestionApprove(w http.ResponseWriter, r *http.Request) {
	project, ok := memoryProject(w, r)
	if !ok {
		return
	}
	id, ok := suggestionID(w, r)
	if !ok {
		return
	}
	var body struct {
		Revision int64 `json:"revision"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	raw, err := s.fleet.libraryCall(r.Context(), "project", project, "session/suggestion_approve", map[string]any{
		"id": id, "revision": body.Revision,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	s.fleet.auditf(AuditEvent{Event: AuditSuggestionApproved, OwnerID: DefaultOwnerID, Detail: strconv.FormatInt(id, 10)})
	writeRaw(w, raw)
}

// suggestionDismiss resolves a pending suggestion as dismissed.
func (s *Server) suggestionDismiss(w http.ResponseWriter, r *http.Request) {
	project, ok := memoryProject(w, r)
	if !ok {
		return
	}
	id, ok := suggestionID(w, r)
	if !ok {
		return
	}
	var body struct {
		Revision int64 `json:"revision"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	raw, err := s.fleet.libraryCall(r.Context(), "project", project, "session/suggestion_dismiss", map[string]any{
		"id": id, "revision": body.Revision,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	s.fleet.auditf(AuditEvent{Event: AuditSuggestionDismissed, OwnerID: DefaultOwnerID, Detail: strconv.FormatInt(id, 10)})
	writeRaw(w, raw)
}

// suggestionUndo undoes an approved suggestion when its linked project memory
// is unchanged. The route takes no body.
func (s *Server) suggestionUndo(w http.ResponseWriter, r *http.Request) {
	project, ok := memoryProject(w, r)
	if !ok {
		return
	}
	id, ok := suggestionID(w, r)
	if !ok {
		return
	}
	raw, err := s.fleet.libraryCall(r.Context(), "project", project, "session/suggestion_undo", map[string]any{
		"id": id,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	s.fleet.auditf(AuditEvent{Event: AuditSuggestionUndone, OwnerID: DefaultOwnerID, Detail: strconv.FormatInt(id, 10)})
	writeRaw(w, raw)
}

// suggestionEvidence proxies a scoped citation read; bad input or a failed
// upstream read produces an error without exposing source text.
func (s *Server) suggestionEvidence(w http.ResponseWriter, r *http.Request) {
	project, ok := memoryProject(w, r)
	if !ok {
		return
	}
	id, ok := suggestionID(w, r)
	if !ok {
		return
	}
	sourceIndex, ok := queryIndex(w, r, "sourceIndex")
	if !ok {
		return
	}
	citationIndex, ok := queryIndex(w, r, "citationIndex")
	if !ok {
		return
	}
	raw, err := s.fleet.libraryCall(r.Context(), "project", project, "session/suggestion_evidence", map[string]any{
		"id": id, "sourceIndex": sourceIndex, "citationIndex": citationIndex,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeRaw(w, raw)
}

// queryIndex validates a required non-negative integer query parameter.
func queryIndex(w http.ResponseWriter, r *http.Request, name string) (int, bool) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": name + " is required"})
		return 0, false
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": name + " must be a non-negative integer"})
		return 0, false
	}
	return n, true
}

// preferenceID validates a preference route's string id.
func preferenceID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "preference id is required"})
		return "", false
	}
	return id, true
}

func (s *Server) preferenceList(w http.ResponseWriter, r *http.Request) {
	project, ok := memoryProject(w, r)
	if !ok {
		return
	}
	raw, err := s.fleet.libraryCall(r.Context(), "project", project, "session/preferences_list", nil)
	if err != nil {
		// The typed refusal is read first: a code word that merely appears
		// in a message (an invalid_params sentence naming the code) must not
		// be taken for the missing-ledger refusal.
		var coded interface{ refusal() (string, string, bool) }
		if errors.As(err, &coded) {
			if code, message, ok := coded.refusal(); ok && code == "no_database" {
				writeJSON(w, http.StatusOK, map[string]string{"unavailable": message})
				return
			}
		}
		var rpc *rpcError
		if errors.As(err, &rpc) && strings.Contains(rpc.Message, "no_database") {
			writeJSON(w, http.StatusOK, map[string]string{"unavailable": rpc.Message})
			return
		}
		writeErr(w, err)
		return
	}
	writeRaw(w, raw)
}

func (s *Server) preferenceCreate(w http.ResponseWriter, r *http.Request) {
	project, ok := memoryProject(w, r)
	if !ok {
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.Text) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "text is required"})
		return
	}
	raw, err := s.fleet.libraryCall(r.Context(), "project", project, "session/preferences_create", map[string]any{"text": body.Text})
	if err != nil {
		writeErr(w, err)
		return
	}
	s.fleet.auditf(AuditEvent{Event: AuditPreferenceCreated, OwnerID: DefaultOwnerID})
	writeRaw(w, raw)
}

func (s *Server) preferenceEdit(w http.ResponseWriter, r *http.Request) {
	project, ok := memoryProject(w, r)
	if !ok {
		return
	}
	id, ok := preferenceID(w, r)
	if !ok {
		return
	}
	var body struct {
		Revision int64  `json:"revision"`
		Text     string `json:"text"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	raw, err := s.fleet.libraryCall(r.Context(), "project", project, "session/preferences_edit",
		map[string]any{"id": id, "revision": body.Revision, "text": body.Text})
	if err != nil {
		writeErr(w, err)
		return
	}
	s.fleet.auditf(AuditEvent{Event: AuditPreferenceEdited, OwnerID: DefaultOwnerID, Detail: id})
	writeRaw(w, raw)
}

func (s *Server) preferenceApprove(w http.ResponseWriter, r *http.Request) {
	project, ok := memoryProject(w, r)
	if !ok {
		return
	}
	id, ok := preferenceID(w, r)
	if !ok {
		return
	}
	var body struct {
		Revision int64  `json:"revision"`
		Text     string `json:"text"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	raw, err := s.fleet.libraryCall(r.Context(), "project", project, "session/preferences_approve",
		map[string]any{"id": id, "revision": body.Revision, "text": body.Text})
	if err != nil {
		writeErr(w, err)
		return
	}
	s.fleet.auditf(AuditEvent{Event: AuditPreferenceApproved, OwnerID: DefaultOwnerID, Detail: id})
	writeRaw(w, raw)
}

func (s *Server) preferenceDismiss(w http.ResponseWriter, r *http.Request) {
	s.preferenceDecision(w, r, "session/preferences_dismiss", AuditPreferenceDismissed)
}

func (s *Server) preferenceForget(w http.ResponseWriter, r *http.Request) {
	s.preferenceDecision(w, r, "session/preferences_forget", AuditPreferenceForgotten)
}

func (s *Server) preferenceDecision(w http.ResponseWriter, r *http.Request, method, event string) {
	project, ok := memoryProject(w, r)
	if !ok {
		return
	}
	id, ok := preferenceID(w, r)
	if !ok {
		return
	}
	var body struct {
		Revision int64 `json:"revision"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	raw, err := s.fleet.libraryCall(r.Context(), "project", project, method,
		map[string]any{"id": id, "revision": body.Revision})
	if err != nil {
		writeErr(w, err)
		return
	}
	s.fleet.auditf(AuditEvent{Event: event, OwnerID: DefaultOwnerID, Detail: id})
	writeRaw(w, raw)
}

func (s *Server) preferenceConvert(w http.ResponseWriter, r *http.Request) {
	project, ok := memoryProject(w, r)
	if !ok {
		return
	}
	var body struct {
		SuggestionID int64 `json:"suggestionId"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	raw, err := s.fleet.libraryCall(r.Context(), "project", project, "session/preferences_convert",
		map[string]any{"suggestionId": body.SuggestionID})
	if err != nil {
		writeErr(w, err)
		return
	}
	s.fleet.auditf(AuditEvent{Event: AuditPreferenceConverted, OwnerID: DefaultOwnerID, Detail: strconv.FormatInt(body.SuggestionID, 10)})
	writeRaw(w, raw)
}

// libraryRoutes registers the library's routes. The two kinds are written
// out one by one rather than built in a loop, so every pattern is a literal
// the audit walk can read beside the fragments table (see
// TestEveryRecordedRouteHasAFragment).
func (s *Server) libraryRoutes() {
	s.mux.HandleFunc("GET /api/library/skills", s.libraryList(skillsKind))
	s.mux.HandleFunc("POST /api/library/skills/preview", s.libraryStage(skillsKind))
	s.mux.HandleFunc("POST /api/library/skills/confirm", s.libraryConfirm(skillsKind))
	s.mux.HandleFunc("POST /api/library/skills/discard", s.libraryDiscard(skillsKind))
	s.mux.HandleFunc("DELETE /api/library/skills/{name}", s.libraryRemove(skillsKind))
	s.mux.HandleFunc("GET /api/library/skills/drafts", s.libraryDrafts)
	s.mux.HandleFunc("POST /api/library/skills/drafts/manual", s.libraryDraftManual)
	s.mux.HandleFunc("POST /api/library/skills/drafts/edit", s.libraryDraftEdit)
	s.mux.HandleFunc("POST /api/library/skills/drafts/apply", s.libraryDraftApply)
	s.mux.HandleFunc("POST /api/library/skills/drafts/dismiss", s.libraryDraftDismiss)
	s.mux.HandleFunc("POST /api/library/skills/drafts/revert", s.libraryDraftRevert)
	s.mux.HandleFunc("POST /api/library/skills/type", s.librarySkillType)
	s.mux.HandleFunc("POST /api/library/skills/type/undo", s.librarySkillUndoType)
	s.mux.HandleFunc("GET /api/library/plugins", s.libraryList(pluginsKind))
	s.mux.HandleFunc("POST /api/library/plugins/scan", s.libraryStage(pluginsKind))
	s.mux.HandleFunc("POST /api/library/plugins/confirm", s.libraryConfirm(pluginsKind))
	s.mux.HandleFunc("POST /api/library/plugins/discard", s.libraryDiscard(pluginsKind))
	s.mux.HandleFunc("DELETE /api/library/plugins/{name}", s.libraryRemove(pluginsKind))
	s.mux.HandleFunc("GET /api/library/memory", s.memoryList)
	s.mux.HandleFunc("GET /api/library/memory/suggestions", s.memorySuggestions)
	s.mux.HandleFunc("DELETE /api/library/memory/{id}", s.memoryDelete)
	s.mux.HandleFunc("POST /api/library/memory/{id}/promote", s.memoryPromote)
	s.mux.HandleFunc("POST /api/library/memory/{id}/confidence", s.memorySetConfidence)
	s.mux.HandleFunc("GET /api/library/preferences", s.preferenceList)
	s.mux.HandleFunc("POST /api/library/preferences", s.preferenceCreate)
	s.mux.HandleFunc("PATCH /api/library/preferences/{id}", s.preferenceEdit)
	s.mux.HandleFunc("POST /api/library/preferences/{id}/approve", s.preferenceApprove)
	s.mux.HandleFunc("POST /api/library/preferences/{id}/dismiss", s.preferenceDismiss)
	s.mux.HandleFunc("POST /api/library/preferences/{id}/forget", s.preferenceForget)
	s.mux.HandleFunc("POST /api/library/preferences/convert", s.preferenceConvert)
	s.mux.HandleFunc("GET /api/library/suggestions", s.suggestionList)
	s.mux.HandleFunc("PATCH /api/library/suggestions/{id}", s.suggestionEdit)
	s.mux.HandleFunc("POST /api/library/suggestions/{id}/approve", s.suggestionApprove)
	s.mux.HandleFunc("POST /api/library/suggestions/{id}/dismiss", s.suggestionDismiss)
	s.mux.HandleFunc("POST /api/library/suggestions/{id}/undo", s.suggestionUndo)
	s.mux.HandleFunc("GET /api/library/suggestions/{id}/evidence", s.suggestionEvidence)
}
