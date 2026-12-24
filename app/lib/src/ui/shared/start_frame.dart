import '../kit/kit.dart';

/// The page of something not started yet (marshal-threads T6, T10): a
/// heading, a line under it and the box to write in, centred on a wide window.
/// On a phone the box sits at the foot, under the heading.
class StartFrame extends StatelessWidget {
  const StartFrame({
    super.key,
    required this.title,
    required this.heading,
    required this.text,
    required this.composer,
    this.notes = const [],
    this.below = const [],
  });

  /// The page's name, for the window's bar.
  final String title;
  final String heading;
  final String text;
  final Widget composer;

  /// What stands between the heading and the box: a refusal, a question.
  final List<Widget> notes;

  /// What stands under the box.
  final List<Widget> below;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final compact = MediaQuery.sizeOf(context).width < Layout.narrow;
    final head = Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Semantics(header: true, child: Text(heading, style: e.display)),
        const SizedBox(height: Space.s8),
        Text(this.text, style: e.reading.tint(e.muted)),
      ],
    );
    final box = Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (final note in notes) ...[note, const SizedBox(height: Space.s12)],
        composer,
        if (below.isNotEmpty) ...[
          const SizedBox(height: Space.s12),
          Wrap(spacing: Space.s8, runSpacing: Space.s8, children: below),
        ],
      ],
    );
    final body = LayoutBuilder(
      builder: (context, size) => SingleChildScrollView(
        child: ConstrainedBox(
          constraints: BoxConstraints(minHeight: size.maxHeight),
          child: Center(
            child: ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: Layout.reading),
              child: Padding(
                padding: EdgeInsets.all(compact ? Space.s12 : Space.s24),
                child: compact
                    ? ConstrainedBox(
                        constraints: BoxConstraints(
                          minHeight: (size.maxHeight - Space.s24).clamp(
                            0,
                            double.infinity,
                          ),
                        ),
                        child: Column(
                          mainAxisAlignment: MainAxisAlignment.spaceBetween,
                          crossAxisAlignment: CrossAxisAlignment.stretch,
                          children: [
                            const SizedBox.shrink(),
                            Padding(
                              padding: const EdgeInsets.symmetric(
                                vertical: Space.s16,
                              ),
                              child: head,
                            ),
                            box,
                          ],
                        ),
                      )
                    : Column(
                        mainAxisSize: MainAxisSize.min,
                        crossAxisAlignment: CrossAxisAlignment.stretch,
                        children: [
                          head,
                          const SizedBox(height: Space.s20),
                          box,
                        ],
                      ),
              ),
            ),
          ),
        ),
      ),
    );
    final bar = TopBarScope.maybeOf(context)?.bar(title: title);
    if (bar == null) return body;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        bar,
        Expanded(child: body),
      ],
    );
  }
}
