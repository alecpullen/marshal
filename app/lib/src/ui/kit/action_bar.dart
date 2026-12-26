import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'ask_card.dart';
import 'btn.dart';
import 'hairline.dart';

/// The phone's pinned actions (design-system.md §5, D18).
///
/// It is `surface`-filled with a [Hairline] on top, padded `Space.s16` plus
/// the bottom safe-area inset. One or two `Btn`s are `Sizes.touch` tall; with
/// two, the primary is last and fills what the other, sized to its label,
/// leaves.
class ActionBar extends StatelessWidget {
  const ActionBar({super.key, required this.actions})
    : assert(
        actions.length >= 1 && actions.length <= 2,
        'An ActionBar holds one or two actions.',
      );

  final List<AskAction> actions;

  /// Why a disabled action cannot be taken, said above the buttons: a phone
  /// has no pointer to rest on one.
  Widget _withNote(Ember e, Widget row) {
    final note = actions
        .where((action) => action.onTap == null)
        .map((action) => action.note)
        .nonNulls
        .firstOrNull;
    if (note == null) return row;
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(note, style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s8),
        row,
      ],
    );
  }

  Widget _button(AskAction action, {required bool expand}) => action.primary
      ? Btn.primary(
          action.label,
          expand: expand,
          onTap: action.onTap,
          reason: action.onTap == null ? action.note : null,
          reasonShown: true,
        )
      : Btn(
          action.label,
          expand: expand,
          tall: true,
          onTap: action.onTap,
          reason: action.onTap == null ? action.note : null,
          reasonShown: true,
        );

  @override
  Widget build(BuildContext context) {
    assert(
      actions.indexed.every(
        (entry) => !entry.$2.primary || entry.$1 == actions.length - 1,
      ),
      'An ActionBar\'s primary, when one is marked, is last.',
    );
    final e = Ember.of(context);
    final inset = MediaQuery.paddingOf(context).bottom;
    return DecoratedBox(
      decoration: BoxDecoration(color: e.surface),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          const Hairline(),
          Padding(
            padding: EdgeInsets.fromLTRB(
              Space.s16,
              Space.s16,
              Space.s16,
              Space.s16 + inset,
            ),
            child: _withNote(
              e,
              LayoutBuilder(
                builder: (context, box) {
                  // With a primary beside it, the other is as wide as its
                  // label and no wider than three fifths.
                  final primary = actions.any((action) => action.primary);
                  return Row(
                    children: [
                      for (final (i, action) in actions.indexed) ...[
                        if (i > 0) const SizedBox(width: Space.s8),
                        if (action.primary || !primary)
                          Expanded(
                            child: SizedBox(
                              height: Sizes.touch,
                              child: _button(action, expand: true),
                            ),
                          )
                        else
                          ConstrainedBox(
                            constraints: BoxConstraints(
                              maxWidth: box.maxWidth * 0.6,
                              minHeight: Sizes.touch,
                              maxHeight: Sizes.touch,
                            ),
                            child: _button(action, expand: false),
                          ),
                      ],
                    ],
                  );
                },
              ),
            ),
          ),
        ],
      ),
    );
  }
}
