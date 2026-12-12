package bridge

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestContainerRunArgsCarryIsolationSettings(t *testing.T) {
	const stateDir = "/srv/state"
	tr := newContainerTransport(ContainerConfig{
		Runtime:       "/usr/bin/docker",
		RuntimeName:   "docker",
		Image:         "marshal/agent:latest",
		Name:          "marshal-agent-7f3a",
		WorkspaceDir:  "/srv/work/7f3a",
		SocketDir:     "/srv/sock/7f3a",
		StateDir:      stateDir,
		WorkSubpath:   "work/7f3a",
		SocketSubpath: "sockets/7f3a",
		CPUs:          2,
		MemoryMB:      4096,
	})
	args := tr.buildRunArgs()
	joined := strings.Join(args, " ")

	for _, want := range []string{
		"--name marshal-agent-7f3a",
		"--cpus 2",
		"--memory 4096m",
		"source=" + stateDir + "/work/7f3a",
		"source=" + stateDir + "/sockets/7f3a",
		"marshal/agent:latest",
		"--listen unix:///run/marshal/agent.sock",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("run args missing %q\ngot: %s", want, joined)
		}
	}
}

// TestTheAgentsRunVectorNamesTheViewerSocket: the agent learns where to serve
// viewers from its environment, at the viewer socket inside the container's
// socket directory, ahead of the image (decision 3).
func TestTheAgentsRunVectorNamesTheViewerSocket(t *testing.T) {
	tr := newContainerTransport(ContainerConfig{
		Runtime: "/usr/bin/docker", RuntimeName: "docker", Image: "img", Name: "n",
		SocketDir: "/srv/sock/n",
		StateDir:  t.TempDir(), WorkSubpath: "work/n", SocketSubpath: "sockets/n",
		// A spawn record may set either env map: neither may move the viewer
		// socket, so the run vector's own assignment is written last and wins.
		Env:      map[string]string{containerViewersEnv: "unix:///marshal/data/env.sock"},
		ExtraEnv: map[string]string{containerViewersEnv: "unix:///marshal/data/extra.sock"},
	})
	args := tr.buildRunArgs()

	value := "unix://" + containerSocketDir + "/" + containerViewersName
	want := containerViewersEnv + "=" + value
	// Neither configured env map moved the socket: the only assignment naming
	// the variable is the vector's own.
	for _, a := range args {
		if strings.HasPrefix(a, containerViewersEnv+"=") && a != want {
			t.Fatalf("run args carry %q, want only %q", a, want)
		}
	}
	at, image := -1, -1
	for i, a := range args {
		if a == want {
			at = i
		}
		if a == "img" {
			image = i
		}
	}
	if at < 0 {
		t.Fatalf("run args carry no %q\ngot: %q", want, args)
	}
	if at == 0 || args[at-1] != "-e" {
		t.Fatalf("%q is not an environment assignment in %q", want, args)
	}
	if image < 0 || at > image {
		t.Fatalf("%q is not ahead of the image in %q", want, args)
	}
	// The address is the viewer socket in the container's socket directory,
	// the same directory the control socket is served from.
	if got := strings.TrimPrefix(value, "unix://"); !strings.HasPrefix(got, containerSocketDir+"/") {
		t.Fatalf("%q is not inside %s", value, containerSocketDir)
	}
	if !strings.HasSuffix(value, "/"+containerViewersName) {
		t.Fatalf("%q does not name %s", value, containerViewersName)
	}
}

// TestTheSetupVectorHasNoViewerSocket: the one-shot setup container serves no
// viewers, so its vector names neither the variable nor the socket.
func TestTheSetupVectorHasNoViewerSocket(t *testing.T) {
	tr := newContainerTransport(ContainerConfig{
		Runtime: "/usr/bin/docker", RuntimeName: "docker", Image: "img", Name: "marshal-agent-n",
		SocketDir: "/srv/sock/n",
		StateDir:  t.TempDir(), WorkSubpath: "work/n", SocketSubpath: "sockets/n",
	})
	joined := strings.Join(tr.buildSetupArgs("make test"), " ")
	if strings.Contains(joined, containerViewersEnv) {
		t.Fatalf("the setup vector names %s: %s", containerViewersEnv, joined)
	}
	if strings.Contains(joined, containerViewersName) {
		t.Fatalf("the setup vector names %s: %s", containerViewersName, joined)
	}
}

