package bridge

import (
	"net/http"
	"testing"
)

// TestMarshalRoutesCheckTheirShape refuses a malformed request before it does
// anything: every route the Marshal page answers reads one strict body.
func TestMarshalRoutesCheckTheirShape(t *testing.T) {
	fx := newCoordinatorFixture(t)
	for path, body := range map[string]any{
		"/api/marshal/decisions/d-1/answer": map[string]any{},
		"/api/marshal/watching":             map[string]any{"pause": true},
	} {
		if rec := doReq(t, fx.srv, http.MethodPost, path, body, nil); rec.Code != http.StatusBadRequest {
			t.Errorf("POST %s with %v = %d, want 400", path, body, rec.Code)
		}
	}
	if rec := doReq(t, fx.srv, http.MethodGet, "/api/marshal/stories?since=not-a-time", nil, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("GET /api/marshal/stories with a bad since = %d, want 400", rec.Code)
	}
}
