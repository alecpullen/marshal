import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import 'stack_store.dart';
import 'thread_ref.dart';

/// The band node's fixed ID: it is deliberately outside `roots`, so a
/// transcript walk ignores it and this projection reads it directly.
const _bandNode = 'band';

/// The wire's completion source for a subagent, never a job.
const _subagentSource = 'subagent';

/// The wire's status words for a child.
const _running = 'running';
const _done = 'done';
const _failed = 'failed';

/// The status a child has when the evidence does not say: a launch row, a
/// historical running row, or a status this build does not know.
const _unknown = 'unknown';

/// One child (subagent) of the session, as the read-only overview draws it:
/// its identity, assignment, labelled status, latest narration or current
/// tool, timing, route, and the evidence that can open or report it.
///
/// It is immutable evidence built from the parent's tree — the band's structured
/// roster, the agent thread's roster, legacy running cards, launch rows and
/// completion nodes — and it never fetches a child's transcript.
@immutable
class SessionChild {
  const SessionChild({
    required this.id,
    required this.host,
    required this.status,
    required this.label,
    required this.headline,
    this.model,
    this.provider,
    this.drillable = false,
    this.startedAt,
    this.endedAt,
    this.elapsed,
    this.report,
    this.failure,
  });

  /// The child's numeric id, as the roster, card, launch or completion names
  /// it. It is the only join key: labels and positions never bind a child.
  final int id;

  /// The host whose fleet reported the roster. Two hosts sharing an id are two
  /// children.
  final String host;

  /// The labelled status: `running`, `done`, `failed`, or whatever an
  /// explicit unknown status reported. A status this build does not know is
  /// kept as reported and is not counted as running.
  final String status;

  /// The assignment the evidence names, or the evidenced label, or
  /// `Subagent N` when none named it.
  final String label;

  /// The latest narration or current (or recorded) tool, empty when the
  /// evidence says nothing.
  final String headline;

  /// The route the evidence names, or null when it named none. It is never
  /// guessed from another child or the parent.
  final String? model;
  final String? provider;

  /// Whether the transcript can be opened. Only an explicit true says so: an
  /// absent drill is no drill, never a guess. [report] and [failure] are kept
  /// independently of this.
  final bool drillable;

  /// When the child started, from the evidence's actual timestamp; null when
  /// none reported one.
  final DateTime? startedAt;

  /// When the child ended, from a completion's actual timestamp; null while
  /// no completed evidence names it.
  final DateTime? endedAt;

  /// How long it ran, from the reported completion duration (else the
  /// reported start and end). It never ticks and is never derived from a
  /// clock.
  final Duration? elapsed;

  /// The completion's report text, kept even when [drillable] is false; null
  /// when none reported it.
  final String? report;

  /// The completion's failure text, kept even when [drillable] is false; null
  /// when none reported it.
  final String? failure;

  /// Whether the evidence says the child is running now.
  bool get running => status == _running;

  /// Whether the evidence says the child completed.
  bool get done => status == _done;

  /// Whether the evidence says the child failed.
  bool get failed => status == _failed;

  /// Whether the evidence says the child waits on a person.
  bool get needsYou => status == 'needs_you' || status == 'needsYou';

  /// Whether the child belongs to the attention section: it failed or is
  /// waiting on a person.
  bool get needsAttention => failed || needsYou;

  @override
  bool operator ==(Object other) =>
      other is SessionChild &&
      other.id == id &&
      other.host == host &&
      other.status == status &&
      other.label == label &&
      other.headline == headline &&
      other.model == model &&
      other.provider == provider &&
      other.drillable == drillable &&
      other.startedAt == startedAt &&
      other.endedAt == endedAt &&
      other.elapsed == elapsed &&
      other.report == report &&
      other.failure == failure;

  @override
  int get hashCode => Object.hash(
    id,
    host,
    status,
    label,
    headline,
    model,
    provider,
    drillable,
    startedAt,
    endedAt,
    elapsed,
    report,
    failure,
  );

  @override
  String toString() => 'SessionChild(#$id, $status)';
}

