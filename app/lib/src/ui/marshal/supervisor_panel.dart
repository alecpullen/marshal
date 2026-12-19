import '../../model/age.dart';
import '../../model/factory_store.dart';
import '../../model/inbox_model.dart';
import '../../model/marshal_model.dart';
import '../../model/marshal_supervisor.dart';
import '../../model/marshal_work.dart' show MarshalWorkItem;
import '../../model/overview_model.dart' show FleetAudit;
import '../../model/place.dart';
import '../../model/pulls_model.dart';
import '../kit/kit.dart';
import '../thread/transcript.dart' show HandoffBand;
import 'supervisor_overview.dart';

/// The three views of Marshal's operational panel (supervisor D2): the
/// coordinator's own overview, the work this conversation owns, and its
/// activity.
enum SupervisorView { overview, work, activity }

/// The one scrollable operational panel beside Marshal's conversation
/// (supervisor D1-D2).
///
/// **Overview** starts with what needs the person, its sources and the limits
/// of the read. **Work** draws the handoff this conversation dispatched —
/// each assignment with its owner, its state and its links, the result
/// reported back and the retry a failed assignment offers. **Activity** is
/// derived from the current assignment timestamps, newest first; a row opens
/// its own detail on a drill-in stack with Back, and changing tabs keeps
/// the selection and scroll of each view.
///
/// The panel never polls and never writes on its own: every read and retry
/// is the [MarshalModel]'s route, and every link is a [Place] the model
/// projected. Each data view is an optional slot: a caller may hand in its
/// own widget for [overview], [work] or [activity], and the default draws
/// from the model when it does not.
class SupervisorPanel extends StatefulWidget {
  const SupervisorPanel({
    super.key,
    required this.model,
    required this.host,
    this.now,
    this.onOpen,
    this.onRetry,
    this.initialView = SupervisorView.overview,
    this.overview,
    this.work,
    this.activity,
    this.supervisor,
    this.inbox,
    this.current,
    this.factory,
    this.pulls,
    this.audit,
    this.identityOf,
    this.onDiscuss,
  });

  /// The host-local tasks, drafts and attention result.
  final MarshalModel model;

  /// The host whose daemon serves this destination.
  final String host;

  /// What a relative age is measured against.
  final DateTime? now;

  /// Opens a place: an attention entry's source, an assignment's thread or
  /// the coordinated task.
  final void Function(Place place)? onOpen;

  /// Reads the host again, for the one action a state offers.
  final VoidCallback? onRetry;

  /// The view the panel opens on.
  final SupervisorView initialView;

  /// The data view drawn for [SupervisorView.overview] instead of the
  /// default read from the model.
  final Widget? overview;

  /// The data view drawn for [SupervisorView.work] instead of the default
  /// read from the model.
  final Widget? work;

  /// The data view drawn for [SupervisorView.activity] instead of the
  /// default read from the model.
  final Widget? activity;

  /// The scoped supervisor model: its snapshot is the one coherent read the
  /// default Overview, Work and Activity views draw (supervisor design D2).
  /// Null leaves the legacy views above, which read only the model.
  final MarshalSupervisor? supervisor;

  /// The fleet's asks, which own an exact answer in the Overview.
  final InboxModel? inbox;

  /// The reserved current-task slot above the Overview's sections: the
  /// coordinator's own current plan and investigative agents only while
  /// active. Null draws nothing.
  final Widget? current;

  /// The work items, for their priority and PR evidence in the Work view.
  final FactoryStore? factory;

  /// The pull requests, for their observations in the Activity view.
  final PullsModel? pulls;

  /// The audit feed the last read answered, for the Activity view.
  final FleetAudit Function()? audit;

  /// Reads which daemon one host alias reaches, for the work item's owner.
  final MarshalIdentityOf? identityOf;

  /// Opens Marshal about one work item (*Discuss with Marshal*, D3).
  final void Function(MarshalWorkItem item)? onDiscuss;

  @override
  State<SupervisorPanel> createState() => _SupervisorPanelState();
}

/// One detail on a tab's drill-in stack: its title, the lines it records as
/// they were when the row was opened, and an optional link back to a source.
@immutable
class _Drill {
  const _Drill({
    required this.title,
    required this.lines,
    this.linkLabel,
    this.onOpen,
  });

