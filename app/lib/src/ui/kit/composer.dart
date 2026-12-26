import 'dart:math' as math;

import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';
import 'package:material_ui/material_ui.dart'
    show InputDecoration, Material, MaterialType, TextField;

import '../tokens.dart';
import 'btn.dart';
import 'icon_btn.dart';
import 'menu.dart';
import 'pill.dart';
import 'press.dart';
import 'tip.dart';
import 'vocabulary.dart';

/// One thing a send will carry besides its text — a file the person mentioned,
/// a text file they attached — drawn as a chip above the field with the
/// control that takes it off.
@immutable
class ComposerChip {
  const ComposerChip({
    required this.label,
    required this.onRemove,
    this.tooltip,
  });

  /// What the chip says: a path, a file name.
  final String label;

  /// What removing it does.
  final VoidCallback onRemove;

  /// What the chip is, when its label alone does not say. Also the accessible
  /// name of the control that removes it.
  final String? tooltip;
}

/// A comment the next message carries: what it is on, the words it quotes and
/// what was written.
@immutable
class ComposerQuote {
  const ComposerQuote({
    required this.on,
    required this.quote,
    required this.text,
    required this.onRemove,
  });

  /// "Plan 2 (Sign-in)".
  final String on;
  final String quote;
  final String text;
  final VoidCallback onRemove;
}

/// One chip of a composer that chooses something before a send: the project,
/// who runs it. [label] is the value in use.
@immutable
class ComposerPick {
  const ComposerPick({
    required this.label,
    required this.tooltip,
    required this.choices,
    this.tail = '',
    this.sheetTitle,
  });

  final String label;
  final String tooltip;
  final List<MenuChoice> choices;

  /// The title of the sheet a narrow window shows the choices in; see
  /// `Menu.sheetTitle`.
  final String? sheetTitle;

  /// Words after [label] that never shorten — a joined model and effort pick's
  /// effort (" · High"). Only [label] is cut when the row is tight.
  final String tail;
}

/// The one field a thread is driven from (design-system.md §5): the text, the
/// permission mode and the model, and the button that sends or steers.
///
/// While the agent is running the button steers and a Stop control stands
/// beside it; otherwise the button starts a turn. A session the user can only
/// read has no field at all: it has one line saying why.
class Composer extends StatelessWidget {
  const Composer({
    super.key,
    required this.controller,
    required this.hint,
    this.running = false,
    this.readOnly = false,
    this.readOnlyReason,
    this.mode = 'Ask',
    this.model,
    this.modelTooltip = 'Model',
    this.modelChoices,
    this.effort,
    this.effortTooltip = 'Effort',
    this.effortChoices,
    this.menuFooter,
    this.onSend,
    this.onStop,
    this.onMode,
    this.onModel,
    this.onEffort,
    this.suggestions,
    this.onSuggestionMove,
    this.onSuggestionChoose,
    this.onSuggestionDismiss,
    this.chips = const [],
    this.onAttach,
    this.focusNode,
    this.talk = false,
    this.picks = const [],
    this.attachChoices = const [],
    this.autofocus = false,
    this.sendBlocked,
    this.quotes = const [],
  });

  /// Comments the next message carries, each drawn as the lines it quotes
  /// above the field.
  final List<ComposerQuote> quotes;

  /// Drawn as a talk's box: the paperclip first, then the chips, and an arrow
  /// for Send.
  final bool talk;

  /// Chips drawn before the model, on a [talk] box.
  final List<ComposerPick> picks;

  /// More the paperclip offers beside a file: a recipe, an issue. Empty makes
  /// the paperclip open the file dialog at once.
  final List<MenuChoice> attachChoices;

  /// The words said for a Send that is off, in every composer and not only a
  /// talk's. It is the button's tooltip as well as its semantic label.
  final String? sendBlocked;

  /// Whether the field takes the keyboard when it is drawn.
  final bool autofocus;

  final TextEditingController controller;

  /// The field's own focus node, when the host restores focus to it later.
  /// Null gives the field whatever node [TextField] makes.
  final FocusNode? focusNode;

  /// What the field says when it is empty: "Reply to the agent…", "Steer the
  /// agent…".
  final String hint;

  /// Whether a turn is running, which makes the button steer and shows Stop.
  final bool running;

  /// Whether the session can only be read. The field is replaced by
  /// [readOnlyReason].
  final bool readOnly;

