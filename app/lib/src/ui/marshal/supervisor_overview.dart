import '../../model/age.dart';
import '../../model/inbox_model.dart';
import '../../model/marshal_model.dart';
import '../../model/marshal_supervisor.dart';
import '../../model/place.dart';
import '../../model/session_overview.dart';
import '../../model/stack_store.dart';
import '../inbox/answerable_ask.dart';
import '../kit/kit.dart';
import '../thread/work_plan.dart';

/// The reserved current-task slot above the Overview's sections (supervisor
/// design D2): the coordinator's own current plan and investigative agents
/// from the open task's already-authorized transcript, only while active.
/// Completed work can be reopened without opening a task nobody named.
class SupervisorCurrentTask extends StatefulWidget {
  const SupervisorCurrentTask({
    super.key,
    required this.store,
    required this.task,
    this.onOpenChild,
  });

  /// The open task's transcript, already authorized for this conversation.
  final StackStore store;

  /// The open task, or null before a task exists.
  final MarshalTask? task;

  /// Opens one investigative child, when the roster names it drillable. Null
  /// leaves the rows plain facts rather than controls that go nowhere.
  final void Function(int subagentId)? onOpenChild;

  @override
  State<SupervisorCurrentTask> createState() => _SupervisorCurrentTaskState();
}

class _SupervisorCurrentTaskState extends State<SupervisorCurrentTask> {
  /// Whether a person reopened completed work. It belongs to the task that was
  /// opened, never another: switching task or host resets it.
  bool _reopened = false;

  @override
  void initState() {
    super.initState();
    widget.store.addListener(_changed);
  }

  @override
  void didUpdateWidget(SupervisorCurrentTask old) {
    super.didUpdateWidget(old);
    if (old.store != widget.store) {
      old.store.removeListener(_changed);
      widget.store.addListener(_changed);
    }
    if (old.store != widget.store || old.task?.id != widget.task?.id) {
      _reopened = false;
    }
  }

  @override
  void dispose() {
    widget.store.removeListener(_changed);
    super.dispose();
  }

  void _changed() {
    if (mounted) setState(() {});
  }

  @override
  Widget build(BuildContext context) {
    final task = widget.task;
    if (task == null) return const SizedBox.shrink();

    // The shared projection the inspector already draws (plan 09 task 1): the
    // same [SessionOverview] and [WorkPlan] render this slot, so the two can
    // never disagree about a plan step, the stale signal or a child.
    final overview = SessionOverview.fromStack(
      widget.store,
      historical: task.state != MarshalTaskState.open,
    );
    final children = overview.children;
    final hasPlan = overview.total > 0;
    if (!hasPlan && children.isEmpty) return const SizedBox.shrink();

    final active = task.state == MarshalTaskState.open;
    final completed = hasPlan && overview.done >= overview.total;
    // Only active work sits above Needs you; completed work, and a terminal
    // task, fold behind a reopen link a person chooses explicitly.
    final collapsed = !active || completed;
    if (collapsed && !_reopened) {
      return Align(
        alignment: Alignment.centerLeft,
        child: Btn(
          'Reopen completed work',
          onTap: () => setState(() => _reopened = true),
        ),
      );
    }

    final e = Ember.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (collapsed && _reopened) ...[
          Align(
            alignment: Alignment.centerLeft,
            child: Btn(
              'Hide completed work',
              onTap: () => setState(() => _reopened = false),
            ),
          ),
          const SizedBox(height: Space.s8),
        ],
        if (hasPlan) ...[
          Label('Current plan', count: overview.total),
          const SizedBox(height: Space.s8),
          WorkPlan(
            overview: overview,
            session: (widget.store.sessionId, widget.store.subagentId),
          ),
          const SizedBox(height: Space.s12),
        ],
        if (children.isNotEmpty) ...[
          Label('Investigative agents', count: children.length),
          const SizedBox(height: Space.s8),
          Rows([
            for (final child in children)
              RowItem(
                name: child.label,
                description: _childWords(child),
                onTap: child.drillable && widget.onOpenChild != null
                    ? () => widget.onOpenChild!(child.id)
                    : null,
              ),
          ]),
        ],
      ],
    );
  }

  /// One investigative child's own identity, actual status and latest
  /// evidence. It is drawn from the shared projection, never counted as a
  /// Factory lane or guessed from the parent's message.
  static String _childWords(SessionChild child) => [
    'Subagent #${child.id}',
    _statusWords(child.status),
    if (child.headline.trim().isNotEmpty) child.headline.trim(),
  ].join(' · ');

  /// The status as the roster reported it, in words: a status this build does
  /// not know is shown as reported rather than treated as running.
  static String _statusWords(String status) {
    final value = status.trim();
    switch (value) {
      case 'running':
        return 'Running';
      case 'done':
        return 'Done';
      case 'failed':
        return 'Failed';
      case 'needs_you':
      case 'needsYou':
        return 'Needs you';
      case '':
      case 'unknown':
        return 'Status unknown';
    }
    return '${value[0].toUpperCase()}${value.substring(1)}';
  }
}

