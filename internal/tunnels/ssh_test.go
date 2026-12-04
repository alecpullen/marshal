package tunnels

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"marshal/internal/fleetprofile"
)

func TestStatusArgvAsksForTheJSONStatus(t *testing.T) {
	argv := statusArgv("", fleetprofile.Host{Name: "box", SSH: "me@box"})
	want := []string{
		"ssh",
		"-T",
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=15",
		"-o", "ForwardAgent=no",
		"-o", "ForwardX11=no",
		"-o", "PermitLocalCommand=no",
		"-o", "RemoteCommand=none",
		"-o", "ControlMaster=no",
		"-o", "ControlPath=none",
		"-o", "ClearAllForwardings=yes",
		"me@box",
		"'marshal' daemon status --json",
	}
	assertArgv(t, argv, want)
}

func TestRemoteCommandQuotesTheBinary(t *testing.T) {
	cases := []struct{ marshal, instance, want string }{
		{"/opt/my marshal/marshal", "", "'/opt/my marshal/marshal' daemon status --json"},
		{"/o'dd/marshal", "", `'/o'\''dd/marshal' daemon status --json`},
		{"~/.local/bin/marshal", "", "~/'.local/bin/marshal' daemon status --json"},
	}
	for _, c := range cases {
		if got := remoteCommand(c.marshal, c.instance); got != c.want {
			t.Errorf("remoteCommand(%q, %q) = %q, want %q", c.marshal, c.instance, got, c.want)
		}
	}
}

// TestTheStatusCommandCarriesTheHostsInstance is the gap plan 6.3 left: a host
// whose table names a daemon on the far machine asks for that instance's
// status, so the socket the tunnel forwards is that instance's. A host that
// names none — or names the default explicitly — is the command byte for byte
// as it was before named instances existed.
func TestTheStatusCommandCarriesTheHostsInstance(t *testing.T) {
	cases := []struct{ instance, want string }{
		{"", "'marshal' daemon status --json"},
		{"default", "'marshal' daemon status --json"},
		{"staging", "'marshal' daemon status --instance 'staging' --json"},
		{"staging.eu", "'marshal' daemon status --instance 'staging.eu' --json"},
	}
	for _, c := range cases {
		if got := remoteCommand("", c.instance); got != c.want {
			t.Errorf("remoteCommand(%q, %q) = %q, want %q", "", c.instance, got, c.want)
		}
	}

	// The selector rides in the host's own status argv, which is the command a
	// real ssh runs on the far machine.
	argv := statusArgv("", fleetprofile.Host{Name: "box-staging", SSH: "you@box", Instance: "staging"})
	if got, want := argv[len(argv)-1], "'marshal' daemon status --instance 'staging' --json"; got != want {
		t.Errorf("the remote command = %q, want %q", got, want)
	}
}

// TestTheMasterIsOneClearConnection covers the process the attempt supervises:
// the host's own destination, a control socket of its own, and every forward
// cleared so none of the owner's is opened on it.
func TestTheMasterIsOneClearConnection(t *testing.T) {
	const control = "/run/u/.local/share/marshal/daemon/hosts/box.ctl"
	argv := masterArgv("", fleetprofile.Host{Name: "box", SSH: "me@box"}, control)
	want := []string{
		"ssh", "-N",
		"-T",
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=15",
		"-o", "ForwardAgent=no",
		"-o", "ForwardX11=no",
		"-o", "PermitLocalCommand=no",
		"-o", "RemoteCommand=none",
		"-o", "ControlMaster=yes",
		"-o", "ControlPath=" + control,
		"-o", "ControlPersist=no",
		"-o", "ClearAllForwardings=yes",
		"-o", "StreamLocalBindUnlink=yes",
		"-o", "ServerAliveInterval=15",
		"-o", "ServerAliveCountMax=3",
		"me@box",
	}
	assertArgv(t, argv, want)
	if got := forwards(argv); len(got) != 0 {
		t.Fatalf("the master carries %q as -L, want no forward: the forward is requested over its control socket", got)
	}
}

