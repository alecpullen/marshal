// Command webbridge exposes Marshal sessions over HTTP and SSE: it
// supervises a `marshal acp` child, brokers its permission/question
// requests, and serves the REST API, event stream, and embedded SPA.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	appconfig "marshal/internal/app/config"
	"marshal/internal/buildinfo"
	"marshal/internal/daemon"
	"marshal/internal/procenv"
	"marshal/web/bridge"
	"marshal/web/bridge/contract"
	"marshal/web/bridge/drainstate"
)

// version is stamped at release time via -ldflags -X (see .goreleaser.yaml).
// A plain `go build` leaves it empty and versionString reports "dev".
var version = ""

// versionString renders the banner printed by --version: the build's version
// word on the first line, which every reader of that word finds where it always
// was, and the daemon–agent control levels on the second (fast restart, R3).
func versionString() string {
	return fmt.Sprintf("webbridge %s\n%s", daemonVersion(), contract.ControlVersionLine())
}

// daemonVersion is the bare version: the stamped release version, else the
// source build's dev+<commit> (decision 7). The daemon reports it
// through GET /api/daemon, which wants the version itself rather than the
// banner around it, and the fleet carries it as its build version.
func daemonVersion() string {
	return buildinfo.Version(version)
}

// stringList collects repeatable project flags.
type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

// config holds the resolved flag/env settings.
type config struct {
	// socket is the daemon's unix listener.
	socket string
	// webListen is --web-listen as given: none when empty, "unix", an
	// absolute socket path, or a loopback host:port (D3).
	webListen string
	// webGroup shares a unix --web-listen with this group (0660).
	webGroup string
	// webIdentityHeader names the request header the operator's proxy sets the
	// signed-in person in, and webIdentityNameHeader an optional second one
	// carrying their display name ([daemon] web_identity_header,
	// web_identity_name_header; who-did-what D1).
	webIdentityHeader     string
	webIdentityNameHeader string
	// webProxySecretFile is the file holding [daemon] web_proxy_secret, the
	// value that makes the identity header trustworthy on a loopback listener
	// (D2). It is read at start-up, never taken from a request or an argument.
	webProxySecretFile string
	// previewAddr is where previews are served, on an origin of their own.
	// Empty means a free port on 127.0.0.1; "off" disables.
	previewAddr string
	// previewURL is the public origin preview links name, for a proxy that
	// publishes previews.
	previewURL string
	// projectsDir is where a project the Studio makes is put by name.
	projectsDir string
	// studioDrainControl is [daemon] studio_drain_control: whether a browser
	// may ask this daemon for, and withdraw, a durable restart. Off unless the
	// destination's own config says so.
	studioDrainControl bool
	// auditRetentionDays is [daemon] audit_retention_days: how long an audit
	// log month file is kept. Zero keeps every record (who-did-what D4).
	auditRetentionDays int
	marshalBin         string
	cwdRoot            string
	projects           []string
	workspace          string
	stateDir           string
	agentEnv           stringList
	// maxConcurrent bounds concurrent agents (0 = default 4).
	maxConcurrent int
	// maxDiskMB bounds the state directory size in MB (0 = unlimited).
	maxDiskMB int64
	// maxCloneMB bounds a single clone size in MB (0 = unlimited).
	maxCloneMB int64
	// secrets selects the secret backend: env (default), local or openbao.
	secrets         string
	secretsKeyFile  string
	baoAddr         string
	baoMount        string
	baoRoleIDFile   string
	baoSecretIDFile string
	baoCAFile       string
	// egress turns the egress proxy on (default) or off.
	egress string
	// publicURL is the externally reachable base URL, used for the links
	// in outbound notifications. Empty yields relative links.
	publicURL string
	// idleSessionTimeout is how long a project session with no viewer
	// and no run lives on in the daemon (P4 D7a); zero never
	// ends one.
	idleSessionTimeout time.Duration
	// oauthRefresh runs `<marshal-bin> daemon refresh` beside the bridge
	// (P4 D12). Off unless asked.
	oauthRefresh bool
	// tunnels runs `<marshal-bin> daemon tunnels` beside the bridge
	// (one-daemon D7).
	tunnels bool
	// studioDir is --studio-dir: the Studio's files, served at /. Empty
	// means the search beside this binary (bridge.FindStudioDir, D12).
	studioDir string
	// agentTransport is how a host agent and a project child are run: "socket"
	// (the default) serves ACP on a unix socket of its own, so the agent outlives
	// a daemon re-exec; "pipe" keeps the stdio pipes of before (fast restart, R1
	// decision 9).
	agentTransport string
}

