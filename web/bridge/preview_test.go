package bridge

import (
	"bufio"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// previewEnv is a workspace-spawned agent declaring one preview port.
type previewEnv struct {
	*wsSpawnEnv
	srv  *Server
	id   string
	port int
	now  time.Time
	// host is the address p.do sends requests to. It is the bridge's published
	// one (see previewPublished), which the web listener answers (D13), so a
	// preview of it is on that same host, on the preview port.
	host string
}

// previewPublished is the address the preview env's bridge publishes. These
// tests send their requests there, so the guard answers them.
const previewPublished = "http://example.com:7700"

// previewPublishedOrigin is the origin the published env publishes previews
// on. A published daemon must have one: without it, a link it issues names a
// port the proxy does not publish, so the issue route refuses instead of
// handing one out (see TestAPublishedPreviewWithoutAnOriginIsRefused). The
// host matches the request's, so these tests read the issued link exactly as
// they did before the origin became a configured one.
const previewPublishedOrigin = "http://example.com:9911"

// previewHost is the Host header the published env's requests carry.
const previewHost = "example.com:7700"

func newPreviewEnv(t *testing.T, port int) *previewEnv {
	t.Helper()
	return newPreviewEnvAt(t, port, previewPublished, previewHost)
}

// newPreviewEnvOnLoopback is newPreviewEnv with nothing published: the bridge
// answers loopback names only, for a test about the preview origin a loopback
// request gets (the token in a localhost subdomain).
func newPreviewEnvOnLoopback(t *testing.T, port int) *previewEnv {
	t.Helper()
	return newPreviewEnvAt(t, port, "", "localhost:7700")
}

// newPreviewEnvWithoutAnOrigin is a published daemon that publishes no preview
// origin: the case in which a link it could issue names a port the caller's
// device cannot reach, so it must refuse before emitting one.
func newPreviewEnvWithoutAnOrigin(t *testing.T, port int) *previewEnv {
	t.Helper()
	return newPreviewEnvNaming(t, port, previewPublished, previewHost, "")
}

func newPreviewEnvAt(t *testing.T, port int, publicURL, host string) *previewEnv {
	t.Helper()
	origin := previewPublishedOrigin
	if publicURL == "" {
		origin = ""
	}
	return newPreviewEnvNaming(t, port, publicURL, host, origin)
}

// newPreviewEnvNaming is the env builder: the bridge publishes publicURL, the
// requests carry host, and preview links name origin unless it is "".
func newPreviewEnvNaming(t *testing.T, port int, publicURL, host, origin string) *previewEnv {
	t.Helper()
	e := newWSSpawnEnv(t)
	doc := sampleDoc("svc")
	doc.Preview = &WSPreview{Ports: []int{port}}
	e.builtTemplate(t, "svc", doc)
	id, err := e.spawn(t, SpawnOptions{Workspace: "svc"})
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(e.f, publicURL)
	srv.SetPreviewPort(9911)
	if origin != "" {
		// A published daemon that serves previews off this machine publishes
		// an origin for them: without one the issue route refuses, because a
		// link naming this machine's loopback port opens nowhere else.
		if err := srv.SetPreviewURL(origin); err != nil {
			t.Fatal(err)
		}
	}
	pe := &previewEnv{wsSpawnEnv: e, srv: srv, id: id, port: port, now: time.Unix(1_800_000_000, 0), host: host}
	e.f.clock = func() time.Time { return pe.now }
	return pe
}

func (p *previewEnv) do(method, target string, mod func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	req.Host = p.host
	if mod != nil {
		mod(req)
	}
	rec := httptest.NewRecorder()
	// Previews are served by their own handler (their own origin); the
	// API by the main one.
	if strings.HasPrefix(req.URL.Path, previewPrefix) {
		p.srv.PreviewHandler().ServeHTTP(rec, req)
	} else {
		p.srv.ServeHTTP(rec, req)
	}
	return rec
}

// issue returns the token and URL for the port.
func (p *previewEnv) issue(t *testing.T, port int) (string, string) {
	t.Helper()
	rec := p.do("POST", "/api/agents/"+p.id+"/preview/"+strconv.Itoa(port), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("issue = %d %s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	i := strings.Index(body, `"url":"`)
	if i < 0 {
		t.Fatalf("body %s", body)
	}
	raw := body[i+len(`"url":"`):]
	raw = raw[:strings.Index(raw, `"`)]
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != "example.com:9911" {
		t.Fatalf("preview URL %q is not on the preview origin", raw)
	}
	return u.Query().Get("t"), u.RequestURI()
}

// issueNamingURL asks for a preview of the env's declared port, naming origin
// as the way the caller reaches this daemon's preview listener.
func (p *previewEnv) issueNamingURL(t *testing.T, origin string) string {
	t.Helper()
	rec := p.do("POST", "/api/agents/"+p.id+"/preview/"+strconv.Itoa(p.port), func(r *http.Request) {
		r.Header.Set(contract.PreviewOriginHeader, origin)
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("issue = %d %s", rec.Code, rec.Body)
	}
	var out struct{ URL string }
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("body %s: %v", rec.Body, err)
	}
	return out.URL
}

func TestPreviewAuthUndeclaredPortIs403(t *testing.T) {
	p := newPreviewEnv(t, 3000)
	if rec := p.do("POST", "/api/agents/"+p.id+"/preview/4000", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("undeclared = %d %s", rec.Code, rec.Body)
	}
	if rec := p.do("POST", "/api/agents/"+p.id+"/preview/abc", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad port = %d", rec.Code)
	}
	if rec := p.do("POST", "/api/agents/nope/preview/3000", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown agent = %d", rec.Code)
	}
}

func TestPreviewAuthAgentWithoutAWorkspaceIs403(t *testing.T) {
	e := newWSSpawnEnv(t)
	id, err := e.spawn(t, SpawnOptions{})
	if err != nil {
		t.Skipf("plain spawn unavailable: %v", err)
	}
	rec := httptest.NewRecorder()
	srv := NewServer(e.f)
	srv.SetPreviewPort(9911)
	req := httptest.NewRequest("POST", "/api/agents/"+id+"/preview/3000", nil)
	req.Host = "localhost"
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("no workspace = %d %s", rec.Code, rec.Body)
	}
}

func TestPreviewAuthTokenThenCookieReachesTheForwarder(t *testing.T) {
	p := newPreviewEnv(t, 3000)
	type hit struct {
		id   string
		port int
		rest string
		q    string
	}
	var hits []hit
	p.f.previewForward = func(w http.ResponseWriter, r *http.Request, id string, port int, rest string) {
		hits = append(hits, hit{id, port, rest, r.URL.RawQuery})
		w.WriteHeader(http.StatusTeapot)
	}
	tok, raw := p.issue(t, 3000)
	if len(tok) < 30 || !strings.HasPrefix(raw, "/preview/"+p.id+"/3000/?t=") {
		t.Fatalf("url = %q", raw)
	}

	// First request: the token sets the cookie and redirects without it.
	rec := p.do("GET", raw+"&x=1", nil)
	if rec.Code != http.StatusFound {
		t.Fatalf("token request = %d %s", rec.Code, rec.Body)
	}
	if loc := rec.Header().Get("Location"); loc != "/preview/"+p.id+"/3000/?x=1" {
		t.Fatalf("redirect = %q", loc)
	}
	cs := rec.Result().Cookies()
	if len(cs) != 1 || cs[0].Name != "mp_"+p.id+"_3000" || cs[0].Value != tok {
		t.Fatalf("cookies = %+v", cs)
	}
	c := cs[0]
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/preview/"+p.id+"/3000/" || c.Secure {
		t.Fatalf("cookie attrs = %+v", c)
	}
	if len(hits) != 0 {
		t.Fatal("the token request must not reach the app")
	}

	// Second request: the cookie authenticates and the app is reached.
	rec = p.do("GET", "/preview/"+p.id+"/3000/app/main.js?v=2", func(r *http.Request) { r.AddCookie(c) })
	if rec.Code != http.StatusTeapot || len(hits) != 1 || hits[0] != (hit{p.id, 3000, "/app/main.js", "v=2"}) {
		t.Fatalf("cookie request = %d, hits %+v", rec.Code, hits)
	}
}

func TestPreviewAuthSecureCookieOnTLS(t *testing.T) {
	p := newPreviewEnv(t, 3000)
	_, raw := p.issue(t, 3000)
	rec := p.do("GET", raw, func(r *http.Request) { r.TLS = &tls.ConnectionState{} })
	cs := rec.Result().Cookies()
	if len(cs) != 1 || !cs[0].Secure {
		t.Fatalf("cookies = %+v", cs)
	}
}

func TestPreviewAuthFailuresAre404(t *testing.T) {
	p := newPreviewEnv(t, 3000)
	called := false
	p.f.previewForward = func(http.ResponseWriter, *http.Request, string, int, string) { called = true }
	tok, _ := p.issue(t, 3000)
	cookie := &http.Cookie{Name: "mp_" + p.id + "_3000", Value: tok}

	for name, req := range map[string]func() *httptest.ResponseRecorder{
		"no credentials": func() *httptest.ResponseRecorder { return p.do("GET", "/preview/"+p.id+"/3000/", nil) },
		"bad token":      func() *httptest.ResponseRecorder { return p.do("GET", "/preview/"+p.id+"/3000/?t=nope", nil) },
		"bad cookie": func() *httptest.ResponseRecorder {
			return p.do("GET", "/preview/"+p.id+"/3000/", func(r *http.Request) {
				r.AddCookie(&http.Cookie{Name: cookie.Name, Value: "nope"})
			})
		},
		"token for another port": func() *httptest.ResponseRecorder {
			return p.do("GET", "/preview/"+p.id+"/3001/?t="+tok, nil)
		},
		"cookie on another port": func() *httptest.ResponseRecorder {
			return p.do("GET", "/preview/"+p.id+"/3001/", func(r *http.Request) {
				r.AddCookie(&http.Cookie{Name: "mp_" + p.id + "_3001", Value: tok})
			})
		},
		"token for another agent": func() *httptest.ResponseRecorder {
			return p.do("GET", "/preview/other/3000/?t="+tok, nil)
		},
		"malformed path": func() *httptest.ResponseRecorder { return p.do("GET", "/preview/"+p.id+"/notaport/", nil) },
	} {
		if rec := req(); rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", name, rec.Code)
		}
	}
	if called {
		t.Fatal("a rejected request reached the forwarder")
	}
}

