package acp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/app"
	"marshal/internal/app/config"
	"marshal/internal/app/logging"
	"marshal/internal/trust"
)

// InitializeParams is the parameter type for the initialize method.
type InitializeParams struct {
	ProtocolVersion    int                         `json:"protocolVersion"`
	ClientCapabilities *acpwire.ClientCapabilities `json:"clientCapabilities,omitempty"`
}

// acpLogLevel returns the slog level for the ACP server, controlled by the
// MARSHAL_ACP_LOG_LEVEL environment variable (debug, info, warn, error).
// Defaults to info.
func acpLogLevel() slog.Level {
	lvl := slog.LevelInfo
	switch os.Getenv("MARSHAL_ACP_LOG_LEVEL") {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	}
	return lvl
}

// runConfig contains the dependency injection points for runWithConfig.
type runConfig struct {
	startRuntime RuntimeStarter
	closeRuntime RuntimeCloser
	lister       SessionLister
	shutdown     time.Duration
	logger       *slog.Logger

	// idleTimeout overrides the accepted-connection idle deadline for
	// tests. Zero means acpIdleTimeout. Only the listen path uses it
	// (stdio has no peer that can go silently idle).
	idleTimeout time.Duration

	// hold serves project/hold and project/release; nil serves neither.
	hold projectHoldFunc

	// viewers is a viewer socket beside --listen; nil for none.
	viewers net.Listener

	// restrictViewers puts the container allowlist on every viewer: a
	// container's viewers are a relay from a container, and only a container's
	// agent is given this (decision 4). A host agent and a project child serve
	// their owner's own clients and are not restricted (fast restart, R1).
	restrictViewers bool

	// record is what this child started from, for a project child the bridge
	// starts; nil elsewhere (decision 1). With no record, nothing the host
	// serves changes.
	record *startRecord

	// projectRoot and dataDir are what a project child answers project/trust
	// and project/trust_accept from (plan 6 task 1): the directory the child
	// was started in, and the data directory its trust store lives in. An
	// empty projectRoot serves neither, which is every child that is not a
	// project's own.
	projectRoot string
	dataDir     string

	// resumeDetached binds each session's watch resume to its own service
	// (decision 2). It is set by the host that serves viewers: such a host has
	// no connection bound to a session's turns, so a wake with no screen on the
	// session resumes it itself.
	resumeDetached bool

	// agentToken is the identity token this process answers agent/identity
	// with, empty when it has none (fast restart, R1). Only a socket-served
	// agent is given one.
	agentToken string

	// orphanAfter ends the process once it has had no connection and no work
	// for this long, so an agent whose record was lost does not run forever
	// (fast restart, R1 decision 8). Zero never ends it.
	orphanAfter time.Duration

	// onHost, when set, is handed the host the listener built, before it
	// serves anything. It is a test seam: an accepted connection cannot reach
	// the host an orphan test needs to hold work on.
	onHost func(*agentHost)

	// listening is true for a host that serves successive connections over a
	// socket. Such a host lets a turn outlive the connection that sent its
	// prompt, and holds an ask across connections; a stdio agent's connection
	// is its life and does neither (fast restart, R2).
	listening bool

	// ocr, when non-nil, overrides the OCR review seam's dependencies at the
	// host composition seam: the user-global config loader, the host
	// environment secret lookup and the OCR runner. A test injects fakes here
	// so no installed OCR binary, developer environment or provider is
	// touched; nil selects the production ones.
	ocr *ocrDeps
}

// runWithConfig constructs the agentHost, serves a single connection, then
// performs bounded cleanup of every session. The host outlives the
// connection so sessions survive a dropped connection.
func runWithConfig(ctx context.Context, stdin io.Reader, stdout io.Writer, cfg runConfig) error {
	host, err := newAgentHost(cfg)
	if err != nil {
		return err
	}
	serveErr := host.serveConn(ctx, stdin, stdout)
	closeCtx, cancel := context.WithTimeout(context.Background(), host.shutdown)
	closeErr := host.close(closeCtx)
	cancel()
	if cfg.lister != nil {
		_ = cfg.lister.Close()
	}
	return errors.Join(serveErr, closeErr)
}

// RunOptions is what a stdio agent is told beyond its connection: whether
// it composes its sessions as Marshal's coordinator conversation (D1) or as a
// Marshal thread.
type RunOptions struct {
	// Coordinator composes every runtime this host starts as Marshal's
	// coordinator conversation: the coordination tool set and prompt replace
	// the standard ones.
	Coordinator bool
	// Thread composes every runtime this host starts as a Marshal thread: the
	// planning role's tools and prompt replace the standard ones.
	Thread bool
}

// Run is the production entrypoint. It constructs the ACP server with
// production dependencies, serves until the connection closes, then
// performs bounded cleanup.
func Run(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer) error {
	return RunWithOptions(ctx, stdin, stdout, stderr, RunOptions{})
}

// RunWithOptions is Run with the options a stdio agent is given.
func RunWithOptions(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, runOpts RunOptions) error {
	log := logging.New(stderr, acpLogLevel(), false)
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("acp: find home directory: %w", err)
	}
	trustStore := trust.NewStore(config.DataDir(home))
	// One project-host registry for the process: sessions on one project
	// share its database setup, index and language servers. It closes after
	// every session has.
	hosts := app.NewHosts()
	err = runWithConfig(ctx, stdin, stdout, runConfig{
		startRuntime: func(ctx context.Context, opts ...app.Option) (*app.Runtime, error) {
			opts = append(opts, app.WithTrustResolver(trust.NewHeadlessResolver(trustStore, log)), app.WithHosts(hosts))
			opts = appendRoleOptions(opts, runOpts.Coordinator, runOpts.Thread)
			return app.StartRuntime(ctx, opts...)
		},
		lister:   newPerCwdLister(),
		shutdown: connectionShutdownTimeout,
		logger:   log,
	})
	return errors.Join(err, closeHosts(hosts))
}

// appendCoordinatorOptions appends the option that composes the runtime as
// Marshal's coordinator conversation when the run asked for it. Every ACP runner
// uses this one plain append rather than each deciding for itself.
func appendCoordinatorOptions(opts []app.Option, coordinator bool) []app.Option {
	return appendRoleOptions(opts, coordinator, false)
}

// appendRoleOptions appends the option that composes the runtime as Marshal's
// coordinator conversation or as a Marshal thread. The two are exclusive; a
// caller that names both gets the thread, and the command-line parser refuses
// that pair before a runtime is started.
func appendRoleOptions(opts []app.Option, coordinator, thread bool) []app.Option {
	if thread {
		return append(opts, app.WithThreadRole())
	}
	if coordinator {
		return append(opts, app.WithCoordinatorRole())
	}
	return opts
}

// closeHosts closes the process's project hosts within the shutdown bound.
func closeHosts(hosts *app.Hosts) error {
	ctx, cancel := context.WithTimeout(context.Background(), connectionShutdownTimeout)
	defer cancel()
	return hosts.Close(ctx)
}
