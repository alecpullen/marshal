package bridge

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// reportHosts gives s the tunnel helper's report, through the route the helper
// itself uses (one-daemon D7).
func reportHosts(t *testing.T, s *Server, hosts ...contract.DaemonHost) {
	t.Helper()
	body, err := json.Marshal(contract.DaemonHostsReport{Hosts: hosts})
	if err != nil {
		t.Fatalf("marshal the hosts report: %v", err)
	}
	req := httptest.NewRequest(http.MethodPut, daemonHostsPath, bytes.NewReader(body))
	rec := httptest.NewRecorder()
	s.SocketHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("%s = %d, body = %s, want 204", daemonHostsPath, rec.Code, rec.Body.String())
	}
}

// tunnelRequest is one request as a host read it: what it addressed and the
// headers that crossed the hop.
type tunnelRequest struct {
	method string
	path   string
	query  string
	header http.Header
}

// fakeTunnel is a host's end of a tunnel: an http.Server on a unix socket in a
// short temporary directory, recording what it is sent and answering through h
// (one-daemon D10).
//
// A request the daemon makes to learn who the host is is recorded on probes,
// not on seen: it is the daemon asking after its peer, not a caller's request
// carried down the tunnel, and a test asserting what a forward sent must not
// see it (hostidentity.go).
type fakeTunnel struct {
	socket string
	seen   chan tunnelRequest
	probes chan tunnelRequest
}

// newFakeTunnel serves h on a unix socket and records every request it is sent.
// The directory is short because a unix socket path is bounded and a test's
// temporary directory can be long.
func newFakeTunnel(t *testing.T, h http.Handler) *fakeTunnel {
	t.Helper()
	dir, err := os.MkdirTemp("", "fwd")
	if err != nil {
		t.Fatalf("make the tunnel's directory: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "t.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("listen on %s: %v", socket, err)
	}
	f := &fakeTunnel{socket: socket, seen: make(chan tunnelRequest, 8), probes: make(chan tunnelRequest, 8)}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record := f.seen
		if r.Method == http.MethodGet && r.URL.Path == "/api/daemon" && r.URL.RawQuery == "" {
			record = f.probes
		}
		select {
		case record <- tunnelRequest{
			method: r.Method,
			path:   r.URL.Path,
			query:  r.URL.RawQuery,
			header: r.Header.Clone(),
		}:
		default:
		}
		h.ServeHTTP(w, r)
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return f
}

// okTunnel is a host that answers every forwarded request the same way.
func okTunnel() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
}

// next is the next request the tunnel was sent.
func (f *fakeTunnel) next(t *testing.T) tunnelRequest {
	t.Helper()
	select {
	case got := <-f.seen:
		return got
	case <-time.After(2 * time.Second):
		t.Fatal("the forward did not reach the host's socket")
		return tunnelRequest{}
	}
}

// nothing fails when the tunnel was sent anything: a refused forward never
// leaves this machine's side.
func (f *fakeTunnel) nothing(t *testing.T) {
	t.Helper()
	select {
	case got := <-f.seen:
		t.Fatalf("the host's socket was sent %s %s, want nothing", got.method, got.path)
	case <-time.After(200 * time.Millisecond):
	}
}

// liveHost is the report entry for a tunnel at socket that is answering now.
func liveHost(name, socket string) contract.DaemonHost {
	return contract.DaemonHost{
		Name:   name,
		SSH:    "me@" + name,
		State:  contract.HostLive,
		Socket: socket,
		Since:  time.Now().UnixMilli(),
	}
}

// TestTheHostsRouteListsTheReport: GET /api/hosts answers the hosts the tunnel
// helper last reported, sorted by name (D10).
func TestTheHostsRouteListsTheReport(t *testing.T) {
	s := NewServer(testFleet(t))
	reportHosts(t, s,
		contract.DaemonHost{Name: "workshop", SSH: "me@workshop", State: contract.HostDown, Socket: "/tmp/workshop.sock", LastError: "ssh: connect: refused"},
		liveHost("box", "/tmp/box.sock"),
	)

	rec := doReq(t, s, http.MethodGet, hostsPath, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s = %d, body = %s, want 200", hostsPath, rec.Code, rec.Body.String())
	}
	var got contract.HostList
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	if len(got.Hosts) != 2 {
		t.Fatalf("%s names %d hosts, body = %s, want the two reported", hostsPath, len(got.Hosts), rec.Body.String())
	}
	if got.Hosts[0].Name != "box" || got.Hosts[1].Name != "workshop" {
		t.Fatalf("%s names %q then %q, want box then workshop", hostsPath, got.Hosts[0].Name, got.Hosts[1].Name)
	}
	if got.Hosts[0].State != contract.HostLive || got.Hosts[1].State != contract.HostDown {
		t.Fatalf("%s reports %q and %q, want each host's own state", hostsPath, got.Hosts[0].State, got.Hosts[1].State)
	}
	if got.Hosts[1].LastError != "ssh: connect: refused" {
		t.Fatalf("workshop's lastError = %q, want the helper's", got.Hosts[1].LastError)
	}
}

