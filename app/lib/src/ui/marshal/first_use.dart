import '../kit/kit.dart';

/// Marshal's side of a conversation that has not begun (marshal-always-on D21):
/// what it watches, what it does by itself, what it asks first and what is
/// always the person's, then three ways to begin.
///
/// A starter fills the composer and sends nothing: the person's own message is
/// the first turn.
class MarshalFirstUse extends StatelessWidget {
  const MarshalFirstUse({
    super.key,
    required this.waiting,
    this.queued,
    this.onStart,
  });

  /// How many things wait on the person now.
  final int waiting;

  /// How many items are queued, or null while the factory was not read.
  final int? queued;

  /// Puts a starter's text in the composer.
  final void Function(String text)? onStart;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return LayoutBuilder(
      builder: (context, box) {
        // Three columns need the room of three, in the text's own units.
        final wide =
            box.maxWidth >=
            MediaQuery.textScalerOf(context).scale(Layout.palette);
        final count = queued;
        return SingleChildScrollView(
          padding: const EdgeInsets.symmetric(
            horizontal: Layout.pageSide,
            vertical: Space.s32,
          ),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              if (wide) const SizedBox(height: Space.s32),
              Text(
                'I’m watching the factory on this machine',
                style: wide ? e.largeTitle : e.heading,
              ),
              const SizedBox(height: Space.s12),
              Text(
                'When something changes, I’ll say what moved and why. When I '
                'need a decision, I’ll ask once, with a recommendation.',
                style: e.reading,
              ),
              const SizedBox(height: Space.s24),
              const Hairline(),
              const SizedBox(height: Space.s20),
              _columns(wide, const [
                _Limits('I’ll do these, and tell you', [
                  'Check and retry stuck work',
                  'Find out why it stopped',
                  'Draft a fix for you to approve',
                ]),
                _Limits('I’ll ask first', [
                  'Stop or close an item',
                  'Change what runs first',
                  'Give an item more rounds',
                ]),
                _Limits('Always yours', [
                  'Merge',
                  'Approve a plan',
                  'Change these limits',
                ]),
              ], gap: wide ? Space.s24 : Space.s20),
              const SizedBox(height: Space.s20),
              const Hairline(),
              const SizedBox(height: Space.s24),
              _columns(wide, [
                _Starter(
                  title: 'What needs me?',
                  detail: waiting == 0
                      ? 'Nothing is waiting now'
                      : waiting == 1
                      ? '1 thing is waiting'
                      : '$waiting things are waiting',
                  onTap: _start('What needs me?'),
                ),
                _Starter(
                  title: 'What’s holding up the queue?',
                  detail: count == null
                      ? 'And what would move it'
                      : '$count ${count == 1 ? 'item' : 'items'} queued',
                  onTap: _start('What’s holding up the queue?'),
                ),
                _Starter(
                  title: 'Watch something for me',
                  detail: 'I’ll follow it until it’s done',
                  onTap: _start('Watch this for me: '),
                ),
              ], gap: wide ? Space.s12 : Space.s8),
            ],
          ),
        );
      },
    );
  }

  VoidCallback? _start(String text) {
    final start = onStart;
    return start == null ? null : () => start(text);
  }

  static Widget _columns(
    bool wide,
    List<Widget> children, {
    required double gap,
  }) {
    if (!wide) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          for (final (index, child) in children.indexed) ...[
            if (index > 0) SizedBox(height: gap),
            child,
          ],
        ],
      );
    }
    return IntrinsicHeight(
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          for (final (index, child) in children.indexed) ...[
            if (index > 0) SizedBox(width: gap),
            Expanded(child: child),
          ],
        ],
      ),
    );
  }
}

class _Limits extends StatelessWidget {
  const _Limits(this.title, this.lines);

  final String title;
  final List<String> lines;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(title, style: e.strong),
        for (final line in lines) ...[
          const SizedBox(height: Space.s6),
          Text(line, style: e.body.tint(e.muted)),
        ],
      ],
    );
  }
}

class _Starter extends StatelessWidget {
  const _Starter({required this.title, required this.detail, this.onTap});

  final String title;
  final String detail;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Surface(
      padding: const EdgeInsets.all(Space.s16),
      onTap: onTap,
      child: SizedBox(
        width: double.infinity,
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(title, style: e.bodyStrong),
            const SizedBox(height: Space.s2),
            Text(detail, style: e.small.tint(e.muted)),
          ],
        ),
      ),
    );
  }
}
