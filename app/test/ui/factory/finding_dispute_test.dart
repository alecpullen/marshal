import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/work_item_model.dart';
import 'package:marshal_app/src/ui/factory/item_asks.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

void main() {
  testWidgets('finding dispute card shows both sides and three actions', (
    tester,
  ) async {
    final decision = FactoryDecision.fromJson({
      'id': 'decision-1',
      'kind': 'finding_dispute',
      'question': '',
      'reason':
          'the gate lets it through (web/gate.go): the implementer disputes '
          'it — the check is intended; the reviewer keeps it — a real defect',
      'effectId': 'effect-1',
      'createdAt': '2026-11-17T11:00:00Z',
      'choices': [
        {'label': 'Side with the implementer'},
        {'label': 'Side with the reviewer'},
        {'label': 'Stop'},
      ],
    });
    String? answered;
    final item = factoryItem(state: 'needs_input', decision: decision);
    await pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of('local', item),
        now: DateTime.utc(2026, 11, 17, 12),
        onAnswer: (answer) async => answered = answer,
      ),
      width: 900,
      height: 1600,
    );
    final card = tester.widget<AskCard>(find.byType(AskCard));
    expect(card.title, 'the gate lets it through (web/gate.go)');
    expect(
      card.body,
      contains('the implementer disputes it — the check is intended'),
    );
    expect(card.body, contains('the reviewer keeps it — a real defect'));
    expect(card.actions, hasLength(3));
    expect(
      card.actions.map((action) => action.label),
      containsAll(<String>[
        'Side with the implementer',
        'Side with the reviewer',
        'Stop',
      ]),
    );
    final primary = card.actions.where((action) => action.primary).single;
    expect(primary.label, 'Side with the reviewer');
    expect(find.byType(Field), findsNothing);

    await tester.tap(find.text('Side with the implementer'));
    await tester.pump();
    expect(answered, 'Side with the implementer');
  });
}
