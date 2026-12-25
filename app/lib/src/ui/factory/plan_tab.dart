import '../../model/fleet_store.dart' show describeFailure;
import '../../model/work_item_model.dart';
import '../kit/kit.dart';

/// The work item's Plan tab (F6 decision 6): its goal and scope, the settings
/// its approved revision froze, in words, and its documents.
///
/// The plan is the approved Markdown, drawn as Markdown, and the specification
/// is the approved bytes verbatim, so what is read here is what the workers
/// were given. "Propose a change" is
/// offered only when the host can take one; a host that passes none gets a
/// tab that reads and nothing that pretends to write.
class PlanTab extends StatefulWidget {
  const PlanTab({
    super.key,
    required this.item,
    this.onProposeChange,
    this.onOpenItem,
    this.onRefreshSources,
  });

  final WorkItemView item;

  /// Opens the revision sheet. Null leaves the action out.
  final VoidCallback? onProposeChange;

  /// Opens another work item's thread: what a need's row does.
  final void Function(String itemID)? onOpenItem;

  /// Re-reads the files this draft records, and answers the fields that moved
  /// (factory-authoring 4 D2). Null leaves no *Refresh* action — a host that
  /// wired none, and every item that is not a draft, gets a tab that reads.
  final Future<List<WorkItemSourceRefresh>> Function()? onRefreshSources;

  @override
  State<PlanTab> createState() => _PlanTabState();
}

class _PlanTabState extends State<PlanTab> {
  /// What the last refresh said, and whether one is running: the answer is a
  /// sentence under the source line rather than a silent redraw, so a person
  /// who pressed the button learns whether anything changed.
  String? _notice;
  bool _refreshing = false;

  Future<void> _refresh() async {
    final refresh = widget.onRefreshSources;
    if (refresh == null || _refreshing) return;
    setState(() => _refreshing = true);
    try {
      final moved = await refresh();
      if (!mounted) return;
      setState(() => _notice = refreshNoticeWords(moved));
    } catch (error) {
      if (!mounted) return;
      // A refusal is the bridge's own sentence: the draft is untouched, so the
      // action stays available and the person can fix what it names.
      setState(() => _notice = describeFailure(error));
    } finally {
      if (mounted) setState(() => _refreshing = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final item = widget.item;
    final e = Ember.of(context);
    final plan = item.plan.trim();
    final spec = item.spec.trim();
    // A refresh re-reads the files the draft records, so it is offered exactly
    // when there is one to re-read and the item is still a draft: an approved
    // item's text is the approved bytes, and re-reading it would rewrite what
    // the worker was given.
    final from = item.planFrom ?? item.specFrom;
    final canRefresh =
        widget.onRefreshSources != null &&
        from != null &&
        item.state == 'draft';
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Row(
          children: [
            const Expanded(child: Label('Plan')),
            if (canRefresh)
              Btn(
                'Refresh from ${from.ref}',
                icon: Glyphs.arrow_clockwise,
                onTap: _refreshing ? null : _refresh,
              ),
            if (canRefresh) const SizedBox(width: Space.s8),
            if (widget.onProposeChange != null)
              Btn(
                'Propose a change',
                icon: Glyphs.pencil,
                onTap: widget.onProposeChange,
              ),
          ],
        ),
        const SizedBox(height: Space.s6),
        // What the last refresh said it did (factory-authoring 4 D2).
        if (_notice case final notice?) ...[
          Notice(text: notice),
          const SizedBox(height: Space.s6),
        ],
        // Where the plan was read from, when it was read from the repository
        // rather than sent as text (factory-authoring 4 D2).
        if (item.planFrom case final from?) ...[
          Text(from.line, style: e.small.tint(e.muted)),
          const SizedBox(height: Space.s6),
        ],
        if (plan.isEmpty)
          Text('No plan text.', style: e.body.tint(e.muted))
        else
          Narration(text: plan, document: true),
        if (item.needs.isNotEmpty ||
            item.neededBy.isNotEmpty ||
            item.stack != null) ...[
          const SizedBox(height: Space.s12),
          _buildsOn(context),
        ],
        if (spec.isNotEmpty) ...[
          const SizedBox(height: Space.s12),
          const Label('Specification'),
          if (item.specFrom case final from?) ...[
            const SizedBox(height: Space.s6),
            Text(from.line, style: e.small.tint(e.muted)),
          ],
          const SizedBox(height: Space.s6),
          Text(spec, style: e.small),
        ],
        const SizedBox(height: Space.s12),
        const Label('Settings'),
        const SizedBox(height: Space.s6),
        Rows([
          for (final setting in item.settings)
            RowItem(
              name: setting.name,
              description: setting.description,
              value: setting.value,
            ),
        ]),
        if (item.proposals.isNotEmpty) ...[
          const SizedBox(height: Space.s12),
          Label('Proposed changes', count: item.proposals.length),
          const SizedBox(height: Space.s6),
          for (final proposal in item.proposals)
            Padding(
              padding: const EdgeInsets.only(bottom: Space.s6),
              child: Text(proposal, style: e.small),
            ),
        ],
      ],
    );
  }

  /// What this item builds on, what needs it, and where its stack stands
  /// (factory-queue decision 1).
  ///
  /// Each need is a row that opens it, with its own state in words — ready,
  /// merged, waiting or failed — because an item that waits on another says
  /// which one and why. The stack line beneath is the bridge's own word for
  /// the base: what the item stands on, that it is being restacked, or what it
  /// waits for.
  Widget _buildsOn(BuildContext context) {
    final e = Ember.of(context);
    final needs = widget.item.needs;
    final neededBy = widget.item.neededBy;
    final stack = widget.item.stack;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Label('Builds on', count: needs.isEmpty ? null : needs.length),
        const SizedBox(height: Space.s6),
        if (needs.isEmpty)
          Text('Nothing yet: it stands on the target branch.', style: e.small)
        else
          Rows([
            for (final need in needs)
              RowItem(
                name: need.title,
                description: need.blocks
                    ? 'This waits for it'
                    : 'Its work is in the base',
                value: need.stateWords,
                onTap: widget.onOpenItem == null
                    ? null
                    : () => widget.onOpenItem!(need.id),
              ),
          ]),
        const SizedBox(height: Space.s6),
        Text(
          neededBy.isEmpty
              ? 'Needed by nothing yet.'
              : 'Needed by ${neededBy.join(', ')}',
          style: e.small.tint(e.muted),
        ),
        if (stack != null) ...[
          const SizedBox(height: Space.s6),
          Text(stack.line, style: e.small.tint(e.muted)),
        ],
      ],
    );
  }
}
