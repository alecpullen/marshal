import '../../model/work_item_outline.dart';
import '../kit/kit.dart';

/// A work item's outline as its row's [Peek] and a phone's sheet draw it.
class WorkItemOutlineView extends StatelessWidget {
  const WorkItemOutlineView(
    this.outline, {
    super.key,
    required this.status,
    this.showTitle = true,
  });

  final WorkItemOutline outline;

  /// Colours the outline's status line, as the row's dot does.
  final Status status;

  /// False in a sheet, which has the title as its own.
  final bool showTitle;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    // `Status.idle`'s ink is `faint`, which design-system §2 keeps for
    // decoration; a row's own words are read, and the row itself draws them
    // `muted`. The hollow dot still carries the idle status.
    final ink = status == Status.idle ? e.muted : status.color(e);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        if (showTitle) ...[
          Text(outline.title, style: e.bodyStrong),
          const SizedBox(height: Space.s4),
        ],
        if (outline.now.isNotEmpty) ...[
          Text(outline.now, style: e.small.tint(ink)),
          const SizedBox(height: Space.s4),
        ],
        if (outline.goal.isNotEmpty) ...[
          Text(
            outline.goal,
            maxLines: 2,
            overflow: TextOverflow.ellipsis,
            style: e.small.tint(e.muted),
          ),
          const SizedBox(height: Space.s8),
        ],
        if (outline.facts.isNotEmpty) ...[
          const Hairline(),
          const SizedBox(height: Space.s8),
          PropertyList(
            labelWidth: Sizes.outlineLabel,
            properties: [
              for (final fact in outline.facts)
                Property(
                  fact.label,
                  fact.value,
                  note: fact.note.isEmpty ? null : fact.note,
                  tone: fact.failed
                      ? Status.failed
                      : (fact.passed ? Status.ready : null),
                ),
            ],
          ),
        ],
      ],
    );
  }
}
