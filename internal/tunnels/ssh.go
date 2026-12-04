package tunnels

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"marshal/internal/fleetprofile"
)

// maxSocketPath is the longest unix socket path Run makes (macOS's limit).
const maxSocketPath = 103

// sshProgram is the ssh command: the host's own when it names one, else the
// one on this machine's PATH.
func sshProgram(ssh string) string {
	if ssh == "" {
		return "ssh"
	}
	return ssh
}

// sshOptions are the options the status command and the master share: no PTY,
// never a password prompt, a bounded connect, no agent or X11 hand-off, and no
// local command.
//
// What no -o here clears is the owner's connection routing: an alias, an
// IdentityFile, a ProxyCommand or ProxyJump in their config still decides how
// this machine reaches the host, which is theirs to define.
func sshOptions() []string {
	return []string{
		"-T",
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=15",
		"-o", "ForwardAgent=no",
		"-o", "ForwardX11=no",
		"-o", "PermitLocalCommand=no",
		"-o", "RemoteCommand=none",
	}
}

// statusArgv is the ssh command that prints h's daemon status document: a
// connection of its own, so it borrows no control socket and inherits no
// forward.
func statusArgv(ssh string, h fleetprofile.Host) []string {
	argv := []string{sshProgram(ssh)}
	argv = append(argv, sshOptions()...)
	argv = append(argv,
		"-o", "ControlMaster=no",
		"-o", "ControlPath=none",
		// A LocalForward/RemoteForward/DynamicForward in the owner's config
		// (under `Host *` it lands on every host) is a forward of theirs; a
		// status call opens none.
		"-o", "ClearAllForwardings=yes",
		h.SSH, remoteCommand(h.Marshal, h.Instance),
	)
	return argv
}

// masterArgv is the ssh -N master the attempt supervises: the one connection
// to h, with a control socket of its own, and no forwarding whatsoever.
//
// Every forward the owner's config names is cleared here, because a
// LocalForward under `Host *` would otherwise be opened on this tunnel.
// ClearAllForwardings clears the -L arguments on the command line as well as
// the config files' — so the forwards cannot be named here, and are requested
// over the control socket afterwards (forwardArgv). F03.
func masterArgv(ssh string, h fleetprofile.Host, control string) []string {
	argv := []string{sshProgram(ssh), "-N"}
	argv = append(argv, sshOptions()...)
	argv = append(argv,
		"-o", "ControlMaster=yes",
		"-o", "ControlPath="+control,
		"-o", "ControlPersist=no",
		"-o", "ClearAllForwardings=yes",
		// The master binds the forwards requested through its control socket,
		// so the option that lets a forward replace a socket left by an
		// earlier attempt belongs to it.
		"-o", "StreamLocalBindUnlink=yes",
		"-o", "ServerAliveInterval=15",
		"-o", "ServerAliveCountMax=3",
		h.SSH,
	)
	return argv
}

// forwardArgv is the ssh command that asks the master on control to forward
// local to remote, and to forward h's preview listener to previewPort on this
// machine when previewAddr is set.
//
// It is a multiplex request and never a connection: the destination it names
// only has to be the name the master was started for, and if the control
// socket is not answering ssh exits rather than opening a connection of its
// own. Its client configuration is empty (-F /dev/null), so no forward of the
// owner's can ride along with the ones named here: the request carries exactly
// these -L arguments.
func forwardArgv(ssh string, h fleetprofile.Host, control, local, remote string, previewPort int, previewAddr string) []string {
	argv := []string{
		sshProgram(ssh),
		"-F", os.DevNull,
		"-o", "ControlMaster=no",
		"-o", "ControlPath=" + control,
		"-O", "forward",
		"-L", local + ":" + remote,
	}
	if previewAddr != "" && previewPort > 0 {
		// Both halves are needed: an address with no port would forward to
		// 127.0.0.1:0, which carries nothing.
		argv = append(argv, "-L", "127.0.0.1:"+strconv.Itoa(previewPort)+":"+bracketed(previewAddr))
	}
	argv = append(argv, h.SSH)
	return argv
}

// bracketed is addr with an IPv6 host in brackets, as net.JoinHostPort writes
// it; an address it cannot split is left as it came.
func bracketed(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return net.JoinHostPort(host, port)
}

