// Package verification owns the approved, host-managed check profiles a
// Factory pre-publish check or an acceptance criterion may name (design D1).
//
// A profile is declared once, by the user, in the user-global config: an argv
// vector, the canonical projects it is allowed to run on, the workspace
// capability it needs, its limits and optional immutable image identity. A
// project, a plan or a request may select one of those names — nothing more.
// They cannot supply an executable path, flags, scripts or environment
// overrides; a name resolves to a descriptor the host computes, and that
// descriptor (including its settings digest) is what an approval freezes.
//
// The package is deliberately dependency-free beyond the standard library:
// web/ is standard-library-only and the bridge mirrors these wire shapes
// itself; the agent side converts them at its edges.
package verification

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// CapabilityIsolatedCheckout is the workspace capability the shipped runner
// implements: a disposable checkout of the exact committed candidate, created
// in a private temporary directory, with process cancellation and no ambient
// credentials. A profile that names a capability the host cannot meet is
// unavailable rather than run without it.
const CapabilityIsolatedCheckout = "isolated-checkout"

// The shipped limits for a check profile. A profile may narrow them (a shorter
// timeout) but not widen them: the pre-publish check has a hard 120-second
// deadline (design D2).
const (
	DefaultTimeoutSeconds = 120
	MaxTimeoutSeconds     = 120
	MaxArgv               = 32
	MaxArgBytes           = 4096
	MaxProjects           = 32
	// MaxCases bounds the stable case IDs one profile may declare, and
	// MaxCaseIDLength bounds one case ID. A Factory acceptance criterion names
	// one of these cases (design D4).
	MaxCases        = 32
	MaxCaseIDLength = 128
)

// The verdicts one run can reach (design D1). Pending and running are
// controller states; the runner answers only terminal ones.
const (
	VerdictPassed      = "passed"
	VerdictFailed      = "failed"
	VerdictUnavailable = "unavailable"
	VerdictTimedOut    = "timed_out"
	VerdictInterrupted = "interrupted"
)

// The exit reasons a run carries beside its verdict, so a test failure is
// distinguishable from a setup failure and a timeout from a kill.
const (
	ExitReasonPassed         = "passed"
	ExitReasonTestFailed     = "test_failed"
	ExitReasonSetupFailed    = "setup_failed"
	ExitReasonTimedOut       = "timed_out"
	ExitReasonInterrupted    = "interrupted"
	ExitReasonProfileChanged = "profile_changed"
	ExitReasonUnknownProfile = "unknown_profile"
	ExitReasonNotAllowed     = "project_not_allowed"
	ExitReasonUnavailable    = "unavailable"
)

// Profile is one catalog entry as the user authored it: the name a plan or
// project default may select and the host-managed settings behind it.
type Profile struct {
	Name string
	// Argv is the executable and its arguments. Argv[0] must be a program name
	// resolved from the host's PATH or an absolute path; a relative path is
	// refused, so a checkout can neither supply nor replace the program.
	Argv []string
	// Projects are the canonical project roots the user explicitly allowed
	// this profile on. A profile with none is allowed nowhere.
	Projects []string
	// TimeoutSeconds bounds one run. Zero means DefaultTimeoutSeconds; a value
	// above MaxTimeoutSeconds is refused rather than clamped.
	TimeoutSeconds int
	// Capability names the workspace capability the check requires. Empty
	// means CapabilityIsolatedCheckout.
	Capability string
	// Image optionally names an immutable image identity the check requires.
	Image string
	// Cases are the stable test case IDs this profile defines. A Factory
	// acceptance criterion names one of them; a case the profile does not
	// declare is refused rather than frozen. Empty keeps an existing profile's
	// digest unchanged, so a catalog authored before cases existed keeps the
	// same settings digest.
	Cases []string
}

// Catalog is the user-global set of profiles, in declaration order.
type Catalog []Profile

