package agentsetup

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAntigravityKeepsOtherServersAndFields(t *testing.T) {
	o := clientTestOptions(t, "/project")
	o.Agent = Antigravity
	credPath := filepath.Join(o.ConfigDir, "mcp", "antigravity.credential")
	path := antigravityConfigPath(o)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	original := `{
  "theme": "dark",
  "mcpServers": {
    "other": {"command": "/bin/other", "args": ["--flag"], "extra": true}
  },
  "unknown": {"nested": [1, 2, 3]}
}`
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	steps, notes, err := planAntigravityServer(o, credPath)
	if err != nil {
		t.Fatalf("planAntigravityServer: %v", err)
	}
	if len(steps) != 1 || len(notes) != 0 {
		t.Fatalf("plan answered %d steps and %d notes, want 1 step and no notes", len(steps), len(notes))
	}
	if err := steps[0].Apply(context.Background()); err != nil {
		t.Fatalf("apply: %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	if string(doc["theme"]) != `"dark"` {
		t.Errorf("theme = %s, want dark", doc["theme"])
	}
	if !strings.Contains(string(doc["unknown"]), `"nested"`) {
		t.Errorf("unknown field lost: %s", doc["unknown"])
	}
	var servers map[string]map[string]any
	if err := json.Unmarshal(doc["mcpServers"], &servers); err != nil {
		t.Fatalf("decode mcpServers: %v", err)
	}
	other, ok := servers["other"]
	if !ok {
		t.Fatal("other server was removed")
	}
	if other["command"] != "/bin/other" || other["extra"] != true {
		t.Errorf("other server = %v, want it unchanged", other)
	}
	marshal, ok := servers["marshal"]
	if !ok {
		t.Fatal("marshal server was not added")
	}
	if marshal["command"] != o.Marshal {
		t.Errorf("marshal command = %v, want %q", marshal["command"], o.Marshal)
	}
	args, _ := marshal["args"].([]any)
	joined := make([]string, len(args))
	for i, arg := range args {
		joined[i], _ = arg.(string)
	}
	if got := strings.Join(joined, " "); got != "mcp --credential-file "+credPath {
		t.Errorf("marshal args = %q, want the relay and the credential file", got)
	}
}

func TestAntigravityBadJSONIsUntouched(t *testing.T) {
	o := clientTestOptions(t, "/project")
	o.Agent = Antigravity
	path := antigravityConfigPath(o)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	original := "{this is not json"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	_, _, err := planAntigravityServer(o, filepath.Join(o.ConfigDir, "mcp", "antigravity.credential"))
	if err == nil {
		t.Fatal("planAntigravityServer succeeded on bad JSON, want an error")
	}
	if !strings.Contains(err.Error(), path) {
		t.Errorf("error %q does not name %s", err, path)
	}
	raw, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatalf("read config: %v", readErr)
	}
	if string(raw) != original {
		t.Errorf("bad config was changed to %q", string(raw))
	}
}

func TestAntigravityMissingFile(t *testing.T) {
	o := clientTestOptions(t, "/project")
	o.Agent = Antigravity
	credPath := filepath.Join(o.ConfigDir, "mcp", "antigravity.credential")
	path := antigravityConfigPath(o)

	steps, _, err := planAntigravityServer(o, credPath)
	if err != nil {
		t.Fatalf("planAntigravityServer: %v", err)
	}
	if len(steps) != 1 {
		t.Fatalf("plan answered %d steps, want 1", len(steps))
	}
	if err := steps[0].Apply(context.Background()); err != nil {
		t.Fatalf("apply: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read created config: %v", err)
	}
	var doc struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("decode created config: %v", err)
	}
	if _, ok := doc.MCPServers["marshal"]; !ok {
		t.Errorf("created config has no marshal server: %s", raw)
	}
}

