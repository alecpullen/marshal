package bridge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// containerSocketDir is where the per-agent socket volume is mounted
// inside the container, and containerSocketName the socket within it.
const (
	containerSocketDir  = "/run/marshal"
	containerSocketName = "agent.sock"
	// containerViewersName is the viewer socket the agent serves beside its
	// control socket, in the same socket directory on both sides of the
	// boundary (decision 6).
	containerViewersName = "viewers.sock"
	// containerViewersEnv names the environment variable the agent reads at
	// startup to learn where to serve viewers (decision 3). It is a literal
	// because everything under web/ is standard-library only and so may not
	// import marshal/internal/acp. An image whose marshal predates it ignores
	// the variable and starts as before, with no viewer socket.
	containerViewersEnv = "MARSHAL_ACP_VIEWERS"
	containerWorkDir    = "/work"
	// containerConfigDir and containerDataDir are where the shared homes
	// mount; XDG_CONFIG_HOME and MARSHAL_DATA_DIR point at them.
	containerConfigDir = "/marshal/config"
	containerDataDir   = "/marshal/data"
)

// defaultDialTimeout bounds how long we wait for a freshly started
// container to bind its socket before giving up.
const defaultDialTimeout = 30 * time.Second

// ContainerConfig describes one agent's container. Every field is
// supplied explicitly — nothing is inherited from the host environment,
// because an agent must receive exactly the credentials its spawn record
// grants it.
type ContainerConfig struct {
	// Runtime is the absolute path to docker or podman.
	Runtime string
	// Image is the agent image reference.
	Image string
	// Name is the container name, derived from the agent id so it can be
	// found again after a control-plane restart.
	Name string
	// WorkspaceDir is the host directory bind-mounted at /work.
	WorkspaceDir string
	// SocketDir is the host directory bind-mounted at /run/marshal.
	SocketDir string
	// RuntimeName is "docker" or "podman" — names the runtime a derived image
	// builds with. Empty defaults to docker syntax.
	RuntimeName string
	// StateDir is the host directory every state subpath binds under: a state
	// mount is a bind of StateDir/<subpath>.
	StateDir string
	// HomeConfigDir, when non-empty, is a host directory bound read-only as the
	// shared config home, in place of HomeConfigSubpath.
	HomeConfigDir string
	// WorkSubpath is the subpath within the state volume for the agent's
	// workspace (e.g. "work/<agentID>").
	WorkSubpath string
	// SocketSubpath is the subpath within the state volume for the
	// agent's socket directory (e.g. "sockets/<agentID>").
	SocketSubpath string
	// LocalMount, when non-empty, is a host path bind-mounted at /work
	// for LocalPath agents. When empty, the workspace is a volume
	// subpath. The source is the daemon's view of the path, so a
	// containerized bridge must hand it the translated host path.
	LocalMount string
	// HomeConfigSubpath and HomeDataSubpath are state-volume subpaths
	// mounted at containerConfigDir and containerDataDir, so every agent
	// shares one config home and one data home. Empty disables both.
	HomeConfigSubpath string
	HomeDataSubpath   string
	// Network is a user-defined network to join (the egress proxy's
	// internal network). Empty uses the runtime default. "host" and
	// "container:" modes are never honoured.
	Network string
	// ExtraVolumes are further state-volume subpath mounts.
	ExtraVolumes []VolumeSubpath
	// CPUs and MemoryMB cap the container. Zero means unlimited.
	CPUs     float64
	MemoryMB int
	// Env is injected verbatim. Never populate this from os.Environ().
	Env map[string]string
	// ExtraMounts are pre-rendered runtime arguments (--mount …) appended
	// after the socket mount: a workspace's library, volume and file
	// mounts. The workspace code validates every target.
	ExtraMounts []string
	// ExtraEnv is merged over Env before the sorted env loop.
	ExtraEnv map[string]string
}

// commandRunner executes a container-runtime command and returns its
// combined output.
type commandRunner func(name string, args ...string) ([]byte, error)

