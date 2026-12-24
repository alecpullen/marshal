package acpwire

// The recall methods (ML-05).
const (
	MethodRecall        = "session/recall"
	MethodRecallContext = "session/recall_context"
	MethodRecallQuote   = "session/recall_quote"
)

// RecallRef names one eligible turn canonically. Live turns set MessageID and
// Live; archived turns set GenerationID and GenerationSeq. CreatedAt is RFC3339.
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

// RecallParams is session/recall's params. An empty or whitespace-only Query
// is refused by the server; Cursor is a previous result's NextCursor.
type RecallParams struct {
	SessionID string `json:"sessionId"`
	Query     string `json:"query"`
	Cursor    string `json:"cursor,omitempty"`
}

// RecallResult is session/recall's result. Unavailable names each corpus the
// server could not read ("live", "archived"); NextCursor is empty when no
// further page exists.
type RecallResult struct {
	Hits        []RecallHit `json:"hits,omitempty"`
	NextCursor  string      `json:"nextCursor,omitempty"`
	Unavailable []string    `json:"unavailable,omitempty"`
	Total       int         `json:"total"`
}

// RecallContextParams is session/recall_context's params. With LoadMore set
// ("before" or "after") the call returns the next five eligible turns on that
// side of the already-shown range instead of re-centring on Ref.
type RecallContextParams struct {
	SessionID string    `json:"sessionId"`
	Ref       RecallRef `json:"ref"`
	LoadMore  string    `json:"loadMore,omitempty"`
}

// RecallTurn is one inspected eligible turn, Matched for the result's own turn.
type RecallTurn struct {
	Ref     RecallRef `json:"ref"`
	Content string    `json:"content"`
	Matched bool      `json:"matched,omitempty"`
}

// RecallContext is session/recall_context's result: the matching turn and its
// neighbours within the same session and generation.
type RecallContext struct {
	Ref        RecallRef    `json:"ref"`
	Turns      []RecallTurn `json:"turns,omitempty"`
	MoreBefore bool         `json:"moreBefore,omitempty"`
	MoreAfter  bool         `json:"moreAfter,omitempty"`
}

// These driver-only reads work on the receiving child's project or are refused.
const (
	MethodProjectRecall        = "project/recall"
	MethodProjectRecallContext = "project/recall_context"
)

// CodeRecallSourceUnavailable means an exact turn reference no longer resolves
// in the receiving project's history: it is missing, deleted or belongs to
// another project.
const CodeRecallSourceUnavailable ErrorCode = "recall_source_unavailable"

// ProjectRecallParams selects a literal phrase and an optional scoped page.
// Empty phrases and mismatched cursors are refused.
type ProjectRecallParams struct {
	Query  string `json:"query"`
	Cursor string `json:"cursor,omitempty"`
}

// ProjectRecallContextParams binds a page edge to the original result. An
// omitted edge opens the center; an invalid or inaccessible ref is refused.
type ProjectRecallContextParams struct {
	Ref      RecallRef  `json:"ref"`
	Edge     *RecallRef `json:"edge,omitempty"`
	LoadMore string     `json:"loadMore,omitempty"`
}

// RecallQuoteParams is session/recall_quote's params: selected turns in the
// user's selection order, and the client's current unsent draft.
type RecallQuoteParams struct {
	SessionID     string      `json:"sessionId"`
	Refs          []RecallRef `json:"refs"`
	ExistingDraft string      `json:"existingDraft"`
}

// RecallQuoteResult is session/recall_quote's result: the whole new draft text
// (existing draft plus the appended quote), whether the cap cut the quote, and
// how many selected turns were left out after the cut.
type RecallQuoteResult struct {
	Text      string `json:"text"`
	Truncated bool   `json:"truncated,omitempty"`
	Omitted   int    `json:"omitted,omitempty"`
}
