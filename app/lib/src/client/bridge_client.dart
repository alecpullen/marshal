import 'dart:convert';

import 'contract.g.dart';
import 'event_stream.dart';
import 'transport.dart';

/// The header a preview request names this client's way to the host's
/// preview listener in (contract.PreviewOriginHeader).
const previewOriginHeader = 'X-Marshal-Preview-Origin';

/// The bridge's typed routes: one method per route F2 needs, each returning a
/// generated type and failing with a [BridgeFailure] when the bridge refuses.
///
/// A bridge client carries no policy and holds no state: the host and the
/// screens above it decide what to do with an answer.
class BridgeClient {
  BridgeClient(this._transport, {this.previewOrigin});

  final Transport _transport;

  /// The origin this client reaches the host's preview listener through, sent
  /// with every preview request; null sends none.
  ///
  /// A link the bridge answers with has to open on this machine, so the name
  /// of the way there travels beside the request rather than being assumed.
  final String? previewOrigin;

  /// GET /api/daemon: what the local daemon reports about itself.
  Future<DaemonInfo> daemon() => _objectOf('/api/daemon', DaemonInfo.fromJson);

  /// GET /api/hosts: the hosts this daemon keeps a tunnel to, as its tunnel
  /// helper last reported them (one-daemon D10).
  ///
  /// It is what a browser discovers beside the daemon that served its page: a
  /// page cannot read `fleet.toml`, so the daemon names the hosts instead.
  Future<HostList> hosts() => _objectOf('/api/hosts', HostList.fromJson);

  /// POST /api/hosts: adds a host on this daemon's machine, and answers the
  /// list it left (one-daemon D15, plan 7).
  ///
  /// The daemon runs `marshal fleet add` itself, on the machine that keeps the
  /// tunnels: a host is never written into a `fleet.toml` this app cannot see.
  Future<HostList> addHost(HostAdd host) =>
      _objectOf('/api/hosts', HostList.fromJson, method: 'POST', body: host);

  /// DELETE /api/hosts/{name}: removes it, and answers the list it left.
  Future<HostList> removeHost(String name) => _objectOf(
    '/api/hosts/${Uri.encodeComponent(name)}',
    HostList.fromJson,
    method: 'DELETE',
  );

  /// GET /api/agents: every agent the bridge supervises.
  Future<List<AgentStatus>> agents() =>
      _listOf('/api/agents', AgentStatus.fromJson);

  /// GET /api/projects: every project the daemon knows.
  Future<List<ProjectStatus>> projects() =>
      _listOf('/api/projects', ProjectStatus.fromJson);

  /// GET /api/projects/new: where this host puts a new project, and the
  /// creations it remembers (docs/studio-flutter/new-project.md).
  Future<NewProjectOptions> newProjectOptions() =>
      _objectOf('/api/projects/new', NewProjectOptions.fromJson);

  /// POST /api/projects/new: makes a project — blank, cloned, or a folder
  /// already on the host. A clone answers while git still runs, and
  /// [projectCreation] reads how it ends.
  Future<ProjectCreation> createProject(NewProjectRequest request) => _objectOf(
    '/api/projects/new',
    ProjectCreation.fromJson,
    method: 'POST',
    body: request,
  );

  /// GET /api/projects/new/{id}: one creation, as its clone goes.
  Future<ProjectCreation> projectCreation(String id) => _objectOf(
    '/api/projects/new/${Uri.encodeComponent(id)}',
    ProjectCreation.fromJson,
  );

  /// GET /api/inbox: the needs-you queue and the groups behind it.
  Future<Inbox> inbox() => _objectOf('/api/inbox', Inbox.fromJson);

  /// GET /api/pending: the submissions waiting on an operator's decision.
  ///
  /// The fleet plan's sketch of this method named [PendingRequest], which is a
  /// parked agent's approval or question; GET /api/pending answers
  /// [PendingSubmission] (web/bridge/intake.go), which is what `approve` and
  /// `deny` below act on.
  Future<List<PendingSubmission>> pending() =>
      _listOf('/api/pending', PendingSubmission.fromJson);

  /// POST /api/permissions/{toolCallId}: answer one parked approval.
  Future<void> answerPermission(String toolCallId, Decision decision) =>
      _post('/api/permissions/${Uri.encodeComponent(toolCallId)}', decision);

  /// POST /api/questions/{questionId}: answer one parked question.
  Future<void> answerQuestion(String questionId, Answers answers) =>
      _post('/api/questions/${Uri.encodeComponent(questionId)}', answers);

  /// POST /api/pending/{id}/approve: start the submission's agent.
  Future<ApproveResult> approveIntake(String id) async {
    final response = await _send(
      Request(
        method: 'POST',
        path: '/api/pending/${Uri.encodeComponent(id)}/approve',
      ),
    );
    return ApproveResult.fromJson(_object(response));
  }

  /// POST /api/pending/{id}/deny: refuse the submission.
  Future<void> denyIntake(String id) =>
      _post('/api/pending/${Uri.encodeComponent(id)}/deny', null);

  /// GET /api/budgets: today's spend against the caps.
  Future<BudgetReport> budgets() =>
      _objectOf('/api/budgets', BudgetReport.fromJson);

  /// GET /api/usage?range=&by=: what the fleet spent over a window, grouped by
  /// day, project, role or model.
  Future<UsageReport> usage({String range = '7d', String by = 'project'}) =>
      _objectOf(
        '/api/usage',
        UsageReport.fromJson,
        query: {'range': range, 'by': by},
      );

  /// GET /api/audit?limit=: the audit log, oldest first.
  Future<List<AuditEvent>> audit({int limit = 50}) =>
      _listOf('/api/audit', AuditEvent.fromJson, query: {'limit': '$limit'});

  /// GET /api/disk: the bytes each part of the state directory takes.
  Future<DiskStatus> disk() => _objectOf('/api/disk', DiskStatus.fromJson);

  /// POST /api/prune: reclaims unreferenced mirrors and orphaned work
  /// directories, and answers what it freed.
  Future<PruneResult> prune() =>
      _objectOf('/api/prune', PruneResult.fromJson, method: 'POST');

  /// GET /api/notifications: where Marshal reaches the user.
  Future<NotifyConfig> notifications() =>
      _objectOf('/api/notifications', NotifyConfig.fromJson);

  /// PUT /api/notifications: writes the webhooks and answers what the bridge
  /// kept.
  Future<NotifyConfig> saveNotifications(NotifyConfig config) => _objectOf(
    '/api/notifications',
    NotifyConfig.fromJson,
    method: 'PUT',
    body: config,
  );

  /// POST /api/notifications/test: queues a test for every webhook and answers
  /// how many it was queued for.
  Future<NotifyTestResult> testNotifications() => _objectOf(
    '/api/notifications/test',
    NotifyTestResult.fromJson,
    method: 'POST',
  );

  /// GET /api/status-links: every link, revoked ones included. The token is
  /// never listed.
  Future<List<StatusLink>> statusLinks() =>
      _listOf('/api/status-links', StatusLink.fromJson);

  /// POST /api/status-links: makes one, and answers the only copy of its URL.
  Future<StatusLinkCreated> createStatusLink(
    String agentId, {
    int ttlHours = 0,
  }) => _objectOf(
    '/api/status-links',
    StatusLinkCreated.fromJson,
    method: 'POST',
    body: StatusLinkCreate(agentID: agentId, ttlHours: ttlHours),
  );

  /// DELETE /api/status-links/{id}: revokes one, so its URL stops working.
  Future<void> revokeStatusLink(String id) => _send(
    Request(
      method: 'DELETE',
      path: '/api/status-links/${Uri.encodeComponent(id)}',
    ),
  );

  /// GET /api/prompts/recent: the prompts worth offering again.
  Future<RecentPrompts> recentPrompts() =>
      _objectOf('/api/prompts/recent', RecentPrompts.fromJson);

  /// GET /api/recipes: every recipe the bridge stores, its built-ins
  /// included, for the new-work dialog's Recipes list.
  Future<List<Recipe>> recipes() => _listOf('/api/recipes', Recipe.fromJson);

  /// GET /api/repos/{id}/issues: one registered repo's open issues, from the
  /// forge its registration names. [repoId] is the id `GET /api/repos`
  /// reports — not a project root: a project is a local checkout and an issue
  /// belongs to the remote repo.
  Future<List<RepoIssue>> issues(String repoId) => _listOf(
    '/api/repos/${Uri.encodeComponent(repoId)}/issues',
    RepoIssue.fromJson,
  );

  /// GET /api/events?stream=fleet: the fleet stream, which the caller starts.
  ///
  /// The stream is a query-selected view of one route: without `stream=fleet`
  /// the bridge reads the request as a session's stream and refuses it for
  /// naming no `sessionId` (web/bridge/http.go, serveEvents).
  EventStream fleetEvents() =>
      EventStream(_transport, '/api/events', query: const {'stream': 'fleet'});

  // Pull requests (F5).

  /// GET /api/pulls: every open pull request the bridge recorded, with its
  /// checks, review summary and derived state. The route answers
  /// `{"pulls": [...]}`.
  Future<List<PullRecord>> pulls() async {
    final body = await _objectOf<Map<String, dynamic>>(
      '/api/pulls',
      (json) => json,
    );
    final values = body['pulls'];
    return List.unmodifiable([
      for (final value in (values as List<dynamic>? ?? const []))
        PullRecord.fromJson(value as Map<String, dynamic>),
    ]);
  }

  /// GET /api/pulls/{id}: one record, with each failing check's log tail and
  /// the origin's narrated report when it has one.
  Future<PullRecord> pull(String id) =>
      _objectOf('/api/pulls/${Uri.encodeComponent(id)}', PullRecord.fromJson);

