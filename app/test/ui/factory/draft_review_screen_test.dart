import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/crew_choices.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../support/kit.dart';
import '../../support/review_screens.dart';

/// The review page: what it shows, what its pickers send, and that it fits a
/// narrow phone with large text.
void main() {
  testWidgets('the tabs are those with something to show', (tester) async {
    await pumpKit(tester, reviewScreen(), width: 1200, height: 900);
    for (final tab in ['Plan', 'Spec', 'Checks and models', 'Conversation']) {
      expect(find.text(tab), findsOneWidget);
    }
    expect(find.text('Summary'), findsNothing);
    expect(find.text('Issue'), findsNothing);
  });

  testWidgets('a draft from no conversation has no Conversation tab', (
    tester,
  ) async {
    await pumpKit(
      tester,
      reviewScreen(conversation: false),
      width: 1200,
      height: 900,
    );
    expect(find.text('Conversation'), findsNothing);
  });

  testWidgets('a builder that cannot run is said on the plan', (tester) async {
    await pumpKit(
      tester,
      reviewScreen(crew: reviewStuckCrew),
      width: 1200,
      height: 900,
    );
    expect(find.text('cursor is not signed in on this host'), findsOneWidget);
    await tester.tap(find.text('See who does it'));
    await tester.pump();
    expect(find.textContaining('Cannot run now'), findsOneWidget);
  });

  testWidgets('choosing a list names the role it is for', (tester) async {
    final sent = <FactoryCrewCommand>[];
    await pumpKit(
      tester,
      reviewScreen(
        tab: 'Checks and models',
        picker: true,
        onChoose: (command) async => sent.add(command),
      ),
      width: 1200,
      height: 1200,
    );
    await tester.pump();
    expect(find.textContaining('This list has no models'), findsOneWidget);
    expect(find.text('Effort'), findsNothing);
    await tester.tap(find.byType(OptionList));
    await tester.pump();
    expect(sent.single.implementer?.pool, 'By priority');
    expect(sent.single.reviewer, isNull);
  });

  testWidgets('a refused approval is said above the buttons', (tester) async {
    await pumpKit(
      tester,
      reviewScreen(onApprove: () async => throw 'The plan changed.'),
      width: 1200,
      height: 900,
    );
    await tester.tap(find.text('Approve and start'));
    await tester.pump();
    expect(find.textContaining('The plan changed.'), findsOneWidget);
  });

  testWidgets('Ask for a change opens the conversation', (tester) async {
    await pumpKit(tester, reviewScreen(), width: 1200, height: 900);
    await tester.tap(find.text('Ask for a change'));
    await tester.pump();
    expect(find.text('The conversation'), findsOneWidget);
  });

  for (final tab in ['Plan', 'Checks and models']) {
    testWidgets('$tab fits 320 wide with text twice the size', (tester) async {
      await pumpKit(
        tester,
        Builder(
          builder: (context) => MediaQuery(
            data: MediaQuery.of(context)
                .copyWith(textScaler: const TextScaler.linear(2)),
            child: reviewScreen(
              tab: tab,
              crew: reviewStuckCrew,
              picker: tab != 'Plan',
              refusal: 'The plan changed since you read it.',
            ),
          ),
        ),
        width: 320,
        height: 640,
      );
      await tester.pump();
      expect(tester.takeException(), isNull);
    });
  }
}
