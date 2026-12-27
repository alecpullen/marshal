import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/ui/floor/floor_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';

import '../../model/support.dart';
import '../../support/screens.dart';

/// Work's controls on a wide window each have one home (studio-work-rows,
/// W-c): the grouping at the head of the list, and everything else in the bar.
void main() {
  final now = DateTime.utc(2026, 12, 12, 9, 35);

  FloorModel floor({String? project, int drafts = 0}) => buildFloorModel(
    items: [
      for (final (i, name) in const ['alpha', 'beta'].indexed)
        if (project == null || project == name)
          (
            host: 'local',
            item: factoryItem(
              id: 'wo-$i',
              title: 'Item in $name, with a title long enough to be cut',
              state: 'implementing',
              project: '/home/u/$name',
            ),
          ),
      for (var i = 0; i < drafts; i++)
        (
          host: 'local',
          item: factoryItem(
            id: 'wo-draft-$i',
            title: 'Draft $i',
            state: 'draft',
            project: '/home/u/alpha',
          ),
        ),
    ],
    independentAgents: const [],
    hosts: const [],
    needsYouCount: 0,
    readyPullCount: 0,
    projectFilter: project,
    now: now,
  );

  Future<void> window(
    WidgetTester tester,
    double width, {
    double scale = 1,
  }) async {
    tester.view.physicalSize = Size(width, 900);
    tester.view.devicePixelRatio = 1;
    tester.platformDispatcher.textScaleFactorTestValue = scale;
    tester.platformDispatcher.accessibilityFeaturesTestValue =
        const FakeAccessibilityFeatures(disableAnimations: true);
    addTearDown(tester.view.reset);
    addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
    addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);
  }

  Future<void> settle(WidgetTester tester) async {
    for (var i = 0; i < 4; i++) {
      await tester.pump(const Duration(milliseconds: 400));
    }
  }

  /// Work in the shell, with a caller that keeps the project filter.
  Widget work({int drafts = 0}) {
    String? project;
    return EmberApp(
      home: StatefulBuilder(
        builder: (context, setState) {
          final model = floor(project: project, drafts: drafts);
          return Shell(
            nav: shellNavFor(const Place.floor(), needsYou: 0),
            hosts: shellHosts,
            place: const Place.floor(),
            now: now,
            onRetry: () {},
            onSelect: (_) {},
            onLeaveSettings: () {},
            onAddProject: () {},
            onNew: () {},
            onNewWorkItem: (_) {},
            content: (_) => FloorScreen(
              model: model,
              now: now,
              groups: floorListGroups(
                model.allOrders,
                const {},
                FloorGrouping.waitingOn,
                now,
              ),
              itemPageFor: (host, id) => Text('page of $id'),
              onSelectProject: (name) => setState(() => project = name),
              onPause: (_) async {},
              onResume: (_) async {},
              onApproveTogether: (_) {},
              onAttachTui: (_) {},
            ),
          );
        },
      ),
    );
  }

  Finder inBar(Finder finder) =>
      find.descendant(of: find.byType(StudioBar), matching: finder);

  testWidgets('the head of the list is the open count and the filter', (
    tester,
  ) async {
    await window(tester, 1440);
    await tester.pumpWidget(work());
    await settle(tester);

    expect(find.byTooltip('More floor actions'), findsNothing);
    expect(find.byTooltip('Filter'), findsOneWidget);
    expect(
      find.descendant(
        of: find.byType(ListHeader),
        matching: find.byTooltip('Filter'),
      ),
      findsOneWidget,
    );
    expect(find.text('2 open'), findsOneWidget);
  });

  testWidgets('no action is offered twice', (tester) async {
    await window(tester, 1440);
    await tester.pumpWidget(work(drafts: 2));
    await settle(tester);

    final names = [
      for (final menu in tester.widgetList<Menu>(inBar(find.byType(Menu))))
        for (final choice in menu.choices) choice.name,
    ];
    expect(names.toSet().length, names.length, reason: '$names');
    // Each has its home elsewhere: the usage indicator, the view switch and,
    // while one ask covers every draft, that ask.
    for (final elsewhere in const [
      'Plan usage',
      'Timeline',
      'Queue',
      'Approve drafts together',
    ]) {
      expect(names, isNot(contains(elsewhere)), reason: elsewhere);
    }
    expect(names, contains('Pause the factory'));
    expect(find.text('Review the drafts'), findsOneWidget);
  });
}
