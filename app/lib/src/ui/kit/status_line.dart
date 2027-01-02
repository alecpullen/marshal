import 'dart:async';

import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'cut_text.dart';
import 'dot.dart';
import 'motion.dart';
import 'thinking.dart';
import 'vocabulary.dart';

/// How the dot of a [StatusLine] reads.
enum StatusLineTone {
  /// Work is going on: the running dot, pulsing.
  busy,

  /// Nothing has been heard for a while: the idle dot.
  quiet,

  /// Not connected: the failed dot, still.
  off,
}

/// The time that has passed, in the short words a duration uses: "12s", then
/// "1m 5s", then "1h 5m".
String elapsedWords(Duration elapsed) {
  final seconds = elapsed.isNegative ? 0 : elapsed.inSeconds;
  if (seconds < 60) return '${seconds}s';
  final minutes = seconds ~/ 60;
  if (minutes < 60) return '${minutes}m ${seconds % 60}s';
  return '${minutes ~/ 60}h ${minutes % 60}m';
}

/// The last line of a conversation while its agent works (design-system.md
/// §5): a dot, a few words and the time that has passed. The words crossfade
/// as they change; the line's place does not move.
class StatusLine extends StatefulWidget {
  const StatusLine(
    this.words, {
    super.key,
    this.since,
    this.now,
    this.tone = StatusLineTone.busy,
    this.detail,
    this.thinking = false,
    this.child,
  });

  final String words;

  /// When it began. Null draws no time.
  final DateTime? since;

  /// The clock, for a test. Null counts by itself, once a second.
  final DateTime? now;
  final StatusLineTone tone;

  /// Whether the agent is thinking: the words are drawn with [ThinkingWords],
  /// with a soft light moving through them.
  final bool thinking;

  /// The latest line of output, in mono, cut to one line.
  final String? detail;

  /// Drawn under the words, in their column.
  final Widget? child;

  @override
  State<StatusLine> createState() => _StatusLineState();
}

class _StatusLineState extends State<StatusLine> {
  Timer? _clock;

  void _syncClock() {
    _clock?.cancel();
    _clock = widget.now == null && widget.since != null
        ? Timer.periodic(const Duration(seconds: 1), (_) {
            if (mounted) setState(() {});
          })
        : null;
  }

  @override
  void initState() {
    super.initState();
    _syncClock();
  }

  @override
  void didUpdateWidget(StatusLine old) {
    super.didUpdateWidget(old);
    if ((old.now == null) != (widget.now == null) ||
        (old.since == null) != (widget.since == null)) {
      _syncClock();
    }
  }

  @override
  void dispose() {
    _clock?.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final since = widget.since;
    final elapsed = since == null
        ? null
        : elapsedWords((widget.now ?? DateTime.now()).difference(since));
    final status = switch (widget.tone) {
      StatusLineTone.busy => Status.running,
      StatusLineTone.quiet => Status.idle,
      StatusLineTone.off => Status.failed,
    };
    final detail = widget.detail;
    final child = widget.child;
    return Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Padding(
          padding: const EdgeInsets.only(top: Space.s4),
          child: Dot(status, pulse: widget.tone == StatusLineTone.busy),
        ),
        const SizedBox(width: Space.s8),
        Expanded(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Expanded(
                    child: Semantics(
                      liveRegion: true,
                      child: FadeOnChange(
                        on: widget.words,
                        child: widget.thinking
                            ? ThinkingWords(widget.words)
                            : Text(widget.words, style: e.small.tint(e.muted)),
                      ),
                    ),
                  ),
                  if (elapsed != null) ...[
                    const SizedBox(width: Space.s8),
                    ExcludeSemantics(
                      child: Text(elapsed, style: e.monoSmall.tint(e.muted)),
                    ),
                  ],
                ],
              ),
              if (detail != null) ...[
                const SizedBox(height: Space.s2),
                CutText(detail, style: e.mono.tint(e.muted), maxLines: 1),
              ],
              ?child,
            ],
          ),
        ),
      ],
    );
  }
}

/// The words under a message sent from here: "Sending", then "Sent" with a
/// tick.
class SentMark extends StatelessWidget {
  const SentMark(this.words, {super.key, this.tick = false});
  final String words;
  final bool tick;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final label = Text(words, style: e.small.tint(e.muted));
    if (!tick) return label;
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        Icon(Glyphs.checkmark, size: Sizes.iconInline, color: e.muted),
        const SizedBox(width: Space.s4),
        Flexible(child: label),
      ],
    );
  }
}
