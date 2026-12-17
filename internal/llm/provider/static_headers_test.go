package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"marshal/internal/app/config"
)

// TestStaticHeadersReachTheConfiguredEndpoint pins the provider header path:
// the configured header reaches the base URL origin alongside the adapter's own
// headers, and a header the adapter set is never overridden.
func TestStaticHeadersReachTheConfiguredEndpoint(t *testing.T) {
	var got http.Header
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer target.Close()
	p, err := NewOpenAICompatible(Options{
		Name: "opencode-go", BaseURL: target.URL, APIKey: "sk-adapter",
		SessionID: "session-1",
		Headers: map[string]string{
			"X-Wait-For-Slot": "slot-1",
			"Authorization":   "Bearer configured",
		},
	})
	if err != nil {
		t.Fatalf("new provider: %v", err)
	}
	if _, err := p.Models(context.Background()); err != nil {
		t.Fatalf("models: %v", err)
	}
	if got.Get("X-Wait-For-Slot") != "slot-1" {
		t.Errorf("X-Wait-For-Slot = %q, want slot-1", got.Get("X-Wait-For-Slot"))
	}
	if got.Get("Authorization") != "Bearer sk-adapter" {
		t.Errorf("Authorization = %q, the configured header overrode the adapter's", got.Get("Authorization"))
	}
	if got.Get("x-opencode-session") != "session-1" {
		t.Errorf("x-opencode-session = %q, dynamic adapter headers must still behave", got.Get("x-opencode-session"))
	}
}

// TestStaticHeadersDoNotFollowACrossOriginRedirect pins the redirect rule: the
// configured header reaches the provider's own endpoint and not another origin
// after a redirect.
func TestStaticHeadersDoNotFollowACrossOriginRedirect(t *testing.T) {
	var reached, leaked string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked = r.Header.Get("X-Wait-For-Slot")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer other.Close()
	from := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = r.Header.Get("X-Wait-For-Slot")
		http.Redirect(w, r, other.URL+"/models", http.StatusFound)
	}))
	defer from.Close()
	p, err := NewOpenAICompatible(Options{
		Name: "opencode", BaseURL: from.URL,
		Headers: map[string]string{"X-Wait-For-Slot": "slot-1"},
	})
	if err != nil {
		t.Fatalf("new provider: %v", err)
	}
	if _, err := p.Models(context.Background()); err != nil {
		t.Fatalf("models: %v", err)
	}
	if reached != "slot-1" {
		t.Errorf("the intended endpoint got %q, want slot-1", reached)
	}
	if leaked != "" {
		t.Errorf("the redirect carried the header to another origin: %q", leaked)
	}
}

// TestStaticHeadersOnAnthropicAndOllama pins the same path on the other two
// supported protocols.
func TestStaticHeadersOnAnthropicAndOllama(t *testing.T) {
	for _, tc := range []struct {
		name  string
		build func(baseURL string, headers map[string]string) (Provider, error)
	}{
		{"anthropic", func(baseURL string, headers map[string]string) (Provider, error) {
			return NewAnthropic(Options{Name: "anthropic", BaseURL: baseURL, APIKey: "sk-ant", Headers: headers})
		}},
		{"ollama", func(baseURL string, headers map[string]string) (Provider, error) {
			return NewOllamaNative(Options{Name: "ollama", BaseURL: baseURL, Headers: headers})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = r.Header.Get("X-Wait-For-Slot")
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":[]}`))
			}))
			defer target.Close()
			p, err := tc.build(target.URL, map[string]string{"X-Wait-For-Slot": "slot-1"})
			if err != nil {
				t.Fatalf("new provider: %v", err)
			}
			if _, err := p.Models(context.Background()); err != nil {
				t.Fatalf("models: %v", err)
			}
			if got != "slot-1" {
				t.Errorf("X-Wait-For-Slot = %q, want slot-1", got)
			}
		})
	}
}

// TestFactoryPassesProviderHeaders pins the factory path: a provider config's
// headers reach the built provider and its endpoint.
func TestFactoryPassesProviderHeaders(t *testing.T) {
	var got string
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("X-Wait-For-Slot")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer target.Close()
	p, err := NewFromConfig("opencode", config.ProviderConfig{
		Type: "openai_compatible", BaseURL: target.URL,
		Headers: map[string]string{"X-Wait-For-Slot": "slot-1"},
	}, "", 0)
	if err != nil {
		t.Fatalf("new provider: %v", err)
	}
	if _, err := p.Models(context.Background()); err != nil {
		t.Fatalf("models: %v", err)
	}
	if got != "slot-1" {
		t.Errorf("X-Wait-For-Slot = %q, want slot-1", got)
	}
}
