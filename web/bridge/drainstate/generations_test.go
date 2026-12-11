package drainstate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// The staging tests use stand-in builds: shell scripts whose --version banner is
// shaped like the real ones, so the bounded preflight reads the second word as
// the version exactly as it does for a real binary. Nothing here reaches a
// service manager, a container runtime or a real installation.

// versionScript is one stand-in executable reporting prog at version.
func versionScript(prog, version string) string {
	return "#!/bin/sh\necho \"" + prog + " " + version + " (commit c0ffee, built today)\"\n"
}

func writeExecutable(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// buildDir is one build directory: exactly the two artifacts a pair is made of,
// both reporting version.
func buildDir(t *testing.T, version string) string {
	t.Helper()
	dir := t.TempDir()
	writeExecutable(t, filepath.Join(dir, ArtifactMarshal), versionScript(ArtifactMarshal, version))
	writeExecutable(t, filepath.Join(dir, ArtifactWebbridge), versionScript(ArtifactWebbridge, version))
	return dir
}

// resolved is the path a symlinked path names, which is what staging records
// so a published copy cannot be repointed by replacing a link.
func resolved(t *testing.T, path string) string {
	t.Helper()
	got, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("resolve %s: %v", path, err)
	}
	return got
}

// digestOf is the labeled content digest staging records.
func digestOf(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// selected answers the selection the catalog holds, failing when there is none.
func selected(t *testing.T, dir string) Catalog {
	t.Helper()
	cat, err := LoadCatalog(dir)
	if err != nil {
		t.Fatalf("load the generation catalog: %v", err)
	}
	return cat
}

// assertNoStagingDebris fails when a refused or interrupted staging left a
// scratch directory behind: a half-copied pair must never stay anywhere a
// launch could pick it up.
func assertNoStagingDebris(t *testing.T, dir string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasPrefix(d.Name(), ".stage-") {
			t.Errorf("staging left %s behind", path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", dir, err)
	}
}

// snapshotTree records every file's bytes and mode, every link's target and
// every directory, so a test can prove staging changed nothing outside its own
// private directory.
func snapshotTree(t *testing.T, root string) map[string]string {
	t.Helper()
	tree := make(map[string]string)
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			tree[path] = "symlink:" + target
		case info.Mode().IsRegular():
			tree[path] = fmt.Sprintf("%s:%04o", digestOf(t, path), info.Mode().Perm())
		default:
			tree[path] = info.Mode().String()
		}
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot %s: %v", root, err)
	}
	return tree
}

// treeDiff lists the paths that differ between two snapshots.
func treeDiff(before, after map[string]string) []string {
	var diff []string
	for path, want := range before {
		if got, ok := after[path]; !ok {
			diff = append(diff, path+" disappeared")
		} else if got != want {
			diff = append(diff, fmt.Sprintf("%s changed from %s to %s", path, want, got))
		}
	}
	for path := range after {
		if _, ok := before[path]; !ok {
			diff = append(diff, path+" appeared")
		}
	}
	return diff
}

// foreignExecutable builds an image this kernel refuses to execute as a
// different architecture: an ELF for the other machine on Linux, a Mach-O for
// the other CPU on Darwin, and a headerless stub elsewhere, which the kernel
// refuses just the same.
func foreignExecutable() []byte {
	switch runtime.GOOS {
	case "linux":
		machine := uint16(183) // EM_AARCH64
		if runtime.GOARCH == "arm64" {
			machine = 62 // EM_X86_64
		}
		hdr := make([]byte, 64)
		copy(hdr, []byte{0x7f, 'E', 'L', 'F', 2, 1, 1, 0})
		hdr[16], hdr[17] = 2, 0 // ET_EXEC
		hdr[18], hdr[19] = byte(machine), byte(machine>>8)
		hdr[20] = 1 // EV_CURRENT
		return hdr
	case "darwin":
		cpu := uint32(0x0100_000c) // CPU_TYPE_ARM64
		if runtime.GOARCH == "arm64" {
			cpu = 0x0100_0007 // CPU_TYPE_X86_64
		}
		hdr := make([]byte, 32)
		hdr[0], hdr[1], hdr[2], hdr[3] = 0xcf, 0xfa, 0xed, 0xfe // MH_MAGIC_64
		for i := 0; i < 4; i++ {
			hdr[4+i] = byte(cpu >> (8 * i))
		}
		hdr[12], hdr[13], hdr[14], hdr[15] = 2, 0, 0, 0 // MH_EXECUTE, no load commands
		return hdr
	default:
		return []byte("this is not an executable image for this machine\n")
	}
}

