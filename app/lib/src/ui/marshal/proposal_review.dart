import '../../model/age.dart';
import '../../model/marshal_proposal.dart';
import '../../model/marshal_work.dart'
    show MarshalWorkCycle, MarshalWorkUnresolvedNeed;
import '../../model/place.dart';
import '../../model/queue_graph_layout.dart'
    show QueueGraphItem, layoutQueueGraph;
import '../factory/priority_control.dart' show PriorityPill;
import '../kit/kit.dart';

/// The review of one Factory proposal (supervisor design D2, D3, D4; plan
/// 06-proposals): its steps in prerequisite order, the edges between them,
/// their priority, the exclusions, whatever it needs from outside the set, and
/// why it cannot be approved as it stands.
///
/// Three things are kept apart here, deliberately and visibly:
///
/// - A step's details are not its approval. Opening a step ([_detail]) and
///   choosing it for approval ([_selected]) are two different controls, and
///   the graph's chain highlight is neither.
/// - Preview-only text is not a stored draft: the coordinator's own words
///   about work it has yet to submit are drawn as discussion material, with
///   no ids, no versions and no approval, and only recorded drafts are
///   approved.
/// - What the read said is not what the review approved. The reviewed set —
///   the exact ordered ids and the version each was read at — is captured
///   when the review opens, and a fresh read that no longer matches it
///   disables approval until the person reviews the refreshed set.
///
/// A pull request is evidence a step carries, never an action this layer
/// takes: the only thing the review asks for is the approval of its set, and
/// [onApprove] is what the shell opens the approval for.
class ProposalReview extends StatefulWidget {
  const ProposalReview({
    super.key,
    required this.proposal,
    this.preview,
    this.now,
    this.onApprove,
    this.onOpen,
    this.onBack,
  });

  /// The proposal resolved from the read: its steps, edges, priorities and
  /// blockers. A fresh read replaces it, and the review compares what it says
  /// against the set it was opened on.
  final MarshalProposal proposal;

  /// The coordinator's preview of work it has yet to submit, when it wrote
  /// one: discussion material, drawn apart from the stored drafts.
  final MarshalProposalPreview? preview;

  /// What a relative age is measured against.
  final DateTime? now;

  /// Confirms the reviewed set: the shell opens the approval for exactly
  /// these ids at these versions, and never for a wider one.
  final void Function(MarshalReviewedSet set)? onApprove;

  /// Opens one step's item, or a place its details name.
  final void Function(Place place)? onOpen;

  /// Returns to the list the review was opened from.
  final VoidCallback? onBack;

  @override
  State<ProposalReview> createState() => _ProposalReviewState();
}

class _ProposalReviewState extends State<ProposalReview> {
  /// The set this review was opened on: the exact ordered ids and the
  /// version each was read at. A fresh read is compared against it.
  late MarshalReviewedSet _reviewed;

  /// The ids the person chose to approve, from the reviewed set. It starts
  /// as every stored draft the review offered.
  late Set<String> _selected;

  /// What a fresh read no longer matches, in words. Non-empty disables
  /// approval until the person reviews the refreshed set.
  List<String> _changed = const [];

  /// The step whose details are open, or null for none. Opening a step never
  /// changes which steps are chosen for approval.
  String? _detail;

  /// The node whose chain the graph highlights: the graph's own selection,
  /// which is neither a step's details nor its approval.
  String? _chain;

  @override
  void initState() {
    super.initState();
    _reviewed = widget.proposal.reviewedSet;
    _selected = {..._reviewed.orderedIds};
  }

  @override
  void didUpdateWidget(ProposalReview old) {
    super.didUpdateWidget(old);
    final fresh = widget.proposal.reviewedSet;
    final changed = fresh.sameAs(_reviewed)
        ? const <String>[]
        : _reviewed.differencesFrom(fresh);
    _changed = changed;
    if (changed.isNotEmpty) return;
    // The read reviews this same set again: a selection that names an id the
    // review no longer holds leaves it, so an approval never names more than
    // the read offered.
    _selected.removeWhere((id) => !_reviewed.contains(id));
  }

  /// The reviewed set the person chose: this review's exact order, at the
  /// versions it was opened on, narrowed to the ids it chose.
  MarshalReviewedSet get _chosen {
    final picked = [
      for (final id in _reviewed.orderedIds)
        if (_selected.contains(id)) id,
    ];
    return MarshalReviewedSet(
      host: _reviewed.host,
      instance: _reviewed.instance,
      projectId: _reviewed.projectId,
      projectRoot: _reviewed.projectRoot,
      orderedIds: List.unmodifiable(picked),
      versions: Map.unmodifiable({
        for (final id in picked) id: _reviewed.versionOf(id)!,
      }),
    );
  }

