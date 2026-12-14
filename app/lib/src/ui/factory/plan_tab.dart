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
class PlanTab extends StatelessWidget {
  const PlanTab({
    super.key,
    required this.item,
    this.onProposeChange,
    this.onOpenItem,
  });

  final WorkItemView item;

  /// Opens the revision sheet. Null leaves the action out.
  final VoidCallback? onProposeChange;

  /// Opens another work item's thread: what a need's row does.
  final void Function(String itemID)? onOpenItem;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final plan = item.plan.trim();
    final spec = item.spec.trim();
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Row(
          children: [
            const Expanded(child: Label('Plan')),
            if (onProposeChange != null)
              Btn(
                'Propose a change',
                icon: Glyphs.pencil,
                onTap: onProposeChange,
              ),
          ],
        ),
        const SizedBox(height: Space.s6),
        // Where the plan was read from, when it was read from the repository
        // rather than sent as text (factory-authoring 4 D2).
        if (item.planFrom case final from?) ...[
          Text(from.line, style: e.small.tint(e.muted)),
          const SizedBox(height: Space.s6),
        ],
        if (plan.isEmpty)
          Text('No plan text.', style: e.body.tint(e.muted))
        else
          Narration(text: plan),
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
    final needs = item.needs;
    final neededBy = item.neededBy;
    final stack = item.stack;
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
                onTap: onOpenItem == null ? null : () => onOpenItem!(need.id),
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
