import 'package:flutter/gestures.dart';
import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  testWidgets('shows after a short hover, drawn in the tokens', (tester) async {
    await pumpKit(
      tester,
      const Tip(message: 'Asked at 14:02', child: Text('12m')),
    );
    await hover(tester, find.text('12m'));
    expect(find.text('Asked at 14:02'), findsNothing);

    await tester.pump(const Duration(milliseconds: 600));
    expect(find.text('Asked at 14:02'), findsOneWidget);
    final e = tokens();
    expect(styleOf(tester, 'Asked at 14:02').color, e.fg);
    final bubble = decorationUnder(
      tester,
      find
          .ancestor(
            of: find.text('Asked at 14:02'),
            matching: find.byType(ConstrainedBox),
          )
          .first,
    );
    expect(bubble.color, e.bg);
    expect(borderColour(bubble), e.border);
  });

  testWidgets('it does not animate in', (tester) async {
    await pumpKit(
      tester,
      const Tip(message: 'Asked at 14:02', child: Text('12m')),
    );
    await hover(tester, find.text('12m'));
    await tester.pump(const Duration(milliseconds: 600));
    expect(tester.hasRunningAnimations, isFalse);
  });

  testWidgets('hover tips clear their targets and flip at the bottom edge', (
    tester,
  ) async {
    const top = Key('top target');
    const bottom = Key('bottom target');
    await pumpKit(
      tester,
      const SizedBox(
        width: 348,
        height: 248,
        child: Stack(
          children: [
            Align(
              alignment: Alignment.topLeft,
              child: Tip(
                message: 'Top tooltip',
                child: SizedBox(key: top, width: 48, height: 48),
              ),
            ),
            Align(
              alignment: Alignment.bottomRight,
              child: Tip(
                message: 'Bottom tooltip',
                child: SizedBox(key: bottom, width: 48, height: 48),
              ),
            ),
          ],
        ),
      ),
      width: 380,
      height: 280,
    );
    final topTarget = find.byKey(top);
    final bottomTarget = find.byKey(bottom);
    final topTip = _bubble('Top tooltip');
    final bottomTip = _bubble('Bottom tooltip');

    final mouse = await hover(tester, topTarget);
    await tester.pump(const Duration(milliseconds: 500));
    expect(
      tester.getRect(topTip).top,
      greaterThan(tester.getRect(topTarget).bottom),
    );
    expect(tester.getRect(topTip).left, greaterThanOrEqualTo(0));

    await mouse.moveTo(tester.getCenter(bottomTarget));
    await tester.pump();
    expect(find.text('Top tooltip'), findsNothing);
    expect(find.text('Bottom tooltip'), findsNothing);
    await tester.pump(const Duration(milliseconds: 500));
    expect(
      tester.getRect(bottomTip).bottom,
      lessThan(tester.getRect(bottomTarget).top),
    );
    expect(tester.getRect(bottomTip).right, lessThanOrEqualTo(380));
  });

  testWidgets('a visible tooltip lets a click reach the button beneath it', (
    tester,
  ) async {
    var clicks = 0;
    await pumpKit(
      tester,
      SizedBox(
        width: 192,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            const Tip(
              message: 'Tooltip over the next button',
              onTapOwned: false,
              child: SizedBox(
                height: 32,
                child: Center(child: Text('Details')),
              ),
            ),
            const SizedBox(height: 4),
            SizedBox(height: 72, child: Btn('Continue', onTap: () => clicks++)),
          ],
        ),
      ),
    );
    await tester.tap(find.text('Details'), kind: PointerDeviceKind.touch);
    await tester.pump();
    final bubble = tester.getRect(_bubble('Tooltip over the next button'));
    final button = tester.getRect(find.byType(Btn));
    final overlap = bubble.intersect(button);
    expect(overlap.isEmpty, isFalse);

    await tester.tapAt(overlap.center, kind: PointerDeviceKind.mouse);
    await tester.pump();
    expect(clicks, 1);
    expect(find.text('Tooltip over the next button'), findsNothing);
  });

  testWidgets('it is the message for assistive technology', (tester) async {
    final handle = tester.ensureSemantics();
    await pumpKit(
      tester,
      const Tip(message: 'Asked at 14:02', child: Text('12m')),
    );
    expect(
      tester.getSemantics(find.text('12m')),
      matchesSemantics(tooltip: 'Asked at 14:02', label: '12m'),
    );
    handle.dispose();
  });

  testWidgets('a tip opens on tap without hover', (tester) async {
    // A phone: no pointer, no hover (§9, D10). The target does not act on a
    // tap, so the tap itself opens the tip.
    await pumpKit(
      tester,
      const Tip(
        message: 'Waiting on you, 04:42 to now, 8h 23m',
        onTapOwned: false,
        child: Text('8h 23m'),
      ),
    );

    await tester.tap(find.text('8h 23m'), kind: PointerDeviceKind.touch);
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 200));

    expect(find.text('Waiting on you, 04:42 to now, 8h 23m'), findsOneWidget);
  });

  testWidgets('the next tap elsewhere closes it', (tester) async {
    await pumpKit(
      tester,
      const Tip(
        message: 'Waiting on you, 04:42 to now, 8h 23m',
        onTapOwned: false,
        child: Text('8h 23m'),
      ),
    );

    await tester.tap(find.text('8h 23m'), kind: PointerDeviceKind.touch);
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 200));
    expect(find.text('Waiting on you, 04:42 to now, 8h 23m'), findsOneWidget);

    // Anywhere else: an empty part of the screen, clear of the bubble.
    await tester.tapAt(const Offset(600, 400));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));
    expect(find.text('Waiting on you, 04:42 to now, 8h 23m'), findsNothing);
  });

  testWidgets('a default tip waits for a long press, not a tap', (
    tester,
  ) async {
    // The default is the acting target's case (§9): a plain target opts into
    // the tap with `onTapOwned: false`, which the test above does. A tap on a
    // default tip does nothing, so it can never take a press a control wanted.
    await pumpKit(
      tester,
      const Tip(message: 'Asked at 14:02', child: Text('12m')),
    );

    await tester.tap(find.text('12m'), kind: PointerDeviceKind.touch);
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 200));
    expect(find.text('Asked at 14:02'), findsNothing);

    await tester.longPress(find.text('12m'), kind: PointerDeviceKind.touch);
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 200));
    expect(find.text('Asked at 14:02'), findsOneWidget);
  });

  testWidgets('a tip that opens on tap still opens on hover', (tester) async {
    // A mouse user of a target that opted into the tap (a `TimeTrack` span, a
    // relative time) still gets the 500 ms hover of §9.
    await pumpKit(
      tester,
      const Tip(
        message: 'Asked at 14:02',
        onTapOwned: false,
        child: Text('12m'),
      ),
    );

    await hover(tester, find.text('12m'));
    await tester.pump(const Duration(milliseconds: 600));
    expect(find.text('Asked at 14:02'), findsOneWidget);
  });

  testWidgets(
    'a tip over a button opens on long press and the tap still acts',
    (tester) async {
      // The default: the button keeps its tap, and a long press opens the tip
      // rather than the tip taking the press that would have answered an ask.
      var taps = 0;
      await pumpKit(
        tester,
        Tip(
          message: 'Send the answer',
          child: Btn('Answer', onTap: () => taps++),
        ),
      );

      await tester.tap(find.text('Answer'), kind: PointerDeviceKind.touch);
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 200));
      expect(taps, 1, reason: 'the tap is the button’s');
      expect(find.text('Send the answer'), findsNothing);

      await tester.longPress(
        find.text('Answer'),
        kind: PointerDeviceKind.touch,
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 200));
      expect(find.text('Send the answer'), findsOneWidget);
      expect(taps, 1, reason: 'the long press is the tip’s, not a second tap');
    },
  );
}

Finder _bubble(String message) => find
    .ancestor(of: find.text(message), matching: find.byType(DecoratedBox))
    .first;