// TestStartClearsAStaleViewerSocket: a file left at either socket by a previous
// generation is gone before the container runs (decision 6).
func TestStartClearsAStaleViewerSocket(t *testing.T) {
	tr := newContainerTransport(ContainerConfig{
		Runtime: "/usr/bin/docker", Image: "img", Name: "marshal-agent-stale",
		WorkspaceDir: "/w", SocketDir: t.TempDir(),
		// Every state mount binds under the state dir, so a config without
		// one is invalid (stateMount refuses the empty case).
		StateDir: t.TempDir(),
	})
	tr.dialTimeout = 50 * time.Millisecond // no socket will ever appear
	sockets := []string{tr.socketPath(), tr.viewerSocketPath()}
	for _, f := range sockets {
		if err := os.WriteFile(f, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	var ran bool
	tr.run = func(name string, args ...string) ([]byte, error) {
		if len(args) > 0 && args[0] == "run" {
			ran = true
		}
		for _, f := range sockets {
			if _, err := os.Stat(f); err == nil {
				t.Errorf("%s was still there when the container ran", f)
			}
		}
		return nil, nil
	}

	if _, _, _, err := tr.start(); err == nil {
		t.Fatal("start succeeded with no agent listening, want error")
	}
	if !ran {
		t.Fatal("start never ran the container")
	}
	for _, f := range sockets {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Fatalf("the stale socket %s survived the start: %v", f, err)
		}
	}
}

func TestBuildRunArgsUsesBindMountForLocalPath(t *testing.T) {
	stateDir := t.TempDir()
	tr := newContainerTransport(ContainerConfig{
		Runtime: "/usr/bin/docker", RuntimeName: "docker", Image: "img", Name: "n",
		StateDir: stateDir, WorkSubpath: "work/n", SocketSubpath: "sockets/n",
		LocalMount: "/host/path/to/project",
	})
	joined := strings.Join(tr.buildRunArgs(), " ")
	if !strings.Contains(joined, "-v /host/path/to/project:/work") {
		t.Fatalf("local mount should use a bind mount; got: %s", joined)
	}
	if strings.Contains(joined, "source="+filepath.Join(stateDir, "work")) {
		t.Fatalf("local mount should not use a state subpath for /work; got: %s", joined)
	}
	// The socket mount is still a state subpath even for local-path agents.
	if !strings.Contains(joined, "source="+filepath.Join(stateDir, "sockets/n")) {
		t.Errorf("socket state subpath missing for local-path agent; got: %s", joined)
	}
}

func TestContainerRunArgsRefuseHostEscapes(t *testing.T) {
	tr := newContainerTransport(ContainerConfig{
		Runtime: "/usr/bin/docker", RuntimeName: "docker", Image: "img", Name: "n",
		WorkspaceDir: "/w", SocketDir: "/s",
		StateDir: t.TempDir(), WorkSubpath: "work/n", SocketSubpath: "sockets/n",
	})
	joined := strings.Join(tr.buildRunArgs(), " ")

	for _, forbidden := range []string{
		"--privileged",
		"--network host",
		"docker.sock",
	} {
		if strings.Contains(joined, forbidden) {
			t.Errorf("run args must never contain %q\ngot: %s", forbidden, joined)
		}
	}
}

func TestContainerEnvIsExplicitNotInherited(t *testing.T) {
	t.Setenv("MARSHAL_SECRET_TOKEN", "leaked")
	tr := newContainerTransport(ContainerConfig{
		Runtime: "/usr/bin/docker", RuntimeName: "docker", Image: "img", Name: "n",
		WorkspaceDir: "/w", SocketDir: "/s",
		StateDir: t.TempDir(), WorkSubpath: "work/n", SocketSubpath: "sockets/n",
		Env: map[string]string{"MARSHAL_ROLE": "agent"},
	})
	joined := strings.Join(tr.buildRunArgs(), " ")

	if strings.Contains(joined, "MARSHAL_SECRET_TOKEN") {
		t.Errorf("host environment leaked into container args: %s", joined)
	}
	if !strings.Contains(joined, "MARSHAL_ROLE=agent") {
		t.Errorf("explicit env missing from container args: %s", joined)
	}
}

func TestContainerNameForIsStableAndPrefixed(t *testing.T) {
	got := containerNameFor("7f3a")
	if got != "marshal-agent-7f3a" {
		t.Fatalf("containerNameFor(7f3a) = %q, want marshal-agent-7f3a", got)
	}
	if containerNameFor("7f3a") != got {
		t.Fatal("containerNameFor is not deterministic")
	}
}

func TestReattachFailsWhenSocketAbsent(t *testing.T) {
	dir := t.TempDir()
	tr := newContainerTransport(ContainerConfig{
		Runtime: "/usr/bin/docker", Image: "img",
		Name:      containerNameFor("missing"),
		SocketDir: dir,
	})
	tr.dialTimeout = 50 * time.Millisecond
	// No container is running, so no socket exists on the volume.
	if _, _, _, err := tr.Reattach(); err == nil {
		t.Fatal("Reattach to an absent socket succeeded, want error")
	}
}

func TestReattachHonoursInjectedTimeout(t *testing.T) {
	tr := newContainerTransport(ContainerConfig{
		Runtime: "/usr/bin/docker", Image: "img",
		Name:      containerNameFor("missing"),
		SocketDir: t.TempDir(),
	})
	tr.dialTimeout = 50 * time.Millisecond

	start := time.Now()
	if _, _, _, err := tr.Reattach(); err == nil {
		t.Fatal("Reattach to an absent socket succeeded, want error")
	}
	// Without the seam this waits the full reattachDialTimeout (3s).
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Reattach took %v; it ignored the injected dialTimeout", elapsed)
	}
}

