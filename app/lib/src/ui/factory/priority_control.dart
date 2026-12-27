// The Studio's shared priority controls (factory queue priority D8): one chip
// that words an effective tier and one picker that sets an item's own tier.
//
// Ember's colour means status (§1.3), and priority is not a status: the tiers
// are carried by words and icons in the ordinary neutral chip, never by `err`,
// `warn`, `ok` or `active`. `normal` is quiet until it matters (§1.4), so a row
// that is not raised draws no chip at all.

import '../../model/factory_priority.dart';
import '../kit/kit.dart';
import '../kit/press.dart';

/// The glyph that names [tier] in the priority chip and picker: a double-up
/// arrow for urgent, a chevron up for high, a dash for normal and a chevron
/// down for low. All are neutral shapes; the word beside each one is what says
/// which tier it is (Ember §1.3).
IconData priorityIcon(FactoryPriority tier) => switch (tier) {
  FactoryPriority.urgent => Glyphs.arrow_up,
  FactoryPriority.high => Glyphs.chevron_up,
  FactoryPriority.normal => Glyphs.minus,
  FactoryPriority.low => Glyphs.chevron_down,
};

/// The label a priority chip carries: the effective tier, marked as inherited
/// when another item's need raised it (factory queue priority D2, D8).
String priorityLabel(PriorityInfo info) => info.inherited
    ? '${info.effective.label} · inherited'
    : info.effective.label;

/// One item's priority as a quiet chip: `normal` (when nothing raised it)
/// draws nothing, while a notable or inherited tier draws the kit's neutral
/// `Pill.icon` with the tier's word, its glyph and the sentence explaining it
/// (`PriorityInfo.tooltip`).
///
/// The chip is not pressable and carries the tip on its own.
class PriorityPill extends StatelessWidget {
  const PriorityPill(this.info, {super.key});

  final PriorityInfo info;

  @override
  Widget build(BuildContext context) {
    if (!info.isNotable) return const SizedBox.shrink();
    final label = priorityLabel(info);
    // A pill's icon needs naming (Ember §9): the tip is the tier's own
    // explanation, or the donor sentence when the tier was inherited. That
    // tip opens on tap as well as hover, because the chip itself takes no
    // tap.
    return Tip(
      message: info.tooltip(),
      onTapOwned: false,
      child: Pill.icon(
        label,
        icon: priorityIcon(info.effective),
        tooltip: info.tooltip(),
      ),
    );
  }
}

/// The four tiers as menu choices, the one in force selected. The picker and a
/// queued row's menu both use it.
List<MenuChoice> priorityChoices(
  PriorityInfo info,
  ValueChanged<FactoryPriority> onSelect, {
  String Function(FactoryPriority tier)? orderOf,
}) => [
  for (final tier in FactoryPriority.values)
    MenuChoice(
      tier.label,
      _prioritySecondLine(tier, orderOf),
      onSelect: () => onSelect(tier),
      selected: tier == info.effective,
    ),
];

/// A tier's second line: its order in words when [orderOf] gives one, else its
/// own explanation. Urgent is the same list as High, ahead of everything.
String _prioritySecondLine(
  FactoryPriority tier,
  String Function(FactoryPriority tier)? orderOf,
) {
  if (orderOf == null) return tier.explanation;
  if (tier == FactoryPriority.urgent) {
    return 'Same list as High, ahead of everything';
  }
  final words = orderOf(tier);
  return words.isEmpty ? tier.explanation : words;
}

/// The control that sets one item's own priority (factory queue priority D5,
/// D8): a menu of the four tiers, each with its one-line explanation, anchored
/// on a button that shows the tier in force.
///
/// When [onSelect] is null — a terminal item, or a surface that only reads —
/// it draws a read-only fact instead of a menu, so a control that could only
/// be refused is never offered.
class PriorityPickerMenu extends StatelessWidget {
  const PriorityPickerMenu({
    super.key,
    required this.info,
    required this.onSelect,
    this.compact = false,
    this.extraChoices = const [],
    this.orderOf,
    this.onOrder,
  });

  final PriorityInfo info;

