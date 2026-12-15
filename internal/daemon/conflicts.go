package daemon

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Claim is what one installed daemon instance asks of this machine: the
// socket it answers on, the loopback ports it publishes, the projects
// directory it serves and the service label it owns.
//
// Two instances may share a machine, but not any of these. A claim comes from
// the unit the install is about to write, or from the unit already on disk, so
// the comparison is with what a service manager will actually run rather than
// with a configuration file that may have changed since.
type Claim struct {
	Instance Instance
	Label    string
	Socket   string
	Ports    []string
	Projects string
}

// CheckCollisions refuses a unit that would collide with another instance's
// socket, published port, projects directory or service label. It is called
// before the unit is written, so a refused install leaves the machine alone.
func (m *Manager) CheckCollisions(u UnitSpec) error {
	if u.instance() != m.Instance {
		return fmt.Errorf("internal: unit for instance %q handed to the manager for %q", u.instance(), m.Instance)
	}
	return m.checkClaim(claimForSpec(u, m.Home))
}

// CheckInstalledCollisions refuses to start the installed unit when a sibling
// instance claims one of the same things. A unit that is not installed, or
// not readable by this package, has no claim to compare: the service manager
// is the authority on starting it.
func (m *Manager) CheckInstalledCollisions() error {
	argv, err := unitProgramArgs(m.GOOS, m.UnitPath())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return nil
	}
	return m.checkClaim(claimFromArgs(m.Instance, argv))
}

// claimForSpec is the claim a spec would make once installed.
func claimForSpec(u UnitSpec, home string) Claim {
	inst := u.instance()
	projects := strings.TrimSpace(u.ProjectsDir)
	if projects == "" {
		projects = inst.DefaultProjectsDir(home)
	}
	claim := Claim{
		Instance: inst,
		Label:    inst.Label(),
		Socket:   u.Paths.Socket,
		Projects: projects,
	}
	for _, addr := range []string{u.WebListen, u.PreviewListen} {
		claim.Ports = appendPort(claim.Ports, addr)
	}
	return claim
}

// claimFromArgs is the claim a rendered unit's program arguments describe.
func claimFromArgs(inst Instance, argv []string) Claim {
	claim := Claim{Instance: inst, Label: inst.Label()}
	for i := 0; i+1 < len(argv); i++ {
		switch argv[i] {
		case "--socket":
			claim.Socket = argv[i+1]
			i++
		case "--web-listen":
			claim.Ports = appendPort(claim.Ports, argv[i+1])
			i++
		case "--preview-addr":
			claim.Ports = appendPort(claim.Ports, argv[i+1])
			i++
		case "--projects-dir":
			claim.Projects = strings.TrimSpace(argv[i+1])
			i++
		}
	}
	return claim
}

// checkClaim compares ours with every other instance's installed unit.
func (m *Manager) checkClaim(ours Claim) error {
	siblings, err := m.siblingClaims()
	if err != nil {
		return err
	}
	for _, s := range siblings {
		if s.Instance == ours.Instance {
			// The same instance's earlier install is what this one replaces.
			continue
		}
		if ours.Socket != "" && s.Socket == ours.Socket {
			return fmt.Errorf("daemon instance %s already answers on %s; a second instance needs a socket of its own (marshal daemon install --instance NAME)", s.Instance, s.Socket)
		}
		if port := sharedPort(ours.Ports, s.Ports); port != "" {
			return fmt.Errorf("daemon instance %s already publishes port %s; two daemons on one machine need different ports (daemon.web_listen, daemon.preview_listen)", s.Instance, port)
		}
		if ours.Projects != "" && s.Projects == ours.Projects {
			return fmt.Errorf("daemon instance %s already serves the projects directory %s; give this instance a daemon.projects_dir of its own", s.Instance, s.Projects)
		}
		if ours.Label != "" && s.Label == ours.Label {
			return fmt.Errorf("daemon instance %s already owns the service label %s", s.Instance, s.Label)
		}
	}
	return nil
}

