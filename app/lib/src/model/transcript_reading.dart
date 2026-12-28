import 'package:flutter/foundation.dart';

import 'age.dart';
import 'marshal_watch_model.dart' show marshalUpdatePrefix;
import 'stack_store.dart';
import 'thread_view_state.dart';
import 'transcript_activity.dart';

/// The Reading view of a transcript (docs/studio-transcripts, section 4):
/// each turn is its prompt, one line for the work and the answer, worked out
/// from the tree the store holds.
///
/// It draws nothing. It says which rows there are, in what order and which of
/// them are open, so every rule about what is folded is a plain unit test.

/// What one row of the Reading view is.
enum ReadingKind {
  /// What started the turn.
  prompt,

  /// The one line for everything a finished turn did.
  workLine,

  /// The running turn's steps older than the newest five.
  earlier,

  /// A finished step, as one row.
  step,

  /// Everything the turn has finished thinking, as one line.
  thoughts,

  /// The step being worked on.
  current,

  /// Calls of one kind inside an open step.
  calls,

  /// Any other node, drawn by its kind.
  node,

  /// Why a turn ended without an answer.
  end,

  /// The turn's repeated harness notices, as one line.
  footnote,

  /// The agent's answer.
  answer,
}

/// One row of the Reading view.
@immutable
class ReadingEntry {
  const ReadingEntry({
    required this.kind,
    required this.id,
    required this.turnId,
    this.ids = const [],
    this.depth = 0,
    this.open = false,
    this.words = '',
    this.failure,
    this.group,
    this.lines = const [],
    this.lastTurn = false,
    this.firstTurn = false,
    this.duration,
  });

  final ReadingKind kind;

  /// The node the row draws, or a key of its own (`work:<turn>`) for a row
  /// that is not one node.
  final String id;

  /// The turn the row belongs to.
  final String turnId;

  /// The source nodes the row stands for: what an accessory, a selection or a
  /// move to a node finds it by.
  final List<String> ids;

  /// 1 for a row inside an open step.
  final int depth;

  /// Whether the row's disclosure is open.
  final bool open;

  /// The words of a row that is not a node.
  final String words;

  /// The failures a work line counts, or null when nothing failed.
  final String? failure;

  /// The calls of a [ReadingKind.calls] row.
  final ActivityGroup? group;

  /// The full text of a footnote's notices.
  final List<String> lines;

  /// Whether the turn is the transcript's last.
  final bool lastTurn;

  /// How long a turn's work took, on its work line.
  final int? duration;

  /// Whether the turn is the transcript's first.
  final bool firstTurn;

  @override
  String toString() => 'ReadingEntry(${kind.name}, $id)';
}

/// The key of a turn's work line disclosure.
String workKey(String turnId) => 'work:$turnId';

/// The key of one step's disclosure.
String stepKey(String stepId) => 'step:$stepId';

/// The key of a running turn's earlier steps.
String earlierKey(String turnId) => 'earlier:$turnId';

/// The key of a long prompt's card.
String promptKey(String nodeId) => 'prompt:$nodeId';

/// The key of a review's written report.
String writtenKey(String turnId) => 'written:$turnId';

/// The key of a turn's footnote.
String footnoteKey(String turnId) => 'footnote:$turnId';

/// The key of the line for a turn's finished thinking.
String thoughtsKey(String turnId) => 'thoughts:$turnId';

/// The key that opens the thinking still going on.
const liveThoughtKey = 'thoughts:live';

/// The wire node id of the thinking still going on.
const liveThinkingNodeId = 'think:live';

/// Whether [node] is the thinking still going on.
bool isLiveThinking(WireNode node) =>
    (node.live ?? false) || node.id == liveThinkingNodeId;

/// One finished thought.
typedef Thought = ({String text, int durationMs});

