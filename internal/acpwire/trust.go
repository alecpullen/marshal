package acpwire

// The project trust seam's read and owner-action methods. They extend the
// existing trust/ prompt pair: trust/prompt and trust/decide answer a terminal
// session's question, and these two report and settle a registered project's
// permanent trust from an owner client.
const (
	// MethodTrustStatus reports a session's project trust.
	MethodTrustStatus = "trust/status"
	// MethodTrustAccept records or declines a permanent trust for a session's
	// project, bound to the revision the operator reviewed.
	MethodTrustAccept = "trust/accept"
	// MethodProjectTrust reports a project child's own project trust, on the
	// connection its owner started it with. It names no path at all: the
	// answer is the child's own root.
	MethodProjectTrust = "project/trust"
	// MethodProjectTrustAccept settles that project's trust from its owner.
	MethodProjectTrustAccept = "project/trust_accept"
)

// ProjectTrustAcceptParams is project/trust_accept's params. It carries the
// revision the operator reviewed and the decision, and no path: the project is
// the child's own root.
type ProjectTrustAcceptParams struct {
	Fingerprint    string          `json:"fingerprint"`
	Decision       TrustDecision   `json:"decision"`
	HookSelections []HookSelection `json:"hookSelections,omitempty"`
}

// TrustDecision answers the folder-trust prompt (C10, plan 7c).
type TrustDecision string

const (
	TrustPermanent TrustDecision = "trust_permanent"
	TrustSession   TrustDecision = "trust_session"
	TrustDecline   TrustDecision = "dont_trust"
)

// TrustFile is one file a trust decision covers: the project config, or one
// repo workspace template.
type TrustFile struct {
	// Path is the file as the operator sees it, relative to the project root
	// when it lies under it.
	Path string `json:"path"`
	// Kind is "config" or "workspace".
	Kind string `json:"kind"`
	// SHA256 is the file's digest.
	SHA256 string `json:"sha256,omitempty"`
}

// TrustStatus is trust/status's result: the engine's effective trust decision
// for the session's project, the revision an operator would be reviewing, and
// the files that revision covers.
//
// Trusted is the effective answer, which is what the runtime acts on: a stored
// record exists and the project's content still hashes to the revision it
// recorded. Fingerprint is that current revision; a caller recording a
// decision passes it back on trust/accept, so the record binds exactly the
// content the operator was shown.
type TrustStatus struct {
	// Root is the canonical project root the trust store keys on.
	Root string `json:"root"`
	// DataDir is the data directory the store was read from: the configured
	// one, not an assumed default.
	DataDir string `json:"dataDir,omitempty"`
	// HasConfig reports whether trust gates anything here.
	HasConfig bool `json:"hasConfig"`
	// Trusted is the effective decision.
	Trusted bool `json:"trusted"`
	// NeedsPrompt reports that the project has config but trust is absent or
	// the content changed since it was recorded.
	NeedsPrompt bool `json:"needsPrompt,omitempty"`
	// Fingerprint is the revision a review is of, empty with no config.
	Fingerprint string `json:"fingerprint,omitempty"`
	// Reviewed is the revision the stored record granted, empty with none.
	Reviewed string `json:"reviewed,omitempty"`
	// Files are the files Fingerprint covers.
	Files []TrustFile `json:"files,omitempty"`
	// Hooks are the project's executable hooks awaiting review, populated by
	// the trust prompt and project-child trust paths even before folder trust
	// so one screen answers both.
	Hooks []HookInfo `json:"hooks,omitempty"`
}

// TrustAcceptParams is trust/accept's params. It names the session's own
// project and the revision the operator reviewed; it carries no path, so a
// caller can settle trust for the project it is attached to and for no other.
type TrustAcceptParams struct {
	SessionID string `json:"sessionId"`
	// Fingerprint is the revision the operator was shown, as trust/status
	// reported it.
	Fingerprint string `json:"fingerprint"`
	// Decision is permanent trust or a decline. A session trust stays with
	// the terminal session that made it and is not accepted here.
	Decision       TrustDecision   `json:"decision"`
	HookSelections []HookSelection `json:"hookSelections,omitempty"`
}

// TrustAcceptResult is trust/accept's result: the project's trust after the
// decision, and whether it was refused because the reviewed revision no longer
// matched. A changed revision records nothing, and Status is the new review to
// show.
type TrustAcceptResult struct {
	Status  TrustStatus `json:"status"`
	Changed bool        `json:"changed,omitempty"`
}
