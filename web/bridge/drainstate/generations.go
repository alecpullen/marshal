package drainstate

// Staging: the pair of executables a deployment activates, made immutable
// before anything is asked of the running daemon.
//
// The design's rule is that a build is pinned by its contents, never by the path
// it was built at (docs/daemon/durable-restart-drain.md, "Durability and failed
// activation"): "Rechecking a version string or executing a mutable path after
// hashing it would leave a race." So staging copies exactly the two artifacts
// into a private directory, verifies the copies themselves with a bounded
// --version, publishes them with one rename, and records the pair the launch
// will use in a catalog beside the drain record.
//
// A pair is these two files and nothing else. Assets, symlinks and scratch files
// in the build directory are not copied, so replacing or removing them cannot
// change what a staged generation launches. Existing containers keep their image
// identity: staging names executables, and claims no image.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The two artifacts one pair is made of, as they are named in a build directory
// and in the pair's private directory.
const (
	// ArtifactMarshal is the host marshal executable the daemon runs its
	// children from.
	ArtifactMarshal = "marshal"
	// ArtifactWebbridge is the bridge the service manager starts.
	ArtifactWebbridge = "webbridge"
)

// CatalogSchema is the catalog format this package reads and writes, on the same
// terms as SchemaVersion for the drain record: an unknown version is a recovery
// error, never a guess.
const CatalogSchema = 1

const (
	// generationDirName holds one directory per staged pair, named by pair ID.
	generationDirName = "gen"
	// catalogFileName is the durable selection inside the state directory.
	catalogFileName = "generations.json"
	// stagePrefix names a pair's scratch directory. A publish renames it away,
	// so anything left under this prefix is an interrupted attempt.
	stagePrefix = ".stage-"
	// catalogLockInstance is the instance name the catalog's selection lock is
	// taken under. Selection serializes on the journal's own lock so a staging
	// and a drain-record write cannot interleave; naming the catalog a
	// reserved instance reuses that lock file rather than inventing a second
	// lock. A real instance of this name would share the lock file, which only
	// makes the two writers take turns — it never shares the record.
	catalogLockInstance = "generations"
	// versionTimeout bounds a staged copy's --version. A build that hangs, or
	// that this machine cannot execute at all, is not a target.
	versionTimeout = 10 * time.Second
	// versionBusyGrace bounds the retry of a probe the kernel refused because a
	// copy was still reported busy: two staging attempts running at once can
	// fork around each other's write, and that is a transient race rather than
	// a bad build. It fits inside versionTimeout.
	versionBusyGrace = 2 * time.Second
	versionBusyPoll  = 10 * time.Millisecond
	// controlLineWord is the first word of the --version line that names the
	// daemon–agent control level a build speaks (fast restart, R3), and
	// controlAcceptsWord the word a daemon puts before the oldest agent level it
	// drives: `acp-control 1 (accepts 1)`.
	//
	// They are literals rather than shared constants because everything under
	// web/ is standard-library only and may not import internal/acpwire, which
	// declares the agent side; TestControlLevelsMatchAcrossTheBoundary, outside
	// web/, holds the two declarations and this line's shape together.
	controlLineWord    = "acp-control"
	controlAcceptsWord = "accepts"
)

// ErrTargetChanged means the bytes at a path are no longer the ones an
// operation recorded. It is the typed refusal a waiting drain needs: the design
// holds the request at target_changed for an explicit retarget or withdrawal,
// and never silently retargets. Recording that phase in the journal is the
// coordinator's job; this package only reports the mismatch.
var ErrTargetChanged = errors.New("drainstate: the target changed on disk")

// ErrNoCatalog means this state directory has no staged pair yet. It is
// absence, not damage: a daemon that has never staged anything is idle, and a
// catalog that exists but cannot be read is ErrRecovery.
var ErrNoCatalog = errors.New("drainstate: no generation catalog")