// agentIDFromContainer and its round-trip test were removed with the
// function: reattach is persisted-record-based, so the inverse of
// containerNameFor had no production caller (followups doc item #6).
// containerNameFor itself is covered by the transport tests that rely
// on generated names being prefixed with containerNamePrefix.

func TestContainerUsesInjectedRunner(t *testing.T) {
	var calls [][]string
	tr := newContainerTransport(ContainerConfig{
		Runtime: "/usr/bin/docker", Image: "img", Name: "marshal-agent-x",
		WorkspaceDir: "/w", SocketDir: t.TempDir(),
	})
	tr.run = func(name string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string{name}, args...))
		return nil, nil
	}

	if err := tr.Kill(); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	if len(calls) != 1 {
		t.Fatalf("got %d calls, want 1", len(calls))
	}
	got := strings.Join(calls[0], " ")
	if !strings.Contains(got, "rm -f marshal-agent-x") {
		t.Fatalf("Kill ran %q, want a force-remove of the container", got)
	}
}

func TestContainerReattachPreferredOverStart(t *testing.T) {
	// Use a short socket dir: unix socket paths are length-limited on
	// macOS (~104 bytes), and t.TempDir() paths are too long.
	dir, err := os.MkdirTemp("", "sock")
	if err != nil {
		t.Fatalf("mkdirtemp: %v", err)
	}
	defer os.RemoveAll(dir)
	// A listening socket stands in for a container that is already up.
	ln, err := net.Listen("unix", filepath.Join(dir, containerSocketName))
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()

	tr := newContainerTransport(ContainerConfig{
		Runtime: "/usr/bin/docker", Image: "img", Name: "marshal-agent-live",
		WorkspaceDir: "/w", SocketDir: dir,
	})
	var ran [][]string
	tr.run = func(name string, args ...string) ([]byte, error) {
		ran = append(ran, args)
		if len(args) > 0 && args[0] == "ps" {
			return []byte("marshal-agent-live\n"), nil
		}
		return nil, nil
	}

	stdin, stdout, _, err := tr.Open()
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = stdin.Close(); _ = stdout.Close() }()

	for _, args := range ran {
		if len(args) > 0 && args[0] == "run" {
			t.Fatal("Open started a new container when a live one existed; it must reattach")
		}
	}
}

func TestContainerKillsPartialStartOnDialFailure(t *testing.T) {
	tr := newContainerTransport(ContainerConfig{
		Runtime: "/usr/bin/docker", Image: "img", Name: "marshal-agent-dead",
		WorkspaceDir: "/w", SocketDir: t.TempDir(),
		// A run vector needs a state dir to bind under; stateMount refuses
		// an empty one rather than emitting a relative source.
		StateDir: t.TempDir(),
	})
	tr.dialTimeout = 50 * time.Millisecond // no socket will ever appear
	var killed bool
	tr.run = func(name string, args ...string) ([]byte, error) {
		if len(args) > 1 && args[0] == "rm" {
			killed = true
		}
		return nil, nil
	}

	if _, _, _, err := tr.Open(); err == nil {
		t.Fatal("Open succeeded with no agent listening, want error")
	}
	if !killed {
		t.Fatal("a container that never bound its socket was left running")
	}
}

