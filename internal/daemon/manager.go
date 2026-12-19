package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// Runner runs one service-manager command and returns its combined output.
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// Manager drives the service on one platform.
type Manager struct {
	GOOS    string // "darwin" or "linux"
	Home    string
	UID     int
	UnitDir string // ~/Library/LaunchAgents or the systemd user directory
	// Instance is the daemon this manager drives. The default instance is
	// the empty one, whose label, unit file and launchd target are
	// unchanged; a named instance has its own of each.
	Instance Instance
	Run      Runner
}

// NewManager is the manager for this machine, with the real runner.
func NewManager(home string) (*Manager, error) {
	return newManagerInstance(runtime.GOOS, home, DefaultInstance)
}

// NewManagerInstance is the manager for one daemon instance on this machine.
func NewManagerInstance(home string, inst Instance) (*Manager, error) {
	return newManagerInstance(runtime.GOOS, home, inst)
}

// newManager is newManagerInstance for the default instance, so a test can
// drive both platforms without cross-compiling.
func newManager(goos, home string) (*Manager, error) {
	return newManagerInstance(goos, home, DefaultInstance)
}

// newManagerInstance is newManager for one instance.
func newManagerInstance(goos, home string, inst Instance) (*Manager, error) {
	if goos != "darwin" && goos != "linux" {
		return nil, errors.New("the local daemon runs on macOS and Linux only")
	}
	m := &Manager{
		GOOS:     goos,
		Home:     home,
		UID:      os.Getuid(),
		Instance: inst,
		Run:      execRunner,
	}
	if goos == "darwin" {
		m.UnitDir = filepath.Join(home, "Library", "LaunchAgents")
		return m, nil
	}
	m.UnitDir = systemdUnitDir(home)
	return m, nil
}

// systemdUnitDir is $XDG_CONFIG_HOME/systemd/user, defaulting to
// ~/.config/systemd/user.
func systemdUnitDir(home string) string {
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "systemd", "user")
	}
	return filepath.Join(home, ".config", "systemd", "user")
}

// execRunner is the manager's only way to reach a service manager.
func execRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

// UnitPath is the file Install writes and Uninstall removes. It is
// exported so the command names the same file the manager manages,
// instead of re-deriving the platform's unit directory beside it.
func (m *Manager) UnitPath() string {
	if m.GOOS == "darwin" {
		return filepath.Join(m.UnitDir, m.Instance.Label()+".plist")
	}
	return filepath.Join(m.UnitDir, m.Instance.Unit())
}

// UnitArgv is the program and arguments the installed unit runs, as the
// service manager will read them. A unit this package cannot read is an error,
// and an absent one is fs.ErrNotExist.
func (m *Manager) UnitArgv() ([]string, error) {
	return unitProgramArgs(m.GOOS, m.UnitPath())
}

// label is the launchd label this manager's instance owns.
func (m *Manager) label() string { return m.Instance.Label() }

// unit is the systemd unit this manager's instance owns.
func (m *Manager) unit() string { return m.Instance.Unit() }

// domain is launchctl's gui domain for this user.
func (m *Manager) domain() string {
	return "gui/" + strconv.Itoa(m.UID)
}

// target is the launchctl service target inside the domain.
func (m *Manager) target() string {
	return m.domain() + "/" + m.label()
}

