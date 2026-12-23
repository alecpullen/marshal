package ocr

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// GrantPolicyVersion identifies the nonsecret grant policy a profile digest
// freezes: the invocation shape (D3), its budgets and its rule handling.
// Changing any of them bumps this string, invalidating every earlier digest
// until reapproved.
const GrantPolicyVersion = "ocr-grant/v1"

// The invocation shape a digest freezes, matching prepare/buildConfig in
// invocation.go. They are repeated here so a change there that is not reflected
// here shows up as a changed digest once the version is bumped.
const (
	grantEffort      = "low"
	grantConcurrency = 2
	grantMaxTokens   = 150000
	grantWallMS      = int64(MaxWallTime / time.Millisecond)
)

// The profile resolution failure codes (D2).
const (
	// CodeProfileDenied reports that the trusted project is not in the
	// profile's explicitly allowed canonical project roots.
	CodeProfileDenied Code = "profile_denied"
	// CodeProfileChanged reports that a supplied profile digest no longer
	// matches the profile's current digest.
	CodeProfileChanged Code = "profile_changed"
	// CodeSecretMissing reports that the profile's explicitly named host
	// environment variable is absent or empty at invocation.
	CodeSecretMissing Code = "secret_missing"
	// CodeIdentityUnavailable reports that the driver-owned identity of the
	// trusted project could not be established, so execution is declined.
	CodeIdentityUnavailable Code = "identity_unavailable"
)

// SecretLookup resolves an explicitly named host environment variable at
// invocation time. It is injected so no secret is read at config load, persisted
// or frozen into a digest, and tests never read the developer's environment.
type SecretLookup func(name string) (string, bool)

// ProfileSpec is one user-global [ocr.profiles.NAME] entry, as the config layer
// parsed it. NonSecret values are frozen into the profile digest; the secret's
// value never is — only the name of the variable that supplies it.
type ProfileSpec struct {
	Alias        string
	Binary       string
	BinarySHA256 string
	Version      string
	Provider     string
	Model        string
	Endpoint     string
	SecretEnv    string
	Rule         string
	RuleSHA256   string
	// Projects are the canonical absolute project roots this profile is
	// explicitly allowed on.
	Projects []string
	// Limits are what one run of this profile may spend. A zero field is the
	// default.
	Limits Limits
}

// ProjectIdentity is the driver-owned identity of the trusted project an OCR
// grant is bound to: the canonical root the host's trust store keys on. It is
// never a remote URL supplied by a checkout, and an empty or unresolvable root
// is unavailable, so execution declines (D2).
type ProjectIdentity struct {
	Root string
}

// Grant is a profile verified for one trusted project at invocation: the
// invocation Profile the runner takes, the alias, the frozen digest, and the
// canonical project root it is bound to.
type Grant struct {
	Alias   string
	Digest  string
	Project string
	Profile Profile
}

// Digest returns the canonical SHA-256 over the profile's nonsecret settings
// and the policy version. The secret's value is never hashed; only the name of
// the variable that supplies it.
func (s ProfileSpec) Digest() string {
	return profileDigestFor(s, GrantPolicyVersion)
}

