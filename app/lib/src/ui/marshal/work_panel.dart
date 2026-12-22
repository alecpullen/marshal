import 'dart:async';

import '../../model/age.dart';
import '../../model/factory_priority.dart';
import '../../model/factory_store.dart';
import '../../model/marshal_model.dart' show MarshalAssignmentState;
import '../../model/marshal_proposal.dart';
import '../../model/marshal_supervisor.dart' show SupervisorAssignment;
import '../../model/marshal_work.dart';
import '../../model/place.dart';
import '../../model/queue_graph_layout.dart'
    show QueueGraphItem, layoutQueueGraph;
import '../../model/work_item_model.dart' show Stage;
import '../kit/kit.dart';
import 'proposal_review.dart';

/// The supervisor's Work view (supervisor design D2): this conversation's
/// owned assignments, observed links and verified submissions, drawn apart from
/// other Factory work in scope.
///
/// All, Ready and Waiting filter the displayed list only: what is selected
/// stays selected, and [MarshalWork.items] is never narrowed. An item's detail
/// holds it open through [FactoryStore.open] for as long as the detail is
/// shown, and releases it through the matching close; nothing else holds a
/// detail. A submission expands to its members, a need or unlock opens its
/// item, and the submission's graph is a readable graph on a wide window or an
/// ordered list on a narrow one.
class WorkPanel extends StatefulWidget {
  const WorkPanel({
    super.key,
    required this.work,
    required this.host,
    this.now,
    this.factory,
    this.onOpen,
    this.onDiscuss,
    this.onRetryAssignment,
    this.onRetry,
    this.initialItem,
    this.onApproveProposal,
    this.preview,
    this.canApprove,
    this.blockerDetail,
    this.workerDetail,
  });

  /// The one Work projection for the scope.
  final MarshalWork work;

  /// The host serving the conversation.
  final String host;

  /// What a relative age is measured against.
  final DateTime? now;

  /// The work items, for the priority and PR evidence of an item's detail.
  final FactoryStore? factory;

  /// Opens a place: an item's Floor link or an assignment's thread.
  final void Function(Place place)? onOpen;

  /// Opens Marshal about one work item (*Discuss with Marshal*).
  final void Function(MarshalWorkItem item)? onDiscuss;

  /// Retries one failed assignment by its own identity.
  final void Function(String assignmentId)? onRetryAssignment;

  /// Reads the work again, for the one action a limit offers.
  final VoidCallback? onRetry;

  /// The item whose detail opens first, or null for the list.
  final MarshalWorkItem? initialItem;

  /// Confirms one reviewed proposal: the shell opens the approval for
  /// exactly that set, and nothing wider. Null leaves approval off the
  /// review, which then names no action.
  final void Function(MarshalProposal proposal, MarshalReviewedSet set)?
  onApproveProposal;

  /// The coordinator's preview of work it has yet to submit, when it wrote
  /// one: discussion material, drawn apart from the stored drafts.
  final MarshalProposalPreview? preview;

  /// Whether the operator may approve work on [host] in one project, read
  /// again from the project's Marshal access when a review opens (design D4,
  /// plan 06-proposals task 1 step 9). Null leaves the bridge the
  /// authority: a build that wires no access read offers the approval rather
  /// than claiming a denial nobody read.
  final Future<bool> Function(String host, String projectRoot)? canApprove;

  /// One blocked item's detail, drawn inside this route when a caller
  /// supplies it (plan 08-conversation-cards task 2). Null leaves the
  /// item's own rows, so a default caller is unchanged.
  final Widget Function(BuildContext context, MarshalWorkItem item)?
  blockerDetail;

  /// One item's worker detail, drawn inside this route when a caller
  /// supplies it and the item names a worker. Null leaves the item's own
  /// rows, so a default caller is unchanged.
  final Widget Function(BuildContext context, MarshalWorkItem item)?
  workerDetail;

  @override
  State<WorkPanel> createState() => _WorkPanelState();
}

