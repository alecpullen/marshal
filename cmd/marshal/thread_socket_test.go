package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// threadSocketListener scripts a thread tool server: it accepts connections,
// reads one line each, and answers a request with an empty tools list.
type threadSocketListener struct {
	path string
	ln   net.Listener
}

func startThreadSocket(t *testing.T) *threadSocketListener {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatalf("make private dir: %v", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("chmod private dir: %v", err)
	}
	path := filepath.Join(dir, "tools.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	l := &threadSocketListener{path: path, ln: ln}
	go l.serve()
	return l
}

func (l *threadSocketListener) serve() {
	for {
		conn, err := l.ln.Accept()
		if err != nil {
			return
		}
		go func() {
			defer conn.Close()
			_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
			line, err := bufio.NewReader(conn).ReadString('\n')
			if err != nil {
				return
			}
			var request struct {
				ID json.RawMessage `json:"id"`
			}
			if err := json.Unmarshal([]byte(line), &request); err != nil {
				return
			}
			if len(bytes.TrimSpace(request.ID)) == 0 {
				return
			}
			answer, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0",
				"id":      request.ID,
				"result":  map[string]any{"tools": []any{map[string]any{"name": "file_read"}}},
			})
			_, _ = conn.Write(append(answer, '\n'))
		}()
	}
}

func TestThreadSocketRelay(t *testing.T) {
	l := startThreadSocket(t)
	const line = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`

	var stdout, stderr bytes.Buffer
	err := runMCP(context.Background(), []string{"--thread-socket", l.path},
		strings.NewReader(line+"\n"), &stdout, &stderr)
	if err != nil {
		t.Fatalf("runMCP: %v\nstderr: %s", err, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want nothing", stderr.String())
	}
	const want = `{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"file_read"}]}}` + "\n"
	if got := strings.TrimSpace(stdout.String()); got != "" {
		var decoded map[string]any
		if err := json.Unmarshal([]byte(got), &decoded); err != nil {
			t.Fatalf("decode stdout %q: %v", got, err)
		}
		var wantDecoded map[string]any
		if err := json.Unmarshal([]byte(strings.TrimSpace(want)), &wantDecoded); err != nil {
			t.Fatalf("decode want: %v", err)
		}
		if !reflect.DeepEqual(decoded, wantDecoded) {
			t.Fatalf("stdout = %q, want %q", stdout.String(), want)
		}
	} else {
		t.Fatalf("stdout = %q, want %q", stdout.String(), want)
	}
	if strings.Count(stdout.String(), "\n") != 1 {
		t.Fatalf("stdout = %q, want exactly one line", stdout.String())
	}
}

func TestThreadSocketTakesNoCredential(t *testing.T) {
	t.Run("with a credential file", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		err := runMCP(context.Background(), []string{
			"--thread-socket", "/tmp/thread/tools.sock",
			"--credential-file", mcpCredentialFile(t, "cred-1"),
		}, strings.NewReader(""), &stdout, &stderr)
		if err == nil || !strings.Contains(err.Error(), "--thread-socket cannot be used") {
			t.Fatalf("runMCP = %v, want --thread-socket refused with a credential file", err)
		}
	})
	t.Run("with the daemon socket", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		err := runMCP(context.Background(), []string{
			"--thread-socket", "/tmp/thread/tools.sock",
			"--socket", "/run/marshal/marshal.sock",
		}, strings.NewReader(""), &stdout, &stderr)
		if err == nil || !strings.Contains(err.Error(), "--thread-socket cannot be used") {
			t.Fatalf("runMCP = %v, want --thread-socket refused with --socket", err)
		}
	})
}