// Artifact is one executable inside a pair: where its private copy is, what it
// hashes to, and what it says it is.
type Artifact struct {
	// Name is ArtifactMarshal or ArtifactWebbridge.
	Name string `json:"name"`
	// Path is the private copy that will be launched, never the build path.
	Path string `json:"path"`
	// Digest is "sha256:<hex>" over the copy's bytes.
	Digest string `json:"digest"`
	// Version is the version word the copy reported from --version. It is
	// carried for display: identity is the digest.
	Version string `json:"version"`
	// ControlLevel is the daemon–agent control protocol level the copy reported
	// on its --version `acp-control` line (fast restart, R3), and
	// AcceptsControlLevel the oldest agent level it said it drives. Both are
	// zero for a build that names no level, which is how a pair staged before
	// the levels existed reads — and it is read as "cannot hand over", never as
	// compatible.
	ControlLevel        int `json:"controlLevel,omitempty"`
	AcceptsControlLevel int `json:"acceptsControlLevel,omitempty"`
	// Size is the copy's size in bytes.
	Size int64 `json:"size"`
}

// Target is one staged pair: the immutable copy a launch may use.
//
// The embedded Pair is what a drain record records as its target, so the two
// agree by construction: ID is derived from both labeled content digests, Digest
// is webbridge's and HostDigest is marshal's.
type Target struct {
	Pair
	// Dir is the pair's private directory. It is inside the instance's state
	// directory, on the same filesystem as the scratch directory it was
	// published from.
	Dir string `json:"dir"`
	// Source is the resolved build directory the pair was staged from. It is
	// kept for checking that the build did not change under a waiting
	// operation; nothing is ever launched from it.
	Source string `json:"source"`
	// Marshal and Bridge are the two copies of this pair.
	Marshal Artifact `json:"marshal"`
	Bridge  Artifact `json:"bridge"`
}

// Catalog is the durable selection: which staged pair a launch uses, which one
// it replaced, and which pair is currently running.
//
// It is written under the journal lock and replaced atomically, so an offline
// reader — the launcher, or `marshal daemon status` with the socket down — sees
// one complete selection rather than a half-written one.
type Catalog struct {
	Schema   int    `json:"schema"`
	Revision uint64 `json:"revision"`
	// Selected is the pair the next activation launches.
	Selected Target `json:"selected,omitzero"`
	// Previous is the pair that was selected before it, kept as the generation
	// to fall back to while Selected has not been activated.
	Previous Target `json:"previous,omitzero"`
	// Active is the pair an activation last committed. Until one has, the
	// instance runs whatever its service unit names.
	Active Pair `json:"active,omitzero"`
}

