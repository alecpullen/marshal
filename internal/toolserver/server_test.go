package toolserver_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"marshal/internal/tools/registry"
	"marshal/internal/toolserver"
)

// tool builds a read-only registry tool with a handler.
func tool(name string, handler registry.ToolHandler) registry.Tool {
	return registry.Tool{
		Name:        name,
		Description: name + " description",
		Schema:      json.RawMessage(`{"type":"object","properties":{"msg":{"type":"string"}}}`),
		Risk:        registry.RiskReadOnly,
		Handler:     handler,
	}
}

// registryWith answers a registry holding tools.
func registryWith(tools ...registry.Tool) *registry.Registry {
	reg := registry.New()
	for _, t := range tools {
		if err := reg.Register(t); err != nil {
			panic(err)
		}
	}
	return reg
}

// privateDir makes a 0700 folder for a socket.
func privateDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatalf("make private dir: %v", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("chmod private dir: %v", err)
	}
	return dir
}

// startServer serves one static registry over a private folder's socket.
func startServer(t *testing.T, reg *registry.Registry) (*toolserver.Server, string) {
	t.Helper()
	path := filepath.Join(privateDir(t), "tools.sock")
	srv, err := toolserver.Listen(path, func() *registry.Registry { return reg }, nil)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return srv, path
}

// client is one MCP connection to the server.
type client struct {
	conn net.Conn
	r    *bufio.Reader
	next int
}

