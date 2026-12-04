package extagent_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"marshal/internal/acpclient/rpc"
	"marshal/internal/app/config"
	"marshal/internal/credentials"
	"marshal/internal/extagent"
	"marshal/internal/extagent/extagenttest"
	"marshal/internal/redact"
)

// secretValue is one agent's key, long enough to be registered for redaction
// (redact ignores values shorter than eight bytes).
const secretValue = "gemini-secret-value-42"

// secretErr is a store whose Get fails with something other than "not found",
// as a locked keychain does.
type secretErr struct{}

func (secretErr) Get(string) ([]byte, error) { return nil, errors.New("the keychain is locked") }
func (secretErr) Set(string, []byte) error   { return nil }
func (secretErr) Delete(string) error        { return nil }

// memSecrets is a Secrets over an in-memory store, for the tests that need a
// keychain without one.
func memSecrets(t *testing.T) (*extagent.Secrets, *credentials.MemStore) {
	t.Helper()
	store := credentials.NewMemStore()
	return extagent.NewSecrets(func() (credentials.Store, error) { return store, nil }), store
}

// envValue is the value of one variable in a spec's environment.
func envValue(spec extagent.Spec, name string) (string, bool) {
	for _, entry := range spec.Env {
		if key, value, ok := strings.Cut(entry, "="); ok && key == name {
			return value, true
		}
	}
	return "", false
}

// valueIn reports whether a spec carries a value in its arguments. A value
// that only reaches the environment is the point, so it is not counted.
func valueIn(spec extagent.Spec, value string) bool {
	return strings.Contains(strings.Join(spec.Args, " "), value)
}

