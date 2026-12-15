package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"marshal/internal/app"
	"marshal/internal/app/config"
	"marshal/internal/buildinfo"
	"marshal/internal/daemon"
	"marshal/internal/llm/provider"
	"marshal/internal/repo"
	"marshal/internal/tunnels"
	"marshal/web/bridge"
	"marshal/web/bridge/contract"
	"marshal/web/bridge/drainstate"
)

// daemonClient is the part of daemon.Client that `status`, `pin`, `restart` and
// the durable restart's own commands need, so a test answers with a scripted
// daemon instead of opening a socket.
type daemonClient interface {
	Info(ctx context.Context) (daemon.Info, error)
	Pin(ctx context.Context, root string, pinned bool) (daemon.PinState, error)
	Restart(ctx context.Context, now bool, progress func(daemon.RestartProgress)) error
	StartDrain(ctx context.Context, instanceID, targetID string, observedRevision uint64) (daemon.DrainStatus, error)
	StartWithYield(ctx context.Context, instanceID, targetID string, observedRevision uint64, yield bool) (daemon.DrainStatus, error)
	WithdrawDrain(ctx context.Context, instanceID, drainID string) (daemon.DrainStatus, error)
	SupersedeDrain(ctx context.Context, instanceID, drainID, targetID string) (daemon.DrainStatus, error)
	SetDrainYield(ctx context.Context, instanceID, drainID string) (daemon.DrainStatus, error)
}

// The two seams a test replaces: the service manager and the socket client.
// Neither test ever reaches a real service manager or a real daemon.
var daemonManagerFor = func(home string) (*daemon.Manager, error) {
	return daemon.NewManager(home)
}

// daemonManagerForInstance is the service-manager seam for a named instance.
// The default instance goes through daemonManagerFor, so a test that replaces
// that seam still sees every command a plain install makes.
var daemonManagerForInstance = func(home string, inst daemon.Instance) (*daemon.Manager, error) {
	return daemon.NewManagerInstance(home, inst)
}

// daemonManagerForInst answers the manager for inst through the seam a test
// replaces.
func daemonManagerForInst(home string, inst daemon.Instance) (*daemon.Manager, error) {
	if inst.IsDefault() {
		return daemonManagerFor(home)
	}
	return daemonManagerForInstance(home, inst)
}

var daemonClientFor = func(socket string) daemonClient {
	return daemon.NewClient(socket)
}

// instanceSelector reads the optional --instance selector every daemon command
// accepts, and answers the instance and the arguments without it. It is read
// before the subcommand so the selector is one flag rather than one per
// subcommand, and so pin and unpin — which take a directory rather than a flag
// set — accept it too. No selector is the default daemon.
func instanceSelector(command string, args []string) (daemon.Instance, []string, error) {
	name := ""
	found := false
	rest := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--instance":
			if i+1 >= len(args) || args[i+1] == "" || strings.HasPrefix(args[i+1], "-") {
				return "", nil, fmt.Errorf("marshal %s: --instance requires a name", command)
			}
			if found {
				return "", nil, fmt.Errorf("marshal %s: --instance given more than once", command)
			}
			name, found = args[i+1], true
			i++
		case strings.HasPrefix(args[i], "--instance="):
			if found {
				return "", nil, fmt.Errorf("marshal %s: --instance given more than once", command)
			}
			name, found = strings.TrimPrefix(args[i], "--instance="), true
			if name == "" {
				return "", nil, fmt.Errorf("marshal %s: --instance requires a name", command)
			}
		default:
			rest = append(rest, args[i])
		}
	}
	inst, err := daemon.ParseInstance(name)
	if err != nil {
		return "", nil, fmt.Errorf("marshal %s: %w", command, err)
	}
	return inst, rest, nil
}

// pushInstanceEnv points the config resolver at inst's config and data
// directories for the duration of fn, and returns the restore.
//
// It is used only around a config load. The rest of a command resolves the
// instance's paths with the ambient environment, because config.UserDir
// already honours MARSHAL_CONFIG_DIR: scoping the whole command would make a
// named instance's ConfigDir append instances/<name> a second time.
func pushInstanceEnv(inst daemon.Instance, home string) func() {
	if inst.IsDefault() {
		return func() {}
	}
	settings := []struct{ key, value string }{
		{"MARSHAL_CONFIG_DIR", filepath.Join(config.UserDir(home), "instances", inst.Name())},
		{"MARSHAL_DATA_DIR", filepath.Join(config.DataDir(home), "instances", inst.Name())},
	}
	type previous struct {
		key, value string
		had        bool
	}
	saved := make([]previous, 0, len(settings))
	for _, s := range settings {
		value, had := os.LookupEnv(s.key)
		saved = append(saved, previous{key: s.key, value: value, had: had})
		_ = os.Setenv(s.key, s.value)
	}
	return func() {
		for i := len(saved) - 1; i >= 0; i-- {
			if saved[i].had {
				_ = os.Setenv(saved[i].key, saved[i].value)
				continue
			}
			_ = os.Unsetenv(saved[i].key)
		}
	}
}

// daemonLoadConfig loads the user config the instance reads: the default's for
// the default instance, and the named instance's own file otherwise.
func daemonLoadConfig(inst daemon.Instance, home string) (config.Config, error) {
	restore := pushInstanceEnv(inst, home)
	defer restore()
	return config.Load(config.LoadOptions{HomeDir: home, SkipProjectConfig: true})
}

// daemonStatusTimeout bounds the socket call: `status` has to answer even
// when the service is wedged, so a silent socket is reported, not waited on.
const daemonStatusTimeout = 2 * time.Second

// daemonPinTimeout bounds a pin, which may start a child and resolve its
// environment.
const daemonPinTimeout = 60 * time.Second

// daemonReadyPoll is the gap between readiness probes, and daemonStartTimeout
// the longest wait for a freshly loaded service to answer. It is a var so a
// test can shorten it.
const daemonReadyPoll = 100 * time.Millisecond

var daemonStartTimeout = 5 * time.Second

// runDaemon implements
// `marshal daemon <install|start|stop|status|restart|uninstall>`, and
// dispatches `refresh` and `tunnels` as well.
//
// It owns the user-facing half of the local daemon: it resolves the binaries
// and paths decision 10 names, renders them into a unit through
// internal/daemon, and reports what the service manager and the socket say.
// It never writes a unit itself and never runs a service-manager command —
// that is all daemon.Manager, behind the daemonManagerFor seam.
//
// `refresh` and `tunnels` are dispatched but left out of the usage hint: the
// daemon's unit runs them, so they are the internal halves of the daemon
// rather than subcommands a user is meant to type.
//
// The I/O shape follows runSnapshots exactly (ctx, args, stdin, stdout,
// stderr) so main.go's dispatch is uniform and tests can substitute streams.
func runDaemon(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	// The instance selector is read before the subcommand, so every command
	// takes it the same way and a command with no flag set of its own takes it
	// too. No selector is the default daemon, exactly as before.
	inst, args, err := instanceSelector("daemon", args)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return errors.New("marshal daemon: a subcommand is required (install|stage|start|stop|status|check|restart|pin|unpin|spawn|uninstall)")
	}
	sub, rest := args[0], args[1:]
	home, err := daemonHome()
	if err != nil {
		return err
	}
	switch sub {
	case "install":
		return runDaemonInstall(ctx, inst, home, rest, stdout, stderr)
	case "start", "stop", "uninstall":
		return runDaemonService(ctx, inst, home, sub, rest, stdout, stderr)
	case "status":
		return runDaemonStatus(ctx, inst, home, rest, stdout, stderr)
	case "check":
		return runDaemonCheck(ctx, inst, home, rest, stdout, stderr)
	case "restart":
		return runDaemonRestart(ctx, inst, home, rest, stdout, stderr)
	case "pin":
		return runDaemonPin(ctx, inst, home, rest, true, stdout, stderr)
	case "unpin":
		return runDaemonPin(ctx, inst, home, rest, false, stdout, stderr)
	case "spawn":
		return runDaemonSpawn(ctx, inst, rest, stdout, stderr)
	case "refresh":
		return runDaemonRefresh(ctx, home, rest, stderr)
	case "tunnels":
		return runDaemonTunnels(ctx, inst, home, rest, stderr)
	case "stage":
		return runDaemonStage(ctx, inst, home, rest, stdout, stderr)
	case "launch-generation":
		return runDaemonLaunchGeneration(inst, rest, stderr)
	case "recover":
		return runDaemonRecover(ctx, inst, home, rest, stdout, stderr)
	default:
		return fmt.Errorf("marshal daemon: unknown subcommand %q (install|stage|start|stop|status|restart|pin|unpin|spawn|uninstall|launch-generation|recover)", sub)
	}
}

// ---------------------------------------------------------------------------
// launch-generation
// ---------------------------------------------------------------------------

// runDaemonLaunchGeneration is the stable service entry point a managed unit
// starts: it decides which verified generation to run, consumes the single
// launch attempt of an approved activation, and execs the candidate. The
// instance it serves was read from the argv by the selection above, as every
// daemon subcommand reads it.
//
// Usage: marshal daemon launch-generation [--instance NAME] --daemon-dir DIR
// --state-dir DIR [--log PATH] -- ARGS...
func runDaemonLaunchGeneration(inst daemon.Instance, args []string, stderr io.Writer) error {
	entry, err := daemon.ParseLaunchGeneration(args)
	if err != nil {
		return err
	}
	if entry.Instance.IsDefault() {
		// The selector above consumed --instance wherever it stood, so the
		// instance it resolved is the launch's.
		entry.Instance = inst
	}
	return daemon.RunGenerationLaunch(entry, stderr)
}

// ---------------------------------------------------------------------------
// recover
// ---------------------------------------------------------------------------

// runDaemonRecover implements `marshal daemon recover --drain ID --target
// PAIR_ID`: the explicit way back from an activation whose candidate never
// reported readiness.
//
// It works with the socket down — that is the state a failed activation leaves
// — so it reads and writes the instance's private drain record directly, then
// starts the unit through its normal service manager. The explicit target is
// what keeps a recovery from being a guess, and the record's own lock keeps it
// from racing a live daemon's coordinator.
//
// Usage: marshal daemon recover --drain ID --target PAIR_ID
func runDaemonRecover(ctx context.Context, inst daemon.Instance, home string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("daemon recover", flag.ContinueOnError)
	fs.SetOutput(stderr)
	drainID := fs.String("drain", "", "the drain whose activation failed (required)")
	targetID := fs.String("target", "", "the verified pair to serve (required)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if rest := fs.Args(); len(rest) != 0 {
		return fmt.Errorf("marshal daemon recover: unexpected argument %q", rest[0])
	}
	paths := daemon.PathsForInstance(home, inst)
	recovered, err := daemon.RecoverGeneration(daemon.LaunchEntry{
		Instance: inst,
		Dir:      paths.Dir,
		StateDir: paths.StateDir,
		Log:      paths.Log,
	}, *drainID, *targetID)
	if err != nil {
		return err
	}
	if !inst.IsDefault() {
		fmt.Fprintf(stdout, "instance: %s\n", inst)
	}
	fmt.Fprintf(stdout, "recovered: %s serves again", recovered.Pair.ID)
	if failed := strings.TrimSpace(recovered.Failed.ID); failed != "" && failed != recovered.Pair.ID {
		fmt.Fprintf(stdout, " (activation of %s failed)", failed)
	}
	fmt.Fprintln(stdout)
	m, err := daemonManagerForInst(home, inst)
	if err != nil {
		return err
	}
	if err := m.Start(ctx); err != nil {
		return fmt.Errorf("marshal daemon recover: the pair is selected; start the service: %w", err)
	}
	daemonReadyNote(ctx, paths, stdout)
	return nil
}

// ---------------------------------------------------------------------------
// refresh
// ---------------------------------------------------------------------------

// oauthRefreshRunner is the helper's body; tests replace it.
var oauthRefreshRunner = app.RunOAuthRefresh

