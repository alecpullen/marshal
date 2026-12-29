import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/event_stream.dart';
import 'package:marshal_app/src/client/transport.dart';

import 'client_calls.dart';

/// Every route the client builds, recorded from the client itself.
///
/// The record is the input of `web/bridge/studio_requests_test.go`, which
/// replays each one against the routes the bridge actually registers. A path,
/// a method or a body that no route accepts fails there, before a person
/// reaches it — the class of fault a fake bridge cannot catch, because a fake
/// answers what the client expects rather than what the bridge serves.
void main() {
  test('every client request is recorded', () async {
    final transport = RecordingTransport();
    final recorder = Recorder(transport);
    await callEveryMethod(recorder, BridgeClient(transport));

    final records = recorder.records
      ..sort((a, b) {
        final byMethod = (a['method'] as String).compareTo(
          b['method'] as String,
        );
        if (byMethod != 0) return byMethod;
        final byHttp = (a['http'] as String).compareTo(b['http'] as String);
        if (byHttp != 0) return byHttp;
        final byPath = (a['path'] as String).compareTo(b['path'] as String);
        if (byPath != 0) return byPath;
        // A method can send more than one shape that ties on all three —
        // `factoryClosedItems` with and without a cursor. List.sort is not
        // stable, and where it puts a tie depends on the list's length, so a
        // method added elsewhere reorders them. Compare the whole record
        // instead: equal records are the same request in either order.
        return jsonEncode(a).compareTo(jsonEncode(b));
      });
    final encoded = '${const JsonEncoder.withIndent('  ').convert(records)}\n';

    final file = File(requestsFile);
    if (Platform.environment['UPDATE_STUDIO_REQUESTS'] == '1') {
      file.parent.createSync(recursive: true);
      file.writeAsStringSync(encoded);
      return;
    }
    if (!file.existsSync()) {
      fail(
        '$requestsFile is missing; regenerate it with '
        'UPDATE_STUDIO_REQUESTS=1 flutter test test/client/requests_test.dart',
      );
    }
    expect(
      file.readAsStringSync(),
      encoded,
      reason:
          'the client\'s requests moved. Regenerate the record with '
          'UPDATE_STUDIO_REQUESTS=1 flutter test '
          'test/client/requests_test.dart '
          'and read the diff: every changed line is a route the bridge must '
          'still accept.',
    );
  });

  test('every client method is listed', () {
    final source = File('lib/src/client/bridge_client.dart').readAsStringSync();
    final declared = {
      for (final match in RegExp(
        r'^  (?:Future<.+>|EventStream) ([A-Za-z][A-Za-z0-9_]*)\(',
        multiLine: true,
      ).allMatches(source))
        match.group(1)!,
    };

    final unlisted = declared.difference(clientCalls.keys.toSet());
    expect(
      unlisted,
      isEmpty,
      reason:
          'these client methods are in no entry of client_calls.dart: '
          '${unlisted.join(', ')}. Say how the live suite covers each one, or '
          'why it cannot.',
    );
    final stale = clientCalls.keys.toSet().difference(declared);
    expect(
      stale,
      isEmpty,
      reason:
          'these client_calls.dart entries name no method on BridgeClient: '
          '${stale.join(', ')}',
    );
  });

  test('every listed call is a request the record replays', () {
    // The two tests above hold the table to the client and the record to what
    // the client sends, but nothing held the table to the record: a method
    // added to both and not to `callEveryMethod` would be listed as covered,
    // and never replayed against the bridge.
    final file = File(requestsFile);
    if (!file.existsSync()) {
      fail(
        '$requestsFile is missing; regenerate it with '
        'UPDATE_STUDIO_REQUESTS=1 flutter test test/client/requests_test.dart',
      );
    }
    final records = (jsonDecode(file.readAsStringSync()) as List)
        .cast<Map<String, dynamic>>();
    final recorded = {for (final record in records) record['method'] as String};
    final unrecorded = clientCalls.keys
        .where((method) => !recorded.contains(method))
        .toList();
    expect(
      unrecorded,
      isEmpty,
      reason:
          'these client_calls.dart entries have no request in '
          '$requestsFile, so nothing replays them against the bridge: '
          '${unrecorded.join(', ')}. Teach callEveryMethod to call each one, '
          'then regenerate the record.',
    );
  });

  test('a live claim names a file that makes the call', () {
    final broken = <String>[];
    for (final claim in clientCalls.entries.where(
      (entry) => entry.value.startsWith('live/'),
    )) {
      // `live/factory_test.dart`, or `live/factory_test.dart ·
      // FactoryStore.approve` for a method no live file names: the app's own
      // store builds that request, so the file builds the store and the store
      // calls the method.
      final parts = claim.value.split(' · ');
      final path = parts.first;
      final via = parts.length > 1 ? parts[1] : null;
      final file = File('test/$path');
      if (!file.existsSync()) {
        broken.add('${claim.key}: test/$path does not exist');
        continue;
      }
      final source = file.readAsStringSync();
      // A method named in a call, or handed to the app's own model as the
      // function it calls through (`create: live.client.createWorkingDraft`).
      // Both make the request: routing a write through DraftsModel is how the
      // app sends it, so a file that does that has not stopped covering it.
      if (RegExp('\\.${claim.key}\\s*[,(]').hasMatch(source)) continue;
      if (via != null && _sendsThrough(source, via, claim.key)) continue;
      broken.add('${claim.key}: test/$path never calls it');
    }
    expect(
      broken,
      isEmpty,
      reason:
          'a live claim is a promise the suite keeps, not a note: '
          '${broken.join('; ')}',
    );
  });

  test('every call is covered or explained', () {
    final unexplained = clientCalls.entries
        .where((entry) => entry.value.trim().isEmpty)
        .map((entry) => entry.key)
        .toList();
    expect(
      unexplained,
      isEmpty,
      reason: 'these calls say nothing about their coverage: $unexplained',
    );
    // `requests only: ` with nothing after it is not a reason: decision 3 asks
    // for the reason, so the text past the prefix has to say something.
    const prefix = 'requests only: ';
    final reasonless = clientCalls.entries
        .where(
          (entry) =>
              entry.value.startsWith('requests only: ') &&
              entry.value.substring(prefix.length).trim().isEmpty,
        )
        .map((entry) => entry.key)
        .toList();
    expect(
      reasonless,
      isEmpty,
      reason:
          'these calls are marked requests-only without a reason: '
          '$reasonless',
    );
    final bare = clientCalls.entries
        .where(
          (entry) =>
              !entry.value.startsWith('live/') &&
              !entry.value.startsWith('requests only: '),
        )
        .map((entry) => '${entry.key}: ${entry.value}')
        .toList();
    expect(
      bare,
      isEmpty,
      reason:
          'a coverage entry is either the live test file that calls it or a '
          'reason beginning "requests only: " (decision 3): $bare',
    );
  });

  test('the guards see the shapes the client and its tests use', () {
    // The extraction above reads method declarations of one shape, and the
    // live-claim check reads calls of another. A shape either does not see
    // makes both silent rather than wrong: a getter returning a Future escapes
    // the listing, and a torn-off method reference escapes the claim check, so
    // a method could go uncovered with every test above green. Neither exists
    // today, which is exactly why the assertion is loud rather than assumed.
    final client = File('lib/src/client/bridge_client.dart').readAsStringSync();
    expect(
      RegExp(
        r'^  (?:Future<.+>|Stream<.+>|EventStream) get ',
        multiLine: true,
      ).allMatches(client),
      isEmpty,
      reason:
          'BridgeClient declares a getter the listing test cannot see; teach '
          'it the shape before adding the getter',
    );

    final torn = <String>[];
    for (final file in Directory('test/live').listSync().whereType<File>()) {
      final source = file.readAsStringSync();
      for (final match in RegExp(
        r'(?:live!\s*\.\s*client|live\s*\.\s*client)\.([A-Za-z][A-Za-z0-9_]*)',
      ).allMatches(source)) {
        // What follows the name decides. A call passes arguments, and a name
        // followed by a comma is handed to a model as the function it calls
        // through — the claim check already reads both. Anything else is a
        // bare reference (`final f = client.agents;`) that no check can see.
        // Read by hand rather than with a lookahead, because a lookahead
        // backtracks into a shorter name and then matches every call there is.
        var i = match.end;
        while (i < source.length && (source[i] == ' ' || source[i] == '\n')) {
          i++;
        }
        if (i < source.length && (source[i] == '(' || source[i] == ',')) {
          continue;
        }
        torn.add('${file.path}: ${match.group(0)}');
      }
    }
    expect(
      torn,
      isEmpty,
      reason:
          'a live test binds a client method instead of calling it, which the '
          'claim check cannot see: $torn',
    );
  });
}

