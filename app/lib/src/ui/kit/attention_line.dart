import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'press.dart';

/// One line in `warn` above a list (design-system.md §5): something that is
/// holding work up, with one link to it.
class AttentionLine extends StatelessWidget {
  const AttentionLine(this.text, {super.key, this.action, this.onAction});

  final String text;

  /// The link's word, drawn when [onAction] is given.
  final String? action;
  final VoidCallback? onAction;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final action = this.action;
    return Wrap(
      spacing: Space.s6,
      crossAxisAlignment: WrapCrossAlignment.center,
      children: [
        Text(text, style: e.small.tint(e.warn)),
        if (action != null && onAction != null)
          Press(
            onTap: onAction,
            semanticLabel: '$action: $text',
            builder: (context, state) =>
                Text(action, style: e.small.tint(e.accent)),
          ),
      ],
    );
  }
}