// TestTheHostsRouteIsEmptyWithoutAReport: a daemon whose helper has said
// nothing lists no host, and says so as an empty list rather than null (D10).
// The answer still names the preview reach the caller has and the host
// operations this daemon serves, so a published Studio can ask before it
// offers either.
func TestTheHostsRouteIsEmptyWithoutAReport(t *testing.T) {
	s := NewServer(testFleet(t))
	rec := doReq(t, s, http.MethodGet, hostsPath, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s = %d, body = %s, want 200", hostsPath, rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"hosts":[]`) {
		t.Fatalf("%s = %s, want an empty hosts list", hostsPath, rec.Body.String())
	}
	var got contract.HostList
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	if got.Preview == nil {
		t.Fatalf("%s names no preview reach: %s", hostsPath, rec.Body.String())
	}
	for _, want := range []string{
		contract.CapabilityHostProblem,
		contract.CapabilityHostEnrollment,
		contract.CapabilityPreviewCapability,
	} {
		if !slices.Contains(got.Capabilities, want) {
			t.Fatalf("%s advertises %v, want %q among them", hostsPath, got.Capabilities, want)
		}
	}
}

// trimJSON is a body without its surrounding whitespace, so an encoder's
// trailing newline does not decide a test.
func trimJSON(body string) string {
	return string(bytes.TrimSpace([]byte(body)))
}

// TestAForwardReachesTheHostsSocket: /api/hosts/box/api/agents?x=1 reaches the
// host's tunnel socket as /api/agents?x=1, and the host's answer comes back
// unchanged (D10).
func TestAForwardReachesTheHostsSocket(t *testing.T) {
	s := NewServer(testFleet(t))
	tunnel := newFakeTunnel(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusTeapot, map[string]string{"from": "box"})
	}))
	reportHosts(t, s, liveHost("box", tunnel.socket))

	rec := doReq(t, s, http.MethodGet, hostForwardPrefix+"box/api/agents?x=1", nil, nil)
	if rec.Code != http.StatusTeapot {
		t.Fatalf("the forward = %d, body = %s, want the host's own 418", rec.Code, rec.Body.String())
	}
	if body := trimJSON(rec.Body.String()); body != `{"from":"box"}` {
		t.Fatalf("the forward answered %s, want the host's own body", body)
	}
	seen := tunnel.next(t)
	if seen.method != http.MethodGet || seen.path != "/api/agents" || seen.query != "x=1" {
		t.Fatalf("the host was sent %s %s?%s, want GET /api/agents?x=1", seen.method, seen.path, seen.query)
	}
}

