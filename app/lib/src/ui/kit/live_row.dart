import 'dart:async';

import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'dot.dart';
import 'running_bar.dart';
import 'vocabulary.dart';

/// The row work is happening on (design-system.md §5): the running dot, what
/// the agent is doing now, and the latest line it has produced.
///
/// Inline calls keep the status dot still and can show elapsed time. The
/// detail is mono for command output and proportional for a sentence.
class LiveRow extends StatelessWidget {
  const LiveRow({
    super.key,
    required this.headline,
    this.detail,
    this.mono = false,
    this.failed = false,
    this.inline = false,
    this.startedAt,
    this.now,
  });

  /// What is happening: "Running the tests", "Reading the parser".
  final String headline;

  /// The latest line, while there is one.
  final String? detail;

  /// Whether [detail] is output (mono) rather than a sentence.
  final bool mono;

  /// Whether the work failed. A failed live row still shows its word, so the
  /// status is never colour alone.
  final bool failed;

  /// Whether this is an inline transcript row.
  final bool inline;
  final DateTime? startedAt;
  final DateTime? now;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final detail = this.detail;
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: Space.s4),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Padding(
            padding: const EdgeInsets.only(top: Space.s4),
            child: Dot(failed ? Status.failed : Status.running, pulse: !inline),
          ),
          const SizedBox(width: Space.s8),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  headline,
                  style: e.bodyStrong,
                  maxLines: 2,
                  overflow: TextOverflow.ellipsis,
                ),
                if (detail != null) ...[
                  const SizedBox(height: Space.s2),
                  Text(
                    detail,
                    style: (mono ? e.monoSmall : e.small).tint(e.muted),
                    maxLines: 3,
                    overflow: TextOverflow.ellipsis,
                  ),
                ],
                if (!failed && !inline) ...[
                  const SizedBox(height: Space.s4),
                  RunningBar(tooltip: '$headline running'),
                ],
              ],
            ),
          ),
          if (inline && !failed && startedAt != null) ...[
            const SizedBox(width: Space.s8),
            _Elapsed(startedAt: startedAt!, now: now),
          ],
        ],
      ),
    );
  }
}

class _Elapsed extends StatefulWidget {
  const _Elapsed({required this.startedAt, this.now});

  final DateTime startedAt;
  final DateTime? now;

  @override
  State<_Elapsed> createState() => _ElapsedState();
}

class _ElapsedState extends State<_Elapsed> {
  Timer? _clock;

  void _syncClock() {
    _clock?.cancel();
    _clock = widget.now == null
        ? Timer.periodic(const Duration(seconds: 1), (_) => setState(() {}))
        : null;
  }

  @override
  void initState() {
    super.initState();
    _syncClock();
  }

  @override
  void didUpdateWidget(_Elapsed oldWidget) {
    super.didUpdateWidget(oldWidget);
    if ((oldWidget.now == null) != (widget.now == null)) _syncClock();
  }

  @override
  void dispose() {
    _clock?.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final elapsed = (widget.now ?? DateTime.now()).difference(widget.startedAt);
    final seconds = elapsed.isNegative ? 0 : elapsed.inSeconds;
    final label = seconds < 60 ? '${seconds}s' : '${seconds ~/ 60}m';
    return Text(label, style: e.monoSmall.tint(e.muted));
  }
}