// Install writes the unit and makes the service run it. Over an existing
// install it rewrites the unit and restarts the service (decision 11).
func (m *Manager) Install(ctx context.Context, u UnitSpec) error {
	// The unit's label comes from its instance, so a spec installed through
	// another instance's manager would claim the wrong label. Refuse the
	// mismatch here, where nothing has been written.
	if u.instance() != m.Instance {
		return fmt.Errorf("daemon: unit for instance %q installed through the manager for %q", u.instance(), m.Instance)
	}
	// A value holding a line break would end the directive it is written on
	// and let the next line pose as a unit directive of its own. Nothing is
	// rendered or written for such a spec.
	if err := ValidateUnitSpec(u); err != nil {
		return err
	}
	if err := os.MkdirAll(u.Paths.Dir, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", u.Paths.Dir, err)
	}
	if err := os.MkdirAll(m.UnitDir, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", m.UnitDir, err)
	}
	rendered := SystemdUnit(u)
	if m.GOOS == "darwin" {
		rendered = LaunchdPlist(u)
	}
	path := m.UnitPath()
	if err := os.WriteFile(path, rendered, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}

	if m.GOOS == "darwin" {
		wasLoaded := m.loaded(ctx)
		if wasLoaded {
			// An agent that is already loaded keeps the old
			// program until it is unloaded and loaded again.
			if _, err := m.Run(ctx, "launchctl", "bootout", m.target()); err != nil {
				return fmt.Errorf("launchctl bootout: %w", err)
			}
		}
		if _, err := m.Run(ctx, "launchctl", "bootstrap", m.domain(), path); err != nil {
			if wasLoaded {
				// The bootout above already stopped a working agent,
				// so the error has to say the service is now down.
				return fmt.Errorf("launchctl bootstrap: %w (the agent was unloaded and is not running; `marshal daemon start` loads it again)", err)
			}
			return fmt.Errorf("launchctl bootstrap: %w", err)
		}
		return nil
	}

	// A unit left in the failed state — after a restart loop hit systemd's
	// start limit, say — refuses further starts until it is reset, and that
	// would make an install or adoption that already fixed the cause fail for
	// the old failure. reset-failed clears only the failure state and start
	// counter, never a running process.
	if _, err := m.Run(ctx, "systemctl", "--user", "daemon-reload"); err != nil {
		return fmt.Errorf("systemctl --user daemon-reload: %w", err)
	}
	if err := m.resetFailed(ctx); err != nil {
		return err
	}
	for _, args := range [][]string{
		{"--user", "enable", "--now", m.unit()},
		{"--user", "restart", m.unit()},
	} {
		if _, err := m.Run(ctx, "systemctl", args...); err != nil {
			return fmt.Errorf("systemctl %s: %w", strings.Join(args, " "), err)
		}
	}
	return nil
}

// resetFailed clears systemd's failed state and start counter for the unit.
// A unit with no failure state, or one systemd does not hold, is already
// clear: nothing is running for it to disturb.
func (m *Manager) resetFailed(ctx context.Context) error {
	out, err := m.Run(ctx, "systemctl", "--user", "reset-failed", m.unit())
	return tolerateNotLoaded("systemctl reset-failed", out, err)
}

// Start loads the service (decision 11).
func (m *Manager) Start(ctx context.Context) error {
	if m.GOOS == "darwin" {
		if m.loaded(ctx) {
			if _, err := m.Run(ctx, "launchctl", "kickstart", "-k", m.target()); err != nil {
				return fmt.Errorf("launchctl kickstart: %w", err)
			}
			return nil
		}
		if _, err := m.Run(ctx, "launchctl", "bootstrap", m.domain(), m.UnitPath()); err != nil {
			return fmt.Errorf("launchctl bootstrap: %w", err)
		}
		return nil
	}
	if err := m.resetFailed(ctx); err != nil {
		return err
	}
	if _, err := m.Run(ctx, "systemctl", "--user", "start", m.unit()); err != nil {
		return fmt.Errorf("systemctl start: %w", err)
	}
	return nil
}

// Stop unloads the service (decision 11). A service that is not loaded
// is already stopped.
func (m *Manager) Stop(ctx context.Context) error {
	if m.GOOS == "darwin" {
		out, err := m.Run(ctx, "launchctl", "bootout", m.target())
		return tolerateNotLoaded("launchctl bootout", out, err)
	}
	out, err := m.Run(ctx, "systemctl", "--user", "stop", m.unit())
	return tolerateNotLoaded("systemctl stop", out, err)
}

// Uninstall stops, disables and removes the unit, and keeps the data
// directory (decision 11).
func (m *Manager) Uninstall(ctx context.Context) error {
	if err := m.Stop(ctx); err != nil {
		return err
	}
	if m.GOOS == "linux" {
		out, err := m.Run(ctx, "systemctl", "--user", "disable", "--now", m.unit())
		if err := tolerateNotLoaded("systemctl disable", out, err); err != nil {
			return err
		}
	}
	if err := os.Remove(m.UnitPath()); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove %s: %w", m.UnitPath(), err)
	}
	return nil
}

// ServiceState is what the service manager reports. Its tags are the status
// document's (`daemon status --json`), the only place it is encoded.
type ServiceState struct {
	Installed bool `json:"installed"`
	Running   bool `json:"running"`
	PID       int  `json:"pid"`
}

// State reads the service manager's answer for the unit.
func (m *Manager) State(ctx context.Context) (ServiceState, error) {
	if m.GOOS == "darwin" {
		out, err := m.Run(ctx, "launchctl", "print", m.target())
		if err != nil {
			if notLoaded(out, err) {
				return ServiceState{}, nil
			}
			return ServiceState{}, fmt.Errorf("launchctl print: %w", err)
		}
		return parseLaunchdPrint(string(out)), nil
	}

	out, err := m.Run(ctx, "systemctl", "--user", "show", "--property=ActiveState,MainPID,LoadState", m.unit())
	if err != nil {
		if notLoaded(out, err) {
			return ServiceState{}, nil
		}
		return ServiceState{}, fmt.Errorf("systemctl show: %w", err)
	}
	return parseSystemctlShow(string(out)), nil
}

