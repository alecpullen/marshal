package bridge

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// The factory item and its parts are contract types: web/bridge/contract
// declares them and both clients are generated from that declaration (F6
// decision 1). Each name below is an alias, so bridge code is unchanged and
// the journal's bytes stay exactly as they were — the declarations preserve
// field order, tags and the approval marshaller.

// The acceptance criterion vocabulary is contract's.
const (
	FactoryAcceptanceModeObserve  = contract.FactoryAcceptanceModeObserve
	FactoryAcceptanceModeRequired = contract.FactoryAcceptanceModeRequired
	FactoryAcceptanceMaxCriteria  = contract.FactoryAcceptanceMaxCriteria
)

// Why a pending check is not waited for, from contract.
const (
	FactoryNotWaitedLearned = contract.FactoryNotWaitedLearned
	FactoryNotWaitedChosen  = contract.FactoryNotWaitedChosen
)

// The brief decision sources, from contract.
const (
	FactoryBriefAssumed  = contract.FactoryBriefAssumed
	FactoryBriefAnswered = contract.FactoryBriefAnswered
)

type (
	// FactorySubagentOverrides is contract.FactorySubagentOverrides.
	FactorySubagentOverrides = contract.FactorySubagentOverrides
	// FactorySubagentSettings is contract.FactorySubagentSettings.
	FactorySubagentSettings = contract.FactorySubagentSettings
	// FactoryConfig is contract.FactoryConfig.
	FactoryConfig = contract.FactoryConfig
	// FactoryOCRConfig is contract.FactoryOCRConfig.
	FactoryOCRConfig = contract.FactoryOCRConfig
	// FactoryEscalation is contract.FactoryEscalation: the budget the factory
	// spends before a convergence or allowance stop reaches a person.
	FactoryEscalation = contract.FactoryEscalation
	// FactoryOCRProfile is contract.FactoryOCRProfile: one safe OCR profile
	// choice a project settings read offers.
	FactoryOCRProfile = contract.FactoryOCRProfile
	// FactoryOCRCoverage is contract.FactoryOCRCoverage.
	FactoryOCRCoverage = contract.FactoryOCRCoverage
	// FactoryOCRFailedItem is contract.FactoryOCRFailedItem.
	FactoryOCRFailedItem = contract.FactoryOCRFailedItem
	// FactoryOCRUsage is contract.FactoryOCRUsage.
	FactoryOCRUsage = contract.FactoryOCRUsage
	// FactoryOCRFinding is contract.FactoryOCRFinding.
	FactoryOCRFinding = contract.FactoryOCRFinding
	// FactoryOCRRun is contract.FactoryOCRRun.
	FactoryOCRRun = contract.FactoryOCRRun
	// FactoryOCRComparison is contract.FactoryOCRComparison.
	FactoryOCRComparison = contract.FactoryOCRComparison
	// FactoryOCRComparisonFinding is contract.FactoryOCRComparisonFinding.
	FactoryOCRComparisonFinding = contract.FactoryOCRComparisonFinding
	// FactoryOCRDisposition is contract.FactoryOCRDisposition.
	FactoryOCRDisposition = contract.FactoryOCRDisposition
	// FactoryPrePushCheck is contract.FactoryPrePushCheck.
	FactoryPrePushCheck = contract.FactoryPrePushCheck
	// FactoryPrePush is contract.FactoryPrePush.
	FactoryPrePush = contract.FactoryPrePush
	// FactoryPrePublishProfile is contract.FactoryPrePublishProfile: the frozen
	// descriptor of one approved verification profile.
	FactoryPrePublishProfile = contract.FactoryPrePublishProfile
	// FactoryVerificationEvidence is contract.FactoryVerificationEvidence.
	FactoryVerificationEvidence = contract.FactoryVerificationEvidence
	// FactoryCriterionEvidence is contract.FactoryCriterionEvidence: the
	// bounded typed evidence one acceptance criterion evaluation returned.
	FactoryCriterionEvidence = contract.FactoryCriterionEvidence
	// FactoryAcceptanceCriterion is contract.FactoryAcceptanceCriterion: one
	// structured acceptance criterion a draft declares.
	FactoryAcceptanceCriterion = contract.FactoryAcceptanceCriterion
	// FactoryResolvedAcceptanceCriterion is
	// contract.FactoryResolvedAcceptanceCriterion: a criterion with the profile
	// descriptor digest an approval froze.
	FactoryResolvedAcceptanceCriterion = contract.FactoryResolvedAcceptanceCriterion
	// FactoryDryRunAcceptanceCriterion is
	// contract.FactoryDryRunAcceptanceCriterion: resolved dry-run evidence for
	// one criterion.
	FactoryDryRunAcceptanceCriterion = contract.FactoryDryRunAcceptanceCriterion
	// FactoryVerificationProfileView is
	// contract.FactoryVerificationProfileView: one host-advertised profile a
	// draft or revision may select, without its command or path.
	FactoryVerificationProfileView = contract.FactoryVerificationProfileView
	// FactoryIssueRef is contract.FactoryIssueRef: the forge issue a draft was
	// planned from.
	FactoryIssueRef = contract.FactoryIssueRef
	// FactoryCreate is contract.FactoryCreate.
	FactoryCreate = contract.FactoryCreate
	// FactoryApproval is contract.FactoryApproval.
	FactoryApproval = contract.FactoryApproval
	// FactorySourceRef is contract.FactorySourceRef: a file at a ref, as a
	// create or an update names it (a request option, never journalled).
	FactorySourceRef = contract.FactorySourceRef
	// FactorySource is contract.FactorySource: where a draft's plan or spec was
	// read from.
	FactorySource = contract.FactorySource
	// FactorySourceRefresh is contract.FactorySourceRefresh: one field a
	// refreshSources update re-read.
	FactorySourceRefresh = contract.FactorySourceRefresh
	// FactoryPicture is contract.FactoryPicture: one picture an approved plan
	// is built from.
	FactoryPicture = contract.FactoryPicture
	// FactoryPictureUpload is contract.FactoryPictureUpload: a picture as a
	// client sends it with a draft.
	FactoryPictureUpload = contract.FactoryPictureUpload
	// FactoryShot is contract.FactoryShot: one rendered screen a round left
	// behind.
	FactoryShot = contract.FactoryShot
	// FactoryPictures is contract.FactoryPictures: the pictures an item shows.
	FactoryPictures = contract.FactoryPictures
	// FactorySecondLook is contract.FactorySecondLook: what quick decisions
	// said about an item's latest review.
	FactorySecondLook = contract.FactorySecondLook
	// FactoryNitSecondLook is contract.FactoryNitSecondLook: one nit's answer.
	FactoryNitSecondLook = contract.FactoryNitSecondLook
	// FactoryScreensLook is contract.FactoryScreensLook: one look at a round's
	// changed pictures.
	FactoryScreensLook = contract.FactoryScreensLook
	// FactoryScreensFault is contract.FactoryScreensFault: one confirmed fault
	// and the picture it is in.
	FactoryScreensFault = contract.FactoryScreensFault
	// FactoryGrant is contract.FactoryGrant.
	FactoryGrant = contract.FactoryGrant
	// FactoryWorker is contract.FactoryWorker.
	FactoryWorker = contract.FactoryWorker
	// FactoryPR is contract.FactoryPR.
	FactoryPR = contract.FactoryPR
	// FactoryCheckKey is contract.FactoryCheckKey.
	FactoryCheckKey = contract.FactoryCheckKey
	// FactoryCheck is contract.FactoryCheck.
	FactoryCheck = contract.FactoryCheck
	// FactoryOptionalCheck is contract.FactoryOptionalCheck.
	FactoryOptionalCheck = contract.FactoryOptionalCheck
	// FactoryChoice is contract.FactoryChoice.
	FactoryChoice = contract.FactoryChoice
	// FactoryCI is contract.FactoryCI.
	FactoryCI = contract.FactoryCI
	// FactoryReport is contract.FactoryReport.
	FactoryReport = contract.FactoryReport
	// FactoryReviewChoice is contract.FactoryReviewChoice.
	FactoryReviewChoice = contract.FactoryReviewChoice
	// FactoryPlanEvidence is contract.FactoryPlanEvidence.
	FactoryPlanEvidence = contract.FactoryPlanEvidence
	// FactoryReviewSkip is contract.FactoryReviewSkip.
	FactoryReviewSkip = contract.FactoryReviewSkip
	// FactoryPlanMatch is contract.FactoryPlanMatch.
	FactoryPlanMatch = contract.FactoryPlanMatch
	// FactoryReviewCommand is contract.FactoryReviewCommand.
	FactoryReviewCommand = contract.FactoryReviewCommand
	// FactoryBrief is contract.FactoryBrief: a draft in plain words, for the
	// person who approves it.
	FactoryBrief = contract.FactoryBrief
	// FactoryBriefDecision is contract.FactoryBriefDecision: one choice the
	// plan rests on.
	FactoryBriefDecision = contract.FactoryBriefDecision
	// FactoryBriefChange is contract.FactoryBriefChange: a person's new answer
	// to a decision.
	FactoryBriefChange = contract.FactoryBriefChange
	// FactoryDecisionChange is contract.FactoryDecisionChange: the payload of
	// a person's `change_decision` command.
	FactoryDecisionChange = contract.FactoryDecisionChange
	// FactoryCrewPick is contract.FactoryCrewPick: who one role of a draft is
	// given to.
	FactoryCrewPick = contract.FactoryCrewPick
	// FactoryCrewCommand is contract.FactoryCrewCommand: the payload of the
	// `set_crew` command.
	FactoryCrewCommand = contract.FactoryCrewCommand
	// FactoryCrewChoice is contract.FactoryCrewChoice: which roles of a draft
	// a person chose.
	FactoryCrewChoice = contract.FactoryCrewChoice
	// FactoryStepReport is contract.FactoryStepReport.
	FactoryStepReport = contract.FactoryStepReport
	// FactoryStepCommit is contract.FactoryStepCommit.
	FactoryStepCommit = contract.FactoryStepCommit
	// FindingAnswer is contract.FindingAnswer: a repeat review's answer about
	// one earlier finding.
	FindingAnswer = contract.FindingAnswer
	// FindingResponse is contract.FindingResponse: an implementer's answer to
	// one finding it was sent.
	FindingResponse = contract.FindingResponse
	// FactoryNarration is contract.FactoryNarration.
	FactoryNarration = contract.FactoryNarration
	// FactoryExcerpt is contract.FactoryExcerpt.
	FactoryExcerpt = contract.FactoryExcerpt
	// FactoryRound is contract.FactoryRound.
	FactoryRound = contract.FactoryRound
	// FactoryFlakyCheck is contract.FactoryFlakyCheck.
	FactoryFlakyCheck = contract.FactoryFlakyCheck
	// FactoryCheckRerun is contract.FactoryCheckRerun.
	FactoryCheckRerun = contract.FactoryCheckRerun
	// FactoryTargetWait is contract.FactoryTargetWait.
	FactoryTargetWait = contract.FactoryTargetWait
	// FactoryDelegatedTurn is contract.FactoryDelegatedTurn.
	FactoryDelegatedTurn = contract.FactoryDelegatedTurn
	// FactoryEffect is contract.FactoryEffect.
	FactoryEffect = contract.FactoryEffect
	// FactoryPublishPreparation is contract.FactoryPublishPreparation.
	FactoryPublishPreparation = contract.FactoryPublishPreparation
	// FactoryDirectCIRepair is contract.FactoryDirectCIRepair.
	FactoryDirectCIRepair = contract.FactoryDirectCIRepair
	// FactoryDirectCIRepairCheck is contract.FactoryDirectCIRepairCheck.
	FactoryDirectCIRepairCheck = contract.FactoryDirectCIRepairCheck
	// FactoryDirectCIRepairPair is contract.FactoryDirectCIRepairPair.
	FactoryDirectCIRepairPair = contract.FactoryDirectCIRepairPair
	// FactoryPreTurn is contract.FactoryPreTurn.
	FactoryPreTurn = contract.FactoryPreTurn
	// FactoryOutcome is contract.FactoryOutcome.
	FactoryOutcome = contract.FactoryOutcome
	// FactoryPublishRewind is contract.FactoryPublishRewind.
	FactoryPublishRewind = contract.FactoryPublishRewind
	// FactoryDecision is contract.FactoryDecision.
	FactoryDecision = contract.FactoryDecision
	// FactoryDeliveryChoice is contract.FactoryDeliveryChoice: the payload of
	// the `delivery_choice` command.
	FactoryDeliveryChoice = contract.FactoryDeliveryChoice
	// FactoryDeliveryRecord is contract.FactoryDeliveryRecord: the item's
	// durable record of the choice its person made.
	FactoryDeliveryRecord = contract.FactoryDeliveryRecord
	// FactoryItemStatus is contract.FactoryItemStatus: the status a client is
	// served beside the journal record. It is derived on request and never
	// stored, so it has no place in the journal.
	FactoryItemStatus = contract.FactoryItemStatus
	// FactoryWorkerStatus is contract.FactoryWorkerStatus.
	FactoryWorkerStatus = contract.FactoryWorkerStatus
	// FactoryPendingPlanChange is contract.FactoryPendingPlanChange: the plan
	// change waiting for the person, named on the item's status.
	FactoryPendingPlanChange = contract.FactoryPendingPlanChange
	// FactoryStatuses is contract.FactoryStatuses.
	FactoryStatuses = contract.FactoryStatuses
	// FactoryHealth is contract.FactoryHealth: how the factory's own machinery
	// is doing, served beside the journal routes.
	FactoryHealth = contract.FactoryHealth
	// FactoryProviderPause is contract.FactoryProviderPause: one model
	// provider the factory has paused for a limit.
	FactoryProviderPause = contract.FactoryProviderPause
	// FactoryProviderHold is contract.FactoryProviderHold: one model provider a
	// plan reading holds the factory off before any turn fails.
	FactoryProviderHold = contract.FactoryProviderHold
	// FactoryProviderPoolStatus is contract.FactoryProviderPoolStatus: one
	// provider profile's caps, reservations, requests in flight and capacity
	// wait as the health report serves them.
	FactoryProviderPoolStatus = contract.FactoryProviderPoolStatus
	// FactoryProvenance is contract.FactoryProvenance.
	FactoryProvenance = contract.FactoryProvenance
	// FactoryEvent is contract.FactoryEvent.
	FactoryEvent = contract.FactoryEvent
	// FactoryItem is contract.FactoryItem.
	FactoryItem = contract.FactoryItem
	// FactoryPlacement is contract.FactoryPlacement: the host the home
	// placed an item on at its first spawn.
	FactoryPlacement = contract.FactoryPlacement
	// FactoryHostReach is contract.FactoryHostReach: one host's reachability
	// as the home last knew it.
	FactoryHostReach = contract.FactoryHostReach
	// FactoryHostLoss is contract.FactoryHostLoss: the record a host_lost
	// history event carries.
	FactoryHostLoss = contract.FactoryHostLoss
	// FactoryUnpublished is contract.FactoryUnpublished: what a lost host
	// produced and the home had not published.
	FactoryUnpublished = contract.FactoryUnpublished
	// FactoryCommand is contract.FactoryCommand.
	FactoryCommand = contract.FactoryCommand
	// FactoryItemHold is contract.FactoryItemHold: the owner-record while a
	// person or agent holds an item.
	FactoryItemHold = contract.FactoryItemHold
	// FactoryHoldCommand is contract.FactoryHoldCommand: the payload of a hold
	// command.
	FactoryHoldCommand = contract.FactoryHoldCommand
	// FactoryHoldState is contract.FactoryHoldState.
	FactoryHoldState = contract.FactoryHoldState
	// FactoryMoveCommand is contract.FactoryMoveCommand: the payload of an
	// operator's move command.
	FactoryMoveCommand = contract.FactoryMoveCommand
	// FactoryHostSettings is contract.FactoryHostSettings.
	FactoryHostSettings = contract.FactoryHostSettings
	// FactoryBacklogCheck is contract.FactoryBacklogCheck: the background
	// check of review notes.
	FactoryBacklogCheck = contract.FactoryBacklogCheck
	// FactoryQuickDecisions is contract.FactoryQuickDecisions: the decision
	// model the factory's picture review asks yes/no questions.
	FactoryQuickDecisions = contract.FactoryQuickDecisions
	// FactoryHostCapacity is contract.FactoryHostCapacity: one host's answer
	// to the home's read-only capacity call.
	FactoryHostCapacity = contract.FactoryHostCapacity
	// FactoryProviderPool is contract.FactoryProviderPool: one named, ordered
	// list of inference routes a host offers an implementer.
	FactoryProviderPool = contract.FactoryProviderPool
	// FactoryProviderPoolRoute is contract.FactoryProviderPoolRoute: one route
	// of a pool, a canonical model ref and an optional thinking level.
	FactoryProviderPoolRoute = contract.FactoryProviderPoolRoute
	// FactoryModelGroup is contract.FactoryModelGroup: one model at several
	// providers.
	FactoryModelGroup = contract.FactoryModelGroup
	// FactoryGroupModel is contract.FactoryGroupModel: one provider's model in
	// a group.
	FactoryGroupModel = contract.FactoryGroupModel
	// FactoryPoolGroup is contract.FactoryPoolGroup: a group a pool draws its
	// routes from.
	FactoryPoolGroup = contract.FactoryPoolGroup
	// FactoryProviderBudget is contract.FactoryProviderBudget: the host-scoped
	// turn and request caps of one provider profile.
	FactoryProviderBudget = contract.FactoryProviderBudget
	// FactoryPoolChoice is contract.FactoryPoolChoice: one host pool's rows
	// for a priority and which one the next turn would take.
	FactoryPoolChoice = contract.FactoryPoolChoice
	// FactoryPoolChoiceRow is contract.FactoryPoolChoiceRow.
	FactoryPoolChoiceRow = contract.FactoryPoolChoiceRow
	// FactoryHostSettingsState is contract.FactoryHostSettingsState.
	FactoryHostSettingsState = contract.FactoryHostSettingsState
	// FactoryQueueStatus is contract.FactoryQueueStatus.
	FactoryQueueStatus = contract.FactoryQueueStatus
	// FactoryQueueEntry is contract.FactoryQueueEntry.
	FactoryQueueEntry = contract.FactoryQueueEntry
	// FactoryQueueNext is contract.FactoryQueueNext.
	FactoryQueueNext = contract.FactoryQueueNext
	// FactoryWorkerAsk is contract.FactoryWorkerAsk.
	FactoryWorkerAsk = contract.FactoryWorkerAsk
	// FactoryWorkerAskQuestion is contract.FactoryWorkerAskQuestion.
	FactoryWorkerAskQuestion = contract.FactoryWorkerAskQuestion
	// FactoryWorkerAskOption is contract.FactoryWorkerAskOption.
	FactoryWorkerAskOption = contract.FactoryWorkerAskOption
	// FactoryQueueCommand is contract.FactoryQueueCommand.
	FactoryQueueCommand = contract.FactoryQueueCommand
	// FactoryDiscardItem is contract.FactoryDiscardItem: one draft a discard
	// request ends, and the version the caller read it at.
	FactoryDiscardItem = contract.FactoryDiscardItem
	// FactoryDiscardRequest is contract.FactoryDiscardRequest.
	FactoryDiscardRequest = contract.FactoryDiscardRequest
	// FactoryDiscardResult is contract.FactoryDiscardResult.
	FactoryDiscardResult = contract.FactoryDiscardResult
	// FactorySetPriorityItem is contract.FactorySetPriorityItem: one item a
	// budgeted priority request moves, and the version the caller read it at.
	FactorySetPriorityItem = contract.FactorySetPriorityItem
	// FactorySetPriorityRequest is contract.FactorySetPriorityRequest:
	// POST /api/factory/priority's body.
	FactorySetPriorityRequest = contract.FactorySetPriorityRequest
	// FactorySetPriorityResult is contract.FactorySetPriorityResult: the items
	// it moved, in the request's order.
	FactorySetPriorityResult = contract.FactorySetPriorityResult
	// FactorySourcesRefreshRequest is contract.FactorySourcesRefreshRequest:
	// what a refresh of a draft's recorded sources says, which is the request id
	// and the version the caller read.
	FactorySourcesRefreshRequest = contract.FactorySourcesRefreshRequest
	// FactorySourcesRefreshResult is contract.FactorySourcesRefreshResult: the
	// draft as the refresh left it, and the fields whose file moved.
	FactorySourcesRefreshResult = contract.FactorySourcesRefreshResult
	// FactoryContentDigest is contract.FactoryContentDigest: the size and
	// digest of one item's plan and specification. A real create, replacement
	// or submission answers it beside each item and a dry run answers it
	// instead of the text.
	FactoryContentDigest = contract.FactoryContentDigest
	// FactoryRefusalView is contract.FactoryRefusalView: one refusal a dry run
	// reports on a plan, with the bridge's own reason.
	FactoryRefusalView = contract.FactoryRefusalView
	// FactoryDryRunItem is contract.FactoryDryRunItem: what one item of a dry
	// run would be stored as.
	FactoryDryRunItem = contract.FactoryDryRunItem
	// FactoryDryRunResult is contract.FactoryDryRunResult: a dry run's answer.
	FactoryDryRunResult = contract.FactoryDryRunResult
	// FactoryDefaultField is contract.FactoryDefaultField: one inheritable
	// field's effective value, the layer that supplied it, and the sentence a
	// stored default that does not validate is reported with.
	FactoryDefaultField = contract.FactoryDefaultField
	// FactoryRequiredField is contract.FactoryRequiredField: one field a draft
	// must state because nothing fills it.
	FactoryRequiredField = contract.FactoryRequiredField
	// FactoryDefaultsRepo is contract.FactoryDefaultsRepo: one repository a
	// draft may target.
	FactoryDefaultsRepo = contract.FactoryDefaultsRepo
	// FactoryDefaultsModel is contract.FactoryDefaultsModel: one model a route
	// may name.
	FactoryDefaultsModel = contract.FactoryDefaultsModel
	// FactoryDefaultsView is contract.FactoryDefaultsView: what a draft
	// inherits in one project, answered by the factory_defaults tool and
	// GET /api/factory/defaults.
	FactoryDefaultsView = contract.FactoryDefaultsView
	// FactoryEffectiveRoute is contract.FactoryEffectiveRoute: one stored route
	// in the canonical {model, thinking} shape.
	FactoryEffectiveRoute = contract.FactoryEffectiveRoute
	// FactoryEffectiveRouting is contract.FactoryEffectiveRouting: both of an
	// item's routes in that shape, computed on read and never journalled.
	FactoryEffectiveRouting = contract.FactoryEffectiveRouting
)