/// The finished thinking of [turnId], with the nodes it came from: its steps'
/// thoughts and those outside any step. Blank ones are left out, and so is
/// the live one. A missing duration is 0.
({List<Thought> thoughts, List<String> nodes}) _thoughtsIn(
  StackStore store,
  String turnId, [
  List<WireNode>? turnNodes,
]) {
  final thoughts = <Thought>[];
  final nodes = <String>[];
  final turns = turnNodes == null
      ? [
          for (final (id, top) in _turnsOf(store))
            if (id == turnId) top,
        ]
      : [turnNodes];
  void add(WireNode node, String? text, int? durationMs) {
    final trimmed = (text ?? '').trim();
    if (trimmed.isEmpty) return;
    thoughts.add((text: trimmed, durationMs: durationMs ?? 0));
    if (!nodes.contains(node.id)) nodes.add(node.id);
  }

  void walk(WireNode node) {
    if (node.kind == 'step') {
      for (final thought in node.step?.thoughts ?? const []) {
        add(node, thought.text, thought.durationMs);
      }
      return;
    }
    if (node.kind == 'thinking') {
      if (isLiveThinking(node)) return;
      final thinking = node.thinking;
      if (thinking == null) return;
      add(node, thinking.text, thinking.durationMs);
      return;
    }
    for (final child in node.children ?? const <String>[]) {
      if (store.node(child) case final each?) walk(each);
    }
  }

  for (final top in turns) {
    for (final node in top) {
      walk(node);
    }
  }
  return (thoughts: thoughts, nodes: nodes);
}

/// What [turnId] has finished thinking, in order: the thoughts of its steps,
/// and those outside any step. Blank ones are left out, and so is the live
/// one. A missing duration is 0.
List<Thought> thoughtsOf(StackStore store, String turnId) =>
    _thoughtsIn(store, turnId).thoughts;

/// What the line for [thoughts] says: "Thought for 12s" for one, "Thought 4
/// times · 1m 10s" for several. A total of zero is not said: "Thought", or
/// "Thought 4 times".
String thoughtWords(List<Thought> thoughts) {
  if (thoughts.isEmpty) return 'Thought';
  final total = thoughts.fold<int>(0, (sum, t) => sum + t.durationMs);
  // Decided in the unit that is printed: a sub-second total would say "0s".
  final span = total >= 1000 ? spanOf(Duration(milliseconds: total)) : null;
  if (thoughts.length == 1) {
    return span == null ? 'Thought' : 'Thought for $span';
  }
  final times = 'Thought ${thoughts.length} times';
  return span == null ? times : '$times · $span';
}

/// What a turn that a restart stopped says.
const stoppedByRestart = 'Stopped by a restart';

/// The request [turnId] was started with, when it can be sent again: a
/// person's own words. Null for a turn the bridge started and for one whose
/// prompt is not in the tree.
String? promptToRunAgain(StackStore store, String turnId) {
  for (final (id, nodes) in _turnsOf(store)) {
    if (id != turnId) continue;
    for (final node in nodes) {
      if (!isPromptNode(node)) continue;
      final content = node.message?.content ?? '';
      final text = content.trim();
      if (text.isEmpty) return null;
      if (text.startsWith(marshalUpdatePrefix) ||
          text.startsWith('[turn interrupted]')) {
        return null;
      }
      return content;
    }
    return null;
  }
  return null;
}

/// How many finished steps a running turn shows before folding the rest.
const shownFinishedSteps = 5;

/// How long a prompt is before it becomes a task card.
const longPromptCharacters = 1200;

/// How many lines a prompt has before it becomes a task card.
const longPromptLines = 15;

/// Whether [text] is long enough to be drawn as a card.
bool isLongPrompt(String text) =>
    text.length > longPromptCharacters ||
    '\n'.allMatches(text).length >= longPromptLines;

/// The first paragraph of [text]: what a card shows of a long prompt.
String firstParagraph(String text) =>
    text.trim().split(RegExp(r'\n[ \t\r]*\n')).first.trim();

