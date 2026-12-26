import 'dart:async';

import '../../model/factory_priority.dart';
import '../../model/fleet_store.dart' show describeFailure;
import '../../model/marshal_proposal.dart' show MarshalReviewedSet;
import '../../model/queue_model.dart' show ProgrammeStep, ProgrammeStepState;
import '../kit/kit.dart';
import 'priority_control.dart';
import 'reason_sheet.dart';

/// The approve-together sheet's discard action: a submission's drafts can be
/// thrown away together, with the same confirmation the item's own page gives
/// (factory-authoring 1 §4.3).
const discardTogetherLabel = 'Discard these drafts';

/// What that confirmation says sending it does.
const discardTogetherIntro =
    'Discard these drafts? They leave the Floor and the queue, and cannot be '
    'undone.';

/// Its reason field: a discard takes a note it does not need.
const discardTogetherReasonHint = 'Why (optional)';

/// The submission a draft belongs to (queue spec §5.4): the call that carried
/// the feature's plans, and the draft's place in it.
@immutable
class ApproveSubmission {
  const ApproveSubmission({
    required this.id,
    required this.title,
    required this.position,
    required this.size,
  });

  final String id;

  /// The submission's own title: what the group is shown under.
  final String title;

  /// The draft's place in the list, from 1.
  final int position;

  /// How many plans the submission carried, so a group missing one can say how
  /// many of them remain.
  final int size;
}

/// One draft the sheet can approve: its id, its title, the edges it holds in
/// words, and the submission it came from when it came from one.
@immutable
class ApproveDraft {
  const ApproveDraft({
    required this.id,
    required this.title,
    this.needs = const [],
    this.notAlongside = const [],
    this.submission,
    this.priority,
  });

  final String id;
  final String title;

  /// What the draft needs, by title, in the order the item lists them.
  final List<String> needs;

  /// What it may not run alongside, by title.
  final List<String> notAlongside;

  /// The submission it was submitted in, or null for a draft made alone.
  final ApproveSubmission? submission;

  /// The draft's derived priority, when the caller has it (factory queue
  /// priority D8). Null is drawn as normal: no chip.
  final PriorityInfo? priority;
}

/// Runs an "approve together" programme (spec §5.3) and answers one step per
/// order as it is decided: `QueueModel.approveTogether`.
typedef ProgrammeRunner = Stream<ProgrammeStep> Function(List<String> ids);

/// Shows the approve-together sheet, remade from [build] whenever [listenable]
/// changes.
///
/// The sheet is a route outside the screen that opened it, so it is given the
/// store the drafts come from and reads them again: a draft approved or
/// deleted somewhere else leaves the list while the person is looking at it,
/// instead of staying there to be approved against a bridge that no longer
/// has it. [ApproveTogetherSheet] is the sheet's body, so a test can pump it
/// without a route; its actions sit under the list, with the programme's
/// progress that they report to.
Future<void> showApproveTogetherSheet(
  BuildContext context, {
  required Listenable listenable,
  required ApproveTogetherSheet Function() build,
}) => Sheet.showLive<void>(
  context,
  listenable: listenable,
  build: (_) => Sheet(title: ApproveTogetherSheet.sheetTitle, child: build()),
);

/// Approves several drafts in one action (queue spec §5.3, §8): every draft
/// with a checkbox, the edges it holds, the way to change them, and what
/// happened to each order as the programme ran.
///
/// A submission's drafts are one group under its title, in the submission's
/// order. The sheet offers **Approve all** for every remaining unapproved draft
/// (and **Approve group** per submission when more than one group is shown). A
/// group that holds fewer drafts than the submission carried says how many of
/// them remain, because a draft deleted elsewhere is a fact the person needs.
///
/// The programme is the model's: it approves needs first, stops at the first
/// refusal and leaves the rest waiting, so a partial result says how many were
/// approved and offers the rest — which is the same programme again, replaying
/// what the bridge already stored.
class ApproveTogetherSheet extends StatefulWidget {
  const ApproveTogetherSheet({
    super.key,
    required this.drafts,
    required this.approve,
    this.onEditEdges,
    this.onDiscard,
    this.onSetSubmissionPriority,
    this.initialSubmission,
    this.state,
    this.stateDetail,
    this.staleAge,
    this.onRetry,
    this.reviewed,
    this.recheck,
    this.onRefresh,
  });

  /// The drafts, in the order the caller lists them.
  final List<ApproveDraft> drafts;