/// The record's path, relative to the app directory `flutter test` runs in.
const requestsFile = '../web/bridge/testdata/studio_requests.json';

/// Whether [source] sends [method] through [api] — `FactoryStore.approve` —
/// which is how the app sends a factory command: no screen names the client
/// method, because the store builds the request. The file has to build the
/// API, and the API has to declare the member and call the method, so a claim
/// written this way still names code the app runs.
bool _sendsThrough(String source, String api, String method) {
  final parts = api.split('.');
  if (parts.length != 2) return false;
  final owner = parts[0];
  final member = parts[1];
  if (!source.contains('$owner(')) return false;
  final declaration = _sourceOfClass(owner);
  if (declaration == null) return false;
  if (!RegExp('\\b$member\\(').hasMatch(declaration)) return false;
  return RegExp('\\.$method\\s*[,(]').hasMatch(declaration);
}

/// The `lib/src` source that declares `class [name]`, or null.
String? _sourceOfClass(String name) {
  final declared = RegExp('class $name\\b');
  for (final entity in Directory('lib/src').listSync(recursive: true)) {
    if (entity is! File || !entity.path.endsWith('.dart')) continue;
    final text = entity.readAsStringSync();
    if (declared.hasMatch(text)) return text;
  }
  return null;
}

/// A transport that keeps every request and answers a status no route uses,
/// so a call stops before it decodes and the record is all the test needs.
class RecordingTransport implements Transport {
  final List<Request> requests = [];

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    return const Response(status: 599, body: 'recorded');
  }

  @override
  Stream<String> lines(Request request) async* {
    requests.add(request);
    throw bridgeFailure(599, 'recorded');
  }
}

/// Attributes each request to the client method that made it.
class Recorder {
  Recorder(this.transport);

  final RecordingTransport transport;
  final List<Map<String, dynamic>> records = [];

  /// Calls one client method and records the requests it made.
  Future<void> call(String name, Future<Object?> Function() run) async {
    final before = transport.requests.length;
    try {
      await run();
    } catch (_) {
      // Every call fails at the recorded status: the request is the point,
      // not the answer the client would have decoded.
    }
    _collect(name, transport.requests.sublist(before));
  }

  /// Starts one stream long enough to record its request, then stops it.
  Future<void> stream(String name, EventStream events) async {
    final before = transport.requests.length;
    events.start();
    await Future<void>.delayed(const Duration(milliseconds: 20));
    events.stop();
    _collect(name, transport.requests.sublist(before));
  }

  void _collect(String name, List<Request> made) {
    expect(made, isNotEmpty, reason: '$name sent no request');
    for (final request in made) {
      records.add({
        'method': name,
        'http': request.method,
        'path': request.path,
        'query': request.query.keys.toList()..sort(),
        'body': _bodyKeys(request.body),
      });
    }
  }

  /// A body's top-level keys, as they reach the wire. A route reads the body,
  /// so the record names what the client states rather than how it built it.
  static List<String> _bodyKeys(Object? body) {
    if (body == null) return const [];
    final decoded = jsonDecode(jsonEncode(body));
    if (decoded is Map<String, dynamic>) return decoded.keys.toList()..sort();
    return const ['<not an object>'];
  }
}

