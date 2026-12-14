import '../../model/dag_model.dart';
import '../../model/fleet_store.dart' show describeFailure;
import '../../model/floor_model.dart';
import '../../model/inbox_model.dart' as model show Ask;
import '../../model/model_choices.dart';
import '../../model/thread_ref.dart';
import '../../model/tui_command.dart';
import '../../model/work_item_model.dart';
import '../factory/item_asks.dart';
import '../factory/recovery_form.dart' show RecoveryChoice;
import '../inbox/answerable_ask.dart';
import '../kit/kit.dart';

/// Contextual right-hand Station Inspector drawer for a selected work order
/// and its current stage (factory-floor.md §3–§4, §7).
class FloorInspector extends StatefulWidget {
  const FloorInspector({
    super.key,
    required this.order,
    required this.node,
    required this.now,
    this.itemView,
    this.models = const [],
    this.conflict,
    this.outcome,
    this.workerAsk,
    this.onAnswerWorkerAsk,
    this.onAttachTui,
    this.onOpenTranscript,
    this.onApprove,
    this.onAnswer,
    this.onAccept,
    this.onAdoptHead,
    this.onStopWorker,
    this.onDeliveryChoice,
    this.onRetryWork,
    this.onReconcile,
    this.onComplete,
    this.onMergeAndComplete,
    this.onReopen,
    this.onProposeChange,
    this.onSteerPlanner,
  });

  final FloorOrderSummary order;
  final FloorDagNode node;
  final DateTime now;
  final WorkItemView? itemView;
  final List<ModelChoice> models;
  final String? conflict;

  /// What a command the bridge took but that changed nothing said
  /// (factory-legibility D5), or null when the item moved.
  final String? outcome;

  /// The request the order's worker is parked on, as the ask a person answers
  /// (the queue's `ask`, projected by the inbox). Null when the worker asks
  /// nothing; the card is drawn only when this and the order's own
  /// [FloorOrderSummary.workerAsk] both name one.
  final model.Ask? workerAsk;

  /// Posts an answer to [workerAsk], the way the inbox posts one: its own
  /// sending and failure states are the ask's, so the card says what the bridge
  /// said.
  final AnswerAsk? onAnswerWorkerAsk;
  final void Function(String command)? onAttachTui;
  final VoidCallback? onOpenTranscript;
  final Future<void> Function()? onApprove;
  final Future<void> Function(String answer)? onAnswer;

  /// Accepts the stopped item's known findings. It is thrown to the card so a
  /// refusal is shown there, in the bridge's words, with the reason kept.
  final Future<void> Function(String reason)? onAccept;

  /// Adopts the head the item's pull request stands on now, with the person's
  /// reason. It is thrown to the card, as the acceptance is, so a refusal is
  /// shown there with the reason kept.
  final Future<void> Function(String reason)? onAdoptHead;

  /// Stops the runtime of the item's worker and records it stopped. It is
  /// thrown to the card, as the adoption is, so a refusal is shown there.
  final Future<void> Function()? onStopWorker;

  /// Says what the continued run does once its delivery pull request merged,
  /// with the person's brief when the choice takes one. It is thrown to the
  /// card or the sheet, as the adoption is, so a refusal is shown there.
  final Future<void> Function(String choice, String brief)? onDeliveryChoice;
  final Future<void> Function(RecoveryChoice choice)? onRetryWork;
  final Future<void> Function({bool stopped})? onReconcile;
  final Future<void> Function()? onComplete;

  /// Merges the reviewed pull request and completes the item, carrying the run
  /// choice the person picked while the run is active.
  final Future<void> Function(String runChoice)? onMergeAndComplete;
  final Future<void> Function()? onReopen;
  final VoidCallback? onProposeChange;
  final Future<void> Function(String text)? onSteerPlanner;

  @override
  State<FloorInspector> createState() => _FloorInspectorState();
}

class _FloorInspectorState extends State<FloorInspector> {
  final _steer = TextEditingController();
  bool _sending = false;
  String? _steerError;

  @override
  void dispose() {
    _steer.dispose();
    super.dispose();
  }

  String? get _attachCommand {
    final agentId = widget.node.agentId?.trim() ?? '';
    if (agentId.isEmpty) return null;
    return tuiAttachCommand(agentId: agentId, host: widget.order.host);
  }

