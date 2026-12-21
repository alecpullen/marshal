package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/llm/schema"
)

// opencodeGoProvider is a configured provider pointed at OpenCode Go. Its base
// URL is the real host — the reader is chosen by it — and the tests' client
// rewrites the connection to a test server, because the choice of reader and
// the test server must both be true.
func opencodeGoProvider(key string) config.ProviderConfig {
	return config.ProviderConfig{
		Type:    "openai_compatible",
		BaseURL: "https://opencode.ai/zen/go/v1",
		APIKey:  key,
	}
}

// opencodeTestPoller is a poller over a test server and a clock the test
// moves.
type opencodeTestPoller struct {
	*UsagePoller
	now    time.Time
	hits   atomic.Int32
	server *httptest.Server
}

func newOpencodeTestPoller(t *testing.T, handler http.HandlerFunc) *opencodeTestPoller {
	t.Helper()
	p := &opencodeTestPoller{now: time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)}
	p.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.hits.Add(1)
		handler(w, r)
	}))
	t.Cleanup(p.server.Close)
	p.UsagePoller = &UsagePoller{
		Client: &http.Client{Transport: rewriteTo(p.server.URL)},
		Now:    func() time.Time { return p.now },
	}
	return p
}

func (p *opencodeTestPoller) poll(t *testing.T, pc config.ProviderConfig) (*schema.UsageReading, error) {
	t.Helper()
	return p.Poll(context.Background(), "opencode-go", pc)
}

