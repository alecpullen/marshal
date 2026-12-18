import 'package:flutter/foundation.dart';

import 'stack_store.dart';

/// What one display group stands for in the transcript.
///
/// A group is either one visible node on its own, adjacent calls of one kind
/// inside a beat aggregated together, or equivalent consecutive diagnostics
/// coalesced by their cause and the resource they affected.
enum ActivityKind {
  /// One node standing on its own.
  single,

  /// Adjacent reads inside one beat.
  reads,

  /// Adjacent searches inside one beat.
  searches,

  /// Adjacent commands inside one beat.
  commands,

  /// Adjacent launches inside one beat, grouped by stable child ID.
  launches,

  /// Equivalent consecutive diagnostics coalesced by cause and resource.
  diagnostics,
}

/// One immutable display group: the source node IDs it covers in order, the
/// boundaries of that range in the visible list, its counts and child IDs, and
/// — for diagnostics — the cause and affected resource.
///
/// It never owns or rewrites a node: every ID in [ids] is the original visible
/// node ID, and [flattenActivity] recovers the whole visible list in order.
@immutable
class ActivityGroup {
  ActivityGroup({
    required this.kind,
    required List<String> ids,
    required this.firstIndex,
    required this.lastIndex,
    this.count = 1,
    Set<int> childIds = const <int>{},
    Set<String> jobIds = const <String>{},
    this.durationMs,
    this.cause = '',
    this.resource = '',
    this.pending = false,
    this.failure = false,
    this.risk = false,
    this.approval = false,
    this.steering = false,
    this.interrupted = false,
    this.rollbackLoss = false,
    this.rollbackLine = '',
    this.recovery = '',
    this.firstAt,
    this.lastAt,
    this.role = '',
  }) : ids = List.unmodifiable(ids),
       childIds = Set.unmodifiable(childIds),
       jobIds = Set.unmodifiable(jobIds),
       assert(ids.isNotEmpty);

  /// What the group aggregates.
  final ActivityKind kind;

  /// Every source node ID the group covers, in visible order.
  final List<String> ids;

  /// Where the group starts in the visible node list.
  final int firstIndex;

  /// Where the group ends in the visible node list (inclusive).
  final int lastIndex;

  /// How many calls or occurrences the group represents.
  final int count;

  /// The distinct subagent child IDs among the grouped launches or calls.
  final Set<int> childIds;

  /// The distinct background job IDs among the grouped calls.
  final Set<String> jobIds;

  /// The total duration of the grouped calls, or null when any call's duration
  /// was not recorded — a missing duration stays unknown rather than zero.
  final int? durationMs;

  /// A diagnostic's cause: what went wrong, including a timeout cause, so two
  /// unrelated timeout causes never look equivalent.
  final String cause;

  /// The resource a diagnostic affected (a workspace, a command title).
  final String resource;

  /// Whether the group holds a pending request (a running call or an approval
  /// still waiting on a person).
  final bool pending;

  /// Whether the group holds a failure that needs action. A user interruption
  /// is not a failure.
  final bool failure;

  /// Whether the group holds a risky call (a destructive call or one awaiting
  /// an answer).
  final bool risk;

  /// Whether the group holds a call carrying an approval.
  final bool approval;

  /// Whether the group holds user steering.
  final bool steering;

  /// Whether the group holds a user interruption, which is distinguished from
  /// a failure.
  final bool interrupted;

  /// Whether the group holds the loss of rollback protection, which stays
  /// visible even when repeated snapshot failures are collapsed.
  final bool rollbackLoss;

  /// The rollback loss line, when the diagnostic reported one.
  final String rollbackLine;

  /// The recovery guidance a diagnostic reported, when it reported one.
  final String recovery;

  /// When the first occurrence was reported.
  final int? firstAt;

  /// When the last occurrence was reported.
  final int? lastAt;

  /// The speaker the group's calls ran as, empty when none named one.
  final String role;

  /// The group's first source node ID.
  String get firstId => ids.first;

  /// The group's last source node ID.
  String get lastId => ids.last;

