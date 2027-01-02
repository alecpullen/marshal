package contract

import (
	"encoding/json"
	"time"
)

// The factory's wire types (F6 decision 1): a work item and everything
// `GET /api/factory/items/{id}` returns, plus the command a client posts back
// to `POST /api/factory/items/{id}/commands`.
//
// The declarations are the bridge's own, moved here unchanged so both clients
// are generated from one source; `web/bridge` aliases each name to the type
// below, so no bridge code or journal byte changed with the move. Field
// order matters and is preserved: a journal record is replayed by
// re-marshalling it and comparing bytes.
//
// Two of the types hold a method or a field that only the bridge reads, which
// is why they differ from the aliases they replace:
//
//   - FactoryApproval carries MarshalJSON, which keeps a journal written
//     before subagent settings existed byte-identical. A Go method cannot be
//     declared outside its type's package, so the marshaller lives here; it is
//     the package's only method.
//   - FactoryOutcome.Continuation and FactoryCommand's two freeze fields are
//     bridge-internal carriers (tagged `json:"-"`), never wire fields: they are
//     exported only because the bridge, which sets them, is another package.
//
// Enumeration values (states, command kinds, assessment states) are plain
// strings on the wire and are not declared as named types here: the bridge
// treats them as strings, and a second vocabulary would have to be kept in
// step with it.

// FactorySubagentOverrides is one role's subagent settings as a draft or a
// project's factory defaults state them. Every field is a pointer because the
// resolution chain distinguishes "unset" from "stated": a missing override
// inherits the next source, and an explicit false or an explicit empty model
// is a choice that is preserved.
//
// A nil Model or a Model pointing at "" both mean normal child routing: only
// an explicit override is ever written here, so an empty string is a stated
// choice rather than an absence.
type FactorySubagentOverrides struct {
	Enabled     *bool   `json:"enabled,omitempty"`
	Model       *string `json:"model,omitempty"`
	Concurrency *int    `json:"concurrency,omitempty"`
}

// FactorySubagentSettings is one role's resolved subagent settings. It is what
// the resolution chain produced for a draft, and what an approval revision
// freezes: a later default change cannot reach an active revision through it.
//
// An approval journalled before subagent settings existed carries the zero
// value, which is why a zero Concurrency means "no snapshot" rather than a
// cap of zero.
type FactorySubagentSettings struct {
	Enabled     bool   `json:"enabled"`
	Model       string `json:"model,omitempty"`
	Concurrency int    `json:"concurrency"`
}

// SelectedFile is one repository-relative file a snapshot captured. Path is a
// slash path relative to the planner's workspace root, never a host path, and
// Operation is exactly create, modify or delete.
type SelectedFile struct {
	Path          string `json:"path"`
	Operation     string `json:"operation"`
	BaseSHA256    string `json:"baseSha256,omitempty"`
	ContentSHA256 string `json:"contentSha256,omitempty"`
	Executable    bool   `json:"executable"`
}

// EditSnapshot is the hashed core of a snapshot: the base commit it was taken
// against and the files it froze, in the order the caller selected them. Its
// SHA256 is the digest of exactly those two fields, so the same capture always
// hashes the same way, whatever else the record carries.
type EditSnapshot struct {
	BaseCommit string         `json:"baseCommit"`
	Files      []SelectedFile `json:"files"`
	SHA256     string         `json:"sha256"`
}

// ReviewFinding is one finding of a review-findings result.
type ReviewFinding struct {
	Severity string `json:"severity"`
	Path     string `json:"path,omitempty"`
	Line     int    `json:"line,omitempty"`
	Title    string `json:"title"`
	Body     string `json:"body,omitempty"`
	StepNode string `json:"stepNode,omitempty"`
	// ReportedSeverity is the severity the reviewer stated when the bridge
	// recorded a different one — the cap on a finding that would otherwise
	// block the round. It is set only then, and appended last, so a finding
	// journalled before it existed replays unchanged and a reader that meets
	// none knows the severity is the reviewer's own.
	ReportedSeverity string `json:"reportedSeverity,omitempty"`
	// OutsideRepair marks a finding in code the repair did not touch, on a
	// review after the first (design D5), unless it is a defect the item's own
	// change introduced. A should-fix finding outside the
	// repair does not send the item back: it goes to the project's backlog. It
	// is appended last, so a finding journalled before it existed replays
	// unchanged.
	OutsideRepair bool `json:"outsideRepair,omitempty"`
}

// FactoryPrePushCheck is a project's own quick check: the command the factory
// runs in a work item's checkout before it pushes a round (design C4).
//
// Command is a list of arguments and never a shell string, so what runs is
// exactly what the project configured and no quoting is a second language. Env
// names variables only: their values are read from the host's own environment,
// so a journal never stores a secret. A zero TimeoutSeconds means the default
// bound, and the field is omitted when unset, so a configuration that names no
// timeout writes the bytes it always did.
type FactoryPrePushCheck struct {
	Command        []string `json:"command"`
	TimeoutSeconds int      `json:"timeoutSeconds,omitempty"`
	Env            []string `json:"env,omitempty"`
}

// FactoryPrePush is what one round's pre-push check did: the command that ran,
// how long it took, whether it passed, and how many times in a row it has
// failed on this round. The round carries it so the item's timeline can say a
// check ran and what it cost, and so the factory knows when repeated failures
// are a question for a person rather than another repair (C4).
//
// Evidence is present only when the check ran as an approved isolated profile
// (design D1/D2); a project's legacy command configuration leaves it nil, so
// records journalled before profiles existed keep their bytes.
type FactoryPrePush struct {
	Command        []string                     `json:"command"`
	DurationMillis int64                        `json:"durationMillis"`
	Passed         bool                         `json:"passed"`
	Failures       int                          `json:"failures,omitempty"`
	Evidence       *FactoryVerificationEvidence `json:"evidence,omitempty"`
}

// FactoryPrePublishProfile is the frozen descriptor of one approved check
// profile, as the host resolved it for the item's canonical project. It is
// what an approval freezes and what every later revision carries: the argv,
// the allowed projects, the capability, limits, the executable identity and
// the settings digest. A profile whose digest no longer matches the catalog
// is refused as changed rather than run under the older approval.
type FactoryPrePublishProfile struct {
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
	// Cases are the stable test case IDs this profile defines. A Factory
	// acceptance criterion names one of them; it is optional and omitted when
	// the profile declares none, so descriptors journalled before cases existed
	// keep their bytes.
	Cases []string `json:"cases,omitempty"`
}

// FactoryAcceptanceCriterion is one structured acceptance criterion a Factory
// draft declares (design D4). It carries a unique stable ID, a short observable
// assertion, the name of an approved verification profile, a stable test case
// ID from that profile, and its mode: observe (evidence only) or required (a
// pass is needed before the item is ready). The profile is a name only; the
// bridge resolves its descriptor and freezes it at approval.
type FactoryAcceptanceCriterion struct {
	ID        string `json:"id"`
	Assertion string `json:"assertion"`
	Profile   string `json:"profile"`
	CaseID    string `json:"caseId"`
	Mode      string `json:"mode"`
}

// The acceptance criterion modes and bounds (design D4). A submission may
// declare up to eight criteria; a prose-only plan declares none.
const (
	FactoryAcceptanceModeObserve  = "observe"
	FactoryAcceptanceModeRequired = "required"
	FactoryAcceptanceMaxCriteria  = 8
)

// FactoryResolvedAcceptanceCriterion is one criterion with the profile
// descriptor digest the host resolved when the approval was frozen. It is what
// an approval stores: a later catalog change moves the digest and is refused as
// changed rather than silently running under the older approval.
type FactoryResolvedAcceptanceCriterion struct {
	ID            string `json:"id"`
	Assertion     string `json:"assertion"`
	Profile       string `json:"profile"`
	ProfileDigest string `json:"profileDigest"`
	CaseID        string `json:"caseId"`
	Mode          string `json:"mode"`
}

// FactoryDryRunAcceptanceCriterion is one resolution a dry run reports beside
// the criterion it resolves: the descriptor digest, the workspace capability,
// and whether the host can run it. Reason explains a criterion that cannot run
// without carrying a host path or descriptor.
type FactoryDryRunAcceptanceCriterion struct {
	ID                  string `json:"id"`
	Assertion           string `json:"assertion"`
	Profile             string `json:"profile"`
	ProfileDigest       string `json:"profileDigest,omitempty"`
	WorkspaceCapability string `json:"workspaceCapability,omitempty"`
	CaseID              string `json:"caseId"`
	Mode                string `json:"mode"`
	Runnable            bool   `json:"runnable"`
	Reason              string `json:"reason,omitempty"`
}

// FactoryCriterionEvidence is the bounded typed evidence one acceptance
// criterion evaluation returned against the exact candidate (design D4). It
// binds the criterion to the candidate, environment, approval revision and
// profile digest it ran under, so a pass for another head, another revision or
// another profile is never read as this criterion's pass. Verdict is one of
// passed, failed, unavailable, timed_out or interrupted, and Artifacts are
// bounded safe references the check published, never a host path.
type FactoryCriterionEvidence struct {
	ID               string    `json:"id"`
	Assertion        string    `json:"assertion,omitempty"`
	Profile          string    `json:"profile,omitempty"`
	ProfileDigest    string    `json:"profileDigest,omitempty"`
	CaseID           string    `json:"caseId,omitempty"`
	Mode             string    `json:"mode,omitempty"`
	ApprovalRevision uint64    `json:"approvalRevision,omitempty"`
	BaseSHA          string    `json:"baseSha,omitempty"`
	HeadSHA          string    `json:"headSha,omitempty"`
	TreeSHA          string    `json:"treeSha,omitempty"`
	Environment      string    `json:"environment,omitempty"`
	Verdict          string    `json:"verdict,omitempty"`
	ExitReason       string    `json:"exitReason,omitempty"`
	DurationMillis   int64     `json:"durationMillis,omitempty"`
	Diagnostic       string    `json:"diagnostic,omitempty"`
	Artifacts        []string  `json:"artifacts,omitempty"`
	EffectID         string    `json:"effectId,omitempty"`
	ObservedAt       time.Time `json:"observedAt,omitempty"`
}

// FactoryVerificationEvidence is the bounded typed evidence one profile run
// returned (design D1): item and effect identity, approval revision, phase,
// the exact input base/head/tree, profile digest, environment identity,
// duration, verdict, exit reason and a short sanitized diagnostic. Artifacts
// are bounded references when a run produced any.
type FactoryVerificationEvidence struct {
	ItemID           string    `json:"itemId,omitempty"`
	EffectID         string    `json:"effectId,omitempty"`
	ApprovalRevision uint64    `json:"approvalRevision,omitempty"`
	Phase            string    `json:"phase,omitempty"`
	Profile          string    `json:"profile,omitempty"`
	ProfileDigest    string    `json:"profileDigest,omitempty"`
	BaseSHA          string    `json:"baseSha,omitempty"`
	HeadSHA          string    `json:"headSha,omitempty"`
	TreeSHA          string    `json:"treeSha,omitempty"`
	CaseID           string    `json:"caseId,omitempty"`
	Environment      string    `json:"environment,omitempty"`
	Verdict          string    `json:"verdict,omitempty"`
	ExitReason       string    `json:"exitReason,omitempty"`
	DurationMillis   int64     `json:"durationMillis,omitempty"`
	Diagnostic       string    `json:"diagnostic,omitempty"`
	Artifacts        []string  `json:"artifacts,omitempty"`
	StartedAt        time.Time `json:"startedAt,omitempty"`
	FinishedAt       time.Time `json:"finishedAt,omitempty"`
}

// FactoryOCRConfig is the optional Open Code Review setting on a factory
// handoff (factory OCR design D1-D4). Mode is "off" or "shadow"; Profile
// names a user-global OCR profile. Digest, Origin, Model and Version are the
// resolved descriptor the bridge freezes from host/ocr_profiles, never a
// caller-supplied descriptor.
type FactoryOCRConfig struct {
	Mode    string `json:"mode,omitempty"`
	Profile string `json:"profile,omitempty"`
	Digest  string `json:"digest,omitempty"`
	Origin  string `json:"origin,omitempty"`
	Model   string `json:"model,omitempty"`
	Version string `json:"version,omitempty"`
}

type FactoryConfig struct {
	RepoID               string            `json:"repoId"`
	ProjectRoot          string            `json:"projectRoot"`
	HostID               string            `json:"hostId"`
	TargetBranch         string            `json:"targetBranch"`
	Workspace            string            `json:"workspace"`
	Native               bool              `json:"native"`
	ImplementerRouting   json.RawMessage   `json:"implementerRouting"`
	ReviewerRouting      json.RawMessage   `json:"reviewerRouting"`
	ReviewerInstructions string            `json:"reviewerInstructions"`
	ImplementerAuto      bool              `json:"implementerAuto"`
	ExpectedChecks       []FactoryCheckKey `json:"expectedChecks"`
	// The tag's spelling is pre-move and load-bearing; see factory_tags_test.go.
	NoRequiredCIAcknowledged bool `json:"noRequiredCiAcknowledged"`
	MaxRounds                int  `json:"maxRounds"`
	// MaxMerges caps the conflict merges one approval may use: the rounds that
	// merge the target branch into the delivery pull request (design D3). Six
	// by default, set per factory, and omitted when zero so a configuration
	// journalled before it existed keeps its bytes.
	MaxMerges     int `json:"maxMerges,omitempty"`
	CIPollSeconds int `json:"ciPollSeconds"`
	CIWaitSeconds int `json:"ciWaitSeconds"`
	// ImplementerSubagents and ReviewerSubagents hold only the work item's
	// explicit subagent overrides: nil means inherit. Nothing is copied onto
	// the draft from the project's defaults, so a draft follows a project
	// default it never stated while an override it does state stays fixed.
	// They are omitted when nil, so a journal written before they existed
	// keeps its bytes.
	ImplementerSubagents *FactorySubagentOverrides `json:"implementerSubagents,omitempty"`
	ReviewerSubagents    *FactorySubagentOverrides `json:"reviewerSubagents,omitempty"`
	// FollowUpReviewerRouting is the optional route for second and later
	// complete reviews under the same approval revision. When empty or unset,
	// follow-up reviews fall back to ReviewerRouting. It is omitted when empty,
	// so journals written before it existed keep their bytes.
	FollowUpReviewerRouting json.RawMessage `json:"followUpReviewerRouting,omitempty"`
	// PrePushCheck is the quick check the factory runs in the item's checkout
	// before it pushes a round (design C4). It is optional and omitted when the
	// project names none, so a configuration written before it existed keeps
	// its bytes and publishes exactly as it did.
	PrePushCheck *FactoryPrePushCheck `json:"prePushCheck,omitempty"`
	// PrePublishProfile names one profile from the user-global verification
	// catalog as an alternative to PrePushCheck (design D2). Selecting both is
	// refused; a request cannot supply a command, path or flag here, only a
	// name the catalog already allows on the project. It is omitted when no
	// profile is selected, so records journalled before profiles existed keep
	// their bytes.
	PrePublishProfile string `json:"prePublishProfile,omitempty"`
	// OCR is the optional Open Code Review configuration (factory OCR D1-D4).
	// It is omitted when unset, so a configuration written before it existed
	// keeps its bytes and publishes exactly as it did.
	OCR *FactoryOCRConfig `json:"ocr,omitempty"`
	// ImplementerPool names the host provider pool an implementer's turns draw
	// their route from. It is opt-in: an empty pool leaves the pinned
	// ImplementerRouting exactly as it was, and selecting both a pool and a
	// pinned implementer routing is refused as ambiguous. It is omitted when
	// empty, so a configuration written before pools existed keeps its bytes.
	ImplementerPool string `json:"implementerPool,omitempty"`
	// ReviewerPool names the host provider pool each review turn draws its model
	// from. ReviewerRouting is still what the reviewer's session starts on. A pool
	// beside an external agent is refused. It is omitted when empty.
	ReviewerPool string `json:"reviewerPool,omitempty"`
	// EarlyStart allows a queued item to start on a need once that need has
	// published Round 1 cleanly onto an open pull request, before it merges
	// (stacked early start D1, D3). Nil means enabled; an explicit false opts
	// the item out. It is omitted when nil, so a configuration written
	// before early start existed keeps its bytes.
	EarlyStart *bool `json:"earlyStart,omitempty"`
	// Touches are the repository-relative paths and globs the item declares it
	// edits: exact paths, a directory prefix ("dir/**"), and path.Match
	// segments. Two not-alongside items with non-empty path sets run
	// concurrently unless their sets overlap (path-scoped conflict leases D1).
	// It is normalized where a draft is made and omitted when empty, so a
	// configuration written before touches existed keeps its bytes.
	Touches []string `json:"touches,omitempty"`
	// Escalation is the budget the factory spends before a convergence or
	// allowance stop reaches a person. It is optional and omitted when unset,
	// so a configuration written before escalation existed keeps its bytes.
	Escalation *FactoryEscalation `json:"escalation,omitempty"`
	// ImplementerFollows and ReviewerFollows say the role follows the default,
	// so a new default reaches it (G6). The daemon writes them.
	ImplementerFollows bool `json:"implementerFollows,omitempty"`
	ReviewerFollows    bool `json:"reviewerFollows,omitempty"`
}

// FactoryEscalation is the budget the factory spends before a convergence or
// allowance stop reaches a person.
type FactoryEscalation struct {
	// Rounds is how many guided rounds to grant, each carrying the retry brief.
	Rounds int `json:"rounds,omitempty"`
	// ImplementerFallback is the implementer route to try once the guided
	// rounds are spent; empty means no fallback.
	ImplementerFallback json.RawMessage `json:"implementerFallback,omitempty"`
	// FallbackRounds is how many rounds the fallback route gets (default 1
	// when a fallback is set).
	FallbackRounds int `json:"fallbackRounds,omitempty"`
}

// FactorySourceRef is one file at one ref, as a create or an update names it:
// the branch or full commit id to read at, and the repository-relative path to
// read. It is a request option only — the bridge reads the file, stores its
// text in Plan or Spec, and records where it came from as a FactorySource — so
// a ref is never journalled.
type FactorySourceRef struct {
	Ref  string `json:"ref"`
	Path string `json:"path"`
}

// FactorySource is where a draft's plan or specification was read from: the ref
// the request named, the path, the commit that ref resolved to at the time, and
// the blob that commit holds at that path.
//
// The text is stored beside it in Plan and Spec exactly as if it had been sent,
// so approval still binds the bytes while the record says where they came from.
type FactorySource struct {
	Ref    string `json:"ref"`
	Path   string `json:"path"`
	Commit string `json:"commit"`
	Blob   string `json:"blob"`
}

// FactorySourceRefresh is one field a refreshSources update re-read: which field
// (plan or spec), the commit the draft recorded, and the commit it now reads.
type FactorySourceRefresh struct {
	Field     string `json:"field"`
	OldCommit string `json:"oldCommit"`
	NewCommit string `json:"newCommit"`
}

// FactoryPicture is one picture an approved plan is built from (pictures P1).
type FactoryPicture struct {
	// Name is its file name: letters, digits, dots and dashes, ending in
	// .png, .jpg or .jpeg, and unique within the draft.
	Name string `json:"name"`
	// About is one line saying what it shows.
	About  string `json:"about,omitempty"`
	SHA256 string `json:"sha256"`
	Bytes  int    `json:"bytes"`
}

// FactoryPictureUpload is a picture as a client sends it with a draft.
type FactoryPictureUpload struct {
	Name  string `json:"name"`
	About string `json:"about,omitempty"`
	// Data is the file, in base64.
	Data []byte `json:"data"`
}

