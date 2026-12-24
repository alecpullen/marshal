import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/parked_transcript_store.dart';
import 'package:marshal_app/src/model/thread_view_state.dart' show Density;
import 'package:marshal_app/src/ui/floor/parked_transcript_body.dart';
import 'package:marshal_app/src/ui/inspector/session_overview.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../support/kit.dart';

/// A parked worker's transcript draws the same overview, plan and transcript
/// a live worker shows, from the retained stack in historical mode (design
/// D5): recorded tasks, reports and timings stay readable, and nothing a
/// person could steer, stop, or drill into is offered.
void main() {
  final now = DateTime.utc(2026, 12, 20, 12);

  /// The retained stack: the turn with its recorded words, the band holding
  /// [tasks] and [children], and whatever [extra] rows the stack holds.
  StackSnapshot recorded({
    List<WireTask>? tasks,
    int done = 0,
    int total = 0,
    List<WireChildSummary>? children,
    List<WireBandEntity>? entities,
    List<WireNode> extra = const <WireNode>[],
  }) => StackSnapshot(
    sessionID: 'sess-impl',
    rev: 1,
    roots: const ['turn:1'],
    nodes: [
      WireNode(
        id: 'turn:1',
        kind: 'turn',
        children: ['msg:1', 'band', for (final node in extra) node.id],
      ),
      const WireNode(
        id: 'msg:1',
        kind: 'message',
        parent: 'turn:1',
        message: WireMessage(
          role: 'agent',
          content: 'The worker’s last words.',
        ),
      ),
      WireNode(
        id: 'band',
        kind: 'band',
        band: WireBand(
          done: done,
          total: total,
          tasks: tasks,
          children: children,
          entities: entities,
        ),
      ),
      ...extra,
    ],
  );

  ParkedTranscriptStore held(StackSnapshot snapshot) =>
      ParkedTranscriptStore.preset(
        status: ParkedTranscriptStatus.ready,
        snapshot: snapshot,
        readAt: DateTime.utc(2026, 12, 20, 11, 40),
      );

  Future<void> openDetails(WidgetTester tester) async {
    await tester.tap(find.byTooltip('Details'));
    await tester.pump();
    await tester.pump(const Duration(seconds: 1));
  }

  /// Pumps the parked page and opens its details, where the recorded plan,
  /// subagents and session facts stand.
  Future<void> pumpParked(
    WidgetTester tester,
    ParkedTranscriptStore store,
  ) async {
    await pumpKit(
      tester,
      SizedBox(
        height: 860,
        child: ParkedTranscriptBody(
          store: store,
          density: Density.reading,
          now: now,
          host: 'studio-box',
          live: () => const SizedBox.shrink(),
        ),
      ),
      width: 900,
      height: 900,
    );
    // A read that answered nothing has no details to open.
    if (find.byTooltip('Details').evaluate().isEmpty) return;
    await openDetails(tester);
  }

  testWidgets('the transcript comes first, with details a press away', (
    tester,
  ) async {
    await pumpKit(
      tester,
      SizedBox(
        height: 860,
        child: ParkedTranscriptBody(
          store: held(recorded()),
          density: Density.reading,
          now: now,
          host: 'studio-box',
          live: () => const SizedBox.shrink(),
        ),
      ),
      width: 900,
      height: 900,
    );
    expect(find.text('Subagents'), findsNothing);
    expect(
      tester.getTopLeft(find.textContaining('last words')).dy,
      lessThan(300),
    );
    await openDetails(tester);
    expect(find.byType(SessionOverviewPanel), findsOneWidget);
    expect(find.text('Subagents'), findsNothing);
  });

  testWidgets('a completed list reopens folded and expands to its timings', (
    tester,
  ) async {
    final store = held(
      recorded(
        tasks: const [
          WireTask(
            id: 't1',
            content: 'Read the callers',
            status: 'completed',
            workMs: 2500,
          ),
          WireTask(
            id: 't2',
            content: 'Fix the caller',
            status: 'completed',
            workMs: 400,
          ),
          WireTask(
            id: 't3',
            content: 'Write the tests',
            status: 'completed',
            workMs: 1500,
          ),
        ],
        done: 3,
        total: 3,
      ),
    );
    await pumpParked(tester, store);

    // The plan is drawn in the recorded stack's words, with the completed
    // count and its segmented progress.
    expect(find.text('Work plan'), findsOneWidget);
    expect(find.text('3 of 3 done'), findsOneWidget);
    expect(find.byType(Segments), findsOneWidget);
    // A fully completed list folds to one expandable summary: no row and no
    // timing is drawn until the person opens it.
    expect(find.text('Read the callers'), findsNothing);
    expect(find.text('2.5s'), findsNothing);
    final viewAll = find.widgetWithText(Btn, 'View all 3 steps');
    expect(viewAll, findsOneWidget);

    await tester.tap(viewAll);
    await tester.pump();

    // Reopening it shows the final tasks and the timings they recorded.
    expect(find.text('Read the callers'), findsOneWidget);
    expect(find.text('Fix the caller'), findsOneWidget);
    expect(find.text('Write the tests'), findsOneWidget);
    expect(find.text('2.5s'), findsOneWidget);
    expect(find.text('1.5s'), findsOneWidget);
    expect(find.widgetWithText(Btn, 'Show fewer steps'), findsOneWidget);
    // The recorded words are under it, and the snapshot is marked not live.
    expect(find.text('The worker’s last words.'), findsOneWidget);
    expect(find.text('Parked · not live'), findsOneWidget);
    expect(tester.takeException(), isNull);
    store.dispose();
  });

  testWidgets('unfinished work stays readable in historical mode', (
    tester,
  ) async {
    final store = held(
      recorded(
        tasks: [
          for (var i = 1; i <= 9; i++)
            WireTask(
              id: 't$i',
              content: 'Step $i',
              status: i <= 7
                  ? 'completed'
                  : i == 8
                  ? 'in_progress'
                  : 'pending',
              workMs: i == 8 ? 900 : null,
            ),
        ],
        done: 7,
        total: 9,
      ),
    );
    await pumpParked(tester, store);

    expect(find.text('7 of 9 done'), findsOneWidget);
    // An unfinished list opens in its compact four-row window around the
    // step that was in progress, with the recorded words under it.
    expect(find.text('Step 6'), findsOneWidget);
    expect(find.text('Step 7'), findsOneWidget);
    expect(find.text('Step 8'), findsOneWidget);
    expect(find.text('Step 9'), findsOneWidget);
    expect(find.text('Step 5'), findsNothing);
    expect(find.text('In progress'), findsOneWidget);
    // A recorded timing belongs to the expanded view: the window offers every
    // step, and reopening it shows the timing the step recorded.
    expect(find.text('900ms'), findsNothing);
    final viewAll = find.widgetWithText(Btn, 'View all 9 steps');
    expect(viewAll, findsOneWidget);

    await tester.tap(viewAll);
    await tester.pump();

    expect(find.text('Step 1'), findsOneWidget);
    expect(find.text('Step 9'), findsOneWidget);
    expect(find.text('In progress'), findsOneWidget);
    expect(find.text('900ms'), findsOneWidget);
    expect(find.widgetWithText(Btn, 'Show fewer steps'), findsOneWidget);
    store.dispose();
  });

  testWidgets('a pre-band snapshot hides the plan and invents no rows', (
    tester,
  ) async {
    final store = held(
      const StackSnapshot(
        sessionID: 'sess-impl',
        rev: 1,
        roots: ['turn:1'],
        nodes: [
          WireNode(id: 'turn:1', kind: 'turn', children: ['msg:1']),
          WireNode(
            id: 'msg:1',
            kind: 'message',
            parent: 'turn:1',
            message: WireMessage(
              role: 'agent',
              content: 'The worker’s last words.',
            ),
          ),
        ],
      ),
    );
    await pumpParked(tester, store);

    // The snapshot holds no band: no plan is invented for it.
    expect(find.text('Work plan'), findsNothing);
    expect(find.textContaining('done'), findsNothing);
    expect(find.byType(Segments), findsNothing);
    // Its transcript and the Session facts are still drawn.
    expect(find.text('The worker’s last words.'), findsOneWidget);
    expect(find.text('Subagents'), findsNothing);
    expect(find.text('Details'), findsOneWidget);
    expect(find.text('Transcript'), findsOneWidget);
    expect(find.text('Parked'), findsOneWidget);
    store.dispose();
  });

  testWidgets('a lost drill keeps its report and offers no action', (
    tester,
  ) async {
    final store = held(
      recorded(
        children: const [
          WireChildSummary(
            id: 7,
            status: 'done',
            label: 'Scout',
            drillable: false,
          ),
        ],
        extra: const [
          WireNode(
            id: 'tool:7',
            kind: 'tool',
            completion: WireCompletion(
              source: 'subagent',
              id: 'c-7',
              subagentID: 7,
              label: 'Scout',
              outcome: 'done',
              durationMs: 2000,
              report: 'Found two callers.',
            ),
          ),
        ],
      ),
    );
    await pumpParked(tester, store);

    // The retained report and recorded timing are drawn, and the child keeps
    // its own id.
    expect(find.text('Scout'), findsOneWidget);
    expect(find.text('#7'), findsOneWidget);
    expect(find.text('Done'), findsOneWidget);
    expect(find.text('Found two callers.'), findsOneWidget);
    expect(find.text('2s'), findsOneWidget);
    // The child row offers no drill: nothing a person could open, steer or
    // stop is drawn.
    final row = tester.widget<Surface>(
      find.ancestor(of: find.text('Scout'), matching: find.byType(Surface)),
    );
    expect(row.onTap, isNull);
    expect(find.textContaining('Steer'), findsNothing);
    expect(find.textContaining('Stop'), findsNothing);
    await tester.tap(find.text('Scout'), warnIfMissed: false);
    await tester.pump();
    expect(tester.takeException(), isNull);
    store.dispose();
  });

  testWidgets('no elapsed clock runs on a parked overview', (tester) async {
    final store = held(
      recorded(
        children: const [
          WireChildSummary(
            id: 7,
            status: 'running',
            label: 'Scout',
            headline: 'Reading the callers',
            drillable: true,
          ),
        ],
        entities: const [
          WireBandEntity(
            ref: 'sub:7',
            label: '#7 Scout',
            detail: 'file.read',
            startedAt: 1000,
          ),
        ],
      ),
    );
    await pumpParked(tester, store);

    // The last observed running state is shown as historical, never as work
    // running now, and no clock derives an elapsed time for it.
    expect(find.text('unknown'), findsOneWidget);
    expect(find.text('0 running'), findsOneWidget);
    expect(find.text('Reading the callers'), findsOneWidget);
    expect(find.byType(Dot), findsWidgets);

    await tester.pump(const Duration(seconds: 5));

    expect(
      find.textContaining('5s'),
      findsNothing,
      reason: 'a detached snapshot never ticks',
    );
    expect(find.text('unknown'), findsOneWidget);
    expect(tester.takeException(), isNull);
    store.dispose();
  });

  testWidgets('opening the overview reads once and starts nothing', (
    tester,
  ) async {
    var reads = 0;
    final store = ParkedTranscriptStore(() async {
      reads++;
      return FactoryWorkerTranscript(
        agentID: 'ag-impl',
        state: 'parked',
        stack: recorded(
          tasks: const [
            WireTask(
              id: 't1',
              content: 'Read the callers',
              status: 'in_progress',
              ref: 'beat:1',
            ),
          ],
          done: 0,
          total: 1,
          children: const [
            WireChildSummary(
              id: 7,
              status: 'done',
              label: 'Scout',
              drillable: true,
            ),
          ],
          extra: const [WireNode(id: 'beat:1', kind: 'tool')],
        ),
        readAt: '2026-12-20T11:40:00Z',
      );
    });
    await pumpParked(tester, store);
    await tester.pump(const Duration(seconds: 1));
    await openDetails(tester);

    expect(reads, 1, reason: 'one read of the stored transcript');
    expect(find.text('Read the callers'), findsOneWidget);
    // No composer, no steer and no stop is drawn anywhere in the body.
    expect(find.textContaining('Steer'), findsNothing);
    expect(find.textContaining('Stop'), findsNothing);
    expect(
      find.widgetWithText(Btn, 'Send'),
      findsNothing,
      reason: 'a read-only surface needs no composer',
    );
    // The child row is a fact: opening it subscribes to nothing.
    final row = tester.widget<Surface>(
      find.ancestor(of: find.text('Scout'), matching: find.byType(Surface)),
    );
    expect(row.onTap, isNull);
    await tester.tap(find.text('Scout'), warnIfMissed: false);
    await tester.pump();
    expect(reads, 1);
    // A step link moves this transcript's cursor over a recorded beat, and
    // reads nothing: the parked viewer opens no child stream.
    await tester.tap(find.text('Read the callers'), warnIfMissed: false);
    await tester.pump();
    await tester.pump(const Duration(seconds: 1));
    expect(reads, 1);
    store.dispose();
  });

  testWidgets('missing, unauthorized and unreadable states keep their words', (
    tester,
  ) async {
    // A worker the bridge no longer knows: nothing is read and nothing is
    // invented.
    final missing = ParkedTranscriptStore(
      () async => throw BridgeFailure(404, 'no factory worker'),
    );
    await missing.load();
    await pumpParked(tester, missing);
    expect(find.text('The saved transcript is not available'), findsOneWidget);
    expect(find.textContaining('does not know this worker'), findsOneWidget);
    expect(find.text('Work plan'), findsNothing);
    expect(missing.overview, isNull);
    missing.dispose();

    // The operator's proxy refused the read: no retry is offered.
    final refused = ParkedTranscriptStore(() async => throw Unauthorized());
    await refused.load();
    await pumpParked(tester, refused);
    expect(find.text('studio-box is signed out'), findsOneWidget);
    expect(find.text('Reload the page to sign in again.'), findsOneWidget);
    expect(find.text('Try again'), findsNothing);
    expect(refused.overview, isNull);
    refused.dispose();

    // The bridge answered that it has no stored transcript to give: its own
    // words say why, under the transcript it cannot show.
    final unreadable = ParkedTranscriptStore(
      () async => const FactoryWorkerTranscript(
        agentID: 'ag-impl',
        state: 'unavailable',
        reason: 'The worker ran in a container.',
      ),
    );
    await unreadable.load();
    await pumpParked(tester, unreadable);
    expect(find.text('The saved transcript is not available'), findsOneWidget);
    expect(
      find.textContaining('The worker ran in a container.'),
      findsOneWidget,
    );
    expect(find.text('Work plan'), findsNothing);
    expect(unreadable.overview, isNull);
    unreadable.dispose();
    expect(tester.takeException(), isNull);
  });
}