// factorySubagentFreeze is the resolved pair an approval revision records. It
// is computed outside the journal's lock and carried on the command that
// writes the revision, so the settings land in the same append as the
// approval they belong to.
type factorySubagentFreeze struct {
	implementer FactorySubagentSettings
	reviewer    FactorySubagentSettings
}

// FactoryDefaults are a project's default factory configuration. A handoff
// inherits every field it leaves unset.
//
// The type is the rule: a field that is not here can never be inherited.
// RepoID and ProjectRoot are absent because they say what the work item is
// about and which project it belongs to. Native, ImplementerAuto and
// NoRequiredCIAcknowledged are absent because their false is a meaningful
// choice, and the handoff's plain FactoryConfig cannot tell "unset" from
// "explicitly false".
// FactoryDefaults is contract.FactoryDefaults: the defaults a handoff inherits.
type FactoryDefaults = contract.FactoryDefaults

// The delegated turn's states. A waiting turn is not an outcome: the report it
// wrote is early. A continuation is journaled as prepared before anything is
// sent and as dispatched only after the journal says so, and the prompt itself
// is the last step — so a crash between the two writes leaves evidence the
// recovery path can read instead of a prompt that ran unrecorded.
const (
	factoryDelegatedWaiting    = "waiting"
	factoryDelegatedPrepared   = "prepared"
	factoryDelegatedDispatched = "dispatched"
	factoryDelegatedUncertain  = "uncertain"
	// factoryDelegatedAbandoned is a continuation an attestation settled: the
	// worker stopped, so its continuation has nothing left to send or reconcile.
	factoryDelegatedAbandoned = "abandoned"
)

