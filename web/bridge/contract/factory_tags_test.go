package contract

import (
	"encoding/json"
	"reflect"
	"testing"
)

// factoryJSONTags pins the JSON tag of every field of every type
// contract/factory.go declares.
//
// The tags are a wire format and, for a work item, a durable one: the journal
// stores the item re-marshalled, and replayRecord re-marshals each record and
// byte-compares it against the payload it read, so a renamed tag makes the
// journal unreadable and webbridge refuses to start on an upgraded store. Both
// generated clients post and decode these keys too, so a rename breaks them
// against a bridge from the previous release.
//
// The fixture round trip in fixture_test.go does not catch this: a rename that
// also rewrites test/contract/factory.json round trips, and the currency tests
// then regenerate both clients to the new key, so nothing fails until a journal
// or an older client is met. This table is the independent record the
// generators do not hold, so a rename fails here first.
//
// Adding a field is a deliberate edit to this table as well: the test fails on
// a field it does not list, and on an entry the type no longer has.
var factoryJSONTags = map[reflect.Type]map[string]string{
	reflect.TypeOf(FactoryBrief{}):                       {"Changes": "changes,omitempty", "Decisions": "decisions,omitempty", "LeftOut": "leftOut,omitempty", "Notice": "notice,omitempty", "Problem": "problem,omitempty", "Risk": "risk,omitempty"},
	reflect.TypeOf(FactoryBriefChange{}):                 {"Answer": "answer", "At": "at", "By": "by,omitempty"},
	reflect.TypeOf(FactoryBriefDecision{}):               {"Answer": "answer", "Change": "change,omitempty", "ID": "id", "Options": "options,omitempty", "Question": "question", "Source": "source,omitempty", "Why": "why,omitempty"},
	reflect.TypeOf(FactoryDecisionChange{}):              {"Answer": "answer", "ID": "id"},
	reflect.TypeOf(FactoryRouteSet{}):                    {"FollowUpReviewer": "followUpReviewer,omitempty", "Implementer": "implementer,omitempty", "ImplementerDefault": "implementerDefault,omitempty", "Reviewer": "reviewer,omitempty", "ReviewerDefault": "reviewerDefault,omitempty"},
	reflect.TypeOf(FactoryRouteRoleChange{}):             {"From": "from", "Role": "role", "To": "to"},
	reflect.TypeOf(FactoryRouteChangeResult{}):           {"Changed": "changed", "Refused": "refused", "Results": "results", "Skipped": "skipped", "Unchanged": "unchanged"},
	reflect.TypeOf(FactoryRouteChangeRequest{}):          {"ItemIDs": "itemIds,omitempty", "ProjectRoot": "projectRoot,omitempty", "Reason": "reason,omitempty", "RequestID": "requestId,omitempty", "Routes": "routes"},
	reflect.TypeOf(FactoryRouteChange{}):                 {"Error": "error,omitempty", "ItemID": "itemId", "Outcome": "outcome", "Revision": "revision,omitempty", "Roles": "roles,omitempty"},
	reflect.TypeOf(BacklogCheck{}):                       {"Answer": "answer", "At": "at", "Commit": "commit", "Judged": "judged,omitempty", "Model": "model", "Of": "of,omitempty", "Reason": "reason"},
	reflect.TypeOf(BacklogCheckStatus{}):                 {"Checked": "checked", "Closed": "closed", "Closes": "closes", "On": "on", "Suggested": "suggested", "Unchecked": "unchecked", "Waiting": "waiting,omitempty"},
	reflect.TypeOf(BacklogEntry{}):                       {"Check": "check,omitempty", "CreatedAt": "createdAt", "ID": "id", "Links": "links,omitempty", "Note": "note,omitempty", "Notes": "notes,omitempty", "Priority": "priority,omitempty", "ProjectRoot": "projectRoot", "Rank": "rank", "Source": "source", "Started": "started,omitempty", "State": "state", "Tags": "tags,omitempty", "Title": "title", "UpdatedAt": "updatedAt", "Version": "version"},
	reflect.TypeOf(BacklogEntryCreate{}):                 {"Links": "links,omitempty", "Notes": "notes,omitempty", "Priority": "priority,omitempty", "ProjectRoot": "projectRoot", "RequestID": "requestId", "Tags": "tags,omitempty", "Title": "title"},
	reflect.TypeOf(BacklogEntryUpdate{}):                 {"After": "after,omitempty", "Before": "before,omitempty", "ExpectedVersion": "expectedVersion", "Links": "links,omitempty", "Note": "note,omitempty", "Notes": "notes,omitempty", "Priority": "priority,omitempty", "RequestID": "requestId", "State": "state,omitempty", "Tags": "tags,omitempty", "Title": "title,omitempty"},
	reflect.TypeOf(BacklogLink{}):                        {"Kind": "kind", "Ref": "ref", "Title": "title,omitempty"},
	reflect.TypeOf(BacklogNote{}):                        {"Also": "also,omitempty", "Area": "area", "Entry": "entry", "Line": "line,omitempty", "Path": "path,omitempty", "Severity": "severity,omitempty"},
	reflect.TypeOf(BacklogNoteArea{}):                    {"Area": "area", "Files": "files,omitempty", "Open": "open", "ShouldFix": "shouldFix"},
	reflect.TypeOf(BacklogNoteFile{}):                    {"Path": "path,omitempty", "Rows": "rows"},
	reflect.TypeOf(BacklogNotes{}):                       {"Areas": "areas", "Files": "files,omitempty", "Next": "next,omitempty", "Notes": "notes", "Total": "total"},
	reflect.TypeOf(BacklogNotesClose{}):                  {"IDs": "ids", "ProjectRoot": "projectRoot", "Reason": "reason", "RequestID": "requestId"},
	reflect.TypeOf(BacklogNotesClosed{}):                 {"Closed": "closed", "Skipped": "skipped"},
	reflect.TypeOf(BacklogSource{}):                      {"ClientID": "clientId,omitempty", "Kind": "kind"},
	reflect.TypeOf(BacklogStart{}):                       {"DraftID": "draftId,omitempty", "ItemID": "itemId,omitempty"},
	reflect.TypeOf(EditSnapshot{}):                       {"BaseCommit": "baseCommit", "Files": "files", "SHA256": "sha256"},
	reflect.TypeOf(FactoryAcceptance{}):                  {"AcceptedAt": "acceptedAt", "DecisionID": "decisionId", "Findings": "findings", "HeadSHA": "headSha", "Provenance": "provenance,omitempty", "Reason": "reason"},
	reflect.TypeOf(FactoryAcceptanceCriterion{}):         {"Assertion": "assertion", "CaseID": "caseId", "ID": "id", "Mode": "mode", "Profile": "profile"},
	reflect.TypeOf(FactoryApproval{}):                    {"AcceptanceCriteria": "acceptanceCriteria,omitempty", "AcceptanceCriteriaDigest": "acceptanceCriteriaDigest,omitempty", "ApprovedAt": "approvedAt", "Config": "config", "EditSnapshot": "editSnapshot,omitempty", "ImplementerPoolRoutes": "implementerPoolRoutes,omitempty", "ImplementerSubagents": "implementerSubagents,omitempty", "Pictures": "pictures,omitempty", "Plan": "plan", "PlanFrom": "planFrom,omitempty", "PlanHash": "planHash", "PrePublish": "prePublish,omitempty", "ReviewerPoolRoutes": "reviewerPoolRoutes,omitempty", "ReviewerSubagents": "reviewerSubagents,omitempty", "Revision": "revision", "RouteOnly": "routeOnly,omitempty", "Spec": "spec", "SpecFrom": "specFrom,omitempty"},
	reflect.TypeOf(FactoryPicture{}):                     {"About": "about,omitempty", "Bytes": "bytes", "Name": "name", "SHA256": "sha256"},
	reflect.TypeOf(FactoryPictureUpload{}):               {"About": "about,omitempty", "Data": "data", "Name": "name"},
	reflect.TypeOf(FactoryShot{}):                        {"After": "after,omitempty", "Before": "before,omitempty", "Case": "case", "Screen": "screen", "Theme": "theme", "Width": "width"},
	reflect.TypeOf(FactoryPictures{}):                    {"Approved": "approved", "Round": "round,omitempty", "Shots": "shots"},
	reflect.TypeOf(FactorySecondLook{}):                  {"Mode": "mode", "Nits": "nits", "Round": "round,omitempty", "Screens": "screens,omitempty"},
	reflect.TypeOf(FactoryNitSecondLook{}):               {"Index": "index", "Raised": "raised", "Serious": "serious", "Title": "title"},
	reflect.TypeOf(FactoryScreensLook{}):                 {"Changed": "changed", "Faults": "faults", "Looked": "looked", "Mode": "mode", "Round": "round"},
	reflect.TypeOf(FactoryScreensFault{}):                {"Problem": "problem", "Shot": "shot", "Sure": "sure,omitempty"},
	reflect.TypeOf(FactoryAssessment{}):                  {"Fresh": "fresh", "InputDigest": "inputDigest", "ObservedAt": "observedAt", "Source": "source,omitempty", "Status": "status", "Summary": "summary,omitempty"},
	reflect.TypeOf(FactoryCI{}):                          {"Checks": "checks", "ChecksRefused": "-", "Complete": "complete", "HeadSHA": "headSha", "Kinds": "kinds,omitempty", "ObservedAt": "observedAt"},
	reflect.TypeOf(FactoryCheck{}):                       {"Awaits": "awaits,omitempty", "CompletedAt": "completedAt,omitempty", "Conclusion": "conclusion", "ID": "id", "Idle": "idle,omitempty", "Key": "key", "LogRef": "logRef,omitempty", "LogTail": "logTail", "NotWaited": "notWaited,omitempty", "ObservedAt": "observedAt", "RunBase": "runBase,omitempty", "SHA": "sha", "StartedAt": "startedAt,omitempty", "Status": "status", "URL": "url"},
	reflect.TypeOf(FactoryCheckKey{}):                    {"AppID": "appId", "Kind": "kind", "Name": "name"},
	reflect.TypeOf(FactoryChoice{}):                      {"Detail": "detail,omitempty", "Label": "label", "Recommended": "recommended,omitempty"},
	reflect.TypeOf(FactoryCommand{}):                     {"AcceptanceCriteriaFreeze": "-", "AdditionalMerges": "additionalMerges,omitempty", "ConfigFreeze": "-", "AdditionalRounds": "additionalRounds", "Answer": "answer", "Close": "close,omitempty", "Completion": "completion,omitempty", "ConfirmPreviousWorkerStopped": "confirmPreviousWorkerStopped", "Crew": "crew,omitempty", "DecisionChange": "decisionChange,omitempty", "CrewFreeze": "-", "DecisionID": "decisionId", "Delivery": "delivery,omitempty", "ExpectedVersion": "expectedVersion", "FollowUpReviewerRouting": "followUpReviewerRouting,omitempty", "Head": "head,omitempty", "Hold": "hold,omitempty", "ImplementerFreeze": "-", "ImplementerPoolFreeze": "-", "ReviewerPoolFreeze": "-", "ImplementerRouting": "implementerRouting", "Kind": "kind", "Move": "move,omitempty", "PrePublishFreeze": "-", "Review": "review,omitempty", "Queue": "queue,omitempty", "Reason": "reason", "Replacement": "replacement", "RequestID": "requestId", "ReviewerFreeze": "-", "ReviewerRouting": "reviewerRouting", "Revision": "revision,omitempty", "SettingsVersion": "settingsVersion,omitempty"},
	reflect.TypeOf(FactoryCrewPick{}):                    {"Default": "default,omitempty", "Pool": "pool,omitempty", "Route": "route,omitempty"},
	reflect.TypeOf(FactoryCrewCommand{}):                 {"FollowUpReviewer": "followUpReviewer,omitempty", "Implementer": "implementer,omitempty", "Reviewer": "reviewer,omitempty"},
	reflect.TypeOf(FactoryCrewChoice{}):                  {"At": "at", "By": "by,omitempty", "Implementer": "implementer,omitempty", "Reviewer": "reviewer,omitempty"},
	reflect.TypeOf(FactoryCloseCommand{}):                {"ClosePR": "closePR"},
	reflect.TypeOf(FactoryItemHold{}):                    {"AskedAt": "askedAt,omitempty", "For": "for,omitempty", "Head": "head,omitempty", "ID": "id", "Owner": "owner", "PushedAt": "pushedAt,omitempty", "PushedHead": "pushedHead,omitempty", "Reason": "reason", "Since": "since", "State": "state", "Until": "until,omitempty"},
	reflect.TypeOf(FactoryHoldCommand{}):                 {"For": "for,omitempty", "HoldID": "holdId,omitempty", "Mode": "mode,omitempty", "StopStep": "stopStep,omitempty", "Until": "until,omitempty"},
	reflect.TypeOf(FactoryMoveCommand{}):                 {"Host": "host"},
	reflect.TypeOf(FactoryCompletion{}):                  {"Assessment": "assessment,omitempty", "Batch": "batch,omitempty", "Links": "links,omitempty", "Records": "records,omitempty", "Stack": "stack,omitempty", "Status": "status", "StopState": "stopState,omitempty"},
	reflect.TypeOf(FactoryStackMerge{}):                  {"AfterEffect": "afterEffect,omitempty", "At": "at", "By": "by", "ID": "id", "Items": "items", "Reason": "reason,omitempty", "Revision": "revision", "State": "state", "Strategy": "strategy"},
	reflect.TypeOf(FactoryStackMergeItem{}):              {"ItemID": "itemId", "Number": "number", "Title": "title"},
	reflect.TypeOf(FactoryStackPreview{}):                {"Blocked": "blocked,omitempty", "Rows": "rows"},
	reflect.TypeOf(FactoryStackPreviewRow{}):             {"Blocked": "blocked,omitempty", "Checks": "checks", "Findings": "findings", "HeadSHA": "headSha", "ItemID": "itemId", "Needs": "needs,omitempty", "Number": "number", "Title": "title", "URL": "url,omitempty", "Version": "version"},
	reflect.TypeOf(FactoryStackMergeRequest{}):           {"Items": "items", "RequestID": "requestId", "Strategy": "strategy"},
	reflect.TypeOf(FactoryStackMergeEntry{}):             {"ExpectedVersion": "expectedVersion", "HeadSHA": "headSha", "ItemID": "itemId"},
	reflect.TypeOf(FactoryStackMergeAnswer{}):            {"ID": "id", "Items": "items"},
	reflect.TypeOf(FactoryCompletionCommand{}):           {"CompleteAfter": "completeAfter,omitempty", "Link": "link,omitempty", "PRs": "prs,omitempty", "RunChoice": "runChoice,omitempty", "Strategy": "strategy,omitempty"},
	reflect.TypeOf(FactoryCompletionPR{}):                {"BaseRef": "baseRef", "ForgeID": "forgeId,omitempty", "HeadSHA": "headSha", "NodeID": "nodeId", "Number": "number", "RepoID": "repoId"},
	reflect.TypeOf(FactoryCompletionRecord{}):            {"Actor": "actor", "Assessment": "assessment,omitempty", "At": "at", "Criteria": "criteria", "Goal": "goal", "ID": "id", "Links": "links", "RunChoice": "runChoice,omitempty"},
	reflect.TypeOf(FactoryConfig{}):                      {"CIPollSeconds": "ciPollSeconds", "CIWaitSeconds": "ciWaitSeconds", "EarlyStart": "earlyStart,omitempty", "Escalation": "escalation,omitempty", "ExpectedChecks": "expectedChecks", "FollowUpReviewerRouting": "followUpReviewerRouting,omitempty", "HostID": "hostId", "ImplementerAuto": "implementerAuto", "ImplementerFollows": "implementerFollows,omitempty", "ImplementerPool": "implementerPool,omitempty", "ReviewerPool": "reviewerPool,omitempty", "ImplementerRouting": "implementerRouting", "ImplementerSubagents": "implementerSubagents,omitempty", "MaxMerges": "maxMerges,omitempty", "MaxRounds": "maxRounds", "Native": "native", "NoRequiredCIAcknowledged": "noRequiredCiAcknowledged", "OCR": "ocr,omitempty", "PrePublishProfile": "prePublishProfile,omitempty", "PrePushCheck": "prePushCheck,omitempty", "ProjectRoot": "projectRoot", "RepoID": "repoId", "ReviewerFollows": "reviewerFollows,omitempty", "ReviewerInstructions": "reviewerInstructions", "ReviewerRouting": "reviewerRouting", "ReviewerSubagents": "reviewerSubagents,omitempty", "TargetBranch": "targetBranch", "Touches": "touches,omitempty", "Workspace": "workspace"},
	reflect.TypeOf(FactoryEscalation{}):                  {"FallbackRounds": "fallbackRounds,omitempty", "ImplementerFallback": "implementerFallback,omitempty", "Rounds": "rounds,omitempty"},
	reflect.TypeOf(FactoryOCRConfig{}):                   {"Digest": "digest,omitempty", "Mode": "mode,omitempty", "Model": "model,omitempty", "Origin": "origin,omitempty", "Profile": "profile,omitempty", "Version": "version,omitempty"},
	reflect.TypeOf(FactoryOCRCoverage{}):                 {"Completed": "completed,omitempty", "CompletedPaths": "completedPaths,omitempty", "Excluded": "excluded,omitempty", "ExcludedPaths": "excludedPaths,omitempty", "Failed": "failed,omitempty", "FailedItems": "failedItems,omitempty", "Reused": "reused,omitempty", "Selected": "selected", "Waived": "waived,omitempty"},
	reflect.TypeOf(FactoryOCRFailedItem{}):               {"Classification": "classification,omitempty", "Path": "path,omitempty", "Reason": "reason,omitempty"},
	reflect.TypeOf(FactoryOCRFinding{}):                  {"Category": "category,omitempty", "EndLine": "endLine,omitempty", "Explanation": "explanation,omitempty", "ID": "id,omitempty", "Path": "path,omitempty", "Severity": "severity", "StartLine": "startLine,omitempty"},
	reflect.TypeOf(FactoryOCRComparisonFinding{}):        {"Category": "category,omitempty", "EndLine": "endLine,omitempty", "Explanation": "explanation,omitempty", "Path": "path,omitempty", "Severity": "severity,omitempty", "StartLine": "startLine,omitempty"},
	reflect.TypeOf(FactoryOCRComparison{}):               {"AfterSessionID": "afterSessionId,omitempty", "BeforeSessionID": "beforeSessionId,omitempty", "New": "new,omitempty", "NotReviewed": "notReviewed,omitempty", "Persisting": "persisting,omitempty", "ReasonCode": "reasonCode,omitempty", "Resolved": "resolved,omitempty", "State": "state"},
	reflect.TypeOf(FactoryOCRRun{}):                      {"ApprovalRevision": "approvalRevision", "BaseSHA": "baseSha", "Comparison": "comparison,omitempty", "Coverage": "coverage,omitempty", "Digest": "digest,omitempty", "EffectID": "effectId", "ElapsedMS": "elapsedMs,omitempty", "EngineVersion": "engineVersion,omitempty", "Findings": "findings,omitempty", "HeadSHA": "headSha", "Model": "model,omitempty", "OCRBaseSHA": "ocrBaseSha,omitempty", "OCRHeadSHA": "ocrHeadSha,omitempty", "Profile": "profile,omitempty", "Provider": "provider,omitempty", "ReasonCode": "reasonCode,omitempty", "RunID": "runId,omitempty", "SessionID": "ocrSessionId,omitempty", "State": "state", "Truncated": "truncated,omitempty", "Usage": "usage,omitempty"},
	reflect.TypeOf(FactoryOCRUsage{}):                    {"BudgetExceeded": "budgetExceeded,omitempty", "CacheReadTokens": "cacheReadTokens,omitempty", "CacheWriteTokens": "cacheWriteTokens,omitempty", "InputTokens": "inputTokens,omitempty", "OutputTokens": "outputTokens,omitempty", "TotalTokens": "totalTokens,omitempty"},
	reflect.TypeOf(FactoryIssueRef{}):                    {"Closes": "closes,omitempty", "Comments": "comments,omitempty", "Digest": "digest,omitempty", "Number": "number", "RepoID": "repoId", "Title": "title", "URL": "url,omitempty"},
	reflect.TypeOf(FactoryCreate{}):                      {"AcceptanceCriteria": "acceptanceCriteria,omitempty", "BacklogEntryID": "backlogEntryId,omitempty", "Brief": "brief,omitempty", "BriefAnswered": "-", "Config": "config", "CrewChoice": "-", "EditSnapshot": "editSnapshot,omitempty", "Issue": "issue,omitempty", "Needs": "needs,omitempty", "NotAlongside": "notAlongside,omitempty", "PictureUploads": "pictureUploads,omitempty", "Pictures": "pictures,omitempty", "Plan": "plan", "PlanFrom": "planFrom,omitempty", "PlanSource": "planSource,omitempty", "Priority": "priority,omitempty", "RefreshSources": "refreshSources,omitempty", "RequestID": "requestId", "Spec": "spec", "SpecFrom": "specFrom,omitempty", "SpecSource": "specSource,omitempty", "SubmissionID": "submissionId,omitempty", "Title": "title"},
	reflect.TypeOf(FactoryCriterionEvidence{}):           {"ApprovalRevision": "approvalRevision,omitempty", "Artifacts": "artifacts,omitempty", "Assertion": "assertion,omitempty", "BaseSHA": "baseSha,omitempty", "CaseID": "caseId,omitempty", "Diagnostic": "diagnostic,omitempty", "DurationMillis": "durationMillis,omitempty", "EffectID": "effectId,omitempty", "Environment": "environment,omitempty", "ExitReason": "exitReason,omitempty", "HeadSHA": "headSha,omitempty", "ID": "id", "Mode": "mode,omitempty", "ObservedAt": "observedAt,omitempty", "Profile": "profile,omitempty", "ProfileDigest": "profileDigest,omitempty", "TreeSHA": "treeSha,omitempty", "Verdict": "verdict,omitempty"},
	reflect.TypeOf(FactoryDecision{}):                    {"Choices": "choices,omitempty", "CreatedAt": "createdAt", "EffectID": "effectId", "ID": "id", "Kind": "kind", "NeedID": "needId,omitempty", "NeedIDs": "needIds,omitempty", "PersonOnly": "personOnly,omitempty", "Question": "question", "Reason": "reason", "WorkerRequest": "workerRequest,omitempty"},
	reflect.TypeOf(FactoryWorkerRequest{}):               {"QuestionID": "questionId", "SessionID": "sessionId"},
	reflect.TypeOf(FactoryDelegatedTurn{}):               {"ChildIDs": "childIds", "ContinuationID": "continuationId,omitempty", "EffectID": "effectId", "ParentTurnID": "parentTurnId", "SessionID": "sessionId", "State": "state", "WorkerID": "workerId"},
	reflect.TypeOf(FactoryDeliveryChoice{}):              {"Brief": "brief,omitempty", "Choice": "choice"},
	reflect.TypeOf(FactoryDeliveryRecord{}):              {"At": "at", "Brief": "brief,omitempty", "Branch": "branch,omitempty", "Choice": "choice"},
	reflect.TypeOf(FactoryDirectCIRepair{}):              {"ApprovalRevision": "approvalRevision", "Checks": "checks", "SourceHead": "sourceHead", "SourceRound": "sourceRound", "Truncated": "truncated,omitempty"},
	reflect.TypeOf(FactoryDirectCIRepairCheck{}):         {"Key": "key", "Pairs": "pairs", "RunID": "runId", "URL": "url,omitempty"},
	reflect.TypeOf(FactoryDirectCIRepairPair{}):          {"Package": "package", "Test": "test"},
	reflect.TypeOf(FactoryDryRunAcceptanceCriterion{}):   {"Assertion": "assertion", "CaseID": "caseId", "ID": "id", "Mode": "mode", "Profile": "profile", "ProfileDigest": "profileDigest,omitempty", "Reason": "reason,omitempty", "Runnable": "runnable", "WorkspaceCapability": "workspaceCapability,omitempty"},
	reflect.TypeOf(FactoryDryRunItem{}):                  {"AcceptanceCriteria": "acceptanceCriteria,omitempty", "ApprovalRefusal": "approvalRefusal,omitempty", "Brief": "brief,omitempty", "Config": "config", "Digest": "digest", "Key": "key,omitempty", "Needs": "needs,omitempty", "NotAlongside": "notAlongside,omitempty", "Priority": "priority,omitempty", "Refusal": "refusal,omitempty", "Sources": "sources", "Title": "title"},
	reflect.TypeOf(FactoryEffect{}):                      {"ApprovalRevision": "approvalRevision", "BootID": "bootId,omitempty", "Comment": "comment,omitempty", "Checkpoint": "checkpoint,omitempty", "CreatedAt": "createdAt", "Delegated": "delegated,omitempty", "DirectCIRepair": "directCiRepair,omitempty", "ExpectedBase": "expectedBase", "ExpectedHead": "expectedHead", "FailureCode": "failureCode,omitempty", "ID": "id", "Kind": "kind", "Outcome": "outcome", "PoolReason": "poolReason,omitempty", "PoolRoute": "poolRoute,omitempty", "PreTurn": "preTurn,omitempty", "PublishPreparation": "publishPreparation,omitempty", "ResumeTo": "resumeTo,omitempty", "Round": "round", "StallCause": "stallCause,omitempty", "StallRetries": "stallRetries,omitempty", "Status": "status", "TurnID": "turnId,omitempty", "Worker": "worker", "WorkerRole": "workerRole", "YieldRequested": "yieldRequested,omitempty"},
	reflect.TypeOf(FactoryEvent{}):                       {"At": "at", "Auto": "auto,omitempty", "EffectID": "effectId", "HostLoss": "hostLoss,omitempty", "Kind": "kind", "Message": "message", "Provenance": "provenance,omitempty", "Sequence": "sequence", "TargetSHA": "targetSha,omitempty"},
	reflect.TypeOf(FactoryHostLoss{}):                    {"Host": "host", "InstanceID": "instanceId,omitempty", "Key": "key", "Reason": "reason,omitempty", "Revoked": "revoked,omitempty", "Unpublished": "unpublished,omitempty", "Workers": "workers,omitempty"},
	reflect.TypeOf(FactoryUnpublished{}):                 {"HeadSHA": "headSha,omitempty", "Published": "published,omitempty", "TreeSHA": "treeSha,omitempty", "Worker": "worker,omitempty"},
	reflect.TypeOf(FactoryHostReach{}):                   {"Host": "host", "Since": "since"},
	reflect.TypeOf(FactoryExcerpt{}):                     {"Code": "code", "Lang": "lang,omitempty", "Path": "path"},
	reflect.TypeOf(FactoryGrant{}):                       {"AdditionalMerges": "additionalMerges,omitempty", "AdditionalRounds": "additionalRounds", "At": "at", "ID": "id", "Reason": "reason"},
	reflect.TypeOf(FactoryHostCapacity{}):                {"DiskKnown": "diskKnown,omitempty", "FreeDisk": "freeDisk,omitempty", "FreeSlots": "freeSlots", "Host": "host,omitempty", "InstanceID": "instanceId,omitempty", "MemoryAvailable": "memoryAvailable,omitempty", "ObservedAt": "observedAt", "Projects": "projects,omitempty", "SlotLimit": "slotLimit", "Workspaces": "workspaces,omitempty"},
	reflect.TypeOf(FactoryBacklogCheck{}):                {"Closes": "closes,omitempty", "Daily": "daily,omitempty", "Model": "model", "Thinking": "thinking,omitempty"},
	reflect.TypeOf(FactoryQuickDecisions{}):              {"Fallback": "fallback,omitempty", "Model": "model"},
	reflect.TypeOf(FactoryHostSettings{}):                {"BacklogCheck": "backlogCheck,omitempty", "BundleLimit": "bundleLimit,omitempty", "CheckoutGrace": "checkoutGrace,omitempty", "DefaultImplementerPool": "defaultImplementerPool,omitempty", "DefaultReviewerPool": "defaultReviewerPool,omitempty", "DiskFloor": "diskFloor,omitempty", "HostLanes": "hostLanes,omitempty", "HostLossGrace": "hostLossGrace,omitempty", "Lanes": "lanes", "MemoryFloor": "memoryFloor,omitempty", "ModelGroups": "modelGroups,omitempty", "Paused": "paused,omitempty", "PausedAt": "pausedAt,omitempty", "PausedBy": "pausedBy,omitempty", "PausedReason": "pausedReason,omitempty", "ProviderBudgets": "providerBudgets,omitempty", "ProviderLimitPercent": "providerLimitPercent,omitempty", "ProviderPools": "providerPools,omitempty", "ProviderSpillPercent": "providerSpillPercent,omitempty", "QuickDecisions": "quickDecisions,omitempty", "ReserveSlotsForPriority": "reserveSlotsForPriority,omitempty", "StackedEarlyStart": "stackedEarlyStart,omitempty", "UrgentKeepsShare": "urgentKeepsShare,omitempty", "WaitForFullSpeed": "waitForFullSpeed,omitempty", "WorkerEnv": "workerEnv,omitempty"},
	reflect.TypeOf(FactoryHostSettingsState{}):           {"ETag": "etag", "Effective": "effective", "EffectiveReason": "effectiveReason,omitempty", "LaneCeiling": "laneCeiling", "Settings": "settings", "SlotLimit": "slotLimit"},
	reflect.TypeOf(FactoryItem{}):                        {"Approvals": "approvals", "ApprovedAt": "approvedAt", "BacklogEntryID": "backlogEntryId,omitempty", "BaseSHA": "baseSha", "Branch": "branch", "ChecksWaived": "checksWaived,omitempty", "Completion": "completion,omitempty", "CreatedAt": "createdAt", "CrewChoice": "crewChoice,omitempty", "Decision": "decision", "Delivery": "delivery,omitempty", "Draft": "draft", "Effects": "effects", "Grants": "grants", "History": "history", "Hold": "hold,omitempty", "HostID": "hostId", "ID": "id", "LeftForPerson": "leftForPerson,omitempty", "Needs": "needs,omitempty", "NotAlongside": "notAlongside,omitempty", "PRs": "prs", "Placement": "placement,omitempty", "Priority": "priority,omitempty", "ProjectRoot": "projectRoot", "Proposals": "proposals,omitempty", "Rank": "rank,omitempty", "ReviewChoice": "reviewChoice,omitempty", "RepoID": "repoId", "RoundCauses": "roundCauses,omitempty", "Rounds": "rounds", "Stack": "stack,omitempty", "Stage": "stage", "State": "state", "Submission": "submission,omitempty", "Title": "title", "UpdatedAt": "updatedAt", "Verification": "verification,omitempty", "Version": "version", "Workers": "workers"},
	reflect.TypeOf(FactoryPlacement{}):                   {"At": "at", "InstanceID": "instanceId", "Name": "name,omitempty"},
	reflect.TypeOf(FactoryProviderBudget{}):              {"CapacityErrorCodes": "capacityErrorCodes,omitempty", "DailyShare": "dailyShare,omitempty", "FullSpeedTurns": "fullSpeedTurns,omitempty", "Kind": "kind,omitempty", "Namespace": "namespace,omitempty", "People": "people,omitempty", "Priorities": "priorities,omitempty", "Requests": "requests,omitempty", "Turns": "turns,omitempty"},
	reflect.TypeOf(FactoryProviderPool{}):                {"Groups": "groups,omitempty", "Name": "name", "Orders": "orders,omitempty", "Routes": "routes"},
	reflect.TypeOf(FactoryModelGroup{}):                  {"InOrder": "inOrder,omitempty", "Models": "models", "Name": "name"},
	reflect.TypeOf(FactoryGroupModel{}):                  {"Build": "build,omitempty", "Model": "model"},
	reflect.TypeOf(FactoryPoolGroup{}):                   {"Name": "name", "Thinking": "thinking,omitempty"},
	reflect.TypeOf(FactoryItemStatus{}):                  {"Actions": "actions,omitempty", "Asks": "asks,omitempty", "AwaitedCheck": "awaitedCheck,omitempty", "BlockedQueuedCount": "blockedQueuedCount,omitempty", "BlockedQueuedIDs": "blockedQueuedIds,omitempty", "Cause": "cause,omitempty", "CheckoutHead": "checkoutHead,omitempty", "Continuing": "continuing,omitempty", "EffectivePriority": "effectivePriority,omitempty", "Explain": "explain,omitempty", "Handover": "handover,omitempty", "Held": "held,omitempty", "HostReach": "hostReach,omitempty", "InheritedFrom": "inheritedFrom,omitempty", "ItemID": "itemId", "Mergeable": "mergeable,omitempty", "Next": "next,omitempty", "NextRound": "nextRound,omitempty", "ObservedAt": "observedAt", "OptionalCheck": "optionalCheck,omitempty", "OwnerActions": "ownerActions,omitempty", "PendingRevision": "pendingRevision,omitempty", "Priority": "priority,omitempty", "RetryBrief": "retryBrief,omitempty", "RetryNeedsMerges": "retryNeedsMerges,omitempty", "RetryNeedsRounds": "retryNeedsRounds", "Route": "route,omitempty", "RouteReason": "routeReason,omitempty", "Unpushed": "unpushed", "UnpushedKnown": "unpushedKnown", "WaitingItems": "waitingItems,omitempty", "WaitingOn": "waitingOn,omitempty", "WaitingReason": "waitingReason,omitempty", "WaitingSince": "waitingSince", "Worker": "worker,omitempty"},
	reflect.TypeOf(FactoryAwaitedCheck{}):                {"Detail": "detail", "Name": "name", "URL": "url,omitempty"},
	reflect.TypeOf(FactoryOptionalCheck{}):               {"Key": "key", "URL": "url,omitempty", "Until": "until,omitempty"},
	reflect.TypeOf(FactoryExplain{}):                     {"Alternatives": "alternatives,omitempty", "Cause": "cause", "Detail": "detail", "Recommend": "recommend,omitempty", "Tried": "tried,omitempty", "Waiting": "waiting,omitempty", "What": "what"},
	reflect.TypeOf(FactoryExplainAction{}):               {"Consequence": "consequence", "Kind": "kind", "Label": "label", "Reason": "reason,omitempty"},
	reflect.TypeOf(FactoryMergeBatch{}):                  {"CompleteAfter": "completeAfter", "ID": "id", "RequestID": "requestId", "RunChoice": "runChoice,omitempty", "State": "state", "Steps": "steps"},
	reflect.TypeOf(FactoryMergeStep{}):                   {"BaseRef": "baseRef", "ForgeID": "forgeId,omitempty", "HeadSHA": "headSha", "NodeID": "nodeId", "Number": "number", "RepoID": "repoId", "Result": "result,omitempty", "State": "state", "Strategy": "strategy"},
	reflect.TypeOf(FactoryNarration{}):                   {"Alternatives": "alternatives", "Approach": "approach", "Choice": "choice", "Excerpts": "excerpts,omitempty", "ExistingBehaviour": "existingBehaviour", "Issue": "issue", "Limitations": "limitations", "Tradeoffs": "tradeoffs", "Verification": "verification"},
	reflect.TypeOf(FactoryOutcome{}):                     {"BaseSHA": "baseSha", "ChangedPaths": "changedPaths,omitempty", "Confirmed": "confirmed", "Continuation": "-", "Delegated": "delegated,omitempty", "EffectID": "effectId", "Error": "error", "FailureCode": "-", "FreshRunPending": "-", "HeadSHA": "headSha", "Output": "output,omitempty", "PR": "pr", "PlanEvidence": "planEvidence,omitempty", "PrePush": "prePush,omitempty", "PublishRewind": "publishRewind,omitempty", "Report": "report", "ReportEvent": "-", "Reruns": "-", "ReviewerDirtyPaths": "-", "StackConflict": "-", "StepCommits": "stepCommits,omitempty", "StopReason": "stopReason", "TreeSHA": "treeSha", "Verification": "verification,omitempty", "Worker": "worker"},
	reflect.TypeOf(FactoryPendingPlanChange{}):           {"AssessmentState": "assessmentState,omitempty", "BaseHash": "baseHash", "BaseRevision": "baseRevision", "CandidateHash": "candidateHash", "CreatedAt": "createdAt", "CreatedBy": "createdBy,omitempty", "ID": "id", "Status": "status", "Version": "version"},
	reflect.TypeOf(FactoryPR{}):                          {"Additions": "additions,omitempty", "BaseRef": "baseRef", "BaseSHA": "baseSha", "Deletions": "deletions,omitempty", "Draft": "draft", "ForgeID": "forgeId,omitempty", "HeadRef": "headRef", "HeadSHA": "headSha", "Mergeable": "mergeable,omitempty", "NodeID": "nodeId", "Number": "number", "State": "state", "URL": "url"},
	reflect.TypeOf(FactoryPRLink{}):                      {"Fresh": "fresh", "ObservedAt": "observedAt", "Origin": "origin", "PR": "pr", "RepoID": "repoId"},
	reflect.TypeOf(FactoryPublishPreparation{}):          {"Candidate": "candidate", "CandidateTree": "candidateTree", "ExpectedRemote": "expectedRemote", "Target": "target", "TargetTree": "targetTree"},
	reflect.TypeOf(FactoryPublishRewind{}):               {"Head": "head", "Remote": "remote"},
	reflect.TypeOf(FactoryProvenance{}):                  {"Action": "action", "Actor": "actor,omitempty", "Authority": "authority,omitempty", "AuthorityOrigin": "authorityOrigin,omitempty", "ClientID": "clientId", "DecisionID": "decisionId,omitempty", "InstanceID": "instanceId,omitempty", "ProjectID": "projectId", "RequestID": "requestId", "Role": "role,omitempty", "SessionID": "sessionId,omitempty", "ThreadID": "threadId,omitempty", "WorkerID": "workerId,omitempty"},
	reflect.TypeOf(FactoryQueueCommand{}):                {"After": "after,omitempty", "Before": "before,omitempty", "ItemID": "itemId,omitempty", "Needs": "needs,omitempty", "NotAlongside": "notAlongside,omitempty", "Priority": "priority,omitempty"},
	reflect.TypeOf(FactoryQueueEntry{}):                  {"Ask": "ask,omitempty", "EffectivePriority": "effectivePriority,omitempty", "HostReach": "hostReach,omitempty", "InheritedFrom": "inheritedFrom,omitempty", "ItemID": "itemId", "Lacks": "lacks,omitempty", "Lane": "lane", "On": "on,omitempty", "OnPaths": "onPaths,omitempty", "Priority": "priority,omitempty", "Provider": "provider,omitempty", "Rank": "rank,omitempty", "Until": "until,omitempty", "Waiting": "waiting,omitempty"},
	reflect.TypeOf(FactoryQueueNext{}):                   {"EffectivePriority": "effectivePriority", "ItemID": "itemId", "Started": "started", "Step": "step"},
	reflect.TypeOf(FactoryQueueStatus{}):                 {"Free": "free", "Held": "held", "IdleSlots": "idleSlots,omitempty", "Items": "items", "Lanes": "lanes", "Next": "next", "Paused": "paused"},
	reflect.TypeOf(FactoryReviewChoice{}):                {"At": "at", "By": "by,omitempty", "SkipIfClean": "skipIfClean"},
	reflect.TypeOf(FactoryPlanEvidence{}):                {"BaseSHA": "baseSha", "Checked": "checked,omitempty", "Commands": "commands,omitempty", "HeadSHA": "headSha", "Unplanned": "unplanned,omitempty", "UnplannedCount": "unplannedCount,omitempty"},
	reflect.TypeOf(FactoryReviewSkip{}):                  {"At": "at", "HeadSHA": "headSha"},
	reflect.TypeOf(FactoryPlanMatch{}):                   {"Differences": "differences"},
	reflect.TypeOf(FactoryReviewCommand{}):               {"SkipIfClean": "skipIfClean"},
	reflect.TypeOf(FactoryReport{}):                      {"BaseSHA": "baseSha", "Choices": "choices,omitempty", "FindingAnswers": "findingAnswers,omitempty", "FindingResponses": "findingResponses,omitempty", "Findings": "findings", "HeadSHA": "headSha", "InputsAccessible": "inputsAccessible", "LeftForPerson": "leftForPerson,omitempty", "Narration": "narration,omitempty", "OCRDispositions": "ocrDispositions,omitempty", "OperationID": "operationId", "Outcome": "outcome", "PersonOnly": "personOnly,omitempty", "PlainSummary": "plainSummary,omitempty", "PlanMatch": "planMatch,omitempty", "Question": "question", "Reason": "reason", "Remaining": "remaining,omitempty", "RoundNote": "roundNote,omitempty", "Steps": "steps,omitempty", "Summary": "summary"},
	reflect.TypeOf(FactoryOCRDisposition{}):              {"EvidenceID": "evidenceId", "Finding": "finding,omitempty", "Reason": "reason,omitempty", "RunID": "runId,omitempty", "Status": "status"},
	reflect.TypeOf(FactoryRevisionAssessment{}):          {"AffectedEffectID": "affectedEffectId,omitempty", "AffectedWorkerID": "affectedWorkerId,omitempty", "AssessorID": "assessorId", "BaseRevision": "baseRevision", "CandidateHash": "candidateHash", "Classification": "classification", "Reason": "reason", "Recommendation": "recommendation", "Strategy": "strategy"},
	reflect.TypeOf(FactoryRevisionCommand{}):             {"AcceptanceCriteria": "acceptanceCriteria,omitempty", "AcceptanceCriteriaDigest": "acceptanceCriteriaDigest,omitempty", "Assessment": "assessment,omitempty", "AttemptID": "attemptId,omitempty", "BaseHash": "baseHash,omitempty", "BaseRevision": "baseRevision,omitempty", "CandidateHash": "candidateHash,omitempty", "FollowUp": "followUp,omitempty", "Plan": "plan,omitempty", "ProposalID": "proposalId,omitempty", "ProposalVersion": "proposalVersion,omitempty", "Reason": "reason,omitempty", "Routing": "routing,omitempty", "Spec": "spec,omitempty", "Strategy": "strategy,omitempty"},
	reflect.TypeOf(FactoryRevisionDelivery{}):            {"CandidateHash": "candidateHash", "RequestID": "requestId,omitempty", "SessionID": "sessionId,omitempty", "State": "state", "Strategy": "strategy", "TurnID": "turnId,omitempty"},
	reflect.TypeOf(FactoryResolvedAcceptanceCriterion{}): {"Assertion": "assertion", "CaseID": "caseId", "ID": "id", "Mode": "mode", "Profile": "profile", "ProfileDigest": "profileDigest"},
	reflect.TypeOf(FactoryRevisionProposal{}):            {"AcceptanceCriteria": "acceptanceCriteria,omitempty", "AcceptanceCriteriaDigest": "acceptanceCriteriaDigest,omitempty", "Assessment": "assessment,omitempty", "AssessmentAttemptID": "assessmentAttemptId,omitempty", "AssessmentState": "assessmentState", "Authority": "authority,omitempty", "AuthorizedBy": "authorizedBy,omitempty", "AutoAssess": "autoAssess", "BaseHash": "baseHash", "BaseRevision": "baseRevision", "CandidateHash": "candidateHash", "CreatedAt": "createdAt", "CreatedBy": "createdBy", "Delivery": "delivery,omitempty", "FollowUpItemID": "followUpItemId,omitempty", "FollowUpRequestID": "followUpRequestId,omitempty", "ID": "id", "PauseRequestID": "pauseRequestId,omitempty", "PauseState": "pauseState,omitempty", "Plan": "plan", "Reason": "reason,omitempty", "Routing": "routing,omitempty", "Spec": "spec", "Status": "status", "UpdatedAt": "updatedAt", "Version": "version"},
	reflect.TypeOf(FactoryFlakyCheck{}):                  {"FailedURL": "failedUrl,omitempty", "Key": "key"},
	reflect.TypeOf(FactoryCheckRerun{}):                  {"FailedID": "failedId,omitempty", "FailedURL": "failedUrl,omitempty", "Key": "key", "RequestedAt": "requestedAt,omitempty", "Skipped": "skipped,omitempty"},
	reflect.TypeOf(FactoryTargetWait{}):                  {"Checks": "checks,omitempty", "Since": "since", "TargetHead": "targetHead,omitempty"},
	reflect.TypeOf(FactoryRound{}):                       {"Acceptance": "acceptance,omitempty", "ApprovalRevision": "approvalRevision", "BaseSHA": "baseSha", "CI": "ci", "CarriedReviewFrom": "carriedReviewFrom,omitempty", "Causes": "causes,omitempty", "FinishedAt": "finishedAt", "Flaky": "flaky,omitempty", "FreshRunFrom": "freshRunFrom,omitempty", "FreshRuns": "freshRuns,omitempty", "HeadSHA": "headSha", "ImplementEffectID": "implementEffectId", "Implementation": "implementation", "Number": "number", "OCRRun": "ocrRun,omitempty", "PlanEvidence": "planEvidence,omitempty", "PrePush": "prePush,omitempty", "Reruns": "reruns,omitempty", "Review": "review", "ReviewSkip": "reviewSkip,omitempty", "StartedAt": "startedAt", "StepCommits": "stepCommits,omitempty", "TargetHead": "targetHead,omitempty", "TargetWait": "targetWait,omitempty", "TreeSHA": "treeSha"},
	reflect.TypeOf(FactoryRoundCauseCounts{}):            {"Merges": "merges,omitempty", "Questions": "questions,omitempty", "Repairs": "repairs,omitempty", "Resumes": "resumes,omitempty"},
	reflect.TypeOf(FactoryPrePush{}):                     {"Command": "command", "DurationMillis": "durationMillis", "Evidence": "evidence,omitempty", "Failures": "failures,omitempty", "Passed": "passed"},
	reflect.TypeOf(FactoryPrePublishProfile{}):           {"Argv": "argv", "Available": "available", "Cases": "cases,omitempty", "Digest": "digest", "Executable": "executable,omitempty", "ExecutableDigest": "executableDigest,omitempty", "Image": "image,omitempty", "Name": "name", "Projects": "projects,omitempty", "Reason": "reason,omitempty", "TimeoutSeconds": "timeoutSeconds", "WorkspaceCapability": "workspaceCapability"},
	reflect.TypeOf(FactoryPrePushCheck{}):                {"Command": "command", "Env": "env,omitempty", "TimeoutSeconds": "timeoutSeconds,omitempty"},
	reflect.TypeOf(FactorySetPriorityItem{}):             {"ExpectedVersion": "expectedVersion", "ID": "id"},
	reflect.TypeOf(FactorySetPriorityRequest{}):          {"Items": "items", "Priority": "priority", "Reason": "reason,omitempty", "RequestID": "requestId"},
	reflect.TypeOf(FactorySetPriorityResult{}):           {"Items": "items"},
	reflect.TypeOf(FactoryStack{}):                       {"BaseBranch": "baseBranch", "Kind": "kind", "Needs": "needs", "State": "state"},
	reflect.TypeOf(FactoryStackNeed{}):                   {"HeadSHA": "headSha", "ItemID": "itemId", "Merged": "merged,omitempty"},
	reflect.TypeOf(FactorySubagentOverrides{}):           {"Concurrency": "concurrency,omitempty", "Enabled": "enabled,omitempty", "Model": "model,omitempty"},
	reflect.TypeOf(FactorySubagentSettings{}):            {"Concurrency": "concurrency", "Enabled": "enabled", "Model": "model,omitempty"},
	reflect.TypeOf(FactorySubmissionRef{}):               {"ID": "id", "Position": "position", "Size": "size", "Title": "title"},
	reflect.TypeOf(FactoryVerificationEvidence{}):        {"ApprovalRevision": "approvalRevision,omitempty", "Artifacts": "artifacts,omitempty", "BaseSHA": "baseSha,omitempty", "CaseID": "caseId,omitempty", "Diagnostic": "diagnostic,omitempty", "DurationMillis": "durationMillis,omitempty", "EffectID": "effectId,omitempty", "Environment": "environment,omitempty", "ExitReason": "exitReason,omitempty", "FinishedAt": "finishedAt,omitempty", "HeadSHA": "headSha,omitempty", "ItemID": "itemId,omitempty", "Phase": "phase,omitempty", "Profile": "profile,omitempty", "ProfileDigest": "profileDigest,omitempty", "StartedAt": "startedAt,omitempty", "TreeSHA": "treeSha,omitempty", "Verdict": "verdict,omitempty"},
	reflect.TypeOf(FactoryVerificationProfileView{}):     {"Available": "available", "Cases": "cases,omitempty", "Digest": "digest,omitempty", "Name": "name", "Reason": "reason,omitempty", "TimeoutSeconds": "timeoutSeconds,omitempty", "WorkspaceCapability": "workspaceCapability,omitempty"},
	reflect.TypeOf(FactoryWorkerAsk{}):                   {"AgentID": "agentId", "Kind": "kind", "Questions": "questions,omitempty", "RequestID": "requestId", "Role": "role,omitempty", "SessionID": "sessionId,omitempty", "Since": "since", "Text": "text,omitempty"},
	reflect.TypeOf(FactoryWorkerAskQuestion{}):           {"Multi": "multi,omitempty", "Options": "options,omitempty", "Text": "text"},
	reflect.TypeOf(FactoryWorkerAskOption{}):             {"Description": "description,omitempty", "Label": "label", "Value": "value"},
	reflect.TypeOf(FactoryWorker{}):                      {"Agent": "agent,omitempty", "AgentID": "agentId", "ApprovalRevision": "approvalRevision,omitempty", "Host": "host,omitempty", "Parked": "parked", "Retired": "retired,omitempty", "Role": "role", "SessionID": "sessionId", "SpawnEffectID": "spawnEffectId", "Subagents": "subagents,omitempty"},
	reflect.TypeOf(FindingAnswer{}):                      {"Fixed": "fixed", "ID": "id", "Reason": "reason,omitempty", "Verdict": "verdict,omitempty"},
	reflect.TypeOf(FindingResponse{}):                    {"ID": "id", "Reason": "reason,omitempty", "Status": "status", "Where": "where,omitempty"},
	reflect.TypeOf(MarshalAccessLayer{}):                 {"Access": "access", "Version": "version"},
	reflect.TypeOf(MarshalAccessView{}):                  {"Candidates": "candidates,omitempty", "CredentialIssuedAt": "credentialIssuedAt,omitempty", "CredentialPresentedAt": "credentialPresentedAt,omitempty", "Default": "default", "Editable": "editable", "Effective": "effective", "Generation": "generation,omitempty", "InstanceID": "instanceId,omitempty", "Override": "override,omitempty", "OverrideVersion": "overrideVersion,omitempty", "ProjectID": "projectId,omitempty", "SelectedProjectID": "selectedProjectId,omitempty", "SelectionVersion": "selectionVersion,omitempty", "SessionID": "sessionId,omitempty", "Source": "source,omitempty", "State": "state", "WorkerID": "workerId,omitempty"},
	reflect.TypeOf(MarshalFactoryAccess{}):               {"AnswerQuestion": "answerQuestion,omitempty", "ApproveAndQueue": "approveAndQueue,omitempty", "ApprovalAuthority": "approvalAuthority,omitempty", "CreateDraft": "createDraft,omitempty", "EditDraft": "editDraft,omitempty", "Merge": "merge,omitempty", "MergeAuthority": "mergeAuthority,omitempty", "MergeStanding": "mergeStanding,omitempty", "Operate": "operate,omitempty", "OperateAuthority": "operateAuthority,omitempty", "Read": "read,omitempty"},
	reflect.TypeOf(PutMarshalAccessDefaultRequest{}):     {"Access": "access", "ProjectID": "projectId", "Surface": "surface,omitempty", "Version": "version"},
	reflect.TypeOf(PutMarshalAccessOverrideRequest{}):    {"Access": "access", "ProjectID": "projectId", "SessionID": "sessionId", "Surface": "surface,omitempty", "Version": "version", "WorkerID": "workerId"},
	reflect.TypeOf(PutMarshalSelectionRequest{}):         {"ProjectID": "projectId", "SessionID": "sessionId", "Version": "version"},
	reflect.TypeOf(ReviewFinding{}):                      {"Body": "body,omitempty", "Line": "line,omitempty", "OutsideRepair": "outsideRepair,omitempty", "Path": "path,omitempty", "ReportedSeverity": "reportedSeverity,omitempty", "Severity": "severity", "StepNode": "stepNode,omitempty", "Title": "title"},
	reflect.TypeOf(SelectedFile{}):                       {"BaseSHA256": "baseSha256,omitempty", "ContentSHA256": "contentSha256,omitempty", "Executable": "executable", "Operation": "operation", "Path": "path"},
	reflect.TypeOf(WorkingDraft{}):                       {"Content": "content", "Error": "error,omitempty", "FactoryItemID": "factoryItemId,omitempty", "ID": "id", "ProjectRoot": "projectRoot", "State": "state", "UpdatedAt": "updatedAt", "Version": "version"},
	reflect.TypeOf(WorkingDraftContent{}):                {"AcceptanceCriteria": "acceptanceCriteria,omitempty", "BacklogEntryID": "backlogEntryId,omitempty", "CIPollOverride": "ciPollOverride", "CIWaitOverride": "ciWaitOverride", "ChecksMode": "checksMode", "ExpectedChecksText": "expectedChecksText", "ImplementerAuto": "implementerAuto", "ImplementerOverride": "implementerOverride", "ImplementerPoolOverride": "implementerPoolOverride,omitempty", "ImplementerThinkingOverride": "implementerThinkingOverride,omitempty", "MaxRoundsOverride": "maxRoundsOverride", "Native": "native", "NativeChosen": "nativeChosen", "NoRequiredCIAcknowledged": "noRequiredCiAcknowledged", "Plan": "plan", "Priority": "priority,omitempty", "RepoID": "repoId", "ReviewerInstructions": "reviewerInstructions", "ReviewerOverride": "reviewerOverride", "ReviewerThinkingOverride": "reviewerThinkingOverride,omitempty", "Spec": "spec", "TargetBranchOverride": "targetBranchOverride", "Title": "title", "WorkspaceOverride": "workspaceOverride"},
	reflect.TypeOf(WorkingDraftConversion{}):             {"Draft": "draft", "Item": "item,omitempty"},
	reflect.TypeOf(WorkingDraftConvertRequest{}):         {"ExpectedVersion": "expectedVersion", "FactoryRequest": "factoryRequest,omitempty", "RequestID": "requestId", "SettingsVersion": "settingsVersion"},
	reflect.TypeOf(WorkingDraftCreateRequest{}):          {"Content": "content", "ProjectRoot": "projectRoot", "RequestID": "requestId"},
	reflect.TypeOf(WorkingDraftDeleteRequest{}):          {"ExpectedVersion": "expectedVersion", "RequestID": "requestId"},
	reflect.TypeOf(WorkingDraftSaveRequest{}):            {"Content": "content", "ExpectedVersion": "expectedVersion", "RequestID": "requestId"},
	reflect.TypeOf(legacyFactoryApproval{}):              {"ApprovedAt": "approvedAt", "Config": "config", "EditSnapshot": "editSnapshot,omitempty", "Plan": "plan", "PlanHash": "planHash", "Revision": "revision", "RouteOnly": "routeOnly,omitempty", "Spec": "spec"},
	reflect.TypeOf(legacyFactoryWorker{}):                {"AgentID": "agentId", "Parked": "parked", "Role": "role", "SessionID": "sessionId", "SpawnEffectID": "spawnEffectId"},
}

