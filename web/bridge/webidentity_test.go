package bridge

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestTheIdentityHeaderIsTrustedOnlyWhereOnlyTheProxyCanSendIt is the trust
// rule (who-did-what D2): a header anyone can set is worth nothing, so it is
// believed on a unix socket, and on a loopback listener only on a request that
// also carries the operator's secret.
func TestTheIdentityHeaderIsTrustedOnlyWhereOnlyTheProxyCanSendIt(t *testing.T) {
	const (
		header = "X-authentik-username"
		secret = "s3cret-value"
		person = "alice"
	)
	cases := []struct {
		name string
		id   WebIdentity
		req  func() *http.Request
		want Actor
	}{
		{
			name: "a unix socket listener trusts the header",
			id:   WebIdentity{Network: "unix", Header: header},
			req:  func() *http.Request { return identityRequest(header, person, "") },
			want: Actor{Kind: ActorPerson, Name: person},
		},
		{
			name: "a loopback listener with no secret does not",
			id:   WebIdentity{Network: "tcp", Header: header},
			req:  func() *http.Request { return identityRequest(header, person, "") },
			want: Actor{Kind: ActorUnidentified},
		},
		{
			name: "a loopback listener with the secret trusts the header on a request that carries it",
			id:   WebIdentity{Network: "tcp", Header: header, Secret: secret},
			req:  func() *http.Request { return identityRequest(header, person, secret) },
			want: Actor{Kind: ActorPerson, Name: person},
		},
		{
			name: "a loopback listener with the secret ignores the header on a request that does not carry it",
			id:   WebIdentity{Network: "tcp", Header: header, Secret: secret},
			req:  func() *http.Request { return identityRequest(header, person, "") },
			want: Actor{Kind: ActorUnidentified},
		},
		{
			name: "a loopback listener with the secret refuses a wrong one",
			id:   WebIdentity{Network: "tcp", Header: header, Secret: secret},
			req:  func() *http.Request { return identityRequest(header, person, "not-the-secret") },
			want: Actor{Kind: ActorUnidentified},
		},
		{
			name: "a missing identity header is unidentified",
			id:   WebIdentity{Network: "unix", Header: header},
			req:  func() *http.Request { return identityRequest(header, "", "") },
			want: Actor{Kind: ActorUnidentified},
		},
		{
			name: "a listener with no identity header configured is unidentified",
			id:   WebIdentity{Network: "unix"},
			req:  func() *http.Request { return identityRequest(header, person, "") },
			want: Actor{Kind: ActorUnidentified},
		},
		{
			name: "a daemon with no web listener is unidentified",
			id:   WebIdentity{Header: header},
			req:  func() *http.Request { return identityRequest(header, person, "") },
			want: Actor{Kind: ActorUnidentified},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.id.actor(tc.req()); got != tc.want {
				t.Errorf("actor = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// TestTheTrustStateIsReportedAndNamesNobody: the daemon's own document says
// whether identity is configured, whether it is trusted and why not, and holds
// no name (D2).
func TestTheTrustStateIsReportedAndNamesNobody(t *testing.T) {
	cases := []struct {
		name       string
		id         WebIdentity
		configured bool
		trusted    bool
		reason     bool // whether a reason is required
	}{
		{"a unix listener with a header", WebIdentity{Network: "unix", Header: "X-authentik-username"}, true, true, false},
		{"a loopback listener with a secret", WebIdentity{Network: "tcp", Header: "X-authentik-username", Secret: "s"}, true, true, false},
		{"a loopback listener without a secret", WebIdentity{Network: "tcp", Header: "X-authentik-username"}, true, false, true},
		{"nothing configured", WebIdentity{Network: "unix"}, false, false, true},
		{"no web listener", WebIdentity{Header: "X-authentik-username"}, true, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{}
			s.SetWebIdentity(tc.id)
			state := s.identityState()
			if state.Configured != tc.configured {
				t.Errorf("configured = %v, want %v", state.Configured, tc.configured)
			}
			if state.Trusted != tc.trusted {
				t.Errorf("trusted = %v, want %v", state.Trusted, tc.trusted)
			}
			if got := state.Reason != ""; got != tc.reason {
				t.Errorf("reason present = %v, want %v (%q)", got, tc.reason, state.Reason)
			}
			// No name may appear: the reported reason describes the listener's
			// trust, never who is signed in.
			if tc.id.Header != "" && len(state.Reason) > 0 && containsName(state.Reason) {
				t.Errorf("reason %q names a person", state.Reason)
			}
		})
	}
}

// TestTheWebListenerReadsTheIdentityOnceAndStripsIt: the identity is read in
// ServeHTTP, put on the request's context, and the headers it read are gone
// before the route sees them (D1).
func TestTheWebListenerReadsTheIdentityOnceAndStripsIt(t *testing.T) {
	const header = "X-authentik-username"
	s := &Server{mux: http.NewServeMux()}
	s.SetWebIdentity(WebIdentity{Network: "unix", Header: header})
	var got Actor
	var sawHeader string
	s.mux.HandleFunc("POST /api/probe", func(w http.ResponseWriter, r *http.Request) {
		got, _ = ActorFrom(r.Context())
		sawHeader = r.Header.Get(header)
		w.WriteHeader(http.StatusNoContent)
	})
	req := httptest.NewRequest(http.MethodPost, "/api/probe", nil)
	req.Host = "127.0.0.1:7700"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(header, "alice")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (%s)", rec.Code, rec.Body)
	}
	if want := (Actor{Kind: ActorPerson, Name: "alice"}); got != want {
		t.Errorf("actor on the context = %+v, want %+v", got, want)
	}
	if sawHeader != "" {
		t.Errorf("the route saw %s = %q: the header must be stripped once read", header, sawHeader)
	}
}

// TestTheSocketNeverReadsTheProxyIdentityHeader: the socket's caller is the
// owner by the kernel's peer check, so nothing there reads the web listener's
// header, whatever a caller sends (D1, D3).
func TestTheSocketNeverReadsTheProxyIdentityHeader(t *testing.T) {
	const header = "X-authentik-username"
	s := &Server{mux: http.NewServeMux()}
	s.SetWebIdentity(WebIdentity{Network: "unix", Header: header})
	var got Actor
	s.mux.HandleFunc("GET /api/probe", func(w http.ResponseWriter, r *http.Request) {
		got, _ = ActorFrom(r.Context())
		w.WriteHeader(http.StatusNoContent)
	})
	req := httptest.NewRequest(http.MethodGet, "/api/probe", nil)
	req.Header.Set(header, "alice")
	rec := httptest.NewRecorder()
	s.SocketHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (%s)", rec.Code, rec.Body)
	}
	if want := (Actor{Kind: ActorOwner}); got != want {
		t.Errorf("actor on a socket request = %+v, want %+v", got, want)
	}
}

// TestMCPNeverReadsTheProxyIdentityHeader: /mcp's caller holds its own token,
// and its principal is the client that token names, so the web listener's
// header is neither read nor stripped there (D1).
func TestMCPNeverReadsTheProxyIdentityHeader(t *testing.T) {
	const header = "X-authentik-username"
	s := &Server{mux: http.NewServeMux()}
	s.SetWebIdentity(WebIdentity{Network: "unix", Header: header})
	var got Actor
	var actorOK bool
	var sawHeader string
	s.mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		got, actorOK = ActorFrom(r.Context())
		sawHeader = r.Header.Get(header)
		w.WriteHeader(http.StatusNoContent)
	})
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.Host = "127.0.0.1:7700"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(header, "alice")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (%s)", rec.Code, rec.Body)
	}
	// The probe reads the context of the request as served: ActorFrom must
	// report the two-value fact, not merely a zero Kind, so a regression that
	// stamped "unidentified" on /mcp fails here.
	if actorOK {
		t.Errorf("actor on an /mcp request = %+v, want none: /mcp reads no proxy header", got)
	}
	if got.Kind != "" {
		t.Errorf("actor kind on an /mcp request = %q, want empty", got.Kind)
	}
	if sawHeader != "alice" {
		t.Errorf("/mcp saw %s = %q, want it untouched", header, sawHeader)
	}
}