// FactoryShot is one rendered screen a round left behind (P3, P4).
type FactoryShot struct {
	// Screen, Case, Width and Theme say what was rendered: "work item",
	// "ready", 390, "dark".
	Screen string `json:"screen"`
	Case   string `json:"case"`
	Width  int    `json:"width"`
	Theme  string `json:"theme"`
	// Before and After are the pictures' digests, "" where there is none.
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

// FactoryPictures is GET /api/factory/items/{id}/pictures.
type FactoryPictures struct {
	Approved []FactoryPicture `json:"approved"`
	Shots    []FactoryShot    `json:"shots"`
	// Round is the round Shots came from, 0 when there are none.
	Round int `json:"round,omitempty"`
}

// FactorySecondLook is GET /api/factory/items/{id}/second-look: what quick
// decisions said about the item's latest review.
type FactorySecondLook struct {
	// Mode is the project's mode now.
	Mode string `json:"mode"`
	// Round is the review the answers are about, 0 when there are none.
	Round int                    `json:"round,omitempty"`
	Nits  []FactoryNitSecondLook `json:"nits"` // every nit asked about
	// Screens is what was said about the round's pictures, absent when they
	// were not looked at.
	Screens *FactoryScreensLook `json:"screens,omitempty"`
}

// FactoryScreensLook is one look at a round's changed pictures.
type FactoryScreensLook struct {
	Mode    string                `json:"mode"` // the mode it ran in
	Round   int                   `json:"round"`
	Changed int                   `json:"changed"` // pictures there were to look at
	Looked  int                   `json:"looked"`
	Faults  []FactoryScreensFault `json:"faults"`
}

// FactoryScreensFault is one confirmed fault and the picture it is in.
type FactoryScreensFault struct {
	Shot    FactoryShot `json:"shot"`
	Problem string      `json:"problem"`
	Sure    string      `json:"sure,omitempty"` // "cut off: 96%"
}

// FactoryNitSecondLook is one answer. Index is the finding's place in the
// review's findings.
type FactoryNitSecondLook struct {
	Index   int     `json:"index"`
	Title   string  `json:"title"`
	Serious float64 `json:"serious"`
	Raised  bool    `json:"raised"`
}

// FactoryIssueRef is the forge issue a draft was planned from.
type FactoryIssueRef struct {
	RepoID string `json:"repoId"`
	Number int    `json:"number"`
	Title  string `json:"title"`
	URL    string `json:"url,omitempty"`
	// Digest is a SHA-256 of the title and the body as they were planned.
	Digest string `json:"digest,omitempty"`
	// Comments is how many comments there were.
	Comments int `json:"comments,omitempty"`
	// Closes says this draft's pull request closes the issue. A draft that is
	// only part of the work leaves it false.
	Closes bool `json:"closes,omitempty"`
}

type FactoryCreate struct {
	RequestID string        `json:"requestId"`
	Title     string        `json:"title"`
	Plan      string        `json:"plan"`
	Spec      string        `json:"spec"`
	Config    FactoryConfig `json:"config"`
	// Issue is the issue this draft was planned from.
	Issue *FactoryIssueRef `json:"issue,omitempty"`
	// EditSnapshot is the reviewed selection a planner handoff bound to this
	// draft. It is optional and absent on every draft a Studio surface creates,
	// so those journals keep their bytes. The field is a pointer because
	// "no selection" and "an empty selection" are different approvals.
	EditSnapshot *EditSnapshot `json:"editSnapshot,omitempty"`
	// Needs, NotAlongside and BacklogEntryID are the queue's edges and the
	// backlog entry a submission came from, carried on the draft so a create or
	// replace states them in one record. They are optional, so a draft written
	// before they existed keeps its bytes.
	Needs          []string `json:"needs,omitempty"`
	NotAlongside   []string `json:"notAlongside,omitempty"`
	BacklogEntryID string   `json:"backlogEntryId,omitempty"`
	// PlanSource and SpecSource are request options only: a client may name a
	// file in the item's repository instead of sending its text. The bridge
	// reads it, stores the text in Plan or Spec, and records where it came from
	// in PlanFrom or SpecFrom. They are cleared before a draft is stored, so a
	// journal never carries them.
	PlanSource *FactorySourceRef `json:"planSource,omitempty"`
	SpecSource *FactorySourceRef `json:"specSource,omitempty"`
	// PlanFrom and SpecFrom record where the stored text was read from, when
	// the request named a source. They are optional, so a draft written before
	// sources existed — and one composed from inline text — keeps its bytes.
	PlanFrom *FactorySource `json:"planFrom,omitempty"`
	SpecFrom *FactorySource `json:"specFrom,omitempty"`
	// RefreshSources asks an update to re-read every source the draft records,
	// at the ref each recorded, and replace the text where it moved. It is a
	// request option only, like the two sources above.
	RefreshSources bool `json:"refreshSources,omitempty"`
	// SubmissionID names the submission this draft belongs to. On a create it is
	// part of the request, so it is part of the replay identity, and the draft
	// joins that submission at its next position. On a replace it is a request
	// option that the journal's identity does not hash: the item's own ref moves,
	// and an absent field leaves it where it is.
	SubmissionID string `json:"submissionId,omitempty"`
	// Priority is the tier the item is authored at: urgent, high, normal or
	// low. It is optional, so a draft written before priorities existed keeps
	// its bytes, and "" means normal — the canonical shape a draft authored at
	// normal stores.
	Priority string `json:"priority,omitempty"`
	// AcceptanceCriteria are the structured criteria the draft declares (design
	// D4). It is optional, so a prose-only plan — and every draft written
	// before criteria existed — stores exactly the bytes it always did.
	AcceptanceCriteria []FactoryAcceptanceCriterion `json:"acceptanceCriteria,omitempty"`
	// PictureUploads are the pictures a client sends with a draft (pictures
	// P1). They are a request option only: the bridge stores each picture's
	// bytes by digest and journals its description in Pictures, so a journal
	// never carries a picture's bytes. Leaving the field out of an update
	// keeps the draft's pictures; an empty list removes them.
	PictureUploads []FactoryPictureUpload `json:"pictureUploads,omitempty"`
	// Pictures are the pictures stored with the draft: name, description and
	// digest. They are part of what is approved, so a changed picture is a
	// changed draft. Optional, so every draft before pictures existed keeps
	// its bytes.
	Pictures []FactoryPicture `json:"pictures,omitempty"`
	// Brief is the draft in plain words, with the decisions behind it. An update
	// that leaves it out keeps the draft's own, unless a person has answered or
	// changed one of its decisions: then the rewrite must send the brief with
	// that decision, or it is refused as a conflict.
	Brief *FactoryBrief `json:"brief,omitempty"`
	// CrewChoice is which roles a person chose before the draft existed. The
	// daemon sets it from a thread's card. It is never read from a request.
	CrewChoice *FactoryCrewChoice `json:"-"`
	// BriefAnswered are the ids of Brief's decisions a person answered. The
	// daemon sets it from a thread's answers. It is never read from a request.
	BriefAnswered []string `json:"-"`
}

type FactoryApproval struct {
	Revision uint64 `json:"revision"`
	Plan     string `json:"plan"`
	Spec     string `json:"spec"`
	// PlanFrom and SpecFrom are copied from the draft when it is approved, so
	// the prompt and the Studio can still say where the approved text came
	// from. They are not part of the approved identity: factoryApprovalHash
	// binds the bytes, and it is unchanged by their presence.
	PlanFrom *FactorySource `json:"planFrom,omitempty"`
	SpecFrom *FactorySource `json:"specFrom,omitempty"`
	// PlanHash binds the exact plan, spec and selection this revision was
	// approved with (see factoryApprovalHash). An approval without a snapshot
	// holds the digest it always has.
	PlanHash     string        `json:"planHash"`
	Config       FactoryConfig `json:"config"`
	EditSnapshot *EditSnapshot `json:"editSnapshot,omitempty"`
	// ImplementerSubagents and ReviewerSubagents are the subagent settings
	// this revision froze: runtime defaults, then the project's override, then
	// the draft's override, resolved when the approval was written. They are
	// values, not pointers, because an approval states what was approved.
	// An approval journalled before they existed carries the zero value and
	// keeps its bytes; nothing re-derives them for it. Such an approval is
	// written without the two keys (MarshalJSON), so the wire marks them
	// optional: omitempty never omits a struct here, it tells a client the key
	// may be absent.
	ImplementerSubagents FactorySubagentSettings `json:"implementerSubagents,omitempty"`
	ReviewerSubagents    FactorySubagentSettings `json:"reviewerSubagents,omitempty"`
	ApprovedAt           time.Time               `json:"approvedAt"`
	// RouteOnly marks a revision a set_route command appended: it differs from
	// the revision before it in its routes alone, so the review, the checks and
	// the amendment base written against that earlier revision still describe
	// the approved work. A revision a retry or an amendment appended never
	// carries it, and an approval written before it existed decodes to false
	// and keeps its bytes.
	RouteOnly bool `json:"routeOnly,omitempty"`
	// PrePublish is the profile descriptor this revision froze when its
	// configuration selects a PrePublishProfile. It is optional; an approval
	// that selected no profile — including every approval journalled before
	// profiles existed — carries none and keeps its bytes.
	PrePublish *FactoryPrePublishProfile `json:"prePublish,omitempty"`
	// ImplementerPoolRoutes is the ordered route list the approval's implementer
	// pool selection resolved to when this revision was approved. It is frozen
	// here so a host settings edit cannot change an approved item's route order
	// or add a provider to it. It is optional and omitted when the approval
	// selected no pool, so a record journalled before pools existed keeps its
	// bytes.
	ImplementerPoolRoutes []FactoryProviderPoolRoute `json:"implementerPoolRoutes,omitempty"`
	// ReviewerPoolRoutes is the ordered route list the approval's reviewer pool
	// resolved to, frozen as ImplementerPoolRoutes is.
	ReviewerPoolRoutes []FactoryProviderPoolRoute `json:"reviewerPoolRoutes,omitempty"`
	// AcceptanceCriteria are the resolved criteria this revision froze, each
	// naming the profile descriptor digest the host computed. AcceptanceCriteriaDigest
	// binds them. Both are optional: an approval of a prose-only plan — and
	// every approval journalled before criteria existed — carries neither and
	// keeps its bytes.
	AcceptanceCriteria       []FactoryResolvedAcceptanceCriterion `json:"acceptanceCriteria,omitempty"`
	AcceptanceCriteriaDigest string                               `json:"acceptanceCriteriaDigest,omitempty"`
	// Pictures are the draft's approved pictures, copied when the draft is
	// approved. They ride into the approval hash only when there are any, so
	// every approval without pictures keeps the digest it had.
	Pictures []FactoryPicture `json:"pictures,omitempty"`
}

// legacyFactoryApproval is the approval object a journal written before
// subagent settings carried: the same fields, in the same order, without the
// two settings snapshots.
type legacyFactoryApproval struct {
	Revision     uint64        `json:"revision"`
	Plan         string        `json:"plan"`
	Spec         string        `json:"spec"`
	PlanHash     string        `json:"planHash"`
	Config       FactoryConfig `json:"config"`
	EditSnapshot *EditSnapshot `json:"editSnapshot,omitempty"`
	ApprovedAt   time.Time     `json:"approvedAt"`
	RouteOnly    bool          `json:"routeOnly,omitempty"`
}

// MarshalJSON keeps a journal written before subagent settings existed
// byte-identical. The journal is replayed by re-marshalling each record and
// comparing it with the stored bytes, so an approval that froze nothing has to
// write exactly the keys it always did: the two settings snapshots are omitted
// when both are zero, which is also the value a legacy record decodes to.
//
// An approval that froze settings writes them, and only an approval that froze
// settings can be enforced. An approval that records where its text came from
// takes the same full form, because the legacy shape has no key for that record:
// it is a new approval, with no older bytes to preserve.
func (a FactoryApproval) MarshalJSON() ([]byte, error) {
	if a.ImplementerSubagents == (FactorySubagentSettings{}) && a.ReviewerSubagents == (FactorySubagentSettings{}) &&
		a.PlanFrom == nil && a.SpecFrom == nil && a.PrePublish == nil &&
		len(a.ImplementerPoolRoutes) == 0 && len(a.ReviewerPoolRoutes) == 0 &&
		len(a.AcceptanceCriteria) == 0 && a.AcceptanceCriteriaDigest == "" &&
		len(a.Pictures) == 0 {
		return json.Marshal(legacyFactoryApproval{
			Revision:     a.Revision,
			Plan:         a.Plan,
			Spec:         a.Spec,
			PlanHash:     a.PlanHash,
			Config:       a.Config,
			EditSnapshot: a.EditSnapshot,
			ApprovedAt:   a.ApprovedAt,
			RouteOnly:    a.RouteOnly,
		})
	}
	// The alias keeps this function off the value's own method set.
	type plain FactoryApproval
	return json.Marshal(plain(a))
}

// legacyFactoryWorker is the worker object a journal written before approved
// subagent settings carried: the same fields, in the same order, without the
// snapshot a worker now binds.
type legacyFactoryWorker struct {
	AgentID       string `json:"agentId"`
	SessionID     string `json:"sessionId"`
	Role          string `json:"role"`
	SpawnEffectID string `json:"spawnEffectId"`
	Parked        bool   `json:"parked"`
}

// MarshalJSON keeps a worker that bound nothing byte-identical to the record it
// always wrote. The journal is replayed by re-marshalling each record and
// comparing it with the stored bytes, so a record written before a worker bound
// its snapshot has to write exactly the keys it always did. It is the same rule
// FactoryApproval.MarshalJSON follows, for the same reason.
func (w FactoryWorker) MarshalJSON() ([]byte, error) {
	if w.ApprovalRevision == 0 && w.Subagents == (FactorySubagentSettings{}) && w.Host == "" && w.Agent == "" {
		return json.Marshal(legacyFactoryWorker{w.AgentID, w.SessionID, w.Role, w.SpawnEffectID, w.Parked})
	}
	// The alias keeps this function off the value's own method set.
	type plain FactoryWorker
	return json.Marshal(plain(w))
}

type FactoryGrant struct {
	ID               string `json:"id"`
	Reason           string `json:"reason"`
	AdditionalRounds int    `json:"additionalRounds"`
	// AdditionalMerges extends the approval's conflict-merge cap rather than
	// its repair-round allowance (design D3). It is omitted when zero, so a
	// grant journalled before it existed keeps its bytes.
	AdditionalMerges int       `json:"additionalMerges,omitempty"`
	At               time.Time `json:"at"`
}

type FactoryWorker struct {
	AgentID       string `json:"agentId"`
	SessionID     string `json:"sessionId"`
	Role          string `json:"role"`
	SpawnEffectID string `json:"spawnEffectId"`
	Parked        bool   `json:"parked"`
	// ApprovalRevision and Subagents bind the snapshot this worker was started
	// with: the approval revision it came from and that revision's settings for
	// this worker's own role. A worker started before they existed carries the
	// zero value for both, and FactoryWorker's marshalling keeps that worker's
	// record byte-identical so an older journal still replays.
	ApprovalRevision uint64                  `json:"approvalRevision,omitempty"`
	Subagents        FactorySubagentSettings `json:"subagents,omitempty"`
	// Host names the daemon the worker runs on: local for the factory's home,
	// or a worker host's id. A worker journalled before the host was recorded
	// carries no host and reads as local. It is omitted when empty, so an
	// older record keeps the bytes it always wrote.
	Host string `json:"host,omitempty"`
	// Retired marks a paused worker whose checkout the pause reclaimed: the
	// record is kept so a resume prepares the checkout again from the item's
	// branch (factory pause and close D6). It is omitted when false, so a
	// record written before it existed keeps its bytes.
	Retired bool `json:"retired,omitempty"`
	// Agent is the external agent this worker's session runs on, with the
	// choices it started with, as its route is labelled: "claude (opus)". It
	// is "" for Marshal's own agent, and omitted then, so an older record
	// keeps its bytes.
	Agent string `json:"agent,omitempty"`
}

type FactoryPR struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
	NodeID string `json:"nodeId"`
	// ForgeID is the forge's own stable identity for the pull request: GitHub's
	// node id, or the numeric id a Gitea-like forge gives it. It is what the
	// factory keys a pull request by, so identity never depends on a field only
	// one forge has. NodeID stays beside it because GitHub's own GraphQL calls
	// are asked for one. It is omitted when empty, so a journal written before
	// it existed keeps its bytes; a reader fills it from NodeID
	// (factoryForgeID).
	ForgeID string `json:"forgeId,omitempty"`
	HeadRef string `json:"headRef"`
	BaseRef string `json:"baseRef"`
	HeadSHA string `json:"headSha"`
	BaseSHA string `json:"baseSha"`
	State   string `json:"state"`
	Draft   bool   `json:"draft"`
	// Mergeable is what the forge said about merging the pull request into its
	// base at the moment it was read: "clean", "conflicting" or "unknown". A
	// forge computes it lazily, so "not yet computed" is "unknown" and never
	// "conflicting". It is an observation, not a property the factory owns, and
	// it is omitted when absent, so a record journalled before it existed keeps
	// its bytes.
	Mergeable string `json:"mergeable,omitempty"`
	// Additions and Deletions are the pull request's size in lines, as a single
	// read of it reported them. A list answer carries neither. Both zero means
	// not known.
	Additions int `json:"additions,omitempty"`
	Deletions int `json:"deletions,omitempty"`
}

type FactoryCheckKey struct {
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	AppID int64  `json:"appId"`
}

type FactoryCheck struct {
	Key        FactoryCheckKey `json:"key"`
	ID         string          `json:"id"`
	SHA        string          `json:"sha"`
	Status     string          `json:"status"`
	Conclusion string          `json:"conclusion"`
	URL        string          `json:"url"`
	// LogTail is the check's log, or the part of it chosen to show what
	// failed when the whole log is longer than factoryLogExcerpt.
	LogTail string `json:"logTail"`
	// LogRef names the blob holding the check's full log when LogTail is only
	// an excerpt of it: "sha256:<hex>". It is omitted when empty, so a record
	// journalled before it existed replays unchanged.
	LogRef     string    `json:"logRef,omitempty"`
	ObservedAt time.Time `json:"observedAt"`
	// CompletedAt is when the forge says the check finished, when it reports
	// one. A forge that re-runs a check in place keeps its id and moves this;
	// it is what tells a re-run's own failure apart from the report it
	// replaced (design D6). It is omitted when the forge does not say, so a
	// record journalled before it existed replays unchanged.
	CompletedAt *time.Time `json:"completedAt,omitempty"`
	// RunBase is the base the failed check's run merged the item's head with,
	// recorded when the run is a pull_request run and the forge can say (design
	// D6, fresh-ci-run). A forge that cannot say — a commit status, or a check
	// run with no pull request — leaves it empty, which is treated as a stale
	// run: the confirmation then asks for a fresh run rather than re-running
	// the report in place. It is omitted when empty, so a record journalled
	// before it existed replays unchanged.
	RunBase string `json:"runBase,omitempty"`
	// StartedAt is when the forge created the report, when it says. Only commit statuses
	// carry it. It is omitted when unknown, so an older record replays unchanged.
	StartedAt *time.Time `json:"startedAt,omitempty"`
	// Awaits is the check's own words when it waits for a person's decision, such as
	// "328 added — waiting for your decision". Such a check has Status "pending" and an
	// empty Conclusion. It is empty for every other check.
	Awaits string `json:"awaits,omitempty"`
	// Idle is true for a pending check that said nothing for ten minutes while
	// every other check of its workflow run finished. It is evidence for
	// "this check does not report here", never a result.
	Idle bool `json:"idle,omitempty"`
	// NotWaited says why the factory does not wait for this pending check:
	// FactoryNotWaitedLearned or FactoryNotWaitedChosen. "" means it waits. A
	// check the plan expects is waited for whatever this says.
	NotWaited string `json:"notWaited,omitempty"`
}

// Why a pending check is not waited for.
const (
	FactoryNotWaitedLearned = "learned" // it never reports in this repository
	FactoryNotWaitedChosen  = "chosen"  // the project's settings say so
)

type FactoryCI struct {
	HeadSHA    string         `json:"headSha"`
	Checks     []FactoryCheck `json:"checks"`
	Complete   bool           `json:"complete"`
	ObservedAt time.Time      `json:"observedAt"`
	// ChecksRefused is set when the forge refused the commit's checks and they were
	// read from its Actions jobs, so a check another app reports is not among them.
	// It is bridge-internal and never serialized.
	ChecksRefused error `json:"-"`
	// Kinds is the kinds of check this forge can report, when it cannot report
	// every kind. Empty means it can report all of them. (FactoryCI)
	Kinds []string `json:"kinds,omitempty"`
}

// FactoryChoice is one way forward a worker offers with a needs_input report
// (factory-question-choices C1). Label is what the person taps; it is also
// the answer text when chosen.
type FactoryChoice struct {
	Label       string `json:"label"`
	Detail      string `json:"detail,omitempty"`
	Recommended bool   `json:"recommended,omitempty"`
}

