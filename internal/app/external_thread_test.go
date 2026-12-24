package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"marshal/internal/app/session"
	"marshal/internal/extagent"
	"marshal/internal/extagent/extagenttest"
	"marshal/internal/trust"
)

// threadAgentConfig is a user config with a local provider and the proved
// Claude adapter, enough for a thread runtime to build and run external turns.
const threadAgentConfig = `
[providers.mock]
type = "openai_compatible"
base_url = "http://localhost:11434/v1"
api_key = "mock-key"
tool_calling = true

[models]
default = "mock/mock-model"

[models.overrides."mock/mock-model"]
tool_calling = "native"

[external_agents.claude]
label = "Claude Code"
command = "claude-agent-acp"
`

// mcpClient is a tiny MCP client over the thread's tool socket, standing in
// for the agent's own connection.
type mcpClient struct {
	conn net.Conn
	r    *bufio.Reader
	next int
}

func openMCPClient(t *testing.T, socket string) *mcpClient {
	t.Helper()
	conn, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatalf("dial %s: %v", socket, err)
	}
	return &mcpClient{conn: conn, r: bufio.NewReader(conn)}
}

func (c *mcpClient) close() { _ = c.conn.Close() }

func (c *mcpClient) call(t *testing.T, method string, params any) map[string]any {
	t.Helper()
	c.next++
	line, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": c.next, "method": method, "params": params,
	})
	if err != nil {
		t.Fatalf("marshal %s: %v", method, err)
	}
	_ = c.conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.conn.Write(append(line, '\n')); err != nil {
		t.Fatalf("write %s: %v", method, err)
	}
	answer, err := c.r.ReadBytes('\n')
	if err != nil {
		t.Fatalf("read %s: %v", method, err)
	}
	var envelope struct {
		Result map[string]any `json:"result"`
		Error  map[string]any `json:"error"`
	}
	if err := json.Unmarshal(answer, &envelope); err != nil {
		t.Fatalf("decode %s answer %q: %v", method, answer, err)
	}
	if envelope.Error != nil {
		t.Fatalf("%s answered an error: %v", method, envelope.Error)
	}
	return envelope.Result
}