  /// Why the session is read-only, in words. Required when [readOnly].
  final String? readOnlyReason;

  /// The permission mode chip's label; no chip is drawn when it is null, as a
  /// mode that is not known is no fact to state.
  final String? mode;

  /// The model chip's label; no chip is drawn when it is null.
  final String? model;

  /// The model chip's tooltip, which names whose model it is where the
  /// conversation is on another agent.
  final String modelTooltip;

  /// The choices an open model menu offers. Null makes the chip a plain
  /// button that calls [onModel].
  final List<MenuChoice>? modelChoices;

  /// The effort chip's label; no chip is drawn when it is null.
  final String? effort;

  /// The effort chip's tooltip.
  final String effortTooltip;

  /// The choices an open effort menu offers. Null makes the chip a plain
  /// button that calls [onEffort].
  final List<MenuChoice>? effortChoices;

  /// One quiet line under an open menu's choices.
  final String? menuFooter;

  /// Sends the draft. Null disables the button — an empty draft, or a
  /// read-only session.
  final VoidCallback? onSend;

  /// Stops the running turn. Null while nothing runs.
  final VoidCallback? onStop;

  /// Opens the permission-mode menu.
  final VoidCallback? onMode;

  /// Opens the model menu.
  final VoidCallback? onModel;

  /// Opens the effort menu.
  final VoidCallback? onEffort;

  /// The open suggestion menu, drawn above the field because that is where
  /// the text it completes is (`SuggestionMenu`). Null draws none.
  final Widget? suggestions;

  /// Moves the open menu's selection by [step] rows. The field keeps the
  /// keyboard while the menu is open — a suggestion list that took it would
  /// stop the person typing the word it is completing — so the field forwards
  /// arrows, Enter and Escape here instead.
  final void Function(int step)? onSuggestionMove;

  /// Chooses the open menu's selected row. Enter reaches this while the menu is
  /// open, so Enter completes rather than sends.
  final VoidCallback? onSuggestionChoose;

  /// Closes the open menu without choosing.
  final VoidCallback? onSuggestionDismiss;

  /// What this send will carry besides its text. Drawn as removable chips
  /// above the field, so a mentioned file is visible as a reference rather
  /// than a word in the sentence.
  final List<ComposerChip> chips;

  /// Opens the host's file dialog. Null leaves the paperclip disabled, which is
  /// what a build with no picker shows. There is no dictation control: the
  /// system's own dictation works in the field on macOS, iOS and in a browser,
  /// and a button that does nothing is worse than none.
  final VoidCallback? onAttach;

  /// A chip that opens a menu when it has one: the kit's one clickable, so an
  /// actionable chip behaves like every other control.
  Widget _chip(BuildContext context, Widget pill, VoidCallback? onTap) {
    if (onTap == null) return pill;
    final e = Ember.of(context);
    return Press(
      onTap: onTap,
      radius: Radii.full,
      builder: (context, state) => DecoratedBox(
        decoration: BoxDecoration(
          color: state.hovered ? e.hover : null,
          borderRadius: BorderRadius.circular(Radii.full),
        ),
        child: pill,
      ),
    );
  }

  /// A chip that opens a menu when the caller gave it choices, and otherwise
  /// calls its plain tap handler.
  Widget _anchored(
    BuildContext context,
    Widget pill,
    List<MenuChoice>? choices,
    VoidCallback? onTap, {
    String? sheetTitle,
  }) {
    if (choices == null || choices.isEmpty) return _chip(context, pill, onTap);
    return Menu(
      choices: choices,
      footer: menuFooter,
      sheetTitle: sheetTitle,
      anchor: (context, toggle) => _chip(context, pill, toggle),
    );
  }

