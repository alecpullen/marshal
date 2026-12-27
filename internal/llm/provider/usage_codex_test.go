package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/credentials"
	"marshal/internal/llm/schema"
	"marshal/internal/oauth"
)

// codexUsageAuth is the test AuthResolver: it returns the test's engine and
// never opens a store.
type codexUsageAuth struct {
	engine *oauth.Engine
	err    error
}

func (a codexUsageAuth) OpenStore(string) (credentials.Store, error) {
	return nil, errors.New("codex usage test: OpenStore not used")
}

func (a codexUsageAuth) CodexOAuthEngine(string) (*oauth.Engine, error) {
	if a.err != nil {
		return nil, a.err
	}
	return a.engine, nil
}

// codexUsageProvider is the template's ChatGPT provider.
func codexUsageProvider() config.ProviderConfig {
	return config.ProviderConfig{
		Type:    "openai_codex",
		BaseURL: "https://chatgpt.com/backend-api",
	}
}

// codexUsagePoller builds a poller over a test server with a signed-in
// ChatGPT engine held by the returned resolver.
func codexUsagePoller(t *testing.T, handler http.HandlerFunc) (*usageTestPoller, string, *credentials.MemStore) {
	t.Helper()
	token := codexTestToken("acct-abc")
	engine, store := codexTestEngine(t, token)
	p := newUsageTestPoller(t, handler)
	p.Auth = codexUsageAuth{engine: engine}
	return p, token, store
}

// TestCodexUsageReadsBothWindows pins the live answer's shape: the plan, the
// primary and secondary windows labelled from their lengths, and both resets.
func TestCodexUsageReadsBothWindows(t *testing.T) {
	p, _, _ := codexUsagePoller(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{
			"plan_type": "plus",
			"rate_limit": {
				"allowed": true,
				"limit_reached": false,
				"primary_window":   {"used_percent": 42, "limit_window_seconds": 18000,  "reset_after_seconds": 3600,   "reset_at": 1798423200},
				"secondary_window": {"used_percent": 7,  "limit_window_seconds": 604800, "reset_after_seconds": 500000, "reset_at": 1798919600}
			}
		}`)
	})
	reading, err := p.Poll(context.Background(), "codex", codexUsageProvider())
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	if reading.Provider != "codex" || reading.Plan != "plus" {
		t.Errorf("provider/plan = %q/%q, want codex/plus", reading.Provider, reading.Plan)
	}
	if reading.Source != schema.UsageSourcePoll {
		t.Errorf("source = %q, want poll", reading.Source)
	}
	if len(reading.Windows) != 2 {
		t.Fatalf("windows = %+v, want primary and secondary", reading.Windows)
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
		got := reading.Windows[i]
		if got.Label != w.label || !fractionIs(got.Used, w.used) {
			t.Errorf("window %d = %+v, want %s used %v", i, got, w.label, w.used)
		}
		wantReset := time.Unix(w.reset, 0).UTC()
		if got.ResetsAt == nil || !got.ResetsAt.Equal(wantReset) {
			t.Errorf("window %d reset = %v, want %v", i, got.ResetsAt, wantReset)
		}
		if got.Limited != nil {
			t.Errorf("window %d limited = %v, want nil: limit_reached names no window", i, *got.Limited)
		}
	}
	if len(reading.Balances) != 0 {
		t.Errorf("balances = %+v, want none", reading.Balances)
	}
}

// TestCodexUsageLeavesOutAMalformedWindow pins the tolerance rule: a null
// primary window leaves the secondary alone, with no error.
func TestCodexUsageLeavesOutAMalformedWindow(t *testing.T) {
	p, _, _ := codexUsagePoller(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{
			"plan_type": "plus",
			"rate_limit": {
				"primary_window": null,
				"secondary_window": {"used_percent": 7, "limit_window_seconds": 604800, "reset_after_seconds": 500000}
			}
		}`)
	})
	reading, err := p.Poll(context.Background(), "codex", codexUsageProvider())
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	if len(reading.Windows) != 1 {
		t.Fatalf("windows = %+v, want the week window alone", reading.Windows)
	}
	got := reading.Windows[0]
	if got.Label != "week" || !fractionIs(got.Used, 0.07) {
		t.Errorf("window = %+v, want week at 0.07", got)
	}
}

