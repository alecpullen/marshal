/// Every [BridgeClient] method, with how the live suite covers it.
///
/// The value is either the live test file that calls the method
/// (`live/hosts_projects_test.dart`) or the reason the live suite does not,
/// beginning `requests only: `. Two tests in `requests_test.dart` hold this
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
  'access':
      'requests only: a session needs an ACP child the fixture does not start',
  'addHost': 'requests only: writes fleet.toml on the daemon host',
  'addReviewComment':
      'requests only: the inspector live test is a later task of this plan',
  'agentInstall': 'requests only: no install is in progress in the fixture',
  'agentRegistry':
      'requests only: the registry is fetched from a network source',
  'agents': 'requests only: the fleet live test is a later task of this plan',
  'allowExternalAgents': 'requests only: writes the trust store',
  'answerPermission':
      'requests only: the fleet live test is a later task of this plan',
  'answerQuestion':
      'requests only: the fleet live test is a later task of this plan',
  'answerRun':
      'requests only: a run is a coordinator delivery the fixture never makes',
  'approveIntake':
      'requests only: intake needs a pending submission from a forge poll',
  'audit': 'requests only: the audit log is written by a turn the fixture never runs',
  'backlog': 'requests only: the backlog store is per-project state the fixture does not seed',
  'budgets':
      'requests only: the settings live test is a later task of this plan',
  'cancel': 'requests only: the fleet live test is a later task of this plan',
  'cancelAgentInstall':
      'requests only: no install is in progress in the fixture',
  'ciHistory':
      'requests only: the automations live test is a later task of this plan',
  'ciHistoryEntry':
      'requests only: the automations live test is a later task of this plan',
  'clients':
      'requests only: the settings live test is a later task of this plan',
  'closeTerminal':
      'requests only: terminals are a live PTY the fixture does not start',
  'commitDraft':
      'requests only: the inspector live test is a later task of this plan',
  'confirmPlugin':
      'requests only: a plugin scan needs a staged archive on disk',
  'confirmSkill':
      'requests only: a skill stage needs a written staging directory',
  'convertWorkingDraft':
      'requests only: the factory live test is a later task of this plan',
  'coordinatorAssignments':
      'requests only: coordinator tasks need a source thread and workers',
  'coordinatorAttention':
      'requests only: coordinator tasks need a source thread and workers',
  'coordinatorSourceView':
      'requests only: coordinator tasks need a source thread and workers',
  'coordinatorTask':
      'requests only: coordinator tasks need a source thread and workers',
  'coordinatorTasks':
      'requests only: the factory live test is a later task of this plan',
  'copyRecipe':
      'requests only: the automations live test is a later task of this plan',
  'createBacklogEntry': 'requests only: the backlog store is per-project state the fixture does not seed',
  'createClient':
      'requests only: the settings live test is a later task of this plan',
  'createCoordinatorTask':
      'requests only: coordinator tasks need a source thread and workers',
  'createEnvironment':
      'requests only: the settings live test is a later task of this plan',
  'createFactoryItem':
      'requests only: the factory live test is a later task of this plan',
  'createProject': 'requests only: a clone runs git against a remote the fixture does not serve',
  'createStatusLink':
      'requests only: the settings live test is a later task of this plan',
  'createWatch':
      'requests only: the automations live test is a later task of this plan',
  'createWorkingDraft':
      'requests only: the factory live test is a later task of this plan',
  'credentials':
      'requests only: the settings live test is a later task of this plan',
  'daemon': 'live/hosts_projects_test.dart',
  'deleteBacklogEntry': 'requests only: the backlog store is per-project state the fixture does not seed',
  'deleteClient':
      'requests only: the settings live test is a later task of this plan',
  'deleteCredential':
      'requests only: the settings live test is a later task of this plan',
  'deleteEnvironment':
      'requests only: the settings live test is a later task of this plan',
  'deleteExternalAgentSecret': 'requests only: external agents are user-global configuration the fixture leaves unset',
  'deleteMemory':
      'requests only: the library live test is a later task of this plan',
  'deleteOperatorDraft':
      'requests only: operator state is per person and the fixture has none',
  'deleteRecipe':
      'requests only: the automations live test is a later task of this plan',
  'deleteSchedule':
      'requests only: the automations live test is a later task of this plan',
  'deleteSecret':
      'requests only: the settings live test is a later task of this plan',
  'deleteWorkingDraft':
      'requests only: the factory live test is a later task of this plan',
  'denyIntake':
      'requests only: intake needs a pending submission from a forge poll',
  'diff': 'requests only: the inspector live test is a later task of this plan',
  'discard': 'requests only: discarding an agent tears down a worktree the fixture still needs',
  'discardPlugin':
      'requests only: a plugin scan needs a staged archive on disk',
  'discardReviewDraft':
      'requests only: the automations live test is a later task of this plan',
  'discardSkill':
      'requests only: a skill stage needs a written staging directory',
  'discoverRepo': 'requests only: repository discovery reads a remote the fixture does not serve',
  'disk': 'requests only: the settings live test is a later task of this plan',
  'dismissOperatorAsk':
      'requests only: operator state is per person and the fixture has none',
  'editReviewDraft':
      'requests only: the automations live test is a later task of this plan',
  'environment':
      'requests only: the settings live test is a later task of this plan',
  'environmentBuildLog':
      'requests only: an environment build needs a container runtime',
  'environmentBuilds':
      'requests only: the settings live test is a later task of this plan',
  'environments':
      'requests only: the settings live test is a later task of this plan',
  'exit': 'requests only: exiting an agent tears down the worktree the fixture inspects',
  'externalAgents': 'requests only: external agents are user-global configuration the fixture leaves unset',
  'factoryCommand':
      'requests only: the factory live test is a later task of this plan',
  'factoryGrant':
      'requests only: the settings live test is a later task of this plan',
  'factoryHealth':
      'requests only: the factory live test is a later task of this plan',
  'factoryHostSettings':
      'requests only: the factory live test is a later task of this plan',
  'factoryItem':
      'requests only: the factory live test is a later task of this plan',
  'factoryItems':
      'requests only: the factory live test is a later task of this plan',
  'factoryQueue':
      'requests only: the factory live test is a later task of this plan',
  'factorySettingsVersion': 'live/hosts_projects_test.dart',
  'factoryStatuses':
      'requests only: the factory live test is a later task of this plan',
  'factoryWorkerProgress':
      'requests only: the factory live test is a later task of this plan',
  'factoryWorkerTranscript': 'requests only: a worker transcript needs a factory worker the fixture never starts',
  'fetchAgentRegistry':
      'requests only: the registry is fetched from a network source',
  'file': 'requests only: the inspector live test is a later task of this plan',
  'files':
      'requests only: the inspector live test is a later task of this plan',
  'fixPull': 'requests only: fixing a pull request dispatches a worker the fixture does not run',
  'fleetEvents':
      'requests only: the fleet live test is a later task of this plan',
  'freezePlan':
      'requests only: the planner was retired by docs/external-agents/',
  'gate': 'requests only: the inspector live test is a later task of this plan',
  'handOffPlan':
      'requests only: the planner was retired by docs/external-agents/',
  'hosts': 'live/hosts_projects_test.dart',
  'inbox': 'requests only: the fleet live test is a later task of this plan',
  'installExternalAgent': 'requests only: an install downloads and verifies an archive from a network source',
  'issues':
      'requests only: the inspector live test is a later task of this plan',
  'issueWebhookSecret': 'requests only: the secret is generated by the forge configuration the fixture does not have',
  'lastRequest':
      'requests only: the inspector live test is a later task of this plan',
  'memory': 'requests only: the library live test is a later task of this plan',
  'memorySuggestions':
      'requests only: the library live test is a later task of this plan',
  'mergeAgent': 'requests only: merging needs a git worktree with a committed change and a clean finish',
  'models':
      'requests only: the settings live test is a later task of this plan',
  'networkAgents':
      'requests only: the settings live test is a later task of this plan',
  'networkDecision': 'requests only: a network decision answers a pending request the fixture does not raise',
  'networkHosts':
      'requests only: the settings live test is a later task of this plan',
  'networkPending':
      'requests only: the settings live test is a later task of this plan',
  'networkRequests':
      'requests only: the settings live test is a later task of this plan',
  'newProjectOptions': 'live/hosts_projects_test.dart',
  'node': 'requests only: the inspector live test is a later task of this plan',
  'notificationOccurrence': 'requests only: occurrences come from a daemon that tracks asks for an open Studio',
  'notificationOccurrences': 'requests only: occurrences come from a daemon that tracks asks for an open Studio',
  'notifications':
      'requests only: the settings live test is a later task of this plan',
  'notificationTest': 'requests only: a test notification needs a webhook receiver the fixture does not serve',
  'openSession':
      'requests only: the fleet live test is a later task of this plan',
  'openTerminal':
      'requests only: terminals are a live PTY the fixture does not start',
  'operatorState':
      'requests only: operator state is per person and the fixture has none',
  'patch': 'requests only: the patch is written for a merged worktree the fixture does not make',
  'pauseAgent':
      'requests only: the fleet live test is a later task of this plan',
  'pending': 'requests only: the fleet live test is a later task of this plan',
  'planSnapshot':
      'requests only: the planner was retired by docs/external-agents/',
  'plugins':
      'requests only: the library live test is a later task of this plan',
  'postReviewDraft': 'requests only: posting needs a forge pull request the fixture does not serve',
  'preview': 'requests only: a preview needs a listening port inside an agent container',
  'previewSkill':
      'requests only: a skill stage needs a written staging directory',
  'probeExternalAgent': 'requests only: external agents are user-global configuration the fixture leaves unset',
  'probeProvider': 'requests only: probing a provider reaches the provider',
  'projectCreation': 'requests only: a clone runs git against a remote the fixture does not serve',
  'projectDocument': 'live/hosts_projects_test.dart',
  'projectHealth': 'live/hosts_projects_test.dart',
  'projects': 'live/hosts_projects_test.dart',
  'projectSettings': 'live/hosts_projects_test.dart',
  'promoteMemory':
      'requests only: the library live test is a later task of this plan',
  'prompt': 'requests only: the fleet live test is a later task of this plan',
  'prune': 'requests only: pruning reclaims mirrors and work directories a fixture does not create',
  'publishEnvironment': 'requests only: publishing needs a container runtime',
  'pull': 'requests only: the inspector live test is a later task of this plan',
  'pulls':
      'requests only: the inspector live test is a later task of this plan',
  'pushConfig':
      'requests only: Web Push needs a VAPID key the fixture does not install',
  'putCredential':
      'requests only: the settings live test is a later task of this plan',
  'putFactoryGrant':
      'requests only: the settings live test is a later task of this plan',
  'putFactoryHostSettings':
      'requests only: the factory live test is a later task of this plan',
  'putProjectDocument': 'live/hosts_projects_test.dart',
  'putProjectSettings': 'live/hosts_projects_test.dart',
  'putSecret':
      'requests only: the settings live test is a later task of this plan',
  'recentPrompts':
      'requests only: the library live test is a later task of this plan',
  'recipes':
      'requests only: the automations live test is a later task of this plan',
  'recordPrompt':
      'requests only: the fleet live test is a later task of this plan',
  'recordsSends':
      'requests only: the fleet live test is a later task of this plan',
  'recordSteer':
      'requests only: the fleet live test is a later task of this plan',
  'registerRepo':
      'requests only: the settings live test is a later task of this plan',
  'rememberOperatorDestination':
      'requests only: operator state is per person and the fixture has none',
  'removeHost': 'requests only: writes fleet.toml on the daemon host',
  'removePlugin':
      'requests only: removing a plugin edits the user\'s plugin directory',
  'removePushDevice':
      'requests only: Web Push needs a VAPID key the fixture does not install',
  'removeRepo':
      'requests only: the settings live test is a later task of this plan',
  'removeSkill':
      'requests only: removing a skill edits the user\'s skill directory',
  'repos': 'requests only: the settings live test is a later task of this plan',
  'resolveReviewComment':
      'requests only: the inspector live test is a later task of this plan',
  'resumeAgent':
      'requests only: the fleet live test is a later task of this plan',
  'retryCoordinatorAssignment':
      'requests only: coordinator tasks need a source thread and workers',
  'reviewComments':
      'requests only: the inspector live test is a later task of this plan',
  'reviewDraft':
      'requests only: the automations live test is a later task of this plan',
  'reviewDrafts':
      'requests only: the automations live test is a later task of this plan',
  'revokeStatusLink':
      'requests only: the settings live test is a later task of this plan',
  'rollbackExternalAgent':
      'requests only: rollback needs an installed external agent',
  'rotatePushKey':
      'requests only: Web Push needs a VAPID key the fixture does not install',
  'runRecipe': 'requests only: running a recipe starts a turn the fixture does not script',
  'runReviewBot': 'requests only: the review bot needs a forge pull request the fixture does not serve',
  'runs': 'requests only: the factory live test is a later task of this plan',
  'runSchedule': 'requests only: running a schedule starts a turn the fixture does not script',
  'saveBudgets':
      'requests only: the settings live test is a later task of this plan',
  'saveEnvironmentDraft':
      'requests only: the settings live test is a later task of this plan',
  'saveNotifications':
      'requests only: the settings live test is a later task of this plan',
  'saveOperatorDraft':
      'requests only: operator state is per person and the fixture has none',
  'savePushDevice':
      'requests only: Web Push needs a VAPID key the fixture does not install',
  'saveRecipe':
      'requests only: the automations live test is a later task of this plan',
  'saveSchedule':
      'requests only: the automations live test is a later task of this plan',
  'saveWorkingDraft':
      'requests only: the factory live test is a later task of this plan',
  'scanPlugin': 'requests only: a plugin scan needs a staged archive on disk',
  'schedules':
      'requests only: the automations live test is a later task of this plan',
  'secrets':
      'requests only: the settings live test is a later task of this plan',
  'secretsStatus':
      'requests only: the settings live test is a later task of this plan',
  'sendDraftToAuthor': 'requests only: sending to the author needs a forge pull request the fixture does not serve',
  'sendReceipt':
      'requests only: the fleet live test is a later task of this plan',
  'sessionEvents':
      'requests only: the fleet live test is a later task of this plan',
  'sessionIndex':
      'requests only: the fleet live test is a later task of this plan',
  'sessionRoster':
      'requests only: the fleet live test is a later task of this plan',
  'setExternalAgents': 'requests only: external agents are user-global configuration the fixture leaves unset',
  'setExternalAgentSecret': 'requests only: external agents are user-global configuration the fixture leaves unset',
  'setMemoryConfidence':
      'requests only: the library live test is a later task of this plan',
  'setMode': 'requests only: the fleet live test is a later task of this plan',
  'setModelOverrides':
      'requests only: the settings live test is a later task of this plan',
  'setProjectAutoFix': 'requests only: writes a project document the fixture does not seed automations in',
  'setProviderKey':
      'requests only: writes the user keychain, which a test must not touch',
  'setProviders':
      'requests only: the settings live test is a later task of this plan',
  'setRouting':
      'requests only: the settings live test is a later task of this plan',
  'skills': 'requests only: the library live test is a later task of this plan',
  'spawn': 'requests only: the fleet live test is a later task of this plan',
  'stack': 'requests only: the fleet live test is a later task of this plan',
  'startBacklogEntry': 'requests only: the backlog store is per-project state the fixture does not seed',
  'startDrain':
      'requests only: draining needs a staged update pair on the daemon',
  'startEnvironmentBuild': 'requests only: a build needs a container runtime',
  'statusLinks':
      'requests only: the settings live test is a later task of this plan',
  'steer': 'requests only: the fleet live test is a later task of this plan',
  'stepDiffs':
      'requests only: the inspector live test is a later task of this plan',
  'stopCoordinatorTask':
      'requests only: coordinator tasks need a source thread and workers',
  'stopPullFix':
      'requests only: stopping a fix needs a worker the fixture does not run',
  'stopWatch':
      'requests only: the automations live test is a later task of this plan',
  'subscribePush':
      'requests only: Web Push needs a VAPID key the fixture does not install',
  'terminalEvents':
      'requests only: terminals are a live PTY the fixture does not start',
  'terminalInput':
      'requests only: terminals are a live PTY the fixture does not start',
  'terminalRelease':
      'requests only: terminals are a live PTY the fixture does not start',
  'terminalResize':
      'requests only: terminals are a live PTY the fixture does not start',
  'testNotifications': 'requests only: a test notification needs a webhook receiver the fixture does not serve',
  'testPushDevice':
      'requests only: Web Push needs a VAPID key the fixture does not install',
  'undoReroute': 'requests only: undoing a reroute needs a tripped watch that rewrote config',
  'updateBacklogEntry': 'requests only: the backlog store is per-project state the fixture does not seed',
  'usage': 'requests only: the settings live test is a later task of this plan',
  'verify':
      'requests only: the inspector live test is a later task of this plan',
  'watches':
      'requests only: the automations live test is a later task of this plan',
  'withdrawDrain':
      'requests only: withdrawing needs a drain the daemon recorded',
  'workingDraft':
      'requests only: the factory live test is a later task of this plan',
  'workingDrafts':
      'requests only: the factory live test is a later task of this plan',
};
