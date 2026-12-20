import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  Widget bar(List<AskAction> actions) =>
      SizedBox(width: 390, child: ActionBar(actions: actions));

  testWidgets('puts the primary last and wider', (tester) async {
    await pumpKit(
      tester,
      bar([
        AskAction('Retry as is', onTap: () {}),
        AskAction('Retry on new base', primary: true, onTap: () {}),
      ]),
    );
    final buttons = tester.widgetList<Btn>(find.byType(Btn)).toList();
    expect(buttons.map((b) => b.primary), [false, true]);
    final first = tester.getRect(
      find.ancestor(of: find.text('Retry as is'), matching: find.byType(Btn)),
    );
    final second = tester.getRect(
      find.ancestor(
        of: find.text('Retry on new base'),
        matching: find.byType(Btn),
      ),
    );
    expect(first.right, lessThan(second.left));
    expect(second.width, greaterThan(first.width * 1.5));
    expect(first.height, Sizes.touch);
    expect(second.height, Sizes.touch);
  });

  test('three actions assert', () {
    expect(
      () => ActionBar(
        actions: const [
          AskAction('One', onTap: null),
          AskAction('Two', onTap: null),
          AskAction('Three', onTap: null),
        ],
      ),
      throwsAssertionError,
    );
  });
}
