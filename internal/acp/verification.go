package acp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/sandbox"
	"marshal/internal/verification"
)

// VerificationProfilesReporter serves host/verification_profiles: it reads the
// user-global verification catalog and reports the safe descriptors it defines,
// filtered to the canonical project the caller asks about, together with what
// the host can actually enforce.
//
// It is deliberately not a session service: it reads the user config, resolves
// executable identities and answers, so a bridge can resolve a profile for a
// dry run or an approval without touching a worker's transcript or waking a
// parked implementer.
type VerificationProfilesReporter struct {
	// load reads the user-global config. It is injectable so a test never
	// reads the developer's config.
	load func() (config.Config, error)
	// lookup resolves a program name to its path and digest. Injectable for the
	// same reason; nil uses verification.HostLookup.
	lookup verification.Lookup
	// capability reports what the host can enforce. Nil derives it from the
	// loaded sandbox configuration.
	capability func(config.Config) acpwire.VerificationCapability
}

// NewVerificationProfilesReporter builds the reporter over a ConfigManager,
// sharing its config loader so it answers from the same user config.
func NewVerificationProfilesReporter(m *ConfigManager) *VerificationProfilesReporter {
	r := &VerificationProfilesReporter{}
	if m != nil {
		r.load = m.load
	}
	return r
}

// Profiles serves host/verification_profiles.
func (r *VerificationProfilesReporter) Profiles(ctx context.Context, params json.RawMessage) (any, error) {
	var p acpwire.VerificationProfilesParams
	if err := decodeVerificationParams(params, &p, acpwire.MethodHostVerificationProfiles); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	if r.load == nil {
		return nil, serverErrorf("verification profiles: this host has no user config to read the catalog from")
	}
	cfg, err := r.load()
	if err != nil {
		return nil, serverErrorf("verification profiles: read config: %v", err)
	}
	capability := r.capabilityOf(cfg)
	var root string
	if strings.TrimSpace(p.Root) != "" {
		root, err = verification.CanonicalRoot(p.Root)
		if err != nil {
			return nil, invalidParamsError("root: %v", err)
		}
	}
	lookup := r.lookup
	if lookup == nil {
		lookup = verification.HostLookup
	}
	cat := cfg.VerificationCatalog()
	result := acpwire.VerificationProfilesResult{
		Capability: capability,
		Profiles:   make([]acpwire.VerificationProfileDescriptor, 0, len(cat)),
	}
	h := sha256.New()
	// The catalog digest covers every profile in the user catalog, not only the
	// ones allowed on the requested project, so a change to any allowed profile
	// moves the version an approval checks against.
	all := cfg.VerificationCatalog()
	for _, profile := range all {
		d, _ := verification.Describe(profile, lookup)
		fmt.Fprintf(h, "%s\x00%s\n", d.Name, d.Digest)
	}
	for _, profile := range cat {
		if root != "" && !profile.Allows(root) {
			continue
		}
		d, _ := verification.Describe(profile, lookup)
		result.Profiles = append(result.Profiles, descriptorWire(d))
	}
	result.CatalogDigest = "sha256:" + hex.EncodeToString(h.Sum(nil))
	return result, nil
}

func descriptorWire(d verification.Descriptor) acpwire.VerificationProfileDescriptor {
	return acpwire.VerificationProfileDescriptor{
		Name:                d.Name,
		Argv:                append([]string(nil), d.Argv...),
		Projects:            append([]string(nil), d.Projects...),
		WorkspaceCapability: d.Capability,
		TimeoutSeconds:      d.Timeout,
		Executable:          d.Executable,
		ExecutableDigest:    d.ExecutableDigest,
		Image:               d.Image,
		Digest:              d.Digest,
		Available:           d.Available,
		Reason:              d.Reason,
	}
}

// capabilityOf reports what the host can enforce for a check run. The shipped
// runner needs a temporary isolated checkout plus process cancellation and
// credential-free environment access control. Passthrough cannot provide that;
// container and restricted can. A container backend that cannot start on this
// host is unavailable rather than silently downgraded when fallback is off.
func (r *VerificationProfilesReporter) capabilityOf(cfg config.Config) acpwire.VerificationCapability {
	if r.capability != nil {
		return r.capability(cfg)
	}
	return verificationCapabilityFromConfig(cfg)
}

func verificationCapabilityFromConfig(cfg config.Config) acpwire.VerificationCapability {
	sc := cfg.Tools.Shell.Sandbox
	backend := strings.TrimSpace(sc.Backend)
	if backend == "" {
		backend = "restricted"
	}
	switch backend {
	case "passthrough":
		return acpwire.VerificationCapability{
			Name: acpwire.VerificationCapabilityIsolatedCheckout, Available: false, Backend: backend,
			Reason: "the passthrough sandbox backend provides no isolation",
		}
	case "restricted":
		return acpwire.VerificationCapability{
			Name: acpwire.VerificationCapabilityIsolatedCheckout, Available: true, Backend: backend,
		}
	case "container":
		if _, err := sandbox.New(sandbox.FromConfig(cfg.Tools.Shell), nil); err != nil {
			return acpwire.VerificationCapability{
				Name: acpwire.VerificationCapabilityIsolatedCheckout, Available: false, Backend: backend,
				Reason: err.Error(),
			}
		}
		return acpwire.VerificationCapability{
			Name: acpwire.VerificationCapabilityIsolatedCheckout, Available: true, Backend: backend,
		}
	default:
		return acpwire.VerificationCapability{
			Name: acpwire.VerificationCapabilityIsolatedCheckout, Available: false, Backend: backend,
			Reason: fmt.Sprintf("unknown sandbox backend %q", backend),
		}
	}
}

// decodeVerificationParams decodes a verification method's params strictly:
// unknown fields are refused, so a caller cannot smuggle an executable path,
// argv, environment override or checkout path into a request that names only
// an approved identity. The refusal names the method, never echoing the
// rejected value.
func decodeVerificationParams(params json.RawMessage, v any, method string) error {
	if len(params) == 0 {
		return nil
	}
	dec := json.NewDecoder(strings.NewReader(string(params)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("acp: parse %s params: %w", method, err)
	}
	// A second value after the object is not a valid params document.
	var extra json.RawMessage
	if err := dec.Decode(&extra); err == nil {
		return fmt.Errorf("acp: parse %s params: trailing data", method)
	}
	return nil
}