// siblingClaims reads every unit this package owns in the manager's unit
// directory except the instance's own.
func (m *Manager) siblingClaims() ([]Claim, error) {
	entries, err := os.ReadDir(m.UnitDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", m.UnitDir, err)
	}
	own := m.UnitPath()
	var claims []Claim
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		path := filepath.Join(m.UnitDir, entry.Name())
		if path == own {
			continue
		}
		inst, ok := instanceFromUnitFile(m.GOOS, entry.Name())
		if !ok {
			continue
		}
		argv, err := unitProgramArgs(m.GOOS, path)
		if err != nil {
			// A unit this package cannot read is not one it can compare;
			// the service manager is still the authority on it.
			continue
		}
		claim := claimFromArgs(inst, argv)
		// launchd loads the Label inside the plist, which is what a label
		// collision is about; the file name is only how this package finds
		// the file. A hand-edited plist can therefore carry another
		// instance's label, and the check has to see it.
		if label := unitLabel(m.GOOS, path); label != "" {
			claim.Label = label
		}
		claims = append(claims, claim)
	}
	return claims, nil
}

// unitLabel is the launchd Label a plist holds, or "" when the file names none
// (and on Linux, whose label is the unit file name).
func unitLabel(goos, path string) string {
	if goos != "darwin" {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	label, err := plistStringValue(data, "Label")
	if err != nil {
		return ""
	}
	return label
}

// instanceFromUnitFile answers the instance a unit file name names, and false
// for a file this package does not own.
func instanceFromUnitFile(goos, name string) (Instance, bool) {
	var middle string
	switch goos {
	case "darwin":
		if !strings.HasPrefix(name, Label) || !strings.HasSuffix(name, ".plist") {
			return "", false
		}
		middle = strings.TrimSuffix(strings.TrimPrefix(name, Label), ".plist")
		if middle == "" {
			return DefaultInstance, true
		}
		if !strings.HasPrefix(middle, ".") {
			return "", false
		}
		middle = strings.TrimPrefix(middle, ".")
	default:
		base := strings.TrimSuffix(Unit, ".service")
		if !strings.HasPrefix(name, base) || !strings.HasSuffix(name, ".service") {
			return "", false
		}
		middle = strings.TrimSuffix(strings.TrimPrefix(name, base), ".service")
		if middle == "" {
			return DefaultInstance, true
		}
		if !strings.HasPrefix(middle, "-") {
			return "", false
		}
		middle = strings.TrimPrefix(middle, "-")
	}
	// A name this package could not have written is not a sibling it can
	// compare, whatever the file is called.
	if middle == "" || !instanceNameRe.MatchString(middle) || reservedInstanceNames[middle] {
		return "", false
	}
	return Instance(middle), true
}

// unitProgramArgs reads the program arguments a unit file holds: the
// ExecStart words of a systemd unit, or the ProgramArguments array of a
// launchd plist. Both are written by this package, so both are read with the
// escaping it writes.
func unitProgramArgs(goos, path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if goos == "darwin" {
		return plistProgramArguments(data)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "ExecStart=") {
			return systemdWords(strings.TrimPrefix(line, "ExecStart="))
		}
	}
	return nil, fmt.Errorf("%s has no ExecStart", path)
}

// plistStringValue reads the string a plist holds under key.
func plistStringValue(src []byte, key string) (string, error) {
	dec := xml.NewDecoder(bytes.NewReader(src))
	for {
		tok, err := dec.Token()
		if err != nil {
			return "", err
		}
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "key" {
			continue
		}
		var name string
		if err := dec.DecodeElement(&name, &start); err != nil {
			return "", err
		}
		if name != key {
			continue
		}
		for {
			tok, err := dec.Token()
			if err != nil {
				return "", err
			}
			start, ok := tok.(xml.StartElement)
			if !ok || start.Name.Local != "string" {
				continue
			}
			var value string
			if err := dec.DecodeElement(&value, &start); err != nil {
				return "", err
			}
			return value, nil
		}
	}
}

