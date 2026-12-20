import '../../model/marshal_blocker.dart';
import '../../model/marshal_work.dart' show MarshalReadiness;
import '../../model/work_item_model.dart' show checkAgainLabel;
import '../kit/kit.dart';

/// One blocked work item's detail (supervisor design D4, plan 07-blocker):
/// what blocks it now, its failing check, the available failure tail, its age
/// and the work that needs it.
///
/// It never claims a current failure when the observed head moved or could not
/// be joined. *Open check* is offered only against a verified source, and
/// *Discuss with Marshal* opens the conversation without sending. A Factory
/// item retry is reviewed first — host, project, item, decision and effect —
/// and nothing is dispatched until the person confirms; an uncertain result
/// points at reconciliation rather than another retry.
class BlockerDetail extends StatefulWidget {
  const BlockerDetail({
    super.key,
    required this.blocker,
    this.onOpenCheck,
    this.onDiscuss,
    this.onRetry,
    this.onReconcile,
    this.onOpenDependent,
    this.retrying = false,
  });

  final MarshalBlocker blocker;

  /// Opens the check's verified source. Null leaves *Open check* out rather
  /// than drawing a control that goes nowhere.
  final void Function(Uri source)? onOpenCheck;

  /// Opens Marshal about the blocked item. Null leaves *Discuss with Marshal*
  /// out, as the one reference may not be attached to.
  final VoidCallback? onDiscuss;

  /// Revalidates and dispatches the reviewed item retry. Null leaves the
  /// retry unreachable, and nothing is sent without the person's confirm.
  final Future<MarshalBlockerResult> Function(MarshalBlockerRetry review)?
  onRetry;

  /// Revalidates and dispatches the reviewed reconciliation.
  final Future<MarshalBlockerResult> Function(MarshalBlockerReconcile review)?
  onReconcile;

  /// Opens one work item that needs this one, when the host can navigate.
  final void Function(MarshalBlockerDependent dependent)? onOpenDependent;

  /// Whether a retry this widget started is still in flight, so a second press
  /// cannot send a second command.
  final bool retrying;

  @override
  State<BlockerDetail> createState() => _BlockerDetailState();
}

class _BlockerDetailState extends State<BlockerDetail> {
  /// The action whose review is open: `retry`, `reconcile`, or null.
  String? _review;
  bool _busy = false;
  MarshalBlockerResult? _result;

  /// The blocker whose review or result is shown: a new blocker starts with no
  /// review, so a command is never dispatched against the one it replaced.
  String get _targetKey =>
      '${widget.blocker.instance}|${widget.blocker.itemId}|'
      '${widget.blocker.retry?.decisionId ?? ''}|'
      '${widget.blocker.reconcile?.decisionId ?? ''}';

  String? _shownFor;

  @override
  void initState() {
    super.initState();
    _shownFor = _targetKey;
  }

  @override
  void didUpdateWidget(BlockerDetail old) {
    super.didUpdateWidget(old);
    if (_shownFor != _targetKey) {
      _shownFor = _targetKey;
      _review = null;
      _busy = false;
      _result = null;
    }
  }

  Future<void> _confirmRetry(MarshalBlockerRetry review) async {
    if (_busy || widget.onRetry == null) return;
    setState(() {
      _busy = true;
      _result = null;
    });
    final result = await widget.onRetry!(review);
    if (!mounted) return;
    setState(() {
      _busy = false;
      _result = result;
      _review = null;
    });
  }

