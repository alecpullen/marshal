import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/host.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/ui/floor/floor_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';

/// A paused factory on the Floor (factory-pause Task 6): the standing banner
/// that names who halted it and why, the one control that ends it, and the
/// work-starting actions that stay where they are and say they cannot start.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  /// The Floor with one order in flight and one draft to approve, halted or
  /// running. The draft is what draws a work-starting action.
  FloorModel floor({
    required bool paused,
    Map<(String, String), String> pausedItems = const {},
  }) => buildFloorModel(
    items: [
      (
        host: 'studio-box',
        item: factoryItem(
          id: 'wo-12',
          title: 'Factory floor DAG & conduits',
          state: 'implementing',
          project: '/home/u/marshal',
        ),
      ),
      (
        host: 'studio-box',
        item: factoryItem(
          id: 'wo-20',
          title: 'Reliable capture: the stream',
          state: 'draft',
          project: '/home/u/marshal',
        ),
      ),
    ],
    independentAgents: const [],
    hosts: [
      HostCapacity(
        host: 'studio-box',
        reach: HostReach.live,
        lastContact: now,
        threads: 2,
        needsYou: 1,
      ),
    ],
    needsYouCount: 1,
    readyPullCount: 0,
    queueHost: 'studio-box',
    paused: paused,
    pausedBy: paused ? 'operator' : '',
    pausedReason: paused ? 'the forge is rate limiting' : '',
    pausedItems: pausedItems,
  );

  /// Every reason a pause or a resume was sent with, in order.
  late List<String> sent;

  setUp(() => sent = []);

  /// Pumps the Floor at a wide window, where the header shows its actions.
  Future<void> pump(
    WidgetTester tester, {
    required bool paused,
    Map<(String, String), String> pausedItems = const {},
  }) async {
    tester.view.devicePixelRatio = 1;
    tester.view.physicalSize = const Size(1440, 1600);
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: FloorScreen(
          model: floor(paused: paused, pausedItems: pausedItems),
          now: now,
          onRetry: () {},
          onNewWorkOrder: () {},
          onPause: (reason) async => sent.add('pause:$reason'),
          onResume: (reason) async => sent.add('resume:$reason'),
          onApproveTogether: (_) {},
          onSelectOrder: (_, _) {},
          onSelectProject: (_) {},
          onSelectHost: (_) {},
          onAttachTui: (_) {},
          onOpenTranscript: (_, _) {},
        ),
      ),
    );
    // The floor's running bar animates for as long as something runs, so the
    // tree never settles: two frames are what a drawn screen needs.
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 50));
  }

  /// Opens the floor's action menu, where pausing and resuming are offered.
  Future<void> openActions(WidgetTester tester) async {
    await tester.tap(find.byTooltip('More floor actions'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 50));
  }

  testWidgets('a paused floor names who halted it and why, and offers to '
      'resume', (tester) async {
    await pump(tester, paused: true);

    expect(find.text('The factory is paused'), findsOneWidget);
    expect(
      find.text('Paused by operator: the forge is rate limiting'),
      findsOneWidget,
    );
    // Resuming is one control, in the banner the pause put there.
    expect(find.widgetWithText(Btn, 'Resume'), findsOneWidget);
  });

  testWidgets('a pause-held order says who paused it instead of its activity', (
    tester,
  ) async {
    await pump(
      tester,
      paused: true,
      pausedItems: const {
        ('studio-box', 'wo-12'): 'Paused by alec: the forge is rate limiting',
      },
    );

    expect(
      find.text('Paused by alec: the forge is rate limiting'),
      findsOneWidget,
    );
    expect(find.text('Implementing'), findsNothing);
  });

  testWidgets('a running floor offers to pause', (tester) async {
    await pump(tester, paused: false);

    expect(find.text('The factory is paused'), findsNothing);
    await openActions(tester);
    expect(find.text('Pause the factory'), findsOneWidget);
    expect(find.text('Resume the factory'), findsNothing);
  });

  testWidgets('a pause with an empty reason still confirms', (tester) async {
    await pump(tester, paused: false);
    await openActions(tester);
    await tester.tap(find.text('Pause the factory'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 50));

    // The sheet's one primary: enabled with nothing typed, because a pause
    // needs no reason to be taken.
    final primary = find.widgetWithText(Btn, 'Pause the factory');
    expect(tester.widget<Btn>(primary).onTap, isNotNull);
    await tester.tap(primary);
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 50));

    expect(sent, ['pause:']);
  });

  testWidgets('a resume is sent with the reason typed', (tester) async {
    await pump(tester, paused: true);
    await tester.tap(find.widgetWithText(Btn, 'Resume'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 50));

    await tester.enterText(find.byType(EditableText), 'the forge caught up');
    await tester.pump();
    await tester.tap(find.widgetWithText(Btn, 'Resume the factory').last);
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 50));

    expect(sent, ['resume:the forge caught up']);
  });

  testWidgets('a work-starting action says the factory is paused', (
    tester,
  ) async {
    await pump(tester, paused: true);

    // The approval ask is still offered, and cannot start the work it would
    // start: the note says why (§9).
    final review = find.widgetWithText(Btn, 'Review the draft');
    expect(review, findsOneWidget);
    expect(tester.widget<Btn>(review).onTap, isNull);
    expect(
      tester
          .widgetList<Tip>(
            find.ancestor(
              of: find.descendant(
                of: review,
                matching: find.text('Review the draft'),
              ),
              matching: find.byType(Tip),
            ),
          )
          .any((tip) => tip.message == pauseActionNote),
      isTrue,
    );
  });
}
