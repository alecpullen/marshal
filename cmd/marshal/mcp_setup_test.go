package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"marshal/internal/agentsetup"
	"marshal/internal/daemon"
	"marshal/web/bridge/contract"
)

// setupTestDaemon is the daemon setup talks to, scripted in memory.
type setupTestDaemon struct {
	mu       sync.Mutex
	projects []setupTestProject
	grants   map[string]contract.MCPFactoryProjectGrant
	versions map[string]string
	created  int
	clientID string
	token    string
}

type setupTestProject struct {
	ID           string `json:"id"`
	Root         string `json:"root"`
	MCPProjectID string `json:"mcpProjectId"`
}

func newSetupTestDaemon(projectRoot string) *setupTestDaemon {
	return &setupTestDaemon{
		projects: []setupTestProject{{ID: "p1", Root: projectRoot, MCPProjectID: "p1"}},
		grants:   map[string]contract.MCPFactoryProjectGrant{},
		versions: map[string]string{},
	}
}

func assignOut(out any, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

func (d *setupTestDaemon) OwnerJSON(ctx context.Context, method, path string, in, out any) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch {
	case method == "GET" && path == "/api/projects":
		if out == nil {
			return nil
		}
		return assignOut(out, d.projects)
	case method == "POST" && path == "/api/clients":
		d.created++
		d.clientID = fmt.Sprintf("client-%d", d.created)
		d.token = fmt.Sprintf("secret-token-%d", d.created)
		var req contract.CreateClientRequest
		raw, _ := json.Marshal(in)
		_ = json.Unmarshal(raw, &req)
		if out == nil {
			return nil
		}
		return assignOut(out, contract.CreateClientResult{ID: d.clientID, Name: req.Name, Token: d.token})
	case method == "DELETE" && strings.HasPrefix(path, "/api/clients/"):
		return nil
	case strings.HasPrefix(path, "/api/clients/"):
		rest := strings.TrimPrefix(path, "/api/clients/")
		parts := strings.SplitN(rest, "/factory-grants/", 2)
		if len(parts) != 2 {
			return &daemon.OwnerError{Status: 404, Detail: "not found"}
		}
		key := parts[0] + "/" + parts[1]
		version := d.versions[key]
		if version == "" {
			version = "v0"
		}
		grant := d.grants[key]
		if grant.ProjectID == "" {
			grant = contract.MCPFactoryProjectGrant{ProjectID: parts[1]}
		}
		switch method {
		case "GET":
			if out == nil {
				return nil
			}
			return assignOut(out, contract.FactoryGrantState{
				ClientID: parts[0], ProjectID: parts[1], Grant: grant, Version: version,
			})
		case "PUT":
			var req contract.PutGrantRequest
			raw, _ := json.Marshal(in)
			if err := json.Unmarshal(raw, &req); err != nil {
				return err
			}
			if req.Version != version {
				return &daemon.OwnerError{Status: 409, Detail: "the grant moved"}
			}
			d.grants[key] = req.Grant
			d.versions[key] = "v1"
			if out == nil {
				return nil
			}
			return assignOut(out, contract.FactoryGrantState{
				ClientID: parts[0], ProjectID: parts[1], Grant: req.Grant, Version: "v1",
			})
		}
	}
	return fmt.Errorf("unexpected owner request %s %s", method, path)
}

func (d *setupTestDaemon) PostMCP(ctx context.Context, credential string, body []byte) (int, []byte, error) {
	return 200, []byte(`{"jsonrpc":"2.0","id":1,"result":{}}`), nil
}

// setupTestEnv prepares a temporary home, a git project and a scripted daemon.
func setupTestEnv(t *testing.T) (d *setupTestDaemon, home, configDir, project string) {
	t.Helper()
	home = t.TempDir()
	configDir = filepath.Join(home, "config")
	t.Setenv("HOME", home)
	t.Setenv("MARSHAL_CONFIG_DIR", configDir)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "claude"))
	project = filepath.Join(t.TempDir(), "project")
	if err := os.MkdirAll(filepath.Join(project, ".git"), 0o755); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	t.Chdir(project)

	d = newSetupTestDaemon(project)
	oldDaemon := mcpSetupDaemonFor
	mcpSetupDaemonFor = func(string) agentsetup.Daemon { return d }
	oldHome := mcpSetupHomeDir
	mcpSetupHomeDir = func() (string, error) { return home, nil }
	t.Cleanup(func() {
		mcpSetupDaemonFor = oldDaemon
		mcpSetupHomeDir = oldHome
	})
	return d, home, configDir, project
}

func runSetup(t *testing.T, args []string, stdin string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errOut bytes.Buffer
	err = runMCPSetup(context.Background(), args, strings.NewReader(stdin), &out, &errOut)
	return out.String(), errOut.String(), err
}

