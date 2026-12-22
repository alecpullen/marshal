import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'box.dart';
import 'meter.dart';
import 'pill.dart';
import 'state_message.dart';

/// One window in a [UsageMenuRow]: its name, its share and its reset.
@immutable
class UsageMenuWindow {
  const UsageMenuWindow({
    required this.label,
    required this.fraction,
    this.resetAt,
    this.limited = false,
  });

  /// The provider's own name for the window: "5 hours", "week", "month".
  final String label;

  /// How much is consumed, from 0 (nothing) to 1 (full).
  final double fraction;

  /// The window's reset in words, when the provider said: "14:00".
  final String? resetAt;

  /// Whether the provider reported the window as rate-limited.
  final bool limited;
}

/// One balance in a [UsageMenuRow]: money left.
@immutable
class UsageMenuBalance {
  const UsageMenuBalance({
    required this.label,
    required this.remaining,
    this.currency,
  });

  /// The provider's own name for the balance: "included", "purchased".
  final String label;
  final double remaining;
  final String? currency;

  /// The line the popover draws: "Included $72.50".
  String get words {
    final name = label.isEmpty ? 'Balance' : _capitalised(label);
    return '$name ${money(remaining)}';
  }

  /// [amount] as the design system writes money: the currency's symbol when
  /// it is the one every provider reports, and the code otherwise.
  String money(double amount) {
    final rounded = amount == amount.roundToDouble()
        ? amount.toStringAsFixed(0)
        : amount.toStringAsFixed(2);
    final code = (currency ?? '').toUpperCase();
    if (code.isEmpty || code == 'USD') return '\$$rounded';
    return '$rounded $code';
  }

  static String _capitalised(String text) =>
      text[0].toUpperCase() + text.substring(1);
}

/// One provider's reading in a [UsageMenu]: its name, the windows it
/// reported, the balances it holds, its plan, the reading's age and the
/// sentence its last poll failed with.
@immutable
class UsageMenuRow {
  const UsageMenuRow({
    required this.provider,
    required this.windows,
    this.balances = const [],
    this.age,
    this.plan,
    this.error,
  });

  /// The provider's name in the user's config.
  final String provider;

  final List<UsageMenuWindow> windows;
  final List<UsageMenuBalance> balances;

  /// How old the reading is, in words: "4m". Null when the bridge did not
  /// say when it was observed.
  final String? age;

  /// The plan the provider named, when it named one.
  final String? plan;

  /// The bridge's sentence for the newest attempt that failed beside the
  /// last good reading, if one did.
  final String? error;
}

/// The plan-usage popover the floor's usage indicator opens (usage UI design
/// §2.6, §3.5): one block per provider — its name, a `Meter` per window
/// (`Meter.fault` when the window is limited or at 90% or more), a line per
/// balance, the reading's age and its error sentence.
///
/// Loading, empty, stale and error are `StateMessage`s in place of the rows.
/// A stale reading keeps its numbers under the stale marker: it is shown,
/// never hidden (§3.3).
class UsageMenu extends StatelessWidget {
  const UsageMenu({
    super.key,
    required this.rows,
    this.loading = false,
    this.error,
    this.onRetry,
    this.stale = false,
    this.staleAge = 'now',
    this.maxHeight,
  });

  /// One entry per provider that reports a reading, in provider order.
  final List<UsageMenuRow> rows;

  /// Whether the first read is in flight: a loading message is drawn.
  final bool loading;

  /// Why the last read failed, when it did.
  final String? error;

  /// Reads again, offered with an error. Null draws the error as a fact.
  final VoidCallback? onRetry;

  /// Whether the held reading is older than ten minutes.
  final bool stale;

  /// How old the stale reading is, in words: "4m".
  final String staleAge;

  /// The most height the popover may take: the room the caller has under its
  /// anchor. The rows scroll inside it, so a long list on a short screen (a
  /// phone turned on its side) is reachable rather than cut off. Null leaves
  /// the popover as tall as its rows.
  final double? maxHeight;

  @override
  Widget build(BuildContext context) {
    final cap = maxHeight;
    return SizedBox(
      width: Layout.sidebar,
      child: ConstrainedBox(
        constraints: BoxConstraints(maxHeight: cap ?? double.infinity),
        // The popover is as tall as its rows. A message's own column and the
        // rows' column both fill the height they are given, and an overlay
        // gives a popover the whole screen's, so the body sits in a column
        // that shrinks to it (usage UI design §2.6).
        // A popover sits over the page, so it carries its own fill: a Box is
        // unfilled, and the page would show through its rows.
        child: DecoratedBox(
          decoration: BoxDecoration(
            color: Ember.of(context).bg,
            borderRadius: BorderRadius.circular(Radii.panel),
          ),
          child: Box(
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Flexible(child: SingleChildScrollView(child: _body(context))),
              ],
            ),
          ),
        ),
      ),
    );
  }

  Widget _body(BuildContext context) {
    final e = Ember.of(context);
    if (loading) return const StateMessage.loading(lines: 3);
    final error = this.error;
    if (rows.isEmpty) {
      if (error != null && error.isNotEmpty) {
        final retry = onRetry;
        return retry == null
            ? StateMessage.empty(message: error)
            : StateMessage.error(
                message: error,
                retry: StateAction('Try again', onTap: retry),
              );
      }
      return const StateMessage.empty(
        message: 'No provider reports plan usage.',
      );
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (stale) ...[
          StateMessage.stale(age: staleAge),
          const SizedBox(height: Space.s12),
        ],
        for (var i = 0; i < rows.length; i++) ...[
          if (i > 0) const SizedBox(height: Space.s12),
          _row(context, e, rows[i]),
        ],
      ],
    );
  }

  Widget _row(BuildContext context, Ember e, UsageMenuRow row) {
    final plan = row.plan;
    final age = row.age;
    final sentence = row.error;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Row(
          children: [
            Expanded(
              child: Text(
                row.provider,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: e.bodyStrong,
              ),
            ),
            if (plan != null && plan.isNotEmpty) ...[
              const SizedBox(width: Space.s8),
              Pill(plan),
            ],
          ],
        ),
        for (final window in row.windows) ...[
          const SizedBox(height: Space.s8),
          _window(window),
        ],
        for (final balance in row.balances) ...[
          const SizedBox(height: Space.s6),
          Text(balance.words, style: e.monoSmall.tint(e.muted)),
        ],
        if (age != null && age.isNotEmpty) ...[
          const SizedBox(height: Space.s8),
          Text('Read $age ago', style: e.small.tint(e.muted)),
        ],
        if (sentence != null && sentence.isNotEmpty) ...[
          const SizedBox(height: Space.s8),
          Text('The last read failed: $sentence', style: e.small.tint(e.err)),
        ],
      ],
    );
  }

  Widget _window(UsageMenuWindow window) {
    final share = window.fraction.clamp(0.0, 1.0);
    final label = window.resetAt == null
        ? window.label
        : '${window.label} · resets ${window.resetAt}';
    final value = '${(share * 100).round()}%';
    final fault = window.limited || share >= 0.9;
    if (fault) {
      return Meter.fault(
        label: label,
        value: value,
        fraction: share,
        tooltip: window.limited ? '$label: $value, limited' : '$label: $value',
      );
    }
    return Meter(
      label: label,
      value: value,
      fraction: share,
      tooltip: window.limited ? '$label: $value, limited' : '$label: $value',
    );
  }
}
