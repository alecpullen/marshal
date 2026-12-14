package daemon

// The launcher fixture with a unit edited between two activations: what the
// launcher is told to run is the unit's arguments as they stand at that
// activation, so a flag an operator changed there applies at the next deploy
// (fast-restart R9). No service-manager restart is involved, which is the point:
// one of those ends every agent.

import (
	"testing"
)

// TestDrainLauncherTakesAnEditedUnitsArguments walks one instance through two
// activations with the unit edited between them. The first activation hands the
// launcher --max-concurrent 8, the second 16, and the flag is applied each time
// without the service being restarted by hand.
func TestDrainLauncherTakesAnEditedUnitsArguments(t *testing.T) {
	home := t.TempDir()
	isolateUnits(t, home)
	paths := PathsFor(home)
	launcher := LauncherPath(paths.Dir)

	writeUnit(t, "linux", home, DefaultInstance,
		managedSpec(home, DefaultInstance, "--max-concurrent", "8").WithLauncher())
	first, err := InstalledServiceArgs("linux", home, paths.Dir)
	if err != nil {
		t.Fatalf("read the installed unit: %v", err)
	}
	if got, _ := flagIn(first, "--max-concurrent"); got != "8" {
		t.Fatalf("the first activation carries --max-concurrent %q, want the unit's 8", got)
	}

	// The operator edits the flag in the unit — the change that on 12 December
	// could only be applied by `systemctl --user restart`.
	writeUnit(t, "linux", home, DefaultInstance,
		managedSpec(home, DefaultInstance, "--max-concurrent", "16").WithLauncher())
	second, err := InstalledServiceArgs("linux", home, paths.Dir)
	if err != nil {
		t.Fatalf("read the edited unit: %v", err)
	}
	if got, _ := flagIn(second, "--max-concurrent"); got != "16" {
		t.Fatalf("the second activation carries --max-concurrent %q, want the edited 16", got)
	}

	// What the launcher starts is what the unit says: the entry an activation
	// hands over carries the edited flag after its `--`, with the launcher's
	// own state before it.
	argv := ActivationEntry(LaunchEntry{
		Dir:      paths.Dir,
		StateDir: paths.StateDir,
		Log:      paths.Log,
		Args:     second,
	}, "").Argv()
	if argv[0] != launcher {
		t.Errorf("the launch runs %q, want the instance's stable launcher %q", argv[0], launcher)
	}
	sep := indexOf(argv, "--")
	if sep < 0 {
		t.Fatalf("the launch has no `--` before the service arguments: %q", argv)
	}
	service := argv[sep+1:]
	if got, _ := flagIn(service, "--max-concurrent"); got != "16" {
		t.Errorf("the launch carries --max-concurrent %q, want the edited 16: %q", got, argv)
	}
	// The launcher's own flags stay out of the service arguments.
	for _, launcherOnly := range []string{"--daemon-dir", "--log"} {
		if _, ok := flagIn(service, launcherOnly); ok {
			t.Errorf("the service arguments carry the launcher's %s: %q", launcherOnly, argv)
		}
	}
}
