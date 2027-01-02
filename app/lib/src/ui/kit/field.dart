import 'package:flutter/services.dart'
    show HardwareKeyboard, KeyDownEvent, LogicalKeyboardKey;
import 'package:flutter/widgets.dart';
import 'package:material_ui/material_ui.dart'
    show InputDecoration, Material, MaterialType, TextField;

import '../tokens.dart';
import 'vocabulary.dart';

/// A text input (design-system.md §5): a border and nothing else, with its
/// label above it. The border is `accent` while it has focus and `err` when
/// [error] says what is wrong; the error is spelled out under it, so it is
/// never colour alone.
class Field extends StatefulWidget {
  const Field({
    super.key,
    required this.label,
    this.controller,
    this.hint,
    this.error,
    this.enabled = true,
    this.onChanged,
    this.onSubmitted,
    this.mono = false,
    this.autofocus = false,
    this.focusNode,
  }) : onSend = null,
       _multiline = false,
       _search = false,
       _secret = false,
       _grow = false;

  /// A secret — an API key, a token — whose text is drawn as dots.
  ///
  /// It is the one field the keyboard's suggestions never learn: a key is
  /// pasted once, and autocorrect or a suggestion would keep it in the
  /// system's history.
  const Field.secret({
    super.key,
    required this.label,
    this.controller,
    this.hint,
    this.error,
    this.enabled = true,
    this.onChanged,
    this.onSubmitted,
    this.autofocus = false,
  }) : focusNode = null,
       onSend = null,
       mono = false,
       _multiline = false,
       _search = false,
       _secret = true,
       _grow = false;

  /// A field for prose — a prompt, a body — that starts three lines tall and
  /// grows with what it holds.
  ///
  /// Set [mono] for text that is a document rather than prose — the
  /// environment designer's source — so its lines line up with the layers
  /// beside it (F7 decision 6).
  const Field.multiline({
    super.key,
    required this.label,
    this.controller,
    this.hint,
    this.error,
    this.enabled = true,
    this.onChanged,
    this.onSubmitted,
    this.mono = false,
    this.autofocus = false,
  }) : focusNode = null,
       onSend = null,
       _multiline = true,
       _search = false,
       _secret = false,
       _grow = false;

  /// The sidebar's search: no label above it, and a magnifying glass leads it.
  /// It is the one field without a label of its own, so the mark names it and
  /// its semantics label repeats the name (§9).
  const Field.search({
    super.key,
    this.controller,
    this.hint,
    this.focusNode,
    this.enabled = true,
    this.onChanged,
    this.onSubmitted,
    this.autofocus = false,
  }) : label = null,
       error = null,
       onSend = null,
       mono = false,
       _multiline = false,
       _search = true,
       _secret = false,
       _grow = false;

  /// A field with no label above it that stays one line until it needs more
  /// and sends on Enter, leaving Shift+Enter to make a new line.
  const Field.grow({
    super.key,
    this.controller,
    this.hint,
    this.error,
    this.enabled = true,
    this.onChanged,
    this.onSend,
    this.autofocus = false,
    this.focusNode,
  }) : label = null,
       onSubmitted = null,
       mono = false,
       _multiline = false,
       _search = false,
       _secret = false,
       _grow = true;

  /// The words above the input. Null in [Field.search] alone, which is led by
  /// its mark instead.
  final String? label;
  final TextEditingController? controller;

  /// The node the field's keyboard belongs to, when it is not the field's own:
  /// the sidebar hands its search one so `⌘K` can put the keyboard there from
  /// anywhere, and a card hands one to the field it has just opened so the
  /// keyboard lands in it. The field uses it instead of its own node and never
  /// disposes it.
  final FocusNode? focusNode;

  /// Set the text in mono: for a document a person edits line by line, never
  /// for prose.
  final bool mono;

  /// Placeholder text, in `faint`: an example, never an instruction the
  /// user must read.
  final String? hint;

  /// What is wrong with the value, in words.
  final String? error;
  final bool enabled;
  final ValueChanged<String>? onChanged;
  final ValueChanged<String>? onSubmitted;

  /// Whether the field takes the keyboard when it opens.
  final bool autofocus;

  /// Runs on Enter alone, for a field that grows as prose is typed.
  final VoidCallback? onSend;

  final bool _multiline;
  final bool _search;
  final bool _secret;
  final bool _grow;

  @override
  State<Field> createState() => _FieldState();
}

