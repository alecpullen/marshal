//go:build linux

package tunnels

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"marshal/internal/fleetprofile"
	"marshal/web/bridge/contract"
)

// This file is the real-SSH half of the F03 work: one disposable sshd, its
// own host and client keys, this machine's isolated client configuration for
// it, and two HTTP responders reached only through the tunnel. The tunnel is
// the production Run, with the real Exec Commands; nothing here scripts ssh.
//
// Every test in it is skipped, with the reason, when ssh, sshd or ssh-keygen
// is not on PATH, or when the fixture cannot run unprivileged.

// sshdFixture is a disposable sshd and the client configuration that reaches
// it: keys, known_hosts and a config file of its own, so no developer's ~/.ssh
// takes part.
type sshdFixture struct {
	t    *testing.T
	root string // the fixture's own directory
	home string // HOME the tunnel runs with; .ssh/config and known_hosts live here
	user string // the account sshd authenticates
	port int    // where sshd listens on 127.0.0.1

	cmd    *exec.Cmd
	stderr *syncBuffer
	ssh    string // a wrapper around the real ssh that reads the fixture's config
}

// requireSSHFixture skips a test whose real-SSH fixture cannot run, naming
// what is missing. It never skips silently: a run on a machine with the tools
// installed always goes ahead.
func requireSSHFixture(t *testing.T) {
	t.Helper()
	if testing.Short() {
		// A disposable sshd and three real ssh connections are a heavy
		// scenario: `scripts/test.sh quick` leaves it out, and
		// `scripts/test.sh full ./internal/tunnels` runs it.
		t.Skip("the real-SSH fixture is skipped under -short; run scripts/test.sh full ./internal/tunnels")
	}
	for _, program := range []string{"ssh", "sshd", "ssh-keygen"} {
		if _, err := exec.LookPath(program); err != nil {
			t.Skipf("the real-SSH fixture needs %s on PATH: %v", program, err)
		}
	}
	if os.Geteuid() == 0 {
		// An unprivileged sshd authenticates the account running it. As root
		// it needs a privilege-separation directory this fixture does not own.
		t.Skip("the real-SSH fixture runs sshd unprivileged, as the account under test")
	}
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skipf("the real-SSH fixture runs a shell command on the remote side: %v", err)
	}
}

// startSSHD makes the fixture: keys, configuration, and an sshd listening on a
// free loopback port. Everything it makes is removed when the test ends.
func startSSHD(t *testing.T) *sshdFixture {
	t.Helper()
	requireSSHFixture(t)
	user := os.Getenv("USER")
	if user == "" {
		who, err := exec.Command("id", "-un").Output()
		if err != nil {
			t.Skipf("the real-SSH fixture needs the account name: %v", err)
		}
		user = strings.TrimSpace(string(who))
	}
	root := t.TempDir()
	f := &sshdFixture{t: t, root: root, home: filepath.Join(root, "home"), user: user, stderr: &syncBuffer{}}
	for _, dir := range []string{f.home, filepath.Join(f.home, ".ssh"), filepath.Join(root, "bin")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("make %s: %v", dir, err)
		}
	}

	// Keys: the server's, and the one client identity its authorized_keys
	// accepts.
	hostKey := filepath.Join(root, "hostkey")
	clientKey := filepath.Join(f.home, ".ssh", "id_tunnel")
	for _, key := range []string{hostKey, clientKey} {
		run(t, "", "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key)
	}
	f.port = freeTCPPort(t)
	pub := readLines(t, hostKey+".pub")[0]
	fields := strings.Fields(pub)
	if len(fields) < 2 {
		t.Fatalf("the host key's public half is %q, want a type and a key", pub)
	}
	// Verified host keys: StrictHostKeyChecking=yes against this file is the
	// only way in, so a changed key fails the tunnel rather than being
	// accepted.
	writeFile(t, filepath.Join(f.home, ".ssh", "known_hosts"),
		fmt.Sprintf("[127.0.0.1]:%d %s %s\n", f.port, fields[0], fields[1]))
	writeFile(t, filepath.Join(root, "authorized_keys"), readFile(t, clientKey+".pub"))

	config := filepath.Join(root, "sshd_config")
	writeFile(t, config, fmt.Sprintf(`Port %d
AddressFamily inet
ListenAddress 127.0.0.1
HostKey %s
PidFile %s
AuthorizedKeysFile %s
StrictModes no
UsePAM no
PasswordAuthentication no
KbdInteractiveAuthentication no
PubkeyAuthentication yes
PermitRootLogin no
AllowUsers %s
PrintMotd no
UseDNS no
LogLevel VERBOSE
`, f.port, hostKey, filepath.Join(root, "sshd.pid"), filepath.Join(root, "authorized_keys"), user))

	f.start(config)
	t.Cleanup(f.stop)
	f.ssh = f.sshCommand(filepath.Join(f.home, ".ssh", "config"))
	return f
}