// remoteCommand is `<marshal> daemon status [--instance NAME] --json` as the
// remote shell reads it: the binary single-quoted, keeping a leading "~/"
// outside the quotes.
//
// instance is the daemon on that destination the host's table names. The
// selector is the one every daemon command takes, written where plan 6.3 put
// it — after the subcommand — so the remote answers for that instance's socket
// rather than the destination's default. A host that names no instance, or
// names the default one explicitly, is the command exactly as it was before
// named instances existed.
func remoteCommand(marshal, instance string) string {
	binary := marshal
	prefix := ""
	if strings.HasPrefix(binary, "~/") {
		// The remote shell expands "~" only unquoted.
		prefix, binary = "~/", strings.TrimPrefix(binary, "~/")
	}
	if binary == "" {
		prefix, binary = "", "marshal"
	}
	return prefix + shellQuote(binary) + " daemon status" + instanceFlag(instance) + " --json"
}

// instanceFlag is the ` --instance NAME` selector the remote command carries
// for a host whose table names a daemon on the far machine, and "" for one that
// reaches that destination's default daemon. "default" names the default
// explicitly, which is what a second alias for one destination writes, so it is
// the same daemon and the same command.
func instanceFlag(instance string) string {
	if instance == "" || instance == "default" {
		return ""
	}
	return " --instance " + shellQuote(instance)
}

// shellQuote is s as one remote shell word: single-quoted, with an embedded
// quote closed, escaped, and reopened.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// statusDoc is what `marshal daemon status --json` writes, as far as a tunnel
// reads it.
type statusDoc struct {
	SchemaVersion int  `json:"schemaVersion"`
	Answering     bool `json:"answering"`
	Daemon        struct {
		Socket      string `json:"socket"`
		PreviewAddr string `json:"previewAddr"`
	} `json:"daemon"`
}

// remoteDaemon reads the answering daemon's socket and preview address from a
// status document. The preview address is "" when the remote serves no
// previews, or names one that is not loopback: the remote only ever binds
// loopback, so a forward to anything else is not one.
func remoteDaemon(name string, doc []byte) (socket, previewAddr string, err error) {
	var status statusDoc
	if err := json.Unmarshal(doc, &status); err != nil {
		return "", "", fmt.Errorf("read %s's status document: %w", name, err)
	}
	if status.SchemaVersion != 1 {
		return "", "", fmt.Errorf("%s's marshal writes status schema %d; this marshal reads 1",
			name, status.SchemaVersion)
	}
	if !status.Answering {
		return "", "", fmt.Errorf("the daemon on %s is not answering; start it there with marshal daemon start", name)
	}
	if status.Daemon.Socket == "" {
		return "", "", fmt.Errorf("%s's daemon names no socket", name)
	}
	return status.Daemon.Socket, loopbackAddr(status.Daemon.PreviewAddr), nil
}

// loopbackAddr is addr when its host is loopback and its port one ssh can
// forward, and "" otherwise.
func loopbackAddr(addr string) string {
	if addr == "" {
		return ""
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return ""
	}
	// ssh forwards a numeric port in 1..65535: anything else fails every
	// attempt, so it is not a preview listener this tunnel can carry.
	if number, err := strconv.Atoi(port); err != nil || number < 1 || number > 65535 {
		return ""
	}
	switch {
	case host == "127.0.0.1", host == "::1":
		return net.JoinHostPort(host, port)
	case strings.EqualFold(host, "localhost"):
		return net.JoinHostPort(host, port)
	}
	return ""
}

// freeLoopbackPort answers a port free on 127.0.0.1 at the time of the call.
func freeLoopbackPort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("find a free loopback port for the preview forward: %w", err)
	}
	defer listener.Close()
	addr, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		return 0, fmt.Errorf("find a free loopback port for the preview forward: %s is not a TCP address", listener.Addr())
	}
	return addr.Port, nil
}

// socketPath is dir/<name>.sock, or an error when it is longer than
// maxSocketPath.
func socketPath(dir, name string) (string, error) {
	return unixPath(dir, name, ".sock")
}

// controlPath is dir/<name>.ctl: the control socket of the master one attempt
// starts for the host called name. Each attempt owns its own, so no attempt
// can borrow another's connection.
func controlPath(dir, name string) (string, error) {
	return unixPath(dir, name, ".ctl")
}

// unixPath is dir/<name><suffix>, or an error when it is longer than
// maxSocketPath.
func unixPath(dir, name, suffix string) (string, error) {
	path := filepath.Join(dir, name+suffix)
	if len(path) > maxSocketPath {
		return "", fmt.Errorf("the tunnel socket %s is longer than a unix socket allows; give the host a shorter name", path)
	}
	return path, nil
}