// FindingAnswer is a repeat review's answer about one blocking or should-fix
// finding of the review before it: whether the repair fixed it (design D5). ID
// is the id the repair review prompt gave that finding. Verdict is accepted or
// rejected when the implementer disputed or deferred the finding, or
// "unanswered" when the reviewer did not mention it (Fixed is false with it),
// and Reason is the reviewer's wording for it; both are optional and appended
// after Fixed, so an answer written before they existed replays unchanged.
type FindingAnswer struct {
	ID      string `json:"id"`
	Fixed   bool   `json:"fixed"`
	Verdict string `json:"verdict,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// FindingResponse is an implementer's answer to one finding it was sent. ID is
// "<round>/<index>", as the repair prompt listed the finding; Status is fixed,
// disputed or deferred, or unanswered when the report did not mention the id;
// Where is what a fixed answer names as its commit or path:line, and Reason is
// why a disputed or deferred answer says so.
type FindingResponse struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Where  string `json:"where,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// FactoryOCRDisposition is the reviewer's validated adjudication of one OCR
// evidence finding in assisted mode (factory OCR D5): the run and evidence id,
// the status (confirmed, duplicate, dismissed or unverified), the reviewer's
// reason, and for a confirmed or duplicate evidence id the 1-based index of
// the retained report finding it maps to. OCR severity stays separate and is
// never copied onto the finding.
type FactoryOCRDisposition struct {
	RunID      string `json:"runId,omitempty"`
	EvidenceID string `json:"evidenceId"`
	Status     string `json:"status"`
	Reason     string `json:"reason,omitempty"`
	Finding    int    `json:"finding,omitempty"`
}

type FactoryReport struct {
	OperationID      string            `json:"operationId"`
	Outcome          string            `json:"outcome"`
	Summary          string            `json:"summary"`
	Question         string            `json:"question"`
	Reason           string            `json:"reason"`
	BaseSHA          string            `json:"baseSha"`
	HeadSHA          string            `json:"headSha"`
	InputsAccessible bool              `json:"inputsAccessible"`
	Findings         []ReviewFinding   `json:"findings"`
	Narration        *FactoryNarration `json:"narration,omitempty"`
	// RoundNote is what this round did and why, in the worker's own words:
	// one or two sentences a repair round writes beside the whole-change
	// narration. The bridge assembles every later round's note into the pull
	// request description so the round history survives whichever round wrote
	// the narration last (design D7). A round-1 report needs none, and it is
	// omitted when empty so a report journalled before it existed keeps its
	// bytes.
	RoundNote string `json:"roundNote,omitempty"`
	// Choices is what the worker offered the person when it stopped on a
	// needs_input report: the ways forward it already weighed, cleaned by the
	// bridge (design C1, C2). It is omitted when empty and appended last, so a
	// report journalled before it existed replays unchanged.
	Choices []FactoryChoice `json:"choices,omitempty"`
	// PersonOnly says that only a person can decide the question the report
	// asked. It is set for a question whose answer changes what the work is
	// rather than how it is done: product intent, a change to the approved
	// scope, a conflict between the plan and the spec, access the worker does
	// not have, or an edit to another feature's files. It is absent — the
	// factory's own default — for a question the worker could settle itself by
	// taking its recommended choice, which is what lets the factory carry on
	// with that choice instead of stopping for a person (factory reliability
	// finding 9). A report with no recommendation and no choices is unaffected:
	// there is nothing for the factory to take, so the question waits whatever
	// this says.
	PersonOnly bool `json:"personOnly,omitempty"`
	// Remaining is what a partial implementer turn says is left of the plan:
	// one entry per piece of plan work, in the turn's own words. It is present
	// only on the `partial` outcome, which is an implementer's deliberate
	// hand-back — work committed, the rest named — and never a review. It is
	// omitted otherwise, so a report journalled before hand-backs existed
	// keeps its bytes.
	Remaining []string `json:"remaining,omitempty"`
	// LeftForPerson is what the round could not do and left for a person: a
	// step it has no access for, one whose machine or service it does not have.
	// Each entry is the step and what it needs, in the turn's own words (design
	// D4). The steps are reported on a finished round, never asked about, so a
	// list does not make the report a question. It is omitted when empty and
	// appended last, so a report journalled before it existed keeps its bytes.
	LeftForPerson []string `json:"leftForPerson,omitempty"`
	// FindingAnswers answers, for each blocking or should-fix finding of the
	// review before, whether the repair fixed it (design D5). It is present only
	// on a repeat review's complete report, omitted when there is no earlier
	// review, and appended last so a report journalled before it existed keeps
	// its bytes.
	FindingAnswers []FindingAnswer `json:"findingAnswers,omitempty"`
	// OCRDispositions is the reviewer's validated adjudication of the OCR
	// evidence supplied in assisted mode (factory OCR D5), resolved against
	// this report's retained findings. It is omitted when empty and appended
	// last, so a report journalled before it existed keeps its bytes.
	OCRDispositions []FactoryOCRDisposition `json:"ocrDispositions,omitempty"`
	// FindingResponses is an implementer's answer to each finding its repair
	// report was sent: fixed, disputed or deferred, or unanswered when the
	// report did not mention the id. It is omitted when empty and appended
	// last, so a report journalled before it existed keeps its bytes.
	FindingResponses []FindingResponse `json:"findingResponses,omitempty"`
	// PlainSummary is what changed and what is left, in two plain sentences.
	PlainSummary string `json:"plainSummary,omitempty"`
	// Steps is what the report says of each plan step, by number, each once.
	Steps []FactoryStepReport `json:"steps,omitempty"`
	// PlanMatch is what a builder's report says about following the plan.
	PlanMatch *FactoryPlanMatch `json:"planMatch,omitempty"`
}

// FactoryReviewChoice is a person's choice to skip the review if everything passes.
type FactoryReviewChoice struct {
	SkipIfClean bool      `json:"skipIfClean"`
	By          *Actor    `json:"by,omitempty"`
	At          time.Time `json:"at"`
}

// FactoryPlanEvidence is what the factory saw of a pushed head against its plan.
type FactoryPlanEvidence struct {
	BaseSHA string `json:"baseSha"`
	HeadSHA string `json:"headSha"`
	// Unplanned is the changed files no step names, at most 20, and
	// UnplannedCount is all of them.
	Unplanned      []string `json:"unplanned,omitempty"`
	UnplannedCount int      `json:"unplannedCount,omitempty"`
	// Commands is each of the plan's own test commands that ran.
	Commands []FactoryPrePush `json:"commands,omitempty"`
	// Checked says a check the factory ran itself passed on this head.
	Checked bool `json:"checked,omitempty"`
}

// FactoryReviewSkip records that a round's review was skipped at one head.
type FactoryReviewSkip struct {
	HeadSHA string    `json:"headSha"`
	At      time.Time `json:"at"`
}

// FactoryPlanMatch is what a builder's report says about following the plan.
// Nil on a report that predates it, which counts as "not said".
type FactoryPlanMatch struct {
	Differences []string `json:"differences"`
}

// FactoryStepReport is what an implementer's report says of one plan step.
type FactoryStepReport struct {
	// Number is the N of the plan's `## Task N` heading.
	Number int `json:"number"`
	// State is "done" or "left".
	State string `json:"state"`
}

// FactoryStepCommit is the first commit that named a plan step, and when it was made.
type FactoryStepCommit struct {
	Number int       `json:"number"`
	At     time.Time `json:"at"`
}

// FactoryNarration is the engineer's account of the change: the issue and the
// proposed solution, the reasoning behind the implementation, and the
// verification that backs it.
//
// The sections are the approved list. Constraints are narrated inside the
// approach and the implementation choice, because they are the reasons those
// two sections take the shape they do.
type FactoryNarration struct {
	Issue             string           `json:"issue"`
	Approach          string           `json:"approach"`
	ExistingBehaviour string           `json:"existingBehaviour"`
	Alternatives      string           `json:"alternatives"`
	Tradeoffs         string           `json:"tradeoffs"`
	Choice            string           `json:"choice"`
	Verification      string           `json:"verification"`
	Limitations       string           `json:"limitations"`
	Excerpts          []FactoryExcerpt `json:"excerpts,omitempty"`
}

// FactoryExcerpt is a selected piece of code that supports the narration. It
// is a selection, not a diff: the narration avoids narrating every changed
// line.
type FactoryExcerpt struct {
	Path string `json:"path"`
	Lang string `json:"lang,omitempty"`
	Code string `json:"code"`
}

// FactoryAcceptance is a person's acceptance of a round's known findings: the
// decision they answered, the head they accepted, their reason, and the
// findings the review reported at that head. The findings are copied onto the
// record rather than referenced, so a later review of the round cannot change
// what a person said they were accepting.
//
// It rides on the round it answers (FactoryRound.Acceptance). A restack that
// carries the review carries the acceptance with it, because the accepted
// findings are still the ones the carried review reported; any other new head
// drops it, because a finding accepted at one head has not been accepted at
// another.
//
// The time and the provenance are spelled as an approval spells them:
// AcceptedAt is the moment the acceptance was recorded, and Provenance is the
// attribution a FactoryEvent carries, so an acceptance a client sent names the
// client that sent it. Provenance is optional and omitted when there is none,
// so the bytes of an acceptance that records no attribution are its own.
type FactoryAcceptance struct {
	// DecisionID is the decision this acceptance answered.
	DecisionID string `json:"decisionId"`
	// HeadSHA is the head whose review's findings were accepted.
	HeadSHA string `json:"headSha"`
	// Reason is the person's own words for accepting them.
	Reason string `json:"reason"`
	// Findings is the review's findings at the accepted head, copied so the
	// record stands on its own.
	Findings []ReviewFinding `json:"findings"`
	// AcceptedAt is when the acceptance was recorded.
	AcceptedAt time.Time `json:"acceptedAt"`
	// Provenance is the client the acceptance came from, when one came from a
	// client rather than a Studio surface. It is optional, like every other
	// attribution the journal carries.
	Provenance *FactoryProvenance `json:"provenance,omitempty"`
}

// The causes a factory round records, in the closed vocabulary design D1 names.
// A round may carry several. Only the repairs — first, ci, review and
// continuation — spend the approval's round allowance; a round whose causes are
// only a merge, a question or a resume is free, so the person's five rounds pay
// for five repairs rather than for main moving.
const (
	// FactoryRoundCauseFirst is the first implementation: the work itself.
	FactoryRoundCauseFirst = "first"
	// FactoryRoundCauseCI is a failed check the round answers.
	FactoryRoundCauseCI = "ci"
	// FactoryRoundCauseReview is review findings the round answers.
	FactoryRoundCauseReview = "review"
	// FactoryRoundCauseContinuation is a hand-back the round continues.
	FactoryRoundCauseContinuation = "continuation"
	// FactoryRoundCauseConflict is a merge of the target branch, or of a need's.
	FactoryRoundCauseConflict = "conflict"
	// FactoryRoundCauseQuestion is a worker's question the person answered.
	FactoryRoundCauseQuestion = "question"
	// FactoryRoundCauseResume is a resume after a stop, a restart or a recovery.
	FactoryRoundCauseResume = "resume"
	// FactoryRoundCauseHeldWork is work the owner finished under a hold and
	// handed to the factory to check and review.
	FactoryRoundCauseHeldWork = "held_work"
)

// FactoryFlakyCheck is one check on a round's head whose failure a single
// re-run cleared: the check and the link to the failed run it replaced (design
// D6).
type FactoryFlakyCheck struct {
	Key       FactoryCheckKey `json:"key"`
	FailedURL string          `json:"failedUrl,omitempty"`
}

// FactoryCheckRerun records one failed check the factory re-ran once on a
// round's head before sending the item back. FailedID and FailedURL name the
// failed run it replaced, so a failure that was itself the re-run's result is
// sent back rather than re-run again; Skipped says the forge could not re-run
// the check, and the item goes back as it would have without a re-run (design
// D6). RequestedAt is when the re-run was asked for, so a same-id forge's
// completed failure that finished after it is read as the second failure, and
// the wait is bounded past the checks-wait budget. A fresh run the forge could
// not ask for (design D6, fresh-ci-run) is recorded the same way: skipped, so
// the check is not asked for again.
type FactoryCheckRerun struct {
	Key         FactoryCheckKey `json:"key"`
	FailedID    string          `json:"failedId,omitempty"`
	FailedURL   string          `json:"failedUrl,omitempty"`
	Skipped     bool            `json:"skipped,omitempty"`
	RequestedAt *time.Time      `json:"requestedAt,omitempty"`
}

// FactoryTargetWait records a failed check on a round's head that the target
// branch's current head also fails: the item waits on the target, as it waits
// on a need, and starts no round (design D6). Checks names the shared failed
// checks, TargetHead the target commit they were seen on, and Since when the
// wait began.
type FactoryTargetWait struct {
	Checks     []FactoryCheckKey `json:"checks,omitempty"`
	TargetHead string            `json:"targetHead,omitempty"`
	Since      time.Time         `json:"since"`
}

type FactoryRound struct {
	Number            int            `json:"number"`
	ApprovalRevision  uint64         `json:"approvalRevision"`
	ImplementEffectID string         `json:"implementEffectId"`
	BaseSHA           string         `json:"baseSha"`
	HeadSHA           string         `json:"headSha"`
	TreeSHA           string         `json:"treeSha"`
	CI                *FactoryCI     `json:"ci"`
	Implementation    *FactoryReport `json:"implementation"`
	Review            *FactoryReport `json:"review"`
	StartedAt         time.Time      `json:"startedAt"`
	FinishedAt        time.Time      `json:"finishedAt"`
	// CarriedReviewFrom is the head whose review this round carries: a restack
	// that rebased the same patch ids onto a new base keeps the review it
	// already had, and this names the head that review saw (queue spec §4.3).
	// It is empty for every round that was reviewed on its own head, so a
	// round journalled before carrying existed replays unchanged.
	CarriedReviewFrom string `json:"carriedReviewFrom,omitempty"`
	// Acceptance is the person's acceptance of this round's known findings,
	// when they gave one: the decision it answered, the head it accepted, the
	// reason and a copy of the review's findings at that head. A restack that
	// carries the review carries the acceptance with it; any other new head
	// drops it. It is omitted when there is none, and appended last, so a
	// round journalled before acceptance existed replays unchanged.
	Acceptance *FactoryAcceptance `json:"acceptance,omitempty"`
	// PrePush is the pre-push check this round's latest publish ran, when the
	// project configured one: the command, how long it took, whether it passed
	// and how many times in a row it has failed on this round. It is omitted
	// when no check ran, so a round journalled before it existed replays
	// unchanged and the item's timeline can say what the check cost (C4).
	PrePush *FactoryPrePush `json:"prePush,omitempty"`
	// Causes names every reason this round exists, from the closed vocabulary
	// above, and it is appended last for the same reason: a round journalled
	// before causes existed carries none and replays unchanged. A round with no
	// causes is one nobody derived, so it spends the allowance as rounds always
	// did (design D1).
	Causes []string `json:"causes,omitempty"`
	// Flaky records the checks whose failure a re-run cleared, with the failed
	// run's link, and Reruns records the failed checks already re-run once on
	// this head so a second failure is sent back rather than re-run again. Both
	// are appended last and omitted when empty, so a round journalled before
	// them replays unchanged (design D6).
	Flaky  []FactoryFlakyCheck `json:"flaky,omitempty"`
	Reruns []FactoryCheckRerun `json:"reruns,omitempty"`
	// TargetWait records that this round's failed check is also failing on the
	// target branch's current head: the item waits on the target rather than
	// starting a round (design D6). It is omitted when there is no wait, so a
	// round journalled before the wait existed replays unchanged.
	TargetWait *FactoryTargetWait `json:"targetWait,omitempty"`
	// OCRRun is this round's bounded shadow OCR evidence (factory OCR D3, D4).
	// It is omitted when no run was attempted, so a round journalled before it
	// existed replays unchanged.
	OCRRun *FactoryOCRRun `json:"ocrRun,omitempty"`
	// TargetHead is the target branch's head the factory read when it confirmed
	// this round's failed checks, recorded so a repair and the round's cost can
	// say whether the failing checks ran against the target as it is now (design
	// D6, fresh-ci-run). It is omitted when no read was made, so a round
	// journalled before it existed replays unchanged.
	TargetHead string `json:"targetHead,omitempty"`
	// StepCommits is the plan steps the branch's commits name at the end of the
	// turn.
	StepCommits []FactoryStepCommit `json:"stepCommits,omitempty"`
	// FreshRuns are the checks this round already asked a fresh run for. The
	// same check failing again is the work's own failure, however far the
	// target branch has moved since.
	FreshRuns []FactoryCheckKey `json:"freshRuns,omitempty"`
	// FreshRunFrom is the head a fresh run was asked for while the head it
	// makes has not appeared. The head adopted in its place keeps FreshRuns.
	FreshRunFrom string `json:"freshRunFrom,omitempty"`
	// PlanEvidence is what the factory saw of this round's head against its plan.
	PlanEvidence *FactoryPlanEvidence `json:"planEvidence,omitempty"`
	// ReviewSkip records that this round's review was skipped at one head.
	ReviewSkip *FactoryReviewSkip `json:"reviewSkip,omitempty"`
}

// FactoryOCRCoverage is the bounded coverage of one OCR run: counts and
// bounded path/item samples, with excluded paths kept separate.
type FactoryOCRCoverage struct {
	Selected       int                    `json:"selected"`
	Completed      int                    `json:"completed,omitempty"`
	Reused         int                    `json:"reused,omitempty"`
	Failed         int                    `json:"failed,omitempty"`
	Waived         int                    `json:"waived,omitempty"`
	Excluded       int                    `json:"excluded,omitempty"`
	CompletedPaths []string               `json:"completedPaths,omitempty"`
	FailedItems    []FactoryOCRFailedItem `json:"failedItems,omitempty"`
	ExcludedPaths  []string               `json:"excludedPaths,omitempty"`
}

// FactoryOCRFailedItem is one bounded sample of a failed coverage item.
type FactoryOCRFailedItem struct {
	Path           string `json:"path,omitempty"`
	Classification string `json:"classification,omitempty"`
	Reason         string `json:"reason,omitempty"`
}

// FactoryOCRUsage is the actual token usage one OCR run reported.
type FactoryOCRUsage struct {
	InputTokens      int64 `json:"inputTokens,omitempty"`
	OutputTokens     int64 `json:"outputTokens,omitempty"`
	TotalTokens      int64 `json:"totalTokens,omitempty"`
	CacheReadTokens  int64 `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens int64 `json:"cacheWriteTokens,omitempty"`
	BudgetExceeded   bool  `json:"budgetExceeded,omitempty"`
}

// FactoryOCRFinding is one bounded, sanitized OCR finding (factory OCR D3): a
// run-local id, the original severity (unknown kept explicit), category, a
// relative path, an optional line range and its explanation.
type FactoryOCRFinding struct {
	ID          string `json:"id,omitempty"`
	Severity    string `json:"severity"`
	Category    string `json:"category,omitempty"`
	Path        string `json:"path,omitempty"`
	StartLine   int    `json:"startLine,omitempty"`
	EndLine     int    `json:"endLine,omitempty"`
	Explanation string `json:"explanation,omitempty"`
}

// FactoryOCRRun is one round's bounded shadow OCR evidence (factory OCR D3,
// D4). It is keyed by the review effect that requested it, the approval
// revision, the approved base and head, and the frozen profile digest. State
// "running" is transient: a run interrupted before its terminal result is
// recovered as "unavailable" and never fabricated as clean.
type FactoryOCRRun struct {
	EffectID         string              `json:"effectId"`
	ApprovalRevision uint64              `json:"approvalRevision"`
	BaseSHA          string              `json:"baseSha"`
	HeadSHA          string              `json:"headSha"`
	Profile          string              `json:"profile,omitempty"`
	Digest           string              `json:"digest,omitempty"`
	State            string              `json:"state"`
	ReasonCode       string              `json:"reasonCode,omitempty"`
	RunID            string              `json:"runId,omitempty"`
	EngineVersion    string              `json:"engineVersion,omitempty"`
	Provider         string              `json:"provider,omitempty"`
	Model            string              `json:"model,omitempty"`
	SessionID        string              `json:"ocrSessionId,omitempty"`
	Coverage         *FactoryOCRCoverage `json:"coverage,omitempty"`
	ElapsedMS        int64               `json:"elapsedMs,omitempty"`
	Usage            *FactoryOCRUsage    `json:"usage,omitempty"`
	Findings         []FactoryOCRFinding `json:"findings,omitempty"`
	Truncated        bool                `json:"truncated,omitempty"`
	// OCRBaseSHA and OCRHeadSHA are the range the OCR run reviewed when it
	// differs from the approved range (factory OCR D6): a repair round reviews
	// from the previous complete review head of the same approval, only when
	// that head is an ancestor of HeadSHA. They are omitted when the run
	// reviewed the approved range, so a run journalled before them replays
	// unchanged.
	OCRBaseSHA string `json:"ocrBaseSha,omitempty"`
	OCRHeadSHA string `json:"ocrHeadSha,omitempty"`
	// Comparison is the bounded comparison of this session with the previous
	// compatible retained session (factory OCR D6). It is evidence only: it
	// never changes the report, the repair gate, convergence or acceptance.
	// It is omitted when no comparison was recorded, so a run journalled
	// before it existed replays unchanged.
	Comparison *FactoryOCRComparison `json:"comparison,omitempty"`
}

// FactoryOCRComparisonFinding is one bounded finding of the comparison: a
// repository-relative path, its category and severity (unknown kept explicit),
// an optional line range and its bounded explanation.
type FactoryOCRComparisonFinding struct {
	Path        string `json:"path,omitempty"`
	Category    string `json:"category,omitempty"`
	Severity    string `json:"severity,omitempty"`
	StartLine   int    `json:"startLine,omitempty"`
	EndLine     int    `json:"endLine,omitempty"`
	Explanation string `json:"explanation,omitempty"`
}

// FactoryOCRComparison is the bounded comparison of two compatible OCR
// sessions: both session identities and the four advisory categories. Resolved
// is present only when the run's actual reviewed coverage proves the earlier
// findings were re-checked; otherwise those findings are NotReviewed or the
// comparison is unavailable.
type FactoryOCRComparison struct {
	State           string                        `json:"state"`
	ReasonCode      string                        `json:"reasonCode,omitempty"`
	BeforeSessionID string                        `json:"beforeSessionId,omitempty"`
	AfterSessionID  string                        `json:"afterSessionId,omitempty"`
	New             []FactoryOCRComparisonFinding `json:"new,omitempty"`
	Persisting      []FactoryOCRComparisonFinding `json:"persisting,omitempty"`
	Resolved        []FactoryOCRComparisonFinding `json:"resolved,omitempty"`
	NotReviewed     []FactoryOCRComparisonFinding `json:"notReviewed,omitempty"`
}

// FactoryDelegatedTurn is one worker turn's delegated child work: the children
// the turn launched, and how far they have been proven. It is journalled beside
// the effect that dispatched the turn, so the item keeps the effect and the
// candidate identity it was dispatched with until its children are settled.
// The waiting state is not an outcome: the report the turn wrote before those
// children settled is early, and is never the effect's result.
type FactoryDelegatedTurn struct {
	EffectID       string  `json:"effectId"`
	WorkerID       string  `json:"workerId"`
	SessionID      string  `json:"sessionId"`
	ParentTurnID   string  `json:"parentTurnId"`
	ChildIDs       []int64 `json:"childIds"`
	ContinuationID string  `json:"continuationId,omitempty"`
	State          string  `json:"state"` // waiting, prepared, dispatched, settled, uncertain
}

// FactoryPublishPreparation is the immutable Git evidence recorded before
// recovering a detached publish changes the checkout or the remote.
type FactoryPublishPreparation struct {
	Candidate      string `json:"candidate"`
	CandidateTree  string `json:"candidateTree"`
	ExpectedRemote string `json:"expectedRemote"`
	Target         string `json:"target"`
	TargetTree     string `json:"targetTree"`
}

type FactoryEffect struct {
	// Outcome retains accepted stop reasons and confirmed adapter evidence.
	Outcome          *FactoryOutcome `json:"outcome"`
	ID               string          `json:"id"`
	Kind             string          `json:"kind"`
	Status           string          `json:"status"`
	WorkerRole       string          `json:"workerRole"`
	Round            int             `json:"round"`
	ApprovalRevision uint64          `json:"approvalRevision"`
	Worker           *FactoryWorker  `json:"worker"`
	ExpectedHead     string          `json:"expectedHead"`
	ExpectedBase     string          `json:"expectedBase"`
	CreatedAt        time.Time       `json:"createdAt"`
	// TurnID names the worker turn this effect dispatched, read from
	// session/turn right after the prompt was admitted. A daemon that reattaches
	// after a restart asks the agent for this turn: a step whose turn is still
	// running stays in flight, and one whose turn finished is collected from the
	// transcript instead of raising the recovery decision (fast restart, R2
	// decision 5 and 6). It is empty for an effect that started no turn, and
	// omitted then, so a record journalled before it existed keeps its bytes.
	TurnID             string                     `json:"turnId,omitempty"`
	PublishPreparation *FactoryPublishPreparation `json:"publishPreparation,omitempty"`
	// PreTurn is what the dispatcher read from the stack before the prompt: the
	// last assistant message's identity and the stack's length then. Collecting
	// a finished turn resolves its report from the same "new final message since
	// before" that Execute read, so both reach the same outcome.
	PreTurn *FactoryPreTurn `json:"preTurn,omitempty"`
	// Delegated is the turn's launched child work while it is not proven
	// settled, and the waiting state Studio shows beside the effect's status.
	// It is omitted when nil, so a record journalled before delegated turns
	// existed keeps its bytes.
	Delegated *FactoryDelegatedTurn `json:"delegated,omitempty"`
	// ResumeTo is the step a parked worker resumes into: the effect kind the
	// item's next step would have been had the decision it waited on been
	// resolved. It is empty on every other effect, and omitted then, so a
	// record journalled before it existed keeps its bytes.
	ResumeTo string `json:"resumeTo,omitempty"`
	// BootID is the process generation that dispatched this effect, recorded as
	// the effect is sent. It is the factory's proof that a restart, and not the
	// step itself, left the effect in flight: an effect whose BootID differs
	// from the running daemon's boot was dispatched by a process that is gone
	// (design D1). It is empty on an effect that was never dispatched, and
	// omitted then, so a record journalled before it existed keeps its bytes.
	BootID string `json:"bootId,omitempty"`
	// YieldRequested is the operator's request, recorded before the turn is
	// paused, that this running worker turn yield at a safe point instead of
	// being waited for (fast restart 5, R5). It is set only on a dispatched
	// implement or review turn while a drain asked for a yield, and it is what
	// turns that turn's `cancelled` ending into `yielded` instead of a failure.
	YieldRequested bool `json:"yieldRequested,omitempty"`
	// DirectCIRepair is the evidence a direct CI repair was routed on: a
	// required check run failed with a clear Go test failure on the source
	// head, so the implementer repairs it before a reviewer is spawned (direct
	// CI repair D2). It is set on the dedicated repair resume and on the
	// implementation effect that consumes the shortcut, and omitted otherwise,
	// so a record journalled before it existed keeps its bytes.
	DirectCIRepair *FactoryDirectCIRepair `json:"directCiRepair,omitempty"`
	// PoolRoute is the route the host controller selected for this implementer
	// turn from the approval's frozen implementer pool (factory provider pools
	// design). It is recorded in the same append that dispatches the turn, so a
	// restart recovers the same reservation and asks the agent for the turn on
	// the same route; the reservation is released only when the turn settles.
	// It is absent for a turn outside a pool and for an older effect, which
	// keeps its bytes.
	PoolRoute *FactoryProviderPoolRoute `json:"poolRoute,omitempty"`
	// PoolReason says why PoolRoute was chosen, in words a person reads
	// (background lanes D4). It is recorded in the same append as PoolRoute,
	// and omitted for a turn outside a pool and for an older effect.
	PoolReason string `json:"poolReason,omitempty"`
	// StallRetries counts how many times this effect has been re-dispatched
	// after its model provider's stream stalled, and StallCause is the
	// transport cause that stalled it last. Both are journalled with the
	// effect, so the retry budget is bounded and survives a daemon restart.
	// They are omitted when zero and empty, so a record journalled before
	// them keeps its bytes.
	StallRetries int    `json:"stallRetries,omitempty"`
	StallCause   string `json:"stallCause,omitempty"`
	// Checkpoint is the head of the WIP ref a stalled implementer turn's
	// uncommitted worktree was committed to before the retry, or "" when
	// nothing was checkpointed. It is journalled on the effect, never a
	// recorded head, PR or round head, and omitted when empty, so a record
	// journalled before it keeps its bytes.
	Checkpoint string `json:"checkpoint,omitempty"`
	// FailureCode is the machine-readable reason a worker effect's result was
	// refused, in the closed vocabulary below: review_checkout_changed for a
	// review whose checkout head moved off the head the effect was dispatched
	// for, and outcome_unconfirmed for an outcome the bridge could not confirm
	// (factory stop recovery R3, D3). It is optional and omitted when empty,
	// so a record journalled before it existed keeps its bytes and a client
	// falls back to the decision's own prose.
	FailureCode string `json:"failureCode,omitempty"`
	// Comment is the person's words a `close_pr` effect writes on the pull
	// request before closing it (factory pause and close D3). Every other kind
	// leaves it empty, so an earlier record keeps its bytes.
	Comment string `json:"comment,omitempty"`
}

// FactoryDirectCIRepair is the compact evidence a direct CI repair carries: the
// round, approval revision and head the failure was observed on, and the bounded
// failed checks with their parsed Go package/test identifiers (direct CI repair
// D1, D2). It is the only record of the failure that reaches the repair prompt;
// the raw log tail never does.
type FactoryDirectCIRepair struct {
	SourceRound      int                          `json:"sourceRound"`
	ApprovalRevision uint64                       `json:"approvalRevision"`
	SourceHead       string                       `json:"sourceHead"`
	Checks           []FactoryDirectCIRepairCheck `json:"checks"`
	// Truncated says the retained log carried more pairs than the bounded
	// payload keeps, so a rendered summary can mark the cut.
	Truncated bool `json:"truncated,omitempty"`
}

// FactoryDirectCIRepairCheck is one failed required check a direct CI repair
// answers: its exact approved key, the forge's run ID, the check's safe link
// when it has one, and the bounded package/test pairs parsed from its log.
type FactoryDirectCIRepairCheck struct {
	Key   FactoryCheckKey             `json:"key"`
	RunID string                      `json:"runId"`
	URL   string                      `json:"url,omitempty"`
	Pairs []FactoryDirectCIRepairPair `json:"pairs"`
}

// FactoryDirectCIRepairPair is one parsed Go package/test failure identifier.
type FactoryDirectCIRepairPair struct {
	Package string `json:"package"`
	Test    string `json:"test"`
}

// FactoryPreTurn is the pre-turn state a worker effect recorded before its
// prompt: the identity of the last assistant message the transcript held, how
// many nodes the stack had, and the subagent children it already showed. A turn
// collected after a restart resolves its report against these, exactly as the
// turn's own dispatcher did — including telling a child the turn launched from
// one an earlier turn had already accounted for.
type FactoryPreTurn struct {
	OldFinalID string  `json:"oldFinalId,omitempty"`
	StackIndex int     `json:"stackIndex,omitempty"`
	Children   []int64 `json:"children,omitempty"`
}

type FactoryOutcome struct {
	EffectID   string `json:"effectId"`
	StopReason string `json:"stopReason"`
	Error      string `json:"error"`
	// Output is a failed pre-push check's last 64 KiB of output, cut the way a
	// check log is. It is set only on a `prepush_failed` stop, and omitted
	// otherwise, so every other outcome keeps the bytes it always wrote.
	Output string `json:"output,omitempty"`
	// PrePush is the pre-push check this effect ran, when the project named
	// one: the command, how long it took and whether it passed. The controller
	// copies it onto the round, where the item's activity and timeline read it.
	// It is omitted when no check ran.
	PrePush *FactoryPrePush `json:"prePush,omitempty"`
	// PublishRewind is the refusal of a publication that would rewind the
	// delivery branch: the checkout's head is an ancestor of the branch's head,
	// so nothing was pushed and the outcome is a definite failure. The
	// implementer's prompt names both heads so it can catch its checkout up.
	// It is omitted on every other outcome, so a record journalled before it
	// existed keeps its bytes.
	PublishRewind *FactoryPublishRewind `json:"publishRewind,omitempty"`
	HeadSHA       string                `json:"headSha"`
	TreeSHA       string                `json:"treeSha"`
	BaseSHA       string                `json:"baseSha"`
	Worker        *FactoryWorker        `json:"worker"`
	PR            *FactoryPR            `json:"pr"`
	Report        *FactoryReport        `json:"report"`
	Confirmed     bool                  `json:"confirmed"`
	// Delegated is the waiting turn a worker effect hands back instead of a
	// result: the turn launched children it did not prove settled, so the report
	// it wrote before they settled is early and is never applied. It is omitted
	// when nil, so a completed outcome keeps the bytes it always wrote.
	Delegated *FactoryDelegatedTurn `json:"delegated,omitempty"`
	// ChangedPaths is the paths a repair changed, repository-relative, between
	// the head the item's previous complete review under this approval saw and
	// the head this review read. A completed review carries it so the
	// controller can tell a finding the repair answered from one it did not.
	// It is omitted when there is no previous review and when the diff could
	// not be computed — a head a restack removed, or a git error — because a
	// missing list means "no cap": the reviewer's severities stand as given.
	ChangedPaths []string `json:"changedPaths,omitempty"`
	// Continuation is the iteration this result was produced for. It is a
	// bridge-internal carrier and never crosses the wire: the delegated turn
	// beside the effect is what persists, and a recovered outcome is proved
	// from the session's own transcript instead.
	Continuation string `json:"-"`
	// StackConflict is the heads a stack or restack could not merge into one
	// base. A bridge-internal carrier, never on the wire: the controller reads
	// it to name the conflicting needs by title when it raises the decision.
	StackConflict []string `json:"-"`
	// ReviewerDirtyPaths is the paths a review's own checks left changed in the
	// reviewer's checkout, which the bridge reset to the reviewed head before
	// the reviewer was parked (design D4). A bridge-internal carrier, never on
	// the wire: the controller journals the event from it, and the line the
	// review's summary carries is already inside the report.
	ReviewerDirtyPaths []string `json:"-"`
	// Reruns is what a re-run effect did for each failed check it answered: the
	// failed check's identity and link, and whether the forge could re-run it. A
	// bridge-internal carrier, never on the wire: the controller copies it onto
	// the round (design D6).
	Reruns []FactoryCheckRerun `json:"-"`
	// FreshRunPending says a fresh run was accepted and its head has not
	// appeared yet. It is a bridge-internal carrier like Reruns, never on the
	// wire: the controller copies what it records onto the round.
	FreshRunPending bool `json:"-"`
	// Verification is what an acceptance verification effect recorded for the
	// approved criteria (design D4). It is carried from a completed effect onto
	// the item, appended last and omitted otherwise, so every other outcome
	// keeps the bytes it always wrote.
	Verification []FactoryCriterionEvidence `json:"verification,omitempty"`
	// StepCommits is the plan steps the branch's commits name at the end of the turn.
	StepCommits []FactoryStepCommit `json:"stepCommits,omitempty"`
	// FailureCode is the machine-readable reason a worker effect's result was
	// refused (factory stop recovery R3, D3). A bridge-internal carrier, never
	// on the wire: CompleteFactoryEffect copies it onto the effect's own
	// FailureCode.
	FailureCode string `json:"-"`
	// ReportEvent is the report_model history message when a later approved
	// model wrote this report, or "" when the first choice did. A
	// bridge-internal carrier, never on the wire.
	ReportEvent string `json:"-"`
	// PlanEvidence is the plan evidence taken before a publish or an update,
	// copied onto the round where it names the round's head.
	PlanEvidence *FactoryPlanEvidence `json:"planEvidence,omitempty"`
}

// FactoryPublishRewind is a publication the bridge refused because the
// checkout's head is an ancestor of the delivery branch's head: publishing it
// would move the branch backwards and discard the remote's commits. Nothing was
// pushed. Remote is the head the delivery branch stood on and Head the
// checkout's head that is its ancestor.
type FactoryPublishRewind struct {
	Remote string `json:"remote"`
	Head   string `json:"head"`
}

// FactoryDecision is the question a work item stops on: its kind, the words a
// person reads, and the effect it is about. The item is needs_input while one
// is set, and a client answers it with a command naming ID.
//
// Kind is one of the kinds the bridge raises, and it is a plain string rather
// than a named type because the controller raises them from its own code and
// a client must render one it does not know:
//
//   - question, worker_failed, recovery, invalid_result and exhausted: the run
//     stopped and needs a person to decide what happens next;
//   - no_progress: a repair did not change the tracked tree, so another round
//     would review the same patch again;
//   - not_converging: the review's findings were not answered by the rounds
//     spent on them and the allowance is not what is missing, so a person
//     either accepts the known findings or stops the item (C3);
//   - conflict, need_failed, need_conflict, ci_wait, ci_unavailable and
//     retarget_unavailable: the item's pull request, its needs, its checks or
//     its delivery target need a person;
//   - repeated_failure: the step the factory was about to send failed the same
//     way three times in a row, so a person either sends it again or stops the
//     item (journal-size design J3);
//   - delivery_decision: a run that was still going when its delivery pull
//     request merged, where the factory's own Complete and merge did not make
//     the merge, and a person decides what the run does next. A merge the
//     person's Complete and merge made finishes the run instead, and raises
//     nothing.
//
// An acceptance answers the kinds that raise known findings — no_progress and
// not_converging — and is recorded on the round it answers
// (FactoryRound.Acceptance) rather than in the decision itself.
type FactoryDecision struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Question string `json:"question"`
	Reason   string `json:"reason"`
	EffectID string `json:"effectId"`
	// NeedID names the need a `need_failed` decision is about: the item a
	// `drop_need` command takes. It is structured rather than read out of
	// Reason, so a client does not parse prose to find it. It is optional and
	// empty for every other kind, so a decision journalled before it existed
	// replays unchanged, and a reader that meets one falls back to Reason.
	NeedID string `json:"needId,omitempty"`
	// NeedIDs names every need a `need_conflict` decision is about, so the
	// bridge accepts `drop_need` for any of them. A decision of another kind,
	// or one journalled before this field existed, carries none.
	NeedIDs   []string  `json:"needIds,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	// Choices is the asking report's choice list, copied here for a `question`
	// decision (design C3). It is empty for every other kind, and for every
	// decision journalled before it existed, so replay is unchanged and a
	// reader that meets none draws the free reply alone.
	Choices []FactoryChoice `json:"choices,omitempty"`
	// PersonOnly is the asking report's own flag, copied here with the choices:
	// true means only a person can decide, so the factory never answers this
	// question with a recommendation of its own. It is absent on every other
	// kind, and on every decision journalled before it existed, so replay is
	// unchanged and an absent flag reads as "the factory may answer it".
	PersonOnly bool `json:"personOnly,omitempty"`
	// WorkerRequest names the pending mid-turn question a factory worker's
	// agent parked, when the decision was raised to surface it (factory worker
	// questions D3). Answering the decision resolves that request instead of
	// starting a new turn. It is absent on every other kind, and on every
	// decision journalled before it existed, so replay is unchanged.
	WorkerRequest *FactoryWorkerRequest `json:"workerRequest,omitempty"`
}

// FactoryWorkerRequest names one pending mid-turn question a factory worker's
// agent parked: the session that issued the request and the question's id, so
// answering the item's decision resolves that request and no other.
type FactoryWorkerRequest struct {
	SessionID  string `json:"sessionId"`
	QuestionID string `json:"questionId"`
}

// FactoryProvenance attributes one journaled factory mutation to the MCP
// client that caused it. It is optional: an entry written before provenance
// existed still replays, and an ordinary Studio mutation records none.
//
// Action is the capability the mutation was admitted under, RequestID is the
// client's own request identity (the journal's is namespaced), and Authority
// is the grant's approvalAuthority or the answer mode the client claimed. It
// records what the server accepted, which for a user-directed action is a
// client assertion rather than a verified human instruction.
type FactoryProvenance struct {
	ClientID   string `json:"clientId"`
	ProjectID  string `json:"projectId"`
	Action     string `json:"action"`
	RequestID  string `json:"requestId"`
	Authority  string `json:"authority,omitempty"`
	DecisionID string `json:"decisionId,omitempty"`
	// The authenticated built-in principal, when the mutation came from a
	// session association rather than an MCP client. Every field is optional
	// and appended last, so a record written before session principals existed
	// — and a client's own provenance — marshals byte for byte as it always
	// did. AuthorityOrigin says where Authority came from; it is never claimed
	// by a caller.
	InstanceID      string `json:"instanceId,omitempty"`
	SessionID       string `json:"sessionId,omitempty"`
	WorkerID        string `json:"workerId,omitempty"`
	Role            string `json:"role,omitempty"`
	AuthorityOrigin string `json:"authorityOrigin,omitempty"`
	// Actor is who made the request (who-did-what D3): the person the operator's
	// proxy named, the socket's owner, an MCP client, a session, or an
	// unidentified caller. It is nil on an entry written before actors existed,
	// and on one written by a path that records no actor, so those bytes are
	// unchanged.
	Actor *Actor `json:"actor,omitempty"`
	// ThreadID is the Marshal thread whose session made the mutation, when one
	// did. It is appended last so an entry written before threads existed
	// marshals byte for byte as it always did.
	ThreadID string `json:"threadId,omitempty"`
}

type FactoryEvent struct {
	Sequence uint64    `json:"sequence"`
	At       time.Time `json:"at"`
	Kind     string    `json:"kind"`
	Message  string    `json:"message"`
	EffectID string    `json:"effectId"`
	// Provenance is absent from every entry the Studio surfaces write, and
	// from every record journalled before it existed, so those bytes are
	// unchanged.
	Provenance *FactoryProvenance `json:"provenance,omitempty"`
	// TargetSHA is the target branch commit a recorded conflict merges, when a
	// conflict is journalled while a review or check result is still in flight
	// and no resume effect carries it yet (design D3, D4). It is omitted when
	// empty, so every earlier record keeps its bytes.
	TargetSHA string `json:"targetSha,omitempty"`
	// HostLoss is the record a `host_lost` history event carries: the host
	// the home recorded lost, its workers recorded lost with the reason, and
	// what was unpublished (multi-host factory design H7, decision 3). It is
	// omitted on every other event, so an earlier record keeps its bytes.
	HostLoss *FactoryHostLoss `json:"hostLoss,omitempty"`
	// Auto marks an event the factory journalled on a person's behalf — a
	// check, retry or settlement — or an entry the factory wrote on its own,
	// without a person: an escalation grant or fallback (factory auto-settle).
	// Omitted when false, so every earlier record keeps its bytes.
	Auto bool `json:"auto,omitempty"`
}

// FactoryUnpublished is what a lost host had produced and the home had not
// published: the last result a worker produced, if any, against the head the
// home had published (multi-host factory design H7, decision 3).
type FactoryUnpublished struct {
	Worker    *FactoryWorker `json:"worker,omitempty"`
	HeadSHA   string         `json:"headSha,omitempty"`
	TreeSHA   string         `json:"treeSha,omitempty"`
	Published string         `json:"published,omitempty"`
}

// FactoryHostLoss is the record a `host_lost` history event carries (multi-host
// factory design H7, decision 3): the host the home recorded lost, its instance
// identity, the loss's key, the reason, the item's workers on that host now
// lost, and what was unpublished. A returning host's release is keyed by Key
// (decision 4).
type FactoryHostLoss struct {
	Host        string              `json:"host"`
	InstanceID  string              `json:"instanceId,omitempty"`
	Key         string              `json:"key"`
	Reason      string              `json:"reason,omitempty"`
	Workers     []FactoryWorker     `json:"workers,omitempty"`
	Unpublished *FactoryUnpublished `json:"unpublished,omitempty"`
	// Revoked is true when a revoked grant made the loss: the host has
	// already stopped the workers, so no release is sent when it answers
	// (multi-host factory design H7, decision 6). It is omitted after the
	// grace.
	Revoked bool `json:"revoked,omitempty"`
}

// FactorySubmissionRef is the submission a work item came from: the identity a
// client's call names, and the item's place in that call's list. It is what
// groups a feature's plans so a surface can show, order and approve them
// together, and Position — from 1 — is what that order is read from.
//
// It is optional on the item: a draft created one at a time, and an item
// journalled before submissions existed, carries none.
type FactorySubmissionRef struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Position int    `json:"position"` // from 1
	Size     int    `json:"size"`
}

