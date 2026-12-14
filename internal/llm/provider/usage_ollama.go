package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/llm/schema"
)

// The Ollama Cloud balance endpoint and its limits (subscription usage design
// findings 5, 7 and 10). It takes the provider's own key and no parameters,
// allows 10 requests a minute per user across every key and device, and
// suggests about one poll a minute. A 429 carries Retry-After in seconds.
const (
	// ollamaCloudHost is the only host a polled reading is read from: a local
	// Ollama daemon publishes no plan, and this endpoint is not part of its API.
	ollamaCloudHost = "ollama.com"
	// ollamaBalancePath is the endpoint's path, appended to the base URL.
	ollamaBalancePath = "/api/balance"
	// usagePollInterval is the shortest gap between two requests for one
	// provider. It is Ollama's own recommendation, and the cache answers
	// everything asked inside it.
	usagePollInterval = time.Minute
	// usagePollTimeout bounds one request, so a hung endpoint cannot hold the
	// agent's answer open.
	usagePollTimeout = 10 * time.Second
	// usageCurrency is the currency of every balance the endpoint reports: its
	// fields are named *_usd.
	usageCurrency = "USD"
)

// The labels a reading's windows and balances carry. A label names what the
// provider reported, never a Marshal invention.
const (
	usageLabelIncluded  = "included"
	usageLabelPurchased = "purchased"
	usageLabelMonth     = "month"
	usageLabelSession   = "5 hours"
	usageLabelWeek      = "week"
)

// UsagePoller polls the plan usage of the providers that publish it, at most
// once a minute per provider (design U3, plan 1 decisions 4 and 5).
//
// It keeps each provider's newest reading and the earliest time it may be asked
// again: an ordinary poll holds the next one for a minute, and a 429 holds it
// for the endpoint's Retry-After. Inside that hold every call is answered from
// the cache, so a screen that refreshes cannot spend the user's rate limit.
//
// The key is the provider's own and stays on the agent side: it travels in the
// request header and in no error sentence, URL or log line.
type UsagePoller struct {
	// Client is the HTTP client every poll uses. Nil means one with
	// usagePollTimeout, shared by every poll.
	Client *http.Client
	// Now is the clock. Nil means time.Now.
	Now func() time.Time

	mu      sync.Mutex
	entries map[string]*usagePollEntry
	client  *http.Client
}

// usagePollEntry is one provider's cached reading and its next allowed poll.
type usagePollEntry struct {
	reading  *schema.UsageReading
	err      error
	nextPoll time.Time
}

// PollsUsage reports whether pc's provider publishes a polled usage reading:
// an ollama-type provider served by ollama.com itself. Every other provider
// has no reader, and a call for one is an error rather than an empty reading.
func PollsUsage(pc config.ProviderConfig) bool {
	if pc.Type != "ollama" {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(pc.BaseURL))
	if err != nil {
		return false
	}
	return u.Hostname() == ollamaCloudHost
}

// Poll answers name's plan usage as of now: the reading cached a moment ago,
// or a fresh request when the minute has passed.
//
// A failed poll returns the last good reading beside the error, if there is
// one: a provider whose endpoint broke has not forgotten its usage, and a
// meter is better showing a stale number than an empty one. Inside the hold
// after a 429 the cached error is the answer, so a retry storm cannot begin.
func (p *UsagePoller) Poll(ctx context.Context, name string, pc config.ProviderConfig) (*schema.UsageReading, error) {
	if !PollsUsage(pc) {
		return nil, fmt.Errorf("provider %q publishes no usage reading", name)
	}
	p.mu.Lock()
	defer p.mu.Unlock()

	now := p.now()
	if p.entries == nil {
		p.entries = make(map[string]*usagePollEntry)
	}
	entry := p.entries[name]
	if entry == nil {
		entry = &usagePollEntry{}
		p.entries[name] = entry
	}
	if now.Before(entry.nextPoll) {
		return entry.reading, entry.err
	}

	// The ordinary hold is applied before the request, so a poll that fails
	// does not leave the next call free to try again at once.
	entry.nextPoll = now.Add(usagePollInterval)
	reading, retryAfter, err := p.fetch(ctx, name, pc, now)
	switch {
	case err != nil:
		entry.err = err
		if retryAfter > 0 {
			entry.nextPoll = now.Add(retryAfter)
		}
		return entry.reading, entry.err
	case reading == nil:
		// A 2xx that named nothing this build can read is not an empty
		// reading: it is the endpoint answering in a shape we do not know.
		entry.err = fmt.Errorf("provider %q: balance answer carried no balance or window", name)
		return entry.reading, entry.err
	}
	entry.reading = reading
	entry.err = nil
	return reading, nil
}