/// The supervisor's Overview (supervisor design D2): the reserved slot for the
/// coordinator's own current plan above, what needs the person, the Factory
/// totals and lanes, Marshal's work, and the hosts in scope. Each section
/// keeps its source limitations and a recovery control.
///
/// Nothing here reads a host itself: every value is the one [snapshot] the
/// scoped model derived, and an answer posts through [InboxModel.answer] only
/// for an exact supported ask whose current options and person-only rules allow
/// it there. Every other attention row opens its source, and the answer's count
/// drops only when the inbox's acknowledgement removes the ask, which is what
/// the snapshot reflects.
class SupervisorOverview extends StatelessWidget {
  const SupervisorOverview({
    super.key,
    required this.snapshot,
    required this.host,
    required this.now,
    this.current,
    this.inbox,
    this.loading = false,
    this.failure,
    this.onOpen,
    this.onRetry,
  });

  /// The one coherent snapshot for the scope, or null before the first read.
  final SupervisorSnapshot? snapshot;

  /// The host serving the conversation.
  final String host;

  /// What a relative age is measured against.
  final DateTime now;

  /// The reserved current-task slot above the sections: the coordinator's own
  /// current plan and investigative agents only while active, and completed work
  /// that can be reopened. Null draws nothing.
  final Widget? current;

  /// The fleet's asks, which own an exact answer: an attention row whose
  /// current ask is still waiting and answerable in place posts through
  /// [InboxModel.answer] with that ask's options.
  final InboxModel? inbox;

  /// Whether the first snapshot is still being derived.
  final bool loading;

  /// Why the last derivation failed, in the bridge's words, or null.
  final String? failure;

  /// Opens a place: an attention row's source, or an assignment's thread.
  final void Function(Place place)? onOpen;

  /// Reads again, for the one action a limit offers.
  final VoidCallback? onRetry;

  @override
  Widget build(BuildContext context) {
    final snapshot = this.snapshot;
    if (snapshot == null) {
      if (failure != null) {
        return ListView(
          padding: const EdgeInsets.all(Space.s12),
          children: [
            StateMessage.error(
              message: failure!,
              retry: StateAction('Read again', onTap: onRetry ?? () {}),
            ),
          ],
        );
      }
      return const Padding(
        padding: EdgeInsets.all(Space.s12),
        child: StateMessage.loading(lines: 4),
      );
    }
    final e = Ember.of(context);
    return ListView(
      padding: const EdgeInsets.all(Space.s12),
      children: [
        if (current != null) ...[current!, const SizedBox(height: Space.s12)],
        Text('Read ${_ago(snapshot.age)}', style: e.monoSmall.tint(e.muted)),
        const SizedBox(height: Space.s8),
        ..._needsYou(context, snapshot),
        const SizedBox(height: Space.s24),
        ..._factory(context, snapshot),
        const SizedBox(height: Space.s24),
        ..._work(context, snapshot),
        const SizedBox(height: Space.s24),
        ..._hosts(context, snapshot),
      ],
    );
  }

