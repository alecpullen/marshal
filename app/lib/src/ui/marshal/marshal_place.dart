import 'dart:async';

import '../../model/age.dart';
import '../../model/factory_store.dart';
import '../../model/fleet_store.dart' show describeFailure;
import '../../model/inbox_model.dart';
import '../../model/marshal_access_model.dart'
    show marshalAccessFields, marshalAuthorityField;
import '../../model/marshal_activity.dart' show MarshalAuditSource;
import '../../model/marshal_model.dart';
import '../../model/marshal_proposal.dart';
import '../../model/marshal_reference.dart';
import '../../model/marshal_supervisor.dart';
import '../../model/marshal_work.dart' show MarshalWork, MarshalWorkItem;
import '../../model/place.dart';
import '../../model/pulls_model.dart';
import '../../model/session_overview.dart';
import '../../model/thread_view_state.dart';
import '../kit/kit.dart';
import '../thread/session_progress.dart';
import 'marshal_entry.dart';
import 'reference_picker.dart';
import 'supervisor_overview.dart' show SupervisorStrip;
import 'supervisor_panel.dart';

/// Marshal's destination (agent-first Studio, task 5): the host-local
/// conversation a person resumes, the drafts New opens, and the read-only
/// attention result Marshal answers from.
///
/// It draws the model it is given and posts nothing itself (design-system.md
/// §5): the transcript and the composer are the thread's, built by the shell
/// from the same models a thread place reads, and every link is a [Place] the
/// model projected from a destination the daemon named. Nothing here decides
/// what is reachable — the host owns that.
///
/// The conversation is the centre; the operational summary is one panel
/// beside it ([SupervisorPanel]) on a wide window and one dismissible sheet
/// on a phone. The transcript, the composer and the thread's view state stay
/// mounted independently of the panel's toggle, tabs and drill-in stack.
class MarshalPlace extends StatefulWidget {
  const MarshalPlace({
    super.key,
    required this.model,
    required this.host,
    this.state,
    this.now,
    this.transcript,
    this.composer,
    this.child,
    this.more,
    this.onOpen,
    this.onRetry,
    this.onStop,
    this.stopping = false,
    this.supervisor,
    this.snapshot,
    this.inbox,
    this.current,
    this.overview,
    this.pending = 0,
    this.connection,
    this.waiting,
    this.session,
    this.factory,
    this.pulls,
    this.audit = const [],
    this.identityOf,
    this.onDiscuss,
    this.onApproveProposal,
    this.preview,
    this.canApprove,
    this.panelMemory,
    this.blockerDetail,
    this.workerDetail,
  });

  /// The host-local tasks, drafts and attention result.
  final MarshalModel model;

  /// The host whose daemon serves this destination, as the fleet names it.
  final String host;

  /// The destination's data state, when it is not ready (§7). [StateKind.stale]
  /// keeps the last attention result and marks it; the states that replace the
  /// page draw only their message.
  final StateKind? state;

  /// What a relative age is measured against.
  final DateTime? now;

  /// The open task's transcript, built by the shell from the session's own
  /// store — the thread's transcript, not a second one. Null when no task is
  /// open or the shell holds no bridge for it.
  final Widget? transcript;

  /// The open task's composer, built by the shell: the thread's composer,
  /// driving the coordinator session. Null when no task is open.
  final Widget? composer;

  /// One investigative child selected from the coordinator's current-task slot
  /// (supervisor design D3): the delivered child panel with its own labelled
  /// controls and transcript. Null leaves the coordinator conversation alone,
  /// which is the ordinary case.
  final Widget? child;

  /// Further already-authorized references the screen read from other
  /// sources: the host's pending intake submissions and the pull requests'
  /// checks (supervisor design D3). Null offers only the model's own.
  final List<MarshalReference> Function()? more;

  /// Opens a place: an attention entry's source, a recent task, the task a
  /// draft became.
  final void Function(Place place)? onOpen;

  /// Reads the host again, for the one action a state offers.
  final VoidCallback? onRetry;

  /// Stops the open task at the requested scope (agent-first Studio, task 8).
  ///
  /// It is deliberately not the composer's Stop: that ends one turn in the
  /// coordinator conversation, while this stops the coordinated task — no further
  /// dispatch, its owned submissions withdrawn and the workers it created
  /// cancelled — and leaves a linked thread its own Stop. Null leaves the control
  /// out, for a host this build wired no route for.
  final VoidCallback? onStop;

  /// Whether the stop above is in flight: the control shows the stop as pending
  /// until the daemon confirms it.
  final bool stopping;

  /// The scoped supervisor model: its snapshot is the scoped read the panel's
  /// Overview, Work and Activity draw (supervisor design D2), and the compact
  /// strip counts its attention and lanes. Null leaves the panel reading only
  /// the model.
  final MarshalSupervisor? supervisor;