class _WorkPanelState extends State<WorkPanel> {
  /// The filter the list is drawn under: it narrows the displayed items
  /// alone, and never changes the selected detail or the projection.
  MarshalWorkFilter _filter = MarshalWorkFilter.all;

  /// The submissions whose members are expanded, by submission key.
  final _expanded = <String>{};

  /// The item whose detail is open, or null for the list.
  MarshalWorkItem? _selected;

  /// Whether the selected item is no longer in the projection that was last
  /// read: a fresh read that dropped it leaves the detail out of date, even
  /// when the projection itself reports no limit.
  bool _gone = false;

  /// The submission whose proposal review is open, by its key, or null for
  /// the list and the item's detail. One review at a time: a review holds
  /// nothing open in the factory, so it never competes with the one detail
  /// the panel holds.
  String? _reviewing;

  /// The item the factory is holding open, as its host alias and id: one hold
  /// at a time, always released by a matching close.
  (String, String)? _held;

  /// Whether the operator may approve the reviewed work, as the project's
  /// Marshal access read answered it for the open review (design D4, plan
  /// 06-proposals task 1 step 9). True until a read says no: a build that
  /// wires no access read leaves the bridge the authority.
  bool _canApprove = true;

  final _scroll = ScrollController();

  DateTime get _now => widget.now ?? DateTime.now();

  @override
  void initState() {
    super.initState();
    final initial = widget.initialItem;
    if (initial == null) return;
    _selected = initial;
    final alias = _aliasOf(initial);
    final factory = widget.factory;
    if (factory != null && alias.isNotEmpty && initial.id.isNotEmpty) {
      factory.open(alias, initial.id);
      _held = (alias, initial.id);
    }
  }

  @override
  void didUpdateWidget(WorkPanel old) {
    super.didUpdateWidget(old);
    final reviewing = _reviewing;
    if (reviewing != null) {
      final held = _submissionOfKey(widget.work, reviewing);
      // The submission and its verified membership are gone from the read, so
      // there is nothing left to review and the list is what shows.
      if (held == null || !held.verified) _reviewing = null;
    }
    final selected = _selected;
    if (selected == null) return;
    final current = _itemOfKey(
      widget.work,
      selected.instance,
      selected.id,
      selected.projectId,
    );
    // The item is still in the projection: the detail follows the fresh
    // record. One that is gone keeps what it showed, marked stale from here
    // on rather than by the projection's own limits alone.
    _gone = current == null;
    if (current != null && !identical(current, selected)) {
      _selected = current;
    }
  }

  /// One submission in the projection, by its key: owner, project and its own
  /// id. A bare id is not an identity, so the key is what finds it.
  MarshalSubmission? _submissionOfKey(MarshalWork work, String key) {
    for (final submission in work.submissions) {
      if (submission.key == key) return submission;
    }
    return null;
  }

  /// One submission resolved into the set this conversation reviews, from
  /// what the read already holds: its verified membership, the detail
  /// records the factory keeps for its items, and the read's own limits.
  ///
  /// A partial, limited or cached snapshot disables the approval, and so does
  /// a submission this conversation did not verify.
  MarshalProposal? _proposalOf(MarshalSubmission submission) {
    final work = widget.work;
    return resolveSubmissionProposal(
      work: work,
      submission: submission,
      store: widget.factory,
      host: widget.host,
      partial: work.partial || work.limited || work.cachedOnly,
      canApprove: _canApprove,
      preview: widget.preview?.text ?? '',
      now: _now,
    );
  }

  /// Opens the review of one submission's proposal: the one review at a
  /// time, over the list and any item's detail.
  ///
  /// The operator's permission to approve the work is read again here, from
  /// the project's Marshal access, so a grant revoked before the review opens
  /// disables its approval with the reason (plan 06-proposals task 1 step 9).
  void _openReview(MarshalSubmission submission) {
    _release();
    setState(() {
      _selected = null;
      _gone = false;
      _reviewing = submission.key;
      _canApprove = true;
    });
    unawaited(_readPermission(submission));
  }

