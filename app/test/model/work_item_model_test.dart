import 'package:flutter_test/flutter_test.dart' hide matches;
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/attention.dart';
import 'package:marshal_app/src/model/factory_priority.dart';
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/model_choices.dart';
import 'package:marshal_app/src/model/thread_ref.dart';
import 'package:marshal_app/src/model/work_item_model.dart';

import 'support.dart';

void main() {
  test('stage and status for every state', () {
    // state, the stage it is drawn on, the dot, and the end word beside the
    // strip. An interrupting state keeps the stage the bridge recorded.
    const table = <String, (Stage, ThreadStatus, String?)>{
      'draft': (Stage.plan, ThreadStatus.needsYou, null),
      'queued': (Stage.plan, ThreadStatus.idle, null),
      'preparing': (Stage.plan, ThreadStatus.running, null),
      'implementing': (Stage.implement, ThreadStatus.running, null),
      'repairing': (Stage.implement, ThreadStatus.running, null),
      'reviewing': (Stage.review, ThreadStatus.running, null),
      'checking': (Stage.checks, ThreadStatus.running, null),
      'needs_input': (Stage.implement, ThreadStatus.needsYou, null),
      'recovering': (Stage.implement, ThreadStatus.running, null),
      'ready': (Stage.ready, ThreadStatus.ready, null),
      'stopping': (Stage.plan, ThreadStatus.running, 'Stopping'),
      'stopped': (Stage.plan, ThreadStatus.idle, 'Paused'),
      'closed': (Stage.plan, ThreadStatus.idle, 'Closed'),
      // A draft thrown away before it was approved: terminal, at the end
      // stage, and idle because nothing will run for it (factory-authoring 1
      // D1).
      'discarded': (Stage.plan, ThreadStatus.idle, 'Discarded'),
    };
    for (final MapEntry(key: state, value: want) in table.entries) {
      final item = factoryItem(state: state);
      expect(stageOf(item), want.$1, reason: state);
      expect(statusOfItem(item), want.$2, reason: state);
      expect(endStateWord(item), want.$3, reason: state);
    }
  });

  test('a state this build does not know is shown under Plan', () {
    final item = factoryItem(state: 'quarantined');
    expect(stageOf(item), Stage.plan);
    // It is not hidden: an item nothing lists is work nobody can find.
    expect(filterItems([item], ItemFilter.current), [item]);
    expect(endStateWord(item), isNull);
  });

  test('an interrupting state keeps the stage the bridge recorded', () {
    expect(
      stageOf(factoryItem(state: 'needs_input', stage: 'review')),
      Stage.review,
    );
    expect(
      stageOf(factoryItem(state: 'recovering', stage: 'plan')),
      Stage.plan,
    );
    // Without a recorded stage, an item with a round was implementing.
    final round = FactoryRound.fromJson({
      'number': 1,
      'approvalRevision': 1,
      'implementEffectId': 'effect-1',
      'baseSha': 'base-1',
      'headSha': 'head-1',
      'treeSha': 'tree-1',
      'ci': null,
      'implementation': null,
      'review': null,
      'startedAt': '2026-11-17T09:10:00Z',
      'finishedAt': '0001-01-01T00:00:00Z',
    });
    expect(
      stageOf(factoryItem(state: 'needs_input', rounds: [round])),
      Stage.implement,
    );
  });

  // PR #617 merged and its item closed (factory reliability, finding 3): the
  // batch names the confirmed merge and the last step the bridge recorded is
  // the effect's own kind, `set_ready`. The item is at the end of the strip
  // and asks nothing more, and its step is not read as Plan.
  test('merged work is at the ready stage, never at plan', () {
    final item = factoryItem(
      state: 'closed',
      stage: 'set_ready',
      completion: mergedCompletion(),
    );
    expect(stageOf(item), Stage.ready);
    expect(statusOfItem(item), ThreadStatus.idle);
    // The same closed item whose completion the bridge also marked complete.
    expect(
      stageOf(
        factoryItem(
          state: 'closed',
          stage: 'park',
          completion: mergedCompletion(status: 'complete'),
        ),
      ),
      Stage.ready,
    );
    // A completion the person declared is the end of the strip too.
    expect(
      stageOf(
        factoryItem(
          state: 'closed',
          stage: 'ready',
          completion: FactoryCompletion.fromJson({'status': 'complete'}),
        ),
      ),
      Stage.ready,
    );
  });

  // A closed item keeps the stage it reached and asks nothing more: a stale
  // decision or queue reason its journal still holds does not put merged work
  // back in Waiting for me.
  test('closed work and a discarded draft ask nothing more', () {
    final decision = FactoryDecision.fromJson({
      'id': 'decision-1',
      'kind': 'conflict',
      'question': 'the pull request’s head moved',
      'reason': 'the head is not the one the journal recorded',
      'effectId': 'implement-1',
      'createdAt': '2026-11-17T09:40:00Z',
    });
    for (final state in ['closed', 'discarded']) {
      final item = factoryItem(
        id: state,
        state: state,
        stage: 'set_ready',
        decision: decision,
        completion: mergedCompletion(),
        rounds: [closedRound()],
      );
      expect(statusOfItem(item), ThreadStatus.idle, reason: state);
      expect(
        statusOfItem(item, waiting: 'person'),
        ThreadStatus.idle,
        reason: state,
      );
      expect(
        statusOfItem(item, held: true, waiting: 'person'),
        ThreadStatus.idle,
        reason: state,
      );
      expect(matches(item, ItemFilter.needsYou), isFalse, reason: state);
      expect(
        matches(item, ItemFilter.needsYou, status: statusWithAsks()),
        isFalse,
        reason: state,
      );
      expect(
        [
          for (final kept in filterItems([item], ItemFilter.needsYou)) kept.id,
        ],
        isEmpty,
        reason: state,
      );
    }
    // A closed item is history, so the needs-you filter's exclusion agrees
    // with the list it is already left out of.
    final closed = factoryItem(id: 'closed', state: 'closed');
    expect(matches(closed, ItemFilter.history), isTrue);
  });

  // The effect kind the bridge records on the item names the stage it reached:
  // `park`, `restack` and `resume` are past planning, and an ending item
  // with a round or a pull request behind it never falls back to Plan.
  test('the effect kind the bridge recorded names the stage', () {
    final round = closedRound();
    final refusedDecision = FactoryDecision.fromJson({
      'id': 'decision-1',
      'kind': 'worker_failed',
      'question': 'the report was rejected',
      'reason': 'the report was rejected',
      'effectId': 'implement-1',
      'createdAt': '2026-11-17T09:40:00Z',
    });
    final stages = <String, Stage>{
      'park': Stage.review,
      'spawn': Stage.review,
      'restack': Stage.implement,
      'resume': Stage.implement,
      'create_pr': Stage.implement,
      'checks': Stage.checks,
      'review': Stage.review,
      'implement': Stage.implement,
      'plan': Stage.plan,
      'ready': Stage.ready,
      'set_ready': Stage.ready,
    };
    for (final MapEntry(key: step, value: want) in stages.entries) {
      expect(
        stageOf(factoryItem(state: 'closed', stage: step, rounds: [round])),
        want,
        reason: step,
      );
      // The interrupting states read the same step the same way.
      expect(
        stageOf(
          factoryItem(
            state: 'needs_input',
            stage: step,
            decision: refusedDecision,
            rounds: [round],
          ),
        ),
        want,
        reason: step,
      );
    }
    // An implementer's park comes before any round: it is implementing.
    expect(
      stageOf(factoryItem(state: 'closed', stage: 'park')),
      Stage.implement,
    );
    // A step this build cannot read falls back to the record's own evidence:
    // an item with a pull request was past planning, and one with nothing is
    // shown where it stopped.
    expect(
      stageOf(
        factoryItem(
          state: 'closed',
          stage: 'mystery',
          prs: [factoryPR(state: 'merged')],
        ),
      ),
      Stage.implement,
    );
    expect(stageOf(factoryItem(state: 'closed', stage: 'mystery')), Stage.plan);
  });

  test('the filters keep the list they name', () {
    final decision = FactoryDecision.fromJson({
      'id': 'decision-1',
      'kind': 'scope',
      'question': 'Which inspection?',
      'reason': 'the plan names two',
      'effectId': 'effect-1',
      'createdAt': '2026-11-17T09:40:00Z',
    });
    final items = [
      factoryItem(id: 'a', state: 'draft'),
      factoryItem(id: 'b', state: 'implementing'),
      factoryItem(id: 'c', state: 'ready'),
      factoryItem(id: 'd', state: 'closed'),
      factoryItem(id: 'e', state: 'needs_input'),
      factoryItem(id: 'f', state: 'implementing', decision: decision),
    ];
    List<String> ids(ItemFilter filter) => [
      for (final item in filterItems(items, filter)) item.id,
    ];
    expect(ids(ItemFilter.current), ['a', 'e', 'f', 'c', 'b']);
    expect(ids(ItemFilter.needsYou), ['a', 'e', 'f']);
    expect(ids(ItemFilter.ready), ['c']);
    expect(ids(ItemFilter.history), ['d']);
  });

  test('a worker is named in words in the item\u2019s activity', () {
    final item = factoryItem(
      effects: [
        FactoryEffect.fromJson({
          'outcome': null,
          'id': 'effect-implementer',
          'kind': 'implement',
          'status': 'done',
          'workerRole': 'implementer',
          'round': 1,
          'approvalRevision': 1,
          'worker': null,
          'expectedHead': 'head-1',
          'expectedBase': 'base-1',
          'createdAt': '2026-11-17T09:10:00Z',
        }),
      ],
      history: [
        factoryEvent(1, 'created', 'the draft was created'),
        factoryEvent(
          2,
          'implement_started',
          'the implementer started',
          effectId: 'effect-implementer',
        ),
        factoryEvent(3, 'approved', 'revision 1 was approved'),
      ],
    );
    final activity = activityOf(item);
    expect(activity.map((entry) => entry.who), [
      'You',
      'The implementer',
      'You',
    ]);
    expect(activity[1].text, 'the implementer started');
    expect(activity[1].detail, 'implement_started');
  });

  test('an automatic event carries auto into its timeline entry', () {
    final entry = activityOf(
      factoryItem(
        history: [
          factoryEvent(
            1,
            'auto_reconcile',
            'checked again automatically',
            auto: true,
          ),
        ],
      ),
    ).single;
    expect(entry.auto, isTrue);
    expect(entry.text, 'checked again automatically');
  });

  group('activity in sentences', () {
    /// One effect as a sentence test writes one: the kind is the only field
    /// read for the words.
    FactoryEffect effectOfKind(String kind) => FactoryEffect.fromJson({
      'id': 'effect-1',
      'kind': kind,
      'status': 'completed',
      'workerRole': 'implementer',
      'round': 1,
      'approvalRevision': 1,
      'worker': null,
      'expectedHead': 'head-1',
      'expectedBase': 'base-1',
      'createdAt': '2026-11-17T09:10:00Z',
    });

    /// The single entry one event of [kind] reads as.
    ActivityEntry entryOf(
      String kind,
      String message, {
      String effectId = '',
      List<FactoryEffect> effects = const [],
    }) => activityOf(
      factoryItem(
        effects: effects,
        history: [factoryEvent(1, kind, message, effectId: effectId)],
      ),
    ).single;

    test('an effect completion reads as a sentence', () {
      final entry = entryOf(
        'effect_completed',
        'publish',
        effectId: 'effect-1',
        effects: [effectOfKind('publish')],
      );
      expect(entry.text, 'Publishing the work finished');
      expect(
        entry.detail,
        'publish',
        reason: 'the bridge’s own words stay as the entry’s evidence',
      );
      expect(entry.who, 'The implementer');
    });

    test('a conflicting pull request names the target', () {
      final entry = entryOf(
        'pr_conflicting',
        'delivery PR #412 conflicts with main; resuming the implementer to '
            'merge main',
      );
      expect(
        entry.text,
        'The pull request conflicts with main; the implementer will merge it',
      );
      expect(entry.detail, contains('delivery PR #412'));
    });

    test('a review whose checks changed the checkout says so', () {
      final entry = entryOf(
        'reviewer_checkout_dirty',
        'the review’s checks changed the checkout: README.md; it was reset to '
            'the reviewed head',
        effectId: 'review-1',
      );
      expect(
        entry.text,
        'The review’s checks changed the checkout; it was reset before the '
        'reviewer was parked',
      );
      expect(entry.detail, contains('README.md'));
    });

    test('a decision kind reads as its stop title', () {
      final entry = entryOf(
        'exhausted',
        'every allowed round finished without a clean review',
      );
      expect(entry.text, 'The repair rounds are used up');
      expect(entry.detail, contains('every allowed round'));
    });

    test('a decision kind whose title needs the cause keeps the bridge’s '
        'words', () {
      // `ci_unavailable` has no title of its own: D3 words it from the cause
      // (a forge it cannot reach, or checks that cannot pass), which a history
      // entry does not carry. So the entry keeps the bridge's sentence rather
      // than guessing one of the two.
      final entry = entryOf('ci_unavailable', 'forge API returned 502');
      expect(entry.text, 'forge API returned 502');
      expect(entry.detail, 'ci_unavailable');
    });

    test('the waiting kinds say what they are', () {
      expect(
        entryOf('parked_waiting', 'publish').text,
        'The worker was parked while the item waits',
      );
      expect(
        entryOf(
          'operator_attestation',
          'previous worker agent-1 stopped: done',
        ).text,
        'You said the worker had stopped',
      );
      // The factory's own counterpart to that attestation (design D1): a
      // restart took the worker mid-turn, and the factory recovered the step
      // itself. The entry says who decided, and the bridge's message — which
      // names the boot — stays beside it as the detail.
      final attested = entryOf(
        'factory_attestation',
        'the factory recorded worker agent-1 stopped after a daemon restart '
            '(boot boot-2); its saved session resumes in the same checkout',
      );
      expect(
        attested.text,
        'Recovered after a restart: the factory resumed the worker',
      );
      expect(attested.detail, contains('boot-2'));
      expect(
        entryOf(
          'factory_restart_recovered',
          'a restart left the review in '
              'flight (boot boot-2); the review runs again for the same head',
        ).text,
        'Recovered after a restart',
      );
    });

    test(
      'a priority change names the new tier, the old one and the reason',
      () {
        final changed = entryOf('priority_changed', 'normal -> high');
        expect(changed.text, 'Priority set to high (was normal)');
        expect(changed.detail, 'normal -> high');

        final withReason = entryOf(
          'priority_changed',
          'normal -> urgent: drop everything else',
        );
        expect(
          withReason.text,
          'Priority set to urgent (was normal): drop everything else',
        );

        // A message this build cannot read still says the kind, not the raw
        // bridge words.
        expect(entryOf('priority_changed', '??').text, 'Priority changed');
      },
    );

    test('a policy answer names the choice it took and the options it passed '
        'over', () {
      // The factory took the worker's own in-scope recommendation and cleared
      // the question, so the card that offered every choice goes with it. The
      // options are still journalled on the report that asked, and the answer
      // names that report's effect (factory reliability finding 9).
      final asked = FactoryEffect.fromJson({
        'id': 'effect-1',
        'kind': 'implement',
        'status': 'completed',
        'workerRole': 'implementer',
        'round': 1,
        'approvalRevision': 1,
        'worker': null,
        'expectedHead': 'head-1',
        'expectedBase': 'base-1',
        'createdAt': '2026-11-17T09:10:00Z',
        'outcome': {
          'effectId': 'effect-1',
          'stopReason': 'completed',
          'error': '',
          'headSha': 'head-1',
          'treeSha': 'tree-1',
          'baseSha': 'base-1',
          'worker': null,
          'pr': null,
          'confirmed': true,
          'report': {
            'operationId': 'effect-1',
            'outcome': 'needs_input',
            'summary': '',
            'question': 'Should the guard also cover the batch path?',
            'reason': 'The plan is silent on the batch path.',
            'baseSha': 'base-1',
            'headSha': 'head-1',
            'inputsAccessible': true,
            'findings': <Object?>[],
            'choices': [
              {'label': 'Leave the batch path alone', 'recommended': true},
              {'label': 'Cover the batch path too'},
            ],
          },
        },
      });
      final entry = activityOf(
        factoryItem(
          effects: [asked],
          history: [
            factoryEvent(
              1,
              'answer_by_policy',
              'Leave the batch path alone',
              effectId: 'effect-1',
            ),
          ],
        ),
      ).single;

      expect(
        entry.text,
        'The factory took its own recommendation: Leave the batch path alone',
      );
      expect(entry.detail, 'Also offered: Cover the batch path too');
      expect(entry.who, 'The factory');
    });

    test('a policy answer with nothing passed over keeps the bridge’s words', () {
      // One choice was offered and taken: there is no other option to name, so
      // the entry keeps the detail it always had rather than an empty line.
      final chosenOnly = FactoryEffect.fromJson({
        'id': 'effect-1',
        'kind': 'implement',
        'status': 'completed',
        'workerRole': 'implementer',
        'round': 1,
        'approvalRevision': 1,
        'worker': null,
        'expectedHead': 'head-1',
        'expectedBase': 'base-1',
        'createdAt': '2026-11-17T09:10:00Z',
        'outcome': {
          'effectId': 'effect-1',
          'stopReason': 'completed',
          'error': '',
          'headSha': 'head-1',
          'treeSha': 'tree-1',
          'baseSha': 'base-1',
          'worker': null,
          'pr': null,
          'confirmed': true,
          'report': {
            'operationId': 'effect-1',
            'outcome': 'needs_input',
            'summary': '',
            'question': 'Which inspection?',
            'reason': 'the plan names one',
            'baseSha': 'base-1',
            'headSha': 'head-1',
            'inputsAccessible': true,
            'findings': <Object?>[],
            'choices': [
              {'label': 'The tree', 'recommended': true},
            ],
          },
        },
      });
      final entry = activityOf(
        factoryItem(
          effects: [chosenOnly],
          history: [
            factoryEvent(
              1,
              'answer_by_policy',
              'The tree',
              effectId: 'effect-1',
            ),
          ],
        ),
      ).single;
      expect(
        entry.detail,
        'The tree',
        reason: 'nothing was passed over, so the bridge’s message stands',
      );
    });

    test('an escalation step the factory took is its own, not the person’s', () {
      // An `auto` entry matches no role prefix and points at no effect, so
      // without reading the flag it would be attributed to the person reading.
      final entry = activityOf(
        factoryItem(
          history: [
            factoryEvent(
              1,
              'escalation_grant',
              'guided round granted instead of not_converging',
              auto: true,
            ),
          ],
        ),
      ).single;
      expect(entry.who, 'The factory');
    });

    test('a provider limit says which provider stopped which turn', () {
      final entry = entryOf(
        'provider_limited',
        'provider "ollama-cloud" limited the review turn, so the factory '
            'paused the provider until 2026-12-14T01:10:00Z and sends the '
            'turn again then: HTTP 429: weekly usage limit',
      );
      expect(
        entry.text,
        startsWith(
          'Ollama Cloud’s limit stopped the review '
          'turn; the factory sends the turn again at ',
        ),
      );
      expect(entry.text, isNot(contains('provider "')));
      expect(entry.detail, contains('HTTP 429'));
      expect(
        entryOf(
          'provider_limit_settled',
          'provider "ollama-cloud" refused the implement turn with a limit, '
              'so the turn ended without an outcome to confirm',
        ).text,
        'Ollama Cloud had refused the implement turn with a limit; it is sent '
        'again',
      );
    });

    test('a worker permission wait reads as the person’s', () {
      expect(
        entryOf('worker_permission', 'Run go test?').text,
        'The worker asked for your permission: Run go test?',
      );
      expect(
        entryOf('worker_permission', '').text,
        'The worker asked for your permission',
      );
      expect(
        entryOf('worker_permission_settled', '').text,
        "The worker's permission request was answered",
      );
    });

    test('an unknown kind keeps the bridge’s words', () {
      final entry = entryOf(
        'a_kind_from_a_newer_bridge',
        'something new happened',
      );
      expect(entry.text, 'something new happened');
      expect(entry.detail, 'a_kind_from_a_newer_bridge');
    });
  });

  /// One effect as a worker-state test writes one: only the fields the state
  /// is read from are varied.
  FactoryEffect effect({
    String id = 'effect-implementer',
    String kind = 'implement',
    String status = 'dispatched',
    String workerRole = 'implementer',
    Map<String, Object?>? outcome,
  }) => FactoryEffect.fromJson({
    'id': id,
    'kind': kind,
    'status': status,
    'workerRole': workerRole,
    'round': 1,
    'approvalRevision': 1,
    'worker': null,
    'expectedHead': 'head-1',
    'expectedBase': 'base-1',
    'createdAt': '2026-11-17T09:10:00Z',
    'outcome': ?outcome,
  });

  Map<String, Object?> outcome({String error = '', String outcome = ''}) => {
    'effectId': 'effect-implementer',
    'stopReason': 'completed',
    'error': error,
    'headSha': 'head-1',
    'treeSha': 'tree-1',
    'baseSha': 'base-1',
    'worker': null,
    'pr': null,
    'report': outcome.isEmpty
        ? null
        : {
            'operationId': 'effect-implementer',
            'outcome': outcome,
            'summary': '',
            'question': '',
            'reason': '',
            'baseSha': 'base-1',
            'headSha': 'head-1',
            'inputsAccessible': true,
            'findings': <Object?>[],
          },
    'confirmed': true,
  };

  WorkerState stateOf(String status, {Map<String, Object?>? result}) {
    final worker = factoryWorker();
    return workerStateOf(
      factoryItem(
        effects: [
          effect(id: worker.spawnEffectID, status: status, outcome: result),
        ],
      ),
      worker,
    );
  }

  test('a worker\u2019s state is what its own effect supports', () {
    // Parked wins over any effect: the worker is not running.
    final parked = factoryWorker(parked: true);
    expect(
      workerStateOf(
        factoryItem(effects: [effect(id: parked.spawnEffectID)]),
        parked,
      ),
      WorkerState.parked,
    );
    expect(stateOf('dispatched'), WorkerState.working);
    expect(stateOf('completed'), WorkerState.finished);
    // The fixture's own word for a finished effect.
    expect(stateOf('done'), WorkerState.finished);
    // Failure is the outcome's, not a status this build invents.
    expect(
      stateOf('completed', result: outcome(error: 'the worker exited 1')),
      WorkerState.failed,
    );
    expect(
      stateOf('completed', result: outcome(outcome: 'failed')),
      WorkerState.failed,
    );
    // Prepared and uncertain are not proof of anything: unknown, never
    // working.
    expect(stateOf('prepared'), WorkerState.unknown);
    expect(stateOf('uncertain'), WorkerState.unknown);
  });

  test('a worker with no effect of its own is unknown', () {
    final worker = factoryWorker(spawnEffectId: 'effect-missing');
    expect(
      workerStateOf(
        factoryItem(effects: [effect(id: 'effect-implementer')]),
        worker,
      ),
      WorkerState.unknown,
    );
    expect(workerStateOf(factoryItem(), worker), WorkerState.unknown);
  });

  test('a worker\u2019s state comes from its newest step, not its first', () {
    final worker = factoryWorker(
      agentId: 'agent-impl',
      role: 'implementer',
      spawnEffectId: 'spawn-1',
    );
    WorkerState stateFor(List<FactoryEffect> effects) =>
        workerStateOf(factoryItem(workers: [worker], effects: effects), worker);

    // Spawned and working.
    expect(
      stateFor([effect(id: 'spawn-1', kind: 'spawn', status: 'dispatched')]),
      WorkerState.working,
    );

    // Spawned then finished: the step it ran completed after the spawn did.
    expect(
      stateFor([
        effect(id: 'spawn-1', kind: 'spawn', status: 'completed'),
        effect(id: 'implement-1', status: 'completed'),
      ]),
      WorkerState.finished,
    );

    // Parked is still parked, whatever its effects say.
    final parked = factoryWorker(
      agentId: 'agent-impl',
      role: 'implementer',
      spawnEffectId: 'spawn-1',
      parked: true,
    );
    expect(
      workerStateOf(
        factoryItem(
          workers: [parked],
          effects: [effect(id: 'spawn-1', kind: 'spawn', status: 'completed')],
        ),
        parked,
      ),
      WorkerState.parked,
    );

    // Parked then resumed: the step it resumed into decides, not the spawn.
    final resumed = [
      effect(id: 'spawn-1', kind: 'spawn', status: 'completed'),
      effect(id: 'park-1', kind: 'park', status: 'completed'),
      effect(id: 'resume-1', kind: 'resume', status: 'completed'),
    ];
    expect(
      stateFor([...resumed, effect(id: 'implement-2', status: 'dispatched')]),
      WorkerState.working,
    );
    expect(
      stateFor([...resumed, effect(id: 'implement-2', status: 'completed')]),
      WorkerState.finished,
    );
    expect(
      stateFor([
        ...resumed,
        effect(
          id: 'implement-2',
          status: 'completed',
          outcome: outcome(error: 'the worker exited 1'),
        ),
      ]),
      WorkerState.failed,
    );
    expect(
      stateFor([
        ...resumed,
        effect(
          id: 'implement-2',
          status: 'completed',
          outcome: outcome(outcome: 'failed'),
        ),
      ]),
      WorkerState.failed,
    );
  });

  test(
    'another worker\u2019s step does not decide this worker\u2019s state',
    () {
      final reviewer = factoryWorker(
        agentId: 'agent-reviewer',
        role: 'reviewer',
        spawnEffectId: 'spawn-reviewer',
      );
      final implementer = factoryWorker(
        agentId: 'agent-impl',
        role: 'implementer',
        spawnEffectId: 'spawn-impl',
      );
      // The implementer finished its round; the reviewer is working. Each
      // worker reads its own role's newest step.
      final item = factoryItem(
        workers: [implementer, reviewer],
        effects: [
          effect(
            id: 'spawn-impl',
            kind: 'spawn',
            status: 'completed',
            workerRole: 'implementer',
          ),
          effect(id: 'impl-1', status: 'completed'),
          effect(
            id: 'spawn-reviewer',
            kind: 'spawn',
            status: 'completed',
            workerRole: 'reviewer',
          ),
          effect(
            id: 'review-1',
            kind: 'review',
            status: 'dispatched',
            workerRole: 'reviewer',
          ),
        ],
      );
      expect(workerStateOf(item, implementer), WorkerState.finished);
      expect(workerStateOf(item, reviewer), WorkerState.working);
    },
  );

  test(
    'a fresh worker of the same role stops the older worker\u2019s scan',
    () {
      final old = factoryWorker(
        agentId: 'agent-impl-1',
        role: 'implementer',
        spawnEffectId: 'spawn-1',
      );
      final fresh = factoryWorker(
        agentId: 'agent-impl-2',
        role: 'implementer',
        spawnEffectId: 'spawn-2',
      );
      final item = factoryItem(
        workers: [old, fresh],
        effects: [
          effect(id: 'spawn-1', kind: 'spawn', status: 'completed'),
          effect(id: 'impl-1', status: 'completed'),
          effect(id: 'spawn-2', kind: 'spawn', status: 'completed'),
          effect(id: 'impl-2', status: 'dispatched'),
        ],
      );
      // The older worker is done; only the newer one reads the newer step.
      expect(workerStateOf(item, old), WorkerState.finished);
      expect(workerStateOf(item, fresh), WorkerState.working);
    },
  );

  test('an unreadable time is unknown, not an epoch', () {
    List<ActivityEntry> activity(String at) => activityOf(
      factoryItem(history: [factoryEvent(1, 'created', 'created', at: at)]),
    );
    expect(
      activity('2026-11-17T09:30:00Z').single.at,
      DateTime.utc(2026, 11, 17, 9, 30),
    );
    expect(activity('').single.at, isNull);
    expect(activity('not-a-time').single.at, isNull);
  });

  test('an exact time names itself in the reader\'s zone', () {
    final label = exactTimeLabel(DateTime.utc(2026, 11, 17, 9, 30));
    expect(label, isNot(contains('UTC')));
    expect(RegExp(r'^\d{4}-\d\d-\d\d \d\d:\d\d$').hasMatch(label), isTrue);
  });

  test("a decision's reason says its times as local exact times", () {
    final decision = FactoryDecision.fromJson({
      'id': 'decision-1',
      'kind': 'question',
      'question': 'Which inspection?',
      'reason': 'The gate reopens at 2026-12-28T00:00:00Z.',
      'effectId': 'effect-1',
      'createdAt': '2026-11-17T09:40:00Z',
    });
    final label = exactTimeLabel(DateTime.utc(2026, 12, 28));
    final item = factoryItem(state: 'implementing', decision: decision);
    final view = WorkItemView.of('local', item);
    expect(view.decisionReason, contains(label));
    expect(view.decisionReason, isNot(contains('T00:00:00Z')));
    final ask = asksOf('local', item).single;
    expect(ask.body, contains(label));
    expect(ask.body, isNot(contains('T00:00:00Z')));
  });

  test('an activity entry says its times as local exact times, in its text and its detail', () {
    final entry = activityOf(
      factoryItem(
        history: [factoryEvent(1, 'held', 'Held since 2026-12-28T00:00:00Z')],
      ),
    ).single;
    final label = exactTimeLabel(DateTime.utc(2026, 12, 28));
    expect(entry.text, contains(label));
    expect(entry.detail, contains(label));
    expect(entry.text, isNot(contains('T00:00:00Z')));
    expect(entry.detail, isNot(contains('T00:00:00Z')));
  });

  test('one ask per pending draft, decision, recovery, completion', () {
    final decision = FactoryDecision.fromJson({
      'id': 'decision-1',
      'kind': 'question',
      'question': 'Which inspection?',
      'reason': 'the plan names two',
      'effectId': 'effect-1',
      'createdAt': '2026-11-17T09:40:00Z',
    });
    List<AskKind> kinds(FactoryItem item) => [
      for (final ask in asksOf('local', item)) ask.kind,
    ];
    expect(kinds(factoryItem(state: 'draft')), [AskKind.approvalDraft]);
    expect(kinds(factoryItem(state: 'draft', decision: decision)), [
      AskKind.approvalDraft,
      AskKind.decision,
    ]);
    expect(kinds(factoryItem(state: 'implementing', decision: decision)), [
      AskKind.decision,
    ]);
    expect(kinds(factoryItem(state: 'needs_input')), [AskKind.recovery]);
    expect(kinds(factoryItem(state: 'ready')), [AskKind.completion]);
    expect(kinds(factoryItem(state: 'implementing')), isEmpty);
  });

  test('asksOf adds a plan change ask when status has a pending revision', () {
    FactoryItemStatus pendingStatus(String? assessmentState) =>
        FactoryItemStatus(
          itemID: 'item-1',
          retryNeedsRounds: false,
          unpushed: 0,
          unpushedKnown: false,
          observedAt: '2026-11-17T09:00:00Z',
          waitingSince: '2026-11-17T09:00:00Z',
          pendingRevision: FactoryPendingPlanChange(
            id: 'rev-1',
            version: 3,
            baseRevision: 1,
            baseHash: 'hash-1',
            candidateHash: 'candidate-rev-1',
            createdBy: 'studio',
            createdAt: '2026-11-17T08:50:00Z',
            status: 'proposed',
            assessmentState: assessmentState,
          ),
        );
    final ask = asksOf(
      'local',
      factoryItem(state: 'implementing'),
      status: pendingStatus('unavailable'),
      now: DateTime.utc(2026, 11, 17, 9),
    ).single;
    expect(ask.kind, AskKind.planChange);
    expect(ask.id, 'item-1:planChange');
    expect(ask.title, 'Plan change proposed');
    expect(ask.body, 'Proposed by studio · 10m ago · not assessed');
    expect(ask.actions, const [
      AskAction('Review change', primary: true, kind: AskActionKind.open),
    ]);
    // It blocks the work until a person decides the change, so it is listed
    // under Needs you, and it names the proposal's own moment as its wait.
    expect(ask.blocking, isTrue);
    expect(ask.source, AskSource.factory);
    expect(ask.since, DateTime.utc(2026, 11, 17, 8, 50));
    // The assessment state in words: an answer, a failure, and one that never
    // ran.
    String words(String? state) => asksOf(
      'local',
      factoryItem(state: 'implementing'),
      status: pendingStatus(state),
      now: DateTime.utc(2026, 11, 17, 9),
    ).single.body;
    expect(words('not_requested'), endsWith('not assessed'));
    expect(words('assessed'), endsWith('assessed'));
    expect(words('failed'), endsWith('assessment failed'));
  });

  /// One pending decision of [kind], as the bridge records it.
  FactoryDecision decisionOf(String kind) => FactoryDecision.fromJson({
    'id': 'decision-1',
    'kind': kind,
    'question': 'Which inspection?',
    'reason': 'the plan names two',
    'effectId': 'effect-1',
    'createdAt': '2026-11-17T09:40:00Z',
  });

  test('a question is the one decision a person answers', () {
    final asks = asksOf(
      'local',
      factoryItem(state: 'implementing', decision: decisionOf('question')),
    );
    final ask = asks.single;
    expect(ask.kind, AskKind.decision);
    expect(ask.id, 'item-1:decision');
    expect(ask.title, 'Which inspection?');
    expect(ask.body, 'the plan names two');
    expect(ask.actions, [
      const AskAction('Answer', primary: true, kind: AskActionKind.reply),
    ]);
  });

  test('a question with choices offers each, then a reply', () {
    final decision = FactoryDecision.fromJson({
      'id': 'decision-1',
      'kind': 'question',
      'question': 'Which inspection?',
      'reason': 'the plan names two',
      'effectId': 'effect-1',
      'createdAt': '2026-11-17T09:40:00Z',
      'choices': [
        {'label': 'The tree', 'detail': 'shows where the work sits'},
        {
          'label': 'The activity',
          'detail': 'shows what happened',
          'recommended': true,
        },
        // A choice with no detail gets no line of its own.
        {'label': 'Neither', 'detail': '  '},
      ],
    });
    final ask = asksOf(
      'local',
      factoryItem(state: 'implementing', decision: decision),
    ).single;

    expect(
      [for (final action in ask.actions) action.label],
      ['The tree', 'The activity (recommended)', 'Neither', 'Answer'],
    );
    expect(
      [for (final action in ask.actions) action.kind],
      [
        AskActionKind.option,
        AskActionKind.option,
        AskActionKind.option,
        AskActionKind.reply,
      ],
    );
    expect(
      ask.actions.where((action) => action.primary),
      isEmpty,
      reason: 'the choices are equals and the reply is not preferred over them',
    );
    expect(
      ask.body,
      'the plan names two\n'
      'The tree: shows where the work sits\n'
      'The activity: shows what happened',
      reason:
          'one line per choice that has a detail, under the worker\u2019s '
          'reason',
    );
  });

  test('a question without choices still offers one primary Answer', () {
    final ask = asksOf(
      'local',
      factoryItem(state: 'implementing', decision: decisionOf('question')),
    ).single;
    expect(ask.body, 'the plan names two');
    expect(ask.actions, [
      const AskAction('Answer', primary: true, kind: AskActionKind.reply),
    ], reason: 'a question journalled before choices draws exactly as today');
  });

  test('a question journalled with no question text keeps its reason', () {
    // Before the worker's reason had a field of its own, the question was
    // stored in the reason and the question left empty.
    final legacy = FactoryDecision.fromJson({
      'id': 'decision-1',
      'kind': 'question',
      'question': '',
      'reason': 'Which inspection?',
      'effectId': 'effect-1',
      'createdAt': '2026-11-17T09:40:00Z',
    });
    final ask = asksOf(
      'local',
      factoryItem(state: 'implementing', decision: legacy),
    ).single;
    expect(ask.kind, AskKind.decision);
    expect(ask.body, 'Which inspection?', reason: 'shown as today');
    expect(ask.actions, [
      const AskAction('Answer', primary: true, kind: AskActionKind.reply),
    ]);
  });

  test('a check the forge cannot report offers going on or stopping', () {
    final decision = FactoryDecision.fromJson({
      'id': 'decision-1',
      'kind': 'checks_cannot_report',
      'question': '',
      'reason':
          'This plan requires checks that this project\u2019s Git host cannot '
          'report: check_run build. They can never arrive.',
      'effectId': 'effect-1',
      'createdAt': '2026-11-17T09:40:00Z',
      'personOnly': true,
      'choices': [
        {
          'label': 'Go on without these checks',
          'detail': 'Every other check still has to pass',
          'recommended': true,
        },
        {'label': 'Stop'},
      ],
    });
    final ask = asksOf(
      'local',
      factoryItem(state: 'checking', decision: decision),
    ).single;
    expect(ask.kind, AskKind.decision);
    expect(ask.title, 'These checks can never arrive');
    expect(
      ask.body,
      'This plan requires checks that this project\u2019s Git host cannot '
      'report: check_run build. They can never arrive.',
    );
    expect(
      [for (final action in ask.actions) action.label],
      ['Go on without these checks', 'Stop'],
    );
    expect(
      [for (final action in ask.actions) action.kind],
      [AskActionKind.option, AskActionKind.option],
      reason: 'the two choices are the card\u2019s actions, with no free reply',
    );
    expect(
      ask.actions.where((action) => action.primary).single.label,
      'Go on without these checks',
    );
  });

  test('an unknown outcome is reconciled, and never answered', () {
    final ask = asksOf(
      'local',
      factoryItem(
        state: 'recovering',
        decision: decisionOf('recovery'),
        workers: [factoryWorker(agentId: 'agent-1')],
        effects: [factoryEffect('implement', status: 'uncertain')],
      ),
    ).single;
    expect(ask.kind, AskKind.recovery);
    expect(ask.id, 'item-1:recovery');
    expect(
      ask.title,
      "The factory can't confirm whether the implementation finished",
    );
    expect(
      ask.body,
      contains('agent-1'),
      reason: 'the worker turn names the agent whose turn it was',
    );
    expect(
      ask.body,
      allOf(
        contains('agent-1'),
        contains(
          'The factory said: the plan names '
          'two',
        ),
      ),
      reason: 'the bridge\u2019s own words follow the explanation as evidence',
    );
    expect(ask.actions, [
      const AskAction(checkAgainLabel, primary: true),
      const AskAction(workerStoppedLabel),
    ], reason: 'a recovery is read again or attested, never retried');
  });

  test('a live runtime is stopped by the factory, not attested away', () {
    final item = factoryItem(
      state: 'recovering',
      decision: decisionOf('recovery'),
      workers: [factoryWorker(agentId: 'agent-1')],
    );
    final live = asksOf(
      'local',
      item,
      status: FactoryItemStatus(
        itemID: 'item-1',
        retryNeedsRounds: false,
        unpushed: 0,
        unpushedKnown: false,
        observedAt: '2026-11-17T09:45:00Z',
        waitingSince: '2026-11-17T09:45:00Z',
        actions: const ['retry', 'stop', 'reconcile', 'recover', 'stop_worker'],
      ),
    ).single;
    // The attestation is refused while a runtime is live, so it is not drawn
    // beside the action that stops the runtime first.
    expect(live.actions, [
      const AskAction(checkAgainLabel, primary: true),
      const AskAction(stopWorkerLabel),
    ]);
    final gone = asksOf(
      'local',
      item,
      status: FactoryItemStatus(
        itemID: 'item-1',
        retryNeedsRounds: false,
        unpushed: 0,
        unpushedKnown: false,
        observedAt: '2026-11-17T09:45:00Z',
        waitingSince: '2026-11-17T09:45:00Z',
        actions: const ['retry', 'stop', 'reconcile', 'recover'],
      ),
    ).single;
    expect(gone.actions, [
      const AskAction(checkAgainLabel, primary: true),
      const AskAction(workerStoppedLabel),
    ], reason: 'with no runtime the attestation stands on its own');
  });

  test('an attestation is offered only where a worker is named', () {
    final ask = asksOf(
      'local',
      factoryItem(state: 'recovering', decision: decisionOf('recovery')),
    ).single;
    expect(ask.actions, [
      const AskAction(checkAgainLabel, primary: true),
    ], reason: 'nothing names the worker a person would attest to');
  });

  test('a delivery choice offers its three answers, finish first', () {
    final ask = asksOf(
      'local',
      factoryItem(
        state: 'needs_input',
        decision: decisionOf('delivery_decision'),
      ),
    ).single;
    expect(ask.kind, AskKind.recovery);
    expect(ask.title, deliveryAskTitle);
    expect(ask.actions, [
      const AskAction(finishHereLabel, primary: true),
      const AskAction(newPullRequestLabel),
      const AskAction(handOverLabel),
    ], reason: 'finish is the one primary: it changes nothing on the forge');
    // The bridge's own sentence is the whole body: the Studio adds nothing.
    expect(ask.body, 'the plan names two');
    expect(ask.body, isNot(contains('cannot answer')));
  });

  test('a merged delivery waits on the person, not on implementing', () {
    // The bridge journals a delivery decision once its completion merged the
    // delivery pull request, and records the step it merged from (`set_ready`)
    // rather than a stage. The item waits on the person's choice, so it reads
    // as merged and needing them, never as work still going (factory
    // reliability, finding 3).
    final item = factoryItem(
      state: 'needs_input',
      stage: 'set_ready',
      decision: FactoryDecision.fromJson({
        'id': 'decision-1',
        'kind': 'delivery_decision',
        'question': '',
        'reason':
            'the completion merged delivery pull request #412; decide what '
            'the continued run does next',
        'effectId': 'effect-1',
        'createdAt': '2026-11-17T09:40:00Z',
      }),
      prs: [factoryPR(state: 'merged')],
    );

    expect(stageOf(item), Stage.ready);
    final view = WorkItemView.of('local', item);
    expect(view.stageWords, deliveryStageWords);
    expect(view.stageWords, isNot(contains('Implementing')));
    expect(threadOfItem('local', item).headline, deliveryWaitingWords);
    // The card it waits on is the delivery choice's own, with its three
    // answers: one question, not a stop.
    final ask = view.asks.single;
    expect(ask.title, deliveryAskTitle);
    expect(ask.actions, [
      const AskAction(finishHereLabel, primary: true),
      const AskAction(newPullRequestLabel),
      const AskAction(handOverLabel),
    ]);
  });

  test('a failure is offered a retry, and never an answer', () {
    final ask = asksOf(
      'local',
      factoryItem(state: 'needs_input', decision: decisionOf('worker_failed')),
    ).single;
    expect(ask.kind, AskKind.recovery);
    expect(ask.id, 'item-1:recovery');
    expect(ask.title, failedAskTitle);
    expect(ask.body, 'the plan names two');
    expect(ask.actions, [
      const AskAction(retryLabel, primary: true),
      const AskAction(changeRetryLabel),
    ]);
    expect(
      ask.actions.map((action) => action.label),
      isNot(contains('Answer')),
      reason: 'the bridge answers only a question',
    );
  });

  test('a stopping item is asked nothing about its decision', () {
    final asks = asksOf(
      'local',
      factoryItem(state: 'stopping', decision: decisionOf('worker_failed')),
    );
    expect(asks, isEmpty, reason: 'the work is being stopped, not continued');
  });

  test('an uncertain restack recovery names the step it is in', () {
    final ask = asksOf(
      'local',
      factoryItem(
        state: 'recovering',
        decision: decisionOf('recovery'),
        workers: [factoryWorker(agentId: 'agent-1')],
        effects: [factoryEffect('restack', status: 'uncertain')],
      ),
    ).single;
    expect(
      ask.title,
      "The factory can't tell whether moving the work onto its new base "
      'finished',
    );
    expect(ask.body, contains('No worker is involved'));
    expect(ask.body, isNot(contains('agent-1')));
  });

  /// A decision of [kind] whose reason is [reason], as the bridge records it.
  FactoryDecision decisionSaying(String kind, String reason) =>
      FactoryDecision.fromJson({
        'id': 'decision-1',
        'kind': kind,
        'question': 'Which inspection?',
        'reason': reason,
        'effectId': 'effect-1',
        'createdAt': '2026-11-17T09:40:00Z',
      });

  /// One item status as a card test writes one: the fields a card reads.
  FactoryItemStatus statusOf({
    String id = 'item-1',
    String cause = '',
    String next = '',
    int nextRound = 0,
    int continuing = 0,
    bool retryNeedsRounds = false,
    int unpushed = 0,
    bool unpushedKnown = false,
    String mergeable = '',
    FactoryWorkerStatus? worker,
    List<String>? actions,
    FactoryProviderPoolRoute? route,
    String? waitingReason,
  }) => FactoryItemStatus(
    itemID: id,
    cause: cause,
    next: next,
    nextRound: nextRound,
    continuing: continuing,
    retryNeedsRounds: retryNeedsRounds,
    unpushed: unpushed,
    unpushedKnown: unpushedKnown,
    mergeable: mergeable,
    worker: worker,
    actions: actions,
    route: route,
    waitingReason: waitingReason,
    observedAt: '2026-11-17T09:45:00Z',
    waitingSince: '2026-11-17T09:45:00Z',
  );

  group('now', () {
    /// The moment every relative age in this group is measured against.
    final now = DateTime.utc(2026, 11, 17, 10);

    /// One effect as the Now block reads it: its kind, its status and when it
    /// was created, which its age is measured from.
    FactoryEffect effectOf({
      String kind = 'implement',
      String status = 'completed',
      String createdAt = '2026-11-17T09:10:00Z',
    }) => FactoryEffect.fromJson({
      'id': 'effect-1',
      'kind': kind,
      'status': status,
      'workerRole': 'implementer',
      'round': 1,
      'approvalRevision': 1,
      'worker': null,
      'expectedHead': 'head-1',
      'expectedBase': 'base-1',
      'createdAt': createdAt,
    });

    /// One open pull request as the Now block reads it.
    FactoryPR pull({int number = 412, bool draft = false}) =>
        FactoryPR.fromJson({
          'number': number,
          'url': 'https://forge.test/o/r/pull/$number',
          'nodeId': 'node-$number',
          'headRef': 'factory/item-1',
          'baseRef': 'main',
          'headSha': 'head-$number',
          'baseSha': 'base-1',
          'state': 'open',
          'draft': draft,
        });

    test('now shows the step, the next step and unpushed work', () {
      final item = factoryItem(
        state: 'needs_input',
        decision: decisionSaying('worker_failed', 'the report was rejected'),
        effects: [effectOf()],
      );
      final rows = nowOf(
        item,
        statusOf(
          next: 'publish',
          unpushed: 2,
          unpushedKnown: true,
          worker: const FactoryWorkerStatus(
            agentID: 'agent-1',
            role: 'implementer',
            state: 'parked',
          ),
        ),
        now,
      );

      expect(rows.map((row) => row.name), [
        'Step',
        'Next',
        'Unpushed work',
        'Worker',
      ]);
      expect(rows[0].description, 'The implementation');
      expect(
        rows[0].value,
        'done · 50m',
        reason: 'the step says its status and how long it has been there',
      );
      expect(
        rows[1].description,
        'Nothing until you answer',
        reason: 'a decision the person holds stops the item wherever it was',
      );
      expect(
        rows[2].description,
        '2 commits on the worker, not on the pull request',
      );
      expect(rows[3].description, 'The implementer');
      expect(rows[3].value, 'parked');
    });

    test('a continuation says how much of the plan is left', () {
      final item = factoryItem(effects: [effectOf(status: 'dispatched')]);
      final rows = nowOf(
        item,
        statusOf(next: 'implement', nextRound: 2, continuing: 2),
        now,
      );

      final row = rows.singleWhere((each) => each.name == 'Continuing');
      expect(
        row.description,
        'continuing: 2 items left',
        reason: 'a hand-back under way says how many pieces of work remain',
      );
      expect(
        rows.singleWhere((each) => each.name == 'Next').description,
        'Starts implementation round 2',
      );

      // One item left reads in the singular, and a finished plan says nothing.
      final single = nowOf(item, statusOf(continuing: 1), now);
      expect(
        single.singleWhere((each) => each.name == 'Continuing').description,
        'continuing: 1 item left',
      );
      final finished = nowOf(item, statusOf(), now);
      expect(finished.any((each) => each.name == 'Continuing'), isFalse);
    });

    test('a live worker is said to have its runtime up, not to be running', () {
      final item = factoryItem(state: 'reviewing', effects: [effectOf()]);
      final rows = nowOf(
        item,
        statusOf(
          worker: const FactoryWorkerStatus(
            agentID: 'agent-2',
            role: 'reviewer',
            state: 'live',
          ),
        ),
        now,
      );

      final worker = rows.firstWhere((row) => row.name == 'Worker');
      expect(
        worker.value,
        'runtime up',
        reason: 'live is the runtime: an idle reviewer is live too',
      );
    });

    test('now without a status shows only what the item holds', () {
      final item = factoryItem(effects: [effectOf(status: 'dispatched')]);
      final rows = nowOf(item, null, now);

      expect(rows.map((row) => row.name), ['Step']);
      expect(
        rows.single.value,
        'running · 50m',
        reason: 'no status means no next step, no worker and no unpushed work',
      );
      expect(
        WorkItemView.of('local', item, now: now).now.single.description,
        'The implementation',
        reason: 'the view carries the rows the page draws',
      );
    });

    // The route its approved pool admitted the implementer turn on (factory
    // provider pools design): the page says which model the turn runs on
    // rather than leaving it to be inferred. A turn outside a pool keeps no
    // route row.
    test('a pooled turn names its route, and a pinned turn names none', () {
      final item = factoryItem(state: 'implementing');
      final pooled = nowOf(
        item,
        statusOf(
          route: const FactoryProviderPoolRoute(
            model: 'ollama-cloud/deepseek-v4.1-flash:1214',
            thinking: 'high',
          ),
        ),
        now,
      );
      final route = pooled.firstWhere((row) => row.name == 'Route');
      expect(route.description, 'ollama-cloud/deepseek-v4.1-flash:1214 · high');

      final plain = nowOf(
        item,
        statusOf(route: const FactoryProviderPoolRoute(model: 'alpha/model')),
        now,
      );
      expect(
        plain.firstWhere((row) => row.name == 'Route').description,
        'alpha/model',
        reason: 'a route with the model’s own effort names the model alone',
      );

      final pinned = nowOf(item, statusOf(), now);
      expect(pinned.any((row) => row.name == 'Route'), isFalse);
    });

    // The scheduler owes the item its next step and its checks have answered:
    // the bridge's WaitingReason says what it is about to derive, which the
    // page shows in the Next row rather than leaving the person to guess.
    test('a waiting reason is said in the Next row', () {
      final item = factoryItem(state: 'checking');
      final rows = nowOf(
        item,
        statusOf(
          waitingReason:
              'the scheduler is about to derive this item\u2019s next step: '
              'its checks finished on 1a2b3c4d and nothing else is running',
        ),
        now,
      );
      final next = rows.firstWhere((row) => row.name == 'Next');
      expect(
        next.description,
        startsWith(
          'The scheduler is about to derive this item\u2019s next step',
        ),
      );

      // A step already derived keeps its own Next row, not the wait's words.
      final derived = nowOf(
        item,
        statusOf(next: 'publish', waitingReason: 'about to derive'),
        now,
      );
      expect(
        derived.firstWhere((row) => row.name == 'Next').description,
        'Pushes the kept work, then waits for checks',
      );
    });

    test('a conflicting pull request says so', () {
      final item = factoryItem(
        prs: [pull()],
        rounds: [
          factoryRound(
            ci: factoryCI(
              checks: [
                factoryCheck(name: 'test'),
                factoryCheck(name: 'build', conclusion: 'failure'),
              ],
            ),
          ),
        ],
      );
      final rows = nowOf(item, statusOf(mergeable: 'conflicting'), now);
      final row = rows.singleWhere((each) => each.name == 'Pull request');

      expect(row.description, '#412 · ready · conflicts with main');
      expect(
        row.value,
        '1 of 2 checks passed',
        reason:
            'the CI evidence carries no expected count, so it is its checks',
      );

      // A forge that has not computed mergeability is not a conflict.
      final clean = nowOf(item, statusOf(mergeable: 'unknown'), now);
      expect(
        clean.singleWhere((each) => each.name == 'Pull request').description,
        '#412 · ready',
      );
    });

    test('a draft pull request and an unpushed count of one read in words', () {
      final item = factoryItem(prs: [pull(draft: true)]);
      final rows = nowOf(item, statusOf(unpushed: 1, unpushedKnown: true), now);
      expect(
        rows.singleWhere((each) => each.name == 'Pull request').description,
        '#412 · draft',
      );
      expect(
        rows.singleWhere((each) => each.name == 'Unpushed work').description,
        '1 commit on the worker, not on the pull request',
      );
      // Unknown is not zero: a checkout the bridge could not read says nothing.
      final unknown = nowOf(
        item,
        statusOf(unpushed: 3, unpushedKnown: false),
        now,
      );
      expect(unknown.any((each) => each.name == 'Unpushed work'), isFalse);
    });
  });

  test('a rejected report card explains and notes the next step', () {
    final item = factoryItem(
      state: 'needs_input',
      decision: decisionSaying(
        'worker_failed',
        'factory worker result invalid: factory: completed implementer report '
            'requires a narration',
      ),
      effects: [
        FactoryEffect.fromJson({
          'id': 'effect-1',
          'kind': 'implement',
          'status': 'failed',
          'workerRole': 'implementer',
          'round': 1,
          'approvalRevision': 1,
          'expectedHead': 'head-1',
          'expectedBase': 'base-1',
          'createdAt': '2026-11-17T09:10:00Z',
        }),
      ],
    );
    final ask = asksOf(
      'local',
      item,
      status: statusOf(cause: 'report_rejected', next: 'publish'),
    ).single;
    expect(ask.title, "The worker's report couldn't be read");
    expect(ask.body, startsWith("The implementer finished its turn"));
    expect(
      ask.body,
      endsWith(
        'The factory said: factory worker result invalid: factory: completed '
        'implementer report requires a narration',
      ),
      reason: 'the bridge\u2019s own words follow the explanation as evidence',
    );
    expect(ask.actions.first.label, retryLabel);
    expect(
      ask.actions.first.note,
      'Pushes the kept work, then waits for checks',
      reason: 'the button says what the retry continues into',
    );
    expect(ask.actions.last, const AskAction(changeRetryLabel));
  });

  test('a ci_wait the bridge keeps raises no card', () {
    // The bridge keeps a check wait and resumes it by itself as soon as the
    // forge answers, so the Studio never asks anyone to press Keep waiting for
    // a wait that is not theirs.
    final asks = asksOf(
      'local',
      factoryItem(
        state: 'needs_input',
        decision: decisionSaying('ci_wait', 'checks still pending'),
      ),
      status: statusOf(next: 'review'),
    );
    expect(asks, isEmpty, reason: 'the item waits for its checks by itself');
  });

  test('ci_wait still has its D3 words', () {
    // The wording stays for any surface that names a long check wait, even
    // though a kept wait raises no card of its own.
    final copy = stopCopyOf('ci_wait', '');
    expect(copy.title, 'The checks are taking a long time');
    expect(copy.explanation, 'Required checks are still pending.');
    expect(nextStepNote('review', 0), 'Starts the review');
  });

  test('without a status the card still explains from the kind', () {
    final ask = asksOf(
      'local',
      factoryItem(
        state: 'needs_input',
        decision: decisionSaying('exhausted', 'no clean review'),
      ),
    ).single;
    expect(ask.title, 'The repair rounds are used up');
    expect(ask.body, startsWith('Every allowed round finished'));
    expect(
      ask.actions.first.note,
      isNull,
      reason: 'a bridge that names no next step has no note to give',
    );
  });

  test('a typed publication hold explains what could not be verified', () {
    final ask = asksOf(
      'local',
      factoryItem(
        state: 'recovering',
        decision: decisionSaying(
          'recovery',
          'the checkout contains uncommitted changes',
        ),
        workers: [factoryWorker(agentId: 'agent-1')],
      ),
      status: statusOf(cause: 'publish_failed'),
    ).single;
    expect(ask.title, 'The Factory couldn’t publish the changes');
    expect(ask.body, 'the checkout contains uncommitted changes');
    expect(ask.actions, [const AskAction(checkAgainLabel, primary: true)]);
  });

  test(
    'a legacy publication hold filters worker controls from served actions',
    () {
      final item = factoryItem(
        state: 'recovering',
        decision: decisionSaying('recovery', 'the remote branch changed'),
        effects: [
          factoryEffect('publish', status: 'uncertain'),
          factoryEffect('park', status: 'completed'),
        ],
        workers: [factoryWorker(agentId: 'agent-1')],
      );
      for (final status in [
        null,
        statusOf(
          cause: 'recovery',
          actions: ['reconcile', 'recover', 'stop_worker'],
        ),
      ]) {
        final ask = asksOf('local', item, status: status).single;
        expect(ask.title, 'The Factory couldn’t publish the changes');
        expect(ask.body, 'the remote branch changed');
        expect(ask.actions, [const AskAction(checkAgainLabel, primary: true)]);
      }
    },
  );

  test('automatic publication recovery appears only in activity', () {
    final item = factoryItem(
      state: 'checking',
      effects: [factoryEffect('publish', status: 'completed')],
      history: [
        factoryEvent(
          1,
          'publish_recovery_prepared',
          'Integrated the recorded seed and the detached implementation for publication',
          effectId: 'effect-publish',
        ),
      ],
    );
    expect(asksOf('local', item), isEmpty);
    final activity = activityOf(item).single;
    expect(activity.who, 'The factory');
    expect(activity.text, 'The Factory prepared publication recovery');
    expect(activity.detail, contains('Integrated the recorded seed'));
  });

  test('recovery keeps its two actions', () {
    final ask = asksOf(
      'local',
      factoryItem(
        state: 'recovering',
        decision: decisionSaying('recovery', 'the worker vanished'),
        workers: [factoryWorker(agentId: 'agent-1')],
        effects: [factoryEffect('implement', status: 'uncertain')],
      ),
      status: statusOf(cause: 'recovery', next: 'publish'),
    ).single;
    expect(
      ask.title,
      "The factory can't confirm whether the implementation finished",
    );
    expect(ask.actions, [
      const AskAction(checkAgainLabel, primary: true),
      const AskAction(workerStoppedLabel),
    ], reason: 'a recovery is read again or attested, never retried');
    expect(
      ask.actions.map((action) => action.note),
      everyElement(isNull),
      reason: 'a recovery command continues nothing, so it has no next step',
    );
  });

  test('served actions choose the stop card\u2019s buttons', () {
    // The bridge admits only what the controller would accept (factory-manager
    // D4): the card offers its list as served, in its order.
    final ask = asksOf(
      'local',
      factoryItem(
        state: 'needs_input',
        decision: decisionSaying('exhausted', 'no clean review'),
      ),
      status: statusOf(
        cause: 'report_rejected',
        next: 'publish',
        actions: ['retry', 'stop'],
      ),
    ).single;
    expect(ask.actions.map((action) => action.label), [
      retryLabel,
      changeRetryLabel,
      stopLabel,
    ]);
    expect(
      ask.actions.first.note,
      isNotNull,
      reason: 'a served retry keeps the next step the bridge names',
    );
    expect(
      ask.actions.where((action) => action.primary).single.label,
      retryLabel,
      reason: 'the bridge\u2019s first kind is the card\u2019s one primary',
    );
  });

  test('adopt head is never primary', () {
    // The bridge lists the adoption first when both are admitted, but the card
    // never puts it in the primary slot: the person reads the decision, the
    // pull request and the head before choosing it
    // (web/bridge/factory_adopt_head.go).
    final ask = asksOf(
      'local',
      factoryItem(
        state: 'needs_input',
        decision: decisionSaying('conflict', 'the head was rebased'),
        prs: [factoryPR()],
      ),
      status: statusOf(actions: ['adopt_head', 'retry']),
    ).single;
    expect(ask.actions.map((action) => action.label), [
      adoptHeadLabel,
      retryLabel,
    ], reason: 'the served order is kept, and a conflict offers no retry form');
    expect(
      ask.actions.where((action) => action.primary).single.label,
      retryLabel,
      reason: 'the retry is the primary, though the adoption is served first',
    );
  });

  test('without served actions the local choice stays', () {
    // An older bridge carries no list; the card falls back to reading the
    // decision's kind, so nothing regresses where the field is absent.
    final ask = asksOf(
      'local',
      factoryItem(
        state: 'needs_input',
        decision: decisionSaying('exhausted', 'no clean review'),
      ),
      status: statusOf(cause: 'report_rejected', next: 'publish'),
    ).single;
    expect(ask.actions.map((action) => action.label), [
      retryLabel,
      changeRetryLabel,
    ]);
    expect(ask.actions.first.primary, isTrue);
  });

  test('a served action list without retry offers no retry', () {
    // A need that cannot be met is dropped or the item stopped, and the bridge
    // admits exactly those: a retry it would refuse is not drawn.
    final item = FactoryItem.fromJson({
      ...factoryItem(state: 'needs_input').toJson(),
      'needs': ['item-2'],
      'decision': {
        'id': 'decision-1',
        'kind': 'need_failed',
        'question': '',
        'reason': 'need item-2 (The base) was stopped; drop the need or stop',
        'effectId': '',
        'needId': 'item-2',
        'createdAt': '2026-11-17T09:30:00Z',
      },
    });
    final ask = asksOf(
      'local',
      item,
      status: statusOf(actions: ['drop_need', 'stop']),
    ).single;
    expect(ask.actions.map((action) => action.label), [
      dropNeedLabel,
      stopLabel,
    ]);
    expect(
      ask.actions.map((action) => action.label),
      isNot(contains(retryLabel)),
    );
    expect(ask.actions.first.primary, isTrue);
  });

  test('an item with no decision keeps the stall it already asked about', () {
    final ask = asksOf('local', factoryItem(state: 'needs_input')).single;
    expect(ask.kind, AskKind.recovery);
    expect(ask.title, 'The work needs a recovery');
    expect(
      ask.actions,
      [const AskAction(continueLabel, primary: true)],
      reason:
          'continuing reconciles, which is the one command this state takes; '
          'no context choice is offered because none is carried',
    );
  });

  test('the view names the decision\u2019s kind and the last worker', () {
    final view = WorkItemView.of(
      'local',
      factoryItem(
        state: 'recovering',
        decision: decisionOf('recovery'),
        workers: [
          factoryWorker(agentId: 'agent-1', role: 'implementer'),
          factoryWorker(agentId: 'agent-2', role: 'reviewer'),
        ],
      ),
    );
    expect(view.decisionKind, 'recovery');
    expect(view.decisionID, 'decision-1');
    expect(view.workerID, 'agent-2', reason: 'the worker that ran last');
    expect(
      WorkItemView.of('local', factoryItem()).decisionKind,
      isEmpty,
      reason: 'no decision is no kind',
    );
    expect(WorkItemView.of('local', factoryItem()).workerID, isEmpty);
  });

  test('the view names the worker the unconfirmed effect names', () {
    final implementer = factoryWorker(agentId: 'agent-1', role: 'implementer');
    final reviewer = factoryWorker(
      agentId: 'agent-2',
      role: 'reviewer',
      spawnEffectId: 'effect-reviewer',
    );
    final view = WorkItemView.of(
      'local',
      factoryItem(
        state: 'recovering',
        decision: decisionOf('recovery'),
        workers: [implementer, reviewer],
        effects: [
          factoryEffect('implement', status: 'uncertain', worker: implementer),
        ],
      ),
    );
    expect(
      view.workerID,
      'agent-1',
      reason: 'the worker whose turn nobody can read',
    );

    // With every effect completed, the attestation falls back to the last
    // worker.
    final settled = WorkItemView.of(
      'local',
      factoryItem(
        state: 'recovering',
        decision: decisionOf('recovery'),
        workers: [implementer, reviewer],
        effects: [
          factoryEffect('implement', status: 'completed', worker: implementer),
        ],
      ),
    );
    expect(settled.workerID, 'agent-2');
  });

  test(
    'the view carries the bridge\u2019s priority and whether it is set-able',
    () {
      FactoryItemStatus status({
        required String itemId,
        String? priority,
        String? effectivePriority,
        String? inheritedFrom,
      }) => FactoryItemStatus.fromJson({
        'itemId': itemId,
        'retryNeedsRounds': false,
        'unpushed': 0,
        'unpushedKnown': false,
        'observedAt': '2026-12-12T12:00:00Z',
        'waitingSince': '',
        'priority': ?priority,
        'effectivePriority': ?effectivePriority,
        'inheritedFrom': ?inheritedFrom,
      });

      final donor = factoryItem(
        id: 'item-1',
        title: 'Fix the sign-in redirect',
        state: 'queued',
      );
      final item = factoryItem(id: 'item-2', state: 'queued');
      final view = WorkItemView.of(
        'local',
        item,
        items: [donor, item],
        status: status(
          itemId: 'item-2',
          priority: 'normal',
          effectivePriority: 'urgent',
          inheritedFrom: 'item-1',
        ),
      );
      expect(view.priority.own, FactoryPriority.normal);
      expect(view.priority.effective, FactoryPriority.urgent);
      expect(view.priority.inherited, isTrue);
      expect(view.priority.inheritedFromTitle, 'Fix the sign-in redirect');
      expect(view.canSetPriority, isTrue);

      // Without a status the item's own stored tier is the whole answer.
      final own = WorkItemView.of(
        'local',
        factoryItem(state: 'queued', priority: 'high'),
      );
      expect(own.priority.own, FactoryPriority.high);
      expect(own.priority.effective, FactoryPriority.high);
      expect(own.priority.inherited, isFalse);
    },
  );

  test('a terminal item cannot have its priority set', () {
    for (final state in const ['stopping', 'stopped', 'closed', 'discarded']) {
      expect(
        WorkItemView.of('local', factoryItem(state: state)).canSetPriority,
        isFalse,
        reason: state,
      );
    }
    for (final state in const ['draft', 'queued', 'implementing', 'ready']) {
      expect(
        WorkItemView.of('local', factoryItem(state: state)).canSetPriority,
        isTrue,
        reason: state,
      );
    }
  });

  test('a finished item asks for nothing', () {
    final item = factoryItem(
      state: 'closed',
      completion: FactoryCompletion.fromJson({
        'status': 'complete',
        'links': [],
        'records': [],
      }),
    );
    expect(asksOf('local', item), isEmpty);
  });

  test('a need is read from the item it names', () {
    // The dependent waits on two items: one that is ready and one that
    // stopped. Neither state is on the dependent — both are read from the
    // items themselves, so a need that moves is shown moving.
    final item = FactoryItem.fromJson({
      ...factoryItem(state: 'queued').toJson(),
      'needs': ['item-2', 'item-3'],
    });
    final view = WorkItemView.of(
      'local',
      item,
      items: [
        item,
        factoryItem(id: 'item-2', title: 'The base', state: 'ready'),
        factoryItem(id: 'item-3', title: 'The other base', state: 'stopped'),
        // A fourth item that needs this one, which is what "Needed by" names.
        FactoryItem.fromJson({
          ...factoryItem(id: 'item-4', title: 'The dependent').toJson(),
          'needs': ['item-1'],
        }),
      ],
    );

    expect(view.needs.map((need) => need.id), ['item-2', 'item-3']);
    expect(view.needs.first.title, 'The base');
    expect(view.needs.first.state, NeedState.ready);
    expect(view.needs.last.state, NeedState.failed);
    expect(view.neededBy, ['The dependent']);
    expect(view.targetBranch, 'main');
  });

  test('a need whose item is not read is waiting, never failed', () {
    final item = FactoryItem.fromJson({
      ...factoryItem(state: 'queued').toJson(),
      'needs': ['item-9'],
    });
    // No repository list: nothing is known about the need, so it is not
    // claimed to have failed.
    expect(
      WorkItemView.of('local', item).needs.single.state,
      NeedState.waiting,
    );
    // It is in the list the caller was given and it is stopped: failed.
    expect(
      WorkItemView.of(
        'local',
        item,
        items: [factoryItem(id: 'item-9', state: 'stopped')],
      ).needs.single.state,
      NeedState.failed,
    );
    // A merged delivery pull request is what closes an item that succeeded.
    expect(
      WorkItemView.of(
        'local',
        item,
        items: [
          factoryItem(
            id: 'item-9',
            state: 'closed',
            prs: [factoryPR(state: 'merged')],
          ),
        ],
      ).needs.single.state,
      NeedState.merged,
    );
  });

  test('the stack line says where the base stands', () {
    WorkItemStack stack(String state) => WorkItemStack(
      baseBranch: 'factory/item-2',
      kind: 'need',
      state: state,
      needs: const [
        WorkItemNeed(id: 'item-2', title: 'The base', state: NeedState.ready),
      ],
    );
    expect(stack('stacked').line, 'Based on The base');
    expect(stack('restacking').line, 'Restacking onto The base');
    expect(stack('waiting').line, 'Waiting for The base to be ready');
    // Several needs' heads are named, not just the first.
    expect(
      const WorkItemStack(
        baseBranch: 'factory/integration/item-1',
        kind: 'integration',
        state: 'stacked',
        needs: [
          WorkItemNeed(id: 'item-2', title: 'The base', state: NeedState.ready),
          WorkItemNeed(
            id: 'item-3',
            title: 'The other',
            state: NeedState.ready,
          ),
        ],
      ).line,
      'Based on The base and The other',
    );
  });

  test('a need decision reads in words and asks for a drop or a stop', () {
    // The need's id comes from the decision's own field: nothing is parsed
    // out of the prose.
    final item = FactoryItem.fromJson({
      ...factoryItem(state: 'needs_input').toJson(),
      'needs': ['item-2'],
      'decision': {
        'id': 'decision-1',
        'kind': 'need_failed',
        'question': '',
        'reason':
            'need item-2 (The base) was stopped; drop the need or stop this '
            'item to go on',
        'effectId': '',
        'needId': 'item-2',
        'createdAt': '2026-11-17T09:30:00Z',
      },
    });
    final ask = asksOf('local', item).single;
    expect(ask.kind, AskKind.recovery);
    expect(ask.title, needFailedAskTitle);
    expect(ask.body, contains('item-2'));
    expect(ask.actions, [
      const AskAction(dropNeedLabel, primary: true),
      const AskAction(stopLabel),
    ]);
    expect(
      WorkItemView.of('local', item).decisionNeedID,
      'item-2',
      reason: 'the need the drop command takes',
    );
  });

  test('a pull request based on a need waits for that need to merge', () {
    final item = FactoryItem.fromJson({
      ...factoryItem(state: 'ready').toJson(),
      'needs': ['item-2'],
      'prs': [factoryPR(baseRef: 'factory/item-2').toJson()],
    });
    final repo = [
      item,
      factoryItem(id: 'item-2', title: 'The base', state: 'ready'),
    ];
    expect(
      WorkItemView.of('local', item, items: repo).mergeAfter()?.title,
      'The base',
    );

    // A pull request that lands on the target branch waits for nothing.
    final ordinary = FactoryItem.fromJson({
      ...factoryItem(state: 'ready').toJson(),
      'needs': ['item-2'],
      'prs': [factoryPR().toJson()],
    });
    expect(
      WorkItemView.of('local', ordinary, items: repo).mergeAfter(),
      isNull,
    );
  });

  group('the Checks stage', () {
    FactoryItem checking(List<FactoryCheck>? checks) => factoryItem(
      state: 'checking',
      rounds: [
        factoryRound(
          number: 1,
          ci: checks == null ? null : factoryCI(checks: checks),
        ),
      ],
    );

    test(
      'checking is its own stage, in words, between Implement and Review',
      () {
        expect(Stage.values, [
          Stage.plan,
          Stage.implement,
          Stage.checks,
          Stage.review,
          Stage.ready,
        ]);
        final item = factoryItem(state: 'checking');
        expect(stageOf(item), Stage.checks);
        expect(WorkItemView.of('local', item).stageWords, 'Waiting for checks');
        expect(threadOfItem('local', item).headline, 'Waiting for checks');
        // Reviewing is still reviewing, and a repair round is implementing.
        expect(stageOf(factoryItem(state: 'reviewing')), Stage.review);
        expect(
          WorkItemView.of('local', factoryItem(state: 'reviewing')).stageWords,
          'Reviewing',
        );
        expect(stageOf(factoryItem(state: 'repairing')), Stage.implement);
      },
    );

    test('a reviewer reading a head whose checks still run says both', () {
      final running = factoryItem(
        state: 'reviewing',
        rounds: [
          factoryRound(
            number: 1,
            ci: factoryCI(
              checks: [
                factoryCheck(name: 'test'),
                factoryCheck(
                  name: 'build',
                  status: 'in_progress',
                  conclusion: '',
                ),
              ],
            ),
          ),
        ],
      );
      expect(stageOf(running), Stage.review);
      expect(checksRunBesideReview(running), isTrue);
      expect(
        WorkItemView.of('local', running).stageWords,
        'Reviewing · checks running',
      );
      expect(
        threadOfItem('local', running).headline,
        'Reviewing · checks running',
      );

      // Every check of the head finished: the item is only reviewing.
      final finished = factoryItem(
        state: 'reviewing',
        rounds: [
          factoryRound(number: 1, ci: factoryCI(checks: [factoryCheck()])),
        ],
      );
      expect(checksRunBesideReview(finished), isFalse);
      expect(WorkItemView.of('local', finished).stageWords, 'Reviewing');

      // A round with no CI evidence says nothing about checks, and neither does
      // a state that is not reviewing.
      expect(
        checksRunBesideReview(
          factoryItem(state: 'reviewing', rounds: [factoryRound()]),
        ),
        isFalse,
      );
      expect(
        checksRunBesideReview(
          factoryItem(
            state: 'checking',
            rounds: [
              factoryRound(
                ci: factoryCI(
                  checks: [
                    factoryCheck(
                      name: 'build',
                      status: 'in_progress',
                      conclusion: '',
                    ),
                  ],
                ),
              ),
            ],
          ),
        ),
        isFalse,
      );
    });

    test('an interrupted item keeps the Checks stage when it was recorded', () {
      expect(
        stageOf(factoryItem(state: 'needs_input', stage: 'checks')),
        Stage.checks,
      );
    });

    test('progress reads the latest round with the check classifier', () {
      final progress = ChecksProgress.of(
        checking([
          factoryCheck(name: 'build'),
          factoryCheck(name: 'lint', conclusion: 'skipped'),
          factoryCheck(name: 'unit', status: 'in_progress', conclusion: ''),
          factoryCheck(name: 'e2e', status: 'queued', conclusion: ''),
        ]),
      );

      expect(progress.total, 4);
      expect(progress.passed, 2);
      expect(progress.failed, 0);
      expect(progress.hasFailure, isFalse);
      expect(progress.words, '2 of 4 checks passed');
    });

    test('the count agrees with the work item\u2019s own check list', () {
      final item = checking([
        factoryCheck(name: 'a'),
        factoryCheck(name: 'b', conclusion: 'failure'),
        factoryCheck(name: 'c', status: 'in_progress', conclusion: ''),
      ]);

      final view = WorkItemView.of('local', item);
      final progress = ChecksProgress.of(item);

      expect(
        progress.passed,
        view.checks.where((c) => c.state == WorkItemCheckState.passed).length,
      );
      expect(
        progress.failed,
        view.checks.where((c) => c.state == WorkItemCheckState.failed).length,
      );
      expect(progress.total, view.checks.length);
    });

    test('a failed check reads as failed, and the words say how many', () {
      final progress = ChecksProgress.of(
        checking([
          factoryCheck(name: 'build'),
          factoryCheck(name: 'unit', conclusion: 'failure'),
          factoryCheck(name: 'lint', conclusion: 'cancelled'),
        ]),
      );

      expect(progress.hasFailure, isTrue);
      expect(progress.words, '1 of 3 checks passed \u00b7 2 failed');
    });

    test('a single check is not plural', () {
      expect(
        ChecksProgress.of(checking([factoryCheck()])).words,
        '1 of 1 check passed',
      );
    });

    test('no evidence waits for the checks to start, never 0 of 0', () {
      for (final item in [
        factoryItem(state: 'checking'),
        checking(null),
        checking(const []),
      ]) {
        final progress = ChecksProgress.of(item);
        expect(progress.hasEvidence, isFalse);
        expect(progress.hasFailure, isFalse);
        expect(progress.words, 'Waiting for checks to start');
      }
    });

    test('only the latest round counts', () {
      final item = factoryItem(
        state: 'checking',
        rounds: [
          factoryRound(
            number: 1,
            ci: factoryCI(
              checks: [factoryCheck(name: 'unit', conclusion: 'failure')],
            ),
          ),
          factoryRound(number: 2, ci: factoryCI(checks: [factoryCheck()])),
        ],
      );

      expect(ChecksProgress.of(item).words, '1 of 1 check passed');
    });
  });

  group('stop copy', () {
    test('a rejected report names the worker and keeps the work', () {
      final copy = stopCopyOf(
        'worker_failed',
        'report_rejected',
        role: 'implementer',
      );
      expect(copy.title, "The worker's report couldn't be read");
      expect(copy.explanation.toLowerCase(), contains('the implementer'));
      expect(copy.explanation, contains('kept in the checkout'));
    });

    test('a forge stop names the forge, not one product', () {
      final copy = stopCopyOf('ci_unavailable', 'forge_unreachable');
      expect(copy.title, "The forge can't be reached");
      expect(copy.explanation, contains('pull request'));
    });

    test('an unreadable repository stop points at the token', () {
      final copy = stopCopyOf('ci_unavailable', repositoryUnreadableCause);
      expect(copy.title, "The repository can't be read");
      expect(copy.explanation, contains('Settings › Connections'));
      expect(copy.explanation, contains('target branch'));
      expect(copy.explanation, isNot(contains('pull request')));
      expect(copy.explanation, isNot(contains('checks')));
    });

    test('the item view knows its stop is an unreadable repository', () {
      FactoryItemStatus status(String cause) => FactoryItemStatus(
        itemID: 'item-1',
        cause: cause,
        retryNeedsRounds: false,
        unpushed: 0,
        unpushedKnown: false,
        observedAt: '',
        waitingSince: '',
      );
      expect(
        WorkItemView.of(
          'local',
          factoryItem(),
          status: status(repositoryUnreadableCause),
        ).repositoryUnreadableStop,
        isTrue,
      );
      expect(
        WorkItemView.of(
          'local',
          factoryItem(),
          status: status('forge_unreachable'),
        ).repositoryUnreadableStop,
        isFalse,
      );
      expect(WorkItemView.of('local', factoryItem()).stopCause, isEmpty);
    });

    test('a retrying forge stop says it carries on by itself', () {
      final copy = stopCopyOf('ci_unavailable', 'forge_retrying');
      expect(
        copy.title,
        'The forge has been unreachable for a while',
        reason:
            'a stop that clears itself is not the same stop as a dead forge',
      );
      expect(copy.explanation, contains('carries on by itself'));
    });

    test('a failed step names the step', () {
      final copy = stopCopyOf('worker_failed', 'step_failed', step: 'publish');
      expect(copy.title, 'Publishing the work failed');
      expect(
        copy.explanation,
        'The factory could not finish publishing the '
        'work.',
      );
    });

    test('checks blocked and forge unreachable differ', () {
      final blocked = stopCopyOf('ci_unavailable', 'checks_blocked');
      final unreachable = stopCopyOf('ci_unavailable', 'forge_unreachable');
      expect(blocked.title, "The checks can't pass as they are");
      expect(unreachable.title, "The forge can't be reached");
      expect(blocked.explanation, isNot(unreachable.explanation));
    });

    test('recovery names the agent on a worker turn', () {
      for (final (step, words) in [
        ('implement', 'the implementation'),
        ('describe', 'the description'),
        ('review', 'the review'),
      ]) {
        final named = stopCopyOf(
          'recovery',
          'recovery',
          step: step,
          agent: 'agent-2',
        );
        expect(
          named.title,
          "The factory can't confirm whether $words finished",
          reason: step,
        );
        expect(named.explanation, contains('agent-2'), reason: step);
        expect(named.explanation, contains('Check again'), reason: step);
      }
      expect(
        stopCopyOf('recovery', 'recovery', step: 'implement').explanation,
        contains('the worker'),
        reason: 'an item that names no agent still says who may be running',
      );
    });

    test(
      'the structured cause names the stale checkout and the unconfirmed step',
      () {
        final stale = stopCopyOf(
          'recovery',
          'review_checkout_changed',
          step: 'review',
          agent: 'agent-2',
        );
        expect(stale.title, 'The review was on an older checkout');
        expect(stale.explanation, contains('replacing it'));

        final unconfirmed = stopCopyOf(
          'recovery',
          'outcome_unconfirmed',
          step: 'review',
          agent: 'agent-2',
        );
        expect(
          unconfirmed.title,
          "The factory can't confirm whether the review finished",
        );
        expect(unconfirmed.explanation, contains('agent-2'));
        expect(unconfirmed.explanation, contains('Check again'));
        expect(unconfirmed.explanation, contains('has stopped'));

        for (final copy in [stale, unconfirmed]) {
          expect(
            (copy.title + copy.explanation).toLowerCase(),
            isNot(contains('lost track')),
          );
        }
      },
    );

    test('a recovery at a bridge step names the step, not the worker', () {
      for (final (step, words) in [
        ('restack', 'moving the work onto its new base'),
        ('publish', 'publishing the work'),
        ('push', 'pushing the work'),
        ('merge', 'merging the work'),
        ('update', 'bringing the work up to date with its target branch'),
      ]) {
        final copy = stopCopyOf(
          'recovery',
          'recovery',
          step: step,
          agent: 'agent-2',
        );
        expect(
          copy.title,
          "The factory can't tell whether $words finished",
          reason: step,
        );
        expect(
          copy.explanation.toLowerCase(),
          contains('no worker'),
          reason: step,
        );
        expect(copy.explanation.toLowerCase(), contains('retry'), reason: step);
        expect(copy.explanation, isNot(contains('agent-2')), reason: step);
      }
    });

    test('a recovery at an unknown step reads a step, never the worker', () {
      for (final step in ['', 'a_kind_from_a_newer_bridge']) {
        final copy = stopCopyOf(
          'recovery',
          'recovery',
          step: step,
          agent: 'agent-2',
        );
        expect(
          copy.title,
          "The factory can't tell whether a step finished",
          reason: step,
        );
        expect(copy.explanation.toLowerCase(), contains('no worker'));
        expect(copy.explanation, isNot(contains('lost track')));
        expect(copy.explanation, isNot(contains('still running')));
      }
    });

    test('an unknown kind falls back to the work stopped', () {
      final copy = stopCopyOf('a_kind_from_a_newer_bridge', '');
      expect(copy.title, failedAskTitle);
      expect(copy.explanation, isEmpty);
    });

    test('a stalled stop says nothing is moving the item', () {
      final copy = stopCopyOf('stalled', '');
      expect(copy.title, 'Nothing is moving this item');
      expect(
        copy.explanation,
        isEmpty,
        reason: 'the bridge reason says what the factory saw and for how long',
      );
    });

    test('a stalled item shows the bridge reason and offers check again', () {
      const reason =
          'Nothing is working on this item, and the factory found no next '
          'step for it. It has been like this for 30 minutes.';
      final item = factoryItem(
        state: 'needs_input',
        decision: FactoryDecision.fromJson({
          'id': 'decision-1',
          'kind': 'stalled',
          'question': '',
          'reason': reason,
          'effectId': '',
          'createdAt': '2026-11-17T09:40:00Z',
        }),
      );
      final ask = asksOf(
        'local',
        item,
        status: FactoryItemStatus(
          itemID: 'item-1',
          retryNeedsRounds: false,
          unpushed: 0,
          unpushedKnown: false,
          observedAt: '2026-11-17T09:45:00Z',
          waitingSince: '2026-11-17T09:45:00Z',
          actions: const ['retry', 'stop', 'reconcile'],
        ),
      ).single;
      expect(ask.title, 'Nothing is moving this item');
      expect(ask.body, contains('Nothing is working on this item'));
      expect(ask.body, contains('It has been like this for 30 minutes.'));
      expect(ask.actions.map((a) => a.label), contains(checkAgainLabel));
    });

    test('next step notes', () {
      expect(
        nextStepNote('publish', 0),
        'Pushes the kept work, then waits for checks',
      );
      expect(nextStepNote('implement', 3), 'Starts implementation round 3');
      expect(
        nextStepNote('implement', 0),
        'Starts another implementation round',
        reason: 'a bridge that names no round still says what happens',
      );
      expect(nextStepNote('', 0), isNull);
    });
  });

  test('a provider hold says which provider and when it resets', () {
    final item = factoryItem(state: 'queued');
    final hold = FactoryHold(
      reason: 'provider_limit',
      step: 'spawn',
      provider: 'ollama-cloud',
      until: '2026-12-13T14:00:00Z',
    );
    // The Studio's existing hold display: the words name the provider, and the
    // reset in the reader's own zone (subscription usage plan 4 decision 7).
    final words = heldWords(hold);
    expect(words, startsWith("Waiting for ollama-cloud's limit to reset at "));
    expect(endStateWord(item, held: true, hold: hold), words);
    expect(heldWords(hold), isNot(heldForUpdateWords));
  });

  test('a hold with no reset names the provider and no time', () {
    final hold = FactoryHold(
      reason: 'provider_limit',
      step: 'spawn',
      provider: 'ollama-cloud',
      until: '0001-01-01T00:00:00Z',
    );
    expect(heldWords(hold), "Waiting for ollama-cloud's limit to reset");
  });

  test('a share hold waits for tomorrow\'s share of the provider', () {
    final hold = FactoryHold(
      reason: 'provider_limit',
      step: 'spawn',
      provider: 'ollama-cloud',
      until: '2026-12-30T00:00:00Z',
      share: true,
    );
    expect(
      heldWords(hold),
      'Waiting for tomorrow\u2019s share of Ollama Cloud',
    );
  });

  test('a share hold names the role its waiting effect runs as', () {
    FactoryHold shareHold(String step) => FactoryHold(
      reason: 'provider_limit',
      step: step,
      provider: 'ollama-cloud',
      until: '2026-12-30T00:00:00Z',
      share: true,
    );
    FactoryEffect effect({
      String kind = 'spawn',
      String role = 'reviewer',
      String? resumeTo,
    }) => FactoryEffect.fromJson({
      ...FactoryEffect(
        id: 'e-1',
        kind: kind,
        status: 'prepared',
        workerRole: role,
        round: 1,
        approvalRevision: 1,
        expectedHead: '',
        expectedBase: '',
        createdAt: '2026-12-29T09:00:00Z',
      ).toJson(),
      'resumeTo': ?resumeTo,
    });
    FactoryItem itemWith(
      FactoryEffect? effect, {
      List<FactoryApproval> approvals = const [],
      List<FactoryRound> rounds = const [],
    }) {
      final base = factoryItem(state: 'queued');
      return FactoryItem.fromJson({
        ...base.toJson(),
        'approvals': [for (final a in approvals) a.toJson()],
        if (effect != null) 'effects': [effect.toJson()],
        if (rounds.isNotEmpty) 'rounds': [for (final r in rounds) r.toJson()],
      });
    }

    FactoryHold holdFor(String step, String provider) => FactoryHold(
      reason: 'provider_limit',
      step: step,
      provider: provider,
      until: '2026-12-30T00:00:00Z',
      share: true,
    );
    FactoryApproval approval({
      String implementer = 'ollama-cloud/qwen',
      String reviewer = 'anthropic/claude-x',
      String followUp = '',
      List<FactoryProviderPoolRoute>? implementerPool,
      List<FactoryProviderPoolRoute>? reviewerPool,
    }) => FactoryApproval.fromJson({
      ...factoryApproval().toJson(),
      'config': {
        ...factoryApproval().config.toJson(),
        'implementerRouting': {'model': implementer},
        'reviewerRouting': {'model': reviewer},
        'followUpReviewerRouting': followUp.isEmpty
            ? null
            : {'model': followUp},
      },
      if (implementerPool != null)
        'implementerPoolRoutes': [
          for (final route in implementerPool) route.toJson(),
        ],
      if (reviewerPool != null)
        'reviewerPoolRoutes': [
          for (final route in reviewerPool) route.toJson(),
        ],
    });
    final routed = itemWith(effect(), approvals: [approval()]);

    // The daemon holds a reviewer's spawn on the reviewer's route provider,
    // and an implementer's spawn on the implementer's.
    expect(
      shareHoldRole(routed, holdFor('spawn', 'anthropic')),
      RouteRole.reviewer,
    );
    expect(
      shareHoldRole(routed, holdFor('spawn', 'ollama-cloud')),
      RouteRole.implementer,
    );
    expect(
      shareHoldRole(routed, holdFor('resume', 'anthropic')),
      RouteRole.reviewer,
    );
    // A prepared park is read through the destination step's provider too: a
    // reviewer provider is the reviewer's turn, whatever the park's own role.
    expect(
      shareHoldRole(
        itemWith(
          effect(kind: 'park', role: 'implementer', resumeTo: 'spawn'),
          approvals: [approval()],
        ),
        holdFor('spawn', 'anthropic'),
      ),
      RouteRole.reviewer,
    );
    expect(
      shareHoldRole(
        itemWith(
          effect(kind: 'park', role: 'reviewer', resumeTo: 'implement'),
          approvals: [approval()],
        ),
        holdFor('implement', 'ollama-cloud'),
      ),
      RouteRole.implementer,
    );
    // Both routes on one subscription: the provider cannot separate the two
    // roles, so the prepared spawn's own workerRole decides.
    final sameProvider = approval(
      implementer: 'anthropic/claude-sonnet',
      reviewer: 'anthropic/claude-opus',
    );
    expect(
      shareHoldRole(
        itemWith(effect(role: 'reviewer'), approvals: [sameProvider]),
        holdFor('spawn', 'anthropic'),
      ),
      RouteRole.reviewer,
    );
    expect(
      shareHoldRole(
        itemWith(effect(role: 'implementer'), approvals: [sameProvider]),
        holdFor('spawn', 'anthropic'),
      ),
      RouteRole.implementer,
    );
    // A same-provider prepared park hands the item to the other worker's step.
    expect(
      shareHoldRole(
        itemWith(
          effect(kind: 'park', role: 'implementer', resumeTo: 'spawn'),
          approvals: [sameProvider],
        ),
        holdFor('spawn', 'anthropic'),
      ),
      RouteRole.reviewer,
    );
    // A pooled role holds on a provider of its frozen pool routes, not only
    // its pinned route.
    final pooled = approval(
      implementerPool: const [
        FactoryProviderPoolRoute(model: 'ollama-cloud/qwen'),
      ],
      reviewerPool: const [
        FactoryProviderPoolRoute(model: 'anthropic/claude-x'),
        FactoryProviderPoolRoute(model: 'ollama-cloud/kimi-k3'),
      ],
    );
    expect(
      shareHoldRole(
        itemWith(effect(role: 'reviewer'), approvals: [pooled]),
        holdFor('spawn', 'ollama-cloud'),
      ),
      RouteRole.reviewer,
    );
    expect(
      shareHoldRole(
        itemWith(effect(role: 'implementer'), approvals: [pooled]),
        holdFor('spawn', 'ollama-cloud'),
      ),
      RouteRole.implementer,
    );
    // A review step with no effect of its own still reads as the reviewer's.
    expect(
      shareHoldRole(itemWith(null), shareHold('review')),
      RouteRole.reviewer,
    );
    // No approval to match against leaves the step's own worker: implementer.
    expect(
      shareHoldRole(itemWith(effect()), holdFor('spawn', 'anthropic')),
      RouteRole.implementer,
    );
    // The hold is on the reviewer's route even after a completed review with a
    // follow-up route configured: the daemon only reads the follow-up route
    // when it dispatches a review, never when it computes the hold.
    final reviewed = FactoryRound.fromJson({
      ...factoryRound().toJson(),
      'number': 1,
      'approvalRevision': 1,
      'review': {
        'operationId': 'op-1',
        'outcome': 'complete',
        'summary': 'Reviewed.',
        'question': '',
        'reason': '',
        'baseSha': 'base-1',
        'headSha': 'head-1',
        'inputsAccessible': true,
        'findings': [],
      },
    });
    expect(
      shareHoldRole(
        itemWith(
          null,
          approvals: [approval(followUp: 'ollama-cloud/kimi-k3')],
          rounds: [reviewed],
        ),
        shareHold('review'),
      ),
      RouteRole.reviewer,
    );
  });

  test('a daemon update keeps its own words, and no hold says nothing', () {
    final item = factoryItem(state: 'queued');
    final update = FactoryHold(
      reason: 'daemon_update',
      step: 'publish',
      until: '0001-01-01T00:00:00Z',
    );
    expect(heldWords(update), heldForUpdateWords);
    expect(endStateWord(item, held: true, hold: update), heldForUpdateWords);
    // A reason this build does not know still reads as a hold, never as
    // nothing: the item is waiting either way.
    final unknown = FactoryHold(
      reason: 'a_kind_from_a_newer_bridge',
      step: 'publish',
      until: '0001-01-01T00:00:00Z',
    );
    expect(heldWords(unknown), heldForUpdateWords);
    expect(endStateWord(item, held: false), isNull);
  });

  // A worker parked on a request for the person (factory reliability finding
  // 7): the work item model carries it, and the needs-you filter agrees with
  // the status about it rather than calling the item merely running.
  group('a worker parked on a request', () {
    FactoryWorkerAsk parked({
      String requestID = 'tc-9',
      String agentID = 'ag-rev',
      String? role = 'reviewer',
      String? sessionID = 'sess-rev',
      PendingKind kind = PendingKind.pendingApproval,
      String? text = 'Subagent will use glm-5.3-flash. Approve?',
      List<FactoryWorkerAskQuestion>? questions,
    }) => FactoryWorkerAsk(
      agentID: agentID,
      role: role,
      kind: kind,
      sessionID: sessionID,
      requestID: requestID,
      text: text,
      questions: questions,
      since: '2026-11-17T08:00:00Z',
    );

    FactoryItemStatus statusWith(List<FactoryWorkerAsk?> asks) =>
        FactoryItemStatus(
          itemID: 'item-1',
          retryNeedsRounds: false,
          unpushed: 0,
          unpushedKnown: false,
          observedAt: '2026-11-17T09:00:00Z',
          waitingOn: 'person',
          waitingSince: '2026-11-17T08:00:00Z',
          asks: asks,
        );

    test('is on the work item model with its role, kind, words, session and '
        'id', () {
      final item = factoryItem(
        id: 'item-1',
        state: 'reviewing',
        workers: [
          factoryWorker(
            agentId: 'ag-rev',
            sessionId: 'sess-record',
            role: 'reviewer',
          ),
        ],
      );
      final view = WorkItemView.of(
        'local',
        item,
        status: statusWith([parked(sessionID: 'sess-reported')]),
      );

      final workerAsk = view.workerAsks.single;
      expect(workerAsk.id, 'tc-9');
      expect(workerAsk.agentID, 'ag-rev');
      expect(workerAsk.role, 'reviewer');
      expect(workerAsk.isQuestion, isFalse);
      expect(workerAsk.text, 'Subagent will use glm-5.3-flash. Approve?');
      expect(
        workerAsk.sessionID,
        'sess-reported',
        reason: "the bridge's own session wins over the worker record",
      );
      expect(workerAsk.parkedSince, DateTime.utc(2026, 11, 17, 8));
      // It is drawn where the item is shown, not as a row of the item's own
      // asks, so answering it is not offered twice.
      expect(view.asks, isEmpty);
    });

    test("falls back to the worker record's session when the request names "
        'none', () {
      final item = factoryItem(
        workers: [factoryWorker(agentId: 'ag-rev', sessionId: 'sess-record')],
      );
      final view = WorkItemView.of(
        'local',
        item,
        status: statusWith([parked(sessionID: null)]),
      );

      expect(view.workerAsks.single.sessionID, 'sess-record');
    });

    test("two workers parked are two asks, in the bridge's order", () {
      final item = factoryItem(
        workers: [
          factoryWorker(
            agentId: 'ag-impl',
            sessionId: 'sess-impl',
            role: 'implementer',
          ),
          factoryWorker(
            agentId: 'ag-rev',
            sessionId: 'sess-rev',
            role: 'reviewer',
          ),
        ],
      );
      final view = WorkItemView.of(
        'local',
        item,
        status: statusWith([
          parked(agentID: 'ag-rev', sessionID: 'sess-rev'),
          parked(
            agentID: 'ag-impl',
            role: 'implementer',
            sessionID: 'sess-impl',
            kind: PendingKind.pendingQuestion,
            text: 'Which branch?',
          ),
        ]),
      );

      expect(
        [for (final ask in view.workerAsks) (ask.agentID, ask.isQuestion)],
        [('ag-rev', false), ('ag-impl', true)],
      );
    });

    test('is what needs the person, on the status and the filter alike', () {
      final item = factoryItem(id: 'a', state: 'reviewing');
      final other = factoryItem(id: 'b', state: 'implementing');
      final status = statusWith([parked()]);

      expect(statusOfItem(item, waiting: 'person'), ThreadStatus.needsYou);
      expect(matches(item, ItemFilter.needsYou, status: status), isTrue);
      expect(
        matches(item, ItemFilter.needsYou),
        isFalse,
        reason: 'without a status the worker ask is not visible to the filter',
      );
      expect(
        [
          for (final kept in filterItems(
            [other, item],
            ItemFilter.current,
            statusOf: (each) => each.id == 'a' ? status : null,
          ))
            kept.id,
        ],
        ['a', 'b'],
        reason: 'an item whose worker waits comes before one still running',
      );
      expect(
        [
          for (final kept in filterItems(
            [item, other],
            ItemFilter.needsYou,
            statusOf: (each) => each.id == 'a' ? status : null,
          ))
            kept.id,
        ],
        ['a'],
      );
    });
  });

  test('each reason has its sentence', () {
    WorkItemOcr runOf(
      String reason, {
      int eligible = 0,
      int reviewed = 0,
      int reused = 0,
      bool budgetExceeded = false,
    }) => WorkItemOcr(
      state: OcrRunState.partial,
      reason: reason,
      eligible: eligible,
      reviewed: reviewed,
      reused: reused,
      budgetExceeded: budgetExceeded,
    );

    // A budget stop is named by its counts; incomplete_coverage only says so
    // when the run itself exceeded its budget (waived files and other failures
    // get a neutral sentence).
    expect(
      runOf('budget', eligible: 14, reviewed: 4, reused: 1).reasonWords,
      'Read 5 of 14 files before its token budget ran out',
    );
    expect(
      runOf('budget', eligible: 1, reviewed: 1).reasonWords,
      'Read 1 of 1 file before its token budget ran out',
    );
    expect(
      runOf(
        'incomplete_coverage',
        eligible: 14,
        reviewed: 5,
        budgetExceeded: true,
      ).reasonWords,
      'Read 5 of 14 files before its token budget ran out',
    );
    expect(
      runOf('incomplete_coverage', eligible: 14, reviewed: 5).reasonWords,
      'not every eligible file was reviewed',
    );
    expect(
      runOf('waiting').reasonWords,
      'Waiting for another automated review',
    );
    expect(runOf('deadline').reasonWords, 'Took longer than its time limit');
    expect(runOf('not_ancestor').reasonWords, "The branch's history changed");
    expect(
      runOf('base_unavailable').reasonWords,
      'Its starting point could not be read',
    );
    expect(runOf('unavailable').reasonWords, 'the host could not run it');
    expect(runOf('exit_failure').reasonWords, 'The review tool failed');
    expect(runOf('invalid_result').reasonWords, 'The review tool failed');
    expect(runOf('payload_too_large').reasonWords, 'The review tool failed');
    expect(runOf('cancelled').reasonWords, 'the work was cancelled');
    // A code this build does not know keeps today's words.
    expect(runOf('some_future_code').reasonWords, 'some_future_code');
    expect(
      const WorkItemOcr(
        state: OcrRunState.running,
        reason: 'waiting',
      ).summaryWords,
      'Waiting for another automated review.',
    );
  });

  test('an implementer on an agent is named by it', () {
    final raw = factoryItem().toJson();
    final config = (raw['draft'] as Map)['config'] as Map;
    config['implementerRouting'] = {
      'agent': 'claude',
      'options': {'model': 'haiku', 'effort': 'low'},
    };
    final item = FactoryItem.fromJson(raw);
    expect(
      workerModelOf('implementer', item.draft.config, null),
      'claude (haiku, low)',
    );

    // A model route is named by its model, as it always was.
    config['implementerRouting'] = {'model': 'local/qwen3'};
    final modelItem = FactoryItem.fromJson(raw);
    expect(
      workerModelOf('implementer', modelItem.draft.config, null),
      'local/qwen3',
    );
  });

  test('a reviewer on an agent is named by it', () {
    final raw = factoryItem().toJson();
    final config = (raw['draft'] as Map)['config'] as Map;
    config['reviewerRouting'] = {
      'agent': 'claude',
      'options': {'model': 'opus'},
    };
    final item = FactoryItem.fromJson(raw);
    expect(workerModelOf('reviewer', item.draft.config, null), 'claude (opus)');

    // A model route is named by its model, as it always was.
    config['reviewerRouting'] = {'model': 'local/qwen3'};
    final modelItem = FactoryItem.fromJson(raw);
    expect(
      workerModelOf('reviewer', modelItem.draft.config, null),
      'local/qwen3',
    );
  });

  test('each review names the agent it ran on', () {
    final raw = factoryItem().toJson();
    final config = (raw['draft'] as Map)['config'] as Map;
    config['reviewerRouting'] = {'model': 'local/qwen3'};
    raw['workers'] = [
      {
        'agentId': 'r-1',
        'sessionId': 's-1',
        'role': 'reviewer',
        'spawnEffectId': 'e-1',
        'parked': true,
        'approvalRevision': 1,
        'agent': 'claude (opus)',
      },
      {
        'agentId': 'r-2',
        'sessionId': 's-2',
        'role': 'reviewer',
        'spawnEffectId': 'e-2',
        'parked': true,
        'approvalRevision': 1,
      },
    ];
    final item = FactoryItem.fromJson(raw);
    final view = WorkItemView.of('host', item);
    expect(
      [for (final worker in view.workers) worker.model],
      ['claude (opus)', 'local/qwen3'],
    );
  });

  test('who builds and who reviews, each with its provider and reason', () {
    final item = factoryItem(
      effects: [
        factoryEffect(
          'implement',
          poolModel: 'openscale.so/deepseek-v4.1-flash',
          poolReason: 'normal priority',
        ),
      ],
    );
    final turns = workItemTurnsOf(item, item.draft.config);
    expect(turns.first.label, 'Building');
    expect(
      turns.first.value,
      'DeepSeek V4.1 Flash on Openscale, default effort',
    );
    expect(turns.first.follows, isTrue);
    expect(turns.first.reason, 'Project default. Normal priority');
  });

  test('an item with a chosen model does not follow', () {
    final raw = factoryItem().toJson();
    final config = (raw['draft'] as Map)['config'] as Map;
    // The wire omits `false` (omitempty), so the chosen route is named by its
    // model alone and the missing flag must not read as following.
    config.remove('implementerFollows');
    config['implementerRouting'] = {
      'model': 'openscale.so/deepseek-v4.1-flash',
      'thinking': 'low',
    };
    final item = FactoryItem.fromJson(raw);
    final turns = workItemTurnsOf(item, item.draft.config);
    expect(turns.single.role, RouteRole.implementer);
    expect(turns.single.follows, isFalse);
    expect(turns.single.value, 'DeepSeek V4.1 Flash on Openscale, low effort');
    expect(turns.single.provider, 'Openscale');
    expect(
      turns.single.reason,
      'Chosen for this item. A new default does not change it.',
    );
  });

  test('an item with a chosen pool does not follow', () {
    final raw = factoryItem().toJson();
    final config = (raw['draft'] as Map)['config'] as Map;
    // The wire omits `false` (omitempty): a chosen pool writes no flag.
    config.remove('implementerFollows');
    config['implementerPool'] = 'builds';
    config['implementerRouting'] = null;
    final item = FactoryItem.fromJson(raw);
    final turns = workItemTurnsOf(item, item.draft.config);
    expect(turns.single.follows, isFalse);
    expect(
      turns.single.reason,
      'Chosen for this item. A new default does not change it.',
    );
  });

  test('a chosen model wins over an earlier turn on a pool', () {
    final raw = factoryItem().toJson();
    final config = (raw['draft'] as Map)['config'] as Map;
    config['implementerRouting'] = {
      'model': 'opencode-go/deepseek-v4.1-flash',
      'thinking': 'low',
    };
    final approval = factoryApproval(revision: 2).toJson();
    (approval['config'] as Map).addAll(config);
    raw['approvals'] = [approval];
    final effect = factoryEffect(
      'implement',
      poolModel: 'openscale.so/deepseek-v4.1-flash',
      poolReason: 'normal priority',
    ).toJson();
    effect['approvalRevision'] = 1;
    raw['effects'] = [effect];
    final item = FactoryItem.fromJson(raw);
    final turns = workItemTurnsOf(item, item.approvals.last.config);
    expect(
      turns.single.value,
      'DeepSeek V4.1 Flash on Opencode Go, low effort',
    );
    expect(turns.single.follows, isFalse);
    expect(
      turns.single.reason,
      'Chosen for this item. A new default does not change it.',
    );
  });

  test('a pool route a turn started on is kept after a later approval', () {
    final raw = factoryItem().toJson();
    final config = (raw['draft'] as Map)['config'] as Map;
    config['implementerFollows'] = true;
    config['implementerPool'] = 'builds';
    final approval = factoryApproval(revision: 2).toJson();
    (approval['config'] as Map).addAll(config);
    approval['implementerPoolRoutes'] = [
      {'model': 'ollama-cloud/deepseek-v4.1-flash'},
    ];
    raw['approvals'] = [approval];
    final effect = factoryEffect(
      'implement',
      poolModel: 'openscale.so/deepseek-v4.1-flash',
      poolReason: 'normal priority',
    ).toJson();
    effect['approvalRevision'] = 1;
    raw['effects'] = [effect];
    final item = FactoryItem.fromJson(raw);
    final turns = workItemTurnsOf(item, item.approvals.last.config);
    expect(turns.single.follows, isTrue);
    expect(turns.single.provider, 'Openscale');
    expect(turns.single.reason, 'Project default. Normal priority');
  });
}