  /// One already-derived snapshot for the compact attention and capacity
  /// counts when no supervisor model is wired, such as a standalone screen or
  /// a fixture. Null reads it from [supervisor] alone.
  final SupervisorSnapshot? snapshot;

  /// The fleet's asks, which own an exact answer in the Overview.
  final InboxModel? inbox;

  /// The reserved current-task slot above the Overview's sections: the
  /// coordinator's own current plan and investigative agents only while
  /// active. Null draws nothing.
  final Widget? current;

  /// The coordinator's own session projection for the compact progress area
  /// above the composer while the panel is hidden (supervisor design D1). It
  /// is the delivered [SessionProgress]'s own projection, never a second read.
  final SessionOverview? overview;

  /// How many requests wait on the person right now, for the compact area.
  final int pending;

  /// The words a connection that is not live reports, or null while the
  /// session's transcript is live.
  final String? connection;

  /// The session's own reported wait, in words, or null when it reports none.
  final String? waiting;

  /// The session this compact progress belongs to: another one resets a
  /// person's plan expansion.
  final Object? session;

  /// The work items, for their priority and PR evidence in the Work view.
  final FactoryStore? factory;

  /// The pull requests, for their observations in the Activity view.
  final PullsModel? pulls;

  /// Each host's accessible who-did-what audit records, as the last read
  /// answered them, for the Activity view.
  final List<MarshalAuditSource> audit;

  /// Reads which daemon one host alias reaches.
  final MarshalIdentityOf? identityOf;

  /// Opens Marshal about one work item (*Discuss with Marshal*, D3).
  final void Function(MarshalWorkItem item)? onDiscuss;

  /// Confirms one reviewed proposal: the shell opens the approval for exactly
  /// that set, never for a wider one (plan 06-proposals task 2). Null leaves
  /// approval off the review.
  final void Function(MarshalProposal proposal, MarshalReviewedSet set)?
  onApproveProposal;

  /// The coordinator's preview of work it has yet to submit, when it wrote
  /// one: discussion material for the Work view, drawn apart from the stored
  /// drafts (plan 06-proposals task 1 step 10). Null draws none.
  final MarshalProposalPreview? preview;

  /// Whether the operator may approve work on one host in one project, read
  /// from the project's Marshal access when a review opens (design D4). Null
  /// leaves the bridge the authority.
  final Future<bool> Function(String host, String projectRoot)? canApprove;

  /// The panel's tab and Activity row focus kept by the shell, so a place
  /// change that disposes this destination returns to the same tab and row
  /// (supervisor design D1). Null starts on the panel's default tab.
  final SupervisorPanelMemory? panelMemory;

  /// One blocked item's detail, drawn through the panel's Work route when a
  /// caller supplies it (plan 08-conversation-cards task 2). Null leaves the
  /// panel's own rows, so a default caller is unchanged.
  final Widget Function(
    BuildContext context,
    MarshalWork work,
    MarshalWorkItem item,
  )?
  blockerDetail;

  /// One item's worker detail, drawn through the panel's Work route when a
  /// caller supplies it and the item names a worker. Null leaves the panel's
  /// own rows, so a default caller is unchanged.
  final Widget Function(
    BuildContext context,
    MarshalWork work,
    MarshalWorkItem item,
  )?
  workerDetail;

  @override
  State<MarshalPlace> createState() => _MarshalPlaceState();
}

class _MarshalPlaceState extends State<MarshalPlace> {
  /// Whether the docked panel is shown, once a person toggled it. Null starts
  /// shown on a wide window; the panel is a sheet below [Layout.narrow].
  bool? _showPanel;

  /// Whether the one sheet is open, so a second press cannot overlay another.
  bool _sheetOpen = false;

  /// Whether the header's scope disclosure is open.
  bool _scopeOpen = false;

  /// Whether the header's permissions disclosure is open.
  bool _accessOpen = false;

  DateTime get _now => widget.now ?? DateTime.now();

  bool get _docked => MediaQuery.sizeOf(context).width >= Layout.narrow;

  bool get _panelVisible => _docked && (_showPanel ?? true);

