package main

// The durable restart is wired where a real daemon needs it: a start installs
// the instance's drain coordinator before anything that dispatches, so
// GET /api/daemon advertises the capability, the drain routes answer from the
// coordinator rather than 501, and a retained operation left by the process
// before this one is restored — its gate installed and its owner set sealed —
// once start-up discovery has finished (docs/daemon/durable-restart-drain.md,
// "Closing the last race").

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge"
	"marshal/web/bridge/drainstate"
)

// drainLauncher installs the stable launch entry point a committed activation
// hands the next generation to: beside the state directory, not inside it
// (internal/daemon.PathsForInstance). A daemon without one cannot finish a
// durable restart, so it does not advertise the capability.
func drainLauncher(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "launcher"), 0o700); err != nil {
		t.Fatalf("make the launcher directory: %v", err)
	}
	writeScript(t, filepath.Join(dir, "launcher", "marshal"), "#!/bin/sh\nexit 0\n")
}

// stageDrainPair publishes one verified pair into the instance's state: the two
// artifacts a deployment stages, each answering --version. Nothing is executed
// after that except its banner.
func stageDrainPair(t *testing.T, stateDir string) drainstate.Target {
	t.Helper()
	build := t.TempDir()
	for _, name := range []string{drainstate.ArtifactMarshal, drainstate.ArtifactWebbridge} {
		writeScript(t, filepath.Join(build, name), "#!/bin/sh\necho \""+name+" 9.9.9\"\n")
	}
	target, err := drainstate.StagePair(stateDir, build)
	if err != nil {
		t.Fatalf("stage a pair into %s: %v", stateDir, err)
	}
	return target
}

// drainDaemon is one real daemon started in this process over its own socket,
// and the log it wrote while it ran.
type drainDaemon struct {
	socket   string
	stateDir string
	client   *http.Client
	logs     *bytes.Buffer
	stop     context.CancelFunc
	done     chan error
}

// startDrainDaemon starts webbridge through run, exactly as the service manager
// would, and waits until it answers on its socket.
func startDrainDaemon(t *testing.T, launcher bool, before func(stateDir string)) *drainDaemon {
	t.Helper()
	isolateWebbridgeEnv(t)
	t.Setenv("MARSHAL_DATA_DIR", t.TempDir())
	socket := localSocketPath(t)
	dir := filepath.Dir(socket)
	stateDir := filepath.Join(dir, "state")
	if launcher {
		drainLauncher(t, dir)
	}
	if before != nil {
		before(stateDir)
	}

	ctx, cancel := context.WithCancel(context.Background())
	d := &drainDaemon{
		socket:   socket,
		stateDir: stateDir,
		client:   socketClient(socket),
		logs:     &bytes.Buffer{},
		stop:     cancel,
		done:     make(chan error, 1),
	}
	go func() {
		d.done <- run(ctx, []string{"--profile", "local", "--socket", socket,
			"--state-dir", stateDir, "--workspace", filepath.Join(dir, "fleet.json"),
			"--marshal-bin", "/usr/bin/false", "--oauth-refresh=false"}, io.Discard, d.logs)
	}()
	waitForDaemon(t, d.client)
	t.Cleanup(d.shutdown)
	return d
}

// shutdown stops the daemon and reports a start that would not come down.
func (d *drainDaemon) shutdown() {
	d.stop()
	select {
	case err := <-d.done:
		if err != nil {
			panic(fmt.Sprintf("the daemon returned %v after its context was cancelled:\n%s", err, d.logs.String()))
		}
	case <-time.After(10 * time.Second):
		panic("the daemon did not stop within 10s of its context being cancelled:\n" + d.logs.String())
	}
}

// daemon reads GET /api/daemon.
func (d *drainDaemon) daemon(t *testing.T) bridge.DaemonInfo {
	t.Helper()
	resp, err := d.client.Get("http://daemon/api/daemon")
	if err != nil {
		t.Fatalf("GET /api/daemon: %v", err)
	}
	defer resp.Body.Close()
	var info bridge.DaemonInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		t.Fatalf("decode GET /api/daemon: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/daemon = %d, want 200", resp.StatusCode)
	}
	return info
}

