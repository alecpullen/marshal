package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"marshal/internal/acpwire"
)

func TestRunHooksDispatch(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("MARSHAL_CONFIG_DIR", "")
	t.Setenv("MARSHAL_DATA_DIR", "")
	for _, key := range []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "OLLAMA_API_KEY"} {
		t.Setenv(key, "")
	}

	root := filepath.Join(home, "project")
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".marshal"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)

	marker := filepath.Join(home, "marker-ran")
	configText := "[[hooks.entries]]\n" +
		"id = \"marker\"\n" +
		"event = \"pre_tool_use\"\n" +
		"matcher = \"shell.run\"\n" +
		"command = \"touch " + marker + "\"\n"
	if err := os.WriteFile(filepath.Join(root, ".marshal", "config.toml"), []byte(configText), 0o644); err != nil {
		t.Fatal(err)
	}
	eventFile := filepath.Join(home, "event.json")
	if err := os.WriteFile(eventFile, []byte(validHookEvent), 0o600); err != nil {
		t.Fatal(err)
	}

	runCmd := func(args ...string) (string, string, error) {
		var out, errOut bytes.Buffer
		err := run(context.Background(), append([]string{"hooks"}, args...), nil, &out, &errOut)
		return out.String(), errOut.String(), err
	}

	t.Run("list", func(t *testing.T) {
		out, _, err := runCmd("list")
		if err != nil {
			t.Fatalf("hooks list: %v", err)
		}
		var reply acpwire.HooksReply
		if err := json.Unmarshal([]byte(out), &reply); err != nil {
			t.Fatalf("stdout is not a reply: %v (%q)", err, out)
		}
		if reply.ErrorCode != "" {
			t.Fatalf("reply error = %q %q", reply.ErrorCode, reply.Reason)
		}
		foundProject := false
		for _, item := range reply.Items {
			if item.Source == "project" && item.ID == "marker" {
				foundProject = true
			}
		}
		if !foundProject {
			t.Fatalf("project hook missing from list: %+v", reply.Items)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("marker exists after list: %v", err)
		}
	})

	t.Run("validate", func(t *testing.T) {
		out, _, err := runCmd("validate")
		if err != nil {
			t.Fatalf("hooks validate: %v", err)
		}
		var reply acpwire.HooksReply
		if err := json.Unmarshal([]byte(out), &reply); err != nil {
			t.Fatalf("stdout is not a reply: %v (%q)", err, out)
		}
		if reply.ErrorCode != "" {
			t.Fatalf("reply error = %q %q", reply.ErrorCode, reply.Reason)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("marker exists after validate: %v", err)
		}
	})

	t.Run("preview launches nothing", func(t *testing.T) {
		out, errOut, err := runCmd("test", "project:marker", "--event-file", eventFile, "--preview")
		if err != nil {
			t.Fatalf("hooks preview: %v (stderr %q)", err, errOut)
		}
		if strings.Contains(errOut, "real side effects") {
			t.Fatalf("preview warned: %q", errOut)
		}
		var reply acpwire.HooksReply
		if err := json.Unmarshal([]byte(out), &reply); err != nil {
			t.Fatalf("stdout is not a reply: %v (%q)", err, out)
		}
		if reply.ErrorCode != "" {
			t.Fatalf("reply error = %q %q", reply.ErrorCode, reply.Reason)
		}
		if reply.Result == nil || reply.Result.Category != "preview" {
			t.Fatalf("reply result = %+v", reply.Result)
		}
		if !reply.Result.Matched {
			t.Fatalf("expected preview to match, result = %+v", reply.Result)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("marker exists after preview: %v", err)
		}
	})

	t.Run("unapproved test does not run", func(t *testing.T) {
		_, errOut, err := runCmd("test", "project:marker", "--event-file", eventFile)
		if err == nil {
			t.Fatalf("expected unapproved test to fail (stderr %q)", errOut)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatal("unapproved hook command executed")
		}
	})
}
