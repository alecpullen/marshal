package daemon

// The stable service entry point of a managed daemon: a separately installed
// copy of marshal that runs the one verified pair the instance selected, and
// the offline recovery an operator runs when that pair cannot serve.
//
// A paired deployment replaces webbridge and the host marshal together, so the
// service manager must stop starting either of them directly: it starts this
// copy, which is outside the pair being replaced, and this copy decides which
// generation to exec. The decision is recorded in private local state
// (docs/daemon/durable-restart-drain.md, "Durability and failed activation"),
// so it is readable with the socket down and independent of either candidate
// binary.
//
// Two rules keep a broken activation from becoming a restart loop:
//
//   - The launch of an approved activation consumes exactly one attempt,
//     durably, before the candidate is executed.
//   - A relaunch that finds that attempt consumed and no readiness commit
//     exits successfully into operator recovery instead of trying again.

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"marshal/web/bridge/drainstate"
)

const (
	// LauncherDirName is the instance-private directory holding the stable
	// launcher: <daemon dir>/launcher.
	LauncherDirName = "launcher"
	// LauncherFileName is the launcher's own name inside that directory.
	LauncherFileName = "marshal"
	// LaunchGenerationCommand is the launcher's narrow subcommand. It is the
	// only thing this copy of marshal is installed to do, so it stays small
	// and depends on neither candidate.
	LaunchGenerationCommand = "launch-generation"
	// launchInstanceIDFile is where the bridge mints the daemon's instance
	// identity. The launcher only ever reads it: a launch must not give a
	// state directory a second identity, so the first one is minted only by
	// the operator-run adoption, and only when the directory holds none.
	launchInstanceIDFile = "instance-id"
	// instanceIDBytes is the entropy in an instance ID: 128 bits, hex encoded,
	// matching the identity the bridge mints and reads.
	instanceIDBytes = 16
	// generationDirName is drainstate's layout for a published pair,
	// <state>/gen/<pair id>. The catalog carries the directory for the pair
	// it selects and the one before it; a pair it no longer names is found
	// here and verified by digest before anything runs.
	generationDirName = "gen"
	// launcherMode is at least what the launcher is installed with: the copy
	// is the service's program, so it must be executable by its owner.
	launcherMode = 0o700
)

// LauncherDir is the instance-private directory holding the stable launcher.
func LauncherDir(dir string) string {
	return filepath.Join(dir, LauncherDirName)
}

// LauncherPath is the stable launcher the instance's unit always starts. It is
// installed once, during managed setup, and a paired update never replaces it.
func LauncherPath(dir string) string {
	return filepath.Join(LauncherDir(dir), LauncherFileName)
}

// LaunchEntry is one invocation of the stable launcher: the instance's explicit
// private state, and the service arguments the unit used to pass to webbridge.
//
// Args keeps the original program and flags verbatim, including the installed
// --marshal-bin: the entry point is what pins the generation, so the arguments
// a unit was installed with stay readable exactly as they were written.
type LaunchEntry struct {
	// Instance is the daemon this launch serves; the default instance is the
	// empty one, exactly as elsewhere in this package.
	Instance Instance
	// Dir is the instance's private daemon directory, where the launcher and
	// the service log are.
	Dir string
	// StateDir is the instance's private state directory: the drain record
	// and the generation catalog live here.
	StateDir string
	// Log is the service log a failed launch is reported in.
	Log string
	// Args are the original service arguments, program first.
	Args []string
}

// instance is the entry's instance, normalised so an entry built without one
// renders the default daemon's invocation.
func (e LaunchEntry) instance() Instance {
	if e.Instance == "" {
		return DefaultInstance
	}
	return e.Instance
}

// Argv is the argv the unit's ExecStart or ProgramArguments holds: this
// launcher, its subcommand, the instance's private state, and the original
// service arguments after `--`.
func (e LaunchEntry) Argv() []string {
	argv := []string{LauncherPath(e.Dir), "daemon", LaunchGenerationCommand}
	if !e.instance().IsDefault() {
		argv = append(argv, "--instance", e.instance().Name())
	}
	argv = append(argv, "--daemon-dir", e.Dir, "--state-dir", e.StateDir)
	if e.Log != "" {
		argv = append(argv, "--log", e.Log)
	}
	argv = append(argv, "--")
	return append(argv, e.Args...)
}