// Validate refuses a profile that could not be run safely as stated.
func (p Profile) Validate() error {
	name := strings.TrimSpace(p.Name)
	if name == "" {
		return errors.New("verification profile: name is required")
	}
	if name != p.Name || strings.ContainsAny(name, " \t\r\n/") {
		return fmt.Errorf("verification profile %q: the name must be one non-empty token", p.Name)
	}
	if len(p.Argv) == 0 {
		return fmt.Errorf("verification profile %q: command is required", p.Name)
	}
	if len(p.Argv) > MaxArgv {
		return fmt.Errorf("verification profile %q: at most %d arguments are allowed", p.Name, MaxArgv)
	}
	for n, arg := range p.Argv {
		if strings.ContainsRune(arg, '\x00') {
			return fmt.Errorf("verification profile %q: argument %d contains a NUL byte", p.Name, n)
		}
		if len(arg) > MaxArgBytes {
			return fmt.Errorf("verification profile %q: argument %d is too long", p.Name, n)
		}
	}
	prog := p.Argv[0]
	if strings.TrimSpace(prog) == "" {
		return fmt.Errorf("verification profile %q: command names an empty program", p.Name)
	}
	if strings.ContainsRune(prog, filepath.Separator) && !filepath.IsAbs(prog) {
		return fmt.Errorf("verification profile %q: the program must be absolute or found on PATH, not relative to a checkout", p.Name)
	}
	if p.TimeoutSeconds < 0 || p.TimeoutSeconds > MaxTimeoutSeconds {
		return fmt.Errorf("verification profile %q: timeout_seconds must be between 1 and %d", p.Name, MaxTimeoutSeconds)
	}
	if p.Capability != "" && p.Capability != CapabilityIsolatedCheckout {
		return fmt.Errorf("verification profile %q: unsupported capability %q", p.Name, p.Capability)
	}
	if len(p.Projects) == 0 {
		return fmt.Errorf("verification profile %q: at least one allowed project is required", p.Name)
	}
	if len(p.Projects) > MaxProjects {
		return fmt.Errorf("verification profile %q: at most %d projects are allowed", p.Name, MaxProjects)
	}
	for _, root := range p.Projects {
		if !filepath.IsAbs(strings.TrimSpace(root)) {
			return fmt.Errorf("verification profile %q: every allowed project must be an absolute path", p.Name)
		}
	}
	if len(p.Cases) > MaxCases {
		return fmt.Errorf("verification profile %q: at most %d cases may be declared", p.Name, MaxCases)
	}
	seenCase := make(map[string]bool, len(p.Cases))
	for _, id := range p.Cases {
		if !ValidCaseID(id) {
			return fmt.Errorf("verification profile %q: case %q is not a stable case identifier", p.Name, id)
		}
		if seenCase[id] {
			return fmt.Errorf("verification profile %q: case %q is declared more than once", p.Name, id)
		}
		seenCase[id] = true
	}
	return nil
}

// ValidCaseID reports whether id is a stable test case identifier a profile may
// declare and a Factory acceptance criterion may name: bounded, and made of
// letters, digits and the punctuation test names use, never whitespace or a
// path separator.
func ValidCaseID(id string) bool {
	if id == "" || len(id) > MaxCaseIDLength {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.', r == '_', r == '-', r == ':':
		default:
			return false
		}
	}
	return true
}

// HasCase reports whether the profile declares the given stable case ID.
func (p Profile) HasCase(id string) bool {
	for _, declared := range p.Cases {
		if declared == id {
			return true
		}
	}
	return false
}

// EffectiveTimeout is the bound the profile runs under.
func (p Profile) EffectiveTimeout() int {
	if p.TimeoutSeconds <= 0 {
		return DefaultTimeoutSeconds
	}
	if p.TimeoutSeconds > MaxTimeoutSeconds {
		return MaxTimeoutSeconds
	}
	return p.TimeoutSeconds
}

// EffectiveCapability is the capability name the profile requires.
func (p Profile) EffectiveCapability() string {
	if p.Capability == "" {
		return CapabilityIsolatedCheckout
	}
	return p.Capability
}