  /// Runs a programme over the ids it is given, in the order it decides.
  final ProgrammeRunner approve;

  /// Opens the edges sheet for one draft and answers the draft as it now is,
  /// or null when the sheet was closed without saving.
  final Future<ApproveDraft?> Function(String itemID)? onEditEdges;

  /// Discards the drafts the person chose, with the note they gave: the same
  /// all-or-nothing request the item's own page sends, over a whole submission
  /// (factory-authoring 1 §4.3). Null leaves the action off.
  final Future<void> Function(List<String> ids, String reason)? onDiscard;

  /// Moves a whole submission's unapproved drafts into a priority tier in one
  /// batch request (factory queue priority D5, D8). Answers the bridge's
  /// refusal in its own words, or null when every item moved. Null leaves the
  /// **Set priority** action off.
  final Future<String?> Function(
    List<String> itemIDs,
    FactoryPriority priority,
  )?
  onSetSubmissionPriority;

  /// The submission the sheet opens on: the group an ask names. Its drafts
  /// start selected.
  final String? initialSubmission;

  /// The drafts read's own state: loading, empty, stale, error, unavailable or
  /// unauthorized. Null draws the list.
  final StateKind? state;

  /// What the state says, in words.
  final String? stateDetail;

  /// How old the last read is, when it is stale.
  final String? staleAge;

  /// Reads the drafts again.
  final VoidCallback? onRetry;

  /// The exact set Marshal's proposal review approved, when the sheet is
  /// opened from it (plan 06-proposals task 2): the sheet then offers that
  /// set alone, in the review's order and at the versions it read.
  ///
  /// Null is the Floor's ordinary host-wide sheet, which this leaves
  /// unchanged.
  final MarshalReviewedSet? reviewed;

  /// Rechecks the reviewed set against the read before anything is sent, and
  /// answers what no longer matches in words — empty when it still matches.
  /// Null asks for no recheck.
  final Future<List<String>> Function()? recheck;

  /// Reads the work again, for a lost response that has to be reconciled
  /// before another approval is offered.
  final VoidCallback? onRefresh;

  /// The sheet's title, which `showApproveTogetherSheet` gives the frame it
  /// opens in.
  static const String sheetTitle = 'Approve drafts together';

  @override
  State<ApproveTogetherSheet> createState() => _ApproveTogetherSheetState();
}

class _ApproveTogetherSheetState extends State<ApproveTogetherSheet> {
  late List<ApproveDraft> _drafts = List.of(widget.drafts);
  final Set<String> _selected = {};

  /// Each order's step in the programme being run, by item id.
  final Map<String, ProgrammeStep> _steps = {};

  /// The ids the last programme ran, in the order it ran them: what "Approve
  /// the rest" starts again.
  List<String>? _ran;

  bool _running = false;

  /// Whether a recheck of the reviewed set is in flight: the sheet waits for
  /// its answer rather than sending an approval twice.
  bool _checking = false;

  /// Whether the last programme lost the bridge's answer, so nothing else is
  /// offered until the work is read again: a lost response leaves the item
  /// where only a fresh read can say.
  bool _lost = false;

  /// Whether a discard is in flight: the sheet is about to close, so its
  /// buttons wait for the bridge's answer rather than sending it twice.
  bool _discarding = false;
  String? _error;

  /// Each submission's priority refusal, by submission id, shown under its
  /// group in the bridge's own words (factory queue priority D8).
  final Map<String, String> _priorityErrors = {};
  final Set<String> _settingPriority = {};

  @override
  void initState() {
    super.initState();
    final reviewed = widget.reviewed;
    if (reviewed != null) {
      // The reviewed set is the whole of what this sheet offers: the drafts
      // the review read, in its order, and every stored draft among them
      // starts selected.
      final byId = {for (final draft in _drafts) draft.id: draft};
      _drafts = [for (final id in reviewed.orderedIds) ?byId[id]];
      for (final id in reviewed.orderedIds) {
        if (_ids.contains(id)) _selected.add(id);
      }
      return;
    }
    _select(widget.initialSubmission);
  }