// TestTheForwardRequestCarriesOnlyItsOwnForwards covers the multiplex request:
// a clean client configuration, the attempt's control socket, and no
// connection of its own.
func TestTheForwardRequestCarriesOnlyItsOwnForwards(t *testing.T) {
	const (
		control = "/run/u/.local/share/marshal/daemon/hosts/box.ctl"
		local   = "/run/u/.local/share/marshal/daemon/hosts/box.sock"
		remote  = "/home/u/.local/share/marshal/daemon/daemon.sock"
	)
	host := fleetprofile.Host{Name: "box", SSH: "me@box"}
	argv := forwardArgv("", host, control, local, remote, 0, "")
	want := []string{
		"ssh",
		"-F", os.DevNull,
		"-o", "ControlMaster=no",
		"-o", "ControlPath=" + control,
		"-O", "forward",
		"-L", local + ":" + remote,
		"me@box",
	}
	assertArgv(t, argv, want)

	// An address without the port it is forwarded to is no forward: the
	// listener would be 127.0.0.1:0, which carries nothing.
	argv = forwardArgv("", host, control, local, remote, 0, "127.0.0.1:54321")
	assertArgv(t, argv, want)
	if forwarded := forwards(argv); len(forwarded) != 1 {
		t.Fatalf("the request's -L arguments = %q, want only the socket's", forwarded)
	}
}

// TestTheForwardRequestForwardsThePreviewPort covers the request with a
// preview listener: a second -L to a loopback port of this machine's.
func TestTheForwardRequestForwardsThePreviewPort(t *testing.T) {
	const (
		control = "/run/u/.local/share/marshal/daemon/hosts/box.ctl"
		local   = "/run/u/.local/share/marshal/daemon/hosts/box.sock"
		remote  = "/home/u/.local/share/marshal/daemon/daemon.sock"
	)
	host := fleetprofile.Host{Name: "box", SSH: "me@box"}
	argv := forwardArgv("", host, control, local, remote, 54400, "127.0.0.1:54321")
	want := []string{
		"ssh",
		"-F", os.DevNull,
		"-o", "ControlMaster=no",
		"-o", "ControlPath=" + control,
		"-O", "forward",
		"-L", local + ":" + remote,
		"-L", "127.0.0.1:54400:127.0.0.1:54321",
		"me@box",
	}
	assertArgv(t, argv, want)

	// An IPv6 listener is bracketed, as net.JoinHostPort writes it.
	argv = forwardArgv("", host, control, local, remote, 54400, "[::1]:54321")
	if got, want := argv[len(argv)-2], "127.0.0.1:54400:[::1]:54321"; got != want {
		t.Fatalf("the preview forward = %q, want %q (argv %q)", got, want, argv)
	}
}

