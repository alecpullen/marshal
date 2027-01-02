import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';
import 'package:marshal_app/src/ui/shell/sidebar.dart';

import '../../support/fake_services.dart';
import '../../support/screens.dart' show shellHosts, shellNavFor, shellNow;
import '../../support/studio_app.dart';

/// The labelled sidebar (Studio redesign D5): 212 wide, the workspace name
/// and places, the projects, and the hosts at its foot; the rail between
/// `Layout.narrow` and `Layout.medium`.
void main() {
  Widget sidebarAt(
    Place place, {
    void Function(Place)? onSelect,
    void Function(Place)? onOpenProjectPage,
    bool projectsOnly = false,
    bool column = false,
  }) => EmberApp(
    brightness: Brightness.light,
    home: SizedBox(
      height: 700,
      child: Align(
        alignment: Alignment.topLeft,
        child: Sidebar(
          nav: shellNavFor(place),
          hosts: shellHosts,
          place: place,
          now: shellNow,
          onSelect: onSelect ?? (_) {},
          onOpenProjectPage: onOpenProjectPage,
          projectsOnly: projectsOnly,
          column: column,
        ),
      ),
    ),
  );

  Future<void> windowAt(WidgetTester tester, double width) async {
    tester.view.physicalSize = Size(width, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
  }

  testWidgets('the current place is selected', (tester) async {
    tester.view.physicalSize = const Size(1440, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(sidebarAt(const Place(PlaceKind.pulls)));

    expect(tester.getSize(find.byType(NavPanel)).width, Layout.sidebarLabelled);
    final selected = [
      for (final row in tester.widgetList<NavRow>(find.byType(NavRow)))
        if (row.selected) row.label,
    ];
    expect(selected, ['Pull requests']);
  });

  testWidgets('Now shows its needs-you count', (tester) async {
    await tester.pumpWidget(sidebarAt(const Place.floor()));

    final now = tester
        .widgetList<NavRow>(find.byType(NavRow))
        .firstWhere((row) => row.label == 'Now');
    expect(now.count, 3);
    expect(now.countTone, Status.needsYou);
    expect(now.selected, isFalse);
  });

  testWidgets('hosts are listed at the foot with reachability', (tester) async {
    await tester.pumpWidget(sidebarAt(const Place.floor()));

    expect(find.text('Hosts'), findsOneWidget);
    // The hosts' dots are the ones outside a project's thread rows: a thread
    // row carries its own status dot.
    final hosts = [
      for (final dot in tester.widgetList<Dot>(find.byType(Dot)))
        if (find
            .ancestor(of: find.byWidget(dot), matching: find.byType(ThreadRow))
            .evaluate()
            .isEmpty)
          dot.status,
    ];
    expect(hosts, [Status.ready, Status.failed]);
    expect(find.text('local'), findsOneWidget);
    expect(find.text('studio'), findsOneWidget);
    // The host that is answering and the one that is away are reachable in
    // the design system's words.
    expect(find.text('live'), findsOneWidget);
    expect(find.text('unreachable 4m'), findsOneWidget);
    // The hosts sit below the project tree.
    expect(
      tester.getTopLeft(find.text('Hosts')).dy,
      greaterThan(tester.getBottomLeft(find.text('Projects')).dy),
    );
  });

  testWidgets('a press on a project opens its page', (tester) async {
    final opened = <Place>[];
    final selected = <Place>[];
    await tester.pumpWidget(
      sidebarAt(
        const Place.floor(),
        onSelect: selected.add,
        onOpenProjectPage: opened.add,
      ),
    );

    await tester.tap(find.widgetWithText(NavRow, 'marshal'));
    await tester.pump();

    expect(opened, [const Place.project(id: '/home/u/marshal')]);
    expect(selected, isEmpty);
  });

  testWidgets('a second press on a project opens its page again', (
    tester,
  ) async {
    final opened = <Place>[];
    await tester.pumpWidget(
      sidebarAt(const Place.floor(), onOpenProjectPage: opened.add),
    );

    await tester.tap(find.widgetWithText(NavRow, 'marshal'));
    await tester.pump();
    await tester.tap(find.widgetWithText(NavRow, 'marshal'));
    await tester.pump();

    expect(opened, [
      const Place.project(id: '/home/u/marshal'),
      const Place.project(id: '/home/u/marshal'),
    ]);
  });

  testWidgets('a project row is filled only on its own page', (tester) async {
    NavRow rowOf(String label) => tester
        .widgetList<NavRow>(find.byType(NavRow))
        .firstWhere((row) => row.label == label);

    await tester.pumpWidget(
      sidebarAt(const Place.project(id: '/home/u/marshal')),
    );
    expect(rowOf('marshal').selected, isTrue);
    expect(rowOf('acme/widgets').selected, isFalse);

    await tester.pumpWidget(sidebarAt(const Place.floor()));
    expect(rowOf('marshal').selected, isFalse);
    expect(rowOf('acme/widgets').selected, isFalse);
  });

  testWidgets('a project row’s menu offers its agent alone', (tester) async {
    await tester.pumpWidget(sidebarAt(const Place.floor()));

    final row = tester
        .widgetList<NavRow>(find.byType(NavRow))
        .firstWhere((row) => row.label == 'marshal');
    expect(row.menu!.map((choice) => choice.name), ['Agent']);
  });

  testWidgets('through the shell, a press reaches the project page and not '
      'its agent', (tester) async {
    await windowAt(tester, 1440);
    final selected = <Place>[];
    final agents = <String>[];
    const place = Place.now();
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Shell(
          nav: shellNavFor(place),
          hosts: shellHosts,
          place: place,
          now: shellNow,
          onSelect: selected.add,
          onOpenProject: (project, {host}) => agents.add(project),
          content: (_) => const SizedBox(),
        ),
      ),
    );

    await tester.tap(find.widgetWithText(NavRow, 'marshal'));
    await tester.pump();

    expect(selected, hasLength(1));
    expect(selected.single.kind, PlaceKind.project);
    expect(selected.single.id, '/home/u/marshal');
    expect(selected.single.conversation, isFalse);
    expect(agents, isEmpty);
  });

  testWidgets('on a phone, a project’s name opens its page', (tester) async {
    final opened = <Place>[];
    final selected = <Place>[];
    await tester.pumpWidget(
      sidebarAt(
        const Place(PlaceKind.chats),
        onSelect: selected.add,
        onOpenProjectPage: opened.add,
        projectsOnly: true,
      ),
    );

    await tester.tap(find.widgetWithText(NavRow, 'marshal'));
    await tester.pump();

    expect(opened, [const Place.project(id: '/home/u/marshal')]);
    expect(selected, isEmpty);
  });

  testWidgets('on a phone, a project’s chevron folds it and opens nothing', (
    tester,
  ) async {
    final opened = <Place>[];
    final selected = <Place>[];
    await tester.pumpWidget(
      sidebarAt(
        const Place(PlaceKind.chats),
        onSelect: selected.add,
        onOpenProjectPage: opened.add,
        projectsOnly: true,
      ),
    );

    await tester.tap(find.byTooltip('Hide its agents').first);
    await tester.pump();

    expect(opened, isEmpty);
    expect(selected, isEmpty);
    expect(find.byTooltip('Show its agents'), findsWidgets);
  });

  testWidgets('in the wide Agents column, a project’s name still opens its '
      'agent', (tester) async {
    final opened = <Place>[];
    final selected = <Place>[];
    await tester.pumpWidget(
      sidebarAt(
        const Place(PlaceKind.chats),
        onSelect: selected.add,
        onOpenProjectPage: opened.add,
        column: true,
      ),
    );

    await tester.tap(find.widgetWithText(NavRow, 'marshal'));
    await tester.pump();

    expect(opened, isEmpty);
    expect(selected, [const Place(PlaceKind.project, id: '/home/u/marshal')]);
  });

  testWidgets('below medium it is the rail', (tester) async {
    tester.view.physicalSize = const Size(900, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final place = const Place.floor();
    final nav = shellNavFor(place);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Shell(
          nav: nav,
          hosts: shellHosts,
          place: place,
          now: shellNow,
          initiallyExpanded: true,
          onSelect: (_) {},
          content: (_) => const SizedBox(),
        ),
      ),
    );

    expect(tester.getSize(find.byType(NavPanel)).width, Layout.rail);
    expect(find.text('Projects'), findsNothing);
    expect(find.byTooltip('Expand the navigation'), findsNothing);
  });

  Widget bootShell({Place place = const Place.now()}) {
    final nav = shellNavFor(place);
    return EmberApp(
      brightness: Brightness.light,
      home: Shell(
        nav: nav,
        hosts: shellHosts,
        place: place,
        now: shellNow,
        onSelect: (_) {},
        content: (_) => const SizedBox(),
      ),
    );
  }

  testWidgets('a wide window boots with the labelled sidebar', (tester) async {
    await windowAt(tester, 1440);
    await tester.pumpWidget(bootShell());

    expect(tester.getSize(find.byType(NavPanel)).width, Layout.sidebarLabelled);
    // The places read as words, in the plan's order.
    final labels = [
      for (final row in tester.widgetList<NavRow>(find.byType(NavRow)))
        row.label,
    ];
    expect(labels.take(4), ['Now', 'Work', 'Marshal', 'Agents']);
    expect(find.text('Hosts'), findsOneWidget);
  });

  testWidgets('a person can collapse the default sidebar to the rail', (
    tester,
  ) async {
    await windowAt(tester, 1440);
    await tester.pumpWidget(bootShell());

    await tester.tap(find.byTooltip('Collapse the navigation'));
    await tester.pump();

    expect(tester.getSize(find.byType(NavPanel)).width, Layout.rail);
    // The collapse stays through a rebuild of the same shell.
    await tester.pumpWidget(bootShell());
    expect(tester.getSize(find.byType(NavPanel)).width, Layout.rail);
  });

  testWidgets('between narrow and medium the default is the rail', (
    tester,
  ) async {
    await windowAt(tester, 900);
    await tester.pumpWidget(bootShell());

    expect(tester.getSize(find.byType(NavPanel)).width, Layout.rail);
  });

  testWidgets('a narrow window boots on the tab bar, with no panel', (
    tester,
  ) async {
    await windowAt(tester, 500);
    await tester.pumpWidget(bootShell());

    expect(find.byType(NavPanel), findsNothing);
    expect(find.byType(TabBarBottom), findsOneWidget);
  });

  testWidgets('the Studio itself boots with the labelled sidebar', (
    tester,
  ) async {
    await windowAt(tester, 1440);
    await tester.pumpWidget(
      studioRouted(services: fakeServices(), initialPlace: const Place.now()),
    );
    await tester.pump();

    expect(tester.getSize(find.byType(NavPanel)).width, Layout.sidebarLabelled);
    expect(find.text('Hosts'), findsOneWidget);
  });
}