/// The read-only projection a session's Inspector, composer and parked viewer
/// share: the ordered work plan with its stale signal, the running cards, the
/// reported route and context estimates, and the children with how many are
/// running.
///
/// It is built from the stack the agent already relayed — never from a new
/// endpoint, a child's stream, or text inference. A missing field stays
/// unknown; nothing is guessed from silence, disappearance or position.
@immutable
class SessionOverview {
  const SessionOverview._({
    required this.host,
    required this.tasks,
    required this.done,
    required this.total,
    required this.activeIndex,
    required this.active,
    required this.stale,
    required this.staleSince,
    required this.staleAge,
    required this.entities,
    required this.model,
    required this.provider,
    required this.preset,
    required this.agent,
    required this.effort,
    required this.estimatedTokens,
    required this.maxTokens,
    required this.contextPct,
    required this.children,
    required this.runningCount,
    required this.historical,
    required this._beats,
  });

  /// Builds the projection from [store]'s held tree.
  ///
  /// [thread] is the Fleet thread the screen already has, when it has one: its
  /// summaries are consulted only where the stack itself carries none, never
  /// for a child store (which would leak the parent's fallback into the
  /// child) and never for another session or a parked transcript.
  /// [historical] marks a parked or stored transcript: live fleet summaries
  /// are not borrowed for it, and a recorded running child is not claimed as
  /// running now.
  factory SessionOverview.fromStack(
    StackStore store, {
    ThreadRef? thread,
    bool historical = false,
  }) {
    final band = store.node(_bandNode)?.band;
    final host = thread?.host ?? '';
    // The thread whose own route this projection names: a child store and
    // another session's thread never contribute theirs.
    final ownThread =
        store.subagentId == 0 && thread != null && thread.id == store.sessionId
        ? thread
        : null;
    final agent = _text(ownThread?.agent);
    final effort = _text(ownThread?.effort);

    // The layer's live summaries are the top-level agent's own session's:
    // a child store must never read its parent's fallback, another
    // session's thread must not be borrowed, and a parked transcript has no
    // live fleet row.
    final summary =
        !historical &&
            store.subagentId == 0 &&
            thread != null &&
            thread.id == store.sessionId
        ? thread
        : null;

    // The plan: the band's tasks are read separately from its live todos
    // flag, and the thread's summary is consulted only when the band node
    // itself is absent.
    var tasks = const <WireTask>[];
    var done = 0;
    var total = 0;
    int? activeIndex;
    String? active;
    var stale = false;
    DateTime? staleSince;
    Duration? staleAge;

    if (band != null) {
      final bandTasks = band.tasks;
      if (bandTasks != null) {
        if (bandTasks.isEmpty) {
          // An explicit empty list is the agent saying the list is cleared:
          // stale counts from before it are cleared with it.
          tasks = const <WireTask>[];
        } else {
          tasks = List<WireTask>.unmodifiable(bandTasks);
          var completed = 0;
          for (var i = 0; i < bandTasks.length; i++) {
            final status = bandTasks[i].status;
            if (status == 'completed') completed++;
            if (status == 'in_progress' && activeIndex == null) {
              // The active index is the first in-progress step's position,
              // never an ordinal fabricated from the completed count.
              activeIndex = i;
              active = _text(bandTasks[i].content);
            }
          }
          done = completed;
          total = bandTasks.length;
        }
      } else if (band.total > 0) {
        // A summary-only source: reported counts and current label, with no
        // invented rows and no invented index.
        done = band.done;
        total = band.total;
        active = _text(band.active);
      }
      // A stale plan is a maintenance signal, independent of child health:
      // it is shown only for a plan that exists and only when reported.
      if (total > 0 && (band.stale ?? false)) {
        stale = true;
        staleSince = _timestamp(band.staleSince);
        staleAge = band.staleAgeMs == null
            ? null
            : Duration(milliseconds: band.staleAgeMs!);
      }
    } else if (summary != null) {
      final summaryTotal = summary.todosTotal;
      if (summaryTotal != null && summaryTotal > 0) {
        total = summaryTotal;
        done = summary.todosDone ?? 0;
        active = _text(summary.todoCurrent);
      }
    }

    // Running cards: the band's live list, never jobs or a child roster.
    final entities = List<WireBandEntity>.unmodifiable(
      band?.entities ?? const <WireBandEntity>[],
    );

    // The route: the band's resolved route when it names one, else the
    // thread's reported route only when the band node is absent. A missing
    // field stays unknown rather than inferred.
    String? model;
    String? provider;
    String? preset;
    final bandModel = _text(band?.model);
    if (bandModel != null) {
      model = bandModel;
      provider = _text(band?.provider);
    } else if (band == null && summary != null) {
      model = _text(summary.model);
      provider = _text(summary.provider);
      preset = _text(summary.preset);
    }
    // On an external agent the only route a screen may name is the agent's
    // own model and effort (O7). A provider or a preset is Marshal's route —
    // an older daemon reports it for such a session — so it is never shown,
    // and a model that came with one is Marshal's too.
    if (agent != null) {
      if (provider != null || preset != null) model = null;
      provider = null;
      preset = null;
    }

    // Context: the stack's own context-pack estimates are the session's;
    // the Fleet percentage is reported independently and never replaces
    // them, and another agent's usage is never borrowed.
    final estimatedTokens = band?.estimatedTokens;
    final maxTokens = band?.maxTokens;
    final contextPct = band == null && summary != null
        ? summary.contextPct
        : null;

    final index = _indexOf(store, host: host);
    final children = _childrenOf(
      store,
      band: band,
      summary: summary,
      index: index,
      host: host,
      historical: historical,
    );
    var runningCount = 0;
    for (final child in children) {
      if (child.running) runningCount++;
    }

    return SessionOverview._(
      host: host,
      tasks: tasks,
      done: done,
      total: total,
      activeIndex: activeIndex,
      active: active,
      stale: stale,
      staleSince: staleSince,
      staleAge: staleAge,
      entities: entities,
      model: model,
      provider: provider,
      preset: preset,
      agent: agent,
      effort: effort,
      estimatedTokens: estimatedTokens,
      maxTokens: maxTokens,
      contextPct: contextPct,
      children: children,
      runningCount: runningCount,
      historical: historical,
      beats: Set<String>.unmodifiable({
        for (final node in store.nodes) node.id,
      }),
    );
  }

