package quickdecide

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"marshal/internal/app/config"
)

func decideTestServer(t *testing.T, status int, body string, bodies *[]map[string]any) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/systemone" {
			t.Errorf("path = %q, want /v1/systemone", r.URL.Path)
		}
		raw, _ := io.ReadAll(r.Body)
		var got map[string]any
		if err := json.Unmarshal(raw, &got); err == nil && bodies != nil {
			*bodies = append(*bodies, got)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func decideConfig(providers map[string]config.ProviderConfig, remote bool) config.Config {
	cfg := config.Default()
	cfg.Providers = providers
	cfg.Privacy.RemoteProvidersAllowed = remote
	return cfg
}

func TestNitAsksOneQuestion(t *testing.T) {
	var bodies []map[string]any
	srv := decideTestServer(t, 200, `{"answers":{"sendback":{"type":"noul","noul":0.86}}}`, &bodies)
	cfg := decideConfig(map[string]config.ProviderConfig{
		"d": {Type: "ollama", BaseURL: srv.URL},
	}, true)

	ans, err := Nit(context.Background(), cfg, NitRequest{
		Models: []string{"d/clef-2"},
		Title:  "The request never ends",
		Body:   "A long poll loop never exits.",
	})
	if err != nil {
		t.Fatalf("Nit: %v", err)
	}
	if ans.Model != "d/clef-2" || ans.Serious != 0.86 {
		t.Fatalf("answer = %+v", ans)
	}
	if len(bodies) != 1 {
		t.Fatalf("requests = %d, want 1", len(bodies))
	}
	var state struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}
	if err := json.Unmarshal([]byte(bodies[0]["state"].(string)), &state); err != nil {
		t.Fatalf("state is not JSON: %v", err)
	}
	if state.Title != "The request never ends" || state.Body != "A long poll loop never exits." {
		t.Fatalf("state = %+v", state)
	}
	qs, _ := bodies[0]["questions"].(map[string]any)
	if len(qs) != 1 {
		t.Fatalf("questions = %v, want one", qs)
	}
	q, ok := qs["sendback"].(map[string]any)
	if !ok {
		t.Fatalf("missing sendback in %v", qs)
	}
	if q["instructions"] != "Must this code review finding be fixed before the change merges?" {
		t.Fatalf("ask = %v", q["instructions"])
	}
	crit, _ := q["criteria"].(map[string]any)
	if crit["true"] != "It describes wrong behaviour, lost data, a broken contract, a missing required part, or a test that does not test what it claims." {
		t.Fatalf("true = %v", crit["true"])
	}
	if crit["false"] != "It is a small matter of style, naming, wording, a comment, or an optional improvement." {
		t.Fatalf("false = %v", crit["false"])
	}
}

func TestNitCutsALongBody(t *testing.T) {
	var bodies []map[string]any
	srv := decideTestServer(t, 200, `{"answers":{"sendback":{"type":"noul","noul":0.2}}}`, &bodies)
	cfg := decideConfig(map[string]config.ProviderConfig{
		"d": {Type: "ollama", BaseURL: srv.URL},
	}, true)

	body := "a" + strings.Repeat("é", maxNitBodyBytes)
	if _, err := Nit(context.Background(), cfg, NitRequest{Models: []string{"d/clef-2"}, Title: "t", Body: body}); err != nil {
		t.Fatalf("Nit: %v", err)
	}
	var state struct {
		Body string `json:"body"`
	}
	if err := json.Unmarshal([]byte(bodies[0]["state"].(string)), &state); err != nil {
		t.Fatalf("state is not JSON: %v", err)
	}
	if len(state.Body) > maxNitBodyBytes {
		t.Fatalf("body is %d bytes, want at most %d", len(state.Body), maxNitBodyBytes)
	}
	if !utf8.ValidString(state.Body) {
		t.Fatal("body was cut inside a character")
	}
	if len(state.Body) != maxNitBodyBytes-1 {
		t.Fatalf("body is %d bytes, want the whole characters before the cut", len(state.Body))
	}
}

func TestNitTriesTheFallback(t *testing.T) {
	var firstBodies, secondBodies []map[string]any
	bad := decideTestServer(t, 500, "boom", &firstBodies)
	good := decideTestServer(t, 200, `{"answers":{"sendback":{"type":"noul","noul":0.9}}}`, &secondBodies)
	cfg := decideConfig(map[string]config.ProviderConfig{
		"one": {Type: "ollama", BaseURL: bad.URL},
		"two": {Type: "ollama", BaseURL: good.URL},
	}, true)

	ans, err := Nit(context.Background(), cfg, NitRequest{Models: []string{"one/clef-2", "two/clef-2"}, Title: "t", Body: "b"})
	if err != nil {
		t.Fatalf("Nit: %v", err)
	}
	if ans.Model != "two/clef-2" || ans.Serious != 0.9 {
		t.Fatalf("answer = %+v", ans)
	}
	if len(firstBodies) != 1 || len(secondBodies) != 1 {
		t.Fatalf("requests = %d then %d, want 1 and 1", len(firstBodies), len(secondBodies))
	}
}
