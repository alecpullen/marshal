package lsp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// maxLSPMessageBytes bounds one framed message a language server may send.
// A negative or absurd Content-Length is a protocol error, not an allocation
// request: without the bound, make([]byte, length) panics or exhausts memory.
const maxLSPMessageBytes = 64 << 20

// maxServerRequestHandlers bounds the goroutines answering server-to-client
// requests, so a server that floods requests cannot spawn unbounded work.
const maxServerRequestHandlers = 8

// response is one JSON-RPC response: a result, or the error payload the
// server sent instead of it.
type response struct {
	result json.RawMessage
	err    json.RawMessage
}

// Client is one JSON-RPC connection to one language server.
type Client struct {
	w io.Writer
	r *bufio.Reader

	mu      sync.Mutex
	nextID  int
	pending map[int]chan response

	// reqSlots bounds concurrent server-request handlers.
	reqSlots chan struct{}

	writeMu sync.Mutex // serializes writes to c.w (server stdin)

	diagMu   sync.Mutex
	diags    map[string][]Diagnostic
	diagSeq  uint64
	lastDiag time.Time

	closed    chan struct{}
	closeOnce sync.Once
	done      chan struct{}
}

func newClient(w io.Writer, r io.Reader) *Client {
	c := &Client{
		w:        w,
		r:        bufio.NewReader(r),
		pending:  map[int]chan response{},
		reqSlots: make(chan struct{}, maxServerRequestHandlers),
		diags:    map[string][]Diagnostic{},
		closed:   make(chan struct{}),
		done:     make(chan struct{}),
	}
	go c.readLoop()
	return c
}

func (c *Client) Close() {
	c.closeOnce.Do(func() {
		close(c.closed)
	})
}

// ClearDiagnostics removes cached diagnostics for uri (e.g. after didClose).
func (c *Client) ClearDiagnostics(uri string) {
	c.diagMu.Lock()
	delete(c.diags, uri)
	c.diagMu.Unlock()
}

// Done is closed when the server stream ends: the server exited or broke.
func (c *Client) Done() <-chan struct{} { return c.done }

// DiagState reports how many publishDiagnostics notifications have arrived
// and when the last one did.
func (c *Client) DiagState() (uint64, time.Time) {
	c.diagMu.Lock()
	defer c.diagMu.Unlock()
	return c.diagSeq, c.lastDiag
}

// AllDiagnostics returns a copy of the diagnostics cache keyed by URI.
func (c *Client) AllDiagnostics() map[string][]Diagnostic {
	c.diagMu.Lock()
	defer c.diagMu.Unlock()
	out := make(map[string][]Diagnostic, len(c.diags))
	for k, v := range c.diags {
		out[k] = append([]Diagnostic(nil), v...)
	}
	return out
}

// writeMessage serializes a framed message to the server's stdin.
func (c *Client) writeMessage(body []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return writeMessage(c.w, body)
}

func writeMessage(w io.Writer, body []byte) error {
	if _, err := fmt.Fprintf(w, "Content-Length: %d\r\n\r\n", len(body)); err != nil {
		return err
	}
	_, err := w.Write(body)
	return err
}

func readMessage(r *bufio.Reader) ([]byte, error) {
	length := -1
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		if line == "\r\n" || line == "\n" {
			break
		}
		v, ok := headerField(line, "Content-Length:")
		if !ok {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return nil, fmt.Errorf("lsp: malformed Content-Length %q", strings.TrimSpace(v))
		}
		length = n
	}
	// A missing, negative or oversized length is a protocol error: allocating
	// make([]byte, length) on it panics or exhausts memory.
	switch {
	case length < 0:
		return nil, errors.New("lsp: message header has no valid Content-Length")
	case length > maxLSPMessageBytes:
		return nil, fmt.Errorf("lsp: Content-Length %d exceeds the %d byte limit", length, maxLSPMessageBytes)
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	return body, nil
}

// headerField returns line's value for the header named by key (which includes
// the colon) and whether the line names that header at all. Header names are
// matched case-insensitively, as the base protocol requires.
func headerField(line, key string) (string, bool) {
	if len(line) < len(key) || !strings.EqualFold(line[:len(key)], key) {
		return "", false
	}
	return line[len(key):], true
}

func trimHeader(line, key string) string {
	v, _ := headerField(line, key)
	return strings.TrimSpace(v)
}

