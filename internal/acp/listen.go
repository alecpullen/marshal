package acp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"marshal/internal/app"
	"marshal/internal/app/config"
	"marshal/internal/app/logging"
	"marshal/internal/trust"
)

// ListenOptions is what a listening agent is told beyond its address: the
// identity token a reattaching daemon challenges it with, and how long it may
// sit with nothing to do before it ends itself (fast restart, R1).
type ListenOptions struct {
	// Token is the identity token this process answers agent/identity with.
	// Empty means none: the agent still serves the method, and answers with
	// the empty token no record matches.
	Token string
	// Containerized marks an agent whose viewers are relayed from a container:
	// its viewer socket is named in the environment rather than on the command
	// line (ViewersEnv), and its viewers are held to the container allowlist. A
	// host agent and a project child are not, so their viewers keep the surface
	// a --viewers child always had (fast restart, R1).
	Containerized bool
	// OrphanAfter ends the process once it has had no connection and no work
	// for this long, so an agent whose record was lost does not run forever.
	// Zero never ends it.
	OrphanAfter time.Duration
	// Coordinator composes every runtime this host starts as Marshal's
	// coordinator conversation: the coordination tool set and prompt replace
	// the standard ones (D1).
	Coordinator bool
	// Thread composes every runtime this host starts as a Marshal thread: the
	// planning role's tools and prompt replace the standard ones.
	Thread bool
}

// ListenAndServe binds addr and serves the ACP protocol over successive
// connections, all sharing one agent host. A client may disconnect and
// reconnect without losing sessions — this is what makes a containerized
// agent survive a control-plane restart.
//
// network is "unix" or "tcp". For "unix", a stale socket file at addr is
// removed first and the socket is unlinked on return.
func ListenAndServe(ctx context.Context, network, addr string, stderr io.Writer) error {
	return ListenAndServeWithOptions(ctx, network, addr, ListenOptions{}, stderr)
}

// ListenAndServeWithOptions is ListenAndServe with the options a socket-served
// agent needs (fast restart, R1).
func ListenAndServeWithOptions(ctx context.Context, network, addr string, opts ListenOptions, stderr io.Writer) error {
	log := logging.New(stderr, acpLogLevel(), false)
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("acp: find home directory: %w", err)
	}
	trustStore := trust.NewStore(config.DataDir(home))

	var ln net.Listener
	if network == "unix" {
		ln, err = listenUnix(addr)
	} else {
		ln, err = net.Listen(network, addr)
		if err != nil {
			return fmt.Errorf("acp: listen on %s://%s: %w", network, addr, err)
		}
	}
	if err != nil {
		return err
	}

	// One project-host registry for the process, shared by every
	// connection's sessions and closed after all of them (see Run).
	hosts := app.NewHosts()
	err = listenAndServeWithConfig(ctx, ln, runConfig{
		startRuntime: listenerStartRuntime(ctx, trustStore, log, hosts, opts),
		lister:       newPerCwdLister(),
		shutdown:     connectionShutdownTimeout,
		logger:       log,
		agentToken:   opts.Token,
		orphanAfter:  opts.OrphanAfter,
	})
	return errors.Join(err, closeHosts(hosts))
}

// listenerStartRuntime returns the StartRuntime a listening host hands each
// session: it adds the host's trust store and project-host registry and the
// role options the listener was given. Every listener uses this one closure, so
// a role flag cannot be applied on one path and silently dropped on another.
//
// The runtime is rooted in the host, not in the connection that asked for the
// session: a listener serves successive connections, and a session's turn must
// keep running when the one that sent its prompt closes (fast restart, R2).
// Rooting it in the request context would cancel the runtime's work context the
// moment that connection ended, ending every turn on it.
func listenerStartRuntime(ctx context.Context, trustStore *trust.Store, log *slog.Logger, hosts *app.Hosts, opts ListenOptions) func(context.Context, ...app.Option) (*app.Runtime, error) {
	return func(_ context.Context, runtimeOpts ...app.Option) (*app.Runtime, error) {
		runtimeOpts = append(runtimeOpts, app.WithTrustResolver(trust.NewHeadlessResolver(trustStore, log)), app.WithHosts(hosts))
		runtimeOpts = appendRoleOptions(runtimeOpts, opts.Coordinator, opts.Thread)
		return app.StartRuntime(ctx, runtimeOpts...)
	}
}