// FactoryStack is the base a work item starts on and the branch its delivery
// pull request is based on (queue spec §4.2), for an item that needs other
// work. It is fixed once, before the item's first spawn, and every later
// decision — which need's branch the pull request merges into, and what a
// restack is measured against — reads it instead of re-deriving it.
//
// Kind is one of need, integration or target: one unmerged need's ready head,
// a merge commit of several needs' heads, or the target branch itself when
// every need has merged. HeadSHA on each need is the head the base was made
// from, which is what a moved need is compared against.
type FactoryStack struct {
	BaseBranch string             `json:"baseBranch"`
	Kind       string             `json:"kind"` // need | integration | target
	Needs      []FactoryStackNeed `json:"needs"`
	State      string             `json:"state"` // stacked | restacking | waiting
}

// FactoryStackNeed is one need's contribution to the base: the item, the head
// it contributed, and whether it was already merged when the base was made.
type FactoryStackNeed struct {
	ItemID  string `json:"itemId"`
	HeadSHA string `json:"headSha"` // the need's head the base was made from
	Merged  bool   `json:"merged,omitempty"`
}

type FactoryItem struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// State is where the item is. `discarded` is the one terminal state a
	// draft reaches without ever running: the item was thrown away before it
	// was approved. It is readable by its id, so links and replays still
	// resolve, but it is in no list, no queue and no Floor grouping. It is
	// deliberately not `closed`, which means its pull request closed or
	// merged and carries the delivery evidence that implies.
	State       string `json:"state"`
	Stage       string `json:"stage"`
	RepoID      string `json:"repoId"`
	ProjectRoot string `json:"projectRoot"`
	HostID      string `json:"hostId"`
	// Placement is the host the home placed the item on at its first spawn
	// (multi-host factory design H5, decision 3): the host's instance
	// identity, the host name it is reached by, and when the home placed it.
	// Every later effect for the item goes to that host. It is omitted when
	// empty, so an item journalled before placement existed replays
	// unchanged.
	Placement *FactoryPlacement `json:"placement,omitempty"`
	// Hold is the owner-record while one person or agent has this item. It is
	// optional, so an item journalled before holds existed replays unchanged.
	Hold      *FactoryItemHold  `json:"hold,omitempty"`
	Branch    string            `json:"branch"`
	BaseSHA   string            `json:"baseSha"`
	Version   uint64            `json:"version"`
	Draft     FactoryCreate     `json:"draft"`
	Approvals []FactoryApproval `json:"approvals"`
	// Proposals is the append-only history of plan/specification revisions
	// proposed against this item. It is optional, so an item journalled
	// before proposals existed replays unchanged.
	Proposals []FactoryRevisionProposal `json:"proposals,omitempty"`
	Grants    []FactoryGrant            `json:"grants"`
	Rounds    []FactoryRound            `json:"rounds"`
	Workers   []FactoryWorker           `json:"workers"`
	PRs       []FactoryPR               `json:"prs"`
	Effects   []FactoryEffect           `json:"effects"`
	Decision  *FactoryDecision          `json:"decision"`
	History   []FactoryEvent            `json:"history"`
	// Completion is the durable business completion status, which is
	// independent of State: the work counts as done as far as the user is
	// concerned, whatever the run happens to be doing. It is optional, so an
	// item journalled before completion existed replays unchanged, and a nil
	// record (or one whose status is empty) is open.
	Completion *FactoryCompletion `json:"completion,omitempty"`
	// Delivery records the choice the person made once the run's delivery pull
	// request merged: the run ends, continues in a new pull request, or hands
	// over to a new item. It is optional, so an item journalled before the
	// choice existed replays unchanged.
	Delivery   *FactoryDeliveryRecord `json:"delivery,omitempty"`
	CreatedAt  time.Time              `json:"createdAt"`
	ApprovedAt time.Time              `json:"approvedAt"`
	UpdatedAt  time.Time              `json:"updatedAt"`
	// Rank places the item in its host's queue: a fractional-index string that
	// sorts bytewise, so a move rewrites the one item that moved. An item
	// without one sorts after every ranked item by ApprovedAt and id, which is
	// the order a journal written before ranks existed replays in.
	Rank string `json:"rank,omitempty"`
	// Needs and NotAlongside are the queue's edges, kept on the item because it
	// is the item the scheduler reads; BacklogEntryID names the backlog entry a
	// submission came from. All three are optional, so an item journalled
	// before they existed replays unchanged.
	Needs          []string `json:"needs,omitempty"`
	NotAlongside   []string `json:"notAlongside,omitempty"`
	BacklogEntryID string   `json:"backlogEntryId,omitempty"`
	// Submission names the submission this item was created by and its place
	// in it. It is optional, so an item created one at a time — and one
	// journalled before submissions existed — replays unchanged.
	Submission *FactorySubmissionRef `json:"submission,omitempty"`
	// Stack is the base this item started on, when it needs other work: the
	// branch its delivery pull request is based on and the heads the base was
	// made from (queue spec §4.2). It is optional, so an item journalled before
	// stacks existed replays unchanged, and an item with no needs never
	// carries one.
	Stack *FactoryStack `json:"stack,omitempty"`
	// Priority is the tier the item was authored or set at: urgent, high,
	// normal or low. It is optional, so an item journalled before priorities
	// existed replays byte-for-byte unchanged, and "" means normal. It is the
	// item's own priority: the effective one a scheduler uses is derived from
	// the whole journal on every read (factory queue priority design D2), never
	// stored here.
	Priority string `json:"priority,omitempty"`
	// LeftForPerson is what the item's workers could not do and left for a
	// person, gathered from their reports so no step is forgotten after the
	// merge (design D4): a push, a token, a machine, a live service. Each entry
	// is the step and what it needs, in the worker's own words. A later round
	// that reports the steps still open replaces the list, so one a worker did
	// is dropped, and a round that says nothing leaves it as it was. It is
	// omitted when empty, so an item journalled before it existed replays
	// unchanged.
	LeftForPerson []string `json:"leftForPerson,omitempty"`
	// RoundCauses counts the item's rounds by what each was for, and is set
	// on a summary alone: a whole item carries every round's causes, so a
	// client counts them itself. It is omitted when the item's rounds record
	// no causes, and appended last, so an item journalled before it replays
	// unchanged (design D7).
	RoundCauses *FactoryRoundCauseCounts `json:"roundCauses,omitempty"`
	// Verification is the acceptance evidence the item holds for its approved
	// criteria (design D4), one entry per evaluation. A newer evaluation of the
	// same criterion is appended and the older entries stay as historical
	// evidence, so a stale or interrupted result remains visible while never
	// counting as the current candidate's pass. It is appended last and omitted
	// when empty, so an item journalled before criteria ran keeps its bytes.
	Verification []FactoryCriterionEvidence `json:"verification,omitempty"`
	// ReviewChoice is a person's choice to skip the review if everything passes.
	ReviewChoice *FactoryReviewChoice `json:"reviewChoice,omitempty"`
	// ChecksWaived is the required checks a person let this item go on without,
	// because its forge can never report them. (FactoryItem)
	ChecksWaived []FactoryCheckKey `json:"checksWaived,omitempty"`
	// CrewChoice is which roles of the draft a person chose. (FactoryItem)
	CrewChoice *FactoryCrewChoice `json:"crewChoice,omitempty"`
}

