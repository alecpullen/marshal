package agentregistry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// installedAt is when the fixtures of these tests were installed: a moment that
// is not when they are written, so a record's time is the record's own.
func installedAt() time.Time {
	return time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
}

// programHash is a program's bytes hashed as an install hashes it.
func programHash(program string) string {
	sum := sha256.Sum256([]byte(program))
	return hex.EncodeToString(sum[:])
}

// anInstalledVersion writes one version of an agent under dir, as an install
// leaves it: the program where the record says it is, and the record beside it.
// It answers the program's path.
func anInstalledVersion(t *testing.T, dir, id, version, cmd, program string, at time.Time) string {
	t.Helper()
	where := filepath.Join(dir, id, version)
	name := filepath.Join(where, filepath.FromSlash(cmd))
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatalf("make the program's directory: %v", err)
	}
	if err := os.WriteFile(name, []byte(program), 0o755); err != nil {
		t.Fatalf("write the program: %v", err)
	}
	writeVersionRecord(t, where, Record{
		ID:          id,
		Version:     version,
		Archive:     "https://example.com/" + id + ".tar.gz",
		SHA256:      strings.Repeat("a", 64),
		Cmd:         cmd,
		CmdSHA256:   programHash(program),
		InstalledAt: at,
	})
	return name
}

// writeVersionRecord writes a version's record where an install writes it.
func writeVersionRecord(t *testing.T, where string, rec Record) {
	t.Helper()
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		t.Fatalf("write the record: %v", err)
	}
	if err := os.MkdirAll(where, 0o755); err != nil {
		t.Fatalf("make the version's directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(where, recordName), append(data, '\n'), 0o644); err != nil {
		t.Fatalf("write the record: %v", err)
	}
}

// versionsOf is the installed versions of an id, newest install first.
func versionsOf(t *testing.T, i *Installer, id string) []string {
	t.Helper()
	records, err := i.Versions(id)
	if err != nil {
		t.Fatalf("versions of %s: %v", id, err)
	}
	out := make([]string, 0, len(records))
	for _, rec := range records {
		out = append(out, rec.Version)
	}
	return out
}

// wantVersions checks that the installed versions are these, in this order.
func wantVersions(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("versions = %v, want %v", got, want)
	}
	for k := range want {
		if got[k] != want[k] {
			t.Fatalf("versions = %v, want %v", got, want)
		}
	}
}

