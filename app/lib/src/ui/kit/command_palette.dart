import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'field.dart';
import 'label.dart';
import 'press.dart';
import 'state_message.dart';
import 'surface.dart';

/// One command the palette offers: its words, where it belongs and the key
/// that runs it elsewhere (R7).
@immutable
class PaletteEntry {
  const PaletteEntry(
    this.title, {
    this.subtitle,
    this.group,
    this.shortcut,
    required this.onRun,
  });

  final String title;
  final String? subtitle;

  /// "Places", "Items" or "Actions".
  final String? group;
  final String? shortcut;
  final VoidCallback onRun;
}

/// The searchable list of places, items and actions (design-system.md §5,
/// R7).
///
/// A `card`-filled [Surface] 560 wide, at most 60% of the window tall,
/// with the scrim behind it. A [Field.search] takes the keyboard; the
/// results are grouped under their group label and every word of the query
/// is a case-insensitive substring of an entry's title and subtitle.
/// Arrow keys move the selection, Enter runs it and closes the palette, and
/// Escape closes it.
class CommandPalette extends StatefulWidget {
  const CommandPalette({
    super.key,
    required this.entries,
    required this.onClose,
    this.hint = 'Search places, items and actions',
  });

  final List<PaletteEntry> entries;
  final VoidCallback onClose;
  final String hint;

  @override
  State<CommandPalette> createState() => _CommandPaletteState();
}

class _CommandPaletteState extends State<CommandPalette> {
  final _query = TextEditingController();
  var _selected = 0;

  @override
  void dispose() {
    _query.dispose();
    super.dispose();
  }

  List<PaletteEntry> get _matches {
    final query = _query.text.toLowerCase();
    final words = [
      for (final word in query.split(RegExp(r'\s+')))
        if (word.isNotEmpty) word,
    ];
    if (words.isEmpty) return widget.entries;
    return [
      for (final entry in widget.entries)
        if (words.every(
          (word) => '${entry.title} ${entry.subtitle ?? ''}'
              .toLowerCase()
              .contains(word),
        ))
          entry,
    ];
  }

  int get _index {
    final count = _matches.length;
    if (count == 0) return 0;
    return _selected.clamp(0, count - 1);
  }

  void _move(int step) {
    final count = _matches.length;
    if (count == 0) return;
    setState(() => _selected = (_index + step) % count);
  }

  void _run() {
    final matches = _matches;
    if (matches.isEmpty) return;
    matches[_index].onRun();
    widget.onClose();
  }

  void _choose(PaletteEntry entry) {
    entry.onRun();
    widget.onClose();
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final height = MediaQuery.sizeOf(context).height * 0.6;
    final matches = _matches;
    final panel = SizedBox(
      width: Layout.palette,
      child: ConstrainedBox(
        constraints: BoxConstraints(maxHeight: height),
        child: Surface(
          level: SurfaceLevel.card,
          radius: Radii.panel,
          padding: const EdgeInsets.all(Space.s12),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              CallbackShortcuts(
                bindings: <ShortcutActivator, VoidCallback>{
                  const SingleActivator(LogicalKeyboardKey.arrowDown): () =>
                      _move(1),
                  const SingleActivator(LogicalKeyboardKey.arrowUp): () =>
                      _move(-1),
                  const SingleActivator(LogicalKeyboardKey.enter): _run,
                  const SingleActivator(LogicalKeyboardKey.numpadEnter): _run,
                  const SingleActivator(LogicalKeyboardKey.escape):
                      widget.onClose,
                },
                child: Field.search(
                  controller: _query,
                  hint: widget.hint,
                  autofocus: true,
                  onChanged: (_) => setState(() => _selected = 0),
                ),
              ),
              const SizedBox(height: Space.s8),
              Flexible(
                child: SingleChildScrollView(child: _results(e, matches)),
              ),
            ],
          ),
        ),
      ),
    );
    return Stack(
      fit: StackFit.expand,
      children: [
        ColoredBox(color: e.scrim),
        Align(
          alignment: Alignment.topCenter,
          child: Padding(
            padding: const EdgeInsets.only(top: Space.s32),
            child: panel,
          ),
        ),
      ],
    );
  }

  Widget _results(Ember e, List<PaletteEntry> matches) {
    if (matches.isEmpty) {
      return const StateMessage.empty(message: 'Nothing matches');
    }
    final children = <Widget>[];
    String? previousGroup;
    for (final (index, entry) in matches.indexed) {
      final group = entry.group;
      if (group != null && group != previousGroup) {
        children.add(
          Padding(
            padding: const EdgeInsets.fromLTRB(
              Space.s8,
              Space.s8,
              Space.s8,
              Space.s4,
            ),
            child: Label(group),
          ),
        );
      }
      previousGroup = group;
      children.add(
        _Row(entry, selected: index == _index, onTap: () => _choose(entry)),
      );
    }
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: children,
    );
  }
}

class _Row extends StatelessWidget {
  const _Row(this.entry, {required this.selected, required this.onTap});

  final PaletteEntry entry;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final subtitle = entry.subtitle;
    final shortcut = entry.shortcut;
    return Press(
      onTap: onTap,
      selected: selected,
      ringInside: true,
      builder: (context, state) => Container(
        padding: const EdgeInsets.symmetric(
          horizontal: Space.s8,
          vertical: Space.s6,
        ),
        decoration: BoxDecoration(
          color: selected ? e.selected : (state.hovered ? e.hover : null),
          borderRadius: BorderRadius.circular(Radii.control),
        ),
        child: Row(
          children: [
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    entry.title,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: e.body,
                  ),
                  if (subtitle != null)
                    Text(
                      subtitle,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: e.small.tint(e.muted),
                    ),
                ],
              ),
            ),
            if (shortcut != null) ...[
              const SizedBox(width: Space.s8),
              Text(shortcut, style: e.mono.tint(e.muted)),
            ],
          ],
        ),
      ),
    );
  }
}