  @override
  void didUpdateWidget(ApproveTogetherSheet oldWidget) {
    super.didUpdateWidget(oldWidget);
    // The caller's list is the source of truth: a poll, or an approval the
    // sheet did not run, replaces what the rows show. A row the programme
    // approved stays with its step, though approving it took it out of the
    // drafts: that is the receipt of what the person asked for.
    if (!identical(oldWidget.drafts, widget.drafts)) {
      final reviewed = widget.reviewed;
      final fresh = {for (final draft in widget.drafts) draft.id: draft};
      final next = <ApproveDraft>[
        for (final held in _drafts)
          if (fresh.remove(held.id) case final draft?)
            draft
          else if (_isApproved(held.id))
            held,
        ...fresh.values,
      ];
      // A reviewed set is never widened by the caller's list: an id outside
      // it is not this sheet's to approve.
      _drafts = reviewed == null
          ? next
          : [
              for (final id in reviewed.orderedIds)
                for (final draft in next)
                  if (draft.id == id) draft,
            ];
      _selected.removeWhere((id) => !_ids.contains(id) || _isApproved(id));
      // A read that answered again is what reconciles a lost response: the
      // rows are the confirmed state once more.
      if (_lost) _lost = false;
    }
  }

  Set<String> get _ids => {for (final draft in _drafts) draft.id};

  /// The reviewed ids this read no longer holds: a set whose membership is
  /// not all here is not the set that was reviewed, so nothing is sent for
  /// it (plan 06-proposals task 2 steps 3 and 4).
  List<String> get _missing {
    final reviewed = widget.reviewed;
    if (reviewed == null) return const [];
    return [
      for (final id in reviewed.orderedIds)
        if (!_ids.contains(id)) id,
    ];
  }

  /// Whether nothing may be sent now: a programme in flight, a discard, a
  /// recheck of the reviewed set, a membership this read no longer holds, or
  /// a lost answer that has to be reconciled against a fresh read first.
  bool get _blocked =>
      _running || _discarding || _checking || _lost || _missing.isNotEmpty;

  /// Why nothing may be sent now, in words the button's tooltip shows. The
  /// work in flight comes first: while a check or a program runs, the first the
  /// person can act on is waiting, not rechecking the set (T5).
  String? get _blockedReason {
    if (_checking) return 'The set is being checked';
    if (_running) return 'An approval is under way';
    if (_discarding) return 'The drafts are being discarded';
    if (_missing.isNotEmpty) {
      return 'The reviewed set has changed; check it again first';
    }
    if (_lost) return 'Check the set again first';
    return null;
  }

  bool _isApproved(String id) =>
      _steps[id]?.state == ProgrammeStepState.approved;

  /// Selects one submission's drafts, which is how an ask opens the sheet.
  void _select(String? submissionID) {
    if (submissionID == null) return;
    for (final draft in _drafts) {
      if (draft.submission?.id == submissionID && !_isApproved(draft.id)) {
        _selected.add(draft.id);
      }
    }
  }

  /// The drafts grouped as the sheet shows them: each submission under its own
  /// title in position order, then the drafts made alone.
  List<_DraftGroup> get _groups {
    final bySubmission = <String, List<ApproveDraft>>{};
    final loose = <ApproveDraft>[];
    for (final draft in _drafts) {
      final submission = draft.submission;
      if (submission == null) {
        loose.add(draft);
        continue;
      }
      (bySubmission[submission.id] ??= []).add(draft);
    }
    final groups = [
      for (final drafts in bySubmission.values) _DraftGroup(drafts),
    ]..sort((a, b) => a.title.toLowerCase().compareTo(b.title.toLowerCase()));
    if (loose.isNotEmpty) groups.add(_DraftGroup(loose));
    return groups;
  }

  /// All unapproved draft ids in the order the sheet lists them.
  List<String> get _unapprovedInOrder => [
    for (final group in _groups)
      for (final draft in group.drafts)
        if (!_isApproved(draft.id)) draft.id,
  ];

  /// The drafts *Discard these drafts* would end: the selection, or the group
  /// the sheet was opened on when nothing is selected.
  ///
  /// It is deliberately not "every unapproved draft the sheet lists": the
  /// action belongs to one submission (factory-authoring 1 §4.3), and reaching
  /// across the other groups and the loose stack would end work the person was
  /// not looking at. A sheet opened on no group and holding no selection offers
  /// nothing to discard.
  List<String> get _discardTargets {
    final selected = _selectedInOrder;
    if (selected.isNotEmpty) return selected;
    final open = widget.initialSubmission;
    if (open == null) return const [];
    return [
      for (final draft in _drafts)
        if (draft.submission?.id == open && !_isApproved(draft.id)) draft.id,
    ];
  }

