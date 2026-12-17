package bridge

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// providerSlotFleet builds a fleet whose factory store holds the given host
// settings, so the slot mapping reads the real settings file.
func providerSlotFleet(t *testing.T, settings FactoryHostSettings) (*Fleet, string) {
	t.Helper()
	stateDir := t.TempDir()
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	f := NewFleet(ws, "marshal", nil, stateDir, Limits{}, "")
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if settings.Lanes == 0 {
		settings.Lanes = 1
	}
	if _, _, err := store.PutHostSettings(settings, ""); err != nil {
		t.Fatalf("put host settings: %v", err)
	}
	f.SetFactoryController(NewFactoryController(store, &recoveryEffects{}, time.Now))
	return f, stateDir
}

// TestFleetProviderSlotMapping pins the daemon side of the request budget: the
// slot directories and lock files are created under the daemon's state, the
// mapping names each capped profile's directory and slot count, and a container
// run's mapping points at the read-only mount.
func TestFleetProviderSlotMapping(t *testing.T) {
	t.Run("no budgets name no mapping", func(t *testing.T) {
		stateDir := t.TempDir()
		ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
		f := NewFleet(ws, "marshal", nil, stateDir, Limits{}, "")
		raw, err := f.providerBudgetEnv(false)
		if err != nil || raw != "" {
			t.Fatalf("no controller: mapping %q err %v, want empty", raw, err)
		}
		if _, err := os.Stat(filepath.Join(stateDir, providerSlotsSubpath)); !os.IsNotExist(err) {
			t.Fatalf("a fleet with no budgets created a slot root: %v", err)
		}
	})

	t.Run("a capped profile gets a slot directory and mapping", func(t *testing.T) {
		f, stateDir := providerSlotFleet(t, FactoryHostSettings{
			Lanes: 12,
			ProviderBudgets: map[string]FactoryProviderBudget{
				"alpha": {Turns: 8, Requests: 8, CapacityErrorCodes: []string{"plan_slots_busy"}},
				"beta":  {Turns: 4}, // no request cap: no lease namespace
			},
		})
		mapping, err := f.providerSlotMapping(false)
		if err != nil {
			t.Fatal(err)
		}
		if len(mapping) != 1 {
			t.Fatalf("mapping = %+v, want only the capped profile", mapping)
		}
		alpha, ok := mapping["alpha"]
		if !ok || alpha.Slots != 8 {
			t.Fatalf("alpha = %+v, want 8 slots", alpha)
		}
		wantDir := filepath.Join(stateDir, providerSlotsSubpath, "alpha")
		if alpha.Dir != wantDir {
			t.Fatalf("alpha dir = %q, want %q", alpha.Dir, wantDir)
		}
		// One lock file per slot, created on the host so a read-only container
		// mount can open them and a restart locks the same inodes.
		for n := 0; n < 8; n++ {
			if _, err := os.Stat(filepath.Join(wantDir, "slot-"+strconv.Itoa(n)+".lock")); err != nil {
				t.Fatalf("slot file %d: %v", n, err)
			}
		}
		// A workspace container sees the lease root at the read-only mount path.
		containerMapping, err := f.providerSlotMapping(true)
		if err != nil {
			t.Fatal(err)
		}
		wantContainerDir := filepath.Join(containerProviderSlotsDir, "alpha")
		if containerMapping["alpha"].Dir != wantContainerDir || containerMapping["alpha"].Slots != 8 {
			t.Fatalf("container mapping = %+v, want %q at 8 slots", containerMapping["alpha"], wantContainerDir)
		}

		// The mapping travels in the child environment, replacing any value an
		// inherited or resolved environment carried.
		env, err := f.withProviderBudgets([]string{"PATH=/bin", providerBudgetsEnv + "=stale"})
		if err != nil {
			t.Fatal(err)
		}
		found := ""
		for _, kv := range env {
			if strings.HasPrefix(kv, providerBudgetsEnv+"=") {
				found = strings.TrimPrefix(kv, providerBudgetsEnv+"=")
			}
		}
		if found == "" {
			t.Fatalf("child env carries no provider budget mapping: %v", env)
		}
		var decoded map[string]providerSlotBudget
		if err := json.Unmarshal([]byte(found), &decoded); err != nil {
			t.Fatalf("mapping env is not JSON: %v", err)
		}
		if decoded["alpha"].Slots != 8 || decoded["alpha"].Dir != wantDir {
			t.Fatalf("mapping env = %+v", decoded)
		}
	})

	t.Run("lock inodes are stable and a lowered cap keeps the files", func(t *testing.T) {
		f, stateDir := providerSlotFleet(t, FactoryHostSettings{
			Lanes: 1,
			ProviderBudgets: map[string]FactoryProviderBudget{
				"alpha": {Requests: 8},
			},
		})
		slot0 := filepath.Join(stateDir, providerSlotsSubpath, "alpha", "slot-0.lock")
		if _, err := f.providerSlotMapping(false); err != nil {
			t.Fatal(err)
		}
		before, err := os.Stat(slot0)
		if err != nil {
			t.Fatal(err)
		}
		// Building the mapping again must open the same file, never replace it.
		if _, err := f.providerSlotMapping(false); err != nil {
			t.Fatal(err)
		}
		after, err := os.Stat(slot0)
		if err != nil {
			t.Fatal(err)
		}
		if !os.SameFile(before, after) {
			t.Fatal("the slot lock file was replaced between mappings: its inode is not stable")
		}
		// Lowering the cap: new work sees 6 slots, while the higher-numbered
		// files stay so calls already holding them keep their accounting.
		store := f.factory.store
		if _, _, err := store.PutHostSettings(FactoryHostSettings{
			Lanes:           1,
			ProviderBudgets: map[string]FactoryProviderBudget{"alpha": {Requests: 6}},
		}, ""); err != nil {
			t.Fatal(err)
		}
		mapping, err := f.providerSlotMapping(false)
		if err != nil || mapping["alpha"].Slots != 6 {
			t.Fatalf("lowered mapping = %+v err %v, want 6 slots", mapping, err)
		}
		for _, n := range []int{6, 7} {
			if _, err := os.Stat(filepath.Join(stateDir, providerSlotsSubpath, "alpha", "slot-"+strconv.Itoa(n)+".lock")); err != nil {
				t.Fatalf("lowering the cap removed slot file %d: %v", n, err)
			}
		}
		// Removing the cap drops the profile from the mapping but leaves the
		// lease directory in place for calls still draining.
		if _, _, err := store.PutHostSettings(FactoryHostSettings{Lanes: 1}, ""); err != nil {
			t.Fatal(err)
		}
		raw, err := f.providerBudgetEnv(false)
		if err != nil || raw != "" {
			t.Fatalf("removed cap mapping = %q err %v, want empty", raw, err)
		}
		if _, err := os.Stat(filepath.Join(stateDir, providerSlotsSubpath, "alpha")); err != nil {
			t.Fatalf("removing the cap removed the lease directory while calls may drain: %v", err)
		}
	})
}

