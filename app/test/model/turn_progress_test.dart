import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/model/turn_progress.dart';

StackStore _store(List<WireNode> nodes) => StackStore.seeded(
  StackSnapshot(
    sessionID: 'sess-progress',
    rev: 1,
    roots: const ['turn:1'],
    nodes: nodes,
  ),
);

WireNode _turn(List<String> children) =>
    WireNode(id: 'turn:1', kind: 'turn', children: children);

const _prompt = WireNode(
  id: 'msg:1',
  kind: 'message',
  parent: 'turn:1',
  message: WireMessage(role: 'user', content: 'Check it.'),
);

WireNode _step(
  String id, {
  bool live = false,
  List<String> calls = const [],
  String? rest,
}) => WireNode(
  id: id,
  kind: 'step',
  parent: 'turn:1',
  live: live,
  children: calls,
  step: WireStep(
    headline: 'Looking',
    rest: rest,
    startedAt: 1000,
    endedAt: live ? null : 2000,
    narration: rest == null ? null : [rest],
  ),
);

WireNode _runningCall(
  String id, {
  required String target,
  String? verb,
  String? display,
  String? output,
  String? callID,
  int? startedAt,
}) => WireNode(
  id: id,
  kind: 'tool',
  parent: 'step:1',
  tool: WireTool(
    name: 'shell.run',
    display: display ?? 'Run command',
    verb: verb,
    running: WireRunning(
      callID: callID ?? id,
      subject: target,
      output: output,
      startedAt: startedAt,
    ),
  ),
);

Outgoing _out(OutgoingState state, {bool steer = false}) {
  final out = Outgoing(
    text: 'hello',
    steer: steer,
    at: DateTime.utc(2026, 12, 28, 9, 0, 0),
  );
  out.state = state;
  return out;
}