  /// Whether the group covers more than one source node.
  bool get isGrouped => ids.length > 1;

  @override
  String toString() =>
      'ActivityGroup(${kind.name}, ${ids.length} ids, count $count)';
}

/// An ordered visible node list projected into display groups.
///
/// Adjacent reads, searches, commands and launches of the same kind inside one
/// beat aggregate together. Pending requests, failures needing action, changed
/// speakers, steering, completions and risks are boundaries. Equivalent
/// consecutive diagnostics coalesce by cause and affected resource. Every group
/// keeps its source IDs and first/last boundaries, so [flattenActivity]
/// recovers the original list in order.
List<ActivityGroup> projectActivity(StackStore store, List<String> visibleIds) {
  final groups = <ActivityGroup>[];
  var i = 0;
  while (i < visibleIds.length) {
    final id = visibleIds[i];
    final node = store.node(id);
    if (node == null) {
      groups.add(
        ActivityGroup(
          kind: ActivityKind.single,
          ids: [id],
          firstIndex: i,
          lastIndex: i,
        ),
      );
      i++;
      continue;
    }
    final diagnostic = _diagnosticOf(node);
    if (diagnostic != null) {
      var j = i + 1;
      while (j < visibleIds.length) {
        final next = store.node(visibleIds[j]);
        if (next == null) break;
        final other = _diagnosticOf(next);
        if (other == null ||
            other.cause != diagnostic.cause ||
            other.resource != diagnostic.resource) {
          break;
        }
        j++;
      }
      groups.add(_diagnosticGroup(store, visibleIds, i, j));
      i = j;
      continue;
    }
    final kind = _toolActivity(node);
    if (kind != null && !_isBoundaryTool(node)) {
      final beat = _beatOf(store, id);
      final role = _speakerOf(node.tool!);
      final children = _childIds(node.tool!);
      var j = i + 1;
      while (j < visibleIds.length) {
        final nextId = visibleIds[j];
        final next = store.node(nextId);
        if (next == null) break;
        if (_diagnosticOf(next) != null) break;
        if (_toolActivity(next) != kind) break;
        if (_isBoundaryTool(next)) break;
        if (_beatOf(store, nextId) != beat) break;
        final nextRole = _speakerOf(next.tool!);
        if (_roleChanged(role, nextRole)) break;
        if (kind == 'launch' && !_sameChild(children, next.tool!)) break;
        j++;
      }
      groups.add(_toolGroup(store, visibleIds, i, j, kind));
      i = j;
      continue;
    }
    groups.add(_singleGroup(store, id, node, i));
    i++;
  }
  return groups;
}

/// The visible node IDs the groups cover, in their original order.
///
/// It recovers every source ID of [visibleIds] exactly once, in order.
List<String> flattenActivity(Iterable<ActivityGroup> groups) => [
  for (final group in groups) ...group.ids,
];

/// The group's label for a compact summary: how many calls of its kind.
String activitySummary(ActivityGroup group) => switch (group.kind) {
  ActivityKind.reads => group.count == 1 ? '1 read' : '${group.count} reads',
  ActivityKind.searches =>
    group.count == 1 ? '1 search' : '${group.count} searches',
  ActivityKind.commands =>
    group.count == 1 ? '1 command' : '${group.count} commands',
  ActivityKind.launches =>
    group.count == 1 ? '1 launch' : '${group.count} launches',
  ActivityKind.diagnostics =>
    group.count == 1 ? '1 diagnostic' : '${group.count} diagnostics',
  ActivityKind.single => '1 item',
};

// ---- classification -----------------------------------------------------

