import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';

/// The four kinds of thread (design-system.md §6), told apart by icon and
/// tooltip, never by colour. F2 lists every agent as an agent thread; work
/// items and plan runs join the tree in F6 (F2 decision 5), and a session is
/// a thread of its own in P7.
enum ThreadKind { agent, workItem, planRun, session }

/// What a thread is doing (design-system.md §6), as the sidebar and the
/// overview show it.
enum ThreadStatus { needsYou, running, ready, failed, idle }

/// One thread as the navigation, the overview and the inbox name it: where it
/// lives, what it is called, and what it is doing.
@immutable
class ThreadRef {
  const ThreadRef({
    required this.host,
    required this.id,
    required this.project,
    required this.title,
    required this.kind,
    required this.status,
    required this.headline,
    required this.lastActive,
    this.activity,
    this.stepsDone,
    this.todosDone,
    this.todosTotal,
    this.todoCurrent,
    this.model,
    this.provider,
    this.preset,
    this.effort,
    this.contextPct,
    this.agent,
    this.planning = false,
    this.closed = false,
    this.messageCount,
    this.subagents,
    this.talkId,
    this.watch = false,
  });

  /// The Marshal thread this session is, or null for any other session. An ask
  /// on it opens that thread rather than a session's transcript.
  final String? talkId;

  /// Factory watch's own conversation, which is not a talk in the list.
  final bool watch;

  /// The host whose fleet reported it.
  final String host;

  /// The agent's id, which is the id its asks and its deltas carry.
  final String id;

  /// Whether this thread is a planning thread: an agent the bridge spawned
  /// with `plan`, which plans and changes nothing until the person says so
  /// (external agents plan 5). It is a flag rather than a fourth kind because a
  /// planning thread is an agent's session, drawn with the agent's own kind.
  final bool planning;

  /// A closed session: stored, with no runtime on its daemon.
  final bool closed;

  /// How many messages a session's transcript holds, when the index said: a
  /// project page's row counts them (P7 decision 8). Null for a thread that is
  /// not a session, and for a session whose index entry carried no count.
  final int? messageCount;

  /// The project root it works in.
  final String project;

  /// What a list calls it: the agent's name, or its id when it has none.
  final String title;

  final ThreadKind kind;
  final ThreadStatus status;

  /// One line about what it is doing now, for a tile or a tooltip. Empty when
  /// there is nothing to say beyond the status.
  final String headline;

  /// The last thing the agent reported doing — a tool and its argument, such
  /// as "file.read go.mod" — or null when it reported nothing. It is what the
  /// agent did last, not what it is doing: a screen shows it as current only
  /// while the agent is running, and as last activity with its time otherwise.
  final String? activity;

  /// How many steps the turn in flight has taken, or null when the agent has
  /// not reported one. A turn's steps are discovered as the model narrates,
  /// so there is no total: a tile shows a step number, never a fraction (F9
  /// decision 3).
  final int? stepsDone;

  /// How many of the agent's todos are done and how many it holds, as it last
  /// reported its list, or null when it has not. A total of zero is the agent
  /// saying it has no list, which a screen treats as no progress to show.
  final int? todosDone;
  final int? todosTotal;

  /// The todo in progress, in one line, or null when none is.
  final String? todoCurrent;

  /// The route the agent last reported it answers on: the model, the provider
  /// serving it and the preset that resolved to them. Each is null until the
  /// agent has reported one; a screen leaves the route out rather than guess.
  final String? model;
  final String? provider;
  final String? preset;

  /// The effort an external agent answers with, by its own name; null for
  /// Marshal's own and when the agent has not said.
  final String? effort;

  /// The Fleet context percentage the agent last reported, or null when it
  /// reported none: omitted usage stays unknown, never zero. A session row
  /// carries no Fleet percentage, so its thread leaves this null; a session's
  /// own context estimate is the stack's band, never another agent's usage.
  final int? contextPct;

  /// The agent's own children, as it last reported them, or null when it has
  /// reported none and this is not known. Null and empty differ only to a
  /// card that draws the children: "no children" is a line that says nothing,
  /// and neither is an invitation to guess.
  final List<WorkerSubagent>? subagents;

  /// When it was last active: the agent's own last update.
  final DateTime lastActive;

  /// The external agent this thread runs on, as the host names it ("Claude
  /// Agent"), or null for Marshal's own (docs/external-agents/design.md).
  ///
  /// The thread's header names it after the kind word; a row has no room for
  /// it and its tooltip is the title (design-system.md §5).
  final String? agent;

