import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/model/transcript_reading.dart';

import '../support/reading_fixtures.dart';

List<String> _rows(List<ReadingEntry> entries) => [
  for (final entry in entries) '${entry.kind.name} ${entry.id}',
];

ReadingEntry _only(List<ReadingEntry> entries, ReadingKind kind) =>
    entries.singleWhere((entry) => entry.kind == kind);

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
}
