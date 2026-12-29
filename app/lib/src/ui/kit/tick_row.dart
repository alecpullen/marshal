import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'pick_row.dart' show ChoiceMark;
import 'press.dart';

/// A single tick box with a label and, under it, what ticking it does
/// (design-system.md §10, `TickRow`).
///
/// An on-or-off option in a confirmation, where `Toggle` is a setting's rule
/// and `ChoiceRow` is a value that can also inherit.
class TickRow extends StatelessWidget {
  const TickRow({
    super.key,
    required this.label,
    this.description,
    required this.value,
    required this.onChanged,
  });

  final String label;

  /// What ticking it does, in one or two sentences. Null draws none.
  final String? description;

  final bool value;

  /// Told the new value when the row is pressed. Null draws the box disabled.
  final ValueChanged<bool>? onChanged;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final enabled = onChanged != null;
    final description = this.description;
    final trimmed = description?.trim() ?? '';
    final semantic = trimmed.isEmpty ? label : '$label. $trimmed';
    return MergeSemantics(
      child: Semantics(
        checked: value,
        child: Press(
          onTap: enabled ? () => onChanged!(!value) : null,
          ringInside: true,
          semanticLabel: semantic,
          builder: (context, state) => ColoredBox(
            color: state.hovered ? e.hover : e.none,
            child: Padding(
              padding: const EdgeInsets.symmetric(
                horizontal: Space.s4,
                vertical: Space.s8,
              ),
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Padding(
                    padding: const EdgeInsets.only(top: Space.s2),
                    child: ChoiceMark(chosen: value, enabled: enabled),
                  ),
                  const SizedBox(width: Space.s12),
                  Expanded(
                    // The row's content is already said once by Press's
                    // semanticLabel; absorbing the two Texts as well would read
                    // every label and description twice.
                    child: ExcludeSemantics(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text(label, style: e.bodyStrong),
                          if (description != null &&
                              description.isNotEmpty) ...[
                            const SizedBox(height: Space.s4),
                            Text(description, style: e.small.tint(e.muted)),
                          ],
                        ],
                      ),
                    ),
                  ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }
}
