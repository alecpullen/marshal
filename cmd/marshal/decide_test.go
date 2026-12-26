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
	"marshal/internal/picturelook"
	"marshal/internal/quickdecide"
)

func TestDecideCommand(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("MARSHAL_CONFIG_DIR", "")
	t.Setenv("MARSHAL_DATA_DIR", "")

	prev := decideFn
	t.Cleanup(func() { decideFn = prev })
	var got picturelook.FirstRequest
	decideFn = func(_ context.Context, _ config.Config, r picturelook.FirstRequest) (picturelook.FirstAnswer, error) {
		got = r
		return picturelook.FirstAnswer{Model: "d/clef-2", Scores: map[string]float64{"fault": 0.8}}, nil
	}

	in := `{"models":["d/clef-2"],"after":"/tmp/a.png"}`
	var out bytes.Buffer
	if err := run(context.Background(), []string{"decide"}, strings.NewReader(in), &out, io.Discard); err != nil {
		t.Fatalf("run decide: %v", err)
	}
	if len(got.Models) != 1 || got.Models[0] != "d/clef-2" || got.After != "/tmp/a.png" {
		t.Fatalf("request = %+v", got)
	}
	var ans picturelook.FirstAnswer
	if err := json.Unmarshal(out.Bytes(), &ans); err != nil {
		t.Fatalf("stdout is not an answer: %s (%v)", out.String(), err)
	}
	if ans.Model != "d/clef-2" || ans.Scores["fault"] != 0.8 {
		t.Fatalf("answer = %+v", ans)
	}
}

func TestDecideIgnoresProjectConfig(t *testing.T) {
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
type = "ollama"
base_url = "http://localhost:11434"

[models]
default = "user/clef-2"
`
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(userCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	if err := os.MkdirAll(filepath.Join(work, ".marshal"), 0o755); err != nil {
		t.Fatal(err)
	}
	projectCfg := `[providers.project]
type = "ollama"
base_url = "http://localhost:11435"

[models]
default = "project/clef-2"
`
	if err := os.WriteFile(filepath.Join(work, ".marshal", "config.toml"), []byte(projectCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(work)

	prev := decideFn
	t.Cleanup(func() { decideFn = prev })
	var gotCfg config.Config
	decideFn = func(_ context.Context, cfg config.Config, _ picturelook.FirstRequest) (picturelook.FirstAnswer, error) {
		gotCfg = cfg
		return picturelook.FirstAnswer{}, nil
	}
	if err := run(context.Background(), []string{"decide"}, strings.NewReader(`{"models":["user/clef-2"],"after":"/tmp/a.png"}`), io.Discard, io.Discard); err != nil {
		t.Fatalf("run decide: %v", err)
	}
	if gotCfg.Models.Default != "user/clef-2" {
		t.Fatalf("default model = %q, want user/clef-2", gotCfg.Models.Default)
	}
	if _, ok := gotCfg.Providers["project"]; ok {
		t.Fatal("project provider leaked into the decide config")
	}
}

func TestDecideNitCommand(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("MARSHAL_CONFIG_DIR", "")
	t.Setenv("MARSHAL_DATA_DIR", "")

	prev := nitDecideFn
	t.Cleanup(func() { nitDecideFn = prev })
	var got quickdecide.NitRequest
	nitDecideFn = func(_ context.Context, _ config.Config, r quickdecide.NitRequest) (quickdecide.NitAnswer, error) {
		got = r
		return quickdecide.NitAnswer{Model: "d/clef-2", Serious: 0.86}, nil
	}

	in := `{"models":["d/clef-2"],"title":"t","body":"b"}`
	var out bytes.Buffer
	if err := run(context.Background(), []string{"decide", "nit"}, strings.NewReader(in), &out, io.Discard); err != nil {
		t.Fatalf("run decide nit: %v", err)
	}
	if len(got.Models) != 1 || got.Models[0] != "d/clef-2" || got.Title != "t" || got.Body != "b" {
		t.Fatalf("request = %+v", got)
	}
	var ans quickdecide.NitAnswer
	if err := json.Unmarshal(out.Bytes(), &ans); err != nil {
		t.Fatalf("stdout is not an answer: %s (%v)", out.String(), err)
	}
	if ans.Model != "d/clef-2" || ans.Serious != 0.86 {
		t.Fatalf("answer = %+v", ans)
	}
	if err := run(context.Background(), []string{"decide", "nit", "extra"}, strings.NewReader(in), io.Discard, io.Discard); err == nil {
		t.Fatal("extra argument accepted")
	}
}
