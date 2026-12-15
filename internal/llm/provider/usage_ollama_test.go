package provider

import (
	"bytes"
	"context"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/llm/schema"
)

// ollamaCloudProvider is a configured ollama-cloud provider with a key. Its
// base URL is the real host — the reader is chosen by that host — and the
// tests' HTTP client rewrites the connection to a test server, because the
// choice of reader and the test server must both be true.
func ollamaCloudProvider(key string) config.ProviderConfig {
	return config.ProviderConfig{
		Type:    "ollama",
		BaseURL: "https://ollama.com",
		APIKey:  key,
	}
}

// rewriteTo sends every request to target, keeping the URL the code built so
// the host check stays honest.
func rewriteTo(target string) http.RoundTripper {
	return roundTripFunc(func(r *http.Request) (*http.Response, error) {
		u, err := url.Parse(target)
		if err != nil {
			return nil, err
		}
		clone := r.Clone(r.Context())
		clone.URL.Scheme = u.Scheme
		clone.URL.Host = u.Host
		return http.DefaultTransport.RoundTrip(clone)
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// usageTestPoller is a poller over a test server and a clock the test moves.
type usageTestPoller struct {
	*UsagePoller
	now    time.Time
	hits   atomic.Int32
	server *httptest.Server
}

// newUsageTestPoller serves body (or answers with status) and returns a poller
// whose clock starts at usageObserved.
func newUsageTestPoller(t *testing.T, handler http.HandlerFunc) *usageTestPoller {
	t.Helper()
	p := &usageTestPoller{now: usageObserved}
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

// poll asks for the provider's usage at the test's current instant.
func (p *usageTestPoller) poll(t *testing.T, pc config.ProviderConfig) (*schema.UsageReading, error) {
	t.Helper()
	return p.Poll(context.Background(), "ollama-cloud", pc)
}

// fractionIs compares a used fraction with what the balance arithmetic should
// give, allowing for the rounding of the division that produced it.
func fractionIs(got, want float64) bool { return math.Abs(got-want) < 1e-9 }

func writeJSON(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(body))
}

// TestUsagePollerCurrentShape pins the current balance shape: the included
// balance with its allowance, the month window derived from them, the period's
// end as that window's reset, and the purchased balance.
func TestUsagePollerCurrentShape(t *testing.T) {
	p := newUsageTestPoller(t, func(w http.ResponseWriter, r *http.Request) {
		if got, want := r.URL.Path, "/api/balance"; got != want {
			t.Errorf("path = %q, want %q", got, want)
		}
		writeJSON(w, `{
			"included": {
				"balance_usd": 72.5,
				"allowance_usd": 100,
				"period": {"from": "2026-09-15T09:30:00Z", "until": "2026-10-15T09:30:00Z"}
			},
			"purchased": {"balance_usd": 25}
		}`)
	})

	reading, err := p.poll(t, ollamaCloudProvider("sk-ollama-secret"))
	if err != nil {
		t.Fatalf("Poll: %v", err)
	}
	if reading.Provider != "ollama-cloud" || reading.Source != schema.UsageSourcePoll {
		t.Errorf("provider/source = %q/%q, want ollama-cloud/poll", reading.Provider, reading.Source)
	}
	if !reading.ObservedAt.Equal(usageObserved) {
		t.Errorf("observedAt = %v, want the poller's clock", reading.ObservedAt)
	}

	if len(reading.Windows) != 1 {
		t.Fatalf("windows = %+v, want the month window", reading.Windows)
	}
	month := reading.Windows[0]
	if month.Label != "month" {
		t.Errorf("label = %q, want month", month.Label)
	}
	if want := 0.275; !fractionIs(month.Used, want) {
		t.Errorf("used = %v, want %v (1 - 72.5/100)", month.Used, want)
	}
	wantReset := time.Date(2026, 10, 15, 9, 30, 0, 0, time.UTC)
	if month.ResetsAt == nil || !month.ResetsAt.Equal(wantReset) {
		t.Errorf("reset = %v, want the period's end %v", month.ResetsAt, wantReset)
	}

	if len(reading.Balances) != 2 {
		t.Fatalf("balances = %+v, want included and purchased", reading.Balances)
	}
	included := reading.Balances[0]
	if included.Label != "included" || included.Remaining != 72.5 || included.Currency != "USD" {
		t.Errorf("included = %+v, want 72.5 USD", included)
	}
	if included.Allowance == nil || *included.Allowance != 100 {
		t.Errorf("allowance = %v, want 100", included.Allowance)
	}
	purchased := reading.Balances[1]
	if purchased.Label != "purchased" || purchased.Remaining != 25 || purchased.Allowance != nil {
		t.Errorf("purchased = %+v, want 25 with no allowance", purchased)
	}
}

// TestUsagePollerLegacyShape pins the older plan shape: a session and a weekly
// percentage still remaining become two windows with their own resets.
func TestUsagePollerLegacyShape(t *testing.T) {
	p := newUsageTestPoller(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{
			"included": {
				"session": {"remaining_percent": 75, "resets_at": "2026-10-01T07:00:00Z"},
				"weekly": {"remaining_percent": 40, "resets_at": "2026-10-05T00:00:00Z"}
			},
			"purchased": {"balance_usd": 25}
		}`)
	})

	reading, err := p.poll(t, ollamaCloudProvider("sk-ollama-secret"))
	if err != nil {
		t.Fatalf("Poll: %v", err)
	}
	if len(reading.Windows) != 2 {
		t.Fatalf("windows = %+v, want the session and the weekly", reading.Windows)
	}
	session := reading.Windows[0]
	if session.Label != "5 hours" || !fractionIs(session.Used, 0.25) {
		t.Errorf("session window = %+v, want 5 hours at 0.25 used", session)
	}
	if want := time.Date(2026, 10, 1, 7, 0, 0, 0, time.UTC); session.ResetsAt == nil || !session.ResetsAt.Equal(want) {
		t.Errorf("session reset = %v, want %v", session.ResetsAt, want)
	}
	week := reading.Windows[1]
	if week.Label != "week" || !fractionIs(week.Used, 0.6) {
		t.Errorf("week window = %+v, want week at 0.6 used", week)
	}
	if want := time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC); week.ResetsAt == nil || !week.ResetsAt.Equal(want) {
		t.Errorf("week reset = %v, want %v", week.ResetsAt, want)
	}
}

func TestUsagePollerPurchasedAlone(t *testing.T) {
	p := newUsageTestPoller(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"purchased": {"balance_usd": 12.5}}`)
	})

	reading, err := p.poll(t, ollamaCloudProvider("sk-ollama-secret"))
	if err != nil {
		t.Fatalf("Poll: %v", err)
	}
	if len(reading.Windows) != 0 {
		t.Errorf("windows = %+v, want none", reading.Windows)
	}
	if len(reading.Balances) != 1 || reading.Balances[0].Label != "purchased" || reading.Balances[0].Remaining != 12.5 {
		t.Errorf("balances = %+v, want the purchased balance alone", reading.Balances)
	}
}

// TestUsagePollerMalformedPartsAreAbsent pins the tolerance rule: a field of
// the wrong type takes its own part away and leaves the rest.
func TestUsagePollerMalformedPartsAreAbsent(t *testing.T) {
	p := newUsageTestPoller(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{
			"included": {
				"balance_usd": "seventy-two",
				"allowance_usd": 100,
				"session": {"remaining_percent": "most of it", "resets_at": "whenever"},
				"weekly": {"remaining_percent": 40, "resets_at": "not a time"}
			},
			"purchased": {"balance_usd": 25}
		}`)
	})

	reading, err := p.poll(t, ollamaCloudProvider("sk-ollama-secret"))
	if err != nil {
		t.Fatalf("Poll: %v", err)
	}
	if len(reading.Windows) != 1 {
		t.Fatalf("windows = %+v, want only the weekly, whose percent arrived", reading.Windows)
	}
	if got := reading.Windows[0]; got.Label != "week" || !fractionIs(got.Used, 0.6) {
		t.Errorf("window = %+v, want the weekly at 0.6 used", got)
	}
	if reading.Windows[0].ResetsAt != nil {
		t.Errorf("reset = %v, want none for an unparsable resets_at", reading.Windows[0].ResetsAt)
	}
	if len(reading.Balances) != 1 || reading.Balances[0].Label != "purchased" {
		t.Errorf("balances = %+v, want the purchased balance alone: the included balance was a string", reading.Balances)
	}
}

// TestUsagePollerIsCachedForAMinute pins the politeness rule: a second call
// inside the minute is answered from the cache and never reaches the endpoint.
func TestUsagePollerIsCachedForAMinute(t *testing.T) {
	p := newUsageTestPoller(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"purchased": {"balance_usd": 5}}`)
	})
	pc := ollamaCloudProvider("sk-ollama-secret")

	first, err := p.poll(t, pc)
	if err != nil {
		t.Fatalf("first Poll: %v", err)
	}
	if got := p.hits.Load(); got != 1 {
		t.Fatalf("hits = %d after the first poll, want 1", got)
	}

	p.now = usageObserved.Add(30 * time.Second)
	second, err := p.poll(t, pc)
	if err != nil {
		t.Fatalf("second Poll: %v", err)
	}
	if got := p.hits.Load(); got != 1 {
		t.Fatalf("hits = %d after a poll 30s later, want 1: the minute must answer from the cache", got)
	}
	if second == nil || second.ObservedAt != first.ObservedAt {
		t.Fatalf("second reading = %+v, want the cached one", second)
	}

	p.now = usageObserved.Add(61 * time.Second)
	if _, err := p.poll(t, pc); err != nil {
		t.Fatalf("third Poll: %v", err)
	}
	if got := p.hits.Load(); got != 2 {
		t.Fatalf("hits = %d after a poll past the minute, want 2", got)
	}
}