// A start must never force-remove a live container that happens to sit
// under the agent's name. The only reason it can be reached with one is
// that listing the running containers failed: the name conflict that
// follows fails the start, and the agent keeps its in-flight work.
func TestContainerStartKeepsLiveLeftoverWhenListingFails(t *testing.T) {
	tr := newContainerTransport(ContainerConfig{
		Runtime: "/usr/bin/docker", RuntimeName: "docker", Image: "img", Name: "marshal-agent-live",
		WorkspaceDir: "/w", SocketDir: t.TempDir(), StateDir: t.TempDir(),
	})
	var ran, removed bool
	tr.run = func(name string, args ...string) ([]byte, error) {
		if len(args) == 0 {
			return nil, nil
		}
		switch args[0] {
		case "ps":
			// The running-container listing fails; the follow-up query
			// for this name answers.
			if len(args) == 1 || args[1] != "-a" {
				return nil, errors.New("runtime busy")
			}
			return []byte("marshal-agent-live running\n"), nil
		case "rm":
			removed = true
		case "run":
			ran = true
			return []byte("name is already in use"), errors.New("exit status 125")
		}
		return nil, nil
	}

	if _, _, _, err := tr.Open(); err == nil {
		t.Fatal("Open started a container over a live one, want the name conflict")
	}
	if removed {
		t.Fatal("a live container was force-removed; the start must fail on the conflict instead")
	}
	if !ran {
		t.Fatal("start never reached `run`, so the conflict path was not exercised")
	}
}

func TestContainerClearLeftoverRemovesExitedContainer(t *testing.T) {
	for _, state := range []string{"exited", "created", "dead"} {
		t.Run(state, func(t *testing.T) {
			var removed bool
			tr := newContainerTransport(ContainerConfig{Runtime: "docker", Name: "marshal-agent-a1"})
			tr.run = func(name string, args ...string) ([]byte, error) {
				if len(args) > 0 && args[0] == "ps" {
					return []byte("marshal-agent-a1 " + state + "\n"), nil
				}
				if len(args) > 1 && args[0] == "rm" && args[1] == "-f" && args[2] == "marshal-agent-a1" {
					removed = true
				}
				return nil, nil
			}
			tr.clearLeftover()
			if !removed {
				t.Fatalf("a %s container under the agent's name was not cleared; every later start would fail on the conflict", state)
			}
		})
	}
}

func TestContainerDetachExecsNothing(t *testing.T) {
	var calls [][]string
	c := newContainerTransport(ContainerConfig{Runtime: "docker", Name: "agent-a1"})
	c.run = func(bin string, args ...string) ([]byte, error) {
		calls = append(calls, args)
		return nil, nil
	}

	if err := c.Detach(); err != nil {
		t.Fatalf("Detach: %v", err)
	}
	// A stop or rm here is exactly the R.1 regression: it is what kills
	// the agent when the bridge shuts down.
	if len(calls) != 0 {
		t.Fatalf("Detach ran runtime commands %v, want none", calls)
	}
}

func TestContainerSignalStillStopsTheContainer(t *testing.T) {
	var calls [][]string
	c := newContainerTransport(ContainerConfig{Runtime: "docker", Name: "agent-a1"})
	c.run = func(bin string, args ...string) ([]byte, error) {
		calls = append(calls, args)
		return nil, nil
	}

	if err := c.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("Signal: %v", err)
	}
	// Signal is Child.Stop's graceful termination step. Without the
	// stop, every retirement degrades to a force-remove after stopGrace.
	if len(calls) != 1 || calls[0][0] != "stop" || calls[0][1] != "agent-a1" {
		t.Fatalf("Signal ran %v, want one [stop agent-a1]", calls)
	}
}

