package contract

import "time"

// The working drafts' wire types (F6 decision 10): the bridge's durable copy
// of an incomplete manual factory handoff, under
// `/api/factory/working-drafts`.
//
// The declarations are the bridge's own (web/bridge/working_draft_types.go),
// moved here so both clients are generated from one source; the bridge aliases
// each name to the type below. The four request envelopes are declared here
// because the bridge's own are unexported — the generators skip an unexported
// type — and their JSON is the handlers' own, transcribed unchanged.
//
// Content is the raw editor input, never the effective factory configuration.
// A blank override means "follow project settings when converted", and an
// absent checks mode means the same. Empty and temporarily invalid values are
// accepted while editing; conversion is what resolves and validates them.

// WorkingDraftContent is one draft's editor state.
type WorkingDraftContent struct {
	Title                string `json:"title"`
	Plan                 string `json:"plan"`
	Spec                 string `json:"spec"`
	RepoID               string `json:"repoId"`
	TargetBranchOverride string `json:"targetBranchOverride"`
	WorkspaceOverride    string `json:"workspaceOverride"`
	ImplementerOverride  string `json:"implementerOverride"`
	// ImplementerPoolOverride names the host provider pool an implementer
	// turn draws its route from (factory provider pools design). Empty means no
	// pool: the draft states a model or follows the project's defaults. A
	// draft selects either a pool or a pinned implementer route, never both,
	// so a pool override drops the model override.
	ImplementerPoolOverride string `json:"implementerPoolOverride,omitempty"`
	ReviewerOverride        string `json:"reviewerOverride"`
	// ImplementerThinkingOverride and ReviewerThinkingOverride name the
	// effort each pipeline role starts a turn at. Empty means "the model's
	// own default"; neither needs a preset or an override entry to exist.
	ImplementerThinkingOverride string `json:"implementerThinkingOverride,omitempty"`
	ReviewerThinkingOverride    string `json:"reviewerThinkingOverride,omitempty"`
	ReviewerInstructions        string `json:"reviewerInstructions"`
	MaxRoundsOverride           string `json:"maxRoundsOverride"`
	CIPollOverride              string `json:"ciPollOverride"`
	CIWaitOverride              string `json:"ciWaitOverride"`
	ChecksMode                  string `json:"checksMode"`
	ExpectedChecksText          string `json:"expectedChecksText"`
	Native                      bool   `json:"native"`
	NativeChosen                bool   `json:"nativeChosen"`
	ImplementerAuto             bool   `json:"implementerAuto"`
	NoRequiredCIAcknowledged    bool   `json:"noRequiredCiAcknowledged"`
	// BacklogEntryID names the backlog entry this draft was started from, so
	// the conversion can put the entry's id on the item it creates and the
	// entry can follow its work (backlog_reconcile.go). A draft saved by a
	// client that does not know the backlog has none, and converts as it
	// always did.
	BacklogEntryID string `json:"backlogEntryId,omitempty"`
	// Priority is the entry's own tier, carried onto the draft a start creates
	// so the hand-off's picker defaults to it (queue page D4). Normal stores
	// as empty, so a draft authored at normal keeps the bytes it always had.
	Priority string `json:"priority,omitempty"`
	// AcceptanceCriteria are the draft's structured acceptance criteria (design
	// D4), kept while the handoff is edited so conversion stores them. It is
	// optional, so a draft saved before criteria existed keeps its bytes.
	AcceptanceCriteria []FactoryAcceptanceCriterion `json:"acceptanceCriteria,omitempty"`
}

// WorkingDraft is one durable draft. ProjectRoot is the store's identity for
// the draft's project and is never derived from content; the browser cannot
// move a draft between projects.
type WorkingDraft struct {
	ID            string              `json:"id"`
	ProjectRoot   string              `json:"projectRoot"`
	Version       uint64              `json:"version"`
	State         string              `json:"state"`
	Content       WorkingDraftContent `json:"content"`
	UpdatedAt     time.Time           `json:"updatedAt"`
	FactoryItemID string              `json:"factoryItemId,omitempty"`
	Error         string              `json:"error,omitempty"`
}

// WorkingDraftCreateRequest is the POST /api/factory/working-drafts body.
type WorkingDraftCreateRequest struct {
	ProjectRoot string              `json:"projectRoot"`
	RequestID   string              `json:"requestId"`
	Content     WorkingDraftContent `json:"content"`
}

// WorkingDraftSaveRequest is the PUT /api/factory/working-drafts/{id} body:
// the version the editor last read, so a save made against a draft that has
// moved is refused rather than overwriting it.
type WorkingDraftSaveRequest struct {
	RequestID       string              `json:"requestId"`
	ExpectedVersion uint64              `json:"expectedVersion"`
	Content         WorkingDraftContent `json:"content"`
}

// WorkingDraftDeleteRequest is the DELETE /api/factory/working-drafts/{id}
// body: a tombstone is a versioned write like any other.
type WorkingDraftDeleteRequest struct {
	RequestID       string `json:"requestId"`
	ExpectedVersion uint64 `json:"expectedVersion"`
}

// WorkingDraftConvertRequest is the POST /api/factory/working-drafts/{id}/convert
// body: one exact reviewed version of a draft, and the settings version the
// review displayed. FactoryRequest is omitted to accept the bridge's own
// reading of the draft, which is what the Studio sends — an absent request is
// the zero value, so the bridge derives the handoff from the stored content.
type WorkingDraftConvertRequest struct {
	RequestID       string         `json:"requestId"`
	ExpectedVersion uint64         `json:"expectedVersion"`
	FactoryRequest  *FactoryCreate `json:"factoryRequest,omitempty"`
	SettingsVersion string         `json:"settingsVersion"`
}

// WorkingDraftConversion is what a conversion answers: the draft in the state
// it reached, and the factory item when one is known. An uncertain outcome —
// a converting draft, or a refusal — carries no item.
type WorkingDraftConversion struct {
	Draft WorkingDraft `json:"draft"`
	Item  *FactoryItem `json:"item,omitempty"`
}
