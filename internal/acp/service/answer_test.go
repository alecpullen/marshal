package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
)

// answerServer serves one streaming chat completion, recording the request.
func answerServer(t *testing.T, text string, seen *map[string]any) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if seen != nil {
			_ = json.Unmarshal(body, seen)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		chunk := map[string]any{
			"choices": []any{map[string]any{
				"index": 0,
				"delta": map[string]any{"content": text},
			}},
		}
		raw, _ := json.Marshal(chunk)
		_, _ = w.Write([]byte("data: " + string(raw) + "\n\ndata: [DONE]\n\n"))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// answerHost builds a host over a session whose config has one provider
// pointing at baseURL.
func answerHost(t *testing.T, baseURL string) *Host {
	t.Helper()
	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"local": {Type: "openai_compatible", BaseURL: baseURL + "/v1", APIKey: "sk-test"},
	}
	st := session.New(cfg, t.TempDir(), time.Unix(100, 0), session.Persistence{SessionID: "s1"})
	h, _ := New(Deps{State: st, Auth: newTestAuth()})
	return h
}

func TestAnswerOnceSendsNoTools(t *testing.T) {
	var body map[string]any
	srv := answerServer(t, "the answer", &body)
	h := answerHost(t, srv.URL)

	text, err := h.AnswerOnce(context.Background(), acpwire.AnswerOnceParams{
		Provider:  "local",
		Model:     "m1",
		System:    "system words",
		Prompt:    "question words",
		MaxTokens: 123,
	})
	if err != nil {
		t.Fatalf("AnswerOnce: %v", err)
	}
	if text != "the answer" {
		t.Fatalf("text = %q, want the model's words", text)
	}
	if _, ok := body["tools"]; ok {
		t.Fatalf("request carried tools: %v", body["tools"])
	}
	if got, _ := body["model"].(string); got != "m1" {
		t.Errorf("model = %q, want m1", got)
	}
	if got, _ := body["max_tokens"].(float64); got != 123 {
		t.Errorf("max_tokens = %v, want 123", got)
	}
	msgs, _ := body["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("messages = %v, want system and user", msgs)
	}
}

func TestAnswerOnceSendsASessionID(t *testing.T) {
	var gotSession string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotSession = r.Header.Get("x-opencode-session")
		w.Header().Set("Content-Type", "text/event-stream")
		chunk := map[string]any{
			"choices": []any{map[string]any{
				"index": 0,
				"delta": map[string]any{"content": "ok"},
			}},
		}
		raw, _ := json.Marshal(chunk)
		_, _ = w.Write([]byte("data: " + string(raw) + "\n\ndata: [DONE]\n\n"))
	}))
	t.Cleanup(srv.Close)
	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"opencode-go": {Type: "openai_compatible", BaseURL: srv.URL + "/v1", APIKey: "sk-test"},
	}
	st := session.New(cfg, t.TempDir(), time.Unix(100, 0), session.Persistence{SessionID: "s1"})
	h, _ := New(Deps{State: st, Auth: newTestAuth()})

	if _, err := h.AnswerOnce(context.Background(), acpwire.AnswerOnceParams{
		Provider: "opencode-go", Model: "m", Prompt: "p", MaxTokens: 10,
	}); err != nil {
		t.Fatalf("AnswerOnce: %v", err)
	}
	if gotSession == "" {
		t.Fatal("request carried no x-opencode-session header")
	}
}

func TestAnswerOnceRefusesABlockedRemoteProvider(t *testing.T) {
	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"remote": {Type: "openai_compatible", BaseURL: "https://api.example.com/v1", APIKey: "sk-test"},
	}
	st := session.New(cfg, t.TempDir(), time.Unix(100, 0), session.Persistence{SessionID: "s1"})
	h, _ := New(Deps{State: st, Auth: newTestAuth()})

	_, err := h.AnswerOnce(context.Background(), acpwire.AnswerOnceParams{
		Provider: "remote", Model: "m", Prompt: "p", MaxTokens: 10,
	})
	if err == nil {
		t.Fatal("AnswerOnce sent to a remote provider while remote_providers_allowed is false")
	}
	if !strings.Contains(err.Error(), "remote_providers_allowed") {
		t.Fatalf("error should name the privacy setting, got: %v", err)
	}
}

func TestAnswerOnceRefusesAnUnknownProvider(t *testing.T) {
	h := answerHost(t, "http://127.0.0.1:1")
	_, err := h.AnswerOnce(context.Background(), acpwire.AnswerOnceParams{
		Provider: "nope", Model: "m", Prompt: "p", MaxTokens: 10,
	})
	if err == nil {
		t.Fatal("AnswerOnce accepted an unknown provider")
	}
}

func TestAnswerOnceStopsWhenCancelled(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	h := answerHost(t, srv.URL)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := h.AnswerOnce(ctx, acpwire.AnswerOnceParams{
			Provider: "local", Model: "m", Prompt: "p", MaxTokens: 10,
		})
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("request never reached the provider")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("AnswerOnce returned nil after cancellation")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("AnswerOnce did not stop when cancelled")
	}
}
