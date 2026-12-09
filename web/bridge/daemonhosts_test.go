package bridge

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// hostsRequest issues one request carrying a JSON body against an arbitrary
// handler, so a test can drive the socket's report without a token.
func hostsRequest(t *testing.T, h http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(data))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// reportedHostsOnTheSocket is the hosts GET /api/daemon reports on the socket.
func reportedHostsOnTheSocket(t *testing.T, s *Server) []DaemonHost {
	t.Helper()
	rec := viaHandler(t, s.SocketHandler(), http.MethodGet, "/api/daemon")
	if rec.Code != http.StatusOK {
		t.Fatalf("socket /api/daemon status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var info DaemonInfo
	decodeBody(t, rec, &info)
	return info.Hosts
}

// hostListOnTheSocket is GET /api/hosts, the document a Studio lists.
func hostListOnTheSocket(t *testing.T, s *Server) contract.HostList {
	t.Helper()
	rec := viaHandler(t, s.SocketHandler(), http.MethodGet, hostsPath)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s = %d, body = %s", hostsPath, rec.Code, rec.Body.String())
	}
	var got contract.HostList
	decodeBody(t, rec, &got)
	return got
}

// TestEachHostFailureIsNamedWithItsRemedy: a host that is not carrying traffic
// is reported with one kind out of the closed set and the operator's next step,
// so a surface names the remedy rather than quoting ssh (plan 2, task 2).
func TestEachHostFailureIsNamedWithItsRemedy(t *testing.T) {
	for _, c := range []struct {
		name   string
		detail string
		kind   contract.HostProblemKind
		remedy string // a phrase the remedy has to carry
	}{
		{
			name:   "no marshal on the host",
			detail: `me@box; set marshal = "/path/to/marshal" in [hosts.box]`,
			kind:   contract.HostProblemMarshalPath,
			remedy: "Install marshal on me@box",
		},
		{
			name:   "a refused host key",
			detail: "Host key verification failed.",
			kind:   contract.HostProblemAuthentication,
			remedy: "BatchMode=yes me@box true",
		},
		{
			name:   "a refused login",
			detail: "Permission denied (publickey,password).",
			kind:   contract.HostProblemAuthentication,
			remedy: "service account",
		},
		{
			name:   "a changed host key",
			detail: "@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@\nREMOTE HOST IDENTIFICATION HAS CHANGED!",
			kind:   contract.HostProblemAuthentication,
			remedy: "me@box",
		},
		{
			name:   "the daemon is not running there",
			detail: "the daemon on me@box is not answering; start it there with marshal daemon start",
			kind:   contract.HostProblemDaemonDown,
			remedy: "Start marshal's daemon on me@box",
		},
		{
			name:   "the daemon stopped answering",
			detail: "box's daemon stopped answering: dial unix /run/marshal.sock: connect: no such file",
			kind:   contract.HostProblemDaemonDown,
			remedy: "marshal daemon start",
		},
		{
			name:   "the status probe failed",
			detail: "read box's status document: unexpected end of JSON input",
			kind:   contract.HostProblemStatusProbe,
			remedy: "marshal daemon status --json",
		},
		{
			name:   "an older schema",
			detail: "box's marshal writes status schema 2; this marshal reads 1",
			kind:   contract.HostProblemStatusProbe,
			remedy: "service account",
		},
		{
			name:   "the forward answers nothing",
			detail: "the tunnel to box did not answer within 30s",
			kind:   contract.HostProblemForwarding,
			remedy: "marshal daemon restart --now",
		},
		{
			name:   "the preview listener moved",
			detail: "box's daemon moved its preview listener to 127.0.0.1:4000",
			kind:   contract.HostProblemForwarding,
			remedy: "box",
		},
		{
			name:   "a failure none of them names",
			detail: "ssh: connect to host box port 22: Connection timed out",
			kind:   contract.HostProblemOther,
			remedy: "service account",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := NewServer(testFleet(t))
			reportHosts(t, s, contract.DaemonHost{
				Name: "box", SSH: "me@box", State: contract.HostDown,
				Socket: "/tmp/box.sock", LastError: c.detail, Since: 1,
			})

			hosts := hostListOnTheSocket(t, s).Hosts
			if len(hosts) != 1 || hosts[0].Problem == nil {
				t.Fatalf("the host list = %+v, want one host with a problem", hosts)
			}
			problem := hosts[0].Problem
			if problem.Kind != c.kind {
				t.Fatalf("%q is %q, want %q", c.detail, problem.Kind, c.kind)
			}
			if problem.Detail != c.detail {
				t.Fatalf("problem detail = %q, want the tunnel's own words %q", problem.Detail, c.detail)
			}
			if !strings.Contains(problem.Remedy, c.remedy) {
				t.Fatalf("remedy = %q, want it to carry %q", problem.Remedy, c.remedy)
			}
		})
	}
}

