import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart' show HostReach;
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/marshal_model.dart';
import 'package:marshal_app/src/model/marshal_supervisor.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/pulls_model.dart';
import 'package:marshal_app/src/model/pulls_store.dart';
import 'package:marshal_app/src/model/queue_model.dart';

import 'support.dart';

/// The supervisor's rules (supervisor design D1–D4): the effective scope a
/// conversation may read, resolved from the operator's own readable projects,
/// and one coherent operational snapshot for that scope, drawn from the stores
/// that already read each host.
void main() {
  final now = DateTime.utc(2026, 11, 17, 4);

  /// A scripted answer for which daemon each alias reaches. An alias [unproven]
  /// names could not be proven, and one nothing scripts did not answer either.
  MarshalIdentityOf identitiesOf(
    Map<String, String> daemons, {
    Map<String, String> unproven = const {},
  }) => (host) async {
    final alias = host.trim();
    final words = unproven[alias];
    if (words != null) return MarshalDaemonIdentity.unproven(words);
    final instance = daemons[alias];
    if (instance == null) {
      return MarshalDaemonIdentity.unproven('$alias did not answer');
    }
    return MarshalDaemonIdentity(instance);
  };

  /// One coordinated task as a seeded model holds it.
  MarshalTask taskOf(String id, {List<MarshalTarget> scope = const []}) =>
      MarshalTask(
        id: id,
        sessionId: 's-$id',
        title: 'Task $id',
        state: MarshalTaskState.open,
        updatedAt: now,
        host: 'local',
        scope: scope,
      );

  /// One entry of an attention read.
  MarshalEntry entryOf({
    MarshalEntryKind kind = MarshalEntryKind.ask,
    String text = 'Approve the push',
    Duration age = const Duration(minutes: 5),
    String projectId = 'p-1',
    String sourceKind = 'agent',
    String id = 'a-1',
    Place? place = const Place(PlaceKind.inbox),
  }) => MarshalEntry(
    kind: kind,
    text: text,
    age: age,
    source: MarshalSourceRef(projectId: projectId, kind: sourceKind, id: id),
    place: place,
  );

  /// One attention read as a seeded model holds it.
  MarshalRead readOf({
    List<MarshalEntry> entries = const [],
    List<MarshalSource> sources = const [],
    bool allClear = false,
    bool partial = false,
  }) => MarshalRead(
    entries: List.unmodifiable(entries),
    sources: List.unmodifiable(sources),
    allClear: allClear,
    partial: partial,
    observedAt: now,
  );

  /// One queue entry as the bridge answers `/api/factory/queue`.
  Map<String, Object?> queueEntry(
    String itemId, {
    String? rank,
    bool lane = false,
    String? waiting,
  }) => {'itemId': itemId, 'rank': ?rank, 'lane': lane, 'waiting': ?waiting};

  /// One host's queue as the bridge answers `/api/factory/queue`.
  Map<String, Object?> queueJson(
    List<Map<String, Object?>> items, {
    int lanes = 2,
    int held = 0,
  }) => {
    'lanes': lanes,
    'held': held,
    'free': lanes - held < 0 ? 0 : lanes - held,
    'paused': false,
    'next': const <Object?>[],
    'items': items,
  };

  /// One pull request as the bridge answers `/api/pulls`.
  PullRecord pullOf({
    required String id,
    int number = 7,
    String projectRoot = '/home/u/alpha',
    String title = 'Quiet capture mode',
  }) => PullRecord(
    id: id,
    repoID: 'acme/widgets',
    projectRoot: projectRoot,
    number: number,
    url: 'https://forge.example/acme/widgets/pull/$number',
    title: title,
    headRef: 'agent/quiet-capture',
    baseRef: 'main',
    headSHA: 'a1b2c3d4',
    draft: false,
    additions: 412,
    deletions: 96,
    origin: PullOrigin.pullOriginAgent,
    agentID: 'a-1',
    factoryItem: null,
    state: PullState.pullFailing,
    checks: const [PullCheck(name: 'unit', state: CheckState.checkFailed)],
    reviews: '2 reviews passed',
    unavailable: null,
    fix: null,
    observedAt: 1000,
    updatedAt: 1000,
  );

  /// How many lanes one host's queue has, and what it holds.
  ({int lanes, int held, List<Map<String, Object?>> items}) queueSeed({
    int lanes = 2,
    int held = 0,
    List<Map<String, Object?>> items = const [],
  }) => (lanes: lanes, held: held, items: items);

  /// The stores one fixture backs, the way the app wires them.
  ///
  /// Every store is created over the same registry and fake bridges, so the
  /// supervisor reads exactly what the app's stores hold — and no request here
  /// ever reaches a real daemon.
  Future<_Env> envFor(
    List<FixtureHost> hosts, {
    Map<String, String> daemons = const {},
    Map<String, ({int lanes, int held, List<Map<String, Object?>> items})>
        queues =
        const {},
    List<PullRecord> pulls = const [],
  }) async {
    final fixture = await ModelFixture.start(hosts, now: now);
    await fixture.refresh();

    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    for (final host in hosts) {
      await factory.refresh(host.name);
    }

    final inbox = InboxModel(fixture.store, client: fixture.clientFor);
    addTearDown(inbox.dispose);

    if (pulls.isNotEmpty) {
      fixture.serve('local', '/api/pulls', {
        'pulls': [for (final pull in pulls) pull.toJson()],
      });
    }
    final pullsStore = PullsStore(fixture.registry, fixture.store);
    addTearDown(pullsStore.dispose);
    if (pulls.isNotEmpty) {
      await pullsStore.refresh('local');
    }
    final pullsModel = PullsModel(pullsStore, client: fixture.clientFor);
    addTearDown(pullsModel.dispose);

    final queueModels = <String, QueueModel>{};
    for (final entry in queues.entries) {
      final seed = entry.value;
      fixture.serve(
        entry.key,
        '/api/factory/queue',
        queueJson(seed.items, lanes: seed.lanes, held: seed.held),
      );
      final queue = QueueModel(
        fixture.registry,
        factory,
        host: entry.key,
        now: fixture.clock.now,
      );
      addTearDown(queue.dispose);
      await queue.refresh();
      queueModels[entry.key] = queue;
    }

    return _Env(
      fixture: fixture,
      factory: factory,
      inbox: inbox,
      pulls: pullsModel,
      queues: queueModels,
      daemons: daemons,
    );
  }

  group('scope', () {
    test('identical paths and ids on two daemons are two projects', () async {
      final model = MarshalModel.seeded(
        host: 'local',
        task: taskOf(
          't-1',
          scope: const [
            MarshalTarget(host: 'local', projectId: 'p-1'),
            MarshalTarget(host: 'other', projectId: 'p-1'),
          ],
        ),
      );
      final scope = await resolveMarshalScope(
        model: model,
        bindings: const [
          MarshalBinding(
            host: 'local',
            projectId: 'p-1',
            projectRoot: '/home/u/alpha',
          ),
          MarshalBinding(
            host: 'other',
            projectId: 'p-1',
            projectRoot: '/home/u/alpha',
          ),
        ],
        identityOf: identitiesOf({'local': 'd-1', 'other': 'd-2'}),
      );

      expect(scope.kind, MarshalScopeKind.task);
      expect(scope.taskId, 't-1');
      expect(scope.entries, hasLength(2));
      expect(scope.entries.map((entry) => entry.instance), ['d-1', 'd-2']);
      expect(scope.entries.map((entry) => entry.projectId), ['p-1', 'p-1']);
      expect(scope.instances, ['d-1', 'd-2']);
      expect(scope.spansHosts, isTrue);
      expect(scope.hostLocal, isFalse);
      expect(scope.covers('d-1', 'p-1'), isTrue);
      expect(scope.covers('d-2', 'p-1'), isTrue);
      expect(scope.covers('d-1', 'p-2'), isFalse);
      expect(scope.coversRoot('d-1', '/home/u/alpha'), isTrue);
      expect(scope.coversRoot('d-2', '/home/u/alpha'), isTrue);
    });

    test(
      'an alias change reaches the same project on the same daemon',
      () async {
        final model = MarshalModel.seeded(
          host: 'renamed',
          task: taskOf(
            't-1',
            scope: const [MarshalTarget(host: 'box', projectId: 'p-1')],
          ),
        );
        final scope = await resolveMarshalScope(
          model: model,
          bindings: const [
            MarshalBinding(
              host: 'renamed',
              projectId: 'p-1',
              projectRoot: '/home/u/alpha',
            ),
            MarshalBinding(
              host: 'box',
              projectId: 'p-1',
              projectRoot: '/home/u/alpha',
            ),
          ],
          identityOf: identitiesOf({'renamed': 'd-1', 'box': 'd-1'}),
        );

        expect(scope.entries, hasLength(1));
        expect(scope.unresolved, isEmpty);
        expect(scope.entries.single.instance, 'd-1');
        expect(scope.entries.single.projectId, 'p-1');
        expect(scope.instances, ['d-1']);
        expect(scope.spansHosts, isFalse);
        expect(scope.covers('d-1', 'p-1'), isTrue);
      },
    );

    test('a stale target stays unresolved and never widens', () async {
      final model = MarshalModel.seeded(
        host: 'local',
        task: taskOf(
          't-1',
          scope: const [MarshalTarget(host: 'gone', projectId: 'p-1')],
        ),
      );
      final scope = await resolveMarshalScope(
        model: model,
        bindings: const [
          MarshalBinding(
            host: 'local',
            projectId: 'p-1',
            projectRoot: '/home/u/alpha',
          ),
          MarshalBinding(
            host: 'gone',
            projectId: 'p-1',
            projectRoot: '/home/u/alpha',
          ),
        ],
        identityOf: identitiesOf(
          {'local': 'd-1'},
          unproven: {'gone': 'The host did not answer'},
        ),
      );

      expect(scope.entries, isEmpty);
      expect(scope.unresolved, hasLength(1));
      expect(scope.unresolved.single.resolved, isFalse);
      expect(scope.unresolved.single.host, 'gone');
      expect(scope.unresolved.single.reason, 'The host did not answer');
      expect(scope.instances, isEmpty);
      expect(scope.covers('d-1', 'p-1'), isFalse);
    });

    test('a denial stays unresolved and opens nothing', () async {
      final model = MarshalModel.seeded(
        host: 'local',
        task: taskOf(
          't-1',
          scope: const [MarshalTarget(host: 'local', projectId: 'p-1')],
        ),
      );
      final scope = await resolveMarshalScope(
        model: model,
        bindings: const [
          MarshalBinding(
            host: 'local',
            projectId: 'p-1',
            projectRoot: '/home/u/alpha',
            readable: false,
            reason: 'Reading it was refused',
          ),
        ],
        identityOf: identitiesOf({'local': 'd-1'}),
      );

      expect(scope.entries, isEmpty);
      expect(scope.unresolved, hasLength(1));
      expect(scope.unresolved.single.projectId, 'p-1');
      expect(scope.unresolved.single.reason, 'Reading it was refused');
      expect(scope.covers('d-1', 'p-1'), isFalse);
    });

    test('a host-local draft covers only the serving daemon, and an unproven '
        'serving daemon never widens', () async {
      final model = MarshalModel.seeded(host: 'local', draft: 'marshal-1');
      const bindings = [
        MarshalBinding(
          host: 'local',
          projectId: 'p-1',
          projectRoot: '/home/u/alpha',
        ),
        MarshalBinding(
          host: 'local',
          projectId: '',
          projectRoot: '/home/u/ambiguous',
        ),
        MarshalBinding(
          host: 'other',
          projectId: 'p-2',
          projectRoot: '/home/u/beta',
        ),
      ];

      final proven = await resolveMarshalScope(
        model: model,
        bindings: bindings,
        identityOf: identitiesOf({'local': 'd-1', 'other': 'd-2'}),
      );
      expect(proven.kind, MarshalScopeKind.draft);
      expect(proven.hostLocal, isTrue);
      expect(proven.entries.map((entry) => entry.projectId), ['p-1']);
      expect(proven.instances, ['d-1']);
      expect(proven.covers('d-2', 'p-2'), isFalse);

      // An unproven serving daemon stays unresolved: the draft does not
      // widen to the other host's projects just because its own is unknown.
      final unproven = await resolveMarshalScope(
        model: model,
        bindings: bindings,
        identityOf: identitiesOf(
          {'other': 'd-2'},
          unproven: {'local': 'The serving daemon did not answer'},
        ),
      );
      expect(unproven.entries, isEmpty);
      expect(unproven.unresolved.map((entry) => entry.projectId), ['p-1']);
      expect(unproven.instances, isEmpty);
      expect(unproven.covers('d-2', 'p-2'), isFalse);
    });

    test(
      'a cross-host task spans hosts and intersects readable projects',
      () async {
        final model = MarshalModel.seeded(
          host: 'local',
          task: taskOf(
            't-1',
            scope: const [
              MarshalTarget(host: 'local', projectId: 'p-1'),
              MarshalTarget(host: 'other', projectId: 'p-2'),
            ],
          ),
        );
        final scope = await resolveMarshalScope(
          model: model,
          bindings: const [
            MarshalBinding(
              host: 'local',
              projectId: 'p-1',
              projectRoot: '/home/u/alpha',
            ),
            MarshalBinding(
              host: 'other',
              projectId: 'p-2',
              projectRoot: '/home/u/beta',
            ),
            // A readable binding the task never names stays out of its scope.
            MarshalBinding(
              host: 'other',
              projectId: 'p-3',
              projectRoot: '/home/u/gamma',
            ),
          ],
          identityOf: identitiesOf({'local': 'd-1', 'other': 'd-2'}),
        );

        expect(scope.kind, MarshalScopeKind.task);
        expect(scope.hostLocal, isFalse);
        expect(scope.spansHosts, isTrue);
        expect(scope.entries, hasLength(2));
        expect(scope.entries.map((entry) => entry.projectId), ['p-1', 'p-2']);
        expect(scope.covers('d-1', 'p-1'), isTrue);
        expect(scope.covers('d-2', 'p-2'), isTrue);
        expect(scope.covers('d-2', 'p-3'), isFalse);
        expect(scope.coversRoot('d-2', '/home/u/beta'), isTrue);
      },
    );

    test('changing a picker opens no task', () async {
      var created = 0;
      final model = MarshalModel(
        host: 'local',
        tasks: () async => const CoordinatorTaskList(tasks: []),
        attention: (id) async => throw StateError('no attention read'),
        create: (request) async {
          created++;
          throw StateError('no create in this test');
        },
        now: () => now,
      );
      await model.load();
      await model.open(draft: 'marshal-1');

      final chosen = const MarshalTarget(host: 'other', projectId: 'p-2');
      model.toggleTarget(chosen);

      final scope = await resolveMarshalScope(
        model: model,
        bindings: const [
          MarshalBinding(
            host: 'local',
            projectId: 'p-1',
            projectRoot: '/home/u/alpha',
          ),
          MarshalBinding(
            host: 'other',
            projectId: 'p-2',
            projectRoot: '/home/u/beta',
          ),
        ],
        identityOf: identitiesOf({'local': 'd-1', 'other': 'd-2'}),
      );

      expect(model.task, isNull);
      expect(model.draftId, 'marshal-1');
      expect(model.chosenTargets, [chosen]);
      expect(created, 0);
      expect(scope.kind, MarshalScopeKind.draft);
      expect(scope.hostLocal, isFalse);
      expect(scope.entries.map((entry) => entry.projectId), ['p-2']);

      model.clearTargets();
      final cleared = await resolveMarshalScope(
        model: model,
        bindings: const [
          MarshalBinding(
            host: 'local',
            projectId: 'p-1',
            projectRoot: '/home/u/alpha',
          ),
        ],
        identityOf: identitiesOf({'local': 'd-1'}),
      );
      expect(model.chosenTargets, isEmpty);
      expect(cleared.hostLocal, isTrue);
      expect(cleared.entries.map((entry) => entry.projectId), ['p-1']);
    });
  });

  group('snapshot', () {
    test('capacity counts lanes once per owner: 4/5 plus 1/3', () async {
      final env = await envFor(
        [
          FixtureHost(
            name: 'local',
            projects: [project('/home/u/alpha')],
            factoryItems: [
              factoryItem(
                id: 'item-1',
                state: 'implementing',
                project: '/home/u/alpha',
              ),
            ],
          ),
          FixtureHost(
            name: 'other',
            projects: [project('/home/u/beta')],
            factoryItems: [
              factoryItem(
                id: 'item-2',
                state: 'implementing',
                project: '/home/u/beta',
              ),
            ],
          ),
        ],
        daemons: {'local': 'd-1', 'other': 'd-2'},
        queues: {
          'local': queueSeed(
            lanes: 5,
            held: 4,
            items: [queueEntry('item-1', rank: 'a0', lane: true)],
          ),
          'other': queueSeed(
            lanes: 3,
            held: 1,
            items: [queueEntry('item-2', rank: 'a0', lane: true)],
          ),
        },
      );
      final model = MarshalModel.seeded(
        host: 'local',
        task: taskOf(
          't-1',
          scope: const [
            MarshalTarget(host: 'local', projectId: 'p-1'),
            MarshalTarget(host: 'other', projectId: 'p-2'),
          ],
        ),
      );
      final supervisor = env.supervisor(
        model: model,
        bindings: const [
          MarshalBinding(
            host: 'local',
            projectId: 'p-1',
            projectRoot: '/home/u/alpha',
          ),
          MarshalBinding(
            host: 'other',
            projectId: 'p-2',
            projectRoot: '/home/u/beta',
          ),
        ],
      );
      addTearDown(supervisor.dispose);

      supervisor.start();
      await eventually(
        () => supervisor.snapshot != null && !supervisor.loading,
      );
      final snapshot = supervisor.snapshot!;

      expect(snapshot.capacity.occupied, 5);
      expect(snapshot.capacity.known, 8);
      expect(snapshot.capacity.owners, hasLength(2));
      expect(snapshot.capacity.owners.map((owner) => owner.instance), [
        'd-1',
        'd-2',
      ]);
      expect(snapshot.capacity.hostWide, isTrue);
      expect(snapshot.totals.running, 2);
    });

    test(
      'lanes are counted once per owning daemon across two aliases',
      () async {
        final env = await envFor(
          [
            FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
            FixtureHost(name: 'alias', projects: [project('/home/u/alpha')]),
          ],
          daemons: {'local': 'd-1', 'alias': 'd-1'},
          queues: {
            'local': queueSeed(lanes: 5, held: 4),
            'alias': queueSeed(lanes: 3, held: 1),
          },
        );
        final model = MarshalModel.seeded(
          host: 'local',
          task: taskOf(
            't-1',
            scope: const [MarshalTarget(host: 'local', projectId: 'p-1')],
          ),
        );
        final supervisor = env.supervisor(
          model: model,
          bindings: const [
            MarshalBinding(
              host: 'local',
              projectId: 'p-1',
              projectRoot: '/home/u/alpha',
            ),
          ],
        );
        addTearDown(supervisor.dispose);

        supervisor.start();
        await eventually(
          () => supervisor.snapshot != null && !supervisor.loading,
        );
        final snapshot = supervisor.snapshot!;

        expect(snapshot.capacity.owners, hasLength(1));
        expect(snapshot.capacity.owners.single.instance, 'd-1');
        expect(snapshot.capacity.occupied, 4);
        expect(snapshot.capacity.known, 5);
      },
    );

    test('an approved item is queued, only a worker’s item runs, and a blocked '
        'item is a subset', () async {
      final env = await envFor(
        [
          FixtureHost(
            name: 'local',
            projects: [project('/home/u/alpha')],
            factoryItems: [
              factoryItem(id: 'item-1', state: 'implementing'),
              factoryItem(id: 'item-2', state: 'queued'),
              factoryItem(id: 'item-3', state: 'queued'),
              factoryItem(id: 'item-4', state: 'checking'),
              factoryItem(id: 'item-5', state: 'reviewing'),
            ],
          ),
        ],
        daemons: {'local': 'd-1'},
        queues: {
          'local': queueSeed(
            lanes: 2,
            held: 1,
            items: [queueEntry('item-2', waiting: 'need')],
          ),
        },
      );
      final model = MarshalModel.seeded(host: 'local', task: taskOf('t-1'));
      final supervisor = env.supervisor(
        model: model,
        bindings: const [
          MarshalBinding(
            host: 'local',
            projectId: 'p-1',
            projectRoot: '/home/u/alpha',
          ),
        ],
      );
      addTearDown(supervisor.dispose);

      supervisor.start();
      await eventually(
        () => supervisor.snapshot != null && !supervisor.loading,
      );
      final totals = supervisor.snapshot!.totals;

      // item-1 runs and item-5 is at review; item-5 also runs, as the Floor
      // counts it.
      expect(totals.running, 2);
      // item-2 (blocked) and item-3 (approved, no worker yet) are queued,
      // never running.
      expect(totals.queued, 2);
      // A blocked item is a subset that is not additive: item-2 is counted
      // in both queued and blocked.
      expect(totals.blocked, 1);
      expect(totals.blocked, lessThanOrEqualTo(totals.queued));
      // item-4 waits on its own checks and is counted apart from running.
      expect(totals.waiting, 1);
      expect(totals.inReview, 1);
      // The four totals are never summed into the item count.
      expect(
        totals.running + totals.queued + totals.waiting + totals.blocked,
        isNot(5),
      );
    });

    test('attention is drawn once per exact request, and two requests from one '
        'source stay two', () async {
      final env = await envFor(
        [
          FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
        ],
        daemons: {'local': 'd-1'},
      );
      final model = MarshalModel.seeded(
        host: 'local',
        task: taskOf('t-1'),
        read: readOf(
          entries: [
            entryOf(id: 'a-1', text: 'Approve the push'),
            // The same exact request reported again: one row.
            entryOf(id: 'a-1', text: 'Approve the push'),
            // A second request from the same source: another row.
            entryOf(id: 'a-2', text: 'Answer the question'),
          ],
        ),
      );
      final supervisor = env.supervisor(
        model: model,
        bindings: const [
          MarshalBinding(
            host: 'local',
            projectId: 'p-1',
            projectRoot: '/home/u/alpha',
          ),
        ],
      );
      addTearDown(supervisor.dispose);

      supervisor.start();
      await eventually(
        () => supervisor.snapshot != null && !supervisor.loading,
      );
      final attention = supervisor.snapshot!.attention;

      expect(attention, hasLength(2));
      expect(attention.map((row) => row.sourceId), ['a-1', 'a-2']);
      expect(attention.first.kind, MarshalEntryKind.ask);
      expect(attention.first.host, 'local');
      expect(attention.first.instance, 'd-1');
      expect(attention.first.projectId, 'p-1');
      expect(attention.first.projectRoot, '/home/u/alpha');
      expect(attention.first.place?.kind, PlaceKind.inbox);
      expect(attention.first.age, const Duration(minutes: 5));
    });

    test(
      'a fleet ask is placed only on a recorded root, and a host-local scope '
      'takes every ask',
      () async {
        final env = await envFor(
          [
            FixtureHost(
              name: 'local',
              projects: [project('/home/u/alpha'), project('/home/u/beta')],
              agents: [
                agent(
                  id: 'a-1',
                  project: '/home/u/alpha',
                  status: AgentState.agentAwaitingApproval,
                  pending: const PendingRequest(
                    kind: PendingKind.pendingApproval,
                    id: 'tc-1',
                    params: {
                      'command': 'git push',
                      'reason': 'The branch is ready',
                    },
                  ),
                  lastActive: now.subtract(const Duration(minutes: 3)),
                ),
                agent(
                  id: 'a-2',
                  project: '/home/u/beta',
                  status: AgentState.agentAwaitingApproval,
                  pending: const PendingRequest(
                    kind: PendingKind.pendingApproval,
                    id: 'tc-2',
                    params: {
                      'command': 'git push',
                      'reason': 'Another project is ready',
                    },
                  ),
                  lastActive: now.subtract(const Duration(minutes: 7)),
                ),
              ],
            ),
          ],
          daemons: {'local': 'd-1'},
        );
        const bindings = [
          MarshalBinding(
            host: 'local',
            projectId: 'p-1',
            projectRoot: '/home/u/alpha',
          ),
        ];

        // A task that recorded its scope names projects by id, and an ask names
        // its project by root: only the recorded root is in scope.
        final recorded = MarshalModel.seeded(
          host: 'local',
          task: taskOf(
            't-1',
            scope: const [MarshalTarget(host: 'local', projectId: 'p-1')],
          ),
        );
        final recordedSupervisor = env.supervisor(
          model: recorded,
          bindings: const [
            MarshalBinding(
              host: 'local',
              projectId: 'p-1',
              projectRoot: '/home/u/alpha',
            ),
          ],
        );
        addTearDown(recordedSupervisor.dispose);
        recordedSupervisor.start();
        await eventually(
          () =>
              recordedSupervisor.snapshot != null &&
              !recordedSupervisor.loading,
        );
        final one = recordedSupervisor.snapshot!.attention;
        expect(one, hasLength(1));
        expect(one.single.sourceKind, 'ask');
        expect(one.single.sourceId, 'tc-1');
        expect(one.single.projectRoot, '/home/u/alpha');
        expect(one.single.place?.kind, PlaceKind.inbox);

        // A host-local task covers the serving daemon's own projects, so every
        // ask on that daemon is in scope.
        final hostLocal = MarshalModel.seeded(
          host: 'local',
          task: taskOf('t-1'),
        );
        final hostLocalSupervisor = env.supervisor(
          model: hostLocal,
          bindings: bindings,
        );
        addTearDown(hostLocalSupervisor.dispose);
        hostLocalSupervisor.start();
        await eventually(
          () =>
              hostLocalSupervisor.snapshot != null &&
              !hostLocalSupervisor.loading,
        );
        final both = hostLocalSupervisor.snapshot!.attention;
        expect(both, hasLength(2));
        expect(both.map((row) => row.sourceId), ['tc-2', 'tc-1']);
      },
    );

    test(
      'a failing pull request is in scope only on a recorded root',
      () async {
        final env = await envFor(
          [
            FixtureHost(
              name: 'local',
              projects: [project('/home/u/alpha'), project('/home/u/beta')],
            ),
          ],
          daemons: {'local': 'd-1'},
          pulls: [
            pullOf(id: 'acme/widgets#7', number: 7),
            pullOf(
              id: 'acme/widgets#8',
              number: 8,
              projectRoot: '/home/u/beta',
              title: 'Another failing pull',
            ),
          ],
        );
        final model = MarshalModel.seeded(
          host: 'local',
          task: taskOf(
            't-1',
            scope: const [MarshalTarget(host: 'local', projectId: 'p-1')],
          ),
        );
        final supervisor = env.supervisor(
          model: model,
          bindings: const [
            MarshalBinding(
              host: 'local',
              projectId: 'p-1',
              projectRoot: '/home/u/alpha',
            ),
          ],
        );
        addTearDown(supervisor.dispose);

        supervisor.start();
        await eventually(
          () => supervisor.snapshot != null && !supervisor.loading,
        );
        final attention = supervisor.snapshot!.attention;

        // A pull request names its project by root and no host of its own, so
        // it is in scope only when a scope entry recorded that root.
        expect(attention, hasLength(1));
        expect(attention.single.sourceKind, 'pull');
        expect(attention.single.sourceId, 'acme/widgets#7');
        expect(attention.single.projectRoot, '/home/u/alpha');
        expect(attention.single.projectId, 'p-1');
        expect(attention.single.instance, 'd-1');
        expect(attention.single.kind, MarshalEntryKind.ask);
        expect(attention.single.place?.kind, PlaceKind.pulls);
        expect(attention.single.text, 'Quiet capture mode');
      },
    );

    test('a partial zero loses the all-clear, and only a complete fresh empty '
        'read can say all clear', () async {
      final env = await envFor(
        [
          FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
        ],
        daemons: {'local': 'd-1'},
      );
      const bindings = [
        MarshalBinding(
          host: 'local',
          projectId: 'p-1',
          projectRoot: '/home/u/alpha',
        ),
      ];
      const fresh = MarshalSource(
        freshness: MarshalFreshness.fresh,
        projectId: 'p-1',
        host: 'local',
      );
      const stale = MarshalSource(
        freshness: MarshalFreshness.stale,
        projectId: 'p-1',
        host: 'local',
      );

      Future<SupervisorSnapshot> snapshotFor(MarshalRead read) async {
        final model = MarshalModel.seeded(
          host: 'local',
          task: taskOf('t-1'),
          read: read,
          readAt: now.subtract(const Duration(minutes: 3)),
        );
        final supervisor = env.supervisor(model: model, bindings: bindings);
        addTearDown(supervisor.dispose);
        supervisor.start();
        await eventually(
          () => supervisor.snapshot != null && !supervisor.loading,
        );
        return supervisor.snapshot!;
      }

      final clear = await snapshotFor(
        readOf(sources: const [fresh], allClear: true),
      );
      expect(clear.allClear, isTrue);
      expect(clear.partial, isFalse);
      expect(clear.limited, isFalse);
      expect(clear.cachedOnly, isFalse);
      expect(clear.readFailure, isNull);
      expect(clear.sources, hasLength(1));
      expect(clear.sources.single.fresh, isTrue);
      expect(clear.attention, isEmpty);
      expect(clear.age, const Duration(minutes: 3));
      expect(clear.observedAt, now);

      // A partial read that found nothing still is not all clear.
      final partial = await snapshotFor(
        readOf(sources: const [fresh], allClear: true, partial: true),
      );
      expect(partial.allClear, isFalse);
      expect(partial.partial, isTrue);
      expect(partial.limited, isTrue);

      // A source whose evidence has aged loses the claim as well.
      final aged = await snapshotFor(
        readOf(sources: const [stale], allClear: true),
      );
      expect(aged.allClear, isFalse);
      expect(aged.sources.single.fresh, isFalse);
    });

    test('source recovery keeps the fresh read', () async {
      final env = await envFor(
        [
          FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
        ],
        daemons: {'local': 'd-1'},
      );
      const bindings = [
        MarshalBinding(
          host: 'local',
          projectId: 'p-1',
          projectRoot: '/home/u/alpha',
        ),
      ];
      final later = now.subtract(const Duration(minutes: 1));
      final earlier = now.subtract(const Duration(minutes: 10));

      Future<SupervisorSnapshot> snapshotFor(
        List<MarshalSource> sources,
      ) async {
        final model = MarshalModel.seeded(
          host: 'local',
          task: taskOf('t-1'),
          read: readOf(sources: sources),
        );
        final supervisor = env.supervisor(model: model, bindings: bindings);
        addTearDown(supervisor.dispose);
        supervisor.start();
        await eventually(
          () => supervisor.snapshot != null && !supervisor.loading,
        );
        return supervisor.snapshot!;
      }

      // The same daemon and project answered twice: the newer answer is the one
      // the snapshot keeps.
      final recovered = await snapshotFor([
        MarshalSource(
          freshness: MarshalFreshness.stale,
          projectId: 'p-1',
          host: 'local',
          observedAt: earlier,
        ),
        MarshalSource(
          freshness: MarshalFreshness.fresh,
          projectId: 'p-1',
          host: 'local',
          observedAt: later,
        ),
      ]);
      expect(recovered.sources, hasLength(1));
      expect(recovered.sources.single.fresh, isTrue);
      expect(recovered.sources.single.source.observedAt, later);

      // The order the two arrived in does not change which one is kept.
      final reversed = await snapshotFor([
        MarshalSource(
          freshness: MarshalFreshness.fresh,
          projectId: 'p-1',
          host: 'local',
          observedAt: later,
        ),
        MarshalSource(
          freshness: MarshalFreshness.stale,
          projectId: 'p-1',
          host: 'local',
          observedAt: earlier,
        ),
      ]);
      expect(reversed.sources, hasLength(1));
      expect(reversed.sources.single.fresh, isTrue);

      // With the same time, a fresh read beats one whose evidence has aged.
      final sameTime = await snapshotFor([
        MarshalSource(
          freshness: MarshalFreshness.stale,
          projectId: 'p-1',
          host: 'local',
          observedAt: later,
        ),
        MarshalSource(
          freshness: MarshalFreshness.fresh,
          projectId: 'p-1',
          host: 'local',
          observedAt: later,
        ),
      ]);
      expect(sameTime.sources, hasLength(1));
      expect(sameTime.sources.single.fresh, isTrue);
    });

    test(
      'revoked access leaves the scope unresolved and drops attention',
      () async {
        final env = await envFor(
          [
            FixtureHost(
              name: 'local',
              projects: [project('/home/u/alpha'), project('/home/u/beta')],
            ),
          ],
          daemons: {'local': 'd-1'},
        );
        final model = MarshalModel.seeded(
          host: 'local',
          task: taskOf(
            't-1',
            scope: const [MarshalTarget(host: 'local', projectId: 'p-2')],
          ),
          read: readOf(entries: [entryOf(projectId: 'p-2')]),
        );
        final bindings = [
          const MarshalBinding(
            host: 'local',
            projectId: 'p-1',
            projectRoot: '/home/u/alpha',
          ),
          const MarshalBinding(
            host: 'local',
            projectId: 'p-2',
            projectRoot: '/home/u/beta',
          ),
        ];
        final supervisor = env.supervisor(model: model, bindings: bindings);
        addTearDown(supervisor.dispose);

        supervisor.start();
        await eventually(
          () =>
              supervisor.snapshot != null &&
              !supervisor.loading &&
              supervisor.snapshot!.attention.isNotEmpty,
        );
        expect(supervisor.snapshot!.attention, hasLength(1));
        expect(supervisor.snapshot!.scope.covers('d-1', 'p-2'), isTrue);

        // The operator's access to p-2 is revoked: the scope no longer covers
        // it, its attention leaves the snapshot, and the source stays explicit.
        bindings[1] = const MarshalBinding(
          host: 'local',
          projectId: 'p-2',
          projectRoot: '/home/u/beta',
          readable: false,
          reason: 'Reading it was refused',
        );
        final refreshing = supervisor.refresh();
        await eventually(
          () =>
              supervisor.snapshot != null &&
              !supervisor.loading &&
              supervisor.snapshot!.unresolved.isNotEmpty,
        );
        await refreshing;
        final snapshot = supervisor.snapshot!;
        expect(snapshot.scope.entries, isEmpty);
        expect(snapshot.scope.unresolved, hasLength(1));
        expect(snapshot.scope.unresolved.single.projectId, 'p-2');
        expect(
          snapshot.scope.unresolved.single.reason,
          'Reading it was refused',
        );
        expect(snapshot.attention, isEmpty);
        expect(snapshot.unresolved, hasLength(1));
        expect(snapshot.allClear, isFalse);
      },
    );

    test(
      'a late derivation for a scope a person moved to is discarded',
      () async {
        final env = await envFor(
          [
            FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
          ],
          daemons: {'local': 'd-1'},
        );
        final gate = Completer<void>();
        var calls = 0;
        Future<MarshalDaemonIdentity> gated(String host) async {
          if (calls++ == 0) await gate.future;
          return const MarshalDaemonIdentity('d-1');
        }

        final model = MarshalModel.seeded(host: 'local', draft: 'marshal-1');
        final supervisor = env.supervisor(
          model: model,
          identityOf: gated,
          bindings: const [
            MarshalBinding(
              host: 'local',
              projectId: 'p-1',
              projectRoot: '/home/u/alpha',
            ),
            MarshalBinding(
              host: 'local',
              projectId: 'p-2',
              projectRoot: '/home/u/beta',
            ),
          ],
        );
        addTearDown(supervisor.dispose);

        // A's derivation is held on its identity read, and the person changes
        // the picker to B before A's answer arrives.
        supervisor.start();
        await pumpEventQueue();
        model.toggleTarget(
          const MarshalTarget(host: 'local', projectId: 'p-2'),
        );
        await eventually(
          () =>
              supervisor.snapshot != null &&
              supervisor.snapshot!.scope.entries.length == 1 &&
              supervisor.snapshot!.scope.entries.single.projectId == 'p-2',
        );

        // A's answer arrives late: it belongs to the scope the person left, so
        // it is discarded and B's snapshot stays.
        gate.complete();
        await eventually(() => !supervisor.loading);
        final snapshot = supervisor.snapshot!;
        expect(snapshot.scope.entries.map((entry) => entry.projectId), ['p-2']);
        expect(snapshot.scope.hostLocal, isFalse);
      },
    );

    test('disposal discards a derivation in flight', () async {
      final env = await envFor(
        [
          FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
        ],
        daemons: {'local': 'd-1'},
      );
      final gate = Completer<void>();
      var calls = 0;
      Future<MarshalDaemonIdentity> gated(String host) async {
        if (calls++ == 0) await gate.future;
        return const MarshalDaemonIdentity('d-1');
      }

      final model = MarshalModel.seeded(host: 'local', draft: 'marshal-1');
      final supervisor = env.supervisor(
        model: model,
        identityOf: gated,
        bindings: const [
          MarshalBinding(
            host: 'local',
            projectId: 'p-1',
            projectRoot: '/home/u/alpha',
          ),
        ],
      );
      var notified = 0;
      supervisor.addListener(() => notified++);

      supervisor.start();
      await pumpEventQueue();
      final before = notified;
      supervisor.dispose();
      gate.complete();
      await settle();

      expect(notified, before, reason: 'a disposed supervisor stays silent');
      expect(supervisor.snapshot, isNull);
    });

    test('a host list without a task shows only the serving host', () async {
      final env = await envFor(
        [
          FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
          FixtureHost(name: 'other', projects: [project('/home/u/beta')]),
        ],
        daemons: {'local': 'd-1', 'other': 'd-2'},
      );
      final model = MarshalModel.seeded(host: 'local');
      final supervisor = env.supervisor(
        model: model,
        bindings: const [
          MarshalBinding(
            host: 'local',
            projectId: 'p-1',
            projectRoot: '/home/u/alpha',
          ),
          MarshalBinding(
            host: 'other',
            projectId: 'p-2',
            projectRoot: '/home/u/beta',
          ),
        ],
      );
      addTearDown(supervisor.dispose);

      supervisor.start();
      await eventually(
        () => supervisor.snapshot != null && !supervisor.loading,
      );
      final snapshot = supervisor.snapshot!;

      expect(snapshot.scope.kind, MarshalScopeKind.entry);
      expect(snapshot.scope.hostLocal, isTrue);
      expect(snapshot.scope.entries.map((entry) => entry.projectId), ['p-1']);
      expect(snapshot.hosts, hasLength(1));
      expect(snapshot.hosts.single.host, 'local');
      expect(snapshot.hosts.single.instance, 'd-1');
      expect(snapshot.hosts.single.reach, isA<HostReach>());
      expect(snapshot.assignments, isEmpty);
      expect(snapshot.allClear, isFalse);
    });

    test('assignments in scope keep the handoff read’s age', () async {
      final observed = now.subtract(const Duration(minutes: 2));
      final env = await envFor(
        [
          FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
        ],
        daemons: {'local': 'd-1'},
      );
      final model = MarshalModel.seeded(
        host: 'local',
        task: taskOf('t-1'),
        observedAt: observed,
        assignments: const [
          MarshalAssignment(
            id: 'as-1',
            projectId: 'p-1',
            state: MarshalAssignmentState.running,
          ),
          MarshalAssignment(
            id: 'as-2',
            projectId: 'p-9',
            state: MarshalAssignmentState.linked,
          ),
        ],
      );
      final supervisor = env.supervisor(
        model: model,
        bindings: const [
          MarshalBinding(
            host: 'local',
            projectId: 'p-1',
            projectRoot: '/home/u/alpha',
          ),
        ],
      );
      addTearDown(supervisor.dispose);

      supervisor.start();
      await eventually(
        () => supervisor.snapshot != null && !supervisor.loading,
      );
      final snapshot = supervisor.snapshot!;

      expect(snapshot.assignments, hasLength(1));
      expect(snapshot.assignments.single.assignment.id, 'as-1');
      expect(snapshot.assignments.single.instance, 'd-1');
      expect(snapshot.assignments.single.observed, isFalse);
      expect(snapshot.assignmentsAt, observed);
      expect(snapshot.assignmentsFailure, isNull);
    });

    test('a cached answer is never an all-clear, and a failed handoff read is '
        'named', () async {
      final env = await envFor(
        [
          FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
        ],
        daemons: {'local': 'd-1'},
      );
      var failAttention = false;
      final model = MarshalModel(
        host: 'local',
        tasks: () async => CoordinatorTaskList(
          tasks: [
            CoordinatorTask(
              id: 't-1',
              sessionID: 's-t-1',
              title: 'Task t-1',
              status: CoordinatorTaskStatus.fromWire('open'),
              revision: 1,
              projects: const [],
              createdAt: '2026-11-17T04:00:00Z',
              updatedAt: '2026-11-17T04:00:00Z',
            ),
          ],
        ),
        attention: (id) async {
          if (failAttention) throw StateError('the bridge is away');
          return CoordinatorAttention(
            taskID: id,
            entries: const [],
            sources: const [],
            allClear: true,
            partial: false,
            observedAt: '2026-11-17T04:00:00Z',
          );
        },
        create: (request) async => throw StateError('no create'),
        assignments: (id) async => throw StateError('the handoff read failed'),
        now: env.fixture.clock.now,
      );
      addTearDown(model.dispose);
      await model.load(select: 't-1');
      expect(model.read, isNotNull);
      expect(model.cachedOnly, isFalse);
      expect(model.assignmentsFailure, isNotNull);

      failAttention = true;
      await model.refresh();
      expect(model.read, isNotNull, reason: 'the last answer is kept');
      expect(model.cachedOnly, isTrue);
      expect(model.limited, isTrue);

      final supervisor = env.supervisor(
        model: model,
        bindings: const [
          MarshalBinding(
            host: 'local',
            projectId: 'p-1',
            projectRoot: '/home/u/alpha',
          ),
        ],
      );
      addTearDown(supervisor.dispose);
      supervisor.start();
      await eventually(
        () => supervisor.snapshot != null && !supervisor.loading,
      );
      final snapshot = supervisor.snapshot!;

      expect(snapshot.allClear, isFalse);
      expect(snapshot.cachedOnly, isTrue);
      expect(snapshot.limited, isTrue);
      expect(snapshot.readFailure, isNotNull);
      expect(snapshot.readFailure, contains('the bridge is away'));
      expect(snapshot.assignmentsFailure, isNotNull);
    });
  });
}

