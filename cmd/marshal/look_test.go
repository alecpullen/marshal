package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"marshal/internal/app/config"
	"marshal/internal/llm/provider"
	"marshal/internal/picturelook"
)

func TestLookCommand(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("MARSHAL_CONFIG_DIR", "")
	t.Setenv("MARSHAL_DATA_DIR", "")

	prev := lookFn
	t.Cleanup(func() { lookFn = prev })
	var got picturelook.Request
	lookFn = func(_ context.Context, _ config.Config, _ provider.AuthResolver, _ string, r picturelook.Request) (picturelook.Answer, error) {
		got = r
		return picturelook.Answer{Fault: true, Problem: "the Save button is cut off"}, nil
	}

	in := `{"model":"test/vision","after":"/tmp/a.png"}`
	var out bytes.Buffer
	if err := run(context.Background(), []string{"look"}, strings.NewReader(in), &out, io.Discard); err != nil {
		t.Fatalf("run look: %v", err)
	}
	if got.Model != "test/vision" || got.After != "/tmp/a.png" {
		t.Fatalf("request = %+v", got)
	}
	var ans picturelook.Answer
	if err := json.Unmarshal(out.Bytes(), &ans); err != nil {
		t.Fatalf("stdout is not an answer: %s (%v)", out.String(), err)
	}
	if !ans.Fault || ans.Problem != "the Save button is cut off" {
		t.Fatalf("answer = %+v", ans)
	}
}

func TestLookIgnoresProjectConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("MARSHAL_DATA_DIR", "")
	dir := filepath.Join(home, ".config", "marshal")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	userCfg := `[providers.user]
base_url = "https://user.example.com/v1"
api_key = "x"

[models]
default = "user/vision"
`
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(userCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	if err := os.MkdirAll(filepath.Join(work, ".marshal"), 0o755); err != nil {
		t.Fatal(err)
	}
	projectCfg := `[providers.project]
base_url = "https://project.example.com/v1"
api_key = "y"

[models]
default = "project/vision"
`
	if err := os.WriteFile(filepath.Join(work, ".marshal", "config.toml"), []byte(projectCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(work)

	prev := lookFn
	t.Cleanup(func() { lookFn = prev })
	var gotCfg config.Config
	lookFn = func(_ context.Context, cfg config.Config, _ provider.AuthResolver, _ string, _ picturelook.Request) (picturelook.Answer, error) {
		gotCfg = cfg
		return picturelook.Answer{}, nil
	}
	if err := run(context.Background(), []string{"look"}, strings.NewReader(`{"model":"user/vision","after":"/tmp/a.png"}`), io.Discard, io.Discard); err != nil {
		t.Fatalf("run look: %v", err)
	}
	if gotCfg.Models.Default != "user/vision" {
		t.Fatalf("default model = %q, want user/vision", gotCfg.Models.Default)
	}
	if _, ok := gotCfg.Providers["project"]; ok {
		t.Fatal("project provider leaked into the look config")
	}
}