// TestTheIdentityRouteNamesTheConfiguredHeader: the Studio's Access section can
// suggest Tailscale's setup only if it sees which header the operator named
// (who-did-what D9). The route answers the header's name, never the secret.
func TestTheIdentityRouteNamesTheConfiguredHeader(t *testing.T) {
	const (
		header = "Tailscale-User-Login"
		secret = "proxy-secret-value"
	)
	s := &Server{}
	s.SetWebIdentity(WebIdentity{
		Network: "tcp",
		Header:  header,
		Secret:  secret,
	})
	rec := httptest.NewRecorder()
	s.identity(rec, httptest.NewRequest(http.MethodGet, "/api/identity", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode the identity: %v", err)
	}
	if got := body["header"]; got != header {
		t.Errorf("header = %v, want %q", got, header)
	}
	if strings.Contains(rec.Body.String(), secret) {
		t.Errorf("the identity route reported the proxy secret: %s", rec.Body)
	}
}

// TestTheTailscaleHeaderFollowsTheTrustRule: tailscale serve adds
// Tailscale-User-Login and Tailscale-User-Name, and the same trust rule
// decides where that header is believed (who-did-what D9). A loopback listener
// with no operator secret records the request as unidentified; a unix listener,
// which only the socket's mode and group admit, records the named person.
func TestTheTailscaleHeaderFollowsTheTrustRule(t *testing.T) {
	const (
		header = "Tailscale-User-Login"
		name   = "Tailscale-User-Name"
		person = "alecpullen2@gmail.com"
	)
	request := func() *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/api/daemon", nil)
		r.Header.Set(header, person)
		r.Header.Set(name, "Alec Pullen")
		return r
	}
	t.Run("a loopback listener with no secret records the request as unidentified", func(t *testing.T) {
		id := WebIdentity{Network: "tcp", Header: header, NameHeader: name}
		if got, want := id.actor(request()), (Actor{Kind: ActorUnidentified}); got != want {
			t.Errorf("actor = %+v, want %+v", got, want)
		}
	})
	if trusted, reason := (WebIdentity{Network: "unix", Header: header, NameHeader: name}).Trusted(); !trusted {
		t.Fatalf("a unix listener does not trust the header: %s", reason)
	}
	t.Run("a unix listener with the same header records the named person", func(t *testing.T) {
		id := WebIdentity{Network: "unix", Header: header, NameHeader: name}
		if got, want := id.actor(request()), (Actor{Kind: ActorPerson, Name: person}); got != want {
			t.Errorf("actor = %+v, want %+v", got, want)
		}
	})
}

// identityRequest builds a request carrying header=value, and the proxy secret
// when secret is not empty.
func identityRequest(header, value, secret string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/api/daemon", nil)
	if value != "" {
		r.Header.Set(header, value)
	}
	if secret != "" {
		r.Header.Set(proxySecretHeader, secret)
	}
	return r
}

// containsName reports whether text looks like a person's name rather than the
// trust rule's own words. The reported reasons are checked against it so the
// daemon's document cannot start naming who is signed in.
func containsName(text string) bool {
	for _, name := range []string{"alice", "bob", "carol"} {
		if len(text) >= len(name) && (text == name || indexOf(text, name) >= 0) {
			return true
		}
	}
	return false
}

func indexOf(text, sub string) int {
	for i := 0; i+len(sub) <= len(text); i++ {
		if text[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
