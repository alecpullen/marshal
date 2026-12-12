package bridge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// egressMonitorInterval is how often the sidecar's liveness is checked.
var egressMonitorInterval = 15 * time.Second

// egressWiring is what an agent needs to reach the proxy.
type egressWiring struct {
	Env     map[string]string
	Network string
	// Volumes are read-only state-volume subpaths (container mode).
	Volumes []VolumeSubpath
}

// VolumeSubpath mounts a subpath of the state volume at Target.
type VolumeSubpath struct {
	Subpath  string
	Target   string
	ReadOnly bool
}

// egressRuntimeName is the container runtime's name, or false when there
// is none.
func (f *Fleet) egressRuntimeName() (string, bool) {
	if f.egressRuntime != nil {
		return f.egressRuntime()
	}
	if f.runner != nil {
		return "docker", true // tests: the fake runner intercepts everything
	}
	_, name, ok := f.containerRuntime()
	return name, ok
}

// StartEgress brings up the egress proxy: a sidecar container on an
// internal network. Without a usable container runtime it fails and
// egress stays off, so agents spawn as they did before rather than not
// at all.
// egressSecretRefresh is how often injected secret values are re-read.
var egressSecretRefresh = time.Minute

func (f *Fleet) StartEgress(ctx context.Context) (err error) {
	f.egressMu.Lock()
	if f.egress != nil {
		// Read under the mutex: a concurrent Start has already published a
		// proxy, and returning here must not race with that write.
		f.egressMu.Unlock()
		return nil
	}
	f.egressWanted = true
	f.egressMu.Unlock()
	defer func() {
		f.egressMu.Lock()
		if err != nil {
			f.egressErr = err
		} else {
			f.egressErr = nil
		}
		f.egressMu.Unlock()
	}()
	if _, ok := f.egressRuntimeName(); !ok {
		return fmt.Errorf("egress: the proxy runs as a sidecar container: %w", f.needsRuntime())
	}
	h := newEgressHost(f)
	if err := h.loadTokenKey(); err != nil {
		return fmt.Errorf("egress: %w", err)
	}
	rtName, _ := f.egressRuntimeName()
	h.proxyAddr = fmt.Sprintf("%s:%d", egressContainer, egressPort)
	if err := h.listenControl(); err != nil {
		return err
	}
	if err := f.ensureSidecar(ctx, h, rtName); err != nil {
		h.close()
		return fmt.Errorf("egress sidecar: %w", err)
	}
	interval := egressMonitorInterval
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		f.monitorSidecar(h, rtName, interval)
	}()
	f.egress = h
	h.loadCAGens(ctx)
	h.wg.Add(1)
	go h.refreshLoop(egressSecretRefresh)
	slog.Default().Info("webbridge: egress proxy started", "addr", h.proxyAddr)
	return nil
}

// egressDown returns why egress was requested but is not running, or nil
// when it is running or was never requested.
func (f *Fleet) egressDown() error {
	f.egressMu.Lock()
	defer f.egressMu.Unlock()
	if f.egress != nil || !f.egressWanted {
		return nil
	}
	if f.egressErr != nil {
		return f.egressErr
	}
	return errors.New("egress proxy is not running")
}

func (f *Fleet) stopEgress() {
	if f.egress != nil {
		f.egress.close()
	}
}

// ensureSidecar creates the network and image if missing and makes sure
// the sidecar container is running, reusing a healthy one.
func (f *Fleet) ensureSidecar(ctx context.Context, h *egressHost, rt string) error {
	if _, err := f.runRuntime(rt, "network", "inspect", egressNetwork); err != nil {
		if out, err := f.runRuntime(rt, "network", "create", "--internal", egressNetwork); err != nil {
			return fmt.Errorf("create network %s: %w (%s)", egressNetwork, err, out)
		}
	}
	tag := egressImageTag(f.buildVersion)
	if _, err := f.runRuntime(rt, "image", "inspect", tag); err != nil {
		if err := f.buildEgressImage(h, rt, tag); err != nil {
			return err
		}
	}
	out, err := f.runRuntime(rt, "inspect", "--format", "{{.State.Running}} {{.Config.Image}}", egressContainer)
	if err == nil {
		fields := strings.Fields(string(out))
		if len(fields) == 2 && fields[0] == "true" && strings.HasSuffix(fields[1], tag) {
			// Reattach, but only to a sidecar that publishes the preview
			// listener; an older one without it is replaced.
			if f.readPreviewPort(h, rt) {
				return nil
			}
		}
		_, _ = f.runRuntime(rt, "rm", "-f", egressContainer)
	}
	if out, err := f.runRuntime(rt, egressSidecarArgs(f.stateDir, tag)...); err != nil {
		return fmt.Errorf("start %s: %w (%s)", egressContainer, err, out)
	}
	// The sidecar needs a route out: attach it to the default network too.
	outside := "bridge"
	if rt == "podman" {
		outside = "podman"
	}
	if out, err := f.runRuntime(rt, "network", "connect", outside, egressContainer); err != nil {
		// The sidecar was started but cannot reach outside, so it can
		// serve nothing. Remove it rather than leave a `marshal-egress`
		// container behind under a name every later setup will refuse to
		// reuse, which would also make the next start fail with a name
		// conflict.
		_, _ = f.runRuntime(rt, "rm", "-f", egressContainer)
		return fmt.Errorf("connect %s to %s: %w (%s)", egressContainer, outside, err, out)
	}
	if !f.readPreviewPort(h, rt) {
		slog.Default().Warn("webbridge: egress sidecar has no published preview port; previews of container agents are unavailable")
	}
	return nil
}