// listenUnix prepares and binds a unix socket the way ListenAndServe always
// has: the directory 0700, a stale socket removed, the socket 0600. Closing
// the listener unlinks it.
func listenUnix(path string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("acp: create socket directory: %w", err)
	}
	// A leftover socket from a crashed generation would make Listen fail with
	// EADDRINUSE even though nothing holds it.
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("acp: remove stale socket: %w", err)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("acp: listen on unix://%s: %w", path, err)
	}
	// Only the owner may drive the agent.
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("acp: restrict socket permissions: %w", err)
	}
	return ln, nil
}

// listenAndServeWithConfig owns the accept loop. Exactly one connection
// is served at a time: a second dialer waits in the listen backlog until
// the first hangs up. Sessions belong to the host, not the connection,
// so a hangup is not a shutdown.
func listenAndServeWithConfig(ctx context.Context, ln net.Listener, cfg runConfig) error {
	// Ensure the listener and any unix socket file are cleaned up on
	// every return path, including unexpected Accept errors.
	defer ln.Close()
	if cfg.viewers != nil {
		defer cfg.viewers.Close()
	}

	// This host serves successive connections, so a turn outlives the one that
	// sent its prompt and an ask is held across them (fast restart, R2). A
	// stdio agent's single connection stays its life.
	cfg.listening = true

	host, err := newAgentHost(cfg)
	if err != nil {
		return err
	}
	if cfg.onHost != nil {
		cfg.onHost(host)
	}

	// A viewer socket beside this one is served by RunWithViewers' accept
	// loop, on the same host (decision 5). Its context is the host's: the
	// viewers end when the host does, below.
	var waitViewers func() error
	if cfg.viewers != nil {
		waitViewers = host.acceptViewers(context.Background(), cfg.viewers)
	}
	// Unblock a pending Accept when the caller cancels.
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()

	// An agent nobody is driving ends itself rather than running forever
	// (fast restart, R1 decision 8): the whole orphan window with no
	// connection and with nothing the drain membership would count as work.
	// Closing the listener unblocks Accept, so the loop below returns as a
	// cancel does, and the shutdown path after it runs the same way.
	//
	// A zero window means no watcher: an agent the bridge started without an
	// orphan bound is not reaped.
	var connected atomic.Bool
	if cfg.orphanAfter > 0 {
		watchCtx, stopWatch := context.WithCancel(ctx)
		defer stopWatch()
		// On its own goroutine: the watcher blocks for the whole window, so
		// running it here would stop the accept loop before it began and every
		// dialer would sit unanswered in the backlog.
		go watchOrphan(watchCtx, cfg.orphanAfter, func() bool {
			return !connected.Load() && host.orphanIdle()
		}, func() {
			_ = ln.Close()
		})
	}

	var serveErr error
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				break
			}
			serveErr = fmt.Errorf("acp: accept: %w", err)
			break
		}
		// A silent client must not hold the single-connection accept
		// loop hostage (follow-ups doc item #2): wrap the conn so the
		// read side times out after acpIdleTimeout without traffic in
		// either direction. Outbound writes refresh the deadline too,
		// so a mid-turn connection kept alive by session/update
		// notifications is never cut. Tests shrink the window via
		// runConfig.idleTimeout.
		idle := cfg.idleTimeout
		if idle <= 0 {
			idle = acpIdleTimeout
		}
		wrapped := &idleDeadlineConn{Conn: conn, idle: idle}

		// A connection error ends that connection, never the host.
		// Use the host's resolved logger (nil-guarded by newAgentHost)
		// rather than the raw cfg.logger, which may be nil.
		//
		// A served connection is not an orphan (decision 8): the window is
		// cleared while it lasts and starts again when it ends.
		connected.Store(true)
		err = host.serveConn(ctx, wrapped, wrapped)
		connected.Store(false)
		if err != nil && ctx.Err() == nil {
			host.log.Warn("acp connection ended with error", "err", err)
		}
		_ = conn.Close()
		if ctx.Err() != nil {
			break
		}
	}

	// The viewer socket goes first, then the viewers are waited for within the
	// host's shutdown time, then the host closes (decision 5).
	var viewerErr error
	if waitViewers != nil {
		viewerErr = waitViewers()
	}

	closeCtx, cancel := context.WithTimeout(context.Background(), host.shutdown)
	closeErr := host.close(closeCtx)
	cancel()
	if cfg.lister != nil {
		_ = cfg.lister.Close()
	}
	return errors.Join(serveErr, viewerErr, closeErr)
}