// CanonicalRoot resolves a project root to the canonical absolute path the
// catalog matches: cleaned, absolute and with symlinks resolved where the path
// exists. Two spellings of one project therefore compare equal, and a
// checkout cannot pass a lookalike path for an allowed project.
func CanonicalRoot(root string) (string, error) {
	root = strings.TrimSpace(root)
	if root == "" {
		return "", errors.New("project root is empty")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = filepath.Clean(resolved)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	return abs, nil
}

// Descriptor is the resolved, freezeable description of one profile. An
// approval freezes it server-side, including Digest, and every subsequent
// revision carries the same descriptor; a catalog change later produces a
// descriptor with a different Digest, which is refused as changed rather than
// run under the older approval.
type Descriptor struct {
	Name string `json:"name"`
	// Argv and Projects are carried so a frozen descriptor is self-describing
	// and its Digest can be recomputed from it.
	Argv       []string `json:"argv"`
	Projects   []string `json:"projects,omitempty"`
	Capability string   `json:"workspaceCapability"`
	Timeout    int      `json:"timeoutSeconds"`
	// Executable is the resolved host path of Argv[0] and ExecutableDigest the
	// SHA-256 of its bytes at resolution time. The runner verifies both again
	// immediately before execution, so a checkout or a PATH change cannot
	// substitute another program between approval and run.
	Executable       string `json:"executable,omitempty"`
	ExecutableDigest string `json:"executableDigest,omitempty"`
	Image            string `json:"image,omitempty"`
	// Digest is the settings digest over every load-bearing field above,
	// including the executable digest.
	Digest string `json:"digest"`
	// Available is false when the profile cannot run on this host as resolved
	// (for example its executable is missing); Reason says why. Neither is part
	// of the digest, so availability changing never masquerades as a changed
	// profile.
	Available bool     `json:"available"`
	Reason    string   `json:"reason,omitempty"`
	Cases     []string `json:"cases,omitempty"`
}

// digestInput is the exact material the settings digest binds. Adding a field
// here is an explicit decision: it changes every profile's Digest, except that
// Cases is omitted when empty so a profile authored before cases existed keeps
// the digest it already had.
type digestInput struct {
	Name             string   `json:"name"`
	Argv             []string `json:"argv"`
	Projects         []string `json:"projects"`
	Capability       string   `json:"workspaceCapability"`
	Timeout          int      `json:"timeoutSeconds"`
	ExecutableDigest string   `json:"executableDigest"`
	Image            string   `json:"image"`
	Cases            []string `json:"cases,omitempty"`
}

// SettingsDigest computes the digest the frozen descriptor carries.
func SettingsDigest(d Descriptor) string {
	projects := make([]string, 0, len(d.Projects))
	for _, root := range d.Projects {
		if canonical, err := CanonicalRoot(root); err == nil {
			projects = append(projects, canonical)
		} else {
			projects = append(projects, filepath.Clean(root))
		}
	}
	raw, _ := json.Marshal(digestInput{
		Name:             d.Name,
		Argv:             d.Argv,
		Projects:         projects,
		Capability:       d.Capability,
		Timeout:          d.Timeout,
		ExecutableDigest: d.ExecutableDigest,
		Image:            d.Image,
		Cases:            d.Cases,
	})
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Lookup resolves a program name to its absolute path and the SHA-256 digest
// of its bytes. It is injectable so tests never depend on the host's toolchain
// and a production resolution always inspects the actual file.
type Lookup func(program string) (path, digest string, err error)

// HostLookup is the production lookup: an absolute path or PATH resolution
// (never relative to any checkout), checked for executability, hashed.
func HostLookup(program string) (string, string, error) {
	path := program
	if !filepath.IsAbs(path) {
		found, err := exec.LookPath(program)
		if err != nil {
			return "", "", fmt.Errorf("executable %q was not found on PATH", program)
		}
		if !filepath.IsAbs(found) {
			abs, aerr := filepath.Abs(found)
			if aerr != nil {
				return "", "", aerr
			}
			found = abs
		}
		path = found
	}
	path = filepath.Clean(path)
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", "", fmt.Errorf("executable %q is not there", path)
		}
		return "", "", fmt.Errorf("executable %q cannot be read: %v", path, err)
	}
	if info.IsDir() {
		return "", "", fmt.Errorf("executable %q is a directory", path)
	}
	if info.Mode().Perm()&0o111 == 0 {
		return "", "", fmt.Errorf("executable %q is not executable", path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", "", fmt.Errorf("executable %q cannot be read: %v", path, err)
	}
	sum := sha256.Sum256(raw)
	return path, "sha256:" + hex.EncodeToString(sum[:]), nil
}

// Describe resolves a profile into its descriptor. A validation failure or an
// unresolved executable still returns a descriptor whose Digest and Available
// account for what was resolved; the error is returned for the caller to
// refuse approval or report capability.
func Describe(p Profile, lookup Lookup) (Descriptor, error) {
	if lookup == nil {
		lookup = HostLookup
	}
	d := Descriptor{
		Name:       p.Name,
		Argv:       append([]string(nil), p.Argv...),
		Projects:   make([]string, 0, len(p.Projects)),
		Capability: p.EffectiveCapability(),
		Timeout:    p.EffectiveTimeout(),
		Image:      p.Image,
		Cases:      append([]string(nil), p.Cases...),
	}
	for _, root := range p.Projects {
		if canonical, err := CanonicalRoot(root); err == nil {
			d.Projects = append(d.Projects, canonical)
		} else {
			d.Projects = append(d.Projects, filepath.Clean(root))
		}
	}
	if err := p.Validate(); err != nil {
		d.Reason = err.Error()
		d.Digest = SettingsDigest(d)
		return d, err
	}
	if len(d.Argv) > 0 {
		path, digest, err := lookup(d.Argv[0])
		if err != nil {
			d.Reason = err.Error()
			d.Digest = SettingsDigest(d)
			return d, err
		}
		d.Executable = path
		d.ExecutableDigest = digest
	}
	d.Available = true
	d.Digest = SettingsDigest(d)
	return d, nil
}

// Find answers the named profile in the catalog.
func (c Catalog) Find(name string) (Profile, bool) {
	for _, p := range c {
		if p.Name == name {
			return p, true
		}
	}
	return Profile{}, false
}

// Allows reports whether the profile explicitly allows the canonical project
// root. A symlink or a differently spelled path is canonicalised before the
// comparison; an unresolvable root is not allowed.
func (p Profile) Allows(root string) bool {
	canonical, err := CanonicalRoot(root)
	if err != nil {
		return false
	}
	for _, allowed := range p.Projects {
		if a, err := CanonicalRoot(allowed); err == nil && a == canonical {
			return true
		}
	}
	return false
}

// Resolve selects the named profile from the catalog, checks that the catalog
// explicitly allows it on the canonical project, and returns the frozen
// descriptor. Unknown names, profiles not allowed on the project, invalid
// profile settings and unresolved executables are all refused with a reason a
// person can act on.
func Resolve(c Catalog, name, projectRoot string, lookup Lookup) (Descriptor, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Descriptor{}, errors.New("verification profile: name is required")
	}
	p, ok := c.Find(name)
	if !ok {
		return Descriptor{}, fmt.Errorf("%w: verification profile %q is not in the user config catalog", ErrUnknownProfile, name)
	}
	canonical, err := CanonicalRoot(projectRoot)
	if err != nil {
		return Descriptor{}, fmt.Errorf("verification profile %q: %w", name, err)
	}
	if !p.Allows(canonical) {
		return Descriptor{}, fmt.Errorf("%w: verification profile %q is not allowed on %s", ErrProjectNotAllowed, name, canonical)
	}
	d, err := Describe(p, lookup)
	if err != nil {
		return d, fmt.Errorf("verification profile %q is unavailable: %w", name, err)
	}
	return d, nil
}

