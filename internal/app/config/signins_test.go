package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"marshal/internal/trust"
)

// An unset place is auto, both in the built-in defaults and in a loaded config.
func TestSignInsDefaultsToAuto(t *testing.T) {
	if got := Default().Credentials.SignIns; got != SignInsAuto {
		t.Fatalf("Default().Credentials.SignIns = %q, want %q", got, SignInsAuto)
	}
	home, work := t.TempDir(), t.TempDir()
	writeFile(t, UserConfigPath(home), "")
	l, err := LoadLayers(LoadOptions{HomeDir: home, WorkingDir: work})
	if err != nil {
		t.Fatal(err)
	}
	if got := l.Merged.Credentials.SignIns; got != SignInsAuto {
		t.Fatalf("sign_ins = %q, want %q", got, SignInsAuto)
	}
}

// A place Marshal does not know is a config error, not a quiet fallback.
func TestSignInsRefusesAnUnknownPlace(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	writeFile(t, UserConfigPath(home), "[credentials]\nsign_ins = \"vault\"\n")

	_, err := LoadLayers(LoadOptions{HomeDir: home, WorkingDir: work})
	if err == nil {
		t.Fatal(`sign_ins = "vault" was accepted`)
	}
	if want := `[credentials] sign_ins = "vault": use "auto", "keychain" or "file"`; err.Error() != want {
		t.Fatalf("error = %q, want %q", err.Error(), want)
	}
}

// A project file cannot choose where a sign-in is kept: its section is ignored
// and reported, and left on disk.
func TestAProjectCannotChooseSignIns(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	writeFile(t, UserConfigPath(home), "")
	projectPath := filepath.Join(work, ".marshal", "config.toml")
	writeFile(t, projectPath, "[credentials]\nsign_ins = \"file\"\n")

	l, err := LoadLayers(LoadOptions{
		HomeDir: home, WorkingDir: work,
		TrustResolver: staticTrustResolver{decision: trust.DecisionTrustPermanent},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := l.Merged.Credentials.SignIns; got != SignInsAuto {
		t.Fatalf("sign_ins = %q, want %q", got, SignInsAuto)
	}
	if !l.ProjectCredentialsIgnored {
		t.Fatal("ProjectCredentialsIgnored = false")
	}
	data, err := os.ReadFile(projectPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "sign_ins") {
		t.Fatalf("the ignored section was erased from the project file:\n%s", data)
	}
}

// The choice round-trips through the user config.
func TestSignInsSurvivesASave(t *testing.T) {
	home := t.TempDir()
	path := UserConfigPath(home)
	writeFile(t, path, "")

	cfg := Default()
	cfg.Credentials.SignIns = SignInsFile
	if err := SaveUserConfigSection(path, cfg); err != nil {
		t.Fatal(err)
	}
	l, err := LoadLayers(LoadOptions{HomeDir: home, WorkingDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if got := l.Merged.Credentials.SignIns; got != SignInsFile {
		t.Fatalf("sign_ins after the round trip = %q, want file", got)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "agent_keys") {
		t.Fatalf("a default agent_keys was written:\n%s", data)
	}
}

// Saving one key of [credentials] writes only that key, never the other at its
// default.
func TestSavingAgentKeysDoesNotWriteSignIns(t *testing.T) {
	home := t.TempDir()
	path := UserConfigPath(home)
	writeFile(t, path, "")

	cfg := Default()
	cfg.Credentials.AgentKeys = AgentKeysFile
	if err := SaveUserConfigSection(path, cfg); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "agent_keys") {
		t.Fatalf("agent_keys was not written:\n%s", data)
	}
	if strings.Contains(string(data), "sign_ins") {
		t.Fatalf("a default sign_ins was written:\n%s", data)
	}
}
