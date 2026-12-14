package main

// A restart takes the installed unit's arguments (fast-restart R9): the
// activation the launcher performs and the re-execution of a running build both
// start the new process with what the unit holds, so a flag changed there
// applies at the next deploy — with no service-manager restart that would end
// every agent. What cannot be used keeps the arguments the retiring process was
// started with, and says why.

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"marshal/internal/daemon"
	"marshal/web/bridge/drainstate"
)

// isolateInstalledUnit gives one test its own home, so the unit it writes is the
// only one a restart can find. The daemon reads its unit through the home
// directory, so this is what keeps one test's edit out of another's.
func isolateInstalledUnit(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	for _, key := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "MARSHAL_CONFIG_DIR", "MARSHAL_DATA_DIR"} {
		t.Setenv(key, "")
	}
}

// managedUnit is the unit a managed install writes for the daemon in daemonDir:
// the stable launcher, this instance's private state, the service arguments,
// and — in carried — a flag an operator added or changed by hand, which is the
// case R9 is about.
func managedUnit(daemonDir, stateDir string, carried ...string) daemon.UnitSpec {
	return daemon.UnitSpec{
		Webbridge: "/opt/install/webbridge",
		Marshal:   "/opt/install/marshal",
		Paths: daemon.Paths{
			Dir:      daemonDir,
			Socket:   filepath.Join(daemonDir, "marshal.sock"),
			StateDir: stateDir,
			Registry: filepath.Join(daemonDir, "fleet.json"),
			Log:      filepath.Join(daemonDir, "webbridge.log"),
		},
		IdleSessionTimeout: 30 * time.Minute,
		Carried:            carried,
	}
}

// installUnit writes spec where the service manager reads it, on this platform.
func installUnit(t *testing.T, spec daemon.UnitSpec) string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("home directory: %v", err)
	}
	m, err := daemon.NewManager(home)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if err := os.MkdirAll(m.UnitDir, 0o755); err != nil {
		t.Fatalf("make the unit directory: %v", err)
	}
	rendered := daemon.SystemdUnit(spec.WithLauncher())
	if runtime.GOOS == "darwin" {
		rendered = daemon.LaunchdPlist(spec.WithLauncher())
	}
	if err := os.WriteFile(m.UnitPath(), rendered, 0o644); err != nil {
		t.Fatalf("write the unit: %v", err)
	}
	return m.UnitPath()
}

// argValue is the value flag carries in args, and whether it is there at all.
func argValue(args []string, flag string) (string, bool) {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			return args[i+1], true
		}
	}
	return "", false
}

// installLauncher puts the stable entry point an activation hands over to where
// the instance's unit starts it.
func installLauncher(t *testing.T, inst *activationInstance) {
	t.Helper()
	if err := os.MkdirAll(daemon.LauncherDir(inst.daemonDir), 0o700); err != nil {
		t.Fatalf("make the launcher directory: %v", err)
	}
	writeScript(t, daemon.LauncherPath(inst.daemonDir), "#!/bin/sh\nexit 0\n")
}

// TestActivationTakesTheUnitsMaxConcurrent: the activation hands the launcher
// the unit's arguments, not the ones the retiring daemon was started with, so a
// --max-concurrent raised in the unit applies without ending every agent.
func TestActivationTakesTheUnitsMaxConcurrent(t *testing.T) {
	inst := newActivationInstance(t, testBinary(t))
	isolateInstalledUnit(t)
	inst.saveRecord(drainstate.PhaseActivating, false)
	installLauncher(t, inst)
	installUnit(t, managedUnit(inst.daemonDir, inst.stateDir, "--max-concurrent", "16"))

	cfg := config{socket: inst.socket, stateDir: inst.stateDir}
	running := append(inst.serviceArgs("/opt/install/marshal"), "--max-concurrent", "8")
	entry, ok, err := activationEntry(cfg, running, inst.studio)
	if err != nil || !ok {
		t.Fatalf("the activation was not handed over: ok = %v, err = %v", ok, err)
	}
	if got, _ := argValue(entry.Args, "--max-concurrent"); got != "16" {
		t.Errorf("the activation runs --max-concurrent %q, want the unit's 16: %q", got, entry.Args)
	}
	if got, _ := argValue(entry.Args, "--socket"); got != inst.socket {
		t.Errorf("the activation runs --socket %q, want the unit's %q", got, inst.socket)
	}
}

// TestReexecTakesTheUnitsArguments: a restart that re-executes the running
// build runs the unit's arguments too. The binary is the one being executed,
// and everything else is the unit's.
func TestReexecTakesTheUnitsArguments(t *testing.T) {
	inst := newActivationInstance(t, testBinary(t))
	isolateInstalledUnit(t)
	installUnit(t, managedUnit(inst.daemonDir, inst.stateDir, "--max-concurrent", "16"))

	cfg := config{socket: inst.socket, stateDir: inst.stateDir, marshalBin: "/pair/own/marshal"}
	argv := reexecArgs(cfg, "/build/new/webbridge", inst.studio)
	if len(argv) == 0 {
		t.Fatal("the re-exec keeps the running arguments, want the installed unit's")
	}
	if argv[0] != "/build/new/webbridge" {
		t.Errorf("argv[0] = %q, want the build being executed", argv[0])
	}
	if got, _ := argValue(argv, "--max-concurrent"); got != "16" {
		t.Errorf("the re-exec runs --max-concurrent %q, want the unit's 16: %q", got, argv)
	}
	if got, _ := argValue(argv, "--socket"); got != inst.socket {
		t.Errorf("the re-exec runs --socket %q, want the unit's %q", got, inst.socket)
	}
	// The launcher's own flags are not service arguments.
	for _, launcherOnly := range []string{"--daemon-dir", "--log"} {
		if _, ok := argValue(argv, launcherOnly); ok {
			t.Errorf("the re-exec carries the launcher's %s: %q", launcherOnly, argv)
		}
	}
}