// TestEffectiveConfigurationOpensOnlyTheRequestedForwards is the F03 check:
// what the installed ssh settles on, with an isolated configuration, rather
// than what the argument list looks like.
//
// Three shapes are read:
//
//   - the master (ClearAllForwardings=yes): no local forward at all, so a
//     LocalForward in the owner's config is never opened on the tunnel;
//   - the multiplex request, under a hostile config of its own: exactly the
//     socket's and the preview's forwards;
//   - the single command this package used to run, with the same clearing
//     option and its own -L: no forward — the failure this design exists for,
//     since ClearAllForwardings clears the -L arguments on the command line
//     too.
func TestEffectiveConfigurationOpensOnlyTheRequestedForwards(t *testing.T) {
	ssh := lookSSH(t)
	const (
		control = "/run/u/.local/share/marshal/daemon/hosts/box.ctl"
		local   = "/run/u/.local/share/marshal/daemon/hosts/box.sock"
		remote  = "/home/u/.local/share/marshal/daemon/daemon.sock"
	)
	root := t.TempDir()
	home := filepath.Join(root, "home")
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatalf("make the isolated home: %v", err)
	}
	// The owner's configuration: an alias with nondefault connection settings
	// and a forward of their own, which is not one this tunnel may open.
	config := filepath.Join(root, "config")
	writeFile(t, config, `Host box
  HostName 203.0.113.9
  User remote
  Port 2222
  IdentityFile /run/u/.ssh/id_box
  ProxyJump bastion.example
  LocalForward 127.0.0.1:61000 127.0.0.1:61001
`)
	host := fleetprofile.Host{Name: "box", SSH: "box", Marshal: "/opt/marshal"}

	// The master resolves the alias, the identity and the route, and opens
	// nothing.
	master := effectiveConfig(t, ssh, config, home, masterArgv(ssh, host, control))
	if got := directives(master, "localforward"); len(got) != 0 {
		t.Fatalf("the master would open %q, want no forward at all", got)
	}
	for directive, want := range map[string]string{
		"hostname":     "203.0.113.9",
		"user":         "remote",
		"port":         "2222",
		"identityfile": "/run/u/.ssh/id_box",
	} {
		got := directives(master, directive)
		if len(got) == 0 || !strings.Contains(strings.Join(got, " "), want) {
			t.Errorf("the master's %s = %q, want %q: the alias, identity and route stay the owner's",
				directive, got, want)
		}
	}
	if got := strings.Join(append(directives(master, "proxyjump"), directives(master, "proxycommand")...), " "); !strings.Contains(got, "bastion.example") {
		t.Errorf("the master's jump = %q, want the configured bastion", got)
	}

	// The request carries the two forwards and nothing the owner configured,
	// even with a user config that names one under `Host *`.
	writeFile(t, filepath.Join(home, ".ssh", "config"), `Host *
  LocalForward 127.0.0.1:61002 127.0.0.1:61003
`)
	request := effectiveConfig(t, ssh, "", home,
		forwardArgv(ssh, host, control, local, remote, 54400, "127.0.0.1:54321"))
	got := directives(request, "localforward")
	want := []string{
		local + " " + remote,
		// ssh -G prints a TCP forward's addresses bracketed, as it parses them.
		"[127.0.0.1]:54400 [127.0.0.1]:54321",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("the request would open %q, want exactly %q", got, want)
	}
	if clear := directives(request, "clearallforwardings"); len(clear) > 0 && clear[0] != "no" {
		t.Errorf("the request clears forwards (%q), which cancels its own -L", clear)
	}

	// The shape this package used to run, kept as the recorded failure.
	single := []string{
		ssh, "-N",
		"-o", "ClearAllForwardings=yes",
		"-L", local + ":" + remote,
		"-L", "127.0.0.1:54400:127.0.0.1:54321",
		"box",
	}
	if got := directives(effectiveConfig(t, ssh, config, home, single), "localforward"); len(got) != 0 {
		t.Fatalf("a single ssh with ClearAllForwardings=yes and its own -L reports the forwards %q; "+
			"this test records OpenSSH clearing them (F03). If OpenSSH changed, re-check whether the "+
			"master's forwards still need a separate request, then update this test and ssh.go", got)
	}
}

func TestRemoteDaemonReadsThePreviewAddr(t *testing.T) {
	doc, err := os.ReadFile("../../test/contract/daemon-status.json")
	if err != nil {
		t.Fatalf("read the status contract: %v", err)
	}
	socket, previewAddr, err := remoteDaemon("box", doc)
	if err != nil {
		t.Fatalf("remoteDaemon: %v", err)
	}
	want := "/home/u/.local/share/marshal/daemon/daemon.sock"
	if socket != want {
		t.Fatalf("remoteDaemon socket = %q, want %q", socket, want)
	}
	if wantAddr := "127.0.0.1:54321"; previewAddr != wantAddr {
		t.Fatalf("remoteDaemon preview address = %q, want %q", previewAddr, wantAddr)
	}
}

func TestRemoteDaemonIgnoresANonLoopbackPreviewAddr(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:54321", "box.lan:54321", "[2001:db8::1]:54321", "garbage"} {
		doc := []byte(`{"schemaVersion":1,"answering":true,"daemon":{"socket":"/tmp/box.sock","previewAddr":"` + addr + `"}}`)
		_, previewAddr, err := remoteDaemon("box", doc)
		if err != nil {
			t.Fatalf("remoteDaemon(%q): %v", addr, err)
		}
		if previewAddr != "" {
			t.Errorf("remoteDaemon forwarded %q for the preview address %q, want none", previewAddr, addr)
		}
	}
}

func TestLoopbackAddrRefusesAnUnusablePort(t *testing.T) {
	// A port that is not a number, or outside 1..65535, is one ssh cannot
	// forward: it fails every attempt, so it is no preview listener.
	for _, addr := range []string{"127.0.0.1:abc", "localhost:99999", "127.0.0.1:0", "[::1]:-1", "::1:80"} {
		if got := loopbackAddr(addr); got != "" {
			t.Errorf("loopbackAddr(%q) = %q, want none", addr, got)
		}
	}
	for _, addr := range []string{"127.0.0.1:54321", "localhost:1", "[::1]:65535"} {
		if got := loopbackAddr(addr); got != addr {
			t.Errorf("loopbackAddr(%q) = %q, want it kept", addr, got)
		}
	}
}

