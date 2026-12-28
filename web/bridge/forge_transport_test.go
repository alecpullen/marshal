package bridge

import (
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// tcpProxy forwards bytes to a target and can silently stop forwarding on the
// connections it already holds, leaving their sockets open — the way a lost
// network path behaves. Connections accepted after freeze() are forwarded
// normally.
type tcpProxy struct {
	ln     net.Listener
	target string

	mu    sync.Mutex
	conns int
	held  []*atomic.Bool // one flag per live connection
}

func newTCPProxy(t *testing.T, target string) *tcpProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	p := &tcpProxy{ln: ln, target: target}
	go p.serve()
	t.Cleanup(func() { ln.Close() })
	return p
}

func (p *tcpProxy) addr() string { return p.ln.Addr().String() }

func (p *tcpProxy) serve() {
	for {
		c, err := p.ln.Accept()
		if err != nil {
			return
		}
		frozen := new(atomic.Bool)
		p.mu.Lock()
		p.conns++
		p.held = append(p.held, frozen)
		p.mu.Unlock()
		go func() {
			defer c.Close()
			up, err := net.Dial("tcp", p.target)
			if err != nil {
				return
			}
			defer up.Close()
			var wg sync.WaitGroup
			wg.Add(2)
			go func() { defer wg.Done(); proxyRelay(c, up, frozen) }()
			go func() { defer wg.Done(); proxyRelay(up, c, frozen) }()
			wg.Wait()
		}()
	}
}

// relay copies a to b, dropping the bytes instead of forwarding them while the
// connection is frozen, and never closing either side.
func proxyRelay(a, b net.Conn, frozen *atomic.Bool) {
	buf := make([]byte, 4096)
	for {
		n, err := a.Read(buf)
		if n > 0 && !frozen.Load() {
			if _, werr := b.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// freeze stops forwarding on every connection accepted so far. New
// connections are unaffected.
func (p *tcpProxy) freeze() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, f := range p.held {
		f.Store(true)
	}
}

func (p *tcpProxy) connectionCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.conns
}

// healthProxyServer starts an HTTP/2 TLS test server behind a tcpProxy and
// returns the proxy and the client TLS config that trusts the server.
func healthProxyServer(t *testing.T, h http.Handler) (*tcpProxy, *tls.Config) {
	t.Helper()
	srv := httptest.NewUnstartedServer(h)
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.Close)

	base := srv.Client().Transport.(*http.Transport)
	proxy := newTCPProxy(t, srv.Listener.Addr().String())
	return proxy, base.TLSClientConfig.Clone()
}

// TestForgeTransportReplacesADeadConnection is the acceptance case from the
// spec: once the packets of a connection are silently dropped, the next
// request after the check succeeds on a new connection instead of sitting on
// the dead one.
func TestForgeTransportReplacesADeadConnection(t *testing.T) {
	proxy, tlsCfg := healthProxyServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "ok")
	}))

	tr := forgeTransport(200*time.Millisecond, 200*time.Millisecond, 200*time.Millisecond)
	tr.TLSClientConfig = tlsCfg
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	defer tr.CloseIdleConnections()

	url := "https://" + proxy.addr() + "/"
	first, err := client.Get(url)
	if err != nil {
		t.Fatalf("first request: %v", err)
	}
	io.Copy(io.Discard, first.Body)
	first.Body.Close()

	// The network path goes away without a FIN: the client's socket stays
	// open and anything written to it is lost.
	proxy.freeze()

	// Give the health check its quiet period and ping wait, plus margin, to
	// close the dead connection before the next request is made.
	time.Sleep(800 * time.Millisecond)

	start := time.Now()
	second, err := client.Get(url)
	if err != nil {
		t.Fatalf("second request after the network drop: %v", err)
	}
	io.Copy(io.Discard, second.Body)
	second.Body.Close()

	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("second request took %v, want well under 5s", elapsed)
	}
	if n := proxy.connectionCount(); n != 2 {
		t.Fatalf("proxy saw %d connections, want 2 (one dead, one fresh)", n)
	}
}

// TestForgeTransportKeepsAQuietStream: a stream that sends nothing for longer
// than the check, on a healthy connection, is answered by the server's pings
// and is not cut.
func TestForgeTransportKeepsAQuietStream(t *testing.T) {
	proxy, tlsCfg := healthProxyServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "thinking")
		w.(http.Flusher).Flush()
		time.Sleep(time.Second)
		io.WriteString(w, " answer")
	}))

	tr := forgeTransport(200*time.Millisecond, 200*time.Millisecond, 200*time.Millisecond)
	tr.TLSClientConfig = tlsCfg
	client := &http.Client{Transport: tr, Timeout: 10 * time.Second}
	defer tr.CloseIdleConnections()

	resp, err := client.Get("https://" + proxy.addr() + "/")
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if want := "thinking answer"; string(body) != want {
		t.Fatalf("body = %q, want %q", body, want)
	}
	if n := proxy.connectionCount(); n != 1 {
		t.Fatalf("proxy saw %d connections, want 1", n)
	}
}

// TestForgeClientHasHealthChecks pins the production client to the checks the
// spec asks for.
func TestForgeClientHasHealthChecks(t *testing.T) {
	conditional, ok := forgeHTTPClient.Transport.(*forgeConditional)
	if !ok {
		t.Fatalf("forgeHTTPClient.Transport = %T, want *forgeConditional", forgeHTTPClient.Transport)
	}
	tr, ok := conditional.next.(*http.Transport)
	if !ok {
		t.Fatalf("forgeConditional.next = %T, want *http.Transport", conditional.next)
	}
	if tr.HTTP2 == nil {
		t.Fatal("forgeHTTPClient transport has no HTTP2 config")
	}
	if tr.HTTP2.SendPingTimeout != http2QuietCheck {
		t.Errorf("SendPingTimeout = %v, want %v", tr.HTTP2.SendPingTimeout, http2QuietCheck)
	}
	if tr.HTTP2.PingTimeout != http2PingWait {
		t.Errorf("PingTimeout = %v, want %v", tr.HTTP2.PingTimeout, http2PingWait)
	}
	if tr.HTTP2.WriteByteTimeout != http2WriteStall {
		t.Errorf("WriteByteTimeout = %v, want %v", tr.HTTP2.WriteByteTimeout, http2WriteStall)
	}
	if forgeHTTPClient.Timeout != 30*time.Second {
		t.Errorf("forgeHTTPClient.Timeout = %v, want 30s", forgeHTTPClient.Timeout)
	}
}
