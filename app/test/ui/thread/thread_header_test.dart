import 'package:flutter/rendering.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/thread_ref.dart' as model;
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/thread/thread_header.dart';

/// The header names the project as the sidebar does, with the root in the
/// tooltip where a long path stays readable (design-system.md §8, §11); its
/// headline is the live work, so it is not drawn while the thread waits on a
/// person — the ask in the conversation is where that question is read.
void main() {
  model.ThreadRef thread({
    model.ThreadStatus status = model.ThreadStatus.running,
    String headline = 'Removing the fixtures nobody reads',
    String title = 'Clean up the fixtures',
    String? agent,
    bool planning = false,
  }) => model.ThreadRef(
    host: 'local',
    id: 'a-1',
    project: '/home/u/marshal',
    title: title,
    kind: model.ThreadKind.agent,
    status: status,
    headline: headline,
    agent: agent,
    planning: planning,
    lastActive: DateTime.utc(2026, 11, 17, 4, 10),
  );

  Future<void> pumpHeader(
    WidgetTester tester,
    model.ThreadRef threadRef, {
    double width = 1200,
    Density density = Density.comfortable,
    void Function(Density)? onDensityChanged,
  }) async {
    tester.view.physicalSize = Size(width, 200);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: ThreadHeader(
          thread: threadRef,
          density: density,
          onDensityChanged: onDensityChanged,
        ),
      ),
    );
  }

  testWidgets('the identity line names the project, the tooltip its root', (
    tester,
  ) async {
    await pumpHeader(tester, thread());

    expect(find.text('marshal  ›  Agent  ·  local'), findsOneWidget);
    final tip = tester.widget<Tip>(
      find.ancestor(
        of: find.text('marshal  ›  Agent  ·  local'),
        matching: find.byType(Tip),
      ),
    );
    expect(tip.message, '/home/u/marshal  ›  Agent  ·  local');
  });

  testWidgets('an external agent is named in the header', (tester) async {
    await pumpHeader(tester, thread(agent: 'Claude Agent'));

    // The agent comes after the kind word, before the branch and the host.
    expect(
      find.text('marshal  ›  Agent  ·  Claude Agent  ·  local'),
      findsOneWidget,
    );
  });

  testWidgets("Marshal's own adds nothing", (tester) async {
    // An empty agent is Marshal's own as much as a null one is: neither adds
    // a word to the line.
    await pumpHeader(tester, thread(agent: ''));
    expect(find.text('marshal  ›  Agent  ·  local'), findsOneWidget);

    await pumpHeader(tester, thread(agent: '   '));
    expect(find.text('marshal  ›  Agent  ·  local'), findsOneWidget);
  });

  testWidgets('a branch and a host follow the agent', (tester) async {
    tester.view.physicalSize = const Size(1200, 200);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: ThreadHeader(
          thread: thread(agent: 'Claude Agent'),
          branch: 'feat/x',
          environment: 'worktree',
        ),
      ),
    );

    expect(
      find.text(
        'marshal  ›  Agent  ·  Claude Agent  ·  feat/x  ·  worktree  ·  local',
      ),
      findsOneWidget,
    );
  });

  testWidgets('a thread that needs you has no headline', (tester) async {
    await pumpHeader(
      tester,
      thread(
        status: model.ThreadStatus.needsYou,
        headline: 'Run the fixture cleanup?',
      ),
    );

    expect(find.text('Clean up the fixtures'), findsOneWidget);
    expect(find.text('Run the fixture cleanup?'), findsNothing);
  });

  testWidgets('a running thread still shows its headline', (tester) async {
    await pumpHeader(tester, thread());

    expect(find.text('Removing the fixtures nobody reads'), findsOneWidget);
  });

  testWidgets('a phone gives the title the whole line', (tester) async {
    // 390 wide: half a line holds neither the title nor a headline, so the
    // headline is not drawn and the title is read whole rather than cut to
    // "Clean up the test …" to make room for one (f9 findings 6).
    const title = 'Clean up the fixture leftovers';
    await pumpHeader(tester, thread(title: title), width: 390);

    expect(find.text('Removing the fixtures nobody reads'), findsNothing);

    // The drawn line, not the string that is set: a title can be found and
    // still be elided, so the paragraph that holds it must have taken the
    // whole of one line.
    final drawn = tester.renderObject<RenderParagraph>(find.text(title));
    expect(
      drawn.didExceedMaxLines,
      isFalse,
      reason:
          'the title needs ${drawn.getMaxIntrinsicWidth(double.infinity)} '
          'but was given ${drawn.size.width}',
    );
  });

  testWidgets('the header control offers Conversation, Activity and Detailed', (
    tester,
  ) async {
    final chosen = <Density>[];
    await pumpHeader(
      tester,
      thread(),
      density: Density.comfortable,
      onDensityChanged: chosen.add,
    );

    // The visible label in force is the current level's word.
    expect(find.text('Activity'), findsOneWidget);

    await tester.tap(find.text('Activity'));
    await tester.pump();
    await tester.pump();

    // All three visible labels are offered.
    expect(find.text('Conversation'), findsOneWidget);
    expect(find.text('Detailed'), findsOneWidget);

    await tester.tap(find.text('Detailed'));
    await tester.pump();
    await tester.pump();
    expect(chosen, [Density.full]);
  });

  testWidgets('a narrow planning thread hands off only when nothing stands in '
      'the way', (tester) async {
    // Below Layout.narrow the control is a menu item, and the kit's menu has
    // no disabled state: while a reason stands the item says it and does
    // nothing, exactly as the wide button's null onTap does (external agents
    // plan 5, task 7 step 1).
    var opened = 0;
    Future<void> pump({String? why}) async {
      tester.view.physicalSize = const Size(390, 200);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      await tester.pumpWidget(
        EmberApp(
          brightness: Brightness.light,
          home: ThreadHeader(
            thread: thread(planning: true),
            handToFactoryWhy: why,
            onHandToFactory: () => opened++,
          ),
        ),
      );
    }

    await pump(why: 'The agent is still writing');
    await tester.tap(find.byTooltip('More actions'));
    await tester.pump();
    await tester.pump();
    expect(find.text('The agent is still writing'), findsOneWidget);
    await tester.tap(find.text('Hand to the factory'));
    await tester.pump();
    await tester.pump();
    expect(opened, 0, reason: 'a reason stood, so the item did nothing');

    // Nothing stands: the same item opens the handoff.
    await pump();
    await tester.tap(find.byTooltip('More actions'));
    await tester.pump();
    await tester.pump();
    await tester.tap(find.text('Hand to the factory'));
    await tester.pump();
    await tester.pump();
    expect(opened, 1);
  });
}