// TestFactoryContractJSONTagsArePinned holds every field of every work item
// type to the JSON tag it had before the types moved into this package.
func TestFactoryContractJSONTagsArePinned(t *testing.T) {
	for typ, want := range factoryJSONTags {
		t.Run(typ.Name(), func(t *testing.T) {
			seen := make(map[string]bool, len(want))
			for i := 0; i < typ.NumField(); i++ {
				field := typ.Field(i)
				tag := field.Tag.Get("json")
				if tag == "" {
					t.Errorf("%s.%s has no json tag", typ.Name(), field.Name)
					continue
				}
				expected, ok := want[field.Name]
				if !ok {
					t.Errorf("%s.%s is not in factoryJSONTags: add %q: %q", typ.Name(), field.Name, field.Name, tag)
					continue
				}
				seen[field.Name] = true
				if tag != expected {
					t.Errorf("%s.%s tag is %q, want %q (a rename changes the journal's bytes and both clients' keys)", typ.Name(), field.Name, tag, expected)
				}
			}
			for name := range want {
				if !seen[name] {
					t.Errorf("%s has no field %s; remove it from factoryJSONTags", typ.Name(), name)
				}
			}
		})
	}
}

// TestFactoryLiveWire pins the two shapes a factory item change can take on
// the host's fleet stream: an append names the item and its version, and an
// overflow asks for reconciliation without naming one. Neither carries the
// item body, a prompt or checkout details.
func TestFactoryLiveWire(t *testing.T) {
	wantTags := map[string]string{
		"Kind":    "kind",
		"ItemID":  "itemId,omitempty",
		"Version": "version,omitempty",
		"Resync":  "resync,omitempty",
	}
	typ := reflect.TypeOf(FactoryItemDelta{})
	if got := typ.NumField(); got != len(wantTags) {
		t.Fatalf("FactoryItemDelta has %d fields, want only the %d declared keys", got, len(wantTags))
	}
	declared := map[string]bool{"kind": true, "itemId": true, "version": true, "resync": true}
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		want, ok := wantTags[field.Name]
		if !ok {
			t.Errorf("FactoryItemDelta.%s is beyond the four declared keys", field.Name)
			continue
		}
		if tag := field.Tag.Get("json"); tag != want {
			t.Errorf("FactoryItemDelta.%s tag is %q, want %q", field.Name, tag, want)
		}
	}

	cases := []struct {
		name  string
		delta FactoryItemDelta
		want  string
	}{
		{
			name:  "version 9 of item abc",
			delta: FactoryItemDelta{Kind: DeltaFactoryItem, ItemID: "abc", Version: 9},
			want:  `{"kind":"factory_item","itemId":"abc","version":9}`,
		},
		{
			name:  "resync",
			delta: FactoryItemDelta{Kind: DeltaFactoryItem, Resync: true},
			want:  `{"kind":"factory_item","resync":true}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := json.Marshal(tc.delta)
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}
			if string(got) != tc.want {
				t.Fatalf("encoded bytes changed:\n got: %s\nwant: %s", got, tc.want)
			}

			// Both shapes must decode to the declared event and write the
			// same bytes again: omitted fields stay omitted.
			var decoded FactoryItemDelta
			if err := json.Unmarshal([]byte(tc.want), &decoded); err != nil {
				t.Fatalf("Unmarshal(%s): %v", tc.want, err)
			}
			if decoded != tc.delta {
				t.Fatalf("decoded %+v, want %+v", decoded, tc.delta)
			}
			back, err := json.Marshal(decoded)
			if err != nil {
				t.Fatalf("Marshal after decode: %v", err)
			}
			if string(back) != tc.want {
				t.Fatalf("re-encoded bytes changed:\n got: %s\nwant: %s", back, tc.want)
			}

			var fields map[string]json.RawMessage
			if err := json.Unmarshal(got, &fields); err != nil {
				t.Fatalf("decode keys: %v", err)
			}
			for key := range fields {
				if !declared[key] {
					t.Errorf("%s has key %q beyond the four declared keys", tc.want, key)
				}
			}
		})
	}
}
