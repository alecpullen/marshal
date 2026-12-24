import 'dart:async';

import '../../model/provider_usage_model.dart';
import '../../model/provider_words.dart';
import '../kit/kit.dart';

/// The plan-usage popover's rows: one per provider that reports, with each
/// window's reset time, the reading's age and the provider's failure.
List<UsageMenuRow> planUsageRows(ProviderUsageModel model) {
  final now = model.now;
  final rows = <UsageMenuRow>[];
  for (final host in model.hosts) {
    final answer = host.answer;
    final hostError = host.error ?? '';
    if (answer == null) {
      if (hostError.isNotEmpty) {
        rows.add(
          UsageMenuRow(
            provider: host.host,
            windows: const [],
            error: hostError,
          ),
        );
      }
      continue;
    }
    final age = model.ageOf(host.host);
    for (final provider in answer.providers) {
      final error = [
        if ((provider.error ?? '').isNotEmpty) provider.error!,
        if (hostError.isNotEmpty) hostError,
      ].join(' · ');
      rows.add(
        UsageMenuRow(
          provider: providerDisplayName(provider.provider),
          plan: provider.plan,
          age: age,
          windows: [
            for (final window in provider.windows ?? const <UsageWindow>[])
              UsageMenuWindow(
                label: window.label,
                fraction: window.used,
                resetAt: planWindowReset(window, now),
                limited: window.limited ?? false,
              ),
          ],
          balances: [
            for (final balance in provider.balances ?? const <UsageBalance>[])
              UsageMenuBalance(
                label: balance.label,
                remaining: balance.remaining,
                currency: balance.currency,
              ),
          ],
          error: error.isEmpty ? null : error,
        ),
      );
    }
  }
  return rows;
}

/// The bar's usage tracker: the fullest window across the hosts in scope, and
/// the popover with every window under it. No reading draws nothing.
class PlanUsageIndicator extends StatefulWidget {
  const PlanUsageIndicator(this.model, {super.key});

  final ProviderUsageModel model;

  @override
  State<PlanUsageIndicator> createState() => _PlanUsageIndicatorState();
}

class _PlanUsageIndicatorState extends State<PlanUsageIndicator> {
  final _menu = MenuController();

  void _toggle() {
    unawaited(widget.model.read());
    _menu.isOpen ? _menu.close() : _menu.open();
  }

  @override
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: widget.model,
    builder: (context, _) {
      final figure = widget.model.fullest;
      if (figure == null) return const SizedBox.shrink();
      final share = figure.fraction.clamp(0.0, 1.0);
      final value = '${(share * 100).round()}%';
      return Padding(
        padding: const EdgeInsets.only(right: Space.s12),
        child: _anchor(
          LineMeter(
            icon: '⚡',
            value: value,
            fraction: share,
            fault: figure.fault,
            tooltip:
                'Plan usage: $value${figure.fault ? ', near the limit' : ''}',
            onTap: _toggle,
          ),
        ),
      );
    },
  );

  /// Draws the popover under the indicator, its right edge on the indicator's,
  /// kept on screen.
  Widget _anchor(Widget indicator) => RawMenuAnchor(
    controller: _menu,
    consumeOutsideTaps: true,
    overlayBuilder: (context, info) {
      final below = info.anchorRect.bottomRight + const Offset(0, Space.s4);
      final left = (below.dx - Layout.sidebar).clamp(
        0.0,
        (info.overlaySize.width - Layout.sidebar).clamp(0.0, double.infinity),
      );
      return Positioned(
        left: left,
        top: below.dy,
        child: TapRegion(
          groupId: info.tapRegionGroupId,
          onTapOutside: (_) => _menu.close(),
          child: Appear(
            child: ListenableBuilder(
              listenable: widget.model,
              builder: (context, _) => UsageMenu(
                maxHeight: (info.overlaySize.height - below.dy - Space.s16)
                    .clamp(0.0, double.infinity),
                rows: planUsageRows(widget.model),
                loading: !widget.model.loaded && widget.model.error == null,
                error: widget.model.error,
                onRetry: () => unawaited(widget.model.read()),
                stale: widget.model.stale,
                staleAge: widget.model.oldestAge ?? '10m',
              ),
            ),
          ),
        ),
      );
    },
    builder: (context, controller, child) => indicator,
  );
}
