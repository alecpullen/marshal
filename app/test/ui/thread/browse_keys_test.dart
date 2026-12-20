import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/thread/thread_composer.dart';
import 'package:marshal_app/src/ui/thread/thread_screen.dart';
import 'package:marshal_app/src/ui/thread/transcript.dart';

import 'support.dart';

/// The transcript list's own scroll position.
///
/// A find bar above it holds a text field, whose own scrollable is
/// horizontal: the list is the vertical one.
ScrollPosition _position(WidgetTester tester) => tester
    .state<ScrollableState>(
      find
          .byWidgetPredicate(
            (widget) =>
                widget is Scrollable &&
                widget.axisDirection == AxisDirection.down,
          )
          .first,
    )
    .position;

/// Holds ⌘ and presses [key], then lets it go.
Future<void> _meta(WidgetTester tester, LogicalKeyboardKey key) async {
  await tester.sendKeyDownEvent(LogicalKeyboardKey.metaLeft);
  await tester.sendKeyEvent(key);
  await tester.sendKeyUpEvent(LogicalKeyboardKey.metaLeft);
  await tester.pumpAndSettle();
}

/// A composer whose routes only count what they were asked to do: the one the
/// keyboard goes to when a person types a reply.
ComposerModel _composerModel(ThreadViewState view) => ComposerModel(
  prompt: (text) async {},
  steer: (text) async {},
  cancel: () async {},
  setMode: (mode) async {},
  access: () async =>
      const AccessState(mode: 'act', auto: false, system: false, revision: 1),
  view: view,
  model: 'qwen3-coder',
);

/// One step of a turn that holds one landmark each: what a person sent, a
/// failure, an approval, a report and a change to the files (design.md D4).
StackSnapshot _supervised() => const StackSnapshot(
  sessionID: 's-1',
  rev: 1,
  roots: ['turn:1'],
  nodes: [
    WireNode(
      id: 'turn:1',
      kind: 'turn',
      children: [
        'msg:1',
        'step:1',
        'tool:fail',
        'tool:approve',
        'final:1',
        'tool:edit',
      ],
    ),
    WireNode(
      id: 'msg:1',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(
        role: 'user',
        content: 'Clean up the test fixtures nobody uses.',
      ),
    ),
    WireNode(
      id: 'step:1',
      kind: 'step',
      parent: 'turn:1',
      children: ['tool:1'],
      step: WireStep(headline: 'Read the plan'),
    ),
    WireNode(
      id: 'tool:1',
      kind: 'tool',
      parent: 'step:1',
      tool: WireTool(
        name: 'file.read',
        display: 'Read file',
        verb: 'read',
        calls: [
          WireCall(
            callID: 'c1',
            target: 'docs/design.md',
            summaryLine: '120 lines',
          ),
        ],
      ),
    ),
    WireNode(
      id: 'tool:fail',
      kind: 'tool',
      parent: 'turn:1',
      tool: WireTool(
        name: 'shell.exec',
        display: 'Run the tests',
        verb: 'shell',
        calls: [
          WireCall(callID: 'c-fail', target: 'go test ./...', failed: true),
        ],
      ),
    ),
    WireNode(
      id: 'tool:approve',
      kind: 'tool',
      parent: 'turn:1',
      tool: WireTool(
        name: 'shell.exec',
        display: 'Run the tests',
        verb: 'shell',
        calls: [
          WireCall(
            callID: 'c-approve',
            target: 'rm -rf build',
            approval: 'pending',
          ),
        ],
      ),
    ),
    WireNode(
      id: 'final:1',
      kind: 'final',
      parent: 'turn:1',
      message: WireMessage(
        role: 'assistant',
        content: 'The fixtures are gone.',
        isFinal: true,
      ),
    ),
    WireNode(
      id: 'tool:edit',
      kind: 'tool',
      parent: 'turn:1',
      tool: WireTool(
        name: 'file.edit',
        display: 'Edit file',
        verb: 'edit',
        calls: [
          WireCall(
            callID: 'c-edit',
            target: 'internal/acp/stack.go',
            summaryLine: '2 changed',
          ),
        ],
      ),
    ),
  ],
);

