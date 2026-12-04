import 'package:flutter/rendering.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/thread_ref.dart' as model;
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
  }) => model.ThreadRef(
    host: 'local',
    id: 'a-1',
    project: '/home/u/marshal',
    title: title,
    kind: model.ThreadKind.agent,
    status: status,
    headline: headline,
    agent: agent,
    lastActive: DateTime.utc(2026, 11, 17, 4, 10),
  );

  Future<void> pumpHeader(
    WidgetTester tester,
    model.ThreadRef threadRef, {
    double width = 1200,
  }) async {
    tester.view.physicalSize = Size(width, 200);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: ThreadHeader(thread: threadRef),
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
}
