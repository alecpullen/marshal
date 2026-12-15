package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// managedSpec is the unit a managed install writes for home's instance: the
// stable launcher, this instance's private state after `--`, and whatever the
// unit's own flags are.
func managedSpec(home string, inst Instance, carried ...string) UnitSpec {
	paths := PathsForInstance(home, inst)
	return UnitSpec{
		Instance:           inst,
		Webbridge:          "/opt/install/webbridge",
		Marshal:            "/opt/install/marshal",
		Paths:              paths,
		Env:                map[string]string{"PATH": "/usr/bin:/bin"},
		IdleSessionTimeout: 30 * time.Minute,
		Carried:            carried,
	}
}

// isolateUnits gives one test its own unit directory, so a unit another test
// wrote is never a candidate.
func isolateUnits(t *testing.T, home string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
}

// flagIn is value of flag in args, and whether it was there.
func flagIn(args []string, flag string) (string, bool) {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			return args[i+1], true
		}
	}
	return "", false
}

// TestInstalledArgsFromASystemdUnit: a managed systemd unit's service arguments
// are read back exactly as the service manager will pass them, including a flag
// an operator added by hand — that flag is the whole point of R9.
func TestInstalledArgsFromASystemdUnit(t *testing.T) {
	home := t.TempDir()
	isolateUnits(t, home)
	paths := PathsFor(home)
	writeUnit(t, "linux", home, DefaultInstance,
		managedSpec(home, DefaultInstance, "--max-concurrent", "16").WithLauncher())

	args, err := InstalledServiceArgs("linux", home, paths.Dir)
	if err != nil {
		t.Fatalf("InstalledServiceArgs: %v", err)
	}
	if got := args[0]; got != "/opt/install/webbridge" {
		t.Errorf("args[0] = %q, want the unit's webbridge", got)
	}
	if got, ok := flagIn(args, "--max-concurrent"); !ok || got != "16" {
		t.Errorf("--max-concurrent = %q (present %v), want the unit's 16: %q", got, ok, args)
	}
	if got, ok := flagIn(args, "--socket"); !ok || got != paths.Socket {
		t.Errorf("--socket = %q (present %v), want %q", got, ok, paths.Socket)
	}
	// The launcher's own flags are not service arguments: what comes back is
	// what webbridge is run with. (--state-dir is both: the launcher takes
	// the instance's and passes a webbridge --state-dir of its own.)
	for _, launcherOnly := range []string{"--daemon-dir", "--log"} {
		if _, ok := flagIn(args, launcherOnly); ok {
			t.Errorf("the answer carries the launcher's %s: %q", launcherOnly, args)
		}
	}
}

// TestInstalledArgsFromALaunchdPlist is the same reading on macOS, whose
// ProgramArguments array is the unit's equivalent of ExecStart.
func TestInstalledArgsFromALaunchdPlist(t *testing.T) {
	home := t.TempDir()
	isolateUnits(t, home)
	paths := PathsFor(home)
	writeUnit(t, "darwin", home, DefaultInstance,
		managedSpec(home, DefaultInstance, "--max-concurrent", "16").WithLauncher())

	args, err := InstalledServiceArgs("darwin", home, paths.Dir)
	if err != nil {
		t.Fatalf("InstalledServiceArgs: %v", err)
	}
	if got, ok := flagIn(args, "--max-concurrent"); !ok || got != "16" {
		t.Errorf("--max-concurrent = %q (present %v), want the unit's 16: %q", got, ok, args)
	}
	if got, ok := flagIn(args, "--marshal-bin"); !ok || got != "/opt/install/marshal" {
		t.Errorf("--marshal-bin = %q (present %v), want the unit's own", got, ok)
	}
}

// TestUnmanagedUnitFallsBack: a unit that starts webbridge directly is the unit
// an install before generations wrote. Its arguments are still the service
// arguments, but this reader does not know that shape, so it refuses and the
// restart keeps what it has.
func TestUnmanagedUnitFallsBack(t *testing.T) {
	home := t.TempDir()
	isolateUnits(t, home)
	paths := PathsFor(home)
	writeUnit(t, "linux", home, DefaultInstance, managedSpec(home, DefaultInstance))

	_, err := InstalledServiceArgs("linux", home, paths.Dir)
	if err == nil {
		t.Fatal("an unmanaged unit's arguments were taken as a managed generation unit's")
	}
	if !strings.Contains(err.Error(), LauncherPath(paths.Dir)) {
		t.Errorf("the refusal %q does not name the launcher it looked for", err)
	}
}

