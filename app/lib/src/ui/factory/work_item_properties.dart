import '../kit/kit.dart';
import '../kit/press.dart';

/// The work-item page's property column (D11, D13): the properties and the
/// dependencies.
class WorkItemProperties extends StatelessWidget {
  const WorkItemProperties({
    super.key,
    required this.properties,
    this.neededBy = const [],
    this.needs = const [],
    this.priority,
    this.spread = false,
  });

  final List<Property> properties;
  final List<(String title, VoidCallback onOpen)> neededBy;
  final List<(String title, VoidCallback onOpen)> needs;

  /// The priority control, when the host offers one.
  final Widget? priority;

  /// Whether each value stands at the column's right edge, as
  /// `PropertyList.spread` draws it.
  final bool spread;

  @override
  Widget build(BuildContext context) {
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
                width: spread ? null : Sizes.propertyLabel,
                child: Text('Priority', style: e.small.tint(e.muted)),
              ),
              const SizedBox(width: Space.s12),
              Expanded(child: priority),
            ],
          ),
          const SizedBox(height: Space.s8),
        ],
        PropertyList(properties: properties, spread: spread),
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
      ],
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
