// Package daemon installs and drives the local daemon (P4 D1): its paths,
// its service unit, the commands that manage it, and the client for its
// socket.
package daemon

import (
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"marshal/internal/app/config"
)

const (
	// Label is the launchd agent's label; Unit is the systemd unit's name.
	Label = "dev.marshal.daemon"
	Unit  = "marshal-daemon.service"
)

// Paths are the files one daemon instance uses, all under its daemon
// directory.
type Paths struct {
	// Instance is the instance these paths belong to; the default instance
	// is the empty one.
	Instance Instance
	Dir      string
	Socket   string
	StateDir string
	Registry string
	Log      string
	// SecretsKey is the key the daemon seals its stored secrets with. It is
	// beside the state directory and not inside it, so a backup of the state
	// carries the ciphertext without the key that opens it (decision 4).
	SecretsKey string // <dir>/secrets.key
	// LauncherDir holds the stable launch entry point a managed unit starts,
	// and Launcher is that program. Both are outside the pair a deployment
	// replaces, so a paired update never rewrites the thing that decides which
	// generation runs (docs/daemon/durable-restart-drain.md, "Durability and
	// failed activation").
	LauncherDir string // <dir>/launcher
	Launcher    string // <dir>/launcher/marshal
}

// PathsFor resolves Paths for home: the default instance, unchanged.
func PathsFor(home string) Paths {
	return PathsForInstance(home, DefaultInstance)
}

// PathsForInstance resolves Paths for one instance. The default instance is
// config.DaemonDir, exactly as a daemon installed before named instances
// used; a named instance lives under its own data directory, so its socket,
// state (and the instance ID minted in it), registry, log and secrets key are
// all its own.
func PathsForInstance(home string, inst Instance) Paths {
	dir := inst.DaemonDir(home)
	return Paths{
		Instance:   inst,
		Dir:        dir,
		Socket:     filepath.Join(dir, "marshal.sock"),
		StateDir:   filepath.Join(dir, "state"),
		Registry:   filepath.Join(dir, "fleet.json"),
		Log:        filepath.Join(dir, "webbridge.log"),
		SecretsKey: filepath.Join(dir, "secrets.key"),
		// The stable entry point lives beside the state, not inside it: it is
		// part of the installation, and it is what a managed unit runs.
		LauncherDir: filepath.Join(dir, "launcher"),
		Launcher:    filepath.Join(dir, "launcher", "marshal"),
	}
}

// UnitSpec is what a service unit runs.
type UnitSpec struct {
	// Instance is the daemon this unit runs. The default instance is the
	// empty one, whose label and unit name are unchanged.
	Instance           Instance
	Webbridge          string // absolute path of the webbridge binary
	Marshal            string // absolute path of the marshal binary
	Paths              Paths
	Env                map[string]string // PATH and the location variables that were set
	IdleSessionTimeout time.Duration     // written as --idle-session-timeout
	Egress             bool              // written as --egress on or --egress off
	// The web listener, and the origins it advertises (D3). Each is
	// written only when set: WebListen is `unix`, an absolute socket path
	// or a loopback host:port, WebGroup shares a unix listener with a
	// group, PublicURL is the origin the page and its API are reached on,
	// and PreviewListen/PreviewURL are where previews are served and the
	// origin they are reached on.
	WebListen     string // written as --web-listen
	WebGroup      string // written as --web-group
	PublicURL     string // written as --public-url
	PreviewListen string // written as --preview-addr
	PreviewURL    string // written as --preview-url
	// The operator's proxy identity (who-did-what D1, D2): the header that
	// names the signed-in person, an optional second header carrying their
	// display name, and the file holding the secret that makes the header
	// trustworthy on a loopback listener. The secret travels as a file, never
	// as an argument: an argument is readable by every process on the machine.
	WebIdentityHeader     string // written as --web-identity-header
	WebIdentityNameHeader string // written as --web-identity-name-header
	WebProxySecretFile    string // written as --web-proxy-secret-file
	// ProjectsDir is where a project the Studio makes is put by name.
	ProjectsDir string // written as --projects-dir
	// StudioDir is the directory webbridge serves the Studio from, written as
	// --studio-dir only when set. A managed unit runs webbridge from a staged
	// pair's private directory, which holds no Studio beside it, so a managed
	// render names the directory the installed webbridge found; an unmanaged
	// unit leaves it empty and webbridge searches beside itself, as it always
	// has.
	StudioDir string // written as --studio-dir
	// StudioDrainControl is the destination's opt-in to the Studio's durable
	// restart actions ([daemon] studio_drain_control). It is written as
	// --studio-drain-control only where it is on, so a unit that predates the
	// setting renders byte-for-byte what it always did.
	StudioDrainControl bool // written as --studio-drain-control
	// AuditRetentionDays is how long an audit log month file is kept
	// ([daemon] audit_retention_days, who-did-what D4). Nil means the unit
	// names no value at all, which is what a unit installed before the setting
	// existed holds: a re-render leaves the flag out and the daemon's own
	// default applies. A value is written as --audit-retention-days unless it
	// is that default, and zero is a value: "keep everything" has to reach the
	// daemon, so it is never confused with "unset".
	AuditRetentionDays *int // written as --audit-retention-days when set and not the default
	// AgentTransport is how a host agent and a project child are run: "pipe"
	// keeps the stdio pipes, and empty is the daemon's own default, the socket
	// transport ([daemon] agent_transport). It is written as --agent-transport
	// only when set, so a unit that predates the setting renders byte-for-byte
	// what it always did, and the fallback states itself where an operator
	// chose it.
	AgentTransport string // written as --agent-transport when set
	// Carried are the arguments an installed unit's webbridge was started with
	// that this spec has no field for — a flag an operator added by hand, or one
	// a newer release wrote — exactly as they were written and in the order they
	// were found, each flag followed by its value. Args writes them after the
	// flags the spec owns and before the two it always ends with, so a re-render
	// of an installed unit loses none of them. A carried flag the spec does own
	// is never written twice: the spec's own value is the one that renders.
	Carried []string
	// SecretsKey is the key file the local secrets backend seals its store
	// with; it is written as --secrets local --secrets-key-file <path>.
	SecretsKey string
	// Launch is the stable entry point a managed unit starts instead of the
	// webbridge directly. Nil renders the direct program every existing
	// install has, so an unmanaged unit is byte-for-byte what it always was.
	Launch *LaunchEntry
}

