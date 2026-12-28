import 'dart:async';

import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'ask_card.dart' show AskAction;
import 'box.dart';
import 'btn.dart';
import 'press.dart';
import 'vocabulary.dart';

/// One line under a plans card's words: what a plan lacks, or why one is left.
@immutable
class PlanNote {
  const PlanNote(this.text, {this.warn = false});

  final String text;

  /// Drawn as something to look at before pressing: the mark and the tone.
  final bool warn;
}

/// The card that approves plans (design-system.md §5). A press on it starts
/// real work, so the card guards its own buttons:
///
/// - they ignore presses for [settle] after the card first appears or
///   [identity] changes, so a second click meant for what was there before
///   cannot land on what is there now;
/// - a key held down presses once;
/// - none of them takes the keyboard by itself, and a button that had it does
///   not hand it to the card that replaces it.
class PlansCard extends StatefulWidget {
  const PlansCard({
    super.key,
    required this.identity,
    required this.title,
    this.lines = const [],
    this.notes = const [],
    this.actions = const [],
    this.quiet,
    this.busy,
    this.attention = true,
    this.details = const [],
  });

  /// How long a card that just changed ignores its buttons.
  static const settle = Duration(milliseconds: 600);

  /// Which card, in which state: what the buttons act on.
  final String identity;
  final String title;
  final List<String> lines;
  final List<PlanNote> notes;

  /// The first may be primary. Empty while there is nothing to press.
  final List<AskAction> actions;

  /// The way out that submits nothing, drawn after the others without an
  /// outline.
  final AskAction? quiet;

  /// What is being done, drawn in place of the buttons: "Starting…".
  final String? busy;

  /// Whether it waits on the person.
  final bool attention;

  /// What a person may look at or set before pressing, drawn under the notes:
  /// who builds and reviews each plan.
  final List<Widget> details;

  @override
  State<PlansCard> createState() => _PlansCardState();
}

class _PlansCardState extends State<PlansCard> {
  Timer? _settling;
  bool _settled = false;

  @override
  void initState() {
    super.initState();
    _settle();
  }

  @override
  void didUpdateWidget(PlansCard old) {
    super.didUpdateWidget(old);
    if (old.identity != widget.identity) _settle();
  }

  void _settle() {
    _settling?.cancel();
    _settled = false;
    _settling = Timer(PlansCard.settle, () => _settled = true);
  }

  @override
  void dispose() {
    _settling?.cancel();
    super.dispose();
  }

  static KeyEventResult _onKey(FocusNode node, KeyEvent event) {
    final activates =
        event.logicalKey == LogicalKeyboardKey.enter ||
        event.logicalKey == LogicalKeyboardKey.numpadEnter ||
        event.logicalKey == LogicalKeyboardKey.space;
    return event is KeyRepeatEvent && activates
        ? KeyEventResult.handled
        : KeyEventResult.ignored;
  }

  VoidCallback? _guarded(VoidCallback? tap) => tap == null
      ? null
      : () {
          if (_settled) tap();
        };

  Widget _quiet(Ember e, String label, VoidCallback? onTap) => Press(
    onTap: onTap,
    builder: (context, state) => Container(
      constraints: const BoxConstraints(minHeight: Sizes.control),
      padding: const EdgeInsets.symmetric(horizontal: Space.s12),
      decoration: BoxDecoration(
        color: state.hovered ? e.hover : null,
        borderRadius: BorderRadius.circular(Radii.control),
      ),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [Text(label, style: e.body.tint(e.muted))],
      ),
    ),
  );

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: Space.s8),
      child: Box(
        tone: widget.attention ? BoxTone.attention : BoxTone.plain,
        child: Semantics(
          container: true,
          liveRegion: true,
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Text(widget.title, style: e.title),
              for (final line in widget.lines) ...[
                const SizedBox(height: Space.s6),
                Text(line, style: e.body.tint(e.muted)),
              ],
              for (final note in widget.notes) ...[
                const SizedBox(height: Space.s6),
                Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    if (note.warn) ...[
                      Padding(
                        padding: const EdgeInsets.only(top: Space.s2),
                        child: Icon(
                          Glyphs.exclamationmark_triangle,
                          size: Sizes.iconRow,
                          color: e.warn,
                        ),
                      ),
                      const SizedBox(width: Space.s6),
                    ],
                    Expanded(
                      child: Text(note.text, style: e.small.tint(e.muted)),
                    ),
                  ],
                ),
              ],
              ...widget.details,
              if (widget.busy case final busy?) ...[
                const SizedBox(height: Space.s12),
                Text(busy, style: e.body.tint(e.muted)),
              ] else if (widget.actions.isNotEmpty || widget.quiet != null) ...[
                const SizedBox(height: Space.s12),
                // Keyed by what they act on: a new card has new buttons.
                Focus(
                  key: ValueKey(widget.identity),
                  canRequestFocus: false,
                  skipTraversal: true,
                  onKeyEvent: _onKey,
                  child: Wrap(
                    spacing: Space.s8,
                    runSpacing: Space.s8,
                    children: [
                      for (final action in widget.actions)
                        action.primary
                            ? Btn.primary(
                                action.label,
                                onTap: _guarded(action.onTap),
                                reason: _guarded(action.onTap) == null
                                    ? action.note
                                    : null,
                              )
                            : Btn(
                                action.label,
                                onTap: _guarded(action.onTap),
                                reason: _guarded(action.onTap) == null
                                    ? action.note
                                    : null,
                              ),
                      if (widget.quiet case final quiet?)
                        _quiet(e, quiet.label, _guarded(quiet.onTap)),
                    ],
                  ),
                ),
              ],
            ],
          ),
        ),
      ),
    );
  }
}