func TestBuildRunArgsMountsSharedHomes(t *testing.T) {
	for _, tc := range []struct {
		name string
	}{
		{"agent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stateDir := t.TempDir()
			tr := newContainerTransport(ContainerConfig{
				Runtime: "/usr/bin/docker", RuntimeName: "docker", Image: "img", Name: "n",
				StateDir: stateDir, WorkSubpath: "work/n", SocketSubpath: "sockets/n",
				HomeConfigSubpath: "home/config", HomeDataSubpath: "home/data",
				Env: map[string]string{"A": "1"},
			})
			args := tr.buildRunArgs()
			joined := strings.Join(args, " ")
			configMount := "source=" + filepath.Join(stateDir, "home/config") + ",target=/marshal/config,readonly"
			if !strings.Contains(joined, configMount) {
				t.Errorf("config mount must be a read-only bind of the state dir:\n%s", joined)
			}
			dataMount := "source=" + filepath.Join(stateDir, "home/data") + ",target=/marshal/data"
			if !strings.Contains(joined, dataMount) ||
				strings.Contains(joined, dataMount+",readonly") {
				t.Errorf("data mount must be a read-write bind of the state dir:\n%s", joined)
			}
			for _, want := range []string{"XDG_CONFIG_HOME=/marshal/config", "MARSHAL_DATA_DIR=/marshal/data", "A=1"} {
				if !strings.Contains(joined, "-e "+want) {
					t.Errorf("missing env %q:\n%s", want, joined)
				}
			}
			// The env vars must stay in sorted order with the rest.
			var envs []string
			for i, a := range args {
				if a == "-e" {
					envs = append(envs, args[i+1])
				}
			}
			if !sort.StringsAreSorted(envs) {
				t.Errorf("env args not sorted: %v", envs)
			}
		})
	}
}

func TestBuildRunArgsWithoutHomesOmitsThem(t *testing.T) {
	tr := newContainerTransport(ContainerConfig{
		Runtime: "/usr/bin/docker", RuntimeName: "docker", Image: "img", Name: "n",
		StateDir: t.TempDir(), WorkSubpath: "work/n", SocketSubpath: "sockets/n",
	})
	joined := strings.Join(tr.buildRunArgs(), " ")
	if strings.Contains(joined, "/marshal/config") || strings.Contains(joined, "XDG_CONFIG_HOME") {
		t.Errorf("homes leaked into a config that did not ask for them:\n%s", joined)
	}
}

func TestContainerExtraMountsAndEnv(t *testing.T) {
	tr := newContainerTransport(ContainerConfig{
		Runtime: "/usr/bin/docker", RuntimeName: "docker", Image: "img", Name: "marshal-agent-n",
		WorkspaceDir: "/w", SocketDir: "/s",
		StateDir:    t.TempDir(),
		WorkSubpath: "work/n", SocketSubpath: "sockets/n",
		Env:         map[string]string{"A": "base", "B": "base"},
		ExtraEnv:    map[string]string{"B": "extra", "C": "extra"},
		ExtraMounts: []string{"--mount", "type=volume,source=cache,target=/cache"},
	})
	args := strings.Join(tr.buildRunArgs(), " ")
	for _, want := range []string{"--mount type=volume,source=cache,target=/cache", "-e A=base", "-e B=extra", "-e C=extra"} {
		if !strings.Contains(args, want) {
			t.Errorf("args lack %q:\n%s", want, args)
		}
	}
	if strings.Contains(args, "-e B=base") {
		t.Errorf("an ExtraEnv key did not override Env:\n%s", args)
	}
	for _, forbidden := range []string{"--privileged", "--network host", "docker.sock"} {
		if strings.Contains(args, forbidden) {
			t.Errorf("run args contain %q:\n%s", forbidden, args)
		}
	}
	setup := tr.buildSetupArgs("make deps")
	joined := strings.Join(setup, " ")
	if setup[0] != "run" || strings.Contains(joined, " -d ") || strings.Contains(joined, "acp --listen") ||
		!strings.Contains(joined, "--name marshal-setup-n") || !strings.HasSuffix(joined, "--entrypoint sh img -c make deps") ||
		!strings.Contains(joined, "type=volume,source=cache,target=/cache") {
		t.Errorf("setup args = %q", joined)
	}
}

