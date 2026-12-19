import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/factory_summary.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/work_item_model.dart';

import 'support.dart';

/// An item under one approval that allows [maxRounds] repairs, with [grants]
/// as its grants: the fixture helper's own item has no approval and no grant.
FactoryItem _item({
  required List<FactoryRound> rounds,
  int maxRounds = 5,
  List<Map<String, Object?>> grants = const [],
  String state = 'implementing',
}) {
  final base = factoryItem(state: state, rounds: rounds).toJson();
  final draft = Map<String, dynamic>.of(base['draft'] as Map<String, dynamic>);
  final config = Map<String, dynamic>.of(
    draft['config'] as Map<String, dynamic>,
  )..['maxRounds'] = maxRounds;
  draft['config'] = config;
  return FactoryItem.fromJson({
    ...base,
    'draft': draft,
    'approvals': [
      {
        'revision': 1,
        'plan': '## Task 1\nRead the item.\n',
        'spec': 'Ship the work item thread.',
        'planHash': 'hash-1',
        'config': config,
        'implementerSubagents': {'enabled': false, 'concurrency': 0},
        'reviewerSubagents': {'enabled': false, 'concurrency': 0},
        'approvedAt': '2026-11-17T09:05:00Z',
      },
    ],
    'grants': grants,
  });
}

FloorOrderSummary _order(FactoryItem item) => buildFloorModel(
  items: [(host: 'local', item: item)],
  independentAgents: const [],
  hosts: const [],
  needsYouCount: 0,
  readyPullCount: 0,
).allOrders.single;

