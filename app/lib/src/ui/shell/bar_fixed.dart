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
    required this.onNewConversation,
    required this.onNewWorkItem,
    required this.newLabel,
  });

  /// Whether *New* is written beside its plus; false where room is short.
  final bool newLabel;

  final ProviderUsageModel? usage;

  /// "$4.20 today", or null when nothing was read or there is no room.
  final String? spend;
  final String? spendTooltip;
  final int needsYou;
  final VoidCallback onNeedsYou;
  final VoidCallback? onNewConversation;
  final VoidCallback? onNewWorkItem;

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
        if (onNewConversation case final conversation?) ...[
          const SizedBox(width: Space.s12),
          newMenu(
            onConversation: conversation,
            onWorkItem: onNewWorkItem,
            anchor: (context, toggle) => newLabel
                ? Btn('New', icon: Glyphs.plus, onTap: toggle)
                : IconBtn(Glyphs.plus, tooltip: 'New', onTap: toggle),
          ),
        ],
      ],
    );
  }
}