// daemonSignalContext is the helper's own signal context (decision 9). Tests
// replace it rather than signalling the test process, which would kill it if
// the seam were ever removed.
var daemonSignalContext = func(ctx context.Context) (context.Context, context.CancelFunc) {
	return signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
}

// runDaemonRefresh implements `marshal daemon refresh`: it runs the OAuth
// refresh helper the daemon's unit starts, which keeps the user config's
// OAuth providers refreshed until the helper is interrupted.
//
// Usage: marshal daemon refresh
func runDaemonRefresh(ctx context.Context, home string, args []string, stderr io.Writer) error {
	if len(args) != 0 {
		return fmt.Errorf("marshal daemon refresh: unexpected argument %q", args[0])
	}
	// Decision 9: main passes a background context, so the helper installs
	// its own signal context: the daemon stops the helper by signalling it,
	// and SIGTERM from the service manager is an orderly stop, not a failure.
	ctx, stop := daemonSignalContext(ctx)
	defer stop()
	// Decision 7: a text logger on standard error at info, so the helper's
	// lines land in the daemon's log.
	logger := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	return oauthRefreshRunner(ctx, app.OAuthRefreshOptions{
		HomeDir: home,
		Auth:    provider.DefaultAuthResolver(),
		Logger:  logger,
	})
}

// ---------------------------------------------------------------------------
// tunnels
// ---------------------------------------------------------------------------

// tunnelsRunner is the helper's body; tests replace it.
var tunnelsRunner = tunnels.Run

// runDaemonTunnels implements `marshal daemon tunnels --socket PATH`: it runs
// the SSH tunnel helper the daemon's unit starts, which keeps one forward per
// fleet.toml host to that host's daemon socket and reports each one's state
// back through the daemon's own socket.
//
// Usage: marshal daemon tunnels --socket PATH
func runDaemonTunnels(ctx context.Context, inst daemon.Instance, home string, args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("daemon tunnels", flag.ContinueOnError)
	fs.SetOutput(stderr)
	socket := fs.String("socket", "", "the daemon's socket, which the helper reports hosts to (required)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if rest := fs.Args(); len(rest) != 0 {
		return fmt.Errorf("marshal daemon tunnels: unexpected argument %q", rest[0])
	}
	if *socket == "" {
		return errors.New("marshal daemon tunnels: --socket is required")
	}
	// Decision 9, as for refresh: the daemon stops the helper by signalling
	// it, and SIGTERM from the service manager is an orderly stop.
	ctx, stop := daemonSignalContext(ctx)
	defer stop()
	return tunnelsRunner(ctx, tunnels.Config{
		// The instance's own fleet.toml: a named instance is told which hosts
		// it reaches, and the default instance keeps the file it always read.
		FleetFile: inst.FleetFile(home),
		Dir:       filepath.Join(filepath.Dir(*socket), "hosts"),
		Report:    daemon.NewClient(*socket).ReportHosts,
		Probe: func(ctx context.Context, socket string) (string, error) {
			info, err := daemon.NewClient(socket).Info(ctx)
			if err != nil {
				return "", err
			}
			return info.PreviewAddr, nil
		},
		Stderr: stderr,
	})
}

// ---------------------------------------------------------------------------
// stage
// ---------------------------------------------------------------------------

// runDaemonStage implements `marshal daemon stage --from DIR`: it copies the
// build's marshal and webbridge into this instance's private state directory,
// verifies both copies with a bounded --version, and makes them the pair the
// next drain activates.
//
// Staging starts nothing and changes nothing the running daemon uses: the
// installed executables, the service unit, the symlinks a PATH resolves and the
// Studio it serves are all left alone, so a build can be staged under a busy
// daemon (docs/daemon/durable-restart-drain.md, "Deployment and first
// adoption"). It claims no container image either, so an existing container
// keeps the image it was started with; a later activation is what would start a
// new one.
//
// Usage: marshal daemon stage --from DIR [--json]
func runDaemonStage(ctx context.Context, inst daemon.Instance, home string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("daemon stage", flag.ContinueOnError)
	fs.SetOutput(stderr)
	from := fs.String("from", "", "the build directory holding the new marshal and webbridge (required)")
	asJSON := fs.Bool("json", false, "write the staged pair as one JSON document")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if rest := fs.Args(); len(rest) != 0 {
		return fmt.Errorf("marshal daemon stage: unexpected argument %q", rest[0])
	}
	if *from == "" {
		return errors.New("marshal daemon stage: --from is required")
	}
	// The pair lives in the instance's own state directory, beside its drain
	// record: that is the private place a launch and an offline reader both look.
	paths := daemon.PathsForInstance(home, inst)
	target, err := drainstate.StagePair(paths.StateDir, *from)
	if err != nil {
		return fmt.Errorf("marshal daemon stage: %w", err)
	}
	if *asJSON {
		// The staging receipt the deploy helper reads: one document, no human
		// lines around it.
		data, err := json.MarshalIndent(target, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal daemon stage: %w", err)
		}
		fmt.Fprintln(stdout, string(data))
		return nil
	}
	fmt.Fprintf(stdout, "staged %s (%s)\n", target.ID, target.Version)
	fmt.Fprintf(stdout, "  %-9s %-12s %s\n", drainstate.ArtifactMarshal, target.Marshal.Version, target.Marshal.Digest)
	fmt.Fprintf(stdout, "  %-9s %-12s %s\n", drainstate.ArtifactWebbridge, target.Bridge.Version, target.Bridge.Digest)
	fmt.Fprintf(stdout, "  directory %s\n", target.Dir)
	return nil
}

// ---------------------------------------------------------------------------
// install
// ---------------------------------------------------------------------------

// runDaemonInstall renders and loads the unit.
//
// Usage: marshal daemon install [--instance NAME] [--import-config] [--webbridge PATH] [--no-linger] [--studio] [--studio-url URL]
func runDaemonInstall(ctx context.Context, inst daemon.Instance, home string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("daemon install", flag.ContinueOnError)
	fs.SetOutput(stderr)
	webbridge := fs.String("webbridge", "", "the webbridge binary to run (default: beside marshal, else on PATH)")
	noLinger := fs.Bool("no-linger", false, "do not enable systemd's linger for this user (Linux)")
	studio := fs.Bool("studio", false, "set daemon.web_listen to \"unix\" when it is unset")
	studioURL := fs.String("studio-url", "", "set daemon.web_url to the address your proxy publishes")
	importConfig := fs.Bool("import-config", false, "copy this account's default config.toml into a named instance that has none")
	adoptGeneration := fs.Bool("adopt-generation", false, "migrate the installed unit to the managed generation launcher, carrying its instance, configuration, collision identity and Studio location forward")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if rest := fs.Args(); len(rest) != 0 {
		return fmt.Errorf("marshal daemon install: unexpected argument %q", rest[0])
	}

	// Duplicating a sibling's config is an explicit act: nothing below reads
	// the default instance's config for a named instance unless this flag
	// asked for it, and it never overwrites a config that exists.
	if *importConfig {
		if err := daemonImportConfig(inst, home, stdout); err != nil {
			return err
		}
	}

	m, err := daemonManagerForInst(home, inst)
	if err != nil {
		return err
	}
	paths := daemon.PathsForInstance(home, inst)

	var spec daemon.UnitSpec
	var retired []string
	var adopted *daemon.AdoptResult
	var studioSettings daemonStudioConfig
	// studioPending records that a Studio pair is waiting to be written, and
	// will be written once the collision check accepts the install.
	var studioPending bool
	if *adoptGeneration {
		// The first adoption migrates the unit that is already running. Every
		// resource it carries forward — its instance, configuration, collision
		// identity, service arguments and the webbridge whose directory holds
		// the Studio — is read from that unit, never inferred from the scratch
		// build the candidate pair was staged from.
		installed, ok, err := m.InstalledSpec()
		if err != nil {
			return fmt.Errorf("marshal daemon install: %w", err)
		}
		if !ok {
			return fmt.Errorf("marshal daemon install --adopt-generation: %s is not installed, so there is no running unit to migrate; install it without the flag", m.UnitPath())
		}
		result, err := daemon.AdoptGeneration(paths, installed, daemonFindStudio)
		if err != nil {
			return fmt.Errorf("marshal daemon install: %w", err)
		}
		spec, adopted = result.Spec, &result
	} else {
		// Before anything is written: a plain install must not rewrite a
		// running unit from before managed generations, because that unit has
		// no verified pair for a launcher to run. An instance whose launcher is
		// already installed is managed, so there is nothing to protect.
		launcherInstalled := false
		if _, err := daemon.FindLauncher(paths.Dir); err == nil {
			launcherInstalled = true
		} else if err := m.CheckFirstAdoption(ctx, daemon.UnitSpec{}); err != nil {
			return fmt.Errorf("marshal daemon install: %w", err)
		}
		studioSettings, err = daemonPlanStudio(inst, home, *studio, *studioURL)
		if err != nil {
			return err
		}
		// Render the unit from the config this install is about to write, and
		// write config.toml only after the collision check below passes: a
		// refused install must leave the file as it was, not half-configured
		// with a web listener another instance already claims.
		var planned *config.Config
		if studioSettings.changed() {
			planned = &studioSettings.cfg
		}
		spec, retired, err = daemonUnitSpecInstanceWithConfig(inst, *webbridge, home, planned)
		if err != nil {
			return err
		}
		studioPending = true
		// The launcher is installed once and stays the unit's entry point, so
		// a reinstall only rewrites the unit it starts.
		if launcherInstalled {
			// The managed unit's own arguments outlive the reinstall: what an
			// operator added to it, and the Studio it names, are read back
			// before the unit is rendered again.
			if installed, ok, err := m.InstalledSpec(); err != nil {
				return fmt.Errorf("marshal daemon install: %w", err)
			} else if ok {
				spec = spec.CarryInstalled(installed)
			}
			spec = spec.WithStudioDir(daemonFindStudio).WithLauncher()
		}
	}
	// A retired key is read by nothing any more (D10, D6), so naming it is
	// the only way its author learns to drop it.
	for _, key := range retired {
		fmt.Fprintf(stderr, "marshal daemon install: daemon.%s is retired and ignored; %s\n", key, daemonRetiredHint(key))
	}
	// A socket, port, checkout or label another instance already claims is
	// refused before anything is written, so a refused install leaves the
	// machine as it was.
	if err := m.CheckCollisions(spec); err != nil {
		return fmt.Errorf("marshal daemon install: %w", err)
	}
	// The Studio pair goes to config.toml only now that the install is
	// accepted, so the collision refusal above changed no file.
	if studioPending {
		if err := daemonWriteStudio(inst, home, studioSettings); err != nil {
			return err
		}
	}
	// Decision 4: the daemon stores its secrets locally, encrypted, with a key
	// made at install beside the state directory. The key must be on disk
	// before the unit naming it is loaded, or the daemon starts with no
	// writable backend.
	if err := daemonEnsureSecretsKey(spec.SecretsKey); err != nil {
		return err
	}
	// The proxy's secret (who-did-what D2): written to the private file the unit
	// names, never into its arguments, and only once the install is accepted.
	// It is read from the config this install renders, which is the same one
	// the spec above came from.
	installed, cerr := daemonLoadConfig(inst, home)
	if cerr != nil {
		return fmt.Errorf("marshal daemon install: read the user config: %w", cerr)
	}
	if err := daemonEnsureWebProxySecret(spec.WebProxySecretFile, installed.Daemon.WebProxySecret); err != nil {
		return err
	}
	if err := m.Install(ctx, spec); err != nil {
		return err
	}
	if !inst.IsDefault() {
		fmt.Fprintf(stdout, "instance: %s\n", inst)
	}
	fmt.Fprintf(stdout, "unit: %s\n", m.UnitPath())
	fmt.Fprintf(stdout, "socket: %s\n", spec.Paths.Socket)
	if adopted != nil {
		// The verified pair the launcher starts, and the Studio the migration
		// resolved from the installed webbridge — never from the candidate's
		// build directory.
		fmt.Fprintf(stdout, "generation: %s (%s)\n", adopted.Pair.ID, adopted.Pair.Version)
		fmt.Fprintf(stdout, "launcher: %s\n", adopted.Launcher)
		if spec.StudioDir != "" {
			fmt.Fprintf(stdout, "studio: %s\n", spec.StudioDir)
		}
	}
	daemonStudioLines(inst, home, studioSettings, stdout)
	// D12: a daemon with no Studio files serves a page that says so and runs
	// on. That is worth naming here only because this run turned the listener
	// on; daemonStudioLine supplies the wording status uses.
	if studioSettings.passed {
		dir, _ := bridge.FindStudioDir(spec.Webbridge)
		fmt.Fprintln(stdout, daemonStudioLine(daemon.Info{StudioDir: dir}))
	}
	// The secrets the retired listeners read are gone with them: a stale
	// 0600 credential under the daemon directory outlives the feature that
	// used it, so the install that replaced the listener removes it.
	daemonRemoveOldTokenFiles(spec.Paths.Dir, stderr)
	daemonEnsureLinger(ctx, m, *noLinger, stdout)
	daemonReadyNote(ctx, spec.Paths, stdout)
	return nil
}

