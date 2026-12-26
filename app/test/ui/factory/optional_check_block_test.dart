import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart' show BridgeFailure;
import 'package:marshal_app/src/ui/factory/optional_check_block.dart';

import '../../support/kit.dart';

void main() {
  final now = DateTime.utc(2026, 12, 26, 12);
  final check = FactoryOptionalCheck(
    key: const FactoryCheckKey(
      kind: 'commit_status',
      name: 'Delete preview Worker',
      appID: 0,
    ),
    url: 'https://forge.example/owner/repo/actions/runs/12/jobs/34',
    until: now.add(const Duration(minutes: 24)).toIso8601String(),
  );

  testWidgets('the block offers the button and says when it carries on', (
    tester,
  ) async {
    var called = 0;
    await pumpKit(
      tester,
      OptionalCheckBlock(
        check: check,
        now: now,
        onDoNotWait: () async => called++,
      ),
    );

    expect(
      find.text(
        "Waiting for Delete preview Worker, which this project doesn't require",
      ),
      findsOneWidget,
    );
    expect(
      find.text(
        'If it never reports, the factory carries on by itself in 24 minutes.',
      ),
      findsOneWidget,
    );
    expect(find.text("Don't wait for this check"), findsOneWidget);
    expect(
      find.text(
        "This is for every item in this project. You can undo it in the "
        "project's defaults.",
      ),
      findsOneWidget,
    );

    await tester.tap(find.text("Don't wait for this check"));
    await tester.pump();

    expect(called, 1);
    expect(find.text("Don't wait for this check"), findsNothing);
    expect(
      find.text('The factory carries on the next time it reads the checks.'),
      findsOneWidget,
    );
  });

  testWidgets('a refused write is said and can be tried again', (tester) async {
    var attempts = 0;
    await pumpKit(
      tester,
      OptionalCheckBlock(
        check: check,
        now: now,
        onDoNotWait: () async {
          attempts++;
          if (attempts == 1) {
            throw BridgeFailure(500, 'the project settings were not saved');
          }
        },
      ),
    );

    await tester.tap(find.text("Don't wait for this check"));
    await tester.pump();

    expect(find.text('the project settings were not saved'), findsOneWidget);
    expect(find.text("Don't wait for this check"), findsOneWidget);

    await tester.tap(find.text("Don't wait for this check"));
    await tester.pump();

    expect(attempts, 2);
    expect(find.text('the project settings were not saved'), findsNothing);
    expect(
      find.text('The factory carries on the next time it reads the checks.'),
      findsOneWidget,
    );
  });

  testWidgets('with no way to write there is no button', (tester) async {
    await pumpKit(tester, OptionalCheckBlock(check: check, now: now));

    expect(
      find.text(
        "Waiting for Delete preview Worker, which this project doesn't require",
      ),
      findsOneWidget,
    );
    expect(find.text("Don't wait for this check"), findsNothing);
  });

  testWidgets('a passed until says nothing about carrying on', (tester) async {
    await pumpKit(
      tester,
      OptionalCheckBlock(
        check: check,
        now: now.add(const Duration(minutes: 30)),
        onDoNotWait: () async {},
      ),
    );

    expect(find.textContaining('If it never reports'), findsNothing);
  });
}