// TestAForwardToAnUnknownHostIs404: a name the helper does not report is no
// host this daemon reaches, and is named as such (D10).
func TestAForwardToAnUnknownHostIs404(t *testing.T) {
	s := NewServer(testFleet(t))
	rec := doReq(t, s, http.MethodGet, hostForwardPrefix+"gamma/api/agents", nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("a forward to gamma = %d, body = %s, want 404", rec.Code, rec.Body.String())
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	if body["error"] != "no host gamma" {
		t.Fatalf("body = %q, want \"no host gamma\"", rec.Body.String())
	}
}

// TestAForwardToAHostThatIsDownIs503: a host whose tunnel is not up cannot
// carry the request, and the answer names its state and why it last failed
// (D10).
func TestAForwardToAHostThatIsDownIs503(t *testing.T) {
	s := NewServer(testFleet(t))
	reportHosts(t, s, contract.DaemonHost{
		Name:      "box",
		SSH:       "me@box",
		State:     contract.HostDown,
		Socket:    "/tmp/box.sock",
		LastError: "ssh: connect to host box port 22: Connection refused",
		Since:     time.Now().UnixMilli(),
	})

	rec := doReq(t, s, http.MethodGet, hostForwardPrefix+"box/api/agents", nil, nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("a forward to a host that is down = %d, body = %s, want 503", rec.Code, rec.Body.String())
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	want := "box is down: ssh: connect to host box port 22: Connection refused"
	if body["error"] != want {
		t.Fatalf("body = %q, want %q", body["error"], want)
	}
}

// TestAForwardRefusesTheSocketOnlyRoutes: a route only the socket serves is not
// reached through a tunnel either, and the host is sent nothing (D10).
func TestAForwardRefusesTheSocketOnlyRoutes(t *testing.T) {
	s := NewServer(testFleet(t))
	tunnel := newFakeTunnel(t, okTunnel())
	reportHosts(t, s, liveHost("box", tunnel.socket))

	for _, path := range []string{
		attachPath,
		pinPath,
		daemonRestartPath,
		daemonHostsPath,
		marshalEnrollPath,
		agentAttachPrefix + "a1" + agentAttachSuffix,
	} {
		rec := doReq(t, s, http.MethodGet, hostForwardPrefix+"box"+path, nil, nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("a forward to %s = %d, body = %s, want 404", path, rec.Code, rec.Body.String())
		}
	}
	tunnel.nothing(t)
}

// TestAForwardDoesNotChain: a forward carries the host's API and never the
// hosts route, so /api/hosts/x/api/hosts/... is not a route at all (D10).
func TestAForwardDoesNotChain(t *testing.T) {
	s := NewServer(testFleet(t))
	tunnel := newFakeTunnel(t, okTunnel())
	reportHosts(t, s, liveHost("box", tunnel.socket))

	for _, path := range []string{
		hostForwardPrefix + "box/api/hosts/x/api/agents",
		hostForwardPrefix + "box/api/relay/hosts",
		hostForwardPrefix + "box/health",
		hostForwardPrefix + "box/api",
	} {
		rec := doReq(t, s, http.MethodGet, path, nil, nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s = %d, body = %s, want 404", path, rec.Code, rec.Body.String())
		}
	}
	tunnel.nothing(t)
}

// TestAForwardCarriesTheHostsRoute: splitForward refuses the api/hosts/
// prefix, not the bare path, so /api/hosts/box/api/hosts is the host's own
// host report — a route on the set the forward carries — and reaches it as
// /api/hosts. Only a path below the api/hosts/ prefix would chain (D10).
func TestAForwardCarriesTheHostsRoute(t *testing.T) {
	s := NewServer(testFleet(t))
	tunnel := newFakeTunnel(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"from": "box"})
	}))
	reportHosts(t, s, liveHost("box", tunnel.socket))

	rec := doReq(t, s, http.MethodGet, hostForwardPrefix+"box/api/hosts", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("the forward = %d, body = %s, want the host's own 200", rec.Code, rec.Body.String())
	}
	if body := trimJSON(rec.Body.String()); body != `{"from":"box"}` {
		t.Fatalf("the forward answered %s, want the host's own body", body)
	}
	seen := tunnel.next(t)
	if seen.method != http.MethodGet || seen.path != "/api/hosts" || seen.query != "" {
		t.Fatalf("the host was sent %s %s?%s, want GET /api/hosts", seen.method, seen.path, seen.query)
	}
}

