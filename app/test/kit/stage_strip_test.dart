import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

/// `StageStrip` (design-system.md §5, F6 decision 2): the stages as a bar and
/// as words, so a stage is never colour alone.
///
/// The words are one per segment of the bar, with the same gaps the bar draws,
/// so each stage is named under the segment it is.
void main() {
  testWidgets('each stage word starts under its segment', (tester) async {
    const labels = ['Plan', 'Implement', 'Checks', 'Review', 'Ready'];
    await pumpKit(
      tester,
      const SizedBox(
        width: 480,
        child: StageStrip(labels: labels, current: 1, status: Status.running),
      ),
    );

    final segments = find.descendant(
      of: find.byType(Segments),
      matching: find.byType(Container),
    );
    expect(segments, findsNWidgets(labels.length));

    for (final (index, label) in labels.indexed) {
      expect(
        tester.getTopLeft(find.text(label)).dx,
        moreOrLessEquals(tester.getTopLeft(segments.at(index)).dx),
        reason: 'the $label word starts under its own segment',
      );
    }
  });

  for (final width in [390.0, 800.0]) {
    for (final scale in [1.0, 2.0]) {
      testWidgets('five stages fit at $width wide, text x$scale', (
        tester,
      ) async {
        await pumpKit(
          tester,
          MediaQuery(
            data: MediaQueryData(textScaler: TextScaler.linear(scale)),
            child: SizedBox(
              width: width - 64,
              child: const StageStrip(
                labels: ['Plan', 'Implement', 'Checks', 'Review', 'Ready'],
                current: 2,
                status: Status.running,
              ),
            ),
          ),
          width: width,
        );

        expect(tester.takeException(), isNull);
        expect(find.text('Checks'), findsOneWidget);
      });
    }
  }

  testWidgets('StageStrip truncates a long stage name on one line', (
    tester,
  ) async {
    const labels = ['Plan', 'Implement', 'Checks', 'Review', 'Ready'];
    await pumpKit(
      tester,
      const SizedBox(
        width: 342,
        child: StageStrip(labels: labels, current: 1, status: Status.running),
      ),
    );

    // Every label is one line, truncated rather than broken mid-word
    // (design-system.md §3, studio polish 4 R19): at the pinned panel's
    // width "Implement" used to wrap as "Implemen / t".
    final texts = <Text>[
      for (final label in labels)
        tester.widget<Text>(find.text(label, skipOffstage: false)),
    ];
    expect(texts, hasLength(labels.length));
    for (final text in texts) {
      expect(text.maxLines, 1, reason: text.data);
      expect(text.overflow, TextOverflow.ellipsis, reason: text.data);
    }

    // And the row is one line tall: a wrapped label would double its height
    // and take the strip with it.
    final row = tester.getSize(find.text('Implement'));
    final tallest = labels
        .map((label) => tester.getSize(find.text(label)).height)
        .reduce((a, b) => a > b ? a : b);
    expect(row.height, moreOrLessEquals(tallest));
  });
}
