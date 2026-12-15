package main

// The managed generation's activation, driven where it happens: real
// subprocesses and a real unix socket. Each point a launch can die at is
// reached for real, and what the instance may do next is read from its private
// state rather than assumed — an activation that never reported readiness must
// not become one, and the single launch attempt it consumed must not buy a
// second candidate (docs/daemon/durable-restart-drain.md, "Durability and
// failed activation").

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"marshal/internal/daemon"
	"marshal/web/bridge"
	"marshal/web/bridge/drainstate"
)

// activationHoldEnv makes a starting daemon stop at its activation gate: the
// copy writes the file it names and waits to be killed. That is how the fixture
// dies "during retained-work reconciliation" — at a point no amount of polling
// can hit reliably.
const activationHoldEnv = "WEBBRIDGE_TEST_ACTIVATION_HOLD"

// activationServingTimeout is how long a generation started as a real
// subprocess is given to answer on its socket. It is deliberately far longer
// than a bind takes on an idle machine: the number that matters is the slowest
// start a loaded CI runner produces, not the typical one.
const activationServingTimeout = 30 * time.Second

// init installs the hold seam in the copy a subtest starts. The variable is set
// only for that copy, so this process's own tests are unaffected.
func init() {
	marker := os.Getenv(activationHoldEnv)
	if marker == "" {
		return
	}
	activationGateHold = func() {
		_ = os.WriteFile(marker, []byte("held\n"), 0o600)
		for {
			time.Sleep(time.Hour)
		}
	}
}