  final String title;
  final List<String> lines;
  final String? linkLabel;
  final VoidCallback? onOpen;
}

/// One activity row derived from an assignment's own timestamp.
@immutable
class _ActivityEvent {
  const _ActivityEvent({
    required this.at,
    required this.title,
    required this.description,
    required this.lines,
    this.linkLabel,
    this.onOpen,
  });

  final DateTime at;
  final String title;
  final String description;
  final List<String> lines;
  final String? linkLabel;
  final VoidCallback? onOpen;
}

class _SupervisorPanelState extends State<SupervisorPanel> {
  late int _tab = widget.initialView.index;

  /// Each tab's drill-in stack: opening a row pushes one detail, and Back
  /// pops the last. It is per tab, so changing tabs preserves what was open
  /// and its scroll.
  late final List<List<_Drill>> _drills = [[], [], []];

  /// One scroll position per tab, kept while the tab is away, so changing
  /// tabs preserves the scroll of the view it left.
  late final List<ScrollController> _scroll = [
    ScrollController(),
    ScrollController(),
    ScrollController(),
  ];

  DateTime get _now => widget.now ?? DateTime.now();

  @override
  void dispose() {
    for (final controller in _scroll) {
      controller.dispose();
    }
    super.dispose();
  }

  void _push(_Drill drill) => setState(() => _drills[_tab].add(drill));

  void _back() {
    if (_drills[_tab].isEmpty) return;
    setState(() => _drills[_tab].removeLast());
  }

