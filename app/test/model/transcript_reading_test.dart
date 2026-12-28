import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/marshal_watch_model.dart'
    show marshalUpdatePrefix;
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/model/transcript_reading.dart';

import '../support/reading_fixtures.dart';

List<String> _rows(List<ReadingEntry> entries) => [
  for (final entry in entries) '${entry.kind.name} ${entry.id}',
];

ReadingEntry _only(List<ReadingEntry> entries, ReadingKind kind) =>
    entries.singleWhere((entry) => entry.kind == kind);

/// Two finished turns, then a third that has work but no answer or end: what
/// a turn looks like while it waits for a person's answer.
StackSnapshot _waitingSnapshot() {
  final base = reviewSnapshot(answered: false);
  final nodes = [...base.nodes];
  final msg2 = const WireNode(
    id: 'msg:2',
    kind: 'message',
    parent: 'turn:2',
    message: WireMessage(role: 'user', content: 'First turn.'),
  );
  final final2 = const WireNode(
    id: 'final:2',
    kind: 'final',
    parent: 'turn:2',
    message: WireMessage(role: 'assistant', content: 'Done.'),
  );
  final turn2 = const WireNode(
    id: 'turn:2',
    kind: 'turn',
    children: ['msg:2', 'final:2'],
  );
  final turn3 = const WireNode(
    id: 'turn:3',
    kind: 'turn',
    children: ['msg:3', 'step:3a'],
  );
  final msg3 = const WireNode(
    id: 'msg:3',
    kind: 'message',
    parent: 'turn:3',
    message: WireMessage(role: 'user', content: 'Which branch?'),
  );
  final step3 = WireNode(
    id: 'step:3a',
    kind: 'step',
    parent: 'turn:3',
    children: const ['tool:3a'],
    step: const WireStep(
      headline: 'Reading the branches',
      label: '2 reads',
      rest: 'Found main and next.',
      startedAt: 2000,
    ),
  );
  final tool3 = const WireNode(
    id: 'tool:3a',
    kind: 'tool',
    parent: 'turn:3',
    tool: WireTool(
      name: 'file.read',
      display: 'Read file',
      verb: 'read',
      calls: [
        WireCall(callID: 'c-3a', target: 'docs/branches.md', summaryLine: '2'),
      ],
    ),
  );
  nodes.addAll([msg2, final2, turn2, turn3, msg3, step3, tool3]);
  return StackSnapshot(
    sessionID: 'sess-waiting',
    rev: 2,
    roots: const ['turn:1', 'turn:2', 'turn:3'],
    nodes: nodes,
  );
}

/// One turn a restart stopped: a prompt, optionally some work, the harness's
/// note that the process went away, and optionally an answer it gave first.
StackSnapshot _restartSnapshot({
  String prompt = 'Fix the failing check.',
  bool work = true,
  bool answered = false,
}) {
  final nodes = <WireNode>[
    WireNode(
      id: 'msg:1',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(role: 'user', content: prompt),
    ),
    if (work)
      const WireNode(
        id: 'step:1',
        kind: 'step',
        parent: 'turn:1',
        step: WireStep(
          headline: 'Reading the file',
          startedAt: 1000,
          endedAt: 2000,
        ),
      ),
    const WireNode(
      id: 'restart:1',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(
        role: 'system',
        contentType: 'harness_notice',
        content: 'Restarting on a new build.',
      ),
    ),
    if (answered)
      const WireNode(
        id: 'final:1',
        kind: 'final',
        parent: 'turn:1',
        message: WireMessage(role: 'assistant', content: 'All done.'),
      ),
  ];
  return StackSnapshot(
    sessionID: 'sess-restart',
    rev: 1,
    roots: const ['turn:1'],
    nodes: [
      WireNode(
        id: 'turn:1',
        kind: 'turn',
        children: [for (final node in nodes) node.id],
      ),
      ...nodes,
    ],
  );
}