  /// POST /api/pulls/{id}/fix: dispatches a worker and answers at once with
  /// the record it was recorded against. The work is asynchronous.
  Future<PullRecord> fixPull(String id, PullFixRequest request) => _objectOf(
    '/api/pulls/${Uri.encodeComponent(id)}/fix',
    PullRecord.fromJson,
    method: 'POST',
    body: request,
  );

  /// POST /api/pulls/{id}/fix/stop: stops the worker and clears the fix.
  Future<void> stopPullFix(String id) =>
      _post('/api/pulls/${Uri.encodeComponent(id)}/fix/stop', null);

  /// POST /api/agents/{id}/merge: lands the agent's work on its base branch.
  /// A refusal answers 409 (web/bridge/http.go's agentMerge).
  Future<void> mergeAgent(String agentId, {String? commitMessage}) => _post(
    '/api/agents/${Uri.encodeComponent(agentId)}/merge',
    MergeRequest(commitMessage: commitMessage ?? ''),
  );

  /// POST /api/factory/items: create a work item from a handoff review. The
  /// route answers `{"item": {...}}`, and 201 the first time.
  Future<FactoryItem> createFactoryItem(FactoryCreate draft) async {
    final body = await _objectOf<Map<String, dynamic>>(
      '/api/factory/items',
      (json) => json,
      method: 'POST',
      body: draft,
    );
    return FactoryItem.fromJson(body['item'] as Map<String, dynamic>);
  }

  /// Sets one project's automatic pull-request fixing: it reads the project's
  /// whole settings document, changes `automations.autoFix` and writes it
  /// back, naming the ETag it read.
  ///
  /// The settings route replaces the document whole
  /// (web/bridge/projects.go), so sending only the key would drop every other
  /// setting the project holds. It is also a conditional write: the route
  /// compares `If-Match` with the ETag of what it stores and answers 412,
  /// changing nothing, when another save got there first. That answer means
  /// this change was decided against a document that no longer exists, so the
  /// settings are read again — the value that won, with its own ETag — and the
  /// change is made to that and written once more. The other save survives,
  /// and this one is not lost.
  Future<void> setProjectAutoFix(String root, bool on) async {
    var read = await _readSettings(root);
    for (var attempt = 0; ; attempt++) {
      final tag = _etagOf(read);
      try {
        await _send(
          Request(
            method: 'PUT',
            path: '/api/projects/settings',
            query: {'root': root},
            body: _withAutoFix(_object(read), on),
            headers: {'If-Match': ?tag},
          ),
        );
        return;
      } on BridgeFailure catch (failure) {
        // A conflict is retried once, against what the bridge holds now; a
        // second one means the project is being written faster than the
        // setting can be read, and the failure is the caller's to show.
        if (failure.status != 412 || attempt > 0) rethrow;
        read = await _readSettings(root);
      }
    }
  }

  /// GET /api/projects/settings?root=…: the whole document, and the ETag that
  /// names the version a write is decided against.
  Future<Response> _readSettings(String root) =>
      _send(Request(path: '/api/projects/settings', query: {'root': root}));

  /// The settings document with this project's automatic fixing set, every
  /// other key as it was read.
  static Map<String, dynamic> _withAutoFix(
    Map<String, dynamic> document,
    bool on,
  ) {
    final automations = document['automations'];
    return <String, dynamic>{
      ...document,
      'automations': <String, dynamic>{
        if (automations is Map<String, dynamic>) ...automations,
        'autoFix': on,
      },
    };
  }

  /// The ETag an answer carries, whatever case the transport reported it in.
  static String? _etagOf(Response response) {
    for (final MapEntry(:key, :value) in response.headers.entries) {
      if (key.toLowerCase() != 'etag') continue;
      final tag = value.trim();
      return tag.isEmpty ? null : tag;
    }
    return null;
  }

  // Automations: schedules and recipes (F7).

  /// GET /api/schedules: every cron entry the bridge holds.
  Future<List<Schedule>> schedules() =>
      _listOf('/api/schedules', Schedule.fromJson);

  /// POST /api/schedules without an id, PUT /api/schedules/{id} with one:
  /// without an id it creates, with one it replaces.
  Future<Schedule> saveSchedule(Schedule schedule) async {
    final id = schedule.id;
    final response = await _send(
      Request(
        method: id.isEmpty ? 'POST' : 'PUT',
        path: id.isEmpty
            ? '/api/schedules'
            : '/api/schedules/${Uri.encodeComponent(id)}',
        body: schedule,
      ),
    );
    return Schedule.fromJson(_object(response));
  }

  /// DELETE /api/schedules/{id}.
  Future<void> deleteSchedule(String id) => _send(
    Request(
      method: 'DELETE',
      path: '/api/schedules/${Uri.encodeComponent(id)}',
    ),
  );

  /// POST /api/schedules/{id}/run: starts the schedule now.
  Future<void> runSchedule(String id) =>
      _post('/api/schedules/${Uri.encodeComponent(id)}/run', null);

  /// PUT /api/recipes/{name}: stores the recipe under its own name. The
  /// bridge refuses a built-in.
  Future<Recipe> saveRecipe(Recipe recipe) async {
    final response = await _send(
      Request(
        method: 'PUT',
        path: '/api/recipes/${Uri.encodeComponent(recipe.name)}',
        body: recipe,
      ),
    );
    return Recipe.fromJson(_object(response));
  }

  /// DELETE /api/recipes/{name}. The bridge refuses a built-in.
  Future<void> deleteRecipe(String name) => _send(
    Request(
      method: 'DELETE',
      path: '/api/recipes/${Uri.encodeComponent(name)}',
    ),
  );

  /// POST /api/recipes/{name}/copy: stores a copy under [as] and answers it.
  Future<Recipe> copyRecipe(String name, String as) async {
    final response = await _send(
      Request(
        method: 'POST',
        path: '/api/recipes/${Uri.encodeComponent(name)}/copy',
        body: RecipeCopy(name: as),
      ),
    );
    return Recipe.fromJson(_object(response));
  }

  /// POST /api/recipes/{name}/run: starts the recipe where [run] says.
  Future<void> runRecipe(String name, RecipeRun run) =>
      _post('/api/recipes/${Uri.encodeComponent(name)}/run', run);

  /// GET /api/watches: every watch the bridge's sources report.
  Future<List<WatchInfo>> watches() =>
      _listOf('/api/watches', WatchInfo.fromJson);

  /// POST /api/watches: starts a watch on an agent's session, or on the
  /// bridge's own control session when the request names no agent. A reroute
  /// is allowed only on a Studio watch: it rewrites user-global config, which
  /// no single agent's watch should be able to do.
  Future<WatchStarted> createWatch(WatchCreate request) => _objectOf(
    '/api/watches',
    WatchStarted.fromJson,
    method: 'POST',
    body: request,
  );

  /// DELETE /api/watches/{owner}/{id}: stops one. [owner] is the watch's agent
  /// id, or `studio` for the bridge's own control session.
  Future<void> stopWatch(String owner, String id) => _send(
    Request(
      method: 'DELETE',
      path:
          '/api/watches/${Uri.encodeComponent(owner)}/'
          '${Uri.encodeComponent(id)}',
    ),
  );

  /// POST /api/reroutes/{id}/undo: puts back the binding a tripped watch
  /// changed. [id] is the reroute record's id.
  Future<void> undoReroute(String id) =>
      _post('/api/reroutes/${Uri.encodeComponent(id)}/undo', null);

  // Bots: the review bot and the CI fixer (F7).

  /// GET /api/projects/settings?root=…: the project's settings document as the
  /// bridge sent it, with the ETag a write of it names.
  Future<ProjectDocument> projectDocument(String root) async {
    final response = await _readSettings(root);
    return ProjectDocument(_object(response), etag: _etagOf(response));
  }

  /// PUT /api/projects/settings?root=…: the whole document, written over the
  /// version [document] was read as. A version that moved since is refused
  /// with 412, changing nothing. The answer is the document as stored.
  Future<ProjectDocument> putProjectDocument(
    String root,
    ProjectDocument document,
  ) async {
    final response = await _send(
      Request(
        method: 'PUT',
        path: '/api/projects/settings',
        query: {'root': root},
        body: document.json,
        headers: {'If-Match': ?document.etag},
      ),
    );
    return ProjectDocument(_object(response), etag: _etagOf(response));
  }

  /// GET /api/automations/review/drafts: the held reviews, newest first.
  Future<List<ReviewDraft>> reviewDrafts({String? project, String? status}) =>
      _listIn(
        '/api/automations/review/drafts',
        'drafts',
        ReviewDraft.fromJson,
        query: {'project': ?project, 'status': ?status},
      );

  /// GET /api/automations/review/drafts/{id}.
  Future<ReviewDraft> reviewDraft(String id) => _objectOf(
    '/api/automations/review/drafts/${Uri.encodeComponent(id)}',
    ReviewDraft.fromJson,
  );

  /// PUT /api/automations/review/drafts/{id}: the edit a person made.
  Future<ReviewDraft> editReviewDraft(
    String id, {
    required List<Finding> findings,
    required String summary,
  }) async {
    final response = await _send(
      Request(
        method: 'PUT',
        path: '/api/automations/review/drafts/${Uri.encodeComponent(id)}',
        body: {'findings': findings, 'summary': summary},
      ),
    );
    return ReviewDraft.fromJson(_object(response));
  }

  /// POST /api/automations/review/drafts/{id}/post: posts the review.
  Future<ReviewDraft> postReviewDraft(String id) async {
    final response = await _send(
      Request(
        method: 'POST',
        path: '/api/automations/review/drafts/${Uri.encodeComponent(id)}/post',
      ),
    );
    return ReviewDraft.fromJson(_object(response));
  }

  /// POST /api/automations/review/drafts/{id}/discard.
  Future<void> discardReviewDraft(String id) => _post(
    '/api/automations/review/drafts/${Uri.encodeComponent(id)}/discard',
    null,
  );