// FactoryPlacement is the host the home placed an item on at its first spawn
// (multi-host factory design H5, decision 3): the host's instance identity,
// the host name it is reached by, and when the home placed it. It is
// journalled once and never moves except by an operator's `move` command
// (design H5, decision 5).
type FactoryPlacement struct {
	InstanceID string    `json:"instanceId"`
	Name       string    `json:"name,omitempty"`
	At         time.Time `json:"at"`
}

// FactoryRoundCauseCounts counts an item's rounds by what each was for, as the
// Studio's round line reads them (design D7): Repairs is the rounds that spend
// the approval's allowance, including a round journalled before causes existed
// (design D1); Merges the current approval's conflict merges (design D3);
// Questions the answered questions; and Resumes the resumes. Each count is
// omitted when zero, so a summary that carries none replays unchanged.
type FactoryRoundCauseCounts struct {
	Repairs   int `json:"repairs,omitempty"`
	Merges    int `json:"merges,omitempty"`
	Questions int `json:"questions,omitempty"`
	Resumes   int `json:"resumes,omitempty"`
}

// FactorySignal is an early warning on an item or a host: severity is
// "info" or "warn".
type FactorySignal struct {
	Kind     string `json:"kind"`
	Text     string `json:"text"`
	Severity string `json:"severity"`
	// The facts Text words, for a client that words them itself. Each is set
	// only on the kind it belongs to, and an older daemon sets none. Role,
	// ElapsedMinutes and UsualMinutes are a slow_turn's: who is running, for
	// how long and how long that usually takes, in whole minutes. Reviews is a
	// finding_repeat's: how many reviews raised it. On a review_escape it is
	// how many reviews the model finished in the window.
	Role           string `json:"role,omitempty"`
	ElapsedMinutes int    `json:"elapsedMinutes,omitempty"`
	UsualMinutes   int    `json:"usualMinutes,omitempty"`
	Reviews        int    `json:"reviews,omitempty"`
	// Model, Escapes and Items are a review_escape's: the reviewer model, how
	// many of its Reviews passed work that then failed a check, and the items
	// those were on, the newest first and three at most.
	Model   string              `json:"model,omitempty"`
	Escapes int                 `json:"escapes,omitempty"`
	Items   []FactorySignalItem `json:"items,omitempty"`
}

// FactorySignalItem is a work item a host signal is about.
type FactorySignalItem struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// FactoryReviewStats is one reviewer model's record over a window.
type FactoryReviewStats struct {
	Model             string  `json:"model"`
	Reviews           int     `json:"reviews"`
	SendBackPerReview float64 `json:"sendBackPerReview"`
	CleanRate         float64 `json:"cleanRate"`
	FixedRate         float64 `json:"fixedRate"`
	CIEscapes         int     `json:"ciEscapes"`
	MedianSeconds     int     `json:"medianSeconds"`
	P90Seconds        int     `json:"p90Seconds"`
}

// FactoryItemSummary is one work item as the list surfaces read it: what
// `GET /api/factory/items?view=summary` answers for each item, in place of the
// whole record `FactoryItem` carries.
//
// The whole record grows with every round, effect and journal entry an item
// accumulates; on a factory that has run for weeks the list was tens of
// megabytes and a phone polled it every five seconds. A summary is bounded:
// its size does not depend on how many rounds the item has run. The Studio
// reads the list as summaries and fetches the full record, by id, when an item
// is opened (`GET /api/factory/items/{id}`, unchanged).
//
// The JSON is a subset of FactoryItem's with the same names, so a client that
// reads a FactoryItem reads a summary, with these differences:
//
//   - Rounds holds the item's latest round only, with its narration and check
//     log tails left out, and RoundCount says how many there are.
//   - Approvals holds the latest approval only, without its plan and spec text.
//     Draft is the draft without its plan and spec text. PlanHead and PlanTasks
//     stand for the plan text that Draft or the latest approval would carry.
//   - Effects holds the effects a list surface reads: the latest, any still
//     prepared or dispatched, each worker's spawn effect, and each worker's
//     latest delegated turn, with their reports left out.
//   - History holds the journal's tail, from the oldest of the markers a list
//     reads (a wait for checks, a conflict) or the last twenty entries, at most
//     two hundred.
//   - Proposals, and every free-text body (spec, plan, narration, finding
//     bodies, log tails), are left out. CrewChoice is left out too: only the
//     item's page reads it. A draft's `brief` is left out as well. Everything
//     else is the item's own.
//
// Which field is here is decided by who reads it. The audit of
// app/lib/src/model/, in the order a reader appears:
//
//   - floor_model.dart (an order's card, its stage strip and its summary line):
//     State, Stage, Title, ProjectRoot, RepoID, Decision, Completion, PRs,
//     Workers, RoundCount and the latest round's CI checks and review (the
//     checks that failed, the findings a repair answers), the approval's or
//     the draft's Config (MaxRounds, TargetBranch), the latest approval's
//     Revision, PlanHead and PlanTasks (the plan stage's line), History
//     (a conflict being repaired, a long checks wait), Priority.
//   - floor_list_model.dart (the Floor's rows, their wait group and their
//     priority): ID, Title, State, Needs, Priority, PRs, Submission, Stack.
//   - dag_model.dart (the stage strip the Floor's card draws): State, Decision,
//     Draft, Rounds (the latest round's CI checks and head, and the count),
//     the latest approval's Revision, Config and plan (through PlanHead and
//     PlanTasks), PRs, Workers.
//   - rack_model.dart (the worker rack): Workers, Effects (a worker's spawn
//     effect for its state, a delegated turn that is waiting), Title,
//     ProjectRoot, PlanTasks (the plan-task count a worker's progress is read
//     against).
//   - queue_model.dart, nav_model.dart, inbox_model.dart (the queue, the
//     project lists and the asks): ID, Title, State, ProjectRoot, RepoID, Rank,
//     Needs, NotAlongside, Submission, Stack, Decision, Completion, UpdatedAt,
//     CreatedAt, ApprovedAt, Version, Priority, PlanHead for a draft's approval
//     ask.
//   - work_item_model.dart (status, stage, the ask an item raises): the fields
//     above, and the latest round's review and CI, the latest effect, the
//     latest approval's Revision, and Priority.
//   - plan_progress.dart (a worker's plan-task progress, read beside its item):
//     PlanHead and PlanTasks, which stand for the plan it counts task headings
//     in.
//   - merge_order.dart (the base a delivery merges into): the latest approval's
//     Config (TargetBranch), PRs.
//   - factory_store.dart (polling, commands, the checks a project editor
//     offers): Version, State, Workers, PRs, Completion, and the latest round's
//     CI checks.
//   - merge_target.dart: Effects' status, Workers, Completion.
//
// A field a list surface starts to read has to be added here on purpose; one
// that only the item page reads (the rounds' history, narration, the plan and
// spec text, the whole journal, proposals) is read from the full record, which
// the Studio fetches when the item is opened.
//
// The summary list leaves out closed and discarded items by default, because
// they are the bulk of a long-running factory and no list surface draws them:
// a closed item that a listed item needs is kept, so the need resolves. Closed
// items are read through the paged request (`state=closed`, newest first). The
// full list (no `view`) stays available: it is what older Studio builds and
// clients that read evidence off the list call, and it is retired only when
// no supported build still sends it.
type FactoryItemSummary struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	State       string `json:"state"`
	Stage       string `json:"stage"`
	RepoID      string `json:"repoId"`
	ProjectRoot string `json:"projectRoot"`
	// HostID is the host the item's work runs on: its placement's host, a
	// pinned approval host, or the local host when it has neither. The
	// journal's legacy HostID field stays as before; this is the one a list
	// reads the host from.
	HostID string `json:"hostId"`
	// Placement is the host the item was placed on at its first spawn, with
	// the host's instance identity and when it was placed (multi-host factory
	// design H5, decision 3). It is absent for an item placed on no host yet,
	// and for a journal written before placement existed.
	Placement *FactoryPlacement `json:"placement,omitempty"`
	// Hold is the owner-record while one person or agent has this item.
	Hold    *FactoryItemHold `json:"hold,omitempty"`
	Branch  string           `json:"branch"`
	BaseSHA string           `json:"baseSha"`
	Version uint64           `json:"version"`
	// Priority is the item's own tier, as FactoryItem carries it: urgent, high,
	// normal or low, and "" for an item authored before priorities existed. A
	// list read can arrive before the status route has answered for the item,
	// and the Floor's rows, the work item's asks and the approve-together sheet
	// fall back to it, so it is the summary's and not only the status's. The
	// effective tier is derived on read and stays on the status.
	Priority string `json:"priority,omitempty"`
	// Draft is the draft without its plan and spec text; PlanHead and PlanTasks
	// stand for the plan.
	Draft FactoryCreate `json:"draft"`
	// Approvals is the latest approval alone, without its plan and spec text.
	Approvals []FactoryApproval `json:"approvals"`
	Grants    []FactoryGrant    `json:"grants"`
	// Rounds is the latest round alone; RoundCount is how many the item has.
	Rounds   []FactoryRound   `json:"rounds"`
	Workers  []FactoryWorker  `json:"workers"`
	PRs      []FactoryPR      `json:"prs"`
	Effects  []FactoryEffect  `json:"effects"`
	Decision *FactoryDecision `json:"decision"`
	History  []FactoryEvent   `json:"history"`
	// Completion and Delivery are the item's own: both are small.
	Completion *FactoryCompletion     `json:"completion,omitempty"`
	Delivery   *FactoryDeliveryRecord `json:"delivery,omitempty"`
	CreatedAt  time.Time              `json:"createdAt"`
	ApprovedAt time.Time              `json:"approvedAt"`
	UpdatedAt  time.Time              `json:"updatedAt"`
	Rank       string                 `json:"rank,omitempty"`
	// The queue's edges and the submission and stack an item belongs to.
	Needs          []string              `json:"needs,omitempty"`
	NotAlongside   []string              `json:"notAlongside,omitempty"`
	BacklogEntryID string                `json:"backlogEntryId,omitempty"`
	Submission     *FactorySubmissionRef `json:"submission,omitempty"`
	Stack          *FactoryStack         `json:"stack,omitempty"`
	// RoundCount is how many rounds the item has run, of which Rounds holds
	// the latest.
	RoundCount int `json:"roundCount"`
	// PlanHead is the first line of the plan that is not a heading, trimmed and
	// cut to 240 characters, and PlanTasks the numbers its `## Task N` headings
	// name, in order and each once. The plan is the latest approval's, else the
	// draft's. They are what a list reads of the plan text.
	PlanHead  string `json:"planHead"`
	PlanTasks []int  `json:"planTasks"`
	// RoundCauses counts the item's rounds by what each was for (design D7):
	// the repairs that spend the allowance, the conflict merges, the answered
	// questions and the resumes. It stands in for the earlier rounds the
	// summary leaves out. It is omitted when the item's rounds record no
	// causes, so a summary the Studio reads as an older bridge's is unchanged.
	RoundCauses *FactoryRoundCauseCounts `json:"roundCauses,omitempty"`
	// BlockedQueuedCount is how many distinct queued items transitively need
	// this item (blast radius design D1). Closed and stopped items are never
	// counted.
	BlockedQueuedCount int `json:"blockedQueuedCount,omitempty"`
	// BlockedQueuedIDs names the queued items BlockedQueuedCount counts,
	// sorted and bounded.
	BlockedQueuedIDs []string `json:"blockedQueuedIds,omitempty"`
	// Signals are the item's early warnings: a repeated finding, a slow turn,
	// or one repair round left before the cap. Computed read-only from the
	// journal.
	Signals []FactorySignal `json:"signals,omitempty"`
	// ReviewChoice is the person's choice to skip the review when everything
	// passes, as the item carries it, so a list surface shows it too.
	ReviewChoice *FactoryReviewChoice `json:"reviewChoice,omitempty"`
}

// FactoryItemPage is the paged answer for `GET /api/factory/items?view=summary
// &state=closed`: closed items, newest first, and the cursor that asks for the
// ones after them. NextBefore is empty on the last page.
type FactoryItemPage struct {
	Items      []FactoryItemSummary `json:"items"`
	NextBefore string               `json:"nextBefore,omitempty"`
	Total      int                  `json:"total"`
	// ClosedWorkerIDs is the agent id of every worker of the closed items the
	// default list leaves out: those closed more than a day ago. A worker is
	// the factory's own agent for ever, and a client that lists agents
	// separately needs to know which ones these are without reading the closed
	// items to find out. It is set on the default list only.
	ClosedWorkerIDs []string `json:"closedWorkerIds,omitempty"`
}

// FactoryCloseCommand is what the person chose about the pull request of an
// item they closed: ClosePR asks the factory to comment the reason on the pull
// request and close it (factory pause and close D3). A close without it leaves
// the pull request open.
type FactoryCloseCommand struct {
	ClosePR bool `json:"closePR"`
}