/// The fixed first words of the stored notices about the harness
/// (`session.IsHarnessNotice`): a message saved before the content type
/// existed is plain, so its text is what identifies it.
const _harnessOpenings = [
  'Pre-write snapshot unavailable in ',
  'Pre-write snapshot not recorded for ',
  'Turn-start snapshot unavailable in ',
  'Turn-start snapshot not recorded for ',
  'Snapshot maintenance unavailable in ',
  'Restarting on ',
  'A new marshal build could not start (',
];

String _role(WireNode node) => (node.message?.role ?? '').trim().toLowerCase();

String _contentType(WireNode node) =>
    (node.message?.contentType ?? '').trim().toLowerCase();

/// Whether [node] is a notice about the harness itself.
bool isHarnessNotice(WireNode node) {
  if (node.kind != 'message' || _role(node) != 'system') return false;
  final type = _contentType(node);
  if (type == 'harness_notice') return true;
  if (type.isNotEmpty && type != 'plain') return false;
  final text = node.message?.content ?? '';
  return _harnessOpenings.any(text.startsWith);
}

bool _isSnapshotNotice(String text) =>
    text.contains('snapshot') &&
    !text.startsWith('Restarting on ') &&
    !text.startsWith('A new marshal build');

/// Whether [node] is what started a turn: a person's or a caller's prompt,
/// rather than a report or a steer that arrived while it ran.
bool isPromptNode(WireNode node) {
  if (node.kind != 'message' || _role(node) != 'user') return false;
  final type = _contentType(node);
  return type != 'steering' &&
      type != 'subagent_report' &&
      type != 'watch_report';
}

bool _isSteeringNode(WireNode node) =>
    node.kind == 'message' &&
    _role(node) == 'user' &&
    _contentType(node) == 'steering';

/// What a harness message says about how the turn ended, or null when it says
/// nothing about that.
String? _endWords(WireNode node) {
  if (node.kind != 'message' || _role(node) != 'system') return null;
  final text = (node.message?.content ?? '').trim();
  if (text == 'Agent turn cancelled.') return 'Stopped by you';
  for (final opening in const [
    '✘ Turn failed: ',
    '✘ Plan authoring failed: ',
  ]) {
    if (text.startsWith(opening)) {
      return 'Failed: ${text.substring(opening.length)}';
    }
  }
  return null;
}

bool _isInterruptMarker(WireNode node) =>
    node.kind == 'message' &&
    _role(node) == 'user' &&
    (node.message?.content ?? '').startsWith('[turn interrupted]');

bool _userStopped(String? reason) => const {
  'user',
  'interrupted',
  'cancelled',
  'canceled',
  'steer',
  'steered',
}.contains((reason ?? '').trim().toLowerCase());

bool _callFailed(WireCall call) {
  if (_userStopped(call.killedReason)) return false;
  return call.failed == true ||
      (call.error ?? '').trim().isNotEmpty ||
      (call.exitCode != null && call.exitCode != 0);
}

/// Whether a tool node needs a person's eye, so it is never folded: a
/// destructive or environment-changing call, or one whose approval is waiting
/// or was refused.
bool neverFolded(WireNode node) {
  for (final call in node.tool?.calls ?? const <WireCall>[]) {
    final risk = (call.risk ?? '').trim().toLowerCase();
    if (risk == 'destructive' || risk == 'environment') return true;
    final approval = (call.approval ?? '').trim().toLowerCase();
    if (approval == 'pending' || approval == 'denied') return true;
  }
  return false;
}

/// Whether [node] changed a file: a call that wrote, edited, patched, moved or
/// deleted one.
bool changesFiles(WireNode node) {
  final tool = node.tool;
  if (tool == null) return false;
  final name = tool.name.trim().toLowerCase();
  final verb = (tool.verb ?? '').trim().toLowerCase();
  const writing = {
    'write',
    'edit',
    'patch',
    'create',
    'delete',
    'remove',
    'move',
    'apply',
  };
  if (writing.contains(verb)) return true;
  return name == 'file.write_patch' ||
      name.endsWith('.write') ||
      name.endsWith('.edit') ||
      name.endsWith('.patch') ||
      name.endsWith('.delete') ||
      name.endsWith('.move');
}