// TestDrainStagePair is the staging slice's contract: a target is the byte
// identity of both verified copies, publishing it cannot be undone by the build
// directory changing afterwards, and a refused attempt leaves the previous
// selection exactly as it was (docs/daemon/durable-restart-drain.md,
// "Durability and failed activation").
func TestDrainStagePair(t *testing.T) {
	t.Run("different bytes under one version are a different pair", func(t *testing.T) {
		state := t.TempDir()
		first := buildDir(t, "1.4.0")
		ta, err := StagePair(state, first)
		if err != nil {
			t.Fatalf("stage the first pair: %v", err)
		}

		second := buildDir(t, "1.4.0")
		writeExecutable(t, filepath.Join(second, ArtifactWebbridge),
			versionScript(ArtifactWebbridge, "1.4.0")+"# rebuilt: same banner, different bytes\n")
		tb, err := StagePair(state, second)
		if err != nil {
			t.Fatalf("stage the rebuilt pair: %v", err)
		}

		// A version string is not an identity: two builds report 1.4.0 and are
		// still two builds.
		if ta.Version != "1.4.0" || tb.Version != "1.4.0" {
			t.Fatalf("pair versions %q and %q, want both 1.4.0", ta.Version, tb.Version)
		}
		if ta.ID == tb.ID {
			t.Fatalf("two byte-different pairs share the identity %s", ta.ID)
		}
		if ta.Digest == tb.Digest {
			t.Fatalf("two byte-different webbridge copies share the digest %s", ta.Digest)
		}
		// The pair names both artifacts, and each digest is the copy that will
		// be launched — not the build directory it came from.
		if ta.Marshal.Name != ArtifactMarshal || ta.Bridge.Name != ArtifactWebbridge {
			t.Fatalf("pair artifacts are %q and %q", ta.Marshal.Name, ta.Bridge.Name)
		}
		if ta.Digest != ta.Bridge.Digest || ta.HostDigest != ta.Marshal.Digest {
			t.Fatalf("pair digests %s/%s do not name its copies %s/%s",
				ta.HostDigest, ta.Digest, ta.Marshal.Digest, ta.Bridge.Digest)
		}
		if ta.Marshal.Version != "1.4.0" || ta.Bridge.Version != "1.4.0" {
			t.Fatalf("artifact versions %q and %q, want both 1.4.0", ta.Marshal.Version, ta.Bridge.Version)
		}

		for _, a := range []Artifact{ta.Marshal, ta.Bridge} {
			info, err := os.Stat(a.Path)
			if err != nil {
				t.Fatalf("stat the staged copy %s: %v", a.Path, err)
			}
			// The executable bit is preserved: the service manager runs this
			// file, and a copy it cannot execute is not a staged target.
			if perm := info.Mode().Perm(); perm != 0o755 {
				t.Fatalf("%s mode %04o, want 0755", a.Path, perm)
			}
			if got := digestOf(t, a.Path); got != a.Digest {
				t.Fatalf("%s carries %s, recorded %s", a.Path, got, a.Digest)
			}
			if !strings.HasPrefix(a.Path, ta.Dir+string(os.PathSeparator)) {
				t.Fatalf("copy %s is outside the pair's private directory %s", a.Path, ta.Dir)
			}
			// The copy is the verified bytes, and it answers for itself.
			out, err := exec.Command(a.Path, "--version").CombinedOutput()
			if err != nil {
				t.Fatalf("run the staged copy %s: %v: %s", a.Path, err, out)
			}
			if !strings.Contains(string(out), "1.4.0") {
				t.Fatalf("staged copy reports %q, want 1.4.0", strings.TrimSpace(string(out)))
			}
		}

		cat := selected(t, state)
		if cat.Selected.ID != tb.ID {
			t.Fatalf("catalog selects %q, want the pair just staged %q", cat.Selected.ID, tb.ID)
		}
		if cat.Previous.ID != ta.ID {
			t.Fatalf("catalog kept %q as the prior selection, want %q", cat.Previous.ID, ta.ID)
		}
		// Both generations stay: the active pair and the one to recover to are
		// not deleted by the next staging.
		for _, dir := range []string{ta.Dir, tb.Dir} {
			if _, err := os.Stat(dir); err != nil {
				t.Fatalf("staging dropped the retained generation %s: %v", dir, err)
			}
		}
		assertNoStagingDebris(t, state)
	})

	t.Run("a refused attempt leaves the prior target selected", func(t *testing.T) {
		state := t.TempDir()

		// Nothing staged yet: an empty catalog is absence, not a selection.
		if _, err := LoadCatalog(state); !errors.Is(err, ErrNoCatalog) {
			t.Fatalf("empty catalog = %v, want ErrNoCatalog", err)
		}
		missing := buildDir(t, "1.5.0")
		if err := os.Remove(filepath.Join(missing, ArtifactWebbridge)); err != nil {
			t.Fatalf("remove the build's webbridge: %v", err)
		}
		if _, err := StagePair(state, missing); err == nil {
			t.Fatal("a build with no webbridge was staged")
		}
		if _, err := LoadCatalog(state); !errors.Is(err, ErrNoCatalog) {
			t.Fatalf("a refused first staging created a selection: %v", err)
		}
		assertNoStagingDebris(t, state)

		good, err := StagePair(state, buildDir(t, "1.4.0"))
		if err != nil {
			t.Fatalf("stage the good pair: %v", err)
		}

		// The first artifact copies, so the attempt fails at the second: the
		// pair must not be published or selected on the strength of one copy.
		broken := buildDir(t, "1.5.0")
		writeExecutable(t, filepath.Join(broken, ArtifactWebbridge),
			"#!/bin/sh\necho \"webbridge: this build cannot report a version\" >&2\nexit 2\n")
		_, err = StagePair(state, broken)
		if err == nil {
			t.Fatal("a build whose webbridge cannot answer --version was staged")
		}
		if !strings.Contains(err.Error(), ArtifactWebbridge) {
			t.Fatalf("refusal does not name the artifact it refused: %v", err)
		}

		cat := selected(t, state)
		if cat.Selected.ID != good.ID {
			t.Fatalf("a refused staging moved the selection to %q, want %q", cat.Selected.ID, good.ID)
		}
		if got := digestOf(t, good.Bridge.Path); got != good.Bridge.Digest {
			t.Fatalf("the selected copy now carries %s, recorded %s", got, good.Bridge.Digest)
		}
		assertNoStagingDebris(t, state)
	})

	t.Run("replacing the build cannot change the launched bytes", func(t *testing.T) {
		state := t.TempDir()
		src := buildDir(t, "1.4.0")
		target, err := StagePair(state, src)
		if err != nil {
			t.Fatalf("stage the pair: %v", err)
		}

		// A deploy helper replaces the build directory after staging. What runs
		// is the private copy: re-executing a mutable path after hashing it
		// would leave a race, so nothing is read from the build directory again.
		writeExecutable(t, filepath.Join(src, ArtifactMarshal), versionScript(ArtifactMarshal, "9.9.9"))
		writeExecutable(t, filepath.Join(src, ArtifactWebbridge), versionScript(ArtifactWebbridge, "9.9.9"))
		if got := digestOf(t, target.Marshal.Path); got != target.Marshal.Digest {
			t.Fatalf("the launched bytes changed to %s with the build directory", got)
		}
		out, err := exec.Command(target.Marshal.Path, "--version").CombinedOutput()
		if err != nil {
			t.Fatalf("run the staged marshal: %v: %s", err, out)
		}
		if strings.Contains(string(out), "9.9.9") || !strings.Contains(string(out), "1.4.0") {
			t.Fatalf("the staged copy reports %q, want the version it was verified with", strings.TrimSpace(string(out)))
		}

		// The replacement is visible as a changed target. A waiting operation
		// must refuse it and hold target_changed until withdrawal or an
		// explicit fresh request; it must never retarget silently.
		err = target.VerifySource(src)
		if !errors.Is(err, ErrTargetChanged) {
			t.Fatalf("a replaced build directory = %v, want ErrTargetChanged", err)
		}
		if !strings.Contains(err.Error(), ArtifactMarshal) {
			t.Fatalf("the refusal does not name the changed artifact: %v", err)
		}
		// The private copies themselves still match what was recorded.
		for _, a := range []Artifact{target.Marshal, target.Bridge} {
			if err := VerifyInstalled(a.Path, a.Digest); err != nil {
				t.Fatalf("the staged copy %s no longer matches its digest: %v", a.Path, err)
			}
		}
		// A managed installation replaced under a waiting operation is refused
		// the same way, so a legacy path cannot silently become the target.
		legacy := filepath.Join(t.TempDir(), ArtifactMarshal)
		writeExecutable(t, legacy, versionScript(ArtifactMarshal, "9.9.9"))
		if err := VerifyInstalled(legacy, target.Marshal.Digest); !errors.Is(err, ErrTargetChanged) {
			t.Fatalf("a replaced managed install = %v, want ErrTargetChanged", err)
		}
	})

	t.Run("two concurrent attempts publish one pair", func(t *testing.T) {
		state := t.TempDir()
		src := buildDir(t, "1.4.0")

		// The same build staged twice at once, as two deploy helpers racing
		// would: the pair's content is its identity, so both attempts converge
		// on one directory and one selection.
		targets := make([]Target, 2)
		errs := make([]error, 2)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range targets {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				targets[i], errs[i] = StagePair(state, src)
			}(i)
		}
		close(start)
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("attempt %d: %v", i, err)
			}
		}
		if targets[0].ID != targets[1].ID {
			t.Fatalf("two attempts at one build produced %s and %s", targets[0].ID, targets[1].ID)
		}
		if got := selected(t, state).Selected.ID; got != targets[0].ID {
			t.Fatalf("catalog selects %q, want %q", got, targets[0].ID)
		}
		gens, err := os.ReadDir(filepath.Dir(targets[0].Dir))
		if err != nil {
			t.Fatalf("read the generations directory: %v", err)
		}
		if len(gens) != 1 {
			names := make([]string, len(gens))
			for i, e := range gens {
				names[i] = e.Name()
			}
			t.Fatalf("two attempts published %d generations (%v), want one", len(gens), names)
		}
		assertNoStagingDebris(t, state)

		// Two different builds racing: both are published, exactly one is
		// selected, and each answer names a pair that is really on disk.
		other := buildDir(t, "1.4.0")
		writeExecutable(t, filepath.Join(other, ArtifactMarshal),
			versionScript(ArtifactMarshal, "1.4.0")+"# hotfix\n")
		start2 := make(chan struct{})
		for i := range targets {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start2
				source := src
				if i == 1 {
					source = other
				}
				targets[i], errs[i] = StagePair(state, source)
			}(i)
		}
		close(start2)
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("differing attempt %d: %v", i, err)
			}
		}
		if targets[0].ID == targets[1].ID {
			t.Fatalf("two different builds share the identity %s", targets[0].ID)
		}
		won := selected(t, state).Selected.ID
		if won != targets[0].ID && won != targets[1].ID {
			t.Fatalf("catalog selects %q, which neither attempt staged", won)
		}
		for _, target := range targets {
			if _, err := os.Stat(filepath.Join(target.Dir, ArtifactMarshal)); err != nil {
				t.Fatalf("the published pair %s is not on disk: %v", target.ID, err)
			}
			if got := digestOf(t, target.Marshal.Path); got != target.Marshal.Digest {
				t.Fatalf("published pair %s carries %s for marshal, recorded %s", target.ID, got, target.Marshal.Digest)
			}
		}
		assertNoStagingDebris(t, state)
	})

	t.Run("symlinked paths stage the bytes they name", func(t *testing.T) {
		// The state directory is reached through a link, as a home directory
		// and a build directory can be. The copies must land where the link
		// really points, on that filesystem, with no link the launch would
		// follow.
		realState := t.TempDir()
		state := filepath.Join(t.TempDir(), "state")
		if err := os.Symlink(realState, state); err != nil {
			t.Fatalf("link the state directory: %v", err)
		}

		realBuild := buildDir(t, "1.4.0")
		// One artifact is itself a link: staging copies the bytes it names, not
		// the link, so removing the link afterwards cannot change the target.
		writeExecutable(t, filepath.Join(realBuild, "webbridge.real"), versionScript(ArtifactWebbridge, "1.4.0"))
		if err := os.Remove(filepath.Join(realBuild, ArtifactWebbridge)); err != nil {
			t.Fatalf("remove the build's webbridge: %v", err)
		}
		if err := os.Symlink("webbridge.real", filepath.Join(realBuild, ArtifactWebbridge)); err != nil {
			t.Fatalf("link the build's webbridge: %v", err)
		}
		build := filepath.Join(t.TempDir(), "build")
		if err := os.Symlink(realBuild, build); err != nil {
			t.Fatalf("link the build directory: %v", err)
		}

		target, err := StagePair(state, build)
		if err != nil {
			t.Fatalf("stage through symlinks: %v", err)
		}
		if want := resolved(t, realState); !strings.HasPrefix(target.Dir, want+string(os.PathSeparator)) {
			t.Fatalf("pair directory %s is not inside the resolved state directory %s", target.Dir, want)
		}
		if want := resolved(t, build); target.Source != want {
			t.Fatalf("pair source %s, want the resolved build directory %s", target.Source, want)
		}
		info, err := os.Lstat(target.Bridge.Path)
		if err != nil {
			t.Fatalf("stat the staged webbridge: %v", err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			t.Fatalf("the staged copy %s is a symlink, not the bytes it names", target.Bridge.Path)
		}
		if got := digestOf(t, target.Bridge.Path); got != target.Bridge.Digest {
			t.Fatalf("the staged copy carries %s, recorded %s", got, target.Bridge.Digest)
		}
		// The catalog lives beside the real state directory, not behind the
		// link, so an offline reader finds the same selection the daemon wrote.
		if _, err := os.Stat(filepath.Join(realState, "generations.json")); err != nil {
			t.Fatalf("the catalog is not in the resolved state directory: %v", err)
		}
		if got := selected(t, state).Selected.ID; got != target.ID {
			t.Fatalf("catalog selects %q through the link, want %q", got, target.ID)
		}
	})

	t.Run("wrong architecture is refused", func(t *testing.T) {
		state := t.TempDir()
		good, err := StagePair(state, buildDir(t, "1.4.0"))
		if err != nil {
			t.Fatalf("stage the good pair: %v", err)
		}

		src := buildDir(t, "1.5.0")
		if err := os.WriteFile(filepath.Join(src, ArtifactWebbridge), foreignExecutable(), 0o755); err != nil {
			t.Fatalf("write the foreign image: %v", err)
		}
		if _, err := StagePair(state, src); err == nil {
			t.Fatal("a pair whose webbridge this machine cannot execute was staged")
		} else if !strings.Contains(err.Error(), ArtifactWebbridge) {
			t.Fatalf("the refusal does not name the artifact it could not run: %v", err)
		}
		if got := selected(t, state).Selected.ID; got != good.ID {
			t.Fatalf("a refused pair moved the selection to %q, want %q", got, good.ID)
		}
		if got := digestOf(t, good.Bridge.Path); got != good.Bridge.Digest {
			t.Fatalf("the selected copy now carries %s, recorded %s", got, good.Bridge.Digest)
		}
		assertNoStagingDebris(t, state)
	})

	t.Run("staging leaves the running service alone", func(t *testing.T) {
		// A managed installation as the running service uses it: the two
		// executables the unit starts, the bin symlink a PATH resolves, and a
		// Studio asset beside them.
		root := t.TempDir()
		installed := filepath.Join(root, "bin", ArtifactMarshal)
		if err := os.MkdirAll(filepath.Dir(installed), 0o755); err != nil {
			t.Fatalf("create the install directory: %v", err)
		}
		writeExecutable(t, installed, versionScript(ArtifactMarshal, "1.3.0"))
		writeExecutable(t, filepath.Join(root, "bin", ArtifactWebbridge), versionScript(ArtifactWebbridge, "1.3.0"))
		if err := os.Symlink(ArtifactMarshal, filepath.Join(root, "bin", "current")); err != nil {
			t.Fatalf("link the installed binary: %v", err)
		}
		asset := filepath.Join(root, "studio", "index.html")
		if err := os.MkdirAll(filepath.Dir(asset), 0o755); err != nil {
			t.Fatalf("create the Studio directory: %v", err)
		}
		if err := os.WriteFile(asset, []byte("<html>studio</html>\n"), 0o644); err != nil {
			t.Fatalf("write the Studio asset: %v", err)
		}

		before := snapshotTree(t, root)
		state := t.TempDir()
		target, err := StagePair(state, buildDir(t, "1.4.0"))
		if err != nil {
			t.Fatalf("stage the pair: %v", err)
		}
		if diff := treeDiff(before, snapshotTree(t, root)); len(diff) != 0 {
			t.Fatalf("staging modified what the running service uses:\n%s", strings.Join(diff, "\n"))
		}
		if strings.HasPrefix(target.Dir, root+string(os.PathSeparator)) {
			t.Fatalf("the pair was staged inside the installation %s", root)
		}

		// The catalog names the two artifacts and nothing else: staging claims
		// no container image, so an existing container keeps the image it was
		// started with.
		cat := selected(t, state)
		raw, err := json.Marshal(cat)
		if err != nil {
			t.Fatalf("encode the catalog: %v", err)
		}
		lowered := strings.ToLower(string(raw))
		for _, claim := range []string{"image", "container", "docker", "podman"} {
			if strings.Contains(lowered, claim) {
				t.Fatalf("the catalog claims %q: %s", claim, raw)
			}
		}
		names := map[string]bool{cat.Selected.Marshal.Name: true, cat.Selected.Bridge.Name: true}
		if len(names) != 2 || !names[ArtifactMarshal] || !names[ArtifactWebbridge] {
			t.Fatalf("the selected pair names %v, want exactly marshal and webbridge", names)
		}
	})

	t.Run("selection waits for the journal lock", func(t *testing.T) {
		state := t.TempDir()
		src := buildDir(t, "1.4.0")

		// Another process's drain state and the staging selection serialize on
		// one lock: a selection taken while it is held would race the record.
		release, err := New(state, catalogLockInstance).acquire()
		if err != nil {
			t.Fatalf("take the journal lock: %v", err)
		}
		type result struct {
			target Target
			err    error
		}
		done := make(chan result, 1)
		go func() {
			target, err := StagePair(state, src)
			done <- result{target, err}
		}()
		select {
		case got := <-done:
			release()
			t.Fatalf("staging selected while the journal lock was held: %v", got.err)
		case <-time.After(200 * time.Millisecond):
		}
		if _, err := LoadCatalog(state); !errors.Is(err, ErrNoCatalog) {
			release()
			t.Fatalf("a blocked staging wrote a selection: %v", err)
		}
		release()
		select {
		case got := <-done:
			if got.err != nil {
				t.Fatalf("staging after the lock was released: %v", got.err)
			}
			if selected(t, state).Selected.ID != got.target.ID {
				t.Fatalf("catalog selects another pair than the one staged")
			}
		case <-time.After(10 * time.Second):
			t.Fatal("staging did not proceed after the journal lock was released")
		}
	})
}
