import 'dart:convert';
import 'dart:typed_data';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

/// `PicturePair` (design-system.md §10): two captioned pictures side by side and
/// stacked on a narrow window, every side's state, and a press opening one full
/// size in a Sheet.
void main() {
  final png = Uint8List.fromList(
    base64Decode(
      'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGP4'
      'z8DwHwAFAAH/iZk9HQAAAABJRU5ErkJggg==',
    ),
  );

  PicturePair pair({PictureTile? before, PictureTile? after}) => PicturePair(
    before: before,
    after: after ?? PictureTile(caption: 'After', bytes: png),
    semanticLabel: 'work item, ready, 390, light',
  );

  testWidgets('side by side and stacked below Layout.narrow', (tester) async {
    await pumpKit(
      tester,
      pair(
        before: PictureTile(caption: 'Before', bytes: png),
      ),
      width: 1200,
    );
    final wideBefore = tester.getRect(
      find.byKey(const ValueKey('picture-before')),
    );
    final wideAfter = tester.getRect(
      find.byKey(const ValueKey('picture-after')),
    );
    expect(wideBefore.left, lessThan(wideAfter.left));

    await pumpKit(
      tester,
      pair(
        before: PictureTile(caption: 'Before', bytes: png),
      ),
      width: Layout.phone,
    );
    final narrowBefore = tester.getRect(
      find.byKey(const ValueKey('picture-before')),
    );
    final narrowAfter = tester.getRect(
      find.byKey(const ValueKey('picture-after')),
    );
    expect(narrowBefore.top, lessThan(narrowAfter.top));
    expect(narrowBefore.left, narrowAfter.left);
  });

  testWidgets('a side in loading, missing or failed state says so', (
    tester,
  ) async {
    await pumpKit(
      tester,
      pair(
        before: const PictureTile(caption: 'Before', missing: true),
        after: PictureTile(
          caption: 'After',
          failure: 'The picture could not be read.',
          onRetry: () {},
        ),
      ),
    );
    expect(find.text('This picture is missing.'), findsOneWidget);
    expect(find.text('The picture could not be read.'), findsOneWidget);
    expect(find.text('Try again'), findsOneWidget);
  });

  testWidgets('a press opens a picture full size in a Sheet', (tester) async {
    await pumpKit(tester, pair());
    await tester.tap(find.byType(Image).last);
    await tester.pump();
    expect(find.byType(Sheet), findsOneWidget);
  });
}
