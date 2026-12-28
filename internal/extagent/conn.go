package extagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"marshal/internal/acpclient/rpc"
	"marshal/internal/acpwire"
	"marshal/internal/buildinfo"
)

// ErrSignIn is the engine's answer when the agent's user has to sign in to it
// first. The error's own words are the agent's (D8).
var ErrSignIn = errors.New("external agent: sign-in required")

// acpVersion is the ACP version Marshal speaks.
const acpVersion = 1

// callBound is how long a call that is not a turn may take. initialize,
// session/new, session/load and session/set_mode answer promptly or not at
// all; a prompt is as long as the turn it runs.
const callBound = 60 * time.Second

// The ACP methods the engine calls, and the two requests it answers.
const (
	methodInitialize        = "initialize"
	methodNewSession        = "session/new"
	methodLoadSession       = "session/load"
	methodDeleteSession     = "session/delete"
	methodCloseSession      = "session/close"
	methodSetMode           = "session/set_mode"
	methodSetConfigOption   = "session/set_config_option"
	methodPrompt            = "session/prompt"
	methodCancel            = "session/cancel"
	methodSessionUpdate     = "session/update"
	methodRequestPermission = "session/request_permission"
	methodElicitationCreate = "elicitation/create"
)

// connHandlers are what a connection hands what the agent starts. A nil Update
// drops the agent's updates, and a nil Request answers its requests with
// method not found.
type connHandlers struct {
	// Update receives each session/update for the session the connection is
	// on, on the connection's read goroutine. It must not block on the
	// connection.
	Update func(update map[string]any)
	// Request answers the agent's own requests: session/request_permission
	// and elicitation/create. It runs on its own goroutine.
	Request func(ctx context.Context, method string, params json.RawMessage) (any, error)
}

// conn is one agent's connection: the calls the engine makes on it, and what
// it does with what the agent sends.
type conn struct {
	title    string
	api      *rpc.Conn
	handlers connHandlers
	// serverName is what this engine calls Marshal's MCP server for this
	// agent: ThreadServer, or a name of its own for one that renames it.
	serverName string

	mu      sync.Mutex
	session string // the session the engine is on, "" until it has one
	loading bool   // session/load runs: its updates are the replay, and dropped

	// worker reports whether the sessions this connection opens are a factory
	// worker's (workerParams). It is set before the first session is opened and
	// never changed after.
	worker bool
}

// newConn starts reading t, which speaks the named agent's ACP, and answers
// what it sends through h.
func newConn(t rpc.Transport, title string, h connHandlers) *conn {
	c := &conn{title: title, handlers: h, serverName: ThreadServer}
	c.api = rpc.NewConn(t, rpc.Handlers{Notify: c.notify, Request: c.request})
	return c
}

// close ends the connection.
func (c *conn) close() error {
	return c.api.Close()
}

// initialize declares Marshal's one client capability and reads the agent's.
// An agent that speaks another ACP version cannot be driven, and says so.
func (c *conn) initialize(ctx context.Context) (initializeResult, error) {
	ctx, cancel := context.WithTimeout(ctx, callBound)
	defer cancel()

	// D8: form elicitation is the only client capability the engine
	// declares. No fs, no terminal, no auth.
	params := map[string]any{
		"protocolVersion": acpVersion,
		"clientInfo": map[string]any{
			"name":    "marshal",
			"version": buildinfo.Version(""),
		},
		"clientCapabilities": map[string]any{
			"elicitation": map[string]any{"form": map[string]any{}},
		},
	}

	var result initializeResult
	if err := c.api.Call(ctx, methodInitialize, params, &result); err != nil {
		return initializeResult{}, c.signIn(err)
	}
	if result.ProtocolVersion != acpVersion {
		return initializeResult{}, fmt.Errorf("%s speaks ACP version %d; Marshal speaks version 1", c.title, result.ProtocolVersion)
	}
	return result, nil
}

