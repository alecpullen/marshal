import 'dart:convert';
import 'dart:typed_data';

import 'contract.g.dart';
import 'event_stream.dart';
import 'factory_summary.dart';
import 'transport.dart';

/// The header a preview request names this client's way to the host's
/// preview listener in (contract.PreviewOriginHeader).
const previewOriginHeader = 'X-Marshal-Preview-Origin';

/// A transcript's tree, or that it is the one the caller already holds.
class StackRead {
  const StackRead({this.snapshot, this.etag = ''});

  /// Null when the bridge answered that nothing changed.
  final StackSnapshot? snapshot;

  /// The validator of what the caller now holds; empty from a bridge that
  /// sends none.
  final String etag;
}

/// A client that reaches a daemon published at [url], the address its proxy
/// publishes (native apps D1), over HTTPS.
///
/// It is built here so that no file above `client/` names a transport: the
/// phone's push reads the addresses the person added, which are kept in the
/// Studio's preferences (test/boundary_test.dart).
BridgeClient urlBridgeClient(Uri url) => BridgeClient(httpsTransport(url));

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

  /// POST /api/daemon/update/start: asks the host to drain towards the staged
  /// pair [targetId], read at [observedRevision] (durable-restart-drain).
  ///
  /// The revision travels in `If-Match`, so a status the client has not seen —
  /// another target staged, another operation recorded, another daemon at this
  /// alias — is refused rather than acted on. The body names only the instance
  /// and the pair: the route takes no path, upload, shell command or force
  /// option.
  Future<DrainReply> startDrain(
    String instanceId,
    String targetId,
    int observedRevision,
  ) => _drain('/api/daemon/update/start', {
    'instanceId': instanceId,
    'targetId': targetId,
  }, revision: observedRevision);

  /// POST /api/daemon/update/withdraw: withdraws the operation [drainId] of
  /// [instanceId], reopening admission on the build that is running.
  Future<DrainReply> withdrawDrain(String instanceId, String drainId) => _drain(
    '/api/daemon/update/withdraw',
    {'instanceId': instanceId, 'drainId': drainId},
  );

  /// POST /api/daemon/update/yield: asks the operation [drainId] of
  /// [instanceId] to pause its running Factory worker turns at a safe point
  /// rather than wait for them (fast restart, R5).
  ///
  /// It is the Studio's *Pause running work now*, offered only while a full
  /// drain waits and only on a host that opted into Studio drain control. The
  /// body names only the instance and the operation: a yield carries no pair,
  /// no path and no force option, and it is never sent on its own.
  Future<DrainReply> yieldDrain(String instanceId, String drainId) => _drain(
    '/api/daemon/update/yield',
    {'instanceId': instanceId, 'drainId': drainId},
  );

  /// One update route: its body, with [revision] as `If-Match` when the route
  /// is conditional, answered as the drain status the host then reports.
  Future<DrainReply> _drain(
    String path,
    Map<String, dynamic> body, {
    int? revision,
  }) async {
    final response = await _send(
      Request(
        method: 'POST',
        path: path,
        body: body,
        headers: {if (revision != null) 'If-Match': '$revision'},
      ),
    );
    final json = response.body.trim().isEmpty
        ? const <String, dynamic>{}
        : _object(response);
    final drain = json['drain'];
    return DrainReply(
      drain: drain is Map<String, dynamic> ? DrainStatus.fromJson(drain) : null,
      error: json['error'] as String?,
    );
  }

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

  /// GET /api/projects/removal?root=…: what removing a project would do now
  /// (docs/remove-project/feature-spec.md).
  Future<ProjectRemoval> projectRemoval(String root) => _objectOf(
    '/api/projects/removal',
    ProjectRemoval.fromJson,
    query: {'root': root},
  );

  /// DELETE /api/projects: removes a project, and answers the projects that
  /// remain. A refusal for open work answers 409 with a fresh
  /// [ProjectRemoval] in its body.
  Future<List<ProjectStatus>> removeProject(
    RemoveProjectRequest request,
  ) async {
    final response = await _send(
      Request(method: 'DELETE', path: '/api/projects', body: request),
    );
    final values = _decode(response) as List<dynamic>;
    return [
      for (final value in values)
        ProjectStatus.fromJson(value as Map<String, dynamic>),
    ];
  }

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

  /// GET /api/threads: the talks with Marshal this host holds.
  Future<ThreadList> threads() =>
      _objectOf('/api/threads', ThreadList.fromJson);

  /// POST /api/threads: starts a thread with its first message. The message's
  /// request ID makes a repeat answer the thread it already made.
  Future<Thread> createThread(ThreadCreateRequest request) =>
      _objectOf('/api/threads', Thread.fromJson, method: 'POST', body: request);

  /// GET /api/threads/{id}: one thread as it stands now.
  Future<Thread> thread(String id) =>
      _objectOf('/api/threads/${Uri.encodeComponent(id)}', Thread.fromJson);

  /// GET /api/threads/{id}/progress: the lines the daemon wrote about each of
  /// the thread's work items.
  Future<ThreadProgress> threadProgress(String id) => _objectOf(
    '/api/threads/${Uri.encodeComponent(id)}/progress',
    ThreadProgress.fromJson,
  );

  /// GET /api/threads/{id}/documents: the spec and the plans, in build order.
  Future<ThreadDocuments> threadDocuments(String id) => _objectOf(
    '/api/threads/${Uri.encodeComponent(id)}/documents',
    ThreadDocuments.fromJson,
  );

  /// GET /api/threads/{id}/documents/{document}: one document's words, the
  /// newest ones or those of [version].
  Future<ThreadDocumentText> threadDocument(
    String id,
    String document, {
    int? version,
  }) => _objectOf(
    '/api/threads/${Uri.encodeComponent(id)}'
    '/documents/${Uri.encodeComponent(document)}',
    ThreadDocumentText.fromJson,
    query: {if (version != null) 'version': '$version'},
  );

  /// POST /api/threads/{id}/ready/{card}/press: approves the card's plans,
  /// which starts work or makes drafts. It answers only for the fingerprint
  /// of the card as it was shown. One call sends one request: nothing here
  /// repeats it.
  Future<Thread> pressThreadReady(
    String id,
    String card,
    ThreadPressRequest request,
  ) => _objectOf(
    '/api/threads/${Uri.encodeComponent(id)}'
    '/ready/${Uri.encodeComponent(card)}/press',
    Thread.fromJson,
    method: 'POST',
    body: request,
  );

  /// POST /api/threads/{id}/ready/{card}/crew: who builds and reviews one plan
  /// of a card that was not pressed.
  Future<Thread> chooseThreadCrew(
    String id,
    String card,
    ThreadCrewRequest request,
  ) => _objectOf(
    '/api/threads/${Uri.encodeComponent(id)}'
    '/ready/${Uri.encodeComponent(card)}/crew',
    Thread.fromJson,
    method: 'POST',
    body: request,
  );

  /// POST /api/threads/{id}/ready/{card}/close: puts the card away, so the
  /// talk goes on.
  Future<Thread> closeThreadReady(String id, String card) => _objectOf(
    '/api/threads/${Uri.encodeComponent(id)}'
    '/ready/${Uri.encodeComponent(card)}/close',
    Thread.fromJson,
    method: 'POST',
  );

  /// PATCH /api/threads/{id}: renames a thread.
  Future<Thread> renameThread(String id, String title) => _objectOf(
    '/api/threads/${Uri.encodeComponent(id)}',
    Thread.fromJson,
    method: 'PATCH',
    body: ThreadRenameRequest(title: title),
  );

  /// POST /api/threads/{id}/messages: the next message of a thread.
  Future<Thread> sendThreadMessage(String id, PromptRequest message) =>
      _objectOf(
        '/api/threads/${Uri.encodeComponent(id)}/messages',
        Thread.fromJson,
        method: 'POST',
        body: message,
      );

  /// POST /api/threads/{id}/questions/{set}/answers: answers the questions a
  /// thread's agent left for the person.
  Future<Thread> answerThreadQuestions(
    String id,
    String set,
    ThreadAnswersRequest request,
  ) => _objectOf(
    '/api/threads/${Uri.encodeComponent(id)}'
    '/questions/${Uri.encodeComponent(set)}/answers',
    Thread.fromJson,
    method: 'POST',
    body: request,
  );

  /// POST /api/threads/{id}/resend: sends the thread's failed message again.
  Future<Thread> resendThreadMessage(String id, ThreadResendRequest request) =>
      _objectOf(
        '/api/threads/${Uri.encodeComponent(id)}/resend',
        Thread.fromJson,
        method: 'POST',
        body: request,
      );

  /// POST /api/threads/{id}/open: starts the thread's agent so its transcript
  /// can be read. It runs no turn.
  Future<Thread> openThread(String id) => _objectOf(
    '/api/threads/${Uri.encodeComponent(id)}/open',
    Thread.fromJson,
    method: 'POST',
  );

  /// POST /api/threads/{id}/close: stops a thread for good.
  Future<Thread> closeThread(String id) => _objectOf(
    '/api/threads/${Uri.encodeComponent(id)}/close',
    Thread.fromJson,
    method: 'POST',
  );

  /// DELETE /api/threads/{id}.
  Future<void> deleteThread(String id) => _send(
    Request(method: 'DELETE', path: '/api/threads/${Uri.encodeComponent(id)}'),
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
  ///
  /// A request's id is unique only within its session (two agents can both
  /// park `skillgate-review`), so [sessionId], the session the request came
  /// from (`PendingRequest.sessionID`), names which one is meant. Without it
  /// the bridge answers only when exactly one parked request has the id.
  Future<void> answerPermission(
    String toolCallId,
    Decision decision, {
    String? sessionId,
  }) => _post(
    '/api/permissions/${Uri.encodeComponent(toolCallId)}',
    decision,
    query: _session(sessionId),
  );

  /// POST /api/questions/{questionId}: answer one parked question, on the
  /// session that asked it as [answerPermission] names one.
  Future<void> answerQuestion(
    String questionId,
    Answers answers, {
    String? sessionId,
  }) => _post(
    '/api/questions/${Uri.encodeComponent(questionId)}',
    answers,
    query: _session(sessionId),
  );

  /// The `sessionId` query an answer names its session with; none when the
  /// request carried none (an older daemon's).
  static Map<String, String> _session(String? sessionId) =>
      sessionId == null || sessionId.isEmpty
      ? const {}
      : {'sessionId': sessionId};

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

  /// GET /api/usage?range=&by=&offset=: what the fleet spent over a window,
  /// grouped by day, project, role or model. [offsetMinutes] is the reader's
  /// offset from UTC, which decides where a day starts; without it the days are
  /// UTC days. A daemon from before the offset ignores it.
  Future<UsageReport> usage({
    String range = '7d',
    String by = 'project',
    int? offsetMinutes,
  }) => _objectOf(
    '/api/usage',
    UsageReport.fromJson,
    query: {
      'range': range,
      'by': by,
      if (offsetMinutes != null) 'offset': '$offsetMinutes',
    },
  );

  /// GET /api/audit/events?limit=: the daemon's security events, oldest first.
  ///
  /// The whole audit log — every state-changing request, filtered and paged —
  /// is GET /api/audit, which answers an object (who-did-what D5).
  Future<List<AuditEvent>> audit({int limit = 50}) => _listOf(
    '/api/audit/events',
    AuditEvent.fromJson,
    query: {'limit': '$limit'},
  );

  /// GET /api/audit?…: the audit log — what changed on this host, newest first,
  /// filtered and paged (who-did-what D5).
  ///
  /// A daemon older than the log does not serve the route at all and answers
  /// 404. That is a host that keeps no audit log yet, which is a thing to say
  /// rather than a read that failed, so the answer says which it was
  /// ([AuditLogPage.routeMissing]).
  Future<AuditLogPage> auditLog({
    String cursor = '',
    String actor = '',
    String surface = '',
    String project = '',
    String item = '',
    int limit = 50,
  }) async {
    final query = <String, String>{
      'limit': '$limit',
      if (cursor.isNotEmpty) 'cursor': cursor,
      if (actor.isNotEmpty) 'actor': actor,
      if (surface.isNotEmpty) 'surface': surface,
      if (project.isNotEmpty) 'project': project,
      if (item.isNotEmpty) 'item': item,
    };
    late final Response response;
    try {
      response = await _transport.send(
        Request(path: '/api/audit', query: query),
      );
    } on BridgeFailure catch (failure) {
      if (failure.status != 404) rethrow;
      return const AuditLogPage(routeMissing: true);
    }
    if (response.status == 404) return const AuditLogPage(routeMissing: true);
    if (!response.ok) throw bridgeFailure(response.status, response.body);
    return AuditLogPage(page: AuditPage.fromJson(_object(response)));
  }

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

  /// POST /api/notifications/test: queues a test — for every webhook, or for
  /// the one [webhookId] names — and answers the run: what it queued, and the
  /// targets that have already settled.
  ///
  /// A target that has not answered yet reads `queued`; [notificationTest]
  /// reads the run again for the rest. Nothing here means "delivered": a
  /// receiver that took the test is `accepted`, and one that failed is
  /// `failed` with the bridge's own bounded words for why.
  Future<NotifyTestResult> testNotifications({String? webhookId}) => _objectOf(
    '/api/notifications/test',
    NotifyTestResult.fromJson,
    method: 'POST',
    body: webhookId == null ? null : {'webhookId': webhookId},
  );

  /// GET /api/notifications/tests/{id}: one test run as it stands now. A run
  /// the bridge no longer holds is 404, which the caller reports as the answer
  /// being gone rather than as still queued.
  Future<NotifyTestResult> notificationTest(String id) => _objectOf(
    '/api/notifications/tests/${Uri.encodeComponent(id)}',
    NotifyTestResult.fromJson,
  );

  /// GET /api/notifications/occurrences: every pending decision this daemon is
  /// tracking for a person with no Studio open, and how fresh each source it
  /// read was (plan 5 task 3).
  ///
  /// An entry names the ask in its own words, the host that owns it and the
  /// link that opens it. A list whose sources are not all fresh is partial: it
  /// is never read as "nothing needs you".
  Future<NotifyOccurrenceList> notificationOccurrences() => _objectOf(
    '/api/notifications/occurrences',
    NotifyOccurrenceList.fromJson,
  );

  /// GET /api/notifications/occurrences/{id}: one occurrence as its delivery
  /// stands now.
  ///
  /// It is what a notification's link rechecks after sign-in: resolved is an
  /// answer already given — possibly on another device — and a source that is
  /// not fresh is labelled as such. A record the daemon no longer holds is 404.
  Future<NotifyOccurrence> notificationOccurrence(String id) => _objectOf(
    '/api/notifications/occurrences/${Uri.encodeComponent(id)}',
    NotifyOccurrence.fromJson,
  );

  /// GET /api/push: whether this daemon can deliver Web Push, the application
  /// server key a browser subscribes with, and the devices it holds.
  Future<PushConfig> pushConfig() =>
      _objectOf('/api/push', PushConfig.fromJson);

  /// POST /api/push/subscriptions: registers this browser, or renews the device
  /// [PushRegistration.id] names. The endpoint and its keys travel in the body
  /// and never come back.
  Future<PushDevice> subscribePush(PushRegistration registration) => _objectOf(
    '/api/push/subscriptions',
    PushDevice.fromJson,
    method: 'POST',
    body: registration,
  );

  /// PUT /api/push/subscriptions/{id}: the name and event filters a person may
  /// change.
  Future<PushDevice> savePushDevice(String id, PushDeviceEdit edit) =>
      _objectOf(
        '/api/push/subscriptions/${Uri.encodeComponent(id)}',
        PushDevice.fromJson,
        method: 'PUT',
        body: edit,
      );

  /// DELETE /api/push/subscriptions/{id}: disables exactly that subscription.
  Future<void> removePushDevice(String id) => _send(
    Request(
      method: 'DELETE',
      path: '/api/push/subscriptions/${Uri.encodeComponent(id)}',
    ),
  );

  /// POST /api/push/subscriptions/{id}/test: sends a test to this device, and
  /// answers the run it recorded. A device the push service has forgotten reads
  /// failed, never delivered.
  Future<NotifyTestResult> testPushDevice(String id) => _objectOf(
    '/api/push/subscriptions/${Uri.encodeComponent(id)}/test',
    NotifyTestResult.fromJson,
    method: 'POST',
  );

  /// POST /api/push/key/rotate: replaces the application server key. Every
  /// device must then subscribe again, so the answer marks them.
  Future<PushConfig> rotatePushKey() =>
      _objectOf('/api/push/key/rotate', PushConfig.fromJson, method: 'POST');

  /// GET /api/status-links: every link, revoked ones included. The token is
  /// never listed.
  Future<List<StatusLink>> statusLinks() =>
      _listOf('/api/status-links', StatusLink.fromJson);

  /// GET /api/identity: who this daemon attributes *this* caller to, and
  /// whether the proxy's identity header is trusted on the listener the request
  /// came through (who-did-what D1, D2).
  ///
  /// It is caller-scoped on purpose: `/api/daemon` reports the trust state and
  /// names nobody, so this is the only place the Studio can read who *you* are.
  Future<CallerIdentity> identity() =>
      _objectOf('/api/identity', CallerIdentity.fromJson);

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

  /// GET /api/issue-plans: a project's issues and where each stands.
  Future<IssuePlanList> issuePlans(String projectId) => _objectOf(
    '/api/issue-plans',
    IssuePlanList.fromJson,
    query: {'projectId': projectId},
  );

  /// POST /api/issue-plans: asks Marshal to plan an issue.
  Future<IssuePlanRow> planIssue(IssuePlanRequest request) => _objectOf(
    '/api/issue-plans',
    IssuePlanRow.fromJson,
    method: 'POST',
    body: request,
  );

  /// POST /api/issue-plans/drop: drops an issue's plan.
  Future<IssuePlanRow> dropIssuePlan(IssuePlanRequest request) => _objectOf(
    '/api/issue-plans/drop',
    IssuePlanRow.fromJson,
    method: 'POST',
    body: request,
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

  /// POST /api/agents/{id}/hooks: one hook management action on the agent's
  /// session. Structured failures travel in [HooksReply.errorCode] on a 200;
  /// transport and decode failures are thrown.
  Future<HooksReply> hooks(String agentId, HooksRequest request) => _objectOf(
    '/api/agents/${Uri.encodeComponent(agentId)}/hooks',
    HooksReply.fromJson,
    method: 'POST',
    body: request,
  );

  /// GET /api/projects/trust?project=…: the owner's review of a registered
  /// project's trust, including the executable hooks shown beside it.
  Future<Map<String, dynamic>> projectTrust(String root) => _objectOf(
    '/api/projects/trust',
    (json) => json,
    query: {'project': root},
  );

  /// POST /api/projects/trust: settles the owner's review. A 409 carrying a
  /// replacement review is returned as that review, not an error; a foreign
  /// daemon's 409 (or any other failure) is thrown.
  Future<Map<String, dynamic>> decideProjectTrust(
    HookTrustDecision answer,
  ) async {
    try {
      final response = await _transport.send(
        Request(method: 'POST', path: '/api/projects/trust', body: answer),
      );
      if (!response.ok) {
        throw bridgeFailure(response.status, response.body);
      }
      return _object(response);
    } on BridgeFailure catch (failure) {
      // A stale review is answered 409 with the replacement review as the
      // body. A foreign daemon's 409 is an error object without one.
      if (failure.status == 409 && failure.stale) {
        try {
          final decoded = jsonDecode(failure.message);
          if (decoded is Map<String, dynamic> &&
              decoded['stale'] == true &&
              decoded['project'] is String) {
            return decoded;
          }
        } catch (_) {
          // Not a review: the bridge's failure stands.
        }
      }
      rethrow;
    }
  }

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

  /// POST /api/recipes/{name}/run: starts the recipe where [run] says, and
  /// answers the agent it spawned (empty when the bridge names none).
  Future<String> runRecipe(String name, RecipeRun run) async {
    final response = await _send(
      Request(
        method: 'POST',
        path: '/api/recipes/${Uri.encodeComponent(name)}/run',
        body: run,
      ),
    );
    return _object(response)['agentId'] as String? ?? '';
  }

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

  /// GET /api/library/skills/drafts: the session's /learn drafts, pending
  /// and resolved, with each citation recomputed now.
  Future<List<SkillDraft>> skillDrafts({
    String scope = 'global',
    String? project,
  }) async {
    final body = await _objectOf(
      '/api/library/skills/drafts',
      SkillDraftList.fromJson,
      query: {'scope': scope, 'project': ?project},
    );
    return body.drafts;
  }

  /// POST /api/library/skills/drafts/manual: creates one pending draft with
  /// no model call, from a named template or as a refinement of one skill.
  Future<SkillDraft> manualSkillDraft(SkillDraftManualBody body) async {
    final response = await _send(
      Request(
        method: 'POST',
        path: '/api/library/skills/drafts/manual',
        body: body,
      ),
    );
    return SkillDraft.fromJson(_object(response));
  }

  /// POST /api/library/skills/drafts/edit: replaces a pending draft's content
  /// or type when its revision still matches.
  Future<SkillDraft> editSkillDraft(SkillDraftEditBody body) async {
    final response = await _send(
      Request(
        method: 'POST',
        path: '/api/library/skills/drafts/edit',
        body: body,
      ),
    );
    return SkillDraft.fromJson(_object(response));
  }

  /// POST /api/library/skills/drafts/apply: writes a pending draft's reviewed
  /// content into the trusted project's skill store after the person confirms
  /// the displayed content and destination.
  Future<SkillDraft> applySkillDraft(SkillDraftApplyBody body) async {
    final response = await _send(
      Request(
        method: 'POST',
        path: '/api/library/skills/drafts/apply',
        body: body,
      ),
    );
    return SkillDraft.fromJson(_object(response));
  }

  /// POST /api/library/skills/drafts/dismiss: marks a pending draft dismissed.
  Future<SkillDraft> dismissSkillDraft(SkillDraftResolveBody body) async {
    final response = await _send(
      Request(
        method: 'POST',
        path: '/api/library/skills/drafts/dismiss',
        body: body,
      ),
    );
    return SkillDraft.fromJson(_object(response));
  }

  /// POST /api/library/skills/drafts/revert: removes an applied new-skill
  /// file or restores the bytes a refinement replaced, while the target
  /// still matches what ML-04 wrote.
  Future<SkillDraft> revertSkillDraft(SkillDraftResolveBody body) async {
    final response = await _send(
      Request(
        method: 'POST',
        path: '/api/library/skills/drafts/revert',
        body: body,
      ),
    );
    return SkillDraft.fromJson(_object(response));
  }

  /// POST /api/library/skills/type: writes a Marshal-managed copy's optional
  /// type into its skill file.
  Future<SkillTypeView> setSkillType(SkillTypeBody body) async {
    final response = await _send(
      Request(method: 'POST', path: '/api/library/skills/type', body: body),
    );
    return SkillTypeView.fromJson(_object(response));
  }

  /// POST /api/library/skills/type/undo: restores the type the last change
  /// replaced, while the stored type still equals what it set.
  Future<SkillTypeView> undoSkillType(SkillTypeBody body) async {
    final response = await _send(
      Request(
        method: 'POST',
        path: '/api/library/skills/type/undo',
        body: body,
      ),
    );
    return SkillTypeView.fromJson(_object(response));
  }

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

  /// GET /api/library/preferences?project=…: the host-local preferences,
  /// pending proposals first, then active preferences and resolved history.
  Future<PreferencesResult> preferences({required String project}) => _objectOf(
    '/api/library/preferences',
    PreferencesResult.fromJson,
    query: {'project': project},
  );

  /// POST /api/library/preferences?project=…: writes one person-authored
  /// preference, active at once.
  Future<PreferenceMutationResult> createPreference({
    required String project,
    required String text,
  }) async {
    final response = await _send(
      Request(
        method: 'POST',
        path: '/api/library/preferences',
        query: {'project': project},
        body: {'text': text},
      ),
    );
    return PreferenceMutationResult.fromJson(_object(response));
  }

  /// PATCH /api/library/preferences/{id}?project=…: edits a pending proposal
  /// or an active preference at its revision.
  Future<PreferenceMutationResult> editPreference({
    required String project,
    required String id,
    required int revision,
    required String text,
  }) async {
    final response = await _send(
      Request(
        method: 'PATCH',
        path: '/api/library/preferences/${Uri.encodeComponent(id)}',
        query: {'project': project},
        body: {'revision': revision, 'text': text},
      ),
    );
    return PreferenceMutationResult.fromJson(_object(response));
  }

  /// POST /api/library/preferences/{id}/approve?project=…: confirms a pending
  /// proposal with the reviewed wording at its revision.
  Future<PreferenceMutationResult> approvePreference({
    required String project,
    required String id,
    required int revision,
    required String text,
  }) async {
    final response = await _send(
      Request(
        method: 'POST',
        path: '/api/library/preferences/${Uri.encodeComponent(id)}/approve',
        query: {'project': project},
        body: {'revision': revision, 'text': text},
      ),
    );
    return PreferenceMutationResult.fromJson(_object(response));
  }

  /// POST /api/library/preferences/{id}/dismiss?project=…: resolves a pending
  /// proposal as dismissed.
  Future<PreferenceMutationResult> dismissPreference({
    required String project,
    required String id,
    required int revision,
  }) async {
    final response = await _send(
      Request(
        method: 'POST',
        path: '/api/library/preferences/${Uri.encodeComponent(id)}/dismiss',
        query: {'project': project},
        body: {'revision': revision},
      ),
    );
    return PreferenceMutationResult.fromJson(_object(response));
  }

  /// POST /api/library/preferences/{id}/forget?project=…: erases an active
  /// preference's wording and leaves the tombstone.
  Future<PreferenceMutationResult> forgetPreference({
    required String project,
    required String id,
    required int revision,
  }) async {
    final response = await _send(
      Request(
        method: 'POST',
        path: '/api/library/preferences/${Uri.encodeComponent(id)}/forget',
        query: {'project': project},
        body: {'revision': revision},
      ),
    );
    return PreferenceMutationResult.fromJson(_object(response));
  }

  /// POST /api/library/preferences/convert?project=…: creates a separate
  /// pending proposal from an ML-02 suggestion's reviewed lesson.
  Future<PreferenceMutationResult> convertSuggestionToPreference({
    required String project,
    required int suggestionID,
  }) async {
    final response = await _send(
      Request(
        method: 'POST',
        path: '/api/library/preferences/convert',
        query: {'project': project},
        body: {'suggestionId': suggestionID},
      ),
    );
    return PreferenceMutationResult.fromJson(_object(response));
  }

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

  /// GET /api/library/suggestions?project=…: the project's suggestions,
  /// pending first and then resolved history.
  Future<SuggestionsResult> suggestions({required String project}) => _objectOf(
    '/api/library/suggestions',
    SuggestionsResult.fromJson,
    query: {'project': project},
  );

  /// PATCH /api/library/suggestions/{id}?project=…: changes a pending
  /// suggestion's lesson and kind at its revision.
  Future<SuggestionResult> editSuggestion({
    required String project,
    required int id,
    required int revision,
    required String lesson,
    required String kind,
  }) => _objectOf(
    '/api/library/suggestions/$id',
    SuggestionResult.fromJson,
    method: 'PATCH',
    query: {'project': project},
    body: SuggestionEdit(revision: revision, lesson: lesson, kind: kind),
  );

  /// POST /api/library/suggestions/{id}/approve?project=…: applies a
  /// pending suggestion to project memory at its revision.
  Future<SuggestionResult> approveSuggestion({
    required String project,
    required int id,
    required int revision,
  }) => _objectOf(
    '/api/library/suggestions/$id/approve',
    SuggestionResult.fromJson,
    method: 'POST',
    query: {'project': project},
    body: SuggestionDecision(revision: revision),
  );

  /// POST /api/library/suggestions/{id}/dismiss?project=…: resolves a
  /// pending suggestion as dismissed at its revision.
  Future<SuggestionResult> dismissSuggestion({
    required String project,
    required int id,
    required int revision,
  }) => _objectOf(
    '/api/library/suggestions/$id/dismiss',
    SuggestionResult.fromJson,
    method: 'POST',
    query: {'project': project},
    body: SuggestionDecision(revision: revision),
  );

  /// POST /api/library/suggestions/{id}/undo?project=…: undoes an approved
  /// suggestion when its linked memory is unchanged.
  Future<SuggestionResult> undoSuggestion({
    required String project,
    required int id,
  }) => _objectOf(
    '/api/library/suggestions/$id/undo',
    SuggestionResult.fromJson,
    method: 'POST',
    query: {'project': project},
  );

  /// GET /api/library/suggestions/{id}/evidence?project=…
  /// &sourceIndex=…&citationIndex=…: reads one resolved citation for this
  /// client and project; throws on a failed read.
  Future<SuggestionEvidence> suggestionEvidence({
    required String project,
    required int id,
    required int sourceIndex,
    required int citationIndex,
  }) => _objectOf(
    '/api/library/suggestions/$id/evidence',
    SuggestionEvidence.fromJson,
    query: {
      'project': project,
      'sourceIndex': '$sourceIndex',
      'citationIndex': '$citationIndex',
    },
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

  /// GET /api/marshal/access: a project's default layer, or with [sessionId]
  /// (and [workerId]) one session's override and connection state.
  Future<MarshalAccessView> marshalAccess({
    String? projectId,
    String? sessionId,
    String? workerId,
  }) => _objectOf(
    '/api/marshal/access',
    MarshalAccessView.fromJson,
    query: {
      'projectId': ?projectId,
      'sessionId': ?sessionId,
      'workerId': ?workerId,
    },
  );

  /// PUT /api/marshal/access/default: the whole project-default layer plus
  /// the version it was edited from. A 409 carries the layer that won.
  Future<MarshalAccessView> putMarshalAccessDefault(
    PutMarshalAccessDefaultRequest request,
  ) async {
    final response = await _send(
      Request(
        method: 'PUT',
        path: '/api/marshal/access/default',
        body: request,
      ),
    );
    return MarshalAccessView.fromJson(_object(response));
  }

  /// PUT /api/marshal/access/override: one session's (or worker's) override
  /// plus the version it was edited from. A 409 carries the layer that won.
  Future<MarshalAccessView> putMarshalAccessOverride(
    PutMarshalAccessOverrideRequest request,
  ) async {
    final response = await _send(
      Request(
        method: 'PUT',
        path: '/api/marshal/access/override',
        body: request,
      ),
    );
    return MarshalAccessView.fromJson(_object(response));
  }

  /// PUT /api/marshal/access/selection: the project a person chose for an
  /// ambiguous session. An empty projectId clears the choice.
  Future<MarshalAccessView> putMarshalSelection(
    PutMarshalSelectionRequest request,
  ) async {
    final response = await _send(
      Request(
        method: 'PUT',
        path: '/api/marshal/access/selection',
        body: request,
      ),
    );
    return MarshalAccessView.fromJson(_object(response));
  }

  /// GET /api/sessions with `cwd` set to the project root: one project's
  /// sessions.
  Future<List<SessionSummary>> sessions(String cwd) async => (await _objectOf(
    '/api/sessions',
    SessionList.fromJson,
    query: {'cwd': cwd},
  )).sessions;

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

  /// GET /api/models: the user-global config's providers, model slots, custom
  /// agents and caps. Providers are user-global only.
  Future<ModelsConfig> models() =>
      _objectOf('/api/models', ModelsConfig.fromJson);

  /// GET /api/models/similar?model=`<provider>/<model>`: the models of other
  /// providers that may be the same one, best first.
  Future<ModelMatches> similarModels(String model) => _objectOf(
    '/api/models/similar',
    ModelMatches.fromJson,
    query: {'model': model},
  );

  /// POST /api/models/providers: adds one provider profile, its key and its
  /// static request headers in a single write. A duplicate name is a conflict
  /// (409, `code: provider_exists`); the answer names the provider and its
  /// sanitized view, never the key or a header value.
  Future<ProviderCreated> createProvider(ProviderCreate request) => _objectOf(
    '/api/models/providers',
    ProviderCreated.fromJson,
    method: 'POST',
    body: request,
  );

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

  /// PUT /api/models/routing: the slots (default, fast, reviewer, embedding)
  /// in the user's global config.
  Future<void> setRouting(RoutingUpdate update) =>
      _put('/api/models/routing', update);

  /// PUT /api/models/overrides: sends the sparse per-model tuning keyed by
  /// `<provider>/<model>`. A null or zero-value entry removes the override.
  Future<void> setModelOverrides(ModelOverridesUpdate update) =>
      _put('/api/models/overrides', update);

  /// GET /api/models/templates: the agent's provider catalog, the local
  /// servers first. An agent too old to hold the method answers an empty
  /// list, which a client reads as "offer the blank form".
  Future<List<ProviderTemplate>> providerTemplates() =>
      _listOf('/api/models/templates', ProviderTemplate.fromJson);

  /// GET /api/models/providers/{name}/sign-in: where one subscription
  /// provider's sign-in stands. An agent too old to hold the route answers
  /// 501.
  Future<ProviderSignIn> providerSignIn(String name) => _objectOf(
    '/api/models/providers/${Uri.encodeComponent(name)}/sign-in',
    ProviderSignIn.fromJson,
  );

  /// POST /api/models/providers/{name}/sign-in: starts a sign-in and answers
  /// with its code once there is one. Starting one that is waiting answers the
  /// one that is waiting.
  Future<ProviderSignIn> startProviderSignIn(String name) => _objectOf(
    '/api/models/providers/${Uri.encodeComponent(name)}/sign-in',
    ProviderSignIn.fromJson,
    method: 'POST',
  );

  /// DELETE /api/models/providers/{name}/sign-in: cancels a waiting sign-in
  /// and otherwise signs the provider out on this host.
  Future<ProviderSignIn> endProviderSignIn(String name) => _objectOf(
    '/api/models/providers/${Uri.encodeComponent(name)}/sign-in',
    ProviderSignIn.fromJson,
    method: 'DELETE',
  );

  /// POST /api/models/probe: lists the models a provider answers with. A probe
  /// that fails is its answer, not a refusal.
  Future<ProbeResult> probeProvider(String name) => _objectOf(
    '/api/models/probe',
    ProbeResult.fromJson,
    method: 'POST',
    body: ProbeRequest(name: name),
  );

  /// GET /api/models/usage: the plan usage the hosts in scope report. The
  /// session's host answers it; the bridge keeps no cache.
  Future<ProviderUsageAnswer> planUsage() =>
      _objectOf('/api/models/usage', ProviderUsageAnswer.fromJson);

  /// POST /api/models/usage/share: a person's choice about today's share of a
  /// provider's plan. The answer is the held readings with their days.
  Future<ProviderUsageAnswer> chooseProviderShare(
    ProviderShareRequest request,
  ) => _objectOf(
    '/api/models/usage/share',
    ProviderUsageAnswer.fromJson,
    method: 'POST',
    body: request,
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

  /// PUT /api/external-agents/{name}/accounts/{account}: adds or changes one
  /// account. A field left out is left as it was.
  Future<void> setExternalAgentAccount(
    String name,
    String account,
    ExternalAgentAccountUpdate update,
  ) => _put(
    '/api/external-agents/${Uri.encodeComponent(name)}/accounts/'
    '${Uri.encodeComponent(account)}',
    update,
  );

  /// DELETE on the same path: stops offering the account and keeps its folder.
  Future<void> removeExternalAgentAccount(String name, String account) => _send(
    Request(
      method: 'DELETE',
      path:
          '/api/external-agents/${Uri.encodeComponent(name)}/accounts/'
          '${Uri.encodeComponent(account)}',
    ),
  );

  /// PUT /api/external-agents/{name}/owner: whose the agent's own sign-in is.
  Future<void> setExternalAgentOwner(
    String name,
    ExternalAgentOwnerUpdate update,
  ) => _put('/api/external-agents/${Uri.encodeComponent(name)}/owner', update);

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

  /// GET /api/sessions/{id}/stack, naming the tree the caller holds with [etag].
  Future<StackRead> stackRead(
    String sessionId, {
    int subagentId = 0,
    String? etag,
  }) async {
    final response = await _transport.send(
      Request(
        path: '/api/sessions/${Uri.encodeComponent(sessionId)}/stack',
        query: {if (subagentId != 0) 'subagent': '$subagentId'},
        headers: {'If-None-Match': ?etag},
      ),
    );
    if (response.notModified) {
      return StackRead(etag: etag ?? '');
    }
    if (!response.ok) throw bridgeFailure(response.status, response.body);
    return StackRead(
      snapshot: StackSnapshot.fromJson(_object(response)),
      etag: response.headers['etag'] ?? '',
    );
  }

  /// GET /api/sessions/{id}/saved: the stored transcript, which starts nothing.
  Future<SavedTranscript> savedTranscript(String sessionId) => _objectOf(
    '/api/sessions/${Uri.encodeComponent(sessionId)}/saved',
    SavedTranscript.fromJson,
  );

  /// GET /api/sessions/{id}/recall?q=&cursor=: the active project's live
  /// transcripts and archived generations searched for one literal phrase.
  /// [cursor] is a previous answer's `nextCursor`.
  Future<RecallResponse> recall(
    String sessionId, {
    String query = '',
    String? cursor,
  }) => _objectOf(
    '/api/sessions/${Uri.encodeComponent(sessionId)}/recall',
    RecallResponse.fromJson,
    query: {
      'q': query,
      if (cursor != null && cursor.isNotEmpty) 'cursor': cursor,
    },
  );

  /// POST /api/sessions/{id}/recall/context: the matching turn with one
  /// eligible neighbour each side, or five more with [loadMore] ("before" or
  /// "after").
  Future<RecallContextResponse> recallContext(
    String sessionId,
    RecallRef ref, {
    String? loadMore,
  }) => _objectOf(
    '/api/sessions/${Uri.encodeComponent(sessionId)}/recall/context',
    RecallContextResponse.fromJson,
    method: 'POST',
    body: RecallContextRequest(ref: ref, loadMore: loadMore),
  );

  /// POST /api/sessions/{id}/recall/quote: the whole new draft text, the
  /// client's [existingDraft] with the cited turns appended. Quoting never
  /// sends.
  Future<RecallQuoteResponse> recallQuote(
    String sessionId,
    List<RecallRef> refs,
    String existingDraft,
  ) => _objectOf(
    '/api/sessions/${Uri.encodeComponent(sessionId)}/recall/quote',
    RecallQuoteResponse.fromJson,
    method: 'POST',
    body: RecallQuoteRequest(refs: refs, existingDraft: existingDraft),
  );

  /// POST /api/projects/recall: searches this client's host and project for
  /// one literal phrase over its stored history, open or closed. Throws on a
  /// refused scope or a host without the capability.
  Future<RecallResponse> searchProjectRecall({
    required String project,
    required String query,
    String? cursor,
  }) => _objectOf(
    '/api/projects/recall',
    RecallResponse.fromJson,
    method: 'POST',
    body: {
      'project': project,
      'query': query,
      'cursor': ?(cursor == null || cursor.isEmpty ? null : cursor),
    },
  );

  /// POST /api/projects/recall/context: opens one exact project turn by its
  /// canonical ref, or expands the shown range with [edge] and [loadMore]
  /// ("before" or "after"). Throws on a failed or unavailable read.
  Future<RecallContextResponse> projectRecallContext({
    required String project,
    required RecallRef ref,
    RecallRef? edge,
    String? loadMore,
  }) => _objectOf(
    '/api/projects/recall/context',
    RecallContextResponse.fromJson,
    method: 'POST',
    body: {
      'project': project,
      'ref': ref,
      'edge': ?edge,
      'loadMore': ?(loadMore == null || loadMore.isEmpty ? null : loadMore),
    },
  );

  /// POST /api/projects/friction: runs an on-demand harness friction review
  /// over this client's host and project. Throws on a refused scope, an
  /// unsupported host or a failed read.
  Future<FrictionReview> projectFriction({required String project}) =>
      _objectOf(
        '/api/projects/friction',
        FrictionReview.fromJson,
        method: 'POST',
        body: {'project': project},
      );

  /// POST /api/projects/friction/example: opens one verified example from the
  /// exact saved report revision [ref] names, or answers available=false when
  /// the source is confirmed unavailable. Throws on transport failure.
  Future<FrictionExcerpt> projectFrictionExample({
    required String project,
    required FrictionRef ref,
  }) => _objectOf(
    '/api/projects/friction/example',
    FrictionExcerpt.fromJson,
    method: 'POST',
    body: {'project': project, 'ref': ref},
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

  /// POST /api/sessions/{id}/subagents/{subagentId}/steer: delivers one
  /// instruction to a live child of that session.
  ///
  /// The answer is an acceptance, not a consumption: `accepted` means the
  /// child's queue took it, and a child that settles first may never read it.
  /// A lost answer is resent under the same [SubagentSteerRequest.requestID],
  /// which is what makes one instruction one delivery.
  Future<SubagentSteerResult> steerSubagent(
    String sessionId,
    int subagentId,
    SubagentSteerRequest request,
  ) => _objectOf(
    '/api/sessions/${Uri.encodeComponent(sessionId)}/subagents/$subagentId/steer',
    SubagentSteerResult.fromJson,
    method: 'POST',
    body: request,
  );

  /// POST /api/sessions/{id}/subagents/{subagentId}/cancel: asks a live child
  /// to stop. The acknowledgement is not the end: the child's terminal state
  /// arrives as its own completion, so a screen must not read this as
  /// "stopped".
  Future<SubagentCancelResult> cancelSubagent(
    String sessionId,
    int subagentId,
  ) => _objectOf(
    '/api/sessions/${Uri.encodeComponent(sessionId)}/subagents/$subagentId/cancel',
    SubagentCancelResult.fromJson,
    method: 'POST',
  );

  /// POST /api/agents/{id}/budget/override: lets an agent paused at its cap
  /// continue. The override is per agent and lasts until the bridge restarts.
  Future<void> overrideBudget(String agentId) => _post(
    '/api/agents/${Uri.encodeComponent(agentId)}/budget/override',
    null,
  );

  /// POST /api/agents/{id}/hold: the person's hold on one agent (agent control,
  /// decision 6).
  ///
  /// The bridge combines it with each terminal's, and sends `session/hold` only
  /// when the combined answer changes; the answer's `by` names who holds it.
  /// A person's hold lasts until they resume it or the agent's child restarts.
  Future<void> hold(String agentId, {required bool on}) => _post(
    '/api/agents/${Uri.encodeComponent(agentId)}/hold',
    HoldRequest(on: on),
  );

  /// DELETE /api/sessions/{id}: removes the conversation and its history for
  /// good.
  Future<void> deleteSession(String sessionId) async {
    await _send(
      Request(
        method: 'DELETE',
        path: '/api/sessions/${Uri.encodeComponent(sessionId)}',
      ),
    );
  }

  /// GET /api/sessions/{id}/commands: the commands this session offers, with
  /// the ones only a terminal can run already left out by the bridge.
  Future<CommandList> commands(String sessionId) => _objectOf(
    '/api/sessions/${Uri.encodeComponent(sessionId)}/commands',
    CommandList.fromJson,
  );

  /// POST /api/sessions/{id}/commands/{name}: runs one command with [args] and
  /// answers what it produced — text, or a panel of rows.
  ///
  /// A command sent while a turn is running is refused with a 409 whose body
  /// says to wait for the turn to finish, which is an answer rather than a
  /// transport failure.
  Future<CommandResult> runCommand(
    String sessionId,
    String name,
    List<String> args,
  ) => _objectOf(
    '/api/sessions/${Uri.encodeComponent(sessionId)}/commands/'
    '${Uri.encodeComponent(name)}',
    CommandResult.fromJson,
    method: 'POST',
    body: CommandRun(args: args.isEmpty ? null : args),
  );

  /// POST /api/sessions/{id}/prompt carrying [PromptRequest.requestID]: the
  /// bridge records the send under that ID before it acknowledges or
  /// dispatches (contract CapabilitySendReceipts), and answers its receipt.
  ///
  /// The answer is the receipt, or the code that stopped it: a refusal and an
  /// outcome the bridge cannot prove are answers too, not transport failures,
  /// which is what lets the composer tell delivery from uncertainty.
  Future<SendReply> recordPrompt(String sessionId, PromptRequest request) =>
      _recordedSend(
        '/api/sessions/${Uri.encodeComponent(sessionId)}/prompt',
        request,
      );

  /// POST /api/sessions/{id}/steer carrying [SteerRequest.requestID]; see
  /// [recordPrompt].
  Future<SendReply> recordSteer(String sessionId, SteerRequest request) =>
      _recordedSend(
        '/api/sessions/${Uri.encodeComponent(sessionId)}/steer',
        request,
      );

  /// GET /api/sessions/{id}/receipts: what the bridge recorded about one send,
  /// or null when it holds no record of it — a send that never reached
  /// admission, and a daemon older than receipts, look the same and are the
  /// same answer: nothing is outstanding under that ID.
  Future<SendReceipt?> sendReceipt(
    String sessionId,
    SendOperation operation,
    String requestID,
  ) async {
    final response = await _transport.send(
      Request(
        path: '/api/sessions/${Uri.encodeComponent(sessionId)}/receipts',
        query: {'operation': operation.wire, 'requestId': requestID},
      ),
    );
    if (response.status == 404) return null;
    if (!response.ok) throw bridgeFailure(response.status, response.body);
    return SendReceipt.fromJson(_object(response));
  }

  /// Whether this daemon records ordinary sends under their request IDs
  /// (contract CapabilitySendReceipts). Asked once per client: a daemon does
  /// not gain the capability while this app is running, and an older one that
  /// does not list it keeps the behaviour that predates receipts.
  ///
  /// A probe that failed is not an answer: it is forgotten so the next send
  /// asks again, because a daemon that was restarting when it was asked must
  /// not leave every later send without its receipt.
  Future<bool> recordsSends() {
    return _recordsSends ??= _readRecordsSends();
  }

  Future<bool> _readRecordsSends() async {
    try {
      final info = await daemon();
      return info.capabilities?.contains(sendReceiptCapability) ?? false;
    } catch (_) {
      // A daemon that cannot say is not one to promise a safe retry on — but
      // only for this ask: the failure is dropped so a later send probes
      // again rather than keeping receipts off for the client's lifetime.
      _recordsSends = null;
      return false;
    }
  }

  Future<bool>? _recordsSends;

  /// One recorded send's answer: the receipt, and the code that stopped it
  /// where something did.
  Future<SendReply> _recordedSend(String path, Object body) async {
    final response = await _transport.send(
      Request(method: 'POST', path: path, body: body),
    );
    final Object? decoded;
    try {
      decoded = response.body.isEmpty ? null : jsonDecode(response.body);
    } on FormatException catch (error) {
      // A route that answered something that is not JSON proves nothing about
      // the send — a proxy's error page in front of a restarting daemon reads
      // exactly like this — so it is a failure, never a delivery.
      throw BridgeFailure(
        response.status,
        'the bridge answered something that is not JSON: ${error.message}',
      );
    }
    final json = decoded is Map<String, dynamic>
        ? decoded
        : const <String, dynamic>{};
    final receipt = json['receipt'];
    // A submission the daemon deferred rather than started answers with its
    // held status and the record it saved (`web/bridge/intake.go`); nothing
    // else in this answer may be read as queued.
    final held = json['status'] == 'held';
    final pendingID = json['pendingId'];
    final drainID = json['drainId'];
    final answer = SendReply(
      receipt: receipt is Map<String, dynamic>
          ? SendReceipt.fromJson(receipt)
          : null,
      replayed: json['replay'] == true,
      code: json['code'] as String?,
      message:
          json['error'] as String? ??
          'the bridge answered HTTP ${response.status}',
      queuedID: held && pendingID is String && pendingID.isNotEmpty
          ? pendingID
          : null,
      drainID: drainID is String && drainID.isNotEmpty ? drainID : null,
    );
    if (response.status == 401) {
      // Signed out is terminal: it is not this send's outcome.
      throw bridgeFailure(response.status, response.body);
    }
    if (!response.ok && answer.code == null && !answer.queued) {
      // A failure this build cannot read as an answer about the send: a 502
      // from a forward that died, a 404 from an alias repointed at another
      // daemon. It proves nothing about the payload — the daemon may never
      // have seen it — so it is the unknown outcome, never an acceptance, and
      // the draft stays the operator's (SendStanding.unknown).
      return SendReply(
        receipt: answer.receipt,
        replayed: answer.replayed,
        code: sendCodeOutcomeUnknown,
        message: answer.message,
        drainID: answer.drainID,
      );
    }
    return answer;
  }

  /// POST /api/sessions/{id}/cancel: stops the turn.
  Future<void> cancel(String sessionId) =>
      _post('/api/sessions/${Uri.encodeComponent(sessionId)}/cancel', null);

  /// POST /api/sessions/{id}/mode: switches the permission mode.
  Future<void> setMode(String sessionId, ModeRequest request) =>
      _post('/api/sessions/${Uri.encodeComponent(sessionId)}/mode', request);

  /// GET /api/sessions/{id}/agent-options: the model and effort an external
  /// agent offers for this session. Options is empty when the agent has not
  /// said what it offers, and an older daemon answers 404.
  Future<AgentOptions> agentOptions(String sessionId) => _objectOf(
    '/api/sessions/${Uri.encodeComponent(sessionId)}/agent-options',
    AgentOptions.fromJson,
  );

  /// POST /api/sessions/{id}/agent-options: chooses one of the session's
  /// external agent options, and answers the options with the choice made.
  Future<AgentOptions> setAgentOption(
    String sessionId,
    AgentOptionRequest request,
  ) => _objectOf(
    '/api/sessions/${Uri.encodeComponent(sessionId)}/agent-options',
    AgentOptions.fromJson,
    method: 'POST',
    body: request,
  );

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

  /// POST /api/agents/{id}/pause: parks a retained record. Its runtime is
  /// released and its slot freed; the record, its session and its checkout
  /// are kept, so a resume restores that same tree.
  ///
  /// It answers the agent as GET /api/agents reports it, so a caller replaces
  /// its row rather than guessing what the action did. A daemon older than the
  /// route answers 404: [daemonOffersRecoveryControl] is what says it exists.
  Future<AgentStatus> pauseAgent(String agentId) => _objectOf(
    '/api/agents/${Uri.encodeComponent(agentId)}/pause',
    AgentStatus.fromJson,
    method: 'POST',
  );

  /// POST /api/agents/{id}/resume: restores the original record, its session
  /// id and its checkout. It never resends the prompt the record was started
  /// with — that prompt is history, not a request to repeat.
  Future<AgentStatus> resumeAgent(String agentId) => _objectOf(
    '/api/agents/${Uri.encodeComponent(agentId)}/resume',
    AgentStatus.fromJson,
    method: 'POST',
  );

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

  /// GET /api/factory/items?view=summary: the work items a list draws, each as
  /// its summary (contract.FactoryItemSummary), closed work left out. The route
  /// answers `{"items": [...], "total": n}`.
  ///
  /// A summary has the shape of an item with its heavy fields cut down, so each
  /// one is read as a [FactoryItem] whose rounds, plan and journal are the
  /// partial ones a list needs; [hydrateFactorySummary] says what stands in
  /// for what. The store knows these are not full records, and fetches the
  /// whole item with [factoryItem] when one is opened.
  ///
  /// [etag] is the validator of the list the caller last applied. A bridge
  /// that still holds that list answers 304 and the result says
  /// [FactoryItemList.unchanged], with no items: the caller keeps what it has.
  /// A bridge that predates the summary view answers the whole records, which
  /// read the same way.
  ///
  /// [includeClosed] asks for the closed items the bridge archives after a
  /// day, which the default list leaves out (spec D3): the views that show
  /// done or history items ask with it.
  Future<FactoryItemList> factoryItemSummaries({
    String? etag,
    bool includeClosed = false,
  }) async {
    final response = await _transport.send(
      Request(
        path: '/api/factory/items',
        query: {'view': 'summary', if (includeClosed) 'include': 'closed'},
        headers: {'If-None-Match': ?etag},
      ),
    );
    if (response.notModified) {
      return FactoryItemList(
        items: const [],
        etag: etag ?? '',
        unchanged: true,
      );
    }
    if (!response.ok) throw bridgeFailure(response.status, response.body);
    final body = _object(response);
    final decoded = _summaries(body);
    return FactoryItemList(
      items: decoded.items,
      unreadable: decoded.unreadable,
      signals: decoded.signals,
      etag: response.headers['etag'] ?? '',
      closedWorkerIDs: {
        for (final id
            in (body['closedWorkerIds'] as List<dynamic>? ?? const []))
          id as String,
      },
    );
  }

  /// GET /api/factory/items?view=summary&state=closed: one page of closed
  /// items, newest first, for a screen that shows history. [before] is the
  /// cursor the previous page returned; the last page has none.
  Future<FactoryItemPageRead> factoryClosedItems({
    String? before,
    int limit = 50,
  }) async {
    final body = await _objectOf<Map<String, dynamic>>(
      '/api/factory/items',
      (json) => json,
      query: {
        'view': 'summary',
        'state': 'closed',
        'limit': '$limit',
        'before': ?before,
      },
    );
    final decoded = _summaries(body);
    return FactoryItemPageRead(
      items: decoded.items,
      unreadable: decoded.unreadable,
      nextBefore: (body['nextBefore'] as String?) ?? '',
      total: (body['total'] as num?)?.toInt() ?? 0,
    );
  }

  /// Decodes each item of a summary list on its own, carrying the ones this
  /// Studio cannot read beside the readable ones.
  ({
    List<FactoryItem> items,
    List<UnreadableFactoryItem> unreadable,
    Map<String, List<FactorySignalInfo>> signals,
  })
  _summaries(Map<String, dynamic> body) => _decodeFactoryItems(
    body['items'] as List<dynamic>? ?? const [],
    summary: true,
  );

  /// Decodes each item in [values] separately: one record this build cannot
  /// read is one [UnreadableFactoryItem], never a failed list.
  ({
    List<FactoryItem> items,
    List<UnreadableFactoryItem> unreadable,
    Map<String, List<FactorySignalInfo>> signals,
  })
  _decodeFactoryItems(List<dynamic> values, {required bool summary}) {
    final items = <FactoryItem>[];
    final unreadable = <UnreadableFactoryItem>[];
    final signals = <String, List<FactorySignalInfo>>{};
    for (final value in values) {
      if (value is! Map<String, dynamic>) {
        unreadable.add(
          const UnreadableFactoryItem(
            id: '',
            error: 'the item is not a JSON object',
          ),
        );
        continue;
      }
      try {
        final decoded = summary ? hydrateFactorySummary(value) : value;
        items.add(FactoryItem.fromJson(decoded));
        final id = _rawString(value, 'id');
        final raw = value['signals'];
        if (summary && id.isNotEmpty && raw is List<dynamic>) {
          final list = <FactorySignalInfo>[];
          for (final entry in raw) {
            if (entry is! Map<String, dynamic>) continue;
            final kind = entry['kind'];
            final text = entry['text'];
            if (kind is! String || text is! String) continue;
            int whole(String key) => switch (entry[key]) {
              final num n => n.toInt(),
              _ => 0,
            };
            list.add(
              FactorySignalInfo(
                kind: kind,
                text: text,
                warn: entry['severity'] == 'warn',
                role: switch (entry['role']) {
                  final String role => role,
                  _ => '',
                },
                elapsedMinutes: whole('elapsedMinutes'),
                usualMinutes: whole('usualMinutes'),
                reviews: whole('reviews'),
              ),
            );
          }
          if (list.isNotEmpty) signals[id] = List.unmodifiable(list);
        }
      } catch (error) {
        unreadable.add(
          UnreadableFactoryItem(
            id: _rawString(value, 'id'),
            title: _rawString(value, 'title'),
            error: error.toString(),
          ),
        );
      }
    }
    return (
      items: List.unmodifiable(items),
      unreadable: List.unmodifiable(unreadable),
      signals: Map.unmodifiable(signals),
    );
  }

  static String _rawString(Map<String, dynamic> json, String key) {
    final value = json[key];
    return value is String ? value : '';
  }

  /// GET /api/factory/review-stats: per reviewer model review statistics
  /// over a window of [days] days (default 7, at most 30). The route answers
  /// `{"stats": [...]}`.
  Future<List<FactoryReviewStats>> factoryReviewStats({int days = 7}) async {
    final body = await _objectOf<Map<String, dynamic>>(
      '/api/factory/review-stats',
      (json) => json,
      query: {'days': '$days'},
    );
    return [
      for (final entry
          in (body['stats'] as List<dynamic>? ?? const <dynamic>[]))
        FactoryReviewStats.fromJson(entry as Map<String, dynamic>),
    ];
  }

  /// GET /api/factory/items: every work item the bridge holds, whole, in the
  /// order it keeps them. The route answers `{"items": [...]}`. The Studio
  /// reads [factoryItemSummaries] instead; this is the full list an older
  /// client still reads.
  Future<List<FactoryItem>> factoryItems() async {
    final body = await _objectOf<Map<String, dynamic>>(
      '/api/factory/items',
      (json) => json,
    );
    return _decodeFactoryItems(
      body['items'] as List<dynamic>? ?? const [],
      summary: false,
    ).items;
  }

  /// GET /api/factory/statuses: what the bridge derives about each item —
  /// why it stopped, what it continues into, and what its worker and retained
  /// checkout hold (legibility spec D1). The route answers
  /// `{"statuses": {"<itemId>": {...}}}`.
  ///
  /// A bridge that does not serve the route answers 404, which is an older
  /// daemon rather than a failure: the statuses are then empty, and every
  /// surface reads them as "this bridge does not say".
  Future<Map<String, FactoryItemStatus>> factoryStatuses() async {
    final response = await _transport.send(
      const Request(path: '/api/factory/statuses'),
    );
    if (response.status == 404) return const {};
    if (!response.ok) throw bridgeFailure(response.status, response.body);
    final body = FactoryStatuses.fromJson(_object(response));
    return Map.unmodifiable(body.statuses);
  }

  /// GET /api/factory/health: how the factory's own machinery is doing — the
  /// scheduler, the forge's pause, the items that cannot be read, and any new
  /// daemon build waiting to load (legibility spec D8).
  ///
  /// A bridge that does not serve the route answers 404, which is an older
  /// daemon rather than a failure: health is then null, and the Floor says
  /// nothing extra. Any other failure is thrown for the store to keep what it
  /// last read.
  Future<FactoryHealth?> factoryHealth() async {
    final response = await _transport.send(
      const Request(path: '/api/factory/health'),
    );
    if (response.status == 404) return null;
    if (!response.ok) throw bridgeFailure(response.status, response.body);
    return FactoryHealth.fromJson(_object(response));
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

  /// GET /api/factory/items/{id}/pictures: the approved pictures and the
  /// before and after screens the last round left on the work item (pictures
  /// P5). A bridge that does not serve the route answers its mux's plain 404,
  /// which reads as null: an older daemon draws no pictures. The route's own
  /// `unknown factory item` stays a failure, so a vanished item says so and
  /// offers another try instead of reading as "no pictures".
  Future<FactoryPictures?> factoryItemPictures(String id) async {
    late final Response response;
    try {
      response = await _transport.send(
        Request(path: '/api/factory/items/${Uri.encodeComponent(id)}/pictures'),
      );
    } on BridgeFailure catch (failure) {
      if (failure.status != 404 || failure.message == _unknownFactoryItem) {
        rethrow;
      }
      return null;
    }
    if (response.status == 404) {
      final failure = bridgeFailure(404, response.body);
      if (failure.message == _unknownFactoryItem) throw failure;
      return null;
    }
    if (!response.ok) throw bridgeFailure(response.status, response.body);
    return FactoryPictures.fromJson(_object(response));
  }

  /// GET /api/factory/items/{id}/second-look: what quick decisions said about
  /// the item's latest review (spec O5). A bridge that does not serve the
  /// route answers its mux's plain 404, which reads as null; the route's own
  /// `unknown factory item` stays a failure, as [factoryItemPictures] does.
  Future<FactorySecondLook?> factorySecondLook(String id) async {
    late final Response response;
    try {
      response = await _transport.send(
        Request(
          path: '/api/factory/items/${Uri.encodeComponent(id)}/second-look',
        ),
      );
    } on BridgeFailure catch (failure) {
      if (failure.status != 404 || failure.message == _unknownFactoryItem) {
        rethrow;
      }
      return null;
    }
    if (response.status == 404) {
      final failure = bridgeFailure(404, response.body);
      if (failure.message == _unknownFactoryItem) throw failure;
      return null;
    }
    if (!response.ok) throw bridgeFailure(response.status, response.body);
    return FactorySecondLook.fromJson(_object(response));
  }

  /// GET /api/factory/items/{id}/pictures/{sha}: one picture's bytes, only for
  /// a digest the item names. The transport carries binary bodies latin1-decoded
  /// so they survive the String the contract uses.
  Future<Uint8List> factoryItemPicture(String id, String sha) async {
    final response = await _send(
      Request(
        path:
            '/api/factory/items/${Uri.encodeComponent(id)}/pictures/${Uri.encodeComponent(sha)}',
      ),
    );
    return Uint8List.fromList(latin1.encode(response.body));
  }

  /// GET /api/factory/items/{id}/status: what the bridge derives about this
  /// one item — why it stopped, what it continues into, and what its worker
  /// and retained checkout hold (fast statuses spec D1). The route answers the
  /// single `FactoryItemStatus` the full statuses read carries for that item,
  /// computed by the same function, so the two can never disagree.
  ///
  /// It is read instead of [factoryStatuses] after an item changes: one item's
  /// derivation takes a moment where every item's takes tens of seconds on a
  /// busy factory, and the Floor's row moves to its new section on what it
  /// says.
  ///
  /// Two different answers arrive as 404, and they are not the same thing. A
  /// bridge that predates the route has no handler, so its mux answers plain
  /// `404 page not found`; anything but the item word below says
  /// [FactoryItemStatusRead.routeMissing] and the caller reads
  /// [factoryStatuses] instead. (The current bridge answers `factory status is
  /// not available` when its transport cannot derive statuses at all, which
  /// lands in the same place.) An item with no status line — a discarded draft
  /// never ran, so there is no step, worker or checkout to describe — answers
  /// `unknown factory item`: a null status from a bridge that does serve the
  /// route, which no fallback is owed for.
  Future<FactoryItemStatusRead> factoryItemStatus(String id) async {
    late final Response response;
    try {
      response = await _transport.send(
        Request(path: '/api/factory/items/${Uri.encodeComponent(id)}/status'),
      );
    } on BridgeFailure catch (failure) {
      if (failure.status != 404) rethrow;
      return _noItemStatus(failure.message);
    }
    if (response.status == 404) {
      return _noItemStatus(bridgeFailure(404, response.body).message);
    }
    if (!response.ok) throw bridgeFailure(response.status, response.body);
    return FactoryItemStatusRead(
      status: FactoryItemStatus.fromJson(_object(response)),
    );
  }

  /// A 404 from the one-item status route. The route names an item that has no
  /// status line; anything else is a bridge that does not serve it (fast
  /// statuses spec D2).
  static FactoryItemStatusRead _noItemStatus(String message) =>
      message == _unknownFactoryItem
      ? const FactoryItemStatusRead()
      : const FactoryItemStatusRead(routeMissing: true);

  /// What the item routes say for an id the bridge does not hold, or holds
  /// with no such record. It is a word to read, never a reason to guess.
  static const _unknownFactoryItem = 'unknown factory item';

  /// GET /api/factory/items/{id}/timeline?since=…: the item's spans of work
  /// and waiting in the requested window. [since] is sent as RFC 3339 UTC.
  ///
  /// The timeline route names an unknown item with `unknown factory item`,
  /// which remains a 404 failure just as [factoryItem]'s missing item is. Any
  /// other 404 is a daemon that predates the route: it answers an empty
  /// timeline, with empty window stamps to say that the bridge served none.
  Future<FactoryTimeline> factoryTimeline(String id, {DateTime? since}) async {
    late final Response response;
    try {
      response = await _transport.send(
        Request(
          path: '/api/factory/items/${Uri.encodeComponent(id)}/timeline',
          query: {'since': ?since?.toUtc().toIso8601String()},
        ),
      );
    } on BridgeFailure catch (failure) {
      if (failure.status != 404 || failure.message == _unknownFactoryItem) {
        rethrow;
      }
      return _unavailableFactoryTimeline(id);
    }
    if (response.status == 404) {
      final failure = bridgeFailure(response.status, response.body);
      if (failure.message == _unknownFactoryItem) throw failure;
      return _unavailableFactoryTimeline(id);
    }
    if (!response.ok) throw bridgeFailure(response.status, response.body);
    return FactoryTimeline.fromJson(_object(response));
  }

  static FactoryTimeline _unavailableFactoryTimeline(String id) =>
      FactoryTimeline(
        itemID: id,
        since: '',
        until: '',
        spans: const [],
        totals: const {},
      );

  /// GET /api/factory/items/{id}/overview: what a work item is for, what is
  /// happening now and how far it has got, in the daemon's words.
  ///
  /// A daemon older than the route answers its mux's plain 404, which reads as
  /// null: the page then draws from the item's record alone.
  Future<FactoryItemOverview?> factoryItemOverview(String id) async {
    late final Response response;
    try {
      response = await _transport.send(
        Request(path: '/api/factory/items/${Uri.encodeComponent(id)}/overview'),
      );
    } on BridgeFailure catch (failure) {
      if (failure.status != 404 || failure.message == _unknownFactoryItem) {
        rethrow;
      }
      return null;
    }
    if (response.status == 404) {
      final failure = bridgeFailure(404, response.body);
      if (failure.message == _unknownFactoryItem) throw failure;
      return null;
    }
    if (!response.ok) throw bridgeFailure(response.status, response.body);
    return FactoryItemOverview.fromJson(_object(response));
  }

  /// GET /api/factory/items/{id}/plan-check: the names the item's plan uses
  /// that its target branch does not have. A daemon older than the route
  /// answers its mux's plain 404, which reads as null.
  Future<FactoryPlanCheck?> factoryPlanCheck(String id) async {
    try {
      return await _objectOf(
        '/api/factory/items/${Uri.encodeComponent(id)}/plan-check',
        FactoryPlanCheck.fromJson,
      );
    } on BridgeFailure catch (failure) {
      if (failure.status != 404 || failure.message == _unknownFactoryItem) {
        rethrow;
      }
      return null;
    }
  }

  /// GET /api/factory/items/{id}/usage: the item's measured cost, token,
  /// request and duration totals by phase and outcome, plus the journal's CI
  /// wait, pre-push time and repair causes.
  ///
  /// An unknown item stays the 404 failure [factoryItem] gives it. Any other
  /// 404 is a bridge that predates the route (an old host): null answers, so
  /// the screen says the host does not report usage rather than drawing a zero
  /// cost for spend it never measured.
  Future<FactoryItemUsage?> factoryItemUsage(String id) async {
    late final Response response;
    try {
      response = await _transport.send(
        Request(path: '/api/factory/items/${Uri.encodeComponent(id)}/usage'),
      );
    } on BridgeFailure catch (failure) {
      if (failure.status != 404 || failure.message == _unknownFactoryItem) {
        rethrow;
      }
      return null;
    }
    if (response.status == 404) {
      final failure = bridgeFailure(404, response.body);
      if (failure.message == _unknownFactoryItem) throw failure;
      return null;
    }
    if (!response.ok) throw bridgeFailure(response.status, response.body);
    return FactoryItemUsage.fromJson(_object(response));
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

  /// GET /api/factory/items/{id}/merge-stack: what pressing *Merge stack* on
  /// this item covers, in merge order, and what blocks it.
  Future<FactoryStackPreview> factoryStackPreview(String id) => _objectOf(
    '/api/factory/items/${Uri.encodeComponent(id)}/merge-stack',
    FactoryStackPreview.fromJson,
  );

  /// POST /api/factory/merge-stack: one approval to merge the named items in
  /// order. The answer carries the items as the approval left them.
  Future<FactoryStackMergeAnswer> mergeFactoryStack(
    FactoryStackMergeRequest request,
  ) => _objectOf(
    '/api/factory/merge-stack',
    FactoryStackMergeAnswer.fromJson,
    method: 'POST',
    body: request,
  );

  /// POST /api/factory/merge-stack/{id}/stop: ends the approval for every item
  /// whose merge has not been sent. The answer carries the items as they are
  /// now.
  Future<FactoryStackMergeAnswer> stopFactoryStack(String id) => _objectOf(
    '/api/factory/merge-stack/${Uri.encodeComponent(id)}/stop',
    FactoryStackMergeAnswer.fromJson,
    method: 'POST',
  );

  /// POST /api/factory/discard: ends a set of drafts in one all-or-nothing
  /// request (factory-authoring 1 §4.1). The answer carries the items in the
  /// state the discard left them, in the request's order.
  ///
  /// A refusal answers 409 naming the item that blocked it, so a surface can
  /// say which draft to drop or include instead.
  Future<List<FactoryItem>> factoryDiscard(
    FactoryDiscardRequest request,
  ) async {
    final body = await _objectOf<Map<String, dynamic>>(
      '/api/factory/discard',
      (json) => json,
      method: 'POST',
      body: request,
    );
    return FactoryDiscardResult.fromJson(body).items;
  }

  /// POST /api/factory/priority: moves a set of work items into one priority
  /// tier in one all-or-nothing request (factory queue priority D5). The answer
  /// carries the items in the state the move left them, in the request's
  /// order.
  ///
  /// A refusal answers 409 naming the item that blocked it — a stale version,
  /// a terminal state, or a tier below an inherited floor — so a surface can
  /// say what to fix instead.
  Future<FactorySetPriorityResult> factorySetPriority(
    FactorySetPriorityRequest request,
  ) async {
    final body = await _objectOf<Map<String, dynamic>>(
      '/api/factory/priority',
      (json) => json,
      method: 'POST',
      body: request,
    );
    return FactorySetPriorityResult.fromJson(body);
  }

  /// POST /api/factory/items/{id}/sources/refresh: re-reads the files the draft
  /// records, at the refs they recorded, and replaces the text where one moved
  /// (factory-authoring 4 D2). Nothing but the request id and the version is
  /// sent — the draft itself says which files it was built from.
  ///
  /// The answer carries the draft as the refresh left it and one entry per field
  /// that moved, so a screen can say what changed. An empty `refreshed` list
  /// means every file still held what the draft recorded, and in that case the
  /// bridge wrote nothing.
  Future<FactorySourcesRefreshResult> factoryRefreshSources(
    String id,
    FactorySourcesRefreshRequest request,
  ) async {
    final body = await _objectOf<Map<String, dynamic>>(
      '/api/factory/items/${Uri.encodeComponent(id)}/sources/refresh',
      (json) => json,
      method: 'POST',
      body: request,
    );
    return FactorySourcesRefreshResult.fromJson(body);
  }

  /// POST /api/factory/routes: re-point the named model routes on every
  /// in-flight item the request's filters reach. The answer is one entry per
  /// in-scope item, so a refused item is retried on its own.
  ///
  /// Only the roles the request names change: an absent role keeps the route
  /// the item's approval holds, which is why nothing here fills one in.
  Future<FactoryRouteChangeResult> factoryRoutes(
    FactoryRouteChangeRequest request,
  ) => _objectOf(
    '/api/factory/routes',
    FactoryRouteChangeResult.fromJson,
    method: 'POST',
    body: request,
  );

  /// GET /api/factory/host-settings: the host's factory settings — how many
  /// work items it runs at once — with the host's agent-slot limit, the lanes
  /// actually in use and the ETag naming the stored bytes.
  Future<FactoryHostSettingsState> factoryHostSettings() => _objectOf(
    '/api/factory/host-settings',
    FactoryHostSettingsState.fromJson,
  );

  /// GET /api/factory/hosts/capacity: each host's last capacity report the
  /// home holds, in the order placement reads the hosts — the free slots, disk
  /// above its floor and memory the Floor's group says of it (multi-host
  /// factory design H9). A host that never answered is absent, never a host
  /// with no room.
  Future<List<FactoryHostCapacity>> factoryHostCapacities() async {
    final body = await _objectOf<Map<String, dynamic>>(
      '/api/factory/hosts/capacity',
      (json) => json,
    );
    final raw = body['hosts'];
    if (raw is! List) return const <FactoryHostCapacity>[];
    return [
      for (final value in raw)
        if (value is Map<String, dynamic>)
          FactoryHostCapacity.fromJson(value)
        else if (value is Map)
          FactoryHostCapacity.fromJson(Map<String, dynamic>.from(value)),
    ];
  }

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

  /// POST /api/factory/pause: halts the host's factory. No new step is
  /// prepared into dispatch while it is set, work already in flight settles
  /// normally, and only a person resumes it. It answers the settings state a
  /// GET would, with the pause recorded in it.
  ///
  /// It takes no `If-Match`: a pause is a decision rather than an edit of a
  /// record a client read first, so last writer wins.
  Future<FactoryHostSettingsState> pauseFactory({
    String reason = '',
    String by = '',
  }) async {
    final response = await _send(
      Request(
        method: 'POST',
        path: '/api/factory/pause',
        body: {'reason': reason, 'by': by},
      ),
    );
    return FactoryHostSettingsState.fromJson(_object(response));
  }

  /// POST /api/factory/resume: ends the host's pause, and answers the settings
  /// state a GET would.
  Future<FactoryHostSettingsState> resumeFactory({String reason = ''}) async {
    final response = await _send(
      Request(
        method: 'POST',
        path: '/api/factory/resume',
        body: {'reason': reason},
      ),
    );
    return FactoryHostSettingsState.fromJson(_object(response));
  }

  /// GET /api/factory/queue: the host's queue as the scheduler derives it —
  /// how many lanes it runs, how many an item holds now, the claim order, and
  /// one entry per item the controller owns, in rank order, saying whether it
  /// holds a lane and why it is waiting (queue spec §7.1).
  ///
  /// The claim order is a newer answer than the rest: an older daemon omits
  /// `next` (and `free`), so the read keeps whether the bridge served it rather
  /// than mistaking the absence for an empty order (factory queue page D1).
  Future<FactoryQueueRead> factoryQueue() async {
    final body = await _objectOf<Map<String, dynamic>>(
      '/api/factory/queue',
      (json) => json,
    );
    final next = body['next'];
    final nextKnown = next is List;
    final normalized = Map<String, dynamic>.from(body);
    if (!nextKnown) normalized['next'] = const <Object?>[];
    // A pause is newer than the queue itself: an older daemon omits it and has
    // no pause to report.
    if (body['paused'] is! bool) normalized['paused'] = false;
    if (body['free'] is! num) {
      final lanes = (body['lanes'] as num?)?.toInt() ?? 0;
      final held = (body['held'] as num?)?.toInt() ?? 0;
      final free = lanes - held;
      normalized['free'] = free < 0 ? 0 : free;
    }
    return FactoryQueueRead(
      status: FactoryQueueStatus.fromJson(normalized),
      nextKnown: nextKnown,
    );
  }

  /// GET /api/factory/items/{id}/progress: which plan tasks the item's
  /// implementer has committed, read from its retained checkout. The bridge
  /// answers `known: false` when it cannot read them, and a Studio then says
  /// the progress is unknown.
  Future<FactoryWorkerProgress> factoryWorkerProgress(String id) => _objectOf(
    '/api/factory/items/${Uri.encodeComponent(id)}/progress',
    FactoryWorkerProgress.fromJson,
  );

  /// GET /api/factory/workers/{agentId}/transcript: a factory worker's
  /// transcript read without a runtime. A parked worker answers its stored
  /// transcript, marked `parked`; a worker with a running agent answers `live`
  /// and is read through its session; one with no readable history answers
  /// `unavailable` and says why. The read starts and resumes nothing.
  Future<FactoryWorkerTranscript> factoryWorkerTranscript(String agentId) =>
      _objectOf(
        '/api/factory/workers/${Uri.encodeComponent(agentId)}/transcript',
        FactoryWorkerTranscript.fromJson,
      );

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

  /// GET /api/factory/backlog?kind=written: what a person or an agent wrote.
  /// A daemon older than the parameter answers every entry, so a caller still
  /// looks at each entry's source.
  Future<List<BacklogEntry>> writtenBacklog(String projectRoot) async => [
    for (final entry in await _listIn(
      '/api/factory/backlog',
      'entries',
      BacklogEntry.fromJson,
      query: {'project': projectRoot, 'kind': 'written'},
    ))
      if (entry.source.kind != 'factory') entry,
  ];

  /// GET /api/factory/backlog/{id}: one entry as stored now.
  Future<BacklogEntry> backlogEntry(String id) async {
    final body = await _objectOf<Map<String, dynamic>>(
      '/api/factory/backlog/${Uri.encodeComponent(id)}',
      (json) => json,
    );
    return BacklogEntry.fromJson(body['entry'] as Map<String, dynamic>);
  }

  /// GET /api/factory/backlog/notes: one page of a project's review notes,
  /// with every area's count. Notes that say the same about a file are one
  /// row. [byFile] keeps each file's rows together and counts them.
  Future<BacklogNotes> backlogNotes(
    String projectRoot, {
    String? area,
    String? path,
    String? severity,
    String? text,
    String? after,
    int? limit,
    bool byFile = false,
  }) => _objectOf(
    '/api/factory/backlog/notes',
    BacklogNotes.fromJson,
    query: {
      'project': projectRoot,
      'collapse': '1',
      'area': ?area,
      'path': ?path,
      'severity': ?severity,
      'q': ?text,
      'after': ?after,
      if (limit != null) 'limit': '$limit',
      if (byFile) 'group': 'file',
    },
  );

  /// POST /api/factory/backlog/notes/close: drops up to 500 review notes for
  /// one reason, and answers which it left alone.
  Future<BacklogNotesClosed> closeBacklogNotes(BacklogNotesClose close) =>
      _objectOf(
        '/api/factory/backlog/notes/close',
        BacklogNotesClosed.fromJson,
        method: 'POST',
        body: close,
      );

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

  /// GET /api/factory/defaults?projectRoot=…: what a draft inherits in one
  /// project, including the host's verification profiles a criterion may
  /// select from. Nothing here carries an executable, command or project path.
  Future<FactoryDefaultsView> factoryDefaults(String projectRoot) => _objectOf(
    '/api/factory/defaults',
    FactoryDefaultsView.fromJson,
    query: {'projectRoot': projectRoot},
  );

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
  ///
  /// The host's safe OCR profile choices ride a settings read and are never
  /// stored, so the document sent is the stored settings alone: a write never
  /// echoes them back (factory OCR D2).
  Future<ProjectSettingsVersion> putProjectSettings(
    String root,
    ProjectSettings settings, {
    String? etag,
  }) => _settingsOf(
    '/api/projects/settings',
    method: 'PUT',
    query: {'root': root},
    body: settings.toJson()..remove('ocrProfiles'),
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

  /// GET /api/repos/{id}/factory-capabilities: what the repository's forge can
  /// do for the factory, with the reason a missing operation is missing. A
  /// forge that could not be asked answers with `error` set, not a failure.
  Future<ForgeCapabilities> forgeCapabilities(String repoID) => _objectOf(
    '/api/repos/${Uri.encodeComponent(repoID)}/factory-capabilities',
    ForgeCapabilities.fromJson,
  );

  /// GET /api/repos/{id}/status-contexts: the commit status contexts the
  /// branch's recent commits carry, for the expected-checks editor. No branch
  /// asks for the repository's own.
  Future<CommitStatusContexts> statusContexts(
    String repoID, {
    String? branch,
  }) => _objectOf(
    '/api/repos/${Uri.encodeComponent(repoID)}/status-contexts',
    CommitStatusContexts.fromJson,
    query: {if (branch != null && branch.isNotEmpty) 'branch': branch},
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

  /// GET /api/coordinator/peers/grants: the grants this daemon's owner has
  /// issued to origins — per origin and project, whether factory work is
  /// granted among the authorities (multi-host factory design H4, H9). The
  /// credentials are never served: only their hashes are.
  Future<CoordinatorPeerGrantList> coordinatorPeerGrants() => _objectOf(
    '/api/coordinator/peers/grants',
    CoordinatorPeerGrantList.fromJson,
  );

  /// POST /api/coordinator/peers/grants: grants one origin authority over
  /// one project on this daemon, with the authorities the request carries.
  /// The credential is shown once and the answer is never read back from a
  /// list.
  Future<CoordinatorPeerGrantIssued> issueCoordinatorPeerGrant(
    CoordinatorPeerGrantRequest request,
  ) => _objectOf(
    '/api/coordinator/peers/grants',
    CoordinatorPeerGrantIssued.fromJson,
    method: 'POST',
    body: request,
  );

  /// DELETE /api/coordinator/peers/grants/{id}: revokes one grant. Revoking
  /// stops the origin's new work and stops its running factory workers on
  /// this daemon (multi-host factory design H4, decision 5).
  Future<CoordinatorPeerGrant> revokeCoordinatorPeerGrant(String id) =>
      _objectOf(
        '/api/coordinator/peers/grants/${Uri.encodeComponent(id)}',
        CoordinatorPeerGrant.fromJson,
        method: 'DELETE',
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

  // The always-on Marshal (docs/marshal-always-on). A daemon older than these
  // routes answers 404, which the page reads as "this daemon can't run Marshal
  // yet" rather than as an error.

  /// GET /api/marshal/home: this host's one Marshal conversation, and whether
  /// an agent is behind it.
  Future<MarshalHome> marshalHome() =>
      _objectOf('/api/marshal/home', MarshalHome.fromJson);

  /// GET /api/marshal/watch: what Marshal is watching, asking and has done.
  Future<MarshalWatch> marshalWatch() =>
      _objectOf('/api/marshal/watch', MarshalWatch.fromJson);

  /// POST /api/marshal/decisions/{id}/answer: presses one of a decision's
  /// options, as the person who is signed in.
  Future<void> answerMarshalDecision(
    String decisionId,
    MarshalAnswerRequest request,
  ) => _post(
    '/api/marshal/decisions/${Uri.encodeComponent(decisionId)}/answer',
    request,
  );

  /// POST /api/marshal/watching: pauses the watch, or resumes it.
  Future<void> setMarshalWatching(MarshalWatchingRequest request) =>
      _post('/api/marshal/watching', request);

  /// POST /api/marshal/commitments/{id}/drop: stops watching one commitment.
  Future<void> dropMarshalCommitment(String id) =>
      _post('/api/marshal/commitments/${Uri.encodeComponent(id)}/drop', null);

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

  /// POST /api/factory/working-drafts/{id}/convert: turn one exact reviewed
  /// version of a draft into one ordinary factory draft.
  ///
  /// A request that names no `factoryRequest` accepts the bridge's own reading
  /// of the stored content, which is what this client sends: the review on
  /// screen is the draft the bridge just saved. The settings version is the one
  /// the review displayed, so a project whose defaults moved is refused rather
  /// than converted against values nobody looked at.
  Future<WorkingDraftConversion> convertWorkingDraft(
    String id,
    WorkingDraftConvertRequest request,
  ) async {
    final answer = await _objectOf<Map<String, dynamic>>(
      '/api/factory/working-drafts/${Uri.encodeComponent(id)}/convert',
      (json) => json,
      method: 'POST',
      body: request,
    );
    return WorkingDraftConversion.fromJson(answer);
  }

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

  // The operator's own state (remote Studio, plan 3 task 2). Ordinary composer
  // drafts, the asks the operator dismissed and where they were working last,
  // kept on the daemon so a second device reaching it sees the same text. It is
  // private operator data: a draft is only ever ordinary typing, never a
  // secret, and once a send has a receipt the bridge stores no second copy.

  /// GET /api/operator/state?daemon=: everything the daemon keeps for this
  /// operator, which is what a fresh device opens with.
  Future<OperatorState> operatorState(String daemon) => _objectOf(
    '/api/operator/state',
    OperatorState.fromJson,
    query: {'daemon': daemon},
  );

  /// PUT /api/operator/drafts: save one composer draft, conditionally on the
  /// revision the editor read.
  ///
  /// [OperatorDraftSaveRequest.sentRequestID] names the send this text was
  /// already posted under: when the bridge holds its receipt the words are not
  /// stored again, and the answer's `sent` flag says so.
  Future<OperatorDraftAnswer> saveOperatorDraft(
    OperatorDraftSaveRequest request,
  ) => _operatorAnswer('/api/operator/drafts', method: 'PUT', body: request);

  /// DELETE /api/operator/drafts: record a tombstone, conditionally on the
  /// revision the editor read.
  Future<OperatorDraftAnswer> deleteOperatorDraft(
    OperatorDraftDeleteRequest request,
  ) => _operatorAnswer('/api/operator/drafts', method: 'DELETE', body: request);

  /// PUT /api/operator/dismissals: close one ask occurrence, or undo one.
  Future<OperatorDismissal> dismissOperatorAsk(
    OperatorDismissalSaveRequest request,
  ) async {
    final answer = await _objectOf<Map<String, dynamic>>(
      '/api/operator/dismissals',
      (json) => json,
      method: 'PUT',
      body: request,
    );
    return OperatorDismissal.fromJson(
      answer['dismissal'] as Map<String, dynamic>,
    );
  }

  /// PUT /api/operator/destinations: remember where the operator just opened
  /// work, answering the bounded list that daemon now holds.
  Future<List<OperatorDestination>> rememberOperatorDestination(
    OperatorDestinationSaveRequest request, {
    required String requestID,
  }) async {
    final answer = await _objectOf<Map<String, dynamic>>(
      '/api/operator/destinations',
      (json) => json,
      query: {'requestId': requestID},
      method: 'PUT',
      body: request,
    );
    return List.unmodifiable([
      for (final value
          in (answer['destinations'] as List<dynamic>? ?? const []))
        OperatorDestination.fromJson(value as Map<String, dynamic>),
    ]);
  }

  /// The `{"draft": …, "sent": …}` envelope a draft write answers with.
  Future<OperatorDraftAnswer> _operatorAnswer(
    String path, {
    required String method,
    required Object body,
  }) async {
    final answer = await _objectOf<Map<String, dynamic>>(
      path,
      (json) => json,
      method: method,
      body: body,
    );
    return OperatorDraftAnswer(
      draft: OperatorDraft.fromJson(answer['draft'] as Map<String, dynamic>),
      sent: answer['sent'] == true,
    );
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

/// What GET /api/factory/queue answered, and whether the bridge served the
/// claim order beside the entries.
///
/// An older daemon omits `next`; [nextKnown] is false then, so a screen leaves
/// Up next out rather than guessing an order the scheduler never sent (factory
/// queue page D1).
class FactoryQueueRead {
  const FactoryQueueRead({required this.status, required this.nextKnown});

  final FactoryQueueStatus status;
  final bool nextKnown;
}

/// What GET /api/factory/items/{id}/status answered (fast statuses spec D2):
/// one item's derived status, an item that has none, or a bridge that does not
/// serve the route at all.
///
/// The last two are both a 404 and mean opposite things — "this item has no
/// status line" against "this bridge says nothing about any single item" — so
/// they are told apart here rather than in every caller.
class FactoryItemStatusRead {
  const FactoryItemStatusRead({this.status, this.routeMissing = false});

  /// The status the bridge derived for the item, or null when it has none: a
  /// discarded draft never ran, so there is no step, worker or checkout to
  /// describe, and the full statuses read omits it too.
  final FactoryItemStatus? status;

  /// The bridge does not serve the one-item route: an older daemon, whose
  /// statuses can only be read all at once.
  final bool routeMissing;
}

/// What GET /api/audit answered: one page of the log, or a daemon that does not
/// serve the route at all.
///
/// The second is an older bridge, and it means "this host keeps no audit log
/// yet" rather than "the read failed" — so it is told apart here, once, rather
/// than in every caller (who-did-what D5).
class AuditLogPage {
  const AuditLogPage({this.page, this.routeMissing = false});

  /// The page the bridge answered, or null when it serves no such route.
  final AuditPage? page;

  /// The bridge does not serve GET /api/audit: an older daemon, which keeps no
  /// audit log yet.
  final bool routeMissing;
}

/// The capability a daemon advertises when it records an ordinary send under
/// its request ID and answers a receipt for it (contract
/// `CapabilitySendReceipts`).
const sendReceiptCapability = 'sendReceipts';

/// The capability a daemon advertises when it records a durable restart
/// request and reports it in its status (contract
/// `CapabilityDurableRestartDrain`).
const durableRestartDrainCapability = 'durableRestartDrain';

/// The capability a host opts into when a Studio may start and withdraw its
/// drains (contract `CapabilityStudioDrainControl`). A host without it reports
/// its status read-only, and the operator runs the CLI there instead.
const studioDrainControlCapability = 'studioDrainControl';

/// What one update route answered: the host's drain status after the request,
/// and the refusal's words when it made none.
///
/// The answer is the status, never a promise: a client shows where the
/// operation stands from [drain], and reads again after an answer it cannot
/// confirm (a lost response, a refusal, a conflict).
class DrainReply {
  const DrainReply({this.drain, this.error});

  /// The host's status after the request, or null when it answered none.
  final DrainStatus? drain;

  /// Why the host did not do it, in its own words, or empty.
  final String? error;

  /// Whether the host refused the request.
  bool get refused => (error ?? '').isNotEmpty;
}

/// The codes a send that carried a request ID is refused with. They name what
/// happened to the payload, so a caller can tell a definite non-send from an
/// outcome nobody can prove without parsing prose.
const sendCodeRequestConflict = 'send_request_conflict';
const sendCodeTurnInFlight = 'turn_in_flight';
const sendCodeRefused = 'send_refused';
const sendCodeOutcomeUnknown = 'send_outcome_unknown';
const sendCodeNoReceipt = 'no_send_receipt';

/// Only the account's owner may send here: nothing was admitted.
const sendCodeAccountOwner = 'account_owner';

/// The code a daemon that is updating answers an independent send with: the
/// work was deferred before its first side effect, so nothing was started and
/// nothing was recorded (`web/bridge/intake.go`'s intakeCodeDraining, which is
/// `internal/acpwire`'s CodeDraining on the owner's own wire).
///
/// It is a refusal, not a queue: the text is still the caller's, and the same
/// request succeeds once the update finishes.
const sendCodeDraining = 'daemon_draining';

/// One recorded send's answer: the receipt the bridge holds for it, and the
/// code that stopped it where something did.
///
/// A refusal, a conflict and an unproved outcome are answers rather than
/// errors: [receipt] says what the bridge recorded, and [code] says which of
/// them this was. A send with no receipt and no code was accepted by a bridge
/// that keeps no receipts (an older daemon), which is the behaviour that
/// predates them.
class SendReply {
  const SendReply({
    this.receipt,
    this.replayed = false,
    this.code,
    this.message = '',
    this.queuedID,
    this.drainID,
  });

  /// What the bridge recorded about this send, when it answered with one.
  final SendReceipt? receipt;

  /// Whether this answer replayed a receipt already held: the send was not
  /// dispatched a second time.
  final bool replayed;

  /// The refusal's code — one of the `sendCode…` constants — or null when the
  /// send was accepted.
  final String? code;

  /// The bridge's own words for a refusal, or the status it answered with.
  final String message;

  /// The daemon's durable record of a submission it deferred rather than
  /// started — a persisted entry in its intake journal, answered with the
  /// `held` status (`web/bridge/intake.go`) — or null when nothing was kept.
  ///
  /// This is the one answer that may be shown to a person as queued: a
  /// refusal, a lost answer and a timeout all prove nothing was recorded.
  final String? queuedID;

  /// The drain that deferred this send, when the daemon named one.
  final String? drainID;

  /// Whether the send was admitted: nothing refuses it, and a receipt either
  /// says how far it got or the daemon keeps none.
  bool get accepted => code == null;

  /// Whether the bridge cannot prove what became of it: the one case a retry
  /// must not resolve by resending the text under the same ID.
  bool get outcomeUnknown => code == sendCodeOutcomeUnknown;

  /// Whether a drain deferred an independent send before its first side
  /// effect: nothing was started and nothing was recorded, so the text is
  /// still the caller's.
  bool get draining => code == sendCodeDraining;

  /// Whether the daemon durably recorded the work under [queuedID].
  bool get queued => queuedID != null;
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

/// One operator draft write's answer: the stored draft, and whether the daemon
/// recognised the text as a send it already holds a receipt for.
///
/// `sent` is the answer that keeps a prompt out of the store twice. A client
/// that reads it clears its local edit, because the words belong to the agent
/// now rather than to the composer (remote Studio plan 3 task 2).
class OperatorDraftAnswer {
  const OperatorDraftAnswer({required this.draft, required this.sent});

  final OperatorDraft draft;
  final bool sent;

  @override
  String toString() => 'OperatorDraftAnswer(${draft.revision}, sent: $sent)';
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