// ActivationEntry is the launch a running daemon hands a committed activation
// to: the same entry the instance's unit starts, with the Studio the daemon is
// serving pinned into the candidate's arguments.
//
// The launcher itself is what rewrites --marshal-bin to the pair's own host
// marshal (candidateArgs), so both halves of the verified pair are the ones that
// run. The Studio has no such counterpart: a staged pair lives in an
// instance-private directory that holds no Studio, so the candidate would find
// none beside itself. Pinning the origin the retiring daemon resolved is what
// keeps the retained Studio serving across the activation.
func ActivationEntry(entry LaunchEntry, studioDir string) LaunchEntry {
	entry.Args = activationArgs(entry.Args, studioDir)
	return entry
}

// PinStudioDir is args with --studio-dir pinned to studioDir when they name
// none. An argument list that already names one keeps it: that is the unit's
// own setting, and the daemon that is retiring has no better claim to it.
//
// A managed unit runs webbridge from a staged pair's private directory, which
// holds no Studio beside it, so both restarts pin the origin the retiring
// daemon resolved: the activation through the stable launcher, and the
// re-execution of a running build.
func PinStudioDir(args []string, studioDir string) []string {
	return activationArgs(args, studioDir)
}

// activationArgs is PinStudioDir: the candidate's argv with --studio-dir
// pinned to studioDir.
func activationArgs(args []string, studioDir string) []string {
	out := append([]string(nil), args...)
	if strings.TrimSpace(studioDir) == "" {
		return out
	}
	// The first argument is the program; the flags start after it.
	for i := 1; i < len(out); i++ {
		if out[i] == "--studio-dir" || strings.HasPrefix(out[i], "--studio-dir=") {
			return out
		}
	}
	return append(out, "--studio-dir", studioDir)
}

// checkState refuses an entry that cannot name the instance's private state.
func (e LaunchEntry) checkState() error {
	switch {
	case strings.TrimSpace(e.Dir) == "":
		return errors.New("launch-generation: the instance's private directory is required (--daemon-dir)")
	case strings.TrimSpace(e.StateDir) == "":
		return errors.New("launch-generation: the instance's state directory is required (--state-dir)")
	}
	return nil
}

// check is checkState plus the arguments a launch needs.
func (e LaunchEntry) check() error {
	if err := e.checkState(); err != nil {
		return err
	}
	if len(e.Args) == 0 || strings.TrimSpace(e.Args[0]) == "" {
		return errors.New("launch-generation: the service arguments to run must follow --")
	}
	return nil
}

// ParseLaunchGeneration reads the launcher's own command line: the flags before
// `--` are its state, everything after it is the service's argv, untouched. A
// leading launch-generation word is accepted, so a caller can hand it the argv
// from the subcommand on.
func ParseLaunchGeneration(args []string) (LaunchEntry, error) {
	if len(args) > 0 && args[0] == LaunchGenerationCommand {
		args = args[1:]
	}
	fs := flag.NewFlagSet("daemon launch-generation", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	name := fs.String("instance", "", "the daemon instance this launch serves")
	dir := fs.String("daemon-dir", "", "the instance's private daemon directory")
	state := fs.String("state-dir", "", "the instance's private state directory")
	logPath := fs.String("log", "", "the service log a failed launch is reported in")
	if err := fs.Parse(args); err != nil {
		return LaunchEntry{}, fmt.Errorf("marshal daemon %s: %w", LaunchGenerationCommand, err)
	}
	inst, err := ParseInstance(*name)
	if err != nil {
		return LaunchEntry{}, fmt.Errorf("marshal daemon %s: %w", LaunchGenerationCommand, err)
	}
	entry := LaunchEntry{
		Instance: inst,
		Dir:      *dir,
		StateDir: *state,
		Log:      *logPath,
		Args:     append([]string{}, fs.Args()...),
	}
	if err := entry.check(); err != nil {
		return LaunchEntry{}, err
	}
	return entry, nil
}

// ---------------------------------------------------------------------------
// the record the launcher reads
// ---------------------------------------------------------------------------

// drainRecordStore is the part of drainstate.Store the launcher and offline
// recovery use: the record, under the store's own writer lock, so the online
// coordinator and an offline recovery serialize on the same file.
type drainRecordStore interface {
	Load() (drainstate.Record, error)
	CompareAndSave(previous uint64, next drainstate.Record) error
}

// openDrainStore opens the instance's private drain record. Tests replace it to
// play the live concurrent writer a launcher can lose to.
var openDrainStore = func(dir, instanceID string) drainRecordStore {
	return drainstate.New(dir, instanceID)
}

// record is the instance's drain record, or the zero record and no store when
// the instance has none.
func (e LaunchEntry) record() (drainRecordStore, drainstate.Record, error) {
	id, err := readInstanceID(e.StateDir)
	if errors.Is(err, os.ErrNotExist) {
		// No identity means the daemon has never started here, so it cannot
		// have a drain: the service unit's own generation is what runs.
		return nil, drainstate.Record{}, nil
	}
	if err != nil {
		return nil, drainstate.Record{}, fmt.Errorf("launch-generation: %w", err)
	}
	store := openDrainStore(e.StateDir, id)
	rec, err := store.Load()
	switch {
	case errors.Is(err, drainstate.ErrNoRecord):
		return store, drainstate.Record{}, nil
	case err != nil:
		// Damage is never absence: a record this build cannot read holds the
		// launch for an operator instead of opening admission by guessing.
		return store, drainstate.Record{}, fmt.Errorf("launch-generation: the drain record needs recovery: %w", err)
	}
	return store, rec, nil
}

// readInstanceID reads the identity the bridge minted in this state directory.
func readInstanceID(stateDir string) (string, error) {
	path := filepath.Join(stateDir, launchInstanceIDFile)
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(data))
	if id == "" {
		return "", fmt.Errorf("%s does not hold an instance id", path)
	}
	for _, r := range id {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'f', r >= 'A' && r <= 'F':
		default:
			return "", fmt.Errorf("%s does not hold an instance id", path)
		}
	}
	return id, nil
}

