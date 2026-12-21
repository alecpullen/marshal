package provider

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestStreamErrorRendering(t *testing.T) {
	cases := []struct {
		err  StreamError
		want string
	}{
		{StreamError{Provider: "openscale", Code: "capacity", Type: "server_error", Message: "at capacity"}, `provider "openscale" returned stream error (code "capacity", type "server_error"): at capacity`},
		{StreamError{Provider: "p", Type: "overloaded_error", Message: "Overloaded"}, `provider "p" returned stream error (type "overloaded_error"): Overloaded`},
		{StreamError{Provider: "p", Message: "boom"}, `provider "p" returned stream error: boom`},
	}
	for _, tc := range cases {
		if got := tc.err.Error(); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}

func TestChatStreamingErrorChunkKeepsProviderAndCode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"error\":{\"message\":\"The model is temporarily at capacity.\",\"type\":\"server_error\",\"code\":503}}\n\n"))
	}))
	defer server.Close()

	p := newTestProvider(t, server.URL)
	events, err := p.Chat(t.Context(), chatReq(true))
	if err != nil {
		t.Fatal(err)
	}
	ev, _ := recvEvent(t, events)
	var se *StreamError
	if !errors.As(ev.Err, &se) {
		t.Fatalf("Err = %v, want a *StreamError", ev.Err)
	}
	if se.Provider != p.Name() || se.Code != "503" || se.Type != "server_error" || !strings.Contains(se.Message, "at capacity") {
		t.Fatalf("StreamError = %+v", se)
	}
	if !strings.Contains(ev.Err.Error(), `provider "`+p.Name()+`" returned stream error (code "503", type "server_error")`) {
		t.Fatalf("rendering %q does not carry the provider and code", ev.Err)
	}
}

func TestChatNonStreamingErrorBodyKeepsProvider(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"error":{"message":"overloaded","code":"capacity"}}`))
	}))
	defer server.Close()

	p := newTestProvider(t, server.URL)
	events, err := p.Chat(t.Context(), chatReq(false))
	if err != nil {
		t.Fatal(err)
	}
	ev, _ := recvEvent(t, events)
	var se *StreamError
	if !errors.As(ev.Err, &se) || se.Code != "capacity" || se.Provider != p.Name() {
		t.Fatalf("Err = %v, want a capacity StreamError naming the provider", ev.Err)
	}
}

func TestHTTPErrorCapturesRetryAfter(t *testing.T) {
	for _, tc := range []struct {
		header string
		want   time.Duration
	}{{"7", 7 * time.Second}, {"", 0}, {"junk", 0}, {"-3", 0}} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if tc.header != "" {
				w.Header().Set("Retry-After", tc.header)
			}
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		resp, err := http.Get(server.URL)
		if err != nil {
			t.Fatal(err)
		}
		var pe *ProviderError
		if !errors.As(HTTPError("p", resp), &pe) || pe.RetryAfter != tc.want {
			t.Errorf("Retry-After %q: got %+v, want %s", tc.header, pe, tc.want)
		}
		resp.Body.Close()
		server.Close()
	}
	now := time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)
	if got := parseRetryAfter(now.Add(90*time.Second).Format(http.TimeFormat), now); got != 90*time.Second {
		t.Errorf("HTTP-date Retry-After = %s, want 90s", got)
	}
}

func TestAnthropicStreamErrorEvent(t *testing.T) {
	err := anthropicStreamError("anthropic", `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`)
	var se *StreamError
	if !errors.As(err, &se) || se.Type != "overloaded_error" || se.Provider != "anthropic" {
		t.Fatalf("got %v", err)
	}
}