// profileDigestFor is Digest with an explicit policy version, so a test can pin
// that the policy version is frozen into the digest.
func profileDigestFor(s ProfileSpec, policy string) string {
	projects := make([]string, 0, len(s.Projects))
	for _, p := range s.Projects {
		if p == "" {
			continue
		}
		projects = append(projects, canonicalOrClean(p))
	}
	sort.Strings(projects)
	// Deduplicate while preserving the sorted order.
	if len(projects) > 1 {
		out := projects[:1]
		for _, p := range projects[1:] {
			if p != out[len(out)-1] {
				out = append(out, p)
			}
		}
		projects = out
	}
	binaryPath := ""
	if s.Binary != "" {
		binaryPath = filepath.Clean(s.Binary)
	}
	rulePath := ""
	if s.Rule != "" {
		rulePath = filepath.Clean(s.Rule)
	}
	lim := s.Limits.resolved()
	payload := struct {
		Policy          string   `json:"policy"`
		Alias           string   `json:"alias"`
		Binary          string   `json:"binary"`
		BinarySHA256    string   `json:"binary_sha256"`
		Version         string   `json:"version"`
		Provider        string   `json:"provider"`
		Model           string   `json:"model"`
		Endpoint        string   `json:"endpoint"`
		SecretEnv       string   `json:"secret_env"`
		Rule            string   `json:"rule"`
		RuleSHA256      string   `json:"rule_sha256"`
		Projects        []string `json:"projects"`
		Effort          string   `json:"effort"`
		Concurrency     int      `json:"concurrency"`
		MaxTokensBudget int      `json:"max_tokens_budget"`
		WallMS          int64    `json:"wall_ms"`
		MaxStdoutBytes  int      `json:"max_stdout_bytes"`
		MaxStderrBytes  int      `json:"max_stderr_bytes"`
		MaxBackground   int      `json:"max_background_bytes"`
		MaxEvidence     int      `json:"max_evidence_bytes"`
		MaxFindings     int      `json:"max_findings"`
	}{
		Policy:          policy,
		Alias:           s.Alias,
		Binary:          binaryPath,
		BinarySHA256:    strings.ToLower(s.BinarySHA256),
		Version:         s.Version,
		Provider:        s.Provider,
		Model:           s.Model,
		Endpoint:        s.Endpoint,
		SecretEnv:       s.SecretEnv,
		Rule:            rulePath,
		RuleSHA256:      strings.ToLower(s.RuleSHA256),
		Projects:        projects,
		Effort:          grantEffort,
		Concurrency:     lim.Concurrency,
		MaxTokensBudget: lim.MaxTokens,
		WallMS:          int64(lim.Timeout / time.Millisecond),
		MaxStdoutBytes:  MaxStdoutBytes,
		MaxStderrBytes:  MaxStderrBytes,
		MaxBackground:   MaxBackgroundBytes,
		MaxEvidence:     MaxEvidenceBytes,
		MaxFindings:     MaxFindings,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ResolveProfile verifies spec for the trusted project identity, verifies the
// executable and rule file still hash to their pinned digests, resolves the
// explicitly named secret through lookup, and returns the invocation Profile
// and its frozen digest.
//
// It declines when the identity is unavailable, the project is not in the
// profile's allowed canonical roots, the binary or rule digest no longer
// matches, or the named secret is missing.
func ResolveProfile(spec ProfileSpec, identity ProjectIdentity, lookup SecretLookup) (Grant, error) {
	root, err := canonicalTrustedRoot(identity.Root)
	if err != nil {
		return Grant{}, err
	}
	if !profileAllowsProject(spec, root) {
		return Grant{}, errorWith(CodeProfileDenied)
	}
	prof, err := validateProfile(spec, root, lookup)
	if err != nil {
		return Grant{}, err
	}
	return Grant{
		Alias:   spec.Alias,
		Digest:  spec.Digest(),
		Project: root,
		Profile: prof,
	}, nil
}

// LocalStatus reports whether the profile's local prerequisites hold on this
// host without binding it to a project or contacting a provider: valid
// fields, an executable and rule file that still hash to their pinned
// digests, and a named secret that resolves. It resolves no project grant.
func LocalStatus(spec ProfileSpec, lookup SecretLookup) error {
	_, err := validateProfile(spec, "", lookup)
	return err
}

// validateProfile checks a profile's non-project prerequisites. An empty root
// skips the checkout-confinement checks (LocalStatus has no project); a real
// root also rejects a binary or rule file inside the trusted project.
func validateProfile(spec ProfileSpec, root string, lookup SecretLookup) (Profile, error) {
	prof := Profile{
		BinaryPath:   spec.Binary,
		BinarySHA256: spec.BinarySHA256,
		Version:      spec.Version,
		Provider:     spec.Provider,
		Model:        spec.Model,
		Endpoint:     spec.Endpoint,
		RulePath:     spec.Rule,
		RuleSHA256:   spec.RuleSHA256,
		Limits:       spec.Limits,
	}
	if err := validateProfileFields(prof); err != nil {
		return Profile{}, err
	}
	if err := validateBinary(root, prof); err != nil {
		return Profile{}, err
	}
	if spec.Rule == "" && spec.RuleSHA256 != "" {
		return Profile{}, errorWith(CodeRuleUntrusted)
	}
	if spec.Rule != "" {
		if _, _, err := resolveRule(prof, root); err != nil {
			return Profile{}, err
		}
	}

	if spec.SecretEnv != "" {
		if hasControlChars(spec.SecretEnv) || strings.Contains(spec.SecretEnv, "=") || strings.TrimSpace(spec.SecretEnv) == "" {
			return Profile{}, errorWith(CodeInvalidRequest)
		}
		if lookup == nil {
			return Profile{}, errorWith(CodeSecretMissing)
		}
		value, ok := lookup(spec.SecretEnv)
		if !ok || strings.TrimSpace(value) == "" {
			return Profile{}, errorWith(CodeSecretMissing)
		}
		prof.SecretRef = value
	}
	prof.BinaryPath = filepath.Clean(spec.Binary)
	if spec.Rule != "" {
		prof.RulePath = filepath.Clean(spec.Rule)
	}
	prof.BinarySHA256 = strings.ToLower(spec.BinarySHA256)
	prof.RuleSHA256 = strings.ToLower(spec.RuleSHA256)
	return prof, nil
}

// canonicalTrustedRoot returns the canonical absolute root of the trusted
// project, or declines when the driver cannot supply one.
func canonicalTrustedRoot(raw string) (string, error) {
	if raw == "" || !filepath.IsAbs(raw) {
		return "", errorWith(CodeIdentityUnavailable)
	}
	resolved, err := filepath.EvalSymlinks(raw)
	if err != nil {
		return "", errorWith(CodeIdentityUnavailable)
	}
	st, err := os.Stat(resolved)
	if err != nil || !st.IsDir() {
		return "", errorWith(CodeIdentityUnavailable)
	}
	return resolved, nil
}

// profileAllowsProject reports whether root is one of the profile's allowed
// canonical project roots. Both sides are canonicalized so a symlink alias
// matches only the project it really names.
func profileAllowsProject(spec ProfileSpec, canonicalRoot string) bool {
	for _, allowed := range spec.Projects {
		if allowed == "" || !filepath.IsAbs(allowed) {
			continue
		}
		resolved, err := filepath.EvalSymlinks(allowed)
		if err != nil {
			continue
		}
		if resolved == canonicalRoot {
			return true
		}
	}
	return false
}
