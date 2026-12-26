import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/model/backlog_picker_model.dart';
import 'package:marshal_app/src/model/backlog_picks.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';

import '../support/backlog_fixtures.dart';

Future<void> settle() => Future<void>.delayed(Duration.zero);

void main() {
  late FakeBacklog bridge;
  final droppedIds = <String>{};

  Future<BacklogPickerModel> picker({
    FakeBacklog? backlog,
    List<BacklogPick> picked = const [],
  }) async {
    bridge = backlog ?? FakeBacklog();
    droppedIds.clear();
    final model = BacklogPickerModel(
      BridgeClient(bridge),
      projectRoot: '/home/u/marshal',
      picked: picked,
      onDropped: droppedIds.addAll,
      now: () => backlogNow,
      debounce: Duration.zero,
    );
    addTearDown(model.dispose);
    await model.load();
    await settle();
    return model;
  }

  Iterable<Map<String, String>> noteReads() => bridge.requests
      .where((r) => r.path == '/api/factory/backlog/notes')
      .map((r) => r.query);

  test(
    'the first screen reads what was written and the counts, no more',
    () async {
      final model = await picker();

      expect(model.written.map((e) => e.id), ['w-1', 'w-2', 'w-3']);
      expect(noteReads().single['limit'], '1');
      expect(model.noteCount, 412 + 388 + 351 + 204 + 177 + 143 + 41 + 30);
      expect(model.shouldFixCount, 17);
      expect(model.topAreas.length, backlogTopAreas);
      expect(model.smallerAreas.map((a) => a.area), [
        'internal/db',
        'internal/repo',
      ]);
    },
  );

  test('an area is read in pages, grouped by file', () async {
    final notes = [
      for (var i = 0; i < 120; i++) reviewNote('p-$i', 'Note $i', path: 'a.go'),
    ];
    final model = await picker(backlog: FakeBacklog(notes: notes));

    model.showArea('internal/app/tui');
    await settle();
    expect(model.notes.length, backlogPageSize);
    expect(model.fileRows('a.go'), 120);
    expect(model.more, isTrue);
    expect(noteReads().last['group'], 'file');
    expect(noteReads().last['collapse'], '1');

    await model.loadMore();
    await model.loadMore();
    await model.loadMore();
    expect(model.notes.length, 120);
    expect(model.more, isFalse);
    expect(noteReads().length, 4);
  });

  test('a search matches what was written and asks for the notes', () async {
    final model = await picker();

    model.search('clone');
    await settle();
    expect(model.written.map((e) => e.id), ['w-3']);
    expect(noteReads().last['q'], 'clone');

    model.search('timer');
    await settle();
    expect(model.written, isEmpty);
    expect(model.notes.first.entry.id, 'n-1');
  });

  test('should-fix is a filter on the notes', () async {
    final model = await picker();

    model.toggleShouldFix();
    await settle();
    expect(noteReads().last['severity'], 'should-fix');
    expect(model.notes.map((n) => n.entry.id), ['f-1']);

    model.toggleShouldFix();
    await settle();
    expect(model.filtering, isFalse);
  });

  test('one thread takes at most 25', () async {
    final model = await picker();
    model.showArea('internal/app/tui');
    await settle();

    await model.chooseFile('internal/app/tui/reconnect/model.go');
    expect(model.chosen.length, 6);
    expect(model.fileChosen('internal/app/tui/reconnect/model.go'), isTrue);
    expect(model.limitWords, isNull);

    const needs = 'internal/app/tui/fleet/needs.go';
    expect(model.fileRows(needs), 24);
    expect(model.fileRoom(needs), 19);
    await model.chooseFile(needs);
    expect(model.chosen.length, backlogPickLimit);
    expect(model.limitWords, contains('at most 25'));
    expect(model.limitWords, contains('not all'));
    // Full, the file's button takes back what it chose.
    expect(model.fileChosen(needs), isTrue);
    expect(model.fileChosenCount(needs), 19);

    model.toggle(BacklogPick.written(fixtureWritten.first));
    expect(model.chosen.length, backlogPickLimit);
    model.toggle(model.chosen.first);
    expect(model.chosen.length, 24);
    expect(model.limitWords, isNull);

    model.clearFile(needs);
    expect(model.chosen.length, 5);
  });

  test(
    'a drop closes what says the same and names what it could not',
    () async {
      final model = await picker();
      bridge.skip['n-2'] = 'dropped';
      model.showArea('internal/app/tui');
      await settle();
      await model.chooseFile('internal/app/tui/reconnect/model.go');
      model.toggle(BacklogPick.written(fixtureWritten.first));

      await model.drop(model.chosen);

      final close = bridge.closes.single;
      expect(close.reason, backlogDropReason);
      expect(close.iDs, contains('n-3b'));
      expect(close.iDs.length, 7);
      expect(droppedIds, {'w-1', 'n-1', 'n-3', 'n-4', 'n-5', 'n-6'});
      expect(model.chosen.map((p) => p.id), ['n-2']);
      expect(model.outcome, contains('Dropped 6.'));
      expect(
        model.outcome,
        contains(
          'Not dropped: “Draft is copied twice on reconnect”, because it was '
          'already dropped.',
        ),
      );
      expect(model.written.map((e) => e.id), ['w-2', 'w-3']);
    },
  );

  test('a drop can be undone', () async {
    final model = await picker();
    final written = BacklogPick.written(fixtureWritten.first);
    final note = BacklogPick.note(
      fixtureNotes.firstWhere((n) => n.entry.id == 'n-3'),
    );

    await model.drop([written, note]);
    expect(model.canUndoDrop, isTrue);
    final putsBefore = bridge.requests.where((r) => r.method == 'PUT').length;
    await model.undoDrop();

    final puts = bridge.requests
        .where((r) => r.method == 'PUT')
        .skip(putsBefore)
        .toList();
    expect(puts, hasLength(3));
    for (final put in puts) {
      final body = jsonDecode(jsonEncode(put.body)) as Map<String, dynamic>;
      expect(body['state'], 'open');
      expect(body.containsKey('note'), isFalse);
    }
    expect(model.outcome, 'Reopened 2.');
    expect(model.canUndoDrop, isFalse);
    // Reopened, not chosen again.
    expect(model.chosen, isEmpty);
  });

  test('undo names a companion note it could not reopen', () async {
    final model = await picker();
    final note = BacklogPick.note(
      fixtureNotes.firstWhere((n) => n.entry.id == 'n-3'),
    );

    await model.drop([note]);
    bridge.putFailures['n-3b'] = 409;
    await model.undoDrop();

    expect(model.outcome, startsWith('Reopened 1.'));
    expect(
      model.outcome,
      contains('Not reopened: “n-3b”, because it changed since it was read.'),
    );
    expect(
      bridge.requests.where(
        (r) => r.method == 'PUT' && r.path.endsWith('/n-3'),
      ),
      isNotEmpty,
    );
  });

  test('a companion the drop did not close is left alone', () async {
    final model = await picker();
    final note = BacklogPick.note(
      fixtureNotes.firstWhere((n) => n.entry.id == 'n-3'),
    );

    bridge.skip['n-3b'] = 'started';
    await model.drop([note]);
    final putsBefore = bridge.requests.where((r) => r.method == 'PUT').length;
    await model.undoDrop();

    final puts = bridge.requests
        .where((r) => r.method == 'PUT')
        .skip(putsBefore)
        .toList();
    expect(puts, hasLength(1));
    expect(puts.single.path, endsWith('/n-3'));
    expect(model.outcome, 'Reopened 1.');
    expect(model.outcome, isNot(contains('n-3b')));
  });

  test('a companion whose read fails is named by its id', () async {
    final model = await picker();
    final note = BacklogPick.note(
      fixtureNotes.firstWhere((n) => n.entry.id == 'n-3'),
    );

    await model.drop([note]);
    bridge.readFailures['n-3b'] = 404;
    await model.undoDrop();

    expect(model.outcome, startsWith('Reopened 1.'));
    expect(
      model.outcome,
      contains('Not reopened: “n-3b”, because it no longer exists.'),
    );
  });

  test('undo names a started entry and does not write it', () async {
    final model = await picker();
    final first = BacklogPick.written(fixtureWritten.first);
    final second = BacklogPick.written(fixtureWritten[1]);

    await model.drop([first, second]);
    final at = bridge.written.indexWhere((e) => e.id == first.id);
    bridge.written[at] = writtenEntry(
      first.id,
      first.title,
      state: 'started',
      version: bridge.written[at].version,
    );
    final putsBefore = bridge.requests.where((r) => r.method == 'PUT').length;
    await model.undoDrop();

    final puts = bridge.requests
        .where((r) => r.method == 'PUT')
        .skip(putsBefore)
        .toList();
    expect(puts, hasLength(1));
    expect(model.outcome, startsWith('Reopened 1.'));
    expect(
      model.outcome,
      contains(
        'Not reopened: “${first.title}”, because work has started on it.',
      ),
    );
    expect(model.outcome, isNot(contains('factory conflict')));
  });

  test('undo names what it could not reopen', () async {
    final model = await picker();
    final first = BacklogPick.written(fixtureWritten.first);
    final second = BacklogPick.written(fixtureWritten[1]);

    await model.drop([first, second]);
    bridge.putFailures[first.id] = 409;
    await model.undoDrop();

    expect(model.outcome, startsWith('Reopened 1.'));
    expect(
      model.outcome,
      contains(
        'Not reopened: “${first.title}”, because it changed since it was read.',
      ),
    );
    expect(model.written.map((e) => e.id), contains(second.id));
    expect(model.written.map((e) => e.id), isNot(contains(first.id)));
  });

  test('choosing something ends the undo', () async {
    final model = await picker();
    await model.drop([BacklogPick.written(fixtureWritten.first)]);
    expect(model.canUndoDrop, isTrue);

    model.toggle(BacklogPick.written(fixtureWritten[1]));
    expect(model.canUndoDrop, isFalse);
  });

  test('a daemon with no notes route still offers what was written', () async {
    final model = await picker(backlog: FakeBacklog()..notesStatus = 404);

    expect(model.written.length, 3);
    expect(model.notesFailure, BacklogReadFailure.unsupported);
    expect(model.failure, isNull);
  });

  test(
    'a failed read says why, and a later one leaves what was read',
    () async {
      final gone = await picker(backlog: FakeBacklog()..unreachable = true);
      expect(gone.failure, BacklogReadFailure.unreachable);

      final model = await picker();
      bridge.failStatus = 503;
      await model.load();
      expect(model.written.length, 3);
      expect(model.failure, isNull);
      expect(model.staleSince, backlogNow);
    },
  );

  group('the box of a new thread', () {
    final one = BacklogPick.written(
      writtenEntry('w', 'Fork a thread', notes: 'From any message.'),
    );
    final notes = [
      for (final note in fixtureNotes.take(3)) BacklogPick.note(note),
    ];

    test('one written entry is sent as its title and notes', () {
      expect(backlogWording([one]), 'Fork a thread');
      expect(backlogBlock([one]), 'From any message.');
    });

    test('a note drops the factory\'s own lines and keeps where it is', () {
      expect(
        backlogWording([notes[1]]),
        'Fix this review note: Draft is copied twice on reconnect',
      );
      expect(
        backlogBlock([notes[1]]),
        'internal/app/tui/reconnect/model.go:74 · Nit\n\n'
        'The timer is stopped on the success path only.',
      );
    });

    test('several are counted and numbered', () {
      expect(backlogWording(notes), 'Fix these 3 review notes.');
      expect(
        backlogWording([one, notes.first]),
        'Work on these 2 backlog entries.',
      );
      expect(backlogBlock(notes), startsWith('1. The retry timer'));
      expect(backlogBlock(notes), contains('\n\n3. Comment names'));
      expect(backlogBlock(notes), contains('filed 2 times'));
    });

    test('what was typed is kept, and only the wording changes', () {
      final picks = BacklogPicks();
      final draft = ThreadViewState()..draft = 'Please be careful.';

      picks.set('p', notes);
      picks.word(draft, 'p');
      expect(draft.draft, 'Please be careful.\n\nFix these 3 review notes.');

      picks.remove('p', 'n-1');
      picks.word(draft, 'p');
      expect(draft.draft, 'Please be careful.\n\nFix these 2 review notes.');

      picks.set('p', const []);
      picks.word(draft, 'p');
      expect(draft.draft, 'Please be careful.');
    });

    test('wording the person rewrote is left as they wrote it', () {
      final picks = BacklogPicks();
      final draft = ThreadViewState();
      picks
        ..set('p', notes)
        ..word(draft, 'p');
      draft.draft = 'Fix the timer ones first.';

      picks
        ..remove('p', 'n-1')
        ..word(draft, 'p');
      expect(draft.draft, 'Fix the timer ones first.');
    });

    test('the choice is kept with the box and forgotten once sent', () {
      final kept = <String, String>{};
      BacklogPicks(write: (key, value) => kept[key] = value)
        ..set('p', notes)
        ..word(ThreadViewState(), 'p');

      final again = BacklogPicks(
        read: (key) => kept[key],
        write: (key, value) => kept[key] = value,
      );
      expect(again.of('p').map((p) => p.id), ['n-1', 'n-2', 'n-3']);
      expect(again.of('p').last.also, ['n-3b']);

      again.sent('p');
      expect(BacklogPicks(read: (key) => kept[key]).of('p'), isEmpty);
    });
  });
}