func (c *Client) readLoop() {
	defer close(c.done)
	for {
		body, err := readMessage(c.r)
		if err != nil {
			return
		}
		var m struct {
			ID     *int            `json:"id"`
			Method string          `json:"method"`
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(body, &m); err != nil {
			continue
		}
		if m.ID != nil {
			if m.Method != "" {
				// Server-to-client request: must be answered, but must never be
				// routed to a pending client response channel. Answering it
				// writes to the server's stdin, which blocks when that pipe is
				// full, so it runs off this loop: the loop must keep draining
				// stdout or the two deadlock.
				c.dispatchServerRequest(*m.ID, m.Method, m.Params)
				continue
			}
			// Response to one of our requests.
			c.mu.Lock()
			ch := c.pending[*m.ID]
			delete(c.pending, *m.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- response{result: m.Result, err: m.Error}
			}
			continue
		}
		if m.Method == "textDocument/publishDiagnostics" {
			var p struct {
				URI         string       `json:"uri"`
				Diagnostics []Diagnostic `json:"diagnostics"`
			}
			if json.Unmarshal(m.Params, &p) == nil {
				c.diagMu.Lock()
				c.diags[p.URI] = p.Diagnostics
				c.diagSeq++
				c.lastDiag = time.Now()
				c.diagMu.Unlock()
			}
		}
	}
}

// respond sends a JSON-RPC response to the server.
func (c *Client) respond(id int, result any) error {
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	if err != nil {
		return err
	}
	return c.writeMessage(body)
}

// dispatchServerRequest answers a server-to-client request on its own
// goroutine, bounded by reqSlots. Writing the response blocks while the
// server's stdin pipe is full, so doing it on readLoop would let a server that
// stops reading its own stdin wedge the loop that drains its stdout.
func (c *Client) dispatchServerRequest(id int, method string, params json.RawMessage) {
	select {
	case c.reqSlots <- struct{}{}:
	case <-c.closed:
		return
	}
	go func() {
		defer func() { <-c.reqSlots }()
		c.handleServerRequest(id, method, params)
	}()
}

// handleServerRequest answers server-to-client requests so the server does not
// block waiting for a response. Unknown methods receive a null result.
func (c *Client) handleServerRequest(id int, method string, params json.RawMessage) {
	var result any
	switch method {
	case "workspace/configuration":
		// Return an array of nulls with one entry per requested item.
		var p struct {
			Items []json.RawMessage `json:"items"`
		}
		if json.Unmarshal(params, &p) == nil && len(p.Items) > 0 {
			result = make([]any, len(p.Items))
		} else {
			result = []any{}
		}
	default:
		// client/registerCapability, window/workDoneProgress/create, etc.
		// all accept a null/void result.
		result = nil
	}
	_ = c.respond(id, result)
}

// rpcError turns a JSON-RPC error payload into an error. Without it an error
// response would look like an empty result, so a failed request would report
// success with no data.
func rpcError(raw json.RawMessage) error {
	var e struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &e) == nil && e.Message != "" {
		return fmt.Errorf("lsp: %s (code %d)", e.Message, e.Code)
	}
	return fmt.Errorf("lsp: error response: %s", string(raw))
}

// Request sends a request and waits for its response.
func (c *Client) Request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	c.mu.Unlock()

	// Marshal before taking a pending slot: a parameter that cannot be
	// encoded must not leave an entry nobody will ever answer.
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil {
		return nil, err
	}
	ch := make(chan response, 1)
	c.mu.Lock()
	c.pending[id] = ch
	c.mu.Unlock()
	if err := c.writeMessage(body); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, err
	}
	select {
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, ctx.Err()
	case <-c.closed:
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, fmt.Errorf("lsp client closed")
	case <-c.done:
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, errors.New("lsp server exited")
	case res := <-ch:
		// A JSON-RPC error object is the only error signal; a literal null
		// means "no error" and must not be read as one.
		if len(res.err) > 0 && !bytes.Equal(bytes.TrimSpace(res.err), []byte("null")) {
			return nil, rpcError(res.err)
		}
		return res.result, nil
	}
}

// Notify sends a notification (no response).
func (c *Client) Notify(method string, params any) error {
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
	if err != nil {
		return err
	}
	return c.writeMessage(body)
}

// Initialize performs the handshake.
func (c *Client) Initialize(ctx context.Context, rootURI string) error {
	_, err := c.Request(ctx, "initialize", map[string]any{
		"processId": nil,
		"rootUri":   rootURI,
		"capabilities": map[string]any{
			"workspace": map[string]any{
				"symbol":                map[string]any{},
				"didChangeWatchedFiles": map[string]any{"dynamicRegistration": false},
			},
			"textDocument": map[string]any{
				"synchronization":    map[string]any{"didSave": true},
				"publishDiagnostics": map[string]any{},
				"documentSymbol":     map[string]any{},
				"definition":         map[string]any{},
				"references":         map[string]any{},
				"hover":              map[string]any{},
			},
		},
	})
	if err != nil {
		return err
	}
	return c.Notify("initialized", map[string]any{})
}

// Diagnostics returns the last-published diagnostics for a URI. The slice is a
// copy: callers must not observe later publishes through it, nor race the
// reader updating it.
func (c *Client) Diagnostics(uri string) []Diagnostic {
	c.diagMu.Lock()
	defer c.diagMu.Unlock()
	return slices.Clone(c.diags[uri])
}
