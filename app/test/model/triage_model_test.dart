import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/attention.dart' show AskScope, AskSource;
import 'package:marshal_app/src/model/inbox_model.dart'
    show Ask, AskKind, AskState;
import 'package:marshal_app/src/model/now_model.dart';
import 'package:marshal_app/src/model/triage_model.dart';

/// The deck's order and position (Studio R6, T1, T6, T7).
void main() {
  NowEntry entry(
    String id, {
    String host = 'local',
    NowGroupKind kind = NowGroupKind.needsYou,
    Ask? ask,
  }) => NowEntry(
    host: host,
    id: id,
    kind: kind,
    title: 'Title $id',
    sentence: 'Sentence $id',
    ask: ask,
  );

  Ask askOf(String id, {AskState state = AskState.waiting}) => Ask(
    host: 'local',
    id: id,
    kind: AskKind.question,
    thread: null,
    title: 'Ask $id',
    body: '',
    actions: const [],
    since: DateTime.utc(2026, 12, 1),
    source: AskSource.fleet,
    project: '',
    scope: AskScope.everyone,
    state: state,
  );

  List<NowGroup> groupsOf({
    List<NowEntry> needs = const [],
    List<NowEntry> stopped = const [],
    List<NowEntry> running = const [],
    List<NowEntry> held = const [],
  }) => [
    if (needs.isNotEmpty) NowGroup(NowGroupKind.needsYou, needs),
    if (stopped.isNotEmpty) NowGroup(NowGroupKind.stopped, stopped),
    if (running.isNotEmpty) NowGroup(NowGroupKind.running, running),
    if (held.isNotEmpty) NowGroup(NowGroupKind.held, held),
  ];

  test('needs you comes before stopped', () {
    final model = TriageModel();
    model.update(
      groupsOf(
        stopped: [entry('s-1', kind: NowGroupKind.stopped)],
        needs: [entry('n-1')],
      ),
      loaded: true,
    );
    expect(model.deck.map((e) => e.id), ['n-1', 's-1']);
  });

  test('a held item is not in the deck', () {
    final model = TriageModel();
    model.update(
      groupsOf(
        needs: [entry('n-1')],
        held: [entry('h-1', kind: NowGroupKind.held)],
      ),
      loaded: true,
    );
    expect(model.deck.map((e) => e.id), ['n-1']);
  });

  test('skip moves the card to the end', () {
    final model = TriageModel();
    model.update(
      groupsOf(needs: [entry('a'), entry('b'), entry('c')]),
      loaded: true,
    );
    expect(model.current?.id, 'a');
    model.skip();
    expect(model.deck.map((e) => e.id), ['b', 'c', 'a']);
    expect(model.current?.id, 'b');
  });

  test('a skipped card stays last after an update', () {
    final model = TriageModel();
    model.update(
      groupsOf(needs: [entry('a'), entry('b'), entry('c')]),
      loaded: true,
    );
    model.skip();
    model.update(
      groupsOf(needs: [entry('d'), entry('a'), entry('b'), entry('c')]),
      loaded: true,
    );
    expect(model.deck.map((e) => e.id), ['d', 'b', 'c', 'a']);
    expect(model.current?.id, 'b');
  });

  test('an answer elsewhere moves on with a notice', () {
    final model = TriageModel();
    model.update(groupsOf(needs: [entry('a'), entry('b')]), loaded: true);
    expect(model.current?.id, 'a');
    model.update(groupsOf(needs: [entry('b')]), loaded: true);
    expect(model.current?.id, 'b');
    expect(model.notice, 'That was answered elsewhere.');
    model.next();
    expect(model.notice, isNull);
  });

  test('a card acted on here leaves with no notice', () {
    final model = TriageModel();
    model.update(groupsOf(needs: [entry('a'), entry('b')]), loaded: true);
    model.acted(model.current!);
    model.update(groupsOf(needs: [entry('b')]), loaded: true);
    expect(model.current?.id, 'b');
    expect(model.notice, isNull);
  });

  test('a refused answer keeps the card', () {
    final model = TriageModel();
    model.update(
      groupsOf(
        needs: [
          entry('a', ask: askOf('a')),
          entry('b'),
        ],
      ),
      loaded: true,
    );
    final a = model.current!;
    model.acted(a);
    model.update(
      groupsOf(
        needs: [
          entry('a', ask: askOf('a', state: AskState.failed)),
          entry('b'),
        ],
      ),
      loaded: true,
    );
    expect(model.current?.id, 'a');
    expect(model.deck.map((e) => e.id), ['a', 'b']);
    expect(model.notice, isNull);
    // The refused answer was not this device's to keep quiet about: when the
    // card leaves now, it says so.
    model.update(groupsOf(needs: [entry('b')]), loaded: true);
    expect(model.current?.id, 'b');
    expect(model.notice, 'That was answered elsewhere.');
  });

  test('openAt waits for the fleet', () {
    final model = TriageModel();
    model.update(const [], loaded: false);
    model.openAt('local', 'b');
    expect(model.current, isNull);
    model.update(
      groupsOf(needs: [entry('a'), entry('b'), entry('c')]),
      loaded: true,
    );
    expect(model.current?.id, 'b');
  });

  test('openAt finds an item by its id', () {
    final model = TriageModel();
    model.update(
      groupsOf(needs: [entry('a'), entry('b')], stopped: [entry('s-1')]),
      loaded: true,
    );
    model.openAt('local', 's-1');
    expect(model.current?.id, 's-1');
    expect(model.takeMissing(), isNull);
  });

  test('a link the deck does not hold is missing, once', () {
    final model = TriageModel();
    model.update(groupsOf(needs: [entry('a')]), loaded: true);
    model.openAt('local', 'gone');
    expect(model.takeMissing(), (host: 'local', id: 'gone'));
    expect(model.takeMissing(), isNull);
    expect(model.current?.id, 'a');
  });

  test('restart forgets what was skipped', () {
    final model = TriageModel();
    model.update(
      groupsOf(needs: [entry('a'), entry('b'), entry('c')]),
      loaded: true,
    );
    model.skip();
    expect(model.deck.last.id, 'a');
    model.restart();
    expect(model.deck.map((e) => e.id), ['a', 'b', 'c']);
    expect(model.current?.id, 'a');
    expect(model.notice, isNull);
  });
}
