import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/session_overview.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/tui_command.dart';
import 'package:marshal_app/src/ui/floor/transcript_modal.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../support/kit.dart';

void main() {
  final now = DateTime.utc(2026, 12, 20, 12);

  /// The retained stack of a worker: the turn, its recorded words and the band
  /// the bridge reported as [statuses] and [contents] say.
  StackSnapshot planSnapshot({
    required List<String> contents,
    List<String>? statuses,
    List<int?>? workMs,
  }) {
    final tasks = [
      for (var i = 0; i < contents.length; i++)
        WireTask(
          id: 't${i + 1}',
          content: contents[i],
          status: statuses == null ? 'pending' : statuses[i],
          workMs: i < (workMs?.length ?? 0) ? workMs![i] : null,
        ),
    ];
    return StackSnapshot(
      sessionID: 'sess-impl',
      rev: 1,
      roots: const ['turn:1'],
      nodes: [
        const WireNode(id: 'turn:1', kind: 'turn', children: ['msg:1', 'band']),
        const WireNode(
          id: 'msg:1',
          kind: 'message',
          parent: 'turn:1',
          message: WireMessage(role: 'agent', content: 'The worker’s words.'),
        ),
        WireNode(
          id: 'band',
          kind: 'band',
          band: WireBand(
            done: tasks.where((task) => task.status == 'completed').length,
            total: tasks.length,
            tasks: tasks,
          ),
        ),
      ],
    );
  }

  Future<void> openModal(
    WidgetTester tester, {
    double width = 1440,
    double height = 900,
    Status status = Status.running,
    String title = 'Implementer · Factory floor DAG',
    String subtitle = 'studio-box · Running step 3',
    TuiAttach attach = const TuiAttach(
      command: 'marshal attach ag-impl --host studio-box',
      scope: TuiAttachScope.matchingProfile,
      host: 'studio-box',
    ),
    VoidCallback? onCopyTui,
    VoidCallback? onOpenFullPage,
    VoidCallback? onClose,
    Widget? composer,
    Widget? body,
  }) async {
    await pumpKit(
      tester,
      Builder(
        builder: (context) => Btn(
          'Open modal',
          onTap: () => Sheet.show<void>(
            context,
            buildTranscriptModalSheet(
              title: title,
              subtitle: subtitle,
              status: status,
              attach: attach,
              onCopyTui: onCopyTui ?? () {},
              transcript:
                  body ??
                  ListView.builder(
                    itemCount: 20,
                    itemBuilder: (_, i) => Text('Transcript line $i'),
                  ),
              composer: composer,
              onOpenFullPage: onOpenFullPage,
              onClose: onClose ?? () => Navigator.of(context).maybePop(),
            ),
          ),
        ),
      ),
      width: width,
      height: height,
    );
    await tester.tap(find.text('Open modal'));
    await tester.pump();
  }

  testWidgets(
    'renders title, status bar, RunningBar, transcript, and composer',
    (tester) async {
      await openModal(tester, composer: const Text('Composer stub'));

      expect(find.byType(Sheet), findsOneWidget);
      expect(
        tester.widget<Sheet>(find.byType(Sheet)).maxWidth,
        Layout.pageList,
      );
      expect(find.text('Implementer · Factory floor DAG'), findsOneWidget);
      expect(find.text('studio-box · Running step 3'), findsOneWidget);
      expect(find.byType(Dot), findsOneWidget);
      expect(find.byType(RunningBar), findsOneWidget);
      expect(find.text('Transcript line 0'), findsOneWidget);
      expect(find.text('Composer stub'), findsOneWidget);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets('omits RunningBar when status is not running', (tester) async {
    await openModal(tester, status: Status.ready);

    expect(find.byType(Dot), findsOneWidget);
    expect(find.byType(RunningBar), findsNothing);
  });

  testWidgets('TuiAttachBtn invokes onCopyTui and shows Copied for 2s', (
    tester,
  ) async {
    var copies = 0;
    await openModal(tester, onCopyTui: () => copies++);

    expect(find.byType(TuiAttachBtn), findsOneWidget);
    expect(find.text('Copy TUI cmd'), findsOneWidget);

    await tester.tap(find.byType(TuiAttachBtn));
    await tester.pump();

    expect(copies, 1);
    expect(find.text('Copied'), findsOneWidget);
    expect(find.text('Copy TUI cmd'), findsNothing);

    await tester.pump(const Duration(seconds: 2));
    expect(find.text('Copy TUI cmd'), findsOneWidget);
    expect(find.text('Copied'), findsNothing);
  });

  testWidgets('Open full page and Close callbacks fire', (tester) async {
    var fullPageOpens = 0;
    var closes = 0;
    await openModal(
      tester,
      onOpenFullPage: () => fullPageOpens++,
      onClose: () => closes++,
    );

    await tester.tap(find.widgetWithText(Btn, 'Open full page'));
    await tester.pump();
    expect(fullPageOpens, 1);

    await tester.tap(find.widgetWithText(Btn, 'Close'));
    await tester.pump();
    expect(closes, 1);
  });

  for (final width in [390.0, 1440.0]) {
    testWidgets('zero overflow at ${width.toInt()}px', (tester) async {
      await openModal(
        tester,
        width: width,
        height: 900,
        composer: const Text('Composer stub'),
        onOpenFullPage: () {},
      );

      expect(find.byType(Sheet), findsOneWidget);
      expect(tester.takeException(), isNull);
    });
  }

  testWidgets('a read-only modal draws no input control', (tester) async {
    await openModal(tester);

    expect(find.byType(Sheet), findsOneWidget);
    expect(find.text('Transcript line 0'), findsOneWidget);
    expect(find.byType(EditableText), findsNothing);
    expect(find.text('Composer stub'), findsNothing);
    expect(tester.takeException(), isNull);
  });

  testWidgets('the shared plan draws its compact window above the transcript', (
    tester,
  ) async {
    final store = StackStore.seeded(
      planSnapshot(
        contents: [for (var i = 1; i <= 9; i++) 'Step $i'],
        statuses: [
          for (var i = 1; i <= 9; i++)
            i <= 7
                ? 'completed'
                : i == 8
                ? 'in_progress'
                : 'pending',
        ],
        workMs: [for (var i = 1; i <= 9; i++) 1000],
      ),
    );
    addTearDown(store.dispose);
    await openModal(
      tester,
      composer: const Text('Composer stub'),
      body: TranscriptBody(
        overview: SessionOverview.fromStack(store),
        now: now,
        transcript: ListView.builder(
          itemCount: 20,
          itemBuilder: (_, i) => Text('Transcript line $i'),
        ),
        composer: const Text('Composer stub'),
      ),
    );

    expect(find.text('WORK PLAN'), findsOneWidget);
    expect(find.text('7 of 9 done'), findsOneWidget);
    expect(find.byType(Segments), findsOneWidget);
    // The four-row window around the active step, and the way to all nine.
    expect(find.text('Step 6'), findsOneWidget);
    expect(find.text('Step 7'), findsOneWidget);
    expect(find.text('Step 8'), findsOneWidget);
    expect(find.text('Step 9'), findsOneWidget);
    expect(find.text('Step 5'), findsNothing);
    expect(find.text('Step 1'), findsNothing);
    expect(find.text('In progress'), findsOneWidget);
    expect(find.widgetWithText(Btn, 'View all 9 steps'), findsOneWidget);
    // The transcript and its composer stay under the plan, and the modal's
    // own title and actions are kept.
    expect(find.text('Transcript line 0'), findsOneWidget);
    expect(find.text('Implementer · Factory floor DAG'), findsOneWidget);
    expect(find.widgetWithText(Btn, 'Close'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets('a completed plan keeps its timings behind its summary', (
    tester,
  ) async {
    final store = StackStore.seeded(
      planSnapshot(
        contents: const ['Read the callers', 'Fix the caller', 'Write tests'],
        statuses: const ['completed', 'completed', 'completed'],
        workMs: const [2500, 400, 1500],
      ),
    );
    addTearDown(store.dispose);
    await openModal(
      tester,
      composer: const Text('Composer stub'),
      body: TranscriptBody(
        overview: SessionOverview.fromStack(store),
        now: now,
        transcript: ListView.builder(
          itemCount: 20,
          itemBuilder: (_, i) => Text('Transcript line $i'),
        ),
        composer: const Text('Composer stub'),
      ),
    );

    expect(find.text('3 of 3 done'), findsOneWidget);
    // A completed list folds to its summary: no row and no timing is drawn
    // until the person opens it.
    expect(find.text('Read the callers'), findsNothing);
    expect(find.text('2.5s'), findsNothing);
    final viewAll = find.widgetWithText(Btn, 'View all 3 steps');
    expect(viewAll, findsOneWidget);

    await tester.tap(viewAll);
    await tester.pump();

    // Reopening it draws the recorded timings.
    expect(find.text('Read the callers'), findsOneWidget);
    expect(find.text('2.5s'), findsOneWidget);
    expect(find.widgetWithText(Btn, 'Show fewer steps'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  for (final width in [390.0, 1440.0]) {
    testWidgets('zero overflow with the overview at ${width.toInt()}px', (
      tester,
    ) async {
      final store = StackStore.seeded(
        planSnapshot(
          contents: [for (var i = 1; i <= 9; i++) 'Step $i'],
          statuses: [
            for (var i = 1; i <= 9; i++)
              i <= 7
                  ? 'completed'
                  : i == 8
                  ? 'in_progress'
                  : 'pending',
          ],
        ),
      );
      addTearDown(store.dispose);
      await openModal(
        tester,
        width: width,
        height: 900,
        composer: const Text('Composer stub'),
        onOpenFullPage: () {},
        body: TranscriptBody(
          overview: SessionOverview.fromStack(store),
          now: now,
          transcript: ListView.builder(
            itemCount: 20,
            itemBuilder: (_, i) => Text('Transcript line $i'),
          ),
          composer: const Text('Composer stub'),
        ),
      );

      expect(find.byType(Sheet), findsOneWidget);
      expect(find.text('WORK PLAN'), findsOneWidget);
      expect(tester.takeException(), isNull);
    });
  }
}
