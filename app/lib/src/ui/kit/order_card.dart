import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'dot.dart';
import 'running_bar.dart';
import 'segments.dart';
import 'surface.dart';
import 'vocabulary.dart';

/// A selectable work-order card inside a [PipelineBay] (factory-floor.md §5).
class OrderCard extends StatelessWidget {
  const OrderCard({
    super.key,
    required this.code,
    required this.project,
    required this.title,
    required this.status,
    required this.doneSteps,
    required this.totalSteps,
    required this.progressLabel,
    required this.summaryLabel,
    required this.onTap,
    this.selected = false,
    this.summaryStatus,
  });

  final String code;
  final String project;
  final String title;
  final Status status;
  final int doneSteps;
  final int totalSteps;
  final String progressLabel;
  final String summaryLabel;
  final VoidCallback onTap;
  final bool selected;
  final Status? summaryStatus;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final tone = selected
        ? SurfaceTone.selected
        : switch (status) {
            Status.running => SurfaceTone.active,
            Status.needsYou => SurfaceTone.attention,
            Status.failed => SurfaceTone.failing,
            Status.ready || Status.idle => SurfaceTone.plain,
          };
    return Surface(
      level: SurfaceLevel.card,
      tone: tone,
      padding: const EdgeInsets.all(Space.s12),
      onTap: onTap,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          Row(
            children: [
              Expanded(
                child: Text(
                  '$code · $project',
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: e.monoSmall.tint(e.muted),
                ),
              ),
              const SizedBox(width: Space.s8),
              Dot(status, tooltip: status.word),
            ],
          ),
          const SizedBox(height: Space.s4),
          Text(
            title,
            style: e.bodyStrong,
            maxLines: 2,
            overflow: TextOverflow.ellipsis,
          ),
          const SizedBox(height: Space.s8),
          Segments(done: doneSteps, total: totalSteps, status: status),
          if (status == Status.running) ...[
            const SizedBox(height: Space.s6),
            RunningBar(tooltip: '$title running'),
          ],
          const SizedBox(height: Space.s8),
          Row(
            mainAxisAlignment: MainAxisAlignment.spaceBetween,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              // The count is a few characters ("Round 2", "3 PRs") and keeps
              // them; the summary beside it is what gives way.
              Text(
                progressLabel,
                maxLines: 1,
                style: e.monoSmall.tint(e.muted),
              ),
              const SizedBox(width: Space.s8),
              Flexible(
                child: Text(
                  summaryLabel,
                  // Two lines, not one: a station narrower than the words
                  // ("2 of 5 checks passed") would otherwise cut the part of
                  // them that matters.
                  maxLines: 2,
                  overflow: TextOverflow.ellipsis,
                  textAlign: TextAlign.end,
                  style: e.monoSmall.tint(summaryStatus?.color(e) ?? e.muted),
                ),
              ),
            ],
          ),
        ],
      ),
    );
  }
}
