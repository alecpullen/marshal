import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/session_overview.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_ref.dart';

/// A transport the stores here never use: every test injects the fetcher or
/// seeds the store, so no request is sent and no socket is opened.
class _UnusedTransport implements Transport {
  @override
  Future<Response> send(Request request) async =>
      throw StateError('the session overview test does not send requests');

  @override
  Stream<String> lines(Request request) =>
      throw StateError('the session overview test does not open streams');
}

WireTask _task(
  String content,
  String status, {
  String? id,
  int? startedAt,
  int? completedAt,
  int? steps,
  int? workMs,
  String? ref,
}) => WireTask(
  id: id,
  content: content,
  status: status,
  startedAt: startedAt,
  completedAt: completedAt,
  steps: steps,
  workMs: workMs,
  ref: ref,
);

WireBand _band({
  List<WireTask>? tasks,
  int done = 0,
  int total = 0,
  String? active,
  bool? todos,
  bool? stale,
  int? staleAgeMs,
  int? staleSince,
  List<WireBandEntity>? entities,
  List<WireChildSummary>? children,
  String? model,
  String? provider,
  int? estimatedTokens,
  int? maxTokens,
}) => WireBand(
  todos: todos,
  done: done,
  total: total,
  active: active,
  stale: stale,
  staleAgeMs: staleAgeMs,
  staleSince: staleSince,
  tasks: tasks,
  entities: entities,
  children: children,
  model: model,
  provider: provider,
  estimatedTokens: estimatedTokens,
  maxTokens: maxTokens,
);

StackSnapshot _stack({
  WireBand? band,
  List<WireNode> extra = const <WireNode>[],
  String sessionId = 's-1',
  int? subagentId,
  int rev = 1,
  List<String> roots = const ['turn:1'],
}) => StackSnapshot(
  sessionID: sessionId,
  subagentID: subagentId,
  rev: rev,
  roots: roots,
  nodes: [
    WireNode(
      id: 'turn:1',
      kind: 'turn',
      children: [for (final node in extra) node.id],
    ),
    if (band != null) WireNode(id: 'band', kind: 'band', band: band),
    ...extra,
  ],
);

ThreadRef _thread({
  String host = 'studio',
  String id = 's-1',
  int? todosDone,
  int? todosTotal,
  String? todoCurrent,
  String? model,
  String? provider,
  String? preset,
  String? agent,
  String? effort,
  int? contextPct,
  List<WorkerSubagent>? subagents,
}) => ThreadRef(
  host: host,
  id: id,
  project: '/w/alpha',
  title: 'Session',
  kind: ThreadKind.agent,
  status: ThreadStatus.running,
  headline: '',
  lastActive: DateTime.utc(2026, 11, 17, 4),
  todosDone: todosDone,
  todosTotal: todosTotal,
  todoCurrent: todoCurrent,
  model: model,
  provider: provider,
  preset: preset,
  agent: agent,
  effort: effort,
  contextPct: contextPct,
  subagents: subagents,
);

SessionOverview _overview(
  StackStore store, {
  ThreadRef? thread,
  bool historical = false,
}) => SessionOverview.fromStack(store, thread: thread, historical: historical);

WireCompletion _completion({
  int id = 7,
  String outcome = 'done',
  bool? failed,
  int? startedAt,
  int? endedAt,
  int? durationMs,
  String? report,
  String? error,
  String? label,
  String? summary,
}) => WireCompletion(
  source: 'subagent',
  id: 'sub-$id',
  subagentID: id,
  label: label ?? 'Subagent',
  outcome: outcome,
  failed: failed,
  startedAt: startedAt,
  endedAt: endedAt,
  durationMs: durationMs,
  summary: summary,
  report: report,
  error: error,
);

WireNode _completionNode(WireCompletion completion, {String? key}) => WireNode(
  id: key ?? 'completion:sub:${completion.subagentID}',
  kind: 'completion',
  completion: completion,
);

WireNode _launchNode(
  int id, {
  int at = 4000,
  int? runningStartedAt,
  String display = 'agent.run',
}) => WireNode(
  id: 'tool:launch:$id',
  kind: 'tool',
  tool: WireTool(
    name: 'agent.run',
    display: display,
    verb: 'ran',
    subagentID: id,
    calls: [
      WireCall(
        callID: 'call-$id',
        target: 'the child',
        summaryLine: 'started as subagent $id',
        at: at,
      ),
    ],
    running: runningStartedAt == null
        ? null
        : WireRunning(startedAt: runningStartedAt),
  ),
);

