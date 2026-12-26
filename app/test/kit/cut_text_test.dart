import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  const long = 'A sentence long enough to be cut with an ellipsis';

  Future<void> settle(WidgetTester tester) async {
    await tester.pump();
    await tester.pump();
  }

  testWidgets('cut text says all of it in a tooltip', (tester) async {
    await pumpKit(tester, const SizedBox(width: 80, child: CutText(long)));
    await settle(tester);
    expect(hasTip(tester, find.text(long), long), isTrue);
  });

  testWidgets('text that fits has no tooltip', (tester) async {
    await pumpKit(tester, const SizedBox(width: 600, child: CutText(long)));
    await settle(tester);
    expect(find.byType(Tip), findsNothing);
  });

  testWidgets('it gains the tooltip when its space shrinks and loses it when '
      'it grows', (tester) async {
    await pumpKit(tester, const SizedBox(width: 600, child: CutText(long)));
    await settle(tester);
    expect(find.byType(Tip), findsNothing);

    await pumpKit(tester, const SizedBox(width: 80, child: CutText(long)));
    await settle(tester);
    expect(find.byType(Tip), findsOneWidget);

    await pumpKit(tester, const SizedBox(width: 600, child: CutText(long)));
    await settle(tester);
    expect(find.byType(Tip), findsNothing);
  });

  testWidgets('text that fits leaves the tooltip around it alone', (
    tester,
  ) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 600,
        child: Tip(message: 'Around it', child: CutText(long)),
      ),
    );
    await settle(tester);
    expect(find.byType(Tip), findsOneWidget);
    expect(tester.widget<Tip>(find.byType(Tip)).message, 'Around it');
  });

  testWidgets('it lays out inside IntrinsicWidth and IntrinsicHeight', (
    tester,
  ) async {
    await pumpKit(
      tester,
      const IntrinsicWidth(child: IntrinsicHeight(child: CutText(long))),
    );
    await settle(tester);
    expect(tester.takeException(), isNull);
  });

  testWidgets("a rich text's tooltip is its plain words", (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 80,
        child: CutText.rich(
          TextSpan(
            children: [
              TextSpan(text: 'Hello '),
              TextSpan(text: 'wonderful world'),
            ],
          ),
        ),
      ),
    );
    await settle(tester);
    expect(
      hasTip(
        tester,
        find
            .descendant(
              of: find.byType(CutText),
              matching: find.byType(RichText),
            )
            .first,
        'Hello wonderful world',
      ),
      isTrue,
    );
  });

  testWidgets('tip: false never adds one', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(width: 80, child: CutText(long, tip: false)),
    );
    await settle(tester);
    expect(find.byType(Tip), findsNothing);
  });

  testWidgets('an explicit tipMessage shows whether or not the text is cut', (
    tester,
  ) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 600,
        child: CutText(long, tipMessage: 'More than the text says'),
      ),
    );
    await settle(tester);
    expect(hasTip(tester, find.text(long), 'More than the text says'), isTrue);

    await pumpKit(
      tester,
      const SizedBox(
        width: 80,
        child: CutText(long, tipMessage: 'More than the text says'),
      ),
    );
    await settle(tester);
    expect(hasTip(tester, find.text(long), 'More than the text says'), isTrue);
  });
}
