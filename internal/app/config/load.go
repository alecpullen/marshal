package config

import (
	"fmt"
	"os"

	"github.com/pelletier/go-toml/v2"
)

func Load(opts LoadOptions) (Config, error) {
	cfg, _, err := LoadWithLayers(opts)
	return cfg, err
}

// LoadWithLayers runs LoadLayers once and returns both the merged Config
// and the Layers struct. This avoids the double-load that occurs when
// callers need both Config and Layers but call Load() and LoadLayers()
// separately (each running the full layer merge internally).
func LoadWithLayers(opts LoadOptions) (Config, Layers, error) {
	l, err := LoadLayers(opts)
	return l.Merged, l, err
}

func loadFile(path string) (configFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return configFile{}, nil
		}
		return configFile{}, fmt.Errorf("read config %s: %w", path, err)
	}

	var file configFile
	if err := toml.Unmarshal(data, &file); err != nil {
		return configFile{}, fmt.Errorf("parse config %s: %w", path, err)
	}
	// Keep the raw [hooks] table so captureHookLayer can report unknown keys
	// rather than silently dropping them from the typed mirror.
	var raw map[string]any
	if len(data) > 0 && toml.Unmarshal(data, &raw) == nil {
		if h, ok := raw["hooks"].(map[string]any); ok {
			file.hooksRaw = h
		}
	}
	// Keep each hook entry's unrecognised settings on the typed mirror too, so
	// every save that preserves the loaded [hooks] table writes them back and
	// an invalid row does not silently become a valid legacy hook on reload.
	if file.Hooks != nil && len(file.Hooks.Entries) > 0 {
		if rawEntries, ok := file.hooksRaw["entries"].([]any); ok {
			file.Hooks.entryUnknown = make([]map[string]any, len(file.Hooks.Entries))
			for i := range file.Hooks.Entries {
				if i >= len(rawEntries) {
					break
				}
				tbl, ok := rawEntries[i].(map[string]any)
				if !ok {
					continue
				}
				for key, val := range tbl {
					if hookEntryKeys[key] {
						continue
					}
					if file.Hooks.entryUnknown[i] == nil {
						file.Hooks.entryUnknown[i] = map[string]any{}
					}
					file.Hooks.entryUnknown[i][key] = val
				}
			}
		}
	}
	return file, nil
}

// MCPServersInFile returns the set of MCP server names the config file at
// path defines. A missing file, an empty path, or a file without an [mcp]
// section yields an empty set. Callers use this to tell which layer owns a
// server: [mcp] is bipolar (either the user or the project file may carry
// it), so a write aimed at the wrong layer silently no-ops.
func MCPServersInFile(path string) (map[string]bool, error) {
	if path == "" {
		return nil, nil
	}
	file, err := loadFile(path)
	if err != nil {
		return nil, err
	}
	if file.MCP == nil {
		return nil, nil
	}
	names := make(map[string]bool, len(file.MCP.Servers))
	for name := range file.MCP.Servers {
		names[name] = true
	}
	return names, nil
}

func HasConfig(opts LoadOptions) bool {
	home := opts.HomeDir
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return false
		}
	}

	work := opts.WorkingDir
	if work == "" {
		var err error
		work, err = os.Getwd()
		if err != nil {
			return false
		}
	}

	for _, path := range []string{
		UserConfigPath(home),
		ProjectConfigPath(work),
	} {
		if _, err := os.Stat(path); err == nil {
			return true
		}
	}
	return false
}
