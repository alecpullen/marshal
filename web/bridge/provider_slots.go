package bridge

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Provider request slots (factory provider pools design, task 2).
//
// A host's factory settings may cap a provider profile's in-flight inference
// requests. The cap is enforced beneath every caller by the provider transport
// (internal/llm/provider), through flock-backed slot leases that the profile's
// runtime processes share. The daemon owns the lease directory in its private
// state and passes the operator-controlled profile-to-slot mapping to every
// runtime it starts: a project child on the host, and a workspace worker's
// container, which sees the same lease files on a read-only mount.
//
// web/ is standard-library only, so the environment variable name and the
// mapping's JSON shape are restated here rather than imported from
// internal/llm/provider.

const (
	// providerBudgetsEnv names the variable the profile-to-slot mapping travels
	// in.
	providerBudgetsEnv = "MARSHAL_PROVIDER_BUDGETS"
	// providerSlotsSubpath is the daemon-state subpath holding one lease
	// directory per capped profile.
	providerSlotsSubpath = "provider-slots"
	// containerProviderSlotsDir is where the lease directories mount, read-only,
	// inside a workspace container.
	containerProviderSlotsDir = "/run/marshal/provider-slots"
)

// providerSlotBudget is one capped profile's lease namespace as the runtime
// mapping carries it: the directory holding the slot lock files and how many
// requests may be in flight at once.
type providerSlotBudget struct {
	Dir   string `json:"dir"`
	Slots int    `json:"slots"`
}

// providerProfileInFlight reports how many inference requests one capped
// provider profile holds now, read from the shared request-slot lease state
// rather than inferred from turns: each slot is probed with the same
// non-blocking advisory lease the provider transport takes, so a slot another
// holder has is counted and the probe leaves no reservation of its own. The
// second result is false when the lease state cannot be read here, so an
// unknown count is never reported as zero.
func (f *Fleet) providerProfileInFlight(profile string, slots int) (int, bool) {
	if f == nil || f.stateDir == "" || slots <= 0 || !providerSlotLockingSupported() {
		return 0, false
	}
	namespace := ""
	if budgets := f.hostProviderBudgets(); budgets != nil {
		namespace = budgets[profile].Namespace
	}
	dir := filepath.Join(f.stateDir, providerSlotsSubpath, providerSlotDirName(providerSlotNamespace(profile, namespace)))
	held := 0
	for n := 0; n < slots; n++ {
		taken, err := probeProviderSlot(filepath.Join(dir, fmt.Sprintf("slot-%d.lock", n)))
		if err != nil {
			return 0, false
		}
		if taken {
			held++
		}
	}
	return held, true
}

// hostProviderBudgets reads the host's provider budgets from the factory
// settings the daemon holds. No controller, no store, or unreadable settings
// name no budgets.
func (f *Fleet) hostProviderBudgets() map[string]FactoryProviderBudget {
	if f == nil || f.factory == nil || f.factory.store == nil {
		return nil
	}
	settings, _, err := f.factory.store.HostSettings()
	if err != nil {
		return nil
	}
	return settings.ProviderBudgets
}

// providerSlotMapping builds the profile-to-slot mapping for the runtimes this
// daemon starts and prepares each capped profile's lease directory: the
// directory and one lock file per slot are created on the host (O_CREATE,
// never recreated), so their inodes stay stable across a daemon restart and a
// workspace container can open them on a read-only mount.
//
// containerized rewrites each directory to the path the container sees the
// lease root at. Lowering a cap leaves the higher-numbered lock files in place,
// so calls already holding them keep their accounting until they drain; a
// removal leaves the directory in place for the same reason.
func (f *Fleet) providerSlotMapping(containerized bool) (map[string]providerSlotBudget, error) {
	budgets := f.hostProviderBudgets()
	if len(budgets) == 0 {
		return nil, nil
	}
	root := filepath.Join(f.stateDir, providerSlotsSubpath)
	out := make(map[string]providerSlotBudget)
	for profile, budget := range budgets {
		if budget.Requests <= 0 {
			continue
		}
		name := providerSlotDirName(providerSlotNamespace(profile, budget.Namespace))
		dir := filepath.Join(root, name)
		if err := ensureProviderSlotDir(dir, budget.Requests); err != nil {
			return nil, err
		}
		target := dir
		if containerized {
			target = filepath.Join(containerProviderSlotsDir, name)
		}
		out[profile] = providerSlotBudget{Dir: target, Slots: budget.Requests}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// providerBudgetEnv renders the mapping for a runtime's environment, or "" when
// no profile is capped.
func (f *Fleet) providerBudgetEnv(containerized bool) (string, error) {
	mapping, err := f.providerSlotMapping(containerized)
	if err != nil || len(mapping) == 0 {
		return "", err
	}
	raw, err := json.Marshal(mapping)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// withProviderBudgets returns env with the daemon's profile-to-slot mapping
// set, replacing any value the environment already carried. A daemon with no
// capped profile returns env unchanged.
func (f *Fleet) withProviderBudgets(env []string) ([]string, error) {
	raw, err := f.providerBudgetEnv(false)
	if err != nil {
		return nil, err
	}
	if raw == "" {
		return env, nil
	}
	if env == nil {
		env = os.Environ()
	}
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if len(kv) > len(providerBudgetsEnv) && kv[:len(providerBudgetsEnv)+1] == providerBudgetsEnv+"=" {
			continue
		}
		out = append(out, kv)
	}
	return append(out, providerBudgetsEnv+"="+raw), nil
}

// ensureProviderSlotDir creates a capped profile's lease directory and one lock
// file per slot. An existing file is opened, never replaced, so its inode stays
// the one every runtime locks.
func ensureProviderSlotDir(dir string, slots int) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("bridge: provider slot directory: %w", err)
	}
	for n := 0; n < slots; n++ {
		path := filepath.Join(dir, fmt.Sprintf("slot-%d.lock", n))
		file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return fmt.Errorf("bridge: provider slot file: %w", err)
		}
		if err := file.Close(); err != nil {
			return err
		}
	}
	return nil
}

// providerSlotNamespace is the request-slot namespace a profile's budget
// resolves to: the namespace it names, or the profile's own name when it names
// none. Profiles that resolve to one namespace are aliases of one provider
// account: they share one lease directory and its request cap (validation
// requires the same request limit), so their in-flight requests count against
// the same slots.
func providerSlotNamespace(profile, namespace string) string {
	if namespace != "" {
		return namespace
	}
	return profile
}

// providerSlotDirName names a profile's lease directory within the lease root.
// A profile name already safe as one path component keeps its spelling; any
// other is hashed, so no profile name can leave the lease root.
func providerSlotDirName(profile string) string {
	safe := profile != "" && profile != "." && profile != ".."
	for _, r := range profile {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			safe = false
			break
		}
	}
	if safe {
		return profile
	}
	sum := sha256.Sum256([]byte(profile))
	return "p-" + hex.EncodeToString(sum[:8])
}