  /// POST /api/automations/review/drafts/{id}/send-to-author: hands the
  /// findings to the agent that owns the pull request.
  Future<void> sendDraftToAuthor(
    String id, {
    List<String> findingIds = const [],
  }) => _post(
    '/api/automations/review/drafts/${Uri.encodeComponent(id)}'
    '/send-to-author',
    {'findingIds': findingIds},
  );

  /// POST /api/automations/review/run: reviews a pull request now.
  Future<void> runReviewBot({required String repoID, required int number}) =>
      _post('/api/automations/review/run', {
        'repoId': repoID,
        'number': number,
      });

  /// GET /api/automations/ci/history: the fixer's runs, newest first.
  Future<List<CIHistory>> ciHistory({String? project}) => _listIn(
    '/api/automations/ci/history',
    'history',
    CIHistory.fromJson,
    query: {'project': ?project},
  );

  /// GET /api/automations/ci/history/{id}.
  Future<CIHistory> ciHistoryEntry(String id) => _objectOf(
    '/api/automations/ci/history/${Uri.encodeComponent(id)}',
    CIHistory.fromJson,
  );

  /// POST /api/repos/{id}/webhook-secret: issues the secret the forge signs
  /// its deliveries with, and answers it the one time it is shown. Without a
  /// secret the bridge polls for changes instead.
  Future<String> issueWebhookSecret(String repoID) async {
    final answer = await _objectOf(
      '/api/repos/${Uri.encodeComponent(repoID)}/webhook-secret',
      WebhookSecret.fromJson,
      method: 'POST',
    );
    return answer.secret;
  }

  // Library: skills, plugins and memory (F7).

  /// GET /api/library/skills: the installed skills of [scope].
  Future<List<SkillEntry>> skills({
    required String scope,
    String? project,
  }) async {
    final body = await _objectOf(
      '/api/library/skills',
      SkillList.fromJson,
      query: {'scope': scope, 'project': ?project},
    );
    return body.skills;
  }

  /// POST /api/library/skills/preview: stages a skill so a person can see
  /// what it is before it is installed.
  Future<SkillPreview> previewSkill(SkillStage stage) async {
    final response = await _send(
      Request(method: 'POST', path: '/api/library/skills/preview', body: stage),
    );
    return SkillPreview.fromJson(_object(response));
  }

  /// POST /api/library/skills/confirm: installs the staged skill.
  Future<void> confirmSkill(SkillConfirm body) =>
      _post('/api/library/skills/confirm', body);

  /// POST /api/library/skills/discard: drops a staged skill.
  Future<void> discardSkill(String stagingToken) => _post(
    '/api/library/skills/discard',
    SkillDiscard(stagingToken: stagingToken),
  );

  /// DELETE /api/library/skills/{name}?scope=…: removes an installed skill.
  Future<void> removeSkill(
    String name, {
    required String scope,
    String? project,
  }) => _send(
    Request(
      method: 'DELETE',
      path: '/api/library/skills/${Uri.encodeComponent(name)}',
      query: {'scope': scope, 'project': ?project},
    ),
  );

  /// GET /api/library/plugins: the installed plugins of [scope].
  Future<List<PluginEntry>> plugins({
    required String scope,
    String? project,
  }) async {
    final body = await _objectOf(
      '/api/library/plugins',
      PluginList.fromJson,
      query: {'scope': scope, 'project': ?project},
    );
    return body.plugins;
  }

  /// POST /api/library/plugins/scan: scans a plugin before it is installed.
  Future<PluginScan> scanPlugin(PluginStage stage) async {
    final response = await _send(
      Request(method: 'POST', path: '/api/library/plugins/scan', body: stage),
    );
    return PluginScan.fromJson(_object(response));
  }

  /// POST /api/library/plugins/confirm: installs the scanned plugin.
  Future<void> confirmPlugin(PluginConfirm body) =>
      _post('/api/library/plugins/confirm', body);

  /// POST /api/library/plugins/discard: drops a scanned plugin.
  Future<void> discardPlugin(String scanToken) => _post(
    '/api/library/plugins/discard',
    PluginDiscard(scanToken: scanToken),
  );

  /// DELETE /api/library/plugins/{name}?scope=…: removes an installed plugin.
  Future<void> removePlugin(
    String name, {
    required String scope,
    String? project,
  }) => _send(
    Request(
      method: 'DELETE',
      path: '/api/library/plugins/${Uri.encodeComponent(name)}',
      query: {'scope': scope, 'project': ?project},
    ),
  );

  /// GET /api/library/memory?project=…: the project's memory.
  Future<List<MemoryEntry>> memory({
    required String project,
    String? scope,
  }) async {
    final body = await _objectOf(
      '/api/library/memory',
      MemoryList.fromJson,
      query: {'project': project, 'scope': ?scope},
    );
    return body.entries;
  }

  /// DELETE /api/library/memory/{id}?project=….
  Future<void> deleteMemory(int id, {required String project}) => _send(
    Request(
      method: 'DELETE',
      path: '/api/library/memory/$id',
      query: {'project': project},
    ),
  );

  /// GET /api/library/memory/suggestions?project=…: the memories another
  /// project holds too, and the scope each could be promoted to.
  Future<List<MemorySuggestion>> memorySuggestions({
    required String project,
  }) async {
    final body = await _objectOf(
      '/api/library/memory/suggestions',
      MemorySuggestions.fromJson,
      query: {'project': project},
    );
    return body.suggestions;
  }

  /// POST /api/library/memory/{id}/promote?project=…: widens a memory's
  /// scope. It is the person's decision, never automatic.
  Future<void> promoteMemory(
    int id,
    MemoryPromote promote, {
    required String project,
  }) => _post(
    '/api/library/memory/$id/promote',
    promote,
    query: {'project': project},
  );

  /// POST /api/library/memory/{id}/confidence?project=….
  Future<void> setMemoryConfidence(
    int id,
    MemoryConfidence confidence, {
    required String project,
  }) => _post(
    '/api/library/memory/$id/confidence',
    confidence,
    query: {'project': project},
  );

  // MCP clients and their factory grants (F7).

  /// GET /api/clients: every registered MCP client.
  Future<List<MCPClient>> clients() =>
      _listOf('/api/clients', MCPClient.fromJson);

  /// POST /api/clients: registers one. Its token is in the answer, once.
  Future<CreateClientResult> createClient(CreateClientRequest request) async {
    final response = await _send(
      Request(method: 'POST', path: '/api/clients', body: request),
    );
    return CreateClientResult.fromJson(_object(response));
  }

  /// DELETE /api/clients/{id}.
  Future<void> deleteClient(String id) => _send(
    Request(method: 'DELETE', path: '/api/clients/${Uri.encodeComponent(id)}'),
  );

  /// GET /api/clients/{clientId}/factory-grants/{projectId}: one pair's
  /// stored grant and the version a write must name.
  Future<FactoryGrantState> factoryGrant(String clientID, String projectID) =>
      _objectOf(
        '/api/clients/${Uri.encodeComponent(clientID)}/factory-grants/'
        '${Uri.encodeComponent(projectID)}',
        FactoryGrantState.fromJson,
      );

  /// PUT the whole grant plus the version it was edited from. A 409 carries
  /// the state that won, so the caller keeps the edit and offers a reload.
  Future<FactoryGrantState> putFactoryGrant(
    String clientID,
    String projectID,
    PutGrantRequest request,
  ) async {
    final response = await _send(
      Request(
        method: 'PUT',
        path:
            '/api/clients/${Uri.encodeComponent(clientID)}/factory-grants/'
            '${Uri.encodeComponent(projectID)}',
        body: request,
      ),
    );
    return FactoryGrantState.fromJson(_object(response));
  }

  /// GET /api/repos: every registered repository, with the forge and the
  /// credential it is reached with.
  Future<List<Repo>> repos() => _listOf('/api/repos', Repo.fromJson);

  /// POST /api/repos: registers one, or replaces the one with its id.
  Future<Repo> registerRepo(Repo repo) =>
      _objectOf('/api/repos', Repo.fromJson, method: 'POST', body: repo);

  /// DELETE /api/repos/{id}.
  Future<void> removeRepo(String id) => _send(
    Request(method: 'DELETE', path: '/api/repos/${Uri.encodeComponent(id)}'),
  );

  /// GET /api/credentials: every forge credential. It carries no value, only
  /// whether the secret it names exists.
  Future<List<Credential>> credentials() =>
      _listOf('/api/credentials', Credential.fromJson);

  /// POST /api/credentials: stores one and answers what the bridge kept.
  Future<Credential> putCredential(CredentialInput input) => _objectOf(
    '/api/credentials',
    Credential.fromJson,
    method: 'POST',
    body: input,
  );

  /// DELETE /api/credentials/{id}: refused while a repo still names it.
  Future<void> deleteCredential(String id) => _send(
    Request(
      method: 'DELETE',
      path: '/api/credentials/${Uri.encodeComponent(id)}',
    ),
  );

  /// GET /api/models: the user-global config's providers, presets, roles and
  /// caps. Providers and presets are user-global only.
  Future<ModelsConfig> models() =>
      _objectOf('/api/models', ModelsConfig.fromJson);

  /// PUT /api/models/providers: sends the named providers; a null one is
  /// removed.
  Future<void> setProviders(ProvidersUpdate update) =>
      _put('/api/models/providers', update);

  /// PUT /api/models/providers/{name}/key: stores a provider's key. Nothing
  /// on any route answers it back.
  Future<void> setProviderKey(String name, String key) => _put(
    '/api/models/providers/${Uri.encodeComponent(name)}/key',
    ProviderKey(key: key),
  );

  /// PUT /api/models/presets: sends the named presets; a null one is removed.
  Future<void> setPresets(PresetsUpdate update) =>
      _put('/api/models/presets', update);

  /// PUT /api/models/routing: the profiles, the default profile and the active
  /// preset, in the user's global config.
  Future<void> setRouting(RoutingUpdate update) =>
      _put('/api/models/routing', update);

