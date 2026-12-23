package agentsetup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"marshal/internal/agentskill"
)

// skillStateName is the file recording the SHA-256 of each file this package
// wrote, so a hand-edited file is recognised and kept.
const skillStateName = ".marshal-skill"

// skillFiles is the packaged skill's files.
func skillFiles() map[string][]byte {
	return agentskill.Files()
}

// skillDir is the agent's user-level skill folder for the marshal-factory skill.
func skillDir(o Options) string {
	switch o.Agent {
	case ClaudeCode:
		return filepath.Join(o.ClaudeDir, "skills", agentskill.Name)
	case Antigravity:
		return filepath.Join(o.Home, ".gemini", "config", "skills", agentskill.Name)
	default:
		return ""
	}
}

// hashFile is a file's SHA-256 in lowercase hex.
func hashFile(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// readSkillState reads the recorded hashes. A missing or unreadable record is
// an empty one: it proves nothing about what was written.
func readSkillState(dir string) map[string]string {
	recorded := map[string]string{}
	raw, err := os.ReadFile(filepath.Join(dir, skillStateName))
	if err != nil {
		return recorded
	}
	if err := json.Unmarshal(raw, &recorded); err != nil {
		return map[string]string{}
	}
	if recorded == nil {
		return map[string]string{}
	}
	return recorded
}

// planSkill compares the packaged skill with the installed folder. A missing
// or different file is written; a file a person edited is kept unless Force
// says otherwise. A file this package did not write is never removed.
func planSkill(o Options, dir string, files map[string][]byte) ([]Step, []string, error) {
	if dir == "" {
		return nil, nil, fmt.Errorf("agentsetup: no skill folder for agent %q", o.Agent)
	}
	recorded := readSkillState(dir)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)

	desired := make(map[string]string, len(files))
	needWrite := false
	var edited []string
	for _, name := range names {
		data := files[name]
		desired[name] = hashFile(data)
		installed, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				needWrite = true
				continue
			}
			return nil, nil, fmt.Errorf("read installed skill file %s: %w", filepath.Join(dir, name), err)
		}
		if bytes.Equal(installed, data) {
			if recorded[name] != desired[name] {
				needWrite = true
			}
			continue
		}
		needWrite = true
		if recorded[name] == "" || recorded[name] != hashFile(installed) {
			edited = append(edited, name)
		}
	}
	for name, hash := range desired {
		if recorded[name] != hash {
			needWrite = true
		}
	}
	// A recorded file that is no longer packaged is left where it is; it is
	// not ours to remove.

	if len(edited) > 0 && !o.Force {
		paths := make([]string, len(edited))
		for i, name := range edited {
			paths[i] = filepath.Join(dir, name)
		}
		note := fmt.Sprintf(
			"%s was edited by hand and was left as it is; run again with --force to replace it with the packaged skill.",
			strings.Join(paths, ", "))
		return nil, []string{note}, nil
	}
	if !needWrite {
		return nil, nil, nil
	}

	step := Step{
		Words: fmt.Sprintf("Install the %s skill in %s", agentskill.Name, dir),
		Apply: func(ctx context.Context) error {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return fmt.Errorf("create %s: %w", dir, err)
			}
			for _, name := range names {
				path := filepath.Join(dir, name)
				if err := writePrivateFile(path, files[name], 0o644); err != nil {
					return fmt.Errorf("write skill file %s: %w", path, err)
				}
			}
			state, err := json.MarshalIndent(desired, "", "  ")
			if err != nil {
				return fmt.Errorf("encode %s: %w", skillStateName, err)
			}
			statePath := filepath.Join(dir, skillStateName)
			if err := writePrivateFile(statePath, append(state, '\n'), 0o644); err != nil {
				return fmt.Errorf("write %s: %w", statePath, err)
			}
			return nil
		},
	}
	return []Step{step}, nil, nil
}