/// Calls every method [BridgeClient] declares, once per distinct request it
/// can send, with placeholder arguments: the values only have to be encoded,
/// not to exist on a host. A method that sends more than one shape — a
/// command's own path, a factory listing with and without a cursor — is called
/// once for each, and never twice for the same one.
Future<void> callEveryMethod(Recorder r, BridgeClient c) async {
  const root = '/root';
  const id = 'id-1';

  // The daemon and its hosts.
  await r.call('daemon', c.daemon);
  await r.call('startDrain', () => c.startDrain('inst-1', 'target-1', 1));
  await r.call('withdrawDrain', () => c.withdrawDrain('inst-1', 'drain-1'));
  await r.call('yieldDrain', () => c.yieldDrain('inst-1', 'drain-1'));
  await r.call('hosts', c.hosts);
  await r.call(
    'addHost',
    () => c.addHost(const HostAdd(name: 'host-1', ssh: 'me@host-1')),
  );
  await r.call('removeHost', () => c.removeHost('host-1'));

  // Projects and the needs-you queue.
  await r.call('agents', c.agents);
  await r.call('projects', c.projects);
  await r.call('newProjectOptions', c.newProjectOptions);
  await r.call(
    'createProject',
    () => c.createProject(
      const NewProjectRequest(kind: NewProjectKind.newProjectBlank, root: root),
    ),
  );
  await r.call('projectCreation', () => c.projectCreation(id));
  await r.call('projectRemoval', () => c.projectRemoval(root));
  await r.call(
    'removeProject',
    () => c.removeProject(const RemoveProjectRequest(root: root)),
  );
  await r.call('inbox', c.inbox);
  await r.call('pending', c.pending);
  await r.call(
    'answerPermission',
    () => c.answerPermission('tool-1', const Decision(approved: true)),
  );
  await r.call(
    'answerQuestion',
    () => c.answerQuestion('question-1', const Answers()),
  );
  await r.call('approveIntake', () => c.approveIntake(id));
  await r.call('denyIntake', () => c.denyIntake(id));

  // Budgets, usage and the state directory.
  await r.call('budgets', c.budgets);
  await r.call('overrideBudget', () => c.overrideBudget('agent-1'));
  await r.call('hold', () => c.hold('agent-1', on: true));
  await r.call(
    'usage',
    () => c.usage(range: '30d', by: 'day', offsetMinutes: 660),
  );
  await r.call('audit', c.audit);
  // The whole audit log: the first page, and a page filtered by every
  // dimension the section offers, which is what makes the filter keys part of
  // the record the bridge replays.
  await r.call('auditLog', c.auditLog);
  await r.call(
    'auditLog',
    () => c.auditLog(
      cursor: 'c-1',
      actor: 'alice',
      surface: 'web',
      project: root,
      item: id,
    ),
  );
  await r.call('disk', c.disk);
  await r.call('prune', c.prune);

  // Notifications and Web Push.
  await r.call('notifications', c.notifications);
  await r.call(
    'saveNotifications',
    () => c.saveNotifications(const NotifyConfig(webhooks: [])),
  );
  await r.call('testNotifications', c.testNotifications);
  await r.call('notificationTest', () => c.notificationTest('test-1'));
  await r.call('notificationOccurrences', c.notificationOccurrences);
  await r.call(
    'notificationOccurrence',
    () => c.notificationOccurrence('occurrence-1'),
  );
  await r.call('pushConfig', c.pushConfig);
  await r.call(
    'subscribePush',
    () => c.subscribePush(
      const PushRegistration(
        subscription: PushSubscription(
          endpoint: 'https://push.invalid/device-1',
          keys: PushKey(p256DH: 'key', auth: 'auth'),
        ),
        name: 'laptop',
        events: [],
      ),
    ),
  );
  await r.call(
    'savePushDevice',
    () => c.savePushDevice(
      'device-1',
      const PushDeviceEdit(name: 'laptop', events: []),
    ),
  );
  await r.call('removePushDevice', () => c.removePushDevice('device-1'));
  await r.call('testPushDevice', () => c.testPushDevice('device-1'));
  await r.call('rotatePushKey', c.rotatePushKey);

  // Status links and recent prompts.
  await r.call('identity', c.identity);
  await r.call('statusLinks', c.statusLinks);
  await r.call('createStatusLink', () => c.createStatusLink('agent-1'));
  await r.call('revokeStatusLink', () => c.revokeStatusLink('link-1'));
  await r.call('recentPrompts', c.recentPrompts);

  // Recipes, issues and the fleet stream.
  await r.call('recipes', c.recipes);
  await r.call('issues', () => c.issues('repo-1'));
  await r.call('issuePlans', () => c.issuePlans('project-1'));
  await r.call(
    'planIssue',
    () =>
        c.planIssue(const IssuePlanRequest(projectID: 'project-1', number: 7)),
  );
  await r.call(
    'dropIssuePlan',
    () => c.dropIssuePlan(
      const IssuePlanRequest(projectID: 'project-1', number: 7),
    ),
  );
  await r.stream('fleetEvents', c.fleetEvents());

  // Pull requests.
  await r.call('pulls', c.pulls);
  await r.call('pull', () => c.pull('pull-1'));
  await r.call(
    'fixPull',
    () => c.fixPull('pull-1', const PullFixRequest(check: 'lint')),
  );
  await r.call('stopPullFix', () => c.stopPullFix('pull-1'));
  await r.call('mergeAgent', () => c.mergeAgent('agent-1'));
  await r.call(
    'hooks',
    () => c.hooks('agent-1', const HooksRequest(action: 'list')),
  );

  // The factory and the working drafts (F6).
  await r.call(
    'createFactoryItem',
    () => c.createFactoryItem(_factoryCreate()),
  );
  await r.call('setProjectAutoFix', () => c.setProjectAutoFix(root, true));
  await r.call(
    'factoryDiscard',
    () => c.factoryDiscard(
      const FactoryDiscardRequest(
        requestID: 'request-1',
        items: [FactoryDiscardItem(id: id, expectedVersion: 1)],
      ),
    ),
  );
  await r.call(
    'factoryRefreshSources',
    () => c.factoryRefreshSources(
      id,
      const FactorySourcesRefreshRequest(
        requestID: 'request-1',
        expectedVersion: 1,
      ),
    ),
  );

  await r.call('factoryClosedItems', () => c.factoryClosedItems(limit: 5));
  await r.call('factoryStackPreview', () => c.factoryStackPreview('item-1'));
  await r.call(
    'mergeFactoryStack',
    () => c.mergeFactoryStack(
      const FactoryStackMergeRequest(
        requestID: 'request-1',
        strategy: 'squash',
        items: [
          FactoryStackMergeEntry(
            itemID: 'item-1',
            expectedVersion: 1,
            headSHA: 'head-1',
          ),
        ],
      ),
    ),
  );
  await r.call('stopFactoryStack', () => c.stopFactoryStack('stack-1'));
  await r.call(
    'factorySetPriority',
    () => c.factorySetPriority(
      const FactorySetPriorityRequest(
        requestID: 'request-1',
        priority: 'high',
        items: [FactorySetPriorityItem(id: id, expectedVersion: 1)],
      ),
    ),
  );

  await r.call(
    'factoryRoutes',
    () => c.factoryRoutes(
      const FactoryRouteChangeRequest(
        requestID: 'request-1',
        routes: FactoryRouteSet(reviewer: {'model': 'provider/model'}),
        reason: 'reason',
      ),
    ),
  );
  await r.call(
    'pauseFactory',
    () => c.pauseFactory(reason: 'reason', by: 'person'),
  );
  await r.call('resumeFactory', () => c.resumeFactory(reason: 'reason'));

  // Schedules, recipes and watches.
  await r.call('schedules', c.schedules);
  await r.call(
    'saveSchedule',
    () => c.saveSchedule(
      const Schedule(
        id: 'schedule-1',
        name: 'nightly',
        recipe: 'review',
        cron: '0 3 * * *',
        enabled: true,
        ownerID: 'owner-1',
      ),
    ),
  );
  await r.call('deleteSchedule', () => c.deleteSchedule('schedule-1'));
  await r.call('runSchedule', () => c.runSchedule('schedule-1'));
  await r.call(
    'saveRecipe',
    () => c.saveRecipe(
      const Recipe(name: 'review', kind: 'prompt', prompt: 'review it'),
    ),
  );
  await r.call('deleteRecipe', () => c.deleteRecipe('review'));
  await r.call('copyRecipe', () => c.copyRecipe('review', 'review-copy'));
  await r.call(
    'runRecipe',
    () => c.runRecipe(
      'review',
      const RecipeRun(project: root, repoID: '', ref: '', inputs: {}),
    ),
  );
  await r.call('watches', c.watches);
  await r.call(
    'createWatch',
    () => c.createWatch(
      const WatchCreate(
        spec: WatchSpec(
          name: 'build',
          kind: 'command',
          command: 'go build ./...',
          mode: 'once',
          intervalMs: 1000,
        ),
      ),
    ),
  );
  await r.call('stopWatch', () => c.stopWatch('bridge', 'watch-1'));
  await r.call('undoReroute', () => c.undoReroute('reroute-1'));

  // Bots: the review bot and the CI fixer (F7).
  await r.call('projectDocument', () => c.projectDocument(root));
  await r.call(
    'putProjectDocument',
    () =>
        c.putProjectDocument(root, const ProjectDocument({'automations': {}})),
  );
  await r.call('reviewDrafts', c.reviewDrafts);
  await r.call('reviewDraft', () => c.reviewDraft('draft-1'));
  await r.call(
    'editReviewDraft',
    () => c.editReviewDraft('draft-1', findings: const [], summary: 'looks ok'),
  );
  await r.call('postReviewDraft', () => c.postReviewDraft('draft-1'));
  await r.call('discardReviewDraft', () => c.discardReviewDraft('draft-1'));
  await r.call('sendDraftToAuthor', () => c.sendDraftToAuthor('draft-1'));
  await r.call(
    'runReviewBot',
    () => c.runReviewBot(repoID: 'repo-1', number: 7),
  );
  await r.call('ciHistory', c.ciHistory);
  await r.call('ciHistoryEntry', () => c.ciHistoryEntry('entry-1'));
  await r.call('issueWebhookSecret', () => c.issueWebhookSecret('repo-1'));

  // Skills, plugins and memory.
  await r.call('skills', () => c.skills(scope: 'user'));
  await r.call(
    'previewSkill',
    () => c.previewSkill(const SkillStage(source: '/staged/skill')),
  );
  await r.call(
    'confirmSkill',
    () => c.confirmSkill(const SkillConfirm(stagingToken: 'stage-1')),
  );
  await r.call('discardSkill', () => c.discardSkill('stage-1'));
  await r.call('removeSkill', () => c.removeSkill('skill-1', scope: 'user'));
  await r.call('skillDrafts', () => c.skillDrafts(scope: 'project'));
  await r.call(
    'manualSkillDraft',
    () => c.manualSkillDraft(
      const SkillDraftManualBody(template: 'checklist', scope: 'project'),
    ),
  );
  await r.call(
    'editSkillDraft',
    () => c.editSkillDraft(
      const SkillDraftEditBody(id: 1, revision: 1, content: 'edited'),
    ),
  );
  await r.call(
    'applySkillDraft',
    () => c.applySkillDraft(
      const SkillDraftApplyBody(id: 1, revision: 1, content: 'applied'),
    ),
  );
  await r.call(
    'dismissSkillDraft',
    () => c.dismissSkillDraft(const SkillDraftResolveBody(id: 1)),
  );
  await r.call(
    'revertSkillDraft',
    () => c.revertSkillDraft(const SkillDraftResolveBody(id: 1)),
  );
  await r.call(
    'setSkillType',
    () => c.setSkillType(
      const SkillTypeBody(scope: 'project', source: 's', type: 'workflow'),
    ),
  );
  await r.call(
    'undoSkillType',
    () => c.undoSkillType(
      const SkillTypeBody(scope: 'project', source: 's', type: 'workflow'),
    ),
  );
  await r.call('plugins', () => c.plugins(scope: 'user'));
  await r.call(
    'scanPlugin',
    () => c.scanPlugin(const PluginStage(source: '/staged/plugin')),
  );
  await r.call(
    'confirmPlugin',
    () => c.confirmPlugin(const PluginConfirm(scanToken: 'scan-1')),
  );
  await r.call('discardPlugin', () => c.discardPlugin('scan-1'));
  await r.call('removePlugin', () => c.removePlugin('plugin-1', scope: 'user'));
  await r.call('memory', () => c.memory(project: root));
  await r.call('deleteMemory', () => c.deleteMemory(1, project: root));
  await r.call('preferences', () => c.preferences(project: root));
  await r.call(
    'createPreference',
    () => c.createPreference(project: root, text: 'keep commits small'),
  );
  await r.call(
    'editPreference',
    () => c.editPreference(
      project: root,
      id: 'p-1',
      revision: 1,
      text: 'keep commits small',
    ),
  );
  await r.call(
    'approvePreference',
    () => c.approvePreference(
      project: root,
      id: 'p-1',
      revision: 1,
      text: 'keep commits small',
    ),
  );
  await r.call(
    'dismissPreference',
    () => c.dismissPreference(project: root, id: 'p-1', revision: 1),
  );
  await r.call(
    'forgetPreference',
    () => c.forgetPreference(project: root, id: 'p-1', revision: 1),
  );
  await r.call(
    'convertSuggestionToPreference',
    () => c.convertSuggestionToPreference(project: root, suggestionID: 1),
  );
  await r.call('memorySuggestions', () => c.memorySuggestions(project: root));
  await r.call(
    'promoteMemory',
    () => c.promoteMemory(
      1,
      const MemoryPromote(scope: 'project'),
      project: root,
    ),
  );
  await r.call(
    'setMemoryConfidence',
    () => c.setMemoryConfidence(
      1,
      const MemoryConfidence(confidence: 'high'),
      project: root,
    ),
  );
  await r.call('suggestions', () => c.suggestions(project: root));
  await r.call(
    'editSuggestion',
    () => c.editSuggestion(
      project: root,
      id: 1,
      revision: 1,
      lesson: 'check the package first',
      kind: 'fact',
    ),
  );
  await r.call(
    'approveSuggestion',
    () => c.approveSuggestion(project: root, id: 1, revision: 1),
  );
  await r.call(
    'dismissSuggestion',
    () => c.dismissSuggestion(project: root, id: 1, revision: 1),
  );
  await r.call('undoSuggestion', () => c.undoSuggestion(project: root, id: 1));
  await r.call(
    'suggestionEvidence',
    () => c.suggestionEvidence(
      project: root,
      id: 1,
      sourceIndex: 0,
      citationIndex: 0,
    ),
  );

  // MCP clients and the factory grants.
  await r.call('clients', c.clients);
  await r.call(
    'createClient',
    () => c.createClient(const CreateClientRequest(name: 'client-1')),
  );
  await r.call('deleteClient', () => c.deleteClient('client-1'));
  await r.call('factoryGrant', () => c.factoryGrant('client-1', root));
  await r.call(
    'putFactoryGrant',
    () => c.putFactoryGrant(
      'client-1',
      root,
      const PutGrantRequest(
        grant: MCPFactoryProjectGrant(
          projectID: root,
          read: true,
          createDraft: true,
          editDraft: true,
          answerQuestion: true,
          approveAndQueue: false,
          approvalAuthority: ApprovalAuthority.approvalAuthorityUserDirected,
        ),
        version: '1',
      ),
    ),
  );

  // Repositories, credentials and models.
  await r.call('repos', c.repos);
  await r.call('forgeCapabilities', () => c.forgeCapabilities('repo-1'));
  await r.call(
    'statusContexts',
    () => c.statusContexts('repo-1', branch: 'main'),
  );
  await r.call(
    'registerRepo',
    () => c.registerRepo(
      const Repo(
        id: 'repo-1',
        url: 'https://example.invalid/repo.git',
        ownerID: 'owner-1',
      ),
    ),
  );
  await r.call('removeRepo', () => c.removeRepo('repo-1'));
  await r.call('credentials', c.credentials);
  await r.call(
    'putCredential',
    () => c.putCredential(const CredentialInput(id: 'cred-1', kind: 'pat')),
  );
  await r.call('deleteCredential', () => c.deleteCredential('cred-1'));
  await r.call('models', c.models);
  await r.call('similarModels', () => c.similarModels('alpha/model'));
  await r.call('providerTemplates', c.providerTemplates);
  await r.call('providerSignIn', () => c.providerSignIn('provider-1'));
  await r.call(
    'startProviderSignIn',
    () => c.startProviderSignIn('provider-1'),
  );
  await r.call('endProviderSignIn', () => c.endProviderSignIn('provider-1'));
  await r.call('planUsage', c.planUsage);
  await r.call(
    'chooseProviderShare',
    () => c.chooseProviderShare(
      const ProviderShareRequest(provider: 'provider-1', action: 'more'),
    ),
  );
  await r.call(
    'createProvider',
    () => c.createProvider(
      const ProviderCreate(
        name: 'provider-1',
        type: 'openai_compatible',
        baseURL: 'https://example.invalid/v1',
        apiKey: 'sk-secret',
        toolCalling: true,
        headers: {'X-Wait-For-Slot': 'slot-1'},
      ),
    ),
  );
  await r.call(
    'setProviders',
    () => c.setProviders(const ProvidersUpdate(providers: {})),
  );
  await r.call('setProviderKey', () => c.setProviderKey('provider-1', 'key'));
  await r.call('setRouting', () => c.setRouting(const RoutingUpdate()));
  await r.call(
    'setModelOverrides',
    () => c.setModelOverrides(const ModelOverridesUpdate(overrides: {})),
  );
  await r.call('probeProvider', () => c.probeProvider('provider-1'));
  await r.call(
    'saveBudgets',
    () => c.saveBudgets(
      const Budgets(
        dailyUSD: 10,
        perAgentUSD: 2,
        onDailyCap: 'pause',
        onAgentCap: 'pause',
      ),
    ),
  );

  // External agents.
  await r.call('externalAgents', c.externalAgents);
  await r.call(
    'setExternalAgents',
    () => c.setExternalAgents(const ExternalAgentsUpdate(agents: {})),
  );
  await r.call(
    'probeExternalAgent',
    () => c.probeExternalAgent(const AgentProbeRequest()),
  );
  await r.call(
    'setExternalAgentAccount',
    () => c.setExternalAgentAccount(
      'agent-1',
      'sam',
      const ExternalAgentAccountUpdate(label: 'Sam'),
    ),
  );
  await r.call(
    'removeExternalAgentAccount',
    () => c.removeExternalAgentAccount('agent-1', 'sam'),
  );
  await r.call(
    'setExternalAgentOwner',
    () => c.setExternalAgentOwner(
      'agent-1',
      const ExternalAgentOwnerUpdate(ownerOnly: false),
    ),
  );
  await r.call(
    'allowExternalAgents',
    () => c.allowExternalAgents(
      const ExternalAgentsAllow(root: root, allowed: true),
    ),
  );
  await r.call(
    'setExternalAgentSecret',
    () => c.setExternalAgentSecret('agent-1', 'TOKEN', 'value'),
  );
  await r.call(
    'deleteExternalAgentSecret',
    () => c.deleteExternalAgentSecret('agent-1', 'TOKEN'),
  );
  await r.call('agentRegistry', c.agentRegistry);
  await r.call('fetchAgentRegistry', c.fetchAgentRegistry);
  await r.call(
    'installExternalAgent',
    () => c.installExternalAgent(
      const AgentInstallRequest(
        id: 'agent-1',
        version: '1.0.0',
        archive: '/tmp/agent.tar.gz',
        sha256: 'abc',
      ),
    ),
  );
  await r.call('agentInstall', c.agentInstall);
  await r.call('cancelAgentInstall', c.cancelAgentInstall);
  await r.call(
    'rollbackExternalAgent',
    () => c.rollbackExternalAgent('agent-1'),
  );

  // Secrets.
  await r.call('secretsStatus', c.secretsStatus);
  await r.call('secrets', c.secrets);
  await r.call('putSecret', () => c.putSecret('vault:git/token', 'value'));
  await r.call('deleteSecret', () => c.deleteSecret('vault:git/token'));

  // The agent network.
  await r.call('networkHosts', c.networkHosts);
  await r.call('networkRequests', c.networkRequests);
  await r.call('networkAgents', c.networkAgents);
  await r.call('networkPending', c.networkPending);
  await r.call(
    'networkDecision',
    () => c.networkDecision(
      const NetDecision(
        agentID: 'agent-1',
        host: 'example.invalid',
        decision: NetDecisionKind.netDecisionAllowAgent,
      ),
    ),
  );

  // Environments.
  await r.call('environments', c.environments);
  await r.call('environment', () => c.environment('env-1'));
  await r.call(
    'createEnvironment',
    () => c.createEnvironment('env-1', 'blank'),
  );
  await r.call(
    'saveEnvironmentDraft',
    () => c.saveEnvironmentDraft('env-1', 'packages = []'),
  );
  await r.call('publishEnvironment', () => c.publishEnvironment('env-1'));
  await r.call('deleteEnvironment', () => c.deleteEnvironment('env-1'));
  await r.call('environmentBuilds', () => c.environmentBuilds('env-1'));
  await r.call('startEnvironmentBuild', () => c.startEnvironmentBuild('env-1'));
  await r.stream('environmentBuildLog', c.environmentBuildLog('env-1', 1));

  // Sessions and the fleet's own screen.
  await r.call('stack', () => c.stack('session-1'));
  await r.call(
    'stackRead',
    () => c.stackRead('session-1', subagentId: 2, etag: '"abc"'),
  );
  await r.call('savedTranscript', () => c.savedTranscript('session-1'));
  await r.call(
    'recall',
    () => c.recall('session-1', query: 'daemon reconnect'),
  );
  await r.call(
    'recall',
    () => c.recall('session-1', query: 'daemon reconnect', cursor: 'c-1'),
  );
  const ref = RecallRef(
    sessionID: 'session-1',
    generationID: 'gen-1',
    generationSeq: 1,
    turnSeq: 2,
    role: 'assistant',
    createdAt: '2026-01-01T00:00:00Z',
  );
  await r.call('recallContext', () => c.recallContext('session-1', ref));
  await r.call(
    'recallContext',
    () => c.recallContext('session-1', ref, loadMore: 'before'),
  );
  await r.call(
    'recallQuote',
    () => c.recallQuote('session-1', const [ref], 'existing draft'),
  );
  await r.call(
    'searchProjectRecall',
    () => c.searchProjectRecall(
      project: '/home/u/alpha',
      query: 'daemon reconnect',
    ),
  );
  await r.call(
    'searchProjectRecall',
    () => c.searchProjectRecall(
      project: '/home/u/alpha',
      query: 'daemon reconnect',
      cursor: 'c-1',
    ),
  );
  await r.call(
    'projectRecallContext',
    () => c.projectRecallContext(project: '/home/u/alpha', ref: ref),
  );
  await r.call(
    'projectRecallContext',
    () => c.projectRecallContext(
      project: '/home/u/alpha',
      ref: ref,
      edge: ref,
      loadMore: 'after',
    ),
  );
  await r.call(
    'projectFriction',
    () => c.projectFriction(project: '/home/u/alpha'),
  );
  await r.call(
    'projectFrictionExample',
    () => c.projectFrictionExample(
      project: '/home/u/alpha',
      ref: const FrictionRef(
        sessionID: 'session-1',
        revision: 'rev-1',
        signal: 'tool_call_parse_failure',
        index: 0,
        scope: 'local\n/home/u/alpha',
      ),
    ),
  );
  await r.call('commands', () => c.commands('session-1'));
  await r.call('runCommand', () => c.runCommand('session-1', 'plan', const []));
  await r.stream('sessionEvents', c.sessionEvents('session-1'));
  await r.call(
    'prompt',
    () => c.prompt('session-1', const PromptRequest(text: 'hi')),
  );
  await r.call(
    'steer',
    () => c.steer('session-1', const SteerRequest(text: 'hi')),
  );
  await r.call(
    'recordPrompt',
    () => c.recordPrompt(
      'session-1',
      const PromptRequest(text: 'hi', requestID: 'request-1'),
    ),
  );
  await r.call(
    'recordSteer',
    () => c.recordSteer('session-1', const SteerRequest(text: 'hi')),
  );
  await r.call(
    'sendReceipt',
    () => c.sendReceipt(
      'session-1',
      SendOperation.sendOperationPrompt,
      'request-1',
    ),
  );
  await r.call('recordsSends', c.recordsSends);
  await r.call('cancel', () => c.cancel('session-1'));
  await r.call(
    'steerSubagent',
    () => c.steerSubagent(
      'session-1',
      7,
      const SubagentSteerRequest(requestID: 'request-1', message: 'hi'),
    ),
  );
  await r.call('cancelSubagent', () => c.cancelSubagent('session-1', 7));
  await r.call('deleteSession', () => c.deleteSession('session-1'));
  await r.call(
    'setMode',
    () => c.setMode('session-1', const ModeRequest(mode: 'build')),
  );
  await r.call('agentOptions', () => c.agentOptions('session-1'));
  await r.call(
    'setAgentOption',
    () => c.setAgentOption(
      'session-1',
      const AgentOptionRequest(id: 'model', value: 'opus'),
    ),
  );
  await r.call('access', () => c.access('session-1'));
  await r.call('sessionRoster', () => c.sessionRoster('session-1'));
  await r.call(
    'runCommand',
    () => c.runCommand('session-1', 'review', const ['--all']),
  );
  await r.call('sessionIndex', c.sessionIndex);
  await r.call('sessions', () => c.sessions(root));
  await r.call('openSession', () => c.openSession('session-1'));
  await r.call('spawn', () => c.spawn(const SpawnRequest(project: root)));

  // The marshal access layers (factory-manager D6).
  await r.call('marshalAccess', () => c.marshalAccess(projectId: root));
  await r.call(
    'putMarshalAccessDefault',
    () => c.putMarshalAccessDefault(
      const PutMarshalAccessDefaultRequest(
        projectID: '/root',
        access: MarshalFactoryAccess(),
        version: '1',
      ),
    ),
  );
  await r.call(
    'putMarshalAccessOverride',
    () => c.putMarshalAccessOverride(
      const PutMarshalAccessOverrideRequest(
        projectID: '/root',
        sessionID: 'session-1',
        workerID: '',
        access: MarshalFactoryAccess(),
        version: '1',
      ),
    ),
  );
  await r.call(
    'putMarshalSelection',
    () => c.putMarshalSelection(
      const PutMarshalSelectionRequest(
        sessionID: 'session-1',
        projectID: '/root',
        version: '1',
      ),
    ),
  );

  // The inspector, the ask queue's actions and the agent's own operations.
  await r.call('diff', () => c.diff('agent-1'));
  await r.call('gate', () => c.gate('agent-1'));
  await r.call('verify', () => c.verify('agent-1'));
  await r.call('files', () => c.files('agent-1', ''));
  await r.call('file', () => c.file('agent-1', 'README.md'));
  await r.call('commitDraft', () => c.commitDraft('agent-1'));
  await r.call('stepDiffs', () => c.stepDiffs('session-1'));
  await r.call('node', () => c.node('session-1', 'node-1'));
  await r.call('lastRequest', () => c.lastRequest('session-1'));
  await r.call('reviewComments', () => c.reviewComments('agent-1'));
  await r.call(
    'addReviewComment',
    () => c.addReviewComment(
      'agent-1',
      const ReviewCommentRequest(
        path: 'README.md',
        line: 1,
        side: 'new',
        quote: 'text',
        body: 'why?',
      ),
    ),
  );
  await r.call(
    'resolveReviewComment',
    () => c.resolveReviewComment('agent-1', 'comment-1'),
  );
  await r.call('preview', () => c.preview('agent-1', 3000));
  await r.call(
    'exit',
    () => c.exit('agent-1', const ExitRequest(commitMessage: '')),
  );
  await r.call('discard', () => c.discard('agent-1'));
  await r.call('pauseAgent', () => c.pauseAgent('agent-1'));
  await r.call('resumeAgent', () => c.resumeAgent('agent-1'));
  await r.call('patch', () => c.patch('agent-1'));
  await r.call(
    'openTerminal',
    () => c.openTerminal('agent-1', cols: 80, rows: 24),
  );
  await r.stream('terminalEvents', c.terminalEvents('agent-1', 'terminal-1'));
  await r.call(
    'terminalInput',
    () => c.terminalInput('agent-1', 'terminal-1', 'ls\n'),
  );
  await r.call(
    'terminalResize',
    () => c.terminalResize('agent-1', 'terminal-1', 80, 24),
  );
  await r.call(
    'terminalRelease',
    () => c.terminalRelease('agent-1', 'terminal-1'),
  );
  await r.call('closeTerminal', () => c.closeTerminal('agent-1', 'terminal-1'));

  // The factory's own screen.
  await r.call('factoryItems', c.factoryItems);
  await r.call(
    'factoryItemSummaries',
    () => c.factoryItemSummaries(etag: 'etag-1'),
  );
  await r.call(
    'factoryClosedItems',
    () => c.factoryClosedItems(before: 'cursor-1', limit: 20),
  );
  await r.call('factoryStatuses', c.factoryStatuses);
  await r.call('factoryHealth', c.factoryHealth);
  await r.call('factoryReviewStats', c.factoryReviewStats);
  await r.call('factoryItem', () => c.factoryItem('item-1'));
  await r.call('factoryItemPictures', () => c.factoryItemPictures('item-1'));
  await r.call('factorySecondLook', () => c.factorySecondLook('item-1'));
  await r.call(
    'factoryItemPicture',
    () => c.factoryItemPicture('item-1', 'sha-1'),
  );
  await r.call('factoryItemStatus', () => c.factoryItemStatus('item-1'));
  await r.call(
    'factoryTimeline',
    () => c.factoryTimeline('item-1', since: DateTime.utc(2026, 12, 12, 4, 2)),
  );
  await r.call('factoryItemUsage', () => c.factoryItemUsage('item-1'));
  await r.call('factoryItemOverview', () => c.factoryItemOverview('item-1'));
  await r.call('factoryPlanCheck', () => c.factoryPlanCheck('item-1'));
  await r.call('factoryCommand', () => c.factoryCommand('item-1', _approve()));
  await r.call('factoryHostSettings', c.factoryHostSettings);
  await r.call('factoryHostCapacities', c.factoryHostCapacities);
  await r.call(
    'putFactoryHostSettings',
    () =>
        c.putFactoryHostSettings(const FactoryHostSettings(lanes: 2), 'etag-1'),
  );
  await r.call('factoryQueue', c.factoryQueue);
  await r.call(
    'factoryWorkerProgress',
    () => c.factoryWorkerProgress('item-1'),
  );
  await r.call(
    'factoryWorkerTranscript',
    () => c.factoryWorkerTranscript('agent-1'),
  );

  // The backlog and the project settings.
  await r.call('backlog', () => c.backlog(root));
  await r.call('writtenBacklog', () => c.writtenBacklog(root));
  await r.call('backlogEntry', () => c.backlogEntry('entry-1'));
  await r.call(
    'backlogNotes',
    () => c.backlogNotes(
      root,
      area: 'web/bridge',
      path: 'web/bridge/server.go',
      severity: 'should-fix',
      text: 'timer',
      after: 'entry-1',
      limit: 50,
      byFile: true,
    ),
  );
  await r.call(
    'closeBacklogNotes',
    () => c.closeBacklogNotes(
      const BacklogNotesClose(
        requestID: 'request-1',
        projectRoot: root,
        iDs: ['entry-1'],
        reason: 'not worth doing',
      ),
    ),
  );
  await r.call(
    'createBacklogEntry',
    () => c.createBacklogEntry(
      const BacklogEntryCreate(
        requestID: 'request-1',
        projectRoot: root,
        title: 'tidy',
      ),
    ),
  );
  await r.call(
    'updateBacklogEntry',
    () => c.updateBacklogEntry(
      'entry-1',
      const BacklogEntryUpdate(requestID: 'request-1', expectedVersion: 1),
    ),
  );
  await r.call(
    'deleteBacklogEntry',
    () => c.deleteBacklogEntry('entry-1', 'request-1', 1),
  );
  await r.call(
    'startBacklogEntry',
    () => c.startBacklogEntry('entry-1', 'request-1', 1),
  );
  await r.call('factorySettingsVersion', () => c.factorySettingsVersion(root));
  await r.call('factoryDefaults', () => c.factoryDefaults(root));
  await r.call('projectSettings', () => c.projectSettings(root));
  await r.call(
    'putProjectSettings',
    () => c.putProjectSettings(
      root,
      const ProjectSettings(intake: ProjectIntake()),
    ),
  );
  await r.call('projectHealth', () => c.projectHealth(root));
  await r.call('projectTrust', () => c.projectTrust(root));
  await r.call(
    'decideProjectTrust',
    () => c.decideProjectTrust(
      const HookTrustDecision(
        project: root,
        daemon: 'daemon-1',
        fingerprint: 'fp-1',
        decision: 'trust_permanent',
        hookSelections: [
          HookSelection(
            source: 'project',
            id: 'fmt',
            fingerprint: 'hf-1',
            decision: 'approve',
          ),
        ],
      ),
    ),
  );
  await r.call('discoverRepo', () => c.discoverRepo('repo-1'));

  // Runs and the coordinator's tasks.
  await r.call('runs', c.runs);
  await r.call('answerRun', () => c.answerRun('agent-1', 'yes'));
  await r.call('coordinatorTasks', c.coordinatorTasks);
  await r.call('coordinatorTask', () => c.coordinatorTask('task-1'));
  await r.call(
    'createCoordinatorTask',
    () => c.createCoordinatorTask(
      const CoordinatorCreateRequest(requestID: 'request-1'),
    ),
  );
  await r.call('coordinatorAttention', () => c.coordinatorAttention('task-1'));
  await r.call('coordinatorPeerGrants', c.coordinatorPeerGrants);
  await r.call('marshalHome', c.marshalHome);
  await r.call('marshalWatch', c.marshalWatch);
  await r.call('threads', c.threads);
  await r.call(
    'createThread',
    () => c.createThread(
      const ThreadCreateRequest(
        message: PromptRequest(text: 'hi', requestID: 'talk-1'),
      ),
    ),
  );
  await r.call('renameThread', () => c.renameThread('thread-1', 'Accounts'));
  await r.call(
    'sendThreadMessage',
    () => c.sendThreadMessage(
      'thread-1',
      const PromptRequest(text: 'hi', requestID: 'talk-2'),
    ),
  );
  await r.call(
    'resendThreadMessage',
    () => c.resendThreadMessage(
      'thread-1',
      const ThreadResendRequest(requestID: 'talk-3'),
    ),
  );
  await r.call('openThread', () => c.openThread('thread-1'));
  await r.call('thread', () => c.thread('thread-1'));
  await r.call('threadDocuments', () => c.threadDocuments('thread-1'));
  await r.call('threadProgress', () => c.threadProgress('thread-1'));
  await r.call(
    'threadDocument',
    () => c.threadDocument('thread-1', 'document-1', version: 1),
  );
  await r.call(
    'answerThreadQuestions',
    () => c.answerThreadQuestions(
      'thread-1',
      'set-1',
      const ThreadAnswersRequest(
        answers: [
          ThreadQuestionAnswer(id: 'q-1', choice: 0),
          ThreadQuestionAnswer(id: 'q-2', text: 'a text'),
          ThreadQuestionAnswer(id: 'q-3', decide: true),
        ],
      ),
    ),
  );
  await r.call(
    'pressThreadReady',
    () => c.pressThreadReady(
      'thread-1',
      'card-1',
      const ThreadPressRequest(
        press: ThreadReadyPress.threadPressDrafts,
        fingerprint: 'fingerprint-1',
      ),
    ),
  );
  await r.call(
    'chooseThreadCrew',
    () => c.chooseThreadCrew(
      'thread-1',
      'card-1',
      const ThreadCrewRequest(
        key: 'api',
        fingerprint: 'fingerprint-1',
        crew: FactoryCrewCommand(reviewer: FactoryCrewPick(pool: 'reviews')),
      ),
    ),
  );
  await r.call(
    'closeThreadReady',
    () => c.closeThreadReady('thread-1', 'card-1'),
  );
  await r.call('closeThread', () => c.closeThread('thread-1'));
  await r.call('deleteThread', () => c.deleteThread('thread-1'));
  await r.call(
    'answerMarshalDecision',
    () => c.answerMarshalDecision(
      'decision-1',
      const MarshalAnswerRequest(optionID: 'merge'),
    ),
  );
  await r.call(
    'setMarshalWatching',
    () => c.setMarshalWatching(const MarshalWatchingRequest(paused: true)),
  );
  await r.call(
    'dropMarshalCommitment',
    () => c.dropMarshalCommitment('commitment-1'),
  );
  await r.call(
    'issueCoordinatorPeerGrant',
    () => c.issueCoordinatorPeerGrant(
      const CoordinatorPeerGrantRequest(
        origin: 'origin-1',
        projectID: 'project-1',
        approvalAuthority: ApprovalAuthority.approvalAuthorityStanding,
      ),
    ),
  );
  await r.call(
    'revokeCoordinatorPeerGrant',
    () => c.revokeCoordinatorPeerGrant('grant-1'),
  );
  await r.call(
    'coordinatorAssignments',
    () => c.coordinatorAssignments('task-1'),
  );
  await r.call(
    'retryCoordinatorAssignment',
    () => c.retryCoordinatorAssignment('task-1', 'assignment-1'),
  );
  await r.call(
    'coordinatorSourceView',
    () => c.coordinatorSourceView(root, 'thread-1'),
  );
  await r.call('stopCoordinatorTask', () => c.stopCoordinatorTask('task-1'));

  // Working drafts (F6).
  await r.call(
    'createWorkingDraft',
    () => c.createWorkingDraft(
      const WorkingDraftCreateRequest(
        projectRoot: root,
        requestID: 'request-1',
        content: _draftContent,
      ),
    ),
  );
  await r.call('workingDrafts', () => c.workingDrafts(root));
  await r.call('workingDraft', () => c.workingDraft('draft-1'));
  await r.call(
    'saveWorkingDraft',
    () => c.saveWorkingDraft(
      'draft-1',
      const WorkingDraftSaveRequest(
        requestID: 'request-1',
        expectedVersion: 1,
        content: _draftContent,
      ),
    ),
  );
  await r.call(
    'deleteWorkingDraft',
    () => c.deleteWorkingDraft(
      'draft-1',
      const WorkingDraftDeleteRequest(
        requestID: 'request-1',
        expectedVersion: 1,
      ),
    ),
  );
  await r.call(
    'convertWorkingDraft',
    () => c.convertWorkingDraft(
      'draft-1',
      const WorkingDraftConvertRequest(
        requestID: 'request-1',
        expectedVersion: 1,
        settingsVersion: 'settings-1',
      ),
    ),
  );

  // The operator's own state (remote Studio plan 3 task 2).
  await r.call('operatorState', () => c.operatorState('daemon-1'));
  await r.call(
    'saveOperatorDraft',
    () => c.saveOperatorDraft(
      const OperatorDraftSaveRequest(
        daemon: 'daemon-1',
        workKind: 'agent',
        workID: 'agent-1',
        requestID: 'request-1',
        expectedRevision: 0,
        text: 'hello',
      ),
    ),
  );
  await r.call(
    'deleteOperatorDraft',
    () => c.deleteOperatorDraft(
      const OperatorDraftDeleteRequest(
        daemon: 'daemon-1',
        workKind: 'agent',
        workID: 'agent-1',
        requestID: 'request-1',
        expectedRevision: 0,
      ),
    ),
  );
  await r.call(
    'dismissOperatorAsk',
    () => c.dismissOperatorAsk(
      const OperatorDismissalSaveRequest(
        daemon: 'daemon-1',
        occurrence: 'occurrence-1',
        requestID: 'request-1',
        expectedRevision: 0,
        dismissed: true,
      ),
    ),
  );
  await r.call(
    'rememberOperatorDestination',
    () => c.rememberOperatorDestination(
      const OperatorDestinationSaveRequest(
        daemon: 'daemon-1',
        kind: 'agent',
        id: 'agent-1',
        project: root,
        title: 'agent',
      ),
      requestID: 'request-1',
    ),
  );

  // The planner's handoff (retired by docs/external-agents/, still served).
  await r.call(
    'freezePlan',
    () => c.freezePlan(
      'agent-1',
      const PlannerSnapshotRequest(plan: 'plan', spec: 'spec', paths: []),
    ),
  );
  await r.call('planSnapshot', () => c.planSnapshot('agent-1', 'snapshot-1'));
  await r.call(
    'handOffPlan',
    () => c.handOffPlan('agent-1', 'snapshot-1', _factoryCreate()),
  );
}