// TestDrainActivationCrashPoints walks one managed instance through the points
// its activation can die at: while draining, after the activating commit and
// before the attempt, after the attempt is consumed and before the exec, before
// the management socket binds, during retained-work reconciliation, and after
// readiness.
//
// The properties are the ones the design promises: a death before the attempt
// is consumed leaves exactly one launch possible, a death after it forbids a
// second candidate launch and is the operator's to resolve, and a death after
// readiness is ordinary service recovery.
func TestDrainActivationCrashPoints(t *testing.T) {
	t.Run("old process dies during draining", func(t *testing.T) {
		inst := newActivationInstance(t, testBinary(t))
		// The generation the update replaces is the one that is running; the
		// staged pair is only what the drain is waiting to install.
		old := inst.pair
		inst.adopt(old)
		inst.pair = inst.stageVariant(testBinary(t), "a newer marshal")
		inst.saveRecord(drainstate.PhaseDraining, false)

		// The generation the update replaces serves, and then dies mid-drain.
		inst.start(old.Bridge.Path, inst.serviceArgs(old.Marshal.Path), nil)
		inst.awaitServing()
		inst.die()

		// A start on a different build than the requested one cannot declare
		// the drain settled: it is exactly where the process left it, and no
		// attempt was consumed.
		rec := inst.record()
		if rec.Phase != drainstate.PhaseDraining {
			t.Fatalf("phase after a death while draining = %q, want %q", rec.Phase, drainstate.PhaseDraining)
		}
		if rec.LaunchAttempt {
			t.Fatalf("a launch attempt was consumed with no activation: %+v", rec)
		}
		if rec.Target.ID != inst.pair.ID {
			t.Fatalf("the record's target = %q, want the staged pair %q", rec.Target.ID, inst.pair.ID)
		}

		// The next service start still has its launch: the launcher selects the
		// generation that was running, not the one the drain is waiting to
		// install, and consumes nothing.
		decision, started := inst.launch(nil)
		if decision.Recovery || !started {
			t.Fatalf("the start after a death while draining ran no candidate: %+v", decision)
		}
		if decision.Pair.ID != old.ID {
			t.Fatalf("the launcher selected pair %q, want the running %q (the staged %q is only a target)",
				decision.Pair.ID, old.ID, inst.pair.ID)
		}
		inst.awaitServing()
		if rec := inst.record(); rec.Phase != drainstate.PhaseDraining || rec.ReachedBy != "" {
			t.Fatalf("a start on the old build settled the drain: %+v", rec)
		}
		inst.stop()
	})

	t.Run("a restart that lands on the requested build settles the drain", func(t *testing.T) {
		// Somebody else restarted the service — systemctl restart, an operator's
		// own command — and the process that came up is running exactly the pair
		// a drain was waiting to install. There is nothing left to wait for.
		inst := newActivationInstance(t, testBinary(t))
		inst.saveRecord(drainstate.PhaseDraining, false)

		inst.start(inst.pair.Bridge.Path, inst.serviceArgs(inst.pair.Marshal.Path), nil)
		inst.awaitServing()
		active := inst.awaitPhase(drainstate.PhaseActive)
		if active.Target.ID != inst.pair.ID {
			t.Fatalf("the settled pair = %q, want %q", active.Target.ID, inst.pair.ID)
		}
		if active.ReachedBy != drainstate.ReachedByExternalRestart {
			t.Fatalf("the settled record says it was reached by %q, want %q: it was not a drain activation",
				active.ReachedBy, drainstate.ReachedByExternalRestart)
		}
		if active.LaunchAttempt {
			t.Fatalf("a restart no drain launched consumed a launch attempt: %+v", active)
		}
		// Admission is open: the daemon reports the operation settled, and its
		// coordinator no longer holds new work back.
		// The coordinator adopts the record just after it is written, so the
		// status is read until it says so.
		var body string
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if body = inst.get("/api/daemon"); strings.Contains(body, `"phase":"active"`) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("GET /api/daemon does not report the settled operation: %s", body)
			}
		}
		catalog, err := drainstate.LoadCatalog(inst.stateDir)
		if err != nil {
			t.Fatalf("read the catalog: %v", err)
		}
		if catalog.Active.ID != inst.pair.ID {
			t.Fatalf("the catalog's active pair = %q, want the running %q", catalog.Active.ID, inst.pair.ID)
		}
		inst.stop()
	})

	t.Run("a restart on a different build leaves the drain waiting", func(t *testing.T) {
		inst := newActivationInstance(t, testBinary(t))
		inst.saveRecord(drainstate.PhaseDraining, false)
		// The record asks for a pair whose bytes are not the ones this process
		// runs: the same executables, a different request.
		rec := inst.record()
		rec.Target.Digest = "sha256:" + strings.Repeat("0", 64)
		rec.Target.ID = "sha256:" + strings.Repeat("1", 64)
		if err := inst.store.CompareAndSave(rec.Revision, rec); err != nil {
			t.Fatalf("rewrite the requested pair: %v", err)
		}

		inst.start(inst.pair.Bridge.Path, inst.serviceArgs(inst.pair.Marshal.Path), nil)
		inst.awaitServing()
		time.Sleep(300 * time.Millisecond)
		if got := inst.record(); got.Phase != drainstate.PhaseDraining || got.ReachedBy != "" {
			t.Fatalf("a start on another build than the requested one changed the record: %+v", got)
		}
		inst.stop()
	})

	t.Run("after the commit, before the attempt", func(t *testing.T) {
		inst := newActivationInstance(t, testBinary(t))
		inst.saveRecord(drainstate.PhaseActivating, false)

		// One launch is possible, and it is the pair's own bytes: the host
		// marshal the candidate runs is the verified one, not the installed
		// path the unit named.
		decision, started := inst.launch(nil)
		if decision.Recovery || !started {
			t.Fatalf("the first launch of an approved activation ran no candidate: %+v", decision)
		}
		if decision.Marshal != inst.pair.Marshal.Path {
			t.Fatalf("the candidate's host marshal = %q, want the pair's own %q", decision.Marshal, inst.pair.Marshal.Path)
		}
		if consumed := inst.record(); !consumed.LaunchAttempt {
			t.Fatalf("the launch did not consume its single attempt durably: %+v", consumed)
		}

		inst.awaitServing()
		active := inst.awaitPhase(drainstate.PhaseActive)
		if active.Target.ID != inst.pair.ID {
			t.Fatalf("the active pair = %q, want %q", active.Target.ID, inst.pair.ID)
		}
		if !active.LaunchAttempt {
			t.Fatalf("the recorded active pair forgot its consumed launch attempt: %+v", active)
		}

		// The staged copy holds no Studio of its own, so what it serves at /
		// is the origin the retiring daemon pinned into its arguments.
		if body := inst.get("/"); !strings.Contains(body, studioIndexBody) {
			t.Fatalf("GET / on the activated pair = %q, want the pinned Studio", body)
		}
		inst.stop()
	})

	t.Run("readiness prunes what nothing needs and keeps both generations", func(t *testing.T) {
		inst := newActivationInstance(t, testBinary(t))
		unused := inst.pair
		// The generation the retiring daemon ran, a pair staged after it and
		// never run, and the pair the drain installs.
		replaced := inst.stageVariant(testBinary(t), "the replaced generation")
		staged := inst.stageVariant(testBinary(t), "staged and never run")
		inst.pair = inst.stageVariant(testBinary(t), "the target")
		inst.saveRecord(drainstate.PhaseActivating, false)
		rec := inst.record()
		rec.Previous = replaced.Pair
		if err := inst.store.CompareAndSave(rec.Revision, rec); err != nil {
			t.Fatalf("record the pair the operation replaces: %v", err)
		}
		// Staging removes nothing: every generation is still there when the
		// activation begins.
		for _, g := range []drainstate.Target{unused, replaced, staged, inst.pair} {
			if _, err := os.Stat(g.Dir); err != nil {
				t.Fatalf("staging removed generation %s before anything reported readiness: %v", g.ID, err)
			}
		}

		decision, started := inst.launch(nil)
		if decision.Recovery || !started {
			t.Fatalf("the approved activation ran no candidate: %+v", decision)
		}
		inst.awaitServing()
		inst.awaitPhase(drainstate.PhaseActive)

		// Pruning follows the readiness report; it is not part of it.
		deadline := time.Now().Add(10 * time.Second)
		for {
			if _, err := os.Stat(unused.Dir); errors.Is(err, os.ErrNotExist) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("the generation nothing names, %s, was still there after readiness", unused.ID)
			}
			time.Sleep(20 * time.Millisecond)
		}
		for name, g := range map[string]drainstate.Target{
			"the activated pair":               inst.pair,
			"the pair the operation replaced":  replaced,
			"the catalog's previous selection": staged,
		} {
			if _, err := os.Stat(g.Dir); err != nil {
				t.Errorf("readiness pruned %s (%s): %v", name, g.ID, err)
			}
		}
		catalog, err := drainstate.LoadCatalog(inst.stateDir)
		if err != nil {
			t.Fatalf("read the catalog: %v", err)
		}
		if catalog.Active.ID != inst.pair.ID {
			t.Fatalf("the catalog's active pair = %q, want the one that reported readiness %q", catalog.Active.ID, inst.pair.ID)
		}
		inst.stop()
	})

	t.Run("after the attempt, before the exec", func(t *testing.T) {
		inst := newActivationInstance(t, testBinary(t))
		inst.saveRecord(drainstate.PhaseActivating, true)

		decision, started := inst.launch(nil)
		if !decision.Recovery {
			t.Fatalf("a consumed attempt launched a second candidate: %+v", decision)
		}
		if started {
			t.Fatal("the recovery decision ran a candidate")
		}
		for _, want := range []string{"never reported readiness", "marshal daemon recover", inst.log} {
			if !strings.Contains(decision.Reason, want) {
				t.Errorf("the offline reason %q does not name %q", decision.Reason, want)
			}
		}

		// Again, and as many times as the service manager asks: still no
		// candidate.
		if again, started := inst.launch(nil); !again.Recovery || started {
			t.Fatalf("a relaunch after the consumed attempt ran a candidate: %+v", again)
		}
		rec := inst.record()
		if rec.Phase != drainstate.PhaseActivating || !rec.LaunchAttempt {
			t.Fatalf("the record after a refused relaunch = %q (attempt %v), want activating with the attempt consumed", rec.Phase, rec.LaunchAttempt)
		}
		if !strings.Contains(rec.Error, inst.log) {
			t.Fatalf("the recorded failure %q does not name the service log %s", rec.Error, inst.log)
		}
	})

	t.Run("before the management socket binds", func(t *testing.T) {
		// The candidate a deployment can end up with: it answers --version, so
		// every check that only runs the banner passes, and it dies before it
		// serves anything.
		marker := filepath.Join(t.TempDir(), "launched")
		broken := filepath.Join(t.TempDir(), "broken-webbridge")
		writeScript(t, broken, "#!/bin/sh\n"+
			"case \"$1\" in --version) echo webbridge test-broken; exit 0;; esac\n"+
			"echo launched >> '"+marker+"'\n"+
			"exit 1\n")

		inst := newActivationInstance(t, broken)
		inst.saveRecord(drainstate.PhaseActivating, false)

		decision, started := inst.launch(nil)
		if decision.Recovery || !started {
			t.Fatalf("the launch of the approved pair ran no candidate: %+v", decision)
		}
		if err := inst.awaitExit(); err == nil {
			t.Fatal("the candidate that dies before it binds exited successfully")
		}
		if got := launches(t, marker); got != 1 {
			t.Fatalf("the candidate was launched %d time(s), want exactly one", got)
		}
		if rec := inst.record(); rec.Phase != drainstate.PhaseActivating || !rec.LaunchAttempt {
			t.Fatalf("the record after a candidate died before binding = %q (attempt %v)", rec.Phase, rec.LaunchAttempt)
		}
		if _, err := os.Stat(inst.socket); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the candidate that was to die before binding left a socket at %s", inst.socket)
		}

		// The service manager's relaunch is the operator's now: one launch
		// attempt, one candidate, no loop.
		if again, started := inst.launch(nil); !again.Recovery || started {
			t.Fatalf("a relaunch after the candidate died launched it again: %+v", again)
		}
		if got := launches(t, marker); got != 1 {
			t.Fatalf("the candidate was launched %d time(s) after the relaunch, want one", got)
		}
	})

	t.Run("during retained-work reconciliation", func(t *testing.T) {
		inst := newActivationInstance(t, testBinary(t))
		// A retained record the start would have to classify, in a workspace of
		// its own so the other points see none of it.
		retained := filepath.Join(inst.daemonDir, "fleet-retained.json")
		ws := bridge.NewWorkspace(retained)
		if _, err := ws.Load(); err != nil {
			t.Fatalf("load the retained workspace: %v", err)
		}
		if err := ws.PutAgent(bridge.Agent{
			ID: "r1", Project: inst.dir, OwnerID: bridge.DefaultOwnerID, Origin: bridge.OriginUI,
			SourceKind: "git", CreatedAt: time.Now(),
		}); err != nil {
			t.Fatalf("seed the retained record: %v", err)
		}
		// The launcher already consumed the attempt: this process is the
		// candidate it exec'd.
		inst.saveRecord(drainstate.PhaseActivating, true)

		hold := filepath.Join(inst.dir, "gate-held")
		args := append(inst.serviceArgs(inst.pair.Marshal.Path), "--workspace", retained)
		inst.start(inst.pair.Bridge.Path, args, map[string]string{activationHoldEnv: hold})
		waitForFile(t, hold)

		// The management reads are bound while admission is closed: the
		// operator can see the instance before it declares itself ready.
		inst.awaitServing()
		if rec := inst.record(); rec.Phase != drainstate.PhaseActivating {
			t.Fatalf("phase while the start is gated = %q, want %q", rec.Phase, drainstate.PhaseActivating)
		}
		// Nothing was released: the retained record is listed, and the start has
		// not begun its recovery.
		body := inst.get("/api/agents")
		if !strings.Contains(body, `"id":"r1"`) {
			t.Fatalf("the gated start does not list the retained record: %s", body)
		}
		if strings.Contains(body, `"recovery"`) {
			t.Fatalf("the gated start released retained work before readiness: %s", body)
		}

		// It dies there, with reconciliation begun and readiness never
		// recorded.
		inst.die()
		if rec := inst.record(); rec.Phase != drainstate.PhaseActivating || !rec.LaunchAttempt {
			t.Fatalf("the record after a death during reconciliation = %q (attempt %v)", rec.Phase, rec.LaunchAttempt)
		}
		if decision, started := inst.launch(nil); !decision.Recovery || started {
			t.Fatalf("a death during reconciliation bought a second candidate launch: %+v", decision)
		}
	})

	t.Run("after readiness", func(t *testing.T) {
		inst := newActivationInstance(t, testBinary(t))
		inst.saveRecord(drainstate.PhaseActive, true)

		decision, started := inst.launch(nil)
		if decision.Recovery || !started {
			t.Fatalf("a service start on an active pair ran no candidate: %+v", decision)
		}
		if decision.Pair.ID != inst.pair.ID {
			t.Fatalf("the launcher selected pair %q, want the active %q", decision.Pair.ID, inst.pair.ID)
		}
		inst.awaitServing()
		inst.awaitPhase(drainstate.PhaseActive)

		// A crash after readiness is ordinary service recovery: the manager
		// restarts the same generation, and nothing holds it back.
		inst.stop()
		again, started := inst.launch(nil)
		if again.Recovery || !started {
			t.Fatalf("the restart after readiness was refused: %+v", again)
		}
		inst.awaitServing()
		inst.awaitPhase(drainstate.PhaseActive)
		inst.stop()
	})

	t.Run("a corrupt record is refused with named remediation", func(t *testing.T) {
		inst := newActivationInstance(t, testBinary(t))
		inst.saveRecord(drainstate.PhaseActivating, true)
		record := filepath.Join(inst.stateDir, "drain-"+inst.instance+".json")
		if err := os.WriteFile(record, []byte("{ this is not a record"), 0o600); err != nil {
			t.Fatalf("corrupt the drain record: %v", err)
		}

		inst.start(inst.pair.Bridge.Path, inst.serviceArgs(inst.pair.Marshal.Path), nil)
		if err := inst.awaitExit(); err == nil {
			t.Fatal("a start with a corrupt drain record exited successfully")
		}
		logs := inst.output()
		for _, want := range []string{"drain record", "marshal daemon recover", inst.instance} {
			if !strings.Contains(logs, want) {
				t.Errorf("the refusal does not name %q:\n%s", want, logs)
			}
		}
		if _, err := os.Stat(inst.socket); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the refused start bound a socket at %s", inst.socket)
		}
	})

	t.Run("the hand-over names the stable launcher", func(t *testing.T) {
		inst := newActivationInstance(t, testBinary(t))
		inst.saveRecord(drainstate.PhaseActivating, false)
		cfg := config{socket: inst.socket, stateDir: inst.stateDir}

		// No launcher is installed: an activation cannot be handed to a
		// generation this process would pick for itself, so it is refused
		// rather than executed.
		if _, _, err := activationEntry(cfg, inst.serviceArgs("/opt/install/marshal"), inst.studio); err == nil {
			t.Fatal("an activation with no stable launcher was handed over anyway")
		} else if !strings.Contains(err.Error(), daemon.LauncherPath(inst.daemonDir)) {
			t.Errorf("the refusal %q does not name the launcher it looked for", err)
		}

		launcher := daemon.LauncherPath(inst.daemonDir)
		if err := os.MkdirAll(daemon.LauncherDir(inst.daemonDir), 0o700); err != nil {
			t.Fatal(err)
		}
		writeScript(t, launcher, "#!/bin/sh\nexit 0\n")

		entry, ok, err := activationEntry(cfg, inst.serviceArgs("/opt/install/marshal"), inst.studio)
		if err != nil || !ok {
			t.Fatalf("the activation was not handed over: ok = %v, err = %v", ok, err)
		}
		argv := entry.Argv()
		want := []string{launcher, "daemon", daemon.LaunchGenerationCommand,
			"--daemon-dir", inst.daemonDir, "--state-dir", inst.stateDir, "--log", inst.log, "--"}
		if len(argv) < len(want) || !equalArgs(argv[:len(want)], want) {
			t.Fatalf("the hand-over is\n%q\nwant it to begin\n%q", argv, want)
		}
		rest := argv[len(want):]
		if len(rest) == 0 || rest[0] == "" {
			t.Fatalf("the hand-over carries no service arguments: %q", argv)
		}
		if !hasFlag(rest, "--studio-dir", inst.studio) {
			t.Errorf("the candidate's arguments %q do not pin the Studio %s", rest, inst.studio)
		}
		if !hasFlag(rest, "--marshal-bin", "/opt/install/marshal") {
			t.Errorf("the service arguments %q do not carry the unit's own --marshal-bin", rest)
		}

		// A pair that already reported readiness is not an activation: the
		// daemon re-executes the build it was started from as it always has.
		inst.saveRecord(drainstate.PhaseActive, true)
		if _, ok, err := activationEntry(cfg, inst.serviceArgs("/opt/install/marshal"), inst.studio); err != nil || ok {
			t.Fatalf("an active pair was handed over as an activation: ok = %v, err = %v", ok, err)
		}
	})
}

