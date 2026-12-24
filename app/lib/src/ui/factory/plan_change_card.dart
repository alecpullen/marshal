import '../../model/age.dart';
import '../../model/floor_list_model.dart' show planChangeWaitingLabel;
import '../../model/fleet_store.dart' show describeFailure;
import '../../model/revision_model.dart';
import '../../model/work_item_model.dart' show exactTimeLabel;
import '../kit/kit.dart';

/// The plan change waiting for the person, on the item's page (plan change
/// review plan, task 2): the approved plan against the proposed one as changed
/// lines, how the assessment ended, and who proposed it and when.
///
/// It is [AskCard], the one way an ask is shown (design-system.md §5): a plan
/// change waiting for its authorization is the person's next move, so it is
/// drawn where the item's other asks are, with the same border, the same kind
/// line and the same actions row.
class PlanChangeCard extends StatefulWidget {
  const PlanChangeCard({
    super.key,
    required this.change,
    this.now,
    this.onAuthorize,
    this.onReject,
    this.onWithdraw,
    this.onRepropose,
    this.onRetry,
    this.itemStopped = false,
    this.threadTitle,
    this.onOpenThread,
    this.insideThread = false,
  });

  /// The title of the thread that proposed the change, when a thread did.
  final String? threadTitle;

  /// Opens the thread that proposed the change. Null draws its name as plain
  /// text, which is what the thread's own card does.
  final VoidCallback? onOpenThread;

  /// Whether the card is drawn inside the thread that proposed the change.
  final bool insideThread;

  final PlanChangeView change;

  /// What a relative age is measured against.
  final DateTime? now;

  /// Authorizes the change with the routing and the strategy the person chose
  /// in the sheet. Null leaves no control that would do nothing.
  final Future<void> Function(String routing, String strategy)? onAuthorize;

  /// Rejects the change: the question is closed and the work keeps its plan.
  final Future<void> Function()? onReject;

  /// Withdraws the change, which frees the item for a replacement.
  final Future<void> Function()? onWithdraw;

  /// Proposes the same change again against the revision that is approved now:
  /// what a stale proposal is answered with, since the bridge refuses one
  /// written against a revision that has moved.
  final Future<void> Function()? onRepropose;

  /// Retries the item, offered beside a stopped item whose change applies at
  /// its next step.
  final Future<void> Function()? onRetry;

  /// Whether the item holds a decision, so a change that applies at its next
  /// step also needs the decision answered.
  final bool itemStopped;

  @override
  State<PlanChangeCard> createState() => _PlanChangeCardState();
}

class _PlanChangeCardState extends State<PlanChangeCard> {
  /// What the bridge said when it refused the last command, in its own words.
  String? _error;

  /// Whether the last refusal was a proposal written against a revision that
  /// has moved, which is answered by proposing the change again.
  bool _stale = false;

  /// The action the refusal answered, so "Try again" sends that one and not
  /// another the card also offers.
  Future<void> Function()? _last;

  bool _busy = false;

  DateTime get _now => widget.now ?? DateTime.now();

