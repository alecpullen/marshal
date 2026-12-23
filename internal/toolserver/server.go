// Package toolserver serves one registry's tools over MCP to one local
// program, on a unix socket. It is how a limited external agent reaches
// Marshal's thread tools: the agent is given the socket's stdio relay as its
// one MCP server, and nothing else.
package toolserver

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"marshal/internal/buildinfo"
	"marshal/internal/tools/registry"
)

// maxConcurrent is how many tool calls run at once.
const maxConcurrent = 8

// Server serves one registry's tools over MCP to one local program, on a unix socket.
type Server struct {
	path  string
	tools func() *registry.Registry
	log   *slog.Logger

	ln     net.Listener
	ctx    context.Context
	cancel context.CancelFunc

	mu     sync.Mutex
	waitCh chan struct{} // closed by the next tools/list; nil once listed
	conns  map[net.Conn]bool
	// instructions is the text initialize answers as the server's own, telling
	// an agent what the tools are for. Empty is none.
	instructions string

	wg       sync.WaitGroup // serveConn goroutines
	acceptWG sync.WaitGroup // the accept loop
	slots    chan struct{}
}

// Listen serves on path, whose folder must be private to the user. The socket is 0600. A
// stale socket of a process that is gone is replaced.
func Listen(path string, tools func() *registry.Registry, log *slog.Logger) (*Server, error) {
	if tools == nil {
		tools = func() *registry.Registry { return registry.New() }
	}
	if log == nil {
		log = slog.Default()
	}
	dir := filepath.Dir(path)
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("toolserver: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("toolserver: %s is not a directory", dir)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("toolserver: %s is mode %04o; the socket's folder must be private to the user", dir, info.Mode().Perm())
	}
	// Two tools whose served names collide are a mistake that would hide one of
	// them: refuse before anything is listening.
	if _, _, err := tableOf(tools()); err != nil {
		return nil, err
	}
	// A socket left behind by a process that is gone is replaced; one a live
	// process answers on is not ours to take.
	if _, err := os.Stat(path); err == nil {
		conn, dialErr := net.DialTimeout("unix", path, 200*time.Millisecond)
		if dialErr == nil {
			_ = conn.Close()
			return nil, fmt.Errorf("toolserver: %s is already in use", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, fmt.Errorf("toolserver: remove stale socket: %w", err)
		}
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("toolserver: listen: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("toolserver: make socket private: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{
		path:   path,
		tools:  tools,
		log:    log,
		ln:     ln,
		ctx:    ctx,
		cancel: cancel,
		waitCh: make(chan struct{}),
		conns:  map[net.Conn]bool{},
		slots:  make(chan struct{}, maxConcurrent),
	}
	s.acceptWG.Add(1)
	go s.serve()
	return s, nil
}

// Path answers the socket's path.
func (s *Server) Path() string { return s.path }

// SetInstructions sets the text initialize answers as the server's
// instructions, which tells the agent what its tools are for. Empty is none.
func (s *Server) SetInstructions(text string) {
	s.mu.Lock()
	s.instructions = text
	s.mu.Unlock()
}

// Expect starts a new wait: Connected then waits for the next tools/list.
func (s *Server) Expect() {
	s.mu.Lock()
	s.waitCh = make(chan struct{})
	s.mu.Unlock()
}

// Connected waits until the agent has listed the server's tools. A list that
// already answered the current wait answers it again; Expect starts a new one.
func (s *Server) Connected(ctx context.Context) error {
	s.mu.Lock()
	ch := s.waitCh
	s.mu.Unlock()
	if ch == nil {
		return nil
	}
	select {
	case <-ch:
		return nil
	case <-s.ctx.Done():
		return s.ctx.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close ends the listener and every connection, and removes the socket.
func (s *Server) Close() error {
	s.cancel()
	err := s.ln.Close()
	// Wait for the accept loop before closing connections: a connection it
	// accepted just before the listener closed is recorded in conns first.
	s.acceptWG.Wait()
	s.mu.Lock()
	for conn := range s.conns {
		_ = conn.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
	if errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

// serve accepts connections until the server is closed.
func (s *Server) serve() {
	defer s.acceptWG.Done()
	var backoff time.Duration
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			select {
			case <-s.ctx.Done():
				return
			default:
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Temporary() {
				if backoff == 0 {
					backoff = 5 * time.Millisecond
				} else {
					backoff *= 2
				}
				if backoff > time.Second {
					backoff = time.Second
				}
				s.log.Debug("toolserver: accept failed, retrying", "error", err, "backoff", backoff)
				select {
				case <-time.After(backoff):
					continue
				case <-s.ctx.Done():
					return
				}
			}
			// A permanent accept failure ends the server: fail Connected at
			// once rather than waiting out a fresh timeout on every turn.
			s.log.Debug("toolserver: accept failed", "error", err)
			s.cancel()
			return
		}
		backoff = 0
		s.mu.Lock()
		s.conns[conn] = true
		s.mu.Unlock()
		s.wg.Add(1)
		go s.serveConn(conn)
	}
}

// rpcMessage is one line of JSON-RPC.
type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

// hasID reports whether the message expects an answer.
func (m rpcMessage) hasID() bool {
	id := strings.TrimSpace(string(m.ID))
	return id != "" && id != "null"
}

// serveConn reads one connection's lines and answers them.
func (s *Server) serveConn(conn net.Conn) {
	defer s.wg.Done()
	defer func() {
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
		_ = conn.Close()
	}()

	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()

	var writeMu sync.Mutex
	var calls sync.WaitGroup
	write := func(message any) {
		encoded, err := json.Marshal(message)
		if err != nil {
			return
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		_, _ = conn.Write(append(encoded, '\n'))
	}

	reader := bufio.NewReader(conn)
	for {
		line, err := reader.ReadString('\n')
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			message := trimmed
			calls.Add(1)
			go func() {
				defer calls.Done()
				s.handle(ctx, message, write)
			}()
		}
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
				s.log.Debug("toolserver: read failed", "error", err)
			}
			// The client is gone: its calls are withdrawn.
			cancel()
			calls.Wait()
			return
		}
	}
}

// handle answers one line.
func (s *Server) handle(ctx context.Context, line string, write func(any)) {
	var msg rpcMessage
	if err := json.Unmarshal([]byte(line), &msg); err != nil {
		return
	}
	// A notification expects no answer, and none is written.
	if !msg.hasID() {
		return
	}
	result, rpcErr := s.dispatch(ctx, msg.Method, msg.Params)
	if rpcErr != nil {
		write(map[string]any{
			"jsonrpc": "2.0",
			"id":      msg.ID,
			"error":   map[string]any{"code": rpcErr.code, "message": rpcErr.message},
		})
		return
	}
	write(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result})
}

// rpcError is a JSON-RPC error answer.
type rpcError struct {
	code    int
	message string
}

func (e *rpcError) Error() string { return e.message }

// dispatch runs one method.
func (s *Server) dispatch(ctx context.Context, method string, params json.RawMessage) (any, *rpcError) {
	switch method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(params, &p)
		version := p.ProtocolVersion
		if version == "" {
			version = "2024-11-05"
		}
		answer := map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "marshal", "version": buildinfo.Version("")},
		}
		s.mu.Lock()
		instructions := s.instructions
		s.mu.Unlock()
		if instructions != "" {
			answer["instructions"] = instructions
		}
		return answer, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		listed, listErr := s.listTools()
		if listErr != nil {
			return nil, listErr
		}
		return listed, nil
	case "tools/call":
		return s.callTool(ctx, params), nil
	}
	return nil, &rpcError{code: -32601, message: "method not found: " + method}
}

