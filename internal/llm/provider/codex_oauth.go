package provider

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"marshal/internal/app/config"
	"marshal/internal/credentials"
	"marshal/internal/credentials/signins"
	"marshal/internal/llm/provider/oauthworker"
	"marshal/internal/oauth"
)

// Codex OAuth flow constants. Transcribed from the codex CLI source tree
// (openai/codex @ 44fe510c) and confirmed against the live authorization
// server by the spike — see docs/codex-spike-findings-2026-09-14.md §1.
//
// These are the values that make the codex flow a *pinned* flow: the
// authorization server is known, the client is a fixed public client with no
// secret, and there is no dynamic client registration.
const (
	// codexClientID is the public client_id baked into the codex CLI. It is
	// not a secret (public clients have none) and codex itself ships it as
	// a constant.
	codexClientID = "app_EMoamEEZ73f0CkXaXp7hrann"

	// codexIssuer is the authorization server base URL.
	codexIssuer = "https://auth.openai.com"

	// codexAuthorizeURL and codexTokenURL are the pinned endpoints.
	codexAuthorizeURL = codexIssuer + "/oauth/authorize"
	codexTokenURL     = codexIssuer + "/oauth/token"

	// codexScope is the scope set codex requests.
	codexScope = "openid profile email offline_access api.connectors.read api.connectors.invoke"

	// codexRedirectPort and codexRedirectFallbackPort are the loopback ports
	// codex tries, in order. The redirect path is fixed.
	codexRedirectPort         = 1455
	codexRedirectFallbackPort = 1457
)

// codexExtraAuthorizeParams are the server-specific authorization query
// parameters codex sends. They select the simplified CLI flow and ask for
// organization claims on the id_token.
var codexExtraAuthorizeParams = map[string]string{
	"id_token_add_organizations": "true",
	"codex_cli_simplified_flow":  "true",
	"originator":                 codexOriginator,
}

// codexScopes is codexScope split into the slice the engine expects.
var codexScopes = splitScopes(codexScope)

// splitScopes splits a space-separated scope string.
func splitScopes(s string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == ' ' {
			if i > start {
				out = append(out, s[start:i])
			}
			start = i + 1
		}
	}
	return out
}

// codexSignInsOpen and codexSignInsDir are seams for tests: the engine needs a
// sign-in store and a data directory, neither of which a test may take from
// the ambient machine.
var (
	codexSignInsOpen = OpenSignIns
	codexSignInsDir  = signInsDataDir
)

// OpenSignIns is this machine's store for subscription sign-ins, as the user's
// config chooses it. The choice is read at each call; an unreadable config is
// an error, never a silent choice of the file.
func OpenSignIns() (*signins.Store, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("find home directory: %w", err)
	}
	layers, err := config.LoadLayers(config.LoadOptions{
		HomeDir: home, WorkingDir: home, SkipProjectConfig: true,
	})
	if err != nil {
		return nil, err
	}
	return signins.Open(signins.Options{
		Mode: layers.Merged.Credentials.SignIns,
		Dir:  filepath.Join(config.DataDir(home), "sign-ins"),
		Keyring: func() (credentials.Store, error) {
			return credentials.New("marshal")
		},
		FileFallback: runtime.GOOS == "linux",
	}), nil
}

// signInsDataDir is the data directory that holds the renewal locks.
func signInsDataDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find home directory: %w", err)
	}
	return config.DataDir(home), nil
}

// codexEngines memoizes one engine per provider entry name.
//
// Sharing matters: the engine's mutex is what serializes a proactive
// background refresh against an inline chat-time refresh. Two engines for the
// same provider would hold two mutexes, so both could refresh at once and the
// loser's rotated refresh token would be overwritten. The provider backend and
// the refresh worker must therefore get the same instance.
var (
	codexEnginesMu sync.Mutex
	codexEngines   = map[string]*oauth.Engine{}
)

// CodexOAuthEngine returns the shared OAuth engine for a provider entry,
// creating it on first use. Both the provider backend and the refresh worker
// call this, so they share one mutex and one token store handle.
func CodexOAuthEngine(name string) (*oauth.Engine, error) {
	codexEnginesMu.Lock()
	defer codexEnginesMu.Unlock()
	if e, ok := codexEngines[name]; ok {
		return e, nil
	}
	e, err := NewCodexOAuthEngine(name)
	if err != nil {
		return nil, err
	}
	codexEngines[name] = e
	return e, nil
}

// NewCodexOAuthEngine builds the OAuth engine for one openai_codex provider
// entry, opening the store this machine keeps subscription sign-ins in. Callers
// that already hold a store — a test, or a resolver that owns a private cache —
// use NewCodexOAuthEngineWithStore instead.
func NewCodexOAuthEngine(name string) (*oauth.Engine, error) {
	store, err := codexSignInsOpen()
	if err != nil {
		return nil, fmt.Errorf("open subscription sign-in store: %w", err)
	}
	if store == nil {
		return nil, fmt.Errorf("OS keychain unavailable — OAuth tokens cannot be stored: %w", credentials.ErrKeyringUnavailable)
	}
	if _, err := store.Takes(); err != nil {
		return nil, fmt.Errorf("OS keychain unavailable — OAuth tokens cannot be stored: %w", err)
	}
	engine, err := NewCodexOAuthEngineWithStore(name, store)
	if err != nil {
		return nil, err
	}
	dir, err := codexSignInsDir()
	if err != nil {
		return nil, err
	}
	storageKey := engine.StorageKey
	engine.Renewing = func(ctx context.Context) (func(), error) {
		return oauthworker.HoldRenewal(ctx, dir, storageKey)
	}
	return engine, nil
}

// NewCodexOAuthEngineWithStore builds the OAuth engine for one
// openai_codex provider entry around an explicitly supplied token store.
// Tokens are stored one-per-provider-entry under marshal:provider:<name>, so
// two codex entries can hold two different ChatGPT logins.
//
// The engine is pinned: no RFC 8414 discovery, no dynamic client
// registration. Open is left nil — the interactive Authorize flow is driven
// from the UI layer, and startup only ever reads stored tokens. A nil store
// is rejected here rather than panicking on first token read.
func NewCodexOAuthEngineWithStore(name string, store credentials.Store) (*oauth.Engine, error) {
	if store == nil {
		return nil, fmt.Errorf("openai_codex: OAuth token store is required")
	}
	return &oauth.Engine{
		ServerURL:  codexIssuer,
		ClientName: "marshal",
		Store:      store,
		StorageKey: "marshal:provider:" + name,
		Scopes:     codexScopes,
		Flow: oauth.FlowConfig{
			Issuer:               codexIssuer,
			AuthorizeURL:         codexAuthorizeURL,
			TokenURL:             codexTokenURL,
			ClientID:             codexClientID,
			ExtraAuthorizeParams: codexExtraAuthorizeParams,
			RedirectPorts:        []int{codexRedirectPort, codexRedirectFallbackPort},
			RedirectPath:         "/auth/callback",
		},
	}, nil
}

// codexStaticModels returns the fallback model list for a codex provider.
// The template's list is authoritative; a provider configured without a
// template (hand-written config.toml) falls back to the same list so the
// picker is never empty.
func codexStaticModels(pc config.ProviderConfig) []string {
	if tpl, ok := Lookup(pc.Template); ok && len(tpl.Models) > 0 {
		return tpl.Models
	}
	if tpl, ok := Lookup("openai-codex"); ok {
		return tpl.Models
	}
	return nil
}