  /// The selected unapproved ids in the order the sheet lists them.
  List<String> get _selectedInOrder => [
    for (final group in _groups)
      for (final draft in group.drafts)
        if (_selected.contains(draft.id) && !_isApproved(draft.id)) draft.id,
  ];

  /// Asks why, then discards [ids] in one all-or-nothing request and closes the
  /// sheet: none of them is left to approve (factory-authoring 1 §4.3).
  ///
  /// The reason is optional, so the sheet's primary is never disabled and an
  /// empty note is sent as itself.
  Future<void> _discard(List<String> ids) async {
    if (_blocked || ids.isEmpty) return;
    final count = ids.length;
    final reason = await Sheet.show<String>(
      context,
      Sheet(
        title: count == 1 ? 'Discard this draft?' : 'Discard $count drafts?',
        child: ReasonSheet(
          intro: discardTogetherIntro,
          hint: discardTogetherReasonHint,
          primary: count == 1 ? 'Discard draft' : 'Discard $count drafts',
        ),
      ),
    );
    // null is the sheet being closed; '' is a discard the person gave no note
    // for, which is allowed.
    if (reason == null || !mounted) return;
    setState(() {
      _discarding = true;
      _error = null;
    });
    try {
      await widget.onDiscard?.call(ids, reason);
      if (!mounted) return;
      Navigator.of(context).maybePop();
    } catch (error) {
      // The refusal is the row's to show, in the bridge's own words, and the
      // drafts stay where they are so the person can act again.
      if (mounted) setState(() => _error = describeFailure(error));
    } finally {
      if (mounted) setState(() => _discarding = false);
    }
  }

  /// Moves a submission's unapproved drafts into [priority] in one batch
  /// request, keeping any refusal beside the group it was asked for.
  Future<void> _setPriority(
    String submissionID,
    List<String> ids,
    FactoryPriority priority,
  ) async {
    final set = widget.onSetSubmissionPriority;
    if (set == null ||
        ids.isEmpty ||
        _blocked ||
        _settingPriority.contains(submissionID)) {
      return;
    }
    setState(() {
      _settingPriority.add(submissionID);
      _priorityErrors.remove(submissionID);
    });
    String? failure;
    try {
      failure = await set(ids, priority);
    } catch (error) {
      failure = describeFailure(error);
    }
    if (!mounted) return;
    setState(() {
      _settingPriority.remove(submissionID);
      if (failure == null || failure.trim().isEmpty) {
        _priorityErrors.remove(submissionID);
      } else {
        _priorityErrors[submissionID] = failure;
      }
    });
  }

  /// Runs the programme: one step per order as the bridge decides it.
  ///
  /// A reviewed set is rechecked before anything is sent (plan 06-proposals
  /// task 2 steps 3 and 4): membership, versions and freshness are read
  /// again, and a set that no longer matches is refused with the review left
  /// behind this sheet to refresh. Nothing is sent on a refusal.
  ///
  /// A lost answer is never retried blind: the person reads the work again
  /// before another approval is offered, because only that read can say which
  /// commands the bridge stored.
  Future<void> _run(List<String> ids) async {
    if (_running || _checking || _discarding || _lost || ids.isEmpty) return;
    final plan = List.of(ids);
    final reviewed = widget.reviewed;
    if (reviewed != null) {
      setState(() {
        _checking = true;
        _error = null;
      });
      List<String> changes;
      try {
        changes = await (widget.recheck?.call() ?? Future.value(const []));
      } catch (error) {
        changes = [describeFailure(error)];
      }
      if (!mounted) return;
      setState(() => _checking = false);
      if (changes.isNotEmpty) {
        setState(() {
          _error =
              'The set changed since you reviewed it: ${changes.join('; ')}. '
              'Close this and review the refreshed set.';
        });
        // The review behind this sheet reads the work again too, so what the
        // person reads next is the refreshed set (plan 06-proposals task 2
        // step 4).
        widget.onRefresh?.call();
        return;
      }
      // The reviewed set is the only set this programme sends: an id outside
      // it is never approved from here.
      plan.removeWhere((id) => !reviewed.contains(id));
      if (plan.isEmpty) return;
    }
    setState(() {
      _running = true;
      _ran = plan;
      _error = null;
      _steps.removeWhere(
        (_, step) => step.state != ProgrammeStepState.approved,
      );
      for (final id in plan) {
        if (!_isApproved(id)) {
          _steps[id] = ProgrammeStep(
            itemID: id,
            state: ProgrammeStepState.waiting,
          );
        }
      }
    });
    try {
      await for (final step in widget.approve(plan)) {
        if (!mounted) return;
        setState(() {
          _steps[step.itemID] = step;
          if (step.state == ProgrammeStepState.approved) {
            _selected.remove(step.itemID);
          }
        });
      }
      if (!mounted) return;
      final hasRefused = plan.any(
        (id) => _steps[id]?.state == ProgrammeStepState.refused,
      );
      final hasWaiting = plan.any(
        (id) => _steps[id]?.state == ProgrammeStepState.waiting,
      );
      if (!hasRefused && hasWaiting) {
        setState(() {
          _steps.removeWhere(
            (id, step) =>
                plan.contains(id) && step.state == ProgrammeStepState.waiting,
          );
          _error = 'Approval did not finish for all selected drafts.';
        });
      }
    } catch (error) {
      if (mounted) {
        setState(() {
          _steps.removeWhere(
            (_, step) => step.state == ProgrammeStepState.waiting,
          );
          if (reviewed == null) {
            // The Floor's own sheet keeps the retry it has always offered:
            // a person starts the remainder again and reads what the bridge
            // says.
            _error = describeFailure(error);
          } else {
            // A reviewed set's answer was lost, so nothing says which of the
            // commands the bridge stored against the versions that were
            // reviewed: the sheet offers no further approval until the work
            // is read again, and asks for that read.
            _lost = true;
            _error =
                'The answer was lost: ${describeFailure(error)} Read the '
                'work again before approving anything else.';
          }
        });
        if (reviewed != null) widget.onRefresh?.call();
      }
    } finally {
      if (mounted) setState(() => _running = false);
    }
  }