  /// The node ids the stack holds, wrapped in an unmodifiable set.
  final Set<String> _beats;

  /// Whether [ref] names a node the stack holds: a recorded beat a task
  /// link can open. A task whose ref names none is plain text, never an
  /// interactive no-op.
  bool hasBeat(String ref) => _beats.contains(ref);

  /// The host whose fleet reported the thread, empty when none was passed.
  final String host;

  /// The ordered tasks, as the band sent them: every task, in list order,
  /// with repeated labels kept apart and missing ids preserved. Empty for a
  /// summary-only, cleared or absent plan.
  ///
  /// [WireTask.workMs] is the reported working time and is kept distinct
  /// from any elapsed span between [WireTask.startedAt] and
  /// [WireTask.completedAt].
  final List<WireTask> tasks;

  /// How many tasks are completed, or the summary's reported count. Only
  /// completed work is counted.
  final int done;

  /// How many tasks the list holds, or the summary's reported count. Zero
  /// means there is no plan to show.
  final int total;

  /// The index in [tasks] of the in-progress step, or null when no step is
  /// in progress (a pending-only list, a fully completed list, a summary, or
  /// a cleared plan). It is never fabricated from [done].
  final int? activeIndex;

  /// The current label: the in-progress step's content, a summary's reported
  /// current label, or null when none is known.
  final String? active;

  /// Whether the plan was reported stale. It is a maintenance signal,
  /// independent of child health, and false when the plan is absent or
  /// cleared.
  final bool stale;

  /// When the reported stale clock started, as the actual timestamp, or null
  /// when the plan is not stale.
  final DateTime? staleSince;

  /// How stale the plan was reported to be, or null when it is not stale.
  /// It never ticks on a clock.
  final Duration? staleAge;

  /// The running cards the band lists, or empty.
  final List<WireBandEntity> entities;

  /// The route the evidence names, or null when it names none. For a session
  /// on an external agent only [model] is the agent's own; [provider] and
  /// [preset] are null.
  final String? model;
  final String? provider;
  final String? preset;

  /// The external agent that answers this session, by its title, or null for
  /// Marshal's own.
  final String? agent;

  /// The effort an external agent answers at, by its own name, or null.
  final String? effort;

  /// The stack's own context-pack token estimates, or null when the capacity
  /// or usage is unknown. They are the session's own: never replaced by the
  /// Fleet percentage or another agent's usage.
  final int? estimatedTokens;
  final int? maxTokens;

  /// The Fleet context percentage the top-level agent reported, or null when
  /// it reported none. Omitted usage stays unknown.
  final int? contextPct;

  /// The session's children, in stable evidence order: the structured
  /// roster (band or top-level thread), else the legacy running cards, then
  /// completion-only and launch-only children. Jobs are never children.
  final List<SessionChild> children;