void main() {
  test('a finished turn is its prompt, one work line and the answer', () {
    final store = readingStore(reviewSnapshot());
    final view = ThreadViewState();
    final layout = readingLayout(store, view, running: false);
    expect(layout.runningTurn, isNull);
    expect(_rows(layout.entries), [
      'prompt msg:1',
      'workLine work:turn:1',
      'answer final:1',
    ]);
    expect(
      _only(layout.entries, ReadingKind.workLine).words,
      'Worked for 13 min · 4 steps',
    );
  });

  test('the open work line lists a row for each step', () {
    final store = readingStore(reviewSnapshot());
    final view = ThreadViewState()..setOpen(workKey('turn:1'), true);
    final entries = readingLayout(store, view, running: false).entries;
    expect(
      [
        for (final entry in entries)
          if (entry.kind == ReadingKind.step) entry.id,
      ],
      ['step:1', 'step:2', 'step:3', 'step:4'],
    );
    expect(_only(entries, ReadingKind.footnote).words, contains('2 warnings'));
  });

  test('a failed command is counted on the work line', () {
    final store = readingStore(reviewSnapshot(failing: true));
    final entries = readingLayout(
      store,
      ThreadViewState(),
      running: false,
    ).entries;
    expect(_only(entries, ReadingKind.workLine).failure, '1 command failed');
  });

  test('lost undo stands outside the fold when the turn edited files', () {
    final store = readingStore(reviewSnapshot(edited: true));
    final entries = readingLayout(
      store,
      ThreadViewState(),
      running: false,
    ).entries;
    expect(
      _only(entries, ReadingKind.footnote).words,
      'Undo was unavailable for this turn’s edits (2 warnings)',
    );
  });

  test('a destructive call is never folded', () {
    final store = readingStore(reviewSnapshot(destructive: true));
    final entries = readingLayout(
      store,
      ThreadViewState(),
      running: false,
    ).entries;
    expect(_rows(entries), contains('node tool:4'));
  });

  test('a turn without an answer says why, with its work open', () {
    for (final (note, words) in [
      ('Agent turn cancelled.', 'Stopped by you'),
      ('✘ Turn failed: no route', 'Failed: no route'),
      (null, 'Ended without an answer'),
    ]) {
      final store = readingStore(
        reviewSnapshot(answered: false, endNote: note),
      );
      final entries = readingLayout(
        store,
        ThreadViewState(),
        running: false,
      ).entries;
      expect(_only(entries, ReadingKind.end).words, words);
      expect(_only(entries, ReadingKind.workLine).open, isTrue);
    }
  });

  test('a running turn shows five finished steps and folds the older', () {
    final store = readingStore(runningSnapshot());
    final view = ThreadViewState();
    final layout = readingLayout(store, view, running: true);
    expect(layout.runningTurn, 'turn:1');
    expect(_only(layout.entries, ReadingKind.earlier).words, '2 earlier steps');
    expect(
      layout.entries.where((e) => e.kind == ReadingKind.step).length,
      shownFinishedSteps,
    );
    expect(_only(layout.entries, ReadingKind.current).id, 'step:now');
    expect(_rows(layout.entries).last, 'node tool:busy');
  });

  test('a held turn keeps its running rows and gains the answer', () {
    final store = readingStore(reviewSnapshot());
    final view = ThreadViewState()..hold('turn:1');
    final entries = readingLayout(store, view, running: false).entries;
    expect(entries.any((e) => e.kind == ReadingKind.workLine), isFalse);
    expect(entries.last.kind, ReadingKind.answer);
  });

  test('a waiting turn opens its last step and does not end', () {
    final store = readingStore(_waitingSnapshot());
    final entries = readingLayout(
      store,
      ThreadViewState(),
      running: false,
      waiting: true,
    ).entries;
    expect(_rows(entries), contains('current step:3a'));
    expect(_rows(entries), isNot(contains('workLine work:turn:3')));
    expect(
      entries.any(
        (e) =>
            e.turnId == 'turn:3' &&
            e.kind == ReadingKind.end &&
            e.words == 'Ended without an answer',
      ),
      isFalse,
    );
  });

  test('only the last turn can wait', () {
    final store = readingStore(_waitingSnapshot());
    // The snapshot's first turn has no answer either, and is not last.
    final entries = readingLayout(
      store,
      ThreadViewState(),
      running: false,
      waiting: true,
    ).entries;
    expect([
      for (final e in entries)
        if (e.turnId == 'turn:1') '${e.kind.name} ${e.id}',
    ], contains('end end:turn:1'));
    expect(
      entries.where(
        (e) => e.kind == ReadingKind.current && e.turnId != 'turn:3',
      ),
      isEmpty,
    );
  });

  test('a turn that was interrupted has ended even when asked to wait', () {
    final store = readingStore(
      reviewSnapshot(answered: false, endNote: 'Agent turn cancelled.'),
    );
    final entries = readingLayout(
      store,
      ThreadViewState(),
      running: false,
      waiting: true,
    ).entries;
    expect(_only(entries, ReadingKind.end).words, 'Stopped by you');
    expect(entries.any((e) => e.kind == ReadingKind.current), isFalse);
  });

  test('a waiting turn is not the running turn', () {
    final store = readingStore(_waitingSnapshot());
    final layout = readingLayout(
      store,
      ThreadViewState(),
      running: false,
      waiting: true,
    );
    expect(layout.runningTurn, isNull);
  });

  test('once answered, the finished turn folds as before', () {
    final store = readingStore(_waitingSnapshot());
    final waiting = readingLayout(
      store,
      ThreadViewState(),
      running: false,
      waiting: true,
    ).entries;
    expect(_rows(waiting), contains('current step:3a'));

    final view = ThreadViewState()..setOpen(workKey('turn:3'), true);
    final answered = readingLayout(
      store,
      view,
      running: false,
      waiting: false,
    ).entries;
    expect(_rows(answered), contains('workLine work:turn:3'));
    expect(_rows(answered), isNot(contains('current step:3a')));
  });

  test('the running call has no row when it is said below', () {
    final store = readingStore(runningSnapshot());
    final view = ThreadViewState();
    for (final (inline, answerFirst) in [(false, true), (true, false)]) {
      final entries = readingLayout(
        store,
        view,
        running: true,
        inline: inline,
        answerFirst: answerFirst,
        runningBelow: true,
      ).entries;
      expect(_rows(entries), isNot(contains('node tool:busy')));
      final current = _only(entries, ReadingKind.current);
      expect(current.ids, isNot(contains('tool:busy')));
    }
  });

  test('a call that is never folded keeps its row', () {
    final store = readingStore(
      StackSnapshot(
        sessionID: 'sess-flagged',
        rev: 1,
        roots: const ['turn:1'],
        nodes: [
          const WireNode(
            id: 'turn:1',
            kind: 'turn',
            children: ['msg:1', 'step:1'],
          ),
          const WireNode(
            id: 'msg:1',
            kind: 'message',
            parent: 'turn:1',
            message: WireMessage(role: 'user', content: 'Clean up.'),
          ),
          WireNode(
            id: 'step:1',
            kind: 'step',
            parent: 'turn:1',
            live: true,
            children: const ['tool:1'],
            step: const WireStep(headline: 'Cleaning', startedAt: 1000),
          ),
          WireNode(
            id: 'tool:1',
            kind: 'tool',
            parent: 'step:1',
            tool: const WireTool(
              name: 'shell.run',
              display: 'Run command',
              verb: 'Run',
              calls: [
                WireCall(
                  callID: 'c-1',
                  target: 'rm -rf build',
                  risk: 'destructive',
                ),
              ],
              running: WireRunning(callID: 'c-1', subject: 'rm -rf build'),
            ),
          ),
        ],
      ),
    );
    final entries = readingLayout(
      store,
      ThreadViewState(),
      running: true,
      answerFirst: true,
      runningBelow: true,
    ).entries;
    expect(_rows(entries), contains('node tool:1'));
  });

  test('a turn-level running call has no row when it is said below', () {
    final store = readingStore(
      StackSnapshot(
        sessionID: 'sess-stray',
        rev: 1,
        roots: const ['turn:1'],
        nodes: [
          const WireNode(
            id: 'turn:1',
            kind: 'turn',
            children: ['msg:1', 'step:1', 'tool:1'],
          ),
          const WireNode(
            id: 'msg:1',
            kind: 'message',
            parent: 'turn:1',
            message: WireMessage(role: 'user', content: 'Run it.'),
          ),
          const WireNode(
            id: 'step:1',
            kind: 'step',
            parent: 'turn:1',
            live: true,
            step: WireStep(headline: 'Running', startedAt: 1000),
          ),
          const WireNode(
            id: 'tool:1',
            kind: 'tool',
            parent: 'turn:1',
            tool: WireTool(
              name: 'shell.run',
              display: 'Run command',
              verb: 'Run',
              running: WireRunning(callID: 'c-1', subject: 'go test ./web'),
            ),
          ),
        ],
      ),
    );
    final view = ThreadViewState();
    for (final (inline, answerFirst) in [(false, true), (true, false)]) {
      final entries = readingLayout(
        store,
        view,
        running: true,
        inline: inline,
        answerFirst: answerFirst,
        runningBelow: true,
      ).entries;
      expect(_rows(entries), isNot(contains('node tool:1')));
    }
  });

  test('an earlier held turn keeps its turn-level call row', () {
    final store = readingStore(
      StackSnapshot(
        sessionID: 'sess-held',
        rev: 1,
        roots: const ['turn:1', 'turn:2'],
        nodes: [
          const WireNode(
            id: 'turn:1',
            kind: 'turn',
            children: ['msg:1', 'tool:1'],
          ),
          const WireNode(
            id: 'msg:1',
            kind: 'message',
            parent: 'turn:1',
            message: WireMessage(role: 'user', content: 'First.'),
          ),
          const WireNode(
            id: 'tool:1',
            kind: 'tool',
            parent: 'turn:1',
            tool: WireTool(
              name: 'shell.run',
              display: 'Run command',
              verb: 'Run',
              running: WireRunning(callID: 'c-1', subject: 'first call'),
            ),
          ),
          const WireNode(
            id: 'turn:2',
            kind: 'turn',
            children: ['msg:2', 'step:2'],
          ),
          const WireNode(
            id: 'msg:2',
            kind: 'message',
            parent: 'turn:2',
            message: WireMessage(role: 'user', content: 'Second.'),
          ),
          const WireNode(
            id: 'step:2',
            kind: 'step',
            parent: 'turn:2',
            live: true,
            step: WireStep(headline: 'Running', startedAt: 2000),
          ),
        ],
      ),
    );
    final entries = readingLayout(
      store,
      ThreadViewState(),
      running: true,
      answerFirst: true,
      runningBelow: true,
    ).entries;
    expect(_rows(entries), contains('node tool:1'));
  });

  test('a long prompt is told by its length or its lines', () {
    expect(isLongPrompt('short'), isFalse);
    expect(isLongPrompt('a' * (longPromptCharacters + 1)), isTrue);
    expect(
      isLongPrompt(List.filled(longPromptLines + 1, 'a').join('\n')),
      isTrue,
    );
    expect(firstParagraph('one\ntwo\n\nthree'), 'one\ntwo');
  });

  test('a move to a folded call opens the folds around it', () {
    final store = readingStore(reviewSnapshot());
    final view = ThreadViewState();
    revealReading(store, view, 'tool:1');
    final entries = readingLayout(store, view, running: false).entries;
    expect(entries.expand((e) => e.ids), contains('tool:1'));
  });

  test('a restart that stopped a turn is named', () {
    for (final work in [true, false]) {
      final store = readingStore(_restartSnapshot(work: work));
      final entries = readingLayout(
        store,
        ThreadViewState(),
        running: false,
      ).entries;
      final end = _only(entries, ReadingKind.end);
      expect(end.words, stoppedByRestart);
      expect(end.lastTurn, isTrue);
    }
  });

  test('a restart inside a turn that went on to answer is not an ending', () {
    final store = readingStore(_restartSnapshot(answered: true));
    final entries = readingLayout(
      store,
      ThreadViewState(),
      running: false,
    ).entries;
    expect(entries.any((e) => e.kind == ReadingKind.answer), isTrue);
    expect(
      entries.where(
        (e) => e.kind == ReadingKind.end && e.words == stoppedByRestart,
      ),
      isEmpty,
    );
  });

  test('a person’s prompt can be run again', () {
    final store = readingStore(_restartSnapshot());
    expect(promptToRunAgain(store, 'turn:1'), 'Fix the failing check.');
    expect(promptToRunAgain(store, 'turn:missing'), isNull);
  });

  test('an update the bridge started cannot be run again', () {
    for (final prompt in [
      '${marshalUpdatePrefix}u-2]\nwhat the bridge sent',
      '[turn interrupted]\nThe turn was stopped.',
      '   ',
    ]) {
      final store = readingStore(_restartSnapshot(prompt: prompt));
      expect(promptToRunAgain(store, 'turn:1'), isNull);
    }
  });
}