type FactoryCommand struct {
	RequestID        string `json:"requestId"`
	Kind             string `json:"kind"`
	DecisionID       string `json:"decisionId"`
	Answer           string `json:"answer"`
	Reason           string `json:"reason"`
	ExpectedVersion  uint64 `json:"expectedVersion"`
	AdditionalRounds int    `json:"additionalRounds"`
	// AdditionalMerges is the merge grant a retry of a merge_cap decision
	// carries: it extends the conflict-merge cap, never the repair allowance.
	// It is omitted when zero, so a command journalled before it existed keeps
	// its bytes.
	AdditionalMerges             int             `json:"additionalMerges,omitempty"`
	Replacement                  *FactoryCreate  `json:"replacement"`
	ImplementerRouting           json.RawMessage `json:"implementerRouting"`
	ReviewerRouting              json.RawMessage `json:"reviewerRouting"`
	ConfirmPreviousWorkerStopped bool            `json:"confirmPreviousWorkerStopped"`
	// Revision is the structured payload of a plan-revision command:
	// revision_propose, revision_supersede, revision_reject,
	// revision_assess_request, revision_assess_claim, revision_assess_result,
	// revision_assess_retry, revision_authorize, revision_delivery_choice and
	// revision_follow_up_confirm read it, and every other kind leaves it nil,
	// so a command those kinds do not carry marshals as it always did.
	Revision *FactoryRevisionCommand `json:"revision,omitempty"`
	// Completion is the structured payload of the completion commands:
	// link_pr reads the pull request it names, refresh_pr_evidence carries
	// nothing of its own, and the merge kinds read the reviewed set, the
	// strategy, the completion intent and the run choice. Every other kind
	// leaves it nil, so a command those kinds do not carry marshals as it
	// always did.
	Completion *FactoryCompletionCommand `json:"completion,omitempty"`
	// Delivery is the structured payload of the `delivery_choice` command: the
	// choice and the brief. Every other kind leaves it nil, so a command those
	// kinds do not carry marshals as it always did.
	Delivery *FactoryDeliveryChoice `json:"delivery,omitempty"`
	// Close is the optional payload of the `close` command: whether the person
	// also chose to close the pull request (factory pause and close D3). Every
	// other kind leaves it nil, so a command those kinds do not carry marshals
	// as it always did.
	Close *FactoryCloseCommand `json:"close,omitempty"`
	// Hold is the structured payload of the hold commands. Every other
	// kind leaves it nil, so those commands marshal as they always did.
	Hold *FactoryHoldCommand `json:"hold,omitempty"`
	// Queue is the structured payload of the `rank` command: the neighbour the
	// item is placed beside, or neither for the bottom of the queue. Every
	// other kind leaves it nil, so a command those kinds do not carry marshals
	// as it always did.
	Queue *FactoryQueueCommand `json:"queue,omitempty"`
	// SettingsVersion is the settings version the review surface displayed:
	// the project's settings ETag and the session's reported defaults digest,
	// as one string. An approval that carries it is refused when either side
	// has changed since review; an approval that omits it — a legacy client,
	// or a command replayed from an older journal — proceeds as it always did.
	SettingsVersion string `json:"settingsVersion,omitempty"`
	// Head is the head an adoption names, when the caller named one: the
	// command adopts the head the forge reports, and the apply refuses when
	// that is not this one, so a person who confirmed one head never has
	// another adopted under it (factory-manager design D5). Every other kind
	// leaves it empty, so a command those kinds do not carry marshals as it
	// always did.
	Head string `json:"head,omitempty"`
	// FollowUpReviewerRouting optionally updates the follow-up reviewer route on
	// retry. Every other kind leaves it nil, so commands that do not carry it
	// marshal as they always did.
	FollowUpReviewerRouting json.RawMessage `json:"followUpReviewerRouting,omitempty"`
	// ImplementerFreeze and ReviewerFreeze carry the resolved subagent pair an
	// approval freezes, computed outside the journal's lock and never
	// serialised: they ride the same append as the approval they belong to,
	// and a journal replays the item it stored rather than the command. Both
	// are set together, or neither is.
	ImplementerFreeze *FactorySubagentSettings `json:"-"`
	ReviewerFreeze    *FactorySubagentSettings `json:"-"`
	// PrePublishFreeze carries the frozen profile descriptor an approval appends,
	// computed outside the journal's lock and never serialised: it rides the
	// same append as the approval it belongs to, exactly as the subagent freezes
	// do. Nil means the revision selects no profile.
	PrePublishFreeze *FactoryPrePublishProfile `json:"-"`
	// ImplementerPoolFreeze carries the ordered route list an approval's
	// implementer pool selection resolved to, computed outside the journal's
	// lock against the host's current pool and the model catalog and never
	// serialised: it rides the same append as the approval it belongs to,
	// exactly as the other freezes do. Nil means the revision selected no pool.
	ImplementerPoolFreeze []FactoryProviderPoolRoute `json:"-"`
	// ReviewerPoolFreeze carries the routes an approval's reviewer pool resolved
	// to. It is server-owned and never read from a request.
	ReviewerPoolFreeze []FactoryProviderPoolRoute `json:"-"`
	// ConfigFreeze is the configuration an approval stores when the project uses
	// the approver's account, and nil when the draft's stands. It is server-owned
	// and never read from a request.
	ConfigFreeze *FactoryConfig `json:"-"`
	// AcceptanceCriteriaFreeze carries the resolved acceptance criteria an
	// approval, a revision proposal or a replacement freezes, computed outside
	// the journal's lock and never serialised. Nil means the candidate states
	// no criteria.
	AcceptanceCriteriaFreeze []FactoryResolvedAcceptanceCriterion `json:"-"`
	// Move is the structured payload of the `move` command: the host an
	// operator moves the item to between rounds (multi-host factory design
	// H5, decision 5). Every other kind leaves it nil, so a command those
	// kinds do not carry marshals as it always did.
	Move *FactoryMoveCommand `json:"move,omitempty"`
	// Review is the structured payload of the `set_review` command: whether a
	// review is skipped when everything passes.
	Review *FactoryReviewCommand `json:"review,omitempty"`
	// Crew is the structured payload of the `set_crew` command: who builds and
	// who reviews a draft. Every other kind leaves it nil.
	Crew *FactoryCrewCommand `json:"crew,omitempty"`
	// DecisionChange is the payload of the `change_decision` command.
	DecisionChange *FactoryDecisionChange `json:"decisionChange,omitempty"`
	// CrewFreeze is the configuration a set_crew resolved outside the journal's
	// lock. It is server-owned and never read from a request.
	CrewFreeze *FactoryConfig `json:"-"`
}

// FactoryReviewCommand is the payload of a person's `set_review` command.
type FactoryReviewCommand struct {
	SkipIfClean bool `json:"skipIfClean"`
}

// FactoryMoveCommand is the payload of an operator's `move` command (design
// H5, decision 5): the host the item's next placement names. A move is
// admitted only when the item's latest round is published and no worker is
// running; it records the new placement, asks the old host to release, and
// the next spawn on the new host starts fresh from the published head.
type FactoryMoveCommand struct {
	Host string `json:"host"`
}

// FactoryDeliveryChoice is the structured payload of the `delivery_choice`
// command: what a continued run does once its delivery pull request has merged.
// Choice is `finish` (the run ends here and its worker is released), `new_pr`
// (the work continues on a new branch off the target, in a new pull request) or
// `hand_over` (a new draft item starts from this one's work and this item
// ends). Brief is the person's words for the round a `new_pr` choice starts or
// the plan a `hand_over` choice seeds its draft with; it may be empty.
type FactoryDeliveryChoice struct {
	Choice string `json:"choice"`
	Brief  string `json:"brief,omitempty"`
}

// FactoryDeliveryRecord is the item's durable record of the delivery choice
// its person made: the choice, when, the brief they gave, and for `new_pr` the
// new branch the continued work stands on. It is optional, so an item
// journalled before the choice existed replays unchanged, and a nil record
// means the run has not been asked, or has not answered, what comes next.
type FactoryDeliveryRecord struct {
	Choice string    `json:"choice"`
	Brief  string    `json:"brief,omitempty"`
	At     time.Time `json:"at"`
	Branch string    `json:"branch,omitempty"`
}

// FactoryQueueCommand is one queue movement's structured payload. Before or
// After names the neighbour the item is placed immediately before or
// immediately after, and neither means the bottom of the queue; naming both is
// refused. ItemID and the two edge lists belong to the commands that create,
// drop or set edges, and the rank command reads none of them.
type FactoryQueueCommand struct {
	Before       string   `json:"before,omitempty"`
	After        string   `json:"after,omitempty"`
	Needs        []string `json:"needs,omitempty"`
	NotAlongside []string `json:"notAlongside,omitempty"`
	ItemID       string   `json:"itemId,omitempty"`
	// Priority is the tier the `set_priority` command moves the item to:
	// urgent, high, normal or low. Every other kind leaves it empty, so a
	// command those kinds do not carry marshals as it always did.
	Priority string `json:"priority,omitempty"`
}

// FactoryDiscardItem names one draft a discard request ends, and the version
// the caller read it at. The version is what keeps a discard safe against a
// draft that was approved between the read and the request: an approval moves
// the item, so the stale answer refuses the discard instead of ending work
// somebody approved.
type FactoryDiscardItem struct {
	ID              string `json:"id"`
	ExpectedVersion uint64 `json:"expectedVersion"`
}

// FactoryDiscardRequest is POST /api/factory/discard's body: one request id for
// the whole call, an optional reason, and the drafts it ends.
//
// The request is all or nothing. Every item is checked before the first one is
// journalled, so a refusal leaves the journal exactly as it was, and a chain of
// drafts that need each other goes in one call: an edge between two items of
// the same request blocks neither of them.
type FactoryDiscardRequest struct {
	RequestID string               `json:"requestId"`
	Reason    string               `json:"reason,omitempty"`
	Items     []FactoryDiscardItem `json:"items"`
}

// FactoryDiscardResult is POST /api/factory/discard's answer: the items it
// ended, in the request's order, each in the state the discard left it.
type FactoryDiscardResult struct {
	Items []FactoryItem `json:"items"`
}

// The queue's priority tiers, smallest first (factory queue priority design
// D1). The vocabulary is closed and shared: a client switches on it and never
// parses the bridge's prose.
//
// Priority is a scheduling attribute like Rank, Needs and NotAlongside, and
// never part of an approval or its hash, so it can move at any time without
// invalidating an approved plan.
const (
	// FactoryPriorityUrgent is drop-in work: it takes the next free lane ahead
	// of every lower tier.
	FactoryPriorityUrgent = "urgent"
	// FactoryPriorityHigh is elevated work: it runs ahead of normal and low.
	FactoryPriorityHigh = "high"
	// FactoryPriorityNormal is the default, and the one an item stores as "".
	FactoryPriorityNormal = "normal"
	// FactoryPriorityLow is opportunistic work: it runs when no higher-tier
	// item wants a lane.
	FactoryPriorityLow = "low"
)

// FactorySetPriorityItem names one item a priority request moves, and the
// version the caller read it at. The version is what keeps a move safe against
// an item that changed between the read and the request: a stale answer
// refuses the whole request rather than moving work somebody else touched.
type FactorySetPriorityItem struct {
	ID              string `json:"id"`
	ExpectedVersion uint64 `json:"expectedVersion"`
}

// FactorySetPriorityRequest is POST /api/factory/priority's body: one request
// id and tier for the whole call, an optional reason, and the items it moves.
//
// The request is all or nothing, like a discard. Every item is checked before
// the first one is journalled, so a refusal leaves the journal exactly as it
// was. Items are applied in their current queue order, so moving a submission
// keeps its plans in the order they were submitted.
type FactorySetPriorityRequest struct {
	RequestID string                   `json:"requestId"`
	Priority  string                   `json:"priority"`
	Reason    string                   `json:"reason,omitempty"`
	Items     []FactorySetPriorityItem `json:"items"`
}

// FactorySetPriorityResult is POST /api/factory/priority's answer: the items it
// moved, in the request's order, each as the move left it.
type FactorySetPriorityResult struct {
	Items []FactoryItem `json:"items"`
}

// FactorySourcesRefreshRequest is POST
// /api/factory/items/{id}/sources/refresh's body: the request id the journal
// records and the version the caller read.
//
// It names no text and no source. The draft's own record already says which
// files it was built from, so "refresh" is the whole request: re-read those
// files at the refs they recorded and replace the text where one moved
// (factory-authoring 4 D2).
type FactorySourcesRefreshRequest struct {
	RequestID       string `json:"requestId"`
	ExpectedVersion uint64 `json:"expectedVersion"`
}

// FactorySourcesRefreshResult is that route's answer: the draft as the refresh
// left it, and one entry per field whose file had moved.
//
// Refreshed is empty when every file still holds what the draft recorded, and
// no record is written in that case at all: a refresh that changes nothing is
// not an event in the journal.
type FactorySourcesRefreshResult struct {
	Item      FactoryItem            `json:"item"`
	Refreshed []FactorySourceRefresh `json:"refreshed"`
}

// FactoryContentDigest is the size and SHA-256 of one item's plan and
// specification. It is what a dry run answers instead of the text, and what a
// real create, replacement or submission answers beside each item it stored,
// so a client can check that the text it meant to send is the text that
// arrived without reading it back (factory-authoring 2 §D4).
//
// Bytes are bytes, not runes: the limit the import is held to is a byte limit,
// and a digest is over the stored string as written.
type FactoryContentDigest struct {
	PlanBytes  int    `json:"planBytes"`
	PlanSha256 string `json:"planSha256"`
	SpecBytes  int    `json:"specBytes"`
	SpecSha256 string `json:"specSha256"`
}

// FactoryRefusalView is one refusal as a dry run reports it: the same code and
// field a tool failure carries, with the bridge's own reason. It names the
// plan it belongs to through its item rather than in the reason, so a client
// puts the reason under the control it rendered.
type FactoryRefusalView struct {
	Code   string `json:"code"`
	Field  string `json:"field,omitempty"`
	Reason string `json:"reason"`
}

// FactoryDryRunItem is one item a dry run would store. It is never the stored
// item: a dry run writes nothing, so it has no id and no version, and it
// carries the text's digest instead of the text.
//
// Key is a submission's plan key, and is empty for a create or a replacement.
// Config is the resolved configuration with the host's project root blanked,
// and Sources names the layer each inheritable field came from: `request`,
// `projectFactoryDefaults`, `projectAgentDefaults`, `hostDefaults` or `unset`. Needs and
// NotAlongside are the edges as they would be written: an item id, or
// `key:<key>` for another plan of the same submission, which a dry run cannot
// resolve to an id because nothing has been written.
//
// Refusal is present only on a plan of a submission that a dry run refused,
// because a submission answers every plan's refusal rather than stopping at
// the first: one dry run lists everything to fix.
type FactoryDryRunItem struct {
	Key          string               `json:"key,omitempty"`
	Title        string               `json:"title"`
	Digest       FactoryContentDigest `json:"digest"`
	Config       FactoryConfig        `json:"config"`
	Sources      map[string]string    `json:"sources"`
	Needs        []string             `json:"needs,omitempty"`
	NotAlongside []string             `json:"notAlongside,omitempty"`
	Refusal      *FactoryRefusalView  `json:"refusal,omitempty"`
	// ApprovalRefusal is present when the draft itself is a legal draft and
	// its approval is what would be refused: it states no expected checks and
	// acknowledges none are required. It is the same refusal view a refused
	// plan's Refusal is, in a field of its own, so a client can tell a draft
	// that can be written from an approval that cannot be taken.
	ApprovalRefusal *FactoryRefusalView `json:"approvalRefusal,omitempty"`
	// Priority is the tier a real create would store, as the canonical tier
	// (`urgent | high | normal | low`): a dry run reports the resolved value
	// rather than the sparse one, so a client can show what the item would be.
	Priority string `json:"priority,omitempty"`
	// AcceptanceCriteria is the resolved evidence for the draft's criteria:
	// each criterion with its profile descriptor digest, workspace capability
	// and whether it can run. It is absent for a prose-only plan.
	AcceptanceCriteria []FactoryDryRunAcceptanceCriterion `json:"acceptanceCriteria,omitempty"`
	// Brief is the draft's brief as it would be stored: trimmed, with its
	// decisions assumed, and for a replacement with the decisions a person made
	// carried over as answered. It is absent when the item would be stored
	// without one.
	Brief *FactoryBrief `json:"brief,omitempty"`
}

// FactoryDryRunResult is what a dry run answers: what each item would be
// stored as, and nothing about a journal record, because there is none.
type FactoryDryRunResult struct {
	Items []FactoryDryRunItem `json:"items"`
}

// FactoryDefaultField is one inheritable factory field as the defaults view
// reports it: the value a draft that states nothing would inherit, and the
// layer that filled it.
//
// Source is the vocabulary a dry run reports, so a client reads one set of
// words from both: `projectFactoryDefaults`, `projectAgentDefaults`,
// `hostDefaults` or `unset`.
// Value is absent when no layer states the field, which is exactly the case a
// draft has to fill itself (FactoryRequiredField). A stored default that does
// not validate is reported with Problem instead of a value: the sentence is the
// one a create would be refused with, and nothing may be inherited from it.
type FactoryDefaultField struct {
	Value   json.RawMessage `json:"value,omitempty"`
	Source  string          `json:"source"`
	Problem string          `json:"problem,omitempty"`
}

// FactoryRequiredField is one field a draft must state because nothing fills
// it, with the sentence a refusal would give, such as "explicit implementer
// model required; name one in config.implementerRouting". Field is the JSON
// path into the request, the same one the refusal names.
type FactoryRequiredField struct {
	Field  string `json:"field"`
	Reason string `json:"reason"`
}

// FactoryDefaultsRepo is one repository a draft may target: the repository's
// id, the forge that serves it, the default branch work starts from when the
// draft names none, and whether it is the project's intake repository.
type FactoryDefaultsRepo struct {
	RepoID        string `json:"repoId"`
	Forge         string `json:"forge"`
	DefaultBranch string `json:"defaultBranch,omitempty"`
	Intake        bool   `json:"intake,omitempty"`
}

// FactoryDefaultsModel is one model a route may name, written as the canonical
// "<provider>/<model>" reference a route takes, with the thinking levels the
// provider was discovered to offer.
//
// Note is set on the one entry that names no model: a provider the
// configuration holds a key for and no discovered model of. Ref then carries
// the provider with an empty model half, which is not a reference any route can
// be refused for naming.
type FactoryDefaultsModel struct {
	Ref            string   `json:"ref"`
	ThinkingLevels []string `json:"thinkingLevels,omitempty"`
	Default        bool     `json:"default,omitempty"`
	Note           string   `json:"note,omitempty"`
}

// FactoryDefaultsView is what a draft inherits in one project: each inheritable
// field's effective value and source, the fields a draft must state itself, the
// repositories and models it may name, and the settings version an approval is
// checked against. It is answered by the factory_defaults tool and by
// GET /api/factory/defaults, from one function, so a client and a person cannot
// be told different things about the same project.
type FactoryDefaultsView struct {
	Fields       map[string]FactoryDefaultField `json:"fields"`
	Required     []FactoryRequiredField         `json:"required"`
	Repositories []FactoryDefaultsRepo          `json:"repositories"`
	// Models is absent when the model configuration could not be read, which
	// ModelsUnavailable says instead. It is not a refusal: a client can still
	// read the fields and send its own routes.
	Models            []FactoryDefaultsModel `json:"models,omitempty"`
	ModelsUnavailable string                 `json:"modelsUnavailable,omitempty"`
	// VerificationProfiles are the host's approved verification profiles a
	// draft may select a criterion from (design D4): each name, its stable case
	// IDs and whether the host can run it. They carry no executable, path or
	// argv, and are absent when the host serves no catalog, so a legacy host
	// keeps the defaults answer it always gave.
	VerificationProfiles []FactoryVerificationProfileView `json:"verificationProfiles,omitempty"`
	SettingsVersion      string                           `json:"settingsVersion"`
}

// FactoryVerificationProfileView is one host-advertised verification profile a
// draft or a revision may select: its name, the stable case IDs it defines, and
// whether the host can run it. It deliberately carries no command, executable
// or project path.
type FactoryVerificationProfileView struct {
	Name                string   `json:"name"`
	Cases               []string `json:"cases,omitempty"`
	WorkspaceCapability string   `json:"workspaceCapability,omitempty"`
	TimeoutSeconds      int      `json:"timeoutSeconds,omitempty"`
	Digest              string   `json:"digest,omitempty"`
	Available           bool     `json:"available"`
	Reason              string   `json:"reason,omitempty"`
}

// FactoryEffectiveRoute is one route in the canonical shape, resolved from
// whatever shape it was stored in: {model, thinking} for a Marshal model, or
// {agent, options} for an external agent (Model is "" then). ResolvedFrom is
// "profile" when the stored route was the preset era's profile and the model
// came from the project's configuration rather than from the route itself.
type FactoryEffectiveRoute struct {
	Model        string `json:"model"`
	Thinking     string `json:"thinking,omitempty"`
	ResolvedFrom string `json:"resolvedFrom,omitempty"`
	// Agent is the external agent the route names, and Options its options.
	// Model is "" when Agent is set.
	Agent   string            `json:"agent,omitempty"`
	Options map[string]string `json:"options,omitempty"`
}

// FactoryEffectiveRouting is an item's two routes in the shape the tools take.
// It is computed on read and never journalled, so the stored configuration
// keeps its bytes and an approval or a replay is untouched.
type FactoryEffectiveRouting struct {
	Implementer      *FactoryEffectiveRoute `json:"implementer,omitempty"`
	Reviewer         *FactoryEffectiveRoute `json:"reviewer,omitempty"`
	FollowUpReviewer *FactoryEffectiveRoute `json:"followUpReviewer,omitempty"`
}

