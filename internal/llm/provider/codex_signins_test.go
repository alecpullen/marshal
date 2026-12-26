package provider

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/internal/credentials"
	"marshal/internal/credentials/signins"
	"marshal/internal/oauth"
)

// useSignInsSeam replaces the package's sign-in store and data-dir seams for
// one test, so nothing reads or writes the machine's own keyring or data dir.
func useSignInsSeam(t *testing.T, open func() (*signins.Store, error), dir string) {
	t.Helper()
	oldOpen, oldDir := codexSignInsOpen, codexSignInsDir
	t.Cleanup(func() {
		codexSignInsOpen = oldOpen
		codexSignInsDir = oldDir
	})
	codexSignInsOpen = open
	codexSignInsDir = func() (string, error) { return dir, nil }
}

// TestCodexEngineKeepsItsSignInWithoutAKeyring: on a machine whose keyring
// cannot keep a secret, a subscription's sign-in is stored in the private file,
// refreshed there, and the renewal takes its lock in the data directory.
func TestCodexEngineKeepsItsSignInWithoutAKeyring(t *testing.T) {
	dir := t.TempDir()
	signInDir := filepath.Join(dir, "sign-ins")
	store := signins.Open(signins.Options{
		Mode: "auto",
		Dir:  signInDir,
		Keyring: func() (credentials.Store, error) {
			return nil, credentials.ErrKeyringUnavailable
		},
		Wait:         50 * time.Millisecond,
		FileFallback: true,
	})
	useSignInsSeam(t, func() (*signins.Store, error) { return store, nil }, dir)

	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/token" {
			http.NotFound(w, r)
			return
		}
		calls++
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "access-new",
			"refresh_token": "refresh-new",
			"expires_in":    3600,
			"token_type":    "Bearer",
		})
	}))
	defer srv.Close()

	engine, err := NewCodexOAuthEngine("codex")
	if err != nil {
		t.Fatalf("NewCodexOAuthEngine: %v", err)
	}
	if engine.Renewing == nil {
		t.Fatal("NewCodexOAuthEngine set no renewal lock")
	}
	engine.HTTPClient = srv.Client()
	engine.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	engine.Flow = oauth.FlowConfig{
		Issuer:       srv.URL,
		AuthorizeURL: srv.URL + "/authorize",
		TokenURL:     srv.URL + "/token",
		ClientID:     "client",
	}
	expired, err := json.Marshal(oauth.StoredTokens{
		AccessToken:  "access-old",
		RefreshToken: "refresh-R1",
		ClientID:     "client",
		ExpiresAt:    time.Now().Add(-time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Set(engine.StorageKey, expired); err != nil {
		t.Fatalf("seed the sign-in: %v", err)
	}

	token, err := engine.TokenSource(context.Background())
	if err != nil {
		t.Fatalf("TokenSource: %v", err)
	}
	if token != "access-new" {
		t.Fatalf("token = %q, want access-new", token)
	}
	if calls != 1 {
		t.Fatalf("token endpoint called %d times, want 1", calls)
	}
	place, err := store.Where(engine.StorageKey)
	if err != nil || place != signins.File {
		t.Fatalf("Where = %q, %v; want file", place, err)
	}
	entries, err := os.ReadDir(signInDir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("no private sign-in file was written: %v", err)
	}
	raw, err := store.Get(engine.StorageKey)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	var kept oauth.StoredTokens
	if err := json.Unmarshal(raw, &kept); err != nil {
		t.Fatalf("decode stored sign-in: %v", err)
	}
	if kept.AccessToken != "access-new" || kept.RefreshToken != "refresh-new" {
		t.Fatalf("stored sign-in = %+v, want the refreshed pair", kept)
	}
	locks, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	foundLock := false
	for _, e := range locks {
		if strings.HasPrefix(e.Name(), "oauth-renew-") {
			foundLock = true
		}
	}
	if !foundLock {
		t.Fatal("the renewal did not take its lock in the data directory")
	}
}

// TestCodexEngineRefusesWhereOnlyTheKeychainIsAllowed: keychain mode never
// falls back to a file, so an unavailable keyring refuses before a browser
// opens.
func TestCodexEngineRefusesWhereOnlyTheKeychainIsAllowed(t *testing.T) {
	dir := t.TempDir()
	signInDir := filepath.Join(dir, "sign-ins")
	store := signins.Open(signins.Options{
		Mode: "keychain",
		Dir:  signInDir,
		Keyring: func() (credentials.Store, error) {
			return nil, credentials.ErrKeyringUnavailable
		},
		Wait:         time.Second,
		FileFallback: true,
	})
	useSignInsSeam(t, func() (*signins.Store, error) { return store, nil }, dir)

	if _, err := NewCodexOAuthEngine("codex"); err == nil {
		t.Fatal("NewCodexOAuthEngine succeeded with only an unavailable keychain allowed")
	} else if !strings.Contains(err.Error(), credentials.ErrKeyringUnavailable.Error()) {
		t.Fatalf("error = %q, want ErrKeyringUnavailable in the chain", err.Error())
	}
	if _, err := os.Stat(signInDir); !os.IsNotExist(err) {
		t.Fatalf("keychain mode created a file store: %v", err)
	}
}

// TestAnUnreadableConfigDoesNotChooseTheFile: a config that cannot be read is
// reported, never treated as a quiet choice of the private file.
func TestAnUnreadableConfigDoesNotChooseTheFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("MARSHAL_CONFIG_DIR", filepath.Join(home, "config"))
	t.Setenv("MARSHAL_DATA_DIR", filepath.Join(home, "data"))
	cfgPath := filepath.Join(home, "config", "config.toml")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte("[credentials]\nsign_ins = \"vault\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := OpenSignIns(); err == nil {
		t.Fatal("OpenSignIns accepted an unreadable config")
	} else if !strings.Contains(err.Error(), "sign_ins") {
		t.Fatalf("error = %q, want it to name sign_ins", err.Error())
	}
	if _, err := os.Stat(filepath.Join(home, "data", "sign-ins")); !os.IsNotExist(err) {
		t.Fatalf("a store was created for an unreadable config: %v", err)
	}
}

// The config's file choice reaches the store OpenSignIns hands the engine.
func TestOpenSignInsReadsTheFileChoice(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("MARSHAL_CONFIG_DIR", filepath.Join(home, "config"))
	t.Setenv("MARSHAL_DATA_DIR", filepath.Join(home, "data"))
	cfgPath := filepath.Join(home, "config", "config.toml")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte("[credentials]\nsign_ins = \"file\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := OpenSignIns()
	if err != nil {
		t.Fatalf("OpenSignIns: %v", err)
	}
	if place, err := store.Takes(); err != nil || place != signins.File {
		t.Fatalf("Takes = %q, %v; want file", place, err)
	}
	if err := store.Set("marshal:provider:codex", []byte("token")); err != nil {
		t.Fatalf("Set: %v", err)
	}
	got, err := store.Get("marshal:provider:codex")
	if err != nil || string(got) != "token" {
		t.Fatalf("Get = %q, %v; want token", got, err)
	}
	if _, err := os.Stat(filepath.Join(home, "data", "sign-ins")); err != nil {
		t.Fatalf("the private sign-in directory was not written: %v", err)
	}
}