// listTools asks the thread socket for its tool names.
func (c *mcpClient) listTools(t *testing.T) []string {
	t.Helper()
	c.call(t, "initialize", map[string]any{"protocolVersion": "2024-11-05"})
	result := c.call(t, "tools/list", map[string]any{})
	raw, _ := result["tools"].([]any)
	names := make([]string, 0, len(raw))
	for _, entry := range raw {
		entry, _ := entry.(map[string]any)
		if name, _ := entry["name"].(string); name != "" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// callTool calls one tool and answers its text.
func (c *mcpClient) callTool(t *testing.T, name string, args map[string]any) string {
	t.Helper()
	result := c.call(t, "tools/call", map[string]any{"name": name, "arguments": args})
	content, _ := result["content"].([]any)
	if len(content) == 0 {
		t.Fatalf("%s answered no content: %v", name, result)
	}
	block, _ := content[0].(map[string]any)
	text, _ := block["text"].(string)
	if isErr, _ := result["isError"].(bool); isErr {
		t.Fatalf("%s answered an error: %s", name, text)
	}
	return text
}

// allowThreadProject puts a project on the external-agent allow-list for a
// runtime's data directory.
func allowThreadProject(t *testing.T, rt *Runtime, root string) {
	t.Helper()
	if err := trust.NewAgentProjects(rt.DataDir).Allow(root); err != nil {
		t.Fatalf("allow project %s: %v", root, err)
	}
}

// threadSocketVar is the socket a test's scripted agent lists tools from.
type threadSocketVar struct{ path string }

func (s *threadSocketVar) client(t *testing.T) *mcpClient {
	t.Helper()
	if s.path == "" {
		t.Fatal("the thread tool socket is not started")
	}
	return openMCPClient(t, s.path)
}

func TestExternalThreadUsesPlanningTools(t *testing.T) {
	project := initGitRepo(t)
	home := externalHomeWith(t, threadAgentConfig)
	work := t.TempDir()
	agent := &extagenttest.Agent{Version: "0.119.2"}
	dial := newRecordedDial(agent)
	socket := &threadSocketVar{}

	var listed []string
	agent.OnSession = func(method string, _ json.RawMessage) error {
		c := socket.client(t)
		defer c.close()
		listed = c.listTools(t)
		return nil
	}
	// The scripted agent's Turn cannot take t, so mistakes travel back as an
	// error and are checked by the test.
	var fileText, questionText string
	var turnErr error
	agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		c := socket.client(t)
		defer c.close()
		fileText = c.callTool(t, "file_read", map[string]any{"path": "hello.txt"})
		questionText = c.callTool(t, "question_ask", map[string]any{
			"questions": []any{map[string]any{"question": "Which option?", "options": []any{"A", "B"}}},
		})
		turn.Text("planned")
		return "end_turn", nil
	}

	rt := startExternal(t, home, work, dial,
		WithThreadRole(),
		WithAdditionalDirectories([]string{project}),
		WithExternalAgent("claude"),
		untrustedProject(),
	)
	socket.path = rt.toolServer.Path()
	allowThreadProject(t, rt, project)

	done := make(chan error, 1)
	go func() { done <- runTurn(t, rt, "plan it") }()

	// The person answers the agent's question while the tool call waits.
	deadline := time.Now().Add(5 * time.Second)
	for rt.State.PendingQuestion() == nil && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	q := rt.State.PendingQuestion()
	if q == nil {
		_ = rt.Close(context.Background())
		t.Fatal("the agent's question never reached the session")
	}
	q.Respond([]session.Answer{{Question: "Which option?", Answer: "A"}})

	select {
	case err := <-done:
		if err != nil {
			turnErr = err
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the turn never ended")
	}
	if turnErr != nil {
		t.Fatalf("turn: %v", turnErr)
	}

	// The tools the agent listed are the planning registry's, under their MCP
	// names.
	want := make([]string, 0)
	for _, tool := range rt.ToolRegistry.List() {
		want = append(want, strings.ReplaceAll(tool.Name, ".", "_"))
	}
	sort.Strings(want)
	if !reflect.DeepEqual(listed, want) {
		t.Fatalf("listed tools = %v, want the planning registry's %v", listed, want)
	}
	if !strings.Contains(fileText, "line one") {
		t.Fatalf("file_read answered %q, want the project's file", fileText)
	}
	if !strings.Contains(questionText, "Which option?") || !strings.Contains(questionText, "A") {
		t.Fatalf("question_ask answered %q, want the person's answer", questionText)
	}
}

func TestExternalThreadIsLimitedAfterResume(t *testing.T) {
	project := initGitRepo(t)
	home := externalHomeWith(t, threadAgentConfig)
	work := t.TempDir()
	agent := &extagenttest.Agent{Version: "0.119.2", LoadSession: true}
	dial := newRecordedDial(agent)
	socket := &threadSocketVar{}
	agent.OnSession = func(method string, _ json.RawMessage) error {
		c := socket.client(t)
		defer c.close()
		c.listTools(t)
		return nil
	}
	agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("ok")
		return "end_turn", nil
	}

	first := startExternal(t, home, work, dial,
		WithThreadRole(),
		WithAdditionalDirectories([]string{project}),
		WithExternalAgent("claude"),
		untrustedProject(),
	)
	socket.path = first.toolServer.Path()
	allowThreadProject(t, first, project)
	if err := runTurn(t, first, "first"); err != nil {
		t.Fatalf("first turn: %v", err)
	}
	sessionID := first.SessionID
	if err := first.Close(context.Background()); err != nil {
		t.Fatalf("close: %v", err)
	}

	resumed, err := StartRuntime(context.Background(),
		WithWorkingDir(work),
		WithHomeDir(home),
		WithExistingSession(sessionID),
		WithThreadRole(),
		WithAdditionalDirectories([]string{project}),
		WithExternalAgentDial(dial.Dial),
		untrustedProject(),
	)
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	t.Cleanup(func() { _ = resumed.Close(context.Background()) })
	socket.path = resumed.toolServer.Path()
	allowThreadProject(t, resumed, project)
	if err := runTurn(t, resumed, "second"); err != nil {
		t.Fatalf("resumed turn: %v", err)
	}

	// Both session/new and session/load carry the limits.
	for _, method := range []string{"session/new", "session/load"} {
		var found json.RawMessage
		for _, call := range agent.Calls() {
			if call.Method == method {
				found = call.Params
				break
			}
		}
		if len(found) == 0 {
			t.Fatalf("%s was never called", method)
		}
		var params struct {
			McpServers []map[string]any `json:"mcpServers"`
			Meta       map[string]any   `json:"_meta"`
		}
		if err := json.Unmarshal(found, &params); err != nil {
			t.Fatalf("decode %s params: %v", method, err)
		}
		if len(params.McpServers) != 1 || params.McpServers[0]["name"] != extagent.ThreadServer {
			t.Fatalf("%s mcpServers = %v, want Marshal's one server", method, params.McpServers)
		}
		args, _ := params.McpServers[0]["args"].([]any)
		if len(args) != 3 || args[0] != "mcp" || args[1] != "--thread-socket" {
			t.Fatalf("%s mcp server args = %v, want the thread socket relay", method, args)
		}
		if params.Meta == nil {
			t.Fatalf("%s sent no _meta limits", method)
		}
	}
}

func TestExternalThreadFailsClosed(t *testing.T) {
	project := initGitRepo(t)
	home := externalHomeWith(t, threadAgentConfig)
	work := t.TempDir()
	agent := &extagenttest.Agent{Version: "0.119.2"}
	dial := newRecordedDial(agent)

	// A temp directory that does not exist makes the tool server's folder
	// impossible to make.
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))

	rt := startExternal(t, home, work, dial,
		WithThreadRole(),
		WithAdditionalDirectories([]string{project}),
		WithExternalAgent("claude"),
		untrustedProject(),
	)
	allowThreadProject(t, rt, project)

	err := runTurn(t, rt, "plan it")
	if err == nil {
		t.Fatal("a thread ran without its tool server")
	}
	if !strings.Contains(err.Error(), "thread tools could not start") {
		t.Fatalf("turn error = %q, want the reason the tools could not start", err)
	}
	if got := len(dial.Specs()); got != 0 {
		t.Fatalf("%d agent processes were started, want none", got)
	}
}

