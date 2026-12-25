package bridge

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// A worker env name is a plain variable name, and a name the factory owns is
// refused: the factory's temp roots, the process basics and its own namespaces
// (factory-shared-build-cache D3).
func TestWorkerEnvIsValidated(t *testing.T) {
	if err := factoryValidateWorkerEnv(map[string]string{"GOFLAGS": "-trimpath"}); err != nil {
		t.Fatalf("GOFLAGS refused: %v", err)
	}
	if err := factoryValidateWorkerEnv(nil); err != nil {
		t.Fatalf("no worker env refused: %v", err)
	}
	owned := []string{"TMPDIR", "GOTMPDIR", "HOME", "PATH", "MARSHAL_CONFIG_DIR", "WEBBRIDGE_STATE"}
	for _, name := range owned {
		if err := factoryValidateWorkerEnv(map[string]string{name: "x"}); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	for _, name := range []string{"A-B", "", "1VAR", "GO FLAGS"} {
		if err := factoryValidateWorkerEnv(map[string]string{name: "x"}); err == nil {
			t.Errorf("name %q was accepted", name)
		}
	}
	for _, value := range []string{"a\nb", "a\rb", "a\x00b"} {
		if err := factoryValidateWorkerEnv(map[string]string{"GOFLAGS": value}); err == nil {
			t.Errorf("value %q was accepted", value)
		}
	}
}

// A stored document answers the same worker env map, and one without it keeps
// the bytes it had.
func TestWorkerEnvRoundTrips(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatalf("OpenFactoryStore: %v", err)
	}
	defer store.Close()
	want := map[string]string{"GOFLAGS": "-trimpath", "CGO_ENABLED": "1"}
	settings := FactoryHostSettings{Lanes: 1, WorkerEnv: want}
	if _, _, err := store.PutHostSettings(settings, ""); err != nil {
		t.Fatalf("PutHostSettings: %v", err)
	}
	got, _, err := store.HostSettings()
	if err != nil {
		t.Fatalf("HostSettings: %v", err)
	}
	if len(got.WorkerEnv) != len(want) {
		t.Fatalf("WorkerEnv = %v, want %v", got.WorkerEnv, want)
	}
	for name, value := range want {
		if got.WorkerEnv[name] != value {
			t.Errorf("WorkerEnv[%s] = %q, want %q", name, got.WorkerEnv[name], value)
		}
	}
	// A settings value without worker env omits the key.
	if _, _, err := store.PutHostSettings(FactoryHostSettings{Lanes: 1}, ""); err != nil {
		t.Fatalf("PutHostSettings without worker env: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "host-settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "workerEnv") {
		t.Fatalf("settings without worker env carry the key: %s", raw)
	}
}

// A factory worker's host child starts with the host's workerEnv in its
// environment, and still keeps its own temp root (factory-shared-build-cache
// D1, D3).
func TestFactoryWorkerChildGetsHostEnv(t *testing.T) {
	f := NewFleet(NewWorkspace(filepath.Join(t.TempDir(), "fleet.json")), "", nil, t.TempDir(), Limits{MaxConcurrent: 1}, "")
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatalf("OpenFactoryStore: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	if _, _, err := store.PutHostSettings(FactoryHostSettings{
		Lanes:     1,
		WorkerEnv: map[string]string{"GOFLAGS": "-trimpath"},
	}, ""); err != nil {
		t.Fatalf("PutHostSettings: %v", err)
	}
	f.SetFactoryController(NewFactoryController(store, nil, f.now))

	a := Agent{ID: "worker-env", Project: t.TempDir(), FactoryItemID: "item-1", FactoryRole: "implementer"}
	child, err := f.newRuntime(a)
	if err != nil {
		t.Fatalf("newRuntime: %v", err)
	}
	if got, ok := workerTempEnvValue(child.Env, "GOFLAGS"); !ok || got != "-trimpath" {
		t.Fatalf("GOFLAGS = %q (set %v), want -trimpath", got, ok)
	}
	want := filepath.Join(f.stateDir, "tmp", a.ID)
	for _, key := range []string{"TMPDIR", "GOTMPDIR"} {
		got, ok := workerTempEnvValue(child.Env, key)
		if !ok || got != want {
			t.Fatalf("%s = %q (set %v), want %q", key, got, ok, want)
		}
	}
	if got, ok := workerTempEnvValue(child.Env, workerAgentEnvVar); !ok || got != "GOFLAGS,GOTMPDIR" {
		t.Fatalf("%s = %q (set %v), want GOFLAGS,GOTMPDIR", workerAgentEnvVar, got, ok)
	}
}

// With no controller the worker's environment is workerTmpEnv unchanged.
func TestFactoryWorkerEnvWithoutSettings(t *testing.T) {
	f := NewFleet(NewWorkspace(filepath.Join(t.TempDir(), "fleet.json")), "", nil, t.TempDir(), Limits{MaxConcurrent: 1}, "")
	dir := filepath.Join(f.stateDir, "tmp", "worker-none")
	got := f.factoryWorkerEnv(dir)
	want := workerTmpEnv(dir)
	if !slices.Equal(got, want) {
		t.Fatalf("factoryWorkerEnv = %v, want workerTmpEnv %v", got, want)
	}
}

// An agent with no factory item still has a nil environment, so it inherits
// os.Environ() and gets no workerEnv.
func TestOrdinaryAgentChildIgnoresWorkerEnv(t *testing.T) {
	f := NewFleet(NewWorkspace(filepath.Join(t.TempDir(), "fleet.json")), "", nil, t.TempDir(), Limits{MaxConcurrent: 1}, "")
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatalf("OpenFactoryStore: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	if _, _, err := store.PutHostSettings(FactoryHostSettings{
		Lanes:     1,
		WorkerEnv: map[string]string{"GOFLAGS": "-trimpath"},
	}, ""); err != nil {
		t.Fatalf("PutHostSettings: %v", err)
	}
	f.SetFactoryController(NewFactoryController(store, nil, time.Now))

	a := Agent{ID: "ordinary-env", Project: t.TempDir()}
	child, err := f.newRuntime(a)
	if err != nil {
		t.Fatalf("newRuntime: %v", err)
	}
	if child.Env != nil {
		t.Fatalf("an ordinary agent's child got an environment of its own: %v", child.Env)
	}
}
