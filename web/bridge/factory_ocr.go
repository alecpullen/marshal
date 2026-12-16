package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Factory OCR configuration (factory OCR design D1-D4, plan 3 task 1).
//
// OCR is off by default. A handoff may name one user-global profile the host
// offers (host/ocr_profiles) in shadow mode. The bridge resolves the safe
// descriptor — digest, destination origin, model and version — from the host,
// never from the request, and freezes it into the approval. A profile whose
// settings changed between review and approval is a conflict, not a silent
// re-resolution.

const (
	factoryOCRModeOff    = "off"
	factoryOCRModeShadow = "shadow"

	// factoryOCRProfilesTimeout bounds the host/ocr_profiles inspection. The
	// call never contacts a provider; it only reads the host's user-global
	// profile descriptors.
	factoryOCRProfilesTimeout = 30 * time.Second
)

// factoryOCRProfileName is the alias shape internal/app/config accepts for an
// [ocr.profiles.<name>] entry.
var factoryOCRProfileName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// factoryOCRDigestPattern is one canonical lowercase SHA-256.
var factoryOCRDigestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// factoryOCRProfilesResult is host/ocr_profiles' wire answer, decoded here
// because web/ is standard-library-only and never imports the agent side.
type factoryOCRProfilesResult struct {
	Profiles []FactoryOCRProfile `json:"profiles"`
}

// factoryCloneOCR returns a copy of o, so a draft, an approval and a request
// never share one settings object.
func factoryCloneOCR(o *FactoryOCRConfig) *FactoryOCRConfig {
	if o == nil {
		return nil
	}
	copied := *o
	return &copied
}

// factoryCloneConfig copies a configuration with its optional OCR settings
// owned independently. Routing raw messages are treated as immutable, as the
// rest of the factory treats them.
func factoryCloneConfig(c FactoryConfig) FactoryConfig {
	c.OCR = factoryCloneOCR(c.OCR)
	return c
}

// factoryOCRProfiles reads the host's safe OCR profile descriptors. It never
// starts a run and never contacts a provider.
func (a *factoryAPI) factoryOCRProfiles(ctx context.Context) ([]FactoryOCRProfile, error) {
	if a == nil || a.fleet == nil {
		return nil, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable)
	}
	cctx, cancel := context.WithTimeout(ctx, factoryOCRProfilesTimeout)
	defer cancel()
	raw, err := a.fleet.controlCall(cctx, "host/ocr_profiles", map[string]any{}, false)
	if err != nil {
		return nil, err
	}
	var answer factoryOCRProfilesResult
	if err := json.Unmarshal(raw, &answer); err != nil {
		return nil, fmt.Errorf("decode ocr profiles: %w", err)
	}
	out := make([]FactoryOCRProfile, 0, len(answer.Profiles))
	for _, p := range answer.Profiles {
		p.Alias = strings.TrimSpace(p.Alias)
		p.Digest = strings.TrimSpace(p.Digest)
		p.Origin = strings.TrimSpace(p.Origin)
		p.Model = strings.TrimSpace(p.Model)
		p.Version = strings.TrimSpace(p.Version)
		if !factoryOCRProfileName.MatchString(p.Alias) || !factoryOCRDigestPattern.MatchString(p.Digest) {
			// A descriptor that is not well-formed is not offered as a choice.
			continue
		}
		if p.Origin != "" {
			if err := factoryValidateOCROrigin(p.Origin); err != nil {
				continue
			}
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Alias < out[j].Alias })
	return out, nil
}

// factoryOCRProfileChoices is what a project settings read offers: the host's
// safe descriptor choices, or none when the host cannot be reached.
func (f *Fleet) factoryOCRProfileChoices(ctx context.Context) []FactoryOCRProfile {
	if f == nil {
		return nil
	}
	api := &factoryAPI{fleet: f}
	profiles, err := api.factoryOCRProfiles(ctx)
	if err != nil {
		return nil
	}
	return profiles
}

// factoryValidateOCROrigin checks a destination origin is scheme://host[:port]
// with no credential, path, query or fragment.
func factoryValidateOCROrigin(origin string) error {
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("ocr destination origin must be an http or https origin")
	}
	if u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || strings.Contains(origin, "@") {
		return fmt.Errorf("ocr destination origin must not carry credentials, a path or a query")
	}
	return nil
}

