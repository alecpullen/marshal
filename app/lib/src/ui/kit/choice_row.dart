import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'btn.dart';

/// One setting's three states: inherit, on and off (design-system.md §10).
/// A value that can inherit is never a two-state toggle.
enum Choice { inherit, on, off }

/// A row for one setting that inherits, is on or is off: its name, what it
/// does, the value in force and where that value comes from, and the three
/// choices as plain buttons. The current choice is the one [choice] names;
/// choosing it again changes nothing.
class ChoiceRow extends StatelessWidget {
  const ChoiceRow({
    super.key,
    required this.name,
    required this.description,
    required this.value,
    required this.choice,
    this.onChanged,
  });

  final String name;
  final String description;

  /// The value in force, in words, with its source: "On, from the project
  /// default".
  final String value;

  /// Which of the three states is in force here.
  final Choice choice;

  /// Null when the person cannot change the setting here.
  final ValueChanged<Choice>? onChanged;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    String label(Choice c) => switch (c) {
      Choice.inherit => 'Inherit',
      Choice.on => 'On',
      Choice.off => 'Off',
    };
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(name, style: e.body),
        const SizedBox(height: Space.s4),
        Text(description, style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s4),
        Text(value, style: e.small),
        const SizedBox(height: Space.s8),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            for (final c in Choice.values)
              Btn(
                label(c),
                onTap: onChanged == null || c == choice
                    ? null
                    : () => onChanged!(c),
                reason: onChanged == null
                    ? 'This setting cannot be changed here'
                    : c == choice
                    ? 'This is the current choice'
                    : null,
              ),
          ],
        ),
      ],
    );
  }
}