// TestTheActivationFixtureReportsADeadCandidate pins the diagnosis this fixture
// owes a reader.
//
// A generation that ends before it answers its socket is reported with its own
// exit status and its own log, as soon as that is known. The alternative — what
// the fixture did before — is a readiness deadline expiring over a process that
// is already gone, which says nothing about why it died. That is exactly the
// evidence a CI run of TestDrainActivationCrashPoints produced: "the local
// daemon did not answer: ... connect: connection refused", with the candidate's
// log never printed.
func TestTheActivationFixtureReportsADeadCandidate(t *testing.T) {
	inst := newActivationInstance(t, testBinary(t))
	broken := filepath.Join(t.TempDir(), "broken-webbridge")
	writeScript(t, broken, "#!/bin/sh\necho 'the candidate refused to start' >&2\nexit 1\n")
	inst.start(broken, []string{"--socket", inst.socket}, nil)

	start := time.Now()
	_, err := inst.serveWithin()
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("the fixture reported readiness for a candidate that had exited")
	}
	// It is reported as the exit it was, not as a deadline: a dead generation is
	// known at once, so waiting the deadline out only delays the evidence.
	if elapsed > 5*time.Second {
		t.Errorf("the dead candidate was reported after %s, want it reported as soon as it exited", elapsed)
	}
	for _, want := range []string{"ended", "the candidate refused to start"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the report does not name %q:\n%v", want, err)
		}
	}
}