  /// The panel toggle: on a wide window it shows or hides the docked panel,
  /// and below [Layout.narrow] it opens the one dismissible sheet.
  void _togglePanel() {
    if (_docked) {
      setState(() => _showPanel = !(_showPanel ?? true));
      return;
    }
    if (_sheetOpen) return;
    _sheetOpen = true;
    unawaited(
      Sheet.show<void>(
        context,
        Sheet(
          title: 'Marshal',
          fullHeightNarrow: true,
          scrollable: false,
          child: SupervisorPanel(
            model: widget.model,
            host: widget.host,
            now: widget.now,
            // A place opened from the sheet dismisses it first, so the
            // conversation or work it opens is not left behind the sheet.
            onOpen: widget.onOpen == null ? null : _openFromSheet,
            onRetry: widget.onRetry,
            supervisor: widget.supervisor,
            inbox: widget.inbox,
            current: widget.current,
            factory: widget.factory,
            pulls: widget.pulls,
            audit: widget.audit,
            identityOf: widget.identityOf,
            onDiscuss: widget.onDiscuss,
            onApproveProposal: widget.onApproveProposal,
            preview: widget.preview,
            canApprove: widget.canApprove,
            blockerDetail: widget.blockerDetail,
            workerDetail: widget.workerDetail,
            memory: widget.panelMemory,
          ),
        ),
      ).whenComplete(() {
        _sheetOpen = false;
        if (mounted) setState(() {});
      }),
    );
  }

  /// Opens [place] from the phone sheet: the sheet is dismissed before the
  /// destination changes, and the initiating control, draft and reading anchor
  /// are restored.
  void _openFromSheet(Place place) {
    final navigator = Navigator.of(context, rootNavigator: true);
    if (navigator.canPop()) navigator.pop();
    widget.onOpen?.call(place);
  }

  /// New always reaches a blank draft: a fresh id, no text, nothing sent.
  void _newConversation() {
    final draft = widget.model.newDraft();
    widget.onOpen?.call(Place.marshalDraft(draft, host: widget.host));
  }

  /// Changing a task's recorded scope is explicit: it opens a new draft that
  /// carries the recorded targets, retained by their owner and project. The
  /// task itself keeps the scope the daemon recorded.
  void _newDraftForScope() {
    final task = widget.model.task;
    // The new draft carries the recorded scope, retained after minting, and
    // the task keeps the scope the daemon recorded.
    final draft = widget.model.newDraft();
    if (task != null) widget.model.retainTargets(task.scope);
    widget.onOpen?.call(Place.marshalDraft(draft, host: widget.host));
  }

  /// Whether the scope disclosure says anything here: a task whose recorded
  /// scope names more than the serving host, or a person picking projects for
  /// the task they are about to start.
  bool get _offersScope {
    final model = widget.model;
    return model.draftId != null
        ? model.offersTargets &&
              (model.availableTargets.isNotEmpty ||
                  model.chosenTargets.isNotEmpty ||
                  model.readingTargets ||
                  model.targetsFailure != null)
        : (model.task?.scope.isNotEmpty ?? false) ||
              (model.task != null && model.assignments.any((a) => a.remote));
  }

  @override
  Widget build(BuildContext context) {
    return AnimatedBuilder(
      animation: Listenable.merge([
        widget.model,
        if (widget.supervisor != null) widget.supervisor!,
      ]),
      builder: (context, _) => _page(context),
    );
  }