// FactoryChild is one child of a worker session as that session's own status
// projects it. Its identity is the pair, never the id alone: child ids are
// session-local, so two worker sessions can both contain child 1 and must never
// be conflated.
//
// The workspace fields are the child's retained lifecycle evidence, mirrored
// from the agent's own SubagentWorkspace as JSON field names because web/ is
// standard-library-only and never imports the agent's types. An absent
// workspace object leaves every one of them empty, and an empty field is
// unknown rather than a zero-valued fact: a child that produced no commit has
// no Candidate, and a child whose integration never settled has no
// Integration. Empty Mode is what an older agent's projection looks like, which
// is why the integration check cannot tell such a child from one that never
// owned a workspace.
type FactoryChild struct {
	SessionID string `json:"sessionId"`
	ID        int64  `json:"id"`
	Label     string `json:"label,omitempty"`
	Status    string `json:"status"`
	// Terminal is true only for a state the projection names as finished.
	Terminal bool `json:"terminal"`
	// TaskKey names the plan task the child was bound to.
	TaskKey string `json:"taskKey,omitempty"`
	// Mode is the workspace mode the child ran in: isolated for its own
	// worktree and branch, shared for the parent's checkout. Empty for a child
	// with no recorded workspace.
	Mode string `json:"mode,omitempty"`
	// Branch is the child's own branch, and Candidate the commit it produced
	// there. Candidate is empty for a child that produced no commit.
	Branch    string `json:"branch,omitempty"`
	Candidate string `json:"candidateSha,omitempty"`
	// TargetBranch is the branch the child's work was to be integrated into.
	TargetBranch string `json:"targetBranch,omitempty"`
	// Integration is the retained integration state: intent, integrated,
	// no_changes, conflict, refused, unknown or discarded. Empty means no
	// record, which is never success.
	Integration string `json:"integration,omitempty"`
	// Reason explains the integration state, and is empty unless the record
	// explains its own outcome.
	Reason string `json:"reason,omitempty"`
}