// containerTransport runs one agent inside a long-lived container and
// speaks JSON-RPC to it over a unix socket on a shared volume.
type containerTransport struct {
	cfg ContainerConfig

	mu   sync.Mutex
	conn net.Conn
	// lost is closed when this generation's read half observes the
	// agent hang up (read error or EOF). Wait selects on it so a lost
	// connection is observed as a generation boundary even while the
	// container keeps running. Replaced on every Open/start/Reattach
	// alongside conn.
	lost chan struct{}
	// stopping is set by Signal before it runs `stop`: this generation
	// is being retired on purpose, so Wait must wait for the container
	// to actually exit rather than returning on the connection loss
	// that the stop itself causes. Without it, Child.Stop would return
	// while the container still writes to /work, and the caller's
	// RemoveTree could race live container I/O.
	stopping bool

	// run executes one runtime command. Nil means the real runner.
	// Tests inject a fake so the docker-shelling paths are exercisable
	// without a daemon.
	run commandRunner
	// runCtx is the context-aware form of run, used by the long-lived
	// `wait` subprocess whose cancellation is what Wait depends on. Nil
	// falls back to run, then to exec.CommandContext.
	runCtx func(ctx context.Context, name string, args ...string) ([]byte, error)
	// dialTimeout overrides how long Open waits for the agent to bind
	// its socket. Zero means defaultDialTimeout.
	dialTimeout time.Duration
}

func newContainerTransport(cfg ContainerConfig) *containerTransport {
	return &containerTransport{cfg: cfg}
}

// exec runs one runtime command through the seam.
func (c *containerTransport) exec(args ...string) ([]byte, error) {
	if c.run != nil {
		return c.run(c.cfg.Runtime, args...)
	}
	cmd := exec.Command(c.cfg.Runtime, args...)
	cmd.Env = clientEnv()
	return cmd.CombinedOutput()
}

// execCtx runs one runtime command through the seam, killing it when ctx
// ends. The fake runner cannot carry a context, so tests observe the
// cancellation of the context itself instead.
func (c *containerTransport) execCtx(ctx context.Context, args ...string) ([]byte, error) {
	if c.runCtx != nil {
		return c.runCtx(ctx, c.cfg.Runtime, args...)
	}
	if c.run != nil {
		return c.run(c.cfg.Runtime, args...)
	}
	cmd := exec.CommandContext(ctx, c.cfg.Runtime, args...)
	cmd.Env = clientEnv()
	return cmd.CombinedOutput()
}

// dialWait is how long Open waits for a freshly started container.
func (c *containerTransport) dialWait() time.Duration {
	if c.dialTimeout > 0 {
		return c.dialTimeout
	}
	return defaultDialTimeout
}

// reattachWait is how long Reattach waits for an existing container's
// socket. It is shorter than the fresh-start wait because a container we
// are reattaching to has already bound its socket: a slow dial means the
// container is gone, not still starting. An injected dialTimeout wins,
// so tests need not burn real seconds.
func (c *containerTransport) reattachWait() time.Duration {
	if c.dialTimeout > 0 {
		return c.dialTimeout
	}
	return reattachDialTimeout
}

// socketPath is the host-side path of the agent's control socket.
func (c *containerTransport) socketPath() string {
	return filepath.Join(c.cfg.SocketDir, containerSocketName)
}

// viewerSocketPath is the host-side path of the container's viewer socket:
// the same socket directory as the control socket, under the viewer name the
// agent serves (decision 6). Nothing here removes a stale one; start clears
// both sockets before the container runs, and the agent removes its own again
// when it binds.
func (c *containerTransport) viewerSocketPath() string {
	return filepath.Join(c.cfg.SocketDir, containerViewersName)
}

// buildRunArgs assembles the runtime invocation. It deliberately grants
// no host escape: no docker socket mount, no --privileged, no host
// networking. Adding any of them defeats the isolation boundary.
func (c *containerTransport) buildRunArgs() []string {
	args := []string{
		"run", "--rm", "-d",
		"--name", c.cfg.Name,
		"-w", containerWorkDir,
	}
	// The agent is told where to serve viewers through the environment, not a
	// flag: a marshal that predates this plan ignores it and starts as
	// before, where a flag would make it refuse its arguments and every spawn
	// on an older custom image would fail (decision 3). The value is the
	// in-container socket, whose directory the control socket shares, so the
	// host-side path viewerSocketPath names is the same socket. Only this
	// vector carries it; the setup container serves no viewers.
	args = append(args, c.commonRunArgs(map[string]string{
		containerViewersEnv: "unix://" + containerSocketDir + "/" + containerViewersName,
	})...)
	args = append(args,
		c.cfg.Image,
		"acp",
		"--listen", "unix://"+containerSocketDir+"/"+containerSocketName,
	)
	return args
}