  @override
  bool operator ==(Object other) =>
      other is ThreadRef &&
      other.host == host &&
      other.id == id &&
      other.planning == planning &&
      other.closed == closed &&
      other.messageCount == messageCount &&
      other.project == project &&
      other.title == title &&
      other.kind == kind &&
      other.status == status &&
      other.headline == headline &&
      other.activity == activity &&
      other.stepsDone == stepsDone &&
      other.todosDone == todosDone &&
      other.todosTotal == todosTotal &&
      other.todoCurrent == todoCurrent &&
      other.model == model &&
      other.provider == provider &&
      other.preset == preset &&
      other.effort == effort &&
      other.contextPct == contextPct &&
      other.agent == agent &&
      other.watch == watch &&
      listEquals(other.subagents, subagents) &&
      other.lastActive == lastActive;

  @override
  int get hashCode => Object.hashAll([
    host,
    id,
    planning,
    closed,
    messageCount,
    project,
    title,
    kind,
    status,
    headline,
    activity,
    stepsDone,
    todosDone,
    todosTotal,
    todoCurrent,
    model,
    provider,
    preset,
    effort,
    contextPct,
    agent,
    Object.hashAll(subagents ?? const <WorkerSubagent>[]),
    lastActive,
    watch,
  ]);

  @override
  String toString() => 'ThreadRef($host/$id, ${status.name})';
}

/// What a thread's status is, from what its agent reports (F2 Decisions):
/// needs you when it has a pending request; failed when its state is an
/// error state; ready when it finished with changes it has not shipped;
/// running when a turn is in flight; idle otherwise.
///
/// A pending request wins over everything: an agent parked on a question is
/// waiting for a person whatever else its state says. An agent whose state
/// this build does not know ranks last, as idle does.
ThreadStatus statusOfAgent(AgentStatus agent) {
  if (agent.pending != null) return ThreadStatus.needsYou;
  switch (agent.status) {
    case AgentState.agentAwaitingApproval:
    case AgentState.agentAwaitingQuestion:
      // Parked, even if the request's payload has not reached us: the state
      // alone is enough to know work waits on a person.
      return ThreadStatus.needsYou;
    case AgentState.agentError:
      return ThreadStatus.failed;
    case AgentState.agentRunning:
      return ThreadStatus.running;
    case AgentState.agentIdle:
      return _idleStatus(agent);
    case AgentState.unknown:
      return ThreadStatus.idle;
  }
}

/// An idle agent that finished with changes still on its branch is ready to
/// ship; one that has pushed a pull request, or has nothing to ship, is idle.
/// It is the bridge's own rule for its `ready` group (web/bridge/inbox.go).
ThreadStatus _idleStatus(AgentStatus agent) {
  final changed = agent.changedFiles ?? 0;
  final shipped = (agent.prUrl ?? '').isNotEmpty;
  return changed > 0 && !shipped ? ThreadStatus.ready : ThreadStatus.idle;
}

/// The thread one agent is, on [host].
ThreadRef threadFor(String host, AgentStatus agent) {
  final name = agent.name?.trim() ?? '';
  return ThreadRef(
    host: host,
    id: agent.id,
    project: agent.project,
    title: name.isNotEmpty ? name : _agentTitle(agent),
    kind: ThreadKind.agent,
    status: statusOfAgent(agent),
    headline: headlineFor(agent),
    activity: _nonEmpty(agent.activity?.trim()),
    stepsDone: agent.stepsDone,
    todosDone: agent.todosDone,
    todosTotal: agent.todosTotal,
    todoCurrent: (agent.todoCurrent ?? '').isEmpty ? null : agent.todoCurrent,
    model: _nonEmpty(agent.model),
    provider: _nonEmpty(agent.provider),
    preset: _nonEmpty(agent.preset),
    effort: _nonEmpty(agent.effort),
    contextPct: agent.contextPct,
    agent: agent.externalAgent,
    planning: agent.planning ?? false,
    lastActive: lastActiveOf(agent),
    subagents: agent.subagents,
  );
}

String? _nonEmpty(String? value) => (value ?? '').isEmpty ? null : value;

/// What an agent is called when nobody named it: what it was asked, in the
/// bridge's one line, or its short id when it was asked nothing.
///
/// A raw id is not a name (F2 decision 3): it is what an agent falls back to
/// only when the bridge has neither a name nor a prompt for it, and then it is
/// cut to eight characters the way a session's is.
String _agentTitle(AgentStatus agent) {
  final title = agent.title?.trim() ?? '';
  if (title.isNotEmpty) return title;
  final id = agent.id;
  return 'Agent ${id.length > 8 ? id.substring(0, 8) : id}';
}

