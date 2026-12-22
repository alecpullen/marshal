package acp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/app"
	"marshal/internal/app/config"
	"marshal/internal/app/logging"
	"marshal/internal/trust"
	"marshal/web/bridge/contract"
)

// viewerMaxFrameBytes is the largest frame a viewer connection reads: P3's
// frame cap, rpc.MaxFrameBytes.
const viewerMaxFrameBytes = defaultMaxLineBytes

// ViewersEnv is the variable the bridge names a container's viewer socket in
// (decision 3).
const ViewersEnv = "MARSHAL_ACP_VIEWERS"

// ProjectChildEnv marks the child the bridge starts for a project, the only
// one that keeps a start record (P6 B3): a fleet agent's own child serves
// viewers too, and keeps none.
const ProjectChildEnv = "MARSHAL_ACP_PROJECT_CHILD"

// viewerLifecycleRefusal is what a viewer connection answers a call that would
// start or load a runtime (P4 D2): the bridge owns sessions' lifecycles.
func viewerLifecycleRefusal() error {
	return &jsonRPCError{
		Code:    invalidRequest,
		Message: "a viewer connection cannot start or load a session",
	}
}

// viewerCapabilityRefusal is what a viewer connection answers a client that did
// not declare the marshal capability (P4 D2).
func viewerCapabilityRefusal() error {
	return &jsonRPCError{
		Code:    invalidRequest,
		Message: "a viewer connection serves marshal clients only",
	}
}

// containerViewerRefusal is decision 2's error for method: a containerized
// agent's viewer refuses every method off its allowlist. It is an uncoded
// *acpwire.Error, so a marshal client shows the sentence itself, as
// settingsFailure's errors are shown.
func containerViewerRefusal(method string) error {
	return &acpwire.Error{Message: method + " is not available for a containerized agent"}
}

// containerViewerAllowed is contract.ContainerViewerMethods as a server looks
// it up (decision 1). The relay keeps its own set of the same list.
var containerViewerAllowed = func() map[string]bool {
	allowed := make(map[string]bool, len(contract.ContainerViewerMethods))
	for _, method := range contract.ContainerViewerMethods {
		allowed[method] = true
	}
	return allowed
}()

// serveViewer serves one viewer connection until it ends or ctx does. It never
// sets the host's sink: every manager it builds notifies through the viewer's
// own server, so a viewer's updates reach that connection only (P4 D2).
func (h *agentHost) serveViewer(ctx context.Context, conn net.Conn) error {
	srv := NewServer(conn, conn, WithLogger(h.log))
	srv.MaxLineBytes = viewerMaxFrameBytes
	srv.MarshalOnly = true
	if h.restrictViewers {
		// A container's viewers get the allowlist (decision 4): only a
		// container runs --listen, so there is no unrestricted pairing. The
		// list is the session screen's own surface and never carries the
		// process's drain control methods (daemon/drain_*), so a viewer cannot
		// drive the drain of the process it is attached to.
		srv.Allow = func(method string) bool { return containerViewerAllowed[method] }
	}

	// A viewer that declared a masked secret prompt in initialize is a
	// transport shell.sudo can ask for a password. Register it against each
	// session it names, once per session, and release every registration when
	// the connection ends: the capability is counted on the session, so the
	// last capable viewer leaving takes it away again. Registering here rather
	// than where the runtime starts matters, because a --viewers process
	// serves the bridge's own connection (which starts the sessions) and many
	// viewers from one host, so the answer is per session, not per host.
	//
	// The registration records the runtime it took, not just the session id,
	// because a session id does not name a stable runtime: session/new with
	// replaces re-homes one runtime under a new id, and session/load or
	// session/resume install a different runtime under the same id. Re-resolving
	// the id at release would then decrement a runtime this connection never
	// incremented, and skip the one it did -- stranding a capable session with
	// no viewer attached, or stealing another viewer's count. So the release
	// releases what the add took, and a changed pointer re-registers.
	var (
		capMu      sync.Mutex
		registered = map[string]*app.Runtime{}
	)
	srv.SetSessionObserver(func(sessionID string) {
		// A transport that cannot be answered is not a secret prompt: a
		// restricted container viewer has no allowlisted session/answer_sudo,
		// so counting it would let the capability gate admit a command whose
		// prompt nothing on that connection could answer.
		if srv.Allow != nil && !srv.Allow(acpwire.MethodAnswerSudo) {
			return
		}
		if !srv.secretPromptCapable() {
			return
		}
		rt, ok := h.manager.Get(sessionID)
		if !ok || rt == nil || rt.State == nil {
			return
		}
		capMu.Lock()
		defer capMu.Unlock()
		if prior, held := registered[sessionID]; held {
			if prior == rt {
				return
			}
			if prior != nil && prior.State != nil {
				prior.State.RemoveSecretPromptTransport()
			}
		}
		registered[sessionID] = rt
		rt.State.AddSecretPromptTransport()
	})
	defer func() {
		capMu.Lock()
		defer capMu.Unlock()
		for _, rt := range registered {
			if rt != nil && rt.State != nil {
				rt.State.RemoveSecretPromptTransport()
			}
		}
	}()

	alive := &atomic.Bool{}
	alive.Store(true)
	cleanup := h.registerHandlers(srv, alive, srv.Notify, true)
	defer cleanup()
	defer alive.Store(false)
	return srv.Serve(ctx)
}