/// The tool activity category a node is, or null when it is not an aggregatable
/// call: reads, searches, commands or launches.
String? _toolActivity(WireNode node) {
  if (node.kind != 'tool') return null;
  final tool = node.tool;
  if (tool == null) return null;
  final name = tool.name.trim().toLowerCase();
  final verb = (tool.verb ?? '').trim().toLowerCase();
  final calls = tool.calls ?? const <WireCall>[];
  if ((tool.subagentID ?? 0) > 0 ||
      name == 'agent.run' ||
      calls.any((call) => (call.jobID ?? '').trim().isNotEmpty)) {
    return 'launch';
  }
  if (verb == 'read' ||
      name == 'file.read' ||
      name == 'ext.read' ||
      name.endsWith('.read')) {
    return 'read';
  }
  if (verb == 'search' ||
      name.contains('search') ||
      name == 'symbols' ||
      name == 'symbols.find' ||
      name == 'grep') {
    return 'search';
  }
  if (verb == 'shell' ||
      verb == 'command' ||
      verb == 'run' ||
      verb == 'exec' ||
      verb == 'execute' ||
      name == 'shell.run' ||
      name == 'test.run' ||
      name == 'ext.execute' ||
      name.contains('shell')) {
    return 'command';
  }
  return null;
}

/// Whether a tool node is a boundary no aggregation may cross: a pending
/// request, a failure needing action, a changed speaker's call, or an approval
/// or risk.
bool _isBoundaryTool(WireNode node) {
  final tool = node.tool;
  if (tool == null) return true;
  // A running call is a pending request.
  if (tool.running != null) return true;
  for (final call in tool.calls ?? const <WireCall>[]) {
    if (_callFailed(call)) return true;
    if (_callRisky(call)) return true;
    if (_callApprovalPending(call)) return true;
  }
  return false;
}

bool _callFailed(WireCall call) {
  if (call.failed == true) return true;
  if ((call.error ?? '').trim().isNotEmpty) return true;
  if (call.exitCode != null && call.exitCode != 0) return true;
  if (_isUserInterruptionReason(call.killedReason)) return false;
  if ((call.killedReason ?? '').trim().isNotEmpty) return true;
  return false;
}

bool _callRisky(WireCall call) {
  final risk = (call.risk ?? '').trim().toLowerCase();
  return risk == 'destructive' || risk == 'environment';
}

bool _callApprovalPending(WireCall call) {
  final approval = (call.approval ?? '').trim().toLowerCase();
  return approval == 'pending' || approval == 'denied';
}

bool _callHasApproval(WireCall call) {
  final approval = (call.approval ?? '').trim().toLowerCase();
  return approval.isNotEmpty && approval != 'not_required';
}

bool _isUserInterruptionReason(String? reason) {
  final text = (reason ?? '').trim().toLowerCase();
  return text == 'user' ||
      text == 'interrupted' ||
      text == 'cancelled' ||
      text == 'canceled' ||
      text == 'steer' ||
      text == 'steered';
}

/// The nearest beat (step or turn ancestor) of [id], including the node itself.
String _beatOf(StackStore store, String id) {
  var current = id;
  var node = store.node(id);
  var guard = 0;
  while (node != null && guard++ < 128) {
    if (node.kind == 'step' || node.kind == 'turn') return current;
    final parent = node.parent;
    if (parent == null) break;
    current = parent;
    node = store.node(parent);
  }
  return current;
}

/// The speaker a tool's calls ran as, empty when none named one.
String _speakerOf(WireTool tool) {
  for (final call in tool.calls ?? const <WireCall>[]) {
    final role = (call.role ?? '').trim();
    if (role.isNotEmpty) return role;
  }
  return '';
}

bool _roleChanged(String previous, String next) =>
    previous != next && (previous.isNotEmpty || next.isNotEmpty);

/// The distinct subagent child IDs a tool node carries.
Set<int> _childIds(WireTool tool) {
  final ids = <int>{};
  if ((tool.subagentID ?? 0) > 0) ids.add(tool.subagentID!);
  for (final call in tool.calls ?? const <WireCall>[]) {
    final job = int.tryParse((call.jobID ?? '').trim());
    if (job != null && job > 0) return ids;
  }
  return ids;
}

Set<String> _jobIds(WireTool tool) {
  final ids = <String>{};
  for (final call in tool.calls ?? const <WireCall>[]) {
    final job = (call.jobID ?? '').trim();
    if (job.isNotEmpty) ids.add(job);
  }
  return ids;
}

