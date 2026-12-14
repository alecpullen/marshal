package bridge

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// bigItems is a factory-items-shaped document: many repetitive objects, as the
// Floor's first request is.
func bigItems(n int) []byte {
	rng := rand.New(rand.NewSource(1))
	items := make([]map[string]any, n)
	for i := range items {
		items[i] = map[string]any{
			"id":      fmt.Sprintf("item-%04d", i),
			"title":   "Implement the thing that the plan describes in some detail",
			"state":   "running",
			"project": "/Users/someone/projects/marshal",
			"stages":  []string{"plan", "implement", "review", "gate", "merge"},
			"journal": journalLines(rng, 40),
		}
	}
	b, _ := json.Marshal(map[string]any{"items": items})
	return b
}

// journalLines is prose-like text with varied words and hashes, so the fixture
// compresses as real journals do rather than as a repeated sentence would.
func journalLines(rng *rand.Rand, n int) string {
	words := []string{"implementer", "reviewer", "gate", "merge", "plan", "task", "commit", "turn", "tool", "diff", "retry", "queued", "passed", "failed", "checks", "branch", "worktree", "session"}
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "%s %s %s %016x %d\n", words[rng.Intn(len(words))], words[rng.Intn(len(words))], words[rng.Intn(len(words))], rng.Uint64(), rng.Intn(100000))
	}
	return b.String()
}

// rawGet issues a GET that sets its own Accept-Encoding, so the client does not
// decompress and the test sees the bytes on the wire.
func rawGet(t *testing.T, url, acceptEncoding string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if acceptEncoding != "" {
		req.Header.Set("Accept-Encoding", acceptEncoding)
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func TestAPIJSONIsGzippedWhenAsked(t *testing.T) {
	doc := bigItems(115)
	h := gzipAPI(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", fmt.Sprint(len(doc)))
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write(doc)
	}))
	hs := httptest.NewServer(h)
	defer hs.Close()

	resp := rawGet(t, hs.URL+"/api/factory/items", "gzip")
	wire, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, want the handler's 201", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", got)
	}
	if got := resp.Header.Get("Vary"); got != "Accept-Encoding" {
		t.Fatalf("Vary = %q, want Accept-Encoding", got)
	}
	if got := resp.Header.Get("Content-Length"); got != "" && got != fmt.Sprint(len(wire)) {
		t.Fatalf("Content-Length = %q survived compression of a %d byte body", got, len(wire))
	}
	zr, err := gzip.NewReader(bytes.NewReader(wire))
	if err != nil {
		t.Fatalf("the body is not gzip: %v", err)
	}
	plain, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(plain, doc) {
		t.Fatalf("the body differs after decompression: %d bytes, want %d", len(plain), len(doc))
	}
	t.Logf("factory items fixture: %d bytes plain, %d bytes gzip (%.1f%%)", len(doc), len(wire), 100*float64(len(wire))/float64(len(doc)))
	if len(wire) >= len(doc)/2 {
		t.Errorf("gzip left %d of %d bytes", len(wire), len(doc))
	}

	// The client that sets nothing itself still gets a plain body decoded for
	// it, which is what Go's own clients of the socket and tunnels do.
	plainResp, err := http.Get(hs.URL + "/api/factory/items")
	if err != nil {
		t.Fatal(err)
	}
	defer plainResp.Body.Close()
	got, _ := io.ReadAll(plainResp.Body)
	if !bytes.Equal(got, doc) {
		t.Fatalf("a default Go client read %d bytes, want %d", len(got), len(doc))
	}
}

func TestAPIJSONIsPlainWhenNotAsked(t *testing.T) {
	doc := bigItems(3)
	h := gzipAPI(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(doc)
	}))
	hs := httptest.NewServer(h)
	defer hs.Close()

	for _, accept := range []string{"", "identity", "gzip;q=0", "br"} {
		resp := rawGet(t, hs.URL+"/api/x", accept)
		if accept == "" {
			// The raw transport sends no header at all when none is set.
			if resp.Request.Header.Get("Accept-Encoding") != "" {
				t.Fatalf("test sent Accept-Encoding")
			}
		}
		body, _ := io.ReadAll(resp.Body)
		if resp.Header.Get("Content-Encoding") != "" || !bytes.Equal(body, doc) {
			t.Errorf("Accept-Encoding %q: Content-Encoding %q, %d bytes; want a plain body", accept, resp.Header.Get("Content-Encoding"), len(body))
		}
	}
}

func TestAPIGzipLeavesOtherResponsesAlone(t *testing.T) {
	h := gzipAPI(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/encoded":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Encoding", "br")
			_, _ = io.WriteString(w, "already encoded")
		case "/api/text":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "plain text")
		case "/api/empty":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNoContent)
		case "/other/json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"outside":"the api"}`)
		}
	}))
	hs := httptest.NewServer(h)
	defer hs.Close()
	for path, want := range map[string]string{
		"/api/encoded": "br",
		"/api/text":    "",
		"/api/empty":   "",
		"/other/json":  "",
	} {
		resp := rawGet(t, hs.URL+path, "gzip")
		_, _ = io.Copy(io.Discard, resp.Body)
		if got := resp.Header.Get("Content-Encoding"); got != want {
			t.Errorf("%s: Content-Encoding = %q, want %q", path, got, want)
		}
	}
}

