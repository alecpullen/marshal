package tunnels

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"marshal/internal/fleetprofile"
	"marshal/web/bridge/contract"
)

// remoteSocketPath is the socket the scripted status document names.
const remoteSocketPath = "/home/u/.local/share/marshal/daemon/daemon.sock"

// statusDocument is `marshal daemon status --json` as a tunnel reads it, with
// no preview listener.
func statusDocument() []byte {
	return statusDocumentPreviewing("")
}

// statusDocumentPreviewing is the same document with daemon.previewAddr set.
func statusDocumentPreviewing(previewAddr string) []byte {
	if previewAddr == "" {
		return statusDocumentAt(remoteSocketPath)
	}
	return []byte(`{"schemaVersion":1,"answering":true,"daemon":{"socket":"` + remoteSocketPath +
		`","previewAddr":"` + previewAddr + `"}}`)
}

// statusDocumentAt is the status document of a daemon on socket, with no
// preview listener: what a remote marshal answers for the instance its command
// names.
func statusDocumentAt(socket string) []byte {
	return []byte(`{"schemaVersion":1,"answering":true,"daemon":{"socket":"` + socket + `"}}`)
}

// fixture is one test's fleet.toml, socket directory and fakes.
type fixture struct {
	t      *testing.T
	fleet  string
	dir    string
	cfg    Config
	script *script
	rec    *recorder
	probe  *prober
	stderr *syncBuffer
}

// newFixture is a fixture with production-shaped fakes and millisecond
// timings. A test overrides what it cares about before start.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	f := &fixture{
		t:      t,
		fleet:  filepath.Join(root, "fleet.toml"),
		dir:    filepath.Join(root, "hosts"),
		script: &script{},
		rec:    &recorder{},
		probe:  &prober{},
		stderr: &syncBuffer{},
	}
	f.script.outputFn = func([]string) ([]byte, error) { return statusDocument(), nil }
	f.script.startFn = func(argv []string) (Process, error) {
		// ssh binds and listens on its control socket once it has
		// authenticated; this stands in for that, so the attempt's wait for the
		// master and its removal of the socket are both real.
		return f.script.addControl(argv), nil
	}
	f.probe.fn = func(string) (string, error) { return "", nil }
	f.cfg = Config{
		FleetFile:  f.fleet,
		Dir:        f.dir,
		Report:     f.rec.report,
		Probe:      f.probe.probe,
		Stderr:     f.stderr,
		Commands:   f.script,
		Poll:       10 * time.Millisecond,
		Check:      10 * time.Millisecond,
		Backoff:    20 * time.Millisecond,
		MaxBackoff: 80 * time.Millisecond,
		LiveWithin: 2 * time.Second,
	}
	return f
}

// writeFleet writes fleet.toml, mode 0600, from name/ssh pairs.
func (f *fixture) writeFleet(pairs ...string) {
	f.t.Helper()
	var body strings.Builder
	for i := 0; i+1 < len(pairs); i += 2 {
		fmt.Fprintf(&body, "[hosts.%s]\nssh = %q\n", pairs[i], pairs[i+1])
	}
	f.writeFleetBody(body.String())
}

// writeFleetBody writes raw fleet.toml text, mode 0600, for a test whose
// tables hold more than writeFleet's name and destination.
func (f *fixture) writeFleetBody(body string) {
	f.t.Helper()
	if err := os.WriteFile(f.fleet, []byte(body), 0o600); err != nil {
		f.t.Fatalf("write fleet.toml: %v", err)
	}
}

// running is one Run started by a fixture.
type running struct {
	cancel   context.CancelFunc
	returned chan struct{}
	err      error // read after returned is closed
}

// start runs Run until the test ends.
func (f *fixture) start() *running {
	ctx, cancel := context.WithCancel(context.Background())
	r := &running{cancel: cancel, returned: make(chan struct{})}
	go func() {
		defer close(r.returned)
		r.err = Run(ctx, f.cfg)
	}()
	f.t.Cleanup(func() {
		r.cancel()
		select {
		case <-r.returned:
		case <-time.After(10 * time.Second):
			f.t.Errorf("Run did not return after its context ended")
		}
	})
	return r
}

// TestRunNeedsReportAndProbe covers the two required callbacks.
func TestRunNeedsReportAndProbe(t *testing.T) {
	probe := func(context.Context, string) (string, error) { return "", nil }
	report := func(context.Context, []contract.DaemonHost) error { return nil }

	err := Run(context.Background(), Config{Probe: probe})
	if err == nil {
		t.Fatal("Run started without a Report")
	}
	if want := "tunnels: Config.Report is required"; err.Error() != want {
		t.Fatalf("Run error = %q, want %q", err.Error(), want)
	}

	err = Run(context.Background(), Config{Report: report})
	if err == nil {
		t.Fatal("Run started without a Probe")
	}
	if want := "tunnels: Config.Probe is required"; err.Error() != want {
		t.Fatalf("Run error = %q, want %q", err.Error(), want)
	}
}

// TestTheFirstReportIsEmpty covers the report that clears a previous helper's.
func TestTheFirstReportIsEmpty(t *testing.T) {
	f := newFixture(t)
	f.writeFleet()
	f.start()

	// Several polls: a file with no hosts asks for nothing else.
	time.Sleep(150 * time.Millisecond)

	if got := f.rec.count(); got != 1 {
		t.Fatalf("%d reports, want exactly 1: %v", got, f.rec.all())
	}
	first, _ := f.rec.at(0)
	if len(first) != 0 {
		t.Fatalf("the first report holds %v, want no hosts", first)
	}
}

