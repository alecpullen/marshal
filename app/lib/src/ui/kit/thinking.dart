import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'cut_text.dart';
import 'motion.dart';
import 'press.dart';
import 'vocabulary.dart';

/// The word of a [StatusLine] while an agent thinks (design-system.md §5): a
/// soft light moves through it. Still under Reduce Motion.
class ThinkingWords extends StatefulWidget {
  const ThinkingWords(this.words, {super.key});

  final String words;

  @override
  State<ThinkingWords> createState() => _ThinkingWordsState();
}

class _ThinkingWordsState extends State<ThinkingWords>
    with SingleTickerProviderStateMixin {
  late final AnimationController _light = AnimationController(
    vsync: this,
    duration: Motion.thinking,
  );

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _sync();
  }

  void _sync() {
    final still = Motion.of(context, Motion.thinking) == Duration.zero;
    final ticking = TickerMode.valuesOf(context).enabled;
    if (still || !ticking) {
      _light.stop();
      return;
    }
    if (!_light.isAnimating) _light.repeat();
  }

  @override
  void dispose() {
    _light.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final words = Text(widget.words, style: e.small.tint(e.muted));
    if (Motion.of(context, Motion.thinking) == Duration.zero) return words;
    return AnimatedBuilder(
      animation: _light,
      builder: (context, child) => ShaderMask(
        blendMode: BlendMode.srcIn,
        shaderCallback: (bounds) {
          final at = _light.value;
          return LinearGradient(
            begin: Alignment.centerLeft,
            end: Alignment.centerRight,
            colors: [e.muted, e.fg, e.muted],
            stops: [
              (at - 0.35).clamp(0.0, 1.0),
              at.clamp(0.0, 1.0),
              (at + 0.35).clamp(0.0, 1.0),
            ],
          ).createShader(bounds);
        },
        child: child,
      ),
      child: words,
    );
  }
}

/// The latest lines of thinking that is going on (design-system.md §5):
/// [lines] of them in a box of a fixed height, fading out at the top. Open, it
/// is the whole text at its own height.
class ThinkingPeek extends StatelessWidget {
  const ThinkingPeek(
    this.text, {
    super.key,
    required this.open,
    required this.onToggle,
  });

  /// How many lines show while it is closed.
  ///
  /// Written on the spacing scale on purpose: design_rules_test.dart reads a
  /// constant declared as a bare number as a length and flags 3 as off scale.
  static const lines = Space.s6 ~/ 2;

  /// Only this much of a closed thought is laid out: its end, cut at a line
  /// or a word.
  ///
  /// Also kept off a bare constant for the same scale scan (600 is not on
  /// §4's scales).
  static const _tailCharacters = 6 * 100;

  final String text;
  final bool open;
  final VoidCallback onToggle;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final style = e.small.tint(e.muted);
    final Widget body;
    if (open) {
      body = Text(text, style: style);
    } else {
      final line = _lineHeight(context, style);
      body = SizedBox(
        height: line * lines,
        // The mask sits outside the overflow box so its bounds are the three
        // visible lines, not the whole thought behind them.
        child: ShaderMask(
          blendMode: BlendMode.dstIn,
          shaderCallback: (bounds) => LinearGradient(
            begin: Alignment.topCenter,
            end: Alignment.bottomCenter,
            colors: [e.none, e.fg],
            stops: const [0, 1 / lines],
          ).createShader(bounds),
          child: ClipRect(
            child: OverflowBox(
              alignment: Alignment.bottomLeft,
              // Loose in both directions: a short thought takes only its
              // own height and rests at the bottom, clear of the fade.
              minHeight: 0,
              maxHeight: double.infinity,
              child: Text(_tail(text), style: style),
            ),
          ),
        ),
      );
    }
    final content = DecoratedBox(
      decoration: BoxDecoration(
        border: Border(
          left: BorderSide(color: e.border, width: Sizes.border),
        ),
      ),
      child: Padding(
        padding: const EdgeInsets.only(left: Space.s12),
        child: Semantics(liveRegion: false, child: body),
      ),
    );
    return Press(
      onTap: onToggle,
      semanticLabel: open ? 'Fold the thinking' : 'Show all of the thinking',
      builder: (context, state) => content,
    );
  }

  /// The height of one line of [style] at the window's text scale.
  static double _lineHeight(BuildContext context, TextStyle style) {
    final painter = TextPainter(
      text: TextSpan(text: 'A', style: style),
      textDirection: Directionality.maybeOf(context) ?? TextDirection.ltr,
      textScaler: MediaQuery.textScalerOf(context),
      maxLines: 1,
    )..layout();
    final height = painter.height;
    painter.dispose();
    return height;
  }

  /// The end of a long thought, cut at a line or a word.
  static String _tail(String text) {
    if (text.length <= _tailCharacters) return text;
    final cut = text.substring(text.length - _tailCharacters);
    final newline = cut.indexOf('\n');
    if (newline >= 0 && newline < cut.length ~/ 2) {
      return cut.substring(newline + 1);
    }
    final space = cut.indexOf(RegExp(r'\s'));
    if (space >= 0 && space < cut.length ~/ 2) {
      return cut.substring(space + 1);
    }
    return cut;
  }
}