// The typed errors Resolve returns, so callers can classify the refusal.
var (
	ErrUnknownProfile    = errors.New("verification profile unknown")
	ErrProjectNotAllowed = errors.New("verification profile not allowed on project")
	ErrProfileChanged    = errors.New("verification profile changed since approval")
)

// VerifyDescriptor re-resolves a frozen descriptor against the current catalog
// for the canonical project and reports whether the profile is unchanged. A
// changed setting, project list or executable digest is a change: the frozen
// descriptor is not silently updated, and the caller reports unavailable
// instead of running a check the approval did not select.
//
// Reserved for Plan 4's criterion freezing, where a revision re-checks the
// descriptors it carries; Plan 1's refusal path is the settings-version catalog
// digest at approval and LookupByDigest at run time, so today only the config
// tests exercise this directly.
func VerifyDescriptor(frozen Descriptor, c Catalog, projectRoot string, lookup Lookup) (Descriptor, bool, error) {
	p, ok := c.Find(frozen.Name)
	if !ok {
		return frozen, false, fmt.Errorf("%w: verification profile %q is not in the user config catalog", ErrUnknownProfile, frozen.Name)
	}
	canonical, err := CanonicalRoot(projectRoot)
	if err != nil {
		return frozen, false, err
	}
	if !p.Allows(canonical) {
		return frozen, false, fmt.Errorf("%w: verification profile %q is not allowed on %s", ErrProjectNotAllowed, frozen.Name, canonical)
	}
	current, err := Describe(p, lookup)
	if err != nil {
		return current, false, err
	}
	if current.Digest != frozen.Digest {
		return current, false, fmt.Errorf("verification profile %q changed since approval (approved %s, now %s)", frozen.Name, frozen.Digest, current.Digest)
	}
	return current, true, nil
}

// LookupByDigest finds the catalog profile whose resolved descriptor has the
// requested digest, for the canonical project. The runner is handed a digest,
// never a command; this is the only way a command reaches it, and a catalog
// that changed since approval matches nothing.
func LookupByDigest(c Catalog, digest, projectRoot string, lookup Lookup) (Descriptor, error) {
	canonical, err := CanonicalRoot(projectRoot)
	if err != nil {
		return Descriptor{}, err
	}
	allowed := 0
	for _, p := range c {
		if !p.Allows(canonical) {
			continue
		}
		allowed++
		d, err := Describe(p, lookup)
		if err != nil {
			continue
		}
		if d.Digest == digest {
			return d, nil
		}
	}
	if allowed == 0 {
		return Descriptor{}, fmt.Errorf("%w: no verification profile is allowed on this project", ErrUnknownProfile)
	}
	return Descriptor{}, fmt.Errorf("%w: no verification profile matches digest %s for this project", ErrProfileChanged, digest)
}
