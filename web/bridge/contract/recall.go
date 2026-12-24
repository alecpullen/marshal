package contract

// The recall wire types (ML-05): the JSON the agent's session/recall,
// session/recall_context and session/recall_quote calls exchange, and the
// bodies the bridge's recall routes carry. The bridge relays the agent's own
// encoding, so every key here matches internal/acpwire/recall.go field for
// field and omission for omission.
//
// Recall is plain text throughout: the phrase is one literal adjacent phrase,
// the snippet is bounded, and the quote is composed by the agent so every
// client applies the same cap and citations.

// RecallRef names one eligible turn canonically. Live turns set MessageID and
// Live; archived turns set GenerationID and GenerationSeq. CreatedAt is
// RFC3339.
type RecallRef struct {
	SessionID     string `json:"sessionId"`
	GenerationID  string `json:"generationId,omitempty"`
	GenerationSeq int    `json:"generationSeq,omitempty"`
	TurnSeq       int    `json:"turnSeq"`
	MessageID     int64  `json:"messageId,omitempty"`
	Role          string `json:"role"`
	CreatedAt     string `json:"createdAt"`
	Live          bool   `json:"live,omitempty"`
	// Title is the session's title when the answer was made, "" when it has
	// none. It is for display: a ref sent back is matched without it.
	Title string `json:"title,omitempty"`
	// Scope names the receiving host and canonical project of a project Recall
	// HTTP answer (ML-08). It is not a permission grant: the serving child
	// still checks membership, and the old session endpoints ignore it.
	Scope string `json:"scope,omitempty"`
}

// RecallSnippet is the bounded snippet around a match: OmittedBefore and
// OmittedAfter mark ellipsis the server inserted rather than text it sent.
type RecallSnippet struct {
	Before        string `json:"before,omitempty"`
	Match         string `json:"match"`
	After         string `json:"after,omitempty"`
	OmittedBefore bool   `json:"omittedBefore,omitempty"`
	OmittedAfter  bool   `json:"omittedAfter,omitempty"`
}

// RecallHit is one result: its canonical ref, its snippet and its score.
type RecallHit struct {
	Ref     RecallRef     `json:"ref"`
	Snippet RecallSnippet `json:"snippet"`
	Score   int           `json:"score"`
}

// RecallResponse is the GET /api/sessions/{id}/recall answer.
type RecallResponse struct {
	Hits        []RecallHit `json:"hits,omitempty"`
	NextCursor  string      `json:"nextCursor,omitempty"`
	Unavailable []string    `json:"unavailable,omitempty"`
	Total       int         `json:"total"`
}

// RecallContextRequest is the POST /api/sessions/{id}/recall/context body.
type RecallContextRequest struct {
	Ref      RecallRef `json:"ref"`
	LoadMore string    `json:"loadMore,omitempty"`
}

// RecallTurn is one inspected eligible turn, Matched for the result's own turn.
type RecallTurn struct {
	Ref     RecallRef `json:"ref"`
	Content string    `json:"content"`
	Matched bool      `json:"matched,omitempty"`
}

// RecallContextResponse is the POST /api/sessions/{id}/recall/context answer.
type RecallContextResponse struct {
	Ref        RecallRef    `json:"ref"`
	Turns      []RecallTurn `json:"turns,omitempty"`
	MoreBefore bool         `json:"moreBefore,omitempty"`
	MoreAfter  bool         `json:"moreAfter,omitempty"`
}

// RecallQuoteRequest is the POST /api/sessions/{id}/recall/quote body.
type RecallQuoteRequest struct {
	Refs          []RecallRef `json:"refs"`
	ExistingDraft string      `json:"existingDraft"`
}

// RecallQuoteResponse is the POST /api/sessions/{id}/recall/quote answer.
type RecallQuoteResponse struct {
	Text      string `json:"text"`
	Truncated bool   `json:"truncated,omitempty"`
	Omitted   int    `json:"omitted,omitempty"`
}
