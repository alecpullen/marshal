import 'dart:async';

import '../../model/child_thread_model.dart';
import '../../model/selection.dart';
import '../../model/session_overview.dart';
import '../../model/stack_store.dart';
import '../../model/thread_ref.dart' as model;
import '../../model/thread_view_state.dart';
import '../kit/kit.dart';
import 'thread_composer.dart';
import 'transcript.dart';
import 'work_plan.dart';

/// What a child's controls name: its ID and the assignment the row that
/// started it carried, so a person steering or stopping knows which child the
/// control is about (D3: "Steer #10 · Studio UI/UX").
///
/// The assignment is the finished `agent.run` call's own target. A child whose
/// row named none, or whose row the parent's tree no longer carries, is named
/// by its label instead, and the ID is always its own — never a position.
String childTarget(ChildThreadModel child) {
  final calls = child.startingRow?.tool?.calls ?? const [];
  final target = calls.isEmpty ? '' : calls.first.target?.trim() ?? '';
  final assignment = target.isNotEmpty ? target : child.label;
  return '#${child.subagentId} · $assignment';
}

/// One readable child beside its parent (D3): its own work plan, its own
/// messages and the two controls a live child has, each labelled with the
/// child's ID and assignment.
///
/// It draws the child's own store through the same [Transcript] and
/// [WorkPlan] an ordinary conversation uses, so a child's screen and the
/// parent's beside it cannot disagree about a row, a plan step or a status.
/// A recorded report or failure is drawn at the head of the panel, so it stays
/// readable where there is no live drill to open: the completion is the
/// evidence, and the transcript is only what the child's own stream recorded.
class ChildPanel extends StatefulWidget {
  const ChildPanel({
    super.key,
    required this.child,
    required this.thread,
    required this.view,
    this.onExpand,
    this.onClose,
    this.now,
  });

  /// The child this panel shows: its label, its state, its own store and the
  /// two controls it offers.
  final ChildThreadModel child;

  /// The parent's thread: the child's plan projection reads its host from it.
  final model.ThreadRef thread;

  /// The child's own view: its density, folds, cursor and following.
  final ThreadViewState view;

  /// Opens the child on its own routed page with the parent breadcrumb (D3).
  /// Null leaves the panel without an expand control.
  final VoidCallback? onExpand;

  /// Closes this panel, giving the parent's conversation back the whole
  /// window. Null leaves no close control: a sheet is dismissed its own way.
  final VoidCallback? onClose;

  /// What a relative age is measured against; null uses the one clock.
  final DateTime? now;

  @override
  State<ChildPanel> createState() => _ChildPanelState();
}

class _ChildPanelState extends State<ChildPanel> {
  late final TranscriptSelection _selection = TranscriptSelection(
    textOf: (nodeId) => widget.child.store.plainText(nodeId),
  );

  /// The child's own store notifies when its transcript, status or plan
  /// changes, and the model only notifies for the parent's tree: the panel
  /// listens to both, so a live child's rows, plan and read states are not
  /// stuck on the first frame's answer.
  @override
  void initState() {
    super.initState();
    widget.child.addListener(_changed);
    widget.child.store.addListener(_changed);
  }

  @override
  void didUpdateWidget(ChildPanel oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (!identical(oldWidget.child, widget.child) ||
        !identical(oldWidget.child.store, widget.child.store)) {
      oldWidget.child.removeListener(_changed);
      oldWidget.child.store.removeListener(_changed);
      widget.child.addListener(_changed);
      widget.child.store.addListener(_changed);
    }
  }

  void _changed() {
    if (mounted) setState(() {});
  }

  @override
  void dispose() {
    widget.child.removeListener(_changed);
    widget.child.store.removeListener(_changed);
    _selection.dispose();
    super.dispose();
  }

  Status _statusOf(ChildState state) => switch (state) {
    ChildState.running => Status.running,
    ChildState.stopping => Status.running,
    ChildState.finished => Status.ready,
    ChildState.failed => Status.failed,
  };

  /// Asks before stopping the child (D3: respect the existing stop
  /// confirmation). The acknowledgement is not the end, so the confirmation
  /// says what the child shows while it stops, and a cancel the bridge
  /// refused because the child had already finished is the model's notice.
  Future<void> _confirmStop() async {
    final child = widget.child;
    final target = childTarget(child);
    final e = Ember.of(context);
    final confirmed = await Sheet.show<bool>(
      context,
      Sheet(
        title: 'Stop $target?',
        actions: [
          Btn.primary(
            'Stop subagent',
            onTap: () => Navigator.maybePop(context, true),
          ),
          Btn(
            'Let it carry on',
            onTap: () => Navigator.maybePop(context, false),
          ),
        ],
        child: Text(
          'The subagent is asked to stop, and what it has already done is '
          'kept. It shows Stopping until its own completion says it ended.',
          style: e.body,
        ),
      ),
    );
    if (confirmed != true || !mounted) return;
    await child.requestCancel();
  }