  /// How many children are running, counted separately from jobs and
  /// terminal children. A historical source reports none as running.
  final int runningCount;

  /// Whether this projection is of a parked or stored transcript: it never
  /// ticks or implies currently running work.
  final bool historical;

  @override
  bool operator ==(Object other) =>
      other is SessionOverview &&
      other.host == host &&
      listEquals(other.tasks, tasks) &&
      other.done == done &&
      other.total == total &&
      other.activeIndex == activeIndex &&
      other.active == active &&
      other.stale == stale &&
      other.staleSince == staleSince &&
      other.staleAge == staleAge &&
      listEquals(other.entities, entities) &&
      other.model == model &&
      other.provider == provider &&
      other.preset == preset &&
      other.agent == agent &&
      other.effort == effort &&
      other.estimatedTokens == estimatedTokens &&
      other.maxTokens == maxTokens &&
      other.contextPct == contextPct &&
      listEquals(other.children, children) &&
      other.runningCount == runningCount &&
      other.historical == historical &&
      setEquals(other._beats, _beats);

  @override
  int get hashCode => Object.hashAll([
    host,
    Object.hashAll(tasks),
    done,
    total,
    activeIndex,
    active,
    stale,
    staleSince,
    staleAge,
    Object.hashAll(entities),
    model,
    provider,
    preset,
    agent,
    effort,
    estimatedTokens,
    maxTokens,
    contextPct,
    Object.hashAll(children),
    runningCount,
    historical,
    Object.hashAllUnordered(_beats),
  ]);

  @override
  String toString() =>
      'SessionOverview($done of $total, $runningCount running)';
}

/// One entry a roster names, before joins and reconciliation.
class _RosterChild {
  const _RosterChild({
    required this.id,
    required this.status,
    required this.label,
    required this.headline,
    required this.model,
    required this.provider,
    required this.drillable,
  });

  final int id;
  final String status;
  final String label;
  final String headline;
  final String? model;
  final String? provider;
  final bool drillable;
}

/// Everything the held tree says about launches, completions and legacy
/// running cards, scanned once per stack revision.
///
/// The index is cached per store object and generation outside any clock
/// tick: a projection asked for again at the same revision reuses it, and a
/// new revision (or a disposed store) rebuilds it.
class _StackIndex {
  _StackIndex({
    required this.host,
    required this.session,
    required this.child,
    required this.generation,
    required this.rev,
    required this.launches,
    required this.completions,
    required this.entities,
  });

  final String host;
  final String session;
  final int child;
  final int generation;
  final int rev;

  /// The row that started the child, keyed by the validated subagent id.
  final Map<int, WireNode> launches;

  /// The chosen terminal result per validated subagent id.
  final Map<int, WireCompletion> completions;

  /// The legacy running cards, keyed by the validated `sub:N` id; jobs are
  /// excluded here.
  final Map<int, WireBandEntity> entities;

  factory _StackIndex.of(StackStore store, {required String host}) {
    final launches = <int, WireNode>{};
    final completions = <int, WireCompletion>{};
    final entities = <int, WireBandEntity>{};
    for (final node in store.nodes) {
      final launchID = node.tool?.subagentID;
      if (launchID != null && launchID > 0) {
        launches.putIfAbsent(launchID, () => node);
      }
      final completion = node.completion;
      final completionID = completion?.subagentID;
      if (completion != null &&
          completion.source == _subagentSource &&
          completionID != null &&
          completionID > 0) {
        final held = completions[completionID];
        if (held == null || _preferCompletion(completion, held)) {
          completions[completionID] = completion;
        }
      }
      for (final entity in node.band?.entities ?? const <WireBandEntity>[]) {
        final id = _subagentIdOf(entity.ref);
        if (id != null) entities.putIfAbsent(id, () => entity);
      }
    }
    return _StackIndex(
      host: host,
      session: store.sessionId,
      child: store.subagentId,
      generation: store.generation,
      rev: store.rev,
      launches: launches,
      completions: completions,
      entities: entities,
    );
  }

  bool sameSource(StackStore store, {required String host}) =>
      this.host == host &&
      session == store.sessionId &&
      child == store.subagentId &&
      generation == store.generation &&
      rev == store.rev;
}

final _stackIndexes = Expando<_StackIndex>('session overview index');

/// The launch/completion/card index for [store], cached per stack revision.
_StackIndex _indexOf(StackStore store, {required String host}) {
  final held = _stackIndexes[store];
  if (held != null && held.sameSource(store, host: host)) return held;
  final built = _StackIndex.of(store, host: host);
  _stackIndexes[store] = built;
  return built;
}

