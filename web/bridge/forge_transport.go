package bridge

import (
	"net/http"
	"time"
)

// HTTP/2 health checks for a connection that leaves this machine. Go sends
// every request to a host down the one HTTP/2 connection it holds, and does
// not notice when a network path is lost: a timed-out request leaves that
// connection in place, and Linux gives up on it only after about fifteen
// minutes of retransmission. Checking a quiet connection and closing one that
// cannot send turns that into seconds, because the next request then opens a
// fresh connection.
const (
	http2QuietCheck = 15 * time.Second // SendPingTimeout
	http2PingWait   = 10 * time.Second // PingTimeout
	http2WriteStall = 15 * time.Second // WriteByteTimeout
)

// forgeTransport is http.DefaultTransport's settings with HTTP/2 health checks,
// so a connection the network lost is closed instead of used until the kernel
// gives up on it.
func forgeTransport(quiet, ping, stall time.Duration) *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.HTTP2 = &http.HTTP2Config{
		SendPingTimeout:  quiet,
		PingTimeout:      ping,
		WriteByteTimeout: stall,
	}
	return tr
}
