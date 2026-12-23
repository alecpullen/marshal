package acpwire

// Suggestion methods (ML-02). A new-only method group: no older peer serves
// them, so they have no marshalOr branch.
const (
	MethodSuggestionList    = "session/suggestion_list"
	MethodSuggestionEdit    = "session/suggestion_edit"
	MethodSuggestionApprove = "session/suggestion_approve"
	MethodSuggestionDismiss = "session/suggestion_dismiss"
	MethodSuggestionUndo    = "session/suggestion_undo"
)

// MethodSuggestionEvidence fetches one exact recorded citation or refuses it.
const MethodSuggestionEvidence = "session/suggestion_evidence"

// SuggestionCitation is one cited source turn, with whether the agent side
// could resolve it just now.
type SuggestionCitation struct {
	Generation string `json:"generation,omitempty"`
	Turn       string `json:"turn"`
	Accessible bool   `json:"accessible"`
}

// SuggestionSource is one suggestion's immutable provenance. Rationale is
// untrusted display text.
type SuggestionSource struct {
	ReflectionID     int64                `json:"reflectionId,omitempty"`
	SessionID        string               `json:"sessionId,omitempty"`
	Generation       string               `json:"generation,omitempty"`
	Rationale        string               `json:"rationale,omitempty"`
	Citations        []SuggestionCitation `json:"citations,omitempty"`
	EvidenceVerified bool                 `json:"evidenceVerified,omitempty"`
}

// SuggestionEntry is one suggestion on the wire. SourceAvailable is the agent
// side's recheck: false means every cited turn is gone, which disables approval
// while dismissal stays possible.
type SuggestionEntry struct {
	ID              int64              `json:"id"`
	Kind            string             `json:"kind"`
	State           string             `json:"state"`
	OriginalLesson  string             `json:"originalLesson"`
	Lesson          string             `json:"lesson"`
	Revision        int64              `json:"revision"`
	Sources         []SuggestionSource `json:"sources,omitempty"`
	MemoryID        int64              `json:"memoryId,omitempty"`
	MemoryStatus    string             `json:"memoryStatus,omitempty"`
	SourceAvailable bool               `json:"sourceAvailable"`
	CreatedAt       int64              `json:"createdAt,omitempty"`
	UpdatedAt       int64              `json:"updatedAt,omitempty"`
	ResolvedAt      int64              `json:"resolvedAt,omitempty"`
}

// SuggestionsResult is session/suggestion_list's result: pending suggestions
// separate from resolved history, each newest first.
type SuggestionsResult struct {
	Pending  []SuggestionEntry `json:"pending"`
	Resolved []SuggestionEntry `json:"resolved"`
}

// SuggestionResult is every suggestion mutation's result: the committed entry.
type SuggestionResult struct {
	Entry SuggestionEntry `json:"entry"`
}

// SuggestionEditParams is session/suggestion_edit's params.
type SuggestionEditParams struct {
	SessionID string `json:"sessionId"`
	ID        int64  `json:"id"`
	Revision  int64  `json:"revision"`
	Lesson    string `json:"lesson"`
	Kind      string `json:"kind"`
}

// SuggestionDecisionParams is session/suggestion_approve and
// session/suggestion_dismiss's params.
type SuggestionDecisionParams struct {
	SessionID string `json:"sessionId"`
	ID        int64  `json:"id"`
	Revision  int64  `json:"revision"`
}

// SuggestionUndoParams is session/suggestion_undo's params.
type SuggestionUndoParams struct {
	SessionID string `json:"sessionId"`
	ID        int64  `json:"id"`
}

// SuggestionEvidenceParams selects a citation by its position in the stored row.
// A missing row, index out of range, or pending row does not resolve.
type SuggestionEvidenceParams struct {
	SessionID     string `json:"sessionId"`
	ID            int64  `json:"id"`
	SourceIndex   *int   `json:"sourceIndex"`
	CitationIndex *int   `json:"citationIndex"`
}

// SuggestionEvidence carries only the verified turn, without surrounding text.
// An unavailable source returns Available=false and no text or metadata.
type SuggestionEvidence struct {
	Available bool   `json:"available"`
	Role      string `json:"role,omitempty"`
	Text      string `json:"text,omitempty"`
}
