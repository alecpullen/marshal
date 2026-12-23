import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart'
    show BridgeClient, ProjectSettingsVersion;
import 'package:marshal_app/src/client/contract.g.dart' as contract;
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/project_friction_model.dart';
import 'package:marshal_app/src/model/project_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/project/project_friction_view.dart';
import 'package:marshal_app/src/ui/project/project_page.dart';

/// The moment the fixtures are measured against.
final _now = DateTime.utc(2026, 12, 23, 10);

/// A transport a test scripts per request: it records each request and lets
/// the handler answer, throw or leave a future pending.
class _FrictionTransport implements Transport {
  _FrictionTransport(this.handler);

  Future<Response> Function(Request request) handler;
  final List<Request> requests = [];

  @override
  Future<Response> send(Request request) {
    requests.add(request);
    return handler(request);
  }

  @override
  Stream<String> lines(Request request) =>
      throw StateError('project friction opens no stream');
}

Response _json(Map<String, Object?> body, {int status = 200}) => Response(
  status: status,
  headers: const {'content-type': 'application/json'},
  body: jsonEncode(body),
);

BridgeFailure _failure(int status, String code, String message) =>
    BridgeFailure(status, message, code: code);

Map<String, Object?> _refJson(String session) => {
  'sessionId': session,
  'revision': 'rev-$session',
  'signal': 'tool_call_parse_failure',
  'index': 0,
  'scope': 'box\n/home/u/alpha',
};

Map<String, Object?> _bucketJson(
  String signal, {
  required int covered,
  required int affected,
  required int occurrences,
  List<Map<String, Object?>> examples = const [],
}) => {
  'signal': signal,
  'covered': covered,
  'affected': affected,
  'occurrences': occurrences,
  'examples': examples,
};

Map<String, Object?> _reviewJson({
  int sampled = 12,
  List<Map<String, Object?>>? buckets,
}) => {
  'reviewedAt': '2026-12-23T10:00:00Z',
  'sampled': sampled,
  'buckets':
      buckets ??
      [
        _bucketJson(
          'tool_call_parse_failure',
          covered: 12,
          affected: 2,
          occurrences: 5,
          examples: [_refJson('s-b'), _refJson('s-a')],
        ),
        _bucketJson(
          'tool_call_output_limit',
          covered: 12,
          affected: 0,
          occurrences: 0,
        ),
      ],
};

Map<String, Object?> _excerptJson({
  bool available = true,
  String session = 's-b',
}) => {
  'available': available,
  if (available) ...{
    'sessionId': session,
    'reportedAt': '2026-12-23T09:30:00Z',
    'signal': 'tool_call_parse_failure',
    'count': 3,
    'detail': 'tool-call parse failure',
  },
};

Future<void> _pump(
  WidgetTester tester,
  ProjectFrictionModel model, {
  String hostLabel = 'box',
  String projectLabel = 'alpha',
}) async {
  await tester.pumpWidget(
    EmberApp(
      brightness: Brightness.light,
      home: ProjectFrictionView(
        model: model,
        hostLabel: hostLabel,
        projectLabel: projectLabel,
      ),
    ),
  );
  await tester.pumpAndSettle();
}

