import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_ref.dart' as model;
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/thread/thread_screen.dart';

/// Deleting a conversation (agent control, decision 5): it is for an idle one,
/// the confirmation says the history cannot be recovered, and an agent with a
/// worktree is told its branch and worktree stay.
void main() {
  model.ThreadRef thread({
    model.ThreadStatus status = model.ThreadStatus.ready,
  }) => model.ThreadRef(
    host: 'local',
    id: 'a-1',
    project: '/home/u/marshal',
    title: 'Clean up the fixtures',
    kind: model.ThreadKind.agent,
    status: status,
    headline: 'Removing the fixtures nobody reads',
    lastActive: DateTime.utc(2026, 11, 17, 4, 10),
  );

  StackSnapshot snapshot() => const StackSnapshot(
    sessionID: 'a-1',
    rev: 1,
    roots: ['step:1'],
    nodes: [
      WireNode(
        id: 'step:1',
        kind: 'step',
        step: WireStep(headline: 'Mapped the fixtures', startedAt: 1000),
      ),
    ],
  );

  Future<void> pump(
    WidgetTester tester, {
    required model.ThreadRef threadRef,
    required Future<void> Function() onDelete,
    String? branch,
  }) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: ThreadScreen(
          thread: threadRef,
          store: StackStore.seeded(snapshot()),
          view: ThreadViewState(),
          branch: branch,
          onDelete: onDelete,
        ),
      ),
    );
    await tester.pump();
  }

  Future<void> openMenu(WidgetTester tester) async {
    await tester.tap(find.byTooltip('More actions'));
    // The transcript's rows animate, so the tree never settles: fixed pumps
    // let the menu open.
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));
  }

  testWidgets('delete is disabled while a turn runs', (tester) async {
    var deleted = 0;
    await pump(
      tester,
      threadRef: thread(status: model.ThreadStatus.running),
      onDelete: () async => deleted++,
    );

    await openMenu(tester);

    // The item names what to do first, and taking it does nothing.
    expect(find.text('Stop the turn first'), findsOneWidget);
    await tester.tap(find.text('Delete conversation'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));

    expect(deleted, 0);
  });

  testWidgets('delete confirms, then leaves for the project', (tester) async {
    var deleted = 0;
    await pump(
      tester,
      threadRef: thread(),
      onDelete: () async => deleted++,
    );

    await openMenu(tester);
    await tester.tap(find.text('Delete conversation'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));

    // The confirmation says the history is gone for good.
    expect(
      find.text(
        'The conversation’s history is removed from this project and cannot '
        'be recovered.',
      ),
      findsOneWidget,
    );
    expect(deleted, 0);

    await tester.tap(find.widgetWithText(Btn, 'Delete conversation').last);
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));

    expect(deleted, 1);
  });

  testWidgets('a worktree agent is told its branch stays', (tester) async {
    await pump(
      tester,
      threadRef: thread(),
      branch: 'factory/item-8',
      onDelete: () async {},
    );

    await openMenu(tester);
    await tester.tap(find.text('Delete conversation'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));

    expect(
      find.text(
        'Its branch and worktree are left as they are. Use Discard to remove '
        'them.',
      ),
      findsOneWidget,
    );
  });
}