// FactoryChildSession is one worker session's child projection: the children it
// reported, and whether it reported at all. Known is false when the bridge
// could not read the session's children — a missing session, an unsupported
// projection, or an ambiguous child identity — because an unread projection can
// never be read as a settled empty set.
type FactoryChildSession struct {
	SessionID string         `json:"sessionId"`
	Known     bool           `json:"known"`
	Children  []FactoryChild `json:"children,omitempty"`
}

// FactoryBaseAdvance says that commit To descends from commit From, as the
// bridge's own git read it: From is the base the journal recorded for the
// delivery PR, and To is the base the forge reports for it now.
type FactoryBaseAdvance struct {
	From string
	To   string
}

type FactoryObservation struct {
	Workers         []FactoryWorker `json:"workers"`
	RuntimeKnown    bool            `json:"runtimeKnown"`
	TurnIdle        bool            `json:"turnIdle"`
	ActiveWorkKnown bool            `json:"activeWorkKnown"`
	WorkIdle        bool            `json:"workIdle"`
	// LiveRuntimes names each of the item's workers that has a runtime in the
	// fleet right now, parked or not. RuntimeKnown cannot say this: when every
	// matched worker is parked it is set by the idle shortcut, with no runtime
	// behind it. A worker whose resume failed and whose runtime stop was not
	// confirmed is still recorded parked but has one, and only this field tells
	// the two apart. It is bridge-internal and never serialized.
	LiveRuntimes []string `json:"-"`
	// AbsentWorkers names each worker the journal records as unparked whose
	// agent the registry accounts for, whose runtime the fleet does not hold
	// (a restart took its process), and whose agent is marked interrupted. Such
	// a worker is running nothing: it has no process to confirm idle, so
	// RuntimeKnown stays false for it, and it is the controller's to park rather
	// than a decision for a person. It is bridge-internal and never serialized.
	AbsentWorkers []string `json:"-"`
	// StaleWorkers names each worker whose agent runs a marshal build older
	// than the daemon's (fast restart, R4 decision 2). The controller parks it
	// at its item's next step boundary, with ResumeTo naming the step the
	// derivation would send next, and that step resumes it on the new build: no
	// round, grant or decision is used. It is bridge-internal and never
	// serialized.
	StaleWorkers []string `json:"-"`
	// Children is each live worker session's own child projection, keyed by the
	// session that reported it: child ids are session-local, so a child is the
	// pair and never the id alone. A session whose projection could not be read
	// is present with Known false, which is unknown work rather than an empty
	// settled set.
	Children   []FactoryChildSession `json:"children,omitempty"`
	HeadSHA    string                `json:"headSha"`
	TreeSHA    string                `json:"treeSha"`
	BaseSHA    string                `json:"baseSha"`
	RemoteHead string                `json:"remoteHead"`
	Dirty      bool                  `json:"dirty"`
	PR         *FactoryPR            `json:"pr"`
	CI         *FactoryCI            `json:"ci"`
	Error      string                `json:"error"`
	// ErrorCause is the error Error was written from, kept so the scheduler
	// can tell a forge outage or a rate limit from a rejected credential. It
	// is bridge-internal and never serialized.
	ErrorCause error     `json:"-"`
	ObservedAt time.Time `json:"observedAt"`
	// TargetHead is the head of the item's target branch as the remote has it
	// now. It is read only while the delivery PR conflicts with that branch, or
	// while an update to a target that moved waits to run, because only a
	// repair of that conflict or that update merges it; otherwise it is empty.
	TargetHead string `json:"targetHead,omitempty"`
	// BaseAdvance is the bridge's git proof that the base the forge reports
	// for an unstacked delivery PR descends from the base the journal recorded
	// for it: the target branch moved forward under the pull request, and a
	// forge reports a pull request's base as the target's tip at its last
	// synchronisation. It is read only when that is the one difference the
	// observation shows (factoryBaseAdvanceCandidate), and it is nil when the
	// ancestry could not be established. It is bridge-internal and never
	// serialized.
	BaseAdvance *FactoryBaseAdvance `json:"-"`
	// BaseUnproven is set instead when the one difference is there but git could
	// not say whether the base descends: a refresh that failed, or a commit the
	// mirror does not have yet. It is no disproof, so the controller waits for a
	// later pass (factoryBaseProofPatience) and does not stop the item. It is
	// bridge-internal and never serialized.
	BaseUnproven bool `json:"-"`
	// HeadAdvance is the bridge's git proof that the head the forge reports for
	// the delivery PR descends from the head the journal recorded for it: a push
	// on top of the factory's own head, which the factory adopts as the item's
	// own work (design D2). It is read only when that is the one difference the
	// observation shows (factoryHeadAdvanceCandidate), and it is nil when git
	// could not prove the descent — a head that does not descend from the
	// recorded one, or one the mirror could not settle, is the person's and
	// stops the item as it always did. It is bridge-internal and never
	// serialized.
	HeadAdvance *FactoryBaseAdvance `json:"-"`
	// HeadMergedTarget is set with HeadAdvance when git also proved the new head
	// is only a clean merge of the target branch into the recorded one, so the
	// review of the recorded head describes it. It is bridge-internal and never
	// serialized.
	HeadMergedTarget bool `json:"-"`
	// Branch is the branch the implementer's checkout has checked out, empty
	// when HEAD is detached (a rebase detaches it) or the read failed.
	// InProgress says the checkout is in the middle of a rebase or a merge.
	// Both are bridge-internal and never serialized.
	Branch     string `json:"-"`
	InProgress bool   `json:"-"`
	// CheckReRunnable says the item's forge offers a failed check's failed
	// jobs re-run, read from the forge's optional interface, so the controller
	// confirms a failed check before sending the item back (design D6). It is
	// bridge-internal and never serialized.
	CheckReRunnable bool `json:"-"`
	// CheckFreshRunnable says the item's forge offers a fresh CI run of the
	// item's head merged with the target as it is now, read from the forge's
	// optional interface, so the controller asks for one instead of re-running
	// in place a failure whose run merged an older target (design D6,
	// fresh-ci-run). It is bridge-internal and never serialized.
	CheckFreshRunnable bool `json:"-"`
	// CheckFreshCommit says the forge offers no fresh run and the factory can push an
	// empty commit to the item's branch to start one. It is bridge-internal and never
	// serialized.
	CheckFreshCommit bool `json:"-"`
	// BaseMissing says the repository was read and has no branch with the item's
	// target name, which an empty BaseSHA alone does not say. It is
	// bridge-internal and never serialized.
	BaseMissing bool `json:"-"`
	// TargetFailed names the failed checks of the newest round that the head of
	// the branch the item's pull request merges into also fails, read when the
	// forge can say. The item waits on that branch rather than starting a round
	// (design D6). It is bridge-internal and never serialized.
	TargetFailed []FactoryCheckKey `json:"-"`
	// TargetChecked says this observation asked the head of the branch the
	// item's pull request merges into about the round's failed checks. It is
	// true even when that head or the check could not be read, so an empty
	// TargetFailed with TargetChecked true is an answer that the branch does not
	// share the failure (design D6). It is bridge-internal and never serialized.
	TargetChecked bool `json:"-"`
	// TargetCheckHead is the head of the branch the item's pull request merges
	// into, read for that check, kept apart from TargetHead, which is read only
	// for a conflict or an update. It is bridge-internal and never serialized.
	TargetCheckHead string `json:"-"`
}

