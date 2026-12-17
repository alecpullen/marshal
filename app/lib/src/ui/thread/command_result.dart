import '../../model/composer_model.dart';
import '../kit/kit.dart';

/// What a command produced, drawn under the composer (composer decision 2).
///
/// A command answers with text for the transcript, or with a panel of rows —
/// a header, then a title and its detail. The panel is drawn read-only here:
/// its row actions and drill-ins are the terminal's, and a client that offered
/// half of them would offer a panel that does not work (composer non-goals).
class CommandResultView extends StatelessWidget {
  const CommandResultView({
    super.key,
    required this.name,
    required this.result,
    this.onDismiss,
  });

  /// The command that ran, without its slash.
  final String name;

  /// What it answered, in the model's own shape: `ui/` reads `model/` and never
  /// the client contract (design-system.md §11's boundary).
  final CommandOutput result;

  /// Dismisses the output. Null draws no close control.
  final VoidCallback? onDismiss;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    // A command's output can be long, and it is drawn in the composer's slot:
    // capped to two fifths of the screen and scrolling inside that, it can
    // never push the field it belongs to off the screen — which is what a
    // panel of rows did on a phone held sideways (native apps 3, task 2).
    return ConstrainedBox(
      constraints: BoxConstraints(
        maxHeight: MediaQuery.sizeOf(context).height * 2 / 5,
      ),
      child: Box(
        child: SingleChildScrollView(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Row(
                children: [
                  Expanded(
                    child: Text(
                      '/$name',
                      style: e.monoSmall.tint(e.muted),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                    ),
                  ),
                  if (onDismiss != null)
                    IconBtn(
                      Glyphs.xmark,
                      tooltip: 'Dismiss this command\'s output',
                      onTap: onDismiss,
                    ),
                ],
              ),
              if (result.hasText) ...[
                const SizedBox(height: Space.s8),
                for (final paragraph in _paragraphs(result.text!))
                  Padding(
                    padding: const EdgeInsets.only(bottom: Space.s6),
                    child: Text(paragraph, style: e.body),
                  ),
              ],
              if (result.hasPanel) ...[
                if (result.title != null && result.title!.isNotEmpty) ...[
                  const SizedBox(height: Space.s8),
                  Text(result.title!, style: e.title),
                ],
                const SizedBox(height: Space.s8),
                for (final row in result.rows) _Row(row: row),
                if (result.footer != null && result.footer!.isNotEmpty) ...[
                  const SizedBox(height: Space.s8),
                  Text(result.footer!, style: e.small.tint(e.muted)),
                ],
              ],
            ],
          ),
        ),
      ),
    );
  }

  /// A command's text as paragraphs, one per blank-line-separated run.
  static List<String> _paragraphs(String text) => [
    for (final block in text.split(RegExp(r'\n\s*\n')))
      if (block.trim().isNotEmpty) block.trimRight(),
  ];
}

/// One row of a command's panel: a section header, or a title with its detail.
class _Row extends StatelessWidget {
  const _Row({required this.row});

  final CommandOutputRow row;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    if (row.isHeader) {
      return Padding(
        padding: const EdgeInsets.only(top: Space.s8, bottom: Space.s4),
        child: Label(row.header!),
      );
    }
    final text = row.text;
    final detail = row.detail;
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s4),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          if (text != null && text.isNotEmpty)
            Expanded(flex: 2, child: Text(text, style: e.mono, maxLines: 2)),
          if (detail != null && detail.isNotEmpty) ...[
            if (text != null && text.isNotEmpty)
              const SizedBox(width: Space.s12),
            Expanded(
              flex: 3,
              child: Text(
                detail,
                style: e.small.tint(e.muted),
                maxLines: 2,
                overflow: TextOverflow.ellipsis,
              ),
            ),
          ],
        ],
      ),
    );
  }
}
