import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/transcript_activity.dart';

WireNode _read(String id, String parent, {String target = 'a.go'}) => WireNode(
  id: id,
  kind: 'tool',
  parent: parent,
  tool: WireTool(
    name: 'file.read',
    display: 'Read file',
    verb: 'read',
    calls: [WireCall(callID: 'call-$id', target: target, durationMs: 5)],
  ),
);

WireNode _command(
  String id,
  String parent, {
  String target = 'go test ./...',
  int? exitCode,
  int? durationMs = 10,
  bool? failed,
  String? error,
  String? risk,
  String? approval,
  String? killedReason,
  String? role,
}) => WireNode(
  id: id,
  kind: 'tool',
  parent: parent,
  tool: WireTool(
    name: 'shell.run',
    display: 'Run command',
    verb: 'shell',
    calls: [
      WireCall(
        callID: 'call-$id',
        target: target,
        exitCode: exitCode,
        durationMs: durationMs,
        failed: failed,
        error: error,
        risk: risk,
        approval: approval,
        killedReason: killedReason,
        role: role,
      ),
    ],
  ),
);

WireNode _search(String id, String parent, {String target = 'TODO'}) =>
    WireNode(
      id: id,
      kind: 'tool',
      parent: parent,
      tool: WireTool(
        name: 'repo.search',
        display: 'Search repo',
        verb: 'search',
        calls: [WireCall(callID: 'call-$id', target: target, durationMs: 3)],
      ),
    );

WireNode _launch(String id, String parent, int child) => WireNode(
  id: id,
  kind: 'tool',
  parent: parent,
  tool: WireTool(
    name: 'agent.run',
    display: 'Run subagent',
    verb: 'ran',
    subagentID: child,
    calls: [WireCall(callID: 'call-$id', target: 'the scan')],
  ),
);

WireNode _backgroundCommand(
  String id,
  String parent, {
  String job = 'job-3',
  String target = 'scripts/test.sh',
  int? durationMs = 10,
}) => WireNode(
  id: id,
  kind: 'tool',
  parent: parent,
  tool: WireTool(
    name: 'shell.run',
    display: 'Run command',
    verb: 'shell',
    calls: [
      WireCall(
        callID: 'call-$id',
        target: target,
        durationMs: durationMs,
        jobID: job,
      ),
    ],
  ),
);

WireNode _step(String id, String turn, List<String> children) => WireNode(
  id: id,
  kind: 'step',
  parent: turn,
  children: children,
  step: const WireStep(headline: 'Did one thing'),
);

WireNode _turn(String id, List<String> children) =>
    WireNode(id: id, kind: 'turn', children: children);

WireNode _message(
  String id,
  String parent,
  String role,
  String content, {
  String? contentType,
}) => WireNode(
  id: id,
  kind: 'message',
  parent: parent,
  message: WireMessage(role: role, content: content, contentType: contentType),
);

WireNode _liveCommand(String id, String parent) => WireNode(
  id: id,
  kind: 'tool',
  parent: parent,
  tool: const WireTool(
    name: 'shell.run',
    display: 'Run command',
    verb: 'shell',
    running: WireRunning(subject: 'scripts/test.sh', startedAt: 100),
  ),
);

StackStore _store(List<WireNode> nodes) {
  final byParent = <String, List<String>>{};
  for (final node in nodes) {
    final parent = node.parent;
    if (parent != null) byParent.putIfAbsent(parent, () => []).add(node.id);
  }
  WireNode withChildren(WireNode node) {
    final derived = byParent[node.id];
    final merged = <String>[...?node.children];
    for (final id in derived ?? const <String>[]) {
      if (!merged.contains(id)) merged.add(id);
    }
    return WireNode(
      id: node.id,
      kind: node.kind,
      parent: node.parent,
      children: merged.isEmpty ? node.children : merged,
      live: node.live,
      version: node.version,
      step: node.step,
      tool: node.tool,
      message: node.message,
      thinking: node.thinking,
      runEvent: node.runEvent,
      completion: node.completion,
      plan: node.plan,
      receipt: node.receipt,
      band: node.band,
    );
  }

  final all = [
    withChildren(_turn('turn:1', const ['step:1'])),
    for (final node in nodes) withChildren(node),
  ];
  final roots = [
    for (final node in all)
      if (node.parent == null) node.id,
  ];
  return StackStore.seeded(
    StackSnapshot(sessionID: 's-1', rev: 1, roots: roots, nodes: all),
  );
}

