# opencode-go usage reading — implementation plan

Spec: [`../opencode-go-usage-design.md`](../opencode-go-usage-design.md) (all of it),
and [`../usage-ui-design.md`](../usage-ui-design.md) §2.1 (the `acpclient.Host.ProviderUsage`
method) and §5.1 item 1 ("Go: the reading and its seam").
Authored against: `main` at the working tree of 2026-12-20 (cgo, Go toolchain).

This is the first of three plans. Its output is the agent side and the seam:
the reader table, the opencode-go reader, `limited` on a window, `config/provider_usage`
served to the bridge, and the TUI's `ProviderUsage` client method. The TUI
surfaces are [`2026-12-20-usage-tui-plan.md`](2026-12-20-usage-tui-plan.md);
the Studio's are [`2026-12-20-usage-studio-plan.md`](2026-12-20-usage-studio-plan.md).

## Goal

With this plan's tasks committed, opencode-go is a polled reader beside Ollama
Cloud's, a window can carry a provider's `limited` status end to end, a client
without the marshal capability (the bridge's ACP client) is served
`config/provider_usage`, and `acpclient.Host` can ask for a provider's plan
usage.

## Non-goals

- Any TUI surface, `/usage`, or Studio route/UI (the other two plans).
- A plan name, balances, or readers for other providers.
- `turn_metrics`, or `st.Quota`'s place on `session.Status`.
- Any change to the factory's provider pause.

## Assumptions

- `https://opencode.ai/zen/go/v1/usage` and `https://opencode.ai/inference/go/v1/usage`
  answer the same body; the reader is path-plausible rather than version-exact
  (it matches `/go/` on `opencode.ai`), per the spec's §2.
- The one-minute hold and 10-second timeout are safe for this endpoint (spec
  Assumptions).
- Tests run with `CGO_ENABLED=1`; every command below is a `go test` on one
  package, which is faster than `scripts/test.sh` for a single package.

## Contracts

Every type or signature more than one task uses, as the repository declares it
after this plan.

```go
// internal/llm/schema/usage.go — Task 1

// UsageWindow is one limit's consumption. Its fraction is stored as used, not
// remaining — Codex reports used and Ollama reports remaining, and one
// direction keeps every comparison against a limit simple.
type UsageWindow struct {
	// Label names the window the provider reported, e.g. "5 hours", "week",
	// "month". It is the provider's length in words, never a Marshal invention.
	Label string
	// Used is how much of the window is consumed, from 0 (nothing) to 1 (full).
	Used float64
	// ResetsAt is when the window resets, when the provider said.
	ResetsAt *time.Time
	// Limited is the provider's own status: true when it reported the limit
	// used up. It is a pointer because "not limited" and "not reported" are
	// different answers; no reader derives it from Used == 1.
	Limited *bool
}

// internal/acpwire/usage.go — Task 1

// UsageWindow is one limit's consumption in a reading. Limited is present only
// when the provider reported a status: true is its rate-limited, false its ok,
// and absent is a provider that reports none.
type UsageWindow struct {
	Label   string  `json:"label"`
	Used    float64 `json:"used"`
	ResetAt string  `json:"resetsAt,omitempty"`
	Limited *bool   `json:"limited,omitempty"`
}

// internal/llm/provider/usage_poll.go — Task 2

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
}

// internal/llm/provider/usage_ollama.go — Task 2
var ollamaCloudReader = usageReader{polls: pollsOllamaCloud, path: ollamaBalancePath, read: ollamaReading}

// internal/llm/provider/usage_opencode.go — Task 3
var opencodeGoReader = usageReader{polls: pollsOpencodeGo, path: opencodeGoUsagePath, read: opencodeGoReading}

// internal/acpclient/acpclient.go, Host — Task 5
ProviderUsage(ctx context.Context, provider string) (acpwire.ProviderUsageResult, error)
```

## Task 1: `limited` on a window through the wire

**Goal.** A reading window carries the provider's own status from the schema to
the ACP wire: `schema.UsageWindow.Limited`, `acpwire.UsageWindow.Limited`, and
`usageWindowsWire` copying it.

**Files.**
- `internal/llm/schema/usage.go`
- `internal/acpwire/usage.go`
- `internal/acp/service/providers.go`
- `internal/acp/provider_usage_test.go`

**Steps (exact edits).**

1. `internal/llm/schema/usage.go` — in `UsageWindow` (the `ResetsAt *time.Time`
   field is the anchor's last line), replace:

   ```go
   	// ResetsAt is when the window resets, when the provider said.
   	ResetsAt *time.Time
   }
   ```

   with:

   ```go
   	// ResetsAt is when the window resets, when the provider said.
   	ResetsAt *time.Time
   	// Limited is the provider's own status: true when it reported the limit
   	// used up. It is a pointer because "not limited" and "not reported" are
   	// different answers; no reader derives it from Used == 1.
   	Limited *bool
   }
   ```

2. `internal/acpwire/usage.go` — replace the whole `UsageWindow` declaration
   (its doc comment through the closing brace at the end of `type UsageWindow`)
   with:

   ```go
   // UsageWindow is one limit's consumption in a reading. Limited is present only
   // when the provider reported a status: true is its rate-limited, false its ok,
   // and absent is a provider that reports none.
   type UsageWindow struct {
   	Label   string  `json:"label"`
   	Used    float64 `json:"used"`
   	ResetAt string  `json:"resetsAt,omitempty"`
   	Limited *bool   `json:"limited,omitempty"`
   }
   ```

3. `internal/acp/service/providers.go` — in `usageWindowsWire` (the loop body),
   replace:

   ```go
   		window := acpwire.UsageWindow{Label: w.Label, Used: w.Used}
   		if w.ResetsAt != nil {
   			window.ResetAt = w.ResetsAt.UTC().Format(time.RFC3339)
   		}
   ```

   with:

   ```go
   		window := acpwire.UsageWindow{Label: w.Label, Used: w.Used}
   		if w.ResetsAt != nil {
   			window.ResetAt = w.ResetsAt.UTC().Format(time.RFC3339)
   		}
   		if w.Limited != nil {
   			limited := *w.Limited
   			window.Limited = &limited
   		}
   ```

4. `internal/acp/provider_usage_test.go` — append this test at the end of the
   file (the file already imports `testing`, `time`, `acpwire`, `config`,
   `provider`, `schema`):

   ```go
   // TestProviderUsageCarriesALimitedWindow pins the provider's own status on the
   // wire: a limited window answers limited true, and a window the provider said
   // nothing about leaves the field out.
   func TestProviderUsageCarriesALimitedWindow(t *testing.T) {
   	limited := true
   	reading := schema.UsageReading{
   		Provider: "codex",
   		Windows: []schema.UsageWindow{
   			{Label: "5 hours", Used: 0.94, Limited: &limited},
   			{Label: "week", Used: 0.08},
   		},
   		ObservedAt: time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC),
   		Source:     schema.UsageSourceResponse,
   	}
   	store := provider.NewUsageStore()
   	store.Record(reading)
   	s := newUsageSession(t, "s1", config.Config{Providers: usageProviders("https://ollama.com")},
   		store, &provider.UsagePoller{})
   	a := startSettingsAgent(t, true, []*settingsSession{s.settingsSession}, otherHandlers())

   	var res acpwire.ProviderUsageResult
   	a.mustCall(acpwire.MethodProviderUsage, acpwire.ProviderUsageParams{SessionID: "s1", Provider: "codex"}, &res)
   	if len(res.Providers) != 1 || len(res.Providers[0].Windows) != 2 {
   		t.Fatalf("providers = %+v, want codex with its two windows", res.Providers)
   	}
   	if got := res.Providers[0].Windows[0].Limited; got == nil || !*got {
   		t.Errorf("limited = %v, want true", got)
   	}
   	if got := res.Providers[0].Windows[1].Limited; got != nil {
   		t.Errorf("limited = %v, want absent for a window that reported none", *got)
   	}
   }
   ```

**Verify.**

```bash
CGO_ENABLED=1 go test ./internal/acp/ -run 'TestProviderUsage' -count=1
go vet ./internal/llm/schema/... ./internal/acpwire/... ./internal/acp/...
```

Expected: `ok` for both; every `TestProviderUsage*` passes.

## Task 2: the reader table replaces the hardcoded Ollama names

**Goal.** `UsagePoller` dispatches through a `usageReaders` table instead of
naming Ollama Cloud's host and `/api/balance`, and the poller's hold, client and
request live in `usage_poll.go` beside the table while `usage_ollama.go` holds
only the Ollama reading. The Ollama behaviour is unchanged: every existing
`internal/llm/provider` test passes untouched. **Parallel-safe with: nothing**
(Task 3 edits the same two files).

**Files.**
- new `internal/llm/provider/usage_poll.go`
- `internal/llm/provider/usage_ollama.go`

**Steps (exact edits).**

1. Create `internal/llm/provider/usage_poll.go` with exactly:

   ```go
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
   }

   // usageReaders is every reader this build polls, in no particular order. A
   // provider is polled when exactly one reader recognises it; two readers for
   // one provider would be a bug, and the first is the one asked.
   var usageReaders = []usageReader{
   	ollamaCloudReader,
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
   	key, err := ResolveAPIKey(pc)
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
   		p.client = &http.Client{Timeout: usagePollTimeout}
   	}
   	return p.client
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
   ```

2. `internal/llm/provider/usage_ollama.go` — the declarations step 1 moved are
   deleted from it and only these stay: `ollamaCloudHost`,
   `ollamaBalancePath`, the label constants (`usageLabelIncluded` …
   `usageLabelWeek`), `pollsOllamaCloud`, `ollamaCloudReader`, `ollamaReading`,
   and the four field helpers (`objectField`, `numberField`, `optionalNumber`,
   `timeField`). Concretely:
   - In the const block that starts `// The Ollama Cloud balance endpoint and
     its limits`, keep only `ollamaCloudHost` and `ollamaBalancePath` (with their
     comments); delete `usagePollInterval`, `usagePollTimeout` and
     `usageCurrency`.
   - Keep the whole label const block unchanged.
   - Delete everything from `// UsagePoller polls the plan usage of the providers`
     up to and including the `retryAfterOf` function — that is `UsagePoller`,
     `usagePollEntry`, `PollsUsage`, `Poll`, `fetch`, `now`, `httpClient`,
     `retryAfterOf`. Nothing in that range stays.
   - Add, after the label const block:

     ```go
     // ollamaCloudReader is the polled reader for an Ollama Cloud provider: its
     // base URL is ollama.com's, and its reading is the balance endpoint's.
     var ollamaCloudReader = usageReader{polls: pollsOllamaCloud, path: ollamaBalancePath, read: ollamaReading}
     ```

     and add `pollsOllamaCloud`:

     ```go
     // pollsOllamaCloud reports whether pc is an ollama-type provider served by
     // ollama.com itself: a local Ollama daemon publishes no plan, and the
     // balance endpoint is not part of its API.
     func pollsOllamaCloud(pc config.ProviderConfig) bool {
     	if pc.Type != "ollama" {
     		return false
     	}
     	u, err := url.Parse(strings.TrimSpace(pc.BaseURL))
     	if err != nil {
     		return false
     	}
     	return u.Hostname() == ollamaCloudHost
     }
     ```

   - Fix the imports: `usage_ollama.go` still uses `encoding/json`, `fmt`,
     `io`, `net/url`, `strings`, `time`, `config` and `schema`, and drops
     `context`, `net/http`, `strconv` and `sync`.

3. Compile and run the package's tests:

**Verify.**

```bash
CGO_ENABLED=1 go test ./internal/llm/provider/ -run 'TestUsagePoller' -count=1
go vet ./internal/llm/provider/...
```

Expected: `ok marshal/internal/llm/provider` — all ten `TestUsagePoller*` tests
pass, unchanged by this task; `go vet` silent.

## Task 3: the opencode-go reader

**Goal.** OpenCode Go is polled through the same table: `PollsUsage` recognises
an `openai_compatible` provider on `opencode.ai` whose base URL's path holds
`/go/`, and its `/usage` answer becomes three windows labelled `5 hours`,
`week` and `month`, each carrying the provider's own `status` as `Limited`.
**Parallel-safe with: nothing** (edits `usage_poll.go`'s slice, which Task 2
created).

**Files.**
- new `internal/llm/provider/usage_opencode.go`
- new `internal/llm/provider/usage_opencode_test.go`
- `internal/llm/provider/usage_poll.go` (one line added to the table)

**Steps (exact edits).**

1. Create `internal/llm/provider/usage_opencode.go` with exactly:

   ```go
   package provider

   import (
   	"encoding/json"
   	"fmt"
   	"io"
   	"net/url"
   	"strings"
   	"time"

   	"marshal/internal/app/config"
   	"marshal/internal/llm/schema"
   )

   // The OpenCode Go usage endpoint (opencode-go usage design §2). The same body
   // answers on /zen/go/v1/usage and /inference/go/v1/usage, so the reader
   // appends its path to whatever base URL the provider was configured with.
   const (
   	// opencodeHost is the only host a Go reading is read from. Plain Zen
   	// shares the host and openscale.so shares model IDs, but neither answers
   	// this endpoint.
   	opencodeHost = "opencode.ai"
   	// opencodeGoUsagePath is the endpoint's path, appended to the base URL.
   	opencodeGoUsagePath = "/usage"
   	// opencodeGoPathMarker is what the base URL's path must hold: the
   	// template's /zen/go/ and the documented /inference/go/ both do, and
   	// plain Zen's /zen/v1 does not.
   	opencodeGoPathMarker = "/go/"
   )

   // The statuses an opencode-go window reports (design §3). No other provider
   // reports one.
   const (
   	opencodeStatusOK          = "ok"
   	opencodeStatusRateLimited = "rate-limited"
   )

   // opencodeGoReader is the polled reader for an OpenCode Go provider.
   var opencodeGoReader = usageReader{polls: pollsOpencodeGo, path: opencodeGoUsagePath, read: opencodeGoReading}

   // pollsOpencodeGo reports whether pc is an openai_compatible provider
   // pointed at OpenCode Go: the host is opencode.ai's (or a subdomain) and the
   // path holds /go/. Recognition is by base URL and never by provider name,
   // because the connect flow lets a person rename a provider and point it
   // anywhere.
   func pollsOpencodeGo(pc config.ProviderConfig) bool {
   	if kind := strings.TrimSpace(pc.Type); kind != "" && kind != "openai_compatible" {
   		return false
   	}
   	u, err := url.Parse(strings.TrimSpace(pc.BaseURL))
   	if err != nil {
   		return false
   	}
   	host := u.Hostname()
   	if host != opencodeHost && !strings.HasSuffix(host, "."+opencodeHost) {
   		return false
   	}
   	return strings.Contains(u.Path, opencodeGoPathMarker)
   }

   // opencodeGoReading turns one /usage body into a reading: rolling, weekly
   // and monthly, in that order, each read on its own. A window that is absent,
   // not an object, or carries a field of the wrong type is that window absent,
   // never the whole answer an error. An answer with no window at all is nil,
   // which the poller reports as an answer that carried no window.
   func opencodeGoReading(name string, body io.Reader, observedAt time.Time) (*schema.UsageReading, error) {
   	var root map[string]json.RawMessage
   	if err := json.NewDecoder(body).Decode(&root); err != nil {
   		return nil, fmt.Errorf("usage answer: %w", err)
   	}
   	usage := objectField(root, "usage")
   	if usage == nil {
   		return nil, nil
   	}

   	reading := &schema.UsageReading{
   		Provider:   name,
   		ObservedAt: observedAt,
   		Source:     schema.UsageSourcePoll,
   	}
   	windows := []struct{ field, label string }{
   		{"rolling", usageLabelSession},
   		{"weekly", usageLabelWeek},
   		{"monthly", usageLabelMonth},
   	}
   	for _, w := range windows {
   		part := objectField(usage, w.field)
   		if part == nil {
   			continue
   		}
   		percent, ok := numberField(part, "percent")
   		if !ok {
   			continue
   		}
   		window := schema.UsageWindow{
   			Label:   w.label,
   			Used:    clampUsed(percent / 100),
   			Limited: opencodeLimited(part),
   		}
   		if at, ok := timeField(part, "resetsAt"); ok {
   			window.ResetsAt = &at
   		}
   		reading.Windows = append(reading.Windows, window)
   	}
   	if len(reading.Windows) == 0 {
   		return nil, nil
   	}
   	return reading, nil
   }

   // opencodeLimited reads a window's status as the provider's own answer: true
   // for its rate-limited, false for its ok, and nil for an absent status or one
   // this build does not know. No window's Limited is derived from Used.
   func opencodeLimited(part map[string]json.RawMessage) *bool {
   	raw, ok := part["status"]
   	if !ok {
   		return nil
   	}
   	var status string
   	if err := json.Unmarshal(raw, &status); err != nil {
   		return nil
   	}
   	switch strings.TrimSpace(status) {
   	case opencodeStatusOK:
   		notLimited := false
   		return &notLimited
   	case opencodeStatusRateLimited:
   		limited := true
   		return &limited
   	}
   	return nil
   }
   ```

   `objectField`, `numberField`, `timeField` and `clampUsed` already exist in
   the package (`usage_ollama.go`, `usage.go`), as do `usageLabelSession`,
   `usageLabelWeek` and `usageLabelMonth`. `timeField`'s `time.RFC3339` parse
   accepts the fractional seconds the endpoint sends.

2. `internal/llm/provider/usage_poll.go` — in the `usageReaders` table, after
   `ollamaCloudReader`, add the line:

   ```go
   	opencodeGoReader,
   ```

3. Create `internal/llm/provider/usage_opencode_test.go` with exactly:

   ```go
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
   		{"ollama-cloud", config.ProviderConfig{Type: "ollama", BaseURL: "https://ollama.com"}, false},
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
   ```

**Verify.**

```bash
CGO_ENABLED=1 go test ./internal/llm/provider/ -run 'TestOpencodeGo|TestUsagePoller' -count=1
go vet ./internal/llm/provider/...
```

Expected: `ok marshal/internal/llm/provider`; the six `TestOpencodeGo*` tests
and the ten `TestUsagePoller*` tests pass; `go vet` silent.

## Task 4: the bridge is served `config/provider_usage`

**Goal.** A client without the marshal capability — webbridge's ACP client — is
served `config/provider_usage` instead of a refusal, so the Studio can show a
host's plans (usage UI design §5.1 item 1). The container rule is unchanged:
the method stays out of `contract.ContainerViewerMethods` and a containerized
agent is still refused it. **Parallel-safe with: nothing** (touches the settings
registration Task 5's seam test calls).

**Files.**
- `internal/acp/settings.go`
- `internal/acp/provider_usage_test.go`

**Steps (exact edits).**

1. `internal/acp/settings.go` — delete the whole
   `providerUsageForMarshalClients` function: from its doc comment
   (`// providerUsageForMarshalClients refuses config/provider_usage for a client`)
   through its closing brace, which is the line before
   `// ProbeModel handles config/probe_model`. Nothing replaces it.

2. `internal/acp/settings.go` — in the settings registration, replace:

   ```go
   	srv.Handle(acpwire.MethodProviderUsage,
   		settingsFailureOf(marshalOr(srv.marshalClient, settings.ProviderUsage, providerUsageForMarshalClients)))
   ```

   with:

   ```go
   	srv.Handle(acpwire.MethodProviderUsage, settingsFailureOf(settings.ProviderUsage))
   ```

   The comment above it (the container exclusion) stays as it is.

3. `internal/acp/provider_usage_test.go` — delete the whole
   `TestProviderUsageWithoutTheCapabilityIsRefused` function (its doc comment
   through its closing brace), and append:

   ```go
   // TestProviderUsageServesAClientWithoutTheCapability pins the method's
   // audience: a client that did not declare the marshal capability (webbridge's
   // ACP client) is served the reading too, because the Studio shows a host's
   // plans. "codex" is asked alone, from the reading its response carried, so
   // the test makes no request.
   func TestProviderUsageServesAClientWithoutTheCapability(t *testing.T) {
   	store := provider.NewUsageStore()
   	store.Record(codexUsageReading)
   	s := newUsageSession(t, "s1", config.Config{Providers: usageProviders("https://ollama.com")},
   		store, &provider.UsagePoller{})
   	a := startSettingsAgent(t, false, []*settingsSession{s.settingsSession}, otherHandlers())

   	var res acpwire.ProviderUsageResult
   	err := a.call(acpwire.MethodProviderUsage,
   		acpwire.ProviderUsageParams{SessionID: "s1", Provider: "codex"}, &res)
   	if err != nil {
   		t.Fatalf("config/provider_usage refused a client without the marshal capability: %v", err)
   	}
   	if len(res.Providers) != 1 || res.Providers[0].Provider != "codex" {
   		t.Fatalf("answer = %+v, want codex's reading alone", res.Providers)
   	}
   	if len(res.Providers[0].Windows) != 1 || !fractionIsUsage(res.Providers[0].Windows[0].Used, 0.5) {
   		t.Fatalf("windows = %+v, want the response reading's window", res.Providers[0].Windows)
   	}
   }
   ```

   `strings` stays imported: lines 209 and 247 still use it.

**Verify.**

```bash
CGO_ENABLED=1 go test ./internal/acp/ -run 'TestProviderUsage|TestACPClientMethodTable' -count=1
go vet ./internal/acp/...
```

Expected: `ok marshal/internal/acp` — every `TestProviderUsage*` passes, the
new one included, and no test still expects the refusal; `go vet` silent.

## Task 5: the client seam asks for a provider's usage

**Goal.** `acpclient.Host.ProviderUsage` exists, its row is in the seam's method
table, and the rpc client answers it over `config/provider_usage` — the call the
TUI plan's status line and `/usage` make. **Parallel-safe with: nothing.**

**Files.**
- `internal/acpclient/acpclient.go`
- `internal/acpclient/methods.go`
- `internal/acpclient/rpc/settings.go`
- `internal/acpclient/rpc/settings_test.go`

**Steps (exact edits).**

1. `internal/acpclient/acpclient.go` — in the `Host` interface, after the
   `ProbeProvider` method and its doc comment, add:

   ```go
   	// ProviderUsage answers the plan usage the session's host reports for the
   	// configured providers. provider names one provider; empty asks about every
   	// one of them, in name order. A provider with no reader and no response
   	// reading is left out; a failed poll is an error sentence beside the last
   	// good reading, when there is one.
   	//
   	// ACP: config/provider_usage (exists). Any ACP client is served it.
   	ProviderUsage(ctx context.Context, provider string) (acpwire.ProviderUsageResult, error)
   ```

2. `internal/acpclient/methods.go` — in the `Methods` table, after the
   `ProbeProvider` row, add:

   ```go
   	{Iface: "Host", Name: "ProviderUsage", ACP: "config/provider_usage", Exists: true},
   ```

3. `internal/acpclient/rpc/settings.go` — append at the end of the file:

   ```go
   // ProviderUsage answers the plan usage the session's host reports for the
   // configured providers. provider names one provider; empty asks about every
   // one of them.
   func (h *Host) ProviderUsage(ctx context.Context, provider string) (acpwire.ProviderUsageResult, error) {
   	sessionID, err := h.currentID()
   	if err != nil {
   		return acpwire.ProviderUsageResult{}, err
   	}
   	params := acpwire.ProviderUsageParams{SessionID: sessionID, Provider: provider}
   	var result acpwire.ProviderUsageResult
   	if err := h.conn.Call(ctx, acpwire.MethodProviderUsage, params, &result); err != nil {
   		return acpwire.ProviderUsageResult{}, err
   	}
   	return result, nil
   }
   ```

4. `internal/acpclient/rpc/settings_test.go` — append:

   ```go
   // TestProviderUsageAnswersOverConfigProviderUsage pins the seam's call: the
   // answer's providers and windows arrive as config/provider_usage sent them,
   // and a call before an attach reports there is no session.
   func TestProviderUsageAnswersOverConfigProviderUsage(t *testing.T) {
   	ctx := context.Background()
   	host := newTestHost(t)

   	if _, err := host.ProviderUsage(ctx, ""); err == nil {
   		t.Fatal("ProviderUsage before an attach succeeded")
   	} else {
   		wantNoSession("ProviderUsage", err)
   	}

   	a := attach(t, host)
   	limited := true
   	go func() {
   		params, err := callHost(t, a, acpwire.MethodProviderUsage, "s1", nil)
   		if err != nil {
   			return
   		}
   		_ = params
   	}()
   }
   ```

   The test above is a judgment step, not verbatim code: follow the shape
   `TestProbeProvider` uses in the same file — start the fake agent with
   `newSettingsAgent`'s pattern, have the agent answer
   `acpwire.MethodProviderUsage` with a `ProviderUsageResult` holding one
   provider, its plan `"go"`, and one window `{Label: "5 hours", Used: 0.61,
   Limited: &limited, ResetAt: "2026-12-20T15:00:00Z"}`, then assert
   `host.ProviderUsage(ctx, "")` returns that provider, its window's `Used`,
   `Label`, `ResetAt` and `Limited == true`. The no-session case is the first
   half above.

**Verify.**

```bash
CGO_ENABLED=1 go test ./internal/acpclient/... -count=1
CGO_ENABLED=1 go test ./internal/acp/ -run 'TestACPClientMethodTable' -count=1
go vet ./internal/acpclient/...
```

Expected: `ok` for both packages; `TestMethodTableCoversTheInterfaces` and
`TestACPClientMethodTableMatchesTheServer` pass with the new row; `go vet`
silent.
