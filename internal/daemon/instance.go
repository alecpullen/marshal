package daemon

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"marshal/internal/app/config"
)

// Instance names one installed daemon on this machine.
//
// The empty name is the default daemon: the unit file, paths and identity
// every earlier install has, unchanged. A named instance is a second daemon
// under the same OS account. It separates operator state — its own service
// label, config and data directories, socket, host registry, secrets key and
// projects directory — but it is not a permission boundary: both daemons run
// with that account's authority. A separate OS account is that boundary
// (docs/DEPLOYMENT.md).
type Instance string

// DefaultInstance is the daemon installed when no instance is named.
const DefaultInstance Instance = ""

// instanceNameRe is what a named instance may hold. The character set is the
// one the service label, the unit name and a path segment all accept, so a
// name never needs quoting in any of them.
var instanceNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// instanceNameMax bounds a name so the unit file name stays within what
// launchd and systemd accept with room to spare.
const instanceNameMax = 32

// reservedInstanceNames are names whose directory or unit would collide with
// the layout this package owns: "default" reads as the unnamed instance, and
// "instances" is the directory named instances live under.
var reservedInstanceNames = map[string]bool{
	"default":   true,
	"instances": true,
}

// ParseInstance checks a selector from the command line. An empty selector is
// the default instance, which is what a command with no --instance gets.
func ParseInstance(name string) (Instance, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return DefaultInstance, nil
	}
	if len(name) > instanceNameMax {
		return "", fmt.Errorf("instance name %q is longer than %d characters", name, instanceNameMax)
	}
	if !instanceNameRe.MatchString(name) {
		return "", fmt.Errorf("instance name %q may hold only letters, digits, '.', '_' and '-', and must start with a letter or digit", name)
	}
	if name == "." || name == ".." || strings.HasSuffix(name, ".") {
		return "", fmt.Errorf("instance name %q is not a name", name)
	}
	if reservedInstanceNames[name] {
		return "", fmt.Errorf("instance name %q is reserved; choose another name", name)
	}
	return Instance(name), nil
}

// Name is the instance as the command line names it, and "" for the default.
func (i Instance) Name() string { return string(i) }

// IsDefault reports whether this is the daemon every earlier install made.
func (i Instance) IsDefault() bool { return i == DefaultInstance }

// String names the instance in a sentence.
func (i Instance) String() string {
	if i.IsDefault() {
		return "default"
	}
	return string(i)
}

// Label is the launchd agent's label. The default is unchanged; a named
// instance appends its name, which launchd accepts as another label.
func (i Instance) Label() string {
	if i.IsDefault() {
		return Label
	}
	return Label + "." + string(i)
}

// Unit is the systemd unit's name. The default is unchanged; a named
// instance gets a unit of its own rather than an instance of a template,
// because both are installed as plain files.
func (i Instance) Unit() string {
	if i.IsDefault() {
		return Unit
	}
	return "marshal-daemon-" + string(i) + ".service"
}

// ConfigDir is the user-level config directory this instance reads:
// config.UserDir for the default, and instances/<name> under it for a named
// instance.
func (i Instance) ConfigDir(home string) string {
	if i.IsDefault() {
		return config.UserDir(home)
	}
	return filepath.Join(config.UserDir(home), "instances", string(i))
}

// ConfigPath is the instance's config.toml.
func (i Instance) ConfigPath(home string) string {
	return filepath.Join(i.ConfigDir(home), "config.toml")
}

// FleetFile is the instance's fleet.toml (one-daemon D6).
func (i Instance) FleetFile(home string) string {
	return filepath.Join(i.ConfigDir(home), "fleet.toml")
}

// DataDir is the Marshal data directory this instance owns: config.DataDir
// for the default, and instances/<name> under it for a named instance. The
// trust store, model cache, snapshots and the daemon's secrets store all
// follow it, so a named instance's operator state is separate.
func (i Instance) DataDir(home string) string {
	if i.IsDefault() {
		return config.DataDir(home)
	}
	return filepath.Join(config.DataDir(home), "instances", string(i))
}

// DaemonDir is the instance's daemon directory.
func (i Instance) DaemonDir(home string) string {
	return filepath.Join(i.DataDir(home), "daemon")
}

// DefaultProjectsDir is where a project the Studio makes is put when
// daemon.projects_dir is unset: ~/projects for the default, and
// ~/projects/<name> for a named instance, so two instances never create a
// project into the same folder.
func (i Instance) DefaultProjectsDir(home string) string {
	if i.IsDefault() {
		return filepath.Join(home, "projects")
	}
	return filepath.Join(home, "projects", string(i))
}
