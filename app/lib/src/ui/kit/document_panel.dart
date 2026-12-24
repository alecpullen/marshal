import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'btn.dart';
import 'field.dart';
import 'hairline.dart';
import 'icon_btn.dart';
import 'narration.dart';
import 'press.dart';
import 'tabs.dart';
import 'vocabulary.dart';

/// A comment on one block of a document.
@immutable
class DocNote {
  const DocNote({required this.who, required this.text, this.onResolve});

  /// Who and when: "You · 4m".
  final String who;
  final String text;

  /// Takes it away.
  final VoidCallback? onResolve;
}

/// One block of a document: a heading, a paragraph, a list item, a table or
/// code.
@immutable
class DocBlock {
  const DocBlock({
    required this.text,
    this.nth = 0,
    this.changed = false,
    this.notes = const [],
  });

  /// The block's Markdown.
  final String text;

  /// Which of the blocks with these words it is.
  final int nth;

  /// Whether it was saved since the person last looked.
  final bool changed;
  final List<DocNote> notes;
}

/// The documents beside a talk (design-system.md §5): a tab for each, the
/// words of the current one, what changed in it and the comments on it. A
/// block is pressed to comment on it.
///
/// It knows nothing about where the words come from: a screen hands it blocks,
/// and [state] in their place while there are none to draw.
class DocumentPanel extends StatefulWidget {
  const DocumentPanel({
    super.key,
    required this.tabs,
    required this.index,
    required this.onTab,
    this.onClose,
    this.documentKey = '',
    this.title = '',
    this.blocks = const [],
    this.state,
    this.notices = const [],
    this.versionWords,
    this.onEarlier,
    this.onLater,
    this.onNewest,
    this.removed = 0,
    this.jump = 0,
    this.onComment,
    this.docked = true,
  });

  final List<TabItem> tabs;
  final int index;
  final ValueChanged<int> onTab;

  /// Puts the panel away. Null on a page, which Back leaves.
  final VoidCallback? onClose;

  /// Names the document on screen: what is typed for a comment is kept for it.
  final String documentKey;

  /// Its title, drawn over words that do not open with one of their own.
  final String title;
  final List<DocBlock> blocks;

  /// Drawn in place of the blocks: loading, empty, error or unavailable.
  final Widget? state;

  /// Lines above the words: stale, or a part that could not be read.
  final List<Widget> notices;

  /// "Version 3 of 3". Null where there is only one.
  final String? versionWords;
  final VoidCallback? onEarlier;
  final VoidCallback? onLater;

  /// Set while an earlier version is on screen, and goes back to the newest.
  final VoidCallback? onNewest;

  /// How many places only lost words since the last look.
  final int removed;

  /// Moves on when the first change is asked for.
  final int jump;

  /// Takes a comment on the block with these words. Null where nothing can be
  /// commented on.
  final void Function(String text, int nth, String comment)? onComment;

  /// Whether it stands beside the talk rather than filling a page.
  final bool docked;

  @override
  State<DocumentPanel> createState() => _DocumentPanelState();
}

class _DocumentPanelState extends State<DocumentPanel> {
  final _firstChanged = GlobalKey();
  final _fields = <String, TextEditingController>{};

  /// The block each document has a comment being written on.
  final _writing = <String, ({String text, int nth})>{};
  int _jumped = 0;

  @override
  void dispose() {
    for (final field in _fields.values) {
      field.dispose();
    }
    super.dispose();
  }

  TextEditingController get _field =>
      _fields[widget.documentKey] ??= TextEditingController()
        ..addListener(_typed);

  void _typed() {
    if (mounted) setState(() {});
  }

  void _start(DocBlock block) => setState(() {
    _writing[widget.documentKey] = (text: block.text, nth: block.nth);
  });

  void _cancel() => setState(() {
    _writing.remove(widget.documentKey);
    _field.clear();
  });

  void _add() {
    final at = _writing[widget.documentKey];
    final words = _field.text.trim();
    if (at == null || words.isEmpty) return;
    widget.onComment?.call(at.text, at.nth, words);
    _cancel();
  }