// Approval authority origin values, recorded in provenance so an entry says
// where the authority it acted under came from. Standing authority is what the
// store itself holds — a grant's approvalAuthority, or a built-in project or
// session default; verified_user_directed is a built-in operation admitted with
// a receipt this bridge minted for exactly that operation and no other attempt
// consumed, which is the only way a person's direction becomes evidence here.
//
// An external client's claim has no origin value: its entry names the client id
// and claims no more than the grant it acted under, so the absence of an origin
// is what distinguishes a client assertion from verified direction.
const (
	factoryAuthorityOriginStanding             = "standing"
	factoryAuthorityOriginVerifiedUserDirected = "verified_user_directed"
)

// factoryPrincipal is the server-authenticated MCP client behind a factory
// mutation. It is an argument threaded by the caller, never a field on a
// request type: neither the REST payload nor an MCP argument can name it, and
// the authority it carries is read from the stored grant while the policy lock
// is held.
//
// RequestID is the identity the client sent, not the journal's: every service
// entry point scopes it into the journal namespace and keeps the original here
// so provenance names what the client asked for.
//
// A built-in session's principal fills the instance, session, worker and role
// instead of ClientID, and its authority origin says the store held it. Every
// one of those fields is empty for a client, so its scope and its provenance
// are the ones it has always had.
type factoryPrincipal struct {
	ClientID  string
	ProjectID string
	Action    string
	RequestID string
	Authority string

	InstanceID      string
	SessionID       string
	WorkerID        string
	Role            string
	ThreadID        string
	AuthorityOrigin string
	// MergeStanding is the record the standing merge authority this operation
	// ran under was made of, when it ran under one. The journal words it into
	// the merge's history entry, so a standing merge can be told apart from a
	// confirmed one afterwards (factory-manager design D6, decision 6). It is
	// set by the admission, never by a caller.
	MergeStanding *MergeStandingGrant
	// Actor is who made this request (who-did-what D3): the person the
	// operator's proxy named, the socket's owner, an MCP client, a session, or
	// an unidentified caller. A Studio request carries an actor and nothing
	// else, so it is attribution and never authority — the paths only a person
	// may take ask authorized(), not p != nil.
	Actor Actor
	// ActorFor is the person an agent's hold acts for, when that is known.
	ActorFor string
}