/// Every node under [id], itself first.
Iterable<WireNode> _subtree(StackStore store, String id) sync* {
  final node = store.node(id);
  if (node == null) return;
  yield node;
  for (final child in node.children ?? const <String>[]) {
    yield* _subtree(store, child);
  }
}

/// A step's title: the agent's own headline, else the label the wire worked
/// out from its calls, else nothing.
String stepTitle(WireStep step) {
  final headline = step.headline.trim();
  return headline.isNotEmpty ? headline : (step.label ?? '').trim();
}

/// The failed calls under the step [id].
int failedCallsIn(StackStore store, String id) {
  var failed = 0;
  for (final node in _subtree(store, id)) {
    for (final call in node.tool?.calls ?? const <WireCall>[]) {
      if (_callFailed(call)) failed++;
    }
  }
  return failed;
}

/// A span in the words a work line uses: "41 s", "13 min", "1 h 5 min".
String spanWords(int milliseconds) {
  final seconds = milliseconds ~/ 1000;
  if (seconds < 60) return '$seconds s';
  final minutes = seconds ~/ 60;
  if (minutes < 60) return '$minutes min';
  return '${minutes ~/ 60} h ${minutes % 60} min';
}

/// One turn's nodes, sorted into what the Reading view does with each.
class _Turn {
  _Turn(this.store, this.id, this.nodes);

  final StackStore store;
  final String id;
  final List<WireNode> nodes;

  WireNode? prompt;
  WireNode? answer;
  String? end;
  WireNode? endNode;
  final notices = <WireNode>[];
  final work = <WireNode>[];
  WireReceipt? receipt;

  bool get anyLive => nodes.any(
    (node) => _subtree(
      store,
      node.id,
    ).any((n) => (n.live ?? false) || n.tool?.running != null),
  );

  void sort({required bool Function(_Turn) running}) {
    for (final node in nodes) {
      if (prompt == null && isPromptNode(node)) {
        prompt = node;
      } else if (node.kind == 'final') {
        if (answer != null) work.add(answer!);
        answer = node;
      } else if (node.kind == 'receipt') {
        receipt = node.receipt;
      } else if (isHarnessNotice(node)) {
        notices.add(node);
      } else if (_endWords(node) case final words?) {
        end = words;
        endNode = node;
      } else {
        work.add(node);
      }
    }
    if (end == null && work.any(_isInterruptMarker)) end = 'Interrupted';
    // A turn that ended on plain prose has that prose as its answer.
    if (answer == null && end == null && !running(this)) {
      final last = work.isEmpty ? null : work.last;
      if (last != null &&
          last.kind == 'message' &&
          !const {'user', 'system'}.contains(_role(last)) &&
          (last.message?.content ?? '').trim().isNotEmpty) {
        answer = last;
        work.removeLast();
      }
    }
  }

  List<WireNode> get steps => [
    for (final node in work)
      if (node.kind == 'step') node,
  ];

  /// Every call the turn made, wherever it sits in the tree.
  Iterable<WireNode> get tools => [
    for (final node in nodes)
      for (final each in _subtree(store, node.id))
        if (each.kind == 'tool' && each.tool != null) each,
  ];

  bool get edited => (receipt?.files ?? 0) > 0 || tools.any(changesFiles);

  int? get duration {
    final recorded = receipt?.durationMs;
    if (recorded != null && recorded > 0) return recorded;
    int? from;
    int? to;
    for (final node in steps) {
      final start = node.step?.startedAt;
      final end = node.step?.endedAt;
      if (start != null && (from == null || start < from)) from = start;
      if (end != null && (to == null || end > to)) to = end;
    }
    if (from == null || to == null || to <= from) return null;
    return to - from;
  }