  /// POST /api/models/probe: lists the models a provider answers with. A probe
  /// that fails is its answer, not a refusal.
  Future<ProbeResult> probeProvider(String name) => _objectOf(
    '/api/models/probe',
    ProbeResult.fromJson,
    method: 'POST',
    body: ProbeRequest(name: name),
  );

  /// PUT /api/budgets: writes the caps to the user's global config and
  /// answers the report the engine stored, which may clamp what was sent.
  Future<BudgetReport> saveBudgets(Budgets budgets) => _objectOf(
    '/api/budgets',
    BudgetReport.fromJson,
    method: 'PUT',
    body: BudgetsUpdate(budgets: budgets),
  );

  // External agents (docs/external-agents/design.md, EA-2): the entries a
  // project's starts may run on, the ones this machine was detected to have,
  // one test of an agent, and the two writes that decide what a project may
  // run. The routes hang off /api/, so a model-facing tool can never reach
  // one.

  /// GET /api/external-agents[?root=]: every entry Marshal holds, the agents
  /// this machine has, and the projects permitted to run on one. [root] adds
  /// whether that project is one of them.
  Future<ExternalAgents> externalAgents({String? root}) => _objectOf(
    '/api/external-agents',
    ExternalAgents.fromJson,
    query: {'root': ?root},
  );

  /// PUT /api/external-agents: the whole set, one entry per name, a null
  /// removing it. The set as stored is read back through [externalAgents].
  Future<void> setExternalAgents(ExternalAgentsUpdate update) =>
      _put('/api/external-agents', update);

  /// POST /api/external-agents/probe: tests one agent, named as an entry
  /// Marshal holds or given as a candidate that is not stored yet. A test that
  /// fails is an answer carrying its error, not a refusal.
  Future<AgentProbe> probeExternalAgent(AgentProbeRequest request) => _objectOf(
    '/api/external-agents/probe',
    AgentProbe.fromJson,
    method: 'POST',
    body: request,
  );

  /// PUT /api/external-agents/projects: whether one project's own starts may
  /// run on an external agent.
  Future<void> allowExternalAgents(ExternalAgentsAllow allow) =>
      _put('/api/external-agents/projects', allow);

  /// PUT /api/external-agents/{name}/secrets/{variable}: stores one variable's
  /// value for an agent. It goes one way: no route answers a value back.
  Future<void> setExternalAgentSecret(
    String name,
    String variable,
    String value,
  ) => _put(
    '/api/external-agents/${Uri.encodeComponent(name)}/secrets/'
    '${Uri.encodeComponent(variable)}',
    ExternalAgentSecret(value: value),
  );

  /// DELETE /api/external-agents/{name}/secrets/{variable}: forgets one.
  Future<void> deleteExternalAgentSecret(String name, String variable) => _send(
    Request(
      method: 'DELETE',
      path:
          '/api/external-agents/${Uri.encodeComponent(name)}/secrets/'
          '${Uri.encodeComponent(variable)}',
    ),
  );

  // The ACP registry (docs/external-agents/design.md, D1, D2, D7 and D8): what
  // can be installed on this machine, one install as it runs, and the way back
  // to the version it replaced. Nothing is fetched until a person asks: the
  // list is the cache, and only [fetchAgentRegistry] goes and gets one.

  /// GET /api/external-agents/registry: the registry as this machine has it,
  /// with each entry's state here. It fetches nothing.
  Future<AgentRegistry> agentRegistry() =>
      _objectOf('/api/external-agents/registry', AgentRegistry.fromJson);

  /// POST /api/external-agents/registry/fetch: fetches the registry afresh and
  /// answers it. Browsing is what asks for this, and opening a screen is not
  /// browsing.
  Future<AgentRegistry> fetchAgentRegistry() => _objectOf(
    '/api/external-agents/registry/fetch',
    AgentRegistry.fromJson,
    method: 'POST',
  );

  /// POST /api/external-agents/registry/install: starts the one install a
  /// person confirmed and answers its first progress. A lost answer is
  /// followed by reading the progress, never by sending this again.
  Future<AgentInstall> installExternalAgent(AgentInstallRequest request) =>
      _objectOf(
        '/api/external-agents/registry/install',
        AgentInstall.fromJson,
        method: 'POST',
        body: request,
      );

  /// GET /api/external-agents/registry/install: the running install, or the
  /// last one this daemon ran, or null when it has run none.
  Future<AgentInstall?> agentInstall() async {
    final answer = _decode(
      await _send(const Request(path: '/api/external-agents/registry/install')),
    );
    return answer == null
        ? null
        : AgentInstall.fromJson(answer as Map<String, dynamic>);
  }

  /// DELETE /api/external-agents/registry/install: ends the install that is
  /// running.
  Future<void> cancelAgentInstall() => _send(
    const Request(
      method: 'DELETE',
      path: '/api/external-agents/registry/install',
    ),
  );

  /// POST /api/external-agents/registry/rollback: points one agent back at the
  /// version the install replaced.
  Future<void> rollbackExternalAgent(String agent) => _post(
    '/api/external-agents/registry/rollback',
    AgentRollback(agent: agent),
  );

  /// GET /api/secrets/status: which backend holds the secrets and whether it
  /// answers.
  Future<SecretsStatus> secretsStatus() =>
      _objectOf('/api/secrets/status', SecretsStatus.fromJson);

  /// GET /api/secrets: references only, each as `vault:<path>`. A value has no
  /// route out.
  Future<List<String>> secrets({String? prefix}) async {
    final response = await _send(
      Request(path: '/api/secrets', query: {'prefix': ?prefix}),
    );
    final list = SecretList.fromJson(_object(response));
    return list.refs;
  }

  /// PUT /api/secrets/{ref}: writes a value. It goes one way.
  Future<void> putSecret(String ref, String value) => _send(
    Request(
      method: 'PUT',
      path: _secretPath(ref),
      body: SecretWrite(value: value),
    ),
  );

  /// DELETE /api/secrets/{ref}.
  Future<void> deleteSecret(String ref) =>
      _send(Request(method: 'DELETE', path: _secretPath(ref)));

  /// The `vault:` prefix stripped and every slash kept, so a nested path is
  /// addressed as the bridge's own route does.
  ///
  /// A reference with an empty, `.` or `..` segment is refused here, as the
  /// bridge refuses it (`validateSecretPath`): sent, its path would be one the
  /// daemon's router rewrites, not the secret it names.
  String _secretPath(String ref) {
    final bare = ref.startsWith('vault:') ? ref.substring(6) : ref;
    final segments = bare.split('/');
    if (segments.any((s) => s.isEmpty || s == '.' || s == '..')) {
      throw ArgumentError.value(
        ref,
        'ref',
        'a secret reference has no empty, . or .. segment',
      );
    }
    return '/api/secrets/${segments.map(Uri.encodeComponent).join('/')}';
  }

  /// GET /api/network?view=hosts: the egress hosts with the rule that covers
  /// each, for one workspace, one agent, or all of them.
  Future<NetHosts> networkHosts({String? workspace, String? agent}) =>
      _objectOf(
        '/api/network',
        NetHosts.fromJson,
        query: {
          'view': 'hosts',
          if (workspace != null && workspace.isNotEmpty) 'workspace': workspace,
          if (agent != null && agent.isNotEmpty) 'agent': agent,
        },
      );

  /// GET /api/network?view=requests: the connection records themselves.
  Future<List<NetRecord>> networkRequests({String? workspace, String? agent}) =>
      _listOf(
        '/api/network',
        NetRecord.fromJson,
        query: {
          'view': 'requests',
          if (workspace != null && workspace.isNotEmpty) 'workspace': workspace,
          if (agent != null && agent.isNotEmpty) 'agent': agent,
        },
      );

  /// GET /api/network?view=agents: one row per agent that reached anything.
  Future<List<NetAgentRow>> networkAgents({String? workspace}) => _listOf(
    '/api/network',
    NetAgentRow.fromJson,
    query: {
      'view': 'agents',
      if (workspace != null && workspace.isNotEmpty) 'workspace': workspace,
    },
  );

  /// GET /api/network/pending: the blocked requests still awaiting a decision,
  /// oldest first.
  Future<List<NetPending>> networkPending({String? agent}) async {
    final response = await _send(
      Request(
        path: '/api/network/pending',
        query: {if (agent != null && agent.isNotEmpty) 'agent': agent},
      ),
    );
    return NetPendingList.fromJson(_object(response)).pending;
  }

  /// POST /api/network/decisions: answers one blocked request.
  Future<NetDecisionResult> networkDecision(NetDecision decision) => _objectOf(
    '/api/network/decisions',
    NetDecisionResult.fromJson,
    method: 'POST',
    body: decision,
  );

  /// GET /api/workspaces: the gallery of environment templates, with their
  /// versions and how many agents run on each.
  Future<List<EnvListItem>> environments() =>
      _listOf('/api/workspaces', EnvListItem.fromJson);

  /// GET /api/workspaces/{name}: one template's source, its parse and its
  /// record. Without [version] the draft is read when there is one.
  Future<EnvLoaded> environment(String name, {int? version}) => _objectOf(
    '/api/workspaces/${Uri.encodeComponent(name)}',
    EnvLoaded.fromJson,
    query: {if (version != null) 'version': '$version'},
  );

  /// POST /api/workspaces: starts a template from [from], which is `blank`,
  /// `starter:<name>`, `devcontainer:<path>` or `snapshot:<agent>`.
  Future<EnvMeta> createEnvironment(String name, String from) => _objectOf(
    '/api/workspaces',
    EnvMeta.fromJson,
    method: 'POST',
    body: EnvCreate(name: name, from: from),
  );

  /// PUT /api/workspaces/{name}/draft: writes the source and answers its
  /// parse.
  Future<EnvLoaded> saveEnvironmentDraft(String name, String source) =>
      _objectOf(
        '/api/workspaces/${Uri.encodeComponent(name)}/draft',
        EnvLoaded.fromJson,
        method: 'PUT',
        body: EnvDraft(source: source),
      );