// authorized reports whether this principal carries authority: an MCP client,
// or a verified built-in session. Only an admission fills Action, ClientID or
// the session fields, so a Studio request — whose principal carries an Actor
// and nothing else — is false here: it says who acted, not what they were
// admitted under.
func (p *factoryPrincipal) authorized() bool {
	if p == nil {
		return false
	}
	return strings.TrimSpace(p.Action) != "" ||
		strings.TrimSpace(p.ClientID) != "" || strings.TrimSpace(p.SessionID) != "" ||
		strings.TrimSpace(p.InstanceID) != ""
}

// provenance renders the attribution a journal entry carries. decisionID names
// the question an answer resolved and is empty for every other action.
func (p *factoryPrincipal) provenance(decisionID string) *FactoryProvenance {
	if p == nil {
		return nil
	}
	return &FactoryProvenance{
		ClientID:        p.ClientID,
		ProjectID:       p.ProjectID,
		Action:          p.Action,
		RequestID:       p.RequestID,
		Authority:       p.Authority,
		DecisionID:      decisionID,
		InstanceID:      p.InstanceID,
		SessionID:       p.SessionID,
		WorkerID:        p.WorkerID,
		Role:            p.Role,
		AuthorityOrigin: p.AuthorityOrigin,
		Actor:           p.journalledActor(),
		ThreadID:        p.ThreadID,
	}
}