  /// What needs the person, grouped by urgency: a decision first, then an ask,
  /// then a review, oldest first within each. Counts distinct requests, never a
  /// duplicate of one. Only a complete fresh read that found nothing may say
  /// nothing needs the person.
  List<Widget> _needsYou(BuildContext context, SupervisorSnapshot snapshot) {
    final e = Ember.of(context);
    final attention = _attention(snapshot);
    final rows = <Widget>[];
    final items = <RowItem>[];
    void flushItems() {
      if (items.isEmpty) return;
      rows.add(Rows(List<RowItem>.unmodifiable(items)));
      rows.add(const SizedBox(height: Space.s8));
      items.clear();
    }

    for (final row in attention) {
      final ask = _exactAsk(row);
      if (ask != null) {
        flushItems();
        rows.add(
          AnswerableAsk(
            key: ValueKey(ask.key),
            ask: ask,
            placement: AskPlacement.overview,
            now: now,
            onAnswer: inbox?.answer,
            onOpenSource: row.place == null || onOpen == null
                ? null
                : () => onOpen!(row.place!),
            onOpenInbox: onOpen == null
                ? null
                : () => onOpen!(const Place.inbox()),
          ),
        );
        rows.add(const SizedBox(height: Space.s8));
        continue;
      }
      items.add(
        RowItem(
          name: row.text,
          description: _attentionDescription(row),
          value: relativeAge(now.subtract(row.age), now),
          onTap: row.place == null || onOpen == null
              ? null
              : () => onOpen!(row.place!),
        ),
      );
    }
    flushItems();
    return [
      Label('Needs you', count: attention.length),
      const SizedBox(height: Space.s8),
      if (attention.isEmpty)
        Padding(
          padding: const EdgeInsets.only(bottom: Space.s8),
          child: Text(
            _complete(snapshot)
                ? 'Nothing needs you across this scope.'
                : 'Nothing to show from what could be read: this answer '
                      'covers less than the scope.',
            style: e.body.tint(e.muted),
          ),
        )
      else
        ...rows,
      ..._limits(context, snapshot, generic: true, sources: true),
    ];
  }

  /// The Factory totals, by the Floor's own definitions, and the lanes the
  /// snapshot covers, per host. A blocked order need not be additive.
  List<Widget> _factory(BuildContext context, SupervisorSnapshot snapshot) {
    final e = Ember.of(context);
    final totals = snapshot.totals;
    final capacity = snapshot.capacity;
    return [
      const Label('Factory'),
      const SizedBox(height: Space.s8),
      Rows([
        RowItem(
          name: 'Running',
          description: 'A worker is running for these now',
          value: '${totals.running}',
        ),
        RowItem(
          name: 'Queued',
          description: 'The daemon has queued these',
          value: '${totals.queued}',
        ),
        RowItem(
          name: 'Waiting on checks',
          description: 'Waiting on their own checks',
          value: '${totals.waiting}',
        ),
        RowItem(
          name: 'Blocked',
          description: 'A subset of queued, not added to these totals',
          value: '${totals.blocked}',
        ),
        RowItem(
          name: 'In review',
          description: 'At the review stage',
          value: '${totals.inReview}',
        ),
      ]),
      const SizedBox(height: Space.s12),
      Text(
        '${capacity.occupied} of ${capacity.known} lanes held',
        style: e.monoSmall.tint(e.muted),
      ),
      if (capacity.hostWide)
        Text(
          'The lanes are the host’s, not narrowed to the projects shown.',
          style: e.small.tint(e.muted),
        ),
      if (capacity.owners.isNotEmpty) ...[
        const SizedBox(height: Space.s8),
        Rows([
          for (final owner in capacity.owners)
            RowItem(
              name: owner.host,
              description: owner.read
                  ? '${owner.occupied} of ${owner.known} lanes held'
                  : 'Its lanes were not read',
            ),
        ]),
      ],
      ..._limits(context, snapshot, generic: true),
    ];
  }

  /// Marshal's work in scope: the open task's owned and observed assignments.
  List<Widget> _work(BuildContext context, SupervisorSnapshot snapshot) {
    final e = Ember.of(context);
    final assignments = snapshot.assignments;
    return [
      Label('Marshal’s work', count: assignments.length),
      const SizedBox(height: Space.s8),
      if (assignments.isEmpty)
        Padding(
          padding: const EdgeInsets.only(bottom: Space.s8),
          child: Text(
            'No work has been dispatched for this conversation yet.',
            style: e.small.tint(e.muted),
          ),
        )
      else
        Rows([
          for (final held in assignments)
            RowItem(
              name: held.assignment.name,
              description: _assignmentWords(held),
              value: held.assignment.updatedAt == null
                  ? null
                  : relativeAge(held.assignment.updatedAt!, now),
              onTap: _assignmentTap(snapshot, held),
            ),
        ]),
      ..._limits(context, snapshot, assignments: true),
    ];
  }