// newSession opens a session in cwd, which it sends absolute, and makes it the
// session this connection is on. limits, when not nil, narrows the session to
// Marshal's one MCP server and nothing of the agent's own.
func (c *conn) newSession(ctx context.Context, cwd string, limits *Limits, server *Server, kind string) (sessionResult, error) {
	dir, err := filepath.Abs(cwd)
	if err != nil {
		return sessionResult{}, err
	}

	ctx, cancel := context.WithTimeout(ctx, callBound)
	defer cancel()

	// mcpServers is always sent, empty: an agent must not reach a server
	// Marshal did not name.
	params := map[string]any{"cwd": dir, "mcpServers": []any{}}
	if limits != nil {
		if err := limits.sessionParams(kind, c.serverName, params); err != nil {
			return sessionResult{}, err
		}
	} else {
		if server != nil {
			server.serverParams(c.serverName, params)
		}
		if c.worker {
			workerParams(kind, params)
		}
	}

	var result sessionResult
	if err := c.api.Call(ctx, methodNewSession, params, &result); err != nil {
		return sessionResult{}, c.signIn(err)
	}
	c.setSession(result.SessionID)
	return result, nil
}

// loadSession reopens a session the agent already holds, in cwd. The updates
// it sends while it loads are the session's own history replayed, so they are
// discarded. limits, when not nil, narrows the session as newSession does: an
// adapter does not remember them from the session/new that made it.
func (c *conn) loadSession(ctx context.Context, id, cwd string, limits *Limits, server *Server, kind string) (sessionResult, error) {
	dir, err := filepath.Abs(cwd)
	if err != nil {
		return sessionResult{}, err
	}

	ctx, cancel := context.WithTimeout(ctx, callBound)
	defer cancel()

	params := map[string]any{"sessionId": id, "cwd": dir, "mcpServers": []any{}}
	if limits != nil {
		if err := limits.sessionParams(kind, c.serverName, params); err != nil {
			return sessionResult{}, err
		}
	} else {
		if server != nil {
			server.serverParams(c.serverName, params)
		}
		if c.worker {
			workerParams(kind, params)
		}
	}

	c.setLoading(true)
	defer c.setLoading(false)
	var result sessionResult
	if err := c.api.Call(ctx, methodLoadSession, params, &result); err != nil {
		return sessionResult{}, c.signIn(err)
	}
	if result.SessionID == "" {
		result.SessionID = id
	}
	c.setSession(id)
	return result, nil
}

// deleteSession ends a session the agent holds, and what it remembers of it.
// It is how a probe throws its session away.
func (c *conn) deleteSession(ctx context.Context, id string) error {
	return c.endSession(ctx, methodDeleteSession, id)
}

// closeSession releases a session's resources, when the agent offers that
// rather than session/delete.
func (c *conn) closeSession(ctx context.Context, id string) error {
	return c.endSession(ctx, methodCloseSession, id)
}

// endSession makes one of the agent's two end-of-session calls, bounded like
// any other call that is not a turn.
func (c *conn) endSession(ctx context.Context, method, id string) error {
	ctx, cancel := context.WithTimeout(ctx, callBound)
	defer cancel()

	return c.api.Call(ctx, method, map[string]any{"sessionId": id}, nil)
}

// setMode sets a session's mode the way the agent offers it: a config option
// when the set has one, and the session's own modes otherwise. A config option
// that answers without the mode as its current value did not change it.
func (c *conn) setMode(ctx context.Context, id string, set modeSet, mode string) error {
	ctx, cancel := context.WithTimeout(ctx, callBound)
	defer cancel()

	if set.ConfigID == "" {
		params := map[string]any{"sessionId": id, "modeId": mode}
		if err := c.api.Call(ctx, methodSetMode, params, nil); err != nil {
			return c.signIn(err)
		}
		return nil
	}

	params := map[string]any{"sessionId": id, "configId": set.ConfigID, "value": mode}
	var result struct {
		ConfigOptions []configOption `json:"configOptions"`
	}
	if err := c.api.Call(ctx, methodSetConfigOption, params, &result); err != nil {
		return c.signIn(err)
	}
	for _, option := range result.ConfigOptions {
		if option.ID != set.ConfigID {
			continue
		}
		if option.Current == mode {
			return nil
		}
		break
	}
	return fmt.Errorf("%s did not change to mode %q", c.title, mode)
}

// setConfigOption sets one config option of a session and answers the options
// the agent offers afterwards, which is what checks the next change against.
func (c *conn) setConfigOption(ctx context.Context, id, configID, value string) ([]configOption, error) {
	ctx, cancel := context.WithTimeout(ctx, callBound)
	defer cancel()

	params := map[string]any{"sessionId": id, "configId": configID, "value": value}
	var result struct {
		ConfigOptions []configOption `json:"configOptions"`
	}
	if err := c.api.Call(ctx, methodSetConfigOption, params, &result); err != nil {
		return nil, c.signIn(err)
	}
	return result.ConfigOptions, nil
}