void main() {
  testWidgets('j moves down a row, and from nothing it starts at the first', (
    tester,
  ) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    await tester.sendKeyEvent(LogicalKeyboardKey.keyJ);
    await tester.pump();
    expect(view.cursor, 'msg:1');

    await tester.sendKeyEvent(LogicalKeyboardKey.keyJ);
    await tester.pump();
    expect(view.cursor, 'step:1');

    store.dispose();
    view.dispose();
  });

  testWidgets('k moves up a row, and from nothing it starts at the last', (
    tester,
  ) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    await tester.sendKeyEvent(LogicalKeyboardKey.keyK);
    await tester.pump();
    expect(view.cursor, 'receipt:1');

    store.dispose();
    view.dispose();
  });

  testWidgets('J moves ten rows down', (tester) async {
    final store = fixtureStore(steps: 20);
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    await tester.sendKeyEvent(LogicalKeyboardKey.keyJ);
    await tester.pump();
    expect(view.cursor, 'msg:1');

    await tester.sendKeyDownEvent(LogicalKeyboardKey.shiftLeft);
    await tester.sendKeyEvent(LogicalKeyboardKey.keyJ);
    await tester.sendKeyUpEvent(LogicalKeyboardKey.shiftLeft);
    await tester.pump();

    expect(view.cursor, isNot('msg:1'));

    store.dispose();
    view.dispose();
  });

  testWidgets('K moves ten rows up', (tester) async {
    final store = fixtureStore(steps: 20);
    final view = ThreadViewState()..cursor = 'step:8';
    await pumpThread(tester, store: store, view: view);

    await tester.sendKeyDownEvent(LogicalKeyboardKey.shiftLeft);
    await tester.sendKeyEvent(LogicalKeyboardKey.keyK);
    await tester.sendKeyUpEvent(LogicalKeyboardKey.shiftLeft);
    await tester.pump();

    expect(view.cursor, isNot('step:8'));

    store.dispose();
    view.dispose();
  });

  testWidgets('g goes to the first row and G to the last', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState()..cursor = 'step:2';
    await pumpThread(tester, store: store, view: view);

    await tester.sendKeyEvent(LogicalKeyboardKey.keyG);
    await tester.pump();
    expect(view.cursor, 'msg:1');

    await tester.sendKeyDownEvent(LogicalKeyboardKey.shiftLeft);
    await tester.sendKeyEvent(LogicalKeyboardKey.keyG);
    await tester.sendKeyUpEvent(LogicalKeyboardKey.shiftLeft);
    await tester.pump();
    expect(view.cursor, 'receipt:1');

    store.dispose();
    view.dispose();
  });

  testWidgets('Enter cycles the density', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    expect(view.density, Density.comfortable);
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pump();
    expect(view.density, Density.full);
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pump();
    expect(view.density, Density.outline);

    store.dispose();
    view.dispose();
  });

  testWidgets('z folds the cursor row, and again unfolds it', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState()..cursor = 'step:1';
    await pumpThread(tester, store: store, view: view);

    await tester.sendKeyEvent(LogicalKeyboardKey.keyZ);
    await tester.pump();
    expect(view.folded('step:1'), isTrue);

    await tester.sendKeyEvent(LogicalKeyboardKey.keyZ);
    await tester.pump();
    expect(view.folded('step:1'), isFalse);

    store.dispose();
    view.dispose();
  });

  testWidgets('z with no cursor folds nothing', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    await tester.sendKeyEvent(LogicalKeyboardKey.keyZ);
    await tester.pump();
    expect(view.folded('step:1'), isFalse);

    store.dispose();
    view.dispose();
  });

  testWidgets('y copies the cursor row', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState()..cursor = 'step:1';
    String? copied;
    await pumpThread(
      tester,
      store: store,
      view: view,
      onCopyRow: (id) => copied = id,
    );

    await tester.sendKeyEvent(LogicalKeyboardKey.keyY);
    await tester.pump();

    expect(copied, 'step:1');

    store.dispose();
    view.dispose();
  });

  testWidgets('Esc leaves browse mode, keeping the cursor where it is', (
    tester,
  ) async {
    final store = fixtureStore();
    final view = ThreadViewState()..cursor = 'step:2';
    await pumpThread(tester, store: store, view: view);

    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pump();
    expect(view.cursor, isNull);

    store.dispose();
    view.dispose();
  });

  testWidgets('i is reserved for the inspector and does nothing', (
    tester,
  ) async {
    final store = fixtureStore();
    final view = ThreadViewState()..cursor = 'step:2';
    await pumpThread(tester, store: store, view: view);

    await tester.sendKeyEvent(LogicalKeyboardKey.keyI);
    await tester.pump();

    expect(view.cursor, 'step:2');
    expect(view.density, Density.comfortable);
    expect(tester.takeException(), isNull);

    store.dispose();
    view.dispose();
  });

  testWidgets('⌘N opens the new-work dialog', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    var opened = 0;
    await pumpThread(
      tester,
      store: store,
      view: view,
      onNewWork: () => opened++,
    );

    await tester.sendKeyDownEvent(LogicalKeyboardKey.metaLeft);
    await tester.sendKeyEvent(LogicalKeyboardKey.keyN);
    await tester.sendKeyUpEvent(LogicalKeyboardKey.metaLeft);
    await tester.pump();

    expect(opened, 1);

    store.dispose();
    view.dispose();
  });

  testWidgets('⌘F opens the find, and typing counts without moving the list', (
    tester,
  ) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    await _meta(tester, LogicalKeyboardKey.keyF);
    expect(view.findOpen, isTrue);
    expect(find.text('Find in the transcript'), findsOneWidget);
    // The find bar takes its room from the list, and a person at the live end
    // stays at the live end: reading the live end is never left behind by a
    // search.
    expect(view.following, isTrue);
    final before = _position(tester).pixels;

    await tester.enterText(find.byType(EditableText), 'mapped the fixtures');
    await tester.pumpAndSettle();

    // Every step's headline holds the words: forty matches, and the list did
    // not move for a search (design.md D4: searching never steals the
    // scroll).
    expect(view.findMatches, 40);
    expect(find.text('1 of 40'), findsOneWidget);
    expect(_position(tester).pixels, before);
    expect(view.following, isTrue);
    expect(view.cursor, isNull);

    store.dispose();
    view.dispose();
  });

  testWidgets('n and N move to the matches in order, and wrap round', (
    tester,
  ) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    view.openFind();
    view.findQuery = 'internal/acp/stack.go';
    await tester.pumpAndSettle();
    expect(view.findMatches, 40);

    // The first move lands on the match the count already names — the first
    // of the forty — and reveals it.
    await tester.sendKeyEvent(LogicalKeyboardKey.keyN);
    await tester.pumpAndSettle();
    expect(view.cursor, 'tool:1');
    expect(view.findIndex, 0);
    expect(
      _position(tester).pixels,
      lessThan(_position(tester).maxScrollExtent),
    );

    await tester.sendKeyEvent(LogicalKeyboardKey.keyN);
    await tester.pumpAndSettle();
    expect(view.cursor, 'tool:2');
    expect(view.findIndex, 1);

    await tester.sendKeyDownEvent(LogicalKeyboardKey.shiftLeft);
    await tester.sendKeyEvent(LogicalKeyboardKey.keyN);
    await tester.sendKeyUpEvent(LogicalKeyboardKey.shiftLeft);
    await tester.pumpAndSettle();
    expect(view.cursor, 'tool:1');
    expect(view.findIndex, 0);

    // Previous from the first match wraps round to the last.
    await tester.sendKeyDownEvent(LogicalKeyboardKey.shiftLeft);
    await tester.sendKeyEvent(LogicalKeyboardKey.keyN);
    await tester.sendKeyUpEvent(LogicalKeyboardKey.shiftLeft);
    await tester.pumpAndSettle();
    expect(view.cursor, 'tool:40');
    expect(view.findIndex, 39);

    store.dispose();
    view.dispose();
  });

  testWidgets(
    'the find searches folded content by source node and reveals it',
    (tester) async {
      final store = fixtureStore(steps: 40);
      final view = ThreadViewState()..toggleFold('step:1');
      await pumpThread(tester, store: store, view: view);
      expect(view.folded('step:1'), isTrue);

      view.openFind();
      view.findQuery = 'internal/acp/stack.go';
      await tester.pumpAndSettle();

      // The folded row is matched by its source node: forty tool rows, one of
      // them hidden by the fold.
      expect(view.findMatches, 40);
      expect(view.folded('step:1'), isTrue);

      await tester.sendKeyEvent(LogicalKeyboardKey.keyN);
      await tester.pumpAndSettle();

      // Revealing the match unfolds its folded ancestor and puts the cursor on
      // the match's own node.
      expect(view.cursor, 'tool:1');
      expect(view.folded('step:1'), isFalse);

      store.dispose();
      view.dispose();
    },
  );

  testWidgets('Esc closes the find and puts the reading place back', (
    tester,
  ) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    await tester.drag(find.byType(ListView), const Offset(0, 300));
    await tester.pumpAndSettle();
    final before = _position(tester).pixels;
    expect(view.following, isFalse);

    await _meta(tester, LogicalKeyboardKey.keyF);
    expect(view.findOpen, isTrue);
    view.findQuery = 'Step number 12 mapped the fixtures';
    await tester.pumpAndSettle();
    expect(view.findMatches, 1);

    await tester.sendKeyEvent(LogicalKeyboardKey.keyN);
    await tester.pumpAndSettle();
    expect(view.cursor, 'step:12');
    expect(_position(tester).pixels, isNot(closeTo(before, 1)));

    // Cancelling the find puts the list back where the person was reading
    // before the search opened (design.md D4).
    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pumpAndSettle();
    expect(view.findOpen, isFalse);
    expect(view.findQuery, isEmpty);
    expect(view.findMatches, 0);
    expect(_position(tester).pixels, closeTo(before, 2));

    store.dispose();
    view.dispose();
  });

  testWidgets('[ and ] step through instruction, error, approval, report and '
      'file change', (tester) async {
    final store = StackStore.seeded(_supervised());
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    // Each landmark kind is found by its source node, folded or not.
    expect(landmarkNodes(store, TranscriptLandmark.instruction), ['msg:1']);
    expect(landmarkNodes(store, TranscriptLandmark.error), ['tool:fail']);
    expect(landmarkNodes(store, TranscriptLandmark.approval), ['tool:approve']);
    expect(landmarkNodes(store, TranscriptLandmark.report), ['final:1']);
    expect(landmarkNodes(store, TranscriptLandmark.fileChange), ['tool:edit']);

    await tester.sendKeyEvent(LogicalKeyboardKey.bracketRight);
    await tester.pumpAndSettle();
    expect(view.cursor, 'msg:1');

    await tester.sendKeyEvent(LogicalKeyboardKey.bracketRight);
    await tester.pumpAndSettle();
    expect(view.cursor, 'tool:fail');

    await tester.sendKeyEvent(LogicalKeyboardKey.bracketRight);
    await tester.pumpAndSettle();
    expect(view.cursor, 'tool:approve');

    await tester.sendKeyEvent(LogicalKeyboardKey.bracketRight);
    await tester.pumpAndSettle();
    expect(view.cursor, 'final:1');

    await tester.sendKeyEvent(LogicalKeyboardKey.bracketRight);
    await tester.pumpAndSettle();
    expect(view.cursor, 'tool:edit');

    // Next wraps round to the first landmark, and previous goes back.
    await tester.sendKeyEvent(LogicalKeyboardKey.bracketRight);
    await tester.pumpAndSettle();
    expect(view.cursor, 'msg:1');

    await tester.sendKeyEvent(LogicalKeyboardKey.bracketLeft);
    await tester.pumpAndSettle();
    expect(view.cursor, 'tool:edit');

    // A landmark row that is not the cursor's own is never skipped: from the
    // first landmark, previous wraps to the last.
    view.cursor = 'msg:1';
    await tester.pumpAndSettle();
    await tester.sendKeyEvent(LogicalKeyboardKey.bracketLeft);
    await tester.pumpAndSettle();
    expect(view.cursor, 'tool:edit');
    expect(tester.takeException(), isNull);

    store.dispose();
    view.dispose();
  });

  testWidgets('a composer that has the keyboard keeps the browse keys', (
    tester,
  ) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState();
    final composer = _composerModel(view);
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );

    await tester.tap(find.byType(EditableText));
    await tester.pumpAndSettle();
    expect(view.focusTarget, ThreadFocus.composer);

    // Typing `j`, `n`, `[` or `g` into the composer is text, never a browse
    // key (the shell's own guard names the same field).
    for (final key in const [
      LogicalKeyboardKey.keyJ,
      LogicalKeyboardKey.keyN,
      LogicalKeyboardKey.bracketRight,
      LogicalKeyboardKey.bracketLeft,
      LogicalKeyboardKey.keyG,
    ]) {
      await tester.sendKeyEvent(key);
      await tester.pump();
    }

    expect(view.cursor, isNull);
    expect(view.findOpen, isFalse);
    expect(view.findIndex, 0);
    expect(view.following, isTrue);
    expect(view.draft, isEmpty);

    composer.dispose();
    store.dispose();
    view.dispose();
  });

  test('every browse key is in the one map, with words for its tooltip', () {
    for (final key in const [
      'Esc',
      'j',
      'k',
      'J',
      'K',
      'g',
      'G',
      'Enter',
      'z',
      'y',
      'i',
      '⌘N',
      '⌘F',
      'n',
      'N',
      '[',
      ']',
    ]) {
      expect(
        threadKeys.any((entry) => entry.key == key),
        isTrue,
        reason: '$key is a browse key',
      );
    }
    for (final entry in threadKeys) {
      expect(entry.description, isNotEmpty);
      expect(threadKeyTip(entry.key), contains(entry.description));
    }
  });
}