// setupContainerPrefix names the one-shot setup container.
const setupContainerPrefix = "marshal-setup-"

// setupContainerName is the one-shot setup container's name for cfg: the
// agent's name under the setup prefix, so a cancelled spawn can remove the
// exact container it started.
func setupContainerName(cfg ContainerConfig) string {
	return setupContainerPrefix + strings.TrimPrefix(cfg.Name, containerNamePrefix)
}

// buildSetupArgs assembles the one-shot container that runs a workspace's
// setup command with the same image, mounts, resources and env as the
// agent. The image's entrypoint is marshal, so the shell is named
// explicitly.
func (c *containerTransport) buildSetupArgs(cmd string) []string {
	args := []string{
		"run", "--rm",
		"--name", setupContainerName(c.cfg),
		"-w", containerWorkDir,
	}
	args = append(args, c.commonRunArgs(nil)...)
	return append(args, "--entrypoint", "sh", c.cfg.Image, "-c", cmd)
}

// commonRunArgs is the part of the run vector the agent and its setup
// step share: mounts, resource caps and environment. extraEnv joins the
// sorted environment for the agent's own vector only, and wins over the
// configured env so a spawn record can never move the viewer socket.
func (c *containerTransport) commonRunArgs(extraEnv map[string]string) []string {
	var args []string
	if c.cfg.LocalMount != "" {
		// A LocalPath agent works on the host checkout itself, so its
		// workspace is a bind mount of the host path rather than a state
		// subpath.
		args = append(args, "-v", c.cfg.LocalMount+":"+containerWorkDir)
	} else {
		args = append(args,
			stateMount(c.cfg.StateDir, containerWorkDir, c.cfg.WorkSubpath, false)...)
	}
	args = append(args,
		stateMount(c.cfg.StateDir, containerSocketDir, c.cfg.SocketSubpath, false)...)
	args = append(args, c.cfg.ExtraMounts...)
	if c.cfg.HomeConfigSubpath != "" {
		// The shared homes: the config home is always read-only for an
		// agent, and the data home is always read-write.
		if c.cfg.HomeConfigDir != "" {
			args = append(args, bindMount(c.cfg.HomeConfigDir, containerConfigDir, true)...)
		} else {
			args = append(args,
				stateMount(c.cfg.StateDir, containerConfigDir, c.cfg.HomeConfigSubpath, true)...)
		}
		args = append(args,
			stateMount(c.cfg.StateDir, containerDataDir, c.cfg.HomeDataSubpath, false)...)
	}
	for _, v := range c.cfg.ExtraVolumes {
		args = append(args, stateMount(c.cfg.StateDir, v.Target, v.Subpath, v.ReadOnly)...)
	}
	if n := c.cfg.Network; n != "" && n != "host" && n != "none" && !strings.HasPrefix(n, "container:") {
		args = append(args, "--network", n)
	}
	if c.cfg.CPUs > 0 {
		args = append(args, "--cpus", strconv.FormatFloat(c.cfg.CPUs, 'f', -1, 64))
	}
	if c.cfg.MemoryMB > 0 {
		args = append(args, "--memory", strconv.Itoa(c.cfg.MemoryMB)+"m")
	}
	// Sorted so the argument vector is deterministic and testable. The
	// home env vars join the map first so they sort with the rest.
	env := make(map[string]string, len(c.cfg.Env)+len(c.cfg.ExtraEnv)+len(extraEnv)+2)
	for k, v := range c.cfg.Env {
		env[k] = v
	}
	for k, v := range c.cfg.ExtraEnv {
		env[k] = v
	}
	if c.cfg.HomeConfigSubpath != "" {
		env["XDG_CONFIG_HOME"] = containerConfigDir
		env["MARSHAL_DATA_DIR"] = containerDataDir
	}
	for k, v := range extraEnv {
		env[k] = v
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "-e", k+"="+env[k])
	}
	return args
}