  /// Reads whether the operator may approve work on the submission's host and
  /// project, and keeps the answer for the open review. A read that fails is
  /// not a denial: the bridge remains the authority.
  Future<void> _readPermission(MarshalSubmission submission) async {
    final read = widget.canApprove;
    if (read == null) return;
    final host = submission.host.trim().isEmpty
        ? widget.host
        : submission.host.trim();
    bool allowed;
    try {
      allowed = await read(host, submission.projectRoot);
    } catch (_) {
      return;
    }
    if (!mounted || _reviewing != submission.key) return;
    if (allowed == _canApprove) return;
    setState(() => _canApprove = allowed);
  }

  /// Returns from the review to the list.
  void _closeReview() {
    setState(() => _reviewing = null);
  }

  @override
  void dispose() {
    _release();
    _scroll.dispose();
    super.dispose();
  }

  String _aliasOf(MarshalWorkItem item) =>
      item.host.trim().isEmpty ? widget.host : item.host.trim();

  /// Opens one item's detail, holding only it through the factory. The last
  /// selection is released before the new one is opened, so no two items are
  /// held at once.
  void _openItem(MarshalWorkItem item) {
    final selected = _selected;
    if (selected != null &&
        selected.instance == item.instance &&
        selected.id == item.id) {
      return;
    }
    _release();
    final alias = _aliasOf(item);
    final factory = widget.factory;
    if (factory != null && alias.isNotEmpty && item.id.isNotEmpty) {
      factory.open(alias, item.id);
      _held = (alias, item.id);
    }
    setState(() {
      _selected = item;
      _gone = false;
    });
  }

  /// Releases the one held detail, with the matching close.
  void _release() {
    final held = _held;
    if (held == null) return;
    _held = null;
    widget.factory?.close(held.$1, held.$2);
  }

  /// Closes the detail and returns to the list, releasing its hold.
  void _back() {
    _release();
    setState(() {
      _selected = null;
      _gone = false;
    });
  }

  MarshalWorkItem? _itemOfKey(
    MarshalWork work,
    String instance,
    String id,
    String projectId,
  ) {
    for (final item in work.items) {
      if (item.instance != instance || item.id != id) continue;
      if (projectId.isNotEmpty && item.projectId != projectId) continue;
      return item;
    }
    return null;
  }

  /// One need or unlock edge's other item, or null when the projection
  /// holds no such item (a missing graph member).
  MarshalWorkItem? _edgeItem(MarshalWorkEdge edge, String otherId) =>
      _itemOfKey(widget.work, edge.instance, otherId, edge.projectId);

  /// The item's own priority and PR evidence, from its whole record when this
  /// build's factory holds it: the bridge's own fields, worded here.
  ({FactoryPriority priority, List<String> prs}) _evidenceOf(
    MarshalWorkItem item,
  ) {
    final factory = widget.factory;
    final alias = _aliasOf(item);
    final detail = factory == null || alias.isEmpty
        ? null
        : factory.byId(alias, item.id);
    final priority = FactoryPriority.parse(detail?.priority);
    final prs = <String>[];
    final records = detail?.pRs;
    if (records != null) {
      for (final pr in records) {
        prs.add('#${pr.number} ${pr.state}');
      }
    }
    return (priority: priority, prs: prs);
  }

  @override
  Widget build(BuildContext context) {
    final reviewing = _reviewing;
    if (reviewing != null) {
      final submission = _submissionOfKey(widget.work, reviewing);
      final proposal = submission == null ? null : _proposalOf(submission);
      // A submission the read no longer holds, or one this conversation did
      // not verify, has nothing to review: the list is what shows.
      if (proposal != null) {
        return ProposalReview(
          proposal: proposal,
          preview: widget.preview,
          now: _now,
          onBack: _closeReview,
          onOpen: widget.onOpen,
          onApprove: widget.onApproveProposal == null
              ? null
              : (set) => widget.onApproveProposal!(proposal, set),
        );
      }
    }
    final selected = _selected;
    if (selected != null) return _detailView(context, selected);
    return ListView(
      controller: _scroll,
      padding: const EdgeInsets.all(Space.s12),
      children: _list(context),
    );
  }

