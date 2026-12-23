# Factory dead connection — implementation plan

**Goal:** the forge and model clients notice a dead HTTP/2 connection within about 25 seconds.
**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key:** `factory-dead-connection`
**Needs:** none.
**Authored against:** `main` at `afce89c3a`.

## Non-goals

- Request timeouts, retries and reconnect budgets.
- Clients that dial unix sockets or loopback.

## Assumptions (verified at the base)

- `web/bridge/forge.go` declares `var forgeHTTPClient = &http.Client{Timeout: 30 * time.Second}`, so it uses
  `http.DefaultTransport`.
- `internal/llm/provider/default_client.go` clones `http.DefaultTransport` into the providers' default client.
- `go.mod` says `go 1.26.1`. `http.Transport` has the field `HTTP2 *http.HTTP2Config`, with `SendPingTimeout`,
  `PingTimeout` and `WriteByteTimeout`. No other module is needed.
- `web/` is standard library only and cannot import `internal/`, so the settings are written once on each side.

## Contracts

```go
// The same three values on each side.
const (
	http2QuietCheck = 15 * time.Second // SendPingTimeout
	http2PingWait   = 10 * time.Second // PingTimeout
	http2WriteStall = 15 * time.Second // WriteByteTimeout
)

// web/bridge/forge_transport.go
// forgeTransport is http.DefaultTransport's settings with HTTP/2 health checks,
// so a connection the network lost is closed instead of used until the kernel
// gives up on it.
func forgeTransport(quiet, ping, stall time.Duration) *http.Transport

// internal/llm/provider/default_client.go
// http2Health is the HTTP/2 health check a provider connection runs.
func http2Health(quiet, ping, stall time.Duration) *http.HTTP2Config
```

## Task 1: the forge client

**Goal:** a dead GitHub connection is replaced.

**Files:** `web/bridge/forge_transport.go` (new), `web/bridge/forge_transport_test.go` (new), `web/bridge/forge.go`.

**Steps:**

1. Write `forgeTransport`: clone `http.DefaultTransport`, and set `HTTP2` from the arguments.
2. Give `forgeHTTPClient` that transport with the three constants. Its 30 second timeout stays.

**Tests**, against `httptest.NewUnstartedServer` with `EnableHTTP2` and `StartTLS`, reached through a small TCP proxy
in the test that can stop forwarding bytes without closing. Use timeouts of 200 milliseconds:

- `TestForgeTransportReplacesADeadConnection`: one request succeeds. The proxy then stops forwarding on that
  connection and accepts new ones. A request succeeds within five seconds, and the proxy has seen two connections.
- `TestForgeTransportKeepsAQuietStream`: a handler that waits one second before it answers is not cut, and the proxy
  has seen one connection.
- `TestForgeClientHasHealthChecks`: `forgeHTTPClient`'s transport carries the three constants.

**Verify:** `go test ./web/bridge -run 'ForgeTransport|ForgeClient' -count=1` passes.

## Task 2: the model providers

**Goal:** provider connections run the same check.

**Files:** `internal/llm/provider/default_client.go`, `internal/llm/provider/default_client_test.go` (create it if it
is not there).

**Steps:**

1. Write `http2Health`, and set it on the cloned transport beside the settings already there.

**Tests:**

- `TestDefaultClientHasHealthChecks`: the transport carries the three constants.
- `TestDefaultClientKeepsAThinkingStream`: a handler that sends headers, waits longer than a shortened check and then
  sends a body is read to the end.

**Verify:** `go test ./internal/llm/provider -run DefaultClient -count=1` passes.

## Final verification

```bash
gofmt -l internal web | (! grep .)
go vet ./web/... ./internal/llm/...
go test ./web/bridge ./internal/llm/provider -count=1
```
