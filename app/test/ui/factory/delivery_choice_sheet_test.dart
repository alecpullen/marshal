import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/work_item_model.dart';
import 'package:marshal_app/src/ui/factory/delivery_choice_sheet.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../support/kit.dart';

/// The sheet a delivery choice's brief is written in (design C5's shape): the
/// brief is optional, the choice is sent with it as written, a refusal is the
/// bridge's own words with the brief kept, and nothing is sent twice while a
/// choice is in flight.
void main() {
  /// Opens [sheet] the way a card does, from a button under the kit's root.
  Future<void> open(WidgetTester tester, DeliveryChoiceSheet sheet) async {
    await pumpKit(
      tester,
      Builder(
        builder: (context) => Btn(
          'Open',
          onTap: () => Sheet.show<void>(
            context,
            Sheet(title: deliverySheetTitle(sheet.label), child: sheet),
          ),
        ),
      ),
      width: 900,
      height: 1200,
    );
    await tester.tap(find.text('Open'));
    await tester.pumpAndSettle();
  }

  /// The one primary the open sheet draws for [label].
  Finder primary(String label) => find.descendant(
    of: find.byType(Sheet),
    matching: find.widgetWithText(Btn, label),
  );

  /// The brief field the open sheet draws.
  Finder brief() => find.descendant(
    of: find.byType(Sheet),
    matching: find.byType(EditableText),
  );

  testWidgets(
    'the brief is optional: the choice is sent with nothing written',
    (tester) async {
      final sent = <String>[];
      await open(
        tester,
        DeliveryChoiceSheet(
          label: newPullRequestLabel,
          onSend: (brief) async => sent.add(brief),
        ),
      );

      expect(
        find.text(deliveryBriefOptional),
        findsOneWidget,
        reason: 'the helper says the brief may be left empty',
      );
      expect(tester.widget<Btn>(primary(newPullRequestLabel)).onTap, isNotNull);

      await tester.tap(primary(newPullRequestLabel));
      await tester.pumpAndSettle();
      expect(sent, [''], reason: 'an empty brief is sent as an empty one');
      expect(
        find.byType(Sheet),
        findsNothing,
        reason: 'the sheet closes once the bridge took the choice',
      );
    },
  );

  testWidgets('the brief is sent as written, trimmed', (tester) async {
    final sent = <String>[];
    await open(
      tester,
      DeliveryChoiceSheet(
        label: handOverLabel,
        onSend: (brief) async => sent.add(brief),
      ),
    );
    expect(
      find.text(deliverySheetTitle(handOverLabel)),
      findsOneWidget,
      reason: 'the title names the choice the person is sending',
    );

    await tester.enterText(brief(), '  Add the docs\nthe review asked for  ');
    await tester.pump();
    await tester.tap(primary(handOverLabel));
    await tester.pumpAndSettle();
    expect(sent, ['Add the docs\nthe review asked for']);
  });

  testWidgets(
    'a refusal is the bridge\u2019s own words, and the brief is kept',
    (tester) async {
      const refusal =
          'the delivery pull request is still open, so there is nothing to '
          'choose yet';
      await open(
        tester,
        DeliveryChoiceSheet(
          label: newPullRequestLabel,
          onSend: (_) async => throw BridgeFailure(
            409,
            jsonEncode({'error': refusal, 'code': 'conflict'}),
          ),
        ),
      );
      await tester.enterText(brief(), 'Add the docs');
      await tester.pump();
      await tester.tap(primary(newPullRequestLabel));
      await tester.pumpAndSettle();

      // The bridge's own words, where the person took the action (§7), with the
      // sheet still open and the primary offered again.
      expect(find.text(refusal), findsOneWidget);
      expect(find.byType(Sheet), findsOneWidget);
      expect(tester.widget<Btn>(primary(newPullRequestLabel)).onTap, isNotNull);
      expect(
        tester.widget<EditableText>(brief()).controller.text,
        'Add the docs',
        reason: 'deciding again costs no retyping',
      );
    },
  );

  testWidgets(
    'nothing is sent twice: the primary waits while the choice is in flight',
    (tester) async {
      final answer = Completer<void>();
      var sends = 0;
      await open(
        tester,
        DeliveryChoiceSheet(
          label: newPullRequestLabel,
          onSend: (_) {
            sends++;
            return answer.future;
          },
        ),
      );

      await tester.tap(primary(newPullRequestLabel));
      await tester.pump();
      expect(sends, 1);
      expect(
        tester.widget<Btn>(primary(newPullRequestLabel)).onTap,
        isNull,
        reason: 'the primary is drawn disabled while the choice is in flight',
      );
      expect(
        hasTip(
          tester,
          find.descendant(
            of: primary(newPullRequestLabel),
            matching: find.text(newPullRequestLabel),
          ),
          deliverySending,
        ),
        isTrue,
      );
      expect(find.text('Sending…'), findsOneWidget);

      // A second press reaches nothing until the bridge has answered.
      await tester.tap(primary(newPullRequestLabel), warnIfMissed: false);
      await tester.pump();
      expect(sends, 1);

      answer.complete();
      await tester.pumpAndSettle();
      expect(
        find.byType(Sheet),
        findsNothing,
        reason: 'the sheet closes once the bridge took the choice',
      );
    },
  );
}