  Widget _page(BuildContext context) {
    final state = widget.state;
    if (state != null && state != StateKind.stale && state != StateKind.empty) {
      return PageBody(
        title: 'Marshal',
        subtitle: 'What needs you across ${widget.host}’s projects.',
        children: [_stateMessage(state)],
      );
    }
    if (state == StateKind.empty) {
      return MarshalEntryView(
        model: widget.model,
        host: widget.host,
        now: widget.now,
        onOpen: widget.onOpen,
        onRetry: widget.onRetry,
        empty: true,
      );
    }
    final panelVisible = _panelVisible;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _header(context, panelVisible: panelVisible),
        const Hairline(),
        Expanded(
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Expanded(
                child: Center(
                  child: ConstrainedBox(
                    constraints: const BoxConstraints(maxWidth: Layout.reading),
                    child: widget.child == null
                        ? _conversation(context)
                        : Column(
                            crossAxisAlignment: CrossAxisAlignment.stretch,
                            children: [
                              Expanded(flex: 3, child: _conversation(context)),
                              const Hairline(),
                              Expanded(flex: 2, child: widget.child!),
                            ],
                          ),
                  ),
                ),
              ),
              // The panel is beside the conversation, never over it: toggling
              // it never rebuilds the transcript or the composer.
              if (panelVisible) ...[
                const Hairline.vertical(),
                SizedBox(
                  width: Layout.inspector,
                  child: SupervisorPanel(
                    model: widget.model,
                    host: widget.host,
                    now: widget.now,
                    onOpen: widget.onOpen,
                    onRetry: widget.onRetry,
                    supervisor: widget.supervisor,
                    inbox: widget.inbox,
                    current: widget.current,
                    factory: widget.factory,
                    pulls: widget.pulls,
                    audit: widget.audit,
                    identityOf: widget.identityOf,
                    onDiscuss: widget.onDiscuss,
                    onApproveProposal: widget.onApproveProposal,
                    preview: widget.preview,
                    canApprove: widget.canApprove,
                    blockerDetail: widget.blockerDetail,
                    workerDetail: widget.workerDetail,
                    memory: widget.panelMemory,
                  ),
                ),
              ],
            ],
          ),
        ),
        _compactSlot(context, panelVisible: panelVisible),
        const Hairline(),
        _composerArea(context),
      ],
    );
  }

  /// The header: task title, serving host, recorded scope, connection state,
  /// Permissions, the history picker, New and the panel toggle.
  ///
  /// The scope and permissions are header disclosures rather than bands
  /// stacked above the conversation; their content expands under the header,
  /// never inside the transcript.
  Widget _header(BuildContext context, {required bool panelVisible}) {
    final e = Ember.of(context);
    final model = widget.model;
    final task = model.task;
    final draft = model.draftId;
    final title =
        task?.name ?? (draft != null ? 'New conversation' : 'Marshal');
    // An on-screen keyboard leaves a phone only the top of the window: the
    // header compresses to its title and the panel toggle, so the field and
    // the compact progress stay above the keyboard (design D1).
    final tight =
        MediaQuery.sizeOf(context).width < Layout.narrow &&
        MediaQuery.viewInsetsOf(context).bottom > 0;
    if (tight) {
      return Padding(
        padding: const EdgeInsets.fromLTRB(
          Layout.pageSide,
          Space.s8,
          Layout.pageSide,
          Space.s4,
        ),
        child: Row(
          children: [
            Expanded(
              child: Text(
                title,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: e.heading,
              ),
            ),
            const SizedBox(width: Space.s8),
            Tip(
              message: panelVisible
                  ? 'Hide the supervisor panel'
                  : 'Show the supervisor panel',
              child: Btn('Panel', selected: panelVisible, onTap: _togglePanel),
            ),
          ],
        ),
      );
    }
    final chosen = model.chosenTargets;
    final scopeSummary = task != null
        ? (task.scope.isEmpty
              ? 'Host-local scope'
              : '${task.scope.length} '
                    '${task.scope.length == 1 ? 'project' : 'projects'}')
        : (chosen.isEmpty
              ? 'Host-local scope'
              : '${chosen.length} '
                    '${chosen.length == 1 ? 'project' : 'projects'}');
    return Padding(
      padding: const EdgeInsets.fromLTRB(
        Layout.pageSide,
        Space.s12,
        Layout.pageSide,
        Space.s8,
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(
            title,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: e.heading,
          ),
          const SizedBox(height: Space.s4),
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s4,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              Pill(widget.host, tooltip: 'The host Marshal reads'),
              Text(
                _connectionWords(model.status),
                style: e.small.tint(
                  model.status == MarshalStatus.ready ||
                          model.status == MarshalStatus.empty ||
                          model.status == MarshalStatus.loading
                      ? e.muted
                      : e.err,
                ),
              ),
              Text(scopeSummary, style: e.small.tint(e.muted)),
            ],
          ),
          const SizedBox(height: Space.s8),
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s8,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              Menu(
                choices: [
                  for (final item in model.tasks)
                    MenuChoice(
                      item.name,
                      '${item.state == MarshalTaskState.stopped ? 'Stopped' : 'Open'} · '
                      '${relativeAge(item.updatedAt, _now)}',
                      onSelect: () {
                        unawaited(model.selectTask(item.id));
                        widget.onOpen?.call(
                          Place.marshal(host: widget.host, id: item.id),
                        );
                      },
                    ),
                  MenuChoice(
                    'New conversation',
                    'A blank draft on ${widget.host}',
                    onSelect: _newConversation,
                  ),
                ],
                anchor: (context, toggle) => IconBtn(
                  Glyphs.clock,
                  tooltip: 'Recent conversations',
                  onTap: toggle,
                ),
              ),
              IconBtn(
                Glyphs.plus,
                tooltip: 'New conversation',
                onTap: _newConversation,
              ),
              if (widget.onRetry != null)
                IconBtn(
                  Glyphs.arrow_clockwise,
                  tooltip: 'Read what needs you again',
                  onTap: widget.onRetry,
                ),
              Tip(
                message: panelVisible
                    ? 'Hide the supervisor panel'
                    : 'Show the supervisor panel',
                child: Btn(
                  'Panel',
                  selected: panelVisible,
                  onTap: _togglePanel,
                ),
              ),
            ],
          ),
          if (task != null && (widget.onStop != null || widget.stopping)) ...[
            const SizedBox(height: Space.s8),
            _TaskActions(
              model: model,
              stopping: widget.stopping,
              onStop: widget.onStop,
            ),
          ],
          if (_offersScope || (task != null && model.canReadAccess)) ...[
            const SizedBox(height: Space.s8),
            Wrap(
              spacing: Space.s8,
              runSpacing: Space.s8,
              children: [
                if (_offersScope)
                  Tip(
                    message: _scopeOpen ? 'Hide the scope' : 'Show the scope',
                    child: Btn(
                      'Scope',
                      selected: _scopeOpen,
                      onTap: () => setState(() => _scopeOpen = !_scopeOpen),
                    ),
                  ),
                if (task != null && model.canReadAccess)
                  Tip(
                    message: _accessOpen
                        ? 'Hide the permissions'
                        : 'Show the permissions',
                    child: Btn(
                      'Factory access',
                      selected: _accessOpen,
                      onTap: () => setState(() => _accessOpen = !_accessOpen),
                    ),
                  ),
              ],
            ),
          ],
          if (_scopeOpen && _offersScope) ...[
            const SizedBox(height: Space.s8),
            MarshalScopeView(
              model: model,
              host: widget.host,
              draft: task == null,
              onNewDraft: task != null && widget.onOpen != null
                  ? _newDraftForScope
                  : null,
            ),
          ],
          if (_accessOpen && task != null && model.canReadAccess) ...[
            const SizedBox(height: Space.s8),
            _FactoryAccessBody(
              key: ValueKey('${task.host}/${task.id}'),
              model: model,
            ),
          ],
          if (widget.state == StateKind.stale) ...[
            const SizedBox(height: Space.s8),
            StateMessage.stale(
              age: _cachedAge(),
              detail: 'This is what Marshal last read.',
            ),
          ],
        ],
      ),
    );
  }

  /// One compact area above the composer while the panel is hidden: the
  /// delivered progress strip (design.md D4) with the attention and capacity
  /// counts (supervisor D1), on a phone or after a wide window hid the panel.
  ///
  /// With a supervisor snapshot the attention is counted once per distinct
  /// request and the lanes are the occupied against known; without one it
  /// reads only the model, as it did before the supervisor. The progress
  /// strip is the shared [SessionProgress], never a second projection, so it
  /// never disagrees with the panel's plan. It sits above the composer and
  /// leaves the transcript's own follow, density and find controls untouched.
  Widget _compactSlot(BuildContext context, {required bool panelVisible}) {
    if (panelVisible) return const SizedBox.shrink();
    final e = Ember.of(context);
    final snapshot = widget.supervisor?.snapshot ?? widget.snapshot;
    final overview = widget.overview;
    if (snapshot != null || overview != null) {
      return Padding(
        padding: const EdgeInsets.fromLTRB(
          Layout.pageSide,
          Space.s8,
          Layout.pageSide,
          0,
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            if (snapshot != null) SupervisorStrip(snapshot: snapshot),
            if (snapshot != null && overview != null)
              const SizedBox(height: Space.s6),
            if (overview != null)
              SessionProgress(
                overview: overview,
                pending: widget.pending,
                connection: widget.connection,
                waiting: widget.waiting,
                // The compact area is the only surface while the panel is
                // hidden, so it draws both the plan and the running count.
                showPlan: true,
                showCount: true,
                session: widget.session,
              ),
          ],
        ),
      );
    }
    final model = widget.model;
    final read = model.read;
    final attention = read?.entries.length;
    final attentionWords = attention == null
        ? (model.failure != null
              ? 'Attention could not be read'
              : 'Reading attention…')
        : '$attention ${attention == 1 ? 'needs' : 'need'} you';
    final total = model.assignments.length;
    final running = model.assignments
        .where((a) => a.state == MarshalAssignmentState.running)
        .length;
    final capacityWords =
        '$running of $total ${total == 1 ? 'assignment' : 'assignments'} '
        'running';
    return Padding(
      padding: const EdgeInsets.fromLTRB(
        Layout.pageSide,
        Space.s8,
        Layout.pageSide,
        0,
      ),
      child: Wrap(
        spacing: Space.s12,
        runSpacing: Space.s4,
        children: [
          Text(attentionWords, style: e.small.tint(e.muted)),
          Text(capacityWords, style: e.small.tint(e.muted)),
        ],
      ),
    );
  }

  /// The conversation: the open task's transcript, a draft's first prompt, or
  /// the entry that asks what to work on.
  Widget _conversation(BuildContext context) {
    final model = widget.model;
    final task = model.task;
    if (task != null) {
      final transcript = widget.transcript;
      if (transcript != null) return transcript;
      // Scrollable rather than a bare Column: the header and composer are
      // fixed height, so a short window leaves this little room and its
      // message must not overflow it.
      return SingleChildScrollView(
        child: _Empty(
          message:
              'The conversation opens once this host’s bridge is wired; the '
              'read above is what Marshal found.',
          action: widget.onRetry,
        ),
      );
    }
    if (model.draftId != null) {
      return PageBody(
        title: 'New conversation',
        subtitle:
            'Send the first message to start it on ${widget.host}. Nothing is '
            'created until then.',
        children: const [],
      );
    }
    return MarshalEntryView(
      model: model,
      host: widget.host,
      now: widget.now,
      onOpen: widget.onOpen,
      onRetry: widget.onRetry,
    );
  }

  /// The composer, with the recipient named above it: Marshal, on this host.
  Widget _composerArea(BuildContext context) {
    final draft = widget.model.draftId;
    final task = widget.model.task;
    final Widget? field = draft != null
        ? MarshalDraftComposer(
            model: widget.model,
            host: widget.host,
            draftId: draft,
            onStarted: _started,
            referenceSlot: MarshalReferenceBar(
              model: widget.model,
              more: widget.more,
            ),
          )
        : (task != null ? widget.composer : null);
    if (field == null) return const SizedBox.shrink();
    return Padding(
      padding: const EdgeInsets.fromLTRB(
        Layout.pageSide,
        Space.s12,
        Layout.pageSide,
        Space.s12,
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          _Recipient(host: widget.host),
          const SizedBox(height: Space.s6),
          field,
        ],
      ),
    );
  }

  /// A draft's first send created its task: the address names the task now,
  /// so Back returns to the conversation rather than to a draft that is gone.
  void _started(MarshalTask task) {
    widget.onOpen?.call(Place.marshal(host: widget.host, id: task.id));
  }

  /// How old the answer on screen is, in the design's words.
  String _cachedAge() =>
      relativeAge(_now.subtract(widget.model.cachedAge ?? Duration.zero), _now);

  /// The connection state in words, for the header.
  static String _connectionWords(MarshalStatus status) => switch (status) {
    MarshalStatus.loading => 'Connecting…',
    MarshalStatus.empty => 'Connected · no task yet',
    MarshalStatus.unauthorized => 'Sign-in required',
    MarshalStatus.unavailable => 'Host unreachable',
    MarshalStatus.error => 'Read failed',
    MarshalStatus.ready => 'Connected',
  };

  Widget _stateMessage(StateKind state) {
    final retry = StateAction('Read again', onTap: widget.onRetry ?? () {});
    return switch (state) {
      StateKind.loading => const StateMessage.loading(lines: 4),
      StateKind.empty => StateMessage.empty(
        message:
            'No Marshal task on ${widget.host} yet. Start one, and the asks '
            'this host holds show up here once it has.',
        action: StateAction('New task', onTap: _newConversation),
      ),
      StateKind.error => StateMessage.error(
        message: widget.model.failure ?? 'Marshal could not read this host.',
        retry: retry,
      ),
      StateKind.unavailable => StateMessage.unavailable(
        host: widget.host,
        lastSeen: widget.model.readAt == null
            ? null
            : relativeAge(widget.model.readAt!, _now),
        action: retry,
      ),
      // A refused token is why nothing is here, and no retry clears one.
      StateKind.unauthorized => StateMessage.unauthorized(host: widget.host),
      StateKind.stale => StateMessage.stale(age: _cachedAge()),
      StateKind.planned => StateMessage.planned(
        name: 'Marshal',
        note:
            'Marshal is built; it opens once the shell wires the host’s '
            'bridge',
      ),
    };
  }
}