class _FieldState extends State<Field> {
  /// The field's own node. A field handed one uses that instead, and this one
  /// goes unused.
  final _own = FocusNode();

  /// The node the keyboard belongs to: the one the caller gave, or the field's
  /// own. A given node belongs to whoever made it, so it is never disposed
  /// here.
  FocusNode get _focus => widget.focusNode ?? _own;

  @override
  void initState() {
    super.initState();
    _focus.addListener(_onFocusChanged);
  }

  @override
  void didUpdateWidget(Field oldWidget) {
    super.didUpdateWidget(oldWidget);
    // A field rebuilt with a different node listens to the new one: a given
    // node belongs to the caller, so the old listener is only removed.
    if (oldWidget.focusNode != widget.focusNode) {
      (oldWidget.focusNode ?? _own).removeListener(_onFocusChanged);
      _focus.addListener(_onFocusChanged);
    }
  }

  @override
  void dispose() {
    _focus.removeListener(_onFocusChanged);
    _own.dispose();
    super.dispose();
  }

  /// The border is `accent` while the field has the keyboard, so a change of
  /// focus is a change of what is drawn.
  void _onFocusChanged() => setState(() {});

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final error = widget.error;
    final label = widget.label;
    final edge = error != null
        ? e.err
        : _focus.hasFocus
        ? e.accent
        : e.border;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        if (label != null) ...[
          Text(label, style: e.small.tint(e.muted)),
          const SizedBox(height: Space.s6),
        ],
        Container(
          constraints: BoxConstraints(
            minHeight: widget._multiline || widget._grow
                ? Sizes.touch
                : Sizes.row,
          ),
          padding: EdgeInsets.symmetric(
            horizontal: Space.s8,
            vertical: widget._multiline || widget._grow ? Space.s8 : 0,
          ),
          alignment: widget._multiline
              ? Alignment.topLeft
              : Alignment.centerLeft,
          decoration: BoxDecoration(
            border: Border.all(color: edge, width: Sizes.border),
            borderRadius: BorderRadius.circular(Radii.control),
          ),
          child: _input(e),
        ),
        if (error != null) ...[
          const SizedBox(height: Space.s4),
          Text(error, style: e.small.tint(e.err)),
        ],
      ],
    );
  }

  /// What the border holds: the input itself, led by a magnifying glass on the
  /// search variant, which has no label above it to name it.
  Widget _input(Ember e) {
    final input = Material(
      type: MaterialType.transparency,
      child: TextField(
        controller: widget.controller,
        focusNode: _focus,
        autofocus: widget.autofocus,
        enabled: widget.enabled,
        onChanged: widget.onChanged,
        onSubmitted: widget.onSubmitted,
        minLines: widget._grow ? 1 : (widget._multiline ? 3 : null),
        maxLines: widget._multiline || widget._grow ? null : 1,
        obscureText: widget._secret,
        autocorrect: !widget._secret,
        enableSuggestions: !widget._secret,
        style: !widget.enabled
            ? (widget.mono ? e.mono.tint(e.muted) : e.body.tint(e.muted))
            : (widget.mono ? e.mono : e.body),
        cursorColor: e.accent,
        decoration: InputDecoration.collapsed(
          hintText: widget.hint,
          hintStyle: e.body.tint(e.faint),
        ),
      ),
    );
    if (!widget._search) return _sendsOnEnter(input);
    return Semantics(
      label: 'Search',
      child: Row(
        children: [
          Icon(Glyphs.search, size: Sizes.iconRow, color: e.muted),
          const SizedBox(width: Space.s8),
          Expanded(child: input),
        ],
      ),
    );
  }

  /// Lets Enter send [Field.onSend] while Shift+Enter makes a new line, unless
  /// an input method is composing.
  Widget _sendsOnEnter(Widget input) {
    final onSend = widget.onSend;
    if (onSend == null) return input;
    return Focus(
      canRequestFocus: false,
      onKeyEvent: (node, event) {
        if (event is! KeyDownEvent) return KeyEventResult.ignored;
        final key = event.logicalKey;
        if (key != LogicalKeyboardKey.enter &&
            key != LogicalKeyboardKey.numpadEnter) {
          return KeyEventResult.ignored;
        }
        if (HardwareKeyboard.instance.isShiftPressed) {
          return KeyEventResult.ignored;
        }
        if (widget.controller?.value.composing.isValid ?? false) {
          return KeyEventResult.ignored;
        }
        onSend();
        return KeyEventResult.handled;
      },
      child: input,
    );
  }
}
