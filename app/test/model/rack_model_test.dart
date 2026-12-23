import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/plan_progress.dart';
import 'package:marshal_app/src/model/rack_model.dart';
import 'package:marshal_app/src/model/thread_ref.dart';

import 'support.dart';
import '../support/screens.dart' show resumedWorkerItem;

ThreadRef _agentThread({
  required String id,
  String host = 'local',
  String project = '/home/u/alpha',
  String title = 'Agent',
  String headline = '',
  String? activity,
  ThreadStatus status = ThreadStatus.running,
  bool planning = false,
  int? todosDone,
  int? todosTotal,
  String? todoCurrent,
  String? model,
  String? provider,
  String? preset,
  String? agent,
  String? effort,
  DateTime? lastActive,
  List<WorkerSubagent>? subagents,
}) => ThreadRef(
  host: host,
  id: id,
  project: project,
  title: title,
  kind: ThreadKind.agent,
  status: status,
  headline: headline,
  activity: activity,
  lastActive: lastActive ?? DateTime.utc(2026, 11, 17, 10),
  planning: planning,
  todosDone: todosDone,
  todosTotal: todosTotal,
  todoCurrent: todoCurrent,
  model: model,
  provider: provider,
  preset: preset,
  agent: agent,
  effort: effort,
  subagents: subagents,
);