  /// Each host the snapshot covers: what the app can reach of it, when it was
  /// last heard from and the lanes it runs, with the sources it could not prove.
  List<Widget> _hosts(BuildContext context, SupervisorSnapshot snapshot) {
    final e = Ember.of(context);
    final hosts = snapshot.hosts;
    return [
      Label('Hosts', count: hosts.length),
      const SizedBox(height: Space.s8),
      if (hosts.isEmpty)
        Padding(
          padding: const EdgeInsets.only(bottom: Space.s8),
          child: Text(
            'No host is in this scope.',
            style: e.small.tint(e.muted),
          ),
        )
      else
        Rows([
          for (final host in hosts)
            RowItem(
              name: host.host,
              description: [
                _reachWords(host.reach.name),
                if (host.lastContact != null)
                  'last heard ${relativeAge(host.lastContact!, now)} ago',
                host.lanes == null
                    ? 'no lanes in scope'
                    : (host.lanes!.read
                          ? '${host.lanes!.occupied} of '
                                '${host.lanes!.known} lanes held'
                          : 'its lanes were not read'),
              ].join(' · '),
            ),
        ]),
      ..._limits(context, snapshot, hosts: true, sources: true),
    ];
  }

  /// The sources' limits and a recovery control, for one section. A cached
  /// answer says its age and never claims to be current, and a source the read
  /// could not prove is named with the daemon's own words.
  List<Widget> _limits(
    BuildContext context,
    SupervisorSnapshot snapshot, {
    bool generic = false,
    bool sources = false,
    bool assignments = false,
    bool hosts = false,
  }) {
    final e = Ember.of(context);
    final lines = <String>[
      if (generic) ...[
        if (snapshot.cachedOnly)
          'This answer was last read ${_ago(snapshot.age)} and could not be '
              'refreshed, so it may be out of date.',
        if (snapshot.readFailure != null)
          'The read failed: ${snapshot.readFailure}',
        if (snapshot.partial || snapshot.limited)
          'This answer covers less than the scope.',
      ],
      if (assignments) ...[
        if (snapshot.assignmentsFailure != null)
          'The handoff could not be read: ${snapshot.assignmentsFailure}',
        if (snapshot.assignmentsAt != null)
          'The handoff was last read '
              '${relativeAge(snapshot.assignmentsAt!, now)} ago',
      ],
      if (hosts)
        for (final entry in snapshot.unresolved)
          '${entry.host} · ${entry.projectId}: '
              '${entry.reason ?? 'Not in the readable projects'}',
      if (sources)
        for (final source in snapshot.sources)
          if (!source.fresh)
            '${source.source.host} · ${source.source.projectId}: '
                '${source.source.words}'
                '${source.source.reason == null ? '' : ': ${source.source.reason}'}',
    ];
    if (lines.isEmpty) return const [];
    return [
      const SizedBox(height: Space.s8),
      for (final line in lines)
        Padding(
          padding: const EdgeInsets.only(bottom: Space.s4),
          child: Text(line, style: e.small.tint(e.muted)),
        ),
      if (onRetry != null) ...[
        const SizedBox(height: Space.s8),
        Align(
          alignment: Alignment.centerLeft,
          child: Btn('Read again', onTap: onRetry),
        ),
      ],
    ];
  }

  /// The attention rows, one per distinct request, ordered by urgency: a
  /// decision first, then an ask, then a review, oldest first within each.
  static List<SupervisorAttention> _attention(SupervisorSnapshot snapshot) {
    final distinct = <String, SupervisorAttention>{};
    for (final row in snapshot.attention) {
      distinct.putIfAbsent(row.key, () => row);
    }
    final rows = distinct.values.toList();
    rows.sort((a, b) {
      final byUrgency = _urgency(a.kind).compareTo(_urgency(b.kind));
      if (byUrgency != 0) return byUrgency;
      return b.age.compareTo(a.age);
    });
    return rows;
  }

  /// Whether the read is whole and fresh: only a complete, fresh read with
  /// nothing left out may say nothing needs the person.
  static bool _complete(SupervisorSnapshot snapshot) =>
      snapshot.allClear &&
      !snapshot.partial &&
      !snapshot.limited &&
      !snapshot.cachedOnly &&
      snapshot.readFailure == null &&
      snapshot.unresolved.isEmpty;

  static int _urgency(MarshalEntryKind kind) => switch (kind) {
    MarshalEntryKind.decision => 0,
    MarshalEntryKind.ask => 1,
    MarshalEntryKind.review => 2,
  };

  /// The exact ask a row names, when the fleet's list still holds it, it is
  /// the same request and it is answered in place rather than in its own item
  /// thread: a person-only decision is never answered here.
  Ask? _exactAsk(SupervisorAttention row) {
    final inbox = this.inbox;
    if (inbox == null || row.sourceKind != 'ask') return null;
    for (final ask in inbox.asks) {
      final key = 'ask|${row.instance}|${ask.key}|${ask.kind.name}';
      if (key != row.key) continue;
      if (ask.answeredInThread) return null;
      return ask;
    }
    return null;
  }