// TestALiveTunnelIsReported covers a forward that answers: connecting, then
// live, with the socket and destination it was made for.
func TestALiveTunnelIsReported(t *testing.T) {
	f := newFixture(t)
	f.writeFleet("box", "me@box")
	f.start()

	idx := f.rec.wait(t, 0, func(hosts []contract.DaemonHost) bool { return len(hosts) > 0 })
	if idx != 1 {
		t.Fatalf("the first report with a host is report %d, want 1 (after the empty one)", idx)
	}
	first, _ := f.rec.at(0)
	if len(first) != 0 {
		t.Fatalf("report 0 holds %v, want no hosts", first)
	}
	connecting, _ := f.rec.at(1)
	if h, ok := hostNamed(connecting, "box"); !ok || h.State != contract.HostConnecting {
		t.Fatalf("report 1 = %v, want box connecting", connecting)
	}

	liveIdx := f.rec.wait(t, 2, hasState("box", contract.HostLive, ""))
	report, _ := f.rec.at(liveIdx)
	h, _ := hostNamed(report, "box")
	if h.SSH != "me@box" {
		t.Errorf("SSH = %q, want %q", h.SSH, "me@box")
	}
	wantSocket := filepath.Join(f.dir, "box.sock")
	if h.Socket != wantSocket {
		t.Errorf("Socket = %q, want %q", h.Socket, wantSocket)
	}
	if h.Since == 0 {
		t.Error("Since is 0, want the time the state last changed")
	}
	if h.LastError != "" {
		t.Errorf("LastError = %q, want it clear on a live host", h.LastError)
	}

	starts := f.script.startArgvs()
	if len(starts) != 1 {
		t.Fatalf("Start was called %d times, want 1", len(starts))
	}
	control := filepath.Join(f.dir, "box.ctl")
	assertArgv(t, starts[0], masterArgv("", fleetprofile.Host{Name: "box", SSH: "me@box"}, control))

	requests := f.script.requestArgvs()
	if len(requests) != 1 {
		t.Fatalf("the forward was requested %d times, want 1", len(requests))
	}
	assertArgv(t, requests[0],
		forwardArgv("", fleetprofile.Host{Name: "box", SSH: "me@box"}, control, wantSocket, remoteSocketPath, 0, ""))

	if h.PreviewPort != 0 {
		t.Errorf("PreviewPort = %d, want 0 on a host that serves no previews", h.PreviewPort)
	}
	forwarded := forwards(requests[0])
	if len(forwarded) != 1 {
		t.Fatalf("the request has %d -L arguments (%q), want only the socket's", len(forwarded), forwarded)
	}
}

// TestTwoAliasesOfOneDestinationReachTheirOwnInstances is the gap plan 6.3
// left: one SSH destination carrying two aliases for two daemons. Each tunnel
// asks the remote marshal for the instance its table names, forwards to the
// socket that instance answered with, and binds a local socket of its own — so
// the two never collide, and a reconnect finds the socket it had.
func TestTwoAliasesOfOneDestinationReachTheirOwnInstances(t *testing.T) {
	const (
		defaultSocket  = "/home/u/.local/share/marshal/daemon/marshal.sock"
		stagingSocket  = "/home/u/.local/share/marshal/instances/staging/daemon/marshal.sock"
		defaultCommand = "'marshal' daemon status --json"
		stagingCommand = "'marshal' daemon status --instance 'staging' --json"
	)
	f := newFixture(t)
	// One destination, two daemons: its default, and the staging instance.
	f.writeFleetBody(`[hosts.box]
ssh = "you@box"

[hosts.box-staging]
ssh = "you@box"
instance = "staging"
`)
	// The remote marshal answers for the daemon the command names: a status
	// command carrying the selector reports the staging instance's socket, and
	// one without it reports the default's.
	f.script.outputFn = func(argv []string) ([]byte, error) {
		switch command := argv[len(argv)-1]; command {
		case defaultCommand:
			return statusDocumentAt(defaultSocket), nil
		case stagingCommand:
			return statusDocumentAt(stagingSocket), nil
		default:
			return nil, &CommandError{Code: 2, Line: "unexpected remote command: " + command}
		}
	}
	// Each attempt's process, by the control socket it owns, so the test can
	// fail one host's forward without guessing at a start order.
	var (
		procsMu sync.Mutex
		procs   = map[string]*fakeProcess{}
	)
	f.script.startFn = func(argv []string) (Process, error) {
		p := f.script.addControl(argv)
		procsMu.Lock()
		procs[controlOf(argv)] = p
		procsMu.Unlock()
		return p, nil
	}
	f.start()

	// Both live at once: one destination, two tunnels.
	idx := f.rec.wait(t, 0, func(hosts []contract.DaemonHost) bool {
		box, keptBox := hostNamed(hosts, "box")
		staging, keptStaging := hostNamed(hosts, "box-staging")
		return keptBox && keptStaging && box.State == contract.HostLive && staging.State == contract.HostLive
	})
	report, _ := f.rec.at(idx)
	box, _ := hostNamed(report, "box")
	staging, _ := hostNamed(report, "box-staging")

	// The local sockets are the aliases' own, and distinct.
	wantDefaultLocal := filepath.Join(f.dir, "box.sock")
	wantStagingLocal := filepath.Join(f.dir, "box-staging.sock")
	if box.Socket != wantDefaultLocal {
		t.Errorf("box's socket = %q, want %q", box.Socket, wantDefaultLocal)
	}
	if staging.Socket != wantStagingLocal {
		t.Errorf("box-staging's socket = %q, want %q", staging.Socket, wantStagingLocal)
	}
	if box.Socket == staging.Socket {
		t.Fatalf("both aliases bound %q: the two tunnels share one socket", box.Socket)
	}

	// The report names the instance each alias reaches, and nothing for the
	// destination's default.
	if box.Instance != "" {
		t.Errorf("box's reported instance = %q, want the empty default", box.Instance)
	}
	if staging.Instance != "staging" {
		t.Errorf("box-staging's reported instance = %q, want %q", staging.Instance, "staging")
	}

	// Each forward runs from the alias's own local socket to the socket its
	// own instance answered with.
	forwarded := map[string][]string{} // local socket -> remote ends, in order
	for _, argv := range f.script.requestArgvs() {
		for _, forward := range forwards(argv) {
			local, remote, ok := strings.Cut(forward, ":")
			if !ok {
				t.Fatalf("the forward %q is no local:remote pair", forward)
			}
			forwarded[local] = append(forwarded[local], remote)
		}
	}
	if got := forwarded[wantDefaultLocal]; len(got) != 1 || got[0] != defaultSocket {
		t.Errorf("box's forward = %q, want one to the default daemon's socket %q", got, defaultSocket)
	}
	if got := forwarded[wantStagingLocal]; len(got) != 1 || got[0] != stagingSocket {
		t.Errorf("box-staging's forward = %q, want one to the staging instance's socket %q", got, stagingSocket)
	}

	// Both remote commands ran, each naming its own daemon: the selector is
	// what makes the two tunnels reach two daemons on one machine.
	seen := map[string]int{}
	for _, argv := range f.script.outputArgvs() {
		seen[argv[len(argv)-1]]++
	}
	if seen[defaultCommand] == 0 {
		t.Errorf("the remote commands = %v, want one asking for the default daemon", seen)
	}
	if seen[stagingCommand] == 0 {
		t.Errorf("the remote commands = %v, want one asking for the staging instance", seen)
	}

	// A reconnect is the same tunnel: the attempt that replaces a failed
	// forward binds the socket the alias already had, and forwards to the same
	// instance's daemon.
	procsMu.Lock()
	stagingProcess := procs[filepath.Join(f.dir, "box-staging.ctl")]
	procsMu.Unlock()
	if stagingProcess == nil {
		t.Fatal("box-staging started no master, so there is no forward to fail")
	}
	stagingProcess.exit(&CommandError{Code: 255, Line: "Connection closed by remote host"})

	// The exit ends the attempt with a down report, and the attempt that
	// replaces it requests its forward before it reports live again: waiting
	// for both is what makes the reconnect visible rather than raced with.
	down := f.rec.wait(t, idx+1, hasState("box-staging", contract.HostDown, ""))
	restarted := f.rec.wait(t, down+1, hasState("box-staging", contract.HostLive, ""))
	report, _ = f.rec.at(restarted)
	staging, _ = hostNamed(report, "box-staging")
	if staging.Socket != wantStagingLocal {
		t.Errorf("box-staging's socket after the reconnect = %q, want the one it had, %q", staging.Socket, wantStagingLocal)
	}
	if staging.Instance != "staging" {
		t.Errorf("box-staging's reported instance after the reconnect = %q, want %q", staging.Instance, "staging")
	}
	var stagingForwards []string
	for _, argv := range f.script.requestArgvs() {
		for _, forward := range forwards(argv) {
			if local, remote, ok := strings.Cut(forward, ":"); ok && local == wantStagingLocal {
				stagingForwards = append(stagingForwards, remote)
			}
		}
	}
	if len(stagingForwards) < 2 {
		t.Fatalf("box-staging's forwards = %q, want one per attempt, so the reconnect is visible", stagingForwards)
	}
	for _, remote := range stagingForwards {
		if remote != stagingSocket {
			t.Errorf("a box-staging forward went to %q, want the staging instance's socket %q", remote, stagingSocket)
		}
	}
}

