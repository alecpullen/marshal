import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'press.dart';

/// One suggestion a [SuggestionMenu] offers: what choosing it puts in the
/// field or runs, and the line that says what it is.
@immutable
class Suggestion {
  const Suggestion({required this.title, this.detail});

  /// The choice itself, drawn in mono: a command's `/help`, a file's path.
  final String title;

  /// What it is, one line, in muted small text. Null draws the title alone.
  final String? detail;
}

/// A list of suggestions at the caret (design-system.md §5, §10).
///
/// The keyboard drives it: the selected row is `selected`, arrows report a
/// move through [onMove], Enter chooses through [onChoose], and Escape closes
/// through [onCancel]. A pointer chooses the same row. The list itself holds no
/// state, so the field that owns the text owns the selection too.
///
/// The panel takes focus when it opens: it appears where the person is already
/// typing, and a menu they have to click into would lose the keystroke that
/// opened it.
class SuggestionMenu extends StatelessWidget {
  const SuggestionMenu({
    super.key,
    required this.items,
    required this.selected,
    required this.onChoose,
    this.onMove,
    this.onCancel,
    this.empty = 'No matches',
  });

  final List<Suggestion> items;

  /// The selected row's index. Ignored while there is nothing to select.
  final int selected;

  /// Chosen by Enter or by a tap.
  final void Function(int index) onChoose;

  /// Told the index a move should select. Null makes the list a fact: it still
  /// shows [selected], but arrows do nothing.
  final ValueChanged<int>? onMove;

  /// Escape, and the way out of a list the caller opened.
  final VoidCallback? onCancel;

  /// What an empty list says in words.
  final String empty;

  /// The most rows drawn before the list scrolls: eight of the kit's rows.
  static const double maxHeight = Sizes.row * 8;

  KeyEventResult _onKey(FocusNode node, KeyEvent event) {
    if (event is! KeyDownEvent && event is! KeyRepeatEvent) {
      return KeyEventResult.ignored;
    }
    final key = event.logicalKey;
    if (key == LogicalKeyboardKey.escape) {
      onCancel?.call();
      return KeyEventResult.handled;
    }
    if (items.isEmpty) {
      return KeyEventResult.ignored;
    }
    if (key == LogicalKeyboardKey.arrowDown || key == LogicalKeyboardKey.arrowUp) {
      final move = onMove;
      if (move == null) {
        return KeyEventResult.ignored;
      }
      final step = key == LogicalKeyboardKey.arrowDown ? 1 : -1;
      move((selected + step) % items.length);
      return KeyEventResult.handled;
    }
    if (key == LogicalKeyboardKey.enter ||
        key == LogicalKeyboardKey.numpadEnter) {
      onChoose(selected.clamp(0, items.length - 1));
      return KeyEventResult.handled;
    }
    return KeyEventResult.ignored;
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Focus(
      autofocus: true,
      onKeyEvent: _onKey,
      child: DecoratedBox(
        decoration: BoxDecoration(
          color: e.bg,
          border: Border.all(color: e.border, width: Sizes.border),
          borderRadius: BorderRadius.circular(Radii.panel),
        ),
        child: Padding(
          padding: const EdgeInsets.all(Space.s4),
          child: items.isEmpty
              ? Padding(
                  padding: const EdgeInsets.symmetric(
                    horizontal: Space.s8,
                    vertical: Space.s6,
                  ),
                  child: Text(empty, style: e.small.tint(e.muted)),
                )
              : ConstrainedBox(
                  constraints: const BoxConstraints(maxHeight: maxHeight),
                  child: SingleChildScrollView(
                    child: Column(
                      mainAxisSize: MainAxisSize.min,
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        for (final (index, item) in items.indexed)
                          _Row(
                            item,
                            selected: index == selected,
                            onTap: () => onChoose(index),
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

class _Row extends StatelessWidget {
  const _Row(this.item, {required this.selected, required this.onTap});

  final Suggestion item;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Press(
      onTap: onTap,
      ringInside: true,
      selected: selected,
      builder: (context, state) => Container(
        padding: const EdgeInsets.symmetric(
          horizontal: Space.s8,
          vertical: Space.s6,
        ),
        decoration: BoxDecoration(
          // The same selection fill the kit's selected rows take, so a chosen
          // suggestion reads the same as a chosen row anywhere else.
          color: selected ? e.selected : (state.hovered ? e.hover : null),
          borderRadius: BorderRadius.circular(Radii.control),
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(item.title, style: e.mono, maxLines: 1),
            if (item.detail != null)
              Text(
                item.detail!,
                style: e.small.tint(e.muted),
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
              ),
          ],
        ),
      ),
    );
  }
}