// FactorySettingsVersion is GET /api/factory/settings-version's answer: the
// combined version a factory approval checks against, composed from the
// project's settings and the control session's reported defaults. It is
// served from the same method an approval uses, so a client never builds a
// version the bridge would compare differently.
type FactorySettingsVersion struct {
	SettingsVersion string `json:"settingsVersion"`
}

// FactoryHostCapacity is one host's answer to the home's read-only capacity
// call (multi-host factory design H5, decision 1): the host's agent slot limit
// and free slots, the free disk above its disk floor (negative when the host is
// below its floor), the memory it has available (nil when its platform cannot
// say), and the projects and workspaces it can run for the home.
//
// DiskKnown is false on a host that cannot measure its room; the disk floor
// then holds nothing back and the home does not read the missing number as
// zero. ObservedAt is when the host answered, so a report the home has not
// read again within its scheduling cadence is stale.
type FactoryHostCapacity struct {
	Host            string    `json:"host,omitempty"`
	InstanceID      string    `json:"instanceId,omitempty"`
	SlotLimit       int       `json:"slotLimit"`
	FreeSlots       int       `json:"freeSlots"`
	FreeDisk        int64     `json:"freeDisk,omitempty"`
	DiskKnown       bool      `json:"diskKnown,omitempty"`
	MemoryAvailable *int64    `json:"memoryAvailable,omitempty"`
	Projects        []string  `json:"projects,omitempty"`
	Workspaces      []string  `json:"workspaces,omitempty"`
	ObservedAt      time.Time `json:"observedAt"`
}

// FactoryHostSettings is a host's factory settings: how many work items the
// host runs at once. It is kept by the factory store beside its journal, not
// in it, because it is not any one item's history.
//
// Lanes may name more than the host has agent slots. A stored value above the
// slot limit is honoured as the slot limit and reported as such: the stored
// value is preserved, so lowering the slot limit and raising it again restores
// what the person asked for.
//
// CheckoutGrace and DiskFloor are the host's housekeeping settings: how long a
// finished item may keep its checkouts, and how little free disk it takes to
// stop starting new workers.
type FactoryHostSettings struct {
	Lanes int `json:"lanes"`
	// HostLanes is the lanes value stored for each host (multi-host factory
	// design H5, decision 2). The factory's total is their sum. A host with
	// no entry falls back to the legacy Lanes value when it is the local
	// host, and has no lanes when it is any other host. It is omitted when
	// empty, so a host that never wrote per-host lanes keeps its bytes.
	HostLanes map[string]int `json:"hostLanes,omitempty"`
	// MemoryFloor is the least memory available for this host to run lanes:
	// a byte count, where 0 is the default of one gibibyte. A host under
	// its memory floor has zero effective lanes (multi-host factory design
	// H5, decision 2). It is omitted when zero.
	MemoryFloor int64 `json:"memoryFloor,omitempty"`
	// CheckoutGrace is how long a closed or discarded item keeps its workers'
	// checkouts before they are reclaimed, in seconds. It is a pointer because
	// the two answers a host can give are different ones: absent is the
	// default — one day, so a person can still look at what a finished item
	// left behind — and 0 retires at once.
	CheckoutGrace *int `json:"checkoutGrace,omitempty"`
	// HostLossGrace is how long the home waits after a host becomes
	// unreachable before it records the host's items lost and places them
	// again, in seconds. It is a pointer like CheckoutGrace: absent is the
	// default, 30 minutes; too odd a negative value is refused, and -1 is
	// "never", where the home waits for a lost host to return instead
	// (multi-host factory design H7, decision 3).
	HostLossGrace *int `json:"hostLossGrace,omitempty"`
	// DiskFloor is the free space below which no new factory worker starts: a
	// byte count, or a percentage of the state directory's filesystem such as
	// "10%". Empty is the default, the larger of a tenth of that filesystem and
	// 5 GiB. It is a string because the setting has two forms and a client
	// shows whichever the host holds.
	DiskFloor string `json:"diskFloor,omitempty"`
	// ProviderLimitPercent is the used percentage of a model provider's plan
	// window at or above which the factory starts no worker turn on that
	// provider: 50 to 100, where 100 turns the hold off. Absent (0) is the
	// default of 95. A host that sets it lower waits sooner; one that sets it
	// to 100 never reads a plan before a turn (subscription usage design U6,
	// plan 4 decision 3).
	ProviderLimitPercent int `json:"providerLimitPercent,omitempty"`
	// BundleLimit is the largest repository bundle the host accepts from the
	// home in one transfer, in bytes. Absent (0) is the default, 2 GiB: a
	// bundle past it is refused rather than truncated, and Marshal's own
	// repository is about 330 MB, so a first full bundle fits (multi-host
	// factory design H3).
	BundleLimit int64 `json:"bundleLimit,omitempty"`
	// ProviderPools are the named, ordered inference routes an implementer may
	// draw from (factory provider pools design). A draft selects one by name
	// through its configuration's ImplementerPool; the approval freezes the
	// ordered routes it resolved, so a host edit here cannot change an approved
	// item. They are omitted when empty, so a host that never wrote a pool keeps
	// the bytes it had.
	ProviderPools []FactoryProviderPool `json:"providerPools,omitempty"`
	// ProviderBudgets are the host-scoped turn and request caps, keyed by the
	// provider profile's name. They are shared across projects and worker
	// processes, and omitted when empty, so a host without budgets keeps the
	// bytes it had.
	ProviderBudgets map[string]FactoryProviderBudget `json:"providerBudgets,omitempty"`
	// StackedEarlyStart is whether a queued item may start on a need's
	// published Round 1 before that need merges (stacked early start D3).
	// Absent and true leave early start enabled; false turns it off for every
	// item the host runs. A dependent whose own configuration sets
	// earlyStart: false stays opted out either way. It is a pointer and omitted
	// when absent, so a host settings file written before the field keeps its
	// bytes.
	StackedEarlyStart *bool `json:"stackedEarlyStart,omitempty"`
	// ReserveSlotsForPriority is how many agent slots the backfill pass leaves
	// free for higher-priority work: an approved item with no dependencies
	// starts on idle capacity only while more than this many slots are free.
	// Absent (0) keeps every slot available for backfill. It is omitted when
	// zero, so a host that never wrote it keeps the bytes it had.
	ReserveSlotsForPriority int `json:"reserveSlotsForPriority,omitempty"`

	// Paused is a person's halt of the host's factory: no new step is prepared
	// into dispatch while it is set, and work already in flight settles
	// normally. PausedAt, PausedBy and PausedReason record the decision.
	Paused       bool   `json:"paused,omitempty"`
	PausedAt     string `json:"pausedAt,omitempty"`
	PausedBy     string `json:"pausedBy,omitempty"`
	PausedReason string `json:"pausedReason,omitempty"`

	// ProviderSpillPercent is the used percentage of a metered provider's
	// fullest window at which ordinary turns stop spilling onto it: 0 to 100.
	// Absent (0) is the default of 50 (background lanes D3). It is omitted
	// when zero, so a host that never wrote it keeps the bytes it had.
	ProviderSpillPercent int `json:"providerSpillPercent,omitempty"`

	// UrgentKeepsShare holds urgent work to the daily share too. Absent (false)
	// lets it go over.
	UrgentKeepsShare bool `json:"urgentKeepsShare,omitempty"`

	// WorkerEnv is the environment this host adds to its factory workers'
	// host processes. The values are stored as plain text: put no secret here.
	// Names the factory owns are refused (factory shared build cache D1-D3),
	// and it is omitted when empty, so a host that never wrote it keeps the
	// bytes it had.
	WorkerEnv map[string]string `json:"workerEnv,omitempty"`

	// WaitForFullSpeed makes a normal or low turn wait for a full-speed lane
	// rather than start as extra, slower work on an unlimited provider (priority
	// routing R4).
	WaitForFullSpeed bool `json:"waitForFullSpeed,omitempty"`

	// BacklogCheck is the background check of review notes. Absent is off.
	BacklogCheck *FactoryBacklogCheck `json:"backlogCheck,omitempty"`

	// QuickDecisions names the model that answers small yes/no questions for
	// the factory. Nil means none is chosen.
	QuickDecisions *FactoryQuickDecisions `json:"quickDecisions,omitempty"`

	// ModelGroups are the named models sold by several providers (model groups
	// G1). Omitted when empty, so a host that never wrote one keeps its bytes.
	ModelGroups []FactoryModelGroup `json:"modelGroups,omitempty"`
	// DefaultImplementerPool and DefaultReviewerPool are who builds and who
	// reviews in a project whose own defaults do not say (G5).
	DefaultImplementerPool string `json:"defaultImplementerPool,omitempty"`
	DefaultReviewerPool    string `json:"defaultReviewerPool,omitempty"`
}

// FactoryModelGroup is one model at several providers (model groups G1).
type FactoryModelGroup struct {
	Name   string              `json:"name"`
	Models []FactoryGroupModel `json:"models"`
	// InOrder keeps the providers in the order a pool lists them. Absent shares
	// the work between them (model groups G18).
	InOrder bool `json:"inOrder,omitempty"`
}

// FactoryGroupModel is one provider's model in a group. Build is what the
// provider named when a person added it (G3), "" when it named nothing.
type FactoryGroupModel struct {
	Model string `json:"model"`
	Build string `json:"build,omitempty"`
}

// FactoryPoolGroup is a group a pool draws its routes from, with the effort its
// models run at. "" is each model's own default.
type FactoryPoolGroup struct {
	Name     string `json:"name"`
	Thinking string `json:"thinking,omitempty"`
}

// FactoryQuickDecisions is a decision model and the one to try when it does
// not answer, each "<provider>/<model>" (quick decisions spec Q1).
type FactoryQuickDecisions struct {
	Model    string `json:"model"`
	Fallback string `json:"fallback,omitempty"`
}

// FactoryBacklogCheck turns the background check of review notes on. Model is a
// "<provider>/<model>" on a provider whose budget is unlimited. Daily is how
// many calls it may make in 24 hours, 1 to 2000, 200 when absent. Closes lets
// it close notes itself; without it the check only suggests.
type FactoryBacklogCheck struct {
	Model    string `json:"model"`
	Thinking string `json:"thinking,omitempty"`
	Daily    int    `json:"daily,omitempty"`
	Closes   bool   `json:"closes,omitempty"`
}

// FactoryProviderPoolRoute is one route in a host provider pool: a canonical
// "<provider>/<model>" reference and the thinking level the turn starts at. An
// empty thinking level states none, exactly as a configuration route's does.
type FactoryProviderPoolRoute struct {
	Model    string `json:"model"`
	Thinking string `json:"thinking,omitempty"`
}

// FactoryProviderPool is one named, ordered list of inference routes a host
// offers an implementer: the routes are tried in order, and the pool chooses
// the first available one at each newly admitted turn. A host defines pools in
// its factory settings and a draft selects one by name; the approval freezes
// the ordered routes it resolved, so a later host edit cannot change what an
// approved item runs on or add a provider to it.
type FactoryProviderPool struct {
	Name   string                     `json:"name"`
	Routes []FactoryProviderPoolRoute `json:"routes"`
	// Orders is the order each priority tier tries this pool's models in, by tier
	// ("urgent", "high", "normal", "low"), as canonical "<provider>/<model>"
	// references. A model an order leaves out is not used for that tier. A tier
	// with no order follows the pool's own order and its providers' Priorities
	// (priority routing R15, R16).
	Orders map[string][]string `json:"orders,omitempty"`
	// Groups are the model groups this pool draws from, first to last. When it
	// has any, Routes is written by the daemon and holds their models.
	Groups []FactoryPoolGroup `json:"groups,omitempty"`
}

// FactoryProviderBudget caps one provider profile's factory work. Turns is the
// number of implementer turns the profile may reserve at once and Requests the
// number of inference requests that may be in flight at once; a zero limit is
// absent, and a stored negative value is refused. CapacityErrorCodes names the
// exact machine-readable HTTP 429 codes the profile's provider returns for
// temporary concurrency saturation; an empty list keeps the ordinary
// rate-limit policy for every 429.
//
// Namespace is an optional shared request-slot namespace. Profiles that name
// the same namespace are aliases of one provider account: they share one lease
// directory and one Requests cap, so their requests count against the same
// slots. An empty namespace means the profile's own name; profiles sharing a
// namespace must declare the same request limit.
type FactoryProviderBudget struct {
	Turns              int      `json:"turns,omitempty"`
	Requests           int      `json:"requests,omitempty"`
	CapacityErrorCodes []string `json:"capacityErrorCodes,omitempty"`
	Namespace          string   `json:"namespace,omitempty"`
	// Kind says how the provider is limited: "metered" (the default, also
	// when absent) spends a quota, and "unlimited" is limited only by its
	// lanes (background lanes D1). Nothing is inferred from the provider's
	// name.
	Kind string `json:"kind,omitempty"`
	// FullSpeedTurns is how many of Turns this provider runs at full speed. More
	// than that may start, up to Turns, and run slower (priority routing R3).
	// Absent (0) means all of Turns.
	FullSpeedTurns int `json:"fullSpeedTurns,omitempty"`
	// Priorities are the priority tiers this provider takes work of. Empty is
	// every tier (priority routing R5).
	Priorities []string `json:"priorities,omitempty"`
	// People are the logins whose approved work this provider takes. Empty is
	// everyone's.
	People []string `json:"people,omitempty"`
	// DailyShare holds the factory to a day's share of this provider's week or
	// month.
	DailyShare bool `json:"dailyShare,omitempty"`
}

// FactoryProviderBudget.Kind values: a metered provider spends a quota, and an
// unlimited provider is limited only by its lanes (background lanes D1).
const (
	FactoryProviderMetered   = "metered"
	FactoryProviderUnlimited = "unlimited"
)

// FactoryHostSettingsState is GET /api/factory/host-settings's answer: the
// stored settings, the host's agent-slot limit, the lanes actually in use —
// min(lanes, slotLimit / the workers one item can hold) — and the ETag naming
// the exact stored bytes.
type FactoryHostSettingsState struct {
	Settings  FactoryHostSettings `json:"settings"`
	SlotLimit int                 `json:"slotLimit"`
	Effective int                 `json:"effective"` // min(lanes, laneCeiling)
	// LaneCeiling is the most lanes this host's slots can run: one item per
	// lane, and one item per the workers it can hold at once. A client caps a
	// lane count at it without having to know that rule.
	LaneCeiling int `json:"laneCeiling"`
	// EffectiveReason says why Effective is below Settings.Lanes — the host's
	// slot count and the workers one work item can hold at once — so a person
	// who stored more lanes than the host can run is told what happened to
	// them. It is empty when nothing capped the count.
	EffectiveReason string `json:"effectiveReason,omitempty"`
	ETag            string `json:"etag"`
}

// FactoryQueueStatus is the host's factory queue: how many lanes it runs, how
// many of them an item holds now, how many are free, the order the next freed
// lanes would be handed out in, and one entry per item the controller owns.
//
// Free is the lanes less the lanes an item holds now, never below zero.
//
// IdleSlots is how many of the host's agent slots sit idle while nothing in
// the queue can take them: capacity is free and no queued item is eligible for
// the backfill lane (idle-slot backfill spec D3). It is omitted when zero, so
// a queue with no idle capacity keeps the bytes it had.
//
// Next is the claim order: the items that would take the next freed lanes, in
// the order the scheduler hands them out, each with the step it would run
// there. It is computed with the scheduler's own comparator over the items the
// lane gate considers, so a client shows the order the lanes will go in and
// never derives it (factory queue page design D1).
type FactoryQueueStatus struct {
	Lanes int `json:"lanes"`
	Held  int `json:"held"`
	// Free is how many lanes are free right now: Lanes less Held, never
	// below zero.
	Free int `json:"free"`
	// IdleSlots is how many agent slots are free while no queued item is
	// eligible to start on them: capacity a person reading the Floor's
	// health line can see is unused (idle-slot backfill spec D3).
	IdleSlots int                 `json:"idleSlots,omitempty"`
	Next      []FactoryQueueNext  `json:"next"`
	Items     []FactoryQueueEntry `json:"items"`
	// Paused is true while a person has halted the host's factory. Lanes is
	// deliberately unchanged: pausing does not pretend the host has fewer
	// lanes, it just admits no new step.
	Paused bool `json:"paused"`
}

// FactoryQueueNext is one item in the queue's claim order: the item that would
// take the next freed lane, and the step it would run there.
//
// Step names the step in words a client maps: the effect kind and the worker
// role it runs on. The two effect kinds that need a lane are spawn and resume,
// and a worker is an implementer or a reviewer, so a step is one of
// spawn_implementer, spawn_reviewer, resume_implementer or resume_reviewer.
//
// Started reports whether the item has already started — it has a worker, a
// round or a pull request of its own, or it is past the queued state. A
// queued item with none of those starts fresh. EffectivePriority is the tier
// the scheduler uses, the same value a FactoryQueueEntry carries.
type FactoryQueueNext struct {
	ItemID            string `json:"itemId"`
	Step              string `json:"step"`
	Started           bool   `json:"started"`
	EffectivePriority string `json:"effectivePriority"`
}

// FactoryQueueEntry is one item's place in the queue: the rank it is ordered
// by, whether it holds a lane, and why it is waiting when it is not running.
//
// Waiting is one of lane, disk, need, not_alongside, target, provider, slot, ci
// or person, and empty when the item is not waiting. On names the items a need
// or a not_alongside wait refers to; every other reason names none. A client
// reads the state of each item On names from that item's own record (factory
// list or get), or from the same queue read where the read carries items with
// their own state; a not_alongside wait names a wait-only item as holding the
// lane only while one of its mutating effects is in flight (prepared,
// dispatched or uncertain).
//
// A slot wait is a step that needs an agent slot and found none: its lane is
// free behind the question, and a slot comes back when a worker elsewhere
// finishes. It is neither a lane wait nor a person's move.
//
// A provider wait is an item the scheduler holds back because the model
// provider its next turn runs on is paused after a limit (HTTP 429, usage or
// quota). It lifts by itself: Provider names the provider and Until is when
// its pause lifts, and neither is set for any other reason.
//
// A person wait is a decision the item holds, or a question or approval the
// item's worker agent is parked on in the fleet. Only the latter sets Ask: it
// is what the person is being asked and which agent holds the request, so a
// client can say it and answer it where the agent's own request is answered.
type FactoryQueueEntry struct {
	ItemID  string   `json:"itemId"`
	Rank    string   `json:"rank,omitempty"`
	Lane    bool     `json:"lane"`
	Waiting string   `json:"waiting,omitempty"` // lane | disk | need | not_alongside | target | provider | slot | host | ci | person
	On      []string `json:"on,omitempty"`      // the items a need or not_alongside wait names
	// OnPaths are the path patterns a not_alongside wait's leases conflict
	// on (path-scoped conflict leases D1): the patterns from either item
	// that overlap, sorted. It is omitted for every other wait, for a
	// not-alongside wait that falls back to item-level serialization, and
	// when the pair shares no path pattern.
	OnPaths []string `json:"onPaths,omitempty"`
	// Lacks names what each host lacks when the item is placed on no host: a
	// host wait names every eligible candidate host and what it lacks
	// (multi-host factory design H5, decision 3). It is omitted for every
	// other wait.
	Lacks    map[string][]string `json:"lacks,omitempty"`
	Provider string              `json:"provider,omitempty"` // the paused provider a provider wait names
	Until    *time.Time          `json:"until,omitempty"`    // when that provider's pause lifts
	Ask      *FactoryWorkerAsk   `json:"ask,omitempty"`      // the worker's pending request a person wait carries
	// Priority is the item's own tier, EffectivePriority the tier the
	// scheduler actually uses — the better of its own and every live item that
	// needs it — and InheritedFrom the item whose priority raised it, or "" when
	// nothing did (factory queue priority design D2). All three are derived on
	// read and carry the canonical tier (urgent | high | normal | low), so a
	// client never re-derives them and never reads "" as a tier.
	Priority          string `json:"priority,omitempty"`
	EffectivePriority string `json:"effectivePriority,omitempty"`
	InheritedFrom     string `json:"inheritedFrom,omitempty"`
	// HostReach is the item's placed host when the home cannot reach it
	// (multi-host factory design H7, decision 1): the item keeps its
	// placement and waits, and no effect is sent to it.
	HostReach *FactoryHostReach `json:"hostReach,omitempty"`
}

// FactoryWorkerAsk is a request a factory worker's agent is parked on and a
// person must answer: the model-cost consent a subagent asks for, a tool
// approval, or a question. It is read from the fleet when asked and never
// journalled, and it is answered where an agent's request is answered
// (the approvals and answers routes), by the agent and request named here.
type FactoryWorkerAsk struct {
	// AgentID is the worker agent holding the request.
	AgentID string `json:"agentId"`
	// Role is the worker's role on the item (implementer, reviewer, ...).
	Role string `json:"role,omitempty"`
	// Kind is "approval" or "question".
	Kind PendingKind `json:"kind"`
	// SessionID is the session that issued the request. An answer must name it:
	// a tool call's or a question's id is unique only within its session, so an
	// answer sent by id alone can reach another agent's request.
	SessionID string `json:"sessionId,omitempty"`
	// RequestID is the toolCallId or questionId the answer is posted to.
	RequestID string `json:"requestId"`
	// Text is what is being asked, in the agent's own words, clipped to a line.
	Text string `json:"text,omitempty"`
	// Questions is what a question request asks, in the agent's order, so a
	// card offers the options the agent framed rather than a free-text box for
	// a choice it already named. Empty for an approval.
	Questions []FactoryWorkerAskQuestion `json:"questions,omitempty"`
	// Since is when the bridge first saw the request parked, or zero when it
	// did not see it arrive.
	Since time.Time `json:"since"`
}