func TestInstalledFindsItsRecord(t *testing.T) {
	dir := t.TempDir()
	i := NewInstaller(dir, nil, testLimits(), time.Now)
	at := installedAt()
	older := anInstalledVersion(t, dir, "goose", "1.2.0", "goose/bin/goose", "#!/bin/sh\necho goose\n", at)
	newer := anInstalledVersion(t, dir, "goose", "1.3.0", "goose/bin/goose", "#!/bin/sh\necho goose 2\n", at.Add(time.Hour))
	other := anInstalledVersion(t, dir, "opencode", "0.4.0", "opencode", "#!/bin/sh\necho opencode\n", at)

	for _, c := range []struct {
		name, command    string
		id, version, cmd string
		program          string
	}{
		{"the older version", older, "goose", "1.2.0", "goose/bin/goose", older},
		{"the newer version", newer, "goose", "1.3.0", "goose/bin/goose", newer},
		{"another agent", other, "opencode", "0.4.0", "opencode", other},
	} {
		c := c
		t.Run(c.name, func(t *testing.T) {
			rec, root, ok := i.Installed(c.command)
			if !ok {
				t.Fatalf("%s is not installed", c.command)
			}
			if rec.ID != c.id || rec.Version != c.version {
				t.Fatalf("record = %s %s, want %s %s", rec.ID, rec.Version, c.id, c.version)
			}
			if rec.Cmd != c.cmd {
				t.Fatalf("the record's command = %q, want %q", rec.Cmd, c.cmd)
			}
			if want := filepath.Join(dir, c.id, c.version); root != want {
				t.Fatalf("the version's directory = %s, want %s", root, want)
			}
			if got := filepath.Join(root, filepath.FromSlash(rec.Cmd)); got != c.program {
				t.Fatalf("the record names %s, want %s", got, c.program)
			}
		})
	}

	t.Run("a path that is not cleaned", func(t *testing.T) {
		unclean := filepath.Join(dir, "goose", ".", "1.2.0", "goose", "bin", "..", "bin", "goose")
		rec, _, ok := i.Installed(unclean)
		if !ok {
			t.Fatalf("%s is not installed", unclean)
		}
		if rec.Version != "1.2.0" {
			t.Fatalf("the record is of %s, want 1.2.0", rec.Version)
		}
	})

	t.Run("a path through a link to dir", func(t *testing.T) {
		real := t.TempDir()
		link := filepath.Join(t.TempDir(), "agents")
		if err := os.Symlink(real, link); err != nil {
			t.Skipf("this machine cannot make a link: %v", err)
		}
		program := anInstalledVersion(t, real, "goose", "1.2.0", "goose/bin/goose", "#!/bin/sh\n", at)
		linked := NewInstaller(link, nil, testLimits(), time.Now)

		// The command was written with the path the filesystem gave, and dir
		// is the path Marshal was told: the two still name one install.
		rec, root, ok := linked.Installed(program)
		if !ok {
			t.Fatalf("%s is not installed", program)
		}
		if rec.Version != "1.2.0" {
			t.Fatalf("the record is of %s, want 1.2.0", rec.Version)
		}
		if want := filepath.Join(link, "goose", "1.2.0"); root != want {
			t.Fatalf("the version's directory = %s, want %s", root, want)
		}

		// And the command the link names is the same install.
		if _, _, ok := linked.Installed(filepath.Join(link, "goose", "1.2.0", "goose", "bin", "goose")); !ok {
			t.Fatal("the command the link names is not installed")
		}
	})

	t.Run("a version whose record is not its own", func(t *testing.T) {
		// A record is only a version of the id it names, in the version it says
		// it is: a directory moved or copied elsewhere is not an install.
		copied := filepath.Join(dir, "goose", "1.4.0")
		writeVersionRecord(t, copied, Record{
			ID:          "goose",
			Version:     "1.3.0",
			Cmd:         "goose/bin/goose",
			CmdSHA256:   programHash("#!/bin/sh\necho goose 2\n"),
			InstalledAt: at,
		})
		if err := os.MkdirAll(filepath.Join(copied, "goose", "bin"), 0o755); err != nil {
			t.Fatalf("make the copied directory: %v", err)
		}
		program := filepath.Join(copied, "goose", "bin", "goose")
		if err := os.WriteFile(program, []byte("#!/bin/sh\necho goose 2\n"), 0o755); err != nil {
			t.Fatalf("write the copied program: %v", err)
		}
		if _, _, ok := i.Installed(program); ok {
			t.Fatal("a record of another version made a directory an install")
		}
	})
}

func TestACommandOutsideIsNotInstalled(t *testing.T) {
	dir := t.TempDir()
	i := NewInstaller(dir, nil, testLimits(), time.Now)
	program := anInstalledVersion(t, dir, "goose", "1.2.0", "goose/bin/goose", "#!/bin/sh\n", installedAt())

	beside := filepath.Join(filepath.Dir(program), "beside")
	if err := os.WriteFile(beside, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write a file beside the program: %v", err)
	}
	shallow := filepath.Join(dir, "goose", "README")
	if err := os.WriteFile(shallow, []byte("words"), 0o644); err != nil {
		t.Fatalf("write a file beside the id's versions: %v", err)
	}
	elsewhere := t.TempDir()
	outside := anInstalledVersion(t, elsewhere, "goose", "1.2.0", "goose/bin/goose", "#!/bin/sh\n", installedAt())
	unrecorded := filepath.Join(dir, "other", "1.0.0", "other")
	if err := os.MkdirAll(filepath.Dir(unrecorded), 0o755); err != nil {
		t.Fatalf("make a directory with no record: %v", err)
	}
	if err := os.WriteFile(unrecorded, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write a program with no record: %v", err)
	}
	// An id that is not the registry's shape, with a record that names it.
	unkeepable := anInstalledVersion(t, dir, "Goose", "1.2.0", "goose/bin/goose", "#!/bin/sh\n", installedAt())

	for _, c := range []struct{ name, command string }{
		{"a file beside the program", beside},
		{"a file beside the id's versions", shallow},
		{"another directory's tree", outside},
		{"a version's directory", filepath.Join(dir, "goose", "1.2.0")},
		{"a version with no record", unrecorded},
		{"an id that is not the registry's", unkeepable},
		{"a relative command", "goose/bin/goose"},
		{"a command that is no path at all", ""},
	} {
		c := c
		t.Run(c.name, func(t *testing.T) {
			if rec, root, ok := i.Installed(c.command); ok {
				t.Fatalf("%q is installed as %s %s in %s", c.command, rec.ID, rec.Version, root)
			}
		})
	}
}