void main() {
  group('the round line', () {
    test('reads repairs of the allowance, then merges, questions, resumes', () {
      final item = _item(
        rounds: [
          factoryRound(number: 1, causes: ['first']),
          factoryRound(number: 2, causes: ['ci']),
          factoryRound(number: 3, causes: ['conflict']),
          factoryRound(number: 4, causes: ['conflict']),
          factoryRound(number: 5, causes: ['conflict']),
          factoryRound(number: 6, causes: ['question']),
          factoryRound(number: 7, causes: ['resume']),
        ],
      );

      expect(
        roundLineOf(item),
        'Repair 2 of 5 · 3 merges · 1 question · 1 resume',
      );
    });

    test('leaves out every part that is zero', () {
      final mergesOnly = _item(
        rounds: [
          factoryRound(number: 1, causes: ['first']),
          factoryRound(number: 2, causes: ['conflict']),
        ],
      );
      expect(roundLineOf(mergesOnly), 'Repair 1 of 5 · 1 merge');

      final questionOnly = _item(
        rounds: [
          factoryRound(number: 1, causes: ['first']),
          factoryRound(number: 2, causes: ['question']),
        ],
      );
      expect(roundLineOf(questionOnly), 'Repair 1 of 5 · 1 question');

      final resumeOnly = _item(
        rounds: [
          factoryRound(number: 1, causes: ['first']),
          factoryRound(number: 2, causes: ['resume']),
        ],
      );
      expect(roundLineOf(resumeOnly), 'Repair 1 of 5 · 1 resume');

      final repairsOnly = _item(
        rounds: [
          factoryRound(number: 1, causes: ['first']),
        ],
      );
      expect(roundLineOf(repairsOnly), 'Repair 1 of 5');
    });

    test('a conflict riding in a review spends one repair and one merge', () {
      final item = _item(
        rounds: [
          factoryRound(number: 1, causes: ['first']),
          factoryRound(number: 2, causes: ['review', 'conflict']),
        ],
      );
      expect(roundLineOf(item), 'Repair 2 of 5 · 1 merge');
    });

    test(
      'the allowance counts the grants, and the config when it has none',
      () {
        final granted = _item(
          rounds: [
            factoryRound(number: 1, causes: ['first']),
            factoryRound(number: 2, causes: ['first']),
          ],
          grants: [
            {'id': 'initial', 'reason': '', 'additionalRounds': 5, 'at': ''},
            {
              'id': 'extra',
              'reason': 'more rounds',
              'additionalRounds': 2,
              'at': '',
            },
          ],
        );
        expect(roundLineOf(granted), 'Repair 2 of 7');
      },
    );

    test('an older daemon reads as it always did', () {
      final item = _item(
        rounds: [factoryRound(number: 1), factoryRound(number: 2)],
      );
      expect(roundLineOf(item), isNull);

      final order = _order(item);
      expect(order.progressLabel, 'Round 2');
      expect(
        WorkItemView.of(
          'local',
          item,
        ).settings.firstWhere((setting) => setting.name == 'Rounds').value,
        '5',
      );
    });

    test('the Floor row reads the line, or the bare count without causes', () {
      final item = _item(
        state: 'repairing',
        rounds: [
          factoryRound(number: 1, causes: ['first']),
          factoryRound(number: 2, causes: ['review']),
        ],
      );
      final order = _order(item);
      expect(order.progressLabel, 'Repair 2 of 5');
      expect(order.summaryLabel, 'Repair 2 of 5');
    });

    test('a summary carries the counts for the rounds it leaves out', () {
      final full = _item(
        rounds: [
          factoryRound(number: 1, causes: ['first']),
          factoryRound(number: 2, causes: ['first', 'conflict']),
          factoryRound(number: 3, causes: ['question']),
        ],
      );
      final json = full.toJson();
      final latest = (json['rounds'] as List<dynamic>).last;
      final summary = <String, dynamic>{
        ...json,
        'roundCount': 3,
        'rounds': [latest],
        'roundCauses': {'repairs': 2, 'merges': 1, 'questions': 1},
      };
      final item = FactoryItem.fromJson(hydrateFactorySummary(summary));

      expect(item.rounds, hasLength(3));
      expect(
        roundLineOf(item),
        'Repair 2 of 5 · 1 merge · 1 question',
        reason: 'the counts stand in for the rounds the summary leaves out',
      );
      expect(
        _order(item).progressLabel,
        'Repair 2 of 5 · 1 merge · 1 question',
      );
    });

    test('a summary without counts counts its own rounds', () {
      final full = _item(
        rounds: [
          factoryRound(number: 1, causes: ['first']),
          factoryRound(number: 2, causes: ['first']),
        ],
      );
      final json = full.toJson();
      final latest = (json['rounds'] as List<dynamic>).last;
      final summary = <String, dynamic>{
        ...json,
        'roundCount': 2,
        'rounds': [latest],
      };
      final item = FactoryItem.fromJson(hydrateFactorySummary(summary));
      expect(roundLineOf(item), 'Repair 2 of 5');
    });
  });

  group('the round list', () {
    test('names each cause in words', () {
      expect(roundCauseWords('first'), 'initial implementation');
      expect(roundCauseWords('ci'), 'repair after CI failure');
      expect(roundCauseWords('review'), 'repair after review');
      expect(roundCauseWords('continuation'), 'continuation');
      expect(roundCauseWords('conflict'), 'merge with main');
      expect(roundCauseWords('question'), 'answered question');
      expect(roundCauseWords('resume'), 'resumed');
      expect(
        roundCauseWords('a_cause_from_a_newer_bridge'),
        'a_cause_from_a_newer_bridge',
        reason: 'a cause this build does not know is never hidden',
      );
    });

    test('the item panel carries one round per cause word', () {
      final item = _item(
        rounds: [
          factoryRound(number: 1, causes: ['first']),
          factoryRound(number: 2, causes: ['ci']),
          factoryRound(number: 3, causes: ['review']),
          factoryRound(number: 4, causes: ['conflict']),
          factoryRound(number: 5, causes: ['question']),
        ],
      );
      final view = WorkItemView.of('local', item);
      expect(view.rounds, hasLength(5));
      expect(view.rounds.first.number, 1);
      expect(view.rounds.first.causesWords, 'initial implementation');
      expect(view.rounds[1].causesWords, 'repair after CI failure');
      expect(view.rounds[2].causesWords, 'repair after review');
      expect(view.rounds[3].causesWords, 'merge with main');
      expect(view.rounds[4].causesWords, 'answered question');
    });

    test('a round without causes reads as its number alone', () {
      final item = _item(rounds: [factoryRound(number: 1)]);
      final view = WorkItemView.of('local', item);
      expect(view.rounds.single.causesWords, noRoundCauseWords);
      expect(view.rounds.single.causesWords, 'No cause recorded');
    });

    test('a summary lists no placeholder rounds', () {
      final full = _item(
        rounds: [
          factoryRound(number: 1, causes: ['first']),
          factoryRound(number: 2, causes: ['ci']),
          factoryRound(number: 3, causes: ['question']),
        ],
      );
      final json = full.toJson();
      final latest = (json['rounds'] as List<dynamic>).last;
      final summary = <String, dynamic>{
        ...json,
        'roundCount': 3,
        'rounds': [latest],
        'roundCauses': {'repairs': 2, 'questions': 1},
      };
      final item = FactoryItem.fromJson(hydrateFactorySummary(summary));

      final view = WorkItemView.of('local', item, whole: false);
      expect(view.roundCount, 3);
      expect(view.rounds, isEmpty);
      expect(view.roundLine, 'Repair 2 of 5 · 1 question');
    });
  });

  group('the stop for rounds', () {
    test('the exhausted card says the repair allowance ran out', () {
      final copy = stopCopyOf('exhausted', '');
      expect(copy.title, 'The repair rounds are used up');
      expect(copy.explanation, contains('allowed round'));

      final item = _item(
        state: 'needs_input',
        rounds: [
          factoryRound(number: 1, causes: ['first']),
        ],
      );
      final view = WorkItemView.of(
        'local',
        item,
        status: FactoryItemStatus(
          itemID: item.id,
          next: 'implement',
          nextRound: 2,
          retryNeedsRounds: true,
          unpushed: 0,
          unpushedKnown: false,
          observedAt: '',
          waitingSince: '',
        ),
      );
      expect(view.retryNeedsRounds, isTrue);
      expect(view.retryNeedsMerges, isFalse);
    });

    test('the merge-cap card says how many merges main has cost', () {
      final copy = stopCopyOf('merge_cap', '', mergeCap: (used: 6, allowed: 6));
      expect(copy.title, mergeCapHeadline);
      expect(
        copy.explanation,
        'Main has cost 6 of the 6 conflict merges this approval allows.',
      );

      final single = stopCopyOf(
        'merge_cap',
        '',
        mergeCap: (used: 1, allowed: 1),
      );
      expect(
        single.explanation,
        'Main has cost 1 of the 1 conflict merge this approval allows.',
      );
    });

    test('the merge cap is read from the item as the bridge counts it', () {
      final item = _item(
        state: 'needs_input',
        rounds: [
          factoryRound(number: 1, causes: ['first']),
          factoryRound(number: 2, causes: ['conflict']),
          factoryRound(number: 3, causes: ['conflict']),
          factoryRound(number: 4, causes: ['conflict']),
          factoryRound(number: 5, causes: ['conflict']),
          factoryRound(number: 6, causes: ['conflict']),
        ],
      );
      expect(mergeCostOf(item), (
        used: 5,
        allowed: defaultMergeCap,
      ), reason: 'the approval sets no cap, so the default six applies');

      final older = _item(
        state: 'needs_input',
        rounds: [
          factoryRound(number: 1, approvalRevision: 1, causes: ['conflict']),
          factoryRound(number: 2, approvalRevision: 2, causes: ['conflict']),
        ],
      );
      expect(
        mergeCostOf(older).used,
        1,
        reason: 'an earlier approval\'s merges are the earlier approval\'s',
      );
    });

    test('a merge-cap decision carries both answers', () {
      final decision = FactoryDecision(
        id: 'd-merge',
        kind: 'merge_cap',
        question: '',
        reason:
            'pull request #305 conflicts with main and this approval has used '
            '3 of its 6 conflict merges; grant merges to have the conflict '
            'repaired, or resolve it by hand',
        effectID: '',
        createdAt: '2026-11-17T09:30:00Z',
      );
      final item = factoryItem(
        state: 'needs_input',
        decision: decision,
        rounds: [
          factoryRound(number: 1, causes: ['first']),
          factoryRound(number: 2, causes: ['conflict']),
          factoryRound(number: 3, causes: ['conflict']),
          factoryRound(number: 4, causes: ['conflict']),
        ],
      );
      final ask = asksOf(
        'local',
        item,
        status: FactoryItemStatus(
          itemID: item.id,
          retryNeedsRounds: false,
          retryNeedsMerges: true,
          unpushed: 0,
          unpushedKnown: false,
          observedAt: '',
          waitingSince: '',
        ),
      ).single;

      expect(ask.title, mergeCapHeadline);
      expect(ask.body, startsWith('Main has cost 3 of the 6 conflict merges'));
      expect(ask.body, contains('The factory said:'));
      expect(ask.actions.map((action) => action.label), [
        retryLabel,
        changeMergeRetryLabel,
      ]);
      expect(ask.actions.first.primary, isTrue);
    });
  });
}