  @override
  Widget build(BuildContext context) {
    return AnimatedBuilder(
      animation: Listenable.merge([
        widget.model,
        if (widget.supervisor != null) widget.supervisor!,
      ]),
      builder: (context, _) => Surface.flush(
        bordered: false,
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Padding(
              padding: const EdgeInsets.fromLTRB(
                Space.s12,
                Space.s12,
                Space.s12,
                0,
              ),
              child: Tabs(
                tabs: const [
                  TabItem('Overview'),
                  TabItem('Work'),
                  TabItem('Activity'),
                ],
                index: _tab,
                onChanged: (index) => setState(() => _tab = index),
              ),
            ),
            const Hairline(),
            Expanded(
              child: IndexedStack(
                index: _tab,
                children: [for (var i = 0; i < 3; i++) _tabBody(context, i)],
              ),
            ),
          ],
        ),
      ),
    );
  }

  /// One tab's view: its custom slot when one is given, the last detail on
  /// its drill-in stack when it has one, and otherwise its scrollable list.
  Widget _tabBody(BuildContext context, int tab) {
    final custom = switch (tab) {
      0 => widget.overview,
      1 => widget.work,
      _ => widget.activity,
    };
    if (custom != null) return custom;
    if (tab == 0 && widget.supervisor != null) {
      final supervisor = widget.supervisor!;
      return SupervisorOverview(
        snapshot: supervisor.snapshot,
        host: widget.host,
        now: _now,
        loading: supervisor.loading,
        failure: supervisor.failure,
        current: widget.current,
        inbox: widget.inbox,
        onOpen: widget.onOpen,
        onRetry: widget.onRetry,
      );
    }
    final drills = _drills[tab];
    if (drills.isNotEmpty) return _drillBody(context, tab, drills.last);
    return ListView(
      controller: _scroll[tab],
      padding: const EdgeInsets.all(Space.s12),
      children: switch (tab) {
        0 => _overview(context),
        1 => _work(context),
        _ => _activity(context),
      },
    );
  }

  /// One detail on a tab's drill-in stack, with Back restored at the top.
  Widget _drillBody(BuildContext context, int tab, _Drill drill) {
    final e = Ember.of(context);
    return ListView(
      controller: _scroll[tab],
      padding: const EdgeInsets.all(Space.s12),
      children: [
        Align(
          alignment: Alignment.centerLeft,
          child: Btn('Back', icon: Glyphs.chevron_left, onTap: _back),
        ),
        const SizedBox(height: Space.s12),
        Text(drill.title, style: e.bodyStrong),
        for (final line in drill.lines)
          Padding(
            padding: const EdgeInsets.only(top: Space.s4),
            child: Text(line, style: e.small.tint(e.muted)),
          ),
        if (drill.linkLabel != null && drill.onOpen != null) ...[
          const SizedBox(height: Space.s12),
          Align(
            alignment: Alignment.centerLeft,
            child: Btn(drill.linkLabel!, onTap: drill.onOpen),
          ),
        ],
      ],
    );
  }

  /// The read-only attention result, its limits and the age of a cached
  /// answer that could not be refreshed. Nothing here says all clear unless
  /// the daemon read every source fresh and found nothing.
  List<Widget> _overview(BuildContext context) {
    final e = Ember.of(context);
    final model = widget.model;
    final now = _now;
    final read = model.read;
    return [
      Label('Needs you', count: read?.entries.length),
      const SizedBox(height: Space.s8),
      if (read == null) ...[
        Text(
          model.failure ?? 'Reading what needs you from ${widget.host}…',
          style: e.small.tint(model.failure == null ? e.muted : e.err),
        ),
        if (model.failure != null && widget.onRetry != null) ...[
          const SizedBox(height: Space.s8),
          Align(
            alignment: Alignment.centerLeft,
            child: Btn('Read again', onTap: widget.onRetry),
          ),
        ],
      ] else if (read.entries.isEmpty)
        Text(
          model.cleared
              ? 'Nothing needs you across this host’s projects.'
              : 'Nothing to show from what could be read: this answer covers '
                    'less than the task’s projects.',
          style: e.small.tint(e.muted),
        )
      else
        Rows([
          for (final entry in read.entries)
            RowItem(
              name: entry.text,
              description: '${entry.kindLabel} · ${_where(entry)}',
              value: relativeAge(now.subtract(entry.age), now),
              onTap: entry.place == null || widget.onOpen == null
                  ? null
                  : () => widget.onOpen!(entry.place!),
            ),
        ]),
      if (read != null && read.limits.isNotEmpty) ...[
        const SizedBox(height: Space.s12),
        const Label('What this read could not cover'),
        const SizedBox(height: Space.s4),
        for (final source in read.limits)
          Padding(
            padding: const EdgeInsets.only(bottom: Space.s4),
            child: Text(
              source.reason == null
                  ? source.words
                  : '${source.words}: ${source.reason}',
              style: e.small.tint(e.muted),
            ),
          ),
      ],
      if (model.cachedOnly) ...[
        const SizedBox(height: Space.s8),
        Text(
          'Read ${_age()}; ${widget.host} could not be reached to read '
          'it again, so this answer may be out of date.',
          style: e.small.tint(e.muted),
        ),
      ] else if (model.reading) ...[
        const SizedBox(height: Space.s8),
        Text('Reading ${widget.host} again…', style: e.small.tint(e.muted)),
      ],
    ];
  }

  /// The handoff this task dispatched: its result, each assignment with its
  /// owner and state, the link to its thread and the retry a failed one
  /// offers. The same [HandoffBand] the source thread draws, so the two
  /// surfaces cannot describe one handoff differently.
  List<Widget> _work(BuildContext context) {
    final e = Ember.of(context);
    final model = widget.model;
    final handoff = model.handoff;
    if (handoff == null) {
      return [
        Text(
          'No work has been dispatched for this conversation yet.',
          style: e.small.tint(e.muted),
        ),
        if (model.assignmentsFailure != null) ...[
          const SizedBox(height: Space.s8),
          Text(
            'The assignments could not be read: ${model.assignmentsFailure}',
            style: e.small.tint(e.muted),
          ),
        ],
        if (model.readingAssignments) ...[
          const SizedBox(height: Space.s8),
          Text('Reading the assignments again…', style: e.small.tint(e.muted)),
        ],
      ];
    }
    return [
      HandoffBand(
        handoff: handoff,
        now: _now,
        onOpenTask: widget.onOpen,
        onOpenAssignment: widget.onOpen,
        onRetry: (id) => model.retryAssignment(id),
      ),
    ];
  }

  /// The timestamped assignment changes, newest first. Each event records
  /// what it said when it was opened, so a historical detail remains
  /// historical even when the assignment's card is fresh now.
  List<Widget> _activity(BuildContext context) {
    final e = Ember.of(context);
    final model = widget.model;
    final now = _now;
    final events = _events(model, now);
    return [
      Label('Recent activity', count: events.isEmpty ? null : events.length),
      const SizedBox(height: Space.s8),
      if (events.isEmpty)
        Text(
          'No assignment change has been observed yet.',
          style: e.small.tint(e.muted),
        )
      else
        Rows([
          for (final event in events)
            RowItem(
              name: event.title,
              description: event.description,
              value: relativeAge(event.at, now),
              onTap: () => _push(
                _Drill(
                  title: event.title,
                  lines: event.lines,
                  linkLabel: event.linkLabel,
                  onOpen: event.onOpen,
                ),
              ),
            ),
        ]),
      if (model.readingAssignments) ...[
        const SizedBox(height: Space.s8),
        Text('Reading the assignments again…', style: e.small.tint(e.muted)),
      ],
      if (model.assignmentsFailure != null) ...[
        const SizedBox(height: Space.s8),
        Text(
          'This activity may be incomplete: '
          '${model.assignmentsFailure}',
          style: e.small.tint(e.muted),
        ),
      ],
    ];
  }

  /// One event for each assignment the daemon last reported, timestamped
  /// with that assignment's own change, plus the result it delivered back.
  /// Nothing routine is invented: the events are the rows the model holds.
  List<_ActivityEvent> _events(MarshalModel model, DateTime now) {
    final events = <_ActivityEvent>[];
    for (final assignment in model.assignments) {
      final at = assignment.updatedAt ?? assignment.observedAt;
      if (at == null) continue;
      final words = _stateWords(assignment.state);
      final parts = <String>[words];
      final reason = (assignment.reason ?? '').trim();
      if (reason.isNotEmpty) parts.add(reason);
      if (assignment.remote) parts.add('on ${assignment.host.trim()}');
      final failureText = (assignment.failure ?? '').trim();
      final lines = <String>[
        'Project: ${assignment.projectId}',
        'State: $words',
        if (assignment.remote) 'Owner: ${assignment.host.trim()}',
        if (assignment.instruction.trim().isNotEmpty)
          'Asked to: ${assignment.instruction.trim()}',
        if (reason.isNotEmpty) 'Reason: $reason',
        if (failureText.isNotEmpty) 'Failure: $failureText',
        if (assignment.recoveryWords != null)
          'Evidence: ${assignment.recoveryWords}',
        if (assignment.threadId != null) 'Thread: ${assignment.threadId}',
        'Changed ${_ago(at, now)}',
        if (assignment.observedAt != null)
          'Observed ${_ago(assignment.observedAt!, now)}',
      ];
      final thread = assignment.threadId;
      events.add(
        _ActivityEvent(
          at: at,
          title: assignment.name,
          description: parts.join(' · '),
          lines: lines,
          linkLabel: thread == null ? null : 'Open thread',
          onOpen: thread == null || widget.onOpen == null
              ? null
              : () => widget.onOpen!(
                  Place(PlaceKind.thread, host: widget.host, id: thread),
                ),
        ),
      );
    }
    final resultAt = model.resultAt;
    final result = model.resultText;
    if (result != null && resultAt != null) {
      events.add(
        _ActivityEvent(
          at: resultAt,
          title: 'Result reported',
          description: 'The task reported its result back into its thread',
          lines: ['Result: $result', 'Reported ${_ago(resultAt, now)}'],
        ),
      );
    }
    events.sort((a, b) => b.at.compareTo(a.at));
    return events;
  }

  /// How old a timestamp is, in the panel's words: "just now" rather than
  /// "now ago".
  static String _ago(DateTime at, DateTime now) {
    final age = relativeAge(at, now);
    return age == 'now' ? 'just now' : '$age ago';
  }

  String _age() {
    final age = widget.model.cachedAge ?? Duration.zero;
    return _ago(_now.subtract(age), _now);
  }

  /// Where an entry opens, in the words the place is named by.
  static String _where(MarshalEntry entry) => switch (entry.place?.kind) {
    PlaceKind.thread => 'opens the thread',
    PlaceKind.inbox => 'opens Needs you',
    PlaceKind.pulls => 'opens Pull requests',
    _ => 'no link',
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
}
