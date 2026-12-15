import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../support/screens.dart';

/// The registry's two delivery screens are the shapes the bridge journals
/// (web/bridge/factory_delivery.go). A delivery decision carries the bridge's
/// own sentence and no question, and an item that has made its choice holds
/// the record of it beside no decision. The enforcement tests pump whatever
/// the registry holds, so a fixture in a shape the bridge never writes would
/// vouch for the wrong screen.
void main() {
  Widget registered(String name) =>
      screens.singleWhere((screen) => screen.name == name).ready();

  testWidgets('a delivery choice shows the sentence the bridge journals', (
    tester,
  ) async {
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: registered('work item · a delivery choice'),
      ),
    );

    expect(
      find.text(
        'the completion merged delivery pull request #412; decide what the '
        'continued run does next',
      ),
      findsOneWidget,
    );
    expect(
      find.text('Which inspection does the inspector show?'),
      findsNothing,
      reason: 'a delivery decision is journalled with an empty question',
    );
    expect(find.text('the plan names both'), findsNothing);
    expect(find.text('Finish here'), findsOneWidget);
  });

  testWidgets('an item that has made its delivery choice waits on nothing', (
    tester,
  ) async {
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: registered('work item · a delivery chosen'),
      ),
    );

    expect(
      find.text('Which inspection does the inspector show?'),
      findsNothing,
      reason: 'the choice is recorded, so no decision is pending',
    );
    expect(
      find.text('Finish here'),
      findsNothing,
      reason: 'a recorded choice is never asked for again',
    );
  });
}