// fetch performs one request. It returns the reading, the hold a 429 asked for,
// and the error the attempt reported.
func (p *UsagePoller) fetch(ctx context.Context, name string, pc config.ProviderConfig, now time.Time) (*schema.UsageReading, time.Duration, error) {
	key, err := ResolveAPIKey(pc)
	if err != nil {
		return nil, 0, fmt.Errorf("provider %q: %w", name, err)
	}
	endpoint := strings.TrimRight(strings.TrimSpace(pc.BaseURL), "/") + ollamaBalancePath
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("provider %q: balance request: %w", name, err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Accept", "application/json")

	resp, err := p.httpClient().Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("provider %q: balance request: %w", name, err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, retryAfterOf(resp.Header), fmt.Errorf("provider %q: balance endpoint is rate limited", name)
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return nil, 0, fmt.Errorf("provider %q: balance endpoint answered %s", name, resp.Status)
	}
	reading, err := ollamaReading(name, resp.Body, now)
	if err != nil {
		return nil, 0, fmt.Errorf("provider %q: %w", name, err)
	}
	return reading, 0, nil
}

func (p *UsagePoller) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

// httpClient is the client every poll shares. It is called with p.mu held.
func (p *UsagePoller) httpClient() *http.Client {
	if p.Client != nil {
		return p.Client
	}
	if p.client == nil {
		p.client = &http.Client{Timeout: usagePollTimeout}
	}
	return p.client
}

// retryAfterOf reads a 429's Retry-After as a second count. A missing, unparsable
// or negative value leaves the ordinary minute in place.
func retryAfterOf(h http.Header) time.Duration {
	raw := strings.TrimSpace(h.Get("Retry-After"))
	if raw == "" {
		return 0
	}
	secs, err := strconv.Atoi(raw)
	if err != nil || secs <= 0 {
		return 0
	}
	hold := time.Duration(secs) * time.Second
	if hold < usagePollInterval {
		hold = usagePollInterval
	}
	return hold
}

// ollamaReading turns one /api/balance body into a reading. Each part is read
// on its own: a field that is absent, of the wrong type, or in a shape this
// build does not know makes that part absent, never the whole answer an error.
func ollamaReading(name string, body io.Reader, observedAt time.Time) (*schema.UsageReading, error) {
	var root map[string]json.RawMessage
	if err := json.NewDecoder(body).Decode(&root); err != nil {
		return nil, fmt.Errorf("balance answer: %w", err)
	}

	reading := &schema.UsageReading{
		Provider:   name,
		ObservedAt: observedAt,
		Source:     schema.UsageSourcePoll,
	}

	if included := objectField(root, "included"); included != nil {
		// The current shape: a monthly allowance with what is left of it.
		if balance, ok := numberField(included, "balance_usd"); ok {
			reading.Balances = append(reading.Balances, schema.UsageBalance{
				Label:     usageLabelIncluded,
				Remaining: balance,
				Allowance: optionalNumber(included, "allowance_usd"),
				Currency:  usageCurrency,
			})
			if allowance, ok := numberField(included, "allowance_usd"); ok && allowance > 0 {
				// A monthly allowance with a balance is also a window, so
				// anything reasoning about limits reads windows alone.
				window := schema.UsageWindow{
					Label: usageLabelMonth,
					Used:  clampUsed(1 - balance/allowance),
				}
				if period := objectField(included, "period"); period != nil {
					if until, ok := timeField(period, "until"); ok {
						window.ResetsAt = &until
					}
				}
				reading.Windows = append(reading.Windows, window)
			}
		}
		// The legacy shape: a session and a weekly percentage still remaining.
		legacy := []struct{ field, label string }{
			{"session", usageLabelSession},
			{"weekly", usageLabelWeek},
		}
		for _, l := range legacy {
			limits := objectField(included, l.field)
			if limits == nil {
				continue
			}
			remaining, ok := numberField(limits, "remaining_percent")
			if !ok {
				continue
			}
			window := schema.UsageWindow{
				Label: l.label,
				Used:  clampUsed(1 - remaining/100),
			}
			if at, ok := timeField(limits, "resets_at"); ok {
				window.ResetsAt = &at
			}
			reading.Windows = append(reading.Windows, window)
		}
	}

	if purchased := objectField(root, "purchased"); purchased != nil {
		if balance, ok := numberField(purchased, "balance_usd"); ok {
			reading.Balances = append(reading.Balances, schema.UsageBalance{
				Label:     usageLabelPurchased,
				Remaining: balance,
				Currency:  usageCurrency,
			})
		}
	}

	if len(reading.Windows) == 0 && len(reading.Balances) == 0 {
		return nil, nil
	}
	return reading, nil
}

// objectField decodes one field as an object, or nil when it is absent or not
// one.
func objectField(m map[string]json.RawMessage, key string) map[string]json.RawMessage {
	raw, ok := m[key]
	if !ok {
		return nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return nil
	}
	return obj
}

// numberField decodes one field as a number, reporting whether it was one.
func numberField(m map[string]json.RawMessage, key string) (float64, bool) {
	raw, ok := m[key]
	if !ok {
		return 0, false
	}
	var n float64
	if err := json.Unmarshal(raw, &n); err != nil {
		return 0, false
	}
	return n, true
}

// optionalNumber is numberField as a pointer, for a value whose absence is
// meaningful.
func optionalNumber(m map[string]json.RawMessage, key string) *float64 {
	n, ok := numberField(m, key)
	if !ok {
		return nil
	}
	return &n
}

// timeField decodes one field as an RFC 3339 time, reporting whether it was
// one.
func timeField(m map[string]json.RawMessage, key string) (time.Time, bool) {
	raw, ok := m[key]
	if !ok {
		return time.Time{}, false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}