void main() {
  test(
    'lists parked workers after the live ones, and skips historical items',
    () {
      final activeItem = factoryItem(
        id: 'item-active',
        state: 'implementing',
        workers: [
          factoryWorker(agentId: 'a-parked', role: 'reviewer', parked: true),
          factoryWorker(agentId: 'a-live', role: 'implementer', parked: false),
        ],
      );
      final closedItem = factoryItem(
        id: 'item-closed',
        state: 'closed',
        workers: [
          factoryWorker(agentId: 'a-closed', role: 'reviewer', parked: false),
          factoryWorker(
            agentId: 'a-closed-parked',
            role: 'planner',
            parked: true,
          ),
        ],
      );

      final rack = buildWorkerRack(
        items: [
          (host: 'local', item: activeItem),
          (host: 'local', item: closedItem),
        ],
        independentAgents: const [],
      );

      // The live worker leads; the parked reviewer follows it, so the rack
      // keeps what is running first. Nothing of a closed item is listed.
      expect(rack.map((s) => s.agentId), ['a-live', 'a-parked']);
      expect(rack.map((s) => s.slotCode), ['S01', 'S02']);
      expect(rack.first.parked, isFalse);
      expect(rack.first.role, 'Implementer');
      final parked = rack.last;
      expect(parked.parked, isTrue);
      expect(parked.role, 'Reviewer');
      expect(parked.itemId, 'item-active');
      expect(parked.status, ThreadStatus.idle);
    },
  );

  test('a parked worker sorts after live ones of every status and host', () {
    final a = factoryItem(
      id: 'item-a',
      state: 'reviewing',
      workers: [
        factoryWorker(agentId: 'a-rev', role: 'reviewer', parked: true),
      ],
    );
    final b = factoryItem(
      id: 'item-b',
      state: 'implementing',
      workers: [
        factoryWorker(agentId: 'z-impl', role: 'implementer', parked: false),
      ],
    );

    final rack = buildWorkerRack(
      items: [(host: 'a-host', item: a), (host: 'z-host', item: b)],
      independentAgents: const [],
    );

    // The parked worker is on the earlier host, but a resting worker never
    // takes a slot ahead of a working one.
    expect(rack.map((s) => s.agentId), ['z-impl', 'a-rev']);
  });

  test('a resumed worker is running, not finished from its old spawn', () {
    final rack = buildWorkerRack(
      items: [(host: 'local', item: resumedWorkerItem())],
      independentAgents: const [],
    );

    // The worker's spawn completed before it was parked and resumed; its
    // newest step is dispatched, so the rack draws it running
    // (resumed-worker-transcript).
    expect(rack.single.status, ThreadStatus.running);
    expect(rack.single.parked, isFalse);
  });

  test(
    'a worker that is parked on an item and live elsewhere is listed once',
    () {
      final first = factoryItem(
        id: 'item-1',
        workers: [
          factoryWorker(agentId: 'a-1', role: 'implementer', parked: true),
        ],
      );
      final second = factoryItem(
        id: 'item-2',
        workers: [factoryWorker(agentId: 'a-1', role: 'implementer')],
      );

      final rack = buildWorkerRack(
        items: [(host: 'local', item: first), (host: 'local', item: second)],
        independentAgents: const [],
      );

      expect(rack, hasLength(1));
      expect(rack.single.parked, isFalse);
    },
  );

  test('does not duplicate factory workers present in independentAgents', () {
    final item = factoryItem(
      id: 'item-1',
      workers: [
        factoryWorker(agentId: 'a-shared', role: 'implementer', parked: false),
      ],
    );

    final rack = buildWorkerRack(
      items: [(host: 'local', item: item)],
      independentAgents: [
        _agentThread(
          id: 'a-shared',
          title: 'Duplicate agent',
          status: ThreadStatus.running,
        ),
        _agentThread(
          id: 'a-solo-run',
          title: 'Solo runner',
          headline: 'Checking logs',
          status: ThreadStatus.running,
        ),
        _agentThread(
          id: 'a-solo-idle',
          title: 'Idle agent',
          status: ThreadStatus.idle,
        ),
      ],
    );

    expect(rack.map((s) => s.agentId), ['a-shared', 'a-solo-run']);
    expect(rack[0].itemId, 'item-1');
    expect(rack[1].itemId, isNull);
    expect(rack[1].detail, 'Checking logs');
  });

  test('orders needsYou and failed before running, then host and agentId, with S01.. codes', () {
    const failedEffect = FactoryEffect(
      id: 'eff-fail',
      kind: 'implement',
      status: 'completed',
      workerRole: 'implementer',
      round: 1,
      approvalRevision: 1,
      expectedHead: 'head-1',
      expectedBase: 'base-1',
      createdAt: '2026-11-17T09:00:00Z',
      outcome: FactoryOutcome(
        effectID: 'eff-fail',
        stopReason: 'failed',
        error: 'boom',
        headSHA: 'head-1',
        treeSHA: 'tree-1',
        baseSHA: 'base-1',
        confirmed: true,
      ),
    );
    final failedItem = factoryItem(
      id: 'item-fail',
      state: 'implementing',
      effects: [failedEffect],
      workers: [
        factoryWorker(
          agentId: 'agent-fail',
          role: 'implementer',
          spawnEffectId: 'eff-fail',
        ),
      ],
    );
    final runningItem = factoryItem(
      id: 'item-run',
      state: 'implementing',
      workers: [factoryWorker(agentId: 'agent-run', role: 'implementer')],
    );

    final rack = buildWorkerRack(
      items: [
        (host: 'studio-box', item: runningItem),
        (host: 'local', item: failedItem),
      ],
      independentAgents: [
        _agentThread(
          id: 'agent-ask',
          host: 'remote-a',
          status: ThreadStatus.needsYou,
          headline: 'Approve deploy',
          planning: true,
        ),
      ],
    );

    expect(rack.map((s) => s.slotCode), ['S01', 'S02', 'S03']);
    expect(rack.map((s) => s.status), [
      ThreadStatus.needsYou,
      ThreadStatus.failed,
      ThreadStatus.running,
    ]);
    expect(rack.map((s) => s.agentId), [
      'agent-ask',
      'agent-fail',
      'agent-run',
    ]);
    expect(rack[0].role, 'Planner');
  });

  group('what a worker is doing and how far along it is', () {
    final item = factoryItem(
      id: 'item-1',
      state: 'implementing',
      workers: [
        factoryWorker(agentId: 'a-impl', role: 'implementer'),
        factoryWorker(agentId: 'a-rev', role: 'reviewer', parked: true),
      ],
    );
    final items = [(host: 'local', item: item)];

    test('a live worker shows its activity, its age and its todos', () {
      final rack = buildWorkerRack(
        items: items,
        independentAgents: const [],
        workerAgents: [
          _agentThread(
            id: 'a-impl',
            headline: 'file.edit',
            todosDone: 3,
            todosTotal: 7,
            todoCurrent: 'Write the failing test',
            lastActive: DateTime.utc(2026, 11, 17, 11, 58),
          ),
        ],
        planProgress: {
          ('local', 'item-1'): const PlanTaskProgress(total: 5, done: 2),
        },
      );

      final impl = rack.firstWhere((s) => s.agentId == 'a-impl');
      expect(impl.summary, 'file.edit');
      expect(impl.activityAt, DateTime.utc(2026, 11, 17, 11, 58));
      expect(impl.todoCurrent, 'Write the failing test');
      expect(impl.progress, const [
        RackProgress(label: 'Todos', total: 7, done: 3),
        RackProgress(label: 'Plan tasks', total: 5, done: 2),
      ]);
    });

    test('plan tasks are for the implementer alone', () {
      final reviewing = factoryItem(
        id: 'item-2',
        workers: [factoryWorker(agentId: 'a-live-rev', role: 'reviewer')],
      );

      final rack = buildWorkerRack(
        items: [(host: 'local', item: reviewing)],
        independentAgents: const [],
        planProgress: {
          ('local', 'item-2'): const PlanTaskProgress(total: 5, done: 2),
        },
      );

      expect(rack.single.progress, isEmpty);
    });

    test('plan tasks the bridge could not read say unknown, not zero', () {
      final rack = buildWorkerRack(
        items: items,
        independentAgents: const [],
        planProgress: {('local', 'item-1'): const PlanTaskProgress(total: 5)},
      );

      final impl = rack.firstWhere((s) => s.agentId == 'a-impl');
      expect(impl.progress.single.label, 'Plan tasks');
      expect(impl.progress.single.total, 5);
      expect(impl.progress.single.done, isNull);
    });

    test('a total of zero is no progress row', () {
      final rack = buildWorkerRack(
        items: items,
        independentAgents: const [],
        workerAgents: [_agentThread(id: 'a-impl', todosDone: 0, todosTotal: 0)],
      );

      expect(rack.firstWhere((s) => s.agentId == 'a-impl').progress, isEmpty);
    });

    test(
      'an agent with nothing to say is idle in a word, and unheard is blank',
      () {
        final heard = buildWorkerRack(
          items: items,
          independentAgents: const [],
          workerAgents: [_agentThread(id: 'a-impl')],
        );
        expect(
          heard.firstWhere((s) => s.agentId == 'a-impl').summary,
          'Working',
        );

        final unheard = buildWorkerRack(
          items: items,
          independentAgents: const [],
        );
        final impl = unheard.firstWhere((s) => s.agentId == 'a-impl');
        expect(impl.summary, isEmpty);
        expect(impl.activityAt, isNull);
      },
    );

    // The strix incident of 13 December: a reviewer that had reported and gone
    // idle on an item still reading reviewing was drawn running, its last tool
    // shown as what it was doing.
    test('an idle reviewer on a reviewing item is not running', () {
      final reviewing = factoryItem(
        id: 'item-3',
        state: 'reviewing',
        workers: [factoryWorker(agentId: 'a-idle-rev', role: 'reviewer')],
      );
      final at = DateTime.utc(2026, 12, 13, 6, 40);
      final rack = buildWorkerRack(
        items: [(host: 'local', item: reviewing)],
        independentAgents: const [],
        workerAgents: [
          _agentThread(
            id: 'a-idle-rev',
            status: ThreadStatus.idle,
            headline: 'file.read go.mod',
            activity: 'file.read go.mod',
            lastActive: at,
          ),
        ],
      );

      final reviewer = rack.single;
      expect(reviewer.status, ThreadStatus.idle);
      expect(reviewer.summary, 'Last: file.read go.mod');
      expect(reviewer.activityAt, at, reason: 'the last activity has its time');

      // The same reviewer while the fleet reports it running is running, and
      // its activity is what it is doing.
      final live = buildWorkerRack(
        items: [(host: 'local', item: reviewing)],
        independentAgents: const [],
        workerAgents: [
          _agentThread(
            id: 'a-idle-rev',
            headline: 'file.read go.mod',
            activity: 'file.read go.mod',
          ),
        ],
      );
      expect(live.single.status, ThreadStatus.running);
      expect(live.single.summary, 'file.read go.mod');
    });

    test('a parked worker says it is parked, whatever its agent last did', () {
      final rack = buildWorkerRack(
        items: items,
        independentAgents: const [],
        workerAgents: [_agentThread(id: 'a-rev', headline: 'file.read')],
      );

      final reviewer = rack.firstWhere((s) => s.agentId == 'a-rev');
      expect(reviewer.parked, isTrue);
      expect(reviewer.summary, 'Parked · transcript saved');
      expect(reviewer.activityAt, isNull);
    });

    test('an agent that never reported an update time has no age', () {
      final rack = buildWorkerRack(
        items: items,
        independentAgents: const [],
        workerAgents: [_agentThread(id: 'a-impl', lastActive: DateTime.utc(1))],
      );

      expect(rack.firstWhere((s) => s.agentId == 'a-impl').activityAt, isNull);
    });

    test('the route line prefers the preset id, else model and provider', () {
      String routeOf(ThreadRef agent) => buildWorkerRack(
        items: items,
        independentAgents: const [],
        workerAgents: [agent],
      ).firstWhere((s) => s.agentId == 'a-impl').route;

      expect(
        routeOf(
          _agentThread(
            id: 'a-impl',
            model: 'deepseek-v4.1-flash:1017',
            provider: 'ollama-cloud',
            preset: 'ollama-cloud/deepseek-v4.1-flash:1017',
          ),
        ),
        'ollama-cloud/deepseek-v4.1-flash:1017',
      );
      expect(
        routeOf(_agentThread(id: 'a-impl', model: 'gpt-x', provider: 'openai')),
        'gpt-x · openai',
      );
      expect(routeOf(_agentThread(id: 'a-impl', model: 'gpt-x')), 'gpt-x');
    });

    test('an agent that reported no model has no route line', () {
      final rack = buildWorkerRack(
        items: items,
        independentAgents: const [],
        // A provider and a preset without a model are not a route to name.
        workerAgents: [
          _agentThread(id: 'a-impl', provider: 'openai', preset: 'p'),
        ],
      );
      expect(rack.firstWhere((s) => s.agentId == 'a-impl').route, isEmpty);
      final unheard = buildWorkerRack(
        items: items,
        independentAgents: const [],
      );
      expect(unheard.firstWhere((s) => s.agentId == 'a-impl').route, isEmpty);
    });

    test('a parked worker keeps the route its agent last reported', () {
      final rack = buildWorkerRack(
        items: items,
        independentAgents: const [],
        workerAgents: [_agentThread(id: 'a-rev', model: 'm', provider: 'p')],
      );
      expect(rack.firstWhere((s) => s.agentId == 'a-rev').route, 'm · p');
    });
  });

  group('the children a worker reported', () {
    final items = [
      (
        host: 'local',
        item: factoryItem(
          id: 'item-1',
          state: 'implementing',
          workers: [factoryWorker(agentId: 'a-impl', role: 'implementer')],
        ),
      ),
    ];

    RackSlot slotFor(ThreadRef agent) => buildWorkerRack(
      items: items,
      independentAgents: const [],
      workerAgents: [agent],
    ).firstWhere((s) => s.agentId == 'a-impl');

    test('one row a child, in id order, whichever order they were sent in', () {
      final slot = slotFor(
        _agentThread(
          id: 'a-impl',
          subagents: [
            child(id: 7, label: 'scout', status: 'running', headline: 'Read.'),
            child(id: 3, label: 'tests', status: 'done'),
          ],
        ),
      );

      expect(slot.children.map((c) => c.id), [3, 7]);
      expect(slot.children.first.label, 'tests');
      // A running child carries its headline; a finished one says nothing it is
      // not doing any more.
      expect(slot.children.last.headline, 'Read.');
      expect(slot.children.first.headline, isEmpty);
    });

    test('a child with no label is named by its id, never left blank', () {
      final slot = slotFor(
        _agentThread(
          id: 'a-impl',
          subagents: [child(id: 12, status: 'running')],
        ),
      );
      expect(slot.children.single.label, 'Subagent 12');
    });

    test(
      'a child carries its model and provider, and nothing when unknown',
      () {
        final slot = slotFor(
          _agentThread(
            id: 'a-impl',
            subagents: [
              child(
                id: 1,
                status: 'running',
                model: 'deepseek-v4.1-flash:1017',
                provider: 'ollama-cloud',
              ),
              child(id: 2, status: 'running'),
            ],
          ),
        );
        expect(
          slot.children.first.route,
          'deepseek-v4.1-flash:1017 · ollama-cloud',
        );
        expect(slot.children.last.route, isEmpty);
      },
    );

    test('a child is drillable only when the agent keeps its state', () {
      final slot = slotFor(
        _agentThread(
          id: 'a-impl',
          subagents: [
            child(id: 1, status: 'running', drillable: true),
            child(id: 2, status: 'running'),
          ],
        ),
      );
      expect(slot.children.first.drillable, isTrue);
      expect(slot.children.last.drillable, isFalse);
    });

    test('the summary line counts them, leaving out zero counts', () {
      expect(
        slotFor(
          _agentThread(
            id: 'a-impl',
            subagents: [
              child(id: 1, status: 'running'),
              child(id: 2, status: 'running'),
              child(id: 3, status: 'done'),
            ],
          ),
        ).childrenLine,
        '3 subagents: 2 running · 1 done',
      );
    });

    test('one child is a subagent, not "1 subagents"', () {
      expect(
        slotFor(
          _agentThread(
            id: 'a-impl',
            subagents: [child(id: 1, status: 'done')],
          ),
        ).childrenLine,
        '1 subagent: 1 done',
      );
    });

    test('a failed child is named first', () {
      expect(
        slotFor(
          _agentThread(
            id: 'a-impl',
            subagents: [
              child(id: 1, status: 'running'),
              child(id: 2, status: 'running'),
              child(id: 3, status: 'failed'),
            ],
          ),
        ).childrenLine,
        '3 subagents: 1 failed · 2 running',
      );
    });

    test('a status this build does not know is never counted as done', () {
      final slot = slotFor(
        _agentThread(
          id: 'a-impl',
          subagents: [
            child(id: 1, status: 'done'),
            child(id: 2, status: 'quiesced'),
          ],
        ),
      );

      expect(slot.childrenLine, '2 subagents: 1 done · 1 quiesced');
      // The word is the agent's, and the tint claims neither success nor
      // failure.
      expect(slot.children.last.statusWord, 'quiesced');
      expect(slot.children.last.tint, RackChildTint.muted);
    });

    test('a failed child is the error tint and a done one the done tint', () {
      final slot = slotFor(
        _agentThread(
          id: 'a-impl',
          subagents: [
            child(id: 1, status: 'failed'),
            child(id: 2, status: 'done'),
            child(id: 3, status: 'cancelled'),
          ],
        ),
      );
      expect(slot.children.map((c) => c.tint), [
        RackChildTint.error,
        RackChildTint.done,
        RackChildTint.muted,
      ]);
      // Cancelled is a word of its own, counted in the line.
      expect(slot.childrenLine, contains('1 cancelled'));
    });

    test('a discarded child is muted, whatever status it settled in', () {
      // design D5: a discarded child shows muted. Its work was abandoned, so a
      // success tint beside the word "discarded" would claim it landed.
      final slot = slotFor(
        _agentThread(
          id: 'a-impl',
          subagents: [
            child(id: 1, status: 'done', integration: 'discarded'),
            child(id: 2, status: 'failed', integration: 'discarded'),
            child(id: 3, status: 'done', integration: 'integrated'),
          ],
        ),
      );

      expect(slot.children.map((c) => c.integration), [
        'discarded',
        'discarded',
        'merged',
      ]);
      expect(slot.children.map((c) => c.tint), [
        RackChildTint.muted,
        // A failure keeps the error tint even when its workspace record says
        // discarded: it is the row that needs a person, and D5 says a failed
        // child shows in the error tint.
        RackChildTint.error,
        // An integrated child keeps the done tint: the override is only for an
        // abandoned one.
        RackChildTint.done,
      ]);
      // The status word stays the agent's: the row is muted, not relabelled.
      expect(slot.children.first.statusWord, 'done');
    });

    test('the integration words, and silence when there is nothing to say', () {
      String words(String? integration) => slotFor(
        _agentThread(
          id: 'a-impl',
          subagents: [child(id: 1, status: 'done', integration: integration)],
        ),
      ).children.single.integration;

      expect(words('integrated'), 'merged');
      expect(words('no_changes'), 'no changes');
      expect(words('discarded'), 'discarded');
      expect(words('conflict'), 'merge conflict');
      // A settled success that names no integration, a refusal, and a record
      // that predates the field are all silent.
      expect(words('ready'), isEmpty);
      expect(words('refused'), isEmpty);
      expect(words(null), isEmpty);
    });

    test('no list, and an empty list, are both no line and no rows', () {
      final unknown = slotFor(_agentThread(id: 'a-impl'));
      expect(unknown.children, isEmpty);
      expect(unknown.childrenLine, isNull);

      final none = slotFor(_agentThread(id: 'a-impl', subagents: const []));
      expect(none.children, isEmpty);
      expect(none.childrenLine, isNull);
    });

    test('a waiting delegated turn says why the report is held back', () {
      final waiting = [
        (
          host: 'local',
          item: factoryItem(
            id: 'item-1',
            state: 'implementing',
            workers: [factoryWorker(agentId: 'a-impl', role: 'implementer')],
            effects: [
              effect(
                delegated: delegated(state: 'waiting', childIDs: const [3, 4]),
              ),
            ],
          ),
        ),
      ];

      final slot = buildWorkerRack(
        items: waiting,
        independentAgents: const [],
        workerAgents: [
          _agentThread(
            id: 'a-impl',
            subagents: [
              child(id: 3, status: 'running'),
              child(id: 4, status: 'running'),
            ],
          ),
        ],
      ).single;

      // The bridge's own reason replaces the counts: it says why nothing has
      // settled, which a running count does not.
      expect(slot.childrenLine, 'Waiting for 2 subagents to finish');
      // The children are still listed; only the line changes.
      expect(slot.children, hasLength(2));
    });

    test('a delegated turn that settled draws the counts again', () {
      final settled = [
        (
          host: 'local',
          item: factoryItem(
            id: 'item-1',
            state: 'implementing',
            workers: [factoryWorker(agentId: 'a-impl', role: 'implementer')],
            effects: [
              effect(
                delegated: delegated(state: 'settled', childIDs: const [3, 4]),
              ),
            ],
          ),
        ),
      ];

      final slot = buildWorkerRack(
        items: settled,
        independentAgents: const [],
        workerAgents: [
          _agentThread(
            id: 'a-impl',
            subagents: [child(id: 3, status: 'done')],
          ),
        ],
      ).single;

      expect(slot.childrenLine, '1 subagent: 1 done');
    });

    test('a delegated turn of another worker is not this worker’s line', () {
      final other = [
        (
          host: 'local',
          item: factoryItem(
            id: 'item-1',
            state: 'implementing',
            workers: [factoryWorker(agentId: 'a-impl', role: 'implementer')],
            effects: [
              effect(
                delegated: delegated(
                  workerID: 'a-reviewer',
                  state: 'waiting',
                  childIDs: const [3, 4],
                ),
              ),
            ],
          ),
        ),
      ];

      final slot = buildWorkerRack(
        items: other,
        independentAgents: const [],
        workerAgents: [_agentThread(id: 'a-impl')],
      ).single;

      expect(slot.childrenLine, isNull);
    });

    test('an external agent route names the agent and its model', () {
      final external = _agentThread(
        id: 'a-impl',
        agent: 'Claude Agent',
        model: 'Opus 5.6',
      );
      expect(routeLineOf(external), 'Claude Agent · Opus 5.6');
      // A daemon without part 1 still reports Marshal's provider and preset
      // for an external session: its model is Marshal's too, never named (O7).
      expect(
        routeLineOf(
          _agentThread(
            id: 'a-impl',
            agent: 'Claude Agent',
            model: 'deepseek-v4.1-flash',
            provider: 'ollama-cloud',
            preset: 'ollama-cloud/deepseek-v4.1-flash',
          ),
        ),
        'Claude Agent',
      );
      expect(
        routeLineOf(_agentThread(id: 'a-impl', agent: 'Claude Agent')),
        'Claude Agent',
      );
      expect(
        routeLineOf(
          _agentThread(id: 'a-impl', model: 'qwen3', provider: 'local'),
        ),
        'qwen3 · local',
      );
    });
  });
}