// daemonFindStudio is the Studio search a managed unit's render runs once, at
// install, against the webbridge that is installed: the same search webbridge
// makes at startup. The unit then names the answer, because the webbridge a
// managed unit runs is a staged copy that has no Studio beside it.
func daemonFindStudio(webbridge string) string {
	dir, _ := bridge.FindStudioDir(webbridge)
	return dir
}

// daemonImportConfig copies the default instance's user config into a named
// instance that has none. It is the one way a second instance starts from the
// first one's settings, and it never overwrites: a named instance that already
// has a config is told so and left alone.
func daemonImportConfig(inst daemon.Instance, home string, stdout io.Writer) error {
	if inst.IsDefault() {
		return errors.New("marshal daemon install: --import-config copies the default instance's config, so it needs --instance NAME")
	}
	// The source is the default instance's config, named explicitly: this
	// command already scoped config resolution to the named instance, so
	// config.UserConfigPath would answer the instance's own file.
	source := daemon.DefaultInstance.ConfigPath(home)
	dest := inst.ConfigPath(home)
	if _, err := os.Stat(dest); err == nil {
		return fmt.Errorf("marshal daemon install: %s already exists; --import-config never overwrites it", dest)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("marshal daemon install: read %s: %w", dest, err)
	}
	data, err := os.ReadFile(source)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("marshal daemon install: %s does not exist, so there is nothing to import", source)
		}
		return fmt.Errorf("marshal daemon install: read %s: %w", source, err)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return fmt.Errorf("marshal daemon install: make %s: %w", filepath.Dir(dest), err)
	}
	if err := os.WriteFile(dest, data, 0o600); err != nil {
		return fmt.Errorf("marshal daemon install: write %s: %w", dest, err)
	}
	fmt.Fprintf(stdout, "config: imported %s into %s\n", source, dest)
	return nil
}

// daemonStudioConfig is what --studio and --studio-url ask the [daemon]
// section to hold, and what it held before them.
type daemonStudioConfig struct {
	passed    bool          // --studio or --studio-url was passed
	cfg       config.Config // the merged user config carrying the intended values
	baseline  config.Config // the same config as loaded, for the global-section merge
	listen    string        // daemon.web_listen after this run
	listenWas string        // daemon.web_listen before it
	url       string        // daemon.web_url after this run
	urlWas    string        // daemon.web_url before it
}

// changed reports whether this run alters either value.
func (s daemonStudioConfig) changed() bool {
	return s.listen != s.listenWas || s.url != s.urlWas
}

// daemonPlanStudio computes the [daemon] pair the two Studio flags ask for and
// validates it without writing anything (D3, D10, D13). Validation comes
// first so a refused pair cannot leave half a configuration behind.
func daemonPlanStudio(inst daemon.Instance, home string, studio bool, studioURL string) (daemonStudioConfig, error) {
	out := daemonStudioConfig{passed: studio || strings.TrimSpace(studioURL) != ""}
	if !out.passed {
		return out, nil
	}
	cfg, err := daemonLoadConfig(inst, home)
	if err != nil {
		return out, fmt.Errorf("read the user config: %w", err)
	}
	out.baseline = cfg
	out.listenWas = strings.TrimSpace(cfg.Daemon.WebListen)
	out.listen = out.listenWas
	out.urlWas = strings.TrimSpace(cfg.Daemon.WebURL)
	out.url = out.urlWas
	if url := strings.TrimSpace(studioURL); url != "" {
		out.url = url
	}
	if studio && out.listen == "" {
		// D10: "unix" is the listener form that needs no D13 warning, since
		// the daemon directory is private (D3).
		out.listen = "unix"
	}
	if out.url != "" && out.listen == "" {
		return out, errors.New("marshal daemon install: --studio-url needs a listener: pass --studio too, or set daemon.web_listen")
	}
	if _, err := daemonWebListen(out.listen, cfg.Daemon.WebGroup); err != nil {
		return out, err
	}
	if _, err := daemonPublicURL("daemon.web_url", out.url); err != nil {
		return out, err
	}
	cfg.Daemon.WebListen = out.listen
	cfg.Daemon.WebURL = out.url
	out.cfg = cfg
	return out, nil
}

