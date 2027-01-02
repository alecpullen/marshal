import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/shell/bar_fixed.dart';
import 'package:marshal_app/src/ui/shell/host_switcher.dart';
import 'package:marshal_app/src/ui/factory/work_item_header.dart';
import 'package:marshal_app/src/ui/inference/inference_button.dart';
import 'package:marshal_app/src/ui/shell/sidebar.dart';

import '../../support/screens.dart';

/// The one bar of a wide window (docs/studio-top-bar), checked over every
/// desktop place.
void main() {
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

  Future<void> show(WidgetTester tester, String name) async {
    await tester.pumpWidget(EmberApp(home: barPlace(name)));
    // The page hands the bar its parts, and the bar measures its actions: a
    // frame each.
    for (var i = 0; i < 4; i++) {
      await tester.pump(const Duration(milliseconds: 400));
    }
  }

  Finder inBar(Finder finder) =>
      find.descendant(of: find.byType(StudioBar), matching: finder);

  final search = find.byType(SearchButton);
  final fixed = find.byType(BarFixedGroup);
  final newButton = find.byType(SplitBtn);

  testWidgets('every place has the one bar, with search and the fixed group '
      'in the same rectangles', (tester) async {
    await window(tester, 1440);
    Rect? searchAt;
    Rect? fixedAt;
    Rect? barAt;
    for (final name in barPlaceNames) {
      await show(tester, name);
      expect(find.byType(StudioBar), findsOneWidget, reason: name);
      expect(find.byType(TopBar), findsNothing, reason: name);
      expect(search, findsOneWidget, reason: name);
      expect(find.byType(InferenceButton), findsOneWidget, reason: name);
      expect(find.byType(GaugeButton), findsOneWidget, reason: name);
      expect(newButton, findsOneWidget, reason: name);
      expect(find.byTooltip('New'), findsNothing, reason: name);
      expect(inBar(find.byType(Semantics)), findsWidgets);
      expect(
        tester
            .widgetList<Semantics>(inBar(find.byType(Semantics)))
            .where((each) => each.properties.headingLevel == 1),
        hasLength(1),
        reason: '$name has one title',
      );
      searchAt ??= tester.getRect(search);
      fixedAt ??= tester.getRect(fixed);
      barAt ??= tester.getRect(find.byType(StudioBar));
      expect(tester.getRect(search), searchAt, reason: name);
      expect(tester.getRect(fixed), fixedAt, reason: name);
      expect(tester.getRect(find.byType(StudioBar)), barAt, reason: name);
      expect(searchAt.center.dx, 720, reason: 'centred in the window');
    }
  });

  testWidgets('the bar is one landmark and its title the page heading', (
    tester,
  ) async {
    final handle = tester.ensureSemantics();
    await window(tester, 1440);
    await show(tester, 'pulls');
    expect(find.bySemanticsLabel('Top bar'), findsOneWidget);
    expect(
      tester.getSemantics(inBar(find.text('Pull requests'))),
      isSemantics(isHeader: true),
    );
    handle.dispose();
  });

  testWidgets('going from place to place keeps the fixed group and its focus', (
    tester,
  ) async {
    await window(tester, 1440);
    await show(tester, 'now');
    final group = tester.element(fixed);
    Focus.of(tester.element(inBar(find.text('New agent')))).requestFocus();
    await tester.pump();
    final focused = FocusManager.instance.primaryFocus;
    for (final name in ['pulls', 'library', 'automations', 'settings']) {
      await show(tester, name);
      expect(tester.element(fixed), same(group), reason: name);
      expect(FocusManager.instance.primaryFocus, same(focused), reason: name);
    }
    // Work takes the keyboard for its list, as it did; the group itself is
    // still the one that was there.
    await show(tester, 'work');
    expect(tester.element(fixed), same(group));
  });

  testWidgets('focus goes through the bar left to right, then below it', (
    tester,
  ) async {
    await window(tester, 1440);
    await show(tester, 'library');
    final stops = <Rect>[];
    for (var i = 0; i < 12; i++) {
      await tester.sendKeyEvent(LogicalKeyboardKey.tab);
      await tester.pump();
      stops.add(FocusManager.instance.primaryFocus!.rect);
    }
    final bar = tester.getRect(find.byType(StudioBar));
    final inside = stops
        .takeWhile((each) => bar.contains(each.center))
        .toList();
    // The mark, the search, the host, the gauge, the tray and New's two parts.
    expect(inside, hasLength(7));
    expect([
      for (final each in inside) each.left,
    ], orderedEquals([for (final each in inside) each.left]..sort()));
    expect(
      stops.skip(inside.length).every((each) => !bar.contains(each.center)),
      isTrue,
    );
    expect(
      tester.getRect(find.byType(Sidebar)).contains(stops[7].center),
      isTrue,
      reason: 'the navigation comes after the bar',
    );
  });

  for (final scale in [1.0, 1.3]) {
    testWidgets('nothing overflows or overlaps at ${scale}x text', (
      tester,
    ) async {
      for (final width in [760.0, 900.0, 1000.0, 1080.0, 1180.0, 1440.0]) {
        await window(tester, width, scale: scale);
        for (final name in barPlaceNames) {
          await show(tester, name);
          final why = '$name at $width';
          expect(tester.takeException(), isNull, reason: why);
          final searchAt = tester.getRect(
            search.evaluate().isEmpty
                ? inBar(find.byTooltip('Search or run a command'))
                : search,
          );
          final group = tester.getRect(fixed);
          expect(group.right, lessThanOrEqualTo(width), reason: why);
          expect(group.left, greaterThan(searchAt.right), reason: why);
          final title = tester.widget<StudioBar>(find.byType(StudioBar)).data;
          expect(
            tester.getRect(inBar(find.text(title.title)).last).right,
            lessThanOrEqualTo(searchAt.left),
            reason: why,
          );
        }
      }
    });
  }

  testWidgets('what the removed header rows held is still there', (
    tester,
  ) async {
    await window(tester, 1440);

    // The sidebar's head: the fold toggle and the search are the bar's.
    await show(tester, 'now');
    expect(inBar(find.byTooltip('Collapse the navigation')), findsOneWidget);
    expect(inBar(search), findsOneWidget);
    // Now's header row: its summary is the bar's facts, today's spend the
    // fixed group's, and New offers an agent.
    expect(inBar(find.textContaining('need you')), findsOneWidget);
    expect(inBar(find.text(r'$4.20 today')), findsOneWidget);
    await tester.tap(find.byTooltip('What to start'));
    await tester.pump();
    expect(find.text('A coding agent working in a project'), findsOneWidget);
    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pump();

    // Work's title row: the title and count are the bar's, the grouping and
    // the menu stay at the head of the list.
    await show(tester, 'conversations');
    expect(inBar(find.text('Agents')), findsOneWidget);
    expect(find.byTooltip('Add a project'), findsOneWidget);

    await show(tester, 'work');
    expect(inBar(find.text('Work')), findsOneWidget);
    expect(inBar(find.textContaining('open')), findsNothing);
    expect(find.textContaining('open'), findsWidgets);
    // The item's breadcrumb row: Work is the path, and the id is not on the
    // page: it is copied from the header's menu.
    expect(find.text('wo-rebase'), findsNothing);
    await tester.tap(
      find.descendant(
        of: find.byType(WorkItemHeader),
        matching: find.byTooltip('More actions'),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('Copy ID'), findsOneWidget);
    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pump();

    // The host row of the places built per host.
    for (final name in ['settings', 'library', 'automations']) {
      await show(tester, name);
      expect(inBar(find.byType(HostSwitcher)), findsOneWidget, reason: name);
      expect(find.byType(HostSwitcher), findsOneWidget, reason: name);
    }
  });
}