// TestCodexUsageFallsBackToResetAfter pins the reset rule: with no reset_at,
// the observed time plus reset_after_seconds is the reset.
func TestCodexUsageFallsBackToResetAfter(t *testing.T) {
	p, _, _ := codexUsagePoller(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{
			"plan_type": "plus",
			"rate_limit": {
				"primary_window": {"used_percent": 42, "limit_window_seconds": 18000, "reset_after_seconds": 3600}
			}
		}`)
	})
	reading, err := p.Poll(context.Background(), "codex", codexUsageProvider())
	if err != nil {
		t.Fatalf("poll: %v", err)
	}
	if len(reading.Windows) != 1 {
		t.Fatalf("windows = %+v, want one", reading.Windows)
	}
	wantReset := usageObserved.Add(3600 * time.Second)
	if got := reading.Windows[0].ResetsAt; got == nil || !got.Equal(wantReset) {
		t.Errorf("reset = %v, want %v", got, wantReset)
	}
}

// TestCodexUsageWithoutWindowsIsAnError pins an answer naming no window: the
// poller's own provider-neutral sentence.
func TestCodexUsageWithoutWindowsIsAnError(t *testing.T) {
	p, _, _ := codexUsagePoller(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"plan_type":"plus"}`)
	})
	_, err := p.Poll(context.Background(), "codex", codexUsageProvider())
	if err == nil || !strings.Contains(err.Error(), "no window") {
		t.Fatalf("err = %v, want an answer that carried no window", err)
	}
}

// TestCodexUsageSendsTheSignIn pins the request: the endpoint's path, the
// sign-in as the bearer, the originator and the account id header.
func TestCodexUsageSendsTheSignIn(t *testing.T) {
	token := codexTestToken("acct-abc")
	engine, _ := codexTestEngine(t, token)
	p := newUsageTestPoller(t, func(w http.ResponseWriter, r *http.Request) {
		if got, want := r.URL.Path, "/backend-api/wham/usage"; got != want {
			t.Errorf("path = %q, want %q", got, want)
		}
		if got, want := r.Header.Get("Authorization"), "Bearer "+token; got != want {
			t.Errorf("Authorization = %q, want the stored sign-in as bearer", got)
		}
		if got, want := r.Header.Get(codexOriginatorHeader), codexOriginator; got != want {
			t.Errorf("originator = %q, want %q", got, want)
		}
		if got, want := r.Header.Get(codexAccountIDHeader), "acct-abc"; got != want {
			t.Errorf("account id = %q, want %q", got, want)
		}
		writeJSON(w, `{"plan_type":"plus","rate_limit":{"primary_window":{"used_percent":1,"limit_window_seconds":18000}}}`)
	})
	p.Auth = codexUsageAuth{engine: engine}
	if _, err := p.Poll(context.Background(), "codex", codexUsageProvider()); err != nil {
		t.Fatalf("poll: %v", err)
	}
	if n := p.hits.Load(); n != 1 {
		t.Errorf("hits = %d, want 1", n)
	}
}

// TestCodexUsageErrorsNameNoSecret pins the secret rule: a 401 and a 500 whose
// bodies repeat the token give errors holding neither the token nor the
// account id, and the stored sign-in is still there.
func TestCodexUsageErrorsNameNoSecret(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			token := codexTestToken("acct-abc")
			engine, store := codexTestEngine(t, token)
			p := newUsageTestPoller(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				_, _ = io.WriteString(w, `{"detail":"bad token `+token+` for acct-abc"}`)
			})
			p.Auth = codexUsageAuth{engine: engine}
			_, err := p.Poll(context.Background(), "codex", codexUsageProvider())
			if err == nil {
				t.Fatal("poll succeeded, want an error")
			}
			if strings.Contains(err.Error(), token) {
				t.Errorf("err = %v, want the token nowhere in it", err)
			}
			if strings.Contains(err.Error(), "acct-abc") {
				t.Errorf("err = %v, want the account id nowhere in it", err)
			}
			raw, getErr := store.Get("marshal:provider:codex")
			if getErr != nil || len(raw) == 0 {
				t.Fatalf("store.Get = %q, %v, want the sign-in still stored", raw, getErr)
			}
		})
	}
}

// TestCodexUsageSignedOutSendsNothing pins the signed-out answer: the fixed
// sentence and no request.
func TestCodexUsageSignedOutSendsNothing(t *testing.T) {
	engine := &oauth.Engine{
		StorageKey: "marshal:provider:codex",
		Store:      credentials.NewMemStore(),
	}
	p := newUsageTestPoller(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("a request was sent while signed out")
	})
	p.Auth = codexUsageAuth{engine: engine}
	reading, err := p.Poll(context.Background(), "codex", codexUsageProvider())
	if reading != nil {
		t.Errorf("reading = %+v, want nil", reading)
	}
	if err == nil || !strings.Contains(err.Error(), "sign in again to read its usage") {
		t.Fatalf("err = %v, want the fixed signed-out sentence", err)
	}
	if n := p.hits.Load(); n != 0 {
		t.Errorf("hits = %d, want none", n)
	}
}

// TestCodexUsageWithoutAResolverSendsNothing pins the test-isolation rule: a
// poller with no Auth reports an error and sends nothing.
func TestCodexUsageWithoutAResolverSendsNothing(t *testing.T) {
	p := newUsageTestPoller(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("a request was sent without a resolver")
	})
	reading, err := p.Poll(context.Background(), "codex", codexUsageProvider())
	if reading != nil {
		t.Errorf("reading = %+v, want nil", reading)
	}
	if err == nil {
		t.Fatal("poll succeeded with no resolver, want an error")
	}
	if n := p.hits.Load(); n != 0 {
		t.Errorf("hits = %d, want none", n)
	}
}