// readPreviewPort asks the runtime which host port the sidecar's preview
// listener is published on and stores it. It reports whether one was found.
func (f *Fleet) readPreviewPort(h *egressHost, rt string) bool {
	out, err := f.runRuntime(rt, "port", egressContainer, fmt.Sprintf("%d", egressPreviewPort))
	if err != nil {
		return false
	}
	port := parsePublishedPort(string(out))
	if port == 0 {
		return false
	}
	h.previewPort.Store(int32(port))
	return true
}

// parsePublishedPort reads the host port from `port` output such as
// "127.0.0.1:49153" or "0.0.0.0:49153\n[::]:49153".
func parsePublishedPort(out string) int {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if i := strings.LastIndex(line, ":"); i >= 0 {
			if n, err := strconv.Atoi(strings.TrimSpace(line[i+1:])); err == nil && n > 0 && n < 65536 {
				return n
			}
		}
	}
	return 0
}

func egressImageTag(version string) string {
	v := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, version)
	if v == "" {
		v = "dev"
	}
	return "marshal-egress:" + v
}

// egressSidecarArgs is the `run` invocation for the sidecar. It joins the
// internal network only; ensureSidecar attaches the outside network
// afterwards.
func egressSidecarArgs(stateDir, image string) []string {
	args := []string{"run", "-d", "--rm", "--name", egressContainer, "--network", egressNetwork,
		// The preview listener is published on loopback only; the bridge
		// reads the chosen host port with `port`.
		"-p", fmt.Sprintf("127.0.0.1::%d", egressPreviewPort)}
	args = append(args, stateMount(stateDir, egressMountDir, egressSubpath, false)...)
	return append(args, image, "egress",
		"--listen", fmt.Sprintf(":%d", egressPort),
		"--preview-listen", fmt.Sprintf(":%d", egressPreviewPort),
		"--control", "unix://"+egressMountDir+"/control.sock")
}

const egressDockerfile = `FROM debian:stable-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates && rm -rf /var/lib/apt/lists/*
COPY webbridge /usr/local/bin/webbridge
ENTRYPOINT ["/usr/local/bin/webbridge"]
`