// parseConfig resolves flags over environment variables over defaults.
// Flag values win; each env var is consulted only when its flag was
// left at the default.
func parseConfig(args []string, stderr io.Writer) (config, error) {
	fs := flag.NewFlagSet("webbridge", flag.ContinueOnError)
	fs.SetOutput(stderr)
	profile := fs.String("profile", envOr("WEBBRIDGE_PROFILE", ""), "retired: local is accepted and ignored")
	socket := fs.String("socket", envOr("WEBBRIDGE_SOCKET", ""), "unix socket to serve on")
	// The TCP listener, its bearer token and its TLS are retired (D2, D3):
	// the daemon serves a unix socket and, on request, a web listener a
	// proxy publishes. --addr and --token-file stay declared because the
	// units already installed carry them, and applyDaemonDefaults warns
	// about them; the token and TLS flags are refused there instead.
	fs.String("addr", envOr("WEBBRIDGE_ADDR", ""), "retired; ignored")
	fs.String("token-file", envOr("WEBBRIDGE_TOKEN_FILE", ""), "retired; ignored")
	fs.String("token", envOr("WEBBRIDGE_TOKEN", ""), "retired: the daemon holds no token")
	fs.String("tls-cert", envOr("WEBBRIDGE_TLS_CERT", ""), "retired: the daemon serves no TLS")
	fs.String("tls-key", envOr("WEBBRIDGE_TLS_KEY", ""), "retired: the daemon serves no TLS")
	webListen := fs.String("web-listen", envOr("WEBBRIDGE_WEB_LISTEN", ""), "the web listener: unix, an absolute socket path, or a loopback host:port (default: none)")
	webGroup := fs.String("web-group", envOr("WEBBRIDGE_WEB_GROUP", ""), "share a unix --web-listen with this group (0660)")
	// The operator's proxy identity (who-did-what D1, D2): the header the proxy
	// names the signed-in person in, an optional second one carrying their
	// display name, and the file holding the secret that makes the identity
	// header trustworthy on a loopback listener. The secret travels as a file,
	// not as a flag value, so this process's arguments do not carry it.
	webIdentityHeader := fs.String("web-identity-header", envOr("WEBBRIDGE_WEB_IDENTITY_HEADER", ""), "the request header the proxy names the signed-in person in, e.g. X-authentik-username ([daemon] web_identity_header)")
	webIdentityNameHeader := fs.String("web-identity-name-header", envOr("WEBBRIDGE_WEB_IDENTITY_NAME_HEADER", ""), "a second header carrying their display name or email ([daemon] web_identity_name_header)")
	webProxySecretFile := fs.String("web-proxy-secret-file", envOr("WEBBRIDGE_WEB_PROXY_SECRET_FILE", ""), "file holding the secret the proxy adds on a loopback listener ([daemon] web_proxy_secret)")
	previewAddr := fs.String("preview-addr", envOr("WEBBRIDGE_PREVIEW_ADDR", ""), "loopback address for previews (default: a free port on 127.0.0.1; \"off\" disables)")
	previewURL := fs.String("preview-url", envOr("WEBBRIDGE_PREVIEW_URL", ""), "the public origin preview links name, for a proxy that publishes previews")
	projectsDir := fs.String("projects-dir", envOr("WEBBRIDGE_PROJECTS_DIR", ""), "the folder a project the Studio makes is put in by name (default: ~/projects)")
	// The Studio's durable-restart actions are the destination's own opt-in
	// ([daemon] studio_drain_control), so the installed unit carries it and a
	// request forwarded from another host is decided here, by this config.
	studioDrainControlDefault, err := strconv.ParseBool(envOr("WEBBRIDGE_STUDIO_DRAIN_CONTROL", "false"))
	if err != nil {
		return config{}, fmt.Errorf("WEBBRIDGE_STUDIO_DRAIN_CONTROL: %w", err)
	}
	studioDrainControl := fs.Bool("studio-drain-control", studioDrainControlDefault, "let the Studio ask this daemon for, and withdraw, a durable restart ([daemon] studio_drain_control; default: off)")
	marshalBin := fs.String("marshal-bin", envOr("WEBBRIDGE_MARSHAL_BIN", "marshal"), "marshal binary to supervise")
	cwdRoot := fs.String("cwd-root", envOr("WEBBRIDGE_CWD_ROOT", ""), "default cwd for session list/load (defaults to the working directory)")
	var projects stringList
	fs.Var(&projects, "project", "project root to manage (repeatable)")
	workspace := fs.String("workspace", envOr("WEBBRIDGE_WORKSPACE", ""), "fleet workspace path")
	stateDir := fs.String("state-dir", envOr("WEBBRIDGE_STATE_DIR", ""), "directory for repo mirrors and agent workspaces (default: beside the daemon's socket)")
	var agentEnv stringList
	fs.Var(&agentEnv, "agent-env", "KEY=VALUE handed to every agent container (repeatable)")
	maxConcurrent := fs.Int("max-concurrent", 0, "max concurrent agents (0 = default 4)")
	maxDiskMB := fs.Int64("max-disk-mb", 0, "max state directory size in MB (0 = unlimited)")
	maxCloneMB := fs.Int64("max-clone-mb", 0, "max clone size in MB (0 = unlimited)")
	secrets := fs.String("secrets", envOr("WEBBRIDGE_SECRETS", "env"), "secret backend: env, local or openbao")
	secretsKeyFile := fs.String("secrets-key-file", envOr("WEBBRIDGE_SECRETS_KEY_FILE", ""), "32-byte key file for --secrets local (must be outside --state-dir, mode 0600)")
	baoAddr := fs.String("bao-addr", envOr("WEBBRIDGE_BAO_ADDR", ""), "OpenBao address for --secrets openbao")
	baoMount := fs.String("bao-mount", envOr("WEBBRIDGE_BAO_MOUNT", "secret"), "OpenBao KV v2 mount")
	baoRoleIDFile := fs.String("bao-role-id-file", envOr("WEBBRIDGE_BAO_ROLE_ID_FILE", ""), "file holding the AppRole role id")
	baoSecretIDFile := fs.String("bao-secret-id-file", envOr("WEBBRIDGE_BAO_SECRET_ID_FILE", ""), "file holding the AppRole secret id")
	egress := fs.String("egress", envOr("WEBBRIDGE_EGRESS", "off"), "egress proxy for agents: on or off")
	baoCAFile := fs.String("bao-ca-file", envOr("WEBBRIDGE_BAO_CA_FILE", ""), "extra CA certificate to trust for OpenBao")
	publicURL := fs.String("public-url", envOr("WEBBRIDGE_PUBLIC_URL", ""), "externally reachable base URL, used for links in outbound notifications")
	studioDir := fs.String("studio-dir", envOr("WEBBRIDGE_STUDIO_DIR", ""), "the Studio's files (default: share/marshal/studio beside or above this binary)")
	// How a host agent and a project child are run (fast restart, R1 decision
	// 9). "socket" is the default; "pipe" keeps the stdio pipes for one
	// release, for a platform that cannot run the socket transport.
	agentTransport := fs.String("agent-transport", envOr("WEBBRIDGE_AGENT_TRANSPORT", "socket"), "how host agents and project children are run: socket or pipe")
	// The relay and the joiner are retired (one-daemon D6): a remote daemon
	// is a host reached over SSH, not a bridge that dials in or is dialled.
	// --relay-join is refused; it stays declared so the refusal names the
	// flag rather than the parser's "flag provided but not defined". The
	// join flags stay declared and are accepted and ignored, because the
	// unit files already installed carry them (applyDaemonDefaults warns).
	fs.Func("relay-join", "retired: a remote daemon is a host reached over SSH", func(string) error { return nil })
	for _, f := range []string{"join", "join-name", "join-token-file", "join-ca-file"} {
		fs.String(f, "", "retired; ignored")
	}
	// The container's state volume and project mounts are retired (D5): the
	// daemon runs on the host and keeps its state in --state-dir. Both stay
	// declared, and applyDaemonDefaults refuses them by name, because an
	// installed unit or a hand-run container carries them and the parser's
	// "flag provided but not defined" names no decision.
	fs.Func("state-volume", "retired: the state dir is on the host", func(string) error { return nil })
	fs.Func("project-mount", "retired: the daemon runs on the host and reads --project", func(string) error { return nil })
	// The duration flags read their variable through envOr like the rest,
	// then hand the text to the parser: a variable that does not parse is
	// a configuration error rather than a silent fallback.
	idleTimeoutDefault, err := time.ParseDuration(envOr("WEBBRIDGE_IDLE_SESSION_TIMEOUT", "30m"))
	if err != nil {
		return config{}, fmt.Errorf("WEBBRIDGE_IDLE_SESSION_TIMEOUT: %w", err)
	}
	idleSessionTimeout := fs.Duration("idle-session-timeout", idleTimeoutDefault, "how long a project session with no viewer and no run lives on (0 never ends one)")
	// A count that does not parse is a configuration error for the same reason
	// the durations above are: a daemon that quietly kept everything, or
	// nothing, would be answering a question the operator did not ask.
	auditRetentionDefault, err := strconv.Atoi(envOr("WEBBRIDGE_AUDIT_RETENTION_DAYS", strconv.Itoa(configDefaultAuditRetentionDays)))
	if err != nil || auditRetentionDefault < 0 {
		return config{}, fmt.Errorf("WEBBRIDGE_AUDIT_RETENTION_DAYS: %q is not a count of days", envOr("WEBBRIDGE_AUDIT_RETENTION_DAYS", ""))
	}
	auditRetentionDays := fs.Int("audit-retention-days", auditRetentionDefault,
		"days an audit log month file is kept; 0 keeps every record ([daemon] audit_retention_days; default: 90)")
	// The boolean flag reads its variable the same way, before it is
	// declared: a variable that does not parse is a configuration error.
	oauthRefreshDefault, err := strconv.ParseBool(envOr("WEBBRIDGE_OAUTH_REFRESH", "false"))
	if err != nil {
		return config{}, fmt.Errorf("WEBBRIDGE_OAUTH_REFRESH: %w", err)
	}
	oauthRefresh := fs.Bool("oauth-refresh", oauthRefreshDefault, "run <marshal-bin> daemon refresh alongside the bridge")
	// The tunnels helper's variable is read the same way (one-daemon D7).
	tunnelsDefault, err := strconv.ParseBool(envOr("WEBBRIDGE_TUNNELS", "false"))
	if err != nil {
		return config{}, fmt.Errorf("WEBBRIDGE_TUNNELS: %w", err)
	}
	tunnels := fs.Bool("tunnels", tunnelsDefault, "run <marshal-bin> daemon tunnels alongside the bridge")
	// A retired container flag with no value dies in the parser's "flag needs
	// an argument", which names no decision, before the D5 refusal below can
	// see it. Refuse that shape here, so `--state-volume` bare reaches the D5
	// refusal like `--state-volume VALUE` does through given().
	for _, name := range []string{"state-volume", "project-mount"} {
		if flagGivenBare(args, name) {
			return config{}, errRetiredContainerFlag(name)
		}
	}
	if err := fs.Parse(args); err != nil {
		return config{}, err
	}
	if fs.NArg() > 0 {
		return config{}, fmt.Errorf("unknown argument %q", fs.Arg(0))
	}
	cfg := config{socket: *socket, webListen: *webListen, webGroup: *webGroup, webIdentityHeader: *webIdentityHeader, webIdentityNameHeader: *webIdentityNameHeader, webProxySecretFile: *webProxySecretFile, previewAddr: *previewAddr, previewURL: *previewURL, projectsDir: *projectsDir, studioDrainControl: *studioDrainControl, auditRetentionDays: *auditRetentionDays, marshalBin: *marshalBin, cwdRoot: *cwdRoot, projects: projects, workspace: *workspace, stateDir: *stateDir, agentEnv: agentEnv, maxConcurrent: *maxConcurrent, maxDiskMB: *maxDiskMB, maxCloneMB: *maxCloneMB,
		secrets: *secrets, secretsKeyFile: *secretsKeyFile, baoAddr: *baoAddr, baoMount: *baoMount,
		baoRoleIDFile: *baoRoleIDFile, baoSecretIDFile: *baoSecretIDFile, baoCAFile: *baoCAFile, egress: *egress, publicURL: *publicURL,
		idleSessionTimeout: *idleSessionTimeout, oauthRefresh: *oauthRefresh, tunnels: *tunnels, studioDir: *studioDir,
		agentTransport: *agentTransport}
	given := givenFrom(fs)
	if err := applyDaemonDefaults(&cfg, given, *profile); err != nil {
		return config{}, err
	}
	// The web listener's syntax, and the pairing of its settings, are the
	// bridge's to judge (D3), so parseConfig names no rule the listener
	// repeats. --web-group on its own names a listener that is not there.
	if cfg.webGroup != "" && cfg.webListen == "" {
		return config{}, fmt.Errorf("--web-group needs --web-listen")
	}
	if cfg.webListen != "" {
		if _, err := bridge.ParseWebListen(cfg.webListen, cfg.webGroup, cfg.socket); err != nil {
			return config{}, err
		}
	}
	// Previews are a loopback origin of their own; "off" disables them.
	if cfg.previewAddr != "" && cfg.previewAddr != "off" {
		if err := bridge.CheckLoopback("--preview-addr", cfg.previewAddr); err != nil {
			return config{}, err
		}
	}
	// A public preview origin is what a proxy publishes, so it carries no
	// path, query or fragment of its own.
	if cfg.previewURL != "" {
		if err := bridge.CheckPreviewURL(cfg.previewURL); err != nil {
			return config{}, err
		}
	}
	// A given Studio directory must be one: the daemon serves these files at
	// /, so a path with no index.html is a mistake to name now rather than to
	// answer 503 over later.
	if cfg.studioDir != "" {
		info, err := os.Stat(filepath.Join(cfg.studioDir, "index.html"))
		if err != nil || !info.Mode().IsRegular() {
			return config{}, fmt.Errorf("--studio-dir %s: no index.html there; that directory must hold the Studio's files", cfg.studioDir)
		}
	}
	if cfg.egress != "on" && cfg.egress != "off" {
		return config{}, fmt.Errorf("--egress %q: expected on or off", cfg.egress)
	}
	switch cfg.secrets {
	case "env":
	case "local":
		if cfg.secretsKeyFile == "" {
			return config{}, fmt.Errorf("--secrets local needs --secrets-key-file")
		}
	case "openbao":
		if cfg.baoAddr == "" || cfg.baoRoleIDFile == "" || cfg.baoSecretIDFile == "" {
			return config{}, fmt.Errorf("--secrets openbao needs --bao-addr, --bao-role-id-file and --bao-secret-id-file")
		}
	default:
		return config{}, fmt.Errorf("--secrets %q: expected env, local or openbao", cfg.secrets)
	}
	return cfg, nil
}

// givenSettings records which flags the command line set, so a setting
// is told apart from its default. Whether a variable was set is
// consulted per setting, from the environment.
type givenSettings struct {
	flags map[string]bool
}

// givenFrom collects the flags present in args. It must run after the
// flag set parses: Visit reports only flags actually given.
func givenFrom(fs *flag.FlagSet) givenSettings {
	g := givenSettings{flags: make(map[string]bool)}
	fs.Visit(func(f *flag.Flag) { g.flags[f.Name] = true })
	return g
}

// flagGivenBare reports whether args carry the flag with no value at all —
// the shape the parser refuses with "flag needs an argument", before any
// decision can be named. A valued occurrence ("--flag=V", "--flag V") is
// left to given(), which sees it after the parse.
func flagGivenBare(args []string, name string) bool {
	for _, arg := range args {
		if arg == "--" {
			return false
		}
		if arg == "-"+name || arg == "--"+name {
			return true
		}
	}
	return false
}

// errRetiredContainerFlag is the D5 refusal, kept in one place so a bare
// flag (refused before the parser) and a valued one or its variable
// (refused by applyDaemonDefaults) name the same decision.
func errRetiredContainerFlag(name string) error {
	return fmt.Errorf("--%s is retired: the daemon runs on the host and keeps its state in --state-dir; a server is a Linux machine with marshal daemon install (docs/one-daemon/design.md D5)", name)
}

// given reports whether a setting reached the command line or its
// variable is set to something. A setting with no variable at all
// reports only its flag. An empty variable means unset, as envOr
// treats it: os.Getenv cannot tell unset from set-and-blank, and this
// file has always read them the same way.
func (g givenSettings) given(flagName, env string) bool {
	if g.flags[flagName] {
		return true
	}
	return env != "" && os.Getenv(env) != ""
}

// set is given plus "and not empty": an empty value means unset, as
// envOr treats it, so an explicitly blank flag falls back to the
// default rather than selecting nothing.
func (g givenSettings) set(flagName, env, value string) bool {
	return value != "" && g.given(flagName, env)
}