// TestAForwardDropsTheCallersCredentials: the caller's bearer value and cookie
// stop at this daemon; the host's own socket needs neither (D10).
func TestAForwardDropsTheCallersCredentials(t *testing.T) {
	s := NewServer(testFleet(t))
	tunnel := newFakeTunnel(t, okTunnel())
	reportHosts(t, s, liveHost("box", tunnel.socket))

	rec := doReq(t, s, http.MethodGet, hostForwardPrefix+"box/api/agents", nil, map[string]string{
		"Authorization": "Bearer caller-secret",
		"Cookie":        "session=abc",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("the forward = %d, body = %s, want 200", rec.Code, rec.Body.String())
	}
	seen := tunnel.next(t)
	if got := seen.header.Get("Authorization"); got != "" {
		t.Fatalf("the hop carried Authorization: %q", got)
	}
	if got := seen.header.Get("Cookie"); got != "" {
		t.Fatalf("the hop carried Cookie: %q", got)
	}
}

// TestTheForwardNamesTheHostsPreviewPort: a request carried to a host that
// serves previews names the origin this machine reaches that host's preview
// listener through, in the one form the tunnel provides; the caller's own
// header stops here (one-daemon open question 1).
func TestTheForwardNamesTheHostsPreviewPort(t *testing.T) {
	s := NewServer(testFleet(t))
	tunnel := newFakeTunnel(t, okTunnel())
	host := liveHost("box", tunnel.socket)
	host.PreviewPort = 54400
	reportHosts(t, s, host)

	rec := doReq(t, s, http.MethodGet, hostForwardPrefix+"box/api/agents", nil, map[string]string{
		contract.PreviewOriginHeader: "http://elsewhere:9999",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("the forward = %d, body = %s, want 200", rec.Code, rec.Body.String())
	}
	seen := tunnel.next(t)
	if got := seen.header.Values(contract.PreviewOriginHeader); len(got) != 1 || got[0] != "http://localhost:54400" {
		t.Fatalf("the hop carried %q, want exactly http://localhost:54400", got)
	}
}

// TestTheForwardSendsNoPreviewOriginWithoutAPort: a host that serves no
// previews is named no origin, and the caller's own is dropped rather than
// passed on.
func TestTheForwardSendsNoPreviewOriginWithoutAPort(t *testing.T) {
	s := NewServer(testFleet(t))
	tunnel := newFakeTunnel(t, okTunnel())
	reportHosts(t, s, liveHost("box", tunnel.socket))

	rec := doReq(t, s, http.MethodGet, hostForwardPrefix+"box/api/agents", nil, map[string]string{
		contract.PreviewOriginHeader: "http://elsewhere:9999",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("the forward = %d, body = %s, want 200", rec.Code, rec.Body.String())
	}
	seen := tunnel.next(t)
	if got := seen.header.Values(contract.PreviewOriginHeader); len(got) != 0 {
		t.Fatalf("the hop carried %q, want no preview origin", got)
	}
}

// TestAForwardFromThisMachineNamesThePreviewPort: a request from this machine
// names the host's own preview port, which the tunnel carries — whatever
// preview_url hands a caller behind the proxy (one-daemon open question 1).
func TestAForwardFromThisMachineNamesThePreviewPort(t *testing.T) {
	s := NewServer(testFleet(t))
	if err := s.SetPreviewURL("https://p{token}.preview.example.com"); err != nil {
		t.Fatal(err)
	}
	tunnel := newFakeTunnel(t, okTunnel())
	host := liveHost("box", tunnel.socket)
	host.PreviewPort = 54400
	reportHosts(t, s, host)

	rec := doReq(t, s, http.MethodGet, hostForwardPrefix+"box/api/agents", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("the forward = %d, body = %s, want 200", rec.Code, rec.Body.String())
	}
	seen := tunnel.next(t)
	if got := seen.header.Values(contract.PreviewOriginHeader); len(got) != 1 || got[0] != "http://localhost:54400" {
		t.Fatalf("the hop carried %q, want exactly http://localhost:54400", got)
	}
}

// TestAForwardFromTheProxyNamesThePreviewURL: a request that came through the
// proxy is given this daemon's preview_url as the way back to the host's
// previews, template and all (one-daemon open question 1).
func TestAForwardFromTheProxyNamesThePreviewURL(t *testing.T) {
	s := NewServer(testFleet(t), "https://studio.example.com")
	if err := s.SetPreviewURL("https://p{token}.preview.example.com"); err != nil {
		t.Fatal(err)
	}
	tunnel := newFakeTunnel(t, okTunnel())
	host := liveHost("box", tunnel.socket)
	host.PreviewPort = 54400
	reportHosts(t, s, host)

	req := httptest.NewRequest(http.MethodGet, hostForwardPrefix+"box/api/agents", nil)
	req.Host = "studio.example.com"
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("the forward = %d, body = %s, want 200", rec.Code, rec.Body.String())
	}
	seen := tunnel.next(t)
	if got := seen.header.Values(contract.PreviewOriginHeader); len(got) != 1 || got[0] != "https://p{token}.preview.example.com" {
		t.Fatalf("the hop carried %q, want exactly the template preview_url", got)
	}
}

// TestAProxiedPreviewWithoutAnOriginIsRefusedBeforeTheHostMints: a caller
// behind the proxy, with no public preview origin configured, would be handed
// this machine's own loopback port — a link that opens nowhere else. The
// forward refuses before the host issues one, and says what to set up
// (plan 2, task 2).
func TestAProxiedPreviewWithoutAnOriginIsRefusedBeforeTheHostMints(t *testing.T) {
	s := NewServer(testFleet(t), "https://studio.example.com")
	s.SetPreviewPort(9911)
	tunnel := newFakeTunnel(t, okTunnel())
	host := liveHost("box", tunnel.socket)
	host.PreviewPort = 54400
	reportHosts(t, s, host)

	rec := forwardPreviewIssue(t, s, "studio.example.com", "a1", 3000)
	if rec.Code != http.StatusConflict {
		t.Fatalf("the forward = %d, body = %s, want 409", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "preview_url") {
		t.Fatalf("body = %s, want the setup action", rec.Body.String())
	}
	tunnel.nothing(t)
}

// TestAProxiedPreviewWithAnOriginStillReachesTheHost: with a public origin
// configured the forward is unchanged — the host issues the link and this
// daemon relays it (one-daemon open question 1).
func TestAProxiedPreviewWithAnOriginStillReachesTheHost(t *testing.T) {
	s := NewServer(testFleet(t), "https://studio.example.com")
	if err := s.SetPreviewURL("https://p{token}.preview.example.com"); err != nil {
		t.Fatal(err)
	}
	tunnel := newFakeTunnel(t, okTunnel())
	host := liveHost("box", tunnel.socket)
	host.PreviewPort = 54400
	reportHosts(t, s, host)

	if rec := forwardPreviewIssue(t, s, "studio.example.com", "a1", 3000); rec.Code != http.StatusOK {
		t.Fatalf("the forward = %d, body = %s, want the host's own 200", rec.Code, rec.Body.String())
	}
	seen := tunnel.next(t)
	if want := "/api/agents/a1/preview/3000"; seen.path != want {
		t.Fatalf("the host was sent %q, want %q", seen.path, want)
	}
}

// forwardPreviewIssue posts the preview-issue route through the forward, from
// the proxy, and returns the recorder.
func forwardPreviewIssue(t *testing.T, s *Server, host, agent string, port int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, hostForwardPrefix+"box/api/agents/"+agent+"/preview/"+strconv.Itoa(port), nil)
	req.Host = host
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

// TestAForwardedPreviewIsRecorded: the link a host issues through this daemon's
// preview_url is recorded against that host, under its token and its agent and
// port, and the caller gets the host's answer unchanged (one-daemon open
// question 1).
func TestAForwardedPreviewIsRecorded(t *testing.T) {
	s := NewServer(testFleet(t), "https://studio.example.com")
	if err := s.SetPreviewURL("https://p{token}.preview.example.com"); err != nil {
		t.Fatal(err)
	}
	tok := strings.Repeat("ab", 24)
	issued := "https://p" + tok + ".preview.example.com/preview/a1/3000/"
	answer := `{"url":"` + issued + `"}`
	tunnel := newFakeTunnel(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, answer)
	}))
	host := liveHost("box", tunnel.socket)
	host.PreviewPort = 54400
	reportHosts(t, s, host)

	rec := forwardPreviewIssue(t, s, "studio.example.com", "a1", 3000)
	if rec.Code != http.StatusOK {
		t.Fatalf("the forwarded issue = %d, body = %s, want 200", rec.Code, rec.Body.String())
	}
	seen := tunnel.next(t)
	if seen.method != http.MethodPost || seen.path != "/api/agents/a1/preview/3000" {
		t.Fatalf("the host was sent %s %s, want the issue route", seen.method, seen.path)
	}
	if got := rec.Body.String(); got != answer {
		t.Fatalf("the caller got %q, want the host's own answer %q", got, answer)
	}
	if got, want := rec.Header().Get("Content-Length"), strconv.Itoa(len(answer)); got != want {
		t.Fatalf("Content-Length = %q, want %q: the recorded response is not re-framed", got, want)
	}

	s.relaysMu.Lock()
	rel, ok := s.relaysByToken[tok]
	byAgent, agentOK := s.relaysByAgent["a1/3000"]
	s.relaysMu.Unlock()
	if !ok {
		t.Fatal("the issued link was not recorded under its token")
	}
	if rel.Host != "box" || rel.AgentID != "a1" || rel.Port != 3000 || !rel.InHost {
		t.Fatalf("recorded %+v, want box's a1/3000 with the token in the host", rel)
	}
	if !agentOK || byAgent.Token != tok {
		t.Fatalf("recorded by agent %+v (ok %v), want the same entry", byAgent, agentOK)
	}
}