  String get workWords {
    final span = duration;
    final count = steps.length;
    var calls = 0;
    for (final node in tools) {
      calls += node.tool?.calls?.length ?? 0;
    }
    return [
      span == null ? 'What it did' : 'Worked for ${spanWords(span)}',
      if (count > 0)
        count == 1 ? '1 step' : '$count steps'
      else if (calls > 0)
        calls == 1 ? '1 call' : '$calls calls',
    ].join(' · ');
  }

  String? get failureWords {
    var failed = 0;
    var commands = 0;
    for (final node in tools) {
      final name = node.tool!.name;
      for (final call in node.tool!.calls ?? const <WireCall>[]) {
        if (!_callFailed(call)) continue;
        failed++;
        if (name.startsWith('shell') || name == 'ext.execute') commands++;
      }
    }
    if (failed == 0) return null;
    final noun = commands == failed ? 'command' : 'call';
    return failed == 1 ? '1 $noun failed' : '$failed ${noun}s failed';
  }

  String get footnoteWords {
    final count = notices.length;
    final snapshots = notices.every(
      (node) => _isSnapshotNotice(node.message!.content),
    );
    if (!snapshots) {
      final first = notices.first.message!.content.split('\n').first;
      return count == 1 ? first : '$first ($count notices)';
    }
    final words = count == 1 ? '1 warning' : '$count warnings';
    return edited
        ? 'Undo was unavailable for this turn’s edits ($words)'
        : 'Undo was unavailable in this turn ($words)';
  }
}

/// The turns [store] holds, each with its own nodes. A root that is not a turn
/// is a turn of its own.
List<(String, List<WireNode>)> _turnsOf(StackStore store) => [
  for (final root in store.roots)
    if (store.node(root) case final node?)
      (
        root,
        node.kind == 'turn'
            ? [
                for (final child in node.children ?? const <String>[])
                  if (store.node(child) case final c? when c.kind != 'band') c,
              ]
            : node.kind == 'band'
            ? <WireNode>[]
            : [node],
      ),
];

