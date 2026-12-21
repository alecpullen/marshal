import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  Widget pane({VoidCallback? onClose}) => SizedBox(
    width: 400,
    height: 500,
    child: DetailPane(
      header: const Text('Restack after the rebase'),
      body: const Text('The restack was refused: main moved 3 commits.'),
      onClose: onClose,
    ),
  );

  testWidgets('draws header and body', (tester) async {
    await pumpKit(tester, pane());
    expect(find.text('Restack after the rebase'), findsOneWidget);
    expect(
      find.text('The restack was refused: main moved 3 commits.'),
      findsOneWidget,
    );
  });

  testWidgets('close calls onClose', (tester) async {
    var closed = 0;
    await pumpKit(tester, pane(onClose: () => closed++));
    expect(find.byType(IconBtn), findsOneWidget);
    expect(tester.widget<IconBtn>(find.byType(IconBtn)).tooltip, 'Close');
    await tester.tap(find.byIcon(Glyphs.xmark));
    expect(closed, 1);
  });

  testWidgets('no close button when onClose is null', (tester) async {
    await pumpKit(tester, pane());
    expect(find.byType(IconBtn), findsNothing);
    expect(find.byIcon(Glyphs.xmark), findsNothing);
  });
}