void main() {
  group('work plan and freshness', () {
    test('a nine-step list keeps every task in order', () {
      final tasks = [
        for (var i = 0; i < 9; i++)
          _task(
            'Step ${i + 1}',
            i < 3
                ? 'completed'
                : i == 3
                ? 'in_progress'
                : 'pending',
            id: 't$i',
            ref: 'step:$i',
          ),
      ];
      final store = StackStore.seeded(
        _stack(band: _band(tasks: tasks, done: 3, total: 9)),
      );

      final overview = _overview(store);

      expect(
        overview.tasks,
        hasLength(9),
        reason: 'all nine steps, not a window',
      );
      expect(
        [for (final task in overview.tasks) task.content],
        [for (var i = 0; i < 9; i++) 'Step ${i + 1}'],
      );
      expect(overview.done, 3);
      expect(overview.total, 9);
      expect(overview.activeIndex, 3);
      expect(overview.active, 'Step 4');
      expect(overview.tasks[3].ref, 'step:3');
      expect(overview.tasks[8].ref, 'step:8');
      store.dispose();
    });

    test('repeated labels and missing ids keep their positions', () {
      final store = StackStore.seeded(
        _stack(
          band: _band(
            done: 1,
            total: 3,
            tasks: [
              _task('Run the tests', 'completed', id: 'a'),
              _task('Run the tests', 'in_progress', id: 'b'),
              _task('Run the tests', 'pending'),
            ],
          ),
        ),
      );

      final overview = _overview(store);

      // Repeated labels are three steps: they are never deduplicated by text.
      expect(
        [for (final task in overview.tasks) task.content],
        ['Run the tests', 'Run the tests', 'Run the tests'],
      );
      expect(overview.done, 1);
      expect(overview.total, 3);
      expect(
        overview.activeIndex,
        1,
        reason: 'the active index is the position, not a label or an id',
      );
      expect(overview.active, 'Run the tests');
      expect(overview.tasks[2].id, isNull);
      store.dispose();
    });

    test('a pending-only list has no active ordinal', () {
      final store = StackStore.seeded(
        _stack(
          band: _band(
            done: 2,
            total: 4,
            active: 'Three',
            tasks: [
              _task('One', 'completed'),
              _task('Two', 'completed'),
              _task('Three', 'pending'),
              _task('Four', 'pending'),
            ],
          ),
        ),
      );

      final overview = _overview(store);

      expect(overview.done, 2);
      expect(overview.total, 4);
      expect(
        overview.activeIndex,
        isNull,
        reason: 'the completed count is not an ordinal',
      );
      expect(overview.active, isNull, reason: 'no step is in progress');
      store.dispose();
    });

    test('the last step can be the active one', () {
      final store = StackStore.seeded(
        _stack(
          band: _band(
            done: 2,
            total: 3,
            tasks: [
              _task('One', 'completed'),
              _task('Two', 'completed'),
              _task('Three', 'in_progress'),
            ],
          ),
        ),
      );

      final overview = _overview(store);

      expect(overview.activeIndex, 2);
      expect(overview.active, 'Three');
      expect(overview.done, 2);
      expect(overview.total, 3);
      store.dispose();
    });

    test('a fully completed list stays available while the turn is idle', () {
      final store = StackStore.seeded(
        _stack(
          band: _band(
            todos: false,
            done: 2,
            total: 2,
            tasks: [_task('One', 'completed'), _task('Two', 'completed')],
          ),
        ),
      );

      final overview = _overview(store);

      // The live todos flag gates pinning only, never the task list.
      expect(overview.tasks, hasLength(2));
      expect(overview.done, 2);
      expect(overview.total, 2);
      expect(overview.activeIndex, isNull);
      expect(overview.stale, isFalse);
      store.dispose();
    });

    test('an explicit empty list clears the plan', () {
      final store = StackStore.seeded(
        _stack(
          band: _band(
            done: 4,
            total: 4,
            active: 'Old step',
            stale: true,
            staleAgeMs: 60000,
            staleSince: 1000,
            tasks: const [],
          ),
        ),
      );

      final overview = _overview(store);

      expect(overview.tasks, isEmpty);
      expect(overview.done, 0);
      expect(
        overview.total,
        0,
        reason: 'stale counts from before the clear do not stand',
      );
      expect(overview.activeIndex, isNull);
      expect(overview.active, isNull);
      expect(
        overview.stale,
        isFalse,
        reason: 'a cleared plan has nothing to be stale',
      );
      expect(overview.staleSince, isNull);
      expect(overview.staleAge, isNull);
      store.dispose();
    });

    test('a stale plan reports its clock and age without ticking', () {
      final since = DateTime.utc(2026, 12, 18, 9, 30);
      final store = StackStore.seeded(
        _stack(
          band: _band(
            done: 1,
            total: 2,
            stale: true,
            staleSince: since.millisecondsSinceEpoch,
            staleAgeMs: 5 * 60 * 1000,
            tasks: [_task('One', 'completed'), _task('Two', 'pending')],
          ),
        ),
      );

      final first = _overview(store);
      final second = _overview(store);

      expect(first.stale, isTrue);
      expect(first.staleSince, since);
      expect(first.staleAge, const Duration(minutes: 5));
      expect(
        second.staleAge,
        first.staleAge,
        reason: 'no clock tick is added between projections',
      );
      expect(second.staleSince, first.staleSince);
      store.dispose();
    });

    test('a stale plan is independent of its children', () {
      final store = StackStore.seeded(
        _stack(
          band: _band(
            done: 1,
            total: 2,
            stale: true,
            staleSince: 1000,
            staleAgeMs: 60000,
            tasks: [_task('One', 'completed'), _task('Two', 'in_progress')],
            children: const [
              WireChildSummary(id: 7, status: 'failed', label: 'Review'),
            ],
          ),
        ),
      );

      final overview = _overview(store);

      expect(overview.stale, isTrue);
      expect(overview.staleAge, const Duration(minutes: 1));
      expect(overview.children.single.failed, isTrue);
      store.dispose();
    });

    test('thread summaries are consulted only when the band is absent', () {
      final summary = _thread(
        todosDone: 2,
        todosTotal: 5,
        todoCurrent: 'Write the parser',
        model: 'deepseek-v4.1-flash',
        provider: 'ollama-cloud',
        preset: 'default',
        contextPct: 55,
      );

      // No band node: the top-level agent's thread gives a summary-only plan.
      final absent = StackStore.seeded(_stack());
      final overview = _overview(absent, thread: summary);
      expect(overview.tasks, isEmpty);
      expect(overview.done, 2);
      expect(overview.total, 5);
      expect(
        overview.activeIndex,
        isNull,
        reason: 'a summary has no rows to index',
      );
      expect(overview.active, 'Write the parser');
      expect(overview.model, 'deepseek-v4.1-flash');
      expect(overview.provider, 'ollama-cloud');
      expect(overview.preset, 'default');
      expect(overview.contextPct, 55);
      absent.dispose();

      // The band node exists without a plan: its silence hides the plan and
      // the thread's summary is not consulted.
      final banded = StackStore.seeded(_stack(band: _band(todos: false)));
      final hidden = _overview(banded, thread: summary);
      expect(hidden.tasks, isEmpty);
      expect(hidden.done, 0);
      expect(hidden.total, 0);
      expect(hidden.active, isNull);
      expect(hidden.model, isNull);
      expect(hidden.contextPct, isNull);
      banded.dispose();

      // A child store never reads its parent's fallback.
      final child = StackStore.seeded(_stack(subagentId: 7));
      final childOverview = _overview(child, thread: summary);
      expect(childOverview.tasks, isEmpty);
      expect(childOverview.done, 0);
      expect(childOverview.total, 0);
      expect(childOverview.active, isNull);
      expect(childOverview.contextPct, isNull);
      expect(childOverview.model, isNull);
      child.dispose();

      // Another session's thread is not borrowed either.
      final other = StackStore.seeded(_stack());
      final otherOverview = _overview(
        other,
        thread: _thread(id: 's-9', todosDone: 1, todosTotal: 4),
      );
      expect(otherOverview.total, 0);
      expect(otherOverview.done, 0);
      other.dispose();

      // A summary whose total is zero is no plan.
      final empty = StackStore.seeded(_stack());
      final noPlan = _overview(
        empty,
        thread: _thread(todosDone: 0, todosTotal: 0, todoCurrent: 'Old'),
      );
      expect(noPlan.total, 0);
      expect(noPlan.done, 0);
      expect(noPlan.active, isNull);
      empty.dispose();
    });

    test('tasks keep workMs distinct from elapsed and their timestamps', () {
      final store = StackStore.seeded(
        _stack(
          band: _band(
            done: 1,
            total: 1,
            tasks: [
              _task(
                'Build',
                'completed',
                startedAt: 1000,
                completedAt: 9000,
                workMs: 2500,
                steps: 4,
              ),
            ],
          ),
        ),
      );

      final overview = _overview(store);
      final task = overview.tasks.single;

      expect(
        task.startedAt,
        1000,
        reason: 'actual Unix milliseconds, unchanged',
      );
      expect(task.completedAt, 9000);
      expect(
        task.workMs,
        2500,
        reason: 'the eight-second span is not the reported working time',
      );
      expect(task.steps, 4);
      store.dispose();
    });

    test('a base revision mismatch replaces the plan with the replacement snapshot', () async {
      final first = _stack(
        rev: 1,
        band: _band(
          done: 1,
          total: 3,
          tasks: [
            _task('Old one', 'completed'),
            _task('Old two', 'in_progress'),
            _task('Old three', 'pending'),
          ],
        ),
      );
      final replacement = _stack(
        rev: 3,
        band: _band(
          done: 1,
          total: 2,
          tasks: [
            _task('New one', 'completed'),
            _task('New two', 'in_progress'),
          ],
        ),
      );
      var calls = 0;
      final store = StackStore(
        BridgeClient(_UnusedTransport()),
        's-1',
        fetcher: (sessionId, subagentId) async {
          calls++;
          return calls == 1 ? first : replacement;
        },
      );
      await store.refresh();
      final before = _overview(store);
      expect(before.total, 3);
      expect(before.active, 'Old two');
      expect(calls, 1);

      // A patch based on a revision the store does not hold is discarded
      // and triggers the snapshot fetch.
      store.onUpdate({
        'kind': 'stack_patch',
        'rev': 4,
        'baseRev': 2,
        'roots': ['turn:1'],
      });
      await Future<void>.delayed(Duration.zero);
      await Future<void>.delayed(Duration.zero);

      expect(calls, 2, reason: 'a revision gap refetches the snapshot');
      final after = _overview(store);
      expect(
        [for (final task in after.tasks) task.content],
        ['New one', 'New two'],
      );
      expect(after.done, 1);
      expect(after.total, 2);
      expect(after.activeIndex, 1);
      expect(after.active, 'New two');
      store.dispose();
    });

    test('a replacement snapshot replaces the band on refresh', () async {
      final first = _stack(
        rev: 1,
        band: _band(done: 0, total: 1, tasks: [_task('First', 'in_progress')]),
      );
      final replacement = _stack(
        rev: 2,
        band: _band(done: 1, total: 1, tasks: [_task('First', 'completed')]),
      );
      final store = StackStore(
        BridgeClient(_UnusedTransport()),
        's-1',
        fetcher: (sessionId, subagentId) async => replacement,
      );
      final seeded = StackStore.seeded(first);
      final before = _overview(seeded);
      expect(before.active, 'First');
      seeded.dispose();

      await store.refresh();
      final after = _overview(store);
      expect(after.activeIndex, isNull);
      expect(after.done, 1);
      expect(after.total, 1);
      expect(after.tasks.single.status, 'completed');
      store.dispose();
    });
  });

  group('running, released and completed children', () {
    test('the band roster is preferred and joins validated cards by id', () {
      final store = StackStore.seeded(
        _stack(
          band: _band(
            children: const [
              WireChildSummary(
                id: 1,
                status: 'running',
                label: 'ux',
                headline: 'Inspecting the layout',
                model: 'deepseek-v4.1-flash',
                provider: 'ollama-cloud',
                drillable: true,
              ),
              WireChildSummary(
                id: 2,
                status: 'done',
                label: 'api',
                headline: 'Finished the route',
              ),
            ],
            entities: const [
              WireBandEntity(
                ref: 'sub:1',
                label: '#1 Old label',
                detail: 'shell.run go test',
                startedAt: 1000,
              ),
              WireBandEntity(
                ref: 'sub:2',
                label: '#2 Old label',
                detail: 'file.read',
                startedAt: 2000,
              ),
              WireBandEntity(
                ref: 'job-4',
                label: 'Build',
                detail: 'make',
                startedAt: 3000,
              ),
            ],
          ),
        ),
      );

      final overview = _overview(store, thread: _thread());

      expect(
        overview.children,
        hasLength(2),
        reason: 'jobs are never children',
      );
      final first = overview.children[0];
      expect(first.id, 1);
      expect(first.status, 'running');
      expect(first.label, 'ux');
      expect(first.headline, 'Inspecting the layout');
      expect(first.model, 'deepseek-v4.1-flash');
      expect(first.provider, 'ollama-cloud');
      expect(first.drillable, isTrue);
      expect(
        first.startedAt,
        DateTime.fromMillisecondsSinceEpoch(1000, isUtc: true),
      );

      final second = overview.children[1];
      expect(second.id, 2);
      expect(second.status, 'done');
      expect(second.label, 'api');
      expect(second.headline, 'Finished the route');
      expect(
        second.startedAt,
        DateTime.fromMillisecondsSinceEpoch(2000, isUtc: true),
      );
      expect(overview.runningCount, 1);
      store.dispose();
    });

    test('a card joins the current tool when the roster has no headline', () {
      final store = StackStore.seeded(
        _stack(
          band: _band(
            children: const [
              WireChildSummary(id: 3, status: 'running', label: 'tests'),
            ],
            entities: const [
              WireBandEntity(
                ref: 'sub:3',
                label: '#3 Tests',
                detail: 'shell.run go test ./...',
                startedAt: 5000,
              ),
              WireBandEntity(
                ref: 'sub:04',
                label: 'Not canonical',
                detail: 'x',
              ),
              WireBandEntity(ref: 'sub:4x', label: 'Not numeric'),
              WireBandEntity(ref: 'sub:-5', label: 'Negative'),
              WireBandEntity(ref: 'job:3', label: 'A job id'),
            ],
          ),
        ),
      );

      final overview = _overview(store);

      expect(overview.children, hasLength(1));
      final child = overview.children.single;
      expect(child.headline, 'shell.run go test ./...');
      expect(child.label, 'tests');
      expect(child.drillable, isFalse, reason: 'absent drill is no drill');
      expect(child.report, isNull, reason: 'no completion reported a report');
      expect(
        child.startedAt,
        DateTime.fromMillisecondsSinceEpoch(5000, isUtc: true),
      );
      store.dispose();
    });

    test('the thread roster is the fallback only for a top-level agent', () {
      final roster = const [
        WorkerSubagent(
          id: 7,
          label: 'review',
          status: 'running',
          model: 'deepseek-v4.1-flash',
          provider: 'ollama-cloud',
          headline: 'Reading the diff',
          drillable: true,
        ),
        WorkerSubagent(id: 8, label: 'docs', status: 'done'),
      ];
      final store = StackStore.seeded(_stack(band: _band(done: 0, total: 0)));
      final overview = _overview(store, thread: _thread(subagents: roster));
      expect(overview.children, hasLength(2));
      expect(overview.children[0].id, 7);
      expect(overview.children[0].label, 'review');
      expect(overview.children[0].headline, 'Reading the diff');
      expect(overview.children[0].drillable, isTrue);
      expect(overview.children[1].id, 8);
      expect(overview.children[1].status, 'done');
      expect(overview.runningCount, 1);
      store.dispose();

      // A child store must never read the parent's roster.
      final child = StackStore.seeded(_stack(subagentId: 7));
      final childOverview = _overview(
        child,
        thread: _thread(subagents: roster),
      );
      expect(childOverview.children, isEmpty);
      expect(childOverview.runningCount, 0);
      child.dispose();

      // Another host's or session's thread roster is not borrowed.
      final other = StackStore.seeded(_stack(band: _band(done: 0, total: 0)));
      final otherOverview = _overview(
        other,
        thread: _thread(id: 's-9', subagents: roster),
      );
      expect(otherOverview.children, isEmpty);
      other.dispose();
    });

    test(
      'legacy band entities are the roster when no structured roster exists',
      () {
        final store = StackStore.seeded(
          _stack(
            band: _band(
              entities: const [
                WireBandEntity(
                  ref: 'sub:5',
                  label: '#5 Review',
                  detail: 'shell.run git diff',
                  startedAt: 7000,
                ),
                WireBandEntity(ref: 'job-9', label: 'Build', detail: 'make'),
              ],
            ),
          ),
        );

        final overview = _overview(store);

        expect(overview.children, hasLength(1), reason: 'jobs are excluded');
        final child = overview.children.single;
        expect(child.id, 5);
        expect(child.status, 'running');
        expect(child.label, '#5 Review');
        expect(child.headline, 'shell.run git diff');
        expect(child.drillable, isFalse);
        expect(
          child.startedAt,
          DateTime.fromMillisecondsSinceEpoch(7000, isUtc: true),
        );
        expect(overview.runningCount, 1);
        store.dispose();
      },
    );

    test('a completion without a launch is still an evidenced child', () {
      final store = StackStore.seeded(
        _stack(
          extra: [
            _completionNode(
              _completion(
                id: 7,
                label: 'review',
                outcome: 'done',
                startedAt: 500,
                endedAt: 2500,
                durationMs: 2000,
                report: '## Review\nAll good.',
              ),
            ),
          ],
        ),
      );

      final overview = _overview(store);

      expect(overview.children, hasLength(1));
      final child = overview.children.single;
      expect(child.id, 7);
      expect(child.status, 'done');
      expect(child.done, isTrue);
      expect(child.label, 'review');
      expect(child.drillable, isFalse);
      expect(child.report, '## Review\nAll good.');
      expect(child.failure, isNull);
      expect(
        child.startedAt,
        DateTime.fromMillisecondsSinceEpoch(500, isUtc: true),
      );
      expect(
        child.endedAt,
        DateTime.fromMillisecondsSinceEpoch(2500, isUtc: true),
      );
      expect(child.elapsed, const Duration(seconds: 2));
      expect(overview.runningCount, 0);
      store.dispose();
    });

    test('duplicate terminal deliveries keep one child', () {
      final store = StackStore.seeded(
        _stack(
          // A duplicate roster id names the same child once.
          band: _band(
            done: 0,
            total: 2,
            children: const [
              WireChildSummary(id: 7, status: 'running', label: 'review'),
              WireChildSummary(id: 7, status: 'running', label: 'review'),
            ],
          ),
          extra: [
            _completionNode(
              _completion(
                id: 7,
                outcome: 'unknown',
                endedAt: 1000,
                report: 'an older delivery',
              ),
              key: 'completion:sub:7:a',
            ),
            _completionNode(
              _completion(
                id: 7,
                outcome: 'done',
                endedAt: 2000,
                report: 'the later delivery',
              ),
              key: 'completion:sub:7:b',
            ),
          ],
        ),
      );

      final overview = _overview(store);

      expect(overview.children, hasLength(1));
      final child = overview.children.single;
      expect(child.id, 7);
      expect(
        child.status,
        'done',
        reason: 'the explicit terminal result wins over the unknown one',
      );
      expect(child.report, 'the later delivery');
      expect(overview.runningCount, 0);
      store.dispose();
    });

    test('a terminal result wins over a stale running row', () {
      final store = StackStore.seeded(
        _stack(
          band: _band(
            children: const [
              WireChildSummary(id: 3, status: 'running', label: 'review'),
            ],
            entities: const [
              WireBandEntity(
                ref: 'sub:3',
                label: '#3 Review',
                detail: 'shell.run',
              ),
            ],
          ),
          extra: [
            _completionNode(
              _completion(
                id: 3,
                outcome: 'failed',
                failed: true,
                startedAt: 1000,
                endedAt: 1500,
                report: '## Findings',
                error: 'the child exited 1',
              ),
            ),
          ],
        ),
      );

      final overview = _overview(store);

      expect(overview.children, hasLength(1));
      final child = overview.children.single;
      expect(
        child.status,
        'failed',
        reason: 'the stale running row does not stand',
      );
      expect(child.failed, isTrue);
      expect(child.running, isFalse);
      expect(
        child.report,
        '## Findings',
        reason: 'the report is kept independently of drillability',
      );
      expect(
        child.failure,
        'the child exited 1',
        reason: 'the failure text is kept independently of drillability',
      );
      expect(
        child.drillable,
        isFalse,
        reason: 'the roster did not report a drill',
      );
      expect(overview.runningCount, 0);
      store.dispose();
    });

    test('an explicit empty roster clears live entries', () {
      final store = StackStore.seeded(
        _stack(
          band: _band(
            children: const [],
            entities: const [
              WireBandEntity(
                ref: 'sub:4',
                label: '#4 Stale',
                detail: 'shell.run',
              ),
            ],
          ),
        ),
      );

      final overview = _overview(store);

      expect(overview.children, isEmpty);
      expect(overview.runningCount, 0);
      store.dispose();

      // A terminal completion is still evidenced after the live roster was
      // cleared: only the live entries are cleared.
      final withCompletion = StackStore.seeded(
        _stack(
          band: _band(children: const []),
          extra: [
            _completionNode(
              _completion(
                id: 5,
                outcome: 'done',
                startedAt: 1000,
                endedAt: 2000,
                report: 'the report',
              ),
            ),
          ],
        ),
      );
      final kept = _overview(withCompletion);
      expect(kept.children, hasLength(1));
      expect(kept.children.single.id, 5);
      expect(kept.children.single.status, 'done');
      expect(kept.children.single.report, 'the report');
      expect(kept.runningCount, 0);
      withCompletion.dispose();
    });

    test('completion is never inferred from disappearance', () {
      final store = StackStore.seeded(
        _stack(
          band: _band(
            done: 0,
            total: 0,
            children: const [
              WireChildSummary(id: 1, status: 'running', label: 'One'),
            ],
          ),
        ),
      );

      final before = _overview(store);
      expect(before.children.single.status, 'running');
      expect(before.runningCount, 1);

      // The roster is rewritten without the child and with no completion:
      // the child is gone, not completed.
      store.onUpdate({
        'kind': 'stack_patch',
        'rev': 2,
        'baseRev': 1,
        'roots': ['turn:1'],
        'upsert': [
          {
            'id': 'band',
            'kind': 'band',
            'band': {'done': 0, 'total': 0, 'children': <Object?>[]},
          },
        ],
      });
      final after = _overview(store);

      expect(after.children, isEmpty);
      expect(after.runningCount, 0);
      expect(
        after.children.where((child) => child.done || child.failed),
        isEmpty,
        reason: 'disappearance never fabricates a completion',
      );
      expect(store.rev, 2);
      store.dispose();
    });

    test('a launch row alone never says the child is running', () {
      final store = StackStore.seeded(
        _stack(extra: [_launchNode(9, at: 4000)]),
      );

      final overview = _overview(store);

      expect(overview.children, hasLength(1));
      final child = overview.children.single;
      expect(child.id, 9);
      expect(child.status, 'unknown');
      expect(child.running, isFalse);
      expect(overview.runningCount, 0);
      expect(
        child.startedAt,
        isNull,
        reason: 'a finished call\'s at is its end, not the child\'s start',
      );
      expect(child.label, 'agent.run');
      store.dispose();
    });

    test('a launch row uses only a documented running start timestamp', () {
      final live = StackStore.seeded(
        _stack(extra: [_launchNode(9, at: 4000, runningStartedAt: 1500)]),
      );
      final started = _overview(live).children.single;
      expect(
        started.startedAt,
        DateTime.fromMillisecondsSinceEpoch(1500, isUtc: true),
        reason: 'running.startedAt is a documented start timestamp',
      );
      live.dispose();

      // The finished call's at (its end) never stands in for a start, even
      // when no running timestamp is present.
      final endedOnly = StackStore.seeded(
        _stack(extra: [_launchNode(9, at: 4000)]),
      );
      expect(_overview(endedOnly).children.single.startedAt, isNull);
      endedOnly.dispose();
    });

    test('an old stack reconciles launch and completion by subagent id', () {
      final store = StackStore.seeded(
        _stack(
          extra: [
            _launchNode(7, at: 1000),
            _completionNode(
              _completion(
                id: 7,
                outcome: 'done',
                startedAt: 1000,
                endedAt: 3000,
                report: 'the final report',
              ),
            ),
          ],
        ),
      );

      final overview = _overview(store);

      expect(overview.children, hasLength(1));
      final child = overview.children.single;
      expect(child.id, 7);
      expect(child.status, 'done');
      expect(child.label, 'Subagent');
      expect(child.drillable, isFalse, reason: 'a completion carries no drill');
      expect(child.report, 'the final report');
      expect(
        child.startedAt,
        DateTime.fromMillisecondsSinceEpoch(1000, isUtc: true),
      );
      expect(
        child.endedAt,
        DateTime.fromMillisecondsSinceEpoch(3000, isUtc: true),
      );
      expect(child.elapsed, const Duration(seconds: 2));
      expect(overview.runningCount, 0);
      store.dispose();
    });

    test('a status this build does not know stays as reported', () {
      final store = StackStore.seeded(
        _stack(
          band: _band(
            children: const [
              WireChildSummary(id: 1, status: 'paused', label: 'One'),
              WireChildSummary(id: 2, status: 'done', label: 'Two'),
              WireChildSummary(id: 3, status: 'failed', label: 'Three'),
            ],
          ),
        ),
      );

      final overview = _overview(store);

      expect(overview.children, hasLength(3));
      expect(overview.children[0].status, 'paused');
      expect(overview.children[0].running, isFalse);
      expect(overview.children[0].done, isFalse);
      expect(overview.children[0].failed, isFalse);
      expect(overview.children[1].done, isTrue);
      expect(overview.children[2].failed, isTrue);
      expect(overview.runningCount, 0);
      store.dispose();
    });

    test('failed true never overrides the explicit outcome word', () {
      // On the wire the producer sets failed = outcome != done, so stopped,
      // lost and unknown all arrive with failed: true alongside the word.
      final store = StackStore.seeded(
        _stack(
          band: _band(
            children: const [
              WireChildSummary(id: 1, status: 'running', label: 'Stopped'),
              WireChildSummary(id: 2, status: 'running', label: 'Lost'),
              WireChildSummary(id: 3, status: 'running', label: 'Silent'),
            ],
          ),
          extra: [
            _completionNode(
              _completion(
                id: 1,
                outcome: 'stopped',
                failed: true,
                endedAt: 1000,
              ),
              key: 'completion:sub:1',
            ),
            _completionNode(
              _completion(id: 2, outcome: 'lost', failed: true, endedAt: 1000),
              key: 'completion:sub:2',
            ),
            _completionNode(
              _completion(
                id: 3,
                outcome: 'unknown',
                failed: true,
                endedAt: 1000,
              ),
              key: 'completion:sub:3',
            ),
          ],
        ),
      );

      final overview = _overview(store);

      expect(overview.children, hasLength(3));
      final stopped = overview.children[0];
      expect(
        stopped.status,
        'stopped',
        reason: 'failed: true accompanies stopped and does not override it',
      );
      expect(stopped.failed, isFalse);
      expect(stopped.running, isFalse);
      final lost = overview.children[1];
      expect(lost.status, 'lost');
      expect(lost.failed, isFalse);
      final silent = overview.children[2];
      expect(
        silent.status,
        'running',
        reason:
            'an unknown outcome is silence, not a failure; the roster stands',
      );
      expect(
        silent.failed,
        isFalse,
        reason: 'unknown with failed: true is not an explicit failure',
      );
      expect(overview.runningCount, 1);
      store.dispose();
    });

    test('failed true resolves a contradicted explicit done', () {
      final store = StackStore.seeded(
        _stack(
          extra: [
            _completionNode(
              _completion(id: 1, outcome: 'done', failed: true, endedAt: 1000),
            ),
          ],
        ),
      );

      final child = _overview(store).children.single;
      expect(
        child.status,
        'failed',
        reason: 'failed resolves an explicit done vs another terminal word',
      );
      expect(child.failed, isTrue);
      store.dispose();
    });

    test('an unknown outcome word is reported as unknown, never running', () {
      final store = StackStore.seeded(
        _stack(
          band: _band(
            children: const [
              WireChildSummary(id: 1, status: 'running', label: 'Paused'),
            ],
          ),
          extra: [
            _completionNode(
              _completion(
                id: 1,
                outcome: 'running',
                failed: true,
                endedAt: 1000,
              ),
              key: 'completion:sub:1',
            ),
          ],
        ),
      );

      final overview = _overview(store);

      final child = overview.children.single;
      expect(
        child.status,
        'unknown',
        reason: 'an outcome word this build does not know is never running',
      );
      expect(child.running, isFalse);
      expect(child.done, isFalse);
      expect(child.failed, isFalse);
      expect(overview.runningCount, 0);
      store.dispose();
    });

    test('an absent drill keeps its report and failure text', () {
      final store = StackStore.seeded(
        _stack(
          band: _band(
            children: const [
              WireChildSummary(id: 1, status: 'done', label: 'Review'),
            ],
          ),
          extra: [
            _completionNode(
              _completion(
                id: 1,
                outcome: 'done',
                report: '## Review\nEverything passed.',
                error: 'no failure',
              ),
            ),
          ],
        ),
      );

      final overview = _overview(store);
      final child = overview.children.single;

      expect(child.drillable, isFalse, reason: 'drillable absent is no drill');
      expect(child.report, '## Review\nEverything passed.');
      expect(child.failure, 'no failure');
      store.dispose();
    });

    test('two hosts sharing ids keep their children apart', () {
      final snapshot = _stack(
        band: _band(
          children: const [
            WireChildSummary(
              id: 7,
              status: 'running',
              label: 'Review',
              headline: 'Reading',
            ),
          ],
          entities: const [
            WireBandEntity(
              ref: 'sub:7',
              label: '#7 Review',
              detail: 'shell.run',
              startedAt: 1000,
            ),
          ],
        ),
      );
      final studioStore = StackStore.seeded(snapshot);
      final laptopStore = StackStore.seeded(snapshot);

      final studio = _overview(studioStore, thread: _thread(host: 'studio'));
      final laptop = _overview(laptopStore, thread: _thread(host: 'laptop'));

      expect(studio.children.single.id, 7);
      expect(laptop.children.single.id, 7);
      expect(studio.children.single.host, 'studio');
      expect(laptop.children.single.host, 'laptop');
      expect(studio.children, isNot(laptop.children));
      expect(studio.children.single, isNot(laptop.children.single));
      expect(
        studio.children.single.hashCode,
        isNot(laptop.children.single.hashCode),
      );
      expect(studio.runningCount, 1);
      expect(laptop.runningCount, 1);
      studioStore.dispose();
      laptopStore.dispose();
    });

    test('a disposed source still reports its held evidence', () {
      final store = StackStore.seeded(
        _stack(
          band: _band(
            children: const [
              WireChildSummary(
                id: 7,
                status: 'running',
                label: 'Review',
                headline: 'Reading',
              ),
            ],
            entities: const [
              WireBandEntity(
                ref: 'sub:7',
                label: '#7 Review',
                detail: 'shell.run',
              ),
            ],
          ),
        ),
      );
      final before = _overview(store);
      expect(before.children.single.id, 7);
      expect(store.disposed, isFalse);

      store.dispose();
      expect(store.disposed, isTrue);

      final after = _overview(store);
      expect(after.children.single.id, 7);
      expect(after.runningCount, 1);
      expect(after, before);

      // A different source with the same session and revision never reads
      // the disposed source's index.
      final replacement = StackStore.seeded(
        _stack(
          band: _band(
            children: const [
              WireChildSummary(id: 9, status: 'done', label: 'Other'),
            ],
          ),
        ),
      );
      final other = _overview(replacement);
      expect(other.children.single.id, 9);
      expect(other.children.single.status, 'done');
      expect(other.runningCount, 0);
      replacement.dispose();
    });

    test('the evidence index is rebuilt per stack revision', () {
      final store = StackStore.seeded(
        _stack(
          band: _band(
            children: const [
              WireChildSummary(
                id: 1,
                status: 'running',
                label: 'One',
                headline: 'Working',
              ),
            ],
          ),
        ),
      );

      final first = _overview(store);
      final second = _overview(store);
      expect(first.children.single.status, 'running');
      expect(second.children, first.children);
      expect(second.runningCount, 1);

      // A patch moves the revision: the index follows the new tree without
      // a fetch, and without a clock tick.
      store.onUpdate({
        'kind': 'stack_patch',
        'rev': 2,
        'baseRev': 1,
        'roots': ['turn:1'],
        'upsert': [
          {
            'id': 'band',
            'kind': 'band',
            'band': {
              'done': 0,
              'total': 0,
              'children': [
                {
                  'id': 1,
                  'status': 'done',
                  'label': 'One',
                  'headline': 'Finished',
                  'drillable': true,
                },
              ],
            },
          },
        ],
      });

      final third = _overview(store);
      expect(store.rev, 2);
      expect(third.children.single.status, 'done');
      expect(third.children.single.headline, 'Finished');
      expect(third.children.single.drillable, isTrue);
      expect(third.runningCount, 0);
      expect(third.children, isNot(first.children));
      store.dispose();
    });

    test('a parked transcript claims no running work', () {
      final store = StackStore.seeded(
        _stack(
          band: _band(
            done: 1,
            total: 2,
            children: const [
              WireChildSummary(
                id: 7,
                status: 'running',
                label: 'Review',
                headline: 'Reading',
              ),
              WireChildSummary(id: 8, status: 'done', label: 'Docs'),
            ],
            entities: const [
              WireBandEntity(
                ref: 'sub:7',
                label: '#7 Review',
                detail: 'shell.run',
              ),
            ],
          ),
        ),
      );

      final live = _overview(store);
      expect(live.runningCount, 1);
      expect(live.children[0].status, 'running');
      expect(live.children[1].status, 'done');

      final parked = _overview(
        store,
        thread: _thread(todosDone: 1, todosTotal: 2, contextPct: 40),
        historical: true,
      );
      expect(
        parked.children[0].status,
        'unknown',
        reason: 'a detached snapshot never implies running work now',
      );
      expect(parked.children[0].running, isFalse);
      expect(parked.children[1].status, 'done');
      expect(parked.runningCount, 0);
      expect(
        parked.contextPct,
        isNull,
        reason: 'a parked transcript does not borrow live fleet usage',
      );
      expect(parked.historical, isTrue);
      store.dispose();
    });
  });

  group('route and context fields', () {
    test('the band estimates are the session estimates', () {
      final store = StackStore.seeded(
        _stack(
          band: _band(
            done: 0,
            total: 0,
            model: 'deepseek-v4.1-flash',
            provider: 'ollama-cloud',
            estimatedTokens: 12000,
            maxTokens: 64000,
          ),
        ),
      );

      final overview = _overview(
        store,
        thread: _thread(
          id: 's-9',
          model: 'other-model',
          provider: 'other-provider',
          contextPct: 88,
          todosDone: 1,
          todosTotal: 2,
        ),
      );

      expect(overview.model, 'deepseek-v4.1-flash');
      expect(overview.provider, 'ollama-cloud');
      expect(overview.estimatedTokens, 12000);
      expect(overview.maxTokens, 64000);
      expect(
        overview.contextPct,
        isNull,
        reason: 'another agent ratio never replaces the session estimates',
      );
      expect(
        overview.total,
        0,
        reason: 'the thread plan is not borrowed either',
      );
      store.dispose();
    });

    test('an external agent carries its own model and effort, no route', () {
      final store = StackStore.seeded(_stack());
      final external = _overview(
        store,
        thread: _thread(
          agent: 'Claude Agent',
          model: 'Opus 5.6',
          effort: 'High',
        ),
      );
      expect(external.agent, 'Claude Agent');
      expect(external.model, 'Opus 5.6');
      expect(external.effort, 'High');
      expect(external.provider, isNull);
      expect(external.preset, isNull);
      store.dispose();

      // An older daemon reports Marshal's own route for the session: none of
      // it is shown on an external agent.
      final old = StackStore.seeded(_stack());
      final stale = _overview(
        old,
        thread: _thread(
          agent: 'Claude Agent',
          model: 'deepseek-v4.1-flash',
          provider: 'ollama-cloud',
          preset: 'ollama-cloud/deepseek-v4.1-flash',
        ),
      );
      expect(stale.agent, 'Claude Agent');
      expect(stale.model, isNull);
      expect(stale.provider, isNull);
      expect(stale.preset, isNull);
      old.dispose();
    });

    test('an omitted Fleet percentage stays unknown', () {
      final store = StackStore.seeded(_stack());
      final omitted = _overview(store, thread: _thread());
      expect(omitted.contextPct, isNull);
      expect(omitted.estimatedTokens, isNull);
      expect(omitted.maxTokens, isNull);
      store.dispose();

      final reported = StackStore.seeded(_stack());
      final present = _overview(reported, thread: _thread(contextPct: 55));
      expect(present.contextPct, 55);
      expect(present.estimatedTokens, isNull);
      expect(present.maxTokens, isNull);
      reported.dispose();
    });
  });
}