// plistProgramArguments reads ProgramArguments out of a launchd plist.
func plistProgramArguments(src []byte) ([]string, error) {
	dec := xml.NewDecoder(bytes.NewReader(src))
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil, errors.New("the plist has no ProgramArguments")
		}
		if err != nil {
			return nil, err
		}
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "key" {
			continue
		}
		var key string
		if err := dec.DecodeElement(&key, &start); err != nil {
			return nil, err
		}
		if key != "ProgramArguments" {
			continue
		}
		return plistStringArray(dec)
	}
}

// plistStringArray reads the <string> elements of the next <array>.
func plistStringArray(dec *xml.Decoder) ([]string, error) {
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local != "array" {
				continue
			}
			var args []string
			for {
				inner, err := dec.Token()
				if err != nil {
					return nil, err
				}
				switch v := inner.(type) {
				case xml.StartElement:
					if v.Name.Local != "string" {
						continue
					}
					var text string
					if err := dec.DecodeElement(&text, &v); err != nil {
						return nil, err
					}
					args = append(args, text)
				case xml.EndElement:
					if v.Name.Local == "array" {
						return args, nil
					}
				}
			}
		case xml.EndElement:
			if t.Name.Local == "dict" {
				return nil, errors.New("the plist has no ProgramArguments array")
			}
		}
	}
}

// systemdWords splits one ExecStart line into its words: this package quotes
// every word, and escapes the backslash, the quote and the percent inside.
func systemdWords(line string) ([]string, error) {
	var words []string
	word := make([]byte, 0, 32)
	inWord, inQuote, escaped := false, false, false
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case escaped:
			word = append(word, c)
			escaped = false
			inWord = true
		case inQuote && c == '\\':
			escaped = true
		case c == '"':
			inQuote = !inQuote
			inWord = true
		case !inQuote && (c == ' ' || c == '\t'):
			if inWord {
				words = append(words, string(word))
				word = word[:0]
				inWord = false
			}
		default:
			// "%%" is the one escape systemd reads outside the two above.
			if inQuote && c == '%' && i+1 < len(line) && line[i+1] == '%' {
				word = append(word, '%')
				i++
			} else {
				word = append(word, c)
			}
			inWord = true
		}
	}
	if inQuote {
		return nil, errors.New("unterminated quote in ExecStart")
	}
	if inWord {
		words = append(words, string(word))
	}
	return words, nil
}

// appendPort adds addr's port when addr is a loopback address. A unix socket,
// a path, "" and "off" have no port to collide over.
func appendPort(ports []string, addr string) []string {
	if port := loopbackPort(addr); port != "" {
		ports = append(ports, port)
	}
	return ports
}

// loopbackPort is a listener address's port, or "" when the address names
// none.
func loopbackPort(addr string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" || addr == "off" || addr == "unix" ||
		strings.HasPrefix(addr, "/") || strings.HasPrefix(addr, "unix:") {
		return ""
	}
	i := strings.LastIndexByte(addr, ':')
	if i < 0 {
		return ""
	}
	port := addr[i+1:]
	if _, err := strconv.Atoi(port); err != nil {
		return ""
	}
	// Port 0 is "give me any free port": the kernel picks one, so the address
	// never collides with another listener and must not be reported as if it
	// had. Without this, two instances configured with :0 look like one
	// conflict over a port neither of them holds.
	if port == "0" {
		return ""
	}
	return port
}

