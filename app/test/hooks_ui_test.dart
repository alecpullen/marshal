import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/hooks_model.dart';
import 'package:marshal_app/src/model/project_model.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_ref.dart' as model;
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/project/health_tab.dart';
import 'package:marshal_app/src/ui/thread/hook_turn.dart';
import 'package:marshal_app/src/ui/thread/hooks_pane.dart';
import 'package:marshal_app/src/ui/thread/thread_screen.dart';

import 'support/fake_bridge.dart';
import 'support/sockets.dart';

FakeReply _json(Object body, [int status = 200, Duration? delay]) => FakeReply(
  status,
  headers: const {'content-type': 'application/json'},
  body: jsonEncode(body),
  delay: delay,
);

Map<String, dynamic> _hookJson({
  String source = 'project',
  String id = 'fmt',
  String name = 'Format Go files',
  String description = '',
  String state = 'enabled',
  String event = 'post_tool_use',
  String command = '.marshal/hooks/fmt.sh',
  String? fingerprint,
  Map<String, dynamic>? previous,
  String? scriptDiff,
  String approval = 'approved',
  bool enabled = true,
}) => {
  'source': source,
  'id': id,
  'state': state,
  'reason': state == 'changed' ? 'The command changed since approval' : '',
  'preferenceSource': source,
  'approval': approval,
  'fingerprint': fingerprint ?? 'fp-$id',
  'sourceFile': '.marshal/config.toml',
  'scriptPath': command.endsWith('.sh') ? command : '',
  'scriptDigest': 'digest-$id',
  'scriptDiff': scriptDiff,
  'scriptText': '',
  'category': 'automation',
  'behaviour': 'automation',
  'trigger': 'After a tool succeeds',
  'silence': 'When the event does not match',
  'sideEffects': 'Runs a repository script',
  'workingDirectory': '/home/u/alpha',
  'configured': true,
  'effective': state == 'enabled',
  'default': source == 'builtin',
  'canRun': true,
  'canWrite': true,
  'limit': 1,
  'settings': <String>[],
  'definition': {
    'id': id,
    'name': name,
    if (description.isNotEmpty) 'description': description,
    'event': event,
    'matcher': 'file.edit|file.write',
    'command': command,
    'dataAccess': 'summary',
    'onError': 'warn',
    'timeoutMs': 3000,
    'enabled': enabled,
  },
  'previous': ?previous,
};

Map<String, dynamic> _listReply({
  String revision = 'r1',
  List<Map<String, dynamic>>? items,
  Map<String, dynamic>? blocked,
}) => {
  'revision': revision,
  'visibility': 'normal',
  'enabled': true,
  'maxContinuations': 1,
  'items': ?items,
  'blockedCompletion': ?blocked,
};

HooksReply _listing({
  List<HookInfo>? items,
  Map<String, dynamic>? blocked,
  String visibility = 'normal',
}) => HooksReply.fromJson({
  'revision': 'r-fixture',
  'visibility': visibility,
  'enabled': true,
  'maxContinuations': 1,
  'items': [for (final hook in items ?? const <HookInfo>[]) hook.toJson()],
  'blockedCompletion': ?blocked,
});

HookInfo _hook({
  String source = 'project',
  String id = 'fmt',
  String name = 'Format Go files',
  String state = 'enabled',
  String event = 'post_tool_use',
  String command = '.marshal/hooks/fmt.sh',
  String approval = 'approved',
  String? fingerprint,
  String description = '',
  bool enabled = true,
}) => HookInfo.fromJson(
  _hookJson(
    source: source,
    id: id,
    name: name,
    description: description,
    state: state,
    event: event,
    command: command,
    approval: approval,
    fingerprint: fingerprint,
    enabled: enabled,
  ),
);