// applyDaemonDefaults validates the retired --profile and applies the one
// daemon's defaults and refusals. Every webbridge is the daemon
// (docs/one-daemon/design.md), so these settings always apply.
func applyDaemonDefaults(cfg *config, given givenSettings, profile string) error {
	// --profile is retired. "local", or no flag at all, is this daemon, and
	// saying so is worth a warning; any other value asked for a bridge that
	// no longer exists.
	switch profile {
	case "", "local":
		if given.given("profile", "WEBBRIDGE_PROFILE") {
			slog.Default().Warn("webbridge: --profile is retired; the flag is ignored")
		}
	default:
		return fmt.Errorf("--profile %q: the server profile is retired; every webbridge is the daemon (docs/one-daemon/design.md)", profile)
	}

	// --relay-join is retired: a remote daemon is a host reached over SSH,
	// not a bridge that dials in and is reversed onto (D6). It is refused
	// rather than ignored, because a unit that carries it asked for a
	// listener that no longer exists.
	if given.given("relay-join", "WEBBRIDGE_RELAY_JOIN") {
		return fmt.Errorf("--relay-join is retired: a remote daemon is a host reached over SSH (marshal fleet add; docs/one-daemon/design.md D6)")
	}

	// The TCP listener's token and TLS are retired with it (D2, D3): the
	// daemon holds no token and serves no TLS, and a proxy in front of
	// --web-listen is where a certificate belongs. These are refused, not
	// ignored: a unit that carries one asked for a secret or a
	// certificate this daemon no longer has.
	for _, f := range []struct{ flag, env string }{
		{"token", "WEBBRIDGE_TOKEN"},
		{"tls-cert", "WEBBRIDGE_TLS_CERT"},
		{"tls-key", "WEBBRIDGE_TLS_KEY"},
	} {
		if given.given(f.flag, f.env) {
			return fmt.Errorf("--%s is retired: the daemon holds no token and serves no TLS; put a proxy in front of --web-listen (docs/one-daemon/design.md D2, D3)", f.flag)
		}
	}

	// The container's state volume and project mounts are retired (D5): the
	// daemon runs on the host, so there is no volume to mount and no mount
	// to hand an agent. Refused rather than ignored, because a unit that
	// carries one asked for a container this daemon no longer starts.
	for _, f := range []struct{ flag, env string }{
		{"state-volume", "WEBBRIDGE_STATE_VOLUME"},
		{"project-mount", ""},
	} {
		if given.given(f.flag, f.env) {
			return errRetiredContainerFlag(f.flag)
		}
	}

	// --addr and --token-file retired with the TCP listener, but are
	// accepted and ignored for the same reason as the join flags: the
	// units already installed carry them. They join the one warning.
	var retired []string
	for _, f := range []struct{ flag, env string }{
		{"join", "WEBBRIDGE_JOIN"},
		{"join-name", "WEBBRIDGE_JOIN_NAME"},
		{"join-token-file", "WEBBRIDGE_JOIN_TOKEN_FILE"},
		{"join-ca-file", "WEBBRIDGE_JOIN_CA_FILE"},
		{"addr", "WEBBRIDGE_ADDR"},
		{"token-file", "WEBBRIDGE_TOKEN_FILE"},
	} {
		if given.given(f.flag, f.env) {
			retired = append(retired, "--"+f.flag)
		}
	}
	if len(retired) > 0 {
		slog.Default().Warn("webbridge: " + strings.Join(retired, ", ") +
			" are retired and ignored; run marshal daemon install to rewrite the unit")
	}

	if cfg.idleSessionTimeout < 0 {
		return fmt.Errorf("--idle-session-timeout %s: a session timeout cannot be negative", cfg.idleSessionTimeout)
	}
	// The transport is one of two values, and a typo must not silently decide
	// which one runs (fast restart, R1 decision 9).
	switch cfg.agentTransport {
	case "", "socket", "pipe":
	default:
		return fmt.Errorf("--agent-transport %q: it is %q or %q", cfg.agentTransport, "socket", "pipe")
	}

	// The daemon's defaults, each applying only when its flag and its
	// variable are both unset.
	dir, err := bridge.DefaultDaemonDir()
	if err != nil {
		return err
	}
	if !given.set("socket", "WEBBRIDGE_SOCKET", cfg.socket) {
		cfg.socket = filepath.Join(dir, "marshal.sock")
	}
	if !given.set("state-dir", "WEBBRIDGE_STATE_DIR", cfg.stateDir) {
		cfg.stateDir = filepath.Join(dir, "state")
	}
	if !given.set("workspace", "WEBBRIDGE_WORKSPACE", cfg.workspace) {
		cfg.workspace = filepath.Join(dir, "fleet.json")
	}
	return nil
}

// buildSecretProvider constructs the backend the flags select.
func buildSecretProvider(cfg config) (bridge.SecretProvider, error) {
	switch cfg.secrets {
	case "local":
		return bridge.NewLocalProvider(cfg.stateDir, cfg.secretsKeyFile)
	case "openbao":
		return bridge.NewBaoProvider(cfg.baoAddr, cfg.baoMount, cfg.baoRoleIDFile, cfg.baoSecretIDFile, cfg.baoCAFile)
	default:
		return bridge.NewEnvProvider(), nil
	}
}

// runSubcommand handles "webbridge print-env", "webbridge egress" and
// "webbridge secrets init-key FILE". It reports whether args named a
// subcommand.
func runSubcommand(ctx context.Context, args []string, stdout io.Writer) (bool, error) {
	if len(args) >= 1 && args[0] == "print-env" {
		if len(args) != 1 {
			return true, fmt.Errorf("usage: webbridge print-env")
		}
		// The environment goes to stdout and nothing else does: the login
		// shell parses everything this process prints (P4 D7).
		return true, bridge.WriteEnv(stdout, os.Environ())
	}
	if len(args) >= 1 && args[0] == "egress" {
		fs := flag.NewFlagSet("webbridge egress", flag.ContinueOnError)
		listen := fs.String("listen", ":3128", "proxy listen address")
		previewListen := fs.String("preview-listen", "", "preview listener address (empty disables previews)")
		control := fs.String("control", "", "bridge control address (unix:///path)")
		if err := fs.Parse(args[1:]); err != nil {
			return true, err
		}
		if *control == "" || fs.NArg() > 0 {
			return true, fmt.Errorf("usage: webbridge egress --listen ADDR --control unix:///PATH")
		}
		sigCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
		return true, bridge.ServeEgress(sigCtx, *listen, *previewListen, *control)
	}
	if len(args) >= 1 && args[0] == "secrets" {
		if len(args) != 3 || args[1] != "init-key" {
			return true, fmt.Errorf("usage: webbridge secrets init-key FILE")
		}
		if err := bridge.GenerateKeyFile(args[2]); err != nil {
			return true, err
		}
		fmt.Fprintf(stdout, "wrote 32-byte key to %s (mode 0600); keep it outside the state dir\n", args[2])
		return true, nil
	}
	return false, nil
}

// localProjectEnv is the daemon's project environment resolver: project
// children print their environment by re-running this binary with "print-env"
// (P4 D7). Symlinks are resolved, so a login shell that starts elsewhere still
// reaches the binary.
func localProjectEnv() (*bridge.ProjectEnv, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("find the webbridge binary: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return bridge.NewProjectEnv([]string{exe, "print-env"}), nil
}

// askpassResponse answers one git credential prompt. Git asks for a
// username and a password separately, so the prompt text selects which
// value to return.
func askpassResponse(prompt string) string {
	if strings.HasPrefix(strings.ToLower(prompt), "username") {
		if u := os.Getenv("MARSHAL_ASKPASS_USER"); u != "" {
			return u
		}
		return "x-access-token"
	}
	return os.Getenv("MARSHAL_ASKPASS_SECRET")
}

// envOr returns the environment variable's value when set and
// non-empty, else def. An explicitly empty variable means "unset".
//
// This is intentional: os.Getenv returns "" for both unset and
// empty-set variables, so we treat them identically. This means a
// user cannot override a default with an empty string — they must
// either set a non-empty value or unset the variable. This prevents
// accidental empty-string overrides (e.g. from a misconfigured
// .env file) from silently clearing a default.
func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

// workerTmpBaseEnv points the workers' short temp root at another folder. The
// daemon leaves it unset and uses /var/tmp; the package's tests set it to a
// temp folder of their own, so a test run never writes into the host's
// /var/tmp. It is a MARSHAL_ variable rather than WEBBRIDGE_ so a daemon copy
// a test starts — whose environment drops the WEBBRIDGE_ config variables —
// keeps the test's folder too.
const workerTmpBaseEnv = "MARSHAL_WORKER_TMP_BASE"

// workerTmpBase is the folder the workers' short temp roots are made under:
// /var/tmp, or workerTmpBaseEnv when it is set.
func workerTmpBase() string {
	return envOr(workerTmpBaseEnv, "/var/tmp")
}

// errReexec is run's answer when the daemon is to re-execute itself (decision
// 2). argv is the arguments the new process is started with — the installed
// unit's, when they can be used (R9) — and nil keeps the arguments this
// process was started with.
type errReexec struct {
	path string
	argv []string
}

func (e *errReexec) Error() string { return e.path + ": re-execute requested" }

// errActivate is run's answer when a committed activation hands this process to
// the instance's stable launch entry point instead of to the build it was
// started from.
type errActivate struct{ entry daemon.LaunchEntry }

func (e *errActivate) Error() string { return e.entry.Argv()[0] + ": activation requested" }

// The seams a test replaces.
var ownExecutable = os.Executable
var execSelf = syscall.Exec

// activationGateHold, when set, runs after a gated start's socket answers and
// before it records readiness. It is a test seam: the crash-point fixture holds
// a start there so it can die at exactly that point. Production leaves it nil.
var activationGateHold func()

// ---------------------------------------------------------------------------
// the instance's admission decision, restored before anything dispatches
// ---------------------------------------------------------------------------

// socketReadyTimeout bounds how long a gated start waits for its own listener to
// answer before it refuses to report readiness.
const socketReadyTimeout = 10 * time.Second

// configDefaultAuditRetentionDays is how long an audit log month file is kept
// when neither the unit's flag nor its variable says otherwise. It is the one
// default config.DefaultAuditRetentionDays gives an operator
// ([daemon] audit_retention_days, who-did-what D4), imported rather than
// restated so the two cannot drift.
const configDefaultAuditRetentionDays = appconfig.DefaultAuditRetentionDays

// bootIDBytes is the entropy in one process generation's identity: an activation
// is reported ready by a later generation than the one that recorded it, and a
// 128-bit value cannot collide with the predecessor's.
const bootIDBytes = 16

// startupAdmission is the instance's durable admission decision, read before the
// Factory is opened, a worker is started or a handler that changes work
// ownership is published.
//
// A committed activation (`activating`) holds admission closed until this
// process has verified that it is the bytes the operation validated, reconciled
// the retained work and recorded `active`. Nothing here decides an activation:
// the coordinator owns that barrier, and this is the readiness report that
// closes it (docs/daemon/durable-restart-drain.md, "Durability and failed
// activation").
type startupAdmission struct {
	store  *drainstate.Store
	rec    drainstate.Record
	bootID string
}

// pending reports whether an activation holds admission closed through this
// start.
func (a *startupAdmission) pending() bool {
	return a != nil && a.rec.Phase == drainstate.PhaseActivating
}

// loadStartupAdmission reads the instance's drain record, and refuses a record
// this build cannot interpret: damage is never absence, so a start that cannot
// read the decision does not serve on a guess.
//
// bootID is this process generation's identity, minted once per start and shared
// with the drain coordinator so the readiness report an activation is closed with
// and every transition the coordinator commits name the same generation.
func loadStartupAdmission(cfg config, bootID string) (*startupAdmission, error) {
	store, rec, err := readDrainRecord(cfg.stateDir)
	switch {
	case errors.Is(err, errNoDrainRecord):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("webbridge: the drain record in %s needs recovery before the daemon can serve: %w; "+
			"inspect it, then select a verified pair with `marshal daemon recover --drain ID --target PAIR_ID`", cfg.stateDir, err)
	}
	return &startupAdmission{store: store, rec: rec, bootID: bootID}, nil
}

// errNoDrainRecord is the absence of a decision: the instance has no identity,
// or has never recorded a drain.
var errNoDrainRecord = errors.New("webbridge: no drain record")

// readDrainRecord reads the instance's record from its private state. A state
// directory with no instance identity cannot name one, so it has no record.
func readDrainRecord(stateDir string) (*drainstate.Store, drainstate.Record, error) {
	id, err := readDrainInstanceID(stateDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, drainstate.Record{}, errNoDrainRecord
	}
	if err != nil {
		return nil, drainstate.Record{}, err
	}
	store := drainstate.New(stateDir, id)
	rec, err := store.Load()
	if errors.Is(err, drainstate.ErrNoRecord) {
		return store, drainstate.Record{}, errNoDrainRecord
	}
	if err != nil {
		return store, drainstate.Record{}, err
	}
	return store, rec, nil
}

// readDrainInstanceID reads the identity the bridge minted in this state
// directory. An unreadable or blank one is a fault rather than an absence:
// minting a second identity over it would orphan every record the first named.
func readDrainInstanceID(stateDir string) (string, error) {
	path := filepath.Join(stateDir, "instance-id")
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(data))
	if id == "" {
		return "", fmt.Errorf("webbridge: %s holds no instance identity", path)
	}
	return id, nil
}