/// The task's own scope control (agent-first Studio, task 8).
///
/// It is the coordinated task's Stop, not the conversation's: the composer
/// ends one turn, while this stops further dispatch, withdraws the task's owned
/// submissions and cancels the workers it created — and says so as pending
/// until the daemon confirms it, so a person is never told a task stopped
/// before it did. A linked thread keeps its own Stop, which the sentence here
/// says.
class _TaskActions extends StatelessWidget {
  const _TaskActions({
    required this.model,
    required this.stopping,
    this.onStop,
  });

  final MarshalModel model;

  /// Whether the stop is in flight: the control is pending and says so.
  final bool stopping;

  final VoidCallback? onStop;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final failure = model.stopFailure;
    return Row(
      children: [
        Flexible(
          child: Tip(
            message:
                'Stops this coordinated task: no further dispatch, its owned '
                'submissions withdrawn and the workers it started cancelled. '
                'Linked conversations observed from here are unaffected and '
                'keep their own Stop.',
            child: Btn(
              stopping ? 'Stopping…' : 'Stop task',
              onTap: stopping ? null : onStop,
            ),
          ),
        ),
        if (failure != null) ...[
          const SizedBox(width: Space.s8),
          Flexible(
            child: Text(
              failure,
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
              style: e.small.tint(e.err),
            ),
          ),
        ],
      ],
    );
  }
}

