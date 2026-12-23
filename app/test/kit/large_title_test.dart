import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  var added = 0;

  Widget page() => SizedBox(
    width: Layout.phone,
    height: 500,
    child: LargeTitleScaffold(
      title: 'Now',
      actions: [
        TitleButton(
          Glyphs.plus,
          tooltip: 'New work item',
          primary: true,
          onTap: () => added++,
        ),
      ],
      slivers: const [SliverToBoxAdapter(child: SizedBox(height: 2000))],
    ),
  );

  Future<void> pump(WidgetTester tester) =>
      pumpKit(tester, page(), width: Layout.phone);

  double sizeOf(WidgetTester tester) =>
      tester.widget<Text>(find.text('Now')).style!.fontSize!;

  testWidgets('shows the large title at rest', (tester) async {
    await pump(tester);
    expect(find.text('Now'), findsOneWidget);
    expect(sizeOf(tester), 28);
  });

  testWidgets('shows the bar title after scrolling, with its actions in '
      'reach', (tester) async {
    added = 0;
    await pump(tester);
    await tester.drag(find.byType(CustomScrollView), const Offset(0, -400));
    await tester.pumpAndSettle();

    expect(find.text('Now'), findsOneWidget);
    expect(sizeOf(tester), 17);
    await tester.tap(find.byTooltip('New work item'));
    expect(added, 1);
  });
}
