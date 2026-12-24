// Package extagenttest is a scripted ACP agent: the other end of an
// extagent.Dial, which answers what the engine asks and does what a test tells
// it to during a turn.
package extagenttest

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"marshal/internal/acpclient/rpc"
	"marshal/internal/extagent"
)

// authRequiredCode is the JSON-RPC code ACP gives a call that needs sign-in.
const authRequiredCode = -32000

// The ACP methods the agent serves.
const (
	methodInitialize      = "initialize"
	methodNewSession      = "session/new"
	methodLoadSession     = "session/load"
	methodDeleteSession   = "session/delete"
	methodCloseSession    = "session/close"
	methodSetMode         = "session/set_mode"
	methodSetConfigOption = "session/set_config_option"
	methodPrompt          = "session/prompt"
	methodSessionUpdate   = "session/update"
	methodCancel          = "session/cancel"
)

// Option is one scripted config option the agent offers for a session: its
// model or effort.
type Option struct {
	ID       string
	Category string
	Name     string
	Current  string
	Values   []OptionValue
	// ModelValues replaces Values once the session's model is one of its keys,
	// so an agent can offer a different effort list per model.
	ModelValues map[string][]OptionValue
}

// OptionValue is one value of a scripted option.
type OptionValue struct {
	Value       string
	Name        string
	Description string
}

// Agent is a scripted ACP agent over an in-memory connection.
type Agent struct {
	Modes       []string
	ModeOption  bool // offers Modes as a config option instead
	Options     []Option
	LoadSession bool
	NeedsSignIn bool
	// Capabilities names the session capabilities the agent advertises in
	// initialize: delete, close and resume. One it does not name is offered
	// as method not found, as an agent that has not got it would.
	Capabilities map[string]bool
	// Version is what agentInfo reports; empty reports "1", unless
	// OmitVersion leaves it out.
	Version     string
	OmitVersion bool
	// OnSession, when set, runs when the engine opens or loads a session,
	// before the answer is returned. A test uses it to act as the agent
	// connecting to Marshal's tool server there.
	OnSession func(method string, params json.RawMessage) error
	// Turn runs one prompt; it sends updates and requests through the Turn.
	Turn func(t *Turn, text string) (stopReason string, err error)

	mu          sync.Mutex
	calls       []Call
	sessions    map[string]*session
	servers     []*server
	lastSession int
}

// Call is one method the engine called, with its params.
type Call struct {
	Method string
	Params json.RawMessage
}

// session is one conversation the agent holds. It survives the process that
// opened it when the agent can load sessions, as a real agent's does.
type session struct {
	id      string
	dir     string
	mode    string
	choices map[string]string
}

// Dial satisfies extagent.Dial.
func (a *Agent) Dial(ctx context.Context, spec extagent.Spec, dir string) (rpc.Transport, func() string, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}

	client, agentEnd := rpc.Pipe()
	s := &server{agent: a}
	s.conn = rpc.NewConn(rpc.NewStream(agentEnd, agentEnd, rpc.MaxFrameBytes), rpc.Handlers{
		Request: s.request,
		Notify:  s.notify,
	})

	a.mu.Lock()
	a.servers = append(a.servers, s)
	if a.sessions == nil {
		a.sessions = make(map[string]*session)
	}
	a.mu.Unlock()

	return client, func() string { return "" }, nil
}

// Calls lists the methods the engine called, in order, with their params.
func (a *Agent) Calls() []Call {
	a.mu.Lock()
	defer a.mu.Unlock()
	calls := make([]Call, len(a.calls))
	copy(calls, a.calls)
	return calls
}

// Kill ends the newest connection, as a dying process would.
func (a *Agent) Kill() {
	a.mu.Lock()
	var newest *server
	if n := len(a.servers); n > 0 {
		newest = a.servers[n-1]
	}
	if !a.LoadSession {
		// Nothing of a dead process is left to load.
		a.sessions = map[string]*session{}
	}
	a.mu.Unlock()

	if newest != nil {
		_ = newest.conn.Close()
	}
}