func TestPreviewAuthExpiredTokenIs404(t *testing.T) {
	p := newPreviewEnv(t, 3000)
	called := false
	p.f.previewForward = func(http.ResponseWriter, *http.Request, string, int, string) { called = true }
	tok, raw := p.issue(t, 3000)
	cookie := &http.Cookie{Name: "mp_" + p.id + "_3000", Value: tok}

	p.now = p.now.Add(previewTokenTTL + time.Second)
	if rec := p.do("GET", raw, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("expired token = %d", rec.Code)
	}
	if rec := p.do("GET", "/preview/"+p.id+"/3000/", func(r *http.Request) { r.AddCookie(cookie) }); rec.Code != http.StatusNotFound {
		t.Fatalf("expired cookie = %d", rec.Code)
	}
	if called {
		t.Fatal("expired credentials reached the forwarder")
	}
}

func TestPreviewTokensDieWithTheAgent(t *testing.T) {
	p := newPreviewEnv(t, 3000)
	tok, _ := p.issue(t, 3000)
	p.f.stopAgent(p.id)
	if p.f.previewTokenValid(tok, p.id, 3000) {
		t.Fatal("a token outlived its agent")
	}
}

func TestPreviewIsServedFromItsOwnOrigin(t *testing.T) {
	p := newPreviewEnv(t, 3000)
	_, raw := p.issue(t, 3000)
	called := false
	p.f.previewForward = func(w http.ResponseWriter, r *http.Request, _ string, _ int, _ string) {
		called = true
		w.WriteHeader(http.StatusNoContent)
	}
	tok, _ := p.issue(t, 3000)
	cookie := &http.Cookie{Name: "mp_" + p.id + "_3000", Value: tok}
	_ = raw

	// The API origin never serves /preview, even with a valid cookie: a
	// page the agent serves there would share the UI's sessionStorage.
	req := httptest.NewRequest("GET", "/preview/"+p.id+"/3000/", nil)
	req.Host = p.host
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	p.srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound || called {
		t.Fatalf("API origin served a preview: %d", rec.Code)
	}

	// The preview origin serves nothing but previews: no /api, no UI.
	for _, path := range []string{"/api/agents", "/api/config", "/", "/index.html"} {
		rec := httptest.NewRecorder()
		p.srv.PreviewHandler().ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("preview origin served %s: %d", path, rec.Code)
		}
	}
}

func TestPreviewIssueNeedsAPreviewListener(t *testing.T) {
	e := newWSSpawnEnv(t)
	srv := NewServer(e.f)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/agents/a/preview/3000", nil)
	req.Host = "localhost"
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotImplemented || !strings.Contains(rec.Body.String(), "preview_unconfigured") {
		t.Fatalf("no listener = %d %s", rec.Code, rec.Body)
	}
}

func TestPreviewOriginUsesTheCallersHostAndScheme(t *testing.T) {
	s := &Server{}
	req := httptest.NewRequest("GET", "/", nil)
	req.Host = "bridge.lan:7700"
	if got, _ := s.previewOrigin(req, 9000, "a"); got != "http://bridge.lan:9000" {
		t.Fatalf("origin = %q", got)
	}
	req.TLS = &tls.ConnectionState{}
	req.Host = "[2001:db8::1]:7700"
	if got, _ := s.previewOrigin(req, 9000, "a"); got != "https://[2001:db8::1]:9000" {
		t.Fatalf("v6 origin = %q", got)
	}
	s.publicURLBase = "https://studio.example.com"
	if got, _ := s.previewOrigin(req, 9000, "a"); got != "https://studio.example.com:9000" {
		t.Fatalf("public origin = %q", got)
	}
}

func TestPreviewOriginCarriesTheTokenOnLocalhost(t *testing.T) {
	s := &Server{}
	req := httptest.NewRequest("GET", "/", nil)
	req.Host = "localhost:7700"
	a, inHost := s.previewOrigin(req, 9000, "aaaa")
	b, _ := s.previewOrigin(req, 9000, "bbbb")
	if !inHost || a != "http://paaaa.localhost:9000" || a == b {
		t.Fatalf("origins %q, %q (inHost %v)", a, b, inHost)
	}
	req.Host = "x.localhost:7700"
	if got, _ := s.previewOrigin(req, 9000, "aaaa"); got != a {
		t.Fatalf("from a localhost subdomain: %q, want %q", got, a)
	}
	for _, h := range []string{"127.0.0.1:7700", "[::1]:7700"} {
		req.Host = h
		if got, in := s.previewOrigin(req, 9000, "aaaa"); got != a || !in {
			t.Fatalf("loopback %s: %q, want %q", h, got, a)
		}
	}
	req.Host = "192.168.1.5:7700"
	if got, in := s.previewOrigin(req, 9000, "aaaa"); got != "http://192.168.1.5:9000" || in {
		t.Fatalf("a LAN IP cannot be subdivided: %q", got)
	}
}

// issueURL is the whole URL an issue request answers with, whatever origin
// it names.
func (p *previewEnv) issueURL(t *testing.T) string {
	t.Helper()
	rec := p.do("POST", "/api/agents/"+p.id+"/preview/"+strconv.Itoa(p.port), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("issue = %d %s", rec.Code, rec.Body)
	}
	var out struct{ URL string }
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("body %s: %v", rec.Body, err)
	}
	return out.URL
}