func TestAChangedProgramIsReported(t *testing.T) {
	dir := t.TempDir()
	i := NewInstaller(dir, nil, testLimits(), time.Now)
	at := installedAt()
	installed := "#!/bin/sh\necho goose\n"
	program := anInstalledVersion(t, dir, "goose", "1.2.0", "goose/bin/goose", installed, at)
	rec, _, ok := i.Installed(program)
	if !ok {
		t.Fatalf("%s is not installed", program)
	}

	if changed, err := i.Changed(rec); err != nil || changed {
		t.Fatalf("an unchanged program: changed %v, err %v", changed, err)
	}

	// The agent updated itself, as several do.
	if err := os.WriteFile(program, []byte("#!/bin/sh\necho another goose\n"), 0o755); err != nil {
		t.Fatalf("change the program: %v", err)
	}
	if changed, err := i.Changed(rec); err != nil || !changed {
		t.Fatalf("a changed program: changed %v, err %v", changed, err)
	}

	// Rewritten with the bytes it was installed with, it is what was installed
	// again; the time is set so the answer cannot be a cached one.
	if err := os.WriteFile(program, []byte(installed), 0o755); err != nil {
		t.Fatalf("put the program back: %v", err)
	}
	if err := os.Chtimes(program, at, at); err != nil {
		t.Fatalf("set the program's time: %v", err)
	}
	if changed, err := i.Changed(rec); err != nil || changed {
		t.Fatalf("a program put back: changed %v, err %v", changed, err)
	}

	// A missing program is no longer the one that was installed.
	if err := os.Remove(program); err != nil {
		t.Fatalf("remove the program: %v", err)
	}
	if changed, err := i.Changed(rec); err != nil || !changed {
		t.Fatalf("a missing program: changed %v, err %v", changed, err)
	}

	// A record that names a path out of its version is not one to check.
	escaping := rec
	escaping.Cmd = "../goose/bin/goose"
	if changed, err := i.Changed(escaping); err != nil || !changed {
		t.Fatalf("a record that leaves its version: changed %v, err %v", changed, err)
	}
	// Nor is a record whose id or version is not a name Marshal keeps.
	odd := rec
	odd.ID = "../goose"
	if changed, err := i.Changed(odd); err != nil || !changed {
		t.Fatalf("an id that is not the registry's: changed %v, err %v", changed, err)
	}
}

