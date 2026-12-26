package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"marshal/internal/credentials"
	"marshal/internal/oauth"
)

// fakeCodexDevice is a test server speaking the recorded codex device flow.
type fakeCodexDevice struct {
	server *httptest.Server

	mu           sync.Mutex
	userCodeBody map[string]any
	userCodeCode int
	pollAnswer   func(call int) (int, string)
	pollCalls    int
	pollTimes    []time.Time
	exchangeCode int
	exchangeBody map[string]any
	lastTokenReq map[string]string
}

func newFakeCodexDevice(t *testing.T, usercode map[string]any, poll func(call int) (int, string)) *fakeCodexDevice {
	t.Helper()
	f := &fakeCodexDevice{
		userCodeBody: usercode,
		userCodeCode: http.StatusOK,
		pollAnswer:   poll,
		exchangeCode: http.StatusOK,
		exchangeBody: map[string]any{
			"access_token":  "access-test-token-value",
			"refresh_token": "refresh-test-token-value",
			"expires_in":    3600,
			"token_type":    "Bearer",
		},
	}
	mux := http.NewServeMux()
	mux.HandleFunc(codexDeviceUserCodePath, func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		code := f.userCodeCode
		body := f.userCodeBody
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(body)
	})
	mux.HandleFunc(codexDeviceTokenPath, func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.pollCalls++
		call := f.pollCalls
		f.pollTimes = append(f.pollTimes, time.Now())
		fn := f.pollAnswer
		f.mu.Unlock()
		status, body := fn(call)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	})
	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.mu.Lock()
		f.lastTokenReq = map[string]string{
			"grant_type":    r.Form.Get("grant_type"),
			"code":          r.Form.Get("code"),
			"redirect_uri":  r.Form.Get("redirect_uri"),
			"client_id":     r.Form.Get("client_id"),
			"code_verifier": r.Form.Get("code_verifier"),
		}
		status := f.exchangeCode
		body := f.exchangeBody
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status >= 300 {
			_, _ = io.WriteString(w, `{"error":"invalid_grant","error_description":"the token request body secret"}`)
			return
		}
		_ = json.NewEncoder(w).Encode(body)
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeCodexDevice) engine(store *credentials.MemStore) *oauth.Engine {
	if store == nil {
		store = credentials.NewMemStore()
	}
	return &oauth.Engine{
		ServerURL:  f.server.URL,
		StorageKey: "marshal:provider:codex",
		Store:      store,
		HTTPClient: f.server.Client(),
		Flow: oauth.FlowConfig{
			Issuer:   f.server.URL,
			ClientID: "client-test",
		},
	}
}

const approvedPoll = `{"authorization_code":"auth-code-123","code_challenge":"ch","code_verifier":"verifier-456"}`

func TestDeviceSignInStoresTheTokens(t *testing.T) {
	f := newFakeCodexDevice(t,
		map[string]any{"device_auth_id": "dev-1", "user_code": "ABCD-EFGH", "interval": "1"},
		func(int) (int, string) { return http.StatusOK, approvedPoll })
	store := credentials.NewMemStore()
	engine := f.engine(store)

	var shown DeviceCode
	if err := AuthorizeCodexDevice(context.Background(), engine, func(dc DeviceCode) { shown = dc }); err != nil {
		t.Fatalf("AuthorizeCodexDevice: %v", err)
	}
	if shown.Code != "ABCD-EFGH" {
		t.Fatalf("shown code = %q, want ABCD-EFGH", shown.Code)
	}
	if shown.URL != f.server.URL+"/codex/device" {
		t.Fatalf("shown URL = %q", shown.URL)
	}
	if d := time.Until(shown.ExpiresAt); d < 14*time.Minute || d > 16*time.Minute {
		t.Fatalf("code lifetime = %v, want about 15 minutes", d)
	}

	stored, err := engine.LoadToken(context.Background())
	if err != nil {
		t.Fatalf("LoadToken: %v", err)
	}
	if stored == nil || stored.AccessToken != "access-test-token-value" || stored.RefreshToken != "refresh-test-token-value" {
		t.Fatalf("stored tokens = %+v", stored)
	}
	if stored.ClientID != "client-test" {
		t.Fatalf("stored ClientID = %q, want client-test", stored.ClientID)
	}
	if stored.TokenEndpoint != f.server.URL+"/oauth/token" {
		t.Fatalf("stored TokenEndpoint = %q", stored.TokenEndpoint)
	}
	f.mu.Lock()
	req := f.lastTokenReq
	f.mu.Unlock()
	if req["code"] != "auth-code-123" || req["code_verifier"] != "verifier-456" || req["redirect_uri"] != f.server.URL+"/deviceauth/callback" {
		t.Fatalf("token exchange request = %+v", req)
	}
}

