package acp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/credentials"
	"marshal/internal/credentials/signins"
	"marshal/internal/llm/schema"
	"marshal/internal/oauth"
)

// fakeSignInDevice speaks the recorded codex device flow for a test manager.
type fakeSignInDevice struct {
	server   *httptest.Server
	approved atomic.Bool

	mu            sync.Mutex
	usercodeCalls int
	pollCalls     int
}

func newFakeSignInDevice(t *testing.T) *fakeSignInDevice {
	t.Helper()
	f := &fakeSignInDevice{}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/accounts/deviceauth/usercode", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.usercodeCalls++
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"device_auth_id": "dev-1", "user_code": "ABCD-EFGH", "interval": "1",
		})
	})
	mux.HandleFunc("/api/accounts/deviceauth/token", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.pollCalls++
		f.mu.Unlock()
		if !f.approved.Load() {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = io.WriteString(w, `{"authorization_code":"auth-code","code_verifier":"verifier"}`)
	})
	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("code") != "auth-code" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  signInTestToken("plus"),
			"refresh_token": "refresh-test-token",
			"expires_in":    3600,
			"token_type":    "Bearer",
		})
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func signInTestToken(plan string) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	claims, _ := json.Marshal(map[string]any{
		"https://api.openai.com/auth": map[string]any{
			"chatgpt_account_id": "acct-test",
			"chatgpt_plan_type":  plan,
		},
	})
	return header + "." + base64.RawURLEncoding.EncodeToString(claims) + ".sig"
}

func newSignInTestManager(t *testing.T, mode string, keyringOK bool) (*ConfigManager, *signins.Store, *fakeSignInDevice) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	m := NewConfigManager(home, nil, nil)
	m.probe = func(context.Context, string, config.ProviderConfig) ([]schema.ModelInfo, error) {
		return nil, errors.New("test-owned probe")
	}
	store := signins.Open(signins.Options{
		Mode: mode,
		Dir:  filepath.Join(home, "sign-ins"),
		Keyring: func() (credentials.Store, error) {
			if keyringOK {
				return credentials.NewMemStore(), nil
			}
			return nil, credentials.ErrKeyringUnavailable
		},
		Wait:         50 * time.Millisecond,
		FileFallback: true,
	})
	fake := newFakeSignInDevice(t)
	m.signIns.engine = func(name string) (*oauth.Engine, error) {
		return &oauth.Engine{
			ServerURL:  fake.server.URL,
			StorageKey: "marshal:provider:" + name,
			Store:      store,
			HTTPClient: fake.server.Client(),
			Flow: oauth.FlowConfig{
				Issuer:   fake.server.URL,
				ClientID: "client-test",
			},
		}, nil
	}
	return m, store, fake
}

func signInCall(t *testing.T, m *ConfigManager, name, action string) acpwire.ProviderSignIn {
	t.Helper()
	raw, err := json.Marshal(acpwire.SignInParams{Name: name, Action: action})
	if err != nil {
		t.Fatal(err)
	}
	v, err := m.SignIn(context.Background(), raw)
	if err != nil {
		t.Fatalf("sign_in %s %s: %v", action, name, err)
	}
	view, ok := v.(acpwire.ProviderSignIn)
	if !ok {
		t.Fatalf("sign_in %s answered %T", action, v)
	}
	return view
}