// TestAHostWithoutAnInstanceAsksForTheDefaultDaemon keeps today's argv for a
// host whose table names no instance: the tunnel reaches the destination's
// default daemon exactly as it did before a table could name one.
func TestAHostWithoutAnInstanceAsksForTheDefaultDaemon(t *testing.T) {
	f := newFixture(t)
	f.writeFleet("box", "me@box")
	f.start()

	idx := f.rec.wait(t, 0, hasState("box", contract.HostLive, ""))
	report, _ := f.rec.at(idx)
	box, _ := hostNamed(report, "box")
	if box.Instance != "" {
		t.Errorf("box's reported instance = %q, want the empty default", box.Instance)
	}

	outputs := f.script.outputArgvs()
	if len(outputs) == 0 {
		t.Fatal("no remote status command ran")
	}
	for _, argv := range outputs {
		if got, want := argv[len(argv)-1], remoteCommand("", ""); got != want {
			t.Errorf("the remote command = %q, want %q", got, want)
		}
	}
	if strings.Contains(strings.Join(outputs[len(outputs)-1], " "), "--instance") {
		t.Errorf("the remote command carries an instance for a host that names none: %q", outputs[len(outputs)-1])
	}
}

// TestALiveTunnelReportsItsPreviewPort covers a remote that serves previews:
// the request carries a second -L to a loopback port of this machine's, and
// the host is reported on that port.
func TestALiveTunnelReportsItsPreviewPort(t *testing.T) {
	const previewAddr = "127.0.0.1:54321"
	f := newFixture(t)
	f.writeFleet("box", "me@box")
	f.script.outputFn = func([]string) ([]byte, error) { return statusDocumentPreviewing(previewAddr), nil }
	f.probe.fn = func(string) (string, error) { return previewAddr, nil }
	f.start()

	liveIdx := f.rec.wait(t, 0, hasState("box", contract.HostLive, ""))
	report, _ := f.rec.at(liveIdx)
	h, _ := hostNamed(report, "box")
	if h.PreviewPort <= 0 {
		t.Fatalf("PreviewPort = %d, want the port the preview listener is forwarded to", h.PreviewPort)
	}

	requests := f.script.requestArgvs()
	if len(requests) == 0 {
		t.Fatal("the forward was never requested")
	}
	forwarded := forwards(requests[0])
	if len(forwarded) != 2 {
		t.Fatalf("the request's -L arguments = %q, want the socket's and the preview's", forwarded)
	}
	want := "127.0.0.1:" + strconv.Itoa(h.PreviewPort) + ":" + previewAddr
	if forwarded[1] != want {
		t.Fatalf("the preview forward = %q, want %q", forwarded[1], want)
	}
}

// TestAHostWithoutPreviewsReportsNoPort covers a daemon whose previews are off:
// no second -L, and no reported port.
func TestAHostWithoutPreviewsReportsNoPort(t *testing.T) {
	f := newFixture(t)
	f.writeFleet("box", "me@box")
	f.start()

	idx := f.rec.wait(t, 0, hasState("box", contract.HostLive, ""))
	report, _ := f.rec.at(idx)
	h, _ := hostNamed(report, "box")
	if h.PreviewPort != 0 {
		t.Fatalf("PreviewPort = %d, want 0 when the remote serves no previews", h.PreviewPort)
	}
	for i, argv := range f.script.requestArgvs() {
		if got := forwards(argv); len(got) != 1 {
			t.Fatalf("request %d's -L arguments = %q, want only the socket's", i, got)
		}
	}
}