// activationInstance is one managed daemon instance laid out the way a managed
// deployment leaves it: a private daemon directory, the instance's state with a
// verified pair staged in it, the Studio the service serves, and the drain
// record that decides what runs.
type activationInstance struct {
	t         *testing.T
	dir       string
	daemonDir string
	stateDir  string
	socket    string
	workspace string
	log       string
	studio    string
	instance  string
	store     *drainstate.Store
	pair      drainstate.Target
	gen       *generation
	// stopped is the log of the generation stop() ended. stop() detaches the
	// generation so nothing watches it afterwards, and a failure between that
	// stop and the next start must still be able to say what it wrote.
	stopped string
}

// generation is one webbridge subprocess the fixture started: the process, the
// log it writes, and the single waiter that records how it ended.
//
// The waiter is started where the process is started, not where the test
// happens to look. A generation that dies before it answers is then reported as
// exactly that — with its own log and its exit status — instead of as a
// readiness wait that expired with nothing to read.
type generation struct {
	cmd  *exec.Cmd
	logs *syncBuffer
	done chan struct{}
	err  error
}

// exited reports whether the generation has already ended.
func (g *generation) exited() bool {
	select {
	case <-g.done:
		return true
	default:
		return false
	}
}

// syncBuffer is a log the subprocess writes while the test reads it: the exit
// report, a failed request and a timeout all quote it, and the copier exec
// runs for stdout and stderr is still writing while any of them can fire.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// newActivationInstance stages a pair whose webbridge is candidate and whose
// host marshal is a stand-in, selects it in the catalog, and mints the instance
// identity the record is named after.
func newActivationInstance(t *testing.T, candidate string) *activationInstance {
	t.Helper()
	isolateWebbridgeEnv(t)
	dir, err := os.MkdirTemp("/tmp", "marshal-activation-")
	if err != nil {
		t.Fatalf("create the instance's directory: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	inst := &activationInstance{
		t:         t,
		dir:       dir,
		daemonDir: filepath.Join(dir, "daemon"),
		workspace: filepath.Join(dir, "daemon", "fleet.json"),
	}
	inst.stateDir = filepath.Join(inst.daemonDir, "state")
	inst.socket = filepath.Join(inst.daemonDir, "marshal.sock")
	inst.log = filepath.Join(inst.daemonDir, "webbridge.log")
	if err := os.MkdirAll(inst.stateDir, 0o700); err != nil {
		t.Fatalf("create the state directory: %v", err)
	}
	// The identity the bridge mints on its first start: every generation of
	// this instance reads the same one, and the drain record is named after it.
	inst.instance = "0123456789abcdef0123456789abcdef"
	if err := os.WriteFile(filepath.Join(inst.stateDir, "instance-id"), []byte(inst.instance+"\n"), 0o600); err != nil {
		t.Fatalf("write the instance id: %v", err)
	}
	studio := filepath.Join(dir, "studio")
	if err := os.MkdirAll(studio, 0o700); err != nil {
		t.Fatalf("create the Studio's directory: %v", err)
	}
	inst.studio = writeStudioIndex(t, studio)
	inst.store = drainstate.New(inst.stateDir, inst.instance)
	inst.pair = inst.stage(candidate)
	return inst
}

// adopt records pair as the generation the instance runs, the way a first
// adoption and every readiness report do.
func (inst *activationInstance) adopt(pair drainstate.Target) {
	inst.t.Helper()
	if err := drainstate.SetActive(inst.stateDir, pair.Pair); err != nil {
		inst.t.Fatalf("record the running generation: %v", err)
	}
}

// stage publishes a verified pair the way `marshal daemon stage` does: both
// artifacts are copied into the instance's private state, probed with a bounded
// --version and selected in the catalog.
func (inst *activationInstance) stage(candidate string) drainstate.Target {
	inst.t.Helper()
	return inst.stageVariant(candidate, "test-pair")
}

// stageVariant is stage for a pair whose host marshal says marshalVersion: the
// webbridge half is the candidate's bytes, so the variant is what makes two
// staged pairs two different pairs.
func (inst *activationInstance) stageVariant(candidate, marshalVersion string) drainstate.Target {
	t := inst.t
	t.Helper()
	build := filepath.Join(inst.dir, "build")
	if err := os.MkdirAll(build, 0o700); err != nil {
		t.Fatalf("create the build directory: %v", err)
	}
	copyExecutable(t, candidate, filepath.Join(build, drainstate.ArtifactWebbridge))
	writeScript(t, filepath.Join(build, drainstate.ArtifactMarshal), "#!/bin/sh\necho marshal "+strings.ReplaceAll(marshalVersion, " ", "-")+"\n")
	// The staging's probe runs the bridge copy with --version, so a copy of
	// this test binary has to be the daemon for that run rather than a test.
	t.Setenv(testAsBinaryEnv, "1")
	target, err := drainstate.StagePair(inst.stateDir, build)
	if err != nil {
		t.Fatalf("stage the pair: %v", err)
	}
	return target
}

// saveRecord leaves the instance's drain record in the phase the process that
// reached it would have left behind.
func (inst *activationInstance) saveRecord(phase string, attempt bool) drainstate.Record {
	t := inst.t
	t.Helper()
	var previous uint64
	if rec, err := inst.store.Load(); err == nil {
		previous = rec.Revision
	}
	now := time.Now().UTC()
	rec := drainstate.Record{
		Phase:         phase,
		Target:        inst.pair.Pair,
		RequestID:     "drain-1",
		SourceBootID:  "boot-predecessor",
		LaunchAttempt: attempt,
		RequestedAt:   now,
		UpdatedAt:     now,
	}
	if err := inst.store.CompareAndSave(previous, rec); err != nil {
		t.Fatalf("save the %s record: %v", phase, err)
	}
	return inst.record()
}

// record is the instance's drain record as it stands on disk.
func (inst *activationInstance) record() drainstate.Record {
	inst.t.Helper()
	rec, err := inst.store.Load()
	if err != nil {
		inst.t.Fatalf("load the drain record: %v", err)
	}
	return rec
}

// serviceArgs are the flags the instance's unit passes to webbridge. They carry
// no --studio-dir: an activation pins the Studio the daemon is serving, and the
// fixture asserts that pin rather than the unit's own.
func (inst *activationInstance) serviceArgs(marshalBin string) []string {
	return []string{
		"--socket", inst.socket,
		"--workspace", inst.workspace,
		"--state-dir", inst.stateDir,
		"--marshal-bin", marshalBin,
		"--egress", "off",
		"--preview-addr", "off",
		"--oauth-refresh=false",
	}
}

// launch makes the decision the stable launcher makes — which verified pair
// runs, and the one launch attempt it consumes — and runs the candidate it
// chose as a real subprocess in place of the exec. It reports the decision and
// whether a candidate was started.
func (inst *activationInstance) launch(env map[string]string) (daemon.GenerationDecision, bool) {
	t := inst.t
	t.Helper()
	own, err := ownExecutable()
	if err != nil {
		t.Fatalf("find this test's executable: %v", err)
	}
	entry := daemon.ActivationEntry(daemon.LaunchEntry{
		Dir:      inst.daemonDir,
		StateDir: inst.stateDir,
		Log:      inst.log,
		Args:     append([]string{own}, inst.serviceArgs(inst.pair.Marshal.Path)...),
	}, inst.studio)
	decision, err := daemon.PrepareGeneration(entry)
	if err != nil {
		t.Fatalf("prepare the generation: %v", err)
	}
	if decision.Recovery {
		return decision, false
	}
	inst.start(decision.Bridge, decision.Args, env)
	return decision, true
}

// start runs one webbridge generation on the instance's socket, with the
// environment a service manager gives it. The generation's waiter is started
// here, so how it ended is already known by the time anything asks.
func (inst *activationInstance) start(bin string, args []string, env map[string]string) {
	t := inst.t
	t.Helper()
	cmd := exec.Command(bin, args...)
	childEnv := append(subprocessEnv(t, os.Environ(), inst.dir), testAsBinaryEnv+"=1")
	for k, v := range env {
		childEnv = append(childEnv, k+"="+v)
	}
	cmd.Env = childEnv
	logs := &syncBuffer{}
	cmd.Stdout, cmd.Stderr = logs, logs
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", bin, err)
	}
	gen := &generation{cmd: cmd, logs: logs, done: make(chan struct{})}
	inst.gen = gen
	go func() {
		gen.err = cmd.Wait()
		close(gen.done)
	}()
}

