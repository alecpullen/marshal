package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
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
	factoryOCRModeOff      = "off"
	factoryOCRModeShadow   = "shadow"
	factoryOCRModeAssisted = "assisted"

	// factoryOCRProfilesTimeout bounds the host/ocr_profiles inspection. The
	// call never contacts a provider; it only reads the host's user-global
	// profile descriptors.
	factoryOCRProfilesTimeout = 30 * time.Second
)

// factoryOCRModeActive reports whether mode runs an OCR review pass. Shadow
// keeps the evidence outside the prompt; assisted supplies matching evidence
// to the reviewer as quoted data (factory OCR D4, D5).
func factoryOCRModeActive(mode string) bool {
	return mode == factoryOCRModeShadow || mode == factoryOCRModeAssisted
}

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
	if c.Escalation != nil {
		// Copied, not aliased: a draft, an approval and a request never share
		// one escalation budget object.
		escalation := *c.Escalation
		c.Escalation = &escalation
	}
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
	case factoryOCRModeShadow, factoryOCRModeAssisted:
		if !factoryOCRProfileName.MatchString(o.Profile) {
			return fmt.Errorf("ocr %s mode requires a profile", o.Mode)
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
	case factoryOCRModeShadow, factoryOCRModeAssisted:
		if !factoryOCRProfileName.MatchString(profile) {
			return fmt.Errorf("ocr %s mode requires a profile", mode)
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
	case factoryOCRModeShadow, factoryOCRModeAssisted:
		if !factoryOCRProfileName.MatchString(o.Profile) {
			return c, factoryConfigRefusal("config.ocr.profile", fmt.Sprintf("ocr %s mode requires a profile", o.Mode), nil)
		}
		desc, err := a.factoryOCRProfileDescriptor(ctx, o.Profile)
		if err != nil {
			return c, err
		}
		o.Mode = strings.ToLower(strings.TrimSpace(o.Mode))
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
	if !factoryOCRModeActive(o.Mode) {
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

// The bounded shadow OCR run (factory OCR design D3, D4, plan 3 task 2).
//
// The contract type is the journal shape; everything here is the bridge's own
// independent bound and validation of what the agent's session/ocr_review
// answers. The agent side already bounds its runner output; the bridge checks
// it again so a journal round can never carry a raw log, an absolute path or
// an unbounded payload even if an older or confused agent answered one.
const (
	factoryOCRStateRunning     = "running"
	factoryOCRStateComplete    = "complete"
	factoryOCRStatePartial     = "partial"
	factoryOCRStateSkipped     = "skipped"
	factoryOCRStateFailed      = "failed"
	factoryOCRStateUnavailable = "unavailable"

	factoryOCRMaxFindings        = 40
	factoryOCRMaxEvidenceBytes   = 64 << 10
	factoryOCRMaxBackgroundBytes = 8000
	factoryOCRMaxCoverageSamples = 40
	factoryOCRMaxReasonBytes     = 256
	factoryOCRMaxPathBytes       = 512
	factoryOCRMaxWireBytes       = 8 << 20

	factoryOCRMaxIDBytes       = 64
	factoryOCRMaxRunIDBytes    = 256
	factoryOCRMaxVersionBytes  = 128
	factoryOCRMaxProviderBytes = 64
	factoryOCRMaxModelBytes    = 256
	factoryOCRMaxProfileBytes  = 64
	factoryOCRMaxCategoryBytes = 128
	factoryOCRMaxSessionBytes  = 256
	factoryOCRMaxKeyBytes      = 256

	factoryOCRComparisonAvailable = "available"
)

// Bounds of the parts that go ahead of the spec and the plan.
const (
	factoryOCRBackgroundInstructionsBytes = 1000
	factoryOCRBackgroundFindingsBytes     = 2500
)

// factoryOCRTerminalState reports whether state is one a settled run records.
// "running" is transient and never terminal.
func factoryOCRTerminalState(state string) bool {
	switch state {
	case factoryOCRStateComplete, factoryOCRStatePartial, factoryOCRStateSkipped, factoryOCRStateFailed, factoryOCRStateUnavailable:
		return true
	}
	return false
}

// factoryOCRClipBytes trims s to at most max bytes on a UTF-8 rune boundary
// without changing any other content, for a synthetic suffix that must fit the
// id bound.
func factoryOCRClipBytes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// factoryOCRClipString makes s valid UTF-8, strips terminal control characters,
// collapses line breaks and tabs to spaces unless allowNewlines (explanations and
// background keep them), and clips it to at most max bytes without splitting a
// rune. The second answer is true when anything was changed, so the caller can
// mark the evidence truncated.
func factoryOCRClipString(s string, max int, allowNewlines bool) (string, bool) {
	changed := false
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
		changed = true
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			if allowNewlines {
				b.WriteRune(r)
			} else {
				// A single-line field replaces a line break or tab with a
				// space, as the host sanitizer collapses them, instead of
				// keeping a value the run validation would reject.
				b.WriteRune(' ')
				changed = true
			}
		case r == '\r':
			if allowNewlines {
				changed = true
			} else {
				b.WriteRune(' ')
				changed = true
			}
		case r < 0x20 || r == 0x7f:
			changed = true
		default:
			b.WriteRune(r)
		}
	}
	out := b.String()
	if len(out) <= max {
		return out, changed
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(out[cut]) {
		cut--
	}
	if cut <= 0 {
		return "", true
	}
	return strings.TrimRight(out[:cut], " \t\r\n"), true
}

// factoryOCRPathValid trims and validates one repository-relative path without
// clipping it: a path over the bound names no real file, so it is dropped and
// the caller marks the evidence truncated rather than fabricating a shorter path.
// The second answer is true when the path exceeded the bound.
func factoryOCRPathValid(raw string) (string, bool, bool) {
	p := strings.TrimSpace(raw)
	if len(p) > factoryOCRMaxPathBytes {
		return "", true, false
	}
	if factoryOCRTextProblem(p, factoryOCRMaxPathBytes, false) != "" || factorySnapshotPathProblem(p) != "" {
		return "", false, false
	}
	return p, false, true
}

// factoryOCRTextProblem reports why a persisted string is outside the bound,
// or "" when it is inside it.
func factoryOCRTextProblem(s string, max int, allowNewlines bool) string {
	if len(s) > max {
		return "exceeds bound"
	}
	if !utf8.ValidString(s) {
		return "is not UTF-8"
	}
	for _, r := range s {
		if r == '\n' || r == '\t' {
			if allowNewlines {
				continue
			}
			return "has a control character"
		}
		if r < 0x20 || r == 0x7f {
			return "has a control character"
		}
	}
	return ""
}

// factoryOCRSeverity normalizes an OCR severity. Only the upstream's four
// levels map to themselves; everything else is kept explicitly as "unknown"
// rather than mapped to one of Marshal's own severities (D3, D5).
func factoryOCRSeverity(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "critical", "high", "medium", "low":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "unknown"
	}
}

// factoryOCRCoverageSanitize bounds and validates one wire coverage block.
// Counts must form a partition of selected; samples are capped and paths must
// be repository-relative. The returned bool says whether anything was
// truncated or dropped.
func factoryOCRCoverageSanitize(in FactoryOCRCoverage) (FactoryOCRCoverage, bool, error) {
	if in.Selected < 0 || in.Completed < 0 || in.Reused < 0 || in.Failed < 0 || in.Waived < 0 || in.Excluded < 0 {
		return FactoryOCRCoverage{}, false, fmt.Errorf("negative coverage count")
	}
	if in.Completed+in.Reused+in.Failed+in.Waived != in.Selected {
		return FactoryOCRCoverage{}, false, fmt.Errorf("coverage does not partition selected")
	}
	out := FactoryOCRCoverage{
		Selected:  in.Selected,
		Completed: in.Completed,
		Reused:    in.Reused,
		Failed:    in.Failed,
		Waived:    in.Waived,
		Excluded:  in.Excluded,
	}
	truncated := false
	addPath := func(dst *[]string, raw string) {
		p, over, ok := factoryOCRPathValid(raw)
		truncated = truncated || over
		if !ok {
			return
		}
		if len(*dst) >= factoryOCRMaxCoverageSamples {
			truncated = true
			return
		}
		*dst = append(*dst, p)
	}
	for _, p := range in.CompletedPaths {
		addPath(&out.CompletedPaths, p)
	}
	for _, p := range in.ExcludedPaths {
		addPath(&out.ExcludedPaths, p)
	}
	for _, item := range in.FailedItems {
		if len(out.FailedItems) >= factoryOCRMaxCoverageSamples {
			truncated = true
			break
		}
		item.Path = strings.TrimSpace(item.Path)
		if item.Path != "" && (len(item.Path) > factoryOCRMaxPathBytes || factoryOCRTextProblem(item.Path, factoryOCRMaxPathBytes, false) != "" || factorySnapshotPathProblem(item.Path) != "") {
			// A failed sample whose path is overlong or malformed is dropped
			// rather than clipped into a fabricated path; the counts still
			// record that it failed.
			truncated = true
			continue
		}
		var cut bool
		item.Classification, cut = factoryOCRClipString(item.Classification, factoryOCRMaxCategoryBytes, false)
		truncated = truncated || cut
		item.Reason, cut = factoryOCRClipString(item.Reason, factoryOCRMaxReasonBytes, false)
		truncated = truncated || cut
		out.FailedItems = append(out.FailedItems, item)
	}
	return out, truncated, nil
}

// factoryOCRRunValidate checks one persisted run's key, state, bounds and
// paths. A complete run may not be truncated, carry failed or waived coverage,
// or lack coverage at all: a failed task, truncation or missing coverage never
// looks complete (D3).
func factoryOCRRunValidate(run *FactoryOCRRun) error {
	if run == nil {
		return nil
	}
	switch {
	case run.State == factoryOCRStateRunning, factoryOCRTerminalState(run.State):
	default:
		return fmt.Errorf("invalid ocr run state %q", run.State)
	}
	for _, field := range []struct {
		name string
		val  string
		max  int
	}{
		{"effectId", run.EffectID, factoryOCRMaxKeyBytes},
		{"baseSha", run.BaseSHA, factoryOCRMaxKeyBytes},
		{"headSha", run.HeadSHA, factoryOCRMaxKeyBytes},
		{"profile", run.Profile, factoryOCRMaxProfileBytes},
		{"reasonCode", run.ReasonCode, factoryOCRMaxRunIDBytes},
		{"runId", run.RunID, factoryOCRMaxRunIDBytes},
		{"engineVersion", run.EngineVersion, factoryOCRMaxVersionBytes},
		{"provider", run.Provider, factoryOCRMaxProviderBytes},
		{"model", run.Model, factoryOCRMaxModelBytes},
		{"ocrSessionId", run.SessionID, factoryOCRMaxSessionBytes},
	} {
		if problem := factoryOCRTextProblem(field.val, field.max, false); problem != "" {
			return fmt.Errorf("ocr run %s %s", field.name, problem)
		}
	}
	if run.Digest != "" && !factoryOCRDigestPattern.MatchString(run.Digest) {
		return fmt.Errorf("ocr run digest is not a canonical SHA-256")
	}
	if strings.TrimSpace(run.BaseSHA) == "" || strings.TrimSpace(run.HeadSHA) == "" || strings.TrimSpace(run.EffectID) == "" {
		return fmt.Errorf("ocr run key is incomplete")
	}
	if run.ElapsedMS < 0 {
		return fmt.Errorf("ocr run elapsed time is negative")
	}
	if (run.OCRBaseSHA == "") != (run.OCRHeadSHA == "") {
		return fmt.Errorf("ocr run names half a reviewed range")
	}
	if run.OCRBaseSHA != "" {
		if !factoryCommitPattern.MatchString(run.OCRBaseSHA) || !factoryCommitPattern.MatchString(run.OCRHeadSHA) {
			return fmt.Errorf("ocr run reviewed range is not a pair of commit names")
		}
		if run.OCRHeadSHA != run.HeadSHA || run.OCRBaseSHA == run.OCRHeadSHA {
			return fmt.Errorf("ocr run reviewed range must end at the approved head and name a repair")
		}
	}
	if run.Coverage != nil {
		cov := run.Coverage
		if _, _, err := factoryOCRCoverageSanitize(*cov); err != nil {
			return fmt.Errorf("ocr run coverage: %w", err)
		}
		if len(cov.CompletedPaths) > factoryOCRMaxCoverageSamples || len(cov.FailedItems) > factoryOCRMaxCoverageSamples || len(cov.ExcludedPaths) > factoryOCRMaxCoverageSamples {
			return fmt.Errorf("ocr run coverage sample exceeds bound")
		}
		for _, p := range append(append(append([]string(nil), cov.CompletedPaths...), cov.ExcludedPaths...), func() []string {
			out := make([]string, 0, len(cov.FailedItems))
			for _, fi := range cov.FailedItems {
				out = append(out, fi.Path)
			}
			return out
		}()...) {
			if p == "" {
				continue
			}
			if factorySnapshotPathProblem(p) != "" {
				return fmt.Errorf("ocr run coverage names an unsafe path")
			}
		}
		for _, fi := range cov.FailedItems {
			if factoryOCRTextProblem(fi.Classification, factoryOCRMaxCategoryBytes, false) != "" ||
				factoryOCRTextProblem(fi.Reason, factoryOCRMaxReasonBytes, false) != "" {
				return fmt.Errorf("ocr run coverage sample is unbounded")
			}
		}
	}
	if run.Usage != nil {
		u := run.Usage
		if u.InputTokens < 0 || u.OutputTokens < 0 || u.TotalTokens < 0 || u.CacheReadTokens < 0 || u.CacheWriteTokens < 0 {
			return fmt.Errorf("ocr run usage is negative")
		}
	}
	if len(run.Findings) > factoryOCRMaxFindings {
		return fmt.Errorf("ocr run has too many findings")
	}
	evidence := 0
	for _, f := range run.Findings {
		if problem := factoryOCRTextProblem(f.ID, factoryOCRMaxIDBytes, false); problem != "" {
			return fmt.Errorf("ocr finding id %s", problem)
		}
		if strings.TrimSpace(f.Severity) == "" || factoryOCRTextProblem(f.Severity, factoryOCRMaxCategoryBytes, false) != "" {
			return fmt.Errorf("ocr finding severity is empty or unbounded")
		}
		if problem := factoryOCRTextProblem(f.Category, factoryOCRMaxCategoryBytes, false); problem != "" {
			return fmt.Errorf("ocr finding category %s", problem)
		}
		if f.Path != "" && factorySnapshotPathProblem(f.Path) != "" {
			return fmt.Errorf("ocr finding names an unsafe path")
		}
		if factoryOCRTextProblem(f.Path, factoryOCRMaxPathBytes, false) != "" {
			return fmt.Errorf("ocr finding path exceeds bound")
		}
		if problem := factoryOCRTextProblem(f.Explanation, factoryOCRMaxEvidenceBytes, true); problem != "" {
			return fmt.Errorf("ocr finding explanation %s", problem)
		}
		evidence += len(f.Explanation)
		if evidence > factoryOCRMaxEvidenceBytes {
			return fmt.Errorf("ocr finding evidence exceeds bound")
		}
		if f.StartLine < 0 || f.EndLine < 0 {
			return fmt.Errorf("ocr finding line is negative")
		}
	}
	if run.State == factoryOCRStateComplete {
		if run.Truncated {
			return fmt.Errorf("a complete ocr run may not be truncated")
		}
		if run.Coverage == nil {
			return fmt.Errorf("a complete ocr run requires coverage")
		}
		if run.Coverage.Failed > 0 || run.Coverage.Waived > 0 {
			return fmt.Errorf("a complete ocr run cannot have failed or waived coverage")
		}
	}
	if run.State == factoryOCRStateRunning {
		if run.Coverage != nil || len(run.Findings) != 0 || run.Truncated || run.Comparison != nil {
			return fmt.Errorf("a running ocr run carries no terminal evidence")
		}
	}
	if err := factoryOCRComparisonValidate(run); err != nil {
		return err
	}
	return nil
}

// factoryOCREvidenceFindings sanitizes a run's persisted findings for the
// reviewer prompt and the synthesis context alike: invalid paths are dropped,
// evidence is bounded to 64 KiB, findings to 40, and an omitted id gets a
// stable local id. The second answer says whether anything was truncated or
// dropped.
func factoryOCREvidenceFindings(run *FactoryOCRRun) ([]FactoryOCRFinding, bool) {
	if run == nil {
		return nil, false
	}
	budget := factoryOCRMaxEvidenceBytes
	truncated := run.Truncated
	findings := make([]FactoryOCRFinding, 0, len(run.Findings))
	usedIDs := map[string]bool{}
	for n, f := range run.Findings {
		if len(findings) >= factoryOCRMaxFindings {
			truncated = true
			break
		}
		path, over, ok := factoryOCRPathValid(f.Path)
		truncated = truncated || over
		if !ok {
			continue
		}
		if budget <= 0 {
			truncated = true
			break
		}
		explanation, cut := factoryOCRClipString(f.Explanation, budget, true)
		truncated = truncated || cut
		budget -= len(explanation)
		id, cut := factoryOCRClipString(strings.TrimSpace(f.ID), factoryOCRMaxIDBytes, false)
		truncated = truncated || cut
		if id == "" {
			// An omitted id still gets a stable local id the reviewer cites.
			id = fmt.Sprintf("f%d", n+1)
		}
		unique := id
		for suffix := 2; usedIDs[unique]; suffix++ {
			suffixStr := fmt.Sprintf("-%d", suffix)
			unique = factoryOCRClipBytes(id, factoryOCRMaxIDBytes-len(suffixStr)) + suffixStr
		}
		usedIDs[unique] = true
		category, cut := factoryOCRClipString(strings.TrimSpace(f.Category), factoryOCRMaxCategoryBytes, false)
		truncated = truncated || cut
		start, end := f.StartLine, f.EndLine
		if start < 0 {
			start = 0
		}
		if end < 0 {
			end = 0
		}
		if start > 0 && end == 0 {
			end = start
		}
		if end > 0 && start == 0 {
			start = end
		}
		if start > 0 && end > 0 && end < start {
			start, end = end, start
		}
		findings = append(findings, FactoryOCRFinding{
			ID:          unique,
			Severity:    factoryOCRSeverity(f.Severity),
			Category:    category,
			Path:        path,
			StartLine:   start,
			EndLine:     end,
			Explanation: explanation,
		})
	}
	return findings, truncated
}

// factoryOCRReviewWire is the wire shape session/ocr_review answers with,
// decoded here because web/ is standard-library-only.
type factoryOCRReviewWire struct {
	State         string                `json:"state"`
	ReasonCode    string                `json:"reasonCode"`
	RunID         string                `json:"runId"`
	EngineVersion string                `json:"engineVersion"`
	Provider      string                `json:"provider"`
	Model         string                `json:"model"`
	OCRSessionID  string                `json:"ocrSessionId"`
	Coverage      *FactoryOCRCoverage   `json:"coverage"`
	ElapsedMS     int64                 `json:"elapsedMs"`
	Usage         *FactoryOCRUsage      `json:"usage"`
	Findings      []FactoryOCRFinding   `json:"findings"`
	Truncated     bool                  `json:"truncated"`
	Comparison    *FactoryOCRComparison `json:"comparison"`
}

// factoryOCRReviewDecode turns one session/ocr_review answer into the bounded
// run the journal stores, keyed by base. It validates and bounds independently
// of the agent: malformed identity or paths are dropped, findings and samples
// capped, evidence clipped to 64 KiB, and a complete result with truncation,
// failed coverage or missing coverage is never allowed to read complete.
func factoryOCRReviewDecode(base FactoryOCRRun, raw []byte) (FactoryOCRRun, error) {
	run := base
	run.State = factoryOCRStateUnavailable
	run.ReasonCode = ""
	run.RunID = ""
	run.EngineVersion = ""
	run.Provider = ""
	run.Model = ""
	run.SessionID = ""
	run.Coverage = nil
	run.ElapsedMS = 0
	run.Usage = nil
	run.Findings = nil
	run.Comparison = nil
	run.Truncated = false
	if len(raw) > factoryOCRMaxWireBytes {
		run.ReasonCode = "payload_too_large"
		run.Truncated = true
		return run, nil
	}
	var wire factoryOCRReviewWire
	if err := json.Unmarshal(raw, &wire); err != nil {
		run.ReasonCode = "invalid_result"
		return run, fmt.Errorf("decode ocr review: %w", err)
	}
	truncated := wire.Truncated
	clip := func(s string, max int, allowNewlines bool) string {
		out, cut := factoryOCRClipString(s, max, allowNewlines)
		truncated = truncated || cut
		return out
	}
	state := strings.ToLower(strings.TrimSpace(wire.State))
	reason := clip(strings.TrimSpace(wire.ReasonCode), factoryOCRMaxRunIDBytes, false)
	invalid := false
	switch state {
	case factoryOCRStateComplete, factoryOCRStatePartial, factoryOCRStateSkipped, factoryOCRStateFailed, factoryOCRStateUnavailable:
	default:
		state = factoryOCRStateUnavailable
		if reason == "" {
			reason = "invalid_state"
		}
		invalid = true
	}
	run.State = state
	run.ReasonCode = reason
	run.RunID = clip(strings.TrimSpace(wire.RunID), factoryOCRMaxRunIDBytes, false)
	run.EngineVersion = clip(strings.TrimSpace(wire.EngineVersion), factoryOCRMaxVersionBytes, false)
	run.Provider = clip(strings.TrimSpace(wire.Provider), factoryOCRMaxProviderBytes, false)
	run.Model = clip(strings.TrimSpace(wire.Model), factoryOCRMaxModelBytes, false)
	run.SessionID = clip(strings.TrimSpace(wire.OCRSessionID), factoryOCRMaxSessionBytes, false)
	if wire.ElapsedMS > 0 {
		run.ElapsedMS = wire.ElapsedMS
	}
	if wire.Usage != nil {
		u := *wire.Usage
		clamp := func(v *int64) {
			if *v < 0 {
				*v = 0
			}
		}
		clamp(&u.InputTokens)
		clamp(&u.OutputTokens)
		clamp(&u.TotalTokens)
		clamp(&u.CacheReadTokens)
		clamp(&u.CacheWriteTokens)
		run.Usage = &u
	}
	if wire.Coverage != nil {
		cov, covTruncated, err := factoryOCRCoverageSanitize(*wire.Coverage)
		truncated = truncated || covTruncated
		if err != nil {
			invalid = true
			if run.ReasonCode == "" {
				run.ReasonCode = "invalid_coverage"
			}
		} else {
			run.Coverage = &cov
		}
	}
	if run.State == factoryOCRStateComplete || run.State == factoryOCRStatePartial {
		if run.Coverage == nil {
			run.State = factoryOCRStateUnavailable
			if run.ReasonCode == "" {
				run.ReasonCode = "missing_coverage"
			}
			invalid = true
		}
	}
	if invalid {
		run.State = factoryOCRStateUnavailable
		run.Findings = nil
		run.Truncated = truncated
		return run, nil
	}
	// A finding outside the selected coverage is malformed identity and is
	// discarded. Membership is checked only when the coverage sample lists
	// every completed path and no path was reused: CompletedPaths names only
	// completed files, so findings on cache-reused files would be silently
	// dropped otherwise (a sample capped at 20 cannot prove absence either).
	allowed := map[string]bool{}
	checkMembership := false
	if run.Coverage != nil && run.Coverage.Reused == 0 && len(run.Coverage.CompletedPaths) > 0 && run.Coverage.Completed <= len(run.Coverage.CompletedPaths) {
		checkMembership = true
		for _, p := range run.Coverage.CompletedPaths {
			allowed[p] = true
		}
	}
	if run.State == factoryOCRStateComplete || run.State == factoryOCRStatePartial {
		budget := factoryOCRMaxEvidenceBytes
		for n, f := range wire.Findings {
			if n >= factoryOCRMaxFindings {
				truncated = true
				break
			}
			path, over, ok := factoryOCRPathValid(f.Path)
			truncated = truncated || over
			if !ok {
				continue
			}
			if checkMembership && !allowed[path] {
				continue
			}
			if budget <= 0 {
				truncated = true
				break
			}
			explanation := clip(f.Explanation, budget, true)
			budget -= len(explanation)
			if budget < 0 {
				budget = 0
			}
			id := clip(strings.TrimSpace(f.ID), factoryOCRMaxIDBytes, false)
			if id == "" {
				id = fmt.Sprintf("f%d", n+1)
			}
			start, end := f.StartLine, f.EndLine
			if start < 0 {
				start = 0
			}
			if end < 0 {
				end = 0
			}
			if start > 0 && end == 0 {
				end = start
			}
			if end > 0 && start == 0 {
				start = end
			}
			if start > 0 && end > 0 && end < start {
				start, end = end, start
			}
			run.Findings = append(run.Findings, FactoryOCRFinding{
				ID:          id,
				Severity:    factoryOCRSeverity(f.Severity),
				Category:    clip(strings.TrimSpace(f.Category), factoryOCRMaxCategoryBytes, false),
				Path:        path,
				StartLine:   start,
				EndLine:     end,
				Explanation: explanation,
			})
		}
	}
	if wire.Comparison != nil {
		comp, cut := factoryOCRComparisonSanitize(wire.Comparison, factoryOCRComparisonCoverageReviewed(&run))
		truncated = truncated || cut
		run.Comparison = factoryOCRComparisonIdentity(comp, run.SessionID)
	}
	if run.State == factoryOCRStateComplete {
		if truncated {
			run.State = factoryOCRStatePartial
			if run.ReasonCode == "" {
				run.ReasonCode = "truncated"
			}
		} else if run.Coverage != nil && (run.Coverage.Failed > 0 || run.Coverage.Waived > 0) {
			run.State = factoryOCRStatePartial
			if run.ReasonCode == "" {
				run.ReasonCode = "incomplete_coverage"
			}
		}
	}
	if factoryOCRTerminalState(run.State) && run.State != factoryOCRStateComplete && run.State != factoryOCRStatePartial {
		run.Findings = nil
		if run.Comparison != nil {
			// A failed, skipped or unavailable run reviewed nothing: its
			// comparison keeps no findings and reads unavailable, never
			// available evidence (factory OCR D3, D4). The session
			// identities stay for the explanation.
			run.Comparison = &FactoryOCRComparison{
				State:           factoryOCRStateUnavailable,
				ReasonCode:      "run_" + run.State,
				BeforeSessionID: run.Comparison.BeforeSessionID,
				AfterSessionID:  run.Comparison.AfterSessionID,
			}
		}
	}
	run.Truncated = truncated
	// A partial run — truncated evidence included — never proves an earlier
	// finding was re-checked: resolved comparison findings are shown as
	// unreviewed, never resolved (factory OCR D3, D6).
	factoryOCRComparisonUnreview(&run)
	if err := factoryOCRRunValidate(&run); err != nil {
		run.State = factoryOCRStateUnavailable
		run.ReasonCode = "invalid_result"
		run.Findings = nil
		run.Coverage = nil
		run.Usage = nil
		run.Comparison = nil
		run.Truncated = false
		return run, nil
	}
	return run, nil
}

// factoryOCRComparisonCoverageReviewed reports whether the after run actually
// reviewed the coverage it claims. Only that proves an earlier finding was
// re-checked: a partial, failed or incomplete run never does.
func factoryOCRComparisonCoverageReviewed(run *FactoryOCRRun) bool {
	return run != nil && run.State == factoryOCRStateComplete && run.Coverage != nil &&
		run.Coverage.Selected > 0 && run.Coverage.Failed == 0 && run.Coverage.Waived == 0 &&
		run.Coverage.Completed+run.Coverage.Reused >= run.Coverage.Selected
}

// factoryOCRComparisonUnreview moves resolved comparison findings to
// notReviewed whenever the run can no longer prove they were re-checked: only
// a complete run with actual reviewed coverage displays resolved findings
// (factory OCR D3, D6). The moved findings stay bounded by the finding cap;
// anything past it is dropped and the run marked truncated.
func factoryOCRComparisonUnreview(run *FactoryOCRRun) {
	if run == nil || run.Comparison == nil || run.Comparison.State != factoryOCRComparisonAvailable ||
		run.State == factoryOCRStateComplete || len(run.Comparison.Resolved) == 0 {
		return
	}
	c := run.Comparison
	room := factoryOCRMaxFindings - len(c.NotReviewed)
	if room < 0 {
		room = 0
	}
	if len(c.Resolved) > room {
		c.NotReviewed = append(c.NotReviewed, c.Resolved[:room]...)
		run.Truncated = true
	} else {
		c.NotReviewed = append(c.NotReviewed, c.Resolved...)
	}
	c.Resolved = nil
}

// factoryOCRComparisonSanitize bounds one comparison: paths are relative,
// severities keep unknown explicit, explanations are clipped to 64 KiB in total
// and each bucket to 40 findings. Resolved findings are kept only when the run's
// actual reviewed coverage proves them; otherwise they are unreviewed.
func factoryOCRComparisonSanitize(in *FactoryOCRComparison, reviewed bool) (*FactoryOCRComparison, bool) {
	if in == nil {
		return nil, false
	}
	truncated := false
	clipLine := func(s string, max int) string {
		out, cut := factoryOCRClipString(s, max, false)
		truncated = truncated || cut
		return out
	}
	clipText := func(s string, max int) string {
		out, cut := factoryOCRClipString(s, max, true)
		truncated = truncated || cut
		return out
	}
	state := strings.ToLower(strings.TrimSpace(in.State))
	if state != factoryOCRComparisonAvailable && state != factoryOCRStateUnavailable {
		state = factoryOCRStateUnavailable
	}
	out := &FactoryOCRComparison{
		State:           state,
		ReasonCode:      clipLine(strings.TrimSpace(in.ReasonCode), factoryOCRMaxRunIDBytes),
		BeforeSessionID: clipLine(strings.TrimSpace(in.BeforeSessionID), factoryOCRMaxSessionBytes),
		AfterSessionID:  clipLine(strings.TrimSpace(in.AfterSessionID), factoryOCRMaxSessionBytes),
	}
	if out.State != factoryOCRComparisonAvailable {
		// An unavailable comparison carries no evidence buckets, so a malformed
		// bucket cannot mark it truncated or surface findings.
		return out, truncated
	}
	budget := factoryOCRMaxEvidenceBytes
	decode := func(items []FactoryOCRComparisonFinding) []FactoryOCRComparisonFinding {
		var out []FactoryOCRComparisonFinding
		for _, f := range items {
			if len(out) >= factoryOCRMaxFindings {
				truncated = true
				break
			}
			path, over, ok := factoryOCRPathValid(f.Path)
			truncated = truncated || over
			if !ok {
				continue
			}
			if budget <= 0 {
				truncated = true
				break
			}
			explanation := clipText(f.Explanation, budget)
			budget -= len(explanation)
			if budget < 0 {
				budget = 0
			}
			start, end := f.StartLine, f.EndLine
			if start < 0 {
				start = 0
			}
			if end < 0 {
				end = 0
			}
			if start > 0 && end == 0 {
				end = start
			}
			if end > 0 && start == 0 {
				start = end
			}
			if start > 0 && end > 0 && end < start {
				start, end = end, start
			}
			out = append(out, FactoryOCRComparisonFinding{
				Path:        path,
				Category:    clipLine(strings.TrimSpace(f.Category), factoryOCRMaxCategoryBytes),
				Severity:    factoryOCRSeverity(f.Severity),
				StartLine:   start,
				EndLine:     end,
				Explanation: explanation,
			})
		}
		return out
	}
	out.New = decode(in.New)
	out.Persisting = decode(in.Persisting)
	resolved := decode(in.Resolved)
	out.NotReviewed = decode(in.NotReviewed)
	if reviewed {
		out.Resolved = resolved
	} else {
		// Actual reviewed coverage is required before displaying resolved;
		// otherwise the earlier findings are unreviewed, never resolved.
		for _, f := range resolved {
			if len(out.NotReviewed) >= factoryOCRMaxFindings {
				truncated = true
				break
			}
			out.NotReviewed = append(out.NotReviewed, f)
		}
	}
	return out, truncated
}

// factoryOCRComparisonIdentity requires both run identities on an available
// comparison and discards every bucket of an unavailable one.
func factoryOCRComparisonIdentity(c *FactoryOCRComparison, session string) *FactoryOCRComparison {
	if c == nil {
		return nil
	}
	if c.State != factoryOCRComparisonAvailable {
		c.New, c.Persisting, c.Resolved, c.NotReviewed = nil, nil, nil, nil
		if c.ReasonCode == "" {
			c.ReasonCode = "unavailable"
		}
		return c
	}
	if session == "" || c.BeforeSessionID == "" || c.AfterSessionID == "" ||
		c.AfterSessionID != session || c.BeforeSessionID == c.AfterSessionID {
		return &FactoryOCRComparison{
			State:          factoryOCRStateUnavailable,
			ReasonCode:     "identity_mismatch",
			AfterSessionID: c.AfterSessionID,
		}
	}
	return c
}

// factoryOCRComparisonValidate checks a persisted comparison's state, both run
// identities, bounds and paths, and that resolved findings are present only
// with actual reviewed coverage.
func factoryOCRComparisonValidate(run *FactoryOCRRun) error {
	c := run.Comparison
	if c == nil {
		return nil
	}
	if c.State != factoryOCRComparisonAvailable && c.State != factoryOCRStateUnavailable {
		return fmt.Errorf("ocr comparison state %q is invalid", c.State)
	}
	if problem := factoryOCRTextProblem(c.ReasonCode, factoryOCRMaxRunIDBytes, false); problem != "" {
		return fmt.Errorf("ocr comparison reasonCode %s", problem)
	}
	if problem := factoryOCRTextProblem(c.BeforeSessionID, factoryOCRMaxSessionBytes, false); problem != "" {
		return fmt.Errorf("ocr comparison before session %s", problem)
	}
	if problem := factoryOCRTextProblem(c.AfterSessionID, factoryOCRMaxSessionBytes, false); problem != "" {
		return fmt.Errorf("ocr comparison after session %s", problem)
	}
	if c.State == factoryOCRComparisonAvailable && (c.BeforeSessionID == "" || c.AfterSessionID == "") {
		return fmt.Errorf("an available comparison requires both run identities")
	}
	evidence := 0
	for _, bucket := range []struct {
		name  string
		items []FactoryOCRComparisonFinding
	}{
		{"new", c.New}, {"persisting", c.Persisting}, {"resolved", c.Resolved}, {"notReviewed", c.NotReviewed},
	} {
		if len(bucket.items) > factoryOCRMaxFindings {
			return fmt.Errorf("ocr comparison %s has too many findings", bucket.name)
		}
		for _, f := range bucket.items {
			if f.Path == "" || factorySnapshotPathProblem(f.Path) != "" {
				return fmt.Errorf("ocr comparison %s names an unsafe path", bucket.name)
			}
			if problem := factoryOCRTextProblem(f.Path, factoryOCRMaxPathBytes, false); problem != "" {
				return fmt.Errorf("ocr comparison path %s", problem)
			}
			if problem := factoryOCRTextProblem(f.Category, factoryOCRMaxCategoryBytes, false); problem != "" {
				return fmt.Errorf("ocr comparison category %s", problem)
			}
			if problem := factoryOCRTextProblem(f.Severity, factoryOCRMaxCategoryBytes, false); problem != "" {
				return fmt.Errorf("ocr comparison severity %s", problem)
			}
			if problem := factoryOCRTextProblem(f.Explanation, factoryOCRMaxEvidenceBytes, true); problem != "" {
				return fmt.Errorf("ocr comparison explanation %s", problem)
			}
			evidence += len(f.Explanation)
			if evidence > factoryOCRMaxEvidenceBytes {
				return fmt.Errorf("ocr comparison evidence exceeds bound")
			}
			if f.StartLine < 0 || f.EndLine < 0 {
				return fmt.Errorf("ocr comparison line is negative")
			}
		}
	}
	if c.State != factoryOCRComparisonAvailable &&
		(len(c.New) > 0 || len(c.Persisting) > 0 || len(c.Resolved) > 0 || len(c.NotReviewed) > 0) {
		return fmt.Errorf("an unavailable comparison carries findings")
	}
	if len(c.Resolved) > 0 && !factoryOCRComparisonCoverageReviewed(run) {
		return fmt.Errorf("resolved comparison findings require actual reviewed coverage")
	}
	return nil
}

// factoryOCRRunSameKey reports whether two runs describe the same approved
// range and frozen OCR selection.
func factoryOCRRunSameKey(a, b FactoryOCRRun) bool {
	return a.EffectID == b.EffectID &&
		a.ApprovalRevision == b.ApprovalRevision &&
		a.BaseSHA == b.BaseSHA &&
		a.HeadSHA == b.HeadSHA &&
		a.Profile == b.Profile &&
		a.Digest == b.Digest
}

// factoryOCRRunSameRange reports whether two runs describe the same approved
// range, OCR range and frozen selection, whichever review effect each belongs
// to.
func factoryOCRRunSameRange(a, b FactoryOCRRun) bool {
	return a.ApprovalRevision == b.ApprovalRevision &&
		a.BaseSHA == b.BaseSHA &&
		a.HeadSHA == b.HeadSHA &&
		a.Profile == b.Profile &&
		a.Digest == b.Digest &&
		a.OCRBaseSHA == b.OCRBaseSHA &&
		a.OCRHeadSHA == b.OCRHeadSHA
}

// factoryOCRRunCancelled reports whether run was cut short by a cancellation,
// such as a daemon restart. It holds no evidence, so a later review step on the
// round replaces it instead of reusing it.
func factoryOCRRunCancelled(run *FactoryOCRRun) bool {
	return run != nil && run.State == factoryOCRStateUnavailable && run.ReasonCode == "cancelled"
}

// factoryOCRRunReusable reports whether a round already holds a settled run
// for want. A settled unavailable run is reused too: interruption is recorded
// once, and a resume does not repeat paid work (D4). A cancelled run is the
// exception: it holds no evidence, so the review runs OCR again.
func factoryOCRRunReusable(run *FactoryOCRRun, want FactoryOCRRun) bool {
	if run == nil || run.State == factoryOCRStateRunning || factoryOCRRunCancelled(run) {
		return false
	}
	return factoryOCRRunSameKey(*run, want) &&
		run.OCRBaseSHA == want.OCRBaseSHA &&
		run.OCRHeadSHA == want.OCRHeadSHA
}

// factoryOCRPendingReviewRound checks that effectID is the newest effect, a
// dispatched review still pending, and that the item is not stopped, closed or
// discarded. It returns the effect and round indexes.
func factoryOCRPendingReviewRound(i *FactoryItem, effectID string) (int, int, error) {
	if len(i.Effects) == 0 {
		return -1, -1, fmt.Errorf("%w: no pending review effect", ErrFactoryConflict)
	}
	ei := len(i.Effects) - 1
	e := i.Effects[ei]
	if e.ID != effectID || e.Kind != "review" {
		return -1, -1, fmt.Errorf("%w: effect %s is not the pending review", ErrFactoryConflict, effectID)
	}
	if e.Status != "dispatched" && e.Status != "prepared" {
		return -1, -1, fmt.Errorf("%w: review effect %s is %s, not pending", ErrFactoryConflict, effectID, e.Status)
	}
	switch i.State {
	case "stopping", "stopped", "closed", "discarded", "draft":
		return -1, -1, fmt.Errorf("%w: item is %s, so no ocr evidence may be written", ErrFactoryConflict, i.State)
	}
	ri := -1
	for n := len(i.Rounds) - 1; n >= 0; n-- {
		if (e.Round > 0 && i.Rounds[n].Number == e.Round) || (e.Round == 0 && n == len(i.Rounds)-1) {
			ri = n
			break
		}
	}
	if ri < 0 {
		return -1, -1, fmt.Errorf("%w: review effect %s names no round", ErrFactoryConflict, effectID)
	}
	return ei, ri, nil
}

// factoryOCRStartGuard validates a running-run start against the latest item
// under the store's lock.
func factoryOCRStartGuard(i *FactoryItem, effectID string, run FactoryOCRRun) error {
	ei, ri, err := factoryOCRPendingReviewRound(i, effectID)
	if err != nil {
		return err
	}
	e := i.Effects[ei]
	r := &i.Rounds[ri]
	if run.State != factoryOCRStateRunning {
		return fmt.Errorf("%w: a start must record the running state", ErrFactoryConflict)
	}
	if run.EffectID != effectID {
		return fmt.Errorf("%w: ocr run effect does not match", ErrFactoryConflict)
	}
	if len(i.Approvals) > 0 && !factoryRevisionCurrent(*i, run.ApprovalRevision) {
		return fmt.Errorf("%w: the approval revision moved since the ocr run was keyed", ErrFactoryConflict)
	}
	if e.ApprovalRevision != 0 && !factoryRevisionsAlike(*i, run.ApprovalRevision, e.ApprovalRevision) {
		return fmt.Errorf("%w: ocr run approval revision does not match the review effect", ErrFactoryConflict)
	}
	if r.ApprovalRevision != 0 && !factoryRevisionsAlike(*i, run.ApprovalRevision, r.ApprovalRevision) {
		return fmt.Errorf("%w: ocr run approval revision does not match the round", ErrFactoryConflict)
	}
	if e.ExpectedBase != "" && run.BaseSHA != e.ExpectedBase {
		return fmt.Errorf("%w: ocr run base does not match the review effect", ErrFactoryConflict)
	}
	if e.ExpectedHead != "" && run.HeadSHA != e.ExpectedHead {
		return fmt.Errorf("%w: ocr run head does not match the review effect", ErrFactoryConflict)
	}
	if r.HeadSHA != "" && run.HeadSHA != r.HeadSHA {
		return fmt.Errorf("%w: ocr run head does not match the round", ErrFactoryConflict)
	}
	if r.OCRRun != nil && r.OCRRun.EffectID == effectID {
		if factoryOCRRunSameKey(*r.OCRRun, run) && r.OCRRun.State == factoryOCRStateRunning {
			// Already started for this exact key: keep the durable record.
			return ErrFactoryOCRAlreadyRecorded
		}
		// A cancelled run holds no evidence: the same run started again
		// replaces it. Every other settled run, and a cancelled one for another
		// key, is still refused.
		if !(factoryOCRRunCancelled(r.OCRRun) && factoryOCRRunSameKey(*r.OCRRun, run)) {
			return fmt.Errorf("%w: the round already carries ocr evidence for another range or state", ErrFactoryConflict)
		}
	}
	copied := run
	r.OCRRun = &copied
	return nil
}

// ErrFactoryOCRAlreadyRecorded is the internal sentinel a repeated start with
// the same key answers with; the caller reads the existing running run.
var ErrFactoryOCRAlreadyRecorded = errors.New("factory: ocr run already recorded")

// factoryOCRFinishGuard validates a terminal run against the latest item under
// the store's lock. A stale completion after a stop, approval change or
// restack is refused and cannot overwrite evidence.
func factoryOCRFinishGuard(i *FactoryItem, effectID string, run FactoryOCRRun) error {
	ei, ri, err := factoryOCRPendingReviewRound(i, effectID)
	if err != nil {
		return err
	}
	e := i.Effects[ei]
	r := &i.Rounds[ri]
	if !factoryOCRTerminalState(run.State) {
		return fmt.Errorf("%w: a finish must record a terminal state", ErrFactoryConflict)
	}
	if run.EffectID != effectID {
		return fmt.Errorf("%w: ocr completion effect does not match", ErrFactoryConflict)
	}
	if len(i.Approvals) > 0 && !factoryRevisionCurrent(*i, run.ApprovalRevision) {
		return fmt.Errorf("%w: the approval revision moved while the ocr run was running", ErrFactoryConflict)
	}
	if e.ApprovalRevision != 0 && !factoryRevisionsAlike(*i, run.ApprovalRevision, e.ApprovalRevision) {
		return fmt.Errorf("%w: ocr completion approval revision does not match the review effect", ErrFactoryConflict)
	}
	if r.ApprovalRevision != 0 && !factoryRevisionsAlike(*i, run.ApprovalRevision, r.ApprovalRevision) {
		return fmt.Errorf("%w: ocr completion approval revision does not match the round", ErrFactoryConflict)
	}
	if e.ExpectedBase != "" && run.BaseSHA != e.ExpectedBase {
		return fmt.Errorf("%w: ocr completion base does not match the review effect", ErrFactoryConflict)
	}
	if e.ExpectedHead != "" && run.HeadSHA != e.ExpectedHead {
		return fmt.Errorf("%w: ocr completion head does not match the review effect", ErrFactoryConflict)
	}
	if r.HeadSHA != "" && run.HeadSHA != r.HeadSHA {
		return fmt.Errorf("%w: the round head moved while the ocr run was running", ErrFactoryConflict)
	}
	if r.OCRRun == nil || r.OCRRun.State != factoryOCRStateRunning || !factoryOCRRunSameKey(*r.OCRRun, run) {
		return fmt.Errorf("%w: no matching running ocr run to complete", ErrFactoryConflict)
	}
	copied := run
	r.OCRRun = &copied
	return nil
}

// factoryOCRRunMutate applies one guarded OCR mutation against the latest
// journal revision, retrying only when another writer moved the version. The
// store serialises each append; the controller refreshes its snapshot after
// every successful write and never holds a lock over an RPC.
func (c *FactoryController) factoryOCRRunMutate(itemID, effectID, tag string, mutate func(*FactoryItem) error) (FactoryItem, error) {
	if c == nil || c.store == nil {
		return FactoryItem{}, ErrFactoryUnavailable
	}
	var lastErr error
	for attempt := 0; attempt < 8; attempt++ {
		item, err := c.store.Get(itemID)
		if err != nil {
			return FactoryItem{}, err
		}
		raw, _ := json.Marshal(map[string]any{"internal": "ocr_" + tag, "effect": effectID, "attempt": attempt})
		requestID := fmt.Sprintf("internal-ocr-%s-%s-%s-%d-%d", itemID, tag, effectID, item.Version, attempt)
		saved, err := c.store.Update(itemID, requestID, item.Version, raw, mutate, c.now())
		if err == nil {
			c.noteItem(saved)
			return saved, nil
		}
		lastErr = err
		if errors.Is(err, ErrFactoryOCRAlreadyRecorded) {
			// Not a stale version: the same running run is already recorded.
			return FactoryItem{}, err
		}
		var stale *factoryStaleError
		if errors.As(err, &stale) {
			continue
		}
		return FactoryItem{}, err
	}
	return FactoryItem{}, lastErr
}

// factoryOCRRunStart journals the transient running state before launch. The
// run starts out saying it is waiting for the host slot (C1); the agent's
// progress value that it began clears the reason in the journal write that
// follows. A repeated start for the exact same key answers
// ErrFactoryOCRAlreadyRecorded so the caller never launches a duplicate paid
// RPC.
func (c *FactoryController) factoryOCRRunStart(itemID, effectID string, run FactoryOCRRun) (FactoryItem, error) {
	run.State = factoryOCRStateRunning
	run.ReasonCode = factoryOCRWaitingReason
	run.Coverage = nil
	run.Findings = nil
	run.Usage = nil
	run.Truncated = false
	if err := factoryOCRRunValidate(&run); err != nil {
		return FactoryItem{}, fmt.Errorf("%w: %v", ErrFactoryConflict, err)
	}
	saved, err := c.factoryOCRRunMutate(itemID, effectID, "start", func(dst *FactoryItem) error {
		return factoryOCRStartGuard(dst, effectID, run)
	})
	if errors.Is(err, ErrFactoryOCRAlreadyRecorded) {
		return FactoryItem{}, err
	}
	return saved, err
}

// factoryOCRRunFinish journals a terminal result, guarded against the latest
// journal revision and the pending review effect.
func (c *FactoryController) factoryOCRRunFinish(itemID, effectID string, run FactoryOCRRun) (FactoryItem, error) {
	if err := factoryOCRRunValidate(&run); err != nil {
		return FactoryItem{}, fmt.Errorf("%w: %v", ErrFactoryConflict, err)
	}
	return c.factoryOCRRunMutate(itemID, effectID, "finish", func(dst *FactoryItem) error {
		return factoryOCRFinishGuard(dst, effectID, run)
	})
}

// errFactoryOCRAdoptNoChange is the sentinel a journal mutation returns when
// the round's run is not adoptable, so the update writes nothing.
var errFactoryOCRAdoptNoChange = errors.New("factory: ocr run not adopted")

// factoryOCRWaitingReason is the run's existing reason code while it waits for
// another automated review to release the host slot (C1).
const factoryOCRWaitingReason = "waiting"

// errFactoryOCRNoChange is the sentinel a no-op journal mutation returns.
var errFactoryOCRNoChange = errors.New("factory: ocr run already began")

// factoryOCRRunBegan journals that the waiting run acquired the host slot and
// began, clearing its waiting reason while it is still running. A second began
// for the same run changes nothing.
func (c *FactoryController) factoryOCRRunBegan(itemID, effectID string, want FactoryOCRRun) error {
	_, err := c.factoryOCRRunMutate(itemID, effectID, "began", func(dst *FactoryItem) error {
		_, ri, err := factoryOCRPendingReviewRound(dst, effectID)
		if err != nil {
			return err
		}
		r := &dst.Rounds[ri]
		if r.OCRRun == nil || r.OCRRun.State != factoryOCRStateRunning || !factoryOCRRunSameKey(*r.OCRRun, want) {
			return fmt.Errorf("%w: no matching running ocr run to mark begun", ErrFactoryConflict)
		}
		if r.OCRRun.ReasonCode == "" {
			return errFactoryOCRNoChange
		}
		copied := *r.OCRRun
		copied.ReasonCode = ""
		r.OCRRun = &copied
		return nil
	})
	if errors.Is(err, errFactoryOCRNoChange) {
		return nil
	}
	return err
}

// factoryOCRRunAdopt moves the round's settled run to a later review effect of
// the same round, so a continued review reads the evidence already there. It
// answers false, and changes nothing, when the round has no run, the run
// already belongs to want's effect, it is still running, it was cancelled, or
// its range differs.
func (c *FactoryController) factoryOCRRunAdopt(itemID, effectID string, want FactoryOCRRun) (bool, error) {
	_, err := c.factoryOCRRunMutate(itemID, effectID, "adopt", func(dst *FactoryItem) error {
		_, ri, err := factoryOCRPendingReviewRound(dst, effectID)
		if err != nil {
			return err
		}
		r := &dst.Rounds[ri]
		if r.OCRRun == nil || r.OCRRun.EffectID == want.EffectID ||
			r.OCRRun.State == factoryOCRStateRunning || factoryOCRRunCancelled(r.OCRRun) || !factoryOCRRunSameRange(*r.OCRRun, want) {
			return errFactoryOCRAdoptNoChange
		}
		copied := *r.OCRRun
		copied.EffectID = want.EffectID
		r.OCRRun = &copied
		return nil
	})
	if errors.Is(err, errFactoryOCRAdoptNoChange) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// factoryOCRSetAsideGuard validates a run whose outcome was decided before
// launch against the latest item under the store's lock: the round carries no
// running entry to finish, so the terminal state is installed directly.
func factoryOCRSetAsideGuard(i *FactoryItem, effectID string, run FactoryOCRRun) error {
	ei, ri, err := factoryOCRPendingReviewRound(i, effectID)
	if err != nil {
		return err
	}
	e := i.Effects[ei]
	r := &i.Rounds[ri]
	if !factoryOCRTerminalState(run.State) || run.State == factoryOCRStateComplete {
		return fmt.Errorf("%w: a set-aside must record a non-complete terminal state", ErrFactoryConflict)
	}
	if run.EffectID != effectID {
		return fmt.Errorf("%w: ocr set-aside effect does not match", ErrFactoryConflict)
	}
	if len(i.Approvals) > 0 && !factoryRevisionCurrent(*i, run.ApprovalRevision) {
		return fmt.Errorf("%w: the approval revision moved before the ocr set-aside", ErrFactoryConflict)
	}
	if e.ApprovalRevision != 0 && !factoryRevisionsAlike(*i, run.ApprovalRevision, e.ApprovalRevision) {
		return fmt.Errorf("%w: ocr set-aside approval revision does not match the review effect", ErrFactoryConflict)
	}
	if r.ApprovalRevision != 0 && !factoryRevisionsAlike(*i, run.ApprovalRevision, r.ApprovalRevision) {
		return fmt.Errorf("%w: ocr set-aside approval revision does not match the round", ErrFactoryConflict)
	}
	if e.ExpectedBase != "" && run.BaseSHA != e.ExpectedBase {
		return fmt.Errorf("%w: ocr set-aside base does not match the review effect", ErrFactoryConflict)
	}
	if e.ExpectedHead != "" && run.HeadSHA != e.ExpectedHead {
		return fmt.Errorf("%w: ocr set-aside head does not match the review effect", ErrFactoryConflict)
	}
	if r.HeadSHA != "" && run.HeadSHA != r.HeadSHA {
		return fmt.Errorf("%w: the round head moved before the ocr set-aside", ErrFactoryConflict)
	}
	if r.OCRRun != nil && r.OCRRun.EffectID == effectID {
		// A pre-launch running entry is superseded by its terminal outcome, and
		// a cancelled run holds no evidence and is replaced by the same key; a
		// run that never launched is never left looking cancelled.
		if !factoryOCRRunSameKey(*r.OCRRun, run) ||
			(r.OCRRun.State != factoryOCRStateRunning && !factoryOCRRunCancelled(r.OCRRun)) {
			return fmt.Errorf("%w: the round already carries ocr evidence for another range or state", ErrFactoryConflict)
		}
	}
	copied := run
	r.OCRRun = &copied
	return nil
}

// factoryOCRSetAside journals a run whose outcome was decided before launch
// (factory OCR D6): an empty repair delta is skipped, and a repair base that
// is not an ancestor of the head is unavailable. The terminal state lands in
// one guarded journal mutation, so no round is ever stranded in a transient
// running state and no paid RPC is ever launched.
func (c *FactoryController) factoryOCRSetAside(itemID, effectID string, run FactoryOCRRun, state, reason string) error {
	run.State = state
	run.ReasonCode = reason
	run.Coverage = nil
	run.Findings = nil
	run.Usage = nil
	run.Truncated = false
	run.Comparison = nil
	if err := factoryOCRRunValidate(&run); err != nil {
		return fmt.Errorf("%w: %v", ErrFactoryConflict, err)
	}
	_, err := c.factoryOCRRunMutate(itemID, effectID, "set_aside", func(dst *FactoryItem) error {
		return factoryOCRSetAsideGuard(dst, effectID, run)
	})
	if errors.Is(err, ErrFactoryOCRAlreadyRecorded) {
		return nil
	}
	return err
}

// factoryOCRHasRunning reports whether any round carries a running run.
func factoryOCRHasRunning(i FactoryItem) bool {
	for _, r := range i.Rounds {
		if r.OCRRun != nil && r.OCRRun.State == factoryOCRStateRunning {
			return true
		}
	}
	return false
}

// factoryOCRMarkInterrupted turns every running run into an unavailable one.
// It is what recovery does to an ambiguous run: the paid work is not repeated,
// and the run can never masquerade as a clean result.
func factoryOCRMarkInterrupted(i *FactoryItem) bool {
	changed := false
	for n := range i.Rounds {
		r := &i.Rounds[n]
		if r.OCRRun == nil || r.OCRRun.State != factoryOCRStateRunning {
			continue
		}
		copied := *r.OCRRun
		copied.State = factoryOCRStateUnavailable
		copied.ReasonCode = "interrupted"
		copied.Coverage = nil
		copied.Findings = nil
		copied.Usage = nil
		copied.Truncated = false
		r.OCRRun = &copied
		changed = true
	}
	return changed
}

// factoryOCRWorkerBinding is the trusted control metadata a reviewer session's
// spawn binds: the canonical trusted project root the OCR grant names, and the
// worker identity the session serves. It is never read from a review request.
type factoryOCRWorkerBinding struct {
	Project string `json:"project"`
	Worker  string `json:"worker"`
}

// factoryOCRWorkerBindingForAgent answers the trusted OCR worker binding a
// restored or recovered reviewer agent was spawned with (factory OCR D2), or nil
// for every other agent. The binding is persisted on the agent record; a record
// written before it was persisted is derived from the item's latest approval and
// the worker's spawn effect, the same project and worker its spawn bound.
func (f *Fleet) factoryOCRWorkerBindingForAgent(a Agent) *factoryOCRWorkerBinding {
	if a.FactoryRole != "reviewer" || a.FactoryItemID == "" || a.FactorySpawnEffectID == "" {
		return nil
	}
	if worker := cloneOCRWorker(a.OCRWorker); worker != nil {
		return worker
	}
	if f == nil || f.factory == nil || f.factory.store == nil {
		return nil
	}
	item, err := f.factory.store.Get(a.FactoryItemID)
	if err != nil || len(item.Approvals) == 0 {
		return nil
	}
	conf := item.Approvals[len(item.Approvals)-1].Config
	if conf.OCR == nil || !factoryOCRModeActive(conf.OCR.Mode) {
		return nil
	}
	return &factoryOCRWorkerBinding{
		Project: conf.ProjectRoot,
		Worker:  "reviewer:" + a.FactorySpawnEffectID,
	}
}

// factoryOCRShadowDeadline bounds one bridge-side shadow pass. It is the
// longest wait for the host slot, internal/ocr.MaxLeaseWait (20 minutes), plus
// the longest profile timeout, internal/ocr.MaxTimeout (60 minutes), plus a
// minute, so the agent's answer wins when it can, while a wedged agent still
// cannot hold the review forever. web/ cannot import internal/ocr, so the
// values are repeated here. It is a var so a test can shorten it.
var factoryOCRShadowDeadline = 81 * time.Minute

// factoryOCRReviewMethod is the driver-only ACP call on the live reviewer
// session (factory OCR D2).
const factoryOCRReviewMethod = "session/ocr_review"

// factoryOCRUnread names the files the item's latest automated review under
// this approval selected and did not finish for want of budget.
func factoryOCRUnread(item FactoryItem, effect FactoryEffect) []string {
	revision := effect.ApprovalRevision
	if revision == 0 && len(item.Approvals) > 0 {
		revision = item.Approvals[len(item.Approvals)-1].Revision
	}
	for n := len(item.Rounds) - 1; n >= 0; n-- {
		r := item.Rounds[n]
		if r.OCRRun == nil || !factoryRevisionsAlike(item, r.ApprovalRevision, revision) {
			continue
		}
		run := r.OCRRun
		if run.Coverage == nil {
			// An unavailable run (interrupted, cancelled, deadline) records no
			// coverage: the unread files of the last run that did are still
			// owed to the next review (C4).
			continue
		}
		return factoryOCRFailedBudgetPaths(run.Coverage.FailedItems)
	}
	return nil
}

// factoryOCRFailedBudgetPaths names the files a coverage sample records as
// failed for want of budget, in order and once each.
func factoryOCRFailedBudgetPaths(items []FactoryOCRFailedItem) []string {
	var paths []string
	seen := map[string]bool{}
	for _, fi := range items {
		path := strings.TrimSpace(fi.Path)
		if path == "" || seen[path] || !strings.EqualFold(strings.TrimSpace(fi.Classification), "budget") {
			continue
		}
		seen[path] = true
		paths = append(paths, path)
	}
	return paths
}

// factoryOCRApprovalForEffect answers the approval revision a review effect
// ran under.
func factoryOCRApprovalForEffect(item FactoryItem, effect FactoryEffect) (FactoryApproval, bool) {
	if len(item.Approvals) == 0 {
		return FactoryApproval{}, false
	}
	if effect.ApprovalRevision != 0 {
		for _, a := range item.Approvals {
			if a.Revision == effect.ApprovalRevision {
				return a, true
			}
		}
		return FactoryApproval{}, false
	}
	return item.Approvals[len(item.Approvals)-1], true
}

// factoryOCRPromptAssisted reports whether the review effect runs under the
// assisted OCR mode, the one mode that supplies matching evidence to the
// reviewer prompt as quoted data. Shadow never supplies evidence to the prompt
// (factory OCR D4, D5).
func factoryOCRPromptAssisted(item FactoryItem, effect FactoryEffect) bool {
	if effect.Kind != "review" {
		return false
	}
	approval, ok := factoryOCRApprovalForEffect(item, effect)
	return ok && approval.Config.OCR != nil && approval.Config.OCR.Mode == factoryOCRModeAssisted
}

// factoryOCRRoundForEffect answers the round a review effect names.
func factoryOCRRoundForEffect(item FactoryItem, effect FactoryEffect) *FactoryRound {
	if len(item.Rounds) == 0 {
		return nil
	}
	if effect.Round > 0 {
		for n := range item.Rounds {
			if item.Rounds[n].Number == effect.Round {
				return &item.Rounds[n]
			}
		}
		return nil
	}
	return &item.Rounds[len(item.Rounds)-1]
}

// factoryOCRBackgroundPart answers heading, a line break, text and a line
// break, in at most max bytes with the heading included. Text that does not
// fit is cut on a rune boundary and followed by "\n(shortened)", which is
// counted in max. Blank text, or a max too small for the heading and the mark,
// answers "".
func factoryOCRBackgroundPart(heading, text string, max int) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	whole := heading + "\n" + text + "\n"
	if len(whole) <= max {
		return whole
	}
	const mark = "\n(shortened)"
	if max < len(heading)+1+len(mark)+1 {
		return ""
	}
	cut := factoryOCRClipBytes(text, max-len(heading)-1-len(mark)-1)
	return heading + "\n" + cut + mark + "\n"
}

// factoryOCRBackground builds the bounded UTF-8 context one shadow OCR pass
// receives: the commits, the reviewer instructions, on a repair round the
// earlier findings of the same approval, the approved specification and the
// approved plan. It carries no developer environment and no transcript, and it
// is never put into the reviewer prompt or the synthesis request.
func factoryOCRBackground(item FactoryItem, effect FactoryEffect, approval FactoryApproval) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Review base SHA: %s\nCandidate head SHA: %s\n", effect.ExpectedBase, effect.ExpectedHead)
	if instructions := strings.TrimSpace(approval.Config.ReviewerInstructions); instructions != "" {
		b.WriteString(factoryOCRBackgroundPart("Reviewer instructions:", instructions, factoryOCRBackgroundInstructionsBytes))
	}
	if effect.Round > 1 {
		var earlier []string
		for n := len(item.Rounds) - 1; n >= 0; n-- {
			r := item.Rounds[n]
			if r.Number >= effect.Round || r.Review == nil || !factoryRevisionsAlike(item, r.ApprovalRevision, approval.Revision) {
				continue
			}
			for _, f := range r.Review.Findings {
				line := fmt.Sprintf("- round %d [%s] %s", r.Number, f.Severity, f.Title)
				if f.Path != "" {
					line += " (" + f.Path + ")"
				}
				if body := strings.TrimSpace(f.Body); body != "" {
					line += ": " + body
				}
				earlier = append(earlier, line)
			}
		}
		if len(earlier) > 0 {
			b.WriteString(factoryOCRBackgroundPart("Earlier findings on this approval:", strings.Join(earlier, "\n"), factoryOCRBackgroundFindingsBytes))
		}
	}
	remaining := factoryOCRMaxBackgroundBytes - b.Len()
	if remaining < 0 {
		remaining = 0
	}
	half := remaining / 2
	planCap := remaining - half
	planPart := factoryOCRBackgroundPart("Approved plan:", approval.Plan, planCap)
	specCap := half
	if len(planPart) < planCap {
		// The plan is shorter than its half: the spec gets what the plan leaves.
		specCap = remaining - len(planPart)
	}
	specPart := factoryOCRBackgroundPart("Approved spec:", approval.Spec, specCap)
	planPart = factoryOCRBackgroundPart("Approved plan:", approval.Plan, remaining-len(specPart))
	b.WriteString(specPart)
	b.WriteString(planPart)
	out, _ := factoryOCRClipString(b.String(), factoryOCRMaxBackgroundBytes, true)
	return out
}

