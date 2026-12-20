package bridge

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// studioRequest is one request the Studio's client builds, recorded from the
// client itself by app/test/client/requests_test.dart.
//
// The record holds what the client states — the HTTP method, the path, the
// query keys and the body's top-level keys — and nothing about how a fake
// answered it. Replaying it against the real routes is what catches a path,
// a method or an envelope the bridge does not serve, which is the fault every
// recent Studio fix was (PR 215's `root`, the bare `{"drafts"}` list, the
// factory-ready `{"model"}` for `{"profile"}`).
type studioRequest struct {
	// Method is the BridgeClient method that made the request, so a failure
	// names the call a person would have used.
	Method string `json:"method"`
	// HTTP is the request method: GET, POST, PUT or DELETE.
	HTTP string `json:"http"`
	Path string `json:"path"`
	// Query holds the query parameter names, sorted.
	Query []string `json:"query"`
	// Body holds the body's top-level keys, sorted, or none when the request
	// carries no body.
	Body []string `json:"body"`
}

// TestStudioRequestsReachARoute replays every request the Studio's client
// builds against the server webbridge serves and fails on one no route
// accepts.
//
// A 405 is the shape a wrong method takes; a 404 whose body is the mux's own
// "404 page not found" is the shape a wrong path takes. Any other answer —
// including a handler's own 404 for an id the fixture does not hold — proves
// the route is there, which is all this test claims: what a route answers is
// the live suite's business.
func TestStudioRequestsReachARoute(t *testing.T) {
	f := studioFactoryFixture(t)
	records := readStudioRequests(t)
	if len(records) == 0 {
		t.Fatal("the client's request record is empty")
	}

	var failures []string
	for _, record := range records {
		path := record.Path
		if len(record.Query) > 0 {
			values := url.Values{}
			for _, key := range record.Query {
				values.Set(key, "1")
			}
			path += "?" + values.Encode()
		}
		var body any
		if len(record.Body) > 0 {
			body = map[string]any{}
		}
		// A route only the daemon's socket serves is replayed on the socket's
		// handler, which is where the Studio's own client reaches it: the
		// network listener answers it 404, and the forwarding surface refuses
		// it (coordinator_peer.go, one-daemon D10).
		handler := http.Handler(f.srv)
		if socketOnly(record.Path) {
			handler = f.srv.SocketHandler()
		}
		rec := doReqOn(t, handler, record.HTTP, path, body, f.headers())
		switch {
		case rec.Code == http.StatusMethodNotAllowed:
			failures = append(failures, record.Method+": "+record.HTTP+" "+record.Path+
				" is a route, but not for that method")
		case rec.Code == http.StatusNotFound && isMuxNotFound(rec.Body.String()):
			failures = append(failures, record.Method+": "+record.HTTP+" "+record.Path+
				" matches no route")
		case rec.Code >= 300 && rec.Code < 400:
			// The replay does not follow redirects, so a 301 or 308 is a path
			// the mux answers only by cleaning it up: the client's own path is
			// not the one the route is registered at.
			failures = append(failures, record.Method+": "+record.HTTP+" "+record.Path+
				" redirects to "+rec.Header().Get("Location"))
		}
	}
	if len(failures) > 0 {
		t.Fatalf("%d of %d client requests reach no route:\n  %s\n\n"+
			"Regenerate web/bridge/testdata/studio_requests.json only once the "+
			"client and the bridge agree:\n"+
			"  cd app && UPDATE_STUDIO_REQUESTS=1 flutter test test/client/requests_test.dart",
			len(failures), len(records), strings.Join(failures, "\n  "))
	}
}

// doReqOn is doReq through the handler given rather than the web listener:
// a route only the socket serves is replayed on the socket's handler, the way
// the Studio's client reaches it.
func doReqOn(t *testing.T, h http.Handler, method, path string, body any, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var data []byte
	if body != nil {
		var err error
		data, err = json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(data))
	req.Host = "localhost"
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// isMuxNotFound reports whether body is the answer http.ServeMux gives a path
// no pattern matches, rather than a handler's own JSON 404.
func isMuxNotFound(body string) bool {
	return strings.TrimSpace(body) == "404 page not found"
}

// readStudioRequests reads the record app/test/client/requests_test.dart
// writes.
func readStudioRequests(t *testing.T) []studioRequest {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "studio_requests.json"))
	if err != nil {
		t.Fatalf("read the client's request record: %v", err)
	}
	var records []studioRequest
	if err := json.Unmarshal(raw, &records); err != nil {
		t.Fatalf("decode the client's request record: %v", err)
	}
	for _, record := range records {
		if record.Method == "" || record.HTTP == "" || record.Path == "" {
			t.Fatalf("the client's request record holds an incomplete entry: %+v", record)
		}
	}
	return records
}