// readWebProxySecret reads [daemon] web_proxy_secret from its file: the value
// the proxy adds in the identity secret header, which is what makes the
// identity header trustworthy on a loopback listener (who-did-what D2).
//
// It is a credential, so it travels as a file rather than as an argument, and a
// file group or other can read is refused: a secret every process on the
// machine could read does not distinguish the proxy from anything else that can
// reach the port.
func readWebProxySecret(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("webbridge: read --web-proxy-secret-file %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("webbridge: --web-proxy-secret-file %s is not a regular file", path)
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		return "", fmt.Errorf("webbridge: --web-proxy-secret-file %s has mode %04o; it must be 0600: chmod 600 %s", path, perm, path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("webbridge: read --web-proxy-secret-file %s: %w", path, err)
	}
	secret := strings.TrimSpace(string(raw))
	if secret == "" {
		return "", fmt.Errorf("webbridge: --web-proxy-secret-file %s holds no secret", path)
	}
	return secret, nil
}

// newBootID mints this process generation's identity.
func newBootID() (string, error) {
	var b [bootIDBytes]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("webbridge: generate this process generation's identity: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// verifyActivation refuses an activation this process cannot be the readiness
// report for.
//
// The requested bytes must be the ones running: both halves of the pair are
// checked against the digests the operation recorded, so a build that replaced
// either at its installed path is a different target rather than a silent
// success. The report also has to come from a later process generation than the
// one that recorded the intent, which is what makes a restart, rather than a
// retry inside the same process, the thing that reports readiness.
func (a *startupAdmission) verifyActivation(own, marshalBin string) error {
	if !a.pending() {
		return nil
	}
	if a.rec.Target.ID == "" {
		return fmt.Errorf("webbridge: the drain record holds an activation with no target pair; %s", a.remedy())
	}
	if a.rec.SourceBootID != "" && a.rec.SourceBootID == a.bootID {
		return fmt.Errorf("webbridge: this process generation (%s) owns the activation it is reporting ready; %s", a.bootID, a.remedy())
	}
	if err := drainstate.VerifyInstalled(own, a.rec.Target.Digest); err != nil {
		return fmt.Errorf("webbridge: the activation of pair %s cannot be reported ready by %s: %w; %s",
			a.rec.Target.ID, own, err, a.remedy())
	}
	if err := drainstate.VerifyInstalled(marshalBin, a.rec.Target.HostDigest); err != nil {
		return fmt.Errorf("webbridge: the activation of pair %s cannot be reported ready: it does not have that pair's host marshal: %w; %s",
			a.rec.Target.ID, err, a.remedy())
	}
	return nil
}

// commitActive records the readiness report: `active` for the pair, written by
// this process generation, before any queued work is released.
//
// It is persisted ahead of reopening dispatch on purpose. A crash between the
// two leaves a record that says the pair is active, so the next start releases
// the queued work once, whereas the opposite order would release it and then
// lose the record of having done so.
func (a *startupAdmission) commitActive() error {
	return a.commitActiveBy("")
}

// runsTarget reports whether this start is already the pair a waiting operation
// asked for, without any activation having handed it over: the operation is
// still installing, draining or held at target_changed, and the executables this
// process runs are exactly the two the record's target names, verified by digest.
//
// That is a start somebody else caused — a service-manager restart, an
// operator's own command — that landed on the requested build. The drain has
// nothing left to wait for: the build it was waiting to install is the build that
// is running, and the restart it would have decided has already happened
// ("A different process generation running the requested build reconciles
// retained work, records `active` and opens admission"). It is not a drain
// activation, and the record says so.
//
// A start on any other build is not this: it keeps the rules it always had, and
// the operation goes on waiting for its own target.
func (a *startupAdmission) runsTarget(own, marshalBin string) bool {
	if a == nil {
		return false
	}
	switch a.rec.Phase {
	case drainstate.PhaseInstalling, drainstate.PhaseDraining, drainstate.PhaseTargetChanged:
	default:
		return false
	}
	target := a.rec.Target
	if target.ID == "" || target.Digest == "" || target.HostDigest == "" {
		return false
	}
	return drainstate.VerifyInstalled(own, target.Digest) == nil &&
		drainstate.VerifyInstalled(marshalBin, target.HostDigest) == nil
}

// commitActiveBy is commitActive for the report a start makes, naming how the
// pair came to be running when it was not the drain's own activation.
func (a *startupAdmission) commitActiveBy(reachedBy string) error {
	next := a.rec
	next.Phase = drainstate.PhaseActive
	next.SourceBootID = a.bootID
	next.Error = ""
	next.ReachedBy = reachedBy
	next.UpdatedAt = time.Now().UTC()
	if next.ActivatedAt.IsZero() {
		// The wait ended when this process came up on the requested pair, whichever
		// way it got there: a drain's own activation records this on its
		// `activating` commit, and a start somebody else caused records it here.
		next.ActivatedAt = next.UpdatedAt
	}
	if err := a.store.CompareAndSave(a.rec.Revision, next); err != nil {
		return fmt.Errorf("webbridge: record the activation of pair %s as active: %w; admission stays closed; %s",
			a.rec.Target.ID, err, a.remedy())
	}
	next.Revision = a.rec.Revision + 1
	a.rec = next
	return nil
}

// remedy is the named remediation for an activation that cannot be reported
// ready: the operator selects a verified pair, which is the only way back.
func (a *startupAdmission) remedy() string {
	drainID := a.rec.RequestID
	if drainID == "" {
		drainID = "ID"
	}
	return "inspect the service log, then select a verified pair: marshal daemon recover --drain " + drainID + " --target PAIR_ID"
}

// recordRunning is what a generation that has reported readiness leaves behind:
// the catalog names its pair as the one running, and the generations nothing
// needs any more are removed. Staging never removes one, because only a
// generation that is serving proves the one before it is no longer the way back
// that matters; until then both stay.
//
// What stays is the catalog's selection, the pair it replaced and the pair it
// records as active, plus the record's own target and previous pair (the one this
// start replaced, which a recovery returns to) and the generation this process
// was launched from. Both steps are best effort: a daemon that is already serving
// does not stop for storage hygiene.
func (a *startupAdmission) recordRunning(stateDir string) {
	keep := []string{a.rec.Target.ID, a.rec.Previous.ID}
	if own, err := ownExecutable(); err == nil {
		if pair, ok := drainstate.PairOfExecutable(stateDir, own); ok {
			keep = append(keep, pair.ID)
		}
	}
	if err := drainstate.SetActive(stateDir, a.rec.Target); err != nil {
		slog.Default().Warn("webbridge: record the running generation", "pair", a.rec.Target.ID, "err", err)
		// An unrecorded generation is not one retention may assume is unneeded.
		return
	}
	if err := drainstate.PruneGenerations(stateDir, keep...); err != nil {
		slog.Default().Warn("webbridge: prune superseded generations", "err", err)
	}
}

// awaitSocketServing waits until the daemon's own listener answers. It is the
// readiness evidence itself: an activation is committed once the requested bytes
// are serving, not once they have decided to.
func awaitSocketServing(socket string) error {
	client := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", socket)
			},
		},
	}
	defer client.CloseIdleConnections()
	deadline := time.Now().Add(socketReadyTimeout)
	var last error
	for time.Now().Before(deadline) {
		resp, err := client.Get("http://daemon/api/daemon")
		if err == nil {
			_, cerr := io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if cerr == nil && resp.StatusCode == http.StatusOK {
				return nil
			}
			last = fmt.Errorf("GET /api/daemon answered %d", resp.StatusCode)
		} else {
			last = err
		}
		time.Sleep(20 * time.Millisecond)
	}
	return fmt.Errorf("webbridge: %s did not answer within %s, so the activation cannot report readiness: %w",
		socket, socketReadyTimeout, last)
}