// startExecutable is the executable the record keeps: os.Executable's path, or
// "" when it cannot be found, which keeps no executable entry (decision 2).
func startExecutable(log *slog.Logger) string {
	exe, err := os.Executable()
	if err != nil {
		log.Warn("acp: the start record could not locate the executable", "err", err)
		return ""
	}
	return exe
}

// startProjectConfig is the project config the record keeps:
// config.ProjectConfigPath of the child's working directory, which the bridge
// sets to the project's root. An unreadable working directory keeps none.
func startProjectConfig(log *slog.Logger) string {
	wd, err := os.Getwd()
	if err != nil {
		log.Warn("acp: the start record could not read the working directory", "err", err)
		return ""
	}
	return config.ProjectConfigPath(wd)
}

// startProjectRoot is the project a child was started for: its working
// directory, which the bridge sets to the registered project's root. It is
// what project/trust answers for, so an unreadable working directory serves no
// project trust rather than guessing at one.
func startProjectRoot(log *slog.Logger) string {
	wd, err := os.Getwd()
	if err != nil {
		log.Warn("acp: could not read the working directory for project trust", "err", err)
		return ""
	}
	return wd
}

// projectChildMarked reports whether this process is a project child the bridge
// started, and consumes the mark: only a project child keeps a start record
// (P6 B3). The mark is read and dropped here, before anything can be spawned, so
// nothing this child starts inherits it.
func projectChildMarked() bool {
	projectChild := os.Getenv(ProjectChildEnv) != ""
	os.Unsetenv(ProjectChildEnv)
	return projectChild
}

// viewerHostRunConfig is the part of a viewer-serving host's run that is the
// same however its connections arrive: the hold methods, the trust root it
// answers for, and the detached wake resume. A stdio host (RunWithViewers) and a
// socket-served one keep one shape, so moving a host onto a control socket
// changes only where it listens (fast restart, R1).
//
// A project child also keeps a start record (P6 B3); every other host keeps
// none. A container's agent is the one host that has none of this at all: its
// viewers are a relay from a container, which keeps the surface it always had.
func viewerHostRunConfig(log *slog.Logger, home string, trustStore *trust.Store, hosts *app.Hosts, projectChild bool) runConfig {
	cfg := runConfig{
		hold: hostsHold(hosts, home, trust.NewHeadlessResolver(trustStore, log)),
		// What this child answers project/trust from (plan 6 task 1): its own
		// directory, which the bridge sets to the project root, and the data
		// directory its trust store lives in.
		projectRoot: startProjectRoot(log),
		dataDir:     config.DataDir(home),
		// A viewer only reads, so no connection of this child's is bound to a
		// session's turns: each session's wake resumes through its own service
		// unless a marshal viewer is on its screen (decisions 1, 2).
		resumeDetached: true,
	}
	if projectChild {
		cfg.record = newStartRecord(startExecutable(log), config.UserConfigPath(home), startProjectConfig(log), log)
	}
	return cfg
}

// RunWithViewers is Run plus a viewer listener on the unix socket at path
// (P4 D2): stdio serves the bridge's own connection while any number of
// marshal clients attach on the socket.
func RunWithViewers(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, path string) error {
	return RunWithViewersOptions(ctx, stdin, stdout, stderr, path, RunOptions{})
}

