package acp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/llm/provider"
)

// Each synthesis call builds its provider with a conversation identifier of its
// own: a provider that routes by conversation (OpenCode Zen) refuses a chat
// request without one, and two syntheses share nothing.
func TestHostSynthesizeReportNamesASessionPerCall(t *testing.T) {
	r, rec := newSynthTestReporter(t, synthTestConfig("ollama/default-model"))
	params := acpwire.SynthesizeReportParams{Role: acpwire.SynthesizeRoleImplementer, FinalMessage: "Guard added."}
	synthCall(t, r, params)
	synthCall(t, r, params)

	if len(rec.sessions) != 2 {
		t.Fatalf("provider built %d times, want 2", len(rec.sessions))
	}
	for i, id := range rec.sessions {
		if !strings.HasPrefix(id, "marshal-synthesize-") || len(id) <= len("marshal-synthesize-") {
			t.Fatalf("call %d session = %q, want a marshal-synthesize- identifier", i, id)
		}
	}
	if rec.sessions[0] == rec.sessions[1] {
		t.Fatalf("two calls shared session %q", rec.sessions[0])
	}
}

// The reporter's own provider wiring sends that identifier as
// x-opencode-session to an OpenCode provider. Before it did, an implementer on
// opencode-go finished its turn and then failed at the report step with HTTP
// 400 MissingSessionID.
func TestHostSynthesizeReportSendsTheOpencodeSession(t *testing.T) {
	var (
		mu      sync.Mutex
		headers []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !strings.HasSuffix(req.URL.Path, "/chat/completions") {
			http.NotFound(w, req)
			return
		}
		mu.Lock()
		headers = append(headers, req.Header.Get("x-opencode-session"))
		mu.Unlock()
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"test","message":"stop here"}}`))
	}))
	defer srv.Close()

	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"opencode-go": {Type: "openai_compatible", BaseURL: srv.URL, APIKey: "test-key", ToolCalling: true},
	}
	cfg.Models.Default = "opencode-go/hy4-flash"
	r := &SynthesizeReporter{
		home:          t.TempDir(),
		load:          func() (config.Config, error) { return cfg, nil },
		buildProvider: provider.NewFromConfigWithSession,
	}
	raw, err := json.Marshal(acpwire.SynthesizeReportParams{Role: acpwire.SynthesizeRoleImplementer, FinalMessage: "Guard added."})
	if err != nil {
		t.Fatalf("marshal params: %v", err)
	}
	// The endpoint refuses every request, so the synthesis fails; what matters
	// is what the requests carried.
	_, _ = r.SynthesizeReport(context.Background(), raw)

	mu.Lock()
	defer mu.Unlock()
	if len(headers) == 0 {
		t.Fatal("the synthesis sent no chat request")
	}
	for i, h := range headers {
		if !strings.HasPrefix(h, "marshal-synthesize-") {
			t.Fatalf("request %d x-opencode-session = %q, want the synthesis session", i, h)
		}
	}
}
