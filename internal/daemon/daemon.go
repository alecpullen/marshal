// Package daemon installs and drives the local daemon (P4 D1): its paths,
// its service unit, the commands that manage it, and the client for its
// socket.
package daemon

import (
	"path/filepath"
	"time"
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
	// ProjectsDir is where a project the Studio makes is put by name.
	ProjectsDir string // written as --projects-dir
	// StudioDrainControl is the destination's opt-in to the Studio's durable
	// restart actions ([daemon] studio_drain_control). It is written as
	// --studio-drain-control only where it is on, so a unit that predates the
	// setting renders byte-for-byte what it always did.
	StudioDrainControl bool // written as --studio-drain-control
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
	// The installed daemon always supervises a refresh helper and a
	// tunnel helper, so both flags are written rather than configured
	// (decision 5). They come last: they are the arguments that are
	// not values the user set.
	return append(args,
		"--oauth-refresh",
		"--tunnels",
	)
}
