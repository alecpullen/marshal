package bridge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