  void _goToChange() {
    if (widget.jump == _jumped || !widget.blocks.any((b) => b.changed)) return;
    _jumped = widget.jump;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      final context = _firstChanged.currentContext;
      if (context != null && context.mounted) Scrollable.ensureVisible(context);
    });
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    _goToChange();
    final close = widget.onClose == null
        ? null
        : IconBtn(
            Glyphs.xmark,
            tooltip: 'Close the documents',
            onTap: widget.onClose,
          );
    final body = Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        // With no documents to name there is no row of tabs, only the way
        // out.
        if (widget.tabs.isNotEmpty) ...[
          Padding(
            padding: const EdgeInsets.fromLTRB(
              Space.s16,
              Space.s8,
              Space.s8,
              0,
            ),
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Expanded(
                  child: Tabs(
                    tabs: widget.tabs,
                    index: widget.index,
                    onChanged: widget.onTab,
                  ),
                ),
                ?close,
              ],
            ),
          ),
          const Hairline(),
        ] else if (close != null)
          Padding(
            padding: const EdgeInsets.fromLTRB(0, Space.s8, Space.s8, 0),
            child: Align(alignment: Alignment.centerRight, child: close),
          ),
        Expanded(
          child: SingleChildScrollView(
            key: PageStorageKey('document/${widget.documentKey}'),
            padding: const EdgeInsets.all(Space.s16),
            child: _page(e),
          ),
        ),
      ],
    );
    if (!widget.docked) return body;
    return DecoratedBox(
      decoration: BoxDecoration(
        color: e.surface,
        border: Border(
          left: BorderSide(color: e.border, width: Sizes.border),
        ),
      ),
      child: body,
    );
  }

  Widget _page(Ember e) {
    final state = widget.state;
    final writing = _writing[widget.documentKey];
    final held =
        writing != null &&
        widget.blocks.any(
          (b) => b.text == writing.text && b.nth == writing.nth,
        );
    final first = widget.blocks.indexWhere((b) => b.changed);
    final changes = first >= 0 || widget.removed > 0;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (final notice in widget.notices) ...[
          notice,
          const SizedBox(height: Space.s12),
        ],
        if (widget.versionWords case final words?) ...[
          Row(
            children: [
              Expanded(
                child: Text(
                  widget.onNewest == null ? words : '$words, an earlier one',
                  style: e.caption.tint(e.muted),
                ),
              ),
              if (widget.onNewest != null)
                Btn('Newest', onTap: widget.onNewest),
              IconBtn(
                Glyphs.chevron_left,
                tooltip: 'Earlier version',
                onTap: widget.onEarlier,
              ),
              IconBtn(
                Glyphs.chevron_right,
                tooltip: 'Later version',
                onTap: widget.onLater,
              ),
            ],
          ),
          const SizedBox(height: Space.s8),
        ],
        if (state != null)
          state
        else ...[
          // Beside the talk a paragraph answers the pointer; on its own page
          // nothing says it can be pressed, so a line does.
          if (changes || (!widget.docked && widget.onComment != null)) ...[
            Text(
              [
                if (first >= 0) 'Marked paragraphs changed.',
                if (widget.removed > 0) 'Some text was removed.',
                if (!widget.docked && widget.onComment != null)
                  'Press a paragraph to comment.',
              ].join(' '),
              style: e.caption.tint(e.muted),
            ),
            const SizedBox(height: Space.s12),
          ],
          if (widget.title.isNotEmpty &&
              !(widget.blocks.firstOrNull?.text.startsWith('# ') ?? false)) ...[
            Text(widget.title, style: e.heading),
            const SizedBox(height: Space.s12),
          ],
          for (final (i, block) in widget.blocks.indexed) ...[
            KeyedSubtree(
              key: i == first ? _firstChanged : null,
              child: _block(e, block),
            ),
            if (held && block.text == writing.text && block.nth == writing.nth)
              _editor(e, null),
          ],
          if (writing != null && !held)
            _editor(e, 'The words you were commenting on changed.'),
        ],
      ],
    );
  }

  Widget _block(Ember e, DocBlock block) {
    final noted = block.notes.isNotEmpty;
    final comment = widget.onComment;
    final words = comment == null
        ? _words(e, block)
        : Press(
            onTap: () => _start(block),
            ringInside: true,
            builder: (context, state) => ColoredBox(
              color: state.hovered ? e.hover : e.none,
              child: _words(e, block),
            ),
          );
    if (!noted) return words;
    return DecoratedBox(
      decoration: BoxDecoration(
        color: e.selected,
        borderRadius: BorderRadius.circular(Radii.control),
      ),
      child: Padding(
        padding: const EdgeInsets.fromLTRB(Space.s8, Space.s8, Space.s4, 0),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            words,
            for (final note in block.notes)
              Padding(
                padding: const EdgeInsets.only(bottom: Space.s8),
                child: Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Expanded(
                      child: DecoratedBox(
                        decoration: BoxDecoration(
                          border: Border(
                            left: BorderSide(color: e.accent, width: Space.s2),
                          ),
                        ),
                        child: Padding(
                          padding: const EdgeInsets.only(left: Space.s8),
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.stretch,
                            children: [
                              Text(note.who, style: e.caption.tint(e.muted)),
                              Text(note.text, style: e.small),
                            ],
                          ),
                        ),
                      ),
                    ),
                    IconBtn(
                      Glyphs.checkmark,
                      tooltip: 'Resolve this comment',
                      onTap: note.onResolve,
                    ),
                  ],
                ),
              ),
          ],
        ),
      ),
    );
  }

  Widget _words(Ember e, DocBlock block) {
    final words = Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (block.changed) Text('Changed', style: e.caption.tint(e.ok)),
        Narration(text: block.text, document: true),
      ],
    );
    if (!block.changed) return words;
    return ColoredBox(
      color: e.diffAdded,
      child: Padding(
        padding: const EdgeInsets.fromLTRB(Space.s8, Space.s4, Space.s8, 0),
        child: words,
      ),
    );
  }

  Widget _editor(Ember e, String? gone) => Padding(
    padding: const EdgeInsets.only(bottom: Space.s12),
    child: CallbackShortcuts(
      bindings: {
        const SingleActivator(LogicalKeyboardKey.escape): _cancel,
        const SingleActivator(LogicalKeyboardKey.enter, control: true): _add,
        const SingleActivator(LogicalKeyboardKey.enter, meta: true): _add,
      },
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          if (gone != null) Text(gone, style: e.small.tint(e.muted)),
          Field.multiline(
            label: 'Comment',
            controller: _field,
            autofocus: true,
          ),
          const SizedBox(height: Space.s8),
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s8,
            children: [
              Btn.primary(
                'Add comment',
                onTap: _field.text.trim().isEmpty ? null : _add,
              ),
              Btn('Cancel', onTap: _cancel),
            ],
          ),
        ],
      ),
    ),
  );
}