// sharedPort answers the first port both claims publish.
func sharedPort(a, b []string) string {
	for _, left := range a {
		for _, right := range b {
			if left == right {
				return left
			}
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// the installed unit
// ---------------------------------------------------------------------------

// InstalledSpec reads the unit this instance already has back into a spec: the
// program it runs, the arguments it was installed with and the environment
// those arguments are run in. ok is false when the instance has no unit file.
//
// It exists for the first adoption, which must carry a running unit's own
// resources — its instance, configuration, collision identity, service
// arguments and the webbridge whose directory holds the Studio — forward,
// rather than inferring them from the build a candidate was staged from.
func (m *Manager) InstalledSpec() (UnitSpec, bool, error) {
	argv, err := m.UnitArgv()
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return UnitSpec{}, false, nil
		}
		return UnitSpec{}, false, fmt.Errorf("read %s: %w", m.UnitPath(), err)
	}
	// A unit that already starts the launcher carries its webbridge invocation
	// after `--`; that is what holds the service arguments, not the launcher's
	// own.
	if entry, managed := launcherEntry(argv); managed {
		argv = entry.Args
	}
	spec, err := specFromArgs(m.Instance, argv, m.Home)
	if err != nil {
		return UnitSpec{}, false, fmt.Errorf("read %s: %w", m.UnitPath(), err)
	}
	env, err := unitEnvironment(m.GOOS, m.UnitPath())
	if err != nil {
		return UnitSpec{}, false, fmt.Errorf("read %s: %w", m.UnitPath(), err)
	}
	spec.Env = env
	return spec, true, nil
}

// CheckFirstAdoption refuses an ordinary install that would rewrite a running
// unit installed before managed generations.
//
// Such a unit has no verified pair for the stable launcher to run, so replacing
// it while it serves would leave the daemon unable to start again. The refusal
// comes before anything is written and names the two ways forward: stop the
// service, or stage a candidate and adopt it explicitly.
func (m *Manager) CheckFirstAdoption(ctx context.Context, u UnitSpec) error {
	if u.Launch != nil {
		return nil
	}
	argv, err := m.UnitArgv()
	if err != nil {
		// No readable installed unit: nothing is running under it.
		return nil
	}
	if _, managed := launcherEntry(argv); managed {
		return nil
	}
	state, err := m.State(ctx)
	if err != nil {
		return fmt.Errorf("read the marshal daemon service: %w", err)
	}
	if !state.Running {
		// A stopped legacy unit is not serving anything, so rewriting it
		// loses no live service.
		return nil
	}
	return fmt.Errorf("the running daemon in %s was installed before managed generations, so replacing its unit underneath it would leave nothing verified to start; stop it with `marshal daemon stop` first, or stage the candidate with `marshal daemon stage --from DIR` and migrate this unit with `marshal daemon install --adopt-generation`", m.UnitPath())
}

// launcherEntry reports whether argv already starts the stable launcher, and
// which invocation it names.
func launcherEntry(argv []string) (LaunchEntry, bool) {
	if len(argv) < 3 || argv[1] != "daemon" || argv[2] != LaunchGenerationCommand {
		return LaunchEntry{}, false
	}
	entry, err := ParseLaunchGeneration(argv[2:])
	if err != nil {
		return LaunchEntry{}, false
	}
	return entry, true
}

// specFromArgs is the spec a rendered unit's program arguments describe.
//
// Each flag the spec owns (ownedFlags) is read into its field. Every other
// argument — a flag only the installed unit knows, with its value — is kept
// exactly as written and in order in Carried, so rendering the spec again
// neither drops nor reorders it. The spec's own flags are then rendered in
// their canonical order, and a flag that is both owned and present is
// rendered once, from the field.
func specFromArgs(inst Instance, argv []string, home string) (UnitSpec, error) {
	if len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
		return UnitSpec{}, errors.New("the unit names no program")
	}
	spec := UnitSpec{Instance: inst, Webbridge: argv[0], Paths: PathsForInstance(home, inst)}
	secretsLocal := false
	for i := 1; i < len(argv); i++ {
		name, value, inline := argv[i], "", false
		if key, v, ok := strings.Cut(argv[i], "="); ok && strings.HasPrefix(key, "--") {
			name, value, inline = key, v, true
		}
		takesValue, owned := ownedFlags[name]
		if name == "--secrets" {
			takesValue, owned = true, true
		}
		if !owned {
			spec.Carried = append(spec.Carried, argv[i])
			continue
		}
		if takesValue && !inline && i+1 < len(argv) && !strings.HasPrefix(argv[i+1], "--") {
			i++
			value = argv[i]
		}
		switch name {
		case "--socket":
			spec.Paths.Socket = value
		case "--state-dir":
			spec.Paths.StateDir = value
		case "--workspace":
			spec.Paths.Registry = value
		case "--marshal-bin":
			spec.Marshal = value
		case "--idle-session-timeout":
			if d, err := time.ParseDuration(value); err == nil {
				spec.IdleSessionTimeout = d
			}
		case "--egress":
			spec.Egress = value == "on"
		case "--web-listen":
			spec.WebListen = value
		case "--web-group":
			spec.WebGroup = value
		case "--public-url":
			spec.PublicURL = value
		case "--preview-addr":
			spec.PreviewListen = value
		case "--preview-url":
			spec.PreviewURL = value
		case "--projects-dir":
			spec.ProjectsDir = value
		case "--studio-dir":
			spec.StudioDir = value
		case "--web-identity-header":
			spec.WebIdentityHeader = value
		case "--web-identity-name-header":
			spec.WebIdentityNameHeader = value
		case "--web-proxy-secret-file":
			spec.WebProxySecretFile = value
		case "--agent-transport":
			spec.AgentTransport = value
		case "--studio-drain-control":
			spec.StudioDrainControl = true
		case "--audit-retention-days":
			if days, err := strconv.Atoi(value); err == nil {
				// A pointer, so an explicit 0 ("keep everything") is told
				// from a unit that names no value at all. A unit whose number
				// this is not keeps the flag as the operator's own argument
				// rather than silently dropping it.
				spec.AuditRetentionDays = &days
			} else {
				spec.Carried = append(spec.Carried, name, value)
			}
		case "--secrets":
			// The spec renders --secrets only as "local" beside a key file; any
			// other backend is the unit's own and is carried as written.
			if value == "local" {
				secretsLocal = true
			} else {
				spec.Carried = append(spec.Carried, name, value)
			}
		case "--secrets-key-file":
			spec.SecretsKey = value
			spec.Paths.SecretsKey = value
		}
	}
	if secretsLocal && spec.SecretsKey == "" {
		// A local backend with no key file would render as neither flag.
		spec.Carried = append(spec.Carried, "--secrets", "local")
	}
	return spec, nil
}