// factoryOCRWorkerCheck verifies the live reviewer session still belongs to
// the item, worker and runtime the effect was dispatched for, and answers the
// checkout path it owns.
func (w *factoryWorkers) factoryOCRWorkerCheck(item FactoryItem, effect FactoryEffect, worker FactoryWorker, rt *agentRuntime) (string, error) {
	if w == nil || w.fleet == nil {
		return "", fmt.Errorf("factory: fleet unavailable")
	}
	a, ok := w.fleet.ws.Agent(worker.AgentID)
	if !ok || a.FactoryItemID != item.ID || a.FactoryRole != worker.Role || a.FactorySpawnEffectID != worker.SpawnEffectID || a.FactoryParked || a.SessionID != worker.SessionID {
		return "", fmt.Errorf("factory: ocr worker ownership mismatch")
	}
	if worker.SessionID == "" || rt == nil || rt.child == nil || w.fleet.sessionIDFor(rt) != worker.SessionID {
		return "", fmt.Errorf("factory: ocr worker session mismatch")
	}
	if cur, err := w.fleet.runtimeForAgent(worker.AgentID); err != nil || cur != rt {
		return "", fmt.Errorf("factory: ocr worker runtime replaced")
	}
	if a.Project == "" {
		return "", fmt.Errorf("factory: ocr worker checkout missing")
	}
	return a.Project, nil
}