/// The stores and the scripted identities one fixture backs, so a test builds a
/// supervisor over what the app's own stores hold.
class _Env {
  _Env({
    required this.fixture,
    required this.factory,
    required this.inbox,
    required this.pulls,
    required this.queues,
    required this.daemons,
  });

  final ModelFixture fixture;
  final FactoryStore factory;
  final InboxModel inbox;
  final PullsModel pulls;
  final Map<String, QueueModel> queues;
  final Map<String, String> daemons;

  MarshalSupervisor supervisor({
    required MarshalModel model,
    required List<MarshalBinding> bindings,
    MarshalIdentityOf? identityOf,
    List<String> Function()? selectedHosts,
  }) => MarshalSupervisor(
    model: model,
    factory: factory,
    fleet: fixture.store,
    inbox: inbox,
    pulls: pulls,
    queues: [
      for (final entry in queues.entries)
        SupervisorQueue(host: entry.key, queue: entry.value),
    ],
    identityOf:
        identityOf ??
        (host) async {
          final alias = host.trim();
          final instance = daemons[alias];
          if (instance == null) {
            return MarshalDaemonIdentity.unproven('$alias did not answer');
          }
          return MarshalDaemonIdentity(instance);
        },
    bindings: () => bindings,
    selectedHosts: selectedHosts ?? () => const <String>[],
    now: fixture.clock.now,
  );
}