// TestUnreadableUnitFallsBack: a unit this package cannot read is named in the
// refusal, so an operator knows which file to look at. A restart never fails
// because of it.
func TestUnreadableUnitFallsBack(t *testing.T) {
	t.Run("no ExecStart", func(t *testing.T) {
		home := t.TempDir()
		isolateUnits(t, home)
		paths := PathsFor(home)
		path := writeUnit(t, "linux", home, DefaultInstance, managedSpec(home, DefaultInstance).WithLauncher())
		if err := os.WriteFile(path, []byte("[Service]\nRestart=on-failure\n"), 0o644); err != nil {
			t.Fatalf("write the unreadable unit: %v", err)
		}

		_, err := InstalledServiceArgs("linux", home, paths.Dir)
		if err == nil {
			t.Fatal("a unit with no ExecStart was read as a managed generation unit")
		}
		if !strings.Contains(err.Error(), path) {
			t.Errorf("the refusal %q does not name %s", err, path)
		}
	})

	t.Run("no read permission", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root reads a 0600 file it does not own")
		}
		home := t.TempDir()
		isolateUnits(t, home)
		paths := PathsFor(home)
		path := writeUnit(t, "linux", home, DefaultInstance, managedSpec(home, DefaultInstance).WithLauncher())
		if err := os.Chmod(path, 0o000); err != nil {
			t.Fatalf("make the unit unreadable: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0o644) })

		_, err := InstalledServiceArgs("linux", home, paths.Dir)
		if err == nil {
			t.Fatal("an unreadable unit was read")
		}
		if !strings.Contains(err.Error(), path) {
			t.Errorf("the refusal %q does not name %s", err, path)
		}
	})
}

// TestOtherInstanceUnitIsNotUsed: two daemons share a machine's unit directory,
// and each restart must read its own. A unit whose launcher is another
// instance's is not this daemon's, and one whose arguments name another
// instance is refused rather than run.
func TestOtherInstanceUnitIsNotUsed(t *testing.T) {
	home := t.TempDir()
	isolateUnits(t, home)
	other, err := ParseInstance("work")
	if err != nil {
		t.Fatalf("ParseInstance: %v", err)
	}
	// Only the other instance has a unit. The default daemon's restart must
	// not take it.
	writeUnit(t, "linux", home, other,
		managedSpec(home, other, "--max-concurrent", "16").WithLauncher())

	args, err := InstalledServiceArgs("linux", home, PathsFor(home).Dir)
	if err == nil {
		t.Fatalf("the default daemon took instance work's arguments: %q", args)
	}

	// With its own unit in place, each instance reads its own.
	writeUnit(t, "linux", home, DefaultInstance,
		managedSpec(home, DefaultInstance, "--max-concurrent", "8").WithLauncher())
	own, err := InstalledServiceArgs("linux", home, PathsFor(home).Dir)
	if err != nil {
		t.Fatalf("InstalledServiceArgs: %v", err)
	}
	if got, _ := flagIn(own, "--max-concurrent"); got != "8" {
		t.Errorf("the default daemon read --max-concurrent %q, want its own 8", got)
	}
	theirs, err := InstalledServiceArgs("linux", home, PathsForInstance(home, other).Dir)
	if err != nil {
		t.Fatalf("InstalledServiceArgs for instance work: %v", err)
	}
	if got, _ := flagIn(theirs, "--max-concurrent"); got != "16" {
		t.Errorf("instance work read --max-concurrent %q, want its own 16", got)
	}

	// A unit filed under one instance's name but carrying another's
	// arguments is refused: the launcher would serve the wrong daemon.
	bad := managedSpec(home, other, "--max-concurrent", "16").WithLauncher()
	bad.Instance = DefaultInstance
	if err := os.WriteFile(mustUnitPath(t, "linux", home, DefaultInstance), SystemdUnit(bad), 0o644); err != nil {
		t.Fatalf("write the mismatched unit: %v", err)
	}
	if _, err := InstalledServiceArgs("linux", home, PathsFor(home).Dir); err == nil {
		t.Fatal("a unit naming another instance's launcher directory and instance was used")
	}
}

