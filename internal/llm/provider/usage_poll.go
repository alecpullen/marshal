package provider

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/llm/schema"
)

// The limits every polled usage endpoint shares (subscription usage design
// findings 5, 7 and 10). One endpoint may set its own request budget: Ollama
// Cloud allows 10 requests a minute per user across every key and device and
// suggests about one poll a minute, and a 429 carries Retry-After in seconds.
const (
	// usagePollInterval is the shortest gap between two requests for one
	// provider.
	usagePollInterval = time.Minute
	// usagePollTimeout bounds one request, so a hung endpoint cannot hold the
	// agent's answer open.
	usagePollTimeout = 10 * time.Second
	// usageCurrency is the currency of every balance a polled endpoint
	// reports: its fields are named *_usd.
	usageCurrency = "USD"
)

// usageReader reads one provider's polled usage: it recognises the configured
// provider and reads its endpoint's answer.
type usageReader struct {
	// polls reports whether pc is this reader's provider.
	polls func(pc config.ProviderConfig) bool
	// path is the endpoint's path, appended to the base URL.
	path string
	// read turns one 2xx body into a reading, or nil when it named nothing
	// this build can read.
	read func(name string, body io.Reader, observedAt time.Time) (*schema.UsageReading, error)
	// credential resolves the bearer this reader sends. Nil means the
	// provider's configured key (ResolveAPIKey).
	credential func(ctx context.Context, name string, auth AuthResolver) (string, error)
	// prepare adds the headers the endpoint needs beyond the bearer. Nil adds
	// none.
	prepare func(req *http.Request, credential string)
}

// usageReaders is every reader this build polls, in no particular order. A
// provider is polled when exactly one reader recognises it; two readers for
// one provider would be a bug, and the first is the one asked.
var usageReaders = []usageReader{
	ollamaCloudReader,
	opencodeGoReader,
	codexUsageReader,
}

// usageReaderFor returns the reader that polls pc's provider, or nil when no
// reader does.
func usageReaderFor(pc config.ProviderConfig) *usageReader {
	for i := range usageReaders {
		if usageReaders[i].polls(pc) {
			return &usageReaders[i]
		}
	}
	return nil
}

// UsagePoller polls the plan usage of the providers that publish it, at most
// once a minute per provider (design U3, plan 1 decisions 4 and 5).
//
// It keeps each provider's newest reading and the earliest time it may be
// asked again: an ordinary poll holds the next one for a minute, and a 429
// holds it for the endpoint's Retry-After. Inside that hold every call is
// answered from the cache, so a screen that refreshes cannot spend the user's
// rate limit.
//
// The key is the provider's own and stays on the agent side: it travels in
// the request header and in no error sentence, URL or log line.
type UsagePoller struct {
	// Client is the HTTP client every poll uses. Nil means one with
	// usagePollTimeout, shared by every poll.
	Client *http.Client
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
	// Auth resolves the sign-in of a provider that has one instead of a key.
	// Nil makes such a provider's poll an error, sent nowhere.
	Auth AuthResolver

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

// PollsUsage reports whether pc's provider publishes a polled usage reading.
// Every other provider has no reader, and a call for one is an error rather
// than an empty reading.
func PollsUsage(pc config.ProviderConfig) bool {
	return usageReaderFor(pc) != nil
}

// Poll answers name's plan usage as of now: the reading cached a moment ago,
// or a fresh request when the minute has passed.
//
// A failed poll returns the last good reading beside the error, if there is
// one: a provider whose endpoint broke has not forgotten its usage, and a
// meter is better showing a stale number than an empty one. Inside the hold
// after a 429 the cached error is the answer, so a retry storm cannot begin.
func (p *UsagePoller) Poll(ctx context.Context, name string, pc config.ProviderConfig) (*schema.UsageReading, error) {
	reader := usageReaderFor(pc)
	if reader == nil {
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
	reading, retryAfter, err := p.fetch(ctx, name, pc, now, reader)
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
		entry.err = fmt.Errorf("provider %q: usage answer carried no window", name)
		return entry.reading, entry.err
	}
	entry.reading = reading
	entry.err = nil
	return reading, nil
}

// fetch performs one request through reader. It returns the reading, the hold
// a 429 asked for, and the error the attempt reported.
func (p *UsagePoller) fetch(ctx context.Context, name string, pc config.ProviderConfig, now time.Time, reader *usageReader) (*schema.UsageReading, time.Duration, error) {
	var key string
	var err error
	if reader.credential != nil {
		key, err = reader.credential(ctx, name, p.Auth)
	} else {
		key, err = ResolveAPIKey(pc)
	}
	if err != nil {
		return nil, 0, fmt.Errorf("provider %q: %w", name, err)
	}
	endpoint := strings.TrimRight(strings.TrimSpace(pc.BaseURL), "/") + reader.path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("provider %q: usage request: %w", name, err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Accept", "application/json")
	if reader.prepare != nil {
		reader.prepare(req, key)
	}

	resp, err := p.httpClient().Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("provider %q: usage request: %w", name, err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, retryAfterOf(resp.Header), fmt.Errorf("provider %q: usage endpoint is rate limited", name)
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return nil, 0, fmt.Errorf("provider %q: usage endpoint answered %s", name, resp.Status)
	}
	reading, err := reader.read(name, resp.Body, now)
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
		p.client = &http.Client{Timeout: usagePollTimeout, CheckRedirect: usageCheckRedirect}
	}
	return p.client
}

// usageCheckRedirect refuses a redirect to a different host and allows at most
// ten redirects to the same host. Go drops Authorization on a cross-host
// redirect but not headers such as the ChatGPT account id, so following one
// would hand those to a host the user never authorized.
func usageCheckRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return fmt.Errorf("usage request: stopped after 10 redirects")
	}
	if len(via) == 0 {
		return nil
	}
	if !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
		return fmt.Errorf("usage request: refusing cross-host redirect from %s to %s", via[0].URL.Host, req.URL.Host)
	}
	return nil
}

// retryAfterOf reads a 429's Retry-After as a second count. A missing,
// unparsable or negative value leaves the ordinary minute in place.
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
