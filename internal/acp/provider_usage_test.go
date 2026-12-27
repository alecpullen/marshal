package acp

import (
	"encoding/json"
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
	"marshal/internal/oauth"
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

// signInChatGPT stores a valid ChatGPT sign-in for name in auth's private
// store, so the host's resolver answers a token without touching the keychain
// or the network.
func signInChatGPT(t *testing.T, auth *settingsAuth, name, token string) {
	t.Helper()
	raw, err := json.Marshal(oauth.StoredTokens{
		AccessToken:  token,
		RefreshToken: "refresh-test",
		ExpiresAt:    time.Now().Add(time.Hour),
		IssuedAt:     time.Now(),
	})
	if err != nil {
		t.Fatalf("marshal stored tokens: %v", err)
	}
	if err := auth.store.Set("marshal:provider:"+name, raw); err != nil {
		t.Fatalf("store.Set: %v", err)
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
	// Codex does poll, but the poller here has no resolver, so nothing is
	// sent. What this test is about is the audience, and a test owns whatever
	// endpoints it uses.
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

// TestProviderUsagePollsChatGPT pins C4, C6 and C8's answer path: a session
// whose resolver holds a codex sign-in and whose store is empty answers the
// codex entry from the usage endpoint, with both windows.
func TestProviderUsagePollsChatGPT(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got, want := r.URL.Path, "/backend-api/wham/usage"; got != want {
			t.Errorf("path = %q, want %q", got, want)
		}
		if got, want := r.Header.Get("Authorization"), "Bearer test-at"; got != want {
			t.Errorf("Authorization = %q, want the sign-in as bearer", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"plan_type":"plus","rate_limit":{
			"primary_window":{"used_percent":42,"limit_window_seconds":18000,"reset_at":1798423200},
			"secondary_window":{"used_percent":7,"limit_window_seconds":604800,"reset_at":1798919600}}}`))
	}))
	t.Cleanup(srv.Close)

	now := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	poller := pollerOver(srv, &now)
	s := newUsageSession(t, "s1", config.Config{Providers: usageProviders("https://ollama.com")},
		provider.NewUsageStore(), poller)
	signInChatGPT(t, s.auth, "codex", "test-at")
	poller.Auth = s.auth
	a := startSettingsAgent(t, true, []*settingsSession{s.settingsSession}, otherHandlers())

	var res acpwire.ProviderUsageResult
	a.mustCall(acpwire.MethodProviderUsage,
		acpwire.ProviderUsageParams{SessionID: "s1", Provider: "codex"}, &res)
	if len(res.Providers) != 1 || res.Providers[0].Provider != "codex" {
		t.Fatalf("providers = %+v, want codex alone", res.Providers)
	}
	entry := res.Providers[0]
	if entry.Error != "" {
		t.Fatalf("error = %q, want none", entry.Error)
	}
	if entry.Source != schema.UsageSourcePoll || entry.Plan != "plus" {
		t.Errorf("source/plan = %q/%q, want poll/plus", entry.Source, entry.Plan)
	}
	if len(entry.Windows) != 2 {
		t.Fatalf("windows = %+v, want both", entry.Windows)
	}
	want := []struct {
		label string
		used  float64
		reset int64
	}{
		{"5 hours", 0.42, 1798423200},
		{"week", 0.07, 1798919600},
	}
	for i, w := range want {
		got := entry.Windows[i]
		if got.Label != w.label || got.Used != w.used {
			t.Errorf("window %d = %+v, want %s at %v", i, got, w.label, w.used)
		}
		if wantReset := time.Unix(w.reset, 0).UTC().Format(time.RFC3339); got.ResetAt != wantReset {
			t.Errorf("window %d reset = %q, want %q", i, got.ResetAt, wantReset)
		}
	}
}

// TestProviderUsageKeepsANewerChatGPTResponse pins C4: a response reading
// observed after the poll is still the one answered.
func TestProviderUsageKeepsANewerChatGPTResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"plan_type":"plus","rate_limit":{"primary_window":{"used_percent":1,"limit_window_seconds":18000}}}`))
	}))
	t.Cleanup(srv.Close)

	now := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	store := provider.NewUsageStore()
	newer := schema.UsageReading{
		Provider:   "codex",
		Plan:       "pro",
		Windows:    []schema.UsageWindow{{Label: "5 hours", Used: 0.9}},
		ObservedAt: now.Add(time.Hour),
		Source:     schema.UsageSourceResponse,
	}
	store.Record(newer)
	poller := pollerOver(srv, &now)
	s := newUsageSession(t, "s1", config.Config{Providers: usageProviders("https://ollama.com")},
		store, poller)
	signInChatGPT(t, s.auth, "codex", "test-at")
	poller.Auth = s.auth
	a := startSettingsAgent(t, true, []*settingsSession{s.settingsSession}, otherHandlers())

	var res acpwire.ProviderUsageResult
	a.mustCall(acpwire.MethodProviderUsage,
		acpwire.ProviderUsageParams{SessionID: "s1", Provider: "codex"}, &res)
	if len(res.Providers) != 1 {
		t.Fatalf("providers = %+v, want codex alone", res.Providers)
	}
	entry := res.Providers[0]
	if entry.Plan != "pro" || entry.Source != schema.UsageSourceResponse {
		t.Errorf("plan/source = %q/%q, want the newer response reading", entry.Plan, entry.Source)
	}
	if got, want := entry.ObservedAt, newer.ObservedAt.UTC().Format(time.RFC3339); got != want {
		t.Errorf("observedAt = %q, want %q", got, want)
	}
}