// factoryOCRReasonCode maps a session/ocr_review failure to a bounded fixed
// reason code. The raw error text never reaches the journal.
func factoryOCRReasonCode(err error) string {
	var unsupported ErrUnsupported
	if errors.As(err, &unsupported) {
		return "unsupported"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "deadline"
	}
	var rpc *rpcError
	if errors.As(err, &rpc) {
		msg := strings.ToLower(rpc.Message)
		switch {
		case strings.Contains(msg, "busy"):
			return "busy"
		case strings.Contains(msg, "unsupported"):
			return "unsupported"
		case strings.Contains(msg, "cancel"):
			return "cancelled"
		case strings.Contains(msg, "changed since"):
			return "profile_changed"
		case strings.Contains(msg, "not usable"), strings.Contains(msg, "profile"):
			return "profile_denied"
		}
	}
	return "unavailable"
}

// factoryOCRCheckoutAtHead confirms the reviewer checkout is still at the
// approved head when git can answer. An unreadable checkout is left to the
// ownership check and the review's own head check.
func (w *factoryWorkers) factoryOCRCheckoutAtHead(ctx context.Context, project, head string) bool {
	if w == nil || w.fleet == nil || w.fleet.git == nil || project == "" || head == "" {
		return true
	}
	cctx, cancel := context.WithTimeout(ctx, factoryProgressTimeout)
	defer cancel()
	out, err := w.fleet.git.runCtx(cctx, project, Credential{}, "rev-parse", "HEAD")
	if err != nil {
		return true
	}
	return strings.TrimSpace(string(out)) == head
}