  /// Called with the chosen tier. Null renders the read-only fact, unless
  /// [extraChoices] offer something else to choose.
  final ValueChanged<FactoryPriority>? onSelect;

  /// Compact draws only the effective tier's word, for a list row whose tier
  /// header already says where it sits; the inherited note stays in the tip.
  final bool compact;

  /// More choices in the same menu, after the four tiers: the queue row's Move
  /// to top and Move to bottom (factory queue page D2). Empty for a surface
  /// that only sets priority.
  final List<MenuChoice> extraChoices;

  /// The order each tier's work goes to, in words, for the second line of each
  /// tier. Null keeps the tier's own explanation.
  final String Function(FactoryPriority tier)? orderOf;

  /// Opens the Order tab, offered last in the menu. Null offers nothing, and so
  /// does a read-only control ([onSelect] null with no [extraChoices]): such an
  /// item keeps its read-only fact.
  final VoidCallback? onOrder;

  @override
  Widget build(BuildContext context) {
    final select = onSelect;
    if (select == null && extraChoices.isEmpty) {
      // A compact control is in a column too narrow for the inherited note:
      // the tier's word alone, with the note in the tip, as the picker draws
      // it, so the word is never cut mid-way.
      if (info.isNotable) {
        return compact
            ? Tip(
                message: info.tooltip(),
                onTapOwned: false,
                child: Pill.icon(
                  info.effective.label,
                  icon: priorityIcon(info.effective),
                  tooltip: info.tooltip(),
                ),
              )
            : PriorityPill(info);
      }
      final e = Ember.of(context);
      return CutText(
        info.effective.label,
        maxLines: 1,
        style: e.body.tint(e.muted),
      );
    }
    return Menu(
      choices: [
        if (select != null) ...priorityChoices(info, select, orderOf: orderOf),
        ...extraChoices,
        if (onOrder case final open?)
          MenuChoice.place('Change the order', onSelect: open),
      ],
      anchor: (context, toggle) => _anchor(context, toggle),
    );
  }

  Widget _anchor(BuildContext context, VoidCallback toggle) {
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    final label = compact ? info.effective.label : priorityLabel(info);
    final button = Btn(
      label,
      icon: priorityIcon(info.effective),
      onTap: toggle,
    );
    final tipped = Tip(message: info.tooltip(), child: button);
    if (!narrow) return tipped;
    // Below `Layout.narrow`, a touch target is 44 (Ember §4).
    return ConstrainedBox(
      constraints: const BoxConstraints(minHeight: Sizes.touch),
      child: Align(alignment: Alignment.centerLeft, child: tipped),
    );
  }
}

/// The donor line under a Priority row: `"Inherited from "` and a tappable
/// link naming the item whose own tier raised this one's effective tier
/// (factory queue priority D2, D8). When no item raised it (or the host gave no
/// way to open the donor) nothing is drawn.
class PriorityInheritedLine extends StatelessWidget {
  const PriorityInheritedLine({
    super.key,
    required this.info,
    this.onOpenDonor,
  });

  final PriorityInfo info;

  /// Opens the donor item, told its id. Null draws the donor as a fact, never
  /// an inert control.
  final ValueChanged<String>? onOpenDonor;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final donor = info.inheritedFrom;
    if (!info.inherited || donor == null || donor.trim().isEmpty) {
      return const SizedBox.shrink();
    }
    final title = (info.inheritedFromTitle ?? '').trim();
    final words = title.isEmpty ? donor.trim() : title;
    return Wrap(
      spacing: Space.s6,
      runSpacing: Space.s4,
      crossAxisAlignment: WrapCrossAlignment.center,
      children: [
        Text('Inherited from', style: e.small.tint(e.muted)),
        if (onOpenDonor != null)
          // A text link, not a button: the source is a place to go, and a
          // bordered control in a property column reads as an action.
          Press(
            onTap: () => onOpenDonor!(donor),
            builder: (context, state) => Text(
              words,
              style: e.small
                  .tint(state.hovered ? e.fg : e.accent)
                  .copyWith(decoration: TextDecoration.underline),
            ),
          )
        else
          Text(words, style: e.small.tint(e.muted)),
      ],
    );
  }
}
