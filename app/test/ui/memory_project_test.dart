import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/library_model.dart';
import 'package:marshal_app/src/model/per_host.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/library/memory_tab.dart';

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
  ForProject<MemoryModel> store() => ForProject<MemoryModel>((root) {
    final model = MemoryModel.fixture([
      entry('what $root learned'),
    ], project: root);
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
}