// daemonWriteStudio writes the pair daemonPlanStudio answered, when it differs
// from what the file holds. It goes through the user-config writer every other
// [daemon] edit uses, so unrelated sections survive the write (D10).
func daemonWriteStudio(inst daemon.Instance, home string, s daemonStudioConfig) error {
	if !s.changed() {
		return nil
	}
	path := inst.ConfigPath(home)
	// The baseline is what makes this a merge rather than a replace: a
	// [providers] or [models.presets] entry another marshal process saved
	// between this run's load and this write survives it.
	if err := config.SaveUserConfigSection(path, s.cfg, s.baseline); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// daemonStudioLines is what install prints when a Studio flag was passed: the
// listener and address the run ends with, and a proxy snippet that matches that
// listener (D10, D13). A plain install prints none of it.
func daemonStudioLines(inst daemon.Instance, home string, s daemonStudioConfig, stdout io.Writer) {
	if !s.passed {
		return
	}
	listen := s.listen
	if listen == "unix" {
		listen = fmt.Sprintf("unix (%s)", daemonWebSocketPath(inst, home))
	}
	suffix := ""
	if s.listenWas != "" && s.listen == s.listenWas {
		suffix = " (unchanged)"
	}
	fmt.Fprintf(stdout, "web_listen: %s%s\n", listen, suffix)

	if s.url == "" {
		fmt.Fprintln(stdout, "web_url: unset")
		fmt.Fprintf(stdout, "proxy: point your proxy at %s, then run\n", daemonProxyTarget(inst, home, s.listen))
		fmt.Fprintln(stdout, "       marshal daemon install --studio-url https://marshal.example.com")
		return
	}
	if s.urlWas != "" && s.url != s.urlWas {
		fmt.Fprintf(stdout, "web_url: %s (was %s)\n", s.url, s.urlWas)
	} else {
		fmt.Fprintf(stdout, "web_url: %s\n", s.url)
	}
	switch {
	case s.listen == "unix":
		// D10/D13: the socket form is what this run wrote, so it is the
		// snippet; the document's port-shaped example is the alternative for a
		// proxy that cannot dial a socket.
		fmt.Fprintln(stdout, "proxy: Caddy, with whatever auth module you pick:")
		fmt.Fprintln(stdout)
		fmt.Fprintf(stdout, "\tmarshal.example.com {\n\t\treverse_proxy unix/%s\n\t}\n", daemonWebSocketPath(inst, home))
		fmt.Fprintln(stdout)
		fmt.Fprintln(stdout, "a proxy that cannot dial a unix socket uses the loopback pair instead:")
		fmt.Fprintln(stdout, "set web_listen = \"127.0.0.1:7700\" and web_url = \"https://box.<tailnet>.ts.net\",")
		fmt.Fprintln(stdout, "then `tailscale serve --bg 7700` (docs/DEPLOYMENT.md)")
	case strings.HasPrefix(s.listen, "/"):
		fmt.Fprintf(stdout, "proxy: Caddy:  reverse_proxy unix/%s\n", s.listen)
	default:
		fmt.Fprintf(stdout, "proxy: Caddy:  reverse_proxy %s\n", s.listen)
		if port := daemonListenPort(s.listen); port != "" {
			fmt.Fprintf(stdout, "       Tailscale Serve:  tailscale serve --bg %s\n", port)
		}
		fmt.Fprintln(stdout, "       (docs/DEPLOYMENT.md)")
	}
	fmt.Fprintln(stdout, "/hooks/, /status/ and /mcp pass through without the proxy's login: each carries")
	fmt.Fprintln(stdout, "its own credential")
}

// daemonWebSocketPath is where daemon.web_listen = "unix" puts the web socket:
// beside the daemon's own socket. web/bridge names that socket and resolves the
// path, so this asks it rather than joining a second copy of the name — the
// printed proxy line is the only thing a user configures Caddy against (D10).
func daemonWebSocketPath(inst daemon.Instance, home string) string {
	listen, _ := bridge.ParseWebListen("unix", "", daemon.PathsForInstance(home, inst).Socket)
	return listen.Address
}

// daemonProxyTarget is what a proxy in front of the daemon dials for the
// listener this run ends with: the socket's path for "unix", else the address.
func daemonProxyTarget(inst daemon.Instance, home, listen string) string {
	if listen == "unix" {
		return daemonWebSocketPath(inst, home)
	}
	return listen
}

// daemonListenPort is the port of a loopback host:port, or "" when the address
// names none.
func daemonListenPort(addr string) string {
	if i := strings.LastIndexByte(addr, ':'); i >= 0 {
		return addr[i+1:]
	}
	return ""
}

// daemonEnsureLinger enables the user's linger bit on Linux and says what it
// found. It never fails the install: the unit is written and loaded by the
// time it runs, so linger decides only whether the daemon survives logout.
func daemonEnsureLinger(ctx context.Context, m *daemon.Manager, skip bool, stdout io.Writer) {
	if m.GOOS != "linux" {
		return
	}
	if skip {
		fmt.Fprintln(stdout, "linger: left off (--no-linger)")
		return
	}
	state, err := m.Linger(ctx)
	if err != nil {
		fmt.Fprintf(stdout, "linger: not enabled (read Linger: %v)\n", err)
		return
	}
	if !state.Supported {
		// Supported is false for two causes — loginctl missing, and no
		// logind to answer for this user — so the parenthetical names
		// neither.
		fmt.Fprintln(stdout, "linger: not supported (loginctl unavailable)")
		return
	}
	if state.Enabled {
		fmt.Fprintln(stdout, "linger: already enabled")
		return
	}
	if err := m.EnableLinger(ctx); err != nil {
		fmt.Fprintf(stdout, "linger: not enabled (%v)\n", err)
		return
	}
	fmt.Fprintln(stdout, "linger: enabled")
}

// daemonLingerLine is daemon status's linger line, and whether this platform
// has one at all. macOS has no equivalent, so it gets no line rather than a
// "not supported" one for something it does not need.
func daemonLingerLine(ctx context.Context, m *daemon.Manager) (string, bool) {
	if m.GOOS != "linux" {
		return "", false
	}
	// status has to answer even when loginctl hangs: the socket read below
	// is bounded the same way, so a stuck read is a line, not a wait.
	lingerCtx, cancel := context.WithTimeout(ctx, daemonStatusTimeout)
	defer cancel()
	state, err := m.Linger(lingerCtx)
	if err != nil {
		return fmt.Sprintf("linger: unknown (%v)", err), true
	}
	if !state.Supported {
		return "linger: not supported (loginctl unavailable)", true
	}
	if state.Enabled {
		return "linger: enabled", true
	}
	return "linger: disabled (the daemon stops at logout)", true
}

// daemonUnitSpec is decision 10's unit for the default instance: the
// webbridge, the resolved marshal, the paths internal/daemon resolves, the
// location environment, the web listener and the origins it advertises, and
// the idle session timeout the user config gives. The retired [daemon] keys
// are answered alongside it, so the install can name them.
func daemonUnitSpec(webbridgeOverride, home string) (daemon.UnitSpec, []string, error) {
	return daemonUnitSpecInstance(daemon.DefaultInstance, webbridgeOverride, home)
}

// daemonUnitSpecInstance is daemonUnitSpec for one instance: its own config,
// paths, location environment and default projects directory, read from the
// instance's config directory the command scoped to.
func daemonUnitSpecInstance(inst daemon.Instance, webbridgeOverride, home string) (daemon.UnitSpec, []string, error) {
	return daemonUnitSpecInstanceWithConfig(inst, webbridgeOverride, home, nil)
}

// daemonUnitSpecInstanceWithConfig is daemonUnitSpecInstance rendering the unit
// from override instead of the config on disk when override is non-nil.
//
// A plain install uses it to check collisions against the config it is about to
// write, before it writes it: the unit and the [daemon] web pair must describe
// the same setup, and a refused install must leave config.toml untouched.
func daemonUnitSpecInstanceWithConfig(inst daemon.Instance, webbridgeOverride, home string, override *config.Config) (daemon.UnitSpec, []string, error) {
	webbridge, err := daemon.FindWebbridge(webbridgeOverride)
	if err != nil {
		return daemon.UnitSpec{}, nil, err
	}
	marshal, err := resolvedExecutable()
	if err != nil {
		return daemon.UnitSpec{}, nil, err
	}
	// Decision 9: these are read from the user config alone, so a project
	// cannot change the daemon's behaviour, and a change takes effect at the
	// next install.
	cfg, err := daemonLoadConfig(inst, home)
	if err != nil {
		return daemon.UnitSpec{}, nil, fmt.Errorf("read the user config: %w", err)
	}
	if override != nil {
		cfg = *override
	}
	webListen, err := daemonWebListen(cfg.Daemon.WebListen, cfg.Daemon.WebGroup)
	if err != nil {
		return daemon.UnitSpec{}, nil, err
	}
	publicURL, err := daemonPublicURL("daemon.web_url", cfg.Daemon.WebURL)
	if err != nil {
		return daemon.UnitSpec{}, nil, err
	}
	// D11: "off" is a value of its own and is written as it stands; anything
	// else is the loopback address the previews are served on.
	previewListen := strings.TrimSpace(cfg.Daemon.PreviewListen)
	if previewListen != "" && previewListen != "off" {
		if previewListen, err = daemonLoopbackAddr("daemon.preview_listen", previewListen); err != nil {
			return daemon.UnitSpec{}, nil, err
		}
	}
	previewURL, err := daemonPreviewURL(cfg.Daemon.PreviewURL)
	if err != nil {
		return daemon.UnitSpec{}, nil, err
	}
	paths := daemon.PathsForInstance(home, inst)
	// A named instance gets a projects directory of its own unless the
	// operator named one: two daemons under one account must not create
	// projects into the same folder.
	projectsDir := strings.TrimSpace(cfg.Daemon.ProjectsDir)
	if projectsDir == "" && !inst.IsDefault() {
		projectsDir = inst.DefaultProjectsDir(home)
	}
	// How host agents and project children are run is the user's choice
	// ([daemon] agent_transport). The daemon's own default is the socket
	// transport, so only the pipe fallback is written into the unit; a value
	// equal to the default renders nothing and the unit is what it always was.
	agentTransport := strings.TrimSpace(cfg.Daemon.AgentTransport)
	if agentTransport == config.AgentTransportSocket {
		agentTransport = ""
	}
	// How long the audit log is kept ([daemon] audit_retention_days,
	// who-did-what D4). The unit names a value only where it differs from the
	// daemon's own default, so an install that never set it renders no flag;
	// zero — "keep everything" — is a value and is written rather than omitted.
	var auditRetentionDays *int
	if cfg.Daemon.AuditRetentionDays != config.DefaultAuditRetentionDays {
		days := cfg.Daemon.AuditRetentionDays
		auditRetentionDays = &days
	}
	return daemon.UnitSpec{
		Instance:           inst,
		Webbridge:          webbridge,
		Marshal:            marshal,
		Paths:              paths,
		Env:                daemonEnv(inst, home),
		IdleSessionTimeout: cfg.Daemon.IdleSessionTimeout,
		Egress:             cfg.Daemon.Egress,
		WebListen:          webListen,
		WebGroup:           strings.TrimSpace(cfg.Daemon.WebGroup),
		PublicURL:          publicURL,
		PreviewListen:      previewListen,
		PreviewURL:         previewURL,
		ProjectsDir:        projectsDir,
		// The operator's proxy identity (who-did-what D1, D2): the headers the
		// proxy names the signed-in person in, and the private file holding the
		// secret that makes them trustworthy. The secret is written beside the
		// daemon's other secrets at install (daemonEnsureWebProxySecret), never
		// into the unit's arguments.
		WebIdentityHeader:     strings.TrimSpace(cfg.Daemon.WebIdentityHeader),
		WebIdentityNameHeader: strings.TrimSpace(cfg.Daemon.WebIdentityNameHeader),
		WebProxySecretFile:    daemonWebProxySecretFile(cfg, paths),
		// The Studio's durable-restart actions are this destination's own
		// opt-in, read from the user config above: no project file and no
		// forwarded request decides them ([daemon] studio_drain_control).
		StudioDrainControl: cfg.Daemon.StudioDrainControl,
		// How long the audit log is kept ([daemon] audit_retention_days,
		// who-did-what D4): a value only where it differs from the daemon's
		// own default, with zero written rather than read as unset.
		AuditRetentionDays: auditRetentionDays,
		AgentTransport:     agentTransport,
		SecretsKey:         paths.SecretsKey,
	}, cfg.Daemon.Retired, nil
}

// secretsKeyBytes is the length of the daemon's secrets key: the 32 bytes
// web/bridge's local provider reads and nothing else.
const secretsKeyBytes = 32

// daemonEnsureSecretsKey makes the daemon's secrets key when it has none, and
// keeps the one it has (decision 4).
//
// The key decrypts every secret the daemon stored, so a reinstall never
// replaces it: a fresh key would orphan every entry. A key that exists and is
// readable by group or other fails the install instead, because the file may
// already have been read and repairing it quietly would hide that — and
// because NewLocalProvider refuses that mode, so the daemon started on it
// would fail rather than store anything. The sentence names the command to run.
func daemonEnsureSecretsKey(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("marshal daemon install: make %s: %w", filepath.Dir(path), err)
	}
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if err := bridge.GenerateKeyFile(path); err != nil {
			return fmt.Errorf("marshal daemon install: make the secrets key %s: %w", path, err)
		}
		return nil
	case err != nil:
		return fmt.Errorf("marshal daemon install: read the secrets key %s: %w", path, err)
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		return fmt.Errorf("marshal daemon install: the secrets key %s has mode %o; it must be 0600: chmod 600 %s", path, perm, path)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("marshal daemon install: the secrets key %s is not a regular file", path)
	}
	// The daemon's own provider reads exactly 32 bytes from a key it can open
	// (web/bridge/secrets_local.go), so a key this install accepts but the
	// provider cannot read would load a unit against a secret store that
	// fails at start. Check it here, where the operator still has a sentence
	// to read, rather than leaving them with a service that does not answer.
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("marshal daemon install: read the secrets key %s: %w", path, err)
	}
	if len(raw) != secretsKeyBytes {
		return fmt.Errorf("marshal daemon install: the secrets key %s holds %d bytes; it must hold %d: rm %s && marshal daemon install", path, len(raw), secretsKeyBytes, path)
	}
	return nil
}

// daemonWebProxySecretFile is the private file the unit's
// --web-proxy-secret-file names, or "" when the operator set no secret
// ([daemon] web_proxy_secret). It sits in the daemon's directory beside the
// unit, so only the owner can read it, and it is never written into the unit's
// arguments.
func daemonWebProxySecretFile(cfg config.Config, paths daemon.Paths) string {
	if strings.TrimSpace(cfg.Daemon.WebProxySecret) == "" {
		return ""
	}
	return filepath.Join(paths.Dir, "web-proxy-secret")
}

// daemonEnsureWebProxySecret writes the operator's proxy secret to the private
// file the unit names (who-did-what D2), at 0600.
//
// An empty secret writes nothing and removes nothing: a re-render of an
// installed unit carries no secret of its own, so treating empty as "delete"
// would erase the file that unit's flag still names. Turning identity off is
// [daemon] web_identity_header = "", and then nothing reads the file.
func daemonEnsureWebProxySecret(path, secret string) error {
	if path == "" || strings.TrimSpace(secret) == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("marshal daemon install: make %s: %w", filepath.Dir(path), err)
	}
	// The file is rewritten every install, so it is truncated rather than
	// created exclusively, and its mode is set afterwards: a file an earlier
	// install left wider than 0600 must not keep that mode.
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(secret+"\n"), 0o600); err != nil {
		return fmt.Errorf("marshal daemon install: write the proxy secret %s: %w", tmp, err)
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("marshal daemon install: restrict the proxy secret %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("marshal daemon install: install the proxy secret %s: %w", path, err)
	}
	return nil
}

// daemonRetiredHint is what a retired [daemon] key is to be replaced with
// (D10, D6): a warning that names a key without saying what takes its place
// leaves the reader with nothing to do.
func daemonRetiredHint(key string) string {
	switch key {
	case "studio_addr":
		return "set daemon.web_listen (docs/one-daemon/design.md D10)"
	case "join_url", "join_name", "join_ca_file":
		return "a remote daemon is a host: marshal fleet add"
	}
	return "remove it"
}

// daemonRemoveOldTokenFiles deletes the credentials the retired listeners
// read, from the daemon directory the install just wrote its unit beside.
//
// A file that is already gone is not news, and one that cannot be removed is a
// line rather than a failed install: the unit is written and loaded by the
// time this runs, so the credential is all that is at stake.
func daemonRemoveOldTokenFiles(dir string, stderr io.Writer) {
	for _, name := range []string{"studio.token", "join.token"} {
		path := filepath.Join(dir, name)
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(stderr, "marshal daemon install: could not remove %s (%v)\n", path, err)
		}
	}
}

// daemonWebListen validates daemon.web_listen against daemon.web_group and
// answers the --web-listen value the unit carries (D3): "unix", an absolute
// socket path, or a loopback host:port, and "" for no listener.
//
// A group needs a socket path of its own to share: the daemon directory is
// private, so a group could not reach web.sock there, and a loopback address
// has no group at all.
func daemonWebListen(listen, group string) (string, error) {
	value := strings.TrimSpace(listen)
	shared := strings.TrimSpace(group) != ""
	switch {
	case value == "":
		return "", nil
	case value == "unix":
		if shared {
			return "", fmt.Errorf("daemon.web_group %q needs daemon.web_listen to be an absolute socket path: the daemon directory is private, so the group could not reach web.sock there (docs/one-daemon/design.md D3)", strings.TrimSpace(group))
		}
		return "unix", nil
	case strings.HasPrefix(value, "/"):
		return value, nil
	}
	if _, err := daemonLoopbackAddr("daemon.web_listen", value); err != nil {
		return "", err
	}
	if shared {
		return "", fmt.Errorf("daemon.web_group %q needs daemon.web_listen to be a unix socket path: %s is a loopback address (docs/one-daemon/design.md D3)", strings.TrimSpace(group), value)
	}
	return value, nil
}