  /// A choosing chip of a [talk] box: the value, then the mark that it opens.
  /// [horizontal] is its side padding: a phone tightens it a step so a row of
  /// picks keeps a few letters of each label.
  Widget _pick(Ember e, ComposerPick pick, {double horizontal = Space.s12}) =>
      Tip(
        message: pick.tooltip,
        child: Container(
          constraints: const BoxConstraints(
            minHeight: Sizes.control,
            maxWidth: Layout.sidebar,
          ),
          padding: EdgeInsets.symmetric(horizontal: horizontal),
          decoration: BoxDecoration(
            border: Border.all(color: e.border, width: Sizes.border),
            borderRadius: BorderRadius.circular(Radii.full),
          ),
          child: Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              Flexible(
                child: Text(
                  pick.label,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: e.small,
                ),
              ),
              if (pick.tail.isNotEmpty)
                Text(pick.tail, maxLines: 1, softWrap: false, style: e.small),
              const SizedBox(width: Space.s6),
              Icon(Glyphs.chevron_down, size: Sizes.iconInline, color: e.muted),
            ],
          ),
        ),
      );

  Widget _quote(Ember e, ComposerQuote quote) => Padding(
    padding: const EdgeInsets.only(bottom: Space.s6),
    child: Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Expanded(
          child: DecoratedBox(
            decoration: BoxDecoration(
              border: Border(
                left: BorderSide(color: e.border, width: Space.s2),
              ),
            ),
            child: Padding(
              padding: const EdgeInsets.only(left: Space.s8),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Text(
                    '${quote.on}: ${quote.quote}',
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: e.small.tint(e.muted),
                  ),
                  Text(
                    quote.text,
                    maxLines: 2,
                    overflow: TextOverflow.ellipsis,
                    style: e.small,
                  ),
                ],
              ),
            ),
          ),
        ),
        IconBtn(
          Glyphs.xmark_circle_fill,
          tooltip: 'Remove this comment',
          onTap: quote.onRemove,
        ),
      ],
    ),
  );

  /// Whether Return is the on-screen keyboard's new line.
  static bool get _softKeyboard =>
      defaultTargetPlatform == TargetPlatform.android ||
      defaultTargetPlatform == TargetPlatform.iOS;

  /// Enter does what the Send button does; Shift+Enter is left to the field
  /// for a new line, as every key is while an input method is composing.
  KeyEventResult _sendKey(FocusNode node, KeyEvent event) {
    if (event.logicalKey != LogicalKeyboardKey.enter &&
        event.logicalKey != LogicalKeyboardKey.numpadEnter) {
      return KeyEventResult.ignored;
    }
    final keys = HardwareKeyboard.instance;
    final chord = keys.isControlPressed || keys.isMetaPressed;
    if (keys.isShiftPressed || keys.isAltPressed) return KeyEventResult.ignored;
    if (!chord && _softKeyboard) return KeyEventResult.ignored;
    // While a menu is open Enter picks from it.
    if (suggestions != null) return KeyEventResult.ignored;
    if (controller.value.composing.isValid) {
      return KeyEventResult.ignored;
    }
    // Handled even when nothing is sent, so Enter never leaves a stray line.
    if (event is KeyDownEvent && controller.text.trim().isNotEmpty) {
      onSend?.call();
    }
    return KeyEventResult.handled;
  }

  /// [send] under the words that say which keys do it, where keys are typed,
  /// or the words that say why it is off whenever it is.
  Widget _sendTip(BuildContext context, Widget send) {
    final tip =
        sendBlocked ??
        (_softKeyboard || MediaQuery.sizeOf(context).width < Layout.narrow
            ? null
            : 'Enter to send, Shift+Enter for a new line');
    return tip == null ? send : Tip(message: tip, child: send);
  }

  Widget _paperclip() {
    if (attachChoices.isEmpty) {
      return IconBtn(
        Glyphs.paperclip,
        tooltip: 'Attach a text file',
        onTap: onAttach,
      );
    }
    return Menu(
      icon: true,
      choices: [
        if (onAttach != null)
          MenuChoice('A text file', 'From this computer', onSelect: onAttach),
        ...attachChoices,
      ],
      anchor: (context, toggle) =>
          IconBtn(Glyphs.paperclip, tooltip: 'Attach', onTap: toggle),
    );
  }

  /// The leading chips in the row's order, each with what measuring it takes
  /// on a narrow window.
  List<_LeadingChip> _leading(
    BuildContext context,
    Ember e,
    String? mode,
    String? model,
    String? effort, {
    required bool narrowTalk,
  }) {
    final pad = narrowTalk ? Space.s4 : Space.s12;
    final pickOverhead =
        2 * pad + 2 * Sizes.border + Space.s6 + Sizes.iconInline;
    const pillOverhead =
        2 * Space.s8 + 2 * Sizes.border + Sizes.iconInline + Space.s4;
    return [
      if (talk)
        _LeadingChip(
          widget: _paperclip(),
          overhead: Sizes.touch,
          shrinkable: false,
        ),
      for (final pick in picks)
        _LeadingChip(
          widget: _anchored(
            context,
            _pick(e, pick, horizontal: pad),
            pick.choices,
            null,
            sheetTitle: pick.sheetTitle,
          ),
          label: pick.label,
          tail: pick.tail,
          style: e.small,
          overhead: pickOverhead,
        ),
      if (mode != null)
        _LeadingChip(
          widget: _chip(
            context,
            ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: Layout.sidebar),
              child: Pill.icon(
                mode,
                icon: Glyphs.shield,
                tooltip: 'Permission mode',
              ),
            ),
            onMode,
          ),
          label: mode,
          style: e.caption,
          overhead: pillOverhead,
        ),
      // A talk's model and effort read as its other chips.
      if (model != null && talk)
        _LeadingChip(
          widget: _anchored(
            context,
            _pick(
              e,
              ComposerPick(
                label: model,
                tooltip: modelTooltip,
                choices: const [],
              ),
              horizontal: pad,
            ),
            modelChoices,
            onModel,
          ),
          label: model,
          style: e.small,
          overhead: pickOverhead,
        ),
      if (effort != null && talk)
        _LeadingChip(
          widget: _anchored(
            context,
            _pick(
              e,
              ComposerPick(
                label: effort,
                tooltip: effortTooltip,
                choices: const [],
              ),
              horizontal: pad,
            ),
            effortChoices,
            onEffort,
          ),
          label: effort,
          style: e.small,
          overhead: pickOverhead,
        ),
      if (model != null && !talk)
        _LeadingChip(
          widget: _anchored(
            context,
            ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: Layout.sidebar),
              child: Pill.icon(
                model,
                icon: Glyphs.sparkles,
                tooltip: modelTooltip,
                mono: true,
              ),
            ),
            modelChoices,
            onModel,
          ),
          overhead: 0,
          shrinkable: false,
        ),
      if (effort != null && !talk)
        _LeadingChip(
          widget: _anchored(
            context,
            ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: Layout.sidebar),
              child: Pill.icon(
                effort,
                icon: Glyphs.gauge,
                tooltip: effortTooltip,
              ),
            ),
            effortChoices,
            onEffort,
          ),
          overhead: 0,
          shrinkable: false,
        ),
      if (!talk)
        _LeadingChip(
          widget: _paperclip(),
          overhead: Sizes.touch,
          shrinkable: false,
        ),
    ];
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    if (readOnly) {
      return Semantics(
        readOnly: true,
        child: DecoratedBox(
          decoration: BoxDecoration(
            border: Border.all(color: e.border, width: Sizes.border),
            borderRadius: BorderRadius.circular(Radii.control),
          ),
          child: Padding(
            padding: const EdgeInsets.symmetric(
              horizontal: Space.s12,
              vertical: Space.s12,
            ),
            child: Row(
              children: [
                Icon(Glyphs.lock, size: Sizes.iconRow, color: e.muted),
                const SizedBox(width: Space.s8),
                Expanded(
                  child: Text(
                    readOnlyReason ?? 'This transcript can only be read.',
                    style: e.body.tint(e.muted),
                  ),
                ),
              ],
            ),
          ),
        ),
      );
    }
    final mode = this.mode;
    final model = this.model;
    final effort = this.effort;
    final narrowTalk = talk && MediaQuery.sizeOf(context).width < Layout.narrow;
    final leading = _leading(
      context,
      e,
      mode,
      model,
      effort,
      narrowTalk: narrowTalk,
    );
    return DecoratedBox(
      decoration: BoxDecoration(
        color: talk ? e.card : null,
        border: Border.all(color: e.border, width: Sizes.border),
        borderRadius: BorderRadius.circular(Radii.panel),
      ),
      child: Padding(
        padding: EdgeInsets.fromLTRB(
          Space.s12,
          talk ? Space.s12 : Space.s4,
          Space.s8,
          Space.s8,
        ),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            if (suggestions != null) ...[
              suggestions!,
              const SizedBox(height: Space.s8),
            ],
            if (quotes.isNotEmpty) ...[
              ConstrainedBox(
                // Many comments scroll rather than push the field away.
                constraints: const BoxConstraints(maxHeight: Sizes.quotes),
                child: SingleChildScrollView(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [for (final quote in quotes) _quote(e, quote)],
                  ),
                ),
              ),
              const SizedBox(height: Space.s8),
            ],
            if (chips.isNotEmpty) ...[
              Wrap(
                spacing: Space.s8,
                runSpacing: Space.s6,
                crossAxisAlignment: WrapCrossAlignment.center,
                children: [
                  for (final chip in chips)
                    Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        ConstrainedBox(
                          constraints: const BoxConstraints(
                            maxWidth: Layout.sidebar,
                          ),
                          child: Pill(
                            chip.label,
                            tooltip: chip.tooltip,
                            mono: true,
                          ),
                        ),
                        IconBtn(
                          Glyphs.xmark_circle_fill,
                          tooltip: 'Remove ${chip.label}',
                          onTap: chip.onRemove,
                        ),
                      ],
                    ),
                ],
              ),
              const SizedBox(height: Space.s8),
            ],
            Material(
              type: MaterialType.transparency,
              // While a menu is open the field keeps the keyboard and forwards
              // the three keys the menu listens for. A list that took focus
              // would stop the person typing the word it is completing, and a
              // raw Enter reaches the field's shortcuts but never its
              // onSubmitted, so the forwarding has to wrap the field.
              child: CallbackShortcuts(
                bindings: suggestions == null
                    ? const <ShortcutActivator, VoidCallback>{}
                    : <ShortcutActivator, VoidCallback>{
                        const SingleActivator(
                          LogicalKeyboardKey.arrowDown,
                        ): () =>
                            onSuggestionMove?.call(1),
                        const SingleActivator(LogicalKeyboardKey.arrowUp): () =>
                            onSuggestionMove?.call(-1),
                        const SingleActivator(LogicalKeyboardKey.enter): () =>
                            onSuggestionChoose?.call(),
                        const SingleActivator(LogicalKeyboardKey.escape): () =>
                            onSuggestionDismiss?.call(),
                      },
                child: Focus(
                  canRequestFocus: false,
                  skipTraversal: true,
                  onKeyEvent: _sendKey,
                  child: TextField(
                    controller: controller,
                    focusNode: focusNode,
                    autofocus: autofocus,
                    minLines: talk && picks.isNotEmpty ? 3 : 1,
                    maxLines: 6,
                    style: e.body,
                    cursorColor: e.accent,
                    onSubmitted: (_) => onSend?.call(),
                    decoration: InputDecoration.collapsed(
                      hintText: hint,
                      hintStyle: e.body.tint(e.faint),
                    ),
                  ),
                ),
              ),
            ),
            const SizedBox(height: Space.s8),
            // One row, two ends: the chips lead and the actions trail. The
            // chips take the row's spare width and wrap inside it, so the
            // actions keep the end at every width — a group alone on a run of
            // a space-between wrap is drawn at that run's start, not its end.
            Row(
              // A talk's chips wrap on a narrow window; Send keeps the foot.
              crossAxisAlignment: talk
                  ? CrossAxisAlignment.end
                  : CrossAxisAlignment.center,
              children: [
                Expanded(
                  child: narrowTalk
                      ? _NarrowLeading(chips: leading)
                      : Wrap(
                          spacing: Space.s8,
                          runSpacing: Space.s6,
                          crossAxisAlignment: WrapCrossAlignment.center,
                          children: [for (final chip in leading) chip.widget],
                        ),
                ),
                const SizedBox(width: Space.s8),
                Wrap(
                  spacing: Space.s8,
                  runSpacing: Space.s6,
                  crossAxisAlignment: WrapCrossAlignment.center,
                  children: [
                    if (running && onStop != null)
                      Btn('Stop', icon: Glyphs.stop, onTap: onStop),
                    _sendTip(
                      context,
                      talk
                          ? Btn.primary(
                              '',
                              icon: Glyphs.arrow_up,
                              semanticLabel:
                                  sendBlocked ?? (running ? 'Steer' : 'Send'),
                              onTap: onSend,
                            )
                          : Btn.primary(
                              running ? 'Steer' : 'Send',
                              icon: Glyphs.arrow_up,
                              semanticLabel:
                                  sendBlocked ?? (running ? 'Steer' : 'Send'),
                              onTap: onSend,
                            ),
                    ),
                  ],
                ),
              ],
            ),
          ],
        ),
      ),
    );
  }
}