void main() {
  test('adjacent reads in one beat aggregate with counts and child IDs', () {
    final store = _store([
      _step('step:1', 'turn:1', ['tool:1', 'tool:2', 'tool:3']),
      _read('tool:1', 'step:1', target: 'a.go'),
      _read('tool:2', 'step:1', target: 'a.go'),
      _read('tool:3', 'step:1', target: 'b.go'),
    ]);
    final ids = ['step:1', 'tool:1', 'tool:2', 'tool:3'];
    final groups = projectActivity(store, ids);

    // The step is its own single group; the three reads are one group.
    expect(groups.map((g) => g.kind), [
      ActivityKind.single,
      ActivityKind.reads,
    ]);
    final reads = groups.last;
    expect(reads.ids, ['tool:1', 'tool:2', 'tool:3']);
    expect(reads.count, 3);
    expect(reads.firstIndex, 1);
    expect(reads.lastIndex, 3);
    expect(reads.firstId, 'tool:1');
    expect(reads.lastId, 'tool:3');
    expect(reads.childIds, isEmpty);
    expect(activitySummary(reads), '3 reads');
    expect(flattenActivity(groups), ids);

    store.dispose();
  });

  test('interleaving breaks the run: read, command, read', () {
    final store = _store([
      WireNode(
        id: 'step:1',
        kind: 'step',
        parent: 'turn:1',
        step: const WireStep(headline: 'Did one thing'),
      ),
      _read('tool:1', 'step:1'),
      _command('tool:2', 'step:1'),
      _read('tool:3', 'step:1'),
    ]);
    final ids = ['step:1', 'tool:1', 'tool:2', 'tool:3'];
    final groups = projectActivity(store, ids);

    // Same kind only: the interleaved command is its own group.
    expect(groups.map((g) => g.kind), [
      ActivityKind.single,
      ActivityKind.reads,
      ActivityKind.commands,
      ActivityKind.reads,
    ]);
    expect(groups[1].ids, ['tool:1']);
    expect(groups[2].ids, ['tool:2']);
    expect(groups[3].ids, ['tool:3']);
    expect(flattenActivity(groups), ids);

    store.dispose();
  });

  test('steering is a boundary and a steer is not a failure', () {
    final store = _store([
      WireNode(
        id: 'step:1',
        kind: 'step',
        parent: 'turn:1',
        step: const WireStep(headline: 'Did one thing'),
      ),
      _read('tool:1', 'step:1'),
      _read('tool:2', 'step:1'),
      _message(
        'msg:1',
        'step:1',
        'user',
        '[user steering, mid-turn]: stop and do this',
        contentType: 'steering',
      ),
      _read('tool:3', 'step:1'),
      _read('tool:4', 'step:1'),
    ]);
    final ids = ['step:1', 'tool:1', 'tool:2', 'msg:1', 'tool:3', 'tool:4'];
    final groups = projectActivity(store, ids);

    // The steer splits the reads and is never a failure.
    expect(groups.map((g) => g.kind), [
      ActivityKind.single,
      ActivityKind.reads,
      ActivityKind.single,
      ActivityKind.reads,
    ]);
    final steer = groups[2];
    expect(steer.steering, isTrue);
    expect(steer.failure, isFalse);
    expect(steer.ids, ['msg:1']);
    expect(flattenActivity(groups), ids);

    store.dispose();
  });

  test('pending requests, failures and risks are boundaries', () {
    final store = _store([
      WireNode(
        id: 'step:1',
        kind: 'step',
        parent: 'turn:1',
        step: const WireStep(headline: 'Did one thing'),
      ),
      _command('tool:1', 'step:1'),
      _liveCommand('tool:2', 'step:1'),
      _command('tool:3', 'step:1'),
      _command('tool:4', 'step:1', failed: true, error: 'boom'),
      _command('tool:5', 'step:1'),
      _command('tool:6', 'step:1', approval: 'pending'),
      _command('tool:7', 'step:1'),
      _command('tool:8', 'step:1', risk: 'destructive'),
    ]);
    final ids = [
      'step:1',
      'tool:1',
      'tool:2',
      'tool:3',
      'tool:4',
      'tool:5',
      'tool:6',
      'tool:7',
      'tool:8',
    ];
    final groups = projectActivity(store, ids);

    // No command group crosses a pending request, a failure, an approval or a
    // risk: each boundary is its own single group.
    for (final group in groups.where((g) => g.kind == ActivityKind.commands)) {
      expect(group.ids.length, 1, reason: 'a command group crossed a boundary');
    }
    expect(groups[2].pending, isTrue, reason: 'the running call is pending');
    expect(groups[4].failure, isTrue, reason: 'the error is a failure');
    expect(groups[6].approval, isTrue, reason: 'the approval is a boundary');
    expect(groups[8].risk, isTrue, reason: 'the destructive call is a risk');
    expect(flattenActivity(groups), ids);

    store.dispose();
  });

  test('a nonzero exit is a failure boundary, not a command group', () {
    final store = _store([
      WireNode(
        id: 'step:1',
        kind: 'step',
        parent: 'turn:1',
        step: const WireStep(headline: 'Did one thing'),
      ),
      _command('tool:1', 'step:1'),
      _command('tool:2', 'step:1', exitCode: 1),
      _command('tool:3', 'step:1'),
    ]);
    final ids = ['step:1', 'tool:1', 'tool:2', 'tool:3'];
    final groups = projectActivity(store, ids);

    expect(groups[2].failure, isTrue);
    expect(groups[2].kind, ActivityKind.single);
    expect(groups[2].ids, ['tool:2']);
    expect(groups[1].ids, ['tool:1']);
    expect(groups[3].ids, ['tool:3']);
    expect(flattenActivity(groups), ids);

    store.dispose();
  });

  test('a changed speaker is a boundary within a beat', () {
    WireNode command(String id, String role) => WireNode(
      id: id,
      kind: 'tool',
      parent: 'step:1',
      tool: WireTool(
        name: 'shell.run',
        display: 'Run command',
        verb: 'shell',
        calls: [WireCall(callID: 'call-$id', target: 'go test', role: role)],
      ),
    );
    final store = _store([
      WireNode(
        id: 'step:1',
        kind: 'step',
        parent: 'turn:1',
        step: const WireStep(headline: 'Did one thing'),
      ),
      command('tool:1', 'implementer'),
      command('tool:2', 'implementer'),
      command('tool:3', 'reviewer'),
      command('tool:4', 'reviewer'),
    ]);
    final ids = ['step:1', 'tool:1', 'tool:2', 'tool:3', 'tool:4'];
    final groups = projectActivity(store, ids);

    expect(groups.map((g) => g.ids), [
      ['step:1'],
      ['tool:1', 'tool:2'],
      ['tool:3', 'tool:4'],
    ]);
    expect(groups[1].role, 'implementer');
    expect(groups[2].role, 'reviewer');
    expect(flattenActivity(groups), ids);

    store.dispose();
  });

  test('two launches with one child ID group; another child ID does not', () {
    final store = _store([
      WireNode(
        id: 'step:1',
        kind: 'step',
        parent: 'turn:1',
        step: const WireStep(headline: 'Did one thing'),
      ),
      _launch('tool:1', 'step:1', 7),
      _launch('tool:2', 'step:1', 7),
      _launch('tool:3', 'step:1', 8),
    ]);
    final ids = ['step:1', 'tool:1', 'tool:2', 'tool:3'];
    final groups = projectActivity(store, ids);

    expect(groups.map((g) => g.kind), [
      ActivityKind.single,
      ActivityKind.launches,
      ActivityKind.launches,
    ]);
    final launches = groups[1];
    expect(launches.ids, ['tool:1', 'tool:2']);
    expect(launches.count, 2);
    expect(launches.childIds, {7});
    expect(groups[2].childIds, {8});
    expect(groups[2].count, 1);
    expect(flattenActivity(groups), ids);

    store.dispose();
  });

  test('a background job call is a command, not a launch', () {
    final store = _store([
      WireNode(
        id: 'step:1',
        kind: 'step',
        parent: 'turn:1',
        step: const WireStep(headline: 'Did one thing'),
      ),
      _command('tool:1', 'step:1'),
      _backgroundCommand('tool:2', 'step:1', job: 'job-3'),
      _command('tool:3', 'step:1'),
    ]);
    final ids = ['step:1', 'tool:1', 'tool:2', 'tool:3'];
    final groups = projectActivity(store, ids);

    // The background call is a command of the same kind: it neither splits
    // the run nor becomes a launch with no child ID.
    expect(groups.map((g) => g.kind), [
      ActivityKind.single,
      ActivityKind.commands,
    ]);
    final commands = groups.last;
    expect(commands.ids, ['tool:1', 'tool:2', 'tool:3']);
    expect(commands.count, 3);
    expect(commands.jobIds, {'job-3'});
    expect(commands.childIds, isEmpty);
    expect(flattenActivity(groups), ids);

    store.dispose();
  });

  test('two background job calls with one job ID group by kind', () {
    final store = _store([
      WireNode(
        id: 'step:1',
        kind: 'step',
        parent: 'turn:1',
        step: const WireStep(headline: 'Did one thing'),
      ),
      _backgroundCommand('tool:1', 'step:1', job: 'job-4'),
      _backgroundCommand('tool:2', 'step:1', job: 'job-4'),
    ]);
    final ids = ['step:1', 'tool:1', 'tool:2'];
    final groups = projectActivity(store, ids);

    // The two background calls aggregate as commands and carry the job ID
    // distinctly from a subagent child ID.
    expect(groups.map((g) => g.kind), [
      ActivityKind.single,
      ActivityKind.commands,
    ]);
    final commands = groups.last;
    expect(commands.ids, ['tool:1', 'tool:2']);
    expect(commands.count, 2);
    expect(commands.jobIds, {'job-4'});
    expect(commands.childIds, isEmpty);
    expect(flattenActivity(groups), ids);

    store.dispose();
  });

  test('completions are boundaries and group launch rows stay apart', () {
    final store = _store([
      WireNode(
        id: 'step:1',
        kind: 'step',
        parent: 'turn:1',
        step: const WireStep(headline: 'Did one thing'),
      ),
      _launch('tool:1', 'step:1', 7),
      WireNode(
        id: 'completion:1',
        kind: 'completion',
        parent: 'turn:1',
        completion: const WireCompletion(
          source: 'subagent',
          id: 'sub-7',
          subagentID: 7,
          label: 'Subagent',
          outcome: 'failed',
          failed: true,
        ),
      ),
      _launch('tool:2', 'step:1', 7),
    ]);
    final ids = ['step:1', 'tool:1', 'completion:1', 'tool:2'];
    final groups = projectActivity(store, ids);

    expect(groups[2].ids, ['completion:1']);
    expect(groups[2].failure, isTrue);
    // The completion is a boundary, so the launches do not group across it.
    expect(groups[1].kind, ActivityKind.launches);
    expect(groups[3].kind, ActivityKind.launches);
    expect(flattenActivity(groups), ids);

    store.dispose();
  });

  test('a user interruption is not a failure', () {
    final store = _store([
      WireNode(
        id: 'step:1',
        kind: 'step',
        parent: 'turn:1',
        step: const WireStep(headline: 'Did one thing'),
      ),
      WireNode(
        id: 'completion:1',
        kind: 'completion',
        parent: 'turn:1',
        completion: const WireCompletion(
          source: 'turn',
          id: 'turn-1',
          label: 'Turn',
          outcome: 'cancelled',
          failed: true,
          stopCause: 'user',
        ),
      ),
    ]);
    final groups = projectActivity(store, ['step:1', 'completion:1']);

    final interrupted = groups[1];
    expect(interrupted.interrupted, isTrue);
    expect(interrupted.failure, isFalse);

    store.dispose();
  });

  test('missing duration stays unknown rather than zero', () {
    final store = _store([
      WireNode(
        id: 'step:1',
        kind: 'step',
        parent: 'turn:1',
        step: const WireStep(headline: 'Did one thing'),
      ),
      _command('tool:1', 'step:1', durationMs: null),
      _command('tool:2', 'step:1', durationMs: 10),
    ]);
    final groups = projectActivity(store, ['step:1', 'tool:1', 'tool:2']);

    // A missing duration leaves the group's total unknown, never 10.
    expect(groups[1].kind, ActivityKind.commands);
    expect(groups[1].durationMs, isNull);
    expect(groups[1].ids, ['tool:1', 'tool:2']);

    store.dispose();
  });

  test('equivalent consecutive diagnostics coalesce by cause and resource', () {
    const warning =
        'Snapshot not recorded for acme-app (unrecorded): the repository is '
        'larger than the limit.\n'
        'No rollback snapshot was recorded, so the tool may proceed WITHOUT a '
        'rollback snapshot.\n'
        'Recover: raise snapshot.max_bytes.';
    final store = _store([
      WireNode(
        id: 'step:1',
        kind: 'step',
        parent: 'turn:1',
        step: const WireStep(headline: 'Did one thing'),
      ),
      _message('msg:1', 'step:1', 'system', warning),
      _message('msg:2', 'step:1', 'system', warning),
      WireNode(
        id: 'run:1',
        kind: 'runEvent',
        parent: 'step:1',
        runEvent: const WireRunEvent(
          kind: 'verifyFailed',
          title: 'go test',
          detail: 'timeout',
          severity: 'error',
          at: 100,
        ),
      ),
      WireNode(
        id: 'run:2',
        kind: 'runEvent',
        parent: 'step:1',
        runEvent: const WireRunEvent(
          kind: 'verifyFailed',
          title: 'go test',
          detail: 'timeout',
          severity: 'error',
          at: 200,
        ),
      ),
    ]);
    final ids = ['step:1', 'msg:1', 'msg:2', 'run:1', 'run:2'];
    final groups = projectActivity(store, ids);

    // The two snapshot warnings are one group with its count and occurrence
    // details, and the rollback loss and recovery guidance survive.
    expect(groups[1].kind, ActivityKind.diagnostics);
    expect(groups[1].ids, ['msg:1', 'msg:2']);
    expect(groups[1].count, 2);
    expect(groups[1].resource, 'acme-app');
    expect(groups[1].rollbackLoss, isTrue);
    expect(groups[1].rollbackLine, contains('No rollback snapshot'));
    expect(groups[1].recovery, 'Recover: raise snapshot.max_bytes.');
    expect(groups[1].firstAt, isNull);

    // The two verify failures have the same cause and resource, so they
    // coalesce with their first and last occurrence times.
    expect(groups[2].kind, ActivityKind.diagnostics);
    expect(groups[2].ids, ['run:1', 'run:2']);
    expect(groups[2].count, 2);
    expect(groups[2].resource, 'go test');
    expect(groups[2].firstAt, 100);
    expect(groups[2].lastAt, 200);
    expect(flattenActivity(groups), ids);

    store.dispose();
  });

  test('unrelated timeout causes are not collapsed silently', () {
    WireNode failure(String id, String title, String detail, String cause) =>
        WireNode(
          id: id,
          kind: 'runEvent',
          parent: 'step:1',
          runEvent: WireRunEvent(
            kind: 'verifyFailed',
            title: title,
            detail: detail,
            severity: 'error',
            body: cause,
            at: 100,
          ),
        );
    final store = _store([
      WireNode(
        id: 'step:1',
        kind: 'step',
        parent: 'turn:1',
        step: const WireStep(headline: 'Did one thing'),
      ),
      failure('run:1', 'go test', 'timeout', 'the runner timed out'),
      failure('run:2', 'go test', 'timeout', 'the sandbox timed out'),
      failure('run:3', 'go test', 'exit 1', 'the tests failed'),
      failure('run:4', 'go vet', 'exit 1', 'the tests failed'),
    ]);
    final ids = ['step:1', 'run:1', 'run:2', 'run:3', 'run:4'];
    final groups = projectActivity(store, ids);

    // Four unrelated causes and resources: nothing is collapsed into one.
    expect(groups.length, 5);
    for (final group in groups.skip(1)) {
      expect(group.ids.length, 1);
    }
    expect(flattenActivity(groups), ids);

    store.dispose();
  });

  test('streaming a message to its final keeps order and identity', () {
    WireNode assistant(String content, {required bool isFinal}) => WireNode(
      id: 'msg:1',
      kind: isFinal ? 'final' : 'message',
      parent: 'step:1',
      message: WireMessage(
        role: 'assistant',
        content: content,
        isFinal: isFinal,
      ),
    );
    final nodes = [
      WireNode(
        id: 'step:1',
        kind: 'step',
        parent: 'turn:1',
        step: const WireStep(headline: 'Doing it'),
      ),
      _read('tool:1', 'step:1'),
      assistant('Doing', isFinal: false),
      _read('tool:2', 'step:1'),
    ];
    StackStore build() => _store(nodes);

    // The streaming message is a boundary, so the reads either side do not
    // merge across it, and the visible identity is unchanged as it streams.
    final streaming = build();
    final before = projectActivity(streaming, [
      'step:1',
      'tool:1',
      'msg:1',
      'tool:2',
    ]);
    expect(flattenActivity(before), ['step:1', 'tool:1', 'msg:1', 'tool:2']);
    expect(before.map((g) => g.kind), [
      ActivityKind.single,
      ActivityKind.reads,
      ActivityKind.single,
      ActivityKind.reads,
    ]);
    streaming.dispose();

    // It becomes the final message under the same ID: flattening recovers the
    // same IDs in the same order.
    nodes[2] = assistant('Done', isFinal: true);
    final settled = build();
    final after = projectActivity(settled, [
      'step:1',
      'tool:1',
      'msg:1',
      'tool:2',
    ]);
    expect(flattenActivity(after), ['step:1', 'tool:1', 'msg:1', 'tool:2']);
    settled.dispose();
  });

  test('repeated calls inside one tool node are counted', () {
    final store = _store([
      WireNode(
        id: 'step:1',
        kind: 'step',
        parent: 'turn:1',
        step: const WireStep(headline: 'Did one thing'),
      ),
      WireNode(
        id: 'tool:1',
        kind: 'tool',
        parent: 'step:1',
        tool: const WireTool(
          name: 'file.read',
          display: 'Read file',
          verb: 'read',
          calls: [
            WireCall(callID: 'c1', target: 'a.go', durationMs: 4),
            WireCall(callID: 'c2', target: 'b.go', durationMs: 6),
          ],
        ),
      ),
      _read('tool:2', 'step:1'),
    ]);
    final ids = ['step:1', 'tool:1', 'tool:2'];
    final groups = projectActivity(store, ids);

    // Three recorded calls across two rows, and their durations add up.
    expect(groups[1].kind, ActivityKind.reads);
    expect(groups[1].ids, ['tool:1', 'tool:2']);
    expect(groups[1].count, 3);
    expect(groups[1].durationMs, 15);
    expect(flattenActivity(groups), ids);

    store.dispose();
  });

  test('flattening recovers every original ID in order across beats', () {
    final store = _store([
      WireNode(
        id: 'step:1',
        kind: 'step',
        parent: 'turn:1',
        children: ['tool:1', 'tool:2', 'tool:3'],
        step: const WireStep(headline: 'Did one thing'),
      ),
      _read('tool:1', 'step:1'),
      _search('tool:2', 'step:1'),
      _command('tool:3', 'step:1'),
      WireNode(
        id: 'step:2',
        kind: 'step',
        parent: 'turn:1',
        children: ['tool:4', 'tool:5'],
        step: const WireStep(headline: 'Did another'),
      ),
      _read('tool:4', 'step:2'),
      _read('tool:5', 'step:2'),
      _message('msg:1', 'turn:1', 'assistant', 'All done'),
    ]);
    final ids = [
      'step:1',
      'tool:1',
      'tool:2',
      'tool:3',
      'step:2',
      'tool:4',
      'tool:5',
      'msg:1',
    ];
    final groups = projectActivity(store, ids);

    // Reads in one beat do not cross into the next beat.
    expect(groups.map((g) => g.kind), [
      ActivityKind.single,
      ActivityKind.reads,
      ActivityKind.searches,
      ActivityKind.commands,
      ActivityKind.single,
      ActivityKind.reads,
      ActivityKind.single,
    ]);
    expect(groups[5].ids, ['tool:4', 'tool:5']);
    expect(groups[5].firstIndex, 5);
    expect(groups[5].lastIndex, 6);
    expect(flattenActivity(groups), ids);

    store.dispose();
  });
}