// record files one call the engine made.
func (a *Agent) record(method string, params json.RawMessage) {
	copied := make(json.RawMessage, len(params))
	copy(copied, params)

	a.mu.Lock()
	a.calls = append(a.calls, Call{Method: method, Params: copied})
	a.mu.Unlock()
}

// server is one connection's agent end: the methods it serves, and the turn
// running on it.
type server struct {
	agent *Agent
	conn  *rpc.Conn

	mu   sync.Mutex
	turn *Turn
}

// request answers one call the engine makes, recording it first.
func (s *server) request(ctx context.Context, method string, params json.RawMessage) (any, error) {
	s.agent.record(method, params)

	switch method {
	case methodInitialize:
		return s.initialize(), nil
	case methodNewSession:
		return s.newSession(params)
	case methodLoadSession:
		return s.loadSession(ctx, params)
	case methodDeleteSession:
		return s.deleteSession(params)
	case methodCloseSession:
		return s.closeSession(params)
	case methodSetMode:
		return s.setMode(params)
	case methodSetConfigOption:
		return s.setConfigOption(params)
	case methodPrompt:
		return s.prompt(ctx, params)
	}
	return nil, rpc.Errorf(-32601, "method not found: %s", method)
}

// notify handles one notification: a cancel ends the turn it names.
func (s *server) notify(method string, params json.RawMessage) {
	if method != methodCancel {
		return
	}
	var p struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return
	}

	s.mu.Lock()
	turn := s.turn
	s.mu.Unlock()
	if turn != nil && turn.sessionID == p.SessionID {
		turn.cancel()
	}
}

// initialize answers the handshake.
func (s *server) initialize() map[string]any {
	sessionCapabilities := map[string]any{}
	for _, name := range []string{"resume", "close", "delete"} {
		if s.agent.Capabilities[name] {
			sessionCapabilities[name] = map[string]any{}
		}
	}
	agentInfo := map[string]any{
		"name":  "extagenttest",
		"title": "Scripted Agent",
	}
	if !s.agent.OmitVersion {
		version := s.agent.Version
		if version == "" {
			version = "1"
		}
		agentInfo["version"] = version
	}
	return map[string]any{
		"protocolVersion": 1,
		"agentCapabilities": map[string]any{
			"loadSession":         s.agent.LoadSession,
			"sessionCapabilities": sessionCapabilities,
		},
		"agentInfo": agentInfo,
	}
}