// daemonLoopbackAddr is the check one of key's listener addresses passes, and
// the address to serve on: "" answers "", as it does for a setting that is
// unset.
//
// The daemon runs host processes with the user's full authority, and a listener
// carries no credential of its own: the operator's proxy authenticates the
// browser (D13), and the socket's 0600 mode in a private directory plus the
// bridge's peer-uid check protect a local transport rather than anything an
// address inherits. The bearer credentials on /hooks/, /status/ and /mcp are
// each that endpoint's own (D2). So this listens on a unix socket or a loopback
// address only; binding it anywhere else would publish that authority (D3). A
// host name is not resolved here: only localhost and a loopback address literal
// are provably local without asking a resolver.
func daemonLoopbackAddr(key, setting string) (string, error) {
	addr := strings.TrimSpace(setting)
	if addr == "" {
		return "", nil
	}
	if err := bridge.CheckLoopback(key, addr); err != nil {
		return "", err
	}
	return addr, nil
}

// daemonPublicURL validates an http or https origin set under key (D10): the
// address a proxy publishes the Studio, or a preview, on.
func daemonPublicURL(key, setting string) (string, error) {
	base := strings.TrimSpace(setting)
	if base == "" {
		return "", nil
	}
	u, err := url.Parse(base)
	if err != nil {
		return "", fmt.Errorf("%s %q: %w", key, setting, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("%s %q: scheme is not http or https", key, setting)
	}
	if u.Host == "" {
		return "", fmt.Errorf("%s %q: no host", key, setting)
	}
	return base, nil
}

// daemonPreviewURL validates daemon.preview_url (D10): an http or https
// origin, or a template with {token} once in its first host label.
//
// A template is written into the unit as it stands, and the daemon fills the
// token in per preview. Its {token} is replaced with a plain value and the
// result is checked with bridge.CheckPreviewURL — the check the daemon makes at
// its own start — so a template that carries userinfo, a path, a query or a
// fragment is refused now rather than at every start. The refusal names the
// setting as it was written, not the substituted value the user never wrote.
func daemonPreviewURL(setting string) (string, error) {
	base := strings.TrimSpace(setting)
	if !strings.Contains(base, "{token}") {
		return daemonPublicURL("daemon.preview_url", base)
	}
	// The host is what sits after the scheme and before its port or path, as
	// the bridge reads it.
	host := base
	if i := strings.Index(host, "://"); i >= 0 {
		host = host[i+len("://"):]
	}
	if i := strings.IndexAny(host, "/:"); i >= 0 {
		host = host[:i]
	}
	label := host
	if i := strings.IndexByte(label, '.'); i >= 0 {
		label = label[:i]
	}
	if strings.Count(base, "{token}") != 1 || !strings.Contains(label, "{token}") {
		return "", fmt.Errorf("daemon.preview_url: {token} goes once, in the first label of the host, as in https://p{token}.preview.example.com")
	}
	if err := bridge.CheckPreviewURL(strings.Replace(base, "{token}", "0", 1)); err != nil {
		return "", fmt.Errorf("daemon.preview_url %q: %v", base, err)
	}
	return base, nil
}

// resolvedExecutable is the running marshal with symlinks resolved and made
// absolute: the unit outlives the shell that installed it, so the bin-dir
// symlink it may have been launched through cannot be relied on.
func resolvedExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("find the marshal binary: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	if abs, err := filepath.Abs(exe); err == nil {
		exe = abs
	}
	return exe, nil
}

// daemonEnv is the installing process's PATH and SHELL plus the location
// variables that were set (decision 10). An unset or empty variable is
// omitted rather than written empty, so the daemon inherits Marshal's own
// defaults for it — and so an install from a context with no PATH does not
// hand the service an empty one, which would leave every command its agents
// spawn unresolvable.
//
// A named instance's unit carries its own config and data directories
// explicitly, so the daemon and every child it spawns — the refresh helper,
// the tunnel helper, the project children — resolve the same namespaced
// config, trust store, model cache and secrets store the install read.
func daemonEnv(inst daemon.Instance, home string) map[string]string {
	env := make(map[string]string, 6)
	for _, key := range []string{
		"PATH",
		"SHELL",
		"MARSHAL_CONFIG_DIR",
		"MARSHAL_DATA_DIR",
		"XDG_CONFIG_HOME",
		"XDG_DATA_HOME",
	} {
		if value := os.Getenv(key); value != "" {
			env[key] = value
		}
	}
	if !inst.IsDefault() {
		env["MARSHAL_CONFIG_DIR"] = inst.ConfigDir(home)
		env["MARSHAL_DATA_DIR"] = inst.DataDir(home)
	}
	return env
}

// ---------------------------------------------------------------------------
// start, stop, uninstall
// ---------------------------------------------------------------------------

// runDaemonService runs one of the manager's own operations and says so in
// one line. Decision 11 lives inside daemon.Manager: `start` loads, `stop`
// unloads, `uninstall` stops, disables and removes the unit and keeps the
// data directory.
func runDaemonService(ctx context.Context, inst daemon.Instance, home, sub string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("daemon "+sub, flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if rest := fs.Args(); len(rest) != 0 {
		return fmt.Errorf("marshal daemon %s: unexpected argument %q", sub, rest[0])
	}

	m, err := daemonManagerForInst(home, inst)
	if err != nil {
		return err
	}
	paths := daemon.PathsForInstance(home, inst)
	switch sub {
	case "start":
		// A unit whose socket, port, checkout or label a sibling now claims
		// is refused before the service manager would start it, so the two
		// instances do not fight over one of them.
		if err := m.CheckInstalledCollisions(); err != nil {
			return fmt.Errorf("marshal daemon start: %w", err)
		}
		if err := m.Start(ctx); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "started")
		daemonReadyNote(ctx, paths, stdout)
	case "stop":
		if err := m.Stop(ctx); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "stopped")
	case "uninstall":
		if err := m.Uninstall(ctx); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "uninstalled; data kept in %s\n", paths.Dir)
		// The linger bit is per user, not per unit: Marshal set it at
		// install, but other user units depend on it, so it stays.
		if state, err := m.Linger(ctx); err == nil && state.Supported && state.Enabled {
			fmt.Fprintln(stdout, "linger: left enabled (per user, not per unit)")
		}
	}
	return nil
}

// daemonReadyNote says whether the daemon answered after being loaded, and
// names its log when it has not yet started answering. It reports nothing as
// an error: the service manager owns the process, so a slow start is a
// warning, not a failure — but `install && status` in one script must not
// exit non-zero only because launchd is still starting the daemon.
func daemonReadyNote(ctx context.Context, paths daemon.Paths, stdout io.Writer) {
	if daemonAnswers(ctx, paths.Socket) {
		fmt.Fprintln(stdout, "answering")
		return
	}
	fmt.Fprintf(stdout, "not answering yet; its log is %s\n", paths.Log)
}

// daemonAnswers polls the socket until the daemon answers or the wait runs
// out.
func daemonAnswers(ctx context.Context, socket string) bool {
	client := daemonClientFor(socket)
	deadline := time.Now().Add(daemonStartTimeout)
	for {
		infoCtx, cancel := context.WithTimeout(ctx, daemonStatusTimeout)
		_, err := client.Info(infoCtx)
		cancel()
		if err == nil {
			return true
		}
		if ctx.Err() != nil || !time.Now().Before(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(daemonReadyPoll):
		}
	}
}

// ---------------------------------------------------------------------------
// status
// ---------------------------------------------------------------------------