func TestAHostStateContainerBindsEveryStateMount(t *testing.T) {
	const stateDir = "/host/state"
	tr := newContainerTransport(ContainerConfig{
		Runtime: "/usr/bin/docker", RuntimeName: "docker", Image: "img", Name: "n",
		StateDir:    stateDir,
		WorkSubpath: "work/a1", SocketSubpath: "sockets/a1",
		HomeConfigSubpath: "home/config", HomeDataSubpath: "home/data",
		ExtraVolumes: []VolumeSubpath{{Subpath: "cache/lib", Target: "/cache", ReadOnly: true}},
	})
	joined := strings.Join(tr.buildRunArgs(), " ")

	if strings.Contains(joined, "type=volume") {
		t.Fatalf("a state volume mount survived a host state dir:\n%s", joined)
	}
	for _, sub := range []string{"work/a1", "sockets/a1", "home/config", "home/data", "cache/lib"} {
		want := "source=" + filepath.Join(stateDir, sub)
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in:\n%s", want, joined)
		}
	}
}

func TestContainerSignalWaitsForStopBeforeWaitReturns(t *testing.T) {
	stopGate := make(chan struct{})
	stopCalled := make(chan struct{})
	waitDone := make(chan struct{})
	var once sync.Once
	tr := newContainerTransport(ContainerConfig{Runtime: "docker", Name: "agent-a1"})
	tr.run = func(bin string, args ...string) ([]byte, error) {
		if len(args) == 0 {
			return nil, nil
		}
		switch args[0] {
		case "stop":
			once.Do(func() { close(stopCalled) })
			<-stopGate
		case "wait":
			<-stopGate
			close(waitDone)
		}
		return nil, nil
	}
	// A live generation: Wait is already blocked on this when Stop begins,
	// exactly as supervise calls it.
	tr.lost = make(chan struct{})

	waited := make(chan error, 1)
	go func() { waited <- tr.Wait() }()

	signalled := make(chan error, 1)
	go func() { signalled <- tr.Signal(syscall.SIGTERM) }()
	<-stopCalled

	// The stop drops the control connection as it takes effect. That must
	// not read as a generation boundary: the container is still winding
	// down, and returning now would let the caller's RemoveTree race it.
	close(tr.lost)
	select {
	case err := <-waited:
		t.Fatalf("Wait returned %v while the container was still stopping", err)
	case <-time.After(100 * time.Millisecond):
	}

	close(stopGate)
	if err := <-signalled; err != nil {
		t.Fatalf("Signal: %v", err)
	}
	if err := <-waited; errors.Is(err, errLostConn) {
		t.Fatal("Wait reported a lost connection for a deliberate stop")
	}
	select {
	case <-waitDone:
	case <-time.After(time.Second):
		t.Fatal("Wait returned before `wait` observed the container exit")
	}
}

func TestContainerWaitCancelsWaitCmdOnLostConn(t *testing.T) {
	armed := make(chan struct{})
	cancelled := make(chan struct{})
	var once sync.Once
	tr := newContainerTransport(ContainerConfig{Runtime: "docker", Name: "agent-a1"})
	tr.lost = make(chan struct{})
	tr.runCtx = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if len(args) == 0 || args[0] != "wait" {
			return nil, nil
		}
		once.Do(func() { close(armed) })
		<-ctx.Done()
		close(cancelled)
		return nil, ctx.Err()
	}

	waited := make(chan error, 1)
	go func() { waited <- tr.Wait() }()
	<-armed
	close(tr.lost)

	if err := <-waited; !errors.Is(err, errLostConn) {
		t.Fatalf("Wait = %v, want errLostConn", err)
	}
	// The wait subprocess must be reaped, not left blocked forever: the
	// idle reconnect that follows must not leak one `docker wait` per
	// generation.
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("`wait` was not cancelled when the connection was lost")
	}
}

func TestTheConfigHomeBindsTheUsersDirectoryReadOnly(t *testing.T) {
	const stateDir = "/host/state"
	const configHome = "/Users/you/.config/marshal"
	tr := newContainerTransport(ContainerConfig{
		Runtime: "/usr/bin/docker", RuntimeName: "docker", Image: "img", Name: "n",
		StateDir:    stateDir,
		WorkSubpath: "work/a1", SocketSubpath: "sockets/a1",
		HomeConfigSubpath: "home/config", HomeDataSubpath: "home/data",
		HomeConfigDir: configHome,
	})
	joined := strings.Join(tr.buildRunArgs(), " ")

	if !strings.Contains(joined, "type=bind,source="+configHome+",target="+containerConfigDir+",readonly") {
		t.Fatalf("the config home is not a readonly bind of the user's directory:\n%s", joined)
	}
	if !strings.Contains(joined, "source="+filepath.Join(stateDir, "home/data")) {
		t.Fatalf("the data home left the state dir:\n%s", joined)
	}
}
