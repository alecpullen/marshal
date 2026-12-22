import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart' show HostRegistry;
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/factory_priority.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/marshal_activity.dart';
import 'package:marshal_app/src/model/marshal_blocker.dart';
import 'package:marshal_app/src/model/marshal_model.dart';
import 'package:marshal_app/src/model/marshal_proposal.dart';
import 'package:marshal_app/src/model/marshal_supervisor.dart';
import 'package:marshal_app/src/model/marshal_work.dart';
import 'package:marshal_app/src/model/parked_transcript_store.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/pulls_model.dart';
import 'package:marshal_app/src/model/pulls_store.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/kit/kit.dart' hide AskKind;
import 'package:marshal_app/src/ui/marshal/activity_panel.dart';
import 'package:marshal_app/src/ui/marshal/blocker_detail.dart';
import 'package:marshal_app/src/ui/marshal/marshal_entry.dart';
import 'package:marshal_app/src/ui/marshal/proposal_review.dart';
import 'package:marshal_app/src/ui/marshal/supervisor_overview.dart';
import 'package:marshal_app/src/ui/marshal/worker_detail.dart';
import 'package:marshal_app/src/ui/thread/thread_composer.dart';

import '../model/support.dart';
import '../support/fake_bridge.dart';
import '../support/screens.dart' show shellNavFor, shellNow;