// TestUsagePollerHonoursRetryAfter pins the 429 hold: the endpoint's
// Retry-After moves the next allowed poll, and the last good reading survives
// the failure.
func TestUsagePollerHonoursRetryAfter(t *testing.T) {
	var limited atomic.Bool
	limited.Store(true)
	p := newUsageTestPoller(t, func(w http.ResponseWriter, r *http.Request) {
		if limited.Load() {
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		writeJSON(w, `{"purchased": {"balance_usd": 5}}`)
	})
	pc := ollamaCloudProvider("sk-ollama-secret")

	if _, err := p.poll(t, pc); err == nil {
		t.Fatal("Poll = nil error for a 429, want the rate-limit error")
	}
	if got := p.hits.Load(); got != 1 {
		t.Fatalf("hits = %d, want 1", got)
	}

	// Inside the Retry-After window the answer is the cached error and no
	// request is made, even though a minute has passed.
	limited.Store(false)
	p.now = usageObserved.Add(61 * time.Second)
	if _, err := p.poll(t, pc); err == nil {
		t.Fatal("Poll = nil error 61s after a 429 that asked for 120s")
	}
	if got := p.hits.Load(); got != 1 {
		t.Fatalf("hits = %d inside the Retry-After window, want 1", got)
	}

	p.now = usageObserved.Add(121 * time.Second)
	reading, err := p.poll(t, pc)
	if err != nil {
		t.Fatalf("Poll past the Retry-After window: %v", err)
	}
	if got := p.hits.Load(); got != 2 {
		t.Fatalf("hits = %d past the Retry-After window, want 2", got)
	}
	if reading == nil || len(reading.Balances) != 1 {
		t.Fatalf("reading = %+v, want the purchased balance", reading)
	}
}

// TestUsagePollerFailedPollKeepsTheLastReading pins the answer a failure gives
// beside a good reading: the provider's usage is not forgotten because its
// endpoint broke.
func TestUsagePollerFailedPollKeepsTheLastReading(t *testing.T) {
	var broken atomic.Bool
	p := newUsageTestPoller(t, func(w http.ResponseWriter, r *http.Request) {
		if broken.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		writeJSON(w, `{"purchased": {"balance_usd": 5}}`)
	})
	pc := ollamaCloudProvider("sk-ollama-secret")

	if _, err := p.poll(t, pc); err != nil {
		t.Fatalf("first Poll: %v", err)
	}

	broken.Store(true)
	p.now = usageObserved.Add(2 * time.Minute)
	reading, err := p.poll(t, pc)
	if err == nil {
		t.Fatal("Poll = nil error for a 500, want the endpoint's status")
	}
	if !strings.Contains(err.Error(), "500") {
		t.Errorf("error = %q, want the status in it", err)
	}
	if reading == nil || len(reading.Balances) != 1 || reading.Balances[0].Remaining != 5 {
		t.Fatalf("reading = %+v, want the last good reading beside the error", reading)
	}
}

// TestUsagePollerKeyTravelsAsBearerAndNowhereElse pins the credential rule: the
// key is the header's, and it appears in no error sentence and no log line.
func TestUsagePollerKeyTravelsAsBearerAndNowhereElse(t *testing.T) {
	const key = "sk-ollama-never-logged"
	var seen atomic.Value
	p := newUsageTestPoller(t, func(w http.ResponseWriter, r *http.Request) {
		seen.Store(r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusBadGateway)
	})

	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	_, err := p.poll(t, ollamaCloudProvider(key))
	if err == nil {
		t.Fatal("Poll = nil error for a 502")
	}
	if got, _ := seen.Load().(string); got != "Bearer "+key {
		t.Fatalf("Authorization = %q, want the key as a Bearer token", got)
	}
	if strings.Contains(err.Error(), key) {
		t.Errorf("the error sentence carries the key: %q", err)
	}
	if strings.Contains(logs.String(), key) {
		t.Errorf("the log carries the key: %q", logs.String())
	}
}

func TestUsagePollerUnreadableAnswerIsAnError(t *testing.T) {
	p := newUsageTestPoller(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"included": {"something_new": 1}}`)
	})
	if _, err := p.poll(t, ollamaCloudProvider("sk-ollama-secret")); err == nil {
		t.Fatal("Poll = nil error for an answer carrying nothing this build reads")
	}
}

// TestUsagePollerOnlyCoversOllamaCloud pins the reader's choice: the host is
// ollama.com exactly, so a local Ollama and any other endpoint have no reader.
func TestUsagePollerOnlyCoversOllamaCloud(t *testing.T) {
	cases := []struct {
		name string
		pc   config.ProviderConfig
		want bool
	}{
		{"the template's provider", ollamaCloudProvider("k"), true},
		{"base URL with a trailing slash", config.ProviderConfig{Type: "ollama", BaseURL: "https://ollama.com/"}, true},
		{"a local Ollama daemon", config.ProviderConfig{Type: "ollama", BaseURL: "http://localhost:11434"}, false},
		{"a lookalike host", config.ProviderConfig{Type: "ollama", BaseURL: "https://ollama.com.evil.example"}, false},
		{"a subdomain", config.ProviderConfig{Type: "ollama", BaseURL: "https://cloud.ollama.com"}, false},
		{"another provider type at the same host", config.ProviderConfig{Type: "openai_compatible", BaseURL: "https://ollama.com"}, false},
		{"no base URL", config.ProviderConfig{Type: "ollama"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := PollsUsage(tc.pc); got != tc.want {
				t.Fatalf("PollsUsage(%+v) = %v, want %v", tc.pc, got, tc.want)
			}
		})
	}

	p := newUsageTestPoller(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("a provider with no reader reached the endpoint")
	})
	if _, err := p.poll(t, config.ProviderConfig{Type: "ollama", BaseURL: "http://localhost:11434"}); err == nil {
		t.Fatal("Poll = nil error for a provider with no reader")
	}
	if got := p.hits.Load(); got != 0 {
		t.Fatalf("hits = %d for a provider with no reader, want 0", got)
	}
}
