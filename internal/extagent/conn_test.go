package extagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/internal/acpclient/rpc"
	"marshal/internal/acpwire"
)

// scriptedTitle is the agent's name in what the connection says to the user.
const scriptedTitle = "Scripted Agent"

// scriptedCall is one call the connection under test made: its method, and its
// params as they arrived.
type scriptedCall struct {
	method string
	params json.RawMessage
}

// scripted is the agent's end of a pipe the connection under test is on: it
// answers the calls the conn makes with answer, records them, and sends the
// frames a test asks for.
//
// This small agent is written here rather than taken from
// internal/extagent/extagenttest because that package imports this one: a test
// in package extagent that imported it would be an import cycle, which Go
// forbids. The scripted agent proper serves the tests of packages that may
// import it.
type scripted struct {
	conn   *conn
	agent  *rpc.Conn
	answer func(s *scripted, method string, params json.RawMessage) (any, error)

	mu    sync.Mutex
	calls []scriptedCall
}

// startScripted starts the connection under test on a pipe, and the agent at
// its other end, which hands each call to answer. h is the connection's own
// handlers.
func startScripted(t *testing.T, h connHandlers, answer func(s *scripted, method string, params json.RawMessage) (any, error)) *scripted {
	t.Helper()

	clientEnd, agentEnd := rpc.Pipe()
	s := &scripted{answer: answer}
	s.agent = rpc.NewConn(rpc.NewStream(agentEnd, agentEnd, rpc.MaxFrameBytes), rpc.Handlers{
		Request: func(ctx context.Context, method string, params json.RawMessage) (any, error) {
			s.record(method, params)
			return s.answer(s, method, params)
		},
	})
	s.conn = newConn(clientEnd, scriptedTitle, h)
	t.Cleanup(func() {
		_ = s.conn.close()
		_ = s.agent.Close()
	})
	return s
}

// record files one call, copying its params out of the frame's buffer.
func (s *scripted) record(method string, params json.RawMessage) {
	copied := make(json.RawMessage, len(params))
	copy(copied, params)

	s.mu.Lock()
	s.calls = append(s.calls, scriptedCall{method: method, params: copied})
	s.mu.Unlock()
}

// methods lists the methods the connection called, in order.
func (s *scripted) methods() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	methods := make([]string, 0, len(s.calls))
	for _, call := range s.calls {
		methods = append(methods, call.method)
	}
	return methods
}

// params answers the newest call of method, failing when it never came.
func (s *scripted) params(t *testing.T, method string) json.RawMessage {
	t.Helper()

	s.mu.Lock()
	for i := len(s.calls) - 1; i >= 0; i-- {
		if s.calls[i].method == method {
			params := s.calls[i].params
			s.mu.Unlock()
			return params
		}
	}
	s.mu.Unlock()

	t.Fatalf("the connection never called %s; it called %v", method, s.methods())
	return nil
}

// notification sends one notification to the connection.
func (s *scripted) notification(method string, params any) {
	_ = s.agent.Notify(method, params)
}

// update sends one session/update for sessionID.
func (s *scripted) update(sessionID string, update map[string]any) {
	s.notification(methodSessionUpdate, map[string]any{
		"sessionId": sessionID,
		"update":    update,
	})
}

// text is one agent message chunk's update.
func text(s string) map[string]any {
	return map[string]any{
		"sessionUpdate": "agent_message_chunk",
		"content":       map[string]any{"type": "text", "text": s},
	}
}

// compactJSON is raw's compact form, so two encodings of one value compare.
func compactJSON(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		t.Fatalf("compact %q: %v", raw, err)
	}
	return buf.String()
}

// sessionFrom decodes one session/new answer, as the engine reads it.
func sessionFrom(t *testing.T, body string) sessionResult {
	t.Helper()
	var result sessionResult
	if err := json.Unmarshal([]byte(body), &result); err != nil {
		t.Fatalf("decode session result %q: %v", body, err)
	}
	return result
}

// modeIDs lists a set's modes by id, for comparison.
func modeIDs(set modeSet) []string {
	ids := make([]string, 0, len(set.Modes))
	for _, mode := range set.Modes {
		ids = append(ids, mode.ID)
	}
	return ids
}