// activationEntry is the launch a committed activation hands this process to:
// the instance's stable launcher, started with its private state and the
// candidate's own arguments.
//
// The launcher is the only thing that may choose the generation, because it is
// outside the pair being replaced. A committed activation with no launcher
// installed is therefore refused rather than executed here: this build's bytes
// are not the ones the operation validated.
func activationEntry(cfg config, args []string, studioDir string) (daemon.LaunchEntry, bool, error) {
	_, rec, err := readDrainRecord(cfg.stateDir)
	switch {
	case errors.Is(err, errNoDrainRecord):
		return daemon.LaunchEntry{}, false, nil
	case err != nil:
		return daemon.LaunchEntry{}, false, fmt.Errorf("webbridge: the drain record in %s needs recovery: %w; "+
			"inspect it, then select a verified pair with `marshal daemon recover --drain ID --target PAIR_ID`", cfg.stateDir, err)
	}
	if rec.Phase != drainstate.PhaseActivating {
		// A pair that already reported readiness, and one that has not been
		// committed, are ordinary starts: the daemon re-executes the build it
		// was started from, exactly as it did before generations existed.
		return daemon.LaunchEntry{}, false, nil
	}
	dir := filepath.Dir(cfg.socket)
	launcher := daemon.LauncherPath(dir)
	if info, serr := os.Stat(launcher); serr != nil || info.Mode().Perm()&0o111 == 0 {
		return daemon.LaunchEntry{}, false, fmt.Errorf("webbridge: the activation of pair %s cannot be handed to its stable launcher: %s is not an installed program; "+
			"install the managed entry point with `marshal daemon install --adopt-generation`, or select another pair with `marshal daemon recover --drain %s --target PAIR_ID`",
			rec.Target.ID, launcher, rec.RequestID)
	}
	own, err := ownExecutable()
	if err != nil {
		return daemon.LaunchEntry{}, false, fmt.Errorf("webbridge: the activation cannot name the program it retires: %w", err)
	}
	// The unit's arguments win when they can be used (R9): a flag an operator
	// changed there then applies at this activation, with no service-manager
	// restart that would end every agent. Everything the restart itself owns —
	// the Studio this daemon pinned, and the pair's host marshal — is set below
	// and by the launcher, as it always was.
	serviceArgs := append([]string{own}, args...)
	if installed, ierr := installedServiceArgs(dir); ierr != nil {
		slog.Default().Warn("webbridge: the activation keeps the arguments this daemon was started with", "reason", ierr)
	} else {
		serviceArgs = installed
	}
	entry := daemon.LaunchEntry{
		Dir:      dir,
		StateDir: cfg.stateDir,
		Log:      filepath.Join(dir, "webbridge.log"),
		Args:     serviceArgs,
	}
	return daemon.ActivationEntry(entry, studioDir), true, nil
}

// installedServiceArgs answers the service arguments the instance's installed
// unit passes webbridge, when a restart can use them (R9 decisions 1-3).
//
// The unit is read from the daemon's own directory, so this process does not
// have to know which instance it was installed as, and the arguments are
// checked against this build's own flag set before a restart commits to them: a
// typo in the unit cannot take the daemon down at the next deploy. An error
// means the restart keeps the arguments it already has, and says why.
func installedServiceArgs(dir string) ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("no home directory to read the installed unit from: %w", err)
	}
	args, err := daemon.InstalledServiceArgs(runtime.GOOS, home, dir)
	if err != nil {
		return nil, err
	}
	// The first argument is the program; the flags start after it.
	if _, perr := parseConfig(args[1:], io.Discard); perr != nil {
		return nil, fmt.Errorf("the unit's arguments are not ones this build accepts: %w", perr)
	}
	return args, nil
}

// reexecArgs is the argv a re-exec runs: the installed unit's service arguments
// with the build being executed in place of the unit's webbridge and the
// running pair's host marshal kept (R9 decision 1). A re-exec does not go
// through the launcher, which is what rewrites --marshal-bin for an activation,
// so the pair this daemon is running is the one it keeps supervising.
//
// nil means the unit cannot be used, and the restart keeps this process's own
// arguments (decision 2).
func reexecArgs(cfg config, path, studioDir string) []string {
	installed, err := installedServiceArgs(filepath.Dir(cfg.socket))
	if err != nil {
		slog.Default().Warn("webbridge: the restart keeps the arguments this daemon was started with", "reason", err)
		return nil
	}
	argv := daemon.PinStudioDir(append([]string{path}, installed[1:]...), studioDir)
	return withMarshalBin(argv, cfg.marshalBin)
}

// withMarshalBin is argv with --marshal-bin set to bin, replacing the value the
// installed unit carries or adding the flag when it has none.
func withMarshalBin(argv []string, bin string) []string {
	out := append([]string(nil), argv...)
	found := false
	for i := 1; i < len(out); i++ {
		switch {
		case out[i] == "--marshal-bin" && i+1 < len(out):
			out[i+1], found = bin, true
			i++
		case strings.HasPrefix(out[i], "--marshal-bin="):
			out[i], found = "--marshal-bin="+bin, true
		}
	}
	if !found {
		out = append(out, "--marshal-bin", bin)
	}
	return out
}

// verifyRestartDecision refuses a restart the fleet decided on when it is not the
// activation this instance recorded. Only the coordinator emits the one-shot
// decision, and the durable record is what the hand-over executes: a decision
// naming another operation, another pair, or nothing at all is stale, and
// executing it would launch a generation nobody asked for. Admission stays where
// the record has it.
func verifyRestartDecision(stateDir string, sr bridge.SelfRestart) error {
	if sr.DrainID == "" {
		// A plain restart, or an explicit force request that walked over a drain:
		// no operation decided this one, so there is nothing to confirm.
		return nil
	}
	_, rec, err := readDrainRecord(stateDir)
	if errors.Is(err, errNoDrainRecord) {
		return fmt.Errorf("webbridge: the restart decision %s for pair %s is not recorded in %s; admission stays closed",
			sr.DrainID, sr.Target, stateDir)
	}
	if err != nil {
		return fmt.Errorf("webbridge: the restart decision %s for pair %s cannot be confirmed: %w; admission stays closed",
			sr.DrainID, sr.Target, err)
	}
	if rec.Phase != drainstate.PhaseActivating || rec.RequestID != sr.DrainID ||
		(sr.Target != "" && rec.Target.ID != sr.Target) {
		return fmt.Errorf("webbridge: the restart decision %s for pair %s is not the activation %s records (phase %q, operation %q, pair %q); admission stays closed",
			sr.DrainID, sr.Target, stateDir, rec.Phase, rec.RequestID, rec.Target.ID)
	}
	return nil
}

// testAsBinaryEnv makes the test binary run as webbridge (TestMain).
const testAsBinaryEnv = "WEBBRIDGE_TEST_AS_BINARY"

func main() {
	// Drop libmalloc's debugging knobs before any child is spawned. The
	// bridge hands os.Environ() to every `marshal acp` child it supervises
	// (fleet.go, transport.go), so an inherited knob would make each child
	// print a diagnostic line to stderr — one per agent — and corrupt the
	// terminal a TUI is drawing on. Scrubbing here covers those children
	// even when the supervised binary predates the same fix in
	// cmd/marshal. See internal/procenv.
	procenv.ScrubMallocDebugEnv()
	// This process may be a later generation of the same daemon (decision 2): a
	// re-exec keeps the process ID, so the children the previous image started
	// are still this process's children, while the os/exec handles that would
	// have waited for them died with that image. Reap them here, before this
	// start begins a child of its own, so none of them stays a zombie for the
	// rest of the daemon's life.
	startInheritedReaper()
	err := run(context.Background(), os.Args[1:], os.Stdout, os.Stderr)
	if err == nil {
		return
	}
	// A committed activation is handed to the stable launch entry point: it
	// consumes the one launch attempt and executes the verified pair, so this
	// build never decides a generation. Exec only returns on failure, and then
	// there is no daemon left to keep serving.
	if activate, ok := err.(*errActivate); ok {
		argv := activate.entry.Argv()
		// The launcher execs the verified pair in this process, so the children
		// this image started travel all the way to the image that replaces it.
		if xerr := execSelf(argv[0], argv, handOverChildren(os.Environ())); xerr != nil {
			fmt.Fprintf(os.Stderr, "webbridge: activate through %s: %v\n", argv[0], xerr)
			os.Exit(1)
		}
		return
	}
	// A daemon that decided to restart replaces this process image with the
	// new build — same environment — so its listeners, its workspace and its
	// state carry over unchanged (decision 2). It runs the arguments the
	// installed unit holds when they could be read (R9), and this process's own
	// otherwise. Exec only returns on failure, and then there is no daemon left
	// to keep serving.
	if reexec, ok := err.(*errReexec); ok {
		argv := reexec.argv
		if argv == nil {
			argv = os.Args
		}
		if xerr := execSelf(reexec.path, argv, handOverChildren(os.Environ())); xerr != nil {
			fmt.Fprintf(os.Stderr, "webbridge: re-execute %s: %v\n", reexec.path, xerr)
			os.Exit(1)
		}
		return
	}
	fmt.Fprintf(os.Stderr, "webbridge: %v\n", err)
	os.Exit(1)
}

// factoryEffectsFactory and factoryRecoveryFunc are instance-scoped seams.
// Production supplies the real Factory effects and recovery; a test supplies a
// blocked observer or an injected controller-boundary failure.
type factoryEffectsFactory func(fleet *bridge.Fleet) bridge.FactoryEffects
type factoryRecoveryFunc func(controller *bridge.FactoryController, ctx context.Context) error

// startupRecoveryBody is the local gate's answer while Factory reconciliation
// holds the daemon. It matches the bridge's startup barrier contract.
const startupRecoveryBody = `{"code":"daemon_recovering","error":"the daemon is recovering Factory work; try again shortly"}`

func writeStartupRecovery(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Retry-After", "1")
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = io.WriteString(w, startupRecoveryBody)
}

// run is the production entry point: it supplies the real Factory seams and
// delegates to the same internal runner the startup tests drive.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	return runWithFactoryRecovery(ctx, args, stdout, stderr,
		func(fleet *bridge.Fleet) bridge.FactoryEffects { return bridge.NewFactoryEffects(fleet) },
		(*bridge.FactoryController).Recover)
}