/// A session's status: needs you when it has a pending request, running when
/// busy, idle otherwise.
///
/// The precedence is the one [statusOfAgent] gives a parked request: a
/// session the bridge is holding a question for waits on a person whatever
/// else it is doing.
ThreadStatus statusOfSession(SessionRow row) {
  if (row.pending != null) return ThreadStatus.needsYou;
  return row.busy ? ThreadStatus.running : ThreadStatus.idle;
}

/// The thread one session row is, under [root] on [host] (P7 decisions 2–4).
///
/// A session is drawn as a thread of its own rather than folded into an
/// agent: it is the same transcript the terminal and the TUI attach to. A
/// row the index has closed keeps its place in the tree, and [ThreadRef.closed]
/// is what sends it to the earlier work.
ThreadRef threadOfSession(String host, String root, SessionRow row) =>
    ThreadRef(
      host: host,
      id: row.sessionID,
      project: root,
      title: _sessionTitle(row),
      kind: ThreadKind.session,
      status: statusOfSession(row),
      headline: row.viewers > 0 ? 'A terminal is attached' : '',
      agent: row.externalAgent,
      lastActive: DateTime.fromMillisecondsSinceEpoch(
        row.updatedAt ?? 0,
        isUtc: true,
      ),
      closed: !row.open,
      messageCount: row.messageCount,
    );

/// What a session is called: its own title, or its short id when it has none.
String _sessionTitle(SessionRow row) {
  final title = row.title?.trim() ?? '';
  if (title.isNotEmpty) return title;
  final id = row.sessionID;
  final bare = id.startsWith('sess_') ? id.substring('sess_'.length) : id;
  return 'Agent ${bare.length > 8 ? bare.substring(0, 8) : bare}';
}

/// When an agent last did anything.
///
/// An update time this build cannot read is the oldest possible, so the
/// thread lands with the earlier work rather than claiming to be current.
DateTime lastActiveOf(AgentStatus agent) =>
    DateTime.tryParse(agent.updatedAt) ??
    DateTime.fromMillisecondsSinceEpoch(0, isUtc: true);

/// One line about what an agent is doing: what it waits on, else what it was
/// last doing, else what it has changed. Empty when there is nothing to say.
String headlineFor(AgentStatus agent) {
  final pending = agent.pending;
  if (pending != null) return describePending(pending);
  final activity = agent.activity?.trim() ?? '';
  if (activity.isNotEmpty) return activity;
  final changed = agent.changedFiles ?? 0;
  if (changed > 0) {
    return changed == 1 ? '1 file changed' : '$changed files changed';
  }
  return '';
}

/// A pending request in one line, for a thread's headline and an ask's title.
///
/// The request's `params` is the agent's own ACP payload, whose shape varies
/// by tool, so every field is read defensively and a plain label is the
/// floor: this must never throw, or one odd payload would blank the list.
String describePending(PendingRequest pending) {
  final confirmation = confirmationWords(pending);
  if (confirmation != null) return confirmation;
  final approval = pending.kind != PendingKind.pendingQuestion;
  final fallback = approval ? 'Approval required' : 'Answer required';
  final params = pending.params;
  if (params is! Map) return fallback;

  if (!approval) {
    final questions = params['questions'];
    if (questions is List && questions.isNotEmpty) {
      final first = questions.first;
      if (first is Map) {
        final text = first['question'];
        if (text is String && text.trim().isNotEmpty) return text.trim();
      }
    }
    return fallback;
  }

  // An approval is about a command: name it when the request carries one.
  for (final key in const ['command', 'toolName']) {
    final value = params[key];
    if (value is String && value.trim().isNotEmpty) return value.trim();
  }
  return fallback;
}

/// The words a factory confirmation is asked in: the bridge's sentence for the
/// action without its emphasis marks, or null when [pending] is any other
/// request or carries no sentence.
String? confirmationWords(PendingRequest pending) {
  if (pending.kind == PendingKind.pendingQuestion) return null;
  final params = pending.params;
  if (params is! Map) return null;
  final tool = params['toolName'];
  if (tool is! String || !tool.startsWith('mcp.marshal-studio.')) return null;
  final reason = params['reason'];
  if (reason is! String || reason.trim().isEmpty) return null;
  return reason.trim().replaceAllMapped(
    RegExp(r'\*([^*]+)\*'),
    (match) => match.group(1)!,
  );
}

/// Factory watch's conversation on [host], as an ask names it: its id is the
/// session the request is answered under and its title is "Factory watch".
ThreadRef watchRef(String host, String sessionId, DateTime at) => ThreadRef(
  host: host,
  id: sessionId,
  project: '',
  title: 'Factory watch',
  kind: ThreadKind.session,
  status: ThreadStatus.needsYou,
  headline: '',
  lastActive: at,
  watch: true,
);