/// The rows of the Reading view, and the turn still running, if one is.
///
/// [running] is whether the session is working, when the caller knows: false
/// means every turn has finished, true that the last one is running until its
/// answer lands, and null that only the tree's own live nodes say.
///
/// [waiting] is whether the last turn is waiting for the person. Such a turn
/// has not ended: its last step is drawn as the current one, with its text,
/// and it is not the running turn.
///
/// [inline] is the log: no step is folded away unless the person folds it.
/// [answerFirst] is the chat: the answer comes before the line for its work,
/// every finished step of a running turn folds into one line, and the call in
/// progress is drawn by the current step rather than as a row of its own.
///
/// [runningBelow] says the running call's own row is left to the status line
/// below the conversation, so it is drawn neither in the current entry's
/// [ReadingEntry.ids] nor as a row of its own. A call that is never folded
/// keeps its row either way.
({List<ReadingEntry> entries, String? runningTurn}) readingLayout(
  StackStore store,
  ThreadViewState view, {
  bool? running,
  bool waiting = false,
  bool inline = false,
  bool answerFirst = false,
  bool runningBelow = false,
}) {
  final entries = <ReadingEntry>[];
  String? runningTurn;
  final turns = _turnsOf(store);
  for (final (index, (turnId, nodes)) in turns.indexed) {
    final turn = _Turn(store, turnId, nodes);
    final last = index == turns.length - 1;
    bool isRunning(_Turn turn) {
      if (!last || running == false) return false;
      if (turn.anyLive) return true;
      return running == true && turn.answer == null && turn.end == null;
    }

    bool hasNotEnded(_Turn turn) => turn.answer == null && turn.end == null;
    bool waitingNow(_Turn turn) =>
        waiting && last && running != true && hasNotEnded(turn);
    turn.sort(running: (t) => isRunning(t) || waitingNow(t));
    final live = isRunning(turn);
    if (live) runningTurn = turnId;
    final waits = !live && waitingNow(turn);

    ReadingEntry entry(
      ReadingKind kind,
      String id, {
      List<String>? ids,
      int depth = 0,
      bool open = false,
      String words = '',
      String? failure,
      ActivityGroup? group,
      List<String> lines = const [],
      int? duration,
    }) => ReadingEntry(
      kind: kind,
      id: id,
      turnId: turnId,
      ids: ids ?? [id],
      depth: depth,
      open: open,
      words: words,
      failure: failure,
      group: group,
      lines: lines,
      duration: duration,
      lastTurn: last,
      firstTurn: index == 0,
    );

    /// The rows of one open step's calls, grouped by what they did.
    void calls(WireNode step, {bool finished = true}) {
      final children = [
        for (final id in step.children ?? const <String>[])
          if (store.node(id) case final child?)
            if (!neverFolded(child) &&
                (finished || child.tool?.running == null))
              id,
      ];
      for (final group in projectActivity(store, children)) {
        if (group.kind != ActivityKind.diagnostics &&
            !group.isGrouped &&
            group.count <= 1) {
          entries.add(entry(ReadingKind.node, group.firstId, depth: 1));
          continue;
        }
        final open = view.groupExpanded(group.firstId);
        entries.add(
          entry(
            ReadingKind.calls,
            group.firstId,
            ids: group.ids,
            depth: 1,
            open: open,
            group: group,
          ),
        );
        if (open && group.kind != ActivityKind.diagnostics) {
          for (final id in group.ids) {
            entries.add(entry(ReadingKind.node, id, depth: 1));
          }
        }
      }
    }

    /// The calls of [step] that are never folded.
    void flagged(WireNode step) {
      for (final id in step.children ?? const <String>[]) {
        final child = store.node(id);
        if (child != null && neverFolded(child)) {
          entries.add(entry(ReadingKind.node, id, depth: 1));
        }
      }
    }

    void stepRow(WireNode node) {
      final step = node.step;
      if (step == null) return;
      final children = node.children ?? const <String>[];
      // A step with no title and no calls has nothing to say in one row.
      if (stepTitle(step).isEmpty && children.isEmpty) return;
      final open = view.openChoice(stepKey(node.id)) ?? false;
      entries.add(entry(ReadingKind.step, node.id, open: open));
      if (open) calls(node);
      flagged(node);
    }

    bool outside(WireNode node) => _isSteeringNode(node) || neverFolded(node);

    final prompt = turn.prompt;
    if (prompt != null) {
      entries.add(
        entry(
          ReadingKind.prompt,
          prompt.id,
          open: view.openChoice(promptKey(prompt.id)) ?? false,
        ),
      );
    }

    void footnote() {
      if (turn.notices.isEmpty) return;
      entries.add(
        entry(
          ReadingKind.footnote,
          'footnote:$turnId',
          ids: [for (final node in turn.notices) node.id],
          open: view.openChoice(footnoteKey(turnId)) ?? false,
          words: turn.footnoteWords,
          lines: [for (final node in turn.notices) node.message!.content],
        ),
      );
    }

    // Repeated warnings the harness notices do not cover are still one row.
    final repeated = <String, ActivityGroup>{};
    final covered = <String>{};
    for (final group in projectActivity(store, [
      for (final node in turn.work) node.id,
    ])) {
      if (group.kind != ActivityKind.diagnostics || group.count < 2) continue;
      repeated[group.firstId] = group;
      covered.addAll(group.ids.skip(1));
    }
    void workNode(WireNode node) {
      final group = repeated[node.id];
      if (group != null) {
        entries.add(
          entry(ReadingKind.calls, node.id, ids: group.ids, group: group),
        );
      } else if (!covered.contains(node.id)) {
        entries.add(entry(ReadingKind.node, node.id));
      }
    }

    final held = view.held(turnId);
    final answer = turn.answer;
    final answerEntry = answer == null
        ? null
        : entry(
            ReadingKind.answer,
            answer.id,
            open: view.openChoice(writtenKey(turnId)) ?? false,
          );
    var answerPlaced = false;
    final thinking = _thoughtsIn(store, turnId, nodes);
    final thoughtSources = thinking.nodes.toSet();
    final thoughtsEntry = thinking.thoughts.isEmpty
        ? null
        : entry(
            ReadingKind.thoughts,
            thoughtsKey(turnId),
            ids: thinking.nodes,
            open: view.openChoice(thoughtsKey(turnId)) ?? false,
            words: thoughtWords(thinking.thoughts),
          );
    if (live || held || waits) {
      final steps = turn.steps;
      final current = steps.isEmpty ? null : steps.last;
      var thoughtsPlaced = false;
      void placeThoughts() {
        if (thoughtsEntry == null || thoughtsPlaced) return;
        entries.add(thoughtsEntry);
        thoughtsPlaced = true;
      }

      final finished = steps.isEmpty
          ? steps
          : steps.sublist(0, steps.length - 1);
      final showAll = view.openChoice(earlierKey(turnId)) ?? false;
      final shown = inline
          ? finished.length
          : answerFirst
          ? 0
          : shownFinishedSteps;
      final folded = finished.length > shown && !showAll
          ? finished.length - shown
          : 0;
      var seen = 0;
      if (finished.length > shown) {
        entries.add(
          entry(
            ReadingKind.earlier,
            'earlier:$turnId',
            ids: [for (final node in finished.take(folded)) node.id],
            open: showAll,
            words:
                '${finished.length - shown} earlier step'
                '${finished.length - shown == 1 ? '' : 's'}',
          ),
        );
      }
      for (final node in turn.work) {
        if (node.kind == 'step') {
          final hidden = seen < folded;
          seen++;
          if (node.id == current?.id) {
            placeThoughts();
            final open = view.openChoice(stepKey(node.id)) ?? false;
            final inProgress = [
              for (final id in node.children ?? const <String>[])
                if (store.node(id) case final child?)
                  if (child.tool?.running != null && !neverFolded(child)) id,
            ];
            entries.add(
              entry(
                ReadingKind.current,
                node.id,
                ids: [node.id, if (answerFirst && !runningBelow) ...inProgress],
                open: open,
              ),
            );
            if (open) calls(node, finished: false);
            flagged(node);
            // The call in progress, one line. Said below the conversation
            // instead, it has no row of its own here.
            if (!answerFirst && !runningBelow) {
              for (final id in inProgress) {
                entries.add(entry(ReadingKind.node, id));
              }
            }
          } else if (hidden) {
            flagged(node);
          } else {
            stepRow(node);
          }
        } else if (seen < folded && !outside(node)) {
          continue;
        } else if (node.kind == 'thinking' &&
            isLiveThinking(node) &&
            runningBelow) {
          // The live thinking is named by the status line below, so it has no
          // row of its own here.
        } else if (thoughtSources.contains(node.id)) {
          // Its words are in the line for the turn's finished thinking.
        } else if (last &&
            runningBelow &&
            !neverFolded(node) &&
            node.tool?.running != null) {
          // A call running at the turn's own level is named by the status
          // line below, so it has no row of its own here (P9).
        } else {
          workNode(node);
        }
      }
      placeThoughts();
      footnote();
    } else {
      final hasWork = turn.work.isNotEmpty;
      final open = hasWork
          ? view.openChoice(workKey(turnId)) ??
                (inline || turn.answer == null && turn.prompt != null)
          : false;
      final workAt = entries.length;
      if (hasWork) {
        entries.add(
          entry(
            ReadingKind.workLine,
            'work:$turnId',
            ids: [
              for (final node in turn.work)
                if (!outside(node))
                  for (final each in _subtree(store, node.id)) each.id,
            ],
            open: open,
            words: turn.workWords,
            failure: turn.failureWords,
            duration: turn.duration,
          ),
        );
      }
      if (thoughtsEntry != null && hasWork && open) {
        entries.add(thoughtsEntry);
      }
      for (final node in turn.work) {
        if (node.kind == 'step') {
          if (open) {
            stepRow(node);
          } else {
            flagged(node);
          }
        } else if (thoughtSources.contains(node.id)) {
          // Its words are in the line for the turn's finished thinking.
        } else if (open || outside(node)) {
          workNode(node);
        }
      }
      final footnoteAt = entries.length;
      // A notice about lost undo is never folded away from a turn that
      // changed files.
      if (turn.edited || open || !hasWork) footnote();
      // A restart that stopped a turn is named, whether or not it did any
      // work: the answer never came because the process went away.
      final restartStopped =
          turn.prompt != null &&
          turn.answer == null &&
          turn.end == null &&
          turn.notices.any(
            (node) =>
                (node.message?.content ?? '').startsWith('Restarting on '),
          );
      final words = restartStopped
          ? stoppedByRestart
          : turn.answer == null
          ? turn.end ??
                (hasWork && turn.prompt != null
                    ? 'Ended without an answer'
                    : null)
          : turn.end;
      final ending = words == null
          ? null
          : entry(
              ReadingKind.end,
              turn.endNode?.id ?? 'end:$turnId',
              words: words,
            );
      final thoughtsBeforeAnswer = !hasWork && thoughtsEntry != null
          ? thoughtsEntry
          : null;
      if (answerFirst && answerEntry != null) {
        answerPlaced = true;
        final said = [?thoughtsBeforeAnswer, answerEntry, ?ending];
        if (open) {
          entries.insertAll(workAt, said);
        } else if (hasWork) {
          // What is never folded stays above the answer it led to; the line
          // for the rest goes under it.
          final line = entries.removeAt(workAt);
          entries.insertAll(footnoteAt - 1, [...said, line]);
        } else {
          entries.insertAll(footnoteAt, said);
        }
      } else {
        // The thoughts line stands before the ending either way.
        if (thoughtsBeforeAnswer != null) entries.add(thoughtsBeforeAnswer);
        if (ending != null) entries.add(ending);
      }
    }
    if (answerEntry != null && !answerPlaced) entries.add(answerEntry);
  }
  return (entries: entries, runningTurn: runningTurn);
}