func TestAPreviewURLNamesTheOrigin(t *testing.T) {
	p := newPreviewEnv(t, 3000)
	if err := p.srv.SetPreviewURL("https://preview.example.com/"); err != nil {
		t.Fatal(err)
	}
	raw := p.issueURL(t)
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if u.Scheme != "https" || u.Host != "preview.example.com" {
		t.Fatalf("issued URL %q does not name the configured origin", raw)
	}
	if want := "/preview/" + p.id + "/3000/"; !strings.HasPrefix(u.Path, want) {
		t.Fatalf("issued URL %q is not a preview of this agent", raw)
	}
}

func TestAPreviewURLKeepsTheToken(t *testing.T) {
	p := newPreviewEnv(t, 3000)
	// The configured origin cannot carry the token in its host name, as a
	// localhost one would, so the link keeps its ?t=.
	if err := p.srv.SetPreviewURL("https://preview.example.com"); err != nil {
		t.Fatal(err)
	}
	rec := p.do("POST", "/api/agents/"+p.id+"/preview/3000", func(r *http.Request) {
		r.Host = "localhost:7700"
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("issue = %d %s", rec.Code, rec.Body)
	}
	var out struct{ URL string }
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(out.URL)
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != "preview.example.com" {
		t.Fatalf("issued URL %q does not name the configured origin", out.URL)
	}
	if tok := u.Query().Get("t"); len(tok) < 30 {
		t.Fatalf("issued URL %q carries no token", out.URL)
	}
}

func TestAPreviewTemplateParses(t *testing.T) {
	for _, tc := range []struct {
		base                   string
		scheme, prefix, suffix string
		port                   string
		// folded is set for a base whose host is not all lower case: DNS is
		// case-insensitive, so the template normalises the name it emits.
		folded bool
	}{
		{"https://p{token}.preview.example.com", "https", "p", ".preview.example.com", "", false},
		{"http://{token}.p.example.com:8445", "http", "", ".p.example.com", "8445", false},
		{"https://P{token}.Preview.Example.com", "https", "p", ".preview.example.com", "", true},
	} {
		tmpl, ok, err := parsePreviewTemplate(tc.base)
		if err != nil || !ok {
			t.Fatalf("parsePreviewTemplate(%q) = %+v, %v, %v", tc.base, tmpl, ok, err)
		}
		if tmpl.Scheme != tc.scheme || tmpl.Prefix != tc.prefix || tmpl.Suffix != tc.suffix || tmpl.Port != tc.port {
			t.Fatalf("parsePreviewTemplate(%q) = %+v", tc.base, tmpl)
		}
		if err := CheckPreviewURL(tc.base); err != nil {
			t.Fatalf("CheckPreviewURL(%q) = %v", tc.base, err)
		}
		// The template names an origin, and reads the token back out of it.
		origin := tmpl.Origin("ab12cd")
		want := strings.Replace(tc.base, "{token}", "ab12cd", 1)
		if tc.folded {
			if !strings.EqualFold(origin, want) {
				t.Fatalf("Origin(%q) = %q, want %q", tc.base, origin, want)
			}
		} else if origin != want {
			t.Fatalf("Origin(%q) = %q, want %q", tc.base, origin, want)
		}
		u, err := url.Parse(origin)
		if err != nil {
			t.Fatalf("parse %q: %v", origin, err)
		}
		if tok, ok := tmpl.Token(u.Host); !ok || tok != "ab12cd" {
			t.Fatalf("Token(%q) = %q, %v", u.Host, tok, ok)
		}
		// DNS is case-insensitive, so the name may arrive in any case.
		if tok, ok := tmpl.Token(strings.ToUpper(u.Host)); !ok || tok != "ab12cd" {
			t.Fatalf("Token(%q) = %q, %v", strings.ToUpper(u.Host), tok, ok)
		}
		// Only a lower-case hex middle is a token: nothing else is one of
		// ours, and an empty middle is no token at all.
		for _, bad := range []string{"p" + tmpl.Suffix, "p" + strings.Repeat("0", 8) + "X" + tmpl.Suffix} {
			if _, ok := tmpl.Token(bad); ok {
				t.Errorf("Token(%q) accepted", bad)
			}
		}
	}

	if _, ok, err := parsePreviewTemplate("https://preview.example.com"); ok || err != nil {
		t.Fatalf("a plain origin parsed as a template: %v, %v", ok, err)
	}

	for _, base := range []string{
		"https://p{token}.{token}.preview.example.com", // twice
		"https://a.{token}.preview.example.com",        // not the first label
		"https://p.preview.example.com/{token}",        // in the path
		"ftp://p{token}.preview.example.com",           // not http(s)
		"p{token}.preview.example.com",                 // no scheme at all
		"https://{token}.*.preview.example.com",        // a wildcard is no label
		"https://p{token}.preview.example.com:99999",   // a port out of range
	} {
		if _, ok, err := parsePreviewTemplate(base); ok || err == nil {
			t.Errorf("parsePreviewTemplate(%q) = ok %v, err %v", base, ok, err)
		}
		if err := CheckPreviewURL(base); err == nil {
			t.Errorf("CheckPreviewURL(%q) accepted", base)
		}
	}
	// A refusal names what the operator wrote, not what {token} stands in for.
	if _, _, err := parsePreviewTemplate("https://p{token}.preview.example.com:99999"); err == nil ||
		!strings.Contains(err.Error(), "https://p{token}.preview.example.com:99999") ||
		strings.Contains(err.Error(), "p0.preview.example.com") {
		t.Errorf("refusal names the substituted URL: %v", err)
	}
}

func TestAPreviewTemplateNamesEachPreviewsOrigin(t *testing.T) {
	p := newPreviewEnv(t, 3000)
	if err := p.srv.SetPreviewURL("https://p{token}.preview.example.com"); err != nil {
		t.Fatal(err)
	}
	want := "/preview/" + p.id + "/3000/"
	seen := map[string]bool{}
	for i := 0; i < 2; i++ {
		raw := p.issueURL(t)
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("parse %q: %v", raw, err)
		}
		host := u.Host
		if u.Scheme != "https" || !strings.HasPrefix(host, "p") || !strings.HasSuffix(host, ".preview.example.com") {
			t.Fatalf("issued URL %q is not on the template's origin", raw)
		}
		tok := strings.TrimSuffix(strings.TrimPrefix(host, "p"), ".preview.example.com")
		if !p.f.previewTokenValid(tok, p.id, 3000) {
			t.Fatalf("the host carries %q, which is not the token issued", tok)
		}
		if u.Path != want || u.RawQuery != "" {
			t.Fatalf("issued URL %q, want %s with no ?t=", raw, want)
		}
		seen[host] = true
	}
	if len(seen) != 2 {
		t.Fatalf("two previews shared an origin: %v", seen)
	}
}

func TestThePreviewListenerReadsATemplatedHost(t *testing.T) {
	p := newPreviewEnv(t, 3000)
	if err := p.srv.SetPreviewURL("https://p{token}.preview.example.com"); err != nil {
		t.Fatal(err)
	}
	var hits []string
	p.f.previewForward = func(w http.ResponseWriter, r *http.Request, id string, port int, rest string) {
		hits = append(hits, id+"|"+strconv.Itoa(port)+"|"+rest)
		w.WriteHeader(http.StatusNoContent)
	}
	raw := p.issueURL(t)
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	rec := p.do("GET", u.Path+"app.js", func(r *http.Request) { r.Host = u.Host })
	if rec.Code != http.StatusNoContent {
		t.Fatalf("templated host = %d %s", rec.Code, rec.Body)
	}
	if len(hits) != 1 || hits[0] != p.id+"|3000|/app.js" {
		t.Fatalf("hits = %v", hits)
	}
	// A wrong token, and a name that is not the template, reach nothing.
	for _, host := range []string{
		"p" + strings.Repeat("0", 48) + ".preview.example.com",
		"preview.example.com",
	} {
		if rec := p.do("GET", u.Path, func(r *http.Request) { r.Host = host }); rec.Code != http.StatusNotFound {
			t.Errorf("host %s = %d, want 404", host, rec.Code)
		}
	}
	if len(hits) != 1 {
		t.Fatalf("a refused request reached the agent: %v", hits)
	}
}

