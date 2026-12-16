package acpwire

// The two driver-only verification operations (design D1, D2).
//
// host/verification_profiles serves the safe descriptors of the user-global
// check catalog on the supervising (non-viewer) connection: a profile's argv,
// allowed projects, capability, limits and settings digest, and what the host
// can actually enforce. A viewer is refused it, and it is deliberately absent
// from contract.ContainerViewerMethods.
//
// session/verification_run runs one approved profile against the exact
// committed candidate of a bound session in an isolated disposable checkout.
// The request carries item/effect identity, approval revision, the profile
// digest, the exact base/head/tree and an optional case id; it carries no
// executable, path, argv, environment or checkout override. The runner resolves
// the profile from the host's own catalog by digest and derives the project and
// checkout from the owned session, so a caller can neither supply a command nor
// point the run at another checkout.
const (
	MethodHostVerificationProfiles = "host/verification_profiles"
	MethodSessionVerificationRun   = "session/verification_run"
)

// VerificationProfilesParams is host/verification_profiles' params. Root is the
// canonical project root the caller asks about; the host canonicalises it and
// lists only profiles whose catalog entry explicitly allows that project. An
// empty root lists every profile the catalog defines, with each descriptor's
// allowed projects, for a caller that needs the catalog itself.
type VerificationProfilesParams struct {
	Root string `json:"root,omitempty"`
}

// VerificationProfileDescriptor is one resolved profile as the catalog
// describes it. It is the same descriptor an approval freezes: the settings
// digest covers the argv, allowed projects, capability, timeout and executable
// digest, and a catalog change produces a different Digest that an older
// approval refuses as changed.
type VerificationProfileDescriptor struct {
	Name                string   `json:"name"`
	Argv                []string `json:"argv"`
	Projects            []string `json:"projects,omitempty"`
	WorkspaceCapability string   `json:"workspaceCapability"`
	TimeoutSeconds      int      `json:"timeoutSeconds"`
	Executable          string   `json:"executable,omitempty"`
	ExecutableDigest    string   `json:"executableDigest,omitempty"`
	Image               string   `json:"image,omitempty"`
	Digest              string   `json:"digest"`
	Available           bool     `json:"available"`
	Reason              string   `json:"reason,omitempty"`
	Cases               []string `json:"cases,omitempty"`
}

// VerificationCapability reports what the host can actually enforce for a
// verification run. Available is false when its workspace type cannot meet the
// isolation requirements; the bridge then reports a person's decision rather
// than running a check without the boundary.
type VerificationCapability struct {
	Name      string `json:"name"`
	Available bool   `json:"available"`
	Backend   string `json:"backend,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// VerificationProfilesResult is host/verification_profiles' result. CatalogDigest
// is the settings digest over every descriptor in the user catalog, included in
// the factory settings version so an approval whose catalog moved after review
// is refused as changed rather than freezing a different descriptor silently.
type VerificationProfilesResult struct {
	Capability    VerificationCapability          `json:"capability"`
	Profiles      []VerificationProfileDescriptor `json:"profiles"`
	CatalogDigest string                          `json:"catalogDigest,omitempty"`
}

// VerificationRunParams is session/verification_run's params. Every
// machine-owned identity is the bridge's: the request names a bound session, the
// approved item and effect, the approval revision, the frozen profile digest,
// the exact committed candidate base/head/tree and an optional case id for an
// acceptance criterion (Plan 4). It names no command, path, environment or
// checkout.
type VerificationRunParams struct {
	SessionID        string `json:"sessionId"`
	ItemID           string `json:"itemId"`
	EffectID         string `json:"effectId"`
	ApprovalRevision uint64 `json:"approvalRevision,omitempty"`
	ProfileDigest    string `json:"profileDigest"`
	BaseSHA          string `json:"baseSha"`
	HeadSHA          string `json:"headSha"`
	TreeSHA          string `json:"treeSha"`
	CaseID           string `json:"caseId,omitempty"`
	Phase            string `json:"phase,omitempty"`
}

// VerificationEvidence is the bounded typed evidence one run returns (design
// D1): item and effect identity, approval revision, phase, the exact input
// base/head/tree, profile digest, environment identity, duration, verdict, exit
// reason and a short sanitized diagnostic. It never carries credentials,
// unrestricted subprocess output or path escapes.
type VerificationEvidence struct {
	ItemID           string   `json:"itemId,omitempty"`
	EffectID         string   `json:"effectId,omitempty"`
	ApprovalRevision uint64   `json:"approvalRevision,omitempty"`
	Phase            string   `json:"phase,omitempty"`
	Profile          string   `json:"profile,omitempty"`
	ProfileDigest    string   `json:"profileDigest,omitempty"`
	BaseSHA          string   `json:"baseSha,omitempty"`
	HeadSHA          string   `json:"headSha,omitempty"`
	TreeSHA          string   `json:"treeSha,omitempty"`
	CaseID           string   `json:"caseId,omitempty"`
	Environment      string   `json:"environment,omitempty"`
	Verdict          string   `json:"verdict,omitempty"`
	ExitReason       string   `json:"exitReason,omitempty"`
	DurationMillis   int64    `json:"durationMillis,omitempty"`
	Diagnostic       string   `json:"diagnostic,omitempty"`
	Artifacts        []string `json:"artifacts,omitempty"`
	StartedAt        string   `json:"startedAt,omitempty"`
	FinishedAt       string   `json:"finishedAt,omitempty"`
}

// VerificationRunResult is session/verification_run's result.
type VerificationRunResult struct {
	Evidence VerificationEvidence `json:"evidence"`
}

// The verification capability name the shipped runner implements.
const VerificationCapabilityIsolatedCheckout = "isolated-checkout"
