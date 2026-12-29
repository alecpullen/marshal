import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  testWidgets('the whole row toggles the tick box', (tester) async {
    var value = false;
    await pumpKit(
      tester,
      SizedBox(
        width: 400,
        child: StatefulBuilder(
          builder: (context, setState) => TickRow(
            label: 'Also disconnect its repository',
            description: 'Deletes the saved token.',
            value: value,
            onChanged: (next) => setState(() => value = next),
          ),
        ),
      ),
    );

    expect(find.text('Also disconnect its repository'), findsOneWidget);
    expect(find.text('Deletes the saved token.'), findsOneWidget);
    await tester.tap(find.text('Also disconnect its repository'));
    await tester.pump();
    expect(value, isTrue);
  });

  testWidgets('an enabled row is said once, with its label and description', (
    tester,
  ) async {
    final semantics = tester.ensureSemantics();
    await pumpKit(
      tester,
      SizedBox(
        width: 400,
        child: TickRow(
          label: 'Also disconnect its repository',
          description: 'Deletes the saved token.',
          value: false,
          onChanged: (_) {},
        ),
      ),
    );

    final node = tester.getSemantics(find.byType(TickRow));
    expect(
      node.label,
      'Also disconnect its repository. Deletes the saved token.',
    );
    semantics.dispose();
  });

  testWidgets('a disabled row cannot be changed and says it is unchecked', (
    tester,
  ) async {
    final semantics = tester.ensureSemantics();
    await pumpKit(
      tester,
      const SizedBox(
        width: 400,
        child: TickRow(
          label: 'Also disconnect its repository',
          value: false,
          onChanged: null,
        ),
      ),
    );

    await tester.tap(find.text('Also disconnect its repository'));
    expect(
      tester.getSemantics(find.byType(TickRow)),
      isSemantics(isChecked: false),
    );
    semantics.dispose();
  });
}
