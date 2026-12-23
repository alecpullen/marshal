package provider

import (
	"net/http"
	"time"
)

// HTTP/2 health checks for the connections provider requests run on. A lost
// network path leaves an HTTP/2 connection open and unusable for as long as
// the kernel keeps retransmitting — about fifteen minutes — and Go sends every
// request to a host down the one connection it holds. Pinging a quiet
// connection and closing one that answers nothing turns that into seconds:
// the next request opens a fresh connection. A model that is thinking still
// answers pings, so a quiet but healthy stream is not cut.
const (
	http2QuietCheck = 15 * time.Second // SendPingTimeout
	http2PingWait   = 10 * time.Second // PingTimeout
	http2WriteStall = 15 * time.Second // WriteByteTimeout
)

// http2Health is the HTTP/2 health check a provider connection runs.
func http2Health(quiet, ping, stall time.Duration) *http.HTTP2Config {
	return &http.HTTP2Config{
		SendPingTimeout:  quiet,
		PingTimeout:      ping,
		WriteByteTimeout: stall,
	}
}

// defaultHTTPClient is the client used by every provider backend when no
// client is supplied via Options.HTTPClient.
//
// It starts from a clone of http.DefaultTransport so it inherits the tuned
// idle-connection pool and HTTP/2 settings, then bounds only the time to
// first response byte (ResponseHeaderTimeout) rather than the whole
// request. A request-level Timeout would also cap how long we keep reading
// a streaming body, so a legitimate long generation (e.g. a slow local
// Ollama model) would be truncated mid-stream. Overall cancellation is
// still governed by the caller's request context.
func defaultHTTPClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 120 * time.Second
	tr.HTTP2 = http2Health(http2QuietCheck, http2PingWait, http2WriteStall)
	return &http.Client{Transport: tr}
}