  @override
  Widget build(BuildContext context) {
    final change = widget.change;
    if (!change.awaitingPerson) return _applied(context, change);
    final e = Ember.of(context);
    final created = change.createdAt;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        AskCard(
          kind: AskKind.approval,
          placement: AskPlacement.thread,
          title: planChangeWaitingLabel,
          // The reason comes first on the card, before who proposed it and
          // before the change itself.
          body: change.reason.isEmpty ? null : change.reason,
          // The changed lines come before the actions: a person deciding a plan
          // change sees what changes before they decide (§5).
          detail: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Align(
                alignment: Alignment.centerLeft,
                child: _proposedBy(context, change),
              ),
              const SizedBox(height: Space.s8),
              DiffView(
                diff: change.diff,
                emptyNote:
                    'The proposed plan says what the approved one says, word '
                    'for word.',
              ),
              const SizedBox(height: Space.s8),
              Align(
                alignment: Alignment.centerLeft,
                child: Btn(
                  'Show the difference',
                  icon: Glyphs.eye,
                  onTap: () => _showDifference(context, change),
                ),
              ),
              const SizedBox(height: Space.s8),
              Text(_assessmentLine(change), style: e.small.tint(e.muted)),
              if (change.recommendedRouting != null) ...[
                const SizedBox(height: Space.s4),
                Text(
                  'The assessment recommends '
                  '${planRoutingLabel(change.recommendedRouting!).toLowerCase()} '
                  'and ${planStrategyLabel(change.recommendedStrategy ?? '').toLowerCase()}.',
                  style: e.small.tint(e.muted),
                ),
              ],
            ],
          ),
          waiting: created == null ? 'now' : relativeAge(created, _now),
          waitingSince: created == null ? null : exactTimeLabel(created),
          actions: _actions(context, change),
        ),
        if (_error case final error?) ...[
          const SizedBox(height: Space.s8),
          // The bridge's refusal in its own words. A proposal written against
          // a revision that has moved is the one refusal with a way out on
          // this card: the change is still wanted, and it is proposed again
          // against the revision approved now. Any other refusal is the
          // bridge's sentence and nothing here would clear it (§7).
          if (_stale && widget.onRepropose != null)
            StateMessage.error(
              message: error,
              retry: StateAction(
                'Propose this change against revision '
                '${change.baseRevision + 1} again',
                onTap: () {
                  if (!_busy) _repropose();
                },
              ),
            )
          else
            StateMessage.error(
              message: error,
              retry: StateAction(
                'Try again',
                onTap: () {
                  final last = _last;
                  if (!_busy && last != null) _run(last);
                },
              ),
            ),
        ],
      ],
    );
  }

  /// A change the person already authorized, which applies when the running
  /// work reaches its next step. It is not an ask any more, so it is drawn as
  /// a settled record rather than as a card waiting for an answer.
  Widget _applied(BuildContext context, PlanChangeView change) {
    final e = Ember.of(context);
    return Box(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(change.stateWords, style: e.body),
          const SizedBox(height: Space.s8),
          DiffView(
            diff: change.diff,
            emptyNote: 'The proposed plan says what the approved one says.',
          ),
          const SizedBox(height: Space.s8),
          Text(change.assessmentWords, style: e.small.tint(e.muted)),
          if (widget.itemStopped && widget.onRetry != null) ...[
            const SizedBox(height: Space.s12),
            // The change applies at the next step, and the decision below it is
            // what stops one from being taken: Retry sits beside the sentence
            // so the two are read together.
            Align(
              alignment: Alignment.centerLeft,
              child: Btn(
                'Retry',
                icon: Glyphs.arrow_clockwise,
                onTap: _busy ? null : () => _run(widget.onRetry!),
              ),
            ),
          ],
        ],
      ),
    );
  }

  /// The card's actions: the one way to authorize, and the two ways to say no.
  List<AskAction> _actions(BuildContext context, PlanChangeView change) {
    final canAuthorize = widget.onAuthorize != null;
    return [
      AskAction(
        'Authorize',
        primary: true,
        onTap: canAuthorize && !_busy
            ? () => _authorize(context, change)
            : null,
      ),
      if (widget.onReject != null)
        AskAction('Reject', onTap: _busy ? null : () => _run(widget.onReject!)),
      if (widget.onWithdraw != null)
        AskAction(
          'Withdraw',
          onTap: _busy ? null : () => _run(widget.onWithdraw!),
        ),
    ];
  }

  /// Opens the sheet that chooses the routing and the strategy, then
  /// authorizes with what the person chose.
  Future<void> _authorize(BuildContext context, PlanChangeView change) async {
    final chosen = await showPlanChangeSheet(context, change);
    if (chosen == null) return;
    await _run(() => widget.onAuthorize!(chosen.routing, chosen.strategy));
  }

  Future<void> _repropose() => _run(widget.onRepropose!);

  Future<void> _run(Future<void> Function() action) async {
    if (_busy) return;
    setState(() {
      _busy = true;
      _error = null;
      _stale = false;
      _last = action;
    });
    try {
      await action();
      if (mounted) setState(() => _error = null);
    } catch (error) {
      if (!mounted) return;
      setState(() {
        _error = describeFailure(error);
        // A proposal written against a revision that has moved is the one
        // refusal with a way out on this card: the change is still wanted, and
        // it is proposed again against the revision that is approved now.
        _stale = looksStale(error);
      });
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  /// Who proposed the change, in the bridge's own name for them (plan change
  /// review plan, task 2). The time is the card's `waiting` line, which says
  /// how long it has waited and carries the exact moment in its tooltip (§8).
  ///
  /// A thread is named by its title, and the name opens the thread unless the
  /// card is drawn inside it: there the person already is in the thread.
  Widget _proposedBy(BuildContext context, PlanChangeView change) {
    final e = Ember.of(context);
    final thread = change.proposedByThreadId;
    final title = (widget.threadTitle ?? '').trim();
    final who = thread == null
        ? (change.createdBy.trim().isEmpty
              ? 'someone'
              : change.createdBy.trim())
        : (title.isEmpty ? 'a thread' : title);
    final text = 'Proposed by $who';
    final open = thread != null && !widget.insideThread
        ? widget.onOpenThread
        : null;
    if (open == null) return Text(text, style: e.small.tint(e.muted));
    return Btn(text, icon: Glyphs.arrow_right, onTap: open);
  }

  /// Opens the whole difference: the plan first, then the specification,
  /// leaving out whichever did not change.
  Future<void> _showDifference(BuildContext context, PlanChangeView change) =>
      Sheet.show<void>(
        context,
        Sheet(
          title: 'The change',
          child: PlanChangeDifference(change: change),
        ),
      );

  /// How the assessment ended, in words, or the one line that explains there
  /// is none (revision visibility D3): a host with no planner assesses
  /// nothing, so the card says why instead of leaving the person to wonder
  /// whether a judgement is still on its way.
  String _assessmentLine(PlanChangeView change) =>
      switch (change.assessmentState) {
        'not_requested' || 'unavailable' || 'failed' => noAssessmentLine,
        _ => change.assessmentWords,
      };
}

/// What the card says when nothing assessed the change: a host that wires no
/// planner assesses nothing, and the person chooses the delivery themselves
/// (revision visibility D3).
const noAssessmentLine =
    'No automatic assessment on this host. Read the change, then choose how '
    'it’s delivered.';

/// Whether [error] is the bridge refusing a proposal because the approved
/// revision moved under it.
///
/// The bridge says which revision it holds now, so the answer is read from its
/// own words rather than from a status code: a rejection for any other reason
/// is not answered by proposing the change again.
bool looksStale(Object error) {
  final words = describeFailure(error).toLowerCase();
  return words.contains('revision') &&
      (words.contains('no longer active') ||
          words.contains('has moved') ||
          words.contains('authorize a fresh proposal'));
}

/// The whole difference a plan change proposes: the plan first, then the
/// specification, leaving out whichever did not change.
class PlanChangeDifference extends StatelessWidget {
  const PlanChangeDifference({super.key, required this.change});

  final PlanChangeView change;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final plan = change.diff;
    final spec = change.specDiff;
    if (plan.isEmpty && spec.isEmpty) {
      return Text(
        'The proposed text says what the approved one says, word for word.',
        style: e.small.tint(e.muted),
      );
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (plan.isNotEmpty) ...[
          const Label('Plan'),
          const SizedBox(height: Space.s8),
          DiffView(diff: plan, emptyNote: 'The plan is unchanged.'),
        ],
        if (plan.isNotEmpty && spec.isNotEmpty)
          const SizedBox(height: Space.s16),
        if (spec.isNotEmpty) ...[
          const Label('Spec'),
          const SizedBox(height: Space.s8),
          DiffView(diff: spec, emptyNote: 'The specification is unchanged.'),
        ],
      ],
    );
  }
}

