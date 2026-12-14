import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  testWidgets('the row is its name, what it does and the value in force', (
    tester,
  ) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 600,
        child: ChoiceRow(
          name: 'Create a draft',
          description: 'Draft a change for a person to review',
          value: 'On, from the built-in default',
          choice: Choice.inherit,
        ),
      ),
    );

    expect(find.text('Create a draft'), findsOneWidget);
    expect(find.text('Draft a change for a person to review'), findsOneWidget);
    expect(find.text('On, from the built-in default'), findsOneWidget);
    // All three choices, always: the current one is disabled, not absent.
    expect(find.text('Inherit'), findsOneWidget);
    expect(find.text('On'), findsOneWidget);
    expect(find.text('Off'), findsOneWidget);
  });

  testWidgets('choosing another choice hands it back; the current one does '
      'nothing', (tester) async {
    final chosen = <Choice>[];
    await pumpKit(
      tester,
      SizedBox(
        width: 600,
        child: ChoiceRow(
          name: 'Create a draft',
          description: 'Draft a change for a person to review',
          value: 'Off, set here',
          choice: Choice.off,
          onChanged: chosen.add,
        ),
      ),
    );

    // The choice in force is disabled, so pressing it changes nothing.
    await tester.tap(find.text('Off'));
    await tester.pump();
    expect(chosen, isEmpty);

    await tester.tap(find.text('Inherit'));
    await tester.pump();
    expect(chosen, [Choice.inherit]);

    await tester.tap(find.text('On'));
    await tester.pump();
    expect(chosen, [Choice.inherit, Choice.on]);
  });
}