// TestAMovedPreviewListenerRestartsTheTunnel covers a remote preview listener
// that moves while the tunnel is live: the process is stopped, and the next
// attempt forwards the address the daemon now serves.
func TestAMovedPreviewListenerRestartsTheTunnel(t *testing.T) {
	const (
		first  = "127.0.0.1:54321"
		second = "127.0.0.1:59999"
	)
	f := newFixture(t)
	f.writeFleet("box", "me@box")
	// A port of its own each attempt: a tunnel that kept the first one would
	// meet the "Address already in use" the per-attempt choice avoids.
	var (
		portsMu sync.Mutex
		ports   []int
	)
	chosen := func() []int {
		portsMu.Lock()
		defer portsMu.Unlock()
		return append([]int(nil), ports...)
	}
	f.cfg.FreePort = func() (int, error) {
		portsMu.Lock()
		defer portsMu.Unlock()
		port := 54400 + len(ports) + 1
		ports = append(ports, port)
		return port, nil
	}
	var moved atomic.Bool
	f.script.outputFn = func([]string) ([]byte, error) {
		if moved.Load() {
			return statusDocumentPreviewing(second), nil
		}
		return statusDocumentPreviewing(first), nil
	}
	f.probe.fn = func(string) (string, error) {
		if moved.Load() {
			return second, nil
		}
		return first, nil
	}
	f.start()

	live := f.rec.wait(t, 0, hasState("box", contract.HostLive, ""))
	moved.Store(true)

	// The moved listener ends the attempt, so the host is down with the move
	// as its reason, and carrying no port...
	down := f.rec.wait(t, live+1, hasState("box", contract.HostDown, "moved its preview listener to "+second))
	downReport, _ := f.rec.at(down)
	if h, _ := hostNamed(downReport, "box"); h.PreviewPort != 0 {
		t.Errorf("the down report's PreviewPort = %d, want 0", h.PreviewPort)
	}
	// ...and the next attempt forwards the new address. The wait is on the
	// recorded forward request, which is what the assertions below read: a
	// process is recorded when Start makes it, but the attempt asks for its
	// forwards only after its master answers on the control socket, so a
	// process count of two can be seen while the request is still the first
	// attempt's.
	deadline := time.Now().Add(5 * time.Second)
	for len(f.script.requestArgvs()) < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("the tunnel requested %d forwards in 5s, want the moved listener forwarded: %v",
				len(f.script.requestArgvs()), f.script.requestArgvs())
		}
		time.Sleep(time.Millisecond)
	}
	if p := f.script.process(0); p == nil || !p.stopped() {
		t.Fatal("the process forwarding the old preview address was not stopped")
	}
	if p := f.script.process(1); p == nil || p.stopped() {
		t.Fatal("the process forwarding the new preview address was stopped")
	}
	starts := f.script.requestArgvs()
	last := forwards(starts[len(starts)-1])
	if len(last) != 2 || !strings.HasSuffix(last[1], ":"+second) {
		t.Fatalf("the new forward's -L arguments = %q, want the preview forward to %s", last, second)
	}

	// The restart forwards its preview to a port of its own: the first
	// attempt's is one the old listener may still hold.
	given := chosen()
	if len(given) < 2 {
		t.Fatalf("FreePort was called %d times, want once per attempt: %v", len(given), given)
	}
	if given[0] == given[1] {
		t.Fatalf("both attempts were given the local preview port %d, want a port of its own each", given[0])
	}
	firstLocal, ok := previewForwardPort(starts[0])
	if !ok {
		t.Fatalf("the first forward carries no preview -L: %q", starts[0])
	}
	lastLocal, ok := previewForwardPort(starts[len(starts)-1])
	if !ok {
		t.Fatalf("the second forward carries no preview -L: %q", starts[len(starts)-1])
	}
	if firstLocal != given[0] {
		t.Errorf("the first forward's local preview port = %d, want the one FreePort answered, %d", firstLocal, given[0])
	}
	if lastLocal != given[1] {
		t.Errorf("the second forward's local preview port = %d, want the one FreePort answered, %d", lastLocal, given[1])
	}
	if lastLocal == firstLocal {
		t.Fatalf("both attempts forwarded the preview to the local port %d, want a distinct port each", lastLocal)
	}

	// The new attempt carries the address the daemon now serves, so every
	// Check tick finds it unchanged. A tunnel that compared each tick against
	// the previous attempt's address would restart forever.
	settled := f.rec.wait(t, down+1, func(hosts []contract.DaemonHost) bool {
		h, kept := hostNamed(hosts, "box")
		return kept && h.State == contract.HostLive && h.PreviewPort == given[1]
	})
	if settled <= down {
		t.Fatalf("the live report after the move is report %d, at or before the down one %d", settled, down)
	}
	time.Sleep(10 * f.cfg.Check)
	if n := f.script.startCount(); n != 2 {
		t.Fatalf("Start was called %d times after the move settled, want the 2 of the move: %v",
			n, f.script.startArgvs())
	}
	reports := f.rec.all()
	lastReport := reports[len(reports)-1]
	if h, kept := hostNamed(lastReport, "box"); !kept || h.State != contract.HostLive {
		t.Fatalf("the last report = %v, want box live ten ticks after the move", lastReport)
	}
}

// TestAFailedStatusCallIsDownWithItsLine covers ssh's own message becoming the
// host's last error.
func TestAFailedStatusCallIsDownWithItsLine(t *testing.T) {
	f := newFixture(t)
	f.writeFleet("box", "me@box")
	f.cfg.Backoff = time.Second
	f.cfg.MaxBackoff = time.Second
	f.script.outputFn = func([]string) ([]byte, error) {
		return nil, &CommandError{Code: 255, Line: "Permission denied (publickey)."}
	}
	f.start()

	idx := f.rec.wait(t, 0, hasState("box", contract.HostDown, "Permission denied (publickey)."))
	report, _ := f.rec.at(idx)
	h, _ := hostNamed(report, "box")
	if want := "Permission denied (publickey)."; h.LastError != want {
		t.Errorf("LastError = %q, want %q", h.LastError, want)
	}
	if n := f.script.startCount(); n != 0 {
		t.Errorf("Start was called %d times, want none", n)
	}
}