/// A completion's explicit terminal status, or null when it reports none
/// (an empty or unknown outcome): silence is not an outcome.
///
/// The outcome word is authoritative. The producer derives `failed` as
/// `outcome != done`, so `failed: true` accompanies `stopped`, `lost` and
/// `unknown` too and must never override them. It is read at most to
/// resolve an explicit `done` the completion itself contradicts.
String? _terminalStatus(WireCompletion completion) {
  final outcome = completion.outcome.trim();
  switch (outcome) {
    case '':
    case _unknown:
      return null;
    case _done:
      return completion.failed == true ? _failed : _done;
    case _failed:
      return _failed;
    case 'stopped':
    case 'lost':
      // Explicit terminal words this build reports as they are; neither is
      // running and neither is done.
      return outcome;
  }
  if (outcome.startsWith('exit ')) {
    final code = int.tryParse(outcome.substring('exit '.length).trim());
    if (code != null) return code == 0 ? _done : _failed;
  }
  // An outcome word this build does not know is reported as unknown:
  // whatever it says, a finished completion is never running and is never
  // counted as done.
  return _unknown;
}

/// Whether [candidate] is the terminal result to keep over [held].
///
/// A completion with an explicit terminal outcome beats one without; two
/// deliveries of the same result keep one, with the later ending winning.
bool _preferCompletion(WireCompletion candidate, WireCompletion held) {
  final candidateTerminal = _terminalStatus(candidate) != null;
  final heldTerminal = _terminalStatus(held) != null;
  if (candidateTerminal != heldTerminal) return candidateTerminal;
  final candidateEnd = candidate.endedAt ?? 0;
  final heldEnd = held.endedAt ?? 0;
  return candidateEnd > heldEnd;
}

/// The numeric id a card's `sub:N` reference names, or null for a job or a
/// reference this build does not trust.
///
/// The reference must be canonical decimal (`sub:7`, never `sub:07` or
/// `sub:-1`), so a card is joined to a child only by a validated id.
int? _subagentIdOf(String ref) {
  if (!ref.startsWith('sub:')) return null;
  final value = ref.substring('sub:'.length);
  if (value.isEmpty) return null;
  for (final code in value.codeUnits) {
    if (code < 0x30 || code > 0x39) return null;
  }
  final id = int.tryParse(value);
  if (id == null || id <= 0) return null;
  if ('sub:$id' != ref) return null;
  return id;
}

/// The children [store] and [thread] evidence, reconciled by validated
/// subagent id.
List<SessionChild> _childrenOf(
  StackStore store, {
  required WireBand? band,
  required ThreadRef? summary,
  required _StackIndex index,
  required String host,
  required bool historical,
}) {
  // The structured roster: the band's live roster when present (an explicit
  // empty list is a confirmed none), else the top-level agent's thread
  // roster for its own session. Legacy running cards fill in only when no
  // structured roster exists at all.
  List<_RosterChild>? roster;
  final bandChildren = band?.children;
  if (bandChildren != null) {
    roster = <_RosterChild>[
      for (final child in bandChildren)
        if (child.id > 0)
          _RosterChild(
            id: child.id,
            status: _text(child.status) ?? _unknown,
            label: _text(child.label) ?? '',
            headline: _text(child.headline) ?? '',
            model: _text(child.model),
            provider: _text(child.provider),
            drillable: child.drillable == true,
          ),
    ];
  } else if (summary?.subagents != null) {
    roster = <_RosterChild>[
      for (final child in summary!.subagents!)
        if (child.id > 0)
          _RosterChild(
            id: child.id,
            status: _text(child.status) ?? _unknown,
            label: _text(child.label) ?? '',
            headline: _text(child.headline) ?? '',
            model: _text(child.model),
            provider: _text(child.provider),
            drillable: child.drillable == true,
          ),
    ];
  }
  final structured = roster != null;
  // No structured roster: the legacy band entities are the running cards,
  // jobs already excluded by their reference.
  roster ??= <_RosterChild>[
    for (final entry in index.entities.entries)
      _RosterChild(
        id: entry.key,
        status: _running,
        label: _text(entry.value.label) ?? '',
        headline: _text(entry.value.detail) ?? '',
        model: null,
        provider: null,
        drillable: false,
      ),
  ];

  final ordered = <SessionChild>[];
  final seen = <int>{};
  for (final entry in roster) {
    // The roster's own order is kept; a duplicate id names one child.
    if (!seen.add(entry.id)) continue;
    ordered.add(
      _reconcile(
        entry.id,
        roster: entry,
        index: index,
        host: host,
        historical: historical,
      ),
    );
  }

  // A completion without a roster entry is still evidenced: retained, with
  // its report and failure text, never dropped and never inferred from
  // disappearance. Jobs are excluded.
  for (final id in index.completions.keys) {
    if (!seen.add(id)) continue;
    ordered.add(
      _reconcile(
        id,
        roster: null,
        index: index,
        host: host,
        historical: historical,
      ),
    );
  }

  // A launch row alone never says the child is running: it is listed with
  // an unknown status, never as a running child. A structured roster is
  // authoritative for its session, so an unlisted launch is not added.
  if (!structured) {
    for (final id in index.launches.keys) {
      if (!seen.add(id)) continue;
      ordered.add(
        _reconcile(
          id,
          roster: null,
          index: index,
          host: host,
          historical: historical,
        ),
      );
    }
  }
  return List<SessionChild>.unmodifiable(ordered);
}