func runWithFactoryRecovery(ctx context.Context, args []string, stdout, stderr io.Writer,
	effectsFor factoryEffectsFactory, recoverFactory factoryRecoveryFunc) error {
	// The daemon reports when it started, and the plan dates that
	// from the start of run rather than from the listener.
	startedAt := time.Now()

	// startupReady is the barrier every read surface and the coordinator
	// observe until Factory reconciliation and start-up admission have
	// finished. It closes only on a successful startup; failed starts close
	// their listeners instead of releasing work behind them.
	startupReady := make(chan struct{})

	// --version is handled before flag parsing: parseConfig uses
	// flag.ContinueOnError and would reject the flag as unknown. The
	// banner goes to stdout (the caller's writer), never os.Stdout.
	for _, a := range args {
		if a == "--version" {
			fmt.Fprintln(stdout, versionString())
			return nil
		}
	}

	// GIT_ASKPASS mode: git re-execs this binary to ask for a credential.
	// Answer from the environment and exit before doing anything else —
	// this process must not start a server or touch the workspace.
	if os.Getenv("MARSHAL_ASKPASS") == "1" {
		prompt := ""
		if len(args) > 0 {
			prompt = args[0]
		}
		fmt.Fprintln(stdout, askpassResponse(prompt))
		return nil
	}

	if handled, err := runSubcommand(ctx, args, stdout); handled {
		return err
	}

	cfg, err := parseConfig(args, stderr)
	if err != nil {
		return err
	}

	// One cancellation context covers the caller and the daemon's termination
	// signals. It is created before the listeners and Factory recovery so a
	// blocked reconciliation can be joined before the store, listeners or
	// fleet are released.
	sigCtx, stopSignals := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	// This process generation's identity is minted once, here: the readiness
	// report that closes an activation records it as the generation that
	// reported, and every drain transition the coordinator commits names it as
	// the one that owns the transition. One start, one generation.
	bootID, err := newBootID()
	if err != nil {
		return err
	}
	// The instance's durable admission decision is restored before the Factory
	// is opened, a worker is started or a handler that changes work ownership is
	// published. A committed activation keeps admission closed until this
	// process has verified it is the bytes the operation validated, reconciled
	// the retained work and recorded `active` (docs/daemon/durable-restart-drain.md,
	// "Durability and failed activation").
	admission, err := loadStartupAdmission(cfg, bootID)
	if err != nil {
		return err
	}
	gated := admission.pending()
	// settledByRestart is a start that is not an activation but is running the
	// pair a waiting operation asked for: it reports readiness the same way and
	// settles the operation, so it does not keep admission closed for a drain
	// whose build is already serving.
	settledByRestart := false
	if gated {
		own, oerr := ownExecutable()
		if oerr != nil {
			return fmt.Errorf("webbridge: the pending activation of pair %s cannot be verified: %w; %s",
				admission.rec.Target.ID, oerr, admission.remedy())
		}
		if err := admission.verifyActivation(own, cfg.marshalBin); err != nil {
			return err
		}
	} else if own, oerr := ownExecutable(); oerr == nil {
		settledByRestart = admission.runsTarget(own, cfg.marshalBin)
	}

	ws := bridge.NewWorkspace(cfg.workspace)
	quarantined, err := ws.Load()
	if err != nil {
		return fmt.Errorf("load workspace: %w", err)
	}
	if quarantined != "" {
		fmt.Fprintf(stderr, "webbridge: quarantined unreadable workspace at %s\n", quarantined)
	}
	if err := ws.MarkAllInterrupted(); err != nil {
		return fmt.Errorf("mark interrupted agents: %w", err)
	}
	for _, root := range cfg.projects {
		if err := bridge.ValidateProjectRoot(root); err != nil {
			return fmt.Errorf("--project %q: %w", root, err)
		}
		if err := ws.AddProject(root); err != nil {
			return err
		}
	}
	if cfg.cwdRoot != "" {
		cfg.cwdRoot = filepath.Clean(cfg.cwdRoot)
		if err := bridge.ValidateProjectRoot(cfg.cwdRoot); err != nil {
			return fmt.Errorf("--cwd-root %q: %w", cfg.cwdRoot, err)
		}
		if err := ws.RegisterProject(cfg.cwdRoot); err != nil {
			return err
		}
	}
	agentEnv := bridge.InheritedAgentEnv()
	explicit, err := bridge.ParseAgentEnv(cfg.agentEnv)
	if err != nil {
		return err
	}
	for k, v := range explicit {
		agentEnv[k] = v
	}

	fleet := bridge.NewFleet(ws, cfg.marshalBin, agentEnv, cfg.stateDir, bridge.Limits{
		MaxConcurrent: cfg.maxConcurrent,
		MaxDiskMB:     cfg.maxDiskMB,
		MaxCloneMB:    cfg.maxCloneMB,
	}, daemonVersion())
	fleet.UseShortWorkerTmp(workerTmpBase())

	// A container agent's config home is the user's own, bound read-only, so
	// a sign-in made once serves every agent. The fleet's state is always on
	// the host, so this must precede every start below — egress, reattach,
	// the poller and the scheduler — and no probe may run before it.
	configHome := ""
	if home, herr := os.UserHomeDir(); herr != nil {
		slog.Default().Warn("webbridge: no home directory for container agents' config; using the state subpath", "err", herr)
	} else {
		configHome = appconfig.UserDir(home)
	}
	fleet.SetConfigHome(configHome)

	// A project child starts with its project's environment (decision 7). A
	// bridge that cannot name its own binary leaves children inheriting the
	// bridge's environment instead.
	if projectEnv, err := localProjectEnv(); err != nil {
		slog.Default().Warn("webbridge: project children inherit the bridge's environment", "err", err)
	} else {
		fleet.SetProjectEnv(projectEnv)
	}
	// A session with no viewer and no run is ended after the idle timeout
	// (P4 D7a), swept on its own goroutine; zero never ends one, and the sweep
	// returns at once. The sweeps themselves are started once start-up
	// recovery has admitted the retained records, so a sweep can never close
	// or restart a child a restore is still working on.
	fleet.SetIdleSessionTimeout(cfg.idleSessionTimeout)
	// How a host agent and a project child are run (fast restart, R1 decision
	// 9). It is set before the first child is built, which start-up recovery
	// does.
	fleet.SetAgentTransport(cfg.agentTransport)

	secrets, err := buildSecretProvider(cfg)
	if err != nil {
		return fmt.Errorf("secrets backend: %w", err)
	}
	fleet.SetSecrets(secrets)
	// Web Push delivery for device subscriptions: internal/push behind the
	// bridge's sender seam, which web/ may not import itself.
	fleet.SetPushSender(newPushSender())

	// The instance's drain coordinator is installed here, before the Factory
	// recovers, a worker starts or a listener publishes a handler that changes
	// work ownership. The admission decision, the owner inventory and the
	// restart barrier are one decision from this point on: a child that comes
	// up below registers with it rather than beside it, and a listener that
	// arrives later cannot admit work this start has not accounted for
	// (docs/daemon/durable-restart-drain.md, "Closing the last race").
	//
	// It restores the intent the record holds — a retained `installing`,
	// `draining` or `activating` operation is resumed where it was left — and
	// writes nothing: the owners are this start's to register as they come up,
	// and the set is sealed once they have (InstallDrainGates, after start-up
	// discovery). A fleet that cannot name its instance cannot keep a decision
	// for one, and serves without durable restarts, as it always has; a fleet
	// with a retained record has a decision to keep, so there it is a refusal.
	if err := fleet.InstallDrainCoordinator(bootID); err != nil {
		if admission != nil {
			fleet.Close()
			return fmt.Errorf("webbridge: this instance's drain record in %s cannot be resumed: %w; "+
				"the daemon does not serve on a decision it cannot keep", cfg.stateDir, err)
		}
		slog.Default().Error("webbridge: durable restarts are unavailable", "err", err)
	}

	// Wire the Factory store and controller before the listeners are built so
	// their routes exist while a stalled reconciliation is still holding the
	// startup barrier. A journal or ownership failure stops startup here;
	// reconciliation itself waits until the listeners are up.
	factoryOpenStart := time.Now()
	factoryStore, factoryController, err := openFactory(cfg.stateDir, ws, fleet, effectsFor(fleet))
	if err != nil {
		fleet.Close()
		return err
	}
	slog.Default().Info("webbridge: factory store open/replay",
		"elapsed_ms", time.Since(factoryOpenStart).Milliseconds())
	// The factory's lanes are capped at the same agent-slot limit the fleet
	// applies to concurrent agents: --max-concurrent, or the fleet's own
	// default when the flag asks for none.
	factoryController.SetSlotLimit(cfg.maxConcurrent)
	factoryCtx, stopFactory := context.WithCancel(sigCtx)
	factoryDone := make(chan struct{})
	// Factory shutdown is one idempotent sequence: persist what the
	// controller owns, cancel the scheduler, wait for Run to return, then
	// close the journal. Every path that closes the fleet after this point
	// runs it first; the defer below is the backstop.
	shutdownFactory := sync.OnceFunc(func() {
		if err := factoryController.Quiesce(); err != nil {
			slog.Default().Error("webbridge: factory shutdown persistence", "err", err)
		}
		stopFactory()
		<-factoryDone
		_ = factoryStore.Close()
	})
	if cfg.egress == "on" {
		// A failure leaves open-network workspaces unproxied, as before
		// the proxy existed; workspaces that restrict the network or
		// inject credentials refuse to start agents until it is back.
		if err := fleet.StartEgress(sigCtx); err != nil {
			slog.Default().Warn("webbridge: egress proxy unavailable; restricted workspaces will refuse to start agents", "err", err)
		}
	}

	go func() {
		defer close(factoryDone)
		// The Factory dispatches new work, so it waits for start-up recovery
		// to reconcile the retained records against capacity. Starting it here
		// and gating inside keeps factoryDone closing on every shutdown path,
		// including one that never reaches the listeners.
		select {
		case <-startupReady:
		case <-factoryCtx.Done():
			return
		}
		select {
		case <-fleet.RecoveryAdmitted():
		case <-factoryCtx.Done():
			return
		}
		if err := factoryController.Run(factoryCtx); err != nil && !errors.Is(err, context.Canceled) {
			slog.Default().Error("webbridge: factory scheduler stopped", "err", err)
		}
	}()
	// The backstop for every return below: Run is started above, so waiting
	// on factoryDone here is always safe.
	defer shutdownFactory()

	api := bridge.NewServer(fleet, cfg.publicURL,
		bridge.NewFactoryAPI(factoryStore, factoryController, fleet),
		bridge.StartupBarrier(startupReady))
	// The factory reads each host's tunnel state from the tunnel helper's
	// report, so a host that disappears is known unreachable (multi-host
	// factory design H7, decision 1).
	factoryController.SetHostTunnel(api.HostTunnelDown)
	streamCtx, stopStreams := context.WithCancel(context.Background())
	api.SetStreamShutdown(streamCtx)
	defer stopStreams()

	// The daemon's read surfaces share one startup barrier. The socket and
	// web listeners are bound before reconciliation; the preview listener has
	// its own guard below. All three close from one failure path.
	var socketSrv, webSrv, previewSrv *http.Server
	var socketLn, webLn, previewLn net.Listener
	var webListen, webErr string
	// webNetwork is the web listener's network once it is bound: "unix" trusts
	// the proxy's identity header outright, and a loopback listener trusts it
	// only with the operator's secret (who-did-what D2). It stays empty when
	// the daemon serves no web listener.
	var webNetwork string
	serveErr := make(chan error, 2)
	closeBoundListeners := func() {
		// A bound listener belongs to startup until Serve registers it. Close
		// it directly as well, so cleanup also unlinks sockets if Serve has
		// not registered them by the time the server shuts down.
		for _, ln := range []net.Listener{socketLn, webLn, previewLn} {
			if ln != nil {
				_ = ln.Close()
			}
		}
	}
	closeListeners := func() {
		if previewSrv != nil {
			_ = previewSrv.Close()
		}
		if socketSrv != nil {
			_ = socketSrv.Close()
		}
		if webSrv != nil {
			_ = webSrv.Close()
		}
		closeBoundListeners()
	}
	failStart := func(err error) error {
		stopStreams()
		closeListeners()
		shutdownFactory()
		fleet.Close()
		return err
	}
	// The Studio is a directory of files, served at / by the one Server the
	// socket and the web listener share (D12). A given --studio-dir is
	// served as it is; otherwise the search runs beside this binary. A daemon
	// that finds none still serves, answering / with the page that says
	// where it looked.
	studioDir, studioLooked := cfg.studioDir, []string(nil)
	if cfg.studioDir != "" {
		studioLooked = []string{cfg.studioDir}
	} else if exe, exeErr := ownExecutable(); exeErr != nil {
		// No binary to look beside: nothing was searched, so there is
		// nothing to name as looked in.
		slog.Default().Warn("webbridge: no Studio files found: cannot find the executable to look beside it", "err", exeErr)
	} else {
		studioDir, studioLooked = bridge.FindStudioDir(exe)
	}
	api.SetStudioDir(studioDir, studioLooked)
	api.SetProjectsDir(cfg.projectsDir)
	if studioDir != "" {
		slog.Default().Info("webbridge: serving the Studio from " + studioDir)
	} else if studioLooked != nil {
		slog.Default().Warn("webbridge: no Studio files found; looked in " + strings.Join(studioLooked, ", "))
	}

	// The daemon listens on a unix socket of the user's own: the same routes
	// as ServeHTTP without the bearer check, peer-checked instead, so a client
	// on the same account drives it without a secret on the command line
	// (decisions 5-7). It records its own executable so a replaced build can
	// restart it, and so the socket's restart route knows what to execute
	// (P6 B5). A daemon that cannot name its binary serves on without the
	// restart route rather than failing to start.
	if own, oerr := ownExecutable(); oerr != nil {
		slog.Default().Warn("webbridge: restarting the daemon is unavailable", "err", oerr)
	} else if oerr := fleet.SetOwnBinary(own); oerr != nil {
		slog.Default().Warn("webbridge: restarting the daemon is unavailable", "path", own, "err", oerr)
	}
	if cfg.oauthRefresh {
		// The refresh helper (P4 D12): `<marshal-bin> daemon refresh`
		// beside the bridge, on the run's context. run waits for it to
		// return before it returns, so the bridge never leaves a
		// helper behind.
		helper := &bridge.Helper{
			Name:   "refresh",
			Argv:   []string{cfg.marshalBin, "daemon", "refresh"},
			Stderr: stderr,
		}
		api.SetRefreshHelper(helper)
		helperCtx, stopHelper := context.WithCancel(ctx)
		helperDone := make(chan struct{})
		go func() {
			defer close(helperDone)
			helper.Run(helperCtx)
		}()
		defer func() {
			stopHelper()
			<-helperDone
		}()
	}
	if cfg.tunnels {
		// The tunnels helper (one-daemon D7): `<marshal-bin> daemon
		// tunnels` keeps one SSH tunnel per host beside the bridge and
		// reports them on the socket. It is not the refresh helper: the
		// hosts are its report, so it is not handed to
		// SetRefreshHelper. run waits for it before returning, as it
		// does for the refresh helper.
		helper := &bridge.Helper{
			Name:   "tunnels",
			Argv:   []string{cfg.marshalBin, "daemon", "tunnels", "--socket", cfg.socket},
			Stderr: stderr,
		}
		tunnelsCtx, stopTunnels := context.WithCancel(ctx)
		tunnelsDone := make(chan struct{})
		go func() {
			defer close(tunnelsDone)
			helper.Run(tunnelsCtx)
		}()
		defer func() {
			stopTunnels()
			<-tunnelsDone
		}()
	}
	sln, lerr := bridge.ListenLocal(cfg.socket)
	if lerr != nil {
		// A refused socket — another daemon, a directory open to
		// other users — leaves nothing to serve. The same failure path
		// releases the journal as a listener error after serving.
		return failStart(lerr)
	}
	socketLn = sln
	// The web listener is bound after the socket's directory exists and
	// before anything serves, so SetDaemonInfo below can report what the
	// bind did. "unix" puts web.sock beside the daemon's own socket. A
	// listener that cannot bind costs the web pages, not the daemon: the
	// failure is logged at error level and reported as WebError, and the
	// socket carries on (as a failed Studio port did, OD1).
	if cfg.webListen != "" {
		web, perr := bridge.ParseWebListen(cfg.webListen, cfg.webGroup, cfg.socket)
		if perr != nil {
			webErr = perr.Error()
			slog.Default().Error("webbridge: web listener unavailable", "err", perr)
		} else if wln, werr := bridge.ListenWeb(web); werr != nil {
			webErr = werr.Error()
			slog.Default().Error("webbridge: web listener unavailable", "web-listen", web.String(), "err", werr)
		} else {
			webLn = wln
			webListen = web.String()
			if web.Network == "tcp" {
				// A configured port 0 names its own once bound.
				webListen = wln.Addr().String()
			}
			webNetwork = web.Network
			webSrv = &http.Server{Handler: api, ReadHeaderTimeout: 10 * time.Second}
			fmt.Fprintf(stderr, "webbridge: web listener on %s\n", webListen)
		}
	}

	// Who the proxy says is asking, and whether this listener may believe it
	// (who-did-what D1, D2). The secret is read from its file here and nowhere
	// else: it is never taken from a request, and never reported. A secret file
	// that cannot be read is the operator's own misconfiguration, so the daemon
	// refuses to start rather than quietly ignoring every identity.
	proxySecret := ""
	if cfg.webProxySecretFile != "" {
		secret, serr := readWebProxySecret(cfg.webProxySecretFile)
		if serr != nil {
			return failStart(serr)
		}
		proxySecret = secret
	}
	identity := bridge.WebIdentity{
		Network:    webNetwork,
		Header:     cfg.webIdentityHeader,
		NameHeader: cfg.webIdentityNameHeader,
		Secret:     proxySecret,
	}
	api.SetWebIdentity(identity)
	if trusted, _ := identity.Trusted(); trusted {
		slog.Default().Info("webbridge: requests are attributed to the person the proxy names", "header", cfg.webIdentityHeader)
	} else if identity.Configured() {
		// An identity that cannot be believed is not a failure: the daemon runs,
		// and the Studio's Access section says why (D2).
		if _, reason := identity.Trusted(); reason != "" {
			slog.Default().Warn("webbridge: the proxy's identity header is ignored: " + reason)
		}
	}

	api.SetDaemonInfo(bridge.DaemonInfo{
		Version:   daemonVersion(),
		Profile:   "local",
		PID:       os.Getpid(),
		StartedAt: startedAt.UnixMilli(),
		Socket:    cfg.socket,
		WebListen: webListen,
		WebError:  webErr,
		// The arguments this process was started with, so `marshal daemon
		// status` can say which of them the installed unit now asks for
		// differently (fast-restart R9, decision 4).
		ServiceArgs: append([]string(nil), args...),
	})
	// The Studio's durable-restart actions answer only where this destination's
	// own config opted in ([daemon] studio_drain_control). The setting is read
	// here and nowhere per request: a forwarded request is decided by this
	// daemon, never by the caller's headers or a project's settings.
	api.SetStudioDrainControl(cfg.studioDrainControl)
	// How long the audit log is kept ([daemon] audit_retention_days,
	// who-did-what D4). Setting it sweeps once, at start-up; the daily sweep
	// below is the other half of the same retention rule.
	api.SetAuditRetention(time.Duration(cfg.auditRetentionDays) * 24 * time.Hour)
	go api.SweepAuditDaily(streamCtx)

	// Previews get a listener, and so an origin, of their own: a page the
	// agent serves must not share storage with the UI. It observes the same
	// startup barrier as the web listener before api.PreviewHandler serves.
	if cfg.previewAddr != "off" {
		pln, perr := listenPreview(cfg.previewAddr)
		if perr != nil {
			slog.Default().Warn("webbridge: previews unavailable", "err", perr)
		} else {
			previewLn = pln
			api.SetPreviewAddr(pln.Addr().(*net.TCPAddr))
			if cfg.previewURL != "" {
				if uerr := api.SetPreviewURL(cfg.previewURL); uerr != nil {
					slog.Default().Warn("webbridge: preview URL", "err", uerr)
				}
			}
			previewSrv = &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				select {
				case <-startupReady:
					api.PreviewHandler().ServeHTTP(w, r)
				default:
					writeStartupRecovery(w)
				}
			})}
			go func() { _ = previewSrv.Serve(pln) }()
			fmt.Fprintf(stderr, "webbridge: previews on http://%s\n", pln.Addr())
		}
	}

	socketSrv = &http.Server{
		Handler:           api.SocketHandler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		err := socketSrv.Serve(bridge.PeerChecked(sln, os.Getuid(), slog.Default()))
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		serveErr <- err
	}()
	fmt.Fprintf(stderr, "webbridge: listening on unix://%s\n", cfg.socket)

	if webSrv != nil {
		go func() {
			err := webSrv.Serve(webLn)
			if errors.Is(err, http.ErrServerClosed) {
				err = nil
			}
			serveErr <- err
		}()
	}

	// Both read surfaces are serving before reconciliation starts. A blocked
	// or failed recovery closes both listeners and joins recovery before it
	// releases the journal or the fleet.
	recoveryStarted := time.Now()
	recoveryCtx, cancelRecovery := context.WithCancel(sigCtx)
	recoveryDone := make(chan error, 1)
	go func() {
		recoveryDone <- recoverFactory(factoryController, recoveryCtx)
	}()
	var recoveryErr error
	select {
	case recoveryErr = <-recoveryDone:
		cancelRecovery()
		slog.Default().Info("webbridge: factory reconciliation",
			"elapsed_ms", time.Since(recoveryStarted).Milliseconds())
		if sigCtx.Err() != nil {
			return failStart(nil)
		}
	case err := <-serveErr:
		cancelRecovery()
		<-recoveryDone
		slog.Default().Info("webbridge: factory reconciliation interrupted",
			"elapsed_ms", time.Since(recoveryStarted).Milliseconds())
		return failStart(err)
	case <-sigCtx.Done():
		cancelRecovery()
		<-recoveryDone
		slog.Default().Info("webbridge: factory reconciliation interrupted",
			"elapsed_ms", time.Since(recoveryStarted).Milliseconds())
		return failStart(nil)
	}
	if recoveryErr != nil {
		return failStart(fmt.Errorf("recover factory: %w", recoveryErr))
	}

	// A committed activation holds admission closed until this process reports
	// readiness. The management reads above are bound while it is gated, so an
	// operator can see the instance; nothing that dispatches has started, and
	// the retained work below is released only once `active` is persisted.
	if gated || settledByRestart {
		pair := admission.rec.Target.ID
		if err := awaitSocketServing(cfg.socket); err != nil {
			return failStart(err)
		}
		if activationGateHold != nil {
			activationGateHold()
		}
		reachedBy := ""
		if settledByRestart {
			reachedBy = drainstate.ReachedByExternalRestart
		}
		if err := admission.commitActiveBy(reachedBy); err != nil {
			return failStart(err)
		}
		admission.recordRunning(cfg.stateDir)
		// The readiness report is this process's own write of `active`, so the
		// coordinator adopts the record it now holds. Without this it would keep
		// deciding on the `activating` record it restored and hold admission
		// closed for a phase the journal has moved past — an activation that
		// reported readiness and then admitted nothing at all.
		if err := fleet.InstallDrainCoordinator(bootID); err != nil {
			return failStart(fmt.Errorf("webbridge: the drain coordinator cannot adopt the recorded activation of pair %s: %w; "+
				"admission stays closed; %s", pair, err, admission.remedy()))
		}
		if settledByRestart {
			slog.Default().Info("webbridge: this start is the pair the drain asked for; the drain settles as active and admission reopens",
				"pair", pair, "boot", admission.bootID)
		} else {
			slog.Default().Info("webbridge: activation reported ready; admission reopens",
				"pair", pair, "boot", admission.bootID)
		}
	}

	// The occurrence ledger watches this daemon's inbox and every enrolled
	// host's with no Studio attached. It starts here, after Factory
	// reconciliation and the activation report, because a Server alone does
	// not imply a serving daemon: the loop reads fleets.
	api.StartOccurrences()

	// Start-up recovery now reconciles the retained records against capacity
	// and signals admission on this goroutine, so nothing new is admitted
	// ahead of them; the bounded attempts are RecoverQueued's work and run
	// beside the daemon.
	fleet.BeginDrainDiscovery()
	fleet.StartRecovery(sigCtx)
	// Owner discovery for a drain this process restored is the two passes
	// below: the retained records start-up recovery brings back, and the pinned
	// project children. Each registers itself with the coordinator as it comes
	// up — that registration is what rebuilds the owner set the restarted
	// operation is decided over, and it is why the coordinator is installed
	// before either pass rather than after them.
	var discovered sync.WaitGroup
	discovered.Add(2)
	go func() {
		defer discovered.Done()
		for _, err := range fleet.RecoverQueued() {
			slog.Default().Warn("webbridge: reattach agent", "err", err)
		}
		// The idle and restart sweeps start after the first recovery pass, so
		// neither closes an idle session nor restarts a child a restore is
		// still working on: one owner drives a given worker.
		go fleet.RunIdleSweep(ctx)
		go fleet.RunBacklogCheck(ctx)
		go fleet.RunRestartSweep(ctx)
		// The roll moves agents that came through a hand-over onto this build
		// one at a time (fast restart, R4). It starts here too, so a rolled
		// agent is never one a restore is still working on.
		go fleet.RunAgentRoll(ctx)
	}()

	// Each pinned project's child starts on its own goroutine, one after
	// another (decision 9). A pin is an existing intent, so it is admitted with
	// the retained records rather than after them.
	go func() {
		defer discovered.Done()
		fleet.StartPinned(ctx)
	}()

	// Discovery is complete once both passes have run, and only then is the
	// owner set sealed: sealing a set that is still being discovered would read
	// as "nothing is running" and let a restored drain activate over work this
	// start has not found yet (SealOwners). InstallDrainGates does both — it
	// asks every live owner to enter the operation that is in flight, and
	// declares the set complete — and it is a no-op when no operation is
	// recorded, so an ordinary start pays nothing for it.
	//
	// A withdrawal this start inherited is finished here too. The record says
	// admission stays shut until every owner has thawed, and the process that
	// committed the withdrawal can stop before the last acknowledgement
	// arrives; nothing else would ever ask those owners to open their gates, so
	// a deployment an operator withdrew would go on refusing work until the
	// daemon was restarted again (FinishRestoredWithdrawal).
	//
	// A hand-over reopens what it carried before any of that: the agents were
	// left running with their gates shut, so each one is asked to open for the
	// operation the record names as active before this daemon admits anything
	// into it (fast restart, R3). An agent that could not be reattached is
	// reported here and its sessions restore through the ordinary recovery path;
	// waiting for it would be a daemon that never admits anything again.
	go func() {
		discovered.Wait()
		if opened, unreachable := fleet.OpenHandoverGates(ctx); len(opened) > 0 || len(unreachable) > 0 {
			slog.Default().Info("webbridge: reopened the gates this hand-over carried",
				"opened", len(opened), "unreachable", strings.Join(unreachable, ","))
			if len(unreachable) > 0 {
				slog.Default().Warn("webbridge: a carried agent could not be reattached; its sessions restore through recovery",
					"owners", strings.Join(unreachable, ","))
			}
		}
		fleet.InstallDrainGates(ctx)
		fleet.EndDrainDiscovery()
		fleet.FinishRestoredWithdrawal(ctx)
		// A child that survived the hand-over and was found while the
		// activation was still `activating` holds the gate it was given then.
		// The record is `active` now, so open it (ReopenSettledDrainGates).
		fleet.ReopenSettledDrainGates(ctx)
	}()

	// Watch labelled issues on registered repos. Off by default; only
	// repos with Watch set are polled.
	fleet.StartPoller(0)
	// Run due schedules. Fleet mode only: registry mode has no scheduler.
	fleet.StartScheduler(nil)

	// Reconcile orphaned worktrees after the server is listening, so a slow
	// prune cannot delay accepting requests.
	go fleet.ReconcileWorktrees(context.Background())

	// Admission is now accounted for and every dispatch-capable service is
	// running. Only here does the startup barrier release reads and the
	// coordinator worker that were held throughout recovery.
	close(startupReady)

	// The one shutdown sequence every path below runs once: HTTP first, then
	// the factory and the children. It is idempotent so a signal, a failed
	// listener and a restart can each ask for it without checking.
	shutdown := sync.OnceFunc(func() {
		stopStreams()
		slog.Default().Info("webbridge: shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var timedOut []*http.Server
		if previewSrv != nil {
			if err := previewSrv.Shutdown(shutdownCtx); err != nil {
				timedOut = append(timedOut, previewSrv)
				slog.Default().Warn("webbridge: HTTP shutdown", "err", err)
			}
		}
		if socketSrv != nil {
			// Shutting the socket server down closes the unix listener,
			// which is what removes the socket file.
			if err := socketSrv.Shutdown(shutdownCtx); err != nil {
				timedOut = append(timedOut, socketSrv)
				slog.Default().Warn("webbridge: HTTP shutdown", "err", err)
			}
		}
		if webSrv != nil {
			if err := webSrv.Shutdown(shutdownCtx); err != nil {
				timedOut = append(timedOut, webSrv)
				slog.Default().Warn("webbridge: HTTP shutdown", "err", err)
			}
		}
		// A client write that outlives the grace period must not keep an
		// HTTP connection alive while the store and fleet are released.
		for _, srv := range timedOut {
			_ = srv.Close()
		}
		closeBoundListeners()
		shutdownFactory()
		fleet.Close()
	})

	select {
	case err := <-serveErr:
		// Serve only returns a non-ErrServerClosed error when the
		// listener itself fails, which net.Listen above has already
		// ruled out — in practice err is always nil here. The channel
		// exists so the serve goroutine has a buffered parking spot.
		// Whichever listener failed, the other one is still up: close
		// it too, so the socket file is removed and the process does
		// not linger answering nothing. The same failure path releases
		// the journal and the fleet. closeListeners inside failStart
		// closes the preview listener too: left open it keeps the port
		// bound and this function returning with the proxy still
		// answering.
		return failStart(err)
	case sr := <-fleet.SelfRestarts():
		// A replaced build, or a restart asked for over the socket (P6 B5):
		// serve out what is in flight, take the children down, and let main
		// re-execute the daemon in this process's place. The signal context's
		// stop comes first so a shutdown that drags on is interruptible.
		slog.Default().Info("webbridge: restarting on " + sr.Version + ": " + sr.Reason)
		// This close is a re-exec or an activation, not a stop: the agents and
		// project children that can outlive this image are detached, so the next
		// image reattaches to them (fast restart, R1 decision 6).
		fleet.SetCloseDetaches(true)
		stopSignals()
		shutdown()
		// The decision names the operation and the pair the coordinator
		// committed. Only the coordinator can emit it, and the durable record is
		// what the hand-over below executes, so a decision the record does not
		// name is refused rather than executed: admission stays where the record
		// has it.
		if err := verifyRestartDecision(cfg.stateDir, sr); err != nil {
			return err
		}
		// A committed activation is not executed here: this build's bytes are
		// not the ones the operation validated, so the process retires through
		// its normal shutdown and hands the launch to the instance's stable
		// entry point, which consumes the one attempt and runs the verified
		// pair. Anything else keeps re-executing the build it was started from.
		entry, activate, aerr := activationEntry(cfg, args, studioDir)
		if aerr != nil {
			return aerr
		}
		if activate {
			slog.Default().Info("webbridge: handing the activation to "+entry.Argv()[0],
				"drain", sr.DrainID, "pair", sr.Target)
			return &errActivate{entry: entry}
		}
		// A plain restart runs the arguments the instance's installed unit
		// holds when they can be used, so a flag changed there applies now
		// (R9). Nil keeps the arguments this process was started with.
		return &errReexec{path: sr.Path, argv: reexecArgs(cfg, sr.Path, studioDir)}
	case <-sigCtx.Done():
	}
	stopSignals() // restore default signal handling so a second Ctrl-C kills

	shutdown()
	return nil
}