func dialClient(t *testing.T, path string) *client {
	t.Helper()
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatalf("dial %s: %v", path, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return &client{conn: conn, r: bufio.NewReader(conn)}
}

// send writes one message line.
func (c *client) send(t *testing.T, message any) {
	t.Helper()
	encoded, err := json.Marshal(message)
	if err != nil {
		t.Fatalf("marshal message: %v", err)
	}
	if _, err := c.conn.Write(append(encoded, '\n')); err != nil {
		t.Fatalf("write message: %v", err)
	}
}

// read reads one answer line.
func (c *client) read(t *testing.T) map[string]any {
	t.Helper()
	_ = c.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	line, err := c.r.ReadBytes('\n')
	if err != nil {
		t.Fatalf("read answer: %v", err)
	}
	var answer map[string]any
	if err := json.Unmarshal(line, &answer); err != nil {
		t.Fatalf("decode answer %q: %v", line, err)
	}
	return answer
}

// request sends one request and reads its answer.
func (c *client) request(t *testing.T, method string, params any) map[string]any {
	t.Helper()
	c.next++
	c.send(t, map[string]any{"jsonrpc": "2.0", "id": c.next, "method": method, "params": params})
	answer := c.read(t)
	if got, _ := answer["id"].(float64); int(got) != c.next {
		t.Fatalf("answer id = %v, want %d", answer["id"], c.next)
	}
	return answer
}

// resultOf answers a response's result object.
func resultOf(t *testing.T, answer map[string]any) map[string]any {
	t.Helper()
	if e, ok := answer["error"]; ok {
		t.Fatalf("answer = %v, want a result, not an error", e)
	}
	result, ok := answer["result"].(map[string]any)
	if !ok {
		t.Fatalf("answer = %v, want a result object", answer)
	}
	return result
}

func TestToolServerListsAndCalls(t *testing.T) {
	reg := registryWith(tool("file.read", func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
		var args struct {
			Msg string `json:"msg"`
		}
		_ = json.Unmarshal(call.Args, &args)
		return registry.ToolResult{Content: "read " + args.Msg, Summary: "summary"}, nil
	}))
	_, path := startServer(t, reg)
	c := dialClient(t, path)

	init := resultOf(t, c.request(t, "initialize", map[string]any{"protocolVersion": "2024-11-05"}))
	if init["protocolVersion"] != "2024-11-05" {
		t.Fatalf("initialize protocolVersion = %v", init["protocolVersion"])
	}
	resultOf(t, c.request(t, "ping", map[string]any{}))

	list := resultOf(t, c.request(t, "tools/list", map[string]any{}))
	tools, _ := list["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("tools/list = %v, want one tool", list)
	}
	entry, _ := tools[0].(map[string]any)
	if entry["name"] != "file_read" {
		t.Fatalf("listed tool name = %v, want file_read", entry["name"])
	}
	if _, ok := entry["inputSchema"].(map[string]any); !ok {
		t.Fatalf("listed tool has no inputSchema: %v", entry)
	}

	call := resultOf(t, c.request(t, "tools/call", map[string]any{
		"name":      "file_read",
		"arguments": map[string]any{"msg": "it"},
	}))
	content, _ := call["content"].([]any)
	if len(content) != 1 {
		t.Fatalf("tools/call content = %v", call)
	}
	block, _ := content[0].(map[string]any)
	if block["text"] != "read it" {
		t.Fatalf("tools/call text = %v, want read it", block["text"])
	}
	if isErr, _ := call["isError"].(bool); isErr {
		t.Fatalf("tools/call answered isError for a successful tool: %v", call)
	}

	// An unknown method is JSON-RPC method not found.
	unknown := c.request(t, "no/such", map[string]any{})
	errObj, _ := unknown["error"].(map[string]any)
	if code, _ := errObj["code"].(float64); int(code) != -32601 {
		t.Fatalf("unknown method answer = %v, want -32601", unknown)
	}

	// A notification expects no answer.
	c.send(t, map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	_ = c.conn.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	if _, err := c.r.ReadByte(); err == nil {
		t.Fatal("the server answered a notification")
	}
}

func TestToolServerNames(t *testing.T) {
	t.Run("dots become underscores", func(t *testing.T) {
		var called atomic.Value
		reg := registryWith(tool("file.read", func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			called.Store(call.Name)
			return registry.ToolResult{Content: "ok"}, nil
		}))
		_, path := startServer(t, reg)
		c := dialClient(t, path)
		resultOf(t, c.request(t, "tools/call", map[string]any{"name": "file_read", "arguments": map[string]any{}}))
		if got, _ := called.Load().(string); got != "file.read" {
			t.Fatalf("dispatched tool name = %q, want file.read", got)
		}
	})
	t.Run("a collision fails Listen", func(t *testing.T) {
		reg := registryWith(
			tool("a.b", func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
				return registry.ToolResult{Content: "a"}, nil
			}),
			tool("a_b", func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
				return registry.ToolResult{Content: "b"}, nil
			}),
		)
		path := filepath.Join(privateDir(t), "tools.sock")
		if _, err := toolserver.Listen(path, func() *registry.Registry { return reg }, nil); err == nil {
			t.Fatal("Listen accepted two tools with one served name")
		}
	})
}

func TestToolServerToolError(t *testing.T) {
	reg := registryWith(tool("broken", func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
		return registry.ToolResult{}, errors.New("it broke")
	}))
	_, path := startServer(t, reg)
	c := dialClient(t, path)

	answer := c.request(t, "tools/call", map[string]any{"name": "broken", "arguments": map[string]any{}})
	result := resultOf(t, answer)
	if isErr, _ := result["isError"].(bool); !isErr {
		t.Fatalf("tool error answer = %v, want isError", result)
	}
	content, _ := result["content"].([]any)
	block, _ := content[0].(map[string]any)
	if block["text"] != "it broke" {
		t.Fatalf("tool error text = %v, want it broke", block["text"])
	}
}

