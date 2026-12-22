import '../../model/age.dart';
import '../../model/work_item_model.dart';
import '../kit/kit.dart';
import '../kit/press.dart';

/// The work-item page's property column (D11, D13): the properties, the
/// dependencies and the latest activity.
class WorkItemProperties extends StatelessWidget {
  const WorkItemProperties({
    super.key,
    required this.properties,
    this.neededBy = const [],
    this.needs = const [],
    required this.activity,
    this.onAllActivity,
    this.now,
    this.priority,
    this.spend,
  });

  final List<Property> properties;
  final List<(String title, VoidCallback onOpen)> neededBy;
  final List<(String title, VoidCallback onOpen)> needs;

  /// The five newest activity entries.
  final List<ActivityEntry> activity;
  final VoidCallback? onAllActivity;

  /// What relative ages are measured against.
  final DateTime? now;

  /// The priority control, when the host offers one.
  final Widget? priority;

  /// The full usage breakdown, when the bridge reports it.
  final Widget? spend;

  @override
  Widget build(BuildContext context) {
    final at = now ?? DateTime.now();
    final e = Ember.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        const Label('Properties'),
        const SizedBox(height: Space.s8),
        // The priority control is a property row: its label lines up with
        // the list's labels, and its picker opens from the value.
        if (priority case final priority?) ...[
          Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              SizedBox(
                width: Sizes.propertyLabel,
                child: Text('Priority', style: e.small.tint(e.muted)),
              ),
              const SizedBox(width: Space.s12),
              Expanded(child: priority),
            ],
          ),
          const SizedBox(height: Space.s8),
        ],
        PropertyList(properties: properties),
        if (spend case final spend?) ...[
          const SizedBox(height: Space.s16),
          spend,
        ],
        if (neededBy.isNotEmpty) ...[
          const SizedBox(height: Space.s16),
          const Label('Needed by'),
          const SizedBox(height: Space.s6),
          _links(context, neededBy),
        ],
        if (needs.isNotEmpty) ...[
          const SizedBox(height: Space.s16),
          const Label('Needs'),
          const SizedBox(height: Space.s6),
          _links(context, needs),
        ],
        if (activity.isNotEmpty) ...[
          const SizedBox(height: Space.s16),
          const Label('Activity'),
          const SizedBox(height: Space.s6),
          for (final entry in activity.take(5))
            Padding(
              padding: const EdgeInsets.symmetric(vertical: Space.s2),
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  SizedBox(
                    width: Space.s32,
                    child: _age(context, entry.at, at),
                  ),
                  const SizedBox(width: Space.s8),
                  Expanded(
                    child: Text(
                      entry.text,
                      style: Ember.of(context).small.tint(Ember.of(context).fg),
                    ),
                  ),
                ],
              ),
            ),
          if (onAllActivity != null) ...[
            const SizedBox(height: Space.s8),
            Align(
              alignment: Alignment.centerLeft,
              child: Press(
                onTap: onAllActivity,
                builder: (context, state) {
                  final e = Ember.of(context);
                  final ink = state.hovered ? e.fg : e.accent;
                  return Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Text(
                        'All activity',
                        style: e.small
                            .tint(ink)
                            .copyWith(decoration: TextDecoration.underline),
                      ),
                      const SizedBox(width: Space.s4),
                      Icon(
                        Glyphs.arrow_right,
                        size: Sizes.iconInline,
                        color: ink,
                      ),
                    ],
                  );
                },
              ),
            ),
          ],
        ],
      ],
    );
  }

  /// One activity entry's age: its relative age in mono, with the exact time
  /// behind it, and "Unknown" when the time could not be read.
  Widget _age(BuildContext context, DateTime? when, DateTime at) {
    final e = Ember.of(context);
    final style = e.monoSmall.tint(e.muted);
    if (when == null) return Text('Unknown', style: style);
    return Tip(
      message: exactTimeLabel(when),
      child: Text(relativeAge(when, at), style: style),
    );
  }

  Widget _links(BuildContext context, List<(String, VoidCallback)> links) {
    final e = Ember.of(context);
    return Wrap(
      spacing: Space.s8,
      runSpacing: Space.s4,
      children: [
        for (final (title, onOpen) in links)
          Press(
            onTap: onOpen,
            builder: (context, state) => Text(
              title,
              style: e.small
                  .tint(state.hovered ? e.fg : e.accent)
                  .copyWith(decoration: TextDecoration.underline),
            ),
          ),
      ],
    );
  }
}