// TestAPreviewTemplateOnLocalhostAuthenticates: a template that ends in
// .localhost is a shape the localhost rule knows no token for (it reads only
// p<token>.localhost), so the template is consulted first. Its link's host
// authenticates the agent it was issued for, and a wrong token on the same
// name is no way in.
func TestAPreviewTemplateOnLocalhostAuthenticates(t *testing.T) {
	p := newPreviewEnv(t, 3000)
	if err := p.srv.SetPreviewURL("https://{token}.preview.localhost"); err != nil {
		t.Fatal(err)
	}
	hits := 0
	p.f.previewForward = func(w http.ResponseWriter, r *http.Request, id string, port int, rest string) {
		hits++
		w.WriteHeader(http.StatusNoContent)
	}
	raw := p.issueURL(t)
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	if u.Scheme != "https" || u.RawQuery != "" {
		t.Fatalf("issued URL %q, want the template's own origin and no ?t=", raw)
	}
	host := u.Hostname()
	if !strings.HasSuffix(host, ".preview.localhost") {
		t.Fatalf("host = %q, want <token>.preview.localhost", host)
	}
	tok := strings.TrimSuffix(host, ".preview.localhost")
	if !p.f.previewTokenValid(tok, p.id, 3000) {
		t.Fatalf("the host carries %q, which is not the token issued", tok)
	}
	// The link's own host is the credential: no cookie, no ?t=.
	if rec := p.do("GET", u.Path, func(r *http.Request) { r.Host = u.Host }); rec.Code != http.StatusNoContent {
		t.Fatalf("the link's own host = %d %s", rec.Code, rec.Body)
	}
	if hits != 1 {
		t.Fatalf("hits = %d, want the agent reached once", hits)
	}
	// Another hex token, one wearing the p the localhost rule wants, and the
	// bare name are all refused.
	for _, host := range []string{
		strings.Repeat("0", 48) + ".preview.localhost",
		"p" + strings.Repeat("0", 48) + ".preview.localhost",
		"preview.localhost",
	} {
		if rec := p.do("GET", u.Path, func(r *http.Request) { r.Host = host }); rec.Code != http.StatusNotFound {
			t.Errorf("host %s = %d, want 404", host, rec.Code)
		}
	}
	if hits != 1 {
		t.Fatalf("a refused host reached the agent: %d", hits)
	}
}

// TestAPreviewTemplateTokenNeedsItsPrefix: a host carrying a live token but
// lacking the template's prefix is not a name the template reads a token from,
// so with no other credential the listener refuses it. A prefix and suffix that
// overlap on a short name read no token either, and do not run off the string.
func TestAPreviewTemplateTokenNeedsItsPrefix(t *testing.T) {
	p := newPreviewEnv(t, 3000)
	if err := p.srv.SetPreviewURL("https://p{token}.preview.example.com"); err != nil {
		t.Fatal(err)
	}
	hits := 0
	p.f.previewForward = func(w http.ResponseWriter, r *http.Request, _ string, _ int, _ string) {
		hits++
		w.WriteHeader(http.StatusNoContent)
	}
	raw := p.issueURL(t)
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	tok := strings.TrimSuffix(strings.TrimPrefix(u.Hostname(), "p"), ".preview.example.com")
	if !p.f.previewTokenValid(tok, p.id, 3000) {
		t.Fatalf("the host carries %q, which is not the token issued", tok)
	}
	// The same live token on the template's suffix, with no prefix, is no
	// host of this template's: it carries no credential, so it is a 404.
	if rec := p.do("GET", u.Path, func(r *http.Request) { r.Host = tok + ".preview.example.com" }); rec.Code != http.StatusNotFound {
		t.Errorf("unprefixed host = %d, want 404", rec.Code)
	}
	if hits != 0 {
		t.Fatalf("an unprefixed host reached the agent")
	}

	over, ok, err := parsePreviewTemplate("https://p{token}p.evil.com")
	if err != nil || !ok {
		t.Fatalf("parsePreviewTemplate = %+v, %v, %v", over, ok, err)
	}
	for _, host := range []string{"pp.evil.com", "p.evil.com", "pp.evil.com:8443", "p.evil.com:8443"} {
		if got, ok := over.Token(host); ok {
			t.Errorf("Token(%q) = %q, want no token", host, got)
		}
	}
}

func TestAPlainPreviewURLIsUnchanged(t *testing.T) {
	p := newPreviewEnv(t, 3000)
	if err := p.srv.SetPreviewURL("https://preview.example.com"); err != nil {
		t.Fatal(err)
	}
	raw := p.issueURL(t)
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	if u.Scheme != "https" || u.Host != "preview.example.com" {
		t.Fatalf("issued URL %q is not on the configured origin", raw)
	}
	if want := "/preview/" + p.id + "/3000/"; u.Path != want {
		t.Fatalf("issued URL %q, want the path %s", raw, want)
	}
	if tok := u.Query().Get("t"); len(tok) < 30 {
		t.Fatalf("issued URL %q carries no ?t= token", raw)
	}
	// The listener still authenticates it as one ?t= token on one name.
	if rec := p.do("GET", u.RequestURI(), func(r *http.Request) { r.Host = u.Host }); rec.Code != http.StatusFound {
		t.Fatalf("token request on the configured origin = %d %s", rec.Code, rec.Body)
	}
}

// TestAPreviewOriginHeaderNamesTheLink: the origin a caller reaches this
// daemon's preview listener through is the origin the issued link takes, in
// place of the daemon's own idea of it. A localhost name carries the token in
// the host, so the link needs no ?t=; any other host keeps it (one-daemon open
// question 1).
func TestAPreviewOriginHeaderNamesTheLink(t *testing.T) {
	p := newPreviewEnv(t, 3000)
	want := "/preview/" + p.id + "/3000/"

	t.Run("localhost", func(t *testing.T) {
		raw := p.issueNamingURL(t, "http://localhost:54400")
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("parse %q: %v", raw, err)
		}
		if u.Scheme != "http" || u.Port() != "54400" {
			t.Fatalf("issued URL %q is not on the origin the caller named", raw)
		}
		host := u.Hostname()
		if !strings.HasPrefix(host, "p") || !strings.HasSuffix(host, ".localhost") {
			t.Fatalf("host = %q, want p<token>.localhost", host)
		}
		tok := strings.TrimSuffix(strings.TrimPrefix(host, "p"), ".localhost")
		if !p.f.previewTokenValid(tok, p.id, 3000) {
			t.Fatalf("the host carries %q, which is not the token issued", tok)
		}
		if u.Path != want || u.RawQuery != "" {
			t.Fatalf("issued URL %q, want %s with no ?t=", raw, want)
		}
	})

	t.Run("another host", func(t *testing.T) {
		raw := p.issueNamingURL(t, "http://box.lan:54400")
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("parse %q: %v", raw, err)
		}
		if u.Scheme != "http" || u.Host != "box.lan:54400" {
			t.Fatalf("issued URL %q, want it on http://box.lan:54400", raw)
		}
		if u.Path != want {
			t.Fatalf("issued URL %q, want the path %s", raw, want)
		}
		if tok := u.Query().Get("t"); !p.f.previewTokenValid(tok, p.id, 3000) {
			t.Fatalf("the link carries %q, which is not the token issued", tok)
		}
	})
}