// unitEnvironment is the environment a rendered unit runs with: the
// Environment= lines of a systemd unit, or the EnvironmentVariables dictionary
// of a launchd plist.
func unitEnvironment(goos, path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if goos == "darwin" {
		return plistEnvironment(data)
	}
	env := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "Environment=") {
			continue
		}
		words, err := systemdWords(strings.TrimPrefix(line, "Environment="))
		if err != nil || len(words) != 1 {
			continue
		}
		if key, value, ok := strings.Cut(words[0], "="); ok {
			env[key] = value
		}
	}
	if len(env) == 0 {
		return nil, nil
	}
	return env, nil
}

// plistEnvironment reads the EnvironmentVariables dictionary out of a plist.
func plistEnvironment(src []byte) (map[string]string, error) {
	dec := xml.NewDecoder(bytes.NewReader(src))
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "key" {
			continue
		}
		var key string
		if err := dec.DecodeElement(&key, &start); err != nil {
			return nil, err
		}
		if key != "EnvironmentVariables" {
			continue
		}
		return plistStringDict(dec)
	}
}

// plistStringDict reads the next <dict>'s key/string pairs.
func plistStringDict(dec *xml.Decoder) (map[string]string, error) {
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if start.Name.Local == "dict" {
			break
		}
	}
	env := map[string]string{}
	key := ""
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "key":
				var name string
				if err := dec.DecodeElement(&name, &t); err != nil {
					return nil, err
				}
				key = name
			case "string":
				var value string
				if err := dec.DecodeElement(&value, &t); err != nil {
					return nil, err
				}
				if key != "" {
					env[key] = value
				}
				key = ""
			}
		case xml.EndElement:
			if t.Name.Local == "dict" {
				if len(env) == 0 {
					return nil, nil
				}
				return env, nil
			}
		}
	}
}