// TestAMissingMarshalNamesTheSetting covers ssh's 127: the host names the
// setting that fixes it.
func TestAMissingMarshalNamesTheSetting(t *testing.T) {
	f := newFixture(t)
	f.writeFleet("box", "me@box")
	f.cfg.Backoff = time.Second
	f.cfg.MaxBackoff = time.Second
	f.script.outputFn = func([]string) ([]byte, error) {
		return nil, &CommandError{Code: 127, Line: "sh: 1: marshal: not found"}
	}
	f.start()

	idx := f.rec.wait(t, 0, hasState("box", contract.HostDown, "set marshal ="))
	report, _ := f.rec.at(idx)
	h, _ := hostNamed(report, "box")
	if !strings.Contains(h.LastError, "set marshal =") {
		t.Fatalf("LastError = %q, want it to say how to set marshal", h.LastError)
	}
	if !strings.Contains(h.LastError, "[hosts.box]") {
		t.Errorf("LastError = %q, want it to name [hosts.box]", h.LastError)
	}
}

// TestAnExitedForwardIsRestartedWithBackoff covers a forward that dies at once,
// every time: it is started again, waiting at least Backoff and backing off as
// it goes.
func TestAnExitedForwardIsRestartedWithBackoff(t *testing.T) {
	f := newFixture(t)
	f.writeFleet("box", "me@box")
	f.cfg.Backoff = 20 * time.Millisecond
	f.cfg.MaxBackoff = 80 * time.Millisecond
	f.script.startFn = func([]string) (Process, error) {
		return newExitedProcess(&CommandError{Code: 255, Line: "Connection closed by remote host"}), nil
	}
	f.start()

	deadline := time.Now().Add(5 * time.Second)
	for f.script.startCount() < 5 {
		if time.Now().After(deadline) {
			t.Fatalf("Start was called %d times in 5s, want 5", f.script.startCount())
		}
		time.Sleep(time.Millisecond)
	}

	times := f.script.startTimes()
	gaps := make([]time.Duration, 0, len(times)-1)
	for i := 1; i < len(times); i++ {
		gap := times[i].Sub(times[i-1])
		gaps = append(gaps, gap)
		if gap < f.cfg.Backoff {
			t.Errorf("start %d came after %v, below Backoff %v", i, gap, f.cfg.Backoff)
		}
	}
	// The delay doubles, so the gaps grow and never shrink. The tolerance is
	// for a timer that fired late, not for a shrinking delay.
	for i := 1; i < len(gaps); i++ {
		if gaps[i]+20*time.Millisecond < gaps[i-1] {
			t.Errorf("the gap between starts shrank: %v then %v", gaps[i-1], gaps[i])
		}
	}
	if last := gaps[len(gaps)-1]; last < 2*f.cfg.Backoff {
		t.Errorf("the last gap %v is under twice Backoff %v; the delay never doubled", last, f.cfg.Backoff)
	}
}

// TestARetryStaysDownUntilLive covers D7's rule: a retry after down is not
// connecting again.
func TestARetryStaysDownUntilLive(t *testing.T) {
	f := newFixture(t)
	f.writeFleet("box", "me@box")
	f.cfg.Backoff = 10 * time.Millisecond
	f.cfg.MaxBackoff = 10 * time.Millisecond
	var calls atomic.Int32
	f.script.outputFn = func([]string) ([]byte, error) {
		if calls.Add(1) == 1 {
			return nil, &CommandError{Code: 255, Line: "Connection refused"}
		}
		return statusDocument(), nil
	}
	f.start()

	down := f.rec.wait(t, 0, hasState("box", contract.HostDown, "Connection refused"))
	live := f.rec.wait(t, down+1, hasState("box", contract.HostLive, ""))
	for i := down + 1; i <= live; i++ {
		report, _ := f.rec.at(i)
		if h, ok := hostNamed(report, "box"); ok && h.State == contract.HostConnecting {
			t.Fatalf("report %d, after the first down, says connecting: %v", i, report)
		}
	}
}

// TestAForwardThatNeverAnswersIsStopped covers a start that never becomes a
// tunnel: LiveWithin passes, the process is stopped, and the host is down.
func TestAForwardThatNeverAnswersIsStopped(t *testing.T) {
	f := newFixture(t)
	f.writeFleet("box", "me@box")
	f.cfg.LiveWithin = 400 * time.Millisecond
	f.cfg.Backoff = time.Second
	f.cfg.MaxBackoff = time.Second
	f.probe.fn = func(string) (string, error) { return "", errors.New("no answer") }
	f.start()

	f.rec.wait(t, 0, hasState("box", contract.HostDown, "did not answer"))
	if p := f.script.process(0); p == nil || !p.stopped() {
		t.Fatal("the process was not stopped after LiveWithin passed")
	}
	if control := filepath.Join(f.dir, "box.ctl"); !errors.Is(statErr(control), os.ErrNotExist) {
		t.Fatalf("the timed-out attempt left its control socket %s behind: %v", control, statErr(control))
	}
}

// TestAPartialForwardSetupEndsTheWholeAttempt covers a master that refused the
// request: one forward may already be installed and the other refused, so the
// attempt is torn down whole — the master stopped and its control socket
// removed — rather than left half-forwarding.
func TestAPartialForwardSetupEndsTheWholeAttempt(t *testing.T) {
	f := newFixture(t)
	f.writeFleet("box", "me@box")
	f.cfg.Backoff = time.Second
	f.cfg.MaxBackoff = time.Second
	f.script.requestFn = func([]string) error {
		return &CommandError{Code: 255, Line: "remote port forwarding failed for listen path /run/u/box.sock"}
	}
	f.start()

	f.rec.wait(t, 0, hasState("box", contract.HostDown, "forwarding failed for listen path"))
	if p := f.script.process(0); p == nil || !p.stopped() {
		t.Fatal("the master of a refused request was left running")
	}
	control := filepath.Join(f.dir, "box.ctl")
	if err := statErr(control); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the refused attempt left its control socket %s behind: %v", control, err)
	}
	if n := f.script.startCount(); n != 1 {
		t.Fatalf("Start was called %d times, want the one attempt", n)
	}
}