// awaitPhase polls GET /api/daemon until the reported operation reaches want.
func (d *drainDaemon) awaitPhase(t *testing.T, want string) bridge.DaemonInfo {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	var last bridge.DaemonInfo
	for time.Now().Before(deadline) {
		last = d.daemon(t)
		if last.Drain != nil && string(last.Drain.Phase) == want {
			return last
		}
		time.Sleep(20 * time.Millisecond)
	}
	if last.Drain == nil {
		t.Fatalf("the daemon reports no drain at all after 20s, want phase %q:\n%s", want, d.logs.String())
	}
	t.Fatalf("the daemon reports drain phase %q after 20s, want %q:\n%s", last.Drain.Phase, want, d.logs.String())
	return last
}

// TestADaemonInstallsTheDrainCoordinatorAtStartup: a real daemon start installs
// the instance's coordinator before anything dispatches, so the durable restart
// it can really serve is the one it advertises — and the drain routes answer from
// that coordinator instead of the 501 a daemon with none returns.
func TestADaemonInstallsTheDrainCoordinatorAtStartup(t *testing.T) {
	daemon := startDrainDaemon(t, true, nil)

	info := daemon.daemon(t)
	if !slices.Contains(info.Capabilities, bridge.CapabilityDurableRestartDrain) {
		t.Fatalf("GET /api/daemon advertises %v, want %q: a daemon that can serve a durable restart must say so",
			info.Capabilities, bridge.CapabilityDurableRestartDrain)
	}
	if info.InstanceID == "" {
		t.Fatal("the daemon reports no instance identity, so it cannot name the instance a drain belongs to")
	}
	if info.Drain != nil {
		t.Fatalf("GET /api/daemon reports drain %+v before anything is staged or requested", info.Drain)
	}

	pair := stageDrainPair(t, daemon.stateDir)
	body := fmt.Sprintf(`{"instanceId":%q,"targetId":%q}`, info.InstanceID, pair.ID)
	req, err := http.NewRequest(http.MethodPost, "http://daemon/api/daemon/drain/start", strings.NewReader(body))
	if err != nil {
		t.Fatalf("build the drain start request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	// The revision the caller last observed: nothing is recorded yet, so 0.
	req.Header.Set("If-Match", "0")
	resp, err := daemon.client.Do(req)
	if err != nil {
		t.Fatalf("POST /api/daemon/drain/start: %v", err)
	}
	defer resp.Body.Close()
	var answer struct {
		Drain struct {
			OperationID string `json:"operationId"`
			Phase       string `json:"phase"`
			Target      *struct {
				ID string `json:"id"`
			} `json:"target"`
		} `json:"drain"`
		Error string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&answer); err != nil {
		t.Fatalf("decode the drain start answer: %v", err)
	}
	if resp.StatusCode == http.StatusNotImplemented {
		t.Fatalf("POST /api/daemon/drain/start = 501 %q: the daemon installed no coordinator to answer it", answer.Error)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/daemon/drain/start = %d %q, want 200:\n%s", resp.StatusCode, answer.Error, daemon.logs.String())
	}
	if answer.Drain.OperationID == "" {
		t.Fatalf("the drain start answered no operation: %+v", answer.Drain)
	}
	if answer.Drain.Target == nil || answer.Drain.Target.ID != pair.ID {
		t.Fatalf("the drain start records target %+v, want the staged pair %s", answer.Drain.Target, pair.ID)
	}

	// The request is durable: the operation the route answered is the one the
	// daemon reports afterwards, on a fresh read.
	after := daemon.daemon(t)
	if after.Drain == nil || after.Drain.OperationID != answer.Drain.OperationID {
		t.Fatalf("GET /api/daemon reports drain %+v, want operation %s", after.Drain, answer.Drain.OperationID)
	}
}

// TestARestoredDrainSealsTheOwnerSetThisStartFound: a retained `installing`
// record is restored by the next start, and the owner set is sealed only once
// start-up discovery has finished — which is what lets the final barrier commit
// an activation after a process restart instead of answering "owner discovery has
// not finished" forever.
func TestARestoredDrainSealsTheOwnerSetThisStartFound(t *testing.T) {
	const instance = "0123456789abcdef0123456789abcdef"
	const operation = "drain-retained"
	daemon := startDrainDaemon(t, true, func(stateDir string) {
		if err := os.MkdirAll(stateDir, 0o700); err != nil {
			t.Fatalf("make the state directory: %v", err)
		}
		if err := os.WriteFile(filepath.Join(stateDir, "instance-id"), []byte(instance+"\n"), 0o600); err != nil {
			t.Fatalf("write the instance identity: %v", err)
		}
		store := drainstate.New(stateDir, instance)
		if err := store.CompareAndSave(0, drainstate.Record{
			RequestID:    operation,
			Phase:        drainstate.PhaseInstalling,
			SourceBootID: "the-process-before-this-one",
			Target:       drainstate.Pair{ID: "pair-retained", Version: "9.9.9"},
		}); err != nil {
			t.Fatalf("record the retained drain: %v", err)
		}
	})

	// The operation the previous process left is the one this daemon reports,
	// and it advanced to `draining`: the start found its owner set — empty, with
	// no child up yet — installed the gate on each owner it has, and sealed it.
	info := daemon.awaitPhase(t, drainstate.PhaseDraining)
	if info.Drain.OperationID != operation {
		t.Fatalf("the daemon reports operation %q, want the retained %q", info.Drain.OperationID, operation)
	}
	if info.InstanceID != instance {
		t.Fatalf("the daemon reports instance %q, want the recorded %q", info.InstanceID, instance)
	}
	if info.Drain.Target == nil || info.Drain.Target.ID != "pair-retained" {
		t.Fatalf("the daemon reports target %+v, want pair-retained", info.Drain.Target)
	}
}

// TestARestoredWithdrawalSettlesAtStartup: a withdrawal the process before this
// one committed but could not settle is finished by the next start, so admission
// reopens instead of a withdrawn deployment going on refusing work.
//
// The defect this holds shut is the unfinished thaw. A withdrawal settles once
// every owner has thawed, and the process that committed it can stop before the
// last acknowledgement arrives; nothing in the next start asked those owners to
// open their gates, so the record stayed at `withdrawing` and every submission
// kept answering daemon_draining until somebody restarted the daemon again
// (docs/daemon/durable-restart-drain.md, "Durability and failed activation").
func TestARestoredWithdrawalSettlesAtStartup(t *testing.T) {
	const instance = "0123456789abcdef0123456789abcdef"
	const operation = "drain-withdrawing"
	daemon := startDrainDaemon(t, true, func(stateDir string) {
		if err := os.MkdirAll(stateDir, 0o700); err != nil {
			t.Fatalf("make the state directory: %v", err)
		}
		if err := os.WriteFile(filepath.Join(stateDir, "instance-id"), []byte(instance+"\n"), 0o600); err != nil {
			t.Fatalf("write the instance identity: %v", err)
		}
		store := drainstate.New(stateDir, instance)
		if err := store.CompareAndSave(0, drainstate.Record{
			RequestID:        operation,
			Phase:            drainstate.PhaseWithdrawing,
			SourceBootID:     "the-process-before-this-one",
			Target:           drainstate.Pair{ID: "pair-withdrawn", Version: "9.9.9"},
			SuppressedTarget: "pair-withdrawn",
		}); err != nil {
			t.Fatalf("record the retained withdrawal: %v", err)
		}
	})

	// The withdrawal settles rather than waiting for an acknowledgement from a
	// process this start no longer has.
	info := daemon.awaitPhase(t, drainstate.PhaseWithdrawn)
	if info.Drain.OperationID != operation {
		t.Fatalf("the daemon reports operation %q, want the retained %q", info.Drain.OperationID, operation)
	}

	// And the daemon admits work again: a settled withdrawal is not a drain.
	pair := stageDrainPair(t, daemon.stateDir)
	body := fmt.Sprintf(`{"instanceId":%q,"targetId":%q}`, info.InstanceID, pair.ID)
	req, err := http.NewRequest(http.MethodPost, "http://daemon/api/daemon/drain/start", strings.NewReader(body))
	if err != nil {
		t.Fatalf("build the drain start request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("If-Match", fmt.Sprint(info.Drain.Revision))
	resp, err := daemon.client.Do(req)
	if err != nil {
		t.Fatalf("POST /api/daemon/drain/start: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("a drain request after the withdrawal settled = %d %s, want the operation it started:\n%s",
			resp.StatusCode, raw, daemon.logs.String())
	}
}