// TestThePreviewOriginHeaderKeepsItsScheme: the header names the way the
// caller will dial this daemon's preview listener, so the link carries that
// scheme. The request's own scheme says how it reached the daemon, which is a
// different hop: a plain-HTTP request naming an https origin still gets an
// https link (one-daemon open question 1).
func TestThePreviewOriginHeaderKeepsItsScheme(t *testing.T) {
	p := newPreviewEnv(t, 3000)
	want := "/preview/" + p.id + "/3000/"

	t.Run("another host", func(t *testing.T) {
		// The request is plain HTTP (p.do sends no TLS), so an https link
		// proves the header's scheme decided it and not the request's.
		raw := p.issueNamingURL(t, "https://box.lan:54400")
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("parse %q: %v", raw, err)
		}
		if u.Scheme != "https" || u.Host != "box.lan:54400" {
			t.Fatalf("issued URL %q, want it on https://box.lan:54400", raw)
		}
		if u.Path != want {
			t.Fatalf("issued URL %q, want the path %s", raw, want)
		}
		if tok := u.Query().Get("t"); !p.f.previewTokenValid(tok, p.id, 3000) {
			t.Fatalf("the link carries %q, which is not the token issued", tok)
		}
	})

	t.Run("localhost", func(t *testing.T) {
		raw := p.issueNamingURL(t, "https://localhost:54400")
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("parse %q: %v", raw, err)
		}
		if u.Scheme != "https" || u.Port() != "54400" {
			t.Fatalf("issued URL %q, want it on https://localhost:54400", raw)
		}
		host := u.Hostname()
		if !strings.HasPrefix(host, "p") || !strings.HasSuffix(host, ".localhost") {
			t.Fatalf("host = %q, want p<token>.localhost", host)
		}
		tok := strings.TrimSuffix(strings.TrimPrefix(host, "p"), ".localhost")
		if !p.f.previewTokenValid(tok, p.id, 3000) {
			t.Fatalf("the host carries %q, which is not the token issued", tok)
		}
		if u.Path != want || u.RawQuery != "" {
			t.Fatalf("issued URL %q, want %s with no ?t=", raw, want)
		}
	})
}

// TestATemplatedPreviewOriginHeaderNamesThePreviewsHost: a caller whose way in
// is a template gets a link on its own preview's name, with the token there
// and no ?t=, as a localhost name does (one-daemon open question 1).
func TestATemplatedPreviewOriginHeaderNamesThePreviewsHost(t *testing.T) {
	p := newPreviewEnv(t, 3000)
	want := "/preview/" + p.id + "/3000/"
	raw := p.issueNamingURL(t, "https://p{token}.preview.example.com")
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	if u.Scheme != "https" || u.Port() != "" {
		t.Fatalf("issued URL %q, want it on https://p<token>.preview.example.com", raw)
	}
	host := u.Hostname()
	if !strings.HasPrefix(host, "p") || !strings.HasSuffix(host, ".preview.example.com") {
		t.Fatalf("host = %q, want p<token>.preview.example.com", host)
	}
	tok := strings.TrimSuffix(strings.TrimPrefix(host, "p"), ".preview.example.com")
	if !p.f.previewTokenValid(tok, p.id, 3000) {
		t.Fatalf("the host carries %q, which is not the token issued", tok)
	}
	if u.Path != want || u.RawQuery != "" {
		t.Fatalf("issued URL %q, want %s with no ?t=", raw, want)
	}
	// A templated way in subdivides per preview, so the next one is another
	// origin.
	other, err := url.Parse(p.issueNamingURL(t, "https://p{token}.preview.example.com"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if other.Host == u.Host {
		t.Fatalf("two previews shared the origin %q", u.Host)
	}
}

// TestAPlainPreviewOriginHeaderWithoutAPort: a plain origin needs no port; the
// scheme's own is the one the link names.
func TestAPlainPreviewOriginHeaderWithoutAPort(t *testing.T) {
	p := newPreviewEnv(t, 3000)
	want := "/preview/" + p.id + "/3000/"
	for _, tc := range []struct{ origin, scheme, port string }{
		{"http://box.lan", "http", "80"},
		{"https://box.lan", "https", "443"},
	} {
		t.Run(tc.origin, func(t *testing.T) {
			raw := p.issueNamingURL(t, tc.origin)
			u, err := url.Parse(raw)
			if err != nil {
				t.Fatalf("parse %q: %v", raw, err)
			}
			if u.Scheme != tc.scheme || u.Hostname() != "box.lan" || u.Port() != tc.port {
				t.Fatalf("issued URL %q, want it on %s://box.lan:%s", raw, tc.scheme, tc.port)
			}
			if u.Path != want {
				t.Fatalf("issued URL %q, want the path %s", raw, want)
			}
			if tok := u.Query().Get("t"); !p.f.previewTokenValid(tok, p.id, 3000) {
				t.Fatalf("the link carries %q, which is not the token issued", tok)
			}
		})
	}
}

// TestABadPreviewOriginHeaderIsIgnored: a header that is neither a valid
// template nor an http origin with a host and a port in range is no way in, so
// the link is the one the daemon issues without it (one-daemon open question
// 1).
func TestABadPreviewOriginHeaderIsIgnored(t *testing.T) {
	p := newPreviewEnv(t, 3000)
	for _, origin := range []string{
		"http://box.lan:54400/x", // a path
		"http://box.lan:99999/",  // a port out of range
		"http://box.lan:0",       // a port below the range
		"http://box.lan:00",      // ...and one that parses as zero
		"ftp://box.lan:54400",    // not http
		"garbage",                // not an origin at all
		// Templates that are not one: a broken template is no more a way in
		// than a broken origin is.
		"https://p{token}.{token}.preview.example.com", // {token} twice
		"https://a.{token}.preview.example.com",        // {token} in a later label
		"https://p{token}.preview.example.com/x",       // a template with a path
		"ftp://p{token}.preview.example.com",           // a template that is not http
	} {
		t.Run(origin, func(t *testing.T) {
			raw := p.issueNamingURL(t, origin)
			u, err := url.Parse(raw)
			if err != nil {
				t.Fatalf("parse %q: %v", raw, err)
			}
			if u.Scheme != "http" || u.Host != "example.com:9911" {
				t.Fatalf("issued URL %q, want the origin the request alone names", raw)
			}
			if tok := u.Query().Get("t"); !p.f.previewTokenValid(tok, p.id, 3000) {
				t.Fatalf("the link carries %q, which is not the token issued", tok)
			}
		})
	}
}

// TestTheHeaderWinsOverThePreviewURL: a configured public origin is what the
// daemon publishes, but a caller that knows its own way in is answered with
// that: the header decides (one-daemon open question 1).
func TestTheHeaderWinsOverThePreviewURL(t *testing.T) {
	p := newPreviewEnv(t, 3000)
	if err := p.srv.SetPreviewURL("https://preview.example.com"); err != nil {
		t.Fatal(err)
	}
	published, err := url.Parse(p.issueURL(t))
	if err != nil {
		t.Fatal(err)
	}
	if published.Host != "preview.example.com" {
		t.Fatalf("issued URL %q, want the configured origin without a header", published)
	}

	raw := p.issueNamingURL(t, "http://box.lan:54400")
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	if u.Host != "box.lan:54400" {
		t.Fatalf("issued URL %q, want the caller's own origin over the preview URL", raw)
	}
}

func TestCheckPreviewURLRefusesAPath(t *testing.T) {
	for _, base := range []string{
		"https://preview.example.com/x",
		"https://preview.example.com/?x=1",
		"ftp://preview.example.com",
		// A browser discards userinfo, so a link carrying it names an origin
		// the page would not be served from.
		"https://u@preview.example.com",
	} {
		if err := CheckPreviewURL(base); err == nil {
			t.Errorf("CheckPreviewURL(%q) accepted", base)
		}
	}
	for _, base := range []string{
		"https://preview.example.com",
		"https://preview.example.com/",
		"http://127.0.0.1:9911",
	} {
		if err := CheckPreviewURL(base); err != nil {
			t.Errorf("CheckPreviewURL(%q) = %v", base, err)
		}
	}
}

func TestPreviewOnLocalhostNeedsNoCookie(t *testing.T) {
	p := newPreviewEnvOnLoopback(t, 3000)
	var got []string
	p.f.previewForward = func(w http.ResponseWriter, r *http.Request, id string, port int, rest string) {
		got = append(got, id+"|"+rest)
		w.WriteHeader(http.StatusOK)
	}
	rec := p.do("POST", "/api/agents/"+p.id+"/preview/3000", func(r *http.Request) { r.Host = "localhost:7700" })
	if rec.Code != http.StatusOK {
		t.Fatalf("issue = %d %s", rec.Code, rec.Body)
	}
	var out struct{ URL string }
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(out.URL)
	if !strings.HasSuffix(u.Host, ".localhost:9911") || !strings.HasPrefix(u.Host, "p") || u.RawQuery != "" {
		t.Fatalf("url %q: want the token in the host and no query", out.URL)
	}
	if rec := p.do("GET", u.Path, func(r *http.Request) { r.Host = u.Host }); rec.Code != http.StatusOK {
		t.Fatalf("own origin = %d", rec.Code)
	}
	// Another token's origin, a bare localhost, and a cookie-less other
	// host label are refused.
	for _, host := range []string{"p" + strings.Repeat("0", 48) + ".localhost:9911", "localhost:9911", "agent.localhost:9911"} {
		if rec := p.do("GET", u.Path, func(r *http.Request) { r.Host = host }); rec.Code != http.StatusNotFound {
			t.Errorf("host %s = %d, want 404", host, rec.Code)
		}
	}
	// A direct request by loopback IP carries no token in its host.
	if rec := p.do("GET", u.Path, func(r *http.Request) { r.Host = "127.0.0.1:9911" }); rec.Code != http.StatusNotFound {
		t.Errorf("loopback IP host = %d, want 404", rec.Code)
	}
	// A token for another port is no use on this one.
	if rec := p.do("GET", "/preview/"+p.id+"/4000/", func(r *http.Request) { r.Host = u.Host }); rec.Code != http.StatusNotFound {
		t.Errorf("other port = %d", rec.Code)
	}
}

// ---- forwarding -----------------------------------------------------------

func listenPort(t *testing.T, ln net.Listener) int {
	t.Helper()
	return ln.Addr().(*net.TCPAddr).Port
}

func TestPreviewForwardProcessModeReachesThePort(t *testing.T) {
	var gotPath, gotQuery, gotAuth, gotCookie string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery = r.URL.Path, r.URL.RawQuery
		gotAuth, gotCookie = r.Header.Get("Authorization"), r.Header.Get("Cookie")
		_, _ = io.WriteString(w, "hello from the app")
	}))
	defer up.Close()
	port, _ := strconv.Atoi(strings.TrimPrefix(up.URL[strings.LastIndex(up.URL, ":"):], ":"))

	p := newPreviewEnv(t, port)
	tok, _ := p.issue(t, port)
	cookie := &http.Cookie{Name: "mp_" + p.id + "_" + strconv.Itoa(port), Value: tok}
	rec := p.do("GET", "/preview/"+p.id+"/"+strconv.Itoa(port)+"/a/b.css?x=1", func(r *http.Request) {
		r.AddCookie(cookie)
		r.AddCookie(&http.Cookie{Name: "session", Value: "keep"})
		r.Header.Set("Authorization", "Bearer bridge-secret")
	})
	if rec.Code != http.StatusOK || rec.Body.String() != "hello from the app" {
		t.Fatalf("forward = %d %q", rec.Code, rec.Body)
	}
	if gotPath != "/a/b.css" || gotQuery != "x=1" {
		t.Fatalf("upstream saw %q ? %q", gotPath, gotQuery)
	}
	if gotAuth != "" {
		t.Fatalf("Authorization leaked: %q", gotAuth)
	}
	if gotCookie != "session=keep" {
		t.Fatalf("upstream cookies = %q, want only the app's own", gotCookie)
	}
}