// Command is the argv the service manager runs: the stable launcher and the
// instance's private state for a managed unit, and the webbridge with its flags
// otherwise.
func (u UnitSpec) Command() []string {
	if u.Launch != nil {
		return u.Launch.Argv()
	}
	return append([]string{u.Webbridge}, u.Args()...)
}

// WithLauncher makes the unit start the instance's stable launcher with this
// spec's service arguments.
func (u UnitSpec) WithLauncher() UnitSpec {
	if u.Launch != nil {
		return u
	}
	if u.Paths.Dir == "" || u.Paths.StateDir == "" || u.Webbridge == "" {
		return u
	}
	return u.WithLaunchEntry(LaunchEntry{
		Instance: u.instance(),
		Dir:      u.Paths.Dir,
		StateDir: u.Paths.StateDir,
		Log:      u.Paths.Log,
		Args:     append([]string{u.Webbridge}, u.Args()...),
	})
}

// StudioFinder answers the Studio directory the webbridge at the given path
// serves when it is started from where it is installed, or "" when it finds
// none. The daemon package does not import the bridge that owns the search, so
// the caller hands it in (bridge.FindStudioDir).
type StudioFinder func(webbridge string) string

// WithStudioDir names the Studio directory the unit's webbridge serves, found
// beside the installed webbridge. A managed unit runs the staged pair's own copy
// of webbridge, which holds no Studio beside it, so without this the daemon
// would serve the "Studio files are not installed" page the legacy one did not.
// A StudioDir already on the spec (an operator's own --studio-dir) is kept, and
// nothing is added when the finder answers "" or is nil, so a unit with no
// Studio files renders no --studio-dir.
func (u UnitSpec) WithStudioDir(find StudioFinder) UnitSpec {
	if u.StudioDir != "" || find == nil || u.Webbridge == "" {
		return u
	}
	u.StudioDir = find(u.Webbridge)
	return u
}

// CarryInstalled makes a freshly built spec keep what the unit it replaces was
// running with that the spec cannot derive: the arguments in Carried, and a
// Studio directory the installed unit named when this spec names none. Every
// other value stays the spec's own, so a changed setting still takes effect at
// the reinstall.
func (u UnitSpec) CarryInstalled(installed UnitSpec) UnitSpec {
	u.Carried = append([]string(nil), installed.Carried...)
	if u.StudioDir == "" {
		u.StudioDir = installed.StudioDir
	}
	return u
}

// WithLaunchEntry makes the unit start the launcher invocation it is given,
// with the arguments carried verbatim.
func (u UnitSpec) WithLaunchEntry(entry LaunchEntry) UnitSpec {
	u.Launch = &entry
	return u
}

// instance is the spec's instance, normalised so a UnitSpec built without one
// renders the default daemon's label.
func (u UnitSpec) instance() Instance {
	if u.Instance == "" {
		return DefaultInstance
	}
	return u.Instance
}