// StagePair copies exactly marshal and webbridge out of source into a private
// directory under dir, verifies both copies with a bounded --version, publishes
// them, and makes the pair dir's current selection.
//
// A failed copy, a copy that cannot run, or a copy whose bytes change before it
// is published leaves the previously selected pair selected and its copies
// untouched: a staging that did not verify everything is never a target.
//
// The returned Target's paths are the private copies. Nothing it names outside
// Dir is used again, so replacing the build directory afterwards cannot change
// what is launched.
func StagePair(dir, source string) (Target, error) {
	root, err := privateStateDir(dir)
	if err != nil {
		return Target{}, err
	}
	src, err := buildSourceDir(source)
	if err != nil {
		return Target{}, err
	}
	gens := filepath.Join(root, generationDirName)
	if err := os.MkdirAll(gens, 0o700); err != nil {
		return Target{}, fmt.Errorf("drainstate: create the generations directory: %w", err)
	}

	// Copy and verify outside the lock: hashing two executables and running
	// them is the slow part, and it must not hold up a drain record's write.
	scratch, err := os.MkdirTemp(gens, stagePrefix)
	if err != nil {
		return Target{}, fmt.Errorf("drainstate: create a staging directory: %w", err)
	}
	// A published pair was renamed away, so this only removes an attempt that
	// did not get that far. A half-copied pair must never survive.
	defer os.RemoveAll(scratch)

	marshal, err := stageArtifact(scratch, src, ArtifactMarshal)
	if err != nil {
		return Target{}, err
	}
	bridge, err := stageArtifact(scratch, src, ArtifactWebbridge)
	if err != nil {
		return Target{}, err
	}

	target := Target{
		Pair: Pair{
			ID:         pairID(marshal.Digest, bridge.Digest),
			Version:    pairVersion(marshal.Version, bridge.Version),
			Digest:     bridge.Digest,
			HostDigest: marshal.Digest,
			// The hand-over decision is about the bridge that comes next and the
			// agents it may have to drive, so the pair carries the bridge's two
			// levels: what it speaks, and the oldest agent level it accepts
			// (fast restart, R3). The marshal artifact's own level travels with
			// the artifact and with each agent's record; it is not the pair's.
			ControlLevel:        bridge.ControlLevel,
			AcceptsControlLevel: bridge.AcceptsControlLevel,
		},
		Dir:     filepath.Join(gens, pairID(marshal.Digest, bridge.Digest)),
		Source:  src,
		Marshal: marshal,
		Bridge:  bridge,
	}
	target.Marshal.Path = filepath.Join(target.Dir, ArtifactMarshal)
	target.Bridge.Path = filepath.Join(target.Dir, ArtifactWebbridge)

	// Selection is one serialized transition, under the lock the drain record
	// itself uses.
	release, err := New(root, catalogLockInstance).acquire()
	if err != nil {
		return Target{}, err
	}
	defer release()

	current, err := loadCatalogAt(root)
	if err != nil && !errors.Is(err, ErrNoCatalog) {
		return Target{}, err
	}

	if err := publish(scratch, target.Dir); err != nil {
		return Target{}, err
	}
	// The catalog must name the pair that is really on disk, so both copies are
	// read back after the rename: the bytes selected here are the bytes a
	// launch gets.
	for _, a := range []Artifact{target.Marshal, target.Bridge} {
		if err := VerifyInstalled(a.Path, a.Digest); err != nil {
			return Target{}, err
		}
	}

	next := Catalog{
		// This is the durable copy of the selection: it is written before the
		// caller is told the pair is staged.
		Selected: target,
		Previous: current.Selected,
		Active:   current.Active,
	}
	if current.Selected.ID == target.ID {
		// Staging the pair that is already selected changes nothing about what
		// is selected, so it must not change what came before it. Without this,
		// a second `daemon stage` of identical bytes made the pair its own
		// predecessor, and the generation the running daemon was launched from
		// stopped being named by the catalog at all.
		next.Previous = current.Previous
	}
	previous := uint64(0)
	if !errors.Is(err, ErrNoCatalog) {
		previous = current.Revision
	}
	if err := saveCatalog(root, previous, next); err != nil {
		return Target{}, err
	}
	// Compare against the staged selection again at commit: if the journal no
	// longer names this pair, the stage did not commit and the caller must not
	// treat it as a target.
	committed, err := loadCatalogAt(root)
	if err != nil {
		return Target{}, err
	}
	if committed.Selected.ID != target.ID {
		return Target{}, fmt.Errorf("%w: catalog selects %q after staging %q", ErrRevisionConflict, committed.Selected.ID, target.ID)
	}

	// Nothing is removed here. A staging cannot know which generation the
	// running daemon was launched from, or which one a failed activation has to
	// recover to, and a generation deleted under a process leaves it running a
	// binary no restart can launch again. Superseded generations are pruned by
	// PruneGenerations, once a new generation has reported readiness.
	return target, nil
}

// LoadCatalog returns the selection this state directory holds. Absence is
// ErrNoCatalog; a catalog this build cannot read is ErrRecovery, so damage is
// never mistaken for "nothing staged".
func LoadCatalog(dir string) (Catalog, error) {
	root, err := privateStateDir(dir)
	if err != nil {
		return Catalog{}, err
	}
	return loadCatalogAt(root)
}

