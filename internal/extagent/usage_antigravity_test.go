package extagent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/llm/schema"
)

func TestAntigravityUsageReadsItsWindows(t *testing.T) {
	now := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	reading, err := antigravityUsage([]byte(antigravityNormalUsagePayload), now)
	if err != nil {
		t.Fatalf("antigravityUsage: %v", err)
	}
	if reading == nil {
		t.Fatal("antigravityUsage answered no reading")
	}
	if reading.Source != schema.UsageSourcePoll || !reading.ObservedAt.Equal(now) {
		t.Errorf("reading = %+v, want poll source and the given time", reading)
	}
	if len(reading.Windows) != 4 {
		t.Fatalf("windows = %+v, want four", reading.Windows)
	}
	want := []struct {
		label string
		used  float64
		reset time.Time
	}{
		{"5 hours", 0.064, time.Date(2026, 12, 29, 3, 8, 43, 0, time.UTC)},
		{"week", 0.023, time.Date(2027, 1, 4, 22, 8, 43, 0, time.UTC)},
		{"5 hours, Claude and GPT", 0, time.Time{}},
		{"week, Claude and GPT", 0, time.Time{}},
	}
	for i, w := range want {
		got := reading.Windows[i]
		if got.Label != w.label || got.Used < w.used-0.0001 || got.Used > w.used+0.0001 {
			t.Errorf("window %d = %+v, want %s at %v", i, got, w.label, w.used)
		}
		if w.reset.IsZero() {
			if got.ResetsAt != nil {
				t.Errorf("window %d reset = %v, want none", i, got.ResetsAt)
			}
		} else if got.ResetsAt == nil || !got.ResetsAt.Equal(w.reset) {
			t.Errorf("window %d reset = %v, want %v", i, got.ResetsAt, w.reset)
		}
		if got.Limited != nil {
			t.Errorf("window %d marked limited with room left", i)
		}
	}
}

func TestAntigravityUsageUsedUpWindowIsLimited(t *testing.T) {
	payload := `{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[
	 {"name":"Gemini Models","buckets":[
	  {"id":"gemini-5h","window":"5h","remaining_fraction":0}]}]}}}`
	reading, err := antigravityUsage([]byte(payload), time.Now())
	if err != nil {
		t.Fatalf("antigravityUsage: %v", err)
	}
	if len(reading.Windows) != 1 {
		t.Fatalf("windows = %+v, want one", reading.Windows)
	}
	w := reading.Windows[0]
	if w.Used != 1 || w.Limited == nil || !*w.Limited {
		t.Errorf("window = %+v, want used 1 and limited", w)
	}
}

func TestAntigravityUsageMissingFractionLeavesWindowOut(t *testing.T) {
	payload := `{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[
	 {"name":"Gemini Models","buckets":[
	  {"id":"gemini-5h","window":"5h"},
	  {"id":"gemini-weekly","window":"weekly","remaining_fraction":0.5}]}]}}}`
	reading, err := antigravityUsage([]byte(payload), time.Now())
	if err != nil {
		t.Fatalf("antigravityUsage: %v", err)
	}
	if len(reading.Windows) != 1 || reading.Windows[0].Label != "week" {
		t.Fatalf("windows = %+v, want only week", reading.Windows)
	}
}

func TestAntigravityUsageUnknownGroupIsLeftOut(t *testing.T) {
	payload := `{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[
	 {"name":"Something Else","buckets":[
	  {"id":"gemini-5h","window":"5h","remaining_fraction":0.5}]},
	 {"name":"Gemini Models","buckets":[
	  {"id":"gemini-5h","window":"5h","remaining_fraction":0.5},
	  {"id":"gemini-5h-other","window":"monthly","remaining_fraction":0.5}]}]}}}`
	reading, err := antigravityUsage([]byte(payload), time.Now())
	if err != nil {
		t.Fatalf("antigravityUsage: %v", err)
	}
	if len(reading.Windows) != 1 || reading.Windows[0].Label != "5 hours" {
		t.Fatalf("windows = %+v, want only the known 5 hours window", reading.Windows)
	}
}

