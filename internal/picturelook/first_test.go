package picturelook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"marshal/internal/app/config"
	"marshal/internal/llm/routing"
)

func realPicture(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(1, 1, color.RGBA{9, 8, 7, 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "screen.png")
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// decideTestServer answers systemone requests and records each body.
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

func TestFirstAsksTheFourQuestions(t *testing.T) {
	var bodies []map[string]any
	srv := decideTestServer(t, 200, `{"answers":{
		"fault":{"type":"noul","noul":0.9},
		"cutoff":{"type":"noul","noul":0.8},
		"overlap":{"type":"noul","noul":0.1},
		"contrast":{"type":"noul","noul":0.2}}}`, &bodies)
	pic := realPicture(t)
	cfg := decideConfig(map[string]config.ProviderConfig{
		"d": {Type: "ollama", BaseURL: srv.URL},
	}, true)

	ans, err := First(context.Background(), cfg, FirstRequest{Models: []string{"d/clef-2"}, After: pic})
	if err != nil {
		t.Fatalf("First: %v", err)
	}
	if ans.Model != "d/clef-2" {
		t.Fatalf("model = %q", ans.Model)
	}
	if ans.Scores["fault"] != 0.9 || ans.Scores["cutoff"] != 0.8 || ans.Scores["overlap"] != 0.1 || ans.Scores["contrast"] != 0.2 {
		t.Fatalf("scores = %v", ans.Scores)
	}
	if len(bodies) != 1 {
		t.Fatalf("requests = %d, want 1", len(bodies))
	}
	if bodies[0]["state"] != "A screenshot of one screen of an app." {
		t.Fatalf("state = %v", bodies[0]["state"])
	}
	qs, _ := bodies[0]["questions"].(map[string]any)
	if len(qs) != 4 {
		t.Fatalf("questions = %v, want four", qs)
	}
	for _, name := range []string{"fault", "cutoff", "overlap", "contrast"} {
		if _, ok := qs[name]; !ok {
			t.Fatalf("missing question %q in %v", name, qs)
		}
	}
}

func TestFirstTriesTheFallback(t *testing.T) {
	var firstBodies, secondBodies []map[string]any
	bad := decideTestServer(t, 500, "boom", &firstBodies)
	good := decideTestServer(t, 200, `{"answers":{
		"fault":{"type":"noul","noul":0.1},
		"cutoff":{"type":"noul","noul":0.1},
		"overlap":{"type":"noul","noul":0.1},
		"contrast":{"type":"noul","noul":0.1}}}`, &secondBodies)
	pic := realPicture(t)
	cfg := decideConfig(map[string]config.ProviderConfig{
		"one": {Type: "ollama", BaseURL: bad.URL},
		"two": {Type: "ollama", BaseURL: good.URL},
	}, true)

	ans, err := First(context.Background(), cfg, FirstRequest{Models: []string{"one/clef-2", "two/clef-2"}, After: pic})
	if err != nil {
		t.Fatalf("First: %v", err)
	}
	if ans.Model != "two/clef-2" {
		t.Fatalf("model = %q, want two/clef-2", ans.Model)
	}
	if len(firstBodies) != 1 || len(secondBodies) != 1 {
		t.Fatalf("requests = %d then %d, want 1 and 1", len(firstBodies), len(secondBodies))
	}
}

func TestFirstRefusesRemoteWhenBlocked(t *testing.T) {
	srv := decideTestServer(t, 200, `{"answers":{}}`, nil)
	pic := realPicture(t)
	cfg := decideConfig(map[string]config.ProviderConfig{
		"remote": {Type: "ollama", BaseURL: "https://ollama.com"},
		"local":  {Type: "ollama", BaseURL: srv.URL},
	}, false)

	_, err := First(context.Background(), cfg, FirstRequest{Models: []string{"remote/clef-2", "local/clef-2"}, After: pic})
	if !errors.Is(err, routing.ErrRemoteProviderBlocked) {
		t.Fatalf("err = %v, want ErrRemoteProviderBlocked", err)
	}
}

func TestFirstReturnsTheLastError(t *testing.T) {
	one := decideTestServer(t, 500, "first failed", nil)
	two := decideTestServer(t, 503, "last failed", nil)
	pic := realPicture(t)
	cfg := decideConfig(map[string]config.ProviderConfig{
		"one": {Type: "ollama", BaseURL: one.URL},
		"two": {Type: "ollama", BaseURL: two.URL},
	}, true)

	_, err := First(context.Background(), cfg, FirstRequest{Models: []string{"one/clef-2", "two/clef-2"}, After: pic})
	if err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("err = %v, want the last error", err)
	}
}
