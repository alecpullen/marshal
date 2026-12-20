package acp

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"marshal/internal/acp/service"
	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/llm/provider"
	"marshal/internal/llm/schema"
)

// usageRewrite sends a poll's request to target while keeping the URL the code
// built, so the ollama.com host check stays honest and the answer comes from a
// test server.
type usageRewrite struct{ target string }

func (t usageRewrite) RoundTrip(r *http.Request) (*http.Response, error) {
	u, err := url.Parse(t.target)
	if err != nil {
		return nil, err
	}
	clone := r.Clone(r.Context())
	clone.URL.Scheme = u.Scheme
	clone.URL.Host = u.Host
	return http.DefaultTransport.RoundTrip(clone)
}

// usageSession is one session a settings agent serves, with the providers and
// the usage seams its host answers config/provider_usage from.
type usageSession struct {
	*settingsSession
	now   time.Time
	store *provider.UsageStore
}

// newUsageSession builds a session over cfg, with the response store and the
// poller the test supplies.
func newUsageSession(t *testing.T, id string, cfg config.Config, store *provider.UsageStore, poller *provider.UsagePoller) *usageSession {
	t.Helper()
	u := &usageSession{
		settingsSession: &settingsSession{
			id:   id,
			home: t.TempDir(),
			work: t.TempDir(),
			auth: newSettingsAuth(),
		},
		store: store,
	}
	u.user = config.UserConfigPath(u.home)
	u.state = session.New(cfg, u.work, time.Unix(100, 0), session.Persistence{SessionID: id})
	u.host, u.sess = service.New(service.Deps{
		State:       u.state,
		Auth:        u.auth,
		HomeDir:     u.home,
		UsageStore:  store,
		UsagePoller: poller,
	})
	return u
}

// usageProviders is the provider table every usage test configures: an OAuth
// Codex provider, the ollama-cloud template, and an endpoint that publishes no
// plan at all.
func usageProviders(ollamaBaseURL string) map[string]config.ProviderConfig {
	return map[string]config.ProviderConfig{
		"codex":        {Type: "openai_codex", BaseURL: "https://chatgpt.com/backend-api"},
		"ollama-cloud": {Type: "ollama", BaseURL: ollamaBaseURL, APIKey: "sk-ollama-secret"},
		"plain":        {Type: "openai_compatible", BaseURL: "https://api.example.test/v1"},
	}
}

// codexUsageReading is the response reading the store holds for codex.
var codexUsageReading = schema.UsageReading{
	Provider: "codex",
	Plan:     "plus",
	Windows: []schema.UsageWindow{{
		Label:    "5 hours",
		Used:     0.5,
		ResetsAt: timePtr(time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)),
	}},
	ObservedAt: time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC),
	Source:     schema.UsageSourceResponse,
}

func timePtr(t time.Time) *time.Time { return &t }