// journalledActor is the actor a journal entry names, or nil when there is none
// to name. An entry written by a path that records no actor marshals exactly
// as it always did.
func (p *factoryPrincipal) journalledActor() *Actor {
	if p == nil || strings.TrimSpace(string(p.Actor.Kind)) == "" {
		return nil
	}
	actor := p.Actor
	return &actor
}

// event is one journaled entry attributed to p. A nil principal produces
// exactly the entry the Studio surfaces have always written, so a legacy
// journal keeps its bytes.
func (p *factoryPrincipal) event(kind, message, decisionID string, now time.Time) FactoryEvent {
	return FactoryEvent{At: now, Kind: kind, Message: message, Provenance: p.provenance(decisionID)}
}

// scoped is the journal's request identity for a request this principal sent.
//
// A built-in session is scoped by the association that authenticated it —
// instance, project, session and, when it names one, worker — so two sessions
// in one project can use the same request id without colliding, while one
// session retrying is still one operation. An MCP client keeps exactly the
// identity it has always had.
func (p *factoryPrincipal) scoped(requestID string) string {
	if p.InstanceID != "" || p.SessionID != "" {
		return marshalScopedRequestID(p.InstanceID, p.ProjectID, p.SessionID, p.WorkerID, requestID)
	}
	return factoryScopedRequestID(p.ClientID, requestID)
}

