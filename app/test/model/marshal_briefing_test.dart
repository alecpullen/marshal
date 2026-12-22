import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/marshal_briefing.dart';
import 'package:marshal_app/src/model/marshal_watch_model.dart';

import '../support/marshal_screens.dart';

/// Which turn a decision belongs to, and when a bare "yes" answers it
/// (marshal-always-on D15, D19).
void main() {
  MarshalBriefing briefing(
    List<MarshalDecision> decisions, {
    List<MarshalTurnFixture>? turns,
  }) {
    final watch = MarshalWatchModel.seeded(
      host: 'local',
      now: () => marshalNow,
      home: marshalHome(),
      watch: marshalWatch(decisions: decisions),
    );
    addTearDown(watch.dispose);
    final store = marshalStore(
      turns ??
          [
            marshalTurn('t-0', 'hello', const Duration(hours: 2), 'Hello.'),
            marshalTurn(
              't-1',
              '[marshal-update u-2]\nmoved',
              // The bridge's own time for the update is what counts.
              const Duration(minutes: 1),
              'Two fixes finished.',
            ),
          ],
    );
    addTearDown(store.dispose);
    return MarshalBriefing.of(store, watch);
  }

  test('a decision belongs to the turn that had begun when it was raised', () {
    final notes = briefing([
      marshalDecision(),
      marshalDecision(id: 'd-old', age: const Duration(minutes: 90)),
    ]);
    expect(notes.turnOf('d-689'), 't-1');
    expect(notes.turnOf('d-old'), 't-0');
    expect(
      notes.byTurn['t-1']!.actions.single.title,
      'Checked Journal patches '
      'again',
    );
  });

  test(
    'an open one with no turn here is still drawn, a settled one is not',
    () {
      final notes = briefing([
        marshalDecision(id: 'd-before', age: const Duration(days: 2)),
        marshalDecision(
          id: 'd-done',
          age: const Duration(days: 2),
          status: MarshalDecisionStatus.marshalDecisionAnswered,
          answer: 'merge',
        ),
      ]);
      expect(notes.unplaced.map((d) => d.id), ['d-before']);
    },
  );

  test('yes presses the one question that was the last thing said', () {
    final notes = briefing([marshalDecision()]);
    expect(notes.pressedBy('yes'), 'merge');
    expect(notes.pressedBy(' Yes '), 'merge');
    expect(notes.pressedBy('yes, and the other one'), isNull);
    expect(notes.pressedBy('no'), isNull);
  });

  test('yes is a message when two questions are open', () {
    final notes = briefing([
      marshalDecision(),
      marshalDecision(id: 'd-2', age: const Duration(minutes: 3)),
    ]);
    expect(notes.pressedBy('yes'), isNull);
  });

  test('yes is a message once something was said after the card', () {
    final notes = briefing([marshalDecision(age: const Duration(minutes: 90))]);
    expect(notes.turnOf('d-689'), 't-0');
    expect(notes.pressedBy('yes'), isNull);
  });
}
