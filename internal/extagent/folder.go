package extagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"marshal/internal/app/config"
)

// ErrFolder refuses a start whose folder could not be made ready.
var ErrFolder = errors.New("external agent: its folder is not ready")

// folderSettingsRel is where the agent's settings live under its folder.
const folderSettingsRel = ".gemini/antigravity-cli/settings.json"

// threadAgentRel is where the agent file a limited Antigravity process runs as
// lives under its folder.
const threadAgentRel = ".gemini/config/agents/marshal-thread.md"

// threadAgentFile is the agent a limited Antigravity process is started as: it
// keeps none of the agent's own tools that read, write, run or search, and has
// only Marshal's MCP server.
const threadAgentFile = "---\n" +
	"name: marshal-thread\n" +
	"description: Works with Marshal's tools only.\n" +
	"excludeDefaultComponents: true\n" +
	"mainAgent: true\n" +
	"subagent: false\n" +
	"commandExecutionPolicy: off\n" +
	"---\n" +
	"\n" +
	"# System Prompt\n" +
	"You work for Marshal. You have only the tools of the MCP server whose name starts with `marshal-`.\n"

// prepareThreadAgent writes the agent file a limited Antigravity process runs
// as, replacing any other content, the way PrepareFolder writes the settings.
func prepareThreadAgent(cfg config.ExternalAgentConfig) error {
	if !config.ExternalAgentOwnFolder(cfg) {
		return fmt.Errorf("%w: it has no folder of its own", ErrFolder)
	}
	if cfg.Dir == "" || !filepath.IsAbs(cfg.Dir) {
		return fmt.Errorf("%w: its folder is not an absolute path", ErrFolder)
	}
	base := geminiDir(cfg)
	configDir := filepath.Join(base, "config")
	agentsDir := filepath.Join(configDir, "agents")
	agentPath := filepath.Join(cfg.Dir, threadAgentRel)

	// A symbolic link anywhere from the folder down to the agent file is
	// refused, as it is for the settings.
	for _, path := range []string{cfg.Dir, base, configDir, agentsDir, agentPath} {
		info, err := os.Lstat(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return fmt.Errorf("%w: %v", ErrFolder, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: %s is a symbolic link", ErrFolder, path)
		}
	}

	// The folders exist, and only the user can open them.
	for _, dir := range []string{cfg.Dir, base, configDir, agentsDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("%w: %v", ErrFolder, err)
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("%w: %v", ErrFolder, err)
		}
	}

	tmp, err := os.CreateTemp(agentsDir, ".agent-*.md")
	if err != nil {
		return fmt.Errorf("%w: %v", ErrFolder, err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.WriteString(threadAgentFile); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("%w: %v", ErrFolder, err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("%w: %v", ErrFolder, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("%w: %v", ErrFolder, err)
	}
	if err := os.Rename(tmpName, agentPath); err != nil {
		return fmt.Errorf("%w: %v", ErrFolder, err)
	}
	cleanup = false
	return nil
}

// folderArgs are the arguments that make the agent use cfg.Dir, nil for an
// agent with no folder of its own: "--gemini-dir", <dir>/.gemini.
func folderArgs(cfg config.ExternalAgentConfig) []string {
	if !config.ExternalAgentOwnFolder(cfg) {
		return nil
	}
	return []string{"--gemini-dir", geminiDir(cfg)}
}

// geminiDir is the folder the agent keeps its settings and sign-in in.
func geminiDir(cfg config.ExternalAgentConfig) string {
	return filepath.Join(cfg.Dir, ".gemini")
}

// PrepareFolder makes cfg.Dir ready for a start: it exists, only the user can
// open it, and its settings are Marshal's. It does nothing for an agent with
// no folder of its own.
func PrepareFolder(cfg config.ExternalAgentConfig) error {
	if !config.ExternalAgentOwnFolder(cfg) {
		return nil
	}
	if cfg.Dir == "" || !filepath.IsAbs(cfg.Dir) {
		return fmt.Errorf("%w: its folder is not an absolute path", ErrFolder)
	}
	base := geminiDir(cfg)
	cliDir := filepath.Join(base, "antigravity-cli")
	settingsPath := filepath.Join(cfg.Dir, folderSettingsRel)

	// A symbolic link anywhere from the folder down to the settings is refused:
	// the folder is Marshal's, and a link could point it somewhere else.
	for _, path := range []string{cfg.Dir, base, cliDir, settingsPath} {
		info, err := os.Lstat(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return fmt.Errorf("%w: %v", ErrFolder, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: %s is a symbolic link", ErrFolder, path)
		}
	}

	// The folders exist, and only the user can open them.
	for _, dir := range []string{cfg.Dir, base, cliDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("%w: %v", ErrFolder, err)
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("%w: %v", ErrFolder, err)
		}
	}

	// The strict settings: Marshal's rules decide every call, never the
	// person's own saved rules.
	desired := map[string]any{
		"toolPermission":          "strict",
		"allowNonWorkspaceAccess": false,
		"permissions":             map[string]any{},
	}
	settings := map[string]json.RawMessage{}
	data, err := os.ReadFile(settingsPath)
	switch {
	case err == nil:
		var parsed map[string]json.RawMessage
		if json.Unmarshal(data, &parsed) == nil && parsed != nil {
			settings = parsed
			if settingsMatch(settings, desired) {
				return nil
			}
		}
	case os.IsNotExist(err):
	default:
		return fmt.Errorf("%w: read its settings: %v", ErrFolder, err)
	}
	for key, value := range desired {
		raw, err := json.Marshal(value)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrFolder, err)
		}
		settings[key] = raw
	}
	encoded, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return fmt.Errorf("%w: %v", ErrFolder, err)
	}
	encoded = append(encoded, '\n')

	tmp, err := os.CreateTemp(cliDir, ".settings-*.json")
	if err != nil {
		return fmt.Errorf("%w: %v", ErrFolder, err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(encoded); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("%w: %v", ErrFolder, err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("%w: %v", ErrFolder, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("%w: %v", ErrFolder, err)
	}
	if err := os.Rename(tmpName, settingsPath); err != nil {
		return fmt.Errorf("%w: %v", ErrFolder, err)
	}
	cleanup = false
	return nil
}

// settingsMatch reports whether the settings already hold every desired key
// with the desired value.
func settingsMatch(settings map[string]json.RawMessage, desired map[string]any) bool {
	for key, want := range desired {
		raw, ok := settings[key]
		if !ok {
			return false
		}
		var have any
		if err := json.Unmarshal(raw, &have); err != nil {
			return false
		}
		if !reflect.DeepEqual(have, want) {
			return false
		}
	}
	return true
}

// SignInCommand is the program and arguments that sign the agent in.
func SignInCommand(known Known, cfg config.ExternalAgentConfig) (program string, args []string) {
	fields := strings.Fields(known.SignIn)
	if len(fields) == 0 {
		return "", nil
	}
	program = fields[0]
	args = append(args, fields[1:]...)
	args = append(args, folderArgs(cfg)...)
	return program, args
}