  /// POST /api/workspaces/{name}/publish: publishes the draft and answers the
  /// version it made.
  Future<EnvVersion> publishEnvironment(String name) => _objectOf(
    '/api/workspaces/${Uri.encodeComponent(name)}/publish',
    EnvVersion.fromJson,
    method: 'POST',
    body: const <String, Object?>{},
  );

  /// DELETE /api/workspaces/{name}.
  Future<void> deleteEnvironment(String name) => _send(
    Request(
      method: 'DELETE',
      path: '/api/workspaces/${Uri.encodeComponent(name)}',
    ),
  );

  /// GET /api/workspaces/{name}/builds: the versions, the warm pool and the
  /// median start times.
  Future<EnvBuilds> environmentBuilds(String name) => _objectOf(
    '/api/workspaces/${Uri.encodeComponent(name)}/builds',
    EnvBuilds.fromJson,
  );

  /// POST /api/workspaces/{name}/builds: starts a build and answers which
  /// version it is building.
  Future<EnvBuildStart> startEnvironmentBuild(String name, {int? version}) =>
      _objectOf(
        '/api/workspaces/${Uri.encodeComponent(name)}/builds',
        EnvBuildStart.fromJson,
        method: 'POST',
        body: {'version': ?version},
      );

  /// GET …/builds/{n}/events: the build's log, from its first line. The
  /// caller starts it.
  EventStream environmentBuildLog(String name, int n) => EventStream(
    _transport,
    '/api/workspaces/${Uri.encodeComponent(name)}/builds/$n/events',
  );

  /// GET /api/sessions/{id}/stack: one transcript's tree at its current
  /// revision. [subagentId] names a child transcript; 0 is the parent's.
  Future<StackSnapshot> stack(String sessionId, {int subagentId = 0}) =>
      _objectOf(
        '/api/sessions/${Uri.encodeComponent(sessionId)}/stack',
        StackSnapshot.fromJson,
        query: {if (subagentId != 0) 'subagent': '$subagentId'},
      );

  /// GET /api/events?sessionId=: one session's stream, whose `session/update`
  /// notifications carry its stack patches. The caller starts it.
  EventStream sessionEvents(String sessionId) =>
      EventStream(_transport, '/api/events', query: {'sessionId': sessionId});

  /// POST /api/sessions/{id}/prompt: starts a turn.
  Future<void> prompt(String sessionId, PromptRequest request) =>
      _post('/api/sessions/${Uri.encodeComponent(sessionId)}/prompt', request);

  /// POST /api/sessions/{id}/steer: redirects the turn already running.
  Future<void> steer(String sessionId, SteerRequest request) =>
      _post('/api/sessions/${Uri.encodeComponent(sessionId)}/steer', request);

  /// POST /api/sessions/{id}/cancel: stops the turn.
  Future<void> cancel(String sessionId) =>
      _post('/api/sessions/${Uri.encodeComponent(sessionId)}/cancel', null);

  /// POST /api/sessions/{id}/mode: switches the permission mode.
  Future<void> setMode(String sessionId, ModeRequest request) =>
      _post('/api/sessions/${Uri.encodeComponent(sessionId)}/mode', request);

  /// GET /api/sessions/{id}/access: the session's committed access tuple.
  /// A mode without editing is a session the user can only read.
  Future<AccessState> access(String sessionId) => _objectOf(
    '/api/sessions/${Uri.encodeComponent(sessionId)}/access',
    AccessState.fromJson,
  );

  /// GET /api/sessions/{id}/roster: every role's live model binding, plus the
  /// swarm and SDD budgets.
  Future<Roster> sessionRoster(String sessionId) => _objectOf(
    '/api/sessions/${Uri.encodeComponent(sessionId)}/roster',
    Roster.fromJson,
  );

  /// GET /api/sessions/all: every project's sessions on this host, or [root]'s.
  Future<SessionIndex> sessionIndex({String? root}) => _objectOf(
    '/api/sessions/all',
    SessionIndex.fromJson,
    query: {'root': ?root},
  );

  /// POST /api/sessions/{id}/load: opens a closed session on its project's
  /// child; an open one is answered as it is.
  Future<void> openSession(String sessionId) =>
      _post('/api/sessions/${Uri.encodeComponent(sessionId)}/load', null);

  /// POST /api/agents: starts an agent, which is a new thread.
  Future<SpawnResult> spawn(SpawnRequest request) async {
    final response = await _send(
      Request(method: 'POST', path: '/api/agents', body: request),
    );
    return SpawnResult.fromJson(_object(response));
  }

  /// GET /api/agents/{id}/diff: what the agent changed, and its unified diff.
  Future<DiffResult> diff(String agentId) => _objectOf(
    '/api/agents/${Uri.encodeComponent(agentId)}/diff',
    DiffResult.fromJson,
  );

  /// GET /api/agents/{id}/gate: the stored verify record, or null when the
  /// gate has not run (the bridge answers 204 with no body).
  Future<GateRecord?> gate(String agentId) async {
    final response = await _send(
      Request(path: '/api/agents/${Uri.encodeComponent(agentId)}/gate'),
    );
    if (response.body.isEmpty) return null;
    return GateRecord.fromJson(_object(response));
  }

  /// POST /api/agents/{id}/verify: runs the gate now and returns its record.
  Future<GateRecord> verify(String agentId) => _objectOf(
    '/api/agents/${Uri.encodeComponent(agentId)}/verify',
    GateRecord.fromJson,
    method: 'POST',
  );

  /// GET /api/agents/{id}/files?path=: one directory of the agent's
  /// workspace, directories first. The empty path is the workspace root.
  Future<FileList> files(String agentId, String path) => _objectOf(
    '/api/agents/${Uri.encodeComponent(agentId)}/files',
    FileList.fromJson,
    query: {'path': path},
  );

  /// GET /api/agents/{id}/file?path=: one regular file's content, capped by
  /// the agent.
  Future<FileContent> file(String agentId, String path) => _objectOf(
    '/api/agents/${Uri.encodeComponent(agentId)}/file',
    FileContent.fromJson,
    query: {'path': path},
  );

  /// GET /api/agents/{id}/commit-draft: the message the agent would commit.
  Future<CommitDraft> commitDraft(String agentId) => _objectOf(
    '/api/agents/${Uri.encodeComponent(agentId)}/commit-draft',
    CommitDraft.fromJson,
  );

  /// GET /api/sessions/{id}/step-diffs: the session's steps, each with its
  /// part of the diff.
  Future<StepDiffs> stepDiffs(String sessionId) => _objectOf(
    '/api/sessions/${Uri.encodeComponent(sessionId)}/step-diffs',
    StepDiffs.fromJson,
  );

  /// GET /api/sessions/{id}/nodes/{nodeId}: one node's wire form and the
  /// detail the projection left out.
  Future<NodeDetailResponse> node(
    String sessionId,
    String nodeId, [
    int subagentId = 0,
  ]) => _objectOf(
    '/api/sessions/${Uri.encodeComponent(sessionId)}/nodes/'
    '${Uri.encodeComponent(nodeId)}',
    NodeDetailResponse.fromJson,
    query: {if (subagentId != 0) 'subagent': '$subagentId'},
  );

  /// GET /api/sessions/{id}/last-request: the newest model request, or null
  /// when the session has made none.
  Future<LastRequest?> lastRequest(String sessionId) async {
    final response = await _send(
      Request(
        path: '/api/sessions/${Uri.encodeComponent(sessionId)}/last-request',
      ),
    );
    if (response.body.isEmpty) return null;
    return LastRequest.fromJson(_object(response));
  }

  /// GET /api/agents/{id}/review/comments: the change set's comments, oldest
  /// first.
  Future<List<ReviewComment>> reviewComments(String agentId) async {
    final response = await _send(
      Request(
        path: '/api/agents/${Uri.encodeComponent(agentId)}/review/comments',
      ),
    );
    final values = (_decode(response) as Map<String, dynamic>)['comments'];
    return [
      for (final value in (values as List<dynamic>? ?? const []))
        ReviewComment.fromJson(value as Map<String, dynamic>),
    ];
  }

  /// POST /api/agents/{id}/review/comments: leaves a comment on a line. The
  /// bridge delivers it to the agent as steering, and answers with the
  /// comment it stored.
  Future<ReviewComment> addReviewComment(
    String agentId,
    ReviewCommentRequest request,
  ) => _objectOf(
    '/api/agents/${Uri.encodeComponent(agentId)}/review/comments',
    ReviewComment.fromJson,
    method: 'POST',
    body: request,
  );

  /// POST …/review/comments/{cid}/resolve: closes a comment's thread.
  Future<void> resolveReviewComment(String agentId, String commentId) => _post(
    '/api/agents/${Uri.encodeComponent(agentId)}/review/comments/'
    '${Uri.encodeComponent(commentId)}/resolve',
    null,
  );

  /// POST /api/agents/{id}/preview/{port}: the URL the agent's app is served
  /// at, for a port its workspace declares under `[preview]`.
  ///
  /// The request names this client's [previewOrigin] when it has one, so the
  /// bridge answers a link that opens on this machine rather than on the host
  /// the agent runs on. It is the one call that sends the header.
  Future<String> preview(String agentId, int port) async {
    final response = await _send(
      Request(
        method: 'POST',
        path: '/api/agents/${Uri.encodeComponent(agentId)}/preview/$port',
        headers: {previewOriginHeader: ?previewOrigin},
      ),
    );
    final json = _object(response);
    // The route answers {"url": …} (web/bridge/preview.go): nothing else is
    // sent, so a shape change fails here rather than yielding an empty URL
    // from a key nobody writes.
    return (json['url'] ?? '') as String;
  }