// sshCommand writes the ssh the tunnel runs: the real ssh with the fixture's
// configuration, unless the arguments already name one. ssh reads its user
// configuration from the passwd home rather than $HOME, so this is how a test
// keeps a developer's ~/.ssh out of the run; the multiplex request names
// -F /dev/null itself and is passed through untouched.
func (f *sshdFixture) sshCommand(config string) string {
	f.t.Helper()
	real, err := exec.LookPath("ssh")
	if err != nil {
		f.t.Fatalf("find ssh: %v", err)
	}
	path := filepath.Join(f.root, "bin", "ssh")
	script := `#!/bin/sh
for arg in "$@"; do
  if [ "$arg" = "-F" ]; then exec ` + real + ` "$@"; fi
done
exec ` + real + ` -F ` + config + ` "$@"
`
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		f.t.Fatalf("write the fixture's ssh wrapper: %v", err)
	}
	return path
}

// start runs sshd in the foreground and waits for it to answer. A restart uses
// the same port, which is what a reconnecting tunnel meets.
func (f *sshdFixture) start(config string) {
	f.t.Helper()
	// sshd refuses to run when argv[0] is not an absolute path.
	program, err := exec.LookPath("sshd")
	if err != nil {
		f.t.Fatalf("find sshd: %v", err)
	}
	f.cmd = exec.Command(program, "-D", "-e", "-f", config)
	f.cmd.Stderr = f.stderr
	if err := f.cmd.Start(); err != nil {
		f.t.Fatalf("start sshd: %v", err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp", f.addr(), 200*time.Millisecond)
		if err == nil {
			conn.Close()
			return
		}
		select {
		case <-time.After(20 * time.Millisecond):
		default:
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("sshd did not answer on %s in 15s: %v\n%s", f.addr(), err, f.stderr)
		}
	}
}

// stop ends sshd and waits for it, so a restart can have its port back.
func (f *sshdFixture) stop() {
	if f.cmd == nil || f.cmd.Process == nil {
		return
	}
	_ = f.cmd.Process.Kill()
	_, _ = f.cmd.Process.Wait()
	f.cmd = nil
}

// addr is where sshd listens.
func (f *sshdFixture) addr() string { return net.JoinHostPort("127.0.0.1", strconv.Itoa(f.port)) }

// clientHost is one alias this machine's isolated configuration gives sshd.
type clientHost struct {
	Name         string
	LocalForward []string // host:port pairs, each a forward of the owner's own
}

// writeClientConfig writes the client configuration the tunnel reads: one
// table per alias with the connection settings an alias may really hold, and
// under `Host *` a forward that must never be opened on Marshal's connection.
func (f *sshdFixture) writeClientConfig(hosts []clientHost, alwaysForward string) {
	f.t.Helper()
	var body strings.Builder
	for _, h := range hosts {
		fmt.Fprintf(&body, "Host %s\n", h.Name)
		fmt.Fprintf(&body, "  HostName 127.0.0.1\n")
		fmt.Fprintf(&body, "  Port %d\n", f.port)
		fmt.Fprintf(&body, "  User %s\n", f.user)
		fmt.Fprintf(&body, "  IdentityFile %s\n", filepath.Join(f.home, ".ssh", "id_tunnel"))
		body.WriteString("  IdentitiesOnly yes\n")
		body.WriteString("  StrictHostKeyChecking yes\n")
		fmt.Fprintf(&body, "  UserKnownHostsFile %s\n", filepath.Join(f.home, ".ssh", "known_hosts"))
		body.WriteString("  GlobalKnownHostsFile /dev/null\n")
		for _, forward := range h.LocalForward {
			fmt.Fprintf(&body, "  LocalForward %s\n", forward)
		}
		body.WriteString("\n")
	}
	if alwaysForward != "" {
		body.WriteString("Host *\n")
		fmt.Fprintf(&body, "  LocalForward %s\n", alwaysForward)
	}
	writeFile(f.t, filepath.Join(f.home, ".ssh", "config"), body.String())
}

// statusScript writes a fake remote Marshal: `<script> daemon status --json`
// prints the status document for a daemon on socket, with its preview listener
// on previewAddr when that is set.
func (f *sshdFixture) statusScript(name, socket, previewAddr string) string {
	f.t.Helper()
	document := `{"schemaVersion":1,"answering":true,"daemon":{"socket":"` + socket + `"`
	if previewAddr != "" {
		document += `,"previewAddr":"` + previewAddr + `"`
	}
	document += "}}"
	path := filepath.Join(f.root, "bin", "marshal-"+name)
	script := "#!/bin/sh\nprintf '%s\\n' '" + document + "'\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		f.t.Fatalf("write the remote marshal %s: %v", path, err)
	}
	return path
}