// awaitServing waits until the instance's socket answers, which is the readiness
// evidence an activation is committed on.
//
// The wait is activationServingTimeout, which is longer than the daemon's own
// socketReadyTimeout (10s, main.go) — the bound a start gives its own listener.
// A candidate that is slow to bind is still waited for; only one that is not
// coming at all expires.
//
// A generation that ends before it answers is reported at once, with its own
// log and exit status. Waiting out the deadline for a process that is already
// gone tells a reader nothing about why it died, which is exactly what the
// fixture produced for the one CI failure it was meant to explain.
func (inst *activationInstance) awaitServing() bridge.DaemonInfo {
	inst.t.Helper()
	info, err := inst.serveWithin()
	if err != nil {
		inst.t.Fatal(err)
	}
	return info
}

// serveWithin is awaitServing's wait, reporting why it stopped waiting instead
// of failing the test, so the reporting itself can be pinned by a test.
func (inst *activationInstance) serveWithin() (bridge.DaemonInfo, error) {
	deadline := time.Now().Add(activationServingTimeout)
	var last error
	for {
		info, err := tryDaemon(inst.client(), "daemon")
		if err == nil {
			return info, nil
		}
		last = err
		if gen := inst.gen; gen != nil && gen.exited() {
			return bridge.DaemonInfo{}, fmt.Errorf("the generation ended (%v) before it answered: %w\n%s", gen.err, last, inst.output())
		}
		if time.Now().After(deadline) {
			return bridge.DaemonInfo{}, fmt.Errorf("the generation did not answer within %s: %w\n%s", activationServingTimeout, last, inst.output())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// output is what the generation has written: the running one, or the one
// stop() ended if none is running. A generation that has ended keeps its log,
// so a failure after it exited — by itself, like die(), or on a stop() — still
// reports what it said.
func (inst *activationInstance) output() string {
	if inst.gen == nil {
		return inst.stopped
	}
	return inst.gen.logs.String()
}

// awaitPhase waits until the instance's private record reports want.
//
// Readiness is committed just after the listener answers, so a reader that looks
// only at the socket can catch the phase that was there a moment before it —
// which is what made this assertion fail on a loaded CI runner while passing on
// a quiet laptop. The socket answer is still the evidence; this waits for the
// record that evidence produces.
func (inst *activationInstance) awaitPhase(want string) drainstate.Record {
	inst.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		rec := inst.record()
		if rec.Phase == want {
			return rec
		}
		if time.Now().After(deadline) {
			inst.t.Fatalf("the record stayed at phase %q, want %q", rec.Phase, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// awaitExit waits for the running generation to exit and answers its status.
func (inst *activationInstance) awaitExit() error {
	t := inst.t
	t.Helper()
	gen := inst.gen
	if gen == nil {
		return nil
	}
	select {
	case <-gen.done:
		return gen.err
	case <-time.After(30 * time.Second):
		_ = gen.cmd.Process.Kill()
		<-gen.done
		t.Fatalf("the generation did not exit within 30s:\n%s", gen.logs.String())
		return nil
	}
}

// die kills the running generation where it stands: no shutdown, nothing
// persisted on the way out, exactly what a crash leaves behind. The Factory's
// owner lock is another subsystem's crash leftover — a clean Close removes it —
// and the fixture clears it so the next start reaches its own decision instead
// of stopping at that lock.
func (inst *activationInstance) die() {
	gen := inst.gen
	if gen == nil {
		return
	}
	_ = gen.cmd.Process.Kill()
	<-gen.done
	_ = os.Remove(filepath.Join(inst.stateDir, "factory", "v1", "owner.lock"))
}

// stop asks the running generation to shut down, as a service manager that
// restarts it does. What it wrote is kept for output(), so a failure between
// this stop and the next start is as diagnosable as one after die().
func (inst *activationInstance) stop() {
	t := inst.t
	t.Helper()
	gen := inst.gen
	if gen == nil {
		return
	}
	inst.gen = nil
	_ = gen.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-gen.done:
	case <-time.After(30 * time.Second):
		_ = gen.cmd.Process.Kill()
		<-gen.done
		t.Fatalf("the generation did not stop within 30s:\n%s", gen.logs.String())
	}
	inst.stopped = gen.logs.String()
}

// client dials the instance's socket.
func (inst *activationInstance) client() *http.Client { return socketClient(inst.socket) }

// get reads one route of the instance's socket.
func (inst *activationInstance) get(path string) string {
	inst.t.Helper()
	resp, err := inst.client().Get("http://daemon" + path)
	if err != nil {
		inst.t.Fatalf("GET %s: %v\n%s", path, err, inst.output())
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		inst.t.Fatalf("read GET %s: %v", path, err)
	}
	return string(body)
}

// testBinary is this test's own executable: the copy a fixture stages stands in
// for webbridge, which TestMain runs it as.
func testBinary(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("find this test binary: %v", err)
	}
	return exe
}

// copyExecutable writes src's bytes to dst, executable.
func copyExecutable(t *testing.T, src, dst string) {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read %s: %v", src, err)
	}
	if err := os.WriteFile(dst, data, 0o755); err != nil {
		t.Fatalf("write %s: %v", dst, err)
	}
}

// writeScript writes an executable shell script.
func writeScript(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// waitForFile waits until path appears: the marker a copy leaves when it reaches
// a point a poll cannot otherwise hit.
func waitForFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s never appeared", path)
}

// launches counts the lines a candidate appended to its marker.
func launches(t *testing.T, marker string) int {
	t.Helper()
	data, err := os.ReadFile(marker)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatalf("read %s: %v", marker, err)
	}
	return len(strings.Fields(string(data)))
}

// hasFlag reports whether argv carries flag with value.
func hasFlag(argv []string, flag, value string) bool {
	for i := 0; i+1 < len(argv); i++ {
		if argv[i] == flag && argv[i+1] == value {
			return true
		}
	}
	return false
}

// equalArgs reports whether two argument lists are the same.
func equalArgs(a, b []string) bool {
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