// VerifySource checks that source, the build directory the pair was staged
// from, does not now hold a different build, and reports ErrTargetChanged naming
// the artifact that differs.
//
// This is the check a waiting drain makes before it commits an activation: a
// second build appearing at the installed path puts the request on hold for an
// explicit retarget or withdrawal. It is not permission to launch the new
// build; it only refuses the old one.
//
// Only a build that exists with other bytes is a change. A directory or an
// artifact that is simply gone is not a different build: nothing was launched
// from it, the private copies are what a launch runs and are verified by digest
// on their own, and a deploy helper that builds into a scratch directory and
// removes it on exit has not appeared as anything. A source that cannot be read
// for any other reason is still refused, because what it holds is then unknown.
func (t Target) VerifySource(source string) error {
	src, err := buildSourceDir(source)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, artifact := range []Artifact{t.Marshal, t.Bridge} {
		path := filepath.Join(src, artifact.Name)
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err := VerifyInstalled(path, artifact.Digest); err != nil {
			return err
		}
	}
	return nil
}

// VerifyInstalled refuses when path no longer carries digest.
//
// It is the same refusal for the build directory an operation was staged from
// and for a managed installation location the running service was started from:
// during a drain, a replaced executable at either is a changed target, never a
// silent retarget.
func VerifyInstalled(path, digest string) error {
	copied, err := digestFile(path)
	if err != nil {
		return fmt.Errorf("%w: %s: %w", ErrTargetChanged, path, err)
	}
	if copied != digest {
		return fmt.Errorf("%w: %s carries %s, want %s", ErrTargetChanged, path, copied, digest)
	}
	return nil
}

// ---------------------------------------------------------------------------
// paths
// ---------------------------------------------------------------------------

// privateStateDir is the instance's state directory with links resolved and
// made absolute.
//
// A state directory reached through a link stages into the directory the link
// names: the published copies and the catalog then live where an offline reader
// looks, the rename stays on one filesystem, and no component of a launched path
// is a link that could be repointed.
func privateStateDir(dir string) (string, error) {
	if dir == "" {
		return "", errors.New("drainstate: staging needs the instance's state directory")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("drainstate: resolve the state directory: %w", err)
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return "", fmt.Errorf("drainstate: create the state directory: %w", err)
	}
	// Resolved after creation, since a link can only be followed once it exists.
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	return abs, nil
}

