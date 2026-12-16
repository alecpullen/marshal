package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// TestSaveUserConfigCreateProviderIsOneWrite pins the create-only provider
// write: the profile, the key and the headers land in one user-config write,
// and a second create of the same name is a conflict that leaves the first
// endpoint, key and headers intact.
func TestSaveUserConfigCreateProviderIsOneWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	pc := ProviderConfig{
		Type: "openai_compatible", BaseURL: "https://opencode.ai/zen/v1",
		APIKey: "sk-very-secret-value", ToolCalling: true,
		Headers: map[string]string{"X-Wait-For-Slot": "slot-secret-value"},
	}
	if err := SaveUserConfigCreateProvider(path, "opencode", pc); err != nil {
		t.Fatalf("create: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	for _, want := range []string{"opencode", "https://opencode.ai/zen/v1", "sk-very-secret-value", "X-Wait-For-Slot", "slot-secret-value"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("config file is missing %q:\n%s", want, raw)
		}
	}
	file, err := loadFile(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	got, ok := file.Providers["opencode"]
	if !ok || got.BaseURL != pc.BaseURL || got.APIKey != pc.APIKey ||
		!got.ToolCalling || got.Headers["X-Wait-For-Slot"] != "slot-secret-value" {
		t.Fatalf("provider = %+v", got)
	}

	other := ProviderConfig{
		Type: "openai_compatible", BaseURL: "https://other.example/v1",
		APIKey: "sk-other-value", Headers: map[string]string{"X-Wait-For-Slot": "other-slot"},
	}
	err = SaveUserConfigCreateProvider(path, "opencode", other)
	var exists *ProviderExistsError
	if !errors.As(err, &exists) || exists.Name != "opencode" {
		t.Fatalf("second create err = %v", err)
	}
	file, _ = loadFile(path)
	got = file.Providers["opencode"]
	if got.BaseURL != pc.BaseURL || got.APIKey != pc.APIKey ||
		got.Headers["X-Wait-For-Slot"] != "slot-secret-value" {
		t.Fatalf("the conflict changed the provider: %+v", got)
	}
}

// TestSaveUserConfigCreateProviderRejectsBadHeaders pins the write-side header
// rules: a rejected create leaves neither the profile nor the key on disk.
func TestSaveUserConfigCreateProviderRejectsBadHeaders(t *testing.T) {
	for _, tc := range []struct {
		name    string
		headers map[string]string
	}{
		{"invalid name", map[string]string{"Bad Name": "v"}},
		{"empty name", map[string]string{"": "v"}},
		{"newline value", map[string]string{"X-Ok": "a\nb"}},
		{"control value", map[string]string{"X-Ok": "a\x00b"}},
		{"duplicate ignoring case", map[string]string{"X-Ok": "a", "x-ok": "b"}},
		{"authorization", map[string]string{"Authorization": "Bearer x"}},
		{"proxy authorization", map[string]string{"Proxy-Authorization": "Bearer x"}},
		{"api key", map[string]string{"X-API-Key": "x"}},
		{"cookie", map[string]string{"Cookie": "x=y"}},
		{"connection", map[string]string{"Connection": "close"}},
		{"hop-by-hop", map[string]string{"Transfer-Encoding": "chunked"}},
		{"framing", map[string]string{"Content-Length": "5"}},
		{"host", map[string]string{"Host": "evil.example"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			pc := ProviderConfig{
				Type: "openai_compatible", BaseURL: "https://x.example/v1",
				APIKey: "sk-secret", Headers: tc.headers,
			}
			if err := SaveUserConfigCreateProvider(path, "opencode", pc); err == nil {
				t.Fatal("want an error")
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("a rejected create wrote the file: %v", err)
			}
		})
	}
}

// TestSaveUserConfigCreateProviderRejectsCredentialsInURL pins the URL rule:
// a base URL carrying userinfo is refused before anything is written.
func TestSaveUserConfigCreateProviderRejectsCredentialsInURL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	pc := ProviderConfig{Type: "openai_compatible", BaseURL: "https://user:secret@x.example/v1"}
	err := SaveUserConfigCreateProvider(path, "opencode", pc)
	if err == nil {
		t.Fatal("want an error")
	}
	if strings.Contains(err.Error(), "secret") {
		t.Fatalf("the refusal echoed the URL credentials: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a rejected create wrote the file: %v", err)
	}
}

// TestSaveUserConfigCreateProviderConcurrentSameName pins the authoritative
// check: of two simultaneous creates of one name exactly one wins, the other is
// a conflict, and the survivor holds one endpoint and one key with no mix.
func TestSaveUserConfigCreateProviderConcurrentSameName(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	bases := []string{"https://a.example/v1", "https://b.example/v1"}
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = SaveUserConfigCreateProvider(path, "opencode", ProviderConfig{
				Type: "openai_compatible", BaseURL: bases[i], APIKey: "sk-" + bases[i],
				Headers: map[string]string{"X-Owner": bases[i]},
			})
		}(i)
	}
	wg.Wait()
	var won, conflicted int
	for _, err := range errs {
		var exists *ProviderExistsError
		switch {
		case err == nil:
			won++
		case errors.As(err, &exists):
			conflicted++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if won != 1 || conflicted != 1 {
		t.Fatalf("won = %d conflict = %d, want one of each", won, conflicted)
	}
	file, err := loadFile(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	got := file.Providers["opencode"]
	if got.APIKey != "sk-"+got.BaseURL || got.Headers["X-Owner"] != got.BaseURL {
		t.Fatalf("the survivor mixed two creates: %+v", got)
	}
}

// TestSaveUserConfigProviderAPIKeyKeepsUnmodelledHeaders pins the older
// full-definition path: an entry that does not model headers keeps the stored
// map instead of dropping it, and a credential-only update leaves them alone.
func TestSaveUserConfigProviderAPIKeyKeepsUnmodelledHeaders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := SaveUserConfigCreateProvider(path, "opencode", ProviderConfig{
		Type: "openai_compatible", BaseURL: "https://opencode.ai/zen/v1",
		Headers: map[string]string{"X-Wait-For-Slot": "slot-secret-value"},
	}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := SaveUserConfigProviderAPIKey(path, "opencode", ProviderConfig{
		Type: "openai_compatible", BaseURL: "https://opencode.ai/zen/v1",
		APIKey: "sk-replacement",
	}); err != nil {
		t.Fatalf("full save: %v", err)
	}
	file, _ := loadFile(path)
	if file.Providers["opencode"].Headers["X-Wait-For-Slot"] != "slot-secret-value" {
		t.Fatalf("the stored header was dropped: %+v", file.Providers["opencode"])
	}
	if err := SaveUserConfigProviderAPIKey(path, "opencode", ProviderConfig{APIKey: "sk-second"}); err != nil {
		t.Fatalf("credential save: %v", err)
	}
	file, _ = loadFile(path)
	got := file.Providers["opencode"]
	if got.APIKey != "sk-second" || got.Headers["X-Wait-For-Slot"] != "slot-secret-value" {
		t.Fatalf("provider = %+v", got)
	}
}

// TestSaveUserConfigProvidersValidatesHeaders pins the existing writer's
// check: a section save refuses a disallowed header instead of persisting it.
func TestSaveUserConfigProvidersValidatesHeaders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	err := SaveUserConfigProviders(path, map[string]ProviderConfig{
		"opencode": {
			Type: "openai_compatible", BaseURL: "https://x.example/v1",
			Headers: map[string]string{"Authorization": "Bearer x"},
		},
	})
	if err == nil {
		t.Fatal("want an error")
	}
}