// factoryNormalizeOCRConfig validates and canonicalizes a resolved (or legacy)
// OCR configuration. A nil OCR is the legacy off state and is left nil so old
// journal records keep their bytes.
func factoryNormalizeOCRConfig(o *FactoryOCRConfig) error {
	if o == nil {
		return nil
	}
	o.Mode = strings.ToLower(strings.TrimSpace(o.Mode))
	if o.Mode == "" {
		o.Mode = factoryOCRModeOff
	}
	o.Profile = strings.TrimSpace(o.Profile)
	switch o.Mode {
	case factoryOCRModeOff:
		if o.Profile != "" && !factoryOCRProfileName.MatchString(o.Profile) {
			return fmt.Errorf("invalid ocr profile name")
		}
		// Off freezes no descriptor: a profile may stay named so a person can
		// switch back on, but no resolved destination or digest is kept.
		o.Digest, o.Origin, o.Model, o.Version = "", "", "", ""
	case factoryOCRModeShadow:
		if !factoryOCRProfileName.MatchString(o.Profile) {
			return fmt.Errorf("ocr shadow mode requires a profile")
		}
		if !factoryOCRDigestPattern.MatchString(o.Digest) {
			return fmt.Errorf("ocr profile digest must be a lowercase SHA-256")
		}
		if err := factoryValidateOCROrigin(o.Origin); err != nil {
			return err
		}
		if strings.TrimSpace(o.Model) == "" {
			return fmt.Errorf("ocr profile model is required")
		}
		if strings.TrimSpace(o.Version) == "" {
			return fmt.Errorf("ocr profile version is required")
		}
	default:
		return fmt.Errorf("unsupported ocr mode %q", o.Mode)
	}
	return nil
}

// factoryValidateOCRDefault checks a project's stored OCR default: it states
// a mode and profile only. A descriptor is never accepted as authority from a
// default record.
func factoryValidateOCRDefault(o *FactoryOCRConfig) error {
	if o == nil {
		return nil
	}
	if o.Digest != "" || o.Origin != "" || o.Model != "" || o.Version != "" {
		return fmt.Errorf("ocr default must not carry a resolved descriptor")
	}
	mode := strings.ToLower(strings.TrimSpace(o.Mode))
	if mode == "" {
		mode = factoryOCRModeOff
	}
	profile := strings.TrimSpace(o.Profile)
	switch mode {
	case factoryOCRModeOff:
		if profile != "" && !factoryOCRProfileName.MatchString(profile) {
			return fmt.Errorf("invalid ocr profile name")
		}
	case factoryOCRModeShadow:
		if !factoryOCRProfileName.MatchString(profile) {
			return fmt.Errorf("ocr shadow mode requires a profile")
		}
	default:
		return fmt.Errorf("unsupported ocr mode %q", mode)
	}
	return nil
}

// factoryOCRProfileDescriptor answers one host descriptor by alias, refusing an
// unknown or locally unavailable profile.
func (a *factoryAPI) factoryOCRProfileDescriptor(ctx context.Context, alias string) (FactoryOCRProfile, error) {
	profiles, err := a.factoryOCRProfiles(ctx)
	if err != nil {
		return FactoryOCRProfile{}, factoryConfigRefusal("config.ocr.profile", "ocr profiles unavailable", err)
	}
	for _, p := range profiles {
		if p.Alias == alias {
			if !p.Available {
				return FactoryOCRProfile{}, factoryConfigRefusal("config.ocr.profile",
					fmt.Sprintf("ocr profile %q is unavailable on this host", alias), nil)
			}
			if p.Origin == "" || p.Model == "" || p.Version == "" {
				return FactoryOCRProfile{}, factoryConfigRefusal("config.ocr.profile",
					fmt.Sprintf("ocr profile %q has no usable descriptor", alias), nil)
			}
			return p, nil
		}
	}
	return FactoryOCRProfile{}, factoryConfigRefusal("config.ocr.profile",
		fmt.Sprintf("ocr profile %q is not configured or not allowed", alias), nil)
}