// Open starts the container and dials its socket, returning half-closers
// over the single duplex connection so that closing the write side does
// not tear down the read side.
func (c *containerTransport) Open() (io.WriteCloser, io.ReadCloser, io.ReadCloser, error) {
	// A container under this name means the agent outlived the control
	// plane. Reconnect to it rather than starting a duplicate.
	if running, err := c.listAgentContainers(); err == nil {
		for _, name := range running {
			if name == c.cfg.Name {
				return c.Reattach()
			}
		}
	}
	return c.start()
}

// start launches a fresh container and dials its socket, returning
// half-closers over the single duplex connection so that closing the
// write side does not tear down the read side.
func (c *containerTransport) start() (io.WriteCloser, io.ReadCloser, io.ReadCloser, error) {
	if err := os.MkdirAll(c.cfg.SocketDir, 0o700); err != nil {
		return nil, nil, nil, fmt.Errorf("bridge: create socket dir: %w", err)
	}
	// A socket left by a previous generation would be dialed instead of
	// the new container's. The viewer socket is cleared beside the control
	// socket's, for the same reason: it is the host side of a socket the
	// agent rebinds (decision 6).
	_ = os.Remove(c.socketPath())
	_ = os.Remove(c.viewerSocketPath())
	// A container left under this name by a previous generation blocks
	// `run --name` even though it is no longer running. Open only ever
	// reattaches to a *running* container (listAgentContainers filters
	// for those), so anything found here in another state is a leftover
	// to clear rather than a container to resume.
	c.clearLeftover()

	out, err := c.exec(c.buildRunArgs()...)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("bridge: start container: %w (%s)", err, out)
	}

	conn, err := c.dialSocket()
	if err != nil {
		_ = c.Kill()
		return nil, nil, nil, err
	}

	c.mu.Lock()
	c.conn = conn
	c.lost = make(chan struct{})
	// This generation has not been retired: the stop that ended the
	// previous one no longer applies, so Wait must treat a later hangup
	// as a generation boundary rather than parking in `wait`.
	c.stopping = false
	lost := c.lost
	c.mu.Unlock()

	return writeHalf{conn}, &readHalf{c: conn, lost: lost}, io.NopCloser(emptyReader{}), nil
}