// newSession opens a session in the requested directory.
func (s *server) newSession(params json.RawMessage) (any, error) {
	if s.agent.NeedsSignIn {
		return nil, rpc.Errorf(authRequiredCode, "Sign in to this agent first.")
	}

	var p struct {
		Cwd        string `json:"cwd"`
		McpServers []any  `json:"mcpServers"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, rpc.Errorf(-32602, "session/new: %v", err)
	}

	sess := s.agent.addSession(p.Cwd)
	answer := map[string]any{"sessionId": sess.id}
	s.configOptionsAnswer(sess, answer)
	if s.agent.OnSession != nil {
		if err := s.agent.OnSession(methodNewSession, params); err != nil {
			return nil, err
		}
	}
	return answer, nil
}

// configOptionsAnswer fills a session answer with the modes and options the
// agent offers: the mode option or the session's own modes, and the scripted
// options.
func (s *server) configOptionsAnswer(sess *session, answer map[string]any) {
	var options []any
	if len(s.agent.Modes) > 0 && s.agent.ModeOption {
		if option, ok := s.agent.modeOption(sess.mode); ok {
			options = append(options, option)
		}
	} else if len(s.agent.Modes) > 0 {
		modes := make([]any, 0, len(s.agent.Modes))
		for _, mode := range s.agent.Modes {
			modes = append(modes, map[string]any{"id": mode, "name": mode})
		}
		answer["modes"] = map[string]any{
			"currentModeId":  sess.mode,
			"availableModes": modes,
		}
	}
	for _, option := range s.agent.Options {
		options = append(options, s.optionAnswer(sess, option))
	}
	if len(options) > 0 {
		answer["configOptions"] = options
	}
}

// optionAnswer is one scripted option with the session's current value.
func (s *server) optionAnswer(sess *session, option Option) map[string]any {
	values := option.Values
	if model, ok := sess.choices["model"]; ok && option.ModelValues != nil {
		if other, ok := option.ModelValues[model]; ok {
			values = other
		}
	}
	current := sess.choices[option.ID]
	if current == "" {
		current = option.Current
	}
	wireValues := make([]any, 0, len(values))
	offered := false
	for _, value := range values {
		entry := map[string]any{"value": value.Value, "name": value.Name}
		if value.Description != "" {
			entry["description"] = value.Description
		}
		if value.Value == current {
			offered = true
		}
		wireValues = append(wireValues, entry)
	}
	if !offered && current != "" {
		// A current value the new model no longer offers falls back to the
		// first one, as an agent's own default would.
		if len(values) > 0 {
			current = values[0].Value
		} else {
			current = ""
		}
	}
	return map[string]any{
		"id":           option.ID,
		"name":         option.Name,
		"category":     option.Category,
		"type":         "select",
		"currentValue": current,
		"options":      wireValues,
	}
}

// loadSession replays a session the agent holds, as a real load does: its
// history arrives as updates before the answer.
func (s *server) loadSession(ctx context.Context, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, rpc.Errorf(-32602, "session/load: %v", err)
	}

	sess, ok := s.agent.session(p.SessionID)
	if !ok || !s.agent.LoadSession {
		return nil, rpc.Errorf(-32602, "no session %q to load", p.SessionID)
	}

	// The replay: what the session already holds.
	turn := newTurn(s.conn, sess.id, ctx)
	turn.Text("earlier in this conversation")
	answer := map[string]any{"sessionId": sess.id}
	s.configOptionsAnswer(sess, answer)
	if s.agent.OnSession != nil {
		if err := s.agent.OnSession(methodLoadSession, params); err != nil {
			return nil, err
		}
	}
	return answer, nil
}

// deleteSession ends a session the agent advertised it can delete.
func (s *server) deleteSession(params json.RawMessage) (any, error) {
	if !s.agent.Capabilities["delete"] {
		return nil, rpc.Errorf(-32601, "method not found: %s", methodDeleteSession)
	}
	var p struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, rpc.Errorf(-32602, "session/delete: %v", err)
	}
	if !s.agent.removeSession(p.SessionID) {
		return nil, rpc.Errorf(-32602, "no session %q", p.SessionID)
	}
	return map[string]any{}, nil
}

// closeSession releases a session the agent advertised it can close.
func (s *server) closeSession(params json.RawMessage) (any, error) {
	if !s.agent.Capabilities["close"] {
		return nil, rpc.Errorf(-32601, "method not found: %s", methodCloseSession)
	}
	var p struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, rpc.Errorf(-32602, "session/close: %v", err)
	}
	if !s.agent.removeSession(p.SessionID) {
		return nil, rpc.Errorf(-32602, "no session %q", p.SessionID)
	}
	return map[string]any{}, nil
}

// setMode changes a session's own mode.
func (s *server) setMode(params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		ModeID    string `json:"modeId"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, rpc.Errorf(-32602, "session/set_mode: %v", err)
	}
	if !s.agent.setMode(p.SessionID, p.ModeID) {
		return nil, rpc.Errorf(-32602, "no session %q", p.SessionID)
	}
	return map[string]any{}, nil
}