// loaded reports whether launchd holds the agent, which is what decides
// between bootstrap and kickstart.
func (m *Manager) loaded(ctx context.Context) bool {
	out, err := m.Run(ctx, "launchctl", "print", m.target())
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) != ""
}

// parseLaunchdPrint reads the lines launchctl print puts the state and
// the pid on.
func parseLaunchdPrint(out string) ServiceState {
	state := ServiceState{Installed: true}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		switch strings.TrimSpace(key) {
		case "state":
			state.Running = value == "running"
		case "pid":
			if pid, err := strconv.Atoi(value); err == nil {
				state.PID = pid
				state.Running = true
			}
		}
	}
	return state
}

// parseSystemctlShow reads ActiveState=, MainPID= and LoadState=.
//
// LoadState decides Installed; an ActiveState line alone does not.
// `systemctl --user show` on a unit that was never installed exits 0 and
// answers ActiveState=inactive, so without LoadState a fresh machine
// reports "stopped" for ever. An answer that omits LoadState falls back
// to the ActiveState test, so a systemd that cannot report it is not
// mistaken for an uninstalled unit.
func parseSystemctlShow(out string) ServiceState {
	state := ServiceState{}
	load, activeAnswered := "", false
	for _, line := range strings.Split(out, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch key {
		case "ActiveState":
			activeAnswered = true
			state.Running = value == "active"
		case "MainPID":
			if pid, err := strconv.Atoi(value); err == nil && pid > 0 {
				state.PID = pid
				state.Running = true
			}
		case "LoadState":
			load = value
		}
	}
	if load == "" {
		state.Installed = activeAnswered
	} else {
		state.Installed = load != "not-found"
	}
	if !state.Installed {
		state.Running, state.PID = false, 0
	}
	return state
}

// tolerateNotLoaded turns a "not loaded" or "not found" refusal into
// success: the wanted end state already holds.
func tolerateNotLoaded(what string, out []byte, err error) error {
	if err == nil {
		return nil
	}
	if notLoaded(out, err) {
		return nil
	}
	return fmt.Errorf("%s: %w", what, err)
}

// notLoaded recognises the answers the two service managers give for a
// unit they do not hold.
func notLoaded(out []byte, err error) bool {
	text := strings.ToLower(string(out))
	if err != nil {
		text += " " + strings.ToLower(err.Error())
	}
	for _, phrase := range []string{
		"not loaded",
		"not found",
		"could not find",
		"no such process",
		"not-found",
	} {
		if strings.Contains(text, phrase) {
			return true
		}
	}
	return false
}

// LingerState is systemd's per-user linger bit, as loginctl reports it.
// Supported is false on darwin, and on a Linux without loginctl: neither is
// a failure, so the caller can report the fact instead of failing.
type LingerState struct {
	Supported bool `json:"supported"`
	Enabled   bool `json:"enabled"`
}

// Linger reads the user's linger bit. It asks about m.UID rather than a user
// name: loginctl accepts either, and the UID is already how launchd is
// addressed.
func (m *Manager) Linger(ctx context.Context) (LingerState, error) {
	if m.GOOS != "linux" {
		return LingerState{}, nil
	}
	out, err := m.Run(ctx, "loginctl", "show-user", strconv.Itoa(m.UID), "-p", "Linger")
	if err != nil {
		// A machine with no loginctl, or no logind for this user, has no
		// linger bit to report. That is not a Marshal failure.
		if notLoaded(out, err) || errors.Is(err, exec.ErrNotFound) {
			return LingerState{}, nil
		}
		return LingerState{}, fmt.Errorf("loginctl show-user: %w", err)
	}
	state := LingerState{Supported: true}
	for _, line := range strings.Split(string(out), "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && key == "Linger" {
			state.Enabled = strings.TrimSpace(value) == "yes"
		}
	}
	return state, nil
}

// EnableLinger sets the user's linger bit.
func (m *Manager) EnableLinger(ctx context.Context) error {
	if m.GOOS != "linux" {
		return nil
	}
	if out, err := m.Run(ctx, "loginctl", "enable-linger", strconv.Itoa(m.UID)); err != nil {
		return fmt.Errorf("loginctl enable-linger: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}