// TestOpencodeGoPollsGoBaseURLsOnly pins the reader's recognition: an
// openai_compatible provider on opencode.ai whose path holds /go/ is polled,
// and plain Zen, a lookalike host, another provider and a local Ollama daemon
// are not.
func TestOpencodeGoPollsGoBaseURLsOnly(t *testing.T) {
	cases := []struct {
		name string
		pc   config.ProviderConfig
		want bool
	}{
		{"template", config.ProviderConfig{Type: "openai_compatible", BaseURL: "https://opencode.ai/zen/go/v1"}, true},
		{"documented", config.ProviderConfig{Type: "openai_compatible", BaseURL: "https://opencode.ai/inference/go/v1"}, true},
		{"subdomain", config.ProviderConfig{Type: "openai_compatible", BaseURL: "https://go.opencode.ai/zen/go/v1"}, true},
		{"no-type", config.ProviderConfig{BaseURL: "https://opencode.ai/zen/go/v1"}, true},
		{"plain-zen", config.ProviderConfig{Type: "openai_compatible", BaseURL: "https://opencode.ai/zen/v1"}, false},
		{"lookalike", config.ProviderConfig{Type: "openai_compatible", BaseURL: "https://opencode.ai.attacker.com/zen/go/v1"}, false},
		{"openscale", config.ProviderConfig{Type: "openai_compatible", BaseURL: "https://openscale.so/api/go/v1"}, false},
		{"local-ollama", config.ProviderConfig{Type: "ollama", BaseURL: "http://localhost:11434"}, false},
	}
	for _, tc := range cases {
		if got := PollsUsage(tc.pc); got != tc.want {
			t.Errorf("PollsUsage(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestOpencodeGoReadingCarriesThreeWindows pins the live answer: /zen/go/v1
// plus /usage, the key as a bearer, three windows labelled with the
// provider's own lengths, and no plan and no balance.
func TestOpencodeGoReadingCarriesThreeWindows(t *testing.T) {
	p := newOpencodeTestPoller(t, func(w http.ResponseWriter, r *http.Request) {
		if got, want := r.URL.Path, "/zen/go/v1/usage"; got != want {
			t.Errorf("path = %q, want %q", got, want)
		}
		if got, want := r.Header.Get("Authorization"), "Bearer oc_sk_test"; got != want {
			t.Errorf("authorization = %q, want %q", got, want)
		}
		writeJSON(w, `{"usage":{
			"rolling":{"status":"ok","percent":5,"resetsAt":"2026-12-20T15:00:00.000Z"},
			"weekly":{"status":"ok","percent":74,"resetsAt":"2026-12-21T00:00:00.000Z"},
			"monthly":{"status":"ok","percent":61,"resetsAt":"2026-12-26T09:22:30.000Z"}}}`)
	})
	reading, err := p.poll(t, opencodeGoProvider("oc_sk_test"))
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	want := []struct {
		label string
		used  float64
		reset time.Time
	}{
		{"5 hours", 0.05, time.Date(2026, 12, 20, 15, 0, 0, 0, time.UTC)},
		{"week", 0.74, time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)},
		{"month", 0.61, time.Date(2026, 12, 26, 9, 22, 30, 0, time.UTC)},
	}
	if len(reading.Windows) != len(want) {
		t.Fatalf("windows = %+v, want %d of them", reading.Windows, len(want))
	}
	for i, w := range want {
		got := reading.Windows[i]
		if got.Label != w.label || !fractionIs(got.Used, w.used) {
			t.Errorf("window %d = %+v, want %s used %v", i, got, w.label, w.used)
		}
		if got.ResetsAt == nil || !got.ResetsAt.Equal(w.reset) {
			t.Errorf("window %d resets = %v, want %v", i, got.ResetsAt, w.reset)
		}
	}
	if reading.Plan != "" || len(reading.Balances) != 0 {
		t.Errorf("reading carries plan %q and balances %+v, want neither", reading.Plan, reading.Balances)
	}
}

// TestOpencodeGoWindowCarriesItsStatus pins Limited as the provider's own
// answer: rate-limited true, ok false, and a status this build does not know
// absent.
func TestOpencodeGoWindowCarriesItsStatus(t *testing.T) {
	p := newOpencodeTestPoller(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"usage":{
			"rolling":{"status":"rate-limited","percent":100,"resetsAt":"2026-12-20T15:00:00Z"},
			"weekly":{"status":"ok","percent":74,"resetsAt":"2026-12-21T00:00:00Z"},
			"monthly":{"status":"something-new","percent":61,"resetsAt":"2026-12-26T09:22:30Z"}}}`)
	})
	reading, err := p.poll(t, opencodeGoProvider("oc_sk_test"))
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	if len(reading.Windows) != 3 {
		t.Fatalf("windows = %+v, want three", reading.Windows)
	}
	if got := reading.Windows[0].Limited; got == nil || !*got {
		t.Errorf("rolling limited = %v, want true", got)
	}
	if got := reading.Windows[1].Limited; got == nil || *got {
		t.Errorf("weekly limited = %v, want false", got)
	}
	if got := reading.Windows[2].Limited; got != nil {
		t.Errorf("monthly limited = %v, want absent for a status this build does not know", *got)
	}
}

// TestOpencodeGoUnreadablePartIsAbsent pins that a wrong-typed percent makes
// that window absent and leaves the others, and that a window reporting no
// reset carries none.
func TestOpencodeGoUnreadablePartIsAbsent(t *testing.T) {
	p := newOpencodeTestPoller(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"usage":{"rolling":{"percent":"five"},"weekly":{"percent":74}}}`)
	})
	reading, err := p.poll(t, opencodeGoProvider("oc_sk_test"))
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	if len(reading.Windows) != 1 || reading.Windows[0].Label != "week" {
		t.Fatalf("windows = %+v, want the week window alone", reading.Windows)
	}
	if reading.Windows[0].ResetsAt != nil {
		t.Errorf("resets = %v, want absent for a window that reported none", reading.Windows[0].ResetsAt)
	}
}

// TestOpencodeGoAnswerWithNoWindowIsAnError pins an answer this build can
// read nothing out of: the poller's own provider-neutral sentence.
func TestOpencodeGoAnswerWithNoWindowIsAnError(t *testing.T) {
	p := newOpencodeTestPoller(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"usage":{}}`)
	})
	_, err := p.poll(t, opencodeGoProvider("oc_sk_test"))
	if err == nil || !strings.Contains(err.Error(), "no window") {
		t.Fatalf("err = %v, want an answer that carried no window", err)
	}
}

// TestOpencodeGoForbiddenKeyIsAnError pins a 403 (a key whose workspace has
// no Go subscription) as an ordinary error sentence, with the key nowhere in
// it.
func TestOpencodeGoForbiddenKeyIsAnError(t *testing.T) {
	p := newOpencodeTestPoller(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})
	_, err := p.poll(t, opencodeGoProvider("oc_sk_test"))
	if err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("err = %v, want an error carrying the 403", err)
	}
	if strings.Contains(err.Error(), "oc_sk_test") {
		t.Errorf("err = %v, want the key nowhere in it", err)
	}
}