func TestExternalThreadNeedsPermission(t *testing.T) {
	agent := &extagenttest.Agent{Version: "0.119.2"}
	agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("ok")
		return "end_turn", nil
	}

	startThread := func(t *testing.T, projects ...string) (*Runtime, *threadSocketVar) {
		t.Helper()
		home := externalHomeWith(t, threadAgentConfig)
		work := t.TempDir()
		dial := newRecordedDial(agent)
		socket := &threadSocketVar{}
		agent.OnSession = func(method string, _ json.RawMessage) error {
			c := socket.client(t)
			defer c.close()
			c.listTools(t)
			return nil
		}
		rt := startExternal(t, home, work, dial,
			WithThreadRole(),
			WithAdditionalDirectories(projects),
			WithExternalAgent("claude"),
			untrustedProject(),
		)
		socket.path = rt.toolServer.Path()
		return rt, socket
	}

	t.Run("an untrusted project is refused", func(t *testing.T) {
		project := initGitRepo(t)
		rt, _ := startThread(t, project)
		err := runTurn(t, rt, "plan it")
		if !errors.Is(err, extagent.ErrNotAllowed) {
			t.Fatalf("turn error = %v, want ErrNotAllowed", err)
		}
		if !strings.Contains(err.Error(), project) {
			t.Fatalf("refusal %q does not name the project", err)
		}
	})

	t.Run("allowed once on the list", func(t *testing.T) {
		project := initGitRepo(t)
		rt, _ := startThread(t, project)
		allowThreadProject(t, rt, project)
		if err := runTurn(t, rt, "plan it"); err != nil {
			t.Fatalf("turn after allowing the project: %v", err)
		}
	})

	t.Run("one of two not allowed", func(t *testing.T) {
		first := initGitRepo(t)
		second := initGitRepo(t)
		rt, _ := startThread(t, first, second)
		allowThreadProject(t, rt, first)
		err := runTurn(t, rt, "plan it")
		if !errors.Is(err, extagent.ErrNotAllowed) {
			t.Fatalf("turn error = %v, want ErrNotAllowed", err)
		}
		if !strings.Contains(err.Error(), second) {
			t.Fatalf("refusal %q does not name the project that is not allowed", err)
		}
	})
}

func TestExternalProjectSessionGetsTheServer(t *testing.T) {
	home := externalHomeWith(t, threadAgentConfig)
	work := t.TempDir()
	agent := &extagenttest.Agent{Version: "0.119.2"}
	agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("ok")
		return "end_turn", nil
	}
	dial := newRecordedDial(agent)

	rt := startExternal(t, home, work, dial,
		WithExternalAgent("claude"),
		trustedProject(t, work),
	)
	if rt.toolServer != nil {
		t.Fatal("an ordinary session started a thread tool server")
	}
	agent.OnSession = func(method string, _ json.RawMessage) error {
		c := openMCPClient(t, rt.externalTools.srv.Path())
		defer c.close()
		c.listTools(t)
		return nil
	}
	if err := runTurn(t, rt, "do it"); err != nil {
		t.Fatalf("turn: %v", err)
	}

	var newParams map[string]any
	for _, call := range agent.Calls() {
		if call.Method == "session/new" {
			if err := json.Unmarshal(call.Params, &newParams); err != nil {
				t.Fatalf("decode session/new params: %v", err)
			}
			break
		}
	}
	want := map[string]any{
		"cwd": work,
		"mcpServers": []any{map[string]any{
			"name":    "marshal",
			"command": rt.externalTools.command,
			"args":    []any{"mcp", "--thread-socket", rt.externalTools.srv.Path()},
			"env":     []any{},
		}},
	}
	if !reflect.DeepEqual(newParams, want) {
		t.Fatalf("session/new params = %v, want Marshal's one server %v", newParams, want)
	}
	if _, ok := newParams["_meta"]; ok {
		t.Fatal("an ordinary session sent limits")
	}
	if !agentSaw(agent, "do it") {
		t.Fatal("the ordinary session's turn never reached the agent")
	}
}
