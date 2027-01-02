import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/factory_job.dart';
import 'package:marshal_app/src/model/stack_store.dart';

import 'screens.dart';

/// The transcripts the Reading view's tests and screen states share: a
/// reviewer's session as the factory runs it (studio-transcripts §10).

/// The prompt the factory wrote for the reviewer: long, and nobody's own
/// words.
final reviewPrompt = [
  'You are reviewing the finished change for this item.',
  '',
  for (var i = 1; i <= 30; i++)
    'Rule $i: read the approved plan before you report anything about it.',
].join('\n');

/// The reviewer's written report, with a link.
const reviewAnswerText =
    'The change does what the plan asked.\n\n'
    'The full comparison is in [the mockup](https://example.test/mockup).';

/// A warning the harness repeats about lost undo.
String snapshotWarning(int i) =>
    'Pre-write snapshot unavailable in /home/u/repo: call $i has no undo.';

WireNode _step(
  String id,
  String headline, {
  List<String> calls = const [],
  String? label,
  int at = 0,
  bool live = false,
  String? rest,
}) => WireNode(
  id: id,
  kind: 'step',
  parent: 'turn:1',
  live: live,
  children: calls,
  step: WireStep(
    headline: headline,
    label: label,
    rest: rest,
    startedAt: 1000 + at * 60000,
    endedAt: live ? null : 1000 + (at + 1) * 60000,
  ),
);

WireNode _call(
  String id,
  String target, {
  String name = 'file.read',
  String verb = 'read',
  String? output,
  int? exitCode,
  String? risk,
  String? approval,
  WireRunning? running,
}) => WireNode(
  id: id,
  kind: 'tool',
  parent: 'turn:1',
  tool: WireTool(
    name: name,
    display: name == 'shell.run' ? 'Run command' : 'Read file',
    verb: verb,
    running: running,
    calls: running != null
        ? null
        : [
            WireCall(
              callID: 'c-$id',
              target: target,
              summaryLine: exitCode == null ? '120 lines' : 'exit $exitCode',
              output: output,
              exitCode: exitCode,
              risk: risk,
              approval: approval,
            ),
          ],
  ),
);

/// A finished review: a factory prompt, four steps, two repeated warnings, the
/// answer and the receipt. [answered] false leaves the turn without an answer,
/// ending with [endNote] when it is set; [failing] fails a command;
/// [destructive] adds a destructive call; [edited] records a changed file.
StackSnapshot reviewSnapshot({
  bool answered = true,
  String? endNote,
  bool failing = false,
  bool destructive = false,
  bool edited = false,
  String? prompt,
  String answer = reviewAnswerText,
}) {
  final nodes = <WireNode>[
    WireNode(
      id: 'msg:1',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(role: 'user', content: prompt ?? reviewPrompt),
    ),
    _step('step:1', 'Reading the plan', calls: ['tool:1', 'tool:2']),
    _call('tool:1', 'docs/plan.md', output: 'the plan needle'),
    _call('tool:2', 'docs/spec.md'),
    _step('step:2', 'Checking the change', calls: ['tool:3'], at: 1),
    _call(
      'tool:3',
      'go test ./... | tail',
      name: 'shell.run',
      verb: 'shell',
      exitCode: failing ? 1 : 0,
      output: 'ok  marshal/internal/app',
    ),
    _step('step:3', '', label: '4 reads', calls: ['tool:4'], at: 2),
    _call(
      'tool:4',
      destructive ? 'rm -rf build' : 'lib/main.dart',
      name: destructive ? 'shell.run' : 'file.read',
      verb: destructive ? 'shell' : 'read',
      risk: destructive ? 'destructive' : null,
      approval: destructive ? 'approved' : null,
    ),
    _step('step:4', 'Looking at the screens', at: 3, label: 'No findings'),
    for (var i = 1; i <= 2; i++)
      WireNode(
        id: 'warn:$i',
        kind: 'message',
        parent: 'turn:1',
        message: WireMessage(
          role: 'system',
          contentType: 'harness_notice',
          content: snapshotWarning(i),
        ),
      ),
    if (endNote != null)
      WireNode(
        id: 'end:1',
        kind: 'message',
        parent: 'turn:1',
        message: WireMessage(role: 'system', content: endNote),
      ),
    if (answered)
      WireNode(
        id: 'final:1',
        kind: 'final',
        parent: 'turn:1',
        message: WireMessage(role: 'assistant', content: answer),
      ),
    WireNode(
      id: 'receipt:1',
      kind: 'receipt',
      parent: 'turn:1',
      receipt: WireReceipt(
        durationMs: 13 * 60000,
        tasks: 0,
        steps: 4,
        tools: 4,
        files: edited ? 1 : 0,
      ),
    ),
  ];
  return StackSnapshot(
    sessionID: 'sess-review',
    rev: 1,
    roots: const ['turn:1'],
    nodes: [
      WireNode(
        id: 'turn:1',
        kind: 'turn',
        children: [
          for (final node in nodes)
            if (node.kind != 'tool') node.id,
        ],
      ),
      ...nodes,
    ],
  );
}