// factoryResolveOCRConfig resolves a handoff's OCR settings against the host's
// current descriptors. Caller-supplied digest, origin, model and version are
// overwritten, never trusted. Off and absent configurations cost no host call.
func (a *factoryAPI) factoryResolveOCRConfig(ctx context.Context, c FactoryConfig) (FactoryConfig, error) {
	if c.OCR == nil {
		return c, nil
	}
	o := factoryCloneOCR(c.OCR)
	o.Mode = strings.ToLower(strings.TrimSpace(o.Mode))
	if o.Mode == "" {
		o.Mode = factoryOCRModeOff
	}
	o.Profile = strings.TrimSpace(o.Profile)
	switch o.Mode {
	case factoryOCRModeOff:
		o.Digest, o.Origin, o.Model, o.Version = "", "", "", ""
		if err := factoryNormalizeOCRConfig(o); err != nil {
			return c, factoryConfigRefusal("config.ocr", err.Error(), nil)
		}
		c.OCR = o
		return c, nil
	case factoryOCRModeShadow:
		if !factoryOCRProfileName.MatchString(o.Profile) {
			return c, factoryConfigRefusal("config.ocr.profile", "ocr shadow mode requires a profile", nil)
		}
		desc, err := a.factoryOCRProfileDescriptor(ctx, o.Profile)
		if err != nil {
			return c, err
		}
		o.Mode = factoryOCRModeShadow
		o.Profile = desc.Alias
		o.Digest = desc.Digest
		o.Origin = desc.Origin
		o.Model = desc.Model
		o.Version = desc.Version
		if err := factoryNormalizeOCRConfig(o); err != nil {
			return c, factoryConfigRefusal("config.ocr", err.Error(), nil)
		}
		c.OCR = o
		return c, nil
	default:
		return c, factoryConfigRefusal("config.ocr.mode", fmt.Sprintf("unsupported ocr mode %q", o.Mode), nil)
	}
}

// factoryVerifyOCRConfig requires the resolved selection a draft holds to be
// unchanged against the host now. A changed profile digest, destination or
// model is a conflict rather than a silent re-resolution.
func (a *factoryAPI) factoryVerifyOCRConfig(ctx context.Context, c FactoryConfig) error {
	if c.OCR == nil {
		return nil
	}
	o := factoryCloneOCR(c.OCR)
	o.Mode = strings.ToLower(strings.TrimSpace(o.Mode))
	if o.Mode == "" || o.Mode == factoryOCRModeOff {
		return nil
	}
	if o.Mode != factoryOCRModeShadow {
		return fmt.Errorf("%w: unsupported ocr mode %q", errFactoryConfig, o.Mode)
	}
	if err := factoryNormalizeOCRConfig(o); err != nil {
		return fmt.Errorf("%w: %v", ErrFactoryConflict, err)
	}
	profiles, err := a.factoryOCRProfiles(ctx)
	if err != nil {
		return fmt.Errorf("%w: ocr profiles unavailable: %v", ErrFactoryConflict, err)
	}
	for _, p := range profiles {
		if p.Alias != o.Profile {
			continue
		}
		if !p.Available {
			return fmt.Errorf("%w: ocr profile %q is no longer available", ErrFactoryConflict, o.Profile)
		}
		if p.Digest != o.Digest || p.Origin != o.Origin || p.Model != o.Model || p.Version != o.Version {
			return fmt.Errorf("%w: ocr profile %q changed since it was reviewed (approved %s, now %s)",
				ErrFactoryConflict, o.Profile, o.Digest, p.Digest)
		}
		return nil
	}
	return fmt.Errorf("%w: ocr profile %q is no longer configured or allowed", ErrFactoryConflict, o.Profile)
}

// factoryApproveOCRConfig checks a configuration that is about to be frozen
// into an approval. A configuration with no resolved descriptor is resolved
// once; one that carries a descriptor must still match the host exactly.
func (a *factoryAPI) factoryApproveOCRConfig(ctx context.Context, c FactoryConfig) (FactoryConfig, error) {
	if c.OCR == nil {
		return c, nil
	}
	o := factoryCloneOCR(c.OCR)
	o.Mode = strings.ToLower(strings.TrimSpace(o.Mode))
	if o.Mode == "" || o.Mode == factoryOCRModeOff {
		o.Mode = factoryOCRModeOff
		o.Digest, o.Origin, o.Model, o.Version = "", "", "", ""
		if err := factoryNormalizeOCRConfig(o); err != nil {
			return c, factoryConfigRefusal("config.ocr", err.Error(), nil)
		}
		c.OCR = o
		return c, nil
	}
	if o.Digest == "" && o.Origin == "" && o.Model == "" && o.Version == "" {
		return a.factoryResolveOCRConfig(ctx, c)
	}
	if err := a.factoryVerifyOCRConfig(ctx, c); err != nil {
		return c, err
	}
	return c, nil
}