// buildSourceDir is the build directory a pair is staged from, resolved and
// checked to be a directory.
func buildSourceDir(source string) (string, error) {
	if source == "" {
		return "", errors.New("drainstate: staging needs a build directory")
	}
	abs, err := filepath.Abs(source)
	if err != nil {
		return "", fmt.Errorf("drainstate: resolve the build directory: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("drainstate: resolve the build directory: %w", err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("drainstate: read the build directory: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("drainstate: %s is not a build directory", resolved)
	}
	return resolved, nil
}

// catalogPath is the catalog file inside a resolved state directory.
func catalogPath(root string) string {
	return filepath.Join(root, catalogFileName)
}

// ---------------------------------------------------------------------------
// one artifact
// ---------------------------------------------------------------------------

// stageArtifact copies one executable into scratch and verifies the copy.
func stageArtifact(scratch, src, name string) (Artifact, error) {
	artifact, err := copyArtifact(scratch, src, name)
	if err != nil {
		return Artifact{}, err
	}
	probe, err := probeVersion(artifact.Path)
	if err != nil {
		return Artifact{}, fmt.Errorf("drainstate: stage %s: %w", name, err)
	}
	artifact.Version = probe.Version
	artifact.ControlLevel = probe.ControlLevel
	artifact.AcceptsControlLevel = probe.AcceptsControlLevel
	return artifact, nil
}

// copyArtifact copies exactly one artifact, following a link to the bytes it
// names and preserving the mode it was built with — the service manager runs the
// copy, and on a signed build the signature is part of the bytes copied.
func copyArtifact(dir, src, name string) (Artifact, error) {
	in, err := os.Open(filepath.Join(src, name))
	if err != nil {
		return Artifact{}, fmt.Errorf("drainstate: stage %s: %w", name, err)
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return Artifact{}, fmt.Errorf("drainstate: stage %s: %w", name, err)
	}
	if !info.Mode().IsRegular() {
		return Artifact{}, fmt.Errorf("drainstate: stage %s: %s is not a regular file", name, filepath.Join(src, name))
	}

	path := filepath.Join(dir, name)
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
	if err != nil {
		return Artifact{}, fmt.Errorf("drainstate: stage %s: %w", name, err)
	}
	// The digest is taken over the bytes written, so it names the copy rather
	// than a path that could change between hashing and copying.
	sum := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(out, sum), in)
	if copyErr == nil {
		copyErr = out.Sync()
	}
	if copyErr == nil {
		// OpenFile's mode is masked by the umask, and a non-executable copy is
		// not a target: the mode is set explicitly.
		copyErr = out.Chmod(info.Mode().Perm())
	}
	closeErr := out.Close()
	if copyErr != nil {
		return Artifact{}, fmt.Errorf("drainstate: stage %s: %w", name, copyErr)
	}
	if closeErr != nil {
		return Artifact{}, fmt.Errorf("drainstate: stage %s: %w", name, closeErr)
	}
	return Artifact{
		Name:   name,
		Path:   path,
		Digest: labelDigest(sum.Sum(nil)),
		Size:   written,
	}, nil
}

// versionProbe is what one staged copy reported from its bounded --version: the
// version word every reader already knew, and the daemon–agent control levels
// the build named on its acp-control line (fast restart, R3).
//
// A build that names no level — one staged before the line existed — reports
// zero for both, and zero is never read as "compatible": a hand-over needs a
// level it can compare, so a pair that names none takes the full drain.
type versionProbe struct {
	Version             string
	ControlLevel        int
	AcceptsControlLevel int
}

// probeVersion runs one staged copy with a bounded --version: a copy that cannot
// run at all — the wrong architecture, a truncated build — and one that hangs are
// both refused here rather than by a service manager start later.
func probeVersion(path string) (versionProbe, error) {
	ctx, cancel := context.WithTimeout(context.Background(), versionTimeout)
	defer cancel()
	// A copy can be reported busy while another staging in this process forks
	// around its write: the kernel refuses to execute a file that has an open
	// writer. That is a transient race between two attempts, not a bad build, so
	// it is retried for a bounded moment and refused only if it persists.
	// versionBusy names that refusal where the system has one (versionbusy_unix.go)
	// and never recognises it where it does not.
	deadline := time.Now().Add(versionBusyGrace)
	for {
		version, err := runVersion(ctx, path)
		if err == nil || !versionBusy(err) || ctx.Err() != nil || time.Now().After(deadline) {
			return version, err
		}
		time.Sleep(versionBusyPoll)
	}
}

// runVersion is one bounded --version run of a staged copy.
func runVersion(ctx context.Context, path string) (versionProbe, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, path, "--version")
	// Separate streams and no stdin: a probe must not wait for input, and a
	// failure's reason is on stderr.
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return versionProbe{}, fmt.Errorf("%s did not answer --version within %s", path, versionTimeout)
	}
	if err != nil {
		if line := firstLine(stderr.String()); line != "" {
			return versionProbe{}, fmt.Errorf("%s --version: %w: %s", path, err, line)
		}
		return versionProbe{}, fmt.Errorf("%s --version: %w", path, err)
	}
	version := versionWord(stdout.String())
	if version == "" {
		return versionProbe{}, fmt.Errorf("%s --version printed nothing", path)
	}
	level, accepts := controlLevels(stdout.String())
	return versionProbe{Version: version, ControlLevel: level, AcceptsControlLevel: accepts}, nil
}