// instanceStatusScript writes a fake remote Marshal that answers for the daemon
// its command names: when the arguments carry instance — the selector every
// daemon command takes — it prints the document for instanceSocket, and
// otherwise the document for the destination's default daemon on
// defaultSocket. A tunnel that failed to carry the instance would forward the
// default daemon's socket, and the payload read through it says so.
func (f *sshdFixture) instanceStatusScript(name, instance, instanceSocket, defaultSocket string) string {
	f.t.Helper()
	named := `{"schemaVersion":1,"answering":true,"daemon":{"socket":"` + instanceSocket + `"}}`
	unnamed := `{"schemaVersion":1,"answering":true,"daemon":{"socket":"` + defaultSocket + `"}}`
	path := filepath.Join(f.root, "bin", "marshal-"+name)
	script := `#!/bin/sh
for arg in "$@"; do
  if [ "$arg" = "` + instance + `" ]; then
    printf '%s\n' '` + named + `'
    exit 0
  fi
done
printf '%s\n' '` + unnamed + `'
`
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		f.t.Fatalf("write the remote marshal %s: %v", path, err)
	}
	return path
}

// TestRealSSHDCarriesTheHostsInstance is the real-ssh half of plan 6.3's gap:
// an alias whose table names a non-default daemon on the far machine. The
// remote argv has to name the instance, the remote marshal then answers with
// that instance's socket, and the forward has to reach it — proved by reading a
// payload only that socket serves.
func TestRealSSHDCarriesTheHostsInstance(t *testing.T) {
	f := startSSHD(t)
	f.isolation(t)

	stagingSocket := filepath.Join(f.root, "remote-staging.sock")
	unixResponder(t, stagingSocket, "staging socket payload", "")
	defaultSocket := filepath.Join(f.root, "remote-default.sock")
	unixResponder(t, defaultSocket, "default socket payload", "")

	f.writeClientConfig([]clientHost{{Name: "box"}}, "")
	remote := f.instanceStatusScript("box", "staging", stagingSocket, defaultSocket)

	dir := t.TempDir()
	fleet := filepath.Join(dir, "fleet.toml")
	writeFile(t, fleet, fmt.Sprintf(`[hosts.box]
ssh = "box"
marshal = %q
instance = "staging"
`, remote))
	hostsDir := filepath.Join(dir, "hosts")

	rec, _, stderr := startTunnelRun(t, f, fleet, hostsDir)
	box := live(t, rec, "box")

	if box.Instance != "staging" {
		t.Errorf("the host's reported instance = %q, want %q", box.Instance, "staging")
	}
	wantLocal := filepath.Join(hostsDir, "box.sock")
	if box.Socket != wantLocal {
		t.Errorf("the host's local socket = %q, want the alias's own %q", box.Socket, wantLocal)
	}
	if got := getUnix(t, box.Socket); got != "staging socket payload" {
		t.Fatalf("the socket through box's tunnel = %q, want the staging instance's payload; the tunnel reached the default daemon instead: %s",
			got, stderr)
	}
}