func TestAntigravityUsageNotJSONIsAnError(t *testing.T) {
	reading, err := antigravityUsage([]byte("not json"), time.Now())
	if err == nil || !errors.Is(err, ErrUsage) {
		t.Fatalf("antigravityUsage(not json) = %+v, %v; want ErrUsage", reading, err)
	}
	if reading != nil {
		t.Fatalf("reading = %+v, want none", reading)
	}
}

func TestAntigravityUsageNoWindowsIsAnError(t *testing.T) {
	reading, err := antigravityUsage([]byte(`{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[]}}}`), time.Now())
	if err == nil || !errors.Is(err, ErrUsage) {
		t.Fatalf("antigravityUsage(no windows) = %+v, %v; want ErrUsage", reading, err)
	}
}

// antigravityTestConfig is a configured Antigravity agent whose command is the
// test binary reached through a link named agy.
func antigravityTestConfig(t *testing.T) config.ExternalAgentConfig {
	t.Helper()
	bin, err := os.Executable()
	if err != nil {
		t.Fatalf("executable: %v", err)
	}
	dir := t.TempDir()
	agy := filepath.Join(dir, "agy")
	if err := os.Symlink(bin, agy); err != nil {
		t.Skipf("cannot link the test binary as agy: %v", err)
	}
	folder := filepath.Join(t.TempDir(), "account")
	return config.ExternalAgentConfig{
		Label:   "Antigravity",
		Command: agy,
		Dir:     folder,
		Env: map[string]string{
			programEnv: "antigravityusage",
		},
	}
}

func TestReadAntigravityUsageRunsWithItsFolderAsHome(t *testing.T) {
	cfg := antigravityTestConfig(t)
	argsLog := filepath.Join(t.TempDir(), "args")
	homeLog := filepath.Join(t.TempDir(), "home")
	cfg.Env["EXTAGENT_USAGE_ARGS_LOG"] = argsLog
	cfg.Env["EXTAGENT_USAGE_HOME_LOG"] = homeLog

	reading, err := ReadUsage(context.Background(), "antigravity", cfg, t.TempDir())
	if err != nil {
		t.Fatalf("ReadUsage: %v", err)
	}
	if reading == nil {
		t.Fatal("ReadUsage answered no reading")
	}
	if reading.Provider != "agent:antigravity" {
		t.Errorf("provider = %q, want agent:antigravity", reading.Provider)
	}
	args, err := os.ReadFile(argsLog)
	if err != nil {
		t.Fatalf("read the program's arguments: %v", err)
	}
	if got := strings.TrimSpace(string(args)); got != "usage\n--output-format\njson" {
		t.Errorf("arguments = %q, want usage --output-format json", got)
	}
	home, err := os.ReadFile(homeLog)
	if err != nil {
		t.Fatalf("read the program's HOME: %v", err)
	}
	if string(home) != cfg.Dir {
		t.Errorf("HOME = %q, want the entry's folder %q", string(home), cfg.Dir)
	}
	if _, err := os.Stat(filepath.Join(cfg.Dir, folderSettingsRel)); err != nil {
		t.Errorf("the folder was not prepared before the program ran: %v", err)
	}
}

func TestReadAntigravityUsageNotJSONIsErrUsage(t *testing.T) {
	cfg := antigravityTestConfig(t)
	cfg.Env["EXTAGENT_USAGE_MODE"] = "notjson"
	reading, err := ReadUsage(context.Background(), "antigravity", cfg, t.TempDir())
	if !errors.Is(err, ErrUsage) {
		t.Fatalf("ReadUsage = %+v, %v; want ErrUsage", reading, err)
	}
}

// antigravityUsagePayloadIsJSON pins the wire shape this package decodes.
func TestAntigravityUsagePayloadIsJSON(t *testing.T) {
	var body map[string]any
	if err := json.Unmarshal([]byte(antigravityNormalUsagePayload), &body); err != nil {
		t.Fatalf("the fixture is not JSON: %v", err)
	}
}