// ensureInstanceID returns the instance identity in stateDir, minting the first
// one when the directory holds none.
//
// A first adoption migrates a unit installed by a release that predates
// instance identity: the bridge running there would mint the identity on its
// first start, and it never started with one. An absent file is therefore the
// one thing adoption may fill in; a malformed one stays a refusal, because
// minting over it would orphan every record the old identity named. The
// launcher still only reads it — this runs in the operator's install, never in
// a launch.
func ensureInstanceID(stateDir string) (string, error) {
	id, err := readInstanceID(stateDir)
	if !errors.Is(err, os.ErrNotExist) {
		return id, err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return "", fmt.Errorf("create %s: %w", stateDir, err)
	}
	fresh, err := newInstanceID()
	if err != nil {
		return "", err
	}
	// The create is atomic, as the bridge's own is: a private temporary file is
	// linked into place, so a concurrent start and this adoption agree on one
	// identity, and a reader never sees a half-written one.
	tmp, err := os.CreateTemp(stateDir, ".instance-id-")
	if err != nil {
		return "", fmt.Errorf("mint an instance id in %s: %w", stateDir, err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.WriteString(fresh + "\n"); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("mint an instance id in %s: %w", stateDir, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("mint an instance id in %s: %w", stateDir, err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("mint an instance id in %s: %w", stateDir, err)
	}
	path := filepath.Join(stateDir, launchInstanceIDFile)
	if err := os.Link(tmp.Name(), path); err != nil {
		if errors.Is(err, os.ErrExist) {
			// A concurrent start minted it first; its id is the daemon's.
			return readInstanceID(stateDir)
		}
		return "", fmt.Errorf("mint an instance id in %s: %w", stateDir, err)
	}
	return fresh, nil
}

// newInstanceID mints a fresh instance ID.
func newInstanceID() (string, error) {
	var b [instanceIDBytes]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate an instance id: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// ---------------------------------------------------------------------------
// choosing the generation
// ---------------------------------------------------------------------------

// GenerationDecision is what this launch runs: the verified pair, its private
// copies, and the candidate's arguments. Recovery means an operator has to
// choose, and nothing may be exec'd.
type GenerationDecision struct {
	Pair    drainstate.Pair
	Dir     string
	Bridge  string
	Marshal string
	Args    []string
	// Recovery is a launch that must not exec a candidate: the approved
	// activation already consumed its attempt and never reported readiness.
	Recovery bool
	// Reason is the actionable, offline sentence an operator reads in the
	// service log.
	Reason string
}

// PrepareGeneration decides which verified generation this launch runs, and
// consumes the single launch attempt of an approved activation before the
// caller execs anything. It never execs and never writes a phase that would
// open admission.
func PrepareGeneration(entry LaunchEntry) (GenerationDecision, error) {
	if err := entry.check(); err != nil {
		return GenerationDecision{}, err
	}
	catalog, err := drainstate.LoadCatalog(entry.StateDir)
	if err != nil {
		if errors.Is(err, drainstate.ErrNoCatalog) {
			return GenerationDecision{}, fmt.Errorf("launch-generation: no verified generation is staged in %s; stage a pair with `marshal daemon stage --from DIR` and adopt it with `marshal daemon install --adopt-generation`", entry.StateDir)
		}
		return GenerationDecision{}, fmt.Errorf("launch-generation: read the generation catalog: %w", err)
	}
	store, rec, err := entry.record()
	if err != nil {
		return GenerationDecision{}, err
	}
	pair, err := generationPair(entry.StateDir, catalog, rec)
	if err != nil {
		return GenerationDecision{}, err
	}
	if rec.Phase == drainstate.PhaseActivating {
		if rec.LaunchAttempt {
			return operatorRecovery(entry, store, rec, pair)
		}
		// Exactly one attempt, recorded durably before the exec. A live
		// writer that moved the record wins: this launcher no longer knows
		// which phase the activation is in, so it execs nothing.
		next := rec
		next.LaunchAttempt = true
		next.UpdatedAt = time.Now().UTC()
		next.Error = ""
		if err := store.CompareAndSave(rec.Revision, next); err != nil {
			return GenerationDecision{}, fmt.Errorf("launch-generation: consume the launch attempt: %w", err)
		}
	}
	args, err := candidateArgs(entry.Args, pair.Marshal.Path)
	if err != nil {
		return GenerationDecision{}, err
	}
	return GenerationDecision{
		Pair:    pair.Pair,
		Dir:     pair.Dir,
		Bridge:  pair.Bridge.Path,
		Marshal: pair.Marshal.Path,
		Args:    args,
	}, nil
}

// generationPair is the pair this launch runs.
//
// A drain that has not committed leaves the running generation in place: the
// staged pair is a target, not an admission. Once the phase names a target —
// activating, active, or a recovered failure — that target is what runs.
func generationPair(stateDir string, catalog drainstate.Catalog, rec drainstate.Record) (drainstate.Target, error) {
	switch rec.Phase {
	case drainstate.PhaseInstalling, drainstate.PhaseDraining, drainstate.PhaseTargetChanged,
		drainstate.PhaseWithdrawing, drainstate.PhaseWithdrawn:
		// The generation that is running is the one the catalog records as
		// active; the pair the operation names as the one it replaces is the
		// same fact, written when the request was taken. Only a catalog that
		// predates either falls back to the order pairs were staged in.
		running := catalog.Active
		if running.ID == "" {
			running = rec.Previous
		}
		if running.ID == "" {
			running = catalog.Previous.Pair
		}
		if running.ID == "" {
			running = catalog.Selected.Pair
		}
		return pairFor(stateDir, catalog, running)
	case drainstate.PhaseActivating, drainstate.PhaseActive,
		drainstate.PhaseFailed, drainstate.PhaseOverridden:
		if rec.Target.ID != "" {
			return pairFor(stateDir, catalog, rec.Target)
		}
	}
	return pairFor(stateDir, catalog, catalog.Selected.Pair)
}

// pairFor resolves a pair identity to the private copies that make it up, and
// verifies both bytes before anything is launched.
//
// The catalog's own entry is preferred, because it carries the digests and the
// directory; a pair the catalog no longer selects is expected at the
// generations directory named by its identity, and is refused rather than
// launched when it is not there. A pair staged by another release may need that
// release's restore steps, which is what the refusal says.
func pairFor(stateDir string, catalog drainstate.Catalog, pair drainstate.Pair) (drainstate.Target, error) {
	if strings.TrimSpace(pair.ID) == "" {
		return drainstate.Target{}, fmt.Errorf("launch-generation: %s holds no generation to launch; stage a pair with `marshal daemon stage --from DIR`", stateDir)
	}
	for _, target := range []drainstate.Target{catalog.Selected, catalog.Previous} {
		if target.ID == pair.ID && target.Dir != "" {
			return verifiedTarget(target)
		}
	}
	known := pair
	if known.Digest == "" && catalog.Active.ID == pair.ID {
		known = catalog.Active
	}
	if known.Digest == "" || known.HostDigest == "" {
		return drainstate.Target{}, fmt.Errorf("launch-generation: %s names pair %s but holds no verified copies of it; restore a compatible verified pair (marshal daemon stage --from DIR, then marshal daemon recover --drain ID --target PAIR_ID); a pair staged by an earlier release may need its release's restore steps", stateDir, pair.ID)
	}
	dir := filepath.Join(stateDir, generationDirName, known.ID)
	target := drainstate.Target{
		Pair: known,
		Dir:  dir,
		Marshal: drainstate.Artifact{
			Name:   drainstate.ArtifactMarshal,
			Path:   filepath.Join(dir, drainstate.ArtifactMarshal),
			Digest: known.HostDigest,
		},
		Bridge: drainstate.Artifact{
			Name:   drainstate.ArtifactWebbridge,
			Path:   filepath.Join(dir, drainstate.ArtifactWebbridge),
			Digest: known.Digest,
		},
	}
	return verifiedTarget(target)
}

// verifiedTarget checks both private copies against the pair's digests.
func verifiedTarget(target drainstate.Target) (drainstate.Target, error) {
	if err := verifyTarget(target); err != nil {
		return drainstate.Target{}, fmt.Errorf("launch-generation: %w; restore a compatible verified pair with `marshal daemon stage --from DIR`, then `marshal daemon recover --drain ID --target PAIR_ID`", err)
	}
	return target, nil
}

// verifyTarget refuses a pair whose bytes are not the ones it was staged with.
func verifyTarget(target drainstate.Target) error {
	if err := drainstate.VerifyInstalled(target.Marshal.Path, target.Marshal.Digest); err != nil {
		return err
	}
	return drainstate.VerifyInstalled(target.Bridge.Path, target.Bridge.Digest)
}

// candidateArgs is the candidate's argv: the unit's original arguments with the
// paired host marshal in place of the installed one, so both halves of the
// verified pair are the ones that run.
func candidateArgs(original []string, marshal string) ([]string, error) {
	if len(original) == 0 || strings.TrimSpace(original[0]) == "" {
		return nil, errors.New("launch-generation: the service arguments after -- must begin with the webbridge path")
	}
	args := append([]string{}, original[1:]...)
	found := false
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--marshal-bin" && i+1 < len(args):
			args[i+1], found = marshal, true
			i++
		case strings.HasPrefix(args[i], "--marshal-bin="):
			args[i], found = "--marshal-bin="+marshal, true
		}
	}
	if !found {
		args = append(args, "--marshal-bin", marshal)
	}
	return args, nil
}

// ---------------------------------------------------------------------------
// recover
// ---------------------------------------------------------------------------

// operatorRecovery is the launch of an attempt that is already consumed: no
// candidate is exec'd, admission stays closed, and the failure is recorded once
// with the log an operator needs.
func operatorRecovery(entry LaunchEntry, store drainRecordStore, rec drainstate.Record, pair drainstate.Target) (GenerationDecision, error) {
	reason := RecoveryReason(entry, rec, pair.Pair)
	if store != nil && rec.Error == "" {
		// Best effort: a live writer owns the record and is left alone, and
		// the reason below is still what the service log says.
		next := rec
		next.Error = fmt.Sprintf("the candidate for pair %s exited before it reported readiness; the launch attempt is consumed and the service log is %s", pair.ID, entry.Log)
		next.UpdatedAt = time.Now().UTC()
		_ = store.CompareAndSave(rec.Revision, next)
	}
	return GenerationDecision{
		Pair:     pair.Pair,
		Dir:      pair.Dir,
		Bridge:   pair.Bridge.Path,
		Marshal:  pair.Marshal.Path,
		Recovery: true,
		Reason:   reason,
	}, nil
}

// RecoveryReason is the offline sentence for a failed activation: what was
// attempted, what is closed, where the failure is, and the command that
// resolves it.
func RecoveryReason(entry LaunchEntry, rec drainstate.Record, pair drainstate.Pair) string {
	var b strings.Builder
	fmt.Fprintf(&b, "the launch of pair %s consumed its single launch attempt and never reported readiness, so admission stays closed", pair.ID)
	if rec.Error != "" {
		fmt.Fprintf(&b, " (recorded failure: %s)", rec.Error)
	}
	fmt.Fprintf(&b, ". The service log is %s.", entry.Log)
	drainID := rec.RequestID
	if drainID == "" {
		drainID = "ID"
	}
	fmt.Fprintf(&b, " Inspect the log, then select a verified pair: marshal daemon recover --drain %s --target PAIR_ID", drainID)
	return b.String()
}

// RecoveredActivation is what an offline recovery committed.
type RecoveredActivation struct {
	// Pair is the verified pair the instance now serves.
	Pair drainstate.Pair
	// Failed is the pair whose activation failed.
	Failed drainstate.Pair
	// Revision is the record revision the recovery committed.
	Revision uint64
}

// RecoverGeneration is `marshal daemon recover --drain ID --target PAIR_ID`: the
// explicit way back from an activation whose candidate never reported
// readiness.
//
// It handles a failed activation only — the record must hold an activating
// phase with its one attempt consumed — and it refuses any target whose two
// copies do not verify. The record's own lock serializes it with the online
// coordinator, so an offline recovery and a live daemon cannot both decide.
func RecoverGeneration(entry LaunchEntry, drainID, targetID string) (RecoveredActivation, error) {
	if err := entry.checkState(); err != nil {
		return RecoveredActivation{}, err
	}
	if strings.TrimSpace(drainID) == "" {
		return RecoveredActivation{}, errors.New("marshal daemon recover: --drain is required")
	}
	if strings.TrimSpace(targetID) == "" {
		return RecoveredActivation{}, errors.New("marshal daemon recover: --target is required")
	}
	store, rec, err := entry.record()
	if err != nil {
		return RecoveredActivation{}, fmt.Errorf("marshal daemon recover: %w", err)
	}
	if store == nil || rec.Phase == "" {
		return RecoveredActivation{}, fmt.Errorf("marshal daemon recover: %s holds no drain record; recovery handles a failed activation only", entry.StateDir)
	}
	if rec.Phase != drainstate.PhaseActivating || !rec.LaunchAttempt {
		return RecoveredActivation{}, fmt.Errorf("marshal daemon recover: recovery handles a failed activation only; the record is phase %q with launch attempt consumed %v", rec.Phase, rec.LaunchAttempt)
	}
	if rec.RequestID != "" && rec.RequestID != drainID {
		return RecoveredActivation{}, fmt.Errorf("marshal daemon recover: the record's drain is %s, not %s", rec.RequestID, drainID)
	}
	catalog, err := drainstate.LoadCatalog(entry.StateDir)
	if err != nil {
		return RecoveredActivation{}, fmt.Errorf("marshal daemon recover: read the generation catalog: %w", err)
	}
	pair, err := pairFor(entry.StateDir, catalog, drainstate.Pair{ID: targetID})
	if err != nil {
		return RecoveredActivation{}, err
	}
	next := rec
	next.Phase = drainstate.PhaseActive
	next.Target = pair.Pair
	next.LaunchAttempt = false
	next.Error = ""
	next.UpdatedAt = time.Now().UTC()
	if err := store.CompareAndSave(rec.Revision, next); err != nil {
		return RecoveredActivation{}, fmt.Errorf("marshal daemon recover: %w", err)
	}
	// The pair the operator selected is the one the instance now serves, so the
	// catalog says so too: a launch with no activation under way starts it.
	if err := drainstate.SetActive(entry.StateDir, pair.Pair); err != nil {
		return RecoveredActivation{}, fmt.Errorf("marshal daemon recover: the record selects pair %s, but the catalog could not be told: %w", pair.ID, err)
	}
	return RecoveredActivation{Pair: pair.Pair, Failed: rec.Target, Revision: rec.Revision + 1}, nil
}

// ---------------------------------------------------------------------------
// adoption
// ---------------------------------------------------------------------------

// AdoptResult is what a first adoption installed.
type AdoptResult struct {
	// Pair is the verified pair the instance was seeded with.
	Pair drainstate.Pair
	// Launcher is the stable entry point that was installed.
	Launcher string
	// Spec is the unit the operator's install then writes: the running unit's
	// own resources and service arguments, starting the launcher.
	Spec UnitSpec
}

// AdoptGeneration migrates an installed legacy unit to the stable launcher.
// find resolves the Studio beside the installed webbridge (nil resolves none);
// see UnitSpec.WithStudioDir.
//
// The resources the migration carries forward come from the unit that is
// already installed — its instance, its configuration, its collision identity,
// its service arguments and the webbridge whose directory holds the Studio —
// never from the scratch build a candidate pair was staged from. The candidate
// pair must already be staged and verified; it is seeded as the active pair so
// the launcher has exactly one verified generation to run.
func AdoptGeneration(paths Paths, legacy UnitSpec, find StudioFinder) (AdoptResult, error) {
	if legacy.Paths.Socket != "" && legacy.Paths.Socket != paths.Socket {
		return AdoptResult{}, fmt.Errorf("marshal daemon install --adopt-generation: the installed unit answers on %s, not this instance's %s; adopt it from the instance it belongs to (--instance NAME)", legacy.Paths.Socket, paths.Socket)
	}
	catalog, err := drainstate.LoadCatalog(paths.StateDir)
	if err != nil {
		if errors.Is(err, drainstate.ErrNoCatalog) {
			return AdoptResult{}, fmt.Errorf("marshal daemon install --adopt-generation: no verified pair is staged in %s; stage the candidate with `marshal daemon stage --from DIR` first, so the migration adopts a pair it can verify", paths.StateDir)
		}
		return AdoptResult{}, fmt.Errorf("marshal daemon install --adopt-generation: %w", err)
	}
	candidate := catalog.Selected
	if candidate.ID == "" || candidate.Dir == "" {
		return AdoptResult{}, fmt.Errorf("marshal daemon install --adopt-generation: the catalog in %s selects no pair; stage one with `marshal daemon stage --from DIR`", paths.StateDir)
	}
	if err := verifyTarget(candidate); err != nil {
		return AdoptResult{}, fmt.Errorf("marshal daemon install --adopt-generation: %w", err)
	}
	launcher, err := InstallLauncher(paths, candidate.Marshal.Path, candidate.Marshal.Digest)
	if err != nil {
		return AdoptResult{}, fmt.Errorf("marshal daemon install --adopt-generation: %w", err)
	}
	if err := seedActivePair(paths, candidate.Pair); err != nil {
		return AdoptResult{}, fmt.Errorf("marshal daemon install --adopt-generation: %w", err)
	}
	// The seeded pair is the generation the instance runs from now on, so the
	// catalog names it as active: it is what retention keeps and what a launch
	// with no drain under way starts.
	if err := drainstate.SetActive(paths.StateDir, candidate.Pair); err != nil {
		return AdoptResult{}, fmt.Errorf("marshal daemon install --adopt-generation: record the adopted pair as active: %w", err)
	}
	inst := paths.Instance
	if inst == "" {
		inst = legacy.instance()
	}
	// The pair's webbridge runs from the instance's private state, which holds
	// no Studio beside it, so the Studio the installed webbridge served is named
	// to the new one explicitly.
	legacy = legacy.WithStudioDir(find)
	entry := LaunchEntry{
		Instance: inst,
		Dir:      paths.Dir,
		StateDir: paths.StateDir,
		Log:      paths.Log,
		// Every argument the installed unit ran webbridge with is carried: the
		// flags the spec owns are rendered from it, in their canonical order,
		// and the rest (UnitSpec.Carried) follow unchanged and in order.
		Args: legacy.Command(),
	}
	spec := legacy.WithLaunchEntry(entry)
	spec.Instance = inst
	return AdoptResult{Pair: candidate.Pair, Launcher: launcher, Spec: spec}, nil
}

// seedActivePair records the verified pair an adoption starts from, once.
//
// It is the drain record that says which generation is active, so a launcher
// with no drain of its own runs it; a second adoption of the same pair leaves
// the record exactly as it is.
func seedActivePair(paths Paths, pair drainstate.Pair) error {
	instanceID, err := ensureInstanceID(paths.StateDir)
	if err != nil {
		return err
	}
	store := openDrainStore(paths.StateDir, instanceID)
	rec, err := store.Load()
	switch {
	case errors.Is(err, drainstate.ErrNoRecord):
		now := time.Now().UTC()
		seed := drainstate.Record{
			Phase:       drainstate.PhaseActive,
			Target:      pair,
			RequestedAt: now,
			UpdatedAt:   now,
		}
		if err := store.CompareAndSave(0, seed); err != nil {
			return fmt.Errorf("seed the verified active pair: %w", err)
		}
		return nil
	case err != nil:
		return fmt.Errorf("read the drain record: %w", err)
	case rec.Phase == drainstate.PhaseActive && rec.Target.ID == pair.ID:
		// Already adopted: the seed is idempotent.
		return nil
	default:
		return fmt.Errorf("%s already holds a drain in phase %q; finish or withdraw it before adopting the managed entry point", paths.StateDir, rec.Phase)
	}
}

// InstallLauncher installs the stable launcher from a verified copy of marshal.
//
// The launcher is a byte-for-byte copy of the candidate's marshal, so a signed
// build keeps its signature and the executable mode is preserved; it is
// published by a same-directory rename, so a service manager never starts a
// half-written program. A launcher already installed from these bytes is left
// alone: the entry point is installed once, not on every install.
func InstallLauncher(paths Paths, source, digest string) (string, error) {
	if err := executable(source); err != nil {
		return "", fmt.Errorf("the launcher's source is not executable: %w", err)
	}
	if err := drainstate.VerifyInstalled(source, digest); err != nil {
		return "", err
	}
	dest := LauncherPath(paths.Dir)
	if err := drainstate.VerifyInstalled(dest, digest); err == nil {
		return dest, nil
	}
	dir := LauncherDir(paths.Dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create %s: %w", dir, err)
	}
	in, err := os.Open(source)
	if err != nil {
		return "", fmt.Errorf("read the launcher's source: %w", err)
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return "", fmt.Errorf("read the launcher's source: %w", err)
	}
	perm := info.Mode().Perm()
	if perm&0o111 == 0 {
		perm |= launcherMode
	}
	tmp, err := os.CreateTemp(dir, ".launcher-*")
	if err != nil {
		return "", fmt.Errorf("create the launcher's temporary file: %w", err)
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		return "", fmt.Errorf("copy the launcher: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return "", fmt.Errorf("sync the launcher: %w", err)
	}
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return "", fmt.Errorf("set the launcher's mode: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("close the launcher: %w", err)
	}
	// The copy is verified before it is published, so a short read or a full
	// disk is refused rather than installed.
	if err := drainstate.VerifyInstalled(name, digest); err != nil {
		return "", err
	}
	if err := os.Rename(name, dest); err != nil {
		return "", fmt.Errorf("publish the launcher: %w", err)
	}
	if err := syncLauncherDir(dir); err != nil {
		return "", fmt.Errorf("sync %s: %w", dir, err)
	}
	return dest, nil
}

// syncLauncherDir commits the launcher's rename: the directory sync, not the
// rename, is what makes it durable.
func syncLauncherDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = d.Sync()
	closeErr := d.Close()
	if err != nil {
		return err
	}
	return closeErr
}

// ---------------------------------------------------------------------------
// running it
// ---------------------------------------------------------------------------

// generationExec replaces this process with the candidate. Tests replace it, so
// a launch is observed as a real subprocess rather than a replaced test binary.
var generationExec = func(path string, argv, env []string) error {
	return syscall.Exec(path, argv, env)
}

// ExecGeneration replaces this process with the verified candidate.
func ExecGeneration(decision GenerationDecision) error {
	if strings.TrimSpace(decision.Bridge) == "" {
		return errors.New("launch-generation: no candidate to exec")
	}
	argv := append([]string{decision.Bridge}, decision.Args...)
	return generationExec(decision.Bridge, argv, os.Environ())
}

// RunGenerationLaunch is the launcher's whole body: decide, then exec the
// verified candidate. A consumed attempt returns success without exec'ing
// anything, so neither service manager loops on a candidate that cannot serve;
// every refusal is an error and runs nothing.
func RunGenerationLaunch(entry LaunchEntry, stderr io.Writer) error {
	decision, err := PrepareGeneration(entry)
	if err != nil {
		return err
	}
	if decision.Recovery {
		if stderr != nil {
			fmt.Fprintln(stderr, decision.Reason)
		}
		return nil
	}
	if err := ExecGeneration(decision); err != nil {
		recordExecFailure(entry, decision, err)
		return fmt.Errorf("launch-generation: exec %s: %w", decision.Bridge, err)
	}
	return nil
}

// recordExecFailure writes the OS error of a failed exec into the consumed
// attempt, so a service manager relaunch reports the reason instead of guessing.
func recordExecFailure(entry LaunchEntry, decision GenerationDecision, execErr error) {
	store, rec, err := entry.record()
	if err != nil || store == nil || rec.Phase != drainstate.PhaseActivating {
		return
	}
	next := rec
	next.Error = fmt.Sprintf("exec %s: %v", decision.Bridge, execErr)
	next.UpdatedAt = time.Now().UTC()
	_ = store.CompareAndSave(rec.Revision, next)
}