void main() {
  setUp(() => HttpOverrides.global = null);

  var counter = 0;
  Future<(FakeBridge, BridgeClient)> newBridge(WidgetTester tester) async {
    final box = await tester.runAsync(
      () => socketBridge('hooks-ui-${counter++}.sock'),
    );
    return (box!.bridge, BridgeClient(box.transport));
  }

  Future<void> settleIo(WidgetTester tester) async {
    for (var i = 0; i < 8; i++) {
      await tester.pump();
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 20)),
      );
    }
    await tester.pump();
  }

  ProjectModel trustModel({
    required List<HookInfo> hooks,
    required Future<Map<String, dynamic>> Function(HookTrustDecision) write,
  }) => ProjectModel(
    root: '/home/u/alpha',
    name: 'alpha',
    read: () async => ProjectSettingsVersion(
      settings: const ProjectSettings(intake: ProjectIntake()),
      etag: '',
    ),
    write: (settings, etag) async =>
        ProjectSettingsVersion(settings: settings, etag: etag ?? ''),
    now: () => DateTime.utc(2026, 11, 17, 4, 12),
    readTrust: () async => {
      'project': '/home/u/alpha',
      'daemon': 'unix:/tmp/d.sock',
      'state': 'untrusted',
      'hasConfig': true,
      'fingerprint': 'fp-1',
      'files': [
        {'path': 'AGENTS.md', 'kind': 'config', 'sha256': 'a'},
        {'path': '.marshal/config.toml', 'kind': 'config', 'sha256': 'b'},
      ],
      'hooks': [for (final hook in hooks) hook.toJson()],
    },
    writeTrust: write,
    readHealth: () async => ProjectHealth.fromJson({
      'gateRunnable': 'yes',
      'mirrorFresh': <Object?>[],
      'orphanWorktrees': <Object?>[],
      'trust': 'trusted',
      'verify': {'build': '', 'test': ''},
    }),
  );

  testWidgets('trust subset starts unchecked and resets on a stale 409', (
    tester,
  ) async {
    final sent = <HookTrustDecision>[];
    var call = 0;
    final model = trustModel(
      hooks: [
        _hook(id: 'fmt', state: 'needs_approval', approval: 'needs review'),
        _hook(
          id: 'lint',
          name: 'Lint changed files',
          state: 'needs_approval',
          approval: 'needs review',
        ),
      ],
      write: (answer) async {
        sent.add(answer);
        call++;
        if (call == 1) {
          return {
            'project': '/home/u/alpha',
            'daemon': 'unix:/tmp/d.sock',
            'state': 'untrusted',
            'hasConfig': true,
            'fingerprint': 'fp-2',
            'stale': true,
            'files': [
              {'path': 'AGENTS.md', 'kind': 'config', 'sha256': 'changed'},
            ],
            'hooks': [
              _hookJson(
                id: 'fmt',
                state: 'needs_approval',
                fingerprint: 'fp-new',
              ),
            ],
          };
        }
        return {
          'project': '/home/u/alpha',
          'daemon': 'unix:/tmp/d.sock',
          'state': 'trusted',
          'hasConfig': true,
          'fingerprint': 'fp-2',
          'files': <Object?>[],
          'hooks': <Object?>[],
        };
      },
    );
    addTearDown(model.dispose);
    await model.loadTrust();
    await model.loadHealth();

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SingleChildScrollView(
          padding: const EdgeInsets.all(Space.s16),
          child: HealthTab(model: model),
        ),
      ),
    );
    await tester.pump();

    expect(find.text("Enable this project's executable hooks"), findsOneWidget);
    expect(find.text('Format Go files'), findsNothing);
    expect(find.text('Select all'), findsNothing);

    await tester.ensureVisible(
      find.text("Enable this project's executable hooks"),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text("Enable this project's executable hooks"));
    await tester.pump();
    expect(find.text('Select all'), findsOneWidget);
    expect(find.text('Format Go files'), findsOneWidget);

    await tester.ensureVisible(find.text('Select all'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Select all'));
    await tester.pump();
    await tester.ensureVisible(find.text('Lint changed files'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Lint changed files'));
    await tester.pump();
    await tester.ensureVisible(find.text('Trust permanently'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Trust permanently'));
    await settleIo(tester);

    expect(sent, hasLength(1));
    expect(sent.single.decision, 'trust_permanent');
    expect(sent.single.fingerprint, 'fp-1');
    expect(sent.single.hookSelections, hasLength(2));
    expect(sent.single.hookSelections![0].decision, 'approve');
    expect(sent.single.hookSelections![0].fingerprint, 'fp-fmt');
    expect(sent.single.hookSelections![1].decision, 'decline');
    expect(sent.single.hookSelections![1].fingerprint, 'fp-lint');

    // The replacement review reset the choices: master is unchecked again.
    expect(model.trustReview!['fingerprint'], 'fp-2');
    expect(find.textContaining('choose again'), findsOneWidget);
    expect(find.text('Select all'), findsNothing);
    expect(find.text("Enable this project's executable hooks"), findsOneWidget);
  });

  testWidgets('a project without commands shows no hook controls', (
    tester,
  ) async {
    final model = ProjectModel.fixture(
      root: '/home/u/alpha',
      name: 'alpha',
      now: () => DateTime.utc(2026, 11, 17, 4, 12),
      health: ProjectHealthView.of(
        ProjectHealth.fromJson({
          'gateRunnable': 'yes',
          'mirrorFresh': <Object?>[],
          'orphanWorktrees': <Object?>[],
          'trust': 'untrusted',
          'verify': {'build': '', 'test': ''},
        }),
      ),
      trustReview: {
        'project': '/home/u/alpha',
        'daemon': 'unix:/tmp/d.sock',
        'state': 'untrusted',
        'hasConfig': true,
        'fingerprint': 'fp-1',
        'files': [
          {'path': 'AGENTS.md', 'kind': 'config', 'sha256': 'a'},
        ],
        'hooks': <Object?>[],
      },
      trustHooks: const [],
    );
    addTearDown(model.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: HealthTab(model: model),
      ),
    );
    await tester.pump();

    expect(find.text("Enable this project's executable hooks"), findsNothing);
    expect(find.text('Select all'), findsNothing);
    expect(find.text('Trust permanently'), findsOneWidget);
    expect(find.text("Don't trust"), findsOneWidget);
  });

  testWidgets('review changed checks the diff and bulk decline sends both', (
    tester,
  ) async {
    final (bridge, client) = await newBridge(tester);
    final changed = _hookJson(
      id: 'lint',
      name: 'Lint changed files',
      state: 'changed',
      approval: 'needs review',
      fingerprint: 'fp-lint-new',
      previous: {
        'id': 'lint',
        'name': 'Lint changed files',
        'event': 'post_tool_use',
        'matcher': 'file.edit|file.write',
        'command': '.marshal/hooks/lint-old.sh',
        'dataAccess': 'summary',
        'onError': 'warn',
        'timeoutMs': 3000,
      },
      scriptDiff:
          '--- a/.marshal/hooks/lint.sh\n'
          '+++ b/.marshal/hooks/lint.sh\n'
          '@@ -1,2 +1,3 @@\n'
          ' #!/bin/sh\n'
          '-gofmt -w .\n'
          '+gofmt -w . && go vet ./...\n',
    );
    final second = _hookJson(
      id: 'guard',
      name: 'Guard tool',
      state: 'needs_approval',
      approval: 'needs review',
      fingerprint: 'fp-guard',
    );
    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json(_listReply(items: [changed, second])),
    );
    final model = HooksModel(client, 'a-1');
    addTearDown(model.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: HooksPane(model: model),
      ),
    );
    await settleIo(tester);

    expect(find.text('Needs review'), findsOneWidget);
    expect(find.text('Decline all'), findsOneWidget);
    await tester.tap(find.text('Decline all'));
    await settleIo(tester);

    final reviewBody =
        jsonDecode(bridge.requests.last.body) as Map<String, dynamic>;
    expect(reviewBody['action'], 'review');
    expect(reviewBody['revision'], 'r1');
    final selections = reviewBody['hookSelections'] as List<dynamic>;
    expect(selections, hasLength(2));
    expect(
      {for (final s in selections) (s as Map<String, dynamic>)['decision']},
      {'decline'},
    );

    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json({
        'revision': 'r1',
        'visibility': 'normal',
        'enabled': true,
        'maxContinuations': 1,
        'items': [changed],
      }),
    );
    await tester.tap(find.text('Lint changed files'));
    await settleIo(tester);

    expect(find.text('Review changes'), findsOneWidget);
    expect(find.text('Script changes'), findsOneWidget);
    expect(find.textContaining('go vet ./...'), findsOneWidget);
    expect(find.text('Approve Lint changed files'), findsOneWidget);
    expect(find.text('Decline Lint changed files'), findsOneWidget);
  });

  testWidgets('an invalid edit prevents save and validate', (tester) async {
    final (bridge, client) = await newBridge(tester);
    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json(_listReply(items: [_hookJson()])),
    );
    final model = HooksModel(client, 'a-1');
    addTearDown(model.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: HooksPane(model: model),
      ),
    );
    await settleIo(tester);

    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json(_listReply(items: [_hookJson()])),
    );
    await tester.tap(find.text('Format Go files'));
    await settleIo(tester);

    await tester.tap(find.text('Edit'));
    await tester.pump();
    // The ID field is the first editable text field of the editor.
    final idField = find
        .descendant(of: find.byType(Field), matching: find.byType(EditableText))
        .first;
    await tester.enterText(idField, 'bad id');
    await tester.pump();
    await tester.ensureVisible(find.text('Save hook'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save hook'));
    await settleIo(tester);

    expect(find.textContaining('only letters, digits'), findsOneWidget);
    final writes = bridge.requests.where((r) {
      final body = jsonDecode(r.body) as Map<String, dynamic>;
      return body['action'] == 'save' || body['action'] == 'validate';
    });
    expect(writes, isEmpty);
  });

  testWidgets('cancelling the test confirmation never executes the hook', (
    tester,
  ) async {
    final (bridge, client) = await newBridge(tester);
    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json(_listReply(items: [_hookJson()])),
    );
    final model = HooksModel(client, 'a-1');
    addTearDown(model.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: HooksPane(model: model),
      ),
    );
    await settleIo(tester);

    await tester.tap(find.text('Format Go files'));
    await settleIo(tester);
    await tester.ensureVisible(find.text('Test hook'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Test hook'));
    await tester.pump();
    expect(find.textContaining('real side effects'), findsOneWidget);
    await tester.ensureVisible(find.text('Cancel'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Cancel'));
    await settleIo(tester);

    final tests = bridge.requests.where((r) {
      final body = jsonDecode(r.body) as Map<String, dynamic>;
      return body['action'] == 'test';
    });
    expect(tests, isEmpty);
  });

  testWidgets('keyboard returns focus to search after closing a detail', (
    tester,
  ) async {
    tester.view.devicePixelRatio = 1;
    tester.view.physicalSize = const Size(390, 900);
    addTearDown(tester.view.reset);
    final model = HooksModel.fixture(listing: _listing(items: [_hook()]));
    addTearDown(model.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: HooksPane(model: model),
      ),
    );
    await tester.pump();

    await tester.enterText(find.byType(EditableText).first, 'fmt');
    await tester.pump();
    expect(find.text('Format Go files'), findsOneWidget);

    await tester.tap(find.text('Format Go files'));
    await tester.pump();
    expect(find.text('Inspect'), findsOneWidget);

    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pump();
    await tester.pump();
    expect(find.text('Inspect'), findsNothing);
    final search = tester.widget<EditableText>(find.byType(EditableText).first);
    expect(search.focusNode.hasFocus, isTrue);
  });

  testWidgets('a stale failed check survives an unrelated passing check', (
    tester,
  ) async {
    final turn = WireNode.fromJson({
      'id': 'turn-1',
      'kind': 'turn',
      'children': ['m-1'],
      'hookEvidence': {
        'summary': 'failed',
        'freshness': 'stale',
        'changesKnown': true,
        'changesSince': ['internal/parser.go'],
        'checks': [
          {
            'tool': 'shell.run',
            'identity': 'parser',
            'displayCommand': 'go test ./internal/parser',
            'directory': '/home/u/alpha',
            'outcome': 'failed',
            'step': 4,
            'durationMs': 1820,
            'exitCode': 1,
            'superseded': false,
            'pathsKnown': true,
            'paths': ['internal/parser.go'],
          },
          {
            'tool': 'shell.run',
            'identity': 'util',
            'displayCommand': 'go test ./internal/util',
            'directory': '/home/u/alpha',
            'outcome': 'passed',
            'step': 5,
            'durationMs': 0,
            'exitCode': 0,
            'superseded': false,
            'pathsKnown': true,
          },
          {
            'tool': 'test.run',
            'identity': 'acp',
            'displayCommand': 'go test ./internal/acp',
            'outcome': 'cancelled',
            'step': 6,
            'durationMs': null,
            'exitCode': null,
            'superseded': true,
            'pathsKnown': false,
          },
        ],
      },
    });
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Padding(
          padding: const EdgeInsets.all(Space.s16),
          child: HookTurn(turn: turn, hooks: null),
        ),
      ),
    );
    await tester.pump();

    expect(find.text('Checks failed'), findsOneWidget);
    await tester.tap(find.text('Show checks'));
    await tester.pump();
    expect(find.text('go test ./internal/parser'), findsOneWidget);
    expect(find.text('Failed'), findsOneWidget);
    expect(find.text('go test ./internal/util'), findsOneWidget);
    expect(find.text('Passed'), findsOneWidget);
    expect(find.textContaining('0 ms  ·  exit 0'), findsOneWidget);
    expect(find.textContaining('duration unknown'), findsOneWidget);
    expect(find.textContaining('exit unknown'), findsOneWidget);
    expect(find.textContaining('paths unknown'), findsOneWidget);
    expect(find.text('Superseded (cancelled)'), findsOneWidget);
  });

  testWidgets('visibility filters hook activity by mode', (tester) async {
    final turn = WireNode.fromJson({
      'id': 'turn-1',
      'kind': 'turn',
      'children': ['m-1'],
      'hookActivity': [
        {
          'turnId': 'turn-1',
          'id': 'guard',
          'source': 'builtin',
          'event': 'pre_tool_use',
          'time': '2026-11-17T04:10:00Z',
          'category': 'warn',
          'reason': 'Guard warning',
          'intervention': true,
          'step': 1,
          'durationMs': 1,
          'used': 1,
          'limit': 1,
        },
        {
          'turnId': 'turn-1',
          'id': 'fmt',
          'source': 'project',
          'event': 'post_tool_use',
          'time': '2026-11-17T04:10:01Z',
          'category': 'pass',
          'reason': 'Formatted file',
          'intervention': false,
          'step': 2,
          'durationMs': 34,
          'used': 0,
          'limit': 1,
        },
        {
          'turnId': 'turn-1',
          'id': 'verification-reminder',
          'source': 'builtin',
          'event': 'turn_end',
          'time': '2026-11-17T04:10:02Z',
          'category': 'pass',
          'reason': 'Silent pass',
          'intervention': false,
          'step': 3,
          'durationMs': 0,
          'used': 0,
          'limit': 1,
        },
      ],
    });

    final models = <HooksModel>[];
    addTearDown(() {
      for (final model in models) {
        model.dispose();
      }
    });
    Future<void> render(String visibility) async {
      final model = HooksModel.fixture(
        listing: _listing(items: const [], visibility: visibility),
      );
      models.add(model);
      await tester.pumpWidget(
        EmberApp(
          brightness: Brightness.light,
          home: Padding(
            padding: const EdgeInsets.all(Space.s16),
            child: HookTurn(turn: turn, hooks: model),
          ),
        ),
      );
      await tester.pump();
    }

    await render('minimal');
    expect(find.textContaining('builtin:guard'), findsOneWidget);
    expect(find.textContaining('project:fmt'), findsNothing);
    expect(find.textContaining('verification-reminder'), findsNothing);

    await render('normal');
    expect(find.textContaining('builtin:guard'), findsOneWidget);
    expect(find.textContaining('project:fmt'), findsOneWidget);
    expect(find.textContaining('verification-reminder'), findsNothing);
    expect(find.textContaining('budget'), findsNothing);

    await render('detailed');
    expect(
      find.textContaining('builtin:verification-reminder'),
      findsOneWidget,
    );
    expect(find.textContaining('budget 0/1'), findsWidgets);
  });

  testWidgets('blocked completion restores its draft without retrying', (
    tester,
  ) async {
    final (bridge, client) = await newBridge(tester);
    final model = HooksModel(client, 'a-1');
    addTearDown(model.dispose);
    final turn = WireNode.fromJson({
      'id': 'turn-4',
      'kind': 'turn',
      'children': ['m-1'],
      'blockedCompletion': {
        'turnId': 'turn-4',
        'cause': 'project:lint timed out',
        'draft': 'DRAFT that was never accepted',
        'freshness': 'changed',
        'failed': [
          {'source': 'project', 'id': 'lint', 'fingerprint': 'fp-1'},
        ],
        'preservedChanges': ['internal/parser.go'],
        'changesKnown': true,
        'canRetry': true,
      },
    });

    Widget view() => EmberApp(
      brightness: Brightness.light,
      home: Padding(
        padding: const EdgeInsets.all(Space.s16),
        child: HookTurn(turn: turn, hooks: model),
      ),
    );

    await tester.pumpWidget(view());
    await tester.pump();
    expect(find.text('Blocked · project:lint timed out'), findsOneWidget);
    expect(find.text('DRAFT that was never accepted'), findsNothing);
    expect(find.text('Retry check'), findsOneWidget);
    expect(bridge.requests, isEmpty);

    await tester.tap(find.text('Show draft'));
    await tester.pump();
    expect(find.text('DRAFT that was never accepted'), findsOneWidget);
    expect(bridge.requests, isEmpty);

    // A reconnect redraws the same retained checkpoint: still collapsed, no
    // publish and no retry.
    await tester.pumpWidget(const SizedBox.shrink());
    await tester.pump();
    await tester.pumpWidget(view());
    await tester.pump();
    expect(find.text('DRAFT that was never accepted'), findsNothing);
    expect(bridge.requests, isEmpty);
  });

  testWidgets('a denied retry keeps the blocked card and reason', (
    tester,
  ) async {
    final (bridge, client) = await newBridge(tester);
    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json(_listReply(items: [_hookJson()])),
    );
    final model = HooksModel(client, 'a-1');
    addTearDown(model.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: HooksPane(model: model),
      ),
    );
    await settleIo(tester);

    // Only an activity read naming the blocked turn carries its completion.
    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json({
        'enabled': true,
        'maxContinuations': 1,
        'revision': 'r1',
        'activity': <Object?>[],
        'totals': {
          'count': 0,
          'failures': 0,
          'timeouts': 0,
          'subsequentlyVerified': 0,
        },
        'blockedCompletion': {
          'turnId': 'turn-1',
          'cause': 'required check failed',
          'draft': 'DRAFT',
          'changesKnown': true,
          'canRetry': true,
        },
      }),
    );
    await tester.runAsync(() => model.loadActivity(turnID: 'turn-1'));
    await tester.pump();
    expect(find.text('Blocked completion'), findsOneWidget);

    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json({
        'enabled': true,
        'maxContinuations': 1,
        'errorCode': 'busy',
        'reason': 'turn is not retryable now',
      }),
    );
    await tester.tap(find.text('Retry check'));
    await settleIo(tester);

    expect(find.text('Blocked completion'), findsOneWidget);
    expect(find.text('turn is not retryable now'), findsWidgets);
    expect(bridge.requests, hasLength(3));
  });

  testWidgets('the transcript card disables retry and shows its refusal', (
    tester,
  ) async {
    final (bridge, client) = await newBridge(tester);
    final model = HooksModel(client, 'a-1');
    addTearDown(model.dispose);
    final turn = WireNode.fromJson({
      'id': 'turn-4',
      'kind': 'turn',
      'children': ['m-1'],
      'blockedCompletion': {
        'turnId': 'turn-4',
        'cause': 'project:lint timed out',
        'changesKnown': true,
        'canRetry': true,
      },
    });
    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json(
        {
          'enabled': true,
          'maxContinuations': 1,
          'errorCode': 'busy',
          'reason': 'turn is not retryable now',
        },
        200,
        const Duration(milliseconds: 60),
      ),
    );

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Padding(
          padding: const EdgeInsets.all(Space.s16),
          child: HookTurn(turn: turn, hooks: model),
        ),
      ),
    );
    await tester.pump();

    await tester.tap(find.text('Retry check'));
    await tester.pump();
    // While the retry is in flight the button is disabled, not live.
    final retry = tester.widget<Btn>(
      find.ancestor(of: find.text('Retry check'), matching: find.byType(Btn)),
    );
    expect(retry.onTap, isNull);

    await settleIo(tester);
    // The refusal reason reaches the transcript card, not only the pane.
    expect(find.text('turn is not retryable now'), findsOneWidget);
    final again = tester.widget<Btn>(
      find.ancestor(of: find.text('Retry check'), matching: find.byType(Btn)),
    );
    expect(again.onTap, isNotNull);
  });

  testWidgets('opening the pane reads the blocked turn it was told about', (
    tester,
  ) async {
    final (bridge, client) = await newBridge(tester);
    bridge.replyOnce(
      'POST',
      '/api/agents/a-1/hooks',
      _json(_listReply(items: [_hookJson()])),
    );
    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json({
        'enabled': true,
        'maxContinuations': 1,
        'revision': 'r1',
        'activity': <Object?>[],
        'totals': {
          'count': 0,
          'failures': 0,
          'timeouts': 0,
          'subsequentlyVerified': 0,
        },
        'blockedCompletion': {
          'turnId': 'turn-4',
          'cause': 'project:lint timed out',
          'draft': 'DRAFT',
          'changesKnown': true,
          'canRetry': true,
        },
      }),
    );
    final model = HooksModel(client, 'a-1');
    addTearDown(model.dispose);
    model.noteBlockedTurn('turn-4');

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: HooksPane(model: model),
      ),
    );
    await settleIo(tester);

    final bodies = [
      for (final r in bridge.requests)
        jsonDecode(r.body) as Map<String, dynamic>,
    ];
    expect(
      bodies.any((b) => b['action'] == 'activity' && b['turnId'] == 'turn-4'),
      isTrue,
    );
    expect(find.text('Blocked completion'), findsOneWidget);
  });

  testWidgets('a failed blocked read is retried after a refresh', (
    tester,
  ) async {
    final (bridge, client) = await newBridge(tester);
    // The initial list succeeds; the first blocked-turn read fails: no
    // completion is held. A later read returns the retained completion.
    bridge.replyOnce(
      'POST',
      '/api/agents/a-1/hooks',
      _json(_listReply(items: [_hookJson()])),
    );
    bridge.replyOnce(
      'POST',
      '/api/agents/a-1/hooks',
      _json({
        'enabled': true,
        'maxContinuations': 1,
        'errorCode': 'invalid',
        'reason': 'turn is not blocked',
      }),
    );
    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json({
        'enabled': true,
        'maxContinuations': 1,
        'revision': 'r1',
        'activity': <Object?>[],
        'blockedCompletion': {
          'turnId': 'turn-4',
          'cause': 'project:lint timed out',
          'changesKnown': true,
          'canRetry': true,
        },
      }),
    );
    final model = HooksModel(client, 'a-1');
    addTearDown(model.dispose);
    model.noteBlockedTurn('turn-4');

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: HooksPane(model: model),
      ),
    );
    await settleIo(tester);

    // The first read landed without a completion: no card, a reason above.
    expect(find.text('Blocked completion'), findsNothing);
    expect(find.text('turn is not blocked'), findsWidgets);

    // Try again refreshes the list, which retries the blocked read.
    await tester.tap(find.text('Try again'));
    await settleIo(tester);

    expect(find.text('Blocked completion'), findsOneWidget);
    expect(find.text('project:lint timed out'), findsOneWidget);
  });

  testWidgets(
    'an invalid blocked-turn read is quiet and a failed one retries in place',
    (tester) async {
      final (bridge, client) = await newBridge(tester);
      bridge.replyOnce(
        'POST',
        '/api/agents/a-1/hooks',
        _json(_listReply(items: [_hookJson()])),
      );
      // The transcript names a turn this session no longer retains.
      bridge.replyOnce(
        'POST',
        '/api/agents/a-1/hooks',
        _json({
          'enabled': true,
          'maxContinuations': 1,
          'errorCode': 'invalid',
          'reason': 'turn is not retained by this session',
        }),
      );
      // A later blocked turn's read fails for another reason.
      bridge.replyOnce(
        'POST',
        '/api/agents/a-1/hooks',
        _json({
          'enabled': true,
          'maxContinuations': 1,
          'errorCode': 'execution',
          'reason': 'connection lost while reading activity',
        }),
      );
      // Its retry succeeds and restores the blocked card.
      bridge.reply(
        'POST',
        '/api/agents/a-1/hooks',
        _json({
          'enabled': true,
          'maxContinuations': 1,
          'revision': 'r1',
          'activity': <Object?>[],
          'totals': {
            'count': 0,
            'failures': 0,
            'timeouts': 0,
            'subsequentlyVerified': 0,
          },
          'blockedCompletion': {
            'turnId': 'turn-new',
            'cause': 'required check failed',
            'draft': 'DRAFT',
            'changesKnown': true,
            'canRetry': true,
          },
        }),
      );
      final model = HooksModel(client, 'a-1');
      addTearDown(model.dispose);
      model.noteBlockedTurn('turn-old');

      await tester.pumpWidget(
        EmberApp(
          brightness: Brightness.light,
          home: HooksPane(model: model),
        ),
      );
      await settleIo(tester);

      // No page-level error over a healthy hook list for an aged-out turn.
      expect(find.text('Format Go files'), findsOneWidget);
      expect(find.textContaining('turn is not retained'), findsNothing);
      expect(find.text('Blocked completion'), findsNothing);
      expect(model.errorCode, isNull);

      // A fresh blocked turn is read again because the latch keys on the turn,
      // and its failure belongs to the blocked area.
      model.noteBlockedTurn('turn-new');
      await settleIo(tester);
      expect(find.text('Blocked completion'), findsOneWidget);
      expect(
        find.text('connection lost while reading activity'),
        findsOneWidget,
      );
      expect(find.textContaining('Couldn’t load hooks'), findsNothing);

      await tester.tap(find.text('Read blocked completion again'));
      await settleIo(tester);
      expect(find.text('Blocked completion'), findsOneWidget);
      expect(find.text('required check failed'), findsOneWidget);
    },
  );

  testWidgets('the header refresh retries a failed automatic blocked read', (
    tester,
  ) async {
    final (bridge, client) = await newBridge(tester);
    bridge.replyOnce(
      'POST',
      '/api/agents/a-1/hooks',
      _json(_listReply(items: [_hookJson()])),
    );
    // The automatic blocked-turn read fails for a non-invalid reason.
    bridge.replyOnce(
      'POST',
      '/api/agents/a-1/hooks',
      _json({
        'enabled': true,
        'maxContinuations': 1,
        'errorCode': 'execution',
        'reason': 'connection lost while reading activity',
      }),
    );
    // The list refresh lands, then the blocked read succeeds.
    bridge.replyOnce(
      'POST',
      '/api/agents/a-1/hooks',
      _json(_listReply(items: [_hookJson()])),
    );
    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json({
        'enabled': true,
        'maxContinuations': 1,
        'revision': 'r1',
        'activity': <Object?>[],
        'totals': {
          'count': 0,
          'failures': 0,
          'timeouts': 0,
          'subsequentlyVerified': 0,
        },
        'blockedCompletion': {
          'turnId': 'turn-4',
          'cause': 'required check failed',
          'draft': 'DRAFT',
          'changesKnown': true,
          'canRetry': true,
        },
      }),
    );
    final model = HooksModel(client, 'a-1');
    addTearDown(model.dispose);
    model.noteBlockedTurn('turn-4');

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: HooksPane(model: model),
      ),
    );
    await settleIo(tester);

    // The failed automatic read is shown in the blocked area.
    expect(find.text('connection lost while reading activity'), findsOneWidget);

    // The header refresh must release the blocked-read latch so the blocked
    // turn is read again after the list lands.
    await tester.tap(find.byTooltip('Refresh hooks'));
    await settleIo(tester);

    expect(find.text('Blocked completion'), findsOneWidget);
    expect(find.text('required check failed'), findsOneWidget);
  });

  testWidgets(
    'activity first load waits for a busy action instead of dropping',
    (tester) async {
      final (bridge, client) = await newBridge(tester);
      bridge.replyOnce(
        'POST',
        '/api/agents/a-1/hooks',
        _json(
          _listReply(items: [_hookJson()]),
          200,
          const Duration(milliseconds: 60),
        ),
      );
      bridge.reply(
        'POST',
        '/api/agents/a-1/hooks',
        _json({
          'enabled': true,
          'maxContinuations': 1,
          'revision': 'r1',
          'activity': [
            {
              'turnId': 'turn-1',
              'id': 'fmt',
              'source': 'project',
              'event': 'post_tool_use',
              'time': '2026-11-17T04:10:00Z',
              'category': 'error',
              'reason': 'formatter crashed',
              'intervention': false,
              'step': 2,
              'durationMs': 12,
              'used': 0,
              'limit': 1,
            },
          ],
          'totals': {
            'count': 1,
            'failures': 1,
            'timeouts': 0,
            'subsequentlyVerified': 0,
          },
        }),
      );
      final model = HooksModel(client, 'a-1');
      addTearDown(model.dispose);

      await tester.pumpWidget(
        EmberApp(
          brightness: Brightness.light,
          home: HooksPane(model: model),
        ),
      );
      // The list is in flight; tapping Activity must not lose the read.
      await tester.tap(find.text('Activity'));
      await settleIo(tester);
      await settleIo(tester);

      expect(find.textContaining('formatter crashed'), findsOneWidget);
    },
  );

  testWidgets('a failed activity read shows its error with records held', (
    tester,
  ) async {
    final (bridge, client) = await newBridge(tester);
    bridge.replyOnce(
      'POST',
      '/api/agents/a-1/hooks',
      _json({
        ..._listReply(items: [_hookJson()]),
        'activity': [
          {
            'turnId': 'turn-1',
            'id': 'fmt',
            'source': 'project',
            'event': 'post_tool_use',
            'time': '2026-11-17T04:10:00Z',
            'category': 'error',
            'reason': 'formatter crashed',
            'intervention': false,
            'step': 2,
            'durationMs': 12,
            'used': 0,
            'limit': 1,
          },
        ],
        'totals': {
          'count': 1,
          'failures': 1,
          'timeouts': 0,
          'subsequentlyVerified': 0,
        },
      }),
    );
    bridge.replyOnce(
      'POST',
      '/api/agents/a-1/hooks',
      _json({
        'enabled': true,
        'maxContinuations': 1,
        'errorCode': 'execution',
        'reason': 'connection lost while reading activity',
      }),
    );
    final model = HooksModel(client, 'a-1');
    addTearDown(model.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: HooksPane(model: model),
      ),
    );
    await settleIo(tester);
    await tester.tap(find.text('Activity'));
    await settleIo(tester);

    // The held records are still shown, but the failed re-read must not look
    // fresh: the error state and its retry are visible in the Activity tab.
    expect(find.textContaining('formatter crashed'), findsOneWidget);
    expect(find.text('connection lost while reading activity'), findsOneWidget);
    expect(find.text('Read activity again'), findsWidgets);
  });

  testWidgets('a per-hook test refusal shows in the sample card only', (
    tester,
  ) async {
    final (bridge, client) = await newBridge(tester);
    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json(_listReply(items: [_hookJson()])),
    );
    final model = HooksModel(client, 'a-1');
    addTearDown(model.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: HooksPane(model: model),
      ),
    );
    await settleIo(tester);
    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json(_listReply(items: [_hookJson()])),
    );
    await tester.tap(find.text('Format Go files'));
    await settleIo(tester);

    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json({
        'enabled': true,
        'maxContinuations': 1,
        'errorCode': 'denied',
        'reason': 'hook is not enabled or approved',
      }),
    );
    await tester.ensureVisible(find.text('Test hook'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Test hook'));
    await tester.pump();
    await tester.ensureVisible(find.text('Run test for real'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Run test for real'));
    await settleIo(tester);

    expect(find.textContaining('Hook error'), findsOneWidget);
    expect(
      find.textContaining('hook is not enabled or approved'),
      findsOneWidget,
    );
    expect(model.unavailable, isFalse);
    expect(
      find.textContaining('Hook management is not available'),
      findsNothing,
    );
  });

  testWidgets('a sample result is not shown under another hook', (
    tester,
  ) async {
    final (bridge, client) = await newBridge(tester);
    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json(
        _listReply(
          items: [
            _hookJson(id: 'fmt', name: 'Format Go files'),
            _hookJson(
              id: 'lint',
              name: 'Lint changed files',
              command: '.marshal/hooks/lint.sh',
            ),
          ],
        ),
      ),
    );
    final model = HooksModel(client, 'a-1');
    addTearDown(model.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: HooksPane(model: model),
      ),
    );
    await settleIo(tester);

    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json(
        _listReply(
          items: [_hookJson(id: 'fmt', name: 'Format Go files')],
        ),
      ),
    );
    await tester.tap(find.text('Format Go files'));
    await settleIo(tester);
    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json({
        'enabled': true,
        'maxContinuations': 1,
        'revision': 'r1',
        'result': {'matched': true, 'decision': 'allow', 'category': 'preview'},
      }),
    );
    await tester.ensureVisible(find.text('Preview sample'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Preview sample'));
    await settleIo(tester);
    expect(find.text('Matched'), findsOneWidget);

    // Open the other hook: the first hook's sample result is not its own.
    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json(
        _listReply(
          items: [_hookJson(id: 'fmt', name: 'Format Go files')],
        ),
      ),
    );
    await tester.tap(find.byTooltip('Back to hooks'));
    await tester.pump();
    await tester.ensureVisible(find.text('Lint changed files'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Lint changed files'));
    await settleIo(tester);
    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json(
        _listReply(
          items: [
            _hookJson(
              id: 'lint',
              name: 'Lint changed files',
              command: '.marshal/hooks/lint.sh',
            ),
          ],
        ),
      ),
    );
    await tester.pump();
    expect(find.text('Inspect'), findsOneWidget);
    expect(find.text('Matched'), findsNothing);
  });

  testWidgets(
    'folder trust shows sha256 digests and skips uninspectable hooks',
    (tester) async {
      final sent = <HookTrustDecision>[];
      final model = trustModel(
        hooks: [
          _hook(id: 'fmt', state: 'needs_approval', approval: 'needs review'),
          _hook(
            id: 'broken',
            name: 'Broken hook',
            state: 'unavailable',
            approval: 'unavailable',
            fingerprint: '',
          ),
        ],
        write: (answer) async {
          sent.add(answer);
          return {
            'project': '/home/u/alpha',
            'daemon': 'unix:/tmp/d.sock',
            'state': 'trusted',
            'hasConfig': true,
            'fingerprint': 'fp-2',
            'files': <Object?>[],
            'hooks': <Object?>[],
          };
        },
      );
      addTearDown(model.dispose);
      await model.loadTrust();
      await model.loadHealth();

      await tester.pumpWidget(
        EmberApp(
          brightness: Brightness.light,
          home: SingleChildScrollView(
            padding: const EdgeInsets.all(Space.s16),
            child: HealthTab(model: model),
          ),
        ),
      );
      await tester.pump();

      expect(find.textContaining('Kind config'), findsWidgets);
      expect(find.textContaining('Digest a'), findsOneWidget);
      expect(find.textContaining('Digest b'), findsOneWidget);
      expect(find.textContaining('No digest reported'), findsNothing);
      expect(
        find.textContaining('Cannot be reviewed from Studio'),
        findsOneWidget,
      );

      await tester.ensureVisible(
        find.text("Enable this project's executable hooks"),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text("Enable this project's executable hooks"));
      await tester.pump();
      await tester.ensureVisible(find.text('Select all'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Select all'));
      await tester.pump();
      await tester.ensureVisible(find.text('Trust permanently'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Trust permanently'));
      await settleIo(tester);

      expect(sent, hasLength(1));
      expect(sent.single.hookSelections, hasLength(1));
      expect(sent.single.hookSelections!.single.id, 'fmt');
      expect(sent.single.hookSelections!.single.decision, 'approve');
    },
  );

  testWidgets(
    'an already approved hook keeps its approval on permanent trust',
    (tester) async {
      final sent = <HookTrustDecision>[];
      final model = trustModel(
        hooks: [
          _hook(
            id: 'fmt',
            state: 'enabled',
            approval: 'approved',
            fingerprint: 'fp-fmt',
          ),
          _hook(
            id: 'lint',
            name: 'Lint changed files',
            state: 'needs_approval',
            approval: 'needs review',
            fingerprint: 'fp-lint',
          ),
        ],
        write: (answer) async {
          sent.add(answer);
          return {
            'project': '/home/u/alpha',
            'daemon': 'unix:/tmp/d.sock',
            'state': 'trusted',
            'hasConfig': true,
            'fingerprint': 'fp-2',
            'files': <Object?>[],
            'hooks': <Object?>[],
          };
        },
      );
      addTearDown(model.dispose);
      await model.loadTrust();
      await model.loadHealth();

      await tester.pumpWidget(
        EmberApp(
          brightness: Brightness.light,
          home: SingleChildScrollView(
            padding: const EdgeInsets.all(Space.s16),
            child: HealthTab(model: model),
          ),
        ),
      );
      await tester.pump();
      await tester.ensureVisible(find.text('Trust permanently'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Trust permanently'));
      await settleIo(tester);

      expect(sent, hasLength(1));
      final selections = sent.single.hookSelections!;
      // The unchanged approval is not revoked by an unchecked master.
      expect(selections.map((s) => s.id), ['lint']);
      expect(selections.single.decision, 'decline');
    },
  );

  testWidgets('an approved hook left unchecked on the shown list is declined', (
    tester,
  ) async {
    final sent = <HookTrustDecision>[];
    final model = trustModel(
      hooks: [
        _hook(
          id: 'fmt',
          name: 'Format Go files',
          state: 'enabled',
          approval: 'approved',
          fingerprint: 'fp-fmt',
        ),
        _hook(
          id: 'lint',
          name: 'Lint changed files',
          state: 'enabled',
          approval: 'approved',
          fingerprint: 'fp-lint',
        ),
      ],
      write: (answer) async {
        sent.add(answer);
        return {
          'project': '/home/u/alpha',
          'daemon': 'unix:/tmp/d.sock',
          'state': 'trusted',
          'hasConfig': true,
          'fingerprint': 'fp-2',
          'files': <Object?>[],
          'hooks': <Object?>[],
        };
      },
    );
    addTearDown(model.dispose);
    await model.loadTrust();
    await model.loadHealth();

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SingleChildScrollView(
          padding: const EdgeInsets.all(Space.s16),
          child: HealthTab(model: model),
        ),
      ),
    );
    await tester.pump();

    await tester.ensureVisible(
      find.text("Enable this project's executable hooks"),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text("Enable this project's executable hooks"));
    await tester.pump();
    await tester.ensureVisible(find.text('Format Go files'));
    await tester.pumpAndSettle();
    // Both stored approvals start selected; unchecking one is a decline.
    await tester.tap(find.text('Format Go files'));
    await tester.pump();
    await tester.ensureVisible(find.text('Trust permanently'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Trust permanently'));
    await settleIo(tester);

    expect(sent, hasLength(1));
    final decisions = {
      for (final s in sent.single.hookSelections!) s.id: s.decision,
    };
    expect(decisions['fmt'], 'decline');
    expect(decisions['lint'], 'approve');
  });

  testWidgets(
    'a declined hook stays declined when the hooks master is toggled off and on',
    (tester) async {
      final sent = <HookTrustDecision>[];
      final model = trustModel(
        hooks: [
          _hook(
            id: 'fmt',
            name: 'Format Go files',
            state: 'enabled',
            approval: 'approved',
            fingerprint: 'fp-fmt',
          ),
        ],
        write: (answer) async {
          sent.add(answer);
          return {
            'project': '/home/u/alpha',
            'daemon': 'unix:/tmp/d.sock',
            'state': 'trusted',
            'hasConfig': true,
            'fingerprint': 'fp-2',
            'files': <Object?>[],
            'hooks': <Object?>[],
          };
        },
      );
      addTearDown(model.dispose);
      await model.loadTrust();
      await model.loadHealth();

      await tester.pumpWidget(
        EmberApp(
          brightness: Brightness.light,
          home: SingleChildScrollView(
            padding: const EdgeInsets.all(Space.s16),
            child: HealthTab(model: model),
          ),
        ),
      );
      await tester.pump();
      await tester.ensureVisible(
        find.text("Enable this project's executable hooks"),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text("Enable this project's executable hooks"));
      await tester.pumpAndSettle();
      await tester.ensureVisible(find.text('Format Go files'));
      await tester.pumpAndSettle();
      // Untick the pre-ticked approval: an explicit decline.
      await tester.tap(find.text('Format Go files'));
      await tester.pumpAndSettle();
      // Toggling the master off and on must not re-tick the declined hook.
      await tester.ensureVisible(
        find.text("Enable this project's executable hooks"),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text("Enable this project's executable hooks"));
      await tester.pumpAndSettle();
      await tester.tap(find.text("Enable this project's executable hooks"));
      await tester.pumpAndSettle();
      await tester.ensureVisible(find.text('Trust permanently'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Trust permanently'));
      await settleIo(tester);

      expect(sent, hasLength(1));
      expect(sent.single.hookSelections!.single.id, 'fmt');
      expect(sent.single.hookSelections!.single.decision, 'decline');
    },
  );

  testWidgets(
    'an approved hook starts ticked and unticking it declines approvally',
    (tester) async {
      final sent = <HookTrustDecision>[];
      final model = trustModel(
        hooks: [
          _hook(
            id: 'fmt',
            state: 'enabled',
            approval: 'approved',
            fingerprint: 'fp-fmt',
          ),
        ],
        write: (answer) async {
          sent.add(answer);
          return {
            'project': '/home/u/alpha',
            'daemon': 'unix:/tmp/d.sock',
            'state': 'trusted',
            'hasConfig': true,
            'fingerprint': 'fp-1',
            'files': <Object?>[],
            'hooks': [
              _hookJson(
                id: 'fmt',
                state: 'enabled',
                approval: 'approved',
                fingerprint: 'fp-fmt',
              ),
            ],
          };
        },
      );
      addTearDown(model.dispose);
      await model.loadTrust();
      await model.loadHealth();

      await tester.pumpWidget(
        EmberApp(
          brightness: Brightness.light,
          home: SingleChildScrollView(
            padding: const EdgeInsets.all(Space.s16),
            child: HealthTab(model: model),
          ),
        ),
      );
      await tester.pump();
      await tester.ensureVisible(
        find.text("Enable this project's executable hooks"),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text("Enable this project's executable hooks"));
      await tester.pumpAndSettle();

      // The approved hook is pre-ticked: leaving it alone re-affirms it.
      await tester.ensureVisible(find.text('Trust permanently'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Trust permanently'));
      await settleIo(tester);
      expect(sent, hasLength(1));
      expect(sent.last.hookSelections!.single.id, 'fmt');
      expect(sent.last.hookSelections!.single.decision, 'approve');

      // The refreshed review resets the master switch; turn it on, then
      // untick the pre-ticked hook: that is an explicit decline.
      await tester.ensureVisible(
        find.text("Enable this project's executable hooks"),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text("Enable this project's executable hooks"));
      await tester.pumpAndSettle();
      await tester.ensureVisible(find.text('Format Go files'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Format Go files'));
      await tester.pumpAndSettle();
      await tester.ensureVisible(find.text('Trust permanently'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Trust permanently'));
      await settleIo(tester);
      expect(sent, hasLength(2));
      expect(sent.last.hookSelections!.single.id, 'fmt');
      expect(sent.last.hookSelections!.single.decision, 'decline');
    },
  );

  testWidgets('duplicate source and id hooks send one selection', (
    tester,
  ) async {
    final sent = <HookTrustDecision>[];
    final model = trustModel(
      hooks: [
        _hook(
          id: 'fmt',
          state: 'needs_approval',
          approval: 'needs review',
          fingerprint: 'fp-first',
        ),
        _hook(
          id: 'fmt',
          state: 'needs_approval',
          approval: 'needs review',
          fingerprint: 'fp-last',
        ),
      ],
      write: (answer) async {
        sent.add(answer);
        return {
          'project': '/home/u/alpha',
          'daemon': 'unix:/tmp/d.sock',
          'state': 'trusted',
          'hasConfig': true,
          'fingerprint': 'fp-2',
          'files': <Object?>[],
          'hooks': <Object?>[],
        };
      },
    );
    addTearDown(model.dispose);
    await model.loadTrust();
    await model.loadHealth();

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SingleChildScrollView(
          padding: const EdgeInsets.all(Space.s16),
          child: HealthTab(model: model),
        ),
      ),
    );
    await tester.pump();
    await tester.ensureVisible(find.text('Trust permanently'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Trust permanently'));
    await settleIo(tester);

    expect(sent, hasLength(1));
    expect(sent.single.hookSelections, hasLength(1));
    expect(sent.single.hookSelections!.single.fingerprint, 'fp-last');
  });

  testWidgets('a placeholder hook shows its reason without blank identity', (
    tester,
  ) async {
    final model = trustModel(
      hooks: [
        HookInfo.fromJson({
          ..._hookJson(
            id: '',
            source: '',
            state: 'unavailable',
            approval: '',
            fingerprint: '',
          ),
          'reason': 'hook discovery failed',
        }),
      ],
      write: (answer) async => {
        'project': '/home/u/alpha',
        'daemon': 'unix:/tmp/d.sock',
        'state': 'trusted',
        'hasConfig': true,
        'fingerprint': 'fp-2',
        'files': <Object?>[],
        'hooks': <Object?>[],
      },
    );
    addTearDown(model.dispose);
    await model.loadTrust();
    await model.loadHealth();

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SingleChildScrollView(
          padding: const EdgeInsets.all(Space.s16),
          child: HealthTab(model: model),
        ),
      ),
    );
    await tester.pump();

    expect(find.textContaining('Hook review unavailable'), findsOneWidget);
    expect(find.textContaining('hook discovery failed'), findsOneWidget);
  });

  testWidgets(
    'a refreshed review with a changed hook fingerprint resets choices',
    (tester) async {
      var hookFingerprint = 'fp-old';
      final model = ProjectModel(
        root: '/home/u/alpha',
        name: 'alpha',
        read: () async => const ProjectSettingsVersion(
          settings: ProjectSettings(intake: ProjectIntake()),
          etag: 'v1',
        ),
        write: (settings, etag) async =>
            ProjectSettingsVersion(settings: settings, etag: etag ?? 'v1'),
        now: () => DateTime.utc(2026, 11, 17, 4, 12),
        readHealth: () async => ProjectHealth.fromJson({
          'gateRunnable': 'yes',
          'mirrorFresh': <Object?>[],
          'orphanWorktrees': <Object?>[],
          'trust': 'untrusted',
          'verify': {'build': '', 'test': ''},
        }),
        readTrust: () async => {
          'project': '/home/u/alpha',
          'daemon': 'unix:/tmp/d.sock',
          'state': 'untrusted',
          'hasConfig': true,
          'fingerprint': 'fp-1',
          'files': [
            {'path': 'AGENTS.md', 'kind': 'config', 'sha256': 'a'},
          ],
          'hooks': [
            _hookJson(
              id: 'fmt',
              state: 'needs_approval',
              approval: 'needs review',
              fingerprint: hookFingerprint,
            ),
          ],
        },
        writeTrust: (answer) async => {
          'project': '/home/u/alpha',
          'daemon': 'unix:/tmp/d.sock',
          'state': 'trusted',
          'hasConfig': true,
          'fingerprint': 'fp-1',
          'files': <Object?>[],
          'hooks': <Object?>[],
        },
      );
      addTearDown(model.dispose);
      await model.loadTrust();
      await model.loadHealth();

      await tester.pumpWidget(
        EmberApp(
          brightness: Brightness.light,
          home: SingleChildScrollView(
            padding: const EdgeInsets.all(Space.s16),
            child: HealthTab(model: model),
          ),
        ),
      );
      await tester.pump();

      await tester.ensureVisible(
        find.text("Enable this project's executable hooks"),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text("Enable this project's executable hooks"));
      await tester.pump();
      await tester.ensureVisible(find.text('Select all'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Select all'));
      await tester.pump();
      expect(find.text('Select all'), findsOneWidget);

      // Same project fingerprint and state, but the hook's script changed.
      hookFingerprint = 'fp-new';
      await model.loadTrust();
      await tester.pump();

      expect(find.text('Select all'), findsNothing);
      expect(
        find.text("Enable this project's executable hooks"),
        findsOneWidget,
      );
    },
  );

  testWidgets('pane shows a denied reason above an existing listing', (
    tester,
  ) async {
    final (bridge, client) = await newBridge(tester);
    final model = HooksModel(client, 'a-1');
    addTearDown(model.dispose);
    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json(_listReply(items: [_hookJson()])),
    );
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: HooksPane(model: model),
      ),
    );
    await settleIo(tester);

    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json({
        'enabled': true,
        'maxContinuations': 1,
        'errorCode': 'denied',
        'reason': 'personal overrides are disabled',
      }),
    );
    unawaited(model.toggle(source: 'project', id: 'fmt', enabled: true));
    await settleIo(tester);

    expect(find.text('personal overrides are disabled'), findsWidgets);
    expect(
      find.textContaining('Hook management is not available'),
      findsOneWidget,
    );
    expect(find.text('Format Go files'), findsOneWidget);
  });

  testWidgets('bulk decline only touches the hooks the search shows', (
    tester,
  ) async {
    final (bridge, client) = await newBridge(tester);
    final model = HooksModel(client, 'a-1');
    addTearDown(model.dispose);
    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json(
        _listReply(
          items: [
            _hookJson(
              id: 'fmt',
              name: 'Format Go files',
              state: 'changed',
              approval: 'needs review',
              fingerprint: 'fp-fmt',
            ),
            _hookJson(
              id: 'lint',
              name: 'Lint changed files',
              state: 'changed',
              approval: 'needs review',
              fingerprint: 'fp-lint',
            ),
          ],
        ),
      ),
    );
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: HooksPane(model: model),
      ),
    );
    await settleIo(tester);

    await tester.enterText(find.byType(EditableText).first, 'lint');
    await tester.pump();
    expect(find.text('Lint changed files'), findsOneWidget);
    expect(find.text('Format Go files'), findsNothing);

    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json(_listReply(items: [_hookJson(id: 'lint')])),
    );
    await tester.tap(find.text('Decline all'));
    await settleIo(tester);

    final body = jsonDecode(bridge.requests.last.body) as Map<String, dynamic>;
    final selections = body['hookSelections'] as List<dynamic>;
    expect(selections, hasLength(1));
    final only = selections.single as Map<String, dynamic>;
    expect(only['id'], 'lint');
    expect(only['decision'], 'decline');
  });

  testWidgets('editing a disabled hook preserves its description and state', (
    tester,
  ) async {
    final (bridge, client) = await newBridge(tester);
    final model = HooksModel(client, 'a-1');
    addTearDown(model.dispose);
    final original = _hookJson(
      id: 'fmt',
      name: 'Format Go files',
      state: 'disabled',
      description: 'Keeps the tree tidy',
      enabled: false,
    );
    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json(_listReply(items: [original])),
    );
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: HooksPane(model: model),
      ),
    );
    await settleIo(tester);

    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json(_listReply(items: [original])),
    );
    await tester.tap(find.text('Format Go files'));
    await settleIo(tester);
    await tester.tap(find.text('Edit'));
    await tester.pump();

    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json(_listReply(items: [original])),
    );
    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json(_listReply(items: [original])),
    );
    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json(_listReply(items: [original])),
    );
    await tester.ensureVisible(find.text('Save hook'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save hook'));
    await settleIo(tester);
    await settleIo(tester);

    final writes = [
      for (final request in bridge.requests)
        if ((jsonDecode(request.body) as Map<String, dynamic>)['action'] ==
                'validate' ||
            (jsonDecode(request.body) as Map<String, dynamic>)['action'] ==
                'save')
          jsonDecode(request.body) as Map<String, dynamic>,
    ];
    expect(writes.map((w) => w['action']), ['validate', 'save']);
    for (final write in writes) {
      final definition = write['definition'] as Map<String, dynamic>;
      expect(definition['description'], 'Keeps the tree tidy');
      expect(definition['enabled'], isFalse);
    }
    expect(find.text('Save hook'), findsNothing);
  });

  testWidgets('detail never shows an earlier hook for a different selection', (
    tester,
  ) async {
    final first = _hook(
      id: 'fmt',
      name: 'Format Go files',
      command: '.marshal/hooks/fmt.sh',
    );
    final second = _hook(
      id: 'lint',
      name: 'Lint changed files',
      command: '.marshal/hooks/lint.sh',
    );
    final model = HooksModel.fixture(
      listing: _listing(items: [first, second]),
      detail: HooksReply.fromJson({
        'revision': 'r-fixture',
        'visibility': 'normal',
        'enabled': true,
        'maxContinuations': 1,
        'items': [first.toJson()],
      }),
    );
    addTearDown(model.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: HooksPane(model: model),
      ),
    );
    await tester.pump();

    await tester.tap(find.text('Lint changed files'));
    await tester.pump();

    expect(find.text('Inspect'), findsOneWidget);
    expect(find.text('Lint changed files'), findsOneWidget);
    expect(find.text('Format Go files'), findsNothing);
    expect(find.textContaining('.marshal/hooks/lint.sh'), findsWidgets);
  });

  testWidgets('global settings save master, visibility and limit', (
    tester,
  ) async {
    final (bridge, client) = await newBridge(tester);
    final model = HooksModel(client, 'a-1');
    addTearDown(model.dispose);
    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json(_listReply(items: [_hookJson()])),
    );
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: HooksPane(model: model),
      ),
    );
    await settleIo(tester);

    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json({
        ..._listReply(items: [_hookJson()]),
        'visibility': 'detailed',
      }),
    );
    await tester.ensureVisible(find.text('detailed'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('detailed'));
    await settleIo(tester);
    var body = jsonDecode(bridge.requests.last.body) as Map<String, dynamic>;
    expect(body['action'], 'save');
    expect(body['scope'], 'global');
    expect(body['visibility'], 'detailed');

    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json({
        ..._listReply(items: [_hookJson()]),
        'visibility': 'detailed',
        'maxContinuations': 3,
      }),
    );
    await tester.ensureVisible(find.text('3'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('3'));
    await settleIo(tester);
    body = jsonDecode(bridge.requests.last.body) as Map<String, dynamic>;
    expect(body['action'], 'save');
    expect(body['scope'], 'global');
    expect(body['maxContinuations'], 3);

    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json({
        ..._listReply(items: [_hookJson()]),
        'enabled': false,
        'visibility': 'detailed',
        'maxContinuations': 3,
      }),
    );
    await tester.tap(find.byType(Toggle));
    await settleIo(tester);
    body = jsonDecode(bridge.requests.last.body) as Map<String, dynamic>;
    expect(body['action'], 'save');
    expect(body['scope'], 'global');
    expect(body['enabled'], isFalse);
  });

  testWidgets('unavailable state names the reason without broken age copy', (
    tester,
  ) async {
    final model = HooksModel.fixture(
      unavailable: true,
      error: 'a containerized agent cannot manage hooks',
    );
    addTearDown(model.dispose);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: HooksPane(model: model),
      ),
    );
    await tester.pump();

    expect(
      find.text('a containerized agent cannot manage hooks'),
      findsOneWidget,
    );
    expect(find.textContaining('now ago'), findsNothing);
  });

  testWidgets('a management request selects the named hook', (tester) async {
    final first = _hook(id: 'fmt', name: 'Format Go files');
    final second = _hook(
      id: 'lint',
      name: 'Lint changed files',
      command: '.marshal/hooks/lint.sh',
    );
    final model = HooksModel.fixture(listing: _listing(items: [first, second]));
    addTearDown(model.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: HooksPane(model: model),
      ),
    );
    await tester.pump();

    expect(find.text('Inspect'), findsNothing);
    model.requestOpen(source: 'project', id: 'lint');
    await tester.pump();
    await tester.pump();
    expect(find.text('Inspect'), findsOneWidget);
    expect(find.text('Lint changed files'), findsOneWidget);

    model.requestOpen();
    await tester.pump();
    await tester.pump();
    expect(find.text('Inspect'), findsNothing);
    expect(find.text('Format Go files'), findsOneWidget);
  });

  testWidgets('a transcript management link asks for the hooks pane', (
    tester,
  ) async {
    final model = HooksModel.fixture(
      listing: _listing(
        items: [_hook(id: 'lint', name: 'Lint changed files')],
      ),
    );
    addTearDown(model.dispose);
    final turn = WireNode.fromJson({
      'id': 'turn-4',
      'kind': 'turn',
      'children': ['m-1'],
      'blockedCompletion': {
        'turnId': 'turn-4',
        'cause': 'project:lint timed out',
        'freshness': 'changed',
        'failed': [
          {'source': 'project', 'id': 'lint', 'fingerprint': 'fp-1'},
        ],
        'changesKnown': true,
        'canRetry': true,
      },
    });
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Padding(
          padding: const EdgeInsets.all(Space.s16),
          child: HookTurn(turn: turn, hooks: model),
        ),
      ),
    );
    await tester.pump();

    await tester.tap(find.text('View hook'));
    expect(model.openRequest?.source, 'project');
    expect(model.openRequest?.id, 'lint');

    await tester.tap(find.text('Manage hooks'));
    expect(model.openRequest?.id, isNull);
  });

  testWidgets('New hook opens the editor and Back returns to the list', (
    tester,
  ) async {
    final model = HooksModel.fixture(
      listing: _listing(
        items: [_hook(id: 'fmt', name: 'Format Go files')],
      ),
    );
    addTearDown(model.dispose);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: HooksPane(model: model),
      ),
    );
    await tester.pump();

    await tester.tap(find.text('New hook'));
    await tester.pump();

    expect(find.text('Save hook'), findsOneWidget);
    expect(find.text('Validate'), findsOneWidget);
    expect(find.text('Scope'), findsOneWidget);
    // The list row is gone: the editor stands in its place.
    expect(find.textContaining('project:fmt'), findsNothing);

    await tester.tap(find.byTooltip('Back to hooks'));
    await tester.pump();
    expect(find.text('Save hook'), findsNothing);
    expect(find.text('Format Go files'), findsOneWidget);
  });

  testWidgets(
    'a project whose only hooks cannot be inspected still shows them',
    (tester) async {
      final sent = <HookTrustDecision>[];
      final model = trustModel(
        hooks: [
          _hook(
            id: 'broken',
            name: 'Broken hook',
            state: 'unavailable',
            approval: 'unavailable',
            fingerprint: '',
          ),
        ],
        write: (answer) async {
          sent.add(answer);
          return {
            'project': '/home/u/alpha',
            'daemon': 'unix:/tmp/d.sock',
            'state': 'trusted',
            'hasConfig': true,
            'fingerprint': 'fp-2',
            'files': <Object?>[],
            'hooks': <Object?>[],
          };
        },
      );
      addTearDown(model.dispose);
      await model.loadTrust();
      await model.loadHealth();

      await tester.pumpWidget(
        EmberApp(
          brightness: Brightness.light,
          home: SingleChildScrollView(
            padding: const EdgeInsets.all(Space.s16),
            child: HealthTab(model: model),
          ),
        ),
      );
      await tester.pump();

      expect(find.textContaining('1 command:'), findsOneWidget);
      expect(
        find.textContaining('Cannot be reviewed from Studio'),
        findsOneWidget,
      );
      expect(find.text("Enable this project's executable hooks"), findsNothing);

      await tester.ensureVisible(find.text('Trust permanently'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Trust permanently'));
      await settleIo(tester);

      expect(sent, hasLength(1));
      expect(sent.single.decision, 'trust_permanent');
      expect(sent.single.hookSelections ?? const <HookSelection>[], isEmpty);
      expect(model.trustError, isNull);
    },
  );

  model.ThreadRef hooksThread() => model.ThreadRef(
    host: 'local',
    id: 'a-1',
    project: '/home/u/alpha',
    title: 'Hooks',
    kind: model.ThreadKind.agent,
    status: model.ThreadStatus.running,
    headline: 'Managing hooks',
    lastActive: DateTime.utc(2026, 11, 17, 4, 10),
  );

  Future<void> pumpHooksThread(
    WidgetTester tester,
    HooksModel hooks,
    StackStore store,
  ) async {
    tester.view.physicalSize = const Size(900, 700);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    tester.platformDispatcher.accessibilityFeaturesTestValue =
        const FakeAccessibilityFeatures(disableAnimations: true);
    addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: ThreadScreen(
          thread: hooksThread(),
          store: store,
          view: ThreadViewState(),
          hooks: hooks,
        ),
      ),
    );
    await tester.pumpAndSettle();
  }

  testWidgets('the newest blocked turn is the one the pane reads', (
    tester,
  ) async {
    final (bridge, client) = await newBridge(tester);
    const path = '/api/agents/a-1/hooks';
    bridge.replyOnce('POST', path, _json(_listReply(items: [])));
    bridge.replyOnce('POST', path, _json(_listReply(items: [])));
    bridge.reply(
      'POST',
      path,
      _json({
        'enabled': true,
        'maxContinuations': 1,
        'revision': 'r1',
        'activity': <Object?>[],
        'totals': {
          'count': 0,
          'failures': 0,
          'timeouts': 0,
          'subsequentlyVerified': 0,
        },
        'blockedCompletion': {
          'turnId': 'turn-2',
          'cause': 'later block',
          'changesKnown': true,
          'canRetry': true,
        },
      }),
    );
    final model = HooksModel(client, 'a-1');
    addTearDown(model.dispose);
    final store = StackStore.seeded(
      StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: const ['turn:1', 'turn:2'],
        nodes: [
          WireNode.fromJson({
            'id': 'turn:1',
            'kind': 'turn',
            'children': ['msg:1'],
            'blockedCompletion': {
              'turnId': 'turn-1',
              'cause': 'earlier block',
              'changesKnown': true,
              'canRetry': true,
            },
          }),
          const WireNode(
            id: 'msg:1',
            kind: 'message',
            parent: 'turn:1',
            message: WireMessage(role: 'assistant', content: 'first'),
          ),
          WireNode.fromJson({
            'id': 'turn:2',
            'kind': 'turn',
            'children': ['msg:2'],
            'blockedCompletion': {
              'turnId': 'turn-2',
              'cause': 'later block',
              'changesKnown': true,
              'canRetry': true,
            },
          }),
          const WireNode(
            id: 'msg:2',
            kind: 'message',
            parent: 'turn:2',
            message: WireMessage(role: 'assistant', content: 'second'),
          ),
        ],
      ),
    );
    await pumpHooksThread(tester, model, store);

    await tester.tap(find.widgetWithText(Btn, 'Hooks'));
    await settleIo(tester);

    final reads = [
      for (final r in bridge.requests)
        if ((jsonDecode(r.body) as Map<String, dynamic>)['action'] ==
            'activity')
          (jsonDecode(r.body) as Map<String, dynamic>)['turnId'],
    ];
    expect(reads, contains('turn-2'));
    expect(reads, isNot(contains('turn-1')));
  });

  testWidgets('a refused test clears the earlier preview result', (
    tester,
  ) async {
    final (bridge, client) = await newBridge(tester);
    const path = '/api/agents/a-1/hooks';
    bridge.reply('POST', path, _json(_listReply(items: [_hookJson()])));
    final model = HooksModel(client, 'a-1');
    addTearDown(model.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: HooksPane(model: model),
      ),
    );
    await settleIo(tester);
    bridge.reply('POST', path, _json(_listReply(items: [_hookJson()])));
    await tester.tap(find.text('Format Go files'));
    await settleIo(tester);

    bridge.reply(
      'POST',
      path,
      _json({
        'enabled': true,
        'maxContinuations': 1,
        'revision': 'r1',
        'result': {'matched': true, 'decision': 'allow', 'category': 'preview'},
      }),
    );
    await tester.ensureVisible(find.text('Preview sample'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Preview sample'));
    await settleIo(tester);
    expect(find.text('Matched'), findsOneWidget);

    // A refused test evaluated nothing: the preview result must not sit
    // under the refusal.
    bridge.reply(
      'POST',
      path,
      _json({
        'enabled': true,
        'maxContinuations': 1,
        'errorCode': 'denied',
        'reason': 'hook is not enabled or approved',
      }),
    );
    await tester.ensureVisible(find.text('Test hook'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Test hook'));
    await tester.pump();
    await tester.ensureVisible(find.text('Run test for real'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Run test for real'));
    await settleIo(tester);

    expect(find.textContaining('Hook error'), findsOneWidget);
    expect(find.text('Matched'), findsNothing);
  });

  testWidgets(
    'a hook finding during a hook action re-reads the list when idle',
    (tester) async {
      final (bridge, client) = await newBridge(tester);
      const path = '/api/agents/a-1/hooks';
      bridge.replyOnce('POST', path, _json(_listReply(items: [])));
      // The second list read waits so the action is still in flight when the
      // transcript changes.
      bridge.replyOnce('POST', path, _json(_listReply(items: [])));
      final model = HooksModel(client, 'a-1');
      addTearDown(model.dispose);
      final store = StackStore.seeded(
        const StackSnapshot(
          sessionID: 's-1',
          rev: 1,
          roots: ['turn:1'],
          nodes: [
            WireNode(id: 'turn:1', kind: 'turn', children: ['msg:1']),
            WireNode(
              id: 'msg:1',
              kind: 'message',
              parent: 'turn:1',
              message: WireMessage(role: 'assistant', content: 'first'),
            ),
          ],
        ),
      );
      await pumpHooksThread(tester, model, store);
      await settleIo(tester);

      int lists() => bridge.requests
          .where(
            (r) =>
                (jsonDecode(r.body) as Map<String, dynamic>)['action'] ==
                'list',
          )
          .length;
      final before = lists();

      // Hold the model busy with an inspect whose reply lands after the store
      // update.
      bridge.replyOnce(
        'POST',
        path,
        _json(
          _listReply(items: [_hookJson()]),
          200,
          const Duration(milliseconds: 150),
        ),
      );
      unawaited(model.inspect('project', 'fmt'));
      await tester.pump();

      store.onUpdate({
        'kind': 'stack_patch',
        'rev': 2,
        'baseRev': 1,
        'roots': ['turn:1', 'turn:2'],
        'upsert': [
          {
            'id': 'turn:2',
            'kind': 'turn',
            'children': ['msg:2'],
            'hookEvidence': {
              'summary': 'passed',
              'freshness': 'fresh',
              'changesKnown': true,
            },
          },
          {
            'id': 'msg:2',
            'kind': 'message',
            'parent': 'turn:2',
            'message': {'role': 'assistant', 'content': 'second'},
          },
        ],
      });
      await tester.pump();
      // The store changed while busy: no list yet, and the change is not lost.
      expect(lists(), before);
      await settleIo(tester);
      expect(lists(), greaterThan(before));
    },
  );

  testWidgets('a refreshed review whose approval changed resets the ticks', (
    tester,
  ) async {
    final sent = <HookTrustDecision>[];
    var approval = 'approved';
    final model = ProjectModel(
      root: '/home/u/alpha',
      name: 'alpha',
      read: () async => ProjectSettingsVersion(
        settings: const ProjectSettings(intake: ProjectIntake()),
        etag: '',
      ),
      write: (settings, etag) async =>
          ProjectSettingsVersion(settings: settings, etag: etag ?? ''),
      now: () => DateTime.utc(2026, 11, 17, 4, 12),
      readTrust: () async => {
        'project': '/home/u/alpha',
        'daemon': 'unix:/tmp/d.sock',
        'state': 'untrusted',
        'hasConfig': true,
        'fingerprint': 'fp-1',
        'files': <Object?>[],
        'hooks': [
          _hookJson(
            id: 'fmt',
            state: 'enabled',
            approval: approval,
            fingerprint: 'fp-fmt',
          ),
        ],
      },
      writeTrust: (answer) async {
        sent.add(answer);
        return {
          'project': '/home/u/alpha',
          'daemon': 'unix:/tmp/d.sock',
          'state': 'trusted',
          'hasConfig': true,
          'fingerprint': 'fp-1',
          'files': <Object?>[],
          'hooks': <Object?>[],
        };
      },
      readHealth: () async => ProjectHealth.fromJson({
        'gateRunnable': 'yes',
        'mirrorFresh': <Object?>[],
        'orphanWorktrees': <Object?>[],
        'trust': 'trusted',
        'verify': {'build': '', 'test': ''},
      }),
    );
    addTearDown(model.dispose);
    await model.loadTrust();
    await model.loadHealth();

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SingleChildScrollView(
          padding: const EdgeInsets.all(Space.s16),
          child: HealthTab(model: model),
        ),
      ),
    );
    await tester.pump();

    // The owner declined the hook elsewhere and the review is refreshed with
    // the same fingerprint but a new approval word: the row must not stay
    // ticked and send approve for a hook that was declined.
    approval = 'declined';
    await model.loadTrust();
    await tester.pump();

    await tester.ensureVisible(
      find.text('Enable this project\'s executable hooks'),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Enable this project\'s executable hooks'));
    await tester.pump();
    await tester.ensureVisible(find.text('Trust permanently'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Trust permanently'));
    await settleIo(tester);

    expect(sent, hasLength(1));
    final selections = sent.single.hookSelections!;
    expect(selections.single.id, 'fmt');
    expect(selections.single.decision, 'decline');
  });

  testWidgets('a new turn with hook findings refreshes the hook list', (
    tester,
  ) async {
    final (bridge, client) = await newBridge(tester);
    const path = '/api/agents/a-1/hooks';
    bridge.replyOnce('POST', path, _json(_listReply(items: [])));
    bridge.reply('POST', path, _json(_listReply(items: [])));
    final model = HooksModel(client, 'a-1');
    addTearDown(model.dispose);
    final store = StackStore.seeded(
      const StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: ['turn:1'],
        nodes: [
          WireNode(id: 'turn:1', kind: 'turn', children: ['msg:1']),
          WireNode(
            id: 'msg:1',
            kind: 'message',
            parent: 'turn:1',
            message: WireMessage(role: 'assistant', content: 'first'),
          ),
        ],
      ),
    );
    await pumpHooksThread(tester, model, store);
    await settleIo(tester);

    int lists() => bridge.requests
        .where(
          (r) =>
              (jsonDecode(r.body) as Map<String, dynamic>)['action'] == 'list',
        )
        .length;
    final before = lists();

    // A new turn lands with hook evidence: the list is read again so the
    // review count and Needs review group are current.
    store.onUpdate({
      'kind': 'stack_patch',
      'rev': 2,
      'baseRev': 1,
      'roots': ['turn:1', 'turn:2'],
      'upsert': [
        {
          'id': 'turn:2',
          'kind': 'turn',
          'children': ['msg:2'],
          'hookEvidence': {
            'summary': 'passed',
            'freshness': 'fresh',
            'changesKnown': true,
          },
        },
        {
          'id': 'msg:2',
          'kind': 'message',
          'parent': 'turn:2',
          'message': {'role': 'assistant', 'content': 'second'},
        },
      ],
    });
    await settleIo(tester);

    expect(lists(), greaterThan(before));
  });
}