// runDaemonStatus prints decision 12's lines, or writes the JSON document
// the tray app reads.
//
// Text mode prints the service state, the linger line where the platform has
// one, the socket and whether it answered, and — for an answering daemon —
// its version against this marshal's, its start time, its refresh helper, its
// web listener, its projects and each project child. It
// exits non-zero when the socket does not answer, but only after printing what
// it found: a service that is loaded and silent is exactly the case the user
// is running `status` for.
//
// With --json it exits 0 whenever it wrote the document: the answer to
// "is the daemon answering" is in the document, so a machine consumer must
// not have to read an exit code for it.
func runDaemonStatus(ctx context.Context, inst daemon.Instance, home string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("daemon status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "write the status as one JSON document")
	withChecks := fs.Bool("checks", false, "include the server setup checks in the document")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if rest := fs.Args(); len(rest) != 0 {
		return fmt.Errorf("marshal daemon status: unexpected argument %q", rest[0])
	}

	m, err := daemonManagerForInst(home, inst)
	if err != nil {
		return err
	}
	paths := daemon.PathsForInstance(home, inst)

	state, err := m.State(ctx)
	if err != nil {
		return fmt.Errorf("read the marshal daemon service: %w", err)
	}

	status := daemon.Status{SchemaVersion: daemon.StatusSchema, Service: state}
	if !inst.IsDefault() {
		status.Instance = inst.Name()
	}

	infoCtx, cancel := context.WithTimeout(ctx, daemonStatusTimeout)
	defer cancel()
	info, infoErr := daemonClientFor(paths.Socket).Info(infoCtx)
	// generation is the instance's private state, read only when the socket does
	// not answer. Both the document and the text report the drain from one of
	// the two sources: the daemon's own answer, or the record it left behind.
	var generation daemon.GenerationState
	if infoErr == nil {
		status.Answering = true
		status.Daemon = &info
		status.Drain = info.Drain
		// What the next restart applies (R9 decision 4): the installed unit's
		// service arguments against the ones this daemon reports it was started
		// with. The unit is read here rather than in the daemon so a file an
		// operator edited while the daemon runs is what they are told about; a
		// unit that cannot be read, and a daemon older than ServiceArgs, say
		// nothing rather than something wrong.
		//
		// An empty ServiceArgs is silence too: the field is omitted when empty,
		// so a daemon running with no service arguments at all cannot be told
		// from one that predates the field, and comparing a unit against that
		// absence would name every flag it carries a value for with an empty
		// running side.
		if len(info.ServiceArgs) > 0 {
			if installed, ierr := daemon.InstalledServiceArgs(m.GOOS, home, paths.Dir); ierr == nil && len(installed) > 0 {
				status.PendingArgs = daemon.PendingServiceArgs(installed[1:], info.ServiceArgs)
			}
		}
	} else {
		generation = daemon.ReadGenerationState(paths)
		status.Drain = daemon.DrainFromGeneration(generation)
	}

	if *asJSON {
		// One loginctl call per invocation: text mode asks
		// daemonLingerLine instead of reading it here.
		if m.GOOS == "linux" {
			if linger, err := m.Linger(ctx); err == nil {
				status.Linger = linger
			}
		}
		if *withChecks {
			report, err := daemonCheckReport(ctx, inst, home)
			if err != nil {
				return fmt.Errorf("marshal daemon status: %w", err)
			}
			status.Checks = report.Checks
		}
		return json.NewEncoder(stdout).Encode(status)
	}

	if !inst.IsDefault() {
		// A named instance says which daemon these lines are about; the
		// default instance prints no such line, so its output is unchanged.
		fmt.Fprintf(stdout, "instance: %s\n", inst)
	}
	fmt.Fprintln(stdout, daemonServiceLine(state))
	if line, ok := daemonLingerLine(ctx, m); ok {
		fmt.Fprintln(stdout, line)
	}
	if infoErr != nil {
		// The socket is down, so the private state is what there is to read:
		// the selected and running pairs, the drain that decided between them,
		// and the failure an operator has to act on. It is evidence, never
		// permission to start a live owner.
		for _, line := range daemonGenerationLines(generation) {
			fmt.Fprintln(stdout, line)
		}
		fmt.Fprintf(stdout, "socket: %s (not answering)\n", paths.Socket)
		return fmt.Errorf("the daemon is not answering on %s", paths.Socket)
	}
	fmt.Fprintf(stdout, "socket: %s (answering)\n", paths.Socket)
	marshalVersion := daemonVersion()
	fmt.Fprintln(stdout, daemonInfoLine(info, marshalVersion))
	for _, line := range daemonRestartText(info.Restart, "daemon ") {
		fmt.Fprintln(stdout, line)
	}
	for _, line := range daemonDrainLines(info.Drain) {
		fmt.Fprintln(stdout, line)
	}
	if line := daemonPendingArgsLine(status.PendingArgs); line != "" {
		fmt.Fprintln(stdout, line)
	}
	fmt.Fprintln(stdout, daemonRefreshLine(info))
	fmt.Fprintln(stdout, daemonWebLine(info))
	fmt.Fprintln(stdout, daemonStudioLine(info))
	for _, host := range info.Hosts {
		fmt.Fprintln(stdout, daemonHostLine(host))
	}
	for _, child := range info.Children {
		fmt.Fprintln(stdout, daemonChildLine(child, marshalVersion))
		for _, line := range daemonRestartLines(child) {
			fmt.Fprintln(stdout, line)
		}
		if warning := strings.TrimSpace(child.EnvWarning); warning != "" {
			fmt.Fprintf(stdout, "  environment: %s\n", warning)
		}
	}
	for _, line := range daemonPinnedLines(info) {
		fmt.Fprintln(stdout, line)
	}
	return nil
}

// ---------------------------------------------------------------------------
// restart
// ---------------------------------------------------------------------------

// runDaemonRestart implements `marshal daemon restart [--now]`: it asks the
// daemon to re-execute its own binary, says what holds the restart while the
// daemon sweeps, and reports the version it came back on.
//
// The request is the daemon's to grant or refuse, so this command adds no
// policy of its own: without --now the daemon waits for idle, and the waiting
// lines are its account of what it is waiting for. ctrl+c withdraws the
// request — the command returns the context's error and the daemon stops
// waiting.
//
// A daemon that does not answer has no restart to ask for, so the command does
// what `start` does and loads the service instead.
func runDaemonRestart(ctx context.Context, inst daemon.Instance, home string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("daemon restart", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: marshal daemon restart [--now]")
		fmt.Fprintln(stderr, "       marshal daemon restart --drain [--target PAIR_ID] [--supersede DRAIN_ID] [--yield]")
		fmt.Fprintln(stderr, "       marshal daemon restart --yield-drain DRAIN_ID")
		fmt.Fprintln(stderr, "       marshal daemon restart --cancel-drain DRAIN_ID")
		fmt.Fprintln(stderr, "\nFlags:")
		fs.PrintDefaults()
	}
	now := fs.Bool("now", false, "restart now, without waiting for idle")
	drain := fs.Bool("drain", false, "request a durable restart of the staged pair")
	target := fs.String("target", "", "the staged pair a drain must name (with --drain)")
	cancelDrain := fs.String("cancel-drain", "", "withdraw that drain operation")
	supersede := fs.String("supersede", "", "retarget that waiting drain at the staged pair (with --drain)")
	yield := fs.Bool("yield", false, "ask the drain to pause running factory worker turns at a safe point (with --drain)")
	yieldDrain := fs.String("yield-drain", "", "ask that waiting drain to pause running factory worker turns")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if rest := fs.Args(); len(rest) != 0 {
		return fmt.Errorf("marshal daemon restart: unexpected argument %q", rest[0])
	}
	if err := drainFlagConflict(*now, *drain, *target, *cancelDrain, *supersede, *yield, *yieldDrain); err != nil {
		return err
	}

	paths := daemon.PathsForInstance(home, inst)
	socket := paths.Socket

	// The durable restart's two commands are their own requests: neither may
	// fall back on a plain restart, because that is exactly the restart that
	// ends the work a drain was asked to let finish.
	if *cancelDrain != "" {
		return runDaemonCancelDrain(ctx, socket, *cancelDrain, stdout)
	}
	if *yieldDrain != "" {
		return runDaemonYieldDrain(ctx, socket, *yieldDrain, stdout)
	}
	if *drain {
		return runDaemonDrain(ctx, socket, *target, *supersede, *yield, stdout)
	}

	infoCtx, cancel := context.WithTimeout(ctx, daemonStatusTimeout)
	first, infoErr := daemonClientFor(socket).Info(infoCtx)
	cancel()
	if infoErr != nil {
		// Nothing answered, so there is no daemon to ask: start it, exactly
		// as `start` does, rather than reporting a restart of nothing.
		m, err := daemonManagerForInst(home, inst)
		if err != nil {
			return err
		}
		if err := m.CheckInstalledCollisions(); err != nil {
			return fmt.Errorf("marshal daemon restart: %w", err)
		}
		if err := m.Start(ctx); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "started")
		daemonReadyNote(ctx, paths, stdout)
		return nil
	}

	// A waiting line repeats on every sweep, so only a change in it is news;
	// the restarting line is the one that starts the clock for the poll below.
	lastWaiting := ""
	var restartedAt time.Time
	err := daemonClientFor(socket).Restart(ctx, *now, func(step daemon.RestartProgress) {
		if len(step.WaitingFor) != 0 {
			line := "waiting for " + strings.Join(step.WaitingFor, "; ")
			if line != lastWaiting {
				lastWaiting = line
				fmt.Fprintln(stdout, line)
			}
			return
		}
		if step.Restarting {
			restartedAt = time.Now()
			fmt.Fprintf(stdout, "restarting on %s\n", step.Version)
		}
	})
	if err != nil {
		// ctrl+c ends the context, which withdraws the request: the
		// context's error is the answer, not a daemon failure.
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("marshal daemon restart: %w", err)
	}
	if restartedAt.IsZero() {
		restartedAt = time.Now()
	}

	// The daemon keeps its process ID, so a new start time is what says the
	// re-execution happened; the wait is longer than a fresh start's because
	// a restart first lets every child finish.
	if info, ok := daemonWaitsForRestart(ctx, socket, first.StartedAt, restartedAt.Add(daemonStartTimeout+30*time.Second)); ok {
		fmt.Fprintf(stdout, "restarted: version %s\n", info.Version)
		return nil
	}
	fmt.Fprintf(stdout, "not answering yet; its log is %s\n", paths.Log)
	return nil
}

// daemonWaitsForRestart polls until the daemon reports a start time later
// than before — the one thing a re-execution changes — and returns that
// answer. It reports false when the deadline passes or the context ends.
func daemonWaitsForRestart(ctx context.Context, socket string, restartedFrom int64, deadline time.Time) (daemon.Info, bool) {
	for {
		infoCtx, cancel := context.WithTimeout(ctx, daemonStatusTimeout)
		info, err := daemonClientFor(socket).Info(infoCtx)
		cancel()
		if err == nil && info.StartedAt > restartedFrom {
			return info, true
		}
		if ctx.Err() != nil || !time.Now().Before(deadline) {
			return daemon.Info{}, false
		}
		select {
		case <-ctx.Done():
			return daemon.Info{}, false
		case <-time.After(daemonReadyPoll):
		}
	}
}

// ---------------------------------------------------------------------------
// restart --drain, --cancel-drain
// ---------------------------------------------------------------------------

// drainFlagConflict refuses the combinations that would mean two different
// things at once: a drain never forces the restart it exists to avoid, a
// withdrawal never restarts anything, and an expected target belongs to the
// drain that names it. A supersede retargets the drain that is already waiting,
// so it is a way of asking for a pair rather than a request of its own.
func drainFlagConflict(now, drain bool, target, cancelDrain, supersede string, yield bool, yieldDrain string) error {
	const prefix = "marshal daemon restart: "
	switch {
	case drain && now:
		return errors.New(prefix + "--drain and --now are different requests: --drain lets the work finish, --now walks over it")
	case cancelDrain != "" && now:
		return errors.New(prefix + "--cancel-drain and --now are different requests: a withdrawal never restarts the daemon")
	case cancelDrain != "" && drain:
		return errors.New(prefix + "--drain and --cancel-drain are different requests")
	case cancelDrain != "" && target != "":
		return errors.New(prefix + "--cancel-drain withdraws the operation it names; --target belongs to --drain")
	case cancelDrain != "" && supersede != "":
		return errors.New(prefix + "--cancel-drain withdraws the operation it names; --supersede retargets one")
	case cancelDrain != "" && yield:
		return errors.New(prefix + "--cancel-drain withdraws the operation it names; --yield asks a drain it does not name")
	case cancelDrain != "" && yieldDrain != "":
		return errors.New(prefix + "--cancel-drain and --yield-drain are different requests: one takes the drain back, the other shortens it")
	case supersede != "" && now:
		return errors.New(prefix + "--supersede and --now are different requests: a supersede keeps the drain that lets the work finish")
	case supersede != "" && yield:
		return errors.New(prefix + "--yield and --supersede are different requests: a supersede retargets a drain already waiting, so ask its yield with --yield-drain")
	case supersede != "" && !drain:
		return errors.New(prefix + "--supersede belongs to --drain: it retargets the drain that is already waiting")
	case target != "" && !drain:
		return errors.New(prefix + "--target belongs to --drain")
	case yield && !drain:
		return errors.New(prefix + "--yield belongs to --drain: it asks the request it is made with")
	case yield && yieldDrain != "":
		return errors.New(prefix + "--yield and --yield-drain name the same request twice: --yield asks the drain --drain starts, --yield-drain one that already waits")
	case yieldDrain != "" && (drain || supersede != "" || target != ""):
		return errors.New(prefix + "--yield-drain asks the drain that already waits; it is not made with --drain, --target or --supersede")
	}
	return nil
}

// runDaemonDrain implements `marshal daemon restart --drain [--target PAIR_ID]
// [--supersede DRAIN_ID]`: it resolves the daemon's instance and staged pair,
// checks the target the operator expected, and either records a new request with
// the revision it observed as the compare-and-start the daemon needs, or — with
// --supersede — retargets the waiting operation it names at that pair. The
// receipt it prints is the operation the daemon now holds.
//
// A daemon that is not answering is an error here, never a service start: a
// drain exists because the old build is busy, and starting it is the one thing
// the operator asked not to happen.
func runDaemonDrain(ctx context.Context, socket, expected, supersede string, yield bool, stdout io.Writer) error {
	const flag = "--drain"
	client := daemonClientFor(socket)
	info, err := daemonDrainInfo(ctx, client, socket, flag)
	if err != nil {
		return err
	}
	if err := daemonRequiresDrain(info, socket, flag); err != nil {
		return err
	}
	if info.Drain == nil || info.Drain.Staged == nil {
		return fmt.Errorf("marshal daemon restart %s: the daemon on %s has no staged pair to drain: run `marshal daemon stage --from DIR` first", flag, socket)
	}
	staged := info.Drain.Staged
	if expected != "" && expected != staged.ID {
		return fmt.Errorf("marshal daemon restart %s: the staged pair is %s, not %s: stage the build you mean, or drop --target", flag, staged.ID, expected)
	}

	if supersede != "" {
		return runDaemonSupersedeDrain(ctx, client, info, socket, staged, supersede, stdout)
	}
	status, err := client.StartWithYield(ctx, info.InstanceID, staged.ID, info.Drain.Revision, yield)
	if err != nil {
		var refusal *daemon.DrainRefusal
		if errors.As(err, &refusal) {
			// The daemon's own sentence, and the operation it authoritatively
			// holds: a caller that lost a race reads what won, not its own
			// request back.
			st := refusal.Drain
			daemonPrintDrain(stdout, &st)
			return fmt.Errorf("marshal daemon restart %s: %w", flag, err)
		}
		if errors.Is(err, daemon.ErrDrainUnsupported) {
			return fmt.Errorf("marshal daemon restart %s: %w", flag, err)
		}
		// A lost answer is settled by the record: the status says whether the
		// request landed, so a caller whose connection dropped does not send a
		// second one that would be a new operation.
		if resolved, ok := daemonResolvedDrain(ctx, client, socket, staged.ID); ok {
			daemonPrintDrain(stdout, resolved)
			return nil
		}
		return fmt.Errorf("marshal daemon restart %s: %w", flag, err)
	}
	daemonPrintDrain(stdout, &status)
	return nil
}