// factoryOCRShadowPass runs the opt-in shadow OCR review before the reviewer
// prompt. It is evidence only: a parent cancellation, a checkout drift or a
// journal that rejects the result leaves this function with an error,
// following the existing stop and integrity paths. Every other OCR failure is
// journaled as unavailable and the review goes on unchanged (factory OCR D4).
func (w *factoryWorkers) factoryOCRShadowPass(ctx context.Context, item FactoryItem, effect FactoryEffect, worker FactoryWorker, rt *agentRuntime) error {
	if w == nil || w.fleet == nil || effect.Kind != "review" {
		return nil
	}
	approval, ok := factoryOCRApprovalForEffect(item, effect)
	if !ok || approval.Config.OCR == nil {
		return nil
	}
	ocr := approval.Config.OCR
	if !factoryOCRModeActive(ocr.Mode) {
		return nil
	}
	controller := w.fleet.factory
	if controller == nil || controller.store == nil {
		return nil
	}
	base, head := effect.ExpectedBase, effect.ExpectedHead
	if r := factoryOCRRoundForEffect(item, effect); r != nil {
		if base == "" {
			base = r.BaseSHA
		}
		if head == "" {
			head = r.HeadSHA
		}
	}
	if base == "" || head == "" {
		return nil
	}
	project, err := w.factoryOCRWorkerCheck(item, effect, worker, rt)
	if err != nil {
		return fmt.Errorf("factory: %v", err)
	}
	// A repair round reviews the delta from the head its previous complete
	// review under this approval read, when that head is an ancestor of the
	// head (factory OCR D6) and the target was not merged after it (D4). Every
	// other round, a first review included, reads the item's own change: the
	// approved range moved past any target work the branch has merged (D1, D3).
	own := w.factoryReviewOwnBase(ctx, project, item, base, head)
	ocrBase, ocrHead := own, head
	repair := factoryPreviousReviewHead(item, effect)
	// C2: a lost starting point is not the end. When the previous review head
	// is not an ancestor of the head, read the item's whole own change instead.
	lostStart := false
	if repair != "" && repair != head {
		if ok, _ := w.factoryOCRAncestor(ctx, project, repair, head); !ok {
			if ctx.Err() != nil {
				// A shutdown or stop during the ancestry check is not
				// permanent evidence of a missing base: leave the run to
				// recovery rather than journaling it forever.
				return ctx.Err()
			}
			repair = ""
			lostStart = true
		}
	}
	// C4: files left unread for want of budget widen the next review to the
	// whole own change, so they are not lost; this applies also when the
	// previous review head equals the head.
	unread := len(factoryOCRUnread(item, effect)) > 0
	if unread {
		repair = ""
	}
	if repair != "" && (repair == head || !w.factoryMergedSince(ctx, project, own, repair)) {
		ocrBase = repair
	}
	want := FactoryOCRRun{
		EffectID:         effect.ID,
		ApprovalRevision: approval.Revision,
		BaseSHA:          base,
		HeadSHA:          head,
		Profile:          ocr.Profile,
		Digest:           ocr.Digest,
	}
	if ocrBase != base && ocrBase != head {
		// The approved range and the OCR range are distinct — for a repair or
		// after a merge of the target: record both, so neither range reads as
		// the approved one. A range ending at the approved head would name no
		// repair and is left unrecorded.
		want.OCRBaseSHA, want.OCRHeadSHA = ocrBase, ocrHead
	}
	if (lostStart || unread) && ocrBase == own {
		// The fallback is the item's own change: it must be readable as an
		// ancestor of the head before any paid work. Only a failure to read
		// own itself records the run as unavailable.
		if ok, reason := w.factoryOCRAncestor(ctx, project, own, head); !ok {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err := controller.factoryOCRSetAside(item.ID, effect.ID, want, factoryOCRStateUnavailable, reason); err != nil {
				return fmt.Errorf("factory: ocr set-aside: %w", err)
			}
			return nil
		}
	}
	// Reuse matching evidence already recorded on the round for this approved
	// range: a continuation or recovery never repeats the paid run.
	if latest, err := controller.store.Get(item.ID); err == nil {
		if r := factoryOCRRoundForEffect(latest, effect); r != nil && factoryOCRRunReusable(r.OCRRun, want) {
			return nil
		}
	}
	// A later review effect on the same round adopts the round's settled run
	// for the same range, so a continued review reads the evidence already
	// there instead of running OCR again.
	if adopted, err := controller.factoryOCRRunAdopt(item.ID, effect.ID, want); err != nil {
		return fmt.Errorf("factory: ocr adopt: %w", err)
	} else if adopted {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if repair == head {
		// Identical heads leave an empty delta: the incremental run is skipped
		// and explained, never read as a clean run (factory OCR D6).
		if err := controller.factoryOCRSetAside(item.ID, effect.ID, want, factoryOCRStateSkipped, "empty_delta"); err != nil {
			return fmt.Errorf("factory: ocr set-aside: %w", err)
		}
		return nil
	}
	if _, err := controller.factoryOCRRunStart(item.ID, effect.ID, want); err != nil {
		if errors.Is(err, ErrFactoryOCRAlreadyRecorded) {
			// The exact run is already recorded: never launch a duplicate paid
			// RPC for it.
			return nil
		}
		// Any other refusal (the item moved, stopped, or was re-approved under
		// the pass, or the store failed) is surfaced rather than continuing
		// into the reviewer prompt on stale evidence.
		return fmt.Errorf("factory: ocr start: %w", err)
	}
	background := factoryOCRBackground(item, effect, approval)
	runCtx, cancel := context.WithTimeout(ctx, factoryOCRShadowDeadline)
	defer cancel()
	params := map[string]any{
		"effectId":         effect.ID,
		"profile":          ocr.Profile,
		"digest":           ocr.Digest,
		"base":             ocrBase,
		"head":             ocrHead,
		"background":       background,
		"itemId":           item.ID,
		"approvalRevision": approval.Revision,
	}
	raw, callErr := rt.reg.callWithProgress(runCtx, worker.SessionID, factoryOCRReviewMethod, "ocr_review", params, func(json.RawMessage) {
		// The agent reports that the host slot is held and the run began, so
		// the item stops saying it is waiting. A refusal here is not the
		// review's outcome: the finish guard decides what lands.
		_ = controller.factoryOCRRunBegan(item.ID, effect.ID, want)
	})
	finish := func(run FactoryOCRRun) error {
		if _, err := controller.factoryOCRRunFinish(item.ID, effect.ID, run); err != nil {
			// A rejected finish must not leave the round's run running: try
			// to settle it as unavailable under the same guarded journal,
			// and surface the rejection when that cannot land either.
			if run.State != factoryOCRStateUnavailable {
				settled := run
				settled.State = factoryOCRStateUnavailable
				settled.ReasonCode = "finish_rejected"
				settled.Coverage = nil
				settled.Findings = nil
				settled.Usage = nil
				settled.Comparison = nil
				settled.Truncated = false
				if _, retryErr := controller.factoryOCRRunFinish(item.ID, effect.ID, settled); retryErr == nil {
					return nil
				}
			}
			return err
		}
		return nil
	}
	if callErr != nil {
		run := want
		run.State = factoryOCRStateUnavailable
		if ctx.Err() != nil {
			run.ReasonCode = "cancelled"
			if ferr := finish(run); ferr != nil {
				return errors.Join(ctx.Err(), ferr)
			}
			return ctx.Err()
		}
		if runCtx.Err() == context.DeadlineExceeded || errors.Is(callErr, context.DeadlineExceeded) {
			run.ReasonCode = "deadline"
		} else {
			run.ReasonCode = factoryOCRReasonCode(callErr)
		}
		return finish(run)
	}
	if err := ctx.Err(); err != nil {
		run := want
		run.State = factoryOCRStateUnavailable
		run.ReasonCode = "cancelled"
		if ferr := finish(run); ferr != nil {
			return errors.Join(err, ferr)
		}
		return err
	}
	afterProject, err := w.factoryOCRWorkerCheck(item, effect, worker, rt)
	if err != nil || afterProject != project {
		run := want
		run.State = factoryOCRStateUnavailable
		run.ReasonCode = "checkout_drift"
		if ferr := finish(run); ferr != nil {
			return ferr
		}
		if err != nil {
			return fmt.Errorf("factory: %v", err)
		}
		return fmt.Errorf("factory: ocr worker checkout was replaced")
	}
	if !w.factoryOCRCheckoutAtHead(ctx, project, head) {
		run := want
		run.State = factoryOCRStateUnavailable
		run.ReasonCode = "checkout_drift"
		if ferr := finish(run); ferr != nil {
			return ferr
		}
		return fmt.Errorf("factory: reviewer checkout head changed during ocr")
	}
	run, decodeErr := factoryOCRReviewDecode(want, raw)
	if decodeErr != nil {
		run = want
		run.State = factoryOCRStateUnavailable
		run.ReasonCode = "invalid_result"
	} else if (run.State == factoryOCRStateComplete || run.State == factoryOCRStatePartial) &&
		(run.Model != ocr.Model || run.EngineVersion != ocr.Version) {
		// Response identity must match the frozen descriptor: a mismatched model
		// or version cannot be attached to this approval as evidence.
		run = want
		run.State = factoryOCRStateUnavailable
		run.ReasonCode = "profile_mismatch"
	}
	// A rejected finish is surfaced: the item moved on while OCR ran, so the
	// review does not proceed on stale evidence.
	return finish(run)
}