// dialSocket polls until the container binds its socket or the timeout
// expires. A freshly started container has not yet listened.
func (c *containerTransport) dialSocket() (net.Conn, error) {
	deadline := time.Now().Add(c.dialWait())
	for {
		conn, err := net.Dial("unix", c.socketPath())
		if err == nil {
			return conn, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("bridge: dial agent socket %s: %w", c.socketPath(), err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// Wait blocks until the container exits OR the agent hangs up on the
// control connection. The agent deliberately closes idle connections
// (follow-ups doc item #2: the ACP listen path arms a read deadline),
// so a hangup is a generation boundary even though the container lives
// on: returning here lets Child.supervise reap this generation and
// reattach to the still-running container (Open reattaches by name),
// rather than parking forever in `docker wait` on a container whose
// control connection just closed. The hangup is observed through the
// lost channel, closed by this generation's readHalf on read error or
// EOF — the same reads Child.readLoop is blocked in, so no extra
// consumer races for the conn's bytes.
func (c *containerTransport) Wait() error {
	c.mu.Lock()
	lost := c.lost
	stopping := c.stopping
	c.mu.Unlock()

	// `wait` is a long-lived subprocess: it blocks until the container
	// exits. Cancelling its context on every other return path kills and
	// reaps it, so the idle reconnects this transport makes on a hangup
	// (below) do not leak one `docker wait` per generation.
	waitCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	waitErr := make(chan error, 1)
	go func() {
		_, err := c.execCtx(waitCtx, "wait", c.cfg.Name)
		waitErr <- err
	}()

	// A stopping generation is retired on purpose: the container loss
	// Wait would otherwise observe is caused by Signal's own `stop`, so
	// wait for the container to actually exit. Child.Stop must not
	// return while the container is still writing to /work.
	if lost == nil || stopping {
		return <-waitErr
	}

	select {
	case err := <-waitErr:
		return err
	case <-lost:
		// supervise is already blocked here when Child.Stop begins, so
		// the stopping flag may have been set after this call started:
		// re-read it now. A deliberate stop closes the connection as it
		// takes effect, and returning errLostConn for it would let Stop
		// release the workspace while the container still writes.
		c.mu.Lock()
		stopping = c.stopping
		c.mu.Unlock()
		if stopping {
			return <-waitErr
		}
		// errLostConn lets supervise's caller distinguish an
		// intentional hangup from an unexpected exit in logs.
		cancel()
		return errLostConn
	}
}

// Signal terminates the container. Docker has no general signal verb
// here, so SIGTERM maps to `stop` (which sends SIGTERM then escalates)
// and anything else is ignored. This is Child.Stop's graceful step;
// Kill's `rm -f` is only the backstop. To release the agent without
// ending it, use Detach.
func (c *containerTransport) Signal(sig os.Signal) error {
	// Mark the generation as stopping *before* the connection goes, so a
	// Wait already selecting on <-lost sees the flag and waits for the
	// container to exit instead of reporting a generation boundary.
	c.mu.Lock()
	c.stopping = true
	conn := c.conn
	c.mu.Unlock()

	// Stop first, close second: the stop is what tells the container to
	// wind down, and closing the connection first would let Wait return
	// (on the resulting hangup) while the container still writes to
	// /work.
	_, err := c.exec("stop", c.cfg.Name)
	if conn != nil {
		_ = conn.Close()
	}
	return err
}

// Detach drops the connection and leaves the container running, so the
// agent outlives the bridge and Open can reattach to it by name.
func (c *containerTransport) Detach() error {
	c.mu.Lock()
	conn := c.conn
	c.conn = nil
	c.mu.Unlock()
	if conn != nil {
		return conn.Close()
	}
	return nil
}

// Kill force-removes the container.
func (c *containerTransport) Kill() error {
	_, err := c.exec("rm", "-f", c.cfg.Name)
	return err
}

// errLostConn reports that the agent hung up on the control connection
// while its container kept running (the ACP idle deadline closing an
// idle conn). It is a generation boundary, not a crash: Child.supervise
// reattaches to the still-running container.
var errLostConn = errors.New("bridge: agent hung up on the control connection")

// writeHalf and readHalf expose one duplex conn as the two independent
// closers Child expects. Closing either shuts down only its direction.
type writeHalf struct{ c net.Conn }

func (w writeHalf) Write(p []byte) (int, error) { return w.c.Write(p) }
func (w writeHalf) Close() error {
	if cw, ok := w.c.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return nil
}

// readHalf closes lost once its reads observe the agent hang up, so
// containerTransport.Wait can treat a lost connection as a generation
// boundary without racing this reader for the conn's bytes.
type readHalf struct {
	c net.Conn
	// src, when set, is what frames are read from instead of c: a reattach
	// handshake's buffered reader, whose read-ahead may already hold a frame
	// the agent sent (fast restart, R2 decision 1).
	src  io.Reader
	lost chan struct{}
	once sync.Once
}

func (r *readHalf) Read(p []byte) (int, error) {
	src := r.src
	if src == nil {
		src = r.c
	}
	n, err := src.Read(p)
	if err != nil {
		r.once.Do(func() { close(r.lost) })
	}
	return n, err
}
func (r *readHalf) Close() error {
	if cr, ok := r.c.(interface{ CloseRead() error }); ok {
		return cr.CloseRead()
	}
	return nil
}

// emptyReader is the container transport's stderr: diagnostics go to
// container logs, not a pipe.
type emptyReader struct{}

func (emptyReader) Read([]byte) (int, error) { return 0, io.EOF }

// containerNamePrefix marks containers this bridge owns, so a restart
// can find its own agents without touching anything else on the host.
const containerNamePrefix = "marshal-agent-"

// containerNameFor derives a container name from an agent id. It must be
// deterministic: after a restart the name is the only handle the bridge
// has on a running agent.
func containerNameFor(agentID string) string {
	return containerNamePrefix + agentID
}

// reattachDialTimeout is shorter than dialTimeout: a container we are
// reattaching to has already bound its socket, so a slow dial means it
// is gone rather than still starting.
const reattachDialTimeout = 3 * time.Second

// Reattach connects to an already-running container's socket without
// starting anything. It is the restart path: the agent kept working
// while the control plane was down.
//
// Notifications emitted while detached were dropped by the agent's
// notify sink, so the caller must re-sync session state with
// session/resume after reattaching.
func (c *containerTransport) Reattach() (io.WriteCloser, io.ReadCloser, io.ReadCloser, error) {
	deadline := time.Now().Add(c.reattachWait())
	for {
		conn, err := net.Dial("unix", c.socketPath())
		if err == nil {
			c.mu.Lock()
			c.conn = conn
			c.lost = make(chan struct{})
			// Set beside lost, for the same reason as in start(): the
			// flag describes one generation, and this is a new one.
			c.stopping = false
			lost := c.lost
			c.mu.Unlock()
			return writeHalf{conn}, &readHalf{c: conn, lost: lost}, io.NopCloser(emptyReader{}), nil
		}
		if time.Now().After(deadline) {
			return nil, nil, nil, fmt.Errorf("bridge: reattach to %s: %w", c.cfg.Name, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// clearLeftover force-removes a container sitting under this transport's
// name that is no longer running: exited, created, or dead. Docker refuses
// `run --name` while such a container exists, so a crashed or timed-out
// generation would otherwise make every later start fail with a name
// conflict.
//
// The container's state is read, and anything still live — running,
// paused, restarting — is left alone: a live container is what Open
// reattaches to, and Kill owns the force-remove. Reading the state matters
// on the path where listAgentContainers fails and start() is reached with
// a live container under the name: the start must fail on the name
// conflict, as it did before this cleanup existed, rather than destroy an
// agent's in-flight work.
func (c *containerTransport) clearLeftover() {
	out, err := c.exec("ps", "-a",
		"--filter", "name=^"+c.cfg.Name+"$",
		"--format", "{{.Names}} {{.State}}")
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		// A line without a state cannot be classified, so it is left
		// alone: an unclassified container costs a failed start, and
		// removing a live one costs the agent's work.
		if len(fields) < 2 || fields[0] != c.cfg.Name {
			continue
		}
		switch fields[1] {
		case "exited", "created", "dead", "unknown":
			_, _ = c.exec("rm", "-f", c.cfg.Name)
			return
		}
	}
}

// listAgentContainers returns the names of running containers this
// bridge owns, newest first: agents, and warm-pool containers an agent
// may have taken over.
func (c *containerTransport) listAgentContainers() ([]string, error) {
	// c.exec uses CombinedOutput, so stderr is mixed in. The HasPrefix
	// post-filter below keeps only valid container names, so diagnostic
	// lines from the runtime CLI are harmlessly dropped.
	out, err := c.exec("ps",
		"--filter", "name="+containerNamePrefix,
		"--filter", "name="+poolContainerPrefix,
		"--format", "{{.Names}}")
	if err != nil {
		return nil, fmt.Errorf("bridge: list agent containers: %w", err)
	}
	var names []string
	for _, line := range strings.Split(string(out), "\n") {
		name := strings.TrimSpace(line)
		// Docker's --filter name= does a substring match, not a prefix
		// match, so a foreign container like "foo-marshal-agent-bar" would
		// appear here. Post-filter with HasPrefix to keep only ours.
		if name != "" && (strings.HasPrefix(name, containerNamePrefix) || strings.HasPrefix(name, poolContainerPrefix)) {
			names = append(names, name)
		}
	}
	return names, nil
}

// agentIDFromContainer was removed: reattach is persisted-record-based
// (ReattachAll reads workspace records, not a container scan), so the
// inverse of containerNameFor had no production caller. See
// docs/containerized-agent-runtime-followups.md item #6.