// RunWithViewersOptions is RunWithViewers with the options a stdio agent is
// given.
func RunWithViewersOptions(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, path string, runOpts RunOptions) error {
	log := logging.New(stderr, acpLogLevel(), false)
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("acp: find home directory: %w", err)
	}
	trustStore := trust.NewStore(config.DataDir(home))

	// One project-host registry for the process, shared by every connection's
	// sessions and closed after all of them (see Run).
	hosts := app.NewHosts()
	cfg := viewerHostRunConfig(log, home, trustStore, hosts, projectChildMarked())
	// The socket binds before stdio is served, so a viewer can connect as soon
	// as initialize on stdio is answered.
	ln, err := listenUnix(path)
	if err != nil {
		return errors.Join(err, closeHosts(hosts))
	}
	cfg.startRuntime = func(ctx context.Context, opts ...app.Option) (*app.Runtime, error) {
		opts = append(opts, app.WithTrustResolver(trust.NewHeadlessResolver(trustStore, log)), app.WithHosts(hosts))
		if runOpts.Coordinator {
			opts = append(opts, app.WithCoordinatorRole())
		}
		return app.StartRuntime(ctx, opts...)
	}
	cfg.lister = newPerCwdLister()
	cfg.shutdown = connectionShutdownTimeout
	cfg.logger = log
	err = runWithViewersConfig(ctx, stdin, stdout, ln, cfg)
	return errors.Join(err, closeHosts(hosts))
}

// acceptViewers serves the connections ln accepts, each on its own goroutine,
// and returns the wait that ends them (decision 5): RunWithViewers and the
// listener's viewer socket share this loop rather than copying it. The
// returned wait closes the socket first, then ends the accept loop, then waits
// for every viewer within the host's shutdown time.
func (h *agentHost) acceptViewers(ctx context.Context, ln net.Listener) (wait func() error) {
	viewersCtx, cancelViewers := context.WithCancel(ctx)

	var viewers sync.WaitGroup
	acceptDone := make(chan error, 1)
	go func() {
		acceptDone <- func() error {
			for {
				conn, err := ln.Accept()
				if err != nil {
					if viewersCtx.Err() != nil || errors.Is(err, net.ErrClosed) {
						return nil
					}
					// An accept error ends the accept loop, not stdio.
					h.log.Warn("acp viewer accept ended", "err", err)
					return fmt.Errorf("acp: accept viewer: %w", err)
				}
				viewers.Add(1)
				go func() {
					defer viewers.Done()
					defer conn.Close()
					// No idle deadline: a viewer is a person's screen, and P3's
					// frame cap bounds what it can send.
					if err := h.serveViewer(viewersCtx, conn); err != nil && viewersCtx.Err() == nil {
						h.log.Warn("acp viewer connection ended with error", "err", err)
					}
				}()
			}
		}()
	}()

	return func() error {
		// The socket goes first, so no new viewer is accepted while the live
		// ones are ending.
		_ = ln.Close()
		cancelViewers()
		acceptErr := <-acceptDone

		waited := make(chan struct{})
		go func() {
			viewers.Wait()
			close(waited)
		}()
		var waitErr error
		select {
		case <-waited:
		case <-time.After(h.shutdown):
			waitErr = errors.New("acp: viewer connections did not end within the shutdown timeout")
		}
		return errors.Join(acceptErr, waitErr)
	}
}

// runWithViewersConfig is RunWithViewers over a listener the caller bound, for
// tests, as listenAndServeWithConfig is for ListenAndServe. stdio serves the
// caller's own connection; the listener serves viewers concurrently, each on
// its own goroutine.
func runWithViewersConfig(ctx context.Context, stdin io.Reader, stdout io.Writer, ln net.Listener, cfg runConfig) error {
	host, err := newAgentHost(cfg)
	if err != nil {
		_ = ln.Close()
		return err
	}

	// The viewers' context is the host's, not the caller's: the accept loop
	// and its connections end when stdio does, below, not before.
	waitViewers := host.acceptViewers(context.Background(), ln)

	// stdio serves the bridge's own connection until it ends or ctx does.
	serveErr := host.serveConn(ctx, stdin, stdout)

	// The socket goes first, then the viewers are waited for within the host's
	// shutdown time, then the host closes.
	viewerErr := waitViewers()

	closeCtx, cancel := context.WithTimeout(context.Background(), host.shutdown)
	closeErr := host.close(closeCtx)
	cancel()
	if cfg.lister != nil {
		_ = cfg.lister.Close()
	}
	return errors.Join(serveErr, viewerErr, closeErr)
}