func waitForSignIn(t *testing.T, m *ConfigManager, name, state string) acpwire.ProviderSignIn {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		view := signInCall(t, m, name, "status")
		if view.State == state {
			return view
		}
		if time.Now().After(deadline) {
			t.Fatalf("sign-in state = %+v, want %q", view, state)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSignInStartsAndShowsACode(t *testing.T) {
	m, _, _ := newSignInTestManager(t, "file", false)
	defer signInCall(t, m, "codex-sub", "cancel")

	view := signInCall(t, m, "codex-sub", "start")
	if view.State != "waiting" || view.Code != "ABCD-EFGH" {
		t.Fatalf("start = %+v, want waiting with a code", view)
	}
	if !strings.HasSuffix(view.URL, "/codex/device") {
		t.Fatalf("URL = %q, want the codex device page", view.URL)
	}
	if view.Kept != "file" {
		t.Fatalf("Kept = %q, want file", view.Kept)
	}
	expires, err := time.Parse(time.RFC3339, view.ExpiresAt)
	if err != nil {
		t.Fatalf("ExpiresAt %q: %v", view.ExpiresAt, err)
	}
	if left := time.Until(expires); left < 14*time.Minute || left > 16*time.Minute {
		t.Fatalf("time left = %v, want about 15 minutes", left)
	}
	cfg := cfgGet(t, m)
	if _, ok := cfg.Providers["codex-sub"]; ok {
		t.Fatal("starting a sign-in wrote a provider")
	}
}

func TestASecondStartShowsTheSameCode(t *testing.T) {
	m, _, fake := newSignInTestManager(t, "file", false)
	defer signInCall(t, m, "codex-sub", "cancel")

	first := signInCall(t, m, "codex-sub", "start")
	second := signInCall(t, m, "codex-sub", "start")
	if first.Code == "" || first.Code != second.Code || first.URL != second.URL {
		t.Fatalf("second start = %+v, want the same code as %+v", second, first)
	}
	fake.mu.Lock()
	calls := fake.usercodeCalls
	fake.mu.Unlock()
	if calls != 1 {
		t.Fatalf("usercode requests = %d, want 1", calls)
	}
}

func TestAnApprovedSignInCreatesTheProvider(t *testing.T) {
	m, _, fake := newSignInTestManager(t, "file", false)
	fake.approved.Store(true)

	signInCall(t, m, "codex-sub", "start")
	view := waitForSignIn(t, m, "codex-sub", "in")
	if view.Plan != "plus" {
		t.Fatalf("Plan = %q, want plus", view.Plan)
	}
	if view.Kept != "file" {
		t.Fatalf("Kept = %q, want file", view.Kept)
	}
	cfg := cfgGet(t, m)
	pv, ok := cfg.Providers["codex-sub"]
	if !ok {
		t.Fatal("approved sign-in wrote no provider")
	}
	if pv.Type != "openai_codex" || pv.Auth != "oauth" || pv.Template != "openai-codex" {
		t.Fatalf("provider = %+v, want the openai-codex subscription template", pv)
	}
}

func TestCancelLeavesNoProvider(t *testing.T) {
	m, store, _ := newSignInTestManager(t, "file", false)
	view := signInCall(t, m, "codex-sub", "start")
	if view.State != "waiting" {
		t.Fatalf("start = %+v, want waiting", view)
	}
	signInCall(t, m, "codex-sub", "cancel")
	if got := signInCall(t, m, "codex-sub", "status"); got.State != "out" {
		t.Fatalf("status after cancel = %+v, want out", got)
	}
	if _, ok := cfgGet(t, m).Providers["codex-sub"]; ok {
		t.Fatal("cancelled sign-in left a provider")
	}
	if _, err := store.Get("marshal:provider:codex-sub"); !errors.Is(err, credentials.ErrNotFound) {
		t.Fatalf("cancelled sign-in left tokens: %v", err)
	}
}

func TestSignInNamesWhereItIsKept(t *testing.T) {
	fileM, _, _ := newSignInTestManager(t, "file", false)
	fileView := signInCall(t, fileM, "codex-sub", "status")
	if fileView.Kept != "file" {
		t.Fatalf("file mode Kept = %q, want file", fileView.Kept)
	}
	keyM, _, _ := newSignInTestManager(t, "auto", true)
	keyView := signInCall(t, keyM, "codex-sub", "status")
	if keyView.Kept != "keychain" {
		t.Fatalf("keychain mode Kept = %q, want keychain", keyView.Kept)
	}
}

func TestSignInWhereNothingTakesIt(t *testing.T) {
	m, _, _ := newSignInTestManager(t, "keychain", false)
	view := signInCall(t, m, "codex-sub", "start")
	if view.State != "failed" || view.Reason != "storage" {
		t.Fatalf("start = %+v, want a storage failure", view)
	}
	if !strings.Contains(view.Message, `sign_ins = "file"`) {
		t.Fatalf("Message = %q, want it to name sign_ins = \"file\"", view.Message)
	}
	if _, ok := cfgGet(t, m).Providers["codex-sub"]; ok {
		t.Fatal("failed start left a provider")
	}
}

func TestSignInAgainKeepsTheProvider(t *testing.T) {
	m, store, fake := newSignInTestManager(t, "file", false)
	fake.approved.Store(true)
	signInCall(t, m, "codex-sub", "start")
	waitForSignIn(t, m, "codex-sub", "in")

	fake.approved.Store(false)
	again := signInCall(t, m, "codex-sub", "start")
	if again.State != "waiting" || again.Code == "" {
		t.Fatalf("second start = %+v, want a new code", again)
	}
	if _, ok := cfgGet(t, m).Providers["codex-sub"]; !ok {
		t.Fatal("starting again removed the provider")
	}
	if _, err := store.Get("marshal:provider:codex-sub"); err != nil {
		t.Fatalf("starting again lost the old sign-in: %v", err)
	}
	signInCall(t, m, "codex-sub", "cancel")
	if got := waitForSignIn(t, m, "codex-sub", "in"); got.State != "in" {
		t.Fatalf("status after cancel = %+v, want the old sign-in still in", got)
	}
}

func TestSignOutKeepsTheProvider(t *testing.T) {
	m, store, fake := newSignInTestManager(t, "file", false)
	fake.approved.Store(true)
	signInCall(t, m, "codex-sub", "start")
	waitForSignIn(t, m, "codex-sub", "in")

	out := signInCall(t, m, "codex-sub", "sign_out")
	if out.State != "out" {
		t.Fatalf("sign_out = %+v, want out", out)
	}
	if _, err := store.Get("marshal:provider:codex-sub"); !errors.Is(err, credentials.ErrNotFound) {
		t.Fatalf("sign_out left tokens: %v", err)
	}
	if _, ok := cfgGet(t, m).Providers["codex-sub"]; !ok {
		t.Fatal("sign_out removed the provider")
	}
}

func TestAViewerCannotSignIn(t *testing.T) {
	h := registeredHandlers(t, true)
	fn, ok := h["config/sign_in"]
	if !ok {
		t.Fatal("config/sign_in is not registered on a viewer")
	}
	_, err := fn(context.Background(), json.RawMessage(`{"name":"codex-sub","action":"start"}`))
	if err == nil || !strings.Contains(err.Error(), "a viewer connection cannot start or load a session") {
		t.Fatalf("config/sign_in on a viewer = %v, want the lifecycle refusal", err)
	}
}

func TestAProviderThatCannotBeWrittenLeavesNoSignIn(t *testing.T) {
	m, store, fake := newSignInTestManager(t, "file", false)
	m.signIns.create = func(string) error { return errors.New("disk full") }
	fake.approved.Store(true)

	signInCall(t, m, "codex-sub", "start")
	view := waitForSignIn(t, m, "codex-sub", "failed")
	if view.Reason != "storage" {
		t.Fatalf("failure = %+v, want storage", view)
	}
	if _, err := store.Get("marshal:provider:codex-sub"); !errors.Is(err, credentials.ErrNotFound) {
		t.Fatalf("a failed provider write left a sign-in: %v", err)
	}
	if _, ok := cfgGet(t, m).Providers["codex-sub"]; ok {
		t.Fatal("failed provider write left a provider")
	}
}
