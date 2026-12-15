import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_ref.dart' as model;
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/thread/thread_screen.dart';

/// A person's hold on an agent (agent control, decision 6): the header offers
/// Hold or Resume from what the bridge reports, and the thread says who holds
/// it — the person, the terminal they type in, or both.
void main() {
  model.ThreadRef thread() => model.ThreadRef(
    host: 'local',
    id: 'a-1',
    project: '/home/u/marshal',
    title: 'Clean up the fixtures',
    kind: model.ThreadKind.agent,
    status: model.ThreadStatus.ready,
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
    required bool held,
    required String holdBy,
    Future<void> Function(bool on)? onHold,
  }) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: ThreadScreen(
          thread: thread(),
          store: StackStore.seeded(snapshot()),
          view: ThreadViewState(),
          held: held,
          holdBy: holdBy,
          onHold: onHold,
        ),
      ),
    );
    await tester.pump();
  }

  Future<void> openMenu(WidgetTester tester) async {
    await tester.tap(find.byTooltip('More actions'));
    // The transcript's rows animate, so the tree never settles.
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));
  }

  testWidgets('hold then resume, from the words the bridge reports', (
    tester,
  ) async {
    final holds = <bool>[];
    await pump(
      tester,
      held: false,
      holdBy: '',
      onHold: (on) async => holds.add(on),
    );

    await openMenu(tester);
    expect(find.text('Hold'), findsOneWidget);
    await tester.tap(find.text('Hold'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));
    expect(holds, [true]);

    // The bridge's delta says the person holds it: the same item now resumes.
    await pump(
      tester,
      held: true,
      holdBy: 'person',
      onHold: (on) async => holds.add(on),
    );
    await openMenu(tester);
    expect(find.text('Resume'), findsOneWidget);
    await tester.tap(find.text('Resume'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));
    expect(holds, [true, false]);

    // And the thread says who holds it while it is held.
    await pump(tester, held: true, holdBy: 'person');
    expect(find.text('Held by you'), findsOneWidget);
  });

  testWidgets('a terminal hold is named', (tester) async {
    final holds = <bool>[];
    await pump(
      tester,
      held: true,
      holdBy: 'terminal',
      onHold: (on) async => holds.add(on),
    );

    expect(find.text('Held while you type in its terminal'), findsOneWidget);
    // It is not the person's hold, so the header still offers Hold rather than
    // Resume: resuming a terminal's hold is not this control's to do.
    await openMenu(tester);
    expect(find.text('Hold'), findsOneWidget);
    expect(find.text('Resume'), findsNothing);

    // And pressing it takes the person's hold: the value follows the label,
    // not the combined hold, or the person could never hold an agent a
    // terminal is already holding.
    await tester.tap(find.text('Hold'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));
    expect(holds, [true]);
  });

  testWidgets('both holders are named', (tester) async {
    await pump(tester, held: true, holdBy: 'person,terminal');

    expect(
      find.text('Held by you, and while you type in its terminal'),
      findsOneWidget,
    );
  });

  testWidgets('an agent that cannot be held says so', (tester) async {
    // The bridge answers 501 "This agent cannot be held.": the person reads
    // the bridge's own words under the header rather than seeing nothing.
    await pump(
      tester,
      held: false,
      holdBy: '',
      onHold: (on) async =>
          throw BridgeFailure(501, 'This agent cannot be held.'),
    );

    await openMenu(tester);
    await tester.tap(find.text('Hold'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));

    expect(find.text('This agent cannot be held.'), findsOneWidget);
  });

  testWidgets('an agent with no hold route draws no hold item', (tester) async {
    // No `onHold`: the header draws no hold item at all, rather than one that
    // would be refused.
    await pump(tester, held: false, holdBy: '');

    // With no hold action and nothing else to do, the header draws no menu at
    // all.
    expect(find.byTooltip('More actions'), findsNothing);
  });
}