// TestAMasterThatExitsEndsTheAttemptAndIsMadeAgain covers a master that dies
// under a live tunnel: the attempt ends with its own error, and the next
// attempt starts a master and a control socket of its own.
func TestAMasterThatExitsEndsTheAttemptAndIsMadeAgain(t *testing.T) {
	f := newFixture(t)
	f.writeFleet("box", "me@box")
	f.cfg.Backoff = 20 * time.Millisecond
	f.cfg.MaxBackoff = 20 * time.Millisecond
	f.start()

	liveIdx := f.rec.wait(t, 0, hasState("box", contract.HostLive, ""))
	if p := f.script.process(0); p != nil {
		p.exit(&CommandError{Code: 255, Line: "Connection closed by remote host"})
	}
	down := f.rec.wait(t, liveIdx+1, hasState("box", contract.HostDown, "Connection closed by remote host"))
	back := f.rec.wait(t, down+1, hasState("box", contract.HostLive, ""))
	if back <= down {
		t.Fatalf("the live report after the master's exit is %d, at or before the down one %d", back, down)
	}
	if p := f.script.process(0); p == nil || !p.stopped() {
		t.Fatal("the master that exited was not stopped")
	}
	control := filepath.Join(f.dir, "box.ctl")
	if err := statErr(control); err != nil {
		t.Fatalf("the new attempt has no control socket at %s: %v", control, err)
	}
	if got := len(f.script.requestArgvs()); got < 2 {
		t.Fatalf("the forward was requested %d times, want the restarted attempt's request too", got)
	}
	if n := f.script.startCount(); n < 2 {
		t.Fatalf("Start was called %d times, want a master for the new attempt", n)
	}
}

// statErr is os.Stat's error, and nil when the path is there.
func statErr(path string) error {
	_, err := os.Stat(path)
	return err
}

// TestALiveTunnelWhoseDaemonStopsIsDown covers a remote daemon that stops
// answering: the host is down, carrying no preview port, ssh stays up, and a
// later answer is live again.
func TestALiveTunnelWhoseDaemonStopsIsDown(t *testing.T) {
	const previewAddr = "127.0.0.1:54321"
	f := newFixture(t)
	f.writeFleet("box", "me@box")
	f.script.outputFn = func([]string) ([]byte, error) { return statusDocumentPreviewing(previewAddr), nil }
	var failing atomic.Bool
	f.probe.fn = func(string) (string, error) {
		if failing.Load() {
			return "", errors.New("no route to the daemon")
		}
		return previewAddr, nil
	}
	f.start()

	live := f.rec.wait(t, 0, hasState("box", contract.HostLive, ""))
	liveReport, _ := f.rec.at(live)
	if h, _ := hostNamed(liveReport, "box"); h.PreviewPort == 0 {
		t.Fatalf("the live report's PreviewPort = 0, want the port the preview listener is forwarded to")
	}
	failing.Store(true)
	down := f.rec.wait(t, live+1, hasState("box", contract.HostDown, "daemon stopped answering"))
	if down <= live {
		t.Fatalf("the down report is report %d, at or before the live one %d", down, live)
	}
	// A down host carries no port: hostforward.go sets the origin header
	// whenever PreviewPort is above zero.
	downReport, _ := f.rec.at(down)
	if h, _ := hostNamed(downReport, "box"); h.PreviewPort != 0 {
		t.Errorf("the down report's PreviewPort = %d, want 0", h.PreviewPort)
	}
	if p := f.script.process(0); p == nil || p.stopped() {
		t.Fatal("the process was stopped while the host was only down")
	}
	failing.Store(false)
	back := f.rec.wait(t, down+1, hasState("box", contract.HostLive, ""))
	backReport, _ := f.rec.at(back)
	if h, _ := hostNamed(backReport, "box"); h.PreviewPort == 0 {
		t.Errorf("the live report after the answer's return has PreviewPort = 0, want the preview port back")
	}
}

// TestAHostAddedToTheFileStartsATunnel covers the re-read: a host written after
// Run started is tunneled.
func TestAHostAddedToTheFileStartsATunnel(t *testing.T) {
	f := newFixture(t)
	f.writeFleet()
	f.start()
	f.rec.wait(t, 0, func(hosts []contract.DaemonHost) bool { return len(hosts) == 0 })

	f.writeFleet("box", "me@box")
	f.rec.wait(t, 0, hasState("box", contract.HostLive, ""))
}

// TestAHostRemovedFromTheFileIsStopped covers the other way: its process is
// stopped, its socket file is removed, and the next report lacks it.
func TestAHostRemovedFromTheFileIsStopped(t *testing.T) {
	f := newFixture(t)
	f.writeFleet("box", "me@box")
	f.cfg.Poll = 5 * time.Millisecond
	f.start()

	live := f.rec.wait(t, 0, hasState("box", contract.HostLive, ""))
	if err := os.MkdirAll(f.dir, 0o700); err != nil {
		t.Fatalf("make the socket directory: %v", err)
	}
	socket := filepath.Join(f.dir, "box.sock")
	if err := os.WriteFile(socket, nil, 0o600); err != nil {
		t.Fatalf("write the socket file: %v", err)
	}

	f.writeFleet()
	f.rec.wait(t, live+1, func(hosts []contract.DaemonHost) bool {
		_, kept := hostNamed(hosts, "box")
		return !kept
	})

	if p := f.script.process(0); p == nil || !p.stopped() {
		t.Fatal("the removed host's process was not stopped")
	}
	if _, err := os.Stat(socket); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the socket file is still there: %v", err)
	}
}