  @override
  Widget build(BuildContext context) {
    final child = widget.child;
    final e = Ember.of(context);
    final target = childTarget(child);
    final state = child.state;
    final words = child.stateWords;
    final notice = child.notice;
    final completion = child.completion;
    final report = completion?.report?.trim() ?? '';
    final failure = completion?.error?.trim() ?? '';
    final overview = SessionOverview.fromStack(
      child.store,
      thread: widget.thread,
      historical: widget.thread.closed,
    );
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(
            Space.s12,
            Space.s8,
            Space.s8,
            Space.s8,
          ),
          child: Row(
            children: [
              Dot(_statusOf(state), tooltip: words),
              const SizedBox(width: Space.s8),
              Expanded(
                child: Text(
                  target,
                  style: e.bodyStrong,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                ),
              ),
              const SizedBox(width: Space.s8),
              Text(words, style: e.small.tint(e.muted)),
              if (widget.onExpand != null)
                IconBtn(
                  Glyphs.arrow_up_right_square,
                  tooltip: 'Open $target on its own page',
                  onTap: widget.onExpand,
                ),
              if (widget.onClose != null)
                IconBtn(
                  Glyphs.xmark,
                  tooltip: 'Close $target',
                  onTap: widget.onClose,
                ),
            ],
          ),
        ),
        const Hairline(),
        if (failure.isNotEmpty)
          _recorded(context, 'Failure', failure, tone: e.err),
        if (report.isNotEmpty)
          _recorded(context, 'Report', report, tone: e.muted),
        if (notice != null)
          Padding(
            padding: const EdgeInsets.fromLTRB(
              Space.s12,
              Space.s8,
              Space.s12,
              0,
            ),
            child: Text(notice, style: e.small.tint(e.muted)),
          ),
        if (overview.total > 0)
          Padding(
            padding: const EdgeInsets.fromLTRB(
              Space.s12,
              Space.s12,
              Space.s12,
              0,
            ),
            child: WorkPlan(
              overview: overview,
              session: (child.store.sessionId, child.store.subagentId),
              onOpenTask: _openTask,
            ),
          ),
        Expanded(child: _messages(context)),
        const Hairline(),
        if (child.canSteer) _stopRow(context, target),
        Padding(
          padding: const EdgeInsets.fromLTRB(
            Space.s12,
            Space.s8,
            Space.s12,
            Space.s12,
          ),
          child: ChildComposer(child: child, label: target),
        ),
      ],
    );
  }

  /// The child's own messages, or what its own read answered instead: a
  /// transcript that could not be read says so where its rows would be, and
  /// the recorded report above stays readable either way (D3, D5). A child
  /// the bridge has no stack for states the host answered without one — a
  /// child store never reopens a session, so a `gone` status falls in with
  /// any other failed read rather than offering an action that cannot work.
  Widget _messages(BuildContext context) {
    final store = widget.child.store;
    switch (store.status) {
      case StackStatus.loading:
        return const StateMessage.loading(lines: 3);
      case StackStatus.error:
      case StackStatus.gone:
        return StateMessage.error(
          message:
              store.failure ?? 'The subagent’s transcript could not be read.',
          retry: StateAction('Try again', onTap: store.refresh),
        );
      case StackStatus.unsupported:
        return StateMessage.unreadable(
          what: 'The subagent’s transcript',
          reason: 'This bridge has no stack for this subagent.',
        );
      case StackStatus.ready:
        return Transcript(
          kind: TranscriptKind.coding,
          store: store,
          view: widget.view,
          selection: _selection,
          asks: const [],
          now: widget.now,
          home: (host: widget.thread.host, project: widget.thread.project),
        );
    }
  }

  /// The completion's own report or failure, drawn where there is no live
  /// drill: the evidence is the recorded text, never an invented transcript.
  Widget _recorded(
    BuildContext context,
    String name,
    String body, {
    required Color tone,
  }) {
    final e = Ember.of(context);
    return Padding(
      padding: const EdgeInsets.fromLTRB(Space.s12, Space.s8, Space.s12, 0),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Label(name),
          const SizedBox(height: Space.s4),
          Text(body, style: e.small.tint(tone)),
        ],
      ),
    );
  }

  /// The stop control, labelled with the child's ID and assignment (D3): only
  /// a live child offers one, and pressing it asks first.
  Widget _stopRow(BuildContext context, String target) => Padding(
    padding: const EdgeInsets.fromLTRB(Space.s12, Space.s8, Space.s12, 0),
    child: Row(
      children: [Btn('Stop $target', onTap: () => unawaited(_confirmStop()))],
    ),
  );

  /// Moves the child's browse cursor to a plan step's first recorded beat,
  /// unfolding what the person folded away: the transcript's own cursor and
  /// folds, and never an opened detail or another tab.
  void _openTask(String ref) {
    final store = widget.child.store;
    if (store.node(ref) == null) return;
    bool unfoldTo(String parentId) {
      final node = store.node(parentId);
      if (node == null) return false;
      final children = node.children ?? const <String>[];
      if (children.contains(ref)) {
        if (widget.view.folded(parentId)) widget.view.toggleFold(parentId);
        return true;
      }
      for (final child in children) {
        if (unfoldTo(child)) {
          if (widget.view.folded(parentId)) widget.view.toggleFold(parentId);
          return true;
        }
      }
      return false;
    }

    for (final root in store.roots) {
      if (root == ref) break;
      if (unfoldTo(root)) break;
    }
    widget.view.cursor = ref;
  }
}