/// The supervisor acceptance journeys (supervisor design D1-D4, plan 10): the
/// check-in, the nine-plan proposal, the blocked pull request with its worker
/// and the empty entry, driven with pointer and keyboard over fake clocks,
/// clients and stores.
///
/// Everything is deterministic: no socket is opened, no daemon is contacted and
/// no worker command is ever posted by opening a view, attaching a reference
/// or choosing a starter.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  Future<void> settleIo(WidgetTester tester) async {
    for (var i = 0; i < 8; i++) {
      await tester.pump();
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 25)),
      );
    }
    await tester.pump();
  }

  Future<void> pumpScreen(
    WidgetTester tester,
    Widget home, {
    Size size = const Size(1440, 900),
  }) async {
    tester.view.physicalSize = size;
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(EmberApp(brightness: Brightness.light, home: home));
    await tester.pump();
  }

  /// Activates the pressable control that draws [finder] with the keyboard:
  /// focus it, then Enter, which is what [Press] answers to (§9).
  Future<void> pressKey(WidgetTester tester, Finder finder) async {
    final node = Focus.of(tester.element(finder));
    node.requestFocus();
    await tester.pump();
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pump();
  }

  /// The count a section [Label] draws beside its name, or null when it draws
  /// none.
  int? labelCount(WidgetTester tester, String text) {
    for (final label in tester.widgetList<Label>(find.byType(Label))) {
      if (label.text == text) return label.count;
    }
    return null;
  }

  /// The coordinator's transcript one parked or finished worker stored, drawn
  /// read-only beside Marshal.
  StackSnapshot transcriptSnapshot() => StackSnapshot(
    sessionID: 'sess-1',
    rev: 1,
    roots: const ['turn:1'],
    nodes: [
      const WireNode(id: 'turn:1', kind: 'turn', children: ['msg:1']),
      WireNode(
        id: 'msg:1',
        kind: 'message',
        parent: 'turn:1',
        message: const WireMessage(
          role: 'assistant',
          content: 'The failing check is on the recorded head.',
        ),
      ),
    ],
  );

  // ── Journey 1 · what is holding up the queue ───────────────────────────

  group('check-in', () {
    const approval = PendingRequest(
      kind: PendingKind.pendingApproval,
      id: 'tc-1',
      params: {'command': 'git push', 'reason': 'The branch is ready'},
    );

    /// The fake bridge over one host with one parked approval, refreshed.
    Future<({ModelFixture fixture, FakeBridge bridge})> parked(
      WidgetTester tester,
      PendingRequest pending,
      AgentState status,
    ) async {
      final fixture = await tester.runAsync(
        () => ModelFixture.start([
          FixtureHost(
            name: 'local',
            projects: [project('/home/u/alpha')],
            agents: [
              agent(
                id: 'a-1',
                project: '/home/u/alpha',
                status: status,
                pending: pending,
                lastActive: now.subtract(const Duration(minutes: 2)),
              ),
            ],
            queue: const [
              InboxItem(
                kind: InboxItemKind.inboxItemAgent,
                agentID: 'a-1',
                at: '2026-11-17T11:58:00Z',
              ),
            ],
          ),
        ], now: now),
      );
      await tester.runAsync(() => fixture!.refresh());
      return (fixture: fixture!, bridge: fixture.bridges['local']!);
    }

    testWidgets(
      'one answer decrements the count only after the receipt, and the '
      'queue is read alongside capacity',
      (tester) async {
        final env = await parked(
          tester,
          approval,
          AgentState.agentAwaitingApproval,
        );
        final factory = FactoryStore(
          env.fixture.registry,
          now: env.fixture.clock.now,
        );
        addTearDown(factory.dispose);
        final inbox = InboxModel(
          env.fixture.store,
          client: env.fixture.clientFor,
          factory: factory,
        );
        addTearDown(inbox.dispose);
        final pullsStore = PullsStore(env.fixture.registry, env.fixture.store);
        addTearDown(pullsStore.dispose);
        final pulls = PullsModel(pullsStore, client: env.fixture.clientFor);
        addTearDown(pulls.dispose);

        // The scoped supervisor derives the snapshot over the same stores, so
        // the overview reads the attention it derives rather than a copy.
        final model = MarshalModel.seeded(host: 'local', now: () => now);
        addTearDown(model.dispose);
        final supervisor = MarshalSupervisor(
          model: model,
          factory: factory,
          fleet: env.fixture.store,
          inbox: inbox,
          pulls: pulls,
          queues: const [],
          identityOf: (host) async => MarshalDaemonIdentity('d-1'),
          bindings: () => const [
            MarshalBinding(
              host: 'local',
              projectId: 'p-alpha',
              projectRoot: '/home/u/alpha',
            ),
          ],
          selectedHosts: () => const ['local'],
          now: env.fixture.clock.now,
        );
        addTearDown(supervisor.dispose);
        supervisor.start();
        await tester.runAsync(
          () => eventually(
            () => supervisor.snapshot != null && !supervisor.loading,
            reason: 'the supervisor derived the check-in snapshot',
          ),
        );
        expect(supervisor.snapshot!.attention, hasLength(1));

        await pumpScreen(
          tester,
          AnimatedBuilder(
            animation: supervisor,
            builder: (context, _) => SupervisorOverview(
              snapshot: supervisor.snapshot,
              host: 'local',
              now: now,
              inbox: inbox,
              onOpen: (_) {},
              onRetry: () {},
            ),
          ),
        );
        expect(find.text('Approve once'), findsOneWidget);
        expect(find.text('Deny'), findsOneWidget);
        expect(labelCount(tester, 'Needs you'), 1);

        // One answer, by pointer: the approval posts once.
        env.bridge.reply('POST', '/api/permissions/tc-1', const FakeReply(200));
        await tester.tap(find.text('Approve once'));
        await settleIo(tester);

        final posted = env.bridge.requests
            .where((request) => request.method == 'POST')
            .toList();
        expect(posted, hasLength(1));
        expect(posted.single.uri, '/api/permissions/tc-1');
        expect(posted.single.body, '{"approved":true}');

        // The answer is sending, not acknowledged: the ask still counts once
        // and the overview has not decremented it.
        expect(inbox.asks, hasLength(1));
        expect(inbox.asks.single.state, AskState.sending);
        expect(labelCount(tester, 'Needs you'), 1);

        // The stream's receipt removes the ask and the supervisor derives the
        // snapshot again: only now does the count drop.
        await tester.runAsync(() async {
          env.fixture.serve('local', '/api/agents', [
            agent(
              id: 'a-1',
              project: '/home/u/alpha',
              status: AgentState.agentRunning,
              lastActive: now,
            ).toJson(),
          ]);
          env.fixture.serve('local', '/api/inbox', {
            'groups': {
              'needsYou': <String>[],
              'running': ['a-1'],
              'ready': <String>[],
              'earlier': <String>[],
            },
            'queue': <Object>[],
          });
          await env.fixture.refresh();
          await eventually(
            () => supervisor.snapshot?.attention.isEmpty ?? false,
            reason: 'the supervisor derived the acknowledged read',
          );
        });
        await tester.pump();
        expect(labelCount(tester, 'Needs you'), 0);
        expect(find.text('Approve once'), findsNothing);
        // Still the one answer posted: the receipt sent no second command.
        expect(
          env.bridge.requests.where((request) => request.method == 'POST'),
          hasLength(1),
        );
      },
    );

    testWidgets(
      'a partial read with an unreachable source loses the all-clear claim '
      'and shows last evidence',
      (tester) async {
        final snapshot = SupervisorSnapshot(
          scope: const MarshalScope(
            servingHost: 'local',
            servingInstance: 'd-1',
            kind: MarshalScopeKind.entry,
            entries: [],
            unresolved: [],
          ),
          observedAt: now,
          readAt: now,
          age: const Duration(minutes: 4),
          attention: const [],
          sources: const [
            SupervisorSource(
              instance: 'd-1',
              source: MarshalSource(
                freshness: MarshalFreshness.unavailable,
                reason: 'The host on beta did not answer',
                projectId: 'p-beta',
                host: 'beta',
              ),
            ),
          ],
          hosts: const [],
          assignments: const [],
          assignmentsAt: now,
          assignmentsFailure: null,
          totals: const SupervisorFactoryTotals(
            running: 0,
            queued: 0,
            waiting: 0,
            blocked: 0,
            inReview: 0,
          ),
          capacity: const SupervisorCapacity(
            occupied: 0,
            known: 0,
            hostWide: false,
            owners: [],
          ),
          allClear: true,
          partial: true,
          limited: true,
          cachedOnly: true,
          readFailure: 'The host on beta did not answer',
        );

        await pumpScreen(
          tester,
          SupervisorOverview(
            snapshot: snapshot,
            host: 'local',
            now: now,
            onOpen: (_) {},
            onRetry: () {},
          ),
        );

        // The answer is not whole: it never claims all clear, says what it
        // covers, and shows the last read and the failed source in words.
        expect(find.text('Nothing needs you across this scope.'), findsNothing);
        expect(
          find.text(
            'Nothing to show from what could be read: this answer covers '
            'less than the scope.',
          ),
          findsOneWidget,
        );
        expect(
          find.text('This answer covers less than the scope.'),
          findsWidgets,
        );
        expect(
          find.text('The read failed: The host on beta did not answer'),
          findsWidgets,
        );
        expect(
          find.textContaining(
            'could not be refreshed, so it may be out of date',
          ),
          findsWidgets,
        );
        expect(
          find.textContaining('beta · p-beta: Could not be read'),
          findsWidgets,
        );
      },
    );

    testWidgets(
      'a deep link reloads the same place and the global destinations stay '
      'unchanged',
      (tester) async {
        final first = parsePlace('/marshal/alpha/t-1');
        expect(first, const Place.marshal(host: 'alpha', id: 't-1'));
        // Reloading the same address lands on the same place.
        expect(parsePlace('/marshal/alpha/t-1'), first);
        // A draft link reloads its draft with the same host.
        expect(
          parsePlace('/marshal/alpha/new/d-1'),
          Place.marshalDraft('d-1', host: 'alpha'),
        );

        // The navigation keeps the global destinations and selects Marshal.
        // Overview and the Inbox are retired (Studio redesign D4): Now is the
        // start page, and Factory floor stays beside it.
        final nav = shellNavFor(first);
        final labels = [for (final place in nav.fixed) place.label];
        expect(labels, containsAll(['Now', 'Factory floor', 'Pull requests']));
        expect(
          [
            for (final place in nav.fixed)
              if (place.active) place.label,
          ],
          ['Marshal'],
        );
      },
    );

    testWidgets('an unsent draft survives a panel toggle, typed by keyboard', (
      tester,
    ) async {
      final view = ThreadViewState();
      addTearDown(view.dispose);
      final model = ComposerModel.fixture(view: view, host: 'alpha');
      var showing = true;
      late StateSetter setHost;
      await pumpScreen(
        tester,
        StatefulBuilder(
          builder: (context, setState) {
            setHost = setState;
            return Column(
              children: [
                Btn('Panel', onTap: () => setState(() => showing = !showing)),
                if (showing)
                  Expanded(
                    child: ThreadComposer(model: model, view: view),
                  ),
              ],
            );
          },
        ),
      );

      await tester.enterText(find.byType(EditableText), 'unsent message');
      await tester.pump();
      expect(view.draft, 'unsent message');

      // Pointer: hiding and showing the panel keeps the same unsent message.
      await tester.tap(find.text('Panel'));
      await tester.pump();
      expect(find.byType(EditableText), findsNothing);
      await tester.tap(find.text('Panel'));
      await tester.pump();
      expect(find.text('unsent message'), findsOneWidget);
      expect(view.draft, 'unsent message');

      // A rebuild that leaves the panel drawn keeps it too.
      setHost(() {});
      await tester.pump();
      expect(find.text('unsent message'), findsOneWidget);
      expect(view.draft, 'unsent message');
    });
  });

  // ── Journey 2 · review nine proposed drafts ─────────────────────────────

  group('nine-plan proposal', () {
    MarshalProposal proposalOf({bool partialApproval = false}) {
      const needs = <String, List<String>>{
        '01': [],
        '02': [],
        '03': ['01'],
        '04': [],
        '05': ['02', '03', '04'],
        '06': ['05'],
        '07': ['06'],
        '08': ['07'],
        '09': ['08'],
      };
      return MarshalProposal(
        host: 'alpha',
        instance: 'd-a',
        projectId: 'p-a',
        projectRoot: '/home/u/alpha',
        submissionId: 'sub-1',
        title: 'Nine plans',
        steps: [
          for (final entry in needs.entries)
            MarshalProposalStep(
              id: entry.key,
              title: 'Plan ${entry.key}',
              version: 1,
              state: partialApproval && (entry.key == '08' || entry.key == '09')
                  ? 'approved'
                  : 'draft',
              position: int.parse(entry.key),
              priority: const PriorityInfo.normal(),
              needs: entry.value,
            ),
        ],
        externalNeeds: const [],
        cycles: const [],
        blockers: const [],
        partial: false,
        observedAt: shellNow,
      );
    }

    testWidgets(
      'the reviewed set approves its exact ids and versions by keyboard, and '
      'one deselect drops only that step',
      (tester) async {
        final proposal = proposalOf();
        final asked = <MarshalReviewedSet>[];
        await pumpScreen(
          tester,
          ProposalReview(
            proposal: proposal,
            now: shellNow,
            onApprove: asked.add,
          ),
          size: const Size(1280, 2400),
        );

        expect(find.text('Nine plans'), findsOneWidget);
        expect(find.text('9 steps · 9 waiting for approval'), findsOneWidget);
        for (var i = 1; i <= 9; i++) {
          expect(find.text('Plan 0$i'), findsWidgets, reason: 'Plan 0$i');
        }

        // Pointer: one step is chosen away, so the review offers eight.
        await tester.tap(find.text('Selected').first);
        await tester.pump();
        expect(
          find.widgetWithText(Btn, 'Approve the 8 reviewed drafts'),
          findsOneWidget,
        );

        // Keyboard: focus the approval and press Enter. The exact reviewed
        // set — instance, canonical project, ordered ids and versions — is
        // what the approval confirms.
        await pressKey(tester, find.text('Approve the 8 reviewed drafts'));
        expect(asked, hasLength(1));
        final set = asked.single;
        expect(set.instance, 'd-a');
        expect(set.project, 'p-a');
        expect(set.orderedIds, [
          '02',
          '03',
          '04',
          '05',
          '06',
          '07',
          '08',
          '09',
        ]);
        expect(set.versions, {for (final id in set.orderedIds) id: 1});
      },
    );

    testWidgets('a partial approval offers only the stored drafts left', (
      tester,
    ) async {
      final proposal = proposalOf(partialApproval: true);
      final asked = <MarshalReviewedSet>[];
      await pumpScreen(
        tester,
        ProposalReview(proposal: proposal, now: shellNow, onApprove: asked.add),
        size: const Size(1280, 2400),
      );

      expect(
        find.text('9 steps · 7 waiting for approval · 2 approved already'),
        findsOneWidget,
      );
      expect(
        find.widgetWithText(Btn, 'Approve the 7 reviewed drafts'),
        findsOneWidget,
      );
      await tester.tap(
        find.widgetWithText(Btn, 'Approve the 7 reviewed drafts'),
      );
      await tester.pump();
      expect(asked, hasLength(1));
      expect(asked.single.orderedIds, [
        '01',
        '02',
        '03',
        '04',
        '05',
        '06',
        '07',
      ]);
      expect(asked.single.versions, {
        for (final id in asked.single.orderedIds) id: 1,
      });
      // The approved steps are not offered for approval again.
      expect(find.text('Selected'), findsNWidgets(7));
    });
  });

  // ── Journey 3 · inspect a failed check and its worker ──────────────────

  group('blocked PR with worker', () {
    MarshalBlocker blockerOf() => MarshalBlocker(
      itemId: '05',
      instance: 'd-a',
      host: 'alpha',
      projectId: 'p-a',
      projectRoot: '/home/u/alpha',
      title: 'Ship the panel',
      state: MarshalBlockerState.failingCheck,
      head: MarshalBlockerHead.current,
      repo: 'acme/widgets',
      number: 559,
      recordedHeadSha: 'head-1',
      observedHeadSha: 'head-1',
      failingCheck: MarshalBlockerCheck(
        name: 'unit',
        state: PullCheckState.failed,
        logTail: '--- FAIL: TestUnit (0.12s)',
        source: Uri.parse('https://forge.example/acme/widgets/runs/2'),
      ),
      failureTail: '--- FAIL: TestUnit (0.12s)',
      at: now.subtract(const Duration(minutes: 10)),
      ageWords: '10m',
      dependents: const [
        MarshalBlockerDependent(
          id: '06',
          instance: 'd-a',
          projectId: 'p-a',
          title: 'Run the acceptance',
          reason: 'Needs this item to finish',
          readiness: MarshalReadiness.queued,
          waiting: 'need',
        ),
        MarshalBlockerDependent(
          id: '07',
          instance: 'd-a',
          projectId: 'p-a',
          title: 'Update the docs',
          reason: 'Needs this item to finish',
          readiness: MarshalReadiness.queued,
          waiting: 'need',
        ),
      ],
      retry: const MarshalBlockerRetry(
        host: 'alpha',
        projectId: 'p-a',
        projectRoot: '/home/u/alpha',
        itemId: '05',
        itemTitle: 'Ship the panel',
        decisionId: 'decision-1',
        decisionKind: 'exhausted',
        decisionReason: 'The repair rounds are used up',
        effectId: 'effect-1',
        effectWords: 'Starts implementation round 2',
        expectedVersion: 3,
        rounds: 1,
        merges: 0,
        reason: 'Retry from the Studio',
      ),
      pullHost: 'alpha',
    );

    testWidgets(
      'the blocker and its affected work are named, and a retry waits for '
      'confirmation',
      (tester) async {
        var discussed = 0;
        final dependents = <String>[];
        var retries = 0;
        await pumpScreen(
          tester,
          BlockerDetail(
            blocker: blockerOf(),
            onOpenCheck: (_) {},
            onDiscuss: () => discussed++,
            onOpenDependent: (dependent) => dependents.add(dependent.id),
            onRetry: (review) async {
              retries++;
              return const MarshalBlockerResult(
                outcome: MarshalBlockerOutcome.retried,
                words: 'Retry sent to the factory.',
              );
            },
          ),
          size: const Size(1280, 1600),
        );

        // The exact blocker and the work that needs it.
        expect(find.text('Ship the panel'), findsOneWidget);
        expect(find.text('Checks failing: unit'), findsOneWidget);
        expect(find.text('#559'), findsOneWidget);
        expect(find.text('Run the acceptance'), findsOneWidget);
        expect(find.text('Update the docs'), findsOneWidget);
        expect(dependents, isEmpty);

        // Keyboard: Discuss with Marshal opens the conversation without
        // sending anything.
        await pressKey(tester, find.text('Discuss with Marshal'));
        expect(discussed, 1);

        // Review opens the exact decision and effect; nothing is dispatched
        // until the person confirms.
        await tester.tap(find.text('Review retry'));
        await tester.pump();
        expect(retries, 0);
        expect(find.text('Review the item retry'), findsOneWidget);
        expect(find.text('Host: alpha'), findsOneWidget);
        expect(find.text('Decision: exhausted · decision-1'), findsOneWidget);
        expect(
          find.text('Effect: effect-1 · Starts implementation round 2'),
          findsOneWidget,
        );
        await tester.tap(find.text('Confirm retry'));
        await settleIo(tester);
        expect(retries, 1);
        expect(find.text('Retry sent to the factory.'), findsOneWidget);
      },
    );

    testWidgets(
      'the worker transcript is read-only, posts no command, and a worker '
      'drill returns with the same unsent message',
      (tester) async {
        final view = ThreadViewState();
        addTearDown(view.dispose);
        final composer = ComposerModel.fixture(view: view, host: 'alpha');
        final registry = HostRegistry(discovery: () async => []);
        addTearDown(registry.dispose);
        final factory = FactoryStore(registry, now: () => now);
        addTearDown(factory.dispose);
        final opened = <MarshalWorkerRef>[];
        final discussed = <MarshalWorkerRef>[];
        final worker = const MarshalWorkerRef(
          host: 'alpha',
          agentId: 'ag-impl',
          sessionId: 'sess-impl',
          role: 'implementer',
          itemId: '05',
          itemTitle: 'Ship the panel',
          projectRoot: '/home/u/alpha',
          availability: MarshalWorkerAvailability.parked,
          route: 'ollama-cloud/deepseek-v4.1-flash',
          recordedReport:
              'The worker changed the fixture and left the panel ready for '
              'review.',
        );
        var looking = false;
        late StateSetter setHost;
        await pumpScreen(
          tester,
          StatefulBuilder(
            builder: (context, setState) {
              setHost = setState;
              return Column(
                children: [
                  Expanded(
                    child: looking
                        ? SingleChildScrollView(
                            child: SizedBox(
                              height: 900,
                              child: WorkerDetail(
                                worker: worker,
                                factory: factory,
                                now: now,
                                parkedStoreFor: (_) =>
                                    ParkedTranscriptStore.preset(
                                      status: ParkedTranscriptStatus.ready,
                                      snapshot: transcriptSnapshot(),
                                      readAt: now.subtract(
                                        const Duration(minutes: 4),
                                      ),
                                    ),
                                onOpenConversation: opened.add,
                                onDiscuss: discussed.add,
                              ),
                            ),
                          )
                        : ThreadComposer(model: composer, view: view),
                  ),
                  Btn(
                    looking ? 'Back to Marshal' : 'Inspect worker',
                    onTap: () => setState(() => looking = !looking),
                  ),
                ],
              );
            },
          ),
        );

        await tester.enterText(find.byType(EditableText), 'unsent message');
        await tester.pump();
        expect(view.draft, 'unsent message');

        // Opening the worker's read-only transcript posts nothing.
        await tester.tap(find.text('Inspect worker'));
        await settleIo(tester);
        expect(find.text('Implementer · Ship the panel'), findsOneWidget);
        expect(find.text('Parked'), findsAtLeastNWidgets(1));
        expect(find.textContaining('The failing check'), findsOneWidget);
        expect(find.byType(EditableText), findsNothing);
        expect(find.byType(ThreadComposer), findsNothing);
        expect(opened, isEmpty);
        expect(discussed, isEmpty);
        expect(
          factory.hosts.where((host) => factory.isFull(host, '05')),
          isEmpty,
        );

        // Returning to the conversation keeps the same unsent message.
        await tester.tap(find.text('Back to Marshal'));
        await settleIo(tester);
        expect(find.text('unsent message'), findsOneWidget);
        expect(view.draft, 'unsent message');

        // Opening the worker's own conversation or discussing it is the host's
        // callback, not input posted by the drill.
        setHost(() => looking = true);
        await settleIo(tester);
        await tester.tap(find.text('Open full conversation'));
        await tester.pump();
        expect(opened, hasLength(1));
        expect(opened.single.key, worker.key);
        await tester.tap(find.text('Discuss with Marshal'));
        await tester.pump();
        expect(discussed, hasLength(1));
        expect(discussed.single.key, worker.key);
      },
    );

    testWidgets('an offline owner keeps the last transcript, marked stale', (
      tester,
    ) async {
      const worker = MarshalWorkerRef(
        host: 'alpha',
        agentId: 'ag-impl',
        sessionId: 'sess-impl',
        role: 'implementer',
        itemId: '05',
        itemTitle: 'Ship the panel',
        projectRoot: '/home/u/alpha',
        availability: MarshalWorkerAvailability.lost,
        route: 'ollama-cloud/deepseek-v4.1-flash',
        recordedReport:
            'The worker changed the fixture and left the panel ready for '
            'review.',
        unreachableHost: 'beta',
      );
      await pumpScreen(
        tester,
        SingleChildScrollView(
          child: SizedBox(
            height: 900,
            child: WorkerDetail(
              worker: worker,
              now: now,
              parkedStoreFor: (_) => ParkedTranscriptStore.preset(
                status: ParkedTranscriptStatus.ready,
                snapshot: transcriptSnapshot(),
                readAt: now.subtract(const Duration(minutes: 4)),
              ),
            ),
          ),
        ),
        size: const Size(1280, 1600),
      );
      await settleIo(tester);

      // The offline owner's last stored transcript is still readable and says
      // its host could not be reached.
      expect(find.text('Host unreachable'), findsAtLeastNWidgets(1));
      expect(
        find.textContaining('The failing check is on the recorded head.'),
        findsOneWidget,
      );
      expect(find.byType(EditableText), findsNothing);
    });
  });

  // ── Journey 4 · start or resume a scoped conversation ──────────────────

  group('empty entry', () {
    testWidgets(
      'a starter opens a draft with the text and dispatches nothing, and a '
      'stopped conversation stays listed',
      (tester) async {
        final opened = <Place>[];
        final model = MarshalModel.seeded(
          host: 'alpha',
          tasks: [
            MarshalTask(
              id: 't-old',
              sessionId: 'coord-old',
              title: 'Earlier conversation',
              state: MarshalTaskState.stopped,
              updatedAt: now.subtract(const Duration(hours: 1)),
            ),
          ],
          now: () => now,
        );
        addTearDown(model.dispose);
        await pumpScreen(
          tester,
          MarshalEntryView(
            model: model,
            host: 'alpha',
            now: now,
            empty: true,
            onOpen: opened.add,
            onRetry: () {},
          ),
        );

        expect(find.text('What should we work on?'), findsOneWidget);
        expect(find.text('Earlier conversation'), findsOneWidget);
        expect(find.text('Stopped'), findsOneWidget);

        // Choosing a starter opens a draft, prefilled with editable text:
        // nothing is dispatched.
        await tester.tap(find.text('Proposal'));
        await tester.pump();
        expect(opened, hasLength(1));
        final place = opened.single;
        expect(place.kind, PlaceKind.marshal);
        expect(place.host, 'alpha');
        expect(place.draft, isNotNull);
        final key = MarshalModel.viewKeyForDraft(place.draft!);
        expect(
          model.viewFor(key).draft,
          contains('Propose what we should do next'),
        );

        // New always reaches a blank draft.
        opened.clear();
        await tester.tap(find.text('New conversation'));
        await tester.pump();
        expect(opened, hasLength(1));
        expect(opened.single.draft, isNotNull);
        expect(opened.single.draft, isNot(place.draft));
        expect(
          model
              .viewFor(MarshalModel.viewKeyForDraft(opened.single.draft!))
              .draft,
          isEmpty,
        );
      },
    );
  });

  // ── A recovered panel focus ────────────────────────────────────────────

  testWidgets('a panel row returns focus when the panel comes back', (
    tester,
  ) async {
    final focus = ActivityFocus();
    addTearDown(focus.dispose);
    final opened = <Place>[];
    final history = MarshalActivityHistory(
      rows: [
        MarshalActivity(
          id: 's-1',
          origin: MarshalActivityOrigin.assignment,
          kind: 'running',
          text: 'Assignment to Alpha is running',
          at: now.subtract(const Duration(minutes: 3)),
          ageWords: '3m',
          host: 'alpha',
          instance: 'd-a',
          place: const Place(PlaceKind.thread, host: 'alpha', id: 'th-1'),
        ),
      ],
      partial: false,
      limited: false,
      cachedOnly: false,
      missingAges: false,
      observedAt: now,
    );
    var showing = true;
    late StateSetter setHost;
    await pumpScreen(
      tester,
      StatefulBuilder(
        builder: (context, setState) {
          setHost = setState;
          if (!showing) return const SizedBox();
          return ActivityPanel(
            history: history,
            host: 'alpha',
            now: now,
            focus: focus,
            onOpen: (place) {
              opened.add(place);
              setState(() => showing = false);
            },
          );
        },
      ),
      size: const Size(1280, 1600),
    );

    await tester.tap(find.text('Assignment to Alpha is running'));
    await tester.pump();
    expect(opened, [const Place(PlaceKind.thread, host: 'alpha', id: 'th-1')]);
    // The place change disposed the panel while the row was still pending.
    expect(focus.pending, 's-1');

    // Coming back with the same focus returns focus to the initiating row.
    setHost(() => showing = true);
    await tester.pump();
    await tester.pump();
    expect(FocusManager.instance.primaryFocus?.debugLabel, 'activity s-1');
  });
}