// TestAChangedDestinationRestartsTheTunnel covers a host that now names another
// destination: its forward is made again.
func TestAChangedDestinationRestartsTheTunnel(t *testing.T) {
	f := newFixture(t)
	f.writeFleet("box", "me@box")
	f.cfg.Poll = 5 * time.Millisecond
	f.start()
	f.rec.wait(t, 0, hasState("box", contract.HostLive, ""))

	f.writeFleet("box", "me@other")

	idx := f.rec.wait(t, 0, func(hosts []contract.DaemonHost) bool {
		h, ok := hostNamed(hosts, "box")
		return ok && h.SSH == "me@other" && h.State == contract.HostLive
	})
	if idx < 0 {
		t.Fatal("the restarted tunnel was never reported live")
	}
	starts := f.script.startArgvs()
	if len(starts) < 2 {
		t.Fatalf("Start was called %d times, want the tunnel made again", len(starts))
	}
	last := starts[len(starts)-1]
	if got := last[len(last)-1]; got != "me@other" {
		t.Fatalf("the last Start was made for %q, want %q (argv %q)", got, "me@other", last)
	}
}

// TestAFileThatCannotLoadKeepsTheTunnels covers a file that stops being private:
// the tunnels keep running, and the load error is written once.
func TestAFileThatCannotLoadKeepsTheTunnels(t *testing.T) {
	f := newFixture(t)
	f.writeFleet("box", "me@box")
	f.cfg.Poll = 5 * time.Millisecond
	f.start()
	f.rec.wait(t, 0, hasState("box", contract.HostLive, ""))

	// Make the file non-private before rewriting it: with the rewrite first,
	// a poll can see a valid private file with no hosts in between, which
	// stops the tunnel for the right reason and masks what this test is
	// about.
	if err := os.Chmod(f.fleet, 0o644); err != nil {
		t.Fatalf("make fleet.toml readable by others: %v", err)
	}
	f.writeFleet()

	// Several polls: the same error is only written once.
	time.Sleep(150 * time.Millisecond)

	if p := f.script.process(0); p == nil || p.stopped() {
		t.Fatal("the tunnel was stopped when the file could not be loaded")
	}
	written := f.stderr.String()
	if got := strings.Count(written, "tunnels: "); got != 1 {
		t.Fatalf("%d load errors written, want 1: %q", got, written)
	}
	if !strings.Contains(written, "fleet.toml") {
		t.Fatalf("stderr = %q, want the load error", written)
	}
}

// TestRunStopsEverySSHWhenTheContextEnds covers the shutdown: Run returns nil
// once every forward it made is stopped.
func TestRunStopsEverySSHWhenTheContextEnds(t *testing.T) {
	f := newFixture(t)
	f.writeFleet("box", "me@box", "rack", "me@rack")
	run := f.start()
	f.rec.wait(t, 0, hasState("box", contract.HostLive, ""))
	f.rec.wait(t, 0, hasState("rack", contract.HostLive, ""))
	if n := f.script.startCount(); n != 2 {
		t.Fatalf("Start was called %d times, want one per host", n)
	}

	run.cancel()
	select {
	case <-run.returned:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after its context ended")
	}
	if run.err != nil {
		t.Fatalf("Run = %v, want nil", run.err)
	}
	for i := 0; i < 2; i++ {
		if p := f.script.process(i); p == nil || !p.stopped() {
			t.Errorf("process %d was not stopped", i)
		}
	}
}

// script is Commands that answers what the test says, and remembers the calls.
type script struct {
	mu        sync.Mutex
	outputFn  func(argv []string) ([]byte, error)
	requestFn func(argv []string) error
	startFn   func(argv []string) (Process, error)
	outputs   [][]string
	requests  [][]string
	starts    [][]string
	times     []time.Time
	procs     []*fakeProcess
}

// isForwardRequest is whether argv asks a master for its forwards rather than
// running a command on the host.
func isForwardRequest(argv []string) bool {
	for i := 0; i+1 < len(argv); i++ {
		if argv[i] == "-O" && argv[i+1] == "forward" {
			return true
		}
	}
	return false
}

// controlOf is the control socket argv names, if it names one.
func controlOf(argv []string) string {
	for i := 0; i+1 < len(argv); i++ {
		if argv[i] == "-o" && strings.HasPrefix(argv[i+1], "ControlPath=") {
			return strings.TrimPrefix(argv[i+1], "ControlPath=")
		}
	}
	return ""
}

// Output is the remote status command, and the multiplex request for forwards.
func (s *script) Output(_ context.Context, argv []string) ([]byte, error) {
	s.mu.Lock()
	if isForwardRequest(argv) {
		s.requests = append(s.requests, append([]string(nil), argv...))
		fn := s.requestFn
		s.mu.Unlock()
		if fn == nil {
			return nil, nil
		}
		return nil, fn(argv)
	}
	s.outputs = append(s.outputs, append([]string(nil), argv...))
	fn := s.outputFn
	s.mu.Unlock()
	if fn == nil {
		return nil, &CommandError{Code: -1}
	}
	return fn(argv)
}

// Start is the master, and remembers every process it made.
func (s *script) Start(argv []string) (Process, error) {
	s.mu.Lock()
	s.starts = append(s.starts, append([]string(nil), argv...))
	s.times = append(s.times, time.Now())
	fn := s.startFn
	s.mu.Unlock()
	if fn == nil {
		return nil, &CommandError{Code: -1}
	}
	return fn(argv)
}

// addLive records and answers a process that runs until it is stopped.
func (s *script) addLive() *fakeProcess {
	p := newLiveProcess()
	s.mu.Lock()
	s.procs = append(s.procs, p)
	s.mu.Unlock()
	return p
}

// addControl is addLive with a listener bound on the control socket argv names,
// as a master that has authenticated has.
func (s *script) addControl(argv []string) *fakeProcess {
	p := newLiveProcess()
	if control := controlOf(argv); control != "" {
		if listener, err := net.Listen("unix", control); err == nil {
			p.listener = listener
		}
	}
	s.mu.Lock()
	s.procs = append(s.procs, p)
	s.mu.Unlock()
	return p
}