/// The recipient, named above the composer as the design doc asks: a person
/// always knows who they are talking to.
class _Recipient extends StatelessWidget {
  const _Recipient({required this.host});

  final String host;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Row(
      children: [
        Text('To Marshal', style: e.bodyStrong),
        const SizedBox(width: Space.s8),
        Flexible(
          child: Text(
            'on $host',
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: e.small.tint(e.muted),
          ),
        ),
      ],
    );
  }
}

/// What the open task's session may do in the factory: the read-only
/// effective access, with each field's value and whether it comes from the
/// project or from the session, and a read that failed without disturbing
/// the rest of the task.
///
/// Nothing here writes: a session override is set from the session, and this
/// is a report of what is in force (access decision 2). It sits in the
/// header's disclosure, never in the transcript.
class _FactoryAccessBody extends StatefulWidget {
  const _FactoryAccessBody({super.key, required this.model});

  final MarshalModel model;

  @override
  State<_FactoryAccessBody> createState() => _FactoryAccessBodyState();
}

class _FactoryAccessBodyState extends State<_FactoryAccessBody> {
  bool _reading = true;
  String? _failure;
  MarshalAccessView? _view;

  @override
  void initState() {
    super.initState();
    unawaited(_read());
  }

  @override
  void didUpdateWidget(_FactoryAccessBody old) {
    super.didUpdateWidget(old);
    if (old.model != widget.model) {
      _view = null;
      _failure = null;
      _reading = true;
      unawaited(_read());
    }
  }