// tableOf maps each served tool name to the registry's own name. MCP tool
// names allow no dots, so "file.read" is served as "file_read".
func tableOf(reg *registry.Registry) (map[string]string, []registry.Tool, error) {
	table := map[string]string{}
	if reg == nil {
		return table, nil, nil
	}
	tools := reg.List()
	for _, tool := range tools {
		served := servedName(tool.Name)
		if previous, dup := table[served]; dup {
			return nil, nil, fmt.Errorf("toolserver: tools %q and %q both serve as %q", previous, tool.Name, served)
		}
		table[served] = tool.Name
	}
	return table, tools, nil
}

// servedName is the MCP name a registry tool is offered under.
func servedName(name string) string {
	return strings.ReplaceAll(name, ".", "_")
}

// listTools answers tools/list from the current registry.
func (s *Server) listTools() (any, *rpcError) {
	_, tools, err := tableOf(s.tools())
	if err != nil {
		// A collision means the tool list cannot be trusted: answer with an
		// error and leave the Connected wait unanswered, so the turn fails
		// closed instead of proceeding with zero tools.
		s.log.Warn("toolserver: tools/list refused a collision", "error", err)
		return nil, &rpcError{code: -32603, message: err.Error()}
	}
	listed := make([]any, 0, len(tools))
	for _, tool := range tools {
		if tool.Internal {
			continue
		}
		schema := tool.Schema
		if len(schema) == 0 {
			schema = json.RawMessage(`{"type":"object"}`)
		}
		listed = append(listed, map[string]any{
			"name":        servedName(tool.Name),
			"description": tool.Description,
			"inputSchema": json.RawMessage(schema),
		})
	}
	// The agent has listed the tools: the current wait is answered.
	s.mu.Lock()
	if s.waitCh != nil {
		close(s.waitCh)
		s.waitCh = nil
	}
	s.mu.Unlock()
	return map[string]any{"tools": listed}, nil
}

// callTool answers tools/call by dispatching through the current registry.
func (s *Server) callTool(ctx context.Context, params json.RawMessage) any {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return toolError("tools/call: " + err.Error())
	}
	table, _, err := tableOf(s.tools())
	if err != nil {
		return toolError(err.Error())
	}
	name, ok := table[p.Name]
	if !ok {
		return toolError(fmt.Sprintf("unknown tool %q", p.Name))
	}
	args := p.Arguments
	if len(strings.TrimSpace(string(args))) == 0 {
		args = json.RawMessage(`{}`)
	}
	// Calls run at the same time, at most maxConcurrent.
	select {
	case s.slots <- struct{}{}:
	case <-ctx.Done():
		return toolError(ctx.Err().Error())
	}
	defer func() { <-s.slots }()
	result, err := s.tools().Dispatch(ctx, registry.ToolCall{Name: name, Args: args})
	if err != nil {
		return toolError(err.Error())
	}
	text := result.Content
	if text == "" {
		text = result.Summary
	}
	answer := map[string]any{
		"content": []any{map[string]any{"type": "text", "text": text}},
	}
	if result.Error != "" {
		answer["isError"] = true
		if text == "" {
			answer["content"] = []any{map[string]any{"type": "text", "text": result.Error}}
		}
	}
	return answer
}

// toolError is a tool's failure as an MCP answer with isError, not a protocol
// error.
func toolError(message string) any {
	return map[string]any{
		"content": []any{map[string]any{"type": "text", "text": message}},
		"isError": true,
	}
}