func TestToolServerUsesTheNewRegistry(t *testing.T) {
	var current atomic.Value
	current.Store(registryWith(tool("old.tool", func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
		return registry.ToolResult{Content: "old"}, nil
	})))
	path := filepath.Join(privateDir(t), "tools.sock")
	srv, err := toolserver.Listen(path, func() *registry.Registry {
		reg, _ := current.Load().(*registry.Registry)
		return reg
	}, nil)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })

	c := dialClient(t, path)
	list := resultOf(t, c.request(t, "tools/list", map[string]any{}))
	tools, _ := list["tools"].([]any)
	if len(tools) != 1 || tools[0].(map[string]any)["name"] != "old_tool" {
		t.Fatalf("initial list = %v, want old_tool", list)
	}

	current.Store(registryWith(tool("new.tool", func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
		return registry.ToolResult{Content: "new"}, nil
	})))
	list = resultOf(t, c.request(t, "tools/list", map[string]any{}))
	tools, _ = list["tools"].([]any)
	if len(tools) != 1 || tools[0].(map[string]any)["name"] != "new_tool" {
		t.Fatalf("reloaded list = %v, want new_tool", list)
	}
	call := resultOf(t, c.request(t, "tools/call", map[string]any{"name": "new_tool", "arguments": map[string]any{}}))
	content, _ := call["content"].([]any)
	if content[0].(map[string]any)["text"] != "new" {
		t.Fatalf("call on the new registry = %v, want new", call)
	}
}

func TestToolServerIsPrivate(t *testing.T) {
	_, path := startServer(t, registry.New())
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat socket: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("socket mode = %04o, want 0600", mode)
	}

	shared := t.TempDir()
	if err := os.Chmod(shared, 0o755); err != nil {
		t.Fatalf("chmod shared folder: %v", err)
	}
	if _, err := toolserver.Listen(filepath.Join(shared, "tools.sock"),
		func() *registry.Registry { return registry.New() }, nil); err == nil {
		t.Fatal("Listen served in a folder others can read")
	}
}

func TestToolServerCancelsWithItsClient(t *testing.T) {
	started := make(chan struct{})
	cancelled := make(chan struct{})
	var once sync.Once
	reg := registryWith(tool("wait", func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
		once.Do(func() { close(started) })
		<-ctx.Done()
		close(cancelled)
		return registry.ToolResult{}, ctx.Err()
	}))
	_, path := startServer(t, reg)
	c := dialClient(t, path)
	c.next++
	c.send(t, map[string]any{
		"jsonrpc": "2.0", "id": c.next, "method": "tools/call",
		"params": map[string]any{"name": "wait", "arguments": map[string]any{}},
	})
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("the tool call never started")
	}
	_ = c.conn.Close()
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("the call was not cancelled when its client closed")
	}
}

func TestToolServerConnected(t *testing.T) {
	srv, path := startServer(t, registry.New())

	srv.Expect()
	short, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := srv.Connected(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Connected before any list = %v, want a timeout", err)
	}

	c := dialClient(t, path)
	resultOf(t, c.request(t, "tools/list", map[string]any{}))
	if err := srv.Connected(context.Background()); err != nil {
		t.Fatalf("Connected after a list = %v, want nil", err)
	}

	// A new Expect waits for a new list, not the one already made.
	srv.Expect()
	short2, cancel2 := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel2()
	if err := srv.Connected(short2); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Connected after a new Expect = %v, want a timeout", err)
	}
	resultOf(t, c.request(t, "tools/list", map[string]any{}))
	if err := srv.Connected(context.Background()); err != nil {
		t.Fatalf("Connected after the second list = %v, want nil", err)
	}
}

func TestToolServerInstructions(t *testing.T) {
	srv, path := startServer(t, registry.New())
	srv.SetInstructions("read the lessons first")
	c := dialClient(t, path)

	init := resultOf(t, c.request(t, "initialize", map[string]any{"protocolVersion": "2024-11-05"}))
	if init["instructions"] != "read the lessons first" {
		t.Fatalf("initialize instructions = %v, want the text set", init["instructions"])
	}

	// A server with no instructions answers none at all, as it did before.
	_, plainPath := startServer(t, registry.New())
	c2 := dialClient(t, plainPath)
	result := resultOf(t, c2.request(t, "initialize", map[string]any{"protocolVersion": "2024-11-05"}))
	if _, ok := result["instructions"]; ok {
		t.Fatalf("initialize instructions = %v, want none", result["instructions"])
	}
}