// marshalRequestPrefix begins the journal identity of every request a built-in
// Marshal session sent.
const marshalRequestPrefix = "marshal:"

// marshalScopedRequestID is the journal identity of one built-in session's
// request. The separator is a NUL, so no concatenation of two different scopes
// can produce one identity.
func marshalScopedRequestID(instanceID, projectID, sessionID, workerID, requestID string) string {
	h := sha256.Sum256([]byte(strings.Join([]string{instanceID, projectID, sessionID, workerID, requestID}, "\x00")))
	return marshalRequestPrefix + hex.EncodeToString(h[:])
}

// principal is the journaled identity of one mutation a verified built-in
// session performed: the scope its request identity is namespaced by and the
// attribution it is recorded under.
//
// Its authority is the one the stored access carries for the capability being
// used — the run controls have their own, and every other capability reads
// approval's — so an operation is decided and journalled under the authority
// that admitted it. Its origin is standing, because the store, not the caller,
// holds that authority.
func (b MarshalSessionBinding) principal(capability string, access MarshalFactoryAccess) factoryPrincipal {
	authority := ""
	if chosen := marshalAuthorityFor(access, capability); chosen != nil {
		authority = *chosen
	}
	return factoryPrincipal{
		InstanceID:      b.InstanceID,
		ProjectID:       b.ProjectID,
		SessionID:       b.SessionID,
		WorkerID:        b.WorkerID,
		Role:            b.Role,
		ThreadID:        b.ThreadID,
		Action:          capability,
		Authority:       authority,
		AuthorityOrigin: factoryAuthorityOriginStanding,
	}
}

// FactoryPlanHash binds exact plan and spec bytes, including whitespace.
func FactoryPlanHash(plan, spec string) string { return factoryPlanHash(plan, spec) }
