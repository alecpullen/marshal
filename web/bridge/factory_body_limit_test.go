package bridge

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestFactoryBodyTooLargeIs413 proves every factory route that decodes a body
// answers 413 too_large for a body past factoryRequestLimit, not 400
// invalid_input (factory-polish R12).
func TestFactoryBodyTooLargeIs413(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	// A valid JSON string over the limit: the decoder must read past the limit
	// to find the string's end, which the MaxBytesReader refuses.
	oversized := `{"title":"` + strings.Repeat("x", factoryRequestLimit) + `"}`
	for _, tc := range []struct {
		name   string
		method string
		path   string
	}{
		{"create", http.MethodPost, "/api/factory/items"},
		{"command", http.MethodPost, "/api/factory/items/item-1/commands"},
		{"discard", http.MethodPost, "/api/factory/discard"},
		{"priority", http.MethodPost, "/api/factory/priority"},
		{"host settings", http.MethodPut, "/api/factory/host-settings"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := testJSONRequest(tc.method, tc.path, oversized)
			req.Header.Set("Authorization", "Bearer secret")
			w := httptest.NewRecorder()
			f.srv.ServeHTTP(w, req)
			if w.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("%s %s answered %d, body %s, want 413", tc.method, tc.path, w.Code, w.Body.String())
			}
			if !strings.Contains(w.Body.String(), `"code":"too_large"`) {
				t.Fatalf("%s %s body is %s, want code too_large", tc.method, tc.path, w.Body.String())
			}
			if strings.Contains(w.Body.String(), "malformed JSON") {
				t.Fatalf("%s %s reported the oversized body as malformed: %s", tc.method, tc.path, w.Body.String())
			}
		})
	}
}