/// Launches group by their stable child ID: two launches with one child ID
/// belong together, and a launch with no child ID or another child ID is its
/// own.
bool _sameChild(Set<int> previous, WireTool next) {
  final ids = _childIds(next);
  if (previous.isEmpty || ids.isEmpty) return false;
  return previous.length == 1 && ids.length == 1 && previous.first == ids.first;
}

int _callCount(WireTool tool) {
  final calls = tool.calls ?? const <WireCall>[];
  return calls.isEmpty ? 1 : calls.length;
}

int? _durationOf(WireTool tool) {
  final calls = tool.calls ?? const <WireCall>[];
  if (calls.isEmpty) return null;
  var total = 0;
  for (final call in calls) {
    final duration = call.durationMs;
    if (duration == null) return null;
    total += duration;
  }
  return total;
}

int? _atOfNode(WireNode node) {
  final message = node.message;
  if (message?.at != null) return message!.at;
  final runEvent = node.runEvent;
  if (runEvent?.at != null) return runEvent!.at;
  for (final call in node.tool?.calls ?? const <WireCall>[]) {
    if (call.at != null) return call.at;
  }
  final started = node.step?.startedAt;
  if (started != null) return started;
  return node.tool?.running?.startedAt;
}

bool _isInterrupted(WireNode node) {
  final completion = node.completion;
  if (completion != null) {
    final outcome = completion.outcome.trim().toLowerCase();
    if (outcome == 'cancelled' ||
        outcome == 'canceled' ||
        outcome == 'interrupted' ||
        outcome == 'stopped' ||
        outcome == 'aborted') {
      return true;
    }
    if (_isUserInterruptionReason(completion.stopCause)) return true;
  }
  final message = node.message;
  if (message != null) {
    final text = message.content.trim().toLowerCase();
    if (text.startsWith('interrupted') ||
        text.startsWith('the user interrupted')) {
      return true;
    }
  }
  for (final call in node.tool?.calls ?? const <WireCall>[]) {
    if (_isUserInterruptionReason(call.killedReason)) return true;
  }
  return false;
}

/// Whether [node] is a user steering message.
bool _isSteering(WireNode node) {
  final message = node.message;
  if (message == null) return false;
  return (message.contentType ?? '').trim().toLowerCase() == 'steering';
}

bool _groupApproval(WireNode node) {
  for (final call in node.tool?.calls ?? const <WireCall>[]) {
    if (_callHasApproval(call)) return true;
  }
  return false;
}

bool _groupRisk(WireNode node) {
  for (final call in node.tool?.calls ?? const <WireCall>[]) {
    if (_callRisky(call)) return true;
    if (_callApprovalPending(call)) return true;
  }
  return false;
}

// ---- groups -------------------------------------------------------------

ActivityGroup _singleGroup(
  StackStore store,
  String id,
  WireNode node,
  int index,
) {
  final tool = node.kind == 'tool' ? node.tool : null;
  final interrupted = _isInterrupted(node);
  final completion = node.completion;
  final failedCompletion =
      completion != null && completion.failed == true && !interrupted;
  final failedTool = tool != null && _isBoundaryTool(node);
  final messages = node.message;
  final steering = _isSteering(node);
  return ActivityGroup(
    kind: ActivityKind.single,
    ids: [id],
    firstIndex: index,
    lastIndex: index,
    count: tool == null ? 1 : _callCount(tool),
    childIds: tool == null ? const <int>{} : _childIds(tool),
    jobIds: tool == null ? const <String>{} : _jobIds(tool),
    durationMs: tool == null ? null : _durationOf(tool),
    pending: tool?.running != null,
    failure: failedCompletion || (failedTool && _callFailedSome(node)),
    risk: _groupRisk(node),
    approval: _groupApproval(node),
    steering: steering,
    interrupted: interrupted,
    rollbackLoss: _rollbackLossOf(node) != null,
    rollbackLine: _rollbackLossOf(node) ?? '',
    recovery: _recoveryOf(node),
    firstAt: _atOfNode(node),
    lastAt: _atOfNode(node),
    role: tool == null ? (messages?.role ?? '') : _speakerOf(tool),
  );
}