/// The draft one factory create states, as a reviewer's sheet builds it.
FactoryCreate _factoryCreate() => const FactoryCreate(
  requestID: 'request-1',
  title: 'Tidy the parser',
  plan: 'Do it in two steps.',
  spec: 'The parser accepts the new form.',
  config: FactoryConfig(
    repoID: 'repo-1',
    projectRoot: '/root',
    hostID: 'host-1',
    targetBranch: 'main',
    workspace: 'worktree',
    native: false,
    implementerRouting: {'model': 'test/model'},
    reviewerRouting: {'model': 'test/model'},
    reviewerInstructions: '',
    implementerAuto: true,
    expectedChecks: [],
    noRequiredCIAcknowledged: false,
    maxRounds: 2,
    ciPollSeconds: 30,
    ciWaitSeconds: 300,
  ),
);

/// The working draft one review saves, before it is converted.
const _draftContent = WorkingDraftContent(
  title: 'Tidy the parser',
  plan: 'Do it in two steps.',
  spec: 'The parser accepts the new form.',
  repoID: 'repo-1',
  targetBranchOverride: '',
  workspaceOverride: '',
  implementerOverride: '',
  reviewerOverride: '',
  reviewerInstructions: '',
  maxRoundsOverride: '',
  ciPollOverride: '',
  ciWaitOverride: '',
  checksMode: 'inherit',
  expectedChecksText: '',
  native: false,
  nativeChosen: false,
  implementerAuto: true,
  noRequiredCIAcknowledged: false,
);

/// The approve command the factory's store builds for a draft on screen.
FactoryCommand _approve() => const FactoryCommand(
  requestID: 'request-1',
  kind: 'approve',
  decisionID: '',
  answer: '',
  reason: '',
  expectedVersion: 1,
  additionalRounds: 0,
  implementerRouting: null,
  reviewerRouting: null,
  confirmPreviousWorkerStopped: false,
);