// TestASecretReachesTheProcess: a variable the config keeps in the key store
// is in the agent's environment, under its own name.
func TestASecretReachesTheProcess(t *testing.T) {
	f := newFixture(t)
	f.setCfg(func(c *config.ExternalAgentConfig) { c.Secrets = []string{"GEMINI_API_KEY"} })
	secrets, store := memSecrets(t)
	if err := store.Set("marshal:agent:claude-code:GEMINI_API_KEY", []byte(secretValue)); err != nil {
		t.Fatalf("seed the store: %v", err)
	}
	f.setSecrets(func(names []string) ([]string, error) { return secrets.Values("claude-code", names) })

	if err := f.run("go"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	specs := f.dialedSpecs()
	if len(specs) != 1 {
		t.Fatalf("%d processes were started, want one", len(specs))
	}
	got, ok := envValue(specs[0], "GEMINI_API_KEY")
	if !ok {
		t.Fatalf("the process's environment has no GEMINI_API_KEY: %v", specs[0].Env)
	}
	if got != secretValue {
		t.Fatalf("GEMINI_API_KEY = %q, want the stored value", got)
	}
}

// TestASecretIsNotInTheArguments: a value reaches the environment and nothing
// else — not the command's arguments, and not the agent.
func TestASecretIsNotInTheArguments(t *testing.T) {
	f := newFixture(t)
	f.setCfg(func(c *config.ExternalAgentConfig) {
		c.Args = []string{"--acp"}
		c.Secrets = []string{"GEMINI_API_KEY"}
	})
	secrets, store := memSecrets(t)
	if err := store.Set("marshal:agent:claude-code:GEMINI_API_KEY", []byte(secretValue)); err != nil {
		t.Fatalf("seed the store: %v", err)
	}
	f.setSecrets(func(names []string) ([]string, error) { return secrets.Values("claude-code", names) })

	if err := f.run("go"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	specs := f.dialedSpecs()
	if len(specs) != 1 {
		t.Fatalf("%d processes were started, want one", len(specs))
	}
	if valueIn(specs[0], secretValue) {
		t.Fatalf("the value is in the command's arguments: %v", specs[0].Args)
	}
	for _, prompt := range prompts(t, f.agent) {
		if strings.Contains(prompt, secretValue) {
			t.Fatalf("the value reached the agent in a prompt: %q", prompt)
		}
	}
	if _, ok := envValue(specs[0], "GEMINI_API_KEY"); !ok {
		t.Fatalf("premise broken: the value never reached the environment: %v", specs[0].Env)
	}
}

// TestASecretIsRedacted: a value that was read is masked from every later
// string, so an agent that echoes it cannot put it in the transcript.
func TestASecretIsRedacted(t *testing.T) {
	secrets, store := memSecrets(t)
	if err := store.Set("marshal:agent:gemini:GEMINI_API_KEY", []byte(secretValue)); err != nil {
		t.Fatalf("seed the store: %v", err)
	}
	values, err := secrets.Values("gemini", []string{"GEMINI_API_KEY"})
	if err != nil {
		t.Fatalf("Values: %v", err)
	}
	if len(values) != 1 {
		t.Fatalf("Values = %v, want one entry", values)
	}
	if got := redact.Secrets("API_KEY=" + secretValue); strings.Contains(got, secretValue) {
		t.Fatalf("redact.Secrets(%q) = %q, want the value masked", secretValue, got)
	}
}

// TestAMissingSecretIsRefusedBeforeDial: an agent whose key is not there is
// refused in the user's words, and its program is never started.
func TestAMissingSecretIsRefusedBeforeDial(t *testing.T) {
	f := newFixture(t)
	f.setCfg(func(c *config.ExternalAgentConfig) { c.Secrets = []string{"GEMINI_API_KEY"} })
	secrets, _ := memSecrets(t)
	f.setSecrets(func(names []string) ([]string, error) { return secrets.Values("claude-code", names) })

	err := f.run("go")
	if !errors.Is(err, extagent.ErrSecret) {
		t.Fatalf("Run = %v, want ErrSecret", err)
	}
	if !strings.Contains(err.Error(), "GEMINI_API_KEY") {
		t.Errorf("Run = %q, want the variable named", err)
	}
	if got := f.dialCount(); got != 0 {
		t.Errorf("%d processes were started before the refusal, want none", got)
	}
}

// TestNoKeychainNamesTheWayOut: a machine with no keychain says so, names the
// variable, and gives the user the file as the way out.
func TestNoKeychainNamesTheWayOut(t *testing.T) {
	secrets := extagent.NewSecrets(func() (credentials.Store, error) {
		return nil, credentials.ErrKeyringUnavailable
	})

	_, err := secrets.Values("gemini", []string{"GEMINI_API_KEY"})
	if !errors.Is(err, extagent.ErrSecret) {
		t.Fatalf("Values = %v, want ErrSecret", err)
	}
	for _, want := range []string{
		"This machine has no keychain Marshal can use.",
		"GEMINI_API_KEY",
		`agent_keys = "file"`,
		"[credentials]",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Values = %q, want it to mention %q", err, want)
		}
	}
}

// TestClaudeTakesNoSecret: Claude signs in with the user's own program, so
// Marshal holds nothing for it and refuses an entry that asks it to.
func TestClaudeTakesNoSecret(t *testing.T) {
	if extagent.TakesSecrets(config.ExternalAgentConfig{Command: "claude-agent-acp"}) {
		t.Fatal("TakesSecrets(claude-agent-acp) = true, want false")
	}

	f := newFixture(t)
	f.setCfg(func(c *config.ExternalAgentConfig) {
		c.Label = "Claude Agent"
		c.Command = "claude-agent-acp"
		c.Secrets = []string{"ANTHROPIC_API_KEY"}
	})
	err := f.run("go")
	if !errors.Is(err, extagent.ErrSecret) {
		t.Fatalf("Run = %v, want ErrSecret", err)
	}
	if want := "Claude Agent signs in with its own program, and takes no secret from Marshal."; err.Error() != want {
		t.Fatalf("Run = %q, want %q", err.Error(), want)
	}
	if got := f.dialCount(); got != 0 {
		t.Errorf("%d processes were started, want none", got)
	}
}

// TestACustomEntryForClaudeTakesNoSecret: an entry of the user's own that runs
// the same adapter is the same agent, however it is named.
func TestACustomEntryForClaudeTakesNoSecret(t *testing.T) {
	cases := []config.ExternalAgentConfig{
		{Command: "/usr/local/bin/claude-agent-acp"},
		{Command: "mine", Program: "claude", ProgramEnv: "CLAUDE_CODE_EXECUTABLE"},
	}
	for _, cfg := range cases {
		if extagent.TakesSecrets(cfg) {
			t.Fatalf("TakesSecrets(%+v) = true, want false", cfg)
		}
	}
	// An agent that is not Claude's adapter still takes one.
	if !extagent.TakesSecrets(config.ExternalAgentConfig{Command: "gemini"}) {
		t.Fatal("TakesSecrets(gemini) = false, want true")
	}
}

// TestAKeyFileIsPrivate: the file is 0600 in a directory that is 0700, and a
// value written into it reads back.
func TestAKeyFileIsPrivate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "marshal")
	path := filepath.Join(dir, "agent-keys.json")
	store := extagent.FileStore(path)

	if err := store.Set("marshal:agent:gemini:GEMINI_API_KEY", []byte(secretValue)); err != nil {
		t.Fatalf("Set: %v", err)
	}
	value, err := store.Get("marshal:agent:gemini:GEMINI_API_KEY")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if string(value) != secretValue {
		t.Fatalf("Get = %q, want the stored value", value)
	}

	fileInfo, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat the key file: %v", err)
	}
	if got := fileInfo.Mode().Perm(); got != 0o600 {
		t.Fatalf("key file mode = %o, want 600", got)
	}
	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat the key directory: %v", err)
	}
	if got := dirInfo.Mode().Perm(); got != 0o700 {
		t.Fatalf("key directory mode = %o, want 700", got)
	}
}