func TestAnUnchangedProgramIsHashedOnce(t *testing.T) {
	dir := t.TempDir()
	at := installedAt()
	program := anInstalledVersion(t, dir, "goose", "1.2.0", "goose/bin/goose", "#!/bin/sh\necho goose\n", at)
	i := NewInstaller(dir, nil, testLimits(), time.Now)
	opens := 0
	i.hash = func(name string) (string, error) {
		opens++
		return hashFile(name)
	}
	rec, _, ok := i.Installed(program)
	if !ok {
		t.Fatalf("%s is not installed", program)
	}

	// The list asks about every entry, and about each one more than once.
	for k := 0; k < 3; k++ {
		if changed, err := i.Changed(rec); err != nil || changed {
			t.Fatalf("question %d: changed %v, err %v", k, changed, err)
		}
	}
	if opens != 1 {
		t.Fatalf("the program was read %d times, want once", opens)
	}

	// One that has been written since is read again.
	if err := os.WriteFile(program, []byte("#!/bin/sh\necho another goose\n"), 0o755); err != nil {
		t.Fatalf("change the program: %v", err)
	}
	if changed, err := i.Changed(rec); err != nil || !changed {
		t.Fatalf("a changed program: changed %v, err %v", changed, err)
	}
	if opens != 2 {
		t.Fatalf("a changed program was read %d times in all, want twice", opens)
	}

	// An install forgets what was hashed: what it wrote is what the list must
	// describe, not what it replaced.
	payload := tgzOf(t, aDir("goose"), aDir("goose/bin"), aFile("goose/bin/goose", "#!/bin/sh\necho goose\n", 0o755))
	server := tlsServer(t, serving(string(payload)))
	installed := t.TempDir()
	real := NewInstaller(installed, server.Client(), testLimits(), time.Now)
	real.allowed = allowOnly(t, server.URL)
	real.free = plentySpace
	real.hash = func(name string) (string, error) {
		opens++
		return hashFile(name)
	}
	req := request(server.URL+"/goose.tar.gz", string(payload))
	first, _, err := real.Install(context.Background(), req, Target{Cmd: "goose/bin/goose"}, nil)
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	if changed, err := real.Changed(first); err != nil || changed {
		t.Fatalf("a program just installed: changed %v, err %v", changed, err)
	}
	before := opens
	if _, _, err := real.Install(context.Background(), req, Target{Cmd: "goose/bin/goose"}, nil); err != nil {
		t.Fatalf("install again: %v", err)
	}
	if _, err := real.Changed(first); err != nil {
		t.Fatalf("changed after an install: %v", err)
	}
	if opens != before+1 {
		t.Fatalf("an install did not forget what it had hashed: %d reads, want %d", opens, before+1)
	}
}

func TestPruneKeepsTwo(t *testing.T) {
	at := installedAt()

	t.Run("keep and the newest other", func(t *testing.T) {
		dir := t.TempDir()
		i := NewInstaller(dir, nil, testLimits(), time.Now)
		anInstalledVersion(t, dir, "goose", "1.0.0", "goose/bin/goose", "one", at)
		anInstalledVersion(t, dir, "goose", "1.1.0", "goose/bin/goose", "two", at.Add(time.Hour))
		anInstalledVersion(t, dir, "goose", "1.2.0", "goose/bin/goose", "three", at.Add(2*time.Hour))

		if err := i.Prune("goose", "1.0.0"); err != nil {
			t.Fatalf("prune: %v", err)
		}
		wantVersions(t, versionsOf(t, i, "goose"), "1.2.0", "1.0.0")

		// Pruning again keeps what there is: the version to go back to is not
		// the newest, so the newest stays beside it.
		if err := i.Prune("goose", "1.2.0"); err != nil {
			t.Fatalf("prune again: %v", err)
		}
		wantVersions(t, versionsOf(t, i, "goose"), "1.2.0", "1.0.0")
	})

	t.Run("two versions are both kept", func(t *testing.T) {
		dir := t.TempDir()
		i := NewInstaller(dir, nil, testLimits(), time.Now)
		anInstalledVersion(t, dir, "goose", "1.0.0", "goose/bin/goose", "one", at)
		anInstalledVersion(t, dir, "goose", "1.1.0", "goose/bin/goose", "two", at.Add(time.Hour))
		if err := i.Prune("goose", "1.1.0"); err != nil {
			t.Fatalf("prune: %v", err)
		}
		wantVersions(t, versionsOf(t, i, "goose"), "1.1.0", "1.0.0")
	})

	t.Run("a tie is broken by version order", func(t *testing.T) {
		dir := t.TempDir()
		i := NewInstaller(dir, nil, testLimits(), time.Now)
		anInstalledVersion(t, dir, "goose", "1.0.0", "goose/bin/goose", "one", at)
		anInstalledVersion(t, dir, "goose", "1.1.0", "goose/bin/goose", "two", at.Add(time.Hour))
		anInstalledVersion(t, dir, "goose", "1.2.0", "goose/bin/goose", "three", at.Add(time.Hour))
		if err := i.Prune("goose", "1.0.0"); err != nil {
			t.Fatalf("prune: %v", err)
		}
		wantVersions(t, versionsOf(t, i, "goose"), "1.2.0", "1.0.0")
	})

	t.Run("a version that is not installed", func(t *testing.T) {
		dir := t.TempDir()
		i := NewInstaller(dir, nil, testLimits(), time.Now)
		anInstalledVersion(t, dir, "goose", "1.0.0", "goose/bin/goose", "one", at)
		anInstalledVersion(t, dir, "goose", "1.1.0", "goose/bin/goose", "two", at.Add(time.Hour))
		if err := i.Prune("goose", "9.9.9"); err != nil {
			t.Fatalf("prune: %v", err)
		}
		wantVersions(t, versionsOf(t, i, "goose"), "1.1.0")
	})

	t.Run("a name that is not kept", func(t *testing.T) {
		dir := t.TempDir()
		i := NewInstaller(dir, nil, testLimits(), time.Now)
		anInstalledVersion(t, dir, "goose", "1.0.0", "goose/bin/goose", "one", at)
		anInstalledVersion(t, dir, "goose", "1.1.0", "goose/bin/goose", "two", at.Add(time.Hour))
		if err := i.Prune("goose", "../1.0.0"); err == nil {
			t.Fatal("a version that is a path was pruned to")
		}
		if err := i.Prune("../goose", "1.0.0"); err == nil {
			t.Fatal("an id that is a path was pruned")
		}
		wantVersions(t, versionsOf(t, i, "goose"), "1.1.0", "1.0.0")
	})
}