// TestFleetProjectChildCarriesProviderBudgets pins that a project child — the
// runtime that hosts sessions on the host — is started with the daemon's
// profile-to-slot mapping.
func TestFleetProjectChildCarriesProviderBudgets(t *testing.T) {
	f, _ := providerSlotFleet(t, FactoryHostSettings{
		Lanes: 1,
		ProviderBudgets: map[string]FactoryProviderBudget{
			"alpha": {Requests: 4},
		},
	})
	root := t.TempDir()
	socket := filepath.Join(f.stateDir, "v", "child.sock")
	child, _, err := f.buildProjectChild(context.Background(), root, socket)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, kv := range child.Env {
		if strings.HasPrefix(kv, providerBudgetsEnv+"=") {
			found = true
			var decoded map[string]providerSlotBudget
			if err := json.Unmarshal([]byte(strings.TrimPrefix(kv, providerBudgetsEnv+"=")), &decoded); err != nil {
				t.Fatalf("mapping env is not JSON: %v", err)
			}
			if decoded["alpha"].Slots != 4 {
				t.Fatalf("mapping = %+v, want alpha at 4 slots", decoded)
			}
		}
	}
	if !found {
		t.Fatal("the project child environment carries no provider budget mapping")
	}
}

// TestFleetContainerConfigCarriesProviderSlots pins the workspace worker side:
// the container gets the mapping rewritten to its read-only mount path, and the
// lease root is mounted read-only.
func TestFleetContainerConfigCarriesProviderSlots(t *testing.T) {
	f, stateDir := providerSlotFleet(t, FactoryHostSettings{
		Lanes: 1,
		ProviderBudgets: map[string]FactoryProviderBudget{
			"alpha": {Requests: 3},
		},
	})
	a := Agent{ID: "a1", Project: t.TempDir(), Profile: RuntimeProfile{Image: "marshal-agent:test"}}
	cfg, err := f.containerConfigWith(a, "/usr/bin/docker", "docker", egressWiring{})
	if err != nil {
		t.Fatal(err)
	}
	raw := cfg.ExtraEnv[providerBudgetsEnv]
	if raw == "" {
		t.Fatalf("container ExtraEnv has no provider budget mapping: %+v", cfg.ExtraEnv)
	}
	var decoded map[string]providerSlotBudget
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		t.Fatalf("container mapping is not JSON: %v", err)
	}
	wantDir := filepath.Join(containerProviderSlotsDir, "alpha")
	if decoded["alpha"].Dir != wantDir || decoded["alpha"].Slots != 3 {
		t.Fatalf("container mapping = %+v, want %q at 3 slots", decoded["alpha"], wantDir)
	}
	wantMount := "type=bind,source=" + filepath.Join(stateDir, providerSlotsSubpath) +
		",target=" + containerProviderSlotsDir + ",readonly"
	mounted := false
	for _, arg := range cfg.ExtraMounts {
		if arg == wantMount {
			mounted = true
		}
	}
	if !mounted {
		t.Fatalf("container mounts = %v, want a read-only lease root mount %q", cfg.ExtraMounts, wantMount)
	}
}