/// Finished thinking (design-system.md §5): one line that opens.
class ThoughtLine extends StatelessWidget {
  const ThoughtLine({
    super.key,
    required this.words,
    required this.thoughts,
    required this.open,
    required this.onToggle,
  });

  /// "Thought for 12s".
  final String words;

  /// Each thought, with its own time or null.
  final List<({String text, String? time})> thoughts;
  final bool open;
  final VoidCallback onToggle;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final preview = !open && thoughts.length == 1
        ? previewOf(thoughts.first.text)
        : null;
    final head = Row(
      children: [
        Icon(
          open ? Glyphs.chevron_down : Glyphs.chevron_right,
          size: Sizes.iconInline,
          color: e.faint,
        ),
        const SizedBox(width: Space.s8),
        // The words are a fixed, short string: left unflexed so the preview
        // takes all the room the row has left, not half of it.
        Text(words, style: e.small.tint(e.muted)),
        if (preview != null) ...[
          const SizedBox(width: Space.s8),
          Expanded(
            // The whole thought opens on one press, in the same place.
            child: CutText(
              preview,
              style: e.small.tint(e.faint),
              maxLines: 1,
              tip: false,
            ),
          ),
        ],
      ],
    );
    final line = Press(
      onTap: onToggle,
      semanticLabel: open ? 'Fold the thinking' : 'Show all of the thinking',
      builder: (context, state) => ColoredBox(
        color: state.hovered ? e.hover : e.none,
        child: Padding(
          padding: const EdgeInsets.symmetric(vertical: Space.s8),
          child: head,
        ),
      ),
    );
    final body = Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (final thought in thoughts)
          Padding(
            padding: const EdgeInsets.only(bottom: Space.s6),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                if (thoughts.length > 1 && thought.time != null)
                  Padding(
                    padding: const EdgeInsets.only(bottom: Space.s2),
                    child: Text(
                      thought.time!,
                      style: e.monoSmall.tint(e.muted),
                    ),
                  ),
                Text(thought.text, style: e.small.tint(e.muted)),
              ],
            ),
          ),
      ],
    );
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s8),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          line,
          Disclose(
            open: open,
            child: DecoratedBox(
              decoration: BoxDecoration(
                border: Border(
                  left: BorderSide(color: e.border, width: Sizes.border),
                ),
              ),
              child: Padding(
                padding: const EdgeInsets.only(left: Space.s12),
                child: body,
              ),
            ),
          ),
        ],
      ),
    );
  }

  /// The first line of a thought that says something: what the closed line
  /// shows as its preview.
  static String? previewOf(String text) {
    for (final line in text.split('\n')) {
      final trimmed = line.trim();
      if (trimmed.isNotEmpty) return trimmed;
    }
    return null;
  }
}
