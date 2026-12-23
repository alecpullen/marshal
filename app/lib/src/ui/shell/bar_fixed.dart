import '../../model/provider_usage_model.dart';
import '../kit/kit.dart';
import '../shared/new_menu.dart';
import 'plan_usage.dart';

/// The bar's fixed group, the same on every page: the usage tracker, today's
/// spend, the needs-you tray with its count, and *New*.
class BarFixedGroup extends StatelessWidget {
  const BarFixedGroup({
    super.key,
    required this.usage,
    required this.spend,
    required this.spendTooltip,
    required this.needsYou,
    required this.onNeedsYou,
    required this.onNewThread,
    required this.onNewAgent,
    required this.agentFirst,
    required this.newLabel,
  });

  /// Whether the main part is written out; false where room is short.
  final bool newLabel;

  final ProviderUsageModel? usage;

  /// "$4.20 today", or null when nothing was read or there is no room.
  final String? spend;
  final String? spendTooltip;
  final int needsYou;
  final VoidCallback onNeedsYou;
  final VoidCallback? onNewThread;
  final VoidCallback? onNewAgent;

  /// Whether the page on screen is one that starts agents.
  final bool agentFirst;

  @override
  Widget build(BuildContext context) {
    final spend = this.spend;
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        if (usage case final usage?) PlanUsageIndicator(usage),
        if (spend != null) ...[
          SpendMeter(label: spend, tooltip: spendTooltip),
          const SizedBox(width: Space.s12),
        ],
        IconBtn(
          Glyphs.tray,
          tooltip: 'Needs you',
          count: needsYou,
          onTap: onNeedsYou,
        ),
        if (onNewThread != null || onNewAgent != null) ...[
          const SizedBox(width: Space.s12),
          newSplit(
            agentFirst: agentFirst,
            onThread: onNewThread,
            onAgent: onNewAgent,
            short: !newLabel,
          ),
        ],
      ],
    );
  }
}