// A flush writes a gzip block boundary, so an incrementally flushed JSON body
// reaches the client before the handler returns.
func TestAPIGzipKeepsAFlushedResponseStreaming(t *testing.T) {
	release := make(chan struct{})
	h := gzipAPI(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"first":true}`+"\n")
		w.(http.Flusher).Flush()
		<-release
		_, _ = io.WriteString(w, `{"second":true}`+"\n")
	}))
	hs := httptest.NewServer(h)
	defer hs.Close()

	resp := rawGet(t, hs.URL+"/api/stream", "gzip")
	if resp.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("Content-Encoding = %q", resp.Header.Get("Content-Encoding"))
	}
	zr, err := gzip.NewReader(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	line := make(chan string, 1)
	go func() {
		s, _ := bufio.NewReader(zr).ReadString('\n')
		line <- s
	}()
	select {
	case got := <-line:
		if got != `{"first":true}`+"\n" {
			t.Fatalf("first chunk = %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the flushed chunk did not arrive before the handler ended")
	}
	close(release)
}

func TestAPIEventStreamIsNotGzippedAndStreams(t *testing.T) {
	srv, _, l, _ := newTestServer(t)
	hs := httptest.NewServer(srv)
	t.Cleanup(hs.Close)

	resp := rawGet(t, hs.URL+"/api/events?sessionId=gz-s1", "gzip")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/events = %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Encoding"); got != "" {
		t.Fatalf("the event stream carries Content-Encoding %q", got)
	}
	if got := resp.Header.Get("Content-Type"); !strings.HasPrefix(got, "text/event-stream") {
		t.Fatalf("Content-Type = %q", got)
	}
	line := make(chan string, 1)
	go func() {
		s, _ := bufio.NewReader(resp.Body).ReadString('\n')
		line <- s
	}()
	select {
	case got := <-line:
		if !strings.HasPrefix(got, ": connected") {
			t.Fatalf("first line = %q, want the stream's greeting", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the stream's greeting did not arrive while the handler is still running")
	}
	eventually(t, "the stream's subscriber", func() bool { return l.Subscribers("gz-s1") == 1 })
}

func TestAPIGzipLetsAHandlerHijack(t *testing.T) {
	h := gzipAPI(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Errorf("Hijack: %v", err)
			return
		}
		defer conn.Close()
		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: test\r\n\r\nraw bytes")
		_ = rw.Flush()
	}))
	hs := httptest.NewServer(h)
	defer hs.Close()

	req, _ := http.NewRequest(http.MethodGet, hs.URL+"/api/projects/attach", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "test")
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("status = %d, want 101", resp.StatusCode)
	}
	if resp.Header.Get("Content-Encoding") != "" {
		t.Fatalf("an upgraded connection carries Content-Encoding %q", resp.Header.Get("Content-Encoding"))
	}
	rwc, ok := resp.Body.(io.ReadWriteCloser)
	if !ok {
		t.Fatalf("the upgraded body is %T, not a connection", resp.Body)
	}
	got := make([]byte, len("raw bytes"))
	if _, err := io.ReadFull(rwc, got); err != nil || string(got) != "raw bytes" {
		t.Fatalf("read %q, %v; want the hijacker's bytes untouched", got, err)
	}
}

// The web listener gzips a real API route, and the socket's handler, whose
// clients are on this machine, does not.
func TestWebListenerGzipsAPIAndTheSocketDoesNot(t *testing.T) {
	srv, _, _, _ := newTestServer(t)
	for name, tc := range map[string]struct {
		h    http.Handler
		want string
	}{
		"web listener": {srv, "gzip"},
		"socket":       {srv.SocketHandler(), ""},
	} {
		hs := httptest.NewServer(tc.h)
		resp := rawGet(t, hs.URL+"/api/config", "gzip")
		body, _ := io.ReadAll(resp.Body)
		hs.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: GET /api/config = %d %s", name, resp.StatusCode, body)
		}
		if got := resp.Header.Get("Content-Encoding"); got != tc.want {
			t.Errorf("%s: Content-Encoding = %q, want %q", name, got, tc.want)
		}
		if tc.want == "gzip" {
			zr, err := gzip.NewReader(bytes.NewReader(body))
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			plain, _ := io.ReadAll(zr)
			if !json.Valid(plain) {
				t.Errorf("%s: the decompressed body is not JSON: %q", name, plain)
			}
			if resp.Header.Get("Vary") != "Accept-Encoding" {
				t.Errorf("%s: Vary = %q", name, resp.Header.Get("Vary"))
			}
		}
	}
}
