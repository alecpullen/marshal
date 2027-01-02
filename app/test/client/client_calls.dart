/// Every [BridgeClient] method, with how the live suite covers it.
///
/// The value is either the live test file that calls the method
/// (`live/hosts_projects_test.dart`) or the reason the live suite does not,
/// beginning `requests only: `. A live file may name the app-side API it sends
/// the call through after ` · ` (`live/factory_test.dart · FactoryStore`), for
/// a method no screen names because the app's own store builds it. Two tests
/// in `requests_test.dart` hold this
/// table to the client: one fails on a method the table does not mention and
/// on an entry that names no method, and one fails when a claim names a file
/// that does not exist or does not call the method. Overclaiming is therefore
/// a test failure, not a comment.
///
/// A method covered here is exercised twice over: `requests_test.dart` sends
/// its request through a recording transport and `web/bridge` replays that
/// record against the real routes, and the live suite calls it against a
/// seeded bridge and asserts what came back.
const Map<String, String> clientCalls = {
  'access': 'live/fleet_test.dart',
  'hooks':
      'requests only: the fixture runs no agent session to serve hook '
      'management',
  'projectTrust':
      'requests only: the owner trust review needs a registered project, '
      'which the fixture does not hold',
  'decideProjectTrust':
      'requests only: settles folder trust in the host trust store',
  'closeBacklogNotes':
      'requests only: the backlog store is per-project state the fixture '
      'does not seed',
  'answerThreadQuestions':
      'requests only: the fixture seeds no unanswered question set',
  'closeThread': 'live/threads_test.dart',
  'createThread': 'live/threads_test.dart',
  'deleteThread': 'live/threads_test.dart',
  'openThread': 'requests only: the fixture runs no agent for a thread',
  'resendThreadMessage':
      'requests only: the fixture runs no agent for a thread',
  'chooseThreadCrew':
      'requests only: the live thread fixture has no provider pool to choose',
  'closeThreadReady': 'live/threads_test.dart',
  'pressThreadReady': 'live/threads_test.dart',
  'thread': 'live/threads_test.dart',
  'threadDocument': 'live/threads_test.dart',
  'threadDocuments': 'live/threads_test.dart',
  'threadProgress': 'live/threads_test.dart',
  'renameThread': 'live/threads_test.dart',
  'sendThreadMessage': 'live/threads_test.dart',
  'threads': 'live/threads_test.dart',
  'addHost': 'requests only: writes fleet.toml on the daemon host',
  'addReviewComment': 'live/inspector_test.dart',
  'agentInstall': 'requests only: no install is in progress in the fixture',
  'agentOptions':
      'requests only: the fixture runs no external agent with options',
  'agentRegistry':
      'requests only: the registry is fetched from a network source',
  'agents': 'live/fleet_test.dart',
  'allowExternalAgents': 'requests only: writes the trust store',
  'answerMarshalDecision':
      'requests only: the fixture runs no Marshal agent to watch or ask',
  'answerPermission': 'live/fleet_test.dart',
  'answerQuestion': 'live/fleet_test.dart',
  'answerRun':
      'requests only: a run is a coordinator delivery the fixture never makes',
  'applySkillDraft':
      'requests only: applying writes a skill file into the trusted project '
      'store',
  'approveIntake':
      'requests only: intake needs a pending submission from a forge poll',
  'approvePreference':
      'requests only: preference operations need a host-local preference '
      'ledger the fixture does not seed',
  'approveSuggestion':
      'requests only: a project suggestion is queued by a reflection the '
      'fixture does not run',
  'audit': 'live/settings_test.dart',
  'auditLog': 'live/settings_test.dart',
  'backlog':
      'requests only: the backlog store is per-project state the fixture '
      'does not seed',
  'backlogEntry':
      'requests only: the backlog store is per-project state the fixture '
      'does not seed',
  'backlogNotes':
      'requests only: the backlog store is per-project state the fixture '
      'does not seed',
  'budgets': 'live/settings_test.dart',
  'cancel': 'live/fleet_test.dart',
  'cancelAgentInstall':
      'requests only: no install is in progress in the fixture',
  'cancelSubagent':
      'requests only: cancelling needs a live subagent turn the fixture never '
      'starts',
  'ciHistory': 'live/automations_test.dart',
  'ciHistoryEntry':
      'requests only: a fixer run is journalled by a turn the fixture does '
      'not run',
  'clients': 'live/settings_test.dart',
  'closeTerminal':
      'requests only: terminals are a live PTY the fixture does not start',
  'commands':
      'requests only: the palette is drawn through ComposerModel, which no '
      'live test builds',
  'commitDraft': 'live/inspector_test.dart',
  'confirmPlugin':
      'requests only: a plugin scan needs a staged archive on disk',
  'confirmSkill':
      'requests only: a skill stage needs a written staging directory',
  'convertSuggestionToPreference':
      'requests only: preference operations need a host-local preference '
      'ledger the fixture does not seed',
  'convertWorkingDraft': 'live/factory_test.dart',
  'coordinatorAssignments':
      'requests only: coordinator tasks need a source thread and workers',
  'coordinatorAttention':
      'requests only: coordinator tasks need a source thread and workers',
  'coordinatorPeerGrants':
      'requests only: the grants are listed by the host\'s own Settings, which '
      'no live suite opens',
  'coordinatorSourceView':
      'requests only: coordinator tasks need a source thread and workers',
  'coordinatorTask':
      'requests only: coordinator tasks need a source thread and workers',
  'coordinatorTasks': 'live/factory_test.dart',
  'copyRecipe': 'live/automations_test.dart',
  'createBacklogEntry':
      'requests only: the backlog store is per-project state the fixture '
      'does not seed',
  'createClient': 'live/settings_test.dart',
  'createPreference':
      'requests only: preference operations need a host-local preference '
      'ledger the fixture does not seed',
  'createCoordinatorTask':
      'requests only: coordinator tasks need a source thread and workers',
  'createEnvironment': 'live/settings_test.dart',
  'createFactoryItem': 'live/factory_test.dart',
  'createProject':
      'requests only: a clone runs git against a remote the fixture does not '
      'serve',
  'createProvider':
      'requests only: a create adds a user-global provider the fixture never '
      'has, and the setup sheet covers the write',
  'createStatusLink': 'live/settings_test.dart',
  'createWatch': 'live/automations_test.dart',
  'createWorkingDraft': 'live/factory_test.dart',
  'credentials': 'live/settings_test.dart',
  'daemon': 'live/hosts_projects_test.dart',
  'deleteBacklogEntry':
      'requests only: the backlog store is per-project state the fixture '
      'does not seed',
  'deleteClient': 'live/settings_test.dart',
  'deleteCredential': 'live/settings_test.dart',
  'deleteEnvironment': 'live/settings_test.dart',
  'deleteExternalAgentSecret':
      'requests only: external agents are user-global configuration the '
      'fixture leaves unset',
  'deleteMemory':
      'requests only: deleting a memory needs one the fixture seeds',
  'deleteOperatorDraft':
      'requests only: operator state is per person and the fixture has none',
  'deleteRecipe': 'live/automations_test.dart',
  'deleteSchedule': 'live/automations_test.dart',
  'deleteSecret': 'live/settings_test.dart',
  'deleteSession':
      'requests only: deleting a conversation removes a session the live '
      'fixture keeps',
  'deleteWorkingDraft': 'live/factory_test.dart',
  'denyIntake':
      'requests only: intake needs a pending submission from a forge poll',
  'diff': 'live/inspector_test.dart',
  'discard':
      'requests only: discarding an agent tears down a worktree the fixture '
      'still needs',
  'discardPlugin':
      'requests only: a plugin scan needs a staged archive on disk',
  'discardReviewDraft': 'live/automations_test.dart',
  'discardSkill': 'live/library_test.dart',
  'discoverRepo':
      'requests only: repository discovery reads a remote the fixture does '
      'not serve',
  'disk': 'live/settings_test.dart',
  'dismissOperatorAsk':
      'requests only: operator state is per person and the fixture has none',
  'dismissPreference':
      'requests only: preference operations need a host-local preference '
      'ledger the fixture does not seed',
  'dismissSkillDraft':
      'requests only: dismissing marks a pending /learn draft, and no live '
      'test drafts one',
  'dismissSuggestion':
      'requests only: a project suggestion is queued by a reflection the '
      'fixture does not run',
  'dropMarshalCommitment':
      'requests only: the fixture runs no Marshal agent to watch or ask',
  'editPreference':
      'requests only: preference operations need a host-local preference '
      'ledger the fixture does not seed',
  'editReviewDraft': 'live/automations_test.dart',
  'editSkillDraft':
      'requests only: editing needs a pending /learn draft, and no live test '
      'drafts one',
  'editSuggestion':
      'requests only: a project suggestion is queued by a reflection the '
      'fixture does not run',
  'environment': 'live/settings_test.dart',
  'environmentBuildLog':
      'requests only: an environment build needs a container runtime',
  'environmentBuilds': 'requests only: a build needs a container runtime',
  'environments': 'live/settings_test.dart',
  'exit':
      'requests only: exiting an agent tears down the worktree the fixture '
      'inspects',
  'removeExternalAgentAccount':
      'requests only: external agents are user-global configuration the '
      'fixture leaves unset',
  'setExternalAgentAccount':
      'requests only: external agents are user-global configuration the '
      'fixture leaves unset',
  'setExternalAgentOwner':
      'requests only: external agents are user-global configuration the '
      'fixture leaves unset',
  'externalAgents':
      'requests only: external agents are user-global configuration the '
      'fixture leaves unset',
  'factoryClosedItems':
      'requests only: no screen reads closed items yet, so nothing sends it',
  'factoryCommand': 'live/factory_test.dart · FactoryStore.approve',
  'factoryDiscard': 'live/factory_test.dart · FactoryStore.discardMany',
  'factoryGrant': 'live/settings_test.dart',
  'factoryHealth':
      'requests only: the health report reads a scheduler the fixture does '
      'not run',
  'factoryHostSettings':
      'requests only: a host settings read needs a factory host the fixture '
      'does not publish',
  'factoryHostCapacities':
      'requests only: each host\'s capacity report needs a factory host the '
      'fixture does not publish',
  'factoryDefaults':
      'requests only: the Studio reads host-advertised verification profiles '
      'through the handoff and revision models, which the live fixture does '
      'not open',
  'factoryItem': 'live/factory_test.dart',
  'factoryItemPicture':
      'requests only: the fixture holds no picture for an item to serve',
  'factoryItemPictures':
      'requests only: the fixture holds no picture for an item to serve',
  'factoryItems': 'live/factory_test.dart',
  'factorySecondLook':
      'requests only: the fixture holds no second-look answer for an item to '
      'serve',
  'factoryItemStatus':
      'requests only: one item\'s status needs a worker or a retained '
      'checkout the fixture never starts',
  'factoryItemSummaries': 'live/factory_test.dart · FactoryStore.refresh',
  'factoryQueue':
      'requests only: the queue reads the scheduler the fixture does not run',
  'factoryRefreshSources':
      'requests only: the Studio\'s create sheet sends no source reference, '
      'so the fixture\'s draft records no file for a refresh to re-read',
  'factoryRoutes':
      'requests only: a bulk route change re-points in-flight items the '
      'fixture does not hold',
  'factoryStackPreview':
      'requests only: a merge stack needs work items the fixture never builds',
  'mergeFactoryStack':
      'requests only: a merge stack needs work items the fixture never builds',
  'stopFactoryStack':
      'requests only: a merge stack needs work items the fixture never builds',
  'factorySetPriority':
      'requests only: no screen sets priority until the Studio surfaces land',
  'factoryReviewStats':
      'requests only: a review-stats table needs a journal with review '
      'effects the fixture does not seed',
  'factorySettingsVersion': 'live/hosts_projects_test.dart',
  'marshalHome':
      'requests only: the fixture runs no Marshal agent to watch or ask',
  'marshalWatch':
      'requests only: the fixture runs no Marshal agent to watch or ask',
  'pauseFactory':
      'requests only: a pause would halt the host the other live checks use',
  'resumeFactory':
      'requests only: resuming needs a pause the live fixture never sets',
  'factoryStatuses':
      'requests only: statuses need a worker or a retained checkout the '
      'fixture never starts',
  'factoryTimeline':
      'requests only: a timeline needs a journal the fixture does not seed',
  'factoryItemUsage':
      'requests only: usage needs a journal and ledger the fixture does not '
      'seed',
  'factoryItemOverview':
      'requests only: an overview needs a journal the fixture does not seed',
  'factoryPlanCheck':
      'requests only: a plan check needs a repository the fixture does not '
      'clone',
  'factoryWorkerProgress':
      'requests only: progress needs a factory worker the fixture never '
      'starts',
  'factoryWorkerTranscript':
      'requests only: a worker transcript needs a factory worker the fixture '
      'never starts',
  'fetchAgentRegistry':
      'requests only: the registry is fetched from a network source',
  'file': 'live/inspector_test.dart',
  'files': 'live/inspector_test.dart',
  'fixPull':
      'requests only: fixing a pull request dispatches a worker the fixture '
      'does not run',
  'fleetEvents':
      'requests only: a fleet event stream needs a turn that emits updates, '
      'and the fixture runs none',
  'forgeCapabilities':
      'requests only: a capability report needs a forge the fixture does not '
      'configure',
  'forgetPreference':
      'requests only: preference operations need a host-local preference '
      'ledger the fixture does not seed',
  'freezePlan':
      'requests only: the planner was retired by docs/external-agents/',
  'gate': 'live/inspector_test.dart',
  'handOffPlan':
      'requests only: the planner was retired by docs/external-agents/',
  'hold':
      'requests only: holding needs a live agent child the fixture does not '
      'run',
  'hosts': 'live/hosts_projects_test.dart',
  'identity': 'live/settings_test.dart',
  'inbox': 'live/fleet_test.dart',
  'installExternalAgent':
      'requests only: an install downloads and verifies an archive from a '
      'network source',
  'issues': 'live/inspector_test.dart',
  'issuePlans':
      'requests only: the fixture reads issues from a forge it does not serve',
  'planIssue':
      'requests only: planning an issue starts a thread the fixture does not '
      'run',
  'dropIssuePlan':
      'requests only: an issue record is per-project state the fixture does '
      'not seed',
  'issueCoordinatorPeerGrant':
      'requests only: granting factory work needs an origin instance and a '
      'project on the destination the fixture does not hold',
  'issueWebhookSecret':
      'requests only: the secret is generated by the forge configuration the '
      'fixture does not have',
  'lastRequest': 'live/inspector_test.dart',
  'manualSkillDraft':
      'requests only: the manual path writes a draft with no model call, and '
      'no live test drafts one',
  'marshalAccess': 'live/settings_test.dart',
  'memory': 'live/library_test.dart',
  'memorySuggestions': 'live/library_test.dart',
  'mergeAgent':
      'requests only: merging needs a git worktree with a committed change '
      'and a clean finish',
  'models': 'live/settings_test.dart',
  'similarModels':
      'requests only: the fixture serves no other provider\'s model list',
  'networkAgents': 'live/settings_test.dart',
  'networkDecision':
      'requests only: a network decision answers a pending request the '
      'fixture does not raise',
  'networkHosts': 'live/settings_test.dart',
  'networkPending': 'live/settings_test.dart',
  'networkRequests': 'live/settings_test.dart',
  'newProjectOptions': 'live/hosts_projects_test.dart',
  'node': 'live/inspector_test.dart',
  'notificationOccurrence':
      'requests only: occurrences come from a daemon that tracks asks for an '
      'open Studio',
  'notificationOccurrences':
      'requests only: occurrences come from a daemon that tracks asks for an '
      'open Studio',
  'notifications': 'live/settings_test.dart',
  'notificationTest':
      'requests only: a test notification needs a webhook receiver the '
      'fixture does not serve',
  'openSession': 'live/fleet_test.dart',
  'openTerminal':
      'requests only: terminals are a live PTY the fixture does not start',
  'operatorState':
      'requests only: operator state is per person and the fixture has none',
  'overrideBudget':
      'requests only: an override needs an agent paused at a cap the fixture '
      'never spends',
  'patch':
      'requests only: the patch is written for a merged worktree the fixture '
      'does not make',
  'pauseAgent':
      'requests only: pausing holds the agent for a terminal the fixture '
      'does not open',
  'pending': 'live/fleet_test.dart',
  'planSnapshot':
      'requests only: the planner was retired by docs/external-agents/',
  'plugins': 'live/library_test.dart',
  'postReviewDraft':
      'requests only: posting needs a forge pull request the fixture does '
      'not serve',
  'preferences':
      'requests only: preference operations need a host-local preference '
      'ledger the fixture does not seed',
  'preview':
      'requests only: a preview needs a listening port inside an agent '
      'container',
  'previewSkill': 'live/library_test.dart',
  'probeExternalAgent':
      'requests only: external agents are user-global configuration the '
      'fixture leaves unset',
  'probeProvider': 'requests only: probing a provider reaches the provider',
  'projectCreation':
      'requests only: a clone runs git against a remote the fixture does not '
      'serve',
  'projectRemoval':
      'requests only: removing a project is exercised in '
      'test/model/remove_project_model_test.dart over the model, not a seeded '
      'bridge',
  'removeProject':
      'requests only: removing a project is exercised in '
      'test/model/remove_project_model_test.dart over the model, not a seeded '
      'bridge',
  'projectDocument': 'live/hosts_projects_test.dart',
  'projectFriction':
      'requests only: project friction is exercised in '
      'test/ui/project/project_friction_test.dart over a fake transport, not a '
      'seeded bridge',
  'projectFrictionExample':
      'requests only: project friction is exercised in '
      'test/ui/project/project_friction_test.dart over a fake transport, not a '
      'seeded bridge',
  'projectHealth': 'live/hosts_projects_test.dart',
  'projectRecallContext':
      'requests only: project inspection is exercised in '
      'test/ui/project/project_recall_test.dart over a fake transport, not a '
      'seeded bridge',
  'projects': 'live/hosts_projects_test.dart',
  'projectSettings': 'live/hosts_projects_test.dart',
  'promoteMemory': 'live/library_test.dart',
  'prompt': 'live/fleet_test.dart',
  'providerSignIn':
      'requests only: a sign-in needs the device endpoints the fixture does '
      'not serve',
  'providerTemplates': 'live/settings_test.dart',
  'startProviderSignIn':
      'requests only: a sign-in needs the device endpoints the fixture does '
      'not serve',
  'endProviderSignIn':
      'requests only: signing out reaches the subscription store the fixture '
      'does not hold',
  'planUsage':
      'requests only: no screen reads it yet, and a reading needs a provider '
      'with a usage reader the fixture does not configure',
  'chooseProviderShare':
      'requests only: no screen reads it yet, and a reading needs a provider '
      'with a usage reader the fixture does not configure',
  'prune':
      'requests only: pruning reclaims mirrors and work directories a '
      'fixture does not create',
  'publishEnvironment': 'requests only: publishing needs a container runtime',
  'pull': 'live/inspector_test.dart',
  'pulls': 'live/inspector_test.dart',
  'pushConfig':
      'requests only: Web Push needs a VAPID key the fixture does not install',
  'putCredential': 'live/settings_test.dart',
  'putFactoryGrant': 'live/settings_test.dart',
  'putMarshalAccessDefault': 'live/settings_test.dart',
  'putMarshalAccessOverride': 'live/settings_test.dart',
  'putMarshalSelection':
      'requests only: a selection answers an ambiguous enrollment, and the '
      'fixture\'s session is enrolled on one project at most',
  'putFactoryHostSettings':
      'requests only: a host settings write needs a factory host the fixture '
      'does not publish',
  'putProjectDocument': 'live/hosts_projects_test.dart',
  'putProjectSettings': 'live/hosts_projects_test.dart',
  'putSecret': 'live/settings_test.dart',
  'recall':
      'requests only: search is exercised in test/ui/recall_test.dart over a '
      'fake RecallSource, not a seeded bridge',
  'recallContext':
      'requests only: inspection is exercised in test/ui/recall_test.dart over '
      'a fake RecallSource, not a seeded bridge',
  'recallQuote':
      'requests only: quoting is exercised in test/ui/thread/'
      'recall_quote_test.dart and test/ui/recall_test.dart over a fake '
      'RecallSource, not a seeded bridge',
  'recentPrompts': 'live/automations_test.dart',
  'recipes': 'live/automations_test.dart',
  'recordPrompt':
      'requests only: a send admission needs the receipt ledger the fixture '
      'does not configure',
  // The record is the capability probe that decides whether the receipt list
  // is readable at all; a daemon that advertised it would read the same route
  // through the list's own envelope.
  'recordsSends':
      'requests only: the fixture daemon advertises no send-receipt '
      'capability, so there is nothing to read',
  'recordSteer':
      'requests only: a steer admission needs the receipt ledger the fixture '
      'does not configure',
  'registerRepo': 'live/settings_test.dart',
  'rememberOperatorDestination':
      'requests only: operator state is per person and the fixture has none',
  'removeHost': 'requests only: writes fleet.toml on the daemon host',
  'removePlugin':
      'requests only: removing a plugin edits the user\'s plugin directory',
  'removePushDevice':
      'requests only: Web Push needs a VAPID key the fixture does not install',
  'removeRepo': 'live/settings_test.dart',
  'removeSkill':
      'requests only: removing a skill edits the user\'s skill directory',
  'repos': 'live/settings_test.dart',
  'resolveReviewComment': 'live/inspector_test.dart',
  'resumeAgent':
      'requests only: resuming releases a hold the fixture never takes',
  'revokeCoordinatorPeerGrant':
      'requests only: revoking needs a grant the destination issued, which no '
      'live suite issues',
  'retryCoordinatorAssignment':
      'requests only: coordinator tasks need a source thread and workers',
  'revertSkillDraft':
      'requests only: reverting needs an applied /learn draft, and no live '
      'test drafts one',
  'reviewComments': 'live/inspector_test.dart',
  'reviewDraft': 'live/automations_test.dart',
  'reviewDrafts': 'live/automations_test.dart',
  'revokeStatusLink': 'live/settings_test.dart',
  'rollbackExternalAgent':
      'requests only: rollback needs an installed external agent',
  'rotatePushKey':
      'requests only: Web Push needs a VAPID key the fixture does not install',
  'runCommand':
      'requests only: running one is ComposerModel\'s job, and no live test '
      'builds it',
  'runRecipe':
      'requests only: running a recipe starts a turn the fixture does not '
      'script',
  'runReviewBot':
      'requests only: the review bot needs a forge pull request the fixture '
      'does not serve',
  'runs': 'live/factory_test.dart',
  'runSchedule':
      'requests only: running a schedule starts a turn the fixture does not '
      'script',
  'saveBudgets': 'live/settings_test.dart',
  'saveEnvironmentDraft': 'live/settings_test.dart',
  'saveNotifications': 'live/settings_test.dart',
  'saveOperatorDraft':
      'requests only: operator state is per person and the fixture has none',
  'savePushDevice':
      'requests only: Web Push needs a VAPID key the fixture does not install',
  'saveRecipe': 'live/automations_test.dart',
  'saveSchedule': 'live/automations_test.dart',
  'saveWorkingDraft': 'live/factory_test.dart',
  'savedTranscript':
      'requests only: the saved read is covered by the bridge tests',
  'scanPlugin': 'requests only: a plugin scan needs a staged archive on disk',
  'schedules': 'live/automations_test.dart',
  'secrets': 'live/settings_test.dart',
  'secretsStatus': 'live/settings_test.dart',
  'searchProjectRecall':
      'requests only: project search is exercised in '
      'test/ui/project/project_recall_test.dart over a fake transport, not a '
      'seeded bridge',
  'sendDraftToAuthor':
      'requests only: sending to the author needs a forge pull request the '
      'fixture does not serve',
  'sendReceipt':
      'requests only: no send is admitted under a request id in the fixture',
  'sessionEvents': 'live/fleet_test.dart',
  'sessionIndex': 'live/fleet_test.dart',
  'sessionRoster': 'live/fleet_test.dart',
  'sessions': 'live/fleet_test.dart',
  'setExternalAgents':
      'requests only: external agents are user-global configuration the '
      'fixture leaves unset',
  'setExternalAgentSecret':
      'requests only: external agents are user-global configuration the '
      'fixture leaves unset',
  'setMarshalWatching':
      'requests only: the fixture runs no Marshal agent to watch or ask',
  'setMemoryConfidence':
      'requests only: a confidence change needs a memory the fixture seeds',
  'setMode': 'live/fleet_test.dart',
  'setAgentOption':
      'requests only: the fixture runs no external agent with options',
  'setModelOverrides': 'live/settings_test.dart',
  // The recorded request is the unconditional read that opens the call; the
  // conditioned settings write it then sends is the same route
  // putProjectSettings covers, which is why the record names only one.
  'setProjectAutoFix':
      'requests only: writes a project document the fixture does not seed '
      'automations in',
  'setProviderKey': 'live/settings_test.dart',
  'setProviders': 'live/settings_test.dart',
  'setRouting': 'live/settings_test.dart',
  'setSkillType':
      'requests only: a type edit writes a skill file, and no live suite '
      'edits a skill',
  'skillDrafts':
      'requests only: listing drafts needs a session with a /learn run, and no '
      'live suite runs one',
  'skills': 'live/library_test.dart',
  'spawn': 'live/fleet_test.dart',
  'stack': 'live/fleet_test.dart',
  'stackRead':
      'requests only: the live suite reads a transcript through `stack`',
  'startBacklogEntry':
      'requests only: the backlog store is per-project state the fixture '
      'does not seed',
  'startDrain':
      'requests only: draining needs a staged update pair on the daemon',
  'startEnvironmentBuild': 'requests only: a build needs a container runtime',
  'statusContexts':
      'requests only: commit status contexts are read from the forge the '
      'fixture does not configure',
  'statusLinks': 'live/settings_test.dart',
  'steer': 'live/fleet_test.dart',
  'steerSubagent':
      'requests only: steering needs a subagent turn the fixture never starts',
  'stepDiffs': 'live/inspector_test.dart',
  'stopCoordinatorTask':
      'requests only: coordinator tasks need a source thread and workers',
  'stopPullFix':
      'requests only: stopping a fix needs a worker the fixture does not run',
  'stopWatch': 'live/automations_test.dart',
  'subscribePush':
      'requests only: Web Push needs a VAPID key the fixture does not install',
  'suggestionEvidence':
      'requests only: a resolved citation needs a saved reflection the '
      'fixture does not seed',
  'suggestions':
      'requests only: a project suggestion is queued by a reflection the '
      'fixture does not run',
  'terminalEvents':
      'requests only: terminals are a live PTY the fixture does not start',
  'terminalInput':
      'requests only: terminals are a live PTY the fixture does not start',
  'terminalRelease':
      'requests only: terminals are a live PTY the fixture does not start',
  'terminalResize':
      'requests only: terminals are a live PTY the fixture does not start',
  'testNotifications':
      'requests only: a test notification needs a webhook receiver the '
      'fixture does not serve',
  'testPushDevice':
      'requests only: Web Push needs a VAPID key the fixture does not install',
  'undoReroute':
      'requests only: undoing a reroute needs a tripped watch that rewrote '
      'config',
  'undoSkillType':
      'requests only: undoing a type edit needs a type ML-04 set, and no live '
      'suite sets one',
  'undoSuggestion':
      'requests only: undoing applies a memory the fixture does not seed',
  'updateBacklogEntry':
      'requests only: the backlog store is per-project state the fixture '
      'does not seed',
  'usage': 'live/settings_test.dart',
  'verify': 'live/inspector_test.dart',
  'watches': 'live/automations_test.dart',
  'withdrawDrain':
      'requests only: withdrawing needs a drain the daemon recorded',
  'workingDraft': 'live/factory_test.dart',
  'workingDrafts': 'live/factory_test.dart',
  'writtenBacklog':
      'requests only: the backlog store is per-project state the fixture '
      'does not seed',
  'yieldDrain':
      'requests only: yielding needs a drain the daemon recorded '
      '(fast restart, R5)',
};
