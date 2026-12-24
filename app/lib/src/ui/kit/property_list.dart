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
    this.note,
  });

  final String label;
  final String value;
  final bool mono;

  /// A value with a callback is drawn as a link: `accent` and underlined.
  final VoidCallback? onTap;

  /// Colours the value, such as `ok` for "1 of 1 passed".
  final Status? tone;

  /// A second, quieter line under the value: why it is what it is.
  final String? note;
}

/// A two-column list of facts (design-system.md §5): the label in `small`
/// `muted` at [labelWidth], the value in `small` `fg` or `mono`. Rows are
/// `Space.s8` apart.
class PropertyList extends StatelessWidget {
  const PropertyList({
    super.key,
    required this.properties,
    this.labelWidth = Sizes.propertyLabel,
    this.spread = false,
  });

  final List<Property> properties;
  final double labelWidth;

  /// Label at the left and value at the right edge, with no label column: a
  /// narrow column of short values.
  final bool spread;

  @override
  Widget build(BuildContext context) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (var i = 0; i < properties.length; i++) ...[
          if (i > 0) const SizedBox(height: Space.s8),
          _PropertyRow(properties[i], labelWidth, spread),
        ],
      ],
    );
  }
}

class _PropertyRow extends StatelessWidget {
  const _PropertyRow(this.property, this.labelWidth, this.spread);

  final Property property;
  final double labelWidth;
  final bool spread;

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
    final said = Text(
      property.value,
      style: style,
      textAlign: spread ? TextAlign.end : null,
    );
    final note = property.note;
    final value = note == null || note.isEmpty
        ? said
        : Column(
            crossAxisAlignment: spread
                ? CrossAxisAlignment.end
                : CrossAxisAlignment.start,
            mainAxisSize: MainAxisSize.min,
            children: [
              said,
              Text(
                note,
                style: e.small.tint(e.muted),
                textAlign: spread ? TextAlign.end : null,
              ),
            ],
          );
    final linked = property.onTap != null;
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    return Row(
      crossAxisAlignment: linked && narrow
          ? CrossAxisAlignment.center
          : CrossAxisAlignment.start,
      children: [
        SizedBox(
          width: spread ? null : labelWidth,
          child: Text(property.label, style: e.small.tint(e.muted)),
        ),
        const SizedBox(width: Space.s12),
        Expanded(
          child: !linked
              ? value
              : Align(
                  alignment: spread
                      ? Alignment.centerRight
                      : Alignment.centerLeft,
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
