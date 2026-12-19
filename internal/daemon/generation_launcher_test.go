package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge"
	"marshal/web/bridge/contract"
	"marshal/web/bridge/drainstate"
)

// TestDrainLauncher is the managed-generation fixture: the stable entry point
// every installed unit starts, the single launch attempt it consumes, and the
// offline recovery an operator runs when that attempt did not reach readiness.
// It drives both unit renderers and a real subprocess, so the selection is
// observed where it happens rather than asserted against the code that made
// it.
func TestDrainLauncher(t *testing.T) {
	t.Run("both renderers name the stable entry point", func(t *testing.T) {
		for _, goos := range []string{"linux", "darwin"} {
			for _, inst := range []Instance{DefaultInstance, "work"} {
				goos, inst := goos, inst
				t.Run(goos+"/"+inst.String(), func(t *testing.T) {
					// Paths a unit has to escape: a space, an ampersand, a
					// quote and the percent systemd reads as a specifier.
					paths := Paths{
						Dir:        "/data/a & b/daemon",
						Socket:     "/data/a & b/daemon/marshal.sock",
						StateDir:   "/data/a & b/daemon/state 50%",
						Registry:   "/data/a & b/daemon/fleet.json",
						Log:        "/data/a & b/daemon/webbridge 100%.log",
						SecretsKey: "/data/a & b/daemon/secrets 50%.key",
					}
					direct := UnitSpec{
						Instance:           inst,
						Webbridge:          "/opt/my marshal/bin/webbridge",
						Marshal:            `/opt/ma%rshal's "marshal" & co/bin/marshal`,
						Paths:              paths,
						Env:                map[string]string{"PATH": "/usr/bin:/opt/a & b/bin"},
						IdleSessionTimeout: 45 * time.Minute,
					}
					managed := direct.WithLauncher()

					argv := managed.Command()
					want := []string{LauncherPath(paths.Dir), "daemon", LaunchGenerationCommand}
					if len(argv) < len(want) || !equalStrings(argv[:len(want)], want) {
						t.Fatalf("argv = %q, want it to begin %q", argv, want)
					}
					// The instance's private state is explicit, before the
					// separator, so the launcher never has to infer it.
					for flag, value := range map[string]string{
						"--daemon-dir": paths.Dir,
						"--state-dir":  paths.StateDir,
						"--log":        paths.Log,
					} {
						if got, ok := flagValue(argv, flag); !ok || got != value {
							t.Errorf("argv %s = %q (present %v), want %q", flag, got, ok, value)
						}
					}
					if inst.IsDefault() {
						if _, ok := flagValue(argv, "--instance"); ok {
							t.Errorf("the default instance's argv names --instance: %q", argv)
						}
					} else if got, ok := flagValue(argv, "--instance"); !ok || got != inst.Name() {
						t.Errorf("argv --instance = %q (present %v), want %q", got, ok, inst.Name())
					}

					// Every original service argument follows the separator,
					// verbatim and in order.
					sep := indexOf(argv, "--")
					if sep < 0 {
						t.Fatalf("argv has no -- separator: %q", argv)
					}
					if got, wantArgs := argv[sep+1:], direct.Command(); !equalStrings(got, wantArgs) {
						t.Errorf("args after -- = %q, want the service arguments %q", got, wantArgs)
					}

					// The renderers round-trip that argv through the platforms'
					// own quoting, so a path with a space survives.
					var rendered []byte
					var unitPath string
					if goos == "darwin" {
						rendered, unitPath = LaunchdPlist(managed), filepath.Join(t.TempDir(), "unit.plist")
					} else {
						rendered, unitPath = SystemdUnit(managed), filepath.Join(t.TempDir(), "unit.service")
					}
					if err := os.WriteFile(unitPath, rendered, 0o644); err != nil {
						t.Fatal(err)
					}
					parsed, err := unitProgramArgs(goos, unitPath)
					if err != nil {
						t.Fatalf("read the rendered unit back: %v", err)
					}
					if !equalStrings(parsed, argv) {
						t.Errorf("the unit runs\n%q\nwant\n%q", parsed, argv)
					}

					// The launcher reads its own invocation back into the state
					// and arguments the unit wrote.
					entry, err := ParseLaunchGeneration(parsed[2:])
					if err != nil {
						t.Fatalf("parse the launcher invocation: %v", err)
					}
					if entry.Instance != inst || entry.Dir != paths.Dir || entry.StateDir != paths.StateDir || entry.Log != paths.Log {
						t.Errorf("entry = %+v, want instance %q, dir %q, state %q, log %q", entry, inst, paths.Dir, paths.StateDir, paths.Log)
					}
					if !equalStrings(entry.Args, direct.Command()) {
						t.Errorf("entry args = %q, want %q", entry.Args, direct.Command())
					}
				})
			}
		}
	})

	t.Run("collision detection reads through the separator", func(t *testing.T) {
		home := t.TempDir()
		unitDir := filepath.Join(home, "units")
		if err := os.MkdirAll(unitDir, 0o755); err != nil {
			t.Fatal(err)
		}
		a := &Manager{GOOS: "linux", Home: home, UID: 501, UnitDir: unitDir, Instance: "a"}
		owned := UnitSpec{
			Instance:    "a",
			Webbridge:   "/opt/webbridge",
			Marshal:     "/opt/marshal",
			Paths:       PathsForInstance(home, "a"),
			WebListen:   "127.0.0.1:7801",
			ProjectsDir: "/data/projects a",
		}.WithLauncher()
		if err := os.WriteFile(a.UnitPath(), SystemdUnit(owned), 0o644); err != nil {
			t.Fatal(err)
		}

		b := &Manager{GOOS: "linux", Home: home, UID: 501, UnitDir: unitDir, Instance: "b"}
		other := UnitSpec{
			Instance:    "b",
			Webbridge:   "/opt/webbridge",
			Marshal:     "/opt/marshal",
			Paths:       PathsForInstance(home, "b"),
			WebListen:   "127.0.0.1:7802",
			ProjectsDir: "/data/projects b",
		}.WithLauncher()
		if err := b.CheckCollisions(other); err != nil {
			t.Fatalf("two distinct launcher units collided: %v", err)
		}
		clash := other
		clash.Paths.Socket = owned.Paths.Socket
		err := b.CheckCollisions(clash)
		if err == nil || !strings.Contains(err.Error(), "answers on") {
			t.Fatalf("CheckCollisions = %v, want the socket %q refused", err, owned.Paths.Socket)
		}
	})

	t.Run("an approved activation consumes one attempt", func(t *testing.T) {
		f := newLaunchFixture(t, DefaultInstance)
		f.saveRecord(drainstate.PhaseActivating, false, f.candidate.Pair, "drain-1")
		ran := captureLaunchExec(t)

		entry := f.entry()
		decision, err := PrepareGeneration(entry)
		if err != nil {
			t.Fatalf("PrepareGeneration: %v", err)
		}
		if decision.Recovery {
			t.Fatalf("an approved activation went to recovery: %s", decision.Reason)
		}
		if decision.Pair.ID != f.candidate.ID {
			t.Errorf("decision pair = %q, want the staged candidate %q", decision.Pair.ID, f.candidate.ID)
		}
		if decision.Bridge != f.candidate.Bridge.Path {
			t.Errorf("decision bridge = %q, want the staged copy %q", decision.Bridge, f.candidate.Bridge.Path)
		}
		// The paired host marshal replaces the installed one the unit named.
		if got, ok := flagValue(decision.Args, "--marshal-bin"); !ok || got != f.candidate.Marshal.Path {
			t.Errorf("candidate --marshal-bin = %q (present %v), want the staged marshal %q", got, ok, f.candidate.Marshal.Path)
		}
		if strings.Contains(strings.Join(decision.Args, " "), "/opt/install/marshal") {
			t.Errorf("the candidate still names the installed marshal: %q", decision.Args)
		}

		if err := ExecGeneration(decision); err != nil {
			t.Fatalf("exec the candidate: %v", err)
		}
		if len(*ran) != 1 {
			t.Fatalf("the candidate ran %d times, want exactly one: %v", len(*ran), *ran)
		}
		if !strings.HasPrefix((*ran)[0], f.candidate.Bridge.Path) {
			t.Errorf("the candidate that ran was %q, want %q", (*ran)[0], f.candidate.Bridge.Path)
		}

		rec := f.record()
		if !rec.LaunchAttempt {
			t.Errorf("the launch attempt was not recorded as consumed: %+v", rec)
		}
		if rec.Phase != drainstate.PhaseActivating {
			t.Errorf("phase = %q, want %q: a launch is not an admission", rec.Phase, drainstate.PhaseActivating)
		}
	})

	t.Run("a consumed attempt exits into operator recovery", func(t *testing.T) {
		f := newLaunchFixture(t, "work")
		f.saveRecord(drainstate.PhaseActivating, true, f.candidate.Pair, "drain-9")
		ran := captureLaunchExec(t)

		var stderr strings.Builder
		if err := RunGenerationLaunch(f.entry(), &stderr); err != nil {
			t.Fatalf("launch-generation = %v, want a successful exit into operator recovery", err)
		}
		if len(*ran) != 0 {
			t.Fatalf("a consumed attempt re-executed the candidate: %v", *ran)
		}
		rec := f.record()
		if rec.Phase != drainstate.PhaseActivating || !rec.LaunchAttempt {
			t.Errorf("record = %+v: admission must stay closed and the attempt stay consumed", rec)
		}
		for _, want := range []string{"marshal daemon recover --drain drain-9 --target", f.paths.Log, "readiness"} {
			if !strings.Contains(stderr.String(), want) {
				t.Errorf("the offline reason %q does not name %q", stderr.String(), want)
			}
		}
		if !strings.Contains(rec.Error, "readiness") || !strings.Contains(rec.Error, f.paths.Log) {
			t.Errorf("the recorded failure %q does not name the missing readiness and the service log", rec.Error)
		}

		// A service manager that tries once more must not loop: the second
		// launch also exits successfully and still execs nothing.
		if err := RunGenerationLaunch(f.entry(), io.Discard); err != nil {
			t.Fatalf("second launch-generation = %v, want success", err)
		}
		if len(*ran) != 0 {
			t.Errorf("the second launch ran the candidate: %v", *ran)
		}
	})

	t.Run("refusals", func(t *testing.T) {
		t.Run("recovery is for a failed activation only", func(t *testing.T) {
			f := newLaunchFixture(t, DefaultInstance)
			f.saveRecord(drainstate.PhaseDraining, false, f.candidate.Pair, "drain-1")
			ran := captureLaunchExec(t)
			if _, err := RecoverGeneration(f.entry(), "drain-1", f.candidate.ID); err == nil ||
				!strings.Contains(err.Error(), "failed activation") {
				t.Fatalf("RecoverGeneration = %v, want a refusal naming the failed activation it handles", err)
			}
			if len(*ran) != 0 {
				t.Errorf("a refused recovery ran the candidate: %v", *ran)
			}
		})

		t.Run("a live writer wins the record", func(t *testing.T) {
			f := newLaunchFixture(t, DefaultInstance)
			f.saveRecord(drainstate.PhaseActivating, false, f.candidate.Pair, "drain-1")
			ran := captureLaunchExec(t)
			old := openDrainStore
			openDrainStore = func(dir, id string) drainRecordStore {
				return conflictingStore{drainstate.New(dir, id)}
			}
			t.Cleanup(func() { openDrainStore = old })

			if _, err := PrepareGeneration(f.entry()); !errors.Is(err, drainstate.ErrRevisionConflict) {
				t.Fatalf("PrepareGeneration = %v, want the revision conflict a live writer causes", err)
			}
			if len(*ran) != 0 {
				t.Errorf("a refused activation ran the candidate: %v", *ran)
			}
		})

		t.Run("an unverified pair is never launched", func(t *testing.T) {
			f := newLaunchFixture(t, DefaultInstance)
			f.saveRecord(drainstate.PhaseActivating, false, f.candidate.Pair, "drain-1")
			ran := captureLaunchExec(t)
			info, err := os.Stat(f.candidate.Bridge.Path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(f.candidate.Bridge.Path, append([]byte("#!/bin/sh\n"), []byte("echo replaced\n")...), info.Mode().Perm()); err != nil {
				t.Fatal(err)
			}
			_, err = PrepareGeneration(f.entry())
			if !errors.Is(err, drainstate.ErrTargetChanged) {
				t.Fatalf("PrepareGeneration = %v, want the changed target refused", err)
			}
			if len(*ran) != 0 {
				t.Errorf("an unverified pair was launched: %v", *ran)
			}
		})

		t.Run("an unknown record version is not guessed at", func(t *testing.T) {
			f := newLaunchFixture(t, DefaultInstance)
			raw := `{"schema":99,"revision":1,"instanceId":"` + f.instanceID + `","phase":"activating"}`
			if err := os.WriteFile(filepath.Join(f.paths.StateDir, "drain-"+f.instanceID+".json"), []byte(raw), 0o600); err != nil {
				t.Fatal(err)
			}
			ran := captureLaunchExec(t)
			if _, err := PrepareGeneration(f.entry()); !errors.Is(err, drainstate.ErrRecovery) {
				t.Fatalf("PrepareGeneration = %v, want the unknown record version refused", err)
			}
			if len(*ran) != 0 {
				t.Errorf("an unknown record version launched the candidate: %v", *ran)
			}
		})

		t.Run("recovery names the drain it recovers", func(t *testing.T) {
			f := newLaunchFixture(t, DefaultInstance)
			f.saveRecord(drainstate.PhaseActivating, true, f.candidate.Pair, "drain-1")
			if _, err := RecoverGeneration(f.entry(), "drain-2", f.candidate.ID); err == nil ||
				!strings.Contains(err.Error(), "drain-1") {
				t.Fatalf("RecoverGeneration = %v, want the recorded drain named", err)
			}
		})

		t.Run("recovery selects a pair that verifies", func(t *testing.T) {
			f := newLaunchFixture(t, DefaultInstance)
			f.saveRecord(drainstate.PhaseActivating, true, f.candidate.Pair, "drain-1")
			if _, err := RecoverGeneration(f.entry(), "drain-1", "sha256:0000000000000000000000000000000000000000000000000000000000000000"); err == nil {
				t.Fatal("RecoverGeneration accepted a pair this state directory does not hold")
			}
		})
	})

	t.Run("offline recovery selects a verified pair", func(t *testing.T) {
		f := newLaunchFixture(t, DefaultInstance)
		f.saveRecord(drainstate.PhaseActivating, true, f.candidate.Pair, "drain-4")
		// The pair staged before the candidate is the way back.
		previous := f.stage(t.TempDir(), "dev-previous")
		ran := captureLaunchExec(t)

		recovered, err := RecoverGeneration(f.entry(), "drain-4", previous.ID)
		if err != nil {
			t.Fatalf("RecoverGeneration: %v", err)
		}
		if recovered.Pair.ID != previous.ID || recovered.Failed.ID != f.candidate.ID {
			t.Errorf("recovered %q (failed %q), want %q back from %q", recovered.Pair.ID, recovered.Failed.ID, previous.ID, f.candidate.ID)
		}
		rec := f.record()
		if rec.Phase != drainstate.PhaseActive {
			t.Errorf("phase = %q, want %q: the recovered pair serves", rec.Phase, drainstate.PhaseActive)
		}
		if rec.Target.ID != previous.ID || rec.LaunchAttempt {
			t.Errorf("record = %+v, want target %q with a fresh attempt", rec, previous.ID)
		}

		decision, err := PrepareGeneration(f.entry())
		if err != nil {
			t.Fatalf("PrepareGeneration after recovery: %v", err)
		}
		if decision.Bridge != previous.Bridge.Path {
			t.Errorf("the launch after recovery runs %q, want %q", decision.Bridge, previous.Bridge.Path)
		}
		if err := ExecGeneration(decision); err != nil {
			t.Fatalf("exec the recovered pair: %v", err)
		}
		if len(*ran) != 1 || !strings.HasPrefix((*ran)[0], previous.Bridge.Path) {
			t.Errorf("the recovered pair ran %v, want one run of %q", *ran, previous.Bridge.Path)
		}

		// The same evidence is readable with the socket down: it is offered as
		// the record on disk, never as permission to start a live owner.
		state := ReadGenerationState(f.paths)
		if !state.RecordPresent || state.RecordPhase != drainstate.PhaseActive || state.Record.Target.ID != previous.ID {
			t.Errorf("offline generation state = %+v, want the recovered active pair", state)
		}
		if state.Selected.ID != previous.ID {
			t.Errorf("offline selected pair = %q, want %q", state.Selected.ID, previous.ID)
		}
	})

	t.Run("adoption carries the running unit forward", func(t *testing.T) {
		home := t.TempDir()
		paths := PathsForInstance(home, DefaultInstance)
		if err := os.MkdirAll(paths.StateDir, 0o700); err != nil {
			t.Fatal(err)
		}
		instanceID := strings.Repeat("cd", 16)
		if err := os.WriteFile(filepath.Join(paths.StateDir, "instance-id"), []byte(instanceID), 0o600); err != nil {
			t.Fatal(err)
		}
		// The staged candidate is the pair the managed service will run.
		src := t.TempDir()
		writeLaunchScript(t, filepath.Join(src, "marshal"), "#!/bin/sh\necho \"marshal dev-adopt\"\n")
		writeLaunchScript(t, filepath.Join(src, "webbridge"), "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo \"webbridge dev-adopt\"; exit 0; fi\necho \"$0 $@\"\n")
		candidate, err := drainstate.StagePair(paths.StateDir, src)
		if err != nil {
			t.Fatalf("stage the candidate: %v", err)
		}

		unitDir := filepath.Join(home, ".config", "systemd", "user")
		if err := os.MkdirAll(unitDir, 0o755); err != nil {
			t.Fatal(err)
		}
		run := (&fakeRunner{answers: map[string]scripted{
			"systemctl --user show --property=ActiveState,MainPID,LoadState marshal-daemon.service": {
				out: "ActiveState=active\nMainPID=4242\nLoadState=loaded\n",
			},
		}}).run
		m := &Manager{GOOS: "linux", Home: home, UID: 501, UnitDir: unitDir, Run: run}

		// The legacy unit: what an earlier release installed, with resources
		// only it knows — a webbridge in a directory with a space, its own
		// listener, projects directory and PATH.
		legacy := UnitSpec{
			Webbridge:          "/opt/legacy build/webbridge",
			Marshal:            "/opt/legacy build/marshal",
			Paths:              paths,
			Env:                map[string]string{"PATH": "/usr/bin:/opt/legacy build/bin"},
			IdleSessionTimeout: 30 * time.Minute,
			WebListen:          "127.0.0.1:7799",
			ProjectsDir:        "/data/old projects",
			SecretsKey:         paths.SecretsKey,
		}
		if err := os.WriteFile(m.UnitPath(), SystemdUnit(legacy), 0o644); err != nil {
			t.Fatal(err)
		}

		installed, ok, err := m.InstalledSpec()
		if err != nil || !ok {
			t.Fatalf("InstalledSpec = %+v, %v, %v", installed, ok, err)
		}
		if installed.Webbridge != legacy.Webbridge || installed.Marshal != legacy.Marshal ||
			installed.WebListen != legacy.WebListen || installed.ProjectsDir != legacy.ProjectsDir {
			t.Errorf("InstalledSpec = %+v, want the running unit's own resources", installed)
		}
		if installed.Env["PATH"] != legacy.Env["PATH"] {
			t.Errorf("InstalledSpec PATH = %q, want the unit's %q", installed.Env["PATH"], legacy.Env["PATH"])
		}

		// A plain install must not rewrite a running legacy unit underneath
		// itself: it names the first-adoption procedure instead.
		err = m.CheckFirstAdoption(context.Background(), legacy)
		if err == nil || !strings.Contains(err.Error(), "--adopt-generation") {
			t.Fatalf("CheckFirstAdoption = %v, want the first-adoption procedure named", err)
		}

		adopted, err := AdoptGeneration(paths, installed, nil)
		if err != nil {
			t.Fatalf("AdoptGeneration: %v", err)
		}
		if adopted.Pair.ID != candidate.ID {
			t.Errorf("adopted pair = %q, want the staged candidate %q", adopted.Pair.ID, candidate.ID)
		}
		if adopted.Launcher != LauncherPath(paths.Dir) {
			t.Errorf("launcher = %q, want %q", adopted.Launcher, LauncherPath(paths.Dir))
		}
		info, err := os.Stat(adopted.Launcher)
		if err != nil {
			t.Fatalf("the launcher was not installed: %v", err)
		}
		if info.Mode().Perm()&0o111 == 0 {
			t.Errorf("the launcher is not executable: %v", info.Mode())
		}
		if err := drainstate.VerifyInstalled(adopted.Launcher, candidate.Marshal.Digest); err != nil {
			t.Errorf("the installed launcher is not the candidate's marshal: %v", err)
		}
		// The verified active pair is seeded once.
		seeded, err := drainstate.New(paths.StateDir, instanceID).Load()
		if err != nil {
			t.Fatalf("load the seeded record: %v", err)
		}
		if seeded.Phase != drainstate.PhaseActive || seeded.Target.ID != candidate.ID {
			t.Errorf("seeded record = %+v, want the active pair %q", seeded, candidate.ID)
		}
		// Adoption is idempotent: the second run keeps the seed and the copy.
		again, err := AdoptGeneration(paths, installed, nil)
		if err != nil {
			t.Fatalf("second AdoptGeneration: %v", err)
		}
		if again.Pair.ID != candidate.ID {
			t.Errorf("the second adoption selected %q", again.Pair.ID)
		}
		reloaded, err := drainstate.New(paths.StateDir, instanceID).Load()
		if err != nil {
			t.Fatal(err)
		}
		if reloaded.Revision != seeded.Revision {
			t.Errorf("the second adoption rewrote the seed: revision %d, want %d", reloaded.Revision, seeded.Revision)
		}

		// The managed unit starts the launcher with the legacy arguments
		// verbatim, and nothing was inferred from the staged candidate's
		// directory.
		managed := adopted.Spec
		if managed.Launch == nil {
			t.Fatal("the adopted spec does not start the launcher")
		}
		if managed.Webbridge != legacy.Webbridge {
			t.Errorf("the adopted spec serves the Studio from %q, want the installed %q", managed.Webbridge, legacy.Webbridge)
		}
		argv := managed.Command()
		tail := argv[len(argv)-len(legacy.Command()):]
		if !equalStrings(tail, legacy.Command()) {
			t.Errorf("the managed unit's service arguments = %q, want the legacy %q", tail, legacy.Command())
		}
		if err := os.WriteFile(m.UnitPath(), SystemdUnit(managed), 0o644); err != nil {
			t.Fatal(err)
		}
		parsed, err := unitProgramArgs("linux", m.UnitPath())
		if err != nil {
			t.Fatalf("read the adopted unit back: %v", err)
		}
		if !equalStrings(parsed, argv) {
			t.Errorf("the adopted unit runs\n%q\nwant\n%q", parsed, argv)
		}
		if err := m.CheckFirstAdoption(context.Background(), managed); err != nil {
			t.Errorf("an adopted unit still asks for adoption: %v", err)
		}

		// And the launcher it installed launches the seeded pair.
		entry, err := ParseLaunchGeneration(parsed[2:])
		if err != nil {
			t.Fatalf("parse the adopted unit's launcher invocation: %v", err)
		}
		ran := captureLaunchExec(t)
		decision, err := PrepareGeneration(entry)
		if err != nil {
			t.Fatalf("PrepareGeneration after adoption: %v", err)
		}
		if decision.Bridge != candidate.Bridge.Path {
			t.Errorf("the adopted launch runs %q, want %q", decision.Bridge, candidate.Bridge.Path)
		}
		if err := ExecGeneration(decision); err != nil {
			t.Fatalf("exec the adopted candidate: %v", err)
		}
		if len(*ran) != 1 || !strings.HasPrefix((*ran)[0], candidate.Bridge.Path) {
			t.Errorf("the adopted candidate ran %v", *ran)
		}
	})
}

// TestDrainLauncherFailureRecovery is the recovery half of the managed
// fixture: a candidate that was staged, verified and executed but never
// reported readiness. It covers the four things the acceptance plan names —
// the failed exec, the service manager's second invocation, the offline status
// an operator reads with the socket down, and the explicit recovery that
// selects a compatible verified pair — and counts the launches so a relaunch
// loop cannot hide in a passing assertion.
func TestDrainLauncherFailureRecovery(t *testing.T) {
	t.Run("a failed exec is recorded once and never retried", func(t *testing.T) {
		f := newLaunchFixture(t, DefaultInstance)
		f.saveRecord(drainstate.PhaseActivating, false, f.candidate.Pair, "drain-5")
		attempts := failLaunchExec(t, errors.New("exec format error"))

		err := RunGenerationLaunch(f.entry(), io.Discard)
		if err == nil || !strings.Contains(err.Error(), "exec") {
			t.Fatalf("launch-generation = %v, want the exec failure reported", err)
		}
		if *attempts != 1 {
			t.Fatalf("the candidate was executed %d times, want exactly one attempt", *attempts)
		}
		rec := f.record()
		if !rec.LaunchAttempt {
			t.Errorf("the attempt was not recorded as consumed: %+v", rec)
		}
		if rec.Phase != drainstate.PhaseActivating {
			t.Errorf("phase = %q, want %q: a failed exec is not an admission", rec.Phase, drainstate.PhaseActivating)
		}
		// The failure is the OS error, naming the copy that could not run, so
		// the service log a relaunch writes says what happened.
		if !strings.Contains(rec.Error, f.candidate.Bridge.Path) || !strings.Contains(rec.Error, "exec format error") {
			t.Errorf("the recorded failure %q does not name the exec and the copy", rec.Error)
		}

		// The service manager starts the launcher again. The attempt is spent,
		// so this invocation execs nothing and exits successfully into operator
		// recovery rather than trying a second time.
		var stderr strings.Builder
		if err := RunGenerationLaunch(f.entry(), &stderr); err != nil {
			t.Fatalf("the relaunch = %v, want a successful exit into operator recovery", err)
		}
		if *attempts != 1 {
			t.Errorf("the relaunch executed the candidate again: %d attempts", *attempts)
		}
		for _, want := range []string{"marshal daemon recover --drain drain-5 --target PAIR_ID", f.paths.Log} {
			if !strings.Contains(stderr.String(), want) {
				t.Errorf("the relaunch's reason %q does not name %q", stderr.String(), want)
			}
		}
		// No relaunch loop: however often the service manager tries, the count
		// stays one and every invocation exits successfully.
		for i := 0; i < 4; i++ {
			if err := RunGenerationLaunch(f.entry(), io.Discard); err != nil {
				t.Fatalf("relaunch %d = %v, want success", i+2, err)
			}
		}
		if *attempts != 1 {
			t.Fatalf("five invocations executed the candidate %d times, want one", *attempts)
		}
		if rec := f.record(); rec.Phase != drainstate.PhaseActivating || !rec.LaunchAttempt {
			t.Errorf("the relaunches changed the record: %+v", rec)
		}
	})

	t.Run("the offline status names the failure and the recovery command", func(t *testing.T) {
		f := newLaunchFixture(t, DefaultInstance)
		// An adopted instance: the stable launcher is installed and the staged
		// pair is seeded active, so the offline reader has both to report.
		legacy := UnitSpec{
			Webbridge: "/opt/install/webbridge",
			Marshal:   "/opt/install/marshal",
			Paths:     f.paths,
		}
		adopted, err := AdoptGeneration(f.paths, legacy, nil)
		if err != nil {
			t.Fatalf("AdoptGeneration: %v", err)
		}
		// The failed activation is the record the launcher leaves behind. The
		// candidate is a real subprocess, so this launch replaces no test
		// process and never reports readiness: the record stays activating.
		f.candidate = f.stage(t.TempDir(), "dev-unready")
		f.saveRecord(drainstate.PhaseActivating, false, f.candidate.Pair, "drain-6")
		ran := captureLaunchExec(t)
		if err := RunGenerationLaunch(f.entry(), io.Discard); err != nil {
			t.Fatalf("the first launch = %v, want the consumed attempt's recovery exit", err)
		}
		if len(*ran) != 1 {
			t.Fatalf("the first launch ran the candidate %d times, want one", len(*ran))
		}
		if err := RunGenerationLaunch(f.entry(), io.Discard); err != nil {
			t.Fatalf("the relaunch = %v, want success", err)
		}
		if len(*ran) != 1 {
			t.Errorf("the relaunch ran the candidate again: %v", *ran)
		}

		// The socket is down — that is the state a failed activation leaves —
		// so status is the private record plus the installed launcher.
		state := ReadGenerationState(f.paths)
		if state.Launcher != adopted.Launcher {
			t.Errorf("offline launcher = %q (%s), want %q", state.Launcher, state.LauncherErr, adopted.Launcher)
		}
		if !state.RecordPresent || state.RecordPhase != drainstate.PhaseActivating || !state.Record.LaunchAttempt {
			t.Errorf("offline record = %+v, want an activating phase with its attempt consumed", state.Record)
		}
		if !strings.Contains(state.Record.Error, "readiness") || !strings.Contains(state.Record.Error, f.paths.Log) {
			t.Errorf("offline failure %q does not name the missing readiness and the service log", state.Record.Error)
		}
		st := DrainFromGeneration(state)
		if st == nil {
			t.Fatal("the offline status carries no drain projection")
		}
		if st.Phase != contract.DrainPhaseActivating {
			t.Errorf("projected phase = %q, want %q", st.Phase, contract.DrainPhaseActivating)
		}
		if st.Target == nil || st.Target.ID != f.candidate.ID {
			t.Errorf("projected target = %+v, want the pair whose activation failed (%s)", st.Target, f.candidate.ID)
		}
		wantAction := "marshal daemon recover --drain drain-6 --target PAIR_ID"
		if st.Action != wantAction {
			t.Errorf("projected action = %q, want %q", st.Action, wantAction)
		}
		if !strings.Contains(st.Reason, f.paths.Log) {
			t.Errorf("projected reason %q does not name the service log", st.Reason)
		}
		// The document an operator pipes through a reader carries the same
		// fields, so the procedure can pin them.
		doc, err := json.Marshal(Status{SchemaVersion: StatusSchema, Drain: st})
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			`"schemaVersion":1`,
			`"phase":"activating"`,
			`"target":{"id":"`,
			`"reason":`,
			`"action":"marshal daemon recover --drain drain-6 --target PAIR_ID"`,
		} {
			if !strings.Contains(string(doc), want) {
				t.Errorf("offline status JSON lacks %s: %s", want, doc)
			}
		}
	})

	t.Run("explicit recovery selects the compatible pair and starts it once", func(t *testing.T) {
		f := newLaunchFixture(t, DefaultInstance)
		f.saveRecord(drainstate.PhaseActivating, true, f.candidate.Pair, "drain-7")
		// The pair staged before the failed one is the way back.
		previous := f.stage(t.TempDir(), "dev-previous")
		ran := captureLaunchExec(t)

		recovered, err := RecoverGeneration(f.entry(), "drain-7", previous.ID)
		if err != nil {
			t.Fatalf("RecoverGeneration: %v", err)
		}
		if recovered.Pair.ID != previous.ID || recovered.Failed.ID != f.candidate.ID {
			t.Errorf("recovered %q (failed %q), want %q back from %q",
				recovered.Pair.ID, recovered.Failed.ID, previous.ID, f.candidate.ID)
		}
		rec := f.record()
		if rec.Phase != drainstate.PhaseActive || rec.Target.ID != previous.ID || rec.LaunchAttempt {
			t.Errorf("record after recovery = %+v, want the previous pair active with a fresh attempt", rec)
		}
		// The launcher runs the recovered pair once: a recovery is not a loop,
		// and the attempt it cleared belongs to a different activation.
		decision, err := PrepareGeneration(f.entry())
		if err != nil {
			t.Fatalf("PrepareGeneration after recovery: %v", err)
		}
		if decision.Recovery {
			t.Fatalf("the recovered launch went to recovery: %s", decision.Reason)
		}
		if decision.Bridge != previous.Bridge.Path {
			t.Errorf("the launch after recovery runs %q, want %q", decision.Bridge, previous.Bridge.Path)
		}
		if err := ExecGeneration(decision); err != nil {
			t.Fatalf("exec the recovered pair: %v", err)
		}
		if len(*ran) != 1 || !strings.HasPrefix((*ran)[0], previous.Bridge.Path) {
			t.Errorf("the recovered pair ran %v, want one run of %q", *ran, previous.Bridge.Path)
		}
		// Recovery is explicit: the same operation cannot be recovered twice,
		// and the record it settled is the active one, not a failed activation.
		if _, err := RecoverGeneration(f.entry(), "drain-7", previous.ID); err == nil ||
			!strings.Contains(err.Error(), "failed activation") {
			t.Fatalf("the second recovery = %v, want the settled record refused", err)
		}
		// A pair whose copies do not verify is refused rather than launched.
		broken := f.stage(t.TempDir(), "dev-broken")
		f.saveRecord(drainstate.PhaseActivating, true, broken.Pair, "drain-8")
		info, err := os.Stat(broken.Marshal.Path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(broken.Marshal.Path, []byte("#!/bin/sh\necho replaced\n"), info.Mode().Perm()); err != nil {
			t.Fatal(err)
		}
		if _, err := RecoverGeneration(f.entry(), "drain-8", broken.ID); !errors.Is(err, drainstate.ErrTargetChanged) {
			t.Fatalf("recovery of a replaced pair = %v, want the changed target refused", err)
		}
	})
}

// TestDrainLauncherAdoptionLayouts checks that an adoption renders the layouts
// the two platforms actually install: the stable launcher at PathsForInstance's
// LauncherPath, the unit's own entry point, and the Studio the installed
// webbridge carries. A macOS signing path cannot be executed on Linux, so the
// launchd layout is asserted from the production renderer and the launcher's
// byte-for-byte copy, which is what preserves a signature.
func TestDrainLauncherAdoptionLayouts(t *testing.T) {
	for _, goos := range []string{"linux", "darwin"} {
		goos := goos
		t.Run(goos, func(t *testing.T) {
			home := t.TempDir()
			paths := PathsForInstance(home, DefaultInstance)
			if err := os.MkdirAll(paths.StateDir, 0o700); err != nil {
				t.Fatal(err)
			}
			instanceID := strings.Repeat("ef", 16)
			if err := os.WriteFile(filepath.Join(paths.StateDir, "instance-id"), []byte(instanceID), 0o600); err != nil {
				t.Fatal(err)
			}

			// The installed webbridge, and the Studio beside it that the daemon
			// serves: this is the location a macOS app bundle installs, and it
			// is beside the binary, not under the candidate's build directory.
			prefix, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(prefix, "share", "marshal", "studio"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(prefix, "share", "marshal", "studio", "index.html"), []byte("studio\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			installedWebbridge := filepath.Join(prefix, "webbridge")
			writeLaunchScript(t, installedWebbridge, "#!/bin/sh\nexit 0\n")

			// The staged candidate: a signed build is a byte-for-byte copy, so
			// the test copies bytes that are not a valid script at all and
			// checks they survive unchanged.
			src := t.TempDir()
			candidateMarshal := []byte("#!/bin/sh\necho marshal dev-adopt\n# signed: development identity\n")
			if err := os.WriteFile(filepath.Join(src, "marshal"), candidateMarshal, 0o755); err != nil {
				t.Fatal(err)
			}
			writeLaunchScript(t, filepath.Join(src, "webbridge"), "#!/bin/sh\necho webbridge dev-adopt\n")
			candidate, err := drainstate.StagePair(paths.StateDir, src)
			if err != nil {
				t.Fatalf("stage the candidate: %v", err)
			}

			unitDir := filepath.Join(home, "units")
			if err := os.MkdirAll(unitDir, 0o755); err != nil {
				t.Fatal(err)
			}
			run := (&fakeRunner{answers: map[string]scripted{
				"systemctl --user show --property=ActiveState,MainPID,LoadState marshal-daemon.service": {
					out: "ActiveState=active\nMainPID=4242\nLoadState=loaded\n",
				},
				"launchctl print gui/501/dev.marshal.daemon": {out: "state = running\n"},
			}}).run
			m := &Manager{GOOS: goos, Home: home, UID: 501, UnitDir: unitDir, Run: run}

			// The unit a release before managed generations installed.
			legacy := UnitSpec{
				Webbridge:          installedWebbridge,
				Marshal:            filepath.Join(prefix, "marshal"),
				Paths:              paths,
				Env:                map[string]string{"PATH": "/usr/bin:/bin"},
				IdleSessionTimeout: 45 * time.Minute,
				WebListen:          "unix",
				ProjectsDir:        filepath.Join(home, "projects"),
				SecretsKey:         paths.SecretsKey,
			}
			rendered := SystemdUnit(legacy)
			if goos == "darwin" {
				rendered = LaunchdPlist(legacy)
			}
			if err := os.WriteFile(m.UnitPath(), rendered, 0o644); err != nil {
				t.Fatal(err)
			}
			installed, ok, err := m.InstalledSpec()
			if err != nil || !ok {
				t.Fatalf("InstalledSpec = %+v, %v, %v", installed, ok, err)
			}

			studioFinder := func(webbridge string) string {
				dir, _ := bridge.FindStudioDir(webbridge)
				return dir
			}
			adopted, err := AdoptGeneration(paths, installed, studioFinder)
			if err != nil {
				t.Fatalf("AdoptGeneration: %v", err)
			}
			// The migration seeded the pair it verified, and the stable entry
			// point is the path production resolves, not one the fixture
			// invents.
			if adopted.Pair.ID != candidate.ID {
				t.Errorf("adopted pair = %q, want the staged candidate %q", adopted.Pair.ID, candidate.ID)
			}
			if want := LauncherPath(paths.Dir); adopted.Launcher != want || paths.Launcher != want {
				t.Fatalf("launcher = %q (Paths.Launcher %q), want %q", adopted.Launcher, paths.Launcher, want)
			}
			// A launcher that is a byte-for-byte copy is what keeps a signed
			// build's signature: the bytes are not re-rendered or re-signed.
			got, err := os.ReadFile(adopted.Launcher)
			if err != nil {
				t.Fatalf("read the installed launcher: %v", err)
			}
			if !bytes.Equal(got, candidateMarshal) {
				t.Errorf("the launcher is not a byte-for-byte copy of the staged marshal:\n%q\nwant\n%q", got, candidateMarshal)
			}
			if info, err := os.Stat(adopted.Launcher); err != nil || info.Mode().Perm()&0o111 == 0 {
				t.Errorf("the launcher is not executable: %v, %v", info, err)
			}

			// The adopted unit's entry point, read back with the platform's own
			// parsing, is the launcher with the installed arguments verbatim.
			managed := SystemdUnit(adopted.Spec)
			if goos == "darwin" {
				managed = LaunchdPlist(adopted.Spec)
			}
			if err := os.WriteFile(m.UnitPath(), managed, 0o644); err != nil {
				t.Fatal(err)
			}
			argv, err := unitProgramArgs(goos, m.UnitPath())
			if err != nil {
				t.Fatalf("read the adopted unit back: %v", err)
			}
			if argv[0] != adopted.Launcher {
				t.Errorf("the adopted unit runs %q, want the launcher %q", argv[0], adopted.Launcher)
			}
			if argv[1] != "daemon" || argv[2] != LaunchGenerationCommand {
				t.Errorf("the adopted unit does not start %s: %q", LaunchGenerationCommand, argv[:3])
			}
			sep := indexOf(argv, "--")
			if sep < 0 {
				t.Fatalf("the adopted unit has no -- separator: %q", argv)
			}
			// The installed arguments, and the Studio the installed webbridge
			// found, named explicitly: the pair's own webbridge runs from the
			// instance's state directory, which holds no Studio.
			studioDir := filepath.Join(prefix, "share", "marshal", "studio")
			wantArgs := withStudioBeforeTail(legacy.Command(), studioDir)
			if !equalStrings(argv[sep+1:], wantArgs) {
				t.Errorf("the adopted unit carries\n%q\nwant the installed arguments plus the Studio\n%q", argv[sep+1:], wantArgs)
			}
			if adopted.Spec.StudioDir != studioDir {
				t.Errorf("the adopted unit's Studio = %q, want the installed webbridge's %q", adopted.Spec.StudioDir, studioDir)
			}
			if dir, _ := bridge.FindStudioDir(src); dir != "" {
				t.Errorf("the candidate directory unexpectedly holds a Studio at %q", dir)
			}
		})
	}
}

// TestAdoptGenerationMintsTheInstanceIDWhenTheStateDirHoldsNone: a unit a
// release before instance identity installed has a state directory with no
// instance-id, and the bridge running there never minted one. Adoption is the
// one place that mints the first identity, so the seed can be recorded and the
// bridge that starts next reads the same id. A malformed one stays a refusal.
func TestAdoptGenerationMintsTheInstanceIDWhenTheStateDirHoldsNone(t *testing.T) {
	home := t.TempDir()
	paths := PathsForInstance(home, DefaultInstance)
	if err := os.MkdirAll(paths.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	src := t.TempDir()
	writeLaunchScript(t, filepath.Join(src, "marshal"), "#!/bin/sh\necho \"marshal dev-adopt\"\n")
	writeLaunchScript(t, filepath.Join(src, "webbridge"), "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo \"webbridge dev-adopt\"; exit 0; fi\necho \"$0 $@\"\n")
	if _, err := drainstate.StagePair(paths.StateDir, src); err != nil {
		t.Fatalf("stage the candidate: %v", err)
	}
	legacy := UnitSpec{
		Webbridge: "/opt/legacy/webbridge",
		Marshal:   "/opt/legacy/marshal",
		Paths:     paths,
	}
	adopted, err := AdoptGeneration(paths, legacy, nil)
	if err != nil {
		t.Fatalf("AdoptGeneration: %v", err)
	}
	idPath := filepath.Join(paths.StateDir, launchInstanceIDFile)
	data, err := os.ReadFile(idPath)
	if err != nil {
		t.Fatalf("adoption did not mint an instance id: %v", err)
	}
	id := strings.TrimSpace(string(data))
	if len(id) != 2*instanceIDBytes {
		t.Errorf("minted instance id %q is %d characters, want %d", id, len(id), 2*instanceIDBytes)
	}
	for _, r := range id {
		if !strings.ContainsRune("0123456789abcdef", r) {
			t.Errorf("minted instance id %q is not lowercase hex", id)
			break
		}
	}
	if info, err := os.Stat(idPath); err != nil {
		t.Fatal(err)
	} else if info.Mode().Perm() != 0o600 {
		t.Errorf("instance id mode = %v, want 0600", info.Mode().Perm())
	}
	rec, err := drainstate.New(paths.StateDir, id).Load()
	if err != nil {
		t.Fatalf("load the record under the minted id: %v", err)
	}
	if rec.Phase != drainstate.PhaseActive || rec.Target.ID != adopted.Pair.ID {
		t.Errorf("seeded record = %+v, want the active pair %q", rec, adopted.Pair.ID)
	}

	// A malformed identity is a fault, never overwritten: minting over it
	// would orphan every record the old identity named.
	if err := os.WriteFile(idPath, []byte("not-an-id"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := AdoptGeneration(paths, legacy, nil); err == nil {
		t.Fatal("AdoptGeneration overwrote a malformed instance id")
	}
	if data, err := os.ReadFile(idPath); err != nil || string(data) != "not-an-id" {
		t.Errorf("the malformed instance id was replaced with %q (%v)", string(data), err)
	}
}

// ---------------------------------------------------------------------------
// fixture
// ---------------------------------------------------------------------------

// launchFixture is one instance's private state directory holding a verified
// staged pair, and the record an in-flight drain would leave there.
type launchFixture struct {
	t          *testing.T
	home       string
	inst       Instance
	paths      Paths
	instanceID string
	store      *drainstate.Store
	candidate  drainstate.Target
}

func newLaunchFixture(t *testing.T, inst Instance) *launchFixture {
	t.Helper()
	home := t.TempDir()
	paths := PathsForInstance(home, inst)
	if err := os.MkdirAll(paths.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	instanceID := strings.Repeat("ab", 16)
	// The bridge mints the instance identity on its first start; the launcher
	// only ever reads it.
	if err := os.WriteFile(filepath.Join(paths.StateDir, "instance-id"), []byte(instanceID+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &launchFixture{
		t:          t,
		home:       home,
		inst:       inst,
		paths:      paths,
		instanceID: instanceID,
		store:      drainstate.New(paths.StateDir, instanceID),
	}
	f.candidate = f.stage(t.TempDir(), "dev-candidate")
	return f
}

// stage publishes a verified pair whose bridge prints its own argv when it is
// run as a candidate, so the test observes the selection in a subprocess.
func (f *launchFixture) stage(dir, version string) drainstate.Target {
	f.t.Helper()
	writeLaunchScript(f.t, filepath.Join(dir, "marshal"), "#!/bin/sh\necho \"marshal "+version+"\"\n")
	writeLaunchScript(f.t, filepath.Join(dir, "webbridge"),
		"#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo \"webbridge "+version+"\"; exit 0; fi\necho \"$0 $@\"\n")
	target, err := drainstate.StagePair(f.paths.StateDir, dir)
	if err != nil {
		f.t.Fatalf("stage %s: %v", version, err)
	}
	return target
}

func (f *launchFixture) saveRecord(phase string, attempt bool, target drainstate.Pair, requestID string) {
	f.t.Helper()
	previous := uint64(0)
	if rec, err := f.store.Load(); err == nil {
		previous = rec.Revision
	}
	now := time.Now().UTC()
	rec := drainstate.Record{
		Phase:         phase,
		Target:        target,
		LaunchAttempt: attempt,
		RequestID:     requestID,
		RequestedAt:   now,
		UpdatedAt:     now,
	}
	if err := f.store.CompareAndSave(previous, rec); err != nil {
		f.t.Fatalf("save the %s record: %v", phase, err)
	}
}

func (f *launchFixture) record() drainstate.Record {
	f.t.Helper()
	rec, err := f.store.Load()
	if err != nil {
		f.t.Fatalf("load the drain record: %v", err)
	}
	return rec
}

// entry is the invocation the unit writes: the instance's explicit private
// state, and the service arguments the unit used to run directly.
func (f *launchFixture) entry() LaunchEntry {
	return LaunchEntry{
		Instance: f.inst,
		Dir:      f.paths.Dir,
		StateDir: f.paths.StateDir,
		Log:      f.paths.Log,
		Args: []string{
			"/opt/install/webbridge",
			"--socket", f.paths.Socket,
			"--state-dir", f.paths.StateDir,
			"--workspace", f.paths.Registry,
			"--marshal-bin", "/opt/install/marshal",
			"--idle-session-timeout", "30m0s",
			"--egress", "off",
			"--oauth-refresh",
			"--tunnels",
		},
	}
}

// failLaunchExec replaces the exec seam with one that fails the way an
// unusable copy does — a candidate signed on another machine, a truncated
// download, a filesystem mounted noexec — and counts the attempts, so a test
// can prove the launcher tried exactly once.
func failLaunchExec(t *testing.T, err error) *int {
	t.Helper()
	attempts := new(int)
	old := generationExec
	generationExec = func(string, []string, []string) error {
		*attempts++
		return err
	}
	t.Cleanup(func() { generationExec = old })
	return attempts
}

// captureLaunchExec replaces the exec seam with a real subprocess, so the
// candidate the launcher selected is observed running rather than assumed.
func captureLaunchExec(t *testing.T) *[]string {
	t.Helper()
	ran := &[]string{}
	old := generationExec
	generationExec = func(path string, argv, env []string) error {
		out, err := exec.Command(path, argv[1:]...).Output()
		if err != nil {
			return err
		}
		*ran = append(*ran, strings.TrimSpace(string(out)))
		return nil
	}
	t.Cleanup(func() { generationExec = old })
	return ran
}

// conflictingStore is a drain store another writer just moved: exactly what a
// live concurrent writer looks like to a launcher holding an older revision.
type conflictingStore struct{ drainRecordStore }

func (conflictingStore) CompareAndSave(uint64, drainstate.Record) error {
	return drainstate.ErrRevisionConflict
}

func writeLaunchScript(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

// flagValue is the value a "--flag value" pair carries.
func flagValue(argv []string, flag string) (string, bool) {
	for i := 0; i+1 < len(argv); i++ {
		if argv[i] == flag {
			return argv[i+1], true
		}
	}
	return "", false
}

func indexOf(argv []string, want string) int {
	for i, arg := range argv {
		if arg == want {
			return i
		}
	}
	return -1
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// withStudioBeforeTail is argv with --studio-dir inserted where UnitSpec.Args
// writes it: before the two flags every unit ends with.
func withStudioBeforeTail(argv []string, studioDir string) []string {
	n := len(argv) - 2
	out := append([]string{}, argv[:n]...)
	out = append(out, "--studio-dir", studioDir)
	return append(out, argv[n:]...)
}