/// The same review while it works: [steps] finished steps, then the current one
/// with a call in progress.
StackSnapshot runningSnapshot({int steps = 7, bool answered = false}) {
  final nodes = <WireNode>[
    const WireNode(
      id: 'msg:1',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(role: 'user', content: 'Check the screens.'),
    ),
    for (var i = 1; i <= steps; i++) ...[
      _step('step:$i', 'Finished step $i', calls: ['tool:$i'], at: i),
      _call('tool:$i', 'lib/file_$i.dart'),
    ],
    if (answered)
      const WireNode(
        id: 'final:1',
        kind: 'final',
        parent: 'turn:1',
        message: WireMessage(role: 'assistant', content: reviewAnswerText),
      ),
    _step(
      'step:now',
      'Looking at the screens',
      at: steps + 1,
      live: !answered,
      label: '1 read',
      rest: 'The narrow one comes next.',
      calls: ['tool:now', 'tool:busy'],
    ),
    _call('tool:now', 'shots/now-triage.png'),
    _call(
      'tool:busy',
      'shots/now-triage-390.png',
      running: answered
          ? null
          : const WireRunning(
              callID: 'busy',
              subject: 'now-triage, loading, 390 px',
            ),
    ),
  ];
  return StackSnapshot(
    sessionID: 'sess-review',
    rev: 1,
    roots: const ['turn:1'],
    nodes: [
      WireNode(
        id: 'turn:1',
        kind: 'turn',
        children: [
          for (final node in nodes)
            if (node.kind != 'tool') node.id,
        ],
      ),
      ...nodes,
    ],
  );
}

/// A store holding [snapshot].
StackStore readingStore(StackSnapshot snapshot) => StackStore.seeded(snapshot);

/// The reviewer's job as its work item names it, with six recorded nits.
FactoryJob reviewJob({bool findings = true}) => FactoryJob(
  itemID: 'item-6',
  host: 'local',
  title: 'Review R6, round 1',
  sentence:
      'Check the finished change against its approved plan and report what '
      'must be fixed.',
  plan: '## Task 1\nTriage the asks.',
  spec: 'Triage and notifications.',
  round: 1,
  findings: !findings
      ? null
      : [
          for (var i = 1; i <= 6; i++)
            JobFinding(
              severity: 'nit',
              title: 'Small nit $i',
              detail: 'The wording differs from the mockup.',
              file: 'app/lib/src/model/now_asks.dart:${i * 7}',
            ),
        ],
);

/// The work item fixture with its reviewer added: a review turn and the report
/// its round recorded.
FactoryItem reviewedItem({bool reviewed = true, int? pull}) {
  final json = reviewingBesideChecksItem().toJson();
  if (pull != null) {
    json['prs'] = [
      {
        'number': pull,
        'url': 'https://forge.test/o/r/pull/$pull',
        'nodeId': 'node-$pull',
        'headRef': 'factory/item-8',
        'baseRef': 'main',
        'headSha': 'head-$pull',
        'baseSha': 'base-1',
        'state': 'open',
        'draft': false,
      },
    ];
  }
  json['title'] = 'R6: Triage and notifications';
  (json['workers'] as List).add({
    'agentId': 'agent-rev',
    'sessionId': 'sess-review',
    'role': 'reviewer',
    'spawnEffectId': 'effect-reviewer',
    'parked': true,
    'subagents': {'enabled': false, 'concurrency': 0},
  });
  json['effects'] = [
    {
      'id': 'effect-reviewer',
      'kind': 'review',
      'status': 'done',
      'workerRole': 'reviewer',
      'round': 1,
      'approvalRevision': 1,
      'expectedHead': '',
      'expectedBase': '',
      'createdAt': '2026-11-17T04:00:00Z',
    },
  ];
  ((json['rounds'] as List).first as Map)['review'] = !reviewed
      ? null
      : {
          'operationId': 'effect-reviewer',
          'outcome': 'complete',
          'summary': 'Six nits.',
          'question': '',
          'reason': '',
          'baseSHA': 'base-1',
          'headSHA': 'head-1',
          'baseSha': 'base-1',
          'headSha': 'head-1',
          'inputsAccessible': true,
          'findings': [
            {
              'severity': 'nit',
              'path': 'lib/a.dart',
              'line': 3,
              'title': 'A nit',
              'body': 'One sentence.\nAnd more.',
            },
          ],
        };
  return FactoryItem.fromJson(json);
}

