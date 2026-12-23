package contract

// SuggestionCitation is one cited source turn, with whether it was accessible
// at the read.
type SuggestionCitation struct {
	Generation string `json:"generation,omitempty"`
	Turn       string `json:"turn"`
	Accessible bool   `json:"accessible"`
}

// SuggestionSource is one suggestion's provenance. Rationale is untrusted
// display text.
type SuggestionSource struct {
	ReflectionID     int64                `json:"reflectionId,omitempty"`
	SessionID        string               `json:"sessionId,omitempty"`
	Generation       string               `json:"generation,omitempty"`
	Rationale        string               `json:"rationale,omitempty"`
	Citations        []SuggestionCitation `json:"citations,omitempty"`
	EvidenceVerified bool                 `json:"evidenceVerified,omitempty"`
}

// SuggestionEntry is one project suggestion: GET /api/library/suggestions's
// entry. Times are RFC 3339 strings, as MemoryEntry's are.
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
	CreatedAt       string             `json:"createdAt"`
	UpdatedAt       string             `json:"updatedAt"`
	ResolvedAt      string             `json:"resolvedAt,omitempty"`
}

// SuggestionsResult is GET /api/library/suggestions's answer.
type SuggestionsResult struct {
	Pending  []SuggestionEntry `json:"pending"`
	Resolved []SuggestionEntry `json:"resolved"`
}

// SuggestionResult is every suggestion write's answer.
type SuggestionResult struct {
	Entry SuggestionEntry `json:"entry"`
}

// SuggestionEdit is PATCH /api/library/suggestions/{id}'s body.
type SuggestionEdit struct {
	Revision int64  `json:"revision"`
	Lesson   string `json:"lesson"`
	Kind     string `json:"kind"`
}

// SuggestionDecision is the body the approve and dismiss writes take. The
// undo write takes no body.
type SuggestionDecision struct {
	Revision int64 `json:"revision"`
}

// SuggestionEvidence is GET /api/library/suggestions/{id}/evidence's answer.
// It carries only the verified turn, without surrounding text.
type SuggestionEvidence struct {
	Available bool   `json:"available"`
	Role      string `json:"role,omitempty"`
	Text      string `json:"text,omitempty"`
}