/// Opens every Reading disclosure around [nodeId], so a move to it draws it.
/// It notifies nobody: the caller rebuilds.
void revealReading(StackStore store, ThreadViewState view, String nodeId) {
  for (final (turnId, nodes) in _turnsOf(store)) {
    for (final top in nodes) {
      if (!_subtree(store, top.id).any((node) => node.id == nodeId)) continue;
      final node = store.node(nodeId)!;
      if (isPromptNode(node)) {
        view.revealOpen(promptKey(nodeId));
        return;
      }
      if (node.kind == 'final') {
        view.revealOpen(writtenKey(turnId));
        return;
      }
      if (isHarnessNotice(node)) {
        view.revealOpen(footnoteKey(turnId));
      }
      view
        ..revealOpen(workKey(turnId))
        ..revealOpen(earlierKey(turnId));
      // A match inside a thought opens the line that holds it.
      if (node.kind == 'thinking') {
        view.revealOpen(
          isLiveThinking(node) ? liveThoughtKey : thoughtsKey(turnId),
        );
      }
      final needle = view.findQuery.trim().toLowerCase();
      if (node.kind == 'step' &&
          needle.isNotEmpty &&
          (node.step?.thoughts ?? const []).any(
            (thought) =>
                thought.text.trim().isNotEmpty &&
                thought.text.toLowerCase().contains(needle),
          )) {
        view.revealOpen(thoughtsKey(turnId));
      }
      if (top.kind == 'step') {
        view.revealOpen(stepKey(top.id));
        for (final group in projectActivity(store, top.children ?? const [])) {
          if (group.ids.contains(nodeId) &&
              group.kind != ActivityKind.diagnostics &&
              (group.isGrouped || group.count > 1)) {
            view.revealGroup(group.firstId);
          }
        }
      }
      return;
    }
  }
}