func TestAntigravityNullServersIsEmpty(t *testing.T) {
	o := clientTestOptions(t, "/project")
	o.Agent = Antigravity
	credPath := filepath.Join(o.ConfigDir, "mcp", "antigravity.credential")
	path := antigravityConfigPath(o)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	for _, original := range []string{`{"mcpServers": null}`, `null`} {
		if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
			t.Fatalf("write config: %v", err)
		}
		steps, _, err := planAntigravityServer(o, credPath)
		if err != nil {
			t.Fatalf("planAntigravityServer(%s): %v", original, err)
		}
		if len(steps) != 1 {
			t.Fatalf("plan(%s) answered %d steps, want 1", original, len(steps))
		}
		if err := steps[0].Apply(context.Background()); err != nil {
			t.Fatalf("apply(%s): %v", original, err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read config: %v", err)
		}
		var doc struct {
			MCPServers map[string]json.RawMessage `json:"mcpServers"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("decode config: %v", err)
		}
		if _, ok := doc.MCPServers["marshal"]; !ok {
			t.Errorf("config %s has no marshal server after apply: %s", original, raw)
		}
	}
}

func TestRevokedClientGetsANote(t *testing.T) {
	root := filepath.Join(t.TempDir(), "project")
	td, client := newTestDaemon(t, projectEntry{ID: "p1", Root: root})
	o := clientTestOptions(t, root)
	steps, _, err := Plan(context.Background(), client, o)
	if err != nil {
		t.Fatalf("first Plan: %v", err)
	}
	applySteps(t, steps)

	td.mu.Lock()
	delete(td.clients, "client-1")
	td.mu.Unlock()

	_, notes, err := Plan(context.Background(), client, o)
	if err != nil {
		t.Fatalf("Plan with a revoked client: %v", err)
	}
	found := false
	for _, note := range notes {
		if strings.Contains(note, "no longer exists") {
			found = true
		}
	}
	if !found {
		t.Errorf("notes = %v, want one saying the recorded client no longer exists", notes)
	}
}

func TestClaudeRegistersOnce(t *testing.T) {
	o := clientTestOptions(t, "/project")
	o.Agent = ClaudeCode
	o.Marshal = "/usr/bin/marshal"
	credPath := filepath.Join(o.ConfigDir, "mcp", "claude-code.credential")

	registered := false
	var added []string
	o.Run = func(ctx context.Context, name string, args ...string) (string, error) {
		if name != "claude" {
			t.Fatalf("ran %q, want claude", name)
		}
		if len(args) >= 3 && args[0] == "mcp" && args[1] == "get" && args[2] == "marshal" {
			if registered {
				return "marshal: " + credPath + "\n", nil
			}
			return "No MCP server named marshal", errors.New("exit status 1")
		}
		if len(args) >= 2 && args[1] == "add" {
			added = append([]string(nil), args...)
			registered = true
			return "Added MCP server", nil
		}
		t.Fatalf("unexpected claude args %v", args)
		return "", nil
	}

	steps, notes, err := planClaudeServer(context.Background(), o, credPath)
	if err != nil {
		t.Fatalf("planClaudeServer: %v", err)
	}
	if len(steps) != 1 || len(notes) != 0 {
		t.Fatalf("plan answered %d steps and %d notes, want 1 step", len(steps), len(notes))
	}
	if err := steps[0].Apply(context.Background()); err != nil {
		t.Fatalf("apply: %v", err)
	}
	want := []string{"mcp", "add", "--scope", "user", "marshal", "--", o.Marshal, "mcp", "--credential-file", credPath}
	if strings.Join(added, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("claude add args = %v, want %v", added, want)
	}

	steps, notes, err = planClaudeServer(context.Background(), o, credPath)
	if err != nil {
		t.Fatalf("second planClaudeServer: %v", err)
	}
	if len(steps) != 0 || len(notes) != 0 {
		t.Errorf("second plan answered %d steps and %d notes, want none", len(steps), len(notes))
	}
}

func TestClaudeOtherEntryIsLeft(t *testing.T) {
	o := clientTestOptions(t, "/project")
	o.Agent = ClaudeCode
	credPath := filepath.Join(o.ConfigDir, "mcp", "claude-code.credential")
	ranAdd := false
	o.Run = func(ctx context.Context, name string, args ...string) (string, error) {
		if len(args) >= 2 && args[1] == "add" {
			ranAdd = true
		}
		return "marshal: command /some/other/marshal mcp --credential-file /other/cred\n", nil
	}

	steps, notes, err := planClaudeServer(context.Background(), o, credPath)
	if err != nil {
		t.Fatalf("planClaudeServer: %v", err)
	}
	if len(steps) != 0 {
		t.Errorf("plan answered %d steps, want 0", len(steps))
	}
	if len(notes) == 0 {
		t.Error("plan answered no note, want one saying the entry was left")
	}
	if err := func() error {
		for _, s := range steps {
			if aerr := s.Apply(context.Background()); aerr != nil {
				return aerr
			}
		}
		return nil
	}(); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if ranAdd {
		t.Error("claude mcp add was run for an existing entry")
	}
}

func TestClaudeNotInstalledIsANote(t *testing.T) {
	o := clientTestOptions(t, "/project")
	o.Agent = ClaudeCode
	o.Marshal = "/usr/bin/marshal"
	credPath := filepath.Join(o.ConfigDir, "mcp", "claude-code.credential")
	o.Run = func(ctx context.Context, name string, args ...string) (string, error) {
		return "", &exec.Error{Name: "claude", Err: exec.ErrNotFound}
	}

	steps, notes, err := planClaudeServer(context.Background(), o, credPath)
	if err != nil {
		t.Fatalf("planClaudeServer: %v", err)
	}
	if len(steps) != 0 {
		t.Errorf("plan answered %d steps, want 0", len(steps))
	}
	if len(notes) == 0 {
		t.Fatal("plan answered no note, want the command to run")
	}
	if !strings.Contains(notes[0], "claude mcp add") || !strings.Contains(notes[0], credPath) {
		t.Errorf("note %q does not give the command", notes[0])
	}
}