  Future<void> _confirmReconcile(MarshalBlockerReconcile review) async {
    if (_busy || widget.onReconcile == null) return;
    setState(() {
      _busy = true;
      _result = null;
    });
    final result = await widget.onReconcile!(review);
    if (!mounted) return;
    setState(() {
      _busy = false;
      _result = result;
      _review = null;
    });
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final blocker = widget.blocker;
    final check = blocker.failingCheck;
    final source = check?.source;
    final retry = blocker.retry;
    final reconcile = blocker.reconcile;
    final result = _result;
    return ListView(
      padding: const EdgeInsets.all(Space.s12),
      children: [
        Text(blocker.title, style: e.heading),
        const SizedBox(height: Space.s4),
        Text(blocker.host, style: e.monoSmall.tint(e.muted)),
        const SizedBox(height: Space.s8),
        Rows([
          RowItem(
            name: 'Status',
            description: 'What holds this work now',
            value: blocker.statusWords,
          ),
          if (check != null)
            RowItem(
              name: 'Failing check',
              description: 'The failed check on the current head',
              value: check.name,
            ),
          if (blocker.pullId.isNotEmpty)
            RowItem(
              name: 'Pull request',
              description: blocker.pullHost.isEmpty
                  ? blocker.repo
                  : '${blocker.pullHost} · ${blocker.repo}',
              value: '#${blocker.number}',
            ),
          if (blocker.recordedHeadSha.isNotEmpty ||
              blocker.observedHeadSha.isNotEmpty)
            RowItem(
              name: 'Head',
              description: [
                if (blocker.recordedHeadSha.isNotEmpty)
                  'recorded ${blocker.recordedHeadSha}',
                if (blocker.observedHeadSha.isNotEmpty)
                  'observed ${blocker.observedHeadSha}',
              ].join(' · '),
              value: switch (blocker.head) {
                MarshalBlockerHead.current => 'Current',
                MarshalBlockerHead.moved => 'Moved',
                MarshalBlockerHead.unknown => 'Unknown',
              },
            ),
          RowItem(
            name: 'Age',
            description: 'When the evidence last changed',
            value: blocker.ageWords ?? 'No time recorded',
          ),
        ]),
        if (blocker.currentFailure) ...[
          const SizedBox(height: Space.s12),
          Label(blocker.failureTail == null ? 'Failure log' : 'Failure log'),
          const SizedBox(height: Space.s8),
          if (blocker.failureTail != null)
            Surface(
              level: SurfaceLevel.surface,
              radius: Radii.control,
              padding: const EdgeInsets.all(Space.s12),
              child: Text(blocker.failureTail!, style: e.mono.tint(e.muted)),
            )
          else
            Text(
              'No failure log was recorded for this check.',
              style: e.small.tint(e.muted),
            ),
        ] else ...[
          const SizedBox(height: Space.s12),
          Text(
            blocker.head == MarshalBlockerHead.moved
                ? 'This failure is not the current head’s: the pull request '
                      'head moved after the item recorded one.'
                : 'No current failure is tied to this item’s recorded head.',
            style: e.small.tint(e.muted),
          ),
        ],
        const SizedBox(height: Space.s16),
        Label('Needed by', count: blocker.dependents.length),
        const SizedBox(height: Space.s8),
        if (blocker.dependents.isEmpty)
          Text(
            'Nothing in this scope needs this item.',
            style: e.small.tint(e.muted),
          )
        else
          Rows([
            for (final dependent in blocker.dependents)
              RowItem(
                name: dependent.title,
                description: [
                  dependent.reason,
                  _readinessWords(dependent.readiness),
                  if (dependent.waiting != null)
                    'waiting on ${dependent.waiting}',
                  if (dependent.missing) 'missing from this scope',
                ].join(' · '),
                value: dependent.id,
                onTap: dependent.missing || widget.onOpenDependent == null
                    ? null
                    : () => widget.onOpenDependent!(dependent),
              ),
          ]),
        const SizedBox(height: Space.s16),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            if (blocker.canOpenCheck &&
                source != null &&
                widget.onOpenCheck != null)
              Btn(
                'Open check',
                icon: Glyphs.arrow_up_right,
                onTap: () => widget.onOpenCheck!(source),
              ),
            if (widget.onDiscuss != null)
              Btn('Discuss with Marshal', onTap: widget.onDiscuss),
            if (retry != null && widget.onRetry != null)
              Btn(
                'Review retry',
                onTap: _busy || widget.retrying
                    ? null
                    : () => setState(() => _review = 'retry'),
              ),
            if (reconcile != null && widget.onReconcile != null)
              Btn(
                checkAgainLabel,
                onTap: _busy
                    ? null
                    : () => setState(() => _review = 'reconcile'),
              ),
          ],
        ),
        if (blocker.actionReason case final reason?) ...[
          const SizedBox(height: Space.s8),
          Text(reason, style: e.small.tint(e.muted)),
        ],
        if (_review == 'retry' && retry != null) ...[
          const SizedBox(height: Space.s12),
          _reviewCard(
            context,
            title: 'Review the item retry',
            lines: [
              'Host: ${retry.host}',
              'Project: ${retry.projectRoot}',
              'Item: ${retry.itemTitle} (${retry.itemId})',
              'Decision: ${retry.decisionKind} · ${retry.decisionId}',
              if (retry.decisionReason.trim().isNotEmpty)
                'Reason: ${retry.decisionReason}',
              'Effect: ${retry.effectId}'
                  '${retry.effectWords.isEmpty ? '' : ' · ${retry.effectWords}'}',
              if (retry.rounds > 0) 'Grants ${retry.rounds} more round',
              if (retry.merges > 0)
                'Grants ${retry.merges} more conflict merge',
            ],
            note: 'Nothing is sent until you confirm.',
            confirm: 'Confirm retry',
            onConfirm: _busy || widget.retrying
                ? null
                : () => _confirmRetry(retry),
            onCancel: () => setState(() => _review = null),
          ),
        ],
        if (_review == 'reconcile' && reconcile != null) ...[
          const SizedBox(height: Space.s12),
          _reviewCard(
            context,
            title: 'Review the reconciliation',
            lines: [
              'Host: ${reconcile.host}',
              'Project: ${reconcile.projectRoot}',
              'Item: ${reconcile.itemTitle} (${reconcile.itemId})',
              'Decision: ${reconcile.decisionKind} · ${reconcile.decisionId}',
              if (reconcile.decisionReason.trim().isNotEmpty)
                'Reason: ${reconcile.decisionReason}',
              'Effect: ${reconcile.effectId}'
                  '${reconcile.effectWords.isEmpty ? '' : ' · ${reconcile.effectWords}'}',
            ],
            note: 'Nothing is sent until you confirm.',
            confirm: 'Confirm check again',
            onConfirm: _busy ? null : () => _confirmReconcile(reconcile),
            onCancel: () => setState(() => _review = null),
          ),
        ],
        if (result != null) ...[
          const SizedBox(height: Space.s12),
          Surface(
            tone: _toneOf(result.outcome),
            padding: const EdgeInsets.all(Space.s12),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Text(result.words, style: e.small.tint(e.muted)),
                if (result.needsReconciliation &&
                    reconcile != null &&
                    widget.onReconcile != null) ...[
                  const SizedBox(height: Space.s8),
                  Align(
                    alignment: Alignment.centerLeft,
                    child: Btn(
                      checkAgainLabel,
                      onTap: _busy
                          ? null
                          : () => setState(() => _review = 'reconcile'),
                    ),
                  ),
                ],
              ],
            ),
          ),
        ],
      ],
    );
  }

  SurfaceTone _toneOf(MarshalBlockerOutcome outcome) => switch (outcome) {
    MarshalBlockerOutcome.conflict ||
    MarshalBlockerOutcome.stale ||
    MarshalBlockerOutcome.uncertain => SurfaceTone.attention,
    MarshalBlockerOutcome.denied ||
    MarshalBlockerOutcome.refused => SurfaceTone.failing,
    MarshalBlockerOutcome.retried ||
    MarshalBlockerOutcome.reconciled => SurfaceTone.ok,
  };

  Widget _reviewCard(
    BuildContext context, {
    required String title,
    required List<String> lines,
    required String note,
    required String confirm,
    required VoidCallback? onConfirm,
    required VoidCallback onCancel,
  }) {
    final e = Ember.of(context);
    return Box(
      tone: BoxTone.attention,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(title, style: e.bodyStrong),
          const SizedBox(height: Space.s8),
          for (final line in lines)
            Padding(
              padding: const EdgeInsets.only(bottom: Space.s4),
              child: Text(line, style: e.small.tint(e.muted)),
            ),
          const SizedBox(height: Space.s4),
          Text(note, style: e.small.tint(e.muted)),
          const SizedBox(height: Space.s12),
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s8,
            children: [
              Btn.primary(confirm, onTap: onConfirm),
              Btn('Cancel', onTap: onCancel),
            ],
          ),
        ],
      ),
    );
  }

  static String _readinessWords(MarshalReadiness readiness) =>
      switch (readiness) {
        MarshalReadiness.unknown => 'Not scheduled',
        MarshalReadiness.noDependencies => 'No dependencies',
        MarshalReadiness.approved => 'Approved',
        MarshalReadiness.queued => 'Queued',
        MarshalReadiness.runnable => 'Runnable',
        MarshalReadiness.workerStarted => 'Worker started',
        MarshalReadiness.completed => 'Completed',
      };
}