// usageBalanceServer serves the current balance shape.
func usageBalanceServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/balance" {
			t.Errorf("path = %q, want /api/balance", r.URL.Path)
		}
		if got, want := r.Header.Get("Authorization"), "Bearer sk-ollama-secret"; got != want {
			t.Errorf("Authorization = %q, want the provider's own key", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"included": {
				"balance_usd": 72.5,
				"allowance_usd": 100,
				"period": {"from": "2026-09-15T09:30:00Z", "until": "2026-10-15T09:30:00Z"}
			},
			"purchased": {"balance_usd": 25}
		}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// pollerOver is a poller whose requests go to srv and whose clock the test
// moves.
func pollerOver(srv *httptest.Server, now *time.Time) *provider.UsagePoller {
	return &provider.UsagePoller{
		Client: &http.Client{Transport: usageRewrite{target: srv.URL}},
		Now:    func() time.Time { return *now },
	}
}

// TestProviderUsageAnswersBothReaders pins task 3's whole path: a Codex
// provider answers from the reading its response carried, an Ollama Cloud
// provider from its balance endpoint polled through this host, and a provider
// with no reader is left out.
func TestProviderUsageAnswersBothReaders(t *testing.T) {
	srv := usageBalanceServer(t)
	now := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)

	store := provider.NewUsageStore()
	store.Record(codexUsageReading)
	s := newUsageSession(t, "s1", config.Config{Providers: usageProviders("https://ollama.com")},
		store, pollerOver(srv, &now))
	a := startSettingsAgent(t, true, []*settingsSession{s.settingsSession}, otherHandlers())

	var res acpwire.ProviderUsageResult
	a.mustCall(acpwire.MethodProviderUsage, acpwire.ProviderUsageParams{SessionID: "s1"}, &res)

	if len(res.Providers) != 2 {
		t.Fatalf("providers = %+v, want codex and ollama-cloud and nothing for plain", res.Providers)
	}
	codex, ollama := res.Providers[0], res.Providers[1]
	if codex.Provider != "codex" || ollama.Provider != "ollama-cloud" {
		t.Fatalf("order = %q, %q, want codex then ollama-cloud", codex.Provider, ollama.Provider)
	}

	if codex.Plan != "plus" || codex.Source != schema.UsageSourceResponse {
		t.Errorf("codex = %+v, want the plus response reading", codex)
	}
	if len(codex.Windows) != 1 || codex.Windows[0].Label != "5 hours" || codex.Windows[0].Used != 0.5 {
		t.Fatalf("codex windows = %+v, want the 5-hour window at 0.5", codex.Windows)
	}
	if got, want := codex.Windows[0].ResetAt, "2026-12-13T12:00:00Z"; got != want {
		t.Errorf("codex reset = %q, want %q", got, want)
	}
	if got, want := codex.ObservedAt, "2026-12-13T10:00:00Z"; got != want {
		t.Errorf("codex observedAt = %q, want %q", got, want)
	}

	if ollama.Source != schema.UsageSourcePoll {
		t.Errorf("ollama-cloud source = %q, want poll", ollama.Source)
	}
	if len(ollama.Windows) != 1 {
		t.Fatalf("ollama-cloud windows = %+v, want the month window", ollama.Windows)
	}
	month := ollama.Windows[0]
	if month.Label != "month" {
		t.Errorf("label = %q, want month", month.Label)
	}
	if month.Used < 0.27 || month.Used > 0.28 {
		t.Errorf("used = %v, want about 0.275", month.Used)
	}
	if got, want := month.ResetAt, "2026-10-15T09:30:00Z"; got != want {
		t.Errorf("reset = %q, want the period's end %q", got, want)
	}
	if len(ollama.Balances) != 2 || ollama.Balances[0].Label != "included" || ollama.Balances[1].Label != "purchased" {
		t.Fatalf("balances = %+v, want included and purchased", ollama.Balances)
	}
	if allowance := ollama.Balances[0].Allowance; allowance == nil || *allowance != 100 {
		t.Errorf("included allowance = %v, want 100", allowance)
	}
}

// TestProviderUsageNamesOneProvider pins the params' Provider field: a named
// provider answers alone, and the rest are not asked.
func TestProviderUsageNamesOneProvider(t *testing.T) {
	srv := usageBalanceServer(t)
	now := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	store := provider.NewUsageStore()
	store.Record(codexUsageReading)
	s := newUsageSession(t, "s1", config.Config{Providers: usageProviders("https://ollama.com")},
		store, pollerOver(srv, &now))
	a := startSettingsAgent(t, true, []*settingsSession{s.settingsSession}, otherHandlers())

	var res acpwire.ProviderUsageResult
	a.mustCall(acpwire.MethodProviderUsage, acpwire.ProviderUsageParams{SessionID: "s1", Provider: "codex"}, &res)
	if len(res.Providers) != 1 || res.Providers[0].Provider != "codex" {
		t.Fatalf("providers = %+v, want codex alone", res.Providers)
	}

	if err := a.call(acpwire.MethodProviderUsage,
		acpwire.ProviderUsageParams{SessionID: "s1", Provider: "nope"}, &res); err == nil {
		t.Fatal("config/provider_usage named an unconfigured provider and succeeded")
	} else if !strings.Contains(err.Error(), "unknown provider") {
		t.Fatalf("error = %q, want an unknown-provider sentence", err)
	}
}

