import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final since = DateTime.utc(2026, 12, 28, 10, 0, 0);
  final now = since.add(const Duration(seconds: 12));

  testWidgets('says its words and the time that passed', (tester) async {
    await pumpKit(
      tester,
      StatusLine('Waiting for the model', since: since, now: now),
    );
    expect(find.text('Waiting for the model'), findsOneWidget);
    expect(find.text('12s'), findsOneWidget);
    final live = tester.widget<Semantics>(
      find
          .ancestor(
            of: find.text('Waiting for the model'),
            matching: find.byType(Semantics),
          )
          .first,
    );
    expect(live.properties.liveRegion, isTrue);
  });

  testWidgets('without a start there is no time', (tester) async {
    await pumpKit(tester, StatusLine('Starting the agent', now: now));
    expect(find.text('Starting the agent'), findsOneWidget);
    expect(find.textContaining(RegExp(r'^\d')), findsNothing);
  });

  testWidgets('the time counts by itself', (tester) async {
    final start = DateTime.now();
    await pumpKit(tester, StatusLine('Waiting for the model', since: start));
    expect(find.textContaining(RegExp(r'^\d+s$')), findsOneWidget);
    await tester.runAsync(
      () => Future<void>.delayed(const Duration(milliseconds: 1300)),
    );
    await tester.pump(const Duration(seconds: 1));
    expect(find.text('1s'), findsOneWidget);
    await tester.pumpWidget(const SizedBox.shrink());
  });

  testWidgets('the time is not read out', (tester) async {
    await pumpKit(
      tester,
      StatusLine('Waiting for the model', since: since, now: now),
    );
    expect(
      find.ancestor(
        of: find.text('12s'),
        matching: find.byType(ExcludeSemantics),
      ),
      findsOneWidget,
    );
  });

  testWidgets('long words wrap and the time stays whole at 320 wide', (
    tester,
  ) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 320,
        child: StatusLine(
          'Still waiting for the model. It is slower than usual, and it has '
          'gone on for a good while now',
          since: since,
          now: now,
        ),
      ),
      width: 320,
    );
    expect(tester.takeException(), isNull);
    final words = tester.getSize(find.textContaining('Still waiting'));
    final time = tester.getSize(find.text('12s'));
    expect(words.height, greaterThan(Space.s16));
    expect(time.height, lessThan(Space.s16));
    expect(time.width, lessThan(Space.s32));
  });

  testWidgets('a lost connection’s dot is still', (tester) async {
    await pumpKit(
      tester,
      const StatusLine('Reconnecting. Marshal keeps working'),
    );
    await pumpKit(
      tester,
      const StatusLine(
        'Reconnecting. Marshal keeps working',
        tone: StatusLineTone.off,
      ),
    );
    expect(find.byType(Dot), findsOneWidget);
    expect(tester.widget<Dot>(find.byType(Dot)).pulse, isFalse);
    expect(tester.widget<Dot>(find.byType(Dot)).status, Status.failed);
  });

  test('elapsed words', () {
    expect(elapsedWords(Duration.zero), '0s');
    expect(elapsedWords(const Duration(seconds: 59)), '59s');
    expect(elapsedWords(const Duration(seconds: 65)), '1m 5s');
    expect(elapsedWords(const Duration(seconds: 3900)), '1h 5m');
  });

  testWidgets('a sent mark carries the tick once it was taken', (tester) async {
    await pumpKit(tester, const SentMark('Sending'));
    expect(find.text('Sending'), findsOneWidget);
    expect(find.byIcon(Glyphs.checkmark), findsNothing);
    await pumpKit(tester, const SentMark('Sent', tick: true));
    expect(find.text('Sent'), findsOneWidget);
    expect(find.byIcon(Glyphs.checkmark), findsOneWidget);
  });
}
