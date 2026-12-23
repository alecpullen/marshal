import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/ui/floor/floor_list.dart';
import 'package:marshal_app/src/ui/floor/floor_queue.dart';
import 'package:marshal_app/src/ui/floor/floor_screen.dart';
import 'package:marshal_app/src/ui/floor/floor_timeline.dart';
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
              onGrouping: (_) {},
              onAttachTui: (_) {},
            ),
          );
        },
      ),
    );
  }

  Finder inBar(Finder finder) =>
      find.descendant(of: find.byType(StudioBar), matching: finder);

  Finder view(String label) => inBar(find.text(label));

  final controls = inBar(find.byTooltip('Factory controls'));

  testWidgets('the head of the list is the grouping alone', (tester) async {
    await window(tester, 1440);
    await tester.pumpWidget(work());
    await settle(tester);

    expect(find.byTooltip('More floor actions'), findsNothing);
    final head = tester.getRect(find.byType(FloorGroupingTabs));
    final buttons = find.byWidgetPredicate(
      (widget) => widget is IconBtn || widget is Btn,
    );
    for (final button in buttons.evaluate()) {
      final rect = tester.getRect(find.byWidget(button.widget));
      expect(
        rect.top < head.bottom && rect.bottom > head.top
            ? rect.left >= head.right
            : true,
        isTrue,
        reason: 'nothing beside the tabs in the column: ${button.widget}',
      );
    }
    // The column's full width, less its padding.
    expect(head.width, Layout.workList - Space.s16 * 2);
  });

  testWidgets('the bar switches the views, both ways', (tester) async {
    await window(tester, 1440);
    await tester.pumpWidget(work());
    await settle(tester);

    for (final label in const ['Items', 'Timeline', 'Queue']) {
      expect(view(label), findsOneWidget);
    }
    await tester.tap(view('Timeline'));
    await settle(tester);
    expect(find.byType(FloorTimeline), findsOneWidget);
    expect(find.byType(FloorList), findsNothing);
    // The page draws no switch of its own.
    expect(find.text('Timeline'), findsOneWidget);
    expect(controls, findsOneWidget);

    await tester.tap(view('Items'));
    await settle(tester);
    expect(find.byType(FloorList), findsOneWidget);
  });

  // The widths at which a long title and three tabs no longer fit: at large
  // text the search gives its field up first, which leaves room again.
  for (final (scale, width) in [(1.0, 1100.0), (1.3, 1200.0)]) {
    testWidgets('a narrow bar makes the switch a menu, at ${scale}x', (
      tester,
    ) async {
      await window(tester, width, scale: scale);
      await tester.pumpWidget(work());
      await settle(tester);

      expect(view('Timeline'), findsNothing);
      final menu = inBar(find.widgetWithText(Btn, 'Items'));
      expect(menu, findsOneWidget);
      final search = tester.getRect(
        inBar(find.byType(SearchButton)).evaluate().isEmpty
            ? inBar(find.byTooltip('Search or run a command'))
            : inBar(find.byType(SearchButton)),
      );
      expect(tester.getRect(menu).right, lessThanOrEqualTo(search.left));
      expect(tester.takeException(), isNull);

      await tester.tap(menu);
      await settle(tester);
      await tester.tap(find.text('Queue'));
      await settle(tester);
      // Whichever form the switch then takes, it names the view on screen.
      expect(view('Queue'), findsOneWidget);
      expect(find.byType(FloorQueue), findsOneWidget);
    });
  }

  testWidgets('the keyboard reaches the switch', (tester) async {
    await window(tester, 1440);
    await tester.pumpWidget(work());
    await settle(tester);
    Focus.of(tester.element(view('Items'))).requestFocus();
    await tester.pump();
    await tester.sendKeyEvent(LogicalKeyboardKey.arrowRight);
    await settle(tester);
    expect(find.byType(FloorTimeline), findsOneWidget);
  });

  testWidgets('a filter is said once, in the bar, and cleared there', (
    tester,
  ) async {
    await window(tester, 1440);
    await tester.pumpWidget(work());
    await settle(tester);

    await tester.tap(inBar(find.widgetWithText(Btn, 'All projects')));
    await settle(tester);
    await tester.tap(find.text('alpha').last);
    await settle(tester);

    expect(find.text('Project: alpha'), findsOneWidget);
    expect(inBar(find.text('Project: alpha')), findsOneWidget);

    await tester.tap(inBar(find.byTooltip('Show every project')));
    await settle(tester);
    expect(find.text('Project: alpha'), findsNothing);
  });

  testWidgets('where the bar has no room for the filter, the list says it', (
    tester,
  ) async {
    await window(tester, 1440);
    await tester.pumpWidget(work());
    await settle(tester);
    await tester.tap(inBar(find.widgetWithText(Btn, 'All projects')));
    await settle(tester);
    await tester.tap(find.text('alpha').last);
    await settle(tester);

    for (final width in [1440.0, 1100.0, 1000.0]) {
      await window(tester, width);
      await settle(tester);
      // Said once, wherever it is, and cleared from there.
      expect(
        find.text('Project: alpha').hitTestable(),
        findsOneWidget,
        reason: '$width',
      );
      expect(
        find.byTooltip('Show every project').hitTestable(),
        findsOneWidget,
        reason: '$width',
      );
    }
    await tester.tap(find.byTooltip('Show every project').hitTestable());
    await settle(tester);
    expect(find.text('Project: alpha').hitTestable(), findsNothing);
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
