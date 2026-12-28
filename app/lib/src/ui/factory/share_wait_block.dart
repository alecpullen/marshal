import '../kit/kit.dart';

/// What an item waiting for a provider's daily share says, and the three ways
/// on (spec S20). It draws only the actions it is given.
class ShareWaitBlock extends StatelessWidget {
  const ShareWaitBlock({
    super.key,
    required this.provider,
    required this.window,
    this.onMore,
    this.onChangeModel,
    this.onIgnore,
    this.until,
    this.failure,
  });

  final String provider;

  /// "week" or "month".
  final String window;

  /// What the ignore button says after "until", as the host worded the reset
  /// ("the week resets"). Null names the window itself, so a week resets and a
  /// month resets are never labelled with a day the host did not confirm.
  final String? until;

  final VoidCallback? onMore;
  final VoidCallback? onChangeModel;
  final VoidCallback? onIgnore;
  final String? failure;

  String get _ignoreLabel {
    final reset = (until ?? '').trim();
    if (reset.isNotEmpty) return 'Ignore until $reset';
    return 'Ignore until the $window resets';
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final muted = e.small.tint(e.muted);
    final actions = <Widget>[
      if (onMore != null) Btn.primary('Use more today', onTap: onMore),
      if (onChangeModel != null) Btn('Change the model', onTap: onChangeModel),
      if (onIgnore != null) Btn(_ignoreLabel, onTap: onIgnore),
    ];
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(
          'Waiting for tomorrow\u2019s share of $provider',
          style: e.bodyStrong,
        ),
        const SizedBox(height: Space.s4),
        Text(
          'It cannot move to another provider now. It starts by itself after '
          'midnight.',
          style: muted,
        ),
        if (actions.isNotEmpty) ...[
          const SizedBox(height: Space.s12),
          Wrap(spacing: Space.s8, runSpacing: Space.s8, children: actions),
        ],
        if (failure case final failure? when failure.isNotEmpty) ...[
          const SizedBox(height: Space.s8),
          Text(failure, style: e.small.tint(e.err)),
        ],
      ],
    );
  }
}
