import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'press.dart';

/// The search field at the head of the labelled navigation: it looks like a
/// field and opens the command palette, which is where the typing happens.
class SearchButton extends StatelessWidget {
  const SearchButton({
    super.key,
    required this.label,
    required this.shortcut,
    required this.onTap,
  });

  final String label;

  /// The key that does the same, as this platform writes it: "⌘K".
  final String shortcut;

  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Press(
      onTap: onTap,
      semanticLabel: '$label, $shortcut',
      builder: (context, state) => Container(
        constraints: const BoxConstraints(minHeight: Sizes.control),
        padding: const EdgeInsets.symmetric(horizontal: Space.s8),
        decoration: BoxDecoration(
          color: state.hovered ? e.hover : null,
          border: Border.all(color: e.border, width: Sizes.border),
          borderRadius: BorderRadius.circular(Radii.control),
        ),
        child: Row(
          children: [
            Expanded(
              child: Text(
                label,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: e.caption.tint(e.muted),
              ),
            ),
            const SizedBox(width: Space.s4),
            Text(shortcut, style: e.monoSmall.tint(e.muted)),
          ],
        ),
      ),
    );
  }
}
