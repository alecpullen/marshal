package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

// errWriter fails every write, modelling a server whose stdin has gone away.
type errWriter struct{ err error }

func (e errWriter) Write(p []byte) (int, error) { return 0, e.err }

func TestReadMessageRejectsNegativeAndOversizedContentLength(t *testing.T) {
	cases := []struct {
		name  string
		frame string
		want  string
	}{
		{"negative", "Content-Length: -1\r\n\r\n", "Content-Length"},
		{"oversized", "Content-Length: 999999999999\r\n\r\n", "byte limit"},
		{"just over the cap", "Content-Length: 67108865\r\n\r\n", "byte limit"},
		{"missing", "X-Nothing: 1\r\n\r\n", "Content-Length"},
		{"malformed", "Content-Length: abc\r\n\r\n", "malformed Content-Length"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// The old readMessage allocated make([]byte, length) before
			// checking anything: a negative length panicked outright and an
			// oversized one tried to allocate it. It must return an error.
			body, err := readMessage(bufio.NewReader(strings.NewReader(c.frame)))
			if err == nil {
				t.Fatalf("readMessage accepted %q and returned %d bytes", c.frame, len(body))
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error = %q, want it to mention %q", err, c.want)
			}
		})
	}
}

func TestReadMessageMatchesContentLengthCaseInsensitively(t *testing.T) {
	body, err := readMessage(bufio.NewReader(strings.NewReader("content-length: 5\r\n\r\nhello")))
	if err != nil {
		t.Fatalf("readMessage: %v", err)
	}
	if string(body) != "hello" {
		t.Fatalf("body = %q", body)
	}
}

// rpcServer runs one request/response exchange with a canned reply built from
// the request's raw id.
func rpcServer(t *testing.T, in io.Reader, out io.Writer, reply func(id string) string) {
	t.Helper()
	r := bufio.NewReader(in)
	msg, err := readMessage(r)
	if err != nil {
		return
	}
	var req struct {
		ID json.RawMessage `json:"id"`
	}
	if json.Unmarshal(msg, &req) != nil {
		return
	}
	_ = writeMessage(out, []byte(reply(string(req.ID))))
}

func newRPCClient(t *testing.T, reply func(id string) string) *Client {
	t.Helper()
	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()
	go rpcServer(t, c2sR, s2cW, reply)
	c := newClient(c2sW, s2cR)
	t.Cleanup(func() {
		c.Close()
		_ = c2sW.Close()
		_ = s2cW.Close()
	})
	return c
}

func TestClientRequestPropagatesJSONRPCError(t *testing.T) {
	c := newRPCClient(t, func(id string) string {
		return `{"jsonrpc":"2.0","id":` + id + `,"error":{"code":-32601,"message":"method not found"}}`
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := c.Request(ctx, "textDocument/hover", map[string]any{})
	if err == nil {
		t.Fatal("Request reported success for a JSON-RPC error response")
	}
	if !strings.Contains(err.Error(), "method not found") {
		t.Fatalf("error = %q, want the server's message", err)
	}
}

func TestClientRequestCleansPendingOnWriteError(t *testing.T) {
	s2cR, s2cW := io.Pipe()
	defer s2cW.Close()
	c := newClient(errWriter{err: errors.New("broken pipe")}, s2cR)
	defer c.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := c.Request(ctx, "initialize", map[string]any{}); err == nil {
		t.Fatal("Request reported success after a write error")
	}
	c.mu.Lock()
	n := len(c.pending)
	c.mu.Unlock()
	if n != 0 {
		t.Fatalf("pending has %d entries after a failed write, want 0", n)
	}
}

func TestReadLoopServerRequestDoesNotDeadlockPipe(t *testing.T) {
	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		r := bufio.NewReader(c2sR)
		msg, err := readMessage(r)
		if err != nil {
			return
		}
		var req struct {
			ID json.RawMessage `json:"id"`
		}
		if json.Unmarshal(msg, &req) != nil {
			return
		}
		// A server-to-client request, then the response to the client's own
		// request. The server then stops reading its stdin, so the client's
		// answer to the server request blocks forever. readLoop must still
		// deliver the response: if answering happened inline, the loop would
		// be stuck in the blocked write and the client request would hang.
		_ = writeMessage(s2cW, []byte(`{"jsonrpc":"2.0","id":99,"method":"window/workDoneProgress/create","params":{"token":"t"}}`))
		_ = writeMessage(s2cW, []byte(`{"jsonrpc":"2.0","id":`+string(req.ID)+`,"result":{"ok":true}}`))
	}()

	c := newClient(c2sW, s2cR)
	t.Cleanup(func() {
		c.Close()
		_ = c2sW.Close()
		_ = s2cW.Close()
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	raw, err := c.Request(ctx, "initialize", map[string]any{})
	if err != nil {
		t.Fatalf("Request did not complete while a server request was blocked: %v", err)
	}
	if !strings.Contains(string(raw), `"ok":true`) {
		t.Fatalf("result = %s", raw)
	}
	wg.Wait()
}

func TestClientDiagnosticsReturnsCopy(t *testing.T) {
	c := newClient(errWriter{err: errors.New("x")}, io.LimitReader(strings.NewReader(""), 0))
	defer c.Close()
	c.diagMu.Lock()
	c.diags["file:///a.go"] = []Diagnostic{{Message: "boom", Severity: 1}}
	c.diagMu.Unlock()

	got := c.Diagnostics("file:///a.go")
	got[0].Message = "mutated"
	if again := c.Diagnostics("file:///a.go"); again[0].Message != "boom" {
		t.Fatalf("Diagnostics handed out its internal slice: %q", again[0].Message)
	}
}