func TestRemoveStaysInside(t *testing.T) {
	dir := t.TempDir()
	i := NewInstaller(dir, nil, testLimits(), time.Now)
	at := installedAt()
	program := anInstalledVersion(t, dir, "goose", "1.2.0", "goose/bin/goose", "one", at)

	outside := t.TempDir()
	kept := filepath.Join(outside, "kept")
	if err := os.WriteFile(kept, []byte("not this install's"), 0o600); err != nil {
		t.Fatalf("write a file outside dir: %v", err)
	}
	// A link inside the version, pointing out of it, is the one thing a removal
	// must not follow.
	link := filepath.Join(dir, "goose", "1.2.0", "outside")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("this machine cannot make a link: %v", err)
	}

	for _, c := range []struct{ name, id, version string }{
		{"an id that leaves dir", "../" + filepath.Base(dir), "1.2.0"},
		{"a version that leaves dir", "goose", "../" + filepath.Base(outside)},
		{"a version that is a path", "goose", "1.2.0/../1.0.0"},
		{"an id the registry does not have", "Goose", "1.2.0"},
		{"a version the registry does not have", "goose", "..."},
	} {
		c := c
		t.Run(c.name, func(t *testing.T) {
			if err := i.Remove(c.id, c.version); err == nil {
				t.Fatalf("Remove(%q, %q) answered no error", c.id, c.version)
			}
		})
	}
	if _, err := os.Stat(program); err != nil {
		t.Fatalf("a refused remove took the program: %v", err)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Fatalf("a refused remove reached outside dir: %v", err)
	}

	if err := i.Remove("goose", "1.2.0"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "goose")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the id's directory is still there: %v", err)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Fatalf("the removal followed a link out of the version: %v", err)
	}
	if versions := versionsOf(t, i, "goose"); len(versions) != 0 {
		t.Fatalf("the removed version is still listed: %v", versions)
	}

	// A version that is gone is already removed.
	if err := i.Remove("goose", "1.2.0"); err != nil {
		t.Fatalf("removing a version that is gone: %v", err)
	}

	// Another version of the same id keeps the id's directory.
	dir = t.TempDir()
	i = NewInstaller(dir, nil, testLimits(), time.Now)
	anInstalledVersion(t, dir, "goose", "1.0.0", "goose/bin/goose", "one", at)
	newer := anInstalledVersion(t, dir, "goose", "1.1.0", "goose/bin/goose", "two", at.Add(time.Hour))
	if err := i.Remove("goose", "1.0.0"); err != nil {
		t.Fatalf("remove one of two: %v", err)
	}
	if _, err := os.Stat(newer); err != nil {
		t.Fatalf("removing one version took the other: %v", err)
	}
	wantVersions(t, versionsOf(t, i, "goose"), "1.1.0")
}