/// The routing and the strategy a person chose for an authorization.
typedef PlanChangeChoice = ({String routing, String strategy});

/// The sheet an authorization is decided in (plan change review plan, task 3):
/// the change again, the two choices, and each choice's one sentence.
///
/// It answers what the person chose, or null when they closed it without
/// authorizing.
Future<PlanChangeChoice?> showPlanChangeSheet(
  BuildContext context,
  PlanChangeView change,
) => Sheet.show<PlanChangeChoice>(
  context,
  Sheet(
    title: 'Authorize the plan change',
    child: PlanChangeSheet(change: change),
  ),
);

/// The body of the authorization sheet: the routing, the strategy, and what
/// each one does.
class PlanChangeSheet extends StatefulWidget {
  const PlanChangeSheet({super.key, required this.change});

  final PlanChangeView change;

  @override
  State<PlanChangeSheet> createState() => _PlanChangeSheetState();
}

class _PlanChangeSheetState extends State<PlanChangeSheet> {
  // Without an assessment there is no recommendation, so the sheet opens on the
  // routing and the strategy a person most often wants: amend the running
  // work, and let it reach a safe point (revision visibility D3).
  late String _routing = _recommended(
    widget.change.recommendedRouting,
    planChangeDefaultRouting,
  );
  late String _strategy = _recommended(
    widget.change.recommendedStrategy,
    planChangeDefaultStrategy,
  );

  /// What the assessment recommends, or [fallback] when it recommends nothing
  /// or recommended no choice at all.
  static String _recommended(String? recommended, String fallback) =>
      (recommended ?? '').trim().isEmpty ? fallback : recommended!;

  static const _routings = ['amend', 'follow_up'];
  static const _strategies = ['wait_safe', 'interrupt', 'hold'];

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(
          'The workers keep the revision they were started under until this '
          'one is activated.',
          style: e.small.tint(e.muted),
        ),
        const SizedBox(height: Space.s16),
        const Label('What happens to the change'),
        const SizedBox(height: Space.s8),
        for (final routing in _routings) ...[
          Btn(
            planRoutingLabel(routing),
            selected: _routing == routing,
            onTap: () => setState(() => _routing = routing),
          ),
          const SizedBox(height: Space.s4),
          Text(planRoutingSentence(routing), style: e.small.tint(e.muted)),
          const SizedBox(height: Space.s8),
        ],
        const SizedBox(height: Space.s8),
        const Label('When it applies'),
        const SizedBox(height: Space.s8),
        for (final strategy in _strategies) ...[
          Btn(
            planStrategyLabel(strategy),
            selected: _strategy == strategy,
            onTap: () => setState(() => _strategy = strategy),
          ),
          const SizedBox(height: Space.s4),
          Text(planStrategySentence(strategy), style: e.small.tint(e.muted)),
          const SizedBox(height: Space.s8),
        ],
        const SizedBox(height: Space.s8),
        Text(widget.change.assessmentWords, style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s16),
        Row(
          children: [
            Btn.primary(
              'Authorize',
              onTap: () =>
                  Navigator.of(context)
                      .pop((routing: _routing, strategy: _strategy)),
            ),
            const SizedBox(width: Space.s8),
            Btn('Cancel', onTap: () => Navigator.of(context).pop()),
          ],
        ),
      ],
    );
  }
}