// TestForwardPreviewIgnoresAmbientProxy: a preview forward dials this machine
// directly. An HTTP_PROXY in the daemon's environment is for the daemon's own
// outbound calls, not for a loopback preview: consulting it would send a
// private page through whatever proxy the environment names (or, as here,
// fail outright against one that is not there).
func TestForwardPreviewIgnoresAmbientProxy(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "hello from the app")
	}))
	defer up.Close()
	port, _ := strconv.Atoi(strings.TrimPrefix(up.URL[strings.LastIndex(up.URL, ":"):], ":"))

	// A proxy that never answers: any request routed to it fails rather than
	// reaching the app.
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("http_proxy", "http://127.0.0.1:1")
	t.Setenv("NO_PROXY", "")

	p := newPreviewEnv(t, port)
	tok, _ := p.issue(t, port)
	rec := p.do("GET", "/preview/"+p.id+"/"+strconv.Itoa(port)+"/a.js", func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: "mp_" + p.id + "_" + strconv.Itoa(port), Value: tok})
	})
	if rec.Code != http.StatusOK || rec.Body.String() != "hello from the app" {
		t.Fatalf("forward with an ambient proxy = %d %q, want the app's own answer", rec.Code, rec.Body)
	}
}

func TestPreviewOnLocalhostSendsNoReferrer(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Referrer-Policy", "unsafe-url")
		_, _ = io.WriteString(w, "hi")
	}))
	defer up.Close()
	port, _ := strconv.Atoi(strings.TrimPrefix(up.URL[strings.LastIndex(up.URL, ":"):], ":"))
	p := newPreviewEnvOnLoopback(t, port)
	rec := p.do("POST", "/api/agents/"+p.id+"/preview/"+strconv.Itoa(port), func(r *http.Request) { r.Host = "127.0.0.1:7700" })
	var out struct{ URL string }
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(out.URL)
	rec = p.do("GET", u.Path, func(r *http.Request) { r.Host = u.Host })
	if rec.Code != http.StatusOK || rec.Body.String() != "hi" {
		t.Fatalf("forward = %d %q", rec.Code, rec.Body)
	}
	if got := rec.Header().Values("Referrer-Policy"); len(got) != 1 || got[0] != "no-referrer" {
		t.Fatalf("Referrer-Policy = %v, want only no-referrer", got)
	}
}

func TestPreviewForwardNothingListeningIs502(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := listenPort(t, ln)
	ln.Close()
	p := newPreviewEnv(t, port)
	tok, _ := p.issue(t, port)
	rec := p.do("GET", "/preview/"+p.id+"/"+strconv.Itoa(port)+"/", func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: "mp_" + p.id + "_" + strconv.Itoa(port), Value: tok})
	})
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("closed port = %d", rec.Code)
	}
}

// upgradeServer is a minimal WebSocket-style upgrader: it answers the
// handshake with 101 and then echoes bytes.
func upgradeServer(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			http.Error(w, "no upgrade", http.StatusBadRequest)
			return
		}
		hj := w.(http.Hijacker)
		conn, rw, err := hj.Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
		_ = rw.Flush()
		_, _ = io.Copy(conn, rw)
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln
}

// handshakeAndEcho dials addr, sends a WebSocket upgrade for path with the
// given cookie and checks that bytes echo back.
func handshakeAndEcho(t *testing.T, addr, host, path, cookie string) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	req := "GET " + path + " HTTP/1.1\r\nHost: " + host + "\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n" +
		"Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nCookie: " + cookie + "\r\n\r\n"
	if _, err := io.WriteString(conn, req); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(conn)
	status, err := br.ReadString('\n')
	if err != nil || !strings.Contains(status, "101") {
		t.Fatalf("handshake status %q, %v", status, err)
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if line == "\r\n" {
			break
		}
	}
	if _, err := io.WriteString(conn, "ping-through-the-proxy"); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len("ping-through-the-proxy"))
	if _, err := io.ReadFull(br, buf); err != nil || string(buf) != "ping-through-the-proxy" {
		t.Fatalf("echo %q, %v", buf, err)
	}
}