// processCount is how many masters were recorded as processes. A start records
// its argv before its process, so this is the count to wait on before asking
// for that process.
func (s *script) processCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.procs)
}

// startCount is how many masters were started.
func (s *script) startCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.starts)
}

// startArgvs is every master's argv, oldest first.
func (s *script) startArgvs() [][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([][]string, len(s.starts))
	copy(out, s.starts)
	return out
}

// requestArgvs is every multiplex request's argv, oldest first.
func (s *script) requestArgvs() [][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([][]string, len(s.requests))
	copy(out, s.requests)
	return out
}

// outputArgvs is every remote status command's argv, oldest first.
func (s *script) outputArgvs() [][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([][]string, len(s.outputs))
	copy(out, s.outputs)
	return out
}

// startTimes is when each forward was started, oldest first.
func (s *script) startTimes() []time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]time.Time, len(s.times))
	copy(out, s.times)
	return out
}

// process is the nth started process, or nil.
func (s *script) process(i int) *fakeProcess {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i < 0 || i >= len(s.procs) {
		return nil
	}
	return s.procs[i]
}

// fakeProcess is one started ssh.
type fakeProcess struct {
	done     chan struct{}
	err      error
	stops    atomic.Int32
	listener net.Listener // the control socket, when it has one

	mu     sync.Mutex // guards err above and closed
	closed bool
}

// newLiveProcess is a process that runs until it is stopped.
func newLiveProcess() *fakeProcess {
	return &fakeProcess{done: make(chan struct{})}
}

// newExitedProcess is a process that has already exited with err.
func newExitedProcess(err error) *fakeProcess {
	p := &fakeProcess{done: make(chan struct{}), err: err, closed: true}
	close(p.done)
	return p
}

// Done is closed once the process has exited.
func (p *fakeProcess) Done() <-chan struct{} { return p.done }

// Err is why the process exited, once it has.
func (p *fakeProcess) Err() error {
	select {
	case <-p.done:
		return p.err
	default:
		return nil
	}
}

// Stop ends the process and counts how often it was asked to. It is safe to
// call twice, and after the process has exited.
func (p *fakeProcess) Stop() {
	p.stops.Add(1)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.close()
}

// stopped is whether Stop was called.
func (p *fakeProcess) stopped() bool { return p.stops.Load() > 0 }

// exit ends the process with err, as an ssh that was cut off does.
func (p *fakeProcess) exit(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.err = err
	p.close()
}

// close ends the process and the control socket it listened on. The caller
// holds p.mu.
func (p *fakeProcess) close() {
	if p.listener != nil {
		_ = p.listener.Close()
		p.listener = nil
	}
	if !p.closed {
		p.closed = true
		close(p.done)
	}
}

// recorder is Report that keeps every set it was given.
type recorder struct {
	mu      sync.Mutex
	reports [][]contract.DaemonHost
}

// report records one set.
func (r *recorder) report(_ context.Context, hosts []contract.DaemonHost) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reports = append(r.reports, append([]contract.DaemonHost(nil), hosts...))
	return nil
}

// count is how many reports have been made.
func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.reports)
}

// at is report i, if it has been made.
func (r *recorder) at(i int) ([]contract.DaemonHost, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if i < 0 || i >= len(r.reports) {
		return nil, false
	}
	return r.reports[i], true
}

// all is every report, oldest first.
func (r *recorder) all() [][]contract.DaemonHost {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([][]contract.DaemonHost, len(r.reports))
	copy(out, r.reports)
	return out
}

// wait waits for a report at or after from that matches, and answers its index.
func (r *recorder) wait(t *testing.T, from int, matches func([]contract.DaemonHost) bool) int {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		reports := make([][]contract.DaemonHost, len(r.reports))
		copy(reports, r.reports)
		r.mu.Unlock()
		for i := from; i < len(reports); i++ {
			if matches(reports[i]) {
				return i
			}
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("no report from %d on matched within 5s; reports = %v", from, r.all())
	return -1
}

// prober is Probe, answering what the test says and remembering the sockets.
type prober struct {
	mu     sync.Mutex
	fn     func(socket string) (string, error)
	calls  int
	socket []string
}

// probe asks the daemon at socket, and answers the preview address it reports.
func (p *prober) probe(_ context.Context, socket string) (string, error) {
	p.mu.Lock()
	p.calls++
	p.socket = append(p.socket, socket)
	fn := p.fn
	p.mu.Unlock()
	if fn == nil {
		return "", nil
	}
	return fn(socket)
}

// syncBuffer is an io.Writer a test can read while Run writes to it.
type syncBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

// Write adds p to the buffer.
func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// String is what has been written so far.
func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// hostNamed is the host called name in hosts, if it is there.
func hostNamed(hosts []contract.DaemonHost, name string) (contract.DaemonHost, bool) {
	for _, h := range hosts {
		if h.Name == name {
			return h, true
		}
	}
	return contract.DaemonHost{}, false
}

// forwards is every -L argument in an ssh argv, in order.
func forwards(argv []string) []string {
	var out []string
	for i := 0; i+1 < len(argv); i++ {
		if argv[i] == "-L" {
			out = append(out, argv[i+1])
		}
	}
	return out
}

// previewForwardPort is the local port of argv's preview -L, and whether argv
// carries one.
func previewForwardPort(argv []string) (int, bool) {
	carried := forwards(argv)
	if len(carried) < 2 {
		return 0, false
	}
	// The preview forward is 127.0.0.1:<port>:<the remote listener>.
	parts := strings.Split(carried[1], ":")
	if len(parts) < 2 {
		return 0, false
	}
	port, err := strconv.Atoi(parts[1])
	if err != nil {
		return 0, false
	}
	return port, true
}

// hasState matches a report whose host name is in state, with a last error
// holding lastErr when that is set.
func hasState(name string, state contract.HostState, lastErr string) func([]contract.DaemonHost) bool {
	return func(hosts []contract.DaemonHost) bool {
		h, ok := hostNamed(hosts, name)
		if !ok || h.State != state {
			return false
		}
		return lastErr == "" || strings.Contains(h.LastError, lastErr)
	}
}