  List<Widget> _list(BuildContext context) {
    return [
      Wrap(
        spacing: Space.s8,
        runSpacing: Space.s8,
        children: [
          for (final (filter, label) in const [
            (MarshalWorkFilter.all, 'All'),
            (MarshalWorkFilter.ready, 'Ready'),
            (MarshalWorkFilter.waiting, 'Waiting'),
          ])
            Btn(
              label,
              selected: _filter == filter,
              onTap: () => setState(() => _filter = filter),
            ),
        ],
      ),
      ..._limits(context),
      const SizedBox(height: Space.s16),
      ..._owned(context),
      const SizedBox(height: Space.s16),
      ..._observed(context),
      const SizedBox(height: Space.s16),
      ..._other(context),
    ];
  }

  /// The source limits and a recovery control for the Work view. A cached
  /// answer says its age and never claims to be current, a revoked host is
  /// named with the daemon's own words, and nothing here says the work is
  /// complete while a need, a cycle or a limit is left out.
  List<Widget> _limits(BuildContext context) {
    final e = Ember.of(context);
    final work = widget.work;
    final lines = <String>[
      if (work.cachedOnly)
        'This work was last read and could not be refreshed, so it may be out '
            'of date.',
      if (work.readFailure != null)
        'The work could not be read: ${work.readFailure}',
      if (work.limited) 'This work covers less than the scope.',
      if (work.assignmentsFailure != null)
        'The handoff could not be read: ${work.assignmentsFailure}',
      if (work.assignmentsAt != null)
        'The handoff was last read '
            '${relativeAge(work.assignmentsAt!, _now)} ago',
      for (final entry in work.scope.unresolved)
        '${entry.host} · ${entry.projectId}: '
            '${entry.reason ?? 'Not in the readable projects'}',
      for (final need in work.unresolvedNeeds)
        '${need.itemId} needs ${need.needId}, which is not in this scope',
      for (final cycle in work.cycles) 'A cycle: ${cycle.items.join(' → ')}',
    ];
    if (lines.isEmpty) return const [];
    return [
      const SizedBox(height: Space.s12),
      for (final line in lines)
        Padding(
          padding: const EdgeInsets.only(bottom: Space.s4),
          child: Text(line, style: e.small.tint(e.muted)),
        ),
      if (widget.onRetry != null) ...[
        const SizedBox(height: Space.s4),
        Align(
          alignment: Alignment.centerLeft,
          child: Btn('Read again', onTap: widget.onRetry),
        ),
      ],
    ];
  }

  /// This conversation's own work: its assignments and the submissions
  /// verified as its own, drawn apart from every other Factory submission.
  List<Widget> _owned(BuildContext context) {
    final e = Ember.of(context);
    final work = widget.work;
    final assignments = work.ownedAssignments;
    final submissions = work.verifiedSubmissions;
    return [
      Label('Your work', count: assignments.length + submissions.length),
      const SizedBox(height: Space.s8),
      if (assignments.isEmpty && submissions.isEmpty)
        Padding(
          padding: const EdgeInsets.only(bottom: Space.s8),
          child: Text(
            'No work of this conversation is in scope yet.',
            style: e.small.tint(e.muted),
          ),
        )
      else ...[
        for (final held in assignments) _assignment(context, held),
        for (final submission in submissions) _submission(context, submission),
      ],
    ];
  }

  /// Assignments that link a thread that was already running: context, never
  /// work this conversation owns.
  List<Widget> _observed(BuildContext context) {
    final e = Ember.of(context);
    final links = widget.work.observedLinks;
    return [
      Label('Observed links', count: links.length),
      const SizedBox(height: Space.s8),
      if (links.isEmpty)
        Padding(
          padding: const EdgeInsets.only(bottom: Space.s8),
          child: Text(
            'No observed link is in scope.',
            style: e.small.tint(e.muted),
          ),
        )
      else
        for (final held in links) _assignment(context, held),
    ];
  }

