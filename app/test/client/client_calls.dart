/// Every [BridgeClient] method, with how the live suite covers it.
///
/// The value is either the live test file that calls the method
/// (`live/hosts_projects_test.dart`) or the reason the live suite cannot call
/// it, beginning `requests only: `. `requests_test.dart` fails on a method in
/// neither this map nor the client's own source, so a new client call is a
/// test failure rather than a convention someone has to remember.
///
/// A method covered here is exercised twice over: `requests_test.dart` sends
/// its request through a recording transport and `web/bridge` replays that
/// record against the real routes, and the live suite calls it against a
/// seeded bridge and asserts what came back.
const Map<String, String> clientCalls = {
  'access':
      'requests only: a session needs an ACP child the fixture does not start',
  'addHost': 'requests only: writes fleet.toml on the daemon host',
  'addReviewComment': 'live/inspector_test.dart',
  'agentInstall': 'requests only: no install is in progress in the fixture',
  'agentRegistry':
      'requests only: the registry is fetched from a network source',
  'agents': 'live/fleet_test.dart',
  'allowExternalAgents': 'requests only: writes the trust store',
  'answerPermission': 'live/fleet_test.dart',
  'answerQuestion': 'live/fleet_test.dart',
  'answerRun':
      'requests only: a run is a coordinator delivery the fixture never makes',
  'approveIntake':
      'requests only: intake needs a pending submission from a forge poll',
  'audit': 'requests only: the audit log is written by a turn the fixture never runs',
  'backlog': 'requests only: the backlog store is per-project state the fixture does not seed',
  'budgets': 'live/settings_test.dart',
  'cancel': 'live/fleet_test.dart',
  'cancelAgentInstall':
      'requests only: no install is in progress in the fixture',
  'ciHistory': 'live/automations_test.dart',
  'ciHistoryEntry': 'live/automations_test.dart',
  'clients': 'live/settings_test.dart',
  'closeTerminal':
      'requests only: terminals are a live PTY the fixture does not start',
  'commitDraft': 'live/inspector_test.dart',
  'confirmPlugin':
      'requests only: a plugin scan needs a staged archive on disk',
  'confirmSkill':
      'requests only: a skill stage needs a written staging directory',
  'convertWorkingDraft': 'live/factory_test.dart',
  'coordinatorAssignments':
      'requests only: coordinator tasks need a source thread and workers',
  'coordinatorAttention':
      'requests only: coordinator tasks need a source thread and workers',
  'coordinatorSourceView':
      'requests only: coordinator tasks need a source thread and workers',
  'coordinatorTask':
      'requests only: coordinator tasks need a source thread and workers',
  'coordinatorTasks': 'live/factory_test.dart',
  'copyRecipe': 'live/automations_test.dart',
  'createBacklogEntry': 'requests only: the backlog store is per-project state the fixture does not seed',
  'createClient': 'live/settings_test.dart',
  'createCoordinatorTask':
      'requests only: coordinator tasks need a source thread and workers',
  'createEnvironment': 'live/settings_test.dart',
  'createFactoryItem': 'live/factory_test.dart',
  'createProject': 'requests only: a clone runs git against a remote the fixture does not serve',
  'createStatusLink': 'live/settings_test.dart',
  'createWatch': 'live/automations_test.dart',
  'createWorkingDraft': 'live/factory_test.dart',
  'credentials': 'live/settings_test.dart',
  'daemon': 'live/hosts_projects_test.dart',
  'deleteBacklogEntry': 'requests only: the backlog store is per-project state the fixture does not seed',
  'deleteClient': 'live/settings_test.dart',
  'deleteCredential': 'live/settings_test.dart',
  'deleteEnvironment': 'live/settings_test.dart',
  'deleteExternalAgentSecret': 'requests only: external agents are user-global configuration the fixture leaves unset',
  'deleteMemory': 'live/library_test.dart',
  'deleteOperatorDraft':
      'requests only: operator state is per person and the fixture has none',
  'deleteRecipe': 'live/automations_test.dart',
  'deleteSchedule': 'live/automations_test.dart',
  'deleteSecret': 'live/settings_test.dart',
  'deleteWorkingDraft': 'live/factory_test.dart',
  'denyIntake':
      'requests only: intake needs a pending submission from a forge poll',
  'diff': 'live/inspector_test.dart',
  'discard': 'requests only: discarding an agent tears down a worktree the fixture still needs',
  'discardPlugin':
      'requests only: a plugin scan needs a staged archive on disk',
  'discardReviewDraft': 'live/automations_test.dart',
  'discardSkill':
      'requests only: a skill stage needs a written staging directory',
  'discoverRepo': 'requests only: repository discovery reads a remote the fixture does not serve',
  'disk': 'live/settings_test.dart',
  'dismissOperatorAsk':
      'requests only: operator state is per person and the fixture has none',
  'editReviewDraft': 'live/automations_test.dart',
  'environment': 'live/settings_test.dart',
  'environmentBuildLog':
      'requests only: an environment build needs a container runtime',
  'environmentBuilds': 'live/settings_test.dart',
  'environments': 'live/settings_test.dart',
  'exit': 'requests only: exiting an agent tears down the worktree the fixture inspects',
  'externalAgents': 'requests only: external agents are user-global configuration the fixture leaves unset',
  'factoryCommand': 'live/factory_test.dart',
  'factoryGrant': 'live/settings_test.dart',
  'factoryHealth': 'live/factory_test.dart',
  'factoryHostSettings': 'live/factory_test.dart',
  'factoryItem': 'live/factory_test.dart',
  'factoryItems': 'live/factory_test.dart',
  'factoryQueue': 'live/factory_test.dart',
  'factorySettingsVersion': 'live/hosts_projects_test.dart',
  'factoryStatuses': 'live/factory_test.dart',
  'factoryWorkerProgress': 'live/factory_test.dart',
  'factoryWorkerTranscript': 'requests only: a worker transcript needs a factory worker the fixture never starts',
  'fetchAgentRegistry':
      'requests only: the registry is fetched from a network source',
  'file': 'live/inspector_test.dart',
  'files': 'live/inspector_test.dart',
  'fixPull': 'requests only: fixing a pull request dispatches a worker the fixture does not run',
  'fleetEvents': 'live/fleet_test.dart',
  'freezePlan':
      'requests only: the planner was retired by docs/external-agents/',
  'gate': 'live/inspector_test.dart',
  'handOffPlan':
      'requests only: the planner was retired by docs/external-agents/',
  'hosts': 'live/hosts_projects_test.dart',
  'inbox': 'live/fleet_test.dart',
  'installExternalAgent': 'requests only: an install downloads and verifies an archive from a network source',
  'issues': 'live/inspector_test.dart',
  'issueWebhookSecret': 'requests only: the secret is generated by the forge configuration the fixture does not have',
  'lastRequest': 'live/inspector_test.dart',
  'memory': 'live/library_test.dart',
  'memorySuggestions': 'live/library_test.dart',
  'mergeAgent': 'requests only: merging needs a git worktree with a committed change and a clean finish',
  'models': 'live/settings_test.dart',
  'networkAgents': 'live/settings_test.dart',
  'networkDecision': 'requests only: a network decision answers a pending request the fixture does not raise',
  'networkHosts': 'live/settings_test.dart',
  'networkPending': 'live/settings_test.dart',
  'networkRequests': 'live/settings_test.dart',
  'newProjectOptions': 'live/hosts_projects_test.dart',
  'node': 'live/inspector_test.dart',
  'notificationOccurrence': 'requests only: occurrences come from a daemon that tracks asks for an open Studio',
  'notificationOccurrences': 'requests only: occurrences come from a daemon that tracks asks for an open Studio',
  'notifications': 'live/settings_test.dart',
  'notificationTest': 'requests only: a test notification needs a webhook receiver the fixture does not serve',
  'openSession': 'live/fleet_test.dart',
  'openTerminal':
      'requests only: terminals are a live PTY the fixture does not start',
  'operatorState':
      'requests only: operator state is per person and the fixture has none',
  'patch': 'requests only: the patch is written for a merged worktree the fixture does not make',
  'pauseAgent': 'live/fleet_test.dart',
  'pending': 'live/fleet_test.dart',
  'planSnapshot':
      'requests only: the planner was retired by docs/external-agents/',
  'plugins': 'live/library_test.dart',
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
  'promoteMemory': 'live/library_test.dart',
  'prompt': 'live/fleet_test.dart',
  'prune': 'requests only: pruning reclaims mirrors and work directories a fixture does not create',
  'publishEnvironment': 'requests only: publishing needs a container runtime',
  'pull': 'live/inspector_test.dart',
  'pulls': 'live/inspector_test.dart',
  'pushConfig':
      'requests only: Web Push needs a VAPID key the fixture does not install',
  'putCredential': 'live/settings_test.dart',
  'putFactoryGrant': 'live/settings_test.dart',
  'putFactoryHostSettings': 'live/factory_test.dart',
  'putProjectDocument': 'live/hosts_projects_test.dart',
  'putProjectSettings': 'live/hosts_projects_test.dart',
  'putSecret': 'live/settings_test.dart',
  'recentPrompts': 'live/library_test.dart',
  'recipes': 'live/automations_test.dart',
  'recordPrompt': 'live/fleet_test.dart',
  'recordsSends': 'live/fleet_test.dart',
  'recordSteer': 'live/fleet_test.dart',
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
  'resumeAgent': 'live/fleet_test.dart',
  'retryCoordinatorAssignment':
      'requests only: coordinator tasks need a source thread and workers',
  'reviewComments': 'live/inspector_test.dart',
  'reviewDraft': 'live/automations_test.dart',
  'reviewDrafts': 'live/automations_test.dart',
  'revokeStatusLink': 'live/settings_test.dart',
  'rollbackExternalAgent':
      'requests only: rollback needs an installed external agent',
  'rotatePushKey':
      'requests only: Web Push needs a VAPID key the fixture does not install',
  'runRecipe': 'requests only: running a recipe starts a turn the fixture does not script',
  'runReviewBot': 'requests only: the review bot needs a forge pull request the fixture does not serve',
  'runs': 'live/factory_test.dart',
  'runSchedule': 'requests only: running a schedule starts a turn the fixture does not script',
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
  'scanPlugin': 'requests only: a plugin scan needs a staged archive on disk',
  'schedules': 'live/automations_test.dart',
  'secrets': 'live/settings_test.dart',
  'secretsStatus': 'live/settings_test.dart',
  'sendDraftToAuthor': 'requests only: sending to the author needs a forge pull request the fixture does not serve',
  'sendReceipt': 'live/fleet_test.dart',
  'sessionEvents': 'live/fleet_test.dart',
  'sessionIndex': 'live/fleet_test.dart',
  'sessionRoster': 'live/fleet_test.dart',
  'setExternalAgents': 'requests only: external agents are user-global configuration the fixture leaves unset',
  'setExternalAgentSecret': 'requests only: external agents are user-global configuration the fixture leaves unset',
  'setMemoryConfidence': 'live/library_test.dart',
  'setMode': 'live/fleet_test.dart',
  'setModelOverrides': 'live/settings_test.dart',
  'setProjectAutoFix': 'requests only: writes a project document the fixture does not seed automations in',
  'setProviderKey':
      'requests only: writes the user keychain, which a test must not touch',
  'setProviders': 'live/settings_test.dart',
  'setRouting': 'live/settings_test.dart',
  'skills': 'live/library_test.dart',
  'spawn': 'live/fleet_test.dart',
  'stack': 'live/fleet_test.dart',
  'startBacklogEntry': 'requests only: the backlog store is per-project state the fixture does not seed',
  'startDrain':
      'requests only: draining needs a staged update pair on the daemon',
  'startEnvironmentBuild': 'requests only: a build needs a container runtime',
  'statusLinks': 'live/settings_test.dart',
  'steer': 'live/fleet_test.dart',
  'stepDiffs': 'live/inspector_test.dart',
  'stopCoordinatorTask':
      'requests only: coordinator tasks need a source thread and workers',
  'stopPullFix':
      'requests only: stopping a fix needs a worker the fixture does not run',
  'stopWatch': 'live/automations_test.dart',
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
  'usage': 'live/settings_test.dart',
  'verify': 'live/inspector_test.dart',
  'watches': 'live/automations_test.dart',
  'withdrawDrain':
      'requests only: withdrawing needs a drain the daemon recorded',
  'workingDraft': 'live/factory_test.dart',
  'workingDrafts': 'live/factory_test.dart',
};
