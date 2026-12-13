import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/library_model.dart';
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

  MemoryModel model(String root) =>
      MemoryModel.fixture(const [], project: root);

  Widget show(MemoryModel first, {List<String> projects = const []}) =>
      EmberApp(
        brightness: Brightness.light,
        home: MemoryTab(
          model: first,
          project: first.project,
          projects: projects.isEmpty ? [first.project] : projects,
          modelFor: (root) => model(root),
        ),
      );

  test('memory opens on the project last opened on that host', () {
    final projects = [
      project('/home/u/alpha'),
      project('/home/u/beta'),
    ];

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
        model('/home/u/alpha'),
        projects: ['/home/u/alpha', '/home/u/beta'],
      ),
    );
    await tester.pumpAndSettle();

    expect(find.text('Project'), findsOneWidget);
    expect(find.text('alpha'), findsOneWidget);
  });

  testWidgets('choosing a project reads its memory', (tester) async {
    await tester.pumpWidget(
      show(
        model('/home/u/alpha'),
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

    // The tab now names, and reads, the project that was chosen.
    expect(find.text('beta'), findsOneWidget);
    expect(find.text('alpha'), findsNothing);
  });

  testWidgets('one project offers no menu', (tester) async {
    await tester.pumpWidget(show(model('/home/u/alpha')));
    await tester.pumpAndSettle();

    expect(find.text('Project'), findsOneWidget);
    expect(find.text('alpha'), findsOneWidget);
    // Nothing to choose from: the row states the project and opens nothing.
    await tester.tap(find.text('alpha'));
    await tester.pumpAndSettle();
    expect(find.text('Cancel'), findsNothing);
  });
}
