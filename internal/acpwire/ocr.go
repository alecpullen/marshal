package acpwire

// The driver-only OCR methods (factory OCR design D2). Both are served on the
// supervising bridge's connection only: a viewer is refused them, and neither
// is on contract.ContainerViewerMethods.
const (
	// MethodHostOCRProfiles lists the user-global OCR profiles as safe
	// descriptors (alias, digest, destination origin, model, version and
	// availability). Inspecting a profile never contacts a provider.
	MethodHostOCRProfiles = "host/ocr_profiles"
	// MethodSessionOCRReview runs one OCR range review for a live reviewer
	// session, bound to the session's trusted project and checkout.
	MethodSessionOCRReview = "session/ocr_review"
)

// OCRWorkerBinding is the trusted control metadata a bridge attaches to a
// factory reviewer session's spawn (session/new's "ocrWorker" field): the
// canonical trusted project root the OCR grant binds to, and the worker
// identity the session serves. It is never taken from the review request, so
// a session spawned without it (or a viewer) cannot invoke the runner by
// guessing a session id.
type OCRWorkerBinding struct {
	Project string `json:"project"`
	Worker  string `json:"worker"`
}

// OCRProfileDescriptor is one safe description of a configured OCR profile:
// its alias, frozen nonsecret digest, destination origin (scheme://host, never
// a credential or path), model, OCR version and whether its local
// prerequisites hold on this host right now.
type OCRProfileDescriptor struct {
	Alias     string `json:"alias"`
	Digest    string `json:"digest"`
	Origin    string `json:"origin,omitempty"`
	Model     string `json:"model,omitempty"`
	Version   string `json:"version,omitempty"`
	Available bool   `json:"available"`
}

// OCRProfilesResult is host/ocr_profiles' result.
type OCRProfilesResult struct {
	Profiles []OCRProfileDescriptor `json:"profiles"`
}

// OCRReviewParams is session/ocr_review's params. It carries no path: the
// checkout is resolved from the live session, and extra fields are rejected.
type OCRReviewParams struct {
	SessionID  string `json:"sessionId"`
	EffectID   string `json:"effectId"`
	Profile    string `json:"profile"`
	Digest     string `json:"digest"`
	Base       string `json:"base"`
	Head       string `json:"head"`
	Background string `json:"background,omitempty"`
	// ItemID and ApprovalRevision scope the private OCR session history
	// (factory OCR D6). They are trusted control metadata the bridge sends
	// beside the review effect, never read from a session artifact, and they
	// are optional so an older bridge's request keeps its fields.
	ItemID           string `json:"itemId,omitempty"`
	ApprovalRevision uint64 `json:"approvalRevision,omitempty"`
}

// OCRReviewCoverage mirrors the bounded coverage of one OCR run (D3): counts,
// bounded path/item samples, and excluded paths kept separate.
type OCRReviewCoverage struct {
	Selected       int             `json:"selected"`
	Completed      int             `json:"completed,omitempty"`
	Reused         int             `json:"reused,omitempty"`
	Failed         int             `json:"failed,omitempty"`
	Waived         int             `json:"waived,omitempty"`
	Excluded       int             `json:"excluded,omitempty"`
	CompletedPaths []string        `json:"completedPaths,omitempty"`
	FailedItems    []OCRFailedItem `json:"failedItems,omitempty"`
	ExcludedPaths  []string        `json:"excludedPaths,omitempty"`
}

// OCRFailedItem is one bounded sample of a failed coverage item.
type OCRFailedItem struct {
	Path           string `json:"path,omitempty"`
	Classification string `json:"classification,omitempty"`
	Reason         string `json:"reason,omitempty"`
}

// OCRReviewUsage is the actual token usage the run reported.
type OCRReviewUsage struct {
	InputTokens      int64 `json:"inputTokens,omitempty"`
	OutputTokens     int64 `json:"outputTokens,omitempty"`
	TotalTokens      int64 `json:"totalTokens,omitempty"`
	CacheReadTokens  int64 `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens int64 `json:"cacheWriteTokens,omitempty"`
	BudgetExceeded   bool  `json:"budgetExceeded,omitempty"`
}

// OCRReviewFinding mirrors one bounded, sanitized OCR finding (D3): a
// run-local id, the original severity (unknown kept explicit), category, a
// relative path, an optional line range and its explanation.
type OCRReviewFinding struct {
	ID          string `json:"id,omitempty"`
	Severity    string `json:"severity"`
	Category    string `json:"category,omitempty"`
	Path        string `json:"path,omitempty"`
	StartLine   int    `json:"startLine,omitempty"`
	EndLine     int    `json:"endLine,omitempty"`
	Explanation string `json:"explanation,omitempty"`
}

// OCRReviewResult mirrors the D3 result shape of one OCR range review.
type OCRReviewResult struct {
	State         string             `json:"state"`
	ReasonCode    string             `json:"reasonCode,omitempty"`
	RunID         string             `json:"runId,omitempty"`
	EngineVersion string             `json:"engineVersion,omitempty"`
	Provider      string             `json:"provider,omitempty"`
	Model         string             `json:"model,omitempty"`
	OCRSessionID  string             `json:"ocrSessionId,omitempty"`
	Coverage      OCRReviewCoverage  `json:"coverage"`
	ElapsedMS     int64              `json:"elapsedMs,omitempty"`
	Usage         OCRReviewUsage     `json:"usage"`
	Findings      []OCRReviewFinding `json:"findings,omitempty"`
	Truncated     bool               `json:"truncated,omitempty"`
	// Comparison is the bounded comparison of this run's session with the
	// previous compatible retained session (factory OCR D6), appended last and
	// omitted when none was attempted, so an older worker's result replays
	// unchanged.
	Comparison *OCRReviewComparison `json:"comparison,omitempty"`
}

// OCRReviewComparisonFinding is one bounded comparison finding: a relative
// path, its category and severity (unknown kept explicit), an optional line
// range and its bounded explanation.
type OCRReviewComparisonFinding struct {
	Path        string `json:"path,omitempty"`
	Category    string `json:"category,omitempty"`
	Severity    string `json:"severity,omitempty"`
	StartLine   int    `json:"startLine,omitempty"`
	EndLine     int    `json:"endLine,omitempty"`
	Explanation string `json:"explanation,omitempty"`
}

// OCRReviewComparison is the bounded comparison of two compatible OCR
// sessions (factory OCR D6). Both session ids identify the runs compared, and
// the four categories are advisory: resolved is present only when the after
// run's actual reviewed coverage proves the findings were re-checked.
type OCRReviewComparison struct {
	State           string                       `json:"state"`
	ReasonCode      string                       `json:"reasonCode,omitempty"`
	BeforeSessionID string                       `json:"beforeSessionId,omitempty"`
	AfterSessionID  string                       `json:"afterSessionId,omitempty"`
	New             []OCRReviewComparisonFinding `json:"new,omitempty"`
	Persisting      []OCRReviewComparisonFinding `json:"persisting,omitempty"`
	Resolved        []OCRReviewComparisonFinding `json:"resolved,omitempty"`
	NotReviewed     []OCRReviewComparisonFinding `json:"notReviewed,omitempty"`
}
