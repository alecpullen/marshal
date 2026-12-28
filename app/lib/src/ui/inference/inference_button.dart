import 'dart:async';

import 'package:flutter/services.dart';

import '../../model/inference_model.dart';
import '../kit/kit.dart';

/// One day as [ShareWeek] draws it, from the model's figure.
ShareDay shareDayOf(ShareDayFigure figure) => ShareDay(
  label: figure.label,
  value: figure.value,
  tip: figure.tip,
  today: figure.today,
  later: figure.later,
  limit: figure.limit,
);

/// The actions a provider with a daily share offers, and what each choice
/// sends to the host.
List<StateAction> shareActions(
  InferenceProvider provider,
  DateTime now, {
  required ValueChanged<String> onChoose,
  bool enabled = true,
}) {
  final day = provider.day;
  if (day == null || !day.on) return const [];
  if (day.ignored ?? false) {
    return [
      StateAction(
        'Go back to the daily share',
        onTap: () => onChoose('back'),
        enabled: enabled,
      ),
    ];
  }
  if (!provider.sharing) return const [];
  return [
    if (day.used || (day.added ?? 0) > 0)
      StateAction(
        'Use more today',
        onTap: () => onChoose('more'),
        enabled: enabled,
      ),
    StateAction(
      'Ignore until ${shareUntilWords(provider, now)}',
      onTap: () => onChoose('ignore'),
      enabled: enabled,
    ),
  ];
}

/// What the panel and the page draw of one provider. [host] is written beside
/// the name when more than one host is in view.
ProviderReading providerReading(
  InferenceProvider provider,
  DateTime now, {
  String host = '',
  List<StateAction> actions = const [],
  String? failure,
}) {
  final day = provider.day;
  final sharing = provider.sharing;
  final window = day?.window.toLowerCase() ?? '';
  final bars = <ProviderBar>[];
  var todayDrawn = false;
  ProviderBar todayBar() {
    todayDrawn = true;
    return ProviderBar(
      label: 'Today',
      fraction: day!.today,
      tone: day.used ? Status.needsYou : null,
      value:
          '${(day.today.clamp(0.0, 1.0) * 100).round()}/'
          '${(day.room.clamp(0.0, 1.0) * 100).round()}%',
    );
  }

  for (final w in provider.windows) {
    final planWindow = window.isNotEmpty && w.label.toLowerCase() == window;
    if (planWindow && sharing && !todayDrawn) bars.add(todayBar());
    bars.add(
      ProviderBar(
        label: w.label.isEmpty
            ? 'Plan'
            : '${w.label[0].toUpperCase()}${w.label.substring(1)}',
        fraction: w.used,
        tone: w.atLimit
            ? Status.failed
            : (w.nearLimit ? Status.needsYou : null),
        mark: planWindow && sharing
            ? (w.used - day!.today + day.room).clamp(0.0, 1.0)
            : null,
      ),
    );
  }
  if (sharing && !todayDrawn && day != null) bars.add(todayBar());
  return ProviderReading(
    name: host.isEmpty ? provider.name : '${provider.name} \u00B7 $host',
    tag: provider.tag,
    bars: bars,
    lanes: provider.lanes,
    lanesBusy: provider.working,
    days: [
      if (day != null)
        for (final figure in shareDays(day, now)) shareDayOf(figure),
    ],
    notes: provider.notes(now),
    warnNote: provider.shareUsed,
    actions: actions,
    failure: failure,
    problem: provider.error,
  );
}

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
  final _share = ValueNotifier<int>(0);
  final _shareFailures = <String, String>{};
  final _sendingShares = <String>{};

  @override
  void dispose() {
    _panel.dispose();
    _share.dispose();
    super.dispose();
  }

  static String _keyOf(InferenceProvider p) => '${p.host}/${p.id}';

  Future<void> _chooseShare(InferenceProvider provider, String action) async {
    final key = _keyOf(provider);
    if (_sendingShares.contains(key)) return;
    setState(() {
      _sendingShares.add(key);
      _shareFailures.remove(key);
    });
    _share.value++;
    final failure = await widget.model.chooseShare(
      provider.host,
      provider.id,
      action,
    );
    if (!mounted) return;
    setState(() {
      _sendingShares.remove(key);
      if (failure != null) {
        _shareFailures[key] = failure;
      } else {
        _shareFailures.remove(key);
      }
    });
    _share.value++;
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
          providerReading(
            p,
            model.now,
            host: hosts.length > 1 ? p.host : '',
            actions: shareActions(
              p,
              model.now,
              enabled: !_sendingShares.contains(_keyOf(p)),
              onChoose: (action) => unawaited(_chooseShare(p, action)),
            ),
            failure: _shareFailures[_keyOf(p)],
          ),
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
    // A refusal belongs to the attempt that produced it: opening the panel
    // again starts from what the host says now.
    if (_shareFailures.isNotEmpty) {
      _shareFailures.clear();
      _share.value++;
    }
    unawaited(widget.model.open());
    if (MediaQuery.sizeOf(context).width < Layout.narrow) {
      unawaited(
        Sheet.showLive<void>(
          context,
          listenable: Listenable.merge([widget.model, _share]),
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
                listenable: Listenable.merge([widget.model, _share]),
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