  Future<void> _editEdges(ApproveDraft draft) async {
    final edit = widget.onEditEdges;
    if (edit == null || _blocked) return;
    final changed = await edit(draft.id);
    if (!mounted || changed == null) return;
    setState(() {
      _drafts = [
        for (final held in _drafts)
          if (held.id == changed.id) changed else held,
      ];
    });
  }

  @override
  Widget build(BuildContext context) => _body(context);

  Widget _body(BuildContext context) {
    final e = Ember.of(context);
    final state = widget.state;
    if (state != null && state != StateKind.stale) {
      return switch (state) {
        StateKind.loading => const StateMessage.loading(lines: 4),
        StateKind.empty => StateMessage.empty(
          message: widget.stateDetail ?? 'No drafts are waiting for approval.',
          action: StateAction(
            'Close',
            onTap: () => Navigator.of(context).maybePop(),
          ),
        ),
        StateKind.error => StateMessage.error(
          message: widget.stateDetail ?? 'The drafts could not be read.',
          retry: StateAction('Try again', onTap: widget.onRetry ?? () {}),
        ),
        StateKind.unavailable => StateMessage.unavailable(
          host: widget.stateDetail ?? 'This host',
          lastSeen: widget.staleAge,
          action: widget.onRetry == null
              ? null
              : StateAction('Try again', onTap: widget.onRetry!),
        ),
        StateKind.unauthorized => StateMessage.unauthorized(
          host: widget.stateDetail,
        ),
        StateKind.planned => const StateMessage.planned(
          name: 'Approve drafts together',
          note: 'Not built yet.',
        ),
        // Handled above: the drafts are drawn, marked with how old they are.
        StateKind.stale => const SizedBox.shrink(),
      };
    }
    if (_drafts.isEmpty) {
      return StateMessage.empty(
        message: widget.stateDetail ?? 'No drafts are waiting for approval.',
        action: StateAction(
          'Close',
          onTap: () => Navigator.of(context).maybePop(),
        ),
      );
    }
    final groups = _groups;
    final selected = _selectedInOrder;
    final unapproved = _unapprovedInOrder;
    final result = _result(context);
    final error = _error;
    final reviewed = widget.reviewed;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Text(
          'Each work item is approved in the order its needs require. A refusal '
          'stops the rest, and you can start them again.',
          style: e.small.tint(e.muted),
        ),
        if (reviewed != null) ...[
          const SizedBox(height: Space.s8),
          // The exact set this sheet sends: its count, its host and its
          // project, in the words the review itself used.
          Text(
            'Sending exactly the set you reviewed: ${reviewed.words}.',
            style: e.small.tint(e.muted),
          ),
          if (_missing.isNotEmpty) ...[
            const SizedBox(height: Space.s8),
            Box(
              tone: BoxTone.failing,
              child: Text(
                'This read no longer holds ${_missing.join(', ')}, so this is '
                'not the set you reviewed. Close this and review it again.',
                style: e.small.tint(e.err),
              ),
            ),
          ],
        ],
        if (state == StateKind.stale) ...[
          const SizedBox(height: Space.s8),
          StateMessage.stale(
            age: widget.staleAge ?? '1m',
            detail: widget.stateDetail,
          ),
        ],
        if (result != null) ...[const SizedBox(height: Space.s12), result],
        if (error != null) ...[
          const SizedBox(height: Space.s8),
          Box(
            tone: BoxTone.failing,
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Padding(
                  padding: const EdgeInsets.only(top: Space.s2),
                  child: Icon(
                    Glyphs.xmark_circle_fill,
                    size: Sizes.iconInline,
                    color: e.err,
                  ),
                ),
                const SizedBox(width: Space.s8),
                Expanded(child: Text(error, style: e.small.tint(e.err))),
              ],
            ),
          ),
        ],
        for (final group in groups) ...[
          const SizedBox(height: Space.s16),
          _group(context, group, multiGroup: groups.length > 1),
        ],
        const SizedBox(height: Space.s16),
        // The sheet's actions sit with the programme's progress they report
        // to: a run in flight is acknowledged at once, already-approved drafts
        // are excluded, and a partial result keeps the sheet open on the rows
        // it decided.
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            Btn.primary(
              _checking
                  ? 'Checking the set…'
                  : (_running
                        ? 'Approving…'
                        : (selected.isEmpty
                              ? 'Approve the selected'
                              : 'Approve the ${selected.length} selected')),
              onTap: _blocked || selected.isEmpty ? null : () => _run(selected),
              // While checking or approving the label names what is under way
              // ("Checking the set…", "Approving…"), so it needs no reason;
              // under a discard the label does not, and every blocked state
              // else says why (T4, T5).
              reason: selected.isEmpty && !_blocked
                  ? 'Choose at least one draft'
                  : _checking || _running
                  ? null
                  : _blockedReason,
            ),
            // The Floor's whole-list action is a host-wide set; a reviewed
            // set names its own count and host instead, so the button never
            // promises more than the person reviewed.
            Btn(
              reviewed == null
                  ? 'Approve all'
                  : 'Approve all ${reviewed.count} reviewed',
              onTap: _blocked || unapproved.isEmpty
                  ? null
                  : () => _run(unapproved),
              // This label never names the work under way, so it keeps its
              // reason in every blocked state (T4, T5).
              reason: unapproved.isEmpty && !_blocked
                  ? 'Nothing is left to approve'
                  : _blockedReason,
            ),
            if (widget.onDiscard != null)
              // The same drafts the approve buttons act on, thrown away
              // instead: a submission that went wrong together goes together
              // (factory-authoring 1 §4.3).
              Btn(
                _discarding ? 'Discarding…' : discardTogetherLabel,
                onTap: _blocked || _discardTargets.isEmpty
                    ? null
                    : () => _discard(_discardTargets),
                reason: _discarding
                    ? null
                    : _blockedReason ??
                          (_discardTargets.isEmpty
                              ? 'There is nothing to discard'
                              : null),
              ),
            Btn(
              'Close',
              onTap: _running || _discarding
                  ? null
                  : () => Navigator.of(context).maybePop(),
              reason: _running
                  ? 'An approval is under way'
                  : _discarding
                  ? 'The drafts are being discarded'
                  : null,
            ),
          ],
        ),
      ],
    );
  }

  /// What a finished or interrupted programme says: how many were approved,
  /// why it stopped when refused, and the action that starts an interrupted
  /// programme again to continue.
  ///
  /// A refusal is what makes it partial (spec §5.3), even when it came first
  /// and nothing was approved: a programme that stopped at its first item is
  /// shown as partly approved — none of them yet — rather than as no result.
  Widget? _result(BuildContext context) {
    final e = Ember.of(context);
    final ran = _ran;
    if (_running || ran == null || ran.isEmpty) return null;
    final approved = [
      for (final id in ran)
        if (_steps[id]?.state == ProgrammeStepState.approved) id,
    ].length;
    final refusedStep = ran
        .map((id) => _steps[id])
        .whereType<ProgrammeStep>()
        .where((step) => step.state == ProgrammeStepState.refused)
        .firstOrNull;
    if (refusedStep != null) {
      final reason = refusedStep.failure?.trim();
      final detail = (reason == null || reason.isEmpty)
          ? 'Approval stopped: the bridge refused it.'
          : 'Approval stopped: $reason';
      final retryIds = [
        for (final id in ran)
          if (_ids.contains(id)) id,
      ];
      return Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        mainAxisSize: MainAxisSize.min,
        children: [
          Text(
            '$approved of ${ran.length} approved',
            style: e.bodyStrong.tint(approved > 0 ? e.ok : e.err),
          ),
          const SizedBox(height: Space.s4),
          Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Padding(
                padding: const EdgeInsets.only(top: Space.s2),
                child: Icon(
                  Glyphs.xmark_circle_fill,
                  size: Sizes.iconInline,
                  color: e.err,
                ),
              ),
              const SizedBox(width: Space.s4),
              Expanded(child: Text(detail, style: e.small.tint(e.err))),
            ],
          ),
          if (retryIds.any((id) => !_isApproved(id))) ...[
            const SizedBox(height: Space.s8),
            Btn(
              'Approve the rest',
              onTap: _blocked ? null : () => _run(retryIds),
              reason: _blockedReason,
            ),
          ],
        ],
      );
    }
    if (approved == 0) return null;
    return Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Padding(
          padding: const EdgeInsets.only(top: Space.s2),
          child: Icon(
            Glyphs.checkmark_circle_fill,
            size: Sizes.iconInline,
            color: e.ok,
          ),
        ),
        const SizedBox(width: Space.s8),
        Expanded(
          child: Text(
            '$approved of ${ran.length} approved',
            style: e.bodyStrong.tint(e.ok),
          ),
        ),
      ],
    );
  }

  /// One group: a submission's drafts under its title, or the drafts made
  /// alone. When more than one group is shown, a submission group offers
  /// **Approve group** over its remaining unapproved drafts in position order.
  Widget _group(
    BuildContext context,
    _DraftGroup group, {
    required bool multiGroup,
  }) {
    final e = Ember.of(context);
    final submission = group.submission;
    final missing = submission != null && group.drafts.length < submission.size;
    final groupUnapproved = [
      for (final draft in group.drafts)
        if (!_isApproved(draft.id)) draft.id,
    ];
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Label(
          submission == null ? 'Drafts' : submission.title,
          count: group.drafts.length,
        ),
        if (missing) ...[
          const SizedBox(height: Space.s2),
          Text(
            '${group.drafts.length} of ${submission.size} plans remain',
            style: e.small.tint(e.muted),
          ),
        ],
        const SizedBox(height: Space.s8),
        Box.flush(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              for (final (index, draft) in group.drafts.indexed) ...[
                if (index > 0) const Hairline(),
                _row(context, draft),
              ],
            ],
          ),
        ),
        if (submission != null) ...[
          const SizedBox(height: Space.s8),
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s8,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              if (widget.onSetSubmissionPriority != null)
                Tip(
                  message: 'Set the priority of this submission’s drafts',
                  child: Menu(
                    choices: [
                      for (final tier in FactoryPriority.values)
                        MenuChoice(
                          tier.label,
                          tier.explanation,
                          onSelect: () => _setPriority(
                            submission.id,
                            groupUnapproved,
                            tier,
                          ),
                        ),
                    ],
                    anchor: (context, toggle) => Btn(
                      'Set priority',
                      icon: Glyphs.chevron_down,
                      // The same guard every other action uses: a recheck in
                      // flight, a lost answer or a membership this read no
                      // longer holds sends nothing, priority included.
                      onTap:
                          _blocked ||
                              groupUnapproved.isEmpty ||
                              _settingPriority.contains(submission.id)
                          ? null
                          : toggle,
                    ),
                  ),
                ),
              if (multiGroup)
                Btn(
                  'Approve group',
                  onTap: _blocked || groupUnapproved.isEmpty
                      ? null
                      : () => _run(groupUnapproved),
                ),
            ],
          ),
          if (_priorityErrors[submission.id] case final failure?) ...[
            const SizedBox(height: Space.s8),
            Box(
              tone: BoxTone.failing,
              child: Text(failure, style: e.small.tint(e.err)),
            ),
          ],
        ],
      ],
    );
  }

  /// One draft: its checkbox, its title, the edges it holds in words, the way
  /// to change them, and the step the programme reached it at.
  ///
  /// The edges action and the step sit on their own line: at 390 with the text
  /// at twice its size a second button would leave the title no room.
  Widget _row(BuildContext context, ApproveDraft draft) {
    final e = Ember.of(context);
    final approved = _isApproved(draft.id);
    final chosen = !approved && _selected.contains(draft.id);
    final step = _steps[draft.id];
    final edges = _edgesWords(draft);
    final edit = widget.onEditEdges;
    return Padding(
      padding: const EdgeInsets.symmetric(
        horizontal: Space.s12,
        vertical: Space.s8,
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              if (!approved) ...[
                Btn(
                  chosen ? 'Selected' : 'Select',
                  icon: chosen ? Glyphs.checkmark : null,
                  onTap: _blocked
                      ? null
                      : () => setState(() {
                          if (!_selected.remove(draft.id)) {
                            _selected.add(draft.id);
                          }
                        }),
                ),
                const SizedBox(width: Space.s12),
              ],
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    CutText(
                      draft.title.trim().isEmpty ? draft.id : draft.title,
                      maxLines: 2,
                      style: e.bodyStrong,
                    ),
                    if (draft.priority case final priority?
                        when priority.isNotable) ...[
                      const SizedBox(height: Space.s4),
                      PriorityPill(priority),
                    ],
                    const SizedBox(height: Space.s2),
                    Text(edges, style: e.small.tint(e.muted)),
                  ],
                ),
              ),
            ],
          ),
          if (step != null || (edit != null && !approved)) ...[
            const SizedBox(height: Space.s4),
            Row(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Expanded(
                  child: step == null
                      ? const SizedBox.shrink()
                      : _step(context, step),
                ),
                if (edit != null && !approved) ...[
                  const SizedBox(width: Space.s8),
                  Btn(
                    'Edges',
                    onTap: _blocked ? null : () => _editEdges(draft),
                    reason: _blockedReason,
                  ),
                ],
              ],
            ),
          ],
        ],
      ),
    );
  }

  /// Where one order stands in the programme, in words and the status's own
  /// mark: waiting its turn, approved, or refused in the bridge's words.
  Widget _step(BuildContext context, ProgrammeStep step) {
    final e = Ember.of(context);
    final reason = step.failure?.trim();
    final (icon, ink, words) = switch (step.state) {
      ProgrammeStepState.waiting => (null, e.muted, 'Waiting its turn'),
      ProgrammeStepState.approved => (
        Glyphs.checkmark_circle_fill,
        e.ok,
        'Approved',
      ),
      ProgrammeStepState.refused => (
        Glyphs.xmark_circle_fill,
        e.err,
        (reason == null || reason.isEmpty)
            ? 'Refused: the bridge refused it'
            : 'Refused: $reason',
      ),
    };
    return Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        if (icon != null) ...[
          Padding(
            padding: const EdgeInsets.only(top: Space.s2),
            child: Icon(icon, size: Sizes.iconInline, color: ink),
          ),
          const SizedBox(width: Space.s4),
        ],
        Expanded(child: Text(words, style: e.small.tint(ink))),
      ],
    );
  }

  /// The edges a draft holds, in words: "Needs A, B · Not alongside C", or
  /// that it holds none.
  static String _edgesWords(ApproveDraft draft) {
    final parts = [
      if (draft.needs.isNotEmpty) 'Needs ${draft.needs.join(', ')}',
      if (draft.notAlongside.isNotEmpty)
        'Not alongside ${draft.notAlongside.join(', ')}',
    ];
    return parts.isEmpty ? 'No edges' : parts.join(' · ');
  }
}

/// The drafts the sheet shows as one block: a submission's, in its order, or
/// the drafts made alone.
class _DraftGroup {
  _DraftGroup(List<ApproveDraft> drafts) : drafts = List.of(drafts) {
    if (submission != null) {
      this.drafts.sort(
        (a, b) => a.submission!.position.compareTo(b.submission!.position),
      );
    }
  }

  final List<ApproveDraft> drafts;

  /// The submission every draft of the group came from, or null for the group
  /// of drafts made alone.
  ApproveSubmission? get submission =>
      drafts.isEmpty ? null : drafts.first.submission;

  /// What the group is shown under: the submission's title, or "Drafts".
  String get title => submission?.title ?? 'Drafts';
}