func TestPreviewForwardWebSocketUpgradePassesThrough(t *testing.T) {
	ln := upgradeServer(t)
	port := listenPort(t, ln)
	p := newPreviewEnv(t, port)
	tok, _ := p.issue(t, port)

	bridge := httptest.NewServer(p.srv.PreviewHandler())
	defer bridge.Close()
	cookie := "mp_" + p.id + "_" + strconv.Itoa(port) + "=" + tok
	addr := strings.TrimPrefix(bridge.URL, "http://")
	// Another host: the ?t= token and cookie path.
	handshakeAndEcho(t, addr, "bridge.lan:7700", "/preview/"+p.id+"/"+strconv.Itoa(port)+"/ws", cookie)
	// A localhost name: the token in the host, no cookie.
	handshakeAndEcho(t, addr, "p"+tok+".localhost:9911", "/preview/"+p.id+"/"+strconv.Itoa(port)+"/ws", "")
}

// ---- the sidecar's preview listener ---------------------------------------

func TestEgressPreviewHandlerForwardsDeclaredPortsOnly(t *testing.T) {
	var seen string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.URL.Path + "?" + r.URL.RawQuery + " auth=" + r.Header.Get(previewAuthHeader)
		_, _ = io.WriteString(w, "ok")
	}))
	defer up.Close()
	port, _ := strconv.Atoi(up.URL[strings.LastIndex(up.URL, ":")+1:])

	px := NewEgressProxy(nil, nil, nil, nil)
	px.SetPolicy(EgressPolicy{Agents: map[string]EgressAgentPolicy{
		"a1": {Token: "tok-a1", IP: "127.0.0.1", PreviewPorts: []int{port}},
		"a2": {Token: "tok-a2", IP: "127.0.0.1", PreviewPorts: []int{1}},
		"a3": {Token: "tok-a3", PreviewPorts: []int{port}}, // address not pinned yet
	}})
	h := httptest.NewServer(px.PreviewHandler())
	defer h.Close()

	get := func(path, auth string) (int, string) {
		req, _ := http.NewRequest("GET", h.URL+path, nil)
		if auth != "" {
			req.Header.Set(previewAuthHeader, auth)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	ps := strconv.Itoa(port)
	if code, body := get("/a1/"+ps+"/x/y?z=1", "tok-a1"); code != 200 || body != "ok" || seen != "/x/y?z=1 auth=" {
		t.Fatalf("declared port = %d %q (upstream saw %q)", code, body, seen)
	}
	if code, _ := get("/a1/"+strconv.Itoa(port+1)+"/", "tok-a1"); code != http.StatusForbidden {
		t.Fatalf("undeclared port = %d, want 403", code)
	}
	if code, _ := get("/a2/"+ps+"/", "tok-a2"); code != http.StatusForbidden {
		t.Fatalf("another agent's port list = %d, want 403", code)
	}
	if code, _ := get("/a1/"+ps+"/", ""); code != http.StatusNotFound {
		t.Fatalf("no auth = %d, want 404", code)
	}
	if code, _ := get("/a1/"+ps+"/", "tok-a2"); code != http.StatusNotFound {
		t.Fatalf("another agent's token = %d, want 404", code)
	}
	if code, _ := get("/nobody/"+ps+"/", "tok-a1"); code != http.StatusNotFound {
		t.Fatalf("unknown agent = %d, want 404", code)
	}
	if code, _ := get("/a3/"+ps+"/", "tok-a3"); code != http.StatusBadGateway {
		t.Fatalf("unpinned address = %d, want 502", code)
	}
}

func TestEgressPreviewHandlerWebSocketUpgradePassesThrough(t *testing.T) {
	ln := upgradeServer(t)
	port := listenPort(t, ln)
	px := NewEgressProxy(nil, nil, nil, nil)
	px.SetPolicy(EgressPolicy{Agents: map[string]EgressAgentPolicy{
		"a1": {Token: "tok", IP: "127.0.0.1", PreviewPorts: []int{port}},
	}})
	h := httptest.NewServer(px.PreviewHandler())
	defer h.Close()
	addr := strings.TrimPrefix(h.URL, "http://")
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	_, _ = io.WriteString(conn, "GET /a1/"+strconv.Itoa(port)+"/ws HTTP/1.1\r\nHost: x\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n"+previewAuthHeader+": tok\r\n\r\n")
	br := bufio.NewReader(conn)
	if status, _ := br.ReadString('\n'); !strings.Contains(status, "101") {
		t.Fatalf("status %q", status)
	}
}

// TestPreviewForwardContainerModeGoesThroughTheSidecar wires the bridge
// forwarder to a real sidecar handler and an upstream app.
func TestPreviewForwardContainerModeGoesThroughTheSidecar(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "app saw "+r.URL.Path)
	}))
	defer up.Close()
	port, _ := strconv.Atoi(up.URL[strings.LastIndex(up.URL, ":")+1:])

	p := newPreviewEnv(t, port)
	h := newEgressHost(p.f)
	h.tokenKey = []byte("0123456789abcdef0123456789abcdef")
	p.f.egress = h
	px := NewEgressProxy(nil, nil, nil, nil)
	px.SetPolicy(EgressPolicy{Agents: map[string]EgressAgentPolicy{
		p.id: {Token: h.tokenFor(p.id), IP: "127.0.0.1", PreviewPorts: []int{port}},
	}})
	sidecar := httptest.NewServer(px.PreviewHandler())
	defer sidecar.Close()
	sp, _ := strconv.Atoi(sidecar.URL[strings.LastIndex(sidecar.URL, ":")+1:])
	h.previewPort.Store(int32(sp))
	rt, err := p.f.runtimeForAgent(p.id)
	if err != nil {
		t.Fatal(err)
	}
	p.f.mu.Lock()
	rt.child.Containerized = true
	p.f.mu.Unlock()

	tok, _ := p.issue(t, port)
	rec := p.do("GET", "/preview/"+p.id+"/"+strconv.Itoa(port)+"/hello", func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: "mp_" + p.id + "_" + strconv.Itoa(port), Value: tok})
	})
	if rec.Code != http.StatusOK || rec.Body.String() != "app saw /hello" {
		t.Fatalf("via sidecar = %d %q", rec.Code, rec.Body)
	}

	// Without a published preview port the bridge says so instead of
	// reaching for a random loopback port.
	h.previewPort.Store(0)
	rec = p.do("GET", "/preview/"+p.id+"/"+strconv.Itoa(port)+"/hello", func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: "mp_" + p.id + "_" + strconv.Itoa(port), Value: tok})
	})
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("no preview port = %d", rec.Code)
	}
}

func TestEgressSidecarPublishesThePreviewListener(t *testing.T) {
	args := strings.Join(egressSidecarArgs("/host/state", "marshal-egress:dev"), " ")
	for _, want := range []string{"-p 127.0.0.1::8081", "--preview-listen :8081", "--listen :3128"} {
		if !strings.Contains(args, want) {
			t.Errorf("sidecar args lack %q:\n%s", want, args)
		}
	}
}

