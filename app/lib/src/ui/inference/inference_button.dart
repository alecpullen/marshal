import 'dart:async';

import 'package:flutter/services.dart';

import '../../model/inference_model.dart';
import '../kit/kit.dart';

/// What the panel and the page draw of one provider. [host] is written beside
/// the name when more than one host is in view.
ProviderReading providerReading(
  InferenceProvider provider,
  DateTime now, {
  String host = '',
}) => ProviderReading(
  name: host.isEmpty ? provider.name : '${provider.name} \u00B7 $host',
  tag: provider.tag,
  bars: [
    for (final window in provider.windows)
      ProviderBar(
        label: window.label.isEmpty
            ? 'Plan'
            : '${window.label[0].toUpperCase()}${window.label.substring(1)}',
        fraction: window.used,
        tone: window.atLimit
            ? Status.failed
            : (window.nearLimit ? Status.needsYou : null),
      ),
  ],
  lanes: provider.lanes,
  lanesBusy: provider.working,
  notes: provider.notes(now),
  problem: provider.error,
);

/// The bar's gauge button and the *Inference* panel it opens: a card under the
/// button on a wide window, a sheet on a phone.
class InferenceButton extends StatefulWidget {
  const InferenceButton({
    super.key,
    required this.model,
    this.spend,
    this.spendTooltip,
    this.large = false,
    this.iconOnly = false,
    this.both = true,
    this.onAllUsage,
    this.onOrder,
  });

  final InferenceModel model;

  /// "$4.20 today", or null when nothing was spent or there is no room.
  final String? spend;
  final String? spendTooltip;

  /// Drawn in a phone page's large title row.
  final bool large;

  /// No room for the warning's words or the spend.
  final bool iconOnly;

  /// Whether there is room for a warning and the spend at once; the warning
  /// wins, and the tooltip still says the spend.
  final bool both;
  final VoidCallback? onAllUsage;
  final VoidCallback? onOrder;

  @override
  State<InferenceButton> createState() => _InferenceButtonState();
}

class _InferenceButtonState extends State<InferenceButton> {
  final _controller = MenuController();
  final _panel = FocusScopeNode(debugLabel: 'Inference');

  @override
  void dispose() {
    _panel.dispose();
    super.dispose();
  }

  InferencePanel _content({
    required bool framed,
    required VoidCallback close,
    double? maxHeight,
  }) {
    final model = widget.model;
    final usage = model.usage;
    final all = model.providers;
    final hosts = {for (final p in all) p.host};
    final used = [
      for (final p in all)
        if (p.inUse) p,
    ];
    void go(VoidCallback then) {
      close();
      then();
    }

    return InferencePanel(
      framed: framed,
      maxHeight: maxHeight,
      providers: [
        for (final p in used)
          providerReading(p, model.now, host: hosts.length > 1 ? p.host : ''),
      ],
      unused: [
        for (final p in all)
          if (!p.inUse)
            (
              hosts.length > 1 ? '${p.name} \u00B7 ${p.host}' : p.name,
              p.unusedFact,
            ),
      ],
      updated: model.updatedWords,
      loading: !usage.loaded,
      error: usage.error,
      onRetry: () => unawaited(model.open()),
      staleAge: usage.stale ? usage.oldestAge : null,
      onAllUsage: widget.onAllUsage == null
          ? null
          : () => go(widget.onAllUsage!),
      onOrder: widget.onOrder == null ? null : () => go(widget.onOrder!),
    );
  }

  void _open(BuildContext context) {
    unawaited(widget.model.open());
    if (MediaQuery.sizeOf(context).width < Layout.narrow) {
      unawaited(
        Sheet.showLive<void>(
          context,
          listenable: widget.model,
          build: (context) => Sheet(
            title: 'Inference',
            child: _content(
              framed: false,
              close: () => Navigator.of(context, rootNavigator: true).pop(),
            ),
          ),
        ),
      );
      return;
    }
    _controller.isOpen ? _controller.close() : _controller.open();
  }

  String _tooltip(InferenceWarning? warning) => [
    'Inference',
    if (warning != null) warning.text,
    if (widget.spend != null) widget.spendTooltip ?? 'Spent ${widget.spend}',
  ].join('. ');

  @override
  Widget build(BuildContext context) => RawMenuAnchor(
    controller: _controller,
    consumeOutsideTaps: true,
    onOpen: () => WidgetsBinding.instance.addPostFrameCallback(
      (_) => _panel.requestFocus(),
    ),
    overlayBuilder: (context, info) {
      final top = info.anchorRect.bottom + Space.s8;
      final left = (info.anchorRect.right - Layout.inference).clamp(
        0.0,
        (info.overlaySize.width - Layout.inference).clamp(0.0, double.infinity),
      );
      final room = (info.overlaySize.height - top - Space.s8).clamp(
        0.0,
        double.infinity,
      );
      return Positioned(
        left: left,
        top: top,
        child: TapRegion(
          groupId: info.tapRegionGroupId,
          onTapOutside: (_) => _controller.close(),
          child: FocusScope(
            node: _panel,
            child: CallbackShortcuts(
              bindings: {
                const SingleActivator(LogicalKeyboardKey.escape):
                    _controller.close,
              },
              child: ListenableBuilder(
                listenable: widget.model,
                builder: (context, _) => _content(
                  framed: true,
                  maxHeight: room,
                  close: _controller.close,
                ),
              ),
            ),
          ),
        ),
      );
    },
    child: ListenableBuilder(
      listenable: widget.model,
      builder: (context, _) {
        final warning = widget.model.warning;
        return GaugeButton(
          tooltip: _tooltip(warning),
          warning: warning?.text,
          fault: warning?.fault ?? false,
          spend: warning != null && !widget.iconOnly && !widget.both
              ? null
              : widget.spend,
          large: widget.large,
          iconOnly: widget.iconOnly,
          onTap: () => _open(context),
        );
      },
    ),
  );
}