// runDaemonSupersedeDrain retargets the one waiting operation the operator names
// at the pair the daemon has staged: the second of three fixes merged in a row
// costs one wait, not two.
//
// It names the operation, never "whatever is waiting": the status is read first,
// so a supersede aimed at an operation this daemon no longer holds is refused
// rather than applied to something else. A drain that is already activating or
// settled has nothing left to retarget, and the daemon's own sentence says so.
func runDaemonSupersedeDrain(ctx context.Context, client daemonClient, info daemon.Info, socket string, staged *daemon.DrainPair, drainID string, stdout io.Writer) error {
	const flag = "--supersede"
	if info.Drain == nil || info.Drain.OperationID == "" {
		return fmt.Errorf("marshal daemon restart %s: the daemon on %s records no drain operation to retarget: request one with --drain --target PAIR_ID", flag, socket)
	}
	if info.Drain.OperationID != drainID {
		return fmt.Errorf("marshal daemon restart %s: the daemon on %s holds drain %s, not %s: %s retargets the operation it names", flag, socket, info.Drain.OperationID, drainID, flag)
	}

	status, err := client.SupersedeDrain(ctx, info.InstanceID, drainID, staged.ID)
	if err != nil {
		var refusal *daemon.DrainRefusal
		if errors.As(err, &refusal) {
			// A refusal carries the operation the daemon authoritatively holds:
			// a caller that lost a race reads what won.
			st := refusal.Drain
			daemonPrintDrain(stdout, &st)
			return fmt.Errorf("marshal daemon restart %s: %w", flag, err)
		}
		if errors.Is(err, daemon.ErrDrainUnsupported) {
			return fmt.Errorf("marshal daemon restart %s: %w", flag, err)
		}
		// A lost answer is settled by the record: the operation now targets this
		// pair if the retarget landed, and the status says so.
		if resolved, ok := daemonResolvedDrain(ctx, client, socket, staged.ID); ok && resolved.OperationID == drainID {
			daemonPrintDrain(stdout, resolved)
			return nil
		}
		return fmt.Errorf("marshal daemon restart %s: %w", flag, err)
	}
	daemonPrintDrain(stdout, &status)
	return nil
}

// runDaemonCancelDrain implements `marshal daemon restart --cancel-drain ID`: it
// withdraws the one operation the operator names, and nothing else.
func runDaemonCancelDrain(ctx context.Context, socket, drainID string, stdout io.Writer) error {
	const flag = "--cancel-drain"
	client := daemonClientFor(socket)
	info, err := daemonDrainInfo(ctx, client, socket, flag)
	if err != nil {
		return err
	}
	if err := daemonRequiresDrain(info, socket, flag); err != nil {
		return err
	}
	current := ""
	if info.Drain != nil {
		current = info.Drain.OperationID
	}
	switch {
	case current == "":
		return fmt.Errorf("marshal daemon restart %s: the daemon on %s records no drain operation to withdraw", flag, socket)
	case current != drainID:
		return fmt.Errorf("marshal daemon restart %s: the daemon's drain is %s, not %s: %s withdraws the operation it names", flag, current, drainID, flag)
	}

	status, err := client.WithdrawDrain(ctx, info.InstanceID, drainID)
	if err != nil {
		var refusal *daemon.DrainRefusal
		if errors.As(err, &refusal) {
			st := refusal.Drain
			daemonPrintDrain(stdout, &st)
			return fmt.Errorf("marshal daemon restart %s: %w", flag, err)
		}
		if errors.Is(err, daemon.ErrDrainUnsupported) {
			return fmt.Errorf("marshal daemon restart %s: %w", flag, err)
		}
		if resolved, ok := daemonResolvedWithdrawal(ctx, client, socket, drainID); ok {
			daemonPrintDrain(stdout, resolved)
			return nil
		}
		return fmt.Errorf("marshal daemon restart %s: %w", flag, err)
	}
	daemonPrintDrain(stdout, &status)
	return nil
}

// runDaemonYieldDrain implements `marshal daemon restart --yield-drain ID`: it
// asks the one waiting operation the operator names to pause running Factory
// worker turns at a safe point (R5), and nothing else.
//
// It reads the status first so a yield aimed at an operation this daemon no
// longer holds is refused rather than applied to something else, and it never
// falls back to a plain restart: the request exists to shorten a drain, not to
// replace it.
func runDaemonYieldDrain(ctx context.Context, socket, drainID string, stdout io.Writer) error {
	const flag = "--yield-drain"
	client := daemonClientFor(socket)
	info, err := daemonDrainInfo(ctx, client, socket, flag)
	if err != nil {
		return err
	}
	if err := daemonRequiresDrain(info, socket, flag); err != nil {
		return err
	}
	current := ""
	if info.Drain != nil {
		current = info.Drain.OperationID
	}
	switch {
	case current == "":
		return fmt.Errorf("marshal daemon restart %s: the daemon on %s records no drain operation to yield: request one with --drain", flag, socket)
	case current != drainID:
		return fmt.Errorf("marshal daemon restart %s: the daemon's drain is %s, not %s: %s asks the operation it names", flag, current, drainID, flag)
	}

	status, err := client.SetDrainYield(ctx, info.InstanceID, drainID)
	if err != nil {
		var refusal *daemon.DrainRefusal
		if errors.As(err, &refusal) {
			st := refusal.Drain
			daemonPrintDrain(stdout, &st)
			return fmt.Errorf("marshal daemon restart %s: %w", flag, err)
		}
		if errors.Is(err, daemon.ErrDrainUnsupported) {
			return fmt.Errorf("marshal daemon restart %s: %w", flag, err)
		}
		// A lost answer is settled by the record: the operation says whether the
		// yield landed, so a caller whose connection dropped does not ask twice.
		target := ""
		if info.Drain != nil && info.Drain.Target != nil {
			target = info.Drain.Target.ID
		}
		if resolved, ok := daemonResolvedDrain(ctx, client, socket, target); ok && resolved.OperationID == drainID && resolved.Yield {
			daemonPrintDrain(stdout, resolved)
			return nil
		}
		return fmt.Errorf("marshal daemon restart %s: %w", flag, err)
	}
	daemonPrintDrain(stdout, &status)
	return nil
}

// daemonDrainInfo reads the daemon's own answer, bounded by daemonStatusTimeout.
// A daemon that does not answer is an error and nothing else: no drain command
// starts, stops or restarts a service.
func daemonDrainInfo(ctx context.Context, client daemonClient, socket, flag string) (daemon.Info, error) {
	infoCtx, cancel := context.WithTimeout(ctx, daemonStatusTimeout)
	defer cancel()
	info, err := client.Info(infoCtx)
	if err != nil {
		return daemon.Info{}, fmt.Errorf("marshal daemon restart %s: the daemon on %s is not answering: %w", flag, socket, err)
	}
	return info, nil
}

// daemonRequiresDrain refuses a daemon that does not advertise the durable
// restart. The capability is the daemon's own statement that it has the
// coordinator, the store and the launcher the operation needs; without it the
// command stops rather than restarting the old way.
func daemonRequiresDrain(info daemon.Info, socket, flag string) error {
	for _, cap := range info.Capabilities {
		if cap == bridge.CapabilityDurableRestartDrain {
			return nil
		}
	}
	return fmt.Errorf("marshal daemon restart %s: the daemon on %s is version %s and does not serve durable restarts (%s is absent): upgrade it, or restart without %s, which walks over the work it is doing",
		flag, socket, info.Version, bridge.CapabilityDurableRestartDrain, flag)
}

// daemonResolvedDrain settles a start whose answer was lost: the record holds
// the operation the answer would have carried, so the caller reads it rather
// than asking again. It reports false when the status does not hold a live
// operation for this target — the request did not land, and a retry is the
// operator's decision.
func daemonResolvedDrain(ctx context.Context, client daemonClient, socket, target string) (*daemon.DrainStatus, bool) {
	infoCtx, cancel := context.WithTimeout(ctx, daemonStatusTimeout)
	defer cancel()
	info, err := client.Info(infoCtx)
	if err != nil || info.Drain == nil || info.Drain.OperationID == "" {
		return nil, false
	}
	if info.Drain.Target == nil || info.Drain.Target.ID != target {
		return nil, false
	}
	switch info.Drain.Phase {
	case contract.DrainPhaseInstalling, contract.DrainPhaseDraining,
		contract.DrainPhaseActivating, contract.DrainPhaseActive:
		return info.Drain, true
	}
	return nil, false
}

// daemonResolvedWithdrawal settles a withdrawal whose answer was lost, the same
// way: the record says whether that operation is withdrawing or withdrawn.
func daemonResolvedWithdrawal(ctx context.Context, client daemonClient, socket, drainID string) (*daemon.DrainStatus, bool) {
	infoCtx, cancel := context.WithTimeout(ctx, daemonStatusTimeout)
	defer cancel()
	info, err := client.Info(infoCtx)
	if err != nil || info.Drain == nil || info.Drain.OperationID != drainID {
		return nil, false
	}
	switch info.Drain.Phase {
	case contract.DrainPhaseWithdrawing, contract.DrainPhaseWithdrawn:
		return info.Drain, true
	}
	return nil, false
}

// daemonPrintDrain writes one operation's receipt.
func daemonPrintDrain(stdout io.Writer, st *daemon.DrainStatus) {
	for _, line := range daemonDrainLines(st) {
		fmt.Fprintln(stdout, line)
	}
}

// daemonPendingArgsLine is the one line `status` prints when the installed
// unit asks for something the running daemon is not doing: what the next
// restart applies (fast-restart R9, decision 4). It prints nothing when the
// unit matches the process, so a healthy daemon says nothing new.
//
// A flag the unit drops is named too: the next restart runs without it, which
// is as much a change as a new value. A bare flag the unit adds has no value to
// print on either side, so the flag alone is the change — which is why a
// dropped one is read from PendingArg.Dropped rather than from an empty value.
func daemonPendingArgsLine(pending []daemon.PendingArg) string {
	if len(pending) == 0 {
		return ""
	}
	parts := make([]string, 0, len(pending))
	for _, p := range pending {
		switch {
		case p.Dropped:
			parts = append(parts, p.Flag+" (dropped)")
		case p.Installed == "":
			parts = append(parts, p.Flag)
		default:
			parts = append(parts, p.Flag+" "+p.Installed)
		}
	}
	return "the next restart applies: " + strings.Join(parts, ", ")
}

// daemonDrainLines renders one durable restart operation: its phase and
// identity, the builds it names, when it was observed, what still holds it and
// the one thing the operator does next.
//
// It is the same account `status` prints, so a receipt and a status line never
// disagree about what the daemon is doing.
func daemonDrainLines(st *daemon.DrainStatus) []string {
	if st == nil {
		return nil
	}
	var lines []string
	switch {
	case st.OperationID != "":
		head := "drain: " + string(st.Phase) + " " + st.OperationID
		if st.Target != nil {
			head += " (target " + daemonDrainPair(*st.Target) + ")"
		}
		lines = append(lines, head)
	case st.Staged != nil:
		lines = append(lines, "drain: staged "+daemonDrainPair(*st.Staged)+" (no request recorded)")
	default:
		return nil
	}
	if st.Yield {
		// A yield is never the default, so a receipt says it is on: the operator
		// asked for it, and it stays on until the drain is withdrawn (R5).
		lines = append(lines, "  yield: running Factory worker turns stop at a safe point")
	}
	var builds []string
	if st.Running != nil {
		builds = append(builds, "running "+daemonDrainPair(*st.Running))
	}
	if st.Staged != nil {
		builds = append(builds, "staged "+daemonDrainPair(*st.Staged))
	}
	if len(builds) > 0 {
		lines = append(lines, "  "+strings.Join(builds, ", "))
	}
	if st.ObservedAt > 0 {
		lines = append(lines, "  observed "+time.UnixMilli(st.ObservedAt).UTC().Format(time.RFC3339))
	}
	for _, blocker := range st.Blockers {
		lines = append(lines, "  blocker "+daemonDrainBlocker(blocker))
	}
	if st.Reason != "" {
		lines = append(lines, "  reason: "+st.Reason)
	}
	if st.Action != "" {
		lines = append(lines, "  next: "+st.Action)
	}
	return lines
}

// daemonDrainPair renders one build pair: its identity and, when it reported
// one, its version.
func daemonDrainPair(pair daemon.DrainPair) string {
	if pair.Version == "" {
		return pair.ID
	}
	return pair.ID + " " + pair.Version
}

