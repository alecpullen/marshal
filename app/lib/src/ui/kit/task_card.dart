import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'btn.dart';
import 'label.dart';
import 'surface.dart';

/// A short form of a long prompt, with the whole of it one press away
/// (design-system.md §5).
///
/// It is on `surface`, full width and left-aligned, so it never reads as the
/// person's own words (`TurnPrompt`). With a [title] it names a job and says
/// it in one [summary]; without one it shows the prompt's [excerpt], three
/// lines at most.
class TaskCard extends StatelessWidget {
  const TaskCard({
    super.key,
    required this.body,
    required this.open,
    required this.onToggle,
    this.title,
    this.summary,
    this.excerpt = '',
    this.links = const [],
  });

  /// The whole prompt, drawn when [open].
  final String body;

  /// Whether the whole prompt is shown.
  final bool open;

  /// Shows or hides it.
  final VoidCallback onToggle;

  /// The job: "Review R6, round 1".
  final String? title;

  /// The role, in one sentence.
  final String? summary;

  /// The first paragraph, when there is no [title].
  final String excerpt;

  /// Ways to what the job is about: the plan, the spec, the changes.
  final List<LabelLink> links;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final title = this.title;
    final summary = this.summary;
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s12),
      child: Surface(
        level: SurfaceLevel.surface,
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            if (title != null) Text(title, style: e.strong),
            if (summary != null) ...[
              const SizedBox(height: Space.s4),
              Text(summary, style: e.small.tint(e.muted)),
            ],
            if (title == null && !open)
              Text(
                excerpt,
                style: e.reading,
                maxLines: 3,
                overflow: TextOverflow.ellipsis,
              ),
            if (open) ...[
              if (title != null) const SizedBox(height: Space.s8),
              Text(body, style: e.small),
            ],
            const SizedBox(height: Space.s8),
            Wrap(
              spacing: Space.s8,
              runSpacing: Space.s8,
              children: [
                for (final link in links) Btn(link.text, onTap: link.onTap),
                Btn(open ? 'Show less' : 'Show it all', onTap: onToggle),
              ],
            ),
          ],
        ),
      ),
    );
  }
}
