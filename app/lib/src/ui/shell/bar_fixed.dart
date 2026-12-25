import '../../model/inference_model.dart';
import '../inference/inference_button.dart';
import '../kit/kit.dart';
import '../shared/new_menu.dart';

/// The bar's fixed group, the same on every page: the gauge button with what
/// it has to say, the needs-you tray with its count, and *New*.
class BarFixedGroup extends StatelessWidget {
  const BarFixedGroup({
    super.key,
    required this.inference,
    required this.spend,
    required this.spendTooltip,
    required this.needsYou,
    required this.onNeedsYou,
    required this.onNewThread,
    required this.onNewAgent,
    required this.agentFirst,
    required this.newLabel,
    this.onAllUsage,
    this.onOrder,
    this.words = true,
    this.both = true,
  });

  /// Whether it has room for the warning and the spend at once.
  final bool both;

  /// Whether the gauge button has room to say its warning.
  final bool words;

  final VoidCallback? onAllUsage;
  final VoidCallback? onOrder;

  /// Whether the main part is written out; false where room is short.
  final bool newLabel;

  final InferenceModel? inference;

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
        if (inference case final inference?) ...[
          InferenceButton(
            model: inference,
            spend: spend,
            iconOnly: !words,
            both: both,
            spendTooltip: spendTooltip,
            onAllUsage: onAllUsage,
            onOrder: onOrder,
          ),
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