// TestAFromThisMachinePreviewIssueIsNotRecorded: a caller on this machine is
// given the host's own preview port as the way back, so the link it gets back
// names the tunnel rather than this daemon's preview_url, and nothing is
// recorded for the relay (one-daemon open question 1).
func TestAFromThisMachinePreviewIssueIsNotRecorded(t *testing.T) {
	s := NewServer(testFleet(t), "https://studio.example.com")
	if err := s.SetPreviewURL("https://p{token}.preview.example.com"); err != nil {
		t.Fatal(err)
	}
	tok := strings.Repeat("ab", 24)
	issued := "https://p" + tok + ".preview.example.com/preview/a1/3000/"
	tunnel := newFakeTunnel(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"url": issued})
	}))
	host := liveHost("box", tunnel.socket)
	host.PreviewPort = 54400
	reportHosts(t, s, host)

	rec := forwardPreviewIssue(t, s, "localhost:7700", "a1", 3000)
	if rec.Code != http.StatusOK {
		t.Fatalf("the forwarded issue = %d, body = %s, want 200", rec.Code, rec.Body.String())
	}
	seen := tunnel.next(t)
	if got, want := seen.header.Get(contract.PreviewOriginHeader), "http://localhost:54400"; got != want {
		t.Fatalf("the hop carried %q, want %q: a caller on this machine names the host's own port", got, want)
	}
	s.relaysMu.Lock()
	defer s.relaysMu.Unlock()
	if len(s.relaysByToken) != 0 || len(s.relaysByAgent) != 0 {
		t.Fatalf("a from-this-machine issue recorded %d links by token and %d by agent, want none",
			len(s.relaysByToken), len(s.relaysByAgent))
	}
}