func TestDeviceSignInWaitsWhileItIsPending(t *testing.T) {
	f := newFakeCodexDevice(t,
		map[string]any{"device_auth_id": "dev-1", "user_code": "CODE", "interval": "1"},
		func(call int) (int, string) {
			if call < 3 {
				if call == 1 {
					return http.StatusForbidden, "pending"
				}
				return http.StatusNotFound, "pending"
			}
			return http.StatusOK, approvedPoll
		})
	engine := f.engine(nil)
	if err := AuthorizeCodexDevice(context.Background(), engine, func(DeviceCode) {}); err != nil {
		t.Fatalf("AuthorizeCodexDevice: %v", err)
	}
	if f.pollCalls != 3 {
		t.Fatalf("poll calls = %d, want 3", f.pollCalls)
	}
}

func TestDeviceSignInSurvivesABrokenPoll(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case codexDeviceUserCodePath:
			_ = json.NewEncoder(w).Encode(map[string]any{"device_auth_id": "dev-1", "user_code": "CODE", "interval": "1"})
		case codexDeviceTokenPath:
			n := calls.Add(1)
			if n == 1 {
				// Abruptly drop the connection.
				hj, ok := w.(http.Hijacker)
				if !ok {
					t.Fatal("hijacking unavailable")
				}
				conn, _, err := hj.Hijack()
				if err != nil {
					t.Fatal(err)
				}
				_ = conn.Close()
				return
			}
			if n == 2 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_, _ = io.WriteString(w, approvedPoll)
		case "/oauth/token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "a", "refresh_token": "r", "expires_in": 3600})
		}
	}))
	defer srv.Close()
	engine := &oauth.Engine{
		ServerURL:  srv.URL,
		StorageKey: "marshal:provider:codex",
		Store:      credentials.NewMemStore(),
		HTTPClient: srv.Client(),
		Flow:       oauth.FlowConfig{Issuer: srv.URL, ClientID: "client-test"},
	}
	if err := AuthorizeCodexDevice(context.Background(), engine, func(DeviceCode) {}); err != nil {
		t.Fatalf("AuthorizeCodexDevice: %v", err)
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("poll calls = %d, want 3", got)
	}
}

func TestDeviceSignInSlowsDownWhenAsked(t *testing.T) {
	f := newFakeCodexDevice(t,
		map[string]any{"device_auth_id": "dev-1", "user_code": "CODE", "interval": "1"},
		func(call int) (int, string) {
			if call == 1 {
				return http.StatusTooManyRequests, ""
			}
			return http.StatusOK, approvedPoll
		})
	engine := f.engine(nil)
	if err := AuthorizeCodexDevice(context.Background(), engine, func(DeviceCode) {}); err != nil {
		t.Fatalf("AuthorizeCodexDevice: %v", err)
	}
	if len(f.pollTimes) < 2 {
		t.Fatalf("poll calls = %d, want at least 2", len(f.pollTimes))
	}
	if gap := f.pollTimes[1].Sub(f.pollTimes[0]); gap < 1500*time.Millisecond {
		t.Fatalf("gap after 429 = %v, want about 2s (doubled from 1s)", gap)
	}
}