// TestCodexUsageOnlyCoversChatGPT pins the reader's choice: an openai_codex
// provider over https at exactly chatgpt.com, and nothing else.
func TestCodexUsageOnlyCoversChatGPT(t *testing.T) {
	cases := []struct {
		name string
		pc   config.ProviderConfig
		want bool
	}{
		{"template", codexUsageProvider(), true},
		{"http", config.ProviderConfig{Type: "openai_codex", BaseURL: "http://chatgpt.com/backend-api"}, false},
		{"lookalike", config.ProviderConfig{Type: "openai_codex", BaseURL: "https://chatgpt.com.evil.example/backend-api"}, false},
		{"subdomain", config.ProviderConfig{Type: "openai_codex", BaseURL: "https://api.chatgpt.com/backend-api"}, false},
		{"other-type", config.ProviderConfig{Type: "openai_compatible", BaseURL: "https://chatgpt.com/backend-api"}, false},
		{"empty-base", config.ProviderConfig{Type: "openai_codex", BaseURL: ""}, false},
	}
	for _, tc := range cases {
		if got := PollsUsage(tc.pc); got != tc.want {
			t.Errorf("PollsUsage(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestCodexUsageRenewalSurvivesACancelledCaller pins C5: the token source's
// renewal does not see the caller's cancellation.
func TestCodexUsageRenewalSurvivesACancelledCaller(t *testing.T) {
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"renewed-token","refresh_token":"refresh-next","expires_in":3600,"token_type":"Bearer"}`)
	}))
	t.Cleanup(tokenSrv.Close)

	store := credentials.NewMemStore()
	raw, err := json.Marshal(oauth.StoredTokens{
		AccessToken:   "expired-token",
		RefreshToken:  "refresh-test",
		ExpiresAt:     time.Now().Add(-time.Hour),
		IssuedAt:      time.Now().Add(-2 * time.Hour),
		TokenEndpoint: tokenSrv.URL,
	})
	if err != nil {
		t.Fatalf("marshal stored tokens: %v", err)
	}
	if err := store.Set("marshal:provider:codex", raw); err != nil {
		t.Fatalf("store.Set: %v", err)
	}

	renewalCtxErr := make(chan error, 1)
	engine := &oauth.Engine{
		ServerURL:  "https://auth.test.invalid",
		StorageKey: "marshal:provider:codex",
		Store:      store,
		Flow: oauth.FlowConfig{
			Issuer:       "https://auth.test.invalid",
			AuthorizeURL: "https://auth.test.invalid/oauth/authorize",
			TokenURL:     tokenSrv.URL,
			ClientID:     "app_test",
		},
		Renewing: func(ctx context.Context) (func(), error) {
			renewalCtxErr <- ctx.Err()
			return func() {}, nil
		},
	}
	p := newUsageTestPoller(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"plan_type":"plus","rate_limit":{"primary_window":{"used_percent":1,"limit_window_seconds":18000}}}`)
	})
	p.Auth = codexUsageAuth{engine: engine}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _ = p.Poll(ctx, "codex", codexUsageProvider())

	select {
	case err := <-renewalCtxErr:
		if err != nil {
			t.Fatalf("renewal context error = %v, want nil: the caller's cancellation must not reach it", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the renewal hook was never called")
	}
}

// TestUsagePollerRefusesACrossHostRedirect pins the shared client's redirect
// policy: one host only, at most ten redirects.
func TestUsagePollerRefusesACrossHostRedirect(t *testing.T) {
	p := &UsagePoller{}
	client := p.httpClient()
	if client.CheckRedirect == nil {
		t.Fatal("the shared client has no redirect check")
	}
	from := &http.Request{URL: &url.URL{Scheme: "https", Host: "chatgpt.com", Path: "/backend-api/wham/usage"}}
	toOther := &http.Request{URL: &url.URL{Scheme: "https", Host: "evil.example", Path: "/wham/usage"}}
	if err := client.CheckRedirect(toOther, []*http.Request{from}); err == nil {
		t.Fatal("a cross-host redirect was allowed")
	}
	toSame := &http.Request{URL: &url.URL{Scheme: "https", Host: "chatgpt.com", Path: "/backend-api/wham/usage2"}}
	if err := client.CheckRedirect(toSame, []*http.Request{from}); err != nil {
		t.Fatalf("a same-host redirect was refused: %v", err)
	}
	via := make([]*http.Request, 10)
	for i := range via {
		via[i] = from
	}
	if err := client.CheckRedirect(toSame, via); err == nil {
		t.Fatal("an eleventh redirect was allowed")
	}
}