  /// Other Factory work in scope: submissions that are not this
  /// conversation's own, and the single items no submission groups.
  List<Widget> _other(BuildContext context) {
    final e = Ember.of(context);
    final work = widget.work;
    final submissions = work.otherSubmissions;
    final singles = [
      for (final item in work.singleItems)
        if (item.passes(_filter)) item,
    ];
    return [
      Label('Other Factory work', count: submissions.length + singles.length),
      const SizedBox(height: Space.s8),
      if (submissions.isEmpty && singles.isEmpty)
        Padding(
          padding: const EdgeInsets.only(bottom: Space.s8),
          child: Text(
            'No other Factory work is in scope.',
            style: e.small.tint(e.muted),
          ),
        )
      else ...[
        for (final submission in submissions) _submission(context, submission),
        if (singles.isNotEmpty) ...[
          Rows([for (final item in singles) _itemRow(item)]),
          const SizedBox(height: Space.s8),
        ],
      ],
    ];
  }

  /// One assignment: its state, owner and host, its thread when the daemon
  /// named one, and the retry a failed one offers by its own identity.
  Widget _assignment(BuildContext context, SupervisorAssignment held) {
    final assignment = held.assignment;
    final alias = assignment.remote ? assignment.host.trim() : widget.host;
    final thread = assignment.threadId;
    final failed = assignment.state == MarshalAssignmentState.failed;
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s8),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Rows([
            RowItem(
              name: assignment.name,
              description: [
                _stateWords(assignment.state),
                held.observed ? 'observed link' : 'owned by this conversation',
                if (assignment.remote) 'on ${assignment.host.trim()}',
                if (assignment.recoveryWords != null) assignment.recoveryWords!,
              ].join(' · '),
              value: assignment.updatedAt == null
                  ? null
                  : relativeAge(assignment.updatedAt!, _now),
              onTap: thread == null || widget.onOpen == null
                  ? null
                  : () => widget.onOpen!(
                      Place(PlaceKind.thread, host: alias, id: thread),
                    ),
            ),
          ]),
          if (failed && widget.onRetryAssignment != null) ...[
            const SizedBox(height: Space.s4),
            Align(
              alignment: Alignment.centerLeft,
              child: Btn(
                'Retry ${assignment.name}',
                onTap: () => widget.onRetryAssignment!(assignment.id),
              ),
            ),
          ],
        ],
      ),
    );
  }

  /// One submission: its header expands its members without changing the
  /// selected detail, and the members shown are only those its filter allows.
  Widget _submission(BuildContext context, MarshalSubmission submission) {
    final e = Ember.of(context);
    final expanded = _expanded.contains(submission.key);
    final shown = [
      for (final member in submission.members)
        if (member.passes(_filter)) member,
    ];
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s8),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Rows([
            RowItem(
              name: submission.title.isEmpty ? submission.id : submission.title,
              description: [
                '${submission.countedSize} of ${submission.declaredSize} '
                    'items',
                submission.verified ? 'verified' : 'not verified',
                if (submission.incomplete) 'incomplete',
                if (submission.duplicatePositions.isNotEmpty)
                  'duplicate positions '
                      '${submission.duplicatePositions.join(', ')}',
                if (submission.unverifiedReason != null)
                  submission.unverifiedReason!,
              ].join(' · '),
              value: expanded ? 'Hide items' : 'Show items',
              onTap: () => setState(() {
                if (!_expanded.remove(submission.key)) {
                  _expanded.add(submission.key);
                }
              }),
            ),
          ]),
          if (submission.verified)
            if (_proposalOf(submission) case final proposal?
                when proposal.steps.isNotEmpty)
              Padding(
                padding: const EdgeInsets.only(top: Space.s4),
                child: Align(
                  alignment: Alignment.centerLeft,
                  child: Btn(
                    'Review the ${proposal.steps.length} '
                    '${proposal.steps.length == 1 ? 'step' : 'steps'}',
                    onTap: () => _openReview(submission),
                  ),
                ),
              ),
          if (expanded) ...[
            const SizedBox(height: Space.s8),
            if (shown.isEmpty)
              Padding(
                padding: const EdgeInsets.only(left: Space.s12),
                child: Text(
                  'No item of this submission matches this filter.',
                  style: e.small.tint(e.muted),
                ),
              )
            else
              Padding(
                padding: const EdgeInsets.only(left: Space.s12),
                child: Rows([for (final member in shown) _itemRow(member)]),
              ),
            if (submission.unresolvedNeeds.isNotEmpty)
              Padding(
                padding: const EdgeInsets.only(left: Space.s12, top: Space.s4),
                child: Text(
                  'Missing graph members: '
                  '${[for (final need in submission.unresolvedNeeds) '${need.itemId} needs ${need.needId}'].join(', ')}',
                  style: e.small.tint(e.muted),
                ),
              ),
            if (submission.cycles.isNotEmpty)
              Padding(
                padding: const EdgeInsets.only(left: Space.s12, top: Space.s4),
                child: Text(
                  'Cycles: '
                  '${[for (final cycle in submission.cycles) cycle.items.join(' → ')].join('; ')}',
                  style: e.small.tint(e.muted),
                ),
              ),
          ],
        ],
      ),
    );
  }

  /// One item row: its stage, priority, worker, host, completion and PR
  /// evidence, with the readiness or the wait that keeps it from running.
  RowItem _itemRow(MarshalWorkItem item) => RowItem(
    name: item.title,
    description: _itemWords(item),
    value: _itemValue(item),
    onTap: () => _openItem(item),
  );

  String _itemWords(MarshalWorkItem item) {
    final evidence = _evidenceOf(item);
    final priority = evidence.priority;
    final prs = evidence.prs;
    final worker = item.worker;
    return [
      _stageWords(item.stage),
      if (priority.isNotable) priority.label,
      if (worker != null) worker.role.isEmpty ? worker.agentId : worker.role,
      if (worker?.stale ?? false) 'stale worker',
      if (item.host.isNotEmpty) 'on ${item.host}',
      if (item.completed) 'completed',
      if (item.closedWithoutCompletion) 'closed without completion',
      if (item.blockers.isNotEmpty) 'blockers: ${item.blockers.join(', ')}',
      if (prs.isNotEmpty) 'PRs: ${prs.join(', ')}',
    ].join(' · ');
  }

  String _itemValue(MarshalWorkItem item) {
    if (item.completed) return 'Completed';
    if (item.closedWithoutCompletion) return 'Closed without completion';
    if (item.waiting != null) return 'Waiting on ${item.waiting}';
    final completion = item.completion;
    if (completion != null) return 'Completion ${completion.status}';
    return _readinessWords(item.readiness);
  }

  /// The detail of one item: its stage, priority, worker, host, completion
  /// and PR evidence, with its plan and progress. Needs and unlocks open
  /// their own items, missing graph members are named, the submission graph
  /// is readable or ordered, and Discuss and the Floor link are offered.
  Widget _detailView(BuildContext context, MarshalWorkItem item) {
    final e = Ember.of(context);
    final work = widget.work;
    final evidence = _evidenceOf(item);
    final priority = evidence.priority;
    final prs = evidence.prs;
    final worker = item.worker;
    final completion = item.completion;
    final stale =
        work.cachedOnly || work.limited || work.readFailure != null || _gone;
    final needs = work.needsOf(item.instance, item.id);
    final unlocks = work.dependentsOf(item.instance, item.id);
    final submission = item.submissionId.isEmpty
        ? null
        : work.submissionOf(
            item.instance,
            item.submissionId,
            projectId: item.projectId,
            projectRoot: item.projectRoot,
          );
    final alias = _aliasOf(item);
    return ListView(
      controller: _scroll,
      padding: const EdgeInsets.all(Space.s12),
      children: [
        Align(
          alignment: Alignment.centerLeft,
          child: Btn('Back', icon: Glyphs.chevron_left, onTap: _back),
        ),
        const SizedBox(height: Space.s12),
        Text(item.title, style: e.heading),
        const SizedBox(height: Space.s8),
        Text(item.state, style: e.monoSmall.tint(e.muted)),
        if (stale) ...[
          const SizedBox(height: Space.s8),
          Text(
            _gone
                ? 'This detail may be out of date: the item is no longer in the '
                      'work that was read.'
                : 'This detail may be out of date: the work was last read and '
                      'could not be refreshed.',
            style: e.small.tint(e.muted),
          ),
        ],
        const SizedBox(height: Space.s12),
        Rows([
          RowItem(
            name: 'Stage',
            description: 'Where the work stands',
            value: _stageWords(item.stage),
          ),
          RowItem(
            name: 'Priority',
            description: 'The item’s own tier',
            value: priority.label,
          ),
          RowItem(
            name: 'Worker',
            description: worker == null
                ? 'No worker is named'
                : [
                    worker.agentId,
                    if (worker.role.isNotEmpty) worker.role,
                    if (worker.parked) 'parked',
                    if (worker.stale) 'stale',
                  ].join(' · '),
            value: worker?.sessionId,
          ),
          RowItem(
            name: 'Host',
            description: 'The host the item was read under',
            value: item.host.isEmpty ? null : item.host,
          ),
          RowItem(
            name: 'Completion',
            description: completion == null
                ? 'No completion evidence'
                : [
                    completion.status,
                    if (completion.records.isNotEmpty)
                      '${completion.records.length} records',
                    if (completion.stopState != null) completion.stopState!,
                  ].join(' · '),
            value: item.completed ? 'Completed' : null,
          ),
          if (item.blockers.isNotEmpty)
            RowItem(
              name: 'Blockers',
              description: item.blockers.join(', '),
              value: '${item.blockers.length}',
            ),
          if (item.notAlongside.isNotEmpty)
            RowItem(
              name: 'Not alongside',
              description: item.notAlongside.join(', '),
              value: '${item.notAlongside.length}',
            ),
          if (prs.isNotEmpty)
            RowItem(
              name: 'Pull requests',
              description: 'Evidence from its pull requests',
              value: prs.join(', '),
            ),
          if (item.planHead.isNotEmpty)
            RowItem(
              name: 'Plan',
              description: item.planHead,
              value: item.planTasks.isEmpty
                  ? null
                  : '${item.planTasks.length} tasks',
            ),
          if (item.progress != null)
            RowItem(
              name: 'Progress',
              description: 'Plan tasks done',
              value: '${item.progress!.done ?? 0} of ${item.progress!.total}',
            ),
        ]),
        if (widget.blockerDetail != null && item.blockers.isNotEmpty) ...[
          const SizedBox(height: Space.s16),
          widget.blockerDetail!(context, item),
        ],
        if (widget.workerDetail != null && worker != null) ...[
          const SizedBox(height: Space.s16),
          widget.workerDetail!(context, item),
        ],
        const SizedBox(height: Space.s16),
        Label('Needs', count: item.needs.length),
        const SizedBox(height: Space.s8),
        if (needs.isEmpty)
          Text(
            'No prerequisite is named for this item.',
            style: e.small.tint(e.muted),
          )
        else
          Rows([for (final edge in needs) _edgeRow(edge, edge.from)]),
        const SizedBox(height: Space.s16),
        Label('Unlocks', count: item.neededBy.length),
        const SizedBox(height: Space.s8),
        if (unlocks.isEmpty)
          Text(
            'Nothing is unlocked by this item.',
            style: e.small.tint(e.muted),
          )
        else
          Rows([for (final edge in unlocks) _edgeRow(edge, edge.to)]),
        if (item.unresolvedNeeds.isNotEmpty) ...[
          const SizedBox(height: Space.s12),
          Text(
            'Missing graph members: ${item.unresolvedNeeds.join(', ')}',
            style: e.small.tint(e.muted),
          ),
        ],
        if (submission != null) ...[
          const SizedBox(height: Space.s16),
          Label('Submission graph', count: submission.members.length),
          const SizedBox(height: Space.s8),
          _graph(context, submission.members),
        ],
        const SizedBox(height: Space.s16),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            Btn(
              'Discuss with Marshal',
              onTap: widget.onDiscuss == null
                  ? null
                  : () => widget.onDiscuss!(item),
            ),
            Btn(
              'Open on the Floor',
              onTap: widget.onOpen == null
                  ? null
                  : () => widget.onOpen!(Place.floorWithItem(alias, item.id)),
            ),
          ],
        ),
      ],
    );
  }

  /// One need or unlock row: its own item when the projection holds it, and
  /// a noninteractive row naming the missing graph member when it does not.
  RowItem _edgeRow(MarshalWorkEdge edge, String otherId) {
    final other = _edgeItem(edge, otherId);
    if (other == null) {
      return RowItem(
        name: otherId,
        description: 'Not in this scope’s work (missing graph member)',
      );
    }
    return RowItem(
      name: other.title,
      description: [
        _stageWords(other.stage),
        _itemValue(other),
        if (other.completed) 'completed',
      ].join(' · '),
      onTap: () => _openItem(other),
    );
  }

  /// The submission's graph: a readable graph on a wide window, drawn as
  /// columns of steps, and an ordered list of the same steps on a narrow one.
  Widget _graph(BuildContext context, List<MarshalWorkItem> members) {
    final e = Ember.of(context);
    final byId = <String, MarshalWorkItem>{
      for (final member in members) member.id: member,
    };
    final layout = layoutQueueGraph([
      for (final member in members)
        QueueGraphItem(
          id: member.id,
          needs: member.needs,
          notAlongside: member.notAlongside,
        ),
    ]);
    Widget entry(String id) {
      final member = byId[id];
      if (member == null) {
        return Text(id, style: e.small.tint(e.muted));
      }
      return Btn(
        member.title,
        selected:
            _selected?.instance == member.instance &&
            _selected?.id == member.id,
        onTap: () => _openItem(member),
      );
    }

    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    final isolated = layout.isolated;
    if (narrow) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          for (var c = 0; c < layout.columns.length; c++) ...[
            Padding(
              padding: const EdgeInsets.only(bottom: Space.s4),
              child: Text('Step ${c + 1}', style: e.caption.tint(e.muted)),
            ),
            Wrap(
              spacing: Space.s8,
              runSpacing: Space.s8,
              children: [for (final id in layout.columns[c]) entry(id)],
            ),
            const SizedBox(height: Space.s8),
          ],
          if (isolated.isNotEmpty) ...[
            Padding(
              padding: const EdgeInsets.only(bottom: Space.s4),
              child: Text('No edges', style: e.caption.tint(e.muted)),
            ),
            Wrap(
              spacing: Space.s8,
              runSpacing: Space.s8,
              children: [for (final id in isolated) entry(id)],
            ),
          ],
        ],
      );
    }
    return Wrap(
      spacing: Space.s12,
      runSpacing: Space.s8,
      crossAxisAlignment: WrapCrossAlignment.start,
      children: [
        for (var c = 0; c < layout.columns.length; c++)
          Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Padding(
                padding: const EdgeInsets.only(bottom: Space.s4),
                child: Text('Step ${c + 1}', style: e.caption.tint(e.muted)),
              ),
              for (final id in layout.columns[c])
                Padding(
                  padding: const EdgeInsets.only(bottom: Space.s4),
                  child: entry(id),
                ),
            ],
          ),
        if (isolated.isNotEmpty)
          Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Padding(
                padding: const EdgeInsets.only(bottom: Space.s4),
                child: Text('No edges', style: e.caption.tint(e.muted)),
              ),
              for (final id in isolated)
                Padding(
                  padding: const EdgeInsets.only(bottom: Space.s4),
                  child: entry(id),
                ),
            ],
          ),
      ],
    );
  }

  static String _stageWords(Stage stage) => switch (stage) {
    Stage.plan => 'Plan',
    Stage.implement => 'Implement',
    Stage.checks => 'Checks',
    Stage.review => 'Review',
    Stage.ready => 'Ready',
  };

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