func TestDeviceSignInRunsOut(t *testing.T) {
	now := time.Now()
	var ticks atomic.Int32
	old := deviceCodeClock
	deviceCodeClock = func() time.Time {
		// The answer arrives at t0; after the first pending poll, the clock
		// is past the 15-minute window.
		if ticks.Add(1) > 3 {
			return now.Add(16 * time.Minute)
		}
		return now
	}
	t.Cleanup(func() { deviceCodeClock = old })

	f := newFakeCodexDevice(t,
		map[string]any{"device_auth_id": "dev-1", "user_code": "CODE", "interval": "1"},
		func(int) (int, string) { return http.StatusForbidden, "" })
	engine := f.engine(nil)
	err := AuthorizeCodexDevice(context.Background(), engine, func(DeviceCode) {})
	if !errors.Is(err, ErrDeviceCodeExpired) {
		t.Fatalf("error = %v, want ErrDeviceCodeExpired", err)
	}
}

func TestDeviceSignInWithoutACode(t *testing.T) {
	f := newFakeCodexDevice(t, map[string]any{"device_auth_id": "dev-1"}, nil)
	engine := f.engine(nil)
	err := AuthorizeCodexDevice(context.Background(), engine, func(DeviceCode) {})
	if !errors.Is(err, ErrDeviceCodeUnavailable) {
		t.Fatalf("error = %v, want ErrDeviceCodeUnavailable", err)
	}

	// A refusal on the first request is unavailable too.
	f2 := newFakeCodexDevice(t, map[string]any{"error": "not_allowed"}, nil)
	f2.userCodeCode = http.StatusBadRequest
	engine2 := f2.engine(nil)
	err = AuthorizeCodexDevice(context.Background(), engine2, func(DeviceCode) {})
	if !errors.Is(err, ErrDeviceCodeUnavailable) {
		t.Fatalf("refusal error = %v, want ErrDeviceCodeUnavailable", err)
	}

	// A failed connection keeps its own error, not the unavailable sentinel.
	broken := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("connection refused")
	})}
	engine3 := &oauth.Engine{Store: credentials.NewMemStore(), HTTPClient: broken, Flow: oauth.FlowConfig{Issuer: "http://127.0.0.1:1"}}
	err = AuthorizeCodexDevice(context.Background(), engine3, func(DeviceCode) {})
	if err == nil || errors.Is(err, ErrDeviceCodeUnavailable) {
		t.Fatalf("connection error = %v, want its own error", err)
	}
}

func TestDeviceSignInRefused(t *testing.T) {
	f := newFakeCodexDevice(t,
		map[string]any{"device_auth_id": "dev-1", "user_code": "CODE", "interval": "1"},
		func(int) (int, string) { return http.StatusBadRequest, `{"error":"invalid"}` })
	engine := f.engine(nil)
	err := AuthorizeCodexDevice(context.Background(), engine, func(DeviceCode) {})
	if !errors.Is(err, ErrDeviceCodeRefused) {
		t.Fatalf("error = %v, want ErrDeviceCodeRefused", err)
	}
	if !strings.Contains(err.Error(), "400") {
		t.Fatalf("error = %q, want the HTTP status", err.Error())
	}
}

func TestDeviceSignInEndsWithItsContext(t *testing.T) {
	f := newFakeCodexDevice(t,
		map[string]any{"device_auth_id": "dev-1", "user_code": "CODE", "interval": "5"},
		func(int) (int, string) { return http.StatusForbidden, "" })
	engine := f.engine(nil)
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	go func() {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
		}
		cancel()
	}()
	err := AuthorizeCodexDevice(ctx, engine, func(DeviceCode) { close(started) })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