// buildEgressImage builds the sidecar image from a temp context holding
// this very binary, so the sidecar always matches the bridge.
func (f *Fleet) buildEgressImage(h *egressHost, rt, tag string) error {
	exe, err := h.executable()
	if err != nil {
		return fmt.Errorf("locate webbridge binary: %w", err)
	}
	dir, err := os.MkdirTemp("", "marshal-egress-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := copyExecutable(exe, filepath.Join(dir, "webbridge")); err != nil {
		return fmt.Errorf("stage webbridge binary: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(egressDockerfile), 0o644); err != nil {
		return err
	}
	if out, err := f.runRuntime(rt, "build", "-t", tag, dir); err != nil {
		return fmt.Errorf("build %s: %w (%s)", tag, err, out)
	}
	return nil
}

func copyExecutable(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// monitorSidecar restarts the sidecar if it exits.
func (f *Fleet) monitorSidecar(h *egressHost, rt string, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-h.stop:
			return
		case <-t.C:
			out, err := f.runRuntime(rt, "inspect", "--format", "{{.State.Running}}", egressContainer)
			if err == nil && strings.TrimSpace(string(out)) == "true" {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			if err := f.ensureSidecar(ctx, h, rt); err != nil {
				slog.Default().Warn("webbridge: egress sidecar restart failed", "err", err)
			}
			cancel()
		}
	}
}

// egressPrepare registers the agent with the proxy and returns how to
// wire it. ok is false when egress is off. An error means the agent must
// not start: a workspace asked for credential injection that cannot work.
func (f *Fleet) egressPrepare(ctx context.Context, a Agent) (egressWiring, bool, error) {
	h := f.egress
	if h == nil {
		// The proxy is not running. A workspace that restricts the network
		// or injects credentials must not get an unrestricted agent instead,
		// so refuse; open workspaces keep working as they did before the
		// proxy existed. This is checked whichever way the bridge was
		// started: --egress=off is not a licence to run a workspace outside
		// the policy that workspace declares.
		if f.workspaceEgress != nil {
			_, spec, werr := f.workspaceEgress(ctx, a)
			if werr != nil {
				return egressWiring{}, false, werr
			}
			if spec.Mode == EgressModeAllowlist || spec.Mode == EgressModeOff || len(spec.Inject) > 0 {
				err := f.egressDown()
				if err == nil {
					err = errors.New("egress proxy is not running")
				}
				return egressWiring{}, false, fmt.Errorf("agent %s needs the egress proxy (network policy %q, %d injected hosts) but it is not running; start the bridge with --egress: %w", a.ID, spec.Mode, len(spec.Inject), err)
			}
		}
		return egressWiring{}, false, nil
	}
	ws, spec := "", EgressSpec{}
	if f.workspaceEgress != nil {
		var err error
		if ws, spec, err = f.workspaceEgress(ctx, a); err != nil {
			return egressWiring{}, false, err
		}
	}
	// An agent that adopted a warm-pool container keeps the credentials
	// and CA generation baked into it: serve its policy under the
	// container's pseudo ID too, and keep the generation it started with.
	pseudo := poolPseudoID(a.ContainerName)
	pin := h.pinnedCA(a.ID, pseudo)
	w, err := f.egressWire(ctx, a, ws, spec, pin, a.ID)
	if err != nil {
		return egressWiring{}, false, err
	}
	if pseudo != "" {
		h.alias(pseudo, a.ID)
	}
	return w, true, nil
}

// egressSetupWiring prepares the proxy for a workspace's one-shot [setup].run
// container, so the setup command reaches the network under the same policy as
// the agent it is preparing. ok is false when there is no proxy; the returned
// cleanup removes the registration again, so the agent's own wiring starts from
// a clean entry rather than from a policy the setup step left behind.
func (f *Fleet) egressSetupWiring(ctx context.Context, a Agent) (egressWiring, func(), bool, error) {
	w, ok, err := f.egressPrepare(ctx, a)
	if err != nil || !ok {
		return egressWiring{}, func() {}, ok, err
	}
	return w, func() {
		if h := f.egress; h != nil {
			h.remove(a.ID)
		}
	}, true, nil
}

// egressWire registers id with the proxy and returns the env, network
// and mounts that make a container use it. pin names the CA generation to
// keep when one is recorded (a reattached agent, an adopted pool
// container); otherwise the workspace's current CA is used.
func (f *Fleet) egressWire(ctx context.Context, a Agent, ws string, spec EgressSpec, pin, id string) (egressWiring, error) {
	h := f.egress
	if ws == "" {
		ws = "default"
	}
	token := h.register(ctx, id, ws, spec)
	if ports := f.previewPortsFor(ctx, a); len(ports) > 0 {
		h.setPreviewPorts(id, ports)
	}
	w := egressWiring{Env: h.proxyEnv(id, token)}
	h.mu.Lock()
	ag, registered := h.agents[id]
	injecting := registered && len(ag.policy.Inject) > 0
	h.mu.Unlock()
	if !registered {
		// The agent was removed between registering it and reading what it
		// was registered with — a concurrent stop, or the sidecar's own
		// teardown. There is no policy to build wiring from.
		return egressWiring{}, fmt.Errorf("agent %s was removed from the egress proxy while it was being wired", id)
	}
	if injecting {
		ca, err := f.caFor(ctx, ws)
		if err != nil {
			h.remove(id)
			return egressWiring{}, fmt.Errorf("agent %s needs credential injection: %w", id, err)
		}
		gen := ca.id()
		if pin != "" && pin != gen {
			if _, err := f.caByID(ctx, ws, pin); err == nil {
				gen = pin
			} else {
				slog.Default().Warn("webbridge: pinned CA generation is gone; using the current CA", "agent", id, "err", err)
			}
		}
		h.setCA(id, gen)
		const dir = "/marshal/ca"
		for k, v := range caEnv(dir+"/"+ws+"-bundle.pem", dir+"/"+ws+".pem") {
			w.Env[k] = v
		}
		w.Volumes = append(w.Volumes, VolumeSubpath{Subpath: "ca", Target: dir, ReadOnly: true})
	}
	w.Network = egressNetwork
	return w, nil
}

// poolPseudoID is the egress identity of a warm-pool container, or ""
// when name is not one.
func poolPseudoID(container string) string {
	m := poolNameRe.FindStringSubmatch(container)
	if m == nil {
		return ""
	}
	return fmt.Sprintf("pool-%s-v%s-%s", m[1], m[2], m[3])
}

// egressAttached pins the agent's policy to its container address once
// it is running.
func (f *Fleet) egressAttached(a Agent) {
	name := containerNameFor(a.ID)
	if a.ContainerName != "" {
		name = a.ContainerName
	}
	f.egressAttachedAs(a.ID, name)
}

// egressAttachedAs pins the policy entry id to the address of container.
func (f *Fleet) egressAttachedAs(id, container string) {
	h := f.egress
	if h == nil {
		return
	}
	rt, ok := f.egressRuntimeName()
	if !ok {
		return
	}
	format := fmt.Sprintf(`{{(index .NetworkSettings.Networks %q).IPAddress}}`, egressNetwork)
	out, err := f.runRuntime(rt, "inspect", "--format", format, container)
	ip := strings.TrimSpace(string(out))
	if err != nil || ip == "" {
		slog.Default().Warn("webbridge: could not read agent address on the egress network; the proxy will check the token only", "agent", id, "err", err)
		return
	}
	h.setIP(id, ip)
}

// egressProcessMode reports whether the egress proxy is off, which the API
// still publishes as processMode: with no proxy there is no isolation, and
// only container agents are ever proxied.
func (f *Fleet) egressProcessMode() bool {
	return f.egress == nil
}

// egressRefresh re-derives live agents' policies after a secret changed.
func (f *Fleet) egressRefresh() {
	if f.egress == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	f.egress.refreshAll(ctx)
}

// noteBlocked records that agentID tried to reach a refused host and
// appends a network_block delta, once per (agent, host) per ten minutes.
func (f *Fleet) noteBlocked(agentID, host string) {
	host = normalizeHost(host)
	key := agentID + "|" + host
	now := time.Now()
	f.blockedMu.Lock()
	if t, ok := f.blockedSeen[key]; ok && now.Sub(t) < 10*time.Minute {
		f.blockedMu.Unlock()
		return
	}
	f.blockedSeen[key] = now
	for k, t := range f.blockedSeen { // forget old entries
		if now.Sub(t) >= 10*time.Minute {
			delete(f.blockedSeen, k)
		}
	}
	f.blockedMu.Unlock()
	ws := ""
	if h := f.egress; h != nil {
		h.mu.Lock()
		if a, ok := h.agents[agentID]; ok {
			ws = a.workspace
		}
		h.mu.Unlock()
	}
	d := networkBlockDelta{
		Kind: "network_block", SessionID: agentID, AgentID: agentID, Host: host, Workspace: ws, At: now.UnixMilli(),
	}
	f.blockedMu.Lock()
	f.blockedPending[key] = d
	f.blockedMu.Unlock()
	f.emit(d)
}

// resolveBlocked drops a pending block once a decision answered it.
func (f *Fleet) resolveBlocked(agentID, host string) {
	f.blockedMu.Lock()
	delete(f.blockedPending, agentID+"|"+normalizeHost(host))
	f.blockedMu.Unlock()
}

// pendingBlocks lists undecided blocks for agents that still exist,
// oldest first; agent filters to one agent when non-empty.
func (f *Fleet) pendingBlocks(agent string) []networkBlockDelta {
	f.blockedMu.Lock()
	out := make([]networkBlockDelta, 0, len(f.blockedPending))
	var stale []string
	for k, d := range f.blockedPending {
		if _, ok := f.ws.Agent(d.AgentID); !ok {
			stale = append(stale, k)
			continue
		}
		if agent == "" || d.AgentID == agent {
			out = append(out, d)
		}
	}
	for _, k := range stale {
		delete(f.blockedPending, k)
	}
	f.blockedMu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].At < out[j].At })
	return out
}

// networkBlockDelta is the fleet delta for a refused request.
type networkBlockDelta struct {
	Kind      string `json:"kind"`
	SessionID string `json:"sessionId"`
	AgentID   string `json:"agentId"`
	Host      string `json:"host"`
	Workspace string `json:"workspace,omitempty"`
	At        int64  `json:"at"`
}
