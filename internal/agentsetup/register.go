package agentsetup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// planRegister answers the step that registers Marshal as an MCP server with
// the agent, when the agent does not have one already.
func planRegister(ctx context.Context, o Options, credPath string) ([]Step, []string, error) {
	switch o.Agent {
	case ClaudeCode:
		return planClaudeServer(ctx, o, credPath)
	case Antigravity:
		return planAntigravityServer(o, credPath)
	default:
		return nil, nil, fmt.Errorf("agentsetup: unsupported agent %q", o.Agent)
	}
}

// claudeAddArgs is the registration command for Claude Code. The command the
// agent runs is Marshal's, with the relay and the credential file.
func claudeAddArgs(o Options, credPath string) []string {
	return []string{"mcp", "add", "--scope", "user", "marshal", "--", o.Marshal, "mcp", "--credential-file", credPath}
}

// planClaudeServer checks Claude Code's user-scoped MCP list.
func planClaudeServer(ctx context.Context, o Options, credPath string) ([]Step, []string, error) {
	addArgs := claudeAddArgs(o, credPath)
	command := "claude " + strings.Join(quoteArgs(addArgs), " ")
	out, err := o.Run(ctx, "claude", "mcp", "get", "marshal")
	if err == nil {
		if strings.Contains(out, credPath) {
			return nil, nil, nil
		}
		note := fmt.Sprintf(
			"Claude Code already has an MCP server named marshal that does not name %s; it was left as it is. To replace it run: %s",
			credPath, command)
		return nil, []string{note}, nil
	}
	if errors.Is(err, exec.ErrNotFound) {
		note := fmt.Sprintf("Claude Code is not installed (no claude on PATH); to connect it yourself run: %s", command)
		return nil, []string{note}, nil
	}
	step := Step{
		Words: fmt.Sprintf("Register Marshal as an MCP server with Claude Code: %s", command),
		Apply: func(ctx context.Context) error {
			output, err := o.Run(ctx, "claude", addArgs...)
			if err != nil {
				if trimmed := strings.TrimSpace(output); trimmed != "" {
					return fmt.Errorf("claude mcp add: %w: %s", err, trimmed)
				}
				return fmt.Errorf("claude mcp add: %w", err)
			}
			return nil
		},
	}
	return []Step{step}, nil, nil
}

// antigravityConfigPath is the file Antigravity reads its MCP servers from.
func antigravityConfigPath(o Options) string {
	return filepath.Join(o.Home, ".gemini", "config", "mcp_config.json")
}

// antigravityServerEntry is the server entry setup writes.
type antigravityServerEntry struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

// planAntigravityServer reads Antigravity's mcp_config.json without changing
// it, keeping every field and server it does not know.
func planAntigravityServer(o Options, credPath string) ([]Step, []string, error) {
	path := antigravityConfigPath(o)
	_, servers, _, _, err := readAntigravityConfig(path)
	if err != nil {
		return nil, nil, err
	}
	if raw, ok := servers["marshal"]; ok {
		if bytes.Contains(raw, []byte(credPath)) {
			return nil, nil, nil
		}
		note := fmt.Sprintf(
			"Antigravity already has an MCP server named marshal in %s that does not name %s; it was left as it is.",
			path, credPath)
		return nil, []string{note}, nil
	}
	entry := antigravityServerEntry{
		Command: o.Marshal,
		Args:    []string{"mcp", "--credential-file", credPath},
	}
	step := Step{
		Words: fmt.Sprintf("Add Marshal to Antigravity's MCP servers in %s", path),
		Apply: func(ctx context.Context) error {
			top, servers, mode, _, err := readAntigravityConfig(path)
			if err != nil {
				return err
			}
			encoded, err := json.Marshal(entry)
			if err != nil {
				return fmt.Errorf("encode the marshal server entry: %w", err)
			}
			servers["marshal"] = encoded
			serversRaw, err := json.Marshal(servers)
			if err != nil {
				return fmt.Errorf("encode mcpServers in %s: %w", path, err)
			}
			top["mcpServers"] = serversRaw
			document, err := json.MarshalIndent(top, "", "  ")
			if err != nil {
				return fmt.Errorf("encode %s: %w", path, err)
			}
			if err := writePrivateFile(path, append(document, '\n'), mode); err != nil {
				return fmt.Errorf("write %s: %w", path, err)
			}
			return nil
		},
	}
	return []Step{step}, nil, nil
}

// readAntigravityConfig decodes mcp_config.json into its top-level values and
// its servers, keeping everything unknown as raw JSON. A missing file is an
// empty document. mode is the file's permissions, or 0600 for a new file.
func readAntigravityConfig(path string) (top map[string]json.RawMessage, servers map[string]json.RawMessage, mode os.FileMode, exists bool, err error) {
	top = map[string]json.RawMessage{}
	servers = map[string]json.RawMessage{}
	mode = 0o600

	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return top, servers, mode, false, nil
		}
		return nil, nil, 0, false, fmt.Errorf("read %s: %w", path, err)
	}
	info, statErr := os.Stat(path)
	if statErr == nil {
		mode = info.Mode().Perm()
	}
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, nil, 0, true, fmt.Errorf("%s is not a JSON object: %w", path, err)
	}
	if top == nil { // a bare JSON null decodes into a nil map
		top = map[string]json.RawMessage{}
	}
	if rawServers, ok := top["mcpServers"]; ok && len(bytes.TrimSpace(rawServers)) > 0 {
		if err := json.Unmarshal(rawServers, &servers); err != nil {
			return nil, nil, 0, true, fmt.Errorf("%s has an mcpServers value that is not an object: %w", path, err)
		}
		if servers == nil { // "mcpServers": null decodes into a nil map
			servers = map[string]json.RawMessage{}
		}
	}
	return top, servers, mode, true, nil
}

// quoteArgs renders arguments for prose, quoting the ones with spaces.
func quoteArgs(args []string) []string {
	out := make([]string, len(args))
	for i, arg := range args {
		if arg == "" || strings.ContainsAny(arg, " \t\n'\"$") {
			out[i] = "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
		} else {
			out[i] = arg
		}
	}
	return out
}