  /// POST /api/agents/{id}/exit: commits, verifies and ships the work.
  Future<ExitResult> exit(String agentId, ExitRequest request) => _objectOf(
    '/api/agents/${Uri.encodeComponent(agentId)}/exit',
    ExitResult.fromJson,
    method: 'POST',
    body: request,
  );

  /// POST /api/agents/{id}/discard: throws the agent's work away.
  Future<void> discard(String agentId) =>
      _post('/api/agents/${Uri.encodeComponent(agentId)}/discard', null);

  /// GET /api/agents/{id}/patch: the change set as a patch file's text.
  Future<String> patch(String agentId) async {
    final response = await _send(
      Request(path: '/api/agents/${Uri.encodeComponent(agentId)}/patch'),
    );
    return response.body;
  }

  /// POST /api/agents/{id}/terminal: opens a shell in the agent's workspace
  /// and answers its id. Opening one asks for the size it starts at.
  Future<TerminalOpened> openTerminal(
    String agentId, {
    required int cols,
    required int rows,
  }) => _objectOf(
    '/api/agents/${Uri.encodeComponent(agentId)}/terminal',
    TerminalOpened.fromJson,
    method: 'POST',
    body: TerminalResize(cols: cols, rows: rows),
  );

  /// GET …/terminal/{tid}/events: the shell's output stream. The caller
  /// starts it.
  EventStream terminalEvents(String agentId, String terminalId) => EventStream(
    _transport,
    '/api/agents/${Uri.encodeComponent(agentId)}/terminal/'
    '${Uri.encodeComponent(terminalId)}/events',
  );

  /// POST …/terminal/{tid}/input: keystrokes, base64 as the wire carries
  /// them.
  Future<void> terminalInput(String agentId, String terminalId, String data) =>
      _post(
        '/api/agents/${Uri.encodeComponent(agentId)}/terminal/'
        '${Uri.encodeComponent(terminalId)}/input',
        TerminalInput(data: data),
      );

  /// POST …/terminal/{tid}/resize: the shell's size in character cells.
  Future<void> terminalResize(
    String agentId,
    String terminalId,
    int cols,
    int rows,
  ) => _post(
    '/api/agents/${Uri.encodeComponent(agentId)}/terminal/'
    '${Uri.encodeComponent(terminalId)}/resize',
    TerminalResize(cols: cols, rows: rows),
  );

  /// POST …/terminal/{tid}/release: hands the agent back.
  Future<void> terminalRelease(String agentId, String terminalId) => _post(
    '/api/agents/${Uri.encodeComponent(agentId)}/terminal/'
    '${Uri.encodeComponent(terminalId)}/release',
    null,
  );

  /// DELETE …/terminal/{tid}: ends the shell.
  Future<void> closeTerminal(String agentId, String terminalId) async {
    await _send(
      Request(
        method: 'DELETE',
        path:
            '/api/agents/${Uri.encodeComponent(agentId)}/terminal/'
            '${Uri.encodeComponent(terminalId)}',
      ),
    );
  }

  // Factory work items (F6).

  /// GET /api/factory/items: every work item the bridge holds, in the order it
  /// keeps them. The route answers `{"items": [...]}`.
  Future<List<FactoryItem>> factoryItems() async {
    final body = await _objectOf<Map<String, dynamic>>(
      '/api/factory/items',
      (json) => json,
    );
    return List.unmodifiable([
      for (final value in (body['items'] as List<dynamic>? ?? const []))
        FactoryItem.fromJson(value as Map<String, dynamic>),
    ]);
  }

  /// GET /api/factory/items/{id}: one item, with the evidence the list leaves
  /// out. The route answers `{"item": {...}}`.
  Future<FactoryItem> factoryItem(String id) async {
    final body = await _objectOf<Map<String, dynamic>>(
      '/api/factory/items/${Uri.encodeComponent(id)}',
      (json) => json,
    );
    return FactoryItem.fromJson(body['item'] as Map<String, dynamic>);
  }

  /// POST /api/factory/items/{id}/commands: everything a person does to an
  /// item. The answer is the item as the command left it.
  ///
  /// A route the command does not name is left out of the body: the generated
  /// type always writes both, and the bridge reads a JSON null as an invalid
  /// route rather than as "unchanged". A command that names one sends it.
  Future<FactoryItem> factoryCommand(String id, FactoryCommand command) async {
    final json = command.toJson();
    for (final route in const ['implementerRouting', 'reviewerRouting']) {
      if (json[route] == null) json.remove(route);
    }
    final body = await _objectOf<Map<String, dynamic>>(
      '/api/factory/items/${Uri.encodeComponent(id)}/commands',
      (json) => json,
      method: 'POST',
      body: json,
    );
    return FactoryItem.fromJson(body['item'] as Map<String, dynamic>);
  }

  /// GET /api/factory/host-settings: the host's factory settings — how many
  /// work items it runs at once — with the host's agent-slot limit, the lanes
  /// actually in use and the ETag naming the stored bytes.
  Future<FactoryHostSettingsState> factoryHostSettings() => _objectOf(
    '/api/factory/host-settings',
    FactoryHostSettingsState.fromJson,
  );

  /// PUT /api/factory/host-settings: writes the settings over the version
  /// [etag] names. A stale write is refused with 412 and changes nothing, so
  /// the caller reads again rather than overwriting a choice it has not seen.
  Future<FactoryHostSettingsState> putFactoryHostSettings(
    FactoryHostSettings v,
    String etag,
  ) async {
    final response = await _send(
      Request(
        method: 'PUT',
        path: '/api/factory/host-settings',
        body: v,
        headers: {if (etag.isNotEmpty) 'If-Match': etag},
      ),
    );
    return FactoryHostSettingsState.fromJson(_object(response));
  }

  /// GET /api/factory/queue: the host's queue as the scheduler derives it —
  /// how many lanes it runs, how many an item holds now, and one entry per item
  /// the controller owns, in rank order, saying whether it holds a lane and why
  /// it is waiting (queue spec §7.1).
  Future<FactoryQueueStatus> factoryQueue() =>
      _objectOf('/api/factory/queue', FactoryQueueStatus.fromJson);

  // A project's backlog (queue spec §7.1): ranked work that is not a plan yet.
  // Every by-id route names a request and the version the caller saw, so a lost
  // answer is replayed and a stale edit is refused rather than overwriting one
  // the person has not seen. The routes answer `{"entry": …}`, and a start
  // answers its working draft beside the entry.

  /// GET /api/factory/backlog?project=…: one project's entries in rank order.
  Future<List<BacklogEntry>> backlog(String projectRoot) async {
    final body = await _objectOf<Map<String, dynamic>>(
      '/api/factory/backlog',
      (json) => json,
      query: {'project': projectRoot},
    );
    return List.unmodifiable([
      for (final value in (body['entries'] as List<dynamic>? ?? const []))
        BacklogEntry.fromJson(value as Map<String, dynamic>),
    ]);
  }

  /// POST /api/factory/backlog: adds one entry, and answers it as stored.
  Future<BacklogEntry> createBacklogEntry(BacklogEntryCreate c) async {
    final body = await _objectOf<Map<String, dynamic>>(
      '/api/factory/backlog',
      (json) => json,
      method: 'POST',
      body: c,
    );
    return BacklogEntry.fromJson(body['entry'] as Map<String, dynamic>);
  }

  /// PUT /api/factory/backlog/{id}: one conditional edit — the fields given, a
  /// state change between open and dropped, or a move beside a neighbour. A
  /// stale version is refused with 409, which carries the entry as stored now.
  Future<BacklogEntry> updateBacklogEntry(
    String id,
    BacklogEntryUpdate u,
  ) async {
    final body = await _objectOf<Map<String, dynamic>>(
      '/api/factory/backlog/${Uri.encodeComponent(id)}',
      (json) => json,
      method: 'PUT',
      body: u,
    );
    return BacklogEntry.fromJson(body['entry'] as Map<String, dynamic>);
  }

  /// DELETE /api/factory/backlog/{id}: records a tombstone, over the version
  /// [expectedVersion] names. [requestID] makes a retried delete a replay.
  Future<void> deleteBacklogEntry(
    String id,
    String requestID,
    int expectedVersion,
  ) => _send(
    Request(
      method: 'DELETE',
      path: '/api/factory/backlog/${Uri.encodeComponent(id)}',
      body: {'requestId': requestID, 'expectedVersion': expectedVersion},
    ),
  );

  /// POST /api/factory/backlog/{id}/start: starts one open entry, which creates
  /// the working draft it becomes, and answers both. The draft's request id is
  /// derived from [requestID], so a start whose answer was lost creates neither
  /// a second draft nor a second start record.
  Future<({BacklogEntry entry, WorkingDraft draft})> startBacklogEntry(
    String id,
    String requestID,
    int expectedVersion,
  ) async {
    final body = await _objectOf<Map<String, dynamic>>(
      '/api/factory/backlog/${Uri.encodeComponent(id)}/start',
      (json) => json,
      method: 'POST',
      body: {'requestId': requestID, 'expectedVersion': expectedVersion},
    );
    return (
      entry: BacklogEntry.fromJson(body['entry'] as Map<String, dynamic>),
      draft: WorkingDraft.fromJson(body['draft'] as Map<String, dynamic>),
    );
  }

  /// GET /api/factory/settings-version?projectRoot=…: the combined version a
  /// factory approval checks against, composed from the project's settings and
  /// the control session's reported defaults. It is served from the same
  /// method an approval uses, so a client never builds a version the bridge
  /// would compare differently.
  Future<String> factorySettingsVersion(String projectRoot) async {
    final answer = await _objectOf(
      '/api/factory/settings-version',
      FactorySettingsVersion.fromJson,
      query: {'projectRoot': projectRoot},
    );
    return answer.settingsVersion;
  }

  // A project's settings, its health and its discovery report (F6).