// TestInitializeDeclaresOnlyFormElicitation checks the handshake's client
// capabilities: form elicitation, and nothing else (D8).
func TestInitializeDeclaresOnlyFormElicitation(t *testing.T) {
	s := startScripted(t, connHandlers{}, func(s *scripted, method string, params json.RawMessage) (any, error) {
		if method != methodInitialize {
			return nil, rpc.Errorf(-32601, "method not found: %s", method)
		}
		return map[string]any{
			"protocolVersion":   1,
			"agentCapabilities": map[string]any{"loadSession": true},
			"agentInfo":         map[string]any{"name": "scripted", "version": "0"},
		}, nil
	})

	result, err := s.conn.initialize(context.Background())
	if err != nil {
		t.Fatalf("initialize: %v", err)
	}
	if result.ProtocolVersion != 1 {
		t.Errorf("initialize answered version %d, want 1", result.ProtocolVersion)
	}
	if !result.AgentCapabilities.LoadSession {
		t.Errorf("initialize did not read the agent's loadSession")
	}

	var params struct {
		ProtocolVersion int `json:"protocolVersion"`
		ClientInfo      struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"clientInfo"`
		ClientCapabilities map[string]json.RawMessage `json:"clientCapabilities"`
	}
	if err := json.Unmarshal(s.params(t, methodInitialize), &params); err != nil {
		t.Fatalf("decode initialize params: %v", err)
	}
	if params.ProtocolVersion != 1 {
		t.Errorf("initialize sent protocolVersion %d, want 1", params.ProtocolVersion)
	}
	if params.ClientInfo.Name != "marshal" {
		t.Errorf("initialize sent clientInfo.name %q, want %q", params.ClientInfo.Name, "marshal")
	}
	if params.ClientInfo.Version == "" {
		t.Error("initialize sent no clientInfo.version")
	}
	if len(params.ClientCapabilities) != 1 {
		t.Fatalf("initialize sent clientCapabilities %v, want elicitation only", params.ClientCapabilities)
	}
	for _, absent := range []string{"fs", "terminal", "auth"} {
		if _, ok := params.ClientCapabilities[absent]; ok {
			t.Errorf("initialize declared %q, which the engine does not support (D8)", absent)
		}
	}
	elicitation, ok := params.ClientCapabilities["elicitation"]
	if !ok {
		t.Fatalf("initialize sent clientCapabilities %v, want elicitation", params.ClientCapabilities)
	}
	if got := compactJSON(t, elicitation); got != `{"form":{}}` {
		t.Errorf("initialize sent elicitation %s, want {\"form\":{}}", got)
	}
}

// TestAnotherProtocolVersionIsRefused checks that an agent speaking another ACP
// version is refused in a sentence that names both versions.
func TestAnotherProtocolVersionIsRefused(t *testing.T) {
	s := startScripted(t, connHandlers{}, func(s *scripted, method string, params json.RawMessage) (any, error) {
		return map[string]any{"protocolVersion": 2}, nil
	})

	_, err := s.conn.initialize(context.Background())
	if err == nil {
		t.Fatal("initialize accepted an agent that speaks ACP version 2")
	}
	const want = "Scripted Agent speaks ACP version 2; Marshal speaks version 1"
	if err.Error() != want {
		t.Fatalf("initialize error = %q, want %q", err.Error(), want)
	}
}

// TestNewSessionSendsAnEmptyServerList checks that session/new names the
// absolute directory and sends an empty mcpServers array, not none.
func TestNewSessionSendsAnEmptyServerList(t *testing.T) {
	dir := t.TempDir()

	s := startScripted(t, connHandlers{}, func(s *scripted, method string, params json.RawMessage) (any, error) {
		return map[string]any{"sessionId": "s1"}, nil
	})

	result, err := s.conn.newSession(context.Background(), dir, nil, nil, "")
	if err != nil {
		t.Fatalf("session/new: %v", err)
	}
	if result.SessionID != "s1" {
		t.Errorf("session/new answered session %q, want s1", result.SessionID)
	}
	if got := s.conn.currentSession(); got != "s1" {
		t.Errorf("the connection is on session %q, want s1", got)
	}

	var params struct {
		Cwd        string          `json:"cwd"`
		McpServers json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(s.params(t, methodNewSession), &params); err != nil {
		t.Fatalf("decode session/new params: %v", err)
	}
	if params.Cwd != dir {
		t.Errorf("session/new sent cwd %q, want %q", params.Cwd, dir)
	}
	if !filepath.IsAbs(params.Cwd) {
		t.Errorf("session/new sent the relative cwd %q", params.Cwd)
	}
	if got := compactJSON(t, params.McpServers); got != "[]" {
		t.Errorf("session/new sent mcpServers %q, want []", got)
	}
}

// TestModesComeFromAConfigOption checks an agent that offers its mode as a
// select: the set is the option's, and setting it is session/set_config_option.
func TestModesComeFromAConfigOption(t *testing.T) {
	s := startScripted(t, connHandlers{}, func(s *scripted, method string, params json.RawMessage) (any, error) {
		switch method {
		case methodNewSession:
			return map[string]any{
				"sessionId": "s1",
				"configOptions": []any{map[string]any{
					"id":           "mode",
					"name":         "Mode",
					"category":     "mode",
					"type":         "select",
					"currentValue": "build",
					"options": []any{
						map[string]any{"value": "build", "name": "Build"},
						map[string]any{"value": "plan", "name": "Plan"},
					},
				}},
			}, nil
		case methodSetConfigOption:
			var p struct {
				SessionID string `json:"sessionId"`
				ConfigID  string `json:"configId"`
				Value     string `json:"value"`
			}
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, rpc.Errorf(-32602, "set_config_option: %v", err)
			}
			return map[string]any{"configOptions": []any{map[string]any{
				"id":           p.ConfigID,
				"category":     "mode",
				"type":         "select",
				"currentValue": p.Value,
				"options":      []any{map[string]any{"value": p.Value, "name": p.Value}},
			}}}, nil
		}
		return nil, rpc.Errorf(-32601, "method not found: %s", method)
	})

	result, err := s.conn.newSession(context.Background(), t.TempDir(), nil, nil, "")
	if err != nil {
		t.Fatalf("session/new: %v", err)
	}

	set := modesOf(result)
	if set.ConfigID != "mode" {
		t.Errorf("the mode set is config option %q, want mode", set.ConfigID)
	}
	if set.Current != "build" {
		t.Errorf("the current mode is %q, want build", set.Current)
	}
	if got := strings.Join(modeIDs(set), ","); got != "build,plan" {
		t.Errorf("the modes are %q, want build,plan", got)
	}

	if err := s.conn.setMode(context.Background(), result.SessionID, set, "plan"); err != nil {
		t.Fatalf("setMode: %v", err)
	}
	if methods := s.methods(); !contains(methods, methodSetConfigOption) {
		t.Fatalf("setMode called %v, want session/set_config_option", methods)
	}
	if methods := s.methods(); contains(methods, methodSetMode) {
		t.Errorf("setMode called %v, want no session/set_mode for a config option", methods)
	}

	var params struct {
		SessionID string `json:"sessionId"`
		ConfigID  string `json:"configId"`
		Value     string `json:"value"`
	}
	if err := json.Unmarshal(s.params(t, methodSetConfigOption), &params); err != nil {
		t.Fatalf("decode session/set_config_option params: %v", err)
	}
	if params.SessionID != "s1" || params.ConfigID != "mode" || params.Value != "plan" {
		t.Errorf("set_config_option sent %+v, want session s1, config mode, value plan", params)
	}
}

// TestModesComeFromModes checks an agent that offers its modes itself: the set
// is its modes, and setting one is session/set_mode.
func TestModesComeFromModes(t *testing.T) {
	s := startScripted(t, connHandlers{}, func(s *scripted, method string, params json.RawMessage) (any, error) {
		switch method {
		case methodNewSession:
			return map[string]any{
				"sessionId": "s1",
				"modes": map[string]any{
					"currentModeId": "default",
					"availableModes": []any{
						map[string]any{"id": "default", "name": "Default"},
						map[string]any{"id": "autoEdit", "name": "Auto Edit"},
						map[string]any{"id": "plan", "name": "Plan"},
					},
				},
			}, nil
		}
		return map[string]any{}, nil
	})

	result, err := s.conn.newSession(context.Background(), t.TempDir(), nil, nil, "")
	if err != nil {
		t.Fatalf("session/new: %v", err)
	}

	set := modesOf(result)
	if set.ConfigID != "" {
		t.Errorf("the mode set is config option %q, want the session's own modes", set.ConfigID)
	}
	if set.Current != "default" {
		t.Errorf("the current mode is %q, want default", set.Current)
	}
	if got := strings.Join(modeIDs(set), ","); got != "default,autoEdit,plan" {
		t.Errorf("the modes are %q, want default,autoEdit,plan", got)
	}

	if err := s.conn.setMode(context.Background(), result.SessionID, set, "autoEdit"); err != nil {
		t.Fatalf("setMode: %v", err)
	}
	if methods := s.methods(); !contains(methods, methodSetMode) {
		t.Fatalf("setMode called %v, want session/set_mode", methods)
	}

	var params struct {
		SessionID string `json:"sessionId"`
		ModeID    string `json:"modeId"`
	}
	if err := json.Unmarshal(s.params(t, methodSetMode), &params); err != nil {
		t.Fatalf("decode session/set_mode params: %v", err)
	}
	if params.SessionID != "s1" || params.ModeID != "autoEdit" {
		t.Errorf("set_mode sent %+v, want session s1, mode autoEdit", params)
	}
}

// TestAModeOptionIsFoundByItsIDBeforeItsCategory checks that an option named
// "mode" is the mode set even when another option carries the category.
func TestAModeOptionIsFoundByItsIDBeforeItsCategory(t *testing.T) {
	result := sessionFrom(t, `{
		"sessionId": "s1",
		"configOptions": [
			{"id": "thinking", "category": "mode", "currentValue": "deep",
			 "options": [{"value": "deep", "name": "Deep"}]},
			{"id": "mode", "category": "model", "currentValue": "build",
			 "options": [{"value": "build", "name": "Build"}, {"value": "plan", "name": "Plan"}]}
		]
	}`)

	set := modesOf(result)
	if set.ConfigID != "mode" {
		t.Errorf("the mode set is config option %q, want the one named mode", set.ConfigID)
	}
	if set.Current != "build" {
		t.Errorf("the current mode is %q, want build", set.Current)
	}
	if got := strings.Join(modeIDs(set), ","); got != "build,plan" {
		t.Errorf("the modes are %q, want build,plan", got)
	}
}

// TestTwoOptionsOfCategoryModeAreNotGuessedBetween checks that two options of
// category "mode" and no option named "mode" are not guessed between: the
// agent has no mode set the engine can name.
func TestTwoOptionsOfCategoryModeAreNotGuessedBetween(t *testing.T) {
	result := sessionFrom(t, `{
		"sessionId": "s1",
		"configOptions": [
			{"id": "style", "category": "mode", "currentValue": "terse",
			 "options": [{"value": "terse", "name": "Terse"}]},
			{"id": "planning", "category": "mode", "currentValue": "loose",
			 "options": [{"value": "loose", "name": "Loose"}]}
		]
	}`)

	set := modesOf(result)
	if set.ConfigID != "" || set.Current != "" || len(set.Modes) != 0 {
		t.Fatalf("modesOf answered %+v, want an empty set rather than a guess", set)
	}
}

// TestAConfigOptionThatDidNotChangeFailed checks that an answer whose option
// still holds another value is a failed set.
func TestAConfigOptionThatDidNotChangeFailed(t *testing.T) {
	s := startScripted(t, connHandlers{}, func(s *scripted, method string, params json.RawMessage) (any, error) {
		switch method {
		case methodNewSession:
			return map[string]any{
				"sessionId": "s1",
				"configOptions": []any{map[string]any{
					"id":           "mode",
					"category":     "mode",
					"type":         "select",
					"currentValue": "build",
					"options": []any{
						map[string]any{"value": "build", "name": "Build"},
						map[string]any{"value": "plan", "name": "Plan"},
					},
				}},
			}, nil
		case methodSetConfigOption:
			// The agent answers, and keeps its own mode.
			return map[string]any{"configOptions": []any{map[string]any{
				"id":           "mode",
				"category":     "mode",
				"type":         "select",
				"currentValue": "build",
				"options": []any{
					map[string]any{"value": "build", "name": "Build"},
					map[string]any{"value": "plan", "name": "Plan"},
				},
			}}}, nil
		}
		return nil, rpc.Errorf(-32601, "method not found: %s", method)
	})

	result, err := s.conn.newSession(context.Background(), t.TempDir(), nil, nil, "")
	if err != nil {
		t.Fatalf("session/new: %v", err)
	}

	err = s.conn.setMode(context.Background(), result.SessionID, modesOf(result), "plan")
	if err == nil {
		t.Fatal("setMode accepted an option that still answered build")
	}
	if want := `Scripted Agent did not change to mode "plan"`; err.Error() != want {
		t.Fatalf("setMode error = %q, want %q", err.Error(), want)
	}
}

// TestLoadDiscardsTheReplay checks that session/load's replayed updates are not
// delivered, and that the session's live updates are.
func TestLoadDiscardsTheReplay(t *testing.T) {
	delivered := make(chan map[string]any, 8)

	s := startScripted(t, connHandlers{
		Update: func(update map[string]any) {
			delivered <- update
		},
	}, func(s *scripted, method string, params json.RawMessage) (any, error) {
		switch method {
		case methodNewSession:
			return map[string]any{"sessionId": "s1"}, nil
		case methodLoadSession:
			// The replay, sent before the answer.
			s.update("s1", text("replayed"))
			return map[string]any{}, nil
		}
		return nil, rpc.Errorf(-32601, "method not found: %s", method)
	})

	ctx := context.Background()
	result, err := s.conn.newSession(ctx, t.TempDir(), nil, nil, "")
	if err != nil {
		t.Fatalf("session/new: %v", err)
	}
	if _, err := s.conn.loadSession(ctx, result.SessionID, t.TempDir(), nil, nil, ""); err != nil {
		t.Fatalf("session/load: %v", err)
	}

	// Notifications are handled in arrival order, and the replay came before
	// the answer, so by now it has been dropped.
	select {
	case update := <-delivered:
		t.Fatalf("session/load delivered the replayed update %v", update)
	default:
	}

	s.update("s1", text("live"))
	select {
	case update := <-delivered:
		content, _ := update["content"].(map[string]any)
		if got, _ := content["text"].(string); got != "live" {
			t.Fatalf("the delivered update is %v, want the live text", update)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the live update never arrived after the load")
	}
}

// TestSignInIsItsOwnError checks that ACP's authRequired answer, in either of
// the two shapes it reaches a caller in, is ErrSignIn in the agent's words.
func TestSignInIsItsOwnError(t *testing.T) {
	cases := []struct {
		name  string
		reply error
	}{
		{
			name:  "rpc error",
			reply: rpc.Errorf(authRequiredCode, "Sign in to this agent first."),
		},
		{
			name:  "acpwire error",
			reply: &acpwire.Error{Code: acpwire.CodeAuthRequired, Message: "Sign in to this agent first."},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := startScripted(t, connHandlers{}, func(s *scripted, method string, params json.RawMessage) (any, error) {
				return nil, tc.reply
			})

			_, err := s.conn.newSession(context.Background(), t.TempDir(), nil, nil, "")
			if err == nil {
				t.Fatal("session/new succeeded against an agent that needs a sign-in")
			}
			if !errors.Is(err, ErrSignIn) {
				t.Fatalf("session/new error = %v, want ErrSignIn", err)
			}
			const want = "Scripted Agent needs you to sign in: Sign in to this agent first. Sign in with its own command, then try again."
			if err.Error() != want {
				t.Fatalf("session/new error = %q, want %q", err.Error(), want)
			}
		})
	}
}

// TestAnUnknownRequestIsMethodNotFound checks that an agent's request other
// than the two the engine answers is refused as method not found.
func TestAnUnknownRequestIsMethodNotFound(t *testing.T) {
	s := startScripted(t, connHandlers{}, func(s *scripted, method string, params json.RawMessage) (any, error) {
		return map[string]any{}, nil
	})

	err := s.agent.Call(context.Background(), "fs/read_text_file", map[string]any{"path": "/tmp/x"}, nil)
	if err == nil {
		t.Fatal("the request fs/read_text_file was answered")
	}
	var coded *rpc.Error
	if !errors.As(err, &coded) {
		t.Fatalf("the answer = %T %v, want *rpc.Error", err, err)
	}
	if coded.Code != -32601 {
		t.Fatalf("the answer's code = %d, want -32601", coded.Code)
	}
	if coded.Message != "method not found: fs/read_text_file" {
		t.Fatalf("the answer's message = %q, want %q", coded.Message, "method not found: fs/read_text_file")
	}
}

// TestAnUpdateForAnotherSessionIsDropped checks that only the session the
// connection is on has its updates delivered, in arrival order.
func TestAnUpdateForAnotherSessionIsDropped(t *testing.T) {
	delivered := make(chan map[string]any, 8)

	s := startScripted(t, connHandlers{
		Update: func(update map[string]any) {
			delivered <- update
		},
	}, func(s *scripted, method string, params json.RawMessage) (any, error) {
		return map[string]any{"sessionId": "s1"}, nil
	})

	if _, err := s.conn.newSession(context.Background(), t.TempDir(), nil, nil, ""); err != nil {
		t.Fatalf("session/new: %v", err)
	}

	s.update("s2", text("another conversation"))
	s.update("s1", text("this conversation"))

	select {
	case update := <-delivered:
		content, _ := update["content"].(map[string]any)
		if got, _ := content["text"].(string); got != "this conversation" {
			t.Fatalf("the delivered update is %v, want this session's", update)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no update was delivered")
	}

	// Both arrived in order, so the other session's was dropped before this
	// one was delivered.
	select {
	case update := <-delivered:
		t.Fatalf("another update was delivered after this session's: %v", update)
	default:
	}
}

// contains reports whether methods holds method.
func contains(methods []string, method string) bool {
	for _, got := range methods {
		if got == method {
			return true
		}
	}
	return false
}