// checkMaster asks ssh whether the master on control is still there.
func (f *sshdFixture) checkMaster(control, host string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, f.ssh,
		"-o", "ControlPath="+control,
		"-O", "check", host)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// masters is the ssh processes whose command line names control, as
// ps(1) reports them: the master is a real process, and a torn-down attempt
// leaves none.
func masters(t *testing.T, control string) []string {
	t.Helper()
	out, err := exec.Command("ps", "-eo", "pid=,args=").Output()
	if err != nil {
		t.Fatalf("ps: %v", err)
	}
	var found []string
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, control) && strings.Contains(line, "ssh") {
			found = append(found, strings.TrimSpace(line))
		}
	}
	return found
}

// responder is an HTTP server standing in for one on the remote side: the
// tunnel's forward is the only way to it, since its socket is a path this
// machine's sshd session reaches through the stream-local forward.
type responder struct {
	addr    string // the TCP address, when it serves one
	payload string
	server  *http.Server
}

// unixResponder is a responder on a unix socket at path, which is the address
// of a remote daemon's socket.
func unixResponder(t *testing.T, path, payload, previewAddr string) *responder {
	t.Helper()
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen on %s: %v", path, err)
	}
	r := serve(t, listener, payload, previewAddr)
	t.Cleanup(func() { _ = r.server.Close() })
	return r
}

// tcpResponder is a responder on a loopback port of this machine, which is the
// address of a remote preview listener.
func tcpResponder(t *testing.T, payload string) *responder {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for a preview responder: %v", err)
	}
	r := serve(t, listener, payload, "")
	r.addr = listener.Addr().String()
	t.Cleanup(func() { _ = r.server.Close() })
	return r
}

// serve answers "/" with the payload and "/api/daemon" with the daemon's
// answer, which is what the tunnel's readiness probe reads.
func serve(t *testing.T, listener net.Listener, payload, previewAddr string) *responder {
	t.Helper()
	r := &responder{payload: payload}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, payload)
	})
	mux.HandleFunc("/api/daemon", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"previewAddr": previewAddr})
	})
	r.server = &http.Server{Handler: mux}
	go func() { _ = r.server.Serve(listener) }()
	return r
}

// probeThroughSocket is the tunnel's readiness probe, as the daemon runs it: a
// GET /api/daemon over the local socket the forward opens.
func probeThroughSocket(ctx context.Context, socket string) (string, error) {
	body, err := httpOverUnix(context.WithoutCancel(ctx), socket, "/api/daemon")
	if err != nil {
		return "", err
	}
	var info struct {
		PreviewAddr string `json:"previewAddr"`
	}
	if err := json.Unmarshal([]byte(body), &info); err != nil {
		return "", err
	}
	return info.PreviewAddr, nil
}

// httpOverUnix is one GET over a unix socket, at urlPath.
func httpOverUnix(ctx context.Context, socket, urlPath string) (string, error) {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var dialer net.Dialer
			return dialer.DialContext(ctx, "unix", socket)
		},
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://marshal"+urlPath, nil)
	if err != nil {
		return "", err
	}
	response, err := client.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