  /// One settings document and the ETag that names it.
  ///
  /// The tag is what a conditional write compares against: a write that names
  /// a tag the bridge no longer holds is refused rather than overwriting a
  /// change the person has not seen.
  static ProjectSettingsVersion version(
    ProjectSettings settings, {
    String? etag,
  }) => ProjectSettingsVersion(settings: settings, etag: etag);

  /// GET /api/projects/settings: the document and the ETag naming exactly it.
  /// The body and the tag come from one read, so a conditional write compares
  /// against what was shown.
  Future<ProjectSettingsVersion> projectSettings(String root) =>
      _settingsOf('/api/projects/settings', query: {'root': root});

  /// PUT /api/projects/settings: a conditional write when [etag] is given.
  /// A stale write is refused with 412, changing nothing.
  Future<ProjectSettingsVersion> putProjectSettings(
    String root,
    ProjectSettings settings, {
    String? etag,
  }) => _settingsOf(
    '/api/projects/settings',
    method: 'PUT',
    query: {'root': root},
    body: settings,
    headers: {if (etag != null && etag.isNotEmpty) 'If-Match': etag},
  );

  /// GET /api/projects/health: the gate, the mirrors, the index, the retained
  /// workspaces, the forge connection and the workspace.
  Future<ProjectHealth> projectHealth(String root) => _objectOf(
    '/api/projects/health',
    ProjectHealth.fromJson,
    query: {'root': root},
  );

  /// POST /api/repos/{id}/discover: the discovery report, which never writes
  /// anything.
  Future<DiscoveryReport> discoverRepo(String repoID) => _objectOf(
    '/api/repos/${Uri.encodeComponent(repoID)}/discover',
    DiscoveryReport.fromJson,
    method: 'POST',
  );

  /// GET /api/runs: every plan run the bridge knows, with the digest each
  /// agent last sent (F6 decision 11). A run's entry carries the whole digest,
  /// so a thread opened from this list draws the run without a second read.
  Future<List<RunListEntry>> runs() =>
      _listOf('/api/runs', RunListEntry.fromJson);

  /// POST /api/runs/{agentId}/answer: answers the question a run stopped on.
  /// The bridge accepts it and the run's next digest carries the outcome.
  Future<void> answerRun(String agentID, String answer) => _post(
    '/api/runs/${Uri.encodeComponent(agentID)}/answer',
    {'answer': answer},
  );

  // Marshal's own destination (agent-first Studio, task 4-5). A coordinated
  // task is host-local: the daemon that serves these routes stamps its own
  // identity on every task and answer, and a task id means nothing on another
  // host. The client therefore never sends a host — it is the client's own
  // choice which daemon it asks, and the answer says which one answered.

  /// GET /api/coordinator/tasks: the tasks a person can reopen on this daemon,
  /// newest first, with the host that holds them.
  Future<CoordinatorTaskList> coordinatorTasks() =>
      _objectOf('/api/coordinator/tasks', CoordinatorTaskList.fromJson);

  /// GET /api/coordinator/tasks/{id}: one task.
  Future<CoordinatorTask> coordinatorTask(String id) => _objectOf(
    '/api/coordinator/tasks/${Uri.encodeComponent(id)}',
    CoordinatorTask.fromJson,
  );

  /// POST /api/coordinator/tasks: the first send of a coordinator destination.
  ///
  /// [CoordinatorCreateRequest.requestID] is the idempotency key, and the
  /// answer's `created` tells a fresh task from a replayed one — which is what
  /// keeps a retried first send from minting a second task.
  Future<CoordinatorCreateResult> createCoordinatorTask(
    CoordinatorCreateRequest request,
  ) => _objectOf(
    '/api/coordinator/tasks',
    CoordinatorCreateResult.fromJson,
    method: 'POST',
    body: request,
  );

  /// GET /api/coordinator/tasks/{id}/attention: the read-only summary of what
  /// needs a person across the task's projects, with per-source freshness.
  ///
  /// A `partial` answer covers less than the task's scope and is never an
  /// all-clear; `sources` says which project each contribution came from and
  /// why it could not be read.
  Future<CoordinatorAttention> coordinatorAttention(String taskId) => _objectOf(
    '/api/coordinator/tasks/${Uri.encodeComponent(taskId)}/attention',
    CoordinatorAttention.fromJson,
  );

  /// GET /api/coordinator/tasks/{id}/assignments: the task's assignments, each
  /// reconciled against what the daemon holds, and the newest result the task
  /// delivered to its source thread.
  ///
  /// It is the snapshot a screen reads on reconnect: the live updates arrive as
  /// fleet events, so a client that missed them reads this and cannot disagree
  /// with what the stream would have said.
  Future<CoordinatorAssignmentList> coordinatorAssignments(String taskId) =>
      _objectOf(
        '/api/coordinator/tasks/${Uri.encodeComponent(taskId)}/assignments',
        CoordinatorAssignmentList.fromJson,
      );

  /// POST /api/coordinator/tasks/{id}/assignments/{assignment}/retry: one failed
  /// or expired assignment attempted again under its existing identity.
  ///
  /// It is the scoped retry a failure row offers, so it retries exactly that
  /// assignment: its siblings keep what they are doing.
  Future<CoordinatorAssignmentList> retryCoordinatorAssignment(
    String taskId,
    String assignmentId,
  ) => _objectOf(
    '/api/coordinator/tasks/${Uri.encodeComponent(taskId)}'
    '/assignments/${Uri.encodeComponent(assignmentId)}/retry',
    CoordinatorAssignmentList.fromJson,
    method: 'POST',
  );

  /// GET /api/coordinator/sources/{project}/{thread}: the handoff one project
  /// thread is the source of, as the thread screen reads it.
  ///
  /// A thread nothing was handed off from answers an empty view, which is a
  /// valid answer — the screen then draws no handoff rather than an error.
  Future<CoordinatorSourceView> coordinatorSourceView(
    String projectId,
    String threadId,
  ) => _objectOf(
    '/api/coordinator/sources/${Uri.encodeComponent(projectId)}'
    '/${Uri.encodeComponent(threadId)}',
    CoordinatorSourceView.fromJson,
  );

  /// POST /api/coordinator/tasks/{id}/stop: stop one coordinated task at the
  /// scope that request names.
  ///
  /// The daemon makes the intent durable before it cancels a child, so the
  /// answer is the settled state: `stopping` when the stop was recorded but not
  /// confirmed, `stopped` when it was. A repeat is answered with the state the
  /// first left, which is what makes a retried stop after a reconnect harmless.
  Future<CoordinatorStopResult> stopCoordinatorTask(String taskId) => _objectOf(
    '/api/coordinator/tasks/${Uri.encodeComponent(taskId)}/stop',
    CoordinatorStopResult.fromJson,
    method: 'POST',
  );

  /// One settings read or write, with the ETag the answer named.
  Future<ProjectSettingsVersion> _settingsOf(
    String path, {
    Map<String, String> query = const {},
    String method = 'GET',
    Object? body,
    Map<String, String> headers = const {},
  }) async {
    final response = await _send(
      Request(
        method: method,
        path: path,
        query: query,
        body: body,
        headers: headers,
      ),
    );
    return ProjectSettingsVersion(
      settings: ProjectSettings.fromJson(_object(response)),
      etag: response.headers['etag'] ?? response.headers['ETag'],
    );
  }

  // Working drafts (F6). An unfinished handoff the bridge keeps, so a draft
  // edited on one device is not lost on another and never overwritten
  // silently.

  /// POST /api/factory/working-drafts: create an unfinished handoff.
  Future<WorkingDraft> createWorkingDraft(WorkingDraftCreateRequest request) =>
      _draftOf('/api/factory/working-drafts', method: 'POST', body: request);

  /// GET /api/factory/working-drafts?projectRoot=: the project's drafts, the
  /// tombstones excluded.
  Future<List<WorkingDraft>> workingDrafts(String projectRoot) async {
    final body = await _objectOf<Map<String, dynamic>>(
      '/api/factory/working-drafts',
      (json) => json,
      query: {'projectRoot': projectRoot},
    );
    return List.unmodifiable([
      for (final value in (body['drafts'] as List<dynamic>? ?? const []))
        WorkingDraft.fromJson(value as Map<String, dynamic>),
    ]);
  }

  /// GET /api/factory/working-drafts/{id}: one draft, tombstones included.
  Future<WorkingDraft> workingDraft(String id) =>
      _draftOf('/api/factory/working-drafts/${Uri.encodeComponent(id)}');

  /// PUT /api/factory/working-drafts/{id}: replace the content, but only if
  /// the draft is still the version the editor read.
  Future<WorkingDraft> saveWorkingDraft(
    String id,
    WorkingDraftSaveRequest request,
  ) => _draftOf(
    '/api/factory/working-drafts/${Uri.encodeComponent(id)}',
    method: 'PUT',
    body: request,
  );

  /// DELETE /api/factory/working-drafts/{id}: record a tombstone.
  Future<WorkingDraft> deleteWorkingDraft(
    String id,
    WorkingDraftDeleteRequest request,
  ) => _draftOf(
    '/api/factory/working-drafts/${Uri.encodeComponent(id)}',
    method: 'DELETE',
    body: request,
  );

  /// The `{"draft": {...}}` envelope every working-draft write answers with.
  Future<WorkingDraft> _draftOf(
    String path, {
    String method = 'GET',
    Object? body,
  }) async {
    final answer = await _objectOf<Map<String, dynamic>>(
      path,
      (json) => json,
      method: method,
      body: body,
    );
    return WorkingDraft.fromJson(answer['draft'] as Map<String, dynamic>);
  }

  // The planner (F6). A planning thread is one of the bridge's own agent
  // sessions: its routes are `/api/planners`, and it is driven by prompts,
  // answers and a journal read back by sequence.

  /// POST /api/planners: start a planner in a fresh checkout of the project.
  Future<PlannerView> createPlanner(PlannerCreateRequest request) => _objectOf(
    '/api/planners',
    PlannerView.fromJson,
    method: 'POST',
    body: request,
  );