func TestParsePublishedPort(t *testing.T) {
	for in, want := range map[string]int{
		"127.0.0.1:49153\n":           49153,
		"0.0.0.0:49153\n[::]:49153\n": 49153,
		"":                            0,
		"no mapping":                  0,
		"127.0.0.1:99999":             0,
		"[::1]:8081\n":                8081,
		"127.0.0.1:notaport":          0,
	} {
		if got := parsePublishedPort(in); got != want {
			t.Errorf("parsePublishedPort(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestReadPreviewPortStoresTheHostPort(t *testing.T) {
	e := newWSSpawnEnv(t)
	e.imgs.out["port"] = "127.0.0.1:50321\n"
	h := newEgressHost(e.f)
	if !e.f.readPreviewPort(h, "docker") || h.previewPort.Load() != 50321 {
		t.Fatalf("port = %d", h.previewPort.Load())
	}
	e.imgs.out["port"] = ""
	h2 := newEgressHost(e.f)
	if e.f.readPreviewPort(h2, "docker") {
		t.Fatal("an empty mapping counted as published")
	}
}

func TestPreviewStopsWhenThePortIsNoLongerDeclared(t *testing.T) {
	p := newPreviewEnv(t, 3000)
	hits := 0
	p.f.previewForward = func(w http.ResponseWriter, r *http.Request, _ string, _ int, _ string) {
		hits++
		w.WriteHeader(http.StatusNoContent)
	}
	tok, _ := p.issue(t, 3000)
	get := func() int {
		return p.do("GET", "/preview/"+p.id+"/3000/", func(r *http.Request) {
			r.AddCookie(&http.Cookie{Name: "mp_" + p.id + "_3000", Value: tok})
		}).Code
	}
	if get() != http.StatusNoContent {
		t.Fatal("declared port was refused")
	}
	// The workspace drops the port.
	st := p.f.previewTokens()
	st.mu.Lock()
	st.ports[p.id] = previewPortsEntry{at: p.now}
	st.mu.Unlock()
	if get() != http.StatusNotFound || hits != 1 {
		t.Fatal("a port that is no longer declared was still served")
	}
	// Once the cache expires the declaration is read again.
	p.now = p.now.Add(previewPortsTTL + time.Second)
	if get() != http.StatusNoContent {
		t.Fatal("cache never refreshed")
	}
}

func TestPreviewRefusesOddAgentIDs(t *testing.T) {
	p := newPreviewEnv(t, 3000)
	for _, id := range []string{"a;b", "a%3Bb", "a b", ".."} {
		if _, _, _, ok := parsePreviewPath("/preview/" + id + "/3000/"); ok {
			t.Errorf("accepted agent id %q", id)
		}
	}
	if _, err := p.f.IssuePreview(ctlContext(t), "a;b", 3000); err == nil {
		t.Fatal("issued a token for an odd agent id")
	}
}

// TestAPublishedPreviewWithoutAnOriginIsRefused: a published Studio, reached
// from a device that is not this machine, gets an unavailable reason and the
// setup action before any link, and no token is minted for a link that could
// not open where it asked (plan 2, task 2).
func TestAPublishedPreviewWithoutAnOriginIsRefused(t *testing.T) {
	p := newPreviewEnvWithoutAnOrigin(t, 3000)

	rec := p.do("POST", "/api/agents/"+p.id+"/preview/3000", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("issue = %d %s, want 409", rec.Code, rec.Body)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	if body["code"] != "preview_unavailable" {
		t.Fatalf("code = %q, want preview_unavailable", body["code"])
	}
	if !strings.Contains(body["reason"], "no public preview origin") {
		t.Fatalf("reason = %q, want it to name the missing origin", body["reason"])
	}
	if !strings.Contains(body["action"], "preview_url") {
		t.Fatalf("action = %q, want the setup step", body["action"])
	}
	if _, ok := body["url"]; ok {
		t.Fatalf("a link was emitted for a device that cannot open it: %s", rec.Body)
	}

	// Nothing was minted: the refusal is not a link with a token hidden in it.
	tokens := p.f.previewTokens()
	tokens.mu.Lock()
	n := len(tokens.tokens)
	tokens.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d preview token(s) were minted for a refused link", n)
	}
}

// TestThePreviewCapabilitySaysWhatADeviceCanOpen: the hosts document answers
// what a preview link would name for the caller that asked — a published
// origin where there is one, a loopback origin on this machine, and the reason
// and setup step where there is neither (plan 2, task 2).
func TestThePreviewCapabilitySaysWhatADeviceCanOpen(t *testing.T) {
	t.Run("a published origin", func(t *testing.T) {
		p := newPreviewEnv(t, 3000)
		if err := p.srv.SetPreviewURL("https://p{token}.preview.example.com"); err != nil {
			t.Fatal(err)
		}
		capability := p.srv.previewCapability(p.request(t))
		if !capability.Available || !capability.Templated {
			t.Fatalf("capability = %+v, want an available templated origin", capability)
		}
		if capability.Origin != "https://p{token}.preview.example.com" {
			t.Fatalf("origin = %q, want the configured one", capability.Origin)
		}
	})

	t.Run("a caller on this machine", func(t *testing.T) {
		p := newPreviewEnvOnLoopback(t, 3000)
		capability := p.srv.previewCapability(p.request(t))
		if !capability.Available || !capability.Local {
			t.Fatalf("capability = %+v, want a local loopback preview", capability)
		}
		if capability.Reason != "" || capability.Action != "" {
			t.Fatalf("capability = %+v, want no refusal for a loopback caller", capability)
		}
	})

	t.Run("no origin at all", func(t *testing.T) {
		p := newPreviewEnvWithoutAnOrigin(t, 3000)
		capability := p.srv.previewCapability(p.request(t))
		if capability.Available {
			t.Fatalf("capability = %+v, want it unavailable", capability)
		}
		if !capability.Local {
			t.Fatal("a daemon with a preview listener still serves this machine")
		}
		if !strings.Contains(capability.Action, "preview_url") {
			t.Fatalf("action = %q, want the setup step", capability.Action)
		}
	})

	t.Run("no preview listener", func(t *testing.T) {
		s := NewServer(testFleet(t))
		capability := s.previewCapability(nil)
		if capability.Available || capability.Local {
			t.Fatalf("capability = %+v, want none at all", capability)
		}
		if !strings.Contains(capability.Action, "preview_listen") {
			t.Fatalf("action = %q, want the setup step", capability.Action)
		}
	})
}

// request is one request as the env's caller makes it, for the helpers that
// take an *http.Request rather than serving one.
func (p *previewEnv) request(t *testing.T) *http.Request {
	t.Helper()
	req := httptest.NewRequest("POST", "/api/agents/"+p.id+"/preview/3000", nil)
	req.Host = p.host
	return req
}

// TestARelayedPreviewFollowsTheHostsNewTunnelPort: a forwarded host's preview
// is reached by this daemon's loopback port for that host, and the tunnel
// helper allocates a new one when it reconnects. The recorded link must follow
// the port the report names now — never the one it named when the link was
// issued, which nothing is listening on any more (plan 2, task 2).
func TestARelayedPreviewFollowsTheHostsNewTunnelPort(t *testing.T) {
	s := NewServer(testFleet(t))
	if err := s.SetPreviewURL("https://p{token}.preview.example.com"); err != nil {
		t.Fatal(err)
	}
	tok := strings.Repeat("ab", 24)
	first := remotePreviewAt(t, "box", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "the first tunnel's page")
	}))
	reportHosts(t, s, first)
	s.recordPreviewRelay("box", "https://p"+tok+".preview.example.com/preview/a1/3000/")

	host := "p" + tok + ".preview.example.com"
	if rec := previewAs(s, host, "/preview/a1/3000/", nil); rec.Code != http.StatusOK ||
		rec.Body.String() != "the first tunnel's page" {
		t.Fatalf("the relay = %d %q, want the first tunnel's page", rec.Code, rec.Body.String())
	}

	// The tunnel reconnects on a port of its own, and the report says so.
	second := remotePreviewAt(t, "box", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "the second tunnel's page")
	}))
	if second.PreviewPort == first.PreviewPort {
		t.Skip("the fixture allocated one port twice")
	}
	reportHosts(t, s, second)

	if rec := previewAs(s, host, "/preview/a1/3000/", nil); rec.Code != http.StatusOK ||
		rec.Body.String() != "the second tunnel's page" {
		t.Fatalf("the relay = %d %q, want the port the report names now", rec.Code, rec.Body.String())
	}
}