// controlLevels reads the daemon–agent control levels a --version banner names,
// and reports zero for each one it does not name.
//
// The line is `acp-control <level> (accepts <lowest>)` from a daemon, which
// speaks a level and drives agents back to another; and `acp-control <level>`
// from an agent, which only speaks one. A line this build cannot parse is read
// as no level at all rather than as level zero on one side: an unreadable claim
// is not a compatible one, and the caller's fallback — the full drain — is the
// safe reading of silence.
func controlLevels(stdout string) (level, accepts int) {
	for _, line := range strings.Split(stdout, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 2 || fields[0] != controlLineWord {
			continue
		}
		n, err := strconv.Atoi(fields[1])
		if err != nil || n < 0 {
			return 0, 0
		}
		level = n
		// The daemon's line continues `(accepts <lowest>)`: the parenthesis
		// travels with the word, and the closing one with the number.
		if len(fields) >= 3 {
			if len(fields) != 4 || fields[2] != "("+controlAcceptsWord {
				return 0, 0
			}
			lowest := strings.TrimSuffix(fields[3], ")")
			m, merr := strconv.Atoi(lowest)
			if merr != nil || m < 0 {
				return 0, 0
			}
			accepts = m
		}
		return level, accepts
	}
	return 0, 0
}

// versionWord is the version a banner names: the second word of its first line,
// which is where `marshal <version> (...)` and `webbridge <version> (...)` both
// put it, and the whole line for a build that prints only a version.
func versionWord(stdout string) string {
	line := firstLine(stdout)
	if fields := strings.Fields(line); len(fields) >= 2 {
		return fields[1]
	}
	return line
}

// firstLine is the first non-empty line of s, trimmed.
func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if trimmed := strings.TrimSpace(strings.TrimSuffix(line, "\r")); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// pairID is the pair's identity: a digest over both content digests with the
// artifact each one belongs to.
//
// The labels are part of the hash, so swapping the two digests is a different
// pair, and the same two builds are one pair wherever they were staged from or
// whatever they call their version.
func pairID(hostDigest, bridgeDigest string) string {
	sum := sha256.New()
	fmt.Fprintf(sum, "%s\x00%s\n%s\x00%s\n", ArtifactMarshal, hostDigest, ArtifactWebbridge, bridgeDigest)
	return labelDigest(sum.Sum(nil))
}

// pairVersion is what the pair reports when both artifacts name the same
// version, and both named versions otherwise: a pair is not one build's version.
func pairVersion(host, bridge string) string {
	if host == bridge {
		return host
	}
	return fmt.Sprintf("%s %s, %s %s", ArtifactMarshal, host, ArtifactWebbridge, bridge)
}

// labelDigest renders a sha256 sum the way every digest in this package is
// written.
func labelDigest(sum []byte) string {
	return "sha256:" + hex.EncodeToString(sum)
}

// digestFile is the labeled digest of a file's bytes.
func digestFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, f); err != nil {
		return "", err
	}
	return labelDigest(sum.Sum(nil)), nil
}

// ---------------------------------------------------------------------------
// publishing
// ---------------------------------------------------------------------------

// publish moves a verified scratch directory to the pair's name.
//
// The rename is within one filesystem by construction — the scratch directory is
// created inside the generations directory — and the directory sync commits it,
// so a pair is either at its final name complete or not there at all. A pair
// already published under that name is the same bytes, because the name is the
// content: two attempts at one build converge on one directory.
func publish(scratch, dest string) error {
	// The scratch directory's own entries are committed before it is renamed,
	// so the published directory is durable as a whole.
	if err := syncDir(scratch); err != nil {
		return fmt.Errorf("drainstate: sync the staging directory: %w", err)
	}
	if _, err := os.Lstat(dest); err == nil {
		return os.RemoveAll(scratch)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("drainstate: read the pair directory: %w", err)
	}
	if err := os.Rename(scratch, dest); err != nil {
		return fmt.Errorf("drainstate: publish the pair: %w", err)
	}
	if err := syncDir(filepath.Dir(dest)); err != nil {
		return fmt.Errorf("drainstate: sync the generations directory: %w", err)
	}
	return nil
}