/// One child reconciled from its roster entry, card, launch row and
/// completion by its validated id.
SessionChild _reconcile(
  int id, {
  required _RosterChild? roster,
  required _StackIndex index,
  required String host,
  required bool historical,
}) {
  final completion = index.completions[id];
  final entity = index.entities[id];
  final launch = index.launches[id];

  // Prefer an explicit terminal outcome over a stale running row; without
  // one, the roster's or card's reported status stands. A parked transcript
  // never claims a recorded running row as running now.
  final terminal = completion == null ? null : _terminalStatus(completion);
  var status = terminal;
  if (status == null) {
    if (roster != null) {
      status = roster.status;
    } else if (entity != null) {
      // A legacy running card is live evidence of a running child; a launch
      // row alone never says so.
      status = _running;
    } else {
      status = _unknown;
    }
    if (historical && status == _running) status = _unknown;
  }

  final label =
      _text(roster?.label) ??
      _text(entity?.label) ??
      _text(completion?.label) ??
      _text(launch?.tool?.display) ??
      _text(launch?.tool?.name) ??
      'Subagent $id';

  // The current tool joins from the validated card by id, excluding jobs;
  // the completion's one-line summary is the last resort. A historical
  // transcript keeps the recorded detail as activity, never as a claim
  // about now.
  var headline = _text(roster?.headline);
  headline ??= _text(entity?.detail);
  headline ??= _text(completion?.summary);
  headline ??= '';

  final startedAt =
      _timestamp(entity?.startedAt) ??
      _timestamp(completion?.startedAt) ??
      _launchStarted(launch);
  final endedAt = _timestamp(completion?.endedAt);
  Duration? elapsed;
  if (completion != null) {
    if (completion.durationMs != null) {
      elapsed = Duration(milliseconds: completion.durationMs!);
    } else if (startedAt != null &&
        endedAt != null &&
        !endedAt.isBefore(startedAt)) {
      elapsed = endedAt.difference(startedAt);
    }
  }

  return SessionChild(
    id: id,
    host: host,
    status: status,
    label: label,
    headline: headline,
    model: roster?.model,
    provider: roster?.provider,
    // A parked or stored transcript answers no action (D3, D5): a
    // historical child never keeps a drill even when its roster names one.
    drillable: historical ? false : roster?.drillable ?? false,
    startedAt: startedAt,
    endedAt: endedAt,
    elapsed: elapsed,
    report: _text(completion?.report),
    failure: _text(completion?.error),
  );
}

/// When a launch row started the child: only a documented start timestamp
/// (`running.startedAt`) says so. A finished call's `at` is when the call
/// completed, not when the child started, so it never stands in for one.
DateTime? _launchStarted(WireNode? node) {
  final tool = node?.tool;
  if (tool == null) return null;
  return _timestamp(tool.running?.startedAt);
}

/// A wire timestamp (Unix milliseconds) as the actual time it names, or null
/// when absent (zero or unset).
DateTime? _timestamp(int? ms) {
  if (ms == null || ms <= 0) return null;
  return DateTime.fromMillisecondsSinceEpoch(ms, isUtc: true);
}

/// A trimmed string, or null when it is empty.
String? _text(String? value) {
  final text = value?.trim() ?? '';
  return text.isEmpty ? null : text;
}