func TestSetupPrintChangesNothing(t *testing.T) {
	_, home, configDir, _ := setupTestEnv(t)
	stdout, _, err := runSetup(t, []string{"antigravity", "--print"}, "")
	if err != nil {
		t.Fatalf("runMCPSetup: %v", err)
	}
	if !strings.Contains(stdout, "Create an MCP client") {
		t.Errorf("stdout = %q, want the steps listed", stdout)
	}
	if strings.Contains(stdout, "Make these changes?") {
		t.Errorf("stdout asked for confirmation with --print: %q", stdout)
	}
	if _, err := os.Stat(filepath.Join(configDir, "mcp", "antigravity.credential")); !os.IsNotExist(err) {
		t.Error("credential was written with --print")
	}
	if _, err := os.Stat(filepath.Join(home, ".gemini", "config", "mcp_config.json")); !os.IsNotExist(err) {
		t.Error("antigravity config was written with --print")
	}
}

func TestSetupAsksAndHonoursNo(t *testing.T) {
	_, home, configDir, _ := setupTestEnv(t)
	stdout, _, err := runSetup(t, []string{"antigravity"}, "n\n")
	if err != nil {
		t.Fatalf("runMCPSetup: %v", err)
	}
	if !strings.Contains(stdout, "Make these changes? [y/N]") {
		t.Errorf("stdout = %q, want the confirmation question", stdout)
	}
	if _, err := os.Stat(filepath.Join(configDir, "mcp", "antigravity.credential")); !os.IsNotExist(err) {
		t.Error("credential was written after a no answer")
	}
	if _, err := os.Stat(filepath.Join(home, ".gemini", "config", "mcp_config.json")); !os.IsNotExist(err) {
		t.Error("antigravity config was written after a no answer")
	}
}

func TestSetupNoAnswerChangesNothing(t *testing.T) {
	_, home, configDir, _ := setupTestEnv(t)
	stdout, _, err := runSetup(t, []string{"antigravity"}, "")
	if err != nil {
		t.Fatalf("runMCPSetup: %v", err)
	}
	if !strings.Contains(strings.ToLower(stdout), "nothing changed") {
		t.Errorf("stdout = %q, want it to say nothing changed", stdout)
	}
	if _, err := os.Stat(filepath.Join(configDir, "mcp", "antigravity.credential")); !os.IsNotExist(err) {
		t.Error("credential was written when stdin ended without an answer")
	}
	if _, err := os.Stat(filepath.Join(home, ".gemini", "config", "mcp_config.json")); !os.IsNotExist(err) {
		t.Error("antigravity config was written when stdin ended without an answer")
	}
}

func TestSetupOutsideARepository(t *testing.T) {
	setupTestEnv(t)
	outside := t.TempDir()
	t.Chdir(outside)
	_, _, err := runSetup(t, []string{"antigravity", "--yes"}, "")
	if err == nil {
		t.Fatal("runMCPSetup succeeded outside a repository, want an error")
	}
	if !strings.Contains(err.Error(), "git repository") || !strings.Contains(err.Error(), "inside the project") {
		t.Errorf("error = %q, want it to say to run this in the project", err)
	}
}

func TestSetupStopsAtTheFirstError(t *testing.T) {
	_, home, configDir, _ := setupTestEnv(t)
	// Make writing the skill's state file fail after the earlier steps have
	// succeeded: the path is a directory.
	statePath := filepath.Join(home, ".gemini", "config", "skills", "marshal-factory", ".marshal-skill")
	if err := os.MkdirAll(statePath, 0o700); err != nil {
		t.Fatalf("mkdir state path: %v", err)
	}

	stdout, _, err := runSetup(t, []string{"antigravity", "--yes"}, "")
	if err == nil {
		t.Fatal("runMCPSetup succeeded, want the skill step to fail")
	}
	if !strings.Contains(err.Error(), "done:") {
		t.Errorf("error = %q, want it to say which steps were done", err)
	}
	if !strings.Contains(stdout, "Done: Create an MCP client") {
		t.Errorf("stdout = %q, want the completed step reported", stdout)
	}
	if _, statErr := os.Stat(filepath.Join(configDir, "mcp", "antigravity.credential")); statErr != nil {
		t.Errorf("credential from the completed step is missing: %v", statErr)
	}
}

func TestRelayStillRefusesArguments(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := runMCP(context.Background(), []string{"foo"}, strings.NewReader(""), &stdout, &stderr)
	if err == nil {
		t.Fatal("runMCP succeeded with a positional argument, want an error")
	}
	if !strings.Contains(err.Error(), "unexpected argument") {
		t.Errorf("error = %q, want the relay's unexpected-argument refusal", err)
	}
}
