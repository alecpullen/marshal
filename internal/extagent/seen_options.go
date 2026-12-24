package extagent

import (
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"marshal/internal/acpwire"
	"marshal/internal/app/config"
)

// seenOptionsMu serialises every SeenOptions read-modify-write within the
// process, so two writers never race each other's file.
var seenOptionsMu sync.Mutex

// SeenOptions remembers the options each configured agent last offered, so a
// conversation can be started with a choice before the agent has run (O6).
// The records live in <data dir>/agent-options.json; they hold no secret and
// no account detail.
type SeenOptions struct {
	path string
}

// NewSeenOptions builds a store over path.
func NewSeenOptions(path string) *SeenOptions {
	return &SeenOptions{path: path}
}

// seenOptionEntry is one entry's record: the command and arguments it was
// recorded under, and the options without their current values.
type seenOptionEntry struct {
	Command string                `json:"command"`
	Args    []string              `json:"args,omitempty"`
	Options []acpwire.AgentOption `json:"options"`
}

type seenOptionsFile struct {
	Entries map[string]seenOptionEntry `json:"entries"`
}

// Get answers the options remembered for name, when they were recorded under
// the entry's current command and arguments. A changed command or arguments
// hides them.
func (s *SeenOptions) Get(name, command string, args []string) []acpwire.AgentOption {
	seenOptionsMu.Lock()
	defer seenOptionsMu.Unlock()
	file := s.read()
	entry, ok := file.Entries[name]
	if !ok {
		// An account with no remembered options of its own is answered the
		// agent's own.
		if agent, _ := config.SplitExternalAgent(name); agent != name {
			entry, ok = file.Entries[agent]
		}
	}
	if !ok || entry.Command != command || !slices.Equal(entry.Args, args) {
		return nil
	}
	return withoutCurrents(entry.Options)
}

// Set records the options name offered under its command and arguments.
func (s *SeenOptions) Set(name, command string, args []string, options []acpwire.AgentOption) error {
	seenOptionsMu.Lock()
	defer seenOptionsMu.Unlock()
	file := s.read()
	if file.Entries == nil {
		file.Entries = map[string]seenOptionEntry{}
	}
	file.Entries[name] = seenOptionEntry{
		Command: command,
		Args:    slices.Clone(args),
		Options: withoutCurrents(options),
	}
	return s.write(file)
}

// Remove forgets the record of name.
func (s *SeenOptions) Remove(name string) error {
	seenOptionsMu.Lock()
	defer seenOptionsMu.Unlock()
	file := s.read()
	if _, ok := file.Entries[name]; !ok {
		return nil
	}
	delete(file.Entries, name)
	return s.write(file)
}

// withoutCurrents copies options without their current values: a remembered
// list says what the agent offers, not what a session had chosen.
func withoutCurrents(options []acpwire.AgentOption) []acpwire.AgentOption {
	out := make([]acpwire.AgentOption, 0, len(options))
	for _, option := range options {
		copied := option
		copied.Current = ""
		copied.Values = slices.Clone(option.Values)
		out = append(out, copied)
	}
	return out
}

// read answers the file's contents. A file that cannot be read or parsed is an
// empty store, logged at debug level.
func (s *SeenOptions) read() seenOptionsFile {
	if s.path == "" {
		return seenOptionsFile{}
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Default().Debug("extagent: could not read the remembered agent options", "path", s.path, "error", err)
		}
		return seenOptionsFile{}
	}
	var file seenOptionsFile
	if err := json.Unmarshal(data, &file); err != nil {
		slog.Default().Debug("extagent: the remembered agent options are damaged; starting empty", "path", s.path, "error", err)
		return seenOptionsFile{}
	}
	if file.Entries == nil {
		file.Entries = map[string]seenOptionEntry{}
	}
	return file
}

// write replaces the file atomically with mode 0600.
func (s *SeenOptions) write(file seenOptionsFile) error {
	if s.path == "" {
		return nil
	}
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".agent-options-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, s.path)
}
