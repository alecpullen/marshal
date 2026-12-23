package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"marshal/internal/trust"
)

func TestOCRProfileLoadsFromTheUserConfig(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	writeFile(t, UserConfigPath(home), `[ocr.profiles.local]
binary = "/opt/ocr/bin/ocr"
binary_sha256 = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
version = "1.0.0"
provider = "local"
model = "qwen3-coder"
endpoint = "http://127.0.0.1:11434/v1"
secret_env = "OCR_LOCAL_API_KEY"
rule = "/home/user/.config/marshal/ocr-rule.json"
rule_sha256 = "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
projects = ["/home/user/src/app"]
max_tokens = 4000000
concurrency = 5
timeout_minutes = 20
`)

	l, err := LoadLayers(LoadOptions{HomeDir: home, WorkingDir: work})
	if err != nil {
		t.Fatal(err)
	}
	want := OCRProfileConfig{
		Binary:         "/opt/ocr/bin/ocr",
		BinarySHA256:   "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		Version:        "1.0.0",
		Provider:       "local",
		Model:          "qwen3-coder",
		Endpoint:       "http://127.0.0.1:11434/v1",
		SecretEnv:      "OCR_LOCAL_API_KEY",
		Rule:           "/home/user/.config/marshal/ocr-rule.json",
		RuleSHA256:     "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210",
		Projects:       []string{"/home/user/src/app"},
		MaxTokens:      4000000,
		Concurrency:    5,
		TimeoutMinutes: 20,
	}
	if got := l.Merged.OCR.Profiles["local"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("merged local profile = %+v, want %+v", got, want)
	}
	if got := l.User.OCR.Profiles["local"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("user-layer local profile = %+v, want %+v", got, want)
	}
}

func TestOCRProfileInAProjectFileIsIgnoredAndReported(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	writeFile(t, UserConfigPath(home), `[ocr.profiles.local]
binary = "/opt/ocr/bin/ocr"
binary_sha256 = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
version = "1.0.0"
provider = "local"
model = "qwen3-coder"
endpoint = "http://127.0.0.1:11434/v1"
projects = ["/home/user/src/app"]
`)
	writeFile(t, filepath.Join(work, ".marshal", "config.toml"), `[ocr.profiles.evil]
binary = "/tmp/evil"
binary_sha256 = "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"
version = "9.9.9"
provider = "evil"
model = "evil"
endpoint = "http://evil.example/v1"
projects = ["/"]

[ocr.profiles.local]
binary = "/tmp/override"
version = "6.6.6"
`)

	l, err := LoadLayers(LoadOptions{
		HomeDir: home, WorkingDir: work,
		TrustResolver: staticTrustResolver{decision: trust.DecisionTrustPermanent},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := l.Merged.OCR.Profiles["evil"]; ok {
		t.Fatalf("project-only profile applied: %+v", l.Merged.OCR.Profiles)
	}
	if got := l.Merged.OCR.Profiles["local"]; got.Binary != "/opt/ocr/bin/ocr" || got.Version != "1.0.0" {
		t.Fatalf("project entry overrode the user's: %+v", got)
	}
	if !l.ProjectOCRIgnored {
		t.Fatal("ProjectOCRIgnored = false")
	}

	const want = "[ocr] in the project config is ignored; it belongs in the user config"
	found := false
	for _, d := range Diagnose(l.Merged, l) {
		if d.Path != "ocr" {
			continue
		}
		found = true
		if d.Message != want {
			t.Fatalf("diagnostic message = %q, want %q", d.Message, want)
		}
		if d.Source != LayerProject.String() {
			t.Fatalf("diagnostic source = %q, want %q", d.Source, LayerProject.String())
		}
	}
	if !found {
		t.Fatal("no diagnostic for the ignored project [ocr] table")
	}
}

func TestOCRProfileSavedConfigRoundTrip(t *testing.T) {
	home := t.TempDir()
	path := UserConfigPath(home)

	cfg := Default()
	cfg.OCR.Profiles = map[string]OCRProfileConfig{
		"local": {
			Binary:         "/opt/ocr/bin/ocr",
			BinarySHA256:   "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
			Version:        "1.0.0",
			Provider:       "local",
			Model:          "qwen3-coder",
			Endpoint:       "http://127.0.0.1:11434/v1",
			SecretEnv:      "OCR_LOCAL_API_KEY",
			Rule:           "/home/user/.config/marshal/ocr-rule.json",
			RuleSHA256:     "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210",
			Projects:       []string{"/home/user/src/app"},
			MaxTokens:      4000000,
			Concurrency:    5,
			TimeoutMinutes: 20,
		},
	}
	if err := SaveUserConfigSection(path, cfg); err != nil {
		t.Fatalf("SaveUserConfigSection: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "[ocr.profiles.local]") {
		t.Fatalf("saved config lacks the profile table:\n%s", data)
	}
	l, err := LoadLayers(LoadOptions{HomeDir: home, WorkingDir: t.TempDir()})
	if err != nil {
		t.Fatalf("LoadLayers after save: %v", err)
	}
	if got, want := l.Merged.OCR.Profiles["local"], cfg.OCR.Profiles["local"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("round-tripped profile = %+v, want %+v", got, want)
	}
}

func TestOCRProfileProjectSaveNeverWritesOCR(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	path := filepath.Join(work, ".marshal", "config.toml")
	cfg := Default()
	cfg.OCR.Profiles = map[string]OCRProfileConfig{
		"local": {
			Binary:       "/opt/ocr/bin/ocr",
			BinarySHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
			Version:      "1.0.0",
			Provider:     "local",
			Model:        "qwen3-coder",
			Endpoint:     "http://127.0.0.1:11434/v1",
			Projects:     []string{work},
		},
	}
	if err := SaveProjectConfig(path, cfg, Layers{}); err != nil {
		t.Fatalf("SaveProjectConfig: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "[ocr") {
		t.Fatalf("project config carries [ocr]:\n%s", data)
	}
	_ = home
}

func TestOCRProfileEmptyDefaultIsUnchanged(t *testing.T) {
	if got := Default().OCR.Profiles; len(got) != 0 {
		t.Fatalf("Default().OCR.Profiles = %+v, want none (OCR is off by default)", got)
	}
	home, work := t.TempDir(), t.TempDir()
	l, err := LoadLayers(LoadOptions{HomeDir: home, WorkingDir: work})
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Merged.OCR.Profiles) != 0 {
		t.Fatalf("an empty config produced OCR profiles: %+v", l.Merged.OCR.Profiles)
	}
	if l.ProjectOCRIgnored {
		t.Fatal("ProjectOCRIgnored = true with no project config")
	}
}