// TestProviderUsageChatGPTFailureLeavesTheOthers pins C6: a signed-out codex
// answers an error sentence, and Ollama Cloud's reading is still there without
// one.
func TestProviderUsageChatGPTFailureLeavesTheOthers(t *testing.T) {
	srv := usageBalanceServer(t)
	now := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	poller := pollerOver(srv, &now)
	s := newUsageSession(t, "s1", config.Config{Providers: usageProviders("https://ollama.com")},
		provider.NewUsageStore(), poller)
	poller.Auth = s.auth // codex is signed out in this session's store
	a := startSettingsAgent(t, true, []*settingsSession{s.settingsSession}, otherHandlers())

	var res acpwire.ProviderUsageResult
	a.mustCall(acpwire.MethodProviderUsage, acpwire.ProviderUsageParams{SessionID: "s1"}, &res)
	if len(res.Providers) != 2 {
		t.Fatalf("providers = %+v, want codex and ollama-cloud", res.Providers)
	}
	codex, ollama := res.Providers[0], res.Providers[1]
	if codex.Provider != "codex" || ollama.Provider != "ollama-cloud" {
		t.Fatalf("order = %q, %q, want codex then ollama-cloud", codex.Provider, ollama.Provider)
	}
	if !strings.Contains(codex.Error, "sign in again to read its usage") {
		t.Errorf("codex error = %q, want the signed-out sentence", codex.Error)
	}
	if len(codex.Windows) != 0 {
		t.Errorf("codex windows = %+v, want none", codex.Windows)
	}
	if ollama.Error != "" {
		t.Errorf("ollama-cloud error = %q, want none beside its reading", ollama.Error)
	}
	if len(ollama.Windows) != 1 || len(ollama.Balances) != 2 {
		t.Errorf("ollama-cloud = %+v, want its windows and balances", ollama)
	}
}

// TestDefaultUsagePollerUsesTheSessionsResolver pins that service.New's own
// poller resolves the session's sign-in: with an empty store it answers the
// signed-out sentence for codex, which proves the resolver arrived. Nothing is
// sent.
func TestDefaultUsagePollerUsesTheSessionsResolver(t *testing.T) {
	providers := map[string]config.ProviderConfig{
		"codex": {Type: "openai_codex", BaseURL: "https://chatgpt.com/backend-api"},
	}
	s := newUsageSession(t, "s1", config.Config{Providers: providers},
		provider.NewUsageStore(), nil)
	a := startSettingsAgent(t, true, []*settingsSession{s.settingsSession}, otherHandlers())

	var res acpwire.ProviderUsageResult
	a.mustCall(acpwire.MethodProviderUsage,
		acpwire.ProviderUsageParams{SessionID: "s1", Provider: "codex"}, &res)
	if len(res.Providers) != 1 {
		t.Fatalf("providers = %+v, want codex alone", res.Providers)
	}
	if !strings.Contains(res.Providers[0].Error, "sign in again to read its usage") {
		t.Fatalf("error = %q, want the signed-out sentence from the session's resolver", res.Providers[0].Error)
	}
}
