import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  testWidgets('three lines have the same height as one', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 400,
        child: ThinkingPeek('One line.', open: false, onToggle: _noop),
      ),
    );
    final one = tester.getSize(find.byType(ThinkingPeek)).height;

    await pumpKit(
      tester,
      const SizedBox(
        width: 400,
        child: ThinkingPeek(
          'The first line.\nThe second line.\nThe third line.\n'
          'The fourth line.\nThe fifth line.',
          open: false,
          onToggle: _noop,
        ),
      ),
    );
    final several = tester.getSize(find.byType(ThinkingPeek)).height;
    expect(several, one);
  });

  testWidgets('the latest words are the ones shown', (tester) async {
    const text =
        'The first line.\nThe second line.\nThe third line.\n'
        'The fourth and latest line.';
    await pumpKit(
      tester,
      const SizedBox(
        width: 400,
        child: ThinkingPeek(text, open: false, onToggle: _noop),
      ),
    );
    final peek = tester.getRect(find.byType(ThinkingPeek));
    final words = tester.getRect(
      find.descendant(
        of: find.byType(ThinkingPeek),
        matching: find.byType(Text),
      ),
    );
    // Laid at the bottom and clipped at the top.
    expect(words.bottom, closeTo(peek.bottom, 0.5));
    expect(words.top, lessThan(peek.top));
    expect(find.textContaining('latest line'), findsOneWidget);
  });

  testWidgets('a short thought rests at the bottom of the box', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 400,
        child: ThinkingPeek('One short line.', open: false, onToggle: _noop),
      ),
    );
    final peek = tester.getRect(find.byType(ThinkingPeek));
    final words = tester.getRect(
      find.descendant(
        of: find.byType(ThinkingPeek),
        matching: find.byType(Text),
      ),
    );
    // The box is three lines tall, but the words take only their own line and
    // sit at the bottom, clear of the fade over the top line.
    expect(words.bottom, closeTo(peek.bottom, 0.5));
    expect(words.height, lessThan(peek.height * 0.6));
  });

  testWidgets('the fade covers the three visible lines', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 400,
        child: ThinkingPeek(
          'The first line.\nThe second line.\nThe third line.\n'
          'The fourth line.\nThe fifth line.\nThe sixth line.',
          open: false,
          onToggle: _noop,
        ),
      ),
    );
    final peek = tester.getSize(find.byType(ThinkingPeek)).height;
    final mask = tester
        .getSize(
          find.descendant(
            of: find.byType(ThinkingPeek),
            matching: find.byType(ShaderMask),
          ),
        )
        .height;
    // The mask's bounds are the visible box, not the whole thought behind it.
    expect(mask, closeTo(peek, 0.5));
  });

  testWidgets('opening shows all of it', (tester) async {
    const text =
        'The first line.\nThe second line.\nThe third line.\n'
        'The fourth line.\nThe fifth line.\nThe sixth line.';
    await pumpKit(
      tester,
      const SizedBox(
        width: 400,
        child: ThinkingPeek(text, open: false, onToggle: _noop),
      ),
    );
    final closed = tester.getSize(find.byType(ThinkingPeek)).height;
    var toggles = 0;
    await pumpKit(
      tester,
      SizedBox(
        width: 400,
        child: ThinkingPeek(text, open: true, onToggle: () => toggles++),
      ),
    );
    final open = tester.getSize(find.byType(ThinkingPeek)).height;
    expect(open, greaterThan(closed));
    expect(find.textContaining('The sixth line.'), findsOneWidget);
    await tester.tap(find.byType(ThinkingPeek));
    expect(toggles, 1);
  });

  testWidgets('a thought of 50,000 characters lays out only its end while '
      'closed', (tester) async {
    final long = 'START ${'a thought that goes on and on. ' * 1700}THE END';
    expect(long.length, greaterThan(50000));
    await pumpKit(
      tester,
      SizedBox(
        width: 400,
        child: ThinkingPeek(long, open: false, onToggle: _noop),
      ),
    );
    final laid = tester
        .widgetList<Text>(
          find.descendant(
            of: find.byType(ThinkingPeek),
            matching: find.byType(Text),
          ),
        )
        .single;
    expect(laid.data!.length, lessThanOrEqualTo(600));
    expect(laid.data!, contains('THE END'));
    expect(laid.data!, isNot(contains('START')));
  });

  testWidgets('one thought shows how it began', (tester) async {
    var toggles = 0;
    await pumpKit(
      tester,
      SizedBox(
        width: 500,
        child: ThoughtLine(
          words: 'Thought for 12s',
          thoughts: const [
            (
              text:
                  'The parser is the first stop.\n'
                  'The fixtures it reads matter more.',
              time: '12s',
            ),
          ],
          open: false,
          onToggle: () => toggles++,
        ),
      ),
    );
    expect(find.text('Thought for 12s'), findsOneWidget);
    expect(
      find.textContaining('The parser is the first stop.'),
      findsOneWidget,
    );
    expect(
      find.textContaining('The fixtures it reads matter more.'),
      findsNothing,
    );
    expect(find.text('12s'), findsNothing);
    await tester.tap(find.text('Thought for 12s'));
    expect(toggles, 1);
  });

  testWidgets('the preview uses the room the words leave', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 600,
        child: ThoughtLine(
          words: 'Thought for 12s',
          thoughts: [
            (
              text:
                  'The first line of a thought long enough that it has to be '
                  'cut at the end of the row rather than halfway along it.',
              time: '12s',
            ),
          ],
          open: false,
          onToggle: _noop,
        ),
      ),
    );
    final row = tester.getRect(find.byType(ThoughtLine));
    final preview = tester.getRect(find.byType(CutText));
    // The label is short: the preview takes everything the row has left over,
    // not half of it, and ends at the row's edge.
    expect(row.right - preview.right, lessThan(Space.s24));
    expect(preview.width, greaterThan(row.width * 0.6));
  });

  testWidgets('several thoughts show no first line while closed', (
    tester,
  ) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 500,
        child: ThoughtLine(
          words: 'Thought 2 times · 1m 10s',
          thoughts: const [
            (text: 'The first thought.', time: '10s'),
            (text: 'The second thought.', time: '1m'),
          ],
          open: false,
          onToggle: _noop,
        ),
      ),
    );
    expect(find.text('Thought 2 times · 1m 10s'), findsOneWidget);
    expect(find.textContaining('The first thought.'), findsNothing);
  });

  testWidgets('four thoughts show their own times when open', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 500,
        child: ThoughtLine(
          words: 'Thought 4 times · 1m 10s',
          thoughts: [
            (text: 'The first thought.', time: '10s'),
            (text: 'The second thought.', time: '10s'),
            (text: 'The third thought.', time: '25s'),
            (text: 'The fourth thought.', time: '25s'),
          ],
          open: true,
          onToggle: _noop,
        ),
      ),
    );
    for (final text in [
      'The first thought.',
      'The second thought.',
      'The third thought.',
      'The fourth thought.',
    ]) {
      expect(find.text(text), findsOneWidget, reason: text);
    }
    expect(find.text('10s'), findsNWidgets(2));
    expect(find.text('25s'), findsNWidgets(2));
  });

  testWidgets('a single thought shows no time when open', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 500,
        child: ThoughtLine(
          words: 'Thought for 12s',
          thoughts: [(text: 'The only thought.', time: '12s')],
          open: true,
          onToggle: _noop,
        ),
      ),
    );
    expect(find.text('The only thought.'), findsOneWidget);
    expect(find.text('12s'), findsNothing);
  });

  testWidgets('under Reduce Motion the word is still', (tester) async {
    await pumpKit(tester, const ThinkingWords('Thinking'), reduceMotion: true);
    expect(find.text('Thinking'), findsOneWidget);
    expect(find.byType(ShaderMask), findsNothing);
    expect(tester.widget<Text>(find.text('Thinking')).style!.color, e.muted);
    expect(tester.binding.transientCallbackCount, 0);
  });

  testWidgets('the chevron line is a full touch target on a phone', (
    tester,
  ) async {
    var taps = 0;
    await pumpKit(
      tester,
      SizedBox(
        width: 320,
        child: ThoughtLine(
          words: 'Thought for 12s',
          thoughts: const [
            (text: 'The parser is the first stop.', time: '12s'),
          ],
          open: false,
          onToggle: () => taps++,
        ),
      ),
      width: 390,
    );
    final line = tester.getRect(find.byType(ThoughtLine));
    expect(line.height, greaterThanOrEqualTo(Sizes.touch));
    // The chevron end of the row takes the press too.
    await tester.tapAt(line.topLeft + const Offset(Space.s8, Space.s8));
    expect(taps, 1);
  });
}

void _noop() {}