  /// GET /api/planners/{id}: one planner as the bridge reports it.
  Future<PlannerView> planner(String id) => _objectOf(
    '/api/planners/${Uri.encodeComponent(id)}',
    PlannerView.fromJson,
  );

  /// POST /api/planners/{id}/prompt: dispatch a prompt, or replay its outcome.
  Future<PlannerTurnReply> promptPlanner(
    String id,
    PlannerPromptRequest request,
  ) => _objectOf(
    '/api/planners/${Uri.encodeComponent(id)}/prompt',
    PlannerTurnReply.fromJson,
    method: 'POST',
    body: request,
  );

  /// POST /api/planners/{id}/cancel: stop the turn in flight.
  Future<void> cancelPlanner(String id) =>
      _post('/api/planners/${Uri.encodeComponent(id)}/cancel', null);

  /// POST /api/planners/{id}/requests/{requestId}: answer one agent request.
  /// The response is the chosen payload, passed through to the backend.
  Future<void> answerPlanner(String id, String requestId, Object? response) =>
      _post(
        '/api/planners/${Uri.encodeComponent(id)}/requests/'
        '${Uri.encodeComponent(requestId)}',
        PlannerAnswerRequest(response: response),
      );

  /// GET /api/planners/{id}/events?after=N: the journal from [after] on.
  Future<List<PlannerEvent>> plannerEvents(String id, {int after = 0}) async {
    final response = await _send(
      Request(
        path: '/api/planners/${Uri.encodeComponent(id)}/events',
        query: {if (after > 0) 'after': '$after'},
      ),
    );
    final values = _decode(response) as List<dynamic>;
    return List.unmodifiable([
      for (final value in values)
        PlannerEvent.fromJson(value as Map<String, dynamic>),
    ]);
  }

  /// POST /api/planners/{id}/snapshots: freeze the plan, the spec and the
  /// selected files for review.
  Future<PlannerSnapshotReply> createPlannerSnapshot(
    String id,
    PlannerSnapshotRequest request,
  ) => _objectOf(
    '/api/planners/${Uri.encodeComponent(id)}/snapshots',
    PlannerSnapshotReply.fromJson,
    method: 'POST',
    body: request,
  );

  /// GET /api/planners/{id}/snapshots/{snapshotId}: one frozen snapshot, with
  /// every blob verified against the hash it recorded.
  Future<PlannerSnapshotView> plannerSnapshot(String id, String snapshotID) =>
      _objectOf(
        '/api/planners/${Uri.encodeComponent(id)}/snapshots/'
        '${Uri.encodeComponent(snapshotID)}',
        PlannerSnapshotView.fromJson,
      );

  /// POST /api/planners/{id}/snapshots/{snapshotId}/handoff: creates a factory
  /// draft from the capture's frozen plan, spec and files.
  ///
  /// The bridge rewrites the draft's plan and spec from what the snapshot
  /// froze and verifies every captured file against the hash it recorded, so
  /// the evidence the person reviewed is what the draft runs on rather than
  /// the text a sheet happens to show. A replay of the same request id answers
  /// the item it already made, with 200 rather than 201; the answer is the
  /// same `{"item": …}` either way.
  Future<FactoryItem> handoffPlannerSnapshot(
    String id,
    String snapshotID,
    FactoryCreate request,
  ) async {
    final body = await _objectOf<Map<String, dynamic>>(
      '/api/planners/${Uri.encodeComponent(id)}/snapshots/'
      '${Uri.encodeComponent(snapshotID)}/handoff',
      (json) => json,
      method: 'POST',
      body: request,
    );
    return FactoryItem.fromJson(body['item'] as Map<String, dynamic>);
  }

  // A planning thread's plan (plan 5). Its text, its specification and the
  // files the person selected are frozen from the thread that wrote them, and
  // one that cannot be carried out is refused before it is frozen.

  /// POST /api/agents/{id}/plan/snapshots: freezes the plan text and the
  /// repository-relative paths the person selected.
  ///
  /// The bridge answers 201 with what it froze and every path it refused, so a
  /// caller never has to guess whether a selection was captured.
  Future<PlannerSnapshotReply> freezePlan(
    String agentID,
    PlannerSnapshotRequest request,
  ) => _objectOf(
    '/api/agents/${Uri.encodeComponent(agentID)}/plan/snapshots',
    PlannerSnapshotReply.fromJson,
    method: 'POST',
    body: request,
  );

  /// GET /api/agents/{id}/plan/snapshots/{snapshotId}: one frozen plan, with
  /// every blob verified against the hash it recorded.
  Future<PlannerSnapshotView> planSnapshot(String agentID, String snapshotID) =>
      _objectOf(
        '/api/agents/${Uri.encodeComponent(agentID)}/plan/snapshots/'
        '${Uri.encodeComponent(snapshotID)}',
        PlannerSnapshotView.fromJson,
      );

  /// POST /api/agents/{id}/plan/snapshots/{snapshotId}/handoff: creates a
  /// factory draft from the frozen plan, spec and files.
  ///
  /// The bridge rewrites the draft's plan and specification from what the
  /// snapshot froze and verifies every captured file, so the evidence the
  /// person reviewed is what the draft runs on. A plan with no files carries no
  /// snapshot; one whose files were changed against a branch that has moved is
  /// refused with the `plan_base_moved` code rather than failing later, and a
  /// replay of the same request id answers the item it already made with 200
  /// rather than 201. The answer is the same `{"item": …}` either way.
  Future<FactoryItem> handOffPlan(
    String agentID,
    String snapshotID,
    FactoryCreate request,
  ) async {
    final body = await _objectOf<Map<String, dynamic>>(
      '/api/agents/${Uri.encodeComponent(agentID)}/plan/snapshots/'
      '${Uri.encodeComponent(snapshotID)}/handoff',
      (json) => json,
      method: 'POST',
      body: request,
    );
    return FactoryItem.fromJson(body['item'] as Map<String, dynamic>);
  }

  Future<Response> _send(Request request) async {
    final response = await _transport.send(request);
    if (!response.ok) {
      throw bridgeFailure(response.status, response.body);
    }
    return response;
  }

  Object? _decode(Response response) =>
      response.body.isEmpty ? null : jsonDecode(response.body);

  Map<String, dynamic> _object(Response response) =>
      _decode(response) as Map<String, dynamic>;

  Future<T> _objectOf<T>(
    String path,
    T Function(Map<String, dynamic> json) fromJson, {
    Map<String, String> query = const {},
    String method = 'GET',
    Object? body,
  }) async => fromJson(
    _object(
      await _send(
        Request(method: method, path: path, query: query, body: body),
      ),
    ),
  );

  Future<List<T>> _listOf<T>(
    String path,
    T Function(Map<String, dynamic> json) fromJson, {
    Map<String, String> query = const {},
  }) async {
    final response = await _send(Request(path: path, query: query));
    final values = _decode(response) as List<dynamic>;
    return [
      for (final value in values) fromJson(value as Map<String, dynamic>),
    ];
  }

  /// A list the bridge answers inside an object, under [key].
  Future<List<T>> _listIn<T>(
    String path,
    String key,
    T Function(Map<String, dynamic> json) fromJson, {
    Map<String, String> query = const {},
  }) async {
    final response = await _send(Request(path: path, query: query));
    final values = _object(response)[key] as List<dynamic>;
    return [
      for (final value in values) fromJson(value as Map<String, dynamic>),
    ];
  }

  Future<void> _post(
    String path,
    Object? body, {
    Map<String, String> query = const {},
  }) async {
    await _send(Request(method: 'POST', path: path, query: query, body: body));
  }

  Future<void> _put(
    String path,
    Object? body, {
    Map<String, String> query = const {},
  }) async {
    await _send(Request(method: 'PUT', path: path, query: query, body: body));
  }
}

/// One project's settings document as the bridge sent it, and the ETag that
/// names that version.
///
/// It keeps the document's own JSON rather than a typed copy: the settings
/// route replaces the document whole, and a host may run a newer bridge than
/// this Studio was built with, so a key this build does not know must be
/// written back as it was read.
class ProjectDocument {
  const ProjectDocument(this.json, {this.etag});

  final Map<String, dynamic> json;
  final String? etag;

  /// The project's forge automations, or null when it has none.
  Automations? get automations => ProjectAutomations.fromJson(json).automations;

  /// The repository the project's issues come from, or empty.
  String get intakeRepoID {
    final intake = json['intake'];
    final id = intake is Map<String, dynamic> ? intake['repoId'] : null;
    return id is String ? id : '';
  }

  /// This document with some keys of one automation changed, under the same
  /// version: every other key, at every level, is as it was read.
  ProjectDocument withAutomation(String name, Map<String, dynamic> changed) {
    final automations = _keys(json['automations']);
    return _withAutomations({
      ...automations,
      name: {..._keys(automations[name]), ...changed},
    });
  }

  /// This document with automatic fixing set, under the same version.
  ProjectDocument withAutoFix(bool on) =>
      _withAutomations({..._keys(json['automations']), 'autoFix': on});

  ProjectDocument _withAutomations(Map<String, dynamic> automations) =>
      ProjectDocument({...json, 'automations': automations}, etag: etag);

  static Map<String, dynamic> _keys(Object? value) =>
      value is Map<String, dynamic> ? value : const {};
}

/// One settings document and the ETag that names exactly it (F6 decision 12).
///
/// The tag is a header, never part of the body, so it travels beside the
/// document: a conditional write sends it back as `If-Match`, and the bridge
/// refuses a write that names a value it no longer holds rather than
/// overwriting a change the person has not seen.
class ProjectSettingsVersion {
  const ProjectSettingsVersion({required this.settings, this.etag});

  /// The document the bridge answered with.
  final ProjectSettings settings;

  /// The tag naming it, or null when the bridge sent none.
  final String? etag;
}