func TestRemoteDaemonSaysTheDaemonIsNotAnswering(t *testing.T) {
	doc := []byte(`{"schemaVersion":1,"answering":false}`)
	_, _, err := remoteDaemon("box", doc)
	if err == nil {
		t.Fatal("remoteDaemon accepted a daemon that is not answering")
	}
	if want := "the daemon on box is not answering; start it there with marshal daemon start"; err.Error() != want {
		t.Fatalf("remoteDaemon error = %q, want %q", err.Error(), want)
	}
}

func TestRemoteDaemonRefusesAnotherSchema(t *testing.T) {
	doc := []byte(`{"schemaVersion":2,"answering":true,"daemon":{"socket":"/tmp/box.sock"}}`)
	_, _, err := remoteDaemon("box", doc)
	if err == nil {
		t.Fatal("remoteDaemon accepted schema 2")
	}
	if want := "box's marshal writes status schema 2; this marshal reads 1"; err.Error() != want {
		t.Fatalf("remoteDaemon error = %q, want %q", err.Error(), want)
	}
}

func TestFreeLoopbackPortAnswersAPort(t *testing.T) {
	port, err := freeLoopbackPort()
	if err != nil {
		t.Fatalf("freeLoopbackPort: %v", err)
	}
	if port <= 0 || port > 65535 {
		t.Fatalf("freeLoopbackPort = %d, want a port in range", port)
	}
	// The port it answered was free at the time: it can be bound now.
	listener, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		t.Fatalf("the answered port %d is not free: %v", port, err)
	}
	listener.Close()
}

func TestSocketPathRefusesALongName(t *testing.T) {
	_, err := socketPath("/tmp/m", strings.Repeat("n", 100))
	if err == nil {
		t.Fatal("socketPath accepted a 100-byte name")
	}
	if want := "is longer than a unix socket allows"; !strings.Contains(err.Error(), want) {
		t.Fatalf("socketPath error = %q, want it to contain %q", err.Error(), want)
	}
	path, err := socketPath("/tmp/m", "box")
	if err != nil {
		t.Fatalf("socketPath(box): %v", err)
	}
	if want := "/tmp/m/box.sock"; path != want {
		t.Fatalf("socketPath(box) = %q, want %q", path, want)
	}
}

// assertArgv fails unless got is exactly want.
func assertArgv(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("argv = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("argv[%d] = %q, want %q (whole argv %q)", i, got[i], want[i], got)
		}
	}
}

// lookSSH is the ssh on PATH, or a skip: a test that reads the installed ssh's
// effective configuration needs one.
func lookSSH(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("ssh")
	if err != nil {
		t.Skipf("the installed ssh is not on PATH, so its effective configuration cannot be read: %v", err)
	}
	return path
}

// writeFile writes a private file a test owns.
func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// effectiveConfig runs `ssh -G` for argv and answers the directives ssh
// settled on, by lowercase keyword. argv[0] is the ssh program; config, when
// not empty, is the -F handed to this probe (never to argv itself). The probe
// runs with HOME set to home, so no developer's ~/.ssh is read.
func effectiveConfig(t *testing.T, ssh, config, home string, argv []string) map[string][]string {
	t.Helper()
	args := []string{"-G"}
	if config != "" {
		args = append(args, "-F", config)
	}
	args = append(args, argv[1:]...)
	cmd := exec.Command(ssh, args...)
	cmd.Env = append(os.Environ(), "HOME="+home)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("ssh -G %q: %v", argv, err)
	}
	settled := map[string][]string{}
	for _, line := range strings.Split(string(out), "\n") {
		keyword, value, found := strings.Cut(line, " ")
		if !found {
			continue
		}
		keyword = strings.ToLower(keyword)
		settled[keyword] = append(settled[keyword], value)
	}
	return settled
}

// directives is every value ssh settled on for keyword.
func directives(settled map[string][]string, keyword string) []string {
	return settled[keyword]
}
