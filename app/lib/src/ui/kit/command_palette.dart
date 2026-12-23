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
    this.titleFor,
    this.onRunQuery,
  });

  final String title;
  final String? subtitle;

  /// "Places", "Items" or "Actions".
  final String? group;
  final String? shortcut;
  final VoidCallback onRun;

  /// The entry's words for the query typed so far, when they follow it: the
  /// "Search conversations for …" entry names the words the palette holds.
  final String Function(String query)? titleFor;

  /// What running the entry does with the query typed so far. Null leaves
  /// [onRun] to run it.
  final void Function(String query)? onRunQuery;

  /// The title as the palette draws and matches it under [query].
  String titleUnder(String query) => titleFor?.call(query) ?? title;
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
///
/// Below `Layout.narrow` (the phone) it fills the screen instead of floating
/// over a dimmed page: the same field and list, without the scrim (R7).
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
    final raw = _query.text;
    final query = raw.toLowerCase();
    final words = [
      for (final word in query.split(RegExp(r'\s+')))
        if (word.isNotEmpty) word,
    ];
    if (words.isEmpty) return widget.entries;
    return [
      for (final entry in widget.entries)
        if (words.every(
          (word) => '${entry.titleUnder(raw)} ${entry.subtitle ?? ''}'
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

  void _invoke(PaletteEntry entry) {
    final run = entry.onRunQuery;
    if (run != null) {
      run(_query.text.trim());
    } else {
      entry.onRun();
    }
  }

  void _run() {
    final matches = _matches;
    if (matches.isEmpty) return;
    _closeThenRun(matches[_index]);
  }

  void _choose(PaletteEntry entry) => _closeThenRun(entry);

  /// Closes the palette before running the entry, so the route that closes is
  /// the palette itself: an entry that confirms or opens a sheet pushes its
  /// own route on top, and closing afterwards would pop that instead (R7).
  void _closeThenRun(PaletteEntry entry) {
    widget.onClose();
    _invoke(entry);
  }

  Widget _body(BuildContext context, Ember e, List<PaletteEntry> matches) =>
      Column(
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
              const SingleActivator(LogicalKeyboardKey.escape): widget.onClose,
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
            child: SingleChildScrollView(
              child: Builder(
                builder: (context) => _results(
                  e,
                  matches,
                  _query.text,
                  narrow: MediaQuery.sizeOf(context).width < Layout.narrow,
                ),
              ),
            ),
          ),
        ],
      );

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final matches = _matches;
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    if (narrow) {
      return ColoredBox(
        color: e.bg,
        child: SafeArea(
          child: Padding(
            padding: const EdgeInsets.all(Space.s12),
            child: _body(context, e, matches),
          ),
        ),
      );
    }
    final height = MediaQuery.sizeOf(context).height * 0.6;
    final panel = SizedBox(
      width: Layout.palette,
      child: ConstrainedBox(
        constraints: BoxConstraints(maxHeight: height),
        child: Surface(
          level: SurfaceLevel.card,
          radius: Radii.panel,
          padding: const EdgeInsets.all(Space.s12),
          child: _body(context, e, matches),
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

  Widget _results(
    Ember e,
    List<PaletteEntry> matches,
    String query, {
    required bool narrow,
  }) {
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
        _Row(
          entry,
          query: query,
          selected: index == _index,
          // A phone has no keys to name.
          shortcut: narrow ? null : entry.shortcut,
          onTap: () => _choose(entry),
        ),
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
  const _Row(
    this.entry, {
    required this.query,
    required this.selected,
    required this.onTap,
    this.shortcut,
  });

  final PaletteEntry entry;

  /// The key named beside the entry, when the window has a keyboard to name.
  final String? shortcut;
  final String query;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final subtitle = entry.subtitle;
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
                    entry.titleUnder(query),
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
            if (shortcut case final shortcut?) ...[
              const SizedBox(width: Space.s8),
              Text(shortcut, style: e.mono.tint(e.muted)),
            ],
          ],
        ),
      ),
    );
  }
}