// PruneGenerations removes the pair directories nothing needs any more, and
// reports what it could not remove. Run it only after a new generation has
// reported readiness: before that, the generation the daemon is running and the
// one a failed activation recovers to are both still in use.
//
// What stays is the catalog's selection, the pair it replaced and the pair it
// records as active, plus every pair ID in keep. The caller names the rest of
// what is in use: the drain record's target and previous pair, and the
// generation its own executable was launched from. A scratch directory belongs
// to a staging that is still running, in this process or a peer, and is never
// touched.
func PruneGenerations(dir string, keep ...string) error {
	root, err := privateStateDir(dir)
	if err != nil {
		return err
	}
	// Under the same lock a staging publishes and selects under, so a pair that
	// is published but not yet selected cannot be removed between the two.
	release, err := New(root, catalogLockInstance).acquire()
	if err != nil {
		return err
	}
	defer release()
	cat, err := loadCatalogAt(root)
	if err != nil {
		if errors.Is(err, ErrNoCatalog) {
			return nil
		}
		return err
	}
	retain := map[string]bool{}
	for _, id := range append([]string{cat.Selected.ID, cat.Previous.ID, cat.Active.ID}, keep...) {
		if id != "" {
			retain[id] = true
		}
	}
	gens := filepath.Join(root, generationDirName)
	entries, err := os.ReadDir(gens)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("drainstate: read the generations directory: %w", err)
	}
	var failed []error
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), stagePrefix) || retain[entry.Name()] {
			continue
		}
		if err := os.RemoveAll(filepath.Join(gens, entry.Name())); err != nil {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

// SetActive records pair as the generation this instance is running: the one a
// launch with no activation under way starts, and the one retention keeps.
//
// It is written at the two moments a generation is known to be running — a first
// adoption that seeds one, and the readiness report of an activation — so the
// catalog's Active is a fact the daemon recorded rather than something a reader
// infers from the order pairs were staged in. A catalog with no selection yet
// has nothing to record it beside, and is left alone.
func SetActive(dir string, pair Pair) error {
	if pair.ID == "" {
		return errors.New("drainstate: the active pair needs an identity")
	}
	root, err := privateStateDir(dir)
	if err != nil {
		return err
	}
	release, err := New(root, catalogLockInstance).acquire()
	if err != nil {
		return err
	}
	defer release()
	cat, err := loadCatalogAt(root)
	if err != nil {
		if errors.Is(err, ErrNoCatalog) {
			return nil
		}
		return err
	}
	if cat.Active == pair {
		return nil
	}
	revision := cat.Revision
	cat.Active = pair
	return saveCatalog(root, revision, cat)
}

// PairOfExecutable names the generation an executable was launched from: the
// pair under <dir>/gen/<id> that holds it. It reports false for an executable
// anywhere else — an installed path, a build directory — and for a directory
// whose two copies do not hash to the identity it is named by, because a
// generation that cannot be shown to be the pair it claims to be is not one a
// caller may protect or record.
func PairOfExecutable(dir, exe string) (Pair, bool) {
	root, err := privateStateDir(dir)
	if err != nil || exe == "" {
		return Pair{}, false
	}
	resolved, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return Pair{}, false
	}
	genDir := filepath.Dir(resolved)
	if filepath.Dir(genDir) != filepath.Join(root, generationDirName) {
		return Pair{}, false
	}
	host, err := digestFile(filepath.Join(genDir, ArtifactMarshal))
	if err != nil {
		return Pair{}, false
	}
	bridge, err := digestFile(filepath.Join(genDir, ArtifactWebbridge))
	if err != nil {
		return Pair{}, false
	}
	id := pairID(host, bridge)
	if id != filepath.Base(genDir) {
		return Pair{}, false
	}
	pair := Pair{ID: id, Digest: bridge, HostDigest: host}
	// The catalog knows the version the copies reported when they were staged.
	if cat, err := loadCatalogAt(root); err == nil {
		for _, t := range []Target{cat.Selected, cat.Previous} {
			if t.ID == id {
				pair.Version = t.Version
			}
		}
	}
	return pair, true
}