/// The same live run in both transcript layouts for visual comparison.
StackSnapshot inlineTranscriptSnapshot() => StackSnapshot(
  sessionID: 'inline-retries',
  rev: 1,
  roots: const ['turn:explain', 'turn:fix'],
  nodes: [
    const WireNode(
      id: 'turn:explain',
      kind: 'turn',
      children: ['msg:question', 'msg:answer'],
    ),
    WireNode(
      id: 'msg:question',
      kind: 'message',
      parent: 'turn:explain',
      message: WireMessage(
        role: 'user',
        content: 'Why are jobs running twice?',
        at: DateTime.utc(2026, 12, 10, 9, 28).millisecondsSinceEpoch,
      ),
    ),
    WireNode(
      id: 'msg:answer',
      kind: 'final',
      parent: 'turn:explain',
      message: WireMessage(
        role: 'assistant',
        content:
            'Both the scheduler and the worker retry failed jobs. '
            'When a job times out, each one puts it back on the queue.\n\n'
            'I’d keep retries in the scheduler. It already tracks attempts and handles backoff.',
        at: DateTime.utc(2026, 12, 10, 9, 28).millisecondsSinceEpoch,
      ),
    ),
    const WireNode(
      id: 'turn:fix',
      kind: 'turn',
      children: ['msg:fix', 'step:verify-retry'],
    ),
    WireNode(
      id: 'msg:fix',
      kind: 'message',
      parent: 'turn:fix',
      message: WireMessage(
        role: 'user',
        content: 'Make that change and test it.',
        at: DateTime.utc(2026, 12, 10, 9, 29).millisecondsSinceEpoch,
      ),
    ),
    const WireNode(
      id: 'step:verify-retry',
      kind: 'step',
      parent: 'turn:fix',
      live: true,
      children: ['tool:edit', 'tool:test'],
      step: WireStep(
        headline: 'Verify the retry fix',
        rest: 'I’ll remove the worker retry and add a test that checks a timed-out job is queued exactly once.',
      ),
    ),
    const WireNode(
      id: 'tool:edit',
      kind: 'tool',
      parent: 'step:verify-retry',
      tool: WireTool(
        name: 'file.edit',
        display: 'Edit',
        verb: 'Edited',
        calls: [
          WireCall(
            callID: 'edit-worker',
            target: 'queue/worker.go',
            diffStat: '+4 −12',
            output: '− return w.retry(ctx, job)\n+ return err',
          ),
        ],
      ),
    ),
    WireNode(
      id: 'tool:test',
      kind: 'tool',
      parent: 'step:verify-retry',
      live: true,
      tool: WireTool(
        name: 'shell.run',
        display: 'Running',
        running: WireRunning(
          subject: 'go test ./queue',
          output: '=== RUN   TestTimeoutQueuesOnce',
          startedAt: DateTime.utc(
            2026,
            12,
            10,
            9,
            29,
            48,
          ).millisecondsSinceEpoch,
        ),
      ),
    ),
  ],
);

/// A chat whose answer holds what is hard to fit in a bubble: a long line of
/// code, a wide table and a word with no place to break.
StackSnapshot longAnswerSnapshot() => const StackSnapshot(
  sessionID: 'long-answer',
  rev: 1,
  roots: ['turn:1'],
  nodes: [
    WireNode(id: 'turn:1', kind: 'turn', children: ['msg:ask', 'msg:answer']),
    WireNode(
      id: 'msg:ask',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(
        role: 'user',
        content:
            'Where does the retry budget come from, and what would it take '
            'to make it a setting per project rather than one for the daemon?',
        at: 1765357200000,
      ),
    ),
    WireNode(
      id: 'msg:answer',
      kind: 'final',
      parent: 'turn:1',
      message: WireMessage(
        role: 'assistant',
        content: _longAnswer,
        at: 1765357260000,
      ),
    ),
  ],
);

