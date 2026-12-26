package extagent

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"

	"marshal/internal/app/config"
	"marshal/internal/credentials"
	"marshal/internal/credentials/keyfile"
	"marshal/internal/redact"
)

// ErrSecret is the engine's answer when a variable an agent needs is missing.
// Everything that refuses a secret wraps it, so a caller can tell a missing
// key from every other refusal with errors.Is.
var ErrSecret = errors.New("external agent: a secret is missing")

// secretKey is the key a value is kept under: one agent's one variable, so
// nothing else can read it and no agent can read another's. It lives in the
// "marshal" keychain service, the one provider keys and MCP sign-ins use.
func secretKey(agent, name string) string {
	return "marshal:agent:" + agent + ":" + name
}

// Secrets keeps agents' variables in the OS keychain.
type Secrets struct {
	// open answers the store: the keychain's, or the file's when the user
	// chose one. It is called once, on the first value that is needed.
	open func() (credentials.Store, error)

	mu    sync.Mutex
	store credentials.Store
}

// NewSecrets returns the secrets kept for the agents of one machine. open is
// the keychain's, or the file's when the user chose it; it is called at most
// once, and a failure is not remembered, so a keychain that is unlocked later
// is found by the next attempt.
func NewSecrets(open func() (credentials.Store, error)) *Secrets {
	return &Secrets{open: open}
}

// store answers the store, opening it on first use.
func (s *Secrets) openStore() (credentials.Store, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.store != nil {
		return s.store, nil
	}
	if s.open == nil {
		return nil, errors.New("no store")
	}
	store, err := s.open()
	if err != nil {
		return nil, err
	}
	if store == nil {
		return nil, errors.New("no store")
	}
	s.store = store
	return store, nil
}

// noKeychain is the refusal a store that cannot be opened answers with: it
// names the way out for this variable, because there is one and the user has
// to choose it.
func noKeychain(name string) error {
	return &refusal{
		message: fmt.Sprintf("This machine has no keychain Marshal can use. Set %s in your environment and pass it, "+
			`or keep agents' keys in a file: agent_keys = "file" under [credentials].`, name),
		cause: ErrSecret,
	}
}

// unreadableSecret is the refusal a value that is not there answers with. It
// does not say the key was never set: a refused read looks exactly like a
// missing item, so the sentence names both.
func unreadableSecret(name string) error {
	return &refusal{
		message: fmt.Sprintf("%s could not be read: it is not set, or the keychain refused. "+
			"Set it again in Settings › External agents.", name),
		cause: ErrSecret,
	}
}

// Values are NAME=value for each of names, in the order they were named. A
// missing one is an error naming it. Every value is registered for redaction
// before it is returned, so a program that echoes one into its output cannot
// put it in the transcript.
func (s *Secrets) Values(agent string, names []string) ([]string, error) {
	if len(names) == 0 {
		return nil, nil
	}
	store, err := s.openStore()
	if err != nil {
		return nil, noKeychain(names[0])
	}
	values := make([]string, 0, len(names))
	for _, name := range names {
		value, err := store.Get(secretKey(agent, name))
		if err != nil {
			if errors.Is(err, credentials.ErrNotFound) {
				return nil, unreadableSecret(name)
			}
			return nil, &refusal{
				message: fmt.Sprintf("%s could not be read: %v", name, err),
				cause:   ErrSecret,
			}
		}
		redact.RegisterSecret(string(value))
		values = append(values, name+"="+string(value))
	}
	return values, nil
}

// Set stores one agent's one variable.
func (s *Secrets) Set(agent, name, value string) error {
	store, err := s.openStore()
	if err != nil {
		return noKeychain(name)
	}
	if err := store.Set(secretKey(agent, name), []byte(value)); err != nil {
		return &refusal{
			message: fmt.Sprintf("%s could not be saved: %v", name, err),
			cause:   ErrSecret,
		}
	}
	return nil
}

// Delete removes one agent's one variable. Removing a value that is not there
// is not an error.
func (s *Secrets) Delete(agent, name string) error {
	store, err := s.openStore()
	if err != nil {
		return noKeychain(name)
	}
	if err := store.Delete(secretKey(agent, name)); err != nil {
		return &refusal{
			message: fmt.Sprintf("%s could not be removed: %v", name, err),
			cause:   ErrSecret,
		}
	}
	return nil
}

// TakesSecrets reports whether Marshal may hold a secret for cfg: never for
// an agent that signs in with the user's own program. The catalog decides,
// not the entry's name, so a custom entry that runs the same adapter is the
// same agent.
func TakesSecrets(cfg config.ExternalAgentConfig) bool {
	command := filepath.Base(cfg.Command)
	for _, known := range Catalog() {
		if !known.OwnSignIn {
			continue
		}
		if command == known.Command {
			return false
		}
		if known.ProgramEnv != "" && cfg.ProgramEnv == known.ProgramEnv {
			return false
		}
	}
	return true
}

// FileStore is a credentials.Store in one file: 0600, in a directory that is
// 0700. It lives in internal/credentials/keyfile; this alias keeps the
// external-agent store's name for a file the user chose.
func FileStore(path string) credentials.Store {
	return keyfile.New(path)
}
