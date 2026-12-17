import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/library_model.dart';
import 'package:marshal_app/src/model/per_host.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/library/memory_tab.dart';

import '../support/screens.dart' show screens;

/// A transport whose promotion waits until the test answers it, so a
/// promotion can be in flight while the tab is switched to another project.
class _Deferred implements Transport {
  _Deferred(this._replies);

  final Map<String, Response> _replies;
  final posted = Completer<Response>();

  @override
  Future<Response> send(Request request) async {
    if (request.method == 'POST') return posted.future;
    return _replies['${request.method} ${request.path}'] ??
        Response(status: 404, body: jsonEncode({'error': 'no canned route'}));
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

/// Library's Memory tab names the project whose memory it lists, opens on the
/// one the person was last in, and can show another (access finding 6).
void main() {
  ProjectStatus project(String root) => ProjectStatus(
    id: 'p-$root',
    root: root,
    available: true,
    trust: TrustState.trustTrusted,
    isolation: 'available',
  );

  MemoryEntry entry(String content) => MemoryEntry(
    id: content.length,
    kind: 'fact',
    content: content,
    confidence: 'confirmed',
    createdAt: '2026-11-17T03:00:00Z',
    updatedAt: '2026-11-17T03:05:00Z',
  );

  /// The models the Library place keeps: one per project, built and loaded
  /// when a project is asked for, as `_Library` does at `main.dart`.
  ForProject<MemoryModel> store({
    List<MemorySuggestion> suggestions = const [],
  }) => ForProject<MemoryModel>((root) {
    final model = MemoryModel.fixture(
      [entry('what $root learned')],
      project: root,
      suggestions: suggestions,
    );
    unawaited(model.load());
    return model;
  }, dispose: (model) => model.dispose());

  Widget show(
    ForProject<MemoryModel> models,
    String first, {
    List<String> projects = const [],
  }) => EmberApp(
    brightness: Brightness.light,
    home: MemoryTab(
      model: models.of(first)!,
      project: first,
      projects: projects.isEmpty ? [first] : projects,
      modelFor: models.of,
    ),
  );

  MemorySuggestion suggestion() => const MemorySuggestion(
    memoryID: 7,
    matchProjectRoot: '/home/u/other',
    suggestedScope: 'global',
  );

  test('memory opens on the project last opened on that host', () {
    final projects = [project('/home/u/alpha'), project('/home/u/beta')];

    // Last time the person was in beta, on this host: that is where a section
    // scoped to one opens, rather than on whichever the host lists first.
    expect(
      projectForHost(
        projects,
        host: 'local',
        last: (host: 'local', project: '/home/u/beta'),
      ),
      '/home/u/beta',
    );

    // Nothing remembered, or remembered for another host: the host's first.
    expect(projectForHost(projects, host: 'local'), '/home/u/alpha');
    expect(
      projectForHost(
        projects,
        host: 'local',
        last: (host: 'studio', project: '/home/u/beta'),
      ),
      '/home/u/alpha',
    );

    // A remembered project the host no longer lists names none of them.
    expect(
      projectForHost(
        projects,
        host: 'local',
        last: (host: 'local', project: '/home/u/gone'),
      ),
      '/home/u/alpha',
    );
    expect(projectForHost(const [], host: 'local'), '');
  });

  testWidgets('the tab names its project', (tester) async {
    await tester.pumpWidget(
      show(
        store(),
        '/home/u/alpha',
        projects: ['/home/u/alpha', '/home/u/beta'],
      ),
    );
    await tester.pumpAndSettle();

    expect(find.text('Project'), findsOneWidget);
    expect(find.text('alpha'), findsOneWidget);
    expect(find.text('what /home/u/alpha learned'), findsOneWidget);
  });

  testWidgets('choosing a project reads its memory', (tester) async {
    await tester.pumpWidget(
      show(
        store(),
        '/home/u/alpha',
        projects: ['/home/u/alpha', '/home/u/beta'],
      ),
    );
    await tester.pumpAndSettle();

    await tester.tap(find.text('alpha'));
    await tester.pumpAndSettle();
    // The menu offers the host's projects, and marks the one shown.
    expect(find.text('beta'), findsOneWidget);
    expect(find.text('Showing'), findsOneWidget);

    await tester.tap(find.text('beta'));
    await tester.pumpAndSettle();

    // The tab now names, and reads, the project that was chosen: the rows are
    // beta's, not alpha's under beta's name.
    expect(find.text('beta'), findsOneWidget);
    expect(find.text('alpha'), findsNothing);
    expect(find.text('what /home/u/beta learned'), findsOneWidget);
    expect(find.text('what /home/u/alpha learned'), findsNothing);
  });

  testWidgets('one project offers no menu', (tester) async {
    await tester.pumpWidget(show(store(), '/home/u/alpha'));
    await tester.pumpAndSettle();

    expect(find.text('Project'), findsOneWidget);
    expect(find.text('alpha'), findsOneWidget);
    // Nothing to choose from: the row states the project and opens nothing.
    await tester.tap(find.text('alpha'));
    await tester.pumpAndSettle();
    expect(find.text('Cancel'), findsNothing);
  });

  testWidgets('a replaced project is followed', (tester) async {
    final models = store();
    Widget tab(String root) => EmberApp(
      brightness: Brightness.light,
      home: MemoryTab(
        model: models.of(root)!,
        project: root,
        projects: const ['/home/u/alpha', '/home/u/beta'],
        modelFor: models.of,
      ),
    );

    await tester.pumpWidget(tab('/home/u/alpha'));
    await tester.pumpAndSettle();
    expect(find.text('what /home/u/alpha learned'), findsOneWidget);

    // The place is rebuilt with another project: the tab follows the widget
    // it is given then rather than reading the project it was first given.
    await tester.pumpWidget(tab('/home/u/beta'));
    await tester.pumpAndSettle();

    expect(find.text('beta'), findsOneWidget);
    expect(find.text('what /home/u/beta learned'), findsOneWidget);
    expect(find.text('what /home/u/alpha learned'), findsNothing);
  });

  testWidgets('the gallery memory menu lists the chosen project', (
    tester,
  ) async {
    final library = screens
        .firstWhere((screen) => screen.name == 'library · memory')
        .ready();
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: library),
    );
    await tester.pumpAndSettle();

    // The gallery fixture keeps one model per project: choosing another
    // project lists, and names, that project's memory rather than the first's.
    await tester.tap(find.text('marshal'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('other'));
    await tester.pumpAndSettle();

    expect(find.text('other'), findsOneWidget);
    expect(find.text('The studio builds on Flutter 3.50'), findsOneWidget);
    expect(find.text('The gate runs on Go 1.24'), findsNothing);
  });

  testWidgets('a project switch clears an open promotion confirmation', (
    tester,
  ) async {
    await tester.pumpWidget(
      show(
        store(suggestions: [suggestion()]),
        '/home/u/alpha',
        projects: ['/home/u/alpha', '/home/u/beta'],
      ),
    );
    await tester.pumpAndSettle();

    await tester.tap(find.text('Promote'));
    await tester.pumpAndSettle();
    expect(find.text('Promote this memory to global?'), findsOneWidget);

    // Choosing another project from the menu drops the confirmation that
    // belonged to the previous one: nothing of alpha's is still offered.
    await tester.tap(find.text('alpha'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('beta'));
    await tester.pumpAndSettle();

    expect(find.text('Promote this memory to global?'), findsNothing);
    expect(find.text('what /home/u/beta learned'), findsOneWidget);
  });

  testWidgets('a promotion in flight is dropped when the project changes', (
    tester,
  ) async {
    final transport = _Deferred({
      'GET /api/library/memory/suggestions': Response(
        status: 200,
        body: jsonEncode({
          'suggestions': [
            {
              'memoryId': 7,
              'matchProjectRoot': '/home/u/other',
              'suggestedScope': 'global',
            },
          ],
        }),
      ),
      'GET /api/library/memory': Response(
        status: 200,
        body: jsonEncode({
          'entries': [
            {
              'id': 7,
              'kind': 'fact',
              'content': 'The gate runs on Go 1.24',
              'confidence': 'confirmed',
              'createdAt': '2026-11-17T03:00:00Z',
              'updatedAt': '2026-11-17T03:05:00Z',
              'scope': 'project',
            },
          ],
        }),
      ),
    });
    final alpha = MemoryModel(
      BridgeClient(transport),
      project: '/home/u/alpha',
    );
    addTearDown(alpha.dispose);
    await alpha.load();
    final beta = MemoryModel.fixture(
      [entry('what /home/u/beta learned')],
      project: '/home/u/beta',
      suggestions: [suggestion()],
    );
    addTearDown(beta.dispose);
    unawaited(beta.load());
    final models = ForProject<MemoryModel>(
      (root) => root == '/home/u/alpha' ? alpha : beta,
      dispose: (model) {},
    );

    await tester.pumpWidget(
      show(
        models,
        '/home/u/alpha',
        projects: ['/home/u/alpha', '/home/u/beta'],
      ),
    );
    await tester.pumpAndSettle();

    await tester.tap(find.text('Promote'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Promote it'));
    await tester.pump();

    // alpha's promotion is now in flight; the person switches to beta.
    await tester.tap(find.text('alpha'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('beta'));
    await tester.pumpAndSettle();

    // beta starts idle: its own promotion row is not held disabled by
    // alpha's request.
    await tester.tap(find.text('Promote'));
    await tester.pumpAndSettle();
    expect(find.text('Promote this memory to global?'), findsOneWidget);

    // alpha's promotion then fails. Its failure belongs to alpha: it is not
    // drawn in beta's header, and beta's confirmation stays open.
    transport.posted.complete(
      const Response(status: 500, body: '{"error":"the agent refused"}'),
    );
    await tester.pumpAndSettle();
    expect(find.text('the agent refused'), findsNothing);
    expect(find.text('Promote this memory to global?'), findsOneWidget);
  });
}