const _longAnswer = """
The budget is a constant in the worker. It is read in one place:

```go
func (w *Worker) retryBudget(ctx context.Context, job Job) (attempts int, pause time.Duration) { return w.cfg.MaxAttempts, w.cfg.Backoff }
```

| Setting | Where it is read | Default | What changing it affects |
|---|---|---|---|
| `max_attempts` | `queue/worker.go` | 3 | Every job of every project on this daemon |
| `backoff` | `queue/backoff.go` | 2s | The pause before the next attempt |

The path is /home/u/projects/marshal/internal/queue/testdata/retries/very_long_fixture_name_with_no_break.json.
""";

/// A running turn the person steered, stored as the agent stores it.
StackSnapshot steeredSnapshot() => const StackSnapshot(
  sessionID: 's-steer',
  rev: 1,
  roots: ['turn:1'],
  nodes: [
    WireNode(
      id: 'turn:1',
      kind: 'turn',
      children: ['msg:1', 'step:1', 'msg:2'],
    ),
    WireNode(
      id: 'msg:1',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(
        role: 'user',
        content: 'Why are jobs running twice?',
      ),
    ),
    WireNode(
      id: 'step:1',
      kind: 'step',
      parent: 'turn:1',
      step: WireStep(headline: 'Reading the queue', startedAt: 1000),
    ),
    WireNode(
      id: 'msg:2',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(
        role: 'user',
        contentType: 'steering',
        content: '[user steering, mid-turn]: Look at the worker first.',
      ),
    ),
  ],
);

/// When the live thinking in [thinkingLiveSnapshot] began: twelve seconds
/// before the screens' fixed clock.
final thinkingSince = DateTime.utc(2026, 12, 10, 9, 29, 48);

/// A turn whose agent is thinking now.
StackSnapshot thinkingLiveSnapshot() => StackSnapshot(
  sessionID: 'sess-thinking',
  rev: 1,
  roots: const ['turn:1'],
  nodes: [
    const WireNode(
      id: 'turn:1',
      kind: 'turn',
      children: ['msg:1', 'think:live'],
    ),
    const WireNode(
      id: 'msg:1',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(
        role: 'user',
        content: 'Check the fixtures nobody reads.',
      ),
    ),
    WireNode(
      id: 'think:live',
      kind: 'thinking',
      parent: 'turn:1',
      live: true,
      thinking: WireThinking(
        text:
            'The parser is the first stop. The fixtures it reads matter more '
            'than the rest.\n'
            'So I am reading the parser first, then the fixtures it loads.\n'
            'Nothing in the tests loads the rest.\n'
            'That is the whole story so far.',
        startedAt: thinkingSince.millisecondsSinceEpoch,
      ),
    ),
  ],
);

/// A finished turn whose step thought four times.
StackSnapshot thinkingFinishedSnapshot() => const StackSnapshot(
  sessionID: 'sess-thinking-done',
  rev: 1,
  roots: ['turn:1'],
  nodes: [
    WireNode(
      id: 'turn:1',
      kind: 'turn',
      children: ['msg:1', 'step:1', 'final:1'],
    ),
    WireNode(
      id: 'msg:1',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(
        role: 'user',
        content: 'Check the fixtures nobody reads.',
      ),
    ),
    WireNode(
      id: 'step:1',
      kind: 'step',
      parent: 'turn:1',
      step: WireStep(
        headline: 'Reading the parser',
        startedAt: 1000,
        endedAt: 66000,
        thoughts: [
          WireThought(text: 'The parser is the first stop.', durationMs: 10000),
          WireThought(
            text: 'The fixtures it reads matter more.',
            durationMs: 10000,
          ),
          WireThought(text: 'Nothing loads the rest.', durationMs: 25000),
          WireThought(text: 'So I leave them alone.', durationMs: 25000),
        ],
      ),
    ),
    WireNode(
      id: 'final:1',
      kind: 'final',
      parent: 'turn:1',
      message: WireMessage(
        role: 'assistant',
        content: 'Four fixtures are read by nothing. I left them alone.',
      ),
    ),
  ],
);