func openFactory(stateDir string, ws *bridge.Workspace, fleet *bridge.Fleet, effects bridge.FactoryEffects) (*bridge.FactoryStore, *bridge.FactoryController, error) {
	store, err := bridge.OpenFactoryStore(filepath.Join(stateDir, "factory", "v1"))
	if err != nil {
		return nil, nil, fmt.Errorf("open factory: %w", err)
	}
	controller := bridge.NewFactoryController(store, effects, nil)
	// The Factory's project preferences are the ones the Studio's project
	// settings write: whether a proposed plan is assessed automatically,
	// whether plan revisions are delegated to a planner client, and whether it
	// answers a worker's own in-scope recommendation. The workspace is that
	// document's store, so the controller reads it through the same snapshot
	// the settings routes serve. It is installed here, with the controller, so
	// there is no build of the Factory that holds the seam and forgets to
	// attach it.
	controller.SetProjectSettings(bridge.ProjectSettingsLookup(ws))
	fleet.SetFactoryController(controller)
	return store, controller, nil
}

// listenPreview opens the preview listener: previewAddr when given, else a
// free port on 127.0.0.1. It needs no address of the API's: previews have
// their own origin because they are their own listener.
func listenPreview(previewAddr string) (net.Listener, error) {
	if previewAddr == "" {
		previewAddr = "127.0.0.1:0"
	}
	return net.Listen("tcp", previewAddr)
}