bool _callFailedSome(WireNode node) {
  for (final call in node.tool?.calls ?? const <WireCall>[]) {
    if (_callFailed(call)) return true;
  }
  return false;
}

ActivityGroup _toolGroup(
  StackStore store,
  List<String> visibleIds,
  int from,
  int to,
  String category,
) {
  final ids = visibleIds.sublist(from, to);
  var count = 0;
  final childIds = <int>{};
  final jobIds = <String>{};
  var duration = 0;
  var durationKnown = true;
  var pending = false;
  var failure = false;
  var risk = false;
  var approval = false;
  var interrupted = false;
  String role = '';
  int? firstAt;
  int? lastAt;
  for (final id in ids) {
    final node = store.node(id);
    final tool = node?.tool;
    if (node == null || tool == null) continue;
    count += _callCount(tool);
    childIds.addAll(_childIds(tool));
    jobIds.addAll(_jobIds(tool));
    final ms = _durationOf(tool);
    if (ms == null) {
      durationKnown = false;
    } else {
      duration += ms;
    }
    if (tool.running != null) pending = true;
    if (_isBoundaryTool(node) && _callFailedSome(node)) failure = true;
    if (_groupRisk(node)) risk = true;
    if (_groupApproval(node)) approval = true;
    if (_isInterrupted(node)) interrupted = true;
    final speaker = _speakerOf(tool);
    if (role.isEmpty && speaker.isNotEmpty) role = speaker;
    final at = _atOfNode(node);
    if (at != null) {
      firstAt ??= at;
      lastAt = at;
    }
  }
  return ActivityGroup(
    kind: switch (category) {
      'read' => ActivityKind.reads,
      'search' => ActivityKind.searches,
      'command' => ActivityKind.commands,
      _ => ActivityKind.launches,
    },
    ids: ids,
    firstIndex: from,
    lastIndex: to - 1,
    count: count,
    childIds: childIds,
    jobIds: jobIds,
    durationMs: durationKnown ? duration : null,
    pending: pending,
    failure: failure,
    risk: risk,
    approval: approval,
    interrupted: interrupted,
    role: role,
    firstAt: firstAt,
    lastAt: lastAt,
  );
}

// ---- diagnostics --------------------------------------------------------

/// What a diagnostic reports: its cause and the resource it affected.
typedef _Diagnostic = ({String cause, String resource});

_Diagnostic? _diagnosticOf(WireNode node) {
  if (node.kind == 'runEvent' && node.runEvent != null) {
    final event = node.runEvent!;
    if (!_isDiagnosticRunEvent(event)) return null;
    final cause = [
      event.kind.trim().toLowerCase(),
      (event.severity ?? '').trim().toLowerCase(),
      (event.detail ?? '').trim().toLowerCase(),
      (event.body ?? '').trim().toLowerCase(),
    ].where((part) => part.isNotEmpty).join('|');
    return (cause: cause, resource: (event.title ?? '').trim().toLowerCase());
  }
  if (node.kind == 'message' &&
      node.message != null &&
      node.message!.role == 'system') {
    return _parseDiagnostic(node.message!.content);
  }
  return null;
}

bool _isDiagnosticRunEvent(WireRunEvent event) {
  final kind = event.kind.trim().toLowerCase();
  if (kind == 'verifyfailed' ||
      kind == 'gateskipped' ||
      kind == 'concern' ||
      kind == 'retry') {
    return true;
  }
  final severity = (event.severity ?? '').trim().toLowerCase();
  return severity == 'warn' || severity == 'warning' || severity == 'error';
}

final _snapshotDiagnostic = RegExp(
  r'^(.+?) (?:not recorded|unavailable) (?:for|in) (.+?) \(([^)]+)\)(?::\s*(.*))?$',
);