  Future<void> _sendSteer() async {
    final steer = widget.onSteerPlanner;
    final text = _steer.text.trim();
    if (steer == null || text.isEmpty || _sending) return;
    setState(() {
      _sending = true;
      _steerError = null;
    });
    try {
      await steer(text);
      if (!mounted) return;
      _steer.clear();
      setState(() {
        _sending = false;
        _steerError = null;
      });
    } catch (error) {
      if (!mounted) return;
      setState(() {
        _sending = false;
        _steerError = describeFailure(error);
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final node = widget.node;
    final order = widget.order;
    final itemView = widget.itemView;
    final attachCommand = _attachCommand;
    final activeWorkers = order.item.workers.where((w) => !w.parked).length;
    final nodeStatus = _status(node.status);

    return LayoutBuilder(
      builder: (context, constraints) {
        final bounded = constraints.hasBoundedHeight;
        final body = Padding(
          padding: const EdgeInsets.all(Space.s16),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            mainAxisSize: MainAxisSize.min,
            children: [
              // Where the order is, as the work item screen draws it: a fact,
              // not a control (factory-floor.md §7, A2–A3).
              StageStrip(
                labels: const [
                  'Plan',
                  'Implement',
                  'Checks',
                  'Review',
                  'Ready',
                ],
                current: order.stage.index,
                status: _status(order.status),
                endWord: itemView?.endWord,
              ),
              const SizedBox(height: Space.s16),
              if (widget.workerAsk != null && order.workerAsk != null) ...[
                _workerAsk(e, order.workerAsk!.role ?? '', widget.workerAsk!),
                const SizedBox(height: Space.s16),
              ],
              if (itemView != null &&
                  (itemView.asks.isNotEmpty ||
                      itemView.completionReceipt != null ||
                      (widget.conflict?.isNotEmpty ?? false) ||
                      (widget.outcome?.isNotEmpty ?? false))) ...[
                ItemAsks(
                  item: itemView,
                  now: widget.now,
                  conflict: widget.conflict,
                  outcome: widget.outcome,
                  models: widget.models,
                  onApprove: widget.onApprove,
                  onAnswer: widget.onAnswer,
                  onAccept: widget.onAccept,
                  onAdoptHead: widget.onAdoptHead,
                  onStopWorker: widget.onStopWorker,
                  onDeliveryChoice: widget.onDeliveryChoice,
                  onRetryWork: widget.onRetryWork,
                  onReconcile: widget.onReconcile,
                  onComplete: widget.onComplete,
                  onMergeAndComplete: widget.onMergeAndComplete,
                  onReopen: widget.onReopen,
                  onProposeChange: widget.onProposeChange,
                ),
                const SizedBox(height: Space.s16),
              ],
              Surface(
                level: SurfaceLevel.card,
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Row(
                      children: [
                        Dot(nodeStatus, tooltip: nodeStatus.word),
                        const SizedBox(width: Space.s8),
                        Expanded(
                          child: Text(
                            '${node.title} · ${nodeStatus.word}',
                            style: e.bodyStrong,
                          ),
                        ),
                        if (node.metricLabel.isNotEmpty) ...[
                          const SizedBox(width: Space.s8),
                          Flexible(
                            child: Text(
                              node.metricLabel,
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
                              textAlign: TextAlign.end,
                              style: e.monoSmall.tint(e.muted),
                            ),
                          ),
                        ],
                      ],
                    ),
                    if (node.detail.isNotEmpty) ...[
                      const SizedBox(height: Space.s8),
                      Text(node.detail, style: e.body),
                    ],
                    if (node.workerLabel.isNotEmpty) ...[
                      const SizedBox(height: Space.s8),
                      Text(node.workerLabel, style: e.monoSmall.tint(e.muted)),
                    ],
                  ],
                ),
              ),
              const SizedBox(height: Space.s16),
              const Label('Contract'),
              const SizedBox(height: Space.s8),
              Rows([
                RowItem(
                  name: 'Host',
                  description: 'Where this work item runs',
                  value: order.host,
                  mono: true,
                ),
                RowItem(
                  name: 'Branch',
                  description: 'Working branch for the pull request',
                  value: order.item.branch,
                  mono: true,
                ),
                RowItem(
                  name: 'Repository',
                  description: 'Target repository',
                  value: order.item.repoID,
                  mono: true,
                ),
                RowItem(
                  name: 'Active workers',
                  description: 'Unparked workers assigned to this work item',
                  value: '$activeWorkers',
                ),
              ]),
              if (widget.onOpenTranscript != null) ...[
                const SizedBox(height: Space.s16),
                Wrap(
                  spacing: Space.s8,
                  runSpacing: Space.s8,
                  crossAxisAlignment: WrapCrossAlignment.center,
                  children: [
                    Btn('Open transcript', onTap: widget.onOpenTranscript),
                    if (attachCommand != null && widget.onAttachTui != null)
                      TuiAttachBtn(
                        command: attachCommand,
                        onTap: () => widget.onAttachTui!(attachCommand),
                      ),
                  ],
                ),
              ],
              if (widget.onSteerPlanner != null) ...[
                const SizedBox(height: Space.s16),
                Row(
                  crossAxisAlignment: CrossAxisAlignment.end,
                  children: [
                    Expanded(
                      child: Field(
                        label: 'Steer planner',
                        controller: _steer,
                        hint: 'Send one-off directive',
                        enabled: !_sending,
                        onChanged: (_) => setState(() {}),
                        onSubmitted: (_) => _sendSteer(),
                      ),
                    ),
                    const SizedBox(width: Space.s8),
                    Btn(
                      'Send',
                      onTap: _sending || _steer.text.trim().isEmpty
                          ? null
                          : _sendSteer,
                    ),
                  ],
                ),
                if (_steerError != null) ...[
                  const SizedBox(height: Space.s4),
                  Text(_steerError!, style: e.small.tint(e.err)),
                ],
              ],
            ],
          ),
        );

        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          mainAxisSize: bounded ? MainAxisSize.max : MainAxisSize.min,
          children: [
            _header(e, order, node, attachCommand),
            if (bounded)
              Expanded(child: SingleChildScrollView(child: body))
            else
              body,
          ],
        );
      },
    );
  }

  /// What the order's worker is waiting on: who asks, then the inbox's own card
  /// for the request, so an approval or a question is answered here as it is
  /// there.
  Widget _workerAsk(Ember e, String role, model.Ask ask) {
    return Column(
      key: const ValueKey('floor-worker-ask'),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.only(left: Space.s4),
          child: Text(
            '${roleWords(role.trim())} is waiting on you',
            style: e.small.tint(e.muted),
          ),
        ),
        const SizedBox(height: Space.s4),
        AnswerableAsk(
          ask: ask,
          placement: AskPlacement.thread,
          now: widget.now,
          onAnswer: widget.onAnswerWorkerAsk,
        ),
      ],
    );
  }

  Widget _header(
    Ember e,
    FloorOrderSummary order,
    FloorDagNode node,
    String? attachCommand,
  ) {
    return Surface.flush(
      level: SurfaceLevel.surface,
      bordered: false,
      radius: Radii.bar,
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          Padding(
            padding: const EdgeInsets.all(Space.s16),
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.center,
              children: [
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Text(
                        '${order.code} · ${order.projectName}',
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: e.monoSmall.tint(e.muted),
                      ),
                      const SizedBox(height: Space.s4),
                      Text(
                        order.item.title.trim().isEmpty
                            ? order.code
                            : order.item.title.trim(),
                        style: e.strong,
                        maxLines: 2,
                        overflow: TextOverflow.ellipsis,
                      ),
                    ],
                  ),
                ),
                if (attachCommand != null && widget.onAttachTui != null) ...[
                  const SizedBox(width: Space.s8),
                  TuiAttachBtn(
                    command: attachCommand,
                    compact: true,
                    onTap: () => widget.onAttachTui!(attachCommand),
                  ),
                ],
              ],
            ),
          ),
          const Hairline(),
        ],
      ),
    );
  }
}

Status _status(ThreadStatus status) => switch (status) {
  ThreadStatus.needsYou => Status.needsYou,
  ThreadStatus.running => Status.running,
  ThreadStatus.ready => Status.ready,
  ThreadStatus.failed => Status.failed,
  ThreadStatus.idle => Status.idle,
};