// promptAnswer is what session/prompt answered: the stop reason, and the
// turn's token counts when the agent reported them.
type promptAnswer struct {
	StopReason string
	Usage      promptUsage
}

// prompt sends one text block to a session and answers the turn's stop reason
// and usage. It has only the bound its caller gives it: a turn is as long as
// it is.
func (c *conn) prompt(ctx context.Context, id, text string) (promptAnswer, error) {
	params := map[string]any{
		"sessionId": id,
		"prompt": []any{
			map[string]any{"type": "text", "text": text},
		},
	}

	var result struct {
		StopReason string          `json:"stopReason"`
		Usage      json.RawMessage `json:"usage"`
		Meta       json.RawMessage `json:"_meta"`
	}
	if err := c.api.Call(ctx, methodPrompt, params, &result); err != nil {
		return promptAnswer{}, c.signIn(err)
	}
	return promptAnswer{
		StopReason: result.StopReason,
		Usage:      decodePromptUsage(result.Usage, modelUsageOf(result.Meta)),
	}, nil
}

// cancel tells the agent a session's turn is no longer wanted.
func (c *conn) cancel(id string) {
	_ = c.api.Notify(methodCancel, map[string]any{"sessionId": id})
}

// notify handles one notification from the agent on the read goroutine: the
// current session's updates, and nothing else.
func (c *conn) notify(method string, params json.RawMessage) {
	if method != methodSessionUpdate {
		slog.Default().Debug("extagent: dropped a notification", "agent", c.title, "method", method)
		return
	}

	var update struct {
		SessionID string         `json:"sessionId"`
		Update    map[string]any `json:"update"`
	}
	if err := json.Unmarshal(params, &update); err != nil {
		slog.Default().Debug("extagent: dropped an update that does not decode", "agent", c.title, "error", err)
		return
	}

	if c.isLoading() {
		// A session/load's replay of what the session already holds.
		return
	}
	if current := c.currentSession(); update.SessionID != current {
		slog.Default().Debug("extagent: dropped an update for another session",
			"agent", c.title, "session", update.SessionID, "current", current)
		return
	}
	if c.handlers.Update != nil {
		c.handlers.Update(update.Update)
	}
}

// request answers an agent's own request. Only the two requests the engine can
// satisfy reach its handler; anything else is method not found.
func (c *conn) request(ctx context.Context, method string, params json.RawMessage) (any, error) {
	switch method {
	case methodRequestPermission, methodElicitationCreate:
		if c.handlers.Request != nil {
			return c.handlers.Request(ctx, method, params)
		}
	}
	return nil, rpc.Errorf(-32601, "method not found: %s", method)
}

// signIn is err as ErrSignIn when it is the agent's answer that its user has
// to sign in first: ACP's authRequired code, whether it arrives as an *rpc.Error
// or as an *acpwire.Error. Any other error is itself.
func (c *conn) signIn(err error) error {
	if err == nil {
		return nil
	}

	var coded *rpc.Error
	var wired *acpwire.Error
	switch {
	case errors.As(err, &coded) && coded.Code == authRequiredCode:
	case errors.As(err, &wired):
	default:
		return err
	}

	return &signInError{title: c.title, message: err.Error()}
}

// signInError is ErrSignIn in the agent's own words.
type signInError struct {
	title   string
	message string
}

// Error is the sentence the user reads: who needs the sign-in, what the agent
// said, and what to do. The agent's own sentence ends itself, so a period it
// already has is not doubled.
func (e *signInError) Error() string {
	return fmt.Sprintf("%s needs you to sign in: %s. Sign in with its own command, then try again.",
		e.title, strings.TrimSuffix(strings.TrimSpace(e.message), "."))
}

// Unwrap makes it ErrSignIn.
func (e *signInError) Unwrap() error { return ErrSignIn }

// setSession makes id the session this connection is on.
func (c *conn) setSession(id string) {
	c.mu.Lock()
	c.session = id
	c.mu.Unlock()
}

// currentSession is the session this connection is on.
func (c *conn) currentSession() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.session
}

// setLoading records whether a session/load is replaying its session.
func (c *conn) setLoading(loading bool) {
	c.mu.Lock()
	c.loading = loading
	c.mu.Unlock()
}

// isLoading reports whether a session/load is replaying its session.
func (c *conn) isLoading() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.loading
}