void main() {
  test('nothing is said when no turn runs', () {
    final store = _store([
      _turn(['msg:1']),
      _prompt,
    ]);
    expect(turnProgress(store, running: false), isNull);
  });

  test('nothing is said while a question waits', () {
    final store = _store([
      _turn(['msg:1', 'step:1']),
      _prompt,
      _step('step:1', live: true, rest: 'Writing it now.'),
    ]);
    expect(turnProgress(store, running: true, asking: true), isNull);
  });

  test('a message still being sent says nothing here', () {
    final store = _store([
      _turn(['msg:1']),
      _prompt,
    ]);
    final outgoing = [_out(OutgoingState.sending)];
    expect(turnProgress(store, running: false, outgoing: outgoing), isNull);
    // A steer is its own words' business too.
    final steer = [_out(OutgoingState.sent, steer: true)];
    expect(turnProgress(store, running: false, outgoing: steer), isNull);
  });

  test('a message that was taken starts the agent', () {
    final sent = DateTime.utc(2026, 12, 28, 9, 0, 5);
    final out = Outgoing(text: 'hello', steer: false, at: sent)
      ..state = OutgoingState.sent;
    final progress = turnProgress(null, running: false, outgoing: [out]);
    expect(progress?.kind, ProgressKind.starting);
    expect(progress?.words, 'Starting the agent');
    expect(progress?.startedAt, sent);
  });

  test('a lost connection never says thinking', () {
    final store = _store([
      _turn(['msg:1', 'think:live']),
      _prompt,
      const WireNode(
        id: 'think:live',
        kind: 'thinking',
        thinking: WireThinking(text: 'weighing it', startedAt: 1000),
      ),
    ]);
    final progress = turnProgress(store, running: true, connected: false);
    expect(progress?.kind, ProgressKind.reconnecting);
    expect(progress?.words, 'Reconnecting. Marshal keeps working');
    final external = turnProgress(
      store,
      running: true,
      connected: false,
      external: true,
    );
    expect(external?.words, 'Reconnecting. The agent keeps working');
  });

  test('the running call is named with its latest line', () {
    final started = DateTime.fromMillisecondsSinceEpoch(5000);
    final store = _store([
      _turn(['msg:1', 'step:1']),
      _prompt,
      _step('step:1', live: true, calls: ['tool:1']),
      _runningCall(
        'tool:1',
        target: 'go test ./web',
        verb: 'Run',
        output: 'ok marshal/internal\n=== RUN TestX\n\n',
        callID: 'c-1',
        startedAt: 5000,
      ),
    ]);
    final progress = turnProgress(store, running: true)!;
    expect(progress.kind, ProgressKind.running);
    expect(progress.words, 'Run go test ./web');
    expect(progress.key, 'c-1');
    expect(progress.startedAt, started);
    expect(progress.detail, '=== RUN TestX');
  });

  test('several running calls are counted', () {
    final store = _store([
      _turn(['msg:1', 'step:1']),
      _prompt,
      _step('step:1', live: true, calls: ['tool:1', 'tool:2', 'tool:3']),
      _runningCall('tool:1', target: 'a', verb: 'read'),
      _runningCall('tool:2', target: 'b', verb: 'read'),
      _runningCall('tool:3', target: 'c', verb: 'read'),
    ]);
    final progress = turnProgress(store, running: true)!;
    expect(progress.words, 'read c and 2 more');
  });

  test('a subagent’s call is not this agent’s', () {
    final store = _store([
      _turn(['msg:1', 'step:1']),
      _prompt,
      _step('step:1', live: true, calls: ['tool:launch']),
      // The subagent's own call hangs under the launch that started it, not
      // beside the step: it is the subagent's work, not this agent's.
      const WireNode(
        id: 'tool:launch',
        kind: 'tool',
        parent: 'step:1',
        children: ['tool:sub'],
        tool: WireTool(name: 'agent.run', display: 'Run an agent'),
      ),
      const WireNode(
        id: 'tool:sub',
        kind: 'tool',
        parent: 'tool:launch',
        tool: WireTool(
          name: 'shell.run',
          display: 'Run command',
          running: WireRunning(callID: 'sub-1', subject: 'subagent work'),
        ),
      ),
    ]);
    final progress = turnProgress(store, running: true)!;
    expect(progress.kind, ProgressKind.waiting);
    expect(progress.words, 'Waiting for the model');
  });

  test('a call at the turn’s own level is this agent’s', () {
    final store = _store([
      _turn(['msg:1', 'step:1', 'tool:1']),
      _prompt,
      _step('step:1'),
      // A stray active call stands beside the steps rather than inside one.
      WireNode(
        id: 'tool:1',
        kind: 'tool',
        parent: 'turn:1',
        tool: const WireTool(
          name: 'shell.run',
          display: 'Run command',
          verb: 'Run',
          running: WireRunning(
            callID: 'c-1',
            subject: 'go test ./app',
            startedAt: 5000,
          ),
        ),
      ),
    ]);
    final progress = turnProgress(store, running: true)!;
    expect(progress.kind, ProgressKind.running);
    expect(progress.words, 'Run go test ./app');
    expect(progress.key, 'c-1');
    expect(progress.startedAt, DateTime.fromMillisecondsSinceEpoch(5000));
  });

  test('the live step’s call is named, not an earlier step’s', () {
    final store = _store([
      _turn(['msg:1', 'step:1', 'step:2']),
      _prompt,
      const WireNode(
        id: 'step:1',
        kind: 'step',
        parent: 'turn:1',
        children: ['tool:old'],
        step: WireStep(headline: 'Old', startedAt: 1000, endedAt: 2000),
      ),
      const WireNode(
        id: 'step:2',
        kind: 'step',
        parent: 'turn:1',
        live: true,
        children: ['tool:new'],
        step: WireStep(headline: 'Now', startedAt: 3000),
      ),
      const WireNode(
        id: 'tool:old',
        kind: 'tool',
        parent: 'step:1',
        tool: WireTool(
          name: 'shell.run',
          display: 'Run command',
          verb: 'Run',
          running: WireRunning(callID: 'old-1', subject: 'first'),
        ),
      ),
      const WireNode(
        id: 'tool:new',
        kind: 'tool',
        parent: 'step:2',
        tool: WireTool(
          name: 'shell.run',
          display: 'Run command',
          verb: 'Run',
          running: WireRunning(callID: 'new-1', subject: 'second'),
        ),
      ),
    ]);
    final progress = turnProgress(store, running: true)!;
    expect(progress.kind, ProgressKind.running);
    expect(progress.words, 'Run second and 1 more');
    expect(progress.key, 'new-1');
  });

  test('live thinking says thinking', () {
    final started = DateTime.fromMillisecondsSinceEpoch(7000);
    final store = _store([
      _turn(['msg:1', 'think:live']),
      _prompt,
      const WireNode(
        id: 'think:live',
        kind: 'thinking',
        thinking: WireThinking(text: 'weighing it', startedAt: 7000),
      ),
    ]);
    final progress = turnProgress(store, running: true)!;
    expect(progress.kind, ProgressKind.thinking);
    expect(progress.words, 'Thinking');
    expect(progress.startedAt, started);
  });

  test('a step with words and no calls is writing', () {
    final store = _store([
      _turn(['msg:1', 'step:1']),
      _prompt,
      _step('step:1', live: true, rest: 'The narrow one comes next.'),
    ]);
    final progress = turnProgress(store, running: true)!;
    expect(progress.kind, ProgressKind.writing);
    expect(progress.words, 'Writing');
    expect(progress.key, 'step:1');
  });

  test(
    'between steps Marshal waits for the model and an outside agent works',
    () {
      final store = _store([
        _turn(['msg:1', 'step:1']),
        _prompt,
        _step('step:1'),
      ]);
      final own = turnProgress(store, running: true)!;
      expect(own.kind, ProgressKind.waiting);
      expect(own.words, 'Waiting for the model');
      final outside = turnProgress(store, running: true, external: true)!;
      expect(outside.kind, ProgressKind.working);
      expect(outside.words, 'Working');
    },
  );

  test('the clock keeps a start across news of the same thing', () {
    final clock = ProgressClock();
    final at = DateTime.utc(2026, 12, 28, 10, 0, 0);
    const progress = TurnProgress(ProgressKind.waiting, 'Waiting');
    clock.take(progress, rev: 1, at: at);
    expect(clock.since, isNull);
    clock.take(progress, rev: 2, at: at.add(const Duration(seconds: 10)));
    expect(clock.since, isNull);
    final started = TurnProgress(
      ProgressKind.running,
      'read a',
      key: 'c-1',
      startedAt: at,
    );
    clock.take(started, rev: 3, at: at.add(const Duration(seconds: 20)));
    expect(clock.since, at);
    clock.take(started, rev: 4, at: at.add(const Duration(minutes: 2)));
    expect(clock.since, at);
  });

  test(
    'a page opened in the middle knows no start until something changes',
    () {
      final clock = ProgressClock();
      final at = DateTime.utc(2026, 12, 28, 10, 0, 0);
      const waiting = TurnProgress(ProgressKind.waiting, 'Waiting');
      clock.take(waiting, rev: 1, at: at);
      expect(clock.since, isNull);
      clock.take(
        const TurnProgress(
          ProgressKind.thinking,
          'Thinking',
          key: 'think:live',
        ),
        rev: 2,
        at: at.add(const Duration(seconds: 5)),
      );
      expect(clock.since, at.add(const Duration(seconds: 5)));
      clock.take(null, rev: 3, at: at);
      expect(clock.since, isNull);
    },
  );

  test('thirty seconds without news is slow, and news ends it', () {
    final clock = ProgressClock();
    final at = DateTime.utc(2026, 12, 28, 10, 0, 0);
    const waiting = TurnProgress(ProgressKind.waiting, 'Waiting');
    clock.take(waiting, rev: 1, at: at);
    expect(clock.slowAt(at.add(const Duration(seconds: 29))), isFalse);
    expect(clock.slowAt(at.add(const Duration(seconds: 30))), isTrue);
    clock.take(waiting, rev: 2, at: at.add(const Duration(seconds: 31)));
    expect(clock.slowAt(at.add(const Duration(seconds: 31))), isFalse);
  });

  test('a lost connection has no start to count from', () {
    final clock = ProgressClock();
    final at = DateTime.utc(2026, 12, 28, 10, 0, 0);
    clock.take(
      const TurnProgress(
        ProgressKind.running,
        'Run go test',
        key: 'c-1',
        startedAt: null,
      ),
      rev: 1,
      at: at,
    );
    // A page that opened mid-run knows no start; a change to reconnecting
    // must not invent one.
    expect(clock.since, isNull);
    clock.take(
      const TurnProgress(ProgressKind.reconnecting, 'Reconnecting'),
      rev: 2,
      at: at.add(const Duration(seconds: 5)),
    );
    expect(clock.since, isNull);
  });

  test('a start known later is still adopted', () {
    final clock = ProgressClock();
    final at = DateTime.utc(2026, 12, 28, 10, 0, 0);
    clock.take(
      const TurnProgress(ProgressKind.thinking, 'Thinking', key: 'think:live'),
      rev: 1,
      at: at,
    );
    expect(clock.since, isNull);
    final started = at.subtract(const Duration(seconds: 3));
    clock.take(
      TurnProgress(
        ProgressKind.thinking,
        'Thinking',
        key: 'think:live',
        startedAt: started,
      ),
      rev: 2,
      at: at.add(const Duration(seconds: 1)),
    );
    expect(clock.since, started);
  });

  test('the time left to slow counts from the last news', () {
    final clock = ProgressClock();
    final at = DateTime.utc(2026, 12, 28, 10, 0, 0);
    const waiting = TurnProgress(ProgressKind.waiting, 'Waiting');
    clock.take(waiting, rev: 1, at: at);
    expect(clock.remainingToSlow(at), ProgressClock.slowAfter);
    expect(
      clock.remainingToSlow(at.add(const Duration(seconds: 10))),
      const Duration(seconds: 20),
    );
    expect(
      clock.remainingToSlow(at.add(const Duration(seconds: 30))),
      Duration.zero,
    );
    // A running call is never slow, so it has no time left to slow.
    final call = ProgressClock();
    call.take(
      const TurnProgress(ProgressKind.running, 'Run go test', key: 'c-1'),
      rev: 1,
      at: at,
    );
    expect(call.remainingToSlow(at.add(const Duration(minutes: 5))), isNull);
  });

  test('only waiting for the model is slow', () {
    final clock = ProgressClock();
    final at = DateTime.utc(2026, 12, 28, 10, 0, 0);
    clock.take(
      const TurnProgress(ProgressKind.running, 'Run go test', key: 'c-1'),
      rev: 1,
      at: at,
    );
    expect(clock.slowAt(at.add(const Duration(minutes: 5))), isFalse);
  });
}
