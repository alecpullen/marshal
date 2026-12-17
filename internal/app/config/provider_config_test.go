package config

import (
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

func TestProviderConfigDecodesKeepAliveAndThinkingBudget(t *testing.T) {
	var cfg struct {
		Providers map[string]ProviderConfig `toml:"providers"`
	}
	doc := `
[providers.local]
type = "ollama"
base_url = "http://localhost:11434"
keep_alive = "2h"

[providers.claude]
type = "anthropic"
base_url = "https://api.anthropic.com"
api_key_env = "ANTHROPIC_API_KEY"
thinking_budget = 4096
reasoning_summary = true
`
	if err := toml.Unmarshal([]byte(doc), &cfg); err != nil {
		t.Fatalf("toml.Unmarshal: %v", err)
	}
	if got := cfg.Providers["local"].KeepAlive; got != "2h" {
		t.Fatalf("KeepAlive = %q, want %q", got, "2h")
	}
	if got := cfg.Providers["claude"].ThinkingBudget; got != 4096 {
		t.Fatalf("ThinkingBudget = %d, want 4096", got)
	}
	if got := cfg.Providers["claude"].ReasoningSummary; !got {
		t.Fatalf("ReasoningSummary = %v, want true", got)
	}
	if got := cfg.Providers["local"].ThinkingBudget; got != 0 {
		t.Fatalf("unset ThinkingBudget = %d, want 0", got)
	}
}

func TestProviderConfigTemplateRoundTrip(t *testing.T) {
	var cfg struct {
		Providers map[string]ProviderConfig `toml:"providers"`
	}
	doc := `
[providers.work]
type = "openai_compatible"
base_url = "https://api.openai.com/v1"
template = "openai"
`
	if err := toml.Unmarshal([]byte(doc), &cfg); err != nil {
		t.Fatalf("toml.Unmarshal: %v", err)
	}
	if got := cfg.Providers["work"].Template; got != "openai" {
		t.Fatalf("Template = %q, want openai", got)
	}
	out, err := toml.Marshal(&cfg)
	if err != nil {
		t.Fatalf("toml.Marshal: %v", err)
	}
	if strings.Contains(string(out), `template = ""`) {
		t.Fatalf("empty template should be omitted, got:\n%s", out)
	}
}

func TestProviderConfigDecodesVendorHeaders(t *testing.T) {
	var cfg struct {
		Providers map[string]ProviderConfig `toml:"providers"`
	}
	doc := `
[providers.openscale]
type = "openai_compatible"
base_url = "https://api.openscale.so/v1"
api_key_env = "OPENSCALE_API_KEY"

[providers.openscale.headers]
"X-Wait-For-Slot" = "false"
`
	if err := toml.Unmarshal([]byte(doc), &cfg); err != nil {
		t.Fatalf("toml.Unmarshal: %v", err)
	}
	got := cfg.Providers["openscale"].Headers["X-Wait-For-Slot"]
	if got != "false" {
		t.Fatalf("Headers[X-Wait-For-Slot] = %q, want %q", got, "false")
	}
	out, err := toml.Marshal(&cfg)
	if err != nil {
		t.Fatalf("toml.Marshal: %v", err)
	}
	if !strings.Contains(string(out), `X-Wait-For-Slot`) {
		t.Fatalf("headers not persisted:\n%s", out)
	}
}

// The vendor header override is operator configuration for optional vendor
// behavior: a malformed name, a value carrying a CR/LF (header injection),
// or a credential header is refused before it reaches the adapter.
func TestValidateProviderHeaders(t *testing.T) {
	if err := validateProviderHeaders(map[string]string{
		"X-Wait-For-Slot": "false",
	}); err != nil {
		t.Fatalf("valid headers refused: %v", err)
	}
	bad := map[string]map[string]string{
		"spaces in name": {"X Wait For Slot": "false"},
		"empty name":     {"": "false"},
		"colon in name":  {"X-Wait:For": "false"},
		"CRLF in value":  {"X-Wait-For-Slot": "false\r\nX-Other: 1"},
		"NUL in value":   {"X-Wait-For-Slot": "false\x00"},
		"Authorization":  {"Authorization": "Bearer sk-secret"},
		"authorization":  {"authorization": "Bearer sk-secret"},
		"Host":           {"Host": "evil.example"},
		"Content-Length": {"Content-Length": "0"},
	}
	for name, headers := range bad {
		if err := validateProviderHeaders(headers); err == nil {
			t.Fatalf("%s: want an error, got nil", name)
		}
	}
}

func TestSaveUserConfigProvidersRoundTripsVendorHeaders(t *testing.T) {
	dir := t.TempDir()
	path := UserConfigPath(dir)
	providers := map[string]ProviderConfig{
		"openscale": {
			Type:    "openai_compatible",
			BaseURL: "https://api.openscale.so/v1",
			Headers: map[string]string{"X-Wait-For-Slot": "false"},
		},
	}
	if err := SaveUserConfigProviders(path, providers); err != nil {
		t.Fatalf("SaveUserConfigProviders: %v", err)
	}
	cfg, err := Load(LoadOptions{HomeDir: dir, WorkingDir: dir})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := cfg.Providers["openscale"].Headers["X-Wait-For-Slot"]; got != "false" {
		t.Fatalf("reloaded Headers[X-Wait-For-Slot] = %q, want false", got)
	}
}

func TestSaveUserConfigProvidersRefusesCredentialHeader(t *testing.T) {
	dir := t.TempDir()
	path := UserConfigPath(dir)
	providers := map[string]ProviderConfig{
		"openscale": {
			Type:    "openai_compatible",
			BaseURL: "https://api.openscale.so/v1",
			Headers: map[string]string{"Authorization": "Bearer sk-secret"},
		},
	}
	if err := SaveUserConfigProviders(path, providers); err == nil {
		t.Fatal("want an error for a credential header, got nil")
	}
}