// TestFleetProviderSlotMappingSharedNamespace pins the alias namespace: two
// provider profiles that name one namespace share one lease directory and one
// request cap, so their requests count against the same slots; a profile that
// names no namespace keeps its own directory.
func TestFleetProviderSlotMappingSharedNamespace(t *testing.T) {
	f, stateDir := providerSlotFleet(t, FactoryHostSettings{
		Lanes: 4,
		ProviderBudgets: map[string]FactoryProviderBudget{
			"alpha":     {Turns: 8, Requests: 3, Namespace: "shared"},
			"alpha-alt": {Turns: 4, Requests: 3, Namespace: "shared"},
			"beta":      {Turns: 2, Requests: 2},
		},
	})
	mapping, err := f.providerSlotMapping(false)
	if err != nil {
		t.Fatal(err)
	}
	wantDir := filepath.Join(stateDir, providerSlotsSubpath, "shared")
	for _, profile := range []string{"alpha", "alpha-alt"} {
		if mapping[profile].Dir != wantDir || mapping[profile].Slots != 3 {
			t.Fatalf("%s = %+v, want %q at 3 slots", profile, mapping[profile], wantDir)
		}
	}
	if got := mapping["beta"].Dir; got != filepath.Join(stateDir, providerSlotsSubpath, "beta") {
		t.Fatalf("beta dir = %q, want its own directory", got)
	}
	// One directory with one lock file per slot: the aliases share them.
	entries, err := os.ReadDir(wantDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("the shared directory holds %d entries, want 3 slot files", len(entries))
	}
	if _, err := os.Stat(filepath.Join(stateDir, providerSlotsSubpath, "alpha")); !os.IsNotExist(err) {
		t.Fatalf("the alias profile got a directory of its own: %v", err)
	}
	// A workspace container sees the shared directory at the read-only mount.
	containerMapping, err := f.providerSlotMapping(true)
	if err != nil {
		t.Fatal(err)
	}
	wantContainerDir := filepath.Join(containerProviderSlotsDir, "shared")
	for _, profile := range []string{"alpha", "alpha-alt"} {
		if containerMapping[profile].Dir != wantContainerDir {
			t.Fatalf("%s container dir = %q, want %q", profile, containerMapping[profile].Dir, wantContainerDir)
		}
	}
	// Both profiles read the same slot leases: one holder is one request in
	// flight for each alias.
	if held, ok := f.providerProfileInFlight("alpha", 3); !ok || held != 0 {
		t.Fatalf("held = %d (%v), want none held", held, ok)
	}
}