  /// What opening an attention row does, in words: the source it names and
  /// where the daemon said it opens.
  String _attentionDescription(SupervisorAttention row) => [
    _kindWords(row.kind),
    if (row.projectId.isNotEmpty) row.projectId,
    if (row.sourceKind.isNotEmpty || row.sourceId.isNotEmpty)
      [row.sourceKind, row.sourceId].where((w) => w.isNotEmpty).join(' '),
    if (row.host.isNotEmpty) 'on ${row.host}',
    _where(row.place),
  ].join(' · ');

  /// One assignment's state, owner and currency, in the panel's words.
  static String _assignmentWords(SupervisorAssignment held) {
    final assignment = held.assignment;
    return [
      _stateWords(assignment.state),
      held.observed ? 'observed link' : 'owned by this conversation',
      if (assignment.remote) 'on ${assignment.host.trim()}',
      if (assignment.recoveryWords != null) assignment.recoveryWords!,
    ].join(' · ');
  }

  /// What opening an assignment does: its thread when the daemon named one,
  /// else the task itself when the scope names one.
  VoidCallback? _assignmentTap(
    SupervisorSnapshot snapshot,
    SupervisorAssignment held,
  ) {
    final open = onOpen;
    if (open == null) return null;
    final thread = held.assignment.threadId;
    if (thread != null) {
      final threadHost = held.assignment.remote
          ? held.assignment.host.trim()
          : host;
      return () => open(Place(PlaceKind.thread, host: threadHost, id: thread));
    }
    final task = snapshot.scope.taskId;
    if (task.isEmpty) return null;
    return () => open(Place.marshal(host: host, id: task));
  }

  /// What opening a place does, in the row's words.
  static String _where(Place? place) => switch (place?.kind) {
    PlaceKind.thread => 'opens the thread',
    PlaceKind.inbox => 'opens Needs you',
    PlaceKind.pulls => 'opens Pull requests',
    _ => 'no link',
  };

  static String _kindWords(MarshalEntryKind kind) => switch (kind) {
    MarshalEntryKind.ask => 'Ask',
    MarshalEntryKind.review => 'Review',
    MarshalEntryKind.decision => factoryDecisionLabel,
  };

  static String _stateWords(MarshalAssignmentState state) => switch (state) {
    MarshalAssignmentState.dispatching => 'starting',
    MarshalAssignmentState.pending => 'waiting for a decision there',
    MarshalAssignmentState.running => 'running',
    MarshalAssignmentState.linked => 'linked and observed',
    MarshalAssignmentState.failed => 'failed',
    MarshalAssignmentState.expired => 'expired',
    MarshalAssignmentState.stopped => 'stopped',
  };

  /// What the app can reach of one host, worded from the reach's own name:
  /// the screen reads the model's value and never the client type behind it.
  static String _reachWords(String reach) => switch (reach) {
    'live' => 'Live',
    'stale' => 'Stale',
    'unreachable' => 'Unreachable',
    'unauthorized' => 'Signed out',
    _ => 'Connecting',
  };

  /// How old the answer is, in words: "just now" rather than "now ago".
  String _ago(Duration? age) {
    if (age == null) return 'not read yet';
    final words = relativeAge(now.subtract(age), now);
    return words == 'now' ? 'just now' : '$words ago';
  }
}

/// The compact attention and capacity strip above the composer while the
/// panel is hidden (supervisor design D1): the actionable attention count,
/// counted once per distinct request, and the worker capacity the snapshot
/// covers.
class SupervisorStrip extends StatelessWidget {
  const SupervisorStrip({super.key, required this.snapshot});

  final SupervisorSnapshot snapshot;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final attention = {for (final row in snapshot.attention) row.key}.length;
    final attentionWords =
        '$attention ${attention == 1 ? 'needs' : 'need'} you';
    final capacity = snapshot.capacity;
    final capacityWords =
        '${capacity.occupied} of ${capacity.known} lanes held';
    return Wrap(
      spacing: Space.s12,
      runSpacing: Space.s4,
      children: [
        Text(attentionWords, style: e.small.tint(e.muted)),
        Text(capacityWords, style: e.small.tint(e.muted)),
      ],
    );
  }
}