// TestASharedOriginPreviewIsRecordedByItsToken: a link on a shared origin
// carries its token in ?t=, and is recorded under that token (one-daemon open
// question 1).
func TestASharedOriginPreviewIsRecordedByItsToken(t *testing.T) {
	s := NewServer(testFleet(t), "https://studio.example.com")
	if err := s.SetPreviewURL("https://preview.example.com"); err != nil {
		t.Fatal(err)
	}
	tok := strings.Repeat("cd", 24)
	issued := "https://preview.example.com/preview/a1/3000/?t=" + tok
	tunnel := newFakeTunnel(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"url": issued})
	}))
	host := liveHost("box", tunnel.socket)
	host.PreviewPort = 54400
	reportHosts(t, s, host)

	if rec := forwardPreviewIssue(t, s, "studio.example.com", "a1", 3000); rec.Code != http.StatusOK {
		t.Fatalf("the forwarded issue = %d, body = %s, want 200", rec.Code, rec.Body.String())
	}
	tunnel.next(t)

	s.relaysMu.Lock()
	rel, ok := s.relaysByToken[tok]
	s.relaysMu.Unlock()
	if !ok {
		t.Fatal("the ?t= link was not recorded under its token")
	}
	if rel.InHost {
		t.Fatalf("recorded %+v, want the token not in the host", rel)
	}
	if rel.Host != "box" || rel.AgentID != "a1" || rel.Port != 3000 {
		t.Fatalf("recorded %+v, want box's a1/3000", rel)
	}
}

// TestAForwardStreams: an event reaches the caller as the host writes it, not
// when the host's handler returns (D10).
func TestAForwardStreams(t *testing.T) {
	s := NewServer(testFleet(t))
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	tunnel := newFakeTunnel(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: one\n\n")
		w.(http.Flusher).Flush()
		// The handler is still here when the first event reaches the caller, so
		// the first event can only have arrived by having been flushed.
		<-release
		_, _ = io.WriteString(w, "data: two\n\n")
		w.(http.Flusher).Flush()
	}))
	reportHosts(t, s, liveHost("box", tunnel.socket))

	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	req, err := http.NewRequest(http.MethodGet, ts.URL+hostForwardPrefix+"box/api/events", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("open the forwarded stream: %v", err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })
	if res.StatusCode != http.StatusOK {
		t.Fatalf("the forwarded stream = %d, want 200", res.StatusCode)
	}

	lines := make(chan string, 1)
	go func() {
		line, err := bufio.NewReader(res.Body).ReadString('\n')
		if err != nil {
			return
		}
		lines <- line
	}()
	select {
	case got := <-lines:
		if got != "data: one\n" {
			t.Fatalf("the first event read %q, want %q", got, "data: one\n")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the first event did not arrive before the host wrote the second")
	}
}