  Future<void> _read() async {
    try {
      final view = await widget.model.readAccess();
      if (!mounted) return;
      setState(() {
        _view = view;
        _failure = null;
        _reading = false;
      });
    } catch (error) {
      if (!mounted) return;
      setState(() {
        _failure = describeFailure(error);
        _reading = false;
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final view = _view;
    final failure = _failure;
    if (_reading) return const StateMessage.loading(lines: 2);
    if (failure != null) {
      // The failure lives in this disclosure alone: the task's conversation
      // stays readable and its draft remains usable.
      return Text(failure, style: e.small.tint(e.err));
    }
    if (view == null) {
      return Text(
        'What this task may do in the factory is not reported.',
        style: e.small.tint(e.muted),
      );
    }
    if (view.state != 'connected') {
      // The bridge answers 200 in every state, and a view that is not
      // connected carries an unresolved effective layer (a host-local task
      // with no candidates, an ambiguous enrollment, a project the session is
      // not associated with). Drawing those as denials would be a report the
      // bridge never made.
      return Text(_stateWords(view.state), style: e.small.tint(e.muted));
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Rows([
          for (final (field, label) in marshalAccessFields)
            RowItem(
              name: label,
              description: _sourceWords(field, view),
              value: _fieldWords(field, view),
            ),
          RowItem(
            name: 'Approve on its own authority',
            description: _sourceWords(marshalAuthorityField, view),
            value: _fieldWords(marshalAuthorityField, view),
          ),
        ]),
        if (view.override != null) ...[
          const SizedBox(height: Space.s8),
          Text(
            'This session has its own access. It is set from the session, '
            'not here.',
            style: e.small.tint(e.muted),
          ),
        ],
      ],
    );
  }

  /// Where one field's value comes from: the session's own layer when it
  /// carries the field, and the project's otherwise.
  static String _sourceWords(String field, MarshalAccessView view) {
    final override = view.override;
    final fromSession =
        override != null && _set(override.access, field) != _unset;
    return fromSession ? 'From this session' : 'From the project';
  }

  /// Why a view that is not connected reports no access: the bridge's own
  /// state in a person's words, and never a denial it did not compute.
  static String _stateWords(String state) => switch (state) {
    'unavailable' =>
      'This session has no project the daemon tracks yet, so what it may do '
          'in the factory is not known.',
    'ambiguous' =>
      'This session could be on more than one project, so what it may do in '
          'the factory is not resolved.',
    'unauthorized' =>
      'This session is not associated with the project it named, so what it '
          'may do in the factory is not known.',
    'unsupported' =>
      'This daemon has no Studio connection, so what this session may do in '
          'the factory is not reported.',
    _ =>
      'This session is not connected, so what it may do in the factory is '
          'not known.',
  };

  /// A field's effective value in words. The bridge resolves `effective`, so
  /// the row reports it rather than recomputing another surface's policy.
  static String _fieldWords(String field, MarshalAccessView view) {
    if (field == marshalAuthorityField) {
      return switch (view.effective.approvalAuthority) {
        'standing' => 'Standing',
        'user_directed' => 'When you direct it',
        _ => 'None',
      };
    }
    return _bool(view.effective, field) == true ? 'Allowed' : 'Not allowed';
  }

  /// Whether a layer states this field at all, as a sentinel distinct from
  /// false: an explicit false is a denial, and an unset field inherits.
  static int get _unset => 2;

  static int _set(MarshalFactoryAccess access, String field) {
    if (field == marshalAuthorityField) {
      return access.approvalAuthority == null ? _unset : 1;
    }
    final value = _bool(access, field);
    if (value == null) return _unset;
    return value ? 1 : 0;
  }

  static bool? _bool(MarshalFactoryAccess access, String field) =>
      switch (field) {
        'read' => access.read,
        'createDraft' => access.createDraft,
        'editDraft' => access.editDraft,
        'answerQuestion' => access.answerQuestion,
        'approveAndQueue' => access.approveAndQueue,
        'operate' => access.operate,
        'merge' => access.merge,
        _ => null,
      };
}

/// The composer of a Marshal draft: the kit's composer, bound to the draft's
/// own view state, so two drafts never share what was typed and switching away
/// keeps it.
class MarshalDraftComposer extends StatefulWidget {
  const MarshalDraftComposer({
    super.key,
    required this.model,
    required this.host,
    required this.draftId,
    this.onStarted,
    this.referenceSlot,
  });

  final MarshalModel model;
  final String host;
  final String draftId;

  /// What the draft became: the first send created the task.
  final void Function(MarshalTask task)? onStarted;

  /// The reference slot above the field: removable chips, the exact block
  /// the first send carries and the picker of authorized resources. Null
  /// leaves the draft composer as it was before references existed.
  final Widget? referenceSlot;

  @override
  State<MarshalDraftComposer> createState() => _MarshalDraftComposerState();
}

class _MarshalDraftComposerState extends State<MarshalDraftComposer> {
  late final TextEditingController _text = TextEditingController(
    text: _view.draft,
  );

  /// The view this composer is listening to. It is rebound when the draft or
  /// the model changes: a listener still attached to the old view leaves the
  /// new one unseen, and a listener never removed outlives the widget.
  late ThreadViewState _view = _viewFor();

  ThreadViewState _viewFor() =>
      widget.model.viewFor(MarshalModel.viewKeyForDraft(widget.draftId));

  @override
  void initState() {
    super.initState();
    _view.addListener(_syncFromView);
    _text.addListener(_syncToView);
  }

  @override
  void didUpdateWidget(MarshalDraftComposer old) {
    super.didUpdateWidget(old);
    if (old.draftId == widget.draftId && old.model == widget.model) return;
    _view.removeListener(_syncFromView);
    _view = _viewFor();
    _view.addListener(_syncFromView);
    _syncFromView();
  }

  @override
  void dispose() {
    _view.removeListener(_syncFromView);
    _text
      ..removeListener(_syncToView)
      ..dispose();
    super.dispose();
  }

  void _syncFromView() {
    if (_text.text == _view.draft) return;
    // The caret goes after the text, which is what makes a prefill a question
    // waiting for its rest (factory-manager D10). Only a sync that changes the
    // text moves it, so a caret placed while typing is left alone.
    _text
      ..text = _view.draft
      ..selection = TextSelection.collapsed(offset: _text.text.length);
  }

  void _syncToView() {
    if (_view.draft == _text.text) return;
    _view.draft = _text.text;
  }

  Future<void> _send() async {
    // The draft's own id is the request's identity: a repeated send, or a
    // retry after a failure, carries the same request id and creates the
    // task only once.
    final task = await widget.model.start(widget.draftId, _text.text);
    if (task == null || !mounted) return;
    // The task exists now: the draft's text belongs to its first message, and
    // the address names the task from here on.
    _view.draft = '';
    widget.onStarted?.call(task);
  }

  @override
  Widget build(BuildContext context) {
    return AnimatedBuilder(
      animation: Listenable.merge([widget.model, _view]),
      builder: (context, _) {
        final e = Ember.of(context);
        final failure = widget.model.failure;
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            if (widget.referenceSlot != null)
              Padding(
                padding: const EdgeInsets.only(bottom: Space.s8),
                child: widget.referenceSlot!,
              ),
            Composer(
              controller: _text,
              hint: 'Ask Marshal what needs you…',
              // No session exists until the first send, so there is no mode to
              // name and none is claimed.
              mode: null,
              model: null,
              onSend: widget.model.starting ? null : () => _send(),
            ),
            if (failure != null)
              Padding(
                padding: const EdgeInsets.only(top: Space.s4),
                child: Text(failure, style: e.small.tint(e.err)),
              ),
          ],
        );
      },
    );
  }
}

/// A quiet line and one action, where a conversation would be.
class _Empty extends StatelessWidget {
  const _Empty({required this.message, this.action});

  final String message;
  final VoidCallback? action;

  @override
  Widget build(BuildContext context) => Padding(
    padding: const EdgeInsets.fromLTRB(
      Layout.pageSide,
      Layout.pageTop,
      Layout.pageSide,
      Space.s16,
    ),
    child: StateMessage.empty(
      message: message,
      action: StateAction('Read again', onTap: action ?? () {}),
    ),
  );
}