// TestStudioDirStaysPinned: the Studio a managed unit serves is not beside the
// staged pair's copy of webbridge, so a restart pins the one the retiring
// daemon resolved — unless the unit names its own, which is the unit's setting
// to make.
func TestStudioDirStaysPinned(t *testing.T) {
	t.Run("the unit names none", func(t *testing.T) {
		inst := newActivationInstance(t, testBinary(t))
		isolateInstalledUnit(t)
		inst.saveRecord(drainstate.PhaseActivating, false)
		installLauncher(t, inst)
		installUnit(t, managedUnit(inst.daemonDir, inst.stateDir, "--max-concurrent", "16"))
		cfg := config{socket: inst.socket, stateDir: inst.stateDir, marshalBin: "/pair/own/marshal"}

		entry, ok, err := activationEntry(cfg, inst.serviceArgs("/opt/install/marshal"), inst.studio)
		if err != nil || !ok {
			t.Fatalf("the activation was not handed over: ok = %v, err = %v", ok, err)
		}
		if got, _ := argValue(entry.Args, "--studio-dir"); got != inst.studio {
			t.Errorf("the activation runs --studio-dir %q, want the pinned %q", got, inst.studio)
		}
		if got, _ := argValue(reexecArgs(cfg, "/build/new/webbridge", inst.studio), "--studio-dir"); got != inst.studio {
			t.Errorf("the re-exec runs --studio-dir %q, want the pinned %q", got, inst.studio)
		}
	})

	t.Run("the unit names its own", func(t *testing.T) {
		inst := newActivationInstance(t, testBinary(t))
		isolateInstalledUnit(t)
		inst.saveRecord(drainstate.PhaseActivating, false)
		installLauncher(t, inst)
		own := writeStudioIndex(t, t.TempDir())
		spec := managedUnit(inst.daemonDir, inst.stateDir, "--max-concurrent", "16")
		spec.StudioDir = own
		installUnit(t, spec)
		cfg := config{socket: inst.socket, stateDir: inst.stateDir, marshalBin: "/pair/own/marshal"}

		entry, ok, err := activationEntry(cfg, inst.serviceArgs("/opt/install/marshal"), inst.studio)
		if err != nil || !ok {
			t.Fatalf("the activation was not handed over: ok = %v, err = %v", ok, err)
		}
		if got, _ := argValue(entry.Args, "--studio-dir"); got != own {
			t.Errorf("the activation runs --studio-dir %q, want the unit's own %q", got, own)
		}
	})
}

// TestReexecKeepsTheRunningMarshalBin: a re-exec does not go through the
// launcher, which is what rewrites --marshal-bin to a verified pair's host
// marshal, so it keeps supervising the pair it is already running rather than
// the installed marshal the unit names.
func TestReexecKeepsTheRunningMarshalBin(t *testing.T) {
	inst := newActivationInstance(t, testBinary(t))
	isolateInstalledUnit(t)
	installUnit(t, managedUnit(inst.daemonDir, inst.stateDir))

	cfg := config{socket: inst.socket, stateDir: inst.stateDir, marshalBin: "/pair/own/marshal"}
	argv := reexecArgs(cfg, "/build/new/webbridge", inst.studio)
	if got, _ := argValue(argv, "--marshal-bin"); got != "/pair/own/marshal" {
		t.Errorf("the re-exec runs --marshal-bin %q, want the running pair's: %q", got, argv)
	}
}

// TestBadUnitArgumentsKeepTheOldArguments: a unit an operator mistyped must not
// take the daemon down at the next deploy. The restart keeps the arguments it
// already has and says why.
func TestBadUnitArgumentsKeepTheOldArguments(t *testing.T) {
	inst := newActivationInstance(t, testBinary(t))
	isolateInstalledUnit(t)
	inst.saveRecord(drainstate.PhaseActivating, false)
	installLauncher(t, inst)
	installUnit(t, managedUnit(inst.daemonDir, inst.stateDir, "--max-concurrent", "sixteen"))

	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	cfg := config{socket: inst.socket, stateDir: inst.stateDir, marshalBin: "/pair/own/marshal"}
	running := append(inst.serviceArgs("/opt/install/marshal"), "--max-concurrent", "8")
	entry, ok, err := activationEntry(cfg, running, inst.studio)
	if err != nil || !ok {
		t.Fatalf("the activation was not handed over: ok = %v, err = %v", ok, err)
	}
	if got, _ := argValue(entry.Args, "--max-concurrent"); got != "8" {
		t.Errorf("the activation ran a unit whose arguments do not parse: --max-concurrent %q: %q", got, entry.Args)
	}
	if argv := reexecArgs(cfg, "/build/new/webbridge", inst.studio); argv != nil {
		t.Errorf("the re-exec ran a unit whose arguments do not parse: %q", argv)
	}
	for _, want := range []string{"max-concurrent", "keeps the arguments"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("the warning does not name %q: %s", want, logs.String())
		}
	}
}