// TestAKeyFileOthersCanReadIsRefused: a file other users can read is refused,
// not repaired — the key was exposed and that is the user's to know.
func TestAKeyFileOthersCanReadIsRefused(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "marshal")
	path := filepath.Join(dir, "agent-keys.json")
	store := extagent.FileStore(path)
	if err := store.Set("marshal:agent:gemini:GEMINI_API_KEY", []byte(secretValue)); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatalf("chmod the key file: %v", err)
	}

	_, err := store.Get("marshal:agent:gemini:GEMINI_API_KEY")
	if err == nil {
		t.Fatal("Get on a readable-by-others file returned no error")
	}
	if want := path + " can be read by other users."; err.Error() != want {
		t.Fatalf("Get = %q, want %q", err.Error(), want)
	}
	if err := store.Set("marshal:agent:gemini:GEMINI_API_KEY", []byte("another")); err == nil {
		t.Fatal("Set on a readable-by-others file returned no error")
	}
	if info, statErr := os.Stat(path); statErr != nil {
		t.Fatalf("stat: %v", statErr)
	} else if got := info.Mode().Perm(); got != 0o644 {
		t.Fatalf("the refused file was repaired to %o, want it left as it was", got)
	}
}

// TestNothingFallsBackToTheFile: when the keychain cannot be opened Marshal
// says so. It never reaches for the file by itself, even when one is there.
func TestNothingFallsBackToTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "marshal", "agent-keys.json")
	if err := extagent.FileStore(path).Set("marshal:agent:gemini:GEMINI_API_KEY", []byte(secretValue)); err != nil {
		t.Fatalf("seed the key file: %v", err)
	}

	secrets := extagent.NewSecrets(func() (credentials.Store, error) {
		return nil, credentials.ErrKeyringUnavailable
	})
	values, err := secrets.Values("gemini", []string{"GEMINI_API_KEY"})
	if err == nil {
		t.Fatalf("Values = %v, want the keychain's refusal", values)
	}
	if !errors.Is(err, extagent.ErrSecret) {
		t.Fatalf("Values = %v, want ErrSecret", err)
	}
	if !strings.Contains(err.Error(), "no keychain") {
		t.Fatalf("Values = %q, want the no-keychain sentence", err)
	}
}