// TestPendingArgsNamesABareFlagTheUnitAdds: a flag the unit gains and a flag it
// loses are both changes the next restart makes, and a bare flag carries no
// value on either side, so presence alone has to be what is compared.
func TestPendingArgsNamesABareFlagTheUnitAdds(t *testing.T) {
	installed := []string{"--socket", "/run/marshal/web.sock", "--tunnels"}
	running := []string{"--socket", "/run/marshal/web.sock"}
	pending := PendingServiceArgs(installed, running)
	if len(pending) != 1 {
		t.Fatalf("pending = %+v, want just --tunnels", pending)
	}
	if got := pending[0]; got.Flag != "--tunnels" || got.Running != "" || got.Installed != "" || got.Dropped {
		t.Errorf("pending[0] = %+v, want a bare --tunnels the unit adds", got)
	}

	// The flag on both sides is not a change, and one the unit drops is.
	if got := PendingServiceArgs(installed, append([]string(nil), installed...)); len(got) != 0 {
		t.Errorf("pending = %+v, want none when the unit and the process agree on --tunnels", got)
	}
	dropped := PendingServiceArgs(running, installed)
	if len(dropped) != 1 || dropped[0].Flag != "--tunnels" || !dropped[0].Dropped {
		t.Errorf("pending = %+v, want a dropped --tunnels", dropped)
	}
}

// TestPendingArgsNamesAUnitStudioDir: the restart pins --studio-dir only when
// the unit names none. A unit that names its own keeps it, so that one the next
// restart does apply, and status says so.
func TestPendingArgsNamesAUnitStudioDir(t *testing.T) {
	// The common managed case: the process carries the pinned Studio and the
	// unit names none, so there is nothing to report.
	pinned := []string{"--socket", "/run/marshal/web.sock", "--studio-dir", "/opt/pair/studio"}
	if got := PendingServiceArgs([]string{"--socket", "/run/marshal/web.sock"}, pinned); len(got) != 0 {
		t.Errorf("pending = %+v, want none for a Studio the restart pins", got)
	}
	// A unit with its own Studio wins at the restart: that is a change.
	own := []string{"--socket", "/run/marshal/web.sock", "--studio-dir", "/srv/unit/studio"}
	got := PendingServiceArgs(own, pinned)
	if len(got) != 1 {
		t.Fatalf("pending = %+v, want just --studio-dir", got)
	}
	if p := got[0]; p.Flag != "--studio-dir" || p.Running != "/opt/pair/studio" || p.Installed != "/srv/unit/studio" {
		t.Errorf("pending[0] = %+v, want the unit's Studio against the pinned one", p)
	}
	// --marshal-bin is rewritten by the launcher from the pair, never from the
	// unit, so a unit that names a different one is not a change either.
	withBin := []string{"--socket", "/run/marshal/web.sock", "--marshal-bin", "/opt/install/marshal"}
	runBin := []string{"--socket", "/run/marshal/web.sock", "--marshal-bin", "/opt/pair/marshal"}
	if got := PendingServiceArgs(withBin, runBin); len(got) != 0 {
		t.Errorf("pending = %+v, want none for a --marshal-bin the launcher rewrites", got)
	}
}

// TestPendingArgsIgnoreRepeatedFlagOrder: two --project values are a set, so
// reordering them in the unit is not a change and must not be reported as two.
func TestPendingArgsIgnoreRepeatedFlagOrder(t *testing.T) {
	installed := []string{"--project", "/srv/b", "--project", "/srv/a"}
	running := []string{"--project", "/srv/a", "--project", "/srv/b"}
	if got := PendingServiceArgs(installed, running); len(got) != 0 {
		t.Errorf("pending = %+v, want none for the same projects in another order", got)
	}
	// A different set is still a change.
	changed := []string{"--project", "/srv/a", "--project", "/srv/c"}
	got := PendingServiceArgs(installed, changed)
	if len(got) != 1 || got[0].Flag != "--project" {
		t.Fatalf("pending = %+v, want just --project", got)
	}
	if want := "/srv/a /srv/c"; got[0].Running != want {
		t.Errorf("running = %q, want the values in a stable order %q", got[0].Running, want)
	}
}

// mustUnitPath is where the manager for inst would look, for the tests that
// write a unit by hand.
func mustUnitPath(t *testing.T, goos, home string, inst Instance) string {
	t.Helper()
	m, err := newManagerInstance(goos, home, inst)
	if err != nil {
		t.Fatalf("newManagerInstance(%q): %v", goos, err)
	}
	if err := os.MkdirAll(m.UnitDir, 0o755); err != nil {
		t.Fatalf("make unit dir: %v", err)
	}
	return m.UnitPath()
}
