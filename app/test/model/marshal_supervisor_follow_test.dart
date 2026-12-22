import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart' show HostRegistry;
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/fleet_store.dart';
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/marshal_model.dart';
import 'package:marshal_app/src/model/marshal_supervisor.dart';
import 'package:marshal_app/src/model/queue_model.dart';
import 'package:marshal_app/src/model/pulls_model.dart';
import 'package:marshal_app/src/model/pulls_store.dart';

import 'support.dart';

/// What the supervisor follows: the stores' own reads, never one of its own
/// invention, and the projects, hosts and queues that arrive after its first
/// snapshot.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  test(
    'an entry scope reads its stores without inventing a task read',
    () async {
      var asked = <String>[];
      final registry = HostRegistry(discovery: () async => const []);
      final fleet = FleetStore(registry, now: () => now);
      addTearDown(fleet.dispose);
      final factory = FactoryStore(registry, now: () => now);
      addTearDown(factory.dispose);
      final inbox = InboxModel(
        fleet,
        client: (_) => throw StateError('no host is read here'),
      );
      addTearDown(inbox.dispose);
      final pullsStore = PullsStore(registry, fleet);
      addTearDown(pullsStore.dispose);
      final pulls = PullsModel(
        pullsStore,
        client: (_) => throw StateError('no host is read here'),
      );
      addTearDown(pulls.dispose);
      final model = MarshalModel(
        host: 'local',
        tasks: () async => const CoordinatorTaskList(tasks: []),
        attention: (id) async {
          asked.add(id);
          throw StateError('a task read was invented for "$id"');
        },
        create: (_) async => throw StateError('creates nothing'),
        now: () => now,
      );
      addTearDown(model.dispose);
      final supervisor = MarshalSupervisor(
        model: model,
        factory: factory,
        fleet: fleet,
        inbox: inbox,
        pulls: pulls,
        queues: const [],
        identityOf: (host) async =>
            MarshalDaemonIdentity.unproven('not proven'),
        bindings: () => const [],
        now: () => now,
      );
      addTearDown(supervisor.dispose);
      supervisor.start();
      await eventually(
        () => supervisor.snapshot != null && !supervisor.loading,
      );

      // No task exists: the scope is the entry, its authorized data is what the
      // stores hold, and no attention read names a task nobody opened.
      expect(supervisor.snapshot!.scope.kind, MarshalScopeKind.entry);
      expect(supervisor.failure, isNull);
      expect(asked, isEmpty);
      await model.refresh();
      expect(asked, isEmpty, reason: 'no task id was invented for a read');
    },
  );

  test('a supervisor reads bindings, hosts and queues added after its first '
      'snapshot', () async {
    var bindings = <MarshalBinding>[];
    var hosts = <String>[];
    var queues = <SupervisorQueue>[];
    final registry = HostRegistry(discovery: () async => const []);
    final fleet = FleetStore(registry, now: () => now);
    addTearDown(fleet.dispose);
    final factory = FactoryStore(registry, now: () => now);
    addTearDown(factory.dispose);
    final inbox = InboxModel(
      fleet,
      client: (_) => throw StateError('no host is read here'),
    );
    addTearDown(inbox.dispose);
    final pullsStore = PullsStore(registry, fleet);
    addTearDown(pullsStore.dispose);
    final pulls = PullsModel(
      pullsStore,
      client: (_) => throw StateError('no host is read here'),
    );
    addTearDown(pulls.dispose);
    final model = MarshalModel.seeded(host: 'local', now: () => now);
    addTearDown(model.dispose);
    final supervisor = MarshalSupervisor(
      model: model,
      factory: factory,
      fleet: fleet,
      inbox: inbox,
      pulls: pulls,
      queues: const [],
      queuesFor: () => queues,
      identityOf: (host) async => MarshalDaemonIdentity('d-$host'),
      bindings: () => bindings,
      selectedHosts: () => hosts,
      now: () => now,
    );
    addTearDown(supervisor.dispose);
    supervisor.start();
    await eventually(() => supervisor.snapshot != null && !supervisor.loading);
    expect(supervisor.snapshot!.scope.entries, isEmpty);
    expect(supervisor.snapshot!.capacity.owners, isEmpty);

    bindings = const [
      MarshalBinding(
        host: 'local',
        projectId: 'p-alpha',
        projectRoot: '/home/u/alpha',
      ),
    ];
    hosts = const ['local'];
    final queue = QueueModel(registry, factory, host: 'local', now: () => now);
    addTearDown(queue.dispose);
    queues = [SupervisorQueue(host: 'local', queue: queue)];
    await supervisor.refresh();
    await eventually(
      () =>
          supervisor.snapshot?.scope.entries.length == 1 &&
          supervisor.snapshot?.capacity.owners.length == 1,
    );
    expect(supervisor.snapshot!.scope.kind, MarshalScopeKind.entry);
    expect(supervisor.snapshot!.scope.entries.single.projectId, 'p-alpha');
    expect(supervisor.snapshot!.capacity.owners.single.host, 'local');
  });

  // ── Separate coordinator activity from managed production (plan 09 task 1) ──
  //
  // The current-task slot consumes the shared SessionOverview and WorkPlan: one
  // of four coordinator tasks complete, two investigators and five unrelated
  // workers, no plan, a stale plan with live agents, an explicit clear, a
  // completed plan, a host switch and a terminal task, each with its own
  // independent counts, and the panel still working on an old daemon.
}
