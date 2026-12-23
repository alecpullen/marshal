package provider

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestDefaultClientHasHealthChecks pins the provider client to the health
// checks the spec asks for.
func TestDefaultClientHasHealthChecks(t *testing.T) {
	c := defaultHTTPClient()
	tr, ok := c.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport = %T, want *http.Transport", c.Transport)
	}
	if tr.HTTP2 == nil {
		t.Fatal("provider transport has no HTTP2 config")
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
	if tr.ResponseHeaderTimeout != 120*time.Second {
		t.Errorf("ResponseHeaderTimeout = %v, want 120s", tr.ResponseHeaderTimeout)
	}
}

// TestDefaultClientKeepsAThinkingStream: a stream that sends nothing for
// longer than the health check, on a healthy connection, is not cut — the
// model is thinking, and the server answers the pings while it works.
func TestDefaultClientKeepsAThinkingStream(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "thinking")
		w.(http.Flusher).Flush()
		time.Sleep(time.Second)
		io.WriteString(w, " answer")
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()

	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 120 * time.Second
	tr.HTTP2 = http2Health(200*time.Millisecond, 200*time.Millisecond, 200*time.Millisecond)
	tr.TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr}

	resp, err := client.Get(srv.URL)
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
}