// TestAHostThatIsCarryingTrafficHasNoProblem: a live host, and one whose first
// attempt has no outcome yet, have no failure to name.
func TestAHostThatIsCarryingTrafficHasNoProblem(t *testing.T) {
	s := NewServer(testFleet(t))
	reportHosts(t, s,
		liveHost("box", "/tmp/box.sock"),
		contract.DaemonHost{Name: "loft", SSH: "me@loft", State: contract.HostConnecting, Socket: "/tmp/loft.sock", Since: 1},
	)

	for _, host := range hostListOnTheSocket(t, s).Hosts {
		if host.Problem != nil {
			t.Fatalf("%s (%s) carries problem %+v, want none", host.Name, host.State, host.Problem)
		}
	}
}

// TestAHostsReportIsNotItsEnrollment: the enrollment time is this daemon's own
// record of when its fleet file first named a host, so a report that repeats a
// profile keeps the time it had, and one that names a new profile enrolls it
// then. The report cannot set the time itself.
func TestAHostsReportIsNotItsEnrollment(t *testing.T) {
	s := NewServer(testFleet(t))
	s.fleet.clock = func() time.Time { return time.Unix(1_800_000_000, 0) }
	reportHosts(t, s, liveHost("box", "/tmp/box.sock"))
	first := hostListOnTheSocket(t, s).Hosts[0].EnrolledAt
	if first != 1_800_000_000_000 {
		t.Fatalf("enrolledAt = %d, want the clock's moment", first)
	}

	// A report that repeats the profile keeps its enrollment, and one that
	// names a second host enrolls only that one.
	s.fleet.clock = func() time.Time { return time.Unix(1_800_000_600, 0) }
	reportHosts(t, s,
		liveHost("box", "/tmp/box.sock"),
		liveHost("loft", "/tmp/loft.sock"),
	)
	byName := map[string]int64{}
	for _, host := range hostListOnTheSocket(t, s).Hosts {
		byName[host.Name] = host.EnrolledAt
	}
	if byName["box"] != first {
		t.Fatalf("box's enrollment moved to %d, want the first report's %d", byName["box"], first)
	}
	if byName["loft"] != 1_800_000_600_000 {
		t.Fatalf("loft's enrollment = %d, want the later report's moment", byName["loft"])
	}

	// The report cannot claim an enrollment of its own.
	s.fleet.clock = func() time.Time { return time.Unix(1_800_001_200, 0) }
	claim := liveHost("workshop", "/tmp/workshop.sock")
	claim.EnrolledAt = 1
	reportHosts(t, s, claim)
	if got := hostListOnTheSocket(t, s).Hosts[0].EnrolledAt; got != 1_800_001_200_000 {
		t.Fatalf("a report claimed enrollment %d, want this daemon's own %d", got, 1_800_001_200_000)
	}
}

// TestTheDaemonDocumentKeepsTheHostsReportPlain: GET /api/daemon reports the
// tunnel helper's report with the peer's identity, and no problem or
// enrollment, which are the host list's to state (see hostList).
func TestTheDaemonDocumentKeepsTheHostsReportPlain(t *testing.T) {
	s := daemonTestServer(t, "/home/u/alpha")
	reportHosts(t, s, contract.DaemonHost{
		Name: "box", SSH: "me@box", State: contract.HostDown,
		Socket: "/tmp/box.sock", LastError: "Permission denied (publickey).", Since: 1,
	})

	hosts := reportedHostsOnTheSocket(t, s)
	if len(hosts) != 1 || hosts[0].Problem != nil || hosts[0].EnrolledAt != 0 {
		t.Fatalf("daemon hosts = %+v, want the report without a problem or an enrollment", hosts)
	}
}

// TestTheSocketTakesAHostsReport is one-daemon D7: the tunnel helper's report
// lands on the socket's server, sorted by name, and GET /api/daemon answers
// every field of it.
func TestTheSocketTakesAHostsReport(t *testing.T) {
	s := daemonTestServer(t, "/home/u/alpha")
	zeta := DaemonHost{
		Name:   "zeta",
		SSH:    "zeta.example",
		State:  contract.HostLive,
		Socket: "/run/user/501/marshal/zeta.sock",
		Since:  1700000000000,
	}
	alpha := DaemonHost{
		Name:      "alpha",
		SSH:       "alpha.example",
		State:     contract.HostDown,
		Socket:    "/run/user/501/marshal/alpha.sock",
		LastError: "connection refused",
		Since:     1700000001000,
	}

	rec := hostsRequest(t, s.SocketHandler(), http.MethodPut, daemonHostsPath,
		contract.DaemonHostsReport{Hosts: []DaemonHost{zeta, alpha}})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("hosts report = %d %s, want 204", rec.Code, rec.Body.String())
	}

	if got, want := reportedHostsOnTheSocket(t, s), []DaemonHost{alpha, zeta}; !reflect.DeepEqual(got, want) {
		t.Fatalf("hosts = %+v, want %+v", got, want)
	}
}

