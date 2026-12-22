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
  Widget sidebarAt(Place place) => EmberApp(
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
          onSelect: (_) {},
        ),
      ),
    ),
  );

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

  Future<void> windowAt(WidgetTester tester, double width) async {
    tester.view.physicalSize = Size(width, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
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
    expect(labels.take(4), [
      'Now',
      'Factory floor',
      'Pull requests',
      'Marshal',
    ]);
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

  testWidgets('a narrow window boots with the drawer closed', (tester) async {
    await windowAt(tester, 500);
    await tester.pumpWidget(bootShell());

    expect(find.byType(NavPanel), findsNothing);
    expect(find.byTooltip('Projects and threads'), findsOneWidget);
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