/// The completion a merged work item reaches: the merge batch the bridge
/// completes once every reviewed pull request confirmed
/// (`factoryCompleteBatch`, web/bridge/factory_completion_batch.go).
FactoryCompletion mergedCompletion({
  String status = 'open',
  int number = 617,
}) => FactoryCompletion.fromJson({
  'status': status,
  'batch': {
    'id': 'batch-item-1-req-1',
    'requestId': 'req-1',
    'state': 'complete',
    'completeAfter': status == 'complete',
    'steps': [
      {
        'repoId': 'repo-1',
        'number': number,
        'nodeId': 'node-$number',
        'headSha': 'head-$number',
        'baseRef': 'main',
        'strategy': 'squash',
        'state': 'confirmed',
        'result': 'merged',
      },
    ],
  },
});

/// The round an item has once a worker ran: the evidence that says the item
/// is past planning however its recorded step reads.
FactoryRound closedRound() => factoryRound();

/// A status whose worker is parked on a request for the person, with no
/// decision on the item itself: the renderer asked the filter about a closed
/// item holding one.
FactoryItemStatus statusWithAsks() => const FactoryItemStatus(
  itemID: 'closed',
  retryNeedsRounds: false,
  unpushed: 0,
  unpushedKnown: false,
  observedAt: '2026-11-17T09:00:00Z',
  waitingOn: 'person',
  waitingSince: '2026-11-17T08:00:00Z',
  asks: [
    FactoryWorkerAsk(
      agentID: 'ag-rev',
      role: 'reviewer',
      kind: PendingKind.pendingApproval,
      sessionID: 'sess-rev',
      requestID: 'req-1',
      text: 'Subagent will use glm-5.3-flash. Approve?',
      since: '2026-11-17T08:00:00Z',
    ),
  ],
);
