import 'package:flutter/widgets.dart';

import '../tokens.dart';

/// One fact in a [FactList]: a short word and what it stands for.
@immutable
class Fact {
  const Fact(this.label, this.value);

  final String label;
  final String value;
}

/// A short list of facts, each a muted word in a fixed column and what it
/// stands for beside it (design-system.md §10, `FactList`).
///
/// For a confirmation or a summary that says what will happen in a few short
/// sentences, rather than the two-column properties of an object, which is
/// `PropertyList`.
class FactList extends StatelessWidget {
  const FactList({
    super.key,
    required this.facts,
    this.labelWidth = Sizes.propertyLabel,
  });

  final List<Fact> facts;

  /// The fixed width of the label column. A word wider than it wraps inside
  /// it rather than pushing the values out of line.
  final double labelWidth;

  @override
  Widget build(BuildContext context) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (var i = 0; i < facts.length; i++) ...[
          if (i > 0) const SizedBox(height: Space.s8),
          Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              SizedBox(
                width: labelWidth,
                child: Text(facts[i].label, style: _labelStyle(context)),
              ),
              const SizedBox(width: Space.s12),
              Expanded(
                child: Text(facts[i].value, style: _valueStyle(context)),
              ),
            ],
          ),
        ],
      ],
    );
  }

  static TextStyle _labelStyle(BuildContext context) =>
      Ember.of(context).small.tint(Ember.of(context).muted);

  static TextStyle _valueStyle(BuildContext context) =>
      Ember.of(context).small.tint(Ember.of(context).fg);
}
