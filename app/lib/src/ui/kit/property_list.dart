import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'press.dart';
import 'vocabulary.dart';

/// One fact in a [PropertyList]: its label and value. A value may be mono
/// (for code, a branch or an id), may open something ([onTap]) or may take
/// a status colour ([tone]).
@immutable
class Property {
  const Property(
    this.label,
    this.value, {
    this.mono = false,
    this.onTap,
    this.tone,
  });

  final String label;
  final String value;
  final bool mono;

  /// A value with a callback is drawn as a link: `accent` and underlined.
  final VoidCallback? onTap;

  /// Colours the value, such as `ok` for "1 of 1 passed".
  final Status? tone;
}

/// A two-column list of facts (design-system.md §5): the label in `small`
/// `muted` at [labelWidth], the value in `small` `fg` or `mono`. Rows are
/// `Space.s8` apart.
class PropertyList extends StatelessWidget {
  const PropertyList({
    super.key,
    required this.properties,
    this.labelWidth = Sizes.propertyLabel,
  });

  final List<Property> properties;
  final double labelWidth;

  @override
  Widget build(BuildContext context) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (var i = 0; i < properties.length; i++) ...[
          if (i > 0) const SizedBox(height: Space.s8),
          _PropertyRow(properties[i], labelWidth),
        ],
      ],
    );
  }
}

class _PropertyRow extends StatelessWidget {
  const _PropertyRow(this.property, this.labelWidth);

  final Property property;
  final double labelWidth;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final ink = property.onTap != null
        ? e.accent
        : property.tone?.color(e) ?? e.fg;
    final base = (property.mono ? e.mono : e.small).tint(ink);
    final style = property.onTap == null
        ? base
        : base.copyWith(decoration: TextDecoration.underline);
    final value = Text(property.value, style: style);
    final linked = property.onTap != null;
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    return Row(
      crossAxisAlignment: linked && narrow
          ? CrossAxisAlignment.center
          : CrossAxisAlignment.start,
      children: [
        SizedBox(
          width: labelWidth,
          child: Text(property.label, style: e.small.tint(e.muted)),
        ),
        const SizedBox(width: Space.s12),
        Expanded(
          child: !linked
              ? value
              : Align(
                  alignment: Alignment.centerLeft,
                  heightFactor: 1,
                  child: Press(
                    onTap: property.onTap,
                    builder: (context, state) => value,
                  ),
                ),
        ),
      ],
    );
  }
}