/// One leading chip of a narrow talk composer, with what measuring it takes:
/// the label that shortens, the tail that never does, and the rest of its
/// width.
class _LeadingChip {
  const _LeadingChip({
    required this.widget,
    required this.overhead,
    this.label = '',
    this.tail = '',
    this.style,
    this.shrinkable = true,
  });

  final Widget widget;

  /// The width besides [label]: padding, border, chevron, an icon, the tail.
  final double overhead;

  /// The words that shorten with an ellipsis when the row is tight.
  final String label;

  /// Words after [label] that are never cut — a joined pick's effort.
  final String tail;

  /// The style [label] and [tail] are drawn in.
  final TextStyle? style;

  /// Whether [label] may shorten; a paperclip has none.
  final bool shrinkable;
}

/// The width [text] draws at, in [style], at the window's text scale.
double _textWidth(BuildContext context, String text, TextStyle style) {
  final painter = TextPainter(
    text: TextSpan(text: text, style: style),
    textDirection: TextDirection.ltr,
    textScaler: MediaQuery.textScalerOf(context),
    maxLines: 1,
  )..layout();
  return painter.width;
}

/// A talk composer's leading chips on a narrow window: one Row, each chip's
/// label shortened from the longest first until the row fits, with every
/// label kept at least [Sizes.pickLabel] wide. A row that cannot fit even so —
/// a doubled text size, say — falls back to the same Wrap a wide window draws.
class _NarrowLeading extends StatelessWidget {
  const _NarrowLeading({required this.chips});

