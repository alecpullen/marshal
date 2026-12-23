import 'package:flutter/widgets.dart';

import '../tokens.dart';

/// One finding of a recorded review (design-system.md §5): what it is, one
/// sentence about it and the file it names.
///
/// A nit says nothing more about its severity; a finding a repair must answer
/// says so in words, in `err` or `warn`.
class FindingRow extends StatelessWidget {
  const FindingRow({
    super.key,
    required this.title,
    required this.severity,
    this.detail = '',
    this.file = '',
  });

  final String title;

  /// `blocking`, `should-fix` or `nit`.
  final String severity;

  final String detail;

  /// The file and line, or empty.
  final String file;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final word = switch (severity) {
      'blocking' => ('Blocking', e.err),
      'should-fix' => ('Should fix', e.warn),
      _ => null,
    };
    return DecoratedBox(
      decoration: BoxDecoration(
        border: Border(
          bottom: BorderSide(color: e.border, width: Sizes.border),
        ),
      ),
      child: Padding(
        padding: const EdgeInsets.symmetric(vertical: Space.s8),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text.rich(
              TextSpan(
                children: emphasis(title, e.bodyStrong, code: e.mono),
              ),
            ),
            if (detail.isNotEmpty) ...[
              const SizedBox(height: Space.s2),
              Text.rich(
                TextSpan(
                  children: emphasis(
                    detail,
                    e.small.tint(e.muted),
                    code: e.monoSmall.tint(e.muted),
                  ),
                ),
              ),
            ],
            if (word != null || file.isNotEmpty) ...[
              const SizedBox(height: Space.s2),
              Wrap(
                spacing: Space.s8,
                children: [
                  if (word != null)
                    Text(word.$1, style: e.caption.tint(word.$2)),
                  if (file.isNotEmpty)
                    Text(file, style: e.monoSmall.tint(e.muted)),
                ],
              ),
            ],
          ],
        ),
      ),
    );
  }
}