// daemonDrainBlocker renders one owner still holding activation: what it is
// called, what it holds, and what it says about it.
func daemonDrainBlocker(b daemon.DrainBlocker) string {
	label := strings.TrimSpace(b.Name)
	if label == "" {
		label = b.Owner
	}
	if b.Installing {
		return label + ": installing its drain gate"
	}
	line := fmt.Sprintf("%s: %d running, %d waiting", label, b.Running, b.Waiting)
	if b.NeedsPerson > 0 {
		// Work parked on an approval or a question ends only when a person
		// answers; the count says so before the detail names the request.
		line = fmt.Sprintf("%s: %d running, %d waiting (%d need a person)", label, b.Running, b.Waiting, b.NeedsPerson)
	}
	if b.Detail != "" {
		line += " (" + b.Detail + ")"
	}
	return line
}

// ---------------------------------------------------------------------------
// pin, unpin
// ---------------------------------------------------------------------------

// runDaemonPin implements `marshal daemon pin [dir]` and `unpin [dir]`.
//
// The directory defaults to the working directory and is resolved to its
// repository root first, exactly as daemon mode resolves the project it
// serves: a pin names a project, and a project is anchored at its git root.
// The daemon does the pinning, so the answer is its answer.
func runDaemonPin(ctx context.Context, inst daemon.Instance, home string, args []string, pinned bool, stdout, stderr io.Writer) error {
	sub := "unpin"
	if pinned {
		sub = "pin"
	}
	if len(args) > 1 {
		return fmt.Errorf("marshal daemon %s: unexpected argument %q", sub, args[1])
	}
	dir := ""
	if len(args) == 1 {
		dir = args[0]
	}
	if strings.HasPrefix(dir, "-") {
		return fmt.Errorf("marshal daemon %s: %q is not a directory", sub, dir)
	}
	if dir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return fmt.Errorf("marshal daemon %s: resolve the working directory: %w", sub, err)
		}
		dir = wd
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("marshal daemon %s: resolve %q: %w", sub, dir, err)
	}
	root := repo.Root(abs)

	socket := daemon.PathsForInstance(home, inst).Socket

	pinCtx, cancel := context.WithTimeout(ctx, daemonPinTimeout)
	defer cancel()
	if _, err := daemonClientFor(socket).Pin(pinCtx, root, pinned); err != nil {
		// A transport failure means the daemon never answered; a refusal is
		// the daemon's own sentence, so it is reported as itself.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			return fmt.Errorf("the daemon is not answering on %s: %w", socket, err)
		}
		return fmt.Errorf("marshal daemon %s: %w", sub, err)
	}
	if pinned {
		fmt.Fprintf(stdout, "pinned %s\n", root)
		return nil
	}
	fmt.Fprintf(stdout, "unpinned %s\n", root)
	return nil
}

// daemonGenerationLines is what an offline status can say about the instance's
// managed generations: the stable launcher, the selected and running pairs, and
// the drain that decided between them — including the failure an operator has
// to act on. The socket being down is the state a failed activation leaves, so
// these lines are the reason it is down; they never start anything themselves.
func daemonGenerationLines(state daemon.GenerationState) []string {
	// An instance nobody has migrated has nothing to say here: its status is
	// the service and socket lines it always printed.
	if state.Launcher == "" && !state.Catalog && state.CatalogErr == "" &&
		!state.RecordPresent && state.RecordErr == "" {
		return nil
	}
	var lines []string
	if state.Launcher != "" {
		lines = append(lines, "launcher: "+state.Launcher)
	} else if state.LauncherErr != "" {
		lines = append(lines, "launcher: none ("+state.LauncherErr+")")
	}
	switch {
	case state.CatalogErr != "":
		lines = append(lines, "generation: unreadable ("+state.CatalogErr+")")
	case state.Selected.ID != "":
		line := "generation: " + state.Selected.ID
		if state.Selected.Version != "" {
			line += " (" + state.Selected.Version + ")"
		}
		lines = append(lines, line)
	}
	switch {
	case state.RecordErr != "":
		lines = append(lines, "drain: unreadable ("+state.RecordErr+")")
	case state.RecordPresent:
		line := "drain: " + state.RecordPhase
		if state.Record.RequestID != "" {
			line += " " + state.Record.RequestID
		}
		if state.Record.LaunchAttempt {
			line += " (launch attempt consumed)"
		}
		lines = append(lines, line)
		if state.Record.Error != "" {
			lines = append(lines, "  failure: "+state.Record.Error)
		}
		if state.RecordPhase == string(drainstate.PhaseActivating) && state.Record.LaunchAttempt {
			lines = append(lines, fmt.Sprintf("  recovery: marshal daemon recover --drain %s --target PAIR_ID", state.Record.RequestID))
		}
	}
	return lines
}

func daemonServiceLine(state daemon.ServiceState) string {
	switch {
	case !state.Installed:
		return "service: not installed"
	case state.Running && state.PID > 0:
		return fmt.Sprintf("service: loaded and running (pid %d)", state.PID)
	case state.Running:
		return "service: loaded and running"
	default:
		return "service: stopped"
	}
}

// daemonInfoLine is decision 12's third line.
func daemonInfoLine(info daemon.Info, marshalVersion string) string {
	started := "unknown"
	if info.StartedAt > 0 {
		// startedAt is Unix milliseconds on the wire, which is what the
		// bridge sends (web/bridge/daemoninfo.go).
		started = time.UnixMilli(info.StartedAt).UTC().Format(time.RFC3339)
	}
	projects := "(none)"
	if len(info.Projects) > 0 {
		projects = strings.Join(info.Projects, ", ")
	}
	return fmt.Sprintf("daemon: version %s (this marshal %s), started %s, projects: %s",
		info.Version, marshalVersion, started, projects)
}

// daemonRefreshLine renders info's refresh helper: its pid, and its restart
// count when it has restarted. A daemon that reports no helper — an older
// build, or one run without --oauth-refresh — says `off`, so the absence is
// stated rather than left to be inferred from a missing line.
//
// A helper between runs reports no process, because its supervisor is waiting
// out a restart backoff: calling that "running" would misinform exactly the
// reader who consults this line because refreshing is not working.
func daemonRefreshLine(info daemon.Info) string {
	if info.Refresh == nil {
		return "refresh: off"
	}
	line := "refresh: not running"
	if info.Refresh.PID > 0 {
		line = fmt.Sprintf("refresh: running (pid %d)", info.Refresh.PID)
	}
	if info.Refresh.Restarts != 0 {
		line += fmt.Sprintf(", restarted %d %s", info.Refresh.Restarts, restartCount(info.Refresh.Restarts))
	}
	return line
}

// daemonWebLine renders the web listener for `marshal daemon status` (D10):
// where the daemon serves the page and its API, why it serves none, or that it
// serves none at all.
//
// An address rather than a socket is worth naming as what it is: every account
// on the machine can reach a loopback port, so a listener there is not private
// to the user who installed it (D13).
func daemonWebLine(info daemon.Info) string {
	if info.WebError != "" {
		return fmt.Sprintf("web: not listening (%s)", info.WebError)
	}
	if info.WebListen == "" {
		return "web: off"
	}
	if strings.HasPrefix(info.WebListen, "unix:") {
		return "web: " + info.WebListen
	}
	return fmt.Sprintf("web: %s (loopback: every account on this machine can reach it)", info.WebListen)
}

// daemonStudioLine renders the Studio's directory for `marshal daemon status`
// (one-daemon D12): where the daemon serves the Studio from, or — when it
// found no files — that there are none, with the two ways to get them, because
// a daemon serving no Studio has nothing to point at and the reader needs to
// know which of the two situations they are in.
func daemonStudioLine(info daemon.Info) string {
	if info.StudioDir == "" {
		return "studio: no files found (reinstall Marshal, or build them: see AGENTS.md)"
	}
	return "studio: " + info.StudioDir
}

// daemonHostLine renders one host's tunnel for `marshal daemon status`
// (one-daemon D7): where the tunnel goes, its state, and — when it is down —
// its last error, which is why the reader consulted this line, as the web line
// does for a listener that bound nothing. A live host that serves previews
// says where they are, because that loopback port is the only way to reach
// them; a host with no port, and one that is down whatever it last reported,
// say nothing about previews.
func daemonHostLine(h daemon.HostInfo) string {
	line := fmt.Sprintf("host %s (%s): %s", h.Name, h.SSH, h.State)
	if h.State == contract.HostDown {
		if lastErr := strings.TrimSpace(h.LastError); lastErr != "" {
			line += " (" + lastErr + ")"
		}
	}
	if h.State == contract.HostLive && h.PreviewPort > 0 {
		line += fmt.Sprintf(", previews on localhost:%d", h.PreviewPort)
	}
	return line
}

// restartCount is the noun for n restarts.
func restartCount(n int) string {
	if n == 1 {
		return "time"
	}
	return "times"
}

// daemonChildLine is one project child's line under the daemon's: its root,
// its version and its session count, and — when the child runs another
// build — this marshal's version beside it, as the daemon's line does.
//
// An unstamped child build reports `dev` for the same reason daemonVersion
// does: the child is a marshal, and an empty version is a build with no
// stamp, not an unknown one.
func daemonChildLine(child daemon.ChildInfo, marshalVersion string) string {
	childVersion := child.Version
	if childVersion == "" {
		childVersion = "dev"
	}
	line := fmt.Sprintf("child %s: version %s, %d %s",
		child.Root, childVersion, len(child.Sessions), sessionCount(len(child.Sessions)))
	if childVersion != marshalVersion {
		line += fmt.Sprintf(" (this marshal %s)", marshalVersion)
	}
	if child.Pinned {
		line += ", pinned"
	}
	return line
}

// daemonRestartText renders one held restart with prefix in front of each
// line: what the daemon is holding it for and, while something holds it, what
// it waits for. A restart that was tried and refused says so on a line of its
// own — the reasons are the same, but the build the daemon would swap in
// failed, which is the state a reader most needs told.
//
// The reasons are the pending line's subject, so a restart held with none
// (only a waiter, or only a refusal) prints no bare `restart pending: `: the
// line says what it has and nothing more.
func daemonRestartText(restart *daemon.DaemonRestart, prefix string) []string {
	if restart == nil {
		return nil
	}
	var lines []string
	if len(restart.Reasons) != 0 {
		line := prefix + "restart pending: " + strings.Join(restart.Reasons, ", ")
		if waiting := restart.WaitingFor; waiting != "" {
			line += ", waiting for " + waiting
		}
		lines = append(lines, line)
	}
	if refused := restart.Refused; refused != "" {
		lines = append(lines, prefix+"restart refused: "+refused)
	}
	return lines
}

// daemonRestartLines are the restart lines under a child's, indented so they
// read as that child's.
func daemonRestartLines(child daemon.ChildInfo) []string {
	return daemonRestartText(child.Restart, "  ")
}

// daemonPinnedLines are the `pinned <root>: not running` lines, one per
// pinned root no child serves: a pin outlives the child that served it, so a
// pinned project with nothing running is the state a reader most needs told.
func daemonPinnedLines(info daemon.Info) []string {
	served := make(map[string]bool, len(info.Children))
	for _, child := range info.Children {
		served[child.Root] = true
	}
	var lines []string
	for _, root := range info.Pinned {
		if served[root] {
			continue
		}
		lines = append(lines, fmt.Sprintf("pinned %s: not running", root))
	}
	return lines
}

// sessionCount is the noun for n sessions.
func sessionCount(n int) string {
	if n == 1 {
		return "session"
	}
	return "sessions"
}

// daemonVersion is this marshal's version, as run computes it for the banner,
// the User-Agent and the agent: a stamped release, else the dev form naming
// the commit (decision 2).
func daemonVersion() string {
	return buildinfo.Version(version)
}

// daemonHome is where PathsFor and NewManager anchor.
func daemonHome() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find home directory: %w", err)
	}
	return home, nil
}
