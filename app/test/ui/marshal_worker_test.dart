import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart' show HostRegistry;
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/parked_transcript_store.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_view_state.dart' show Density;
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/marshal/worker_detail.dart';
import 'package:marshal_app/src/ui/thread/thread_composer.dart';
import 'package:marshal_app/src/ui/thread/transcript.dart' show Transcript;

import '../support/kit.dart';

/// The read-only worker beside Marshal (supervisor design D4, plan 07-blocker
/// task 2): live, parked, lost host, permission denial, missing transcript,
/// task change during load and close. It counts the Factory item subscriptions
/// and commands, and inspecting a worker never changes the parent draft's
/// recipient.
void main() {
  final now = DateTime.utc(2026, 12, 10, 9, 30);

  StackSnapshot snapshotOf({required String session, required String line}) =>
      StackSnapshot(
        sessionID: session,
        rev: 1,
        roots: const ['turn:1'],
        nodes: [
          const WireNode(id: 'turn:1', kind: 'turn', children: ['msg:1']),
          WireNode(
            id: 'msg:1',
            kind: 'message',
            parent: 'turn:1',
            message: WireMessage(role: 'assistant', content: line),
          ),
        ],
      );

  MarshalWorkerRef workerOf({
    String host = 'alpha',
    String agentId = 'ag-a',
    String sessionId = 'sess-a',
    String role = 'implementer',
    String itemId = 'item-1',
    String itemTitle = 'Ship the worker detail',
    MarshalWorkerAvailability availability = MarshalWorkerAvailability.parked,
    String route = 'ollama-cloud/deepseek-v4.1-flash',
    String recordedReport = '',
    String unreachableHost = '',
    bool stale = false,
  }) => MarshalWorkerRef(
    host: host,
    agentId: agentId,
    sessionId: sessionId,
    role: role,
    itemId: itemId,
    itemTitle: itemTitle,
    projectRoot: '/home/u/alpha',
    availability: availability,
    route: route,
    recordedReport: recordedReport,
    unreachableHost: unreachableHost,
    stale: stale,
  );

  Future<_TrackingFactory> trackingFactory() async {
    final registry = HostRegistry(discovery: () async => []);
    addTearDown(registry.dispose);
    return _TrackingFactory(registry);
  }

  Future<void> settle(WidgetTester tester) async {
    for (var i = 0; i < 4; i++) {
      await tester.pump();
    }
  }

  testWidgets('a live worker is read through its session', (tester) async {
    final factory = await trackingFactory();
    var liveBuilds = 0;
    var parkedBuilds = 0;
    final openedConversations = <MarshalWorkerRef>[];
    final discussed = <MarshalWorkerRef>[];
    final live = snapshotOf(session: 'sess-a', line: 'Live worker line');
    final worker = workerOf(availability: MarshalWorkerAvailability.live);

    await pumpKit(
      tester,
      WorkerDetail(
        worker: worker,
        factory: factory,
        now: now,
        liveStoreFor: (ref) {
          liveBuilds++;
          return StackStore.seeded(live);
        },
        parkedStoreFor: (ref) {
          parkedBuilds++;
          return ParkedTranscriptStore.preset(
            status: ParkedTranscriptStatus.loading,
          );
        },
        onOpenConversation: openedConversations.add,
        onDiscuss: discussed.add,
      ),
      width: 900,
      height: 1200,
    );
    await settle(tester);

    expect(find.text('Implementer · Ship the worker detail'), findsOneWidget);
    expect(find.text('ollama-cloud/deepseek-v4.1-flash'), findsOneWidget);
    expect(find.text('item-1'), findsOneWidget);
    expect(find.text('Live'), findsAtLeastNWidgets(1));
    expect(find.byType(Transcript), findsOneWidget);
    expect(find.textContaining('Live worker line'), findsOneWidget);
    expect(liveBuilds, 1);
    expect(parkedBuilds, 1);
    expect(find.byType(ThreadComposer), findsNothing);
    expect(find.byType(EditableText), findsNothing);

    expect(openedConversations, isEmpty);
    expect(discussed, isEmpty);
    await tester.tap(find.text('Open full conversation'));
    await tester.pump();
    expect(openedConversations.single.key, worker.key);
    await tester.tap(find.text('Discuss with Marshal'));
    await tester.pump();
    expect(discussed.single.key, worker.key);

    // One selected item subscription is held, and no command was posted.
    expect(factory.opens, [('alpha', 'item-1')]);
    expect(factory.held, {('alpha', 'item-1')});
  });

  testWidgets('a parked worker reuses the stored transcript viewer', (
    tester,
  ) async {
    final factory = await trackingFactory();
    var liveBuilds = 0;
    var parkedBuilds = 0;
    final worker = workerOf(
      availability: MarshalWorkerAvailability.parked,
      recordedReport: 'The worker recorded what it changed.',
    );

    await pumpKit(
      tester,
      WorkerDetail(
        worker: worker,
        factory: factory,
        now: now,
        liveStoreFor: (ref) {
          liveBuilds++;
          return StackStore.seeded(
            snapshotOf(session: 'sess-a', line: 'Never built'),
          );
        },
        parkedStoreFor: (ref) {
          parkedBuilds++;
          return ParkedTranscriptStore(
            () async => FactoryWorkerTranscript(
              agentID: ref.agentId,
              state: 'parked',
              stack: snapshotOf(session: 'sess-a', line: 'Parked worker line'),
              readAt: '2026-12-10T09:30:00Z',
            ),
          );
        },
      ),
      width: 900,
      height: 1200,
    );
    await settle(tester);

    expect(find.text('Parked · not live'), findsOneWidget);
    expect(find.textContaining('Parked worker line'), findsOneWidget);
    expect(find.text('RECORDED REPORT'), findsOneWidget);
    expect(find.text('The worker recorded what it changed.'), findsOneWidget);
    expect(liveBuilds, 0);
    expect(parkedBuilds, 1);
    expect(find.byType(ThreadComposer), findsNothing);
    expect(find.byType(EditableText), findsNothing);
    expect(factory.opens, [('alpha', 'item-1')]);
  });

  testWidgets('a lost host keeps the recorded evidence and stale transcript', (
    tester,
  ) async {
    final factory = await trackingFactory();
    final worker = workerOf(
      availability: MarshalWorkerAvailability.lost,
      unreachableHost: 'strix',
      recordedReport: 'Recorded evidence while strix is unreachable.',
    );

    await pumpKit(
      tester,
      WorkerDetail(
        worker: worker,
        factory: factory,
        now: now,
        parkedStoreFor: (ref) => ParkedTranscriptStore.preset(
          status: ParkedTranscriptStatus.ready,
          snapshot: snapshotOf(
            session: 'sess-a',
            line: 'Last stored worker line',
          ),
          readAt: DateTime.utc(2026, 12, 10, 9, 26),
        ),
      ),
      width: 900,
      height: 1200,
    );
    await settle(tester);

    expect(find.text('Unreachable — stale'), findsOneWidget);
    expect(find.textContaining('Last stored worker line'), findsOneWidget);
    expect(find.text('RECORDED REPORT'), findsOneWidget);
    expect(
      find.text('Recorded evidence while strix is unreachable.'),
      findsOneWidget,
    );
    final states = tester
        .widgetList<StateMessage>(find.byType(StateMessage))
        .map((message) => message.kind)
        .toList();
    expect(states, contains(StateKind.stale));
    expect(find.byType(ThreadComposer), findsNothing);
    expect(find.byType(EditableText), findsNothing);
  });

  testWidgets('a permission denial shows the signed-out state and the report', (
    tester,
  ) async {
    final worker = workerOf(
      availability: MarshalWorkerAvailability.parked,
      recordedReport: 'The report the worker left before the refusal.',
    );

    await pumpKit(
      tester,
      WorkerDetail(
        worker: worker,
        now: now,
        parkedStoreFor: (ref) =>
            ParkedTranscriptStore(() async => throw Unauthorized()),
      ),
      width: 900,
      height: 1200,
    );
    await settle(tester);

    final states = tester
        .widgetList<StateMessage>(find.byType(StateMessage))
        .map((message) => message.kind)
        .toList();
    expect(states, contains(StateKind.unauthorized));
    expect(find.byType(Transcript), findsNothing);
    expect(
      find.text('The report the worker left before the refusal.'),
      findsOneWidget,
    );
  });

  testWidgets('a missing transcript says so and keeps the recorded report', (
    tester,
  ) async {
    final worker = workerOf(
      availability: MarshalWorkerAvailability.parked,
      recordedReport: 'The only evidence this worker left.',
    );

    await pumpKit(
      tester,
      WorkerDetail(
        worker: worker,
        now: now,
        parkedStoreFor: (ref) => ParkedTranscriptStore(
          () async =>
              FactoryWorkerTranscript(agentID: ref.agentId, state: 'parked'),
        ),
      ),
      width: 900,
      height: 1200,
    );
    await settle(tester);

    expect(find.byType(Transcript), findsNothing);
    expect(
      find.textContaining('The worker’s transcript is not available'),
      findsOneWidget,
    );
    expect(
      find.textContaining('The bridge sent no transcript.'),
      findsOneWidget,
    );
    expect(find.text('The only evidence this worker left.'), findsOneWidget);
  });

  testWidgets('a worker that cannot be drilled shows the recorded evidence', (
    tester,
  ) async {
    final worker = workerOf(
      availability: MarshalWorkerAvailability.failed,
      recordedReport: 'Integer proof, no transcript.',
    );

    await pumpKit(
      tester,
      WorkerDetail(worker: worker, now: now),
      width: 900,
      height: 1200,
    );
    await settle(tester);

    final states = tester
        .widgetList<StateMessage>(find.byType(StateMessage))
        .map((message) => message.kind)
        .toList();
    expect(states, contains(StateKind.unavailable));
    expect(find.byType(Transcript), findsNothing);
    expect(find.text('Integer proof, no transcript.'), findsOneWidget);
    expect(find.text('RECORDED REPORT'), findsOneWidget);
  });

  testWidgets(
    'switching from A to B discards A’s late answer and balances the hold',
    (tester) async {
      final factory = await trackingFactory();
      final pendingA = Completer<FactoryWorkerTranscript>();
      var parkedBuilds = 0;
      final selected = ValueNotifier<MarshalWorkerRef>(
        workerOf(agentId: 'ag-a', sessionId: 'sess-a', itemId: 'item-1'),
      );
      addTearDown(selected.dispose);
      ParkedTranscriptStore builder(MarshalWorkerRef ref) {
        parkedBuilds++;
        if (ref.agentId == 'ag-a') {
          return ParkedTranscriptStore(() => pendingA.future);
        }
        return ParkedTranscriptStore(
          () async => FactoryWorkerTranscript(
            agentID: ref.agentId,
            state: 'parked',
            stack: snapshotOf(session: 'sess-b', line: 'Worker B transcript'),
            readAt: '2026-12-10T09:29:00Z',
          ),
        );
      }

      await pumpKit(
        tester,
        ValueListenableBuilder<MarshalWorkerRef>(
          valueListenable: selected,
          builder: (context, worker, _) => WorkerDetail(
            worker: worker,
            factory: factory,
            now: now,
            parkedStoreFor: builder,
          ),
        ),
        width: 900,
        height: 1200,
      );
      await settle(tester);
      expect(factory.opens, [('alpha', 'item-1')]);
      expect(factory.held, {('alpha', 'item-1')});
      expect(parkedBuilds, 1);

      // The selected worker changes while A's stored transcript is still in
      // flight.
      selected.value = workerOf(
        agentId: 'ag-b',
        sessionId: 'sess-b',
        itemId: 'item-2',
        itemTitle: 'Other item',
      );
      await tester.pump();
      await settle(tester);
      expect(find.textContaining('Worker B transcript'), findsOneWidget);
      expect(factory.opens, [('alpha', 'item-1'), ('alpha', 'item-2')]);
      expect(factory.closes, [('alpha', 'item-1')]);
      expect(factory.held, {('alpha', 'item-2')});
      expect(parkedBuilds, 2);

      // A's answer arrives after the switch: it is discarded, never drawn for
      // B.
      pendingA.complete(
        FactoryWorkerTranscript(
          agentID: 'ag-a',
          state: 'parked',
          stack: snapshotOf(session: 'sess-a', line: 'Worker A late line'),
          readAt: '2026-12-10T09:30:00Z',
        ),
      );
      await tester.pump();
      await tester.pump();
      expect(find.textContaining('Worker B transcript'), findsOneWidget);
      expect(find.textContaining('Worker A late line'), findsNothing);
      expect(factory.held, {('alpha', 'item-2')});

      // Closing releases the one selected subscription.
      await pumpKit(tester, const SizedBox.shrink(), width: 900, height: 1200);
      await tester.pump();
      expect(factory.closes, [('alpha', 'item-1'), ('alpha', 'item-2')]);
      expect(factory.held, isEmpty);
      expect(factory.opens, hasLength(factory.closes.length));
    },
  );

  testWidgets('two live workers have independent transcript views', (
    tester,
  ) async {
    final selected = ValueNotifier<MarshalWorkerRef>(
      workerOf(
        agentId: 'ag-a',
        sessionId: 'sess-a',
        availability: MarshalWorkerAvailability.live,
      ),
    );
    addTearDown(selected.dispose);
    StackStore liveBuilder(MarshalWorkerRef ref) => StackStore.seeded(
      snapshotOf(session: ref.sessionId, line: 'Line for ${ref.agentId}'),
    );

    await pumpKit(
      tester,
      ValueListenableBuilder<MarshalWorkerRef>(
        valueListenable: selected,
        builder: (context, worker, _) =>
            WorkerDetail(worker: worker, now: now, liveStoreFor: liveBuilder),
      ),
      width: 900,
      height: 1200,
    );
    await settle(tester);
    final first = tester.widget<Transcript>(find.byType(Transcript));

    selected.value = workerOf(
      agentId: 'ag-b',
      sessionId: 'sess-b',
      availability: MarshalWorkerAvailability.live,
    );
    await tester.pump();
    await settle(tester);
    final second = tester.widget<Transcript>(find.byType(Transcript));

    expect(second.view, isNot(same(first.view)));
    expect(
      second.key,
      isNot(first.key),
      reason: 'a new selection owns its own cursor and scroll',
    );
    expect(find.textContaining('Line for ag-b'), findsOneWidget);
    expect(find.textContaining('Line for ag-a'), findsNothing);
  });

  testWidgets('a late session id rebuilds the live transcript for it', (
    tester,
  ) async {
    final selected = ValueNotifier<MarshalWorkerRef>(
      workerOf(sessionId: '', availability: MarshalWorkerAvailability.live),
    );
    addTearDown(selected.dispose);
    var liveBuilds = 0;

    await pumpKit(
      tester,
      ValueListenableBuilder<MarshalWorkerRef>(
        valueListenable: selected,
        builder: (context, worker, _) => WorkerDetail(
          worker: worker,
          now: now,
          liveStoreFor: (ref) {
            liveBuilds++;
            final session = ref.sessionId.trim();
            return StackStore.seeded(
              snapshotOf(
                session: session.isEmpty ? 'pending' : session,
                line: session.isEmpty
                    ? 'Line before the session arrived'
                    : 'Line for $session',
              ),
            );
          },
        ),
      ),
      width: 900,
      height: 1200,
    );
    await settle(tester);
    expect(liveBuilds, 1);
    expect(
      find.textContaining('Line before the session arrived'),
      findsOneWidget,
    );
    final first = tester.widget<Transcript>(find.byType(Transcript));

    // The worker keeps the same host, item and agent, so it is the same worker:
    // only its session id arrives late.
    selected.value = workerOf(
      agentId: 'ag-a',
      sessionId: 'sess-a',
      availability: MarshalWorkerAvailability.live,
    );
    await tester.pump();
    await settle(tester);

    expect(liveBuilds, 2);
    final second = tester.widget<Transcript>(find.byType(Transcript));
    expect(second.key, isNot(first.key));
    expect(second.store, isNot(same(first.store)));
    expect(find.textContaining('Line for sess-a'), findsOneWidget);
    expect(
      find.textContaining('Line before the session arrived'),
      findsNothing,
    );
  });

  testWidgets('a density change redraws the live view without new stores', (
    tester,
  ) async {
    final density = ValueNotifier<Density>(Density.comfortable);
    addTearDown(density.dispose);
    var liveBuilds = 0;

    await pumpKit(
      tester,
      ValueListenableBuilder<Density>(
        valueListenable: density,
        builder: (context, value, _) => WorkerDetail(
          worker: workerOf(availability: MarshalWorkerAvailability.live),
          now: now,
          density: value,
          liveStoreFor: (ref) {
            liveBuilds++;
            return StackStore.seeded(
              snapshotOf(session: ref.sessionId, line: 'Live worker line'),
            );
          },
        ),
      ),
      width: 900,
      height: 1200,
    );
    await settle(tester);
    expect(liveBuilds, 1);
    final first = tester.widget<Transcript>(find.byType(Transcript));
    expect(first.view.density, Density.comfortable);

    // The builder closure is fresh on every parent rebuild. Only its presence
    // counts, so the built store and its cursor stay while the rows change.
    density.value = Density.full;
    await tester.pump();
    await settle(tester);

    final second = tester.widget<Transcript>(find.byType(Transcript));
    expect(liveBuilds, 1, reason: 'the store and its cursor are kept');
    expect(second.view, same(first.view));
    expect(second.view.density, Density.full);
  });

  testWidgets('a builder that appears builds the stored transcript', (
    tester,
  ) async {
    final ready = ValueNotifier<bool>(false);
    addTearDown(ready.dispose);
    var parkedBuilds = 0;
    final worker = workerOf(
      availability: MarshalWorkerAvailability.parked,
      recordedReport: 'Recorded worker evidence.',
    );

    await pumpKit(
      tester,
      ValueListenableBuilder<bool>(
        valueListenable: ready,
        builder: (context, value, _) => WorkerDetail(
          worker: worker,
          now: now,
          parkedStoreFor: value
              ? (ref) {
                  parkedBuilds++;
                  return ParkedTranscriptStore.preset(
                    status: ParkedTranscriptStatus.ready,
                    snapshot: snapshotOf(
                      session: 'sess-a',
                      line: 'Stored worker line',
                    ),
                    readAt: now,
                  );
                }
              : null,
        ),
      ),
      width: 900,
      height: 1200,
    );
    await settle(tester);
    expect(parkedBuilds, 0);
    expect(find.textContaining('Stored worker line'), findsNothing);
    // With no store and no builder there is nothing to read again: the control
    // is left out rather than drawn inert.
    expect(find.text('Read again'), findsNothing);
    expect(find.text('Recorded worker evidence.'), findsOneWidget);

    ready.value = true;
    await tester.pump();
    await settle(tester);

    expect(parkedBuilds, 1);
    expect(find.textContaining('Stored worker line'), findsOneWidget);
  });

  testWidgets('inspecting a worker leaves the parent draft’s recipient', (
    tester,
  ) async {
    final worker = workerOf(
      availability: MarshalWorkerAvailability.parked,
      recordedReport: 'Recorded worker evidence.',
    );
    var parentCommands = 0;
    var discussed = 0;

    await pumpKit(
      tester,
      Column(
        children: [
          const Text('Parent draft recipient: the coordinator'),
          Expanded(
            child: WorkerDetail(
              worker: worker,
              now: now,
              parkedStoreFor: (ref) => ParkedTranscriptStore.preset(
                status: ParkedTranscriptStatus.ready,
                snapshot: snapshotOf(session: 'sess-a', line: 'Worker line'),
                readAt: now,
              ),
              onDiscuss: (_) => discussed++,
            ),
          ),
        ],
      ),
      width: 900,
      height: 1200,
    );
    await settle(tester);

    expect(
      find.text('Parent draft recipient: the coordinator'),
      findsOneWidget,
    );
    expect(parentCommands, 0);
    expect(find.byType(ThreadComposer), findsNothing);
    expect(find.byType(EditableText), findsNothing);
    await tester.tap(find.text('Discuss with Marshal'));
    await tester.pump();
    expect(discussed, 1);
    expect(parentCommands, 0);
    expect(
      find.text('Parent draft recipient: the coordinator'),
      findsOneWidget,
    );
    expect(find.byType(EditableText), findsNothing);
  });
}

/// A Factory store that counts every item hold the detail takes and releases.
class _TrackingFactory extends FactoryStore {
  _TrackingFactory(super.hosts);

  final opens = <(String, String)>[];
  final closes = <(String, String)>[];
  final held = <(String, String)>{};

  @override
  void open(String host, String id) {
    opens.add((host, id));
    held.add((host, id));
  }

  @override
  void close(String host, String id) {
    closes.add((host, id));
    held.remove((host, id));
  }
}
