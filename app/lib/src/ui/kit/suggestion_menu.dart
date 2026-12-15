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
/// The keyboard drives it through the three callbacks: [onMove] reports a move,
/// [onChoose] a choice, and [onCancel] a dismissal. A pointer chooses the same
/// row. The list holds no state of its own beyond the scroll that keeps the
/// selected row visible, so the field that owns the text owns the selection
/// too.
///
/// Its only caller is the thread's `Composer`, which keeps the keyboard in the
/// field and forwards arrow down, arrow up, Enter and Escape here
/// (design-system.md §5, §10): a list that took focus would stop the person
/// typing the word it is completing. The panel therefore listens for those
/// same three keys itself only for a caller with no field to forward from —
/// which is how the kit's own tests drive it.
class SuggestionMenu extends StatefulWidget {
  const SuggestionMenu({
    super.key,
    required this.items,
    required this.selected,
    required this.onChoose,
    this.onMove,
    this.onCancel,
    this.empty = 'No matches',
    this.loading = false,
    this.loadingWords = 'Loading…',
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

  /// Whether the list is still being read. An empty list then says
  /// [loadingWords] rather than [empty]: "no matches" is a fact about a list
  /// that was read, and one still being read has not answered yet.
  final bool loading;

  /// What a list still being read says in words.
  final String loadingWords;

  /// The most rows drawn before the list scrolls: eight of the kit's rows.
  static const double maxHeight = Sizes.row * 8;

  @override
  State<SuggestionMenu> createState() => _SuggestionMenuState();
}

/// Which way a move went, so the list scrolls the least it can to reveal the
/// newly selected row.
enum _Reveal { down, up }

class _SuggestionMenuState extends State<SuggestionMenu> {
  /// One key per row, so the row the keyboard selected can be scrolled into
  /// view: a list taller than [SuggestionMenu.maxHeight] otherwise hides its
  /// own selection, and Enter would choose a row the person cannot see.
  List<GlobalKey> _keys = const [];

  @override
  void initState() {
    super.initState();
    _syncKeys();
  }

  @override
  void didUpdateWidget(SuggestionMenu old) {
    super.didUpdateWidget(old);
    _syncKeys();
    if (widget.selected != old.selected) {
      _reveal(widget.selected > old.selected ? _Reveal.down : _Reveal.up);
    } else if (widget.items.length != old.items.length) {
      _reveal(_Reveal.down);
    }
  }

  void _syncKeys() {
    if (_keys.length == widget.items.length) return;
    _keys = [
      for (var index = 0; index < widget.items.length; index++) GlobalKey(),
    ];
  }

  /// Scrolls the selected row into view after the frame that selected it, so
  /// the row it reveals is the one that was laid out.
  void _reveal(_Reveal direction) {
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || widget.selected >= _keys.length) return;
      final row = _keys[widget.selected].currentContext;
      if (row == null) return;
      Scrollable.ensureVisible(
        row,
        duration: Duration.zero,
        // The least scroll that reveals it: a row below the fold is brought to
        // the bottom, one above it to the top, and a row already visible does
        // not move the list at all.
        alignmentPolicy: direction == _Reveal.down
            ? ScrollPositionAlignmentPolicy.keepVisibleAtEnd
            : ScrollPositionAlignmentPolicy.keepVisibleAtStart,
      );
    });
  }

  KeyEventResult _onKey(FocusNode node, KeyEvent event) {
    if (event is! KeyDownEvent && event is! KeyRepeatEvent) {
      return KeyEventResult.ignored;
    }
    final key = event.logicalKey;
    if (key == LogicalKeyboardKey.escape) {
      widget.onCancel?.call();
      return KeyEventResult.handled;
    }
    if (widget.items.isEmpty) {
      return KeyEventResult.ignored;
    }
    if (key == LogicalKeyboardKey.arrowDown ||
        key == LogicalKeyboardKey.arrowUp) {
      final move = widget.onMove;
      if (move == null) {
        return KeyEventResult.ignored;
      }
      final step = key == LogicalKeyboardKey.arrowDown ? 1 : -1;
      move((widget.selected + step) % widget.items.length);
      return KeyEventResult.handled;
    }
    if (key == LogicalKeyboardKey.enter ||
        key == LogicalKeyboardKey.numpadEnter) {
      widget.onChoose(widget.selected.clamp(0, widget.items.length - 1));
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
          child: widget.items.isEmpty
              ? Padding(
                  padding: const EdgeInsets.symmetric(
                    horizontal: Space.s8,
                    vertical: Space.s6,
                  ),
                  child: Text(
                    widget.loading ? widget.loadingWords : widget.empty,
                    style: e.small.tint(e.muted),
                  ),
                )
              : ConstrainedBox(
                  constraints: const BoxConstraints(
                    maxHeight: SuggestionMenu.maxHeight,
                  ),
                  child: SingleChildScrollView(
                    child: Column(
                      mainAxisSize: MainAxisSize.min,
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        for (final (index, item) in widget.items.indexed)
                          _Row(
                            item,
                            key: _keys[index],
                            selected: index == widget.selected,
                            onTap: () => widget.onChoose(index),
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
  const _Row(
    this.item, {
    super.key,
    required this.selected,
    required this.onTap,
  });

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
