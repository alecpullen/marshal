package acpwire

// The /learn and skill-type wire methods. Each is registered on the agent
// side over a session's service.
const (
	MethodLearn             = "session/learn"
	MethodLearnManual       = "session/learn_manual"
	MethodLearnDrafts       = "session/learn_drafts"
	MethodLearnDraftEdit    = "session/learn_draft_edit"
	MethodLearnDraftApply   = "session/learn_draft_apply"
	MethodLearnDraftDismiss = "session/learn_draft_dismiss"
	MethodLearnDraftRevert  = "session/learn_draft_revert"
	MethodSkillsSetType     = "session/skills_set_type"
	MethodSkillsUndoType    = "session/skills_undo_type"
)

// LearnParams starts one explicit /learn run on a session. Topic is the
// optional invocation topic and TypeHint the optional type preference; neither
// constrains the model.
type LearnParams struct {
	SessionID string `json:"sessionId"`
	Topic     string `json:"topic,omitempty"`
	TypeHint  string `json:"typeHint,omitempty"`
}

// LearnResult is what one /learn run answers: the drafts it persisted, the
// manual path, the repository inspection counts and the retrieval step that
// failed, when one did.
type LearnResult struct {
	Drafts          []SkillDraft `json:"drafts,omitempty"`
	Manual          bool         `json:"manual,omitempty"`
	Searches        int          `json:"searches,omitempty"`
	Files           int          `json:"files,omitempty"`
	Bytes           int          `json:"bytes,omitempty"`
	RetrievalFailed string       `json:"retrievalFailed,omitempty"`
}

// LearnManualParams names the manual path's input: a template for a new
// skill, or a refinable project skill to edit. The manual path makes no
// model call.
type LearnManualParams struct {
	SessionID string `json:"sessionId"`
	Template  string `json:"template,omitempty"`
	Target    string `json:"target,omitempty"`
}

// SkillDraftCitation names one piece of evidence: a session turn by its
// reference, or a captured file excerpt by path and 1-based line range.
// Available is false when a cited turn's source cannot be read; Stale is true
// when the cited file's bytes changed since capture.
type SkillDraftCitation struct {
	Ref       string `json:"ref,omitempty"`
	Path      string `json:"path,omitempty"`
	StartLine int    `json:"startLine,omitempty"`
	EndLine   int    `json:"endLine,omitempty"`
	Text      string `json:"text,omitempty"`
	Available bool   `json:"available,omitempty"`
	Stale     bool   `json:"stale,omitempty"`
}

// SkillDraft is one draft as a client shows and acts on it. Status is
// pending, applied, dismissed or reverted. Original is the proposal as
// generated (provenance); Content is the current final content or diff.
type SkillDraft struct {
	ID                int64                `json:"id"`
	Revision          int64                `json:"revision"`
	Status            string               `json:"status"`
	Kind              string               `json:"kind"`
	Type              string               `json:"type,omitempty"`
	TypeLabel         string               `json:"typeLabel,omitempty"`
	Purpose           string               `json:"purpose,omitempty"`
	Rationale         string               `json:"rationale,omitempty"`
	Turns             []SkillDraftCitation `json:"turns,omitempty"`
	Files             []SkillDraftCitation `json:"files,omitempty"`
	Original          string               `json:"original,omitempty"`
	Content           string               `json:"content,omitempty"`
	TargetScope       string               `json:"targetScope,omitempty"`
	TargetSource      string               `json:"targetSource,omitempty"`
	TargetPath        string               `json:"targetPath,omitempty"`
	Shadowing         string               `json:"shadowing,omitempty"`
	Stale             bool                 `json:"stale,omitempty"`
	StaleReason       string               `json:"staleReason,omitempty"`
	SourceUnavailable bool                 `json:"sourceUnavailable,omitempty"`
	Error             string               `json:"error,omitempty"`
	CanRevert         bool                 `json:"canRevert,omitempty"`
}

// SkillDraftList is session/learn_drafts' result: the session's drafts,
// pending and resolved, oldest first.
type SkillDraftList struct {
	Drafts []SkillDraft `json:"drafts"`
}

// SkillDraftEditParams replaces a pending draft's content or type when its
// revision still matches; the original proposal, rationale and citations are
// immutable.
type SkillDraftEditParams struct {
	SessionID string `json:"sessionId"`
	ID        int64  `json:"id"`
	Revision  int64  `json:"revision"`
	Content   string `json:"content,omitempty"`
	Type      string `json:"type,omitempty"`
}

// SkillDraftApplyParams carries the content and destination the client
// displayed, so a session refuses a review of something else. AckStale
// acknowledges changed cited evidence.
type SkillDraftApplyParams struct {
	SessionID  string `json:"sessionId"`
	ID         int64  `json:"id"`
	Revision   int64  `json:"revision"`
	Content    string `json:"content"`
	TargetPath string `json:"targetPath,omitempty"`
	AckStale   bool   `json:"ackStale,omitempty"`
}

// SkillDraftResolveParams names one draft to dismiss or revert.
type SkillDraftResolveParams struct {
	SessionID string `json:"sessionId"`
	ID        int64  `json:"id"`
}

// SkillTypeParams sets, changes or undoes the optional type of a
// Marshal-managed copy of a skill. Scope is the copy's store (project or
// global) and Source names the copy inside it. Type is a recognized stored
// value, or "" to remove the type.
type SkillTypeParams struct {
	SessionID string `json:"sessionId"`
	Scope     string `json:"scope"`
	Source    string `json:"source"`
	Type      string `json:"type"`
}

// SkillTypeResult is the copy's type after a set or undo, with its display
// label and whether an undo is available now.
type SkillTypeResult struct {
	Scope     string `json:"scope"`
	Source    string `json:"source"`
	Type      string `json:"type"`
	TypeLabel string `json:"typeLabel"`
	CanUndo   bool   `json:"canUndo,omitempty"`
}