void main() {
  testWidgets('coverage is not the sample size', (tester) async {
    final transport = _FrictionTransport((request) async {
      if (request.path == '/api/projects/friction') {
        return _json(
          _reviewJson(
            sampled: 12,
            buckets: [
              _bucketJson(
                'tool_call_parse_failure',
                covered: 6,
                affected: 2,
                occurrences: 5,
                examples: [_refJson('s-b'), _refJson('s-a')],
              ),
              _bucketJson(
                'tool_call_output_limit',
                covered: 4,
                affected: 0,
                occurrences: 0,
              ),
            ],
          ),
        );
      }
      if (request.path == '/api/projects/friction/example') {
        return _json(_excerptJson());
      }
      throw StateError('unexpected path ${request.path}');
    });
    final model = ProjectFrictionModel(
      client: BridgeClient(transport),
      project: '/home/u/alpha',
    );
    await _pump(tester, model);

    expect(find.textContaining('alpha · box'), findsWidgets);
    expect(
      find.textContaining('Sampled 12 recent transcripts'),
      findsOneWidget,
    );
    // Coverage is shown per signal and is not the sample size.
    expect(
      find.text('6 of 12 sampled transcripts had usable evidence'),
      findsOneWidget,
    );
    expect(
      find.text('4 of 12 sampled transcripts had usable evidence'),
      findsOneWidget,
    );
    expect(find.textContaining('Partial coverage'), findsOneWidget);
    expect(
      find.textContaining('Recurring: 2 affected transcripts, 5 recorded'),
      findsOneWidget,
    );
    expect(
      find.textContaining('No recurrence in the reports reviewed.'),
      findsOneWidget,
    );
    // Only recurring signals show inspectable session identifiers.
    expect(find.text('Transcript s-b'), findsOneWidget);
    expect(find.text('Transcript s-a'), findsOneWidget);
    expect(find.text('Inspect'), findsNWidgets(2));

    await tester.tap(find.text('Inspect').first);
    await tester.pumpAndSettle();
    expect(find.textContaining('Transcript s-b'), findsWidgets);
    expect(
      find.textContaining('Reported 2026-12-23T09:30:00Z'),
      findsOneWidget,
    );
    expect(find.text('Recorded occurrences: 3'), findsOneWidget);
    expect(find.text('tool-call parse failure'), findsOneWidget);
    expect(find.text('Back to review'), findsOneWidget);

    await tester.tap(find.text('Back to review'));
    await tester.pumpAndSettle();
    expect(
      find.textContaining('Recurring: 2 affected transcripts'),
      findsOneWidget,
    );
  });

  testWidgets('single-session repetition is not recurring', (tester) async {
    final transport = _FrictionTransport((request) async {
      if (request.path == '/api/projects/friction') {
        return _json(
          _reviewJson(
            sampled: 3,
            buckets: [
              _bucketJson(
                'tool_call_parse_failure',
                covered: 3,
                affected: 1,
                occurrences: 9,
              ),
              _bucketJson(
                'tool_call_output_limit',
                covered: 3,
                affected: 0,
                occurrences: 0,
              ),
            ],
          ),
        );
      }
      throw StateError('unexpected path ${request.path}');
    });
    final model = ProjectFrictionModel(
      client: BridgeClient(transport),
      project: '/home/u/alpha',
    );
    await _pump(tester, model);

    expect(
      find.textContaining('No recurrence in the reports reviewed.'),
      findsNWidgets(2),
    );
    expect(
      find.textContaining('1 affected transcript, 9 recorded occurrences'),
      findsOneWidget,
    );
    expect(find.text('Inspect'), findsNothing);

    // Fewer than two usable sessions is insufficient evidence, not a pass.
    final thin = _FrictionTransport((request) async {
      if (request.path == '/api/projects/friction') {
        return _json(
          _reviewJson(
            sampled: 1,
            buckets: [
              _bucketJson(
                'tool_call_parse_failure',
                covered: 1,
                affected: 1,
                occurrences: 9,
              ),
            ],
          ),
        );
      }
      throw StateError('unexpected path ${request.path}');
    });
    final thinModel = ProjectFrictionModel(
      client: BridgeClient(thin),
      project: '/home/u/alpha',
    );
    await _pump(tester, thinModel);
    expect(
      find.text('Insufficient evidence to assess recurrence.'),
      findsOneWidget,
    );
    expect(find.text('Inspect'), findsNothing);

    // No accessible sessions is its own state, not an empty review.
    final none = _FrictionTransport((request) async {
      if (request.path == '/api/projects/friction') {
        return _json(_reviewJson(sampled: 0, buckets: const []));
      }
      throw StateError('unexpected path ${request.path}');
    });
    final noneModel = ProjectFrictionModel(
      client: BridgeClient(none),
      project: '/home/u/alpha',
    );
    await _pump(tester, noneModel);
    expect(
      find.textContaining(
        'No accessible transcripts in this project to review',
      ),
      findsOneWidget,
    );
  });

  testWidgets('stale review or detail cannot cross scope', (tester) async {
    final firstReview = Completer<Response>();
    final secondReview = Completer<Response>();
    var reviewCalls = 0;
    final staleDetail = Completer<Response>();
    final transport = _FrictionTransport((request) {
      if (request.path == '/api/projects/friction') {
        reviewCalls++;
        if (reviewCalls == 1) return firstReview.future;
        if (reviewCalls == 2) return secondReview.future;
        return Future.value(_json(_reviewJson()));
      }
      if (request.path == '/api/projects/friction/example') {
        return staleDetail.future;
      }
      throw StateError('unexpected path ${request.path}');
    });
    final model = ProjectFrictionModel(
      client: BridgeClient(transport),
      project: '/home/u/alpha',
    );

    // Entry starts the first review; a Refresh supersedes it before it lands.
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: ProjectFrictionView(
          model: model,
          hostLabel: 'box',
          projectLabel: 'alpha',
        ),
      ),
    );
    await tester.pump();
    final superseded = model.refresh();
    secondReview.complete(
      _json(
        _reviewJson(
          buckets: [
            _bucketJson(
              'tool_call_parse_failure',
              covered: 12,
              affected: 2,
              occurrences: 5,
              examples: [_refJson('s-new')],
            ),
          ],
        ),
      ),
    );
    await superseded;
    await tester.pumpAndSettle();
    firstReview.complete(
      _json(
        _reviewJson(
          buckets: [
            _bucketJson(
              'tool_call_parse_failure',
              covered: 12,
              affected: 2,
              occurrences: 5,
              examples: [_refJson('s-old')],
            ),
          ],
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('Transcript s-new'), findsOneWidget);
    expect(find.text('Transcript s-old'), findsNothing);

    // Closing a detail invalidates its pending read: no excerpt text appears.
    await tester.tap(find.text('Inspect'));
    await tester.pump();
    await tester.tap(find.text('Back to review'));
    await tester.pump();
    staleDetail.complete(_json(_excerptJson(session: 's-new')));
    await tester.pumpAndSettle();
    expect(find.textContaining('Reported'), findsNothing);
    expect(find.text('Transcript s-new'), findsOneWidget);

    // A confirmed unavailable source offers a fresh review and keeps no text.
    transport.handler = (request) async {
      if (request.path == '/api/projects/friction/example') {
        return _json(_excerptJson(available: false));
      }
      if (request.path == '/api/projects/friction') {
        return _json(_reviewJson());
      }
      throw StateError('unexpected path ${request.path}');
    };
    await tester.tap(find.text('Inspect'));
    await tester.pumpAndSettle();
    expect(find.textContaining('Source unavailable'), findsOneWidget);
    expect(find.text('Fresh review'), findsOneWidget);
    await tester.tap(find.text('Fresh review'));
    await tester.pumpAndSettle();
    expect(
      find.textContaining('Recurring: 2 affected transcripts'),
      findsOneWidget,
    );

    // Disconnect hides the result and detail until a successful review.
    model.disconnect();
    await tester.pumpAndSettle();
    expect(find.textContaining('Disconnected'), findsOneWidget);
    expect(find.textContaining('Recurring'), findsNothing);
    expect(model.review, isNull);
    expect(model.detail, isNull);
    await tester.tap(find.text('Try again'));
    await tester.pumpAndSettle();
    expect(
      find.textContaining('Recurring: 2 affected transcripts'),
      findsOneWidget,
    );

    // A failed review shows an error and Retry, never the last result.
    transport.handler = (request) async =>
        throw _failure(502, 'retryable', 'The review could not be read.');
    await tester.tap(find.text('Refresh'));
    await tester.pumpAndSettle();
    expect(
      find.textContaining('The review could not be read.'),
      findsOneWidget,
    );
    expect(find.textContaining('Recurring'), findsNothing);
    transport.handler = (request) async => _json(_reviewJson());
    await tester.tap(find.text('Try again'));
    await tester.pumpAndSettle();
    expect(
      find.textContaining('Recurring: 2 affected transcripts'),
      findsOneWidget,
    );

    // A disposed (prior-scope) model ignores a late reply.
    final late = Completer<Response>();
    transport.handler = (request) => late.future;
    final oldScope = ProjectFrictionModel(
      client: BridgeClient(transport),
      project: '/home/u/alpha',
    );
    final pending = oldScope.refresh();
    oldScope.dispose();
    late.complete(_json(_reviewJson()));
    await pending;
    expect(oldScope.review, isNull);
  });

  testWidgets('project page opens the friction review under its scope', (
    tester,
  ) async {
    final built = <String>[];
    final models = <ProjectFrictionModel>[];
    final transport = _FrictionTransport(
      (request) async => _json(_reviewJson()),
    );
    ProjectFrictionModel build(String host, String root) {
      built.add('$host:$root');
      final model = ProjectFrictionModel(
        client: BridgeClient(transport),
        project: root,
      );
      models.add(model);
      return model;
    }

    ProjectModel projectModel(String root, String name) => ProjectModel(
      root: root,
      name: name,
      now: () => _now,
      read: () async => ProjectSettingsVersion(
        settings: contract.ProjectSettings.fromJson(const {'mode': 'act'}),
        etag: 'v1',
      ),
      write: (next, etag) async =>
          ProjectSettingsVersion(settings: next, etag: 'v2'),
      readHealth: () async => contract.ProjectHealth.fromJson(const {
        'trust': 'trusted',
        'gateRunnable': 'yes',
        'mirrorFresh': <Object?>[],
        'orphanWorktrees': <Object?>[],
      }),
      readRuns: () async => const <contract.RunListEntry>[],
    );

    tester.view.physicalSize = const Size(1440, 1600);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: ProjectPage(
          model: projectModel('/home/u/alpha', 'alpha'),
          hostLabel: 'box',
          now: _now,
          frictionFor: build,
        ),
      ),
    );
    await tester.pump();
    await tester.tap(find.text('Review harness friction'));
    await tester.pumpAndSettle();
    expect(built, ['box:/home/u/alpha']);
    expect(find.textContaining('alpha · box'), findsWidgets);
    expect(
      find.textContaining('Sampled 12 recent transcripts'),
      findsOneWidget,
    );

    // Switching host/project disposes the scope's model and closes the sheet.
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: ProjectPage(
          model: projectModel('/home/u/beta', 'beta'),
          hostLabel: 'studio',
          now: _now,
          frictionFor: build,
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(() => models.first.addListener(() {}), throwsFlutterError);
    expect(find.text('Sampled 12 recent transcripts'), findsNothing);
    expect(find.textContaining('alpha · box'), findsNothing);

    await tester.tap(find.text('Review harness friction'));
    await tester.pumpAndSettle();
    expect(built, ['box:/home/u/alpha', 'studio:/home/u/beta']);
    expect(find.textContaining('beta · studio'), findsWidgets);
  });
}
