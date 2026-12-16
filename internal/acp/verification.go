package acp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/sandbox"
	"marshal/internal/trust"
	"marshal/internal/verification"
)

// The trust helpers are seams for tests: production evaluates the host's real
// store, while an ordinary unit test injects its own answer.
var (
	trustHasProjectConfig = trust.HasProjectConfig
	trustEvaluate         = func(dataDir, root string) (string, bool, error) {
		decision, needsPrompt, err := trust.Evaluate(trust.NewStore(dataDir), root)
		return string(decision), needsPrompt, err
	}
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
		Cases:               append([]string(nil), d.Cases...),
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

// VerificationRunHandler serves session/verification_run: one approved profile
// run against the exact committed candidate of a bound session, in an isolated
// disposable checkout.
//
// It derives the checkout and project identity from the owned session and its
// workspace, resolves the profile from the catalog by digest only, and refuses
// a viewer, an unknown or mismatched session, an untrusted project, malformed
// identity and any request that tries to supply an override.
type VerificationRunHandler struct {
	manager *SessionManager
	home    string
	// load reads the current user-global config (the verification catalog is
	// user-global only). Nil falls back to the session's own effective config.
	load func() (config.Config, error)
	// lookup resolves executable identities. Nil uses verification.HostLookup.
	lookup verification.Lookup
	// executor builds the isolated executor for a session's config. Nil builds
	// verification.NewIsolatedExecutor from the session's sandbox backend.
	executor func(config.Config) verification.Executor
	// projectTrusted reports whether root may be verified. Nil evaluates the
	// real trust store: a project with trust-gated config must be trusted,
	// while a project with no config is allowed.
	projectTrusted func(root string) (bool, error)
}

// NewVerificationRunHandler builds the handler over the host's session manager
// and config manager, sharing the user config loader and the trust store's
// data directory.
func NewVerificationRunHandler(manager *SessionManager, m *ConfigManager) *VerificationRunHandler {
	h := &VerificationRunHandler{manager: manager}
	if m != nil {
		h.home = m.home
		h.load = m.load
	}
	return h
}

// Run serves session/verification_run.
func (h *VerificationRunHandler) Run(ctx context.Context, params json.RawMessage) (any, error) {
	var p acpwire.VerificationRunParams
	if err := decodeVerificationParams(params, &p, acpwire.MethodSessionVerificationRun); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	if err := validateVerificationRunParams(p); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	if h.manager == nil {
		return nil, serverErrorf("verification run: this host has no session manager")
	}
	rt, ok := h.manager.Get(p.SessionID)
	if !ok || rt == nil || rt.State == nil {
		return nil, invalidParamsError("sessionId does not name a session owned by this agent")
	}
	// The checkout and project identity come from the owned session's managed
	// workspace, never from the request.
	root := strings.TrimSpace(rt.State.Workspace().ProjectRoot)
	if root == "" {
		root = strings.TrimSpace(rt.WorkingDir)
	}
	canonical, err := verification.CanonicalRoot(root)
	if err != nil {
		return nil, serverErrorf("verification run: the session's project root is not usable: %v", err)
	}
	trusted, err := h.projectTrustedFor(canonical)
	if err != nil {
		return nil, serverErrorf("verification run: project trust could not be checked: %v", err)
	}
	if !trusted {
		return nil, invalidParamsError("the session's project is not trusted, so its candidate cannot be verified")
	}
	cfg := rt.Config
	if h.load != nil {
		if loaded, lerr := h.load(); lerr == nil {
			cfg = loaded
		}
	}
	phase := strings.TrimSpace(p.Phase)
	if phase == "" {
		phase = "prepublish"
	}
	ex := h.executorFor(cfg)
	ev := verification.Run(ctx, verification.RunInput{
		Catalog:          cfg.VerificationCatalog(),
		Lookup:           h.lookup,
		Executor:         ex,
		ProjectRoot:      canonical,
		ItemID:           p.ItemID,
		EffectID:         p.EffectID,
		ApprovalRevision: p.ApprovalRevision,
		Phase:            phase,
		CaseID:           p.CaseID,
		ProfileDigest:    p.ProfileDigest,
		BaseSHA:          p.BaseSHA,
		HeadSHA:          p.HeadSHA,
		TreeSHA:          p.TreeSHA,
	})
	return acpwire.VerificationRunResult{Evidence: verificationEvidenceWire(ev)}, nil
}

func (h *VerificationRunHandler) executorFor(cfg config.Config) verification.Executor {
	if h.executor != nil {
		return h.executor(cfg)
	}
	return verification.NewIsolatedExecutor(cfg.Tools.Shell.Sandbox.Backend)
}

func (h *VerificationRunHandler) projectTrustedFor(root string) (bool, error) {
	if h.projectTrusted != nil {
		return h.projectTrusted(root)
	}
	// Only trust-gated project config needs a decision; a project with no
	// .marshal/config.toml has no project-supplied policy to protect.
	if !trustHasProjectConfig(root) {
		return true, nil
	}
	decision, _, err := trustEvaluate(config.DataDir(h.home), root)
	if err != nil {
		return false, err
	}
	return decision == "trust_permanent" || decision == "trust_session", nil
}

func validateVerificationRunParams(p acpwire.VerificationRunParams) error {
	if strings.TrimSpace(p.SessionID) == "" {
		return fmt.Errorf("sessionId is required")
	}
	if strings.TrimSpace(p.ItemID) == "" || strings.TrimSpace(p.EffectID) == "" {
		return fmt.Errorf("itemId and effectId are required")
	}
	if p.ApprovalRevision == 0 {
		return fmt.Errorf("approvalRevision is required")
	}
	if strings.TrimSpace(p.ProfileDigest) == "" {
		return fmt.Errorf("profileDigest is required")
	}
	if len(p.ProfileDigest) > 256 || strings.ContainsAny(p.ProfileDigest, " \t\r\n\x00") {
		return fmt.Errorf("profileDigest is not a valid digest")
	}
	if !verificationCommitPattern.MatchString(p.BaseSHA) || !verificationCommitPattern.MatchString(p.HeadSHA) || !verificationCommitPattern.MatchString(p.TreeSHA) {
		return fmt.Errorf("baseSha, headSha and treeSha must be full commit ids")
	}
	if p.CaseID != "" && !verification.ValidCaseID(p.CaseID) {
		return fmt.Errorf("caseId is not a stable case identifier")
	}
	if p.Phase != "" && p.Phase != "prepublish" && p.Phase != "acceptance" {
		return fmt.Errorf(`phase must be "prepublish" or "acceptance"`)
	}
	// An acceptance run names the case the criterion was approved for: the
	// case is checked against the profile the digest resolves to inside the
	// runner, and one that names no case cannot be bound to a criterion at all.
	if p.Phase == "acceptance" && strings.TrimSpace(p.CaseID) == "" {
		return fmt.Errorf("caseId is required for an acceptance run")
	}
	return nil
}

var verificationCommitPattern = regexp.MustCompile(`^[0-9a-f]{40}(?:[0-9a-f]{24})?$`)

func verificationEvidenceWire(ev verification.Evidence) acpwire.VerificationEvidence {
	return acpwire.VerificationEvidence{
		ItemID:           ev.ItemID,
		EffectID:         ev.EffectID,
		ApprovalRevision: ev.ApprovalRevision,
		Phase:            ev.Phase,
		Profile:          ev.Profile,
		ProfileDigest:    ev.ProfileDigest,
		BaseSHA:          ev.BaseSHA,
		HeadSHA:          ev.HeadSHA,
		TreeSHA:          ev.TreeSHA,
		CaseID:           ev.CaseID,
		Environment:      ev.Environment,
		Verdict:          ev.Verdict,
		ExitReason:       ev.ExitReason,
		DurationMillis:   ev.DurationMillis,
		Diagnostic:       ev.Diagnostic,
		Artifacts:        append([]string(nil), ev.Artifacts...),
		StartedAt:        ev.StartedAt,
		FinishedAt:       ev.FinishedAt,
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