// TestAHostsReportReplacesTheLastOne: a report is the whole state, so a host
// the new report leaves out is gone.
func TestAHostsReportReplacesTheLastOne(t *testing.T) {
	s := daemonTestServer(t, "/home/u/alpha")
	first := []DaemonHost{
		{Name: "alpha", SSH: "alpha.example", State: contract.HostLive, Socket: "/run/user/501/marshal/alpha.sock", Since: 1700000000000},
		{Name: "zeta", SSH: "zeta.example", State: contract.HostConnecting, Socket: "/run/user/501/marshal/zeta.sock", Since: 1700000001000},
	}
	if rec := hostsRequest(t, s.SocketHandler(), http.MethodPut, daemonHostsPath,
		contract.DaemonHostsReport{Hosts: first}); rec.Code != http.StatusNoContent {
		t.Fatalf("first hosts report = %d %s, want 204", rec.Code, rec.Body.String())
	}

	beta := DaemonHost{Name: "beta", SSH: "beta.example", State: contract.HostDown, Socket: "/run/user/501/marshal/beta.sock", LastError: "ssh: no route to host", Since: 1700000002000}
	if rec := hostsRequest(t, s.SocketHandler(), http.MethodPut, daemonHostsPath,
		contract.DaemonHostsReport{Hosts: []DaemonHost{beta}}); rec.Code != http.StatusNoContent {
		t.Fatalf("second hosts report = %d %s, want 204", rec.Code, rec.Body.String())
	}

	if got, want := reportedHostsOnTheSocket(t, s), []DaemonHost{beta}; !reflect.DeepEqual(got, want) {
		t.Fatalf("hosts after the second report = %+v, want %+v", got, want)
	}
}

// TestDaemonInfoListsNoHostsBeforeAReport: a daemon that has heard from no
// tunnel helper reports an empty list, not null.
func TestDaemonInfoListsNoHostsBeforeAReport(t *testing.T) {
	s := daemonTestServer(t, "/home/u/alpha")

	rec := viaHandler(t, s.SocketHandler(), http.MethodGet, "/api/daemon")
	if rec.Code != http.StatusOK {
		t.Fatalf("socket /api/daemon status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"hosts":[]`) {
		t.Fatalf("body = %s, want an empty hosts list", rec.Body.String())
	}
}

// TestAHostsReportIsAPut: the report has one method, and the answer says so.
func TestAHostsReportIsAPut(t *testing.T) {
	s := daemonTestServer(t, "/home/u/alpha")

	rec := viaHandler(t, s.SocketHandler(), http.MethodGet, daemonHostsPath)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET hosts report = %d %s, want 405", rec.Code, rec.Body.String())
	}
	if allow := rec.Header().Get("Allow"); allow != http.MethodPut {
		t.Fatalf("Allow = %q, want %q", allow, http.MethodPut)
	}
}

// TestAHostsReportWithAnUnknownStateIsRefused: the three states are the whole
// contract, and a report that leaves them changes nothing.
func TestAHostsReportWithAnUnknownStateIsRefused(t *testing.T) {
	s := daemonTestServer(t, "/home/u/alpha")
	alpha := DaemonHost{Name: "alpha", SSH: "alpha.example", State: contract.HostLive, Socket: "/run/user/501/marshal/alpha.sock", Since: 1700000000000}
	if rec := hostsRequest(t, s.SocketHandler(), http.MethodPut, daemonHostsPath,
		contract.DaemonHostsReport{Hosts: []DaemonHost{alpha}}); rec.Code != http.StatusNoContent {
		t.Fatalf("first hosts report = %d %s, want 204", rec.Code, rec.Body.String())
	}

	rec := hostsRequest(t, s.SocketHandler(), http.MethodPut, daemonHostsPath,
		contract.DaemonHostsReport{Hosts: []DaemonHost{
			{Name: "beta", SSH: "beta.example", State: contract.HostState("up"), Socket: "/run/user/501/marshal/beta.sock", Since: 1700000002000},
		}})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown state = %d %s, want 400", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "beta") {
		t.Fatalf("refusal = %s, want it to name the host", rec.Body.String())
	}

	if got, want := reportedHostsOnTheSocket(t, s), []DaemonHost{alpha}; !reflect.DeepEqual(got, want) {
		t.Fatalf("hosts after a refused report = %+v, want the earlier report %+v", got, want)
	}
}

// TestTheNetworkListenerHasNoHostsReport: the report is the socket's own, so
// an authenticated network client still gets 404 (one-daemon D7).
func TestTheNetworkListenerHasNoHostsReport(t *testing.T) {
	s := daemonTestServer(t, "/home/u/alpha")
	report := contract.DaemonHostsReport{Hosts: []DaemonHost{
		{Name: "alpha", SSH: "alpha.example", State: contract.HostLive, Socket: "/run/user/501/marshal/alpha.sock", Since: 1700000000000},
	}}

	rec := doReq(t, s, http.MethodPut, daemonHostsPath, report, map[string]string{"Authorization": "Bearer secret"})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("network hosts report = %d %s, want 404", rec.Code, rec.Body.String())
	}
}
