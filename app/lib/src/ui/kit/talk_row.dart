import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'brand_mark.dart';
import 'cut_text.dart';
import 'dot.dart';
import 'hover_menu.dart';
import 'menu.dart';
import 'press.dart';
import 'tip.dart';
import 'vocabulary.dart';

/// A talk with Marshal in a list (design-system.md §5): a mark, its title, how
/// old its last activity is, and one line saying where it stands. The mark is
/// the status dot, or an [icon] (or [draw]n one) for the entry that is not a
/// thread. A [card]
/// row is bordered and stands apart from the rows under it.
///
/// A row that needs the person opens in place: [open] says whether it is open
/// and [onToggle] is its own arrow, beside the age. While it is open, [detail]
/// is drawn under the line, starting at the title's left edge, and a press in
/// it is not a press on the row.
class TalkRow extends StatelessWidget {
  const TalkRow({
    super.key,
    required this.title,
    required this.line,
    this.status = Status.idle,
    this.statusWord,
    this.icon,
    this.draw,
    this.age,
    this.ageTip,
    this.selected = false,
    this.card = false,
    this.onTap,
    this.onIntent,
    this.choices,
    this.open,
    this.onToggle,
    this.asks = false,
    this.detail,
  });

  final String title;
  final String line;
  final Status status;

  /// The dot's tooltip, where the status word is not enough.
  final String? statusWord;
  final IconData? icon;

  /// The mark the kit paints in place of [icon].
  final IconDraw? draw;
  final String? age;

  /// The exact time behind [age], for its tooltip (design-system.md §8).
  final String? ageTip;
  final bool selected;
  final bool card;
  final VoidCallback? onTap;

  /// Told once when the pointer has rested on the row long enough (or it is
  /// pressed) that a person is about to open it (spec F5).
  final VoidCallback? onIntent;

  /// The row's menu, on hover, a secondary click or a long press.
  final List<MenuChoice>? choices;

  /// Whether the row is open, or null for one that cannot open.
  final bool? open;
  final VoidCallback? onToggle;

  /// The line in `attention`, on up to two lines: a question that waits.
  final bool asks;

  /// What an open row shows under its line.
  final Widget? detail;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final arrowWords = (open ?? false) ? 'Close' : 'Answer here';
    return HoverMenu(
      choices: choices,
      tooltip: 'Thread menu',
      builder: (context, trailing) => Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          Press(
            onTap: onTap,
            onIntent: onIntent,
            selected: selected,
            radius: card ? Radii.panel : Radii.control,
            builder: (context, state) => Container(
              constraints: const BoxConstraints(minHeight: Sizes.touch),
              padding: EdgeInsets.symmetric(
                horizontal: Space.s12,
                vertical: card ? Space.s12 : Space.s8,
              ),
              decoration: BoxDecoration(
                color: selected
                    ? e.selected
                    : state.hovered
                    ? e.hover
                    : card
                    ? e.card
                    : null,
                border: card
                    ? Border.all(color: e.border, width: Sizes.border)
                    : null,
                borderRadius: BorderRadius.circular(
                  card ? Radii.panel : Radii.control,
                ),
              ),
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  SizedBox(
                    width: Sizes.iconNav,
                    height: Space.s20,
                    child: Center(
                      child:
                          draw?.call(Sizes.iconNav, e.accent) ??
                          switch (icon) {
                            final icon? => Icon(
                              icon,
                              size: Sizes.iconNav,
                              color: e.accent,
                            ),
                            null => Dot(status, tooltip: statusWord),
                          },
                    ),
                  ),
                  const SizedBox(width: Space.s12),
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        CutText(title, maxLines: 1, style: e.bodyStrong),
                        CutText(
                          line,
                          maxLines: asks ? 2 : (card ? 2 : 1),
                          style: e.small.tint(asks ? e.warn : e.muted),
                        ),
                      ],
                    ),
                  ),
                  if (age != null || (choices?.isNotEmpty ?? false)) ...[
                    const SizedBox(width: Space.s8),
                    trailing(
                      ageTip == null
                          ? Text(age ?? '', style: e.monoSmall.tint(e.muted))
                          : Tip(
                              message: ageTip!,
                              child: Text(
                                age ?? '',
                                style: e.monoSmall.tint(e.muted),
                              ),
                            ),
                    ),
                  ],
                  if (open != null) ...[
                    Tip(
                      message: arrowWords,
                      child: Press(
                        onTap: onToggle,
                        semanticLabel: arrowWords,
                        radius: Radii.control,
                        builder: (context, state) => SizedBox(
                          width: Space.s16,
                          height: Space.s20,
                          child: Center(
                            child: Icon(
                              open! ? Glyphs.chevron_up : Glyphs.chevron_down,
                              size: Sizes.iconRow,
                              color: state.enabled ? e.muted : e.faint,
                            ),
                          ),
                        ),
                      ),
                    ),
                  ],
                ],
              ),
            ),
          ),
          if (open == true && detail != null)
            Padding(
              padding: const EdgeInsets.fromLTRB(
                Space.s12 + Sizes.iconNav + Space.s12,
                Space.s8,
                Space.s12,
                Space.s8,
              ),
              child: detail,
            ),
        ],
      ),
    );
  }
}
