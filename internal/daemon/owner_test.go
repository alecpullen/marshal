package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// ownerTestClient is a Client pointed at an httptest server.
func ownerTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return &Client{
		socket: "test",
		http:   srv.Client(),
		host:   strings.TrimPrefix(srv.URL, "http://"),
	}
}

func TestOwnerJSONDecodes(t *testing.T) {
	var gotMethod, gotPath, gotBody string
	c := ownerTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.Path
		data := make([]byte, 64)
		n, _ := r.Body.Read(data)
		gotBody = strings.TrimSpace(string(data[:n]))
		if auth := r.Header.Get("Authorization"); auth != "" {
			t.Errorf("Authorization = %q, want none", auth)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"p1","root":"/tmp/project"}`))
	})
	var out struct {
		ID   string `json:"id"`
		Root string `json:"root"`
	}
	err := c.OwnerJSON(context.Background(), http.MethodPost, "/api/projects", map[string]string{"root": "/tmp/project"}, &out)
	if err != nil {
		t.Fatalf("OwnerJSON: %v", err)
	}
	if gotMethod != http.MethodPost || gotPath != "/api/projects" {
		t.Errorf("request = %s %s, want POST /api/projects", gotMethod, gotPath)
	}
	if !strings.Contains(gotBody, `"/tmp/project"`) {
		t.Errorf("request body = %q, want it to carry the input", gotBody)
	}
	if out.ID != "p1" || out.Root != "/tmp/project" {
		t.Errorf("decoded %+v, want id p1 root /tmp/project", out)
	}
}

func TestOwnerJSONRefusalCarriesTheDaemonsWords(t *testing.T) {
	c := ownerTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":"the grant moved"}`))
	})
	err := c.OwnerJSON(context.Background(), http.MethodPut, "/api/clients/c/factory-grants/p", map[string]any{}, nil)
	var refusal *OwnerError
	if !errors.As(err, &refusal) {
		t.Fatalf("OwnerJSON error = %v, want *OwnerError", err)
	}
	if refusal.Status != http.StatusConflict {
		t.Errorf("Status = %d, want 409", refusal.Status)
	}
	if refusal.Detail != "the grant moved" {
		t.Errorf("Detail = %q, want the daemon's sentence", refusal.Detail)
	}
	if !strings.Contains(err.Error(), "the grant moved") {
		t.Errorf("Error() = %q, want it to carry the daemon's sentence", err.Error())
	}
}

func TestOwnerJSONNoContent(t *testing.T) {
	c := ownerTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	if err := c.OwnerJSON(context.Background(), http.MethodDelete, "/api/clients/c", nil, nil); err != nil {
		t.Fatalf("OwnerJSON: %v", err)
	}

	// A 204 with an out value decodes nothing rather than failing.
	var out json.RawMessage
	c = ownerTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	if err := c.OwnerJSON(context.Background(), http.MethodDelete, "/api/clients/c", nil, &out); err != nil {
		t.Fatalf("OwnerJSON with out: %v", err)
	}
}