/// One child as a session reports it.
WorkerSubagent child({
  required int id,
  String? label,
  String status = 'running',
  String? model,
  String? provider,
  String? headline,
  bool? drillable,
  String? mode,
  String? integration,
}) => WorkerSubagent.fromJson({
  'id': id,
  'label': ?label,
  'status': status,
  'model': ?model,
  'provider': ?provider,
  'headline': ?headline,
  'drillable': ?drillable,
  'mode': ?mode,
  'integration': ?integration,
});

/// One effect as a children test writes one: only the delegated turn varies.
FactoryEffect effect({Map<String, Object?>? delegated}) =>
    FactoryEffect.fromJson({
      'id': 'effect-implementer',
      'kind': 'implement',
      'status': 'dispatched',
      'workerRole': 'implementer',
      'round': 1,
      'approvalRevision': 1,
      'worker': null,
      'expectedHead': 'head-1',
      'expectedBase': 'base-1',
      'createdAt': '2026-11-17T09:10:00Z',
      'outcome': null,
      'delegated': ?delegated,
    });

/// One delegated turn's record, as the bridge journals it beside its effect.
Map<String, Object?> delegated({
  String workerID = 'a-impl',
  String state = 'waiting',
  List<int> childIDs = const [],
}) => {
  'effectId': 'effect-implementer',
  'workerId': workerID,
  'sessionId': 'sess-1',
  'parentTurnId': 'turn-1',
  'childIds': childIDs,
  'state': state,
};