/// A diagnostic's cause and affected resource, read from its notice text.
///
/// A snapshot warning names its phase, workspace and reason before the colon,
/// and the detail after it. Unrelated timeout causes stay apart because the
/// detail and any `Cause:` line is part of the cause, never dropped silently.
_Diagnostic _parseDiagnostic(String content) {
  final lines = [
    for (final line in content.split(RegExp(r'\r\n|\r|\n')))
      if (line.trim().isNotEmpty) line.trim(),
  ];
  if (lines.isEmpty) return (cause: '', resource: '');
  final first = lines.first;
  final match = _snapshotDiagnostic.firstMatch(first);
  final causeParts = <String>[];
  String resource = '';
  if (match != null) {
    resource = match.group(2)!.trim().toLowerCase();
    causeParts.add(match.group(1)!.trim().toLowerCase());
    causeParts.add(match.group(3)!.trim().toLowerCase());
    final detail = (match.group(4) ?? '').trim();
    if (detail.isNotEmpty) causeParts.add(detail.toLowerCase());
  } else {
    causeParts.add(first.toLowerCase());
  }
  for (final line in lines.skip(1)) {
    final lower = line.toLowerCase();
    if (lower.startsWith('cause:') || lower.contains('timeout')) {
      causeParts.add(lower);
    }
  }
  return (cause: causeParts.join('|'), resource: resource);
}

ActivityGroup _diagnosticGroup(
  StackStore store,
  List<String> visibleIds,
  int from,
  int to,
) {
  final ids = visibleIds.sublist(from, to);
  final diagnostic = _diagnosticOf(store.node(ids.first)!)!;
  var rollbackLine = '';
  var recovery = '';
  var rollbackLoss = false;
  var failure = false;
  var risk = false;
  int? firstAt;
  int? lastAt;
  for (final id in ids) {
    final node = store.node(id);
    if (node == null) continue;
    final loss = _rollbackLossOf(node);
    if (loss != null) {
      rollbackLoss = true;
      if (rollbackLine.isEmpty) rollbackLine = loss;
    }
    final guide = _recoveryOf(node);
    if (recovery.isEmpty && guide.isNotEmpty) recovery = guide;
    final event = node.runEvent;
    if (event != null) {
      final severity = (event.severity ?? '').trim().toLowerCase();
      if (severity == 'error' ||
          event.kind.trim().toLowerCase() == 'verifyfailed') {
        failure = true;
      }
      if (event.kind.trim().toLowerCase() == 'concern') risk = true;
    }
    final at = _atOfNode(node);
    if (at != null) {
      firstAt ??= at;
      lastAt = at;
    }
  }
  return ActivityGroup(
    kind: ActivityKind.diagnostics,
    ids: ids,
    firstIndex: from,
    lastIndex: to - 1,
    count: ids.length,
    cause: diagnostic.cause,
    resource: diagnostic.resource,
    rollbackLoss: rollbackLoss,
    rollbackLine: rollbackLine,
    recovery: recovery,
    failure: failure,
    risk: risk,
    firstAt: firstAt,
    lastAt: lastAt,
  );
}

/// The rollback loss line from [node]'s notice, or null when it reports none.
String? _rollbackLossOf(WireNode node) {
  final content = node.message?.content ?? '';
  if (content.isEmpty) return null;
  final lines = [
    for (final line in content.split(RegExp(r'\r\n|\r|\n')))
      if (line.trim().isNotEmpty) line.trim(),
  ];
  for (final line in lines) {
    final lower = line.toLowerCase();
    if (lower.contains('rollback') &&
        (lower.contains('not recorded') ||
            lower.contains('no rollback') ||
            lower.contains('without') ||
            lower.contains('cannot undo') ||
            lower.contains('failed'))) {
      return line;
    }
  }
  return null;
}

String _recoveryOf(WireNode node) {
  final content = node.message?.content ?? '';
  if (content.isEmpty) return '';
  for (final line in content.split(RegExp(r'\r\n|\r|\n'))) {
    final trimmed = line.trim();
    if (trimmed.toLowerCase().startsWith('recover:')) return trimmed;
  }
  return '';
}