// get is one GET over a TCP address, bounded, answering the body.
func get(t *testing.T, addr string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/", nil)
	if err != nil {
		t.Fatalf("build the request for %s: %v", addr, err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("GET %s: %v", addr, err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read %s: %v", addr, err)
	}
	return string(body)
}

// getUnix is one GET over a unix socket path, bounded, answering the body.
func getUnix(t *testing.T, socket string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	body, err := httpOverUnix(ctx, socket, "/")
	if err != nil {
		t.Fatalf("GET over %s: %v", socket, err)
	}
	return body
}

// startTunnelRun runs the production Run against the fixture's fleet.toml with
// real processes and the fixture's ssh, and remembers what it reported.
func startTunnelRun(t *testing.T, f *sshdFixture, fleet, dir string) (*recorder, *running, *syncBuffer) {
	t.Helper()
	rec := &recorder{}
	stderr := &syncBuffer{}
	run := &running{returned: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	run.cancel = cancel
	cfg := Config{
		FleetFile:  fleet,
		Dir:        dir,
		Report:     rec.report,
		Probe:      probeThroughSocket,
		Stderr:     stderr,
		SSH:        f.ssh,
		Poll:       100 * time.Millisecond,
		Check:      250 * time.Millisecond,
		Backoff:    100 * time.Millisecond,
		MaxBackoff: time.Second,
		LiveWithin: 25 * time.Second,
	}
	go func() {
		defer close(run.returned)
		run.err = Run(ctx, cfg)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-run.returned:
		case <-time.After(30 * time.Second):
			t.Errorf("Run did not return after its context ended")
		}
	})
	return rec, run, stderr
}

// freeTCPPort answers a port free on 127.0.0.1 at the time of the call.
func freeTCPPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("find a free port: %v", err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

// run runs one command to completion, failing the test with its output.
func run(t *testing.T, dir, program string, args ...string) string {
	t.Helper()
	cmd := exec.Command(program, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %q: %v\n%s", program, args, err, out)
	}
	return string(out)
}

// readFile is a file a test owns, as a string.
func readFile(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(body)
}

// readLines splits a text file into its lines, without the trailing empty one.
func readLines(t *testing.T, path string) []string {
	t.Helper()
	return strings.Split(strings.TrimRight(readFile(t, path), "\n"), "\n")
}

// isolation points every SSH path the tunnel could read at the fixture.
func (f *sshdFixture) isolation(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", f.home)
	t.Setenv("SSH_AUTH_SOCK", "")
	t.Setenv("SSH_AGENT_PID", "")
}

// live waits for a host to be reported live and answers its report.
func live(t *testing.T, rec *recorder, name string) contract.DaemonHost {
	t.Helper()
	idx := rec.wait(t, 0, hasState(name, contract.HostLive, ""))
	report, _ := rec.at(idx)
	host, _ := hostNamed(report, name)
	return host
}

// waitFor polls cond until it holds, failing the test with reason after the
// deadline.
func waitFor(t *testing.T, reason string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("waited 20s for %s", reason)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestRealSSHDForwardsOnlyWhatIsAsked is F03's acceptance check: a real sshd,
// a real ssh, and two application payloads read through the tunnel, with the
// forwards the owner's configuration names left unopened.
func TestRealSSHDForwardsOnlyWhatIsAsked(t *testing.T) {
	f := startSSHD(t)
	f.isolation(t)

	boxSocketPath := filepath.Join(f.root, "remote-box.sock")
	unixResponder(t, boxSocketPath, "box socket payload", "")
	soloSocketPath := filepath.Join(f.root, "remote-solo.sock")
	unixResponder(t, soloSocketPath, "solo socket payload", "")
	preview := tcpResponder(t, "box preview payload")

	const (
		alwaysForward = "127.0.0.1:61000 127.0.0.1:9"
		boxForward    = "127.0.0.1:61001 127.0.0.1:9"
	)
	f.writeClientConfig([]clientHost{
		{Name: "box", LocalForward: []string{boxForward}},
		{Name: "solo"},
	}, alwaysForward)

	// The box's daemon serves a preview listener; the solo's serves none.
	boxMarshal := f.statusScript("box", boxSocketPath, preview.addr)
	soloMarshal := f.statusScript("solo", soloSocketPath, "")

	dir := t.TempDir()
	fleet := filepath.Join(dir, "fleet.toml")
	writeFile(t, fleet, fmt.Sprintf(`[hosts.box]
ssh = "box"
marshal = %q

[hosts.solo]
ssh = "solo"
marshal = %q
`, boxMarshal, soloMarshal))
	hostsDir := filepath.Join(dir, "hosts")

	rec, _, stderr := startTunnelRun(t, f, fleet, hostsDir)
	box := live(t, rec, "box")
	solo := live(t, rec, "solo")

	// Both application requests succeed, through the forwards the tunnel
	// asked for.
	if got := getUnix(t, box.Socket); got != "box socket payload" {
		t.Fatalf("the socket through box's tunnel = %q, want the socket responder's payload", got)
	}
	if box.PreviewPort <= 0 {
		t.Fatalf("box's PreviewPort = %d, want the port its preview listener is forwarded to", box.PreviewPort)
	}
	if got := get(t, net.JoinHostPort("127.0.0.1", strconv.Itoa(box.PreviewPort))); got != "box preview payload" {
		t.Fatalf("box's preview through its port = %d = %q, want the preview responder's payload: %s",
			box.PreviewPort, got, stderr)
	}

	// The socket-only host is a tunnel with no second forward.
	if got := getUnix(t, solo.Socket); got != "solo socket payload" {
		t.Fatalf("the socket through solo's tunnel = %q, want the socket responder's payload", got)
	}
	if solo.PreviewPort != 0 {
		t.Fatalf("solo's PreviewPort = %d, want 0 for a host whose daemon serves no previews", solo.PreviewPort)
	}

	// Neither forward the owner's configuration names is open: both ports are
	// this test's to bind.
	for _, forward := range []string{alwaysForward, boxForward} {
		port := strings.Split(strings.Fields(forward)[0], ":")[1]
		listener, err := net.Listen("tcp", "127.0.0.1:"+port)
		if err != nil {
			t.Fatalf("the configured forward %q holds 127.0.0.1:%s: %v\n%s", forward, port, err, stderr)
		}
		listener.Close()
	}

	// Each host has one master of its own, and the control socket it is
	// reached on is that attempt's.
	for _, name := range []string{"box", "solo"} {
		control := filepath.Join(hostsDir, name+".ctl")
		if err := f.checkMaster(control, name); err != nil {
			t.Fatalf("the master for %s does not answer on %s: %v\n%s", name, control, err, stderr)
		}
		if got := masters(t, control); len(got) != 1 {
			t.Fatalf("%d ssh processes name %s, want the one master: %v", len(got), control, got)
		}
	}

	// The application payload is the one the responders serve, not something
	// left over from a previous attempt.
	if got := getUnix(t, box.Socket); got != "box socket payload" {
		t.Fatalf("the socket through box's tunnel = %q on a second read", got)
	}
}

// TestRealSSHDReconnectAndRemovalTearsDownWhatItOwned covers the lifecycle:
// a host removed while another is live drops its listener, its control socket
// and its master; an sshd that stops takes the attempt with it and a restarted
// one is reached again, with nothing of the failed attempt left behind.
func TestRealSSHDReconnectAndRemovalTearsDownWhatItOwned(t *testing.T) {
	f := startSSHD(t)
	f.isolation(t)

	boxSocketPath := filepath.Join(f.root, "remote-box.sock")
	unixResponder(t, boxSocketPath, "box socket payload", "")
	soloSocketPath := filepath.Join(f.root, "remote-solo.sock")
	unixResponder(t, soloSocketPath, "solo socket payload", "")
	preview := tcpResponder(t, "box preview payload")

	f.writeClientConfig([]clientHost{{Name: "box"}, {Name: "solo"}}, "")
	boxMarshal := f.statusScript("box", boxSocketPath, preview.addr)
	soloMarshal := f.statusScript("solo", soloSocketPath, "")

	dir := t.TempDir()
	fleet := filepath.Join(dir, "fleet.toml")
	both := fmt.Sprintf(`[hosts.box]
ssh = "box"
marshal = %q

[hosts.solo]
ssh = "solo"
marshal = %q
`, boxMarshal, soloMarshal)
	writeFile(t, fleet, both)
	hostsDir := filepath.Join(dir, "hosts")

	rec, _, stderr := startTunnelRun(t, f, fleet, hostsDir)
	box := live(t, rec, "box")
	solo := live(t, rec, "solo")
	previewAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(box.PreviewPort))
	if got := getUnix(t, box.Socket); got != "box socket payload" {
		t.Fatalf("the socket through box's tunnel = %q", got)
	}
	if got := get(t, previewAddr); got != "box preview payload" {
		t.Fatalf("the preview through box's tunnel = %q", got)
	}

	// Removing solo while box is live takes solo's forward, its control socket
	// and its master with it, and leaves box's tunnel alone.
	writeFile(t, fleet, fmt.Sprintf("[hosts.box]\nssh = \"box\"\nmarshal = %q\n", boxMarshal))
	rec.wait(t, 0, func(hosts []contract.DaemonHost) bool {
		_, kept := hostNamed(hosts, "solo")
		return !kept
	})
	soloControl := filepath.Join(hostsDir, "solo.ctl")
	waitFor(t, "solo's master to exit", func() bool { return len(masters(t, soloControl)) == 0 })
	// The master's exit and the runner's removal of its files are two steps:
	// the runner deletes the socket files after the stopped goroutine closes,
	// so each path is waited for rather than read once.
	waitFor(t, "solo's socket file to be removed", func() bool {
		_, err := os.Stat(solo.Socket)
		return os.IsNotExist(err)
	})
	waitFor(t, "solo's control socket to be removed", func() bool {
		_, err := os.Stat(soloControl)
		return os.IsNotExist(err)
	})
	if err := f.checkMaster(soloControl, "solo"); err == nil {
		t.Fatal("solo's master still answers after its host was removed")
	}
	if got := getUnix(t, box.Socket); got != "box socket payload" {
		t.Fatalf("box's tunnel stopped with solo's: the socket = %q", got)
	}

	// sshd stops: the attempt ends, and its listener goes with it.
	f.stop()
	down := rec.waitAfterLive(t, "box")
	waitFor(t, "box's preview listener to close", func() bool {
		conn, err := net.DialTimeout("tcp", previewAddr, 200*time.Millisecond)
		if err == nil {
			conn.Close()
			return false
		}
		return true
	})

	// sshd comes back on the same port: the tunnel is made again, and works.
	f.start(filepath.Join(f.root, "sshd_config"))
	back := rec.wait(t, down+1, hasState("box", contract.HostLive, ""))
	report, _ := rec.at(back)
	again, _ := hostNamed(report, "box")
	if got := getUnix(t, again.Socket); got != "box socket payload" {
		t.Fatalf("the socket through box's tunnel after the restart = %q: %s", got, stderr)
	}
	if got := get(t, net.JoinHostPort("127.0.0.1", strconv.Itoa(again.PreviewPort))); got != "box preview payload" {
		t.Fatalf("the preview through box's tunnel after the restart = %q", got)
	}
	if got := masters(t, filepath.Join(hostsDir, "box.ctl")); len(got) != 1 {
		t.Fatalf("%d ssh processes name box's control socket after the restart, want one: %v", len(got), got)
	}
}

// waitAfterLive is the report after the one that made name live, which is what
// a stop of its tunnel produces.
func (r *recorder) waitAfterLive(t *testing.T, name string) int {
	t.Helper()
	live := r.wait(t, 0, hasState(name, contract.HostLive, ""))
	return r.wait(t, live+1, func(hosts []contract.DaemonHost) bool {
		h, kept := hostNamed(hosts, name)
		return !kept || h.State != contract.HostLive
	})
}

// TestRealSSHDRequestWithoutTheMasterDoesNotConnect covers the fallback rule: a
// multiplex request whose control socket is not answering fails, and opens no
// connection and no listener of its own.
func TestRealSSHDRequestWithoutTheMasterDoesNotConnect(t *testing.T) {
	f := startSSHD(t)
	f.isolation(t)
	f.writeClientConfig([]clientHost{{Name: "box"}}, "")

	local := filepath.Join(t.TempDir(), "box.sock")
	remote := filepath.Join(f.root, "nothing.sock")
	control := filepath.Join(t.TempDir(), "absent.ctl")
	host := fleetprofile.Host{Name: "box", SSH: "box"}
	argv := forwardArgv("", host, control, local, remote, 0, "")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := Exec().Output(ctx, argv); err == nil {
		t.Fatal("the request succeeded with no master to answer it: ssh fell back to a connection of its own")
	}
	if _, err := os.Stat(local); !os.IsNotExist(err) {
		t.Fatalf("the failed request opened %s: %v", local, err)
	}
}