  final List<_LeadingChip> chips;

  @override
  Widget build(BuildContext context) => LayoutBuilder(
    builder: (context, constraints) {
      final widths = constraints.hasBoundedWidth
          ? _widths(context, constraints.maxWidth)
          : null;
      if (widths == null) {
        return Wrap(
          spacing: Space.s8,
          runSpacing: Space.s6,
          crossAxisAlignment: WrapCrossAlignment.center,
          children: [for (final chip in chips) chip.widget],
        );
      }
      return Row(
        children: [
          for (final (i, chip) in chips.indexed) ...[
            if (i > 0) const SizedBox(width: Space.s4),
            SizedBox(width: widths[i], child: chip.widget),
          ],
        ],
      );
    },
  );

  /// Each chip's width in [room], or null when the row must wrap instead.
  List<double>? _widths(BuildContext context, double room) {
    if (chips.isEmpty) return const [];
    final scaler = MediaQuery.textScalerOf(context);
    final gaps = Space.s4 * (chips.length - 1);
    final overheads = <double>[];
    final labels = <double>[];
    final floors = <double>[];
    var fixed = gaps;
    var floorTotal = 0.0;
    for (final chip in chips) {
      final style = chip.style;
      final double tail = chip.tail.isEmpty || style == null
          ? 0.0
          : _textWidth(context, chip.tail, style);
      final double overhead = chip.overhead + tail;
      final double natural = chip.shrinkable && style != null
          ? math.min(
              _textWidth(context, chip.label, style),
              math.max(0, Layout.sidebar - overhead),
            )
          : 0.0;
      final double floor = chip.shrinkable
          ? math.min(natural, scaler.scale(Sizes.pickLabel))
          : 0.0;
      overheads.add(overhead);
      labels.add(natural);
      floors.add(floor);
      fixed += overhead;
      floorTotal += floor;
    }
    if (fixed + floorTotal > room) return null;
    final natural = fixed + labels.fold<double>(0, (sum, w) => sum + w);
    if (natural <= room) {
      return [for (var i = 0; i < chips.length; i++) overheads[i] + labels[i]];
    }
    // Shrink the longest first until it meets the next, and go on: the cap
    // every label above it shares, found by bisection.
    var low = 0.0;
    var high = labels.fold<double>(0, math.max);
    for (var i = 0; i < 40; i++) {
      final cap = (low + high) / 2;
      var sum = 0.0;
      for (var j = 0; j < chips.length; j++) {
        sum += labels[j].clamp(floors[j], math.max(floors[j], cap));
      }
      if (fixed + sum <= room) {
        low = cap;
      } else {
        high = cap;
      }
    }
    return [
      for (var i = 0; i < chips.length; i++)
        overheads[i] + labels[i].clamp(floors[i], math.max(floors[i], low)),
    ];
  }
}