func TestAFailedSignInKeepsTheOldOne(t *testing.T) {
	f := newFakeCodexDevice(t,
		map[string]any{"device_auth_id": "dev-1", "user_code": "CODE", "interval": "1"},
		func(int) (int, string) { return http.StatusBadRequest, "" })
	store := credentials.NewMemStore()
	engine := f.engine(store)
	if err := engine.StoreTokens(context.Background(), oauth.StoredTokens{
		AccessToken:  "old-access",
		RefreshToken: "old-refresh",
		ExpiresAt:    time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatalf("seed tokens: %v", err)
	}
	err := AuthorizeCodexDevice(context.Background(), engine, func(DeviceCode) {})
	if !errors.Is(err, ErrDeviceCodeRefused) {
		t.Fatalf("error = %v, want ErrDeviceCodeRefused", err)
	}
	stored, err := engine.LoadToken(context.Background())
	if err != nil || stored == nil || stored.AccessToken != "old-access" {
		t.Fatalf("stored after failure = %+v, %v; want the old sign-in", stored, err)
	}
}

func TestTheIntervalMayBeANumber(t *testing.T) {
	f := newFakeCodexDevice(t,
		map[string]any{"device_auth_id": "dev-1", "usercode": "ALT-CODE", "interval": 1},
		func(int) (int, string) { return http.StatusOK, approvedPoll })
	var shown DeviceCode
	if err := AuthorizeCodexDevice(context.Background(), f.engine(nil), func(dc DeviceCode) { shown = dc }); err != nil {
		t.Fatalf("AuthorizeCodexDevice: %v", err)
	}
	if shown.Code != "ALT-CODE" {
		t.Fatalf("shown code = %q, want ALT-CODE from usercode", shown.Code)
	}
	if got := parseDeviceInterval(json.RawMessage(`1`)); got != time.Second {
		t.Fatalf("number interval = %v, want 1s", got)
	}
	if got := parseDeviceInterval(json.RawMessage(`"0"`)); got != 5*time.Second {
		t.Fatalf("zero interval = %v, want 5s", got)
	}
}

func TestDeviceSignInLeaksNothing(t *testing.T) {
	const secretBody = "SECRET-BODY-VALUE-do-not-show"
	const secretCode = "DEVICECODE-9999"
	f := newFakeCodexDevice(t,
		map[string]any{"device_auth_id": "dev-1", "user_code": secretCode, "interval": "1"},
		func(int) (int, string) { return http.StatusBadRequest, secretBody })
	err := AuthorizeCodexDevice(context.Background(), f.engine(nil), func(DeviceCode) {})
	if err == nil {
		t.Fatal("expected an error")
	}
	msg := err.Error()
	for _, leak := range []string{secretBody, secretCode, "access-test-token-value", "refresh-test-token-value", "auth-code-123", "verifier-456"} {
		if strings.Contains(msg, leak) {
			t.Fatalf("error leaked %q: %s", leak, msg)
		}
	}

	// A token-endpoint refusal keeps only the status too.
	ok := newFakeCodexDevice(t,
		map[string]any{"device_auth_id": "dev-1", "user_code": secretCode, "interval": "1"},
		func(int) (int, string) { return http.StatusOK, approvedPoll })
	ok.exchangeCode = http.StatusBadRequest
	err = AuthorizeCodexDevice(context.Background(), ok.engine(nil), func(DeviceCode) {})
	if err == nil || !strings.Contains(err.Error(), "400") {
		t.Fatalf("exchange error = %v, want HTTP 400", err)
	}
	for _, leak := range []string{"token request body secret", "auth-code-123", "verifier-456", secretCode} {
		if strings.Contains(err.Error(), leak) {
			t.Fatalf("exchange error leaked %q: %s", leak, err.Error())
		}
	}
}

func TestCodexPlanFromTheToken(t *testing.T) {
	engine, _ := codexTestEngine(t, codexTestToken("acct-plan"))
	engine.Store = credentials.NewMemStore()
	if got := CodexPlan(context.Background(), engine); got != "" {
		t.Fatalf("CodexPlan with nothing stored = %q, want empty", got)
	}
	if err := engine.StoreTokens(context.Background(), oauth.StoredTokens{
		AccessToken: codexTestToken("acct-plan"),
		ExpiresAt:   time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatalf("StoreTokens: %v", err)
	}
	if got := CodexPlan(context.Background(), engine); got != "plus" {
		t.Fatalf("CodexPlan = %q, want plus", got)
	}
}