// FactoryWorkerAskQuestion is one question of a worker's parked question
// request, as the agent asked it.
type FactoryWorkerAskQuestion struct {
	// Text is what is asked.
	Text string `json:"text"`
	// Options are the answers offered, in the agent's order. Empty for a
	// question asked in the agent's own words.
	Options []FactoryWorkerAskOption `json:"options,omitempty"`
	// Multi is true when the answer may name several options.
	Multi bool `json:"multi,omitempty"`
}

// FactoryWorkerAskOption is one answer a question offers.
type FactoryWorkerAskOption struct {
	// Label is what a person reads.
	Label string `json:"label"`
	// Value is what the agent reads, and the label when the agent named none.
	Value string `json:"value"`
	// Description is what choosing it means, as the agent wrote it.
	Description string `json:"description,omitempty"`
}

// FactoryRevisionAssessment is a planner's recorded judgement about one
// proposed revision. It is advisory: it names the classification it asserts,
// the work it believes is affected, the routing it recommends and whether the
// proposal can wait for a safe boundary or needs the running turn interrupted.
//
// Classification and strategy are assertions by a trusted planner, not proofs:
// the journal records what was claimed, and authorization rechecks who may act
// on it.
type FactoryRevisionAssessment struct {
	Classification   string `json:"classification"` // routine_clarification | scope_change | needs_user
	Reason           string `json:"reason"`
	AffectedEffectID string `json:"affectedEffectId,omitempty"`
	AffectedWorkerID string `json:"affectedWorkerId,omitempty"`
	Recommendation   string `json:"recommendation"` // amend | follow_up
	Strategy         string `json:"strategy"`       // wait_safe | interrupt | hold
	AssessorID       string `json:"assessorId"`
	CandidateHash    string `json:"candidateHash"`
	BaseRevision     uint64 `json:"baseRevision"`
}

// FactoryRevisionDelivery is the recorded intent and evidence for handing an
// authorized revision to the worker that is running, or will run, the item.
//
// It is evidence, not a request log: a state here was observed, or the outcome
// of the attempt is explicitly unknown. "delivered" means the runtime accepted
// the input, never that the agent followed it.
type FactoryRevisionDelivery struct {
	Strategy      string `json:"strategy"` // wait_safe | interrupt | hold
	State         string `json:"state"`    // pending | dispatching | accepted | interrupting | waiting_safe_boundary | waiting_for_resume | delivered | undelivered | uncertain
	SessionID     string `json:"sessionId,omitempty"`
	TurnID        string `json:"turnId,omitempty"`
	RequestID     string `json:"requestId,omitempty"`
	CandidateHash string `json:"candidateHash"`
}

// FactoryRevisionProposal is one immutable plan/specification revision
// proposed against an approved factory revision.
//
// The candidate bytes, the base it was proposed against, its hash and its
// creator are journal history: an edit is a new proposal, and replacing an
// unresolved one explicitly supersedes it rather than rewriting it. Only
// state, assessment, authority and delivery move afterwards, and every one of
// those moves bumps Version so a caller writing from a stale read is refused.
//
// While an amendment is authorized but not yet activated, the item's active
// approval stays the last entry of FactoryItem.Approvals: an in-flight worker
// keeps the revision it was started under.
type FactoryRevisionProposal struct {
	ID                  string                     `json:"id"`
	Version             uint64                     `json:"version"`
	BaseRevision        uint64                     `json:"baseRevision"`
	BaseHash            string                     `json:"baseHash"`
	Plan                string                     `json:"plan"`
	Spec                string                     `json:"spec"`
	CandidateHash       string                     `json:"candidateHash"`
	CreatedBy           string                     `json:"createdBy"`
	AutoAssess          bool                       `json:"autoAssess"`
	Status              string                     `json:"status"`          // proposed | awaiting_authorization | authorized | activated | rejected | superseded | follow_up_pending | followed_up
	AssessmentState     string                     `json:"assessmentState"` // not_requested | pending | assessing | assessed | unavailable | uncertain | failed
	AssessmentAttemptID string                     `json:"assessmentAttemptId,omitempty"`
	Assessment          *FactoryRevisionAssessment `json:"assessment,omitempty"`
	AuthorizedBy        string                     `json:"authorizedBy,omitempty"`
	Authority           string                     `json:"authority,omitempty"`
	Routing             string                     `json:"routing,omitempty"`    // amend | follow_up
	PauseState          string                     `json:"pauseState,omitempty"` // requested | stopping | paused | uncertain
	PauseRequestID      string                     `json:"pauseRequestId,omitempty"`
	Delivery            *FactoryRevisionDelivery   `json:"delivery,omitempty"`
	FollowUpRequestID   string                     `json:"followUpRequestId,omitempty"`
	FollowUpItemID      string                     `json:"followUpItemId,omitempty"`
	// AcceptanceCriteria and AcceptanceCriteriaDigest are the resolved criteria
	// this proposal would freeze if activated. A proposal that changes only
	// plan/spec carries the active approval's criteria unchanged, so the
	// comparison shows criteria only when they moved. They are optional, so
	// proposals journalled before criteria existed keep their bytes.
	AcceptanceCriteria       []FactoryResolvedAcceptanceCriterion `json:"acceptanceCriteria,omitempty"`
	AcceptanceCriteriaDigest string                               `json:"acceptanceCriteriaDigest,omitempty"`
	CreatedAt                time.Time                            `json:"createdAt"`
	UpdatedAt                time.Time                            `json:"updatedAt"`
	// Reason is why the change is proposed, in one or two plain sentences, ""
	// when nobody said. It is shown to the person and never part of the hash.
	Reason string `json:"reason,omitempty"`
}

// FactoryRevisionCommand is one plan-revision command's structured payload.
//
// A candidate is named by its exact bytes and the hash that binds them, and
// every mutation names the proposal and the version the caller read, so a
// stale command conflicts instead of silently rebasing. BaseRevision and
// BaseHash name the approved revision the candidate was written against.
type FactoryRevisionCommand struct {
	ProposalID      string                     `json:"proposalId,omitempty"`
	ProposalVersion uint64                     `json:"proposalVersion,omitempty"`
	BaseRevision    uint64                     `json:"baseRevision,omitempty"`
	BaseHash        string                     `json:"baseHash,omitempty"`
	Plan            string                     `json:"plan,omitempty"`
	Spec            string                     `json:"spec,omitempty"`
	CandidateHash   string                     `json:"candidateHash,omitempty"`
	AttemptID       string                     `json:"attemptId,omitempty"`
	Assessment      *FactoryRevisionAssessment `json:"assessment,omitempty"`
	Routing         string                     `json:"routing,omitempty"`
	Strategy        string                     `json:"strategy,omitempty"`
	FollowUp        *FactoryCreate             `json:"followUp,omitempty"`
	// AcceptanceCriteria is the criteria list a revision_propose changes. An
	// omitted list inherits the active approval's criteria. AcceptanceCriteriaDigest
	// is what an authorization names to bind the exact criteria it approves;
	// a command whose digest does not match the proposal conflicts rather than
	// approving a different list.
	AcceptanceCriteria       []FactoryAcceptanceCriterion `json:"acceptanceCriteria,omitempty"`
	AcceptanceCriteriaDigest string                       `json:"acceptanceCriteriaDigest,omitempty"`
	// Reason is why the change is proposed, in one or two plain sentences, ""
	// when nobody said. It is shown to the person and never part of the hash.
	Reason string `json:"reason,omitempty"`
}

// FactoryCompletionCommand is the structured payload of the completion
// commands. Each kind reads only the fields it needs, so a command those
// kinds do not carry marshals as it always did.
type FactoryCompletionCommand struct {
	// Link is the pull request a link_pr command names: a number or a URL.
	Link string `json:"link,omitempty"`
	// PRs is the reviewed, ordered set a merge_pr or merge_and_complete
	// command authorizes.
	PRs []FactoryCompletionPR `json:"prs,omitempty"`
	// Strategy is the reviewed merge strategy.
	Strategy string `json:"strategy,omitempty"`
	// CompleteAfter completes the item once every reviewed merge confirms.
	CompleteAfter bool `json:"completeAfter,omitempty"`
	// RunChoice is continue or request_stop when the item's own run is
	// active or its state cannot be established.
	RunChoice string `json:"runChoice,omitempty"`
}

// FactoryCompletionPR is one pull request a user reviewed for a merge batch.
//
// ForgeID is the forge's own identity for the pull request, which is what the
// batch keys a reviewed merge by. NodeID is kept for a client built before it
// existed: a command that names only that is read as the forge id it also is
// (factoryCompletionPRID).
type FactoryCompletionPR struct {
	RepoID  string `json:"repoId"`
	Number  int    `json:"number"`
	NodeID  string `json:"nodeId"`
	ForgeID string `json:"forgeId,omitempty"`
	HeadSHA string `json:"headSha"`
	BaseRef string `json:"baseRef"`
}

type FactoryPRLink struct {
	RepoID     string    `json:"repoId"`
	PR         FactoryPR `json:"pr"`
	Origin     string    `json:"origin"` // factory or user
	ObservedAt time.Time `json:"observedAt"`
	Fresh      bool      `json:"fresh"`
}

type FactoryAssessment struct {
	Status      string    `json:"status"` // pending, available, failed, unavailable
	Summary     string    `json:"summary,omitempty"`
	Source      string    `json:"source,omitempty"`
	InputDigest string    `json:"inputDigest"`
	ObservedAt  time.Time `json:"observedAt"`
	// Fresh is derived, never stored: the server recomputes it on every item
	// it serves by comparing InputDigest with the item's current input digest,
	// so a result computed against inputs that have since moved is shown with
	// its summary intact and fresh false. The journalled value is never
	// trusted on read.
	Fresh bool `json:"fresh"`
}

type FactoryCompletionRecord struct {
	ID         string             `json:"id"`
	At         time.Time          `json:"at"`
	Actor      string             `json:"actor"`
	Goal       string             `json:"goal"`
	Criteria   string             `json:"criteria"`
	Assessment *FactoryAssessment `json:"assessment,omitempty"`
	Links      []FactoryPRLink    `json:"links"`
	RunChoice  string             `json:"runChoice,omitempty"` // continue or request_stop
}

type FactoryMergeStep struct {
	RepoID string `json:"repoId"`
	Number int    `json:"number"`
	// NodeID and ForgeID are the reviewed pull request's identities: the
	// factory keys a step by the forge's own id (ForgeID), and NodeID is kept
	// because a journal written before ForgeID existed carries only it, which
	// a reader reads as the forge id it also is (factoryMergeStepID). GitHub
	// fills both.
	NodeID   string `json:"nodeId"`
	ForgeID  string `json:"forgeId,omitempty"`
	HeadSHA  string `json:"headSha"`
	BaseRef  string `json:"baseRef"`
	Strategy string `json:"strategy"`
	State    string `json:"state"` // unattempted, prepared, dispatched, confirmed, failed, uncertain
	Result   string `json:"result,omitempty"`
}

type FactoryMergeBatch struct {
	ID            string             `json:"id"`
	RequestID     string             `json:"requestId"`
	State         string             `json:"state"` // active, stopped, complete
	CompleteAfter bool               `json:"completeAfter"`
	RunChoice     string             `json:"runChoice,omitempty"`
	Steps         []FactoryMergeStep `json:"steps"`
}

type FactoryCompletion struct {
	Status     string                    `json:"status"` // open or complete; empty means open
	Links      []FactoryPRLink           `json:"links,omitempty"`
	Assessment *FactoryAssessment        `json:"assessment,omitempty"`
	Records    []FactoryCompletionRecord `json:"records,omitempty"`
	Batch      *FactoryMergeBatch        `json:"batch,omitempty"`
	StopState  string                    `json:"stopState,omitempty"` // requested, stopped, failed, unknown
	// Stack is the stack merge this item is part of, the newest one.
	Stack *FactoryStackMerge `json:"stack,omitempty"`
}

// FactoryStackMerge is one person's approval to merge several items in order.
// Every item it covers holds its own copy: ID, By, At, Strategy and Items are
// the same in all of them, and the rest is about the item that holds it.
type FactoryStackMerge struct {
	ID       string                  `json:"id"`
	By       string                  `json:"by"`
	At       time.Time               `json:"at"`
	Strategy string                  `json:"strategy"`
	Items    []FactoryStackMergeItem `json:"items"` // the first merges first
	// Revision is the approved revision the person saw.
	Revision int `json:"revision"`
	// AfterEffect is the item's newest step when the person pressed. Only
	// mechanical steps may follow it.
	AfterEffect string                 `json:"afterEffect,omitempty"`
	State       FactoryStackMergeState `json:"state"`
	// Reason says why a stopped one stopped, in one sentence.
	Reason string `json:"reason,omitempty"`
}

// FactoryStackMergeItem names one item of the stack and its pull request.
type FactoryStackMergeItem struct {
	ItemID string `json:"itemId"`
	Title  string `json:"title"`
	Number int    `json:"number"`
}

// FactoryStackMergeState is where the approval stands for one item.
type FactoryStackMergeState string

const (
	FactoryStackMergeWaiting FactoryStackMergeState = "waiting" // for the items before it, or its own rebase and checks
	FactoryStackMergeMerging FactoryStackMergeState = "merging" // its merge batch was authorized
	FactoryStackMergeMerged  FactoryStackMergeState = "merged"
	FactoryStackMergeStopped FactoryStackMergeState = "stopped"
)

// FactoryStackPreview is GET /api/factory/items/{id}/merge-stack: what a press
// on this item covers, in merge order.
type FactoryStackPreview struct {
	// Rows are the unmerged items it builds on, the item itself, and the ready
	// items built on it.
	Rows []FactoryStackPreviewRow `json:"rows"`
	// Blocked says why nothing can be pressed, "" when it can. A stack of one
	// item is blocked.
	Blocked string `json:"blocked,omitempty"`
}

// FactoryStackPreviewRow is one item of the preview.
type FactoryStackPreviewRow struct {
	ItemID   string   `json:"itemId"`
	Title    string   `json:"title"`
	Version  uint64   `json:"version"`
	Number   int      `json:"number"`
	URL      string   `json:"url,omitempty"`
	HeadSHA  string   `json:"headSha"`
	Needs    []string `json:"needs,omitempty"` // rows that have to merge before it
	Checks   string   `json:"checks"`          // passed, pending, failed or none
	Findings int      `json:"findings"`        // open findings the review left
	// Blocked says why this row cannot be part of the press, "" when it can.
	Blocked string `json:"blocked,omitempty"`
}

// FactoryStackMergeRequest is POST /api/factory/merge-stack. Items are in merge
// order and complete: an item whose need has not merged comes after that need.
type FactoryStackMergeRequest struct {
	RequestID string                   `json:"requestId"`
	Strategy  string                   `json:"strategy"`
	Items     []FactoryStackMergeEntry `json:"items"`
}

// FactoryStackMergeEntry is one item as the person saw it.
type FactoryStackMergeEntry struct {
	ItemID          string `json:"itemId"`
	ExpectedVersion uint64 `json:"expectedVersion"`
	HeadSHA         string `json:"headSha"`
}

// FactoryStackMergeAnswer answers both routes that write: the items as they
// are now, in merge order.
type FactoryStackMergeAnswer struct {
	ID    string        `json:"id"`
	Items []FactoryItem `json:"items"`
}

// FactoryUsageWindow is the bounded time window a usage report covers.
type FactoryUsageWindow struct {
	Since time.Time `json:"since"`
	Until time.Time `json:"until"`
}

// FactoryUsageTotals is one scope's usage over the ledger. CostMicroUSD is an
// estimate in millionths of a US dollar over priced rows only; UnpricedTurns
// counts rows whose model has no known price, so an unpriced model's zero is
// never read as free. RequestsPartial and TokensPartial say the numeric totals
// exclude something (an older row with no request count, or an observed request
// with no provider usage report), while a complete zero stays a known zero.
type FactoryUsageTotals struct {
	// Turns counts agent turns (ledger rows that are not synthesis calls).
	Turns int `json:"turns"`
	// SynthesisCalls counts report synthesis calls, which spend provider
	// requests but are not agent turns.
	SynthesisCalls   int   `json:"synthesisCalls,omitempty"`
	Requests         int   `json:"requests"`
	RequestsPartial  bool  `json:"requestsPartial,omitempty"`
	PromptTokens     int64 `json:"promptTokens"`
	CompletionTokens int64 `json:"completionTokens"`
	ReasoningTokens  int64 `json:"reasoningTokens"`
	CacheReadTokens  int64 `json:"cacheReadTokens"`
	CacheWriteTokens int64 `json:"cacheWriteTokens"`
	TokensPartial    bool  `json:"tokensPartial,omitempty"`
	CostMicroUSD     int64 `json:"costMicroUsd"`
	UnpricedTurns    int   `json:"unpricedTurns,omitempty"`
	DurationMs       int64 `json:"durationMs"`
}

// FactoryUsageOutcome is one outcome's totals within a scope.
type FactoryUsageOutcome struct {
	Outcome string             `json:"outcome"`
	Totals  FactoryUsageTotals `json:"totals"`
}

// FactoryUsagePhase is one lifecycle stage's totals: implement, review,
// synthesis, or unattributed for a manual or older row.
type FactoryUsagePhase struct {
	Phase    string                `json:"phase"`
	Totals   FactoryUsageTotals    `json:"totals"`
	Outcomes []FactoryUsageOutcome `json:"outcomes"`
}

// FactoryUsageEffect is one effect's totals in one phase. A synthesis call and
// the effect's own turn are separate entries because their phases differ.
type FactoryUsageEffect struct {
	EffectID         string                `json:"effectId"`
	Phase            string                `json:"phase"`
	ApprovalRevision uint64                `json:"approvalRevision,omitempty"`
	Totals           FactoryUsageTotals    `json:"totals"`
	Outcomes         []FactoryUsageOutcome `json:"outcomes"`
}

// FactoryUsageGaps names what a report could not measure, so missing coverage
// stays visible instead of reading as zero.
type FactoryUsageGaps struct {
	// UnattributedTurns counts counted rows with no trusted dispatch driver: a
	// manual turn on an item's worker or an older metrics row. They are in the
	// item total and charged to no effect.
	UnattributedTurns int `json:"unattributedTurns,omitempty"`
	// UnknownRequestTurns counts counted rows whose request count was not
	// measured (an older agent's row).
	UnknownRequestTurns int `json:"unknownRequestTurns,omitempty"`
	// MissingUsageRequests counts observed provider requests with no provider
	// usage report.
	MissingUsageRequests int `json:"missingUsageRequests,omitempty"`
	// UnpricedTurns counts rows whose model had no stated price and no estimate.
	UnpricedTurns int `json:"unpricedTurns,omitempty"`
	// StaleTurns counts rows attributed to an approval revision older than the
	// item's current one; they stay visible and are marked stale.
	StaleTurns int `json:"staleTurns,omitempty"`
}

// FactoryUsageRepairCause is one journal-recorded repair cause and its count.
type FactoryUsageRepairCause struct {
	Kind  string `json:"kind"`
	Count int    `json:"count"`
}

// FactoryUsageTimeline is the item's time and repair evidence projected from its
// journal and timeline, not from the usage ledger.
type FactoryUsageTimeline struct {
	CIWaitSeconds   int64                     `json:"ciWaitSeconds"`
	PrePushMillis   int64                     `json:"prePushMillis,omitempty"`
	PrePushFailures int                       `json:"prePushFailures,omitempty"`
	Repairs         int                       `json:"repairs,omitempty"`
	RepairCauses    []FactoryUsageRepairCause `json:"repairCauses,omitempty"`
}

// FactoryItemUsage is GET /api/factory/items/{id}/usage. Account subscription
// quota is deliberately absent: it is account-wide (see /api/models/usage) and
// is never attributable to one item.
type FactoryItemUsage struct {
	ItemID           string               `json:"itemId"`
	Title            string               `json:"title,omitempty"`
	State            string               `json:"state,omitempty"`
	ApprovalRevision uint64               `json:"approvalRevision,omitempty"`
	Window           FactoryUsageWindow   `json:"window"`
	Totals           FactoryUsageTotals   `json:"totals"`
	Phases           []FactoryUsagePhase  `json:"phases"`
	Effects          []FactoryUsageEffect `json:"effects,omitempty"`
	Gaps             FactoryUsageGaps     `json:"gaps"`
	Timeline         FactoryUsageTimeline `json:"timeline"`
}

// FactoryUsageReport is GET /api/factory/usage: a bounded project/window
// projection across items, paginated. Totals covers every matched item in the
// window; Items is the page.
type FactoryUsageReport struct {
	ProjectRoot string             `json:"projectRoot,omitempty"`
	Window      FactoryUsageWindow `json:"window"`
	Totals      FactoryUsageTotals `json:"totals"`
	Items       []FactoryItemUsage `json:"items"`
	NextBefore  string             `json:"nextBefore,omitempty"`
	Truncated   bool               `json:"truncated,omitempty"`
}
