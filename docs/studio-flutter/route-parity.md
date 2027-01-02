# Route parity

Every route the bridge serves, and where it lands in the Studio: the
`BridgeClient` method that calls it (`app/lib/src/client/bridge_client.dart`),
or `dropped:` and why it has no Dart caller.

The app's routes are read from `bridge_client.dart` itself. A templated segment
is written `X`, and a query string is dropped before a route is compared.

Until F8's cutover the table was a parity of two clients, and a row said which
of them reached a route. The Svelte client is gone, so a row now answers one
question: does the Studio reach this route, and if not, why not.

`app/test/route_parity_test.dart` checks the table against the client: a row
with neither a method nor a `dropped:` reason fails it, so does a method that is
not in `bridge_client.dart`, so does a `dropped:` row the client actually
issues, and so does a route the client issues that has no row.

A note that begins `unavailable:` marks a route the bridge answers with 501
until the work it names lands.

| Method | Path | BridgeClient | Note |
|---|---|---|---|
| GET | `/api/agents` | agents |  |
| POST | `/api/agents` | spawn |  |
| POST | `/api/agents/X/budget/override` | overrideBudget | agent control, decision 4: the Inbox card and the thread banner let a paused agent continue |
| GET | `/api/agents/X/commit-draft` | commitDraft |  |
| GET | `/api/agents/X/diff` | diff |  |
| POST | `/api/agents/X/discard` | discard |  |
| POST | `/api/agents/X/exit` | exit |  |
| GET | `/api/agents/X/file` | file |  |
| GET | `/api/agents/X/files` | files |  |
| GET | `/api/agents/X/gate` | gate |  |
| POST | `/api/agents/X/hold` | hold | agent control, decision 6: the person’s hold beside each terminal’s |
| POST | `/api/agents/X/merge` | mergeAgent |  |
| POST | `/api/agents/X/hooks` | hooks | hook management for the agent's session (§8) |
| GET | `/api/agents/X/patch` | patch |  |
| POST | `/api/agents/X/pause` | pauseAgent |  |
| POST | `/api/agents/X/plan/snapshots` | freezePlan |  |
| GET | `/api/agents/X/plan/snapshots/X` | planSnapshot |  |
| POST | `/api/agents/X/plan/snapshots/X/handoff` | handOffPlan |  |
| POST | `/api/agents/X/preview/X` | preview |  |
| POST | `/api/agents/X/resume` | resumeAgent |  |
| GET | `/api/agents/X/review/comments` | reviewComments |  |
| POST | `/api/agents/X/review/comments` | addReviewComment |  |
| POST | `/api/agents/X/review/comments/X/resolve` | resolveReviewComment |  |
| POST | `/api/agents/X/terminal` | openTerminal |  |
| DELETE | `/api/agents/X/terminal/X` | closeTerminal |  |
| GET | `/api/agents/X/terminal/X/events` | terminalEvents |  |
| POST | `/api/agents/X/terminal/X/input` | terminalInput |  |
| POST | `/api/agents/X/terminal/X/release` | terminalRelease |  |
| POST | `/api/agents/X/terminal/X/resize` | terminalResize |  |
| POST | `/api/agents/X/verify` | verify |  |
| GET | `/api/audit/events` | audit | the daemon's security events; `/api/audit` answers the request log (who-did-what D5) |
| GET | `/api/audit` | — | dropped: no Studio screen reads the request log yet; the Settings Audit screen is plan 3 |
| GET | `/api/automations/ci/history` | ciHistory |  |
| GET | `/api/automations/ci/history/X` | ciHistoryEntry |  |
| GET | `/api/automations/review/drafts` | reviewDrafts |  |
| GET | `/api/automations/review/drafts/X` | reviewDraft |  |
| PUT | `/api/automations/review/drafts/X` | editReviewDraft |  |
| POST | `/api/automations/review/drafts/X/discard` | discardReviewDraft |  |
| POST | `/api/automations/review/drafts/X/post` | postReviewDraft |  |
| POST | `/api/automations/review/drafts/X/send-to-author` | sendDraftToAuthor |  |
| POST | `/api/automations/review/run` | runReviewBot |  |
| GET | `/api/budgets` | budgets |  |
| PUT | `/api/budgets` | saveBudgets |  |
| GET | `/api/clients` | clients |  |
| POST | `/api/clients` | createClient |  |
| DELETE | `/api/clients/X` | deleteClient |  |
| GET | `/api/clients/X/factory-grants/X` | factoryGrant |  |
| PUT | `/api/clients/X/factory-grants/X` | putFactoryGrant |  |
| GET | `/api/config` | — | dropped: the app reads providers and models through /api/models; General is this window only until the config route is mapped |
| GET | `/api/credentials` | credentials |  |
| POST | `/api/credentials` | putCredential |  |
| DELETE | `/api/credentials/X` | deleteCredential |  |
| GET | `/api/coordinator/tasks` | coordinatorTasks |  |
| POST | `/api/coordinator/tasks` | createCoordinatorTask |  |
| GET | `/api/coordinator/tasks/X` | coordinatorTask |  |
| GET | `/api/coordinator/tasks/X/attention` | coordinatorAttention |  |
| GET | `/api/coordinator/tasks/X/assignments` | coordinatorAssignments |  |
| POST | `/api/coordinator/tasks/X/assignments/X/retry` | retryCoordinatorAssignment |  |
| GET | `/api/coordinator/sources/X/X` | coordinatorSourceView |  |
| POST | `/api/coordinator/tasks/X/stop` | stopCoordinatorTask |  |
| GET | `/api/coordinator/peers/grants` | coordinatorPeerGrants | the grants this daemon's owner issued, for Settings › Factory |
| POST | `/api/coordinator/peers/grants` | issueCoordinatorPeerGrant | grants factory work to one origin for one project |
| DELETE | `/api/coordinator/peers/grants/X` | revokeCoordinatorPeerGrant | revocation stops the origin's running factory workers on this host |
| GET | `/api/daemon` | daemon |  |
| GET | `/api/disk` | disk |  |
| GET | `/api/events` | fleetEvents | sessionEvents streams it too |
| GET | `/api/external-agents` | externalAgents |  |
| PUT | `/api/external-agents` | setExternalAgents |  |
| POST | `/api/external-agents/probe` | probeExternalAgent |  |
| PUT | `/api/external-agents/projects` | allowExternalAgents |  |
| PUT | `/api/external-agents/X/accounts/X` | setExternalAgentAccount |  |
| DELETE | `/api/external-agents/X/accounts/X` | removeExternalAgentAccount |  |
| PUT | `/api/external-agents/X/owner` | setExternalAgentOwner |  |
| PUT | `/api/external-agents/X/secrets/X` | setExternalAgentSecret |  |
| DELETE | `/api/external-agents/X/secrets/X` | deleteExternalAgentSecret |  |
| GET | `/api/external-agents/registry` | agentRegistry |  |
| POST | `/api/external-agents/registry/fetch` | fetchAgentRegistry |  |
| POST | `/api/external-agents/registry/install` | installExternalAgent |  |
| GET | `/api/external-agents/registry/install` | agentInstall |  |
| DELETE | `/api/external-agents/registry/install` | cancelAgentInstall |  |
| POST | `/api/external-agents/registry/rollback` | rollbackExternalAgent |  |
| GET | `/api/factory/items` | factoryItems |  |
| POST | `/api/factory/items` | createFactoryItem |  |
| GET | `/api/factory/items/X` | factoryItem |  |
| GET | `/api/factory/items/X/pictures` | factoryItemPictures | the approved pictures and the before and after screens a round left on the work item |
| GET | `/api/factory/items/X/pictures/X` | factoryItemPicture | one picture's bytes, only for a digest the item names |
| GET | `/api/factory/items/X/plan-check` | factoryPlanCheck | the names a plan uses that the code does not have; the review page is the only caller |
| POST | `/api/factory/items/X/commands` | factoryCommand |  |
| GET | `/api/factory/items/X/merge-stack` | factoryStackPreview | what pressing *Merge stack* on an item covers, in merge order |
| POST | `/api/factory/merge-stack` | mergeFactoryStack | one approval to merge a stack of items in order |
| POST | `/api/factory/merge-stack/X/stop` | stopFactoryStack | ends a stack merge for every item whose merge has not been sent |
| POST | `/api/factory/discard` | factoryDiscard | several drafts ended in one all-or-nothing request |
| POST | `/api/factory/priority` | factorySetPriority | several work items moved into one priority tier in one all-or-nothing request |
| POST | `/api/factory/items/X/sources/refresh` | factoryRefreshSources | a draft's recorded sources re-read at the refs it recorded; the Studio's Plan tab is the only caller |
| GET | `/api/factory/items/X/progress` | factoryWorkerProgress | which plan tasks the implementer's commits name; read-only git |
| GET | `/api/factory/workers/X/transcript` | factoryWorkerTranscript | a worker with no running agent: its stored transcript, read without a runtime |
| GET | `/api/factory/backlog?project=X` | backlog | one project's entries, in rank order |
| GET | `/api/factory/backlog?project=X&kind=written` | writtenBacklog | what people and agents wrote, for the backlog picker |
| POST | `/api/factory/backlog` | createBacklogEntry |  |
| GET | `/api/factory/backlog/X` | backlogEntry | why a note the picker could not drop was left |
| GET | `/api/factory/backlog/notes` | backlogNotes | one page of review notes, with every area's count |
| POST | `/api/factory/backlog/notes/close` | closeBacklogNotes | drops the chosen notes for one reason |
| PUT | `/api/factory/backlog/X` | updateBacklogEntry |  |
| DELETE | `/api/factory/backlog/X` | deleteBacklogEntry |  |
| POST | `/api/factory/backlog/X/start` | startBacklogEntry | answers the entry and the working draft it became |
| GET | `/api/factory/host-settings` | factoryHostSettings | the lanes and the host's slot limit, with the ETag |
| PUT | `/api/factory/host-settings` | putFactoryHostSettings | `If-Match` carries the ETag |
| GET | `/api/factory/hosts/capacity` | factoryHostCapacities | each host's last capacity report, for the Floor's group by host |
| POST | `/api/factory/pause` | pauseFactory | halts the host's factory; no new step is admitted until a person resumes it |
| POST | `/api/factory/resume` | resumeFactory | ends the pause, and answers the settings state |
| POST | `/api/factory/routes` | factoryRoutes | re-points the named model routes on the work in flight, one outcome per item |
| GET | `/api/factory/queue` | factoryQueue | the lanes, and why each order waits |
| GET | `/api/factory/defaults` | factoryDefaults | what a draft inherits, including the host-advertised verification profiles |
| GET | `/api/factory/settings-version` | factorySettingsVersion |  |
| GET | `/api/factory/review-stats` | factoryReviewStats | per reviewer model review statistics over a window, read-only |
| GET | `/api/factory/working-drafts` | workingDrafts |  |
| POST | `/api/factory/working-drafts` | createWorkingDraft |  |
| GET | `/api/factory/working-drafts/X` | workingDraft |  |
| PUT | `/api/factory/working-drafts/X` | saveWorkingDraft |  |
| DELETE | `/api/factory/working-drafts/X` | deleteWorkingDraft |  |
| POST | `/api/factory/working-drafts/X/convert` | convertWorkingDraft | turns the reviewed draft into its work item |
| GET | `/api/factory/working-drafts/installation` | — | dropped: the installation draft is the web client’s onboarding; the app has no onboarding screen |
| GET | `/api/hosts` | hosts | the browser's discovery reads the hosts the daemon forwards to |
| POST | `/api/hosts` | addHost | the Studio adds a host on the daemon's machine, which runs `marshal fleet add` |
| DELETE | `/api/hosts/X` | removeHost | the same, for `marshal fleet remove` |
| * | `/api/hosts/X/…` | — | dropped: the relayed transport prefixes every route; no method names it |
| GET | `/api/inbox` | inbox |  |
| GET | `/api/identity` | identity | who this daemon attributes the caller to; caller-scoped, so it names you where the daemon document names nobody |
| GET | `/api/issue-plans?projectId=X` | issuePlans | a project's issues and where each one's plan stands |
| POST | `/api/issue-plans` | planIssue | asks Marshal to plan an issue, or to plan it again |
| POST | `/api/issue-plans/drop` | dropIssuePlan | drops an issue's plan and closes its planning thread |
| GET | `/api/library/memory` | memory |  |
| DELETE | `/api/library/memory/X` | deleteMemory |  |
| POST | `/api/library/memory/X/confidence` | setMemoryConfidence |  |
| POST | `/api/library/memory/X/promote` | promoteMemory |  |
| GET | `/api/library/memory/suggestions` | memorySuggestions |  |
| GET | `/api/library/preferences` | preferences |  |
| POST | `/api/library/preferences` | createPreference |  |
| PATCH | `/api/library/preferences/X` | editPreference |  |
| POST | `/api/library/preferences/X/approve` | approvePreference |  |
| POST | `/api/library/preferences/X/dismiss` | dismissPreference |  |
| POST | `/api/library/preferences/X/forget` | forgetPreference |  |
| POST | `/api/library/preferences/convert` | convertSuggestionToPreference |  |
| GET | `/api/library/plugins` | plugins |  |
| DELETE | `/api/library/plugins/X` | removePlugin |  |
| POST | `/api/library/plugins/confirm` | confirmPlugin |  |
| POST | `/api/library/plugins/discard` | discardPlugin |  |
| POST | `/api/library/plugins/scan` | scanPlugin |  |
| GET | `/api/library/skills` | skills |  |
| DELETE | `/api/library/skills/X` | removeSkill |  |
| POST | `/api/library/skills/confirm` | confirmSkill |  |
| POST | `/api/library/skills/discard` | discardSkill |  |
| GET | `/api/library/skills/drafts` | skillDrafts |  |
| POST | `/api/library/skills/drafts/apply` | applySkillDraft |  |
| POST | `/api/library/skills/drafts/dismiss` | dismissSkillDraft |  |
| POST | `/api/library/skills/drafts/edit` | editSkillDraft |  |
| POST | `/api/library/skills/drafts/manual` | manualSkillDraft |  |
| POST | `/api/library/skills/drafts/revert` | revertSkillDraft |  |
| POST | `/api/library/skills/preview` | previewSkill |  |
| POST | `/api/library/skills/type` | setSkillType |  |
| POST | `/api/library/skills/type/undo` | undoSkillType |  |
| GET | `/api/library/suggestions` | suggestions |  |
| PATCH | `/api/library/suggestions/X` | editSuggestion |  |
| POST | `/api/library/suggestions/X/approve` | approveSuggestion |  |
| POST | `/api/library/suggestions/X/dismiss` | dismissSuggestion |  |
| POST | `/api/library/suggestions/X/undo` | undoSuggestion |  |
| GET | `/api/library/suggestions/X/evidence` | suggestionEvidence |  |
| GET | `/api/marshal/home` | marshalHome | the host's one primary Marshal conversation and its agent state (marshal-always-on MA-1) |
| GET | `/api/marshal/watch` | marshalWatch | what Marshal is watching, asking and has done (marshal-always-on MA-2) |
| POST | `/api/marshal/decisions/X/answer` | answerMarshalDecision | the person presses one option on a decision card (marshal-always-on MA-2) |
| POST | `/api/marshal/watching` | setMarshalWatching | the person pauses or resumes Marshal's watch (marshal-always-on MA-3) |
| GET | `/api/threads` | threads | the threads with Marshal (marshal-threads T11) |
| POST | `/api/threads` | createThread | a thread starts with its first message (T6) |
| PATCH | `/api/threads/X` | renameThread | rename a thread (T12) |
| DELETE | `/api/threads/X` | deleteThread | delete a thread (T12) |
| POST | `/api/threads/X/messages` | sendThreadMessage | say something in a thread (T7) |
| POST | `/api/threads/X/resend` | resendThreadMessage | send a thread's failed message again (thread-agent-permission P4) |
| POST | `/api/threads/X/open` | openThread | open a thread's session before reading its transcript (T11) |
| POST | `/api/threads/X/close` | closeThread | close a thread (T12) |
| GET | `/api/threads/X` | thread | one thread, read again after a press on its card (T26) |
| GET | `/api/threads/X/documents` | threadDocuments | the thread's spec and plans (T21) |
| GET | `/api/threads/X/documents/X?version=N` | threadDocument | one document's words, now or an earlier version (T24) |
| GET | `/api/threads/X/progress` | threadProgress | the daemon's lines about the thread's work items (T30) |
| POST | `/api/threads/X/ready/X/press` | pressThreadReady | approve the plans, or submit them as drafts (T27) |
| POST | `/api/threads/X/ready/X/close` | closeThreadReady | keep talking: put the card away (T27) |
| POST | `/api/threads/X/ready/X/crew` | chooseThreadCrew | choose who builds and who reviews one plan before the card is pressed (issue-drafts-2 I4) |
| POST | `/api/threads/X/questions/X/answers` | answerThreadQuestions | a thread's saved questions (issue-drafts-4 I11) |
| POST | `/api/marshal/commitments/X/drop` | dropMarshalCommitment | the person stops Marshal watching one commitment (marshal-always-on MA-2) |
| GET | `/api/marshal/access?host=…` | marshalAccess | the project page's section and a task's access row |
| PUT | `/api/marshal/access/default` | putMarshalAccessDefault | the project page sets what Marshal may do |
| PUT | `/api/marshal/access/override` | putMarshalAccessOverride |  |
| PUT | `/api/marshal/access/selection` | putMarshalSelection |  |
| GET | `/api/models` | models |  |
| GET | `/api/models/similar?model=…` | similarModels | models of other providers that may be the same one, best first |
| PUT | `/api/models/overrides` | setModelOverrides |  |
| POST | `/api/models/probe` | probeProvider |  |
| POST | `/api/models/providers` | createProvider |  |
| PUT | `/api/models/providers` | setProviders |  |
| PUT | `/api/models/providers/X/key` | setProviderKey |  |
| GET | `/api/models/providers/X/sign-in` | providerSignIn |  |
| POST | `/api/models/providers/X/sign-in` | startProviderSignIn |  |
| DELETE | `/api/models/providers/X/sign-in` | endProviderSignIn |  |
| PUT | `/api/models/routing` | setRouting |  |
| GET | `/api/models/templates` | providerTemplates | the agent's provider catalog, read on the control session; a method-not-found answers an empty list |
| GET | `/api/models/usage` | planUsage |  |
| POST | `/api/models/usage/share` | chooseProviderShare | a person's choice about today's share of a provider's plan (provider-daily-share) |
| GET | `/api/network` | networkHosts |  |
| POST | `/api/network/decisions` | networkDecision |  |
| GET | `/api/network/pending` | networkPending |  |
| GET | `/api/notifications` | notifications |  |
| PUT | `/api/notifications` | saveNotifications |  |
| POST | `/api/notifications/test` | testNotifications |  |
| GET | `/api/notifications/tests/X` | notificationTest |  |
| GET | `/api/notifications/occurrences` | notificationOccurrences | the pending decisions this daemon tracks for a device with no Studio open (plan 5.3) |
| GET | `/api/notifications/occurrences/X` | notificationOccurrence | what a notification's link rechecks after sign-in: resolved, stale or gone (plan 5.3) |
| GET | `/api/push` | pushConfig | the device this Studio is open on, and whether the daemon can deliver to it |
| POST | `/api/push/subscriptions` | subscribePush | the browser's subscription is a credential: it goes in the body and never comes back |
| PUT | `/api/push/subscriptions/X` | savePushDevice | a device's name and event filters |
| DELETE | `/api/push/subscriptions/X` | removePushDevice | disables only that subscription |
| POST | `/api/push/subscriptions/X/test` | testPushDevice | a test to one device, recorded like a webhook's |
| POST | `/api/push/key/rotate` | rotatePushKey | every device must enable notifications again afterwards |
| GET | `/api/operator/state` | operatorState |  |
| PUT | `/api/operator/destinations` | rememberOperatorDestination |  |
| PUT | `/api/operator/dismissals` | dismissOperatorAsk |  |
| PUT | `/api/operator/drafts` | saveOperatorDraft |  |
| DELETE | `/api/operator/drafts` | deleteOperatorDraft |  |
| GET | `/api/pending` | pending |  |
| POST | `/api/pending/X/approve` | approveIntake |  |
| POST | `/api/pending/X/deny` | denyIntake |  |
| POST | `/api/permissions/X` | answerPermission |  |
| DELETE | `/api/projects` | removeProject | removes a project from every page, keeping its files (remove-project R1) |
| GET | `/api/projects` | projects |  |
| POST | `/api/projects` | — | dropped: the Studio adds a project through `POST /api/projects/new` ([new-project](new-project.md)) |
| GET | `/api/projects/removal` | projectRemoval | what removing a project would do, and what blocks it (remove-project R3) |
| POST | `/api/projects/friction` | projectFriction | ML-09: the selected project’s recent saved postmortems reviewed for two fixed tool-call friction signals without opening a session |
| POST | `/api/projects/friction/example` | projectFrictionExample | ML-09: one exact saved friction example reopened and verified without returning report text |
| GET | `/api/projects/health` | projectHealth |  |
| GET | `/api/projects/trust` | projectTrust | owner review of folder trust and executable hooks |
| POST | `/api/projects/trust` | decideProjectTrust | settles folder trust and hook selections |
| GET | `/api/projects/new` | newProjectOptions |  |
| POST | `/api/projects/new` | createProject |  |
| GET | `/api/projects/new/X` | projectCreation |  |
| POST | `/api/projects/recall` | searchProjectRecall | ML-08: the selected project’s stored history searched for one literal phrase without opening a session |
| POST | `/api/projects/recall/context` | projectRecallContext | ML-08: one exact stored turn and its bounded neighbours from the selected project |
| GET | `/api/projects/settings` | projectSettings |  |
| PUT | `/api/projects/settings` | putProjectSettings |  |
| GET | `/api/prompts/recent` | recentPrompts |  |
| POST | `/api/prune` | prune |  |
| GET | `/api/pulls` | pulls |  |
| GET | `/api/pulls/X` | pull |  |
| POST | `/api/pulls/X/fix` | fixPull |  |
| POST | `/api/pulls/X/fix/stop` | stopPullFix |  |
| POST | `/api/questions/X` | answerQuestion |  |
| GET | `/api/recipes` | recipes |  |
| DELETE | `/api/recipes/X` | deleteRecipe |  |
| GET | `/api/recipes/X` | — | dropped: the app reads the recipe list; one recipe by name has no caller |
| PUT | `/api/recipes/X` | saveRecipe |  |
| POST | `/api/recipes/X/copy` | copyRecipe |  |
| POST | `/api/recipes/X/run` | runRecipe |  |
| GET | `/api/repos` | repos |  |
| POST | `/api/repos` | registerRepo |  |
| DELETE | `/api/repos/X` | removeRepo |  |
| POST | `/api/repos/X/discover` | discoverRepo |  |
| GET | `/api/repos/X/factory-capabilities` | forgeCapabilities | what the forge offers the factory, for the Connections row and detail |
| GET | `/api/repos/X/issues` | issues |  |
| POST | `/api/repos/X/issues/X/spawn` | — | dropped: the new-work dialog starts an agent through spawn; the issue shortcut has no caller |
| GET | `/api/repos/X/preview-environments?ref=…` | — | dropped: no screen reads preview environments; a preview is opened through the agent’s own /preview route |
| GET | `/api/repos/X/status-contexts?branch=…` | statusContexts | the contexts a branch’s recent commits carry, for the expected-checks editor |
| POST | `/api/repos/X/webhook-secret` | issueWebhookSecret |  |
| POST | `/api/reroutes/X/undo` | undoReroute |  |
| GET | `/api/runs` | runs |  |
| POST | `/api/runs` | — | dropped: the app lists a run and answers the question it stopped on; it never starts one |
| GET | `/api/runs/X` | — | dropped: a run is reached through its thread and its list entry’s digest; reading one by id has no caller |
| POST | `/api/runs/X/answer` | answerRun |  |
| GET | `/api/schedules` | schedules |  |
| POST | `/api/schedules` | saveSchedule |  |
| GET | `/api/schedules/X` | saveSchedule |  |
| DELETE | `/api/schedules/X` | deleteSchedule |  |
| PUT | `/api/schedules/X` | saveSchedule |  |
| POST | `/api/schedules/X/run` | runSchedule |  |
| GET | `/api/secrets` | secrets |  |
| DELETE | `/api/secrets/X` | deleteSecret |  |
| PUT | `/api/secrets/X` | putSecret |  |
| GET | `/api/secrets/status` | secretsStatus |  |
| GET | `/api/sessions` | sessions |  |
| POST | `/api/sessions` | — | dropped: the app starts work through spawn; the web client’s own session create and list have no caller |
| GET | `/api/sessions/all` | sessionIndex |  |
| DELETE | `/api/sessions/X` | deleteSession | agent control, decision 5: the thread header deletes an idle conversation |
| GET | `/api/sessions/X/agent-options` | agentOptions | the external agent's model and effort options for one session |
| POST | `/api/sessions/X/agent-options` | setAgentOption | chooses one of the agent's options for a session |
| GET | `/api/sessions/X/access` | access |  |
| PATCH | `/api/sessions/X/access` | — | dropped: the PATCH that changes access has no caller; a session’s access is answered through the asks |
| GET | `/api/sessions/X/agent-options` | agentOptions | the session’s model and effort options; also serves Marshal’s own conversation |
| POST | `/api/sessions/X/agent-options` | setAgentOption | chooses the session’s model or effort; also serves Marshal’s own conversation |
| POST | `/api/sessions/X/cancel` | cancel |  |
| GET | `/api/sessions/X/last-request` | lastRequest |  |
| POST | `/api/sessions/X/load` | openSession |  |
| POST | `/api/sessions/X/mode` | setMode |  |
| GET | `/api/sessions/X/nodes/X` | node |  |
| POST | `/api/sessions/X/prompt` | prompt |  |
| GET | `/api/sessions/X/recall?q=&cursor=` | recall | ML-05: the active project's live transcripts and archived generations searched for one literal phrase |
| POST | `/api/sessions/X/recall/context` | recallContext | ML-05: the matching turn with one eligible neighbour each side, or five more with `loadMore` |
| POST | `/api/sessions/X/recall/quote` | recallQuote | ML-05: the whole new draft text, quoted turns cited and capped at 8 KiB; never sends |
| GET | `/api/sessions/X/commands` | commands |  |
| POST | `/api/sessions/X/commands/X` | runCommand |  |
| GET | `/api/sessions/X/roster` | sessionRoster |  |
| GET | `/api/sessions/X/stack` | stack |  |
| GET | `/api/sessions/X/saved` | savedTranscript | transcript-opens-fast: the stored transcript, read without starting the agent |
| POST | `/api/sessions/X/steer` | steer |  |
| POST | `/api/sessions/X/subagents/X/cancel` | cancelSubagent | agent control, decision 2: a live subagent is cancelled from its own thread |
| POST | `/api/sessions/X/subagents/X/steer` | steerSubagent | agent control, decision 3: a live subagent is steered through its own composer |
| GET | `/api/sessions/X/step-diffs` | stepDiffs |  |
| GET | `/api/status-links` | statusLinks |  |
| POST | `/api/status-links` | createStatusLink |  |
| DELETE | `/api/status-links/X` | revokeStatusLink |  |
| GET | `/api/usage` | usage |  |
| GET | `/api/watches` | watches |  |
| POST | `/api/watches` | createWatch |  |
| DELETE | `/api/watches/X/X` | stopWatch |  |
| GET | `/api/workspaces` | environments |  |
| POST | `/api/workspaces` | createEnvironment |  |
| GET | `/api/workspaces/X?version=…` | environment |  |
| DELETE | `/api/workspaces/X` | deleteEnvironment |  |
| GET | `/api/workspaces/X/builds` | environmentBuilds |  |
| POST | `/api/workspaces/X/builds` | startEnvironmentBuild |  |
| GET | `/api/workspaces/X/builds/X/events` | environmentBuildLog |  |
| POST | `/api/workspaces/X/ca/rotate` | — | dropped: rotating a template’s certificate is not built |
| GET | `/api/workspaces/X/diff` | — | dropped: a version-to-version diff is not built; the designer shows the source |
| PUT | `/api/workspaces/X/draft` | saveEnvironmentDraft |  |
| POST | `/api/workspaces/X/patch` | — | dropped: the designer saves the whole source; the layer-patch route has no caller |
| PUT | `/api/workspaces/X/pool` | — | dropped: the panel reports the warm pool; sizing it is not built |
| POST | `/api/workspaces/X/publish` | publishEnvironment |  |
| POST | `/api/workspaces/X/shell` | — | dropped: the Svelte client opened a test shell in a workspace’s container, and the app’s terminal is an agent’s (`openTerminal` takes an agent id), so neither this nor the shell’s events, input, resize and close routes have a caller |