// TestAnUnreadableKeyIsNotCalledUnset: a store that fails for its own reason
// is reported in its own words, not as a key that was never set.
func TestAnUnreadableKeyIsNotCalledUnset(t *testing.T) {
	secrets := extagent.NewSecrets(func() (credentials.Store, error) { return secretErr{}, nil })

	_, err := secrets.Values("gemini", []string{"GEMINI_API_KEY"})
	if !errors.Is(err, extagent.ErrSecret) {
		t.Fatalf("Values = %v, want ErrSecret", err)
	}
	if !strings.Contains(err.Error(), "the keychain is locked") {
		t.Errorf("Values = %q, want the store's own error", err)
	}
	if strings.Contains(err.Error(), "it is not set") {
		t.Errorf("Values = %q, want it not to claim the key was never set", err)
	}
}

// TestSignInRestartsTheProcess: a turn the agent answers with "sign in" drops
// the connection, so the next turn starts a process and reads the new key or
// sign-in.
func TestSignInRestartsTheProcess(t *testing.T) {
	f := newFixture(t)
	f.setCfg(func(c *config.ExternalAgentConfig) { c.Secrets = []string{"GEMINI_API_KEY"} })
	secrets, store := memSecrets(t)
	if err := store.Set("marshal:agent:claude-code:GEMINI_API_KEY", []byte(secretValue)); err != nil {
		t.Fatalf("seed the store: %v", err)
	}
	f.setSecrets(func(names []string) ([]string, error) { return secrets.Values("claude-code", names) })
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		return "", rpc.Errorf(-32000, "Sign in to this agent first.")
	}

	if err := f.run("first"); !errors.Is(err, extagent.ErrSignIn) {
		t.Fatalf("Run = %v, want ErrSignIn", err)
	}
	if got := f.dialCount(); got != 1 {
		t.Fatalf("dial count = %d, want one", got)
	}
	if err := f.run("second"); !errors.Is(err, extagent.ErrSignIn) {
		t.Fatalf("second Run = %v, want ErrSignIn", err)
	}
	if got := f.dialCount(); got != 2 {
		t.Fatalf("dial count = %d, want the next turn to start a process", got)
	}
}

// TestAQuietTurnDoesNotOpenTheKeychain: the values are read when a process is
// started, and not again for a turn that reuses one.
func TestAQuietTurnDoesNotOpenTheKeychain(t *testing.T) {
	f := newFixture(t)
	f.setCfg(func(c *config.ExternalAgentConfig) { c.Secrets = []string{"GEMINI_API_KEY"} })
	secrets, store := memSecrets(t)
	if err := store.Set("marshal:agent:claude-code:GEMINI_API_KEY", []byte(secretValue)); err != nil {
		t.Fatalf("seed the store: %v", err)
	}
	f.setSecrets(func(names []string) ([]string, error) { return secrets.Values("claude-code", names) })

	if err := f.run("first"); err != nil {
		t.Fatalf("first turn: %v", err)
	}
	if err := f.run("second"); err != nil {
		t.Fatalf("second turn: %v", err)
	}
	if got := f.dialCount(); got != 1 {
		t.Fatalf("dial count = %d, want the process reused", got)
	}
	if got := f.secretReads(); got != 1 {
		t.Fatalf("the key store was read %d times, want once per process start", got)
	}
}

// TestASecretEntryIsRefusedWhenTheStoreCannotAnswer: nil secrets with a
// configured one leaves the process without it rather than silently starting
// with nothing.
func TestASecretEntryIsRefusedWhenTheStoreCannotAnswer(t *testing.T) {
	f := newFixture(t)
	f.setCfg(func(c *config.ExternalAgentConfig) { c.Secrets = []string{"GEMINI_API_KEY"} })
	f.setSecrets(func(names []string) ([]string, error) {
		return nil, extagent.ErrSecret
	})

	if err := f.run("go"); !errors.Is(err, extagent.ErrSecret) {
		t.Fatalf("Run = %v, want ErrSecret", err)
	}
	if got := f.dialCount(); got != 0 {
		t.Errorf("%d processes were started, want none", got)
	}
}
