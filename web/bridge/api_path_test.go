package bridge

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestAPIPathWithEmptySegmentIsRefusedNotRedirected pins that an /api/ path
// the mux would clean is answered with a 400, not the mux's redirect. A
// browser reads an unasked-for redirect as the operator's proxy signing it
// out, which is what a credential id holding a slash once looked like: a
// Studio that said "signed out" and stayed that way after every reload.
func TestAPIPathWithEmptySegmentIsRefusedNotRedirected(t *testing.T) {
	srv, _, _, _ := newTestServer(t)
	handlers := map[string]http.Handler{
		"web listener": srv,
		"socket":       srv.SocketHandler(),
	}
	paths := []string{
		"/api/secrets/git//home/someone/projects/marshal-token",
		"/api/secrets/git/./token",
		"/api/secrets/git/../token",
	}
	for name, h := range handlers {
		for _, p := range paths {
			req := httptest.NewRequest(http.MethodPut, p, strings.NewReader(`{"value":"x"}`))
			req.Host = "localhost"
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("%s: PUT %s = %d %q, want 400", name, p, rec.Code, rec.Header().Get("Location"))
				continue
			}
			if !strings.Contains(rec.Body.String(), "malformed_path") {
				t.Errorf("%s: PUT %s body = %s, want the malformed_path code", name, p, rec.Body.String())
			}
		}
	}
}

// TestAPIPathWithAnEscapedSlashReachesItsRoute keeps an escaped slash inside
// one segment, as the mux reads it: the route answers the id, not this check.
func TestAPIPathWithAnEscapedSlashReachesItsRoute(t *testing.T) {
	srv, _, _, _ := newTestServer(t)
	req := httptest.NewRequest(http.MethodPut, "/api/secrets/git/..%2Fx", strings.NewReader(`{"value":"x"}`))
	req.Host = "localhost"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if strings.Contains(rec.Body.String(), "malformed_path") {
		t.Fatalf("an escaped slash was refused as a malformed path: %d %s", rec.Code, rec.Body.String())
	}
}

// TestAPIPathCleanAllowsATrailingSlash keeps the routes whose pattern ends in
// a slash reachable: only a path the mux would rewrite is refused.
func TestAPIPathCleanAllowsATrailingSlash(t *testing.T) {
	for p, want := range map[string]bool{
		"/api/secrets/git/token":  true,
		"/api/hosts/":             true,
		"/mcp":                    true,
		"/api/secrets/git//token": false,
		"/api//secrets":           false,
		"/api/./secrets":          false,
		"/api/secrets/../agents":  false,
	} {
		if got := apiPathIsClean(p); got != want {
			t.Errorf("apiPathIsClean(%q) = %v, want %v", p, got, want)
		}
	}
}