// TestHostForwardShutdownCancelsEventStream proves a forwarded stream ends
// when the service context is canceled, the upstream request is canceled with
// it, and an ordinary forwarded request still completes.
func TestHostForwardShutdownCancelsEventStream(t *testing.T) {
	shutdownCtx, stop := context.WithCancel(context.Background())
	s := NewServer(testFleet(t))
	s.SetStreamShutdown(shutdownCtx)

	upstreamCanceled := make(chan struct{})
	finiteStarted := make(chan struct{})
	finiteRelease := make(chan struct{})
	var releaseOnce sync.Once
	tunnel := newFakeTunnel(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/events":
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, ": connected\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			close(upstreamCanceled)
		case "/api/agents":
			close(finiteStarted)
			<-finiteRelease
			writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		default:
			writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		}
	}))
	reportHosts(t, s, liveHost("box", tunnel.socket))

	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	t.Cleanup(stop)
	t.Cleanup(func() { releaseOnce.Do(func() { close(finiteRelease) }) })

	finiteDone := make(chan int, 1)
	go func() {
		resp, err := ts.Client().Get(ts.URL + hostForwardPrefix + "box/api/agents")
		if err != nil {
			finiteDone <- -1
			return
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		finiteDone <- resp.StatusCode
	}()
	select {
	case <-finiteStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("the ordinary forwarded request did not enter its handler")
	}

	req, err := http.NewRequest(http.MethodGet, ts.URL+hostForwardPrefix+"box/api/events", nil)
	if err != nil {
		t.Fatalf("new forwarded stream request: %v", err)
	}
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("open forwarded stream: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("forwarded stream status = %d, want 200", resp.StatusCode)
	}
	rd := bufio.NewReader(resp.Body)
	if got := readSSELineWithDeadline(t, rd); got != ": connected\n" {
		t.Fatalf("first line = %q, want %q", got, ": connected\n")
	}

	stop()
	assertSSEEOF(t, rd)
	select {
	case <-upstreamCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("the upstream request was not canceled")
	}

	select {
	case code := <-finiteDone:
		t.Fatalf("ordinary forwarded request ended before release with %d", code)
	default:
	}
	releaseOnce.Do(func() { close(finiteRelease) })
	select {
	case code := <-finiteDone:
		if code != http.StatusOK {
			t.Fatalf("ordinary forwarded request after shutdown = %d, want 200", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the ordinary forwarded request did not finish after release")
	}
}

func TestForwardedEventRouteMatcher(t *testing.T) {
	cases := []struct {
		name   string
		method string
		raw    string
		want   bool
	}{
		{"events", http.MethodGet, "api/events", true},
		{"shell events", http.MethodGet, "api/workspaces/w/shell/t/events", true},
		{"build events", http.MethodGet, "api/workspaces/w/builds/12/events", true},
		{"escaped ids", http.MethodGet, "api/workspaces/w%2Fx/shell/t%2Fy/events", true},
		{"agent terminal events", http.MethodGet, "api/agents/a1/terminal/t1/events", true},
		{"agent terminal escaped ids", http.MethodGet, "api/agents/a%2Fx/terminal/t%2Fy/events", true},
		{"post is not an event stream", http.MethodPost, "api/events", false},
		{"events suffix", http.MethodGet, "api/events/extra", false},
		{"events trailing slash", http.MethodGet, "api/events/", false},
		{"escaped suffix", http.MethodGet, "api/events%2Fextra", false},
		{"shell suffix", http.MethodGet, "api/workspaces/w/shell/t/events/extra", false},
		{"build suffix", http.MethodGet, "api/workspaces/w/builds/12/events/extra", false},
		{"empty shell id", http.MethodGet, "api/workspaces/w/shell//events", false},
		{"empty name", http.MethodGet, "api/workspaces//shell/t/events", false},
		{"wrong middle", http.MethodGet, "api/workspaces/w/status/t/events", false},
		{"wrong count", http.MethodGet, "api/workspaces/w/shell", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := forwardedEventRoute(tc.method, hopPath{path: tc.raw, raw: tc.raw})
			if got != tc.want {
				t.Fatalf("forwardedEventRoute(%s, %q) = %v, want %v", tc.method, tc.raw, got, tc.want)
			}
		})
	}
}