// ---------------------------------------------------------------------------
// the catalog
// ---------------------------------------------------------------------------

// loadCatalogAt reads the catalog in a resolved state directory.
func loadCatalogAt(root string) (Catalog, error) {
	data, err := os.ReadFile(catalogPath(root))
	switch {
	case errors.Is(err, os.ErrNotExist):
		return Catalog{}, ErrNoCatalog
	case err != nil:
		return Catalog{}, fmt.Errorf("%w: read %s: %w", ErrRecovery, catalogPath(root), err)
	}
	var cat Catalog
	if err := json.Unmarshal(data, &cat); err != nil {
		return Catalog{}, fmt.Errorf("%w: decode %s: %w", ErrRecovery, catalogPath(root), err)
	}
	if cat.Schema != CatalogSchema {
		return Catalog{}, fmt.Errorf("%w: %s carries schema %d, want %d", ErrRecovery, catalogPath(root), cat.Schema, CatalogSchema)
	}
	return cat, nil
}

// saveCatalog commits next only while the catalog is still at previous, and
// reports nil only when the replacement is durable. previous 0 means "no catalog
// yet".
func saveCatalog(root string, previous uint64, next Catalog) error {
	current, err := loadCatalogAt(root)
	switch {
	case errors.Is(err, ErrNoCatalog):
		if previous != 0 {
			return fmt.Errorf("%w: no catalog to advance from revision %d", ErrRevisionConflict, previous)
		}
	case err != nil:
		return err
	case current.Revision != previous:
		return fmt.Errorf("%w: catalog revision %d, writer expects %d", ErrRevisionConflict, current.Revision, previous)
	}
	next.Schema = CatalogSchema
	next.Revision = previous + 1
	data, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return fmt.Errorf("drainstate: encode the catalog: %w", err)
	}
	data = append(data, '\n')
	return replaceFile(systemOps(), root, catalogFileName, data)
}

// replaceFile is the store's durable replacement applied to another file in the
// same private directory: a 0600 temporary file, synced, renamed over the name,
// and the directory synced so the rename is committed.
//
// The store's own replace is typed to the drain record and to the record's path,
// so this repeats the sequence over the same injectable file operations rather
// than adding a second durability discipline. As there, a failure before the
// rename writes nothing, and a failure after it is indeterminate.
func replaceFile(o ops, dir, name string, data []byte) error {
	path := filepath.Join(dir, name)
	tmp, err := o.createTemp(dir, "."+name+"-*.tmp")
	if err != nil {
		return fmt.Errorf("drainstate: create temp %s: %w", name, err)
	}
	temp := tmp.Name()
	defer o.remove(temp)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("drainstate: write temp %s: %w", name, err)
	}
	if err := o.syncFile(tmp); err != nil {
		tmp.Close()
		return fmt.Errorf("drainstate: sync temp %s: %w", name, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("drainstate: close temp %s: %w", name, err)
	}
	if err := o.rename(temp, path); err != nil {
		return fmt.Errorf("drainstate: rename %s: %w", name, err)
	}
	if err := o.syncDir(dir); err != nil {
		// Past the rename the catalog is installed under its name, but its
		// durability is unconfirmed: the caller keeps the previous selection in
		// force and reconciles the revision named here.
		return fmt.Errorf("%w: catalog revision is installed but may not be durable: %w", ErrIndeterminate, err)
	}
	return nil
}