  /// Whether the approval is offered: a stored draft is chosen, nothing
  /// blocks the set, the read still reviews it and a handler is wired.
  bool get _canApprove =>
      widget.onApprove != null &&
      widget.proposal.canApprove &&
      _changed.isEmpty &&
      _selected.isNotEmpty;

  /// Reviews the refreshed set: the changed set is taken as the one to
  /// review, so approval is offered again for exactly what the read holds.
  void _reviewAgain() {
    final proposal = widget.proposal;
    setState(() {
      _reviewed = proposal.reviewedSet;
      _selected = {..._reviewed.orderedIds};
      _changed = const [];
    });
  }

  void _approve() {
    if (!_canApprove) return;
    widget.onApprove?.call(_chosen);
  }

  DateTime get _now => widget.now ?? DateTime.now();

  @override
  Widget build(BuildContext context) {
    final detail = _detail;
    final step = detail == null ? null : _stepOf(detail);
    if (step != null) return _stepDetail(context, step);
    return _review(context);
  }

  MarshalProposalStep? _stepOf(String id) {
    for (final step in widget.proposal.steps) {
      if (step.id == id) return step;
    }
    return null;
  }

  /// One step's own details, with Back: its state, version, position, its
  /// priority, the edges it holds inside the set and the needs that name no
  /// member of it. Opening it never chooses it for approval.
  Widget _stepDetail(BuildContext context, MarshalProposalStep step) {
    final e = Ember.of(context);
    final proposal = widget.proposal;
    final byId = {for (final s in proposal.steps) s.id: s};
    return ListView(
      padding: const EdgeInsets.all(Space.s12),
      children: [
        Align(
          alignment: Alignment.centerLeft,
          child: Btn(
            'Back',
            icon: Glyphs.chevron_left,
            onTap: () => setState(() => _detail = null),
          ),
        ),
        const SizedBox(height: Space.s12),
        Text(step.title, style: e.heading),
        if (step.priority.isNotable) ...[
          const SizedBox(height: Space.s8),
          Align(
            alignment: Alignment.centerLeft,
            child: PriorityPill(step.priority),
          ),
        ],
        const SizedBox(height: Space.s8),
        Text(
          '${step.heightWords(proposal)} · ${_stateWords(step)}',
          style: e.monoSmall.tint(e.muted),
        ),
        const SizedBox(height: Space.s12),
        Rows([
          RowItem(
            name: 'Item',
            description: 'Its id on ${proposal.host}',
            value: step.id,
          ),
          RowItem(
            name: 'State',
            description: 'What the read recorded',
            value: _stateWords(step),
          ),
          RowItem(
            name: 'Version',
            description: step.recorded
                ? 'The version the review read'
                : 'No record of this item was read',
            value: step.recorded ? '${step.version}' : 'Not read',
          ),
          RowItem(
            name: 'Position',
            description: 'Its place in the submission',
            value: step.position > 0 ? '${step.position}' : null,
          ),
          RowItem(
            name: 'Priority',
            description: step.priority.tooltip(),
            value: step.priority.effective.label,
          ),
        ]),
        const SizedBox(height: Space.s16),
        Label('Needs in this set', count: step.needs.length),
        const SizedBox(height: Space.s8),
        if (step.needs.isEmpty)
          Text('Nothing in this set is needed.', style: e.small.tint(e.muted))
        else
          Rows([
            for (final need in step.needs)
              RowItem(
                name: byId[need]?.title ?? need,
                description: 'This step needs it first',
                onTap: () => setState(() => _detail = need),
              ),
          ]),
        const SizedBox(height: Space.s16),
        Label('Needed by', count: _dependentsOf(proposal, step.id).length),
        const SizedBox(height: Space.s8),
        if (_dependentsOf(proposal, step.id).isEmpty)
          Text('Nothing in this set needs it.', style: e.small.tint(e.muted))
        else
          Rows([
            for (final dependent in _dependentsOf(proposal, step.id))
              RowItem(
                name: byId[dependent]?.title ?? dependent,
                description: 'It is needed first',
                onTap: () => setState(() => _detail = dependent),
              ),
          ]),
        if (step.externalNeeds.isNotEmpty) ...[
          const SizedBox(height: Space.s16),
          Label('Needs outside this set', count: step.externalNeeds.length),
          const SizedBox(height: Space.s8),
          for (final need in step.externalNeeds)
            Text(
              'It needs $need, which is not in this set.',
              style: e.small.tint(e.muted),
            ),
        ],
        if (step.notAlongside.isNotEmpty) ...[
          const SizedBox(height: Space.s16),
          Label('Not alongside', count: step.notAlongside.length),
          const SizedBox(height: Space.s8),
          for (final other in step.notAlongside)
            Text(
              'It may not run alongside ${byId[other]?.title ?? other}.',
              style: e.small.tint(e.muted),
            ),
        ],
        const SizedBox(height: Space.s16),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            Btn(
              'Open on the Floor',
              onTap: widget.onOpen == null
                  ? null
                  : () => widget.onOpen!(
                      Place.floorWithItem(proposal.host, step.id),
                    ),
            ),
          ],
        ),
      ],
    );
  }

  /// The review: its steps and edges, the blockers, the preview material,
  /// the exclusions and external needs, and the one action it offers.
  Widget _review(BuildContext context) {
    final e = Ember.of(context);
    final proposal = widget.proposal;
    final preview = widget.preview;
    final previewText = preview?.text ?? proposal.preview;
    final blocked = proposal.blockers;
    final chosen = _selected.isEmpty ? 0 : _selected.length;
    return ListView(
      padding: const EdgeInsets.all(Space.s12),
      children: [
        if (widget.onBack != null) ...[
          Align(
            alignment: Alignment.centerLeft,
            child: Btn('Back', icon: Glyphs.chevron_left, onTap: widget.onBack),
          ),
          const SizedBox(height: Space.s12),
        ],
        Text(proposal.title, style: e.heading),
        const SizedBox(height: Space.s8),
        Text(
          [
            proposal.host,
            if (proposal.project.isNotEmpty) proposal.project,
            proposal.submissionId,
          ].join(' · '),
          style: e.monoSmall.tint(e.muted),
        ),
        const SizedBox(height: Space.s8),
        Text(_summary(proposal), style: e.small.tint(e.muted)),
        if (proposal.observedAt != null) ...[
          const SizedBox(height: Space.s4),
          Text(
            'Read ${relativeAge(proposal.observedAt!, _now)} ago',
            style: e.small.tint(e.muted),
          ),
        ],
        for (final line in [
          for (final blocker in blocked) blocker.words,
          if (_changed.isNotEmpty)
            'The set changed since you opened this review: '
                '${_changed.join('; ')}.',
        ]) ...[
          const SizedBox(height: Space.s8),
          Box(
            tone: BoxTone.failing,
            child: Text(line, style: e.small.tint(e.err)),
          ),
        ],
        if (previewText.trim().isNotEmpty) ...[
          const SizedBox(height: Space.s16),
          Label('Preview only'),
          const SizedBox(height: Space.s8),
          Box(
            tone: BoxTone.plain,
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              mainAxisSize: MainAxisSize.min,
              children: [
                Text(previewText, style: e.body),
                const SizedBox(height: Space.s8),
                Text(
                  preview != null && preview.note.trim().isNotEmpty
                      ? preview.note
                      : 'The coordinator has not submitted these plans as '
                            'drafts, so this is discussion material: nothing '
                            'here can be approved.',
                  style: e.small.tint(e.muted),
                ),
              ],
            ),
          ),
        ],
        const SizedBox(height: Space.s16),
        Label('Steps', count: proposal.steps.length),
        const SizedBox(height: Space.s8),
        if (proposal.steps.isEmpty)
          Text(
            'This submission has no member in the read.',
            style: e.small.tint(e.muted),
          )
        else
          _graph(context, proposal),
        const SizedBox(height: Space.s16),
        if (proposal.steps.isNotEmpty)
          Box.flush(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              mainAxisSize: MainAxisSize.min,
              children: [
                for (final (index, step) in proposal.steps.indexed)
                  _stepRow(context, step, index),
              ],
            ),
          ),
        if (proposal.exclusionWords.isNotEmpty) ...[
          const SizedBox(height: Space.s16),
          Label('Exclusions', count: proposal.exclusionWords.length),
          const SizedBox(height: Space.s8),
          for (final words in proposal.exclusionWords)
            Padding(
              padding: const EdgeInsets.only(bottom: Space.s4),
              child: Text(words, style: e.small.tint(e.muted)),
            ),
        ],
        if (proposal.externalNeeds.isNotEmpty) ...[
          const SizedBox(height: Space.s16),
          Label('External needs', count: proposal.externalNeeds.length),
          const SizedBox(height: Space.s8),
          for (final need in proposal.externalNeeds)
            Padding(
              padding: const EdgeInsets.only(bottom: Space.s4),
              child: Text(
                _externalWords(proposal, need),
                style: e.small.tint(e.muted),
              ),
            ),
        ],
        if (proposal.cycles.isNotEmpty) ...[
          const SizedBox(height: Space.s16),
          Label('Cycles', count: proposal.cycles.length),
          const SizedBox(height: Space.s8),
          for (final cycle in proposal.cycles)
            Padding(
              padding: const EdgeInsets.only(bottom: Space.s4),
              child: Text(_cycleWords(cycle), style: e.small.tint(e.muted)),
            ),
        ],
        const SizedBox(height: Space.s16),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            if (_changed.isNotEmpty)
              Btn.primary('Review the refreshed set', onTap: _reviewAgain),
            if (_changed.isEmpty)
              Btn.primary(
                chosen == 0
                    ? 'Approve the reviewed drafts'
                    : 'Approve the $chosen reviewed '
                          '${chosen == 1 ? 'draft' : 'drafts'}',
                onTap: _canApprove ? _approve : null,
              ),
            Btn(
              _selected.length == _reviewed.count
                  ? 'Clear the selection'
                  : 'Choose all ${_reviewed.count}',
              onTap: () => setState(() {
                if (_selected.length == _reviewed.count) {
                  _selected = {};
                } else {
                  _selected = {..._reviewed.orderedIds};
                }
              }),
            ),
          ],
        ),
        if (_changed.isEmpty && !_canApprove) ...[
          const SizedBox(height: Space.s8),
          Text(
            chosen == 0
                ? 'Choose at least one draft to approve.'
                : 'Approval is not offered for this set.',
            style: e.small.tint(e.muted),
          ),
        ],
      ],
    );
  }

  /// One step in the list under the graph: its state, version and edges in
  /// words, with the two controls kept apart — **Select** chooses it for
  /// approval, and **Details** opens it. Neither is the other, and neither is
  /// the graph's chain highlight.
  Widget _stepRow(BuildContext context, MarshalProposalStep step, int index) {
    final e = Ember.of(context);
    final byId = {for (final s in widget.proposal.steps) s.id: s};
    final chosen = step.draft && _selected.contains(step.id);
    final edges = [
      if (step.needs.isNotEmpty)
        'needs ${step.needs.map((id) => byId[id]?.title ?? id).join(', ')}',
      if (step.notAlongside.isNotEmpty)
        'not alongside '
            '${step.notAlongside.map((id) => byId[id]?.title ?? id).join(', ')}',
      if (step.externalNeeds.isNotEmpty)
        'needs outside this set: ${step.externalNeeds.join(', ')}',
    ];
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        if (index > 0) const Hairline(),
        Padding(
          padding: const EdgeInsets.symmetric(
            horizontal: Space.s12,
            vertical: Space.s8,
          ),
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              if (step.draft) ...[
                Btn(
                  chosen ? 'Selected' : 'Select',
                  icon: chosen ? Glyphs.checkmark : null,
                  onTap: () => setState(() {
                    if (!_selected.remove(step.id)) _selected.add(step.id);
                  }),
                ),
                const SizedBox(width: Space.s12),
              ],
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Text(
                      step.title,
                      maxLines: 2,
                      overflow: TextOverflow.ellipsis,
                      style: e.bodyStrong,
                    ),
                    const SizedBox(height: Space.s2),
                    Text(
                      [
                        _stateWords(step),
                        'version '
                            '${step.recorded ? step.version : 'not read'}',
                        if (edges.isNotEmpty)
                          edges.join(' · ')
                        else
                          'no edges in this set',
                      ].join(' · '),
                      style: e.small.tint(e.muted),
                    ),
                  ],
                ),
              ),
              const SizedBox(width: Space.s8),
              Btn('Details', onTap: () => setState(() => _detail = step.id)),
            ],
          ),
        ),
      ],
    );
  }

  /// The proposal's graph: a readable graph on a wide window, drawn as
  /// columns of steps, and the same steps as an ordered text list on a
  /// phone. Either way a graph control opens a step's details and never
  /// chooses it for approval.
  Widget _graph(BuildContext context, MarshalProposal proposal) {
    final e = Ember.of(context);
    final layout = layoutQueueGraph([
      for (final step in proposal.steps)
        QueueGraphItem(
          id: step.id,
          needs: step.needs,
          notAlongside: step.notAlongside,
        ),
    ]);
    final byId = {for (final step in proposal.steps) step.id: step};
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    Widget entry(String id) {
      final step = byId[id];
      if (step == null) return Text(id, style: e.small.tint(e.muted));
      return Btn(
        step.title,
        selected: _detail == step.id,
        onTap: () => setState(() => _detail = step.id),
      );
    }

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
          if (layout.isolated.isNotEmpty) ...[
            Padding(
              padding: const EdgeInsets.only(bottom: Space.s4),
              child: Text('No edges', style: e.caption.tint(e.muted)),
            ),
            Wrap(
              spacing: Space.s8,
              runSpacing: Space.s8,
              children: [for (final id in layout.isolated) entry(id)],
            ),
          ],
        ],
      );
    }

    return DagCanvas(
      nodes: [
        for (final column in layout.columns)
          for (final (index, id) in column.indexed)
            if (byId[id] case final step?)
              DagNodeData(
                id: id,
                badge: step.position > 0 ? '${step.position}' : id,
                title: step.title,
                status: _statusOf(step),
                layer: layout.layers[id] ?? 0,
                index: index,
                workerLabel: step.draft ? 'Not approved' : _stateWords(step),
                metricLabel: step.recorded ? 'v${step.version}' : 'not read',
                statusWord: _statusWords(step),
                chain: layout.chainOf(id).all,
                onOpen: () => setState(() => _detail = id),
              ),
        for (final id in layout.isolated)
          if (byId[id] case final step?)
            DagNodeData(
              id: id,
              badge: step.position > 0 ? '${step.position}' : id,
              title: step.title,
              status: _statusOf(step),
              layer: 0,
              index: 0,
              workerLabel: step.draft ? 'Not approved' : _stateWords(step),
              metricLabel: step.recorded ? 'v${step.version}' : 'not read',
              statusWord: _statusWords(step),
              chain: {id},
              onOpen: () => setState(() => _detail = id),
            ),
      ],
      edges: [
        for (final route in layout.routes)
          DagEdgeData(
            from: route.from,
            to: route.to,
            status: route.notAlongside ? Status.idle : Status.ready,
            tracks: route.tracks,
          ),
      ],
      gaps: layout.gaps,
      selected: _chain,
      onSelected: (id) => setState(() => _chain = id),
      empty: 'This submission has no member in the read',
      pick: 'Pick a step to see its chain',
    );
  }

  /// What one step's summary line says, with its priority once it is worth
  /// drawing.
  static String _summary(MarshalProposal proposal) {
    final steps = proposal.steps.length;
    final drafts = proposal.approvable.length;
    final approved = proposal.alreadyApproved.length;
    return [
      '$steps ${steps == 1 ? 'step' : 'steps'}',
      '$drafts waiting for approval',
      if (approved > 0) '$approved approved already',
    ].join(' · ');
  }

  /// One external need in words: which step needs it, once, and that it is
  /// not part of the set that is being approved.
  static String _externalWords(
    MarshalProposal proposal,
    MarshalWorkUnresolvedNeed need,
  ) {
    final title = _titleOf(proposal, need.itemId);
    return '$title needs ${need.needId}, which is not in this set.';
  }

  static String _cycleWords(MarshalWorkCycle cycle) =>
      '${cycle.items.join(' → ')}: each needs the next.';

  static String _titleOf(MarshalProposal proposal, String id) {
    for (final step in proposal.steps) {
      if (step.id == id) return step.title;
    }
    return id;
  }

  static List<String> _dependentsOf(MarshalProposal proposal, String id) => [
    for (final step in proposal.steps)
      if (step.needs.contains(id)) step.id,
  ];

  /// The state in words: a stored draft waits for the person, and an item
  /// that left the drafts says the state the read recorded rather than a
  /// claim that it runs.
  static String _stateWords(MarshalProposalStep step) {
    if (step.draft) return 'Draft';
    if (step.state.isEmpty) return 'Not a draft';
    return step.state;
  }

  static String _statusWords(MarshalProposalStep step) {
    if (step.draft) return 'Waiting for your approval';
    if (step.state.isEmpty) return 'Not a draft';
    return step.state;
  }

  static Status _statusOf(MarshalProposalStep step) {
    if (step.draft) return Status.needsYou;
    if (step.state == 'failed' || step.state == 'blocked') return Status.failed;
    return Status.idle;
  }
}

/// One step's own words in a detail header: its position, where it sits, and
/// whether the read held its record. Kept here so the detail and the list
/// word a step the same way.
extension _MarshalProposalStepWords on MarshalProposalStep {
  String heightWords(MarshalProposal proposal) =>
      position > 0 ? 'Position $position of ${proposal.steps.length}' : id;
}