// Args are the daemon's arguments, in the order decision 10 gives.
func (u UnitSpec) Args() []string {
	args := []string{
		"--socket", u.Paths.Socket,
		"--state-dir", u.Paths.StateDir,
		"--workspace", u.Paths.Registry,
	}
	// The egress proxy is written either way, so the installed unit says
	// whether its container agents get one; it is off unless asked for.
	egress := "off"
	if u.Egress {
		egress = "on"
	}
	args = append(args,
		"--marshal-bin", u.Marshal,
		"--idle-session-timeout", u.IdleSessionTimeout.String(),
		"--egress", egress,
	)
	// The web listener and the origins it advertises are values the user
	// sets, so each is written only when the unit holds one (D3):
	// daemonUnitSpec fills them from the user config at install time.
	for _, flag := range []struct{ name, value string }{
		{"--web-listen", u.WebListen},
		{"--web-group", u.WebGroup},
		{"--public-url", u.PublicURL},
		{"--preview-addr", u.PreviewListen},
		{"--preview-url", u.PreviewURL},
		{"--projects-dir", u.ProjectsDir},
		{"--web-identity-header", u.WebIdentityHeader},
		{"--web-identity-name-header", u.WebIdentityNameHeader},
		{"--web-proxy-secret-file", u.WebProxySecretFile},
		// The pipe fallback, when an operator chose it: the daemon's own
		// default is the socket transport, so an empty field writes nothing
		// ([daemon] agent_transport).
		{"--agent-transport", u.AgentTransport},
	} {
		if flag.value != "" {
			args = append(args, flag.name, flag.value)
		}
	}
	// The daemon stores its secrets locally, encrypted, with the key the
	// install made beside the state directory (decision 4). The backend is
	// named with the key because a path alone would leave it implicit; a
	// unit with no key writes neither flag.
	if u.SecretsKey != "" {
		args = append(args, "--secrets", "local", "--secrets-key-file", u.SecretsKey)
	}
	// The Studio's durable-restart actions are the destination's own opt-in,
	// and the flag is written only where it is on: a unit installed before the
	// setting existed still states no such permission (studio_drain_control).
	if u.StudioDrainControl {
		args = append(args, "--studio-drain-control")
	}
	// How long the audit log is kept (who-did-what D4). A unit that names no
	// value, or names the daemon's own default, writes no flag, so a unit
	// installed before the setting existed renders byte-for-byte what it
	// always did. Zero is written rather than omitted: it is the operator's
	// "keep everything", and an absent flag means the daemon's 90 days.
	if u.AuditRetentionDays != nil && *u.AuditRetentionDays != config.DefaultAuditRetentionDays {
		args = append(args, "--audit-retention-days", strconv.Itoa(*u.AuditRetentionDays))
	}
	if u.StudioDir != "" {
		args = append(args, "--studio-dir", u.StudioDir)
	}
	args = append(args, u.carriedArgs()...)
	// The installed daemon always supervises a refresh helper and a
	// tunnel helper, so both flags are written rather than configured
	// (decision 5). They come last: they are the arguments that are
	// not values the user set.
	return append(args,
		"--oauth-refresh",
		"--tunnels",
	)
}

// ownedFlags are the flags a UnitSpec renders from its own fields, with whether
// each takes a value. A flag in this table is parsed into the spec when an
// installed unit is read back, and is never carried as an opaque argument, so
// the one flag has one source of truth and a re-render writes it exactly once.
var ownedFlags = map[string]bool{
	"--socket":               true,
	"--state-dir":            true,
	"--workspace":            true,
	"--marshal-bin":          true,
	"--idle-session-timeout": true,
	"--egress":               true,
	"--web-listen":           true,
	"--web-group":            true,
	"--public-url":           true,
	"--preview-addr":         true,
	"--preview-url":          true,
	"--projects-dir":         true,
	"--studio-dir":           true,
	"--agent-transport":      true,
	"--secrets-key-file":     true,
	"--audit-retention-days": true,
	"--studio-drain-control": false,
	"--oauth-refresh":        false,
	"--tunnels":              false,
}

// carriedArgs is Carried without any flag the spec owns, so a spec built by
// hand, or read from a unit written by a release whose flags were not all
// fields, can never render one of its own flags twice.
func (u UnitSpec) carriedArgs() []string {
	out := make([]string, 0, len(u.Carried))
	for i := 0; i < len(u.Carried); i++ {
		arg := u.Carried[i]
		name, _, hasValue := strings.Cut(arg, "=")
		takesValue, owned := ownedFlags[name]
		if name == "--secrets" && !hasValue && i+1 < len(u.Carried) && u.Carried[i+1] == "local" && u.SecretsKey != "" {
			// The spec's own --secrets local, written beside its key file.
			i++
			continue
		}
		if !strings.HasPrefix(arg, "--") || !owned {
			out = append(out, arg)
			continue
		}
		if takesValue && !hasValue && i+1 < len(u.Carried) && !strings.HasPrefix(u.Carried[i+1], "--") {
			i++
		}
	}
	return out
}
