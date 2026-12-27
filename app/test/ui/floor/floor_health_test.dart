import 'package:flutter/rendering.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/ui/floor/floor_health.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../support/kit.dart';

void main() {
  final now = DateTime.utc(2026, 12, 21, 12);

  List<HealthRow> healthRows({
    String scheduler = 'running',
    int failingItems = 0,
    String passStartedAt = '',
  }) => factoryHealthRows(
    'studio-box',
    FactoryHealth(
      scheduler: scheduler,
      lastPassAt: now.toIso8601String(),
      passStartedAt: passStartedAt,
      failures: 0,
      lastErrorAt: '',
      forgePausedTil: '',
      failingItems: failingItems,
      idleItems: 0,
    ),
    now,
  );

  Future<void> pumpCards(
    WidgetTester tester,
    List<HealthRow> rows, {
    double width = 304,
    void Function(String host)? onOpenHostUpdate,
    void Function(HealthPause pause)? onPause,
    void Function(String host, String id)? onOpenItem,
  }) => pumpKit(
    tester,
    SizedBox(
      width: width,
      child: FloorHealthCards(
        rows: rows,
        onOpenHostUpdate: onOpenHostUpdate,
        onPause: onPause,
        onOpenItem: onOpenItem,
      ),
    ),
    width: width + 64,
  );

  testWidgets('every word of a card is drawn in a 304 wide column', (
    tester,
  ) async {
    final rows = healthRows(failingItems: 2);
    await pumpCards(tester, rows);

    const detail =
        'Their checks and merges wait. The factory keeps trying, and agents '
        'keep working.';
    expect(find.text("Checks can't be read for 2 items"), findsOneWidget);
    expect(find.text(detail), findsOneWidget);
    final paragraph = tester.renderObject<RenderParagraph>(find.text(detail));
    expect(paragraph.didExceedMaxLines, isFalse);
    expect(tester.takeException(), isNull);
  });

  testWidgets('two cards are shown, and the third on asking', (tester) async {
    final rows = healthRows(
      scheduler: 'stopped',
      failingItems: 2,
      passStartedAt: now.subtract(const Duration(hours: 1)).toIso8601String(),
    );
    expect(rows, hasLength(3));
    await pumpCards(tester, rows);

    expect(find.byType(AlertCard), findsNWidgets(2));
    expect(find.text('Show 1 more'), findsOneWidget);

    await tester.tap(find.text('Show 1 more'));
    await tester.pump();

    expect(find.byType(AlertCard), findsNWidgets(3));
    expect(find.text('Show fewer'), findsOneWidget);
  });

  testWidgets('Show fewer puts them back', (tester) async {
    final rows = healthRows(
      scheduler: 'stopped',
      failingItems: 2,
      passStartedAt: now.subtract(const Duration(hours: 1)).toIso8601String(),
    );
    await pumpCards(tester, rows);

    await tester.tap(find.text('Show 1 more'));
    await tester.pump();
    await tester.tap(find.text('Show fewer'));
    await tester.pump();

    expect(find.byType(AlertCard), findsNWidgets(2));
    expect(find.text('Show 1 more'), findsOneWidget);
  });

  testWidgets('Copy command copies the command', (tester) async {
    String? clipboard;
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(SystemChannels.platform, (call) async {
          if (call.method == 'Clipboard.setData') {
            clipboard = (call.arguments as Map)['text'] as String?;
          }
          return null;
        });
    addTearDown(() {
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(SystemChannels.platform, null);
    });

    final rows = healthRows(scheduler: 'stopped');
    await pumpCards(tester, rows);

    await tester.tap(find.widgetWithText(Btn, 'Copy command'));
    await tester.pump();

    expect(clipboard, 'marshal daemon restart');
  });

  testWidgets('a restart offers the pause and the update', (tester) async {
    String? opened;
    HealthPause? paused;
    const row = HealthRow(
      'Restarting to 1.1.0',
      'Waiting for 2 running turns.',
      tone: HealthTone.note,
      age: '4m',
      host: 'studio-box',
      pause: HealthPause(
        host: 'studio-box',
        drainId: 'op-1',
        turns: 2,
        permitted: true,
      ),
    );
    await pumpCards(
      tester,
      const [row],
      onOpenHostUpdate: (host) => opened = host,
      onPause: (pause) => paused = pause,
    );

    expect(find.widgetWithText(Btn, 'Copy command'), findsNothing);
    await tester.tap(find.widgetWithText(Btn, 'Pause running work now'));
    await tester.pump();
    expect(paused?.drainId, 'op-1');

    await tester.tap(find.widgetWithText(Btn, 'See the update'));
    await tester.pump();
    expect(opened, 'studio-box');
  });

  testWidgets('a row with nothing to do has no button', (tester) async {
    await pumpCards(tester, const [
      HealthRow(
        'A new build is ready',
        'It loads when nothing is running.',
        tone: HealthTone.note,
      ),
    ]);

    expect(find.byType(AlertCard), findsOneWidget);
    expect(find.byType(Btn), findsNothing);
  });

  testWidgets('a review warning opens the item that is pressed', (
    tester,
  ) async {
    (String, String)? opened;
    const row = HealthRow(
      '4 of 12 reviews by vendor/model passed work that then failed its checks',
      'Its reviews may be missing problems. The work it passed:',
      items: [
        (host: 'studio-box', id: 'wo-1', title: 'First item'),
        (host: 'studio-box', id: 'wo-2', title: 'Second item'),
      ],
    );
    await pumpCards(tester, const [
      row,
    ], onOpenItem: (host, id) => opened = (host, id));

    expect(find.byType(Btn), findsNWidgets(2));
    await tester.tap(find.widgetWithText(Btn, 'Second item'));
    await tester.pump();
    expect(opened, ('studio-box', 'wo-2'));
  });

  testWidgets('a long title does not overflow the card on a phone', (
    tester,
  ) async {
    const longTitle =
        'Show the work item title in full when it is longer than a phone '
        'screen is wide';
    final rows = factoryHealthRows(
      'studio-box',
      FactoryHealth(
        scheduler: 'running',
        lastPassAt: now.toIso8601String(),
        failures: 0,
        lastErrorAt: '',
        forgePausedTil: '',
        failingItems: 0,
        idleItems: 0,
        signals: const [
          FactorySignal(
            kind: 'review_escape',
            text:
                '4 of 12 reviews by vendor/model passed work that then failed '
                'its checks',
            severity: 'warn',
            model: 'vendor/model',
            reviews: 12,
            escapes: 4,
            items: [
              FactorySignalItem(id: 'wo-1', title: longTitle),
              FactorySignalItem(id: 'wo-2', title: 'A shorter item'),
            ],
          ),
        ],
      ),
      now,
    );
    // The Floor's card column inside a 390 wide phone: 390 less the 16
    // padding on each side and the card's own padding.
    await pumpCards(tester, rows, width: 358, onOpenItem: (_, _) {});

    expect(tester.takeException(), isNull);
    expect(find.byType(Btn), findsNWidgets(2));
    expect(find.text(longTitle), findsOneWidget);
    // The long label is shortened with an ellipsis rather than overflowing.
    expect(
      tester
          .renderObject<RenderParagraph>(find.text(longTitle))
          .didExceedMaxLines,
      isTrue,
    );
  });
}