// ListenAndServeWithViewers is ListenAndServe plus a viewer socket at viewers,
// every viewer on the allowlist (decisions 4 and 5). The viewer socket binds
// first, so a viewer cannot arrive before the host that serves it.
//
// Its callers are containers, whose viewers are a relay; a host agent that
// serves viewers passes Containerized: false itself (fast restart, R1).
func ListenAndServeWithViewers(ctx context.Context, network, addr, viewers string, stderr io.Writer) error {
	return ListenAndServeWithViewersOptions(ctx, network, addr, viewers, ListenOptions{Containerized: true}, stderr)
}

// ListenAndServeWithViewersOptions is ListenAndServeWithViewers with the
// options a socket-served agent needs (fast restart, R1).
func ListenAndServeWithViewersOptions(ctx context.Context, network, addr, viewers string, opts ListenOptions, stderr io.Writer) error {
	log := logging.New(stderr, acpLogLevel(), false)
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("acp: find home directory: %w", err)
	}
	trustStore := trust.NewStore(config.DataDir(home))

	// The viewer socket binds first, so a viewer cannot arrive before the host
	// that serves it. It is the same prepared unix socket --viewers alone
	// serves.
	viewerLn, err := listenUnix(viewers)
	if err != nil {
		return err
	}
	var ln net.Listener
	if network == "unix" {
		ln, err = listenUnix(addr)
	} else {
		ln, err = net.Listen(network, addr)
		if err != nil {
			err = fmt.Errorf("acp: listen on %s://%s: %w", network, addr, err)
		}
	}
	if err != nil {
		_ = viewerLn.Close()
		return err
	}

	// One project-host registry for the process, shared by every
	// connection's sessions and closed after all of them (see Run).
	hosts := app.NewHosts()
	cfg := listenWithViewersConfig(ctx, log, home, trustStore, hosts, viewerLn, opts)
	err = listenAndServeWithConfig(ctx, ln, cfg)
	return errors.Join(err, closeHosts(hosts))
}

// listenWithViewersConfig assembles the run configuration of a control-socket
// host that also serves a viewer socket beside it. Every runtime it starts goes
// through listenerStartRuntime, so the role flags reach this path too.
func listenWithViewersConfig(ctx context.Context, log *slog.Logger, home string, trustStore *trust.Store,
	hosts *app.Hosts, viewerLn net.Listener, opts ListenOptions) runConfig {
	cfg := runConfig{
		startRuntime: listenerStartRuntime(ctx, trustStore, log, hosts, opts),
		lister:       newPerCwdLister(),
		shutdown:     connectionShutdownTimeout,
		logger:       log,
		viewers:      viewerLn,
		agentToken:   opts.Token,
		orphanAfter:  opts.OrphanAfter,
		// Only a container's agent is held to the container allowlist: its
		// viewers are a relay from a container (decision 4). A host agent's and
		// a project child's viewers are the owner's own clients, so they keep
		// the surface a --viewers child always had.
		restrictViewers: opts.Containerized,
	}
	// A viewer-serving host that is not a container keeps the shape
	// RunWithViewers gives it (fast restart, R1): its hold, the trust root it
	// answers for and its own wake resume all survive the move to a control
	// socket, plus a start record when the bridge marked it a project child.
	// Only a container's agent, whose viewers are a relay, has none of them.
	if !opts.Containerized {
		hostCfg := viewerHostRunConfig(log, home, trustStore, hosts, projectChildMarked())
		cfg.record = hostCfg.record
		cfg.hold = hostCfg.hold
		cfg.projectRoot = hostCfg.projectRoot
		cfg.dataDir = hostCfg.dataDir
		cfg.resumeDetached = hostCfg.resumeDetached
	}
	return cfg
}

// ParseListenAddr splits a "unix:///path" or "tcp://host:port" listen
// specification into its network and address.
func ParseListenAddr(spec string) (network, addr string, err error) {
	switch {
	case strings.HasPrefix(spec, "unix://"):
		return "unix", strings.TrimPrefix(spec, "unix://"), nil
	case strings.HasPrefix(spec, "tcp://"):
		return "tcp", strings.TrimPrefix(spec, "tcp://"), nil
	default:
		return "", "", fmt.Errorf("acp: listen address must start with unix:// or tcp://, got %q", spec)
	}
}