// TestProviderUsageFailedPollKeepsTheLastReading pins the answer a broken
// endpoint gives: the error beside the reading it held before.
func TestProviderUsageFailedPollKeepsTheLastReading(t *testing.T) {
	broken := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if broken {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"purchased": {"balance_usd": 25}}`))
	}))
	t.Cleanup(srv.Close)

	now := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	s := newUsageSession(t, "s1", config.Config{Providers: usageProviders("https://ollama.com")},
		provider.NewUsageStore(), pollerOver(srv, &now))
	a := startSettingsAgent(t, true, []*settingsSession{s.settingsSession}, otherHandlers())

	var first acpwire.ProviderUsageResult
	a.mustCall(acpwire.MethodProviderUsage, acpwire.ProviderUsageParams{SessionID: "s1", Provider: "ollama-cloud"}, &first)
	if len(first.Providers) != 1 || first.Providers[0].Error != "" {
		t.Fatalf("first answer = %+v, want the purchased balance and no error", first.Providers)
	}

	broken = true
	now = now.Add(2 * time.Minute)
	var second acpwire.ProviderUsageResult
	a.mustCall(acpwire.MethodProviderUsage, acpwire.ProviderUsageParams{SessionID: "s1", Provider: "ollama-cloud"}, &second)
	if len(second.Providers) != 1 {
		t.Fatalf("second answer = %+v, want one entry", second.Providers)
	}
	entry := second.Providers[0]
	if !strings.Contains(entry.Error, "500") {
		t.Fatalf("error = %q, want the endpoint's status beside the reading", entry.Error)
	}
	if len(entry.Balances) != 1 || entry.Balances[0].Remaining != 25 {
		t.Fatalf("balances = %+v, want the last good reading beside the error", entry.Balances)
	}
}

// TestProviderUsageServesTheDaemon pins the bridge's access (subscription usage
// plan 2, decision 2): the local daemon declares the daemon capability rather
// than the marshal one and is answered, because it is one of the host owner's
// own surfaces just as the embedding's TUI is.
func TestProviderUsageServesTheDaemon(t *testing.T) {
	// No provider here polls: what this test is about is the audience, and a
	// test owns whatever endpoints it uses.
	providers := map[string]config.ProviderConfig{
		"codex": {Type: "openai_codex", BaseURL: "https://chatgpt.com/backend-api"},
		"plain": {Type: "openai_compatible", BaseURL: "https://api.example.test/v1"},
	}
	store := provider.NewUsageStore()
	store.Record(codexUsageReading)
	s := newUsageSession(t, "s1", config.Config{Providers: providers},
		store, &provider.UsagePoller{})
	a := startDaemonSettingsAgent(t, []*settingsSession{s.settingsSession}, otherHandlers())

	var res acpwire.ProviderUsageResult
	a.mustCall(acpwire.MethodProviderUsage, acpwire.ProviderUsageParams{SessionID: "s1"}, &res)
	if len(res.Providers) != 1 || res.Providers[0].Provider != "codex" {
		t.Fatalf("answer = %+v, want the codex reading", res.Providers)
	}
}

// TestProviderUsageNoPollAvoidsTheEndpoint pins plan 2's project-child answer:
// noPoll serves what this host's responses carried and asks no provider's
// endpoint, so the one agent per host that polls is the daemon's control agent
// and a provider's limit is spent once rather than once per running child.
func TestProviderUsageNoPollAvoidsTheEndpoint(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	now := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)

	store := provider.NewUsageStore()
	store.Record(codexUsageReading)
	// The provider is ollama.com's, so it does poll — through this test's own
	// server, which counts what reached it.
	s := newUsageSession(t, "s1", config.Config{Providers: usageProviders("https://ollama.com")},
		store, pollerOver(srv, &now))
	a := startDaemonSettingsAgent(t, []*settingsSession{s.settingsSession}, otherHandlers())

	var res acpwire.ProviderUsageResult
	a.mustCall(acpwire.MethodProviderUsage,
		acpwire.ProviderUsageParams{SessionID: "s1", NoPoll: true}, &res)
	if len(res.Providers) != 1 || res.Providers[0].Provider != "codex" {
		t.Fatalf("answer = %+v, want the codex response reading alone", res.Providers)
	}
	if got := res.Providers[0].Source; got != schema.UsageSourceResponse {
		t.Errorf("source = %q, want response", got)
	}
	if n := asked.Load(); n != 0 {
		t.Errorf("noPoll reached the endpoint %d times, want none", n)
	}
}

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
	if len(res.Providers[0].Windows) != 1 || res.Providers[0].Windows[0].Used != 0.5 {
		t.Fatalf("windows = %+v, want the response reading's window", res.Providers[0].Windows)
	}
}