// setConfigOption changes a session's mode the other way: as a select. A value
// the agent does not offer leaves the current one, as OpenCode's does.
func (s *server) setConfigOption(params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		ConfigID  string `json:"configId"`
		Value     string `json:"value"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, rpc.Errorf(-32602, "session/set_config_option: %v", err)
	}

	sess, ok := s.agent.session(p.SessionID)
	if !ok {
		return nil, rpc.Errorf(-32602, "no session %q", p.SessionID)
	}
	if p.ConfigID == "mode" {
		for _, mode := range s.agent.Modes {
			if mode == p.Value {
				s.agent.setMode(p.SessionID, p.Value)
				sess, _ = s.agent.session(p.SessionID)
				break
			}
		}
		option, ok := s.agent.modeOption(sess.mode)
		if !ok {
			return map[string]any{}, nil
		}
		return map[string]any{"configOptions": []any{option}}, nil
	}
	for _, option := range s.agent.Options {
		if option.ID != p.ConfigID {
			continue
		}
		// A value the option does not offer leaves the current one, as
		// OpenCode's does.
		for _, value := range s.optionValues(sess, option) {
			if value.Value == p.Value {
				s.agent.setChoice(p.SessionID, option.ID, p.Value)
				sess, _ = s.agent.session(p.SessionID)
				break
			}
		}
		answer := map[string]any{}
		s.configOptionsAnswer(sess, answer)
		return answer, nil
	}
	option, ok := s.agent.modeOption(sess.mode)
	if !ok {
		return map[string]any{}, nil
	}
	return map[string]any{"configOptions": []any{option}}, nil
}

// optionValues are the values option offers for the session's current model.
func (s *server) optionValues(sess *session, option Option) []OptionValue {
	if model, ok := sess.choices["model"]; ok && option.ModelValues != nil {
		if other, ok := option.ModelValues[model]; ok {
			return other
		}
	}
	return option.Values
}

// setChoice records an option's value on a session, answering whether the
// session exists.
func (a *Agent) setChoice(id, optionID, value string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	sess, ok := a.sessions[id]
	if !ok {
		return false
	}
	if sess.choices == nil {
		sess.choices = map[string]string{}
	}
	sess.choices[optionID] = value
	return true
}

// prompt runs one turn: the test's Turn, or a plain end_turn after "ok".
func (s *server) prompt(ctx context.Context, params json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
		Prompt    []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"prompt"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, rpc.Errorf(-32602, "session/prompt: %v", err)
	}
	if _, ok := s.agent.session(p.SessionID); !ok {
		return nil, rpc.Errorf(-32602, "no session %q", p.SessionID)
	}

	var texts []string
	for _, block := range p.Prompt {
		if block.Type == "text" {
			texts = append(texts, block.Text)
		}
	}
	text := strings.Join(texts, "\n\n")

	turn := newTurn(s.conn, p.SessionID, ctx)
	s.setTurn(turn)
	defer s.setTurn(nil)

	// A turn the connection loses is cancelled too, so a test's Turn waiting
	// on Cancelled is not left behind by a Kill. The watcher ends with the
	// turn.
	watched := make(chan struct{})
	defer close(watched)
	go func() {
		select {
		case <-ctx.Done():
			turn.cancel()
		case <-turn.cancelled:
		case <-watched:
		}
	}()

	stopReason := "end_turn"
	if s.agent.Turn != nil {
		reason, err := s.agent.Turn(turn, text)
		if err != nil {
			return nil, err
		}
		if reason != "" {
			stopReason = reason
		}
	} else {
		turn.Text("ok")
	}
	answer := map[string]any{"stopReason": stopReason}
	if turn.usage != nil {
		answer["usage"] = turn.usage
	}
	if len(turn.modelUsage) > 0 {
		answer["_meta"] = map[string]any{
			"quota": map[string]any{"model_usage": turn.modelUsage},
		}
	}
	return answer, nil
}

// setTurn records the turn running on this connection.
func (s *server) setTurn(turn *Turn) {
	s.mu.Lock()
	s.turn = turn
	s.mu.Unlock()
}

// addSession opens a new session in dir.
func (a *Agent) addSession(dir string) *session {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.lastSession++
	sess := &session{id: fmt.Sprintf("s%d", a.lastSession), dir: dir, choices: map[string]string{}}
	if len(a.Modes) > 0 {
		sess.mode = a.Modes[0]
	}
	for _, option := range a.Options {
		current := option.Current
		if current == "" && len(option.Values) > 0 {
			current = option.Values[0].Value
		}
		if current != "" {
			sess.choices[option.ID] = current
		}
	}
	if a.sessions == nil {
		a.sessions = make(map[string]*session)
	}
	a.sessions[sess.id] = sess
	return sess
}

// session answers a session the agent holds.
func (a *Agent) session(id string) (*session, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	sess, ok := a.sessions[id]
	return sess, ok
}

// removeSession forgets a session the agent holds, answering whether it had
// it.
func (a *Agent) removeSession(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.sessions[id]; !ok {
		return false
	}
	delete(a.sessions, id)
	return true
}

// setMode changes a session's mode, answering whether it holds the session.
func (a *Agent) setMode(id, mode string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	sess, ok := a.sessions[id]
	if !ok {
		return false
	}
	sess.mode = mode
	return true
}

// modeOption is the "mode" select as a config option, with current as its
// current value.
func (a *Agent) modeOption(current string) (map[string]any, bool) {
	if len(a.Modes) == 0 {
		return nil, false
	}
	options := make([]any, 0, len(a.Modes))
	for _, mode := range a.Modes {
		options = append(options, map[string]any{"value": mode, "name": mode})
	}
	return map[string]any{
		"id":           "mode",
		"name":         "Mode",
		"category":     "mode",
		"type":         "select",
		"currentValue": current,
		"options":      options,
	}, true
}

// Turn is one running prompt: the updates and requests a test's Turn makes.
type Turn struct {
	conn       *rpc.Conn
	sessionID  string
	ctx        context.Context
	cancelled  chan struct{}
	once       sync.Once
	usage      map[string]any
	modelUsage []map[string]any
}

// SetUsage sets the usage object the turn's answer carries, as the agent
// reports it: inputTokens, outputTokens, cachedReadTokens and cachedWriteTokens.
func (t *Turn) SetUsage(usage map[string]any) {
	t.usage = usage
}

// SetModelUsage sets the _meta.quota.model_usage rows the turn's answer
// carries, each {"model": ..., "token_count": {...}}.
func (t *Turn) SetModelUsage(rows ...map[string]any) {
	t.modelUsage = append(t.modelUsage, rows...)
}

// newTurn is the turn one prompt runs on conn.
func newTurn(conn *rpc.Conn, sessionID string, ctx context.Context) *Turn {
	if ctx == nil {
		ctx = context.Background()
	}
	return &Turn{conn: conn, sessionID: sessionID, ctx: ctx, cancelled: make(chan struct{})}
}

// Text sends an agent message chunk.
func (t *Turn) Text(s string) {
	t.Update(map[string]any{
		"sessionUpdate": "agent_message_chunk",
		"content":       map[string]any{"type": "text", "text": s},
	})
}

// ToolCall sends a tool_call update: name is the tool's own name, put where
// Claude's adapter puts it in _meta; an empty name leaves _meta out.
func (t *Turn) ToolCall(id, name, kind, title string) {
	v := map[string]any{
		"sessionUpdate": "tool_call",
		"toolCallId":    id,
		"kind":          kind,
		"title":         title,
	}
	if name != "" {
		v["_meta"] = map[string]any{"claudeCode": map[string]any{"toolName": name}}
	}
	t.Update(v)
}

// ToolCallUpdate sends a status update for a tool call.
func (t *Turn) ToolCallUpdate(id, status string) {
	t.Update(map[string]any{
		"sessionUpdate": "tool_call_update",
		"toolCallId":    id,
		"status":        status,
	})
}

// Thought sends an agent thought chunk.
func (t *Turn) Thought(s string) {
	t.Update(map[string]any{
		"sessionUpdate": "agent_thought_chunk",
		"content":       map[string]any{"type": "text", "text": s},
	})
}

// Update sends one session/update with v as its body.
func (t *Turn) Update(v map[string]any) {
	_ = t.conn.Notify(methodSessionUpdate, map[string]any{
		"sessionId": t.sessionID,
		"update":    v,
	})
}

// Ask sends one request to the engine and answers its result.
func (t *Turn) Ask(method string, params map[string]any) (json.RawMessage, error) {
	var raw json.RawMessage
	if err := t.conn.Call(t.ctx, method, params, &raw); err != nil {
		return nil, err
	}
	return raw, nil
}

// Cancelled is closed when the engine cancels this turn, or loses it.
func (t *Turn) Cancelled() <-chan struct{} {
	return t.cancelled
}

// cancel ends the turn once.
func (t *Turn) cancel() {
	t.once.Do(func() { close(t.cancelled) })
}
